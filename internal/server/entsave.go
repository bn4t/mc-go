package server

import (
	"math"
	"sort"
	"strings"

	"mc-go/internal/world"
)

// Entity persistence, in the real server's own format: alongside the
// chunk regions a dimension dir carries entities/r.<rx>.<rz>.mca —
// the same Anvil container holding per-chunk compounds whose Entities
// list holds the saved roots in that chunk.
//
// entitySaveMap already renders the vanilla compound (id, Pos,
// Motion, Rotation, UUID, the living and per-type fields, and the
// ExtraNBT carry-through that round-trips fields mc-go does not
// model). applyEntitySave reads those fields. Restore each supported
// root without broadcasting during startup.

// saveEntityRegions writes dir/entities for one dimension.
func (s *Server) saveEntityRegions(d *dimension) error {
	selection := s.captureNativeEntitySelectionOwned(d)
	if selection.err != nil {
		return selection.err
	}
	receipts := map[string]nativeEntityOwnership{d.name: selection.ownership}
	s.beginNativeEntityWritesOwned(receipts)
	if err := world.MergeEntityRegions(world.DimensionDir(s.WorldDir, d.name), s.RegionCompression, selection.rows); err != nil {
		return err
	}
	s.completeNativeEntityWritesOwned(receipts)
	return nil
}

// captureEntityRegionsOwned renders private NBT values while entity state is owned.
func (s *Server) captureEntityRegionsOwned(d *dimension) map[[2]int32][]map[string]any {
	return s.captureNativeEntitySelectionOwned(d).rows
}

func (s *Server) captureNativeEntitySelectionOwned(d *dimension) nativeEntitySelection {
	// Active-effect deadlines use the local simulation counter; world-age
	// base must not be subtracted from their saved remaining durations.
	now := s.clock.count
	groups := map[[2]int32][]map[string]any{}
	// IDs preserve record order within a restored slot. Keep that order when
	// saving again, including when an inactive slot still holds duplicates.
	entities := s.entities.Live()
	sort.Slice(entities, func(i, j int) bool { return entities[i].ID < entities[j].ID })
	for _, entity := range entities {
		e := *entity
		if e.Dim != d.name || !nativeEntityRootPresentForSave(&e) {
			continue
		}
		name, ok := EntityTypeName(e.Type)
		if !ok || !nativeEntityRootSaveable(&e) {
			continue
		}
		if s.nativeBoatRider(&e) != nil {
			continue
		}
		if e.Riding != 0 && nativePassengerTreeEntity(&e) {
			if parent, ok := s.entities.GetPtr(e.Riding); ok && parent.Dim == d.name && nativeEntityRootPresentForSave(parent) && nativePassengerTreeEntity(parent) && nativePassengerListed(parent, e.ID) {
				continue
			}
		}
		at := now
		if e.awaitingColumn {
			at = s.nativeEntityRegions[d.name].parkedAt
		}
		m := entitySaveMap(&e, at, s.entities).m
		// entitySaveMap's caller puts id on the /data reply itself;
		// on disk it is part of the compound, and a record without
		// one is dropped on load.
		m["id"] = "minecraft:" + name
		c := [2]int32{int32(math.Floor(e.X)) >> 4, int32(math.Floor(e.Z)) >> 4}
		groups[c] = append(groups[c], cloneNativeNBT(m).(map[string]any))
	}
	return s.selectNativeEntityRecordsOwned(d.name, groups)
}

// restoreEntities respawns one dimension's saved entity compounds.
// It runs once at boot, after the dimension's chunks load.
func (s *Server) restoreEntities(d *dimension) error {
	chunks, err := world.LoadEntityRegionChunks(world.DimensionDir(s.WorldDir, d.name))
	state := s.newNativeEntityRegionStateOwned(d.name)
	state.observed, state.loadErr = true, err
	if err != nil {
		return err
	}
	for chunk, rows := range chunks {
		for _, save := range rows {
			original := cloneNativeNBT(save).(map[string]any)
			var entity *Entity
			if nativeEntityRootNameRestorable(save) && nativeEntityCompositeRestorable(save) {
				entity = s.restoreEntityRecordOwned(d, save)
			}
			if nativeEntityRootSaveable(entity) {
				state.owned[chunk] = true
				state.boatRoots.record(save, chunk)
				// Vehicle trees and boss encounters have separate arrival paths.
				if waitsForNativeColumn(entity) {
					if state.pending == nil {
						state.pending = map[[2]int][]int32{}
					}
					cx, cz := chunkCenterAt(entity.X, entity.Z)
					key := [2]int{cx, cz}
					state.pending[key] = append(state.pending[key], entity.ID)
				}
			} else {
				state.opaque[chunk] = append(state.opaque[chunk], original)
			}
		}
	}
	return nil
}

