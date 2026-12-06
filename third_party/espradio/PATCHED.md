# Bundled espradio

Based on `tinygo.org/x/espradio` v0.5.0. The root module replaces the
upstream module with this copy so WiFi and Bluetooth share one radio driver.
External modules that import `radio` for ESP32-S3 must use the same replace
directive until these changes are available upstream.

Only ESP32-S3 build support and binary libraries are bundled. Upstream
examples, images, development tools, and ESP32/ESP32-C3 libraries are omitted.

Changes for the repeater:

- `StartAPSTA` and `EnableAP` support simultaneous AP and station interfaces
  (`EnableAP` adds the soft-AP after STA association on the connected channel).
- STA and AP have independent `NetDev` objects, RX rings, link state, TX paths,
  and MAC lookups.
- RX callbacks retain their source interface. TX explicitly selects its
  destination interface.
- `Config.RxRingSize` applies to each interface.
- On ESP32-S3, `esp_phy_disable` keeps the calibrated PHY awake across WiFi
  stop/start cycles (matching the WiFi+BLE path) so repeated scans and
  reconnects without BLE do not miscalibrate the RX AGC.

The Espressif binary libraries and headers are unchanged. Hardware AP+STA and
routing tests are still required.
