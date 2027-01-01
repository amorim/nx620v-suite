package main

import (
	"encoding/binary"
	"net/netip"
)

// Constantes virtio_net_hdr (Linux <linux/virtio_net.h>, 10 bytes sem num_buffers).
const (
	vnetHdrSize = 10

	vnetFlagNeedsCsum = 1 << 0
	vnetFlagDataValid = 1 << 1

	vnetGSONone  = 0
	vnetGSOTCPV4 = 1
	vnetGSOUDP   = 3
	vnetGSOTCPV6 = 4
	vnetGSOECN   = 0x80

	ipProtoICMP   = 1
	ipProtoTCP    = 6
	ipProtoUDP    = 17
	ipProtoFrag6  = 44
	ipProtoICMPv6 = 58
)

// clatKey guarda os enderecos e o delta constante de checksum pre-calculado.
// Como src4=clatV4, src6=clatV6 e dst6=nat64Prefix96||dst4, dst4 cancela na diferenca
// dos pseudo-headers: a correcao de checksum L4 (TCP/UDP) e uma constante de 16 bits!
type clatKey struct {
	clatV4        [4]byte
	clatV6        [16]byte
	nat64Prefix96 [12]byte
	maxV6GSO      uint16 // MSS maximo seguro em IPv6 (ex.: 1420 para caber em MTU 1500)
	delta4to6     uint16 // soma 1's-complement positiva (clatV6 + nat64Prefix96 - clatV4)
	delta6to4     uint16 // ~delta4to6 (clatV4 - clatV6 - nat64Prefix96)
}

func newClatKey(clatV4 [4]byte, clatV6 [16]byte, nat64Prefix96 [12]byte, clatMTU int) *clatKey {
	var sum uint32
	for i := 0; i < 16; i += 2 {
		sum += uint32(binary.BigEndian.Uint16(clatV6[i : i+2]))
	}
	for i := 0; i < 12; i += 2 {
		sum += uint32(binary.BigEndian.Uint16(nat64Prefix96[i : i+2]))
	}
	// Subtrair clatV4 em complemento de 1 equivale a somar ^clatV4.
	sum += uint32(^binary.BigEndian.Uint16(clatV4[0:2]))
	sum += uint32(^binary.BigEndian.Uint16(clatV4[2:4]))
	d46 := fold16(sum)
	maxGSO := uint16(1380)
	if clatMTU > 80 && clatMTU-40 < int(maxGSO) {
		maxGSO = uint16(clatMTU - 40)
	}
	return &clatKey{
		clatV4:        clatV4,
		clatV6:        clatV6,
		nat64Prefix96: nat64Prefix96,
		maxV6GSO:      maxGSO,
		delta4to6:     d46,
		delta6to4:     ^d46,
	}
}

func fold16(sum uint32) uint16 {
	for sum > 0xffff {
		sum = (sum & 0xffff) + (sum >> 16)
	}
	return uint16(sum)
}

func add16(a, b uint16) uint16 {
	s := uint32(a) + uint32(b)
	if s > 0xffff {
		s = (s & 0xffff) + 1
	}
	return uint16(s)
}

// adjustCompleteCsum aplica delta (positivo em 1's-complement) a um checksum armazenado invertido (~sum).
func adjustCompleteCsum(oldCsum, delta uint16) uint16 {
	s := add16(^oldCsum, delta)
	res := ^s
	return res
}

func csumBytes(b []byte) uint32 {
	var sum uint32
	n := len(b)
	i := 0
	for ; i+1 < n; i += 2 {
		sum += uint32(binary.BigEndian.Uint16(b[i : i+2]))
	}
	if i < n {
		sum += uint32(b[i]) << 8
	}
	return sum
}

func ipv4HeaderChecksum(h []byte) uint16 {
	var sum uint32
	for i := 0; i < len(h); i += 2 {
		if i == 10 {
			continue
		}
		sum += uint32(binary.BigEndian.Uint16(h[i : i+2]))
	}
	return ^fold16(sum)
}