func waitsForNativeColumn(e *Entity) bool {
	if e.Riding != 0 || len(e.Passengers) != 0 {
		return false
	}
	if e.Living {
		return e.dragon == nil
	}
	name, _ := EntityTypeName(e.Type)
	return name == "item" || name == "firework_rocket" || name == "tnt" || isWindCharge(name)
}

func (s *Server) restoreEntityRecordOwned(d *dimension, save map[string]any) *Entity {
	idStr, _ := save["id"].(string)
	name := strings.TrimPrefix(idStr, "minecraft:")
	pos, ok := nbtVec3(save["Pos"])
	if !ok {
		return nil
	}
	var uuid [16]byte
	if u, ok := save["UUID"].([]int32); ok && len(u) == 4 {
		uuid = uuidFromInts(u)
	}
	if name == "end_crystal" {
		return s.restoreEndCrystal(d, save, pos)
	}
	if name == "ender_dragon" {
		return s.restoreEnderDragon(d, save, pos)
	}
	if name == "command_block_minecart" {
		return s.restoreCommandMinecart(d, save, pos, uuid)
	}
	if ordinaryVehicle(name) {
		return s.restoreVehicleNative(d, name, save, pos, uuid)
	}
	if name == "item" {
		stack := savedEntityStack(save["Item"])
		if stack.Empty() {
			return nil
		}
		entity := s.entities.Spawn(&Entity{Type: mustEntityType("item"), Dim: d.name, X: pos[0], Y: pos[1], Z: pos[2], Item: stack})
		entity.ItemHP = int32(itemSavedShort(save["Health"], 5))
		applyItemTouchSave(entity, save)
		if motion, ok := nbtVec3(save["Motion"]); ok {
			entity.MotionX, entity.MotionY, entity.MotionZ = motion[0], motion[1], motion[2]
		}
		entity.UUID = uuid
		return entity
	}
	var entity *Entity
	if isWindCharge(name) {
		// A saved charge has no living attributes. Preserve the stored
		// position and let the common save decoder restore its flight.
		entity = s.entities.Spawn(&Entity{Type: mustEntityType(name), Dim: d.name, X: pos[0], Y: pos[1], Z: pos[2]})
		entity.Dormant = s.shouldPark(d.name)
	} else {
		entity, ok = s.summonMobRaw(d, name, pos[0], pos[1], pos[2], false, false)
		if !ok {
			return nil
		}
	}
	if uuid != [16]byte{} {
		entity.UUID = uuid
	}
	s.applyEntitySave(entity, save)
	restoreNativeLivingDeathSave(entity, save)
	s.restoreNativePassengers(d, entity, save)
	// Native pairing alone describes a newly loaded entity; the stored motion
	// keeps its prior needsSync behavior without a duplicate metadata update.
	entity.finishNativeMetadata()
	return entity
}

// A loaded mob has already advertised its saved values at pairing.
// Its first live edit must compare against those values, including a
// transition back to a default such as clearing NoAI.
func (e *Entity) finishNativeMetadata() {
	e.dataSync = nil
	e.MetaDirty = false
	if e.Type == mustEntityType("tnt") {
		e.tntFuseDirty, e.tntBlockDirty = false, false
		e.baseNameDirty, e.baseNameVisibleDirty = false, false
	}
	if name, _ := EntityTypeName(e.Type); name == "tnt" || name == "firework_rocket" || isWindCharge(name) {
		e.baseSilentDirty = false
		e.rocketAngleDirty = false
		e.noGravityDirty = false
		e.noGravitySent = e.NoGravity
	}
	if e.Living {
		e.metaInited = true
		e.metaSent = snapLivingMeta(e)
	}
}
