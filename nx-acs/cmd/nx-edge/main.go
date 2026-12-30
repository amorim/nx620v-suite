package main

import (
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"nx-acs/pkg/pqc"
)

const edgeVersion = "2.0.1-pqc"

func envOr(k, def string) string {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		return v
	}
	return def
}

func sdNotify(state string) {
	sock := os.Getenv("NOTIFY_SOCKET")
	if sock == "" {
		return
	}
	conn, err := net.DialUnix("unixgram", nil, &net.UnixAddr{Name: sock, Net: "unixgram"})
	if err != nil {
		return
	}
	defer conn.Close()
	_, _ = conn.Write([]byte(state))
}

func startWatchdog(stop <-chan struct{}) {
	usec, err := strconv.ParseInt(os.Getenv("WATCHDOG_USEC"), 10, 64)
	if err != nil || usec <= 0 {
		return
	}
	iv := time.Duration(usec/2) * time.Microsecond
	if iv < time.Second {
		iv = time.Second
	}
	go func() {
		t := time.NewTicker(iv)
		defer t.Stop()
		for {
			select {
			case <-t.C:
				sdNotify("WATCHDOG=1")
			case <-stop:
				return
			}
		}
	}()
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "version" {
		fmt.Println(edgeVersion)
		return
	}
	fs := flag.NewFlagSet("nx-edge", flag.ExitOnError)
	ctrlAddr := fs.String("ctrl-addr", envOr("NX_EDGE_CTRL_ADDR", "0.0.0.0:7545"), "PQC mTLS control/dial address for nx-core")
	hookAddr := fs.String("hook-addr", envOr("NX_EDGE_HOOK_ADDR", "127.0.0.1:7546"), "Localhost strongSwan updown hook address")
	cwmpAddr := fs.String("cwmp-addr", envOr("NX_EDGE_CWMP_ADDR", "0.0.0.0:7547"), "XFRM-only TR-069 listener")
	enrollAddr := fs.String("enroll-addr", envOr("NX_EDGE_ENROLL_ADDR", "0.0.0.0:8443"), "PQC TLS 1.3 enrollment pass-through address")
	coreURLs := fs.String("core-urls", envOr("NX_EDGE_CORE_URLS", ""), "Comma-separated nx-core replica PQC mTLS URLs")
	pkiDir := fs.String("pki-dir", envOr("NX_EDGE_PKI_DIR", "/etc/nx-edge/pki"), "PKI directory")
	tokenPath := fs.String("hook-token-file", envOr("NX_EDGE_HOOK_TOKEN_FILE", "/run/nx-edge/hook.token"), "Updown hook token file")
	if len(os.Args) > 1 && os.Args[1] == "serve" {
		_ = fs.Parse(os.Args[2:])
	} else {
		_ = fs.Parse(os.Args[1:])
	}

	caPEM, err := os.ReadFile(filepath.Join(*pkiDir, "ca.crt"))
	if err != nil {
		log.Fatal(err)
	}
	certPEM, err := os.ReadFile(filepath.Join(*pkiDir, "edge.crt"))
	if err != nil {
		log.Fatal(err)
	}
	keyPEM, err := os.ReadFile(filepath.Join(*pkiDir, "edge.key"))
	if err != nil {
		log.Fatal(err)
	}
	edgeSigner, err := pqc.LoadMLDSAPrivateKey(filepath.Join(*pkiDir, "edge.mldsa.key"))
	if err != nil {
		log.Fatal(err)
	}
	coreVerify, err := pqc.LoadMLDSAPublicKey(filepath.Join(*pkiDir, "core.mldsa.pub"))
	if err != nil {
		log.Fatal(err)
	}

	srvMTLS, err := pqc.ServerMTLSConfig(certPEM, keyPEM, caPEM)
	if err != nil {
		log.Fatal(err)
	}
	cliMTLS, err := pqc.ClientMTLSConfig(certPEM, keyPEM, caPEM, "nx-core.internal")
	if err != nil {
		log.Fatal(err)
	}
	pubTLS, err := pqc.ServerPublicTLSConfig(certPEM, keyPEM)
	if err != nil {
		log.Fatal(err)
	}
	edgeCertSHA, err := pqc.CertSHA256Hex(certPEM)
	if err != nil {
		log.Fatal(err)
	}
	enrollGated := envOr("NX_EDGE_ENROLL_GATED", "1") != "0"
	enrollIPTables := envOr("NX_EDGE_ENROLL_IPTABLES", "0") == "1"

	hookToken := pqc.RandomToken(24)
	if err := pqc.WriteFileAtomic(*tokenPath, []byte(hookToken+"\n"), 0o600); err != nil {
		log.Fatal(err)
	}

	ipsecMgr := NewIPSecManager(
		envOr("NX_EDGE_SERVER_ID", "nx-acs.local"),
		envOr("NX_EDGE_PARENT_IFACE", "eth0"),
		envOr("NX_EDGE_SWANCTL_CONF", "/etc/swanctl/conf.d/nx-edge-devices.conf"),
		envOr("NX_EDGE_UPDOWN_SCRIPT", "/usr/local/bin/nx-edge-updown"),
		false,
	)
	coreCli := NewCoreClient(strings.Split(*coreURLs, ","), cliMTLS, edgeSigner)

	app := &EdgeApp{
		ipsec:      ipsecMgr,
		core:       coreCli,
		coreVerify: coreVerify,
		replay:     pqc.NewReplayGuard(),
		hookToken:  hookToken,
		enrollRL:   newRateLimiter(10, time.Minute),
	}
	enrollWin := NewEnrollWindowManager(*enrollAddr, pubTLS, edgeCertSHA, app.PublicEnrollHandler(), enrollGated, enrollIPTables)
	app.enrollWin = enrollWin
	defer enrollWin.Close()

	// Pull initial peer table & enroll window state from nx-core replicas (nx-edge is 100% stateless across reboots)
	go func() {
		for attempt := 0; attempt < 20; attempt++ {
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			syncData, err := coreCli.FetchPeers(ctx)
			cancel()
			if err == nil {
				if serr := ipsecMgr.Sync(syncData.Peers); serr != nil {
					log.Printf("initial ipsec sync err: %v", serr)
				}
				if syncData.EnrollWindow != nil {
					enrollWin.Apply(*syncData.EnrollWindow)
				}
				return
			}
			log.Printf("waiting for nx-core peer table (%d/20): %v", attempt+1, err)
			time.Sleep(2 * time.Second)
		}
	}()

	ctrlSrv := &http.Server{Handler: app.ControlHandler(), TLSConfig: srvMTLS, ReadHeaderTimeout: 10 * time.Second}
	hookSrv := &http.Server{Handler: app.HookHandler(), ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 20 * time.Second}
	cwmpSrv := &http.Server{Handler: app.CWMPHandler(), ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 20 * time.Second}

	errc := make(chan error, 4)

	rawCtrl, err := net.Listen("tcp4", *ctrlAddr)
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("nx-edge %s listening PQC mTLS Control on %s (cert_sha256=%s)", edgeVersion, rawCtrl.Addr(), edgeCertSHA[:16])
	go func() { errc <- ctrlSrv.Serve(tls.NewListener(rawCtrl, srvMTLS)) }()

	hookLn, err := net.Listen("tcp4", *hookAddr)
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("nx-edge %s listening Local Hook on %s", edgeVersion, hookLn.Addr())
	go func() { errc <- hookSrv.Serve(hookLn) }()

	cwmpLn, err := net.Listen("tcp4", *cwmpAddr)
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("nx-edge %s listening XFRM TR-069 + Kill Switch on %s", edgeVersion, cwmpLn.Addr())
	go func() { errc <- cwmpSrv.Serve(cwmpLn) }()

	if err := enrollWin.StartStaticIfUngated(); err != nil {
		log.Fatal(err)
	}
	if *enrollAddr != "" && enrollGated {
		log.Printf("nx-edge %s invite-gated enrollment ready on %s (CLOSED until active invite)", edgeVersion, *enrollAddr)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	sdNotify("READY=1")
	startWatchdog(ctx.Done())

	select {
	case <-ctx.Done():
		log.Println("shutting down nx-edge...")
		sdNotify("STOPPING=1")
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = ctrlSrv.Shutdown(shutCtx)
		_ = hookSrv.Shutdown(shutCtx)
		_ = cwmpSrv.Shutdown(shutCtx)
		enrollWin.Close()
	case err := <-errc:
		if !errors.Is(err, http.ErrServerClosed) {
			log.Fatal(err)
		}
	}
}
