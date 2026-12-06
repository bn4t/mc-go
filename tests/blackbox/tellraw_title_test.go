package blackbox

import (
	"fmt"
	"testing"

	"mc-go/conformance"
)

func commandWireEvents(packets []conformance.Packet) []string {
	var events []string
	for _, packet := range packets {
		line := fmt.Sprintf("%#x:%s", packet.ID, packet.Data)
		if tree, ok := componentTree(line, true); ok {
			events = append(events, "chat "+maskUUID(tree))
		} else {
			events = append(events, "pkt "+maskUUID(line))
		}
	}
	return events
}

// TestTellrawTitleParity pins /tellraw and /title against the real
// server: SNBT component parsing (bare strings, compounds, lists),
// server-side score/selector/translate resolution, title packets and
// timing arithmetic, and the full error grammar.
func TestTellrawTitleParity(t *testing.T) {
	targets := requireBlackboxFiles(t, nil, map[string]string{
		"ops.json": opsJSONFor("P"),
	}, nil)
	defer targets.cleanup()

	cmds := []string{
		`tellraw @s {"text":"hi"}`,
		`tellraw @s {"text":"hi","color":"red","bold":true}`,
		`tellraw @a {"text":"all"}`,
		`tellraw @s ["a",{"text":"b","color":"blue"}]`,
		`tellraw nosuchplayer {"text":"x"}`,
		`tellraw @s notjson`,
		`tellraw @s {"text":"x"} extra`,
		`tellraw @s {"text":"hi","click_event":{"action":"run_command","command":"/help"}}`,
		`title @s title {"text":"Big"}`,
		`title @s subtitle {"text":"Sub"}`,
		`title @s actionbar {"text":"Act"}`,
		`title @s times 5 20 10`,
		`title @s times 5t 20t 10t`,
		`title @s times 1s 2s 1s`,
		`title @s times 0.5 1.5 0.5`,
		`title @s clear`,
		`title @s reset`,
		`title @s title badjson`,
		`title nosuchplayer title {"text":"x"}`,
		`title @s bogus {"text":"x"}`,
		`tellraw @s {bad`,
		`tellraw @s `,
		`tellraw @e[type=minecraft:pig] {"text":"x"}`,
		`summon minecraft:pig 2 -59 2 {NoAI:1b}`,
		`title @e times 1 2 3`,
		`title @e[type=!minecraft:pig] title {"text":"x"}`,
		`kill @e[type=minecraft:pig]`,
		`tellraw @s {"score":{"name":"P","objective":"z"}}`,
		`scoreboard objectives add zzobj2 dummy`,
		`scoreboard players set P zzobj2 5`,
		`tellraw @s {"score":{"name":"P","objective":"zzobj2"}}`,
		`tellraw @s {"selector":"@s"}`,
		`tellraw @s {"translate":"commands.kill.success.single","with":[{"selector":"@s"}]}`,
		`title @s times -1 -2 -3`,
		`title @s times a b c`,
	}

	run := func(addr string) [][]string {
		peer := openChatTestPeer(t, addr, "P")
		var out [][]string
		for _, cmd := range cmds {
			packets := capturePlayCommand(t, peer, cmd, 0x0e, 0x57, 0x70, 0x72, 0x73)
			out = append(out, commandWireEvents(packets))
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
