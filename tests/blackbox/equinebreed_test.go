package blackbox

import (
	"bytes"
	"fmt"
	"math"
	"slices"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

// breedLane is one equine breeding lane: the two parents' types, the
// item that puts them in love, and the baby's expected type.
type breedLane struct {
	name            string
	momType, paType string
	loveItem        string
	babyType        string
}

// Keep both parents in open space and verify each feed before the first
// world step. Different crosses have separate sites and never reuse an ID.
func checkEquineBreed(t *testing.T, addr string, x float64, lane breedLane) {
	t.Helper()
	waitForNoOnlinePlayers(t, addr)
	c := equinePlayer(t, addr, "P", x+.75, 7.5)
	capturePlayCommand(t, c, "clear @s")
	holdBreedFood(t, c, lane.loveItem)
	feeder := coldMotionUUIDNBT(server.OfflineUUID(c.Username()))
	var tx int32 = 1
	query := func(id int32, observe func(conformance.Packet)) map[string]any {
		t.Helper()
		tx++
		requestEntityDataBB(t, c, tx, id)
		return readEntityDataBB(t, t.Context(), c, tx, observe)
	}
	var parents [2]int32
	for i, kind := range []string{lane.momType, lane.paType} {
		px := x + float64(i)*1.5
		if err := c.Command(fmt.Sprintf("summon %s %.2f -60 9.5 {Tame:1b,PersistenceRequired:1b}", kind, px)); err != nil {
			t.Fatal(err)
		}
		parents[i] = waitEntityAtBB(t, c, kind, px, -60, 9.5)
		checkAnimalLove(t, query(parents[i], nil), 0, nil)
	}
	if parents[0] == parents[1] {
		t.Fatalf("duplicate parent %v", parents)
	}
	hearts := map[int32]int{}
	var baby int32
	babyType, _ := server.EntityTypeID(lane.babyType)
	trace := func(p conformance.Packet) {
		switch p.ID {
		case server.IDPlayEntityEvent:
			r := protocol.NewPacketReader(p.Data)
			id, a := r.Int()
			code, b := r.Byte()
			if a != nil || b != nil || r.Remaining() != 0 {
				t.Fatalf("bad event %x", p.Data)
			}
			if code == 18 {
				hearts[id]++
			}
		case server.IDPlaySpawnEntity:
			r := protocol.NewPacketReader(p.Data)
			id, a := r.VarInt()
			_, b := r.UUID()
			kind, d := r.VarInt()
			px, e := r.Double()
			_, f := r.Double()
			pz, g := r.Double()
			if a != nil || b != nil || d != nil || e != nil || f != nil || g != nil || id <= 0 {
				t.Fatalf("bad spawn %x", p.Data)
			}
			if kind == babyType && math.Abs(px-x)+math.Abs(pz-9.5) < 4 {
				if id == parents[0] || id == parents[1] || baby != 0 {
					t.Fatalf("unexpected spawn %d, parents %v and baby %d", id, parents, baby)
				}
				baby = id
			}
		}
	}
	for _, id := range parents {
		interactEquine(t, c, id)
		checkAnimalLove(t, query(id, trace), 600, feeder)
		if hearts[id] != 1 {
			t.Fatalf("parent %d feed hearts %v", id, hearts)
		}
	}
	sprintBreedingWorld(t, c, trace)
	for _, id := range parents {
		data := query(id, trace)
		if cooldown, ok := data["Age"].(int32); !ok || cooldown < 5799 || cooldown > 6000 {
			t.Fatalf("parent %d age=%v health=%v love=%v, hearts=%v child=%d", id, data["Age"], data["Health"], data["InLove"], hearts, baby)
		}
		checkAnimalLove(t, data, 0, feeder)
	}
	if baby == 0 {
		t.Fatalf("missing %s spawn", lane.babyType)
	}
	child := query(baby, trace)
	if hearts[parents[0]]+hearts[parents[1]] != 3 || hearts[baby] != 0 {
		t.Fatalf("parents %v and baby %d received hearts %v", parents, baby, hearts)
	}
	if age, ok := child["Age"].(int32); !ok || age < -24000 || age > -23799 {
		t.Fatalf("newborn Age=%v", child["Age"])
	}
	checkAnimalLove(t, child, 0, nil)
	tame := int8(0)
	if lane.babyType == "camel" {
		tame = 1
	}
	if child["Tame"] != tame {
		t.Fatalf("newborn Tame=%v want %d", child["Tame"], tame)
	}
	if lane.babyType == "camel" {
		if child["Health"] != float32(32) {
			t.Fatalf("newborn camel Health=%v", child["Health"])
		}
	} else {
		attrs, _ := child["attributes"].(nbt.List)
		for _, name := range []string{"jump_strength", "max_health"} {
			if !slices.ContainsFunc(attrs.Items, func(item any) bool {
				attr, _ := item.(map[string]any)
				return attr["id"] == "minecraft:"+name
			}) {
				t.Errorf("newborn missing %s in %v", name, attrs)
			}
		}
	}
	if _, ok := child["Variant"].(int32); lane.babyType == "horse" && !ok {
		t.Fatalf("newborn horse Variant=%v", child["Variant"])
	}
	if _, ok := child["Strength"].(int32); lane.babyType == "llama" && !ok {
		t.Fatalf("newborn llama Strength=%v", child["Strength"])
	}
}

func TestEquineBreedParity(t *testing.T) {
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor("P")}, nil)
	defer targets.cleanup()
	lanes := []breedLane{
		{"horses", "horse", "horse", "golden_carrot", "horse"},
		{"mule", "horse", "donkey", "golden_carrot", "mule"},
		{"llamas", "llama", "llama", "hay_block", "llama"},
		{"camels", "camel", "camel", "cactus", "camel"},
	}
	for _, tc := range []struct{ tag, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		for i, lane := range lanes {
			t.Run(tc.tag+"_"+lane.name, func(t *testing.T) { checkEquineBreed(t, tc.addr, 4.5+float64(i)*20, lane) })
		}
	}
}

