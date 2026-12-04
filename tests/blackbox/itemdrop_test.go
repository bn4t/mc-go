package blackbox

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// TestItemDropMergeParity checks ordinary item merging and powered
// explosion drop pooling after acknowledged terrain and actual world steps.
func TestItemDropMergeParity(t *testing.T) {
	const name = "P"
	targets := requireBlackboxFiles(t, map[string]string{"gamemode": "survival", "view-distance": "4", "simulation-distance": "4"},
		map[string]string{"ops.json": opsJSONFor(name)}, func(s *server.Server) {
			s.ViewDistance, s.SimulationDistance = 4, 4
			s.GameMode, s.OpsRequired = server.GameModeSurvival, true
			s.SetOpLevel(name, 4)
		})
	defer targets.cleanup()

	for _, endpoint := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(endpoint.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			actor := compactSaveOpen(t, ctx, endpoint.addr, 776, name)
			defer actor.Close()
			item, _ := server.EntityTypeID("item")
			creeper, _ := server.EntityTypeID("creeper")
			p := itemMergeProbe{t: t, ctx: ctx, actor: actor, item: item, creeper: creeper,
				live: make(map[int32]itemMergeEntity), resident: make(map[[2]int32]bool)}
			for _, packet := range actor.InitialPackets() {
				p.observe(packet)
			}
			p.command("gamemode creative @s", "commands.gamemode.success.self")
			p.command("kill @e[type=!minecraft:player]", "")
			p.command("time set 6000", "commands.time.set.absolute")
			p.place("merge", [3]float64{129.5, -60, 2.5}, [3]int{130, -59, 0})
			p.command("tick freeze", "commands.tick.status.frozen")

			// Keep both real ItemEntities in contact while their world is
			// stepped. The finite pickup delay still permits item merging.
			mergePos := [3]float64{130.5, -59, .5}
			for _, tag := range []string{"MergeOne", "MergeTwo"} {
				p.command(fmt.Sprintf(
					`summon minecraft:item 130.5 -59 0.5 {Tags:["%s"],Item:{id:"minecraft:dirt",count:1},NoGravity:1b,Motion:[0d,0d,0d],PickupDelay:80s,Age:0s}`, tag),
					"commands.summon.success")
			}
			var inputs []int32
			p.wait("two separately spawned dirt inputs", func(conformance.Packet) bool {
				inputs = nil
				for id, entity := range p.live {
					if entity.kind == item && entity.pos == mergePos {
						inputs = append(inputs, id)
					}
				}
				return len(inputs) == 2
			})
			for _, id := range inputs {
				name, count, age := p.itemState(id)
				if name != "minecraft:dirt" || count != 1 || age != 0 {
					t.Fatalf("initial item %d = %s count=%d Age=%d, want fresh single dirt", id, name, count, age)
				}
			}
			p.step(45)
			var remaining []int32
			for _, id := range inputs {
				if _, alive := p.live[id]; alive {
					remaining = append(remaining, id)
				}
			}
			if len(remaining) != 1 {
				for _, id := range remaining {
					name, count, age := p.itemState(id)
					t.Logf("unmerged input %d: %s count=%d Age=%d", id, name, count, age)
				}
				t.Errorf("merge retained %d of the two input entities after 45 world steps, want one", len(remaining))
			} else if name, count, age := p.itemState(remaining[0]); name != "minecraft:dirt" || count != 2 || age <= 0 {
				t.Errorf("merge survivor %d = %s count=%d Age=%d, want two dirt on a ticked entity", remaining[0], name, count, age)
			} else {
				t.Logf("two dirt entities %v merged into %d with count=%d Age=%d", inputs, remaining[0], count, age)
			}
			if len(remaining) != 0 {
				p.command("kill @e[type=minecraft:item,x=130.5,y=-59,z=0.5,distance=..1]", "")
			}

			p.command("tick unfreeze", "commands.tick.status.running")
			p.place("powered blast", [3]float64{104.5, -60, 7.5}, [3]int{108, -60, 0})
			p.command("tick freeze", "commands.tick.status.frozen")
			p.command(`summon minecraft:creeper 108.5 -60 0.5 {ignited:1b,NoAI:1b,powered:1b}`, "commands.summon.success")
			var blastID int32
			p.wait("paired powered creeper at blast origin", func(conformance.Packet) bool {
				for id, entity := range p.live {
					if entity.kind == creeper && entity.pos == ([3]float64{108.5, -60, .5}) {
						blastID = id
						return true
					}
				}
				return false
			})
			p.step(35)
			if _, alive := p.live[blastID]; alive || p.blasts != 1 {
				t.Fatalf("powered creeper %d alive=%t, explosion packets at its origin=%d", blastID, alive, p.blasts)
			}
			var dirt []int32
			var total int32
			for id, entity := range p.live {
				if entity.kind != item || math.Abs(entity.pos[0]-108.5) > 12 || math.Abs(entity.pos[2]-.5) > 12 {
					continue
				}
				name, count, _ := p.itemState(id)
				if name != "minecraft:dirt" {
					continue
				}
				dirt = append(dirt, count)
				total += count
				if count < 1 || count > 16 {
					t.Errorf("pooled dirt stack count %d is outside [1,16]", count)
				}
			}
			t.Logf("powered blast left %d dirt in %d stacks: %v", total, len(dirt), dirt)
			if len(dirt) < 1 || len(dirt) > 8 || total < 8 || total <= int32(len(dirt)) {
				t.Errorf("powered blast did not establish pooled dirt drops: total=%d stacks=%v", total, dirt)
			}
		})
	}
}

