//go:build blackbox

package blackbox

import "testing"

// TestBucketInvalidFlagCommandParity keeps component fields distinct from
// arbitrary item-hover custom data and checks the actual command result.
func TestBucketInvalidFlagCommandParity(t *testing.T) {
	cases := []struct{ input, message string }{
		{`{text:"Tide",bold:"true"}`, "Not a number"},
		{`{text:"Tide",bold:"false"}`, "Not a number"},
		{`{text:"Tide",bold:[]}`, "Not a number"},
		{`{text:"Tide",bold:{}}`, "Not a number"},
		{`{text:"Tide",italic:"false"}`, "Not a number"},
		{`{text:"Tide",underlined:[]}`, "Not a number"},
		{`{text:"Tide",strikethrough:{}}`, "Not a number"},
		{`{text:"Tide",obfuscated:"1"}`, "Not a number"},
		{`{text:"Tide",extra:[{text:"Fin",bold:"true"}]}`, "Not a number"},
		{`{text:"Tide",hover_event:{action:"show_text",value:{text:"Fin",bold:"true"}}}`, "Not a number"},
		{`{translate:"example.missing",with:[{text:"Fin",bold:"true"}]}`, `Failed to parse either. First: Failed to parse either. First: Not a string; Second: Not a list: {translate:"example.missing",with:[{bold:"true",text:"Fin"}]}; Second: No matching codec found`},
		{`{selector:"@a",separator:{text:"Fin",bold:"true"}}`, `Failed to parse either. First: Failed to parse either. First: Not a string; Second: Not a list: {selector:"@a",separator:{bold:"true",text:"Fin"}}; Second: No matching codec found`},
		{`{text:"Tide",hover_event:{action:"show_item",id:"cod_bucket",components:{custom_name:{text:"Fin",bold:"true"}}}}`, `Not a number missed input: {custom_name:{bold:"true",text:"Fin"}}`},
	}
	controls := []struct {
		input string
		want  any
	}{
		{`{text:"Tide",bold:1.5f}`, map[string]any{"text": "Tide", "bold": int8(1)}},
		{`{text:"Tide",bold:0b,italic:1b,underlined:0s,strikethrough:2,obfuscated:-0.5d}`, map[string]any{"text": "Tide", "bold": int8(0), "italic": int8(1), "underlined": int8(0), "strikethrough": int8(1), "obfuscated": int8(1)}},
		{`{nbt:"Health",entity:"@s",separator:{text:"Fin",bold:"true"}}`, map[string]any{"nbt": "Health", "entity": "@s"}},
		{`{text:"Tide",hover_event:{action:"show_item",id:"cod_bucket",components:{custom_data:{bold:"true"}}}}`, map[string]any{"text": "Tide", "hover_event": map[string]any{"action": "show_item", "id": "minecraft:cod_bucket", "components": map[string]any{"minecraft:custom_data": map[string]any{"bold": "true"}}}}},
	}
	checkBucketComponentCommandParity(t, "FlagProbe", cases, controls)
}
