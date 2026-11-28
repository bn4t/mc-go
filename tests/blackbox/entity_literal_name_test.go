package blackbox

import (
	"fmt"
	"reflect"
	"testing"
	"time"

	"mc-go/internal/nbt"
	"mc-go/internal/server"
)

// TestEntityLiteralNameDataParity distinguishes literal NBT strings from
// structured components, including text that merely looks like JSON.
func TestEntityLiteralNameDataParity(t *testing.T) {
	tg := requireBlackboxFiles(t, nil, map[string]string{
		"ops.json": opsJSONFor("NameData"),
	}, func(s *server.Server) { s.GameMode = server.GameModeCreative })
	defer tg.cleanup()

	run := func(addr string) map[string]bool {
		c, pr, pw := joinPlayBlackbox(t, addr, "NameData")
		defer c.Close()
		sink := newChatSinkTP(pr, pw)
		sendCommand(t, pw, "gamerule doMobSpawning false")
		sendCommand(t, pw, "tick freeze")
		for _, cmd := range []string{
			`summon minecraft:pig 2 -60 2 {NoAI:1b,Tags:["plain"],CustomName:"Coral"}`,
			`summon minecraft:pig 4 -60 2 {NoAI:1b,Tags:["spaced"],CustomName:"  Tide  "}`,
			`summon minecraft:pig 6 -60 2 {NoAI:1b,Tags:["jsonlike"],CustomName:'{"text":"Pearl"}'}`,
			`summon minecraft:pig 8 -60 2 {NoAI:1b,Tags:["styled"],CustomName:{text:"Wave",color:"blue"}}`,
			`summon minecraft:pig 10 -60 2 {NoAI:1b,Tags:["selector"],CustomName:{selector:"@a",separator:{text:" / "},color:"blue"}}`,
			`summon minecraft:pig 12 -60 2 {NoAI:1b,Tags:["score"],CustomName:{score:{name:"Sailor",objective:"tide"},color:"blue"}}`,
			`summon minecraft:pig 14 -60 2 {NoAI:1b,Tags:["nbt"],CustomName:{nbt:"Health",entity:"@s",interpret:1b,separator:{text:" / "},color:"blue"}}`,
			`summon minecraft:pig 16 -60 2 {NoAI:1b,Tags:["style_flags"],CustomName:{text:"Tide",color:"blue",bold:1b,italic:0b,underlined:1b,strikethrough:1b,obfuscated:1b,extra:[{text:"Fin",bold:1b,italic:0b}]}}`,
			`summon minecraft:pig 18 -60 2 {NoAI:1b,Tags:["style_events"],CustomName:{text:"Gale",font:"minecraft:uniform",click_event:{action:"suggest_command",command:"/help"},hover_event:{action:"show_text",value:"Fish"},insertion:"Tide",extra:[{text:"Fin",font:"minecraft:uniform",click_event:{action:"copy_to_clipboard",value:"copy"}}]}}`,
			`summon minecraft:pig 20 -60 2 {NoAI:1b,Tags:["style_argument"],CustomName:{translate:"chat.type.text",click_event:{action:"suggest_command",command:"/help"},with:[{text:"Skipper",click_event:{action:"copy_to_clipboard",value:"copy"}},"Gale"],extra:[{text:"!",click_event:{action:"suggest_command",command:"/help"}}]}}`,
			`summon minecraft:pig 22 -60 2 {NoAI:1b,Tags:["style_shadow"],CustomName:{text:"Shadow",shadow_color:-1430532899,extra:[{text:"Fin",shadow_color:0}]}}`,
			`summon minecraft:pig 24 -60 2 {NoAI:1b,Tags:["style_shadow_vector"],CustomName:{text:"Shadow",shadow_color:[1.0f,0.5f,0.0f,0.25f]}}`,
		} {
			sendCommand(t, pw, cmd)
		}
		sendCommand(t, pw, "say NAME_DATA_SETUP")
		waitForExactSayBB(t, sink, "NAME_DATA_SETUP", 20*time.Second)

		checks := []struct{ name, condition string }{
			{"plain present", `if entity @e[type=minecraft:pig,tag=plain]`},
			{"spaced present", `if entity @e[type=minecraft:pig,tag=spaced]`},
			{"jsonlike present", `if entity @e[type=minecraft:pig,tag=jsonlike]`},
			{"styled present", `if entity @e[type=minecraft:pig,tag=styled]`},
			{"plain string", `if entity @e[tag=plain,nbt={CustomName:"Coral"}]`},
			{"spaces preserved", `if entity @e[tag=spaced,nbt={CustomName:"  Tide  "}]`},
			{"jsonlike literal", `if entity @e[tag=jsonlike,nbt={CustomName:'{"text":"Pearl"}'}]`},
			{"jsonlike not compound", `unless entity @e[tag=jsonlike,nbt={CustomName:{text:"Pearl"}}]`},
			{"styled compound", `if entity @e[tag=styled,nbt={CustomName:{text:"Wave",color:"blue"}}]`},
			{"plain not quoted", `unless entity @e[tag=plain,nbt={CustomName:'"Coral"'}]`},
			{"event styles stored", `if entity @e[tag=style_events,nbt={CustomName:{click_event:{action:"suggest_command",command:"/help"},extra:[{click_event:{action:"copy_to_clipboard",value:"copy"}}]}}]`},
		}
		out := make(map[string]bool, len(checks)+1)
		for i, check := range checks {
			marker := fmt.Sprintf("NAME_DATA_PASS_%d", i)
			end := fmt.Sprintf("NAME_DATA_END_%d", i)
			sendCommand(t, pw, "execute "+check.condition+" run say "+marker)
			sendCommand(t, pw, "say "+end)
			out[check.name] = structureSaidBB(waitForExactSayBB(t, sink, end, 10*time.Second), marker)
		}
		sendCommand(t, pw, `data merge entity @e[tag=plain,limit=1] {CustomName:"Reef"}`)
		sendCommand(t, pw, `execute if entity @e[tag=plain,nbt={CustomName:"Reef"}] run say NAME_DATA_MERGED`)
		sendCommand(t, pw, "say NAME_DATA_MERGE_END")
		out["merged string"] = structureSaidBB(waitForExactSayBB(t, sink, "NAME_DATA_MERGE_END", 10*time.Second), "NAME_DATA_MERGED")
		sendCommand(t, pw, `data merge entity @e[tag=plain,limit=1] {CustomName:{text:"Reef",color:"notacolor",bold:1b}}`)
		sendCommand(t, pw, `execute if entity @e[tag=plain,nbt={CustomName:{text:"Reef",bold:1b}}] unless data entity @e[tag=plain,limit=1] CustomName.color run say NAME_DATA_PARTIAL_COLOR`)
		sendCommand(t, pw, "say NAME_DATA_PARTIAL_END")
		out["merged partial color"] = structureSaidBB(waitForExactSayBB(t, sink, "NAME_DATA_PARTIAL_END", 10*time.Second), "NAME_DATA_PARTIAL_COLOR")
		sendCommand(t, pw, `data merge entity @e[tag=plain,limit=1] {CustomName:{text:"Reef",font:"bad space",bold:1b}}`)
		sendCommand(t, pw, `execute if entity @e[tag=plain,nbt={CustomName:{text:"Reef",bold:1b}}] unless data entity @e[tag=plain,limit=1] CustomName.font run say NAME_DATA_PARTIAL_FONT`)
		sendCommand(t, pw, "say NAME_DATA_FONT_END")
		out["merged partial font"] = structureSaidBB(waitForExactSayBB(t, sink, "NAME_DATA_FONT_END", 10*time.Second), "NAME_DATA_PARTIAL_FONT")
		sendCommand(t, pw, `data merge entity @e[tag=plain,limit=1] {CustomName:{text:"Reef",bold:"true",italic:1b}}`)
		sendCommand(t, pw, `execute if entity @e[tag=plain,nbt={CustomName:{text:"Reef",italic:1b}}] unless data entity @e[tag=plain,limit=1] CustomName.bold run say NAME_DATA_PARTIAL_FLAG`)
		sendCommand(t, pw, "say NAME_DATA_FLAG_END")
		out["merged partial flag"] = structureSaidBB(waitForExactSayBB(t, sink, "NAME_DATA_FLAG_END", 10*time.Second), "NAME_DATA_PARTIAL_FLAG")
		sendCommand(t, pw, `data merge entity @e[tag=plain,limit=1] {CustomName:{text:"Reef",shadow_color:"red",bold:1b}}`)
		sendCommand(t, pw, `execute if entity @e[tag=plain,nbt={CustomName:{text:"Reef",bold:1b}}] unless data entity @e[tag=plain,limit=1] CustomName.shadow_color run say NAME_DATA_PARTIAL_SHADOW`)
		sendCommand(t, pw, "say NAME_DATA_SHADOW_END")
		out["merged partial shadow"] = structureSaidBB(waitForExactSayBB(t, sink, "NAME_DATA_SHADOW_END", 10*time.Second), "NAME_DATA_PARTIAL_SHADOW")
		sendCommand(t, pw, `data get entity @e[tag=selector,limit=1] Health`)
		sendCommand(t, pw, "say NAME_DATA_SELECTOR_END")
		out["selector command reply"] = false
		for _, line := range waitForExactSayBB(t, sink, "NAME_DATA_SELECTOR_END", 10*time.Second) {
			key, args, ok := componentArgs(line)
			if !ok || key != "commands.data.entity.query" || len(args) != 2 {
				continue
			}
			name, ok := args[0].(map[string]any)
			hover, _ := name["hover_event"].(map[string]any)
			hoverName, _ := hover["name"].(map[string]any)
			out["selector command reply"] = ok && name["selector"] == "@a" && name["separator"] == " / " && name["color"] == "blue" && hover["action"] == "show_entity" && hoverName["selector"] == "@a" && hoverName["separator"] == " / "
			t.Logf("selector display name in command reply: %#v", name)
		}
		sendCommand(t, pw, `data get entity @e[tag=score,limit=1] Health`)
		sendCommand(t, pw, "say NAME_DATA_SCORE_END")
		out["score command reply"] = false
		for _, line := range waitForExactSayBB(t, sink, "NAME_DATA_SCORE_END", 10*time.Second) {
			key, args, ok := componentArgs(line)
			if !ok || key != "commands.data.entity.query" || len(args) != 2 {
				continue
			}
			name, ok := args[0].(map[string]any)
			score, _ := name["score"].(map[string]any)
			hover, _ := name["hover_event"].(map[string]any)
			hoverName, _ := hover["name"].(map[string]any)
			hoverScore, _ := hoverName["score"].(map[string]any)
			out["score command reply"] = ok && name["color"] == "blue" && score["name"] == "Sailor" && score["objective"] == "tide" && hover["action"] == "show_entity" && hoverScore["name"] == "Sailor" && hoverScore["objective"] == "tide"
			t.Logf("score display name in command reply: %#v", name)
		}
		sendCommand(t, pw, `data get entity @e[tag=nbt,limit=1] Health`)
		sendCommand(t, pw, "say NAME_DATA_NBT_END")
		out["nbt command reply"] = false
		for _, line := range waitForExactSayBB(t, sink, "NAME_DATA_NBT_END", 10*time.Second) {
			key, args, ok := componentArgs(line)
			if !ok || key != "commands.data.entity.query" || len(args) != 2 {
				continue
			}
			name, ok := args[0].(map[string]any)
			hover, _ := name["hover_event"].(map[string]any)
			hoverName, _ := hover["name"].(map[string]any)
			out["nbt command reply"] = ok && name["color"] == "blue" && name["nbt"] == "Health" && name["entity"] == "@s" && name["interpret"] == int8(1) && name["separator"] == " / " && hover["action"] == "show_entity" && hoverName["nbt"] == "Health" && hoverName["separator"] == " / "
			t.Logf("nbt display name in command reply: %#v", name)
		}
		sendCommand(t, pw, `data get entity @e[tag=style_flags,limit=1] Health`)
		sendCommand(t, pw, "say NAME_DATA_STYLE_END")
		out["styled command reply"] = false
		for _, line := range waitForExactSayBB(t, sink, "NAME_DATA_STYLE_END", 10*time.Second) {
			key, args, ok := componentArgs(line)
			if !ok || key != "commands.data.entity.query" || len(args) != 2 {
				continue
			}
			name, ok := args[0].(map[string]any)
			hover, _ := name["hover_event"].(map[string]any)
			hoverName, _ := hover["name"].(map[string]any)
			want := map[string]any{
				"text": "Tide", "color": "blue", "bold": int8(1), "italic": int8(0),
				"underlined": int8(1), "strikethrough": int8(1), "obfuscated": int8(1),
				"extra": nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"text": "Fin", "bold": int8(1), "italic": int8(0)}}},
			}
			matches := ok && hover["action"] == "show_entity" && reflect.DeepEqual(hoverName, want)
			for field, value := range want {
				matches = matches && reflect.DeepEqual(name[field], value)
			}
			out["styled command reply"] = matches
			t.Logf("styled display name in command reply: %#v", name)
		}
		sendCommand(t, pw, `data get entity @e[tag=style_events,limit=1] Health`)
		sendCommand(t, pw, "say NAME_DATA_EVENTS_END")
		out["event-styled command reply"] = false
		for _, line := range waitForExactSayBB(t, sink, "NAME_DATA_EVENTS_END", 10*time.Second) {
			key, args, ok := componentArgs(line)
			if !ok || key != "commands.data.entity.query" || len(args) != 2 {
				continue
			}
			name, ok := args[0].(map[string]any)
			hover, _ := name["hover_event"].(map[string]any)
			// Entity display names remove clicks from the root and siblings,
			// but the stored CustomName above still contains them.
			display := map[string]any{
				"text": "Gale", "font": "minecraft:uniform", "insertion": "Tide",
				"hover_event": map[string]any{"action": "show_text", "value": "Fish"},
				"extra":       nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"text": "Fin", "font": "minecraft:uniform"}}},
			}
			matches := ok && hover["action"] == "show_entity" && reflect.DeepEqual(hover["name"], display) && name["insertion"] != "Tide"
			_, hasClick := name["click_event"]
			matches = matches && !hasClick
			for _, field := range []string{"text", "font", "extra"} {
				matches = matches && reflect.DeepEqual(name[field], display[field])
			}
			out["event-styled command reply"] = matches
			t.Logf("event-styled display name in command reply: %#v", name)
		}
		sendCommand(t, pw, `data get entity @e[tag=style_argument,limit=1] Health`)
		sendCommand(t, pw, "say NAME_DATA_ARGUMENT_END")
		out["click in translation argument"] = false
		for _, line := range waitForExactSayBB(t, sink, "NAME_DATA_ARGUMENT_END", 10*time.Second) {
			key, args, ok := componentArgs(line)
			if !ok || key != "commands.data.entity.query" || len(args) != 2 {
				continue
			}
			name, ok := args[0].(map[string]any)
			hover, _ := name["hover_event"].(map[string]any)
			want := map[string]any{
				"translate": "chat.type.text",
				"with": nbt.List{Elem: nbt.TagCompound, Items: []any{
					map[string]any{"text": "Skipper", "click_event": map[string]any{"action": "copy_to_clipboard", "value": "copy"}},
					map[string]any{"": "Gale"},
				}},
				"extra": nbt.List{Elem: nbt.TagString, Items: []any{"!"}},
			}
			matches := ok && hover["action"] == "show_entity" && reflect.DeepEqual(hover["name"], want)
			_, hasClick := name["click_event"]
			matches = matches && !hasClick
			for field, value := range want {
				matches = matches && reflect.DeepEqual(name[field], value)
			}
			out["click in translation argument"] = matches
			t.Logf("argument-styled display name in command reply: %#v", name)
		}
		sendCommand(t, pw, `data get entity @e[tag=style_shadow,limit=1] Health`)
		sendCommand(t, pw, "say NAME_DATA_SHADOW_END")
		out["shadow-styled command reply"] = false
		for _, line := range waitForExactSayBB(t, sink, "NAME_DATA_SHADOW_END", 10*time.Second) {
			key, args, ok := componentArgs(line)
			if !ok || key != "commands.data.entity.query" || len(args) != 2 {
				continue
			}
			name, ok := args[0].(map[string]any)
			hover, _ := name["hover_event"].(map[string]any)
			want := map[string]any{
				"text": "Shadow", "shadow_color": int32(-1430532899),
				"extra": nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"text": "Fin", "shadow_color": int32(0)}}},
			}
			matches := ok && hover["action"] == "show_entity" && reflect.DeepEqual(hover["name"], want)
			for field, value := range want {
				matches = matches && reflect.DeepEqual(name[field], value)
			}
			out["shadow-styled command reply"] = matches
			t.Logf("shadow-styled display name in command reply: %#v", name)
		}
		sendCommand(t, pw, `data get entity @e[tag=style_shadow_vector,limit=1] Health`)
		sendCommand(t, pw, "say NAME_DATA_SHADOW_VECTOR_END")
		out["vector shadow command reply"] = false
		for _, line := range waitForExactSayBB(t, sink, "NAME_DATA_SHADOW_VECTOR_END", 10*time.Second) {
			key, args, ok := componentArgs(line)
			if !ok || key != "commands.data.entity.query" || len(args) != 2 {
				continue
			}
			name, ok := args[0].(map[string]any)
			hover, _ := name["hover_event"].(map[string]any)
			want := map[string]any{"text": "Shadow", "shadow_color": int32(0x3fff7f00)}
			out["vector shadow command reply"] = ok && name["text"] == "Shadow" && name["shadow_color"] == want["shadow_color"] && hover["action"] == "show_entity" && reflect.DeepEqual(hover["name"], want)
			t.Logf("vector shadow display name in command reply: %#v", name)
		}
		return out
	}
	for _, leg := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		for name, got := range run(leg.addr) {
			if !got {
				t.Errorf("%s: %s did not match", leg.name, name)
			}
		}
	}
}
