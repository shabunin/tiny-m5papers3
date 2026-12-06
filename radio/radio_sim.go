//go:build !esp32s3

package radio

import (
	"sync/atomic"
	"time"
)

// SimDelay is how long the simulated scans and connections take.
var SimDelay time.Duration

// Active reports whether the radio drivers are loaded: never in the
// simulator.
func Active() bool { return false }

var wantWiFi, wantBT atomic.Bool

// WiFiOn reports whether WiFi is switched on.
func WiFiOn() bool { return wantWiFi.Load() }

// BluetoothOn reports whether Bluetooth is switched on.
func BluetoothOn() bool { return wantBT.Load() }

// SetWiFi switches the simulated WiFi on or off.
func SetWiFi(on bool) error {
	if RepeaterStatus().Running {
		return ErrRepeaterActive
	}
	time.Sleep(SimDelay)
	wantWiFi.Store(on)
	return nil
}

// SetBluetooth switches the simulated Bluetooth on or off.
func SetBluetooth(on bool) error {
	if on && RepeaterStatus().Running {
		return ErrRepeaterActive
	}
	time.Sleep(SimDelay)
	wantBT.Store(on)
	return nil
}

// ScanWiFi returns made-up networks.
func ScanWiFi() ([]Network, error) {
	if RepeaterStatus().Running {
		return nil, ErrRepeaterActive
	}
	if !wantWiFi.Load() {
		return nil, ErrWiFiOff
	}
	time.Sleep(SimDelay)
	return sortNetworks([]Network{
		{SSID: "Home", RSSI: -42, BSSID: [6]byte{0x02, 0x00, 0x00, 0x00, 0x01, 0x01}, Channel: 1},
		{SSID: "Home", RSSI: -71, BSSID: [6]byte{0x02, 0x00, 0x00, 0x00, 0x01, 0x02}, Channel: 11},
		{SSID: "Cafe Guest", RSSI: -50, Open: true, BSSID: [6]byte{0x02, 0x00, 0x00, 0x00, 0x02, 0x01}, Channel: 6},
		{SSID: "Neighbour 5G", RSSI: -66, BSSID: [6]byte{0x02, 0x00, 0x00, 0x00, 0x03, 0x01}, Channel: 11},
		{SSID: "", RSSI: -80, Open: true, BSSID: [6]byte{0x02, 0x00, 0x00, 0x00, 0x04, 0x01}, Channel: 6},
		{SSID: "Coffee Shop", RSSI: -77, BSSID: [6]byte{0x02, 0x00, 0x00, 0x00, 0x05, 0x01}, Channel: 3},
		{SSID: "Printer-Setup", RSSI: -85, Open: true, BSSID: [6]byte{0x02, 0x00, 0x00, 0x00, 0x06, 0x01}, Channel: 9},
		{SSID: "Office", RSSI: -58, BSSID: [6]byte{0x02, 0x00, 0x00, 0x00, 0x07, 0x01}, Channel: 1},
	}), nil
}

// ScanUpstreamWiFi scans for a repeater upstream and leaves WiFi off.
func ScanUpstreamWiFi() ([]Network, error) {
	if RepeaterStatus().Running {
		return nil, ErrRepeaterActive
	}
	wantWiFi.Store(true)
	defer wantWiFi.Store(false)
	return ScanWiFi()
}

// NetworkTime returns the simulated time (UTC) after a pretend connection.
func NetworkTime(ssid, password string) (time.Time, error) {
	if RepeaterStatus().Running {
		return time.Time{}, ErrRepeaterActive
	}
	if ssid == "" {
		return time.Time{}, ErrNoNetwork
	}
	if !wantWiFi.Load() {
		return time.Time{}, ErrWiFiOff
	}
	time.Sleep(SimDelay)
	return time.Date(2026, 11, 14, 10, 30, 0, 0, time.UTC), nil
}

// Address returns a made-up address.
func Address() string { return "192.168.1.50" }

// ScanBLE returns made-up devices.
func ScanBLE(d time.Duration) ([]Device, error) {
	if RepeaterStatus().Running {
		return nil, ErrRepeaterActive
	}
	if !wantBT.Load() {
		return nil, ErrBluetoothOff
	}
	time.Sleep(SimDelay)
	return sortDevices([]Device{
		{"A4:C1:38:12:34:56", "Thermometer", -61},
		{"5F:22:9A:01:EE:10", "", -88},
		{"C8:2B:96:AA:00:01", "Headphones", -54},
		{"7B:10:44:9C:3D:2E", "", -73},
	}), nil
}

// ArenaStats returns 0, 0: the simulator has no radio drivers.
func ArenaStats() (used, capacity int) { return 0, 0 }
