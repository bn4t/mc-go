package blackbox

import (
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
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

// TestFireworkRocketHitParity pins the rocket's onHit pipeline and the
// attached-boost mechanics — measured on the 26.2 jar
// (FireworkRocketEntity.tick/onHitEntity/onHitBlock,
// ProjectileUtil.getHitResultOnMoveVector/computeMargin,
// Entity.getHandHoldingItemAngle):
//
//   - BOTH the attached and free branches run the move-vector hit
//     scan: block clip first, then the nearest entity box inflated by
//     computeMargin (0→0.3 over 22 ticks). onHitEntity explodes
//     unconditionally — even a starless rocket pops on an entity;
//     onHitBlock explodes only when the rocket has explosions.
//   - The explosion's area damage runs a two-ray LOS check — rocket →
//     victim feet and rocket → victim mid; both blocked means safe.
//   - While the owner fall-flies the rocket's delta copies the
//     owner's and the owner gains look·0.1 + (look·1.5−d)·0.5 each
//     tick (the boost converges to ~1.7·look); the rocket rides at
//     getHandHoldingItemAngle — view(0°, yaw±80°)·0.5.
func TestFireworkRocketHitParity(t *testing.T) {
	tg := requireBlackboxFiles(t, map[string]string{"gamemode": "survival"}, map[string]string{
		"ops.json": opsJSONFor("P", "Q"),
	}, func(s *server.Server) {
		s.GameMode = server.GameModeSurvival
	})
	defer tg.cleanup()

	eventPrefix := fmt.Sprintf("%#x:", server.IDPlayEntityEvent)

	readVarInt := func(body string, i int) (int, int) {
		v := 0
		for k := 0; k < 5 && i+k < len(body); k++ {
			v |= int(body[i+k]&0x7F) << (7 * k)
			if body[i+k]&0x80 == 0 {
				return v, i + k + 1
			}
		}
		return v, -1
	}
	rocketPops := func(lines []string) int {
		n := 0
		for _, l := range lines {
			if !strings.HasPrefix(l, eventPrefix) {
				continue
			}
			body := l[len(eventPrefix):]
			if _, i := readVarInt(body, 0); i >= 0 && i < len(body) && body[i] == 17 {
				n++
			}
		}
		return n
	}

	starItem := `FireworksItem:{id:"minecraft:firework_rocket",count:1,components:{"minecraft:fireworks":{flight_duration:1,explosions:[{shape:"small_ball",colors:[11743532]}]}}}`

	run := func(addr, name string) []string {
		var res []string
		cP, prP, pwP := joinPlayBlackbox(t, addr, "P")
		defer cP.Close()
		sinkP := newChatSinkTP(prP, pwP)
		defer func() {
			if t.Failed() {
				t.Logf("%s P stream: %s", name, sinkP.health())
			}
		}()
		cQ, prQ, pwQ := joinPlayBlackbox(t, addr, "Q")
		defer cQ.Close()
		sinkQ := newChatSinkTP(prQ, pwQ)
		defer func() {
			if t.Failed() {
				t.Logf("%s Q stream: %s", name, sinkQ.health())
				logs, _ := filepath.Glob(filepath.Join(os.TempDir(), "TestFireworkRocketHitParity*", "*", "vanilla.log"))
				for _, p := range logs {
					if b, err := os.ReadFile(p); err == nil {
						s := string(b)
						if len(s) > 12000 {
							s = s[len(s)-12000:]
						}
						t.Logf("%s vanilla.log tail:\n%s", name, s)
					}
				}
			}
		}()
		time.Sleep(500 * time.Millisecond)
		sinkP.take()
		sinkQ.take()

		action6 := func() {
			var b protocol.Buffer
			b.VarInt(0)
			b.VarInt(6)
			b.VarInt(0)
			if err := pwP.WritePacket(server.IDPlayPlayerCommandSB, b.Bytes()); err != nil {
				t.Fatal(err)
			}
		}
		moveRot := func(x, y, z float64, yaw, pitch float32, og bool) {
			var b protocol.Buffer
			b.Double(x)
			b.Double(y)
			b.Double(z)
			b.Float(yaw)
			b.Float(pitch)
			var f byte
			if og {
				f = 0x01
			}
			b.Byte(f)
			if err := pwP.WritePacket(server.IDPlayMovePosRotSB, b.Bytes()); err != nil {
				t.Fatal(err)
			}
		}
		useAir := func() {
			var b protocol.Buffer
			b.VarInt(0)
			b.VarInt(0)
			b.Float(0)
			b.Float(0)
			if err := pwP.WritePacket(server.IDPlayUseItemSB, b.Bytes()); err != nil {
				t.Fatal(err)
			}
		}

		sendCommand(t, pwP, "time set 18000")
		sendCommand(t, pwP, "gamemode survival P")
		sendCommand(t, pwP, "effect give P minecraft:instant_health 1 10")
		sendCommand(t, pwP, "tp P 30 -60 30")
		time.Sleep(400 * time.Millisecond)

		// === Leg A: entity hit — a starred shot-at-angle rocket
		// crossing a pillager's box explodes on contact and hurts it.
		sendCommand(t, pwP, "summon minecraft:pillager 20.5 -60 8.5 {NoAI:1b}")
		time.Sleep(300 * time.Millisecond)
		sinkQ.take()
		sendCommand(t, pwP, "summon minecraft:firework_rocket 16.5 -59.5 8.5 {ShotAtAngle:1b,Motion:[0.8d,0.0d,0.0d],"+starItem+"}")
		time.Sleep(1200 * time.Millisecond)
		if rocketPops(sinkQ.take()) > 0 {
			res = append(res, "entity hit:pop")
		} else {
			res = append(res, "entity hit:quiet")
		}
		if h := nbtFloatOf(t, sinkP, pwP, "@e[type=minecraft:pillager,limit=1]", "Health"); h < 20 && h >= 0 {
			res = append(res, fmt.Sprintf("entity hit:hurt %.1f", h))
		} else {
			res = append(res, fmt.Sprintf("entity hit:safe %.1f", h))
		}
		sendCommand(t, pwP, "kill @e[type=minecraft:pillager]")

		// === Leg B: block hit — starred explodes on the wall face,
		// starless keeps pushing till its fuse.
		sendCommand(t, pwP, "fill 24 -60 14 24 -55 18 minecraft:stone")
		sinkQ.take()
		sendCommand(t, pwP, "summon minecraft:firework_rocket 16.5 -59.5 16 {ShotAtAngle:1b,Motion:[0.8d,0.0d,0.0d],"+starItem+"}")
		time.Sleep(900 * time.Millisecond)
		if rocketPops(sinkQ.take()) > 0 {
			res = append(res, "block hit starred:pop")
		} else {
			res = append(res, "block hit starred:quiet")
		}
		sendCommand(t, pwP, "summon minecraft:firework_rocket 16.5 -59.5 16 {ShotAtAngle:1b,Motion:[0.8d,0.0d,0.0d],LifeTime:120}")
		time.Sleep(700 * time.Millisecond)
		if rocketPops(sinkQ.take()) == 0 {
			res = append(res, "block hit starless:quiet")
		} else {
			res = append(res, "block hit starless:pop")
		}
		time.Sleep(1500 * time.Millisecond)
		sinkQ.take()

		// === Leg C: LOS — a starred pop behind a two-thick ceiling
		// deals nothing; the same pop in open air hurts.
		sendCommand(t, pwP, "fill 29 -58 29 31 -57 31 minecraft:stone")
		sendCommand(t, pwP, "summon minecraft:firework_rocket 30 -55.5 30 {Life:200b,"+starItem+"}")
		time.Sleep(800 * time.Millisecond)
		sinkQ.take()
		if h := nbtFloatOf(t, sinkP, pwP, "P", "Health"); h >= 20 {
			res = append(res, "los blocked:safe")
		} else {
			res = append(res, fmt.Sprintf("los blocked:hurt %.1f", h))
		}
		sendCommand(t, pwP, "fill 29 -58 29 31 -57 31 minecraft:air")
		sendCommand(t, pwP, "effect give P minecraft:instant_health 1 10")
		time.Sleep(500 * time.Millisecond)
		sendCommand(t, pwP, "summon minecraft:firework_rocket 30 -55.5 30 {Life:200b,"+starItem+"}")
		time.Sleep(800 * time.Millisecond)
		sinkQ.take()
		if h := nbtFloatOf(t, sinkP, pwP, "P", "Health"); h < 20 {
			res = append(res, fmt.Sprintf("los open:hurt %.1f", h))
		} else {
			res = append(res, fmt.Sprintf("los open:safe %.1f", h))
		}
		sendCommand(t, pwP, "effect give P minecraft:instant_health 1 10")

		// === Leg D+E: boost — the attached rocket rides at the
		// getHandHoldingItemAngle offset (view(0,yaw+80)·0.5) and the
		// owner's glide delta converges toward 1.7·look.
		sendCommand(t, pwP, "item replace entity P armor.chest with minecraft:elytra")
		sendCommand(t, pwP, "item replace entity P weapon.mainhand with minecraft:firework_rocket")
		sendCommand(t, pwP, "tp P 15 -56 30")
		moveRot(15, -56, 30, -90, -30, false)
		action6()
		time.Sleep(600 * time.Millisecond)
		for i := 0; i < 10; i++ {
			moveRot(15, -56, 30, -90, -30, false)
			time.Sleep(70 * time.Millisecond)
		}
		sinkQ.take()
		useAir()
		moveRot(15, -56, 30, -90, -30, false)
		time.Sleep(600 * time.Millisecond)
		sinkQ.take()
		// view(0, -90+80=-10°)·0.5 = (0.087, 0, 0.492) — vanilla moves
		// the riding rocket with relative-move packets, so probe its
		// Pos through /data get rather than decoding the wire.
		rx := nbtFloatOf(t, sinkP, pwP, "@e[type=minecraft:firework_rocket,limit=1]", "Pos[0]")
		rz := nbtFloatOf(t, sinkP, pwP, "@e[type=minecraft:firework_rocket,limit=1]", "Pos[2]")
		if math.Abs(rx-(15+0.087)) < 0.15 && math.Abs(rz-(30+0.492)) < 0.15 {
			res = append(res, "hand offset:hit")
		} else {
			res = append(res, fmt.Sprintf("hand offset:miss %.3f,%.3f", rx, rz))
		}
		if mx := nbtFloatOf(t, sinkP, pwP, "P", "Motion[0]"); mx > 1.0 {
			res = append(res, fmt.Sprintf("boost delta:%.2f", mx))
		} else {
			res = append(res, fmt.Sprintf("boost delta:LOW %.2f", mx))
		}
		return res
	}

	want := run(tg.vanilla, "vanilla")
	got := run(tg.mcgo, "mcgo")
	if len(want) != len(got) {
		t.Fatalf("leg count differs: vanilla=%v mcgo=%v", want, got)
	}
	for i := range want {
		if want[i] != got[i] {
			t.Errorf("leg %d: vanilla=%q mcgo=%q", i, want[i], got[i])
		}
	}
}
