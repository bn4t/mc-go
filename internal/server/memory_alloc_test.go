package server

import (
	"bytes"
	"sync"
	"testing"
	"unsafe"

	"mc-go/internal/event"
	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

func TestCompactStructSizes(t *testing.T) {
	if got := unsafe.Sizeof(UseCooldownPatch{}); got > 24 {
		t.Fatalf("sizeof(UseCooldownPatch) = %d, want <= 24", got)
	}
	if got := unsafe.Sizeof(ItemStack{}); got > 768 {
		t.Fatalf("sizeof(ItemStack) = %d, want <= 768", got)
	}
	if got := unsafe.Sizeof(blockLightSection{}); got > 2056 {
		t.Fatalf("sizeof(blockLightSection) = %d, want <= 2056", got)
	}
	t.Logf("sizes: ItemStack=%d Session=%d Entity=%d playerPersist=%d blockLightSection=%d UseCooldownPatch=%d",
		unsafe.Sizeof(ItemStack{}), unsafe.Sizeof(Session{}), unsafe.Sizeof(Entity{}),
		unsafe.Sizeof(playerPersist{}), unsafe.Sizeof(blockLightSection{}), unsafe.Sizeof(UseCooldownPatch{}))
}

func TestBlockLightGridNibbleParity(t *testing.T) {
	var g blockLightGrid
	if g.len() != 0 || g.get(world.Pos{X: -1, Y: -64, Z: -1}) != 0 {
		t.Fatal("empty grid mismatch")
	}
	// Exercise even and odd indices sharing bytes, including negative coords.
	type sample struct {
		p world.Pos
		v uint8
	}
	samples := []sample{
		{world.Pos{X: -16, Y: -64, Z: -16}, 15},
		{world.Pos{X: -15, Y: -64, Z: -16}, 7},
		{world.Pos{X: -16, Y: -49, Z: -1}, 1},
		{world.Pos{X: -15, Y: -49, Z: -1}, 14},
		{world.Pos{X: 0, Y: 0, Z: 0}, 9},
		{world.Pos{X: 1, Y: 0, Z: 0}, 12},
		{world.Pos{X: 14, Y: 15, Z: 15}, 3},
		{world.Pos{X: 15, Y: 15, Z: 15}, 15},
	}
	for _, s := range samples {
		g.set(s.p, s.v)
	}
	if g.len() != len(samples) {
		t.Fatalf("len=%d want %d", g.len(), len(samples))
	}
	for _, s := range samples {
		if got := g.get(s.p); got != s.v {
			t.Fatalf("get(%v)=%d want %d", s.p, got, s.v)
		}
	}
	// Overwriting an already lit cell must preserve lit count and sibling nibble.
	g.set(samples[0].p, 4)
	if g.len() != len(samples) || g.get(samples[0].p) != 4 || g.get(samples[1].p) != 7 {
		t.Fatalf("overwrite corrupted count or sibling: len=%d a=%d b=%d",
			g.len(), g.get(samples[0].p), g.get(samples[1].p))
	}
	samples[0].v = 4

	// Verify copySection matches reference blockSectionArray byte-for-byte.
	w := world.New(event.New(), 2)
	t.Cleanup(w.Stop)
	d := testOverworld(w)
	d.blockLight = g
	for _, tc := range []struct{ cx, cz, sec int }{{-1, -1, 0}, {0, 0, 4}} {
		want := blockSectionArray(d, tc.cx, tc.cz, tc.sec)
		var got [2048]byte
		if !d.blockLight.copySection(tc.cx, tc.cz, (d.minY>>4)+tc.sec, &got) {
			t.Fatalf("copySection(%d,%d,%d) returned false", tc.cx, tc.cz, tc.sec)
		}
		if !bytes.Equal(got[:], want) {
			t.Fatalf("copySection(%d,%d,%d) wire mismatch", tc.cx, tc.cz, tc.sec)
		}
	}
	if secs := d.blockLight.litSectionsInto(-1, -1, nil); len(secs) != 1 || secs[0] != -4 {
		t.Fatalf("litSectionsInto(-1,-1)=%v want [-4]", secs)
	}

	// Setting to 0 deletes cleanly without disturbing sibling nibble.
	g.set(samples[0].p, 0)
	if g.get(samples[0].p) != 0 || g.get(samples[1].p) != 7 || g.len() != len(samples)-1 {
		t.Fatalf("set-zero mismatch: len=%d a=%d b=%d", g.len(), g.get(samples[0].p), g.get(samples[1].p))
	}
	if g.del(samples[0].p) {
		t.Fatal("double delete reported true")
	}
	for _, s := range samples[1:] {
		if !g.del(s.p) {
			t.Fatalf("del(%v) returned false", s.p)
		}
	}
	if g.len() != 0 || len(g.secs) != 0 {
		t.Fatalf("grid not reclaimed after clearing: len=%d secs=%d", g.len(), len(g.secs))
	}
}

func referencePalettedContainer(vals []int32, entries, minIndirectBits int) []byte {
	var b protocol.Buffer
	single := len(vals) > 0
	for _, v := range vals[1:] {
		if v != vals[0] {
			single = false
			break
		}
	}
	if single {
		b.Byte(0)
		b.VarInt(vals[0])
		return b.Bytes()
	}
	var palette []int32
	index := map[int32]int{}
	for _, v := range vals {
		if _, ok := index[v]; !ok {
			index[v] = len(palette)
			palette = append(palette, v)
		}
	}
	if len(palette) == 1 {
		b.Byte(0)
		b.VarInt(palette[0])
		return b.Bytes()
	}
	bpe := minIndirectBits
	for (1 << bpe) < len(palette) {
		bpe++
	}
	maxIndirect := 8
	if entries == 64 {
		maxIndirect = 3
	}
	if bpe > maxIndirect {
		bits := 15
		if entries == 64 {
			bits = 7
		}
		b.Byte(byte(bits))
		writePackedLongs(&b, vals, nil, bits)
		return b.Bytes()
	}
	b.Byte(byte(bpe))
	b.VarInt(int32(len(palette)))
	for _, p := range palette {
		b.VarInt(p)
	}
	writePackedLongs(&b, vals, index, bpe)
	return b.Bytes()
}

func TestEncodePalettedContainerFastParity(t *testing.T) {
	cases := []struct {
		name            string
		entries         int
		minIndirectBits int
		distinct        int
	}{
		{"block_single", 4096, 4, 1},
		{"block_2", 4096, 4, 2},
		{"block_15", 4096, 4, 15},
		{"block_16_edge", 4096, 4, 16},
		{"block_17_map", 4096, 4, 17},
		{"block_64_map", 4096, 4, 64},
		{"block_256_max_indirect", 4096, 4, 256},
		{"block_257_direct", 4096, 4, 257},
		{"biome_single", 64, 1, 1},
		{"biome_4", 64, 1, 4},
		{"biome_8_max_indirect", 64, 1, 8},
		{"biome_9_direct", 64, 1, 9},
		{"biome_20_direct", 64, 1, 20},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			vals := make([]int32, tc.entries)
			for i := range vals {
				vals[i] = int32(100 + (i*7)%tc.distinct)
			}
			want := referencePalettedContainer(vals, tc.entries, tc.minIndirectBits)
			var b protocol.Buffer
			encodePalettedContainerFast(&b, vals, tc.entries, tc.minIndirectBits)
			if !bytes.Equal(b.Bytes(), want) {
				t.Fatalf("mismatch for %s: got %d bytes want %d bytes", tc.name, b.Len(), len(want))
			}
		})
	}
}

