//go:build blackbox

package blackbox

import (
	"bytes"
	"fmt"
	"slices"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Measure the rider's effect stream from the mount and dismount replies.
// Even with a frozen world the player's remaining effect time changes.
func TestNautilusBreathWireParity(t *testing.T) {
	runMobAirProbe(t, "JetTest", func(p *mobAirProbe) {
		t, c := p.t, p.client
		p.command("gamemode survival")
		p.command("difficulty normal")
		enableInventoryClock(p.entityReachProbe)
		p.command("fill 5 -61 -4 14 -61 4 stone")
		p.command("tp @s 8.5 -60 0.5 90 0")
		movingBorderReply(t, p.command("scoreboard objectives setdisplay sidebar ShopClock"), "commands.scoreboard.objectives.display.set")
		for i, kind := range []string{"nautilus", "zombie_nautilus", "nautilus", "zombie_nautilus", "nautilus", "horse", "nautilus"} {
			mod := int64(1)
			if i >= 5 {
				mod = 0
			}
			if delta := int((40 + mod - (p.start+int64(p.tick))%40) % 40); delta > 0 {
				p.at(p.tick + delta)
			}
			p.command("effect clear @s")
			tag := fmt.Sprintf("seat%d", i)
			target := "@e[tag=" + tag + ",limit=1]"
			extra := ""
			switch i {
			case 1:
				extra = ",Age:-360"
			case 2, 3:
				extra = `,Owner:[I;1,2,3,4],equipment:{saddle:{id:"minecraft:saddle",count:1}}`
			}
			if i == 3 {
				p.command("effect give @s minecraft:breath_of_the_nautilus 2 1 true")
			}
			if i == 4 {
				p.command("effect give @s minecraft:breath_of_the_nautilus 2")
			}
			cmd := fmt.Sprintf("summon %s 10.5 -60 0.5 {Tags:[%q],NoAI:1b,NoGravity:1b,Silent:1b,PersistenceRequired:1b%s}", kind, tag, extra)
			if err := c.Command(cmd); err != nil {
				t.Fatal(err)
			}
			id := waitEntityAtBB(t, c, kind, 10.5, -60, .5)
			p.query(id, nil)
			type event struct {
				frame  int32
				action string
			}
			var got []event
			var mounted, dismounted bool
			var seatedAt, exitAt int32
			var frame int32
			watch := func(q conformance.Packet) bool {
				r := protocol.NewPacketReader(q.Data)
				switch q.ID {
				case server.IDPlayUpdateScore:
					who, a := r.String()
					obj, b := r.String()
					n, d := r.VarInt()
					if a != nil || b != nil || d != nil {
						t.Fatal("invalid clock packet")
					}
					if who == c.Username() && obj == "ShopClock" {
						if frame != 0 && frame+1 != n {
							t.Fatalf("gap %d to %d", frame, n)
						}
						frame = n
					}
				case server.IDPlaySystemChatCB:
					switch chatKey(q.Data) {
					case "commands.ride.mount.success":
						mounted = true
						seatedAt = frame
					case "commands.ride.dismount.success":
						dismounted = true
						exitAt = frame
					}
				case server.IDPlayUpdateMobEffect, server.IDPlayRemoveMobEffect:
					who, e := r.VarInt()
					if e != nil {
						t.Fatal(e)
					}
					if who != c.EntityID {
						return false
					}
					data, _ := r.Read(r.Remaining())
					var action string
					switch {
					case q.ID == server.IDPlayRemoveMobEffect && bytes.Equal(data, []byte{39}):
						action = "remove"
					case q.ID == server.IDPlayUpdateMobEffect && bytes.Equal(data, []byte{39, 0, 60, 15}):
						action = "add"
					case q.ID == server.IDPlayUpdateMobEffect && bytes.Equal(data, []byte{39, 0, 60, 7}):
						action = "refresh"
					default:
						t.Fatalf("unexpected effect %x %x", q.ID, q.Data)
					}
					got = append(got, event{frame, action})
				}
				return frame > 0
			}
			waitNoteUsePacket(t, p.ctx, c, "initial frame", watch)
			if err := c.Command("ride @s mount " + target); err != nil {
				t.Fatal(err)
			}
			hold := int32(69)
			if i == 2 || i == 5 || i == 6 {
				hold = 9
			}
			waitNoteUsePacket(t, p.ctx, c, "seated", func(q conformance.Packet) bool { watch(q); return mounted && frame >= seatedAt+hold })
			if err := c.Command("ride @s dismount"); err != nil {
				t.Fatal(err)
			}
			settle := int32(5)
			if i == 2 || i == 6 {
				settle = 66
			}
			waitNoteUsePacket(t, p.ctx, c, "unseated", func(q conformance.Packet) bool { watch(q); return dismounted && frame >= exitAt+settle })
			t.Logf("case %d (%s) mounted from %d to %d, world age %d", i, kind, seatedAt, exitAt, p.start+int64(p.tick))
			if len(got) > 0 {
				base := got[0].frame
				if i != 3 && i != 4 && base != seatedAt {
					t.Errorf("first grant at %d, mount receipt at %d", base, seatedAt)
				}
				for j := range got {
					got[j].frame -= base
				}
			}
			var want []event
			switch i {
			case 0, 1:
				want = []event{{0, "add"}, {59, "remove"}, {60, "add"}}
			case 2:
				want = []event{{0, "add"}, {59, "remove"}}
			case 3, 4:
				want = []event{{0, "remove"}, {1, "add"}}
			case 5: // Horse control.
			case 6:
				// Game time is exactly divisible by 40 for this ride. The
				// refresh occurs on every player tick until dismount.
				if int32(len(got)) != exitAt-seatedAt+1 {
					t.Errorf("refresh count for %d frames: %v", exitAt-seatedAt, got)
				}
				want = append(want, event{0, "add"})
				for j := 1; j < len(got)-1; j++ {
					want = append(want, event{int32(j), "refresh"})
				}
				want = append(want, event{int32(len(want)-1) + 59, "remove"})
			}
			if !slices.Equal(got, want) {
				t.Errorf("%d %s: %v, want %v", i, kind, got, want)
			}
			p.command("tp @s 8.5 -60 0.5 90 0")
			p.command("tp " + target + " 35 -58 14")
		}
	})
}
