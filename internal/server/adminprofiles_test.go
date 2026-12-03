package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestAdminProfileCacheStartupPreservesAtOrBelowCap(t *testing.T) {
	rows := make([]cachedAdminProfile, adminProfileCacheLimit)
	for i := range rows {
		rows[i] = cachedAdminProfile{
			adminProfile: offlineAdminProfile(fmt.Sprintf("CacheCap%04d", i)),
			ExpiresOn:    "2099-01-01 00:00:00 +0000",
		}
	}
	atCap, err := json.MarshalIndent(rows, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		data []byte
	}{
		{"missing", nil},
		{"malformed", []byte("[{")},
		{"at cap", atCap},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &Server{ServerDir: t.TempDir()}
			path := filepath.Join(s.ServerDir, adminProfileCacheFile)
			if tc.data != nil {
				if err := os.WriteFile(path, tc.data, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if err := s.LoadAdminFiles(); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(path)
			if tc.data == nil {
				if !os.IsNotExist(err) {
					t.Fatalf("missing cache read returned %v, want os.ErrNotExist", err)
				}
				return
			}
			if err != nil || !bytes.Equal(data, tc.data) {
				t.Fatalf("startup changed the %s cache (%d bytes, error %v)", tc.name, len(data), err)
			}
		})
	}
}
