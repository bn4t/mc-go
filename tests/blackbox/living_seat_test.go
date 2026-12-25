package blackbox

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Restrict the trace to pairing boundaries, identities, equipment,
// passenger lists and removals. IDs are learned from the add packets.
// Exact list bodies matter even when a passenger hasn't paired yet.
type livingSeatTrace struct {
	c             *combatClock
	ids           []int32
	events, loose []string
	inside        bool
}

func startLivingSeatTrace(c *combatClock) *livingSeatTrace {
	tr := &livingSeatTrace{c: c}
	ids := server.LatestVersion().IDs
	c.extra = []int32{ids.PlaySetPassengers, ids.PlayBundleDelimiter}
	c.observe = func(p conformance.Packet) {
		t := c.t
		var event string
		switch p.ID {
		case ids.PlayBundleDelimiter:
			if len(p.Data) != 0 {
				t.Fatalf("delimiter %x", p.Data)
			}
			tr.inside = !tr.inside
			event = "|"
		case server.IDPlaySpawnEntity:
			a, ok := fwDecodeSpawn(fwPkt{id: p.ID, data: p.Data})
			if !ok || !tr.inside || slices.Contains(tr.ids, a.eid) {
				t.Fatalf("invalid add %x, already paired %v", p.Data, tr.ids)
			}
			typ, _ := server.EntityTypeName(a.typ)
			tr.ids = append(tr.ids, a.eid)
			event = seatAdd(typ, a.x, a.y, a.z)
		case server.IDPlayRemoveEntity:
			event = fmt.Sprintf("remove %x", p.Data)
		case server.IDPlaySetEquipment:
			event = fmt.Sprintf("gear %x", p.Data)
		case ids.PlaySetPassengers:
			event = fmt.Sprintf("seats %x", p.Data)
			if !tr.inside {
				tr.loose = append(tr.loose, event)
				return
			}
		default:
			return
		}
		tr.events = append(tr.events, event)
	}
	return tr
}

func seatAdd(kind string, x, y, z float64) string {
	return fmt.Sprintf("add %s %g %g %g", kind, x, y, z)
}

func seatList(parent int32, riders ...int32) string {
	var b protocol.Buffer
	b.VarInt(parent)
	b.VarInt(int32(len(riders)))
	for _, id := range riders {
		b.VarInt(id)
	}
	return fmt.Sprintf("seats %x", b.Bytes())
}

func seatStone(id int32) string {
	var b protocol.Buffer
	b.VarInt(id)
	return fmt.Sprintf("gear %x0001010000", b.Bytes())
}

func (tr *livingSeatTrace) waitFor(count, changes int) []int32 {
	c := tr.c
	c.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if c.now() != c.age {
			c.t.Fatal("world advanced during pairing")
		}
		if len(tr.ids) >= count && len(tr.loose) >= changes && !tr.inside {
			break
		}
		if time.Now().After(deadline) {
			c.t.Fatalf("incomplete seat trace %v, changes %v", tr.events, tr.loose)
		}
	}
	if len(tr.ids) != count {
		c.t.Fatalf("paired %v, want %d participants", tr.ids, count)
	}
	return tr.ids
}

func (tr *livingSeatTrace) check(events, loose []string) {
	tr.c.t.Helper()
	// Different vehicles can flush in either order on a tracker pass.
	slices.Sort(tr.loose)
	slices.Sort(loose)
	if tr.inside || !slices.Equal(tr.events, events) || !slices.Equal(tr.loose, loose) {
		tr.c.t.Fatalf("seat trace %v, loose %v\nwant %v, loose %v", tr.events, tr.loose, events, loose)
	}
	tr.events = nil
	tr.loose = nil
}

func seatData(c *combatClock, tag string) map[string]any {
	c.t.Helper()
	a := c.command("data get entity @e[tag="+tag+",limit=1]", "commands.data.entity.query")
	if len(a) != 2 {
		c.t.Fatalf("missing %s", tag)
	}
	r := snbtReader{s: mobKBComponentTextBB(a[1])}
	m, ok := r.value().(map[string]any)
	if !ok || r.truncated {
		c.t.Fatalf("unreadable %s: %s", tag, r.s)
	}
	return m
}

