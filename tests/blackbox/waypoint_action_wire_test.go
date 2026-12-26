//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

const locatorBase = "LocatorBase"

// The owner's query and the other player's command both return a receipt.
// Read through both even in windows that are expected to stay silent.
type waypointPair struct {
	*combatClock
	buddy      *conformance.PlayClient
	flush      func()
	position   func(*conformance.PlayClient) [3]float64
	events     [2][]string
	frameOwner string
	lastFrame  int32
}

func withWaypointPair(t *testing.T, run func(*testing.T, *waypointPair)) {
	t.Helper()
	withWaypointColumns(t, nil, run)
}
func withWaypointColumns(t *testing.T, columns [][2]int32, run func(*testing.T, *waypointPair)) {
	t.Helper()
	const mate = locatorBase
	tg := requireBlackboxFiles(t, map[string]string{"gamemode": "survival", "command-spam-threshold-seconds": "0", "view-distance": "3", "simulation-distance": "3"}, map[string]string{"ops.json": opsJSONFor(mate)}, func(s *server.Server) {
		s.GameMode = server.GameModeSurvival
		s.ViewDistance = 3
		s.OpsRequired = true
		s.SetOpLevel(mate, 4)
	})
	defer tg.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 210*time.Second)
			defer cancel()
			q := compactSaveOpen(t, ctx, host.addr, 776, mate)
			d := &combatClock{t: t, peer: q}
			needed := map[[2]int32]bool{{0, 0}: true}
			for _, pos := range columns {
				needed[pos] = true
			}
			d.freezeAt(3, 2.5, -60, 8.5, needed)
			d.command("gamerule minecraft:respawn_radius 0", "commands.gamerule.set")
			d.command("setworldspawn 8 -60 8", "commands.setworldspawn.success")
			d.command("scoreboard objectives add locTime minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
			d.command("scoreboard objectives setdisplay sidebar locTime", "commands.scoreboard.objectives.display.set")
			d.command("scoreboard players set @s locTime 100", "commands.scoreboard.players.set.success.single")

			var tx int32
			p := compactSaveOpen(t, ctx, host.addr, 776, "WayBuddy")
			d.waitPlayerFrames("locTime", 6)
			w := &waypointPair{combatClock: d, buddy: p}
			see := func(i int) func(conformance.Packet) {
				return func(f conformance.Packet) {
					if i == 0 && w.frameOwner != "" && f.ID == server.IDPlayUpdateScore {
						r := protocol.NewPacketReader(f.Data)
						name, e1 := r.String()
						objective, e2 := r.String()
						score, e3 := r.VarInt()
						if e1 != nil || e2 != nil || e3 != nil {
							t.Fatal("short player score")
						}
						if name == w.frameOwner && objective == "locTime" {
							if w.lastFrame != 0 && score != w.lastFrame+1 {
								t.Fatalf("skipped player score %d to %d", w.lastFrame, score)
							}
							w.lastFrame = score
							w.events[0] = append(w.events[0], "frame")
						}
					}
					if f.ID == 0x8a {
						w.events[i] = append(w.events[i], fmt.Sprintf("%x", f.Data))
					}
					if i == 0 && f.ID == server.IDPlaySystemChatCB {
						key := chatKey(f.Data)
						if key != "" && key != "commands.scoreboard.players.get.success" && key != "commands.time.query.gametime" {
							w.events[i] = append(w.events[i], key)
						}
					}
				}
			}
			w.flush = func() {
				tx++
				requestEntityDataBB(t, q, tx, q.EntityID)
				readEntityDataBB(t, ctx, q, tx, see(0))
				for _, packet := range capturePlayCommand(t, p, "help", 0x8a) {
					see(1)(packet)
				}
			}

			w.position = func(p *conformance.PlayClient) [3]float64 {
				tx++
				requestEntityDataBB(t, q, tx, p.EntityID)
				tag := readEntityDataBB(t, ctx, q, tx, see(0))
				return entityVectorBB(t, tag, "Pos")
			}
			d.extra = []int32{0x8a}
			d.observe = see(0)
			w.flush()

			run(t, w)
		})
	}
}

