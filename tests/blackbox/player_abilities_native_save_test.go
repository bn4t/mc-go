//go:build blackbox

package blackbox

import (
	"path/filepath"
	"testing"

	"mc-go/internal/server"
)

func TestPlayerAbilityFlagsNativeSaveParity(t *testing.T) {
	const name = "AbilitySave"
	mcgoWorld := filepath.Join(t.TempDir(), "world")
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(name)}, func(s *server.Server) {
		s.WorldDir = mcgoWorld
		s.SetOpLevel(name, 4)
	})
	defer targets.cleanup()

	for _, target := range []struct{ name, addr, world string }{
		{"vanilla", targets.vanilla, filepath.Join(vanillaDirForDebug, "world")},
		{"mc-go", targets.mcgo, mcgoWorld},
	} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.addr, name)
			for _, step := range []struct {
				mode string
				id   int32
				want [5]int8
			}{
				{"survival", 0, [5]int8{0, 0, 0, 0, 1}},
				{"creative", 1, [5]int8{0, 1, 1, 1, 1}},
				{"spectator", 3, [5]int8{1, 0, 1, 1, 0}},
				{"adventure", 2, [5]int8{0, 0, 0, 0, 0}},
			} {
				movingBorderReply(t, capturePlayCommand(t, peer, "gamemode "+step.mode), "commands.gamemode.success.self")
				movingBorderReply(t, capturePlayCommand(t, peer, "save-all flush"), "commands.save.success")
				root := readPlayerSaveNBT(t, target.world, name)
				if got := root["playerGameType"]; got != step.id {
					t.Fatalf("%s playerGameType = %#v, want int32(%d)", step.mode, got, step.id)
				}
				abilities, ok := root["abilities"].(map[string]any)
				if !ok {
					t.Fatalf("%s abilities = %#v", step.mode, root["abilities"])
				}
				t.Logf("%s: %#v", step.mode, abilities)
				for i, key := range [5]string{"flying", "instabuild", "invulnerable", "mayfly", "mayBuild"} {
					if got := abilities[key]; got != step.want[i] {
						t.Errorf("%s abilities.%s = %#v, want byte %d", step.mode, key, got, step.want[i])
					}
				}
			}
		})
	}
}
