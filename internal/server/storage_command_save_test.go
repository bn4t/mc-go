package server

import (
	"testing"

	"mc-go/internal/world"
)

func TestStorageCommandThenMenuSave(t *testing.T) {
	for _, kind := range []string{"hopper", "furnace"} {
		t.Run(kind, func(t *testing.T) {
			s, p, h := savedTimerFixture(t)
			d := s.dims[dimOverworld]
			q := p
			q.X--
			s.setBlockAndBroadcast(dimOverworld, q, world.BlockStateMust("furnace"))
			f := s.furnaceAt(d, q)
			iron := ItemStack{ID: world.ItemIDs["raw_iron"], Count: 4}
			coal := ItemStack{ID: world.ItemIDs["coal"], Count: 3}
			stone := ItemStack{ID: world.ItemIDs["stone"], Count: 12}
			apple := ItemStack{ID: world.ItemIDs["apple"], Count: 2}
			f.writeSlot(furnaceInput, iron)

			// Change live slots after capture but before the first save is acknowledged.
			started, resume := nativeSaveBarrier(t, s)
			done := make(chan error, 1)
			go func() { done <- s.SaveWorld() }()
			joinPrepTestWait(t, started, "initial save")
			s.simulationAction(func() {
				s.storageTickStep()
				s.writeItemBlock(d, p, 0, stone)
				s.writeItemBlock(d, p, 1, apple)
				s.writeItemBlock(d, q, furnaceFuel, coal)
				more := iron
				more.Count = 9
				s.writeItemBlock(d, q, furnaceInput, more)
			})
			resume()
			if err := compactSaveWait(t, done); err != nil {
				t.Fatal(err)
			}
			saveAndRead := func() (*hopperData, *furnaceData) {
				t.Helper()
				if err := s.SaveWorld(); err != nil {
					t.Fatal(err)
				}
				next := nativeSaveTestServer(t)
				next.WorldDir = s.WorldDir
				if err := next.LoadWorld(); err != nil {
					t.Fatal(err)
				}
				nd := next.dims[dimOverworld]
				return next.hopperAt(nd, p), next.furnaceAt(nd, q)
			}
			h2, f2 := saveAndRead()
			if h.cooldown != 99 || h.slots[0].Count != 12 || h.slots[1].Count != 2 || f.slots[furnaceInput].Count != 9 || f.slots[furnaceFuel].Count != 3 {
				t.Fatal("command lost from live inventory", h, f)
			}
			if h2.cooldown != 100 || !h2.slots[0].Empty() || !h2.slots[1].Empty() || f2.slots[furnaceInput].Count != 4 || !f2.slots[furnaceFuel].Empty() {
				t.Fatal("command unexpectedly committed", h2, f2)
			}

			// An ordinary player edit in either menu commits the entire column.
			sess := &Session{server: s}
			if kind == "hopper" {
				sess.window = &openWindow{hopper: h, dim: d, pos: p}
				sess.setMenuStack(1, stone)
			} else {
				sess.window = &openWindow{kind: f.kind, furnace: f, dim: d, pos: q}
				sess.setMenuStack(furnaceFuel, ItemStack{})
			}
			h2, f2 = saveAndRead()
			if h2.cooldown != 99 {
				t.Fatalf("menu cooldown %d", h2.cooldown)
			}
			for i, it := range h.slots {
				if !menuRemoteStackEqual(h2.slots[i], it) {
					t.Fatalf("hopper %d saved %+v live %+v", i, h2.slots[i], it)
				}
			}
			for i, it := range f.slots {
				if !menuRemoteStackEqual(f2.slots[i], it) {
					t.Fatalf("furnace %d saved %+v live %+v", i, f2.slots[i], it)
				}
			}
		})
	}
}
