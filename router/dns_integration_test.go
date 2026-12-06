package router

import (
	"bytes"
	"net/netip"
	"testing"
)

func TestDNSPacketOverrideResponse(t *testing.T) {
	r := newTestRouter(t, nil)
	r.SetDNS(newTestDNS(t))
	query := dnsQuery(0xbeef, "ExAmPlE.CoM.", 1)
	frame := udpFrame(testClientMAC, testAPMAC, testClientIP, netip.MustParseAddr("192.168.4.1"), 12345, 53, query, false, nil)
	out := requireForwarded(t, r.Ingress(SideAP, frame), SideAP)
	requireIPAndTransportChecksums(t, out)
	p, reason := parseIPv4Frame(out)
	if reason != DropNone {
		t.Fatal(reason)
	}
	if p.srcIP != [4]byte{192, 168, 4, 1} || p.dstIP != testClientIP.As4() || p.srcPort != 53 || p.dstPort != 12345 {
		t.Fatalf("bad override endpoints: %+v", p)
	}
	if MAC(out[0:6]) != testClientMAC || MAC(out[6:12]) != testAPMAC {
		t.Fatal("bad override Ethernet addresses")
	}
	response := out[p.transportOffset+8 : p.ipOffset+p.totalLen]
	if get16(response) != 0xbeef || get16(response[6:]) != 1 || !bytes.Equal(response[len(response)-4:], []byte{192, 0, 2, 44}) {
		t.Fatalf("bad DNS response: %x", response)
	}
}

func TestDNSPacketForwardAndReverse(t *testing.T) {
	r := newTestRouter(t, nil)
	r.SetDNS(newTestDNS(t))
	query := dnsQuery(42, "other.lan", 1)
	frame := udpFrame(testClientMAC, testAPMAC, testClientIP, netip.MustParseAddr("192.168.4.1"), 12345, 53, query, false, nil)
	before := bytes.Clone(frame)
	out := requireForwarded(t, r.IngressBuffered(SideAP, frame, make([]byte, 0, maxFrameForTest)), SideSTA)
	if !bytes.Equal(frame, before) {
		t.Fatal("input query was modified")
	}
	requireIPAndTransportChecksums(t, out)
	p, _ := parseIPv4Frame(out)
	if p.dstIP != [4]byte{1, 1, 1, 1} || p.dstPort != 53 || p.srcIP != testPublicIP.As4() {
		t.Fatalf("bad forwarded endpoints: %+v", p)
	}
	if !bytes.Equal(out[p.transportOffset+8:p.ipOffset+p.totalLen], query) {
		t.Fatal("forwarded DNS payload changed")
	}

	answer := dnsQuery(42, "other.lan", 1)
	answer[2] = 0x81
	answer[3] = 0x80
	reply := udpFrame(testGateway, testSTAMAC, netip.MustParseAddr("1.1.1.1"), testPublicIP, 53, p.srcPort, answer, false, nil)
	back := requireForwarded(t, r.Ingress(SideSTA, reply), SideAP)
	requireIPAndTransportChecksums(t, back)
	q, _ := parseIPv4Frame(back)
	if q.srcIP != [4]byte{192, 168, 4, 1} || q.srcPort != 53 {
		t.Fatalf("DNS reply source was not rewritten back to AP DNS: %v:%d", q.srcIP, q.srcPort)
	}
	if q.dstIP != testClientIP.As4() || q.dstPort != 12345 || !bytes.Equal(back[q.transportOffset+8:q.ipOffset+q.totalLen], answer) {
		t.Fatal("DNS reply did not return to the client")
	}

	// A direct query to the same upstream DNS server from the same client port
	// must get its own translation and keep the upstream source address.
	direct := udpFrame(testClientMAC, testAPMAC, testClientIP, netip.MustParseAddr("1.1.1.1"), 12345, 53, query, false, nil)
	directOut := requireForwarded(t, r.Ingress(SideAP, direct), SideSTA)
	dp, _ := parseIPv4Frame(directOut)
	if dp.srcPort == p.srcPort {
		t.Fatalf("direct and DNAT DNS flows collided on public port %d", dp.srcPort)
	}
	directReply := udpFrame(testGateway, testSTAMAC, netip.MustParseAddr("1.1.1.1"), testPublicIP, 53, dp.srcPort, answer, false, nil)
	directBack := requireForwarded(t, r.Ingress(SideSTA, directReply), SideAP)
	requireIPAndTransportChecksums(t, directBack)
	dq, _ := parseIPv4Frame(directBack)
	if dq.srcIP != [4]byte{1, 1, 1, 1} || dq.srcPort != 53 {
		t.Fatalf("direct DNS reply source rewritten unexpectedly: %v:%d", dq.srcIP, dq.srcPort)
	}
}

