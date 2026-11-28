//go:build blackbox

package blackbox

import (
	"fmt"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

type structuredAnvilSlot struct {
	count         int32
	id            int32
	name          any
	hasName       bool
	data          any
	salmonSize    int32
	hasSalmonSize bool
}

func readStructuredAnvilSlot(r *protocol.PacketReader) (structuredAnvilSlot, error) {
	var slot structuredAnvilSlot
	var err error
	if slot.count, err = r.VarInt(); err != nil || slot.count == 0 {
		return slot, err
	}
	if slot.id, err = r.VarInt(); err != nil {
		return slot, err
	}
	added, err := r.VarInt()
	if err != nil {
		return slot, err
	}
	removed, err := r.VarInt()
	if err != nil || removed != 0 {
		return slot, fmt.Errorf("removed components=%d: %v", removed, err)
	}
	for range added {
		id, err := r.VarInt()
		if err != nil {
			return slot, err
		}
		switch id {
		case 6, 59:
			value, err := nbt.ReadUnnamed(bucketNameReader{r})
			if err != nil {
				return slot, err
			}
			if id == 6 {
				slot.name, slot.hasName = value, true
			} else {
				slot.data = value
			}
		case 87:
			if slot.hasSalmonSize {
				return slot, fmt.Errorf("duplicate salmon size")
			}
			slot.salmonSize, err = r.VarInt()
			if err != nil {
				return slot, err
			}
			slot.hasSalmonSize = true
		default:
			return slot, fmt.Errorf("unexpected component %d", id)
		}
	}
	return slot, nil
}

// TestAnvilStructuredBucketNameParity checks the actual menu output after
// changing, restoring and clearing structured names on a bucket with data.
func TestAnvilStructuredBucketNameParity(t *testing.T) {
	tg := requireBlackboxFiles(t, nil, map[string]string{
		"ops.json": opsJSONFor("AnvilStructV", "AnvilStructM"),
	}, nil)
	defer tg.cleanup()
	wantData := map[string]any{"Health": float32(2), "NoAI": int8(1)}
	cases := []struct {
		input, plain string
		name         any
	}{
		{`{text:"Coral",color:"blue"}`, "Coral", map[string]any{"text": "Coral", "color": "blue"}},
		{`[{text:"Blue",color:"blue"},{text:"Fin"},{text:"!",bold:1b}]`, "BlueFin!", map[string]any{"text": "Blue", "color": "blue", "extra": nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"": "Fin"}, map[string]any{"text": "!", "bold": int8(1)}}}}},
		{`{text:"Blue",color:"blue",extra:[{text:"Fin"},{text:"!",bold:1b}]}`, "BlueFin!", map[string]any{"text": "Blue", "color": "blue", "extra": nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"": "Fin"}, map[string]any{"text": "!", "bold": int8(1)}}}}},
		{`{translate:"entity.minecraft.cod",color:"gold"}`, "Cod", map[string]any{"translate": "entity.minecraft.cod", "color": "gold"}},
		{`{translate:"chat.type.text",with:["Skipper","Coral"],color:"gold"}`, "<Skipper> Coral", map[string]any{"translate": "chat.type.text", "with": nbt.List{Elem: nbt.TagString, Items: []any{"Skipper", "Coral"}}, "color": "gold"}},
		{`{translate:"chat.type.text",with:[{text:"Skipper"},{text:"Coral",italic:1b}],color:"gold"}`, "<Skipper> Coral", map[string]any{"translate": "chat.type.text", "with": nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"": "Skipper"}, map[string]any{"text": "Coral", "italic": int8(1)}}}, "color": "gold"}},
		{`{translate:"chat.type.text",with:[{text:"Skipper"},{text:"Coral",italic:1b}],extra:[{text:"!"}]}`, "<Skipper> Coral!", map[string]any{"translate": "chat.type.text", "with": nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"": "Skipper"}, map[string]any{"text": "Coral", "italic": int8(1)}}}, "extra": nbt.List{Elem: nbt.TagString, Items: []any{"!"}}}},
		{`{keybind:"key.jump",color:"gold"}`, "key.jump", map[string]any{"keybind": "key.jump", "color": "gold"}},
		{`{translate:"example.missing",fallback:"Tide %s",with:["Coral"]}`, "Tide Coral", map[string]any{"translate": "example.missing", "fallback": "Tide %s", "with": nbt.List{Elem: nbt.TagString, Items: []any{"Coral"}}}},
		{`{translate:"entity.minecraft.cod",fallback:"Not cod"}`, "Cod", map[string]any{"translate": "entity.minecraft.cod", "fallback": "Not cod"}},
		{`{translate:"chat.type.text",with:[{keybind:"key.jump"},{translate:"example.missing",fallback:"Coral"}]}`, "<key.jump> Coral", map[string]any{"translate": "chat.type.text", "with": nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"keybind": "key.jump"}, map[string]any{"translate": "example.missing", "fallback": "Coral"}}}}},
		{`{translate:"example.missing",fallback:""}`, "", map[string]any{"translate": "example.missing", "fallback": ""}},
		{`""`, "", ""},
		{`{selector:"@a",separator:{text:" / "},extra:[{text:"Fin"}]}`, "@aFin", map[string]any{"selector": "@a", "separator": " / ", "extra": nbt.List{Elem: nbt.TagString, Items: []any{"Fin"}}}},
		{`{score:{name:"Sailor",objective:"tide"},extra:[{text:"Fin"}]}`, "Fin", map[string]any{"score": map[string]any{"name": "Sailor", "objective": "tide"}, "extra": nbt.List{Elem: nbt.TagString, Items: []any{"Fin"}}}},
		{`{selector:"@a"}`, "@a", map[string]any{"selector": "@a"}},
		{`{translate:"chat.type.text",with:[{selector:"@a",separator:{text:" / "}},{text:"Fin"}]}`, "<@a> Fin", map[string]any{"translate": "chat.type.text", "with": nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"selector": "@a", "separator": " / "}, map[string]any{"": "Fin"}}}}},
		{`{nbt:"Health",entity:"@s",interpret:1b,separator:{text:" / "},extra:[{text:"Fin"}]}`, "Fin", map[string]any{"nbt": "Health", "entity": "@s", "interpret": int8(1), "separator": " / ", "extra": nbt.List{Elem: nbt.TagString, Items: []any{"Fin"}}}},
		{`{text:"Shadow",shadow_color:[1.0f,0.5f,0.0f,0.25f]}`, "Shadow", map[string]any{"text": "Shadow", "shadow_color": int32(0x3fff7f00)}},
		{`{translate:"example.missing",fallback:"Tide %s %s",with:["Coral"]}`, "Tide %s %s", map[string]any{"translate": "example.missing", "fallback": "Tide %s %s", "with": nbt.List{Elem: nbt.TagString, Items: []any{"Coral"}}}},
		{`{translate:"example.missing",fallback:"Tide %3$s",with:["Coral","Fin"]}`, "Tide %3$s", map[string]any{"translate": "example.missing", "fallback": "Tide %3$s", "with": nbt.List{Elem: nbt.TagString, Items: []any{"Coral", "Fin"}}}},
		{`{translate:"example.missing",fallback:"Tide %s %d",with:["Coral"]}`, "Tide %s %d", map[string]any{"translate": "example.missing", "fallback": "Tide %s %d", "with": nbt.List{Elem: nbt.TagString, Items: []any{"Coral"}}}},
		{`{translate:"example.missing",fallback:"%% %2$s %s",with:["Coral","Fin"]}`, "% Fin Coral", map[string]any{"translate": "example.missing", "fallback": "%% %2$s %s", "with": nbt.List{Elem: nbt.TagString, Items: []any{"Coral", "Fin"}}}},
		{`{translate:"Missing %s",with:["Coral"]}`, "Missing Coral", map[string]any{"translate": "Missing %s", "with": nbt.List{Elem: nbt.TagString, Items: []any{"Coral"}}}},
		{`{translate:"example.missing",fallback:"Tide %s %",with:["Coral"]}`, "Tide %s %", map[string]any{"translate": "example.missing", "fallback": "Tide %s %", "with": nbt.List{Elem: nbt.TagString, Items: []any{"Coral"}}}},
		{`{translate:"example.missing",fallback:"Tide %0$s",with:["Coral"]}`, "Tide %0$s", map[string]any{"translate": "example.missing", "fallback": "Tide %0$s", "with": nbt.List{Elem: nbt.TagString, Items: []any{"Coral"}}}},
		{`{translate:"example.missing",fallback:"Tide %s %?",with:["Coral"]}`, "Tide %s %?", map[string]any{"translate": "example.missing", "fallback": "Tide %s %?", "with": nbt.List{Elem: nbt.TagString, Items: []any{"Coral"}}}},
		{`{translate:"example.missing",fallback:"%s %s",with:[2.0f,1.0e7f]}`, "2.0 1.0E7", map[string]any{"translate": "example.missing", "fallback": "%s %s", "with": nbt.List{Elem: nbt.TagFloat, Items: []any{float32(2), float32(1e7)}}}},
		{`{translate:"example.missing",fallback:"%s %s",with:[-0.0d,1.25d]}`, "0.0 1.25", map[string]any{"translate": "example.missing", "fallback": "%s %s", "with": nbt.List{Elem: nbt.TagDouble, Items: []any{float64(0), float64(1.25)}}}},
		{`{translate:"example.missing",fallback:"%s %s",with:[3,4]}`, "3 4", map[string]any{"translate": "example.missing", "fallback": "%s %s", "with": nbt.List{Elem: nbt.TagInt, Items: []any{int32(3), int32(4)}}}},
		{`{translate:"",fallback:"Tide"}`, "Tide", map[string]any{"translate": "", "fallback": "Tide"}},
		{`{translate:"",fallback:"Tide %s",with:["Coral"]}`, "Tide Coral", map[string]any{"translate": "", "fallback": "Tide %s", "with": nbt.List{Elem: nbt.TagString, Items: []any{"Coral"}}}},
		{`{translate:"",fallback:""}`, "", map[string]any{"translate": "", "fallback": ""}},
		{`{translate:"chat.type.text",with:[{translate:"",fallback:"Coral"},{text:"Fin"}]}`, "<Coral> Fin", map[string]any{"translate": "chat.type.text", "with": nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"translate": "", "fallback": "Coral"}, map[string]any{"": "Fin"}}}}},
		{`{text:"Blue",extra:[{translate:"",fallback:"Tide %s",with:["Fin"]},{text:"!"}]}`, "BlueTide Fin!", map[string]any{"text": "Blue", "extra": nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"translate": "", "fallback": "Tide %s", "with": nbt.List{Elem: nbt.TagString, Items: []any{"Fin"}}}, map[string]any{"": "!"}}}}},
		{`{translate:"example.missing",fallback:"Tide",with:[]}`, "Tide", map[string]any{"translate": "example.missing", "fallback": "Tide"}},
	}
	for _, leg := range []struct{ label, addr, player string }{
		{"vanilla", tg.vanilla, "AnvilStructV"}, {"mc-go", tg.mcgo, "AnvilStructM"},
	} {
		for _, fish := range []struct {
			bucket string
			size   string
			id     int32
		}{{"cod_bucket", "", 0}, {"salmon_bucket", "small", 0}, {"salmon_bucket", "large", 2}} {
			bucketID, _ := world.ItemID(fish.bucket)
			for i, tc := range cases {
				if fish.size != "" && i != 0 {
					continue
				}
				t.Run(fmt.Sprintf("%s/%s-%s/case%d", leg.label, fish.bucket, fish.size, i), func(t *testing.T) {
					variant := ""
					if fish.size != "" {
						variant = fmt.Sprintf(`,minecraft:salmon/size="%s"`, fish.size)
					}
					item := fmt.Sprintf(`minecraft:%s[custom_name=%s,bucket_entity_data={Health:2.0f,NoAI:1b}%s] 1`, fish.bucket, tc.input, variant)
					// A failed item command must not leave an earlier case's
					// matching name in the slot and masquerade as acceptance.
					d := newClickDriverOn(t, leg.addr, leg.player, "minecraft:anvil", 8, [][2]string{{"hotbar.0", "minecraft:stone 1"}, {"hotbar.0", item}}, nil)
					defer d.close()
					var input, output, carried structuredAnvilSlot
					inputSeen, outputSeen, carriedSeen := false, false, false
					fold := func(pkts []usePkt) {
						d.foldPkts(pkts)
						for _, p := range pkts {
							r := protocol.NewPacketReader(p.data)
							if p.id == server.IDPlaySetCarriedItem {
								value, err := readStructuredAnvilSlot(r)
								if err != nil {
									t.Fatalf("%s case%d carried: %v", leg.label, i, err)
								}
								carried, carriedSeen = value, true
							} else if p.id == server.IDPlayContainerSlot {
								wid, e1 := r.VarInt()
								state, e2 := r.VarInt()
								index, e3 := r.Short()
								if e1 != nil || e2 != nil || e3 != nil || wid != d.win {
									continue
								}
								d.state = state
								if index != 0 && index != 2 {
									continue
								}
								value, err := readStructuredAnvilSlot(r)
								if err != nil {
									t.Fatalf("%s case%d slot%d: %v", leg.label, i, index, err)
								}
								if index == 0 {
									input, inputSeen = value, true
								} else {
									output, outputSeen = value, true
								}
							}
						}
					}
					click := func(slot int16) {
						var b protocol.Buffer
						b.VarInt(d.win)
						b.VarInt(d.state)
						b.Short(slot)
						b.Byte(0)
						b.VarInt(0)
						b.VarInt(0)
						b.VarInt(0)
						if err := d.pw.WritePacket(server.IDPlayClickContainerSB, b.Bytes()); err != nil {
							t.Fatal(err)
						}
						settleUse(t, d.sink, fold, "structured-name click")
					}
					rename := func(name string) {
						var b protocol.Buffer
						b.String(name)
						if err := d.pw.WritePacket(server.IDPlayRenameItemSB, b.Bytes()); err != nil {
							t.Fatal(err)
						}
						settleUse(t, d.sink, fold, "structured-name rename")
					}
					matchSize := func(slot structuredAnvilSlot) bool {
						return slot.hasSalmonSize == (fish.size != "") && (!slot.hasSalmonSize || slot.salmonSize == fish.id)
					}
					click(30)
					if !carriedSeen || carried.count != 1 || carried.id != bucketID || !carried.hasName || !reflect.DeepEqual(carried.name, tc.name) || !reflect.DeepEqual(carried.data, wantData) || !matchSize(carried) {
						t.Fatalf("%s case%d: carried=%+v seen=%t", leg.label, i, carried, carriedSeen)
					}
					if tc.plain == "0.0 1.25" {
						name := carried.name.(map[string]any)
						args := name["with"].(nbt.List)
						value := args.Items[0].(float64)
						if math.Signbit(value) {
							t.Errorf("%s case%d: carried translation argument retained negative zero", leg.label, i)
						}
					}
					click(0)
					if !inputSeen || input.count != 1 || input.id != bucketID || !input.hasName || !reflect.DeepEqual(input.name, tc.name) || !reflect.DeepEqual(input.data, wantData) || !matchSize(input) {
						t.Fatalf("%s case%d: input=%+v seen=%t", leg.label, i, input, inputSeen)
					}
					rename("Renamed")
					if !outputSeen || output.count != 1 || output.id != bucketID || !output.hasName || output.name != "Renamed" || !reflect.DeepEqual(output.data, wantData) || !matchSize(output) || !d.costSeen || d.cost != 1 {
						t.Errorf("%s case%d renamed: output=%+v seen=%t cost=%d seen=%t", leg.label, i, output, outputSeen, d.cost, d.costSeen)
					}
					rename(tc.plain)
					if tc.plain != "" {
						if !outputSeen || output.count != 0 {
							t.Errorf("%s case%d same rendered name: output=%+v seen=%t", leg.label, i, output, outputSeen)
						}
					} else if !outputSeen || output.count != 1 || output.id != bucketID || output.hasName || !reflect.DeepEqual(output.data, wantData) || !matchSize(output) || d.cost != 1 {
						t.Errorf("%s case%d empty name: output=%+v seen=%t cost=%d", leg.label, i, output, outputSeen, d.cost)
					}
					rename("")
					if !outputSeen || output.count != 1 || output.id != bucketID || output.hasName || !reflect.DeepEqual(output.data, wantData) || !matchSize(output) || d.cost != 1 {
						t.Errorf("%s case%d clear: output=%+v seen=%t cost=%d", leg.label, i, output, outputSeen, d.cost)
					}
					t.Logf("%s %s %s case%d: anvil operations exercised", leg.label, fish.bucket, fish.size, i)
				})
			}
		}
	}
}

