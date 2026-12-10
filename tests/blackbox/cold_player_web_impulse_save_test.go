//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

func TestColdPlayerWebImpulseNativeSaveParity(t *testing.T) {
	jar := blackboxJar(t)
	const webZ = 8
	const startX, y, z = 10.5, -57.5, webZ + 0.5
	start := [3]float64{startX, y, z}
	impact := nbt.List{Elem: nbt.TagDouble, Items: []any{startX, y, z}}
	cases := []struct {
		name       string
		endX       float64
		webX, webY int
		mode       int32
		grace      int32
		cleared    bool
		gravityTag any
		noGravity  bool
	}{
		{"WebImpactAir", 13.5, 0, 0, server.GameModeSurvival, 0, false, nil, false},
		{"WebImpactFeet", 13.5, 13, -58, server.GameModeSurvival, 0, true, nil, false},
		{"WebImpactHead", 13.5, 13, -56, server.GameModeSurvival, 0, true, nil, false},
		{"WebImpactCross", 14.5, 12, -58, server.GameModeSurvival, 0, true, nil, false},
		{"WebImpactSpec", 13.5, 13, -58, server.GameModeSpectator, 0, true, nil, false},
		{"WebImpactActive", 13.5, 13, -58, server.GameModeSurvival, 1000, false, nil, false},
		{"WebImpactNeg", 13.5, 13, -58, server.GameModeSurvival, -7, false, nil, false},
		{"WebImpactStill", startX, 10, -58, server.GameModeSurvival, 0, true, nil, false},
		{"WebImpactBelow", 13.5, 13, -59, server.GameModeSurvival, 0, true, nil, false},
		{"WebNoGravity", 13.5, 13, -59, server.GameModeSurvival, 0, false, int8(1), true},
		{"WebGravityNum", 13.5, 13, -59, server.GameModeSurvival, 0, false, float64(-7), true},
		{"WebGravityText", 13.5, 13, -59, server.GameModeSurvival, 0, true, "true", false},
	}
	seed := filepath.Join(t.TempDir(), "world")
	readback := filepath.Join(t.TempDir(), "world")
	if err := os.MkdirAll(filepath.Join(readback, "players", "data"), 0o700); err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, row := range cases {
		names = append(names, row.name)
		saved := map[string]any{
			"DataVersion":    int32(world.DataVersion26_2),
			"Dimension":      "minecraft:overworld",
			"UUID":           coldMotionUUIDNBT(server.OfflineUUID(row.name)),
			"Pos":            impact,
			"Health":         float32(20),
			"playerGameType": row.mode,
			coldImpactKey:    impact,
			coldImpulseGrace: row.grace,
		}
		if row.gravityTag != nil {
			saved["NoGravity"] = row.gravityTag
		}
		writeColdNativePlayer(t, seed, row.name, saved)
	}
	props := map[string]string{"view-distance": "2", "simulation-distance": "2", "generate-structures": "false"}
	files := map[string]string{"ops.json": opsJSONFor(names...)}
	for _, target := range []string{"vanilla", "mc-go", "vanilla-readback"} {
		t.Run(target, func(t *testing.T) {
			worldDir := readback
			if target != "vanilla-readback" {
				worldDir = filepath.Join(t.TempDir(), "world")
				cpWorld(t, seed, worldDir)
			}
			var addr string
			if target == "mc-go" {
				s, address, closeGo := nativeSavePublicServer(t, worldDir)
				defer closeGo()
				for _, name := range names {
					s.SetOpLevel(name, 4)
				}
				addr = address
			} else {
				address, stop := startVanillaInDir(t, jar, expiryPort(t), props, files, filepath.Dir(worldDir))
				defer stop()
				addr = address
			}
			for _, row := range cases {
				t.Run(row.name, func(t *testing.T) {
					ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
					defer cancel()
					client := compactSaveOpen(t, ctx, addr, 776, row.name)
					defer client.Close()
					d := &movingBorderDriver{t: t, ctx: ctx, client: client}
					end := [3]float64{row.endX, y, z}
					if row.webY == -59 {
						checkColdWebGravity(t, d, row.noGravity)
					}
					assertPos := func(pos [3]float64) {
						t.Helper()
						command := fmt.Sprintf(`execute positioned %g %g %g if entity @s[distance=..0.000001] if data entity @s {OnGround:0b} run tellraw @s "web-airborne"`, pos[0], pos[1], pos[2])
						waitColdFireFrames(t, d, command, "web-airborne")
					}
					assertImpact := func(cleared bool) {
						t.Helper()
						if cleared {
							movingBorderReply(t, d.command("data get entity @s "+coldImpactKey), "arguments.nbtpath.nothing_found")
						} else if got := windEntityDataVector(t, d, "@s", coldImpactKey); got != start {
							t.Fatalf("live impact=%v, want %v", got, start)
						}
					}
					if target == "vanilla-readback" {
						assertPos(end)
						assertImpact(row.cleared)
						return
					}
					assertPos(start)
					assertImpact(false)
					var webPos string
					if row.webX != 0 {
						webPos = fmt.Sprintf("%d %d %d", row.webX, row.webY, webZ)
						movingBorderReply(t, d.command("setblock "+webPos+" minecraft:cobweb"), "commands.setblock.success")
						movingBorderReply(t, d.command("execute if block "+webPos+" minecraft:cobweb"), "commands.execute.conditional.pass")
					}
					if row.webY == -59 && !row.noGravity {
						for {
							motion := windEntityDataVector(t, d, "@s", "Motion")
							if motion[1] < -0.6 {
								break
							}
							if ctx.Err() != nil {
								t.Fatalf("player had no descent reaching the web, last motion %v", motion)
							}
							time.Sleep(10 * time.Millisecond)
						}
					}
					if start != end {
						if err := client.Move(end[0], end[1], end[2], 0, 0, false); err != nil {
							t.Fatal(err)
						}
					}
					assertPos(end)
					if start == end || row.webY == -59 && row.cleared {
						waitColdFireFrames(t, d, `execute unless data entity @s `+coldImpactKey+` run tellraw @s "web-tick-reset"`, "web-tick-reset")
					}
					assertImpact(row.cleared)
					if row.noGravity {
						if motion := windEntityDataVector(t, d, "@s", "Motion"); motion != ([3]float64{}) {
							t.Fatalf("motion after gravity-disabled movement = %v", motion)
						}
					}
					movingBorderReply(t, d.command("save-all flush"), "commands.save.success")
					saved := readPlayerSaveNBT(t, worldDir, row.name)
					var wantImpact any = impact
					if row.cleared {
						wantImpact = nil
					}
					if !reflect.DeepEqual(saved[coldImpactKey], wantImpact) {
						t.Fatalf("saved impact=%#v, want %#v", saved[coldImpactKey], wantImpact)
					}
					var wantNoGravity any
					if row.noGravity {
						wantNoGravity = int8(1)
					}
					if got := saved["NoGravity"]; got != wantNoGravity {
						t.Fatalf("saved NoGravity=%#v, want %#v", got, wantNoGravity)
					}
					if gotGrace, ok := saved[coldImpulseGrace].(int32); !ok || (row.grace <= 0 && gotGrace != row.grace) || (row.grace > 0 && (gotGrace <= 0 || gotGrace > row.grace)) {
						t.Fatalf("saved grace=%#v, want %d or its active countdown", saved[coldImpulseGrace], row.grace)
					}
					if target == "mc-go" {
						path := filepath.Join("players", "data", server.DashUUID(server.OfflineUUID(row.name))+".dat")
						data, err := os.ReadFile(filepath.Join(worldDir, path))
						if err != nil {
							t.Fatal(err)
						}
						if err := os.WriteFile(filepath.Join(readback, path), data, 0o600); err != nil {
							t.Fatal(err)
						}
					}
					if webPos != "" {
						movingBorderReply(t, d.command("setblock "+webPos+" minecraft:air"), "commands.setblock.success")
					}
					if row.name == "WebNoGravity" {
						movingBorderReply(t, d.command("kill @s"), "commands.kill.success.single")
						sendChatWirePacket(t, client, server.IDPlayClientStatusSB, []byte{0})
						if _, err := client.WaitPacket(ctx, func(p conformance.Packet) bool { return p.ID == server.IDPlayRespawn }); err != nil {
							t.Fatalf("waiting for reset body: %v", err)
						}
						movingBorderReply(t, d.command("data get entity @s NoGravity"), "arguments.nbtpath.nothing_found")
					}
				})
			}
		})
	}
}

func checkColdWebGravity(t *testing.T, d *movingBorderDriver, want bool) {
	t.Helper()
	var found bool
	for _, p := range d.client.InitialPackets() {
		if p.ID != server.IDPlayEntityMetadata {
			continue
		}
		body := bytes.NewReader(p.Data)
		id, err := protocol.ReadVarInt(body)
		if err != nil {
			t.Fatal(err)
		}
		if id != d.client.EntityID {
			continue
		}
		metadata, err := readCompatMetadata(body)
		if err != nil {
			t.Fatal(err)
		}
		if flag, present := metadata[5]; present {
			if flag != byte(1) {
				t.Fatalf("unexpected opening NoGravity metadata: %#v", flag)
			}
			found = true
		}
	}
	if found != want {
		t.Fatalf("opening NoGravity metadata present=%t, want %t", found, want)
	}
	packets := d.command("data get entity @s NoGravity")
	if !want {
		movingBorderReply(t, packets, "arguments.nbtpath.nothing_found")
		return
	}
	args := movingBorderReply(t, packets, "commands.data.entity.query")
	if len(args) != 2 || playerRotationTextBB(args[1]) != "1b" {
		t.Fatalf("unexpected live NoGravity: %#v", args)
	}
}
