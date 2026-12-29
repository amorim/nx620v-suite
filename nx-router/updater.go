package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	defaultUpdateRepo   = "londresarthur/nx620v-suite"
	updateAssetName     = "nx-router-linux-arm64"
	updateCheckInterval = 6 * time.Hour
	updateMinFreeKB     = 35 * 1024 // >= 35 MB livres em /data antes de baixar/trocar
	maxUpdateBinarySize = 48 << 20
)

var (
	reSemverTag = regexp.MustCompile(`^(?:nx-router-)?v?(\d+)\.(\d+)\.(\d+)(?:-(\d+))?$`)
	reSHA256Hex = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)
)

type UpdateStatus struct {
	CurrentVersion  string  `json:"current_version"`
	LatestVersion   string  `json:"latest_version"`
	TagName         string  `json:"tag_name"`
	UpdateAvailable bool    `json:"update_available"`
	AutoUpdate      bool    `json:"auto_update"`
	Checking        bool    `json:"checking"`
	Applying        bool    `json:"applying"`
	Stage           string  `json:"stage"`
	ReleaseURL      string  `json:"release_url"`
	ReleaseNotes    string  `json:"release_notes"`
	PublishedAt     string  `json:"published_at"`
	DownloadURL     string  `json:"-"`
	ExpectedSHA256  string  `json:"expected_sha256,omitempty"`
	HasRollback     bool    `json:"has_rollback"`
	LastCheckedAt   float64 `json:"last_checked_at"`
	Error           string  `json:"error"`
}

type ghRelease struct {
	TagName     string    `json:"tag_name"`
	HTMLURL     string    `json:"html_url"`
	Body        string    `json:"body"`
	PublishedAt string    `json:"published_at"`
	Draft       bool      `json:"draft"`
	Prerelease  bool      `json:"prerelease"`
	Assets      []ghAsset `json:"assets"`
}

type ghAsset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
	Digest             string `json:"digest"`
	Size               int64  `json:"size"`
}

type Updater struct {
	store     *Store
	baseDir   string
	sh        Runner
	httpCli   *http.Client
	apiBase   string // padrão https://api.github.com (sobrescrito em testes)
	busyCheck func() string
	onChange  func(reason string)
	spawnSwap func(cmd string) error

	mu     sync.Mutex
	status UpdateStatus
}

func NewUpdater(st *Store, baseDir string, sh Runner, busyCheck func() string, onChange func(string)) *Updater {
	u := &Updater{
		store:     st,
		baseDir:   baseDir,
		sh:        sh,
		httpCli:   &http.Client{Timeout: 25 * time.Second},
		apiBase:   "https://api.github.com",
		busyCheck: busyCheck,
		onChange:  onChange,
	}
	u.status = UpdateStatus{
		CurrentVersion: version,
		LatestVersion:  version,
		TagName:        "nx-router-v" + version,
		AutoUpdate:     st.S("auto_update") == "1",
		ReleaseURL:     "https://github.com/" + u.repo() + "/releases",
		HasRollback:    exists(filepath.Join(baseDir, programName+".old")),
	}
	u.spawnSwap = func(cmd string) error {
		c := exec.Command("/bin/sh", "-c", cmd)
		return c.Start()
	}
	return u
}

func (u *Updater) repo() string {
	r := strings.TrimSpace(u.store.S("update_repo"))
	if r == "" || !strings.Contains(r, "/") {
		return defaultUpdateRepo
	}
	return r
}

func (u *Updater) Status() UpdateStatus {
	u.mu.Lock()
	defer u.mu.Unlock()
	st := u.status
	st.AutoUpdate = u.store.S("auto_update") == "1"
	st.HasRollback = exists(filepath.Join(u.baseDir, programName+".old"))
	return st
}

func (u *Updater) SetAutoUpdate(enabled bool) (UpdateStatus, error) {
	val := "0"
	if enabled {
		val = "1"
	}
	if err := u.store.Set(map[string]string{"auto_update": val}); err != nil {
		return u.Status(), err
	}
	if u.onChange != nil {
		u.onChange("updater")
	}
	return u.Status(), nil
}

