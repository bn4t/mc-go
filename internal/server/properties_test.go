package server

import (
	"os"
	"path/filepath"
	"testing"

	"mc-go/internal/world"
)

func TestStartupDifficultySettings(t *testing.T) {
	for _, tc := range []struct {
		name, properties string
		savedHard, lock  bool
		want             byte
	}{
		{"no properties", "", false, true, DifficultyPeaceful},
		{"normal", "difficulty=normal", false, false, DifficultyNormal},
		{"locked", "difficulty=hard", false, true, DifficultyHard},
		{"former configuration", "hardcore=true\ndifficulty=easy", false, true, DifficultyEasy},
		{"saved hardcore", "hardcore=false\ndifficulty=easy", true, true, DifficultyHard},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "world")
			diff := "peaceful"
			if tc.savedHard {
				diff = "hard"
			}
			if err := world.WriteLevel(world.LevelData{Dir: path, LevelName: "world", Generator: "flat", Seed: 72, Spawn: [3]int{8, -60, 8}, Difficulty: diff, DifficultyLocked: tc.lock, Hardcore: tc.savedHard}); err != nil {
				t.Fatal(err)
			}
			s := New("unused")
			t.Cleanup(s.Stop)
			if tc.properties != "" {
				config := filepath.Join(dir, "server.properties")
				if err := os.WriteFile(config, []byte(tc.properties+"\n"), 0600); err != nil {
					t.Fatal(err)
				}
				p, err := LoadServerProperties(config)
				if err != nil {
					t.Fatal(err)
				}
				if err := s.ApplyProperties(p, dir, nil); err != nil {
					t.Fatal(err)
				}
			} else {
				s.WorldDir = path
			}
			if err := s.LoadDedicatedWorld(); err != nil {
				t.Fatal(err)
			}
			if s.difficulty != tc.want || s.difficultyLocked != tc.lock || s.hardcore != tc.savedHard {
				t.Fatalf("difficulty %d lock %v hardcore %v", s.difficulty, s.difficultyLocked, s.hardcore)
			}
			if !s.hardcore {
				s.setDifficulty(DifficultyNormal)
				if err := s.LoadWorld(); err != nil {
					t.Fatal(err)
				}
				if s.difficulty != DifficultyNormal {
					t.Fatal("reapplied property on second load")
				}
			}
		})
	}
}

// TestRegionCompressionProperty pins the server.properties key that
// selects the region record codec. The measured native behavior is an
// exact, case-sensitive name lookup over deflate/none/lz4, with any
// other value logged and the deflate default kept rather than a
// refusal to start.
func TestRegionCompressionProperty(t *testing.T) {
	for _, tc := range []struct {
		value string
		want  world.RegionCodec
	}{
		{"deflate", world.RegionDeflate},
		{"none", world.RegionNone},
		{"lz4", world.RegionLZ4},
		{"LZ4", world.RegionDeflate},   // case-sensitive
		{"gzip", world.RegionDeflate},  // readable, never selectable
		{"bogus", world.RegionDeflate}, // logged, default kept
	} {
		t.Run(tc.value, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "server.properties")
			if err := os.WriteFile(path, []byte("region-file-compression="+tc.value+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			props, err := LoadServerProperties(path)
			if err != nil {
				t.Fatalf("load server.properties: %v", err)
			}
			s := New("127.0.0.1:0")
			if err := s.ApplyProperties(props, dir, nil); err != nil {
				t.Fatalf("apply server.properties: %v", err)
			}
			if s.RegionCompression != tc.want {
				t.Errorf("region-file-compression=%q selects %d, want %d", tc.value, s.RegionCompression, tc.want)
			}
		})
	}
}

func TestWhitelistToggleWithoutPropertiesFile(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	s.ServerDir = t.TempDir()
	if !s.setWhitelistEnabled(true) || !s.whitelistOn.Load() {
		t.Fatal("whitelist did not enable in memory")
	}
	if s.setWhitelistEnabled(true) {
		t.Fatal("enabling an enabled whitelist reported another change")
	}
	if !s.setWhitelistEnabled(false) || s.whitelistOn.Load() {
		t.Fatal("whitelist did not disable in memory")
	}
	if _, err := os.Stat(filepath.Join(s.ServerDir, "server.properties")); !os.IsNotExist(err) {
		t.Fatalf("whitelist toggle without properties did not preserve file absence: %v", err)
	}
}

func TestWhitelistToggleKeepsLiveFlagOnStoreFailure(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	dir := t.TempDir()
	path := filepath.Join(dir, "instance.properties")
	properties, err := LoadServerProperties(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ApplyProperties(properties, dir, nil); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path, path+".seed"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	if !s.setWhitelistEnabled(true) || !s.whitelistOn.Load() {
		t.Fatal("properties write failure prevented the live whitelist change")
	}
	if got := properties.Get("white-list"); got != "false" {
		t.Fatalf("applied properties object mutated to %q", got)
	}
	if info, err := os.Stat(path); err != nil || !info.IsDir() {
		t.Fatalf("failed store replaced the directory: %v", err)
	}
}
