//go:build blackbox

package blackbox

import (
	"fmt"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Every body approaches the ground from y=-59.875 with the same velocity.
// Check the landing packet byte-for-byte, including a silent threshold,
// and the independently stored health after the last fraction of a block.
func TestMobLandingParticlesParity(t *testing.T) {
	runMobAirProbe(t, "LandingDust", func(p *mobAirProbe) {
		t, c := p.t, p.client
		type landing struct {
			label            string
			id               int32
			hp               float32
			count            int32
			particle, damage bool
		}
		var lanes []*landing
		dust := map[string]*landing{}
		byID := map[int32]*landing{}
		spawn := func(kind string, x, z, dist float64, extra string, hp float32, count, state int32, pos [3]float64) string {
			t.Helper()
			tag := fmt.Sprintf("dust%d", len(lanes))
			if extra != "" {
				extra = "," + extra
			}
			cmd := fmt.Sprintf("summon %s %g -59.875 %g {Tags:[%q],Motion:[0d,-1d,0d],fall_distance:%gd,Silent:1b,PersistenceRequired:1b%s}", kind, x, z, tag, dist, extra)
			if err := c.Command(cmd); err != nil {
				t.Fatal(err)
			}
			id := waitEntityAtBB(t, c, kind, x, -59.875, z)
			body := &landing{label: cmd, id: id, hp: hp, count: count}
			lanes = append(lanes, body)
			byID[id] = body
			if count > 0 {
				var b protocol.Buffer
				b.Short(0)
				for _, coord := range pos {
					b.Double(coord)
				}
				for range 3 {
					b.Float(0)
				}
				b.Float(.15)
				b.Int(count)
				b.VarInt(1)
				b.VarInt(state)
				dust[string(b.Bytes())] = body
			}
			return "@e[tag=" + tag + ",limit=1]"
		}
		for i, d := range []struct {
			distance float64
			count    int32
			hp       float32
		}{
			{0, 0, 10}, {3.875, 0, 9}, {3.999998999, 0, 9}, {3.999999, 40, 9}, {4.9, 40, 8}, {4.999999, 50, 8},
			{7.559544861316681, 70, 6}, {12, 120, 1}, {37, 370, 0}, {38, 375, 0}, {1e9, 375, 0},
		} {
			x := float64(i*2) - 5.75
			spawn("pig", x, 2.75, d.distance, "", d.hp, d.count, 9, [3]float64{x, -60, 2.75})
		}
		for i, row := range []struct {
			block string
			x, z  float64
			hp    float32
			state int32
			point [3]float64
		}{
			{"honey_block", -7.5, 4.5, 10, 21816, [3]float64{-7.5, -60.0625, 4.5}},
			{"honey_block", -4.5, 4.75, 6, 9, [3]float64{-4.5, -60, 5}},
			{"honey_block", -1.375, 4.75, 6, 9, [3]float64{-1.4166666666666667, -60, 5}},
			{"honey_block", 1.95, 4.5, 6, 9, [3]float64{2, -60, 4.5}},
			{"oak_slab", 4.5, 4.5, 6, 13333, [3]float64{4.5, -60.5, 4.5}},
			{"oak_slab", 7.5, 4.75, 6, 9, [3]float64{7.5, -60, 5}},
			{"oak_slab", 10.625, 4.75, 6, 9, [3]float64{10.583333333333334, -60, 5}},
			{"slime_block", 13.5, 4.5, 10, 12532, [3]float64{13.5, -60, 4.5}},
			{"hay_block", 16.5, 4.5, 10, 12894, [3]float64{16.5, -60, 4.5}},
			{"dirt_path", 19.5, 4.75, 6, 9, [3]float64{19.5, -60, 5}},
			{"farmland", 22.5, 4.75, 6, 9, [3]float64{22.5, -60, 5}},
		} {
			movingBorderReply(t, p.command(fmt.Sprintf("setblock %d -61 4 %s", i*3-8, row.block)), "commands.setblock.success")
			spawn("pig", row.x, row.z, 7.25, "", row.hp, 70, row.state, row.point)
		}
		for i, row := range []struct {
			safe  float64
			count int32
			hp    float32
		}{
			{0, 100, 3}, {.25, 100, 3}, {.5, 90, 4}, {2.25, 80, 5}, {4.25, 60, 7}, {6.25, 40, 9}, {6.26, 0, 9}, {8, 0, 10},
		} {
			x := float64(i*2) - 10.25
			spawn("pig", x, 8.75, 7.25, fmt.Sprintf("attributes:[{id:'minecraft:safe_fall_distance',base:%gd}]", row.safe), row.hp, row.count, 9, [3]float64{x, -60, 8.75})
		}
		const rawJump = "active_effects:[{id:'minecraft:jump_boost',duration:200,amplifier:1b}]"
		for i, row := range []struct {
			extra  string
			count  int32
			hp     float32
			action string
		}{
			{rawJump, 70, 6, ""},
			{"", 50, 8, "give"},
			{"", 70, 6, "merge"},
			{"Invulnerable:1b", 70, 10, ""},
			{"attributes:[{id:'minecraft:fall_damage_multiplier',base:0d}]", 70, 10, ""},
			{"active_effects:[{id:'minecraft:slow_falling',duration:100}]", 0, 10, ""},
			{rawJump + ",attributes:[{id:'minecraft:safe_fall_distance',base:4d}]", 60, 7, ""},
			{"", 70, 6, "remove"},
			{rawJump, 40, 9, "upgrade"},
		} {
			x := float64(i*3) - 4.5
			sel := spawn("pig", x, 10.5, 7.25, row.extra, row.hp, row.count, 9, [3]float64{x, -60, 10.5})
			switch row.action {
			case "give", "remove", "upgrade":
				level := 1
				if row.action == "upgrade" {
					level = 2
				}
				movingBorderReply(t, p.command(fmt.Sprintf("effect give %s jump_boost 30 %d true", sel, level)), "commands.effect.give.success.single")
				if row.action == "remove" {
					movingBorderReply(t, p.command("attribute "+sel+" safe_fall_distance modifier remove minecraft:effect.jump_boost"), "commands.attribute.modifier.remove.success")
				}
			case "merge":
				movingBorderReply(t, p.command("data merge entity "+sel+" {"+rawJump+"}"), "commands.data.entity.modified")
			}
		}
		for i, row := range []struct {
			kind  string
			count int32
			hp    float32
		}{
			{"zombie", 70, 16}, {"armor_stand", 70, 20}, {"iron_golem", 70, 100}, {"chicken", 70, 4}, {"blaze", 70, 20}, {"camel", 40, 32},
		} {
			x := float64(i*3) + 3.5
			spawn(row.kind, x, 14.5, 7.25, "", row.hp, row.count, 9, [3]float64{x, -60, 14.5})
		}
		observe := func(q conformance.Packet) {
			switch q.ID {
			case server.LatestVersion().IDs.PlayLevelParticles:
				if len(q.Data) < 47 || q.Data[46] != 1 {
					return
				}
				who := dust[string(q.Data)]
				if who == nil {
					t.Errorf("unexpected block particle %x", q.Data)
					return
				}
				if who.particle || who.damage {
					t.Errorf("duplicate or late particle for %s", who.label)
				}
				who.particle = true
			case server.IDPlayDamageEvent:
				id, err := protocol.NewPacketReader(q.Data).VarInt()
				if err != nil {
					t.Fatal(err)
				}
				if who := byID[id]; who != nil {
					who.damage = true
				}
			}
		}
		p.stepWatching(1, observe)
		for _, who := range lanes {
			data := p.query(who.id, observe)
			if hp := data["Health"]; hp != who.hp {
				t.Errorf("%s health %v, want %g", who.label, hp, who.hp)
			}
		}
		for _, who := range lanes {
			if who.particle != (who.count > 0) {
				t.Errorf("%s saw dust %t, want count %d", who.label, who.particle, who.count)
			}
		}
		t.Logf("%d living bodies with %d distinct block particle payloads", len(lanes), len(dust))
	})
}
