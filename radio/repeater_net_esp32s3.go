//go:build esp32s3

package radio

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/shabunin/tiny-m5papers3/router"
	"github.com/soypat/lneto"
	"github.com/soypat/lneto/dhcp/dhcpv4"
	"github.com/soypat/lneto/ipv4"
	"github.com/soypat/lneto/x/netdev"
	"github.com/soypat/lneto/x/xnet"
	"tinygo.org/x/espradio"
)

const (
	repeaterChannel     = 6
	repeaterRunnerBufs  = 4
	repeaterDHCPTimeout = 10 * time.Second
	repeaterDNSTTL      = 60
	repeaterIdleYields  = 4
)

func repeaterBackoff(uint) time.Duration { return time.Millisecond }

func newRepeaterBackoff() lneto.BackoffStrategy { return repeaterBackoff }

type repeaterService struct {
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	ap  repeaterSide
	sta repeaterSide

	dhcpServer       dhcpv4.Server
	address          netip.Addr
	connectAttempted bool
}

type repeaterSide struct {
	service *repeaterService
	side    router.Side
	device  lockedNetDev
	local   xnet.Netstack
	stack   routedStack
	iface   netdev.Interface[espradio.STAConfig]
	runner  netdev.Runner[espradio.STAConfig]
}

func startRepeaterService(config RepeaterConfig) (service *repeaterService, err error) {
	service = new(repeaterService)
	service.ctx, service.cancel = context.WithCancel(context.Background())
	service.ap.service = service
	service.ap.side = router.SideAP
	service.sta.service = service
	service.sta.side = router.SideSTA
	defer func() {
		if err != nil {
			service.shutdown()
			stopWiFi()
		}
	}()

	runtime.GC()
	if err = enableRepeaterRadio(); err != nil {
		return service, fmt.Errorf("enable repeater radio: %w", err)
	}
	// Start STA first so upstream association runs before AP beaconing begins.
	wifiOn = true
	if err = espradio.Start(); err != nil {
		return service, fmt.Errorf("start repeater STA: %w", err)
	}
	service.connectAttempted = true
	if err = connectRepeaterSTA(config); err != nil {
		return service, err
	}
	apChannel := uint8(repeaterChannel)
	if config.UpstreamChannel != 0 {
		apChannel = config.UpstreamChannel
	}
	if err = espradio.EnableAP(espradio.APConfig{
		SSID:     config.SSID,
		Password: config.Password,
		Channel:  apChannel,
		AuthOpen: config.Password == "",
	}); err != nil {
		return service, fmt.Errorf("enable repeater AP: %w", err)
	}

	apDev, err := espradio.StartNetDevAP()
	if err != nil {
		return service, fmt.Errorf("start repeater AP netdev: %w", err)
	}
	staDev, err := espradio.StartNetDev()
	if err != nil {
		return service, fmt.Errorf("start repeater STA netdev: %w", err)
	}
	service.ap.device.dev = apDev
	service.sta.device.dev = staDev
	apMAC, err := apDev.HardwareAddr6()
	if err != nil {
		return service, fmt.Errorf("read repeater AP MAC: %w", err)
	}
	staMAC, err := staDev.HardwareAddr6()
	if err != nil {
		return service, fmt.Errorf("read repeater STA MAC: %w", err)
	}

	if err = service.configureAP(config, apMAC); err != nil {
		return service, err
	}
	if err = service.configureSTA(config, staMAC); err != nil {
		return service, err
	}
	if err = service.ap.configureRunner(); err != nil {
		return service, fmt.Errorf("configure repeater AP runner: %w", err)
	}
	if err = service.sta.configureRunner(); err != nil {
		return service, fmt.Errorf("configure repeater STA runner: %w", err)
	}

	service.wg.Add(1)
	go service.run()
	assigned, gatewayMAC, err := service.acquireUplink(config)
	if err != nil {
		return service, err
	}
	service.address = assigned

	if err = service.installRouter(config, assigned, gatewayMAC, apMAC, staMAC); err != nil {
		return service, err
	}
	return service, nil
}

