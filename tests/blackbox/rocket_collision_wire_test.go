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

// TestRocketFaceContactParity distinguishes crossing an entity face
// from starting inside, touching an endpoint or clipping a widened edge.
// Starless rockets report event 17 on contact or after six ticks of life.
func TestRocketFaceContactParity(t *testing.T) {
	const mate = "RocketBase"
	tg := requireBlackboxFiles(t, map[string]string{
		"gamemode": "survival", "command-spam-threshold-seconds": "0",
		"view-distance": "3", "simulation-distance": "3",
	}, map[string]string{"ops.json": opsJSONFor(mate)}, func(s *server.Server) {
		s.GameMode = server.GameModeSurvival
		s.ViewDistance = 3
	})
	defer tg.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 210*time.Second)
			defer cancel()
			q := compactSaveOpen(t, ctx, host.addr, 776, mate)
			d := &combatClock{t: t, peer: q}
			d.freezeAt(3, 8.5, -60, 8.5, map[[2]int32]bool{{0, 0}: true, {1, 0}: true})

			d.waitForEntityTicks([2]int32{0, 0}, [2]int32{1, 0})
			var tx int32
			var last int32
			type lane struct {
				name, kind             string
				dx, dy, dz, vx, vy, vz float64
			}
			lanes := []lane{
				{"still", "pig", 0, 0, 0, 0, 0, 0},
				{"exit", "pig", 0, .3, 0, 1, 0, 0},
				{"rise", "pig", 0, 0, 0, 0, .04, 0},
				{"enter", "pig", -1, .3, 0, 1, 0, 0},
				{"stillInside", "armor_stand", 0, .25, 0, 0, 0, 0},
				{"inside", "armor_stand", -.24999, .25, 0, .5, 0, 0},
				{"face", "armor_stand", -.25, .25, 0, .5, 0, 0},
				{"approach", "armor_stand", -.25001, .25, 0, .5, 0, 0},
				{"short", "armor_stand", -.75001, .25, 0, .5, 0, 0},
				{"end", "armor_stand", -.75, .25, 0, .5, 0, 0},
				{"long", "armor_stand", -.74999, .25, 0, .5, 0, 0},
				{"edge", "armor_stand", -1, .25, .25, 1, 0, 0},
				{"sliver", "armor_stand", -1, .25, .25000001, 1, 0, 0},
				{"miss", "armor_stand", -1, .25, .250001, 1, 0, 0},
				{"slow", "armor_stand", -.6, .25, 0, .10, 0, 0},
				{"right", "armor_stand", 1, .25, 0, -1, 0, 0},
				{"top", "armor_stand", 0, 2.25, 0, 0, -1, 0},
				{"below", "armor_stand", 0, -.5, 0, 0, 1, 0},
			}
			ids := map[int32]string{}
			var events []string
			tick := 0
			d.observe = func(p conformance.Packet) {
				r := protocol.NewPacketReader(p.Data)
				switch p.ID {
				case server.IDPlaySpawnEntity:
					id, _ := r.VarInt()
					r.Read(16)
					k, _ := r.VarInt()
					if k == 53 {
						last = id
					}
				case server.IDPlayEntityEvent:
					id, _ := r.Int()
					v, _ := r.Byte()
					if v == 17 {
						events = append(events, fmt.Sprintf("%d:%s", tick, ids[id]))
					}
				}
			}
			flush := func() { tx++; requestEntityDataBB(t, q, tx, q.EntityID); readEntityDataBB(t, ctx, q, tx, d.observe) }
			for i, l := range lanes {
				x := 10.5 + float64(i/6)*6
				z := 1.5 + float64(i%6)*2.5
				d.command(fmt.Sprintf("summon minecraft:%s %.2f -57.0 %.2f {NoAI:1b,NoGravity:1b}", l.kind, x, z), "commands.summon.success")
				last = 0
				d.command(fmt.Sprintf("summon firework_rocket %.9f %.9f %.9f {ShotAtAngle:1b,LifeTime:5,Motion:[%gd,%gd,%gd]}", x+l.dx, -57+l.dy, z+l.dz, l.vx, l.vy, l.vz), "commands.summon.success")
				flush()
				if last == 0 || ids[last] != "" {
					t.Fatalf("%s rocket %d", l.name, last)
				}
				ids[last] = l.name
			}
			for tick = 1; tick <= 6; tick++ {
				d.advance(1)
				flush()
			}
			want := []string{
				"1:enter", "1:approach", "1:long", "1:edge", "1:sliver", "1:right", "1:top", "1:below",
				"2:short", "3:slow", "6:still", "6:exit", "6:rise", "6:stillInside",
				"6:inside", "6:face", "6:end", "6:miss",
			}
			// Compare the hit frame independently for each target.
			slices.Sort(want)
			slices.Sort(events)
			if !slices.Equal(events, want) {
				t.Fatalf("rocket events %v, want %v", events, want)
			}
		})
	}
}

// TestSummonedRocketTrackingParity checks both the initial pairing and the
// next tracker pass before launch, including a zero-length fuse in live play.
func TestSummonedRocketTrackingParity(t *testing.T) {
	const mate = "RocketBase"
	tg := requireBlackboxFiles(t, map[string]string{
		"gamemode": "survival", "command-spam-threshold-seconds": "0",
		"view-distance": "3", "simulation-distance": "3",
	}, map[string]string{"ops.json": opsJSONFor(mate)}, func(s *server.Server) {
		s.GameMode = server.GameModeSurvival
		s.ViewDistance = 3
	})
	defer tg.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 120*time.Second)
			defer cancel()
			q := compactSaveOpen(t, ctx, host.addr, 776, mate)
			d := &combatClock{t: t, peer: q}
			d.freezeAt(3, 2.5, -60, 8.5, map[[2]int32]bool{{0, 0}: true})
			d.waitForEntityTicks([2]int32{0, 0})
			d.command("tick unfreeze", "commands.tick.status.running")
			const basic = "meta:080701f8090000ff"
			for i, tc := range []struct{ nbt, meta string }{
				{"", basic},
				{" {}", basic},
				{" {LifeTime:2}", basic},
				{" {LifeTime:3,ShotAtAngle:1b}", "meta:080701f80900000a0801ff"},
				{" {LifeTime:3,ShotAtAngle:1b,FireworksItem:{id:'minecraft:firework_rocket',count:4}}", "meta:080704f80900000a0801ff"},
			} {
				w := &rocketTrace{t: t}
				d.observe = w.near
				d.command("summon firework_rocket 8.5 -57.5 8.5"+tc.nbt, "commands.summon.success")
				until := d.now() + 8
				deadline := time.Now().Add(10 * time.Second)
				for d.now() < until {
					if time.Now().After(deadline) {
						t.Fatalf("summon %q failed to reach game tick %d", tc.nbt, until)
					}
				}
				tx := int32(i + 1)
				requestEntityDataBB(t, q, tx, q.EntityID)
				readEntityDataBB(t, ctx, q, tx, d.observe)
				want := []string{"spawn:8.5,-57.5,8.5", tc.meta, tc.meta, "launch:8", "event:11", "removed"}
				if w.rocket == 0 || !slices.Equal(w.viewer, want) {
					t.Fatalf("summon %q id %d events %v, want %v", tc.nbt, w.rocket, w.viewer, want)
				}
			}
		})
	}
}
