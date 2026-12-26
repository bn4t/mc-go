package server

import (
	"math"
	"reflect"
	"slices"
	"testing"

	"mc-go/internal/world"
)

// The emit orders below were captured from a vanilla 26.2 server: join
// (four ticked time stats), then a dirt drop adds drop+dropped entries.
// They pin the HashSet-copy → Object2IntOpenHashMap emit model.
func TestStatEmitOrder(t *testing.T) {
	ids := CustomStatIDs
	tsr := statKey{statCustom, ids["time_since_rest"]}
	pt := statKey{statCustom, ids["play_time"]}
	tsd := statKey{statCustom, ids["time_since_death"]}
	twt := statKey{statCustom, ids["total_world_time"]}
	drop := statKey{statCustom, ids["drop"]}
	dirtItem, ok := world.ItemID("dirt")
	if !ok {
		t.Fatal("dirt item id missing")
	}
	dirt := statKey{statDropped, dirtItem}

	// Join: the four time stats award in tick order.
	got := statEmitOrder([]statKey{pt, twt, tsd, tsr})
	want := []statKey{tsr, pt, tsd, twt}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("join order %v, want %v", got, want)
	}

	// After a drop: tsd entered the dirty set on tick one, the drop
	// stats much later — the shared HashSet bucket keeps tsd ahead of
	// dirt, and that feeds the collision probe.
	got = statEmitOrder([]statKey{pt, twt, tsd, tsr, drop, dirt})
	want = []statKey{tsr, dirt, pt, tsd, twt, drop}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("drop order %v, want %v", got, want)
	}
}

// The first two replies straddle the initial 24-entry limit. Sending
// 197 entries and asking for ten more also detects losing the retained
// hash buckets when the dirty set is cleared.
func TestStatTableGrowth(t *testing.T) {
	item := func(id int32) statKey { return statKey{statDropped, id} }
	play := statKey{statCustom, 1}
	worldTime := statKey{statCustom, 2}
	death := statKey{statCustom, 3}
	rest := statKey{statCustom, 4}
	drop := statKey{statCustom, 24}
	var store statStore
	batch := func(n, offset int) []statKey {
		keys := []statKey{play, worldTime, death, rest, drop}
		for i := range n {
			keys = append(keys, item(int32(1+(i*17+offset)%227)))
		}
		return store.emitOrder(keys)
	}
	check := func(got, want []statKey) {
		t.Helper()
		if !slices.Equal(got, want) {
			t.Fatalf("stat order %v, want %v", got, want)
		}
	}
	check(batch(19, 0), []statKey{
		item(137), rest, item(171), item(52), item(69), item(205),
		item(154), play, item(63), death, item(18), item(46),
		worldTime, item(1), item(12), item(35), item(86), item(80),
		drop, item(222), item(29), item(188), item(103), item(120),
	})
	check(batch(20, 0), []statKey{
		rest, item(137), item(97), item(171), item(52), play,
		item(63), item(46), item(1), item(86), item(29), item(222),
		drop, item(120), item(69), item(205), item(154), death,
		item(18), worldTime, item(12), item(35), item(188), item(80),
		item(103),
	})
	batch(192, 0)
	check(batch(5, 23), []statKey{rest, item(75), play, death, item(92), item(41), item(24), item(58), worldTime, drop})
}

func TestStatIncrementCeiling(t *testing.T) {
	sess := &Session{server: &Server{}}
	key := statKey{statDropped, 1}
	sess.setStat(key.category, key.id, math.MaxInt32-4)
	for i, want := range []int32{math.MaxInt32 - 1, math.MaxInt32, math.MaxInt32} {
		sess.addStat(key.category, key.id, 3)
		if got := sess.stats.counts[key]; got != want {
			t.Fatalf("drop %d value %d, want %d", i, got, want)
		}
	}
	for _, start := range []int32{math.MinInt32, -7, -3, -1} {
		sess.setStat(key.category, key.id, start)
		sess.addStat(key.category, key.id, 3)
		if got := sess.stats.counts[key]; got != start+3 {
			t.Fatalf("counter %d after three items = %d, want %d", start, got, start+3)
		}
	}
	if len(sess.stats.dirtyOrder) != 1 || len(sess.stats.insertOrder) != 1 {
		t.Fatal("repeated drop added duplicate keys")
	}
}
