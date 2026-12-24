//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/server"
)

// Read the typed doubles from one entity receipt. Command text rounds
// numbers and separate path queries need not represent a single frame.
type mobFallFrame struct {
	y, vy, distance float64
	ground          bool
	health          float32
}

func checkMobFallFrame(t *testing.T, label string, tag map[string]any, want mobFallFrame) {
	t.Helper()
	distance, d := tag["fall_distance"].(float64)
	ground, g := tag["OnGround"].(int8)
	health, h := tag["Health"].(float32)
	if !d || !g || !h || ground != 0 && ground != 1 {
		t.Fatalf("%s: fall_distance=%#v OnGround=%#v Health=%#v", label, tag["fall_distance"], tag["OnGround"], tag["Health"])
	}
	got := mobFallFrame{entityVectorBB(t, tag, "Pos")[1], entityVectorBB(t, tag, "Motion")[1], distance, ground == 1, health}
	if got != want {
		t.Errorf("%s: %+v want %+v", label, got, want)
	}
}

type mobAirProbe struct {
	*entityReachProbe
	start int64
	tick  int
	ids   map[string]int32
}

func runMobAirProbe(t *testing.T, name string, run func(*mobAirProbe)) {
	t.Helper()
	targets := requireBlackboxFiles(t, map[string]string{"command-spam-threshold-seconds": "0", "view-distance": "3"}, map[string]string{"ops.json": opsJSONFor(name)}, func(s *server.Server) { s.ViewDistance = 3 })
	defer targets.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			d := joinBoatViewer(t, ctx, host.addr, name, 8.5)
			movingBorderReply(t, d.command("tick freeze"), "commands.tick.status.frozen")
			d.command("time set midnight")
			p := &mobAirProbe{entityReachProbe: d, start: d.age(), ids: map[string]int32{}}
			run(p)
			d.expectAge(p.start + int64(p.tick))
		})
	}
}

func (p *mobAirProbe) spawn(tag, kind string, x, y float64, extra string) {
	p.t.Helper()
	if extra != "" {
		extra = "," + extra
	}
	if err := p.client.Command(fmt.Sprintf(`summon %s %.1f %g 6.5 {Tags:["%s"],Silent:1b,PersistenceRequired:1b%s}`, kind, x, y, tag, extra)); err != nil {
		p.t.Fatal(err)
	}
	p.ids[tag] = waitEntityAtBB(p.t, p.client, kind, x, y, 6.5)
}

// Keep the wire capture live through all commands and the final query.
// Stepping can produce tracking and inventory packets before the reply.
func (p *mobAirProbe) stepWatching(count int, observe func(conformance.Packet)) {
	p.t.Helper()
	p.tick += count
	notePowerCommand(p.t, p.ctx, p.client, fmt.Sprintf("tick step %d", count), "commands.tick.step.success", fmt.Sprintf("step-%d", p.tick), observe)
	want := p.start + int64(p.tick)
	// A 200-tick step already needs ten seconds at 20 TPS. Give
	// the requested steps time to run under load, while each individual
	// query retains its normal timeout. Keep every intervening packet.
	ctx, cancel := context.WithTimeout(p.ctx, 15*time.Second+time.Duration(count)*100*time.Millisecond)
	defer cancel()
	for {
		age := readNotePlaybackAge(p.t, ctx, p.client, observe)
		if age > want {
			p.t.Fatalf("age %d, expected %d", age, want)
		}
		if age == want {
			break
		}
	}
	noteUseFence(p.t, p.ctx, p.client, fmt.Sprintf("step-done-%d", p.tick), observe)
}

func (p *mobAirProbe) at(tick int) {
	p.t.Helper()
	p.step(p.start+int64(p.tick), tick-p.tick)
	p.tick = tick
}

func (p *mobAirProbe) check(tag string, want mobFallFrame) {
	p.t.Helper()
	checkMobFallFrame(p.t, fmt.Sprintf("%s tick %d", tag, p.tick), p.query(p.ids[tag], nil), want)
}

