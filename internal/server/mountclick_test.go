package server

import (
	"encoding/hex"
	"testing"

	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

func packMenuFixture(t *testing.T, kind string, columns int) (*Server, *Session, *openWindow) {
	t.Helper()
	s := simulationTestServer(t)
	sess := entityViewer(t, s, ProtocolVersion, "PackViewer")
	e := s.entities.Spawn(&Entity{Type: mustEntityType(kind), Dim: dimOverworld, Living: true, Health: 20, Tamed: true, HasChest: columns != 0, MountInv: make([]ItemStack, columns*3)})
	w := &openWindow{id: 1, mount: e, mountSlots: 2 + 3*columns, dim: sess.dimension()}
	sess.window = w
	sess.windowState = 1
	return s, sess, w
}

// Two real 26.2 packets from a chested donkey. The hotbar is at the
// far end of this menu. A correct prediction must consume no revision.
func TestStockPackTransfers(t *testing.T) {
	s, sess, w := packMenuFixture(t, "donkey", 5)
	emerald := ItemStack{ID: world.ItemIDs["emerald"], Count: 3}
	w.mount.MountInv[0] = ItemStack{ID: world.ItemIDs["diamond"], Count: 1}
	w.mount.MountInv[1] = ItemStack{ID: world.ItemIDs["stick"], Count: 2}
	w.mount.MountInv[2] = emerald
	w.mount.MountInv[14] = ItemStack{ID: world.ItemIDs["gold_ingot"], Count: 4}
	for i, raw := range []string{
		"010100040001020004000034019f0703000000",
		"010100340001020004019f0703000000340000",
	} {
		b, err := hex.DecodeString(raw)
		if err != nil {
			t.Fatal(err)
		}
		s.handleClickContainer(sess, protocol.Packet{ID: IDPlayClickContainerSB, Data: b})
		from, to := 4, 52
		if i == 1 {
			from, to = to, from
		}
		if !sess.menuStack(from).Empty() || sess.menuStack(to) != emerald || !sess.carriedBuffer().Empty() || !w.mount.SaddleItem.Empty() || !w.mount.BodyItem.Empty() || len(w.mount.EquipDelta) != 0 {
			t.Fatalf("transfer %d corrupted held or stored items", i)
		}
		if len(sess.sendCh) != 0 || sess.windowState != 1 {
			t.Fatalf("transfer %d caused %d corrections at revision %d", i, len(sess.sendCh), sess.windowState)
		}
	}
}

func TestMountEquipmentLimits(t *testing.T) {
	_, sess, w := packMenuFixture(t, "llama", 1)
	carpet := ItemStack{ID: world.ItemIDs["green_carpet"], Count: 3}
	moss := ItemStack{ID: world.ItemIDs["moss_carpet"], Count: 1}
	if gestureSlotMayPlace(sess, w, 0, carpet) || gestureSlotMayPlace(sess, w, 1, moss) || !gestureSlotMayPlace(sess, w, 1, carpet) || gestureSlotMax(w, 1, carpet) != 1 || gestureSlotMax(w, 2, carpet) != 64 {
		t.Fatal("llama placement filters or limits")
	}
	sess.setMenuStack(32, carpet)
	quickMoveMountSlot(sess, w, 32)
	if sess.menuStack(1) != carpet.withCount(1) || sess.menuStack(2) != carpet.withCount(2) || !sess.menuStack(32).Empty() {
		t.Fatal("stackable decor did not split between body and cargo")
	}
	for _, tc := range []struct {
		kind               string
		saddle, horse, sea bool
	}{
		{"donkey", true, false, false}, {"camel_husk", true, false, false}, {"skeleton_horse", true, false, false},
		{"horse", true, true, false}, {"zombie_horse", true, true, false}, {"llama", false, false, false}, {"trader_llama", false, false, false},
		{"nautilus", true, false, true}, {"zombie_nautilus", true, false, true},
	} {
		e := &Entity{Type: mustEntityType(tc.kind), Tamed: true, tamed: true}
		if mountMayPlace(e, 0, ItemStack{ID: world.ItemIDs["saddle"], Count: 1}) != tc.saddle ||
			mountMayPlace(e, 1, ItemStack{ID: world.ItemIDs["iron_horse_armor"], Count: 1}) != tc.horse ||
			mountMayPlace(e, 1, ItemStack{ID: world.ItemIDs["iron_nautilus_armor"], Count: 1}) != tc.sea {
			t.Fatalf("%s equipment filters", tc.kind)
		}
	}
}

func TestCustomMountEquipmentSlots(t *testing.T) {
	saddle := ItemStack{ID: world.ItemIDs["stone"], Count: 1, Equippable: equipmentSpec{Slot: "saddle"}.patch()}
	body := saddle
	body.Equippable = equipmentSpec{Slot: "body"}.patch()
	for _, tc := range []struct {
		kind                   string
		youngSaddle, youngBody bool
	}{
		{"horse", true, true}, {"skeleton_horse", true, true}, {"zombie_horse", true, true},
		{"llama", true, true}, {"trader_llama", true, true}, {"donkey", false, true},
		{"mule", false, true}, {"camel", false, true}, {"nautilus", false, false},
	} {
		e := &Entity{Type: mustEntityType(tc.kind), Tamed: true, tamed: true, Baby: true, SaddleItem: saddle}
		if mountMayPlace(e, 0, saddle) != tc.youngSaddle || mountMayPlace(e, 1, body) != tc.youngBody {
			t.Errorf("%s young equipment slots", tc.kind)
		}
		e.Baby = false
		if !e.hasValidSaddle() || !mountMayPlace(e, 0, saddle) || !mountMayPlace(e, 1, body) || mountMayPlace(e, 0, body) || mountMayPlace(e, 1, saddle) {
			t.Errorf("%s equipment override", tc.kind)
		}
		e.SaddleItem.Equippable = equipmentSpec{Slot: "saddle", Entities: []string{}}.patch()
		if e.hasValidSaddle() || mountMayPlace(e, 0, e.SaddleItem) {
			t.Errorf("%s accepted empty entity set", tc.kind)
		}
	}
}

func TestMountFullAndPartialTransfer(t *testing.T) {
	s, sess, w := packMenuFixture(t, "donkey", 5)
	full := ItemStack{ID: world.ItemIDs["stone"], Count: 64}
	for i := 2; i < w.menuSize(); i++ {
		sess.setMenuStack(i, full)
	}
	emerald := ItemStack{ID: world.ItemIDs["emerald"], Count: 5}
	sess.setMenuStack(52, emerald)
	sess.windowState = 32767
	click := func(state int32) { s.handleMountClick(sess, w, state, 52, 0, 1, &containerClickPrediction{}) }
	click(32767)
	if sess.menuStack(52) != emerald || sess.windowState != 32767 || len(sess.sendCh) != 0 {
		t.Fatal("no room should change nothing")
	}
	sess.setMenuStack(3, emerald.withCount(62))
	click(32767)
	if sess.menuStack(52) != emerald.withCount(3) || sess.menuStack(3) != emerald.withCount(64) || sess.windowState != 1 || len(sess.sendCh) != 2 {
		t.Fatal("partial merge or revision wrap")
	}
	sess.setMenuStack(19, ItemStack{})
	click(5)
	if !sess.menuStack(52).Empty() || sess.menuStack(19) != emerald.withCount(3) || sess.windowState != 2 || len(sess.sendCh) != 3 {
		t.Fatal("stale fallback should reconcile once after transfer")
	}
	if !w.mount.SaddleItem.Empty() || !w.mount.BodyItem.Empty() {
		t.Fatal("full chest wrote equipment")
	}
}
