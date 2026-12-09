package world

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// TestLevelRoundTrip pins mc-go's own reading of the files it writes,
// which is what a server restarted on its own world directory does.
// The cross-server half of this - that the real 26.2 server reads these
// same files - is the blackbox suite's, which boots the jar on a
// directory mc-go saved.
func TestLevelRoundTrip(t *testing.T) {
	// The directory does not exist yet: saving a world for the first
	// time is the ordinary case, and the real server creates the
	// directory then too.
	dir := filepath.Join(t.TempDir(), "nested", "world")
	want := LevelData{
		Dir:                dir,
		LevelName:          "parity",
		GameType:           1,
		Difficulty:         "hard",
		DifficultyLocked:   true,
		Hardcore:           true,
		Seed:               1,
		GenerateStructures: true,
		GameTime:           4242,
		DayTime:            6000,
		Spawn:              [3]int{0, -60, 0},
		SpawnDimension:     "minecraft:the_nether",
		SpawnYaw:           -50.5,
		SpawnPitch:         15.25,
		GameRules: map[string]string{
			"minecraft:advance_time":                     "false",
			"minecraft:max_block_modifications":          "32768",
			"minecraft:fire_spread_radius_around_player": "128",
		},
	}
	if err := WriteLevel(want); err != nil {
		t.Fatalf("write: %v", err)
	}
	for _, f := range []string{"level.dat", "data/minecraft/world_gen_settings.dat", "data/minecraft/world_clocks.dat", "data/minecraft/game_rules.dat"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Errorf("the real server reads %s unconditionally: %v", f, err)
		}
	}

	got, err := ReadLevel(dir)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if got.LevelName != want.LevelName {
		t.Errorf("level name = %q, want %q", got.LevelName, want.LevelName)
	}
	if got.Seed != want.Seed {
		t.Errorf("seed = %d, want %d", got.Seed, want.Seed)
	}
	if got.GameTime != want.GameTime {
		t.Errorf("game time = %d, want %d", got.GameTime, want.GameTime)
	}
	if got.DayTime != want.DayTime {
		t.Errorf("day time = %d, want %d", got.DayTime, want.DayTime)
	}
	if !got.HasSpawn || got.SpawnDimension != want.SpawnDimension || got.Spawn != want.Spawn || got.SpawnYaw != want.SpawnYaw || got.SpawnPitch != want.SpawnPitch {
		t.Errorf("spawn = %s %v at (%v, %v), present=%t, want %s %v at (%v, %v)", got.SpawnDimension, got.Spawn, got.SpawnYaw, got.SpawnPitch, got.HasSpawn, want.SpawnDimension, want.Spawn, want.SpawnYaw, want.SpawnPitch)
	}
	if got.Difficulty != want.Difficulty {
		t.Errorf("difficulty = %q, want %q", got.Difficulty, want.Difficulty)
	}
	if got.DifficultyLocked != want.DifficultyLocked {
		t.Errorf("difficulty locked = %t, want %t", got.DifficultyLocked, want.DifficultyLocked)
	}
	if got.Hardcore != want.Hardcore {
		t.Errorf("hardcore = %t, want %t", got.Hardcore, want.Hardcore)
	}
	// The rules come back as the server states them even though the
	// file holds them as typed NBT: a byte for the boolean rules, an
	// int for the counted ones.
	for name, v := range want.GameRules {
		if got.GameRules[name] != v {
			t.Errorf("game rule %s = %q, want %q", name, got.GameRules[name], v)
		}
	}
}

func TestLevelBackupFailurePreservesPrimary(t *testing.T) {
	data := LevelData{Dir: t.TempDir(), Difficulty: "easy"}
	path := filepath.Join(data.Dir, "level.dat")
	if err := WriteLevel(data); err != nil {
		t.Fatal(err)
	}
	first, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	backup := path + "_old"
	if _, err := os.Stat(backup); !os.IsNotExist(err) {
		t.Fatalf("fresh save backup stat error = %v, want missing file", err)
	}
	if err := os.Mkdir(backup, 0o755); err != nil {
		t.Fatal(err)
	}
	data.Difficulty = "hard"
	if err := WriteLevel(data); err == nil {
		t.Fatal("save succeeded with the backup path blocked by a directory")
	}
	if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, first) {
		t.Fatalf("failed save changed the primary file, read error = %v", err)
	}
	if staged, err := filepath.Glob(filepath.Join(data.Dir, ".native-*.tmp")); err != nil || len(staged) != 0 {
		t.Fatalf("staged files after failed save = %v, glob error = %v", staged, err)
	}
	if err := os.Remove(backup); err != nil {
		t.Fatal(err)
	}
	if err := WriteLevel(data); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(backup); err != nil || !bytes.Equal(got, first) {
		t.Fatalf("retried save did not back up the original file, read error = %v", err)
	}
	if got, err := ReadLevel(data.Dir); err != nil || got.Difficulty != "hard" {
		t.Fatalf("retried save difficulty = %q, read error = %v", got.Difficulty, err)
	}
}

func TestLoadLevelRejectsDamagedBackupWithoutPrimary(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "level.dat")
	backup := path + "_old"
	damaged := []byte{0x1f, 0x8b, 0x08}
	if err := os.WriteFile(backup, damaged, 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := LoadLevel(dir); err == nil || got != nil {
		t.Fatalf("LoadLevel returned %v, error %v for an unreadable backup", got, err)
	}
	if got, err := os.ReadFile(backup); err != nil || !bytes.Equal(got, damaged) {
		t.Fatalf("failed load changed the backup, read error = %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("failed load primary stat error = %v, want missing file", err)
	}
}