// These frame samples are independent observations from a release, a
// preloaded fall, a ceiling-free ascent and a drop onto flat grass.
func TestMobLandingFrameParity(t *testing.T) {
	runMobAirProbe(t, "AirFrame", func(p *mobAirProbe) {
		p.spawn("free", "zombie", -3.5, -47, "")
		p.spawn("held", "zombie", -.5, -47, "NoGravity:1b")
		p.spawn("frozen", "zombie", 2.5, -48, "NoAI:1b,Motion:[0d,-0.5d,0d],fall_distance:-3.75d")
		p.spawn("fast", "zombie", 5.5, -48, "")
		p.spawn("reverse", "zombie", 8.5, -48, "")
		p.spawn("weak", "zombie", 11.5, -48, "")
		p.spawn("pig", "pig", 14.5, -48, "")
		p.spawn("wings", "chicken", 17.5, -48, "")
		p.spawn("rise", "zombie", 20.5, -47, "Motion:[0d,.25d,0d]")
		p.spawn("drop", "zombie", 23.5, -47, "Motion:[0d,-.5d,0d]")
		p.spawn("saved", "zombie", 26.5, -48, "fall_distance:2.75d")
		p.spawn("rest", "zombie", 29.5, -60, "OnGround:1b,fall_distance:9.25d")
		for _, a := range []struct{ tag, base string }{{"fast", "2"}, {"reverse", "-0.08"}, {"weak", "0.002"}} {
			movingBorderReply(p.t, p.command("attribute @e[tag="+a.tag+",limit=1] gravity base set "+a.base), "commands.attribute.base_value.set.success")
		}
		movingBorderReply(p.t, p.command("attribute @e[tag=pig,limit=1] gravity modifier add probe:more 0.045 add_value"), "commands.attribute.modifier.add.success")
		held := mobFallFrame{-47, 0, 0, false, 20}
		frozen := mobFallFrame{-48, -.5, -3.75, false, 20}
		impact := mobFallFrame{-60, -.0784000015258789, 0, true, 10}
		p.check("free", held)
		p.check("held", held)
		p.check("frozen", frozen)
		p.check("rest", mobFallFrame{-60, 0, 9.25, true, 20})
		p.at(1)
		p.check("free", mobFallFrame{-47, -.0784000015258789, 0, false, 20})
		p.check("rest", mobFallFrame{-60, -.0784000015258789, 9.25, false, 20})
		p.check("drop", mobFallFrame{-47.5, -.5684000110626221, .5, false, 20})
		p.check("fast", mobFallFrame{-48, -.9800000190734863, 0, false, 20})
		p.check("wings", mobFallFrame{-48, -.04704000091552734, 0, false, 4})
		p.at(2)
		p.check("free", mobFallFrame{-47.07840000152588, -.1552320045166016, .07840000092983246, false, 20})
		p.check("rest", mobFallFrame{-60, -.0784000015258789, 0, true, 14})
		p.check("reverse", mobFallFrame{-47.92159999847412, .1552320045166016, 0, false, 20})
		p.check("pig", mobFallFrame{-48.122500002384186, -.24255000705719, .12250000238418579, false, 10})
		p.at(5)
		p.check("held", held)
		p.check("frozen", frozen)
		p.check("rise", mobFallFrame{-46.567486116608158, -.15065027704768363, .07372476905584335, false, 20})
		p.check("fast", mobFallFrame{-57.605952530162355, -4.707881227983188, 9.605952382087708, false, 20})
		p.check("weak", mobFallFrame{-48, -.0019600000381469725, 0, false, 20})
		p.command("data merge entity @e[tag=held,limit=1] {NoGravity:0b}")
		p.at(6)
		p.check("fast", mobFallFrame{-60, -.9800000190734863, 0, true, 11})
		p.at(8)
		p.check("free", mobFallFrame{-49.109552546740034, -.58500900150875224, 2.109552502632141, false, 20})
		p.check("held", mobFallFrame{-47.233632006042477, -.23052736891296399, .23363199830055237, false, 20})
		p.at(16)
		p.check("drop", impact)
		p.check("pig", mobFallFrame{-60, -.12250000238418579, 0, true, 1})
		p.at(18)
		p.check("saved", mobFallFrame{-58.80652611000901, -1.1950697113837683, 13.556526124477386, false, 20})
		p.at(19)
		before := mobFallFrame{-59.001595821392776, -1.2495683414761176, 12.001595795154572, false, 20}
		p.check("free", before)
		p.check("saved", mobFallFrame{-60, -.0784000015258789, 0, true, 9})
		p.at(20)
		p.check("free", impact)
		p.check("wings", mobFallFrame{-50.00637879967773, -.11417197580450424, 2.006378799676895, false, 4})
		p.at(24)
		p.check("rise", impact)
		p.check("held", before)
		p.at(25)
		p.check("held", impact)
		p.check("free", impact)
		p.check("frozen", frozen)
	})
}

