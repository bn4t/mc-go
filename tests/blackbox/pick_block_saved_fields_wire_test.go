//go:build blackbox

package blackbox

import (
	"crypto/sha256"
	"fmt"
	"testing"
)

// Compare the ordered item bytes and the decoded player inventory.
// Both hosts must also reproduce the recorded digest independently.
func runSavedBlockPicks(t *testing.T, player string, inputs []string, flag byte, digest string) {
	var first []string
	runEntityReach(t, player, func(m *entityReachProbe) {
		t := m.t
		p := blockPickProbe{entityReachProbe: m, state: 1}
		h := sha256.New()
		var rows []string
		for i, input := range inputs {
			name, body, fields := p.pick(input, flag)
			payload := fmt.Sprintf("%x", body)
			if name == "air" {
				payload = "-"
			}
			row := fmt.Sprintf("%s\t%s\t%s\t%v\n", input, name, payload, fields)
			if first != nil && first[i] != row {
				t.Errorf("%s got %s, first server sent %s", input, row, first[i])
			}
			rows = append(rows, row)
			fmt.Fprint(h, row)
		}
		if first == nil {
			first = rows
		}
		got := fmt.Sprintf("%x", h.Sum(nil))
		t.Logf("%d picks, SHA-256 %s", len(rows), got)
		if got != digest {
			t.Errorf("pick digest %s, want %s", got, digest)
		}
	})
}

func TestPickBlockSavedFieldsParity(t *testing.T) {
	// Keep the test block in place across mode changes. The saved
	// mode stays at log while the item state follows the new property.
	inputs := []string{
		"furnace", "chest", "trapped_chest",
		"ender_chest", "jukebox", "dispenser",
		"dropper", "spawner", "creaking_heart",
		"moving_piston", "brewing_stand", "enchanting_table",
		"end_portal", "beacon", "skeleton_skull",
		"skeleton_wall_skull", "player_head", "player_wall_head",
		"daylight_detector", "hopper", "comparator",
		"structure_block", "end_gateway", "command_block",
		"chain_command_block", "repeating_command_block", "conduit",
		"barrel", "smoker", "blast_furnace",
		"lectern", "bell", "jigsaw",
		"campfire", "soul_campfire", "bee_nest",
		"beehive", "sculk_sensor", "calibrated_sculk_sensor",
		"sculk_catalyst", "sculk_shrieker", "chiseled_bookshelf",
		"suspicious_sand", "suspicious_gravel", "decorated_pot",
		"crafter", "trial_spawner", "vault",
		"test_block", "test_instance_block", "potent_sulfur",
		"oak_sign", "oak_wall_sign", "oak_hanging_sign",
		"oak_wall_hanging_sign", "shulker_box", "red_shulker_box",
		"white_banner", "green_wall_banner", "red_bed",
		"copper_chest", "waxed_exposed_copper_chest", "oak_shelf",
		"copper_golem_statue", "oxidized_copper_golem_statue", "bee_nest[honey_level=5]",
		"beehive[honey_level=2]", "light[level=2]", "light[level=15]",
		"test_block[mode=log]", "test_block[mode=fail]", "test_block[mode=accept]",
		"test_block[mode=start]", "piston_head[type=sticky]",
	}
	runSavedBlockPicks(t, "PickSaved", inputs, 255, "9f452356e79ffc28e21e5e794561a7cb7c6b2a50c87d6f9a1efc25d8a44f7601")
}
