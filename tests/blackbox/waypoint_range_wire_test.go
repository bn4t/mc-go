//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// A disabled receiver can also disappear as a source. The two
// directions below have independent ranges, positions and colors.
func TestWaypointRangeParity(t *testing.T) {
	withWaypointPair(t, func(t *testing.T, w *waypointPair) {
		const buddy = "WayBuddy"
		const base = locatorBase
		const plain = -1
		const red = 0xff5555
		const black = 0
		const track = 0
		const drop = 1
		const update = 2
		const tp = "commands.teleport.success.location.single"
		const set = "commands.attribute.base_value.set.success"
		const rule = "commands.gamerule.set"
		const color = "commands.waypoint.modify.color"
		const reset = "commands.attribute.base_value.reset.success"
		const add = "commands.attribute.modifier.add.success"
		const remove = "commands.attribute.modifier.remove.success"
		marker := rangeMarker
		for i, tc := range []struct {
			cmd           string
			viewer, other []string
		}{
			{"tp WayBuddy 8.5 -60 8.5", []string{tp}, nil},
			{"attribute WayBuddy minecraft:waypoint_transmit_range base set 5", []string{set, marker(buddy, drop, 0, plain)}, nil},
			{"attribute WayBuddy minecraft:waypoint_transmit_range base set 9", []string{set, marker(buddy, track, 8, plain)}, nil},
			{"attribute WayBuddy minecraft:waypoint_transmit_range base set 10", []string{set, marker(buddy, track, 8, plain)}, nil},
			{"attribute WayBuddy minecraft:waypoint_transmit_range base set 10", []string{set}, nil},
			{"attribute WayBuddy minecraft:waypoint_transmit_range base set 6", []string{set, marker(buddy, drop, 0, plain)}, nil},
			{"attribute WayBuddy minecraft:waypoint_transmit_range base set 6.0000001", []string{set, marker(buddy, track, 8, plain)}, nil},
			{"attribute WayBuddy minecraft:waypoint_transmit_range base set 6.01", []string{set, marker(buddy, track, 8, plain)}, nil},
			{"attribute WayBuddy minecraft:waypoint_transmit_range base set 0", []string{set, marker(buddy, drop, 0, plain)}, nil},
			{"waypoint modify WayBuddy color red", []string{color}, nil},
			{"tp WayBuddy 5.5 -60 8.5", []string{tp}, nil},
			{"gamerule minecraft:locator_bar false", []string{rule}, []string{marker(base, drop, 0, plain)}},
			{"gamerule minecraft:locator_bar true", []string{rule}, []string{marker(base, track, 2, plain)}},
			{"attribute WayBuddy minecraft:waypoint_transmit_range base set 8", []string{set, marker(buddy, track, 5, red)}, nil},
			{"attribute LocatorBase minecraft:waypoint_receive_range base set 8", []string{set, marker(buddy, track, 5, red)}, []string{marker(base, track, 2, plain)}},
			{"attribute LocatorBase minecraft:waypoint_receive_range base set 0", []string{set, marker(buddy, drop, 0, plain)}, []string{marker(base, drop, 0, plain)}},
			{"tp LocatorBase 4.5 -60 8.5", []string{tp}, nil},
			{"tp WayBuddy 7.5 -60 8.5", []string{tp}, nil},
			{"waypoint modify LocatorBase color black", []string{color}, []string{marker(base, track, 4, black)}},
			{"tp LocatorBase 3.5 -60 8.5", []string{tp}, []string{marker(base, update, 3, black)}},
			{"gamerule minecraft:locator_bar false", []string{rule}, []string{marker(base, drop, 0, plain)}},
			{"gamerule minecraft:locator_bar true", []string{rule}, []string{marker(base, track, 3, black)}},
			{"attribute LocatorBase minecraft:waypoint_receive_range base set 4", []string{set}, []string{marker(base, track, 3, black)}},
			{"attribute LocatorBase minecraft:waypoint_receive_range base set 4.0001", []string{set, marker(buddy, track, 7, red)}, []string{marker(base, track, 3, black)}},
			{"attribute LocatorBase minecraft:waypoint_receive_range base set 10", []string{set, marker(buddy, track, 7, red)}, []string{marker(base, track, 3, black)}},
			{"attribute LocatorBase minecraft:waypoint_receive_range base set 11", []string{set, marker(buddy, track, 7, red)}, []string{marker(base, track, 3, black)}},
			{"attribute LocatorBase minecraft:waypoint_receive_range base set 11", []string{set}, nil},
			{"attribute WayBuddy minecraft:waypoint_receive_range base set 0", []string{set, marker(buddy, drop, 0, plain)}, []string{marker(base, drop, 0, plain)}},
			{"tp WayBuddy 8.5 -60 8.5", []string{tp}, nil},
			{"attribute WayBuddy minecraft:waypoint_transmit_range base set 8", []string{set}, nil},
			{"attribute WayBuddy minecraft:waypoint_transmit_range base set 7", []string{set, marker(buddy, track, 8, red)}, nil},
			{"attribute WayBuddy minecraft:waypoint_receive_range base set 3", []string{set, marker(buddy, track, 8, red)}, nil},
			{"tp LocatorBase 5.5 -60 8.5", []string{tp}, nil},
			{"tp LocatorBase 5.51 -60 8.5", []string{tp}, []string{marker(base, track, 5, black)}},
			{"tp LocatorBase 5.50 -60 8.5", []string{tp}, []string{marker(base, drop, 0, plain)}},
			{"tp LocatorBase 5.49 -60 8.5", []string{tp}, nil},
			{"attribute WayBuddy minecraft:waypoint_receive_range base reset", []string{reset, marker(buddy, track, 8, red)}, []string{marker(base, track, 5, black)}},
			{"attribute WayBuddy minecraft:waypoint_transmit_range base reset", []string{reset, marker(buddy, track, 8, red)}, nil},
			{"attribute LocatorBase minecraft:waypoint_receive_range base reset", []string{reset, marker(buddy, track, 8, red)}, []string{marker(base, track, 5, black)}},
			{"attribute WayBuddy minecraft:waypoint_transmit_range modifier add test:filter -59999999 add_value", []string{add, marker(buddy, drop, 0, plain)}, nil},
			{"attribute WayBuddy minecraft:waypoint_transmit_range modifier remove test:filter", []string{remove, marker(buddy, track, 8, red)}, nil},
			{"attribute WayBuddy minecraft:waypoint_receive_range modifier add test:mask -60000000 add_value", []string{add, marker(buddy, drop, 0, plain)}, []string{marker(base, drop, 0, plain)}},
			{"attribute WayBuddy minecraft:waypoint_receive_range modifier remove test:mask", []string{remove, marker(buddy, track, 8, red)}, []string{marker(base, track, 5, black)}},
		} {
			w.events = [2][]string{}
			w.command(tc.cmd, "")
			w.waitPlayerFrames("locTime", 3)
			w.flush()
			if !slices.Equal(w.events[0], tc.viewer) || !slices.Equal(w.events[1], tc.other) {
				t.Fatalf("case %d %q got %v and %v, want %v and %v", i, tc.cmd, w.events[0], w.events[1], tc.viewer, tc.other)
			}
		}
	})
}

