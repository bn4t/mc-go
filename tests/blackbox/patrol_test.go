package blackbox

import (
	"context"
	"fmt"
	"math"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

type patrolObs struct {
	chat          []string
	sprintReports int
}

// patrolLeg joins Cap2 and wires the shared packet plumbing: keepalive
// echoes, teleport confirms, chat capture and sprint reports.
func patrolLeg(t *testing.T, addr string) (*patrolObs, func(time.Duration), *protocol.Writer, func()) {
	t.Helper()
	return patrolLegView(t, addr, -1)
}

// patrolLegView is patrolLeg with a requested client view distance
// (-1 sends no Client Information).
func patrolLegView(t *testing.T, addr string, view int8) (*patrolObs, func(time.Duration), *protocol.Writer, func()) {
	t.Helper()
	c, pr, pw := joinPlayBlackboxView(t, addr, "Cap2", view)
	obs := &patrolObs{}
	fold := func(p protocol.Packet) {
		switch p.ID {
		case server.IDPlayKeepAliveCB:
			var kb protocol.Buffer
			kb.Raw(p.Data)
			_ = pw.WritePacket(server.IDPlayKeepAliveSB, kb.Bytes())
		case server.IDPlaySyncPos:
			r := protocol.NewPacketReader(p.Data)
			if id, err := r.VarInt(); err == nil {
				var b protocol.Buffer
				b.VarInt(id)
				_ = pw.WritePacket(server.IDPlayTeleportConfirmSB, b.Bytes())
			}
		case server.IDPlayChunkBatchDone:
			// A leg that asked for a view distance keeps acknowledging so
			// the whole window streams (and counts as loaded).
			if view >= 0 {
				_ = ackChunkBatch(pw)
			}
		case server.IDPlaySystemChatCB:
			obs.chat = append(obs.chat, chatTextBlackbox(t, p.Data))
			if copperSprintReport(fmt.Sprintf("%#x:%s", p.ID, p.Data)) {
				obs.sprintReports++
			}
		}
	}
	pump := func(d time.Duration) {
		end := time.Now().Add(d)
		for time.Now().Before(end) {
			_ = c.SetReadDeadline(time.Now().Add(time.Until(end)))
			p, err := pr.ReadPacket()
			if err != nil {
				return
			}
			fold(p)
		}
	}
	return obs, pump, pw, func() { c.Close() }
}

// Shared preamble for the arena and elder guardian tests.
func patrolSetup(t *testing.T, pw *protocol.Writer, pump func(time.Duration)) {
	t.Helper()
	pump(1200 * time.Millisecond)
	sendCommand(t, pw, "gamerule minecraft:advance_weather false")
	// Phantom + wandering-trader spawners tick alongside the patrol
	// one; off, so a pack can't pollute the observation window.
	sendCommand(t, pw, "gamerule minecraft:spawn_phantoms false")
	sendCommand(t, pw, "gamerule minecraft:spawn_wandering_traders false")
	// randomTickSpeed 0 keeps the accelerated tick cheap — 17ms of
	// random-tick work per tick would cap mc-go near 60 tps.
	sendCommand(t, pw, "gamerule minecraft:random_tick_speed 0")
	sendCommand(t, pw, "weather clear")
	sendCommand(t, pw, "difficulty normal")
	pump(600 * time.Millisecond)
}

// TestPatrolSpawnParity observes a natural patrol in a flat, empty biome
// at noon on day five. Hold daylight fixed and keep each sprint short
// enough to witness the original group before it walks out of view.
func TestPatrolSpawnParity(t *testing.T) {
	tg := requireBlackboxFiles(t, map[string]string{"gamemode": "creative", "spawn-monsters": "true", "view-distance": "5", "simulation-distance": "4", "command-spam-threshold-seconds": "0"}, map[string]string{"ops.json": opsJSONFor("Cap2")}, func(s *server.Server) {
		s.ViewDistance = 5
		s.SimulationDistance = 4
		s.GameMode = server.GameModeCreative
	})
	defer tg.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			peer := openChatTestPeer(t, host.addr, "Cap2")
			sendChatWirePacket(t, peer, server.IDPlayClientInfoSB, clientInformationBody(5))
			c := &combatClock{t: t, peer: peer}
			c.freeze()
			c.command("tp @s 0.5 -60 0.5", "commands.teleport.success.location.single")
			for _, rule := range []string{"advance_weather false", "advance_time false", "spawn_phantoms false", "spawn_wandering_traders false", "random_tick_speed 0", "spawn_mobs true", "spawn_monsters false", "spawn_patrols true"} {
				c.command("gamerule minecraft:"+rule, "commands.gamerule.set")
			}
			c.command("weather clear", "")
			c.command("difficulty normal", "")
			c.command("time set 126000", "commands.time.set.absolute")
			dayFive := func() {
				t.Helper()
				args := c.command("time query day repetition", "commands.time.query.timeline.repetitions")
				if len(args) != 2 {
					t.Fatalf("bad day arguments %v", args)
				}
				timeline, _ := args[0].(map[string]any)
				n, _ := args[1].(map[string]any)
				if timeline[""] != "minecraft:day" || n[""] != int64(5) {
					t.Fatalf("timeline %v, day %v (%T)", timeline, n, n[""])
				}
			}
			dayFive()
			typ, _ := server.EntityTypeID("pillager")
			type member struct {
				mainhand string
				banner   bool
			}
			group := map[int32]*member{}
			c.observe = func(pkt conformance.Packet) {
				switch pkt.ID {
				case server.IDPlaySpawnEntity:
					add, ok := fwDecodeSpawn(fwPkt{id: pkt.ID, data: pkt.Data})
					if !ok {
						t.Fatal("malformed spawn")
					}
					if add.typ == typ {
						if add.eid <= 0 || group[add.eid] != nil {
							t.Fatalf("repeated patrol actor %d", add.eid)
						}
						group[add.eid] = &member{}
					}
				case server.IDPlaySetEquipment:
					r := protocol.NewPacketReader(pkt.Data)
					id, err := r.VarInt()
					if err != nil {
						t.Fatal(err)
					}
					m := group[id]
					if m == nil {
						return
					}
					for {
						slot, err := r.Byte()
						if err != nil {
							t.Fatal(err)
						}
						st, _, _, comps, err := readSlotBBComps(r)
						if err != nil {
							t.Fatalf("equipment for %d: %v", id, err)
						}
						name, _ := world.ItemName(st.ID)
						switch slot & 127 {
						case 0:
							if st.Empty() {
								t.Fatalf("empty mainhand for %d", id)
							}
							m.mainhand = name
						case 5:
							slices.Sort(comps)
							if st.Empty() || name != "white_banner" || !slices.Equal(comps, []int32{9, 12, 18, 72}) {
								t.Fatalf("member %d head %s components %v", id, name, comps)
							}
							m.banner = true
						}
						if slot&128 == 0 {
							break
						}
					}
					if r.Remaining() != 0 {
						t.Fatal("trailing equipment data")
					}
				}
			}
			// Client tracking is distance-limited. A patrol can be present in
			// the world for an entire countdown without entering this view.
			census := func() int {
				t.Helper()
				count := -1
				for _, pkt := range capturePlayCommand(t, peer, "execute if entity @e[type=pillager]", server.IDPlaySpawnEntity, server.IDPlaySetEquipment) {
					c.observe(pkt)
					if pkt.ID != server.IDPlaySystemChatCB {
						continue
					}
					key, args, ok := componentArgs(":" + string(pkt.Data))
					if !ok {
						continue
					}
					switch key {
					case "commands.execute.conditional.fail":
						count = 0
					case "commands.execute.conditional.pass_count":
						if len(args) != 1 {
							t.Fatalf("patrol count arguments %v", args)
						}
						n, ok := args[0].(int32)
						if !ok || n <= 0 {
							t.Fatalf("patrol count %v", args)
						}
						count = int(n)
					}
				}
				if count < 0 {
					t.Fatalf("no patrol census at %d", c.age)
				}
				return count
			}
			// Cover two maximum-length countdowns with hostile spawning off,
			// then enable it without moving the observer or changing daylight.
			for range 110 {
				patrolSprint(t, c)
			}
			if n := census(); n != 0 || len(group) != 0 {
				t.Fatalf("monster spawning disabled: world=%d tracked=%d", n, len(group))
			}
			c.command("gamerule minecraft:spawn_monsters true", "commands.gamerule.set")
			start := c.age
			// A roll is available every 12000..13199 ticks, with a 1/5 chance
			// per roll. Do not assume a particular RNG result or wall-clock rate.
			total := 0
			for c.age-start < 800000 && total == 0 {
				patrolSprint(t, c)
				total = census()
			}
			dayFive()
			if total < 2 || total > 3 {
				t.Fatalf("after %d ticks counted %d pillagers, want 2..3", c.age-start, total)
			}
			if len(group) < total {
				c.command("tp @s @e[type=pillager,limit=1]", "commands.teleport.success.entity.single")
			}
			ready := func() bool {
				if len(group) != total {
					return false
				}
				leader := false
				for _, m := range group {
					if m.mainhand == "" {
						return false
					}
					leader = leader || m.banner
				}
				return leader
			}
			for deadline := time.Now().Add(10 * time.Second); !ready(); {
				if time.Now().After(deadline) {
					t.Fatalf("missing patrol equipment: world=%d tracked=%d after %d ticks", total, len(group), c.age-start)
				}
				if now := c.now(); now != c.age {
					t.Fatalf("clock advanced to %d", now)
				}
				if !ready() {
					time.Sleep(20 * time.Millisecond)
				}
			}
			if now := c.now(); now != c.age {
				t.Fatalf("world advanced during pairing to %d", now)
			}
			heads := 0
			for id, m := range group {
				if m.mainhand != "crossbow" {
					t.Fatalf("member %d mainhand %q", id, m.mainhand)
				}
				if m.banner {
					heads++
				}
			}
			if heads != 1 {
				t.Fatalf("got %d ominous banners, want one", heads)
			}
			for _, check := range []struct {
				selector string
				want     int32
			}{
				{"@e[type=pillager]", int32(len(group))}, {"@e[type=pillager,nbt={PatrolLeader:1b}]", 1},
			} {
				args := c.command("execute if entity "+check.selector, "commands.execute.conditional.pass_count")
				if len(args) != 1 || args[0] != check.want {
					t.Fatalf("count %s = %v, want %d", check.selector, args, check.want)
				}
			}
			t.Logf("after %d ticks: %d crossbows and one leader with an ominous banner", c.age-start, len(group))
		})
	}
}

