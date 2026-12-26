package server

import (
	"crypto/sha256"
	"fmt"
	"slices"
	"testing"

	"mc-go/internal/world"
)

func TestItemDefaultMembership(t *testing.T) {
	// Sorted protocol ID and component names from all 26.2 item reports.
	const want = "1c6d0ce5e5191d08946268c6be15172777bb64b57aa831f4a04f6cc48da81600"
	var keys []string
	for key, ranges := range itemComponentRanges {
		keys = append(keys, key)
		prev := int32(-1)
		for _, span := range ranges {
			if span.first <= prev || span.last < span.first || int(span.last) >= len(world.ItemIDs) {
				t.Errorf("%s invalid ranges %v", key, ranges)
			}
			prev = span.last
		}
	}
	slices.Sort(keys)
	h := sha256.New()
	count := 0
	for id := range len(world.ItemIDs) {
		for _, key := range keys {
			if defaultItemComponent(int32(id), key) {
				count++
				fmt.Fprintln(h, id, key)
			}
		}
	}
	if got := fmt.Sprintf("%x", h.Sum(nil)); got != want || count != 19356 || len(world.ItemIDs) != 1537 || len(keys) != 59 {
		t.Fatalf("components for %d items, %d keys, %d defaults, digest %s", len(world.ItemIDs), len(keys), count, got)
	}
}

func TestContainerLockComponentPresence(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	for _, q := range []struct {
		field, input string
		allow        bool
	}{
		{"custom_name", "stick", false},
		{"custom_name", `stick[custom_name="Open"]`, true},
		{"max_stack_size", "stick", true},
		{"max_stack_size", "stick[!max_stack_size]", false},
		{"max_damage", "diamond_sword", true},
		{"max_damage", "paper[max_stack_size=1,max_damage=8]", true},
		{"max_damage", "diamond_sword[!max_damage]", false},
		{"unbreakable", "stick", false},
		{"unbreakable", "stick[unbreakable={}]", true},
		{"repair_cost", "paper", true},
		{"repair_cost", "paper[!repair_cost]", false},
	} {
		it, _, ok := s.parseItemStack([]string{q.input}, 1)
		if !ok {
			t.Errorf("bad stack %s", q.input)
			continue
		}
		lock := s.decodeContainerLock(map[string]any{"predicates": map[string]any{q.field: map[string]any{"ignored": int32(1)}}})
		if lock.matches(s, it) != q.allow || lock.matches(s, ItemStack{}) {
			t.Errorf("%s with %s, lock %v", q.field, q.input, lock)
		}
	}
}
