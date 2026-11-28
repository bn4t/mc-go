package blackbox

import (
	"fmt"
	"reflect"
	"testing"
	"time"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// A damage-killed pig remains a corpse for 20 entity ticks. Capture its
// packets throughout frozen-world steps: a reader's wall-clock timestamps
// cannot distinguish fast ticks or buffered packets from a short countdown.
func TestDeathTimeParity(t *testing.T) {
	targets := requireBlackboxFiles(t, nil,
		map[string]string{"ops.json": opsJSONFor("DT")}, nil)
	defer targets.cleanup()

	pigType, ok := server.EntityTypeID("pig")
	if !ok {
		t.Fatal("pig entity type missing")
	}
	for _, leg := range []struct{ name, addr string }{
		{"vanilla", targets.vanilla}, {"mcgo", targets.mcgo},
	} {
		t.Run(leg.name, func(t *testing.T) {
			c, pr, pw := joinPlayBlackbox(t, leg.addr, "DT")
			defer c.Close()
			awaitPlayReadyBlackbox(t, leg.name, c, pr, pw)
			// This countdown probe keeps the observer stationary. Confirm
			// teleports below without generating extra position packets.
			sink := newChatSink(pr, pw)
			p := &scheduledProbeBB{t: t, pw: pw, sink: sink}

			var pig int32
			var uuid [16]byte
			paired := false
			var events []string
			consume := func(lines []string) {
				for _, line := range lines {
					if b, ok := gravityPacketBody(line, server.IDPlaySyncPos); ok {
						id, err := protocol.NewPacketReader(b).VarInt()
						if err != nil {
							t.Fatal(err)
						}
						var ack protocol.Buffer
						ack.VarInt(id)
						if err := pw.WritePacket(server.IDPlayTeleportConfirmSB, ack.Bytes()); err != nil {
							t.Fatal(err)
						}
					}
					if b, ok := gravityPacketBody(line, server.IDPlaySpawnEntity); ok {
						r := protocol.NewPacketReader(b)
						id, e1 := r.VarInt()
						u, e2 := r.UUID()
						typ, e3 := r.VarInt()
						if e1 == nil && e2 == nil && e3 == nil && typ == pigType {
							if pig != 0 {
								t.Fatalf("multiple pig spawns: %d and %d", pig, id)
							}
							pig, uuid = id, u
						}
					}
					// Decode only the initial pairing; later death metadata can
					// contain serializers unrelated to this test.
					if b, ok := gravityPacketBody(line, server.IDPlayEntityMetadata); ok && !paired {
						r := protocol.NewPacketReader(b)
						id, err := r.VarInt()
						if err == nil && pig != 0 && id == pig {
							rest, _ := r.Read(r.Remaining())
							if _, ok := decodeMetaEntries(t, rest)[9]; ok {
								paired = true
							}
						}
					}
					if b, ok := gravityPacketBody(line, server.IDPlayEntityEvent); ok {
						r := protocol.NewPacketReader(b)
						id, e1 := r.Int()
						code, e2 := r.Byte()
						if e1 == nil && e2 == nil && pig != 0 && id == pig && (code == 3 || code == 60) {
							events = append(events, fmt.Sprintf("event%d", code))
						}
					}
					if b, ok := gravityPacketBody(line, server.IDPlayRemoveEntity); ok {
						r := protocol.NewPacketReader(b)
						n, err := r.VarInt()
						if err != nil {
							t.Fatal(err)
						}
						for i := int32(0); i < n; i++ {
							id, err := r.VarInt()
							if err != nil {
								t.Fatal(err)
							}
							if pig != 0 && id == pig {
								events = append(events, "remove")
							}
						}
					}
				}
			}
			command := func(cmd string) []string {
				lines := p.command(cmd)
				consume(lines)
				return lines
			}
			clock := func() int64 {
				for _, line := range command("time query gametime") {
					key, args, ok := componentArgs(line)
					if ok && key == "commands.time.query.gametime" && len(args) > 0 {
						if n, ok := args[0].(int64); ok {
							return n
						}
					}
				}
				t.Fatal("missing game-time receipt")
				return 0
			}
			step := func(n int) {
				before := clock()
				command(fmt.Sprintf("tick step %d", n))
				deadline := time.Now().Add(20 * time.Second)
				for time.Now().Before(deadline) {
					now := clock()
					if now == before+int64(n) {
						return
					}
					if now > before+int64(n) {
						t.Fatalf("step %d advanced %d ticks", n, now-before)
					}
					time.Sleep(10 * time.Millisecond)
				}
				t.Fatalf("step %d did not finish", n)
			}
			controlAge := func(age int) {
				t.Helper()
				deadline := time.Now().Add(10 * time.Second)
				for time.Now().Before(deadline) {
					cmd := fmt.Sprintf(`execute if entity @e[tag=DTControl,nbt={Age:%d}] run say DT_CONTROL_AGE`, age)
					if structureSaidBB(command(cmd), "DT_CONTROL_AGE") {
						return
					}
					time.Sleep(10 * time.Millisecond)
				}
				t.Fatalf("live control did not reach age %d", age)
			}

			command("tick freeze")
			command("gamerule minecraft:spawn_mobs false")
			command(`summon minecraft:sheep 8.5 -60 10.5 {Tags:["DTControl"],Age:-24000,NoAI:1b,NoGravity:1b}`)
			controlAge(-24000)
			// Run a setup tick before the pig exists; the control's age
			// witnesses that an entity tick actually ran.
			step(1)
			controlAge(-23999)
			command(`summon minecraft:pig 10.5 -60 10.5 {Tags:["DTBody"],NoAI:1b,NoGravity:1b}`)
			deadline := time.Now().Add(10 * time.Second)
			for !paired && time.Now().Before(deadline) {
				consume(sink.take())
				time.Sleep(10 * time.Millisecond)
			}
			if pig == 0 || !paired {
				t.Fatalf("missing pig spawn/health pairing: id=%d paired=%v", pig, paired)
			}
			before := clock()
			lines := command("damage @e[type=minecraft:pig,tag=DTBody,limit=1] 999 minecraft:generic")
			damaged := false
			for _, line := range lines {
				if key, _, ok := componentArgs(line); ok && key == "commands.damage.success" {
					damaged = true
				}
			}
			if !damaged {
				t.Fatal("lethal damage command did not succeed")
			}
			deadline = time.Now().Add(10 * time.Second)
			for len(events) == 0 && time.Now().Before(deadline) {
				command("say DT_WAIT_DEATH")
			}
			if !reflect.DeepEqual(events, []string{"event3"}) || clock() != before {
				t.Fatalf("frozen death id=%d events=%v", pig, events)
			}

			step(19)
			// World age can advance before the entity pass completes. The
			// nearby baby's own age is a positive entity-tick receipt.
			controlAge(-23980)
			command("say DT_AFTER_19")
			if now := clock(); now != before+19 || !reflect.DeepEqual(events, []string{"event3"}) {
				t.Fatalf("pig %d after %d ticks events=%v; want death event only", pig, now-before, events)
			}
			t.Logf("pig=%d uuid=%x at tick 19 events=%v", pig, uuid, events)

			step(1)
			controlAge(-23979)
			deadline = time.Now().Add(10 * time.Second)
			for len(events) < 3 && time.Now().Before(deadline) {
				command("say DT_WAIT_RETIREMENT")
			}
			command("say DT_AFTER_20")
			if now := clock(); now != before+20 || !reflect.DeepEqual(events, []string{"event3", "event60", "remove"}) {
				t.Fatalf("pig %d after %d ticks events=%v; want event3, event60, remove", pig, now-before, events)
			}
			t.Logf("pig=%d at tick 20 events=%v", pig, events)
		})
	}
}
