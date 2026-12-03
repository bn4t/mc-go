package blackbox

import (
	"fmt"
	"testing"
	"time"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// readUtilEvents captures the command packets until a marker on the same
// chat command path confirms earlier commands and chat replies ran.
func readUtilEvents(t *testing.T, peer playSession, marker string) []string {
	t.Helper()
	if err := peer.conn.SetDeadline(time.Now().Add(20 * time.Second)); err != nil {
		t.Fatal(err)
	}
	sendCommand(t, peer.pw, "say "+marker)
	disguisedChat := server.LatestVersion().IDs.PlayDisguisedChat
	var events []string
	appearanceReadUntil(t, peer, func(p protocol.Packet) bool {
		switch p.ID {
		case server.IDPlaySystemChatCB:
			if tree, ok := componentTree(fmt.Sprintf("%#x:%s", p.ID, p.Data), true); ok {
				events = append(events, "chat "+maskUUID(tree))
			}
		case disguisedChat:
			if visibilityComponentText(t, p) == marker {
				return true
			}
			events = append(events, "pkt "+maskUUID(fmt.Sprintf("%#x:%s", p.ID, p.Data)))
		case server.IDPlayChangeDifficultyCB:
			events = append(events, "pkt "+maskUUID(fmt.Sprintf("%#x:%s", p.ID, p.Data)))
		}
		return false
	})
	return events
}

// TestUtilCommandParity pins /difficulty, /seed, /list, /whitelist,
// /banlist, /setidletimeout, /say, /me and /msg against the real
// server: replies, error cursors, the Change Difficulty broadcast, and
// disguised-chat packets.
func TestUtilCommandParity(t *testing.T) {
	targets := requireBlackboxFiles(t, nil, map[string]string{
		"ops.json": opsJSONFor("P"),
	}, nil)
	defer targets.cleanup()

	cmds := []string{
		`difficulty`,
		`difficulty peaceful`,
		`difficulty easy`,
		`difficulty normal`,
		`difficulty hard`,
		`difficulty hard`,
		`difficulty bogushard`,
		`difficulty normal extra`,
		`difficulty`,
		`seed`,
		`list`,
		`list uuids`,
		`list xyz`,
		`say hello world`,
		`say`,
		`me waves hands`,
		`me`,
		`msg P hi there`,
		`tell P secret`,
		`w nosuchplayer hi`,
		`msg P`,
		`msg @e[type=minecraft:pig] hi`,
		`msg @a hi all`,
		`whitelist`,
		`whitelist on`,
		`whitelist off`,
		`whitelist on extra`,
		`whitelist list`,
		`banlist`,
		`banlist ips`,
		`setidletimeout 5`,
		`setidletimeout`,
		`experience`,
		`xp`,
	}

	run := func(target, addr string) [][]string {
		c, pr, pw := joinPlayQuietView(t, addr, "P", 2)
		defer c.Close()
		peer := playSession{conn: c, pr: pr, pw: pw}
		if err := c.SetDeadline(time.Now().Add(60 * time.Second)); err != nil {
			t.Fatal(err)
		}
		appearanceReadUntil(t, peer, func(p protocol.Packet) bool {
			return p.ID == server.IDPlayJoinGame
		})
		awaitPlayReadyBlackbox(t, target+" utility operator", c, pr, pw)
		readUtilEvents(t, peer, "utility-fence-ready")

		out := make([][]string, len(cmds))
		for i, cmd := range cmds {
			sendCommand(t, pw, cmd)
			out[i] = readUtilEvents(t, peer, fmt.Sprintf("utility-fence-%d", i))
			t.Logf("%s %q received %d command events", target, cmd, len(out[i]))
		}
		return out
	}

	want := run("vanilla", targets.vanilla)
	got := run("mc-go", targets.mcgo)
	for i, cmd := range cmds {
		if len(want[i]) == 0 {
			t.Errorf("cmd %q produced no vanilla command events before the fence", cmd)
		}
		if len(want[i]) != len(got[i]) {
			t.Errorf("cmd %q: vanilla %q\n  mc-go %q", cmd, want[i], got[i])
			continue
		}
		for j := range want[i] {
			if want[i][j] != got[i][j] {
				t.Errorf("cmd %q event %d:\n  vanilla %q\n  mc-go   %q", cmd, j, want[i][j], got[i][j])
			}
		}
	}
}
