//go:build blackbox

package blackbox

import (
	"fmt"
	"math"
	"slices"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestArmorStandBurnLootParity(t *testing.T) {
	runMobAirProbe(t, "LootRules", func(p *mobAirProbe) {
		t := p.t
		// Disable both generic drop rules. A broken stand still drops its
		// equipment until block_drops is turned off.
		for _, rule := range []string{"mob_drops", "entity_drops"} {
			movingBorderReply(t, p.command("gamerule minecraft:"+rule+" false"), "commands.gamerule.set")
		}
		names := []string{"stick", "feather", "iron_boots", "iron_leggings", "iron_chestplate", "diamond_helmet", "paper", "saddle"}
		counts := []int32{3, 2, 1, 1, 1, 1, 2, 1}
		one := func(i int, extra string, n int, breaks bool) {
			t.Helper()
			raw := `{Tags:["burnloot"],NoGravity:1b,Health:4.5f,Fire:20s,equipment:{head:{id:"minecraft:diamond_helmet",count:1},mainhand:{id:"minecraft:stick",count:3},offhand:{id:"minecraft:feather",count:2},feet:{id:"minecraft:iron_boots",count:1},legs:{id:"minecraft:iron_leggings",count:1},chest:{id:"minecraft:iron_chestplate",count:1},body:{id:"minecraft:paper",count:2},saddle:{id:"minecraft:saddle",count:1}}` + extra + `}`
			x := float64(i*3) - 2.5
			if err := p.client.Command(fmt.Sprintf("summon armor_stand %.1f -60 6.5 %s", x, raw)); err != nil {
				t.Fatal(err)
			}
			id := waitEntityAtBB(t, p.client, "armor_stand", x, -60, 6.5)
			var events, want []string
			var items []dfSpawn
			if breaks {
				want = append(want, "break")
				for range n {
					want = append(want, "drop")
				}
				want = append(want, "remove")
			}
			observe := func(q conformance.Packet) {
				r := protocol.NewPacketReader(q.Data)
				switch q.ID {
				case server.IDPlaySpawnEntity:
					sp, ok := dfDecodeSpawn(q.Data)
					if !ok {
						t.Fatal(q)
					}
					if sp.typ == mustEType(t, "item") {
						if !(math.Abs(sp.x-x) <= .25 && math.Abs(sp.z-6.5) <= .25 && sp.y >= -58.875 && sp.y <= -58.375) {
							t.Errorf("case %d drop outside cell above stand: %+v", i, sp)
						}
						items = append(items, sp)
						events = append(events, "drop")
					}
				case server.IDPlayRemoveEntity:
					num, err := r.VarInt()
					if err != nil {
						t.Fatal(err)
					}
					for range num {
						gone, err := r.VarInt()
						if err != nil {
							t.Fatal(err)
						}
						if gone == id {
							events = append(events, "remove")
						}
					}
				case server.LatestVersion().IDs.PlaySound:
					sound, err := r.VarInt()
					if err != nil {
						t.Fatal(err)
					}
					if sound != 0x52 {
						return
					}
					events = append(events, "break")
					category, _ := r.VarInt()
					sx, _ := r.Int()
					sy, _ := r.Int()
					sz, _ := r.Int()
					volume, _ := r.Float()
					pitch, err := r.Float()
					if err != nil || category != 6 || sx != int32(8*x) || sy != -480 || sz != 52 || volume != 1 || pitch != 1 || r.Remaining() != 8 {
						t.Errorf("case %d bad break sound %x", i, q.Data)
					}
				case server.IDPlayDamageEvent:
					hurt, _ := r.VarInt()
					if hurt == id {
						events = append(events, "damage")
					}
				case server.IDPlayEntityEvent:
					hurt, _ := r.Int()
					if hurt == id {
						events = append(events, "event")
					}
				}
			}
			p.query(id, observe)
			p.stepWatching(2, observe)
			noteUseFence(t, p.ctx, p.client, fmt.Sprintf("loot%d", i), observe)
			if !slices.Equal(events, want) {
				t.Fatalf("case %d events %v, want %v", i, events, want)
			}
			if !breaks {
				row := p.query(id, observe)
				if row["Health"] != float32(4.5) || row["Fire"] != int16(18) || row["HurtTime"] != int16(0) {
					t.Errorf("case %d protected stand %v", i, row)
				}
			}
			for j, item := range items {
				row := p.query(item.eid, observe)
				stack, _ := row["Item"].(map[string]any)
				if stack["id"] != "minecraft:"+names[j] || stack["count"] != counts[j] || row["PickupDelay"] != int16(9) || row["Age"] != int16(1) {
					t.Errorf("case %d slot %d got %v pickup %T %v age %v", i, j, stack, row["PickupDelay"], row["PickupDelay"], row["Age"])
				}
				pos := entityVectorBB(t, row, "Pos")
				motion := entityVectorBB(t, row, "Motion")
				if pos[1] != item.y+.16 || motion[1] != .1568000030517578 || !(math.Abs(pos[0]-item.x) <= .1 && math.Abs(pos[2]-item.z) <= .1) {
					t.Errorf("case %d slot %d first tick from %+v to %v velocity %v", i, j, item, pos, motion)
				}
			}
		}
		one(0, ",Small:1b,ShowArms:1b,DisabledSlots:31,Silent:1b", len(names), true)
		movingBorderReply(t, p.command("gamerule minecraft:block_drops false"), "commands.gamerule.set")
		one(1, "", 0, true)
		one(2, ",Invisible:1b", 0, false)
		one(3, ",Marker:1b", 0, false)
		one(4, ",Invulnerable:1b", 0, false)
		one(5, `,active_effects:[{id:"minecraft:invisibility",duration:200,amplifier:0b}]`, 0, true)
	})
}
