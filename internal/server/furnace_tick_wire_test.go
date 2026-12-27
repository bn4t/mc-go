package server

import (
	"fmt"
	"slices"
	"testing"

	"mc-go/internal/world"
)

// One viewer starts at the revision wrap. Another opens after ignition.
// They see the same transitions in their own window and revision space.
func TestFurnaceViewerDeltas(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	d := s.dims[dimOverworld]
	pos := world.Pos{X: 7, Y: 70, Z: 8}
	d.w.SetBlock(pos, world.BlockStateMust("furnace"))
	f := s.furnaceAt(d, pos)
	f.slots[0] = ItemStack{ID: world.ItemIDs["sand"], Count: 2}
	f.slots[1] = ItemStack{ID: world.ItemIDs["coal"], Count: 1}
	f.cookTotal = 2
	open := func(name string, id, state int32) *Session {
		p := placeSession(t, s, name, 7.5, 70, 9.5)
		p.window = &openWindow{id: id, kind: f.kind, furnace: f, dim: d, pos: pos, furnaceTimes: f.properties()}
		p.windowState = state
		return p
	}
	expect := func(p *Session, state int32, want ...string) {
		t.Helper()
		s.flushMenuCommandUpdates(p)
		s.flushMenuCommandUpdates(p)
		// Ignition also broadcasts world and light updates. Compare the
		// complete menu stream separately, including unexpected full syncs.
		var got []string
		for len(p.sendCh) > 0 {
			packet := materializeOutboundPacket(t, p, <-p.sendCh)
			switch packet.id {
			case IDPlayContainerContent, IDPlayContainerSlot, IDPlayContainerProperty, IDPlaySetCursorItem, IDPlaySetPlayerInventory, IDPlayContainerClose, IDPlayOpenScreen:
				got = append(got, fmt.Sprintf("%x=%x", packet.id, packet.data))
			}
		}
		if !slices.Equal(got, want) || p.windowState != state {
			t.Fatalf("viewer %d got %v at state %d, want %v at %d", p.window.id, got, p.windowState, want, state)
		}
	}
	a := open("BurnFirst", 3, 32767)
	s.furnaceTick(d, pos, f)
	expect(a, 0, "14=0300000100", "13=0300000640", "13=0300010640", "13=0300020001")
	b := open("BurnLate", 8, 7)
	// placeSession uses connection zero. Register the first viewer
	// separately once the second has taken that key.
	a.id = 1
	s.track(a)
	expect(b, 7)
	s.furnaceTick(d, pos, f)
	expect(b, 9, "14=0808000001560000", "14=0809000201de010000", "13=080000063f", "13=0800020000", "13=08000300c8")
	expect(a, 2, "14=0301000001560000", "14=0302000201de010000", "13=030000063f", "13=0300020000", "13=03000300c8")
	s.furnaceTick(d, pos, f)
	expect(a, 2, "13=030000063e", "13=0300020001")
	expect(b, 9, "13=080000063e", "13=0800020001")
}