func ipv6L4Checksum(src6, dst6 []byte, proto byte, l4 []byte) uint16 {
	var sum uint32
	for i := 0; i < 16; i += 2 {
		sum += uint32(binary.BigEndian.Uint16(src6[i : i+2]))
		sum += uint32(binary.BigEndian.Uint16(dst6[i : i+2]))
	}
	l := uint32(len(l4))
	sum += (l >> 16) + (l & 0xffff)
	sum += uint32(proto)
	sum += csumBytes(l4)
	return ^fold16(sum)
}

// translatePacket traduz in-place dentro de buf (lido em buf[readOff : readOff+n]).
// readOff deve ser >= 20 para permitir expansao IPv4->IPv6 zero-copy sem copiar o payload.
// Retorna a fatia pronta para escrita no TUN (ou nil se o pacote deve ser descartado).
func (k *clatKey) translatePacket(buf []byte, readOff, n int, vnet bool) []byte {
	hdrOff := 0
	if vnet {
		if n < vnetHdrSize+20 {
			return nil
		}
		hdrOff = vnetHdrSize
	} else if n < 20 {
		return nil
	}
	ipOff := readOff + hdrOff
	ver := buf[ipOff] >> 4
	switch ver {
	case 4:
		return k.translate4to6(buf, readOff, n, vnet)
	case 6:
		return k.translate6to4(buf, readOff, n, vnet)
	default:
		return nil
	}
}

