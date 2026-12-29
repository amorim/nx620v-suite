// nx-wake: gatilho ultraleve multiplataforma (Windows/macOS/Linux) para acordar
// o nx-router embarcado no TP-Link NX620v pela LAN e abrir a interface no navegador.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const version = "2.0.4"

func main() {
	hostFlag := flag.String("host", "", "IP do NX620v na LAN (padrao: 192.168.1.1)")
	portFlag := flag.Int("port", 0, "Porta do painel nx-router (padrao: 8620)")
	sshPortFlag := flag.Int("ssh-port", 0, "Porta SSH local do roteador (padrao: 22)")
	userFlag := flag.String("user", "", "Usuario admin do roteador (padrao: admin)")
	passFlag := flag.String("pass", "", "Senha /superadmin (preferir env NX620V_ADMIN_PASS ou config salvo)")
	useHTTPS := flag.Bool("https", false, "Abrir o painel em HTTPS em vez de HTTP na LAN")
	noBrowser := flag.Bool("no-browser", false, "Nao abrir o navegador automaticamente")
	watch := flag.Bool("watch", false, "Modo sentinela na LAN: vigia /healthz e re-acorda apos reboot")
	interval := flag.Duration("interval", 15*time.Second, "Intervalo do modo --watch")
	forceInstall := flag.Bool("install", false, "Forcar instalacao/atualizacao do nx-router em /data/nx-router/")
	localFile := flag.String("file", "", "Arquivo local nx-router-linux-arm64 para instalacao offline")
	repoFlag := flag.String("repo", defaultRepo, "Repositorio GitHub para baixar nx-router na 1a instalacao")
	resetCfg := flag.Bool("reset-config", false, "Apagar configuracao salva e pedir novamente")
	showVer := flag.Bool("version", false, "Exibir versao")
	flag.Parse()

	if *showVer {
		fmt.Printf("nx-wake %s\n", version)
		return
	}

	cfgPath, _ := configPath()
	if *resetCfg && cfgPath != "" {
		_ = os.Remove(cfgPath)
		fmt.Println("Configuracao removida:", cfgPath)
	}

	cfg := Config{Host: "", Port: 8620, SSHPort: 22, User: "admin"}

	// 1. Saved user config (~/.config/nx-wake/config.json or %AppData%\nx-wake\config.json)
	if cfgPath != "" {
		if saved, err := loadConfigFile(cfgPath); err == nil {
			if saved.Host != "" {
				cfg.Host = saved.Host
			}
			if saved.Port > 0 {
				cfg.Port = saved.Port
			}
			if saved.SSHPort > 0 {
				cfg.SSHPort = saved.SSHPort
			}
			if saved.User != "" {
				cfg.User = saved.User
			}
			if saved.Pass != "" {
				cfg.Pass = saved.Pass
			}
		}
	}

	// 2. .env next to executable or in current working directory
	exeDir := ""
	if exe, err := os.Executable(); err == nil {
		exeDir = filepath.Dir(exe)
	}
	dotenv := loadDotEnv(".env", filepath.Join(exeDir, ".env"))
	applyEnv := func(lookup func(string) string) {
		if v := strings.TrimSpace(lookup("NX620V_HOST")); v != "" {
			cfg.Host = v
		}
		if v := strings.TrimSpace(lookup("NX620V_PORT")); v != "" {
			if p, err := strconv.Atoi(v); err == nil && p > 0 {
				cfg.Port = p
			}
		}
		if v := strings.TrimSpace(lookup("NX620V_ADMIN_PASS")); v != "" {
			cfg.Pass = v
		}
	}
	applyEnv(func(k string) string { return dotenv[k] })
	applyEnv(os.Getenv)

	// 3. Explicit CLI flags
	if *hostFlag != "" {
		cfg.Host = strings.TrimSpace(*hostFlag)
	}
	if *portFlag > 0 {
		cfg.Port = *portFlag
	}
	if *sshPortFlag > 0 {
		cfg.SSHPort = *sshPortFlag
	}
	if *userFlag != "" {
		cfg.User = strings.TrimSpace(*userFlag)
	}
	if *passFlag != "" {
		cfg.Pass = *passFlag
	}
	if cfg.Host == "" {
		cfg.Host = detectGatewayHost(cfg.Port)
	}

	scheme := "http"
	if *useHTTPS {
		scheme = "https"
	}
	panelURL := fmt.Sprintf("%s://%s:%d", scheme, cfg.Host, cfg.Port)

	// Ultra-fast path: if panel is already alive and we're not forcing install/watching/resetting,
	// open browser immediately (< 50ms) without even needing credentials!
	if !*watch && !*resetCfg && !*forceInstall && *localFile == "" && probeHealth(cfg.Host, cfg.Port, 1000*time.Millisecond) {
		fmt.Printf("nx-router ja esta ativo em %s\n", panelURL)
		if !*noBrowser {
			_ = openBrowser(panelURL)
		}
		return
	}

	if cfg.Pass == "" {
		var err error
		cfg, err = promptCredentials(cfg, cfgPath)
		if err != nil {
			fmt.Fprintln(os.Stderr, "erro:", err)
			os.Exit(1)
		}
		panelURL = fmt.Sprintf("%s://%s:%d", scheme, cfg.Host, cfg.Port)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if *forceInstall || *localFile != "" {
		if err := installRouterOnDevice(ctx, cfg, *localFile, *repoFlag); err != nil {
			fmt.Fprintln(os.Stderr, "erro ao instalar nx-router:", err)
			os.Exit(1)
		}
		fmt.Printf("nx-router instalado e ativo em %s\n", panelURL)
		if !*noBrowser {
			_ = openBrowser(panelURL)
		}
		return
	}

	if *watch {
		runWatch(ctx, cfg, scheme, *interval, !*noBrowser)
		return
	}

	t0 := time.Now()
	wCtx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	already, detail, err := wakeRouter(wCtx, cfg)
	if errors.Is(err, errNotFound) {
		fmt.Println("nx-router ainda nao esta instalado no NX620v — iniciando primeira instalacao automatica...")
		if ierr := installRouterOnDevice(ctx, cfg, *localFile, *repoFlag); ierr != nil {
			fmt.Fprintln(os.Stderr, "erro na primeira instalacao:", ierr)
			os.Exit(1)
		}
		fmt.Printf("nx-router instalado e iniciado em %s (%.1fs)\n", panelURL, time.Since(t0).Seconds())
		if !*noBrowser {
			_ = openBrowser(panelURL)
		}
		return
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "erro ao acordar nx-router:", err)
		os.Exit(1)
	}
	seedRouterAdminPassIfEmpty(ctx, cfg)
	if already {
		fmt.Printf("nx-router ja estava ativo em %s\n", panelURL)
	} else {
		fmt.Printf("nx-router iniciado em %s (%.1fs)%s\n", panelURL, time.Since(t0).Seconds(), formatDetail(detail))
	}
	if !*noBrowser {
		if err := openBrowser(panelURL); err != nil {
			fmt.Fprintf(os.Stderr, "aviso: abra manualmente %s (%v)\n", panelURL, err)
		}
	}
}