// StartLoop checa 1x 45s apos o boot e a cada 6h em segundo plano.
// Se auto_update=1 e nenhuma operacao critica estiver ativa, aplica automaticamente.
func (u *Updater) StartLoop(ctx context.Context) {
	first := time.NewTimer(45 * time.Second)
	defer first.Stop()
	select {
	case <-ctx.Done():
		return
	case <-first.C:
	}
	u.backgroundTick(ctx)

	tk := time.NewTicker(updateCheckInterval)
	defer tk.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tk.C:
			u.backgroundTick(ctx)
		}
	}
}

func (u *Updater) backgroundTick(ctx context.Context) {
	st, err := u.Check(ctx)
	if err != nil {
		return
	}
	if st.UpdateAvailable && st.AutoUpdate {
		if why := u.checkBusy(); why != "" {
			log.Printf("updater: adiando auto-update (%s)", why)
			return
		}
		log.Printf("updater: aplicando atualizacao automatica %s -> %s", st.CurrentVersion, st.LatestVersion)
		if _, err := u.Apply(ctx); err != nil {
			log.Printf("updater: falha no auto-update: %v", err)
		}
	}
}

func parseVersionTuple(tag string) ([4]int, string, bool) {
	m := reSemverTag.FindStringSubmatch(strings.TrimSpace(tag))
	if m == nil {
		return [4]int{}, "", false
	}
	var out [4]int
	for i := 0; i < 3; i++ {
		n, err := strconv.Atoi(m[i+1])
		if err != nil {
			return [4]int{}, "", false
		}
		out[i] = n
	}
	ver := fmt.Sprintf("%d.%d.%d", out[0], out[1], out[2])
	if m[4] != "" {
		n, err := strconv.Atoi(m[4])
		if err == nil {
			out[3] = n
			ver += "-" + m[4]
		}
	}
	return out, ver, true
}

func versionNewer(cand, cur [4]int) bool {
	for i := 0; i < 4; i++ {
		if cand[i] != cur[i] {
			return cand[i] > cur[i]
		}
	}
	return false
}

func parseSHA256Sums(body, assetName string) string {
	for _, ln := range strings.Split(body, "\n") {
		fields := strings.Fields(strings.TrimSpace(ln))
		if len(fields) < 2 {
			continue
		}
		name := strings.TrimPrefix(fields[1], "*")
		if filepath.Base(name) == assetName && reSHA256Hex.MatchString(fields[0]) {
			return strings.ToLower(fields[0])
		}
	}
	return ""
}