func (k *clatKey) translate4to6(buf []byte, readOff, n int, vnet bool) []byte {
	hdrOff := 0
	if vnet {
		hdrOff = vnetHdrSize
	}
	ipOff := readOff + hdrOff
	pktLen := n - hdrOff
	if pktLen < 20 {
		return nil
	}
	ihl := int(buf[ipOff]&0x0f) * 4
	if ihl < 20 || ihl > pktLen {
		return nil
	}
	// Verifica src == clatV4 (ignora trafego espurio / multicast / broadcast).
	if buf[ipOff+12] != k.clatV4[0] || buf[ipOff+13] != k.clatV4[1] || buf[ipOff+14] != k.clatV4[2] || buf[ipOff+15] != k.clatV4[3] {
		return nil
	}
	// Ignora multicast (224.0.0.0/4) e broadcast limitado.
	if buf[ipOff+16]&0xf0 == 0xe0 || (buf[ipOff+16] == 255 && buf[ipOff+17] == 255 && buf[ipOff+18] == 255 && buf[ipOff+19] == 255) {
		return nil
	}

	tos := buf[ipOff+1]
	totLen := int(binary.BigEndian.Uint16(buf[ipOff+2 : ipOff+4]))
	// Em pacotes GSO (TSO4), ip.tot_len pode vir 0 ou < pktLen; usa pktLen real.
	var vFlags, vGSO byte
	var vHdrLen, vGSOSize, vCsumStart, vCsumOff uint16
	if vnet {
		vFlags = buf[readOff+0]
		vGSO = buf[readOff+1]
		vHdrLen = binary.LittleEndian.Uint16(buf[readOff+2 : readOff+4])
		vGSOSize = binary.LittleEndian.Uint16(buf[readOff+4 : readOff+6])
		vCsumStart = binary.LittleEndian.Uint16(buf[readOff+6 : readOff+8])
		vCsumOff = binary.LittleEndian.Uint16(buf[readOff+8 : readOff+10])
	}
	if vGSO == vnetGSONone && totLen >= ihl && totLen < pktLen {
		pktLen = totLen
	}
	payloadLen := pktLen - ihl
	fragField := binary.BigEndian.Uint16(buf[ipOff+6 : ipOff+8])
	mf := (fragField & 0x2000) != 0
	fragOff := fragField & 0x1fff
	isFrag := mf || fragOff != 0
	id16 := binary.BigEndian.Uint16(buf[ipOff+4 : ipOff+6])
	ttl := buf[ipOff+8]
	if ttl <= 1 {
		return nil
	}
	proto := buf[ipOff+9]
	var dst4 [4]byte
	copy(dst4[:], buf[ipOff+16:ipOff+20])

	// L4 original fica em buf[ipOff+ihl : ipOff+pktLen].
	l4Off := ipOff + ihl
	l4 := buf[l4Off : ipOff+pktLen]

	// Calcula onde escrever o novo cabecalho IPv6 (zero-copy para ihl==20 e sem fragmento!).
	extLen := 0
	if isFrag {
		extLen = 8
	}
	newIPOff := l4Off - 40 - extLen
	if newIPOff < hdrOff {
		// Caso raro: ihl > 20 com headroom insuficiente ou fragmento -> move payload para direita.
		newIPOff = hdrOff
		newL4Off := newIPOff + 40 + extLen
		if newL4Off+payloadLen > len(buf) {
			return nil
		}
		copy(buf[newL4Off:newL4Off+payloadLen], l4)
		l4 = buf[newL4Off : newL4Off+payloadLen]
	}
	outStart := newIPOff - hdrOff

	// Monta destino IPv6 = nat64Prefix96 || dst4.
	var dst6 [16]byte
	copy(dst6[:12], k.nat64Prefix96[:])
	copy(dst6[12:16], dst4[:])

	nextHdr := proto
	if !isFrag {
		switch proto {
		case ipProtoTCP:
			if len(l4) < 20 {
				return nil
			}
			old := binary.BigEndian.Uint16(l4[16:18])
			if vnet && (vFlags&vnetFlagNeedsCsum) != 0 {
				binary.BigEndian.PutUint16(l4[16:18], add16(old, k.delta4to6))
			} else {
				binary.BigEndian.PutUint16(l4[16:18], adjustCompleteCsum(old, k.delta4to6))
			}
		case ipProtoUDP:
			if len(l4) < 8 {
				return nil
			}
			old := binary.BigEndian.Uint16(l4[6:8])
			if vnet && (vFlags&vnetFlagNeedsCsum) != 0 {
				binary.BigEndian.PutUint16(l4[6:8], add16(old, k.delta4to6))
			} else if old == 0 {
				// IPv6 proibe UDP checksum 0: calcula completo.
				l4[6], l4[7] = 0, 0
				c := ipv6L4Checksum(k.clatV6[:], dst6[:], ipProtoUDP, l4)
				if c == 0 {
					c = 0xffff
				}
				binary.BigEndian.PutUint16(l4[6:8], c)
			} else {
				c := adjustCompleteCsum(old, k.delta4to6)
				if c == 0 {
					c = 0xffff
				}
				binary.BigEndian.PutUint16(l4[6:8], c)
			}
		case ipProtoICMP:
			nextHdr = ipProtoICMPv6
			newL4, ok := k.translateICMP4to6(l4, dst6[:])
			if !ok {
				return nil
			}
			if len(newL4) != len(l4) {
				// ICMP erro com pacote interno reescrito (+20 bytes): copia para buf.
				newL4Off := newIPOff + 40
				if newL4Off+len(newL4) > len(buf) {
					return nil
				}
				copy(buf[newL4Off:], newL4)
				l4 = buf[newL4Off : newL4Off+len(newL4)]
				payloadLen = len(newL4)
			}
			vFlags &^= vnetFlagNeedsCsum
			vGSO = vnetGSONone
		}
	} else {
		// Fragmento IPv4 -> IPv6 Fragment Header (8 bytes).
		if proto == ipProtoICMP {
			return nil // nao traduz ICMP fragmentado
		}
		if fragOff == 0 {
			switch proto {
			case ipProtoTCP:
				if len(l4) >= 18 {
					old := binary.BigEndian.Uint16(l4[16:18])
					binary.BigEndian.PutUint16(l4[16:18], adjustCompleteCsum(old, k.delta4to6))
				}
			case ipProtoUDP:
				if len(l4) >= 8 {
					old := binary.BigEndian.Uint16(l4[6:8])
					if old == 0 {
						return nil // RFC 7915: UDP fragmentado sem checksum deve ser descartado
					}
					c := adjustCompleteCsum(old, k.delta4to6)
					if c == 0 {
						c = 0xffff
					}
					binary.BigEndian.PutUint16(l4[6:8], c)
				}
			}
		}
		fh := buf[newIPOff+40 : newIPOff+48]
		fh[0] = proto
		fh[1] = 0
		fo := fragOff << 3
		if mf {
			fo |= 1
		}
		binary.BigEndian.PutUint16(fh[2:4], fo)
		binary.BigEndian.PutUint32(fh[4:8], uint32(id16))
		nextHdr = ipProtoFrag6
		vFlags &^= vnetFlagNeedsCsum
		vGSO = vnetGSONone
	}

	// Escreve cabecalho IPv6 (40 bytes).
	ip6 := buf[newIPOff : newIPOff+40]
	ip6[0] = 0x60 | (tos >> 4)
	ip6[1] = (tos & 0x0f) << 4
	ip6[2] = 0
	ip6[3] = 0
	v6PayLen := payloadLen + extLen
	if v6PayLen > 0xffff {
		binary.BigEndian.PutUint16(ip6[4:6], 0) // GSO > 64KB: kernel recalcula por segmento
	} else {
		binary.BigEndian.PutUint16(ip6[4:6], uint16(v6PayLen))
	}
	ip6[6] = nextHdr
	ip6[7] = ttl - 1
	copy(ip6[8:24], k.clatV6[:])
	copy(ip6[24:40], dst6[:])

	// Escreve virtio_net_hdr traduzido.
	if vnet {
		deltaHdr := 40 + extLen - ihl
		if (vGSO & 0x7f) == vnetGSOTCPV4 {
			vGSO = (vGSO & vnetGSOECN) | vnetGSOTCPV6
			if vGSOSize > k.maxV6GSO {
				vGSOSize = k.maxV6GSO
			}
		} else if (vGSO & 0x7f) != vnetGSONone {
			vGSO = vnetGSONone
			vGSOSize = 0
		}
		if (vFlags & vnetFlagNeedsCsum) != 0 {
			vCsumStart = uint16(int(vCsumStart) + deltaHdr)
		}
		if vHdrLen > 0 {
			vHdrLen = uint16(int(vHdrLen) + deltaHdr)
		}
		buf[outStart+0] = vFlags
		buf[outStart+1] = vGSO
		binary.LittleEndian.PutUint16(buf[outStart+2:outStart+4], vHdrLen)
		binary.LittleEndian.PutUint16(buf[outStart+4:outStart+6], vGSOSize)
		binary.LittleEndian.PutUint16(buf[outStart+6:outStart+8], vCsumStart)
		binary.LittleEndian.PutUint16(buf[outStart+8:outStart+10], vCsumOff)
	}

	return buf[outStart : newIPOff+40+extLen+payloadLen]
}

