package blackbox

import (
	"testing"
	"time"
)

// Delaying the grant distinguishes the mount's age from the number of
// times an active effect has been ticked.
func TestFrozenMountedLateEffectParity(t *testing.T) {
	withMountedClockBB(t, "ride SeatClock mount @e[tag=seat,limit=1]", func(c *mountedClockBB) {
		t := c.t
		c.command(`summon piglin 5.5 -50 8.5 {Tags:["seat"],TimeInOverworld:268,NoAI:1b,NoGravity:1b,Health:6f,PersistenceRequired:1b}`, "commands.summon.success")
		first, start := c.sample("start")
		if start["health"] != float64(6) || start["effects"] != nil {
			t.Fatalf("start %v", start)
		}
		deadline := time.Now().Add(15 * time.Second)
		poll := func() (int, map[string]any) {
			if time.Now().After(deadline) {
				t.Fatal("player clock stalled")
			}
			time.Sleep(20 * time.Millisecond)
			frame, m := c.sample("sample")
			return frame - first, m
		}
		for {
			n, m := poll()
			if m["health"] != float64(6) || m["effects"] != nil {
				t.Fatalf("before grant %v", m)
			}
			if n >= 18 {
				break
			}
		}
		frame, m := c.sample("arm")
		granted := frame - first
		if granted < 18 || granted >= 50 {
			t.Fatalf("missed first pulse with grant on frame %d", granted)
		}
		check := func(n int, m map[string]any) {
			t.Helper()
			if m["health"] != float64(6+n/50) || m["counter"] != float64(268) {
				t.Fatalf("grant %d frame %d state %v", granted, n, m)
			}
			c.checkEffects(m, map[string]rideEffectBB{"minecraft:regeneration": {0, -1, 0}})
		}
		check(granted, m)
		sawBefore, sawPulse := false, false
		for {
			n, m := poll()
			check(n, m)
			sawBefore = sawBefore || n >= 40 && n < 50
			if n >= 50 && n < granted+50 && !sawPulse {
				sawPulse = true
				t.Logf("regeneration given on mount frame %d, first heal observed by frame %d after %d effect ticks", granted, n, n-granted)
			}
			if n >= 56 {
				break
			}
		}
		if !sawBefore || !sawPulse {
			t.Fatal("missing first pulse boundary")
		}
		c.advance(1)
		for {
			n, m := poll()
			check(n, m)
			if n >= 102 {
				break
			}
		}
		exit, m := c.sample("leave")
		check(exit-first, m)
	})
}
