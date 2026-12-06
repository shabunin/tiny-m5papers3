// Package router implements a small, allocation-conscious IPv4 router and
// network address/port translator between an access point and a station
// interface. It operates on raw Ethernet frames and has no network-interface
// dependencies.
package router

import (
	"errors"
	"net/netip"
	"sync"
	"time"
)

// Side identifies an ingress or egress interface.
type Side uint8

const (
	SideAP Side = iota
	SideSTA
)

func (s Side) String() string {
	if s == SideAP {
		return "AP"
	}
	if s == SideSTA {
		return "STA"
	}
	return "invalid"
}

// MAC is an Ethernet hardware address.
type MAC [6]byte

// Config describes the two router interfaces. APPrefix must be an IPv4 /24;
// its first host address is the AP-local address (normally .1).
type Config struct {
	PublicSTAIP netip.Addr
	GatewayMAC  MAC
	Generation  uint64

	APPrefix netip.Prefix
	APMAC    MAC
	STAMAC   MAC

	// Now supplies a monotonic time value. Tests should normally provide a
	// manually controlled clock. If nil, a process-local monotonic clock is used.
	Now func() time.Duration

	// Zero timeouts select useful defaults. Negative timeouts are invalid.
	UDPTimeout        time.Duration
	TCPTimeout        time.Duration
	TCPClosingTimeout time.Duration
	ICMPTimeout       time.Duration

	// MaxClients is an optional bound no greater than the compiled table
	// capacity. Zero selects the compiled capacity. This is useful for small
	// deployments that want deterministic resource limits.
	MaxClients int
}

const (
	// NATCapacity is the fixed maximum number of full-tuple translations.
	NATCapacity = 128
	// ClientCapacity is the fixed maximum number of learned AP clients.
	ClientCapacity = 32
	// FirstPublicPort and LastPublicPort delimit the NAPT source-port range.
	FirstPublicPort = 49152
	LastPublicPort  = 65535
)

const (
	defaultUDPTimeout        = 2 * time.Minute
	defaultTCPTimeout        = 15 * time.Minute
	defaultTCPClosingTimeout = 30 * time.Second
	defaultICMPTimeout       = time.Minute
)

var (
	ErrInvalidConfig      = errors.New("router: invalid configuration")
	ErrGenerationRequired = errors.New("router: generation must change when uplink addresses change")
)

// Action describes what Ingress did with a frame.
type Action uint8

const (
	// ActionIgnored means the frame was not addressed to this router.
	ActionIgnored Action = iota
	// ActionForwarded means Output contains a new frame ready for synchronous TX.
	ActionForwarded
	// ActionDropped means the router consumed and rejected the frame.
	ActionDropped
	// ActionLocal means the frame belongs to the ingress side's local network
	// stack (for example ARP, traffic to the AP-local address, or unmatched IP
	// traffic addressed to the public STA IP). The original input frame remains
	// valid and should be delivered by the integration. Such traffic is never
	// forwarded to the opposite side without an exact reverse mapping.
	ActionLocal
)

// DropReason gives a stable, counter-friendly rejection classification.
type DropReason uint8

const (
	DropNone DropReason = iota
	DropMalformed
	DropChecksum
	DropFragment
	DropNoRoute
	DropTableFull
	DropWrongRemote
	DropUnsupported
	DropTCPState
	DropClientTableFull
	DropTTL
	DropOutputTooSmall
	DropReasonCount
)

func (d DropReason) String() string {
	switch d {
	case DropNone:
		return "none"
	case DropMalformed:
		return "malformed"
	case DropChecksum:
		return "checksum"
	case DropFragment:
		return "fragment"
	case DropNoRoute:
		return "no-route"
	case DropTableFull:
		return "table-full"
	case DropWrongRemote:
		return "wrong-remote"
	case DropUnsupported:
		return "unsupported"
	case DropTCPState:
		return "tcp-state"
	case DropClientTableFull:
		return "client-table-full"
	case DropTTL:
		return "ttl"
	case DropOutputTooSmall:
		return "output-too-small"
	default:
		return "unknown"
	}
}

// Output contains independently owned frame storage from Ingress, or the
// independent caller-provided storage supplied to IngressBuffered. Data is
// valid only when Result.Action is ActionForwarded.
type Output struct {
	Side Side
	Data []byte
}

// LocalPacket classifies a frame that should be offered to a local lneto
// stack. The router does not retain or modify the input frame.
type LocalPacket struct {
	Side      Side
	EtherType uint16
}

