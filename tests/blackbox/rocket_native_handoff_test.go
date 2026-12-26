//go:build blackbox

package blackbox

import (
	"reflect"
	"testing"

	"mc-go/internal/nbt"
)

func TestRocketNativeHandoff(t *testing.T) {
	h := mobHandoff{name: "RocketKeeper", kind: "firework_rocket", tag: "coast"}
	life, fuse := int32(84), int32(1000000)
	stack := rocketStackBB(4, 2, false)
	comps := stack["components"].(map[string]any)
	comps["minecraft:custom_data"] = map[string]any{"stamp": int32(906)}
	payload := comps["minecraft:fireworks"].(map[string]any)
	payload["explosions"] = nbt.List{Elem: nbt.TagCompound, Items: []any{map[string]any{
		"shape": "large_ball", "colors": nbt.List{Elem: nbt.TagInt, Items: []any{int32(13), int32(17)}},
		"fade_colors": nbt.List{Elem: nbt.TagInt, Items: []any{int32(3)}}, "has_trail": int8(1),
	}}}
	// Carry a second rocket across each restart. Keep the original
	// long fuse until the receiving player sees it, then exercise the
	// last three ticks without depending on server startup speed.
	seedTimer := func(p *entityReachProbe, tag string) {
		t.Helper()
		movingBorderReply(t, p.command("summon firework_rocket 9.5 -58 8.5 {Tags:[\""+tag+"\"],Life:300,LifeTime:801211,Silent:1b,ShotAtAngle:1b}"), "commands.summon.success")
	}
	h.create = func(p *entityReachProbe) int32 {
		const cmd = `summon firework_rocket 8.5 -58 9.5 {Tags:["coast"],Life:84,LifeTime:1000000,Silent:1b,ShotAtAngle:1b,Owner:[I;10,11,12,13],FireworksItem:{id:"minecraft:firework_rocket",count:4,components:{"minecraft:fireworks":{flight_duration:2,explosions:[{shape:"large_ball",colors:[13,17],fade_colors:[3],has_trail:true}]},"minecraft:custom_data":{stamp:906}}}}`
		if err := p.client.Command(cmd); err != nil {
			t.Fatal(err)
		}
		id := waitEntityAtBB(t, p.client, "firework_rocket", 8.5, -58, 9.5)
		h.check(p.query(id, nil))
		p.step(p.age(), 3)
		life += 3
		seedTimer(p, "timer1")
		return id
	}
	h.check = func(data map[string]any) {
		t.Helper()
		checkRocketBB(t, data, life, fuse, true, life > 84, life > 84, []int32{10, 11, 12, 13}, stack)
		if data["Silent"] != int8(1) || !reflect.DeepEqual(data["Tags"], nbt.List{Elem: nbt.TagString, Items: []any{"coast"}}) || entityVectorBB(t, data, "Pos") != [3]float64{8.5, -58, 9.5} || entityVectorBB(t, data, "Motion") != [3]float64{} {
			t.Fatalf("rocket at life %d: %#v", life, data)
		}
	}
	h.resume = func(p *entityReachProbe, id int32, phase string) {
		t.Helper()
		data := p.query(id, nil)
		age, ok := data["Life"].(int32)
		if !ok || age <= life || age >= life+5000 {
			t.Fatalf("cold %s life %v after %d", phase, data["Life"], life)
		}
		t.Logf("cold %s age %d after %d, fuse %d UUID %v", phase, age, life, fuse, data["UUID"])
		life = age
		h.check(data)
		if phase == "Go" {
			movingBorderReply(t, p.command("data merge entity @e[type=firework_rocket,tag=coast,limit=1] {LifeTime:700321}"), "commands.data.entity.modified")
			fuse = 700321
			h.check(p.query(id, nil))
		}
		tag := "timer1"
		if phase == "vanilla" {
			tag = "timer2"
			if !p.witness("unless entity @e[type=firework_rocket,tag=timer1]") {
				t.Fatal("first expired rocket survived the Go save")
			}
		}
		timer := "@e[type=firework_rocket,tag=" + tag
		if !p.witness("if entity " + timer + ",nbt={ShotAtAngle:1b,LifeTime:801211}]") {
			t.Fatalf("%s missing original fuse on %s", phase, tag)
		}
		movingBorderReply(t, p.command("data merge entity "+timer+",limit=1] {Life:500,LifeTime:502}"), "commands.data.entity.modified")
		p.step(p.age(), 2)
		if !p.witness("if entity " + timer + ",nbt={Life:502,LifeTime:502}]") {
			t.Fatalf("%s missing rocket at fuse equality", phase)
		}
		p.step(p.age(), 1)
		if !p.witness("unless entity " + timer + "]") {
			t.Fatalf("%s did not retire the rocket", phase)
		}
		p.step(p.age(), 3)
		life += 6
		if phase == "Go" {
			seedTimer(p, "timer2")
		}
	}
	h.run(t)
}
