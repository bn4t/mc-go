package server

import "testing"

// Replay the eight measured velocities. The launch uses a different
// heading from the first eased turn, including around the yaw seam.
func TestWindLaunchAngles(t *testing.T) {
	s := simulationTestServer(t)
	p := entityViewer(t, s, 776, "WindThrower")
	for i, c := range []struct {
		v             [3]float64
		launch, first [2]float32
	}{
		{[3]float64{-0.0036745235466318213, 0.011190567970925382, 1.5013981100260578}, [2]float32{-0.14032209, 0.42706478}, [2]float32{323.9158, 0.2562377}},
		{[3]float64{1.4897034314569564, -0.0018844701572705205, -0.005877297249412345}, [2]float32{90.226036, -0.072403416}, [2]float32{90.13562, -0.043443665}},
		{[3]float64{0.015070666160848388, 1.0733522434832272, 1.080070522296006}, [2]float32{0.7994198, 44.818268}, [2]float32{36.479652, 26.89096}},
		{[3]float64{-1.4084577762602906, 0.5104776884724062, -4.642018119824519e-4}, [2]float32{-90.018875, 19.922344}, [2]float32{-90.01132, 11.953405}},
		{[3]float64{-0.10000175757499044, 1.051784538042459, -1.070967878215931}, [2]float32{-174.66545, 44.357914}, [2]float32{-140.79926, 26.614746}},
		{[3]float64{0.005496276826966672, 1.5164670717751858, 0.012359608016567086}, [2]float32{23.97455, 89.48902}, [2]float32{50.38473, 53.69341}},
		{[3]float64{0.9311246942060234, 0.739049582604655, 0.9195817499225052}, [2]float32{45.357296, 29.454851}, [2]float32{63.21438, 17.672909}},
		{[3]float64{-1.360558650055048, -2.013602234316783e-4, 0.5869544673841078}, [2]float32{-66.66439, -0.007778646}, [2]float32{284.00134, -0.004668046}},
	} {
		e := s.launchWindCharge(dimOverworld, [3]float64{8.5, 132, 8.5}, c.v, p)
		if !e.Item.Empty() || e.AccelPower != 0 || !e.HasProjOwner || e.ProjOwner != p.getUUID() || e.Data != p.entityID.Load() || e.arrowShooter != e.Data {
			t.Fatalf("shot %d invalid launch", i)
		}
		if got := [2]float32{e.Yaw, e.Pitch}; got != c.launch {
			t.Errorf("shot %d initial %v want %v", i, got, c.launch)
		}
		s.windChargeTick(e, "wind_charge")
		if got := [2]float32{e.Yaw, e.Pitch}; got != c.first {
			t.Errorf("shot %d first turn %v want %v", i, got, c.first)
		}
		s.entities.Remove(e.ID)
	}
}