func sprintBreedingWorld(t *testing.T, c *conformance.PlayClient, trace func(conformance.Packet)) {
	t.Helper()
	// A sprint is asynchronous. Observe the actual report while capturing
	// spawns and hearts, then check both parents and the specific newborn.
	age := func() int64 {
		t.Helper()
		if err := c.Command("time query gametime"); err != nil {
			t.Fatal(err)
		}
		var tick int64
		if _, err := c.WaitPacket(t.Context(), func(p conformance.Packet) bool {
			trace(p)
			if p.ID != server.IDPlaySystemChatCB {
				return false
			}
			key, args, ok := componentArgs(fmt.Sprintf("%#x:%s", p.ID, p.Data))
			if !ok || key != "commands.time.query.gametime" {
				return false
			}
			if len(args) != 1 {
				t.Fatalf("gametime values %v", args)
			}
			tick, ok = args[0].(int64)
			if !ok {
				t.Fatalf("gametime %v", args[0])
			}
			return true
		}); err != nil {
			t.Fatal(err)
		}
		return tick
	}
	start := age()
	if err := c.Command("tick sprint 200"); err != nil {
		t.Fatal(err)
	}
	started := false
	if _, err := c.WaitPacket(t.Context(), func(p conformance.Packet) bool {
		trace(p)
		if p.ID != server.IDPlaySystemChatCB {
			return false
		}
		started = started || chatKey(p.Data) == "commands.tick.status.sprinting"
		return started && copperSprintReport(fmt.Sprintf("%#x:%s", p.ID, p.Data))
	}); err != nil {
		t.Fatalf("breed sprint (started=%t): %v", started, err)
	}
	if delta := age() - start; delta != 201 {
		t.Fatalf("sprint advanced %d, want 201", delta)
	}

}

func holdBreedFood(t *testing.T, c *conformance.PlayClient, food string) {
	t.Helper()
	if err := c.Command("item replace entity @s weapon.mainhand with minecraft:" + food); err != nil {
		t.Fatal(err)
	}
	if _, err := c.WaitPacket(t.Context(), func(p conformance.Packet) bool {
		stack, _, ok := openBookHeldSlot(t, p, 0)
		return ok && stack.ID == world.ItemIDs[food] && stack.Count == 1
	}); err != nil {
		t.Fatalf("missing held %s: %v", food, err)
	}
}

// Hold the animal still without obstructing the rider. Confirm the absolute
// teleport and check the server's position before issuing any interactions.
func equinePlayer(t *testing.T, addr, name string, x, z float64) *conformance.PlayClient {
	t.Helper()
	c := openChatTestPeer(t, addr, name)
	positionEquinePlayer(t, c, x, z)
	return c
}