func (k *clatKey) translate6to4(buf []byte, readOff, n int, vnet bool) []byte {
	hdrOff := 0
	if vnet {
		hdrOff = vnetHdrSize
	}
	ipOff := readOff + hdrOff
	pktLen := n - hdrOff
	if pktLen < 40 {
		return nil
	}
	// Verifica dst == clatV6 e src inicia com nat64Prefix96.
	for i := 0; i < 16; i++ {
		if buf[ipOff+24+i] != k.clatV6[i] {
			return nil
		}
	}
	for i := 0; i < 12; i++ {
		if buf[ipOff+8+i] != k.nat64Prefix96[i] {
			return nil
		}
	}

	var vFlags, vGSO byte
	var vHdrLen, vGSOSize, vCsumStart, vCsumOff uint16
	if vnet {
		vFlags = buf[readOff+0]
		vGSO = buf[readOff+1]
		vHdrLen = binary.LittleEndian.Uint16(buf[readOff+2 : readOff+4])
		vGSOSize = binary.LittleEndian.Uint16(buf[readOff+4 : readOff+6])
		vCsumStart = binary.LittleEndian.Uint16(buf[readOff+6 : readOff+8])
		vCsumOff = binary.LittleEndian.Uint16(buf[readOff+8 : readOff+10])
	}

	tc := ((buf[ipOff] & 0x0f) << 4) | (buf[ipOff+1] >> 4)
	payLen := int(binary.BigEndian.Uint16(buf[ipOff+4 : ipOff+6]))
	if vGSO == vnetGSONone && payLen > 0 && 40+payLen < pktLen {
		pktLen = 40 + payLen
	}
	nextHdr := buf[ipOff+6]
	hopLimit := buf[ipOff+7]
	if hopLimit <= 1 {
		return nil
	}

	var src4 [4]byte
	copy(src4[:], buf[ipOff+20:ipOff+24])
	var src6 [16]byte
	copy(src6[:], buf[ipOff+8:ipOff+24])

	// Suporte a IPv6 Fragment Header (44).
	l4Off := ipOff + 40
	var fragFlagsOff uint16 = 0x4000 // DF=1 por padrao (RFC 7915)
	var id16 uint16
	isFrag := false
	fragOff := uint16(0)
	if nextHdr == ipProtoFrag6 {
		if pktLen < 48 {
			return nil
		}
		fh := buf[ipOff+40 : ipOff+48]
		nextHdr = fh[0]
		fo := binary.BigEndian.Uint16(fh[2:4])
		fragOff = fo >> 3
		mf := (fo & 1) != 0
		id16 = uint16(binary.BigEndian.Uint32(fh[4:8]))
		fragFlagsOff = fragOff
		if mf {
			fragFlagsOff |= 0x2000
		}
		isFrag = mf || fragOff != 0
		l4Off = ipOff + 48
		vFlags &^= vnetFlagNeedsCsum
		vGSO = vnetGSONone
	}

	l4Len := (ipOff + pktLen) - l4Off
	if l4Len < 0 {
		return nil
	}
	l4 := buf[l4Off : l4Off+l4Len]

	// Novo cabecalho IPv4 fica exatamente 20 bytes antes de l4 (ZERO-COPY!).
	newIPOff := l4Off - 20
	outStart := newIPOff - hdrOff

	proto := nextHdr
	if !isFrag || fragOff == 0 {
		switch nextHdr {
		case ipProtoTCP:
			if len(l4) < 20 {
				return nil
			}
			old := binary.BigEndian.Uint16(l4[16:18])
			if vnet && (vFlags&vnetFlagNeedsCsum) != 0 {
				binary.BigEndian.PutUint16(l4[16:18], add16(old, k.delta6to4))
			} else {
				binary.BigEndian.PutUint16(l4[16:18], adjustCompleteCsum(old, k.delta6to4))
			}
		case ipProtoUDP:
			if len(l4) < 8 {
				return nil
			}
			old := binary.BigEndian.Uint16(l4[6:8])
			if vnet && (vFlags&vnetFlagNeedsCsum) != 0 {
				binary.BigEndian.PutUint16(l4[6:8], add16(old, k.delta6to4))
			} else if old != 0 {
				c := adjustCompleteCsum(old, k.delta6to4)
				if c == 0 {
					c = 0xffff
				}
				binary.BigEndian.PutUint16(l4[6:8], c)
			}
		case ipProtoICMPv6:
			if isFrag {
				return nil
			}
			proto = ipProtoICMP
			newL4, ok := k.translateICMP6to4(l4, src6[:])
			if !ok {
				return nil
			}
			if len(newL4) != len(l4) {
				copy(buf[l4Off:], newL4)
				l4Len = len(newL4)
			}
			vFlags &^= vnetFlagNeedsCsum
			vGSO = vnetGSONone
		}
	}

	// Escreve cabecalho IPv4 (20 bytes).
	ip4 := buf[newIPOff : newIPOff+20]
	ip4[0] = 0x45
	ip4[1] = tc
	v4Tot := 20 + l4Len
	if v4Tot > 0xffff {
		binary.BigEndian.PutUint16(ip4[2:4], 0)
	} else {
		binary.BigEndian.PutUint16(ip4[2:4], uint16(v4Tot))
	}
	binary.BigEndian.PutUint16(ip4[4:6], id16)
	binary.BigEndian.PutUint16(ip4[6:8], fragFlagsOff)
	ip4[8] = hopLimit - 1
	ip4[9] = proto
	ip4[10] = 0
	ip4[11] = 0
	copy(ip4[12:16], src4[:])
	copy(ip4[16:20], k.clatV4[:])
	binary.BigEndian.PutUint16(ip4[10:12], ipv4HeaderChecksum(ip4))

	// Escreve virtio_net_hdr traduzido.
	if vnet {
		deltaHdr := 20 - (l4Off - ipOff) // normalmente -20
		if (vGSO & 0x7f) == vnetGSOTCPV6 {
			vGSO = (vGSO & vnetGSOECN) | vnetGSOTCPV4
		} else if (vGSO & 0x7f) != vnetGSONone {
			vGSO = vnetGSONone
			vGSOSize = 0
		}
		if (vFlags & vnetFlagNeedsCsum) != 0 {
			if int(vCsumStart)+deltaHdr < 20 {
				vFlags &^= vnetFlagNeedsCsum
			} else {
				vCsumStart = uint16(int(vCsumStart) + deltaHdr)
			}
		}
		if vHdrLen > 0 && int(vHdrLen)+deltaHdr >= 20 {
			vHdrLen = uint16(int(vHdrLen) + deltaHdr)
		}
		buf[outStart+0] = vFlags
		buf[outStart+1] = vGSO
		binary.LittleEndian.PutUint16(buf[outStart+2:outStart+4], vHdrLen)
		binary.LittleEndian.PutUint16(buf[outStart+4:outStart+6], vGSOSize)
		binary.LittleEndian.PutUint16(buf[outStart+6:outStart+8], vCsumStart)
		binary.LittleEndian.PutUint16(buf[outStart+8:outStart+10], vCsumOff)
	}

	return buf[outStart : newIPOff+20+l4Len]
}