// Result is the outcome of processing one frame.
type Result struct {
	Action   Action
	Consumed bool
	Drop     DropReason
	Output   Output
	Local    LocalPacket
}

// Stats is a consistent snapshot of router counters.
type Stats struct {
	Forwarded uint64
	Local     uint64
	Dropped   uint64
	Reasons   [DropReasonCount]uint64
}

// Drops returns the count for a particular reason.
func (s Stats) Drops(reason DropReason) uint64 {
	if reason >= DropReasonCount {
		return 0
	}
	return s.Reasons[reason]
}

// Uplink contains the address generation used by SetUplink.
type Uplink struct {
	PublicSTAIP netip.Addr
	GatewayMAC  MAC
	Generation  uint64
}

// Router is a fixed-capacity IPv4 NAPT router. Its methods are safe for
// concurrent AP and STA runners. A forwarded frame allocates one output slice;
// use IngressBuffered to supply reusable storage.
type Router struct {
	mu  sync.Mutex
	cfg Config

	apiIP       [4]byte
	apNetwork   [4]byte
	apBroadcast [4]byte
	publicIP    [4]byte
	maxClients  int

	now time.Duration

	nat      [NATCapacity]natEntry
	clients  [ClientCapacity]clientEntry
	nextPort uint32
	stats    Stats
	dns      *DNSServer
	dnsResp  [MaxDNSMessage]byte
}

// New validates cfg and constructs an empty router.
//
//go:noinline
func New(cfg Config) (*Router, error) {
	if !cfg.PublicSTAIP.Is4() || cfg.PublicSTAIP.IsUnspecified() || !validClientIPv4(cfg.PublicSTAIP.As4()) ||
		!cfg.APPrefix.IsValid() || !cfg.APPrefix.Addr().Is4() || cfg.APPrefix.Bits() != 24 ||
		!validUnicastMAC(cfg.APMAC) || !validUnicastMAC(cfg.STAMAC) ||
		!validUnicastMAC(cfg.GatewayMAC) || cfg.APMAC == cfg.STAMAC {
		return nil, ErrInvalidConfig
	}
	if cfg.UDPTimeout < 0 || cfg.TCPTimeout < 0 || cfg.TCPClosingTimeout < 0 || cfg.ICMPTimeout < 0 {
		return nil, ErrInvalidConfig
	}
	if cfg.MaxClients < 0 || cfg.MaxClients > ClientCapacity {
		return nil, ErrInvalidConfig
	}
	if cfg.UDPTimeout == 0 {
		cfg.UDPTimeout = defaultUDPTimeout
	}
	if cfg.TCPTimeout == 0 {
		cfg.TCPTimeout = defaultTCPTimeout
	}
	if cfg.TCPClosingTimeout == 0 {
		cfg.TCPClosingTimeout = defaultTCPClosingTimeout
	}
	if cfg.ICMPTimeout == 0 {
		cfg.ICMPTimeout = defaultICMPTimeout
	}

	r := new(Router)
	r.cfg = cfg
	r.nextPort = FirstPublicPort
	r.maxClients = cfg.MaxClients
	if r.maxClients == 0 {
		r.maxClients = ClientCapacity
	}
	r.publicIP = addr4(cfg.PublicSTAIP)
	prefix := cfg.APPrefix.Masked().Addr()
	r.apNetwork = addr4(prefix)
	r.apBroadcast = r.apNetwork
	r.apBroadcast[3] |= 255
	r.apiIP = r.apNetwork
	r.apiIP[3]++
	if r.publicIP == r.apiIP || inAPNetwork(r.publicIP, r.apNetwork) {
		return nil, ErrInvalidConfig
	}
	if cfg.Now == nil {
		base := time.Now()
		r.cfg.Now = func() time.Duration { return time.Since(base) }
	}
	return r, nil
}

// SetDNS installs the immutable AP-local DNS decision engine.
func (r *Router) SetDNS(server *DNSServer) {
	r.mu.Lock()
	r.dns = server
	r.mu.Unlock()
}

