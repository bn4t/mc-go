package server

import (
	"slices"
	"testing"

	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

func TestBeaconPaymentMenuOwnership(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	a := placeSession(t, s, "PowerA", .5, 4, .5)
	b := placeSession(t, s, "PowerB", 3.5, 4, .5)
	// placeSession tracks each test client under ID zero.
	a.id = 1
	s.track(a)
	pos := world.Pos{X: 2, Y: 4}
	base := containerPlace(t, s, "beacon", pos)
	be := a.dimension().beacons[pos]
	be.levels = 4
	s.openContainer(a, pos)
	paid := ItemStack{ID: world.ItemIDs["diamond"], Count: 1}
	a.window.container.slots[0] = paid
	s.openContainer(b, pos)
	if !base.slots[0].Empty() || !b.window.container.slots[0].Empty() {
		t.Fatal("opening another window exposed the payment")
	}
	b.window.container.slots[0] = ItemStack{ID: world.ItemIDs["iron_ingot"], Count: 1}
	var selectPower protocol.Buffer
	selectPower.Bool(true)
	speed, _ := MobEffectID("speed")
	selectPower.VarInt(speed)
	selectPower.Bool(false)
	s.handleSetBeacon(b, protocol.Packet{ID: IDPlaySetBeaconSB, Data: selectPower.Bytes()})
	if !b.window.container.slots[0].Empty() || a.window.container.slots[0] != paid || !base.slots[0].Empty() {
		t.Fatal("wrong viewer paid")
	}
	if be.primary != "speed" || be.secondary != "" {
		t.Fatalf("selected powers %q %q", be.primary, be.secondary)
	}
	for _, viewer := range []*Session{a, b} {
		if view := viewer.window.beaconProperties; view == nil || *view != [3]int32{4, speed + 1, 0} {
			t.Fatalf("viewer snapshot %v", view)
		}
	}
	if a.window.beaconProperties == b.window.beaconProperties {
		t.Fatal("shared viewer snapshots")
	}
	s.menuRemoved(b, b.window, false)
	if a.window.container.slots[0] != paid {
		t.Fatal("closing another window lost the payment")
	}
}

func TestBeaconAllowedPairs(t *testing.T) {
	// Cover all registry effects, including those not on the beacon screen.
	effects := []string{""}
	for i := int32(0); ; i++ {
		name, ok := MobEffectName(i)
		if !ok {
			break
		}
		effects = append(effects, name)
	}
	if len(effects) != len(mobEffectIDs)+1 {
		t.Fatalf("missing registry %v", effects)
	}
	choices := []string{"", "speed", "haste", "resistance", "jump_boost", "strength"}
	for level, size := range []int{1, 3, 5, 6, 6} {
		pairs := 0
		for _, a := range effects {
			for _, b := range effects {
				allowed := slices.Contains(choices[:size], a) && (b == "" || level == 4 && (b == a || b == "regeneration"))
				if got := validateBeaconEffects(a, b, level); got != allowed {
					t.Fatalf("level %d primary %s secondary %s valid %t", level, a, b, got)
				}
				if allowed {
					pairs++
				}
			}
		}
		if want := [...]int{1, 3, 5, 6, 17}[level]; pairs != want {
			t.Fatalf("level %d accepted %d pairs want %d", level, pairs, want)
		}
	}
}
