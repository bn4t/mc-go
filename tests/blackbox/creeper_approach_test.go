//go:build blackbox

package blackbox

import (
	"fmt"
	"regexp"
	"slices"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Give the target selector time to acquire the player without letting
// the mob move. Release movement on a known selector phase. Compare each
// subsequent world tick, including the unpowered slide while hissing.
func TestCreeperApproachParity(t *testing.T) {
	type frame struct{ pos, motion, rotation string }
	var vanilla [][]frame
	withRelationPair(t, func(t *testing.T, d *combatClock, _ *conformance.PlayClient) {
		const clock = "hissClock"
		d.command("scoreboard objectives add "+clock+" minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
		d.waitForPlayerClock(clock)
		d.waitForEntityTicks([2]int32{0, 0})
		d.command("gamemode survival RelPilot", "commands.gamemode.success.self")
		d.command("gamerule minecraft:mob_drops false", "commands.gamerule.set")
		d.command("tp RelGuest 2.5 -60 30.5", "commands.teleport.success.location.single")
		d.command("time set 6000", "commands.time.set.absolute")
		d.advance(21)
		const target = "@e[tag=Chaser,limit=1]"
		const query = "data get entity " + target
		fields := regexp.MustCompile(`(Pos|Motion|Rotation): (\[[^\]]*\])`)
		read := func() frame {
			t.Helper()
			args := relReplies(t, d, query, "commands.data.entity.query")[0]
			if len(args) != 2 {
				t.Fatalf("query %v", args)
			}
			values := map[string]string{}
			for _, field := range fields.FindAllStringSubmatch(mobKBComponentTextBB(args[1]), -1) {
				values[field[1]] = field[2]
			}
			if len(values) != 3 {
				t.Fatalf("missing travel fields %v", values)
			}
			return frame{values["Pos"], values["Motion"], values["Rotation"]}
		}
		var runs [][]frame
		for i, tc := range []struct {
			start, speed string
			arm          int
			stop         string
		}{
			{"8.5 -60 8.5", "0.25", 24, "[5.3380864856969685d, -60.0d, 8.50000599211262d]"},
			{"2.5 -60 14.5", "0.25", 24, "[2.5d, -60.0d, 11.338086485696973d]"},
			{"8.5 -60 14.5", "0.25", 44, "[4.319888494141892d, -60.0d, 10.319888494141892d]"},
			{"8.5 -60 8.5", "0.3", 18, "[5.136271541548649d, -60.0d, 8.500008628642858d]"},
			{"5.7 -60 8.5", "0.2", 5, "[5.352261750250219d, -60.0d, 8.50000383495219d]"},
		} {
			drain := prepareChasingCreeper(t, d, tc.start, tc.arm)
			d.command("data merge entity "+target+" {Rotation:[90f,0f],attributes:[{id:movement_speed,base:"+tc.speed+"d}]}", "commands.data.entity.modified")
			d.waitPlayerFrames(clock, 3)
			drain()
			var metadata []string
			var run []frame
			for tick := 1; tick <= tc.arm+8; tick++ {
				// While the feet coast, the head can randomly look at
				// a nearby player. Match eye heights after the handoff
				// so either choice has a level pitch. Keep normal scale
				// throughout the approach and first arming tick.
				if tick == tc.arm+1 {
					d.command("attribute @s minecraft:scale base set 0.89197534", "commands.attribute.base_value.set.success")
				}
				d.advance(1)
				if tick >= tc.arm-1 && tick <= tc.arm+1 {
					d.waitPlayerFrames(clock, 2)
				}
				f := read()
				metadata = append(metadata, drain()...)
				run = append(run, f)
				var want []string
				if tick >= tc.arm {
					want = []string{"0f0000100101ff"}
				}
				if !slices.Equal(metadata, want) {
					t.Fatalf("case %d tick %d metadata %v want %v at %v", i, tick, metadata, want, f)
				}
				if vanilla != nil && vanilla[i][tick-1] != f {
					t.Fatalf("case %d tick %d fields %v want %v", i, tick, f, vanilla[i][tick-1])
				}
			}
			end := run[len(run)-1]
			if end.pos != tc.stop || end.motion != "[0.0d, -0.0784000015258789d, 0.0d]" || end.pos != run[len(run)-2].pos {
				t.Fatalf("case %d stop %+v", i, end)
			}
			runs = append(runs, run)
			t.Logf("case %d armed at %d stopped at %s", i, tc.arm, end.pos)
			if i == 0 {
				d.command("fill 4 -60 7 4 -58 9 stone", "commands.fill.success")
				d.advance(3)
				d.waitPlayerFrames(clock, 2)
				metadata = drain()
				if !slices.Equal(metadata, []string{"1001ffffffff0fff"}) {
					t.Fatalf("occluded %q", metadata)
				}
				d.command("fill 4 -60 7 4 -58 9 air", "commands.fill.success")
				d.advance(3)
				d.waitPlayerFrames(clock, 2)
				metadata = drain()
				if !slices.Equal(metadata, []string{"100101ff"}) {
					t.Fatalf("visible %q", metadata)
				}
			}
			d.observe = nil
			d.command("attribute @s minecraft:scale base set 1", "commands.attribute.base_value.set.success")
			d.command("kill "+target, "commands.kill.success.single")
			d.advance(21)
		}
		if vanilla == nil {
			vanilla = runs
		}
	})
}

// Distances here are exact and along a single axis. Give the creeper
// a stationary chase, then move the player across each boundary.
func TestCreeperFuseBoundaryParity(t *testing.T) {
	withRelationPair(t, func(t *testing.T, d *combatClock, _ *conformance.PlayClient) {
		const clock = "fuseRange"
		d.command("scoreboard objectives add "+clock+" minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
		d.waitForPlayerClock(clock)
		d.waitForEntityTicks([2]int32{0, 0})
		d.command("gamemode survival RelPilot", "commands.gamemode.success.self")
		d.advance(21)
		drain := prepareChasingCreeper(t, d, "8.5 -60 8.5", 0)
		for _, tc := range []struct{ x, change string }{
			{"5.5", ""}, {"5.500001", "0f0000100101ff"}, {"1.5", ""}, {"1.499999", "1001ffffffff0fff"},
		} {
			drain()
			d.command("tp RelPilot "+tc.x+" -60 8.5", "commands.teleport.success.location.single")
			d.advance(2)
			d.waitPlayerFrames(clock, 3)
			relData(t, d, "data get entity RelPilot Pos", "["+tc.x+"d, -60.0d, 8.5d]")
			relData(t, d, "data get entity @e[tag=Chaser,limit=1] Pos", "[8.5d, -60.0d, 8.5d]")
			changes := drain()
			var want []string
			if tc.change != "" {
				want = []string{tc.change}
			}
			if !slices.Equal(changes, want) {
				t.Fatalf("player X %s produced %q want %q", tc.x, changes, want)
			}
		}
	})
}

// Spawn a stationary creeper and observe the transition to pursuit.
// Random target acquisition can happen on different world frames.
func prepareChasingCreeper(t *testing.T, d *combatClock, start string, phase int) func() []string {
	t.Helper()
	var id int32
	started := false
	var metadata []string
	d.observe = func(p conformance.Packet) {
		r := protocol.NewPacketReader(p.Data)
		switch p.ID {
		case server.IDPlaySpawnEntity:
			n, a := r.VarInt()
			_, b := r.UUID()
			kind, c := r.VarInt()
			if a != nil || b != nil || c != nil {
				t.Fatalf("bad add %x", p.Data)
			}
			if kind == mustEType(t, "creeper") {
				if id != 0 || n <= 0 {
					t.Fatalf("unexpected creeper %d", n)
				}
				id = n
			}
		case server.IDPlayEntityMetadata:
			n, err := r.VarInt()
			if err != nil {
				t.Fatal(err)
			}
			if n != id || id == 0 {
				return
			}
			rest, _ := r.Read(r.Remaining())
			hx := fmt.Sprintf("%x", rest)
			metadata = append(metadata, hx)
			if e, ok := decodeMetaEntries(t, rest)[15]; ok && e.typ == 0 && slices.Equal(e.val, []byte{4}) {
				started = true
			}
		}
	}
	d.command("summon creeper "+start+" {Tags:[Chaser],OnGround:1b,Rotation:[90f,0f],Motion:[0d,-0.0784d,0d],attributes:[{id:movement_speed,base:0d}]}", "commands.summon.success")
	born := d.age
	for !started && d.age-born < 180 {
		d.advance(2)
	}
	if !started || id == 0 {
		t.Fatalf("chase never started at %s, metadata %v", start, metadata)
	}

	// New goal checks alternate with movement-only ticks.
	if (int(d.age-born)+int(id)+phase)%2 != 0 {
		d.advance(1)
	}
	return func() []string { out := metadata; metadata = nil; return out }
}
