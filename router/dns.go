package router

import (
	"errors"
	"net/netip"
)

const (
	// MaxDNSOverrides is the fixed override capacity of a DNSServer.
	MaxDNSOverrides = 16
	// MaxDNSMessage bounds messages accepted by DNSServer. Keeping DNS over UDP
	// below the common IPv4 fragmentation threshold also suits small netdevs.
	MaxDNSMessage  = 1232
	maxDNSNameWire = 255
)

var (
	ErrDNSMalformed = errors.New("router: malformed DNS message")
	ErrDNSBuffer    = errors.New("router: DNS output buffer too small")
	ErrDNSConfig    = errors.New("router: invalid DNS configuration")
)

// DNSOverride configures an exact, case-insensitive A-record answer. Name may
// end in one root dot; "example.com" and "example.com." are equivalent.
type DNSOverride struct {
	Name    string
	Address netip.Addr
}

// DNSAction tells the integration how to handle a received AP-local UDP/53
// datagram.
type DNSAction uint8

const (
	// DNSRespond means Result.Length bytes in the response buffer are ready.
	DNSRespond DNSAction = iota
	// DNSForward means the original request must be sent unchanged to Upstream.
	// The integration should relay the corresponding upstream UDP response to
	// the requesting AP client. This path imposes no DNS-message-type restriction.
	DNSForward
)

// DNSResult describes a DNS helper action. Request buffers are never retained.
type DNSResult struct {
	Action   DNSAction
	Length   int
	Upstream netip.AddrPort
}

type dnsOverride struct {
	name    [maxDNSNameWire]byte
	nameLen uint16
	address [4]byte
}

// DNSServer is a bounded, immutable-after-construction AP-local DNS decision
// engine. It is safe for concurrent use. It performs no network I/O: nonoverride
// requests are returned as DNSForward so arbitrary queries can be transported
// by an integration-owned UDP socket or transparently through NAPT.
type DNSServer struct {
	overrides [MaxDNSOverrides]dnsOverride
	count     int
	upstream  netip.AddrPort
	ttl       uint32
}

// NewDNSServer copies and validates overrides. Names and addresses are exact
// A-record overrides; suffixes and parent domains never match. upstream is
// used for every query without an applicable override. A zero ttl is invalid.
//
//go:noinline
func NewDNSServer(overrides []DNSOverride, upstream netip.AddrPort, ttl uint32) (*DNSServer, error) {
	if len(overrides) > MaxDNSOverrides || !upstream.IsValid() || !upstream.Addr().Is4() || upstream.Addr().IsUnspecified() || upstream.Port() == 0 || ttl == 0 {
		return nil, ErrDNSConfig
	}
	s := new(DNSServer)
	s.upstream = upstream
	s.ttl = ttl
	for i := range overrides {
		if !overrides[i].Address.Is4() || overrides[i].Address.IsUnspecified() {
			return nil, ErrDNSConfig
		}
		name, n, err := canonicalPresentationName(overrides[i].Name)
		if err != nil {
			return nil, err
		}
		// Duplicate canonical names are ambiguous and rejected rather than
		// depending on configuration order.
		for j := 0; j < s.count; j++ {
			if equalWireName(s.overrides[j].name[:s.overrides[j].nameLen], name[:n]) {
				return nil, ErrDNSConfig
			}
		}
		s.overrides[s.count].name = name
		s.overrides[s.count].nameLen = uint16(n)
		s.overrides[s.count].address = overrides[i].Address.As4()
		s.count++
	}
	return s, nil
}

