//go:build esp32s3

package sdcard

import (
	"machine"

	"github.com/shabunin/tiny-m5papers3/third_party/fat"
	"tinygo.org/x/drivers/sd"
)

// The card slot is on the FSPI controller (M5Unified's PaperS3 pins).
const (
	pinSCK  = machine.GPIO39
	pinMOSI = machine.GPIO38
	pinMISO = machine.GPIO40
	pinCS   = machine.GPIO47
)

// Clock is the SPI clock after the card is set up (at most 25 MHz in SPI
// mode; pins routed through the GPIO matrix are good for about 40 MHz).
var Clock uint32 = 20 * machine.MHz

func open() (fat.BlockDevice, int64, string, error) {
	spi := machine.SPI0
	pinCS.Configure(machine.PinConfig{Mode: machine.PinOutput})
	pinCS.High()
	cfg := machine.SPIConfig{SCK: pinSCK, SDO: pinMOSI, SDI: pinMISO, Frequency: 400 * machine.KHz}
	if err := spi.Configure(cfg); err != nil {
		return nil, 0, "", err
	}
	// An empty slot leaves the card's data out floating.
	pinMISO.Configure(machine.PinConfig{Mode: machine.PinInputPullup})
	card := sd.NewSPICard(spi, pinCS.Set)
	if err := card.Init(); err != nil {
		return nil, 0, "", ErrNoCard
	}
	cfg.Frequency = Clock
	spi.Configure(cfg)
	pinMISO.Configure(machine.PinConfig{Mode: machine.PinInputPullup})
	cid := card.CID()
	return card, card.NumberOfBlocks(), cid.ProductName(), nil
}
