package router

import (
	"bytes"
	"math/rand"
	"net/netip"
	"sync"
	"testing"
	"time"
)

var (
	testAPMAC     = MAC{0x02, 0, 0, 0, 0, 1}
	testSTAMAC    = MAC{0x02, 0, 0, 0, 0, 2}
	testGateway   = MAC{0x02, 0, 0, 0, 0, 3}
	testClientMAC = MAC{0x02, 0, 0, 0, 0, 10}
	testClientIP  = netip.MustParseAddr("192.168.4.10")
	testPublicIP  = netip.MustParseAddr("10.20.30.40")
	testRemoteIP  = netip.MustParseAddr("203.0.113.9")
)

func testConfig(now *time.Duration) Config {
	return Config{
		PublicSTAIP: testPublicIP,
		GatewayMAC:  testGateway,
		Generation:  1,
		APPrefix:    netip.MustParsePrefix("192.168.4.1/24"),
		APMAC:       testAPMAC,
		STAMAC:      testSTAMAC,
		Now: func() time.Duration {
			if now == nil {
				return 0
			}
			return *now
		},
		UDPTimeout:        5 * time.Second,
		TCPTimeout:        time.Minute,
		TCPClosingTimeout: 2 * time.Second,
		ICMPTimeout:       3 * time.Second,
	}
}

