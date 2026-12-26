package server

import (
	"bytes"
	"slices"
	"testing"
)

func TestRocketFlightFields(t *testing.T) {
	s := simulationTestServer(t)
	t.Cleanup(s.Stop)
	d := s.dims[dimOverworld]
	rocket, ok := s.summonMobRaw(d, "firework_rocket", .5, 162, .5, false, false)
	if !ok {
		t.Fatal("no rocket")
	}
	owner := []int32{1, 2, 3, 4}
	s.applyEntitySave(rocket, map[string]any{"Owner": owner, "Life": int32(6), "LifeTime": int32(8), "ShotAtAngle": int8(1), "Silent": int8(1)})
	save := func() map[string]any { return entitySaveMap(rocket, 0, s.entities).m }
	initial := save()
	item, _ := initial["FireworksItem"].(map[string]any)
	got, _ := initial["Owner"].([]int32)
	if item["id"] != "minecraft:firework_rocket" || item["count"] != int32(1) || !slices.Equal(got, owner) || initial["LeftOwner"] != nil || initial["HasBeenShot"] != int8(0) || initial["ShotAtAngle"] != int8(1) {
		t.Fatalf("initial rocket %v", initial)
	}
	// Mutating the returned fields must leave live projectile credit intact.
	got[0] = 99
	s.mobSyncFlush(rocket)
	if rocket.rocketAngleDirty || rocket.hasBaseMetadataChange() {
		t.Fatal("uncleared pairing fields")
	}
	for want := int32(7); want <= 8; want++ {
		s.fireworkTick(rocket)
		live, found := s.entities.GetPtr(rocket.ID)
		tag := save()
		words, _ := tag["Owner"].([]int32)
		if !found || live != rocket || tag["Life"] != want || tag["LifeTime"] != int32(8) || tag["LeftOwner"] != int8(1) || tag["HasBeenShot"] != int8(1) || !slices.Equal(words, owner) {
			t.Fatalf("life %d got %v, present %t", want, tag, found)
		}
	}
	s.fireworkTick(rocket)
	if _, ok := s.entities.GetPtr(rocket.ID); ok {
		t.Fatal("survived life > lifetime")
	}
}

func TestRocketEditTracker(t *testing.T) {
	s := simulationTestServer(t)
	t.Cleanup(s.Stop)
	e := s.entities.Spawn(&Entity{Type: mustEntityType("firework_rocket"), Dim: dimOverworld, X: .5, Y: 162, Z: .5})
	tag := map[string]any{"LifeTime": int32(119), "Silent": int8(1), "ShotAtAngle": int8(1)}
	s.applyEntitySave(e, tag)
	s.mobSyncFlush(e)
	// An item reload while the angle remains true sends only slot 8.
	tag["Life"] = int32(10)
	s.applyEntitySave(e, tag)
	plain := []byte{8, 7, 1, 0xf8, 9, 0, 0, 0xff}
	if !bytes.Equal(e.dataSync, plain) {
		t.Fatalf("unchanged angle %x", e.dataSync)
	}
	// Reset followed by a second edit before the tracker pass. The
	// initial dirty angle and sound flag both belong to this update.
	delete(tag, "ShotAtAngle")
	delete(tag, "Silent")
	s.applyEntitySave(e, tag)
	tag["LifeTime"] = int32(120)
	s.applyEntitySave(e, tag)
	got := withEntityBaseMetadata(e.dataSync, e, true)
	want := []byte{4, 8, 0, 8, 7, 1, 0xf8, 9, 0, 0, 10, 8, 0, 0xff}
	if !bytes.Equal(got, want) || e.Fuse != 120 {
		t.Fatalf("reset update %x fuse %d", got, e.Fuse)
	}
	s.mobSyncFlush(e)
	if e.rocketAngleDirty || len(e.dataSync) != 0 || e.hasBaseMetadataChange() {
		t.Fatal("dirty angle survived flush")
	}
}
