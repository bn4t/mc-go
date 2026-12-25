//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"fmt"
	"reflect"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

type beaconReadBB struct {
	primary, secondary string
	name               any
}

func (q beaconReadBB) fields(level int32) map[string]any {
	m := map[string]any{"Levels": level}
	if q.primary != "" {
		m["primary_effect"] = "minecraft:" + q.primary
	}
	if q.secondary != "" {
		m["secondary_effect"] = "minecraft:" + q.secondary
	}
	if q.name != nil {
		m["CustomName"] = q.name
	}
	return m
}
func checkBeaconTagBB(t *testing.T, r *protocol.PacketReader, want any) {
	t.Helper()
	b, err := r.Read(r.Remaining())
	if err != nil {
		t.Fatal(err)
	}
	br := bytes.NewReader(b)
	got, err := nbt.ReadUnnamed(br)
	if err != nil || br.Len() != 0 || !reflect.DeepEqual(got, want) {
		t.Fatalf("beacon tag %#v trailing %d err %v want %#v", got, br.Len(), err, want)
	}
}
func TestBeaconDataParity(t *testing.T) {
	tg := requireBlackboxFiles(t, map[string]string{"gamemode": "creative", "view-distance": "4", "command-spam-threshold-seconds": "0"}, map[string]string{"ops.json": opsJSONFor("Levels")}, func(s *server.Server) { s.GameMode = server.GameModeCreative; s.ViewDistance = 4 })
	defer tg.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			c := &combatClock{t: t, peer: openChatTestPeer(t, host.addr, "Levels")}
			c.freezeAt(4, 8.5, -60, 5.5, map[[2]int32]bool{{0, 0}: true})
			c.command("gamerule minecraft:spawn_mobs false", "commands.gamerule.set")
			c.waitForEntityTicks([2]int32{0, 0})
			c.command("fill 0 -64 0 15 -61 15 iron_block", "commands.fill.success")
			inputs := []string{
				`Levels:4,primary_effect:"speed",secondary_effect:"regeneration",CustomName:"Lamp"`,
				`Levels:1,primary_effect:"minecraft:haste",secondary_effect:"strength"`,
				`Levels:99,primary_effect:"minecraft:regeneration",secondary_effect:"minecraft:speed"`,
				`Levels:-1,primary_effect:"minecraft:poison",secondary_effect:"minecraft:blindness"`,
				`primary_effect:"minecraft:none",secondary_effect:"minecraft:fire_resistance"`,
				`primary_effect:1,secondary_effect:"haste",Items:[{Slot:0b,id:"minecraft:diamond",count:3}]`,
				`primary_effect:"unknown:speed",secondary_effect:"minecraft:resistance"`,
				`primary_effect:"minecraft:jump_boost",secondary_effect:"minecraft:haste",CustomName:{text:"Steps",bold:true}`,
			}

			steps := map[string]any{"text": "Steps", "bold": int8(1)}
			raw := []beaconReadBB{
				{"speed", "regeneration", "Lamp"}, {"haste", "strength", nil}, {"regeneration", "speed", nil},
				{}, {}, {"", "haste", nil}, {"", "resistance", nil}, {"jump_boost", "haste", steps},
			}
			edited := []beaconReadBB{
				{"haste", "haste", "Sky"}, {"", "resistance", nil}, {"regeneration", "speed", nil},
				{"speed", "regeneration", nil}, {"strength", "", nil}, {"", "haste", nil}, {"speed", "resistance", nil}, {"", "haste", steps},
			}
			// Use the full tag-query response to check counts, names and types.
			// A command receipt keeps both the query and the silence checks ordered.
			c.extra = []int32{server.LatestVersion().IDs.PlayTagQueryCB}
			var serial int32
			check := func(i int, q beaconReadBB, level int32) {
				t.Helper()
				x := int32(4 + i)
				serial++
				got := false
				want := q.fields(level)
				want["components"] = map[string]any{}
				c.observe = func(p conformance.Packet) {
					if p.ID != server.LatestVersion().IDs.PlayTagQueryCB {
						return
					}
					r := protocol.NewPacketReader(p.Data)
					if n, err := r.VarInt(); err != nil || n != serial || got {
						t.Fatalf("query %d unexpected response %x", serial, p.Data)
					}
					checkBeaconTagBB(t, r, want)
					got = true
				}
				var b protocol.Buffer
				b.VarInt(serial)
				b.Position(x, -60, 8)
				sendChatWirePacket(t, c.peer, server.IDPlayBlockEntityTagQuerySB, b.Bytes())
				ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
				response, err := c.peer.WaitPacket(ctx, func(p conformance.Packet) bool {
					return p.ID == server.LatestVersion().IDs.PlayTagQueryCB || p.ID == server.IDPlayDisconnect
				})
				cancel()
				if err != nil || response.ID == server.IDPlayDisconnect {
					t.Fatalf("missing query %d packet %#x err %v", serial, response.ID, err)
				}
				c.observe(response)
				args := c.command(fmt.Sprintf("data get block %d -60 8", x), "commands.data.block.query")
				if !got || len(args) != 4 {
					t.Fatalf("no query %d or block reply %v", serial, args)
				}
				r := snbtReader{s: mobKBComponentTextBB(args[3])}
				m, _ := r.value().(map[string]any)
				if r.truncated || m["Levels"] != float64(level) || m["primary_effect"] != want["primary_effect"] || m["secondary_effect"] != want["secondary_effect"] || m["Items"] != nil || m["keepPacked"] != nil {
					t.Fatalf("data get %d: %v, expected %v", serial, m, want)
				}
			}
			for i, v := range inputs {
				c.command(fmt.Sprintf("setblock %d -60 8 beacon{%s}", 4+i, v), "commands.setblock.success")
				check(i, raw[i], 0)
			}
			c.advance(81)
			for i := range inputs {
				check(i, raw[i], 4)
			}
			for i, v := range []string{
				`{Levels:3,primary_effect:"haste",secondary_effect:"haste",CustomName:"Sky"}`,
				`{primary_effect:"poison",secondary_effect:"resistance"}`,
				`{Levels:3}`, `{primary_effect:"speed",secondary_effect:"regeneration"}`,
				`{primary_effect:"minecraft:strength",secondary_effect:"unknown:haste"}`,
				`{Items:[{Slot:0b,id:"minecraft:diamond",count:4}]}`,
				`{primary_effect:"speed"}`, `{primary_effect:{}}`,
			} {
				c.command(fmt.Sprintf("data merge block %d -60 8 %s", 4+i, v), "commands.data.block.modified")
				check(i, edited[i], 4)
			}
			checkJoiningBeaconsBB(t, host.addr, edited)
		})
	}
}

