package main

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

const programName = "nx-router"

// esimBusy informa se o painel aberto esta no meio de uma operacao de eSIM; interromper pode perder o perfil.
func esimBusy(st *Store) bool {
	c := st.Get()
	r, err := http.NewRequest("GET", "http://127.0.0.1:"+strconv.Itoa(c.Port)+"/healthz", nil)
	if err != nil {
		return false
	}
	res, err := (&http.Client{Timeout: 5 * time.Second}).Do(r)
	if err != nil {
		return false
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 256))
	return res.Header.Get("X-NX-Esim-Busy") == "1"
}

func stopForSwap(st *Store) error {
	if f, free := lockFile(lockPath); free {
		f.Close()
		return nil
	}
	if esimBusy(st) {
		return errors.New("ha uma operacao de eSIM em andamento; espere terminar")
	}
	return stop()
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// install poe este arquivo no lugar do programa atual e guarda o anterior em nx-router.old.
// Se o novo nao abrir, o anterior volta.
func install(exe string, st *Store, open func(exe string) error) error {
	cur := filepath.Join(filepath.Dir(exe), programName)
	old := cur + ".old"
	if filepath.Base(exe) == programName {
		return errors.New("rode a partir do arquivo novo, por exemplo ./nx-router.new install")
	}
	had := exists(cur)
	if had {
		if err := os.Rename(cur, old); err != nil {
			return err
		}
	}
	if err := os.Rename(exe, cur); err != nil {
		if had {
			err = errors.Join(err, os.Rename(old, cur))
		}
		return err
	}
	err := open(cur)
	if err == nil {
		fmt.Println("instalado", version)
		return nil
	}
	if !had {
		return err
	}
	if back := errors.Join(os.Rename(old, cur), open(cur)); back != nil {
		return fmt.Errorf("a versao nova nao abriu (%w) e a anterior tambem nao: %v", err, back)
	}
	return fmt.Errorf("a versao nova nao abriu; a anterior voltou: %w", err)
}

// rollback troca o programa atual pelo anterior; repetir desfaz.
func rollback(exe string, open func(exe string) error) error {
	cur := filepath.Join(filepath.Dir(exe), programName)
	old, tmp := cur+".old", cur+".tmp"
	if !exists(old) {
		return errors.New("nao ha versao anterior guardada")
	}
	swap := func() error {
		return errors.Join(os.Rename(cur, tmp), os.Rename(old, cur), os.Rename(tmp, old))
	}
	if err := swap(); err != nil {
		return err
	}
	if err := open(cur); err != nil {
		if back := errors.Join(swap(), open(cur)); back != nil {
			return fmt.Errorf("nenhuma das duas versoes abriu: %w; %v", err, back)
		}
		return fmt.Errorf("a versao anterior nao abriu; a atual continua: %w", err)
	}
	return nil
}
