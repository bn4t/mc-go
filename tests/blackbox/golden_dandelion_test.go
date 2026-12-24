//go:build blackbox

package blackbox

import (
	"bytes"
	"fmt"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func useGoldenFlower(t *testing.T, p *entityReachProbe, id, hand int32, label string, watch func(conformance.Packet)) {
	t.Helper()
	var b protocol.Buffer
	b.VarInt(id)
	b.VarInt(hand)
	b.Raw(lpVec3(0, .2, 0))
	b.Bool(false)
	sendChatWirePacket(t, p.client, server.IDPlayInteractSB, b.Bytes())
	noteUseFence(t, p.ctx, p.client, label, watch)
}

// The sound is anchored at the center of the block containing the
// animal, including the negative Y coordinate. Only the seed varies.
func checkGoldenSound(t *testing.T, body []byte, locked bool) {
	t.Helper()
	var want protocol.Buffer
	if locked {
		want.VarInt(754)
	} else {
		want.VarInt(755)
	}
	want.VarInt(7)
	want.Int(84)
	want.Int(-476)
	want.Int(4)
	want.Float(1)
	want.Float(1)
	if len(body) != want.Len()+8 || !bytes.Equal(body[:want.Len()], want.Bytes()) {
		t.Fatalf("golden dandelion locked=%t sound %x, want %x and seed", locked, body, want.Bytes())
	}
}

func TestGoldenDandelionParity(t *testing.T) {
	runAnimalViewers(t, func(t *testing.T, p, q *entityReachProbe) {
		p.command("gamemode survival")
		for i, name := range []string{
			"goat", "cow", "sheep", "rabbit", "chicken", "mooshroom",
			"pig", "bee", "axolotl", "armadillo", "fox", "strider",
			"cat", "wolf", "panda", "sniffer", "turtle", "hoglin",
			"polar_bear", "happy_ghast", "ocelot", "dolphin", "squid", "glow_squid",
			"nautilus", "horse", "camel", "donkey", "mule", "llama",
			"trader_llama", "tadpole",
		} {
			checkGoldenFlower(t, p, q, i, name, true, false)
		}
		p.command("gamemode creative")
		checkGoldenFlower(t, p, q, 40, "sniffer", true, true)
		checkGoldenFlower(t, p, q, 41, "tadpole", true, true)
		checkGoldenFlower(t, p, q, 42, "goat", true, true)
		p.command("gamemode survival")
		for i, name := range []string{"cow", "skeleton_horse", "zombie_horse", "villager", "wandering_trader"} {
			checkGoldenFlower(t, p, q, 50+i, name, false, false)
		}
	})
}

func checkGoldenFlower(t *testing.T, p, q *entityReachProbe, i int, name string, accepted, unlock bool) {
	t.Helper()
	tag := fmt.Sprintf("flower%d", i)
	age := int32(-200)
	if name == "cow" && !accepted {
		age = 0
	}
	if name == "tadpole" {
		age = 15
	}
	cmd := fmt.Sprintf(`summon %s 10.875 -60 .625 {Age:%d,AgeLocked:%t,ForcedAge:31,Silent:1b,NoAI:1b,NoGravity:1b,Tags:["%s"]}`, name, age, unlock, tag)
	if err := p.client.Command(cmd); err != nil {
		t.Fatal(err)
	}
	id := waitEntityAtBB(t, p.client, name, 10.875, -60, .625)
	if name == "wandering_trader" {
		age = 0
		if d := p.query(id, nil); d["Age"] != int32(0) {
			t.Fatalf("trader summoned with age %v", d["Age"])
		}
		target := "@e[tag=" + tag + ",limit=1]"
		p.command("data merge entity " + target + " {Age:314}")
		if d := p.query(id, nil); d["Age"] != int32(314) {
			t.Fatalf("trader positive age %v", d["Age"])
		}
		p.command("data merge entity " + target + " {Age:-55}")
	}
	hand := int32(i % 2)
	var hands [2]noteUseStack
	hands[hand] = noteUseStack{"minecraft:golden_dandelion", 3}
	hands[1-hand] = noteUseStack{"minecraft:stone", 5}
	p.command("clear @s")
	for j, slot := range []string{"mainhand", "offhand"} {
		p.command(fmt.Sprintf("item replace entity @s weapon.%s with %s %d", slot, hands[j].Item, hands[j].Count))
	}
	checkHands := func(tx int32) {
		t.Helper()
		if got := queryNoteUseHands(t, p.ctx, p.client, tx); got != hands {
			t.Fatalf("%s hands %v want %v", name, got, hands)
		}
	}
	checkHands(2000 + int32(i)*2)
	check := func(d map[string]any, locked bool) {
		t.Helper()
		var forced any = int32(31)
		if name == "tadpole" {
			forced = nil
		}
		if d["Age"] != age || d["ForcedAge"] != forced || d["AgeLocked"] != map[bool]int8{true: 1, false: 0}[locked] {
			t.Fatalf("%s age %v forced %v locked %v want %d %v %t", name, d["Age"], d["ForcedAge"], d["AgeLocked"], age, forced, locked)
		}
	}
	check(p.query(id, nil), unlock)
	check(q.query(id, nil), unlock)
	var sounds [2][][]byte
	observe := func(side int) func(conformance.Packet) {
		return func(pkt conformance.Packet) {
			switch pkt.ID {
			case server.LatestVersion().IDs.PlaySound:
				if !accepted {
					r := protocol.NewPacketReader(pkt.Data)
					n, _ := r.VarInt()
					if n != 754 && n != 755 {
						return
					}
				}
				sounds[side] = append(sounds[side], bytes.Clone(pkt.Data))
			case server.IDPlayEntityAnimation, server.LatestVersion().IDs.PlaySoundEntity:
				if accepted {
					t.Fatalf("%s unexpected packet %x %x", name, pkt.ID, pkt.Data)
				}
			}
		}
	}
	useGoldenFlower(t, p, id, hand, tag, observe(0))
	if accepted {
		age = -24000
		if name == "sniffer" {
			age = -48000
		}
		if name == "tadpole" {
			age = 0
		}
		if !unlock {
			hands[hand].Count--
		}
	}
	locked := accepted && !unlock
	for side, viewer := range []*entityReachProbe{p, q} {
		d := viewer.query(id, observe(side))
		check(d, locked)
		if locked && d["PersistenceRequired"] != int8(1) {
			t.Fatalf("%s did not become persistent", name)
		}
		if !accepted && len(sounds[side]) != 0 || accepted && len(sounds[side]) != 1 {
			t.Fatalf("%s viewer %d sounds %x", name, side, sounds[side])
		}
		if accepted {
			checkGoldenSound(t, sounds[side][0], locked)
		}
	}
	if accepted && !bytes.Equal(sounds[0][0], sounds[1][0]) {
		t.Fatalf("%s different seeds", name)
	}
	checkHands(2001 + int32(i)*2)
	p.command("tp @e[tag=" + tag + ",limit=1] 30.5 -60 20.5")
}
