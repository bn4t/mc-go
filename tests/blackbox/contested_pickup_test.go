//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"io"
	"net"
	"slices"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Player frames continue while item physics is frozen. The eligible
// player who gets the first frame can take the item even when the
// other player is closer. A partial insertion leaves a smaller drop
// for the next player in the same frame.
func TestContestedPickupParity(t *testing.T) {
	withRelationPair(t, func(t *testing.T, d *combatClock, q *conformance.PlayClient) {
		checkContestedPickup(t, d, q, false)
	})
}

// Reserve the guest socket first but send its login only after the pilot
// is playing. This separates connection order from entity and login order.
func TestStaggeredPickupParity(t *testing.T) {
	withRelationConnections(t, reserveGuest, func(t *testing.T, d *combatClock, q *conformance.PlayClient) {
		checkContestedPickup(t, d, q, true)
	})
}

func reserveGuest(t *testing.T, ctx context.Context, addr string) string {
	t.Helper()
	remote, err := (&net.Dialer{}).DialContext(ctx, "tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { remote.Close() })
	local, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { local.Close() })
	go func() {
		peer, e := local.Accept()
		if e != nil {
			return
		}
		defer peer.Close()
		defer remote.Close()
		go func() { defer remote.Close(); _, _ = io.Copy(remote, peer) }()
		_, _ = io.Copy(peer, remote)
	}()
	return local.Addr().String()
}

