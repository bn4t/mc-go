//go:build blackbox

package blackbox

import (
	"fmt"
	"slices"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Hold the simulation still during each tracker flush. In particular,
// waiting for a packet cannot consume the last tick before removal.
func TestEmbeddedArrowsParity(t *testing.T) {
	withContactClockBB(t, func(t *testing.T, c *combatClock) {
		c.command("tick rate 80", "commands.tick.rate.success")
		c.command("scoreboard objectives add PinClock minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
		c.waitForPlayerClock("PinClock")
		var body int32
		var md []string
		c.observe = func(q conformance.Packet) {
			switch q.ID {
			case server.IDPlaySpawnEntity:
				sp, ok := dfDecodeSpawn(q.Data)
				if !ok {
					t.Fatal("bad spawn", q.Data)
				}
				if sp.typ == mustEType(t, "villager") {
					body = sp.eid
				}
			case server.IDPlayEntityMetadata:
				r := protocol.NewPacketReader(q.Data)
				v, err := r.VarInt()
				if err != nil {
					t.Fatal("metadata id", err)
				}
				if v == body && body > 0 {
					b, _ := r.Read(r.Remaining())
					md = append(md, fmt.Sprintf("%x", b))
				}
			}
		}
		check := func(want ...string) {
			t.Helper()
			c.waitPlayerFrames("PinClock", 2)
			if !slices.Equal(md, want) {
				t.Fatalf("mob %d at %d metadata %v want %v", body, c.age, md, want)
			}
			md = nil
		}
		fresh := func() {
			t.Helper()
			if body != 0 {
				c.capture("kill @e[type=!player,distance=..64]")
				c.advance(21)
			}
			body = 0
			c.command("summon villager 8.5 136 8.5 {Tags:[Pin],NoAI:1b,NoGravity:1b,Silent:1b}", "commands.summon.success")
			c.advance(2)
			c.waitPlayerFrames("PinClock", 2)
			if body <= 0 {
				t.Fatal("missing target")
			}
			md = nil
		}
		fire := func(kind, tag string) {
			t.Helper()
			c.command("summon "+kind+" 8.5 136.3 7.75 {Tags:[Shot],Motion:[0d,0d,1d]"+tag+"}", "commands.summon.success")
			c.advance(1)
		}
		fresh()
		start := c.age
		for i, want := range []string{"0903419000000c0101ff", "0903418000000c0102ff", "0903416000000c0103ff"} {
			if i != 0 {
				c.advance(17)
				check()
			}
			fire("arrow", "")
			check(want)
		}
		// The next hit does not restart the countdown already in progress.
		// Two arrows remain at the second countdown's start, one at the third.
		for i, at := range []int64{581, 1141, 1721} {
			c.advance(start + at - 1 - c.age)
			check()
			c.advance(1)
			check(fmt.Sprintf("0c01%02xff", 2-i))
		}
		c.advance(40)
		check()
		for _, tc := range []struct{ kind, tag, packet string }{
			{"arrow", ",damage:0d", "0c0101ff"},
			{"arrow", ",PierceLevel:-1b", "0903419000000c0101ff"},
			{"arrow", ",PierceLevel:1b", "090341900000ff"},
			{"trident", "", "090341400000ff"},
		} {
			fresh()
			fire(tc.kind, tc.tag)
			check(tc.packet)
			c.advance(5)
			check()
		}
		c.observe = nil
	})
}
