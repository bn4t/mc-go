package server

import (
	"crypto/sha256"
	"fmt"
	"math"
	"testing"

	"mc-go/internal/worldgen"
)

func cartographerWorld(t *testing.T) (*Server, *dimension, *Entity) {
	t.Helper()
	s := New("unused")
	t.Cleanup(s.Stop)
	s.WorldSeed = 12345
	s.GenerateStructures = true
	d := s.dims[dimOverworld]
	g, err := worldgen.NewGenerator(worldgen.Vanilla(), "overworld", "overworld", s.WorldSeed)
	if err != nil {
		t.Fatal(err)
	}
	g.RS.SetLevelBounds(-64, 384)
	g.Structures = true
	d.terrain = &terrainSource{g: g}
	profession, _ := VillagerProfessionID("cartographer")
	e := &Entity{Type: mustEntityType("villager"), Dim: dimOverworld, VillagerProfID: profession, X: 10.5, Y: 240, Z: .5}
	return s, d, e
}

// Each digest includes the whole vanilla merchant_offers body, including
// the window ID, map component order, any ordinary recipe and the footer.
func TestCartographerExplorerOffers(t *testing.T) {
	s, d, e := cartographerWorld(t)
	sess := menuProjectionSession(t, s, 776, "MapOffers")
	for i, tc := range []struct {
		level   int32
		seed    int32
		variant string
		tail    int32
		hash    string
	}{
		{2, 123, "plains", 92720, "9b10720b38fa8b92f6214951fabca6f67ebcb9b93fce69ea9ed914baaa514a86"},
		{3, 123, "plains", 504918, "0cc6c536fa3443959fdeabb301fe795de6823ce7ba96836f088dafd3a1b03829"},
		{5, 123, "plains", 504918, "c8761cd7a9db4863ead47191ccbab5707046b8764ae31e34c1ab7a53378b3c79"},
		{2, 1, "swamp", 192146, "c85f338f5b1c89efe1250e70e43d54fb84779dfdfb352c422e497a0b897029a8"},
		{2, 3, "savanna", 340934, "6ca05dec71239267023e4e0e5616b04729df11f86ed0c8fc5c477a8ebc3cd6e8"},
		{2, 7, "taiga", 738908, "34be9b92c21ba27555473db368e0b04efbea69c6eb0b8b0e3c8ed03354150bfd"},
		{2, 123, "plains", 92720, "9022cda82f2b655691d0c611fa666bf5c834fc99cb86c45f5973222034e58da0"},
		{3, 123, "plains", 504918, "0e36fee60fbce71bc2f93253ad550b089051b21c54ea654a41a3caab65195d9f"},
		{5, 123, "plains", 504918, "599ff23be02deddcb1777d256805ad4077cd1db3810b96d4f724e9ca0cf85c9b"},
	} {
		e.VillagerLevel = tc.level
		e.VillagerTypeID, _ = VillagerTypeID(tc.variant)
		s.randomSequences = randomSequenceState{defaults: randomSequenceSeed{salt: tc.seed, omitID: true, omitWorldSeed: true}}
		offers, ok := s.generateMerchantOffers(e, "villager")
		if !ok || len(offers) != 2 {
			t.Fatalf("%d: got %d offers (supported=%t)", i, len(offers), ok)
		}
		e.Offers = offers
		s.sendMerchantOffers(sess, &openWindow{id: int32(i + 1)}, e)
		if len(sess.sendCh) != 1 {
			t.Fatalf("%d: emitted %d offer packets", i, len(sess.sendCh))
		}
		body := materializeOutboundPacket(t, sess, <-sess.sendCh).data
		if got := fmt.Sprintf("%x", sha256.Sum256(body)); got != tc.hash {
			t.Errorf("%d: %s want %s, body %x", i, got, tc.hash, body)
		}
		seq := fmt.Sprintf("minecraft:trade_set/cartographer/level_%d", tc.level)
		if got := s.drawRandomSequence(seq, 1000000); got != tc.tail {
			t.Errorf("%d: next roll %d want %d", i, got, tc.tail)
		}
	}
	save := s.maps.captureNativeSave()
	if len(d.terrain.mapTargets) != 14 || len(save.records) != 14 || save.next != 14 {
		t.Fatalf("targets=%d maps=%d next=%d", len(d.terrain.mapTargets), len(save.records), save.next)
	}
	for id := range int32(14) {
		md := save.records[id]
		if md.dimension != dimOverworld || md.scale != 2 || md.locked || !md.tracking || !md.unlimited {
			t.Fatalf("invalid map %d", id)
		}
	}
}

func TestCartographerMapAllocationFailure(t *testing.T) {
	s, d, e := cartographerWorld(t)
	e.VillagerLevel = 3
	e.VillagerTypeID, _ = VillagerTypeID("plains")
	s.randomSequences = randomSequenceState{defaults: randomSequenceSeed{salt: 123, omitID: true, omitWorldSeed: true}}
	s.maps.next = math.MaxInt32 - 1
	// This draw needs room for both the monument and the trial chambers.
	if offers, ok := s.generateMerchantOffers(e, "villager"); ok || len(offers) != 0 {
		t.Fatalf("partial publication: %t, %d offers", ok, len(offers))
	}
	if len(s.maps.dirty) != 0 || len(s.maps.data) != 0 || s.maps.next != math.MaxInt32-1 || len(d.terrain.mapTargets) != 0 || s.randomSequences.revision != 0 || len(s.randomSequences.streams) != 0 {
		t.Fatal("failed allocation consumed state")
	}
	d.w.ForEachReferencedStructure(func(x, z int32, id string) { t.Errorf("failed allocation referenced %s at %d,%d", id, x, z) })
	s.maps.next = 37
	offers, ok := s.generateMerchantOffers(e, "villager")
	if !ok || len(offers) != 2 || offers[0].sell.MapID != 38 || offers[1].sell.MapID != 39 || s.maps.next != 39 {
		t.Fatalf("wrong IDs after failure, next=%d", s.maps.next)
	}
}
