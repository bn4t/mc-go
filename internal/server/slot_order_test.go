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
