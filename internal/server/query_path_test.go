package server

import (
	"strings"
	"testing"
)

func TestQueryPathCursor(t *testing.T) {
	const prefix = "execute run data get storage a:b "
	for _, tc := range []struct{ left, right, key string }{
		{"Items[", "nope]", "parsing.int.expected"},
		{"Items[", "-]", "parsing.int.invalid"},
		{"Items[", "2147483648]", "parsing.int.invalid"},
		{"Items[1", "x]", "parsing.expected"},
		{"Items[0]", "{}", "arguments.nbtpath.node.invalid"},
		{"Items[0]", "foo", "parsing.expected"},
		{"Items.", ".id", "arguments.nbtpath.node.invalid"},
		{"Items.\"id", "", "parsing.quote.expected.end"},
		{"\"😀\"[", "", "command.exception"},
		{"\"é\"[", " ", "parsing.int.expected"},
		{"Items[", "\t", "parsing.int.expected"},
	} {
		input := prefix + tc.left + tc.right
		path := strings.TrimRight(tc.left+tc.right, " \t")
		_, bad := readQueryPath(path, 6, input)
		if bad == nil || bad.fail == nil || len(bad.comp.extra) != 1 || bad.comp.extra[0].translate != tc.key || bad.fail.cursor(input) != len(prefix+tc.left) {
			t.Errorf("%q want %s at %d, got %+v", input, tc.key, len(prefix+tc.left), bad)
		}
	}
}

func TestQueryPathTrailingSeparator(t *testing.T) {
	for _, path := range []string{"Items.", "Items[0].", "Items[0].id.", "\"😀\"."} {
		steps, bad := readQueryPath(path, 0, path)
		if bad != nil || len(steps) == 0 || steps[len(steps)-1].end != len(path)-1 {
			t.Errorf("%q steps %+v failure %+v", path, steps, bad)
		}
	}
}