// HandleUDP examines one UDP payload. For an exact A/IN override it preserves
// the transaction ID and original question bytes and writes a response into
// response. Otherwise it returns DNSForward without modifying request. No
// dynamic allocation occurs in this method.
func (s *DNSServer) HandleUDP(request, response []byte) (DNSResult, error) {
	forward := DNSResult{Action: DNSForward, Upstream: s.upstream}
	if len(request) < 12 || len(request) > MaxDNSMessage {
		return DNSResult{}, ErrDNSMalformed
	}
	// QR=0, standard opcode. Other opcodes are forwarded for upstream handling.
	if request[2]&0x80 != 0 {
		return DNSResult{}, ErrDNSMalformed
	}
	if request[2]&0x78 != 0 || get16(request[4:]) != 1 {
		return forward, nil
	}
	name, nameLen, end, compressed, err := parseDNSWireName(request, 12)
	if err != nil || end+4 > len(request) {
		return DNSResult{}, ErrDNSMalformed
	}
	// A compressed question could point into sections not copied to an override
	// response. Forward it unchanged instead of emitting a dangling pointer.
	if compressed {
		return forward, nil
	}
	qtype := get16(request[end:])
	qclass := get16(request[end+2:])
	if qclass != 1 || (qtype != 1 && qtype != 28 && qtype != 65) { // IN + A/AAAA/HTTPS
		return forward, nil
	}
	idx := -1
	for i := 0; i < s.count; i++ {
		if equalWireName(name[:nameLen], s.overrides[i].name[:s.overrides[i].nameLen]) {
			idx = i
			break
		}
	}
	if idx < 0 {
		return forward, nil
	}
	questionEnd := end + 4
	if qtype != 1 {
		// Return NODATA (RCODE=0, ANCOUNT=0) for AAAA/HTTPS on overridden
		// names so clients use the IPv4 override instead of receiving NXDOMAIN
		// or a conflicting public IPv6/HTTPS record from upstream.
		if len(response) < questionEnd {
			return DNSResult{}, ErrDNSBuffer
		}
		copy(response[:12], request[:12])
		response[2] = 0x80 | (request[2] & 0x01)
		response[3] = 0x80
		put16(response[4:], 1)
		put16(response[6:], 0)
		put16(response[8:], 0)
		put16(response[10:], 0)
		copy(response[12:questionEnd], request[12:questionEnd])
		return DNSResult{Action: DNSRespond, Length: questionEnd, Upstream: s.upstream}, nil
	}
	// Header + question + pointer, type/class, TTL, RDLENGTH and IPv4 address.
	if len(response) < questionEnd+16 {
		return DNSResult{}, ErrDNSBuffer
	}
	copy(response[:12], request[:12])
	response[2] = 0x80 | (request[2] & 0x01) // QR, preserve RD; standard opcode.
	response[3] = 0x80                       // RA, RCODE=0.
	put16(response[4:], 1)
	put16(response[6:], 1)
	put16(response[8:], 0)
	put16(response[10:], 0)
	copy(response[12:questionEnd], request[12:questionEnd])
	answer := response[questionEnd:]
	put16(answer, 0xc00c) // Compressed owner name points to the question.
	put16(answer[2:], 1)  // A
	put16(answer[4:], 1)  // IN
	put32(answer[6:], s.ttl)
	put16(answer[10:], 4)
	copy(answer[12:16], s.overrides[idx].address[:])
	return DNSResult{Action: DNSRespond, Length: questionEnd + 16, Upstream: s.upstream}, nil
}

// canonicalPresentationName converts an ASCII presentation name to lowercase
// DNS wire labels. A single trailing root dot is ignored. Escape syntax and the
// root name itself are intentionally not accepted as override names.
func canonicalPresentationName(name string) ([maxDNSNameWire]byte, int, error) {
	var out [maxDNSNameWire]byte
	if len(name) == 0 || len(name) > 254 {
		return out, 0, ErrDNSConfig
	}
	if name[len(name)-1] == '.' {
		name = name[:len(name)-1]
	}
	if len(name) == 0 {
		return out, 0, ErrDNSConfig
	}
	outPos, labelPos, labelLen := 1, 0, 0
	for i := 0; i <= len(name); i++ {
		if i == len(name) || name[i] == '.' {
			if labelLen == 0 || labelLen > 63 || outPos >= maxDNSNameWire {
				return out, 0, ErrDNSConfig
			}
			out[labelPos] = byte(labelLen)
			if i == len(name) {
				out[outPos] = 0
				outPos++
				break
			}
			labelPos = outPos
			outPos++
			labelLen = 0
			continue
		}
		c := name[i]
		if c == 0 || c >= 0x80 || c == '\\' || outPos >= maxDNSNameWire-1 {
			return out, 0, ErrDNSConfig
		}
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		out[outPos] = c
		outPos++
		labelLen++
	}
	return out, outPos, nil
}

// parseDNSWireName safely expands compression pointers and canonicalizes ASCII
// case. end is immediately after the name in the original message, while name
// is a root-terminated lowercase wire name.
func parseDNSWireName(msg []byte, offset int) (name [maxDNSNameWire]byte, n int, end int, compressed bool, err error) {
	if offset < 0 || offset >= len(msg) {
		return name, 0, 0, false, ErrDNSMalformed
	}
	pos := offset
	end = -1
	namePos := 0
	jumped := false
	for steps := 0; steps < 128; steps++ {
		if pos >= len(msg) {
			return name, 0, 0, false, ErrDNSMalformed
		}
		length := int(msg[pos])
		switch length & 0xc0 {
		case 0x00:
			pos++
			if length == 0 {
				if !jumped {
					end = pos
				}
				if namePos >= len(name) {
					return name, 0, 0, false, ErrDNSMalformed
				}
				name[namePos] = 0
				return name, namePos + 1, end, jumped, nil
			}
			if length > 63 || pos+length > len(msg) || namePos+length+2 > len(name) {
				return name, 0, 0, false, ErrDNSMalformed
			}
			name[namePos] = byte(length)
			namePos++
			for i := 0; i < length; i++ {
				c := msg[pos+i]
				if c >= 'A' && c <= 'Z' {
					c += 'a' - 'A'
				}
				name[namePos+i] = c
			}
			namePos += length
			pos += length
			if !jumped {
				end = pos
			}
		case 0xc0:
			if pos+1 >= len(msg) {
				return name, 0, 0, false, ErrDNSMalformed
			}
			pointer := (length&0x3f)<<8 | int(msg[pos+1])
			if pointer >= len(msg) {
				return name, 0, 0, false, ErrDNSMalformed
			}
			if !jumped {
				end = pos + 2
				jumped = true
			}
			pos = pointer
		default:
			return name, 0, 0, false, ErrDNSMalformed
		}
	}
	return name, 0, 0, false, ErrDNSMalformed
}

func equalWireName(a, b []byte) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
