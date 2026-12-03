//go:build blackbox

package blackbox

import (
	"fmt"
	"testing"
	"time"

	"mc-go/internal/server"
)

func TestJavaProfileCacheAdmissionParity(t *testing.T) {
	const existing, arriving, returning, rejected = "CacheKept", "CacheAtJoin", "CacheReturn", "CacheBanned"
	const expiry = "2099-01-01 00:00:00 +0000"
	seed := fmt.Sprintf(`[{"name":%q,"uuid":%q,"expiresOn":%q},{"name":%q,"uuid":%q,"expiresOn":%q}]`,
		existing, offlineStatusSample(existing).ID, expiry, returning, offlineStatusSample(returning).ID, expiry)
	ban := fmt.Sprintf(`[{"name":%q,"uuid":%q,"source":"Fixture","expires":"forever","reason":"Cache ban control"}]`, rejected, offlineStatusSample(rejected).ID)
	files := map[string]string{"usercache.json": seed, "banned-players.json": ban}
	runJavaWhitelistFixture(t, files, func(t *testing.T, addr, dir string) {
		layout := "2006-01-02 15:04:05 -0700"
		seedExpiry, err := time.Parse(layout, expiry)
		if err != nil {
			t.Fatal(err)
		}
		checkOriginal := func(row map[string]string, name string) {
			t.Helper()
			saved, err := time.Parse(layout, row["expiresOn"])
			if err != nil || !saved.Equal(seedExpiry) || row["uuid"] != offlineStatusSample(name).ID {
				t.Fatalf("original cache entry for %s = %v", name, row)
			}
		}
		checkSeed := func(phase string) {
			t.Helper()
			rows := adminProfileRows(t, dir, "usercache.json")
			if len(rows) != 2 {
				t.Fatalf("%s original user cache rows = %v", phase, rows)
			}
			checkOriginal(rows[existing], existing)
			checkOriginal(rows[returning], returning)
		}
		checkExpiry := func(row map[string]string, name string) {
			t.Helper()
			until, err := time.Parse(layout, row["expiresOn"])
			now := time.Now()
			if err != nil || until.Before(now.AddDate(0, 0, 27)) || until.After(now.AddDate(0, 0, 32)) || row["uuid"] != offlineStatusSample(name).ID {
				t.Fatalf("persisted expiry for %s = %v, %v, row %v", name, until, err, row)
			}
		}

		checkWhitelistIdentityLogin(t, addr, rejected, "banned profile cache control", "multiplayer.disconnect.banned.reason", "Cache ban control")
		checkSeed("after Login refusal")

		conn, pr, pw := loginStart(t, addr, arriving)
		t.Cleanup(func() { _ = conn.Close() })
		if err := conn.SetDeadline(time.Now().Add(60 * time.Second)); err != nil {
			t.Fatal(err)
		}
		uuid, name := readLoginSuccess(t, pr, pw, arriving)
		if uuid != offlineUUIDBlackbox(arriving) || name != arriving {
			t.Fatalf("Login Success = %s %x", name, uuid)
		}
		checkSeed("Login Success acknowledgement pending")
		first := playSession{conn: conn, pr: pr, pw: pw}
		appearanceWrite(t, first, server.IDLoginAcknowledged, nil)
		appearanceWrite(t, first, server.IDConfigClientInformation, appearanceSettings(0x7f, 1))
		expectConfigurationFinish(t, first, true)
		checkSeed("Finish acknowledgement pending")
		appearanceWrite(t, first, server.IDConfigFinishAck, nil)
		if readCapacityPlay(t, first, "first cache admission") == 0 {
			t.Fatal("expected Play admission")
		}
		visibilityPing(t, first, 9870, nil)
		checkReentryStatus(t, addr, "cache profile admitted", offlineStatusSample(arriving))

		rows := adminProfileRows(t, dir, "usercache.json")
		if len(rows) != 3 {
			t.Fatalf("persisted live cache rows = %v", rows)
		}
		checkOriginal(rows[existing], existing)
		checkOriginal(rows[returning], returning)
		checkExpiry(rows[arriving], arriving)

		second, outcome := capacityLogin(t, addr, returning, "cache refresh admission")
		if outcome != "Play" {
			t.Fatalf("returning profile entered %s", outcome)
		}
		visibilityPing(t, second, 9871, nil)
		checkReentryStatus(t, addr, "cached profile admitted", offlineStatusSample(arriving), offlineStatusSample(returning))
		rows = adminProfileRows(t, dir, "usercache.json")
		if len(rows) != 3 {
			t.Fatalf("persisted refreshed cache rows = %v", rows)
		}
		checkOriginal(rows[existing], existing)
		checkExpiry(rows[arriving], arriving)
		checkExpiry(rows[returning], returning)
	})
}
