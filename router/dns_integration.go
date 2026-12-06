package router

func (r *Router) dnsIngress(frame, output []byte, p *parsedPacket) Result {
	if p.dstPort != 53 {
		return r.local(SideAP, etherTypeIPv4)
	}
	request := frame[p.transportOffset+8 : p.ipOffset+p.totalLen]
	result, err := r.dns.HandleUDP(request, r.dnsResp[:])
	if err != nil {
		return r.drop(DropMalformed)
	}
	if result.Action == DNSForward {
		if p.ttl <= 1 {
			return r.drop(DropTTL)
		}
		data, out := r.makeOutput(frame, output)
		if out.Action == ActionDropped {
			return out
		}
		origDstIP, origDstPort := p.dstIP, p.dstPort
		upstream := result.Upstream.Addr().As4()
		p.dstIP = upstream
		p.dstPort = result.Upstream.Port()
		copy(data[p.ipOffset+16:p.ipOffset+20], upstream[:])
		put16(data[p.transportOffset+p.destPortOffset:], p.dstPort)
		return r.outbound(data, data, p, 1, origDstIP, origDstPort)
	}
	if result.Action != DNSRespond {
		return r.drop(DropUnsupported)
	}
	return r.dnsReply(frame, output, p, result.Length)
}

// dnsIntercept checks outbound UDP/53 packets addressed to any external DNS
// server. Matching overrides are answered directly with the queried server's
// source IP; all other packets continue through normal outbound NAPT.
func (r *Router) dnsIntercept(frame, output []byte, p *parsedPacket) Result {
	if p.ttl <= 1 {
		return r.drop(DropTTL)
	}
	if p.srcIP == r.apiIP || p.srcIP == r.apNetwork || p.srcIP == r.apBroadcast ||
		!inAPNetwork(p.srcIP, r.apNetwork) || !validClientIPv4(p.dstIP) ||
		p.dstIP == r.apiIP || inAPNetwork(p.dstIP, r.apNetwork) {
		return r.drop(DropNoRoute)
	}
	srcMAC := MAC{frame[6], frame[7], frame[8], frame[9], frame[10], frame[11]}
	if !validUnicastMAC(srcMAC) {
		return r.drop(DropNoRoute)
	}
	request := frame[p.transportOffset+8 : p.ipOffset+p.totalLen]
	result, err := r.dns.HandleUDP(request, r.dnsResp[:])
	if err == nil && result.Action == DNSRespond {
		return r.dnsReply(frame, output, p, result.Length)
	}
	return r.outbound(frame, output, p, 0, [4]byte{}, 0)
}

func (r *Router) dnsReply(frame, output []byte, p *parsedPacket, respLen int) Result {
	frameLen := p.transportOffset + 8 + respLen
	if output == nil {
		output = make([]byte, frameLen)
	} else if cap(output) < frameLen {
		return r.drop(DropOutputTooSmall)
	}
	data := output[:frameLen]
	copy(data[:p.transportOffset], frame[:p.transportOffset])
	copy(data[p.transportOffset+8:], r.dnsResp[:respLen])

	copy(data[0:6], frame[6:12])
	copy(data[6:12], r.cfg.APMAC[:])
	ip := data[p.ipOffset : p.ipOffset+p.headerLen]
	copy(ip[12:16], p.dstIP[:])
	copy(ip[16:20], p.srcIP[:])
	ip[4], ip[5] = 0, 0
	ip[6], ip[7] = 0, 0
	ip[8] = 64
	put16(ip[2:], uint16(p.headerLen+8+respLen))
	ip[10], ip[11] = 0, 0
	put16(ip[10:], internetChecksum(ip))

	udp := data[p.transportOffset:]
	put16(udp, p.dstPort)
	put16(udp[2:], p.srcPort)
	put16(udp[4:], uint16(8+respLen))
	udp[6], udp[7] = 0, 0
	sum := pseudoHeaderSum(data[p.ipOffset+12:p.ipOffset+20], ipProtocolUDP, len(udp))
	sum = addChecksumBytes(sum, udp)
	checksum := foldChecksum(sum)
	if checksum == 0 {
		checksum = 0xffff
	}
	put16(udp[6:], checksum)
	return r.forwarded(data, SideAP)
}
