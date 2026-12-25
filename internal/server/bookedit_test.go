package server

import (
	"bytes"
	"strings"
	"testing"

	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

func TestBookEditSigningAndOffhand(t *testing.T) {
	s := New("unused")
	sess := placeSession(t, s, "BookAuthor", 0, 70, 0)
	source := ItemStack{ID: world.ItemIDs["writable_book"], Count: 1, Name: "Kept", RepairCost: 7}
	sess.setStack(slotOffhand, source)
	if !s.applyBookEdit(sess, 40, []string{"page 😀", "123", "minecraft:book", "true"}, nil) {
		t.Fatal("offhand edit rejected")
	}
	edited := sess.stackAt(slotOffhand)
	if edited.BookWritable == "" || edited.Name != "Kept" {
		t.Fatalf("edit lost components: %+v", edited)
	}
	title := "  Title 😀  "
	if !s.applyBookEdit(sess, 40, []string{"signed"}, &title) {
		t.Fatal("signing rejected")
	}
	signed := sess.stackAt(slotOffhand)
	if signed.ID != world.ItemIDs["written_book"] || signed.BookWritable != "" || signed.Name != "Kept" || signed.RepairCost != 7 {
		t.Fatalf("bad transmutation %+v", signed)
	}
	value := bookContentValue(signed, true)
	if raw, _, _ := filterableParts(value["title"]); raw != title || value["author"] != "BookAuthor" || nbtNumberOr(value["resolved"], 0) != 1 {
		t.Fatalf("signed content %+v", value)
	}
	if s.applyBookEdit(sess, 40, []string{"overwrite"}, nil) {
		t.Fatal("edited a signed book")
	}
	back := itemFromNBT(itemNBT(signed))
	if back.BookWritten != signed.BookWritten {
		t.Fatal("signed content not persistent")
	}
	var b protocol.Buffer
	writeSlot(&b, signed)
	wire, err := readCanonicalSlot(protocol.NewPacketReader(b.Bytes()), 0)
	if err != nil || wire.BookWritten != signed.BookWritten {
		t.Fatalf("signed wire mismatch %v", err)
	}
}
func TestBookEditLimitsAndComponentGate(t *testing.T) {
	s := New("unused")
	sess := placeSession(t, s, "BookLimits", 0, 70, 0)
	patch, _, ok := parseItemPatch("writable_book_content={pages:[]}", 0)
	if !ok || patch.BookWritable == "" {
		t.Fatal("empty writable component rejected")
	}
	st := ItemStack{ID: world.ItemIDs["stone"], Count: 4, BookWritable: patch.BookWritable}
	sess.setStack(slotHotbarStart+2, st)
	if !s.applyBookEdit(sess, 2, []string{strings.Repeat("😀", 512)}, nil) {
		t.Fatal("valid UTF16 page boundary rejected")
	}
	plain := ItemStack{ID: world.ItemIDs["writable_book"], Count: 1, BookWritable: st.BookWritable}
	sess.setStack(slotHotbarStart, plain)
	if !s.applyBookEdit(sess, 0, nil, nil) || sess.stackAt(slotHotbarStart).BookWritable != "" {
		t.Fatal("empty pages did not restore default component")
	}
	before := sess.stackAt(slotHotbarStart + 2)
	if s.applyBookEdit(sess, 2, []string{strings.Repeat("😀", 513)}, nil) || sess.stackAt(slotHotbarStart+2) != before {
		t.Fatal("oversized page mutated stack")
	}
	title := strings.Repeat("😀", 16)
	if !s.applyBookEdit(sess, 2, nil, &title) {
		t.Fatal("valid title boundary rejected")
	}
	if got := sess.stackAt(slotHotbarStart + 2); got.ID != world.ItemIDs["written_book"] || got.Count != 4 {
		t.Fatalf("component-bearing stack did not transmute %+v", got)
	}
	sess.setStack(slotMainStart, ItemStack{ID: world.ItemIDs["writable_book"], Count: 1})
	if s.applyBookEdit(sess, 9, []string{"bad slot"}, nil) {
		t.Fatal("accepted main inventory slot")
	}
}

func TestBookEditMenuRevisions(t *testing.T) {
	s := simulationTestServer(t)
	t.Cleanup(s.Stop)
	p := placeSession(t, s, "PageTurn", .5, 160, .5)
	book := ItemStack{ID: world.ItemIDs["writable_book"], Count: 1}
	p.setStack(36, book)
	p.setStack(37, book)
	p.setStack(45, book)
	p.invState.Store(32767)
	edit := func(slot int32, pages ...string) {
		t.Helper()
		if !s.applyBookEdit(p, slot, pages, nil) {
			t.Fatalf("rejected %d", slot)
		}
	}
	silent := func() {
		t.Helper()
		if n := len(p.sendCh); n != 0 {
			t.Fatalf("unexpected %d packets", n)
		}
	}
	slot := func(window, state int32, index, from int16) {
		t.Helper()
		if len(p.sendCh) == 0 {
			t.Fatalf("missing slot %d", index)
		}
		pkt := materializeOutboundPacket(t, p, <-p.sendCh)
		var want protocol.Buffer
		want.VarInt(window)
		want.VarInt(state)
		want.Short(index)
		p.writeSlot(&want, p.stackAt(from))
		if pkt.id != IDPlayContainerSlot || !bytes.Equal(pkt.data, want.Bytes()) {
			t.Fatalf("window slot got %x/%x want %x", pkt.id, pkt.data, want.Bytes())
		}
	}
	edit(0, "one")
	edit(0)
	edit(1, "discard")
	p.setStack(37, book)
	s.flushPendingBookSlots(p)
	silent()
	w := &openWindow{id: 5, kind: menuGeneric9x3, dim: p.dimension(), chest: &chestData{}}
	p.window = w
	p.windowState = 32767
	edit(40, "hidden")
	edit(1, "second")
	edit(0, "first")
	edit(0, "last")
	silent()
	s.flushPendingBookSlots(p)
	slot(5, 0, 54, 36)
	slot(5, 1, 55, 37)
	silent()
	if p.invState.Load() != 32767 {
		t.Fatal("player revision changed under menu")
	}
	edit(0, "last")
	edit(40, "updated")
	s.flushPendingBookSlots(p)
	silent()
	p.window = nil
	w.restoreCommandInventory(p)
	s.flushInventoryChanges(p)
	slot(0, 0, 45, 45)
	silent()
}

func TestBookEditHiddenNetChange(t *testing.T) {
	s := simulationTestServer(t)
	t.Cleanup(s.Stop)
	p := placeSession(t, s, "PageReset", .5, 160, .5)
	w := &openWindow{id: 1, kind: menuGeneric9x3, dim: p.dimension(), chest: &chestData{}}
	p.window = w
	p.setStack(slotOffhand, ItemStack{ID: world.ItemIDs["writable_book"], Count: 1})
	for _, pages := range [][]string{{"invisible"}, nil} {
		if !s.applyBookEdit(p, 40, pages, nil) {
			t.Fatal("rejected")
		}
		s.flushPendingBookSlots(p)
	}
	p.window = nil
	w.restoreCommandInventory(p)
	s.flushInventoryChanges(p)
	if len(p.sendCh) != 0 || p.pendingInventoryChanges.Load() != 0 {
		t.Fatal("restored offhand should be silent")
	}
}