func checkContestedPickup(t *testing.T, d *combatClock, q *conformance.PlayClient, guestFirst bool) {
	d.command("scoreboard objectives add pickupTime minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
	d.waitForPlayerClock("pickupTime")
	d.waitForEntityTicks([2]int32{0, 0})
	d.extra = []int32{server.IDPlayContainerSlot, server.IDPlaySetPlayerInventory}
	itemID, _ := server.EntityTypeID("item")
	selected := func(who, name string, count int) {
		cmd := "data get entity " + who + " SelectedItem"
		if count == 0 {
			relReplies(t, d, cmd, "arguments.nbtpath.nothing_found")
			return
		}
		relData(t, d, cmd, fmt.Sprintf(`{count:%d,id:"minecraft:%s"}`, count, name))
	}
	for _, x := range []struct{ pilot, guest float64 }{
		{2.5, 3.5}, {3.5, 2.5},
	} {
		for _, tc := range []struct {
			pos                 float64
			first, second, fill string
		}{
			{2, "survival", "survival", ""},
			{2.1, "survival", "survival", ""},
			{2.5, "survival", "survival", ""},
			{3, "survival", "survival", ""},
			{3.5, "survival", "survival", ""},
			{3.9, "survival", "survival", ""},
			{4, "survival", "survival", ""},
			{3.5, "survival", "survival", ""},
			{3, "survival", "survival", ""},
			{2.5, "survival", "survival", ""},
			{3.25, "survival", "survival", ""},
			{2.75, "survival", "survival", ""},
			{3, "spectator", "survival", ""},
			{3, "survival", "spectator", ""},
			{3, "creative", "survival", ""},
			{3, "survival", "creative", ""},
			{3, "survival", "survival", "one"},
			{3, "survival", "survival", "full"},
		} {
			if guestFirst && tc.fill != "" {
				continue
			}
			d.observe = nil
			_ = d.capture("clear @a")
			for _, p := range []struct {
				name, mode string
				at         float64
			}{
				{"RelPilot", tc.first, x.pilot}, {"RelGuest", tc.second, x.guest},
			} {
				_ = d.capture("gamemode " + p.mode + " " + p.name)
				_ = d.capture(fmt.Sprintf("tp %s %.1f -60 8.5", p.name, p.at))
				relReplies(t, d, fmt.Sprintf("execute if entity @a[name=%s,gamemode=%s]", p.name, p.mode), "commands.execute.conditional.pass_count")
			}
			if tc.fill != "" {
				for _, group := range []struct {
					name string
					size int
				}{{"hotbar", 9}, {"inventory", 27}} {
					for i := 0; i < group.size; i++ {
						stack := "dirt 64"
						if group.name == "hotbar" && i == 0 && tc.fill == "one" {
							stack = "stone 63"
						}
						d.command(fmt.Sprintf("item replace entity @s %s.%d with %s", group.name, i, stack), "commands.item.entity.set.success.single")
					}
				}
			}
			d.waitPlayerFrames("pickupTime", 3)
			relData(t, d, "data get entity @s Pos", fmt.Sprintf("[%.1fd,-60.0d,8.5d]", x.pilot))
			relData(t, d, "data get entity RelGuest Pos", fmt.Sprintf("[%.1fd,-60.0d,8.5d]", x.guest))
			expectedOwner := d.peer.EntityID
			count := int32(5)
			pilotStack := "stone"
			a, b := 5, 0
			want := []string{"spawn", "take", "002405010000", "remove"}
			switch {
			case tc.fill == "one":
				expectedOwner, count = q.EntityID, 4
				a, b = 64, 4
				want = []string{"spawn", "take", "remove", "002440010000"}
			case tc.fill == "full", tc.first == "spectator", tc.pos == 2 && x.pilot == 3.5, tc.pos == 4 && x.pilot == 2.5,
				guestFirst && tc.second != "spectator" && !(tc.pos == 2 && x.guest == 3.5 || tc.pos == 4 && x.guest == 2.5):
				expectedOwner = q.EntityID
				a, b = 0, 5
				if tc.fill == "full" {
					a = 64
					pilotStack = "dirt"
				}
				want = []string{"spawn", "take", "remove"}
			}
			var source int32
			var events []string
			d.observe = func(p conformance.Packet) {
				r := protocol.NewPacketReader(p.Data)
				switch p.ID {
				case server.IDPlaySpawnEntity:
					if spawn, ok := dfDecodeSpawn(p.Data); ok && spawn.typ == itemID {
						id, err := r.VarInt()
						if err != nil || id <= 0 || source != 0 {
							t.Fatalf("item spawn %x", p.Data)
						}
						source = id
						events = append(events, "spawn")
					}
				case server.IDPlayTakeItem:
					id, e1 := r.VarInt()
					owner, e2 := r.VarInt()
					n, e3 := r.VarInt()
					if e1 != nil || e2 != nil || e3 != nil || r.Remaining() != 0 || source == 0 || id != source || owner != expectedOwner || n != count {
						t.Errorf("players %v drop %v take %x want %d by %d x%d", x, tc, p.Data, source, expectedOwner, count)
					}
					events = append(events, "take")
				case server.IDPlayContainerSlot:
					menu, e1 := r.VarInt()
					rev, e2 := r.VarInt()
					if e1 != nil || e2 != nil || menu != 0 || rev < 0 || rev > 32767 {
						t.Fatalf("slot %x", p.Data)
					}
					events = append(events, fmt.Sprintf("%x", p.Data[len(p.Data)-r.Remaining():]))
				case server.IDPlaySetPlayerInventory:
					t.Fatalf("unexpected inventory update %x", p.Data)
				case server.IDPlayRemoveEntity:
					n, e := r.VarInt()
					if e != nil || n < 0 {
						t.Fatalf("remove %x", p.Data)
					}
					for range n {
						id, e := r.VarInt()
						if e != nil {
							t.Fatal(e)
						}
						if source != 0 && id == source {
							events = append(events, "remove")
						}
					}
				}
			}
			d.command(fmt.Sprintf(`summon item %.3f -59.9 8.5 {Tags:[pick],NoGravity:1b,Motion:[0d,0d,0d],Item:{id:"minecraft:stone",count:5}}`, tc.pos), "commands.summon.success")
			d.waitPlayerFrames("pickupTime", 5)
			selected("@s", pilotStack, a)
			selected("RelGuest", "stone", b)
			relReplies(t, d, "execute if entity @e[tag=pick]", "commands.execute.conditional.fail")
			if !slices.Equal(events, want) {
				t.Fatalf("players %v drop %v events %v want %v", x, tc, events, want)
			}
		}
	}
}
