package server

import (
	"mc-go/internal/world"
	"slices"
	"testing"
)

func TestPlayerDeathMenuRemoval(t *testing.T) {
	for _, mode := range []string{"beacon", "inventory", "early", "restored"} {
		t.Run(mode, func(t *testing.T) {
			s := New("unused")
			t.Cleanup(s.Stop)
			p := placeSession(t, s, "DeathMenu", 6.5, 4, 8.5)
			p.setMode(GameModeSurvival)
			cursor := ItemStack{ID: world.ItemIDs["iron_ingot"], Count: 4}
			input := ItemStack{ID: world.ItemIDs["diamond"], Count: 1}
			if mode == "inventory" {
				p.setStack(slotCraftStart, input)
				p.setStack(slotCraftResult, ItemStack{ID: world.ItemIDs["stick"], Count: 2})
			} else {
				pos := world.Pos{X: 8, Y: 4, Z: 8}
				containerPlace(t, s, "beacon", pos)
				s.openContainer(p, pos)
				if p.window == nil {
					t.Fatal("missing window")
				}
				p.window.container.slots[0] = input
			}
			p.carriedMuSet(cursor)
			drops := func() []ItemStack {
				s.entities.mu.RLock()
				defer s.entities.mu.RUnlock()
				var ids []int32
				for id, e := range s.entities.byID {
					if !e.Item.Empty() {
						ids = append(ids, id)
					}
				}
				slices.Sort(ids)
				var stacks []ItemStack
				for _, id := range ids {
					stacks = append(stacks, s.entities.byID[id].Item)
				}
				return stacks
			}
			s.killPlayer(p, literal("test"))
			if mode == "restored" {
				p.deathTicks = 20
			} else {
				for frame := 1; frame < 20; frame++ {
					if mode == "early" && frame > 3 {
						break
					}
					s.tickDeadPlayer(p)
					if p.deathTrackingRetired || p.carriedBuffer() != cursor || len(drops()) != 0 {
						t.Fatalf("premature removal on frame %d", frame)
					}
				}
			}
			if mode == "early" || mode == "restored" {
				s.retireDeadPlayerTracking(p)
			} else {
				s.tickDeadPlayer(p)
				if p.deathTicks != 20 {
					t.Fatalf("age %d", p.deathTicks)
				}
			}
			if !p.deathTrackingRetired || p.window != nil || !p.carriedBuffer().Empty() || !p.stackAt(slotCraftStart).Empty() || !p.stackAt(slotCraftResult).Empty() {
				t.Fatal("old body retained menu state")
			}
			want := []ItemStack{cursor, input}
			if got := drops(); !slices.Equal(got, want) {
				t.Fatalf("first removal %v want %v", got, want)
			}
			s.tickDeadPlayer(p)
			s.retireDeadPlayerTracking(p)
			s.removePlayerMenus(p)
			if got := drops(); !slices.Equal(got, want) {
				t.Fatalf("repeated removal %v want %v", got, want)
			}
		})
	}
}
