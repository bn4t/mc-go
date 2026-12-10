//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"mc-go/internal/nbt"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

func TestColdPlayerAbilityFlightFallDistanceNativeSaveParity(t *testing.T) {
	jar := blackboxJar(t)
	const x, startY, z, banked = 10.5, -57.5, 8.5, 4.25
	const clock = "FlightFallClock"
	cases := []struct {
		name      string
		mode      int32
		seedFly   int8
		coldFly   int8
		finalFly  int8
		finalY    float64
		finalFall float64
		toggle    bool
	}{
		{"AirColdFlight", server.GameModeCreative, 1, 1, 1, startY, 0, false},
		{"AirColdGround", server.GameModeCreative, 0, 0, 0, startY, banked, false},
		{"AirFlightToggle", server.GameModeCreative, 0, 0, 0, startY - 1.5, .5, true},
		{"AirSpectator", server.GameModeSpectator, 0, 1, 1, startY, 0, false},
	}
	seed := filepath.Join(t.TempDir(), "world")
	var names []string
	for _, row := range cases {
		names = append(names, row.name)
		writeColdNativePlayer(t, seed, row.name, map[string]any{
			"DataVersion":    int32(world.DataVersion26_2),
			"Dimension":      "minecraft:overworld",
			"UUID":           coldMotionUUIDNBT(server.OfflineUUID(row.name)),
			"Pos":            nbt.List{Elem: nbt.TagDouble, Items: []any{x, startY, z}},
			"Health":         float32(20),
			"NoGravity":      int8(1),
			"playerGameType": row.mode,
			"abilities":      map[string]any{"flying": row.seedFly},
			"fall_distance":  banked,
		})
	}
	props := map[string]string{"view-distance": "2", "simulation-distance": "2", "generate-structures": "false"}
	files := map[string]string{"ops.json": opsJSONFor(names...)}
	goWorld := filepath.Join(t.TempDir(), "world")
	for _, target := range []string{"vanilla", "mc-go", "vanilla-readback"} {
		if !t.Run(target, func(t *testing.T) {
			worldDir := filepath.Join(t.TempDir(), "world")
			input := seed
			switch target {
			case "mc-go":
				worldDir = goWorld
			case "vanilla-readback":
				input = goWorld
			}
			cpWorld(t, filepath.Join(input, "players", "data"), filepath.Join(worldDir, "players", "data"))
			var addr string
			if target == "mc-go" {
				s, address, stop := nativeSavePublicServer(t, worldDir)
				defer stop()
				for _, name := range names {
					s.SetOpLevel(name, 4)
				}
				addr = address
			} else {
				address, stop := startVanillaInDir(t, jar, expiryPort(t), props, files, filepath.Dir(worldDir))
				defer stop()
				addr = address
			}
			for i, row := range cases {
				t.Run(row.name, func(t *testing.T) {
					ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
					defer cancel()
					peer := compactSaveOpen(t, ctx, addr, 776, row.name)
					defer peer.Close()
					d := &movingBorderDriver{t: t, ctx: ctx, client: peer}
					check := func(label string, y float64, flying int8, fall float64) {
						t.Helper()
						const receipt = "ability-fall-pose"
						cmd := fmt.Sprintf("execute positioned %g %g %g if entity @s[distance=..0.000001] if data entity @s {OnGround:0b,abilities:{flying:%db}} run tellraw @s %q",
							x, y, z, flying, receipt)
						waitColdFireFrames(t, d, cmd, receipt)
						checkLiveFallDistance(t, d, label, fall)
					}
					if target == "vanilla-readback" {
						check("official readback", row.finalY, row.finalFly, row.finalFall)
						return
					}
					if i == 0 {
						movingBorderReply(t, d.command("tick freeze"), "commands.tick.status.frozen")
						movingBorderReply(t, d.command("scoreboard objectives add "+clock+" minecraft.custom:minecraft.play_time"), "commands.scoreboard.objectives.add.success")
					}
					waitColdFireFrames(t, d, "execute if score @s "+clock+" matches 1.. run tellraw @s "+`"flight-clock-ready"`, "flight-clock-ready")
					age := d.age()
					waitFrames := func() {
						t.Helper()
						count := func() int32 {
							return readEndReturnInteger(t, d, "scoreboard players get @s "+clock, "commands.scoreboard.players.get.success")
						}
						for until := count() + 2; count() < until; {
							time.Sleep(10 * time.Millisecond)
						}
					}
					waitFrames()
					coldFall := banked
					if row.coldFly == 1 {
						coldFall = 0
					}
					check("cold input after player frames", startY, row.coldFly, coldFall)
					if row.toggle {
						sendChatWirePacket(t, peer, server.IDPlayPlayerAbilitiesSB, []byte{2})
						waitFrames()
						check("enabled flight at the same pose", startY, 1, 0)
						if err := peer.Move(x, startY-1, z, 0, 0, false); err != nil {
							t.Fatal(err)
						}
						waitFrames()
						check("descent while flying", startY-1, 1, 0)
						sendChatWirePacket(t, peer, server.IDPlayPlayerAbilitiesSB, []byte{0})
						waitFrames()
						check("disabled flight", startY-1, 0, 0)
						if err := peer.Move(x, row.finalY, z, 0, 0, false); err != nil {
							t.Fatal(err)
						}
						waitFrames()
						check("dry descent after flight", row.finalY, 0, row.finalFall)
					}
					d.expectAge(age)
					movingBorderReply(t, d.command("save-all flush"), "commands.save.success")
					saved := readPlayerSaveNBT(t, worldDir, row.name)
					abilities, _ := saved["abilities"].(map[string]any)
					pos, _ := saved["Pos"].(nbt.List)
					if saved["fall_distance"] != row.finalFall || abilities["flying"] != row.finalFly ||
						saved["OnGround"] != int8(0) || pos.Elem != nbt.TagDouble || !slices.Equal(pos.Items, []any{x, row.finalY, z}) {
						t.Errorf("native save: fall distance %T(%v), flying %T(%v), pose %#v OnGround %v",
							saved["fall_distance"], saved["fall_distance"], abilities["flying"], abilities["flying"], pos, saved["OnGround"])
					}
				})
			}
		}) {
			return
		}
	}
}
