//go:build blackbox

package blackbox

import (
	"fmt"
	"net"
	"path/filepath"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

// A saved throw with just one step of delay left exposes any entity tick
// that runs before a column is admitted, including during startup.
func TestColdMobPickupParity(t *testing.T) {
	jar := blackboxJar(t)
	const actor = "ColdPickup"
	props := map[string]string{"gamemode": "survival", "difficulty": "normal", "view-distance": "3", "simulation-distance": "3", "command-spam-threshold-seconds": "0"}
	files := map[string]string{"ops.json": opsJSONFor(actor)}
	source := t.TempDir()
	port, ok := freePort()
	if !ok {
		t.Fatal("no source port")
	}
	addr, say, wait := vanillaConsole(t, jar, port, props, files, source)
	p := openChatTestPeer(t, addr, actor)
	c := &combatClock{t: t, peer: p}
	c.freezeAt(3, 8.5, -60, 14.5, map[[2]int32]bool{{0, 0}: true})
	c.command("gamerule minecraft:spawn_mobs false", "commands.gamerule.set")
	pig, _ := server.EntityTypeID("piglin")
	item, _ := server.EntityTypeID("item")
	decode := func(t *testing.T, packet conformance.Packet) (fwSpawn, [16]byte) {
		t.Helper()
		a, ok := fwDecodeSpawn(fwPkt{id: packet.ID, data: packet.Data})
		r := protocol.NewPacketReader(packet.Data)
		_, e1 := r.VarInt()
		u, e2 := r.UUID()
		if !ok || a.eid <= 0 || e1 != nil || e2 != nil || u == [16]byte{} || a.x != 8.5 || a.y != -60 || a.z != 8.5 || a.typ != pig && a.typ != item {
			t.Fatalf("unexpected pairing %x", packet.Data)
		}
		return a, u
	}
	original := map[int32][16]byte{}
	c.observe = func(packet conformance.Packet) {
		if packet.ID == server.IDPlaySpawnEntity {
			a, u := decode(t, packet)
			original[a.typ] = u
		}
	}
	c.command("summon piglin 8.5 -60 8.5 {NoAI:1b,IsImmuneToZombification:1b,PersistenceRequired:1b,CanPickUpLoot:1b}", "commands.summon.success")
	u := coldAllayHeldUUIDWords(server.OfflineUUID(actor))
	c.command(fmt.Sprintf("summon item 8.5 -60 8.5 {Age:39s,PickupDelay:1s,Thrower:[I;%d,%d,%d,%d],Item:{id:\"minecraft:gold_ingot\",count:1}}", u[0], u[1], u[2], u[3]), "commands.summon.success")
	c.command("save-all flush", "commands.save.success")
	deadline := time.Now().Add(12 * time.Second)
	for len(original) != 2 {
		if time.Now().After(deadline) || c.now() != c.age {
			t.Fatalf("paired %v before save", original)
		}
	}
	say("stop")
	if code := wait(); code != 0 {
		t.Fatalf("source stop %d", code)
	}
	for _, host := range []string{"vanilla", "mc-go"} {
		t.Run(host, func(t *testing.T) {
			dir := t.TempDir()
			root := filepath.Join(dir, "world")
			copyTree(t, filepath.Join(source, "world"), root)
			play, rcon := rconIPv4FixturePorts(t)
			var addr string
			if host == "vanilla" {
				settings := dedicatedConsoleProperties(rcon, false)
				for k, v := range props {
					settings[k] = v
				}
				var say func(string)
				var wait func() int
				addr, say, wait = vanillaConsole(t, jar, play, settings, files, dir)
				defer func() {
					say("stop")
					if code := wait(); code != 0 {
						t.Errorf("vanilla stop %d", code)
					}
				}()
			} else {
				addr = startMcGoCfg(t, play, func(s *server.Server) {
					s.WorldDir = root
					s.GameMode = server.GameModeSurvival
					s.ViewDistance, s.SimulationDistance = 3, 3
					s.RconAddr = fmt.Sprintf("127.0.0.1:%d", rcon)
					s.RconPassword = rconIPv4FixturePassword
					s.SetOpLevel(actor, 4)
				})
			}
			control := dedicatedConsoleRCON(t, rcon)
			start := coldPickupGameTime(t, control)
			deadline := time.Now().Add(15 * time.Second)
			for coldPickupGameTime(t, control) < start+5 {
				if time.Now().After(deadline) {
					t.Fatal("empty server did not tick")
				}
			}
			checkRCONIPv4Reply(t, control, 41, "tick freeze", "The game is frozen")
			age := coldPickupGameTime(t, control)
			for _, kind := range []string{"item", "piglin"} {
				checkRCONIPv4Reply(t, control, 42, "data get entity @e[type="+kind+",limit=1]", "No entity was found")
			}
			peer := openChatTestPeer(t, addr, actor)
			c := &combatClock{t: t, peer: peer, age: age, extra: []int32{server.IDPlayUpdateAdvance, server.IDPlaySyncPos, server.IDPlayChunkData, server.IDPlayChunkBatchDone}}
			f := &advFlush{defs: map[string][]byte{}, prog: map[string]map[string]bool{}, removed: map[string]bool{}}
			ids := map[int32]int32{}
			var take, gone, equip int64
			var position, seen, batch bool
			c.observe = func(packet conformance.Packet) {
				r := protocol.NewPacketReader(packet.Data)
				step := c.age - age
				switch packet.ID {
				case server.IDPlaySyncPos:
					position = true
				case server.IDPlayChunkData:
					x, a := r.Int()
					z, b := r.Int()
					if a != nil || b != nil {
						t.Fatal("bad column header")
					}
					seen = seen || x == 0 && z == 0
				case server.IDPlayChunkBatchDone:
					batch = seen
				case server.IDPlaySpawnEntity:
					a, u := decode(t, packet)
					if step != 0 || original[a.typ] != u || ids[a.typ] != 0 {
						t.Fatalf("duplicate or changed pairing on step %d: %v %x", step, a, u)
					}
					ids[a.typ] = a.eid
				case server.IDPlayUpdateAdvance:
					decodeUpdateAdv(t, packet.Data, f)
				case server.IDPlayTakeItem:
					i, a := r.VarInt()
					m, b := r.VarInt()
					n, d := r.VarInt()
					if a != nil || b != nil || d != nil || i != ids[item] || m != ids[pig] || n != 1 || r.Remaining() != 0 || take != 0 || step != 2 {
						t.Fatalf("take %x at %d", packet.Data, step)
					}
					take = step
				case server.IDPlayRemoveEntity:
					n, a := r.VarInt()
					i, b := r.VarInt()
					if a != nil || b != nil || n != 1 || i != ids[item] || r.Remaining() != 0 || gone != 0 || step != 2 {
						t.Fatalf("removal %x at %d", packet.Data, step)
					}
					gone = step
				case server.IDPlaySetEquipment:
					m, a := r.VarInt()
					slot, b := r.Byte()
					stack, d := readSlotBB(r)
					gold, _ := world.ItemID("gold_ingot")
					if a != nil || b != nil || d != nil || m != ids[pig] || slot != 1 || stack != (server.ItemStack{ID: gold, Count: 1}) || r.Remaining() != 0 || equip != 0 || step != 3 {
						t.Fatalf("equipment %x at %d", packet.Data, step)
					}
					equip = step
				}
			}
			for _, packet := range peer.InitialPackets() {
				c.observe(packet)
			}
			if err := peer.SendPacket(server.IDPlayClientInfoSB, clientInformationBody(3)); err != nil {
				t.Fatal(err)
			}
			position = false
			c.command("tp @s 8.5 -60 14.5 0 0", "commands.teleport.success.location.single")
			deadline = time.Now().Add(15 * time.Second)
			for !position {
				if time.Now().After(deadline) || c.now() != age {
					t.Fatal("missing teleport at frozen age")
				}
			}
			if err := peer.Move(8.5, -60, 14.5, 0, 0, true); err != nil {
				t.Fatal(err)
			}
			if err := peer.SendPacket(server.IDPlayClientTickEndSB, nil); err != nil {
				t.Fatal(err)
			}
			deadline = time.Now().Add(15 * time.Second)
			for len(ids) != 2 || !batch {
				if time.Now().After(deadline) || c.now() != age {
					t.Fatalf("missing saved entities %v at %d", ids, age)
				}
			}
			achieved := func() bool { return f.prog["minecraft:nether/distract_piglin"]["distract_piglin"] }
			for step := 0; step <= 1; step++ {
				if step == 1 {
					c.advance(1)
				}
				args := c.command("data get entity @e[type=item,limit=1]", "commands.data.entity.query")
				if len(args) != 2 {
					t.Fatal("missing saved item")
				}
				r := snbtReader{s: mobKBComponentTextBB(args[1])}
				data, _ := r.value().(map[string]any)
				stack, _ := data["Item"].(map[string]any)
				if r.truncated || data["Age"] != float64(39+step) || data["PickupDelay"] != float64(1-step) || stack["id"] != "minecraft:gold_ingot" || stack["count"] != float64(1) || achieved() {
					t.Fatalf("bad pending item on step %d: %v", step, data)
				}
			}
			c.advance(1)
			deadline = time.Now().Add(10 * time.Second)
			for take == 0 || gone == 0 || !achieved() {
				if time.Now().After(deadline) || c.now() != age+2 {
					t.Fatalf("take %d gone %d award %t", take, gone, achieved())
				}
			}
			c.advance(1)
			deadline = time.Now().Add(10 * time.Second)
			for equip == 0 {
				if time.Now().After(deadline) || c.now() != age+3 {
					t.Fatal("no offhand receipt on step three")
				}
			}
			t.Logf("unoccupied ticks %d, saved pair %v, take %d, removal %d, award %t, equip %d", age-start, ids, take, gone, achieved(), equip)
		})
	}
}

func coldPickupGameTime(t *testing.T, control net.Conn) int64 {
	t.Helper()
	rconSend(t, control, 40, 2, "time query gametime")
	id, kind, body := rconPkt(t, control)
	var age int64
	if n, err := fmt.Sscanf(body, "The game time is %d tick(s)", &age); id != 40 || kind != 0 || n != 1 || err != nil || body != fmt.Sprintf("The game time is %d tick(s)", age) {
		t.Fatalf("RCON game time %d/%d %q: %v", id, kind, body, err)
	}
	return age
}