func rangeMarker(name string, op, x int32, color int) string {
	var b protocol.Buffer
	b.VarInt(op)
	b.Bool(true)
	b.UUID(server.OfflineUUID(name))
	b.String("minecraft:default")
	b.Bool(color >= 0)
	if color >= 0 {
		b.Byte(byte(color >> 16))
		b.Byte(byte(color >> 8))
		b.Byte(byte(color))
	}
	if op == 1 {
		b.VarInt(0)
	} else {
		b.VarInt(1)
		b.VarInt(x)
		b.VarInt(-60)
		b.VarInt(8)
	}
	return fmt.Sprintf("%x", b.Bytes())
}

// Each command has its own feedback. The affected player's visible
// score brackets a single range refresh for both edits in its frame.
func TestWaypointRangeBatchParity(t *testing.T) {
	withWaypointPair(t, func(t *testing.T, w *waypointPair) {
		const buddy = "WayBuddy"
		const tx = "attribute WayBuddy minecraft:waypoint_transmit_range base set "
		const rx = "attribute LocatorBase minecraft:waypoint_receive_range base set "
		const reply = "commands.attribute.base_value.set.success"
		w.command("tick rate 2", "commands.tick.rate.success")
		w.extra = []int32{0x8a, server.IDPlayUpdateScore}
		// Wait directly on the sidebar. Polling the command queue for
		// play_time can consume the rest of the tick before a reply arrives.
		nextFrame := func() {
			t.Helper()
			before := w.lastFrame
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			f, err := w.peer.WaitPacket(ctx, func(f conformance.Packet) bool {
				w.observe(f)
				return w.lastFrame != before || f.ID == server.IDPlayDisconnect
			})
			if err != nil || f.ID == server.IDPlayDisconnect {
				t.Fatalf("waiting for %s after frame %d, packet %#x, error %v", w.frameOwner, before, f.ID, err)
			}
		}
		for _, tc := range []struct {
			prefix, first, last string
			remove              bool
		}{
			{tx, "5", "9", false}, {tx, "5", "5", true}, {tx, "9", "10", false},
			{rx, "8", "0", true}, {rx, "8", "10", false}, {rx, "0", "10", false},
		} {
			w.frameOwner = buddy
			if tc.prefix == rx {
				w.frameOwner = locatorBase
			}
			w.events = [2][]string{}
			w.lastFrame = 0
			nextFrame()
			// Keep all three clock reads on the wire. Waiting for a separate
			// list receipt after every command can split a pair across ticks.
			const score = "scoreboard players get @s locTime"
			for _, cmd := range []string{score, tc.prefix + tc.first, score, tc.prefix + tc.last} {
				if err := w.peer.Command(cmd); err != nil {
					t.Fatal(err)
				}
			}
			var samples []int64
			for _, f := range w.capture(score) {
				if f.ID != server.IDPlaySystemChatCB {
					continue
				}
				key, args, ok := componentArgs(fmt.Sprintf("%#x:%s", f.ID, f.Data))
				if ok && key == "commands.scoreboard.players.get.success" {
					samples = append(samples, w.playerScoreValue("locTime", args))
				}
			}
			if len(samples) != 3 {
				t.Fatalf("range edit scores %v", samples)
			}
			before, middle, last := samples[0], samples[1], samples[2]
			nextFrame()
			nextFrame()
			w.flush()
			if now := w.now(); now != w.age {
				t.Fatalf("world advanced to %d, want %d", now, w.age)
			}
			w.frameOwner = ""
			if before != middle || before != last {
				t.Fatalf("range edits crossed frames %d/%d/%d", before, middle, last)
			}
			op := int32(0)
			ownerX, otherX := int32(2), int32(8)
			if tc.remove {
				op = 1
				ownerX = 0
				otherX = 0
			}
			got := w.events[0]
			want := []string{reply, reply, rangeMarker(buddy, op, otherX, -1), "frame"}
			var peer []string
			if tc.prefix == rx {
				peer = []string{rangeMarker(locatorBase, op, ownerX, -1)}
			}
			for len(got) > 0 && got[0] == "frame" {
				got = got[1:]
			}
			for len(got) > 1 && got[len(got)-1] == "frame" && got[len(got)-2] == "frame" {
				got = got[:len(got)-1]
			}
			if !slices.Equal(got, want) || !slices.Equal(w.events[1], peer) {
				t.Fatalf("%s%s then %s got %v and %v, want %v and %v", tc.prefix, tc.first, tc.last, got, w.events[1], want, peer)
			}
		}
		w.command("tick rate 20", "commands.tick.rate.success")
	})
}
