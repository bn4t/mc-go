//go:build blackbox

package blackbox

import (
	"fmt"
	"slices"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestGlideWaterContactParity(t *testing.T) {
	runMobAirProbe(t, "WaterWing", func(p *mobAirProbe) {
		t, c := p.t, p.client
		p.command("gamemode survival")
		enableInventoryClock(p.entityReachProbe)
		movingBorderReply(t, p.command("scoreboard objectives setdisplay sidebar ShopClock"), "commands.scoreboard.objectives.display.set")
		movingBorderReply(t, p.command("item replace entity @s armor.chest with elytra"), "commands.item.entity.set.success.single")

		var meta []string
		var score int32
		watch := func(q conformance.Packet) {
			r := protocol.NewPacketReader(q.Data)
			switch q.ID {
			case server.IDPlayUpdateScore:
				who, _ := r.String()
				k, _ := r.String()
				v, _ := r.VarInt()
				if who == c.Username() && k == "ShopClock" {
					score = v
				}
			case server.IDPlayEntityMetadata:
				id, _ := r.VarInt()
				if id == c.EntityID {
					raw, _ := r.Read(r.Remaining())
					meta = append(meta, fmt.Sprintf("%d:%x", score, raw))
				}
			}
		}
		wait := func() { waitInventoryFrames(p.entityReachProbe, watch) }
		query := func() map[string]any { return p.query(c.EntityID, watch) }
		for i, row := range []struct {
			label, block string
			bx, by       int
			x, y         float64
			start, end   int8
		}{
			{"dry", "air", 8, -51, 8.5, -51, 1, 1},
			{"wet", "water", 8, -51, 8.5, -51, 0, 0},
			{"partial_low", "water[level=7]", 8, -51, 8.5, -50.8901, 0, 0},
			{"partial_high", "water[level=7]", 8, -51, 8.5, -50.8898, 1, 1},
			{"source_low", "water", 8, -51, 8.5, -50.1122, 0, 0},
			{"source_high", "water", 8, -51, 8.5, -50.1120, 1, 1},
			{"overhead", "water", 8, -50, 8.5, -51, 0, 0},
			{"just_above", "water", 8, -49, 8.5, -51, 1, 1},
			{"side", "water", 9, -51, 8.75, -51, 0, 0},
			{"inset", "water", 9, -51, 8.7009, -51, 1, 1},
			{"inside", "water", 9, -51, 8.7011, -51, 0, 0},
			{"seagrass", "seagrass", 8, -51, 8.5, -51, 0, 0},
			{"bubble", "bubble_column", 8, -51, 8.5, -51, 0, 0},
			{"logged", "scaffolding[waterlogged=true]", 8, -51, 8.5, -51, 0, 0},
			{"ladder", "ladder[facing=north]", 8, -51, 8.5, -51, 1, 0},
			{"lava", "lava", 8, -51, 8.5, -51, 1, 1},
		} {
			p.command("fill 7 -52 -1 10 -49 1 air")
			if row.label == "ladder" {
				p.command("setblock 8 -51 1 stone")
			}
			if row.block != "air" {
				movingBorderReply(t, p.command(fmt.Sprintf("setblock %d %d 0 %s", row.bx, row.by, row.block)), "commands.setblock.success")
			}
			movingBorderReply(t, p.command(fmt.Sprintf("tp @s %g %g 0.5 90 0", row.x, row.y)), "commands.teleport.success.location.single")
			wait()
			movingBorderReply(t, p.command(fmt.Sprintf("execute if block %d %d 0 %s", row.bx, row.by, row.block)), "commands.execute.conditional.pass")
			wait()
			meta = nil
			first := p.requestQuery(c.EntityID)
			sendRidingJumpBB(p, 0, 6, 0)
			last := p.requestQuery(c.EntityID)
			pre := p.queryReply(first, watch)
			begin := score
			start := p.queryReply(last, watch)
			after := score
			wait()
			end := query()
			pos, ok := pre["Pos"].(nbt.List)
			if !ok || len(pos.Items) != 3 || pos.Items[0] != row.x || pos.Items[1] != row.y || pos.Items[2] != float64(.5) || pre["OnGround"] != int8(0) || begin <= 0 || score-after < 2 {
				t.Fatalf("case %d %s position %v ground %v frames %d..%d/%d", i, row.label, pos, pre["OnGround"], begin, after, score)
			}
			if pre["FallFlying"] != int8(0) || start["FallFlying"] != row.start || end["FallFlying"] != row.end {
				t.Fatalf("case %d %s glide %v/%v/%v, want 0/%d/%d", i, row.label, pre["FallFlying"], start["FallFlying"], end["FallFlying"], row.start, row.end)
			}
			if row.label == "ladder" {
				var takeoff int32
				if len(meta) == 0 {
					t.Fatal("ladder never published deployment")
				}
				if _, err := fmt.Sscanf(meta[0], "%d:", &takeoff); err != nil || takeoff < begin || takeoff > after {
					t.Fatalf("ladder takeoff %v outside %d..%d", meta, begin, after)
				}
				want := []string{fmt.Sprintf("%d:000080ff", takeoff), fmt.Sprintf("%d:000000ff", takeoff+1)}
				if !slices.Equal(meta, want) {
					t.Fatalf("ladder updates %v, want %v", meta, want)
				}
			}
			if end["FallFlying"] == int8(1) {
				sendRidingJumpBB(p, 0, 6, 0)
				wait()
			}
		}
		// Place or drain water and issue the command in the same player
		// frame. Both commands must land between one pair of play-time scores.
		for _, wet := range []bool{false, true} {
			from, to := "air", "water"
			var want int8 = 1
			if wet {
				from, to = to, from
				want = 0
			}
			for attempt := 0; attempt < 5; attempt++ {
				p.command("setblock 8 -51 0 " + from)
				p.command("tp @s 8.5 -51 0.5 90 0")
				wait()
				movingBorderReply(t, p.command("execute if block 8 -51 0 "+from), "commands.execute.conditional.pass")
				wait()
				var replies []conformance.Packet
				observe := func(q conformance.Packet) {
					watch(q)
					if q.ID == server.IDPlaySystemChatCB {
						replies = append(replies, q)
					}
				}
				first := p.requestQuery(c.EntityID)
				if err := c.Command("setblock 8 -51 0 " + to); err != nil {
					t.Fatal(err)
				}
				sendRidingJumpBB(p, 0, 6, 0)
				last := p.requestQuery(c.EntityID)
				pre := p.queryReply(first, observe)
				begin := score
				start := p.queryReply(last, observe)
				after := score
				p.serial++
				if err := compactSaveFence(p.ctx, c, fmt.Sprintf("water-edit-%d", p.serial), observe); err != nil {
					t.Fatal(err)
				}
				movingBorderReply(t, replies, "commands.setblock.success")
				wait()
				end := query()
				if end["FallFlying"] == int8(1) {
					sendRidingJumpBB(p, 0, 6, 0)
					wait()
				}
				if begin == after {
					if pre["OnGround"] != int8(0) || pre["FallFlying"] != int8(0) || start["FallFlying"] != want || end["FallFlying"] != want {
						t.Fatalf("%s to %s on frame %d ground %v glide %v/%v/%v, want 0/%d/%d", from, to, begin, pre["OnGround"], pre["FallFlying"], start["FallFlying"], end["FallFlying"], want, want)
					}
					break
				}
				if attempt == 4 {
					t.Fatalf("%s to %s never fit in a single player frame", from, to)
				}
			}
		}
		// A dry move can sample a new contact immediately. The previous
		// contact survives an exit until the next player step. Teleports
		// in the same frame are a grounded control.
		p.command("fill 7 -52 -1 12 -49 1 air")
		movingBorderReply(t, p.command("setblock 9 -51 0 water"), "commands.setblock.success")
		for _, row := range []struct {
			src, dst float64
			tp       bool
			want     int8
		}{
			{8.5, 9.5, false, 0}, {9.5, 8.5, false, 0}, {8.5, 8.7009, false, 1}, {8.5, 8.7011, false, 0}, {9.5, 8.7009, false, 0},
			{8.5, 9.5, true, 0}, {9.5, 8.5, true, 0}, {8.5, 8.5, false, 1}, {9.5, 9.5, false, 0},
		} {
			for attempt := range 5 {
				movingBorderReply(t, p.command(fmt.Sprintf("tp @s %g -51 0.5 90 0", row.src)), "commands.teleport.success.location.single")
				wait()
				first := p.requestQuery(c.EntityID)
				if row.tp {
					if err := c.Command(fmt.Sprintf("tp @s %g -51 0.5 90 0", row.dst)); err != nil {
						t.Fatal(err)
					}
				} else {
					var b protocol.Buffer
					b.Double(row.dst)
					b.Double(-51)
					b.Double(.5)
					b.Bool(false)
					sendChatWirePacket(t, c, server.IDPlayMovePosSB, b.Bytes())
				}
				arrival := p.requestQuery(c.EntityID)
				sendRidingJumpBB(p, 0, 6, 0)
				last := p.requestQuery(c.EntityID)
				pre := p.queryReply(first, watch)
				left := score
				moved := p.queryReply(arrival, watch)
				start := p.queryReply(last, watch)
				right := score
				wait()
				end := query()
				if end["FallFlying"] == int8(1) {
					sendRidingJumpBB(p, 0, 6, 0)
					wait()
				}
				wantPos := []any{row.dst, float64(-51), float64(.5)}
				arrived, _ := moved["Pos"].(nbt.List)
				final, _ := end["Pos"].(nbt.List)
				if !slices.Equal(final.Items, wantPos) {
					t.Fatalf("move %v never reached the destination, ended at %v", row, final)
				}
				// A teleport command can execute after the player query even on
				// the same play-time score. Only measure an action preceded by
				// a receipt at the destination. Movement packets run in order.
				old := []any{row.src, float64(-51), float64(.5)}
				if left != right || row.tp && slices.Equal(arrived.Items, old) {
					if attempt == 4 {
						t.Fatalf("move %v never preceded deployment in one player frame, receipt %v at %d..%d", row, arrived, left, right)
					}
					continue
				}
				pos, _ := start["Pos"].(nbt.List)
				var ground int8
				if row.tp {
					ground = 1
				}
				if !slices.Equal(arrived.Items, wantPos) || moved["FallFlying"] != int8(0) || !slices.Equal(pos.Items, wantPos) || start["OnGround"] != ground || pre["FallFlying"] != int8(0) || start["FallFlying"] != row.want || end["FallFlying"] != row.want {
					t.Fatalf("move %v on frame %d position %v ground %v glide %v/%v/%v", row, left, pos.Items, start["OnGround"], pre["FallFlying"], start["FallFlying"], end["FallFlying"])
				}
				break
			}
		}
	})
}
