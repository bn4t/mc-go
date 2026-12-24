//go:build blackbox

package blackbox

import (
	"fmt"
	"math"
	"slices"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestLlamaCaravanParity(t *testing.T) {
	var lengths []float64
	runMobAirProbe(t, "CaravanOwner", func(p *mobAirProbe) {
		t, c := p.t, p.client
		// Stay within tracking range of the head at both ends of the teleport.
		movingBorderReply(t, p.command("tp @s 14.5 -60 14.5 180 0"), "commands.teleport.success.location.single")
		if err := c.Move(14.5, -60, 14.5, 180, 0, true); err != nil {
			t.Fatal(err)
		}
		noteUseCondition(t, p.movingBorderDriver, "if entity @s[x=14.5,y=-60,z=14.5,distance=..0.001]")
		movingBorderReply(t, p.command("scoreboard objectives add LinkTime minecraft.custom:minecraft.play_time"), "commands.scoreboard.objectives.add.success")
		movingBorderReply(t, p.command("scoreboard objectives setdisplay sidebar LinkTime"), "commands.scoreboard.objectives.display.set")
		var frame int32
		type point struct{ x, z float64 }
		distance := func(a, b point) float64 { return math.Hypot(a.x-b.x, a.z-b.z) }
		loc := map[int32]point{}
		travel := map[int32]float64{}
		absolute := map[int32]int{}
		ids := server.LatestVersion().IDs
		observe := func(q conformance.Packet) {
			if q.ID == server.IDPlayUpdateScore {
				r := protocol.NewPacketReader(q.Data)
				who, a := r.String()
				obj, b := r.String()
				score, d := r.VarInt()
				if a != nil || b != nil || d != nil {
					t.Fatalf("invalid score %x", q.Data)
				}
				if who == c.Username() && obj == "LinkTime" {
					frame = score
				}
				return
			}
			if q.ID == server.IDPlayRemoveEntity {
				r := protocol.NewPacketReader(q.Data)
				n, err := r.VarInt()
				if err != nil || n < 0 || int(n) > r.Remaining() {
					t.Fatal("invalid removal")
				}
				for range n {
					id, err := r.VarInt()
					if err != nil {
						t.Fatal(err)
					}
					if _, ok := loc[id]; ok {
						t.Fatalf("lost sight of llama %d during tick interval ending at %d", id, p.tick)
					}
				}
			}
			if q.ID != ids.PlayMoveEntityPos && q.ID != ids.PlayMoveEntityPosRot && q.ID != server.IDPlayEntityTeleportCB && q.ID != ids.PlayTeleportEntity {
				return
			}
			r := protocol.NewPacketReader(q.Data)
			id, err := r.VarInt()
			if err != nil {
				t.Fatal(err)
			}
			from, tracked := loc[id]
			if !tracked {
				return
			}
			to := from
			switch q.ID {
			case server.IDPlayEntityTeleportCB:
				x, a := r.Double()
				_, b := r.Double()
				z, e := r.Double()
				if a != nil || b != nil || e != nil || r.Remaining() != 33 {
					t.Fatalf("bad absolute move %x", q.Data)
				}
				to = point{x, z}
				absolute[id]++
			case ids.PlayTeleportEntity:
				t.Fatalf("unexpected teleport with relative flags: %x", q.Data)
			default:
				dx, a := r.Short()
				_, b := r.Short()
				dz, e := r.Short()
				tail := 1
				if q.ID == ids.PlayMoveEntityPosRot {
					tail = 3
				}
				if a != nil || b != nil || e != nil || r.Remaining() != tail {
					t.Fatalf("bad relative move %x", q.Data)
				}
				if dx != 0 {
					to.x = (math.Floor(from.x*4096+.5) + float64(dx)) / 4096
				}
				if dz != 0 {
					to.z = (math.Floor(from.z*4096+.5) + float64(dz)) / 4096
				}
			}
			travel[id] += distance(from, to)
			loc[id] = to
		}
		advance := func(n int) {
			t.Helper()
			p.stepWatching(n, observe)
			// Give the tracker's next scheduled position update a full interval
			// without advancing travel. This matters after a follower breaks away.
			next := frame + 5
			waitNoteUsePacket(t, p.ctx, c, "settled tracker", func(q conformance.Packet) bool { observe(q); return frame >= next })
		}
		spawn := func(tag string, x, z float64, extra string) int32 {
			t.Helper()
			if err := c.Command(fmt.Sprintf(`summon llama %.1f -60 %.1f {PersistenceRequired:1b,Tags:["%s"]%s}`, x, z, tag, extra)); err != nil {
				t.Fatal(err)
			}
			id := waitEntityAtBB(t, c, "llama", x, -60, z)
			loc[id] = point{x, z}
			return id
		}
		check := func(id int32, leashed bool) point {
			t.Helper()
			row := p.query(id, observe)
			pos := entityVectorBB(t, row, "Pos")
			live := point{pos[0], pos[2]}
			leash, has := row["leash"]
			holder, _ := leash.([]int32)
			if has != leashed || leashed && !slices.Equal(holder, []int32{4, -60, 5}) {
				t.Fatalf("tick %d llama %d leash=%v expected attached=%t", p.tick, id, leash, leashed)
			}
			if diff := distance(live, loc[id]); !(diff < .01) {
				t.Errorf("tick %d llama %d wire %v live %v offset %g", p.tick, id, loc[id], live, diff)
			}
			return live
		}
		movingBorderReply(t, p.command("setblock 4 -60 5 minecraft:oak_fence"), "commands.setblock.success")
		// Immobilize only the leader to avoid measuring its random stroll.
		// Give the first follower a head start to make the join order unambiguous.
		a := spawn("chain_head", 4.5, 4, ",NoAI:1b,leash:[I;4,-60,5]")
		b := spawn("chain_first", 8.5, 8.5, "")
		advance(8)
		check(a, true)
		third := spawn("chain_second", 11.5, 11.5, "")
		advance(192)
		head, first, second := check(a, true), check(b, false), check(third, false)
		ba, cb := distance(first, head), distance(second, first)
		t.Logf("join positions %v %v %v, lengths %.3f %.3f, travel %v, absolute updates %v", head, first, second, ba, cb, travel, absolute)
		if !(ba <= 4.5 && cb <= 4.5 && travel[b] >= 3 && travel[third] >= 3) {
			t.Errorf("caravan did not converge")
		}
		lengths = append(lengths, ba)
		notePowerCommand(t, p.ctx, c, "kill @e[type=leash_knot]", "commands.kill.success.single", "knot-removed", observe)
		advance(6)
		check(a, false)
		notePowerCommand(t, p.ctx, c, "tp @e[tag=chain_head,limit=1] 29.5 -60 29.5", "commands.teleport.success.location.single", "head-moved", observe)
		advance(200)
		dest := point{29.5, 29.5}
		if got := check(a, false); got != dest {
			t.Fatalf("leader ended at %v, want %v", got, dest)
		}
		if absolute[a] == 0 {
			t.Fatal("missing absolute update after leader teleport")
		}
		far := distance(check(b, false), dest)
		t.Logf("first follower %.3f blocks from moved head", far)
		if !(far >= 15) {
			t.Errorf("first follower chased detached head, distance %.3f", far)
		}
	})
	if len(lengths) == 2 && math.Abs(lengths[0]-lengths[1]) > 2 {
		t.Fatalf("first link lengths diverged: %v", lengths)
	}
}
