package server

import (
	"strings"
	"testing"

	"mc-go/internal/data"
	"mc-go/internal/world"
)

func TestMobLootNamedDraws(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	s.randomSequences.defaults = randomSequenceSeed{salt: -17, omitWorldSeed: true, omitID: true}
	// Interleave a public sample after each roll, as in TestLootParity.
	// The two excluded deaths leave the table at its current position.
	for i, tc := range []struct {
		kind, item  string
		count, next int32
	}{
		{"pig", "porkchop", 1, 773369},
		{"pig", "porkchop", 3, 844966},
		{"pig", "", 0, 799312},
		{"pig", "cooked_porkchop", 1, 412649},
		{"zombie", "", 0, 773369},
		{"zombie", "rotten_flesh", 2, 844966},
		{"zombie", "rotten_flesh", 2, 305450},
		{"zombie", "rotten_flesh", 1, 817064},
		{"zombie", "rotten_flesh", 2, 594850},
		{"zombie", "rotten_flesh", 2, 417551},
		{"spider", "", 0, 773369},
		{"spider", "string", 2, 844966},
		{"spider", "string", 2, 305450},
		{"spider", "string", 1, 817064},
		{"pig", "porkchop", 3, 594850},
		{"pig", "porkchop", 4, 722458},
		{"pig", "porkchop", 6, 678601},
		{"pig", "porkchop", 4, 808486},
		{"pig", "porkchop", 2, 215793},
		{"pig", "porkchop", 5, 870472},
		{"pig", "porkchop", 5, 41379},
		{"pig", "porkchop", 2, 612186},
		{"pig", "porkchop", 6, 792613},
		{"pig", "porkchop", 4, 665625},
		{"pig", "", 0, 472965},
	} {
		id := "minecraft:entities/" + tc.kind
		e := &Entity{Type: mustEntityType(tc.kind)}
		looting := int32(0)
		if i >= 14 && i < 24 {
			looting = 3
		}
		var got []ItemStack
		if i != 2 && i != 24 {
			got = s.rollMobLoot(e, tc.kind, i == 1 || i == 3 || looting > 0, looting, i == 3)
		}
		if tc.count == 0 && len(got) != 0 || tc.count > 0 && (len(got) != 1 || got[0] != (ItemStack{ID: world.ItemIDs[tc.item], Count: tc.count})) {
			t.Errorf("death %d %s: %v, want %d %s", i+1, tc.kind, got, tc.count, tc.item)
		}
		if n := s.drawRandomSequence(id, 1000000); n != tc.next {
			t.Fatalf("death %d %s next %d want %d", i+1, id, n, tc.next)
		}
	}
	if len(s.randomSequences.streams) != 3 || s.randomSequences.revision != 48 {
		t.Fatalf("expected three streams, 23 table draws and 25 samples, got %d %d", len(s.randomSequences.streams), s.randomSequences.revision)
	}
}

func TestMobLootSequenceRegistration(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	var species, nonempty int
	for table, def := range data.LootTables() {
		name, found := strings.CutPrefix(table, "entities/")
		if !found || strings.Contains(name, "/") {
			continue
		}
		species++
		if len(asList(def["pools"])) != 0 {
			nonempty++
		}
		if got := def["random_sequence"]; got != "minecraft:"+table {
			t.Errorf("%s sequence %v", name, got)
		}
	}
	if species != 93 || nonempty != 63 {
		t.Fatalf("entity table inventory: %d roots, %d with pools", species, nonempty)
	}
	// An ordinary pillager does not qualify for the captain pool.
	e := &Entity{Type: mustEntityType("pillager")}
	if got := s.rollMobLoot(e, "pillager", false, 0, false); len(got) != 0 {
		t.Fatalf("noncaptain got %v", got)
	}
	if s.randomSequences.streams["minecraft:entities/pillager"] == nil || s.randomSequences.revision != 0 {
		t.Fatal("an eligible table without a draw must register without dirtying the save")
	}
}
