package server

import (
	"bytes"
	"encoding/hex"
	"testing"

	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

func TestItemPatchOrderRoundTrip(t *testing.T) {
	item := func(src string) ItemStack {
		t.Helper()
		it, _, ok := parseItemPatch(src, 0)
		if !ok {
			t.Fatalf("patch %s", src)
		}
		it.ID, it.Count = world.ItemIDs["diamond_sword"], 1
		return it
	}
	encode := func(it ItemStack) []byte {
		var b protocol.Buffer
		writeSlot(&b, it)
		return b.Bytes()
	}
	check := func(it ItemStack, body string) {
		t.Helper()
		want, err := hex.DecodeString(body)
		if err != nil {
			t.Fatal(err)
		}
		if got := encode(it); !bytes.Equal(got, want) {
			t.Fatalf("wire %x, want %x", got, want)
		}
		r := protocol.NewPacketReader(want)
		decoded, err := readSlot(r)
		if err != nil || r.Remaining() != 0 || !bytes.Equal(encode(decoded), want) {
			t.Fatalf("read %v (%d trailing) wire %x", err, r.Remaining(), encode(decoded))
		}
	}
	named := item(`custom_name="Wanted",custom_data={x:1}`)
	data := item(`custom_data={x:1},custom_name="Wanted"`)
	check(named, "01c40702000608000657616e746564000a030001780000000100")
	check(data, "01c4070200000a0300017800000001000608000657616e746564")
	if !named.Stackable(data) || !menuRemoteStackEqual(named, data) || !equipMatch(named, data) {
		t.Fatal("only insertion order differs")
	}
	// A save/load starts with a compound, in its native key order.
	check(itemFromNBT(itemNBT(data)), "01c40702000608000657616e746564000a030001780000000100")
	named.RepairCost = 2
	check(named, "01c40703000608000657616e746564000a0300017800000001001302")
	named.Name = ""
	check(named, "01c4070200000a0300017800000001001302")
	named.CustomData = ""
	check(named, "01c40701001302")
}

func TestSingleComponentOrderOnLoad(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	for _, name := range []string{"saddle", "stone", "stick", "iron_sword", "diamond_pickaxe"} {
		base := ItemStack{ID: world.ItemIDs[name], Count: 1, RepairCost: 4}
		want := base
		if _, wears := base.wearLimit(); wears {
			want.patchOrder = string(rune(compRepairCost))
		}
		cmd, _, ok := s.parseItemStack([]string{name + "[repair_cost=4]"}, 1)
		if !ok {
			t.Fatal(name)
		}
		for path, got := range map[string]ItemStack{"command": cmd, "native": itemFromNBT(itemNBT(base))} {
			if got != want {
				t.Errorf("%s %s order %x want %x, cost %d", name, path, got.patchOrder, want.patchOrder, got.RepairCost)
			}
		}
	}
}

func TestRepairCostRemovalAndWork(t *testing.T) {
	for _, tc := range []struct{ input, want string }{
		{"!repair_cost,!equippable", "01fa0600021320"},
		{"!equippable,!repair_cost", "01fa0600022013"},
		{"damage=12,!repair_cost,!equippable", "01fa060102030c1320"},
		{"damage=12,!equippable,!repair_cost", "01fa060102030c2013"},
	} {
		it, _, ok := parseItemPatch(tc.input, 0)
		if !ok {
			t.Fatal(tc.input)
		}
		it.ID, it.Count = world.ItemIDs["elytra"], 1
		want, err := hex.DecodeString(tc.want)
		if err != nil {
			t.Fatal(err)
		}
		r := protocol.NewPacketReader(want)
		decoded, err := readSlot(r)
		if err != nil || r.Remaining() != 0 || !it.Stackable(decoded) {
			t.Fatalf("read %s: %v (%d bytes left)", tc.input, err, r.Remaining())
		}
		for _, st := range []ItemStack{it, decoded} {
			var b protocol.Buffer
			writeSlot(&b, st)
			if !bytes.Equal(b.Bytes(), want) {
				t.Fatalf("%s produced %x, want %x", tc.input, b.Bytes(), want)
			}
		}
	}
	plain := ItemStack{ID: world.ItemIDs["iron_pickaxe"], Count: 1}
	missing := plain
	missing.RepairCostRemoved = true
	if plain.Stackable(missing) || menuRemoteStackEqual(plain, missing) {
		t.Fatal("default and removed repair cost compared equal")
	}
	renamed, cost, _, _ := anvilCompute(missing, ItemStack{}, "Chisel", false)
	if cost != 1 || renamed.RepairCostRemoved || renamed.RepairCost != 0 || renamed.Name != "Chisel" {
		t.Fatalf("rename %v, cost %d", renamed, cost)
	}
	missing.Damage = 13
	repaired, cost, _, _ := anvilCompute(missing, ItemStack{ID: world.ItemIDs["iron_ingot"], Count: 1}, "", false)
	if cost != 1 || repaired.RepairCostRemoved || repaired.RepairCost != 1 || repaired.Damage != 0 {
		t.Fatalf("repaired %v cost %d", repaired, cost)
	}
	if stripped := grindstoneStrip(missing); stripped.RepairCostRemoved || stripped.RepairCost != 0 {
		t.Fatalf("ground %v", stripped)
	}
}
