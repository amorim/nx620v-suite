package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"net/netip"
	"sync/atomic"
	"testing"
	"time"
)

func ipv4L4Checksum(src4, dst4 []byte, proto byte, l4 []byte) uint16 {
	var sum uint32
	sum += uint32(binary.BigEndian.Uint16(src4[0:2]))
	sum += uint32(binary.BigEndian.Uint16(src4[2:4]))
	sum += uint32(binary.BigEndian.Uint16(dst4[0:2]))
	sum += uint32(binary.BigEndian.Uint16(dst4[2:4]))
	sum += uint32(proto)
	sum += uint32(len(l4))
	sum += csumBytes(l4)
	return ^fold16(sum)
}

func TestClatTCPAndUDPRoundTripExactChecksums(t *testing.T) {
	clatV4 := [4]byte{192, 0, 0, 4}
	wanIP := netip.MustParseAddr("2804:18:156:37d5:18f6:947e:ad9b:ea71")
	clatV6, ok := makeClatV6(wanIP)
	if !ok {
		t.Fatal("makeClatV6 failed")
	}
	nat64 := [12]byte{0x00, 0x64, 0xff, 0x9b}
	k := newClatKey(clatV4, clatV6, nat64, clatMTU)

	dst4 := [4]byte{149, 154, 167, 51} // Telegram DC2
	var dst6 [16]byte
	copy(dst6[:12], nat64[:])
	copy(dst6[12:16], dst4[:])

	for _, proto := range []byte{ipProtoTCP, ipProtoUDP} {
		payload := []byte("hello-telegram-mtproto-payload-0123456789!")
		l4Len := 20 + len(payload)
		if proto == ipProtoUDP {
			l4Len = 8 + len(payload)
		}
		buf := make([]byte, 24+vnetHdrSize+20+l4Len+64)
		readOff := 24
		// Sem vnet_hdr
		ip4 := buf[readOff : readOff+20]
		ip4[0] = 0x45
		binary.BigEndian.PutUint16(ip4[2:4], uint16(20+l4Len))
		ip4[6] = 0x40
		ip4[8] = 64
		ip4[9] = proto
		copy(ip4[12:16], clatV4[:])
		copy(ip4[16:20], dst4[:])
		binary.BigEndian.PutUint16(ip4[10:12], ipv4HeaderChecksum(ip4))

		l4 := buf[readOff+20 : readOff+20+l4Len]
		binary.BigEndian.PutUint16(l4[0:2], 51234)
		binary.BigEndian.PutUint16(l4[2:4], 443)
		if proto == ipProtoTCP {
			l4[12] = 0x50 // 20B TCP header
			l4[13] = 0x18 // PSH+ACK
			copy(l4[20:], payload)
			binary.BigEndian.PutUint16(l4[16:18], ipv4L4Checksum(clatV4[:], dst4[:], ipProtoTCP, l4))
		} else {
			binary.BigEndian.PutUint16(l4[4:6], uint16(l4Len))
			copy(l4[8:], payload)
			binary.BigEndian.PutUint16(l4[6:8], ipv4L4Checksum(clatV4[:], dst4[:], ipProtoUDP, l4))
		}
		origL4 := append([]byte(nil), l4...)

		// 1) IPv4 -> IPv6
		out6 := k.translatePacket(buf, readOff, 20+l4Len, false)
		if out6 == nil || len(out6) != 40+l4Len {
			t.Fatalf("proto=%d: expected len %d, got %v", proto, 40+l4Len, len(out6))
		}
		if out6[0]>>4 != 6 || out6[6] != proto || out6[7] != 63 {
			t.Fatalf("proto=%d: bad ipv6 header %x", proto, out6[:8])
		}
		if !bytes.Equal(out6[8:24], clatV6[:]) || !bytes.Equal(out6[24:40], dst6[:]) {
			t.Fatalf("proto=%d: bad ipv6 addrs", proto)
		}
		// Verifica checksum IPv6 completo bit-a-bit!
		outL4 := out6[40:]
		verify := ipv6L4Checksum(clatV6[:], dst6[:], proto, outL4)
		if verify != 0 {
			t.Fatalf("proto=%d: invalid IPv6 L4 checksum residual=0x%04x", proto, verify)
		}

		// 2) Simula resposta IPv6 (inverte src/dst) -> IPv4
		revBuf := make([]byte, 24+len(out6)+64)
		copy(revBuf[readOff:], out6)
		copy(revBuf[readOff+8:readOff+24], dst6[:])
		copy(revBuf[readOff+24:readOff+40], clatV6[:])
		out4 := k.translatePacket(revBuf, readOff, len(out6), false)
		if out4 == nil || len(out4) != 20+l4Len {
			t.Fatalf("proto=%d: reverse expected len %d, got %v", proto, 20+l4Len, len(out4))
		}
		if ^fold16(csumBytes(out4[:20])) != 0 {
			t.Fatalf("proto=%d: invalid IPv4 header checksum", proto)
		}
		if !bytes.Equal(out4[12:16], dst4[:]) || !bytes.Equal(out4[16:20], clatV4[:]) {
			t.Fatalf("proto=%d: bad reverse ipv4 addrs", proto)
		}
		if verify4 := ipv4L4Checksum(dst4[:], clatV4[:], proto, out4[20:]); verify4 != 0 {
			t.Fatalf("proto=%d: invalid reverse IPv4 L4 checksum residual=0x%04x", proto, verify4)
		}
		if !bytes.Equal(out4[20:], origL4) {
			t.Fatalf("proto=%d: round-trip L4 mismatch", proto)
		}
	}
}

