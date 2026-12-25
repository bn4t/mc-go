package server

import (
	"testing"
	"time"

	"mc-go/internal/protocol"
)

// The clock belongs to the simulation. Check routing before and after
// terrain acknowledgement with the same body, and also verify that an
// overlong frame never counts as activity.
func TestPlayerActionIdleClock(t *testing.T) {
	s := simulationTestServer(t)
	t.Cleanup(s.Stop)
	var near, far, bad protocol.Buffer
	hit := func(b *protocol.Buffer, x int32, u float32) {
		b.VarInt(0)
		b.Position(x, 159, 0)
		b.VarInt(1)
		b.Float(u)
		b.Float(1)
		b.Float(.5)
		b.Bool(false)
		b.Bool(false)
		b.VarInt(1)
	}
	hit(&near, 0, .5)
	hit(&far, 90, .5)
	hit(&bad, 0, 2)
	for _, tc := range []struct {
		name                     string
		id                       int32
		data                     []byte
		spectator, before, after bool
	}{
		{"input", IDPlayPlayerInputSB, []byte{0}, false, false, true},
		{"command", IDPlayPlayerCommandSB, []byte{0, 2, 0}, false, false, true},
		{"swing", IDPlaySwingArmSB, []byte{0}, false, true, true},
		{"attack", IDPlayAttackSB, []byte{123}, false, false, true},
		{"spectator attack", IDPlayAttackSB, []byte{123}, true, false, false},
		{"interact", IDPlayInteractSB, []byte{123, 0, 0, 0}, false, false, true},
		{"drop", IDPlayPlayerActionSB, append([]byte{4}, make([]byte, 10)...), false, false, true},
		{"use", IDPlayUseItemSB, make([]byte, 10), false, false, true},
		{"near", IDPlayUseItemOnSB, near.Bytes(), false, false, true},
		{"far", IDPlayUseItemOnSB, far.Bytes(), false, false, false},
		{"bad hit", IDPlayUseItemOnSB, bad.Bytes(), false, false, false},
		{"slot", IDPlayHeldChangeSB, []byte{0, 0}, false, true, true},
		{"invalid slot", IDPlayHeldChangeSB, []byte{0, 9}, false, false, false},
		{"stats", IDPlayClientStatusSB, []byte{1}, false, true, true},
		{"click", IDPlayClickContainerSB, []byte{9, 0, 0, 0, 0, 0, 0, 0}, false, true, true},
		{"button", IDPlayContainerButtonClickSB, []byte{9, 0}, false, true, true},
		{"recipe", IDPlayPlaceRecipeSB, []byte{9, 0, 0}, false, true, true},
		{"sign", IDPlayUpdateSignSB, make([]byte, 13), false, true, true},
		{"camera", IDPlaySpectatorActionSB, []byte{0}, true, false, true},
		{"survival camera", IDPlaySpectatorActionSB, []byte{0}, false, false, false},
		{"bundle", IDPlayBundleItemSelectedSB, []byte{1, 1}, false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := placeSession(t, s, "Activity", .5, 160, .5)
			p.setMode(GameModeSurvival)
			if tc.spectator {
				p.setMode(GameModeSpectator)
			}
			check := func(data []byte, want, malformed bool) {
				t.Helper()
				before := time.Unix(1, 0)
				p.lastPlayerAction = before
				playServerbound[tc.id](s, p, protocol.Packet{ID: tc.id, Data: data})
				if p.closing.Load() != malformed || p.lastPlayerAction.After(before) != want {
					t.Fatalf("body %x loaded=%v closing=%v refreshed=%v want closing=%v refreshed=%v", data, p.loaded.Load(), p.closing.Load(), p.lastPlayerAction.After(before), malformed, want)
				}
			}
			p.loaded.Store(false)
			check(tc.data, tc.before, false)
			p.loaded.Store(true)
			check(tc.data, tc.after, false)
			check(append(append([]byte(nil), tc.data...), 0), false, true)
		})
	}
}
