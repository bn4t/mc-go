//go:build blackbox

package blackbox

import (
	"testing"

	"mc-go/internal/nbt"
)

func TestBucketShadowCommandParity(t *testing.T) {
	notFour := "Input is not a list of 4 elements"
	short := "Failed to parse either. First: Not a number; Second: " + notFour
	badItem := "Failed to parse either. First: Not a number; Second: Not a number; " + notFour
	badString := `Failed to parse either. First: Not a number; Second: Not a list: "red"`
	cases := []struct{ input, message string }{
		{`{text:"Tide",shadow_color:"red"}`, badString},
		{`{text:"Tide",shadow_color:{}}`, "Failed to parse either. First: Not a number; Second: Not a list: {}"},
		{`{text:"Tide",shadow_color:[]}`, short},
		{`{text:"Tide",shadow_color:[1.0f]}`, short},
		{`{text:"Tide",shadow_color:[1.0f,0.5f,0.0f]}`, short},
		{`{text:"Tide",shadow_color:[1.0f,0.5f,0.0f,1.0f,0.2f]}`, notFour},
		{`{text:"Tide",shadow_color:[1.0f,0.5f,0.0f,1.0f,0.2f,0.3f]}`, notFour},
		{`{text:"Tide",shadow_color:[1.0f,0.5f,"x",1.0f]}`, badItem},
		{`{text:"Tide",shadow_color:["x",1.0f,0.0f,1.0f]}`, badItem},
		{`{text:"Tide",shadow_color:["x"]}`, badItem},
		{`{text:"Tide",shadow_color:[1.0f,0.0f,0.0f,1.0f,"x"]}`, "Not a number"},
		{`{text:"Tide",shadow_color:[1.0f,"x","y",1.0f]}`, "Failed to parse either. First: Not a number; Second: Not a number; Not a number; " + notFour},
		{`{text:"Tide",shadow_color:["x",0.0f,0.0f,1.0f,0.5f]}`, "Not a number"},
		{`{text:"Tide",shadow_color:[1.0f,0.0f,"x",1.0f,"y"]}`, "Failed to parse either. First: Not a number; Second: Not a number; Not a number; " + notFour},
		{`{text:"Tide",hover_event:{action:"show_text",value:{text:"Fin",shadow_color:"red"}}}`, badString},
		{`{translate:"example.missing",with:[{text:"Fin",shadow_color:"red"}]}`, `Failed to parse either. First: Failed to parse either. First: Not a string; Second: Not a list: {translate:"example.missing",with:[{shadow_color:"red",text:"Fin"}]}; Second: No matching codec found`},
	}
	controls := []struct {
		input string
		want  any
	}{
		{`{text:"Tide",shadow_color:1b}`, map[string]any{"text": "Tide", "shadow_color": int32(1)}},
		{`{text:"Tide",shadow_color:1.5f}`, map[string]any{"text": "Tide", "shadow_color": int32(1)}},
		{`{text:"Tide",shadow_color:-1.5d}`, map[string]any{"text": "Tide", "shadow_color": int32(-1)}},
		{`{text:"Tide",shadow_color:4294967297L}`, map[string]any{"text": "Tide", "shadow_color": int32(1)}},
		{`{text:"Tide",shadow_color:2147483648.0d}`, map[string]any{"text": "Tide", "shadow_color": int32(2147483647)}},
		{`{text:"Tide",shadow_color:-2147483649.0d}`, map[string]any{"text": "Tide", "shadow_color": int32(-2147483648)}},
		{`{text:"Tide",shadow_color:1.0e20f}`, map[string]any{"text": "Tide", "shadow_color": int32(2147483647)}},
		{`{text:"Tide",shadow_color:[1.0f,0.5f,0.0f,1.0f]}`, map[string]any{"text": "Tide", "shadow_color": int32(-33024)}},
		{`{text:"Tide",shadow_color:[1.0f,0,0.0d,1b]}`, map[string]any{"text": "Tide", "shadow_color": int32(-65536)}},
		{`{text:"Tide",shadow_color:[I;1,0,0,1]}`, map[string]any{"text": "Tide", "shadow_color": int32(-65536)}},
		{`{text:"Tide",shadow_color:[B;1b,0b,0b,1b]}`, map[string]any{"text": "Tide", "shadow_color": int32(-65536)}},
		{`{text:"Tide",shadow_color:[L;1L,0L,0L,1L]}`, map[string]any{"text": "Tide", "shadow_color": int32(-65536)}},
		{`{nbt:"Health",entity:"@s",separator:{text:"Fin",shadow_color:"red"}}`, map[string]any{"nbt": "Health", "entity": "@s"}},
		{`{text:"Tide",hover_event:{action:"show_item",id:"cod_bucket",components:{custom_data:{shadow_color:"red"}}}}`, map[string]any{"text": "Tide", "hover_event": map[string]any{"action": "show_item", "id": "minecraft:cod_bucket", "components": map[string]any{"minecraft:custom_data": map[string]any{"shadow_color": "red"}}}}},
	}
	checkBucketComponentCommandParity(t, "ShadowName", cases, controls)
}

