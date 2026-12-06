package blackbox

import (
	"context"
	"fmt"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/server"
)

// TestBossbarParity pins /bossbar against the real server: create/
// list/get/set/remove replies with their hoverable bar labels, the
// boss_event packet stream for member viewers, and the unchanged/
// unknown/parse failures with their cursors.
func TestBossbarParity(t *testing.T) {
	targets := requireBlackboxFiles(t, nil, map[string]string{
		"ops.json": opsJSONFor("P"),
	}, nil)
	defer targets.cleanup()

	cmds := []string{
		`bossbar list`,
		`bossbar add test:bar "Test Bar"`,
		`bossbar add test:bar2 {"text":"Other","color":"gold"}`,
		`bossbar add test:bar`,
		`bossbar add test:bar "Dup"`,
		`bossbar add badname {"text":"x"}`,
		`bossbar list`,
		`bossbar get test:bar`,
		`bossbar get test:bar max`,
		`bossbar get test:bar value`,
		`bossbar get test:bar players`,
		`bossbar get test:bar visible`,
		`bossbar get test:bar color`,
		`bossbar get test:bar bogus`,
		`bossbar get nosuch:bar max`,
		`bossbar set test:bar max 50`,
		`bossbar set test:bar value 25`,
		`bossbar set test:bar value 999`,
		`bossbar set test:bar value -5`,
		`bossbar set test:bar value x`,
		`bossbar set test:bar color blue`,
		`bossbar set test:bar color purple`,
		`bossbar set test:bar color bogus`,
		`bossbar set test:bar style notched_6`,
		`bossbar set test:bar style bogus`,
		`bossbar set test:bar visible true`,
		`bossbar set test:bar visible false`,
		`bossbar set test:bar visible true`,
		`bossbar set test:bar players @s`,
		`bossbar set test:bar players`,
		`bossbar set test:bar players nosuchplayer`,
		`bossbar set test:bar name {"text":"Renamed"}`,
		`bossbar set test:bar name`,
		`bossbar set test:bar bogus 5`,
		`bossbar set nosuch:bar max 5`,
		`bossbar remove nosuch:bar`,
		`bossbar remove test:bar2`,
		`bossbar list`,
		`bossbar`,
		`bossbar remove test:bar`,
		`bossbar remove minecraft:badname`,
		`bossbar list`,
	}

	const bossEvent = 0x09
	run := func(addr string) [][]string {
		peer := openChatTestPeer(t, addr, "P")
		var out [][]string
		for _, cmd := range cmds {
			if err := peer.Command(cmd); err != nil {
				t.Fatal(err)
			}
			if err := peer.Command("list"); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			var events []string
			for {
				p, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool {
					return p.ID == server.IDPlaySystemChatCB || p.ID == bossEvent || p.ID == server.IDPlayDisconnect
				})
				if err != nil || p.ID == server.IDPlayDisconnect {
					cancel()
					t.Fatalf("%q lost its command receipt: packet %#x, error %v", cmd, p.ID, err)
				}
				if p.ID == bossEvent {
					events = append(events, "pkt 0x9:"+maskBarUUID(string(p.Data)))
					continue
				}
				if chatKey(p.Data) == "commands.list.players" {
					break
				}
				if tree, ok := componentTree(fmt.Sprintf("%#x:%s", p.ID, p.Data), true); ok {
					events = append(events, "chat "+maskUUID(tree))
				}
			}
			cancel()
			out = append(out, events)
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

// maskBarUUID normalizes the 16-byte bar uuid leading a boss_event
// body so per-run uuids compare equal.
func maskBarUUID(body string) string {
	if len(body) < 16 {
		return body
	}
	return "<uuid>" + body[16:]
}
