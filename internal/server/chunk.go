package server

import (
	"bytes"
	"fmt"
	"math"
	"sort"

	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

// Block-state numeric ids, derived from the official block-state report
// via world's generated constants (see blocks_gen.go). StateAir and
// friends are aliases kept for the existing call sites and tests.
const (
	StateAir   = int32(world.Air)
	StateStone = int32(world.Stone)
	StateDirt  = int32(world.Dirt)
	StateGrass = int32(world.Grass)
)

// World vertical range for the flat generator.
const (
	MinY     = -64
	Height   = 384
	Sections = Height / 16 // 24
)

func blockState(b world.Block) int32 {
	mapping, ok := world.BlockMapping(ProtocolVersion)
	if !ok {
		panic("missing built-in Java block mapping")
	}
	wire, err := mapping.Encode(b)
	if err != nil {
		panic(err)
	}
	return wire
}

// DescribeBlockState resolves a global state id to its block name and
// property values. It exists for diagnostics and tests that print what
// the server is actually sending; the simulation itself works on ids.
func DescribeBlockState(state int32) (string, map[string]string, bool) {
	mapping, ok := world.BlockMapping(ProtocolVersion)
	if !ok {
		return "", nil, false
	}
	canonical, ok := mapping.FromWire(state)
	if !ok {
		return "", nil, false
	}
	return world.DescribeState(canonical)
}

// heightmapTypes are the heightmaps vanilla sends with each chunk, in
// vanilla's order: WORLD_SURFACE, MOTION_BLOCKING_NO_LEAVES,
// MOTION_BLOCKING.
var heightmapTypes = []int32{1, 5, 4}

// heightmapBits is ceil(log2(worldHeight+1)) for Height=384.
const heightmapBits = 9

// packPadded packs values into big-endian longs, least-significant
// entry first, with entries never spanning longs (1.21.5+ format).
func packPadded(vals []int32, bits int) []int64 {
	perLong := 64 / bits
	longs := (len(vals) + perLong - 1) / perLong
	out := make([]int64, longs)
	for i, v := range vals {
		li := i / perLong
		shift := uint(i%perLong) * uint(bits)
		out[li] |= int64(uint64(v) << shift)
	}
	return out
}

func writeLongs(b *protocol.Buffer, longs []int64) {
	for _, l := range longs {
		b.Long(l)
	}
}

type heightmapEntry struct {
	typ  int32
	vals []int32
}

// heightmapValues returns the heightmaps sent with a chunk, in
// heightmapTypes order: for each (z,x) column (x fastest), the highest
// Y offset from the dimension's minY matching the type's predicate,
// plus one; zero when nothing in the column matches.
func heightmapValues(states []world.Block, height int) []heightmapEntry {
	surface, _, motion, noLeaves := world.ColumnHeights(states, height)
	byType := map[int32][]int32{1: surface[:], 5: noLeaves[:], 4: motion[:]}
	out := make([]heightmapEntry, len(heightmapTypes))
	for i, typ := range heightmapTypes {
		out[i] = heightmapEntry{typ, byType[typ]}
	}
	return out
}

// encodeChunk builds one Chunk Data and Update Light body for column
// (cx, cz) in the 776 format: chunk coords, prefixed heightmaps, a
// length-prefixed data blob of sections (block count, fluid count,
// block palette, biome palette), block entities, then inline light.
// The dimension supplies the world, vertical bounds, and biome.
func encodeChunk(d *dimension, cx, cz int, blockEntities []clientBlockEntity) []byte {
	mapping, ok := world.BlockMapping(ProtocolVersion)
	if !ok {
		panic("missing built-in Java block mapping")
	}
	body, err := encodeChunkSnapshot(captureChunkSnapshot(d, cx, cz, blockEntities, mapping))
	if err != nil {
		panic(err) // Built-in world states must exist in the built-in mapping.
	}
	return body
}

// encodePalettedContainer writes one paletted container: bits per
// entry (Unsigned Byte), palette, and a fixed-size padded data array.
// entries is 4096 for blocks, 64 for biomes; minIndirectBits is the
// smallest legal indirect BPE for that global palette.
func encodePalettedContainer(b *protocol.Buffer, vals []int32, entries, minIndirectBits int) {
	// Fast path: single-valued containers skip the index map. The
	// encoding matches the general path's single-palette output.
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
		return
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
		return
	}
	bpe := minIndirectBits
	for (1 << bpe) < len(palette) {
		bpe++
	}
	// PalettedContainer.Strategy: block states go linear up to 4 bits
	// and hashed up to 8, biomes linear up to 3; past that both switch
	// to the global palette.
	maxIndirect := 8
	if entries == 64 {
		maxIndirect = 3
	}
	if bpe > maxIndirect {
		// Direct: global ids, padded, no palette. Vanilla uses 15 for
		// blocks and the registry-derived width for biomes.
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

// writePackedLongs writes vals as fixed-size padded longs, using index
// to map to palette indices when non-nil.
func writePackedLongs(b *protocol.Buffer, vals []int32, index map[int32]int, bits int) {
	perLong := 64 / bits
	for start := 0; start < len(vals); start += perLong {
		end := min(start+perLong, len(vals))
		var word uint64
		for i, v := range vals[start:end] {
			if index != nil {
				v = int32(index[v])
			}
			word |= uint64(v) << (uint(i) * uint(bits))
		}
		b.Long(int64(word))
	}
}

// lightSections is Sections plus the below/above edge arrays vanilla
// includes in light data.
const lightSections = Sections + 2

// encodeLightData builds the Light Data portion shared by chunk and
// update-light packets for the flat overworld: sky light dark through
// the four solid layers of the ground section and full above, block
// light empty everywhere.
func encodeLightData() []byte {
	var b protocol.Buffer
	// Sky mask bits 1,2 (ground section and the section above it).
	b.VarInt(1)
	b.Long(0x6)
	b.VarInt(0) // block light mask
	// Empty sky below the world; empty block light below and at ground.
	b.VarInt(1)
	b.Long(0x1)
	b.VarInt(1)
	b.Long(0x7)
	// Sky arrays: ground section (4 dark layers, 12 lit) then all-lit.
	b.VarInt(2)
	ground := make([]byte, 2048)
	for i := 512; i < 2048; i++ {
		ground[i] = 0xFF
	}
	writeByteArray(&b, ground)
	writeByteArray(&b, bytes.Repeat([]byte{0xFF}, 2048))
	b.VarInt(0) // block light arrays
	return b.Bytes()
}

// litBlockSections lists the sections of column (cx,cz) whose block
// light grid holds any lit cell — those ship arrays on chunk send
// the way vanilla ships its BlockLightSections, while the sections
// chunk generation lit (and emptied again) stay on the empty mask.
func litBlockSections(d *dimension, cx, cz int) []int {
	var out []int
	for _, sy := range d.blockLight.litSections(cx, cz) {
		if sec := sy - d.minY>>4; sec >= 0 && sec < d.sections() {
			out = append(out, sec)
		}
	}
	return out
}

// encodeLightDataFor emits the chunk's generated light profile: the
// materialized sky and block layers straight from the sectioned model
// (a layer ships its array when it holds a non-zero cell, the empty
// mask when it is all-zero), plus vanilla's below-world empty-sky
// bit. Skylight-less dimensions (nether, end) mark every section
// empty so the client relies on ambient light.
func encodeLightDataFor(d *dimension, cx, cz int) []byte {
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
		// The below-world slot: the flat capture always ships it empty;
		// a generated column holds a layer there when the 3x3x3 box
		// around it is non-empty and ships it lit or empty by content.
		var belowArr []byte
		if !d.w.Provided() {
			emptySky |= 0x1
		} else if belowArr = genBelowWorldSky(d, cx, cz); belowArr != nil {
			if nonZero(belowArr) {
				skyMask |= 0x1
				skyArrays = append([][]byte{belowArr}, skyArrays...)
			} else {
				emptySky |= 0x1
			}
		}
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
		for sec := 0; sec < d.sections(); sec++ {
			bit := uint64(1) << uint(sec+1)
			if blockMask&bit != 0 {
				continue
			}
			if d.blkLayered[ck][sec] {
				emptyBlock |= bit
			}
		}
		if blockMask&1 == 0 && belowWorldLayered(d, cx, cz) {
			emptyBlock |= 1 // the below-world slot, layered with the bottom
		}
		writeBitSet(&b, emptyBlock)
		b.VarInt(int32(len(skyArrays)))
		for _, arr := range skyArrays {
			writeByteArray(&b, arr)
		}
	} else if d.w.Provided() {
		// Measured on a 26.2 nether: no sky masks at all; the empty
		// block mask lists every layered slot without a lit cell —
		// sections plus the below-world slot the bottom section's
		// neighbourhood layers.
		b.VarInt(0) // sky light mask
		if blockMask != 0 {
			b.VarInt(1)
			b.Long(int64(blockMask))
		} else {
			b.VarInt(0)
		}
		b.VarInt(0) // empty sky light mask
		ck := [2]int{cx, cz}
		var emptyBlock uint64
		for sec := 0; sec < d.sections(); sec++ {
			if d.blkLayered[ck][sec] {
				emptyBlock |= 1 << uint(sec+1)
			}
		}
		if belowWorldLayered(d, cx, cz) {
			emptyBlock |= 1
		}
		if d.blkLayered[ck][d.sections()-1] {
			emptyBlock |= 1 << uint(d.sections()+1)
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
		bits := d.sections() + 2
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
	b.VarInt(int32(len(blockArrays)))
	for _, arr := range blockArrays {
		writeByteArray(&b, arr)
	}
	return b.Bytes()
}

// writeBitSet writes a one-long BitSet the way Java's toLongArray
// does: no longs at all when it is empty.
func writeBitSet(b *protocol.Buffer, v uint64) {
	if v == 0 {
		b.VarInt(0)
		return
	}
	b.VarInt(1)
	b.Long(int64(v))
}

func writeByteArray(b *protocol.Buffer, data []byte) {
	b.VarInt(int32(len(data)))
	b.Raw(data)
}

// encodeLight builds one Update Light body for column (cx, cz).
func encodeLight(cx, cz int) []byte {
	var b protocol.Buffer
	b.VarInt(int32(cx))
	b.VarInt(int32(cz))
	b.Raw(encodeLightData())
	return b.Bytes()
}

// encodeLightFor builds one Update Light body for a dimension column.
func encodeLightFor(d *dimension, cx, cz int) []byte {
	var b protocol.Buffer
	b.VarInt(int32(cx))
	b.VarInt(int32(cz))
	b.Raw(encodeLightDataFor(d, cx, cz))
	return b.Bytes()
}

// minViewDistance is the smallest client view distance the real server
// works with, and the one it falls back to for a client that never
// announced one.
const minViewDistance = 2

// chunkInWindow tests the squared distance from a column to the 5x5
// square around the center. The boundary itself is outside. For example,
// at distance 13 the offset (14,7) lies exactly on the boundary.
// Reject distant columns first so that even a far teleport stays in range.
func chunkInWindow(viewDistance, dx, dz int) bool {
	limit := viewDistance + 1
	if dx > limit || dx < -limit || dz > limit || dz < -limit {
		return false
	}
	x := max(0, dx-2, -dx-2)
	z := max(0, dz-2, -dz-2)
	return x*x+z*z < viewDistance*viewDistance
}

// Joining advertises the view distance in Join Game. Changing Client
// Information resizes the window without a radius packet. A server-side
// setting change broadcasts the configured radius from SetViewDistance.

// encodeForget builds one Forget Level Chunk body: a single Long with
// x in the low 32 bits and z in the high 32 bits.
func encodeForget(cx, cz int) []byte {
	var b protocol.Buffer
	b.Long(int64(uint64(uint32(int32(cx))) | uint64(uint32(int32(cz)))<<32))
	return b.Bytes()
}

// initialChunkBatch is how many columns the real server streams before
// the client has acknowledged anything.
//
// Measured on 26.2 with clients that never answer a chunk batch: the
// first batch is nine columns whatever the view distance (2, 3 and 8 all
// read 9), and no further column ever arrives - not when the client
// asks for a wider window, and not when it teleports three hundred
// blocks into country it has never seen.
const initialChunkBatch = 9

// maxChunkBatch caps the chunks-per-batch rate a client can ask for.
// Measured on 26.2: a request for 1000 chunks a tick is answered with
// batches of 64.
const maxChunkBatch = 64

// burstBatches is the post-opening limit of batches in flight. The first
// acknowledgement raises the limit from one to ten, and each subsequent
// 26.2 acknowledgement releases one occupied slot.
const burstBatches = 10

func clampChunkBatchRate(rate float32) float32 {
	const minimum = 0.01
	if rate != rate {
		return minimum
	}
	return max(minimum, min(rate, maxChunkBatch))
}

// zeroRateInterval is the tick spacing at the 26.2 minimum requested rate
// of 0.01. A zero-rate wire probe received one chunk immediately and the
// next 101 ticks later.
const zeroRateInterval = 101

// chunkRate turns a requested chunks-per-tick rate into the whole number
// of chunks a batch holds: truncated, and clamped to at least one chunk
// and at most maxChunkBatch. Measured on 26.2: 25 gives batches of 25,
// 2.5 gives 2, 0.1 gives 1, 1000 gives 64. A NaN uses the minimum rate
// and therefore also gets a one-chunk batch.
func chunkRate(rate float32) int {
	switch {
	case rate != rate:
		return 1
	case rate > maxChunkBatch:
		return maxChunkBatch
	case rate >= 1:
		return int(rate)
	default:
		return 1
	}
}

// chunkInterval turns the same requested rate into the number of ticks
// the real server leaves between the batches of one burst: one tick for
// any rate of one chunk a tick or more, and otherwise the ticks it takes
// to be owed a whole chunk - `ceil(1/rate)`, measured on 26.2 as 2 ticks
// for 0.5 and 0.9, 4 for 0.25 and 10 for 0.1.
func chunkInterval(rate float32) int {
	switch {
	case rate != rate, rate <= 0.01:
		return zeroRateInterval
	case rate >= 1:
		return 1
	default:
		n := 1
		for float32(n)*rate < 1 {
			n++
		}
		return n
	}
}

// pumpChunks sends one chunk batch if the pacing allows it: the opening
// batch of initialChunkBatch columns while the client has not
// acknowledged a batch yet, and afterwards one available batch at the
// size and spacing requested by the latest acknowledgement.
//
// Protocol 776 accrues fractional quota on connection ticks. Each batch
// consumes the number of columns it actually queues and one in-flight slot.
func (s *Server) pumpChunks(sess *Session) error {
	sess.chunkPumpMu.Lock()
	defer sess.chunkPumpMu.Unlock()
	sess.sentMu.Lock()
	if sess.livePreparation != nil && !sess.livePreparation.streamJoin && sess.arrivalBatch == 0 {
		sess.sentMu.Unlock()
		return nil
	}
	size := 0
	switch {
	case sess.desiredChunkRate > 0:
		if sess.burst > 0 && sess.cool <= 0 {
			size = int(sess.chunkQuota)
		}
	case sess.rate > 0:
		if sess.burst > 0 && sess.cool <= 0 {
			size = sess.rate
		}
	case !sess.opened:
		size = initialChunkBatch
	}
	size = min(size, len(sess.pending))
	if sess.arrivalBatch > 0 {
		size = min(size, sess.arrivalBatch)
	}
	initialJoin := !sess.opened && !sess.spawned.Load()
	batch := append([][2]int(nil), sess.pending[:size]...)
	sess.sentMu.Unlock()
	if len(batch) == 0 {
		return nil
	}

	d := sess.dimension()
	profile, err := sess.javaProfile()
	if err != nil {
		return err
	}
	mapping := profile.blocks
	if mapping == nil {
		return fmt.Errorf("no block mapping for Java protocol %d", sess.ver.Protocol)
	}
	var reservedBytes int64
	async := sess.pw != nil
	var reservation *chunkEncodingReservation
	var ok bool
	if async {
		// Hard configuration limits may lower throughput, but temporary pool
		// pressure must not consume pacing credit or omit any pending column.
		fitting := 0
		for i, key := range batch {
			// Preflight only one column's metadata at a time. Retaining all
			// sign NBT here would bypass the global snapshot reservation.
			metadata := s.chunkClientBlockEntities(d, key[0], key[1])
			next := reservedBytes + chunkSnapshotUpperBound(d, metadata)
			if !s.chunkEncodingCanFit(i+1, next) {
				break
			}
			fitting, reservedBytes = i+1, next
		}
		if fitting == 0 {
			sess.closeQueue()
			return fmt.Errorf("one chunk snapshot exceeds encoder resource limits")
		}
		batch = batch[:fitting]
		reservation, ok = s.tryReserveChunkEncoding(fitting, reservedBytes)
		if !ok {
			if !initialJoin {
				return nil
			}
			// Preserve the initial join's packet order under saturation. This
			// bounded fallback holds only one detached snapshot at a time and
			// never waits for another session's worker or snapshot capacity.
			async = false
		} else {
			defer reservation.Close()
		}
	}

	// The reservation precedes this commit: later owner mutations see these
	// columns as delivered and queue deltas behind their immutable futures.
	sess.sentMu.Lock()
	sess.pending = sess.pending[len(batch):]
	sess.arrivalBatch = max(0, sess.arrivalBatch-len(batch))
	if sess.sent == nil {
		sess.sent = make(map[[2]int]bool)
	}
	for _, key := range batch {
		sess.setDeliveredLocked(key, true)
	}
	sess.opened = true
	if sess.desiredChunkRate > 0 {
		sess.chunkQuota -= float32(len(batch))
		sess.burst--
		sess.cool = 1
	} else if sess.rate > 0 && sess.burst > 0 {
		sess.burst--
		sess.cool = sess.interval
	}
	if sessionNeedsChunkTickLocked(sess) {
		s.markChunkTickActive(sess)
	}
	sess.sentMu.Unlock()
	if err := sess.writePacket(sendPkt{id: sess.ids().PlayChunkBatchStart, chunkStart: sess.ver.Protocol == ProtocolVersion}); err != nil {
		return err
	}
	for _, key := range batch {
		metadata := s.chunkClientBlockEntities(d, key[0], key[1])
		snapshot := captureProjectedChunkSnapshot(d, key[0], key[1], metadata, profile.blocks, profile, s)
		if async {
			future := reservation.Submit(snapshot.retainedBytes(), func() ([]byte, error) { return encodeChunkSnapshot(snapshot) })
			if err := sess.writeChunkFuture(sess.ids().PlayChunkData, future); err != nil {
				return err
			}
		} else {
			body, err := encodeChunkSnapshot(snapshot)
			if err != nil {
				sess.closeQueue()
				return err
			}
			if err := sess.write(sess.ids().PlayChunkData, body); err != nil {
				return err
			}
		}
	}
	var done protocol.Buffer
	done.VarInt(int32(len(batch)))
	if err := sess.write(sess.ids().PlayChunkBatchDone, done.Bytes()); err != nil {
		return err
	}
	s.evalChunkPairs(sess, batch)
	return nil
}

// evalChunkPairs re-runs the pairing eval for every entity standing in
// freshly sent columns — applyChunkTrackingView's tracked-chunk branch
// (a static entity whose chunk was still queued at spawn time pairs as
// soon as its column actually goes out).
func (s *Server) evalChunkPairs(sess *Session, keys [][2]int) {
	if len(keys) == 0 || sess.deferChunkPairing {
		return
	}
	set := make(map[[2]int]bool, len(keys))
	for _, k := range keys {
		set[k] = true
	}
	s.entities.mu.RLock()
	ents := make([]*Entity, 0, len(s.entities.byID))
	for _, e := range s.entities.byID {
		ents = append(ents, e)
	}
	s.entities.mu.RUnlock()
	for _, e := range ents {
		ec := e
		s.sessions.Range(func(_, v any) bool {
			os := v.(*Session)
			if os.entityID.Load() == e.ID {
				x, y, z, _, _, _ := os.Pos()
				ec = &Entity{}
				*ec = *e
				ec.X, ec.Y, ec.Z = x, y, z
			}
			return true
		})
		k := [2]int{int(math.Floor(ec.X / 16)), int(math.Floor(ec.Z / 16))}
		if set[k] {
			s.evalPair(sess, ec)
		}
	}
}

func sessionNeedsChunkTickLocked(sess *Session) bool {
	if len(sess.pending) > 0 || sess.cool > 0 {
		return true
	}
	if rate := sess.desiredChunkRate; rate > 0 && sess.burst > 0 && sess.chunkQuota != max(1, rate) {
		return true
	}
	return false
}

// chunkTickStep streams at most one batch per tick to every player whose
// window still has columns waiting. This is the pacing the real server
// uses, so a client that never acknowledges its chunk batches is left
// with the opening batch no matter how far it travels, and one that
// acknowledges once and goes quiet gets that acknowledgement's ten
// batches and no more.
func (s *Server) chunkTickStep() {
	s.tickChunkConnections(false)
}

func (s *Server) tickChunkConnections(frozen bool) {
	if m := s.sessions.snapshot(); m != s.flushHot.chunkTickMembers {
		s.flushHot.chunkTickMembers = m
		if m != nil {
			for _, entry := range m.entries {
				sess := entry.player
				sess.sentMu.Lock()
				if sessionNeedsChunkTickLocked(sess) {
					s.markChunkTickActive(sess)
				}
				sess.sentMu.Unlock()
			}
		}
	}
	var local [64]*Session
	active := local[:0]
	s.flushHot.chunkMu.Lock()
	if len(s.flushHot.chunkTickActive) == 0 {
		s.flushHot.chunkMu.Unlock()
		return
	}
	for sess := range s.flushHot.chunkTickActive {
		active = append(active, sess)
	}
	s.flushHot.chunkMu.Unlock()

	for _, sess := range active {
		if cur, ok := s.sessions.Load(sess.id); !ok || cur != sess {
			s.flushHot.chunkMu.Lock()
			delete(s.flushHot.chunkTickActive, sess)
			s.flushHot.chunkMu.Unlock()
			continue
		}
		if sess.state.Load() != StatePlay || (frozen && sess.ver.Protocol != ProtocolVersion) {
			continue
		}
		sess.sentMu.Lock()
		if rate := sess.desiredChunkRate; rate > 0 && sess.burst > 0 {
			sess.chunkQuota = min(sess.chunkQuota+rate, max(1, rate))
		}
		if sess.cool > 0 {
			sess.cool--
		}
		hasPending := len(sess.pending) > 0
		if !hasPending && !sessionNeedsChunkTickLocked(sess) {
			s.flushHot.chunkMu.Lock()
			delete(s.flushHot.chunkTickActive, sess)
			s.flushHot.chunkMu.Unlock()
		}
		sess.sentMu.Unlock()
		if !hasPending {
			continue
		}
		_ = s.pumpChunks(sess)
		sess.sentMu.Lock()
		if !sessionNeedsChunkTickLocked(sess) {
			s.flushHot.chunkMu.Lock()
			delete(s.flushHot.chunkTickActive, sess)
			s.flushHot.chunkMu.Unlock()
		}
		sess.sentMu.Unlock()
	}
}

func chunkCenterAt(x, z float64) (int, int) {
	return floor(x) >> 4, floor(z) >> 4
}

func (sess *Session) stagesOpeningJoin(d *dimension) bool {
	return sess.ver.Protocol == ProtocolVersion && sess.reconfiguration.Load() == nil &&
		d != nil && d.name == dimOverworld && d.terrain != nil
}

// sendJoinWindow publishes the normal Overworld's opening batch before staging
// the rest of the window for preparation after Play admission.
func (s *Server) sendJoinWindow(sess *Session, ccx, ccz int) error {
	d := sess.dimension()
	if !sess.stagesOpeningJoin(d) {
		return s.sendWindow(sess, ccx, ccz)
	}
	radius := sess.viewRadius(s.currentViewDistance())
	plan := buildJoinPreparationPlan(joinPreparationTarget{cx: ccx, cz: ccz, radius: radius})
	opening := plan.facts[:min(len(plan.facts), initialChunkBatch)]
	s.prepareWindowColumnsOwned(d, plan.facts, opening)
	if err := s.finishWindowOwned(sess, ccx, ccz, radius, opening); err != nil {
		return err
	}
	return s.stageLiveWindowOwned(sess, ccx, ccz, radius, true)
}

// sendWindow takes on every column in the effective view window around
// (ccx, ccz) that the session is not already tracking, and forgets the
// ones outside it. Unstreamed columns are dropped from the queue. For
// streamed columns the client receives Forget Level Chunk before the
// next batch. New columns are queued nearest first (see queueOrder).
//
// What goes out on the wire is up to pumpChunks: the opening batch, or
// whatever the client's last acknowledgement allows.
func (s *Server) sendWindow(sess *Session, ccx, ccz int) error {
	radius := sess.viewRadius(s.currentViewDistance())
	if sess.spawned.Load() {
		return s.stageLiveWindowOwned(sess, ccx, ccz, radius, false)
	}
	var fresh [][2]int
	sess.sentMu.Lock()
	for dx := -radius - 1; dx <= radius+1; dx++ {
		for dz := -radius - 1; dz <= radius+1; dz++ {
			if !chunkInWindow(radius, dx, dz) {
				continue
			}
			cx, cz := ccx+dx, ccz+dz
			key := [2]int{cx, cz}
			if sess.queued[key] {
				continue
			}
			fresh = append(fresh, key)
		}
	}
	queueOrder(fresh, ccx, ccz)
	sess.sentMu.Unlock()
	// Prepare fresh columns under simulation ownership before encoding.
	// Cold skylight columns share one detached scan for random-tick flags,
	// non-air counts and sky tops. Warm flags and section-local refills keep
	// their existing paths; skyless dimensions prepare flags only. This
	// preparation and the light materialization below still delay the owner.
	if d := sess.dimension(); d != nil {
		s.prepareWindowColumnsOwned(d, fresh, fresh)
	}
	if err := s.finishWindowOwned(sess, ccx, ccz, radius, fresh); err != nil {
		return err
	}
	if d := sess.dimension(); d != nil {
		sess.liveGeneration++
		sess.liveTarget = joinPreparationTarget{dimension: d, cx: ccx, cz: ccz, radius: radius,
			skylight: d.skylight, incarnation: sess.ID()}
		sess.liveTargetSet = true
	}
	return nil
}

func (s *Server) prepareWindowColumnsOwned(d *dimension, columns, lightColumns [][2]int) {
	for _, k := range columns {
		s.warmSectionFlags(d, k[0], k[1])
	}
	// The margin covers the writes a light flood can reach and the extra
	// column an initialization mark crosses.
	if d.skylight {
		d.lightMu.Lock()
		for _, k := range lightColumns {
			for dx := -2; dx <= 2; dx++ {
				for dz := -2; dz <= 2; dz++ {
					ensureSkyChunk(d, k[0]+dx, k[1]+dz)
				}
			}
		}
		d.lightMu.Unlock()
	}
}

// finishWindowOwned publishes an already prepared window under ownership.
func (s *Server) finishWindowOwned(sess *Session, ccx, ccz, radius int, fresh [][2]int) error {
	var forgot [][2]int
	s.activateNativeWindowOwned(sess.dimension(), fresh)
	sess.sentMu.Lock()
	sess.queuePreparedColumnsLocked(fresh)
	for k := range sess.queued {
		dx, dz := k[0]-ccx, k[1]-ccz
		if chunkInWindow(radius, dx, dz) {
			continue
		}
		delete(sess.queued, k)
		sess.forgetColumnLocked(k)
		if sess.sent[k] {
			sess.setDeliveredLocked(k, false)
			forgot = append(forgot, k)
		}
	}
	sess.pending = pruneQueue(sess.pending, sess.queued)
	sess.sentMu.Unlock()
	sortPairs(forgot)
	s.unpairColumns(sess, forgot)
	for _, k := range forgot {
		if err := sess.write(sess.ids().PlayForgetChunk, encodeForget(k[0], k[1])); err != nil {
			return err
		}
	}
	return s.pumpChunks(sess)
}

func (sess *Session) queuePreparedColumnsLocked(fresh [][2]int) {
	if sess.queued == nil {
		sess.queued = make(map[[2]int]bool)
	}
	for _, key := range fresh {
		sess.queued[key] = true
	}
	sess.publishColumnsLocked(fresh)
	sess.pending = append(sess.pending, fresh...)
	if len(fresh) > 0 && sess.server != nil {
		sess.server.markChunkTickActive(sess)
	}
}

// Only the viewer's current pairings can be removed. Group them once
// per window change, then preserve column order before ForgetChunk.
// The player's live position can be ahead of its last tracked body.
func (s *Server) unpairColumns(sess *Session, forgot [][2]int) {
	if len(forgot) == 0 {
		return
	}
	byColumn := make(map[[2]int][]int32, len(forgot))
	for _, k := range forgot {
		byColumn[k] = nil
	}
	dim := sess.dimName()
	for _, id := range sess.trackedPairs() {
		e, ok := s.entities.GetPtr(id)
		if !ok || e.Dim != dim {
			continue
		}
		ex, ez := e.X, e.Z
		if e.Type == EntityTypePlayer {
			p := e.javaPlayer
			if p == nil || p.entityID.Load() != id {
				p = s.sessionByEntityID(id)
			}
			if p != nil {
				ex, _, ez, _, _, _ = p.Pos()
			}
		}
		cx, cz := chunkCenterAt(ex, ez)
		k := [2]int{cx, cz}
		if ids, leaving := byColumn[k]; leaving {
			byColumn[k] = append(ids, id)
		}
	}
	for _, k := range forgot {
		for _, id := range byColumn[k] {
			s.unpairEnt(sess, id)
		}
	}
}

// queueOrder sorts one window's new columns nearest first, so the batch
// a joining client is sent before it has acknowledged anything holds the
// ground it is standing on rather than a corner of its view.
//
// The real server's own order is not a function of the world. Measured on
// 26.2 at view distance 3, with a client that keeps acknowledging, its
// eighty-one columns arrived as [0 -1] [1 -1] [-1 -1] [0 0] [0 -2] [1 0]
// [-1 -2] [-1 0] [1 -2] [2 -1] [0 1] [0 -3] [-2 -1] ... - the opening
// nine are all within two columns of the player, but nothing outside the
// server reproduces the sequence, because it is the order its own
// generation happened to finish in.
//
// What the order has to have is the property those nine show: the
// columns closest to the player go first. mc-go orders by distance
// squared with (dx, dz) breaking ties, which makes the opening batch the
// nine columns the player can be standing in - the 3x3 around them - and
// every batch after it the ring outside the last. A client that is only
// ever sent the opening batch, which is what a client that never
// acknowledges is, can then render where it is.
func queueOrder(keys [][2]int, ccx, ccz int) {
	sort.Slice(keys, func(i, j int) bool {
		dxa, dza := keys[i][0]-ccx, keys[i][1]-ccz
		dxb, dzb := keys[j][0]-ccx, keys[j][1]-ccz
		if da, db := dxa*dxa+dza*dza, dxb*dxb+dzb*dzb; da != db {
			return da < db
		}
		if dxa != dxb {
			return dxa < dxb
		}
		return dza < dzb
	})
}

// pruneQueue drops the columns a forget pass took out of the stream from
// the pending queue, keeping the queue's order.
func pruneQueue(pending [][2]int, queued map[[2]int]bool) [][2]int {
	kept := pending[:0]
	for _, k := range pending {
		if queued[k] {
			kept = append(kept, k)
		}
	}
	if len(kept) == 0 {
		return nil
	}
	return kept
}

// resetChunks drops every column the session is tracking, for a
// dimension change or a respawn where the whole window is built again.
// The client's acknowledged rate survives, as it does in the real server
// where the acknowledgement belongs to the connection rather than the
// dimension, so streaming carries on at the same pace in the new world.
func (sess *Session) resetChunks() {
	sess.invalidateLivePreparationOwned()
	sess.deferChunkPairing = false
	sess.beforeTeleportColumns = nil
	sess.sentMu.Lock()
	sess.resetAudienceLocked()
	sess.queued = nil
	sess.sent = nil
	clear(sess.delivered[:])
	sess.deliveredSnap.Store(nil)
	sess.pending = nil
	sess.arrivalBatch = 0
	sess.sentMu.Unlock()
}

// sortPairs orders chunk keys ascending by x then z.
func sortPairs(p [][2]int) {
	for i := 1; i < len(p); i++ {
		for j := i; j > 0 && (p[j][0] < p[j-1][0] ||
			(p[j][0] == p[j-1][0] && p[j][1] < p[j-1][1])); j-- {
			p[j], p[j-1] = p[j-1], p[j]
		}
	}
}

// sendCenterChunk tells the client its new loaded-chunk center, once per
// column: repeats for the same center are dropped. Vanilla uses this to
// evict stale chunks; without it far columns may never render.
func (s *Server) sendCenterChunk(sess *Session, cx, cz int) {
	sess.sentMu.Lock()
	same := sess.centerSet && sess.centerX == cx && sess.centerZ == cz
	sess.centerSet, sess.centerX, sess.centerZ = true, cx, cz
	sess.sentMu.Unlock()
	if same {
		return
	}
	s.wpPublishCenter(sess)
	var b protocol.Buffer
	b.VarInt(int32(cx))
	b.VarInt(int32(cz))
	_ = sess.write(sess.ids().PlaySetCenterChunk, b.Bytes())
}