//go:noinline
func (s *repeaterService) acquireUplink(config RepeaterConfig) (assigned netip.Addr, gatewayMAC [6]byte, err error) {
	dhcpCtx, cancelDHCP := context.WithTimeout(s.ctx, repeaterDHCPTimeout)
	assigned, gateway, subnetBits, err := s.sta.local.EnableDHCP(dhcpCtx, true, netip.Addr{})
	cancelDHCP()
	if err != nil {
		return netip.Addr{}, [6]byte{}, fmt.Errorf("repeater STA DHCP: %w", err)
	}
	if !assigned.Is4() || assigned.IsUnspecified() || !gateway.Is4() || gateway.IsUnspecified() || subnetBits < 0 || subnetBits > 32 {
		return netip.Addr{}, [6]byte{}, errors.New("repeater STA DHCP returned an invalid address or gateway")
	}
	upstream := netip.PrefixFrom(assigned, subnetBits).Masked()
	lan := config.LAN.Masked()
	if upstream.Contains(lan.Addr()) || lan.Contains(upstream.Addr()) {
		return netip.Addr{}, [6]byte{}, errors.New("upstream and hotspot networks overlap")
	}

	gatewayMAC = s.sta.local.StackAsync().GatewayHardwareAddr()
	if !validRepeaterMAC(gatewayMAC) {
		gatewayMAC, err = s.sta.local.StackAsync().StackRetrying(repeaterBackoff).DoResolveHardwareAddress6(gateway, 2*time.Second, 3)
		if err != nil {
			return netip.Addr{}, [6]byte{}, fmt.Errorf("resolve repeater upstream gateway: %w", err)
		}
		s.sta.local.StackAsync().SetGatewayHardwareAddr(gatewayMAC)
	}
	if !validRepeaterMAC(gatewayMAC) {
		return netip.Addr{}, [6]byte{}, errors.New("upstream gateway has an invalid MAC address")
	}
	return assigned, gatewayMAC, nil
}

//go:noinline
func (s *repeaterService) installRouter(config RepeaterConfig, assigned netip.Addr, gatewayMAC, apMAC, staMAC [6]byte) error {
	routing, err := router.New(router.Config{
		PublicSTAIP: assigned,
		GatewayMAC:  router.MAC(gatewayMAC),
		Generation:  1,
		APPrefix:    config.LAN,
		APMAC:       router.MAC(apMAC),
		STAMAC:      router.MAC(staMAC),
	})
	if err != nil {
		return fmt.Errorf("configure repeater router: %w", err)
	}
	overrides := make([]router.DNSOverride, len(config.Overrides))
	for i, override := range config.Overrides {
		overrides[i] = router.DNSOverride{Name: override.Name, Address: override.Address}
	}
	dns, err := router.NewDNSServer(overrides, netip.AddrPortFrom(config.UpstreamDNS, 53), repeaterDNSTTL)
	if err != nil {
		return fmt.Errorf("configure repeater DNS: %w", err)
	}
	routing.SetDNS(dns)
	if err = s.ctx.Err(); err != nil {
		return fmt.Errorf("repeater runner stopped during startup: %w", err)
	}
	s.ap.stack.routing.Store(routing)
	s.sta.stack.routing.Store(routing)
	return nil
}

