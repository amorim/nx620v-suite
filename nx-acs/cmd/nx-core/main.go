package main

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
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

const coreVersion = "2.0.1-pqc"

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
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	switch os.Args[1] {
	case "version":
		fmt.Println(coreVersion)
	case "init-pki":
		if err := cmdInitPKI(os.Args[2:]); err != nil {
			log.Fatal(err)
		}
	case "serve":
		if err := cmdServe(os.Args[2:]); err != nil {
			log.Fatal(err)
		}
	case "device":
		if err := cmdDevice(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			os.Exit(1)
		}
	case "invite":
		if err := cmdInvite(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			os.Exit(1)
		}
	case "audit":
		if err := cmdAudit(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			os.Exit(1)
		}
	default:
		usage()
		os.Exit(2)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, `nx-core — isolated PQC vault & trigger-only engine (ZERO os/exec, ZERO public ports)

Usage:
  nx-core init-pki --out <dir> --core-ips 10.14.0.1 --edge-ips 10.14.0.10
  nx-core serve [--mtls-addr 10.14.0.1:7548] [--admin-addr 127.0.0.1:7558,10.14.0.1:7558]
  nx-core device add --name <label> [--lan-ip 192.168.1.1] [--ssh-user admin] --ssh-pass-stdin
  nx-core device list
  nx-core device export-json --uid <uid> [--out file.nxacs.json]
  nx-core device trigger --uid <uid>
  nx-core device revoke --uid <uid>
  nx-core invite create [--label friend] [--max-uses 1] [--ttl-hours 24]
  nx-core audit verify
  nx-core version`)
}

func cmdInitPKI(args []string) error {
	fs := flag.NewFlagSet("init-pki", flag.ExitOnError)
	outDir := fs.String("out", "./pki", "Output directory")
	coreIPs := fs.String("core-ips", "127.0.0.1", "Comma-separated nx-core IPs")
	edgeIPs := fs.String("edge-ips", "127.0.0.1", "Comma-separated nx-edge IPs")
	_ = fs.Parse(args)

	ca, coreCert, coreKey, edgeCert, edgeKey, err := pqc.GenerateInternalPKI(strings.Split(*coreIPs, ","), strings.Split(*edgeIPs, ","))
	if err != nil {
		return err
	}
	coreSignPriv, coreSignPub, err := pqc.GenerateMLDSAKeyPair()
	if err != nil {
		return err
	}
	edgeSignPriv, edgeSignPub, err := pqc.GenerateMLDSAKeyPair()
	if err != nil {
		return err
	}
	hpkePriv, hpkePub, err := pqc.GenerateHPKEKeyPair()
	if err != nil {
		return err
	}
	kekHex := pqc.RandomHex(32)

	write := func(rel string, data []byte, perm os.FileMode) error {
		return pqc.WriteFileAtomic(filepath.Join(*outDir, rel), data, perm)
	}
	files := []struct {
		rel  string
		data []byte
		perm os.FileMode
	}{
		{"host/master.key", []byte(kekHex + "\n"), 0o400},
		{"core/ca.crt", ca, 0o644},
		{"core/core.crt", coreCert, 0o644},
		{"core/core.key", coreKey, 0o600},
		{"core/core.mldsa.key", []byte(base64.StdEncoding.EncodeToString(coreSignPriv) + "\n"), 0o600},
		{"core/core.mldsa.pub", []byte(base64.StdEncoding.EncodeToString(coreSignPub) + "\n"), 0o644},
		{"core/edge.mldsa.pub", []byte(base64.StdEncoding.EncodeToString(edgeSignPub) + "\n"), 0o644},
		{"core/enroll.hpke.key", []byte(base64.StdEncoding.EncodeToString(hpkePriv) + "\n"), 0o600},
		{"core/enroll.hpke.pub", []byte(base64.StdEncoding.EncodeToString(hpkePub) + "\n"), 0o644},
		{"edge/ca.crt", ca, 0o644},
		{"edge/edge.crt", edgeCert, 0o644},
		{"edge/edge.key", edgeKey, 0o600},
		{"edge/edge.mldsa.key", []byte(base64.StdEncoding.EncodeToString(edgeSignPriv) + "\n"), 0o600},
		{"edge/edge.mldsa.pub", []byte(base64.StdEncoding.EncodeToString(edgeSignPub) + "\n"), 0o644},
		{"edge/core.mldsa.pub", []byte(base64.StdEncoding.EncodeToString(coreSignPub) + "\n"), 0o644},
	}
	for _, f := range files {
		if err := write(f.rel, f.data, f.perm); err != nil {
			return err
		}
	}
	fmt.Println("PQC PKI initialized in", *outDir)
	return nil
}