func TestClatVnetHdrGSOTSO4ToTSO6AndBack(t *testing.T) {
	clatV4 := [4]byte{192, 0, 0, 4}
	clatV6, _ := makeClatV6(netip.MustParseAddr("2804:18:156:37d5::1"))
	nat64 := [12]byte{0x00, 0x64, 0xff, 0x9b}
	k := newClatKey(clatV4, clatV6, nat64, clatMTU)
	dst4 := [4]byte{1, 1, 1, 1}
	var dst6 [16]byte
	copy(dst6[:12], nat64[:])
	copy(dst6[12:16], dst4[:])

	// Pacote GSO TCPv4 de 16 KB com NEEDS_CSUM (pseudo-header positivo com len=0, padrao Linux TSO).
	l4Len := 20 + 16384
	buf := make([]byte, 24+vnetHdrSize+20+l4Len+64)
	readOff := 24
	buf[readOff+0] = vnetFlagNeedsCsum
	buf[readOff+1] = vnetGSOTCPV4
	binary.LittleEndian.PutUint16(buf[readOff+2:readOff+4], 40)   // hdr_len = 20 IPv4 + 20 TCP
	binary.LittleEndian.PutUint16(buf[readOff+4:readOff+6], 1460) // gso_size acima de maxV6GSO -> deve clampar p/ 1420
	binary.LittleEndian.PutUint16(buf[readOff+6:readOff+8], 20)   // csum_start = 20
	binary.LittleEndian.PutUint16(buf[readOff+8:readOff+10], 16)  // csum_offset = 16

	ip4 := buf[readOff+vnetHdrSize : readOff+vnetHdrSize+20]
	ip4[0] = 0x45
	ip4[8] = 64
	ip4[9] = ipProtoTCP
	copy(ip4[12:16], clatV4[:])
	copy(ip4[16:20], dst4[:])

	// Pseudo-header positivo IPv4 (len=0 para GSO):
	var p4 uint32
	p4 += uint32(binary.BigEndian.Uint16(clatV4[0:2])) + uint32(binary.BigEndian.Uint16(clatV4[2:4]))
	p4 += uint32(binary.BigEndian.Uint16(dst4[0:2])) + uint32(binary.BigEndian.Uint16(dst4[2:4]))
	p4 += ipProtoTCP
	l4 := buf[readOff+vnetHdrSize+20 : readOff+vnetHdrSize+20+l4Len]
	binary.BigEndian.PutUint16(l4[16:18], fold16(p4))

	out6 := k.translatePacket(buf, readOff, vnetHdrSize+20+l4Len, true)
	if out6 == nil || len(out6) != vnetHdrSize+40+l4Len {
		t.Fatalf("bad GSO out6 len: %v", len(out6))
	}
	if out6[0] != vnetFlagNeedsCsum || out6[1] != vnetGSOTCPV6 {
		t.Fatalf("bad vnet flags/gso: %02x %02x", out6[0], out6[1])
	}
	if gotHdr := binary.LittleEndian.Uint16(out6[2:4]); gotHdr != 60 {
		t.Fatalf("expected hdr_len=60, got %d", gotHdr)
	}
	if gotMSS := binary.LittleEndian.Uint16(out6[4:6]); gotMSS != 1380 {
		t.Fatalf("expected clamped gso_size=1380, got %d", gotMSS)
	}
	if gotStart := binary.LittleEndian.Uint16(out6[6:8]); gotStart != 40 {
		t.Fatalf("expected csum_start=40, got %d", gotStart)
	}
	// Verifica pseudo-header positivo IPv6 (len=0):
	var p6 uint32
	for i := 0; i < 16; i += 2 {
		p6 += uint32(binary.BigEndian.Uint16(clatV6[i : i+2]))
		p6 += uint32(binary.BigEndian.Uint16(dst6[i : i+2]))
	}
	p6 += ipProtoTCP
	wantP6 := fold16(p6)
	gotP6 := binary.BigEndian.Uint16(out6[vnetHdrSize+40+16 : vnetHdrSize+40+18])
	if gotP6 != wantP6 {
		t.Fatalf("GSO IPv6 partial csum mismatch: got 0x%04x want 0x%04x", gotP6, wantP6)
	}
}