//go:noinline
func (s *repeaterService) configureAP(config RepeaterConfig, mac [6]byte) error {
	seed := time.Now().UnixNano() | 1
	if err := s.ap.local.Reset(xnet.NetstackConfig{
		StackConfig: xnet.StackConfig{
			HardwareAddress:     mac,
			StaticAddress4:      config.LAN.Addr().As4(),
			DNSServer:           config.UpstreamDNS,
			RandSeed:            seed,
			Hostname:            config.SSID,
			ICMPQueueLimit:      1,
			PassivePeers:        router.ClientCapacity,
			MaxActiveUDPPorts:   1,
			MTU:                 1500,
			AcceptIPv4Broadcast: true,
		},
		BackoffStack:  repeaterBackoff,
		TCPPoolConfig: xnet.TCPPoolConfig{NewBackoff: newRepeaterBackoff},
	}); err != nil {
		return fmt.Errorf("configure repeater AP stack: %w", err)
	}
	apStack := s.ap.local.StackAsync()
	apStack.SetSubnet4(config.LAN.Addr().As4(), uint8(config.LAN.Bits()))
	apStack.SetGatewayHardwareAddr([6]byte{0, 0, 0, 0, 0, 1})
	if err := s.ap.local.EnableICMP(true); err != nil {
		return fmt.Errorf("enable repeater AP ICMP: %w", err)
	}
	if err := s.dhcpServer.Configure(dhcpv4.ServerConfig{
		ServerAddr: config.LAN.Addr().As4(),
		Gateway:    config.LAN.Addr().As4(),
		DNS:        config.LAN.Addr().As4(),
		Subnet:     ipv4.PrefixFromNetip(config.LAN.Masked()),
	}); err != nil {
		return fmt.Errorf("configure repeater AP DHCP: %w", err)
	}
	if err := apStack.RegisterUDP4(&s.dhcpServer, [4]byte{}, dhcpv4.DefaultClientPort); err != nil {
		return fmt.Errorf("register repeater AP DHCP: %w", err)
	}
	return nil
}

//go:noinline
func (s *repeaterService) configureSTA(config RepeaterConfig, mac [6]byte) error {
	seed := ^(time.Now().UnixNano() | 1)
	if err := s.sta.local.Reset(xnet.NetstackConfig{
		StackConfig: xnet.StackConfig{
			HardwareAddress:     mac,
			DNSServer:           config.UpstreamDNS,
			RandSeed:            seed,
			Hostname:            "papers3-sta",
			PassivePeers:        8,
			MTU:                 1500,
			AcceptIPv4Broadcast: true,
		},
		BackoffStack:  repeaterBackoff,
		TCPPoolConfig: xnet.TCPPoolConfig{NewBackoff: newRepeaterBackoff},
	}); err != nil {
		return fmt.Errorf("configure repeater STA stack: %w", err)
	}
	return nil
}

func (s *repeaterSide) configureRunner() error {
	s.stack.service = s.service
	s.stack.side = s.side
	s.stack.local = &s.local
	if err := s.iface.Init(repeaterNoLink{}, &s.device, netdev.InterfaceConfig{}); err != nil {
		return err
	}
	return s.runner.Configure(netdev.RunnerConfig[espradio.STAConfig]{
		Buffers: s.iface.RunnerBuffers(repeaterRunnerBufs),
		Backoff: repeaterBackoff,
		Flags:   netdev.RunnerInterfacePoll,
	})
}

func (s *repeaterService) run() {
	defer s.wg.Done()
	idle := 0
	for s.ctx.Err() == nil {
		arx, atx, aerr := s.ap.runner.RunOnce(&s.ap.iface, &s.ap.stack)
		srx, stx, serr := s.sta.runner.RunOnce(&s.sta.iface, &s.sta.stack)
		if aerr != nil && !errors.Is(aerr, lneto.ErrPacketDrop) {
			println("radio: repeater AP runner stopped:", aerr.Error())
			s.cancel()
			break
		}
		if serr != nil && !errors.Is(serr, lneto.ErrPacketDrop) {
			println("radio: repeater STA runner stopped:", serr.Error())
			s.cancel()
			break
		}
		if arx+atx+srx+stx == 0 {
			idle++
			if idle <= repeaterIdleYields {
				runtime.Gosched()
			} else {
				time.Sleep(time.Millisecond)
			}
		} else {
			idle = 0
			runtime.Gosched()
		}
	}
}

func (s *repeaterService) shutdown() error {
	s.ap.stack.routing.Store(nil)
	s.sta.stack.routing.Store(nil)
	s.cancel()
	s.wg.Wait()
	if s.connectAttempted {
		return espradio.Disconnect()
	}
	return nil
}

