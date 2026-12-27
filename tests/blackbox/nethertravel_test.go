package blackbox

// TestNetherTravelParity does the fast_travel loop: portal in at the
// overworld origin, then tp 1000 nether-blocks away inside a second
// portal — the return trip lands ~8000 overworld blocks out, past
// nether/fast_travel's 7000-block distance check.

import (
	"math"
	"strconv"
	"testing"
	"time"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// A portal hop can finish long after its nominal charge when the
// destination is still generating. Keep one uninterrupted packet
// stream through both dimension changes and through each clock query.
type fastTravelTrace struct {
	flush                         *advFlush
	dim                           string
	pos                           [3]float64
	known                         [3]bool
	loading                       bool
	teleports, changes, setBlocks int
	pending, ready                map[[2]int32]bool
	tick, cooldown                int64
}

func newFastTravelTrace() *fastTravelTrace {
	return &fastTravelTrace{
		flush:   &advFlush{defs: map[string][]byte{}, prog: map[string]map[string]bool{}, removed: map[string]bool{}},
		pending: make(map[[2]int32]bool), ready: make(map[[2]int32]bool),
		dim: "minecraft:overworld", tick: -1, cooldown: -1,
	}
}

func (f *fastTravelTrace) observe(t *testing.T, p protocol.Packet) {
	t.Helper()
	r := protocol.NewPacketReader(p.Data)
	switch p.ID {
	case server.IDPlayUpdateAdvance:
		decodeUpdateAdv(t, p.Data, f.flush)
	case server.IDPlayRespawn:
		f.dim = decodeRespawnBlackbox(t, "fast travel", p.Data).dim
		f.changes++
		f.loading = true
		f.known = [3]bool{}
		clear(f.pending)
		clear(f.ready)
	case server.IDPlaySyncPos:
		_, pos, known, ok := resolveSinkTeleport(p.Data, f.pos, f.known)
		if !ok || known != [3]bool{true, true, true} {
			t.Fatalf("fast travel sync %x", p.Data)
		}
		f.pos, f.known = pos, known
		f.teleports++
	case server.IDPlayChunkData:
		x, a := r.Int()
		z, b := r.Int()
		if a != nil || b != nil {
			t.Fatal("invalid travel column")
		}
		key := [2]int32{x, z}
		f.pending[key] = true
		delete(f.ready, key)
	case server.IDPlayChunkBatchDone:
		for key := range f.pending {
			f.ready[key] = true
		}
		clear(f.pending)
	case server.IDPlayForgetChunk:
		z, a := r.Int()
		x, b := r.Int()
		if a != nil || b != nil || r.Remaining() != 0 {
			t.Fatal("invalid travel unload")
		}
		key := [2]int32{x, z}
		delete(f.pending, key)
		delete(f.ready, key)
	case server.IDPlaySystemChatCB:
		key, args, _ := componentArgs(":" + string(p.Data))
		switch key {
		case "commands.time.query.gametime":
			if len(args) != 1 {
				t.Fatal("bad travel clock reply")
			}
			tick, ok := args[0].(int64)
			if !ok || tick < 0 {
				t.Fatalf("travel clock %v", args)
			}
			f.tick = tick
			return
		case "commands.data.entity.query":
			if len(args) != 2 {
				t.Fatal("bad cooldown reply")
			}
			value, err := strconv.ParseInt(playerRotationTextBB(args[1]), 10, 32)
			if err != nil || value < 0 {
				t.Fatalf("portal cooldown %v", args)
			}
			f.cooldown = value
			return
		case "commands.setblock.success":
			f.setBlocks++
		}
		// Preserve chat outcomes for every original command. The two
		// new diagnostic queries above may run a different number of times.
		f.flush.chats = append(f.flush.chats, chatKey(p.Data))
	}
}

func (f *fastTravelTrace) arrived() bool {
	if f.loading || f.known != [3]bool{true, true, true} {
		return false
	}
	x, z := int32(math.Floor(f.pos[0]))>>4, int32(math.Floor(f.pos[2]))>>4
	return f.ready[[2]int32{x, z}]
}

func TestFastTravelTrace(t *testing.T) {
	f := newFastTravelTrace()
	observe := func(id int32, p *protocol.Buffer) { f.observe(t, protocol.Packet{ID: id, Data: p.Bytes()}) }
	var pos, column, end, respawn, forget protocol.Buffer
	pos.VarInt(4)
	pos.Double(-.25)
	pos.Double(64)
	pos.Double(32.5)
	for range 3 {
		pos.Double(0)
	}
	pos.Float(0)
	pos.Float(0)
	pos.Int(0)
	column.Int(-1)
	column.Int(2)
	end.VarInt(1)
	observe(server.IDPlaySyncPos, &pos)
	observe(server.IDPlayChunkData, &column)
	if f.arrived() {
		t.Fatal("arrival before batch end")
	}
	observe(server.IDPlayChunkBatchDone, &end)
	if !f.arrived() {
		t.Fatal("no arrival with negative column")
	}
	respawn.VarInt(1)
	respawn.String("minecraft:the_nether")
	respawn.Long(0)
	respawn.Byte(0)
	respawn.Byte(0)
	respawn.Bool(false)
	respawn.Bool(false)
	respawn.Bool(false)
	respawn.VarInt(300)
	respawn.VarInt(32)
	respawn.Byte(3)
	observe(server.IDPlayRespawn, &respawn)
	if !f.loading || f.arrived() || f.changes != 1 || f.dim != "minecraft:the_nether" {
		t.Fatal("dimension boundary ignored")
	}
	observe(server.IDPlaySyncPos, &pos)
	f.loading = false
	if f.arrived() {
		t.Fatal("used an old dimension column")
	}
	observe(server.IDPlayChunkData, &column)
	observe(server.IDPlayChunkBatchDone, &end)
	if !f.arrived() {
		t.Fatal("missing new dimension column")
	}
	forget.Int(2)
	forget.Int(-1)
	observe(server.IDPlayForgetChunk, &forget)
	if f.arrived() {
		t.Fatal("accepted forgotten column")
	}
}

func TestNetherTravelParity(t *testing.T) {
	targets := requireBlackboxFiles(t, nil, map[string]string{
		"ops.json": opsJSONFor("Trav"),
	}, func(s *server.Server) {
		s.GameMode = server.GameModeCreative
	})
	defer targets.cleanup()

	run := func(name, addr string) *advFlush {
		f := newFastTravelTrace()
		c, pr, pw := joinPlayBlackbox(t, addr, "Trav")
		defer c.Close()
		observePlayReadyBB(t, name, c, pr, pw, func(p protocol.Packet) { f.observe(t, p) })
		send := func(id int32, body []byte) {
			t.Helper()
			if err := pw.WritePacket(id, body); err != nil {
				t.Fatal(err)
			}
		}
		wait := func(label string, ok func() bool) {
			t.Helper()
			deadline := time.Now().Add(60 * time.Second)
			if err := c.SetDeadline(deadline); err != nil {
				t.Fatal(err)
			}
			for !ok() {
				p, err := pr.ReadPacket()
				if err != nil || time.Now().After(deadline) {
					t.Fatalf("%s %s in %s pos %v hops %d installed %d time %d cooldown %d chats %v err %v", name, label, f.dim, f.pos, f.changes, f.setBlocks, f.tick, f.cooldown, f.flush.chats, err)
				}
				f.observe(t, p)
				switch p.ID {
				case server.IDPlayKeepAliveCB:
					send(server.IDPlayKeepAliveSB, p.Data)
				case server.IDPlayChunkBatchDone:
					if err := ackChunkBatch(pw); err != nil {
						t.Fatal(err)
					}
				case server.IDPlaySyncPos:
					id, err := protocol.NewPacketReader(p.Data).VarInt()
					if err != nil {
						t.Fatal(err)
					}
					var ack, move protocol.Buffer
					ack.VarInt(id)
					send(server.IDPlayTeleportConfirmSB, ack.Bytes())
					for _, v := range f.pos {
						move.Double(v)
					}
					move.Byte(0)
					send(server.IDPlayMovePosSB, move.Bytes())
					if f.loading {
						send(server.IDPlayPlayerLoadedSB, nil)
						f.loading = false
					}
				case server.IDPlayDisconnect:
					t.Fatalf("%s disconnected during %s: %x", name, label, p.Data)
				}
			}
			if err := c.SetDeadline(time.Time{}); err != nil {
				t.Fatal(err)
			}
		}
		clock := func() int64 {
			f.tick = -1
			sendCommand(t, pw, "time query gametime")
			wait("clock", func() bool { return f.tick >= 0 })
			return f.tick
		}
		advance := func(ticks int64) {
			t.Helper()
			target := clock() + ticks
			until := time.Now().Add(60 * time.Second)
			for time.Now().Before(until) {
				time.Sleep(time.Duration(min(target-f.tick, 20)) * 50 * time.Millisecond)
				if clock() >= target {
					return
				}
			}
			t.Fatalf("%s clock stopped at %d before %d", name, f.tick, target)
		}
		cooldown := func() int64 {
			f.cooldown = -1
			sendCommand(t, pw, "data get entity @s PortalCooldown")
			wait("portal cooldown", func() bool { return f.cooldown >= 0 })
			return f.cooldown
		}
		portal := func(command string) {
			t.Helper()
			count := f.setBlocks
			sendCommand(t, pw, command)
			wait(command, func() bool { return f.setBlocks > count })
		}
		tp := func(command string, want [3]float64) {
			t.Helper()
			count := f.teleports
			sendCommand(t, pw, command)
			wait(command, func() bool { return f.teleports > count && f.pos == want && f.arrived() })
		}
		hop := func(command, world string) {
			t.Helper()
			changes := f.changes
			sendCommand(t, pw, command)
			wait(command, func() bool { return f.changes > changes && f.arrived() })
			if f.changes != changes+1 || f.dim != world {
				t.Fatalf("%s %s reached %s in %d hops", name, command, f.dim, f.changes-changes)
			}
			t.Logf("%s arrived in %s at %v after %d teleports", name, world, f.pos, f.teleports)
		}
		wait("overworld origin", func() bool { return f.ready[[2]int32{0, 0}] })
		advance(24)
		sendCommand(t, pw, "gamemode survival @s")
		portal("setblock 4 -60 2 minecraft:nether_portal")
		hop("tp @s 4 -60 2 0 0", "minecraft:the_nether")
		initial := cooldown()
		if initial == 0 {
			t.Fatalf("%s no portal cooldown on arrival", name)
		}
		tp("tp @s 4 60 4 0 0", [3]float64{4.5, 60, 4.5})
		tp("tp @s 1000 60 4 0 0", [3]float64{1000.5, 60, 4.5})
		advance(40)
		portal("setblock 1004 60 2 minecraft:nether_portal")
		advance(280)
		if left := cooldown(); left != 0 {
			t.Fatalf("%s portal cooldown still %d after 320 ticks, began at %d", name, left, initial)
		}
		t.Logf("%s portal cooldown %d to zero", name, initial)
		hop("tp @s 1004 60 2 0 0", "minecraft:overworld")
		advance(40)
		return f.flush
	}

	want := run("vanilla", targets.vanilla)
	got := run("mc-go", targets.mcgo)
	// explore_nether's per-biome criteria are location triggers: which
	// nether biome the exit portal lands in is vanilla-terrain
	// dependent, not behavior mc-go models — compare without it.
	delete(want.prog, "minecraft:nether/explore_nether")
	delete(got.prog, "minecraft:nether/explore_nether")
	if !want.prog["minecraft:nether/fast_travel"]["travelled"] {
		t.Fatalf("vanilla: fast_travel/travelled not obtained: %v", want.prog["minecraft:nether/fast_travel"])
	}
	if diffs := diffAdvFlush(want, got); len(diffs) > 0 {
		t.Fatalf("nether_travel parity: %d diffs\n%s", len(diffs), joinLines(diffs))
	}
}
