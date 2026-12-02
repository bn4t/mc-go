package server

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"mc-go/internal/world"
)

func TestNativeWorldBorderSavePreservesImportedLerpUntilSizeEdit(t *testing.T) {
	s := nativeSaveTestServer(t)
	path := filepath.Join(s.WorldDir, "dimensions", "minecraft", "the_nether", "data", "minecraft", "world_border.dat")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	data := map[string]any{
		"center_x": -20.25, "center_z": 10.625,
		"size": float64(120), "lerp_target": float64(700), "lerp_time": int64(37),
		"warning_blocks": int32(7), "warning_time": int32(75),
		"damage_per_block": 0.300000000000001, "safe_zone": 3.250000000000001,
	}
	root := map[string]any{"DataVersion": int32(world.DataVersion26_2), "data": data}
	if err := writePlayerGzipNBT(path, root); err != nil {
		t.Fatal(err)
	}
	if err := s.LoadWorld(); err != nil {
		t.Fatal(err)
	}
	if got := *s.borderFor(dimOverworld); got != *defaultBorder() {
		t.Fatalf("Nether border changed Overworld defaults: %+v", got)
	}
	saveAndCheck := func() {
		t.Helper()
		if err := s.SaveWorld(); err != nil {
			t.Fatal(err)
		}
		got, err := readPlayerGzipNBT(path)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, root) {
			t.Errorf("Nether border SavedData = %#v, want %#v", got, root)
		}
	}
	s.simulationAction(func() {
		s.runWorldBorderWarning(s.borderFor(dimNether), dimNether, []string{"warning", "time", "2.25s"})
	})
	data["warning_time"] = int32(45)
	saveAndCheck()
	s.simulationAction(func() {
		s.runWorldBorderSet(s.borderFor(dimNether), dimNether, []string{"set", "200"}, false)
	})
	data["size"], data["lerp_target"], data["lerp_time"] = float64(200), float64(200), int64(0)
	saveAndCheck()
}
