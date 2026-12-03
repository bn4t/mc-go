//go:build blackbox

package blackbox

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestJavaAdminProfileResolutionParity(t *testing.T) {
	const admin = "ResolveAdmin"
	const reason = "Resolution probe reason"
	const cachedBan = "ResolveCacheBan"
	const cachedWhite = "ResolveCacheWL"
	const cachedWhiteIdentity = "ResolveOtherWL"
	const seenBan = "ResolveSeenBan"
	const seenWhite = "ResolveSeenWL"
	const unseenBan = "resolvenewban"
	const unseenWhite = "resolvenewwhite"
	const seedExpiry = "2099-01-01 00:00:00 +0000"
	cache, err := json.Marshal([]map[string]string{
		{"name": cachedBan, "uuid": offlineStatusSample(cachedBan).ID, "expiresOn": seedExpiry},
		{"name": cachedWhite, "uuid": offlineStatusSample(cachedWhiteIdentity).ID, "expiresOn": seedExpiry},
	})
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"ops.json": opsJSONFor(admin), "usercache.json": string(cache),
		"banned-players.json": "[]", "whitelist.json": "[]",
	}
	runJavaWhitelistFixture(t, files, func(t *testing.T, addr, dir string) {
		op, outcome := capacityLogin(t, addr, admin, "profile resolution operator")
		if outcome != "Play" {
			t.Fatalf("operator entered %s, want Play", outcome)
		}
		opProfile := offlineStatusSample(admin)
		checkReentryStatus(t, addr, "operator ready", opProfile)
		visibilityPing(t, op, 9860, nil)

		departed := checkWhitelistIdentityLogin(t, addr, seenWhite, "previously admitted whitelist profile", "")
		visibilityPing(t, departed, 9861, nil)
		checkReentryStatus(t, addr, "before previous profile departs", opProfile, offlineStatusSample(seenWhite))
		_ = departed.conn.Close()
		checkReentryStatus(t, addr, "previous profile departed", opProfile)
		live := checkWhitelistIdentityLogin(t, addr, seenBan, "live ban target", "")
		visibilityPing(t, live, 9862, nil)
		checkReentryStatus(t, addr, "before alias ban", opProfile, offlineStatusSample(seenBan))

		checkAdminCommandReply(t, op, "ban ResolveNewBan "+reason, "commands.ban.success", unseenBan, reason)
		checkAdminCommandReply(t, op, "ban resolvecacheban "+reason, "commands.ban.success", cachedBan, reason)
		checkAdminCommandReply(t, op, "ban resolveseenban "+reason, "commands.ban.success", seenBan, reason)
		checkActiveProfileBanDisconnect(t, live)
		checkReentryStatus(t, addr, "ban retired matching live UUID", opProfile)

		checkAdminCommandReply(t, op, "whitelist add ResolveNewWhite", "commands.whitelist.add.success", unseenWhite)
		checkAdminCommandReply(t, op, "whitelist add resolvecachewl", "commands.whitelist.add.success", cachedWhite)
		checkAdminCommandReply(t, op, "whitelist add resolveseenwl", "commands.whitelist.add.success", seenWhite)

		banRows := adminProfileRows(t, dir, "banned-players.json")
		whiteRows := adminProfileRows(t, dir, "whitelist.json")
		cacheRows := adminProfileRows(t, dir, "usercache.json")
		if len(banRows) != 3 || len(whiteRows) != 3 {
			t.Fatalf("ban rows %v and whitelist rows %v, want three each", banRows, whiteRows)
		}
		for _, name := range []string{unseenBan, cachedBan, seenBan} {
			profile := offlineStatusSample(name)
			row := banRows[name]
			if row["uuid"] != profile.ID || row["reason"] != reason || row["source"] != admin || row["expires"] != "forever" {
				t.Fatalf("unexpected ban row %v for %s", row, name)
			}
		}
		for name, identity := range map[string]string{
			unseenWhite: unseenWhite, cachedWhite: cachedWhiteIdentity, seenWhite: seenWhite,
		} {
			if uuid := offlineStatusSample(identity).ID; whiteRows[name]["uuid"] != uuid {
				t.Fatalf("whitelist row for %s = %v, want UUID %s", name, whiteRows[name], uuid)
			}
		}
		for name, identity := range map[string]string{
			unseenBan: unseenBan, unseenWhite: unseenWhite, cachedBan: cachedBan,
			cachedWhite: cachedWhiteIdentity, seenBan: seenBan, seenWhite: seenWhite,
		} {
			row := cacheRows[name]
			if uuid := offlineStatusSample(identity).ID; row["uuid"] != uuid {
				t.Fatalf("usercache row for %s = %v, want UUID %s", name, row, uuid)
			}
			expiry, err := time.Parse("2006-01-02 15:04:05 -0700", row["expiresOn"])
			if err != nil || !expiry.After(time.Now()) {
				t.Fatalf("expired or malformed usercache row %v: %v", row, err)
			}
			if name == cachedBan || name == cachedWhite {
				seed, _ := time.Parse("2006-01-02 15:04:05 -0700", seedExpiry)
				if !expiry.Equal(seed) {
					t.Fatalf("seeded cache expiry %v, want %v", expiry, seed)
				}
			}
		}

		probeLogin := func(name, refusal string, args ...any) {
			t.Helper()
			peer := checkWhitelistIdentityLogin(t, addr, name, "fresh "+name, refusal, args...)
			if refusal == "" {
				visibilityPing(t, peer, 9863, nil)
				checkReentryStatus(t, addr, name+" joined", opProfile, offlineStatusSample(name))
			}
			_ = peer.conn.Close()
			visibilityPing(t, op, 9864, nil)
			checkReentryStatus(t, addr, "operator only after "+name, opProfile)
		}
		for _, name := range []string{unseenBan, cachedBan, seenBan} {
			probeLogin(name, "multiplayer.disconnect.banned.reason", reason)
		}
		for _, name := range []string{"ResolveNewBan", "resolvecacheban", "resolveseenban"} {
			probeLogin(name, "")
		}
		checkAdminCommandReply(t, op, "whitelist on", "commands.whitelist.enabled")
		for _, name := range []string{unseenWhite, cachedWhiteIdentity, seenWhite} {
			probeLogin(name, "")
		}
		for _, name := range []string{"ResolveNewWhite", cachedWhite, "resolvecachewl", "resolveseenwl", "ResolveUnlisted"} {
			probeLogin(name, "multiplayer.disconnect.not_whitelisted")
		}

		_ = op.conn.Close()
		status := waitForStatusVisibility(t, addr, func(status statusVisibilityFields) bool {
			return status.Players.Online == 0
		})
		if status.Players.Online != 0 || status.Players.Max != 2 {
			t.Fatalf("terminal Status = %d/%d, want 0/2", status.Players.Online, status.Players.Max)
		}
		t.Log("terminal Status 0/2")
	})
}

func adminProfileRows(t *testing.T, dir, filename string) map[string]map[string]string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, filename))
	if err != nil {
		t.Fatal(err)
	}
	var rows []map[string]string
	if err := json.Unmarshal(data, &rows); err != nil {
		t.Fatalf("%s invalid rows: %v", filename, err)
	}
	index := make(map[string]map[string]string, len(rows))
	for _, row := range rows {
		if name := row["name"]; name == "" || index[name] != nil {
			t.Fatalf("%s empty or repeated name row %v", filename, row)
		} else {
			index[name] = row
		}
	}
	t.Logf("%s %v", filename, rows)
	return index
}
