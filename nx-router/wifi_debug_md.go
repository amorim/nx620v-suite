package main

import (
	"bytes"
	"crypto/md5"
	"crypto/sha256"
	"debug/elf"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// e0NeededKernelSyms are the exact 16 __versions symbols required to build nx_precal_bridge.ko.
var e0NeededKernelSyms = []string{
	"module_layout",
	"dev_get_by_name",
	"filp_close",
	"filp_open",
	"init_net",
	"kernel_read",
	"kernel_write",
	"memcpy",
	"memset",
	"msleep",
	"param_ops_charp",
	"printk",
	"simple_strtoul",
	"strcmp",
	"vfree",
	"vmalloc",
}

type mtWifiLiveABI struct {
	Path            string            `json:"path,omitempty"`
	SizeBytes       int64             `json:"size_bytes,omitempty"`
	Vermagic        string            `json:"vermagic"`
	ModVersion      string            `json:"mod_version,omitempty"`
	SrcVersion      string            `json:"srcversion,omitempty"`
	ThisModuleSize  uint64            `json:"this_module_size"`
	ThisModuleAlign uint64            `json:"this_module_align"`
	NameOff         int               `json:"name_off"`
	InitOff         uint64            `json:"init_off"`
	ExitOff         uint64            `json:"exit_off"`
	HasModversions  bool              `json:"has_modversions"`
	RefSHA256       string            `json:"ref_sha256"`
	RefMD5          string            `json:"ref_md5"`
	N9BuildTag      string            `json:"n9_build_tag"`
	N9BuildDate     string            `json:"n9_build_date"`
	VersionsCount   int               `json:"versions_total_count,omitempty"`
	Versions        map[string]string `json:"versions"`
	MissingVersions []string          `json:"missing_versions,omitempty"`
	Error           string            `json:"error,omitempty"`
}

type e0GateCheck struct {
	Gate   string
	OK     bool
	Detail string
}

type e0GuardReport struct {
	Ready          bool
	FallbackReason string
	Checks         []e0GateCheck
	EmbeddedABI    *e0ABI
	LiveABI        *mtWifiLiveABI
	LiveDLMRegs    map[string]string
	KallsymsFound  int
	KallsymsMiss   []string
	KernelRelease  string
}

var (
	reDbgMAC      = regexp.MustCompile(`\b[0-9a-fA-F]{2}(?::[0-9a-fA-F]{2}){5}\b`)
	reDbgSecretKV = regexp.MustCompile(`(?i)\b(WPAPSK\d*|Key\d*Str|PassPhrase|Password|PreSharedKey|RadiusKey|Secret|Token)\s*=\s*[^\r\n]*`)
	reDbgSSIDKV   = regexp.MustCompile(`(?i)\b(SSID\d*|ApCliSsid)\s*=\s*[^\r\n]*`)
	reDbgN9Tag    = regexp.MustCompile(`t-neptune-mp-mt7915[^\x00]{0,120}`)
	reDbgN9Date   = regexp.MustCompile(`20\d{12}`)
	reDbgIPv4     = regexp.MustCompile(`\b(?:\d{1,3}\.){3}\d{1,3}\b`)
)

func getCString(b []byte, off int) string {
	if off < 0 || off >= len(b) {
		return ""
	}
	end := bytes.IndexByte(b[off:], 0)
	if end < 0 {
		return string(b[off:])
	}
	return string(b[off : off+end])
}

// extractMtWifiABI parses ELF64 sections of an AArch64 kernel module (e.g. mt_wifi.ko)
// directly in pure Go, producing a complete ABI fingerprint & copy-pasteable JSON block
// so new NX620v firmware builds can be supported in E0 without requiring SSH or Python.
func extractMtWifiABI(koPath string) *mtWifiLiveABI {
	res := &mtWifiLiveABI{
		Path:     koPath,
		Versions: map[string]string{},
	}
	if koPath == "" {
		res.Error = "mt_wifi.ko nao encontrado"
		return res
	}
	st, err := os.Stat(koPath)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	res.SizeBytes = st.Size()

	// Stream hash + scan N9 firmware build tag directly from the file bytes.
	f, err := os.Open(koPath)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, 32<<20))
	if err != nil {
		res.Error = err.Error()
		return res
	}
	h256 := sha256.Sum256(raw)
	hmd5 := md5.Sum(raw)
	res.RefSHA256 = hex.EncodeToString(h256[:])
	res.RefMD5 = hex.EncodeToString(hmd5[:])

	if loc := reDbgN9Tag.FindIndex(raw); loc != nil {
		res.N9BuildTag = string(raw[loc[0]:loc[1]])
		winEnd := min(len(raw), loc[0]+512)
		if dts := reDbgN9Date.FindAll(raw[loc[0]:winEnd], -1); len(dts) > 0 {
			res.N9BuildDate = string(dts[len(dts)-1])
		}
	}

	ef, err := elf.NewFile(bytes.NewReader(raw))
	if err != nil {
		res.Error = "ELF parse error: " + err.Error()
		return res
	}
	defer ef.Close()

	// 1. .modinfo -> vermagic, name, version, srcversion
	refName := ""
	if mi := ef.Section(".modinfo"); mi != nil {
		if mb, err := mi.Data(); err == nil {
			for _, part := range bytes.Split(mb, []byte{0}) {
				s := string(part)
				switch {
				case strings.HasPrefix(s, "vermagic="):
					res.Vermagic = strings.TrimPrefix(s, "vermagic=")
				case strings.HasPrefix(s, "name="):
					refName = strings.TrimPrefix(s, "name=")
				case strings.HasPrefix(s, "version="):
					res.ModVersion = strings.TrimPrefix(s, "version=")
				case strings.HasPrefix(s, "srcversion="):
					res.SrcVersion = strings.TrimPrefix(s, "srcversion=")
				}
			}
		}
	}

	// 2. .gnu.linkonce.this_module -> size, align, name_off, init_off, exit_off
	res.NameOff = 0x18
	res.InitOff = 0x170
	res.ExitOff = 0x318
	if tm := ef.Section(".gnu.linkonce.this_module"); tm != nil {
		res.ThisModuleSize = tm.Size
		res.ThisModuleAlign = tm.Addralign
		if res.ThisModuleAlign == 0 {
			res.ThisModuleAlign = 64
		}
		if tb, err := tm.Data(); err == nil && refName != "" {
			if idx := bytes.Index(tb, append([]byte(refName), 0)); idx >= 0 {
				res.NameOff = idx
			}
		}
	}
	if rtm := ef.Section(".rela.gnu.linkonce.this_module"); rtm != nil {
		if syms, err := ef.Symbols(); err == nil {
			if rb, err := rtm.Data(); err == nil {
				for i := 0; i+24 <= len(rb); i += 24 {
					rOff := binary.LittleEndian.Uint64(rb[i : i+8])
					rInfo := binary.LittleEndian.Uint64(rb[i+8 : i+16])
					symIdx := int(rInfo >> 32)
					if symIdx >= 1 && symIdx <= len(syms) {
						switch syms[symIdx-1].Name {
						case "init_module":
							res.InitOff = rOff
						case "cleanup_module":
							res.ExitOff = rOff
						}
					}
				}
			}
		}
	}

	// 3. __versions -> CRCs for all 16 kernel symbols needed by nx_precal_bridge.c
	if vs := ef.Section("__versions"); vs != nil {
		res.HasModversions = true
		if vb, err := vs.Data(); err == nil {
			allVers := map[string]uint64{}
			for off := 0; off+64 <= len(vb); off += 64 {
				crc := binary.LittleEndian.Uint64(vb[off : off+8])
				nm := getCString(vb[off+8:off+64], 0)
				if nm != "" {
					allVers[nm] = crc
				}
			}
			res.VersionsCount = len(allVers)
			for _, want := range e0NeededKernelSyms {
				if crc, ok := allVers[want]; ok {
					res.Versions[want] = fmt.Sprintf("0x%08x", crc)
				} else {
					res.MissingVersions = append(res.MissingVersions, want)
				}
			}
		}
	}
	return res
}

