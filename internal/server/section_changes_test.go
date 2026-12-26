package server

import (
	"slices"
	"testing"

	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

func TestSectionChangesFullRange(t *testing.T) {
	var c sectionChanges
	for i := range 4096 {
		local := uint16((i*193 + 927) & 4095)
		if c.has(local) {
			t.Fatalf("already pending %03x", local)
		}
		c.add(local)
		c.add(local)
		if c.count != i+1 || !c.has(local) {
			t.Fatalf("after %03x count %d", local, c.count)
		}
	}
	check := func(keep func(uint16) bool) {
		t.Helper()
		seen := [4096]bool{}
		positions := c.positions()
		if len(positions) != c.count {
			t.Fatalf("emitted %d of %d", len(positions), c.count)
		}
		for i, p := range positions {
			if p >= 4096 || seen[p] || p == 0 && i != 0 {
				t.Fatalf("entry %d invalid %03x", i, p)
			}
			seen[p] = true
		}
		for i, found := range seen {
			p := uint16(i)
			if found != keep(p) || c.has(p) != found {
				t.Fatalf("local %03x present %v emitted %v", p, c.has(p), found)
			}
		}
	}
	check(func(uint16) bool { return true })
	for i := 0; i < 4096; i += 3 {
		p := uint16(i)
		if !c.remove(p) || c.remove(p) {
			t.Fatalf("removing %03x", p)
		}
	}
	check(func(p uint16) bool { return p%3 != 0 })
	for i := 4095; i >= 0; i-- {
		c.remove(uint16(i))
	}
	if c.count != 0 || len(c.positions()) != 0 {
		t.Fatalf("drained count %d", c.count)
	}
}

func TestSectionChangeCollisionRemoval(t *testing.T) {
	// Select a probe run that crosses the end of the initial table.
	var keys []uint16
	for i := 1; i < 4096 && len(keys) < 12; i++ {
		if fastutilMix(int32(i))&31 == 30 {
			keys = append(keys, uint16(i))
		}
	}
	if len(keys) != 12 {
		t.Fatal(keys)
	}
	var c sectionChanges
	for _, k := range keys {
		c.add(k)
	}
	order := c.positions()
	for i := len(keys) - 1; i >= 0; i-- {
		c.add(keys[i])
	}
	if !slices.Equal(order, c.positions()) {
		t.Fatal("duplicate writes moved entries")
	}
	for _, k := range []uint16{keys[1], keys[0], keys[7], keys[11]} {
		if !c.remove(k) {
			t.Fatalf("missing %03x", k)
		}
		keys = slices.DeleteFunc(keys, func(x uint16) bool { return x == k })
		for _, v := range keys {
			if !c.has(v) {
				t.Fatalf("removal of %03x hid %03x", k, v)
			}
		}
	}
}

func TestFrozenSectionWaitsForPlayerFrame(t *testing.T) {
	s := simulationTestServer(t)
	s.clock.setFrozen(true)
	d := s.dims[dimOverworld]
	r := entityViewer(t, s, 776, "FrozenSection")
	r.queued = map[[2]int]bool{{0, 0}: true}
	r.sent = map[[2]int]bool{{0, 0}: true}
	s.ticking.Store(true)
	defer s.ticking.Store(false)
	s.simulationAction(func() {
		ids := r.ids()
		read := func() []int32 {
			var out []int32
			for _, p := range entityPackets(t, r) {
				switch p.id {
				case ids.PlayUpdateLight, ids.PlayBlockUpdateCB, ids.PlaySectionBlocksUpdate:
					out = append(out, p.id)
				}
			}
			return out
		}
		sec := (-60 - d.minY) >> 4
		d.lightDirty = map[[2]int]map[int]bool{{0, 0}: {sec: true}}
		for _, x := range []int{3, 2, 3} {
			pos := world.Pos{X: x, Y: -60, Z: 4}
			d.w.SetBlock(pos, world.Stone)
			s.broadcastBlockState(d, pos, world.Stone)
			s.tickFrozenLoopOwned(false)
			if got := read(); len(got) != 0 {
				t.Fatalf("early updates at %d = %x", x, got)
			}
		}
		s.tickFrozenLoopOwned(true)
		if got, want := read(), []int32{ids.PlayUpdateLight, ids.PlaySectionBlocksUpdate}; !slices.Equal(got, want) {
			t.Fatalf("first frame %x, want %x", got, want)
		}
		s.tickFrozenLoopOwned(true)
		if got := read(); len(got) != 0 {
			t.Fatalf("second frame %x", got)
		}
	})
}

func TestSectionChangeSelectiveFlush(t *testing.T) {
	s := simulationTestServer(t)
	d := s.dims[dimOverworld]
	viewer := entityViewer(t, s, 776, "PartialFlush")
	viewer.queued = map[[2]int]bool{{-1, -1}: true}
	s.ticking.Store(true)
	defer s.ticking.Store(false)
	s.simulationAction(func() {
		base := world.Pos{X: -16, Y: -48, Z: -16}
		next := base
		next.X++
		stone, _ := world.BlockStateOf("stone", nil)
		for _, pos := range []world.Pos{base, next, base} {
			s.setSilentBlock(d, pos, stone)
			s.broadcastBlockState(d, pos, stone)
		}
		key, zero := blockChangeSlot(d, base)
		_, other := blockChangeSlot(d, next)
		if zero != 0 || s.dirtyBlocks[key].count != 2 {
			t.Fatalf("section %v local %d set %v", key, zero, s.dirtyBlocks[key])
		}
		read := func(want world.Pos) {
			t.Helper()
			packets := entityPackets(t, viewer)
			if len(packets) != 1 || packets[0].id != viewer.ids().PlayBlockUpdateCB {
				t.Fatalf("want block update for %v, got %v", want, packets)
			}
			r := protocol.NewPacketReader(packets[0].data)
			x, y, z, err := r.Position()
			v, e := r.VarInt()
			if err != nil || e != nil || int(x) != want.X || int(y) != want.Y || int(z) != want.Z || v != int32(stone) || r.Remaining() != 0 {
				t.Fatalf("update %x, want stone at %v", packets[0].data, want)
			}
		}
		s.flushBlockStateAt(d, base)
		s.flushBlockStateAt(d, base)
		read(base)
		if s.dirtyBlocks[key].has(zero) || !s.dirtyBlocks[key].has(other) {
			t.Fatalf("remaining %v", s.dirtyBlocks[key])
		}
		s.blockChangesFlushStep()
		read(next)
		s.flushBlockStateAt(d, next)
		if s.dirtyBlocks[key].has(other) || len(entityPackets(t, viewer)) != 0 {
			t.Fatal("drained update repeated")
		}
	})
}
