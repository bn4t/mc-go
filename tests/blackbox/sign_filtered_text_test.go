//go:build blackbox

package blackbox

import (
	"fmt"
	"reflect"
	"testing"

	"mc-go/internal/nbt"
	"mc-go/internal/server"
)

func plainSignSideBB(raw, filtered, color string, glow bool) map[string]any {
	lines := func(s string) nbt.List { return nbt.List{Elem: nbt.TagString, Items: []any{s, "", "", ""}} }
	side := map[string]any{"messages": lines(raw), "color": color, "has_glowing_text": int8(0)}
	if raw != filtered {
		side["filtered_messages"] = lines(filtered)
	}
	if glow {
		side["has_glowing_text"] = int8(1)
	}
	return side
}

func TestSignFilteredTextParity(t *testing.T) {
	runMobAirProbe(t, "WithFilter", func(p *mobAirProbe) {
		t := p.t
		at := [3]int32{8, -60, 0}
		p.command("gamemode creative")
		p.command("tp @s 8.5 -60 2.5 0 0")
		seq := int32(200)
		back := plainSignSideBB("Reverse", "Alternate", "lime", false)
		check := func(stage string, front map[string]any, waxed bool) {
			t.Helper()
			seq++
			m := signRecordBB(p, at, seq)
			wax := int8(0)
			if waxed {
				wax = 1
			}
			if !reflect.DeepEqual(m["front_text"], front) || !reflect.DeepEqual(m["back_text"], back) || m["is_waxed"] != wax {
				t.Fatalf("%s at %d: %#v, want front %#v back %#v wax %d", stage, seq, m, front, back, wax)
			}
		}
		for _, held := range []string{"red_dye", "glow_ink_sac", "ink_sac", "honeycomb"} {
			for _, masked := range []bool{true, false} {
				for _, filtered := range []bool{false, true} {
					t.Logf("item=%s raw hidden by filter=%t filter=%t", held, masked, filtered)
					raw, alt := "Salt", ""
					if !masked {
						raw, alt = alt, raw
					}
					color, glow := "black", held == "ink_sac"
					tag := fmt.Sprintf(`{front_text:{messages:["%s","","",""],filtered_messages:["%s","","",""],has_glowing_text:%t},back_text:{messages:["Reverse","","",""],filtered_messages:["Alternate","","",""],color:"lime"}}`, raw, alt, glow)
					p.command("setblock 8 -60 0 air")
					if masked {
						movingBorderReply(t, p.command("setblock 8 -60 0 oak_sign[rotation=0]"+tag+" strict"), "commands.setblock.success")
					} else {
						movingBorderReply(t, p.command("setblock 8 -60 0 oak_sign[rotation=0] strict"), "commands.setblock.success")
						movingBorderReply(t, p.command("data merge block 8 -60 0 "+tag), "commands.data.block.modified")
					}
					p.command("item replace entity @s weapon.mainhand with " + held)
					info := clientInformationWire{locale: "en_us", view: 3, hand: 1, listing: 1}
					if filtered {
						info.filter = 2
					}
					sendChatWirePacket(t, p.client, server.IDPlayClientInfoSB, info.encode())
					check("before click", plainSignSideBB(raw, alt, color, glow), false)
					wax := held == "honeycomb"
					editor := byte('-')
					if !wax && masked == filtered {
						editor = '1'
					} else {
						switch held {
						case "red_dye":
							color = "red"
						case "glow_ink_sac":
							glow = true
						case "ink_sac":
							glow = false
						}
					}
					seq++
					expectSignClick(p, 8, -60, 0, 0, 1, seq, at, editor)
					check("after click", plainSignSideBB(raw, alt, color, glow), wax)
					if editor == '1' {
						seq++
						submitSignLines(p, at, true, [4]string{"Harbor"}, seq)
						p.at(p.tick + 2)
						check("after edit", plainSignSideBB("Harbor", "Harbor", color, glow), false)
					}
				}
			}
		}
	})
}