func TestClatICMPEchoAndRFC7050(t *testing.T) {
	addrs := []netip.Addr{
		netip.MustParseAddr("64:ff9b::c000:ab"),
		netip.MustParseAddr("64:ff9b::c000:aa"),
	}
	pref, ok := extractNAT64PrefixRFC7050(addrs)
	if !ok || pref != wellKnownNAT64 {
		t.Fatalf("RFC 7050 parse failed: ok=%v pref=%x", ok, pref)
	}

	clatV4 := [4]byte{192, 0, 0, 4}
	clatV6, _ := makeClatV6(netip.MustParseAddr("2804:18:156:37d5::1"))
	k := newClatKey(clatV4, clatV6, pref, clatMTU)
	dst4 := [4]byte{1, 1, 1, 1}

	buf := make([]byte, 24+20+16+32)
	readOff := 24
	ip4 := buf[readOff : readOff+20]
	ip4[0], ip4[8], ip4[9] = 0x45, 64, ipProtoICMP
	binary.BigEndian.PutUint16(ip4[2:4], 36)
	copy(ip4[12:16], clatV4[:])
	copy(ip4[16:20], dst4[:])
	binary.BigEndian.PutUint16(ip4[10:12], ipv4HeaderChecksum(ip4))
	icmp := buf[readOff+20 : readOff+36]
	icmp[0] = 8 // Echo Request
	binary.BigEndian.PutUint16(icmp[4:6], 0x1234)
	binary.BigEndian.PutUint16(icmp[6:8], 1)
	copy(icmp[8:], "01234567")
	binary.BigEndian.PutUint16(icmp[2:4], ^fold16(csumBytes(icmp)))

	out6 := k.translatePacket(buf, readOff, 36, false)
	if out6 == nil || out6[6] != ipProtoICMPv6 || out6[40] != 128 {
		t.Fatalf("bad ICMPv6 Echo Request: %x", out6)
	}
	if ipv6L4Checksum(out6[8:24], out6[24:40], ipProtoICMPv6, out6[40:]) != 0 {
		t.Fatal("invalid ICMPv6 checksum")
	}

	// Simula Echo Reply (129) de volta para IPv4 (0)
	rev := make([]byte, 24+len(out6)+32)
	copy(rev[readOff:], out6)
	copy(rev[readOff+8:readOff+24], out6[24:40])
	copy(rev[readOff+24:readOff+40], out6[8:24])
	rev[readOff+40] = 129
	rev[readOff+42], rev[readOff+43] = 0, 0
	binary.BigEndian.PutUint16(rev[readOff+42:readOff+44], ipv6L4Checksum(rev[readOff+8:readOff+24], rev[readOff+24:readOff+40], ipProtoICMPv6, rev[readOff+40:readOff+len(out6)]))

	out4 := k.translatePacket(rev, readOff, len(out6), false)
	if out4 == nil || out4[9] != ipProtoICMP || out4[20] != 0 {
		t.Fatalf("bad ICMPv4 Echo Reply: %x", out4)
	}
	if ^fold16(csumBytes(out4[20:])) != 0 {
		t.Fatal("invalid ICMPv4 reply checksum")
	}
}

