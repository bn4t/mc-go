//go:build blackbox

package blackbox

import (
	"crypto/sha256"
	"fmt"
	"slices"
	"strings"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Match every light mask and section payload at the west edge across
// a full falling-water cycle. Order across columns is immaterial. A
// missed packet, extra packet or different cell changes the digest.
func TestSkyFluidColumnParity(t *testing.T) {
	var reference []string
	withLightEdge(t, func(m *entityReachProbe) {
		t, ctx, c := m.t, m.ctx, m.client
		var rows []string
		type sample struct {
			cmd, condition string
			step           int64
		}
		samples := []sample{
			{"setblock 8 40 8 stone", "8 40 8 stone", 0},
			{"setblock 8 40 8 air", "8 40 8 air", 0},
			{"fill 4 40 4 12 40 12 stone", "8 40 8 stone", 0},
			{"setblock 8 39 8 torch", "8 39 8 torch", 0},
			{"setblock 8 39 8 air", "8 39 8 air", 0},
			{"fill 4 40 4 12 40 12 air", "8 40 8 air", 0},
			{"setblock 8 40 8 water", "8 40 8 water", 0},
			{"", "8 39 8 air", 4},
			{"", "8 39 8 water", 1},
		}
		// Follow every new cell to the ground, then the lateral spread.
		for y := 38; y >= -60; y-- {
			samples = append(samples, sample{"", fmt.Sprintf("8 %d 8 water", y), 5})
		}
		for range 10 {
			samples = append(samples, sample{"", "8 -60 8 water", 5})
		}
		samples = append(samples,
			sample{"fill 0 -60 0 15 40 15 air", "8 40 8 air", 0},
			sample{"setblock 8 40 8 torch", "8 40 8 torch", 0},
			sample{"setblock 8 40 8 air", "8 40 8 air", 0},
			sample{"setblock 8 40 8 glass", "8 40 8 glass", 0},
			sample{"setblock 8 40 8 air", "8 40 8 air", 0},
		)
		for i, tc := range samples {
			var events []string
			watch := func(p conformance.Packet) {
				if p.ID != server.IDPlayUpdateLight {
					return
				}
				x, z, v := decodeLightUpdate(t, &protocol.Packet{Data: p.Data})
				if x != 0 || z < -1 || z > 1 {
					return
				}
				sum := sha256.Sum256(p.Data)
				events = append(events, fmt.Sprintf("%d,%d:%x|%x|%x|%x|%x", x, z, v.skyMask, v.emptySky, v.blockMask, v.emptyBlock, sum[:]))
			}
			if tc.step > 0 {
				stepColdAllayHeld(t, m.movingBorderDriver, tc.step, watch)
			} else {
				key := "commands.setblock.success"
				if strings.HasPrefix(tc.cmd, "fill ") {
					key = "commands.fill.success"
				}
				notePowerCommand(t, ctx, c, tc.cmd, key, fmt.Sprintf("fluid-%d", i), watch)
			}
			waitInventoryFrames(m, watch)
			waitInventoryFrames(m, watch)
			if !m.witness("if block " + tc.condition) {
				t.Fatalf("%d missing %s", i, tc.condition)
			}
			slices.Sort(events)
			row := fmt.Sprintf("%d %s %v", i, tc.condition, events)
			if reference != nil && row != reference[i] {
				t.Fatalf("got %s\nwant %s", row, reference[i])
			}
			rows = append(rows, row)
		}
		checkHiveRows(t, "sky and falling water", rows, "4d0f3a265f3ecf60cf9825ccbb46c4d81ea33136642fc6e42eea20cdf7c149ca")
		reference = rows
	})
}
