package server

import (
	"errors"
	"math"

	"mc-go/internal/protocol"
)

type javaSpectatorSelection struct {
	entityID int32
	present  bool
}

// Official 26.1/26.2 codec constants and independent live wire observations
// establish different bodies at the same packet ID:775 raw entity2 is02,
// 776 OptionalInt entity2 is03. Empty776 selection is not a reset request.
func (p *javaProfile) decodeSpectatorSelection(r *protocol.PacketReader) (javaSpectatorSelection, error) {
	value, err := r.VarInt()
	if err != nil {
		return javaSpectatorSelection{}, err
	}
	switch p.version.Protocol {
	case 775:
		if value < 0 {
			return javaSpectatorSelection{}, errors.New("invalid spectator entity ID")
		}
		return javaSpectatorSelection{entityID: value, present: true}, nil
	case 776:
		if value == 0 {
			return javaSpectatorSelection{}, nil
		}
		return javaSpectatorSelection{entityID: value - 1, present: true}, nil
	default:
		return javaSpectatorSelection{}, errors.New("unmeasured spectator selection codec")
	}
}

// startSpectatingOwned is shared by the command and both Java packet codecs.
// The position correction precedes the camera packet on the wire.
func (s *Server) startSpectatingOwned(sender *Session, target *dataEntity) bool {
	if sender == nil || target == nil || sender.mode() != GameModeSpectator {
		return false
	}
	targetID := int32(0)
	targetDimension := ""
	if target.sess != nil {
		if target.sess == sender || target.sess.state.Load() != StatePlay || target.sess.gone() {
			return false
		}
		targetID, targetDimension = target.sess.entityID.Load(), target.sess.dimName()
	} else if target.mob != nil {
		targetID, targetDimension = target.mob.ID, target.mob.Dim
		if targetDimension == "" {
			targetDimension = dimOverworld
		}
	}
	if targetID == 0 || targetID == sender.entityID.Load() || targetDimension != sender.dimName() {
		return false
	}
	x, y, z, pitch, yaw := target.posRot()
	if sender.ver.Protocol == ProtocolVersion {
		if sender.cameraTarget == targetID {
			return true
		}
		_, _, _, currentYaw, currentPitch, _ := sender.Pos()
		yaw, pitch = float64(currentYaw), float64(currentPitch)
	}
	if !s.teleportPlayerRot(sender.getName(), x, y, z, float32(yaw), float32(pitch)) {
		return false
	}
	if !sendSpectatorCamera(sender, targetID) {
		return false
	}
	if sender.ver.Protocol == ProtocolVersion {
		sender.cameraTarget = targetID
	}
	return true
}

func sendSpectatorCamera(sess *Session, entityID int32) bool {
	var camera protocol.Buffer
	camera.VarInt(entityID)
	return sess.write(sess.ids().PlaySetCamera, camera.Bytes()) == nil
}

func (s *Server) resetSpectatorCameraOwned(sess *Session) {
	if sess.cameraTarget == 0 {
		return
	}
	sess.cameraTarget = 0
	x, y, z, yaw, pitch, _ := sess.Pos()
	if s.teleportPlayerRot(sess.getName(), x, y, z, yaw, pitch) {
		sendSpectatorCamera(sess, sess.entityID.Load())
	}
}

// Spectator Action selects pickable entities. The /spectate command
// resolves its own targets and does not use this packet restriction.
func spectatorTargetPickable(target *dataEntity) bool {
	if target.sess != nil {
		return target.sess.mode() != GameModeSpectator
	}
	e := target.mob
	name, ok := EntityTypeName(e.Type)
	if !ok || armorStandIsMarker(e) {
		return false
	}
	switch name {
	case "ender_dragon", "player": // Dragon parts and live player sessions have separate identities.
		return false
	case "interaction", "item_frame", "glow_item_frame", "painting", "leash_knot",
		"end_crystal", "falling_block", "tnt", "shulker_bullet":
		return true
	}
	_, living := entityAttrBases[name]
	return living || isBoatEntityName(name) || isMinecartName(name) || entityTypeInTag(name, "redirectable_projectile")
}

// The target's block position is tested against the border geometry
// for this tick, including the previous diameter during a transition.
func (s *Server) spectatorTargetInsideBorder(dim string, x, z float64) bool {
	b := s.borderFor(dim)
	s.borderMu.Lock()
	minX, maxX, minZ, maxZ := b.bounds()
	s.borderMu.Unlock()
	bx, bz := math.Floor(x), math.Floor(z)
	return bx >= minX && bx < maxX && bz >= minZ && bz < maxZ
}

func (s *Server) applySpectatorSelectionOwned(sess *Session, selection javaSpectatorSelection) {
	if !selection.present || sess.mode() != GameModeSpectator {
		return
	}
	target := s.spectatorTarget(selection.entityID)
	if target == nil {
		return
	}
	if sess.ver.Protocol == ProtocolVersion {
		x, y, z, _, _ := target.posRot()
		if !spectatorTargetPickable(target) || !s.spectatorTargetInsideBorder(sess.dimName(), x, z) {
			return
		}
		width, height := target.aabbDims()
		if target.sess != nil {
			body := chestBoundsOf(target.sess)
			width, height = 2*body.half, body.height
		}
		if !withinPlayerEntityRange(sess, x, y, z, width, height, 3) {
			return
		}
	}
	s.startSpectatingOwned(sess, target)
}

func (s *Server) spectatorTarget(id int32) *dataEntity {
	if player := s.sessionByEntityID(id); player != nil {
		return &dataEntity{sess: player}
	}
	if entity, ok := s.entities.GetPtr(id); ok {
		return &dataEntity{mob: entity}
	}
	return nil
}

func (s *Server) followSpectatorCameraOwned(sess *Session) {
	if sess.cameraTarget == 0 {
		return
	}
	target := s.spectatorTarget(sess.cameraTarget)
	if !spectatorTargetAlive(target, sess.dimName()) {
		s.resetSpectatorCameraOwned(sess)
		return
	}
	x, y, z, pitch, yaw := target.posRot()
	pose := sess.playerRecord.position()
	if x != pose.X || y != pose.Y || z != pose.Z || float32(yaw) != pose.Yaw || float32(pitch) != pose.Pitch {
		oldX, oldZ := int(math.Floor(pose.X))>>4, int(math.Floor(pose.Z))>>4
		newX, newZ := int(math.Floor(x))>>4, int(math.Floor(z))>>4
		pose.X, pose.Y, pose.Z, pose.Yaw, pose.Pitch = x, y, z, float32(yaw), float32(pitch)
		s.commitPlayerPoseOwned(&sess.playerRecord, pose)
		if oldX != newX || oldZ != newZ {
			_ = s.sendWindow(sess, newX, newZ)
			s.sendCenterChunk(sess, newX, newZ)
		}
	}
	if sess.sneaking {
		s.resetSpectatorCameraOwned(sess)
	}
}

func spectatorTargetAlive(target *dataEntity, dimension string) bool {
	if target == nil {
		return false
	}
	if p := target.sess; p != nil {
		return p.state.Load() == StatePlay && !p.dead && !p.gone() && p.dimName() == dimension
	}
	e := target.mob
	return !e.Dormant && !e.Dying && e.Type != mustEntityType("player") &&
		(e.Dim == dimension || e.Dim == "" && dimension == dimOverworld)
}