func TestMobAirEffectsParity(t *testing.T) {
	runMobAirProbe(t, "AirEffect", func(p *mobAirProbe) {
		p.spawn("neg", "zombie", -3.5, -47, "fall_distance:-2.75d")
		p.spawn("zero", "zombie", -.5, -47, "fall_distance:2.125d,NoGravity:1b,Motion:[0d,-.003d,0d]")
		p.spawn("sub", "zombie", 2.5, -47, "Motion:[0d,-.00299d,0d]")
		p.spawn("upward", "zombie", 5.5, -47, "Motion:[0d,.003d,0d]")
		p.spawn("low", "zombie", 11.5, -59.9999, "fall_distance:3.125d,Motion:[0d,-.07d,0d]")
		p.spawn("imported", "zombie", 14.5, -57.5, "fall_distance:4.625d,Motion:[0d,-1d,0d]")
		p.spawn("downward", "zombie", 17.5, -57.5, "Motion:[0d,-3d,0d],NoGravity:1b")
		p.spawn("drag", "zombie", 20.5, -47, "Motion:[0d,-.25d,0d]")
		p.spawn("head", "zombie", 23.5, -58, "Motion:[0d,1d,0d]")
		p.spawn("slow", "zombie", 26.5, -47, "Motion:[0d,-.5d,0d],fall_distance:6.25d")
		p.spawn("lev", "zombie", 29.5, -47, "Motion:[0d,-.1d,0d],fall_distance:6.25d")
		p.command("setblock 23 -56 6 stone")
		p.command("attribute @e[tag=drag,limit=1] air_drag_modifier base set 1.5")
		p.command("effect give @e[tag=slow,limit=1] slow_falling 60 0 true")
		p.command("effect give @e[tag=lev,limit=1] levitation 60 0 true")
		p.at(1)
		p.check("neg", mobFallFrame{-47, -.0784000015258789, -2.75, false, 20})
		p.check("zero", mobFallFrame{-47.003, -.002940000057220459, 2.128000000026077, false, 20})
		p.check("sub", mobFallFrame{-47, -.0784000015258789, 0, false, 20})
		p.check("upward", mobFallFrame{-46.997, -.07546000146865844, 0, false, 20})
		p.check("low", mobFallFrame{-59.9999, -.0784000015258789, 0, true, 20})
		p.check("imported", mobFallFrame{-58.5, -1.0584000205993653, 5.625, false, 20})
		p.check("downward", mobFallFrame{-60, 0, 0, true, 20})
		p.check("drag", mobFallFrame{-47.25, -.32010000944137573, .25, false, 20})
		p.check("head", mobFallFrame{-57.950000047683716, -.0784000015258789, 0, false, 20})
		p.check("slow", mobFallFrame{-47.5, -.499800009727478, .5, false, 20})
		p.check("lev", mobFallFrame{-47.1, -.06860000133514405, .10000000149011612, false, 20})
		p.at(2)
		p.check("zero", mobFallFrame{-47.003, 0, 2.128000000026077, false, 20})
		p.check("downward", mobFallFrame{-60, 0, 0, false, 20})
		p.check("head", mobFallFrame{-58.028400049209594, -.1552320045166016, .07840000092983246, false, 20})
		p.check("slow", mobFallFrame{-47.99980000972748, -.4996040192565919, .4997999966144562, false, 20})
		p.check("lev", mobFallFrame{-47.16860000133514, -.04398240190277102, .06859999895095825, false, 20})
		p.at(3)
		p.check("neg", mobFallFrame{-47.23363200604248, -.230527368912964, -2.5163680016994476, false, 20})
		p.check("imported", mobFallFrame{-60, -.0784000015258789, 0, true, 16})
		p.at(5)
		p.check("drag", mobFallFrame{-48.9302836683831, -.5800915566184578, 1.930283635854721, false, 20})
		p.check("slow", mobFallFrame{-49.49803969691128, -.49903925466177473, .4992237091064453, false, 20})
		p.check("lev", mobFallFrame{-47.24681545459653, .0023121353804191206, .009550848044455051, false, 20})
	})
}