func openCoreDeps() (*Store, *EdgeClient, *CoreApp, error) {
	dbPath := envOr("NX_CORE_DB", "/var/lib/nx-core/nx-core.db")
	kekPath := envOr("NX_CORE_KEK_FILE", "/run/nx-core-kek/master.key")
	pkiDir := envOr("NX_CORE_PKI_DIR", "/etc/nx-core/pki")
	edgeURL := envOr("NX_CORE_EDGE_URL", "")
	publicGW := envOr("NX_CORE_PUBLIC_GW", "203.0.113.10")
	serverID := envOr("NX_CORE_SERVER_ID", "nx-acs.local")
	peerDomain := envOr("NX_CORE_PEER_DOMAIN", "nxacs.local")
	enrollURL := envOr("NX_CORE_ENROLL_URL", "")
	inviteBaseURL := envOr("NX_CORE_INVITE_BASE_URL", "https://londresarthur.github.io/nx620v-suite/enroll/")
	edgeCertSHA := strings.ToLower(strings.TrimSpace(envOr("NX_CORE_EDGE_CERT_SHA256", "")))
	adminToken := strings.TrimSpace(os.Getenv("NX_CORE_ADMIN_TOKEN"))
	if adminToken == "" {
		if tf := strings.TrimSpace(os.Getenv("NX_CORE_ADMIN_TOKEN_FILE")); tf != "" {
			if raw, rerr := os.ReadFile(tf); rerr == nil {
				adminToken = strings.TrimSpace(string(raw))
			}
		}
	}
	ephem := envOr("NX_CORE_EPHEMERAL_SA", "1") != "0"

	vault, err := pqc.LoadVault(kekPath)
	if err != nil {
		return nil, nil, nil, err
	}
	st, err := OpenStore(dbPath, vault)
	if err != nil {
		return nil, nil, nil, err
	}
	st.SetPeerDomain(peerDomain)
	coreSigner, err := pqc.LoadMLDSAPrivateKey(filepath.Join(pkiDir, "core.mldsa.key"))
	if err != nil {
		st.Close()
		return nil, nil, nil, err
	}
	edgeVerify, err := pqc.LoadMLDSAPublicKey(filepath.Join(pkiDir, "edge.mldsa.pub"))
	if err != nil {
		st.Close()
		return nil, nil, nil, err
	}
	enrollKey, err := pqc.LoadHPKEPrivateKey(filepath.Join(pkiDir, "enroll.hpke.key"))
	if err != nil {
		st.Close()
		return nil, nil, nil, err
	}

	var edgeCli *EdgeClient
	if edgeURL != "" {
		caPEM, err := os.ReadFile(filepath.Join(pkiDir, "ca.crt"))
		if err != nil {
			st.Close()
			return nil, nil, nil, err
		}
		certPEM, err := os.ReadFile(filepath.Join(pkiDir, "core.crt"))
		if err != nil {
			st.Close()
			return nil, nil, nil, err
		}
		keyPEM, err := os.ReadFile(filepath.Join(pkiDir, "core.key"))
		if err != nil {
			st.Close()
			return nil, nil, nil, err
		}
		cliTLS, err := pqc.ClientMTLSConfig(certPEM, keyPEM, caPEM, "nx-edge.internal")
		if err != nil {
			st.Close()
			return nil, nil, nil, err
		}
		edgeCli = NewEdgeClient(edgeURL, cliTLS, coreSigner)
	}

	var dialer RouterDialer
	if edgeCli != nil {
		dialer = edgeCli
	}
	tm := NewTriggerManager(st, dialer, 32, 256, ephem)
	app := &CoreApp{
		store:           st,
		triggers:        tm,
		edge:            edgeCli,
		coreSigner:      coreSigner,
		edgeVerify:      edgeVerify,
		enrollKey:       enrollKey,
		replay:          pqc.NewReplayGuard(),
		publicGW:        publicGW,
		serverID:        serverID,
		enrollPublicURL: enrollURL,
		inviteBaseURL:   inviteBaseURL,
		adminToken:      adminToken,
		edgeCertSHA256:  edgeCertSHA,
	}
	return st, edgeCli, app, nil
}