func runWatch(ctx context.Context, cfg Config, scheme string, interval time.Duration, openOnFirst bool) {
	if interval < 5*time.Second {
		interval = 5 * time.Second
	}
	panelURL := fmt.Sprintf("%s://%s:%d", scheme, cfg.Host, cfg.Port)
	fmt.Printf("nx-wake sentinela ativo na LAN (%s, checagem a cada %s). Ctrl+C para sair.\n", panelURL, interval)
	opened := false
	check := func() {
		wCtx, cancel := context.WithTimeout(ctx, 35*time.Second)
		defer cancel()
		already, detail, err := wakeRouter(wCtx, cfg)
		if err != nil {
			fmt.Fprintf(os.Stderr, "[%s] aguardando roteador: %v\n", time.Now().Format("15:04:05"), err)
			return
		}
		if !already {
			fmt.Printf("[%s] nx-router despertado em %s%s\n", time.Now().Format("15:04:05"), panelURL, formatDetail(detail))
		}
		if openOnFirst && !opened {
			opened = true
			_ = openBrowser(panelURL)
		}
	}
	check()
	tk := time.NewTicker(interval)
	defer tk.Stop()
	for {
		select {
		case <-ctx.Done():
			fmt.Println("Sentinela encerrado.")
			return
		case <-tk.C:
			check()
		}
	}
}

func formatDetail(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	return " — " + s
}