func TestBucketMixedHoverDataParity(t *testing.T) {
	wrap := func(v any) map[string]any { return map[string]any{"": v} }
	name := func(items nbt.List) any {
		return map[string]any{"text": "Tide", "hover_event": map[string]any{"action": "show_item", "id": "minecraft:cod_bucket", "components": map[string]any{"minecraft:custom_data": map[string]any{"items": items}}}}
	}
	controls := []struct {
		input string
		want  any
	}{
		{`{text:"Tide",hover_event:{action:"show_item",id:"cod_bucket",components:{custom_data:{items:[1.0f,"x"]}}}}`, name(nbt.List{Elem: nbt.TagCompound, Items: []any{wrap(float32(1)), wrap("x")}})},
		{`{text:"Tide",hover_event:{action:"show_item",id:"cod_bucket",components:{custom_data:{items:["x",1]}}}}`, name(nbt.List{Elem: nbt.TagCompound, Items: []any{wrap("x"), wrap(int32(1))}})},
		{`{text:"Tide",hover_event:{action:"show_item",id:"cod_bucket",components:{custom_data:{items:[1.0f,1]}}}}`, name(nbt.List{Elem: nbt.TagCompound, Items: []any{wrap(float32(1)), wrap(int32(1))}})},
		{`{text:"Tide",hover_event:{action:"show_item",id:"cod_bucket",components:{custom_data:{items:[{a:1},2]}}}}`, name(nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"a": int32(1)}, wrap(int32(2))}})},
		{`{text:"Tide",hover_event:{action:"show_item",id:"cod_bucket",components:{custom_data:{items:[[1,"x"],[2,3]]}}}}`, name(nbt.List{Elem: nbt.TagList, Items: []any{nbt.List{Elem: nbt.TagCompound, Items: []any{wrap(int32(1)), wrap("x")}}, nbt.List{Elem: nbt.TagInt, Items: []any{int32(2), int32(3)}}}})},
		{`["Tide",{text:"Fin",color:"blue"}]`, map[string]any{"text": "Tide", "extra": nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{"text": "Fin", "color": "blue"}}}}},
		{`[{text:"Tide",color:"blue"},"Fin"]`, map[string]any{"text": "Tide", "color": "blue", "extra": nbt.List{Elem: nbt.TagString, Items: []any{"Fin"}}}},
		{`{text:"Tide",extra:["Fin",{text:"!",color:"blue"}]}`, map[string]any{"text": "Tide", "extra": nbt.List{Elem: nbt.TagCompound, Items: []any{wrap("Fin"), map[string]any{"text": "!", "color": "blue"}}}}},
		{`{translate:"example.missing",with:["Fin",{text:"!",color:"blue"}]}`, map[string]any{"translate": "example.missing", "with": nbt.List{Elem: nbt.TagCompound, Items: []any{wrap("Fin"), map[string]any{"text": "!", "color": "blue"}}}}},
	}
	checkBucketComponentCommandParity(t, "MixedName", nil, controls)
}
