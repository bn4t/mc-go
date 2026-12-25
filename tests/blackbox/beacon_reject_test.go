//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"reflect"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func expectBeaconDisconnectBB(v *beaconViewerBB) {
	t := v.t
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	disconnected := false
	for {
		p, err := v.peer.ReadPacket(ctx)
		if errors.Is(err, io.EOF) && disconnected {
			return
		}
		if err != nil {
			t.Fatalf("disconnect received %t error %v", disconnected, err)
		}
		if disconnected {
			t.Fatalf("trailing packet %#x after disconnect", p.ID)
		}
		if p.ID == server.IDPlayDisconnect {
			r := bytes.NewReader(p.Data)
			got, e := nbt.ReadUnnamed(r)
			if e != nil || r.Len() != 0 || !reflect.DeepEqual(got, map[string]any{"translate": "multiplayer.disconnect.generic"}) {
				t.Fatalf("unexpected reason %v: %v", got, e)
			}
			disconnected = true
			continue
		}
		v.record(p)
		if len(v.events) != 0 {
			t.Fatalf("changed menu before disconnect: %v", v.events)
		}
	}
}

// The observer's remove, cursor, payment and player-list events have
// distinct positions in the stream. Tie each item update to its spawn ID.
func watchBeaconRemovalBB(viewer, leaver *beaconViewerBB, x float64) {
	drops := make(map[int32]*beaconTossBB)
	viewer.observe = func(p conformance.Packet) {
		t := viewer.t
		emit := func(name string) { viewer.events = append(viewer.events, name) }
		r := protocol.NewPacketReader(p.Data)
		switch p.ID {
		case server.IDPlayRemoveEntity:
			n, e := r.VarInt()
			id, f := r.VarInt()
			if e != nil || f != nil || n != 1 || id != leaver.peer.EntityID || r.Remaining() != 0 {
				t.Fatalf("unexpected player removal %x", p.Data)
			}
			emit("remove")
		case server.IDPlayPlayerInfoRemove:
			n, e := r.VarInt()
			id, f := r.UUID()
			if e != nil || f != nil || n != 1 || id != server.OfflineUUID(leaver.peer.Username()) || r.Remaining() != 0 {
				t.Fatalf("unexpected tab removal %x", p.Data)
			}
			emit("tab")
		case server.IDPlaySpawnEntity:
			count := int32(4)
			if len(drops) > 0 {
				count = 1
			}
			q := &beaconTossBB{viewer: viewer, x: x, amount: count}
			q.record(p)
			if q.item == 0 || drops[q.item] != nil {
				t.Fatalf("unexpected drop %x", p.Data)
			}
			drops[q.item] = q
		case server.IDPlayEntityMetadata, server.LatestVersion().IDs.PlayMoveEntityPos:
			id, err := r.VarInt()
			if err != nil {
				t.Fatal(err)
			}
			if q := drops[id]; q != nil {
				q.record(p)
				viewer.events[len(viewer.events)-1] += fmt.Sprintf("=%d", q.amount)
			}
		default:
			viewer.record(p)
		}
	}
}

func appendBeaconUpdatesBB(want, events []string) []string {
	// The two initial spawns are ordered. On the next
	// tracker pass either entity can be visited first,
	// with its position followed by its dirty stack.
	order := [2]string{"4", "1"}
	if len(events) > len(want) && events[len(want)] == "move=1" {
		order = [2]string{"1", "4"}
	}
	for _, count := range order {
		want = append(want, "move="+count, "stack="+count)
	}
	return want
}

func TestBeaconRejectionParity(t *testing.T) {
	cases := []struct {
		primary, secondary string
		paid               bool
		level              int32
	}{
		{"speed", "", false, 4},
		{"", "", false, 4},
		{"", "speed", false, 4},
		{"speed", "haste", true, 4},
		{"regeneration", "", true, 4},
		{"poison", "", true, 4},
		{"speed", "poison", true, 4},
		{"speed", "regeneration", true, 3},
		{"strength", "", true, 2},
		{"resistance", "", true, 1},
		{"speed", "", true, 0},
	}
	names := []string{"Observer"}
	for i := range cases {
		names = append(names, fmt.Sprintf("Rejected%d", i))
	}
	tg := requireBlackboxFiles(t, map[string]string{"gamemode": "creative", "view-distance": "4", "command-spam-threshold-seconds": "0"}, map[string]string{"ops.json": opsJSONFor(names...)}, func(s *server.Server) { s.GameMode = server.GameModeCreative; s.ViewDistance = 4 })
	defer tg.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			join := func(name string, x float64) *beaconViewerBB {
				v := &beaconViewerBB{combatClock: &combatClock{t: t, peer: openChatTestPeer(t, host.addr, name)}}
				v.freezeAt(4, x, -60, 8.5, map[[2]int32]bool{{0, 0}: true})
				return v
			}
			observer := join(names[0], 6.5)
			observer.command("gamerule minecraft:spawn_mobs false", "commands.gamerule.set")
			observer.command("scoreboard objectives add BeaconTicks minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
			observer.waitForEntityTicks([2]int32{0, 0})
			observer.command("fill 4 -64 4 12 -61 12 iron_block", "commands.fill.success")
			observer.command("setblock 8 -60 8 beacon", "commands.setblock.success")
			observer.advance(81)
			observer.extra = []int32{server.IDPlayPlayerInfoRemove, server.LatestVersion().IDs.PlayMoveEntityPos}
			level := int32(4)
			for i, tc := range cases {
				if tc.level != level {
					level = tc.level
					observer.command(fmt.Sprintf("setblock 8 %d 8 stone", -61-level), "commands.setblock.success")
					observer.advance(80)
				}
				a := join(names[i+1], 10.5)
				a.command("item replace entity @s inventory.0 with iron_ingot 5", "")
				// The new player gets a play-time score on its first tick.
				// Use the established observer to witness those ticks first.
				observer.waitPlayerFrames("BeaconTicks", 3)
				a.waitPlayerFrames("BeaconTicks", 3)
				p := &beaconPairBB{a: a, b: observer}
				a.extra = []int32{server.IDPlayContainerSlot, server.IDPlayOpenScreen, server.IDPlayContainerClose, server.IDPlayContainerContent, server.IDPlayContainerProperty, server.IDPlayBlockChangedAck, server.IDPlaySetCursorItem}
				a.observe, observer.observe = a.record, observer.record
				a.submit(tc.primary, tc.secondary)
				p.expect("no open window", nil, nil)
				p.open(a, 1, tc.level)
				if tc.paid {
					p.take()
					p.pay(4)
				}
				watchBeaconRemovalBB(observer, a, 10.5)
				a.submit(tc.primary, tc.secondary)
				expectBeaconDisconnectBB(a)
				observer.waitPlayerFrames("BeaconTicks", 5)
				want := []string{"remove", "tab"}
				if tc.paid {
					want = []string{"remove", "item", "stack=4", "item", "stack=1", "tab"}
					want = appendBeaconUpdatesBB(want, observer.events)
				}
				if !slices.Equal(observer.events, want) {
					t.Fatalf("choice %+v removal %v want %v", tc, observer.events, want)
				}
				observer.events = nil
				observer.observe = nil
				(&beaconPairBB{a: observer}).checkBlock(int(level), "", "")
				if tc.paid {
					observer.command("kill @e[type=item]", "commands.kill.success.multiple")
				}
				t.Logf("level %d paid %t rejected %q/%q", level, tc.paid, tc.primary, tc.secondary)
			}
		})
	}
}
