package server

import (
	_ "embed"
	"strings"
	"testing"

	"mc-go/internal/world"
)

//go:embed testdata/vanilla-26.2/block_pick.tsv
var blockPickTable string

func TestPickBlockStateMappings(t *testing.T) {
	exceptions := map[string]string{}
	for _, line := range strings.Split(blockPickTable, "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		name, item, ok := strings.Cut(line, "\t")
		if !ok || name == "" || item == "" || exceptions[name] != "" || !world.BlockHasName(name) {
			t.Fatalf("invalid pick mapping %q", line)
		}
		exceptions[name] = item
	}
	if len(exceptions) != 156 || world.StateCount() != 32366 {
		t.Fatalf("unexpected domain %d/%d", len(exceptions), world.StateCount())
	}
	seen := map[string]bool{}
	for n := 0; n < world.StateCount(); n++ {
		state := world.Block(n)
		name, values, ok := world.DescribeState(state)
		if !ok {
			t.Fatalf("missing state %d", n)
		}
		seen[name] = true
		want := name
		if item, present := exceptions[name]; present {
			want = item
		}
		if name == "piston_head" && values["type"] == "sticky" {
			want = "sticky_piston"
		}
		got := pickedBlockStack(state)
		if want == "-" {
			if !got.Empty() {
				t.Fatalf("state %d %s %v yielded %d", n, name, values, got.ID)
			}
			continue
		}
		item, ok := world.ItemName(got.ID)
		if !ok || got.Count != 1 || item != want {
			t.Fatalf("state %d %s %v yielded %s x%d, want %s", n, name, values, item, got.Count, want)
		}
		if name == "light" {
			level := ""
			if values["level"] != "15" {
				level = "level=" + values["level"]
			}
			if got.BlockState != level {
				t.Fatalf("state %d level %q, want %q", n, got.BlockState, level)
			}
		}
	}
	if len(seen) != 1196 {
		t.Fatalf("checked %d blocks", len(seen))
	}
}
