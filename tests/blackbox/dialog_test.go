package blackbox

// TestDialogPacketsParity pins /dialog on the wire: a show writes
// show_dialog carrying the dialog's Holder (registry index + 1 as one
// VarInt) ahead of the sendSuccess chat, a clear writes an empty
// clear_dialog ahead of its chat, and the parse/lookup errors stay
// chat-only. The dialog registry's entry order comes from the same
// captured registries packet the client already holds, so the holder
// bytes compare verbatim on both servers.

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"mc-go/internal/server"
)

func TestDialogPacketsParity(t *testing.T) {
	targets := requireBlackboxFiles(t, nil, map[string]string{
		"ops.json": opsJSONFor("P"),
	}, nil)
	defer targets.cleanup()

	cases := []struct {
		cmd, packet, key string
	}{
		{"dialog show @s minecraft:server_links", `pkt 0x8c "\x03"`, "commands.dialog.show.single"},
		{"dialog show @s minecraft:quick_actions", `pkt 0x8c "\x02"`, "commands.dialog.show.single"},
		{"dialog show @s minecraft:custom_options", `pkt 0x8c "\x01"`, "commands.dialog.show.single"},
		{"dialog show @s minecraft:no_such_dialog", "", "argument.resource_or_id.no_such_element"},
		{"dialog show @e minecraft:server_links", "", "argument.player.entities"},
		{"dialog clear @s", `pkt 0x8b ""`, "commands.dialog.clear.single"},
		{"dialog clear @e", "", "argument.player.entities"},
	}

	run := func(tag, addr string) [][]string {
		joinStart := time.Now()
		c, pr, pw := joinPlayBlackbox(t, addr, "P")
		defer c.Close()
		// A Join Game packet alone is not play readiness. Set the budget
		// before reading either it or the following readiness stream.
		_ = c.SetDeadline(time.Now().Add(60 * time.Second))
		drainToJoinBlackbox(t, tag, pr)
		awaitPlayReadyBlackbox(t, tag, c, pr, pw)
		sink := newChatSink(pr, pw)
		sink.mu.Lock()
		sink.cap = 1 << 20
		sink.mu.Unlock()
		// Keep every read batch through the exact decoded /say receipt,
		// including on failure; a syntax-error echo is not a receipt.
		collect := func(marker string) []string {
			t.Helper()
			deadline := time.Now().Add(30 * time.Second)
			var lines []string
			for time.Now().Before(deadline) {
				lines = append(lines, sink.take()...)
				if structureSaidBB(lines, marker) {
					return lines
				}
				time.Sleep(20 * time.Millisecond)
			}
			t.Fatalf("%s: no exact /say receipt %q; capture=%q; %s", tag, marker, lines, sink.health())
			return nil
		}
		sendCommand(t, pw, "say DIALOG_READY")
		ready := collect("DIALOG_READY")
		t.Logf("%s play readiness and command receipt: %v", tag, time.Since(joinStart))
		for _, line := range ready {
			if strings.HasPrefix(line, "0x8c:") || strings.HasPrefix(line, "0x8b:") {
				t.Fatalf("%s: unexpected dialog before the first command: %q", tag, line)
			}
		}
		var out [][]string
		for i, tc := range cases {
			cmd := tc.cmd
			start := time.Now()
			sendCommand(t, pw, cmd)
			marker := fmt.Sprintf("DIALOG_END_%d", i)
			sendCommand(t, pw, "say "+marker)
			var evs []string
			completed := false
			for _, line := range collect(marker) {
				if structureSaidBB([]string{line}, marker) {
					if completed {
						t.Fatalf("%s cmd %q: duplicate completion marker", tag, cmd)
					}
					completed = true
					continue
				}
				// show_dialog / clear_dialog bodies carry no volatile
				// fields — the holder VarInt compares verbatim.
				if strings.HasPrefix(line, "0x8c:") || strings.HasPrefix(line, "0x8b:") {
					if completed {
						t.Fatalf("%s cmd %q: dialog packet after completion marker: %q", tag, cmd, line)
					}
					evs = append(evs, "pkt "+line[:4]+" "+fmt.Sprintf("%q", line[5:]))
					continue
				}
				if strings.HasPrefix(line, fmt.Sprintf("%#x:", server.IDPlaySystemChatCB)) {
					if completed {
						t.Fatalf("%s cmd %q: System Chat after completion marker: %q", tag, cmd, line)
					}
					tree, ok := componentTree(line, true)
					if !ok {
						t.Fatalf("%s cmd %q: invalid System Chat payload %q", tag, cmd, line)
					}
					evs = append(evs, "chat "+maskUUID(tree))
				}
			}
			t.Logf("%s cmd %q: barrier=%v events=%v", tag, cmd, time.Since(start), evs)
			// Both legs must independently exhibit the expected shape;
			// identical empty, incomplete or misattributed captures are
			// not evidence of parity. The full trees still compare below.
			if len(evs) != 2 {
				t.Fatalf("%s cmd %q: got %d events, want two: %v", tag, cmd, len(evs), evs)
			}
			if tc.packet != "" {
				if evs[0] != tc.packet || !strings.HasPrefix(evs[1], "chat ") || !strings.Contains(evs[1], `"translate": "`+tc.key+`"`) {
					t.Fatalf("%s cmd %q: unexpected packet or success chat: %v", tag, cmd, evs)
				}
			} else if !strings.HasPrefix(evs[0], "chat ") || !strings.Contains(evs[0], `"translate": "`+tc.key+`"`) ||
				!strings.HasPrefix(evs[1], "chat ") || !strings.Contains(evs[1], `"translate": "command.context.here"`) {
				t.Fatalf("%s cmd %q: unexpected error or context: %v", tag, cmd, evs)
			}
			out = append(out, evs)
		}
		return out
	}

	want := run("vanilla", targets.vanilla)
	got := run("mc-go", targets.mcgo)
	for i, tc := range cases {
		if !slices.Equal(want[i], got[i]) {
			t.Errorf("cmd %q:\n  vanilla %v\n  mc-go   %v", tc.cmd, want[i], got[i])
		}
	}
}
