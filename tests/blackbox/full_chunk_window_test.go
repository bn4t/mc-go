package blackbox

import (
	"context"
	"fmt"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/server"
)

// Grow the same stationary view one step at a time, then shrink it. Besides
// the counts, compare every relative coordinate with vanilla on both passes.
// A radius of 22 can have the expected count with 16 wrong memberships.
func TestFullChunkWindowParity(t *testing.T) {
	const name = "WindowRange"
	props := map[string]string{"view-distance": "32", "simulation-distance": "3"}
	files := map[string]string{"ops.json": opsJSONFor(name)}
	tg := requireBlackboxFiles(t, props, files, func(s *server.Server) { s.ViewDistance = 32; s.SimulationDistance = 3 })
	defer tg.cleanup()
	sizes := [...]int{
		2: 49, 81, 117, 157, 213, 265, 329, 401, 473, 557,
		637, 733, 841, 945, 1057, 1169, 1301, 1437, 1573, 1713,
		1873, 2025, 2181, 2349, 2533, 2725, 2905, 3089, 3297, 3501, 3725,
	}
	var reference [len(sizes)]map[[2]int32]bool
	for _, target := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
			defer cancel()
			c := openChatTestPeer(t, target.addr, name)
			initial := c.InitialPackets()
			center, err := liveWindowCenter(initial)
			if err != nil {
				t.Fatal(err)
			}
			shape := liveWindowShape(t, server.ProtocolVersion)
			w := &liveWindowTrace{}
			if err := readLiveWindow(ctx, c, shape, w, center, initial, nil); err != nil {
				t.Fatal(err)
			}
			check := func(d int) {
				t.Helper()
				if len(w.loaded) != sizes[d] || w.center != center || w.open {
					t.Fatalf("view %d: expected %d columns at %v, got %d at %v, open=%v", d, sizes[d], center, len(w.loaded), w.center, w.open)
				}
				first := reference[d] == nil
				if first {
					reference[d] = make(map[[2]int32]bool, sizes[d])
				}
				for k := range w.loaded {
					offset := [2]int32{k[0] - center[0], k[1] - center[1]}
					if first {
						reference[d][offset] = true
					} else if !reference[d][offset] {
						t.Fatalf("view %d: unexpected column %v relative to %v", d, offset, center)
					}
				}
			}
			check(2)
			resize := func(d int) {
				t.Helper()
				step, cancelStep := context.WithTimeout(ctx, 45*time.Second)
				defer cancelStep()
				was := len(w.loaded)
				additions, removals := w.chunks, w.forgets
				if err := c.SendPacket(server.IDPlayClientInfoSB, clientInformationBody(byte(d))); err != nil {
					t.Fatal(err)
				}
				apply := func(p conformance.Packet) error {
					if p.ID == server.IDPlayChunkCacheRadius {
						return fmt.Errorf("client settings triggered a radius packet %x", p.Data)
					}
					if err := w.apply(c, shape, p); err != nil {
						return err
					}
					if w.chunks-additions > max(0, sizes[d]-was) || w.forgets-removals > max(0, was-sizes[d]) {
						return fmt.Errorf("view %d: unexpected change from %d columns (+%d -%d), want %d", d, was, w.chunks-additions, w.forgets-removals, sizes[d])
					}
					return nil
				}
				for len(w.loaded) != sizes[d] || w.open {
					p, err := c.ReadPacket(step)
					if err != nil {
						t.Fatalf("view %d after %d columns, want %d: %v", d, len(w.loaded), sizes[d], err)
					}
					if err := apply(p); err != nil {
						t.Fatal(err)
					}
				}
				if err := coldJoinToken(step, c, fmt.Sprintf("window-%d-done", d), apply); err != nil {
					t.Fatal(err)
				}
				check(d)
			}
			for d := 3; d <= 32; d++ {
				resize(d)
			}
			for d := 31; d >= 2; d-- {
				resize(d)
			}
		})
	}
}
