package blackbox

import (
	"context"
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

type rocketTrace struct {
	t                  *testing.T
	actor, rocket, pig int32
	state              int32
	active             bool
	owner, viewer      []string
}

func (w *rocketTrace) near(p conformance.Packet) {
	r := protocol.NewPacketReader(p.Data)
	emit := func(s string, v ...any) { w.viewer = append(w.viewer, fmt.Sprintf(s, v...)) }
	switch p.ID {
	case server.IDPlaySpawnEntity:
		id, _ := r.VarInt()
		r.Read(16)
		kind, _ := r.VarInt()
		if kind == 100 {
			w.pig = id
		}
		if kind == 53 {
			w.rocket = id
			x, _ := r.Double()
			y, _ := r.Double()
			z, _ := r.Double()
			emit("spawn:%g,%g,%g", x, y, z)
		}
	case server.IDPlayEntityMetadata:
		id, _ := r.VarInt()
		if id == w.rocket {
			raw, _ := r.Read(r.Remaining())
			emit("meta:%x", raw)
		}
	case server.IDPlayEntityAnimation:
		id, _ := r.VarInt()
		if id == w.actor {
			emit("arm:%x", p.Data)
		}
	case server.IDPlaySetEquipment:
		id, _ := r.VarInt()
		if id != w.actor {
			return
		}
		for {
			slot, a := r.Byte()
			start := len(p.Data) - r.Remaining()
			_, b := readSlotBB(r)
			if a != nil || b != nil {
				w.t.Fatalf("rocket equipment %x: %v/%v", p.Data, a, b)
			}
			if slot&127 <= 1 {
				emit("hand:%d/%x", slot&127, p.Data[start:len(p.Data)-r.Remaining()])
			}
			if slot&128 == 0 {
				break
			}
		}
		if r.Remaining() != 0 {
			w.t.Fatalf("extra equipment %x", p.Data)
		}
	case server.IDPlayEntityEvent:
		id, _ := r.Int()
		if id == w.rocket {
			raw, _ := r.Read(r.Remaining())
			emit("event:%x", raw)
		}
	case server.IDPlayRemoveEntity:
		n, _ := r.VarInt()
		for range n {
			id, _ := r.VarInt()
			if id == w.rocket {
				emit("removed")
			}
		}
	case server.LatestVersion().IDs.PlaySound:
		id, _ := r.VarInt()
		src, _ := r.VarInt()
		if id == 633 {
			emit("launch:%d", src)
		}
	}
}

func (w *rocketTrace) self(p conformance.Packet) {
	r := protocol.NewPacketReader(p.Data)
	emit := func(s string, v ...any) {
		if w.active {
			w.owner = append(w.owner, fmt.Sprintf(s, v...))
		}
	}
	switch p.ID {
	case server.IDPlayContainerSlot, server.IDPlayContainerContent:
		menu, a := r.VarInt()
		next, b := r.VarInt()
		if w.active && (menu != 0 || a != nil || b != nil || next != (w.state+1)&32767) {
			w.t.Fatalf("inventory revision %d after %d in %x", next, w.state, p.Data)
		}
		w.state = next
		if !w.active {
			return
		}
		if p.ID == server.IDPlayContainerSlot {
			slot, err := r.Short()
			if err != nil {
				w.t.Fatal(err)
			}
			// Elytra wear has its own player clock, including while frozen.
			if slot != 6 {
				raw, _ := r.Read(r.Remaining())
				emit("slot:%d/%x", slot, raw)
			}
			return
		}
		n, err := r.VarInt()
		if err != nil || n != 46 {
			w.t.Fatalf("inventory size %d, %v", n, err)
		}
		emit("content")
		for slot := 0; slot <= 46; slot++ { // Include the carried stack.
			start := len(p.Data) - r.Remaining()
			it, err := readSlotBB(r)
			if err != nil {
				w.t.Fatalf("inventory slot %d in %x: %v", slot, p.Data, err)
			}
			if slot == 6 {
				if it.ID != 890 || it.Count != 1 {
					w.t.Fatalf("unexpected chest equipment %+v", it)
				}
			} else if it.Count != 0 {
				emit("cell:%d/%x", slot, p.Data[start:len(p.Data)-r.Remaining()])
			}
		}
		if r.Remaining() != 0 {
			w.t.Fatalf("inventory trailing bytes %x", p.Data)
		}
	case server.IDPlayBlockChangedAck, server.IDPlayDamageEvent, server.IDPlayBlockUpdateCB,
		server.IDPlayEntityAnimation, server.IDPlaySetHealth, server.LatestVersion().IDs.PlayCooldown:
		emit("%02x/%x", p.ID, p.Data)
	}
}

func (w *rocketTrace) begin() {
	w.viewer = nil
	w.owner = nil
	w.rocket = 0
	w.active = true
}

// TestFireworkBoostParity uses an independently clocked viewer. Inspect
// attachment and held item updates before permitting a single rocket tick.
func TestFireworkBoostParity(t *testing.T) {
	const pilot, mate = "RocketPilot", "RocketMate"
	tg := requireBlackboxFiles(t, map[string]string{
		"gamemode": "survival", "command-spam-threshold-seconds": "0",
		"view-distance": "3", "simulation-distance": "3",
	}, map[string]string{"ops.json": opsJSONFor(pilot, mate)}, func(s *server.Server) {
		s.GameMode = server.GameModeSurvival
		s.ViewDistance = 3
	})
	defer tg.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 210*time.Second)
			defer cancel()
			q := compactSaveOpen(t, ctx, host.addr, 776, mate)
			d := &combatClock{t: t, peer: q}
			d.freezeAt(3, 2.5, -60, 8.5, map[[2]int32]bool{{0, 0}: true})
			p := compactSaveOpen(t, ctx, host.addr, 776, pilot)

			var tx int32
			trace := &rocketTrace{t: t, actor: p.EntityID}
			watch, capture := trace.self, trace.near
			d.observe = capture
			d.extra = []int32{server.IDPlayEntityAnimation}
			clock := &combatClock{t: t, peer: p, age: d.age, observe: watch, extra: []int32{
				server.IDPlayContainerSlot, server.IDPlayContainerContent, server.IDPlayBlockChangedAck,
				server.IDPlayDamageEvent, server.IDPlayBlockUpdateCB, server.IDPlayEntityAnimation,
				server.IDPlaySetHealth, server.LatestVersion().IDs.PlayCooldown,
			}}
			command := clock.command
			query := func(peer *conformance.PlayClient, fn func(conformance.Packet)) map[string]any {
				tx++
				requestEntityDataBB(t, peer, tx, peer.EntityID)
				return readEntityDataBB(t, ctx, peer, tx, fn)
			}
			sample := func() map[string]any { return query(p, watch) }
			flush := func() { query(q, capture) }
			move := func(y float64, ground bool) {
				var b protocol.Buffer
				b.Double(8.5)
				b.Double(y)
				b.Double(8.5)
				b.Bool(ground)
				sendChatWirePacket(t, p, server.IDPlayMovePosSB, b.Bytes())
			}
			glide := func() {
				var b protocol.Buffer
				b.VarInt(p.EntityID)
				b.VarInt(6)
				b.VarInt(0)
				sendChatWirePacket(t, p, server.IDPlayPlayerCommandSB, b.Bytes())
			}
			command("scoreboard objectives add rUsed minecraft.used:minecraft.firework_rocket", "commands.scoreboard.objectives.add.success")
			command("scoreboard players set @s rUsed 0", "commands.scoreboard.players.set.success.single")
			command("scoreboard objectives add rClock minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
			clock.waitForPlayerClock("rClock")
			command("fill 4 -61 4 13 -61 13 stone", "commands.fill.success")
			command("tp @s 8.5 -60 8.5 0 0", "commands.teleport.success.location.single")
			command("item replace entity @s armor.chest with minecraft:elytra", "commands.item.entity.set.success.single")
			command("gamerule minecraft:natural_health_regeneration false", "commands.gamerule.set")

			var used int64
			hp := float32(20)
			mode := "survival"
			for i, row := range []struct {
				name                     string
				count                    int
				flying, block, off, star bool
				group                    string
				blocked                  bool
				mode                     string
			}{
				{name: "floor-air", count: 2},
				{name: "glide-block", count: 3, flying: true, block: true},
				{name: "glide-air", count: 4, flying: true},
				{name: "floor-block", count: 3, block: true},
				{name: "single", count: 1, flying: true},
				{name: "star", count: 2, flying: true, star: true},
				{name: "other-boost", count: 2, flying: true, off: true},
				{name: "other-free", count: 4, block: true, off: true},
				{name: "ground-cool", count: 3, block: true, group: "g0"},
				{name: "ground-repeat", count: 2, block: true, group: "g0"},
				{name: "air-cool", count: 4, flying: true, group: "g0"},
				{name: "hot-block", count: 3, block: true, group: "g0", off: true, blocked: true},
				{name: "hot-air", count: 2, flying: true, group: "g0", blocked: true},
				{name: "creative-air", count: 3, flying: true, mode: "creative"},
				{name: "creative-glide-block", count: 2, flying: true, block: true},
				{name: "creative-block", count: 1, block: true},
				{name: "creative-cool", count: 2, flying: true, group: "g2"},
				{name: "creative-hot", count: 1, block: true, group: "g2", blocked: true},
				{name: "adventure-block", count: 3, block: true, mode: "adventure", blocked: true},
				{name: "adventure-air", count: 3, flying: true},
				{name: "spectator-block", count: 3, block: true, mode: "spectator", blocked: true},
			} {
				if row.mode != "" {
					mode = row.mode
					command("gamemode "+mode, "commands.gamemode.success.self")
				}
				slot := "weapon.mainhand"
				var hand int32
				if row.off {
					slot = "weapon.offhand"
					hand = 1
				}
				command("item replace entity @s weapon.offhand with air", "")
				command("item replace entity @s weapon.mainhand with air", "")
				item := "firework_rocket"
				if row.group != "" {
					item += "[use_cooldown={seconds:60f,cooldown_group:'minecraft:" + row.group + "'}]"
				}
				if row.star {
					item += "[fireworks={flight_duration:1,explosions:[{shape:\"small_ball\",colors:[11743532]}]}]"
				}
				command(fmt.Sprintf("item replace entity @s %s with %s %d", slot, item, row.count), "commands.item.entity.set.success.single")
				move(-60, true)
				clock.waitPlayerFrames("rClock", 2)
				if row.flying {
					move(-58, false)
					glide()
				} else {
					move(-60, true)
				}
				before := sample()
				flush()
				trace.begin()
				var b protocol.Buffer
				b.VarInt(hand)
				seq := int32(101 + i)
				if row.block {
					b.Position(8, -61, 8)
					b.VarInt(1)
					b.Float(.5)
					b.Float(1)
					b.Float(.5)
					b.Bool(true)
					b.Bool(false)
					b.VarInt(seq)
					sendChatWirePacket(t, p, server.IDPlayUseItemOnSB, b.Bytes())
				} else {
					b.VarInt(seq)
					b.Float(0)
					b.Float(0)
					sendChatWirePacket(t, p, server.IDPlayUseItemSB, b.Bytes())
				}

				start := sample()
				clock.waitPlayerFrames("rClock", 2)
				flush()
				spawn := row.flying != row.block && !row.blocked
				consume := spawn && mode != "creative"
				count := row.count
				if spawn {
					used++
				}
				if consume {
					count--
				}
				stack := func(n int) string {
					if n == 0 {
						return "00"
					}
					if row.group != "" {
						return fmt.Sprintf("%02xf80901001a42700000010c%x", n, "minecraft:"+row.group)
					}
					if row.star {
						return fmt.Sprintf("%02xf8090100450101000100b3312c000000", n)
					}
					return fmt.Sprintf("%02xf8090000", n)
				}
				var near, own []string
				if row.block {
					// Both the target and adjacent cell are repaired even on PASS.
					own = append(own, "08/0000020000008fc301", "08/0000020000008fc400")
				}
				if spawn {
					y := -59.85
					var attach protocol.Buffer
					if row.flying {
						y = -58
						attach.Byte(9)
						attach.Byte(19)
						attach.VarInt(p.EntityID + 1)
					}
					meta := fmt.Sprintf("meta:0807%s%xff", stack(row.count), attach.Bytes())
					near = append(near, fmt.Sprintf("spawn:8.5,%g,8.5", y), meta, meta)
				}
				if spawn && row.flying && row.group != "" {
					own = append(own, fmt.Sprintf("16/0c%xb009", "minecraft:"+row.group))
				}
				if consume {
					near = append(near, fmt.Sprintf("hand:%d/%s", hand, stack(count)))
					cell := 36 + 9*hand
					if row.block {
						own = append(own, fmt.Sprintf("slot:%d/%s", cell, stack(count)))
					} else {
						own = append(own, "content")
						if count > 0 {
							own = append(own, fmt.Sprintf("cell:%d/%s", cell, stack(count)))
						}
					}
				}
				own = append(own, fmt.Sprintf("04/%02x", seq))
				check := func(stage string) {
					t.Helper()
					if !slices.Equal(trace.viewer, near) || !slices.Equal(trace.owner, own) {
						t.Fatalf("%s %s viewer %v want %v, owner %v want %v", row.name, stage, trace.viewer, near, trace.owner, own)
					}
				}
				check("use")
				if spawn {
					d.advance(1)
					flush()
					near = append(near, "launch:8")
					check("launch")
					d.advance(32)
					clock.age = d.age
					near = append(near, "event:11", "removed")
					if row.star {
						hp = 13
						var v protocol.Buffer
						v.VarInt(p.EntityID)
						v.VarInt(15)
						v.VarInt(p.EntityID + 1)
						v.VarInt(trace.rocket + 1)
						v.Bool(false)
						own = append(own, fmt.Sprintf("19/%x", v.Bytes()), "68/415000001440a00000")
					}
				}
				end := sample()
				flush()
				check("end")
				trace.active = false
				flying, ground := int8(0), int8(1)
				if row.flying {
					flying, ground = 1, 0
				}
				if before["OnGround"] != ground || before["FallFlying"] != flying ||
					start["FallFlying"] != flying || end["FallFlying"] != flying ||
					end["Health"] != hp || clock.playerScore("rUsed") != used {
					t.Fatalf("%s ground %v flight %v/%v/%v HP %v used %d, want %d/%d/%g/%d",
						row.name, before["OnGround"], before["FallFlying"], start["FallFlying"],
						end["FallFlying"], end["Health"], clock.playerScore("rUsed"), ground, flying, hp, used)
				}
				var result map[string]any
				inv, _ := end["Inventory"].(nbt.List)
				if hand == 1 {
					eq, _ := end["equipment"].(map[string]any)
					result, _ = eq["offhand"].(map[string]any)
				} else if len(inv.Items) == 1 {
					result, _ = inv.Items[0].(map[string]any)
					if result["Slot"] != int8(0) {
						t.Fatalf("%s held slot %v", row.name, result)
					}
				}
				if count == 0 && (result != nil || len(inv.Items) != 0) || count > 0 && (result["id"] != "minecraft:firework_rocket" || result["count"] != int32(count)) {
					t.Fatalf("%s held %v inventory %v want %d rockets", row.name, result, inv, count)
				}
			}
			command("gamemode survival", "commands.gamemode.success.self")
			// A summoned rocket starts inside a stationary pig. Only the two
			// short fuses expire on the second step. Only the star deals damage.
			for i, s := range []string{
				"{LifeTime:1}",
				`{LifeTime:1,FireworksItem:{id:"minecraft:firework_rocket",count:1,components:{"minecraft:fireworks":{flight_duration:1,explosions:[{shape:"small_ball",colors:[11743532]}]}}}}`,
				"{ShotAtAngle:1b,LifeTime:60}",
			} {
				if i == 0 {
					command("summon minecraft:pig 4 -59 4 {NoAI:1b,NoGravity:1b}", "commands.summon.success")
				}
				flush()
				trace.begin()
				command("summon minecraft:firework_rocket 4 -59 4 "+s, "commands.summon.success")
				clock.waitPlayerFrames("rClock", 2)
				flush()
				if len(trace.viewer) != 3 {
					t.Fatalf("summon %d before first step %v", i, trace.viewer)
				}
				d.advance(1)
				flush()
				if len(trace.viewer) != 4 || trace.viewer[3] != "launch:8" {
					t.Fatalf("summon %d first flight frame %v", i, trace.viewer)
				}
				d.advance(1)
				clock.age = d.age
				flush()
				trace.active = false
				var hp float32
				if i < 2 {
					tx++
					requestEntityDataBB(t, p, tx, trace.pig)
					hp, _ = readEntityDataBB(t, ctx, p, tx, watch)["Health"].(float32)
				}
				if i == 0 && hp != 10 || i == 1 && hp != float32(3.0845098) {
					t.Fatalf("summon %d pig health %g", i, hp)
				}
				meta := []string{"080701f8090000ff", "080701f8090100450101000100b3312c000000ff", "080701f80900000a0801ff"}[i]
				want := []string{"spawn:4.5,-59,4.5", "meta:" + meta, "meta:" + meta, "launch:8"}
				if i < 2 {
					want = append(want, "event:11", "removed")
				}
				if !slices.Equal(trace.viewer, want) {
					t.Fatalf("summon %d events %v, want %v", i, trace.viewer, want)
				}
			}

		})
	}
}

