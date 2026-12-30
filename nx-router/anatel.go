package main

import (
	"bufio"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ulikunitz/xz"
)

const (
	anatelReleaseBase    = "https://github.com/amorim/efira/releases/download/anatel-data/"
	anatelManifestURL    = anatelReleaseBase + "anatel-manifest.json"
	anatelMaxDownloadB   = 50 * 1024 * 1024
	anatelMaxSiteCount   = 500000
	anatelMinDataFreeMB  = 25.0
)

var (
	anatelTechByOrd   = []string{"NR", "LTE", "WCDMA", "GSM", "CDMA"}
	reAnatelSafeFile  = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)
	reAnatelTIM       = regexp.MustCompile(`\bTIM\b`)
	reAnatelOI        = regexp.MustCompile(`\b(?:OI|TNL)\b`)
)

func normalizeOperatorKey(name string) string {
	u := strings.ToUpper(name)
	switch {
	case strings.Contains(u, "TELEFONICA") || strings.Contains(u, "VIVO"):
		return "VIVO"
	case strings.Contains(u, "CLARO") || strings.Contains(u, "NEXTEL"):
		return "CLARO"
	case reAnatelTIM.MatchString(u):
		return "TIM"
	case strings.Contains(u, "BRISANET"):
		return "BRISANET"
	case strings.Contains(u, "ALGAR") || strings.Contains(u, "CTBC"):
		return "ALGAR"
	case strings.Contains(u, "UNIFIQUE"):
		return "UNIFIQUE"
	case strings.Contains(u, "SERCOMTEL"):
		return "SERCOMTEL"
	case strings.Contains(u, "SURF"):
		return "SURF"
	case reAnatelOI.MatchString(u):
		return "OI"
	}
	return u
}

func haversineKm(lat1, lon1, lat2, lon2 float64) float64 {
	const r = 6371.0
	p1, p2 := lat1*math.Pi/180, lat2*math.Pi/180
	dp := (lat2 - lat1) * math.Pi / 180
	dl := (lon2 - lon1) * math.Pi / 180
	a := math.Sin(dp/2)*math.Sin(dp/2) + math.Cos(p1)*math.Cos(p2)*math.Sin(dl/2)*math.Sin(dl/2)
	return r * 2 * math.Atan2(math.Sqrt(a), math.Sqrt(max(0, 1-a)))
}

func bearingDeg(lat1, lon1, lat2, lon2 float64) float64 {
	p1, p2 := lat1*math.Pi/180, lat2*math.Pi/180
	dl := (lon2 - lon1) * math.Pi / 180
	y := math.Sin(dl) * math.Cos(p2)
	x := math.Cos(p1)*math.Sin(p2) - math.Sin(p1)*math.Cos(p2)*math.Cos(dl)
	return math.Mod(math.Atan2(y, x)*180/math.Pi+360.0, 360.0)
}

func angularDiffDeg(a, b float64) float64 {
	d := math.Mod(math.Abs(a-b), 360.0)
	if d > 180.0 {
		d = 360.0 - d
	}
	return d
}

// streamReader decodes ANATEL1 binary streams incrementally without loading
// the entire decompressed payload into router RAM.
type anatelStream struct {
	r *bufio.Reader
}

func (b *anatelStream) readExact(n int) ([]byte, error) {
	if n < 0 || n > 16<<20 {
		return nil, errors.New("tamanho inválido no fluxo ANATEL1")
	}
	buf := make([]byte, n)
	_, err := io.ReadFull(b.r, buf)
	return buf, err
}

func (b *anatelStream) u8() (byte, error) { return b.r.ReadByte() }

func (b *anatelStream) u16() (uint16, error) {
	var p [2]byte
	if _, err := io.ReadFull(b.r, p[:]); err != nil {
		return 0, err
	}
	return binary.LittleEndian.Uint16(p[:]), nil
}

func (b *anatelStream) i32() (int32, error) {
	var p [4]byte
	if _, err := io.ReadFull(b.r, p[:]); err != nil {
		return 0, err
	}
	return int32(binary.LittleEndian.Uint32(p[:])), nil
}

func (b *anatelStream) i64() (int64, error) {
	var p [8]byte
	if _, err := io.ReadFull(b.r, p[:]); err != nil {
		return 0, err
	}
	return int64(binary.LittleEndian.Uint64(p[:])), nil
}