func TestWriteHeightmapsDirectParity(t *testing.T) {
	water, _ := world.BlockState("water")
	leaves, _ := world.BlockState("oak_leaves")
	for _, height := range []int{256, 384} {
		states := make([]world.Block, 16*height*16)
		for z := 0; z < 16; z++ {
			for x := 0; x < 16; x++ {
				y := (x*3 + z*5) % (height - 6)
				states[(y*16+z)*16+x] = world.Stone
				if (x+z)%3 == 0 {
					states[((y+2)*16+z)*16+x] = water
				}
				if (x+z)%4 == 0 {
					states[((y+4)*16+z)*16+x] = leaves
				}
			}
		}
		var want protocol.Buffer
		want.VarInt(int32(len(heightmapTypes)))
		for _, hm := range heightmapValues(states, height) {
			heightVals := packPadded(hm.vals, heightmapBits)
			want.VarInt(hm.typ)
			want.VarInt(int32(len(heightVals)))
			writeLongs(&want, heightVals)
		}
		var got protocol.Buffer
		writeHeightmapsDirect(&got, states, height)
		if !bytes.Equal(got.Bytes(), want.Bytes()) {
			t.Fatalf("height=%d heightmap bytes differ", height)
		}
	}
}

func TestEncodeLightDataFastParity(t *testing.T) {
	w := world.New(event.New(), 2)
	t.Cleanup(w.Stop)
	w.SetBlock(world.Pos{X: 3, Y: -55, Z: 4}, world.Stone)
	d := testOverworld(w)
	d.skylight = true
	d.blockLight.set(world.Pos{X: 1, Y: -60, Z: 2}, 14)
	d.blockLight.set(world.Pos{X: 2, Y: -60, Z: 2}, 13)
	d.blockLight.set(world.Pos{X: 5, Y: 10, Z: 6}, 10)

	// Reference encoding using skySectionArray + blockSectionArray directly.
	referenceEncode := func(d *dimension, cx, cz int) []byte {
		d.lightMu.Lock()
		defer d.lightMu.Unlock()
		var blockMask uint64
		var blockArrays [][]byte
		for _, sec := range litBlockSections(d, cx, cz) {
			blockMask |= 1 << uint(sec+1)
			blockArrays = append(blockArrays, blockSectionArray(d, cx, cz, sec))
		}
		var b protocol.Buffer
		if d.skylight {
			ensureSkyChunk(d, cx, cz)
			ck := [2]int{cx, cz}
			var skyMask, emptySky uint64
			var skyArrays [][]byte
			for sec := 0; sec < d.sections(); sec++ {
				bit := uint64(1) << uint(sec+1)
				if skyLayerNonZero(d, cx, cz, sec) {
					skyMask |= bit
					skyArrays = append(skyArrays, skySectionArray(d, cx, cz, sec))
				} else if d.skyLayers[ck][sec] != nil {
					emptySky |= bit
				}
			}
			emptySky |= 0x1
			writeBitSet(&b, skyMask)
			writeBitSet(&b, blockMask)
			writeBitSet(&b, emptySky)
			var emptyBlock uint64
			for sec := 0; sec < d.sections(); sec++ {
				bit := uint64(1) << uint(sec+1)
				if blockMask&bit == 0 && d.blkLayered[ck][sec] {
					emptyBlock |= bit
				}
			}
			if blockMask&1 == 0 && belowWorldLayered(d, cx, cz) {
				emptyBlock |= 1
			}
			writeBitSet(&b, emptyBlock)
			b.VarInt(int32(len(skyArrays)))
			for _, arr := range skyArrays {
				writeByteArray(&b, arr)
			}
		} else {
			bits := d.sections() + 2
			b.VarInt(0)
			writeBitSet(&b, blockMask)
			b.VarInt(1)
			b.Long(int64(uint64(1)<<uint(bits) - 1))
			b.VarInt(1)
			b.Long(int64((uint64(1)<<uint(bits) - 1) &^ blockMask))
			b.VarInt(0)
		}
		b.VarInt(int32(len(blockArrays)))
		for _, arr := range blockArrays {
			writeByteArray(&b, arr)
		}
		return b.Bytes()
	}

	got := encodeLightDataFast(d, 0, 0)
	want := referenceEncode(d, 0, 0)
	if !bytes.Equal(got, want) {
		t.Fatalf("skylight=true light data mismatch: got %d bytes want %d bytes", len(got), len(want))
	}
	d.skylight = false
	gotNoSky := encodeLightDataFast(d, 0, 0)
	wantNoSky := referenceEncode(d, 0, 0)
	if !bytes.Equal(gotNoSky, wantNoSky) {
		t.Fatalf("skylight=false light data mismatch: got %d bytes want %d bytes", len(gotNoSky), len(wantNoSky))
	}
}