type fakeClatDP struct {
	key    atomic.Pointer[clatKey]
	closed atomic.Bool
}

func (f *fakeClatDP) UpdateKey(k *clatKey) { f.key.Store(k) }
func (f *fakeClatDP) Stats() clatDataplaneStats {
	return clatDataplaneStats{Queues: 1, VnetHdr: true, RxPackets: 10, TxPackets: 20}
}
func (f *fakeClatDP) Close() { f.closed.Store(true) }

func TestClatServiceLifecycleAndPrefixRotation(t *testing.T) {
	sh := &simRouter{}
	c := NewClatService(sh, nil, nil)
	var dp *fakeClatDP
	c.startDP = func(_ string, k *clatKey) (clatDataplane, error) {
		dp = &fakeClatDP{}
		dp.key.Store(k)
		return dp, nil
	}
	c.lookup64 = func(_ context.Context) ([12]byte, string, bool) {
		return wellKnownNAT64, "rfc7050", true
	}

	wan := clatWANInfo{HasNativeV4: false, V6Iface: "ccmni2", V6Addr: netip.MustParseAddr("2804:18:156:37d5::1")}
	c.detectWAN = func() clatWANInfo { return wan }

	c.Reconcile(context.Background())
	st := c.Status()
	if st["active"] != true || st["wan_iface"] != "ccmni2" || st["nat64_source"] != "rfc7050" || st["queues"] != 1 {
		t.Fatalf("expected active clat, got %v", st)
	}

	// Rotacao de /64 da operadora -> hot-swap sem fechar o dataplane!
	firstDP := dp
	wan.V6Addr = netip.MustParseAddr("2804:18:999:aaaa::2")
	c.Reconcile(context.Background())
	if firstDP.closed.Load() {
		t.Fatal("prefix rotation should hot-swap without closing dataplane")
	}
	if st2 := c.Status(); st2["clat_ipv6"] != "2804:18:999:aaaa::464:1" {
		t.Fatalf("expected rotated clat_ipv6, got %v", st2["clat_ipv6"])
	}

	// Se WAN ganhar IPv4 nativo em modo auto -> desativa automaticamente!
	wan.HasNativeV4 = true
	c.Reconcile(context.Background())
	if !firstDP.closed.Load() || c.Status()["active"] != false {
		t.Fatalf("expected auto teardown on native IPv4, got %v", c.Status())
	}

	// Reabilita em modo "on" mesmo com v4 nativo, depois "off".
	if _, err := c.SetMode(context.Background(), "on"); err != nil {
		t.Fatal(err)
	}
	if c.Status()["active"] != true {
		t.Fatal("expected active in mode=on")
	}
	if _, err := c.SetMode(context.Background(), "off"); err != nil {
		t.Fatal(err)
	}
	if c.Status()["active"] != false {
		t.Fatal("expected inactive in mode=off")
	}
	_ = time.Second
}

func BenchmarkClatTranslate1500(b *testing.B) {
	clatV4 := [4]byte{192, 0, 0, 4}
	clatV6, _ := makeClatV6(netip.MustParseAddr("2804:18:156:37d5::1"))
	k := newClatKey(clatV4, clatV6, wellKnownNAT64, clatMTU)
	buf := make([]byte, 24+vnetHdrSize+1500+64)
	readOff := 24
	orig := make([]byte, vnetHdrSize+1460)
	orig[vnetHdrSize+0] = 0x45
	binary.BigEndian.PutUint16(orig[vnetHdrSize+2:vnetHdrSize+4], 1460)
	orig[vnetHdrSize+8] = 64
	orig[vnetHdrSize+9] = ipProtoTCP
	copy(orig[vnetHdrSize+12:vnetHdrSize+16], clatV4[:])
	copy(orig[vnetHdrSize+16:vnetHdrSize+20], []byte{149, 154, 167, 51})
	b.SetBytes(1460)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		copy(buf[readOff:], orig[:vnetHdrSize+20])
		if k.translatePacket(buf, readOff, len(orig), true) == nil {
			b.Fatal("nil")
		}
	}
}
