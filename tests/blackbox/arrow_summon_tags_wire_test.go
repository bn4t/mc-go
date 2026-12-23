//go:build blackbox

package blackbox

import (
	"slices"
	"testing"

	"mc-go/internal/nbt"
)

func TestArrowSummonTagsWireParity(t *testing.T) {
	runEntityReach(t, "ArrowTagRead", func(m *entityReachProbe) {
		t := m.t
		for i, kind := range []string{"arrow", "spectral_arrow", "trident"} {
			id := m.spawnAt(kind, 2.5+float64(i), -60, `["First","Second","First"]`)
			selector := "@e[type=" + kind + ",limit=1]"
			check := func(want ...string) {
				t.Helper()
				value, present := m.query(id, nil)["Tags"]
				tags, ok := value.(nbt.List)
				if present != (len(want) > 0) || (present && (!ok || tags.Elem != nbt.TagString)) || len(tags.Items) != len(want) {
					t.Errorf("%s Tags=%v want %v", kind, value, want)
				}
				for _, tag := range []string{"First", "Second"} {
					selected := m.witness("if entity @e[type=" + kind + ",tag=" + tag + "]")
					if selected != slices.Contains(want, tag) || selected != slices.Contains(tags.Items, any(tag)) {
						t.Errorf("%s %s selected=%t tags=%v want %v", kind, tag, selected, value, want)
					}
				}
			}
			check("First", "Second")
			m.command("tag " + selector + " remove First")
			check("Second")
			m.command("tag " + selector + " remove Second")
			check()
		}
	})
}