func TestChunkTerrainCacheExactKeyEviction(t *testing.T) {
	d := terrainTestColumn(t)
	p := entityProfile(t, 776)

	// 48 unique columns must fit cleanly in 64 slots with zero collision
	// evictions (direct-mapped hash % 64 would collide and evict >14 columns).
	s := &Server{ChunkTerrainCacheBytes: 64 * chunkTerrainSlotBytes}
	for cx := -4; cx < 4; cx++ {
		for cz := -3; cz < 3; cz++ {
			snap := captureProjectedChunkSnapshot(d, cx, cz, nil, p.blocks, p, s)
			if snap.terrain != nil {
				t.Fatalf("unexpected hit on cold column %d,%d", cx, cz)
			}
			if _, err := encodeChunkSnapshot(snap); err != nil {
				t.Fatal(err)
			}
			snap.release()
		}
	}
	if got := len(s.chunkTerrain.entries); got != 48 {
		t.Fatalf("cached entries=%d want 48", got)
	}
	for cx := -4; cx < 4; cx++ {
		for cz := -3; cz < 3; cz++ {
			snap := captureProjectedChunkSnapshot(d, cx, cz, nil, p.blocks, p, s)
			if snap.terrain == nil || snap.states != nil {
				t.Fatalf("expected cache hit on column %d,%d", cx, cz)
			}
		}
	}

	// Strictly bounded FIFO eviction when exceeding slots.
	bounded := &Server{ChunkTerrainCacheBytes: 4 * chunkTerrainSlotBytes}
	for cx := range 7 {
		snap := captureProjectedChunkSnapshot(d, cx, 0, nil, p.blocks, p, bounded)
		if _, err := encodeChunkSnapshot(snap); err != nil {
			t.Fatal(err)
		}
		snap.release()
	}
	if got := len(bounded.chunkTerrain.entries); got != 4 {
		t.Fatalf("bounded entries=%d want 4", got)
	}
	for cx := 3; cx < 7; cx++ {
		if snap := captureProjectedChunkSnapshot(d, cx, 0, nil, p.blocks, p, bounded); snap.terrain == nil {
			t.Fatalf("expected recent column %d to remain cached", cx)
		}
	}
	if snap := captureProjectedChunkSnapshot(d, 0, 0, nil, p.blocks, p, bounded); snap.terrain != nil {
		t.Fatal("expected oldest column 0 to be evicted")
	}

	// Concurrent snapshot capture + async release under -race.
	var wg sync.WaitGroup
	for g := range 4 {
		wg.Go(func() {
			for i := range 4 {
				snap := captureProjectedChunkSnapshot(d, g*10+i, 1, nil, p.blocks, p, bounded)
				if _, err := encodeChunkSnapshot(snap); err != nil {
					t.Error(err)
				}
				snap.release()
			}
		})
	}
	wg.Wait()
}