func (u *Updater) Check(ctx context.Context) (UpdateStatus, error) {
	u.mu.Lock()
	if u.status.Checking || u.status.Applying {
		cur := u.status
		u.mu.Unlock()
		return cur, nil
	}
	u.status.Checking = true
	u.status.Error = ""
	u.mu.Unlock()

	defer func() {
		u.mu.Lock()
		u.status.Checking = false
		u.mu.Unlock()
	}()

	reqURL := strings.TrimRight(u.apiBase, "/") + "/repos/" + u.repo() + "/releases?per_page=15"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return u.failCheck(err)
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "nx-router/"+version)

	resp, err := u.httpCli.Do(req)
	if err != nil {
		return u.failCheck(fmt.Errorf("falha ao consultar GitHub Releases: %w", err))
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return u.failCheck(fmt.Errorf("GitHub API retornou HTTP %d", resp.StatusCode))
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return u.failCheck(err)
	}

	var releases []ghRelease
	if err := json.Unmarshal(raw, &releases); err != nil {
		return u.failCheck(fmt.Errorf("JSON de releases invalido: %w", err))
	}

	curTuple, _, _ := parseVersionTuple(version)
	var bestTuple [4]int
	var bestVer string
	var bestRel *ghRelease
	var bestBin *ghAsset
	var bestSums *ghAsset

	for i := range releases {
		r := &releases[i]
		if r.Draft {
			continue
		}
		tup, ver, ok := parseVersionTuple(r.TagName)
		if !ok {
			continue
		}
		var binA, sumA *ghAsset
		for j := range r.Assets {
			a := &r.Assets[j]
			switch a.Name {
			case updateAssetName:
				binA = a
			case "SHA256SUMS.txt":
				sumA = a
			}
		}
		if binA == nil {
			continue
		}
		if bestRel == nil || versionNewer(tup, bestTuple) {
			bestTuple, bestVer, bestRel, bestBin, bestSums = tup, ver, r, binA, sumA
		}
	}

	now := float64(time.Now().Unix())
	if bestRel == nil {
		u.mu.Lock()
		u.status.LatestVersion = version
		u.status.UpdateAvailable = false
		u.status.LastCheckedAt = now
		u.status.Error = ""
		st := u.status
		u.mu.Unlock()
		return st, nil
	}

	sha := ""
	if strings.HasPrefix(strings.ToLower(bestBin.Digest), "sha256:") {
		cand := strings.ToLower(strings.TrimPrefix(bestBin.Digest, "sha256:"))
		if reSHA256Hex.MatchString(cand) {
			sha = cand
		}
	}
	if sha == "" && bestSums != nil && bestSums.BrowserDownloadURL != "" {
		if sReq, err := http.NewRequestWithContext(ctx, http.MethodGet, bestSums.BrowserDownloadURL, nil); err == nil {
			sReq.Header.Set("User-Agent", "nx-router/"+version)
			if sResp, err := u.httpCli.Do(sReq); err == nil {
				sb, _ := io.ReadAll(io.LimitReader(sResp.Body, 256<<10))
				sResp.Body.Close()
				sha = parseSHA256Sums(string(sb), updateAssetName)
			}
		}
	}

	avail := versionNewer(bestTuple, curTuple) && sha != ""
	u.mu.Lock()
	u.status.LatestVersion = bestVer
	u.status.TagName = bestRel.TagName
	u.status.UpdateAvailable = avail
	u.status.ReleaseURL = bestRel.HTMLURL
	u.status.ReleaseNotes = strings.TrimSpace(bestRel.Body)
	u.status.PublishedAt = bestRel.PublishedAt
	u.status.DownloadURL = bestBin.BrowserDownloadURL
	u.status.ExpectedSHA256 = sha
	u.status.LastCheckedAt = now
	u.status.Error = ""
	if versionNewer(bestTuple, curTuple) && sha == "" {
		u.status.Error = "Release encontrada sem SHA-256 verificável; atualização bloqueada por segurança."
	}
	st := u.status
	u.mu.Unlock()

	if avail && u.onChange != nil {
		u.onChange("updater")
	}
	return st, nil
}

func (u *Updater) failCheck(err error) (UpdateStatus, error) {
	u.mu.Lock()
	u.status.LastCheckedAt = float64(time.Now().Unix())
	u.status.Error = err.Error()
	st := u.status
	u.mu.Unlock()
	return st, err
}

func (u *Updater) checkBusy() string {
	if u.busyCheck != nil {
		return u.busyCheck()
	}
	return ""
}

func (u *Updater) checkDataFreeSpace() error {
	if u.sh == nil {
		return nil
	}
	out, err := u.sh.Run("df -P "+u.baseDir+" 2>/dev/null | tail -n 1", 4*time.Second)
	if err != nil {
		return nil
	}
	fields := strings.Fields(out)
	if len(fields) >= 4 {
		if availKB, err := strconv.Atoi(fields[3]); err == nil && availKB > 0 && availKB < updateMinFreeKB {
			return fmt.Errorf("espaço insuficiente em %s (%d MB livres; mínimo 35 MB)", u.baseDir, availKB/1024)
		}
	}
	return nil
}

func checkARM64ELF(data []byte) error {
	if len(data) < 64 || string(data[:4]) != "\x7fELF" || data[4] != 2 || data[5] != 1 || data[18] != 0xb7 || data[19] != 0x00 {
		return errors.New("binário baixado não é um ELF AArch64 válido para o NX620v")
	}
	return nil
}

