//go:build !esp32s3

package radio

import "time"

// StartRepeater starts the simulated repeater.
func StartRepeater(config RepeaterConfig) error {
	if RepeaterStatus().Running {
		return ErrRepeaterRunning
	}
	config, err := config.validate()
	if err != nil {
		return err
	}
	time.Sleep(SimDelay)
	wantWiFi.Store(true)
	setRepeaterState(RepeaterState{
		Running:   true,
		Message:   "Connected to " + config.UpstreamSSID,
		Address:   "192.168.1.50",
		DNS:       config.UpstreamDNS.String(),
		Overrides: len(config.Overrides),
	})
	return nil
}

// StopRepeater stops the simulated repeater.
func StopRepeater() error {
	if !RepeaterStatus().Running {
		return nil
	}
	time.Sleep(SimDelay)
	setRepeaterState(RepeaterState{Message: "Repeater is off"})
	wantWiFi.Store(false)
	return nil
}

// RepeaterStats returns zero counters in the simulator.
func RepeaterStats() RepeaterCounters { return RepeaterCounters{} }
