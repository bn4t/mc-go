package blackbox

import (
	"strings"
	"testing"

	"mc-go/internal/nbt"
)

// Both tag modes read command replies. Keep the shared text decoder
// available to the portal trace as well as the rotation probes.
func playerRotationTextBB(value any) string {
	switch v := value.(type) {
	case string:
		return v
	case map[string]any:
		text, _ := v["text"].(string)
		if compact, ok := v[""].(string); ok {
			text = compact
		}
		return text + playerRotationTextBB(v["extra"])
	case nbt.List:
		var b strings.Builder
		for _, part := range v.Items {
			b.WriteString(playerRotationTextBB(part))
		}
		return b.String()
	}
	return ""
}

func TestPlayerRotationTextComponents(t *testing.T) {
	for _, tc := range []struct {
		value any
		want  string
	}{
		{"0", "0"},
		{map[string]any{"text": "300", "color": "gold"}, "300"},
		{map[string]any{"": "1", "extra": nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"text": "2"}, map[string]any{"": "3"}}}}, "123"},
		{map[string]any{"text": "[90.0f, ", "extra": nbt.List{Elem: nbt.TagString, Items: []any{"-0.5f", "]"}}}, "[90.0f, -0.5f]"},
		{int32(9), ""},
	} {
		if got := playerRotationTextBB(tc.value); got != tc.want {
			t.Fatalf("decoded %v as %q, want %q", tc.value, got, tc.want)
		}
	}
}
