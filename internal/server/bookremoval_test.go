package server

import (
	"bytes"
	"testing"

	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

func TestWritableBookRemoval(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	normal := ItemStack{ID: world.ItemIDs["writable_book"], Count: 1}
	absent := normal
	absent.BookWritableRemoved = true
	if normal.Stackable(absent) || menuRemoteStackEqual(normal, absent) || readableLecternBook(absent) || !readableLecternBook(normal) {
		t.Fatal("lost the distinction between absent and default pages")
	}
	for _, c := range []struct {
		arg  string
		want ItemStack
	}{
		{"writable_book", normal},
		{"writable_book[writable_book_content={pages:[]}]", normal},
		{"writable_book[!writable_book_content]", absent},
		{"writable_book[!minecraft:writable_book_content]", absent},
		{"stone[!writable_book_content]", ItemStack{ID: world.ItemIDs["stone"], Count: 1}},
	} {
		got, _, ok := s.parseItemStack([]string{c.arg}, 1)
		if !ok || got != c.want {
			t.Fatalf("parse %s ok=%v, got %+v", c.arg, ok, got)
		}
		if restored := itemFromNBT(itemNBT(got)); restored != c.want {
			t.Fatalf("save round trip %s: %+v", c.arg, restored)
		}
	}
	for _, version := range []int32{775, 776} {
		profile, _ := javaProfileFor(version)
		sess := slotTestSession(profile)
		sess.server = s
		var body protocol.Buffer
		body.Short(slotHotbarStart)
		body.Raw(untrustedSlotForTest(t, profile, absent))
		s.handleCreativeSlot(sess, protocol.Packet{ID: IDPlayCreativeSlotSB, Data: body.Bytes()})
		if got := sess.stackAt(slotHotbarStart); got != absent {
			t.Fatalf("protocol %d removed stack %+v", version, got)
		}
		if s.applyBookEdit(sess, 0, []string{"input"}, nil) {
			t.Fatalf("protocol %d allowed an edit", version)
		}
	}
	var b protocol.Buffer
	writeSlot(&b, absent)
	if !bytes.Equal(b.Bytes(), []byte{1, 0xe2, 9, 0, 1, 54}) {
		t.Fatalf("slot %x", b.Bytes())
	}
	pred := hashedSlotPrediction{id: absent.ID, count: 1, present: true, hasPatch: true, removed: []int32{compWritableBook}}
	if !pred.matches(absent) || pred.matches(normal) {
		t.Fatal("removed component prediction mismatch")
	}
}

func TestWritableBookRemovalRejectsConflictingPatch(t *testing.T) {
	profile, _ := javaProfileFor(776)
	both := ItemStack{ID: world.ItemIDs["writable_book"], Count: 1, BookWritableRemoved: true, BookWritable: `{pages:[]}`}
	var b protocol.Buffer
	if err := profile.writeSlot(&b, both); err == nil || len(b.Bytes()) != 0 {
		t.Fatalf("wrote conflicting book %x, error %v", b.Bytes(), err)
	}
}