func TestWaypointIconParity(t *testing.T) {
	withWaypointPair(t, func(t *testing.T, d *waypointPair) {
		const mate = locatorBase
		const standard = "minecraft:default"
		const uncolored = -1
		const rule = "commands.gamerule.set"
		// Both players stand at Y -60, Z 8. Removal always carries
		// the default icon and an empty position, even for custom markers.
		marker := func(source string, x int32, style string, rgb int) string {
			var b protocol.Buffer
			remove := x < 0
			if remove {
				b.VarInt(1)
			} else {
				b.VarInt(0)
			}
			b.Bool(true)
			b.UUID(server.OfflineUUID(source))
			b.String(style)
			b.Bool(rgb != uncolored)
			if rgb != uncolored {
				b.Byte(byte(rgb >> 16))
				b.Byte(byte(rgb >> 8))
				b.Byte(byte(rgb))
			}
			if remove {
				b.VarInt(0)
			} else {
				b.VarInt(1)
				b.VarInt(x)
				b.VarInt(-60)
				b.VarInt(8)
			}
			return fmt.Sprintf("%x", b.Bytes())
		}
		dropBuddy := marker("WayBuddy", -1, standard, uncolored)
		dropBase := marker(mate, -1, standard, uncolored)
		base := marker(mate, 2, standard, uncolored)
		for i, tc := range []struct {
			command       string
			viewer, buddy []string
		}{
			{"waypoint modify WayBuddy color gold", []string{dropBuddy, marker("WayBuddy", 8, standard, 0xffaa00), "commands.waypoint.modify.color"}, nil},
			{"waypoint modify WayBuddy color hex 1a539b", []string{dropBuddy, marker("WayBuddy", 8, standard, 0x1a539b), "commands.waypoint.modify.color"}, nil},
			{"waypoint modify WayBuddy style set demo:crest", []string{dropBuddy, marker("WayBuddy", 8, "demo:crest", 0x1a539b), "commands.waypoint.modify.style"}, nil},
			{"waypoint modify WayBuddy style set minecraft:default", []string{dropBuddy, marker("WayBuddy", 8, standard, 0x1a539b), "commands.waypoint.modify.style"}, nil},
			{"waypoint modify WayBuddy color reset", []string{dropBuddy, marker("WayBuddy", 8, standard, uncolored), "commands.waypoint.modify.color.reset"}, nil},
			{"team add wave", []string{"commands.team.add.success"}, nil},
			{"team modify wave color black", []string{"commands.team.option.color.success"}, nil},
			{"team join wave WayBuddy", []string{marker("WayBuddy", 8, standard, 0x303030), "commands.team.join.success.single"}, nil},
			{"waypoint modify WayBuddy color blue", []string{dropBuddy, marker("WayBuddy", 8, standard, 0x5555ff), "commands.waypoint.modify.color"}, nil},
			{"waypoint modify WayBuddy color reset", []string{dropBuddy, marker("WayBuddy", 8, standard, 0x303030), "commands.waypoint.modify.color.reset"}, nil},
			{"team leave WayBuddy", []string{marker("WayBuddy", 8, standard, uncolored), "commands.team.leave.success.single"}, nil},
			{"waypoint modify WayBuddy color black", []string{dropBuddy, marker("WayBuddy", 8, standard, 0x000000), "commands.waypoint.modify.color"}, nil},
			{"waypoint modify WayBuddy color hex 000000", []string{dropBuddy, marker("WayBuddy", 8, standard, 0x000000), "commands.waypoint.modify.color"}, nil},
			{"waypoint modify WayBuddy style set compass", []string{dropBuddy, marker("WayBuddy", 8, "minecraft:compass", 0x000000), "commands.waypoint.modify.style"}, nil},
			{"waypoint modify WayBuddy style reset", []string{dropBuddy, marker("WayBuddy", 8, standard, 0x000000), "commands.waypoint.modify.style"}, nil},
			{"waypoint modify WayBuddy style reset", []string{dropBuddy, marker("WayBuddy", 8, standard, 0x000000), "commands.waypoint.modify.style"}, nil},
			{"waypoint modify WayBuddy color gold", []string{dropBuddy, marker("WayBuddy", 8, standard, 0xffaa00), "commands.waypoint.modify.color"}, nil},
			{"waypoint modify WayBuddy color gold", []string{dropBuddy, marker("WayBuddy", 8, standard, 0xffaa00), "commands.waypoint.modify.color"}, nil},
			{"gamerule minecraft:locator_bar false", []string{dropBuddy, rule}, []string{dropBase}},
			{"gamerule minecraft:locator_bar false", []string{rule}, nil},
			{"waypoint modify WayBuddy style set demo:star", []string{"commands.waypoint.modify.style"}, nil},
			{"waypoint modify WayBuddy color red", []string{"commands.waypoint.modify.color"}, nil},
			{"tp WayBuddy 10.5 -60 8.5", []string{"commands.teleport.success.location.single"}, nil},
			{"gamerule minecraft:locator_bar true", []string{marker("WayBuddy", 10, "demo:star", 0xff5555), rule}, []string{base}},
			{"gamerule minecraft:locator_bar true", []string{rule}, nil},
			{"wire false", []string{dropBuddy, rule}, []string{dropBase}},
			{"wire true", []string{marker("WayBuddy", 10, "demo:star", 0xff5555), rule}, []string{base}},
			{"wire both", []string{dropBuddy, rule, marker("WayBuddy", 10, "demo:star", 0xff5555), rule}, []string{dropBase, base}},
			{"waypoint modify WayBuddy color hex 123", []string{dropBuddy, marker("WayBuddy", 10, "demo:star", 0x112233), "commands.waypoint.modify.color"}, nil},
			{"waypoint modify WayBuddy color hex FFAABB", []string{dropBuddy, marker("WayBuddy", 10, "demo:star", 0xffaabb), "commands.waypoint.modify.color"}, nil},
			{"waypoint modify WayBuddy color hex 11223344", []string{"literal", "literal"}, nil},
			{"waypoint modify WayBuddy color hex gggggg", []string{"literal", "literal"}, nil},
			{"waypoint modify WayBuddy style set Bad:ID", []string{"literal", "literal"}, nil},
			{"waypoint modify WayBuddy color blue bad", []string{"literal", "literal"}, nil},
			{"waypoint modify WayBuddy color reset", []string{dropBuddy, marker("WayBuddy", 10, "demo:star", uncolored), "commands.waypoint.modify.color.reset"}, nil},
			{"waypoint modify WayBuddy color reset", []string{dropBuddy, marker("WayBuddy", 10, "demo:star", uncolored), "commands.waypoint.modify.color.reset"}, nil},
			{"waypoint modify WayBuddy style set :ridge", []string{dropBuddy, marker("WayBuddy", 10, "minecraft:ridge", uncolored), "commands.waypoint.modify.style"}, nil},
		} {
			cmd := tc.command
			d.events = [2][]string{}
			switch cmd {
			case "wire true":
				sendChatWirePacket(t, d.peer, server.IDPlaySetGameRuleSB, gameRuleBatch([2]string{"locator_bar", "true"}))
			case "wire false":
				sendChatWirePacket(t, d.peer, server.IDPlaySetGameRuleSB, gameRuleBatch([2]string{"locator_bar", "false"}))
			case "wire both":
				sendChatWirePacket(t, d.peer, server.IDPlaySetGameRuleSB, gameRuleBatch([2]string{"locator_bar", "false"}, [2]string{"minecraft:locator_bar", "true"}))
			default:
				d.command(cmd, "")
			}
			d.waitPlayerFrames("locTime", 3)
			d.flush()
			if !slices.Equal(d.events[0], tc.viewer) || !slices.Equal(d.events[1], tc.buddy) {
				t.Fatalf("case %d %q viewer %v, buddy %v, want viewer %v, buddy %v", i, cmd, d.events[0], d.events[1], tc.viewer, tc.buddy)
			}
		}
	})
}

