package server

import (
	"os"
	"testing"

	"mc-go/internal/data"
	"mc-go/internal/protocol"
)

// TestGiveAllBytes proves the full /recipe give @s * RecipeBookAdd
// body - all 1568 display entries and the replace flag - is
// byte-identical to a live vanilla 26.2 capture.
func TestGiveAllBytes(t *testing.T) {
	var b protocol.Buffer
	var n int32
	var buf protocol.Buffer
	for i := range data.Recipes {
		if _, ok := displayIDs[i]; !ok {
			continue
		}
		n += int32(recipeEntry(&buf, i, recipeGiveFlags(data.Recipes[i])))
	}
	b.VarInt(n)
	b.Raw(buf.Bytes())
	b.Bool(false)

	want, err := os.ReadFile("testdata/vanilla-26.2/play/recipe_book_giveall.bin")
	if err != nil {
		t.Fatal(err)
	}
	got := b.Bytes()
	if len(got) != len(want) {
		t.Fatalf("RecipeBookAdd with %d entries has %d bytes, want %d", n, len(got), len(want))
	}
	for i, expected := range want {
		if got[i] != expected {
			t.Fatalf("RecipeBookAdd differs at byte %d: got %02x, want %02x", i, got[i], expected)
		}
	}
}
