package blackbox

import (
	"math"
	"strings"
	"testing"
	"time"

	"mc-go/internal/server"
)

// TestCubeHopParity observes complete physical arcs, not the number of
// velocity packets. Packet positions are continuously seeded by the spawn
// and captured across every step and command receipt by cubeProbe.
func TestCubeHopParity(t *testing.T) {
	targets := requireBlackboxFiles(t, map[string]string{"command-spam-threshold-seconds": "0"}, map[string]string{
		"ops.json": opsJSONFor("CubeProbe"),
	}, func(s *server.Server) {
		s.GameMode = server.GameModeSurvival
	})
	defer targets.cleanup()

	run := func(name, addr string) (cubeTrace, cubeTrace, float64, float64) {
		p := newCubeProbe(t, name, addr)
		defer p.c.Close()
		p.command("gamemode spectator @s")
		p.command("tp @s 8.5 -60 25")
		p.command("gamerule do_mob_spawning false")
		p.command("tick rate 40")
		p.command("tick freeze")

		slime := &cubeTrace{name: "slime", selector: "@e[type=slime,tag=CubeHopS,limit=1]"}
		p.bodies = append(p.bodies, slime)
		p.command("summon slime 8.5 -60 8.5 {Size:1,Tags:[\"CubeHopS\"]}")
		if slime.id == 0 || p.position(slime) != [3]float64{8.5, -60, 8.5} {
			t.Fatalf("%s: slime spawn not established", name)
		}
		p.step(80)
		slimeResult := *slime
		// Stop accumulating this leg while the magma and touch tests run.
		p.bodies = nil

		magma := &cubeTrace{name: "magma_cube", selector: "@e[type=magma_cube,tag=CubeHopM,limit=1]"}
		p.bodies = append(p.bodies, magma)
		p.command("summon magma_cube 28.5 -60 8.5 {Size:1,Tags:[\"CubeHopM\"]}")
		if magma.id == 0 || p.position(magma) != [3]float64{28.5, -60, 8.5} {
			t.Fatalf("%s: magma cube spawn not established", name)
		}
		p.step(200)
		magmaResult := *magma
		p.bodies = nil

		// The original touch check remains separate from the tracked arc.
		// Disable the old cubes before introducing the fresh target.
		for _, b := range []*cubeTrace{slime, magma} {
			pos := p.position(b)
			if math.Hypot(pos[0]-8.5, pos[2]-25) < 5 {
				t.Fatalf("%s: earlier %s too close to touch fixture: %v", name, b.name, pos)
			}
		}
		p.command("data merge entity " + slime.selector + " {NoAI:1b}")
		p.command("data merge entity " + magma.selector + " {NoAI:1b}")
		p.command("gamemode survival @s")
		health := func() float64 {
			for _, line := range p.command("data get entity @s Health") {
				if i := strings.Index(line, "data.entity.query"); i >= 0 {
					return lastNumber(line[:i])
				}
			}
			t.Fatalf("%s: missing player health receipt", name)
			return 0
		}
		before := health()
		touch := &cubeTrace{name: "slime", selector: "@e[type=slime,tag=CubeHopTouch,limit=1]"}
		p.bodies = []*cubeTrace{touch}
		p.command("summon slime 11.5 -60 28.5 {Size:1,Tags:[\"CubeHopTouch\"]}")
		if touch.id == 0 || p.position(touch) != [3]float64{11.5, -60, 28.5} {
			t.Fatalf("%s: touch slime spawn not established", name)
		}
		p.command("tick unfreeze")
		after := before
		deadline := time.Now().Add(20 * time.Second)
		for time.Now().Before(deadline) && after >= before {
			time.Sleep(250 * time.Millisecond)
			after = health()
		}
		return slimeResult, magmaResult, before, after
	}

	check := func(name string, slime, magma cubeTrace, before, after float64) {
		if slime.takeoffs < 2 || len(slime.arcs) < 1 || slime.moves < 2 {
			t.Fatalf("%s: slime %d has %d physical takeoffs and %d completed arcs in 80 steps (%d position packets)", name, slime.id, slime.takeoffs, len(slime.arcs), slime.moves)
		}
		if math.IsNaN(slime.maxVy) || math.Abs(slime.maxVy-0.332) > 0.06 {
			t.Fatalf("%s: slime hop vy %.3f, want ~0.33", name, slime.maxVy)
		}
		if magma.takeoffs < 1 || len(magma.arcs) < 1 || magma.moves < 2 {
			t.Fatalf("%s: magma cube %d has %d physical takeoffs and %d completed arcs in 200 steps (%d position packets)", name, magma.id, magma.takeoffs, len(magma.arcs), magma.moves)
		}
		if math.IsNaN(magma.maxVy) || math.Abs(magma.maxVy-0.528) > 0.08 {
			t.Fatalf("%s: magma hop vy %.3f, want ~0.53", name, magma.maxVy)
		}
		if before <= 0 || math.IsNaN(after) || after >= before {
			t.Fatalf("%s: touch damage never landed (health %.0f -> %.0f)", name, before, after)
		}
		t.Logf("%s: slime takeoffs=%d arcs=%v high-vy-packets=%d max-vy=%.3f; magma takeoffs=%d arcs=%v high-vy-packets=%d max-vy=%.3f; health %.0f->%.0f", name, slime.takeoffs, slime.arcs, slime.highVelocity, slime.maxVy, magma.takeoffs, magma.arcs, magma.highVelocity, magma.maxVy, before, after)
	}

	vSlime, vMagma, vBefore, vAfter := run("vanilla", targets.vanilla)
	mSlime, mMagma, mBefore, mAfter := run("mc-go", targets.mcgo)
	check("vanilla", vSlime, vMagma, vBefore, vAfter)
	check("mc-go", mSlime, mMagma, mBefore, mAfter)

	// Keep the original broad horizontal-distance guard, but normalize by
	// completed physical arcs only. Random headings are not paired across
	// servers; the per-frame drive/WAIT test pins their underlying physics.
	for _, pair := range [][2]cubeTrace{{vSlime, mSlime}, {vMagma, mMagma}} {
		average := func(arcs []float64) float64 {
			var sum float64
			for _, distance := range arcs {
				if math.IsNaN(distance) || math.IsInf(distance, 0) || distance <= 0 {
					t.Fatalf("invalid complete arc distance %v", distance)
				}
				sum += distance
			}
			return sum / float64(len(arcs))
		}
		vAvg, mAvg := average(pair[0].arcs), average(pair[1].arcs)
		if mAvg > vAvg*2.2 || mAvg < vAvg*0.35 {
			t.Fatalf("%s hop distance off parity: vanilla %.3f/arc vs mc-go %.3f/arc", pair[0].name, vAvg, mAvg)
		}
		t.Logf("%s hop distance: vanilla %.3f/arc, mc-go %.3f/arc", pair[0].name, vAvg, mAvg)
	}
}
