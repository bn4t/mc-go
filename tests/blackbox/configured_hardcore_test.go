//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestConfiguredHardcoreWorldParity(t *testing.T) {
	if os.Getenv(targetProp) != "" {
		t.Skip("fresh worlds and property changes require local servers")
	}
	jar := blackboxJar(t)
	for _, endpoint := range []string{"vanilla", "mc-go"} {
		t.Run(endpoint, func(t *testing.T) {
			for _, world := range []struct {
				name, difficulty string
				hardcore         bool
				difficultyID     byte
			}{
				{"hardcore", "hard", true, server.DifficultyHard},
				{"ordinary", "easy", false, server.DifficultyEasy},
			} {
				t.Run(world.name, func(t *testing.T) {
					dir := t.TempDir()
					for _, phase := range []struct {
						name               string
						configuredHardcore bool
					}{
						{"create", world.hardcore},
						{"reopen", !world.hardcore},
					} {
						t.Run(phase.name, func(t *testing.T) {
							port, ok := freePort()
							if !ok {
								t.Skip("loopback binds blocked in this environment")
							}
							properties := map[string]string{
								"hardcore":      strconv.FormatBool(phase.configuredHardcore),
								"difficulty":    "easy",
								"view-distance": "2", "simulation-distance": "2",
							}
							writeVanillaServerDir(t, dir, port, properties, nil)
							addr, saveAndStop := startConfiguredDifficultyWorld(t, endpoint, jar, dir, port)
							ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
							defer cancel()
							client := compactSaveOpen(t, ctx, addr, 776, "HardcoreConfig")
							defer client.Close()
							var joinCount, difficultyCount int
							for _, packet := range client.InitialPackets() {
								switch packet.ID {
								case server.IDPlayJoinGame:
									joinCount++
									body := protocol.NewPacketReader(packet.Data)
									if _, err := body.Int(); err != nil {
										t.Fatal(err)
									}
									flag, err := body.Bool()
									if err != nil || flag != world.hardcore {
										t.Errorf("Join Game hardcore = %t, %v, want %t", flag, err, world.hardcore)
									}
								case server.IDPlayDifficulty:
									difficultyCount++
									if want := []byte{world.difficultyID, 0}; !bytes.Equal(packet.Data, want) {
										t.Errorf("Change Difficulty = %x, want %x", packet.Data, want)
									}
								}
							}
							if joinCount != 1 || difficultyCount != 1 {
								t.Errorf("initial packet counts: Join Game=%d Change Difficulty=%d, want one of each", joinCount, difficultyCount)
							}
							var ping protocol.Buffer
							ping.Long(0x23c0cafe)
							mixedSend(t, client, server.IDPlayPingRequestSB, ping.Bytes())
							pong, err := client.WaitPacket(ctx, func(packet conformance.Packet) bool {
								return packet.ID == server.IDPlayPongResponseCB
							})
							if err != nil || !bytes.Equal(pong.Data, ping.Bytes()) {
								t.Fatalf("Play Pong = %x, %v, want %x", pong.Data, err, ping.Bytes())
							}
							_ = client.Close()
							saveAndStop()
							saved := readWorldDifficultySettings(t, filepath.Join(dir, "world"))
							var hardcoreByte int8
							if world.hardcore {
								hardcoreByte = 1
							}
							if saved["difficulty"] != world.difficulty || saved["locked"] != int8(0) || saved["hardcore"] != hardcoreByte {
								t.Errorf("saved settings = %#v, want difficulty %s, unlocked and hardcore byte %d", saved, world.difficulty, hardcoreByte)
							}
							t.Logf("saved difficulty settings: %#v", saved)
						})
					}
				})
			}
		})
	}
}

func startConfiguredDifficultyWorld(t *testing.T, endpoint, jar, dir string, port int) (string, func()) {
	t.Helper()
	if endpoint == "vanilla" {
		addr, say, wait := vanillaConsoleExisting(t, jar, port, dir)
		return addr, func() {
			say("save-all flush")
			say("stop")
			if code := wait(); code != 0 {
				t.Fatalf("Java stop exit = %d:\n%s", code, vanillaLogTailText(dir))
			}
		}
	}
	var runtime *server.Server
	addr := startMcGoCfg(t, port, func(s *server.Server) {
		runtime = s
		properties, err := server.LoadServerProperties(filepath.Join(dir, "server.properties"))
		if err != nil {
			t.Fatal(err)
		}
		if err := s.ApplyProperties(properties, dir, map[string]bool{"server-port": true}); err != nil {
			t.Fatal(err)
		}
	})
	return addr, func() {
		if err := runtime.SaveWorld(); err != nil {
			t.Fatal(err)
		}
	}
}