func (b *anatelStream) uvarint() (uint64, error) {
	var res uint64
	var shift uint
	for {
		c, err := b.r.ReadByte()
		if err != nil {
			return 0, err
		}
		res |= uint64(c&0x7F) << shift
		if c&0x80 == 0 {
			return res, nil
		}
		shift += 7
		if shift > 63 {
			return 0, errors.New("uvarint malformado no arquivo ANATEL1")
		}
	}
}

func (b *anatelStream) svarint() (int64, error) {
	u, err := b.uvarint()
	if err != nil {
		return 0, err
	}
	return int64(u>>1) ^ -int64(u&1), nil
}

func (b *anatelStream) str() (string, error) {
	n, err := b.uvarint()
	if err != nil {
		return "", err
	}
	if n == 0 {
		return "", nil
	}
	if n > 1<<20 {
		return "", errors.New("string longa demais no arquivo ANATEL1")
	}
	raw, err := b.readExact(int(n))
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

func (b *anatelStream) strTable() ([]string, error) {
	cnt, err := b.uvarint()
	if err != nil {
		return nil, err
	}
	if cnt > 2_000_000 {
		return nil, errors.New("tabela de strings inválida no arquivo ANATEL1")
	}
	out := make([]string, int(cnt))
	for i := range out {
		s, err := b.str()
		if err != nil {
			return nil, err
		}
		out[i] = s
	}
	return out, nil
}

func tblGet(tbl []string, idx uint64, label string) (string, error) {
	if idx < uint64(len(tbl)) {
		return tbl[idx], nil
	}
	return "", fmt.Errorf("índice fora dos limites em '%s': %d >= %d", label, idx, len(tbl))
}

type anatelEstCache struct {
	key string
	out []M
}

type Anatel struct {
	db      *DataDB
	dataDir string
	sh      Runner

	mu       sync.Mutex
	state    M
	estCache anatelEstCache
}

func (a *Anatel) invalidateEstCache() {
	a.mu.Lock()
	a.estCache = anatelEstCache{}
	a.mu.Unlock()
}

func NewAnatel(db *DataDB, dataDir string, sh Runner) *Anatel {
	return &Anatel{
		db:      db,
		dataDir: dataDir,
		sh:      sh,
		state:   M{"running": false, "phase": "idle", "progress": 0.0, "error": "", "imported": 0},
	}
}

func (a *Anatel) SyncState() M {
	a.mu.Lock()
	defer a.mu.Unlock()
	return clone(a.state)
}

func (a *Anatel) setSync(up M) {
	a.mu.Lock()
	for k, v := range up {
		a.state[k] = v
	}
	a.mu.Unlock()
}

func (a *Anatel) Status() M {
	return M{"db": a.db.AnatelStatus(), "sync": a.SyncState()}
}

func (a *Anatel) StartSync(ufs []string) (M, error) {
	var clean []string
	if len(ufs) > 0 {
		seen := map[string]bool{}
		for _, raw := range ufs {
			u := strings.ToUpper(strings.TrimSpace(raw))
			if slices.Contains(brUFs, u) && !seen[u] {
				seen[u] = true
				clean = append(clean, u)
			}
		}
		if len(clean) == 0 {
			return nil, bad("Nenhuma UF válida informada.")
		}
		sort.Strings(clean)
	}

	a.mu.Lock()
	if boolean(a.state["running"]) {
		snap := clone(a.state)
		a.mu.Unlock()
		return snap, nil
	}
	a.state = M{
		"running": true, "phase": "Consultando manifesto Anatel...",
		"progress": 0.05, "error": "", "imported": 0,
	}
	snap := clone(a.state)
	a.mu.Unlock()

	go a.runSync(clean)
	return snap, nil
}

func (a *Anatel) checkFreeSpaceMB() float64 {
	if a.sh == nil {
		return 999
	}
	raw, err := a.sh.Run("df -Pk "+shArg(a.dataDir)+" 2>/dev/null | awk 'NR==2 {print $4}'", 5*time.Second)
	if err != nil {
		return 999
	}
	s := strings.TrimSpace(raw)
	if isDigits(s) {
		return roundN(float64(atoi(s))/1024.0, 1)
	}
	return 999
}

func (a *Anatel) runSync(cleanUFs []string) {
	failSync := func(err error) {
		a.setSync(M{"running": false, "phase": "Erro na sincronização", "progress": 0.0, "error": err.Error(), "imported": 0})
	}
	if freeMB := a.checkFreeSpaceMB(); freeMB < anatelMinDataFreeMB {
		failSync(fmt.Errorf("espaço livre insuficiente em %s (%.1f MB livres; mínimo %.0f MB). Selecione apenas a sua UF.", a.dataDir, freeMB, anatelMinDataFreeMB))
		return
	}

	cli := &http.Client{Timeout: 180 * time.Second}
	resp, err := cli.Get(anatelManifestURL)
	if err != nil {
		failSync(fmt.Errorf("falha ao consultar manifesto Anatel: %w", err))
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		failSync(fmt.Errorf("manifesto Anatel retornou HTTP %d", resp.StatusCode))
		return
	}
	var man struct {
		File   string `json:"file"`
		Size   int64  `json:"size"`
		SHA256 string `json:"sha256"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&man); err != nil {
		failSync(fmt.Errorf("manifesto Anatel inválido: %w", err))
		return
	}
	filename := strings.TrimSpace(man.File)
	if filename == "" {
		filename = "anatel-sites.bin.xz"
	}
	if !reAnatelSafeFile.MatchString(filename) || strings.Contains(filename, "..") {
		failSync(fmt.Errorf("nome de arquivo inválido no manifesto: %q", filename))
		return
	}
	if man.Size > anatelMaxDownloadB {
		failSync(fmt.Errorf("arquivo do manifesto excede o limite de %d MB", anatelMaxDownloadB/(1024*1024)))
		return
	}

	a.setSync(M{
		"phase":    fmt.Sprintf("Baixando %s (%.1f MB)...", filename, float64(man.Size)/1024/1024),
		"progress": 0.12,
	})

	// Stream download to /tmp (RAM) so peak memory stays bounded, verify SHA-256 on the fly
	tmpFile, err := os.CreateTemp(os.TempDir(), "nx-anatel-*.xz")
	if err != nil {
		failSync(err)
		return
	}
	tmpPath := tmpFile.Name()
	defer os.Remove(tmpPath)

	dlResp, err := cli.Get(anatelReleaseBase + filename)
	if err != nil {
		tmpFile.Close()
		failSync(fmt.Errorf("falha ao baixar %s: %w", filename, err))
		return
	}
	if dlResp.StatusCode != 200 {
		dlResp.Body.Close()
		tmpFile.Close()
		failSync(fmt.Errorf("download Anatel retornou HTTP %d", dlResp.StatusCode))
		return
	}

	hasher := sha256.New()
	buf := make([]byte, 64*1024)
	var downloaded int64
	for {
		n, rerr := dlResp.Body.Read(buf)
		if n > 0 {
			downloaded += int64(n)
			if downloaded > anatelMaxDownloadB {
				dlResp.Body.Close()
				tmpFile.Close()
				failSync(errors.New("download Anatel excedeu o limite máximo permitido"))
				return
			}
			if _, werr := tmpFile.Write(buf[:n]); werr != nil {
				dlResp.Body.Close()
				tmpFile.Close()
				failSync(werr)
				return
			}
			hasher.Write(buf[:n])
			if man.Size > 0 {
				prog := 0.12 + 0.45*min(1.0, float64(downloaded)/float64(man.Size))
				a.setSync(M{"progress": roundN(prog, 3)})
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			dlResp.Body.Close()
			tmpFile.Close()
			failSync(rerr)
			return
		}
	}
	dlResp.Body.Close()
	if err := tmpFile.Close(); err != nil {
		failSync(err)
		return
	}

	wantSHA := strings.ToLower(strings.TrimSpace(man.SHA256))
	gotSHA := hex.EncodeToString(hasher.Sum(nil))
	if wantSHA != "" && gotSHA != wantSHA {
		failSync(errors.New("falha na verificação SHA-256 do pacote Anatel baixado"))
		return
	}

	a.setSync(M{"phase": "Decodificando LZMA2 (streaming ANATEL1)...", "progress": 0.62})
	f, err := os.Open(tmpPath)
	if err != nil {
		failSync(err)
		return
	}
	defer f.Close()
	xzr, err := xz.NewReader(f)
	if err != nil {
		failSync(fmt.Errorf("falha ao abrir stream XZ: %w", err))
		return
	}

	eqs, sites, genAt, err := decodeAnatelStream(xzr, cleanUFs)
	if err != nil {
		failSync(err)
		return
	}

	a.setSync(M{"phase": fmt.Sprintf("Gravando %d ERBs no SQLite...", len(sites)), "progress": 0.88})
	ufsSynced := "ALL"
	if len(cleanUFs) > 0 {
		ufsSynced = strings.Join(cleanUFs, ",")
	}
	imported, err := a.db.ReplaceAnatelData(eqs, sites, map[string]string{
		"generated_at": strconv.FormatInt(genAt, 10),
		"synced_at":    strconv.FormatInt(time.Now().Unix(), 10),
		"source":       anatelReleaseBase + filename,
		"ufs_synced":   ufsSynced,
	}, cleanUFs)
	if err != nil {
		failSync(err)
		return
	}
	a.invalidateEstCache()
	a.setSync(M{
		"running": false, "phase": fmt.Sprintf("Concluído! %d ERBs importadas.", imported),
		"progress": 1.0, "error": "", "imported": imported,
	})
}

func decodeAnatelStream(r io.Reader, cleanUFs []string) ([]anatelEqRow, []anatelSiteRow, int64, error) {
	ufSet := map[string]bool{}
	for _, u := range cleanUFs {
		ufSet[u] = true
	}
	br := &anatelStream{r: bufio.NewReaderSize(r, 64*1024)}
	magic, err := br.readExact(8)
	if err != nil || string(magic) != "ANATEL1\x00" {
		return nil, nil, 0, errors.New("magic ANATEL1 inválido no arquivo baixado")
	}
	ver, err := br.u16()
	if err != nil || (ver != 1 && ver != 2) {
		return nil, nil, 0, fmt.Errorf("versão ANATEL1 não suportada: %d", ver)
	}
	genAt, err := br.i64()
	if err != nil {
		return nil, nil, 0, err
	}
	siteCount, err := br.i32()
	if err != nil || siteCount < 0 || siteCount > anatelMaxSiteCount {
		return nil, nil, 0, fmt.Errorf("contagem de ERBs inválida: %d", siteCount)
	}

	ufsTbl, err := br.strTable()
	if err != nil {
		return nil, nil, 0, err
	}
	entitiesTbl, err := br.strTable()
	if err != nil {
		return nil, nil, 0, err
	}
	citiesTbl, err := br.strTable()
	if err != nil {
		return nil, nil, 0, err
	}
	bandsTbl, err := br.strTable()
	if err != nil {
		return nil, nil, 0, err
	}
	rrusTbl, err := br.strTable()
	if err != nil {
		return nil, nil, 0, err
	}
	antsTbl, err := br.strTable()
	if err != nil {
		return nil, nil, 0, err
	}
	datesTbl, err := br.strTable()
	if err != nil {
		return nil, nil, 0, err
	}
	nrModesTbl, err := br.strTable()
	if err != nil {
		return nil, nil, 0, err
	}

	type eqMeta struct {
		Vendor  string   `json:"vendor"`
		MIMO    any      `json:"mimo"`
		Massive bool     `json:"massive"`
		Names   []string `json:"names"`
	}
	eqMap := map[string]eqMeta{}
	var eqRows []anatelEqRow
	if ver >= 2 {
		eqCnt, err := br.uvarint()
		if err != nil || eqCnt > anatelMaxSiteCount {
			return nil, nil, 0, errors.New("contagem de equipamentos inválida")
		}
		eqRows = make([]anatelEqRow, 0, int(eqCnt))
		for i := uint64(0); i < eqCnt; i++ {
			aid, err := br.str()
			if err != nil {
				return nil, nil, 0, err
			}
			vendor, err := br.str()
			if err != nil {
				return nil, nil, 0, err
			}
			mimoStr, err := br.str()
			if err != nil {
				return nil, nil, 0, err
			}
			massB, err := br.u8()
			if err != nil {
				return nil, nil, 0, err
			}
			ncnt, err := br.uvarint()
			if err != nil || ncnt > 256 {
				return nil, nil, 0, errors.New("contagem de nomes de equipamento inválida")
			}
			names := make([]string, int(ncnt))
			for j := range names {
				names[j], err = br.str()
				if err != nil {
					return nil, nil, 0, err
				}
			}
			massive := massB != 0
			mInt := 0
			if massive {
				mInt = 1
			}
			var mimoVal any
			if mimoStr != "" {
				mimoVal = mimoStr
			}
			eqRows = append(eqRows, anatelEqRow{ID: aid, Vendor: vendor, MIMO: mimoStr, Massive: mInt, NamesJS: string(toJSON(names))})
			eqMap[aid] = eqMeta{Vendor: vendor, MIMO: mimoVal, Massive: massive, Names: names}
		}
	}

	sites := make([]anatelSiteRow, 0, min(int(siteCount), 16384))
	var prevSID uint64
	for i := int32(0); i < siteCount; i++ {
		dSid, err := br.uvarint()
		if err != nil {
			return nil, nil, 0, err
		}
		prevSID += dSid
		ufIdx, err := br.uvarint()
		if err != nil {
			return nil, nil, 0, err
		}
		uf, err := tblGet(ufsTbl, ufIdx, "ufs")
		if err != nil {
			return nil, nil, 0, err
		}
		entIdx, err := br.uvarint()
		if err != nil {
			return nil, nil, 0, err
		}
		entity, err := tblGet(entitiesTbl, entIdx, "entities")
		if err != nil {
			return nil, nil, 0, err
		}
		cityIdx, err := br.uvarint()
		if err != nil {
			return nil, nil, 0, err
		}
		city, err := tblGet(citiesTbl, cityIdx, "cities")
		if err != nil {
			return nil, nil, 0, err
		}
		address, err := br.str()
		if err != nil {
			return nil, nil, 0, err
		}
		latI, err := br.i32()
		if err != nil {
			return nil, nil, 0, err
		}
		lonI, err := br.i32()
		if err != nil {
			return nil, nil, 0, err
		}
		techMask, err := br.u8()
		if err != nil {
			return nil, nil, 0, err
		}
		techCnt, err := br.u8()
		if err != nil {
			return nil, nil, 0, err
		}

		keep := len(ufSet) == 0 || ufSet[uf]
		var techsList []M
		allBands := map[string]bool{}
		allVendors := map[string]bool{}
		hasMassive := false

		for ti := byte(0); ti < techCnt; ti++ {
			tOrd, err := br.u8()
			if err != nil {
				return nil, nil, 0, err
			}
			tCode := "LTE"
			if int(tOrd) < len(anatelTechByOrd) {
				tCode = anatelTechByOrd[tOrd]
			}
			bCnt, err := br.u8()
			if err != nil {
				return nil, nil, 0, err
			}
			var bInfos []M
			for bi := byte(0); bi < bCnt; bi++ {
				bIdx, err := br.uvarint()
				if err != nil {
					return nil, nil, 0, err
				}
				bName, err := tblGet(bandsTbl, bIdx, "bands")
				if err != nil {
					return nil, nil, 0, err
				}
				bf, err := br.u8()
				if err != nil {
					return nil, nil, 0, err
				}
				var pw any
				if bf&1 != 0 {
					v, err := br.uvarint()
					if err != nil {
						return nil, nil, 0, err
					}
					pw = float64(v) / 10.0
				}
				var rru any
				rruStr := ""
				if bf&2 != 0 {
					idx, err := br.uvarint()
					if err != nil {
						return nil, nil, 0, err
					}
					rruStr, err = tblGet(rrusTbl, idx, "rrus")
					if err != nil {
						return nil, nil, 0, err
					}
					rru = rruStr
				}
				var ant any
				antStr := ""
				if bf&4 != 0 {
					idx, err := br.uvarint()
					if err != nil {
						return nil, nil, 0, err
					}
					antStr, err = tblGet(antsTbl, idx, "ants")
					if err != nil {
						return nil, nil, 0, err
					}
					ant = antStr
				}
				var ldate any
				if bf&8 != 0 {
					idx, err := br.uvarint()
					if err != nil {
						return nil, nil, 0, err
					}
					s, err := tblGet(datesTbl, idx, "dates")
					if err != nil {
						return nil, nil, 0, err
					}
					ldate = s
				}
				var nrMode any
				if bf&16 != 0 {
					idx, err := br.uvarint()
					if err != nil {
						return nil, nil, 0, err
					}
					s, err := tblGet(nrModesTbl, idx, "nrmodes")
					if err != nil {
						return nil, nil, 0, err
					}
					if s != "" {
						nrMode = s
					}
				}
				cCnt, err := br.u8()
				if err != nil {
					return nil, nil, 0, err
				}
				carriers := []M{}
				for ci := byte(0); ci < cCnt; ci++ {
					ctxV, err := br.uvarint()
					if err != nil {
						return nil, nil, 0, err
					}
					bwV, err := br.uvarint()
					if err != nil {
						return nil, nil, 0, err
					}
					loV, err := br.uvarint()
					if err != nil {
						return nil, nil, 0, err
					}
					hiV, err := br.uvarint()
					if err != nil {
						return nil, nil, 0, err
					}
					cf, err := br.u8()
					if err != nil {
						return nil, nil, 0, err
					}
					var rx any
					if cf&1 != 0 {
						rxV, err := br.uvarint()
						if err != nil {
							return nil, nil, 0, err
						}
						rx = float64(rxV) / 1000.0
					}
					var cNM any
					if nmI := int((cf >> 1) & 0x7F); nmI < len(nrModesTbl) && nrModesTbl[nmI] != "" {
						cNM = nrModesTbl[nmI]
					}
					if keep {
						carriers = append(carriers, M{
							"center_mhz": float64(ctxV) / 1000.0, "bw_mhz": float64(bwV) / 1000.0,
							"low_mhz": float64(loV) / 1000.0, "high_mhz": float64(hiV) / 1000.0,
							"rx_mhz": rx, "nr_mode": cNM,
						})
					}
				}
				if keep {
					allBands[strings.ToUpper(bName)] = true
					for _, code := range []string{rruStr, antStr} {
						if eq, ok := eqMap[code]; code != "" && ok {
							if eq.Vendor != "" {
								allVendors[eq.Vendor] = true
							}
							if eq.Massive {
								hasMassive = true
							}
						}
					}
					var rruInfo any
					if eq, ok := eqMap[rruStr]; rruStr != "" && ok {
						rruInfo = eq
					}
					bInfos = append(bInfos, M{
						"band": bName, "power_w": pw, "rru": rru, "rru_info": rruInfo,
						"antenna": ant, "date": ldate, "nr_mode": nrMode, "carriers": carriers,
					})
				}
			}

			sCnt, err := br.u8()
			if err != nil {
				return nil, nil, 0, err
			}
			sectors := []M{}
			for si := byte(0); si < sCnt; si++ {
				az, err := br.u16()
				if err != nil {
					return nil, nil, 0, err
				}
				sf, err := br.u8()
				if err != nil {
					return nil, nil, 0, err
				}
				var bwd, hm, tilt, gain, spw, srru, sant any
				if sf&1 != 0 {
					v, err := br.uvarint()
					if err != nil {
						return nil, nil, 0, err
					}
					bwd = float64(v) / 10.0
				}
				if sf&2 != 0 {
					v, err := br.uvarint()
					if err != nil {
						return nil, nil, 0, err
					}
					hm = float64(v) / 10.0
				}
				if sf&4 != 0 {
					v, err := br.svarint()
					if err != nil {
						return nil, nil, 0, err
					}
					tilt = float64(v) / 10.0
				}
				if sf&8 != 0 {
					v, err := br.uvarint()
					if err != nil {
						return nil, nil, 0, err
					}
					gain = float64(v) / 10.0
				}
				if sf&16 != 0 {
					v, err := br.uvarint()
					if err != nil {
						return nil, nil, 0, err
					}
					spw = float64(v) / 10.0
				}
				if sf&32 != 0 {
					idx, err := br.uvarint()
					if err != nil {
						return nil, nil, 0, err
					}
					s, err := tblGet(rrusTbl, idx, "rrus")
					if err != nil {
						return nil, nil, 0, err
					}
					srru = s
				}
				if sf&64 != 0 {
					idx, err := br.uvarint()
					if err != nil {
						return nil, nil, 0, err
					}
					s, err := tblGet(antsTbl, idx, "ants")
					if err != nil {
						return nil, nil, 0, err
					}
					sant = s
				}
				sbCnt, err := br.u8()
				if err != nil {
					return nil, nil, 0, err
				}
				sbands := make([]string, int(sbCnt))
				for k := range sbands {
					idx, err := br.uvarint()
					if err != nil {
						return nil, nil, 0, err
					}
					sbands[k], err = tblGet(bandsTbl, idx, "bands")
					if err != nil {
						return nil, nil, 0, err
					}
				}
				if keep {
					sectors = append(sectors, M{
						"azimuth": int(az), "beamwidth": bwd, "height_m": hm, "tilt": tilt,
						"gain_dbi": gain, "power_w": spw, "rru": srru, "antenna": sant, "bands": sbands,
					})
				}
			}
			if keep {
				if bInfos == nil {
					bInfos = []M{}
				}
				techsList = append(techsList, M{"tech": tCode, "bands": bInfos, "sectors": sectors})
			}
		}

		if keep {
			if techsList == nil {
				techsList = []M{}
			}
			bList := make([]string, 0, len(allBands))
			for k := range allBands {
				bList = append(bList, k)
			}
			sort.Strings(bList)
			vList := make([]string, 0, len(allVendors))
			for k := range allVendors {
				vList = append(vList, k)
			}
			sort.Strings(vList)
			mFlag := 0
			if hasMassive {
				mFlag = 1
			}
			sites = append(sites, anatelSiteRow{
				StationID: int64(prevSID), UF: uf, Entity: entity, City: city, Address: address,
				Lat: roundN(float64(latI)/1_000_000.0, 6), Lon: roundN(float64(lonI)/1_000_000.0, 6),
				TechMask: int(techMask), HasMassive: mFlag,
				BandsText: strings.Join(bList, " "), Vendors: strings.Join(vList, ","),
				TechsJSON: string(toJSON(techsList)),
			})
		}
	}
	return eqRows, sites, genAt, nil
}

func (a *Anatel) EstimateServingTower(userLat, userLon float64, operator, tech, band string, radiusKm float64) ([]M, error) {
	if math.IsNaN(userLat) || math.IsInf(userLat, 0) || userLat < -90 || userLat > 90 {
		return nil, bad("Latitude inválida (deve estar entre -90 e 90).")
	}
	if math.IsNaN(userLon) || math.IsInf(userLon, 0) || userLon < -180 || userLon > 180 {
		return nil, bad("Longitude inválida (deve estar entre -180 e 180).")
	}
	if math.IsNaN(radiusKm) || math.IsInf(radiusKm, 0) || radiusKm < 0.5 || radiusKm > 200 {
		return nil, bad("Raio inválido (use entre 0.5 e 200 km).")
	}
	cacheKey := fmt.Sprintf("%.5f|%.5f|%s|%s|%s|%.1f", userLat, userLon, operator, tech, band, radiusKm)
	a.mu.Lock()
	if a.estCache.key == cacheKey && a.estCache.out != nil {
		cached := a.estCache.out
		a.mu.Unlock()
		return cached, nil
	}
	a.mu.Unlock()
	dlat := radiusKm / 111.0
	dlon := radiusKm / (111.0 * max(0.2, math.Abs(math.Cos(userLat*math.Pi/180))))
	south, north, west, east := userLat-dlat, userLat+dlat, userLon-dlon, userLon+dlon
	candidates, err := a.db.QueryAnatelSites(anatelQuery{
		South: &south, North: &north, West: &west, East: &east,
		Limit: 1500, RefLat: &userLat, RefLon: &userLon,
	})
	if err != nil {
		return nil, err
	}
	opKey := normalizeOperatorKey(operator)
	bandNums := map[string]bool{}
	for _, n := range reBandNums.FindAllString(band, -1) {
		bandNums[n] = true
	}
	tu, bu := strings.ToUpper(tech), strings.ToUpper(band)
	techNorm := ""
	switch {
	case (strings.Contains(tu, "EN-DC") || strings.Contains(tu, "NSA")) && strings.HasPrefix(bu, "B") && !strings.HasPrefix(bu, "N"):
		techNorm = "LTE"
	case strings.Contains(tu, "5G") || strings.Contains(tu, "NR"):
		techNorm = "NR"
	case strings.Contains(tu, "4G") || strings.Contains(tu, "LTE"):
		techNorm = "LTE"
	case strings.Contains(tu, "3G") || strings.Contains(tu, "WCDMA") || strings.Contains(tu, "UMTS") || strings.Contains(tu, "HSPA"):
		techNorm = "WCDMA"
	case strings.Contains(tu, "2G") || strings.Contains(tu, "GSM") || strings.Contains(tu, "EDGE"):
		techNorm = "GSM"
	}

	type scoredItem struct {
		score float64
		m     M
	}
	var scored []scoredItem
	for _, s := range candidates {
		if opKey != "" && opKey != normalizeOperatorKey(str(s["entity"])) {
			continue
		}
		sLat, _ := toFloat(s["lat"])
		sLon, _ := toFloat(s["lon"])
		dist := haversineKm(userLat, userLon, sLat, sLon)
		if dist > radiusKm {
			continue
		}
		towerToUser := bearingDeg(sLat, sLon, userLat, userLon)
		userToTower := bearingDeg(userLat, userLon, sLat, sLon)

		score := max(0.0, 60.0-dist*4.0)
		matchedTech, matchedBand := false, false
		var bestSec, bestSecAny M
		bestAzDiff, bestAzDiffAny := 180.0, 180.0

		if techs, ok := s["techs"].([]any); ok {
			for _, rt := range techs {
				tm, ok := rt.(map[string]any)
				if !ok {
					continue
				}
				tCode := str(tm["tech"])
				techMatches := techNorm == "" || tCode == techNorm
				if techNorm != "" && tCode == techNorm {
					matchedTech = true
				}
				if blist, ok := tm["bands"].([]any); ok && len(bandNums) > 0 && techMatches {
					for _, rb := range blist {
						if bm, ok := rb.(map[string]any); ok {
							for _, n := range reBandNums.FindAllString(str(bm["band"]), -1) {
								if bandNums[n] {
									matchedBand = true
								}
							}
						}
					}
				}
				if slist, ok := tm["sectors"].([]any); ok {
					for _, rs := range slist {
						sm, ok := rs.(map[string]any)
						if !ok {
							continue
						}
						az, ok := toFloat(sm["azimuth"])
						if !ok {
							continue
						}
						diff := angularDiffDeg(az, towerToUser)
						if techMatches && diff < bestAzDiff {
							bestAzDiff = diff
							bestSec = sm
						}
						if diff < bestAzDiffAny {
							bestAzDiffAny = diff
							bestSecAny = sm
						}
					}
				}
			}
		}
		if bestSec == nil && bestSecAny != nil {
			bestSec = bestSecAny
			bestAzDiff = bestAzDiffAny
		}
		if matchedTech {
			score += 20.0
		}
		if matchedBand {
			score += 35.0
		}
		var bestAz, azDiff any
		if bestSec != nil {
			bw, ok := toFloat(bestSec["beamwidth"])
			if !ok || bw <= 0 {
				bw = 65.0
			}
			halfBW := bw / 2.0
			if bestAzDiff <= halfBW {
				score += 25.0 * (1.0 - bestAzDiff/max(1.0, halfBW*1.5))
			} else if bestAzDiff <= 90.0 {
				score += 8.0
			}
			bestAz = bestSec["azimuth"]
			azDiff = roundN(bestAzDiff, 1)
		}
		scored = append(scored, scoredItem{
			score: score,
			m: M{
				"station_id": s["station_id"], "entity": s["entity"], "city": s["city"], "uf": s["uf"],
				"address": s["address"], "lat": sLat, "lon": sLon,
				"distance_km": roundN(dist, 2), "bearing_from_user": roundN(userToTower, 1),
				"tower_to_user_az": roundN(towerToUser, 1), "best_sector_az": bestAz, "az_diff_deg": azDiff,
				"matched_band": matchedBand, "has_massive_mimo": integer(s["has_massive_mimo"]) != 0,
				"bands_text": s["bands_text"], "score": roundN(score, 1),
			},
		})
	}
	sort.Slice(scored, func(i, j int) bool { return scored[i].score > scored[j].score })
	out := make([]M, 0, min(15, len(scored)))
	for i := 0; i < len(scored) && i < 15; i++ {
		out = append(out, scored[i].m)
	}
	a.mu.Lock()
	a.estCache = anatelEstCache{key: cacheKey, out: out}
	a.mu.Unlock()
	return out, nil
}
