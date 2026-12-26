//go:build blackbox

package blackbox

import (
	"fmt"
	"strings"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Compare three independent observations of each summon. The client
// needs the same UUID in the spawn and in the saved record. A rejected
// duplicate must produce neither a second spawn nor a second match.
func TestSummonUUIDParity(t *testing.T) {
	withRelationPair(t, func(t *testing.T, d *combatClock, _ *conformance.PlayClient) {
		const summoned = "commands.summon.success"
		const duplicate = "commands.summon.failed.uuid"
		const one = "commands.execute.conditional.pass_count"
		const timeKey = "uuid_clock"
		d.command("scoreboard objectives add "+timeKey+" minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
		d.waitForPlayerClock(timeKey)
		run := func(cmd string, key string) {
			t.Helper()
			relReplies(t, d, cmd, key)
		}
		expected := map[string]string{}
		spawned := map[string][]int32{}
		runtime := map[int32]string{}
		prior := d.observe
		d.observe = func(f conformance.Packet) {
			if prior != nil {
				prior(f)
			}
			if f.ID != server.IDPlaySpawnEntity {
				return
			}
			r := protocol.NewPacketReader(f.Data)
			id, a := r.VarInt()
			u, b := r.UUID()
			typ, c := r.VarInt()
			if a != nil || b != nil || c != nil || id <= 0 {
				t.Fatal("invalid summon spawn")
			}
			key := giveUUIDArray(u)
			kind, ok := server.EntityTypeName(typ)
			if !ok {
				t.Fatalf("unknown spawn type %d", typ)
			}
			if prev := runtime[id]; prev != "" && prev != key {
				t.Fatalf("runtime ID %d reused for %s and %s", id, prev, key)
			}
			runtime[id] = key
			if want, known := expected[key]; known && kind != want {
				t.Fatalf("spawn %s has kind %s, want %s", key, kind, want)
			}
			spawned[key] = append(spawned[key], id)
		}
		for i, kind := range []string{"oak_boat", "bamboo_raft", "cherry_chest_boat", "bamboo_chest_raft", "minecart", "chest_minecart", "hopper_minecart", "tnt_minecart", "cow", "area_effect_cloud", "firework_rocket", "tnt", "arrow", "egg", "small_fireball", "fireball", "evoker_fangs", "item", "armor_stand", "end_crystal"} {
			key := fmt.Sprintf("[I;1,-4,99,%d]", 801+i)
			expected[key] = kind
			base := ""
			switch kind {
			case "item":
				base = `PickupDelay:30000s,Item:{id:"minecraft:stone",count:1},`
			case "firework_rocket":
				base = "LifeTime:800,"
			}
			tail := " -59 8 {NoGravity:1b,NoAI:1b," + base + "UUID:" + key + "}"
			run("summon "+kind+" 6"+tail, summoned)
			sel := "@e[type=" + kind + ",limit=1]"
			relData(t, d, "data get entity "+sel+" UUID", key)
			run("summon "+kind+" 7"+tail, duplicate)
			run("execute if entity @e[type="+kind+"]", one)
		}
		run("summon minecart 6 -59 8 {UUID:[I;1,-4,99,801]}", duplicate)
		run("summon cow 6 -59 8 {NoAI:1b,UUID:[I;1,-4,99,802]}", duplicate)
		run("summon oak_boat 6 -59 8 {UUID:[I;1,-4,99,809]}", duplicate)
		run("summon oak_boat 6 -59 8 {UUID:"+relPlayerUUID("RelGuest")+"}", duplicate)
		for i, tc := range []struct{ raw, canonical string }{
			{"[I;0,0,0,0]", "[I;0,0,0,0]"}, {"[I;1,2,3,4]", "[I;1,2,3,4]"},
			{"[I;1,2,3,5,6]", "[I;1,2,3,5]"}, {"[1,2,3,6]", "[I;1,2,3,6]"},
			{"[L;1L,2L,3L,7L]", "[I;1,2,3,7]"}, {"[1,2,3]", ""},
			{`"00000001-0000-0002-0000-000300000008"`, ""}, {"1", ""}, {"[I;1,2,3]", ""},
			{"[B;1b,2b,3b,9b]", "[I;1,2,3,9]"},
		} {
			tag := fmt.Sprintf("RID%d", i)
			run("summon oak_boat 7 -59 8 {Tags:["+tag+"],UUID:"+tc.raw+"}", summoned)
			data := relReplies(t, d, "data get entity @e[tag="+tag+",limit=1] UUID", "commands.data.entity.query")[0]
			if len(data) != 2 {
				t.Fatalf("missing %s UUID", tag)
			}
			got := strings.ReplaceAll(mobKBComponentTextBB(data[1]), " ", "")
			if tc.canonical != "" {
				if got != tc.canonical {
					t.Fatalf("%s -> %s, want %s", tc.raw, got, tc.canonical)
				}
			} else if !strings.HasPrefix(got, "[I;") || got == "[I;1,2,3,8]" || got == "[I;1,2,3,0]" {
				t.Fatalf("malformed %s produced %s", tc.raw, got)
			}
			if expected[got] != "" {
				t.Fatalf("reused UUID %s", got)
			}
			expected[got] = "oak_boat"
		}
		d.waitPlayerFrames(timeKey, 3)
		for uuid, kind := range expected {
			if ids := spawned[uuid]; len(ids) != 1 {
				t.Errorf("%s %s spawns %v, want one", kind, uuid, ids)
			}
		}
	})
}
func TestSummonUUIDLifetimeParity(t *testing.T) {
	withRelationPair(t, func(t *testing.T, d *combatClock, _ *conformance.PlayClient) {
		const ok = "commands.summon.success"
		const blocked = "commands.summon.failed.uuid"
		const key = "[I;77,66,555,12345]"
		const other = " 7 -59 8 {NoAI:1b,NoGravity:1b,Tags:[Second],UUID:" + key + "}"
		run := func(cmd, expected string) {
			t.Helper()
			relReplies(t, d, cmd, expected)
		}
		run("summon cow 7 -59 8 {NoAI:1b,NoGravity:1b,Tags:[First],UUID:"+key+"}", ok)
		for _, tc := range []struct{ mode, kind string }{{"success", "oak_boat"}, {"result", "pig"}} {
			run("execute store "+tc.mode+" score #"+tc.mode+" branch run summon "+tc.kind+other, blocked)
			args := relReplies(t, d, "scoreboard players get #"+tc.mode+" branch", "commands.scoreboard.players.get.success")
			if got := d.playerScoreValue("branch", args[0]); got != 0 {
				t.Fatalf("duplicate %s %d, want 0", tc.mode, got)
			}
		}
		run("execute if entity @e[tag=Second]", "commands.execute.conditional.fail")
		run("execute if entity @e[tag=First]", "commands.execute.conditional.pass_count")
		run("summon oak_boat 7 -59 8 {UUID:[I;0,0,0,0]}", ok)
		run("summon minecart 7 -59 8 {UUID:[I;0,0,0,0]}", blocked)
		run("kill @e[tag=First]", "commands.kill.success.single")
		run("summon wolf"+other, blocked)
		d.advance(19)
		run("summon pig"+other, blocked)
		d.advance(1)
		run("summon cat"+other, ok)
		run("execute if entity @e[tag=Second]", "commands.execute.conditional.pass_count")
		relData(t, d, "data get entity @e[tag=Second,limit=1] UUID", key)
		run("summon marker 7 -59 8 {UUID:[I;1,2,3,97]}", ok)
		relData(t, d, "data get entity @e[type=marker,limit=1] UUID", "[I;1,2,3,97]")
		run("summon marker 7 -59 8 {UUID:[I;1,2,3,97]}", blocked)
	})
}
