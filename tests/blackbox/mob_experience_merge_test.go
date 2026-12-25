//go:build blackbox

package blackbox

import (
	"fmt"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/server"
)

type experienceStack struct{ value, count, age int }

func queryMobOrbs(p *mobAirProbe, tag string, watch func(conformance.Packet)) []experienceStack {
	t, c := p.t, p.client
	t.Helper()
	if err := c.Command("execute as @e[type=minecraft:experience_orb] run data get entity @s"); err != nil {
		t.Fatal(err)
	}
	var orbs []experienceStack
	if err := compactSaveFence(p.ctx, c, "xp-"+tag, func(pkt conformance.Packet) {
		if watch != nil {
			watch(pkt)
		}
		if pkt.ID != server.IDPlaySystemChatCB {
			return
		}
		line := fmt.Sprintf("%#x:%s", pkt.ID, pkt.Data)
		if k, _, ok := componentArgs(line); !ok || k != "commands.data.entity.query" {
			return
		}
		obj, ok := parseSNBT(line)
		n, compound := obj.(map[string]any)
		v, a := hrNum(n["Value"])
		count, b := hrNum(n["Count"])
		age, d := hrNum(n["Age"])
		if !ok || !compound || !a || !b || !d || v < 1 || count < 1 {
			t.Fatalf("invalid %s reward orb %v", tag, obj)
		}
		orbs = append(orbs, experienceStack{int(v), int(count), int(age)})
	}); err != nil {
		t.Fatal(err)
	}
	return orbs
}

// Cover every possible ID residue before causing the award. A reward of
// three is exactly one unit, so the result is independent of the lottery.
func TestMobExperienceMergeParity(t *testing.T) {
	runMobAirProbe(t, "OrbNeighbors", func(p *mobAirProbe) {
		t, c := p.t, p.client
		movingBorderReply(t, p.command("gamemode survival"), "commands.gamemode.success.self")
		ty, _ := server.EntityTypeID("experience_orb")
		for i, row := range []struct {
			x, y, z float64
			value   int
			merge   bool
		}{
			{9.249, -60, 2.5, 3, true}, {9.25, -60, 2.5, 3, false}, {8.5, -60.999, 2.5, 3, true}, {8.5, -61, 2.5, 3, false}, {8.5, -59.501, 2.5, 3, true}, {8.5, -59.5, 2.5, 3, false}, {8.5, -60, 2.5, 1, false},
		} {
			label := fmt.Sprintf("neighbors-%d", i)
			buckets := map[int32]bool{}
			used := 0
			for len(buckets) < 40 && used < 100 {
				n := 40
				if used > 0 {
					n = 10
				}
				for range n {
					if err := c.Command(fmt.Sprintf("summon experience_orb %.3f %.3f %.3f {Value:%d,Count:2,Age:79s,NoGravity:1b}", row.x, row.y, row.z, row.value)); err != nil {
						t.Fatal(err)
					}
				}
				used += n
				if err := compactSaveFence(p.ctx, c, fmt.Sprintf("%s-seed-%d", label, used), func(f conformance.Packet) {
					if f.ID != server.IDPlaySpawnEntity {
						return
					}
					spawn, ok := dfDecodeSpawn(f.Data)
					if !ok {
						t.Fatal("invalid spawn")
					}
					if spawn.typ == ty {
						buckets[spawn.eid%40] = true
					}
				}); err != nil {
					t.Fatal(err)
				}
			}
			if len(buckets) != 40 {
				t.Fatalf("only %d buckets in %d spawns", len(buckets), used)
			}
			tag := fmt.Sprintf("reward%d", i)
			movingBorderReply(t, p.command("summon endermite 8.5 -60 2.5 {Tags:[\""+tag+"\"],NoAI:1b,PersistenceRequired:1b}"), "commands.summon.success")
			added := 0
			watch := func(f conformance.Packet) {
				if f.ID != server.IDPlaySpawnEntity {
					return
				}
				spawn, ok := dfDecodeSpawn(f.Data)
				if !ok {
					t.Fatal("invalid spawn")
				}
				if spawn.typ == ty {
					added++
				}
			}
			notePowerCommand(t, p.ctx, c, "damage @e[tag="+tag+",limit=1] 1000 minecraft:player_attack by @s", "commands.damage.success", label+"-hit", watch)
			stacks := queryMobOrbs(p, label, watch)
			histogram := map[experienceStack]int{}
			for _, v := range stacks {
				histogram[v]++
			}
			t.Logf("row=%d used=%d added=%d histogram=%v", i, used, added, histogram)
			before := experienceStack{row.value, 2, 79}
			if row.merge {
				if added != 0 || len(stacks) != used || histogram[before] != used-1 || histogram[experienceStack{3, 3, 0}] != 1 {
					t.Fatalf("expected one merge in row %d: %v, added %d", i, histogram, added)
				}
			} else if added != 1 || len(stacks) != used+1 || histogram[before] != used || histogram[experienceStack{3, 1, 0}] != 1 {
				t.Fatalf("expected new orb in row %d: %v, added %d", i, histogram, added)
			}
			p.command("kill @e[type=minecraft:experience_orb]")
		}
	})
}
