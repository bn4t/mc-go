package server

import (
	"strings"
	"testing"
	"time"
)

func TestTamableLegacyOwner(t *testing.T) {
	s := New("unused")
	now := time.Now()
	cached := offlineAdminProfile("CachedPetOwner")
	s.adminProfiles.remember(cached, now)
	check := func(input string, want [16]byte, present bool) {
		t.Helper()
		if u, ok := s.tamableOwner(input); u != want || ok != present {
			t.Fatalf("Owner %q = %x, present %t, want %x, present %t", input, u, ok, want, present)
		}
	}
	var absent [16]byte
	check("", absent, false)
	check("CACHEDPETOWNER", offlineUUID("CachedPetOwner"), true)
	check("UnseenOwner", offlineUUID("unseenowner"), true)
	check("0123456789ABCDEF", offlineUUID("0123456789abcdef"), true)
	check("0123456789ABCDEFG", absent, false)
	check("00000000-0000-0000-0000-000000000000", absent, true)
	check(strings.Repeat("😀", 8), offlineUUID(strings.Repeat("😀", 8)), true)
	check(strings.Repeat("😀", 8)+"a", absent, false)
	s.OnlineMode = true
	check("CACHEDPETOWNER", offlineUUID("CachedPetOwner"), true)
	check("NoSuchOwner", absent, false)
	s.adminProfiles.remember(cached, now.AddDate(0, -2, 0))
	check("CACHEDPETOWNER", absent, false)
	s.OnlineMode = false
	check("CACHEDPETOWNER", offlineUUID("cachedpetowner"), true)
}
