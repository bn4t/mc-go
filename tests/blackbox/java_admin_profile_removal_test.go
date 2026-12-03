//go:build blackbox

package blackbox

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestJavaAdminProfileRemovalParity(t *testing.T) {
	const operator, reason = "RemAliasOp", "Alias removal guard"
	profile := func(name, identity string) map[string]string {
		return map[string]string{"name": name, "uuid": offlineStatusSample(identity).ID}
	}
	cache := []map[string]string{
		profile("BanCache", "AliasBanTarget"), profile("WhiteCache", "AliasWhiteTarget"),
		profile("BanExact", "BanExact"), profile("WhiteExact", "WhiteExact"),
	}
	for _, row := range cache {
		row["expiresOn"] = "2099-01-01 00:00:00 +0000"
	}
	bans := []map[string]string{
		profile("StoredBan", "AliasBanTarget"), profile("bAnCaChE", "bAnCaChE"), profile("BanExact", "BanExact"),
		profile("BanSavedOnly", "SavedBanTarget"), profile("BanLowerRow", "mixedbanfree"), profile("BanMixedRow", "MiXeDBanFree"),
	}
	for _, row := range bans {
		maps.Copy(row, map[string]string{
			"created": "2026-11-02 01:02:03 +0000", "source": "SeedConsole", "expires": "forever", "reason": reason,
		})
	}
	whitelist := []map[string]string{
		profile("StoredWhite", "AliasWhiteTarget"), profile("wHiTeCaChE", "wHiTeCaChE"), profile("WhiteExact", "WhiteExact"),
		profile("WhiteSavedOnly", "SavedWhiteTarget"), profile("WhiteLowerRow", "mixedwhitefree"), profile("WhiteMixedRow", "MiXeDWhiteFree"),
	}
	encode := func(rows []map[string]string) string {
		t.Helper()
		data, err := json.Marshal(rows)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	files := map[string]string{
		"ops.json": opsJSONFor(operator), "usercache.json": encode(cache),
		"banned-players.json": encode(bans), "whitelist.json": encode(whitelist),
	}
	runJavaWhitelistFixture(t, files, func(t *testing.T, addr, dir string) {
		op, result := capacityLogin(t, addr, operator, "profile removal operator")
		if result != "Play" {
			t.Fatalf("operator ended in %s, want Play", result)
		}
		defer op.conn.Close()
		if err := op.conn.SetDeadline(time.Now().Add(100 * time.Second)); err != nil {
			t.Fatal(err)
		}
		probeLogin := func(t *testing.T, name, phase, refusal string, args ...any) {
			t.Helper()
			peer := checkWhitelistIdentityLogin(t, addr, name, phase, refusal, args...)
			if refusal == "" {
				visibilityPing(t, peer, 9867, nil)
				checkReentryStatus(t, addr, phase, offlineStatusSample(operator), offlineStatusSample(name))
			}
			_ = peer.conn.Close()
			checkReentryStatus(t, addr, "operator after "+phase, offlineStatusSample(operator))
		}
		t.Run("pardon", func(t *testing.T) {
			probeLogin(t, "AliasBanTarget", "saved alias UUID banned", "multiplayer.disconnect.banned.reason", reason)
			checkProfileRemovals(t, op, dir, "pardon", "banned-players.json", "whitelist.json", bans, []profileRemovalCase{
				{target: "BanSavedOnly", cached: "bansavedonly"},
				{target: "bAnCaChE", replyName: "BanCache", removed: "StoredBan"},
				{target: "BANCACHE"},
				{target: "MiXeDBanFree", replyName: "mixedbanfree", removed: "BanLowerRow", cached: "mixedbanfree"},
				{target: "GhOsTNoBan", cached: "ghostnoban"},
				{target: "BanExact", replyName: "BanExact", removed: "BanExact"},
			})
			probeLogin(t, "AliasBanTarget", "pardoned alias UUID admitted", "")
			probeLogin(t, "bAnCaChE", "same-name ban decoy retained", "multiplayer.disconnect.banned.reason", reason)
			probeLogin(t, "mixedbanfree", "pardoned lowercase UUID admitted", "")
			probeLogin(t, "MiXeDBanFree", "case-sensitive ban decoy retained", "multiplayer.disconnect.banned.reason", reason)
		})
		t.Run("whitelist", func(t *testing.T) {
			checkAdminCommandReply(t, op, "whitelist on", "commands.whitelist.enabled")
			// Stop before Login ACK so the authentic alias UUID is accepted
			// without the normal Play admission refreshing its cache entry.
			checkProfileRemovalLoginSuccess(t, addr, "AliasWhiteTarget")
			checkProfileRemovals(t, op, dir, "whitelist remove", "whitelist.json", "banned-players.json", whitelist, []profileRemovalCase{
				{target: "WhiteSavedOnly", cached: "whitesavedonly"},
				{target: "wHiTeCaChE", replyName: "WhiteCache", removed: "StoredWhite"},
				{target: "WHITECACHE"},
				{target: "MiXeDWhiteFree", replyName: "mixedwhitefree", removed: "WhiteLowerRow", cached: "mixedwhitefree"},
				{target: "GhOsTNoWhite", cached: "ghostnowhite"},
				{target: "WhiteExact", replyName: "WhiteExact", removed: "WhiteExact"},
			})
			probeLogin(t, "AliasWhiteTarget", "removed alias UUID refused", "multiplayer.disconnect.not_whitelisted")
			probeLogin(t, "wHiTeCaChE", "same-name whitelist decoy retained", "")
			probeLogin(t, "mixedwhitefree", "removed lowercase UUID refused", "multiplayer.disconnect.not_whitelisted")
			probeLogin(t, "MiXeDWhiteFree", "case-sensitive whitelist decoy retained", "")
		})
	})
}

type profileRemovalCase struct {
	target, replyName, removed, cached string
}

func checkProfileRemovals(t *testing.T, op playSession, dir, command, filename, otherFile string, original []map[string]string, cases []profileRemovalCase) {
	t.Helper()
	read := func(name string) []byte {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	before := read(filename)
	other := read(otherFile)
	remaining := make(map[string]map[string]string, len(original))
	for _, row := range original {
		remaining[row["name"]] = row
	}
	for i, trial := range cases {
		input := command + " " + trial.target
		key := "commands." + strings.ReplaceAll(command, " ", ".")
		marker := fmt.Sprintf("profile-removal-fence-%d", i)
		sendCommand(t, op.pw, input)
		sendCommand(t, op.pw, `tellraw @s "`+marker+`"`)
		var actualKeys []string
		var actualArgs []string
		appearanceReadUntil(t, op, func(packet protocol.Packet) bool {
			if packet.ID != server.IDPlaySystemChatCB {
				return false
			}
			reader := bytes.NewReader(packet.Data)
			root, err := nbt.ReadUnnamed(reader)
			overlay, flagErr := reader.ReadByte()
			if err != nil || flagErr != nil || overlay != 0 || reader.Len() != 0 {
				t.Fatalf("%s invalid System Chat body %x", input, packet.Data)
			}
			if componentPlain(root) == marker {
				return true
			}
			got, args, ok := componentArgs(fmt.Sprintf("%#x:%s", packet.ID, packet.Data))
			if ok && strings.HasPrefix(got, key+".") {
				actualKeys = append(actualKeys, got)
				for _, arg := range args {
					actualArgs = append(actualArgs, componentPlain(unwrapComponentArgument(arg)))
				}
				t.Logf("operator %q reply %s %v body %x", input, got, actualArgs, packet.Data)
			}
			return false
		})
		wantKey := key + ".failed"
		var wantArgs []string
		if trial.replyName != "" {
			wantKey, wantArgs = key+".success", []string{trial.replyName}
		}
		if !slices.Equal(actualKeys, []string{wantKey}) || !slices.Equal(actualArgs, wantArgs) {
			t.Errorf("%s replies %v %v, want %s %v", input, actualKeys, actualArgs, wantKey, wantArgs)
		}
		after := read(filename)
		if trial.removed == "" && !bytes.Equal(before, after) {
			t.Errorf("%s rewrote the admin list after a failed removal", input)
		}
		delete(remaining, trial.removed)
		actual := adminProfileRows(t, dir, filename)
		const stampLayout = "2006-01-02 15:04:05 -0700"
		for _, entry := range actual {
			if stamp, ok := entry["created"]; ok {
				parsed, err := time.Parse(stampLayout, stamp)
				if err != nil {
					t.Fatalf("%s invalid saved creation timestamp %q: %v", input, stamp, err)
				}
				entry["created"] = parsed.UTC().Format(stampLayout)
			}
		}
		if !reflect.DeepEqual(remaining, actual) {
			t.Errorf("%s saved rows %v, want %v", input, actual, remaining)
		}
		if !bytes.Equal(other, read(otherFile)) {
			t.Errorf("%s changed unrelated %s", input, otherFile)
		}
		if trial.cached != "" {
			rows := adminProfileRows(t, dir, "usercache.json")
			entry := rows[trial.cached]
			if entry["uuid"] != offlineStatusSample(trial.cached).ID || entry["expiresOn"] == "" || rows[trial.target] != nil {
				t.Errorf("%s did not immediately save the lowercase offline cache profile: %v", input, entry)
			}
		}
		before = after
	}
}

func checkProfileRemovalLoginSuccess(t *testing.T, addr, name string) {
	t.Helper()
	conn, reader, _ := loginStart(t, addr, name)
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(15 * time.Second)); err != nil {
		t.Fatal(err)
	}
	packet, err := reader.ReadPacket()
	if err != nil || packet.ID != server.IDLoginSuccess {
		t.Fatalf("%s before removal packet %#x %x error=%v, want Login Success", name, packet.ID, packet.Data, err)
	}
	r := protocol.NewPacketReader(packet.Data)
	uuid, uuidErr := r.UUID()
	got, nameErr := r.String()
	properties, propsErr := r.VarInt()
	_, sessionErr := r.UUID()
	if uuidErr != nil || nameErr != nil || propsErr != nil || sessionErr != nil || uuid != offlineUUIDBlackbox(name) || got != name || properties != 0 || r.Remaining() != 0 {
		t.Fatalf("%s invalid Login Success body %x", name, packet.Data)
	}
	t.Logf("%s admitted by UUID %s through Login Success before removal, ACK held", name, server.DashUUID(uuid))
}
