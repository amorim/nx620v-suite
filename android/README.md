# NX620v Suite — Native Android App (Kotlin + Jetpack Compose + Material 3)

Standalone Android APK that controls the **TP-Link NX620v** (`Quectel RG500L-EU` / MediaTek T750) directly over LAN — no PC backend required.

## Architecture

- **100% SSH Telemetry (`ModemRepository` & `SshBridge`)**: Single persistent JSch shell channel with marker framing, BusyBox `ash` builtins, automatic `mp_clnt` orphan cleanup (`MP_CLNT_CLEANUP_SH`), and safe AT execution via `/usr/sbin/mobile_cli send_at_cmd` (never `mipc_wan_cli --at_cmd`). Zero periodic TR-181 logins, so the TP-Link web GUI never gets logged out.
- **Ephemeral TP-Link GDPR HTTP Client (`TPLinkGdprClient`)**: Native Kotlin implementation of `/cgi_gdpr?9` (AES-128-CBC + RSA-512 nopad + MD5) used only on-demand (SSH auto-enable, Antenna switch, Privacy, DM Runner, SMS/USSD). Every operation automatically calls `/cgi/logout` on completion and detects concurrent web sessions.
- **Material 3 UI**: Jetpack Compose with Material 3 Dynamic Color (Android 12+) and Light/Dark themes across **9 screens**:
  - **Overview**: RSRP/RSRQ/SINR/PCI/ARFCN/Band telemetry, **Carrier Aggregation (`AT+EDMFAPP=6,4` & `6,10`)** breakdown (PCC + SCCs, total DL/UL bandwidth, Rank Index, DL/UL Modulation), **Rolling 60s Rank Index (`R1..R4`) & DL/UL Modulation distribution**, live RSRP/SINR sparkline, detected cells, WAN throughput & IPs, thermals/fan summary (`/proc/tp_led` FAN0/FAN1/FAN2 gear decoding).
  - **Radio**: RAT mode, 5G SA/NSA (`AT+E5GOPT`), LTE & NR band lock (`AT+EPBSEH`), 4G/5G Cell & EARFCN locks, MIMO 4×4/2×2, APN IA, Unlock All.
  - **Antenna & MIMO**: Internal/External antenna switch (`DEV2_LTE_WAN_CFG.antennaType`), per-antenna LTE/NR Rx chains (`AT+QNWCFG`), CA/RRC info.
  - **Hardware**: **Efira Remote Diag Stream TCP toggle** (RAM-only `emdlogger1` + `log_controld`), Fan Control (Factory mode without `insmod fan_speed.ko` / Manual Gear 0..3 / Custom Curve with hysteresis & 92 °C failsafe + RPM), Thermals & Throttling, CPU Governor, HWNAT, RTL8367S switch (`hw_led`, `port_mirror`), LEDs, Privacy telemetry kill-switch, `mobiledog`, and Power actions.
  - **Wi-Fi**: MT7915 2.4/5 GHz radios & SSID editor with disabled-radio (`IFF_UP`) `.dat` fallback, normalized 0..100% Channel Utilization (`0..255 -> 0..100%`), **Autonomous RAM-only E1/T4 160 MHz Patch** (with `0x197=0x00` eTSSI OFF & one-click revert to stock), independent **Tx Power Live** control (`25/50/75/100%`), connected clients, site survey.
  - **Speedtest**:
    - **WAN (Router-side Ookla CLI)**: SHA-256 verified aarch64 installer to `/data/nx620v/`, server selector, live JSONL streaming (Ping/Jitter/DL/UL/Loss + live throughput curve).
    - **LAN (Android ↔ Router)**: Bundled static `nx_speedd` ARM64 binary deployed on-demand to `/tmp/nx_speedd` for multi-stream TCP DL/UL burst testing.
    - Both modes automatically boost the router to CPU `performance` + Fan `TURBO` and safely restore previous state on completion.
  - **eSIM (eUICC Manager)**: Native `AT+CCHO`/`AT+CGLA`/`AT+CCHC` BER-TLV eUICC management — chip EID, NVM/RAM free memory, profile list, enable + modem reset, nickname editor, and last-4-digit ICCID delete confirmation.
  - **Comms**: SMS Inbox/Outbox/Send, USSD dialer, SIM info.
  - **Engineering**: AT Console (safe presets), Root SSH Shell, `dmesg`/`logread`/`ubus` filtered logs, raw TR-181 DM runner.

## Build

```bash
cd android
./gradlew testDebugUnitTest assembleDebug
```

Output APK: `android/app/build/outputs/apk/debug/app-debug.apk`
