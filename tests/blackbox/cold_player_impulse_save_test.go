//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

const coldImpulseGrace = "current_impulse_context_reset_grace_time"
const coldFallParticles = "spawn_extra_particles_on_fall"

func TestColdPlayerImpulseNativeSaveParity(t *testing.T) {
	jar := blackboxJar(t)
	cases := []struct {
		name     string
		grace    int32
		distance float64
		landing  int32
	}{
		{"ColdImpulseFall", 1000, 2, 0},
		{"ColdImpulseLight", -7, 0.5, -7},
	}
	seed := filepath.Join(t.TempDir(), "world")
	var names []string
	for i, fixture := range cases {
		names = append(names, fixture.name)
		writeColdNativePlayer(t, seed, fixture.name, map[string]any{
			"DataVersion":     int32(world.DataVersion26_2),
			"Dimension":       "minecraft:overworld",
			"UUID":            coldMotionUUIDNBT(server.OfflineUUID(fixture.name)),
			"Pos":             nbt.List{Elem: nbt.TagDouble, Items: []any{float64(i) + .5, -58.0, .5}},
			"Health":          float32(20),
			"playerGameType":  int32(server.GameModeSurvival),
			"fall_distance":   fixture.distance,
			coldImpulseGrace:  fixture.grace,
			coldFallParticles: int8(1),
		})
	}
	for rel, content := range map[string]string{
		"pack.mcmeta": `{"pack":{"description":"cold fall clock","min_format":107,"max_format":107}}`,
		"data/coldfall/function/frame.mcfunction": "execute store result score Grace ColdFall run data get entity @s " + coldImpulseGrace + "\n" +
			"scoreboard players operation Frame ColdFall = @s " + effectiveSpawnFrameObjective + "\n",
	} {
		path := filepath.Join(seed, "datapacks", "coldfall", rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	readbackDir := t.TempDir()
	readbackWorld := filepath.Join(readbackDir, "world")
	cpWorld(t, seed, readbackWorld)
	for _, target := range []string{"vanilla", "mc-go", "vanilla-readback"} {
		if !t.Run(target, func(t *testing.T) {
			dir := t.TempDir()
			if target == "vanilla-readback" {
				dir = readbackDir
			}
			worldDir := filepath.Join(dir, "world")
			if target != "vanilla-readback" {
				cpWorld(t, seed, worldDir)
			}
			var addr string
			if target == "mc-go" {
				s, address, stop := nativeSavePublicServer(t, worldDir)
				defer stop()
				for _, name := range names {
					s.SetOpLevel(name, 4)
				}
				addr = address
			} else {
				address, stop := startVanillaInDir(t, jar, expiryPort(t),
					map[string]string{"gamemode": "survival", "view-distance": "2", "simulation-distance": "2",
						"generate-structures": "false", "initial-enabled-packs": "vanilla,file/coldfall"},
					map[string]string{"ops.json": opsJSONFor(names...)}, dir)
				defer stop()
				addr = address
			}
			for i, fixture := range cases {
				t.Run(fixture.name, func(t *testing.T) {
					ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
					defer cancel()
					client := compactSaveOpen(t, ctx, addr, 776, fixture.name)
					defer client.Close()
					d := movingBorderDriver{t: t, ctx: ctx, client: client}
					if i == 0 {
						movingBorderReply(t, d.command("tick freeze"), "commands.tick.status.frozen")
						movingBorderReply(t, d.command("scoreboard objectives add "+effectiveSpawnFrameObjective+" minecraft.custom:minecraft.play_time"), "commands.scoreboard.objectives.add.success")
						movingBorderReply(t, d.command("scoreboard objectives add ColdFall dummy"), "commands.scoreboard.objectives.add.success")
					}
					age := d.age()
					waitEffectiveSpawnFrames(t, &d, "cold fall")
					first, firstFrame := coldImpulseFrame(t, &d)
					waitEffectiveSpawnFrames(t, &d, "cold fall countdown")
					later, laterFrame := coldImpulseFrame(t, &d)
					if fixture.grace > 0 {
						if first <= 0 || first >= fixture.grace || later <= 0 || first-later != laterFrame-firstFrame || laterFrame <= firstFrame {
							t.Fatalf("grace %d→%d across Play Time %d→%d, want one per completed frame", first, later, firstFrame, laterFrame)
						}
					} else if first != fixture.grace || later != fixture.grace {
						t.Fatalf("inactive grace %d→%d, want %d", first, later, fixture.grace)
					}
					d.expectAge(age)
					movingBorderReply(t, d.command("save-all flush"), "commands.save.success")
					tag := readPlayerSaveNBT(t, worldDir, fixture.name)
					saved, ok := tag[coldImpulseGrace].(int32)
					if !ok || fixture.grace > 0 && (saved <= 0 || saved > later) || fixture.grace <= 0 && saved != later || tag[coldFallParticles] != int8(1) {
						t.Fatalf("airborne saved grace=%T(%v), particles=%T(%v)", tag[coldImpulseGrace], tag[coldImpulseGrace], tag[coldFallParticles], tag[coldFallParticles])
					}
					if target == "mc-go" {
						rel := filepath.Join("players", "data", server.DashUUID(server.OfflineUUID(fixture.name))+".dat")
						data, err := os.ReadFile(filepath.Join(worldDir, rel))
						if err != nil {
							t.Fatal(err)
						}
						if err := os.WriteFile(filepath.Join(readbackWorld, rel), data, 0o600); err != nil {
							t.Fatal(err)
						}
					}

					pos := [3]float64{float64(i) + .5, -60, .5}
					if err := client.Move(pos[0], pos[1], pos[2], 0, 0, true); err != nil {
						t.Fatal(err)
					}
					checkColdFallParticle(t, &d, pos, int32(fixture.distance*50))
					predicate := fmt.Sprintf("execute if data entity @s {%s:%d,%s:0b,OnGround:1b} run tellraw @s %q",
						coldImpulseGrace, fixture.landing, coldFallParticles, "cold-fall-landed")
					waitColdFireFrames(t, &d, predicate, "cold-fall-landed")
					movingBorderReply(t, d.command("save-all flush"), "commands.save.success")
					tag = readPlayerSaveNBT(t, worldDir, fixture.name)
					if tag[coldImpulseGrace] != fixture.landing || tag[coldFallParticles] != int8(0) {
						t.Fatalf("landed saved grace=%T(%v), particles=%T(%v)", tag[coldImpulseGrace], tag[coldImpulseGrace], tag[coldFallParticles], tag[coldFallParticles])
					}
				})
			}
		}) {
			return
		}
	}
}

func coldImpulseFrame(t *testing.T, d *movingBorderDriver) (int32, int32) {
	t.Helper()
	movingBorderReply(t, d.command("function coldfall:frame"), "commands.function.scheduled.single")
	score := func(holder string) int32 {
		t.Helper()
		args := movingBorderReply(t, d.command("scoreboard players get "+holder+" ColdFall"), "commands.scoreboard.players.get.success")
		if len(args) >= 2 {
			if wrapped, ok := args[1].(map[string]any); ok {
				if value, ok := wrapped[""].(int32); ok {
					return value
				}
			}
		}
		t.Fatalf("invalid %s score %#v", holder, args)
		return 0
	}
	return score("Grace"), score("Frame")
}

func checkColdFallParticle(t *testing.T, d *movingBorderDriver, pos [3]float64, count int32) {
	t.Helper()
	particleID, _ := server.ParticleTypeID("block")
	support := world.BlockStateMust("grass_block")
	var want protocol.Buffer
	want.Byte(0)
	want.Byte(0)
	for _, axis := range pos {
		want.Double(axis)
	}
	for range 3 {
		want.Float(.3)
	}
	want.Float(.15)
	want.Int(count)
	want.VarInt(particleID)
	want.VarInt(int32(support))
	ctx, cancel := context.WithTimeout(d.ctx, 5*time.Second)
	defer cancel()
	seen := false
	for !seen {
		err := compactSaveFence(ctx, d.client, "cold-fall-particle", func(p conformance.Packet) {
			if p.ID == server.LatestVersion().IDs.PlayLevelParticles {
				t.Logf("landing particle %x", p.Data)
				seen = seen || bytes.Equal(p.Data, want.Bytes())
			}
		})
		if err != nil {
			t.Fatalf("landing particle want %x: %v", want.Bytes(), err)
		}
	}
}