// translateICMP4to6 traduz ICMPv4 -> ICMPv6 segundo RFC 7915 secao 4.2.
func (k *clatKey) translateICMP4to6(l4 []byte, dst6 []byte) ([]byte, bool) {
	if len(l4) < 8 {
		return nil, false
	}
	typ, code := l4[0], l4[1]
	switch typ {
	case 8: // Echo Request -> 128/0
		if code != 0 {
			return nil, false
		}
		l4[0], l4[1], l4[2], l4[3] = 128, 0, 0, 0
		binary.BigEndian.PutUint16(l4[2:4], ipv6L4Checksum(k.clatV6[:], dst6, ipProtoICMPv6, l4))
		return l4, true
	case 0: // Echo Reply -> 129/0
		if code != 0 {
			return nil, false
		}
		l4[0], l4[1], l4[2], l4[3] = 129, 0, 0, 0
		binary.BigEndian.PutUint16(l4[2:4], ipv6L4Checksum(k.clatV6[:], dst6, ipProtoICMPv6, l4))
		return l4, true
	case 3: // Destination Unreachable
		var t6, c6 byte
		var mtu32 uint32
		switch code {
		case 0, 1, 6, 7, 8, 11, 12:
			t6, c6 = 1, 0 // No route to destination
		case 2:
			t6, c6 = 4, 1 // Unrecognized Next Header
		case 3:
			t6, c6 = 1, 4 // Port unreachable
		case 4: // Fragmentation needed -> Packet Too Big (type 2)
			t6, c6 = 2, 0
			m := uint32(binary.BigEndian.Uint16(l4[6:8]))
			if m < 68 {
				m = 1280
			} else {
				m += 20
				if m < 1280 {
					m = 1280
				}
			}
			mtu32 = m
		case 9, 10, 13, 15:
			t6, c6 = 1, 1 // Administratively prohibited
		default:
			return nil, false
		}
		inner := k.translateInner4to6(l4[8:])
		if len(inner) == 0 {
			return nil, false
		}
		out := make([]byte, 8+len(inner))
		out[0], out[1] = t6, c6
		if t6 == 2 {
			binary.BigEndian.PutUint32(out[4:8], mtu32)
		}
		copy(out[8:], inner)
		binary.BigEndian.PutUint16(out[2:4], ipv6L4Checksum(k.clatV6[:], dst6, ipProtoICMPv6, out))
		return out, true
	case 11: // Time Exceeded -> Type 3
		inner := k.translateInner4to6(l4[8:])
		if len(inner) == 0 {
			return nil, false
		}
		out := make([]byte, 8+len(inner))
		out[0], out[1] = 3, code
		copy(out[8:], inner)
		binary.BigEndian.PutUint16(out[2:4], ipv6L4Checksum(k.clatV6[:], dst6, ipProtoICMPv6, out))
		return out, true
	default:
		return nil, false
	}
}

