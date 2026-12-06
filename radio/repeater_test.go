package radio

import (
	"net/netip"
	"testing"
)

func TestParseDNSOverrides(t *testing.T) {
	entries, err := ParseDNSOverrides(" NAS.home. = 192.168.1.20, example.com=203.0.113.8 ")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 || entries[0].Name != "nas.home" || entries[0].Address != netip.MustParseAddr("192.168.1.20") {
		t.Fatalf("unexpected entries: %#v", entries)
	}
	for _, input := range []string{
		"missing-equals", "=192.168.1.1", "bad..name=192.168.1.1",
		"name=2001:db8::1", "name=not-an-ip", "a.example=192.168.1.1,A.EXAMPLE.=192.168.1.2",
	} {
		if _, err := ParseDNSOverrides(input); err == nil {
			t.Errorf("ParseDNSOverrides(%q) succeeded, want error", input)
		}
	}
}

func TestRepeaterConfigValidate(t *testing.T) {
	config, err := (RepeaterConfig{UpstreamSSID: "upstream"}).validate()
	if err != nil {
		t.Fatal(err)
	}
	if config.SSID != "PaperS3" || config.UpstreamDNS.String() != "1.1.1.1" || config.LAN.String() != "192.168.77.1/24" {
		t.Fatalf("unexpected defaults: %#v", config)
	}
	for _, change := range []func(*RepeaterConfig){
		func(c *RepeaterConfig) { c.UpstreamSSID = "" },
		func(c *RepeaterConfig) { c.Password = "short" },
		func(c *RepeaterConfig) { c.UpstreamPassword = "short" },
		func(c *RepeaterConfig) { c.UpstreamDNS = netip.MustParseAddr("2001:db8::1") },
		func(c *RepeaterConfig) { c.LAN = netip.MustParsePrefix("192.168.77.1/25") },
		func(c *RepeaterConfig) { c.LAN = netip.MustParsePrefix("192.168.77.0/24") },
		func(c *RepeaterConfig) { c.LAN = netip.MustParsePrefix("192.168.77.2/24") },
		func(c *RepeaterConfig) { c.UpstreamChannel = 15 },
		func(c *RepeaterConfig) { c.Overrides = make([]DNSOverride, MaxDNSOverrides+1) },
	} {
		c := RepeaterConfig{UpstreamSSID: "upstream"}
		change(&c)
		if _, err := c.validate(); err == nil {
			t.Errorf("invalid config succeeded: %#v", c)
		}
	}
}

func TestStopInactiveRepeaterPreservesWiFi(t *testing.T) {
	_ = StopRepeater()
	if err := SetWiFi(true); err != nil {
		t.Fatal(err)
	}
	if err := StopRepeater(); err != nil {
		t.Fatal(err)
	}
	if !WiFiOn() {
		t.Fatal("stopping an inactive repeater switched WiFi off")
	}
	_ = SetWiFi(false)
}

func TestSimulatedRepeater(t *testing.T) {
	_ = StopRepeater()
	config := RepeaterConfig{UpstreamSSID: "upstream"}
	if err := StartRepeater(config); err != nil {
		t.Fatal(err)
	}
	state := RepeaterStatus()
	if !state.Running || state.Address != "192.168.1.50" || !WiFiOn() {
		t.Fatalf("unexpected state: %#v", state)
	}
	if err := StartRepeater(config); err != ErrRepeaterRunning {
		t.Fatalf("second start: %v", err)
	}
	if err := SetWiFi(true); err != ErrRepeaterActive {
		t.Fatalf("SetWiFi(true) while running: %v", err)
	}
	if err := SetWiFi(false); err != ErrRepeaterActive {
		t.Fatalf("SetWiFi(false) while running: %v", err)
	}
	if err := SetBluetooth(true); err != ErrRepeaterActive {
		t.Fatalf("SetBluetooth(true) while running: %v", err)
	}
	if err := StopRepeater(); err != nil {
		t.Fatal(err)
	}
	if RepeaterStatus().Running || WiFiOn() {
		t.Fatal("repeater did not stop")
	}
}
