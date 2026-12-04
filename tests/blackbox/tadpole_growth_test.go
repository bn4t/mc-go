//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"math"
	"reflect"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestTadpoleGrowthParity(t *testing.T) {
	const observer = "GrowthWatch"
	targets := requireBlackboxFiles(t,
		map[string]string{"gamemode": "survival", "view-distance": "2", "simulation-distance": "2"},
		map[string]string{"ops.json": opsJSONFor(observer)},
		func(s *server.Server) {
			s.GameMode, s.OpsRequired = server.GameModeSurvival, true
			s.ViewDistance, s.SimulationDistance = 2, 2
			s.SetOpLevel(observer, 4)
		})
	defer targets.cleanup()
	tadpole, ok := server.EntityTypeID("tadpole")
	if !ok {
		t.Fatal("missing Tadpole entity type")
	}
	frog, ok := server.EntityTypeID("frog")
	if !ok {
		t.Fatal("missing Frog entity type")
	}
	for _, endpoint := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(endpoint.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			actor := compactSaveOpen(t, ctx, endpoint.addr, 776, observer)
			defer actor.Close()
			d := movingBorderDriver{t: t, ctx: ctx, client: actor}
			movingBorderReply(t, d.command("fill 3 161 5 12 161 12 minecraft:stone"), "commands.fill.success")
			placeNoteUsePlayer(t, ctx, actor, [3]float64{8.5, 162, 11.5})
			movingBorderReply(t, d.command("tick freeze"), "commands.tick.status.frozen")
			movingBorderReply(t, d.command("setblock 5 162 7 minecraft:water[level=0]"), "commands.setblock.success")
			movingBorderReply(t, d.command("setblock 10 162 7 minecraft:water[level=0]"), "commands.setblock.success")
			d.command("fillbiome 4 160 4 11 167 11 minecraft:plains")
			noteUseCondition(t, &d, "if block 5 162 7 minecraft:water[level=0] if block 10 162 7 minecraft:water[level=0] if biome 5 162 7 minecraft:plains if biome 10 162 7 minecraft:plains")

			p := tadpoleGrowthProbe{t: t, ctx: ctx, actor: actor, tadpole: tadpole, frog: frog}
			const initialAge = int32(23998)
			for i, lane := range []struct {
				name string
				x    float64
			}{{"Waterling", 5.5}, {"LockedWaterling", 10.5}} {
				cmd := fmt.Sprintf(
					`summon minecraft:tadpole %g 162 7.5 {UUID:[I;0,0,0,%d],Age:%d,AgeLocked:%db,NoAI:1b,NoGravity:1b,Health:2.0f,CustomName:{text:"%s",color:"gold"},PersistenceRequired:0b}`,
					lane.x, 8901+i, initialAge, i, lane.name)
				notePowerCommand(t, ctx, actor, cmd, "commands.summon.success", "tadpole-growth-summon-"+lane.name, p.observe)
			}
			if p.source[0].eid == 0 || p.source[1].eid == 0 {
				waitNoteUsePacket(t, ctx, actor, "two identified Tadpole spawns", func(packet conformance.Packet) bool {
					p.observe(packet)
					return p.source[0].eid != 0 && p.source[1].eid != 0
				})
			}
			for lane, source := range p.source {
				wantX := [2]float64{5.5, 10.5}[lane]
				if [3]float64{source.x, source.y, source.z} != ([3]float64{wantX, 162, 7.5}) {
					t.Fatalf("lane %d Tadpole spawn pose %.4f/%.4f/%.4f", lane, source.x, source.y, source.z)
				}
				p.checkTadpole(lane, initialAge, "frozen source")
			}
			age := readNotePlaybackAge(t, ctx, actor, p.observe)
			stepColdAllayHeld(t, &d, 1, p.observe)
			p.fence("one-step")
			if read := readNotePlaybackAge(t, ctx, actor, p.observe); read != age+1 {
				t.Fatalf("first phase game age %d, want %d", read, age+1)
			}
			if len(p.events) != 0 {
				t.Fatalf("early conversion at the first step: %v", p.events)
			}
			p.checkTadpole(0, initialAge+1, "one step before threshold")
			p.checkTadpole(1, initialAge, "locked one step")

			stepColdAllayHeld(t, &d, 1, p.observe)
			p.fence("threshold")
			p.checkTadpole(1, initialAge, "locked at threshold frame")
			p.checkFrog("threshold")
			if read := readNotePlaybackAge(t, ctx, actor, p.observe); read != age+2 {
				t.Fatalf("threshold game age %d, want %d", read, age+2)
			}

			stepColdAllayHeld(t, &d, 3, p.observe)
			p.fence("follow-up")
			p.checkTadpole(1, initialAge, "locked after five frames")
			if read := readNotePlaybackAge(t, ctx, actor, p.observe); read != age+5 {
				t.Fatalf("follow-up game age %d, want %d", read, age+5)
			}
			p.checkFrog("follow-up")
			noteUseCondition(t, &d, "unless entity "+server.DashUUID(p.source[0].uuid))
		})
	}
}

