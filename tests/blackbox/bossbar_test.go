package blackbox

import (
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"mc-go/internal/nbt"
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
		`bossbar add test:keybind {"keybind":"key.jump","color":"gold"}`,
		`bossbar add test:fallback {"translate":"example.missing","fallback":"Tide %s","with":["Coral"]}`,
		`bossbar add test:emptykey {"translate":"","fallback":"Tide %s","with":["Coral"],"extra":[{"text":"!"},{"translate":"","fallback":"Fin"}]}`,
		`bossbar add test:shadow {text:"Shadow",shadow_color:[1.0f,0.5f,0.0f,0.25f]}`,
		`bossbar remove test:keybind`,
		`bossbar remove test:fallback`,
		`bossbar remove test:emptykey`,
		`bossbar remove test:shadow`,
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
		`bossbar set test:bar name {text:"Shadow",shadow_color:[1.0f,0.5f,0.0f,0.25f]}`,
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

	run := func(addr string) [][]string {
		c, pr, pw := joinPlayBlackbox(t, addr, "P")
		defer c.Close()
		_ = c.SetDeadline(time.Time{})
		_ = pw.WritePacket(server.IDPlayPlayerLoadedSB, nil)
		sink := newChatSink(pr, pw)
		sink.setCaptureLimit(1 << 20)
		sendCommand(t, pw, "say BOSSBAR_READY")
		waitForExactSayBB(t, sink, "BOSSBAR_READY", 20*time.Second)
		var out [][]string
		for i, cmd := range cmds {
			sendCommand(t, pw, cmd)
			marker := fmt.Sprintf("BOSSBAR_END_%d", i)
			sendCommand(t, pw, "say "+marker)
			var evs []string
			shadowKey := ""
			if strings.HasPrefix(cmd, "bossbar add test:shadow ") {
				shadowKey = "commands.bossbar.create.success"
			} else if strings.HasPrefix(cmd, "bossbar set test:bar name {text:\"Shadow\"") {
				shadowKey = "commands.bossbar.set.name.success"
			}
			shadowReply, shadowPacket, emptyKeyReply := false, false, false
			for _, line := range waitForExactSayBB(t, sink, marker, 20*time.Second) {
				if structureSaidBB([]string{line}, marker) {
					continue
				}
				if key, args, ok := componentArgs(line); shadowKey != "" && ok && key == shadowKey && len(args) == 1 {
					label, _ := args[0].(map[string]any)
					with, _ := label["with"].(nbt.List)
					if len(with.Items) == 1 {
						name, _ := with.Items[0].(map[string]any)
						shadowReply = name["text"] == "Shadow" && name["shadow_color"] == int32(0x3fff7f00)
					}
				}
				if key, args, ok := componentArgs(line); strings.HasPrefix(cmd, "bossbar add test:emptykey ") && ok && key == "commands.bossbar.create.success" && len(args) == 1 {
					label, _ := args[0].(map[string]any)
					with, _ := label["with"].(nbt.List)
					if len(with.Items) == 1 {
						name, _ := with.Items[0].(map[string]any)
						nameArgs, _ := name["with"].(nbt.List)
						extra, _ := name["extra"].(nbt.List)
						translate, present := name["translate"]
						if len(extra.Items) == 2 {
							literal, _ := extra.Items[0].(map[string]any)
							sibling, _ := extra.Items[1].(map[string]any)
							siblingKey, siblingPresent := sibling["translate"]
							emptyKeyReply = present && translate == "" && name["fallback"] == "Tide %s" && len(nameArgs.Items) == 1 && nameArgs.Items[0] == "Coral" &&
								extra.Elem == nbt.TagCompound && literal[""] == "!" && siblingPresent && siblingKey == "" && sibling["fallback"] == "Fin"
						}
					}
				}
				if tree, ok := componentTree(line, true); ok {
					evs = append(evs, "chat "+maskUUID(tree))
					continue
				}
				i := strings.Index(line, ":")
				if i < 0 {
					continue
				}
				id, err := strconv.ParseInt(line[:i], 0, 32)
				if err != nil || id != 0x09 {
					continue
				}
				shadowPacket = true
				evs = append(evs, "pkt 0x9:"+maskBarUUID(line[i+1:]))
			}
			if len(evs) == 0 {
				t.Errorf("%s: no command reply for %q", addr, cmd)
			}
			if shadowKey != "" && (!shadowReply || shadowKey == "commands.bossbar.set.name.success" && !shadowPacket) {
				t.Errorf("%s: %q packed shadow reply=%t viewer packet=%t", addr, cmd, shadowReply, shadowPacket)
			}
			if strings.HasPrefix(cmd, "bossbar add test:emptykey ") && !emptyKeyReply {
				t.Errorf("%s: %q missing empty translation keys, fallbacks, argument or mixed siblings in reply", addr, cmd)
			}
			out = append(out, evs)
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
