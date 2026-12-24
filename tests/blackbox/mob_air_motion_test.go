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

// A saved pig has both a precise launch velocity and an accumulated
// fall distance. Freeze the world between steps. Check each wire burst,
// including the reset of NoAI before the first step, against its state.
func TestMobAirMotionWireParity(t *testing.T) {
	runMobAirProbe(t, "AirPackets", func(p *mobAirProbe) {
		t, c := p.t, p.client
		movingBorderReply(t, p.command("scoreboard objectives add FlightTime minecraft.custom:minecraft.play_time"), "commands.scoreboard.objectives.add.success")
		movingBorderReply(t, p.command("scoreboard objectives setdisplay sidebar FlightTime"), "commands.scoreboard.objectives.display.set")
		ids := server.LatestVersion().IDs
		var frame, eid int32
		var events []string
		record := func(id int32, body []byte) { events = append(events, fmt.Sprintf("%02x %x", id, body)) }
		check := func(label string, want ...string) {
			t.Helper()
			if !slices.Equal(events, want) {
				t.Errorf("%s at world step %d frame %d: got %v, want %v", label, p.tick, frame, events, want)
			}
			events = nil
		}
		observe := func(q conformance.Packet) {
			r := protocol.NewPacketReader(q.Data)
			switch q.ID {
			case server.IDPlayUpdateScore:
				n, a := r.String()
				obj, b := r.String()
				v, d := r.VarInt()
				if a != nil || b != nil || d != nil {
					t.Fatalf("invalid owner score %x", q.Data)
				}
				if n == c.Username() && obj == "FlightTime" {
					if frame != 0 && v != frame+1 {
						t.Fatalf("owner score jumped from %d to %d", frame, v)
					}
					frame = v
				}
			case server.IDPlaySpawnEntity:
				sp, ok := dfDecodeSpawn(q.Data)
				if !ok || sp.typ != mustEType(t, "pig") {
					return
				}
				if eid != 0 {
					t.Fatal("duplicate pig spawn")
				}
				eid = sp.eid
				_, a := r.VarInt()
				_, b := r.UUID()
				if a != nil || b != nil {
					t.Fatalf("bad spawn %x", q.Data)
				}
				record(q.ID, q.Data[len(q.Data)-r.Remaining():])
			case ids.PlayLevelParticles:
				record(q.ID, q.Data)
			case server.IDPlayDamageEvent, server.IDPlayEntityMetadata, server.IDPlayEntityMotion, server.IDPlayEntityTeleportCB, ids.PlayMoveEntityPos, ids.PlayMoveEntityPosRot, ids.PlayMoveEntityRot, ids.PlayRotateHead:
				id, e := r.VarInt()
				if e != nil {
					t.Fatalf("bad entity packet %x", q.Data)
				}
				if id == eid {
					record(q.ID, q.Data[len(q.Data)-r.Remaining():])
				}
			}
		}
		wait := func(n int32) {
			end := frame + n
			waitNoteUsePacket(t, p.ctx, c, "tracked player frames", func(q conformance.Packet) bool { observe(q); return frame >= end })
		}
		wait(2)
		notePowerCommand(t, p.ctx, c, "summon pig 8.5 -57.68838879282739 12.5 {Tags:[\"flyingpig\"],Motion:[0d,-0.9054323524772837d,0d],fall_distance:5.688388764858246d,Silent:1b,NoAI:1b,PersistenceRequired:1b}", "commands.summon.success", "spawn-pig", observe)
		wait(6)
		if eid == 0 {
			t.Fatal("no pig")
		}
		const initial = "63 0408010903412000000f0001ff"
		check("pairing", "01 644021000000000000c04cd81d1fbc10334029000000000000f9ff7ffe183500000000", initial, "35 00000000000000", initial)
		notePowerCommand(t, p.ctx, c, "data remove entity @e[tag=flyingpig,limit=1] NoAI", "commands.data.entity.modified", "active-pig", observe)
		wait(5)
		check("unfreeze AI", "63 0f0000ff")
		const resting = -.0784000015258789
		for _, step := range []struct {
			label   string
			y, vy   float64
			hp      float32
			packets []string
		}{
			{"descent", -58.59382114530467, -.9657237242233685, 10, []string{"65 f9ff7ffe08c9", "35 0000f184000000"}},
			{"approach", -59.55954486952804, -1.0248092696844984, 10, []string{"65 faff7ffe7cd1", "35 0000f08c000000"}},
			{"impact", -60, resting, 5, []string{
				"2f 00004021000000000000c04e00000000000040290000000000000000000000000000000000003e19999a000000460109",
				"19 0a000000",
				"65 f9ff7ffeebed",
				"23 4021000000000000c04e00000000000040290000000000000000000000000000bfb41205c28f5c290000000000000000000000000000000001",
				"63 090340a00000ff",
				"65 f9ff7ffeebed",
			}},
			{"rest", -60, resting, 5, nil},
		} {
			p.stepWatching(1, observe)
			wait(5)
			tag := p.query(eid, observe)
			check(step.label, step.packets...)
			y, vy := entityVectorBB(t, tag, "Pos")[1], entityVectorBB(t, tag, "Motion")[1]
			if y != step.y || vy != step.vy || tag["Health"] != step.hp {
				t.Errorf("%s y %g vy %g health %v", step.label, y, vy, tag["Health"])
			}
		}
	})
}
