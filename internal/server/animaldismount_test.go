package server

import (
	"testing"

	"mc-go/internal/world"
)

func TestAnimalDismountColumns(t *testing.T) {
	s := simulationTestServer(t)
	rider := entityViewer(t, s, ProtocolVersion, "SideRider")
	s.simulationAction(func() {
		d := s.dims[dimOverworld]
		cell := func(x, y, z int, b world.Block) { d.w.SetBlock(world.Pos{X: x, Y: y, Z: z}, b) }
		for x := 9; x <= 11; x++ {
			for z := -1; z <= 1; z++ {
				cell(x, 9, z, world.Stone)
			}
		}
		rider.infoMu.Lock()
		rider.info.MainHand = 1
		rider.infoMu.Unlock()
		check := func(kind string, vehicle, riderYaw float32, want [3]float64) {
			t.Helper()
			animal := &Entity{Type: mustEntityType(kind), Dim: dimOverworld, X: 10.5, Y: 10, Z: .5, Yaw: vehicle}
			x, y, z := s.dismountPos(rider, animal, riderYaw)
			if got := [3]float64{x, y, z}; got != want {
				t.Fatalf("%s yaw %g look %g got %v want %v", kind, vehicle, riderYaw, got, want)
			}
		}
		check("horse", 44, 0, [3]float64{9.501752800579197, 10, -.4638193949744944})
		rider.infoMu.Lock()
		rider.info.MainHand = 0
		rider.infoMu.Unlock()
		check("horse", 44, 0, [3]float64{11.498247199420803, 10, 1.4639086014989493})
		rider.infoMu.Lock()
		rider.info.MainHand = 1
		rider.infoMu.Unlock()
		check("llama", 27, 11, [3]float64{9.749995000000126, 10, .1178714828058231})
		for h := 10; h < 13; h++ {
			cell(9, h, 0, world.Stone)
		}
		check("horse", 0, 0, [3]float64{11.498247199420803, 10, .5})
		check("camel", 0, 0, [3]float64{9.34999496423734, 13, .5000000000000001})
		for h := 10; h < 13; h++ {
			cell(11, h, 0, world.Stone)
		}
		check("horse", 0, 0, [3]float64{10.5, 10, .5})
		check("sheep", 0, 0, [3]float64{9.5, 10, -.5})
		check("strider", 90, 0, [3]float64{10.5, 10, 1.5})
		cell(10, 10, 1, world.BlockStateMust("lava"))
		check("strider", 90, 0, [3]float64{11.5, 10, 1.5})
		cell(10, 10, 1, world.Air)
		cell(10, 9, 1, world.Air)
		cell(10, 8, 1, world.Stone)
		check("strider", 90, 0, [3]float64{10.5, 9, 1.5})
	})
}
