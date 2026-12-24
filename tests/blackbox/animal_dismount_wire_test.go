//go:build blackbox

package blackbox

import (
	"fmt"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/server"
)

// Compare the absolute doubles, unlink order and relative flags.
// A command mount keeps the rider and vehicle headings independent.
func TestAnimalDismountWireParity(t *testing.T) {
	runMobAirProbe(t, "SideRider", func(p *mobAirProbe) {
		t, c := p.t, p.client
		p.command("gamemode survival")
		p.command("difficulty normal")
		p.command("gamerule minecraft:spawn_mobs false")
		for i, tc := range []struct {
			kind          string
			heading, look int
			setup         string
			point         [3]float64
		}{
			{"horse", 0, 0, "clear", [3]float64{9.501752800579197, -60, 0.5000000000000001}},
			{"horse", 0, 0, "left", [3]float64{11.498247199420803, -60, 0.5}},
			{"horse", 0, 0, "wall", [3]float64{11.498247199420803, -60, 0.5}},
			{"horse", 0, 0, "step", [3]float64{9.501752800579197, -59, 0.5000000000000001}},
			{"horse", 0, 0, "two", [3]float64{9.501752800579197, -58, 0.5000000000000001}},
			{"horse", 0, 0, "hole", [3]float64{11.498247199420803, -60, 0.5}},
			{"horse", 0, 0, "ceiling", [3]float64{9.501752800579197, -58, 0.5000000000000001}},
			{"horse", 0, 0, "three", [3]float64{11.498247199420803, -60, 0.5}},
			{"horse", 44, 44, "clear", [3]float64{9.501752800579197, -60, -0.4638193949744944}},
			{"horse", 44, 44, "left", [3]float64{11.498247199420803, -60, 1.4639086014989493}},
			{"horse", 90, 90, "clear", [3]float64{10.5, -60, -0.49824719942080264}},
			{"horse", 90, 90, "left", [3]float64{10.5, -60, 1.4982471994208026}},
			{"horse", 126, 126, "clear", [3]float64{11.225181292927426, -60, -0.49824719942080264}},
			{"horse", 126, 126, "left", [3]float64{9.774818707072574, -60, 1.4982471994208026}},
			{"llama", 0, 0, "clear", [3]float64{9.749995000000126, -60, 0.5000000000000001}},
			{"llama", 0, 0, "left", [3]float64{11.250004999999874, -60, 0.5}},
			{"llama", 0, 0, "three", [3]float64{11.250004999999874, -60, 0.5}},
			{"llama", 44, 44, "clear", [3]float64{9.749995000000126, -60, -0.22413863594823324}},
			{"llama", 44, 44, "left", [3]float64{11.250004999999874, -60, 1.2242056587652392}},
			{"camel", 0, 0, "clear", [3]float64{9.34999496423734, -60, 0.5000000000000001}},
			{"camel", 0, 0, "left", [3]float64{11.65000503576266, -60, 0.5}},
			{"camel", 0, 0, "wall", [3]float64{11.65000503576266, -60, 0.5}},
			{"camel", 0, 0, "three", [3]float64{9.34999496423734, -57, 0.5000000000000001}},
			{"camel", 126, 126, "clear", [3]float64{11.335426474716176, -60, -0.6500050357626606}},
			{"camel", 126, 126, "left", [3]float64{9.664573525283824, -60, 1.6500050357626606}},
			{"strider", 0, 0, "clear", [3]float64{10.5, -60, 1.5}},
			{"strider", 0, 0, "ahead", [3]float64{11.5, -60, 1.5}},
			{"strider", 0, 0, "block", [3]float64{10.5, -59, 1.5}},
			{"strider", 0, 0, "lava", [3]float64{11.5, -60, 1.5}},
			{"strider", 0, 0, "slab", [3]float64{10.5, -59.5, 1.5}},
			{"strider", 0, 0, "pit", [3]float64{10.5, -61, 1.5}},
			{"strider", 44, 44, "clear", [3]float64{9.5, -60, 1.5}},
			{"strider", 90, 90, "clear", [3]float64{9.5, -60, 0.5}},
			{"strider", 126, 126, "clear", [3]float64{9.5, -60, -0.5}},
			{"pig", 0, 0, "clear", [3]float64{9.5, -60, 0.5}},
			{"pig", 0, 0, "step", [3]float64{11.5, -60, 0.5}},
			{"pig", 0, 0, "hole", [3]float64{11.5, -60, 0.5}},
			{"pig", 0, 0, "ceiling", [3]float64{11.5, -60, 0.5}},
			{"villager", 0, 0, "clear", [3]float64{10.5, -58.049999952316284, 0.5}},
			{"horse", 0, 71, "both", [3]float64{10.5, -60, 0.5}},
			{"horse", 0, 191, "half", [3]float64{9.501752800579197, -59.5, 0.5000000000000001}},
			{"donkey", 27, 11, "clear", [3]float64{9.501752800579197, -60, -0.00860823875570882}},
			{"mule", 27, 11, "clear", [3]float64{9.501752800579197, -60, -0.00860823875570882}},
			{"trader_llama", 27, 11, "clear", [3]float64{9.749995000000126, -60, 0.1178714828058231}},
			{"skeleton_horse", 27, 11, "clear", [3]float64{9.501752800579197, -60, -0.00860823875570882}},
			{"zombie_horse", 27, 11, "clear", [3]float64{9.501752800579197, -60, -0.00860823875570882}},
			{"camel_husk", 27, 11, "clear", [3]float64{9.34999496423734, -60, -0.08592905258217731}},
			{"strider", 0, 131, "ring", [3]float64{10.5, -58.299999952316284, 0.5}},
			{"strider", 180, 11, "clear", [3]float64{10.5, -60, 1.5}},
			{"goat", 0, 11, "clear", [3]float64{9.5, -60, 0.5}},
			{"sheep", 0, 11, "clear", [3]float64{9.5, -60, 0.5}},
			{"mooshroom", 0, 11, "clear", [3]float64{9.5, -60, 0.5}},
			{"panda", 0, 11, "clear", [3]float64{9.5, -60, 0.5}},
			{"armor_stand", 0, 11, "clear", [3]float64{10.5, -58.02499997615814, 0.5}},
			{"chicken", 0, 11, "clear", [3]float64{9.5, -60, 0.5}},
			{"zombie", 0, 11, "clear", [3]float64{10.5, -58.049999952316284, 0.5}},
			{"ravager", 0, 11, "clear", [3]float64{10.5, -57.799999952316284, 0.5}},
		} {
			t.Logf("exit %d %s yaw %d rider %d %s", i, tc.kind, tc.heading, tc.look, tc.setup)
			tag := fmt.Sprintf("side%d", i)
			target := "@e[tag=" + tag + ",limit=1]"
			hand := int32(1)
			if tc.setup == "left" {
				hand = 0
			}
			sendChatWirePacket(t, c, server.IDPlayClientInfoSB, presenceClientInformation(0, hand))
			p.query(c.EntityID, nil)
			p.command(fmt.Sprintf("tp @s 8.5 -60 .5 %d 12", tc.look))
			p.command("fill 9 -61 -1 11 -61 1 stone")
			p.command("fill 9 -60 -1 11 -56 1 air")
			switch tc.setup {
			case "wall":
				p.command("fill 9 -60 0 9 -57 0 stone")
			case "step":
				p.command("setblock 9 -60 0 stone")
			case "two":
				p.command("fill 9 -60 0 9 -59 0 stone")
			case "hole":
				p.command("setblock 9 -61 0 air")
			case "ceiling":
				p.command("setblock 9 -59 0 stone")
			case "three":
				p.command("fill 9 -60 0 9 -58 0 stone")
			case "ahead":
				p.command("fill 10 -60 1 10 -57 1 stone")
			case "block":
				p.command("setblock 10 -60 1 stone")
			case "lava":
				p.command("setblock 10 -60 1 lava")
			case "slab":
				p.command("setblock 10 -60 1 stone_slab")
			case "pit":
				p.command("setblock 10 -61 1 air")
			case "half":
				p.command("setblock 9 -60 0 stone_slab")
			case "ring":
				p.command("fill 9 -60 1 11 -58 1 stone")
				p.command("fill 9 -60 -1 11 -58 -1 stone")
				fallthrough
			case "both":
				p.command("fill 9 -60 0 9 -58 0 stone")
				p.command("fill 11 -60 0 11 -58 0 stone")
			}
			cmd := fmt.Sprintf("summon %s 10.5 -60 .5 {NoAI:1b,NoGravity:1b,Silent:1b,Tags:[%q],Owner:[I;1,2,3,4],Tame:1b,Rotation:[%df,0f]}", tc.kind, tag, tc.heading)
			if err := c.Command(cmd); err != nil {
				t.Fatal(err)
			}
			id := waitEntityAtBB(t, c, tc.kind, 10.5, -60, .5)
			movingBorderReply(t, p.command("ride @s mount "+target), "commands.ride.mount.success")
			p.stepWatching(1, func(conformance.Packet) {})
			expectDismount(t, p, id, tag, tc.point)
			p.command("tp " + target + " 20.5 -60 20.5")
		}
	})
}