func checkSeatCoordinates(t *testing.T, m map[string]any, x, y, z float64) {
	t.Helper()
	pos, _ := m["Pos"].([]any)
	if !slices.Equal(pos, []any{x, y, z}) {
		t.Fatalf("passenger position %v want %g %g %g", pos, x, y, z)
	}
}

func pairedLivingSeats(t *testing.T, run func(*testing.T, *combatClock, *livingSeatTrace)) {
	t.Helper()
	tg := requireBlackboxFiles(t, map[string]string{"gamemode": "creative", "view-distance": "4", "command-spam-threshold-seconds": "0"}, map[string]string{"ops.json": opsJSONFor("Pickup")}, func(s *server.Server) { s.GameMode = server.GameModeCreative; s.ViewDistance = 4 })
	defer tg.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			peer := openChatTestPeer(t, host.addr, "Pickup")
			c := &combatClock{t: t, peer: peer}
			c.freezeAt(4, .5, -50, 15.5, map[[2]int32]bool{{-1, 0}: true, {0, 0}: true, {-1, 1}: true, {0, 1}: true})
			c.command("gamerule minecraft:spawn_mobs false", "commands.gamerule.set")

			c.waitForEntityTicks([2]int32{-1, 0}, [2]int32{0, 0}, [2]int32{0, 1})
			run(t, c, startLivingSeatTrace(c))
		})
	}
}

func TestSummonedLivingPassengerPairingParity(t *testing.T) {
	pairedLivingSeats(t, func(t *testing.T, c *combatClock, tr *livingSeatTrace) {
		c.command(`summon pig 5.5 -50 18.5 {Tags:["tree"],NoAI:1b,NoGravity:1b,Passengers:[{id:"minecraft:sheep",Tags:["branch"],NoAI:1b,Passengers:[{id:"minecraft:chicken",Tags:["leaf"],NoAI:1b}]},{id:"minecraft:cow",Tags:["side"],NoAI:1b}]}`, "commands.summon.success")
		c.command(`summon pig 8.5 -50 18.5 {Tags:["second"],NoAI:1b,NoGravity:1b,Passengers:[{NoAI:1b},{id:"minecraft:nothing"},{id:"minecraft:piglin",NoAI:1b,Tags:["seated"],equipment:{mainhand:{id:"minecraft:stone",count:1}}}]}`, "commands.summon.success")
		ids := tr.waitFor(6, 3)
		root := seatList(ids[0], ids[1], ids[3])
		branch := seatList(ids[1], ids[2])
		single := seatList(ids[4], ids[5])
		tr.check([]string{
			"|", seatAdd("pig", 5.5, -50, 18.5), root, "|",
			"|", seatAdd("sheep", 5.5, -50, 18.5), branch, root, "|",
			"|", seatAdd("chicken", 5.5, -50, 18.5), branch, "|",
			"|", seatAdd("cow", 5.5, -50, 18.5), root, "|",
			"|", seatAdd("pig", 8.5, -50, 18.5), single, "|",
			"|", seatAdd("piglin", 8.5, -50, 18.5), seatStone(ids[5]), single, "|",
		}, []string{root, branch, single})
		for tick := 0; tick <= 2; tick++ {
			if tick > 0 {
				c.advance(1)
			}
			for _, p := range []struct {
				tag  string
				x, y float64
			}{
				{"tree", 5.5, -50},
				{"branch", 5.5, -49.13125002384186},
				{"leaf", 5.5, -47.893750071525574},
				{"side", 5.5, -49.13125002384186},
				{"second", 8.5, -50},
				{"seated", 8.5, -49.83125001192093},
			} {
				y := p.y
				if tick == 0 {
					y = -50
				}
				checkSeatCoordinates(t, seatData(c, p.tag), p.x, y, 18.5)
			}
			var updates []string
			if tick == 1 {
				updates = []string{seatStone(ids[5])}
			}
			tr.check(updates, nil)
		}
	})
}
