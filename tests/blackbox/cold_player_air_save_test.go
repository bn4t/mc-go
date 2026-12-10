//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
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

func TestColdPlayerAirNativeSaveParity(t *testing.T) {
	const watcher, overMax, respawn = "AirSaveWatcher", "AirSaveOverMax", "AirSaveRespawn"
	type airCase struct {
		name    string
		saved   any
		opening int32
	}
	cases := []airCase{
		{"AirSaveDefault", nil, 300},
		{"AirSaveZero", int16(0), 0},
		{"AirSaveNegative", int16(-7), -7},
		{"AirSavePartial", int16(41), 41},
		{overMax, int16(400), 400},
		{"AirSaveWide", int32(65536), 65536},
		{"AirSaveFloat", float32(-7.5), -8},
		{respawn, int16(400), 400},
	}
	jar := blackboxJar(t)
	seed := filepath.Join(t.TempDir(), "world")
	var names []string
	for _, fixture := range append(slices.Clone(cases), airCase{name: watcher}) {
		names = append(names, fixture.name)
		tag := map[string]any{
			"DataVersion":    int32(world.DataVersion26_2),
			"Dimension":      "minecraft:overworld",
			"UUID":           coldMotionUUIDNBT(server.OfflineUUID(fixture.name)),
			"Pos":            nbt.List{Elem: nbt.TagDouble, Items: []any{0.5, -60.0, 0.5}},
			"Health":         float32(20),
			"playerGameType": int32(server.GameModeSurvival),
		}
		if fixture.saved != nil {
			tag["Air"] = fixture.saved
		}
		writeColdNativePlayer(t, seed, fixture.name, tag)
	}
	worldGo := filepath.Join(t.TempDir(), "world")
	for _, target := range []string{"vanilla", "mc-go", "vanilla-readback"} {
		if !t.Run(target, func(t *testing.T) {
			dir, input, list := t.TempDir(), seed, cases
			worldDir := filepath.Join(dir, "world")
			switch target {
			case "mc-go":
				worldDir = worldGo
			case "vanilla-readback":
				input = worldGo
				list = []airCase{{name: overMax, opening: 400}}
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
				port, ok := freePort()
				if !ok {
					t.Fatal("loopback port unavailable")
				}
				address, stop := startVanillaInDir(t, jar, port,
					map[string]string{"gamemode": "survival", "view-distance": "2", "simulation-distance": "2", "generate-structures": "false"},
					map[string]string{"ops.json": opsJSONFor(names...)}, dir)
				defer stop()
				addr = address
			}
			for _, fixture := range list {
				t.Run(fixture.name, func(t *testing.T) {
					ctx, cancel := context.WithTimeout(t.Context(), 35*time.Second)
					defer cancel()
					var witness *conformance.PlayClient
					if fixture.name == overMax {
						witness = compactSaveOpen(t, ctx, addr, 776, watcher)
						defer witness.Close()
					}
					peer := compactSaveOpen(t, ctx, addr, 776, fixture.name)
					defer peer.Close()
					checkColdPlayerAirOpening(t, ctx, peer, fixture.opening)
					if witness != nil {
						if _, err := witness.WaitPacket(ctx, func(p conformance.Packet) bool {
							air, present, matches := coldPlayerAirMetadata(t, p, peer.EntityID)
							if matches && (!present || air != fixture.opening) {
								t.Fatalf("watcher pairing Air = %d, present=%v, want %d", air, present, fixture.opening)
							}
							return matches
						}); err != nil {
							t.Fatalf("waiting for Air in watcher pairing: %v", err)
						}
					}
					d := movingBorderDriver{t: t, ctx: ctx, client: peer}
					saveAir := func() int16 {
						t.Helper()
						movingBorderReply(t, d.command("save-all flush"), "commands.save.success")
						tag := readPlayerSaveNBT(t, worldDir, fixture.name)
						got, ok := tag["Air"].(int16)
						if !ok {
							t.Fatalf("saved Air = %T(%v), want a signed short", tag["Air"], tag["Air"])
						}
						return got
					}
					saved := saveAir()
					switch {
					case fixture.opening >= 300:
						if saved != int16(fixture.opening) {
							t.Fatalf("saved Air = %d, want %d", saved, int16(fixture.opening))
						}
					case saved != 300 && (int32(saved) < fixture.opening+8 || saved > 300 || (int32(saved)-fixture.opening)%4 != 0):
						t.Fatalf("saved Air = %d, want a refilled value from %d", saved, fixture.opening)
					}
					if fixture.name == respawn {
						checkColdPlayerAirRespawn(t, &d)
						if saved := saveAir(); saved != 300 {
							t.Fatalf("respawn saved Air = %d, want 300", saved)
						}
					}
				})
			}
		}) {
			return
		}
	}
}

