//go:build blackbox

package blackbox

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"mc-go/conformance"
)

// Compare the complete styled value, including list separators and the
// compound key order. Only the entity name argument is outside this check.
func TestPassengerQueryOrderParity(t *testing.T) {
	type row struct {
		cmd   string
		value any
	}
	var oracle []row
	withRelationPair(t, func(t *testing.T, d *combatClock, _ *conformance.PlayClient) {
		var rows []row
		query := func(cmd string, checks ...string) string {
			t.Helper()
			args := relReplies(t, d, cmd, "commands.data.entity.query")[0]
			if len(args) != 2 {
				t.Fatalf("%s returned %v", cmd, args)
			}
			value := mobKBComponentTextBB(args[1])
			for _, check := range checks {
				if !strings.Contains(value, check) {
					t.Fatalf("%s missing %q in %q", cmd, check, value)
				}
			}
			rows = append(rows, row{cmd, args[1]})
			return value
		}
		for i, kind := range []string{"cow", "pig", "sheep", "wolf", "horse", "cat", "donkey", "zombie", "skeleton", "creeper", "parrot"} {
			tag := fmt.Sprintf("Probe%d", i)
			uid := fmt.Sprintf("[I; 91, 1, 3, %d]", i)
			cmd := fmt.Sprintf("summon oak_boat 7 -59 8 {Tags:[%s],NoGravity:1b,UUID:[I;91,2,6,%d],Passengers:[{id:%s,UUID:%s,Tags:[%sK],NoAI:1b}]}", tag, i, kind, uid, tag)
			relReplies(t, d, cmd, "commands.summon.success")
			sel := "@e[tag=" + tag + ",limit=1]"
			get := "data get entity " + sel
			rider := query(get+" Passengers[0]", `id: "minecraft:`+kind+`"`, uid, `Tags: ["`+tag+`K"]`, "Invulnerable: 0b", "FallFlying: 0b")
			if i == 0 && !strings.Contains(rider, "Invulnerable: 0b, FallFlying: 0b, ForcedAge: 0") {
				t.Fatalf("wrong collision order %s", rider)
			}
			if all := query(get + " Passengers[]"); all != rider {
				t.Fatalf("wildcard got %s want %s", all, rider)
			}
			if list := query(get + " Passengers"); list != "["+rider+"]" {
				t.Fatalf("list got %s want [%s]", list, rider)
			}
			query(get, "Passengers: ["+rider+"]")
			query("execute as "+sel+" on passengers run data get entity @s", uid)
		}
		relReplies(t, d, "summon pig 5 -59 7 {NoAI:1b,Tags:[RootTree],UUID:[I;1,2,4,6],Passengers:[{id:cow,NoAI:1b,Tags:[P],UUID:[I;1,2,4,7],Passengers:[{id:sheep,NoAI:1b,Tags:[Leaf],UUID:[I;1,2,4,8]}]}]}", "commands.summon.success")
		const root = "data get entity @e[tag=RootTree,limit=1]"
		const child = root + " Passengers[0]"
		const leaf = child + ".Passengers[0]"
		record := query(leaf, `id: "minecraft:sheep"`, "[I; 1, 2, 4, 8]")
		query(child+".Passengers", "["+record+"]")
		seat := query(child, `id: "minecraft:cow"`, "Passengers: ["+record+"]")
		query(root+" Passengers", "["+seat+"]")
		query(root, "Passengers: ["+seat+"]")
		query(leaf+".Tags", `["Leaf"]`)
		query(child+".Tags", `["P"]`)
		query(child+".Brain", "{memories: {}}")
		query(child+".UUID", "[I; 1, 2, 4, 7]")
		if len(rows) != 64 {
			t.Fatalf("incomplete capture %d", len(rows))
		}
		if strings.HasSuffix(t.Name(), "/vanilla") {
			oracle = rows
			return
		}
		if len(oracle) == 0 {
			t.Fatal("run both servers for the component comparison")
		}
		for i, r := range rows {
			if !reflect.DeepEqual(r, oracle[i]) {
				t.Errorf("%s got %s want %s", r.cmd, mobKBComponentTextBB(r.value), mobKBComponentTextBB(oracle[i].value))
			}
		}
	})
}
