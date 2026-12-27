package server

import (
	"maps"
	"testing"
)

func TestAdvancementBlockEventIndex(t *testing.T) {
	type hit struct{ id, crit, block, item string }
	placed, used := map[hit]int{}, map[hit]int{}
	for _, meta := range gameAdvs {
		for _, c := range meta.placed {
			if !c.impossible {
				placed[hit{meta.id, c.crit, c.block, ""}]++
			}
		}
		for _, c := range meta.usedOn {
			if c.impossible {
				continue
			}
			for b, ok := range c.blocks {
				for item, present := range c.toolItems {
					if ok && present {
						used[hit{meta.id, c.crit, b, item}]++
					}
				}
			}
		}
	}
	if len(placed) == 0 || len(used) == 0 {
		t.Fatal("incomplete reference definitions")
	}
	index := new(Server).advEvents()
	p, u := map[hit]int{}, map[hit]int{}
	for block, list := range index.place {
		for _, listener := range list {
			p[hit{listener.meta.id, listener.crit, block, ""}]++
		}
	}
	for block, list := range index.use {
		for _, listener := range list {
			for item, ok := range listener.tools {
				if ok {
					u[hit{listener.meta.id, listener.crit, block, item}]++
				}
			}
		}
	}
	if !maps.Equal(placed, p) || !maps.Equal(used, u) {
		t.Fatalf("placed=%d/%d used=%d/%d", len(p), len(placed), len(u), len(used))
	}
}

func TestAdvancementLocationIndex(t *testing.T) {
	s := simulationTestServer(t)
	q := placeSession(t, s, "LocalBiome", -64.1, 160, -64.1)
	loc := func(raw string) locCond { return locCond{crit: raw, conditions: advancementPredicateJSON(t, raw)} }
	cond := []locCond{
		loc(`{"player":{"minecraft:location":{"biomes":["desert","minecraft:desert","plains"]}}}`),
		loc(`{"player":[{"condition":"minecraft:entity_properties","entity":"this","predicate":{"minecraft:location":{"biomes":"desert"}}}]}`),
		loc(`{"player":{"minecraft:location":{"biomes":"desert","dimension":"minecraft:the_nether"}}}`),
		loc(`{"player":{"minecraft:location":{"biomes":"#minecraft:is_overworld"}}}`),
		loc(`{"player":[{"condition":"minecraft:entity_properties","entity":"this","predicate":{"minecraft:location":{"biomes":"desert"}}},{"condition":"minecraft:entity_properties","entity":"this","predicate":{"minecraft:location":{"biomes":"plains"}}}]}`),
		loc(`{"player":{"minecraft:location":{"biomes":"desert"},"minecraft:flags":{"is_sneaking":true}}}`),
		locCond{crit: "free"},
	}
	meta := &advMeta{id: "walk:local", locs: cond, reqs: [][]string{{"later"}}}
	entries := map[string]*advMeta{meta.id: meta}
	events := indexAdvancementEvents(entries)
	if len(events.biome["minecraft:desert"]) != 2 || len(events.biome["minecraft:plains"]) != 1 || len(events.contextual) != 5 {
		t.Fatalf("bad partition of location checks %v, contextual %d", events.biome, len(events.contextual))
	}
	s.advancementPack = &advancementRegistry{entries: entries, events: events}
	d := q.dimension()
	d.biomesMu.Lock()
	d.biomes = map[[3]int]string{}
	for x := -20; x <= -14; x++ {
		for y := 38; y <= 42; y++ {
			for z := -20; z <= -14; z++ {
				d.biomes[[3]int{x, y, z}] = "desert"
			}
		}
	}
	d.biomesMu.Unlock()
	s.fireLocation(q)
	for i, want := range []bool{true, true, false, true, false, false, true} {
		if _, got := q.advCrits[meta.id][cond[i].crit]; got != want {
			t.Fatalf("condition %d granted=%t want %t", i, got, want)
		}
	}
	delete(q.advCrits[meta.id], cond[0].crit)
	q.setPos(8, 160, 8, 0, 0, true)
	s.fireLocation(q)
	if _, got := q.advCrits[meta.id][cond[0].crit]; got {
		t.Fatal("stale biome after crossing columns")
	}
	q.setPos(-64.1, 160, -64.1, 0, 0, true)
	s.fireLocation(q)
	if _, got := q.advCrits[meta.id][cond[0].crit]; !got {
		t.Fatal("listener not restored")
	}
	for _, listener := range new(Server).advEvents().biome["minecraft:desert"] {
		if listener.meta == meta {
			t.Fatal("custom definition escaped the server")
		}
	}
}

func TestAdvancementLocationCompletion(t *testing.T) {
	s := simulationTestServer(t)
	q := placeSession(t, s, "WatchPlace", 0, 160, 0)
	calls := 0
	meta := &advMeta{id: "walk:probe", reqs: [][]string{{"deferred"}}}
	listener := advancementLocationListener{advancementListener{meta, "test"}, func(*Server, *Session) advancementPredicateResult { calls++; return advancementPredicateTrue }}
	s.advancementPack = &advancementRegistry{events: &advancementEvents{contextual: []advancementLocationListener{listener}}}
	q.advDone = map[string]bool{meta.id: true}
	s.fireLocation(q)
	if calls != 0 {
		t.Fatalf("queried %d completed listeners", calls)
	}
	delete(q.advDone, meta.id)
	s.fireLocation(q)
	s.fireLocation(q)
	if calls != 1 {
		t.Fatalf("queried %d listeners after revoke", calls)
	}
}

func BenchmarkAdvancementEvents(b *testing.B) {
	s := New("unused")
	b.Cleanup(func() {
		for _, d := range s.dims {
			d.w.Stop()
		}
	})
	q := &Session{server: s}
	q.dim.Store(s.dims[dimOverworld])
	q.setPos(8, -60, 8, 0, 0, true)
	b.ReportAllocs()
	for b.Loop() {
		s.fireLocation(q)
		s.firePlacedBlock(q, "stone")
		s.fireItemUsedOnBlock(q, "grass_block", "stone")
	}
}