func positionEquinePlayer(t *testing.T, c *conformance.PlayClient, x, z float64) []conformance.Packet {
	t.Helper()
	name := c.Username()
	packets := capturePlayCommand(t, c, "tick freeze", server.IDPlaySpawnEntity)
	observe := func(p conformance.Packet) {
		if p.ID == server.IDPlaySpawnEntity {
			packets = append(packets, p)
		}
	}
	if !slices.ContainsFunc(packets, func(p conformance.Packet) bool {
		return p.ID == server.IDPlaySystemChatCB && chatKey(p.Data) == "commands.tick.status.frozen"
	}) {
		t.Fatal("missing tick freeze receipt")
	}
	if err := c.Command(fmt.Sprintf("tp @s %g -60 %g 0 0", x, z)); err != nil {
		t.Fatal(err)
	}
	if _, err := c.WaitPacket(t.Context(), func(p conformance.Packet) bool {
		observe(p)
		if p.ID != server.IDPlaySyncPos {
			return false
		}
		sx, sy, sz, ok := parseSyncPos(p.Data)
		return ok && sx == x && sy == -60 && sz == z
	}); err != nil {
		t.Fatalf("%s teleport: %v", name, err)
	}
	if err := c.Move(x, -60, z, 0, 0, true); err != nil {
		t.Fatal(err)
	}
	requestEntityDataBB(t, c, 1, c.EntityID)
	tag := readEntityDataBB(t, t.Context(), c, 1, observe)
	pos, ok := tag["Pos"].(nbt.List)
	if !ok || pos.Elem != nbt.TagDouble || !slices.Equal(pos.Items, []any{x, float64(-60), z}) {
		t.Fatalf("%s position %v, want %g -60 %g", name, tag["Pos"], x, z)
	}
	return packets
}

func interactEquine(t *testing.T, c *conformance.PlayClient, id int32) {
	t.Helper()
	var b protocol.Buffer
	b.VarInt(id)
	b.VarInt(0) // main hand
	b.Byte(0)   // zero hit vector
	b.Bool(false)
	sendChatWirePacket(t, c, server.IDPlayInteractSB, b.Bytes())
}

// Each feed has its own action receipt. A second click on a full-health
// adult produces no extra hearts. Both baby feeds must advance Age by 200.
func TestCamelFeedParity(t *testing.T) {
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor("P")}, nil)
	defer targets.cleanup()
	for _, tc := range []struct{ tag, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		for _, lane := range []struct {
			name, kind, food string
			x                float64
			nbt              string
			hearts           int
			age              int32
		}{
			{"camel_love", "camel", "cactus", 14.5, "", 1, 0},
			{"husk_heal", "camel_husk", "rabbit_foot", 17.5, ",Health:30f", 0, 0},
			{"baby_ageup", "camel", "cactus", 20.5, ",Age:-2000", 0, -2000},
		} {
			t.Run(tc.tag+"_"+lane.name, func(t *testing.T) {
				waitForNoOnlinePlayers(t, tc.addr)
				c := equinePlayer(t, tc.addr, "P", lane.x, 7.5)
				holdBreedFood(t, c, lane.food)
				if err := c.Command(fmt.Sprintf("summon minecraft:%s %g -60 9.5 {PersistenceRequired:1b%s}", lane.kind, lane.x, lane.nbt)); err != nil {
					t.Fatal(err)
				}
				id := waitEntityAtBB(t, c, lane.kind, lane.x, -60, 9.5)
				checkState := func(tag map[string]any, health float32, age int32) {
					t.Helper()
					ageOK := tag["Age"] == age
					if lane.kind == "camel_husk" {
						// The adult-only husk omits the age fields.
						_, present := tag["Age"]
						ageOK = !present
					}
					if tag["Health"] != health || !ageOK {
						t.Fatalf("%s health=%v age=%v, want health %g, age %d (absent for husks)", lane.kind, tag["Health"], tag["Age"], health, age)
					}
				}
				initialHP := float32(32)
				if lane.kind == "camel_husk" {
					initialHP = 30
				}
				requestEntityDataBB(t, c, 2, id)
				initial := readEntityDataBB(t, t.Context(), c, 2, nil)
				checkState(initial, initialHP, lane.age)
				checkAnimalLove(t, initial, 0, nil)
				var heart protocol.Buffer
				heart.Int(id)
				heart.Byte(18)
				wantAge, wantHearts := lane.age, lane.hearts
				for i := int32(1); i <= 2; i++ {
					interactEquine(t, c, id)
					requestEntityDataBB(t, c, 2+i, id)
					hearts := 0
					tag := readEntityDataBB(t, t.Context(), c, 2+i, func(p conformance.Packet) {
						if p.ID == server.IDPlayEntityEvent && bytes.Equal(p.Data, heart.Bytes()) {
							hearts++
						}
					})
					if hearts != wantHearts {
						t.Errorf("feed %d got %d in-love hearts, want %d", i, hearts, wantHearts)
					}
					wantHearts = 0
					if wantAge < 0 {
						wantAge += 200
					}
					checkState(tag, 32, wantAge)
					if lane.hearts == 1 {
						checkAnimalLove(t, tag, 600, coldMotionUUIDNBT(server.OfflineUUID(c.Username())))
					} else {
						checkAnimalLove(t, tag, 0, nil)
					}
				}
			})
		}
	}
}

