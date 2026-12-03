//go:build blackbox

package blackbox

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestJavaBanIPAffectedNamesParity(t *testing.T) {
	files := map[string]string{"ops.json": opsJSONFor(configIPv4Operator), "banned-ips.json": "[]\n"}
	t.Run("vanilla", func(t *testing.T) {
		jar := blackboxJar(t)
		dir := t.TempDir()
		addr, _, _ := vanillaConsole(t, jar, expiryPort(t), map[string]string{
			"max-players": "4", "view-distance": "2", "simulation-distance": "2", "network-compression-threshold": "-1",
		}, files, dir)
		checkBanIPAffectedNames(t, addr, dir)
	})
	t.Run("mc-go", func(t *testing.T) {
		dir := t.TempDir()
		for name, contents := range files {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(contents), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		addr := startMcGoCfg(t, expiryPort(t), func(s *server.Server) {
			s.ServerDir, s.OpsRequired = dir, true
			s.MaxPlayers, s.ViewDistance, s.SimulationDistance = 4, 2, 2
			s.NetworkCompressionThreshold = -1
			if err := s.LoadAdminFiles(); err != nil {
				t.Fatal(err)
			}
		})
		checkBanIPAffectedNames(t, addr, dir)
	})
}

func checkBanIPAffectedNames(t *testing.T, addr, dir string) {
	t.Helper()
	op := configurationIPv4Operator(t, addr)
	defer op.conn.Close()
	opRow := offlineStatusSample(configIPv4Operator)
	wantSaved := map[string]string{}
	for _, tc := range []struct {
		label, host, reason string
		names               []string
	}{
		{"single", "127.0.0.2", "", []string{"OneBanIPTarget"}},
		{"pair", "127.0.0.3", "Shared address sample", []string{"ZetaBanIPTarget", "AlphaBanIPTarget"}},
	} {
		t.Run(tc.label, func(t *testing.T) {
			var peers []playSession
			roster := []statusSampleJSON{opRow}
			for i, name := range tc.names {
				peer := configurationIPv4Pending(t, addr, tc.host, name)
				defer peer.conn.Close()
				appearanceWrite(t, peer, server.IDConfigFinishAck, nil)
				if readCapacityPlay(t, peer, name) == 0 {
					t.Fatalf("%s did not enter initial Play", name)
				}
				visibilityPing(t, peer, int64(9740+i), nil)
				peers = append(peers, peer)
				roster = append(roster, offlineStatusSample(name))
				checkReentryStatus(t, addr, "target joined before shared address ban", roster...)
			}
			if status := fetchStatus(t, addr); status.Players.Online != len(roster) || status.Players.Max != 4 {
				t.Fatalf("pre-ban Status = %d/%d, want %d/4", status.Players.Online, status.Players.Max, len(roster))
			}
			command := "ban-ip " + tc.host
			var reasonArg any = map[string]any{"translate": lateBanDefaultReason}
			if tc.reason != "" {
				command += " " + tc.reason
				reasonArg = tc.reason
			}
			feedback := readBanIPAffectedFeedback(t, op, command, tc.host, reasonArg, len(tc.names))
			wantFeedback := expectedBanIPAffectedFeedback(tc.names)
			if !reflect.DeepEqual(feedback, wantFeedback) {
				t.Errorf("affected-name feedback = %#v, want %#v", feedback, wantFeedback)
			}
			for _, peer := range peers {
				checkActiveIPv4Disconnect(t, peer)
			}
			visibilityPing(t, op, 9745, nil)
			checkReentryStatus(t, addr, "operator survives shared address ban", opRow)
			if status := fetchStatus(t, addr); status.Players.Online != 1 || status.Players.Max != 4 {
				t.Fatalf("post-ban Status = %d/%d, want 1/4", status.Players.Online, status.Players.Max)
			}
			wantSaved[tc.host] = tc.reason
			body, err := os.ReadFile(filepath.Join(dir, "banned-ips.json"))
			if err != nil {
				t.Fatal(err)
			}
			rows := ipv4ReasonRecords(t, body)
			if len(rows) != len(wantSaved) {
				t.Fatalf("saved %d address bans, want %d", len(rows), len(wantSaved))
			}
			for host, want := range wantSaved {
				row := rows[host]
				reason, present := row["reason"]
				if reason != want || present != (want != "") || row["source"] != configIPv4Operator || row["expires"] != "forever" {
					t.Fatalf("saved ban for %s = %#v", host, row)
				}
				t.Logf("saved ban for %s = %#v", host, row)
			}
		})
	}
}

func readBanIPAffectedFeedback(t *testing.T, op playSession, command, host string, reason any, count int) map[string]any {
	t.Helper()
	sendCommand(t, op.pw, command)
	var success bool
	var feedback map[string]any
	appearanceReadUntil(t, op, func(p protocol.Packet) bool {
		if p.ID != server.IDPlaySystemChatCB {
			return false
		}
		r := bytes.NewReader(p.Data)
		root, err := nbt.ReadUnnamed(r)
		component, _ := root.(map[string]any)
		key := component["translate"]
		if err != nil || key != "commands.banip.success" && key != "commands.banip.info" {
			return false
		}
		overlay, err := r.ReadByte()
		args := nbtArgs(component)
		if err != nil || overlay != 0 || r.Len() != 0 || len(args) != 2 {
			t.Fatalf("invalid System Chat id=%#x raw %x typed %#v", p.ID, p.Data, root)
		}
		t.Logf("operator %s System Chat id=%#x raw %x typed %#v", key, p.ID, p.Data, root)
		if key == "commands.banip.success" {
			if success || unwrapComponentArgument(args[0]) != host || !reflect.DeepEqual(unwrapComponentArgument(args[1]), reason) {
				t.Fatalf("unexpected ban success %#v, want %s and %#v", root, host, reason)
			}
			success = true
			return false
		}
		if !success || unwrapComponentArgument(args[0]) != int32(count) {
			t.Fatalf("unexpected affected player count %#v after success=%t, want %d", root, success, count)
		}
		feedback = component
		return true
	})
	return feedback
}

func expectedBanIPAffectedFeedback(names []string) map[string]any {
	target := func(name string) map[string]any {
		profileID := offlineUUIDBlackbox(name)
		uuid := make([]int32, 4)
		for i := range uuid {
			uuid[i] = int32(binary.BigEndian.Uint32(profileID[4*i:]))
		}
		return map[string]any{
			"text": name, "insertion": name,
			"click_event": map[string]any{"action": "suggest_command", "command": "/tell " + name + " "},
			"hover_event": map[string]any{"action": "show_entity", "id": "minecraft:player", "name": name, "uuid": uuid},
		}
	}
	namesArg := target(names[0])
	if len(names) == 2 {
		namesArg = map[string]any{"text": "", "extra": nbt.List{Elem: nbt.TagCompound, Items: []any{
			namesArg, map[string]any{"color": "gray", "text": ", "}, target(names[1]),
		}}}
	}
	return map[string]any{"translate": "commands.banip.info", "with": nbt.List{Elem: nbt.TagCompound, Items: []any{
		map[string]any{"": int32(len(names))}, namesArg,
	}}}
}
