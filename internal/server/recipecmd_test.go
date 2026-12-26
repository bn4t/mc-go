package server

import (
	"mc-go/internal/protocol"
	"testing"
)

func TestRecipeCommandDisplays(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	a := placeSession(t, s, "PagesEast", .5, 70, .5)
	b := placeSession(t, s, "PagesWest", 5.5, 70, .5)
	for _, sess := range []*Session{a, b} {
		for len(sess.sendCh) > 0 {
			<-sess.sendCh
		}
	}
	// Each book changes independently. One recipient can keep the old
	// seen bit when the other receives a previously unknown recipe.
	idx := recipeIndex["map_cloning"]
	check := func(verb, who string, result int, receivers ...*Session) {
		t.Helper()
		var outcome reply
		s.simulationAction(func() { outcome = s.runRecipe(a.getName(), []string{verb, who, "minecraft:map_cloning"}) })
		if !outcome.hasResult || outcome.result != result || outcome.opsEcho != (result != 0) {
			t.Fatalf("%s %s: result %d, echo %t", verb, who, outcome.result, outcome.opsEcho)
		}
		for _, sess := range []*Session{a, b} {
			expected := 0
			for _, dst := range receivers {
				if sess == dst {
					expected++
				}
			}
			if len(sess.sendCh) != expected {
				t.Fatalf("%s %s: %s got %d deltas, want %d", verb, who, sess.getName(), len(sess.sendCh), expected)
			}
			if expected == 0 {
				continue
			}
			packet := materializeOutboundPacket(t, sess, <-sess.sendCh)
			reader := protocol.NewPacketReader(packet.data)
			n, e := reader.VarInt()
			if e != nil || n != 8 {
				t.Fatalf("display count %d, %v", n, e)
			}
			if verb == "give" {
				if packet.id != IDPlayRecipeBookAdd || packet.data[len(packet.data)-1] != 0 {
					t.Fatal("wrong grant")
				}
			} else {
				if packet.id != IDPlayRecipeBookRemove {
					t.Fatal("wrong removal")
				}
				for j := range n {
					id, err := reader.VarInt()
					if err != nil || id != displayIDs[idx]+j {
						t.Fatalf("entry %d id %d", j, id)
					}
				}
				if reader.Remaining() != 0 {
					t.Fatal("trailing removal data")
				}
			}
		}
	}
	check("give", "@a[name=PagesEast]", 8, a)
	a.recipesMu.Lock()
	a.seenRecipes = map[int32]bool{int32(idx): true}
	a.recipesMu.Unlock()
	check("give", "@a", 8, b)
	check("give", "@a", 0)
	if !a.seenRecipes[int32(idx)] || b.seenRecipes[int32(idx)] {
		t.Fatal("changed the wrong highlights")
	}
	check("take", "@a", 16, a, b)
	check("take", "@a", 0)
	if a.seenRecipes[int32(idx)] || b.seenRecipes[int32(idx)] {
		t.Fatal("forgotten book entries remain seen")
	}
	check("give", "@e[type=player]", 16, a, b)
}
