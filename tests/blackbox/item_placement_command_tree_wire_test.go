package blackbox

import "testing"

func TestItemPlacementCommandTreesWireParity(t *testing.T) {
	compareCommandWireTrees(t, "ItemPlacement", []string{"data", "item", "loot", "place"})
}
