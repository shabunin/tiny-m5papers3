//go:build esp32s3

package radio

import (
	"errors"
	"fmt"
	"sync"

	"github.com/shabunin/tiny-m5papers3/router"
	"tinygo.org/x/espradio"
)

var (
	repeaterLifecycle sync.Mutex
	repeaterCurrent   *repeaterService // Protected by mu.
	repeaterStarting  bool             // Protected by mu.

	errRepeaterWiFiActive  = errors.New("stop WiFi before starting the repeater")
	errRepeaterLegacyStack = errors.New("repeater cannot replace the existing WiFi network stack")
)

// StartRepeater starts AP+STA networking and the forwarding service.
func StartRepeater(config RepeaterConfig) error {
	config, err := config.validate()
	if err != nil {
		return err
	}

	repeaterLifecycle.Lock()
	defer repeaterLifecycle.Unlock()
	mu.Lock()
	if repeaterCurrent != nil || repeaterStarting {
		mu.Unlock()
		return ErrRepeaterRunning
	}
	if wifiOn {
		mu.Unlock()
		return errRepeaterWiFiActive
	}
	// The legacy RunStack has no cancellation and would share the STA netdev.
	if esplink.StackAsync().HardwareAddr() != ([6]byte{}) {
		mu.Unlock()
		return errRepeaterLegacyStack
	}
	repeaterStarting = true
	setRepeaterState(RepeaterState{Message: "Starting repeater"})

	service, err := startRepeaterService(config)
	if err != nil {
		repeaterStarting = false
		wantWiFi.Store(false)
		setRepeaterState(RepeaterState{Message: "Repeater is off"})
		mu.Unlock()
		return err
	}
	repeaterCurrent = service
	repeaterStarting = false
	wantWiFi.Store(true)
	setRepeaterState(RepeaterState{
		Running:   true,
		Message:   "Connected to " + config.UpstreamSSID,
		Address:   service.address.String(),
		DNS:       config.UpstreamDNS.String(),
		Overrides: len(config.Overrides),
	})
	mu.Unlock()
	return nil
}

// StopRepeater stops AP+STA networking and the forwarding service.
func StopRepeater() error {
	repeaterLifecycle.Lock()
	defer repeaterLifecycle.Unlock()

	mu.Lock()
	service := repeaterCurrent
	if service == nil {
		mu.Unlock()
		return nil
	}
	repeaterCurrent = nil
	state := RepeaterStatus()
	state.Message = "Stopping repeater"
	setRepeaterState(state)
	mu.Unlock()

	err := service.shutdown()

	mu.Lock()
	stopErr := stopWiFi()
	wantWiFi.Store(false)
	setRepeaterState(RepeaterState{Message: "Repeater is off"})
	mu.Unlock()
	if err != nil && !errors.Is(err, espradio.ErrNotConnected) {
		return fmt.Errorf("disconnect repeater station: %w", err)
	}
	return stopErr
}

// RepeaterStats returns live forwarding and ring counters for the running repeater.
func RepeaterStats() RepeaterCounters {
	mu.Lock()
	service := repeaterCurrent
	mu.Unlock()
	if service == nil {
		return RepeaterCounters{}
	}
	routing := service.ap.stack.routing.Load()
	if routing == nil {
		return RepeaterCounters{}
	}
	st := routing.Stats()
	_, rxDrops := espradio.NetifRxStats()
	return RepeaterCounters{
		ActiveFlows: routing.ActiveTranslations(),
		Forwarded:   st.Forwarded,
		Dropped:     st.Dropped,
		TableFull:   st.Drops(router.DropTableFull),
		RxDrops:     rxDrops,
	}
}
