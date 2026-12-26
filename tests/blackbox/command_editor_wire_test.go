//go:build blackbox

package blackbox

import (
	"bytes"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/server"
)

// Command block and minecart editors share the same typed response.
// Count duplicates and keep the overlay flag and full argument type.
type commandEditorReplies [][]byte

func (out *commandEditorReplies) observe(p conformance.Packet) {
	if p.ID == server.IDPlaySystemChatCB && bytes.Contains(p.Data, []byte("advMode.")) {
		*out = append(*out, p.Data)
	}
}

func (out *commandEditorReplies) check(t *testing.T, key, command string) {
	t.Helper()
	got := *out
	*out = nil
	if key == "" {
		if len(got) != 0 {
			t.Fatalf("unexpected command editor replies: %d", len(got))
		}
		return
	}
	c := map[string]any{"translate": key}
	if command != "" {
		c["with"] = nbt.List{Elem: nbt.TagString, Items: []any{command}}
	}
	var want bytes.Buffer
	if err := nbt.WriteUnnamed(&want, c); err != nil {
		t.Fatal(err)
	}
	want.WriteByte(0)
	if len(got) != 1 {
		t.Fatalf("expected %s, received %d editor replies", key, len(got))
	}
	if !bytes.Equal(got[0], want.Bytes()) {
		t.Fatalf("%s got %d bytes starting %x, want %d", key, len(got[0]), got[0][:min(72, len(got[0]))], want.Len())
	}
}

func (out *commandEditorReplies) success(t *testing.T, command string, enabled bool) {
	t.Helper()
	switch {
	case command == "":
		out.check(t, "", "")
	case enabled:
		out.check(t, "advMode.setCommand.success", command)
	default:
		out.check(t, "advMode.setCommand.disabled", command)
	}
}