func newTestRouter(t *testing.T, now *time.Duration) *Router {
	t.Helper()
	r, err := New(testConfig(now))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func baseEthernet(src, dst MAC, total int) []byte {
	frame := make([]byte, ethernetHeaderLen+total)
	copy(frame[0:6], dst[:])
	copy(frame[6:12], src[:])
	put16(frame[12:], etherTypeIPv4)
	ip := frame[14:]
	ip[0] = 0x45
	ip[8] = 64
	return frame
}

func finishIPv4(frame []byte, src, dst netip.Addr, protocol uint8, options []byte) {
	ip := frame[14:]
	ip[0] = 0x40 | byte((20+len(options))/4)
	copy(ip[20:], options)
	put16(ip[2:], uint16(len(frame)-14))
	put16(ip[6:], 0x4000) // Don't Fragment.
	ip[9] = protocol
	copy(ip[12:16], src.AsSlice())
	copy(ip[16:20], dst.AsSlice())
	headerLen := 20 + len(options)
	ip[10], ip[11] = 0, 0
	put16(ip[10:], internetChecksum(ip[:headerLen]))
}

func udpFrame(srcMAC, dstMAC MAC, src, dst netip.Addr, srcPort, dstPort uint16, payload []byte, zeroChecksum bool, options []byte) []byte {
	frame := baseEthernet(srcMAC, dstMAC, 20+len(options)+8+len(payload))
	udp := frame[14+20+len(options):]
	put16(udp, srcPort)
	put16(udp[2:], dstPort)
	put16(udp[4:], uint16(8+len(payload)))
	copy(udp[8:], payload)
	if !zeroChecksum {
		put16(udp[6:], 1) // Ensure checksum generation does not see a zero field.
		finishIPv4(frame, src, dst, ipProtocolUDP, options)
		udp[6], udp[7] = 0, 0
		sum := pseudoHeaderSum(frame[26:34], ipProtocolUDP, len(udp))
		sum = addChecksumBytes(sum, udp)
		checksum := foldChecksum(sum)
		if checksum == 0 {
			checksum = 0xffff
		}
		put16(udp[6:], checksum)
	}
	finishIPv4(frame, src, dst, ipProtocolUDP, options)
	return frame
}

func tcpFrame(srcMAC, dstMAC MAC, src, dst netip.Addr, srcPort, dstPort uint16, flags uint8, payload []byte) []byte {
	frame := baseEthernet(srcMAC, dstMAC, 20+20+len(payload))
	tcp := frame[34:]
	put16(tcp, srcPort)
	put16(tcp[2:], dstPort)
	put32(tcp[4:], 100)
	tcp[12] = 5 << 4
	tcp[13] = flags
	put16(tcp[14:], 4096)
	copy(tcp[20:], payload)
	finishIPv4(frame, src, dst, ipProtocolTCP, nil)
	sum := pseudoHeaderSum(frame[26:34], ipProtocolTCP, len(tcp))
	sum = addChecksumBytes(sum, tcp)
	put16(tcp[16:], foldChecksum(sum))
	return frame
}

func icmpFrame(srcMAC, dstMAC MAC, src, dst netip.Addr, typ uint8, id uint16, payload []byte) []byte {
	frame := baseEthernet(srcMAC, dstMAC, 20+8+len(payload))
	icmp := frame[34:]
	icmp[0] = typ
	put16(icmp[4:], id)
	put16(icmp[6:], 1)
	copy(icmp[8:], payload)
	finishIPv4(frame, src, dst, ipProtocolICMP, nil)
	put16(icmp[2:], internetChecksum(icmp))
	return frame
}

func requireForwarded(t *testing.T, result Result, side Side) []byte {
	t.Helper()
	if result.Action != ActionForwarded || !result.Consumed || result.Drop != DropNone {
		t.Fatalf("expected forwarding to %v, got action=%v drop=%v", side, result.Action, result.Drop)
	}
	if result.Output.Side != side {
		t.Fatalf("egress=%v, want %v", result.Output.Side, side)
	}
	return result.Output.Data
}

func requireLocal(t *testing.T, result Result, side Side) {
	t.Helper()
	if result.Action != ActionLocal || result.Consumed || result.Local.Side != side {
		t.Fatalf("result=%+v, want local delivery on %v", result, side)
	}
}

func requireDrop(t *testing.T, result Result, reason DropReason) {
	t.Helper()
	if result.Action != ActionDropped || !result.Consumed || result.Drop != reason {
		t.Fatalf("action=%v consumed=%v drop=%v, want drop %v", result.Action, result.Consumed, result.Drop, reason)
	}
	if len(result.Output.Data) != 0 {
		t.Fatal("dropped result unexpectedly has output")
	}
}

func requireIPAndTransportChecksums(t *testing.T, frame []byte) {
	t.Helper()
	p, reason := parseIPv4Frame(frame)
	if reason != DropNone {
		t.Fatalf("rewritten frame invalid: %v", reason)
	}
	if internetChecksum(frame[p.ipOffset:p.ipOffset+p.headerLen]) != 0 {
		t.Fatal("bad rewritten IPv4 checksum")
	}
}

func TestUDPOutboundReverseAndWrongRemote(t *testing.T) {
	var now time.Duration
	r := newTestRouter(t, &now)
	original := udpFrame(testClientMAC, testAPMAC, testClientIP, testRemoteIP, 50000, 53, []byte{1, 2, 3}, false, nil)
	inputCopy := bytes.Clone(original)
	out := requireForwarded(t, r.Ingress(SideAP, original), SideSTA)
	requireIPAndTransportChecksums(t, out)
	if !bytes.Equal(original, inputCopy) {
		t.Fatal("router modified caller's input")
	}
	if &out[0] == &original[0] {
		t.Fatal("output aliases input")
	}
	if got := MAC(out[6:12]); got != testSTAMAC {
		t.Fatalf("source MAC %v", got)
	}
	if got := MAC(out[0:6]); got != testGateway {
		t.Fatalf("destination MAC %v", got)
	}
	if netip.AddrFrom4([4]byte(out[26:30])) != testPublicIP || out[22] != 63 {
		t.Fatal("outbound IPv4 rewrite or TTL is wrong")
	}
	publicPort := get16(out[34:])
	if publicPort != FirstPublicPort {
		t.Fatalf("public port=%d, want %d", publicPort, FirstPublicPort)
	}
	if !bytes.Equal(out[42:], []byte{1, 2, 3}) {
		t.Fatal("odd UDP payload changed")
	}

	reply := udpFrame(testGateway, testSTAMAC, testRemoteIP, testPublicIP, 53, publicPort, []byte{9, 8, 7, 6, 5}, false, nil)
	back := requireForwarded(t, r.Ingress(SideSTA, reply), SideAP)
	requireIPAndTransportChecksums(t, back)
	if got := MAC(back[0:6]); got != testClientMAC {
		t.Fatalf("reverse destination MAC %v", got)
	}
	if netip.AddrFrom4([4]byte(back[30:34])) != testClientIP || get16(back[36:]) != 50000 {
		t.Fatal("reverse address/port rewrite failed")
	}

	wrongIP := udpFrame(testGateway, testSTAMAC, netip.MustParseAddr("203.0.113.10"), testPublicIP, 53, publicPort, nil, false, nil)
	requireDrop(t, r.Ingress(SideSTA, wrongIP), DropWrongRemote)
	wrongPort := udpFrame(testGateway, testSTAMAC, testRemoteIP, testPublicIP, 54, publicPort, nil, false, nil)
	requireDrop(t, r.Ingress(SideSTA, wrongPort), DropWrongRemote)
	wrongMAC := udpFrame(testClientMAC, testSTAMAC, testRemoteIP, testPublicIP, 53, publicPort, nil, false, nil)
	requireDrop(t, r.Ingress(SideSTA, wrongMAC), DropWrongRemote)
	noMapping := udpFrame(testGateway, testSTAMAC, testRemoteIP, testPublicIP, 53, 50001, nil, false, nil)
	requireLocal(t, r.Ingress(SideSTA, noMapping), SideSTA)
	if r.ActiveTranslations() != 1 {
		t.Fatalf("translations=%d", r.ActiveTranslations())
	}
}

func TestUDPZeroChecksumAndIPOptions(t *testing.T) {
	r := newTestRouter(t, nil)
	options := []byte{1, 1, 1, 0} // Three NOPs and EOL: exercise option checksums.
	out := requireForwarded(t, r.Ingress(SideAP, udpFrame(testClientMAC, testAPMAC, testClientIP, testRemoteIP, 1234, 5678, []byte{7, 8, 9}, true, options)), SideSTA)
	requireIPAndTransportChecksums(t, out)
	if out[38+6] != 0 || out[38+7] != 0 {
		t.Fatal("zero UDP checksum was not preserved")
	}
	if !bytes.Equal(out[34:38], options) {
		t.Fatal("IP options were not preserved")
	}
	// Transport starts after the options and remains correctly checksummed.
	back := requireForwarded(t, r.Ingress(SideSTA, udpFrame(testGateway, testSTAMAC, testRemoteIP, testPublicIP, 5678, get16(out[38:]), nil, true, nil)), SideAP)
	if back[40] != 0 || back[41] != 0 {
		t.Fatal("reverse zero UDP checksum was not preserved")
	}
}

func TestUDPTimeoutReusesExpiredButNotLiveEntries(t *testing.T) {
	var now time.Duration
	r := newTestRouter(t, &now)
	request := udpFrame(testClientMAC, testAPMAC, testClientIP, testRemoteIP, 1000, 53, nil, false, nil)
	out := requireForwarded(t, r.Ingress(SideAP, request), SideSTA)
	port := get16(out[34:])
	now = 6 * time.Second
	reply := udpFrame(testGateway, testSTAMAC, testRemoteIP, testPublicIP, 53, port, nil, false, nil)
	requireDrop(t, r.Ingress(SideSTA, reply), DropNoRoute)
	out = requireForwarded(t, r.Ingress(SideAP, request), SideSTA)
	if get16(out[34:]) < FirstPublicPort || r.ActiveTranslations() != 1 {
		t.Fatal("expired entry was not safely reusable")
	}
}

func TestTCPSYNFullTupleTableAndFIN(t *testing.T) {
	var now time.Duration
	r := newTestRouter(t, &now)
	ack := tcpFrame(testClientMAC, testAPMAC, testClientIP, testRemoteIP, 12345, 443, 0x10, nil)
	requireDrop(t, r.Ingress(SideAP, ack), DropTCPState)

	syn := tcpFrame(testClientMAC, testAPMAC, testClientIP, testRemoteIP, 12345, 443, 0x02, nil)
	first := requireForwarded(t, r.Ingress(SideAP, syn), SideSTA)
	port := get16(first[34:])
	second := requireForwarded(t, r.Ingress(SideAP, syn), SideSTA)
	if get16(second[34:]) != port || r.ActiveTranslations() != 1 {
		t.Fatal("SYN retransmission allocated another mapping")
	}
	synACK := tcpFrame(testGateway, testSTAMAC, testRemoteIP, testPublicIP, 443, port, 0x12, nil)
	requireForwarded(t, r.Ingress(SideSTA, synACK), SideAP)

	fin := tcpFrame(testClientMAC, testAPMAC, testClientIP, testRemoteIP, 12345, 443, 0x11, []byte{1})
	requireForwarded(t, r.Ingress(SideAP, fin), SideSTA)
	now = 3 * time.Second
	finACK := tcpFrame(testGateway, testSTAMAC, testRemoteIP, testPublicIP, 443, port, 0x11, nil)
	requireDrop(t, r.Ingress(SideSTA, finACK), DropNoRoute)
}

func TestTCPTableFullDoesNotEvictLiveFlows(t *testing.T) {
	r := newTestRouter(t, nil)
	for i := 0; i < NATCapacity; i++ {
		syn := tcpFrame(testClientMAC, testAPMAC, testClientIP, testRemoteIP, uint16(1000+i), 443, 0x02, nil)
		out := requireForwarded(t, r.Ingress(SideAP, syn), SideSTA)
		if got := int(get16(out[34:])); got < FirstPublicPort || got > LastPublicPort {
			t.Fatalf("port %d outside public range", got)
		}
	}
	extra := tcpFrame(testClientMAC, testAPMAC, testClientIP, testRemoteIP, 40000, 443, 0x02, nil)
	requireDrop(t, r.Ingress(SideAP, extra), DropTableFull)
	if got := r.Stats().Drops(DropTableFull); got != 1 {
		t.Fatalf("table-full counter=%d", got)
	}
}

func TestICMPEchoTranslationAndTimeout(t *testing.T) {
	var now time.Duration
	r := newTestRouter(t, &now)
	request := icmpFrame(testClientMAC, testAPMAC, testClientIP, testRemoteIP, 8, 0x1234, []byte{1, 3, 5})
	out := requireForwarded(t, r.Ingress(SideAP, request), SideSTA)
	requireIPAndTransportChecksums(t, out)
	publicID := get16(out[38:])
	if publicID != FirstPublicPort || out[34] != 8 {
		t.Fatalf("public ICMP ID=%#x", publicID)
	}
	reply := icmpFrame(testGateway, testSTAMAC, testRemoteIP, testPublicIP, 0, publicID, []byte{1, 3, 5})
	back := requireForwarded(t, r.Ingress(SideSTA, reply), SideAP)
	requireIPAndTransportChecksums(t, back)
	if get16(back[38:]) != 0x1234 || back[34] != 0 {
		t.Fatal("ICMP identifier was not restored")
	}
	wrong := icmpFrame(testGateway, testSTAMAC, testRemoteIP, testPublicIP, 0, publicID+1, nil)
	requireLocal(t, r.Ingress(SideSTA, wrong), SideSTA)
	echoRequest := icmpFrame(testGateway, testSTAMAC, testRemoteIP, testPublicIP, 8, publicID, nil)
	requireLocal(t, r.Ingress(SideSTA, echoRequest), SideSTA)

	now = 4 * time.Second
	requireDrop(t, r.Ingress(SideSTA, reply), DropNoRoute)
}

func TestGenerationFlush(t *testing.T) {
	r := newTestRouter(t, nil)
	out := requireForwarded(t, r.Ingress(SideAP, udpFrame(testClientMAC, testAPMAC, testClientIP, testRemoteIP, 1111, 53, nil, false, nil)), SideSTA)
	port := get16(out[34:])
	newPublic := netip.MustParseAddr("10.20.30.41")
	if err := r.SetUplink(Uplink{PublicSTAIP: newPublic, GatewayMAC: testGateway, Generation: 1}); err != ErrGenerationRequired {
		t.Fatalf("same-generation address update error=%v", err)
	}
	if err := r.SetUplink(Uplink{PublicSTAIP: newPublic, GatewayMAC: testGateway, Generation: 2}); err != nil {
		t.Fatal(err)
	}
	oldReply := udpFrame(testGateway, testSTAMAC, testRemoteIP, testPublicIP, 53, port, nil, false, nil)
	// The old public destination no longer matches the uplink at all.
	requireDrop(t, r.Ingress(SideSTA, oldReply), DropNoRoute)
	if r.ActiveTranslations() != 0 {
		t.Fatal("generation change did not flush mappings")
	}
	newOut := requireForwarded(t, r.Ingress(SideAP, udpFrame(testClientMAC, testAPMAC, testClientIP, testRemoteIP, 1111, 53, nil, false, nil)), SideSTA)
	if netip.AddrFrom4([4]byte(newOut[26:30])) != newPublic {
		t.Fatal("new public IP not used")
	}
}

func TestARPAndLocalDNSClassification(t *testing.T) {
	r := newTestRouter(t, nil)
	arp := make([]byte, 42)
	for i := 0; i < 6; i++ {
		arp[i] = 0xff
	}
	put16(arp[12:], etherTypeARP)
	result := r.Ingress(SideAP, arp)
	if result.Action != ActionLocal || result.Consumed || result.Local.EtherType != etherTypeARP || result.Local.Side != SideAP {
		t.Fatalf("ARP result=%+v", result)
	}
	apiIP := netip.MustParseAddr("192.168.4.1")
	dns := udpFrame(testClientMAC, testAPMAC, testClientIP, apiIP, 5353, 53, []byte{0, 1}, true, nil)
	result = r.Ingress(SideAP, dns)
	if result.Action != ActionLocal || result.Consumed {
		t.Fatalf("AP-local DNS result=%+v", result)
	}
	broadcast := udpFrame(testClientMAC, MAC{0xff, 0xff, 0xff, 0xff, 0xff, 0xff}, testClientIP, netip.MustParseAddr("192.168.4.255"), 1, 2, nil, true, nil)
	result = r.Ingress(SideAP, broadcast)
	if result.Action != ActionLocal || result.Action == ActionForwarded {
		t.Fatal("broadcast frame was not classified local")
	}
}

func TestMalformedChecksumsAndFragments(t *testing.T) {
	r := newTestRouter(t, nil)
	valid := udpFrame(testClientMAC, testAPMAC, testClientIP, testRemoteIP, 1234, 53, []byte{1, 2, 3}, false, nil)
	tests := []struct {
		name   string
		mutate func([]byte)
		reason DropReason
	}{
		{"version", func(b []byte) { b[14] = 0x65 }, DropMalformed},
		{"short-IHL", func(b []byte) { b[14] = 0x44 }, DropMalformed},
		{"long-IHL", func(b []byte) { b[14] = 0x4f }, DropMalformed},
		{"short-total", func(b []byte) { put16(b[16:], 19) }, DropMalformed},
		{"long-total", func(b []byte) { put16(b[16:], uint16(len(b))) }, DropMalformed},
		{"IP-checksum", func(b []byte) { b[24] ^= 1 }, DropChecksum},
		{"UDP-checksum", func(b []byte) { b[42] ^= 1 }, DropChecksum},
		{"UDP-length", func(b []byte) { put16(b[38:], 8) }, DropMalformed},
		{"more-fragments", func(b []byte) { put16(b[20:], 0x2000); b[24], b[25] = 0, 0; put16(b[24:], internetChecksum(b[14:34])) }, DropFragment},
		{"fragment-offset", func(b []byte) { put16(b[20:], 1); b[24], b[25] = 0, 0; put16(b[24:], internetChecksum(b[14:34])) }, DropFragment},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			frame := bytes.Clone(valid)
			test.mutate(frame)
			requireDrop(t, r.Ingress(SideAP, frame), test.reason)
		})
	}
	for n := 0; n < 14; n++ {
		requireDrop(t, r.Ingress(SideAP, make([]byte, n)), DropMalformed)
	}
	tcp := tcpFrame(testClientMAC, testAPMAC, testClientIP, testRemoteIP, 1234, 443, 2, nil)
	tcp[34+12] = 0xf0
	requireDrop(t, r.Ingress(SideAP, tcp), DropMalformed)
	ttl := bytes.Clone(valid)
	ttl[22] = 1
	ttl[24], ttl[25] = 0, 0
	put16(ttl[24:], internetChecksum(ttl[14:34]))
	requireDrop(t, r.Ingress(SideAP, ttl), DropTTL)
}

