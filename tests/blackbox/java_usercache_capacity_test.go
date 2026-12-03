//go:build blackbox

package blackbox

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type usercacheCapacitySavedRow struct {
	UUID      string `json:"uuid"`
	Name      string `json:"name"`
	ExpiresOn string `json:"expiresOn"`
}

func TestJavaUsercacheCapacityParity(t *testing.T) {
	const (
		savedLimit = 1000
		seedCount  = savedLimit + 5
		admin      = "CacheCapAdmin"
		first      = "CacheUnseen26"
		second     = "CacheNext26"
		reason     = "Cache persistence probe"
		seedExpiry = "2099-01-01 00:00:00 +0000"
	)
	profiles := make([]statusSampleJSON, seedCount)
	for i := range profiles {
		// This permutation distinguishes saved recency from sorting by name.
		profiles[i] = offlineStatusSample(fmt.Sprintf("CacheCap%04d", (i*29)%seedCount))
	}
	oldest := &profiles[len(profiles)-1]
	oldest.ID = offlineStatusSample("OtherCacheID").ID
	seed := make([]usercacheCapacitySavedRow, seedCount)
	for i, profile := range profiles {
		seed[i] = usercacheCapacitySavedRow{UUID: profile.ID, Name: profile.Name, ExpiresOn: seedExpiry}
	}
	body, err := json.MarshalIndent(seed, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"ops.json": opsJSONFor(admin), "usercache.json": string(body), "banned-players.json": "[]",
	}
	adminProfile := offlineStatusSample(admin)
	firstProfile := offlineStatusSample(strings.ToLower(first))
	secondProfile := offlineStatusSample(strings.ToLower(second))
	runJavaWhitelistFixture(t, files, func(t *testing.T, addr, dir string) {
		wantNewest := func(newest ...statusSampleJSON) []statusSampleJSON {
			return append(newest, profiles[:savedLimit-len(newest)]...)
		}
		checkSnapshot := func(phase string, newest ...statusSampleJSON) []byte {
			t.Helper()
			return checkUsercacheCapacitySnapshot(t, dir, phase, wantNewest(newest...))
		}
		checkSnapshot("ready startup")
		op, outcome := capacityLogin(t, addr, admin, "cache capacity operator")
		if outcome != "Play" {
			t.Fatalf("operator entered %s, want Play", outcome)
		}
		visibilityPing(t, op, 9930, nil)
		checkReentryStatus(t, addr, "operator ready", adminProfile)
		checkSnapshot("operator joined", adminProfile)

		checkAdminCommandReply(t, op, "ban "+first+" "+reason, "commands.ban.success", firstProfile.Name, reason)
		before := checkSnapshot("first generated profile", firstProfile, adminProfile)
		checkAdminCommandReply(t, op, "ban "+strings.ToLower(oldest.Name)+" "+reason, "commands.ban.success", oldest.Name, reason)
		row := adminProfileRows(t, dir, "banned-players.json")[oldest.Name]
		if row["uuid"] != oldest.ID || row["reason"] != reason || row["source"] != admin {
			t.Fatalf("oldest cached profile ban = %v, want UUID %s, source %s, reason %s", row, oldest.ID, admin, reason)
		}
		after := checkSnapshot("omitted profile cache hit", firstProfile, adminProfile)
		if !bytes.Equal(before, after) {
			t.Fatal("cache hit changed the saved file")
		}
		t.Logf("resolved omitted profile %s %s with the saved cache unchanged", oldest.Name, oldest.ID)

		checkAdminCommandReply(t, op, "ban "+second+" "+reason, "commands.ban.success", secondProfile.Name, reason)
		checkSnapshot("second generated profile", secondProfile, *oldest, firstProfile, adminProfile)
		visibilityPing(t, op, 9931, nil)
		checkReentryStatus(t, addr, "operator still live", adminProfile)
		_ = op.conn.Close()
		end := waitForStatusVisibility(t, addr, func(status statusVisibilityFields) bool { return status.Players.Online == 0 })
		if end.Players.Online != 0 || end.Players.Max != 2 {
			t.Fatalf("terminal Status %d/%d, want 0/2", end.Players.Online, end.Players.Max)
		}
		t.Log("terminal Status 0/2")
	})
}

func checkUsercacheCapacitySnapshot(t *testing.T, dir, phase string, want []statusSampleJSON) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, "usercache.json"))
	if err != nil {
		t.Fatal(err)
	}
	var rows []usercacheCapacitySavedRow
	if err := json.Unmarshal(raw, &rows); err != nil {
		t.Fatalf("%s: invalid cache: %v", phase, err)
	}
	if len(rows) != len(want) {
		t.Fatalf("%s saved rows = %d, want %d", phase, len(rows), len(want))
	}
	for i, row := range rows {
		got := statusSampleJSON{Name: row.Name, ID: row.UUID}
		if got != want[i] {
			t.Fatalf("%s row %d = %#v, want %#v", phase, i+1, got, want[i])
		}
	}
	t.Logf("%s matched %d ordered profiles, SHA-256 %x", phase, len(rows), sha256.Sum256(raw))
	return raw
}
