package server

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"mc-go/internal/nbt"
	"mc-go/internal/world"
)

func TestNativeRocketCrossingAndExpiry(t *testing.T) {
	seed := nativeSaveTestServer(t)
	if err := seed.SaveWorld(); err != nil {
		t.Fatal(err)
	}
	dim := world.DimensionDir(seed.WorldDir, dimOverworld)
	vec := func(x, y, z float64) nbt.List { return nbt.List{Elem: nbt.TagDouble, Items: []any{x, y, z}} }
	words := []int32{301, -802, 9, 4}
	owner := []int32{7, 6, 5, 4}
	stack := map[string]any{"id": "minecraft:firework_rocket", "count": int32(1)}
	row := map[string]any{
		"id": "minecraft:firework_rocket", "Pos": vec(15.75, 4, 2.5), "Motion": vec(.5, 0, 0), "UUID": words,
		"Owner": owner, "ShotAtAngle": int8(1), "Silent": int8(1), "HasBeenShot": int8(1), "LeftOwner": int8(1),
		"Life": int32(17), "LifeTime": int32(19), "FireworksItem": stack,
	}
	// An unsupported component and a passenger tree must
	// stay intact next to the live root. A different slot must not be rewritten.
	custom := map[string]any{"id": "minecraft:firework_rocket", "Pos": vec(3, 4, 3), "UUID": []int32{55, 66, 77, 88},
		"LifeTime": int32(23), "FireworksItem": map[string]any{"id": "minecraft:firework_rocket", "count": int32(2),
			"components": map[string]any{"example:unhandled": map[string]any{"keep": []int32{9, 2}}}}}
	tree := map[string]any{"id": "minecraft:cow", "Pos": vec(7, 4, 7), "UUID": []int32{101, 102, 103, 104},
		"Passengers": nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"id": "minecraft:firework_rocket", "UUID": []int32{404, 505, 606, 707}, "LifeTime": int32(31)}}}}
	neighbor := map[string]any{"id": "minecraft:arrow", "Pos": vec(67, 4, 7), "UUID": []int32{31, 32, 33, 34}, "sample": "unused"}
	first, dest, other := [2]int32{0, 0}, [2]int32{1, 0}, [2]int32{4, 0}
	if err := world.SaveEntityRegions(dim, map[[2]int32][]map[string]any{first: {row, custom, tree}, other: {neighbor}}); err != nil {
		t.Fatal(err)
	}
	read := func() map[[2]int32][]map[string]any {
		t.Helper()
		rows, err := world.LoadEntityRegionChunks(dim)
		if err != nil {
			t.Fatal(err)
		}
		return rows
	}
	neighborBytes := func() []byte {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join(dim, "entities", "r.0.0.mca"))
		if err != nil || len(raw) < 8192 {
			t.Fatalf("neighbor region %d bytes: %v", len(raw), err)
		}
		const header = 4 * 4
		entry := int(binary.BigEndian.Uint32(raw[header:]))
		start, size := (entry>>8)*4096, (entry&255)*4096
		if start < 8192 || size == 0 || start+size > len(raw) {
			t.Fatalf("neighbor start %d length %d", start, size)
		}
		return append(bytes.Clone(raw[4096+header:4096+header+4]), raw[start:start+size]...)
	}
	initial := read()
	untouched := neighborBytes()
	id := uuidFromInts(words)
	load := func() (*Server, *Entity) {
		t.Helper()
		s := nativeSaveTestServer(t)
		s.WorldDir = seed.WorldDir
		if err := s.LoadWorld(); err != nil {
			t.Fatal(err)
		}
		for _, u := range [][]int32{{55, 66, 77, 88}, {101, 102, 103, 104}, {404, 505, 606, 707}, {31, 32, 33, 34}} {
			if s.entityByUUID(uuidFromInts(u)) != nil {
				t.Fatalf("opaque record materialized: %v", u)
			}
		}
		return s, s.entityByUUID(id)
	}
	persist := func(s *Server, life int32, x float64) {
		t.Helper()
		if err := s.SaveWorld(); err != nil {
			t.Fatal(err)
		}
		got := read()
		if !bytes.Equal(untouched, neighborBytes()) || !reflect.DeepEqual(got[other], initial[other]) {
			t.Fatal("changed unrelated entity payload or timestamp")
		}
		if !reflect.DeepEqual(got[first], initial[first][1:]) {
			t.Fatalf("unexpected records left at origin %#v", got[first])
		}
		if life == 0 {
			if len(got) != 2 || len(got[dest]) != 0 {
				t.Fatalf("expired record retained in %v", got)
			}
			return
		}
		if len(got) != 3 || len(got[dest]) != 1 {
			t.Fatalf("unexpected destination rows %#v", got)
		}
		tag := got[dest][0]
		for key, value := range map[string]any{"id": row["id"], "UUID": words, "Owner": owner, "LeftOwner": int8(1), "HasBeenShot": int8(1), "Life": life, "LifeTime": int32(19), "ShotAtAngle": int8(1), "Silent": int8(1), "Motion": vec(.5, 0, 0), "Pos": vec(x, 4, 2.5), "FireworksItem": stack} {
			if !reflect.DeepEqual(tag[key], value) {
				t.Fatalf("saved %s = %#v, want %#v", key, tag[key], value)
			}
		}
	}
	s, e := load()
	if e == nil || e.RocketLife != 17 || e.AttachedTo != 0 || e.Fuse != 19 {
		t.Fatal("rocket missing or wrong age")
	}
	s.parkNativeRootsOwned()
	s.arrowTickStep()
	if !e.awaitingColumn || !e.Dormant || e.RocketLife != 17 || e.TicksLived != 0 || e.X != 15.75 {
		t.Fatal("rocket ticked before column admission")
	}
	d := s.dims[dimOverworld]
	s.activateNativeWindowOwned(d, [][2]int{{1, 0}})
	s.arrowTickStep()
	if e.RocketLife != 17 || !e.Dormant {
		t.Fatal("neighbor admitted the rocket")
	}
	s.activateNativeWindowOwned(d, [][2]int{{0, 0}})
	if e.Dormant || e.hasBaseMetadataChange() || e.rocketAngleDirty || len(e.dataSync) != 0 {
		t.Fatal("rocket arrived with stale tracker state")
	}
	before := s.captureEntityRegionsOwned(d)
	s.arrowTickStep()
	if before[first][0]["Life"] != int32(17) || !reflect.DeepEqual(before[first][0]["Pos"], row["Pos"]) {
		t.Fatal("snapshot followed live rocket")
	}
	persist(s, 18, 16.25)
	s, e = load()
	if e == nil || e.RocketLife != 18 || e.X != 16.25 {
		t.Fatal("lost moving rocket after restart")
	}
	s.arrowTickStep()
	if e.RocketLife != 19 || s.entityByUUID(id) == nil {
		t.Fatal("expired at the inclusive lifetime")
	}
	persist(s, 19, 16.75)
	s.arrowTickStep()
	if s.entityByUUID(id) != nil {
		t.Fatal("survived past lifetime")
	}
	persist(s, 0, 0)
	if _, e = load(); e != nil {
		t.Fatal("rocket returned after expiry")
	}
}