func TestMobHorizontalMotionParity(t *testing.T) {
	runMobAirProbe(t, "AirDrag", func(p *mobAirProbe) {
		p.spawn("pig", "pig", .5, -54, "Motion:[.2d,0d,0d]")
		p.spawn("small", "pig", 4.5, -54, "Motion:[.0029d,-.0029d,0d]")
		p.spawn("norm", "zombie", 8.5, -60, "Motion:[.2d,-.08d,0d]")
		for i, tag := range []string{"flat", "drag", "icy"} {
			p.spawn(tag, "zombie", 12.5+4*float64(i), -60, "Motion:[.2d,-.08d,0d],OnGround:1b")
		}
		p.spawn("ignore", "zombie", 24.5, -54, "NoGravity:1b,Motion:[.2d,-.25d,0d]")
		p.spawn("tiny", "zombie", 28.5, -54, "Motion:[.003d,0d,0d]")
		p.spawn("diag", "pig", -3.5, -54, "Motion:[.0025d,0d,.0025d]")
		p.command("attribute @e[tag=drag,limit=1] air_drag_modifier base set 1.5")
		p.command("attribute @e[tag=drag,limit=1] friction_modifier base set .25")
		p.command("setblock 20 -61 6 ice")
		check := func(label string, x, vx float64, frame mobFallFrame) {
			p.t.Helper()
			tag := p.query(p.ids[label], nil)
			checkMobFallFrame(p.t, label, tag, frame)
			pos, motion := entityVectorBB(p.t, tag, "Pos"), entityVectorBB(p.t, tag, "Motion")
			if pos[0] != x || pos[2] != 6.5 || motion[0] != vx || motion[2] != 0 {
				p.t.Errorf("%s tick %d got %v %v, expected X=%g Z=6.5 dX=%g dZ=0", label, p.tick, pos, motion, x, vx)
			}
		}
		p.at(1)
		air := mobFallFrame{-54, -.0784000015258789, 0, false, 10}
		floor := mobFallFrame{-60, -.0784000015258789, 0, true, 20}
		drag := mobFallFrame{-60, -.07760000228881836, 0, true, 20}
		check("pig", .7, .18200000524520876, air)
		check("small", 4.5, 0, air)
		check("diag", -3.5, 0, air)
		check("norm", 8.7, .18200000524520876, floor)
		check("flat", 12.7, .10920001268386842, floor)
		check("drag", 16.7, .15569999217987063, drag)
		check("icy", 20.7, .17836000919342043, floor)
		check("ignore", 24.7, .18200000524520876, mobFallFrame{-54.25, -.24500000476837158, .25, false, 20})
		air.health = 20
		check("tiny", 28.503, .002730000078678131, air)
		p.at(2)
		air = mobFallFrame{-54.07840000152588, -.1552320045166016, .07840000092983246, false, 10}
		check("pig", .8820000052452087, .16562000954628006, air)
		check("small", 4.5, 0, air)
		check("diag", -3.5, 0, air)
		check("norm", 8.882000005245208, .09937201440620456, floor)
		check("flat", 12.809200012683867, .05962321385078511, floor)
		check("drag", 16.85569999217987, .12121243782405886, drag)
		check("icy", 20.87836000919342, .15906146439738508, floor)
		check("ignore", 24.882000005245207, .16562000954628006, mobFallFrame{-54.49500000476837, -.2401000093460084, .4950000047683716, false, 20})
		air.health = 20
		check("tiny", 28.503, 0, air)
	})
}

