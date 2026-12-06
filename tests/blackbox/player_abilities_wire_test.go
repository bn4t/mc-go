package blackbox

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestPlayerAbilitySpeedsWireParity(t *testing.T) {
	const name = "AbilityWire"
	uuid := server.OfflineUUID(name)
	playerFile := filepath.Join("world", "players", "data", server.DashUUID(uuid)+".dat")
	player := encodedAbilitySpeedPlayer(t, uuid)
	var host *server.Server
	targets := requireBlackboxFiles(t, nil, map[string]string{
		playerFile: string(player), "ops.json": opsJSONFor(name),
	}, func(s *server.Server) {
		host = s
		dir := t.TempDir()
		path := filepath.Join(dir, playerFile)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, player, 0600); err != nil {
			t.Fatal(err)
		}
		s.WorldDir = filepath.Join(dir, "world")
		s.SetOpLevel(name, 4)
	})
	defer targets.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.addr, name)
			assertAbility := func(packets []conformance.Packet, flags byte, fly, walk float32) {
				t.Helper()
				var want protocol.Buffer
				want.Byte(flags)
				want.Float(fly)
				want.Float(walk)
				var found bool
				for _, p := range packets {
					if p.ID == server.IDPlayAbilitiesCB {
						found = true
						if !bytes.Equal(p.Data, want.Bytes()) {
							t.Fatalf("Player Abilities body %x, want %x", p.Data, want.Bytes())
						}
					}
				}
				if !found {
					t.Fatal("Player Abilities packet missing")
				}
			}
			assertAbility(peer.InitialPackets(), 0x0d, .125, .3)
			if target.name == "mc-go" {
				if err := host.SaveWorld(); err != nil {
					t.Fatal(err)
				}
				file, err := os.Open(filepath.Join(filepath.Dir(host.WorldDir), playerFile))
				if err != nil {
					t.Fatal(err)
				}
				defer file.Close()
				reader, err := gzip.NewReader(file)
				if err != nil {
					t.Fatal(err)
				}
				defer reader.Close()
				_, saved, err := nbt.ReadNamed(reader)
				if err != nil {
					t.Fatal(err)
				}
				root, _ := saved.(map[string]any)
				abilities, _ := root["abilities"].(map[string]any)
				if abilities["flySpeed"] != float32(.125) || abilities["walkSpeed"] != float32(.3) {
					t.Fatalf("saved ability speeds are %v and %v", abilities["flySpeed"], abilities["walkSpeed"])
				}
			}
			for _, step := range []struct {
				mode  string
				flags byte
			}{{"spectator", 7}, {"creative", 0x0d}, {"survival", 0}} {
				packets := capturePlayCommand(t, peer, "gamemode "+step.mode, server.IDPlayAbilitiesCB)
				assertAbility(packets, step.flags, .125, .3)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
			defer cancel()
			if err := peer.Command("kill @s"); err != nil {
				t.Fatal(err)
			}
			if _, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool {
				if p.ID != server.IDPlaySetHealth {
					return false
				}
				value, err := protocol.NewPacketReader(p.Data).Float()
				return err == nil && value == 0
			}); err != nil {
				t.Fatal(err)
			}
			if err := peer.SendPacket(server.IDPlayClientStatusSB, []byte{0}); err != nil {
				t.Fatal(err)
			}
			p := waitReconfigurationPacket(t, ctx, peer, server.IDPlayAbilitiesCB)
			assertAbility([]conformance.Packet{p}, 0, .05, .1)
		})
	}
}

func encodedAbilitySpeedPlayer(t *testing.T, uuid [16]byte) []byte {
	t.Helper()
	var out bytes.Buffer
	compressed := gzip.NewWriter(&out)
	root := map[string]any{
		"DataVersion":    int32(4903),
		"Dimension":      "minecraft:overworld",
		"Pos":            nbt.List{Elem: nbt.TagDouble, Items: []any{0.5, -60.0, 0.5}},
		"Rotation":       nbt.List{Elem: nbt.TagFloat, Items: []any{float32(0), float32(0)}},
		"Health":         float32(20),
		"playerGameType": int32(1),
		"UUID": []int32{
			int32(binary.BigEndian.Uint32(uuid[0:4])), int32(binary.BigEndian.Uint32(uuid[4:8])),
			int32(binary.BigEndian.Uint32(uuid[8:12])), int32(binary.BigEndian.Uint32(uuid[12:16])),
		},
		"abilities": map[string]any{
			"flySpeed": float32(.125), "walkSpeed": float32(.3), "mayfly": int8(1), "mayBuild": int8(1),
			"invulnerable": int8(1), "instabuild": int8(1), "flying": int8(0),
		},
	}
	if err := nbt.WriteNamed(compressed, "", root); err != nil {
		t.Fatal(err)
	}
	if err := compressed.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}
