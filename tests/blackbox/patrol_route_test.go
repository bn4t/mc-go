package blackbox

import (
	"fmt"
	"math"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Compare each frame from the first step. The four pairs have different
// starting headings, path lengths and proximity to the observer.
func TestPatrolRouteParity(t *testing.T) {
	tg := requireBlackboxFiles(t, map[string]string{"gamemode": "creative", "view-distance": "5", "simulation-distance": "5", "command-spam-threshold-seconds": "0"}, map[string]string{"ops.json": opsJSONFor("Cap2")}, func(s *server.Server) {
		s.ViewDistance = 5
		s.SimulationDistance = 5
		s.GameMode = server.GameModeCreative
	})
	defer tg.cleanup()
	type step struct {
		pos, motion [3]float64
		angle       [2]float64
		target      [3]int32
		ground      bool
	}
	type pair struct{ x, z, u, v, gx, gz int }
	pairs := []pair{{4, 0, 0, 4, 300, 0}, {-33, -37, -37, -33, -333, -37}, {36, -33, 32, -37, 36, -333}, {-37, 32, -33, 36, -190, 333}}
	var reference [8][]step

	for _, host := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			peer := openChatTestPeer(t, host.addr, "Cap2")
			// Complete the destination batches first. A ticking column may
			// still be waiting to enter the observer's tracking window.
			c := &combatClock{t: t, peer: peer, extra: []int32{server.IDPlayChunkData, server.IDPlayChunkBatchDone, server.IDPlaySyncPos}}
			needed := map[[2]int32]bool{}
			for _, p := range pairs {
				needed[[2]int32{int32(p.x >> 4), int32(p.z >> 4)}] = true
				needed[[2]int32{int32(p.u >> 4), int32(p.v >> 4)}] = true
			}
			var complete, synced bool
			c.observe = func(p conformance.Packet) {
				switch p.ID {
				case server.IDPlayChunkData:
					r := protocol.NewPacketReader(p.Data)
					x, a := r.Int()
					z, b := r.Int()
					if a != nil || b != nil {
						t.Fatal("short patrol column")
					}
					delete(needed, [2]int32{x, z})
				case server.IDPlayChunkBatchDone:
					complete = len(needed) == 0
				case server.IDPlaySyncPos:
					synced = true
				}
			}
			for _, p := range peer.InitialPackets() {
				c.observe(p)
			}
			if err := peer.SendPacket(server.IDPlayClientInfoSB, clientInformationBody(5)); err != nil {
				t.Fatal(err)
			}
			c.freeze()
			c.command("time set 6000", "commands.time.set.absolute")
			c.command("gamerule minecraft:spawn_patrols false", "commands.gamerule.set")
			c.command("gamerule minecraft:spawn_mobs false", "commands.gamerule.set")
			synced = false
			c.command("tp @s 0.5 -60 0.5", "commands.teleport.success.location.single")
			deadline := time.Now().Add(20 * time.Second)
			for !complete || !synced {
				if time.Now().After(deadline) {
					t.Fatalf("missing patrol columns %v, completed batch %v, position %v", needed, complete, synced)
				}
				if got := c.now(); got != c.age {
					t.Fatalf("time changed while loading columns: %d", got)
				}
			}
			if err := peer.Move(.5, -60, .5, 0, 0, true); err != nil {
				t.Fatal(err)
			}
			c.extra = nil
			c.observe = nil

			read := func(tag string) map[string]any {
				t.Helper()
				args := c.command("data get entity @e[tag="+tag+",limit=1]", "commands.data.entity.query")
				if len(args) != 2 {
					t.Fatalf("missing %s", tag)
				}
				r := snbtReader{s: mobKBComponentTextBB(args[1])}
				m, _ := r.value().(map[string]any)
				if m == nil || r.truncated {
					t.Fatalf("bad data for %s", tag)
				}
				return m
			}
			// Activation can trail pairing by several steps at the outer
			// columns. All four clocks must tick together before the actors
			// exist, so no initial motion is discarded to align the traces.
			var paired [4]bool
			itemType, _ := server.EntityTypeID("item")
			c.observe = func(packet conformance.Packet) {
				if packet.ID != server.IDPlaySpawnEntity {
					return
				}
				a, ok := fwDecodeSpawn(fwPkt{id: packet.ID, data: packet.Data})
				if !ok {
					t.Fatalf("bad clock spawn %x", packet.Data)
				}
				if a.typ == itemType && a.y == -50 {
					for i, p := range pairs {
						if a.x == float64(p.x)+.5 && a.z == float64(p.z)+.5 {
							paired[i] = true
						}
					}
				}
			}
			var clocks [4]string
			for i, p := range pairs {
				clocks[i] = fmt.Sprintf("patClock%d", i)
				c.command(fmt.Sprintf("summon item %d -50 %d {Tags:[\"%s\"],NoGravity:1b,Item:{id:\"minecraft:stone\",count:1}}", p.x, p.z, clocks[i]), "commands.summon.success")
			}
			var last [4]float64
			for attempts := 0; ; attempts++ {
				if attempts >= 60 {
					t.Fatalf("missing ticking columns %v paired %v", last, paired)
				}
				c.advance(1)
				ready := true
				for i, label := range clocks {
					n, ok := read(label)["Age"].(float64)
					if !ok || n < last[i] || n > last[i]+1 {
						t.Fatalf("bad %s age %v after %v", label, n, last[i])
					}
					ready = ready && n == last[i]+1
					last[i] = n
				}
				if ready && paired == [4]bool{true, true, true, true} {
					break
				}
			}
			t.Logf("all four patrol columns ticked, ages %v", last)
			var ids []int32
			kind, _ := server.EntityTypeID("pillager")
			c.observe = func(p conformance.Packet) {
				if p.ID == server.IDPlaySpawnEntity {
					a, ok := fwDecodeSpawn(fwPkt{id: p.ID, data: p.Data})
					if !ok {
						t.Fatalf("bad add %x", p.Data)
					}
					if a.typ == kind {
						ids = append(ids, a.eid)
					}
				}
			}
			for i, p := range pairs {
				for j := range 2 {
					x, z, leader := p.x, p.z, 1
					if j == 1 {
						x, z, leader = p.u, p.v, 0
					}
					c.command(fmt.Sprintf("summon pillager %.1f -60 %.1f {Tags:[\"march%d\"],OnGround:1b,Patrolling:1b,PatrolLeader:%db,patrol_target:[I;%d,-60,%d]}", float64(x)+.5, float64(z)+.5, i*2+j, leader, p.gx, p.gz), "commands.summon.success")
				}
			}
			if len(ids) != 8 {
				t.Fatalf("expected eight tracked actors, got %v", ids)
			}
			for i, id := range ids {
				if id <= 0 || int(id)%2 != i%2 {
					t.Fatalf("unexpected selector phases %v", ids)
				}
			}
			start := c.age

			sample := func(idx int) step {
				t.Helper()
				m := read(fmt.Sprintf("march%d", idx))
				if m["Patrolling"] != float64(1) || m["PatrolLeader"] != float64(1-idx%2) {
					t.Fatalf("actor %d lost patrol flags at %d", idx, c.age-start)
				}
				var out step
				ground, ok := m["OnGround"].(float64)
				if !ok || ground != 0 && ground != 1 {
					t.Fatalf("bad ground state %v", m["OnGround"])
				}
				out.ground = ground == 1
				vector := func(key string, dst []float64) {
					values, _ := m[key].([]any)
					if len(values) != len(dst) {
						t.Fatalf("actor %d %s=%v", idx, key, values)
					}
					for i, v := range values {
						x, ok := v.(float64)
						if !ok || math.IsNaN(x) || math.IsInf(x, 0) {
							t.Fatalf("bad %s coordinate %v", key, v)
						}
						dst[i] = x
					}
				}
				vector("Pos", out.pos[:])
				vector("Motion", out.motion[:])
				vector("Rotation", out.angle[:])
				target, _ := m["patrol_target"].([]any)
				if len(target) != 4 || target[0] != "I;" {
					t.Fatalf("actor %d target %v", idx, target)
				}
				for i := range out.target {
					n, ok := target[i+1].(float64)
					if !ok || float64(int32(n)) != n {
						t.Fatalf("bad target %v", target)
					}
					out.target[i] = int32(n)
				}
				return out
			}
			var changes [4][]int
			var previous [8]step
			contact := false
			for tick := 0; tick <= 220; tick++ {
				if tick > 0 {
					c.advance(1)
				}
				for i := range ids {
					if i >= 2 && tick > 126 {
						continue
					}
					point := sample(i)
					goal := pairs[i/2]
					if i%2 == 0 || tick == 0 {
						if point.target != [3]int32{int32(goal.gx), -60, int32(goal.gz)} {
							t.Fatalf("bad leader or starting target %d %v", i, point.target)
						}
					} else if point.target != previous[i].target {
						changes[i/2] = append(changes[i/2], tick)
					}
					if host.name == "vanilla" {
						reference[i] = append(reference[i], point)
					} else if tick >= len(reference[i]) || point != reference[i][tick] {
						if tick >= len(reference[i]) {
							t.Fatalf("missing vanilla sample %d/%d", i, tick)
						}
						t.Fatalf("actor %d tick %d got %+v, vanilla %+v", i, tick, point, reference[i][tick])
					}
					previous[i] = point
				}
				if tick <= 126 {
					a, b := previous[6].pos, previous[7].pos
					contact = contact || math.Abs(a[0]-b[0]) < .6 && math.Abs(a[2]-b[2]) < .6
				}
			}
			if c.now() != start+220 || !contact {
				t.Fatalf("missing final step or southwest contact at %d", c.age)
			}
			for i, want := range [][]int{{1, 102, 198}, {1, 102}, {1, 104}, {1, 98}} {
				if !slices.Equal(changes[i], want) {
					t.Fatalf("pair %d shared destinations at %v want %v", i, changes[i], want)
				}
			}
			t.Logf("recorded 1204 patrol snapshots, target changes %v, southwest contact %v", changes, contact)
		})
	}
}
