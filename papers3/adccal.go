package papers3

// ADC calibration for the battery voltage, as in ESP-IDF's curve fitting
// scheme for the ESP32-S3 (esp_adc/adc_cali_curve_fitting.c and
// esp_adc/esp32s3/curve_fitting_coefficients.c, ESP-IDF v5.3, Apache-2.0):
// a straight line through the chip's factory calibration point, then a
// fitted error polynomial. TinyGo's ADC.GetVoltage does not do this.

// adcCalMillivolts is the input of the factory calibration point: eFuse
// tells which 12-bit reading ADC1 gave for it at 12 dB attenuation.
const adcCalMillivolts = 850

// adcError is the error polynomial for ADC1 at 12 dB attenuation: per term
// (x^0 .. x^4 of the first-step voltage in mV) a coefficient, its divisor
// and its sign.
var adcError = [5]struct {
	k, div uint64
	sign   int32
}{
	{644403418269478, 1e15, -1},
	{644334888647536, 1e16, -1},
	{1297891447611, 1e16, 1},
	{70769718, 1e15, -1},
	{13515, 1e15, 1},
}

// adcMillivolts converts a 12-bit ADC1 reading at 12 dB attenuation into
// millivolts. digi is the chip's reading for adcCalMillivolts (from eFuse);
// 0 means the chip has no calibration, and a 3.3 V full scale is assumed.
// The integer arithmetic follows ESP-IDF exactly.
func adcMillivolts(raw, digi uint32) int {
	if digi == 0 {
		return int(raw * 3300 / 4095)
	}
	coeffA := 65536 * adcCalMillivolts / digi
	v := uint64(raw) * uint64(coeffA) / 65536
	if v == 0 {
		return 0
	}
	var e int32
	x := uint64(1)
	for i, t := range adcError {
		if i > 0 {
			x *= v
		}
		e += int32(x*t.k/t.div) * t.sign
	}
	return int(int32(v) - e)
}