func TestOutboundPagePoolZeroingAndReuse(t *testing.T) {
	s := New("unused")
	t.Cleanup(func() {
		for _, d := range s.dims {
			d.w.Stop()
		}
	})
	q := &Session{id: 1, server: s, ver: LatestVersion(), done: make(chan struct{})}
	q.initOutbound()
	const total = outboundPageSize*3 + 17
	q.outMu.Lock()
	for i := range total {
		payload := []byte{byte(i), byte(i >> 8)}
		if !q.pushOutboundLocked(sendPkt{id: int32(i), data: payload, charge: int64(len(payload))}) {
			t.Fatalf("push %d failed", i)
		}
	}
	if q.outFirst == nil || q.outLast == nil {
		t.Fatal("expected overflow pages")
	}
	firstPage := q.outFirst
	got := 0
	for got < total {
		for len(q.sendCh) > 0 {
			pkt := <-q.sendCh
			if pkt.id != int32(got) || len(pkt.data) != 2 || pkt.data[0] != byte(got) {
				t.Fatalf("packet %d mismatch: got id=%d data=%v", got, pkt.id, pkt.data)
			}
			got++
		}
		q.refillOutboundLocked()
	}
	if q.outFirst != nil || q.outLast != nil {
		t.Fatal("overflow pages not drained")
	}
	// Verify zeroing of the retired page so pooled pages retain no pointers.
	for i := range firstPage.packets {
		if firstPage.packets[i].data != nil || firstPage.packets[i].future != nil {
			t.Fatalf("retired page slot %d retained pointer", i)
		}
	}
	q.outMu.Unlock()
}

