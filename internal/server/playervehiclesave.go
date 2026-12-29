package server

import (
	"maps"
	"slices"
	"strings"

	"mc-go/internal/nbt"
	"mc-go/internal/world"
)

// nativeBoatRider identifies boats stored in the admitted rider's native file.
func (s *Server) nativeBoatRider(boat *Entity) *Session {
	if len(boat.Passengers) != 1 {
		return nil
	}
	rider := s.sessionForEntityID(boat.Passengers[0])
	if !s.playerOwnsNativeBoat(rider, boat) {
		return nil
	}
	return rider
}

func (s *Server) playerOwnsNativeBoat(rider *Session, boat *Entity) bool {
	if rider == nil || s.WorldDir == "" || boat.Dying || boat.Riding != 0 ||
		len(boat.Passengers) != 1 || boat.Passengers[0] != rider.entityID.Load() {
		return false
	}
	kind, _ := EntityTypeName(boat.Type)
	// A disconnect packet leaves Play as soon as it is queued. The rider still
	// owns the boat until the connection's cleanup has saved both.
	state := rider.state.Load()
	return isBoatEntityName(kind) && rider.admitted && rider.active.Load() &&
		(state == StatePlay || state == stateDisconnecting) &&
		rider.riding.Load() == boat.ID && rider.dimName() == boat.Dim
}

func (s *Server) playerNativeBoat(sess *Session) *Entity {
	id := sess.riding.Load()
	if id == 0 {
		return nil
	}
	boat, ok := s.entities.GetPtr(id)
	if !ok || !s.playerOwnsNativeBoat(sess, boat) {
		return nil
	}
	return boat
}

func (s *Server) snapshotPlayerNativeBoat(sess *Session) map[string]any {
	boat := s.playerNativeBoat(sess)
	if boat == nil {
		return nil
	}
	kind, _ := EntityTypeName(boat.Type)
	root := *boat
	// The player file's Attach identifies the rider relationship.
	root.Passengers = nil
	entity := entitySaveMap(&root, s.clock.count, s.entities).m
	delete(entity, "Passengers")
	entity["id"] = "minecraft:" + kind
	return map[string]any{"Attach": uuidIntArray(boat.UUID), "Entity": entity}
}

// retireSavedBoatRegionsOwned removes previous world records after the
// player's RootVehicle write has succeeded and earlier world writes are joined.
func (s *Server) retireSavedBoatRegionsOwned(saved playerPersist) error {
	entity, _ := saved.RootVehicle["Entity"].(map[string]any)
	rawID, _ := entity["id"].(string)
	kind := strings.TrimPrefix(rawID, "minecraft:")
	attach, _ := saved.RootVehicle["Attach"].([]int32)
	if len(attach) != 4 || !isBoatEntityName(kind) {
		return nil
	}
	id := uuidFromInts(attach)
	for dim, state := range s.nativeEntityRegions {
		chunks := state.boatRoots[id]
		if state.dir != s.WorldDir || len(chunks) == 0 {
			continue
		}
		dir := world.DimensionDir(s.WorldDir, dim)
		replacements := make(map[[2]int32][]map[string]any)
		for chunk := range chunks {
			rows, err := world.LoadEntityRegionChunk(dir, chunk)
			if err != nil {
				return err
			}
			count := len(rows)
			rows = slices.DeleteFunc(rows, func(row map[string]any) bool {
				name, _ := row["id"].(string)
				uuid, _ := row["UUID"].([]int32)
				return strings.TrimPrefix(name, "minecraft:") == kind && slices.Equal(uuid, attach)
			})
			if len(rows) != count {
				replacements[chunk] = rows
			}
		}
		if err := world.MergeEntityRegions(dir, s.RegionCompression, replacements); err != nil {
			return err
		}
		delete(state.boatRoots, id)
	}
	return nil
}

