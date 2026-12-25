package server

import (
	"slices"
	"strings"
	"testing"

	"mc-go/internal/data"
	"mc-go/internal/world"
)

// Exercise every bundled entity root with and without the player gates.
// A trial that encounters an unhandled predicate or function must not be
// confused with a valid roll that happens to drop nothing.
func TestEntityLootDataTables(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	for key, def := range data.LootTables() {
		name, ok := strings.CutPrefix(key, "entities/")
		if !ok || strings.Contains(name, "/") {
			continue
		}
		_, rng := s.namedLootTrial(def)
		if rng == nil {
			t.Fatalf("missing stream %s", name)
		}
		mob := &Entity{}
		if id, found := EntityTypeID(name); found {
			mob.Type = id
		}
		for _, facts := range []mobLootContext{
			{victim: mob},
			{victim: mob, byPlayer: true, smelt: true, looting: 3, attacker: "skeleton"},
			{victim: mob, byPlayer: true, looting: 1, attacker: "frog", variant: "cold"},
		} {
			c := lootFillCtx{r: rng, mob: &facts}
			for i := 0; i < 32; i++ {
				stacks, ok := c.roll(def, "")
				if !ok {
					t.Errorf("unhandled %s trial %d byPlayer=%t looting=%d", name, i, facts.byPlayer, facts.looting)
					break
				}
				for _, item := range stacks {
					if item.Empty() || item.Count > maxStackOfID(item.ID) {
						t.Fatalf("%s invalid stack %d x%d", name, item.ID, item.Count)
					}
				}
			}
		}
	}
	// The generated alphabetical tag remains the membership authority.
	copies := slices.Clone(data.CreeperLootDiscs)
	slices.Sort(copies)
	if !slices.Equal(copies, data.ItemTags["creeper_drop_music_discs"]) || slices.Equal(data.CreeperLootDiscs, copies) {
		t.Fatal("expanded disc tag order lost")
	}
}

func TestSheepLootAlternatives(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	for i, color := range loomDyeNames {
		e := &Entity{Type: mustEntityType("sheep"), Color: int8(i)}
		blocks := s.rollMobLoot(e, "sheep", false, 0, false)
		want := ItemStack{ID: world.ItemIDs[color+"_wool"], Count: 1}
		if len(blocks) != 2 || blocks[0].ID != world.ItemIDs["mutton"] || blocks[1] != want {
			t.Fatalf("%s drops %v", color, blocks)
		}
		e.Sheared = true
		blocks = s.rollMobLoot(e, "sheep", false, 0, false)
		if len(blocks) != 1 || blocks[0].ID != world.ItemIDs["mutton"] {
			t.Fatalf("shorn %s drops %v", color, blocks)
		}
	}
	if len(s.randomSequences.streams) != 1 || s.randomSequences.streams["minecraft:entities/sheep"] == nil {
		t.Fatal("nested wool table created an independent stream")
	}
}

func TestMobLootConditionalEntries(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	s.randomSequences.defaults = randomSequenceSeed{salt: -17, omitWorldSeed: true, omitID: true}
	for _, tc := range []struct {
		name, item  string
		count, next int32
	}{
		{"witch", "stick", 2, 799312},
		{"skeleton", "bone", 2, 741471},
		{"iron_golem", "iron_ingot", 5, 741471},
		{"zombified_piglin", "gold_nugget", 1, 741471},
	} {
		drops := s.rollMobLoot(&Entity{Type: mustEntityType(tc.name)}, tc.name, false, 0, false)
		if !slices.Contains(drops, ItemStack{ID: world.ItemIDs[tc.item], Count: tc.count}) {
			t.Fatalf("%s missing %s x%d", tc.name, tc.item, tc.count)
		}
		if v := s.drawRandomSequence("minecraft:entities/"+tc.name, 1000000); v != tc.next {
			t.Fatalf("%s sequence %d want %d", tc.name, v, tc.next)
		}
	}
}
