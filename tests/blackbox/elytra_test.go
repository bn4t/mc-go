package blackbox

import (
	"context"
	"fmt"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// TestElytraParity uses the sender's play-time stream and numbered
// player queries as movement receipts. The other player observes
// shared flags independently, including flags combined with pose.
func TestElytraParity(t *testing.T) {
	const pilot, mate = "P", "Q"
	tg := requireBlackboxFiles(t, map[string]string{"gamemode": "survival", "command-spam-threshold-seconds": "0", "view-distance": "3", "simulation-distance": "3"}, map[string]string{"ops.json": opsJSONFor(pilot, mate)}, func(s *server.Server) { s.GameMode = server.GameModeSurvival; s.ViewDistance = 3 })
	defer tg.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 140*time.Second)
			defer cancel()
			q := compactSaveOpen(t, ctx, host.addr, 776, mate)
			// Establish the observer's destination column and completed chunk
			// batch before any request whose negative control depends on it.
			observer := &combatClock{t: t, peer: q}
			observer.freezeAt(3, 6.5, -60, 8.5, map[[2]int32]bool{{0, 0}: true})
			observer.command("tick unfreeze", "commands.tick.status.running")
			p := compactSaveOpen(t, ctx, host.addr, 776, pilot)
			var tx, frame int32
			var damage []int32
			var flags []byte
			watch := func(pkt conformance.Packet) {
				r := protocol.NewPacketReader(pkt.Data)
				switch pkt.ID {
				case server.IDPlayUpdateScore:
					who, _ := r.String()
					obj, _ := r.String()
					n, _ := r.VarInt()
					if who == pilot && obj == "AirTicks" {
						frame = n
					}
				case server.IDPlayDamageEvent:
					id, e := r.VarInt()
					kind, err := r.VarInt()
					if id == p.EntityID && e == nil && err == nil {
						damage = append(damage, kind)
					}
				}
			}
			read := func(c *conformance.PlayClient, observe func(conformance.Packet)) map[string]any {
				t.Helper()
				tx++
				requestEntityDataBB(t, c, tx, c.EntityID)
				return readEntityDataBB(t, ctx, c, tx, observe)
			}
			query := func() map[string]any { t.Helper(); return read(p, watch) }
			tracker := func() []byte {
				t.Helper()
				read(q, func(pkt conformance.Packet) {
					if pkt.ID != server.IDPlayEntityMetadata {
						return
					}
					r := protocol.NewPacketReader(pkt.Data)
					id, _ := r.VarInt()
					index, _ := r.Byte()
					typ, _ := r.VarInt()
					value, e := r.Byte()
					if id == p.EntityID && index == 0 && typ == 0 && e == nil {
						flags = append(flags, value)
					}
				})
				result := flags
				flags = nil
				return result
			}
			frames := func(n int32) {
				t.Helper()
				query()
				target := frame + n
				for frame < target {
					pkt, err := p.ReadPacket(ctx)
					if err != nil {
						t.Fatal(err)
					}
					watch(pkt)
				}
			}
			clock := &combatClock{t: t, peer: p, observe: watch, extra: []int32{server.IDPlayUpdateScore, server.IDPlayDamageEvent}}
			cmd := clock.command
			cmd("scoreboard objectives add AirTicks minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
			cmd("scoreboard objectives setdisplay sidebar AirTicks", "commands.scoreboard.objectives.display.set")

			move := func(x, y, z float64, yaw, pitch float32, ground bool) {
				t.Helper()
				var b protocol.Buffer
				b.Double(x)
				b.Double(y)
				b.Double(z)
				b.Float(yaw)
				b.Float(pitch)
				b.Bool(ground)
				sendChatWirePacket(t, p, server.IDPlayMovePosRotSB, b.Bytes())
			}
			position := func(x, y, z float64, ground bool) map[string]any {
				t.Helper()
				tag := query()
				pos, _ := tag["Pos"].(nbt.List)
				var on int8
				if ground {
					on = 1
				}
				if len(pos.Items) != 3 || pos.Items[0] != x || pos.Items[1] != y || pos.Items[2] != z || tag["OnGround"] != on {
					t.Fatalf("frame %d position %v ground %v, want %v %v %v ground %v", frame, pos, tag["OnGround"], x, y, z, ground)
				}
				return tag
			}
			tp := func(x, y, z float64, yaw, pitch float32) {
				t.Helper()
				cmd(fmt.Sprintf("tp @s %g %g %g %g %g", x, y, z, yaw, pitch), "commands.teleport.success.location.single")
				query()
				move(x, y, z, yaw, pitch, false)
				position(x, y, z, false)
				frames(2)
			}
			action := func() {
				t.Helper()
				var b protocol.Buffer
				b.VarInt(0)
				b.VarInt(6)
				b.VarInt(0)
				sendChatWirePacket(t, p, server.IDPlayPlayerCommandSB, b.Bytes())
			}
			// Compare the applied state both immediately and after a tracker
			// pass. The observer must see each real transition in this window.
			request := func(label string, active, next int8) {
				t.Helper()
				before := query()
				tracker()
				action()
				start := query()
				frames(3)
				end := query()
				updates := tracker()
				changed := false
				for _, v := range updates {
					if int8(v>>7) != next {
						t.Fatalf("%s unexpected flags %x", label, updates)
					}
					changed = true
				}
				if before["FallFlying"] != active || start["FallFlying"] != next || end["FallFlying"] != next || active != next && !changed {
					t.Fatalf("%s glide %v/%v/%v observer %x, want %d/%d/%d", label, before["FallFlying"], start["FallFlying"], end["FallFlying"], updates, active, next, next)
				}
			}
			land := func() {
				t.Helper()
				tracker()
				move(8.5, -60, 8.5, 0, 0, true)
				position(8.5, -60, 8.5, true)
				frames(3)
				end := query()
				seen := tracker()
				if end["FallFlying"] != int8(0) || len(seen) == 0 || seen[len(seen)-1]&128 != 0 {
					t.Fatalf("landing flag %v observer %x", end["FallFlying"], seen)
				}
			}
			gear := func(item string) {
				t.Helper()
				cmd("item replace entity @s armor.chest with "+item, "commands.item.entity.set.success.single")
				frames(2)
				eq, _ := query()["equipment"].(map[string]any)
				chest, _ := eq["chest"].(map[string]any)
				if chest["id"] != "minecraft:elytra" {
					t.Fatalf("missing equipped glider %v", eq)
				}
			}
			tp(8.5, -56, 8.5, 0, 0)
			request("no item", 0, 0)
			gear("elytra")
			request("deploy", 0, 1)
			request("toggle", 1, 0)
			request("redeploy", 0, 1)
			land()
			request("grounded", 0, 0)
			cmd("scoreboard objectives add zav minecraft.custom:minecraft.aviate_one_cm", "commands.scoreboard.objectives.add.success")
			cmd("scoreboard objectives add zfly2 minecraft.custom:minecraft.fly_one_cm", "commands.scoreboard.objectives.add.success")
			// Seed both buckets. A missing score must not pass as a measured zero.
			for _, key := range []string{"zav", "zfly2"} {
				cmd("scoreboard players set @s "+key+" 0", "commands.scoreboard.players.set.success.single")
			}
			move(8.5, -56, 8.5, 0, 0, false)
			position(8.5, -56, 8.5, false)
			request("distance", 0, 1)
			for i := range 4 {
				x := 8.5 + float64(i)*.5
				move(x, -56, 8.5, 0, 0, false)
				position(x, -56, 8.5, false)
				if aviate, fly := clock.playerScore("zav"), clock.playerScore("zfly2"); aviate != int64(i)*50 || fly != 0 {
					t.Fatalf("move %d aviate/fly %d/%d, want %d/0", i, aviate, fly, i*50)
				}
			}
			for range 6 {
				move(10.5, -56, 8.5, 0, 0, false)
				frames(4)
			}
			cmd("execute if items entity @s armor.chest elytra[damage~{damage:{min:1}}]", "commands.execute.conditional.pass_count")
			cmd("execute if items entity @s armor.chest elytra[damage~{damage:0}]", "commands.execute.conditional.fail")
			land()
			cmd("effect give @s levitation 60", "commands.effect.give.success.single")
			move(8.5, -56, 8.5, 0, 0, false)
			position(8.5, -56, 8.5, false)
			request("levitation", 0, 0)
			cmd("effect clear @s", "commands.effect.clear.everything.success.single")
			request("after levitation", 0, 1)
			land()
			cmd("setblock 8 -56 8 water", "commands.setblock.success")
			tp(8.5, -56, 8.5, 0, 0)
			cmd("execute if block 8 -56 8 water", "commands.execute.conditional.pass")
			request("feet in water", 0, 0)
			cmd("setblock 8 -56 8 air", "commands.setblock.success")
			cmd("summon pig 8 -56 8 {Tags:[ride],NoAI:1b,NoGravity:1b}", "commands.summon.success")
			cmd("ride @s mount @e[type=pig,tag=ride,limit=1]", "commands.ride.mount.success")
			frames(2)
			request("passenger", 0, 0)
			cmd("ride @s dismount", "commands.ride.dismount.success")
			tp(8.5, -56, 8.5, 0, 0)
			gear("elytra[damage=431]")
			cmd("execute if items entity @s armor.chest elytra[damage~{damage:431}]", "commands.execute.conditional.pass_count")
			request("one durability left", 0, 0)
			gear("elytra")
			cmd("gamemode creative", "commands.gamemode.success.self")
			move(8.5, -56, 8.5, 0, 0, false)
			tag := position(8.5, -56, 8.5, false)
			abilities, _ := tag["abilities"].(map[string]any)
			if abilities["flying"] != int8(0) {
				t.Fatalf("creative flight unexpectedly active %v", abilities)
			}
			request("creative", 0, 1)
			land()
			cmd("gamemode survival", "commands.gamemode.success.self")
			cmd("fill 20 -61 4 20 -50 12 stone", "commands.fill.success")
			for _, z := range []float64{8, 30} {
				cmd("effect give @s instant_health 1 10", "commands.effect.give.success.single")
				tp(15, -56, z, -90, -30)
				if z == 8 {
					request("wall approach", 0, 1)
				}
				if query()["FallFlying"] != int8(1) {
					t.Fatalf("no glide at z=%v", z)
				}
				damage = nil
				for range 12 {
					move(15, -56, z, -90, -30, false)
					frames(2)
				}
				for _, x := range []float64{15.7, 16.4, 17.1, 17.8, 18.5, 19.1, 19.7, 19.7, 19.7, 19.7} {
					move(x, -56, z, -90, -30, false)
					frames(2)
				}
				end := query()
				// Bound damage to the approach. Healing and the teleport for the
				// open control have already completed before that capture starts.
				const hitWall = 16
				health, ok := end["Health"].(float32)
				if !ok || end["FallFlying"] != int8(1) || z == 8 && (len(damage) == 0 || health >= 20) || z == 30 && (len(damage) != 0 || health != 20) {
					t.Fatalf("approach z=%v damage %v health %v position %v glide %v", z, damage, end["Health"], end["Pos"], end["FallFlying"])
				}
				for _, kind := range damage {
					if kind != hitWall {
						t.Fatalf("approach z=%v unexpected damage %d", z, kind)
					}
				}
				position(19.7, -56, z, false)
			}
		})
	}
}
