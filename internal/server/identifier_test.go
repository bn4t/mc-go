package server

import "testing"

func TestJavaIdentifierNamespaces(t *testing.T) {
	for raw, want := range map[string]string{
		"": "minecraft:", ":": "minecraft:", ":entry": "minecraft:entry",
		"..": "minecraft:..", "..:entry": "", "..:": "", "..:..": "",
		".:entry": ".:entry", "...:entry": "...:entry", "test:..": "test:..",
		"demo:folder/entry": "demo:folder/entry", "bad:name:extra": "", "A:entry": "", "name:Upper": "", "not allowed": "",
	} {
		valid := want != ""
		if got := validJavaIdentifier(raw); got != valid {
			t.Errorf("identifier %q validity %t", raw, got)
		}
		if got, ok := jigsawIdentifier(raw); ok != valid || got != want {
			t.Errorf("jigsaw %q returned %q, %t", raw, got, ok)
		}
		// A blank structure name clears the template selection.
		if raw == "" {
			want = ""
		}
		if got := structureName(raw); got != want {
			t.Errorf("structure name %q returned %q", raw, got)
		}
	}
}
