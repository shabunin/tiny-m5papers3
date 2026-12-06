package router

const (
	ethernetHeaderLen = 14
	etherTypeIPv4     = 0x0800
	etherTypeARP      = 0x0806

	ipProtocolTCP  = 6
	ipProtocolUDP  = 17
	ipProtocolICMP = 1
)

type parsedPacket struct {
	ipOffset        int
	headerLen       int
	totalLen        int
	transportOffset int
	transportLen    int

	ttl      uint8
	protocol uint8
	srcIP    [4]byte
	dstIP    [4]byte

	sourcePortOffset int
	destPortOffset   int
	srcPort          uint16
	dstPort          uint16
	tcpFlags         uint8
}

func (p *parsedPacket) tcpInitialSYN() bool {
	const synACKFINRST = 0x02 | 0x10 | 0x01 | 0x04
	return p.tcpFlags&synACKFINRST == 0x02
}

// parseIPv4Frame validates all lengths and both IPv4 and transport checksums.
// Ethernet padding beyond IPv4 Total Length is ignored. No slices are retained.
func parseIPv4Frame(frame []byte) (parsedPacket, DropReason) {
	var p parsedPacket
	p.ipOffset = ethernetHeaderLen
	if len(frame) < ethernetHeaderLen+20 {
		return p, DropMalformed
	}
	ip := frame[p.ipOffset:]
	if ip[0]>>4 != 4 {
		return p, DropMalformed
	}
	p.headerLen = int(ip[0]&0x0f) * 4
	if p.headerLen < 20 || p.headerLen > len(ip) {
		return p, DropMalformed
	}
	p.totalLen = int(get16(ip[2:]))
	if p.totalLen < p.headerLen || p.totalLen > len(ip) {
		return p, DropMalformed
	}
	if internetChecksum(ip[:p.headerLen]) != 0 {
		return p, DropChecksum
	}
	fragment := get16(ip[6:])
	if fragment&0x3fff != 0 { // More Fragments or a nonzero fragment offset.
		return p, DropFragment
	}
	p.ttl = ip[8]
	p.protocol = ip[9]
	copy(p.srcIP[:], ip[12:16])
	copy(p.dstIP[:], ip[16:20])
	p.transportOffset = p.ipOffset + p.headerLen
	p.transportLen = p.totalLen - p.headerLen
	transport := frame[p.transportOffset : p.ipOffset+p.totalLen]

	switch p.protocol {
	case ipProtocolTCP:
		if len(transport) < 20 {
			return p, DropMalformed
		}
		headerLen := int(transport[12]>>4) * 4
		if headerLen < 20 || headerLen > len(transport) {
			return p, DropMalformed
		}
		p.sourcePortOffset, p.destPortOffset = 0, 2
		p.srcPort = get16(transport)
		p.dstPort = get16(transport[2:])
		p.tcpFlags = transport[13]
		sum := pseudoHeaderSum(frame[p.ipOffset+12:p.ipOffset+20], p.protocol, len(transport))
		sum = addChecksumBytes(sum, transport)
		if foldChecksum(sum) != 0 {
			return p, DropChecksum
		}
	case ipProtocolUDP:
		if len(transport) < 8 {
			return p, DropMalformed
		}
		udpLen := int(get16(transport[4:]))
		if udpLen < 8 || udpLen != len(transport) {
			return p, DropMalformed
		}
		p.sourcePortOffset, p.destPortOffset = 0, 2
		p.srcPort = get16(transport)
		p.dstPort = get16(transport[2:])
		// Zero means no UDP checksum and is valid for IPv4.
		if transport[6] != 0 || transport[7] != 0 {
			sum := pseudoHeaderSum(frame[p.ipOffset+12:p.ipOffset+20], p.protocol, len(transport))
			sum = addChecksumBytes(sum, transport)
			if foldChecksum(sum) != 0 {
				return p, DropChecksum
			}
		}
	case ipProtocolICMP:
		if len(transport) < 8 {
			return p, DropMalformed
		}
		if internetChecksum(transport) != 0 {
			return p, DropChecksum
		}
		// Only echo request/reply has an identifier translatable by NAPT. Other
		// valid ICMP messages remain eligible for local STA delivery.
		if (transport[0] == 8 || transport[0] == 0) && transport[1] == 0 {
			p.sourcePortOffset, p.destPortOffset = 4, 4
			p.srcPort = get16(transport[4:])
			p.dstPort = p.srcPort
		}
	default:
		// IP header validation is still useful to callers classifying local IP.
		return p, DropNone
	}
	return p, DropNone
}

func get16(b []byte) uint16 { return uint16(b[0])<<8 | uint16(b[1]) }

func put16(b []byte, v uint16) {
	b[0] = byte(v >> 8)
	b[1] = byte(v)
}

func put32(b []byte, v uint32) {
	b[0] = byte(v >> 24)
	b[1] = byte(v >> 16)
	b[2] = byte(v >> 8)
	b[3] = byte(v)
}

func addChecksumBytes(sum uint32, b []byte) uint32 {
	i := 0
	for ; i+8 <= len(b); i += 8 {
		sum += uint32(b[i])<<8 | uint32(b[i+1])
		sum += uint32(b[i+2])<<8 | uint32(b[i+3])
		sum += uint32(b[i+4])<<8 | uint32(b[i+5])
		sum += uint32(b[i+6])<<8 | uint32(b[i+7])
	}
	for ; i+2 <= len(b); i += 2 {
		sum += uint32(b[i])<<8 | uint32(b[i+1])
	}
	if i < len(b) {
		sum += uint32(b[i]) << 8
	}
	return sum
}

// checksumDiff16 incrementally updates an Internet checksum (RFC 1624) when
// one aligned 16-bit word changes from oldVal to newVal.
func checksumDiff16(oldCheck, oldVal, newVal uint16) uint16 {
	if oldVal == newVal {
		return oldCheck
	}
	sum := uint32(^oldCheck) + uint32(^oldVal) + uint32(newVal)
	return foldChecksum(sum)
}

func checksumDiffIPv4(oldCheck uint16, oldIP, newIP [4]byte) uint16 {
	if oldIP == newIP {
		return oldCheck
	}
	sum := uint32(^oldCheck) +
		uint32(^get16(oldIP[0:2])) + uint32(get16(newIP[0:2])) +
		uint32(^get16(oldIP[2:4])) + uint32(get16(newIP[2:4]))
	return foldChecksum(sum)
}

func pseudoHeaderSum(addresses []byte, protocol uint8, length int) uint32 {
	sum := addChecksumBytes(0, addresses[:8])
	sum += uint32(protocol)
	sum += uint32(length)
	return sum
}

func foldChecksum(sum uint32) uint16 {
	for sum>>16 != 0 {
		sum = (sum & 0xffff) + (sum >> 16)
	}
	return ^uint16(sum)
}

func internetChecksum(b []byte) uint16 { return foldChecksum(addChecksumBytes(0, b)) }
