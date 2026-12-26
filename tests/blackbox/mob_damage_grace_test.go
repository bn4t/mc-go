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

// A stronger hit during the first ten ticks changes health without
// repeating the impact. Bind movement, health and the damage event to
// the spawned cow. Other entities may move during the clock steps.
func TestMobDamageGraceParity(t *testing.T) {
	withRelationPair(t, func(t *testing.T, d *combatClock, _ *conformance.PlayClient) {
		const clock = "impact"
		d.command("scoreboard objectives add "+clock+" minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
		d.waitForPlayerClock(clock)
		d.waitForEntityTicks([2]int32{0, 0})
		d.command("gamerule minecraft:mob_drops false", "commands.gamerule.set")
		d.extra = []int32{server.IDPlayEntityMotion, server.IDPlayDamageEvent}
		for i, tc := range []struct {
			source   string
			damageID int32
			push     bool
		}{
			{"mob_attack by @s", 28, true}, {"generic", 18, false}, {"arrow by @s", 0, true},
			{"player_attack by @s", 34, true}, {"drown", 6, false}, {"out_of_world", 32, false}, {"in_fire", 21, false},
		} {
			var id int32
			var events []string
			d.observe = func(p conformance.Packet) {
				r := protocol.NewPacketReader(p.Data)
				switch p.ID {
				case server.IDPlaySpawnEntity:
					n, a := r.VarInt()
					_, b := r.UUID()
					kind, c := r.VarInt()
					if a != nil || b != nil || c != nil {
						t.Fatalf("bad spawn %x", p.Data)
					}
					if kind == mustEType(t, "cow") {
						if id != 0 || n <= 0 {
							t.Fatalf("unexpected cow %d after %d", n, id)
						}
						id = n
					}
				case server.IDPlayEntityMotion, server.IDPlayDamageEvent, server.IDPlayEntityMetadata:
					n, err := r.VarInt()
					if err != nil {
						t.Fatal(err)
					}
					if n == id {
						events = append(events, fmt.Sprintf("%02x %x", p.ID, p.Data[len(p.Data)-r.Remaining():]))
					}
				case server.LatestVersion().IDs.PlaySound:
					key, err := r.VarInt()
					if err != nil {
						t.Fatal(err)
					}
					if key == 452 {
						events = append(events, "hurt")
					}
				}
			}
			tag := fmt.Sprintf("Impact%d", i)
			sel := "@e[tag=" + tag + ",limit=1]"
			relReplies(t, d, "summon cow 6.5 -60 8.5 {Tags:["+tag+"],NoAI:1b,NoGravity:1b}", "commands.summon.success")
			d.waitPlayerFrames(clock, 3)
			if id == 0 {
				t.Fatal("missing cow")
			}
			var src int32
			if tc.push {
				src = d.peer.EntityID + 1
			}
			var damage protocol.Buffer
			damage.VarInt(tc.damageID)
			damage.VarInt(src)
			damage.VarInt(src)
			damage.Bool(false)
			for j, amount := range []int{2, 2, 1, 4, 2, 3} {
				switch j {
				case 4:
					d.advance(9)
				case 5:
					d.advance(1)
				}
				events = nil
				reply := "commands.damage.invulnerable"
				var expected []string
				delta := "00"
				vx := "0.0d"
				if tc.push {
					delta = "c1cc7ffefffe"
					vx = "0.4000000059604645d"
					if j == 5 {
						delta = "29337ffeffff"
						vx = "0.6000000089406967d"
					}
				}
				switch j {
				case 0, 5:
					reply = "commands.damage.success"
					expected = []string{fmt.Sprintf("19 %x", damage.Bytes()), "hurt"}
					if tc.push {
						expected = append(expected, "65 "+delta)
					}
					hp := "63 090341000000ff"
					if j == 5 {
						hp = "63 090340400000ff"
					}
					expected = append(expected, hp)
					if tc.source != "drown" {
						expected = append(expected, "65 "+delta)
					}
				case 3:
					reply = "commands.damage.success"
					expected = []string{"63 090340c00000ff"}
				}
				relReplies(t, d, fmt.Sprintf("damage %s %d minecraft:%s", sel, amount, tc.source), reply)
				d.waitPlayerFrames(clock, 3)
				relData(t, d, "data get entity "+sel+" Health", []string{"8.0f", "8.0f", "8.0f", "6.0f", "6.0f", "3.0f"}[j])
				relData(t, d, "data get entity "+sel+" Motion", "["+vx+", 0.0d, 0.0d]")
				if !slices.Equal(events, expected) {
					t.Errorf("%s phase %d got %q want %q", tc.source, j, events, expected)
				}
			}
			d.observe = nil
			relReplies(t, d, "kill "+sel, "commands.kill.success.single")
			d.advance(22)
		}
	})
}