// evaluateE0Guard evaluates every single E0 fail-safe gate read-only, returning
// structured diagnostics and the exact fallback reason if any check fails.
func (w *Wifi) evaluateE0Guard(liveDLMOut string) *e0GuardReport {
	rep := &e0GuardReport{
		LiveDLMRegs: map[string]string{},
	}
	add := func(gate string, ok bool, detail string) {
		rep.Checks = append(rep.Checks, e0GateCheck{Gate: gate, OK: ok, Detail: detail})
		if !ok && rep.FallbackReason == "" {
			rep.FallbackReason = gate + ": " + detail
		}
	}

	// Gate 1: Embedded E0 bridge + ABI
	koBytes, abi, err := loadE0BridgeAndABI(filepath.Dir(w.st.path))
	if err != nil {
		add("Módulo E0 embutido", false, "ausente ou corrompido ("+err.Error()+")")
	} else {
		rep.EmbeddedABI = abi
		add("Módulo E0 embutido", true, fmt.Sprintf("nx_precal_bridge.ko (%d B) + ABI (%s)", len(koBytes), abi.Vermagic))
	}

	// Gate 2: Kernel release vs vermagic
	if relBytes, err := os.ReadFile("/proc/sys/kernel/osrelease"); err != nil {
		add("Kernel release", false, "não foi possível ler /proc/sys/kernel/osrelease")
	} else {
		rep.KernelRelease = strings.TrimSpace(string(relBytes))
		if abi != nil && rep.KernelRelease != "" && strings.HasPrefix(abi.Vermagic, rep.KernelRelease) {
			add("Kernel release", true, fmt.Sprintf("%s casa com vermagic %q", rep.KernelRelease, abi.Vermagic))
		} else {
			want := "(sem ABI)"
			if abi != nil {
				want = abi.Vermagic
			}
			add("Kernel release", false, fmt.Sprintf("kernel %q diverge do vermagic %q", rep.KernelRelease, want))
		}
	}

	// Gate 3: mt_wifi.ko existence + cryptographic digest + ELF64 ABI extraction
	mtPath := findLocalMtWifiKO()
	if mtPath == "" {
		add("Driver mt_wifi.ko", false, "não encontrado em /lib/modules")
	} else {
		liveABI := extractMtWifiABI(mtPath)
		rep.LiveABI = liveABI
		if liveABI.Error != "" {
			add("Driver mt_wifi.ko", false, liveABI.Error)
		} else if abi == nil {
			add("Driver mt_wifi.ko", false, fmt.Sprintf("SHA-256=%s (sem ABI embutido)", shortHex(liveABI.RefSHA256, 16)))
		} else {
			shaMatch := abi.RefSHA256 == "" || strings.EqualFold(liveABI.RefSHA256, abi.RefSHA256)
			md5Match := abi.RefMD5 == "" || strings.EqualFold(liveABI.RefMD5, abi.RefMD5)
			if shaMatch && md5Match {
				add("Driver mt_wifi.ko", true, fmt.Sprintf("SHA-256 %s… bate 100%% (%s)", shortHex(liveABI.RefSHA256, 16), mtPath))
			} else {
				add("Driver mt_wifi.ko", false, fmt.Sprintf("hash divergente (unidade=%s…, esperado=%s…) — firmware diferente", shortHex(liveABI.RefSHA256, 16), shortHex(abi.RefSHA256, 16)))
			}
		}
		// Gate 4: N9 firmware build date
		if liveABI.N9BuildDate == "" {
			add("Firmware N9 build date", false, "tag N9 não encontrada em mt_wifi.ko")
		} else if liveABI.N9BuildDate == e0ExpectedN9BuildDate {
			add("Firmware N9 build date", true, liveABI.N9BuildDate)
		} else {
			add("Firmware N9 build date", false, fmt.Sprintf("unidade=%s, esperado=%s", liveABI.N9BuildDate, e0ExpectedN9BuildDate))
		}
	}

	// Gate 5: 6-word N9 DLM bypass table signature
	dlmRaw := liveDLMOut
	if dlmRaw == "" {
		var macCmds []string
		for _, e := range e0DLMTableFixed {
			macCmds = append(macCmds, "/usr/sbin/iwpriv rai0 mac "+e.addr)
		}
		macCmds = append(macCmds, "/usr/sbin/iwpriv rai0 mac "+e05GEPAMaskAddr)
		dlmRaw, _ = w.m.run(strings.Join(macCmds, "; "), 10)
	}
	for _, g := range reMacReg.FindAllStringSubmatch(dlmRaw, -1) {
		addr := strings.ToLower(g[1])
		for len(addr) < 8 {
			addr = "0" + addr
		}
		rep.LiveDLMRegs["0x"+addr] = "0x" + strings.ToLower(g[2])
	}
	if verifyE0DLMRegs(dlmRaw) {
		add("Tabela DLM N9 (6 palavras)", true, fmt.Sprintf("assinatura válida · 0x002456ac=%s", or(rep.LiveDLMRegs["0x002456ac"], "--")))
	} else {
		add("Tabela DLM N9 (6 palavras)", false, fmt.Sprintf("assinatura divergente (0x00245698=%s, 0x002456ac=%s)", or(rep.LiveDLMRegs["0x00245698"], "--"), or(rep.LiveDLMRegs["0x002456ac"], "--")))
	}

	// Gate 6: /proc/kallsyms 10 required mt_wifi symbols
	if ksBytes, err := os.ReadFile("/proc/kallsyms"); err != nil {
		add("Símbolos /proc/kallsyms", false, "ilegível ("+err.Error()+")")
	} else {
		_, err := parseKallsymsForE0(string(ksBytes))
		if err == nil {
			rep.KallsymsFound = len(e0WantSyms)
			add("Símbolos /proc/kallsyms", true, fmt.Sprintf("%d/%d símbolos mt_wifi encontrados", len(e0WantSyms), len(e0WantSyms)))
		} else {
			foundSet := map[string]bool{}
			for _, ln := range strings.Split(string(ksBytes), "\n") {
				if f := strings.Fields(ln); len(f) >= 3 {
					foundSet[f[2]] = true
				}
			}
			for _, pair := range e0WantSyms {
				if foundSet[pair[1]] {
					rep.KallsymsFound++
				} else {
					rep.KallsymsMiss = append(rep.KallsymsMiss, pair[1])
				}
			}
			add("Símbolos /proc/kallsyms", false, fmt.Sprintf("%d/%d encontrados (ausentes: %s)", rep.KallsymsFound, len(e0WantSyms), strings.Join(rep.KallsymsMiss, ", ")))
		}
	}

	rep.Ready = rep.FallbackReason == ""
	return rep
}

