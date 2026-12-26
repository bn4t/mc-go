package server

import (
	"bytes"
	"encoding/hex"
	"testing"

	"mc-go/internal/protocol"
)

func TestGliderPatchRoundTrip(t *testing.T) {
	s := simulationTestServer(t)
	for _, tc := range []struct {
		token, body, slot string
		patch             gliderPatch
		flies             bool
	}{
		{"elytra[!glider]", "01fa06000122", "chest", gliderRemoved, false},
		{"elytra[glider={}]", "01fa060000", "chest", 0, true},
		{"stone[!glider]", "01010000", "mainhand", 0, false},
		{"stone[glider={}]", "0101010022", "mainhand", gliderAdded, false},
		{"iron_chestplate[glider={}]", "01e307010022", "chest", gliderAdded, true},
		{"iron_chestplate[glider={},damage=239]", "01e30702002203ef01", "chest", gliderAdded, false},
		{`stone[glider={},equippable={slot:"chest"}]`, "01010200222003470000000101010000a40b", "chest", gliderAdded, true},
	} {
		t.Run(tc.token, func(t *testing.T) {
			it, _, ok := s.parseItemStack([]string{tc.token}, 1)
			if !ok || it.Glider != tc.patch || it.canGlideIn(tc.slot) != tc.flies || it.canGlideIn("head") {
				t.Fatalf("command %t patch %d flight %t", ok, it.Glider, it.canGlideIn(tc.slot))
			}
			want, err := hex.DecodeString(tc.body)
			if err != nil {
				t.Fatal(err)
			}
			var b protocol.Buffer
			writeSlot(&b, it)
			if !bytes.Equal(b.Bytes(), want) {
				t.Fatalf("wire %x, want %x", b.Bytes(), want)
			}
			check := func(path string, st ItemStack) {
				t.Helper()
				if st.Glider != tc.patch || st.canGlideIn(tc.slot) != tc.flies || !it.Stackable(st) || !menuRemoteStackEqual(it, st) {
					t.Fatalf("%s: patch %d flight %t", path, st.Glider, st.canGlideIn(tc.slot))
				}
			}
			check("save", itemFromNBT(itemNBT(it)))
			r := protocol.NewPacketReader(want)
			read, err := readSlot(r)
			if err != nil || r.Remaining() != 0 {
				t.Fatalf("slot: %v (%d trailing)", err, r.Remaining())
			}
			check("slot", read)
			for _, version := range []int32{775, 776} {
				p, _ := javaProfileFor(version)
				r = protocol.NewPacketReader(untrustedSlotForTest(t, p, it))
				got, err := p.readUntrustedSlot(r)
				if err != nil || r.Remaining() != 0 {
					t.Fatalf("creative %d: %v (%d trailing)", version, err, r.Remaining())
				}
				check("creative", got)
			}
			if it.Glider != 0 {
				plain := it
				plain.Glider = 0
				if it.Stackable(plain) || menuRemoteStackEqual(it, plain) || equipMatch(it, plain) {
					t.Fatal("glider patch ignored")
				}
			}
		})
	}
}

func TestGliderWearSelectsOneUsableStack(t *testing.T) {
	s := simulationTestServer(t)
	sess := entityViewer(t, s, 776, "Soaring")
	sess.setMode(GameModeSurvival)
	sess.setPos(.5, -50, .5, 0, 0, false)
	put := func(slot int32, token string) *ItemStack {
		t.Helper()
		it, _, ok := s.parseItemStack([]string{token}, 1)
		if !ok {
			t.Fatal(token)
		}
		dst, _ := sess.commandSlotLocked(slot)
		*dst = it
		return dst
	}
	left := put(itemSlotOffhand, `iron_sword[glider={},equippable={slot:"offhand"}]`)
	right := put(itemSlotBody, `iron_sword[glider={},equippable={slot:"body"}]`)
	spent := put(itemSlotChest, "elytra[damage=431]")
	mismatch := put(itemSlotMainhand, `iron_sword[glider={},equippable={slot:"feet"}]`)
	if _, n := s.glidingEquipment(sess, 0); n != 2 {
		t.Fatalf("usable slots %d", n)
	}
	sess.fallFlying = true
	for i := 1; i <= 40; i++ {
		if !s.fallFlyingTick(sess, 0) {
			t.Fatalf("stopped on tick %d", i)
		}
		if left.Damage+right.Damage != int32(i/20) || spent.Damage != 431 || mismatch.Damage != 0 {
			t.Fatalf("tick %d damage %d %d %d %d", i, left.Damage, right.Damage, spent.Damage, mismatch.Damage)
		}
	}
	left.Damage, right.Damage = 249, 249
	if s.fallFlyingTick(sess, 0) || sess.fallFlying {
		t.Fatal("glided with only spent or mismatched equipment")
	}
}
