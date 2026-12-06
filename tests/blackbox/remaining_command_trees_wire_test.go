package blackbox

import "testing"

func TestRemainingCommandTreesWireParity(t *testing.T) {
	compareCommandWireTrees(t, "FinalRootTrees", []string{"debug", "fetchprofile", "say", "tellraw", "test", "version", "waypoint"})
}
