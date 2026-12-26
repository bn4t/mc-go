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
		got := pickedBlockStack(state, false)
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
		property := ""
		switch {
		case name == "light" && values["level"] != "15":
			property = "level=" + values["level"]
		case name == "test_block" && values["mode"] != "start":
			property = "mode=" + values["mode"]
		case strings.HasSuffix(name, "copper_golem_statue") && values["copper_golem_pose"] != "standing":
			property = "copper_golem_pose=" + values["copper_golem_pose"]
		}
		if got.BlockState != property {
			t.Fatalf("state %d picked %q, want %q", n, got.BlockState, property)
		}
		if (name == "beehive" || name == "bee_nest") && values["honey_level"] != "0" {
			property = "honey_level=" + values["honey_level"]
		}
		if withData := pickedBlockStack(state, true); withData.BlockState != property || withData.ID != got.ID {
			t.Fatalf("state %d with data picked item %d, property %q, want %d, %q", n, withData.ID, withData.BlockState, got.ID, property)
		}
	}
	if len(seen) != 1196 {
		t.Fatalf("checked %d blocks", len(seen))
	}
}