// Inspect the first copy of this column delivered to a new viewer.
// The packet includes the powers and title without the save envelope.
func checkJoiningBeaconsBB(t *testing.T, addr string, want []beaconReadBB) {
	t.Helper()
	client := openChatTestPeer(t, addr, "BeaconReader")
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	var entries map[[3]int]chunkBEEntry
	observe := func(p conformance.Packet) bool {
		switch p.ID {
		case server.IDPlayChunkData:
			r := protocol.NewPacketReader(p.Data)
			x, a := r.Int()
			z, b := r.Int()
			if a != nil || b != nil {
				t.Fatal("bad chunk header")
			}
			if x != 0 || z != 0 {
				return false
			}
			_, _, be, err := parseChunkBlockEntities(p.Data)
			if err != nil {
				t.Fatal(err)
			}
			entries = be
		case server.IDPlayChunkBatchDone:
			return entries != nil
		}
		return false
	}
	initial := client.InitialPackets()
	for {
		var pkt conformance.Packet
		if len(initial) > 0 {
			pkt = initial[0]
			initial = initial[1:]
		} else {
			p, err := client.ReadPacket(ctx)
			if err != nil {
				t.Fatalf("waiting for beacon column and completed batch: %v", err)
			}
			pkt = p
		}
		if observe(pkt) {
			break
		}
	}
	for i, v := range want {
		e, ok := entries[[3]int{4 + i, -60, 8}]
		if !ok || e.typ != 15 || !reflect.DeepEqual(e.nbt, v.fields(4)) {
			t.Fatalf("beacon %d in joining chunk: %#v, want type 15 %#v", i, e, v.fields(4))
		}
	}
}

