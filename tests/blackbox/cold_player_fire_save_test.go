//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"os"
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

func TestColdPlayerFireNativeSaveParity(t *testing.T) {
	const actor, inactive = "ColdFireSave", "ColdFireWrapped"
	jar := blackboxJar(t)
	seed := filepath.Join(t.TempDir(), "world")
	for name, fire := range map[string]any{actor: int16(321), inactive: int32(65536)} {
		writeColdNativePlayer(t, seed, name, map[string]any{
			"DataVersion":    int32(world.DataVersion26_2),
			"Dimension":      "minecraft:overworld",
			"UUID":           coldMotionUUIDNBT(server.OfflineUUID(name)),
			"Pos":            nbt.List{Elem: nbt.TagDouble, Items: []any{0.5, -60.0, 0.5}},
			"Fire":           fire,
			"Health":         float32(20),
			"playerGameType": int32(server.GameModeSurvival),
		})
	}
	const functionName = "coldfire:death_frame"
	pack := filepath.Join(seed, "datapacks", "coldfire")
	functions := filepath.Join(pack, "data", "coldfire", "function")
	if err := os.MkdirAll(functions, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pack, "pack.mcmeta"), []byte(`{"pack":{"description":"cold player fire","min_format":107,"max_format":107}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	function := "execute store result score BeforeFire ColdFire run data get entity @s Fire\n" +
		"kill @s\n" +
		"execute store result score AfterFire ColdFire run data get entity @s Fire\n"
	if err := os.WriteFile(filepath.Join(functions, "death_frame.mcfunction"), []byte(function), 0o600); err != nil {
		t.Fatal(err)
	}

	goWorld := filepath.Join(t.TempDir(), "world")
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
			if target == "mc-go" {
				worldDir = goWorld
			}
			if target != "vanilla-readback" {
				cpWorld(t, seed, worldDir)
			}
			var addr string
			if target == "mc-go" {
				s, address, stop := nativeSavePublicServer(t, worldDir)
				defer stop()
				s.SetOpLevel(actor, 4)
				s.SetOpLevel(inactive, 4)
				addr = address
			} else {
				address, stop := startVanillaInDir(t, jar, expiryPort(t),
					map[string]string{"gamemode": "survival", "view-distance": "2", "simulation-distance": "2",
						"generate-structures": "false", "initial-enabled-packs": "vanilla,file/coldfire"},
					map[string]string{"ops.json": opsJSONFor(actor, inactive)}, dir)
				defer stop()
				addr = address
			}

			t.Run("active", func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), 35*time.Second)
				defer cancel()
				peer := compactSaveOpen(t, ctx, addr, 776, actor)
				defer peer.Close()
				var openingSeen, burningSeen bool
				for _, packet := range peer.InitialPackets() {
					flags, present, ours := coldPlayerFireMetadata(t, packet, peer.EntityID)
					if !ours {
						continue
					}
					if !openingSeen {
						openingSeen = true
						if present && flags&1 != 0 {
							t.Fatal("opening metadata already showed burning")
						}
					} else if present && flags&1 != 0 {
						burningSeen = true
					}
				}
				if !openingSeen {
					t.Fatal("missing opening player metadata")
				}
				if !burningSeen {
					if _, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool {
						flags, present, ours := coldPlayerFireMetadata(t, p, peer.EntityID)
						return ours && present && flags&1 != 0
					}); err != nil {
						t.Fatalf("waiting for the first burning update: %v", err)
					}
				}
				d := movingBorderDriver{t: t, ctx: ctx, client: peer}
				movingBorderReply(t, d.command("save-all flush"), "commands.save.success")
				saved, ok := readPlayerSaveNBT(t, worldDir, actor)["Fire"].(int16)
				if !ok || saved <= 0 || saved > 321 {
					t.Fatalf("active Fire = %v, want a positive signed-short countdown from 321", saved)
				}
				if target == "mc-go" {
					player := filepath.Join("players", "data", server.DashUUID(server.OfflineUUID(actor))+".dat")
					data, err := os.ReadFile(filepath.Join(worldDir, player))
					if err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(filepath.Join(readbackWorld, player), data, 0o600); err != nil {
						t.Fatal(err)
					}
				}

				movingBorderReply(t, d.command("scoreboard objectives add ColdFire dummy"), "commands.scoreboard.objectives.add.success")
				movingBorderReply(t, d.command("scoreboard objectives add ColdFireTime minecraft.custom:minecraft.play_time"), "commands.scoreboard.objectives.add.success")
				waitColdFireFrames(t, &d, `execute if score @s ColdFireTime matches 65.. run tellraw @s "cold-fire-ready"`, "cold-fire-ready")
				cleared := func(p conformance.Packet) bool {
					flags, present, ours := coldPlayerFireMetadata(t, p, peer.EntityID)
					return ours && present && flags&1 == 0
				}
				deathPackets := capturePlayCommand(t, peer, "function "+functionName, server.IDPlayEntityMetadata)
				movingBorderReply(t, deathPackets, "commands.function.scheduled.single")
				if !slices.ContainsFunc(deathPackets, cleared) {
					if _, err := peer.WaitPacket(ctx, cleared); err != nil {
						t.Fatalf("waiting for extinguished death metadata: %v", err)
					}
				}
				score := func(name string) int32 {
					return readEndReturnInteger(t, &d, "scoreboard players get "+name+" ColdFire", "commands.scoreboard.players.get.success")
				}
				if before, after := score("BeforeFire"), score("AfterFire"); before <= 0 || after != 0 {
					t.Fatalf("same-command Fire before death = %d, after = %d, want positive then zero", before, after)
				}
				checkColdFireInactive(t, &d, worldDir, actor)
				sendChatWirePacket(t, peer, server.IDPlayClientStatusSB, []byte{0})
				if _, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool { return p.ID == server.IDPlayRespawn }); err != nil {
					t.Fatalf("waiting for respawn: %v", err)
				}
				checkColdFireInactive(t, &d, worldDir, actor)
			})

			if target == "vanilla-readback" {
				return
			}
			t.Run("wide-input", func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
				defer cancel()
				peer := compactSaveOpen(t, ctx, addr, 776, inactive)
				defer peer.Close()
				d := movingBorderDriver{t: t, ctx: ctx, client: peer}
				movingBorderReply(t, d.command("scoreboard objectives add FireWrapTime minecraft.custom:minecraft.play_time"), "commands.scoreboard.objectives.add.success")
				waitColdFireFrames(t, &d, `execute if score @s FireWrapTime matches 6.. run tellraw @s "fire-wrap-ready"`, "fire-wrap-ready")
				checkColdFireInactive(t, &d, worldDir, inactive)
			})
		}) {
			return
		}
	}
}

func waitColdFireFrames(t *testing.T, d *movingBorderDriver, condition, marker string) {
	t.Helper()
	for !slices.ContainsFunc(d.command(condition), func(p conformance.Packet) bool {
		return compactSaveLiteralToken(p, marker)
	}) {
		if d.ctx.Err() != nil {
			t.Fatalf("missing receipt %q for %q", marker, condition)
		}
	}
}

func checkColdFireInactive(t *testing.T, d *movingBorderDriver, dir, name string) {
	t.Helper()
	waitColdFireFrames(t, d, `execute if data entity @s {Fire:-20s} run tellraw @s "fire-inactive"`, "fire-inactive")
	movingBorderReply(t, d.command("save-all flush"), "commands.save.success")
	if got := readPlayerSaveNBT(t, dir, name)["Fire"]; got != int16(-20) {
		t.Fatalf("saved Fire = %T(%v), want signed-short -20", got, got)
	}
}

func coldPlayerFireMetadata(t *testing.T, p conformance.Packet, entityID int32) (flags byte, present, ours bool) {
	t.Helper()
	if p.ID != server.IDPlayEntityMetadata {
		return 0, false, false
	}
	r := bytes.NewReader(p.Data)
	id, err := protocol.ReadVarInt(r)
	if err != nil {
		t.Fatalf("metadata entity ID: %v", err)
	}
	if id != entityID {
		return 0, false, false
	}
	entries, err := readCompatMetadata(r)
	if err != nil {
		t.Fatalf("player metadata: %v", err)
	}
	value, present := entries[0]
	if !present {
		return 0, false, true
	}
	flags, ok := value.(byte)
	if !ok {
		t.Fatalf("shared flags = %T(%v), want byte", value, value)
	}
	return flags, present, true
}
