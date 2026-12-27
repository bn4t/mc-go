package server

import (
	"math"
	"testing"

	"mc-go/internal/world"
)

func TestPrimedTNTClipAndRebound(t *testing.T) {
	s := simulationTestServer(t)
	d := s.dims[dimOverworld]
	for _, trial := range []struct {
		name          string
		at            world.Pos
		block         string
		start, move   [3]float64
		noGravity     bool
		pos, velocity [3]float64
		ground        bool
		fall          float64
	}{
		{"floor", world.Pos{X: 8, Y: 131, Z: 8}, "bedrock", [3]float64{8.5, 132, 8.5}, [3]float64{}, false, [3]float64{8.5, 132, 8.5}, [3]float64{}, true, 0},
		{"slide", world.Pos{X: 11, Y: 131, Z: 8}, "bedrock", [3]float64{11.5, 132.125, 8.5}, [3]float64{.25, -.2, 0}, false, [3]float64{11.75, 132, 8.5}, [3]float64{.17150000333786009, 0, 0}, true, 0},
		{"side", world.Pos{X: 13, Y: 133, Z: 12}, "bedrock", [3]float64{12.5, 133, 12.5}, [3]float64{.4, 0, 0}, true, [3]float64{12.509999990463257, 133, 12.5}, [3]float64{}, false, 0},
		{"ceiling", world.Pos{X: 5, Y: 134, Z: 12}, "bedrock", [3]float64{5.5, 133, 12.5}, [3]float64{0, .16, 0}, false, [3]float64{5.5, 133.0199999809265, 12.5}, [3]float64{}, false, 0},
		{"slime", world.Pos{X: 5, Y: 131, Z: 9}, "slime_block", [3]float64{5.5, 132.1, 9.5}, [3]float64{0, -.25, 0}, false, [3]float64{5.5, 132, 9.5}, [3]float64{0, -.11826561245729786, 0}, true, 0},
		{"along wall", world.Pos{X: 11, Y: 133, Z: 14}, "bedrock", [3]float64{11.5, 133.3, 13.5}, [3]float64{.22, 0, .125}, false, [3]float64{11.72, 133.26000000000002, 13.509999990463257}, [3]float64{.21560000419616698, -.03920000076293945, 0}, false, .03999999910593033},
	} {
		d.w.SetBlock(trial.at, world.BlockStateMust(trial.block))
		e, ok := s.summonMobRawSpawn(d, "tnt", trial.start[0], trial.start[1], trial.start[2], false, false)
		if !ok {
			t.Fatal("TNT")
		}
		e.NoGravity = trial.noGravity
		e.MotionX, e.MotionY, e.MotionZ = trial.move[0], trial.move[1], trial.move[2]
		s.tntEntityTick(e)
		pos := [3]float64{e.X, e.Y, e.Z}
		velocity := [3]float64{e.MotionX, e.MotionY, e.MotionZ}
		saved, ok := nbtVec3(entitySaveMap(e, 0, s.entities).m["Motion"])
		if !ok || saved != trial.velocity || saved[1] == 0 && math.Signbit(saved[1]) {
			t.Errorf("%s saved motion %v", trial.name, saved)
		}
		if pos != trial.pos || velocity != trial.velocity || e.Grounded != trial.ground || e.FallDist != trial.fall || e.Fuse != 79 || e.MotionY == 0 && math.Signbit(e.MotionY) != e.Grounded {
			t.Errorf("%s position %v velocity %v grounded %t fall %g fuse %d", trial.name, pos, velocity, e.Grounded, e.FallDist, e.Fuse)
		}
	}
}
