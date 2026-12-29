package server

import (
	"fmt"

	"mc-go/api/registry"
	"mc-go/internal/protocol"
	"mc-go/internal/world"
	"mc-go/internal/worldgen"
)

// chunkSnapshot contains detached, privately owned data and an immutable wire
// mapping. Capturing requires simulation ownership; encoding does not. Workers
// must never receive a dimension, world, session, or live block-entity pointer.
type chunkSnapshot struct {
	cx, cz int
	height int
	minY   int
	biome  int32
	// biomes holds 64 wire biome ids per section when the world carries
	// per-chunk biomes; nil sends the single biome.
	biomes         []int32
	states         []world.Block
	pooledStates   bool
	terrain        []byte // immutable cached heightmaps and sections
	publishTerrain *terrainResult
	blockEntities  []chunkSnapshotBlockEntity
	light          []byte
	mapping        *registry.BlockMapping
	catalog        *registry.BlockCatalog
	projectionErr  error
	bedType        int32
	bedStates      []bool // Shared immutable canonical-state membership.
}

type chunkSnapshotBlockEntity struct {
	localXZ byte
	y       int16
	typeID  int32
	nbt     []byte
}

// chunkSnapshotUpperBound reserves snapshot memory before allocating block and
// light arrays. Runtime block IDs are uint32. Each section can retain 64
// biome IDs and 2048 bytes each of sky and block light. Metadata/NBT are copied.
func chunkSnapshotUpperBound(d *dimension, blockEntities []clientBlockEntity) int64 {
	n := int64(d.height)*256*4 + int64(d.sections()+2)*4096 + int64(d.sections())*64*4 + 512
	for _, be := range blockEntities {
		n += int64(len(be.nbt)) + 128
	}
	return n
}

func captureChunkSnapshot(d *dimension, cx, cz int, blockEntities []clientBlockEntity, mapping *registry.BlockMapping) *chunkSnapshot {
	profile, _ := javaProfileFor(776)
	return captureProjectedChunkSnapshot(d, cx, cz, blockEntities, mapping, profile, nil)
}

// captureChunkSnapshotForProfile resolves all non-block registry IDs on the
// simulation owner. Workers receive only detached payloads and immutable block
// projections, never a mutable session or a live configuration registry.
func captureChunkSnapshotForProfile(d *dimension, cx, cz int, blockEntities []clientBlockEntity, profile *javaProfile) *chunkSnapshot {
	return captureProjectedChunkSnapshot(d, cx, cz, blockEntities, profile.blocks, profile, nil)
}

func captureProjectedChunkSnapshot(d *dimension, cx, cz int, blockEntities []clientBlockEntity, mapping *registry.BlockMapping, profile *javaProfile, s *Server) *chunkSnapshot {
	snapshot := &chunkSnapshot{
		cx: cx, cz: cz, height: d.height, minY: d.minY, mapping: mapping, catalog: world.BlockCatalog(), bedType: -1,
	}
	if profile.version.Protocol == 775 {
		var err error
		snapshot.bedType, err = profile.builtinRegistryID("minecraft:block_entity_type", "minecraft:bed")
		if err != nil {
			snapshot.projectionErr = err
			return snapshot
		}
		snapshot.bedStates = legacyBedStates()
	}
	snapshot.biome, snapshot.biomes, snapshot.projectionErr = captureChunkBiomes(d, cx, cz, profile)
	if snapshot.projectionErr != nil {
		return snapshot
	}
	if len(blockEntities) > 0 {
		snapshot.blockEntities = make([]chunkSnapshotBlockEntity, len(blockEntities))
		for i, be := range blockEntities {
			wire, err := profile.projectBuiltinRegistryID("minecraft:block_entity_type", be.spec.id)
			if err != nil {
				snapshot.projectionErr = err
				return snapshot
			}
			var nbtCopy []byte
			if len(be.nbt) > 0 {
				nbtCopy = make([]byte, len(be.nbt))
				copy(nbtCopy, be.nbt)
			}
			snapshot.blockEntities[i] = chunkSnapshotBlockEntity{
				localXZ: byte(be.pos.X&15)<<4 | byte(be.pos.Z&15), y: int16(be.pos.Y),
				typeID: wire, nbt: nbtCopy,
			}
		}
	}
	if s != nil && profile.version.Protocol == ProtocolVersion {
		s.prepareChunkTerrain(d.w, snapshot)
	}
	if snapshot.terrain == nil {
		snapshot.states, snapshot.pooledStates = acquireChunkStates(16 * d.height * 16)
		d.w.FillBox(
			world.Pos{X: cx * 16, Y: d.minY, Z: cz * 16},
			world.Pos{X: cx*16 + 15, Y: d.minY + d.height - 1, Z: cz*16 + 15}, snapshot.states,
		)
	}
	// encodeLightDataFor returns a freshly allocated, unshared byte slice.
	snapshot.light = encodeLightDataFor(d, cx, cz)
	return snapshot
}

