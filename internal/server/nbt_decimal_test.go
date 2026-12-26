package server

import (
	"math"
	"strconv"
	"testing"
)

func TestNBTDecimalBoundaries(t *testing.T) {
	for _, tc := range []struct {
		value any
		text  string
	}{
		{1e-3, "0.001d"}, {1e-4, "1.0E-4d"}, {9999999.0, "9999999.0d"}, {1e7, "1.0E7d"},
		{math.SmallestNonzeroFloat64, "4.9E-324d"}, {2 * math.SmallestNonzeroFloat64, "9.9E-324d"}, {math.MaxFloat64, "1.7976931348623157E308d"},
		{float32(.0001), "1.0E-4f"}, {float32(1.2e7), "1.2E7f"}, {float32(1e-43), "9.9E-44f"},
		{float32(math.SmallestNonzeroFloat32), "1.4E-45f"}, {float32(math.MaxFloat32), "3.4028235E38f"},
		{float32(3.271693870221347e-6), "3.271694E-6f"}, {-4.1791078698612455e-18, "-4.1791078698612455E-18d"},
	} {
		if got := snbtCompact(tc.value); got != tc.text {
			t.Errorf("%v rendered %q want %q", tc.value, got, tc.text)
		}
	}
}

func TestNBTDecimalRoundTrip(t *testing.T) {
	// Probe neighboring values at every exponent, for each tag width.
	for _, bits := range []int{32, 64} {
		for power := -324; power <= 308; power++ {
			f := math.Pow10(power)
			for _, dir := range []float64{0, math.Inf(1)} {
				x := math.Nextafter(f, dir)
				if bits == 32 {
					x = float64(math.Nextafter32(float32(f), float32(dir)))
				}
				if x == 0 || math.IsInf(x, 0) {
					continue
				}
				for _, value := range []float64{x, -x} {
					text := javaDecimal(value, bits)
					if got, err := strconv.ParseFloat(text, bits); err != nil || got != value {
						t.Fatalf("width %d %v -> %s -> %v (%v)", bits, value, text, got, err)
					}
				}
			}
		}
	}
}
