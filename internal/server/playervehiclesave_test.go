package server

import (
	"maps"
	"slices"
	"testing"

	"mc-go/internal/nbt"
)

func TestNativeBoatDuplicateRecoveryRequiresAllCopiesCold(t *testing.T) {
	s := &Server{WorldDir: t.TempDir(), entities: NewManager()}
	dim := &dimension{name: dimOverworld}
	state := s.newNativeEntityRegionStateOwned(dim.name)
	uuid := offlineUUID("DuplicateNativeBoat")
	kind := mustEntityType("oak_boat")
	first := s.entities.Spawn(&Entity{Type: kind, Dim: dim.name, UUID: uuid, X: 96.5})
	second := s.entities.Spawn(&Entity{Type: kind, Dim: dim.name, UUID: uuid, X: 528.5})
	state.boatRoots.add(uuid, [2]int32{6, 0})
	state.boatRoots.add(uuid, [2]int32{33, 0})
	ids, ok := s.coldNativeBoatDuplicates(dim, "oak_boat", uuid)
	slices.Sort(ids)
	if !ok || !slices.Equal(ids, []int32{first.ID, second.ID}) {
		t.Fatalf("both cold copies: ids %v, replaceable %t", ids, ok)
	}
	s.forcedChunks = forcedChunkSet{dim.name: {chunkLong(33, 0): true}}
	if ids, ok := s.coldNativeBoatDuplicates(dim, "oak_boat", uuid); ok || len(ids) != 0 {
		t.Fatalf("one force-loaded copy: ids %v, replaceable %t", ids, ok)
	}
	s.forcedChunks = nil
	second.X = 100.5
	if ids, ok := s.coldNativeBoatDuplicates(dim, "oak_boat", uuid); ok || len(ids) != 0 {
		t.Fatalf("two live copies and one owned record in the slot: ids %v, replaceable %t", ids, ok)
	}
	delete(state.boatRoots[uuid], [2]int32{33, 0})
	state.boatRoots.add(uuid, [2]int32{6, 0})
	ids, ok = s.coldNativeBoatDuplicates(dim, "oak_boat", uuid)
	slices.Sort(ids)
	if !ok || !slices.Equal(ids, []int32{first.ID, second.ID}) {
		t.Fatalf("two cold copies in one slot: ids %v, replaceable %t", ids, ok)
	}
}

func TestNativeBoatRootCountsTrackRegionWriteVersions(t *testing.T) {
	s := &Server{WorldDir: t.TempDir()}
	state := s.newNativeEntityRegionStateOwned(dimOverworld)
	uuid := offlineUUID("NativeBoatWriteVersions")
	first, second, third := [2]int32{6, 0}, [2]int32{7, 0}, [2]int32{8, 0}
	state.boatRoots[uuid] = map[[2]int32]int{first: 2, second: 1}
	next := map[[2]int32]int{first: 1, third: 2}
	receipts := map[string]nativeEntityOwnership{dimOverworld: {
		generation: state.generation,
		boatRoots:  nativeBoatRootPositions{uuid: maps.Clone(next)},
	}}
	s.beginNativeEntityWritesOwned(receipts)
	s.beginNativeEntityWritesOwned(receipts)
	want := map[[2]int32]int{first: 2, second: 1, third: 2}
	if !maps.Equal(state.boatRoots[uuid], want) {
		t.Fatalf("pending write counts %v, want %v", state.boatRoots[uuid], want)
	}
	s.completeNativeEntityWritesOwned(receipts)
	if !maps.Equal(state.boatRoots[uuid], next) {
		t.Fatalf("completed write counts %v, want %v", state.boatRoots[uuid], next)
	}
}

func TestNativeBoatPassengerListMatches(t *testing.T) {
	rider := offlineUUID("LegacyBoatRider")
	inline := map[string]any{"id": "minecraft:player", "UUID": uuidIntArray(rider)}
	list := func(items ...any) nbt.List {
		return nbt.List{Elem: nbt.TagCompound, Items: items}
	}
	foreign := map[string]any{"id": "minecraft:player", "UUID": uuidIntArray(offlineUUID("OtherRider"))}
	mob := map[string]any{"id": "minecraft:pig", "UUID": uuidIntArray(rider)}
	for _, tc := range []struct {
		name       string
		passengers any
		want       bool
	}{
		{"absent", nil, true},
		{"empty", list(), true},
		{"same player", list(inline), true},
		{"foreign player", list(foreign), false},
		{"other entity", list(mob), false},
		{"multiple passengers", list(inline, mob), false},
		{"malformed value", inline, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := map[string]any{}
			if tc.passengers != nil {
				root["Passengers"] = tc.passengers
			}
			if got := nativeBoatPassengerListMatches(root, rider); got != tc.want {
				t.Errorf("passenger list eligibility = %v, want %v", got, tc.want)
			}
		})
	}
}
