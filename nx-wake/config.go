package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/term"
)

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

func promptCredentials(cur Config, cfgPath string) (Config, error) {
	rd := bufio.NewReader(os.Stdin)
	fmt.Printf("IP do NX620v [%s]: ", cur.Host)
	if ln, err := rd.ReadString('\n'); err == nil {
		if h := strings.TrimSpace(ln); h != "" {
			cur.Host = h
		}
	}

	fmt.Print("Senha de administrador (/superadmin): ")
	var pass string
	if term.IsTerminal(int(os.Stdin.Fd())) {
		b, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Println()
		if err != nil {
			return cur, fmt.Errorf("falha ao ler senha: %w", err)
		}
		pass = strings.TrimSpace(string(b))
	} else {
		ln, err := rd.ReadString('\n')
		if err != nil && ln == "" {
			return cur, errors.New("nenhuma senha informada")
		}
		pass = strings.TrimSpace(ln)
	}
	if pass == "" {
		return cur, errors.New("senha vazia")
	}
	cur.Pass = pass

	if cfgPath != "" {
		fmt.Printf("Salvar configuracao em %s para abrir em 1 clique? [S/n]: ", cfgPath)
		ans, _ := rd.ReadString('\n')
		ans = strings.ToLower(strings.TrimSpace(ans))
		if ans == "" || ans == "s" || ans == "sim" || ans == "y" || ans == "yes" {
			if err := saveConfigFile(cfgPath, cur); err != nil {
				fmt.Fprintf(os.Stderr, "aviso: nao foi possivel salvar %s: %v\n", cfgPath, err)
			} else {
				fmt.Printf("Configuracao salva (%s).\n", cfgPath)
			}
		}
	}
	return cur, nil
}
