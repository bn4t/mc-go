package server

import (
	"math"

	"mc-go/internal/world"
	"mc-go/internal/worldgen"
)

// A rider can leave a vehicle standing, crouching or crawling. Reuse
// the player's consumed dimensions, including a scaled rider's width.
var riderDismountPoses = [...]int32{0, 5, 3}

func riderDismountBounds(sess *Session, pose int32) [2]float64 {
	scale := sess.collisionScale
	if scale == 0 {
		scale = 1
	}
	half, height := playerPoseDimsAtScale(pose, scale)
	return [2]float64{half * 2, height}
}

// Equines try both sides, starting on the rider's main-hand side.
// The escape point stays at the computed offset within the block.
func (s *Server) equineExit(sess *Session, veh *Entity) (float64, float64, float64) {
	d := sess.dimension()
	dims := entityBBDims(veh)
	width := dims[0]
	side := float32(90)
	if sess.clientSettings().MainHand == 0 {
		side = -90
	}
	riderWidth := riderDismountBounds(sess, 0)[0]
	highest := veh.Y + float64(float32(dims[1])) + .75
	for _, turn := range [...]float32{side, -side} {
		dx, dz := horizontalEscape(float64(float32(width)), riderWidth, veh.Yaw+turn)
		x, z := veh.X+dx, veh.Z+dz
		for _, pose := range riderDismountPoses {
			bounds := riderDismountBounds(sess, pose)
			column := world.Pos{X: int(math.Floor(x)), Z: int(math.Floor(z))}
			for y := int(math.Floor(veh.Y)); float64(y) <= highest; y++ {
				column.Y = y
				if h, ok := dismountLanding(d, column, x, z, bounds); ok && h <= highest {
					s.setPlayerPose(sess, pose)
					return x, h, z
				}
			}
		}
	}
	return veh.X, veh.Y, veh.Z
}

// Striders use the rider's facing and land at the center of a cell.
// Scan down the reachable columns, omitting any cell filled with lava.
func (s *Server) striderExit(sess *Session, veh *Entity, yaw float32) (float64, float64, float64) {
	d := sess.dimension()
	dims := entityBBDims(veh)
	width := float64(float32(dims[0]))
	top := veh.Y + float64(float32(dims[1]))
	riderWidth := riderDismountBounds(sess, 0)[0]
	for _, offset := range [...]float32{0, -22.5, 22.5, -45, 45} {
		dx, dz := horizontalEscape(width, riderWidth, yaw+offset)
		cell := world.Pos{X: int(math.Floor(veh.X + dx)), Z: int(math.Floor(veh.Z + dz))}
		x, z := float64(cell.X)+.5, float64(cell.Z)+.5
		for y := int(math.Floor(top)); y >= int(math.Floor(veh.Y-.5)); y-- {
			cell.Y = y
			if worldgen.IsLava(d.w.GetBlock(cell)) {
				continue
			}
			for _, pose := range riderDismountPoses {
				if h, ok := dismountLanding(d, cell, x, z, riderDismountBounds(sess, pose)); ok {
					s.setPlayerPose(sess, pose)
					return x, h, z
				}
			}
		}
	}
	return veh.X, top, veh.Z
}
