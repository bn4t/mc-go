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

// Capture both the private action and the public profile change. Pair
// both bodies before checking reach and invisibility on the observer.
func TestChangeGameModeAudienceParity(t *testing.T) {
	withWaypointPair(t, func(t *testing.T, w *waypointPair) {
		const buddy = "WayBuddy"
		const self = "commands.gamemode.success.self"
		const other = "commands.gamemode.success.other"
		const changed = "gameMode.changed"
		players := [2]*conformance.PlayClient{w.peer, w.buddy}
		names := [2]string{locatorBase, buddy}
		for i, p := range players {
			if err := p.Move(2.5+6*float64(i), -60, 8.5, 0, 0, true); err != nil {
				t.Fatal(err)
			}
			w.command("attribute "+names[i]+" minecraft:gravity base set 0", "commands.attribute.base_value.set.success")
		}
		w.extra = []int32{server.IDPlayAbilitiesCB, server.IDPlayPlayerInfoUpdate, server.IDPlayGameEvent, server.IDPlayUpdateAttributes, server.IDPlayEntityMetadata, server.IDPlayRemoveEntity, 0x8a}
		var events [2][]string
		var target int
		block, entity := [2]float64{4.5, 4.5}, [2]float64{3, 3}
		var active, far, unpaired bool
		see := func(i int, f conformance.Packet) {
			if !active {
				if far && i == 1 && f.ID == server.IDPlayRemoveEntity {
					r := protocol.NewPacketReader(f.Data)
					n, err := r.VarInt()
					if err != nil || n <= 0 || int(n) > r.Remaining() {
						t.Fatal("bad removal")
					}
					for range n {
						id, err := r.VarInt()
						if err != nil {
							t.Fatal(err)
						}
						if id == players[0].EntityID {
							unpaired = true
						}
					}
					if r.Remaining() != 0 {
						t.Fatal("trailing removal data")
					}
				}
				return
			}
			add := func(value string) { events[i] = append(events[i], value) }
			switch f.ID {
			case server.IDPlayPlayerInfoUpdate:
				// A slow run can cross the periodic list-wide latency update.
				// Validate it separately. Any other action mix stays in the trace.
				if action, rows := readTabListRows(t, protocol.Packet{ID: f.ID, Data: f.Data}); action == tabListUpdateLatency {
					if len(rows) != len(names) {
						t.Fatalf("unexpected latency batch %+v", rows)
					}
					for n, row := range rows {
						if row.uuid != server.OfflineUUID(names[n]) || row.latency < 0 {
							t.Fatalf("invalid latency row %d: %+v", n, row)
						}
					}
					return
				}
				fallthrough
			case server.IDPlayAbilitiesCB, server.IDPlayGameEvent, 0x8a:
				add(fmt.Sprintf("%02x:%x", f.ID, f.Data))
			case server.IDPlayEntityMetadata, server.IDPlayUpdateAttributes:
				r := protocol.NewPacketReader(f.Data)
				id, err := r.VarInt()
				if err != nil {
					t.Fatal(err)
				}
				if id != players[0].EntityID && id != players[1].EntityID {
					return
				}
				if id != players[target].EntityID {
					t.Fatalf("packet %#x for %d, want %d", f.ID, id, players[target].EntityID)
				}
				if f.ID == server.IDPlayEntityMetadata {
					add(fmt.Sprintf("%02x:%x", f.ID, f.Data))
					return
				}
				attrs := parseModeAttrs(t, f.Data)
				slices.SortFunc(attrs, func(a, b modeAttr) int { return int(a.id - b.id) })
				plain := []modeAttr{{id: 8, base: block[target]}, {id: 13, base: entity[target]}}
				creative := []modeAttr{{8, block[target], []modeMod{{"minecraft:creative_mode_block_range", .5, 0}}}, {13, entity[target], []modeMod{{"minecraft:creative_mode_entity_range", 2, 0}}}}
				switch {
				case equalAttrs(attrs, plain):
					add("normal reach")
				case equalAttrs(attrs, creative):
					add("creative reach")
				default:
					t.Fatalf("unexpected reach %+v", attrs)
				}
			case server.IDPlaySystemChatCB:
				switch key := chatKey(f.Data); key {
				case self, other, changed, "chat.type.admin":
					add(key)
				}
			}
		}
		w.observe = func(f conformance.Packet) { see(0, f) }
		flush := func() {
			w.waitPlayerFrames("locTime", 4)
			for _, f := range capturePlayCommand(t, w.buddy, "help", w.extra...) {
				see(1, f)
			}
			w.now()
		}
		flush()
		modes := [2]int32{}
		type request struct {
			target  int
			input   int32
			command string
		}
		run := func(quiet bool, requests []request) {
			t.Helper()
			for step, tc := range requests {
				active = true
				target = tc.target
				events = [2][]string{}
				old := modes[target]
				mode := tc.input
				if mode < 0 || mode > 3 {
					mode = 0
				}
				if tc.command == "" {
					var b protocol.Buffer
					b.VarInt(tc.input)
					sendChatWirePacket(t, players[target], server.IDPlayChangeGameModeSB, b.Bytes())
					if target == 1 {
						mode = old
					} // Only the issuer is an operator.
				} else if quiet {
					// Suppress the two feedback messages but still require both
					// streams through the confirmation that feedback is on again.
					for _, cmd := range []string{"gamerule minecraft:send_command_feedback false", "gamemode " + tc.command} {
						if err := w.peer.Command(cmd); err != nil {
							t.Fatal(err)
						}
					}
					w.command("gamerule minecraft:send_command_feedback true", "commands.gamerule.set")
				} else {
					w.command("gamemode "+tc.command, "")
				}
				flush()
				var want [2][]string
				if mode != old {
					ab := []string{"40:003d4ccccd3dcccccd", "40:0d3d4ccccd3dcccccd", "40:003d4ccccd3dcccccd", "40:073d4ccccd3dcccccd"}[mode]
					var info protocol.Buffer
					info.Byte(4)
					info.VarInt(1)
					info.UUID(server.OfflineUUID(names[target]))
					info.VarInt(mode)
					roster := fmt.Sprintf("46:%x", info.Bytes())
					var update protocol.Buffer
					update.Byte(3)
					update.Float(float32(mode))
					response := self
					want[1-target] = []string{roster}
					if target == 1 {
						response = changed
						if !quiet {
							want[0] = append(want[0], other)
						}
					}
					want[target] = []string{ab, roster, fmt.Sprintf("26:%x", update.Bytes()), ab}
					if !quiet {
						want[target] = append(want[target], response)
					}
					for i := range want {
						if far && i != target {
							continue
						}
						if old == 3 || mode == 3 {
							var flags protocol.Buffer
							flags.VarInt(players[target].EntityID)
							flags.Byte(0)
							flags.VarInt(0)
							if mode == 3 {
								flags.Byte(0x20)
							} else {
								flags.Byte(0)
							}
							flags.Byte(0xff)
							want[i] = append(want[i], fmt.Sprintf("63:%x", flags.Bytes()))
						}
						if old == 1 || mode == 1 {
							reach := "normal reach"
							if mode == 1 {
								reach = "creative reach"
							}
							want[i] = append(want[i], reach)
						}
					}
				}
				for i := range want {
					if !slices.Equal(events[i], want[i]) {
						t.Fatalf("step %d %+v on %s got %v, want %v", step, tc, names[i], events[i], want[i])
					}
				}
				modes[target] = mode
			}
		}
		run(false, []request{
			{1, 1, ""}, {0, 0, ""}, {0, 2, ""}, {0, 2, ""}, {0, 1, ""}, {0, 3, ""}, {0, 3, ""}, {0, 0, ""}, {0, 4, ""},
			{0, 1, ""}, {0, -1, ""}, {0, 1, ""}, {0, 128, ""}, {0, 1, ""}, {0, 4, ""},
			{0, 2, "adventure @s"}, {0, 0, "survival @s"}, {0, 1, "creative @s"}, {0, 3, "spectator @s"}, {0, 0, "survival @s"},
			{1, 3, "spectator WayBuddy"}, {1, 0, "survival WayBuddy"}, {1, 1, "creative WayBuddy"}, {1, 2, "adventure WayBuddy"}, {1, 0, "survival WayBuddy"}, {1, 3, ""},
			{0, 3, ""}, {0, 1, ""}, {0, 0, ""},
		})
		run(true, []request{{1, 1, "creative WayBuddy"}, {0, 1, "creative @s"}, {1, 3, "spectator WayBuddy"}})
		run(false, []request{{1, 0, "survival WayBuddy"}, {0, 0, ""}})

		// Reapply the creative modifiers over distinct bases on each player.
		active = false
		block, entity = [2]float64{6, 7}, [2]float64{7.25, 5.25}
		for i, name := range names {
			for _, attr := range []struct {
				key  string
				base float64
			}{{"block", block[i]}, {"entity", entity[i]}} {
				w.command(fmt.Sprintf("attribute %s minecraft:%s_interaction_range base set %g", name, attr.key, attr.base), "commands.attribute.base_value.set.success")
			}
		}
		flush()
		run(false, []request{{1, 1, "creative WayBuddy"}, {1, 0, "survival WayBuddy"}, {0, 1, ""}, {0, 2, ""}, {0, 0, ""}})
		active = false
		far = true
		w.command("tp WayBuddy 128.5 -60 8.5", "commands.teleport.success.location.single")
		flush()
		if !unpaired {
			t.Fatal("distant observer still paired with the issuer")
		}
		run(false, []request{{0, 1, ""}, {0, 3, ""}, {0, 0, ""}})
	})
}
