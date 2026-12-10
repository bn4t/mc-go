//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

func TestColdPlayerFlightNativeSaveParity(t *testing.T) {
	jar := blackboxJar(t)
	type flightFixture struct {
		name           string
		mode, previous int32
		saved          any
		restored       int8
		abilityMask    byte
	}
	for _, scenario := range []struct {
		name   string
		forced bool
		cases  []flightFixture
	}{
		{"saved-mode", false, []flightFixture{
			{"SurvivalFlight", server.GameModeSurvival, -1, int8(1), 0, 0x00},
			{"AdventureFlight", server.GameModeAdventure, -1, int8(1), 0, 0x00},
			{"CreativeGround", server.GameModeCreative, -1, int8(0), 0, 0x0d},
			{"CreativeFlight", server.GameModeCreative, server.GameModeSpectator, int8(1), 1, 0x0f},
			{"FlightShortWide", server.GameModeCreative, -1, int16(256), 1, 0x0f},
			{"FlightLongWide", server.GameModeCreative, -1, int64(-4294967296), 1, 0x0f},
			{"FlightFloatHalf", server.GameModeCreative, -1, float32(-.5), 1, 0x0f},
			{"FlightDoubleTiny", server.GameModeCreative, -1, 1e-300, 1, 0x0f},
			{"FlightNegZero", server.GameModeCreative, -1, math.Copysign(0, -1), 0, 0x0d},
			{"FlightNaN", server.GameModeCreative, -1, math.NaN(), 1, 0x0f},
			{"FlightText", server.GameModeCreative, -1, "true", 0, 0x0d},
			{"FlightMissing", server.GameModeCreative, -1, nil, 0, 0x0d},
			{"SpectatorGround", server.GameModeSpectator, -1, int8(0), 1, 0x07},
		}},
		{"forced-creative", true, []flightFixture{
			{"ForceSpecFly", server.GameModeSpectator, -1, int8(1), 1, 0x0f},
			{"ForceSpecGround", server.GameModeSpectator, -1, int8(0), 0, 0x0d},
			{"ForceSurvFly", server.GameModeSurvival, -1, int8(1), 1, 0x0f},
		}},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			seed := filepath.Join(t.TempDir(), "world")
			var names []string
			for _, fixture := range scenario.cases {
				names = append(names, fixture.name)
				tag := map[string]any{
					"DataVersion":    int32(world.DataVersion26_2),
					"Dimension":      "minecraft:overworld",
					"UUID":           coldMotionUUIDNBT(server.OfflineUUID(fixture.name)),
					"Pos":            nbt.List{Elem: nbt.TagDouble, Items: []any{0.5, -60.0, 0.5}},
					"Health":         float32(20),
					"playerGameType": fixture.mode,
				}
				abilities := map[string]any{"flySpeed": float32(.125), "walkSpeed": float32(.3)}
				if fixture.saved != nil {
					abilities["flying"] = fixture.saved
				}
				tag["abilities"] = abilities
				if fixture.previous >= 0 {
					tag["previousPlayerGameType"] = fixture.previous
				}
				writeColdNativePlayer(t, seed, fixture.name, tag)
			}

			settings := map[string]string{
				"gamemode": "survival", "view-distance": "2", "simulation-distance": "2", "generate-structures": "false",
			}
			if scenario.forced {
				settings["gamemode"] = "creative"
				settings["force-gamemode"] = "true"
			}
			files := map[string]string{"ops.json": opsJSONFor(names...)}
			goDir := t.TempDir()
			for _, target := range []string{"vanilla", "mc-go", "vanilla-readback"} {
				t.Run(target, func(t *testing.T) {
					dir, input := goDir, seed
					if target != "mc-go" {
						dir = t.TempDir()
					}
					if target == "vanilla-readback" {
						input = filepath.Join(goDir, "world")
					}
					worldDir := filepath.Join(dir, "world")
					cpWorld(t, filepath.Join(input, "players", "data"), filepath.Join(worldDir, "players", "data"))

					port, ok := freePort()
					if !ok {
						t.Fatal("loopback port unavailable")
					}
					var addr string
					if target == "mc-go" {
						writeVanillaServerDir(t, dir, port, settings, files)
						addr = startMcGoCfg(t, port, func(s *server.Server) {
							properties, err := server.LoadServerProperties(filepath.Join(dir, "server.properties"))
							if err != nil {
								t.Fatal(err)
							}
							if err := s.ApplyProperties(properties, dir, map[string]bool{"server-port": true}); err != nil {
								t.Fatal(err)
							}
							s.ServerDir, s.OpsRequired = dir, true
							if err := s.LoadAdminFiles(); err != nil {
								t.Fatal(err)
							}
						})
					} else {
						started, stop := startVanillaInDir(t, jar, port, settings, files, dir)
						defer stop()
						addr = started
					}
					for _, fixture := range scenario.cases {
						t.Run(fixture.name, func(t *testing.T) {
							ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
							defer cancel()
							peer := compactSaveOpen(t, ctx, addr, 776, fixture.name)
							defer peer.Close()
							join := observeForceGameModeJoin(t, ctx, peer, fixture.name)
							mode := fixture.mode
							if scenario.forced {
								mode = server.GameModeCreative
							}
							if want := (forceGameModePair{mode, fixture.previous}); join.modes != want {
								t.Fatalf("Join modes %+v, want %+v", join.modes, want)
							}
							var abilities protocol.Buffer
							abilities.Byte(fixture.abilityMask)
							abilities.Float(.125)
							abilities.Float(.3)
							if !bytes.Equal(join.abilities[:], abilities.Bytes()) {
								t.Fatalf("opening abilities %x, want %x", join.abilities, abilities.Bytes())
							}
							d := movingBorderDriver{t: t, ctx: ctx, client: peer}
							const marker = "restored-flight"
							command := fmt.Sprintf("execute if data entity @s {abilities:{flying:%db}} run tellraw @s %q", fixture.restored, marker)
							if !slices.ContainsFunc(d.command(command), func(p conformance.Packet) bool {
								return compactSaveLiteralToken(p, marker)
							}) {
								t.Errorf("live abilities.flying did not match %db", fixture.restored)
							}
							movingBorderReply(t, d.command("save-all flush"), "commands.save.success")
							saved := readPlayerSaveNBT(t, worldDir, fixture.name)
							flags, _ := saved["abilities"].(map[string]any)
							if saved["playerGameType"] != mode || flags["flying"] != fixture.restored {
								t.Fatalf("saved mode %v and flying %T(%v), want mode %d and byte %d",
									saved["playerGameType"], flags["flying"], flags["flying"], mode, fixture.restored)
							}
						})
					}
				})
			}
		})
	}
}