func TestWaypointMovementParity(t *testing.T) {
	withWaypointPair(t, func(t *testing.T, w *waypointPair) {
		const buddy = "WayBuddy"
		const base = locatorBase
		const track = 0
		const update = 2
		const reply = "commands.teleport.success.location.single"
		header := func(name string, op, kind int32) *protocol.Buffer {
			var b protocol.Buffer
			b.VarInt(op)
			b.Bool(true)
			b.UUID(server.OfflineUUID(name))
			b.String("minecraft:default")
			b.Bool(false)
			b.VarInt(kind)
			return &b
		}
		block := func(name string, op, x, y, z int32) string {
			b := header(name, op, 1)
			b.VarInt(x)
			b.VarInt(y)
			b.VarInt(z)
			return fmt.Sprintf("%x", b.Bytes())
		}
		chunk := func(name string, op, x, z int32) string {
			b := header(name, op, 2)
			b.VarInt(x)
			b.VarInt(z)
			return fmt.Sprintf("%x", b.Bytes())
		}
		angle := func(name string, op int32, bits uint32) string {
			b := header(name, op, 3)
			b.Float(math.Float32frombits(bits))
			return fmt.Sprintf("%x", b.Bytes())
		}

		check := func(label string, viewer, other []string) {
			t.Helper()
			w.waitPlayerFrames("locTime", 3)
			w.flush()
			if !slices.Equal(w.events[0], viewer) || !slices.Equal(w.events[1], other) {
				t.Fatalf("%q got %v and %v, want %v and %v", label, w.events[0], w.events[1], viewer, other)
			}
		}

		// Send actual player movement in both directions. Even when the
		// block stays the same, verify the exact new position on the server.
		for _, tc := range []struct {
			self   bool
			x, z   float64
			marker string
		}{
			{false, 9, 8, block(buddy, update, 9, -60, 8)},
			{false, 9.75, 8.5, ""},
			{false, 10.5, 9.5, block(buddy, track, 10, -60, 9)},
			{true, 3.5, 8.5, block(base, update, 3, -60, 8)},
			{false, 10.5, 8.5, block(buddy, update, 10, -60, 8)},
			{false, 8.5, 8.5, block(buddy, track, 8, -60, 8)},
			{true, 2.5, 8.5, block(base, update, 2, -60, 8)},
		} {
			w.events = [2][]string{}
			actor := w.buddy
			var viewer, other []string
			if tc.self {
				actor = w.peer
				other = []string{tc.marker}
			} else if tc.marker != "" {
				viewer = []string{tc.marker}
			}
			if err := actor.Move(tc.x, -60, tc.z, 0, 0, true); err != nil {
				t.Fatal(err)
			}
			w.flush()
			if got := w.position(actor); got != ([3]float64{tc.x, -60, tc.z}) {
				t.Fatalf("move %s to %g -60 %g gave %v", actor.Username(), tc.x, tc.z, got)
			}
			check(fmt.Sprintf("move %s %g %g", actor.Username(), tc.x, tc.z), viewer, other)

		}

		// A short move can carry the old representation across a boundary.
		// Longer moves replace it at the new block, chunk or bearing.
		for _, tc := range []struct{ command, marker string }{
			{"tp WayBuddy 9.0 -60 8.0", block(buddy, update, 9, -60, 8)},
			{"tp WayBuddy 9.500 -60 8.500", ""},
			{"tp WayBuddy 10.500 -60 9.500", block(buddy, track, 10, -60, 9)},
			{"tp WayBuddy 10.500 -60 8.500", block(buddy, update, 10, -60, 8)},
			{"tp WayBuddy 15.500 -60 8.500", block(buddy, track, 15, -60, 8)},
			{"tp WayBuddy 16.0 -60 8.0", block(buddy, update, 16, -60, 8)},
			{"tp WayBuddy 47.500 -60 8.500", block(buddy, track, 47, -60, 8)},
			{"tp WayBuddy 48.0 -60 8.500", block(buddy, update, 48, -60, 8)},
			{"tp WayBuddy 63.500 -60 8.500", block(buddy, track, 63, -60, 8)},
			{"tp WayBuddy 64.0 -60 8.500", block(buddy, update, 64, -60, 8)},
			{"tp WayBuddy 65.0 -60 9.0", chunk(buddy, track, 4, 0)},
			{"tp WayBuddy 69.0 -60 8.500", ""},
			{"tp WayBuddy 80.0 -60 8.500", chunk(buddy, update, 5, 0)},
			{"tp WayBuddy 96.0 -60 8.500", chunk(buddy, update, 6, 0)},
			{"tp WayBuddy 66.0 -60 8.500", chunk(buddy, track, 4, 0)},
			{"tp WayBuddy 48.500 -60 8.500", chunk(buddy, update, 3, 0)},
			{"tp WayBuddy 47.500 -60 8.500", block(buddy, track, 47, -60, 8)},
			{"tp WayBuddy 8.500 -60 8.500", block(buddy, track, 8, -60, 8)},
			{"tp WayBuddy 70.0 -60 8.500", chunk(buddy, track, 4, 0)},
			{"tp WayBuddy 8.500 -60 8.500", block(buddy, track, 8, -60, 8)},
			{"tp WayBuddy 334.500 -60 8.500", chunk(buddy, track, 20, 0)},
			{"tp WayBuddy 334.501 -60 8.500", ""},
			{"tp WayBuddy 335.0 -60 8.500", ""},
			{"tp WayBuddy 339.0 -60 10.0", chunk(buddy, update, 21, 0)},
			{"tp WayBuddy 340.0 -60 12.0", ""},
			{"tp WayBuddy 345.0 -60 13.0", ""},
			{"tp WayBuddy 340.0 -60 20.0", chunk(buddy, update, 21, 1)},
			{"tp WayBuddy 1000.0 -60 8.500", angle(buddy, track, 0xbfc90fdb)},
			{"tp WayBuddy 2.500 -60 450.0", angle(buddy, update, 0x00000000)},
			{"tp WayBuddy -400.0 -60 8.500", angle(buddy, update, 0x3fc90fdb)},
			{"tp WayBuddy -385.0 -60 8.500", ""},
			{"tp WayBuddy -330.0 -60 8.500", ""},
			{"tp WayBuddy 8.500 -60 8.500", block(buddy, track, 8, -60, 8)},
			{"tp LocatorBase 3.500 -60 8.500", block(base, update, 3, -60, 8)},
			{"tp LocatorBase 68.500 -60 8.500", chunk(base, track, 4, 0)},
			{"tp LocatorBase 73.500 -60 8.500", ""},
			{"tp LocatorBase 111.500 -60 8.500", chunk(base, track, 6, 0)},
			{"tp LocatorBase 410.0 -60 8.500", angle(base, track, 0xbfc90fdb)},
			{"tp LocatorBase 412.0 -60 15.500", angle(base, update, 0xbfc6d78a)},
			{"tp LocatorBase 2.500 -60 8.500", block(base, track, 2, -60, 8)},
		} {
			w.events = [2][]string{}
			w.command(tc.command, reply)
			var viewer, other []string
			if tc.marker != "" {
				if strings.HasPrefix(tc.command, "tp WayBuddy ") {
					viewer = []string{tc.marker}
				} else {
					other = []string{tc.marker}
				}
			}
			check(tc.command, append(viewer, reply), other)
		}

		// The world stays frozen, but the source's play_time still advances.
		// Between each pair of visible scores it restores the accepted position
		// and then samples the next descent. Count complete frames only.
		for _, tc := range []struct {
			height string
			top    int32
		}{
			{"-59", -59}, {"-56", -56}, {"-56.95", -57},
		} {
			w.command("tp WayBuddy 10.500 -60 9.500", reply)
			w.waitPlayerFrames("locTime", 3)
			w.flush()
			w.frameOwner = "WayBuddy"
			w.lastFrame = 0
			w.extra = []int32{0x8a, server.IDPlayUpdateScore}
			w.events = [2][]string{}
			w.command("tp WayBuddy 10.500 "+tc.height+" 9.500", reply)
			w.waitPlayerFrames("locTime", 79)
			w.flush()
			w.frameOwner = ""
			w.extra = []int32{0x8a}
			up := block(buddy, update, 10, tc.top, 9)
			first := up
			if tc.top != -59 {
				first = block(buddy, track, 10, tc.top, 9)
			}
			got := w.events[0]
			if len(w.events[1]) != 0 {
				t.Fatalf("Y %s self markers %v", tc.height, w.events[1])
			}
			for len(got) > 0 && got[0] == "frame" {
				got = got[1:]
			}
			if len(got) < 3 || got[0] != first || got[1] != reply || got[2] != "frame" {
				t.Fatalf("Y %s opening %v", tc.height, got)
			}
			got = got[3:]

			// Each height was measured for 78 complete descents. The fraction
			// at -56.95 shifts both transitions and hits the support face on
			// the 75th descent, so the following frame is one block again.
			for i := 1; i <= 78; i++ {
				y := tc.top - 1
				switch tc.height {
				case "-56":
					switch {
					case i >= 72:
						y = -60
					case i >= 36:
						y = -59
					case i >= 15:
						y = -58
					}
				case "-56.95":
					switch {
					case i >= 76:
						y = -58
					case i >= 37:
						y = -60
					case i >= 16:
						y = -59
					}
				}
				op := int32(update)
				if y < tc.top-1 {
					op = track
				}
				want := []string{block(buddy, op, 10, y, 9), "frame", block(buddy, op, 10, tc.top, 9)}
				if len(got) < 3 || !slices.Equal(got[:3], want) {
					t.Fatalf("Y %s sample %d got %v, want %v", tc.height, i, got[:min(3, len(got))], want)
				}
				got = got[3:]
			}
		}
	})
}