type tadpoleGrowthProbe struct {
	t       *testing.T
	ctx     context.Context
	actor   *conformance.PlayClient
	tadpole int32
	frog    int32
	tx      int32
	source  [2]dfSpawn
	frogs   []dfSpawn
	removed [2]int
	events  []string
}

func (p *tadpoleGrowthProbe) observe(packet conformance.Packet) {
	p.t.Helper()
	r := protocol.NewPacketReader(packet.Data)
	switch packet.ID {
	case server.IDPlaySpawnEntity:
		spawn, ok := dfDecodeSpawn(packet.Data)
		if !ok {
			p.t.Fatalf("invalid Add Entity %x", packet.Data)
		}
		if spawn.typ == p.tadpole {
			for i := range p.source {
				var want [16]byte
				binary.BigEndian.PutUint32(want[12:], uint32(8901+i))
				if spawn.uuid == want {
					if p.source[i].eid != 0 {
						p.t.Fatalf("duplicate source Tadpole pairing %+v", spawn)
					}
					p.source[i] = spawn
				}
			}
		}
		if spawn.typ == p.frog && math.Abs(spawn.z-7.5) < 1 && math.Abs(spawn.y-162) < 2 {
			if math.Abs(spawn.x-10.5) < 1 {
				p.t.Errorf("Frog appeared in the locked source's pond: %+v", spawn)
			}
			if math.Abs(spawn.x-5.5) < 1 {
				p.frogs = append(p.frogs, spawn)
				p.events = append(p.events, "Frog spawn")
			}
		}
	case server.IDPlayRemoveEntity:
		count, err := r.VarInt()
		if err != nil || count < 0 || int(count) > r.Remaining() {
			p.t.Fatalf("invalid Remove Entities %x", packet.Data)
		}
		for range count {
			id, err := r.VarInt()
			if err != nil {
				p.t.Fatal(err)
			}
			for lane, source := range p.source {
				if source.eid != 0 && id == source.eid {
					p.removed[lane]++
					p.events = append(p.events, fmt.Sprintf("Tadpole[%d] removal", lane))
				}
			}
		}
		if r.Remaining() != 0 {
			p.t.Fatalf("trailing Remove Entities payload %x", packet.Data)
		}
	case server.LatestVersion().IDs.PlaySound, server.LatestVersion().IDs.PlaySoundEntity:
		p.observeSound(packet)
	}
}

func (p *tadpoleGrowthProbe) observeSound(packet conformance.Packet) {
	p.t.Helper()
	r := protocol.NewPacketReader(packet.Data)
	holder, err := r.VarInt()
	if err != nil || holder < 0 {
		p.t.Fatalf("invalid sound holder %x", packet.Data)
	}
	const growthHolder = 1621 // registered sound event 1620, plus the holder offset
	if holder != 0 && holder != growthHolder {
		return
	}
	if holder == 0 {
		name, err := r.String()
		if err != nil {
			p.t.Fatal(err)
		}
		if name != "minecraft:entity.tadpole.grow_up" {
			return
		}
		p.t.Fatalf("growth sound used an inline holder: %x", packet.Data)
	}
	if packet.ID != server.LatestVersion().IDs.PlaySound {
		p.t.Fatalf("growth sound did not use the positional packet: %x", packet.Data)
	}
	source, err := r.VarInt()
	if err != nil {
		p.t.Fatal(err)
	}
	x, xErr := r.Int()
	y, yErr := r.Int()
	z, zErr := r.Int()
	volume, volErr := r.Float()
	pitch, pitchErr := r.Float()
	_, seedErr := r.Long()
	if xErr != nil || yErr != nil || zErr != nil || volErr != nil || pitchErr != nil || seedErr != nil || r.Remaining() != 0 {
		p.t.Fatalf("invalid grow-up sound body %x", packet.Data)
	}
	if source != 6 || x != 44 || y != 1296 || z != 60 || volume != .15 || pitch != 1 {
		p.t.Fatalf("unexpected grow-up sound source=%d position=(%d,%d,%d)/8 volume=%g pitch=%g", source, x, y, z, volume, pitch)
	}
	p.events = append(p.events, "grow-up sound")
}

