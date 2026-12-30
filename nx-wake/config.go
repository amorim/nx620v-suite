package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/term"
)

var errPromptAborted = errors.New("operacao cancelada pelo usuario")

type Config struct {
	Host    string `json:"host"`
	Port    int    `json:"port"`
	SSHPort int    `json:"ssh_port"`
	User    string `json:"user"`
	Pass    string `json:"pass"`
}

func configPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "nx-wake", "config.json"), nil
}

func loadConfigFile(path string) (Config, error) {
	var c Config
	b, err := os.ReadFile(path)
	if err != nil {
		return c, err
	}
	if err := json.Unmarshal(b, &c); err != nil {
		return Config{}, err
	}
	return c, nil
}

func saveConfigFile(path string, c Config) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func loadDotEnv(paths ...string) map[string]string {
	out := map[string]string{}
	for _, p := range paths {
		if p == "" {
			continue
		}
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		for _, line := range strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			k, v, ok := strings.Cut(line, "=")
			if !ok {
				continue
			}
			k = strings.TrimSpace(k)
			v = strings.Trim(strings.TrimSpace(v), `"'`)
			if k != "" && v != "" {
				if _, exists := out[k]; !exists {
					out[k] = v
				}
			}
		}
	}
	return out
}

// readMaskedPassword reads a password from stdin. When attached to a terminal,
// it switches to raw mode and echoes '*' for each character (handling Backspace
// and Ctrl+C cleanly) so Windows users get clear typing feedback.
func readMaskedPassword(rd *bufio.Reader) (string, error) {
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		ln, err := rd.ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return "", err
		}
		if ln == "" && errors.Is(err, io.EOF) {
			return "", errors.New("nenhuma senha informada")
		}
		return strings.TrimSpace(ln), nil
	}

	oldState, err := term.MakeRaw(fd)
	if err != nil {
		// Fallback to non-raw ReadPassword if MakeRaw fails on an exotic terminal.
		b, rerr := term.ReadPassword(fd)
		fmt.Println()
		if rerr != nil {
			return "", fmt.Errorf("falha ao ler senha: %w", rerr)
		}
		return strings.TrimSpace(string(b)), nil
	}
	defer func() { _ = term.Restore(fd, oldState) }()

	var raw []byte
	var buf [1]byte
	for {
		n, rerr := os.Stdin.Read(buf[:])
		if n > 0 {
			b := buf[0]
			switch b {
			case '\r', '\n':
				fmt.Print("\r\n")
				return strings.TrimSpace(string(raw)), nil
			case 0x03: // Ctrl+C
				fmt.Print("^C\r\n")
				return "", errPromptAborted
			case 0x04: // Ctrl+D
				if len(raw) == 0 {
					fmt.Print("\r\n")
					return "", errPromptAborted
				}
			case 0x08, 0x7f: // Backspace / Delete
				if len(raw) > 0 {
					// Pop full UTF-8 rune
					for len(raw) > 0 {
						last := raw[len(raw)-1]
						raw = raw[:len(raw)-1]
						if (last & 0xc0) != 0x80 {
							break
						}
					}
					fmt.Print("\b \b")
				}
			default:
				if b >= 0x20 {
					raw = append(raw, b)
					if (b & 0xc0) != 0x80 {
						fmt.Print("*")
					}
				}
			}
		}
		if rerr != nil {
			fmt.Print("\r\n")
			if errors.Is(rerr, io.EOF) {
				return strings.TrimSpace(string(raw)), nil
			}
			return "", fmt.Errorf("falha ao ler senha: %w", rerr)
		}
	}
}

func promptCredentials(cur Config) (Config, error) {
	rd := bufio.NewReader(os.Stdin)
	fmt.Printf("IP do NX620v [%s]: ", cur.Host)
	if ln, err := rd.ReadString('\n'); err == nil || ln != "" {
		if h := strings.TrimSpace(ln); h != "" {
			cur.Host = h
		}
	}

	fmt.Print("Senha de administrador (/superadmin): ")
	pass, err := readMaskedPassword(rd)
	if err != nil {
		return cur, err
	}
	if pass == "" {
		return cur, errors.New("senha vazia")
	}
	cur.Pass = pass
	return cur, nil
}

// offerSaveConfig asks to persist credentials only AFTER authentication succeeded,
// preventing bad passwords from being locked into config.json.
func offerSaveConfig(cfg Config, cfgPath string) {
	if cfgPath == "" || !term.IsTerminal(int(os.Stdin.Fd())) {
		return
	}
	rd := bufio.NewReader(os.Stdin)
	fmt.Printf("Salvar configuracao em %s para abrir em 1 clique? [S/n]: ", cfgPath)
	ans, _ := rd.ReadString('\n')
	ans = strings.ToLower(strings.TrimSpace(ans))
	if ans == "" || ans == "s" || ans == "sim" || ans == "y" || ans == "yes" {
		if err := saveConfigFile(cfgPath, cfg); err != nil {
			fmt.Fprintf(os.Stderr, "aviso: nao foi possivel salvar %s: %v\n", cfgPath, err)
		} else {
			fmt.Printf("Configuracao salva (%s).\n", cfgPath)
		}
	}
}
