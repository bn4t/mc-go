package blackbox

import (
	"fmt"
	"reflect"
	"testing"
	"time"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

type corpseTrackEvent struct {
	kind string
	id   int32
	typ  int32
	uuid [16]byte
}

type corpseTrackClient struct {
	t      *testing.T
	p      *scheduledProbeBB
	name   string
	events []corpseTrackEvent
	syncs  int
}

func (c *corpseTrackClient) take(lines []string) {
	c.t.Helper()
	for _, line := range lines {
		if _, ok := gravityPacketBody(line, server.IDPlaySyncPos); ok {
			c.syncs++
		}
		if b, ok := gravityPacketBody(line, server.IDPlaySpawnEntity); ok {
			r := protocol.NewPacketReader(b)
			id, e1 := r.VarInt()
			uuid, e2 := r.UUID()
			typ, e3 := r.VarInt()
			if e1 != nil || e2 != nil || e3 != nil {
				c.t.Fatalf("bad spawn packet: %v %v %v", e1, e2, e3)
			}
			c.events = append(c.events, corpseTrackEvent{kind: "spawn", id: id, typ: typ, uuid: uuid})
		}
		if b, ok := gravityPacketBody(line, server.IDPlayEntityEvent); ok {
			r := protocol.NewPacketReader(b)
			id, e1 := r.Int()
			code, e2 := r.Byte()
			if e1 != nil || e2 != nil {
				c.t.Fatalf("bad event packet: %v %v", e1, e2)
			}
			if code == 3 || code == 60 {
				c.events = append(c.events, corpseTrackEvent{kind: fmt.Sprintf("event%d", code), id: id})
			}
		}
		if b, ok := gravityPacketBody(line, server.IDPlayRemoveEntity); ok {
			r := protocol.NewPacketReader(b)
			n, err := r.VarInt()
			if err != nil {
				c.t.Fatal(err)
			}
			for i := int32(0); i < n; i++ {
				id, err := r.VarInt()
				if err != nil {
					c.t.Fatal(err)
				}
				c.events = append(c.events, corpseTrackEvent{kind: "remove", id: id})
			}
		}
	}
}

func (c *corpseTrackClient) command(cmd string) []string {
	c.t.Helper()
	sendCommand(c.t, c.p.pw, cmd)
	c.p.serial++
	// /say reaches both observers. A marker shared by both clients can
	// accidentally acknowledge an older command from the other observer.
	marker := fmt.Sprintf("CORPSE_%s_END_%d", c.name, c.p.serial)
	sendCommand(c.t, c.p.pw, "say "+marker)
	lines := waitForExactSayBB(c.t, c.p.sink, marker, 10*time.Second)
	c.take(lines)
	return lines
}

func (c *corpseTrackClient) trace(id int32) []string {
	var out []string
	for _, event := range c.events {
		if event.id == id {
			out = append(out, event.kind)
		}
	}
	return out
}

func (c *corpseTrackClient) spawn(typ int32) (corpseTrackEvent, bool) {
	for _, event := range c.events {
		if event.kind == "spawn" && event.typ == typ {
			return event, true
		}
	}
	return corpseTrackEvent{}, false
}

func (c *corpseTrackClient) waitTrace(id int32, kind string, count int) bool {
	c.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		c.take(c.p.sink.take())
		n := 0
		for _, k := range c.trace(id) {
			if k == kind {
				n++
			}
		}
		if n >= count {
			return true
		}
		time.Sleep(20 * time.Millisecond)
	}
	// Prove the packet owner is still responsive even when the event is
	// absent. Do not mistake a stalled connection for an absent pairing.
	c.command("say CORPSE_WAIT_DONE")
	seen := 0
	for _, k := range c.trace(id) {
		if k == kind {
			seen++
		}
	}
	if seen >= count {
		return true
	}
	return false
}

func (c *corpseTrackClient) awaitTrace(id int32, kind string, count int) {
	c.t.Helper()
	if !c.waitTrace(id, kind, count) {
		c.t.Fatalf("id %d: no %s occurrence %d in %v", id, kind, count, c.trace(id))
	}
}