func TestDNSInterceptExternalServers(t *testing.T) {
	r := newTestRouter(t, nil)
	r.SetDNS(newTestDNS(t))

	// Override queries sent to any external DNS server are intercepted and
	// answered directly using the queried server's IP as the source address.
	for _, server := range []netip.Addr{
		netip.MustParseAddr("8.8.8.8"),
		netip.MustParseAddr("9.9.9.9"),
	} {
		query := dnsQuery(0xcafe, "ExAmPlE.CoM.", 1)
		frame := udpFrame(testClientMAC, testAPMAC, testClientIP, server, 23456, 53, query, false, nil)
		out := requireForwarded(t, r.IngressBuffered(SideAP, frame, make([]byte, 0, maxFrameForTest)), SideAP)
		requireIPAndTransportChecksums(t, out)
		p, reason := parseIPv4Frame(out)
		if reason != DropNone {
			t.Fatal(reason)
		}
		if p.srcIP != server.As4() || p.srcPort != 53 || p.dstIP != testClientIP.As4() || p.dstPort != 23456 {
			t.Fatalf("server %v bad intercepted endpoints: %+v", server, p)
		}
		if MAC(out[0:6]) != testClientMAC || MAC(out[6:12]) != testAPMAC {
			t.Fatalf("server %v bad Ethernet addresses", server)
		}
		response := out[p.transportOffset+8 : p.ipOffset+p.totalLen]
		if get16(response) != 0xcafe || get16(response[6:]) != 1 || !bytes.Equal(response[len(response)-4:], []byte{192, 0, 2, 44}) {
			t.Fatalf("server %v bad DNS response: %x", server, response)
		}
	}
	if r.ActiveTranslations() != 0 {
		t.Fatalf("intercepted overrides allocated %d NAT entries", r.ActiveTranslations())
	}

	// Non-override query to an external DNS server passes through normal NAT
	// to that server and returns with that server's source IP.
	extServer := netip.MustParseAddr("8.8.8.8")
	otherQuery := dnsQuery(99, "other.lan", 1)
	extFrame := udpFrame(testClientMAC, testAPMAC, testClientIP, extServer, 23457, 53, otherQuery, false, nil)
	extOut := requireForwarded(t, r.Ingress(SideAP, extFrame), SideSTA)
	requireIPAndTransportChecksums(t, extOut)
	ep, _ := parseIPv4Frame(extOut)
	if ep.dstIP != extServer.As4() || ep.dstPort != 53 {
		t.Fatalf("non-override external DNS redirected unexpectedly: %+v", ep)
	}
	extAnswer := dnsQuery(99, "other.lan", 1)
	extAnswer[2], extAnswer[3] = 0x81, 0x80
	extReply := udpFrame(testGateway, testSTAMAC, extServer, testPublicIP, 53, ep.srcPort, extAnswer, false, nil)
	extBack := requireForwarded(t, r.Ingress(SideSTA, extReply), SideAP)
	requireIPAndTransportChecksums(t, extBack)
	eq, _ := parseIPv4Frame(extBack)
	if eq.srcIP != extServer.As4() || eq.srcPort != 53 || eq.dstIP != testClientIP.As4() || eq.dstPort != 23457 {
		t.Fatalf("external non-override reply endpoints wrong: %+v", eq)
	}

	// Non-DNS UDP/53 payload to an external server still passes through NAT.
	nonDNS := udpFrame(testClientMAC, testAPMAC, testClientIP, extServer, 23458, 53, []byte{1, 2, 3}, false, nil)
	requireForwarded(t, r.Ingress(SideAP, nonDNS), SideSTA)

	// Routing checks still apply before intercepting external DNS packets.
	ttlOne := udpFrame(testClientMAC, testAPMAC, testClientIP, extServer, 23459, 53, dnsQuery(1, "example.com", 1), false, nil)
	ttlOne[22] = 1
	ttlOne[24], ttlOne[25] = 0, 0
	put16(ttlOne[24:], internetChecksum(ttlOne[14:34]))
	requireDrop(t, r.Ingress(SideAP, ttlOne), DropTTL)

	spoofed := udpFrame(testClientMAC, testAPMAC, netip.MustParseAddr("10.0.0.5"), extServer, 23460, 53, dnsQuery(2, "example.com", 1), false, nil)
	requireDrop(t, r.Ingress(SideAP, spoofed), DropNoRoute)
}

const maxFrameForTest = 1600
