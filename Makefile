# Usage: make launcher | minimal | qrviewer | paint | epdtest | touchtest | bench | wifiscan | psramtest | hello
#        make time | shot | monitor     (talk to the running launcher)
#        make test | sim | fonts        (on the PC)
#
# The launcher's WiFi app sets the clock from the internet with:
#        make launcher WIFI_SSID='My Network' WIFI_PASSWORD='secret'
TARGET ?= esp32s3-generic
PORT   ?= /dev/ttyACM0
FLASH   = tinygo flash -target $(TARGET) -port $(PORT)

WIFI_SSID     ?=
WIFI_PASSWORD ?=
HOTSPOT_SSID     ?= PaperS3
HOTSPOT_PASSWORD ?= papers3dns
UPSTREAM_DNS     ?= 1.1.1.1
REPEATER_LAN     ?= 192.168.77.1/24
DNS_OVERRIDES    ?=

.PHONY: launcher minimal qrviewer paint epdtest touchtest bench wifiscan psramtest hello monitor time shot test sim fonts

launcher:
	$(FLASH) -ldflags "-X 'main.wifiSSID=$(WIFI_SSID)' -X 'main.wifiPassword=$(WIFI_PASSWORD)' -X 'main.repeaterSSID=$(HOTSPOT_SSID)' -X 'main.repeaterPassword=$(HOTSPOT_PASSWORD)' -X 'main.repeaterDNS=$(UPSTREAM_DNS)' -X 'main.repeaterLAN=$(REPEATER_LAN)' -X 'main.repeaterDNSOverrides=$(DNS_OVERRIDES)'" ./examples/launcher
minimal qrviewer paint epdtest touchtest bench wifiscan psramtest:
	$(FLASH) ./examples/$@
hello:
	$(FLASH) -monitor ./hello
monitor:
	tinygo monitor -port $(PORT)

time:
	PAPERS3_PORT=$(PORT) tools/papers3.py time
shot:
	PAPERS3_PORT=$(PORT) tools/papers3.py shot papers3.png

test:
	go test ./...
sim:
	go run ./examples/launcher -out sim-out
fonts:
	go run ./cmd/fontgen
