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

// The instrument starts a timer even without a use_cooldown component.
// Capture completion and replacement on the same play_time timeline.
func TestUseCooldownHornParity(t *testing.T) {
	const owner, objective = "HornTimer", "HornTicks"
	runMobAirProbe(t, owner, func(p *mobAirProbe) {
		t, c := p.t, p.client
		movingBorderReply(t, p.command("scoreboard objectives add "+objective+" minecraft.custom:minecraft.play_time"), "commands.scoreboard.objectives.add.success")
		movingBorderReply(t, p.command("scoreboard objectives setdisplay sidebar "+objective), "commands.scoreboard.objectives.display.set")
		var frame, seq int32
		type event struct {
			at    int32
			what  string
			value int32
		}
		for _, tc := range []struct {
			group, slot string
			seconds     float32
			ticks, hand int32
			release     bool
		}{
			{"cue:short", "01e70a01001a3ecccccd01096375653a73686f7274", .4, 8, 0, false},
			{"minecraft:goat_horn", "01e70a0000", 0, 0, 0, false},
			{"cue:cancel", "01e70a01001a3f000000010a6375653a63616e63656c", .5, 10, 0, true},
			{"cue:off", "01e70a01001a3f19999a01076375653a6f6666", .6, 12, 1, false},
		} {
			seq++
			var events []event
			var start, clear int32
			installed, acked := false, false
			record := func(what string, value int32) {
				if start == 0 || !installed {
					t.Fatalf("%s: %s before use at %d", tc.group, what, frame)
				}
				events = append(events, event{frame - start, what, value})
			}
			observe := func(q conformance.Packet) {
				r := protocol.NewPacketReader(q.Data)
				switch q.ID {
				case server.IDPlayUpdateScore:
					n, a := r.String()
					obj, b := r.String()
					v, d := r.VarInt()
					if a != nil || b != nil || d != nil {
						t.Fatalf("invalid score %x", q.Data)
					}
					if n == owner && obj == objective {
						if frame != 0 && v != frame+1 {
							t.Fatalf("play time jumped %d to %d", frame, v)
						}
						frame = v
					}
				case server.IDPlayContainerSlot:
					window, a := r.VarInt()
					_, b := r.VarInt()
					slot, d := r.Short()
					if a != nil || b != nil || d != nil || window != 0 {
						t.Fatalf("horn window %x", q.Data)
					}
					if slot == int16(36+9*tc.hand) {
						if installed || fmt.Sprintf("%x", q.Data[len(q.Data)-r.Remaining():]) != tc.slot {
							t.Fatalf("%s slot %x", tc.group, q.Data)
						}
						installed = true
					}
				case server.LatestVersion().IDs.PlayCooldown:
					key, a := r.String()
					ticks, b := r.VarInt()
					if a != nil || b != nil || key != tc.group || r.Remaining() != 0 {
						t.Fatalf("%s cooldown %x", tc.group, q.Data)
					}
					if start == 0 {
						start = frame
					}
					record("timer", ticks)
				case server.IDPlayEntityMetadata:
					id, a := r.VarInt()
					idx, b := r.Byte()
					if a != nil || b != nil {
						t.Fatalf("metadata %x", q.Data)
					}
					if id != c.EntityID || idx != 8 {
						return
					}
					typ, d := r.Byte()
					flags, e := r.Byte()
					end, f := r.Byte()
					if d != nil || e != nil || f != nil || typ != 0 || end != 255 || r.Remaining() != 0 {
						t.Fatalf("use flags %x", q.Data)
					}
					if flags&1 == 0 {
						clear = frame - start
					}
					record("flags", int32(flags))
				case server.IDPlayEntityEvent:
					id, a := r.Int()
					status, b := r.Byte()
					if a != nil || b != nil || r.Remaining() != 0 {
						t.Fatalf("entity event %x", q.Data)
					}
					if id == c.EntityID && status == 9 {
						record("finish", 9)
					}
				case server.IDPlayBlockChangedAck:
					n, err := r.VarInt()
					if err != nil || r.Remaining() != 0 || n != seq || acked {
						t.Fatalf("ack %x, expected %d", q.Data, seq)
					}
					record("ack", n)
					acked = true
				}
			}
			wait := func(label string, done func() bool) {
				t.Helper()
				if !done() {
					waitNoteUsePacket(t, p.ctx, c, label, func(q conformance.Packet) bool { observe(q); return done() })
				}
			}
			hand := "mainhand"
			if tc.hand == 1 {
				hand = "offhand"
			}
			horn := "goat_horn"
			if tc.seconds != 0 {
				horn += fmt.Sprintf("[use_cooldown={seconds:%gf,cooldown_group:'%s'}]", tc.seconds, tc.group)
			}
			notePowerCommand(t, p.ctx, c, "item replace entity @s weapon."+hand+" with "+horn, "commands.item.entity.set.success.single", fmt.Sprintf("horn-%d", seq), observe)
			wait("installed horn", func() bool { return installed && frame > 1 })
			var b protocol.Buffer
			b.VarInt(tc.hand)
			b.VarInt(seq)
			b.Float(180)
			b.Float(-70)
			sendChatWirePacket(t, c, server.IDPlayUseItemSB, b.Bytes())
			wait("horn ack", func() bool { return acked })
			flags := tc.hand * 2
			want := []event{{0, "timer", 140}, {0, "flags", flags + 1}, {0, "ack", seq}}
			if tc.release {
				wait("held horn", func() bool { return frame >= start+4 })
				var a protocol.Buffer
				a.VarInt(5)
				a.Position(0, 0, 0)
				a.Byte(0)
				a.VarInt(0)
				sendChatWirePacket(t, c, server.IDPlayPlayerActionSB, a.Bytes())
				wait("released horn", func() bool { return clear > 0 || frame >= start+139 })
				if clear < 4 || clear >= 139 {
					t.Fatalf("release at %d", clear)
				}
				want = append(want, event{clear, "flags", flags}, event{139, "timer", 0})
			} else {
				want = append(want, event{139, "finish", 9}, event{139, "timer", tc.ticks}, event{140, "flags", flags})
				if tc.ticks > 0 {
					want = append(want, event{138 + tc.ticks, "timer", 0})
				}
			}
			wait("horn expiry", func() bool { return frame >= start+154 })
			p.query(c.EntityID, observe)
			if !slices.Equal(events, want) {
				t.Fatalf("%s events %v want %v", tc.group, events, want)
			}
			t.Logf("%s start %d events %v", tc.group, start, events)
		}
	})
}
