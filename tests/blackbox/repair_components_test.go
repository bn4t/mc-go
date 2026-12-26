package blackbox

import (
	"fmt"
	"slices"
	"testing"

	"mc-go/internal/server"
)

type repairTableCase struct {
	name, left, right string
	cursor            string // captured slot bytes on pickup, empty for a refusal
}

// Carry the two inputs to adjacent cells, lift the result, then store
// it. The raw cursor patch also pins component order and explicit zero.
func TestRepairComponentTableParity(t *testing.T) {
	const pick = "stone_pickaxe"
	const worn = pick + "[damage=100]"
	const large = pick + "[max_damage=247,damage=229]"
	const small = pick + "[damage=91,max_damage=93]"
	const stackable = pick + "[!max_damage,max_stack_size=2,damage=80]"
	const first = "stick[max_damage=50,max_stack_size=1,damage=49]"
	const second = "stick[max_stack_size=1,max_damage=100,damage=88]"
	cases := []repairTableCase{
		{"regular", pick + "[damage=80]", worn, "01b7070100032b"},
		{"stack", stackable + " 2", worn, ""},
		{"missing-max", stackable, worn, ""},
		{"missing-damage", worn, pick + "[!damage]", ""},
		{"shorter", small, worn, "01b7070100035c"},
		{"longer", large, worn, "01b707020002f70103ba01"},
		{"unbreakable", pick + "[unbreakable={},damage=124]", worn, "01b70701000357"},
		{"mixed", small, large, "01b707020002f70103d701"},
		{"reversed", large, small, "01b707020002f70103d701"},
		{"bounded", pick + "[damage=255]", worn, "01b7070100035e"},
		{"stick", first, second, "01ce07020002640352"},
		{"explicit-zero", first, "stick[max_stack_size=1,max_damage=100,damage=0]", "01ce07020002640300"},
		{"absent-on-stick", first, "stick[max_stack_size=1,max_damage=100]", ""},
		{"lower-max", pick + "[max_damage=50,damage=49]", pick + "[max_damage=50,damage=49]", "01b70702000232032e"},
		{"bonus-overflow", pick + "[max_damage=2147483647,damage=2147483646]", pick + "[max_damage=2147483647,damage=2147483646]", "01b707020002ffffffff0703e9a3e1f507"},
		{"sum-overflow", pick + "[max_damage=2147483647]", pick + "[max_damage=2147483647]", "01b707020002ffffffff0703eda3e1f507"},
		{"both-curses", pick + "[damage=200,max_damage=400,unbreakable={},enchantments={\"minecraft:binding_curse\":1}]", pick + "[max_damage=375,damage=230,enchantments={\"minecraft:vanishing_curse\":1}]", "01b707030002900303230d0202012901"},
	}
	names := make([]string, len(cases))
	for i := range cases {
		names[i] = fmt.Sprint("Tool", i)
	}
	tg := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(names...)}, nil)
	defer tg.cleanup()
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			x := int32(38 + 32*i)
			want := runRepairTable(t, tg.vanilla, names[i], x, tc)
			got := runRepairTable(t, tg.mcgo, names[i], x, tc)
			for step := range want {
				if want[step] != got[step] {
					t.Errorf("click %d got %s want %s", step, got[step], want[step])
				}
			}
		})
	}
}

func runRepairTable(t *testing.T, addr, name string, x int32, tc repairTableCase) []string {
	t.Helper()
	gives := [][2]string{{"hotbar.0", "minecraft:" + tc.left}, {"hotbar.1", "minecraft:" + tc.right}}
	d := newClickDriverStation(t, addr, name, "minecraft:crafting_table", 12, gives, nil, true, x)
	checkRecipeOpening(t, d, gives)
	d.clickQuery = 1
	var frames, steps, cursor []string
	d.observe = func(p usePkt) {
		switch p.id {
		case server.IDPlayContainerSlot, server.IDPlaySetCarriedItem, server.IDPlayContainerContent, server.IDPlayContainerClose:
			frames = append(frames, fmt.Sprintf("%x=%x", p.id, p.data))
			if p.id == server.IDPlaySetCarriedItem {
				cursor = append(cursor, fmt.Sprintf("%x", p.data))
			}
		}
	}
	for _, slot := range []int16{37, 1, 38, 2, 0, 10} {
		frames, cursor = nil, nil
		d.click(fmt.Sprint(tc.name, "-", slot), slot, 0, 0, false, false)
		s := d.snap
		step := fmt.Sprintf("%d %d cursor=%s result=%s a=%s b=%s stored=%s %v", slot, d.state, s.carried, s.menu[0], s.menu[1], s.menu[2], s.menu[10], frames)
		steps = append(steps, step)
		if slot == 2 && (s.menu[1] == "-" || s.menu[2] == "-" || s.carried != "-" || (s.menu[0] == "-") != (tc.cursor == "")) {
			t.Fatalf("%s bad input or preview: %s", addr, step)
		}
		if slot == 0 {
			if tc.cursor == "" {
				if len(frames) != 0 || s.carried != "-" || s.menu[1] == "-" || s.menu[2] == "-" {
					t.Fatalf("%s changed on refusal: %s", addr, step)
				}
			} else if !slices.Equal(cursor, []string{tc.cursor}) || s.menu[1] != "-" || s.menu[2] != "-" {
				t.Fatalf("%s take got %s want cursor %s", addr, step, tc.cursor)
			}
		}
	}
	if d.snap.carried != "-" || (d.snap.menu[10] == "-") != (tc.cursor == "") {
		t.Fatalf("%s failed to store output: %s", addr, steps[len(steps)-1])
	}
	return steps
}
