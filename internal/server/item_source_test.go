package server

import (
	"testing"

	"mc-go/internal/world"
)

func TestItemConditionSyntaxOnly(t *testing.T) {
	s := &Server{}
	ctx := executeContext{}
	for _, tt := range []struct {
		args  string
		valid bool
	}{
		{"items block 8 -59 8 container.0 *", true},
		{"items entity NoShelf weapon *", true},
		{"items entity @s weapon * [count=1]", true},
		{"items entity @s weapon *[count=]", false},
		{"items entity @e[nope=1] weapon *", false},
		{"items entity @s weapon", false},
		{"items block 8 -59 z container.0 *", false},
		{"items block 8 -59 8 container.0 * ", false},
		{"items entity @s  weapon *", false},
	} {
		input := "execute if " + tt.args
		args := splitCommandArgs(input)[2:]
		s.activeCommandSource = &commandSourceFrame{input: input, actor: "Operator"}
		// An inactive branch has no dimension or world. Parsing it must
		// never open a container, resolve a target or report a runtime error.
		used, n, bad := s.executeIfItems(&ctx, "Operator", args, 2)
		if (bad == nil) != tt.valid || tt.valid && used != len(args) || n != 0 || ctx.condErr != nil {
			t.Errorf("%q consumed %d, count %d, syntax error %v, runtime error %v", input, used, n, bad, ctx.condErr)
		}
	}
}

func TestItemConditionSourceOffsets(t *testing.T) {
	s := &Server{}
	ctx := executeContext{pos: [3]float64{8.75, -58.5, 8.5}}
	for _, tt := range []struct {
		pos  string
		want world.Pos
	}{
		{"~ ~ ~", world.Pos{X: 8, Y: -59, Z: 8}},
		{"8  8", world.Pos{X: 8, Y: 0, Z: 8}},
		{"8 -59 ", world.Pos{X: 8, Y: -59, Z: 0}},
		{" 3 8", world.Pos{X: 0, Y: 3, Z: 8}},
	} {
		input := "execute if items block " + tt.pos + " container.0 *"
		args := splitCommandArgs(input)[2:]
		src, bad := s.parseItemConditionSource(&ctx, args, 2, input)
		if bad != nil || src.pos != tt.want || src.slot != len(args)-2 {
			t.Errorf("%q source %+v, error %v", input, src, bad)
		}
	}
}
