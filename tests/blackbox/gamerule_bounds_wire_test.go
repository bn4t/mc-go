package blackbox

import (
	"bytes"
	"fmt"
	"testing"

	"mc-go/internal/server"
)

func TestGameRuleIntegerBoundsWireParity(t *testing.T) {
	const name = "RuleBoundsWire"
	targets := requireBlackboxFiles(t, map[string]string{"view-distance": "2", "simulation-distance": "2"},
		map[string]string{"ops.json": opsJSONFor(name)}, nil)
	defer targets.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.addr, name)
			for _, tc := range []struct{ command, key, value string }{
				{"gamerule fire_spread_radius_around_player -1", "commands.gamerule.set", "-1"},
				{"gamerule fire_spread_radius_around_player -2", "argument.integer.low", ""},
				{"gamerule fire_spread_radius_around_player", "commands.gamerule.query", "-1"},
				{"gamerule minecraft:max_snow_accumulation_height 08", "commands.gamerule.set", "8"},
				{"gamerule max_snow_accumulation_height 9", "argument.integer.big", ""},
				{"gamerule max_snow_accumulation_height", "commands.gamerule.query", "8"},
				{"gamerule max_block_modifications 0", "argument.integer.low", ""},
				{"gamerule max_block_modifications 1", "commands.gamerule.set", "1"},
			} {
				matched := false
				var bodies [][]byte
				for _, packet := range capturePlayCommand(t, peer, tc.command) {
					if packet.ID != server.IDPlaySystemChatCB {
						continue
					}
					bodies = append(bodies, packet.Data)
					if !bytes.Contains(packet.Data, []byte(tc.key)) {
						continue
					}
					if tc.value != "" {
						key, args, ok := componentArgs(fmt.Sprintf("%#x:%s", packet.ID, packet.Data))
						if !ok || key != tc.key || len(args) != 2 || args[1] != tc.value {
							t.Errorf("%s got component %s %v, want %s with value %q", tc.command, key, args, tc.key, tc.value)
							continue
						}
					}
					matched = true
				}
				if !matched {
					t.Errorf("%q missing %s with value %q in %q", tc.command, tc.key, tc.value, bodies)
				}
			}
		})
	}
}
