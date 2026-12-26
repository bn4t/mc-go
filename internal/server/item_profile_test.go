package server

import (
	"encoding/hex"
	"strings"
	"testing"

	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

func TestItemProfileSlotAndSave(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	plain := ItemStack{ID: world.ItemIDs["player_head"], Count: 1}
	for _, tc := range []struct{ input, slot string }{
		{`player_head[profile="Simple"]`, "01f10901004600010653696d706c65000000000000"},
		{`player_head[profile={}]`, "01f1090100460000000000000000"},
		{`player_head[profile={name:"Me"}]`, "01f1090100460001024d65000000000000"},
		{`player_head[profile={name:""}]`, "01f109010046000100000000000000"},
		{`player_head[profile={id:[I;1,2,3,4]}]`, "01f109010046000001000000010000000200000003000000040000000000"},
		{`player_head[profile={name:"Profile",id:[I;1,2,3,4]}]`, "01f10901004601000000010000000200000003000000040750726f66696c650000000000"},
		{`player_head[profile={name:"Me",properties:[{name:"test",value:"One",signature:"sig"},{name:"test",value:"Two"}]}]`, "01f1090100460001024d6500020474657374034f6e65010373696704746573740354776f0000000000"},
		{`player_head[profile={texture:"demo:a",name:"Me",id:[I;1,-2,3,-4],model:"slim",cape:"demo:b",elytra:"demo:c"}]`, "01f1090100460100000001fffffffe00000003fffffffc024d6500010664656d6f3a61010664656d6f3a62010664656d6f3a630101"},
		{`player_head[profile={properties:[{name:"x",value:"one"},{name:"y",value:"two"},{name:"x",value:"three"}]}]`, "01f109010046000000030178036f6e650001780574687265650001790374776f0000000000"},
		{`player_head[profile={properties:[{name:"Label",value:"",signature:""}]}]`, "01f10901004600000001054c6162656c00010000000000"},
		{`player_head[profile={name:"?",texture:"",model:"wide"}]`, "01f1090100460001013f0000010a6d696e6563726166743a00000100"},
	} {
		it, _, ok := s.parseItemStack([]string{tc.input}, 1)
		if !ok || it.Profile == "" || it.Stackable(plain) || samePickItem(it, plain) {
			t.Fatalf("%s profile missing", tc.input)
		}
		if got := itemFromNBT(itemNBT(it)); got != it || !got.Stackable(it) {
			t.Fatalf("%s native component changed: %v", tc.input, itemNBT(got))
		}
		for _, v := range []int32{775, 776} {
			profile, _ := javaProfileFor(v)
			var b protocol.Buffer
			if err := profile.writeSlot(&b, it); err != nil {
				t.Fatal(err)
			}
			if v == 776 && hex.EncodeToString(b.Bytes()) != tc.slot {
				t.Fatalf("%s got %x want %s", tc.input, b.Bytes(), tc.slot)
			}
			for _, untrusted := range []bool{false, true} {
				raw := b.Bytes()
				if untrusted {
					raw = untrustedSlotForTest(t, profile, it)
				}
				r := protocol.NewPacketReader(raw)
				got, err := profile.readSlotInput(r, untrusted)
				if err != nil || r.Remaining() != 0 || got != it {
					t.Fatalf("%s %d framed=%v %v %v", tc.input, v, untrusted, itemNBT(got), err)
				}
			}
		}
	}
}

func TestItemProfileBounds(t *testing.T) {
	p, _ := javaProfileFor(776)
	full, err := hex.DecodeString("01f1090100460100000001fffffffe00000003fffffffc024d6500010664656d6f3a61010664656d6f3a62010664656d6f3a630101")
	if err != nil {
		t.Fatal(err)
	}
	for n := range len(full) {
		if _, err := p.readSlot(protocol.NewPacketReader(full[:n])); err == nil {
			t.Fatalf("accepted truncated profile at %d", n)
		}
	}
	for _, payload := range [][]byte{
		{2}, {0, 2}, {0, 0, 2}, {0, 0, 0, 17}, {0, 0, 0, 1, 65}, {0, 0, 0, 1, 1, 'a', 0, 1, 0x81, 8},
		{0, 1, 2, 'a', ' ', 0, 0, 0, 0, 0, 0}, {0, 0, 0, 0, 0, 0, 0, 1, 2},
	} {
		var it ItemStack
		if err := readSlotComponent(protocol.NewPacketReader(payload), &it, compProfile); err == nil || it.Profile != "" {
			t.Fatalf("accepted malformed profile %x", payload)
		}
	}
	for _, bad := range []itemCustomData{"bad", "AA=="} {
		var buf protocol.Buffer
		it := ItemStack{ID: world.ItemIDs["player_head"], Count: 1, Profile: bad}
		if err := p.writeSlot(&buf, it); err == nil || len(buf.Bytes()) != 0 {
			t.Fatalf("wrote invalid profile %x", buf.Bytes())
		}
	}
	for _, n := range []int{16, 17} {
		_, ok := itemProfileFields(map[string]any{"name": strings.Repeat("a", n)})
		if ok != (n == 16) {
			t.Fatalf("name length %d", n)
		}
	}
}

func TestItemProfileIdentity(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	parse := func(fields string) ItemStack {
		t.Helper()
		it, _, ok := s.parseItemStack([]string{"player_head[" + fields + "]"}, 1)
		if !ok {
			t.Fatalf("bad input %s", fields)
		}
		return it
	}
	a := parse(`profile="Alex1"`)
	b := parse(`profile={name:"Alex1"}`)
	if a != b || !a.Stackable(b) {
		t.Fatal("short and long names differ")
	}
	for _, tc := range []string{`profile={name:"Alex1",id:[I;0,0,0,0]}`, `profile={name:"Alex1",model:"wide"}`, `profile={name:"Alex2"}`, `profile={name:"Alex1",properties:[{name:"title",value:"ok"}]}`, `profile={name:"Alex1"},note_block_sound="demo:name"`} {
		it := parse(tc)
		if samePickItem(a, it) || a.Stackable(it) {
			t.Fatalf("matched different profile %s", tc)
		}
	}
}