func TestEquipmentArrayAndFireInventoryChangedParity(t *testing.T) {
	s := New("unused")
	t.Cleanup(func() {
		for _, d := range s.dims {
			d.w.Stop()
		}
	})
	q := &Session{id: 1, server: s, ver: LatestVersion(), done: make(chan struct{})}
	q.initOutbound()
	q.initSurvival()
	q.dim.Store(s.dims[dimOverworld])
	q.state.Store(StatePlay)
	q.spawned.Store(true)

	// Empty inventory: fireInventoryChanged must allocate zero bytes.
	allocs := testing.AllocsPerRun(50, func() {
		s.fireInventoryChanged(q)
	})
	if allocs != 0 {
		t.Fatalf("fireInventoryChanged on empty inventory allocated %.1f times, want 0", allocs)
	}

	// Populated equipment: encodeEquipmentArray must match encodeEquipment byte-for-byte.
	q.inv[slotHotbarStart] = ItemStack{ID: world.ItemIDs["diamond_sword"], Count: 1, Name: "Blade"}
	q.inv[slotOffhand] = ItemStack{ID: world.ItemIDs["shield"], Count: 1}
	q.inv[slotArmorStart] = ItemStack{ID: world.ItemIDs["diamond_helmet"], Count: 1}
	q.bodyArmor = ItemStack{ID: world.ItemIDs["wolf_armor"], Count: 1}
	q.saddle = ItemStack{ID: world.ItemIDs["saddle"], Count: 1}
	arr := playerEquipmentArray(q)
	got := encodeEquipmentArray(42, &arr)
	want := encodeEquipment(42, playerEquipment(q))
	if !bytes.Equal(got, want) {
		t.Fatalf("encodeEquipmentArray mismatch: got %x want %x", got, want)
	}

	// Non-empty inventory must still grant inventory_changed advancements.
	q.inv[slotHotbarStart+1] = ItemStack{ID: world.ItemIDs["oak_log"], Count: 1}
	s.fireInventoryChanged(q)
	q.advMu.Lock()
	earned := len(q.advCrits)
	q.advMu.Unlock()
	if earned == 0 {
		t.Fatal("expected inventory_changed to grant recipe/game criteria for oak_log")
	}
}

func TestEvalChunkPairsParity(t *testing.T) {
	s := New("unused")
	t.Cleanup(func() {
		for _, d := range s.dims {
			d.w.Stop()
		}
	})
	viewer := &Session{id: 1, server: s, ver: LatestVersion(), done: make(chan struct{})}
	viewer.java, viewer.core = viewer, s
	viewer.initOutbound()
	viewer.setIdentity("Viewer", offlineUUID("Viewer"))
	viewer.dim.Store(s.dims[dimOverworld])
	viewer.state.Store(StatePlay)
	viewer.spawned.Store(true)
	viewer.setPos(8.5, -60, 8.5, 0, 0, true)
	viewer.sent = map[[2]int]bool{{0, 0}: true, {1, 0}: true}
	s.track(viewer)
	ve := s.entities.Spawn(&Entity{Type: EntityTypePlayer, UUID: viewer.getUUID(), Dim: dimOverworld, X: 8.5, Y: -60, Z: 8.5, javaPlayer: viewer})
	viewer.setEntityID(ve.ID)

	peer := &Session{id: 2, server: s, ver: LatestVersion(), done: make(chan struct{})}
	peer.java, peer.core = peer, s
	peer.initOutbound()
	peer.setIdentity("Peer", offlineUUID("Peer"))
	peer.dim.Store(s.dims[dimOverworld])
	peer.state.Store(StatePlay)
	peer.spawned.Store(true)
	// Entity struct is still at (0,0) while live session moved into column (1,0).
	peer.setPos(24.5, -60, 8.5, 0, 0, true)
	s.track(peer)
	pe := s.entities.Spawn(&Entity{Type: EntityTypePlayer, UUID: peer.getUUID(), Dim: dimOverworld, X: 8.5, Y: -60, Z: 8.5, javaPlayer: peer})
	peer.setEntityID(pe.ID)

	far := s.entities.Spawn(&Entity{Type: mustEntityType("pig"), Dim: dimOverworld, X: 160.5, Y: -60, Z: 8.5, Living: true})
	nearMob := s.entities.Spawn(&Entity{Type: mustEntityType("pig"), Dim: dimOverworld, X: 20.5, Y: -60, Z: 8.5, Living: true})

	s.evalChunkPairs(viewer, [][2]int{{1, 0}})
	if !viewer.tracksEntity(pe.ID) {
		t.Fatal("expected peer at live session position in column (1,0) to pair")
	}
	if !viewer.tracksEntity(nearMob.ID) {
		t.Fatal("expected mob in column (1,0) to pair")
	}
	if viewer.tracksEntity(far.ID) {
		t.Fatal("unexpected pairing of out-of-batch entity")
	}
}