func (c *corpseTrackClient) expectTrace(label string, id int32, want ...string) {
	c.t.Helper()
	got := c.trace(id)
	if !reflect.DeepEqual(got, want) {
		c.t.Errorf("%s id=%d: got %v, want %v", label, id, got, want)
	}
}

func (c *corpseTrackClient) checkSpawns(pig, sheep corpseTrackEvent) {
	c.t.Helper()
	for _, event := range c.events {
		if event.kind != "spawn" {
			continue
		}
		for _, want := range []corpseTrackEvent{pig, sheep} {
			if (event.id == want.id || event.typ == want.typ) && (event.id != want.id || event.typ != want.typ || event.uuid != want.uuid) {
				c.t.Errorf("spawn changed entity identity: got %+v, want %+v", event, want)
			}
		}
	}
}

func (c *corpseTrackClient) move(x, z float64) {
	c.t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		var b protocol.Buffer
		b.Double(x)
		b.Double(-60)
		b.Double(z)
		b.Byte(1)
		if err := c.p.pw.WritePacket(server.IDPlayMovePosSB, b.Bytes()); err != nil {
			c.t.Fatal(err)
		}
		if err := c.p.pw.WritePacket(server.IDPlayClientTickEndSB, nil); err != nil {
			c.t.Fatal(err)
		}
		marker := "CORPSE_" + c.name + "_MOVED"
		probe := fmt.Sprintf(`execute if entity @s[nbt={Pos:[%gd,-60d,%gd]}] run say %s`, x, z, marker)
		if structureSaidBB(c.command(probe), marker) {
			c.t.Logf("accepted observer position x=%g z=%g", x, z)
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	c.t.Fatal("observer movement not applied")
}

// A position receipt can precede delivery of the destination chunk. Vanilla
// may then need another actual player movement to re-evaluate pairings.
// Keep the living control as the positive witness, and retain every packet.
func (c *corpseTrackClient) awaitNearbyPair(id int32, count int) {
	c.t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for attempt := 0; time.Now().Before(deadline); attempt++ {
		c.take(c.p.sink.take())
		seen := 0
		for _, kind := range c.trace(id) {
			if kind == "spawn" {
				seen++
			}
		}
		if seen >= count {
			return
		}
		x := 8.7
		if attempt%2 != 0 {
			x = 8.6
		}
		c.move(x, 8.5)
		time.Sleep(100 * time.Millisecond)
	}
	c.t.Fatalf("id %d did not re-pair after accepted nearby movements: %v; %s", id, c.trace(id), c.p.sink.health())
}

// Corpses remain pairable until actual retirement. Keep another live entity
// in the same chunk as an independent pairing and entity-tick witness.
func TestCorpseTrackingParity(t *testing.T) {
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor("CorpseKeep", "CorpseView")}, nil)
	defer targets.cleanup()
	pigType, _ := server.EntityTypeID("pig")
	sheepType, _ := server.EntityTypeID("sheep")
	for _, leg := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mcgo", targets.mcgo}} {
		t.Run(leg.name, func(t *testing.T) {
			c, pr, pw := joinPlayBlackbox(t, leg.addr, "CorpseKeep")
			defer c.Close()
			awaitPlayReadyBlackbox(t, leg.name, c, pr, pw)
			sink := newChatSinkResolvedTP(pr, pw)
			a := &corpseTrackClient{t: t, name: "KEEP", p: &scheduledProbeBB{t: t, pw: pw, sink: sink}}
			clock := func() int64 {
				for _, line := range a.command("time query gametime") {
					if key, args, ok := componentArgs(line); ok && key == "commands.time.query.gametime" && len(args) > 0 {
						if n, ok := args[0].(int64); ok {
							return n
						}
					}
				}
				t.Fatal("missing game time")
				return 0
			}
			step := func(n int) {
				before := clock()
				a.command(fmt.Sprintf("tick step %d", n))
				deadline := time.Now().Add(20 * time.Second)
				for time.Now().Before(deadline) {
					now := clock()
					if now == before+int64(n) {
						return
					}
					if now > before+int64(n) {
						t.Fatalf("step %d advanced %d", n, now-before)
					}
					time.Sleep(10 * time.Millisecond)
				}
				t.Fatal("tick step did not finish")
			}
			controlAge := func(age int) {
				deadline := time.Now().Add(15 * time.Second)
				for time.Now().Before(deadline) {
					cmd := fmt.Sprintf(`execute if entity @e[tag=CorpseControl,nbt={Age:%d}] run say CORPSE_AGE`, age)
					if structureSaidBB(a.command(cmd), "CORPSE_AGE") {
						return
					}
					time.Sleep(10 * time.Millisecond)
				}
				t.Fatalf("control never reached age %d", age)
			}
			a.command("tick freeze")
			a.command("gamerule minecraft:spawn_mobs false")
			// Fix the new observer's spawn in the arena chunk. A random
			// spawn in a neighboring chunk can leave that chunk pending
			// even though the observer is geometrically near the bodies.
			a.command("gamerule minecraft:respawn_radius 0")
			a.command("setworldspawn 8 -60 8")
			a.command("gamemode creative @s")
			a.command("tp @s 8.5 -60 8.5")
			a.move(8.6, 8.5)
			a.command(`summon minecraft:sheep 8.5 -60 10.5 {Tags:["CorpseControl"],Age:-24000,NoAI:1b,NoGravity:1b}`)
			controlAge(-24000)
			a.command(`summon minecraft:pig 10.5 -60 10.5 {Tags:["CorpseBody"],NoAI:1b,NoGravity:1b}`)
			deadline := time.Now().Add(15 * time.Second)
			var pig, sheep corpseTrackEvent
			var pigOK, sheepOK bool
			for time.Now().Before(deadline) {
				pig, pigOK = a.spawn(pigType)
				sheep, sheepOK = a.spawn(sheepType)
				if pigOK && sheepOK {
					break
				}
				a.command("say CORPSE_PAIR")
			}
			if !pigOK || !sheepOK || pig.id == sheep.id {
				t.Fatalf("missing control/pig pairing: %+v %+v", pig, sheep)
			}
			t.Logf("pig id=%d uuid=%x; living sheep id=%d uuid=%x", pig.id, pig.uuid, sheep.id, sheep.uuid)
			before := clock()
			damaged := false
			for _, line := range a.command("damage @e[type=minecraft:pig,tag=CorpseBody,limit=1] 999 minecraft:generic") {
				if key, _, ok := componentArgs(line); ok && key == "commands.damage.success" {
					damaged = true
				}
			}
			if !damaged {
				t.Fatal("lethal damage failed")
			}
			a.awaitTrace(pig.id, "event3", 1)
			if clock() != before {
				t.Fatal("death advanced frozen time")
			}
			a.move(8.7, 8.5)
			a.command("say CORPSE_MOVED_RECEIPT")
			t.Logf("anchor after nearby move at +0: pig=%v sheep=%v", a.trace(pig.id), a.trace(sheep.id))
			a.expectTrace("nearby movement", pig.id, "spawn", "event3")
			a.expectTrace("live nearby control", sheep.id, "spawn")
			priorSyncs := a.syncs

			vconn, vr, vw := joinPlayBlackbox(t, leg.addr, "CorpseView")
			defer vconn.Close()
			vsink := newChatSinkResolvedTP(vr, vw)
			v := &corpseTrackClient{t: t, name: "VIEW", p: &scheduledProbeBB{t: t, pw: vw, sink: vsink}}
			if !structureSaidBB(v.command(`execute if entity @s[x=8.5,y=-60,z=8.5,distance=..3] run say CORPSE_NEAR`), "CORPSE_NEAR") {
				t.Fatal("joining observer is not in the arena chunk")
			}
			v.awaitTrace(sheep.id, "spawn", 1)
			// A new observer can pair an existing corpse. Capture from the
			// start of play so the join burst cannot lose its spawn packet.
			v.waitTrace(pig.id, "spawn", 1)
			v.command("say CORPSE_JOIN_BARRIER")
			t.Logf("joining observer at +0: pig=%v sheep=%v", v.trace(pig.id), v.trace(sheep.id))
			v.expectTrace("fresh corpse pairing", pig.id, "spawn")
			v.expectTrace("fresh live control pairing", sheep.id, "spawn")
			// With the harness's 8-chunk view, this is over 128 blocks
			// from both bodies. The live control witnesses both unpairing
			// and actual re-pairing after the return.
			v.command("tp @s 140.5 -60 8.5")
			v.move(140.6, 8.5)
			v.awaitTrace(sheep.id, "remove", 1)
			if len(v.trace(pig.id)) > 0 {
				v.waitTrace(pig.id, "remove", 1)
			}
			t.Logf("far observer at +0: pig=%v sheep=%v", v.trace(pig.id), v.trace(sheep.id))
			v.expectTrace("corpse out of range", pig.id, "spawn", "remove")
			v.expectTrace("live control out of range", sheep.id, "spawn", "remove")
			v.command("tp @s 8.5 -60 8.5")
			v.move(8.6, 8.5)
			v.awaitNearbyPair(sheep.id, 2)
			v.waitTrace(pig.id, "spawn", 2)
			v.command("say CORPSE_RETURN_BARRIER")
			t.Logf("returned observer at +0: pig=%v sheep=%v", v.trace(pig.id), v.trace(sheep.id))
			v.expectTrace("corpse re-entry", pig.id, "spawn", "remove", "spawn")
			v.expectTrace("live control re-entry", sheep.id, "spawn", "remove", "spawn")
			if clock() != before {
				t.Fatal("observers advanced frozen time")
			}
			step(19)
			controlAge(-23981)
			a.command("say CORPSE_AFTER19")
			v.command("say CORPSE_AFTER19")
			t.Logf("at +19 anchor pig=%v viewer pig=%v", a.trace(pig.id), v.trace(pig.id))
			a.expectTrace("anchor at tick 19", pig.id, "spawn", "event3")
			v.expectTrace("viewer at tick 19", pig.id, "spawn", "remove", "spawn")
			step(1)
			controlAge(-23980)
			deadline = time.Now().Add(10 * time.Second)
			for time.Now().Before(deadline) {
				a.command("say CORPSE_END_A")
				v.command("say CORPSE_END_V")
				if reflect.DeepEqual(a.trace(pig.id), []string{"spawn", "event3", "event60", "remove"}) &&
					reflect.DeepEqual(v.trace(pig.id), []string{"spawn", "remove", "spawn", "event60", "remove"}) {
					break
				}
			}
			t.Logf("at +20 anchor pig=%v viewer pig=%v sheep=%v", a.trace(pig.id), v.trace(pig.id), v.trace(sheep.id))
			a.expectTrace("anchor retirement", pig.id, "spawn", "event3", "event60", "remove")
			v.expectTrace("viewer retirement", pig.id, "spawn", "remove", "spawn", "event60", "remove")
			v.command("tp @s 140.5 -60 8.5")
			v.move(140.6, 8.5)
			v.awaitTrace(sheep.id, "remove", 2)
			v.command("tp @s 8.5 -60 8.5")
			v.move(8.6, 8.5)
			v.awaitNearbyPair(sheep.id, 3)
			a.command("say CORPSE_POST_A")
			v.command("say CORPSE_POST_V")
			t.Logf("after retirement and revisit anchor pig=%v viewer pig=%v sheep=%v", a.trace(pig.id), v.trace(pig.id), v.trace(sheep.id))
			a.expectTrace("anchor after retirement", pig.id, "spawn", "event3", "event60", "remove")
			v.expectTrace("removed corpse cannot re-pair", pig.id, "spawn", "remove", "spawn", "event60", "remove")
			v.expectTrace("living control after revisit", sheep.id, "spawn", "remove", "spawn", "remove", "spawn")
			a.checkSpawns(pig, sheep)
			v.checkSpawns(pig, sheep)
			if clock() != before+20 || a.syncs != priorSyncs {
				t.Fatalf("unexpected world time or anchor teleport after move: dt=%d syncs=%d->%d", clock()-before, priorSyncs, a.syncs)
			}
		})
	}
}