//go:noinline
func connectRepeaterSTA(config RepeaterConfig) (err error) {
	staCfg := espradio.STAConfig{
		SSID:     config.UpstreamSSID,
		Password: config.UpstreamPassword,
		BSSID:    config.UpstreamBSSID,
		Channel:  config.UpstreamChannel,
	}
	for try := 1; try <= connectTries; try++ {
		err = espradio.Connect(staCfg)
		if err == nil {
			return nil
		}
		if errors.Is(err, errAPNotFound) && staCfg.BSSID == ([6]byte{}) && staCfg.Channel == 0 {
			return err
		}
		println("radio: repeater connect try", try, "failed:", err.Error())
		espradio.Disconnect()
		// Fall back to an all-channel scan if the scanned BSSID/channel moved.
		staCfg.BSSID = [6]byte{}
		staCfg.Channel = 0
	}
	if err == nil {
		return errors.New("repeater STA association failed")
	}
	return fmt.Errorf("connect repeater STA: %w", err)
}

func validRepeaterMAC(mac [6]byte) bool {
	return mac != ([6]byte{}) && mac[0]&1 == 0
}

type lockedNetDev struct {
	dev *espradio.NetDev
	tx  sync.Mutex
}

func (d *lockedNetDev) HardwareAddr6() ([6]byte, error) { return d.dev.HardwareAddr6() }

func (d *lockedNetDev) SendOffsetEthFrame(frame []byte) error {
	d.tx.Lock()
	err := d.dev.SendOffsetEthFrame(frame)
	d.tx.Unlock()
	return err
}

func (d *lockedNetDev) SetEthRecvHandler(handler func([]byte)) {
	d.dev.SetEthRecvHandler(handler)
}

func (d *lockedNetDev) EthPoll(buf []byte) (int, int, error) {
	return d.dev.EthPoll(buf)
}

func (d *lockedNetDev) MaxFrameSizeAndOffset() (int, int) {
	return d.dev.MaxFrameSizeAndOffset()
}

type routedStack struct {
	service *repeaterService
	side    router.Side
	local   *xnet.Netstack
	routing atomic.Pointer[router.Router]
	output  [espradio.MaxFrameSize]byte
}

func (s *routedStack) EnableICMP(enabled bool) error { return s.local.EnableICMP(enabled) }

func (s *routedStack) EnableDHCP(ctx context.Context, enabled bool, request netip.Addr) (netip.Addr, netip.Addr, int, error) {
	return s.local.EnableDHCP(ctx, enabled, request)
}

func (s *routedStack) Socket(ctx context.Context, network string, family, sotype int, local, remote netip.AddrPort) (any, error) {
	return s.local.Socket(ctx, network, family, sotype, local, remote)
}

func (s *routedStack) EgressPackets(bufs [][]byte, sizes []int, offset int) error {
	return s.local.EgressPackets(bufs, sizes, offset)
}

func (s *routedStack) IngressPackets(bufs [][]byte, offset int) error {
	routing := s.routing.Load()
	if routing == nil {
		return s.local.IngressPackets(bufs, offset)
	}
	var firstErr error
	for _, buf := range bufs {
		frame := buf[offset:]
		result := routing.IngressBuffered(s.side, frame, s.output[:0])
		switch result.Action {
		case router.ActionForwarded:
			device := &s.service.ap.device
			if result.Output.Side == router.SideSTA {
				device = &s.service.sta.device
			} else if result.Output.Side != router.SideAP {
				continue
			}
			// Match the Runner TX path: a failed frame is consumed, not fatal.
			device.SendOffsetEthFrame(result.Output.Data)
		case router.ActionLocal, router.ActionIgnored:
			one := [1][]byte{buf}
			if err := s.local.IngressPackets(one[:], offset); err != nil && firstErr == nil {
				firstErr = err
			}
		case router.ActionDropped:
		}
	}
	return firstErr
}

type repeaterNoLink struct{}

func (repeaterNoLink) LinkConnect(espradio.STAConfig) error                 { return nil }
func (repeaterNoLink) LinkDisconnect()                                      {}
func (repeaterNoLink) LinkNotify(netdev.NotifyCallback[espradio.STAConfig]) {}