func coldPlayerAirMetadata(t *testing.T, packet conformance.Packet, entityID int32) (air int32, present, matches bool) {
	t.Helper()
	if packet.ID != server.IDPlayEntityMetadata {
		return 0, false, false
	}
	r := bytes.NewReader(packet.Data)
	id, err := protocol.ReadVarInt(r)
	if err != nil {
		t.Fatalf("metadata entity ID: %v", err)
	}
	if id != entityID {
		return 0, false, false
	}
	entries, err := readCompatMetadata(r)
	if err != nil {
		t.Fatalf("metadata for entity %d: %v", id, err)
	}
	value, present := entries[1]
	if !present {
		return 0, false, true
	}
	air, ok := value.(int32)
	if !ok {
		t.Fatalf("metadata Air = %T(%v), want VarInt", value, value)
	}
	return air, true, true
}

func checkColdPlayerAirOpening(t *testing.T, ctx context.Context, peer *conformance.PlayClient, want int32) {
	t.Helper()
	seen := false
	var refill []int32
	observe := func(p conformance.Packet) bool {
		air, present, matches := coldPlayerAirMetadata(t, p, peer.EntityID)
		if !matches {
			return false
		}
		if seen {
			if present {
				refill = append(refill, air)
			}
		} else {
			seen = true
			if present != (want != 300) || present && air != want {
				t.Fatalf("opening Air = %d, present=%v, want %d", air, present, want)
			}
		}
		return want >= 300 || len(refill) >= 2
	}
	for _, packet := range peer.InitialPackets() {
		if observe(packet) {
			break
		}
	}
	if !seen || want < 300 && len(refill) < 2 {
		if _, err := peer.WaitPacket(ctx, observe); err != nil {
			t.Fatalf("waiting for Air metadata: %v", err)
		}
	}
	if want < 300 && !slices.Equal(refill, []int32{want + 4, want + 8}) {
		t.Fatalf("first Air refills = %v, want %d then %d", refill, want+4, want+8)
	}
}

func checkColdPlayerAirRespawn(t *testing.T, d *movingBorderDriver) {
	t.Helper()
	movingBorderReply(t, d.command("scoreboard objectives add ColdAirTicks minecraft.custom:minecraft.play_time"), "commands.scoreboard.objectives.add.success")
	for !slices.ContainsFunc(d.command(`execute if score @s ColdAirTicks matches 65.. run tellraw @s "cold-air-ready"`), func(p conformance.Packet) bool {
		return compactSaveLiteralToken(p, "cold-air-ready")
	}) {
		if d.ctx.Err() != nil {
			t.Fatal("player did not finish the initial damage grace window")
		}
	}
	movingBorderReply(t, d.command("kill @s"), "commands.kill.success.single")
	if !slices.ContainsFunc(d.command(`execute if data entity @s {Air:400s} run tellraw @s "old-air"`), func(p conformance.Packet) bool {
		return compactSaveLiteralToken(p, "old-air")
	}) {
		t.Fatal("dead body lost its restored air")
	}
	sendChatWirePacket(t, d.client, server.IDPlayClientStatusSB, []byte{0})
	if _, err := d.client.WaitPacket(d.ctx, func(p conformance.Packet) bool { return p.ID == server.IDPlayRespawn }); err != nil {
		t.Fatalf("waiting for respawn: %v", err)
	}
	if !slices.ContainsFunc(d.command(`execute if data entity @s {Air:300s} run tellraw @s "fresh-air"`), func(p conformance.Packet) bool {
		return compactSaveLiteralToken(p, "fresh-air")
	}) {
		t.Fatal("replacement player did not have its default air supply")
	}
}
