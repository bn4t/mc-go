package server

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

func TestConfigurationItemTagsStartupBodies(t *testing.T) {
	s, _ := randSim(t)
	s.WorldDir = t.TempDir()
	if err := s.loadConfigurationItemTags(); err != nil || s.configTagBodies != nil {
		t.Fatalf("without a pack: cached bodies=%d err=%v", len(s.configTagBodies), err)
	}
	block, ok := world.BlockState("beacon")
	if !ok {
		t.Fatal("missing beacon block state")
	}
	beacon := s.ensureContainer(s.dims[dimOverworld], world.Pos{Y: 5}, block)
	stone := ItemStack{ID: world.ItemIDs["stone"], Count: 1}
	iron := ItemStack{ID: world.ItemIDs["iron_ingot"], Count: 1}
	if beacon.spec.accepts(beaconPayment, stone) || !beacon.spec.accepts(beaconPayment, iron) {
		t.Fatal("incorrect default beacon payments")
	}

	pack := filepath.Join(s.WorldDir, "datapacks", "pin")
	tagPath := filepath.Join(pack, "data", "pin", "tags", "item", "items.json")
	if err := os.MkdirAll(filepath.Dir(tagPath), 0755); err != nil {
		t.Fatal(err)
	}
	packMeta := []byte(`{"pack":{"description":"pin","min_format":107,"max_format":107}}`)
	if err := os.WriteFile(filepath.Join(pack, "pack.mcmeta"), packMeta, 0644); err != nil {
		t.Fatal(err)
	}
	tag := []byte(`{"values":["#minecraft:coals","minecraft:diamond","minecraft:iron_ingot"]}`)
	if err := os.WriteFile(tagPath, tag, 0644); err != nil {
		t.Fatal(err)
	}
	beaconPath := filepath.Join(pack, "data", "minecraft", "tags", "item", "beacon_payment_items.json")
	if err := os.MkdirAll(filepath.Dir(beaconPath), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(beaconPath, []byte(`{"replace":true,"values":["minecraft:stone"]}`), 0644); err != nil {
		t.Fatal(err)
	}

	captures := make(map[int32][]byte)
	for _, version := range SupportedVersions() {
		cfg, err := javaConfigFor(version.Protocol)
		if err != nil {
			t.Fatal(err)
		}
		captures[version.Protocol] = bytes.Clone(cfg.tags)
	}
	if err := s.LoadWorld(); err != nil {
		t.Fatal(err)
	}
	if !beacon.spec.accepts(beaconPayment, stone) || beacon.spec.accepts(beaconPayment, iron) {
		t.Fatal("existing beacon did not update to the canonical startup payment tag")
	}
	lock := s.decodeContainerLock(map[string]any{"items": "#beacon_payment_items"})
	if !lock.matches(s, stone) || lock.matches(s, iron) {
		t.Fatal("lock did not use the configured item tag")
	}
	defaultSpec := containerSpecs["beacon"]
	if defaultSpec.accepts(beaconPayment, stone) || !defaultSpec.accepts(beaconPayment, iron) {
		t.Fatal("world-specific payment tag modified the global beacon defaults")
	}
	if err := os.Remove(tagPath); err != nil {
		t.Fatal(err)
	}
	if err := s.LoadWorld(); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		number int32
		ids    []int32
	}{
		{775, []int32{897, 898, 899, 905}},
		{776, []int32{924, 925, 926, 932}},
	} {
		cfg, err := javaConfigFor(tc.number)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(cfg.tags, captures[tc.number]) {
			t.Fatalf("protocol %d modified the process-wide capture", tc.number)
		}
		domain := builtinDomain(tc.number, itemTagRegistry)
		before, err := readCapturedItemTags(cfg.tags, domain)
		if err != nil {
			t.Fatal(err)
		}
		body := s.configTagBodies[tc.number]
		after, err := readCapturedItemTags(body, domain)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(body[:after.start], cfg.tags[:before.start]) ||
			!bytes.Equal(body[after.end:], cfg.tags[before.end:]) {
			t.Fatalf("protocol %d changed non-item groups", tc.number)
		}
		// The new tag follows the captured item tags. Verify its raw IDs
		// independently of the runtime item-name to ID projection.
		var wire protocol.Buffer
		wire.String("pin:items")
		wire.VarInt(int32(len(tc.ids)))
		for _, id := range tc.ids {
			wire.VarInt(id)
		}
		if tail := body[after.start:after.end]; !bytes.HasSuffix(tail, wire.Bytes()) {
			t.Errorf("protocol %d item group lacks pin:items with IDs %v", tc.number, tc.ids)
		}
		if !slices.Equal(after.order, append(before.order, "pin:items")) {
			t.Errorf("protocol %d changed capture's item tag order", tc.number)
		}
	}
}
