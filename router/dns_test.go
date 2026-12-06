package router

import (
	"bytes"
	"errors"
	"net/netip"
	"testing"
)

func dnsQuery(id uint16, name string, qtype uint16) []byte {
	msg := make([]byte, 12, 512)
	put16(msg, id)
	msg[2] = 0x01 // RD
	put16(msg[4:], 1)
	for len(name) > 0 {
		if name[0] == '.' {
			name = name[1:]
			continue
		}
		n := 0
		for n < len(name) && name[n] != '.' {
			n++
		}
		msg = append(msg, byte(n))
		msg = append(msg, name[:n]...)
		name = name[n:]
	}
	msg = append(msg, 0)
	msg = append(msg, byte(qtype>>8), byte(qtype), 0, 1)
	return msg
}

func newTestDNS(t *testing.T) *DNSServer {
	t.Helper()
	s, err := NewDNSServer([]DNSOverride{
		{Name: "Example.COM.", Address: netip.MustParseAddr("192.0.2.44")},
		{Name: "printer.lan", Address: netip.MustParseAddr("192.168.4.20")},
	}, netip.MustParseAddrPort("1.1.1.1:53"), 60)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestDNSOverrideExactCaseAndTrailingDot(t *testing.T) {
	s := newTestDNS(t)
	// Match exact names with arbitrary ASCII case and a trailing root dot.
	query := dnsQuery(0xbeef, "ExAmPlE.CoM.", 1)
	response := make([]byte, MaxDNSMessage)
	result, err := s.HandleUDP(query, response)
	if err != nil {
		t.Fatal(err)
	}
	if result.Action != DNSRespond || result.Length <= 12 {
		t.Fatalf("result=%+v", result)
	}
	response = response[:result.Length]
	if get16(response) != 0xbeef || get16(response[4:]) != 1 || get16(response[6:]) != 1 {
		t.Fatal("transaction ID or counts not preserved")
	}
	if response[2]&0x80 == 0 || response[2]&0x01 == 0 || response[3]&0x0f != 0 {
		t.Fatal("bad response flags")
	}
	questionEnd := len(query)
	if !bytes.Equal(response[12:questionEnd], query[12:]) {
		t.Fatal("question bytes or case were not preserved")
	}
	answer := response[questionEnd:]
	if get16(answer) != 0xc00c || get16(answer[2:]) != 1 || get16(answer[4:]) != 1 ||
		get16(answer[10:]) != 4 || !bytes.Equal(answer[12:16], []byte{192, 0, 2, 44}) {
		t.Fatalf("bad A answer: %x", answer)
	}
}

func TestDNSNonoverrideForwarding(t *testing.T) {
	s := newTestDNS(t)
	response := make([]byte, MaxDNSMessage)
	for _, name := range []string{"www.example.com", "badexample.com", "example.com.evil", "other.lan"} {
		query := dnsQuery(7, name, 1)
		before := bytes.Clone(query)
		result, err := s.HandleUDP(query, response)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if result.Action != DNSForward || result.Length != 0 || result.Upstream.String() != "1.1.1.1:53" {
			t.Fatalf("%s forwarded result=%+v", name, result)
		}
		if !bytes.Equal(query, before) {
			t.Fatal("forwarding modified original query")
		}
	}
	txt, err := s.HandleUDP(dnsQuery(8, "example.com", 16), response)
	if err != nil || txt.Action != DNSForward {
		t.Fatalf("TXT should use arbitrary-query upstream path: %+v, %v", txt, err)
	}
	// AAAA and HTTPS queries for an overridden name return NODATA (RCODE=0, ANCOUNT=0).
	for _, qtype := range []uint16{28, 65} {
		q := dnsQuery(0x1234, "ExAmPlE.CoM.", qtype)
		res, err := s.HandleUDP(q, response)
		if err != nil || res.Action != DNSRespond || res.Length != len(q) {
			t.Fatalf("qtype %d NODATA result=%+v err=%v", qtype, res, err)
		}
		got := response[:res.Length]
		if get16(got) != 0x1234 || got[2]&0x80 == 0 || got[3]&0x0f != 0 || get16(got[4:]) != 1 || get16(got[6:]) != 0 {
			t.Fatalf("qtype %d bad NODATA header: %x", qtype, got[:12])
		}
	}
	// AAAA for a non-overridden name still forwards upstream.
	aaaaOther, err := s.HandleUDP(dnsQuery(9, "other.lan", 28), response)
	if err != nil || aaaaOther.Action != DNSForward {
		t.Fatalf("non-override AAAA result=%+v err=%v", aaaaOther, err)
	}
}

func TestDNSCompressedQuestionForwards(t *testing.T) {
	s := newTestDNS(t)
	query := dnsQuery(9, "example.com", 1)
	// Replace the original QNAME with a pointer to a copy in an additional
	// section. This is legal input but should not produce a truncated response.
	question := append([]byte{0xc0, 18}, query[12+13:]...)
	query = append(query[:12], question...)
	query = append(query, []byte{7, 'e', 'x', 'a', 'm', 'p', 'l', 'e', 3, 'c', 'o', 'm', 0}...)
	result, err := s.HandleUDP(query, make([]byte, MaxDNSMessage))
	if err != nil || result.Action != DNSForward {
		t.Fatalf("compressed question result=%+v err=%v", result, err)
	}
}

func TestDNSConfigurationBoundsAndOutputErrors(t *testing.T) {
	upstream := netip.MustParseAddrPort("8.8.8.8:53")
	if _, err := NewDNSServer(nil, netip.MustParseAddrPort("[2001:4860:4860::8888]:53"), 60); !errors.Is(err, ErrDNSConfig) {
		t.Fatalf("IPv6 upstream error=%v", err)
	}
	if _, err := NewDNSServer([]DNSOverride{{Name: "a", Address: netip.MustParseAddr("192.0.2.1")}, {Name: "A.", Address: netip.MustParseAddr("192.0.2.2")}}, upstream, 1); !errors.Is(err, ErrDNSConfig) {
		t.Fatalf("duplicate canonical name error=%v", err)
	}
	tooMany := make([]DNSOverride, MaxDNSOverrides+1)
	if _, err := NewDNSServer(tooMany, upstream, 1); !errors.Is(err, ErrDNSConfig) {
		t.Fatalf("unbounded overrides error=%v", err)
	}
	for _, name := range []string{"", ".", "a..b", "a\\b"} {
		if _, err := NewDNSServer([]DNSOverride{{Name: name, Address: netip.MustParseAddr("192.0.2.1")}}, upstream, 1); !errors.Is(err, ErrDNSConfig) {
			t.Fatalf("invalid name %q error=%v", name, err)
		}
	}
	s := newTestDNS(t)
	if _, err := s.HandleUDP(dnsQuery(1, "example.com", 1), make([]byte, 12)); !errors.Is(err, ErrDNSBuffer) {
		t.Fatalf("small output error=%v", err)
	}
	if _, err := s.HandleUDP(make([]byte, 11), make([]byte, 100)); !errors.Is(err, ErrDNSMalformed) {
		t.Fatalf("short request error=%v", err)
	}
}

func FuzzDNSHandleNeverPanics(f *testing.F) {
	f.Add(dnsQuery(1, "example.com", 1))
	f.Add([]byte{0, 1, 1, 0, 0, 1, 0, 0, 0, 0, 0, 0, 0xc0, 0x0c, 0, 1, 0, 1})
	f.Fuzz(func(t *testing.T, data []byte) {
		s := newTestDNS(t)
		response := make([]byte, MaxDNSMessage)
		result, err := s.HandleUDP(data, response)
		if err == nil && result.Action == DNSRespond && (result.Length < 0 || result.Length > len(response)) {
			t.Fatalf("invalid response length %d", result.Length)
		}
	})
}
