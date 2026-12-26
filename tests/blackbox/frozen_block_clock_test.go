//go:build blackbox

package blackbox

import (
	"fmt"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/server"
)

func TestFrozenBlockClockParity(t *testing.T) {
	runMobAirProbe(t, "Slower", func(p *mobAirProbe) {
		t, c := p.t, p.client
		movingBorderReply(t, p.command("tick rate 2"), "commands.tick.rate.success")
		enableInventoryClock(p.entityReachProbe)
		d := &combatClock{t: t, peer: c, age: p.age(), extra: []int32{server.IDPlayBlockUpdateCB, 0x54}}
		var events []string
		d.observe = func(f conformance.Packet) {
			if f.ID == server.IDPlayBlockUpdateCB || f.ID == 0x54 {
				events = append(events, fmt.Sprintf("%02x/%x", f.ID, f.Data))
			}
		}
		// Complete Section Blocks Update bodies from 26.2. Both writes
		// target section (0, -4, 0) and use different local offsets.
		want := []string{
			"54/00000000000ffffc02c426c424",
			"54/00000000000ffffc02c4c6c804c4c4c804",
			"54/00000000000ffffc02c4c602c4c402",
			"54/00000000000ffffc02c406c404",
			"54/00000000000ffffc02c4a6af0ac4a4af0a",
			"54/00000000000ffffc02c426c424",
		}
		for i, block := range []string{"stone", "gold_block", "dirt", "air", "diamond_block", "stone"} {
			d.waitPlayerFrames("ShopClock", 1)
			events = nil
			before := d.playerScore("ShopClock")
			d.command("setblock 3 -60 4 "+block, "commands.setblock.success")
			// Separate the requests by several short command polls. Three
			// score reads witness both writes within the same player frame.
			time.Sleep(35 * time.Millisecond)
			middle := d.playerScore("ShopClock")
			first := len(events)
			d.command("setblock 2 -60 4 "+block, "commands.setblock.success")
			time.Sleep(35 * time.Millisecond)
			last := d.playerScore("ShopClock")
			early := len(events)
			d.waitPlayerFrames("ShopClock", 1)
			if before != middle || before != last {
				t.Fatalf("%s setup crossed frames %d, %d and %d", block, before, middle, last)
			}
			if first != 0 || early != 0 || len(events) != 1 || events[0] != want[i] {
				t.Fatalf("%s frame %d early counts %d/%d updates %v, want one deferred %s", block, before, first, early, events, want[i])
			}
		}
		d.command("tick rate 20", "commands.tick.rate.success")
	})
}
