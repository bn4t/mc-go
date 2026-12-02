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

func TestPlayerFallRoundingParity(t *testing.T) {
	const name = "FallRounding"
	peers := requireBlackboxFiles(t, map[string]string{
		"gamemode": "adventure", "view-distance": "2", "simulation-distance": "2", "generate-structures": "false",
	}, map[string]string{"ops.json": opsJSONFor(name)}, func(s *server.Server) {
		s.GameMode = server.GameModeAdventure
		s.ViewDistance, s.SimulationDistance = 2, 2
		s.GenerateStructures = false
		s.SetOpLevel(name, 4)
	})
	defer peers.cleanup()
	for _, peer := range []struct{ label, addr string }{{"vanilla", peers.vanilla}, {"mc-go", peers.mcgo}} {
		t.Run(peer.label, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			c := compactSaveOpen(t, ctx, peer.addr, 776, name)
			defer c.Close()
			d := movingBorderDriver{t: t, ctx: ctx, client: c}
			command := func(text, receipt string) { movingBorderReply(t, d.command(text), receipt) }

			command("tick freeze", "commands.tick.status.frozen")
			age := d.age()
			command("gamerule minecraft:natural_health_regeneration false", "commands.gamerule.set")
			command("scoreboard objectives add "+effectiveSpawnFrameObjective+" minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
			command("scoreboard objectives add FallEdgeAge dummy", "commands.scoreboard.objectives.add.success")
			command("attribute @s minecraft:safe_fall_distance base set 10", "commands.attribute.base_value.set.success")

			const x, z = 0.5, 0.5
			setPose := func(y float64) {
				t.Helper()
				if err := c.Command(fmt.Sprintf("tp @s %g %g %g %g %g", x, y, z, fallSaveYaw, fallSavePitch)); err != nil {
					t.Fatal(err)
				}
				pos := [3]float64{x, y, z}
				checkAnchorSync(t, "fall rounding teleport", waitFractionalPlayerPosition(t, c, pos).Data, pos, fallSaveYaw, fallSavePitch)
				checkFallSavePose(t, &d, "fall rounding setup", pos, "if block 0 -56 0 minecraft:air")
				checkLiveFallDistance(t, &d, "start fall", 0)
				waitEffectiveSpawnFrames(t, &d, "fall rounding setup")
			}
			move := func(y float64, grounded bool) {
				t.Helper()
				if err := c.Move(x, y, z, fallSaveYaw, fallSavePitch, grounded); err != nil {
					t.Fatal(err)
				}
			}

			y := -56.0
			setPose(y)
			d.command("setblock 0 -61 0 minecraft:stone")
			waitFallRoundingPredicate(t, &d, "if block 0 -61 0 minecraft:stone")
			command("attribute @s minecraft:max_health base set 16", "commands.attribute.base_value.set.success")
			command("effect give @s minecraft:instant_health 1 10 true", "commands.effect.give.success.single")
			waitEffectiveSpawnFrames(t, &d, "healing")
			command("scoreboard players operation @s FallEdgeAge = @s "+effectiveSpawnFrameObjective, "commands.scoreboard.players.operation.success.single")
			command("scoreboard players add @s FallEdgeAge 25", "commands.scoreboard.players.add.success.single")
			waitFallRoundingPredicate(t, &d, "if score @s "+effectiveSpawnFrameObjective+" >= @s FallEdgeAge")
			if health := fallRoundingHealth(t, &d); health != "16.0f" {
				t.Fatalf("healed player Health=%s, want 16.0f", health)
			}
			for _, step := range []struct{ delta, accumulated float64 }{
				{0.625 + 0x1p-25, 0.625},
				{0.1875 + 0x1p-26, 0.8125 + 0x1p-26},
			} {
				y -= step.delta
				move(y, false)
				checkFallSavePose(t, &d, "accepted step", [3]float64{x, y, z}, "if data entity @s {OnGround:0b}")
				checkLiveFallDistance(t, &d, "accepted step", step.accumulated)
				waitEffectiveSpawnFrames(t, &d, "accepted fractional step")
			}
			move(-60, true)
			checkFallSavePose(t, &d, "controlled landing", [3]float64{x, -60, z}, "if data entity @s {OnGround:1b}")
			if health := fallRoundingHealth(t, &d); health != "16.0f" {
				t.Fatalf("controlled landing Health=%s, want 16.0f", health)
			}
			checkLiveFallDistance(t, &d, "controlled landing", 0)

			// Separates the float-rounded landing delta of 4 from the
			// adjacent smaller float, with the integral damage boundary
			// between the rounded value and its exact double input.
			command("attribute @s minecraft:safe_fall_distance base set 3.00000097", "commands.attribute.base_value.set.success")
			damageType := slices.Index(c.RegistryEntries("minecraft:damage_type"), "minecraft:fall")
			if damageType < 0 {
				t.Fatal("missing fall damage type")
			}
			for _, landing := range []struct {
				name   string
				drop   float64
				health int
				damage []int32
			}{
				{"rounds below threshold", 4 - 3*0x1p-24, 16, nil},
				{"rounds across threshold", 4 - 0x1p-24, 15, []int32{int32(damageType)}},
			} {
				setPose(-60 + landing.drop)
				if health := fallRoundingHealth(t, &d); health != "16.0f" {
					t.Fatalf("%s starting Health=%s, want 16.0f", landing.name, health)
				}
				move(-60, true)
				got := captureFallRoundingLanding(t, ctx, c)
				waitEffectiveSpawnFrames(t, &d, landing.name)
				checkLiveFallDistance(t, &d, landing.name, 0)
				gotHealth := fallRoundingHealth(t, &d)
				t.Logf("%s drop=%.17g health=%s damage types=%v", landing.name, landing.drop, gotHealth, got)
				if gotHealth != fmt.Sprintf("%d.0f", landing.health) || !slices.Equal(got, landing.damage) {
					t.Errorf("%s health=%s and damage=%v, want %df and %v", landing.name, gotHealth, got, landing.health, landing.damage)
				}
				d.expectAge(age)
			}
		})
	}
}

