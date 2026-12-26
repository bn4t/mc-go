//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestGlideFlagWireParity(t *testing.T) {
	const actor, near, far = "SkyPilot", "SkyMate", "SkyBase"
	tg := requireBlackboxFiles(t, map[string]string{"command-spam-threshold-seconds": "0", "view-distance": "3", "simulation-distance": "3"}, map[string]string{"ops.json": opsJSONFor(actor, near, far)}, func(s *server.Server) { s.ViewDistance = 3 })
	defer tg.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 100*time.Second)
			defer cancel()
			a := joinBoatViewer(t, ctx, target.addr, actor, 8.5)
			movingBorderReply(t, a.command("tick freeze"), "commands.tick.status.frozen")
			w := joinBoatViewer(t, ctx, target.addr, near, 10.5)
			x := joinBoatViewer(t, ctx, target.addr, far, 148.5)
			movingBorderReply(t, a.command("gamemode survival"), "commands.gamemode.success.self")
			a.command("fill 4 -61 -4 14 -61 4 stone")
			movingBorderReply(t, a.command("tp @s 8.5 -51 0.5 90 0"), "commands.teleport.success.location.single")
			enableInventoryClock(a)
			movingBorderReply(t, a.command("scoreboard objectives setdisplay sidebar ShopClock"), "commands.scoreboard.objectives.display.set")
			peers := []*entityReachProbe{a, w, x}
			var frame [3]int32
			var events [3][]string
			var revision int32
			var watchingWear bool
			observe := func(i int) func(conformance.Packet) {
				return func(q conformance.Packet) {
					r := protocol.NewPacketReader(q.Data)
					switch q.ID {
					case server.IDPlayUpdateScore:
						n, _ := r.String()
						k, _ := r.String()
						v, _ := r.VarInt()
						if n == actor && k == "ShopClock" {
							if frame[i] != 0 && v != frame[i]+1 {
								t.Fatalf("viewer %d score %d after %d", i, v, frame[i])
							}
							frame[i] = v
						}
					case server.IDPlayContainerSlot:
						if i == 0 {
							window, e := r.VarInt()
							state, err := r.VarInt()
							if e != nil || err != nil || window != 0 {
								t.Fatalf("slot update %x", q.Data)
							}
							revision = state
							if watchingWear {
								events[i] = append(events[i], fmt.Sprintf("%d:%02x/%x", frame[i], q.ID, q.Data))
							}
						}
					case server.IDPlayEntityMetadata, server.IDPlaySetEquipment:
						id, _ := r.VarInt()
						if id == a.client.EntityID {
							raw, _ := r.Read(r.Remaining())
							events[i] = append(events[i], fmt.Sprintf("%d:%02x/%x", frame[i], q.ID, raw))
						}
					}
				}
			}
			settle := func() {
				waitInventoryFrames(a, observe(0))
				waitInventoryFrames(a, observe(0))
				for i, p := range peers {
					p.query(p.client.EntityID, observe(i))
				}
			}
			settle()
			events = [3][]string{}

			const (
				pressShift   int32 = -1
				releaseShift int32 = -2
				sprint       int32 = 1
				walk         int32 = 2
				glide        int32 = 6
			)
			send := func(action int32) {
				if action == pressShift || action == releaseShift {
					var keys byte
					if action == pressShift {
						keys = 0x20
					}
					sendChatWirePacket(t, a.client, server.IDPlayPlayerInputSB, []byte{keys})
					return
				}
				// The command acts on its sender even when it names another player.
				var b protocol.Buffer
				b.VarInt(w.client.EntityID)
				b.VarInt(action)
				b.VarInt(-18)
				sendChatWirePacket(t, a.client, server.IDPlayPlayerCommandSB, b.Bytes())
			}
			var previous byte
			active := func(flags byte) int8 { return int8(flags >> 7) }
			check := func(label string, flags byte, actions ...int32) {
				t.Helper()
				for attempt := 0; attempt < 5; attempt++ {
					first := a.requestQuery(a.client.EntityID)
					for _, act := range actions {
						send(act)
					}
					last := a.requestQuery(a.client.EntityID)
					before := a.queryReply(first, observe(0))
					start := frame[0]
					after := a.queryReply(last, observe(0))
					end, early := frame[0], len(events[0])
					settle()
					if start != end {
						// Retry only split inputs. Restore the full starting state and
						// wait out the pose change before bracketing the next burst.
						if previous&8 != 0 {
							send(sprint)
						} else {
							send(walk)
						}
						if previous&2 != 0 {
							send(pressShift)
						} else {
							send(releaseShift)
						}
						if after["FallFlying"] != active(previous) {
							send(glide)
						}
						settle()
						events = [3][]string{}
						continue
					}
					if before["OnGround"] != int8(0) || before["FallFlying"] != active(previous) || after["FallFlying"] != active(flags) {
						t.Fatalf("%s ground %v glide %v/%v, want airborne %d/%d", label, before["OnGround"], before["FallFlying"], after["FallFlying"], active(previous), active(flags))
					}
					want := []string{fmt.Sprintf("%d:63/0000%02xff", start, flags)}
					if active(previous) != active(flags) {
						want = append(want, fmt.Sprintf("%d:63/0614%02xff", start+1, active(flags)))
					}
					if early != 0 {
						t.Errorf("%s got %d updates before the action receipt", label, early)
					}
					for i, v := range events {
						if frame[i] < start+2 {
							t.Fatalf("%s viewer %d only reached score %d after %d", label, i, frame[i], start)
						}
						expected := want
						if i == 2 {
							expected = nil
						}
						if !slices.Equal(v, expected) {
							t.Errorf("%s viewer %d updates %v, want %v", label, i, v, expected)
						}
					}
					events = [3][]string{}
					previous = flags
					return
				}
				t.Fatalf("%s never fit within one player frame", label)
			}
			command := func(cmd, key string) {
				t.Helper()
				var replies []conformance.Packet
				if err := a.client.Command(cmd); err != nil {
					t.Fatal(err)
				}
				a.serial++
				if err := compactSaveFence(a.ctx, a.client, fmt.Sprintf("flight-command-%d", a.serial), func(q conformance.Packet) {
					observe(0)(q)
					if q.ID == server.IDPlaySystemChatCB {
						replies = append(replies, q)
					}
				}); err != nil {
					t.Fatal(err)
				}
				movingBorderReply(t, replies, key)
				settle()
				events = [3][]string{}
			}
			put := func(slot, item string) {
				t.Helper()
				command("item replace entity @s "+slot+" with "+item, "commands.item.entity.set.success.single")
			}
			equip := func(item string) { t.Helper(); put("armor.chest", item) }
			check("empty", 0, glide)
			equip("elytra")
			check("start", 0x80, glide)
			check("stop", 0, glide)
			check("tap", 0, glide, glide)
			check("sprint on", 0x88, sprint, glide)
			check("sprint off", 0, walk, glide)
			check("multi", 0, sprint, glide, walk, glide)
			check("shift on", 0x82, pressShift, glide)
			check("shift off", 0, releaseShift, glide)
			check("triple", 0x80, glide, glide, glide)
			check("end", 0, glide)
			equip("elytra[damage=431]")
			check("spent", 0, glide)

			// Time the owner and tracker changes relative to their own first
			// flag update. Keep both streams open past the final assertion.
			wear := func(slot, item, key, cell, equipment string, damage int32, exhausted bool) {
				t.Helper()
				put(slot, item)
				before := revision
				watchingWear = true
				first := a.requestQuery(a.client.EntityID)
				send(glide)
				last := a.requestQuery(a.client.EntityID)
				pre := a.queryReply(first, observe(0))
				left := frame[0]
				now := a.queryReply(last, observe(0))
				right := frame[0]
				if pre["FallFlying"] != int8(0) || now["FallFlying"] != int8(1) || len(events[0]) != 0 {
					t.Fatalf("%s start %v/%v early %v", item, pre["FallFlying"], now["FallFlying"], events[0])
				}
				for i, p := range peers {
					for frame[i] < right+23 {
						q, err := p.client.ReadPacket(p.ctx)
						if err != nil {
							t.Fatal(err)
						}
						observe(i)(q)
					}
				}
				end := a.query(a.client.EntityID, observe(0))
				gear, _ := end["equipment"].(map[string]any)
				stack, _ := gear[key].(map[string]any)
				components, _ := stack["components"].(map[string]any)
				flying := int8(1)
				if exhausted {
					flying = 0
				}
				if end["FallFlying"] != flying || components["minecraft:damage"] != damage {
					t.Fatalf("%s glide %v damage %v, want %d/%d", item, end["FallFlying"], components["minecraft:damage"], flying, damage)
				}
				var start int32
				if len(events[0]) == 0 {
					t.Fatalf("%s no takeoff", item)
				}
				if _, err := fmt.Sscanf(events[0][0], "%d:", &start); err != nil || start < left || start > right {
					t.Fatalf("%s start %v outside %d..%d", item, events[0], left, right)
				}
				for i, got := range events {
					var want []string
					if i < 2 {
						want = []string{fmt.Sprintf("%d:63/000080ff", start), fmt.Sprintf("%d:63/061401ff", start+1)}
						if i == 0 && cell != "" {
							want = append(want, fmt.Sprintf("%d:14/00%02x%s", start+20, before+1, cell))
						}
						if i == 1 {
							want = append(want, fmt.Sprintf("%d:66/%s", start+20, equipment))
						}
						if exhausted {
							want = append(want, fmt.Sprintf("%d:63/000000061400ff", start+21))
						}
					}
					if !slices.Equal(got, want) {
						t.Errorf("%s viewer %d updates %v, want %v", item, i, got, want)
					}
				}
				watchingWear = false
				if !exhausted {
					send(glide)
				}
				put(slot, "air")
			}
			wear("armor.chest", "elytra[damage=430]", "chest", "000601fa06010003af03", "0401fa06010003af03", 431, true)
			wear("armor.chest", "iron_chestplate[glider={}]", "chest", "000601e3070200220301", "0401e3070200220301", 1, false)
			wear("saddle", `iron_sword[glider={},equippable={slot:"saddle"},damage=248]`, "saddle", "", "0701bf070300222007470000000101010000a40b03f901", 249, true)
			wear("weapon.offhand", `iron_sword[glider={},equippable={slot:"offhand"}]`, "offhand", "002d01bf070300222005470000000101010000a40b0301", "0101bf070300222005470000000101010000a40b0301", 1, false)

			command("gamemode creative", "commands.gamemode.success.self")
			equip("elytra")
			check("creative", 0x80, glide)
			first := a.requestQuery(a.client.EntityID)
			sendChatWirePacket(t, a.client, server.IDPlayPlayerAbilitiesSB, []byte{2})
			last := a.requestQuery(a.client.EntityID)
			pre := a.queryReply(first, observe(0))
			start := frame[0]
			now := a.queryReply(last, observe(0))
			finish := frame[0]
			abilities, _ := now["abilities"].(map[string]any)
			if pre["FallFlying"] != int8(1) || now["FallFlying"] != int8(1) || abilities["flying"] != int8(1) || len(events[0]) != 0 {
				t.Fatalf("ability switch glide %v/%v flying %v early %v", pre["FallFlying"], now["FallFlying"], abilities["flying"], events[0])
			}
			settle()
			end := a.query(a.client.EntityID, observe(0))
			if end["FallFlying"] != int8(0) || len(events[2]) != 0 || !slices.Equal(events[0], events[1]) || len(events[0]) != 1 {
				t.Fatalf("creative stop glide %v updates %v", end["FallFlying"], events)
			}
			if events[0][0] != fmt.Sprintf("%d:63/000000061400ff", finish+1) || finish < start {
				t.Fatalf("creative stop at %d..%d got %v", start, finish, events)
			}
			events = [3][]string{}
			previous = 0
			check("already flying", 0, glide)
		})
	}
}
