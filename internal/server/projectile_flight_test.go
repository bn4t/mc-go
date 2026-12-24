package server

import "testing"

func TestProjectileFlightFrame(t *testing.T) {
	for _, tc := range []struct {
		name             string
		before, wet      bool
		firstVX, firstVY float64
		yaw, pitch       float32
	}{
		{"egg", true, false, .2475000023841858, .0940500009059906, 20.807243, 4.047323},
		{"snowball", true, true, .20000000298023224, .07600000113248825, 20.80724144, 4.047308445},
		{"arrow", false, false, .2475000023841858, .07375000119209289, 20.807245, 5.175344},
		{"llama_spit", false, false, .2475000023841858, .0637500011920929, 20.807245, 5.175344},
	} {
		e := &Entity{MotionX: .25, MotionY: .125, MotionZ: -.0625, arrowInWater: tc.wet}
		if tc.before {
			e.advanceThrow(tc.name)
		}
		e.faceFlight(e.MotionX, e.MotionY, e.MotionZ)
		if !tc.before {
			e.advanceShaft(tc.name)
		}
		if e.MotionX != tc.firstVX || e.MotionY != tc.firstVY || e.Yaw != tc.yaw || e.Pitch != tc.pitch {
			t.Errorf("%s %.17g %.17g %.9g %.9g", tc.name, e.MotionX, e.MotionY, e.Yaw, e.Pitch)
		}
	}
}

func TestProjectileTurnAndWaterDrag(t *testing.T) {
	for _, tc := range []struct {
		yaw, pitch         float32
		vx, vy, vz         float64
		wantYaw, wantPitch float32
	}{
		{144.5, 65.5, -.25, -.55, -.375, -201.66199, 42.266533},
		{-91, -45, 0, .32, -.5, 251.2, -29.47615},
		{-160, -40, 0, 0, 0, -128, -32},
		{0, 0, 0, 0, -.25, 35.999996, 0},
	} {
		e := &Entity{Yaw: tc.yaw, Pitch: tc.pitch}
		e.faceFlight(tc.vx, tc.vy, tc.vz)
		if e.Yaw != tc.wantYaw || e.Pitch != tc.wantPitch {
			t.Errorf("from %g,%g got %g,%g want %g,%g", tc.yaw, tc.pitch, e.Yaw, e.Pitch, tc.wantYaw, tc.wantPitch)
		}
	}
	for _, tc := range []struct {
		name   string
		vx, vy float64
	}{
		{"arrow", .14850000733137136, -.005749997526407216},
		{"spectral_arrow", .14850000733137136, -.005749997526407216},
		{"trident", .2450250047206879, .023012501883506786},
	} {
		e := &Entity{MotionX: .2475000023841858, MotionY: .07375000119209289, arrowInWater: true, FireTicks: 40}
		e.advanceShaft(tc.name)
		if e.MotionX != tc.vx || e.MotionY != tc.vy || e.FireTicks != 0 {
			t.Errorf("%s wet velocity %g %g fire %d", tc.name, e.MotionX, e.MotionY, e.FireTicks)
		}
	}
}