func TestMobDescentOrderParity(t *testing.T) {
	runMobAirProbe(t, "AirOrder", func(p *mobAirProbe) {
		p.spawn("stand", "armor_stand", -3.5, -52, "ShowArms:1b")
		p.spawn("blaze", "blaze", -.5, -52, "")
		p.spawn("slow", "zombie", 5.5, -52, "Motion:[0d,.3d,0d],fall_distance:3.5d")
		p.spawn("lev", "zombie", 8.5, -52, "Motion:[0d,.3d,0d],fall_distance:3.5d")
		p.spawn("gravity", "zombie", 14.5, -52, "NoGravity:1b")
		p.spawn("static", "zombie", 17.5, -52, "NoGravity:1b,fall_distance:4.625d")
		p.spawn("camel", "camel", 20.5, -52, "")
		for _, tag := range []string{"slow", "static"} {
			p.command("effect give @e[tag=" + tag + ",limit=1] slow_falling 60 0 true")
		}
		for _, tag := range []string{"lev", "gravity"} {
			p.command("effect give @e[tag=" + tag + ",limit=1] levitation 60 0 true")
		}
		p.at(1)
		p.check("slow", mobFallFrame{-51.7, .21560000419616696, 0, false, 20})
		p.check("lev", mobFallFrame{-51.7, .24500000476837158, 0, false, 20})
		p.check("gravity", mobFallFrame{-52, .009800000190734865, 0, false, 20})
		p.check("static", mobFallFrame{-52, 0, 0, false, 20})
		p.check("blaze", mobFallFrame{-52, -.0784000015258789, 0, false, 20})
		p.at(2)
		p.check("blaze", mobFallFrame{-52.04704000091553, -.12449920332031252, .047040000557899475, false, 20})
		p.at(5)
		p.check("blaze", mobFallFrame{-52.3132292781387, -.17691590928186426, .3132292777299881, false, 20})
		p.check("slow", mobFallFrame{-51.3272880994472, -.03685423147434532, .027606358751654625, false, 20})
		p.check("lev", mobFallFrame{-50.94347609496871, .12079085358819118, 0, false, 20})
		p.check("gravity", mobFallFrame{-51.92098061468957, .03193181493236214, 0, false, 20})
		p.at(15)
		before := mobFallFrame{-59.55954486952804, -1.0248092696844984, 7.559544861316681, false, 20}
		p.check("stand", before)
		before.health = 32
		p.check("camel", before)
		p.at(16)
		p.check("stand", mobFallFrame{-60, -.0784000015258789, 0, true, 20})
		p.check("camel", mobFallFrame{-60, -.0784000015258789, 0, true, 31})
		p.check("blaze", mobFallFrame{-53.549729570893504, -.19025241529259984, 1.5497295781970024, false, 20})
	})
}

func TestMobFallDataParity(t *testing.T) {
	runMobAirProbe(t, "AirTags", func(p *mobAirProbe) {
		p.spawn("edited", "pig", 2.5, -47, "NoAI:1b,fall_distance:-1.5d")
		p.spawn("wrapped", "pig", 6.5, -47, "NoAI:1b,fall_distance:8589934593L,OnGround:-1")
		p.spawn("wrong", "pig", 10.5, -47, `NoAI:1b,fall_distance:"wrong",OnGround:"wrong"`)
		frame := func(tag string, distance float64, ground bool) {
			p.t.Helper()
			p.check(tag, mobFallFrame{-47, 0, distance, ground, 10})
		}
		frame("edited", -1.5, false)
		frame("wrapped", 8589934593, true)
		frame("wrong", 0, false)
		edit := func(cmd string) {
			p.t.Helper()
			movingBorderReply(p.t, p.command("data "+cmd), "commands.data.entity.modified")
		}
		edit("modify entity @e[tag=edited,limit=1] fall_distance set value -12.33f")
		frame("edited", -12.329999923706055, false)
		edit("remove entity @e[tag=edited,limit=1] fall_distance")
		frame("edited", 0, false)
		edit(`modify entity @e[tag=wrapped,limit=1] fall_distance set value "old"`)
		frame("wrapped", 0, true)
		edit("modify entity @e[tag=wrapped,limit=1] OnGround set value 256")
		frame("wrapped", 0, false)
		edit("modify entity @e[tag=wrong,limit=1] fall_distance set value 4.23e24d")
		frame("wrong", 4.23e24, false)
		for _, tc := range []struct {
			raw    string
			ground bool
		}{
			{"-0.1d", true}, {"0.99d", false}, {"1.0d", true}, {"255L", true}, {"256L", false},
			{"4294967296d", true}, {"-4294967296d", false}, {`"true"`, false}, {"true", true}, {"false", false}, {"-255.5d", false},
		} {
			edit("modify entity @e[tag=wrapped,limit=1] OnGround set value " + tc.raw)
			frame("wrapped", 0, tc.ground)
		}
		p.at(2)
		frame("edited", 0, false)
		frame("wrapped", 0, false)
		frame("wrong", 4.23e24, false)
	})
}
