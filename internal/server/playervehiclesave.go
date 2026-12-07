package server

import (
	"slices"
	"strings"

	"mc-go/internal/nbt"
)

// nativeBoatRider identifies boats stored in the admitted rider's native file.
func (s *Server) nativeBoatRider(boat *Entity) *Session {
	if s.WorldDir == "" || boat.Dying || boat.Riding != 0 || len(boat.Passengers) != 1 {
		return nil
	}
	kind, _ := EntityTypeName(boat.Type)
	if !isBoatEntityName(kind) {
		return nil
	}
	rider := s.sessionForEntityID(boat.Passengers[0])
	if rider == nil || !rider.admitted || !rider.active.Load() || rider.state.Load() != StatePlay ||
		rider.riding.Load() != boat.ID || rider.dimName() != boat.Dim {
		return nil
	}
	return rider
}

func (s *Server) snapshotPlayerNativeBoat(sess *Session) map[string]any {
	id := sess.riding.Load()
	if id == 0 {
		return nil
	}
	boat, ok := s.entities.GetPtr(id)
	if !ok || s.nativeBoatRider(boat) != sess {
		return nil
	}
	kind, _ := EntityTypeName(boat.Type)
	entity := entitySaveMap(boat, s.clock.count, s.entities).m
	entity["id"] = "minecraft:" + kind
	return map[string]any{"Attach": uuidIntArray(boat.UUID), "Entity": entity}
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
	rawPassengers, hasPassengers := entity["Passengers"]
	passengers, typedPassengers := rawPassengers.(nbt.List)
	pos, positioned := nbtVec3(entity["Pos"])
	if !isBoatEntityName(name) || len(attach) != 4 || !slices.Equal(attach, uuid) ||
		hasPassengers && (!typedPassengers || len(passengers.Items) != 0) ||
		!positioned || !tpSpawnable(pos[0], pos[1], pos[2]) {
		return
	}
	identity := uuidFromInts(uuid)
	if identity == ([16]byte{}) || s.entityIDByUUID(identity) != 0 {
		return
	}
	boat := s.restoreVehicleNative(sess.dimension(), name, cloneNativeNBT(entity).(map[string]any), pos, identity)
	if boat == nil {
		return
	}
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
