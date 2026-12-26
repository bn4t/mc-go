//go:build blackbox

package blackbox

import (
	"fmt"
	"slices"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Include command feedback so a silent hit, an ignored command and a
// rejected hit have distinct outcomes. Preserve packet order with health.
type playerRuleHits []string

func (events *playerRuleHits) watch(q conformance.Packet) {
	switch q.ID {
	case server.IDPlayDamageEvent, server.IDPlaySetHealth, server.IDPlaySyncPos:
		*events = append(*events, fmt.Sprintf("%x:%x", q.ID, q.Data))
	case server.IDPlaySystemChatCB:
		key, _, _ := componentArgs(fmt.Sprintf("%x:%s", q.ID, q.Data))
		if key == "commands.damage.invulnerable" || key == "commands.damage.success" {
			*events = append(*events, key)
		}
	}
}

func playerRuleHitPackets(eid, kind int32, health float32, command bool) playerRuleHits {
	var event, update protocol.Buffer
	event.VarInt(eid)
	event.VarInt(kind)
	event.VarInt(0)
	event.VarInt(0)
	event.Bool(false)
	update.Float(health)
	update.VarInt(20)
	update.Float(5)
	out := playerRuleHits{fmt.Sprintf("%x:%x", server.IDPlayDamageEvent, event.Bytes())}
	if command {
		out = append(out, "commands.damage.success")
	}
	return append(out, fmt.Sprintf("%x:%x", server.IDPlaySetHealth, update.Bytes()))
}

func TestPlayerDamageRulesParity(t *testing.T) {
	runMobAirProbe(t, "RuleFall", func(p *mobAirProbe) {
		t, c := p.t, p.client
		p.command("difficulty normal")
		p.command("gamemode survival")
		p.command("gamerule minecraft:natural_health_regeneration false")
		enableInventoryClock(p.entityReachProbe)
		clock := &combatClock{t: t, peer: c, age: p.start}
		clock.waitPlayerFrames("ShopClock", 65)
		rows := []struct {
			group, kind string
			id          int32
		}{
			{"fall", "fall", 10}, {"fall", "ender_pearl", 8}, {"fall", "stalagmite", 39},
			{"fire", "in_fire", 21}, {"fire", "campfire", 3}, {"fire", "on_fire", 31},
			{"fire", "lava", 24}, {"fire", "hot_floor", 20}, {"fire", "sulfur_cube_hot", 42},
			{"fire", "unattributed_fireball", 47}, {"fire", "fireball", 14},
			{"drowning", "drown", 6}, {"freeze", "freeze", 17},
			{"", "fly_into_wall", 16}, {"", "lightning_bolt", 25}, {"", "fireworks", 15}, {"", "dry_out", 7},
		}
		rule := func(group string, on bool) {
			t.Helper()
			movingBorderReply(t, p.command(fmt.Sprintf("gamerule minecraft:%s_damage %t", group, on)), "commands.gamerule.set")
		}
		for _, g := range []string{"fall", "fire", "drowning", "freeze"} {
			rule(g, false)
		}
		health := float32(20)
		// Keep all unrelated rules disabled. Wait out damage cooldowns before
		// checking a rejection so invulnerability frames cannot make it pass.
		for _, row := range rows {
			clock.waitPlayerFrames("ShopClock", 12)
			for _, hit := range []bool{false, true} {
				if !hit && row.group == "" {
					continue
				}
				if hit && row.group != "" {
					rule(row.group, true)
				}
				var events playerRuleHits
				for _, q := range capturePlayCommand(t, c, "damage @s 1 minecraft:"+row.kind, server.IDPlaySetHealth, server.IDPlayDamageEvent) {
					events.watch(q)
				}
				waitInventoryFrames(p.entityReachProbe, events.watch)
				live := p.query(c.EntityID, events.watch)
				want := playerRuleHits{"commands.damage.invulnerable"}
				if hit {
					health--
					want = playerRuleHitPackets(c.EntityID, row.id, health, true)
				}
				if live["Health"] != health || !slices.Equal(events, want) {
					t.Fatalf("%s allowed=%t: health %v, events %v, want %v %v", row.kind, hit, live["Health"], events, health, want)
				}
				if hit && row.group != "" {
					rule(row.group, false)
				}
			}
		}
	})
}

func TestPlayerDamageRuleLandingParity(t *testing.T) {
	runMobAirProbe(t, "DropTrace", func(p *mobAirProbe) {
		t, c := p.t, p.client
		p.command("difficulty normal")
		p.command("gamemode adventure")
		p.command("gamerule minecraft:natural_health_regeneration false")
		p.command("fill 4 -61 4 14 -61 14 cut_copper")
		p.command("fill 4 -60 4 14 -47 14 air")
		p.command("tp @s 8.5 -60 8.5 -90 5")
		enableInventoryClock(p.entityReachProbe)
		clock := &combatClock{t: t, peer: c, age: p.start}
		clock.command("scoreboard objectives add DropDist minecraft.custom:minecraft.fall_one_cm", "commands.scoreboard.objectives.add.success")
		clock.command("scoreboard players set @s DropDist 0", "commands.scoreboard.players.set.success.single")
		clock.waitPlayerFrames("ShopClock", 65)
		for i, on := range []bool{false, true, false} {
			movingBorderReply(t, p.command(fmt.Sprintf("gamerule minecraft:fall_damage %t", on)), "commands.gamerule.set")
			p.command("tp @s 8.5 -48 8.5 -90 5")
			if pos := entityVectorBB(t, p.query(c.EntityID, nil), "Pos"); pos != [3]float64{8.5, -48, 8.5} {
				t.Fatalf("drop %d start %v", i, pos)
			}
			var events playerRuleHits
			for y := -48; y >= -60; y -= 3 {
				if err := c.Move(8.5, float64(y), 8.5, -90, 5, y == -60); err != nil {
					t.Fatal(err)
				}
			}
			waitInventoryFrames(p.entityReachProbe, events.watch)
			state := p.query(c.EntityID, events.watch)
			dist := clock.playerScore("DropDist")
			health := float32(11)
			if i == 0 {
				health = 20
			}
			var want playerRuleHits
			if on {
				want = playerRuleHitPackets(c.EntityID, 10, health, false)
			}
			pos := entityVectorBB(t, state, "Pos")
			if pos != [3]float64{8.5, -60, 8.5} || state["Health"] != health || state["fall_distance"] != float64(0) || state["OnGround"] != int8(1) || dist != 1200*int64(i+1) || !slices.Equal(events, want) {
				t.Fatalf("drop %d enabled=%t: pos=%v health=%v distance=%T(%v) ground=%v total=%d events=%v, want health=%v events=%v", i, on, pos, state["Health"], state["fall_distance"], state["fall_distance"], state["OnGround"], dist, events, health, want)
			}
			clock.waitPlayerFrames("ShopClock", 12)
		}
	})
}

// The same rules do not make living mobs immune. Use a fresh animal
// for each source so the frozen world cannot mask a hit with hurt time.
func TestPlayerDamageRulesMobControlParity(t *testing.T) {
	runMobAirProbe(t, "RuleCritter", func(p *mobAirProbe) {
		t := p.t
		for i, row := range []struct{ rule, kind string }{{"fall", "fall"}, {"drowning", "drown"}, {"fire", "in_fire"}, {"freeze", "freeze"}} {
			movingBorderReply(t, p.command("gamerule minecraft:"+row.rule+"_damage false"), "commands.gamerule.set")
			tag := fmt.Sprintf("rule_cow%d", i)
			p.spawn(tag, "cow", float64(i*2)+.5, -60, "NoAI:1b")
			id := p.ids[tag]
			if hp := p.query(id, nil)["Health"]; hp != float32(10) {
				t.Fatalf("cow %d initial health %v", id, hp)
			}
			movingBorderReply(t, p.command("damage @e[type=cow,tag="+tag+",limit=1] 1 minecraft:"+row.kind), "commands.damage.success")
			if hp := p.query(id, nil)["Health"]; hp != float32(9) {
				t.Fatalf("cow %d after %s: health %v", id, row.kind, hp)
			}
		}
	})
}
