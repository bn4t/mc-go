package server

import (
	"math/rand"
	"strconv"

	"mc-go/internal/world"
)

// Adding fuel changes the comparator output and triggers the charge
// sound. Only placement of the glowstone block credits its use statistic.
func (s *Server) chargeRespawnAnchor(sess *Session, d *dimension, pos world.Pos, state world.Block) bool {
	count := respawnAnchorCharges(state)
	if count >= 4 {
		return false
	}
	next, ok := world.WithProperty(state, "charges", strconv.Itoa(count+1))
	if !ok {
		return false
	}
	s.rsWriteBlock(d, pos, next, state, nil)
	s.emitGameEvent(d, "block_change", float64(pos.X)+.5, float64(pos.Y)+.5, float64(pos.Z)+.5, sess, "")
	s.blockSoundAt(d, pos, "block.respawn_anchor.charge", 1, 1)
	return true
}

// A charged anchor registers a spawn in the Nether and explodes elsewhere.
// Fuel interactions have priority over registration when the anchor has room.
func (s *Server) useRespawnAnchor(sess *Session, d *dimension, pos world.Pos, state world.Block, off ItemStack) bool {
	if bstate(state) != "respawn_anchor" {
		return false
	}
	charges := respawnAnchorCharges(state)
	glowstone := world.ItemIDs["glowstone"]
	if charges == 0 || charges < 4 && !off.Empty() && off.ID == glowstone {
		return false
	}
	if d.name != dimNether {
		shielded := anchorWaterShield(d, pos)
		s.setNaturalBlock(d, pos, world.Air)
		s.explodeRespawnBlock(d, pos, shielded)
		s.swingRespawnBlock(sess)
		return true
	}
	point := playerRespawnPoint{Dimension: d.name, Pos: [3]int{pos.X, pos.Y, pos.Z}}
	previous := sess.respawnPoint()
	if previous.Dimension == point.Dimension && previous.Pos == point.Pos {
		return true
	}
	sess.setRespawnPoint(point)
	s.sendSystemChatComponent(sess, component{translate: "block.minecraft.set_spawn"})
	s.blockSoundAt(d, pos, "block.respawn_anchor.set_spawn", 1, 1)
	s.swingRespawnBlock(sess)
	return true
}

// Water above the anchor always reaches the blast. A side source
// also suffices, including a waterlogged neighbor. A lateral flow
// needs enough depth to spread and cannot be draining into water.
func anchorWaterShield(d *dimension, pos world.Pos) bool {
	for _, near := range waterContacts(pos) {
		kind, level, _ := fluidOf(d.w.GetBlock(near))
		if kind != fluidWater {
			continue
		}
		if near.Y > pos.Y || level == 0 {
			return true
		}
		if level == fluidMaxLevel {
			continue
		}
		below, _, _ := fluidOf(d.w.GetBlock(posBelow(near, 1)))
		if below != fluidWater {
			return true
		}
	}
	return false
}

func respawnAnchorCharges(state world.Block) int {
	value, _ := world.StateProperty(state, "charges")
	charges, _ := strconv.Atoi(value)
	return charges
}

func (s *Server) anchorDeathRespawn(d *dimension, pos world.Pos, state world.Block, forced bool) (personalRespawnArrival, bool) {
	charges := respawnAnchorCharges(state)
	if charges == 0 && !forced {
		return personalRespawnArrival{}, false
	}
	stand, ok := s.anchorStandUpPosition(d, pos)
	if !ok {
		return personalRespawnArrival{}, false
	}
	if !forced {
		next, ok := world.WithProperty(state, "charges", strconv.Itoa(charges-1))
		if !ok {
			return personalRespawnArrival{}, false
		}
		s.rsWriteBlock(d, pos, next, state, nil)
	}
	return personalRespawnArrival{position: stand, yaw: respawnFacingYaw(pos, stand), anchor: true}, true
}

func (s *Server) anchorStandUpPosition(d *dimension, anchor world.Pos) ([3]float64, bool) {
	ring := [...]struct{ x, z int }{
		{0, -1}, {-1, 0}, {0, 1}, {1, 0}, {-1, -1}, {1, -1}, {-1, 1}, {1, 1},
	}
	border := s.borderFor(d.name)
	s.borderMu.Lock()
	minX, maxX, minZ, maxZ := border.bounds()
	s.borderMu.Unlock()

	standAt := func(p world.Pos, safe bool) ([3]float64, bool) {
		const halfWidth = float64(float32(0.6) / 2)
		const edgeTolerance = float64(float32(1e-5))
		x, z := float64(p.X)+0.5, float64(p.Z)+0.5
		if x-halfWidth < minX || x+halfWidth-edgeTolerance >= maxX ||
			z-halfWidth < minZ || z+halfWidth-edgeTolerance >= maxZ {
			return [3]float64{}, false
		}
		return s.findSafeDismountLocation(d, p, safe)
	}
	for _, safe := range [...]bool{true, false} {
		for _, dy := range [...]int{0, -1, 1} {
			for _, offset := range ring {
				p := world.Pos{X: anchor.X + offset.x, Y: anchor.Y + dy, Z: anchor.Z + offset.z}
				if stand, ok := standAt(p, safe); ok {
					return stand, true
				}
			}
		}
		if stand, ok := standAt(posAbove(anchor, 1), safe); ok {
			return stand, true
		}
	}
	return [3]float64{}, false
}

func sendRespawnAnchorDeplete(sess *Session, pos [3]int) {
	id := soundEventIDs["block.respawn_anchor.deplete"]
	body := registeredSoundBody(id, srcBlocks, float64(pos[0]), float64(pos[1]), float64(pos[2]), 1, 1, rand.Int63())
	_ = sess.write(sess.ids().PlaySound, body)
}