func shortHex(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

// sanitizeDebugText strips MAC addresses, Wi-Fi PSKs/passwords, SSIDs, and non-RFC1918 public IPv4s
// so the exported Markdown file is always safe to share publicly on GitHub or Telegram.
func sanitizeDebugText(s string) string {
	s = reDbgSecretKV.ReplaceAllString(s, "$1=<REDACTED>")
	s = reDbgSSIDKV.ReplaceAllString(s, "$1=<SSID_REDACTED>")
	macIdx := map[string]string{}
	nextIdx := 1
	s = reDbgMAC.ReplaceAllStringFunc(s, func(m string) string {
		low := strings.ToLower(m)
		if low == "00:00:00:00:00:00" || low == "ff:ff:ff:ff:ff:ff" {
			return m
		}
		if tag, ok := macIdx[low]; ok {
			return tag
		}
		tag := fmt.Sprintf("<MAC_%d>", nextIdx)
		nextIdx++
		macIdx[low] = tag
		return tag
	})
	s = reDbgIPv4.ReplaceAllStringFunc(s, func(ip string) string {
		if strings.HasPrefix(ip, "192.168.") || strings.HasPrefix(ip, "127.") || strings.HasPrefix(ip, "10.") || ip == "0.0.0.0" {
			return ip
		}
		return "<IP_REDACTED>"
	})
	return s
}

var wifiDatAllowlist = map[string]bool{
	"CountryCode": true, "CountryRegion": true, "CountryRegionABand": true,
	"WirelessMode": true, "Channel": true, "AutoChannelSelect": true,
	"HT_BW": true, "HT_EXTCHA": true, "HT_GI": true, "HT_STBC": true,
	"HT_LDPC": true, "HT_TxStream": true, "HT_RxStream": true, "HT_MpduDensity": true,
	"HT_BADecline": true, "HT_AutoBA": true, "HT_BAWinSize": true, "HT_AMSDU": true,
	"VHT_BW": true, "VHT_SGI": true, "VHT_STBC": true, "VHT_LDPC": true, "VHT_BW_SIGNAL": true,
	"IEEE80211H": true, "DfsEnable": true, "RDRegion": true, "DisableCalFree": true,
	"TxPower": true, "TxBurst": true, "MuOfdmaDlEnable": true, "MuOfdmaUlEnable": true,
	"MuMimoDlEnable": true, "MuMimoUlEnable": true, "ETxBfEnCond": true, "ITxBfEn": true,
	"EDCCAEnable": true, "AirtimeFairness": true, "PowerUpenable": true, "SKUenable": true,
	"PERCENTAGEenable": true, "BFBACKOFFenable": true, "G_BAND_256QAM": true,
}

func filterSafeDatLines(raw string) string {
	var out []string
	for _, ln := range strings.Split(raw, "\n") {
		ln = strings.TrimSpace(ln)
		if ln == "" || strings.HasPrefix(ln, "#") {
			continue
		}
		k, v, ok := strings.Cut(ln, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		if wifiDatAllowlist[k] {
			out = append(out, k+"="+strings.TrimSpace(v))
		}
	}
	sort.Strings(out)
	return strings.Join(out, "\n")
}

const wifiDebugMdScript = `
echo "__S_PLAT__"; cat /etc/platform_ver 2>/dev/null || true
echo "__S_VEND__"; cat /etc/vendor_info 2>/dev/null || true
echo "__S_UNAME__"; uname -a 2>/dev/null || true
echo "__S_MODEL__"; tr -d '\0' </proc/device-tree/model 2>/dev/null || true; echo ""
echo "__S_PCI__"; for d in /sys/bus/pci/devices/*; do [ -e "$d/vendor" ] && echo "$(basename "$d") vendor=$(cat "$d/vendor" 2>/dev/null) device=$(cat "$d/device" 2>/dev/null) subsys=$(cat "$d/subsystem_vendor" 2>/dev/null):$(cat "$d/subsystem_device" 2>/dev/null)"; done
echo "__S_UP__"; cat /proc/uptime 2>/dev/null || true
echo "__S_CPU__"; echo "CUR=$(cat /sys/devices/system/cpu/cpu0/cpufreq/scaling_cur_freq 2>/dev/null) GOV=$(cat /sys/devices/system/cpu/cpu0/cpufreq/scaling_governor 2>/dev/null) CORES=$(grep -c '^processor' /proc/cpuinfo 2>/dev/null)"
echo "__S_THERM__"; for z in /sys/class/thermal/thermal_zone*; do t=$(cat "$z/type" 2>/dev/null); v=$(cat "$z/temp" 2>/dev/null); [ -n "$t" ] && [ -n "$v" ] && echo "$t=$v"; done
echo "__S_FAN__"; cat /proc/fan_speed 2>/dev/null || true; for f in /proc/fan-speed/*; do [ -e "$f/rpm" ] && echo "RPM=$(cat "$f/rpm" 2>/dev/null)"; done
echo "__S_HNAT__"; cat /proc/hnat/disabling_hwnat 2>/dev/null || true
echo "__S_IRQ__"; echo "IRQ10_AFF=$(cat /proc/irq/10/smp_affinity 2>/dev/null) QDISC=$(tc qdisc show dev rai0 2>/dev/null | head -n 1)"
grep -E 'mt_wifi|0000:01:00' /proc/interrupts 2>/dev/null || true
echo "__S_NETSTAT__"; for f in tx_bytes rx_bytes tx_packets rx_packets tx_dropped rx_dropped tx_errors rx_errors; do echo "$f=$(cat /sys/class/net/rai0/statistics/$f 2>/dev/null)"; done
echo "__S_RA0__"; echo "state=$(cat /sys/class/net/ra0/operstate 2>/dev/null) flags=$(cat /sys/class/net/ra0/flags 2>/dev/null)"; /usr/sbin/iwpriv ra0 stat 2>/dev/null | head -n 14 || true
echo "__S_MNT__"; mount 2>/dev/null | grep -E 'misc_ro|Wireless' || true
echo "__S_SKU__"; md5sum /var/Wireless/RT2860AP/mt7915-sku.dat /var/Wireless/RT2860AP/mt7915-sku-bf.dat /var/Wireless/RT2860AP/l1profile.dat 2>/dev/null || true
echo "__S_FLAGS__"
echo "T4_PRIMED=$([ -f /tmp/nx620v_160_t4_primed ] && echo 1 || echo 0)"
echo "T4_50=$([ -f /tmp/nx620v_160_t4_primed_cen50 ] && echo 1 || echo 0)"
echo "T4_114=$([ -f /tmp/nx620v_160_t4_primed_cen114 ] && echo 1 || echo 0)"
echo "E0_50=$([ -f /tmp/nx620v_160_e0_primed_cen50 ] && echo 1 || echo 0)"
echo "E0_114=$([ -f /tmp/nx620v_160_e0_primed_cen114 ] && echo 1 || echo 0)"
echo "LOCKED=$([ -d /tmp/nx620v_160.lockdir ] && echo 1 || echo 0)"
echo "__S_MD5__"; md5sum /var/run/misc/misc_ro/0x01A40000 /tmp/nx620v_misc_ro_orig/0x01A40000 2>/dev/null || true
echo "__S_DLM__"; for a in 00245698 0024569c 002456a0 002456a4 002456a8 002456ac 8308e7a0 8309e7a0 820ea0f0 820ea0f8 000240f0 000240f8; do /usr/sbin/iwpriv rai0 mac $a 2>/dev/null | grep -i 'mac:'; done
echo "__S_E2P_KEY__"; for off in 00 04 50 52 62 190 192 194 196 197 198 1c0 1c2 1c4 1c6 1c8 1ca; do /usr/sbin/iwpriv rai0 e2p $off 2>/dev/null | grep -i '0x'; done
echo "__S_E2P_PWR__"; for off in 2a0 2a2 2a4 2a6 2a8 2aa 2ac 2ae 2b0 2b2 2b4 2b6 2b8 2ba 2bc 2be 2c0 2c2 2c4 2c6 2c8 2ca 2cc 2ce 2d0 2d2 2d4 2d6 2d8 2da 2dc 2de 2e0 2e2 2e4 2e6 2e8 2ea 2ec 2ee 2f0 2f2 2f4 2f6 2f8 2fa 2fc 2fe 300 302 304 306 308 30a 34a 34c 34e 350 352 354 356 358 35a 35c 35e 360 362 364 366 368 36a 36c 36e 370 372 374 376; do /usr/sbin/iwpriv rai0 e2p $off 2>/dev/null | grep -i '0x'; done
echo "__S_STAT_PRE__"; /usr/sbin/iwpriv rai0 stat 2>/dev/null || true
echo "__S_DEVINFO__"
MK="NXDBG_$$"
echo "$MK" > /dev/kmsg 2>/dev/null || true
/usr/sbin/iwpriv rai0 show devinfo >/dev/null 2>&1 || true
/usr/sbin/iwpriv rai0 set ShowDfsRDMode=1 >/dev/null 2>&1 || true
/usr/sbin/iwpriv rai0 show stainfo >/dev/null 2>&1 || true
/usr/sbin/iwpriv rai0 show bainfo >/dev/null 2>&1 || true
/usr/sbin/iwpriv rai0 set TxPowerInfo=0 >/dev/null 2>&1 || true
/usr/sbin/iwpriv rai0 set mec_ctrl=0-2 >/dev/null 2>&1 || true
sleep 1
dmesg 2>/dev/null | tail -n 700 | awk -v m="$MK" 'index($0,m){f=1;next} f{print}'
echo "__S_MIB__"
MK2="NXMIB_$$"
echo "$MK2" > /dev/kmsg 2>/dev/null || true
/usr/sbin/iwpriv rai0 show mibinfo >/dev/null 2>&1 || true
/usr/sbin/iwpriv rai0 show amsduinfo >/dev/null 2>&1 || true
/usr/sbin/iwpriv rai0 show wtbl=1 >/dev/null 2>&1 || true
/usr/sbin/iwpriv rai0 show wtbl=2 >/dev/null 2>&1 || true
sleep 1
dmesg 2>/dev/null | tail -n 700 | awk -v m="$MK2" 'index($0,m){f=1;next} f{print}'
echo "__S_STAT__"; /usr/sbin/iwpriv rai0 stat 2>/dev/null || true
echo "__S_MACTBL__"; /usr/sbin/iwpriv rai0 get_mac_table 2>/dev/null || true
echo "__S_DAT__"; cat /var/Wireless/RT2860AP/mt7915.dbdc.b1.dat 2>/dev/null || true
echo "__S_DAT0__"; cat /var/Wireless/RT2860AP/mt7915.dbdc.b0.dat 2>/dev/null || true
echo "__S_STAT160__"; cat /tmp/nx620v_160.status 2>/dev/null || true
echo "__S_LOG160__"; tail -n 120 /tmp/nx620v_160.log 2>/dev/null || true
echo "__S_DMESG__"; dmesg 2>/dev/null | grep -iE 'nx_precal|Directly apply|Bypass load|DPD|DfsSwitch|DfsCac|RDMode|FWCmdTimeout|AutoRate|TxBf|MtCmdChannelSwitch|T/RX stream|E0_UNLOCK|E0_ABORT|assert|Error BandwWidth|Deauth|Disassoc|Kick|Steer|Radar|CSA|APStop|APStart|Timeout|WDT|Hang' | tail -n 220
echo "__S_END__"
`

type eepromAudit struct {
	Source      string
	SizeBytes   int
	AnonSHA256  string
	BlockNonZ   []string
	HeaderDump  string
	Error       string
}

// inspectFactoryEEPROM reads the 32 KB MT7915 EEPROM image in pure Go, zeros MAC bytes
// (0x0004..0x001F) for privacy, summarizes non-zero calibration density per 4 KB block
// (0x0000..0x7FFF), and formats a compact hex dump of 0x0000..0x047F for unit-to-unit diffing.
func inspectFactoryEEPROM(paths ...string) *eepromAudit {
	if len(paths) == 0 {
		paths = []string{"/tmp/nx620v_misc_ro_orig/0x01A40000", "/var/run/misc/misc_ro/0x01A40000"}
	}
	var raw []byte
	var src string
	for _, p := range paths {
		if b, err := os.ReadFile(p); err == nil && len(b) > 0 {
			raw = b
			src = p
			break
		}
	}
	if len(raw) == 0 {
		return &eepromAudit{Error: "EEPROM 0x01A40000 não acessível localmente"}
	}
	clean := append([]byte(nil), raw...)
	// Zero device MAC address bytes (0x0004..0x001F) so hashes/dumps never identify a unit's MAC.
	for i := 0x04; i < min(0x20, len(clean)); i++ {
		clean[i] = 0
	}
	sum := sha256.Sum256(clean)
	blocks := []string{}
	const blkSize = 4096
	for off := 0; off < len(clean); off += blkSize {
		end := min(len(clean), off+blkSize)
		nz := 0
		for _, v := range clean[off:end] {
			if v != 0 && v != 0xff {
				nz++
			}
		}
		blocks = append(blocks, fmt.Sprintf("0x%04X..0x%04X: %d/%d B úteis", off, end-1, nz, end-off))
	}
	var dump strings.Builder
	dumpEnd := min(0x0480, len(clean))
	for off := 0; off < dumpEnd; off += 16 {
		end := min(dumpEnd, off+16)
		allZero := true
		for _, v := range clean[off:end] {
			if v != 0 {
				allZero = false
				break
			}
		}
		if allZero {
			continue
		}
		fmt.Fprintf(&dump, "%04x:", off)
		for _, v := range clean[off:end] {
			fmt.Fprintf(&dump, " %02x", v)
		}
		dump.WriteByte('\n')
	}
	return &eepromAudit{
		Source:     src,
		SizeBytes:  len(clean),
		AnonSHA256: hex.EncodeToString(sum[:]),
		BlockNonZ:  blocks,
		HeaderDump: strings.TrimSpace(dump.String()),
	}
}

type debugClientRow struct {
	Label   string
	Mode    string
	BW      string
	NSS     string
	MCS     string
	PhyMbps int
	RSSI    string
	MinRSSI int
	Spread  int
	HasRSSI bool
	RawLine string
}

var (
	reStaMAC  = regexp.MustCompile(`([0-9a-fA-F]{2}(?::[0-9a-fA-F]{2}){5})`)
	reStaBW   = regexp.MustCompile(`\b(160M|80M|40M|20M)\b`)
	reStaMode = regexp.MustCompile(`\b(HE_SU|HE_MU|HE_EXT|HE|VHT|HTMIX|HTGF|OFDM|CCK)\b`)
	reStaMCS  = regexp.MustCompile(`\b(?:MCS|M)[\s:=]*(\d{1,2})\b`)
	reStaNSS  = regexp.MustCompile(`\b([1-4])\s*S\b`)
	reStaRSSI = regexp.MustCompile(`(-\d{1,3})\s*/\s*(-\d{1,3})(?:\s*/\s*(-\d{1,3}))?(?:\s*/\s*(-\d{1,3}))?`)
	reStaRate = regexp.MustCompile(`\b(\d{2,4})\s*M(?:bps)?\b`)
)

func parseDebugClients(macTbl, devAndSta string) []debugClientRow {
	seen := map[string]int{}
	var rows []debugClientRow
	scan := func(src string) {
		for _, ln := range strings.Split(src, "\n") {
			m := reStaMAC.FindString(ln)
			if m == "" {
				continue
			}
			low := strings.ToLower(m)
			if low == "00:00:00:00:00:00" || low == "ff:ff:ff:ff:ff:ff" {
				continue
			}
			// Skip AP BSSID/devinfo lines that don't look like station rows
			if strings.Contains(ln, "wdev(") || strings.Contains(ln, "BSSID") || strings.Contains(ln, "OwnMac") {
				continue
			}
			idx, exists := seen[low]
			if !exists {
				idx = len(rows)
				seen[low] = idx
				rows = append(rows, debugClientRow{Label: fmt.Sprintf("Cliente #%d", idx+1)})
			}
			r := &rows[idx]
			if r.Mode == "" {
				if v := reStaMode.FindString(ln); v != "" {
					r.Mode = v
				}
			}
			if r.BW == "" {
				if v := reStaBW.FindString(ln); v != "" {
					r.BW = v
				}
			}
			if r.NSS == "" {
				if g := reStaNSS.FindStringSubmatch(ln); len(g) > 1 {
					r.NSS = g[1] + "S"
				}
			}
			if r.MCS == "" {
				if g := reStaMCS.FindStringSubmatch(ln); len(g) > 1 {
					r.MCS = "MCS" + g[1]
				}
			}
			if r.PhyMbps == 0 {
				for _, g := range reStaRate.FindAllStringSubmatch(ln, -1) {
					if v, err := strconv.Atoi(g[1]); err == nil && v >= 20 && v <= 4804 && v != 160 && v != 80 && v != 40 {
						r.PhyMbps = v
						break
					}
				}
			}
			if !r.HasRSSI {
				if g := reStaRSSI.FindStringSubmatch(ln); len(g) >= 3 {
					var vals []int
					var parts []string
					for _, rawV := range g[1:] {
						if rawV == "" {
							continue
						}
						parts = append(parts, rawV)
						// Ignore unused antenna chains reporting noise floor (<= -90 dBm on 2x2 DBDC)
						if n, err := strconv.Atoi(rawV); err == nil && n < 0 && n > -90 {
							vals = append(vals, n)
						}
					}
					if len(vals) > 0 {
						r.HasRSSI = true
						r.RSSI = strings.Join(parts, " / ") + " dBm"
						minV, maxV := vals[0], vals[0]
						for _, v := range vals[1:] {
							if v < minV {
								minV = v
							}
							if v > maxV {
								maxV = v
							}
						}
						r.MinRSSI = minV
						r.Spread = maxV - minV
					}
				}
			}
			if r.RawLine == "" {
				r.RawLine = sanitizeDebugText(strings.TrimSpace(ln))
			}
		}
	}
	scan(macTbl)
	scan(devAndSta)
	return rows
}

func splitDebugSections(raw string) map[string]string {
	out := map[string]string{}
	cur := ""
	var buf []string
	flush := func() {
		if cur != "" {
			out[cur] = strings.TrimSpace(strings.Join(buf, "\n"))
		}
		buf = nil
	}
	for _, ln := range strings.Split(raw, "\n") {
		tr := strings.TrimSpace(ln)
		if strings.HasPrefix(tr, "__S_") && strings.HasSuffix(tr, "__") {
			flush()
			if tr == "__S_END__" {
				cur = ""
				continue
			}
			cur = strings.TrimSuffix(strings.TrimPrefix(tr, "__S_"), "__")
			continue
		}
		if cur != "" {
			buf = append(buf, ln)
		}
	}
	flush()
	return out
}

func (w *Wifi) BuildDebugMarkdown() (string, string, error) {
	raw, err := w.m.run(wifiDebugMdScript, 25)
	if err != nil && strings.TrimSpace(raw) == "" {
		return "", "", err
	}
	sec := splitDebugSections(raw)
	guard := w.evaluateE0Guard(sec["DLM"])

	// Update cached fallback reason if E0 is not ready.
	w.mu.Lock()
	if !guard.Ready {
		w.e0FallbackReason = guard.FallbackReason
	} else {
		w.e0FallbackReason = ""
	}
	w.mu.Unlock()

	ts := time.Now().UTC()
	fname := fmt.Sprintf("nx620v-wifi-160mhz-debug-%s.md", ts.Format("20060102-150405"))
	e2pAudit := inspectFactoryEEPROM()
	md := renderWifiDebugMarkdown(ts, sec, guard, e2pAudit)
	return fname, md, nil
}

func fmtVal(v any) string {
	if v == nil {
		return "--"
	}
	s := strings.TrimSpace(fmt.Sprintf("%v", v))
	if s == "" || s == "<nil>" {
		return "--"
	}
	return s
}

func renderWifiDebugMarkdown(ts time.Time, sec map[string]string, guard *e0GuardReport, e2pAudit ...*eepromAudit) string {
	var b strings.Builder
	var eAudit *eepromAudit
	if len(e2pAudit) > 0 {
		eAudit = e2pAudit[0]
	}

	// Parse key derived metrics
	drv := parseDevinfo(sec["DEVINFO"])
	statPre := parseIwStat(sec["STAT_PRE"])
	stat := parseIwStat(sec["STAT"])
	mib := parseMib(sec["MIB"])
	wtbl := parseWtbl(sec["MIB"])
	staParsed := parseSta(sec["DEVINFO"], true)
	flags := sec["FLAGS"]
	hasFlag := func(k string) bool { return strings.Contains(flags, k+"=1") }
	e0Active := hasFlag("E0_50") || hasFlag("E0_114")
	calMode := "NONE"
	if e0Active {
		calMode = "E0"
	}

	e2p := map[string]string{}
	for _, g := range reE2P.FindAllStringSubmatch(sec["E2P_KEY"], -1) {
		e2p[strings.ToLower(g[1])] = "0x" + strings.ToUpper(g[2][2:])
	}
	hwRegs := map[string]string{}
	for _, g := range reMacReg.FindAllStringSubmatch(sec["DLM"], -1) {
		addr := strings.ToLower(g[1])
		for len(addr) < 8 {
			addr = "0" + addr
		}
		hwRegs["0x"+addr] = "0x" + strings.ToLower(g[2])
	}
	datKV := keyValues(sec["DAT"])
	netStat := map[string]string{}
	for _, ln := range strings.Split(sec["NETSTAT"], "\n") {
		if k, v, ok := strings.Cut(strings.TrimSpace(ln), "="); ok {
			netStat[k] = strings.TrimSpace(v)
		}
	}
	clients := parseDebugClients(sec["MACTBL"], sec["DEVINFO"])
	tmpfsOn := strings.Contains(sec["MNT"], "tmpfs on /var/run/misc/misc_ro")
	hwnatOff := strings.TrimSpace(sec["HNAT"]) == "1"
	rdSilence := strings.Contains(sec["DEVINFO"], "RDMode[0]=1") || strings.Contains(sec["DEVINFO"], "RD_SILENCE_MODE")

	// Header
	fmt.Fprintf(&b, "# NX620v Suite — Relatório Técnico Wi-Fi 5 GHz / 160 MHz & ABI E0\n\n")
	fmt.Fprintf(&b, "- **Gerado em (UTC):** `%s`\n", ts.Format(time.RFC3339))
	fmt.Fprintf(&b, "- **Versão `nx-router`:** `%s`\n", version)
	fmt.Fprintf(&b, "- **Modo de calibração atual:** `%s` · **Driver 5 GHz:** `%s` (`CH %s`, `cen=%s`, `raw=%s`)\n",
		calMode, fmtVal(drv["bw"]), fmtVal(drv["channel"]), fmtVal(drv["cen_ch"]), fmtVal(drv["bw_raw"]))
	fmt.Fprintf(&b, "- **Privacidade:** MACs, SSIDs, senhas/PSKs e IPs públicos foram redigidos automaticamente. Seguro para compartilhar no GitHub ou Telegram.\n\n")

	// Section 1: Automatic >1 Gbps Bottleneck Triage
	fmt.Fprintf(&b, "## 1. Triagem Automática de Gargalos (> 1 Gbps & E0)\n\n")
	fmt.Fprintf(&b, "| Verificação | Status | Evidência / Diagnóstico |\n")
	fmt.Fprintf(&b, "| :--- | :---: | :--- |\n")

	row := func(name, status, detail string) {
		fmt.Fprintf(&b, "| %s | **%s** | %s |\n", name, status, strings.ReplaceAll(detail, "|", "/"))
	}

	if boolean(drv["is_160mhz"]) {
		row("Largura 160 MHz no driver", "OK", fmt.Sprintf("`%v` ativo no canal `%v` (`cen=%v`)", drv["bw_raw"], drv["channel"], drv["cen_ch"]))
	} else {
		row("Largura 160 MHz no driver", "FALHA", fmt.Sprintf("Rádio em `%v` (`CH %v`) — 80 MHz limita clientes 2×2 a ~650–850 Mbps reais.", or(str(drv["bw"]), "desconhecido"), or(str(drv["channel"]), "--")))
	}

	switch calMode {
	case "E0":
		row("Calibração SRAM N9 (E0)", "OK", fmt.Sprintf("`E0` ativo (`E0_50=%v`, `E0_114=%v`, `0x002456ac=%s`).", hasFlag("E0_50"), hasFlag("E0_114"), or(hwRegs["0x002456ac"], "--")))
	default:
		reason := "Calibração E0 não aplicada neste boot — em boot frio 160 MHz sem E0, o TX PER explode."
		if guard != nil && !guard.Ready && guard.FallbackReason != "" {
			reason = "E0 indisponível neste firmware — motivo: " + guard.FallbackReason
		}
		row("Calibração SRAM N9 (E0)", "FALHA", reason)
	}

	if strings.EqualFold(hwRegs["0x002456ac"], "0x00000000") {
		row("Máscara DPD 5G ePA (`0x002456ac`)", "OK", "`0x00000000` (destravada em RAM pelo E0).")
	} else if hwRegs["0x002456ac"] != "" {
		row("Máscara DPD 5G ePA (`0x002456ac`)", "AVISO", fmt.Sprintf("`%s` (valor de fábrica `0x00000020` — esperado em 80 MHz).", hwRegs["0x002456ac"]))
	}

	if strings.HasSuffix(e2p["0x0197"], "00") && tmpfsOn {
		row("EEPROM RAM (`eTSSI` + `tmpfs`)", "OK", fmt.Sprintf("`tmpfs` montado · `e2p[0x197]=%s` (eTSSI OFF) · `e2p[0x52]=%s` · `e2p[0x190]=%s`.", e2p["0x0197"], or(e2p["0x0052"], "--"), or(e2p["0x0190"], "--")))
	} else {
		row("EEPROM RAM (`eTSSI` + `tmpfs`)", "AVISO", fmt.Sprintf("`tmpfs=%v` · `e2p[0x197]=%s` (eTSSI ativo pode causar oscilação em 160 MHz).", tmpfsOn, or(e2p["0x0197"], "--")))
	}

	if rdSilence {
		row("Estado DFS (`RDMode`)", "FALHA", "Rádio em `RD_SILENCE_MODE` (CAC DFS ainda em andamento ou radar detectado — sem transmissão).")
	} else {
		row("Estado DFS (`RDMode`)", "OK", "Fora de silêncio DFS (transmissão liberada).")
	}

	if txPer, ok := stat["tx_per_pct"].(float64); ok {
		stLabel := "OK"
		note := fmt.Sprintf("TX PER `%.1f%%` (`ok=%v`, `fail=%v`) — link limpo.", txPer, stat["tx_success"], stat["tx_fail"])
		if txPer > 10 {
			stLabel = "FALHA"
			note = fmt.Sprintf("TX PER alto (`%.1f%%`) — típico de distância/parede, interferência ou DPD não calibrado.", txPer)
		} else if txPer > 5 {
			stLabel = "AVISO"
			note = fmt.Sprintf("TX PER moderado (`%.1f%%`) — pode derrubar MCS10/11 para MCS7/8.", txPer)
		}
		row("Taxa de erro TX (PER%)", stLabel, note)
	}

	if util, ok := stat["channel_util_pct"].(int); ok {
		stLabel := "OK"
		if util >= 40 {
			stLabel = "FALHA"
		} else if util >= 20 {
			stLabel = "AVISO"
		}
		row("Ocupação do canal 5 GHz", stLabel, fmt.Sprintf("`%d%%` (`Phy_Reset_Cnt=%s`).", util, fmtVal(stat["phy_resets"])))
	}

	if tempC, ok := stat["temp_c"].(int); ok {
		stLabel := "OK"
		if tempC >= 82 {
			stLabel = "FALHA"
		} else if tempC >= 74 {
			stLabel = "AVISO"
		}
		row("Temperatura MT7915", stLabel, fmt.Sprintf("`%d °C`.", tempC))
	}

	if hwnatOff {
		row("Aceleração HWNAT", "AVISO", "`disabling_hwnat=1` (HWNAT desligado — aumenta carga de CPU em tráfego > 1 Gbps).")
	} else {
		row("Aceleração HWNAT", "OK", "`disabling_hwnat=0` (ativo).")
	}

	macTweaksOK := firstOf(datKV["HT_MpduDensity"]) == "0" && firstOf(datKV["MuOfdmaDlEnable"]) == "0" && firstOf(datKV["MuMimoDlEnable"]) == "0" && firstOf(datKV["TxBurst"]) == "0"
	if macTweaksOK {
		row("Otimizações MAC 160 MHz", "OK", "`HT_MpduDensity=0`, `MuOfdmaDlEnable=0`, `MuMimoDlEnable=0`, `TxBurst=0`, `DisableCalFree=" + or(firstOf(datKV["DisableCalFree"]), "--") + "`.")
	} else {
		row("Otimizações MAC 160 MHz", "AVISO", fmt.Sprintf("Config atual: `HT_MpduDensity=%s`, `MuOfdmaDlEnable=%s`, `MuMimoDlEnable=%s`, `TxBurst=%s`.", or(firstOf(datKV["HT_MpduDensity"]), "--"), or(firstOf(datKV["MuOfdmaDlEnable"]), "--"), or(firstOf(datKV["MuMimoDlEnable"]), "--"), or(firstOf(datKV["TxBurst"]), "--")))
	}

	// Client capability triage (critical for explaining <1 Gbps!)
	if len(clients) == 0 {
		row("Clientes 5 GHz conectados", "AVISO", "Nenhum cliente conectado em `rai0` no momento da coleta — conecte o dispositivo de teste no 5 GHz e gere novamente para auditar BW/NSS/MCS/RSSI.")
	} else {
		any160 := false
		var issues []string
		for _, c := range clients {
			if c.BW == "160M" {
				any160 = true
			} else if c.BW != "" {
				issues = append(issues, fmt.Sprintf("%s negociou apenas `%s` (não 160 MHz)", c.Label, c.BW))
			}
			if c.NSS == "1S" {
				issues = append(issues, fmt.Sprintf("%s está em `1S` (1×1, teto ~600–800 Mbps)", c.Label))
			}
			if c.HasRSSI && c.MinRSSI < -62 {
				issues = append(issues, fmt.Sprintf("%s com sinal fraco (`%s` — MCS10/11 exige > -58 dBm)", c.Label, c.RSSI))
			}
			if c.HasRSSI && c.Spread >= 10 {
				issues = append(issues, fmt.Sprintf("%s com desequilíbrio de antenas (`Δ=%d dB` em `%s`)", c.Label, c.Spread, c.RSSI))
			}
		}
		if any160 && len(issues) == 0 {
			row("Capacidade dos clientes 5 GHz", "OK", fmt.Sprintf("%d cliente(s) conectado(s) com 160 MHz e sinal saudável.", len(clients)))
		} else {
			msg := strings.Join(issues, "; ")
			if msg == "" {
				msg = fmt.Sprintf("%d cliente(s) conectado(s) — verifique a tabela da Seção 4.", len(clients))
			}
			row("Capacidade dos clientes 5 GHz", "AVISO", msg)
		}
	}

	if dropped := atoi(netStat["tx_dropped"]); dropped > 100 {
		row("Descartes `rai0` (`tx_dropped`)", "AVISO", fmt.Sprintf("`tx_dropped=%s`, `tx_errors=%s`, `rx_dropped=%s`.", netStat["tx_dropped"], netStat["tx_errors"], netStat["rx_dropped"]))
	} else {
		row("Descartes `rai0` (`tx_dropped`)", "OK", fmt.Sprintf("`tx_dropped=%s`, `tx_errors=%s`, `rx_dropped=%s`.", or(netStat["tx_dropped"], "0"), or(netStat["tx_errors"], "0"), or(netStat["rx_dropped"], "0")))
	}
	// Instantaneous 2s delta (between STAT_PRE and STAT)
	if statPre["tx_success"] != nil && stat["tx_success"] != nil {
		dTxOk := max(0, integer(stat["tx_success"])-integer(statPre["tx_success"]))
		dTxFail := max(0, integer(stat["tx_fail"])-integer(statPre["tx_fail"]))
		dRxOk := max(0, integer(stat["rx_success"])-integer(statPre["rx_success"]))
		dRxCrc := max(0, integer(stat["rx_crc"])-integer(statPre["rx_crc"]))
		dPhy := max(0, integer(stat["phy_resets"])-integer(statPre["phy_resets"]))
		if dTxOk+dTxFail > 0 {
			dPer := 100.0 * float64(dTxFail) / float64(dTxOk+dTxFail)
			stLbl := "OK"
			if dPer > 10 {
				stLbl = "FALHA"
			} else if dPer > 5 {
				stLbl = "AVISO"
			}
			row("Delta instantâneo (~2 s)", stLbl, fmt.Sprintf("`ΔTX_PER=%.1f%%` (`Δok=%d`, `Δfail=%d`), `ΔRX=%d` (`Δcrc=%d`), `ΔPhyReset=%d`.", dPer, dTxOk, dTxFail, dRxOk, dRxCrc, dPhy))
		}
	}
	// MIB BW distribution & CCA interference check
	if len(mib) > 0 {
		tx20, tx40, tx80, tx160 := integer(mib["tx_20m_cnt"]), integer(mib["tx_40m_cnt"]), integer(mib["tx_80m_cnt"]), integer(mib["tx_160m_cnt"])
		totTx := tx20 + tx40 + tx80 + tx160
		if totTx > 0 && boolean(drv["is_160mhz"]) {
			pct160 := 100.0 * float64(tx160) / float64(totTx)
			stLbl := "OK"
			if pct160 < 50 {
				stLbl = "AVISO"
			}
			row("Distribuição TX BW (MIB)", stLbl, fmt.Sprintf("160M=`%.1f%%` (`20M=%d`, `40M=%d`, `80M=%d`, `160M=%d`) · `AMPDU PER=%v%%` · `MPDUs/AMPDU=%v`.",
				pct160, tx20, tx40, tx80, tx160, fmtVal(mib["ampdu_mpdu_per_pct"]), fmtVal(mib["mpdus_per_ampdu"])))
		}
	}
	b.WriteString("\n")

	// Section 2: E0 Guard & Firmware / Kernel ABI Fingerprint
	fmt.Fprintf(&b, "## 2. Guarda E0 & Fingerprint de Firmware / Kernel (Suporte Multi-Firmware)\n\n")
	if guard != nil {
		fmt.Fprintf(&b, "- **Veredito da Guarda E0:** `%s`\n", map[bool]string{true: "APROVADO (pronto para E0)", false: "BLOQUEADO — " + guard.FallbackReason}[guard.Ready])
		vendOneLine := strings.Join(strings.Fields(strings.ReplaceAll(sec["VEND"], "\n", " · ")), " ")
		fmt.Fprintf(&b, "- **Plataforma / Vendor:** `%s` · `%s`\n", strings.TrimSpace(sec["PLAT"]), vendOneLine)
		fmt.Fprintf(&b, "- **Kernel (`uname -a`):** `%s`\n", strings.TrimSpace(sec["UNAME"]))
		if m := strings.TrimSpace(sec["MODEL"]); m != "" {
			fmt.Fprintf(&b, "- **Device-Tree Model:** `%s`\n", m)
		}
		if pci := strings.TrimSpace(sec["PCI"]); pci != "" {
			fmt.Fprintf(&b, "- **PCI Wi-Fi:** `%s`\n", strings.ReplaceAll(pci, "\n", " ; "))
		}
		b.WriteString("\n| Gate da Guarda E0 | Resultado | Detalhe |\n| :--- | :---: | :--- |\n")
		for _, ck := range guard.Checks {
			st := "FALHA"
			if ck.OK {
				st = "PASS"
			}
			fmt.Fprintf(&b, "| %s | **%s** | %s |\n", ck.Gate, st, strings.ReplaceAll(ck.Detail, "|", "/"))
		}
		b.WriteString("\n")
	}

	// Section 3: MT7915 N9 DLM, TPC/ETBF & EEPROM Hardware Registers
	fmt.Fprintf(&b, "## 3. Registradores de Hardware (N9 DLM, TPC/ETBF & EEPROM RAM)\n\n")
	fmt.Fprintf(&b, "### Tabela de Bypass DLM N9 (`0x00245698..0x002456AC`)\n\n")
	fmt.Fprintf(&b, "| Endereço | Esperado (E0) | Lido ao Vivo | Status |\n| :--- | :--- | :--- | :---: |\n")
	for _, exp := range e0DLMTableFixed {
		got := or(hwRegs["0x"+exp.addr], "--")
		want := fmt.Sprintf("0x%08x", exp.val)
		st := "DIFF"
		if strings.EqualFold(got, want) {
			st = "MATCH"
		}
		fmt.Fprintf(&b, "| `0x%s` | `%s` | `%s` | **%s** |\n", exp.addr, want, got, st)
	}
	maskGot := or(hwRegs["0x"+e05GEPAMaskAddr], "--")
	maskSt := "DIFF"
	if strings.EqualFold(maskGot, "0x00000000") {
		maskSt = "UNLOCKED (E0)"
	} else if strings.EqualFold(maskGot, "0x00000020") {
		maskSt = "FACTORY (80M)"
	}
	fmt.Fprintf(&b, "| `0x%s` | `0x00000000` (E0) / `0x00000020` (fábrica) | `%s` | **%s** |\n\n", e05GEPAMaskAddr, maskGot, maskSt)

	fmt.Fprintf(&b, "### Registradores TPC / ETBF & EEPROM Chave\n\n```text\n")
	for _, k := range []string{"0x8308e7a0", "0x8309e7a0", "0x820ea0f0", "0x820ea0f8", "0x000240f0", "0x000240f8"} {
		fmt.Fprintf(&b, "%s = %s\n", k, or(hwRegs[k], "--"))
	}
	fmt.Fprintf(&b, "--- EEPROM Key Regs (RAM) ---\n%s\n", or(sec["E2P_KEY"], "(vazio)"))
	fmt.Fprintf(&b, "--- EEPROM MD5 (tmpfs vs orig) ---\n%s\n", or(sec["MD5"], "(vazio)"))
	fmt.Fprintf(&b, "--- SKU / Profile MD5 ---\n%s\n", or(sec["SKU"], "(vazio)"))
	fmt.Fprintf(&b, "--- Térmica & Cooler ---\n%s\n%s\n", or(sec["THERM"], "(vazio)"), or(sec["FAN"], "(vazio)"))
	fmt.Fprintf(&b, "--- CPU / HWNAT / IRQ / QDISC ---\n%s\nHWNAT_DISABLED=%s\n%s\n", sec["CPU"], or(sec["HNAT"], "--"), sec["IRQ"])
	fmt.Fprintf(&b, "--- rai0 /sys/class/net statistics ---\n%s\n", sec["NETSTAT"])
	fmt.Fprintf(&b, "--- ra0 (2.4 GHz) status ---\n%s\n", or(sec["RA0"], "(vazio)"))
	fmt.Fprintf(&b, "```\n\n")

	if len(mib) > 0 || len(wtbl) > 0 {
		fmt.Fprintf(&b, "### MIB Band 0 (CCA / OBSS / TX BW / AMPDU) & WTBL\n\n```text\n")
		if len(mib) > 0 {
			if j, err := json.MarshalIndent(mib, "", "  "); err == nil {
				fmt.Fprintf(&b, "=== MIB Band 0 ===\n%s\n", string(j))
			}
		}
		if len(wtbl) > 0 {
			if j, err := json.MarshalIndent(wtbl, "", "  "); err == nil {
				fmt.Fprintf(&b, "=== WTBL (Link PHY / TxBF / BA / AMSDU / Rates) ===\n%s\n", string(j))
			}
		}
		fmt.Fprintf(&b, "```\n\n")
	}

	// Section 4: Connected 5 GHz Clients & RF Link Telemetry
	fmt.Fprintf(&b, "## 4. Clientes 5 GHz Conectados & Telemetria RF (Anonimizados)\n\n")
	if len(staParsed) > 0 {
		fmt.Fprintf(&b, "| Cliente (WCID) | Modo | TX/RX BW | TX/RX MCS | TX/RX GI | TX/RX PHY (Mbps) | RSSI Cadeias |\n")
		fmt.Fprintf(&b, "| :--- | :--- | :---: | :---: | :---: | :---: | :--- |\n")
		for i, c := range staParsed {
			fmt.Fprintf(&b, "| Cliente #%d (`wcid=%v`) | `%v` | `%v / %v` | `%v / %v` | `%v / %v` | `%v / %v` | `%v dBm` |\n",
				i+1, fmtVal(c["wcid"]), fmtVal(c["phy_mode"]), fmtVal(c["tx_bw"]), fmtVal(c["rx_bw"]),
				fmtVal(c["tx_mcs"]), fmtVal(c["rx_mcs"]), fmtVal(c["tx_gi"]), fmtVal(c["rx_gi"]),
				fmtVal(c["tx_phy_mbps"]), fmtVal(c["rx_phy_mbps"]), fmtVal(c["rssi_chains"]))
		}
		b.WriteString("\n")
	} else if len(clients) > 0 {
		fmt.Fprintf(&b, "| Cliente | Modo | BW | NSS | MCS | PHY (Mbps) | RSSI (Antenas) | Δ Antenas |\n")
		fmt.Fprintf(&b, "| :--- | :--- | :---: | :---: | :---: | :---: | :--- | :---: |\n")
		for _, c := range clients {
			phy := "--"
			if c.PhyMbps > 0 {
				phy = strconv.Itoa(c.PhyMbps)
			}
			sp := "--"
			if c.HasRSSI {
				sp = fmt.Sprintf("%d dB", c.Spread)
			}
			fmt.Fprintf(&b, "| %s | `%s` | `%s` | `%s` | `%s` | `%s` | `%s` | `%s` |\n",
				c.Label, or(c.Mode, "--"), or(c.BW, "--"), or(c.NSS, "--"), or(c.MCS, "--"), phy, or(c.RSSI, "--"), sp)
		}
		b.WriteString("\n")
	} else {
		fmt.Fprintf(&b, "_Nenhum cliente 5 GHz listado em `get_mac_table` / `stainfo` no momento da coleta._\n\n")
	}
	fmt.Fprintf(&b, "<details>\n<summary>Saída bruta sanitizada: iwpriv rai0 stat + get_mac_table + devinfo/stainfo/bainfo/TxPowerInfo + MIB/AMSDU/WTBL</summary>\n\n```text\n")
	fmt.Fprintf(&b, "=== iwpriv rai0 stat ===\n%s\n\n", sanitizeDebugText(sec["STAT"]))
	fmt.Fprintf(&b, "=== iwpriv rai0 get_mac_table ===\n%s\n\n", sanitizeDebugText(sec["MACTBL"]))
	fmt.Fprintf(&b, "=== devinfo / RDMode / stainfo / bainfo / TxPowerInfo / mec_ctrl ===\n%s\n\n", sanitizeDebugText(sec["DEVINFO"]))
	fmt.Fprintf(&b, "=== mibinfo / amsduinfo / wtbl ===\n%s\n", sanitizeDebugText(sec["MIB"]))
	fmt.Fprintf(&b, "```\n</details>\n\n")

	// Section 5: Driver Config (.dat allowlist), EEPROM Power Tables & apply160 Logs
	fmt.Fprintf(&b, "## 5. Configuração 5 GHz / 2.4 GHz (Sanitizada), EEPROM RF & Logs de Quedas/Calibração\n\n")
	fmt.Fprintf(&b, "<details>\n<summary>Parâmetros relevantes de mt7915.dbdc.b1.dat (5 GHz) e b0.dat (2.4 GHz) — sem SSID/PSK</summary>\n\n```ini\n# 5 GHz (rai0)\n%s\n\n# 2.4 GHz (ra0)\n%s\n```\n</details>\n\n", filterSafeDatLines(sec["DAT"]), filterSafeDatLines(sec["DAT0"]))
	fmt.Fprintf(&b, "<details>\n<summary>Tabelas de potência / backoff EEPROM (0x2a0..0x30a e 0x34a..0x376)</summary>\n\n```text\n%s\n```\n</details>\n\n", or(sec["E2P_PWR"], "(vazio)"))
	if eAudit != nil {
		fmt.Fprintf(&b, "<details>\n<summary>Auditoria de EEPROM de Fábrica 32 KB (MACs zerados — Pre-Cal / TSSI / PA para comparação entre unidades)</summary>\n\n```text\n")
		if eAudit.Error != "" {
			fmt.Fprintf(&b, "%s\n", eAudit.Error)
		} else {
			fmt.Fprintf(&b, "source=%s size=%d anon_sha256=%s\n", eAudit.Source, eAudit.SizeBytes, eAudit.AnonSHA256)
			fmt.Fprintf(&b, "--- Densidade por bloco 4 KB (0x0000..0x7FFF) ---\n%s\n", strings.Join(eAudit.BlockNonZ, "\n"))
			fmt.Fprintf(&b, "--- Dump RF 0x0000..0x047F (linhas não-zero, MAC 0x04..0x1F zerado) ---\n%s\n", eAudit.HeaderDump)
		}
		fmt.Fprintf(&b, "```\n</details>\n\n")
	}
	fmt.Fprintf(&b, "<details>\n<summary>Status, Log de apply160 (/tmp/nx620v_160.log) e dmesg filtrado (E0/DPD/DFS/Quedas/Deauth/Radar)</summary>\n\n```text\n")
	fmt.Fprintf(&b, "=== /tmp/nx620v_160.status ===\n%s\n\n", sanitizeDebugText(sec["STAT160"]))
	fmt.Fprintf(&b, "=== /tmp/nx620v_160.log ===\n%s\n\n", sanitizeDebugText(sec["LOG160"]))
	fmt.Fprintf(&b, "=== dmesg (E0/DPD/DFS/Deauth/Disassoc/Radar/CSA/AutoRate) ===\n%s\n", sanitizeDebugText(sec["DMESG"]))
	fmt.Fprintf(&b, "```\n</details>\n\n")

	// Section 6: Copy-pasteable JSON ABI block for supporting new firmwares!
	fmt.Fprintf(&b, "## 6. Bloco JSON de ABI Extraído de `mt_wifi.ko` (para suporte a novos firmwares)\n\n")
	if guard != nil && guard.LiveABI != nil {
		if j, err := json.MarshalIndent(guard.LiveABI, "", "  "); err == nil {
			fmt.Fprintf(&b, "<details>\n<summary>Expandir ABI JSON completo extraído via ELF64 (16 CRCs de __versions + offsets de struct module)</summary>\n\n```json\n%s\n```\n</details>\n", string(j))
		}
	} else {
		fmt.Fprintf(&b, "_`mt_wifi.ko` não foi encontrado nesta unidade para extração ELF64._\n")
	}

	return b.String()
}
