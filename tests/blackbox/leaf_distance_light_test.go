//go:build blackbox

package blackbox

import (
	"context"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

func TestLeafDistanceLightParity(t *testing.T) {
	const name = "LeafLight"
	targets := requireBlackboxFiles(t, map[string]string{"view-distance": "2", "simulation-distance": "5"},
		map[string]string{"ops.json": opsJSONFor(name)}, func(s *server.Server) {
			s.ViewDistance, s.SimulationDistance = 2, 5
		})
	defer targets.cleanup()
	leaf, ok := world.BlockStateOf("oak_leaves", map[string]string{"distance": "1", "persistent": "true"})
	if !ok {
		t.Fatal("missing oak leaves state")
	}
	mapping, _ := world.BlockMapping(776)
	want, ok := mapping.Lookup(leaf)
	if !ok {
		t.Fatal("missing protocol leaf state")
	}
	inTargetColumn := func(p conformance.Packet) bool {
		if p.ID != server.IDPlayUpdateLight {
			return false
		}
		r := protocol.NewPacketReader(p.Data)
		x, xerr := r.VarInt()
		z, zerr := r.VarInt()
		return xerr == nil && zerr == nil && x == 0 && z == 0
	}
	for _, leg := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(leg.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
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
			liveWindowFence(t, ctx, c, shape, window, "leaf-light-window")
			// Establish that the observer receives light packets for this
			// column before freezing and scheduling the leaf transition.
			if err := c.Command("setblock 11 -60 8 minecraft:sea_lantern"); err != nil {
				t.Fatal(err)
			}
			lightCtx, stopLight := context.WithTimeout(ctx, 8*time.Second)
			_, err = c.WaitPacket(lightCtx, inTargetColumn)
			stopLight()
			if err != nil {
				t.Fatalf("emitter placement did not update the target light: %v", err)
			}
			driver := &movingBorderDriver{t: t, ctx: ctx, client: c}
			driver.command("tick freeze")
			driver.command("gamerule random_tick_speed 0")
			driver.command("setblock 8 40 8 minecraft:oak_leaves[distance=7,persistent=true]")
			driver.command("setblock 9 40 8 minecraft:oak_log")
			requireAnchorHandoffState(driver, "leaf-light-before", "if block 8 40 8 minecraft:oak_leaves[distance=7,persistent=true]")

			var lightUpdates int
			var updates []world.Block
			observe := func(p conformance.Packet) {
				if inTargetColumn(p) {
					lightUpdates++
				}
				updates = appendNoteUseUpdate(t, updates, p, [3]int32{8, 40, 8})
			}
			start := readNotePlaybackAge(t, ctx, c, observe)
			notePowerCommand(t, ctx, c, "tick step 1", "commands.tick.step.success", "leaf-light-step", observe)
			if got := waitNotePlaybackAge(t, ctx, c, start+1, observe); got != start+1 {
				t.Fatalf("advanced to %d, want %d", got, start+1)
			}
			if err := compactSaveFence(ctx, c, "leaf-light-end", observe); err != nil {
				t.Fatal(err)
			}
			requireAnchorHandoffState(driver, "leaf-light-after", "if block 8 40 8 minecraft:oak_leaves[distance=1,persistent=true]")
			if !slices.Equal(updates, []world.Block{world.Block(want)}) {
				t.Fatalf("distance tick sent leaf updates=%v, want just state %d", updates, want)
			}
			t.Logf("received leaf state %d and %d target-column light updates during the stepped capture", want, lightUpdates)
		})
	}
}