// translateICMP6to4 traduz ICMPv6 -> ICMPv4 segundo RFC 7915 secao 5.2.
func (k *clatKey) translateICMP6to4(l4 []byte, _ []byte) ([]byte, bool) {
	if len(l4) < 8 {
		return nil, false
	}
	typ, code := l4[0], l4[1]
	switch typ {
	case 128: // Echo Request -> 8/0
		l4[0], l4[1], l4[2], l4[3] = 8, 0, 0, 0
		binary.BigEndian.PutUint16(l4[2:4], ^fold16(csumBytes(l4)))
		return l4, true
	case 129: // Echo Reply -> 0/0
		l4[0], l4[1], l4[2], l4[3] = 0, 0, 0, 0
		binary.BigEndian.PutUint16(l4[2:4], ^fold16(csumBytes(l4)))
		return l4, true
	case 1: // Destination Unreachable
		var c4 byte
		switch code {
		case 0, 2, 3:
			c4 = 1 // Host unreachable
		case 1:
			c4 = 10 // Administratively prohibited
		case 4:
			c4 = 3 // Port unreachable
		default:
			return nil, false
		}
		inner := k.translateInner6to4(l4[8:])
		if len(inner) == 0 {
			return nil, false
		}
		out := make([]byte, 8+len(inner))
		out[0], out[1] = 3, c4
		copy(out[8:], inner)
		binary.BigEndian.PutUint16(out[2:4], ^fold16(csumBytes(out)))
		return out, true
	case 2: // Packet Too Big -> Type 3 Code 4 (Frag Needed)
		mtu := binary.BigEndian.Uint32(l4[4:8])
		if mtu > 1500 {
			mtu = 1500
		}
		if mtu > 20 {
			mtu -= 20
		}
		inner := k.translateInner6to4(l4[8:])
		if len(inner) == 0 {
			return nil, false
		}
		out := make([]byte, 8+len(inner))
		out[0], out[1] = 3, 4
		binary.BigEndian.PutUint16(out[6:8], uint16(mtu))
		copy(out[8:], inner)
		binary.BigEndian.PutUint16(out[2:4], ^fold16(csumBytes(out)))
		return out, true
	case 3: // Time Exceeded -> Type 11
		inner := k.translateInner6to4(l4[8:])
		if len(inner) == 0 {
			return nil, false
		}
		out := make([]byte, 8+len(inner))
		out[0], out[1] = 11, code
		copy(out[8:], inner)
		binary.BigEndian.PutUint16(out[2:4], ^fold16(csumBytes(out)))
		return out, true
	default:
		return nil, false
	}
}