func TestBeaconLivePowersParity(t *testing.T) {
	withBeaconPairBB(t, "iron_block", func(p *beaconPairBB) {
		p.a.command("setblock 8 -60 8 air", "commands.setblock.success")
		p.expect("clear", []string{"sound=155"}, []string{"sound=155"})
		lamp := map[string]any{"text": "Light", "bold": int8(1)}
		current := beaconReadBB{"haste", "regeneration", lamp}
		level := int32(0)
		for _, v := range []*beaconViewerBB{p.a, p.b} {
			v.extra = append(v.extra, server.IDPlayBlockEntityData)
			v.observe = func(pkt conformance.Packet) {
				r := protocol.NewPacketReader(pkt.Data)
				switch pkt.ID {
				case server.IDPlayBlockEntityData:
					x, y, z, err := r.Position()
					kind, e := r.VarInt()
					if err != nil || e != nil || x != 8 || y != -60 || z != 8 || kind != 15 {
						v.t.Fatalf("unexpected block entity %x", pkt.Data)
					}
					checkBeaconTagBB(v.t, r, current.fields(level))
					v.events = append(v.events, "beacon")
					return
				case server.IDPlayOpenScreen:
					_, e := r.VarInt()
					_, f := r.VarInt()
					if e != nil || f != nil {
						v.t.Fatal("short screen header")
					}
					checkBeaconTagBB(v.t, r, current.name)
				}
				v.record(pkt)
			}
		}
		p.a.command(`setblock 8 -60 8 beacon{CustomName:{text:"Light",bold:true},Levels:4,primary_effect:"minecraft:haste",secondary_effect:"minecraft:regeneration",Items:[{Slot:0b,id:"minecraft:diamond",count:1}]}`, "commands.setblock.success")
		p.expect("named placement", []string{"beacon"}, []string{"beacon"})
		p.checkBlock(0, "haste", "regeneration")
		// Complete the new column before counting a full refresh cycle.
		p.a.advance(1)
		p.b.age = p.a.age
		p.expect("first scan", nil, nil)
		level = 4
		p.cycle("haste/0/340/15", "regeneration/0/340/15", "sound=154", "sound=153")
		p.openPowers(p.a, 1, 4, 3, 10)
		p.openPowers(p.b, 2, 4, 3, 10)
		p.take()
		p.pay(4)
		edit := func(command string, next beaconReadBB, props ...string) {
			current = next
			p.a.command(command, "commands.data.block.modified")
			events := append([]string{"beacon"}, props...)
			p.expect(command, events, events)
			p.checkBlock(4, current.primary, current.secondary)
		}
		const merge = "data merge block 8 -60 8 "
		edit(merge+`{Levels:3,primary_effect:"strength",secondary_effect:"strength",CustomName:"Glow",Items:[{Slot:0b,id:"minecraft:diamond",count:1}]}`, beaconReadBB{"strength", "strength", "Glow"}, "p1=5", "p2=5")
		edit(merge+`{primary_effect:"invalid",secondary_effect:"minecraft:poison"}`, beaconReadBB{"", "", "Glow"}, "p1=0", "p2=0")
		edit(merge+`{Levels:-1,primary_effect:"minecraft:regeneration",secondary_effect:"minecraft:speed"}`, beaconReadBB{"regeneration", "speed", "Glow"}, "p1=10", "p2=1")
		edit(merge+`{secondary_effect:"resistance"}`, beaconReadBB{"regeneration", "resistance", "Glow"}, "p2=11")
		// The pending payment remains available to its viewer.
		p.choose(4, "speed", "regeneration", "p1=1", "p2=10")
		edit("data remove block 8 -60 8 secondary_effect", beaconReadBB{"speed", "", "Glow"}, "p2=0")
		p.close(p.b)
		p.openPowers(p.b, 3, 4, 1, 0)
	})
}