func rocketStackBB(count int32, flight int8, star bool) map[string]any {
	item := map[string]any{"id": "minecraft:firework_rocket", "count": count}
	if flight != 0 {
		data := map[string]any{"flight_duration": flight}
		if star {
			colors := nbt.List{Elem: nbt.TagInt, Items: []any{int32(11743532)}}
			data["explosions"] = nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"shape": "small_ball", "colors": colors}}}
		}
		item["components"] = map[string]any{"minecraft:fireworks": data}
	}
	return item
}

// Each entity query must include both integer counters and both
// unconditional byte flags. LeftOwner is absent until it latches.
func checkRocketBB(t *testing.T, tag map[string]any, life, fuse int32, angle, shot, left bool, owner []int32, stack map[string]any) {
	t.Helper()
	flag := func(v bool) int8 {
		if v {
			return 1
		}
		return 0
	}
	want := map[string]any{"Life": life, "LifeTime": fuse, "ShotAtAngle": flag(angle), "HasBeenShot": flag(shot), "FireworksItem": stack, "Owner": nil, "LeftOwner": nil}
	if left {
		want["LeftOwner"] = int8(1)
	}
	if owner != nil {
		want["Owner"] = owner
	}
	for key, v := range want {
		if !reflect.DeepEqual(tag[key], v) {
			t.Fatalf("life %d %s = %#v (%T), want %#v (%T)", life, key, tag[key], tag[key], v, v)
		}
	}
}

