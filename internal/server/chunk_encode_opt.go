package server

import (
	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

const (
	chunkBlocks384          = 16 * 384 * 16
	chunkBlocks256          = 16 * 256 * 16
	maxPooledSectionDataCap = 64 << 10
	chunkStatesPoolCap      = 16 // <= 6 MiB (384) / <= 4 MiB (256)
	sectionScratchPoolCap   = 32 // <= 512 KiB vals / <= 2 MiB buffers
)

var (
	chunkStatesPool384 = make(chan []world.Block, chunkStatesPoolCap)
	chunkStatesPool256 = make(chan []world.Block, chunkStatesPoolCap)
	sectionValsPool    = make(chan *[4096]int32, sectionScratchPoolCap)
	sectionDataBufPool = make(chan *protocol.Buffer, sectionScratchPoolCap)
)

func acquireSectionVals() *[4096]int32 {
	select {
	case v := <-sectionValsPool:
		return v
	default:
		return new([4096]int32)
	}
}

func releaseSectionVals(v *[4096]int32) {
	if v == nil {
		return
	}
	select {
	case sectionValsPool <- v:
	default:
	}
}

func acquireSectionDataBuf() *protocol.Buffer {
	select {
	case b := <-sectionDataBufPool:
		b.Reset()
		return b
	default:
		b := new(protocol.Buffer)
		b.Grow(4096)
		return b
	}
}

func releaseSectionDataBuf(b *protocol.Buffer) {
	if b == nil || b.Cap() > maxPooledSectionDataCap {
		return
	}
	b.Reset()
	select {
	case sectionDataBufPool <- b:
	default:
	}
}

func acquireChunkStates(n int) ([]world.Block, bool) {
	switch n {
	case chunkBlocks384:
		select {
		case buf := <-chunkStatesPool384:
			return buf[:chunkBlocks384], true
		default:
			return make([]world.Block, chunkBlocks384), true
		}
	case chunkBlocks256:
		select {
		case buf := <-chunkStatesPool256:
			return buf[:chunkBlocks256], true
		default:
			return make([]world.Block, chunkBlocks256), true
		}
	default:
		return make([]world.Block, n), false
	}
}

func releaseChunkStates(buf []world.Block) {
	switch cap(buf) {
	case chunkBlocks384:
		select {
		case chunkStatesPool384 <- buf[:chunkBlocks384]:
		default:
		}
	case chunkBlocks256:
		select {
		case chunkStatesPool256 <- buf[:chunkBlocks256]:
		default:
		}
	}
}

// release returns pooled block-state buffers owned exclusively by one encode
// lifecycle. Tests that encode the same chunkSnapshot more than once do not
// call release.
func (snapshot *chunkSnapshot) release() {
	if snapshot == nil || !snapshot.pooledStates {
		return
	}
	buf := snapshot.states
	snapshot.states = nil
	snapshot.pooledStates = false
	releaseChunkStates(buf)
}

func writeHeightmapsDirect(b *protocol.Buffer, states []world.Block, height int) {
	surface, _, motion, noLeaves := world.ColumnHeights(states, height)
	const (
		perLong  = 64 / heightmapBits
		numLongs = (256 + perLong - 1) / perLong
	)
	b.VarInt(int32(len(heightmapTypes)))
	for _, typ := range heightmapTypes {
		var vals *[256]int32
		switch typ {
		case 1:
			vals = &surface
		case 5:
			vals = &noLeaves
		case 4:
			vals = &motion
		default:
			continue
		}
		b.VarInt(typ)
		b.VarInt(numLongs)
		for start := 0; start < 256; start += perLong {
			end := min(start+perLong, 256)
			var word uint64
			for i, v := range vals[start:end] {
				word |= uint64(v) << (uint(i) * heightmapBits)
			}
			b.Long(int64(word))
		}
	}
}

func encodePalettedContainerFast(b *protocol.Buffer, vals []int32, entries, minIndirectBits int) {
	// Fast path: single-valued containers skip palette construction entirely.
	if len(vals) > 0 {
		first := vals[0]
		single := true
		for _, v := range vals[1:] {
			if v != first {
				single = false
				break
			}
		}
		if single {
			b.Byte(0)
			b.VarInt(first)
			return
		}
	}

	maxIndirect := 8
	if entries == 64 {
		maxIndirect = 3
	}

	// Stack fast path for sections with up to 16 distinct entries (most block
	// and biome sections), avoiding map and slice heap allocations.
	if len(vals) <= 4096 {
		var pal [16]int32
		var idxBuf [4096]uint8
		n := 0
		overflow := false
		for i, v := range vals {
			found := -1
			for j := 0; j < n; j++ {
				if pal[j] == v {
					found = j
					break
				}
			}
			if found < 0 {
				if n == len(pal) {
					overflow = true
					break
				}
				found = n
				pal[n] = v
				n++
			}
			idxBuf[i] = uint8(found)
		}
		if !overflow {
			if n == 1 {
				b.Byte(0)
				b.VarInt(pal[0])
				return
			}
			bpe := minIndirectBits
			for (1 << bpe) < n {
				bpe++
			}
			if bpe > maxIndirect {
				bits := 15
				if entries == 64 {
					bits = 7
				}
				b.Byte(byte(bits))
				writePackedLongs(b, vals, nil, bits)
				return
			}
			b.Byte(byte(bpe))
			b.VarInt(int32(n))
			for j := 0; j < n; j++ {
				b.VarInt(pal[j])
			}
			perLong := 64 / bpe
			for start := 0; start < len(vals); start += perLong {
				end := min(start+perLong, len(vals))
				var word uint64
				for i, idx := range idxBuf[start:end] {
					word |= uint64(idx) << (uint(i) * uint(bpe))
				}
				b.Long(int64(word))
			}
			return
		}
	}

	var palette []int32
	index := make(map[int32]int, 32)
	for _, v := range vals {
		if _, ok := index[v]; !ok {
			index[v] = len(palette)
			palette = append(palette, v)
		}
	}
	if len(palette) == 1 {
		b.Byte(0)
		b.VarInt(palette[0])
		return
	}
	bpe := minIndirectBits
	for (1 << bpe) < len(palette) {
		bpe++
	}
	if bpe > maxIndirect {
		bits := 15
		if entries == 64 {
			bits = 7
		}
		b.Byte(byte(bits))
		writePackedLongs(b, vals, nil, bits)
		return
	}
	b.Byte(byte(bpe))
	b.VarInt(int32(len(palette)))
	for _, p := range palette {
		b.VarInt(p)
	}
	writePackedLongs(b, vals, index, bpe)
}

func packSkyLayerNibbles(L *[4096]byte, dst *[2048]byte) {
	for i := 0; i < 2048; i++ {
		dst[i] = L[i*2] | (L[i*2+1] << 4)
	}
}

func skyLayerHasNonZero(L *[4096]byte) bool {
	if L == nil {
		return false
	}
	for _, v := range L {
		if v != 0 {
			return true
		}
	}
	return false
}

func encodeLightDataFast(d *dimension, cx, cz int) []byte {
	// The sectioned light model is shared with session-goroutine
	// floods and the tick-end flush — serialize against them.
	d.lightMu.Lock()
	defer d.lightMu.Unlock()
	if d.w.Provided() {
		// A generated chunk is sent once its neighbours are lit too, so
		// light spilling over its borders is in place.
		for dz := -1; dz <= 1; dz++ {
			for dx := -1; dx <= 1; dx++ {
				ensureSkyChunk(d, cx+dx, cz+dz)
				seedGenBlockLight(d, cx+dx, cz+dz)
			}
		}
	}

	sections := d.sections()
	minSecY := d.minY >> 4
	var blockSecBuf [32]int
	blockSecs := blockSecBuf[:0]
	var blockMask uint64
	if d.blockLight.len() > 0 {
		var rawSecBuf [32]int
		for _, sy := range d.blockLight.litSectionsInto(cx, cz, rawSecBuf[:0]) {
			if sec := sy - minSecY; sec >= 0 && sec < sections {
				blockSecs = append(blockSecs, sec)
				blockMask |= 1 << uint(sec+1)
			}
		}
	}

	var b protocol.Buffer
	var packed [2048]byte
	if d.skylight {
		ensureSkyChunk(d, cx, cz)
		ck := [2]int{cx, cz}
		skyCol := d.skyLayers[ck]
		blkCol := d.blkLayered[ck]
		var skyMask, emptySky uint64
		var skyLayerBuf [32]*[4096]byte
		skyLayers := skyLayerBuf[:0]
		for sec := 0; sec < sections; sec++ {
			bit := uint64(1) << uint(sec+1)
			L := skyCol[sec]
			if skyLayerHasNonZero(L) {
				skyMask |= bit
				skyLayers = append(skyLayers, L)
			} else if L != nil {
				emptySky |= bit
			}
		}
		// The below-world slot: the flat capture always ships it empty;
		// a generated column holds a layer there when the 3x3x3 box
		// around it is non-empty and ships it lit or empty by content.
		var belowArr []byte
		belowLit := false
		if !d.w.Provided() {
			emptySky |= 0x1
		} else if belowArr = genBelowWorldSky(d, cx, cz); belowArr != nil {
			if nonZero(belowArr) {
				skyMask |= 0x1
				belowLit = true
			} else {
				emptySky |= 0x1
			}
		}

		skyCount := len(skyLayers)
		if belowLit {
			skyCount++
		}
		b.Grow(64 + (skyCount+len(blockSecs))*2052)

		if skyMask != 0 {
			b.VarInt(1)
			b.Long(int64(skyMask))
		} else {
			b.VarInt(0)
		}
		if blockMask != 0 {
			b.VarInt(1)
			b.Long(int64(blockMask))
		} else {
			b.VarInt(0)
		}
		writeBitSet(&b, emptySky)
		emptyBlock := uint64(0)
		if len(blkCol) > 0 {
			for sec := 0; sec < sections; sec++ {
				bit := uint64(1) << uint(sec+1)
				if blockMask&bit != 0 {
					continue
				}
				if blkCol[sec] {
					emptyBlock |= bit
				}
			}
		}
		if blockMask&1 == 0 && belowWorldLayered(d, cx, cz) {
			emptyBlock |= 1 // the below-world slot, layered with the bottom
		}
		writeBitSet(&b, emptyBlock)
		b.VarInt(int32(skyCount))
		if belowLit {
			writeByteArray(&b, belowArr)
		}
		for _, L := range skyLayers {
			packSkyLayerNibbles(L, &packed)
			writeByteArray(&b, packed[:])
		}
	} else if d.w.Provided() {
		// Measured on a 26.2 nether: no sky masks at all; the empty
		// block mask lists every layered slot without a lit cell —
		// sections plus the below-world slot the bottom section's
		// neighbourhood layers.
		b.Grow(64 + len(blockSecs)*2052)
		b.VarInt(0) // sky light mask
		if blockMask != 0 {
			b.VarInt(1)
			b.Long(int64(blockMask))
		} else {
			b.VarInt(0)
		}
		b.VarInt(0) // empty sky light mask
		ck := [2]int{cx, cz}
		blkCol := d.blkLayered[ck]
		var emptyBlock uint64
		if len(blkCol) > 0 {
			for sec := 0; sec < sections; sec++ {
				if blkCol[sec] {
					emptyBlock |= 1 << uint(sec+1)
				}
			}
		}
		if belowWorldLayered(d, cx, cz) {
			emptyBlock |= 1
		}
		if blkCol[sections-1] {
			emptyBlock |= 1 << uint(sections+1)
		}
		emptyBlock &^= blockMask
		if emptyBlock != 0 {
			b.VarInt(1)
			b.Long(int64(emptyBlock))
		} else {
			b.VarInt(0)
		}
		b.VarInt(0) // sky arrays
	} else {
		// sections+2 light slots, all flagged empty; no arrays follow.
		b.Grow(64 + len(blockSecs)*2052)
		bits := sections + 2
		b.VarInt(0) // sky light mask: no arrays
		if blockMask != 0 {
			b.VarInt(1)
			b.Long(int64(blockMask))
		} else {
			b.VarInt(0)
		}
		b.VarInt(1) // empty sky light mask
		b.Long(int64(uint64(1)<<uint(bits) - 1))
		b.VarInt(1) // empty block light mask
		b.Long(int64((uint64(1)<<uint(bits) - 1) &^ blockMask))
		b.VarInt(0) // sky arrays
	}
	b.VarInt(int32(len(blockSecs)))
	for _, sec := range blockSecs {
		if !d.blockLight.copySection(cx, cz, minSecY+sec, &packed) {
			clear(packed[:])
		}
		writeByteArray(&b, packed[:])
	}
	return b.Bytes()
}