func (k *clatKey) translateInner4to6(in []byte) []byte {
	if len(in) < 20 || (in[0]>>4) != 4 {
		return nil
	}
	ihl := int(in[0]&0x0f) * 4
	if ihl < 20 || ihl > len(in) {
		return nil
	}
	rest := in[ihl:]
	if len(rest) > 1200 {
		rest = rest[:1200]
	}
	out := make([]byte, 40+len(rest))
	out[0] = 0x60 | (in[1] >> 4)
	out[1] = (in[1] & 0x0f) << 4
	binary.BigEndian.PutUint16(out[4:6], uint16(len(rest)))
	proto := in[9]
	if proto == ipProtoICMP {
		proto = ipProtoICMPv6
	}
	out[6] = proto
	out[7] = in[8]
	// Pacote interno de erro ICMP recebido do lado IPv4 foi originado pelo peer -> src=nat64||src4, dst=clatV6
	if in[12] == k.clatV4[0] && in[13] == k.clatV4[1] && in[14] == k.clatV4[2] && in[15] == k.clatV4[3] {
		copy(out[8:24], k.clatV6[:])
		copy(out[24:36], k.nat64Prefix96[:])
		copy(out[36:40], in[16:20])
	} else {
		copy(out[8:20], k.nat64Prefix96[:])
		copy(out[20:24], in[12:16])
		copy(out[24:40], k.clatV6[:])
	}
	copy(out[40:], rest)
	return out
}