// TestFireworkRocketHitParity follows a shot through a target, a wall,
// a covered and open explosion, then a boost with a nonzero pitch.
func TestFireworkRocketHitParity(t *testing.T) {
	const mate, pilot = "PathMate", "PathPilot"
	tg := requireBlackboxFiles(t, map[string]string{
		"gamemode": "survival", "command-spam-threshold-seconds": "0",
		"view-distance": "4", "simulation-distance": "4",
	}, map[string]string{"ops.json": opsJSONFor(mate, pilot)}, func(s *server.Server) {
		s.GameMode = server.GameModeSurvival
		s.ViewDistance = 4
	})
	defer tg.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 160*time.Second)
			defer cancel()
			q := compactSaveOpen(t, ctx, host.addr, 776, mate)
			d := &combatClock{t: t, peer: q}
			d.freezeAt(4, 16.5, -60, 23.5, map[[2]int32]bool{{0, 1}: true, {1, 0}: true, {1, 1}: true})
			d.waitForEntityTicks([2]int32{0, 1}, [2]int32{1, 0}, [2]int32{1, 1})
			p := compactSaveOpen(t, ctx, host.addr, 776, pilot)
			pl := &combatClock{t: t, peer: p, age: d.age}
			pl.command("gamerule minecraft:natural_health_regeneration false", "commands.gamerule.set")
			pl.command("scoreboard objectives add rTime minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
			pl.waitForPlayerClock("rTime")
			d.waitForPlayerClock("rTime")
			pl.command("fill 14 -61 7 31 -61 31 minecraft:stone", "commands.fill.success")
			pl.command("tp @s 30 -60 30 0 0", "commands.teleport.success.location.single")
			var tx, target int32
			w := &rocketTrace{t: t, actor: p.EntityID}
			d.observe = func(v conformance.Packet) {
				w.near(v)
				if v.ID == server.IDPlaySpawnEntity {
					r := protocol.NewPacketReader(v.Data)
					id, _ := r.VarInt()
					r.Read(16)
					k, _ := r.VarInt()
					pillager, _ := server.EntityTypeID("pillager")
					if k == pillager {
						target = id
					}
				}
			}
			sample := func(id int32) map[string]any {
				t.Helper()
				tx++
				requestEntityDataBB(t, q, tx, id)
				return readEntityDataBB(t, ctx, q, tx, d.observe)
			}
			flush := func() { sample(q.EntityID) }
			const star = `FireworksItem:{id:"minecraft:firework_rocket",count:1,components:{"minecraft:fireworks":{flight_duration:1,explosions:[{shape:"small_ball",colors:[11743532]}]}}}`
			const shot = "ShotAtAngle:1b,Motion:[0.8d,0.0d,0.0d],"
			launch := func(xyz, nbt string) {
				t.Helper()
				flush()
				w.begin()
				d.command("summon minecraft:firework_rocket "+xyz+" {"+nbt+"}", "commands.summon.success")
				flush()
				if w.rocket == 0 {
					t.Fatalf("no rocket for %s, %v", xyz, w.viewer)
				}
			}
			events := func(want ...string) {
				t.Helper()
				if !slices.Equal(w.viewer, want) {
					t.Fatalf("rocket %d got %v, want %v", w.rocket, w.viewer, want)
				}
			}
			const plainSlot = "080701f8090000"
			const starSlot = "080701f8090100450101000100b3312c000000"
			const angle = "0a0801"
			ordinary := rocketStackBB(1, 0, false)
			charged := rocketStackBB(1, 1, true)
			yaw := []float32{17.999998, 32.399998, 43.92, 53.135998, 60.508797, 66.407036, 71.125626, 74.9005, 77.920395, 80.33631, 82.26905, 83.81524, 85.05219, 86.041756}
			// All positions and headings are measured after the indicated
			// world step. The lateral shot slides no farther than the wall.
			type shotCase struct {
				label, where, fields, spawn, meta string
				pop                               int
				start, fuse                       int32
				angled, silent                    bool
				owner                             []int32
				item                              map[string]any
			}
			fire := func(c shotCase) {
				t.Helper()
				launch(c.where, c.fields)
				before := sample(w.rocket)
				checkRocketBB(t, before, c.start, c.fuse, c.angled, c.owner != nil, false, c.owner, c.item)
				meta := "meta:" + c.meta + "ff"
				want := []string{"spawn:" + c.spawn, meta, meta}
				if !c.silent && c.start == 0 {
					want = append(want, "launch:8")
				}
				for k := 1; k <= c.pop; k++ {
					d.advance(1)
					flush()
					if k == c.pop {
						events(append(want, "event:11", "removed")...)
						return
					}
					events(want...)
					raw := sample(w.rocket)
					checkRocketBB(t, raw, c.start+int32(k), c.fuse, c.angled, true, true, c.owner, c.item)
					pos := entityVectorBB(t, raw, "Pos")
					vel := entityVectorBB(t, raw, "Motion")
					rot, ok := raw["Rotation"].(nbt.List)
					if !ok || rot.Elem != nbt.TagFloat || len(rot.Items) != 2 {
						t.Fatalf("rotation %v", raw["Rotation"])
					}
					var face [2]float32
					switch c.label {
					case "drift":
						face = [][2]float32{{-2.807243, 4.5739746}, {-5.05304, 10.91169}, {-6.849674, 17.47657}, {-8.286985, 23.574871}}[k-1]
						if k == 4 && (pos != [3]float64{16.385152375, -58.60000000000001, 21.959390499999998} || vel != [3]float64{-0.034980124999999994, .16, .13992049999999998}) {
							t.Fatalf("draft %v %v", pos, vel)
						}
					case "reverse":
						face = [][2]float32{{35.999996, 36}, {64.799995, 28.8}, {87.84, 23.039999}, {106.271996, 18.432}, {121.01759, 14.7456}}[k-1]
					default:
						face[0] = yaw[k-1]
						z := 16.5
						if c.label == "pillager" {
							z = 8.5
						}
						if math.Abs(pos[0]-min(23.875, 16.5+.8*float64(k))) > 1e-12 || pos[1] != -59.5 || pos[2] != z || vel != [3]float64{.8, 0, 0} {
							t.Fatalf("%s step %d position %v motion %v", c.label, k, pos, vel)
						}
					}
					if rot.Items[0] != face[0] || rot.Items[1] != face[1] {
						t.Fatalf("%s step %d rotation %v, want %v", c.label, k, rot, face)
					}
				}
			}
			d.command("summon minecraft:pillager 20.5 -60 8.5 {NoAI:1b}", "commands.summon.success")
			flush()
			if target == 0 || sample(target)["Health"] != float32(24) {
				t.Fatal("missing healthy target")
			}
			fire(shotCase{"pillager", "16.5 -59.5 8.5", shot + "LifeTime:120," + star, "16.5,-59.5,8.5", starSlot + angle, 5, 0, 120, true, false, nil, charged})
			if hp := sample(target)["Health"]; hp != float32(17.359217) {
				t.Fatalf("pillager health %v", hp)
			}
			d.command("fill 24 -60 14 24 -55 18 minecraft:stone", "commands.fill.success")
			fire(shotCase{"wall", "16.5 -59.5 16", shot + "LifeTime:120," + star, "16.5,-59.5,16.5", starSlot + angle, 10, 0, 120, true, false, nil, charged})
			fire(shotCase{"starless", "16.5 -59.5 16", shot + "LifeTime:14", "16.5,-59.5,16.5", plainSlot + angle, 15, 0, 14, true, false, nil, ordinary})
			fire(shotCase{"drift", "16.5 -59 21.5", `Motion:[-0.02d,0.0d,0.08d],LifeTime:4,FireworksItem:{id:"minecraft:firework_rocket",count:4},Silent:1b`, "16.5,-59,21.5", "040801080704f8090000", 5, 0, 4, false, true, nil, rocketStackBB(4, 0, false)})
			fire(shotCase{"reverse", "16.5 -59 21.5", "Motion:[0.0d,0.0d,-0.15d],ShotAtAngle:1b,LifeTime:5,Rotation:[0f,45f],Owner:[I;1,2,3,4],HasBeenShot:1b", "16.5,-59,21.5", plainSlot + angle, 6, 0, 5, true, false, []int32{1, 2, 3, 4}, ordinary})
			launch("16.5 -59 21.5", "Life:3,LifeTime:120,Silent:1b")
			const cmd = "data merge entity @e[type=minecraft:firework_rocket,limit=1] "
			d.waitPlayerFrames("rTime", 2)
			for i, edit := range []struct{ tag, meta string }{
				{"{Life:4}", plainSlot},
				{"{ShotAtAngle:1b}", plainSlot + angle},
				{"{" + star + "}", starSlot},
				{"{Silent:0b,ShotAtAngle:0b,LifeTime:4}", "040800" + starSlot + "0a0800"},
			} {
				w.viewer = nil
				d.command(cmd+edit.tag, "commands.data.entity.modified")
				d.waitPlayerFrames("rTime", 2)
				raw := sample(w.rocket)
				fuse := int32(120)
				if i == 3 {
					fuse = 4
				}
				stack := ordinary
				if i >= 2 {
					stack = charged
				}
				checkRocketBB(t, raw, 4, fuse, i == 1 || i == 2, false, false, nil, stack)
				events("meta:" + edit.meta + "ff")
			}
			w.viewer = nil
			d.advance(1)
			flush()
			events("event:11", "removed")
			for i, mat := range []string{"stone", "air"} {
				d.command("fill 29 -58 29 31 -57 31 minecraft:"+mat, "commands.fill.success")
				fire(shotCase{mat, "30 -55.5 30", "Life:200," + star, "30.5,-55.5,30.5", starSlot, 1, 200, 0, false, false, nil, charged})
				if hp := sample(p.EntityID)["Health"]; hp != []float32{20, 17.876795}[i] {
					t.Fatalf("%s ceiling health %v", mat, hp)
				}
			}
			pl.age = d.age
			pl.command("item replace entity @s armor.chest with minecraft:elytra", "commands.item.entity.set.success.single")
			pl.command("item replace entity @s weapon.mainhand with minecraft:firework_rocket[fireworks={flight_duration:3}]", "commands.item.entity.set.success.single")
			pl.command("tp @s 15 -60 30 -90 -30", "commands.teleport.success.location.single")
			sendMove := func(y float64, g bool) {
				var mv protocol.Buffer
				mv.Double(15)
				mv.Double(y)
				mv.Double(30)
				mv.Float(-90)
				mv.Float(-30)
				mv.Bool(g)
				sendChatWirePacket(t, p, server.IDPlayMovePosRotSB, mv.Bytes())
			}
			sendMove(-60, true)
			pl.waitPlayerFrames("rTime", 2)
			sendMove(-56, false)
			var fly protocol.Buffer
			fly.VarInt(p.EntityID)
			fly.VarInt(6)
			fly.VarInt(0)
			sendChatWirePacket(t, p, server.IDPlayPlayerCommandSB, fly.Bytes())
			pl.waitPlayerFrames("rTime", 2)
			before := sample(p.EntityID)
			if before["FallFlying"] != int8(1) || entityVectorBB(t, before, "Pos") != [3]float64{15, -56, 30} {
				t.Fatalf("invalid glide %v/%v", before["FallFlying"], before["Pos"])
			}
			w.begin()
			var use protocol.Buffer
			use.VarInt(0)
			use.VarInt(43)
			use.Float(-90)
			use.Float(-30)
			sendChatWirePacket(t, p, server.IDPlayUseItemSB, use.Bytes())
			pl.waitPlayerFrames("rTime", 2)
			flush()
			if w.rocket == 0 {
				t.Fatalf("boost missing %v", w.viewer)
			}
			pilotID := coldMotionUUIDNBT(server.OfflineUUID(pilot))
			initial := sample(w.rocket)
			fuel, ok := initial["LifeTime"].(int32)
			if !ok || fuel < 40 || fuel > 51 {
				t.Fatalf("boost lifetime %v", initial["LifeTime"])
			}
			boostStack := rocketStackBB(1, 3, false)
			checkRocketBB(t, initial, 0, fuel, false, false, false, pilotID, boostStack)
			launchDelta := entityVectorBB(t, initial, "Motion")
			if launchDelta[1] != .05 || math.Abs(launchDelta[0]) > .002297 || math.Abs(launchDelta[2]) > .002297 {
				t.Fatalf("launch motion %v", launchDelta)
			}
			d.advance(10)
			inAir := sample(w.rocket)
			after := sample(p.EntityID)
			checkRocketBB(t, inAir, 10, fuel, false, true, false, pilotID, boostStack)
			hand := entityVectorBB(t, inAir, "Pos")
			rocketDelta := entityVectorBB(t, inAir, "Motion")
			pilotDelta := entityVectorBB(t, after, "Motion")
			// A player continues to glide on the frames between the last
			// stepped world tick and the query. Check the launch impulse on
			// the rocket, which keeps the boost velocity from step ten.
			if hand != [3]float64{15.08680310845375, -56, 30.492407590150833} || math.Round(100*rocketDelta[0]) != 143 || math.Abs(rocketDelta[1]-.8865) > .004 || math.Abs(rocketDelta[2]) > .001 || pilotDelta[0] <= 1 || after["FallFlying"] != int8(1) {
				t.Fatalf("attached %v motion %v, glider %v flying %v", hand, rocketDelta, pilotDelta, after["FallFlying"])
			}
			var ref protocol.Buffer
			ref.VarInt(p.EntityID + 1)
			attachedMeta := fmt.Sprintf("meta:080701f80901004503000913%xff", ref.Bytes())
			events("spawn:15,-56,30", attachedMeta, attachedMeta, "hand:0/00", "launch:8")

			// Holding a rocket only in the offhand reverses the preferred
			// arm. With both stacks present, preference decides the side.
			pl.age = d.age
			left := [3]float64{15.086850315332413, -56, 29.507600754499435}
			for i, leg := range []struct {
				arm  int32
				slot string
				want [3]float64
			}{
				{0, "", left}, {1, "offhand", left}, {0, "mainhand", left},
				{0, "offhand", left}, {1, "mainhand", hand},
			} {
				sendChatWirePacket(t, p, server.IDPlayClientInfoSB, presenceClientInformation(127, leg.arm))
				if leg.slot != "" {
					pl.command("item replace entity @s weapon."+leg.slot+" with minecraft:firework_rocket", "commands.item.entity.set.success.single")
				}
				pl.waitPlayerFrames("rTime", 2)
				d.advance(1)
				pl.age = d.age
				raw := sample(w.rocket)
				checkRocketBB(t, raw, int32(i)+11, fuel, false, true, false, pilotID, boostStack)
				if got := entityVectorBB(t, raw, "Pos"); got != leg.want {
					t.Fatalf("arm %d %s position %v, want %v", leg.arm, leg.slot, got, leg.want)
				}
				if i == 1 {
					pl.command("item replace entity @s weapon.offhand with minecraft:air", "commands.item.entity.set.success.single")
				}
			}
		})
	}
}
