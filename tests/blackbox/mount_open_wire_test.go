//go:build blackbox

package blackbox

import (
	"fmt"
	"testing"

	"mc-go/internal/server"
)

// Exercise both ways a stock client requests a mount menu. A rejection
// must leave the next window ID available to the next successful action.
func TestMountOpeningWireParity(t *testing.T) {
	runMobAirProbe(t, "MountOpen", func(p *mobAirProbe) {
		t, c := p.t, p.client
		p.command("gamemode survival")
		p.command("clear @s")
		p.command("difficulty normal")
		const tame = ",Tame:1b,Strength:3,ChestedHorse:1b"
		const horseGear = `,equipment:{saddle:{id:"minecraft:saddle",count:1},body:{id:"minecraft:iron_horse_armor",count:1}}`
		const aquatic = `,Owner:[I;1,2,3,4],equipment:{saddle:{id:"minecraft:saddle",count:1},body:{id:"minecraft:iron_nautilus_armor",count:1}}`
		horse := packCells{0: {"saddle", 1, 0}, 1: {"iron_horse_armor", 1, 0}}
		sea := packCells{0: {"saddle", 1, 0}, 1: {"iron_nautilus_armor", 1, 0}}
		var window int32
		for i, tc := range []struct {
			kind, tag  string
			cols       int
			side, ride bool
			items      packCells
		}{
			{"horse", tame + horseGear, 0, true, true, horse},
			{"zombie_horse", tame, 0, true, true, nil},
			{"skeleton_horse", tame, 0, true, true, nil},
			{"camel", tame, 0, true, true, nil},
			{"camel_husk", tame, 0, true, true, nil},
			{"donkey", tame + horseGear, 5, true, true, horse},
			{"mule", tame, 5, true, true, nil},
			{"llama", tame, 3, true, true, nil},
			{"trader_llama", tame, 3, true, true, nil},
			{"nautilus", aquatic, 0, true, true, sea},
			{"zombie_nautilus", aquatic, 0, true, true, sea},
			{"pig", tame, 0, false, false, nil},
			{"happy_ghast", tame, 0, false, false, nil},
			{"horse", "", 0, false, false, nil},
			{"llama", "", 0, false, false, nil},
			{"camel", "", 0, true, true, nil},
			{"nautilus", "", 0, false, false, nil},
			{"donkey", ",Tame:1b", 0, true, true, nil},
			{"horse", ",Tame:1b,Age:-3000", 0, false, true, nil},
			{"zombie_horse", "", 0, false, false, nil},
			{"zombie_nautilus", "", 0, false, false, nil},
			{"skeleton_horse", "", 0, false, false, nil},
		} {
			tag := fmt.Sprintf("menu%d", i)
			target := "@e[tag=" + tag + ",limit=1]"
			cmd := fmt.Sprintf("summon %s 10.5 -60 0.5 {Tags:[%q],NoAI:1b,NoGravity:1b,Silent:1b%s}", tc.kind, tag, tc.tag)
			if err := c.Command(cmd); err != nil {
				t.Fatal(err)
			}
			id := waitEntityAtBB(t, c, tc.kind, 10.5, -60, .5)
			p.query(id, nil)
			for pass, allow := range []bool{tc.side, tc.ride} {
				ride := pass == 1
				if ride {
					// Release shift first, or the rider dismounts before action 5.
					sendChatWirePacket(t, c, server.IDPlayPlayerInputSB, []byte{0})
					p.query(c.EntityID, nil)
					movingBorderReply(t, p.command("ride @s mount "+target), "commands.ride.mount.success")
				}
				var want int32
				if allow {
					window++
					want = window
				}
				tc.items.open(p.entityReachProbe, id, want, tc.cols, ride, fmt.Sprintf("open%dX%d", i, pass))
				if allow {
					closePlacedBookMenu(t, c, window)
				}
				if ride {
					movingBorderReply(t, p.command("ride @s dismount"), "commands.ride.dismount.success")
					p.command("tp @s 8.5 -60 0.5 180 0")
				}
			}
			p.command("tp " + target + " 30.5 -60 20.5")
		}
		if window != 27 {
			t.Fatalf("opened %d menus", window)
		}
	})
}
