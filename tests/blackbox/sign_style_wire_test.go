//go:build blackbox

package blackbox

import (
	"reflect"
	"testing"

	"mc-go/internal/nbt"
	"mc-go/internal/server"
)

func signListBB(first any, rest ...string) nbt.List {
	vals := []any{first, "", "", ""}
	for i, s := range rest {
		vals[i+1] = s
	}
	elem := byte(nbt.TagString)
	if _, ok := first.(map[string]any); ok {
		elem = nbt.TagCompound
		for i := 1; i < 4; i++ {
			vals[i] = map[string]any{"": vals[i]}
		}
	}
	return nbt.List{Elem: elem, Items: vals}
}

func TestSignStyledTextParity(t *testing.T) {
	type tag = map[string]any
	red := func(s string) tag { return tag{"text": s, "color": "red", "bold": int8(1)} }
	blue := func(s string) tag { return tag{"text": s, "color": "blue", "italic": int8(1)} }
	events := func(s string) tag {
		return tag{"text": s, "hover_event": tag{"action": "show_text", "value": "hint"}, "click_event": tag{"action": "suggest_command", "command": "/help"}}
	}
	heading := func(s string) tag {
		m := tag{"text": s, "font": "minecraft:default", "color": "#33AA00", "shadow_color": int32(2130706433), "insertion": "inserted", "bold": int8(1), "strikethrough": int8(1), "underlined": int8(0), "obfuscated": int8(0)}
		if s == "line" {
			m["extra"] = nbt.List{Elem: nbt.TagString, Items: []any{" after"}}
		}
		return m
	}
	alt := `{messages:[{text:"Raw",bold:1b,color:"red"},"","",""],filtered_messages:[{text:"Filtered",italic:1b,color:"blue"},"","",""]}`
	trans := `{messages:[{translate:"known.key"},"","",""],filtered_messages:[{text:"Literal",italic:1b},"","",""]}`
	text := tag{"translate": "known.key"}
	literal := tag{"text": "Literal", "italic": int8(1)}
	empty := tag{"text": "", "color": "red"}
	caption := tag{"text": "", "italic": int8(0), "extra": nbt.List{Elem: nbt.TagString, Items: []any{"caption"}}}
	key := tag{"keybind": "key.sprint"}
	examples := []struct {
		name, side    string
		filter        bool
		raw, filtered any
		dye           bool
		// A nil edit leaves the editor closed.
		edit any
	}{
		{"raw style", alt, false, red("Raw"), blue("Filtered"), false, red("Harbor")},
		{"alternate style", alt, true, red("Raw"), blue("Filtered"), false, blue("Harbor")},
		{"translation", trans, false, text, literal, false, nil},
		{"alternate literal", trans, true, text, literal, false, tag{"text": "Harbor", "italic": int8(1)}},
		{"literal with translated sibling", `{messages:[{text:"",extra:[{translate:"shelf.key"}],color:"gold"},"","",""]}`, false, tag{"text": "", "extra": nbt.List{Elem: nbt.TagCompound, Items: []any{tag{"translate": "shelf.key"}}}, "color": "gold"}, nil, false, tag{"text": "Harbor", "color": "gold"}},
		{"style with trailing text", `{messages:[{text:"line",extra:[" after"],bold:1b,insertion:"inserted",underlined:0b,strikethrough:1b,obfuscated:0b,shadow_color:2130706433,font:"default",color:"#33aa00"},"","",""]}`, true, heading("line"), nil, false, heading("Harbor")},
		{"keybind", `{messages:[{keybind:"key.sprint"},"","",""]}`, false, key, nil, false, nil},
		{"empty styled line", `{messages:[{text:"",color:"red"},"","",""]}`, false, empty, nil, true, tag{"text": "Harbor", "color": "red"}},
		{"visible sibling", `{messages:[{text:"",italic:0b,extra:["caption"]},"","",""]}`, true, caption, nil, true, nil},
		{"suggestion and hover", `{messages:[{text:"T",hover_event:{action:"show_text",value:"hint"},click_event:{action:"suggest_command",command:"/help"}},"","",""]}`, true, events("T"), nil, false, events("Harbor")},
		{"identical alternate", `{messages:[{text:"Leaf",color:"red"},"","",""],filtered_messages:[{text:"Leaf",color:"red"},"","",""]}`, false, tag{"text": "Leaf", "color": "red"}, nil, false, tag{"text": "Harbor", "color": "red"}},
	}
	runMobAirProbe(t, "SignLook", func(p *mobAirProbe) {
		t := p.t
		p.command("gamemode creative")
		p.command("tp @s 8.5 -60 2.5 0 0")
		at := [3]int32{8, -60, 0}
		for i, row := range examples {
			t.Log(row.name)
			seq := int32(501 + 10*i)
			info := clientInformationWire{locale: "en_us", view: 3, listing: 1, hand: 1}
			if row.filter {
				info.filter = 1
			}
			sendChatWirePacket(t, p.client, server.IDPlayClientInfoSB, info.encode())
			p.command("clear @s")
			p.command("setblock 8 -60 0 air")
			if i%2 == 0 {
				movingBorderReply(t, p.command("setblock 8 -60 0 oak_sign[rotation=0]{front_text:"+row.side+"} strict"), "commands.setblock.success")
			} else {
				p.command("setblock 8 -60 0 oak_sign[rotation=0] strict")
				movingBorderReply(t, p.command("data merge block 8 -60 0 {front_text:"+row.side+"}"), "commands.data.block.modified")
			}
			if row.dye {
				p.command("item replace entity @s weapon.mainhand with cyan_dye")
			}
			checked := func(stage string, want tag) {
				t.Helper()
				seq++
				got := signRecordBB(p, at, seq)
				if !reflect.DeepEqual(got["front_text"], want) {
					t.Fatalf("%s %s: %#v, want %#v", row.name, stage, got["front_text"], want)
				}
			}
			want := tag{"color": "black", "has_glowing_text": int8(0), "messages": signListBB(row.raw)}
			if row.filtered != nil {
				want["filtered_messages"] = signListBB(row.filtered)
			}
			checked("before", want)
			open := byte('-')
			if row.edit != nil {
				open = '1'
			}
			seq++
			expectSignClick(p, 8, -60, 0, 0, 1, seq, at, open)
			if row.edit != nil {
				seq++
				submitSignLines(p, at, true, [4]string{"Harbor", "Lane"}, seq)
				p.at(p.tick + 2)
				delete(want, "filtered_messages")
				want["messages"] = signListBB(row.edit, "Lane")
			} else if row.dye {
				want["color"] = "cyan"
			}
			checked("after", want)
		}
	})
}
