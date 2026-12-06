package blackbox

import "testing"

func TestExecuteCommandTreeWireParity(t *testing.T) {
	compareCommandWireTrees(t, "ExecuteTree", []string{"execute"})
}
