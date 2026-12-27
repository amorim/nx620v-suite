package com.nx620v.suite.data

import com.nx620v.suite.core.SshBridge
import com.nx620v.suite.core.TPLinkGdprClient
import com.nx620v.suite.core.toStringMap
import java.util.UUID
import kotlin.math.roundToInt

class WifiRepository(
    private val ssh: SshBridge,
    private val api: TPLinkGdprClient,
) {
    fun getFullState(): WifiFullState {
        val errors = mutableListOf<String>()
        var adtList: List<Map<String, String>> = emptyList()
        var clientObjs: List<Map<String, String>> = emptyList()

        runCatching {
            api.withSession {
                adtList = runCatching {
                    api.dm("DEV2_ADT_WIFI_COMMON", "gl", mapOf("stack" to "0,0,0,0,0,0")).dataList.map { it.toStringMap() }
                }.onFailure { errors.add("ADT: ${it.message}") }.getOrDefault(emptyList())

                clientObjs = runCatching {
                    api.dm("DEV2_WIFI_ASSOC_DEV", "gl", mapOf("stack" to "0,0,0,0,0,0")).dataList.map { it.toStringMap() }
                }.onFailure { errors.add("Clients: ${it.message}") }.getOrDefault(emptyList())
            }
        }.onFailure { errors.add("TR-181: ${it.message}") }

        val mark = "NXDEV_${UUID.randomUUID().toString().take(6)}"
        val shell = """
            _o0=""; _c0=""; _f0=""; read -r _o0 < /sys/class/net/ra0/operstate 2>/dev/null; read -r _c0 < /sys/class/net/ra0/carrier 2>/dev/null; read -r _f0 < /sys/class/net/ra0/flags 2>/dev/null
            _o1=""; _c1=""; _f1=""; read -r _o1 < /sys/class/net/rai0/operstate 2>/dev/null; read -r _c1 < /sys/class/net/rai0/carrier 2>/dev/null; read -r _f1 < /sys/class/net/rai0/flags 2>/dev/null
            _u0=0; if [ ${'$'}(( ${'$'}{_f0:-0} & 1 )) -eq 1 ] && [ "${'$'}_o0" != "down" ] && { [ "${'$'}_o0" = "up" ] || [ "${'$'}_c0" = "1" ]; }; then _u0=1; fi
            _u1=0; if [ ${'$'}(( ${'$'}{_f1:-0} & 1 )) -eq 1 ] && [ "${'$'}_o1" != "down" ] && { [ "${'$'}_o1" = "up" ] || [ "${'$'}_c1" = "1" ]; }; then _u1=1; fi
            echo "__W_UP__"; echo "ra0=${'$'}_u0"; echo "rai0=${'$'}_u1"
            echo "__W_DAT0__"; grep -E "^(Channel|AutoChannelSelect|HT_BW|VHT_BW|TxPower|SSID1|HideSSID|AuthMode|EncrypType)=" /var/Wireless/RT2860AP/mt7915.dbdc.b0.dat 2>/dev/null || true
            echo "__W_DAT1__"; grep -E "^(Channel|AutoChannelSelect|HT_BW|VHT_BW|TxPower|SSID1|HideSSID|AuthMode|EncrypType)=" /var/Wireless/RT2860AP/mt7915.dbdc.b1.dat 2>/dev/null || true
            echo "__W_RA0__"; if [ "${'$'}_u0" = "1" ]; then /usr/sbin/iwpriv ra0 stat 2>&1; fi
            echo "__W_RAI0__"; if [ "${'$'}_u1" = "1" ]; then /usr/sbin/iwpriv rai0 stat 2>&1; fi
            echo "__W_DEV5__"; if [ "${'$'}_u1" = "1" ]; then echo "$mark" > /dev/kmsg 2>/dev/null || true; /usr/sbin/iwpriv rai0 show devinfo >/dev/null 2>&1; dmesg | tail -n 500; fi
            echo "__W_BASE2__"
            mount | grep -q "tmpfs on $MISC_RO_DIR" && echo "TMPFS=1" || echo "TMPFS=0"
            [ -f $T4_PRIMED_FLAG ] && echo "PRIMED=1" || echo "PRIMED=0"
            [ -f ${T4_PRIMED_FLAG}_cen50 ] && echo "PRIMED_50=1" || echo "PRIMED_50=0"
            [ -f ${T4_PRIMED_FLAG}_cen114 ] && echo "PRIMED_114=1" || echo "PRIMED_114=0"
            [ -f $E0_PRIMED_CEN50_FLAG ] && echo "E0_50=1" || echo "E0_50=0"
            [ -f $E0_PRIMED_CEN114_FLAG ] && echo "E0_114=1" || echo "E0_114=0"
            if [ -d $LOCK_160_DIR ] && kill -0 "${'$'}(cat $LOCK_160_DIR/pid 2>/dev/null)" 2>/dev/null; then echo "LOCKED=1"; else echo "LOCKED=0"; fi
            cat $STATUS_160_FILE 2>/dev/null || true
            if [ "${'$'}_u1" = "1" ]; then
                /usr/sbin/iwpriv rai0 e2p 52 2>&1
                /usr/sbin/iwpriv rai0 e2p 190 2>&1
                /usr/sbin/iwpriv rai0 e2p 197 2>&1
            fi
            echo "__W_END__"
        """.trimIndent()
        val raw = ssh.runShell(shell, timeoutMs = 15_000L, retry = true)
        fun sec(k: String): String =
            Regex("""__W_${k}__\s*(.*?)(?=__W_[A-Z0-9]+__|$)""", RegexOption.DOT_MATCHES_ALL)
                .find(raw)?.groupValues?.get(1)?.trim().orEmpty()

        val upMap = sec("UP").lineSequence().mapNotNull { ln ->
            val idx = ln.indexOf('=')
            if (idx > 0) ln.substring(0, idx).trim() to (ln.substring(idx + 1).trim() == "1") else null
        }.toMap()
        val ra0Up = upMap["ra0"] ?: true
        val rai0Up = upMap["rai0"] ?: true

        val stat2g = if (ra0Up) parseIwprivStat(sec("RA0")) else WifiRadioStat()
        val stat5g = if (rai0Up) parseIwprivStat(sec("RAI0")) else WifiRadioStat()
        val dev5Raw = sec("DEV5").let { if (mark in it) it.substringAfterLast(mark) else it }
        val driver5g = if (rai0Up) parseDevInfo5g(dev5Raw) else Driver5gInfo()
        val base2 = parseBase2Status(sec("BASE2"))

        val radios = if (adtList.isNotEmpty()) {
            adtList.map { a ->
                val band = a["band"].orEmpty().ifBlank { if (a["stack"].orEmpty().startsWith("2,")) "5GHz" else "2.4GHz" }
                val iface = if (band == "5GHz") "rai0" else "ra0"
                val kernelUp = if (iface == "rai0") rai0Up else ra0Up
                val enabled = (a["primaryEnable"] != "0") && kernelUp
                WifiRadioInfo(
                    stack = a["stack"].orEmpty().ifBlank { if (iface == "rai0") "2,0,0,0,0,0" else "1,0,0,0,0,0" },
                    iface = iface,
                    band = band,
                    enabled = enabled,
                    channel = if (iface == "rai0" && driver5g.channel != null) driver5g.channel else a["channel"]?.toIntOrNull(),
                    autoChannel = a["autoChannel"] == "1",
                    bandwidth = if (iface == "rai0" && driver5g.is160Mhz) "160MHz" else a["bandwidth"].orEmpty(),
                    transmitPower = a["transmitPower"].orEmpty(),
                    standard = a["standard"].orEmpty(),
                    ssid = a["primarySSID"].orEmpty(),
                    securityMode = a["primaryModeEnabled"].orEmpty(),
                    hidden = a["primarySSIDAdvertise"] == "0",
                )
            }
        } else {
            // Pure SSH .dat fallback if TR-181 session wasn't available
            listOf(
                buildRadioFromDat("ra0", sec("DAT0"), ra0Up, null),
                buildRadioFromDat("rai0", sec("DAT1"), rai0Up, driver5g),
            )
        }

        val clients = clientObjs.map { c ->
            fun fmtRate(rawRate: String?): String {
                val v = rawRate?.trim()?.toLongOrNull() ?: return rawRate.orEmpty()
                if (v <= 0L) return "-"
                return if (v >= 10_000L) "${(v / 1000.0).roundToInt()} Mbps" else "$v Mbps"
            }
            WifiClientInfo(
                mac = c["MACAddress"].orEmpty(),
                band = c["X_TP_Band"].orEmpty().ifBlank { c["operatingStandard"].orEmpty() },
                signalDbm = c["signalStrength"]?.toIntOrNull(),
                txRateMbps = fmtRate(c["lastDataDownlinkRate"]),
                rxRateMbps = fmtRate(c["lastDataUplinkRate"]),
                standard = c["operatingStandard"].orEmpty(),
            )
        }

        return WifiFullState(
            radios = radios,
            clients = clients,
            stat2g = stat2g,
            stat5g = stat5g,
            driver5g = driver5g,
            base2 = base2,
            error = errors.takeIf { it.isNotEmpty() }?.joinToString(" | "),
        )
    }

    /**
     * Dispatches the upstream autonomous RAM-only 160 MHz E1/T4 script on the router:
     * - Mounts 2M tmpfs over /var/run/misc/misc_ro (zero flash writes)
     * - Keeps factory 4x4 EEPROM (0x190=0x64) + CalFree trims (0x052), sets only 0x197=0x00 (eTSSI OFF)
     * - Announces 2x2 / 2402 Mbps in beacons (HT_TxStream=2, HT_RxStream=2, VHT_BW=2;2;2;2;2;2;2)
     * - Runs legal post-CAC DFS T4 priming (PhyChannel 80M->160M) per 160 MHz block (cen50/cen114)
     * - Detached background execution survives Wi-Fi reconnection safely.
     */
    fun apply160MhzAutonomous(
        channel: Int,
        forceReprime: Boolean = false,
        waitCos: Boolean = false,
    ): WifiBase2Status {
        require(channel in VALID_160_CHANNELS) {
            "Channel $channel does not support 160 MHz (use 36-64 or 100-128)"
        }
        val cen160 = if (channel >= 100) 114 else 50
        val cen80 = when {
            channel <= 48 -> 42
            channel <= 64 -> 58
            channel <= 112 -> 106
            else -> 122
        }
        val extCha = if (channel in setOf(36, 44, 52, 60, 100, 108, 116, 124)) 1 else 3
        val fp = if (forceReprime) "1" else "0"
        val wc = if (waitCos) "1" else "0"
        val preMd5 = if (waitCos) {
            readDat5gMd5()
        } else {
            ""
        }

        val script = """
            #!/bin/sh
            trap '' HUP
            PATH=/usr/sbin:/sbin:/usr/bin:/bin
            export PATH
            TARGET_CH=$channel
            CEN160=$cen160
            CEN80=$cen80
            EXT_CHA=$extCha
            FORCE_REPRIME=$fp
            WAIT_COS=$wc
            PRE_MD5="$preMd5"
            MISC_DIR="$MISC_RO_DIR"
            MISC_BAK="$MISC_RO_BACKUP"
            E2P_FILE="$EEPROM_5G_FILE"
            E2P_ORIG="$EEPROM_5G_ORIG"
            DAT_FILE="$DAT_5G_PATH"
            DAT_BASE="$DAT_5G_BASE"
            PRIMED_FLAG="$T4_PRIMED_FLAG"
            PRIMED_BLK_FLAG="${T4_PRIMED_FLAG}_cen$cen160"
            STATUS_FILE="$STATUS_160_FILE"
            CANCEL_FILE="$CANCEL_160_FILE"
            LOCK_DIR="$LOCK_160_DIR"

            if [ -d "${'$'}LOCK_DIR" ]; then
                OLD_PID=${'$'}(cat "${'$'}LOCK_DIR/pid" 2>/dev/null || echo "")
                if [ -n "${'$'}OLD_PID" ] && kill -0 "${'$'}OLD_PID" 2>/dev/null; then
                    exit 0
                fi
                rm -rf "${'$'}LOCK_DIR"
            fi
            mkdir -p "${'$'}LOCK_DIR" || exit 1
            echo ${'$'}${'$'} > "${'$'}LOCK_DIR/pid"
            trap 'rm -rf "${'$'}LOCK_DIR"' EXIT INT TERM

            set_status() {
                echo "STATE=${'$'}1" > "${'$'}STATUS_FILE"
                echo "CHANNEL=${'$'}TARGET_CH" >> "${'$'}STATUS_FILE"
                echo "TS=${'$'}(date +%s 2>/dev/null || echo 0)" >> "${'$'}STATUS_FILE"
                [ -n "${'$'}2" ] && echo "DETAIL=${'$'}2" >> "${'$'}STATUS_FILE"
            }
            set_kv() {
                if grep -q "^${'$'}1=" "${'$'}DAT_FILE" 2>/dev/null; then
                    sed -i "s/^${'$'}1=.*/${'$'}1=${'$'}2/" "${'$'}DAT_FILE"
                else
                    echo "${'$'}1=${'$'}2" >> "${'$'}DAT_FILE"
                fi
            }
            wait_dfs_cac_done() {
                w=0
                while [ "${'$'}w" -lt 95 ]; do
                    M="NXCAC_${'$'}${'$'}_${'$'}w"
                    echo "${'$'}M" > /dev/kmsg 2>/dev/null || true
                    /usr/sbin/iwpriv rai0 set ShowDfsRDMode=1 >/dev/null 2>&1 || true
                    sleep 1
                    RDM=${'$'}(dmesg | tail -n 80 | awk -v m="${'$'}M" 'index(${'$'}0,m){f=1;next} f{print}' | grep -E 'RDMode\[0\]=0|RDMode: 0' || true)
                    if [ -n "${'$'}RDM" ]; then return 0; fi
                    sleep 4
                    w=${'$'}((w + 5))
                done
                return 1
            }
            get_5g_up_ifaces() {
                /sbin/ifconfig 2>/dev/null | awk '/^(rai|apclii|wdsi|meshi)[0-9]+[ \t]/ {print ${'$'}1}'
            }
            down_all_5g() {
                for ifc in ${'$'}1; do [ "${'$'}ifc" = "rai0" ] && continue; /sbin/ifconfig "${'$'}ifc" down 2>/dev/null || true; done
                /sbin/ifconfig rai0 down 2>/dev/null || true
            }
            up_all_5g() {
                /sbin/ifconfig rai0 up 2>/dev/null || true
                for ifc in ${'$'}1; do [ "${'$'}ifc" = "rai0" ] && continue; /sbin/ifconfig "${'$'}ifc" up 2>/dev/null || true; done
            }

            rm -f "${'$'}CANCEL_FILE"
            set_status "STARTING" "ch=${'$'}TARGET_CH"

            if [ "${'$'}WAIT_COS" = "1" ]; then
                set_status "WAITING_TR181" "Waiting for cos to write 5 GHz config"
                i=0
                changed=0
                while [ "${'$'}i" -lt 10 ]; do
                    if [ -f "${'$'}CANCEL_FILE" ]; then
                        set_status "CANCELLED" "TR-181 update aborted"
                        exit 0
                    fi
                    cur_md5=${'$'}(md5sum "${'$'}DAT_FILE" 2>/dev/null | awk '{print ${'$'}1}')
                    if [ -n "${'$'}PRE_MD5" ] && [ -n "${'$'}cur_md5" ] && [ "${'$'}cur_md5" != "${'$'}PRE_MD5" ]; then
                        changed=1
                        break
                    fi
                    sleep 1
                    i=${'$'}((i + 1))
                done
                if [ "${'$'}changed" = "1" ]; then
                    sleep 6
                else
                    sleep 2
                fi
                if [ -f "${'$'}CANCEL_FILE" ]; then
                    set_status "CANCELLED" "TR-181 update aborted"
                    exit 0
                fi
            fi

            set_status "MOUNTING_TMPFS" "Mounting 2M tmpfs in RAM"
            if mount | grep -q "tmpfs on ${'$'}MISC_DIR" && [ ! -f "${'$'}E2P_ORIG" ]; then
                umount "${'$'}MISC_DIR" 2>/dev/null || { set_status "ERROR" "Failed unmounting tmpfs"; exit 10; }
            fi
            if ! mount | grep -q "tmpfs on ${'$'}MISC_DIR"; then
                rm -rf "${'$'}MISC_BAK"
                mkdir -p "${'$'}MISC_BAK"
                cp -a "${'$'}MISC_DIR/." "${'$'}MISC_BAK/" || { set_status "ERROR" "misc_ro backup failed"; exit 11; }
                mount -t tmpfs -o size=2M tmpfs "${'$'}MISC_DIR" || { set_status "ERROR" "tmpfs mount failed"; exit 12; }
                cp -a "${'$'}MISC_BAK/." "${'$'}MISC_DIR/" || { set_status "ERROR" "tmpfs populate failed"; exit 13; }
            fi
            if [ ! -f "${'$'}E2P_ORIG" ] || ! mount | grep -q "tmpfs on ${'$'}MISC_DIR"; then
                set_status "ERROR" "EEPROM backup missing or tmpfs not mounted"
                exit 14
            fi

            UP_IFACES=${'$'}(get_5g_up_ifaces)
            case " ${'$'}UP_IFACES " in *" rai0 "*) ;; *) UP_IFACES="rai0 ${'$'}UP_IFACES" ;; esac
            cp "${'$'}DAT_FILE" "${'$'}DAT_BASE"

            if [ "${'$'}FORCE_REPRIME" = "1" ] || [ ! -f "${'$'}PRIMED_BLK_FLAG" ]; then
                set_status "PRIMING_T4" "Legal post-CAC T4 priming CH ${'$'}TARGET_CH (cen ${'$'}CEN160)"
                cp "${'$'}E2P_ORIG" "${'$'}E2P_FILE" || { set_status "ERROR" "EEPROM restore failed"; exit 15; }
                chmod 644 "${'$'}E2P_FILE"
                echo -ne "\x00" | dd of="${'$'}E2P_FILE" bs=1 seek=406 conv=notrunc 2>/dev/null
                echo -ne "\x00" | dd of="${'$'}E2P_FILE" bs=1 seek=407 conv=notrunc 2>/dev/null
                echo -ne "\x00" | dd of="${'$'}E2P_FILE" bs=1 seek=408 conv=notrunc 2>/dev/null
                set_kv AutoChannelSelect 0
                set_kv Channel "${'$'}TARGET_CH"
                set_kv HT_BW 1
                set_kv VHT_BW "2;2;2;2;2;2;2"
                set_kv HT_TxStream 2
                set_kv HT_RxStream 2
                set_kv IEEE80211H 1
                set_kv DfsEnable 1
                set_kv DisableCalFree 0
                down_all_5g "${'$'}UP_IFACES"
                sleep 2
                /sbin/ifconfig rai0 up 2>/dev/null || true
                sleep 2
                wait_dfs_cac_done || true
                sleep 1
                /usr/sbin/iwpriv rai0 set PhyChannel="1-1-1-2-${'$'}EXT_CHA-${'$'}TARGET_CH-${'$'}CEN80-0-2-2-${'$'}CEN80-0" >/dev/null 2>&1 || true
                sleep 1
                /usr/sbin/iwpriv rai0 set PhyChannel="1-1-2-3-${'$'}EXT_CHA-${'$'}TARGET_CH-${'$'}CEN160-0-2-3-${'$'}CEN160-0" >/dev/null 2>&1 || true
                sleep 2
                touch "${'$'}PRIMED_FLAG" "${'$'}PRIMED_BLK_FLAG"
            fi

            set_status "APPLYING_160" "Applying E1 160 MHz profile CH ${'$'}TARGET_CH"
            cp "${'$'}DAT_BASE" "${'$'}DAT_FILE"
            cp "${'$'}E2P_ORIG" "${'$'}E2P_FILE" || { set_status "ERROR" "EEPROM restore failed"; exit 15; }
            chmod 644 "${'$'}E2P_FILE"
            echo -ne "\x00" | dd of="${'$'}E2P_FILE" bs=1 seek=407 conv=notrunc 2>/dev/null

            set_kv AutoChannelSelect 0
            set_kv Channel "${'$'}TARGET_CH"
            set_kv HT_BW 1
            set_kv VHT_BW "2;2;2;2;2;2;2"
            set_kv HT_TxStream 2
            set_kv HT_RxStream 2
            set_kv IEEE80211H 1
            set_kv DfsEnable 1
            set_kv DisableCalFree 0
            set_kv HT_MpduDensity 0
            set_kv MuOfdmaDlEnable 0
            set_kv MuMimoDlEnable 0
            set_kv TxBurst 0

            down_all_5g "${'$'}UP_IFACES"
            sleep 2
            up_all_5g "${'$'}UP_IFACES"
            sleep 3
            /usr/sbin/iwpriv rai0 set AutoRate=1 >/dev/null 2>&1 || true
            /usr/sbin/iwpriv rai0 set AutoRatePerBSS=1 >/dev/null 2>&1 || true

            E197=${'$'}(/usr/sbin/iwpriv rai0 e2p 197 2>/dev/null | awk -F: '/0x0197/{gsub(/[^0-9A-Fa-fx]/,"",${'$'}2); print ${'$'}2}' | tail -n 1)
            set_status "DONE" "mode=T4 ch=${'$'}TARGET_CH e2p197=${'$'}E197"
        """.trimIndent()

        val eof = "NX160_EOF_${UUID.randomUUID().toString().take(6)}"
        val cmd = "cat << '$eof' > $APPLY_SCRIPT_PATH\n$script\n$eof\n" +
            "chmod +x $APPLY_SCRIPT_PATH\n" +
            "(/bin/sh $APPLY_SCRIPT_PATH </dev/null >/tmp/nx620v_160.log 2>&1 &)\n" +
            "sleep 1\necho DISPATCH_160_OK"
        val out = ssh.runShell(cmd, timeoutMs = 15_000L)
        if ("DISPATCH_160_OK" !in out) {
            error("Failed to dispatch 160 MHz RAM patch: ${out.trim()}")
        }
        return WifiBase2Status(
            active = false,
            applying = true,
            state = if (waitCos) "WAITING_TR181" else "PRIMING_T4",
            detail = if (waitCos) {
                "Waiting for TR-181 commit before re-applying 160 MHz on ch $channel"
            } else {
                "Autonomous 160 MHz E1/T4 dispatched for ch $channel (~65-90s DFS CAC)"
            },
            calibrationMode = "T4",
            tmpfsMounted = true,
        )
    }

    private fun readDat5gMd5(): String {
        val raw = runCatching {
            ssh.runShell("md5sum $DAT_5G_PATH 2>/dev/null | awk '{print \$1}'", timeoutMs = 8_000L, retry = true)
        }.getOrDefault("")
        return raw.trim().replace(Regex("[^0-9a-fA-F]"), "")
    }

    private fun cancelPending160Script() {
        runCatching { ssh.runShell("touch $CANCEL_160_FILE", timeoutMs = 6_000L) }
    }

    /**
     * Reverts the RAM tmpfs EEPROM overlay and restores stock 5 GHz 4x4 80 MHz cleanly.
     */
    fun revert160MhzStock(waitCos: Boolean = false): String {
        val wc = if (waitCos) "1" else "0"
        val preMd5 = if (waitCos) readDat5gMd5() else ""
        val script = """
            #!/bin/sh
            trap '' HUP
            PATH=/usr/sbin:/sbin:/usr/bin:/bin
            export PATH
            WAIT_COS=$wc
            PRE_MD5="$preMd5"
            DAT_FILE="$DAT_5G_PATH"
            STATUS_FILE="$STATUS_160_FILE"
            CANCEL_FILE="$CANCEL_160_FILE"
            LOCK_DIR="$LOCK_160_DIR"
            if [ -d "${'$'}LOCK_DIR" ]; then
                OLD_PID=${'$'}(cat "${'$'}LOCK_DIR/pid" 2>/dev/null || echo "")
                if [ -n "${'$'}OLD_PID" ] && kill -0 "${'$'}OLD_PID" 2>/dev/null; then
                    exit 16
                fi
                rm -rf "${'$'}LOCK_DIR"
            fi
            mkdir -p "${'$'}LOCK_DIR" || exit 1
            echo ${'$'}${'$'} > "${'$'}LOCK_DIR/pid"
            trap 'rm -rf "${'$'}LOCK_DIR"' EXIT INT TERM
            rm -f "${'$'}CANCEL_FILE"
            if [ "${'$'}WAIT_COS" = "1" ]; then
                i=0
                changed=0
                while [ "${'$'}i" -lt 8 ]; do
                    if [ -f "${'$'}CANCEL_FILE" ]; then
                        exit 0
                    fi
                    cur_md5=${'$'}(md5sum "${'$'}DAT_FILE" 2>/dev/null | awk '{print ${'$'}1}')
                    if [ -n "${'$'}PRE_MD5" ] && [ -n "${'$'}cur_md5" ] && [ "${'$'}cur_md5" != "${'$'}PRE_MD5" ]; then
                        changed=1
                        break
                    fi
                    sleep 1
                    i=${'$'}((i + 1))
                done
                if [ "${'$'}changed" = "1" ]; then
                    sleep 5
                else
                    sleep 2
                fi
                if [ -f "${'$'}CANCEL_FILE" ]; then
                    exit 0
                fi
            fi
            if mount | grep -q "tmpfs on $MISC_RO_DIR"; then
                umount $MISC_RO_DIR 2>/dev/null || true
            fi
            if ! mount | grep -q "tmpfs on $MISC_RO_DIR"; then
                rm -rf $MISC_RO_BACKUP
            fi
            rm -f $T4_PRIMED_FLAG ${T4_PRIMED_FLAG}_cen50 ${T4_PRIMED_FLAG}_cen114 $E0_PRIMED_CEN50_FLAG $E0_PRIMED_CEN114_FLAG $DAT_5G_BASE $STATUS_160_FILE $CANCEL_160_FILE
            sed -i 's/^DisableCalFree=.*/DisableCalFree=0/' $DAT_5G_PATH 2>/dev/null || true
            sed -i 's/^HT_TxStream=.*/HT_TxStream=4/' $DAT_5G_PATH 2>/dev/null || true
            sed -i 's/^HT_RxStream=.*/HT_RxStream=4/' $DAT_5G_PATH 2>/dev/null || true
            sed -i 's/^HT_MpduDensity=.*/HT_MpduDensity=5/' $DAT_5G_PATH 2>/dev/null || true
            sed -i 's/^MuOfdmaDlEnable=.*/MuOfdmaDlEnable=1/' $DAT_5G_PATH 2>/dev/null || true
            sed -i 's/^MuMimoDlEnable=.*/MuMimoDlEnable=1/' $DAT_5G_PATH 2>/dev/null || true
            sed -i 's/^TxBurst=.*/TxBurst=0/' $DAT_5G_PATH 2>/dev/null || true
            if grep -q '^VHT_BW=2' $DAT_5G_PATH 2>/dev/null; then
                sed -i 's/^VHT_BW=.*/VHT_BW=1;1;1;1;1;1;1/' $DAT_5G_PATH
            fi
            UP_IFACES=${'$'}(/sbin/ifconfig 2>/dev/null | awk '/^(rai|apclii|wdsi|meshi)[0-9]+[ \t]/ {print ${'$'}1}')
            for ifc in ${'$'}UP_IFACES; do [ "${'$'}ifc" = "rai0" ] && continue; /sbin/ifconfig "${'$'}ifc" down 2>/dev/null || true; done
            /sbin/ifconfig rai0 down 2>/dev/null || true
            sleep 2
            /sbin/ifconfig rai0 up 2>/dev/null || true
            for ifc in ${'$'}UP_IFACES; do [ "${'$'}ifc" = "rai0" ] && continue; /sbin/ifconfig "${'$'}ifc" up 2>/dev/null || true; done
        """.trimIndent()
        val eof = "NXREV_EOF_${UUID.randomUUID().toString().take(6)}"
        val cmd = "cat << '$eof' > $REVERT_SCRIPT_PATH\n$script\n$eof\n" +
            "chmod +x $REVERT_SCRIPT_PATH\n" +
            "(/bin/sh $REVERT_SCRIPT_PATH </dev/null >/tmp/nx620v_revert_160.log 2>&1 &)\n" +
            "sleep 1\necho DISPATCH_REVERT_OK"
        val out = ssh.runShell(cmd, timeoutMs = 15_000L)
        return if ("DISPATCH_REVERT_OK" in out) "Reverting 5 GHz to stock 4×4 80 MHz" else out.trim()
    }

    /**
     * Applies real live TX Power drop (10-100%) on MT7915 via PercentageCtrl=1 + PowerDropCtrl=<pct> + TxPower=<pct>,
     * then verifies real `Power Drop: X [dbm]` from `TxPowerInfo=0` in `dmesg`.
     */
    fun setTxPowerLive(iface: String, percent: Int): WifiTxPowerLiveResult {
        require(iface in setOf("ra0", "rai0")) { "Invalid Wi-Fi interface: $iface" }
        val pct = percent.coerceIn(1, 100)
        val mark = "NXTXP_${UUID.randomUUID().toString().take(6)}"
        val cmd = """
            _o=""; _c=""; _f=""
            read -r _o < /sys/class/net/$iface/operstate 2>/dev/null
            read -r _c < /sys/class/net/$iface/carrier 2>/dev/null
            read -r _f < /sys/class/net/$iface/flags 2>/dev/null
            if [ ${'$'}(( ${'$'}{_f:-0} & 1 )) -eq 0 ] || [ "${'$'}_o" = "down" ] || { [ "${'$'}_o" != "up" ] && [ "${'$'}_c" != "1" ]; }; then
                echo "__IF_DOWN__"; exit 0
            fi
            /usr/sbin/iwpriv $iface set PercentageCtrl=1 2>&1
            /usr/sbin/iwpriv $iface set PowerDropCtrl=$pct 2>&1
            /usr/sbin/iwpriv $iface set TxPower=$pct 2>&1
            echo "$mark" > /dev/kmsg 2>/dev/null || true
            /usr/sbin/iwpriv $iface set TxPowerInfo=0 >/dev/null 2>&1
            sleep 1
            echo "__TXP_INFO__"
            dmesg | tail -n 180
        """.trimIndent()
        val out = ssh.runShell(cmd, timeoutMs = 12_000L)
        if ("__IF_DOWN__" in out) {
            error("Radio $iface is disabled (DOWN)")
        }
        val preInfo = out.substringBefore("__TXP_INFO__")
        if (Regex("Invalid|not found|No such device|Error|failed", RegexOption.IGNORE_CASE).containsMatchIn(preInfo)) {
            error("TxPower live rejected: ${preInfo.trim()}")
        }
        val infoChunk = out.substringAfter("__TXP_INFO__", "").let {
            if (mark in it) it.substringAfterLast(mark) else ""
        }
        val (pctEn, dropDbm) = parseTxPowerInfo(infoChunk)
        val msg = buildString {
            append("$iface Live TxP → $pct%")
            if (dropDbm != null) append(" (Power Drop ${dropDbm} dB)")
            if (pctEn == false) append(" · Percentage: Disable")
        }
        return WifiTxPowerLiveResult(
            iface = iface,
            percent = pct,
            powerDropDbm = dropDbm,
            percentageEnabled = pctEn,
            message = msg,
        )
    }

    fun setRadioEnabled(stack: String, enabled: Boolean): String {
        return api.withSession {
            if (!enabled) {
                runCatching { api.dm("DEV2_WIFI_BANDSTEERING", "so", mapOf("stack" to "0,0,0,0,0,0", "enable" to "0")) }
            }
            val res = api.dm(
                "DEV2_ADT_WIFI_COMMON",
                "so",
                mapOf("stack" to stack, "primaryEnable" to if (enabled) "1" else "0"),
            )
            "Radio ${if (enabled) "enabled" else "disabled"} (err=${res.errorCode ?: 0})"
        }
    }

    fun updateSsid(
        iface: String,
        ssid: String,
        password: String?,
        hidden: Boolean,
        channel: Int? = null,
        autoChannel: Boolean? = null,
        bandwidth: String? = null,
        securityMode: String? = null,
        currently160Mhz: Boolean = false,
        fallback160Channel: Int = 36,
    ): String {
        val cleanSsid = ssid.trim()
        val ssidBytes = cleanSsid.toByteArray(Charsets.UTF_8).size
        require(ssidBytes in 1..32) { "SSID must be 1-32 bytes (UTF-8)" }
        val is5g = iface == "rai0"
        val want160 = is5g && (bandwidth == "160MHz" || (bandwidth.isNullOrBlank() && currently160Mhz))
        val wantLeave160 = is5g && currently160Mhz && !bandwidth.isNullOrBlank() && bandwidth != "160MHz"

        val stack = if (is5g) "2,0,0,0,0,0" else "1,0,0,0,0,0"
        val payload = linkedMapOf(
            "stack" to stack,
            "primarySSID" to cleanSsid,
            "primarySSIDAdvertise" to if (hidden) "0" else "1",
        )
        if (!password.isNullOrBlank()) {
            require(password.length in 8..63) { "Wi-Fi password must be 8-63 characters" }
            payload["primaryPSK"] = password
        }
        val target160Channel = if (want160) {
            val ch = if (autoChannel == true || channel == null) {
                if (fallback160Channel in VALID_160_CHANNELS) fallback160Channel else 36
            } else {
                channel
            }
            require(ch in VALID_160_CHANNELS) {
                "Channel $ch does not support 160 MHz (use 36-64 or 100-128)"
            }
            payload["autoChannel"] = "0"
            payload["channel"] = ch.toString()
            payload["bandwidth"] = "80MHz"
            ch
        } else {
            if (autoChannel != null) {
                payload["autoChannel"] = if (autoChannel) "1" else "0"
            }
            if (channel != null && autoChannel != true) {
                payload["channel"] = channel.toString()
            }
            if (!bandwidth.isNullOrBlank()) {
                payload["bandwidth"] = bandwidth
            }
            null
        }
        if (!securityMode.isNullOrBlank()) {
            payload["primaryModeEnabled"] = securityMode
        }

        // Schedule the autonomous RAM script BEFORE TR-181 so it survives rai0 restart over Wi-Fi.
        var scheduledScript = false
        if (want160 && target160Channel != null) {
            apply160MhzAutonomous(channel = target160Channel, forceReprime = false, waitCos = true)
            scheduledScript = true
        } else if (wantLeave160) {
            revert160MhzStock(waitCos = true)
            scheduledScript = true
        }

        var dmAttempted = false
        val res = try {
            api.withSession {
                dmAttempted = true
                api.dm("DEV2_ADT_WIFI_COMMON", "so", payload)
            }
        } catch (exc: java.io.IOException) {
            if (scheduledScript && dmAttempted) {
                return if (want160) {
                    "Wi-Fi saved; re-applying 160 MHz on ch $target160Channel (radio restarting)"
                } else {
                    "Wi-Fi saved; reverting 5 GHz to $bandwidth (radio restarting)"
                }
            }
            if (scheduledScript) cancelPending160Script()
            throw exc
        } catch (exc: Throwable) {
            if (scheduledScript) cancelPending160Script()
            throw exc
        }
        if (!res.success) {
            if (scheduledScript) cancelPending160Script()
            error("Wi-Fi config rejected (err=${res.errorCode ?: -1})")
        }
        if (want160) {
            runCatching {
                api.withSession {
                    api.dm("DEV2_WIFI_RADIO", "so", mapOf("stack" to stack, "IEEE80211hEnabled" to "1"))
                }
            }
            return "Wi-Fi updated; re-applying 160 MHz on ch $target160Channel"
        }
        if (wantLeave160) {
            return "Wi-Fi updated; reverting 5 GHz to $bandwidth"
        }
        return "Wi-Fi config updated (err=${res.errorCode ?: 0})"
    }

    fun siteSurvey(iface: String): String {
        require(iface in setOf("ra0", "rai0")) { "Invalid Wi-Fi interface" }
        val dwell = if (iface == "rai0") 3 else 2
        return ssh.runShell(
            "/usr/sbin/iwpriv $iface set SiteSurvey=1 2>&1; sleep $dwell; /usr/sbin/iwpriv $iface get_site_survey 2>&1",
            timeoutMs = 18_000L,
            retry = true,
        )
    }

    companion object {
        val VALID_160_CHANNELS = listOf(36, 40, 44, 48, 52, 56, 60, 64, 100, 104, 108, 112, 116, 120, 124, 128)

        private const val MISC_RO_DIR = "/var/run/misc/misc_ro"
        private const val MISC_RO_BACKUP = "/tmp/nx620v_misc_ro_orig"
        private const val EEPROM_5G_FILE = "$MISC_RO_DIR/0x01A40000"
        private const val EEPROM_5G_ORIG = "$MISC_RO_BACKUP/0x01A40000"
        private const val DAT_5G_PATH = "/var/Wireless/RT2860AP/mt7915.dbdc.b1.dat"
        private const val DAT_5G_BASE = "/tmp/nx620v_b1.dat.base"
        private const val T4_PRIMED_FLAG = "/tmp/nx620v_160_t4_primed"
        private const val E0_PRIMED_CEN50_FLAG = "/tmp/nx620v_160_e0_primed_cen50"
        private const val E0_PRIMED_CEN114_FLAG = "/tmp/nx620v_160_e0_primed_cen114"
        private const val APPLY_SCRIPT_PATH = "/tmp/nx620v_apply_160.sh"
        private const val REVERT_SCRIPT_PATH = "/tmp/nx620v_revert_160.sh"
        private const val STATUS_160_FILE = "/tmp/nx620v_160.status"
        private const val CANCEL_160_FILE = "/tmp/nx620v_160.cancel"
        private const val LOCK_160_DIR = "/tmp/nx620v_160.lockdir"

        private fun buildRadioFromDat(iface: String, datRaw: String, isUp: Boolean, drv5: Driver5gInfo?): WifiRadioInfo {
            val kv = datRaw.lineSequence().mapNotNull { ln ->
                val idx = ln.indexOf('=')
                if (idx > 0) ln.substring(0, idx).trim() to ln.substring(idx + 1).trim() else null
            }.toMap()
            val htBw = kv["HT_BW"].orEmpty().substringBefore(";").trim()
            val vhtBw = kv["VHT_BW"].orEmpty().substringBefore(";").trim()
            val bw = if (iface == "rai0") {
                when {
                    drv5?.is160Mhz == true || vhtBw == "2" -> "160MHz"
                    vhtBw == "1" -> "80MHz"
                    htBw == "1" -> "40MHz"
                    else -> "20MHz"
                }
            } else {
                if (htBw == "1") "40MHz" else "20MHz"
            }
            return WifiRadioInfo(
                stack = if (iface == "rai0") "2,0,0,0,0,0" else "1,0,0,0,0,0",
                iface = iface,
                band = if (iface == "rai0") "5GHz" else "2.4GHz",
                enabled = isUp,
                channel = drv5?.channel ?: kv["Channel"]?.substringBefore(";")?.trim()?.toIntOrNull(),
                autoChannel = kv["AutoChannelSelect"]?.substringBefore(";")?.trim() != "0",
                bandwidth = bw,
                transmitPower = kv["TxPower"]?.substringBefore(";")?.trim().orEmpty(),
                standard = if (iface == "rai0") "a,n,ac,ax" else "b,g,n,ax",
                ssid = kv["SSID1"].orEmpty(),
                securityMode = kv["AuthMode"]?.substringBefore(";")?.trim().orEmpty(),
                hidden = kv["HideSSID"]?.substringBefore(";")?.trim() == "1",
            )
        }

        /**
         * Normalizes MT7915 `Channel Utilization` from IEEE 802.11 QBSS Load (0..255) to 0..100%.
         */
        fun parseTxPowerInfo(raw: String): Pair<Boolean?, Int?> {
            var pctEnabled: Boolean? = null
            var powerDropDbm: Int? = null
            for (ln in raw.lineSequence()) {
                val mPct = Regex("""Percentage\s*:\s*(Enable|Disable)""", RegexOption.IGNORE_CASE).find(ln)
                if (mPct != null) {
                    pctEnabled = mPct.groupValues[1].equals("Enable", ignoreCase = true)
                }
                val mDrop = Regex("""Power\s+Drop\s*:\s*(-?\d+)\s*\[?dbm]?""", RegexOption.IGNORE_CASE).find(ln)
                if (mDrop != null) {
                    powerDropDbm = mDrop.groupValues[1].toIntOrNull()
                }
            }
            return pctEnabled to powerDropDbm
        }

        fun parseIwprivStat(raw: String): WifiRadioStat {
            var temp: Int? = null
            var utilPct: Int? = null
            var utilRaw: Int? = null
            var txPer: Double? = null
            var rxPer: Double? = null
            var txOk: Long? = null
            var rxOk: Long? = null
            for (ln in raw.lineSequence()) {
                when {
                    "CurrentTemperature" in ln -> temp = Regex("""=\s*(-?\d+)""").find(ln)?.groupValues?.get(1)?.toIntOrNull()
                    "Channel Utilization" in ln -> {
                        val r = Regex("""=\s*(\d+)""").find(ln)?.groupValues?.get(1)?.toIntOrNull()
                        if (r != null) {
                            utilRaw = r
                            utilPct = (r.coerceIn(0, 255) * 100.0 / 255.0).roundToInt()
                        }
                    }
                    "Tx fail" in ln -> txPer = Regex("""PER=([0-9.]+)%""").find(ln)?.groupValues?.get(1)?.toDoubleOrNull()
                    "Rx with CRC" in ln -> rxPer = Regex("""PER=([0-9.]+)%""").find(ln)?.groupValues?.get(1)?.toDoubleOrNull()
                    "Tx success" in ln -> txOk = Regex("""=\s*(\d+)""").find(ln)?.groupValues?.get(1)?.toLongOrNull()
                    "Rx success" in ln -> rxOk = Regex("""=\s*(\d+)""").find(ln)?.groupValues?.get(1)?.toLongOrNull()
                }
            }
            return WifiRadioStat(temp, utilPct, utilRaw, txPer, rxPer, txOk, rxOk)
        }

        fun parseDevInfo5g(raw: String): Driver5gInfo {
            val lines = raw.lines()
            val startIdx = lines.indexOfLast { "wdev(0)" in it || ("5GHz band" in it && "wdev(" !in it) }
            if (startIdx < 0) return Driver5gInfo()
            var ch: Int? = null
            var cen: Int? = null
            var bwRaw = ""
            var vhtBw: Int? = null
            for (ln in lines.drop(startIdx + 1)) {
                if (Regex("""\bwdev\([1-9]\)""").containsMatchIn(ln)) break
                if (ch == null) Regex("""\b(?:ch|channel)\s*:\s*(\d+)""").find(ln)?.groupValues?.get(1)?.toIntOrNull()?.let { ch = it }
                if (cen == null) Regex("""\bcen_ch1?\s*:\s*(\d+)""").find(ln)?.groupValues?.get(1)?.toIntOrNull()?.let { cen = it }
                Regex("""\bvht_bw\s*:\s*\((\d+)""").find(ln)?.groupValues?.get(1)?.toIntOrNull()?.let { vhtBw = it }
                Regex("""\bbw\s*:\s*([0-9/A-Za-z+]+)""").find(ln)?.groupValues?.get(1)?.let { bwRaw = it.trim() }
            }
            val is160 = bwRaw.contains("160") || vhtBw == 2 || cen == 50 || cen == 114
            return Driver5gInfo(channel = ch, centerChannel = cen, bwRaw = bwRaw, is160Mhz = is160)
        }

        fun parseBase2Status(raw: String): WifiBase2Status {
            val tmpfs = "TMPFS=1" in raw
            val t4 = "PRIMED=1" in raw
            val blocks = buildList {
                if ("PRIMED_50=1" in raw || "E0_50=1" in raw) add(50)
                if ("PRIMED_114=1" in raw || "E0_114=1" in raw) add(114)
            }
            val e0 = "E0_50=1" in raw || "E0_114=1" in raw
            val applying = "LOCKED=1" in raw
            val e52 = Regex("""\[0x0052]\s*:\s*(0x[0-9A-Fa-f]+)""").find(raw)?.groupValues?.get(1)?.uppercase().orEmpty()
            val e190 = Regex("""\[0x0190]\s*:\s*(0x[0-9A-Fa-f]+)""").find(raw)?.groupValues?.get(1)?.uppercase().orEmpty()
            val e197 = Regex("""\[0x0197]\s*:\s*(0x[0-9A-Fa-f]+)""").find(raw)?.groupValues?.get(1)?.uppercase().orEmpty()
            val state = Regex("""^STATE=([A-Z0-9_]+)""", RegexOption.MULTILINE).find(raw)?.groupValues?.get(1).orEmpty()
            val detail = Regex("""^DETAIL=(.+)$""", RegexOption.MULTILINE).find(raw)?.groupValues?.get(1)?.trim().orEmpty()
            val e197Ok = e197.endsWith("00")
            val active = tmpfs && (t4 || blocks.isNotEmpty() || e0) && e197Ok && !applying
            val calMode = when {
                e0 -> "E0"
                t4 || blocks.isNotEmpty() -> "T4"
                else -> "NONE"
            }
            return WifiBase2Status(
                active = active,
                applying = applying,
                state = state,
                detail = detail,
                calibrationMode = calMode,
                tmpfsMounted = tmpfs,
                t4Primed = t4 || blocks.isNotEmpty() || e0,
                primedBlocks = blocks,
                e2p52 = e52,
                e2p190 = e190,
                e2p197 = e197,
            )
        }
    }
}
