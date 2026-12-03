package server

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"mc-go/api/player"
)

func TestExpiredAdminBansPruneInMemory(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	s.ServerDir = t.TempDir()
	const expired = "2001-01-01 00:00:00 +0000"
	const expiredIP = "127.0.0.2"
	const legacyIP = "127.0.0.3"
	profile := player.Profile{Name: "ExpiredPlayer", UUID: offlineUUID("ExpiredPlayer")}
	legacyUUID := DashUUID(offlineUUID("LegacyPlayer"))
	future := time.Now().Add(time.Hour)
	files := map[string]any{
		"banned-players.json": []adminBanEntry{
			{UUID: DashUUID(profile.UUID), Name: profile.Name, Expires: expired},
			{UUID: legacyUUID, Name: "LegacyPlayer", Expires: "unrecognized"},
			{UUID: DashUUID(offlineUUID("FuturePlayer")), Name: "FuturePlayer", Expires: adminStamp(future)},
		},
		"banned-ips.json": []adminIPBanEntry{
			{IP: expiredIP, Expires: expired},
			{IP: legacyIP},
		},
	}
	original := make(map[string][]byte, len(files))
	for name, rows := range files {
		data, err := json.Marshal(rows)
		if err != nil {
			t.Fatal(err)
		}
		original[name] = data
		if err := os.WriteFile(filepath.Join(s.ServerDir, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.LoadAdminFiles(); err != nil {
		t.Fatal(err)
	}
	if listed := s.runBanlist(nil); !listed.hasResult || listed.result != 5 || len(listed.extra) != 5 {
		t.Fatalf("banlist before admission lookups has result %d and %d rows, want five", listed.result, len(listed.extra))
	}
	ver, _ := NegotiateVersion(ProtocolVersion)
	s.banMu.Lock()
	defer s.banMu.Unlock()
	if _, banned := s.profileBanLocked(profile, &Session{ver: ver}); banned {
		t.Fatal("expired UUID was accepted as a ban")
	}
	if _, banned := s.bannedNames[profile.Name]; banned || len(s.bansList) != 2 {
		t.Fatal("expired profile survived in the name index or ordered rows")
	}
	if _, banned := s.bannedUUIDs[legacyUUID]; !banned || !s.nextProfileBanExpiry.Equal(future.Truncate(time.Second)) {
		t.Fatal("profile pruning changed the legacy or future ban")
	}
	if _, banned := s.bannedIPs[expiredIP]; !banned || len(s.ipBansList) != 2 {
		t.Fatal("profile lookup pruned the unrelated IP list")
	}
	if !s.pruneExpiredIPBans() {
		t.Fatal("expired IP entry did not trigger pruning")
	}
	if _, banned := s.bannedIPs[expiredIP]; banned || len(s.ipBansList) != 1 || !s.nextIPBanExpiry.IsZero() {
		t.Fatal("expired IP survived in the index or ordered rows")
	}
	if _, banned := s.bannedIPs[legacyIP]; !banned {
		t.Fatal("IP pruning discarded a record without an expiry date")
	}
	for name, data := range original {
		got, err := os.ReadFile(filepath.Join(s.ServerDir, name))
		if err != nil || !bytes.Equal(got, data) {
			t.Errorf("pruning changed %s: %v", name, err)
		}
	}
}
