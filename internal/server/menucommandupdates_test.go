package server

import (
	"testing"

	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

func TestMenuCommandQueueViewersAndOriginalValue(t *testing.T) {
	s := &Server{}
	d, other := &dimension{}, &dimension{}
	pos := world.Pos{X: 7, Y: 10, Z: 2}
	windows := []*openWindow{{dim: d, pos: pos, chest: &chestData{}}, {dim: d, pos: pos, chest: &chestData{}}, {dim: other, pos: pos, chest: &chestData{}}, {dim: d, pos: world.Pos{}, chest: &chestData{}}, nil}
	for i, w := range windows {
		s.sessions.Store(i, &Session{window: w})
	}
	first := ItemStack{ID: 1, Count: 2}
	s.queueMenuCommandSlot(d, pos, 0, first, 0)
	s.queueMenuCommandSlot(d, pos, 0, ItemStack{ID: 1, Count: 3}, 0)
	for i, w := range windows {
		if w == nil {
			continue
		}
		if i < 2 {
			if w.commandUpdates == nil || w.commandUpdates.slots[0] != first {
				t.Errorf("viewer%d lost prewrite value", i)
			}
		} else if w.commandUpdates != nil {
			t.Errorf("unrelated viewer%d queued", i)
		}
	}
}

func TestMenuRemoteStackEqualityIgnoresBundleSelection(t *testing.T) {
	a := ItemStack{ID: 1, Count: 1, Bundle: `[{"id":1,"count":2}]`, BundleSelected: 0}
	b := a
	b.BundleSelected = 1
	if !menuRemoteStackEqual(a, b) {
		t.Fatal("selection alone changed remote contents")
	}
	b.Count = 2
	if menuRemoteStackEqual(a, b) {
		t.Fatal("count mutation suppressed")
	}
	b.Count = 1
	b.Bundle = `[]`
	if menuRemoteStackEqual(a, b) {
		t.Fatal("bundle content mutation suppressed")
	}
}

func TestMenuPassiveSlotRevisions(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	sess := placeSession(t, s, "PassiveMenu", 2.5, 70, 3.5)
	w := &openWindow{id: 6, kind: menuGeneric9x3, dim: &dimension{}, chest: &chestData{}}
	sess.window = w
	sess.windowState = 32767
	carried := ItemStack{ID: world.ItemIDs["dirt"], Count: 3}
	s.setCarriedLocked(sess, carried)
	for _, slot := range []int{13, 7, 2} {
		s.queueMenuCommandSlot(w.dim, w.pos, slot, ItemStack{}, 0)
		if slot != 7 {
			w.chest.slots[slot] = ItemStack{ID: world.ItemIDs["stone"], Count: int32(slot)}
		}
	}
	s.flushMenuCommandUpdates(sess)
	s.flushMenuCommandUpdates(sess)
	if len(sess.sendCh) != 2 || sess.carriedBuffer() != carried || sess.windowState != 1 {
		t.Fatalf("passive change sent %d packets at revision %d, cursor count %d", len(sess.sendCh), sess.windowState, sess.carriedBuffer().Count)
	}
	for i, slot := range []int16{2, 13} {
		p := materializeOutboundPacket(t, sess, <-sess.sendCh)
		r := protocol.NewPacketReader(p.data)
		window, a := r.VarInt()
		revision, b := r.VarInt()
		index, c := r.Short()
		if p.id != IDPlayContainerSlot || a != nil || b != nil || c != nil || window != w.id || revision != int32(i) || index != slot {
			t.Fatalf("update %d: %#x %x", i, p.id, p.data)
		}
	}
}

// The selector and the extractor can act before a single passive flush.
// A selection-only write must not make the extractor see its own edit twice.
func TestSharedBundleSameTickClick(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	a := placeSession(t, s, "SelectViewer", 2.5, 70, 3.5)
	b := placeSession(t, s, "TakeViewer", 4.5, 70, 3.5)
	// placeSession assigns both test connections ID zero. Give the
	// first viewer its own key after the second has taken that slot.
	a.id = 1
	s.track(a)
	pos := world.Pos{X: 3, Y: 70, Z: 3}
	block, ok := world.BlockState("chest")
	if !ok {
		t.Fatal("missing chest state")
	}
	d := a.dimension()
	d.w.SetBlock(pos, block)
	d.w.SetBlock(world.Pos{X: 3, Y: 71, Z: 3}, world.Air)
	chest := s.chestAt(d, pos)
	for _, sess := range []*Session{a, b} {
		s.openChest(sess, pos)
		if sess.window == nil || sess.window.chest != chest || sess.window.id != 1 || sess.windowState != 1 || !blockMenuStillValid(sess, sess.window) {
			t.Fatal("expected a live shared chest")
		}
		for len(sess.sendCh) > 0 {
			materializeOutboundPacket(t, sess, <-sess.sendCh)
		}
	}
	stone := ItemStack{ID: world.ItemIDs["stone"], Count: 4}
	dirt := ItemStack{ID: world.ItemIDs["dirt"], Count: 3}
	chest.slots[0] = ItemStack{ID: world.ItemIDs["bundle"], Count: 1}
	bundleSetItems(&chest.slots[0], []ItemStack{stone, dirt})
	s.selectBundleItem(a, 0, 1)
	var click protocol.Buffer
	click.VarInt(1)
	click.VarInt(1)
	click.Short(0)
	click.Byte(1)
	click.VarInt(0)
	click.VarInt(0)
	click.Bool(false)
	s.routeClickContainer(b, protocol.Packet{ID: IDPlayClickContainerSB, Data: click.Bytes()})
	s.flushMenuCommandUpdates(a)
	s.flushMenuCommandUpdates(b)
	if b.carriedBuffer() != dirt || !a.carriedBuffer().Empty() || a.windowState != 2 || b.windowState != 2 || len(a.sendCh) != 1 || len(b.sendCh) != 2 {
		t.Fatalf("viewer revisions %d/%d packet counts %d/%d, extracted %d", a.windowState, b.windowState, len(a.sendCh), len(b.sendCh), b.carriedBuffer().ID)
	}
}
