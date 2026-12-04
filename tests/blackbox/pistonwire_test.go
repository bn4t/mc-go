package blackbox

import (
	"bytes"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

// TestPistonWireParity checks Block Event payloads, the absence of
// transient moving blocks and moving-piston block entity data, the
// settled block updates, and the tracked zombie's push.
func TestPistonWireParity(t *testing.T) {
	targets := requireBlackboxFiles(t, nil, map[string]string{
		"ops.json": opsJSONFor("PistWire"),
	}, nil)
	defer targets.cleanup()

	for _, tc := range []struct{ tag, addr string }{
		{"vanilla", targets.vanilla},
		{"mc-go", targets.mcgo},
	} {
		t.Run(tc.tag, func(t *testing.T) {
			c, pr, pw := joinPlayBlackboxView(t, tc.addr, "PistWire", 2)
			defer c.Close()
			_ = c.SetReadDeadline(time.Now().Add(45 * time.Second))
			drainToJoinBlackbox(t, tc.tag, pr)
			probe := pistonWireProbe{t: t, conn: c, reader: pr, writer: pw, zombie: -1}

			sendCommand(t, pw, "gamemode creative @s")
			sendCommand(t, pw, "tp @s 92.5 -60 35.5 0 0")
			probe.wait("target teleport", func(p protocol.Packet) bool {
				if p.ID != server.IDPlaySyncPos {
					return false
				}
				x, y, z, ok := parseSyncPos(p.Data)
				return ok && [3]float64{x, y, z} == [3]float64{92.5, -60, 35.5}
			})
			if err := sendMovePosRot(pw, 92.5, -60, 35.5); err != nil {
				t.Fatal(err)
			}
			probe.waitReady()
			probe.require("if entity @s[gamemode=creative,x=92.5,y=-60,z=35.5,distance=..0.001] if loaded 90 -60 40")

			// Both pistons and their carried stone share the acknowledged
			// column. Keep the organic push case, with a distinct tracked
			// zombie centered above the plain piston's starting stone.
			for _, cmd := range []string{
				"setblock 90 -60 40 minecraft:piston[facing=up]",
				"setblock 90 -59 40 minecraft:stone",
				"setblock 93 -60 40 minecraft:sticky_piston[facing=up]",
				"setblock 93 -59 40 minecraft:stone",
				`summon minecraft:zombie 90.5 -58.0 40.5 {NoAI:1b,Tags:["PistonWirePush"]}`,
			} {
				sendCommand(t, pw, cmd)
			}
			probe.require("if block 90 -60 40 minecraft:piston[facing=up,extended=false] if block 90 -59 40 minecraft:stone" +
				" if block 93 -60 40 minecraft:sticky_piston[facing=up,extended=false] if block 93 -59 40 minecraft:stone" +
				" if entity @e[type=minecraft:zombie,tag=PistonWirePush,x=90.5,y=-58.0,z=40.5,distance=..0.001]")
			if probe.zombie < 0 {
				probe.wait("swept zombie's Add Entity", func(protocol.Packet) bool { return probe.zombie >= 0 })
			}
			probe.ticks(4)
			assertChange(t, tc.tag, probe.events, 90, -60, 40, "piston")
			assertChange(t, tc.tag, probe.events, 93, -60, 40, "sticky_piston")

			ext := probe.move("plain extension", "setblock 89 -60 40 minecraft:redstone_torch", [3]int32{90, -60, 40},
				"if block 90 -60 40 minecraft:piston[facing=up,extended=true] if block 90 -59 40 minecraft:piston_head if block 90 -58 40 minecraft:stone")
			assertBlockEvent(t, tc.tag, ext, 90, -60, 40, 0, 1, 138)
			assertChange(t, tc.tag, ext, 90, -60, 40, "piston")
			assertNoMovingPiston(t, tc.tag, ext)
			assertChange(t, tc.tag, ext, 90, -58, 40, "stone")
			assertChange(t, tc.tag, ext, 90, -59, 40, "piston_head")
			assertEntityPush(t, tc.tag, ext, probe.zombie)

			extB := probe.move("sticky extension", "setblock 94 -60 40 minecraft:redstone_block", [3]int32{93, -60, 40},
				"if block 93 -60 40 minecraft:sticky_piston[facing=up,extended=true] if block 93 -59 40 minecraft:piston_head if block 93 -58 40 minecraft:stone")
			assertBlockEvent(t, tc.tag, extB, 93, -60, 40, 0, 1, 128)
			assertChange(t, tc.tag, extB, 93, -60, 40, "sticky_piston")
			assertNoMovingPiston(t, tc.tag, extB)
			assertChange(t, tc.tag, extB, 93, -59, 40, "piston_head")
			assertChange(t, tc.tag, extB, 93, -58, 40, "stone")

			ret := probe.move("sticky retraction", "setblock 94 -60 40 minecraft:air", [3]int32{93, -60, 40},
				"if block 93 -60 40 minecraft:sticky_piston[facing=up,extended=false] if block 93 -59 40 minecraft:stone if block 93 -58 40 minecraft:air")
			assertBlockEvent(t, tc.tag, ret, 93, -60, 40, 1, 1, 128)
			assertChange(t, tc.tag, ret, 93, -60, 40, "sticky_piston")
			assertNoMovingPiston(t, tc.tag, ret)
			assertChange(t, tc.tag, ret, 93, -58, 40, "air")
			assertChange(t, tc.tag, ret, 93, -59, 40, "stone")
		})
	}
}

type pistonWireProbe struct {
	t              *testing.T
	conn           net.Conn
	reader         *protocol.Reader
	writer         *protocol.Writer
	events         []wireEvent
	center         [2]int32
	batchHasTarget bool
	resident       bool
	zombie         int32
	serial         int
}

func (w *pistonWireProbe) wait(label string, done func(protocol.Packet) bool) {
	w.t.Helper()
	_ = w.conn.SetReadDeadline(time.Now().Add(30 * time.Second))
	defer w.conn.SetReadDeadline(time.Time{})
	for {
		p, err := w.reader.ReadPacket()
		if err != nil {
			w.t.Fatalf("waiting for %s: %v (cache center=%v target loaded=%v)", label, err, w.center, w.resident)
		}
		w.observe(p)
		if done(p) {
			return
		}
	}
}

func (w *pistonWireProbe) waitReady() {
	w.t.Helper()
	target := [2]int32{5, 2}
	if w.center != target || !w.resident {
		w.wait("target chunk and its batch completion", func(protocol.Packet) bool {
			return w.center == target && w.resident
		})
	}
	w.t.Logf("arena column %v received in an acknowledged chunk batch", target)
}

func (w *pistonWireProbe) observe(p protocol.Packet) {
	w.t.Helper()
	target := [2]int32{5, 2}
	r := protocol.NewPacketReader(p.Data)
	var err error
	switch p.ID {
	case server.IDPlayKeepAliveCB:
		err = w.writer.WritePacket(server.IDPlayKeepAliveSB, p.Data)
	case server.IDPlaySyncPos:
		var id int32
		id, err = r.VarInt()
		if err == nil {
			var ack protocol.Buffer
			ack.VarInt(id)
			err = w.writer.WritePacket(server.IDPlayTeleportConfirmSB, ack.Bytes())
		}
	case server.IDPlaySetCenterChunk:
		x, xErr := r.VarInt()
		z, zErr := r.VarInt()
		if xErr != nil || zErr != nil || r.Remaining() != 0 {
			w.t.Fatalf("malformed chunk cache center: %x", p.Data)
		}
		w.center = [2]int32{x, z}
	case server.IDPlayChunkData:
		x, xErr := r.Int()
		z, zErr := r.Int()
		if xErr != nil || zErr != nil {
			w.t.Fatalf("malformed chunk coordinates: %v/%v", xErr, zErr)
		}
		w.batchHasTarget = w.batchHasTarget || [2]int32{x, z} == target
	case server.IDPlayChunkBatchDone:
		count, countErr := r.VarInt()
		if countErr != nil || count <= 0 || r.Remaining() != 0 {
			w.t.Fatalf("malformed chunk batch completion: %x", p.Data)
		}
		err = ackChunkBatch(w.writer)
		if w.batchHasTarget {
			w.resident, w.batchHasTarget = true, false
		}
	case server.IDPlayForgetChunk:
		key, keyErr := r.Long()
		if keyErr != nil || r.Remaining() != 0 {
			w.t.Fatalf("malformed forgotten chunk: %x", p.Data)
		}
		if [2]int32{int32(key), int32(key >> 32)} == target {
			w.resident, w.batchHasTarget = false, false
		}
	case server.IDPlaySpawnEntity:
		id, idErr := r.VarInt()
		_, uuidErr := r.UUID()
		kind, kindErr := r.VarInt()
		x, xErr := r.Double()
		y, yErr := r.Double()
		z, zErr := r.Double()
		zombie, _ := server.EntityTypeID("zombie")
		if idErr == nil && uuidErr == nil && kindErr == nil && xErr == nil && yErr == nil && zErr == nil &&
			kind == zombie && [3]float64{x, y, z} == [3]float64{90.5, -58, 40.5} {
			w.zombie = id
		}
	default:
		w.events = decodePistonWire(w.t, w.events, p)
	}
	if err != nil {
		w.t.Fatalf("processing Play packet %#x: %v", p.ID, err)
	}
}

func (w *pistonWireProbe) require(condition string) {
	w.t.Helper()
	w.serial++
	marker := fmt.Sprintf("PISTONWIRE%d", w.serial)
	end := marker + "END"
	sendCommand(w.t, w.writer, "execute "+condition+" run say "+marker)
	sendCommand(w.t, w.writer, "say "+end)
	confirmed := false
	w.wait(condition, func(p protocol.Packet) bool {
		if p.ID != 0x21 { // disguised chat carries /say
			return false
		}
		line := []string{fmt.Sprintf("%#x:%s", p.ID, p.Data)}
		confirmed = confirmed || structureSaidBB(line, marker)
		return structureSaidBB(line, end)
	})
	if !confirmed {
		w.t.Fatalf("missing exact live condition: %s", condition)
	}
}

func (w *pistonWireProbe) age() int64 {
	w.t.Helper()
	sendCommand(w.t, w.writer, "time query gametime")
	var age int64
	w.wait("world age", func(p protocol.Packet) bool {
		if p.ID != server.IDPlaySystemChatCB {
			return false
		}
		key, args, ok := componentArgs(fmt.Sprintf("%#x:%s", p.ID, p.Data))
		if !ok || key != "commands.time.query.gametime" {
			return false
		}
		if len(args) != 1 {
			w.t.Fatalf("world age receipt arguments: %#v", args)
		}
		age, ok = args[0].(int64)
		if !ok {
			w.t.Fatalf("world age receipt value: %#v", args[0])
		}
		return true
	})
	return age
}

func (w *pistonWireProbe) ticks(count int64) {
	w.t.Helper()
	before := w.age()
	deadline := time.Now().Add(25 * time.Second)
	for time.Now().Before(deadline) {
		if w.age() >= before+count {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	w.t.Fatalf("world did not advance %d ticks from %d", count, before)
}

func (w *pistonWireProbe) move(label, command string, pos [3]int32, settled string) []wireEvent {
	w.t.Helper()
	if !w.resident {
		w.t.Fatalf("%s: target chunk was forgotten", label)
	}
	mark := len(w.events)
	sendCommand(w.t, w.writer, command)
	w.wait(label+" Block Event", func(p protocol.Packet) bool {
		if p.ID != server.LatestVersion().IDs.PlayBlockEvent {
			return false
		}
		x, y, z, err := protocol.NewPacketReader(p.Data).Position()
		return err == nil && [3]int32{x, y, z} == pos
	})
	// A piston animation needs subsequent simulation ticks. A longer
	// observed window also covers the swept entity's tracker pass.
	w.ticks(8)
	w.require(settled)
	if !w.resident {
		w.t.Fatalf("%s: lost the target chunk while capturing the action", label)
	}
	w.t.Logf("%s: received Block Event and observed settle at %v", label, pos)
	return w.events[mark:]
}

// wireEvent is one decoded world-write a move emitted: a block state
// change, a block event, a piston BE payload, a level event, or an
// entity move.
type wireEvent struct {
	kind string // "block", "bevent", "be", "level", "move", "syncpos"
	pos  [3]int32
	name string
	b0   int32 // block_event param / BE type
	b1   int32 // block_event facing / level_event data
	ext  bool
	src  bool
	dy   float64 // move_entity_pos delta (packed) or syncpos absolute y
	eid  int32
}

// decodePistonWire folds both block update carriers with the existing event,
// moving-block entity data and movement assertions.
func decodePistonWire(t *testing.T, out []wireEvent, p protocol.Packet) []wireEvent {
	t.Helper()
	switch p.ID {
	case server.LatestVersion().IDs.PlayBlockEvent:
		r := protocol.NewPacketReader(p.Data)
		x, y, z, e1 := r.Position()
		b0, e2 := r.Byte()
		b1, e3 := r.Byte()
		blk, e4 := r.VarInt()
		if e1 == nil && e2 == nil && e3 == nil && e4 == nil && r.Remaining() == 0 {
			out = append(out, wireEvent{kind: "bevent",
				pos: [3]int32{x, y, z}, b0: int32(b0), b1: int32(b1), eid: blk})
		}
	case server.IDPlayBlockUpdateCB:
		r := protocol.NewPacketReader(p.Data)
		x, y, z, e1 := r.Position()
		st, e2 := r.VarInt()
		if e1 == nil && e2 == nil {
			out = append(out, wireEvent{kind: "block", pos: [3]int32{x, y, z},
				name: wireStateName(st)})
		}
	case server.LatestVersion().IDs.PlaySectionBlocksUpdate:
		for _, ch := range decodeSectionBlocksUpdate(t, p.Data) {
			out = append(out, wireEvent{kind: "block", pos: ch.pos,
				name: wireStateName(ch.state)})
		}
	case server.IDPlayBlockEntityData:
		r := protocol.NewPacketReader(p.Data)
		x, y, z, e1 := r.Position()
		beType, e2 := r.VarInt()
		if e1 != nil || e2 != nil || beType != 11 {
			break
		}
		rest := p.Data[len(p.Data)-r.Remaining():]
		root, err := nbt.ReadUnnamed(bytes.NewReader(rest))
		if err != nil {
			break
		}
		if m, ok := root.(map[string]any); ok {
			out = append(out, wirePistonBE([3]int32{x, y, z}, beType, m))
		}
	case server.IDPlayLevelEvent:
		r := protocol.NewPacketReader(p.Data)
		ev, _ := r.Int()
		x, y, z, _ := r.Position()
		data, _ := r.Int()
		out = append(out, wireEvent{kind: "level", pos: [3]int32{x, y, z},
			b0: ev, b1: data})
	case server.IDPlayEntityUpdatePos, 0x36: // move_entity_pos / pos_rot
		r := protocol.NewPacketReader(p.Data)
		eid, _ := r.VarInt()
		_, _ = r.Short() // dx
		dy, _ := r.Short()
		_, _ = r.Short() // dz
		out = append(out, wireEvent{kind: "move", eid: eid, dy: float64(dy)})
	case server.IDPlayEntityTeleportCB: // entity_position_sync
		r := protocol.NewPacketReader(p.Data)
		eid, _ := r.VarInt()
		_, _ = r.Double()
		y, _ := r.Double()
		_, _ = r.Double()
		out = append(out, wireEvent{kind: "syncpos", eid: eid, dy: y})
	}
	return out
}

// wireStateName resolves a block-state palette index to its short
// name for readable assertions.
func wireStateName(st int32) string {
	name, ok := world.StateOwner(world.Block(st))
	if !ok {
		return "?"
	}
	return strings.TrimPrefix(name, "minecraft:")
}

// wirePistonBE decodes a moving-piston Block Entity Data payload into
// a wireEvent: the carried state's name, facing, extending, source.
func wirePistonBE(pos [3]int32, beType int32, m map[string]any) wireEvent {
	ev := wireEvent{kind: "be", pos: pos, b0: beType}
	if bs, ok := m["blockState"].(map[string]any); ok {
		if nm, ok := bs["Name"].(string); ok {
			ev.name = strings.TrimPrefix(nm, "minecraft:")
		}
	}
	if f, ok := wireNbtNum(m["facing"]); ok {
		ev.b1 = int32(f)
	}
	if v, ok := wireNbtNum(m["extending"]); ok {
		ev.ext = v != 0
	}
	if v, ok := wireNbtNum(m["source"]); ok {
		ev.src = v != 0
	}
	return ev
}

func wireNbtNum(v any) (int64, bool) {
	switch n := v.(type) {
	case int8:
		return int64(n), true
	case int16:
		return int64(n), true
	case int32:
		return int64(n), true
	case int64:
		return n, true
	case float32:
		return int64(n), true
	case float64:
		return int64(n), true
	}
	return 0, false
}

// assertBlockEvent requires exactly one block_event packet at pos
// with the given params and block registry id (piston=138, sticky=128).
func assertBlockEvent(t *testing.T, tag string, evs []wireEvent, x, y, z, b0, b1, regID int32) {
	t.Helper()
	var hits int
	for _, e := range evs {
		if e.kind == "bevent" && e.pos == [3]int32{x, y, z} {
			hits++
			if e.b0 != b0 || e.b1 != b1 || e.eid != regID {
				t.Fatalf("%s: block_event@%v params b0=%d b1=%d reg=%d, want b0=%d b1=%d reg=%d",
					tag, e.pos, e.b0, e.b1, e.eid, b0, b1, regID)
			}
		}
	}
	if hits != 1 {
		t.Fatalf("%s: %d block_event packets at (%d,%d,%d), want 1; events: %v",
			tag, hits, x, y, z, evs)
	}
}

// assertChange requires at least one block change to name at pos.
func assertChange(t *testing.T, tag string, evs []wireEvent, x, y, z int32, name string) {
	t.Helper()
	for _, e := range evs {
		if e.kind == "block" && e.pos == [3]int32{x, y, z} && e.name == name {
			return
		}
	}
	t.Fatalf("%s: no block change to %s at (%d,%d,%d); events: %v", tag, name, x, y, z, evs)
}

// assertNoMovingPiston requires the moving_piston intermediates to
// stay off the wire entirely: no block change to moving_piston and
// no beType-11 block_entity_data anywhere in the window.
func assertNoMovingPiston(t *testing.T, tag string, evs []wireEvent) {
	t.Helper()
	for _, e := range evs {
		if e.kind == "block" && e.name == "moving_piston" {
			t.Fatalf("%s: moving_piston block write at %v on wire; events: %v", tag, e.pos, evs)
		}
		if e.kind == "be" {
			t.Fatalf("%s: moving-piston BE data at %v on wire; events: %v", tag, e.pos, evs)
		}
	}
}

// assertEntityPush requires the swept zombie to have been moved up
// one block: the per-tick pushes ride relative move_entity_pos
// packets (packed 1/4096 units — 4096 = one block), so their dy sums
// to ~4096.
func assertEntityPush(t *testing.T, tag string, evs []wireEvent, entityID int32) {
	t.Helper()
	var sum float64
	for _, e := range evs {
		if e.eid != entityID {
			continue
		}
		if e.kind == "move" && e.dy > 0 {
			sum += e.dy
		}
		if e.kind == "syncpos" && e.dy > -57.6 && e.dy < -56.4 {
			return // absolute y≈-57 after the +1 push
		}
	}
	if sum < 4000 || sum > 4400 {
		t.Fatalf("%s: entity push dy sum %.0f (want ~4096 = +1 block); events: %v", tag, sum, evs)
	}
}
