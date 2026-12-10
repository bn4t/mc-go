//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

func TestColdPlayerEndCreditsNativeSaveParity(t *testing.T) {
	jar := blackboxJar(t)
	cases := []struct {
		name string
		flag any
		seen int8
		x    int
	}{
		{"CreditsWide", int16(256), 0, 8},
		{"CreditsFraction", float32(-.5), 1, 40},
	}
	seed := filepath.Join(t.TempDir(), "world")
	var names []string
	for _, fixture := range cases {
		names = append(names, fixture.name)
		writeColdNativePlayer(t, seed, fixture.name, map[string]any{
			"DataVersion":    int32(world.DataVersion26_2),
			"Dimension":      "minecraft:overworld",
			"UUID":           coldMotionUUIDNBT(server.OfflineUUID(fixture.name)),
			"Pos":            nbt.List{Elem: nbt.TagDouble, Items: []any{0.5, -60.0, 0.5}},
			"Health":         float32(20),
			"playerGameType": int32(server.GameModeCreative),
			"seenCredits":    fixture.flag,
		})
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
					map[string]string{"gamemode": "creative", "view-distance": "2", "simulation-distance": "2", "generate-structures": "false"},
					map[string]string{"ops.json": opsJSONFor(names...)}, dir)
				defer stop()
				addr = address
			}

			for _, fixture := range cases {
				t.Run(fixture.name, func(t *testing.T) {
					ctx, cancel := context.WithTimeout(t.Context(), 50*time.Second)
					defer cancel()
					peer := compactSaveOpen(t, ctx, addr, 776, fixture.name)
					defer peer.Close()
					const marker = "credits-before-exit"
					command := fmt.Sprintf("execute if data entity @s {seenCredits:%db} run tellraw @s %q", fixture.seen, marker)
					if !slices.ContainsFunc(capturePlayCommand(t, peer, command), func(p conformance.Packet) bool {
						return compactSaveLiteralToken(p, marker)
					}) {
						t.Fatalf("cold seenCredits did not match %db", fixture.seen)
					}
					d := movingBorderDriver{t: t, ctx: ctx, client: peer}
					movingBorderReply(t, d.command("save-all flush"), "commands.save.success")
					if saved := readPlayerSaveNBT(t, worldDir, fixture.name)["seenCredits"]; saved != fixture.seen {
						t.Fatalf("pre-contact seenCredits = %T(%v), want %db", saved, saved, fixture.seen)
					}
					if target == "mc-go" {
						player := filepath.Join("players", "data", server.DashUUID(server.OfflineUUID(fixture.name))+".dat")
						data, err := os.ReadFile(filepath.Join(worldDir, player))
						if err != nil {
							t.Fatal(err)
						}
						if err := os.WriteFile(filepath.Join(readbackWorld, player), data, 0o600); err != nil {
							t.Fatal(err)
						}
					}

					stageEndCreditsExit(t, ctx, peer, fixture.x)
					if err := peer.Command(fmt.Sprintf("setblock %d 101 8 minecraft:end_portal", fixture.x)); err != nil {
						t.Fatal(err)
					}
					exit, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool {
						return p.ID == server.IDPlayRespawn || p.ID == server.IDPlayDisconnect ||
							p.ID == server.IDPlayGameEvent && len(p.Data) != 0 && p.Data[0] == 4
					})
					if err != nil {
						t.Fatal(err)
					}
					if fixture.seen == 0 {
						if exit.ID != server.IDPlayGameEvent || !bytes.Equal(exit.Data, []byte{4, 0, 0, 0, 0}) {
							t.Fatalf("first exit = %#x %x, want Win Game", exit.ID, exit.Data)
						}
						sendChatWirePacket(t, peer, server.IDPlayClientStatusSB, []byte{0})
						assertEndCreditsRespawn(t, ctx, peer, "minecraft:overworld", 1)
					} else {
						if exit.ID != server.IDPlayRespawn {
							t.Fatalf("returning player's exit = %#x %x, want Respawn", exit.ID, exit.Data)
						}
						respawn := decodeRespawnBlackbox(t, "returning End exit", exit.Data)
						if respawn.dim != "minecraft:overworld" || respawn.cooldown != 10 || respawn.dataKept != 3 {
							t.Fatalf("returning player's Respawn = %+v, want Overworld, cooldown 10 and data-kept mask 3", respawn)
						}
					}
					waitReconfigurationPacket(t, ctx, peer, server.IDPlaySyncPos)
				})
			}
		}) {
			return
		}
	}
}