type itemMergeEntity struct {
	kind int32
	pos  [3]float64
}

type itemMergeProbe struct {
	t        *testing.T
	ctx      context.Context
	actor    *conformance.PlayClient
	item     int32
	creeper  int32
	serial   int
	tx       int32
	live     map[int32]itemMergeEntity
	pending  [][2]int32
	resident map[[2]int32]bool
	lastSync [3]float64
	haveSync bool
	center   [2]int32
	blasts   int
}

func (p *itemMergeProbe) observe(packet conformance.Packet) {
	p.t.Helper()
	r := protocol.NewPacketReader(packet.Data)
	switch packet.ID {
	case server.IDPlaySyncPos:
		x, y, z, ok := parseSyncPos(packet.Data)
		if !ok {
			p.t.Fatalf("malformed player Sync Position %x", packet.Data)
		}
		p.lastSync, p.haveSync = [3]float64{x, y, z}, true
	case server.IDPlaySetCenterChunk:
		x, a := r.VarInt()
		z, b := r.VarInt()
		if a != nil || b != nil || r.Remaining() != 0 {
			p.t.Fatalf("malformed chunk center %x", packet.Data)
		}
		p.center = [2]int32{x, z}
	case server.IDPlayForgetChunk:
		packed, err := r.Long()
		if err != nil || r.Remaining() != 0 {
			p.t.Fatalf("malformed forgotten chunk %x", packet.Data)
		}
		delete(p.resident, [2]int32{int32(packed), int32(packed >> 32)})
	case server.IDPlayChunkData:
		x, a := r.Int()
		z, b := r.Int()
		if a != nil || b != nil {
			p.t.Fatalf("malformed chunk coordinates: %v/%v", a, b)
		}
		p.pending = append(p.pending, [2]int32{x, z})
	case server.IDPlayChunkBatchDone:
		count, err := r.VarInt()
		if err != nil || count < 1 || r.Remaining() != 0 {
			p.t.Fatalf("malformed chunk batch %x: %v", packet.Data, err)
		}
		for _, c := range p.pending {
			p.resident[c] = true
		}
		p.pending = p.pending[:0]
	case server.IDPlaySpawnEntity:
		id, a := r.VarInt()
		_, b := r.UUID()
		kind, c := r.VarInt()
		if a != nil || b != nil || c != nil {
			p.t.Fatalf("malformed entity spawn header %x", packet.Data)
		}
		if kind != p.item && kind != p.creeper {
			return
		}
		x, a := r.Double()
		y, b := r.Double()
		z, c := r.Double()
		if a != nil || b != nil || c != nil {
			p.t.Fatalf("malformed entity spawn position %x", packet.Data)
		}
		p.live[id] = itemMergeEntity{kind: kind, pos: [3]float64{x, y, z}}
	case server.IDPlayRemoveEntity:
		n, err := r.VarInt()
		if err != nil || n < 0 || int(n) > r.Remaining() {
			p.t.Fatalf("malformed entity removal %x", packet.Data)
		}
		for range n {
			id, err := r.VarInt()
			if err != nil {
				p.t.Fatal(err)
			}
			delete(p.live, id)
		}
		if r.Remaining() != 0 {
			p.t.Fatalf("trailing entity removal bytes: %x", packet.Data)
		}
	case 0x24: // Explosion
		x, a := r.Double()
		y, b := r.Double()
		z, c := r.Double()
		if a != nil || b != nil || c != nil {
			p.t.Fatalf("malformed explosion position %x", packet.Data)
		}
		if math.Abs(x-108.5) < .01 && math.Abs(y+60) < .01 && math.Abs(z-.5) < .01 {
			p.blasts++
		}
	}
}

