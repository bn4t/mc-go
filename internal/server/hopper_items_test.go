package server

import (
	"bytes"
	"testing"

	"mc-go/internal/world"
)

func TestHopperDropBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name    string
		x, y, z float64
		want    bool
	}{
		{"above", .5, 1.9, .5, true}, {"top", .5, 2, .5, false},
		{"floor", .5, .4375, .5, false}, {"inside", .5, .437501, .5, true},
		{"west", -.125, 1.1, .5, false}, {"east", 1.125, 1.1, .5, false},
		{"touch", .5, 1.1, 1.125, false}, {"corner", -.124999, 1.1, 1.124999, true},
	} {
		for _, offset := range []int{-23, 0, 12} {
			k := float64(offset)
			lo, hi := hopperDropRange(&Entity{X: tc.x + k, Y: tc.y + k, Z: tc.z + k})
			got := lo.X <= offset && offset < hi.X && lo.Y <= offset && offset < hi.Y && lo.Z <= offset && offset < hi.Z
			if got != tc.want {
				t.Errorf("%s at %d range %v to %v, inside %v", tc.name, offset, lo, hi, got)
			}
		}
	}
}

func TestHopperSharedDrop(t *testing.T) {
	for _, tc := range []struct {
		name                        string
		reverse                     bool
		westCap, eastCap            int
		west, east, left, completed int
	}{
		{"westFirst", false, 64, 64, 7, 0, 0, 0}, {"eastFirst", true, 64, 64, 0, 7, 0, 1},
		{"split", false, 3, 64, 3, 4, 0, 1}, {"remain", false, 2, 2, 2, 2, 3, -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := nativeSaveTestServer(t)
			d := s.dims[dimOverworld]
			block, _ := world.BlockState("hopper")
			var boxes [2]*hopperData
			capacity := [2]int{tc.westCap, tc.eastCap}
			for i := range 2 {
				if tc.reverse {
					i = 1 - i
				}
				p := world.Pos{X: i - 1, Y: 40, Z: 4}
				s.setBlockAndBroadcast(dimOverworld, p, block)
				h := s.hopperAt(d, p)
				boxes[i] = h
				if capacity[i] < 64 {
					h.slots[0] = ItemStack{ID: world.ItemIDs["stone"], Count: int32(64 - capacity[i])}
					for j := 1; j < len(h.slots); j++ {
						h.slots[j] = ItemStack{ID: world.ItemIDs["sand"], Count: 64}
					}
				}
			}
			drop := s.entities.Spawn(&Entity{Dim: dimOverworld, Type: mustEntityType("item"), X: 0, Y: 41.3, Z: 4.5, Item: ItemStack{ID: world.ItemIDs["stone"], Count: 7}})
			s.storageTickStep()
			for i, want := range []int{tc.west, tc.east} {
				h := boxes[i]
				got := int(h.slots[0].Count) - (64 - capacity[i])
				if got != want {
					t.Fatalf("hopper %d received %d, want %d", i, got, want)
				}
				var wantCooldown int32
				if tc.completed == i {
					wantCooldown = hopperTransferEvery
				}
				if h.cooldown != wantCooldown {
					t.Fatalf("hopper %d cooldown %d, want %d", i, h.cooldown, wantCooldown)
				}
			}
			_, alive := s.entities.Get(drop.ID)
			if int(drop.Item.Count) != tc.left || alive != (tc.left > 0) {
				t.Fatalf("remaining %v, alive %t", drop.Item, alive)
			}
			if alive && !bytes.Equal(drop.dataSync, encodeItemMetadata(drop.Item)) {
				t.Fatal("missing remaining stack metadata")
			}
		})
	}
}
