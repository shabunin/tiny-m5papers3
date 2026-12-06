package router

import "time"

type natEntry struct {
	used        uint8
	protocol    uint8
	client      uint8
	closing     uint8
	dnat        uint8
	clientIP    [4]byte
	remoteIP    [4]byte
	origDstIP   [4]byte
	clientPort  uint16
	remotePort  uint16
	origDstPort uint16
	publicPort  uint16
	expiresAt   time.Duration
}

func (e *natEntry) active(now time.Duration) bool {
	return e.used != 0 && now < e.expiresAt
}

func (e *natEntry) matchesOutbound(p *parsedPacket, dnat uint8, origDstIP [4]byte, origDstPort uint16) bool {
	if e.dnat != dnat {
		return false
	}
	if dnat != 0 && (e.origDstIP != origDstIP || e.origDstPort != origDstPort) {
		return false
	}
	if e.protocol == ipProtocolICMP {
		return e.protocol == p.protocol && e.clientIP == p.srcIP &&
			e.remoteIP == p.dstIP && e.clientPort == p.srcPort
	}
	return e.protocol == p.protocol && e.clientIP == p.srcIP &&
		e.remoteIP == p.dstIP && e.clientPort == p.srcPort && e.remotePort == p.dstPort
}

func (e *natEntry) matchesInbound(p *parsedPacket) bool {
	if e.protocol == ipProtocolICMP {
		return e.protocol == p.protocol && e.remoteIP == p.srcIP &&
			e.publicPort == p.srcPort && p.dstPort == e.publicPort
	}
	return e.protocol == p.protocol && e.remoteIP == p.srcIP &&
		e.remotePort == p.srcPort && e.publicPort == p.dstPort
}

type clientEntry struct {
	used uint8
	ip   [4]byte
	mac  MAC
}

func (r *Router) findOutbound(p *parsedPacket, dnat uint8, origDstIP [4]byte, origDstPort uint16) int {
	for i := range r.nat {
		if r.nat[i].active(r.now) && r.nat[i].matchesOutbound(p, dnat, origDstIP, origDstPort) {
			return i
		}
	}
	return -1
}

func (r *Router) findInbound(p *parsedPacket) int {
	for i := range r.nat {
		if r.nat[i].active(r.now) && r.nat[i].matchesInbound(p) {
			return i
		}
	}
	return -1
}

func (r *Router) expiredInbound(p *parsedPacket) bool {
	for i := range r.nat {
		e := &r.nat[i]
		if e.used != 0 && !e.active(r.now) && e.matchesInbound(p) {
			return true
		}
	}
	return false
}

func (r *Router) publicPortInUse(protocol uint8, port uint16) bool {
	for i := range r.nat {
		e := &r.nat[i]
		if e.active(r.now) && e.protocol == protocol && e.publicPort == port {
			return true
		}
	}
	return false
}

func (r *Router) allocateNAT(p *parsedPacket, client int, dnat uint8, origDstIP [4]byte, origDstPort uint16) int {
	free := -1
	for i := range r.nat {
		if !r.nat[i].active(r.now) {
			free = i
			break
		}
	}
	if free < 0 {
		return -1
	}

	port := uint16(0)
	for i := 0; i < LastPublicPort-FirstPublicPort+1; i++ {
		candidate := FirstPublicPort + int((r.nextPort-FirstPublicPort+uint32(i))%(LastPublicPort-FirstPublicPort+1))
		if !r.publicPortInUse(p.protocol, uint16(candidate)) {
			port = uint16(candidate)
			r.nextPort = uint32(candidate + 1)
			if candidate == LastPublicPort {
				r.nextPort = FirstPublicPort
			}
			break
		}
	}
	if port == 0 {
		return -1
	}

	e := &r.nat[free]
	*e = natEntry{
		used:        1,
		protocol:    p.protocol,
		client:      uint8(client),
		dnat:        dnat,
		clientIP:    p.srcIP,
		remoteIP:    p.dstIP,
		origDstIP:   origDstIP,
		clientPort:  p.srcPort,
		remotePort:  p.dstPort,
		origDstPort: origDstPort,
		publicPort:  port,
	}
	if p.protocol == ipProtocolICMP {
		e.remotePort = 0
	}
	return free
}

func (r *Router) touch(e *natEntry, protocol uint8, tcpFlags uint8) {
	timeout := r.cfg.UDPTimeout
	if protocol == ipProtocolTCP {
		timeout = r.cfg.TCPTimeout
		const finRST = 0x01 | 0x04
		if tcpFlags&finRST != 0 {
			e.closing = 1
		}
		if e.closing != 0 {
			timeout = r.cfg.TCPClosingTimeout
		}
	} else if protocol == ipProtocolICMP {
		timeout = r.cfg.ICMPTimeout
	}
	if timeout > 0 && r.now > time.Duration(1<<63-1)-timeout {
		e.expiresAt = time.Duration(1<<63 - 1)
	} else {
		e.expiresAt = r.now + timeout
	}
}

func (r *Router) learnClient(ip [4]byte, mac MAC) int {
	free := -1
	for i := 0; i < r.maxClients; i++ {
		if r.clients[i].used != 0 && r.clients[i].ip == ip {
			r.clients[i].mac = mac
			return i
		}
		if free < 0 && r.clients[i].used == 0 {
			free = i
		}
	}
	if free < 0 {
		return -1
	}
	r.clients[free] = clientEntry{used: 1, ip: ip, mac: mac}
	return free
}