func TestLocalSTAICMPAndTTL(t *testing.T) {
	r := newTestRouter(t, nil)
	local := udpFrame(testGateway, testSTAMAC, testRemoteIP, testPublicIP, 53, 50001, nil, false, nil)
	local[22] = 1
	local[24], local[25] = 0, 0
	put16(local[24:], internetChecksum(local[14:34]))
	requireLocal(t, r.Ingress(SideSTA, local), SideSTA)

	unreachable := icmpFrame(testGateway, testSTAMAC, testRemoteIP, testPublicIP, 3, 0, nil)
	unreachable[35] = 1
	unreachable[36], unreachable[37] = 0, 0
	put16(unreachable[36:], internetChecksum(unreachable[34:]))
	requireLocal(t, r.Ingress(SideSTA, unreachable), SideSTA)
}

func TestBufferedIngressAndClientLimit(t *testing.T) {
	cfg := testConfig(nil)
	cfg.MaxClients = 1
	r, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	request := udpFrame(testClientMAC, testAPMAC, testClientIP, testRemoteIP, 1234, 53, nil, false, nil)
	small := make([]byte, 0, len(request)-1)
	requireDrop(t, r.IngressBuffered(SideAP, request, small), DropOutputTooSmall)
	buf := make([]byte, 0, 1500)
	out := requireForwarded(t, r.IngressBuffered(SideAP, request, buf), SideSTA)
	if &out[0] != &buf[:1][0] || &out[0] == &request[0] {
		t.Fatal("buffered output does not use the supplied independent storage")
	}
	secondMAC := MAC{0x02, 0, 0, 0, 0, 11}
	second := udpFrame(secondMAC, testAPMAC, netip.MustParseAddr("192.168.4.11"), testRemoteIP, 1234, 53, nil, false, nil)
	requireDrop(t, r.Ingress(SideAP, second), DropClientTableFull)
}

