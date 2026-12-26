package server

import (
	"fmt"
	"testing"
)

// Pairing a second viewer does not clear an edit that the current
// viewer has yet to receive. A reset still needs a typed value.
func TestVehicleNameSnapshots(t *testing.T) {
	s := nativeSaveTestServer(t)
	s.SetFrozen(true)
	for _, kind := range []string{"oak_boat", "bamboo_chest_raft", "minecart", "command_block_minecart"} {
		e := s.entities.Spawn(&Entity{Type: mustEntityType(kind), Dim: dimOverworld})
		fields := entitySaveMap(e, s.gameTime(), s.entities).m
		fields["CustomName"] = "Sky"
		fields["CustomNameVisible"] = int8(1)
		fields["Silent"] = int8(1)
		fields["NoGravity"] = int8(1)
		s.applyVehicleCommand(e, fields)
		check := func(dirty bool, want string) {
			t.Helper()
			if got := fmt.Sprintf("%x", withEntityBaseMetadata(nil, e, dirty)); got != want {
				t.Fatalf("%s dirty %v got %s want %s", kind, dirty, got, want)
			}
		}
		const all = "020601080003536b79030801040801050801ff"
		check(false, all)
		check(false, all)
		check(true, all)
		check(true, "")
		s.applyVehicleCommand(e, fields)
		if e.hasBaseMetadataChange() {
			t.Fatal("unchanged edit", kind)
		}
		delete(fields, "CustomName")
		delete(fields, "CustomNameVisible")
		s.applyVehicleCommand(e, fields)
		check(false, "040801050801ff")
		check(true, "020600030800ff")
		check(true, "")
		if e.hasBaseMetadataChange() {
			t.Fatal("dirty after delivery", kind)
		}
	}
}
