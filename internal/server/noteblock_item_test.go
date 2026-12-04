package server

import (
	"bytes"
	"reflect"
	"testing"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

func TestNoteBlockSoundItemCodec(t *testing.T) {
	const sound = "minecraft:block.amethyst_block.chime"
	id, ok := world.ItemID("player_head")
	if !ok {
		t.Fatal("missing player head")
	}
	want := ItemStack{ID: id, Count: 2, NoteBlockSound: sound}
	var s Server
	parsed, reply, ok := s.parseItemStack([]string{`minecraft:player_head[minecraft:note_block_sound="minecraft:block.amethyst_block.chime"]`, "2"}, 1)
	if !ok || parsed != want {
		t.Fatalf("command stack = %+v, want %+v (success=%t reply=%+v)", parsed, want, ok, reply)
	}
	blank := ItemStack{ID: id, Count: 2}
	other := ItemStack{ID: id, Count: 2, NoteBlockSound: "minecraft:entity.pig.ambient"}
	if blank.Stackable(want) || want.Stackable(other) || !want.Stackable(want.withCount(1)) {
		t.Fatal("note-block sound must distinguish blank and different stacks")
	}

	for _, version := range []int32{775, 776} {
		profile, ok := javaProfileFor(version)
		if !ok {
			t.Fatalf("missing Java profile %d", version)
		}
		var wire protocol.Buffer
		if err := profile.writeSlot(&wire, want); err != nil {
			t.Fatalf("write slot %d: %v", version, err)
		}
		r := protocol.NewPacketReader(wire.Bytes())
		got, err := profile.readSlot(r)
		if err != nil || got != want || r.Remaining() != 0 {
			t.Fatalf("wire %d stack = %+v, want %+v remaining=%d: %v", version, got, want, r.Remaining(), err)
		}
	}

	native := map[string]any{
		"id": "minecraft:player_head", "count": int32(2),
		"components": map[string]any{"minecraft:note_block_sound": sound},
	}
	var encoded bytes.Buffer
	if err := nbt.WriteUnnamed(&encoded, native); err != nil {
		t.Fatal(err)
	}
	value, err := nbt.ReadUnnamed(&encoded)
	record, ok := value.(map[string]any)
	if err != nil || !ok || encoded.Len() != 0 {
		t.Fatalf("read native stack %T with %d trailing bytes: %v", value, encoded.Len(), err)
	}
	if got := itemFromNBT(record); got != want {
		t.Fatalf("native stack = %+v, want %+v", got, want)
	}
	if got := itemNBT(want); !reflect.DeepEqual(got, native) {
		t.Fatalf("native stack NBT = %#v, want %#v", got, native)
	}
	if got := itemFromNBT(map[string]any{"id": "minecraft:player_head", "count": int32(2)}); got != blank {
		t.Fatalf("blank native stack = %+v, want %+v", got, blank)
	}
}