func BenchmarkEncodeLightDataOverworld(b *testing.B) {
	w := world.New(event.New(), 2)
	b.Cleanup(w.Stop)
	d := testOverworld(w)
	d.skylight = true
	d.blockLight.set(world.Pos{X: 4, Y: -60, Z: 4}, 14)
	_ = encodeLightDataFor(d, 0, 0)
	b.ReportAllocs()
	for b.Loop() {
		_ = encodeLightDataFor(d, 0, 0)
	}
}

func BenchmarkEncodePalettedContainer16(b *testing.B) {
	vals := make([]int32, 4096)
	for i := range vals {
		vals[i] = int32(10 + i%16)
	}
	var buf protocol.Buffer
	buf.Grow(4096)
	b.ReportAllocs()
	for b.Loop() {
		buf.Reset()
		encodePalettedContainer(&buf, vals, 4096, 4)
	}
}

func BenchmarkOutboundPageCycle(b *testing.B) {
	s := New("unused")
	b.Cleanup(func() {
		for _, d := range s.dims {
			d.w.Stop()
		}
	})
	q := &Session{id: 1, server: s, ver: LatestVersion(), done: make(chan struct{})}
	q.initOutbound()
	pkt := sendPkt{id: 1, data: []byte{1, 2, 3, 4}, charge: 5}
	b.ReportAllocs()
	for b.Loop() {
		q.outMu.Lock()
		for range outboundPageSize * 2 {
			q.pushOutboundLocked(pkt)
		}
		for len(q.sendCh) > 0 || q.outFirst != nil {
			for len(q.sendCh) > 0 {
				<-q.sendCh
			}
			q.refillOutboundLocked()
		}
		q.outMu.Unlock()
	}
}

func BenchmarkFireInventoryChangedEmpty(b *testing.B) {
	s := New("unused")
	b.Cleanup(func() {
		for _, d := range s.dims {
			d.w.Stop()
		}
	})
	q := &Session{id: 1, server: s, ver: LatestVersion(), done: make(chan struct{})}
	q.initOutbound()
	q.initSurvival()
	b.ReportAllocs()
	for b.Loop() {
		s.fireInventoryChanged(q)
	}
}

func BenchmarkPlayerEquipmentArray(b *testing.B) {
	s := New("unused")
	b.Cleanup(func() {
		for _, d := range s.dims {
			d.w.Stop()
		}
	})
	q := &Session{id: 1, server: s, ver: LatestVersion(), done: make(chan struct{})}
	q.initOutbound()
	q.initSurvival()
	b.ReportAllocs()
	for b.Loop() {
		arr := playerEquipmentArray(q)
		_ = encodeEquipmentArray(1, &arr)
	}
}

func BenchmarkChunkTerrainCache400Columns(b *testing.B) {
	d := terrainTestColumn(b)
	p, ok := javaProfileFor(776)
	if !ok {
		b.Fatal("profile")
	}
	s := &Server{ChunkTerrainCacheBytes: 512 * chunkTerrainSlotBytes}
	for cx := -10; cx < 10; cx++ {
		for cz := -10; cz < 10; cz++ {
			snap := captureProjectedChunkSnapshot(d, cx, cz, nil, p.blocks, p, s)
			if _, err := encodeChunkSnapshot(snap); err != nil {
				b.Fatal(err)
			}
			snap.release()
		}
	}
	b.ReportAllocs()
	i := 0
	for b.Loop() {
		cx := (i % 20) - 10
		cz := ((i / 20) % 20) - 10
		i++
		snap := captureProjectedChunkSnapshot(d, cx, cz, nil, p.blocks, p, s)
		if _, err := encodeChunkSnapshot(snap); err != nil {
			b.Fatal(err)
		}
		snap.release()
	}
}

func BenchmarkChunkSnapshotCaptureRelease(b *testing.B) {
	d := terrainTestColumn(b)
	p, ok := javaProfileFor(776)
	if !ok {
		b.Fatal("profile")
	}
	s := &Server{ChunkTerrainCacheBytes: -1}
	b.ReportAllocs()
	for b.Loop() {
		snap := captureProjectedChunkSnapshot(d, 2, 3, nil, p.blocks, p, s)
		if _, err := encodeChunkSnapshot(snap); err != nil {
			b.Fatal(err)
		}
		snap.release()
	}
}