func cmdServe(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	mtlsAddr := fs.String("mtls-addr", envOr("NX_CORE_MTLS_ADDR", "0.0.0.0:7548"), "mTLS 1.3 PQC listen address for nx-edge")
	adminAddrs := fs.String("admin-addr", envOr("NX_CORE_ADMIN_ADDR", "127.0.0.1:7558"), "Comma-separated WireGuard/localhost admin addresses")
	_ = fs.Parse(args)

	st, edgeCli, app, err := openCoreDeps()
	if err != nil {
		return err
	}
	defer st.Close()
	defer app.triggers.Close()

	pkiDir := envOr("NX_CORE_PKI_DIR", "/etc/nx-core/pki")
	caPEM, err := os.ReadFile(filepath.Join(pkiDir, "ca.crt"))
	if err != nil {
		return err
	}
	certPEM, err := os.ReadFile(filepath.Join(pkiDir, "core.crt"))
	if err != nil {
		return err
	}
	keyPEM, err := os.ReadFile(filepath.Join(pkiDir, "core.key"))
	if err != nil {
		return err
	}
	srvTLS, err := pqc.ServerMTLSConfig(certPEM, keyPEM, caPEM)
	if err != nil {
		return err
	}

	mtlsSrv := &http.Server{
		Handler:           app.InternalHandler(),
		TLSConfig:         srvTLS,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       20 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	adminSrv := &http.Server{
		Handler:           app.AdminHandler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       60 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	rawLn, err := net.Listen("tcp4", *mtlsAddr)
	if err != nil {
		return fmt.Errorf("listen mtls %s: %w", *mtlsAddr, err)
	}
	tlsLn := tls.NewListener(rawLn, srvTLS)

	errc := make(chan error, 4)
	log.Printf("nx-core %s listening PQC mTLS 1.3 (X25519MLKEM768) on %s", coreVersion, rawLn.Addr())
	go func() { errc <- mtlsSrv.Serve(tlsLn) }()

	for _, addr := range strings.Split(*adminAddrs, ",") {
		addr = strings.TrimSpace(addr)
		if addr == "" {
			continue
		}
		ln, err := net.Listen("tcp4", addr)
		if err != nil {
			log.Printf("warning: admin listener %s unavailable: %v", addr, err)
			continue
		}
		log.Printf("nx-core %s listening Admin on %s", coreVersion, ln.Addr())
		go func(l net.Listener) { errc <- adminSrv.Serve(l) }(ln)
	}

	if edgeCli != nil {
		app.syncEdgeAsync()
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	sdNotify("READY=1")
	startWatchdog(ctx.Done())

	go func() {
		t := time.NewTicker(30 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				jctx, cancel := context.WithTimeout(ctx, 10*time.Second)
				app.expirePendingAndSync(jctx)
				cancel()
			}
		}
	}()

	select {
	case <-ctx.Done():
		log.Println("shutting down nx-core...")
		sdNotify("STOPPING=1")
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = mtlsSrv.Shutdown(shutCtx)
		_ = adminSrv.Shutdown(shutCtx)
		return nil
	case err := <-errc:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}

func readLineStdin() ([]byte, error) {
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	line = strings.TrimRight(line, "\r\n")
	if line == "" && err != nil {
		return nil, err
	}
	return []byte(line), nil
}

func cmdDevice(args []string) error {
	if len(args) < 1 {
		return errors.New("missing device subcommand")
	}
	st, edgeCli, app, err := openCoreDeps()
	if err != nil {
		return err
	}
	defer st.Close()
	defer app.triggers.Close()

	switch args[0] {
	case "add":
		fs := flag.NewFlagSet("device add", flag.ExitOnError)
		name := fs.String("name", "", "Device label")
		lanIP := fs.String("lan-ip", "192.168.1.1", "Router LAN IP")
		sshUser := fs.String("ssh-user", "admin", "Router SSH user")
		passStdin := fs.Bool("ssh-pass-stdin", false, "Read router SSH password from stdin")
		_ = fs.Parse(args[1:])
		if !*passStdin {
			return errors.New("--ssh-pass-stdin is required")
		}
		passBytes, err := readLineStdin()
		if err != nil {
			return err
		}
		defer clear(passBytes)
		d, _, _, rvk, err := st.CreateDevice(*name, *lanIP, *sshUser, passBytes)
		if err != nil {
			return err
		}
		if edgeCli != nil {
			if peers, err := st.ActivePeerSpecs(); err == nil {
				win := app.currentEnrollWindow()
				if err := edgeCli.SyncPeers(context.Background(), peers, &win); err != nil {
					fmt.Fprintf(os.Stderr, "warning: sync to nx-edge failed: %v\n", err)
				}
			}
		}
		fmt.Printf("Created device:\n  uid:          %s\n  name:         %s\n  fqdn:         %s\n  mgmt_ip:      %s (xfrm%d)\n  lan_ip:       %s\n  revoke_token: %s\n",
			d.UID, d.Name, d.FQDN, d.MgmtIP, d.ID, d.RouterLanIP, rvk)
		return nil

	case "list":
		devs, err := st.ListDevices(true)
		if err != nil {
			return err
		}
		for _, d := range devs {
			state := "ACTIVE"
			if d.Revoked {
				state = "REVOKED"
			} else if d.EnrollState == "pending" {
				state = "PENDING"
			} else if d.Paused {
				state = "PAUSED"
			}
			fmt.Printf("%-12s %-18s %-12s xfrm%-3d %-8s cb=%d sa=%-20s trig=%s (%s)\n",
				d.UID, d.Name, d.MgmtIP, d.ID, state, d.CircuitFails, d.LastSAAt, d.LastTriggerStatus, d.LastTriggerAt)
		}
		return nil

	case "export-json":
		fs := flag.NewFlagSet("device export-json", flag.ExitOnError)
		uid := fs.String("uid", "", "Device UID")
		outFile := fs.String("out", "", "Output path")
		_ = fs.Parse(args[1:])
		d, err := st.GetByUID(*uid)
		if err != nil {
			return err
		}
		psk, err := st.OpenPSK(d)
		if err != nil {
			return err
		}
		cwmpPass, err := st.OpenCWMPPass(d)
		if err != nil {
			return err
		}
		bundle := app.signedBundle(d, psk, cwmpPass, "")
		raw, _ := json.MarshalIndent(bundle, "", "  ")
		if *outFile != "" {
			return pqc.WriteFileAtomic(*outFile, append(raw, '\n'), 0o600)
		}
		fmt.Println(string(raw))
		return nil

	case "trigger":
		fs := flag.NewFlagSet("device trigger", flag.ExitOnError)
		uid := fs.String("uid", "", "Device UID")
		_ = fs.Parse(args[1:])
		res := app.triggers.TriggerNow(context.Background(), *uid, "cli")
		raw, _ := json.MarshalIndent(res, "", "  ")
		fmt.Println(string(raw))
		if !res.OK {
			return errors.New(res.Detail)
		}
		return nil

	case "revoke":
		fs := flag.NewFlagSet("device revoke", flag.ExitOnError)
		uid := fs.String("uid", "", "Device UID")
		_ = fs.Parse(args[1:])
		if err := st.RevokeAndWipe(*uid, "cli_revoke"); err != nil {
			return err
		}
		if edgeCli != nil {
			_ = edgeCli.TerminateSA(context.Background(), *uid)
			if peers, err := st.ActivePeerSpecs(); err == nil {
				win := app.currentEnrollWindow()
				_ = edgeCli.SyncPeers(context.Background(), peers, &win)
			}
		}
		fmt.Println("Revoked and wiped:", *uid)
		return nil

	default:
		return fmt.Errorf("unknown device subcommand: %s", args[0])
	}
}

func cmdInvite(args []string) error {
	if len(args) < 1 || args[0] != "create" {
		return errors.New("usage: nx-core invite create [--label ...] [--max-uses 1] [--ttl-hours 24]")
	}
	st, _, app, err := openCoreDeps()
	if err != nil {
		return err
	}
	defer st.Close()
	defer app.triggers.Close()

	fs := flag.NewFlagSet("invite create", flag.ExitOnError)
	label := fs.String("label", "friend", "Invite label")
	maxUses := fs.Int("max-uses", 1, "Maximum uses")
	ttlHours := fs.Int("ttl-hours", 24, "TTL in hours")
	_ = fs.Parse(args[1:])
	code, inv, err := st.CreateInvite(*label, *maxUses, time.Duration(*ttlHours)*time.Hour)
	if err != nil {
		return err
	}
	fmt.Printf("invite_code: %s\nexpires_at:  %s\nmax_uses:    %d\n", code, inv.ExpiresAt, inv.MaxUses)
	return nil
}

func cmdAudit(args []string) error {
	if len(args) < 1 || args[0] != "verify" {
		return errors.New("usage: nx-core audit verify")
	}
	st, _, app, err := openCoreDeps()
	if err != nil {
		return err
	}
	defer st.Close()
	defer app.triggers.Close()

	n, err := st.VerifyAuditChain()
	if err != nil {
		return err
	}
	fmt.Printf("AUDIT CHAIN OK (%d SHA3-256 linked entries verified)\n", n)
	return nil
}