func fallRoundingHealth(t *testing.T, d *movingBorderDriver) string {
	t.Helper()
	args := movingBorderReply(t, d.command("data get entity @s Health"), "commands.data.entity.query")
	if len(args) != 2 {
		t.Fatalf("unexpected Health receipt %#v", args)
	}
	return mobKBComponentTextBB(args[1])
}

func waitFallRoundingPredicate(t *testing.T, d *movingBorderDriver, condition string) {
	t.Helper()
	const token = "fall-rounding-witness"
	deadline := time.Now().Add(5 * time.Second)
	for {
		packets := d.command("execute " + condition + " run tellraw @s \"" + token + "\"")
		if slices.ContainsFunc(packets, func(p conformance.Packet) bool { return compactSaveLiteralToken(p, token) }) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("missing fall rounding witness for %s", condition)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func captureFallRoundingLanding(t *testing.T, ctx context.Context, c *conformance.PlayClient) []int32 {
	t.Helper()
	const marker = "fall-rounding-applied"
	const command = "execute if entity @s[x=0.5,y=-60,z=0.5,distance=..0.000000001] if data entity @s {OnGround:1b} run tellraw @s \"" + marker + "\""
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var damage []int32
	landed := false
	for i := 0; !landed; i++ {
		if err := c.Command(command); err != nil {
			t.Fatal(err)
		}
		if err := compactSaveFence(ctx, c, fmt.Sprintf("fall-rounding-fence-%d", i), func(p conformance.Packet) {
			landed = landed || compactSaveLiteralToken(p, marker)
			if p.ID == server.IDPlayDamageEvent {
				r := protocol.NewPacketReader(p.Data)
				id, errID := r.VarInt()
				source, errSource := r.VarInt()
				if errID != nil || errSource != nil {
					t.Fatalf("invalid Damage Event body %x", p.Data)
				}
				if id == c.EntityID {
					damage = append(damage, source)
				}
			}
		}); err != nil {
			t.Fatalf("landing witness: %v", err)
		}
	}
	return damage
}
