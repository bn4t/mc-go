package server

import "testing"

func TestShaftEntryProjection(t *testing.T) {
	type vec = [3]float64
	for _, tc := range []struct {
		age         int32
		x, from, to float64
		at          vec
	}{
		{1, 8.5, 7.5, 8, vec{}},
		{1, 8.5, 8, 8.5, vec{}},
		{1, 8.5, 8.5, 10, vec{}},
		{7, 8.75, 7.5, 8.01, vec{8.75, 136.25, 8}},
		{7, 8.75, 7.5, 7.99, vec{8.666666666666666, 136.33333333333334, 8}},
		{7, 9.25, 7.5, 7.99, vec{9, 136.33333333333334, 8}},
		{7, 9.251, 7.5, 7.99, vec{}},
		{11, 8.5, 7.5, 7.99, vec{8.5, 136.3437500023283, 8}},
	} {
		u, at, hit := shaftBoxEntry(vec{tc.x, 136.25, tc.from}, vec{tc.x, 136.25, tc.to}, tc.age, 8.5, 136, 8.5, 1, 1)
		if at != tc.at || hit != (tc.at != vec{}) || hit && (u <= 0 || u >= 1) {
			t.Fatal(tc, u, at, hit)
		}
	}
}

func TestShaftRedirectOwner(t *testing.T) {
	s := simulationTestServer(t)
	owner := s.entities.Spawn(&Entity{Type: mustEntityType("villager"), Dim: dimOverworld, Yaw: 77, Pitch: -24, Living: true})
	shot := &Entity{Type: mustEntityType("arrow"), Dim: dimOverworld, arrowShooter: owner.ID}
	for _, kind := range []string{"wind_charge", "breeze_wind_charge", "fireball"} {
		ball := &Entity{Type: mustEntityType(kind), Dim: dimOverworld, TicksLived: 4, MotionX: .2}
		if kind == "wind_charge" {
			s.deflectRedirectable(shot, ball)
			if ball.MotionX != .2 || ball.NeedsSync || ball.HasProjOwner {
				t.Fatal("early deflection")
			}
			ball.TicksLived++
		}
		s.deflectRedirectable(shot, ball)
		want := [3]float64{-.8900875449180603, .4067308008670807, .2054455280303955}
		got := [3]float64{ball.MotionX, ball.MotionY, ball.MotionZ}
		if got != want || !ball.HasProjOwner || ball.ProjOwner != owner.UUID || ball.Data != owner.ID || ball.arrowShooter != owner.ID || !ball.NeedsSync || ball.AccelPower != .1 {
			t.Fatal(kind, got, ball.Data, ball.AccelPower)
		}
	}
}
