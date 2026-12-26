package server

import (
	"math"
	"reflect"
	"testing"

	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

func TestStorageComponentRoundTrip(t *testing.T) {
	lockFields := map[string]any{"items": "minecraft:stone", "count": int32(2)}
	lock, err := newItemCustomData(lockFields)
	if err != nil {
		t.Fatal(err)
	}
	for _, seed := range []int64{0, 42, -7, math.MaxInt64, math.MinInt64} {
		it := ItemStack{ID: world.ItemIDs["barrel"], Count: 1, ContainerLock: lock, LootTable: "demo:rare", LootSeed: seed}
		plain := it
		plain.ContainerLock = ""
		if it.Stackable(plain) || samePickItem(it, plain) {
			t.Fatal("ignored lock predicate")
		}
		var b protocol.Buffer
		writeSlot(&b, it)
		r := protocol.NewPacketReader(b.Bytes())
		got, err := readCanonicalSlot(r, 0)
		if err != nil || r.Remaining() != 0 || !menuRemoteStackEqual(got, it) {
			t.Fatalf("seed %d wire %x lost storage components, %v", seed, b.Bytes(), err)
		}
		tag := itemNBT(it)
		comps := tag["components"].(map[string]any)
		if !reflect.DeepEqual(comps["minecraft:lock"], lockFields) {
			t.Fatal("saved lock", comps)
		}
		pending := comps["minecraft:container_loot"].(map[string]any)
		if value, present := pending["seed"]; present != (seed != 0) || present && value != seed {
			t.Fatalf("seed %d got %v", seed, pending)
		}
		if restored := itemFromNBT(tag); !menuRemoteStackEqual(it, restored) {
			t.Fatalf("seed %d after save %v", seed, itemNBT(restored))
		}
	}
}
