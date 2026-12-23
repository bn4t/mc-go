package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"mc-go/internal/server"
)

func TestConfiguredServerData(t *testing.T) {
	dir := t.TempDir()
	s := server.New("unused")
	t.Cleanup(s.Stop)
	s.WorldDir = dir
	if err := saveConfiguredServerData(s); err != nil {
		t.Fatalf("native-only save: %v", err)
	}
	check := func(path string) {
		t.Helper()
		if err := saveConfiguredServerData(s); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(path)
		if err != nil || !json.Valid(data) {
			t.Fatalf("missing or invalid JSON at %s: %v", path, err)
		}
	}
	s.DataPath = filepath.Join(dir, "explicit.json")
	check(s.DataPath)
	s.WorldDir, s.DataPath = "", ""
	s.WorldPath = filepath.Join(dir, "world.json")
	check(s.WorldPath + ".data.json")
	s.DataPath = dir
	if err := saveConfiguredServerData(s); err == nil {
		t.Fatal("writing JSON to a directory did not report an error")
	}
}