// Check the exact, ordered passenger IDs on both clients after each mount.
func TestCamelRideParity(t *testing.T) {
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor("P1", "P2")}, nil)
	defer targets.cleanup()
	for _, tc := range []struct{ tag, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(tc.tag, func(t *testing.T) {
			first := equinePlayer(t, tc.addr, "P1", 16.5, 9.5)
			second := openChatTestPeer(t, tc.addr, "P2")
			// Pairing a rider after the first mount can replay its vehicle's
			// seats. Require both player spawns before creating the camel.
			waitRider := func(viewer, rider *conformance.PlayClient, prior []conformance.Packet) {
				t.Helper()
				paired := func(p conformance.Packet) bool {
					if p.ID != server.IDPlaySpawnEntity {
						return false
					}
					r := protocol.NewPacketReader(p.Data)
					id, a := r.VarInt()
					uuid, b := r.UUID()
					if a != nil || b != nil {
						t.Fatalf("bad spawn %x", p.Data)
					}
					if id == rider.EntityID && uuid != server.OfflineUUID(rider.Username()) {
						t.Fatalf("wrong rider UUID %x for %s", uuid, rider.Username())
					}
					return id == rider.EntityID
				}
				if !slices.ContainsFunc(viewer.InitialPackets(), paired) && !slices.ContainsFunc(prior, paired) {
					if _, err := viewer.WaitPacket(t.Context(), paired); err != nil {
						t.Fatalf("%s missing rider %s: %v", viewer.Username(), rider.Username(), err)
					}
				}
			}
			prior := positionEquinePlayer(t, second, 16.5, 8.5)
			waitRider(second, first, prior)
			waitRider(first, second, nil)
			if err := first.Command("summon minecraft:camel 15.5 -60 9.5 {PersistenceRequired:1b}"); err != nil {
				t.Fatal(err)
			}
			id := waitEntityAtBB(t, first, "camel", 15.5, -60, 9.5)
			if got := waitEntityAtBB(t, second, "camel", 15.5, -60, 9.5); got != id {
				t.Fatalf("different vehicle ids %d and %d", id, got)
			}
			riders := []*conformance.PlayClient{first, second}
			for i, rider := range riders {
				interactEquine(t, rider, id)
				var want protocol.Buffer
				want.VarInt(id)
				want.VarInt(int32(i + 1))
				for _, r := range riders[:i+1] {
					want.VarInt(r.EntityID)
				}
				for _, peer := range riders {
					p, err := peer.WaitPacket(t.Context(), func(p conformance.Packet) bool {
						if p.ID != server.LatestVersion().IDs.PlaySetPassengers {
							return false
						}
						vehicle, err := protocol.NewPacketReader(p.Data).VarInt()
						if err != nil {
							t.Fatal(err)
						}
						return vehicle == id
					})
					if err != nil || !bytes.Equal(p.Data, want.Bytes()) {
						t.Fatalf("%s after %s mounts: got %x, want %x, error %v", peer.Username(), rider.Username(), p.Data, want.Bytes(), err)
					}
				}
			}
		})
	}
}