func TestChecksumKnownVectorAndOddData(t *testing.T) {
	// RFC 1071 example bytes 00 01 f2 03 f4 f5 f6 f7 -> 220d.
	got := internetChecksum([]byte{0x00, 0x01, 0xf2, 0x03, 0xf4, 0xf5, 0xf6, 0xf7})
	if got != 0x220d {
		t.Fatalf("checksum=%#x, want 0x220d", got)
	}
	if internetChecksum([]byte{0x01}) != 0xfeff {
		t.Fatal("odd byte was not padded in the low-order position")
	}
}

func TestConcurrentIngressRace(t *testing.T) {
	r := newTestRouter(t, nil)
	var wg sync.WaitGroup
	for worker := 0; worker < 8; worker++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for i := 0; i < 50; i++ {
				frame := udpFrame(testClientMAC, testAPMAC, testClientIP, testRemoteIP, uint16(2000+worker*50+i), 53, []byte{byte(i)}, false, nil)
				result := r.Ingress(SideAP, frame)
				if result.Action != ActionForwarded && result.Drop != DropTableFull {
					t.Errorf("unexpected result: %+v", result)
					return
				}
			}
		}(worker)
	}
	wg.Wait()
	if r.ActiveTranslations() != NATCapacity {
		t.Fatalf("active=%d, want %d", r.ActiveTranslations(), NATCapacity)
	}
}

func FuzzIngressNeverPanics(f *testing.F) {
	seeds := [][]byte{
		nil,
		make([]byte, 14),
		udpFrame(testClientMAC, testAPMAC, testClientIP, testRemoteIP, 1, 2, []byte{1}, false, nil),
		tcpFrame(testClientMAC, testAPMAC, testClientIP, testRemoteIP, 1, 2, 2, nil),
		icmpFrame(testClientMAC, testAPMAC, testClientIP, testRemoteIP, 8, 1, nil),
	}
	for _, seed := range seeds {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		r := newTestRouter(t, nil)
		for _, side := range []Side{SideAP, SideSTA} {
			result := r.Ingress(side, data)
			if result.Action == ActionForwarded && len(data) > 0 && len(result.Output.Data) > 0 && &data[0] == &result.Output.Data[0] {
				t.Fatal("output aliases fuzz input")
			}
		}
	})
}

func TestDeterministicMalformedSweep(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	r := newTestRouter(t, nil)
	for i := 0; i < 1000; i++ {
		frame := make([]byte, rng.Intn(160))
		_, _ = rng.Read(frame)
		_ = r.Ingress(Side(i&1), frame)
	}
}