func (p *itemMergeProbe) place(phase string, position [3]float64, site [3]int) {
	p.t.Helper()
	p.haveSync = false
	p.command(fmt.Sprintf("tp @s %g %g %g 0 0", position[0], position[1], position[2]), "commands.teleport.success.location.single")
	p.wait(phase+" owner teleport", func(conformance.Packet) bool {
		return p.haveSync && p.lastSync == position
	})
	// PlayClient already confirmed the Sync. Send the matching Move
	// before waiting for vanilla's destination streaming pass.
	if err := p.actor.Move(position[0], position[1], position[2], 0, 0, true); err != nil {
		p.t.Fatal(err)
	}
	col := [2]int32{int32(site[0] >> 4), int32(site[2] >> 4)}
	p.wait(fmt.Sprintf("%s acknowledged destination column %v", phase, col), func(conformance.Packet) bool {
		return p.center == col && p.resident[col]
	})
	p.command(fmt.Sprintf("execute if entity @s[x=%g,y=%g,z=%g,distance=..0.001] if loaded %d %d %d",
		position[0], position[1], position[2], site[0], site[1], site[2]), "commands.execute.conditional.pass")
	p.t.Logf("%s: acknowledged column %v and exact live player position %v", phase, col, position)
}

func (p *itemMergeProbe) wait(label string, match func(conformance.Packet) bool) {
	p.t.Helper()
	if match(conformance.Packet{}) {
		return
	}
	ctx, cancel := context.WithTimeout(p.ctx, 15*time.Second)
	defer cancel()
	if _, err := p.actor.WaitPacket(ctx, func(packet conformance.Packet) bool {
		p.observe(packet)
		return match(packet)
	}); err != nil {
		p.t.Fatalf("%s: %v (Sync=%v present=%t, center=%v, acknowledged=%v, pending=%v)",
			label, err, p.lastSync, p.haveSync, p.center, p.resident, p.pending)
	}
}

func (p *itemMergeProbe) command(command, key string) []any {
	p.t.Helper()
	if err := p.actor.Command(command); err != nil {
		p.t.Fatal(err)
	}
	p.serial++
	ctx, cancel := context.WithTimeout(p.ctx, 15*time.Second)
	defer cancel()
	var args []any
	found := false
	if err := compactSaveFence(ctx, p.actor, fmt.Sprintf("item-merge-%d", p.serial), func(packet conformance.Packet) {
		p.observe(packet)
		if packet.ID == server.IDPlaySystemChatCB {
			if got, value, ok := componentArgs(fmt.Sprintf("%#x:%s", packet.ID, packet.Data)); ok && got == key {
				args, found = value, true
			}
		}
	}); err != nil {
		p.t.Fatalf("%q owner fence: %v", command, err)
	}
	if key != "" && !found {
		p.t.Fatalf("%q had no %s receipt", command, key)
	}
	return args
}

func (p *itemMergeProbe) step(ticks int) {
	p.t.Helper()
	clock := func() int64 {
		args := p.command("time query gametime", "commands.time.query.gametime")
		if len(args) == 1 {
			if age, ok := args[0].(int64); ok {
				return age
			}
		}
		p.t.Fatalf("invalid world age receipt %#v", args)
		return 0
	}
	before := clock()
	p.command(fmt.Sprintf("tick step %d", ticks), "commands.tick.step.success")
	want := before + int64(ticks)
	for {
		age := clock()
		if age == want {
			return
		}
		if age > want {
			p.t.Fatalf("world advanced from %d to %d, want %d", before, age, want)
		}
	}
}

func (p *itemMergeProbe) itemState(id int32) (string, int32, int16) {
	p.t.Helper()
	p.tx++
	var query protocol.Buffer
	query.VarInt(p.tx)
	query.VarInt(id)
	if err := p.actor.SendPacket(server.IDPlayEntityTagQuerySB, query.Bytes()); err != nil {
		p.t.Fatal(err)
	}
	var root map[string]any
	p.wait(fmt.Sprintf("typed item entity %d", id), func(packet conformance.Packet) bool {
		if packet.ID != server.IDPlayTagQueryCB {
			return false
		}
		r := bytes.NewReader(packet.Data)
		tx, a := protocol.ReadVarInt(r)
		value, b := nbt.ReadUnnamed(r)
		var ok bool
		root, ok = value.(map[string]any)
		if a != nil || b != nil || tx != p.tx || !ok || r.Len() != 0 {
			p.t.Fatalf("invalid entity tag query %d: transaction=%d value=%T errors=%v/%v", id, tx, value, a, b)
		}
		return true
	})
	stack, _ := root["Item"].(map[string]any)
	name, nameOK := stack["id"].(string)
	count, countOK := stack["count"].(int32)
	if stack["count"] == nil {
		count, countOK = 1, true
	}
	age, ageOK := root["Age"].(int16)
	if !nameOK || !strings.HasPrefix(name, "minecraft:") || !countOK || count < 1 || !ageOK {
		p.t.Fatalf("malformed live item %d: Item=%#v Age=%#v", id, root["Item"], root["Age"])
	}
	return name, count, age
}