// restoreSavedNativeBoatOwned runs once the opening Play packets are queued.
func (s *Server) restoreSavedNativeBoatOwned(sess *Session, player *Entity) {
	if sess.ver.Protocol != ProtocolVersion || sess.dead {
		return
	}
	saved, ok := s.savedPlayerForSession(sess)
	if !ok || saved.RootVehicle == nil {
		return
	}
	entity, _ := saved.RootVehicle["Entity"].(map[string]any)
	id, _ := entity["id"].(string)
	name := strings.TrimPrefix(id, "minecraft:")
	attach, _ := saved.RootVehicle["Attach"].([]int32)
	uuid, _ := entity["UUID"].([]int32)
	pos, positioned := nbtVec3(entity["Pos"])
	if !isBoatEntityName(name) || len(attach) != 4 || !slices.Equal(attach, uuid) ||
		!nativeBoatPassengerListMatches(entity, player.UUID) ||
		!positioned || !tpSpawnable(pos[0], pos[1], pos[2]) {
		return
	}
	identity := uuidFromInts(uuid)
	if identity == ([16]byte{}) {
		return
	}
	dim := sess.dimension()
	duplicates, replaceable := s.coldNativeBoatDuplicates(dim, name, identity)
	if !replaceable {
		return
	}
	root := cloneNativeNBT(entity).(map[string]any)
	delete(root, "Passengers")
	boat := s.restoreVehicleNative(dim, name, root, pos, identity)
	if boat == nil {
		return
	}
	for _, duplicate := range duplicates {
		s.entities.Remove(duplicate)
	}
	s.broadcastEntityRemoveIn(dim.name, nil, duplicates)
	boat.Passengers = []int32{player.ID}
	boat.VehAnchor = pos
	player.Riding = boat.ID
	sess.riding.Store(boat.ID)
	x, y, z := playerSeatPos(boat, player.ID, sess.collisionScale)
	_, _, _, yaw, pitch, ground := sess.Pos()
	sess.setPos(x, y, z, yaw, pitch, ground)
	s.entities.Update(player.ID, x, y, z, yaw, pitch, ground)
	s.sendStartRidingAnswer(sess, boat, x, y, z)
	s.broadcastEntitySpawnIn(boat.Dim, nil, *boat)
}

// Native boot loads region entities eagerly. A player file can claim the UUID
// when every live copy accounts for one owned root in an inactive region slot.
func (s *Server) coldNativeBoatDuplicates(dim *dimension, name string, uuid [16]byte) ([]int32, bool) {
	s.entities.mu.RLock()
	var copies []*Entity
	for _, entity := range s.entities.byID {
		if entity.UUID == uuid {
			copies = append(copies, entity)
		}
	}
	s.entities.mu.RUnlock()
	if len(copies) == 0 {
		session := s.sessionByUUID(uuid)
		return nil, session == nil || session.entityID.Load() == 0
	}
	state := s.nativeEntityRegions[dim.name]
	if state == nil || state.dir != s.WorldDir {
		return nil, false
	}
	remaining := maps.Clone(state.boatRoots[uuid])
	ids := make([]int32, 0, len(copies))
	for _, boat := range copies {
		kind, _ := EntityTypeName(boat.Type)
		if kind != name || boat.Dim != dim.name || boat.Dying || boat.Riding != 0 || len(boat.Passengers) != 0 {
			return nil, false
		}
		cx, cz := chunkCenterAt(boat.X, boat.Z)
		slot := [2]int32{int32(cx), int32(cz)}
		count := remaining[slot]
		if count == 0 || s.nativeBoatColumnActive(dim, cx, cz) {
			return nil, false
		}
		if count == 1 {
			delete(remaining, slot)
		} else {
			remaining[slot] = count - 1
		}
		ids = append(ids, boat.ID)
	}
	if len(remaining) != 0 {
		return nil, false
	}
	return ids, true
}

// Older mc-go player files also embedded the same rider in the boat compound.
func nativeBoatPassengerListMatches(entity map[string]any, rider [16]byte) bool {
	raw, exists := entity["Passengers"]
	if !exists {
		return true
	}
	passengers, ok := raw.(nbt.List)
	if !ok {
		return false
	}
	switch len(passengers.Items) {
	case 0:
		return true
	case 1:
		passenger, _ := passengers.Items[0].(map[string]any)
		uuid, _ := passenger["UUID"].([]int32)
		return passengers.Elem == nbt.TagCompound && passenger["id"] == "minecraft:player" &&
			len(uuid) == 4 && uuidFromInts(uuid) == rider
	default:
		return false
	}
}
