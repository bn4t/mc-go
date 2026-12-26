package server

import (
	"reflect"
	"testing"

	"mc-go/internal/world"
)

func TestSkullStoredFields(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	d := s.dims[dimOverworld]
	pos := world.Pos{X: 8, Y: -60, Z: 8}
	s.runSetblock("", []string{"8", "-60", "8", `dragon_wall_head{profile:{id:[I;1,-2,3,-4],name:"Owner"},custom_name:"Display",note_block_sound:"bell",components:{"minecraft:profile":{name:"Other"},"minecraft:note_block_sound":"demo:other","minecraft:custom_name":"Hidden","minecraft:repair_cost":5}}`, "strict"})
	before, ok := s.blockEntitySaveMap(d, pos)
	if !ok || before["id"] != skullBlockEntityID || storedNoteHeadSound(d, pos) != "minecraft:bell" {
		t.Fatalf("stored fields %#v", before)
	}
	for range 2 {
		stack := pickedBlockStack(d.w.GetBlock(pos), true)
		pickSkull(d.genericBE[pos], &stack)
		if stack.ID != world.ItemIDs["dragon_head"] || stack.BlockEntityData.Type != "" || stack.Name != "Display" || stack.NoteBlockSound != "minecraft:bell" {
			t.Fatalf("picked %#v", itemNBT(stack))
		}
		patch := itemNBT(stack)["components"].(map[string]any)
		if !reflect.DeepEqual(patch[itemProfileComponent], map[string]any{"name": "Owner", "id": []int32{1, -2, 3, -4}}) || patch["minecraft:repair_cost"] != int32(5) {
			t.Fatalf("patch %#v", patch)
		}
		patch[itemProfileComponent].(map[string]any)["id"].([]int32)[0] = 9
		if now, _ := s.blockEntitySaveMap(d, pos); !reflect.DeepEqual(now, before) {
			t.Fatal("pick mutated stored fields")
		}
		delete(d.genericBE, pos)
		s.restoreBlockEntity(d, before)
	}
	s.runSetblock("", []string{"8", "-60", "8", "stone", "strict"})
	if d.genericBE[pos] != nil || storedNoteHeadSound(d, pos) != "" {
		t.Fatal("head survived replacement")
	}
}

func TestSkullFieldPrecedence(t *testing.T) {
	fields := skullFields(map[string]any{"custom_name": int32(7), "profile": map[string]any{"id": []int32{1, 2}}, "note_block_sound": "bad id", "components": map[string]any{itemProfileComponent: "Fallback", noteBlockSoundComponent: "demo:sound", "minecraft:custom_name": "Other", "minecraft:custom_data": map[string]any{"k": int32(1)}}})
	stack := ItemStack{ID: world.ItemIDs["skeleton_skull"], Count: 1}
	pickSkull(&genericBlockEntity{id: skullBlockEntityID, fields: fields}, &stack)
	if stack.Name != "" || stack.NoteBlockSound != "" || stack.Profile != "" {
		t.Fatalf("shadowed fields %#v", itemNBT(stack))
	}
	if !reflect.DeepEqual(itemNBT(stack)["components"], map[string]any{"minecraft:custom_data": map[string]any{"k": int32(1)}}) {
		t.Fatalf("retained fields %#v", itemNBT(stack))
	}
}
