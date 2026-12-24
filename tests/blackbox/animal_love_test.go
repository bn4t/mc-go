package blackbox

import (
	"slices"
	"testing"
)

// Check the native types and presence too. In particular, an expired
// timer can retain a reference, including an explicitly all-zero UUID.
func checkAnimalLove(t *testing.T, tag map[string]any, ticks int32, want []int32) {
	t.Helper()
	cause, found := tag["LoveCause"]
	words, valid := cause.([]int32)
	if tag["InLove"] != ticks || found != (want != nil) || found && !valid || !slices.Equal(words, want) {
		t.Fatalf("InLove=%#v LoveCause=%#v, want %d and %#v", tag["InLove"], cause, ticks, want)
	}
}
