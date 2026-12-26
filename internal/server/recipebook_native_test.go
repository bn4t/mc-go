package server

import (
	"bytes"
	"math/bits"
	"reflect"
	"testing"

	"mc-go/internal/nbt"
)

func TestRecipeBookNativeSettings(t *testing.T) {
	names := [8]string{
		"isGuiOpen", "isFilteringCraftable",
		"isFurnaceGuiOpen", "isFurnaceFilteringCraftable",
		"isBlastingFurnaceGuiOpen", "isBlastingFurnaceFilteringCraftable",
		"isSmokerGuiOpen", "isSmokerFilteringCraftable",
	}
	for mask := range 256 {
		var p playerPersist
		for i := range p.BookOpen {
			p.BookOpen[i] = mask&(1<<(2*i)) != 0
			p.BookFilter[i] = mask&(2<<(2*i)) != 0
		}
		var wire bytes.Buffer
		if err := nbt.WriteNamed(&wire, "", playerDatCompound(p)); err != nil {
			t.Fatal(err)
		}
		_, raw, err := nbt.ReadNamed(&wire)
		if err != nil || wire.Len() != 0 {
			t.Fatalf("mask %02x read %v with %d left", mask, err, wire.Len())
		}
		root := raw.(map[string]any)
		book := root["recipeBook"].(map[string]any)
		if len(book) != 2+bits.OnesCount8(uint8(mask)) {
			t.Fatalf("mask %02x fields %v", mask, book)
		}
		for i, k := range names {
			v, ok := book[k]
			if ok != (mask&(1<<i) != 0) || ok && v != int8(1) {
				t.Fatalf("mask %02x field %s = %#v", mask, k, v)
			}
		}
		for _, k := range []string{"recipes", "toBeDisplayed"} {
			l, ok := book[k].(nbt.List)
			if !ok || l.Elem != 0 || len(l.Items) != 0 {
				t.Fatalf("mask %02x empty %s = %#v", mask, k, book[k])
			}
		}
		got := playerFromDat(root)
		if got.BookOpen != p.BookOpen || got.BookFilter != p.BookFilter {
			t.Fatalf("mask %02x open %v filters %v", mask, got.BookOpen, got.BookFilter)
		}
	}
}

func TestRecipeBookNativeHighlights(t *testing.T) {
	chest, clone := recipeIndex["chest"], recipeIndex["map_cloning"]
	sess := &Session{
		unlockedRecipes: map[int]bool{chest: true, clone: true},
		seenRecipes:     map[int32]bool{int32(clone): true},
		bookOpen:        [4]bool{true, true}, bookFilter: [4]bool{false, true},
	}
	var p playerPersist
	p.captureRecipeBook(sess)
	tag := p.recipeBookTag()
	want := map[string]any{
		"isGuiOpen": int8(1), "isFurnaceGuiOpen": int8(1), "isFurnaceFilteringCraftable": int8(1),
		"recipes":       nbt.List{Elem: nbt.TagString, Items: []any{"minecraft:chest", "minecraft:map_cloning"}},
		"toBeDisplayed": nbt.List{Elem: nbt.TagString, Items: []any{"minecraft:chest"}},
	}
	if !reflect.DeepEqual(tag, want) {
		t.Fatalf("capture %v want %v", tag, want)
	}
	from := playerFromDat(map[string]any{"recipeBook": tag})
	if !reflect.DeepEqual(from.SeenRecipes, []int32{int32(clone)}) || !reflect.DeepEqual(from.recipeBookTag(), want) {
		t.Fatal("unread names changed on reload")
	}
	sess.seenRecipes[int32(chest)] = true
	p.captureRecipeBook(sess)
	want["toBeDisplayed"] = nbt.List{}
	if got := p.recipeBookTag(); !reflect.DeepEqual(got, want) {
		t.Fatalf("all seen %v", got)
	}
}

func TestRecipeBookRevokedJoin(t *testing.T) {
	s := &Server{}
	p := &Session{server: s, pendingAdv: map[string]savedAdv{advCraftingTable: {Done: true}}}
	if err := s.sendRecipeBookUnlock(p); err != nil {
		t.Fatal(err)
	}
	if len(p.unlockedRecipes) != 0 {
		t.Fatal("joining re-awarded a revoked recipe")
	}
}
