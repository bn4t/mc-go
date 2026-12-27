//go:build blackbox

package blackbox

import (
	"context"
	"crypto/sha256"
	"fmt"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestLightSectionCycleParity(t *testing.T) {
	lightLayerCycles(t, []string{"stone", "light[level=7]", "air", "stone", "light[level=3]", "air", "stone", "light[level=6]", "air", "stone", "air", "light[level=5]", "air", "stone", "light[level=2]", "air", "stone", "air"}, false, "cc677bce299e98698ad02b6d5bb38ef16e978f79ec1e5ef91c5705c896dc3089")
}

func TestLightSectionOffsetParity(t *testing.T) {
	lightLayerCycles(t, []string{"stone", "light[level=7]", "air", "stone", "light[level=3]", "air", "stone", "light[level=6]", "air", "stone", "light[level=3]", "air", "stone", "light[level=5]", "air"}, true, "e71dc320ef79bd3c31b83e6be7042d61f117af1bb7becefc0284959e12520452")
}

// A column on the edge of the player window receives Update Light.
// Toggle its only high block through non-emitting, lit and empty states.
// The offset cases reopen the layer away from the previous source, so
// old light cannot be cleared incidentally by overwriting that source.
func lightLayerCycles(t *testing.T, blocks []string, offset bool, digest string) {
	t.Helper()
	var reference []string
	withLightEdge(t, func(m *entityReachProbe) {
		t, ctx, c := m.t, m.ctx, m.client
		var rows []string
		for i, what := range blocks {
			at := "8 168 8 "
			if offset && (i/3)%2 != 0 {
				at = "1 168 1 "
			}
			var events []string
			watch := func(p conformance.Packet) {
				if p.ID != server.IDPlayUpdateLight {
					return
				}
				x, z, v := decodeLightUpdate(t, &protocol.Packet{Data: p.Data})
				if x != 0 || z != 0 {
					return
				}
				var cells []string
				k := 0
				for bit := 0; bit < 26; bit++ {
					if !bitSet(v.blockMask, bit) {
						continue
					}
					if k >= len(v.blockArrays) {
						t.Fatal("missing array")
					}
					b := v.blockArrays[k]
					k++
					// Index 2184 is local position (8,8,8).
					cells = append(cells, fmt.Sprintf("%d=%d/%d/%x", bit, b[1092]&15, nonzero(b), sha256.Sum256(b)))
				}
				if k != len(v.blockArrays) {
					t.Fatal("extra block light array")
				}
				events = append(events, fmt.Sprintf("%x|%x|%x|%x|%v|%x", v.skyMask, v.emptySky, v.blockMask, v.emptyBlock, cells, sha256.Sum256(p.Data)))
			}
			notePowerCommand(t, ctx, c, "setblock "+at+what, "commands.setblock.success", fmt.Sprintf("section-write-%d", i), watch)
			// Keep the listener active across a second inventory frame.
			// The next stone can cross a section after the last emitter
			// has been removed in the previous frame.
			waitInventoryFrames(m, watch)
			waitInventoryFrames(m, watch)
			if !m.witness("if block " + at + what) {
				t.Fatalf("missing block %s", what)
			}
			if len(events) != 1 {
				t.Fatalf("step %d %s at %s got %d light updates, want 1", i, what, at, len(events))
			}
			row := fmt.Sprintf("%d %s %v", i, what, events)
			if reference != nil && row != reference[i] {
				t.Fatalf("at %s got %s\nwant %s", at, row, reference[i])
			}
			rows = append(rows, row)
		}
		checkHiveRows(t, "light layer cycles", rows, digest)
		reference = rows
	})
}

func withLightEdge(t *testing.T, run func(*entityReachProbe)) {
	t.Helper()
	const name = "SkyKitchen"
	targets := requireBlackboxFiles(t, map[string]string{"view-distance": "2", "simulation-distance": "5"},
		map[string]string{"ops.json": opsJSONFor(name)}, func(s *server.Server) {
			s.ViewDistance, s.SimulationDistance = 2, 5
		})
	defer targets.cleanup()

	for _, leg := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(leg.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 6*time.Minute)
			defer cancel()
			c := compactSaveOpen(t, ctx, leg.addr, 776, name)
			defer c.Close()
			initial := c.InitialPackets()
			center, err := liveWindowCenter(initial)
			if err != nil {
				t.Fatal(err)
			}
			shape := liveWindowShape(t, 776)
			window := &liveWindowTrace{}
			if err := readLiveWindow(ctx, c, shape, window, center, initial, nil); err != nil {
				t.Fatal(err)
			}
			// Light changes are sent to players tracking the column at
			// the edge of their view. Keep the edited column on that edge.
			if err := c.Command("tp @s 56.5 100 8.5"); err != nil {
				t.Fatal(err)
			}
			if err := readLiveWindow(ctx, c, shape, window, [2]int32{3, 0}, nil, nil); err != nil {
				t.Fatal(err)
			}
			liveWindowFence(t, ctx, c, shape, window, "cycle-window")

			if window.open || len(window.loaded[[2]int32{0, 0}]) == 0 {
				t.Fatal("missing probe column")
			}
			m := &entityReachProbe{movingBorderDriver: &movingBorderDriver{t: t, ctx: ctx, client: c}}
			movingBorderReply(t, m.command("tick freeze"), "commands.tick.status.frozen")
			enableInventoryClock(m)
			// Drain terrain and queued light work across two observed inventory
			// frame boundaries before recording the first edit.
			waitInventoryFrames(m, func(conformance.Packet) {})
			waitInventoryFrames(m, func(conformance.Packet) {})
			run(m)
		})
	}
}
