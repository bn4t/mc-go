package blackbox

import (
	"testing"
	"time"

	"mc-go/internal/server"
)

// TestWorldBorderParity pins /worldborder against the real server:
// get/center/set/add/damage/warning replies, the border packets each
// change broadcasts, and the nochange/parse/low-value failures with
// their cursors.
func TestWorldBorderParity(t *testing.T) {
	targets := requireBlackboxFiles(t, nil, map[string]string{
		"ops.json": opsJSONFor("P"),
	}, nil)
	defer targets.cleanup()

	cmds := []string{
		`tp @s 8.5 -60 8.5`,
		`worldborder get`,
		`worldborder`,
		`worldborder center 10 20`,
		`worldborder center`,
		`worldborder center x z`,
		`worldborder center ~ ~`,
		`worldborder set 600`,
		`worldborder set`,
		`worldborder set abc`,
		`worldborder set 600 5`,
		`worldborder set 1`,
		`worldborder set 40 5`,
		`worldborder add 100`,
		`worldborder add`,
		`worldborder add -50`,
		`worldborder add 2 5`,
		`worldborder damage amount 2`,
		`worldborder damage amount`,
		`worldborder damage amount x`,
		`worldborder damage buffer 3`,
		`worldborder damage buffer -1`,
		`worldborder damage buffer`,
		`worldborder damage`,
		`worldborder damage bogus 1`,
		`worldborder warning time 15`,
		`worldborder warning time`,
		`worldborder warning time x`,
		`worldborder warning distance 40`,
		`worldborder warning distance -2`,
		`worldborder warning bogus`,
		`worldborder bogus`,
		`worldborder set 600 extra`,
		`worldborder set 99999999`,
		`worldborder warning time -1`,
		`worldborder warning distance x`,
	}

	run := func(addr string) [][]string {
		peer := openChatTestPeer(t, addr, "P")
		var out [][]string
		for _, cmd := range cmds {
			packets := capturePlayCommand(t, peer, cmd, 0x58, 0x59, 0x5a, 0x5b, 0x5c)
			out = append(out, commandWireEvents(packets))
			if cmd == "worldborder set 40 5" {
				// The next command adds to the settled border width.
				deadline := time.Now().Add(10 * time.Second)
				settled := false
				for !settled && time.Now().Before(deadline) {
					for _, p := range capturePlayCommand(t, peer, "worldborder get") {
						if p.ID == server.IDPlaySystemChatCB && chatTextBlackbox(t, p.Data) == "commands.worldborder.get40" {
							settled = true
							break
						}
					}
					if !settled {
						time.Sleep(25 * time.Millisecond)
					}
				}
				if !settled {
					t.Fatal("border did not settle at 40 blocks")
				}
			}
		}
		return out
	}

	want := run(targets.vanilla)
	got := run(targets.mcgo)
	for i, cmd := range cmds {
		if len(want[i]) != len(got[i]) {
			t.Errorf("cmd %q: vanilla %v\n  mc-go %v", cmd, want[i], got[i])
			continue
		}
		for j := range want[i] {
			if want[i][j] != got[i][j] {
				t.Errorf("cmd %q event %d:\n  vanilla %s\n  mc-go   %s", cmd, j, want[i][j], got[i][j])
			}
		}
	}
}
