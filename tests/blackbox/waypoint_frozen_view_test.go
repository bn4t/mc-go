//go:build blackbox

package blackbox

import (
	"fmt"
	"math"
	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"slices"
	"testing"
)

// A frozen command and its accepted movement echo can change opposite
// halves of a pairing. Check both clients before and after the echo.
func TestFrozenPlayerViewParity(t *testing.T) {
	withWaypointPair(t, func(t *testing.T, w *waypointPair) {
		const buddy = "WayBuddy"
		const tp = "commands.teleport.success.location.single"
		for i, p := range []*conformance.PlayClient{w.peer, w.buddy} {
			if err := p.Move(2.5+6*float64(i), -60, 8.5, 0, 0, true); err != nil {
				t.Fatal(err)
			}
		}
		for _, name := range []string{locatorBase, buddy} {
			w.command("attribute "+name+" minecraft:gravity base set 0", "commands.attribute.base_value.set.success")
		}
		w.watchBodies(t, nil)
		spot := func(x int32) string { return rangeMarker(buddy, 0, x, -1) }
		encode := func(name, style string, op, kind int32, coords ...int32) string {
			var b protocol.Buffer
			b.VarInt(op)
			b.Bool(true)
			b.UUID(server.OfflineUUID(name))
			b.String(style)
			b.Bool(false)
			b.VarInt(kind)
			for _, v := range coords {
				if kind == 3 {
					b.Float(math.Float32frombits(uint32(v)))
				} else {
					b.VarInt(v)
				}
			}
			return fmt.Sprintf("%x", b.Bytes())
		}
		chunk := func(op, cx int32) string { return encode(buddy, "minecraft:default", op, 2, cx, 0) }
		coarse := encode(locatorBase, "cave:exit", 0, 2, 0, 0)
		exact := encode(locatorBase, "cave:exit", 0, 1, 2, -60, 8)
		west := encode(buddy, "minecraft:default", 0, 3, int32(math.Float32bits(-math.Pi/2)))
		for i, tc := range []struct {
			x                          float64
			commandOwner, commandGuest []string
			echoOwner, echoGuest       []string
		}{
			{50.5, []string{spot(50), tp}, []string{"sync", "remove"}, nil, nil},
			{50.501, []string{tp}, []string{"sync"}, []string{"remove"}, nil},
			{50.5, []string{tp}, []string{"sync"}, []string{"spawn"}, nil},
			{50.501, []string{tp}, []string{"sync"}, []string{"remove"}, nil},
			{64.5, []string{chunk(0, 4), tp}, []string{"sync"}, nil, nil},
			{50.501, []string{chunk(2, 3), tp}, []string{"sync"}, nil, nil},
			{50.5, []string{spot(50), tp}, []string{"sync"}, []string{"spawn"}, nil},
			{8.5, []string{spot(8), tp}, []string{"sync", "spawn"}, nil, nil},
			{50.501, []string{spot(50), tp, "remove"}, []string{"sync", "remove"}, nil, nil},
			{8.5, []string{spot(8), tp, "spawn"}, []string{"sync", "spawn"}, nil, nil},
			{128.5, []string{chunk(0, 8), tp, "remove"}, []string{"sync", "remove"}, nil, nil},
			{8.5, []string{spot(8), tp, "spawn"}, []string{"sync"}, nil, []string{"spawn", exact}},
			{412.5, []string{west, tp, "remove"}, []string{"sync", "remove"}, nil, nil},
			{8.5, []string{spot(8), tp, "spawn"}, []string{coarse, "sync"}, nil, []string{"spawn", exact}},
			{50.5, []string{spot(50), tp}, []string{"sync", "remove"}, nil, nil},
			{56.5, []string{spot(56), tp}, []string{"sync"}, []string{"remove"}, nil},
			{7.5, []string{spot(7), tp, "spawn"}, []string{"sync", "spawn"}, nil, nil},
			{16.5, []string{spot(16), tp}, []string{"sync"}, nil, nil},
		} {
			// Force a fresh connection from the remote section before each
			// long return. It starts with a chunk or a bearing at that point.
			if i == 0 || i == 11 || i == 13 {
				w.command("waypoint modify LocatorBase style set cave:exit", "commands.waypoint.modify.style")
				w.flush()
			}
			check := func(phase string, owner, guest []string) {
				t.Helper()
				w.flush()
				if !slices.Equal(w.events[0], owner) || !slices.Equal(w.events[1], guest) {
					t.Fatalf("step %d x=%g %s got %v and %v, want %v and %v", i, tc.x, phase, w.events[0], w.events[1], owner, guest)
				}
			}
			w.events = [2][]string{}
			w.command(fmt.Sprintf("tp WayBuddy %g -60 8.5", tc.x), tp)
			check("teleport", tc.commandOwner, tc.commandGuest)
			w.events = [2][]string{}
			if err := w.buddy.Move(tc.x, -60, 8.5, 0, 0, true); err != nil {
				t.Fatal(err)
			}
			check("echo", tc.echoOwner, tc.echoGuest)
		}
	})
}
