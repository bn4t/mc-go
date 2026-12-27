package server

import (
	"slices"
	"testing"
)

func TestHelpArgumentResolution(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	for _, tc := range []struct {
		topic    string
		children []string
	}{
		{"teleport @s", nil},
		{"teleport @s 1 2 3", []string{"rotation", "facing"}},
		{"teleport @s 1 2 3 stone", nil},
		{"data get block 1 -59 3", []string{"path"}},
		{"data get block ^ ~ ~", []string{"targetPos"}},
		{"msg @e", []string{"targets"}},
		{"msg @s", []string{"message"}},
		{"setblock 1 2 3 oak_log[axis=bad]", []string{"block"}},
		{"tick rate 0", []string{"rate"}},
		{"tick rate 1", nil},
	} {
		words := splitCommandArgs(tc.topic)
		root, ok := helpRoot(words[0], 4)
		if !ok {
			t.Fatalf("missing root %q", words[0])
		}
		last, _ := s.helpDescendant(root, tc.topic, len(words[0]))
		var names []string
		for _, b := range last.children {
			names = append(names, b.name)
		}
		if !slices.Equal(names, tc.children) {
			t.Errorf("%q children %v, want %v", tc.topic, names, tc.children)
		}
	}
}

func TestHelpLineResult(t *testing.T) {
	for n := 0; n <= 3; n++ {
		r := helpReply([]string{"/a", "/b", "/c"}[:n])
		if !r.hasResult || r.result != n || r.outcome != commandSucceeded {
			t.Fatalf("lines %d result %d explicit %t outcome %v", n, r.result, r.hasResult, r.outcome)
		}
	}
}
