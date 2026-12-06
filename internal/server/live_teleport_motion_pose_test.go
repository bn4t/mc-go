package server

import (
	"testing"

	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

func TestLiveTeleportMotionUsesCurrentPosition(t *testing.T) {
	for _, tc := range []struct {
		name string
		push bool
	}{
		{name: "same-position-airborne-echo"},
		{name: "independent-piston-displacement", push: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// The admitted test player starts grounded at (320.5, 1, 320.5).
			s := joinPrepTestServer(t, func(pos world.Pos) world.Block {
				if pos == (world.Pos{X: 320, Y: 0, Z: 320}) {
					return world.Stone
				}
				return world.Air
			})
			sess := livePrepSession(t, s, "LiveMotionPose")
			d := s.dims[dimOverworld]
			s.simulationAction(func() {
				x, y, z, yaw, pitch, ground := sess.Pos()
				entity := s.entities.Spawn(&Entity{
					UUID: sess.getUUID(), Type: mustEntityType("player"), javaPlayer: sess,
					Dim: d.name, X: x, Y: y, Z: z, Yaw: yaw, Pitch: pitch, HeadYaw: yaw, Grounded: ground,
				})
				sess.setEntityID(entity.ID)
				sess.setMode(GameModeSurvival)
				sess.loaded.Store(true)
			})

			arrival := [3]float64{321.5, 8, 321.5}
			if !s.TeleportPlayer(sess.getName(), arrival[0], arrival[1], arrival[2]) {
				t.Fatal("public teleport rejected the admitted player")
			}
			var confirmation protocol.Packet
			for _, packet := range readPumpQueue(t, sess) {
				if packet.ID == IDPlaySyncPos {
					id, err := protocol.NewPacketReader(packet.Data).VarInt()
					if err != nil || confirmation.Data != nil {
						t.Fatalf("invalid or duplicate serialized teleport: ID=%d error=%v", id, err)
					}
					confirmation = protocol.Packet{ID: IDPlayTeleportConfirmSB, Data: protocol.AppendVarInt(nil, id)}
				}
			}
			if confirmation.Data == nil {
				t.Fatal("public teleport emitted no owner position packet")
			}

			s.simulationAction(func() {
				beforeEcho := sess.supportMotionPending
				s.routeTeleportConfirm(sess, confirmation)
				x, y, z, _, _, ground := sess.Pos()
				if got := [3]float64{x, y, z}; got != arrival || !ground {
					t.Fatalf("committed teleport pose %v ground=%t, want %v with original ground flag", got, ground, arrival)
				}

				want := arrival
				ticket := sess.teleportNext.Load()
				if tc.push {
					// The moving block's existing push path replaces the owner
					// pose without publishing a new player position packet.
					cell := world.Pos{X: 321, Y: 8, Z: 321}
					s.pistonPushTick(d, movingPiston{dim: d.name, pos: cell, dir: rsEast, state: world.Stone, extend: true}, .5)
					want[0] += .5
				} else {
					var move protocol.Buffer
					for _, coordinate := range arrival {
						move.Double(coordinate)
					}
					move.Byte(0)
					s.handleMove(sess, protocol.Packet{ID: IDPlayMovePosSB, Data: move.Bytes()})
				}
				x, y, z, _, _, ground = sess.Pos()
				if got := [3]float64{x, y, z}; got != want || ground || sess.teleportNext.Load() != ticket {
					t.Fatalf("applied pose %v ground=%t ticket=%d, want %v airborne with ticket %d",
						got, ground, sess.teleportNext.Load(), want, ticket)
				}

				// Explicit owner tracker frames keep both operations before
				// ordinary air travel has a chance to start.
				afterEcho := sess.supportMotionPending
				ready := chunkSpawnReady(d, 20, 20)
				ordinary := s.canContinueAirborneMotion(sess, x, y, z)
				supported := s.playerHasFootSupportAt(sess, x, y, z)
				pending := sess.teleportTravelPending
				gravity := s.playerTravelGravity(sess)
				beforeTracking, _ := s.entities.Get(sess.entityID.Load())
				riding, gone, sleeping := sess.riding.Load(), sess.gone(), sess.sleeping.Load()
				s.playerHeadTrackingTick(sess)
				pendingAfterFirst := sess.supportMotionPending
				s.playerHeadTrackingTick(sess)
				entity, ok := s.entities.Get(sess.entityID.Load())
				if !ok {
					t.Fatal("player entity disappeared")
				}
				if got := [3]float64{entity.X, entity.Y, entity.Z}; got != want {
					t.Fatalf("tracked entity moved to %v, want %v", got, want)
				}
				if tc.push {
					if entity.MotionY != 0 {
						t.Fatalf("teleport travel started at the displaced pose: MotionY=%g", entity.MotionY)
					}
				} else if entity.MotionY >= 0 {
					t.Fatalf("same-position airborne echo stopped teleport travel: MotionY=%g, pending before/after echo, first/last tracking=%d/%d/%d/%d, terrain ready=%t, ordinary=%t, supported=%t, position/ticket=%+v/%d, gravity=%g, grounded=%t, before velocity=%g/%g/%g Java owner=%t, gone=%t sleeping=%t riding=%d", entity.MotionY, beforeEcho, afterEcho, pendingAfterFirst, sess.supportMotionPending, ready, ordinary, supported, pending, sess.teleportNext.Load(), gravity, entity.Grounded, beforeTracking.MotionX, beforeTracking.MotionY, beforeTracking.MotionZ, beforeTracking.javaPlayer == sess, gone, sleeping, riding)
				}
			})
		})
	}
}