// TestEmptyExtraBucketCommandParity witnesses rejected commands separately
// from the anvil fixture, which needs successfully created input items.
func TestEmptyExtraBucketCommandParity(t *testing.T) {
	tg := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor("EmptyExtra")}, nil)
	defer tg.cleanup()
	for _, leg := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(leg.name, func(t *testing.T) {
			c, pr, pw := joinPlayBlackbox(t, leg.addr, "EmptyExtra")
			defer c.Close()
			awaitPlayReadyBlackbox(t, leg.name, c, pr, pw)
			sink := newChatSinkTP(pr, pw)
			cases := []string{
				`{text:"Tide",extra:[]}`,
				`{text:"Tide",color:"blue",extra:[]}`,
				`{translate:"example.missing",fallback:"Tide",extra:[]}`,
				`{text:"Tide",extra:[{text:"Fin",extra:[]}]}`,
				`{translate:"example.missing",with:[{text:"Fin",extra:[]}]}`,
				`{text:"Tide",hover_event:{action:"show_text",value:{text:"Fin",extra:[]}}}`,
				`{text:"Tide",extra:[]}`,
				`{selector:"@a",separator:{text:"Fin",extra:[]}}`,
				`{text:"Tide",hover_event:{action:"show_entity",id:"cod",uuid:[I;1,2,3,4],name:{text:"Fin",extra:[]}}}`,
				`{text:"Tide",hover_event:{action:"show_item",id:"cod_bucket",components:{custom_name:{text:"Fin",extra:[]}}}}`,
				`{text:"Tide",hover_event:{action:"show_item",id:"cod_bucket",components:{item_name:{text:"Fin",extra:[]}}}}`,
				`{text:"Tide",hover_event:{action:"show_item",id:"cod_bucket",components:{lore:[{text:"Fin",extra:[]}]}}}`,
				`[]`,
				`[[]]`,
				`{text:"Tide",extra:[[]]}`,
				`{translate:"example.missing",with:[[]]}`,
				`{selector:"@a",separator:[]}`,
				`{text:"Tide",hover_event:{action:"show_text",value:[]}}`,
				`{text:"Tide",hover_event:{action:"show_entity",id:"cod",uuid:[I;1,2,3,4],name:[]}}`,
				`{text:"Tide",hover_event:{action:"show_item",id:"cod_bucket",components:{custom_name:[]}}}`,
				`[{text:"Tide",extra:[]}]`,
				`[[],[]]`,
				`{text:"Tide",extra:[[],[]]}`,
				`{text:"Tide",hover_event:{action:"show_item",id:"cod_bucket",components:{lore:[[]]}}}`,
				`{text:"Tide",extra:[[[]]]}`,
				`[["Fin"],[]]`,
				`{text:"Tide",extra:[["Fin"],[]]}`,
			}
			for i, name := range cases {
				t.Run(fmt.Sprintf("case%d", i), func(t *testing.T) {
					sendCommand(t, pw, `item replace entity @s hotbar.0 with minecraft:stone 1`)
					sendCommand(t, pw, `execute if entity @s[nbt={SelectedItem:{id:"minecraft:stone",count:1}}] run say EMPTY_EXTRA_SEEDED`)
					sendCommand(t, pw, "say EMPTY_EXTRA_SEED_END")
					if !structureSaidBB(waitForExactSayBB(t, sink, "EMPTY_EXTRA_SEED_END", 10*time.Second), "EMPTY_EXTRA_SEEDED") {
						t.Fatal("stone sentinel was not installed")
					}
					key := "custom_name"
					if i == 6 {
						key = "repair_cost=2,minecraft:custom_name"
					}
					command := fmt.Sprintf(`item replace entity @s hotbar.0 with minecraft:cod_bucket[%s=%s] 1`, key, name)
					sendCommand(t, pw, command)
					sendCommand(t, pw, "say EMPTY_EXTRA_COMMAND_END")
					lines := waitForExactSayBB(t, sink, "EMPTY_EXTRA_COMMAND_END", 10*time.Second)
					message := "List must have contents"
					switch i {
					case 4:
						message = `Failed to parse either. First: Failed to parse either. First: Not a string; Second: Not a list: {translate:"example.missing",with:[{extra:[],text:"Fin"}]}; Second: No matching codec found`
					case 7:
						message = `Failed to parse either. First: Failed to parse either. First: Not a string; Second: Not a list: {selector:"@a",separator:{extra:[],text:"Fin"}}; Second: No matching codec found`
					case 9:
						message = `List must have contents missed input: {custom_name:{extra:[],text:"Fin"}}`
					case 10:
						message = `List must have contents missed input: {item_name:{extra:[],text:"Fin"}}`
					case 11:
						message = `List must have contents missed input: {lore:[{extra:[],text:"Fin"}]}`
					case 12, 17, 18, 25, 26:
						message = `Failed to parse either. First: Failed to parse either. First: Not a string; Second: List must have contents; Second: Not a map: []`
					case 13:
						message = `Failed to parse either. First: Failed to parse either. First: Not a string; Second: Failed to parse either. First: Failed to parse either. First: Not a string; Second: List must have contents; Second: Not a map: []; List must have contents; Second: Not a map: [[]]`
					case 14:
						message = `Failed to parse either. First: Failed to parse either. First: Not a string; Second: List must have contents; Second: Not a map: []; List must have contents`
					case 15:
						message = `Failed to parse either. First: Failed to parse either. First: Not a string; Second: Not a list: {translate:"example.missing",with:[[]]}; Second: No matching codec found`
					case 16:
						message = `Failed to parse either. First: Failed to parse either. First: Not a string; Second: Not a list: {selector:"@a",separator:[]}; Second: No matching codec found`
					case 19:
						message = `Failed to parse either. First: Failed to parse either. First: Not a string; Second: List must have contents; Second: Not a map: [] missed input: {custom_name:[]}`
					case 21:
						message = `Failed to parse either. First: Failed to parse either. First: Not a string; Second: Failed to parse either. First: Failed to parse either. First: Not a string; Second: List must have contents; Second: Not a map: []; Failed to parse either. First: Failed to parse either. First: Not a string; Second: List must have contents; Second: Not a map: []; List must have contents; Second: Not a map: [[],[]]`
					case 22:
						message = `Failed to parse either. First: Failed to parse either. First: Not a string; Second: List must have contents; Second: Not a map: []; Failed to parse either. First: Failed to parse either. First: Not a string; Second: List must have contents; Second: Not a map: []; List must have contents`
					case 23:
						message = `Failed to parse either. First: Failed to parse either. First: Not a string; Second: List must have contents; Second: Not a map: [] missed input: {lore:[[]]}`
					case 24:
						message = `Failed to parse either. First: Failed to parse either. First: Not a string; Second: Failed to parse either. First: Failed to parse either. First: Not a string; Second: List must have contents; Second: Not a map: []; List must have contents; Second: Not a map: [[]]; List must have contents`
					}
					errorSeen, contextSeen := false, false
					for _, line := range lines {
						if key, args, ok := componentArgs(line); ok && key == "arguments.item.component.malformed" && reflect.DeepEqual(args, []any{"minecraft:custom_name", message}) {
							errorSeen = true
						}
						if tree, ok := componentTree(line, true); ok && !structureSaidBB([]string{line}, "EMPTY_EXTRA_COMMAND_END") {
							t.Logf("command reply: %s", tree)
							contextSeen = contextSeen || tree == timeGrammarContextBB(command, strings.Index(command, name))
						}
					}
					if !errorSeen || !contextSeen {
						t.Errorf("missing malformed component reply or value-start context: error=%t context=%t", errorSeen, contextSeen)
					}
					sendCommand(t, pw, `execute if entity @s[nbt={SelectedItem:{id:"minecraft:stone",count:1}}] run say EMPTY_EXTRA_UNCHANGED`)
					sendCommand(t, pw, "say EMPTY_EXTRA_CHECK_END")
					if !structureSaidBB(waitForExactSayBB(t, sink, "EMPTY_EXTRA_CHECK_END", 10*time.Second), "EMPTY_EXTRA_UNCHANGED") {
						t.Error("invalid component list replaced the stone sentinel")
					}
				})
			}
			controls := []struct {
				name, input string
				want        any
			}{
				{
					"unrelated custom data",
					`{text:"Tide",extra:[{text:"Fin"}],hover_event:{action:"show_item",id:"cod_bucket",components:{custom_data:{extra:[]}}}}`,
					map[string]any{
						"text": "Tide", "extra": nbt.List{Elem: nbt.TagString, Items: []any{"Fin"}},
						"hover_event": map[string]any{"action": "show_item", "id": "minecraft:cod_bucket", "components": map[string]any{
							"minecraft:custom_data": map[string]any{"extra": nbt.List{Elem: nbt.TagEnd, Items: []any{}}},
						}},
					},
				},
				{
					"invalid NBT separator omitted",
					`{nbt:"Health",entity:"@s",separator:{text:"Fin",extra:[]}}`,
					map[string]any{"nbt": "Health", "entity": "@s"},
				},
				{
					"empty NBT separator omitted",
					`{nbt:"Health",entity:"@s",separator:[]}`,
					map[string]any{"nbt": "Health", "entity": "@s"},
				},
				{
					"empty item-hover lore retained",
					`{text:"Tide",hover_event:{action:"show_item",id:"cod_bucket",components:{lore:[]}}}`,
					map[string]any{"text": "Tide", "hover_event": map[string]any{"action": "show_item", "id": "minecraft:cod_bucket", "components": map[string]any{
						"minecraft:lore": nbt.List{Elem: nbt.TagEnd, Items: []any{}},
					}}},
				},
			}
			for _, control := range controls {
				t.Run(control.name, func(t *testing.T) {
					sendCommand(t, pw, `item replace entity @s hotbar.0 with minecraft:stone 1`)
					sendCommand(t, pw, `execute if entity @s[nbt={SelectedItem:{id:"minecraft:stone",count:1}}] run say EMPTY_EXTRA_CONTROL_SEEDED`)
					sendCommand(t, pw, "say EMPTY_EXTRA_CONTROL_SEED_END")
					if !structureSaidBB(waitForExactSayBB(t, sink, "EMPTY_EXTRA_CONTROL_SEED_END", 10*time.Second), "EMPTY_EXTRA_CONTROL_SEEDED") {
						t.Fatal("control stone sentinel was not installed")
					}
					sendCommand(t, pw, fmt.Sprintf(`item replace entity @s hotbar.0 with minecraft:cod_bucket[custom_name=%s] 1`, control.input))
					sendCommand(t, pw, "say EMPTY_EXTRA_CONTROL_END")
					lines := waitForExactSayBB(t, sink, "EMPTY_EXTRA_CONTROL_END", 10*time.Second)
					bucketID, _ := world.ItemID("cod_bucket")
					found, success := false, false
					deadline := time.Now().Add(10 * time.Second)
					for {
						for _, line := range lines {
							if key, _, ok := componentArgs(line); ok && key == "commands.item.entity.set.success.single" {
								success = true
							}
							if slot, ok, err := bucketNamePacket(line, 36, bucketID); err != nil {
								t.Fatal(err)
							} else if ok {
								t.Logf("control slot: name=%#v present=%t", slot.name, slot.hasName)
								found = slot.hasName && reflect.DeepEqual(slot.name, control.want)
							}
						}
						if found || time.Now().After(deadline) {
							break
						}
						time.Sleep(20 * time.Millisecond)
						lines = sink.take()
					}
					if !success || !found {
						t.Errorf("accepted name: success=%t slot=%t", success, found)
					}
				})
			}
		})
	}
}
