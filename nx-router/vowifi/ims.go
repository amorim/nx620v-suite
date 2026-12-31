package vowifi

import (
	"context"
	"log"
	"time"
)

// O modem tem o proprio IMS (VoLTE), que atende o telefone analogico. Com a opcao ligada, o painel o desliga
// enquanto a linha esta no VoWiFi, para a operadora nao dividir chamadas e SMS entre os dois.

func (s *Service) imsLoop(ctx context.Context) {
	t := time.NewTicker(s.t.ims)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.imsTick(ctx)
		}
	}
}

func (s *Service) imsTick(ctx context.Context) {
	s.imsMu.Lock()
	defer s.imsMu.Unlock()
	s.mu.Lock()
	c, phase, token, held := s.cfg, s.phase, s.token, s.held > 0
	s.mu.Unlock()
	if !c.IMSOff && !c.IMSSaved || ctx.Err() != nil || held {
		return
	}
	registered := false
	if c.IMSOff && c.Enabled && phase == "running" {
		e, err := s.engine(ctx, token)
		registered = err == nil && e.Runtime.Condition == "running" && e.IMS.Available
	}
	if registered {
		s.lastReg = time.Now()
		if !s.imsChecked {
			s.imsOff()
		}
		return
	}
	s.imsChecked = false
	// Uma queda curta nao mexe no modem; depois do prazo, o VoLTE volta para o telefone nao ficar mudo.
	if c.IMSSaved && (!c.IMSOff || !c.Enabled || phase == "blocked" || time.Since(s.lastReg) > s.t.imsGrace) {
		s.imsRestore()
	}
}

func (s *Service) imsOff() {
	on, err := s.d.IMS()
	if err != nil {
		return
	}
	s.imsChecked = true
	if !on {
		return
	}
	s.mu.Lock()
	c := s.cfg
	c.IMSSaved = true // antes de mudar: se faltar energia agora, o painel sabe que precisa devolver
	err = s.save(c)
	s.mu.Unlock()
	if err == nil {
		err = s.d.SetIMS(false)
	}
	if err != nil {
		log.Print("vowifi: desligar o IMS do modem: ", err)
		s.j.add("ims", "error", "Não consegui desligar o VoLTE do modem.", "Could not turn off the modem's VoLTE.", "")
		return
	}
	s.j.add("ims", "warn", "VoLTE do modem desligado. O telefone analógico pode parar.", "Modem VoLTE turned off. The analog phone may stop working.", "")
	s.d.Changed()
}

func (s *Service) imsRestore() {
	if err := s.d.SetIMS(true); err != nil {
		log.Print("vowifi: religar o IMS do modem: ", err)
		s.j.add("ims", "error", "Não consegui religar o VoLTE do modem. Vou tentar de novo.", "Could not turn the modem's VoLTE back on. Will try again.", "")
		return
	}
	s.mu.Lock()
	c := s.cfg
	c.IMSSaved = false
	err := s.save(c)
	s.mu.Unlock()
	if err != nil {
		log.Print("vowifi: ", err)
	}
	s.imsChecked = false
	s.j.add("ims", "ok", "VoLTE do modem religado.", "Modem VoLTE turned back on.", "")
	s.d.Changed()
}

// imsClose devolve o VoLTE quando o painel sai: sem ele, ninguem mais o religaria.
func (s *Service) imsClose() {
	s.imsMu.Lock()
	defer s.imsMu.Unlock()
	s.mu.Lock()
	saved := s.cfg.IMSSaved
	s.mu.Unlock()
	if saved {
		s.imsRestore()
	}
}