// SetUplink changes the public address and gateway. A generation change
// invalidates every NAT translation atomically. Learned AP clients and counters
// are retained. Changing either address without changing generation is rejected.
func (r *Router) SetUplink(u Uplink) error {
	if !u.PublicSTAIP.Is4() || u.PublicSTAIP.IsUnspecified() || !validClientIPv4(u.PublicSTAIP.As4()) || !validUnicastMAC(u.GatewayMAC) {
		return ErrInvalidConfig
	}
	ip := addr4(u.PublicSTAIP)
	if inAPNetwork(ip, r.apNetwork) {
		return ErrInvalidConfig
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	addressesChanged := ip != r.publicIP || u.GatewayMAC != r.cfg.GatewayMAC
	if addressesChanged && u.Generation == r.cfg.Generation {
		return ErrGenerationRequired
	}
	if u.Generation != r.cfg.Generation {
		clear(r.nat[:])
		r.nextPort = FirstPublicPort
	}
	r.publicIP = ip
	r.cfg.PublicSTAIP = u.PublicSTAIP
	r.cfg.GatewayMAC = u.GatewayMAC
	r.cfg.Generation = u.Generation
	return nil
}

// Stats returns a snapshot safe for concurrent use.
func (r *Router) Stats() Stats {
	r.mu.Lock()
	s := r.stats
	r.mu.Unlock()
	return s
}

// ActiveTranslations returns the number of unexpired full-tuple mappings at
// the router's current injected time.
func (r *Router) ActiveTranslations() int {
	r.mu.Lock()
	n := 0
	for i := range r.nat {
		if r.nat[i].active(r.now) {
			n++
		}
	}
	r.mu.Unlock()
	return n
}

// Ingress processes one raw Ethernet frame using the configured clock.
func (r *Router) Ingress(side Side, frame []byte) Result {
	return r.ingress(side, frame, nil)
}

// IngressBuffered is Ingress with caller-provided output storage. buf may have
// length zero; its capacity must fit a forwarded frame and it must not overlap
// frame. On ActionForwarded, Output.Data aliases buf. A nil buf selects
// allocating behavior.
func (r *Router) IngressBuffered(side Side, frame, buf []byte) Result {
	return r.ingress(side, frame, buf)
}

func (r *Router) ingress(side Side, frame []byte, output []byte) Result {
	r.mu.Lock()
	defer r.mu.Unlock()

	now := r.cfg.Now()
	if now < 0 {
		now = 0
	}
	if now < r.now {
		now = r.now
	}
	r.now = now

	if side != SideAP && side != SideSTA {
		return r.drop(DropMalformed)
	}
	if len(frame) < ethernetHeaderLen {
		return r.drop(DropMalformed)
	}
	etherType := uint16(frame[12])<<8 | uint16(frame[13])
	localMAC := r.cfg.APMAC
	if side == SideSTA {
		localMAC = r.cfg.STAMAC
	}
	dstMAC := MAC{frame[0], frame[1], frame[2], frame[3], frame[4], frame[5]}

	if etherType != etherTypeIPv4 {
		if etherType == etherTypeARP || dstMAC == localMAC || multicastMAC(dstMAC) {
			return r.local(side, etherType)
		}
		return Result{}
	}
	if dstMAC != localMAC {
		if multicastMAC(dstMAC) {
			return r.local(side, etherType)
		}
		return Result{}
	}

	if side == SideAP && len(frame) >= ethernetHeaderLen+20 &&
		[4]byte(frame[30:34]) == r.apiIP && frame[23] == ipProtocolUDP && r.dns != nil {
		p, reason := parseIPv4Frame(frame)
		if reason != DropNone {
			return r.drop(reason)
		}
		return r.dnsIngress(frame, output, &p)
	}
	if side == SideAP && len(frame) >= ethernetHeaderLen+20 &&
		[4]byte(frame[30:34]) == r.apiIP {
		return r.local(side, etherType)
	}

	p, reason := parseIPv4Frame(frame)
	if reason != DropNone {
		return r.drop(reason)
	}
	if side == SideAP {
		if r.dns != nil && p.protocol == ipProtocolUDP && p.dstPort == 53 {
			return r.dnsIntercept(frame, output, &p)
		}
		return r.outbound(frame, output, &p, 0, [4]byte{}, 0)
	}
	return r.inbound(frame, output, &p)
}

func (r *Router) outbound(frame, output []byte, p *parsedPacket, dnat uint8, origDstIP [4]byte, origDstPort uint16) Result {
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
	if p.protocol != ipProtocolTCP && p.protocol != ipProtocolUDP && p.protocol != ipProtocolICMP {
		return r.drop(DropUnsupported)
	}
	if p.protocol == ipProtocolICMP && (frame[p.transportOffset] != 8 || frame[p.transportOffset+1] != 0) {
		return r.drop(DropUnsupported)
	}
	if p.protocol == ipProtocolTCP && !p.tcpInitialSYN() {
		if r.findOutbound(p, dnat, origDstIP, origDstPort) < 0 {
			return r.drop(DropTCPState)
		}
	}
	if output != nil && cap(output) < len(frame) {
		return r.drop(DropOutputTooSmall)
	}

	client := r.learnClient(p.srcIP, srcMAC)
	if client < 0 {
		return r.drop(DropClientTableFull)
	}
	idx := r.findOutbound(p, dnat, origDstIP, origDstPort)
	if idx < 0 {
		if p.protocol == ipProtocolTCP && !p.tcpInitialSYN() {
			return r.drop(DropTCPState)
		}
		idx = r.allocateNAT(p, client, dnat, origDstIP, origDstPort)
		if idx < 0 {
			return r.drop(DropTableFull)
		}
	}
	e := &r.nat[idx]
	e.client = uint8(client)
	r.touch(e, p.protocol, p.tcpFlags)

	data, result := r.makeOutput(frame, output)
	if result.Action == ActionDropped {
		return result
	}
	copy(data[0:6], r.cfg.GatewayMAC[:])
	copy(data[6:12], r.cfg.STAMAC[:])
	oldSrcIP := [4]byte(data[p.ipOffset+12 : p.ipOffset+16])
	oldSrcPort := get16(data[p.transportOffset+p.sourcePortOffset:])
	oldDstIP, oldDstPort := p.dstIP, p.dstPort
	if dnat != 0 {
		oldDstIP, oldDstPort = origDstIP, origDstPort
	}
	copy(data[p.ipOffset+12:p.ipOffset+16], r.publicIP[:])
	put16(data[p.transportOffset+p.sourcePortOffset:], e.publicPort)
	r.rewriteChecksums(data, p, oldSrcIP, oldDstIP, oldSrcPort, oldDstPort)
	return r.forwarded(data, SideSTA)
}

func (r *Router) inbound(frame, output []byte, p *parsedPacket) Result {
	if p.dstIP != r.publicIP {
		return r.drop(DropNoRoute)
	}
	if p.protocol != ipProtocolTCP && p.protocol != ipProtocolUDP && p.protocol != ipProtocolICMP {
		// Non-NAPT IP protocols to the STA address may still be useful to lneto.
		return r.local(SideSTA, etherTypeIPv4)
	}
	if p.protocol == ipProtocolICMP && (frame[p.transportOffset] != 0 || frame[p.transportOffset+1] != 0) {
		return r.local(SideSTA, etherTypeIPv4)
	}
	idx := r.findInbound(p)
	if idx < 0 {
		if r.expiredInbound(p) {
			return r.drop(DropNoRoute)
		}
		if r.publicPortInUse(p.protocol, p.dstPort) {
			return r.drop(DropWrongRemote)
		}
		// The local STA stack may own a socket or wish to generate an ICMP
		// error. Local delivery is not forwarding and does not relax NAPT.
		return r.local(SideSTA, etherTypeIPv4)
	}
	if p.ttl <= 1 {
		return r.drop(DropTTL)
	}
	srcMAC := MAC{frame[6], frame[7], frame[8], frame[9], frame[10], frame[11]}
	if srcMAC != r.cfg.GatewayMAC {
		return r.drop(DropWrongRemote)
	}
	if output != nil && cap(output) < len(frame) {
		return r.drop(DropOutputTooSmall)
	}
	e := &r.nat[idx]
	client := &r.clients[e.client]
	if client.used == 0 || client.ip != e.clientIP {
		return r.drop(DropNoRoute)
	}
	r.touch(e, p.protocol, p.tcpFlags)

	data, result := r.makeOutput(frame, output)
	if result.Action == ActionDropped {
		return result
	}
	copy(data[0:6], client.mac[:])
	copy(data[6:12], r.cfg.APMAC[:])
	oldSrcIP := [4]byte(data[p.ipOffset+12 : p.ipOffset+16])
	oldDstIP := [4]byte(data[p.ipOffset+16 : p.ipOffset+20])
	oldSrcPort := get16(data[p.transportOffset+p.sourcePortOffset:])
	oldDstPort := get16(data[p.transportOffset+p.destPortOffset:])
	if e.dnat != 0 {
		copy(data[p.ipOffset+12:p.ipOffset+16], e.origDstIP[:])
		put16(data[p.transportOffset+p.sourcePortOffset:], e.origDstPort)
	}
	copy(data[p.ipOffset+16:p.ipOffset+20], e.clientIP[:])
	put16(data[p.transportOffset+p.destPortOffset:], e.clientPort)
	r.rewriteChecksums(data, p, oldSrcIP, oldDstIP, oldSrcPort, oldDstPort)
	return r.forwarded(data, SideAP)
}

func (r *Router) makeOutput(frame, output []byte) ([]byte, Result) {
	var data []byte
	if output == nil {
		data = make([]byte, len(frame))
	} else {
		if cap(output) < len(frame) {
			return nil, r.drop(DropOutputTooSmall)
		}
		data = output[:len(frame)]
	}
	copy(data, frame)
	return data, Result{}
}

// rewriteChecksums decrements TTL and updates IPv4 and transport checksums
// incrementally (RFC 1624) in O(1) time without rescanning packet payloads.
func (r *Router) rewriteChecksums(data []byte, p *parsedPacket, oldSrcIP, oldDstIP [4]byte, oldSrcPort, oldDstPort uint16) {
	ip := data[p.ipOffset : p.ipOffset+p.headerLen]
	newSrcIP := [4]byte(ip[12:16])
	newDstIP := [4]byte(ip[16:20])

	oldTTLProto := get16(ip[8:10])
	if ip[8] > 0 {
		ip[8]--
	}
	newTTLProto := get16(ip[8:10])

	ipSum := checksumDiff16(get16(ip[10:12]), oldTTLProto, newTTLProto)
	ipSum = checksumDiffIPv4(ipSum, oldSrcIP, newSrcIP)
	ipSum = checksumDiffIPv4(ipSum, oldDstIP, newDstIP)
	put16(ip[10:12], ipSum)

	transport := data[p.transportOffset : p.ipOffset+p.totalLen]
	newSrcPort := get16(transport[p.sourcePortOffset:])
	newDstPort := get16(transport[p.destPortOffset:])
	switch p.protocol {
	case ipProtocolTCP:
		cs := checksumDiffIPv4(get16(transport[16:18]), oldSrcIP, newSrcIP)
		cs = checksumDiffIPv4(cs, oldDstIP, newDstIP)
		cs = checksumDiff16(cs, oldSrcPort, newSrcPort)
		cs = checksumDiff16(cs, oldDstPort, newDstPort)
		put16(transport[16:18], cs)
	case ipProtocolUDP:
		// A zero UDP checksum is deliberately preserved in both directions.
		if transport[6] != 0 || transport[7] != 0 {
			cs := checksumDiffIPv4(get16(transport[6:8]), oldSrcIP, newSrcIP)
			cs = checksumDiffIPv4(cs, oldDstIP, newDstIP)
			cs = checksumDiff16(cs, oldSrcPort, newSrcPort)
			cs = checksumDiff16(cs, oldDstPort, newDstPort)
			if cs == 0 {
				cs = 0xffff
			}
			put16(transport[6:8], cs)
		}
	case ipProtocolICMP:
		// Echo request/reply only modifies the 16-bit identifier at offset 4.
		cs := checksumDiff16(get16(transport[2:4]), oldSrcPort, newSrcPort)
		put16(transport[2:4], cs)
	}
}

func (r *Router) local(side Side, etherType uint16) Result {
	r.stats.Local++
	return Result{
		Action:   ActionLocal,
		Consumed: false,
		Local:    LocalPacket{Side: side, EtherType: etherType},
	}
}

func (r *Router) drop(reason DropReason) Result {
	r.stats.Dropped++
	r.stats.Reasons[reason]++
	return Result{Action: ActionDropped, Consumed: true, Drop: reason}
}

func (r *Router) forwarded(data []byte, side Side) Result {
	r.stats.Forwarded++
	return Result{
		Action:   ActionForwarded,
		Consumed: true,
		Output:   Output{Side: side, Data: data},
	}
}

func validUnicastMAC(mac MAC) bool {
	if mac == (MAC{}) || mac[0]&1 != 0 {
		return false
	}
	return mac != (MAC{0xff, 0xff, 0xff, 0xff, 0xff, 0xff})
}

func multicastMAC(mac MAC) bool { return mac[0]&1 != 0 }

func addr4(addr netip.Addr) [4]byte { return addr.As4() }

func inAPNetwork(ip, network [4]byte) bool {
	return ip[0] == network[0] && ip[1] == network[1] && ip[2] == network[2]
}

func validClientIPv4(ip [4]byte) bool {
	// Disallow unspecified, this-network, multicast, limited broadcast and the
	// class-E range. Loopback and other special destinations are left to normal
	// unicast routing policy.
	return ip[0] != 0 && ip[0] < 224 && ip != [4]byte{255, 255, 255, 255}
}
