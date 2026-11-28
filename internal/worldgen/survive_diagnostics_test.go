package worldgen

import (
	"testing"

	"mc-go/internal/world"
)

func TestSurvivalDiagnosticsAreGeneratorScoped(t *testing.T) {
	first, second := &Generator{}, &Generator{}
	chunk := newProto(0, 0, 0, 16)
	region := first.NewRegion(chunk, map[[2]int32]*ProtoChunk{{0, 0}: chunk})
	chest := blockNamed("chest")
	getter := FuncGetter{Get: func(int32, int32, int32) world.Block { return world.Air }}

	// A live placement must not mark an unrelated generation run.
	if !CanSurvive(getter, chest, BlockPos{}) {
		t.Fatal("live chest survival changed")
	}
	if got := first.UnsupportedSurvive(); len(got) != 0 {
		t.Fatalf("live check leaked into generator: %v", got)
	}
	// An unsupported class seen by this region must still be reported,
	// without leaking into another generator or through a mutable snapshot.
	if !canSurvive(region, chest, BlockPos{}) {
		t.Fatal("unsupported survival fallback changed")
	}
	got := first.UnsupportedSurvive()
	if len(got) != 1 || !got["ChestBlock"] {
		t.Fatalf("region did not report its unsupported class: %v", got)
	}
	if got := second.UnsupportedSurvive(); len(got) != 0 {
		t.Fatalf("diagnostics leaked into another generator: %v", got)
	}
	delete(got, "ChestBlock")
	if !first.UnsupportedSurvive()["ChestBlock"] {
		t.Fatal("diagnostic snapshot changed generator state")
	}
}