func (u *Updater) Apply(ctx context.Context) (UpdateStatus, error) {
	if why := u.checkBusy(); why != "" {
		return u.Status(), badRequest("Não é possível atualizar agora: " + why)
	}
	st := u.Status()
	if !st.UpdateAvailable || st.DownloadURL == "" || st.ExpectedSHA256 == "" {
		var err error
		st, err = u.Check(ctx)
		if err != nil {
			return st, err
		}
		if !st.UpdateAvailable || st.DownloadURL == "" || st.ExpectedSHA256 == "" {
			return st, badRequest("Nenhuma atualização verificada disponível.")
		}
	}
	if err := u.checkDataFreeSpace(); err != nil {
		return u.Status(), badRequest(err.Error())
	}

	u.mu.Lock()
	if u.status.Applying {
		cur := u.status
		u.mu.Unlock()
		return cur, badRequest("Atualização já está em andamento.")
	}
	u.status.Applying = true
	u.status.Stage = "downloading"
	u.status.Error = ""
	dlURL := u.status.DownloadURL
	wantSHA := u.status.ExpectedSHA256
	u.mu.Unlock()

	failApply := func(err error) (UpdateStatus, error) {
		u.mu.Lock()
		u.status.Applying = false
		u.status.Stage = ""
		u.status.Error = err.Error()
		cur := u.status
		u.mu.Unlock()
		return cur, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, dlURL, nil)
	if err != nil {
		return failApply(err)
	}
	req.Header.Set("User-Agent", "nx-router/"+version)
	dlCli := &http.Client{Timeout: 3 * time.Minute}
	resp, err := dlCli.Do(req)
	if err != nil {
		return failApply(fmt.Errorf("falha ao baixar atualização: %w", err))
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return failApply(fmt.Errorf("download retornou HTTP %d", resp.StatusCode))
	}

	newPath := filepath.Join(u.baseDir, programName+".new")
	tmpPath := newPath + ".part"
	f, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return failApply(err)
	}
	hasher := sha256.New()
	var head [64]byte
	headN := 0
	buf := make([]byte, 32<<10)
	var total int64
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			total += int64(n)
			if total > maxUpdateBinarySize {
				f.Close()
				_ = os.Remove(tmpPath)
				return failApply(errors.New("arquivo de atualização excede o tamanho máximo permitido"))
			}
			if headN < len(head) {
				copied := copy(head[headN:], buf[:n])
				headN += copied
			}
			_, _ = hasher.Write(buf[:n])
			if _, werr := f.Write(buf[:n]); werr != nil {
				f.Close()
				_ = os.Remove(tmpPath)
				return failApply(werr)
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			f.Close()
			_ = os.Remove(tmpPath)
			return failApply(rerr)
		}
	}
	if err := f.Sync(); err != nil {
		f.Close()
		_ = os.Remove(tmpPath)
		return failApply(err)
	}
	f.Close()

	if err := checkARM64ELF(head[:headN]); err != nil {
		_ = os.Remove(tmpPath)
		return failApply(err)
	}
	gotSHA := hex.EncodeToString(hasher.Sum(nil))
	if !strings.EqualFold(gotSHA, wantSHA) {
		_ = os.Remove(tmpPath)
		return failApply(fmt.Errorf("SHA-256 divergente (recebido %s, esperado %s); atualização abortada", gotSHA[:12], wantSHA[:12]))
	}
	if err := os.Rename(tmpPath, newPath); err != nil {
		_ = os.Remove(tmpPath)
		return failApply(err)
	}

	u.mu.Lock()
	u.status.Stage = "installing"
	cur := u.status
	u.mu.Unlock()

	if u.onChange != nil {
		u.onChange("updater")
	}

	// Dispara troca atomica desacoplada (stop -> swap -> start -> rollback automatico em falha)
	swapCmd := fmt.Sprintf("(trap '' HUP; sleep 1; %q install >/tmp/nx-router-update.log 2>&1) </dev/null >/dev/null 2>&1 &", newPath)
	if err := u.spawnSwap(swapCmd); err != nil {
		return failApply(fmt.Errorf("falha ao iniciar troca atômica: %w", err))
	}
	return cur, nil
}

func (u *Updater) Rollback() (UpdateStatus, error) {
	if why := u.checkBusy(); why != "" {
		return u.Status(), badRequest("Não é possível reverter agora: " + why)
	}
	oldPath := filepath.Join(u.baseDir, programName+".old")
	curPath := filepath.Join(u.baseDir, programName)
	if !exists(oldPath) {
		return u.Status(), badRequest("Não há versão anterior salva para reverter.")
	}
	swapCmd := fmt.Sprintf("(trap '' HUP; sleep 1; %q rollback >/tmp/nx-router-update.log 2>&1) </dev/null >/dev/null 2>&1 &", curPath)
	if err := u.spawnSwap(swapCmd); err != nil {
		return u.Status(), fmt.Errorf("falha ao iniciar rollback: %w", err)
	}
	u.mu.Lock()
	u.status.Applying = true
	u.status.Stage = "rolling_back"
	cur := u.status
	u.mu.Unlock()
	return cur, nil
}
