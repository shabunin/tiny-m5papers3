package radio

import (
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"sync"
)

// MaxDNSOverrides bounds memory used by the firmware configuration.
const MaxDNSOverrides = 16

// DNSOverride maps one DNS name to an IPv4 address.
type DNSOverride struct {
	Name    string
	Address netip.Addr
}

// RepeaterConfig configures the upstream station and downstream access point.
type RepeaterConfig struct {
	UpstreamSSID     string
	UpstreamPassword string
	UpstreamBSSID    [6]byte
	UpstreamChannel  uint8
	SSID             string
	Password         string
	UpstreamDNS      netip.Addr
	LAN              netip.Prefix
	Overrides        []DNSOverride
}

// RepeaterState is a snapshot of the repeater service.
type RepeaterState struct {
	Running   bool
	Message   string
	Address   string
	DNS       string
	Overrides int
}

// RepeaterCounters holds live forwarding and ring counters for a running repeater.
type RepeaterCounters struct {
	ActiveFlows int
	Forwarded   uint64
	Dropped     uint64
	TableFull   uint64
	RxDrops     uint32
}

var (
	// ErrRepeaterRunning is returned when the service is started twice.
	ErrRepeaterRunning = errors.New("repeater is already running")
	// ErrRepeaterActive is returned when another operation would interrupt it.
	ErrRepeaterActive = errors.New("stop the repeater first")
)

var repeaterState = struct {
	sync.RWMutex
	state RepeaterState
}{state: RepeaterState{Message: "Repeater is off"}}

// RepeaterStatus returns a consistent snapshot of the service state.
func RepeaterStatus() RepeaterState {
	repeaterState.RLock()
	defer repeaterState.RUnlock()
	return repeaterState.state
}

func setRepeaterState(state RepeaterState) {
	repeaterState.Lock()
	repeaterState.state = state
	repeaterState.Unlock()
}

func (c RepeaterConfig) withDefaults() RepeaterConfig {
	if c.SSID == "" {
		c.SSID = "PaperS3"
	}
	if !c.UpstreamDNS.IsValid() {
		c.UpstreamDNS = netip.MustParseAddr("1.1.1.1")
	}
	if !c.LAN.IsValid() {
		c.LAN = netip.MustParsePrefix("192.168.77.1/24")
	}
	return c
}

func (c RepeaterConfig) validate() (RepeaterConfig, error) {
	c = c.withDefaults()
	if c.UpstreamSSID == "" {
		return c, ErrNoNetwork
	}
	if len(c.SSID) > 32 {
		return c, errors.New("hotspot name is longer than 32 bytes")
	}
	if n := len(c.Password); n != 0 && (n < 8 || n > 63) {
		return c, errors.New("hotspot password must have 8 to 63 bytes")
	}
	if n := len(c.UpstreamPassword); n != 0 && (n < 8 || n > 63) {
		return c, errors.New("upstream password must have 8 to 63 bytes")
	}
	if !c.UpstreamDNS.Is4() {
		return c, errors.New("upstream DNS must be an IPv4 address")
	}
	if !c.LAN.Addr().Is4() || c.LAN.Bits() != 24 {
		return c, errors.New("hotspot LAN must be an IPv4 /24 network")
	}
	firstHost := c.LAN.Masked().Addr().As4()
	firstHost[3]++
	if c.LAN.Addr().As4() != firstHost {
		return c, errors.New("hotspot LAN must use the first host address, such as 192.168.77.1/24")
	}
	if c.UpstreamChannel > 14 {
		return c, errors.New("upstream WiFi channel must be 0 to 14")
	}
	if len(c.Overrides) > MaxDNSOverrides {
		return c, errors.New("too many DNS overrides")
	}
	return c, nil
}

// ParseDNSOverrides parses entries like "nas.home=192.168.1.20,example.com=203.0.113.8".
func ParseDNSOverrides(text string) ([]DNSOverride, error) {
	if strings.TrimSpace(text) == "" {
		return nil, nil
	}
	parts := strings.Split(text, ",")
	if len(parts) > MaxDNSOverrides {
		return nil, errors.New("too many DNS overrides")
	}
	entries := make([]DNSOverride, 0, len(parts))
	seen := make(map[string]bool, len(parts))
	for _, part := range parts {
		name, address, ok := strings.Cut(part, "=")
		if !ok {
			return nil, fmt.Errorf("DNS override %q has no equals sign", part)
		}
		name = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(name), "."))
		if !validDNSName(name) {
			return nil, fmt.Errorf("invalid DNS name %q", name)
		}
		if seen[name] {
			return nil, fmt.Errorf("duplicate DNS override for %q", name)
		}
		addr, err := netip.ParseAddr(strings.TrimSpace(address))
		if err != nil || !addr.Is4() {
			return nil, fmt.Errorf("DNS override %q needs an IPv4 address", name)
		}
		seen[name] = true
		entries = append(entries, DNSOverride{Name: name, Address: addr})
	}
	return entries, nil
}

func validDNSName(name string) bool {
	if len(name) == 0 || len(name) > 253 {
		return false
	}
	for _, label := range strings.Split(name, ".") {
		if len(label) == 0 || len(label) > 63 {
			return false
		}
		for _, r := range label {
			if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' && r != '_' {
				return false
			}
		}
	}
	return true
}
