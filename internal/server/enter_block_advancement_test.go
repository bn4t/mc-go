package server

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"mc-go/internal/data"
	"mc-go/internal/world"
)

func enterBlockAdvancementSession(t testing.TB) (*Server, *Session) {
	t.Helper()
	w := world.New(nil, 1)
	t.Cleanup(w.Stop)
	s := &Server{dims: map[string]*dimension{dimOverworld: {name: dimOverworld, w: w}}}
	sess := &Session{server: s, ver: LatestVersion(), done: make(chan struct{})}
	sess.initOutbound()
	return s, sess
}

func setEnterAdvancementBlock(t testing.TB, sess *Session, name string) {
	t.Helper()
	block, ok := world.BlockStateOf(name, nil)
	if !ok {
		t.Fatalf("unknown block %s", name)
	}
	sess.world().SetBlock(world.Pos{}, block)
}

func TestEnterBlockAdvancementDispatch(t *testing.T) {
	const oak = "minecraft:recipes/transportation/oak_boat"
	const gateway = "minecraft:end/enter_end_gateway"
	for _, variant := range []struct {
		name       string
		overridden bool
	}{{"builtin", false}, {"pack", true}} {
		t.Run(variant.name, func(t *testing.T) {
			s, sess := enterBlockAdvancementSession(t)
			if variant.overridden {
				s.WorldDir = t.TempDir()
				pack := filepath.Join(s.WorldDir, "datapacks", "enter")
				for path, body := range map[string]string{
					"pack.mcmeta": `{"pack":{"min_format":107,"max_format":107,"description":"enter block controls"}}`,
					"data/minecraft/advancement/recipes/transportation/oak_boat.json": `{"criteria":{"on_stone":{"trigger":"minecraft:enter_block","conditions":{"block":"minecraft:stone"}}}}`,
					"data/minecraft/advancement/end/enter_end_gateway.json":           `{"criteria":{"first":{"trigger":"minecraft:enter_block","conditions":{"block":"minecraft:stone"}},"second":{"trigger":"minecraft:enter_block","conditions":{"block":"minecraft:stone"}}},"requirements":[["first","second"]]}`,
					"data/enter/advancement/blocked.json":                             `{"criteria":{"extra":{"trigger":"minecraft:enter_block","conditions":{"block":"minecraft:stone","player":[]}}}}`,
				} {
					path = filepath.Join(pack, path)
					if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(path, []byte(body), 0644); err != nil {
						t.Fatal(err)
					}
				}
				s.loadAdvancementPacks()
				if !s.customAdvancement(oak) || !s.customAdvancement(gateway) || !s.customAdvancement("enter:blocked") {
					t.Fatal("the test pack did not load its replacements and control")
				}
			}

			setEnterAdvancementBlock(t, sess, "water")
			s.fireEnterBlock(sess)
			var wantOrder []string
			for _, adv := range data.RecipeAdvs {
				if variant.overridden && adv.ID == oak {
					continue
				}
				for _, c := range adv.Conds {
					if c.Trigger != "enter_block" || c.Block != "water" {
						continue
					}
					wantOrder = append(wantOrder, adv.ID)
					idx, ok := recipeIndex[strings.TrimPrefix(adv.Recipe, "minecraft:")]
					if !ok || sess.advCrits[adv.ID][c.Name] == 0 || !sess.unlockedRecipes[idx] {
						t.Errorf("water did not complete %s or unlock %s", adv.ID, adv.Recipe)
					}
				}
			}
			s.fireEnterBlock(sess)
			if !slices.Equal(sess.advDirtyOrder, wantOrder) {
				t.Errorf("recipe grant order %v, want %v", sess.advDirtyOrder, wantOrder)
			}
			if variant.overridden && (len(sess.advCrits[oak]) != 0 || sess.unlockedRecipes[recipeIndex["oak_boat"]]) {
				t.Fatal("the replaced recipe inherited the water trigger")
			}

			setEnterAdvancementBlock(t, sess, "end_gateway")
			s.fireEnterBlock(sess)
			if completed := sess.advCrits[gateway]["entered_end_gateway"] != 0; completed == variant.overridden {
				t.Errorf("built-in gateway criterion present=%t with override=%t", completed, variant.overridden)
			}
			if !variant.overridden {
				return
			}

			setEnterAdvancementBlock(t, sess, "stone")
			s.fireEnterBlock(sess)
			criteria := s.gameAdvTable()[gateway].enters
			if len(criteria) != 2 || len(sess.advCrits[gateway]) != 1 || sess.advCrits[gateway][criteria[0].crit] == 0 {
				t.Errorf("replacement criteria order %v produced %v", criteria, sess.advCrits[gateway])
			}
			if sess.advCrits[oak]["on_stone"] == 0 || len(sess.advCrits["enter:blocked"]) != 0 {
				t.Errorf("custom grants %v, unsupported predicate grants %v", sess.advCrits[oak], sess.advCrits["enter:blocked"])
			}
		})
	}
}

func BenchmarkEnterBlockAdvancement(b *testing.B) {
	for _, block := range []string{"air", "water"} {
		b.Run(block, func(b *testing.B) {
			s, sess := enterBlockAdvancementSession(b)
			setEnterAdvancementBlock(b, sess, block)
			s.fireEnterBlock(sess)
			b.ReportAllocs()
			for b.Loop() {
				s.fireEnterBlock(sess)
			}
		})
	}
}