func (p *tadpoleGrowthProbe) tag(spawn dfSpawn) map[string]any {
	p.t.Helper()
	p.tx++
	var request protocol.Buffer
	request.VarInt(p.tx)
	request.VarInt(spawn.eid)
	mixedSend(p.t, p.actor, server.IDPlayEntityTagQuerySB, request.Bytes())
	packet := waitNoteUsePacket(p.t, p.ctx, p.actor, fmt.Sprintf("typed state of entity %d", spawn.eid), func(packet conformance.Packet) bool {
		p.observe(packet)
		return packet.ID == server.IDPlayTagQueryCB
	})
	r := bytes.NewReader(packet.Data)
	tx, a := protocol.ReadVarInt(r)
	value, b := nbt.ReadUnnamed(r)
	tag, ok := value.(map[string]any)
	want := coldAllayHeldUUIDWords(spawn.uuid)
	pos, posOK := tag["Pos"].(nbt.List)
	if a != nil || b != nil || tx != p.tx || !ok || r.Len() != 0 ||
		!reflect.DeepEqual(tag["UUID"], want[:]) || !posOK || pos.Elem != nbt.TagDouble || len(pos.Items) != 3 {
		p.t.Fatalf("invalid typed state for entity %d: tx=%d root=%#v", spawn.eid, tx, tag)
	}
	return tag
}

func (p *tadpoleGrowthProbe) checkTadpole(lane int, age int32, label string) {
	p.t.Helper()
	if p.removed[lane] != 0 {
		p.t.Fatalf("%s: source Tadpole %d already removed: %v", label, lane, p.events)
	}
	name := [2]string{"Waterling", "LockedWaterling"}[lane]
	tag := p.tag(p.source[lane])
	wantPos := []any{[2]float64{5.5, 10.5}[lane], float64(162), 7.5}
	if tag["Age"] != age || tag["AgeLocked"] != int8(lane) || tag["NoAI"] != int8(1) || tag["NoGravity"] != int8(1) ||
		tag["PersistenceRequired"] != int8(0) || tag["Health"] != float32(2) ||
		!reflect.DeepEqual(tag["Pos"].(nbt.List).Items, wantPos) ||
		!reflect.DeepEqual(tag["CustomName"], map[string]any{"text": name, "color": "gold"}) {
		p.t.Fatalf("%s: unexpected Tadpole[%d] state %#v", label, lane, tag)
	}
	p.t.Logf("%s Tadpole[%d] Age=%d AgeLocked=%#v Pos=%#v PersistenceRequired=%#v", label, lane, age, tag["AgeLocked"], tag["Pos"], tag["PersistenceRequired"])
}

func (p *tadpoleGrowthProbe) checkFrog(label string) {
	p.t.Helper()
	wantEvents := []string{"grow-up sound", "Frog spawn", "Tadpole[0] removal"}
	if len(p.frogs) != 1 || p.removed != ([2]int{1, 0}) || !slices.Equal(p.events, wantEvents) {
		p.t.Fatalf("%s: frogs=%v source removals=%v events=%v, want %v", label, p.frogs, p.removed, p.events, wantEvents)
	}
	frog := p.frogs[0]
	if frog.eid <= 0 || frog.uuid == ([16]byte{}) || frog.uuid == p.source[0].uuid || frog.uuid == p.source[1].uuid ||
		frog.eid == p.source[0].eid || frog.eid == p.source[1].eid {
		p.t.Fatalf("%s Frog spawn did not have a fresh identity: %+v", label, frog)
	}
	if [3]float64{frog.x, frog.y, frog.z} != ([3]float64{5.5, 162, 7.5}) {
		p.t.Fatalf("%s Frog spawn pose %.4f/%.4f/%.4f", label, frog.x, frog.y, frog.z)
	}
	tag := p.tag(frog)
	if tag["NoAI"] != int8(1) || tag["NoGravity"] != int8(1) ||
		tag["PersistenceRequired"] != int8(1) || tag["variant"] != "minecraft:temperate" || tag["Health"] != float32(10) ||
		!reflect.DeepEqual(tag["Pos"].(nbt.List).Items, []any{5.5, float64(162), 7.5}) ||
		!reflect.DeepEqual(tag["CustomName"], map[string]any{"text": "Waterling", "color": "gold"}) {
		p.t.Fatalf("%s: unexpected Frog state %#v", label, tag)
	}
	if !slices.Equal(p.events, wantEvents) {
		p.t.Fatalf("%s: unexpected follow-on growth traffic %v", label, p.events)
	}
	p.t.Logf("%s Frog id=%d UUID=%s Pos=%#v NoAI=%#v CustomName=%#v PersistenceRequired=%#v variant=%#v Health=%#v NoGravity=%#v",
		label, frog.eid, server.DashUUID(frog.uuid), tag["Pos"], tag["NoAI"], tag["CustomName"], tag["PersistenceRequired"], tag["variant"], tag["Health"], tag["NoGravity"])
}

func (p *tadpoleGrowthProbe) fence(label string) {
	p.t.Helper()
	noteUseFence(p.t, p.ctx, p.actor, "tadpole-growth-"+label, p.observe)
}
