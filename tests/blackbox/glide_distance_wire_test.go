//go:build blackbox

package blackbox

import (
	"testing"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestGlideDistanceParity(t *testing.T) {
	runMobAirProbe(t, "GlideSteps", func(p *mobAirProbe) {
		t, c := p.t, p.client
		p.command("gamemode survival")
		p.command("fill 4 -61 4 15 -61 13 stone")
		p.command("tp @s 8.5 -60 8.5 0 0")
		enableInventoryClock(p.entityReachProbe)
		clock := &combatClock{t: t, peer: c, age: p.start}
		clock.command("scoreboard objectives add DiveDist minecraft.custom:minecraft.aviate_one_cm", "commands.scoreboard.objectives.add.success")
		clock.command("scoreboard objectives add LiftDist minecraft.custom:minecraft.fly_one_cm", "commands.scoreboard.objectives.add.success")
		clock.command("item replace entity @s armor.chest with elytra", "commands.item.entity.set.success.single")
		move := func(x, y, z float64, ground bool) {
			var b protocol.Buffer
			b.Double(x)
			b.Double(y)
			b.Double(z)
			b.Bool(ground)
			sendChatWirePacket(t, c, server.IDPlayMovePosSB, b.Bytes())
		}
		flight := func(on bool) {
			var flags byte
			if on {
				flags = 2
			}
			sendChatWirePacket(t, c, server.IDPlayPlayerAbilitiesSB, []byte{flags})
		}
		glide := func() { sendRidingJumpBB(p, -99, 6, -3) }
		sample := func(x, y, z float64, ground, gliding, flying int8, dive, lift int64) {
			t.Helper()
			tag := p.query(c.EntityID, nil)
			pos, _ := tag["Pos"].(nbt.List)
			abilities, _ := tag["abilities"].(map[string]any)
			if len(pos.Items) != 3 || pos.Items[0] != x || pos.Items[1] != y || pos.Items[2] != z || tag["OnGround"] != ground || tag["FallFlying"] != gliding || abilities["flying"] != flying {
				t.Fatalf("position %v grounded %v glide %v flight %v, want %v/%v/%v and %d/%d/%d", pos, tag["OnGround"], tag["FallFlying"], abilities["flying"], x, y, z, ground, gliding, flying)
			}
			a, b := clock.playerScore("DiveDist"), clock.playerScore("LiftDist")
			if a != dive || b != lift {
				t.Fatalf("at %v glide/flight %d/%d cm want %d/%d", pos, a, b, dive, lift)
			}
		}
		zero := func() {
			for _, n := range []string{"DiveDist", "LiftDist"} {
				clock.command("scoreboard players set @s "+n+" 0", "commands.scoreboard.players.set.success.single")
			}
		}
		zero()
		move(8.5, -60, 8.5, true)
		clock.waitPlayerFrames("ShopClock", 2)
		move(8.5, -60, 8.5, true)
		sample(8.5, -60, 8.5, 1, 0, 0, 0, 0)
		glide()
		sample(8.5, -60, 8.5, 1, 0, 0, 0, 0)
		move(8.5, -56, 8.5, false)
		glide()
		for i := range 4 {
			move(8.5+float64(i)*.5, -56, 8.5, false)
			sample(8.5+float64(i)*.5, -56, 8.5, 0, 1, 0, int64(i)*50, 0)
			clock.waitPlayerFrames("ShopClock", 1)
		}
		// Include the vertical leg when gliding. The diagonal adds 150 cm
		// and the vertical move adds another 100 cm.
		move(10.5, -55, 9.5, false)
		sample(10.5, -55, 9.5, 0, 1, 0, 300, 0)
		move(10.5, -54, 9.5, false)
		sample(10.5, -54, 9.5, 0, 1, 0, 400, 0)
		move(10.5, -60, 9.5, true)
		clock.waitPlayerFrames("ShopClock", 2)
		// A stationary client still reports ground contact. Place the query
		// directly after that claim so a silent physics frame cannot replace it.
		move(10.5, -60, 9.5, true)
		sample(10.5, -60, 9.5, 1, 0, 0, 400, 0)
		zero()
		movingBorderReply(t, p.command("gamemode creative"), "commands.gamemode.success.self")
		move(10.5, -56, 9.5, false)
		glide()
		sample(10.5, -56, 9.5, 0, 1, 0, 0, 0)
		move(11.5, -56, 9.5, false)
		flight(true)
		clock.waitPlayerFrames("ShopClock", 2)
		sample(11.5, -56, 9.5, 0, 0, 1, 100, 0)
		glide()
		move(12.5, -56, 9.5, false)
		sample(12.5, -56, 9.5, 0, 0, 1, 100, 100)
		flight(false)
		glide()
		move(13.5, -56, 9.5, false)
		sample(13.5, -56, 9.5, 0, 1, 0, 200, 100)
	})
}
