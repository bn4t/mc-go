package blackbox

import (
	"fmt"
	"math"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"mc-go/internal/nbt"
	"mc-go/internal/server"
)

// tellrawTitleEvents keeps the lines tellraw/title exercises: system
// chat (command replies and tellraw payloads) plus the title packets.
// Everything else in the stream — entity spawns, scoreboard update
// packets, the periodic set_time — is timing noise both servers emit
// with different ordering and ids.
func tellrawTitleEvents(lines []string) []string {
	keep := map[int64]bool{0xe: true, 0x57: true, 0x70: true, 0x72: true, 0x73: true, 0x79: true}
	var evs []string
	for _, line := range lines {
		if tree, ok := componentTree(line, true); ok {
			evs = append(evs, "chat "+maskUUID(tree))
			continue
		}
		i := strings.Index(line, ":")
		if i < 0 {
			continue
		}
		id, err := strconv.ParseInt(line[:i], 0, 32)
		if err != nil || !keep[id] {
			continue
		}
		evs = append(evs, "pkt "+maskUUID(line))
	}
	return evs
}

// TestTellrawTitleParity pins /tellraw and /title against the real
// server: SNBT component parsing (bare strings, compounds, lists),
// server-side score/selector/translate resolution, title packets and
// timing arithmetic, and the full error grammar.
func TestTellrawTitleParity(t *testing.T) {
	targets := requireBlackboxFiles(t, nil, map[string]string{
		"ops.json": opsJSONFor("P"),
	}, nil)
	defer targets.cleanup()

	cmds := []string{
		`tellraw @s {"text":"hi"}`,
		`tellraw @s {"text":"hi","color":"red","bold":true}`,
		`tellraw @s {text:"Shadow",shadow_color:[1.0f,0.5f,0.0f,0.25f]}`,
		`tellraw @s {text:"Gale",hover_event:{action:"show_text",value:{text:"Hover",shadow_color:[1.0f,0.5f,0.0f,0.25f]}}}`,
		`tellraw @s {text:"Gale",hover_event:{action:"show_entity",id:"minecraft:cod",uuid:[I;1,2,3,4],name:{text:"Hover",shadow_color:[1.0f,0.5f,0.0f,0.25f]}}}`,
		`tellraw @s {text:"Gale",hover_event:{action:"show_item",id:"minecraft:cod_bucket",components:{"minecraft:custom_name":{text:"Hover",shadow_color:[1.0f,0.5f,0.0f,0.25f]},"minecraft:item_name":{text:"Item",shadow_color:[1.0f,0.5f,0.0f,0.25f]},"minecraft:lore":[{text:"Lore",shadow_color:[1.0f,0.5f,0.0f,0.25f]}],"minecraft:custom_data":{shadow_color:[1.0f,0.5f,0.0f,0.25f]}}}}`,
		`tellraw @s {text:"Gale",hover_event:{action:"show_item",id:"cod_bucket",components:{custom_name:{text:"Hover",shadow_color:[1.0f,0.5f,0.0f,0.25f]},custom_data:{shadow_color:[1.0f,0.5f,0.0f,0.25f]}}}}`,
		`tellraw @s {text:"Removed",hover_event:{action:"show_item",id:"cod_bucket",components:{"!lore":{}}}}`,
		`tellraw @s {text:"Font",font:"uniform",extra:[{text:"Other",font:"example:custom"}]}`,
		`tellraw @s {text:"Entity",hover_event:{action:"show_entity",id:"cod",uuid:[I;1,2,3,4],name:{text:"Hover",font:"uniform"}}}`,
		`tellraw @s {text:"EmptyNamespace",font:":uniform",hover_event:{action:"show_entity",id:":cod",uuid:[I;1,2,3,4]}}`,
		`tellraw @s {text:"EmptyItemNamespace",hover_event:{action:"show_item",id:":cod_bucket",components:{":custom_name":"Fish","!:lore":{}}}}`,
		`tellraw @s {text:"HexColor",color:"#12abef",extra:[{text:"Short",color:"#f"},{text:"Plus",color:"#+000abc"},{text:"Padded",color:"#0000000aBcDeF"},{text:"Named",color:"red"}]}`,
		`tellraw @s {text:"ByteFlags",bold:2b,italic:-1b,underlined:0b,extra:[{text:"Child",strikethrough:42b,obfuscated:-3b}]}`,
		`tellraw @s {text:"NumericFlags",bold:2s,italic:256,underlined:257L,strikethrough:1.5f,obfuscated:-0.5d,extra:[{text:"Zeros",bold:0s,italic:0,underlined:0L,strikethrough:0.0f,obfuscated:-0.0d}]}`,
		`tellraw @s {text:"SignedZero",hover_event:{action:"show_item",id:"cod_bucket",components:{custom_data:{negative_float:-0.0f,negative_double:-0.0d,control:-0.25d}}}}`,
		`tellraw @a {"text":"all"}`,
		`tellraw @s ["a",{"text":"b","color":"blue"}]`,
		`tellraw nosuchplayer {"text":"x"}`,
		`tellraw @s notjson`,
		`tellraw @s {"text":"x"} extra`,
		`tellraw @s {"text":"hi","click_event":{"action":"run_command","command":"/help"}}`,
		`title @s title {"text":"Big"}`,
		`title @s title {text:"Shadow",shadow_color:[1.0f,0.5f,0.0f,0.25f]}`,
		`title @s subtitle {"text":"Sub"}`,
		`title @s actionbar {"text":"Act"}`,
		`title @s times 5 20 10`,
		`title @s times 5t 20t 10t`,
		`title @s times 1s 2s 1s`,
		`title @s times 0.5 1.5 0.5`,
		`title @s clear`,
		`title @s reset`,
		`title @s title badjson`,
		`title nosuchplayer title {"text":"x"}`,
		`title @s bogus {"text":"x"}`,
		`tellraw @s {bad`,
		`tellraw @s `,
		`tellraw @e[type=minecraft:pig] {"text":"x"}`,
		`summon minecraft:pig 2 -59 2 {NoAI:1b}`,
		`title @e times 1 2 3`,
		`title @e[type=!minecraft:pig] title {"text":"x"}`,
		`kill @e[type=minecraft:pig]`,
		`tellraw @s {"score":{"name":"P","objective":"z"}}`,
		`scoreboard objectives add zzobj2 dummy`,
		`scoreboard players set P zzobj2 5`,
		`tellraw @s {"score":{"name":"P","objective":"zzobj2"}}`,
		`tellraw @s {"selector":"@s"}`,
		`tellraw @s {"translate":"commands.kill.success.single","with":[{"selector":"@s"}]}`,
		`title @s times -1 -2 -3`,
		`title @s times a b c`,
	}

	run := func(addr string) [][]string {
		c, pr, pw := joinPlayBlackbox(t, addr, "P")
		defer c.Close()
		_ = c.SetDeadline(time.Time{})
		_ = pw.WritePacket(server.IDPlayPlayerLoadedSB, nil)
		sink := newChatSink(pr, pw)
		sink.setCaptureLimit(1 << 20)
		sendCommand(t, pw, "say TELLRAW_READY")
		waitForExactSayBB(t, sink, "TELLRAW_READY", 20*time.Second)
		var out [][]string
		for i, cmd := range cmds {
			sendCommand(t, pw, cmd)
			marker := fmt.Sprintf("TELLRAW_END_%d", i)
			sendCommand(t, pw, "say "+marker)
			var lines []string
			for _, line := range waitForExactSayBB(t, sink, marker, 20*time.Second) {
				if !structureSaidBB([]string{line}, marker) {
					lines = append(lines, line)
				}
			}
			evs := tellrawTitleEvents(lines)
			if len(evs) == 0 {
				t.Errorf("%s: no command reply or title packet for %q", addr, cmd)
			}
			var expectedComponent any
			if strings.Contains(cmd, `text:"Font"`) {
				expectedComponent = map[string]any{"text": "Font", "font": "minecraft:uniform", "extra": nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"text": "Other", "font": "example:custom"}}}}
			} else if strings.Contains(cmd, `text:"Entity"`) {
				expectedComponent = map[string]any{"text": "Entity", "hover_event": map[string]any{"action": "show_entity", "id": "minecraft:cod", "uuid": []int32{1, 2, 3, 4}, "name": map[string]any{"text": "Hover", "font": "minecraft:uniform"}}}
			} else if strings.Contains(cmd, `text:"EmptyNamespace"`) {
				expectedComponent = map[string]any{"text": "EmptyNamespace", "font": "minecraft:uniform", "hover_event": map[string]any{"action": "show_entity", "id": "minecraft:cod", "uuid": []int32{1, 2, 3, 4}}}
			} else if strings.Contains(cmd, `text:"EmptyItemNamespace"`) {
				expectedComponent = map[string]any{"text": "EmptyItemNamespace", "hover_event": map[string]any{"action": "show_item", "id": "minecraft:cod_bucket", "components": map[string]any{"minecraft:custom_name": "Fish", "!minecraft:lore": map[string]any{}}}}
			} else if strings.Contains(cmd, `text:"HexColor"`) {
				expectedComponent = map[string]any{"text": "HexColor", "color": "#12ABEF", "extra": nbt.List{Elem: nbt.TagCompound, Items: []any{
					map[string]any{"text": "Short", "color": "#00000F"},
					map[string]any{"text": "Plus", "color": "#000ABC"},
					map[string]any{"text": "Padded", "color": "#ABCDEF"},
					map[string]any{"text": "Named", "color": "red"},
				}}}
			} else if strings.Contains(cmd, `text:"ByteFlags"`) {
				expectedComponent = map[string]any{"text": "ByteFlags", "bold": int8(1), "italic": int8(1), "underlined": int8(0), "extra": nbt.List{Elem: nbt.TagCompound, Items: []any{
					map[string]any{"text": "Child", "strikethrough": int8(1), "obfuscated": int8(1)},
				}}}
			} else if strings.Contains(cmd, `text:"NumericFlags"`) {
				expectedComponent = map[string]any{"text": "NumericFlags", "bold": int8(1), "italic": int8(1), "underlined": int8(1), "strikethrough": int8(1), "obfuscated": int8(1), "extra": nbt.List{Elem: nbt.TagCompound, Items: []any{
					map[string]any{"text": "Zeros", "bold": int8(0), "italic": int8(0), "underlined": int8(0), "strikethrough": int8(0), "obfuscated": int8(0)},
				}}}
			} else if strings.Contains(cmd, `text:"SignedZero"`) {
				expectedComponent = map[string]any{"text": "SignedZero", "hover_event": map[string]any{"action": "show_item", "id": "minecraft:cod_bucket", "components": map[string]any{
					"minecraft:custom_data": map[string]any{"negative_float": float32(0), "negative_double": float64(0), "control": float64(-0.25)},
				}}}
			}
			if expectedComponent != nil {
				found := false
				for _, line := range lines {
					prefix := fmt.Sprintf("0x%x:", server.IDPlaySystemChatCB)
					if !strings.HasPrefix(line, prefix) {
						continue
					}
					value, err := nbt.ReadUnnamed(strings.NewReader(strings.TrimPrefix(line, prefix)))
					if err == nil && reflect.DeepEqual(value, expectedComponent) {
						found = true
						if strings.Contains(cmd, `text:"SignedZero"`) {
							root := value.(map[string]any)
							hover := root["hover_event"].(map[string]any)
							components := hover["components"].(map[string]any)
							data := components["minecraft:custom_data"].(map[string]any)
							if math.Signbit(float64(data["negative_float"].(float32))) || math.Signbit(data["negative_double"].(float64)) {
								t.Errorf("%s: %q retained a negative zero in item custom data", addr, cmd)
							}
						}
					}
				}
				if !found {
					t.Errorf("%s: %q missing normalized component %#v", addr, cmd, expectedComponent)
				}
			}
			if strings.Contains(cmd, `"!lore"`) {
				want := map[string]any{"text": "Removed", "hover_event": map[string]any{"action": "show_item", "id": "minecraft:cod_bucket", "components": map[string]any{"!minecraft:lore": map[string]any{}}}}
				found := false
				for _, line := range lines {
					prefix := fmt.Sprintf("0x%x:", server.IDPlaySystemChatCB)
					if !strings.HasPrefix(line, prefix) {
						continue
					}
					value, err := nbt.ReadUnnamed(strings.NewReader(strings.TrimPrefix(line, prefix)))
					found = found || err == nil && reflect.DeepEqual(value, want)
				}
				if !found {
					t.Errorf("%s: %q missing item component removal %#v", addr, cmd, want)
				}
			}
			if strings.Contains(cmd, `shadow_color:[1.0f,0.5f,0.0f,0.25f]`) {
				want := map[string]any{"text": "Shadow", "shadow_color": int32(0x3fff7f00)}
				if strings.Contains(cmd, "hover_event") {
					want = map[string]any{"text": "Gale", "hover_event": map[string]any{"action": "show_text", "value": map[string]any{"text": "Hover", "shadow_color": int32(0x3fff7f00)}}}
					if strings.Contains(cmd, "show_entity") {
						want = map[string]any{"text": "Gale", "hover_event": map[string]any{"action": "show_entity", "id": "minecraft:cod", "uuid": []int32{1, 2, 3, 4}, "name": map[string]any{"text": "Hover", "shadow_color": int32(0x3fff7f00)}}}
					}
					if strings.Contains(cmd, "show_item") {
						components := map[string]any{
							"minecraft:custom_name": map[string]any{"text": "Hover", "shadow_color": int32(0x3fff7f00)},
							"minecraft:item_name":   map[string]any{"text": "Item", "shadow_color": int32(0x3fff7f00)},
							"minecraft:lore":        nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"text": "Lore", "shadow_color": int32(0x3fff7f00)}}},
							"minecraft:custom_data": map[string]any{"shadow_color": nbt.List{Elem: nbt.TagFloat, Items: []any{float32(1), float32(.5), float32(0), float32(.25)}}},
						}
						if strings.Contains(cmd, `id:"cod_bucket"`) {
							delete(components, "minecraft:item_name")
							delete(components, "minecraft:lore")
						}
						want = map[string]any{"text": "Gale", "hover_event": map[string]any{"action": "show_item", "id": "minecraft:cod_bucket", "components": components}}
					}
				}
				packetID := int64(server.IDPlaySystemChatCB)
				if strings.HasPrefix(cmd, "title ") {
					packetID = 0x72
				}
				found := false
				for _, line := range lines {
					colon := strings.IndexByte(line, ':')
					if colon < 0 {
						continue
					}
					id, err := strconv.ParseInt(line[:colon], 0, 32)
					if err != nil || id != packetID {
						continue
					}
					value, err := nbt.ReadUnnamed(strings.NewReader(line[colon+1:]))
					found = found || err == nil && reflect.DeepEqual(value, want)
				}
				if !found {
					t.Errorf("%s: %q missing packed shadow component %#v", addr, cmd, want)
				}
			}
			out = append(out, evs)
		}
		return out
	}

	want := run(targets.vanilla)
	got := run(targets.mcgo)
	for i, cmd := range cmds {
		if len(want[i]) != len(got[i]) {
			t.Errorf("cmd %q: vanilla %v\n  mc-go %v", cmd, want[i], got[i])
			continue
		}
		for j := range want[i] {
			if want[i][j] != got[i][j] {
				t.Errorf("cmd %q event %d:\n  vanilla %s\n  mc-go   %s", cmd, j, want[i][j], got[i][j])
			}
		}
	}
}
