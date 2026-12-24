//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// prepareColdMobJoin keeps startup capture active while the receiving
// server admits the saved entity and terrain. The interaction starts frozen.
func prepareColdMobJoin(t *testing.T, ctx context.Context, c *conformance.PlayClient, uuid [4]int32, phase, kind, tag string, pos [3]float64) int32 {
	t.Helper()
	initial := c.InitialPackets()
	if err := checkColdJoinPosition(initial, pos); err != nil {
		t.Fatalf("%s owner position: %v", phase, err)
	}
	typ, ok := server.EntityTypeID(kind)
	if !ok {
		t.Fatal("missing mob wire type")
	}
	type spawnReceipt struct {
		id   int32
		uuid [4]int32
		pos  [3]float64
	}
	var spawns []spawnReceipt
	var id int32
	var pendingColumn, resident bool
	observe := func(p conformance.Packet) {
		r := protocol.NewPacketReader(p.Data)
		switch p.ID {
		case server.IDPlayChunkData:
			x, a := r.Int()
			z, b := r.Int()
			if a != nil || b != nil {
				t.Fatalf("%s malformed Chunk Data coordinates: %v/%v", phase, a, b)
			}
			pendingColumn = pendingColumn || (x == 0 && z == 0)
		case server.IDPlayChunkBatchDone:
			resident = resident || pendingColumn
			pendingColumn = false
		case server.IDPlayForgetChunk:
			key, err := r.Long()
			if err != nil || r.Remaining() != 0 {
				t.Fatalf("%s malformed Forget Chunk %x: %v", phase, p.Data, err)
			}
			if key == 0 {
				resident, pendingColumn = false, false
			}
		case server.IDPlaySpawnEntity:
			gotID, a := r.VarInt()
			gotUUID, b := r.UUID()
			gotType, e := r.VarInt()
			if a != nil || b != nil || e != nil {
				t.Fatalf("%s malformed Add Entity %x", phase, p.Data)
			}
			words := coldAllayHeldUUIDWords(gotUUID)
			if gotType != typ && words == uuid {
				t.Fatalf("%s saved mob UUID %v was spawned with type %d", phase, uuid, gotType)
			}
			if gotType != typ {
				return
			}
			x, a := r.Double()
			y, b := r.Double()
			z, e := r.Double()
			if a != nil || b != nil || e != nil || gotID <= 0 || gotID == c.EntityID {
				t.Fatalf("%s invalid mob Add Entity %x", phase, p.Data)
			}
			spawns = append(spawns, spawnReceipt{gotID, words, [3]float64{x, y, z}})
			if words == uuid {
				id = gotID
			}
		case server.IDPlayRemoveEntity:
			count, err := r.VarInt()
			if err != nil || count < 0 || int(count) > r.Remaining() {
				t.Fatalf("%s malformed Remove Entities %x: %v", phase, p.Data, err)
			}
			for range count {
				removed, err := r.VarInt()
				if err != nil {
					t.Fatalf("%s malformed removed entity in %x: %v", phase, p.Data, err)
				}
				if removed == id {
					id = 0
				}
			}
		}
	}
	for _, p := range initial {
		observe(p)
	}

	// OpenPlay has confirmed the absolute saved teleport and sent
	// Player Loaded. Echo that position while retaining Add Entity and
	// chunk batches, then query the authoritative owner and target.
	if err := c.Move(pos[0], pos[1], pos[2], 180, 0, true); err != nil {
		t.Fatal(err)
	}
	const ownerToken = "cold-mob-owner-ready"
	if err := c.Command(fmt.Sprintf("execute if entity @s[x=%g,y=%g,z=%g,distance=..0.001] run tellraw @s %q", pos[0], pos[1], pos[2], ownerToken)); err != nil {
		t.Fatal(err)
	}
	var ownerReady bool
	noteUseFence(t, ctx, c, "cold-mob-owner-fence", func(p conformance.Packet) {
		observe(p)
		ownerReady = ownerReady || compactSaveLiteralToken(p, ownerToken)
	})
	if !ownerReady {
		t.Fatalf("%s missing live owner pose %v (actor=%d, column=%t, mob spawns=%+v)", phase, pos, c.EntityID, resident, spawns)
	}

	start := readNotePlaybackAge(t, ctx, c, observe)
	age := start
	var count int32
	deadline := time.Now().Add(15 * time.Second)
	for serial := 0; time.Now().Before(deadline) && age-start <= 80; serial++ {
		if err := c.Command(fmt.Sprintf("execute if entity @e[type=minecraft:%s,tag=%s,x=%g,y=%g,z=%g,distance=..4]", kind, tag, pos[0], pos[1], pos[2])); err != nil {
			t.Fatal(err)
		}
		count = -1
		noteUseFence(t, ctx, c, fmt.Sprintf("cold-mob-count-%d", serial), func(p conformance.Packet) {
			observe(p)
			if p.ID != server.IDPlaySystemChatCB {
				return
			}
			key, args, ok := componentArgs(fmt.Sprintf("%#x:%s", p.ID, p.Data))
			if !ok {
				return
			}
			switch {
			case key == "commands.execute.conditional.fail" && len(args) == 0:
				count = 0
			case key == "commands.execute.conditional.pass_count" && len(args) == 1:
				value, ok := unwrapComponentArgument(args[0]).(int32)
				if !ok {
					t.Fatalf("%s malformed mob selector count: %#v", phase, args)
				}
				count = value
			}
		})
		if count < 0 || count > 1 {
			t.Fatalf("%s invalid mob selector count %d (owner=%v, column=%t, expected UUID=%v, spawns=%+v)", phase, count, pos, resident, uuid, spawns)
		}
		age = readNotePlaybackAge(t, ctx, c, observe)
		if resident && count == 1 && id != 0 && age > start {
			break
		}
	}
	if !resident || count != 1 || id == 0 || age <= start {
		t.Fatalf("%s cold mob readiness: owner=%v actor=%d column=%t selector=%d expected UUID=%v tracked id=%d spawns=%+v age %d→%d initial packets=%d",
			phase, pos, c.EntityID, resident, count, uuid, id, spawns, start, age, len(initial))
	}
	t.Logf("%s cold mob ready: owner=%v actor=%d column=(0,0) selector=%d saved UUID=%v id=%d spawns=%+v age %d→%d initial packets=%d",
		phase, pos, c.EntityID, count, uuid, id, spawns, start, age, len(initial))
	previous := id
	notePowerCommand(t, ctx, c, "tick freeze", "commands.tick.status.frozen", "cold-mob-ready-freeze", observe)
	if !resident || id != previous {
		t.Fatalf("%s lost mob or column during freeze (id=%d, previous=%d, column=%t, spawns=%+v)", phase, id, previous, resident, spawns)
	}
	return id
}
