package server

import (
	"bytes"
	"reflect"
	"strings"
	"testing"

	"mc-go/internal/nbt"
)

func TestSystemChatStringLimit(t *testing.T) {
	// The command editor length is in UTF-16 units. The component codec
	// checks modified UTF-8 bytes, and its fallback slices the rendered text.
	const key = "advMode.setCommand.success"
	full := strings.Repeat("漢", 21845)
	crossing := strings.Repeat("a", 242) + "💠" + full
	warning := func(preview string) any {
		return map[string]any{
			"translate": "multiplayer.message_not_delivered", "color": "red",
			"with": nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"text": preview, "color": "yellow"}}},
		}
	}
	for _, row := range []struct {
		name    string
		message component
		want    any
	}{
		{"literal", literal(full), full},
		{"valid", translatable(key, full), map[string]any{"translate": key, "with": nbt.List{Elem: nbt.TagString, Items: []any{full}}}},
		{"overflow", translatable(key, full+"x"), warning("Command set: " + strings.Repeat("漢", 243))},
		{"surrogate", translatable(key, crossing), warning("Command set: " + strings.Repeat("a", 242) + "\xed\xa0\xbd")},
		{"nul", literal(strings.Repeat("\x00", 32768)), warning(strings.Repeat("\x00", 256))},
	} {
		t.Run(row.name, func(t *testing.T) {
			r := bytes.NewReader(systemChatBody(row.message))
			got, err := nbt.ReadUnnamed(r)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, row.want) {
				t.Fatalf("unexpected system chat tag (%T)", got)
			}
			if overlay, err := r.ReadByte(); err != nil || overlay != 0 || r.Len() != 0 {
				t.Fatalf("overlay %d, %d trailing bytes, error %v", overlay, r.Len(), err)
			}
		})
	}
}
