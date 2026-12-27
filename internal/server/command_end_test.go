package server

import (
	"strings"
	"testing"
)

// Execute syntax can be checked without an executor, a loaded column
// or a data target. The failure cursor belongs to the whole request.
func TestCommandEndBeforeTargetResolution(t *testing.T) {
	s := New("unused")
	for _, condition := range []string{
		"if items block 9 -59 4 container.0 *",
		"unless block 9 -59 4 chest",
		"if loaded 9 -59 4",
		"if data block 9 -59 4 Items",
	} {
		prefix := "execute " + condition + " run "
		for _, tc := range []struct{ body, rest string }{
			{"data get block 9 -59 4 Items", " "},
			{"execute run data get entity @s Health ", " "},
			{"time query day", " "},
			{"setblock 7 -59 5 stone", " "},
			{"execute run setblock 7 -59 5 ", "bad_block"},
			{"setblock 1 2 3 oak_log[axis=x,", "axis=y]"},
			{"setblock 1 2 3 red_bed[part=", "bad]"},
			{"setblock ", "1 2"},
			{"setblock 1 2 3 stone ", "unknown"},
			{"setblock 1 2 3 stone ", "   replace"},
			{"setblock ", "^ ^1e2 ^ stone"},
			{"setblock ^ ^ ^1", "e2 stone"},
			{"data get block 9 -59 4 Items[", "\t"},
			{"execute if loaded 9 -59 4 ", " "},
			{"tick step ", " "},
		} {
			line := prefix + tc.body + tc.rest
			s.activeCommandSource = &commandSourceFrame{actor: "Operator", input: line, level: 4}
			plan, bad, parsed := s.compileExecutePlan("Operator", splitCommandArgs(line)[1:], 1)
			if !parsed || plan != nil || bad == nil || bad.fail == nil {
				t.Errorf("expected syntax failure for %q, got %v", line, bad)
				continue
			}
			if got, want := bad.fail.cursor(line), len(prefix+tc.body); got != want {
				t.Errorf("%q cursor %d, want %d", line, got, want)
			}
		}
	}
}

func TestCommandEndTabs(t *testing.T) {
	s := &Server{}
	for _, line := range []string{
		"scoreboard players list \t",
		"scoreboard players list name\t",
		"data get storage a:b \t",
		"data get block 0 1 2 key\t",
	} {
		words := consoleFields(line)
		// A plan and its fallback can inspect the same command.
		for range 2 {
			if bad := s.validateCommandEnd(line, 0, words[0], words[1:]); bad != nil {
				t.Fatalf("%q rejected: %v", line, bad)
			}
			if got := strings.Join(words, " "); got != line {
				t.Errorf("reconstructed %q, want %q", got, line)
			}
		}
	}
}