// Keep receiving equipment, teleports and keepalives while the sprint
// runs. A frozen 240-tick request includes the extra admitted world
// frame measured by TestSprintPlayerFramesParity.
func patrolSprint(t *testing.T, c *combatClock) {
	t.Helper()
	if err := c.peer.Command("tick sprint 240"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	seen := false
	_, err := c.peer.WaitPacket(ctx, func(p conformance.Packet) bool {
		c.observe(p)
		if p.ID == server.IDPlayDisconnect {
			t.Fatalf("connection closed during patrol search at %d, reason %q", c.age, p.Data)
		}
		if p.ID != server.IDPlaySystemChatCB {
			return false
		}
		line := fmt.Sprintf("%#x:%s", p.ID, p.Data)
		key, _, ok := componentArgs(line)
		if ok && key == "commands.tick.status.sprinting" {
			seen = true
		}
		return copperSprintReport(line)
	})
	if err != nil || !seen {
		t.Fatalf("sprint at %d status=%v report error %v", c.age, seen, err)
	}
	c.age += 241
	if now := c.now(); now != c.age {
		t.Fatalf("sprint ended at %d want %d", now, c.age)
	}
}

// The pair must be present together on the first AI frame. A leader
// admitted alone may leave its patrol before the second summon arrives.
// Give both a grounded first frame. Starting in midair can send the
// navigation goal into its 200-tick retry window.
func TestPatrolMoveParity(t *testing.T) {
	tg := requireBlackboxFiles(t, map[string]string{"gamemode": "creative", "view-distance": "5", "simulation-distance": "5", "command-spam-threshold-seconds": "0"}, map[string]string{"ops.json": opsJSONFor("Cap2")}, func(s *server.Server) {
		s.ViewDistance = 5
		s.SimulationDistance = 5
		s.GameMode = server.GameModeCreative
	})
	defer tg.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			peer := openChatTestPeer(t, host.addr, "Cap2")
			c := &combatClock{t: t, peer: peer}
			c.freeze()
			c.command("time set 6000", "commands.time.set.absolute")
			c.command("gamerule minecraft:spawn_patrols false", "commands.gamerule.set")
			c.command("gamerule minecraft:spawn_mobs false", "commands.gamerule.set")
			c.command("tp @s 0.5 -60 0.5", "commands.teleport.success.location.single")
			c.command(`summon pillager 4.5 -60 0.5 {Tags:["pa"],OnGround:1b,Patrolling:1b,PatrolLeader:1b,patrol_target:[I;300,-60,0]}`, "commands.summon.success")
			c.command(`summon pillager 0.5 -60 4.5 {Tags:["pb"],OnGround:1b,Patrolling:1b,patrol_target:[I;300,-60,0]}`, "commands.summon.success")
			get := func(label string, leader float64) ([3]float64, [3]float64) {
				t.Helper()
				args := c.command("data get entity @e[type=pillager,tag="+label+",limit=1]", "commands.data.entity.query")
				if len(args) != 2 {
					t.Fatalf("bad %s arguments %v", label, args)
				}
				r := snbtReader{s: mobKBComponentTextBB(args[1])}
				m, _ := r.value().(map[string]any)
				if r.truncated || m["Patrolling"] != float64(1) || m["PatrolLeader"] != leader {
					t.Fatalf("at %d %s patrol=%v leader=%v", c.age, label, m["Patrolling"], m["PatrolLeader"])
				}
				pos, _ := m["Pos"].([]any)
				target, _ := m["patrol_target"].([]any)
				if len(pos) != 3 || len(target) != 4 || target[0] != "I;" {
					t.Fatalf("%s position %v, target %v", label, pos, target)
				}
				var p, goal [3]float64
				for i := range 3 {
					var ok, valid bool
					p[i], ok = pos[i].(float64)
					goal[i], valid = target[i+1].(float64)
					if !ok || !valid || math.IsNaN(p[i]) || math.IsInf(p[i], 0) {
						t.Fatalf("%s position %v target %v", label, pos, target)
					}
				}
				return p, goal
			}
			census := func() {
				for _, v := range []string{"0b", "1b"} {
					args := c.command("execute if entity @e[type=pillager,nbt={PatrolLeader:"+v+"}]", "commands.execute.conditional.pass_count")
					if len(args) != 1 || args[0] != int32(1) {
						t.Fatalf("PatrolLeader %s count %v", v, args)
					}
				}
			}
			census()
			start, goal := get("pa", 1)
			mate, initial := get("pb", 0)
			if goal != [3]float64{300, -60, 0} || initial != goal || start != [3]float64{4.5, -60, .5} || mate != [3]float64{.5, -60, 4.5} {
				t.Fatalf("bad initial pair %v %v, goals %v %v", start, mate, goal, initial)
			}
			c.advance(2)
			_, waypoint := get("pb", 0)
			if waypoint != [3]float64{14, -60, 3} {
				t.Fatalf("first patrol waypoint %v", waypoint)
			}
			c.advance(198)
			census()
			end, last := get("pa", 1)
			follower, pushed := get("pb", 0)
			dx, dz := end[0]-start[0], end[2]-start[2]
			gap := math.Hypot(follower[0]-end[0], follower[2]-end[2])
			t.Logf("leader %v to %v, member %v to %v, pushed target %v, gap %.3f", start, end, mate, follower, pushed, gap)
			// The skewed waypoint toward the eastern target drifts south.
			if last != goal || dx < 15 || dz < 0 || gap > 64 || follower == mate || pushed == initial {
				t.Fatalf("after 200 ticks displacement %.3f %.3f, leader target %v, member target %v, gap %.3f", dx, dz, last, pushed, gap)
			}
		})
	}
}