// retainedBytes accounts the detached arrays retained by a queued encoder job.
// The small struct/slice headers are conservatively included in the fixed and
// per-entry allowances, shared immutable mapping tables are not job-owned.
func (snapshot *chunkSnapshot) retainedBytes() int64 {
	n := int64(len(snapshot.states))*4 + int64(cap(snapshot.terrain)) + int64(cap(snapshot.light)) + int64(cap(snapshot.biomes))*4 + 384
	for _, be := range snapshot.blockEntities {
		n += int64(cap(be.nbt)) + 128
	}
	return n
}

// encodeChunkSnapshot is a pure transform over the snapshot. Its output is the
// same Chunk Data and Update Light body as the synchronous encoder; it never
// consults current blocks, lighting, registries, or a player's current dimension.
func encodeChunkSnapshot(snapshot *chunkSnapshot) ([]byte, error) {
	if snapshot.projectionErr != nil {
		return nil, snapshot.projectionErr
	}
	if snapshot.mapping == nil {
		return nil, fmt.Errorf("chunk snapshot has no block mapping")
	}
	if snapshot.mapping.Catalog() != snapshot.catalog {
		return nil, fmt.Errorf("chunk snapshot block mapping belongs to another catalog")
	}
	air, ok := snapshot.mapping.Lookup(world.Air)
	if !ok {
		return nil, fmt.Errorf("chunk block mapping lacks an exact air state")
	}
	beBytes := 8
	for _, be := range snapshot.blockEntities {
		beBytes += 8 + len(be.nbt)
	}
	var b protocol.Buffer
	if snapshot.terrain != nil {
		b.Grow(len(snapshot.terrain) + beBytes + len(snapshot.light))
		b.Raw(snapshot.terrain)
	} else {
		b.Grow(4096 + beBytes + len(snapshot.light))
		if err := snapshot.writeTerrain(&b, air); err != nil {
			return nil, err
		}
		snapshot.publishTerrain.publish(b.Bytes())
	}
	bedCount := 0
	if snapshot.bedType >= 0 {
		for _, state := range snapshot.states {
			if int(state) < len(snapshot.bedStates) && snapshot.bedStates[state] {
				bedCount++
			}
		}
	}
	b.VarInt(int32(len(snapshot.blockEntities) + bedCount))
	for _, be := range snapshot.blockEntities {
		b.Byte(be.localXZ)
		b.Short(be.y)
		b.VarInt(be.typeID)
		if len(be.nbt) == 0 {
			b.Byte(0)
		} else {
			b.Raw(be.nbt)
		}
	}
	if bedCount != 0 {
		for index, state := range snapshot.states {
			if int(state) >= len(snapshot.bedStates) || !snapshot.bedStates[state] {
				continue
			}
			x, z := index%16, (index/16)%16
			b.Byte(byte(x<<4 | z))
			b.Short(int16(index/256 + snapshot.minY))
			b.VarInt(snapshot.bedType)
			b.Byte(0)
		}
	}
	b.Raw(snapshot.light)
	return b.Bytes(), nil
}

func (snapshot *chunkSnapshot) writeTerrain(b *protocol.Buffer, air int32) error {
	b.Int(int32(snapshot.cx))
	b.Int(int32(snapshot.cz))
	writeHeightmapsDirect(b, snapshot.states, snapshot.height)
	data := acquireSectionDataBuf()
	defer releaseSectionDataBuf(data)
	valsBuf := acquireSectionVals()
	defer releaseSectionVals(valsBuf)
	vals := valsBuf[:]
	for sy := 0; sy < snapshot.height/16; sy++ {
		var blockCount, fluidCount int16
		for i, block := range snapshot.states[sy*4096 : (sy+1)*4096] {
			wire, err := snapshot.mapping.Encode(block)
			if err != nil {
				return fmt.Errorf("encode chunk %d,%d: %w", snapshot.cx, snapshot.cz, err)
			}
			vals[i] = wire
			// Section counts describe the encoded presentation. A visual
			// fallback may turn an authoritative solid into target air.
			// Heightmaps above continue to describe authoritative geometry.
			// LevelChunkSection counts states that are not isAir (cave
			// and void air included) and those carrying a fluid.
			if wire != air && !worldgen.IsAir(block) {
				blockCount++
				if worldgen.HasFluid(block) {
					fluidCount++
				}
			}
		}
		data.Short(blockCount)
		data.Short(fluidCount)
		encodePalettedContainer(data, vals, 4096, 4)
		writeChunkBiomeSection(data, snapshot.biome, snapshot.biomes, sy)
	}
	b.VarInt(int32(data.Len()))
	b.Raw(data.Bytes())
	return nil
}