func (k *clatKey) translateInner6to4(in []byte) []byte {
	if len(in) < 40 || (in[0]>>4) != 6 {
		return nil
	}
	rest := in[40:]
	if len(rest) > 528 {
		rest = rest[:528]
	}
	out := make([]byte, 20+len(rest))
	out[0] = 0x45
	out[1] = ((in[0] & 0x0f) << 4) | (in[1] >> 4)
	binary.BigEndian.PutUint16(out[2:4], uint16(len(out)))
	out[6] = 0x40
	out[8] = in[7]
	proto := in[6]
	if proto == ipProtoICMPv6 {
		proto = ipProtoICMP
	}
	out[9] = proto
	// No erro ICMPv6 recebido da rede, o pacote ofensor original saiu do CLAT (src=clatV6, dst=nat64||dst4).
	copy(out[12:16], k.clatV4[:])
	copy(out[16:20], in[36:40])
	binary.BigEndian.PutUint16(out[10:12], ipv4HeaderChecksum(out[:20]))
	copy(out[20:], rest)
	// Se o ofensor era ICMPv6 Echo Request (128), restaura tipo ICMPv4 Echo Request (8) para casar com ping/traceroute!
	if proto == ipProtoICMP && len(rest) >= 4 && out[20] == 128 {
		out[20] = 8
	}
	return out
}

// extractNAT64PrefixRFC7050 extrai o prefixo /96 a partir das respostas AAAA de ipv4only.arpa
// (RFC 7050: os 32 bits finais devem ser 192.0.0.170 ou 192.0.0.171).
func extractNAT64PrefixRFC7050(addrs []netip.Addr) ([12]byte, bool) {
	var p [12]byte
	for _, a := range addrs {
		if !a.Is6() || a.Is4In6() {
			continue
		}
		b := a.As16()
		if b[12] == 192 && b[13] == 0 && b[14] == 0 && (b[15] == 170 || b[15] == 171) {
			copy(p[:], b[:12])
			return p, true
		}
	}
	return p, false
}

// makeClatV6 constroi <wanPrefix64>::464:1 dentro do /64 atribuido pela operadora.
func makeClatV6(wanIP netip.Addr) ([16]byte, bool) {
	var out [16]byte
	if !wanIP.Is6() || wanIP.Is4In6() || !wanIP.IsGlobalUnicast() {
		return out, false
	}
	b := wanIP.As16()
	copy(out[:8], b[:8])
	out[12] = 0x04
	out[13] = 0x64
	out[14] = 0x00
	out[15] = 0x01
	return out, true
}
