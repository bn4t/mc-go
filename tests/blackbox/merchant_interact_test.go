//go:build blackbox

package blackbox

import (
	"bytes"
	"fmt"
	"math"
	"slices"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func askMerchant(p *entityReachProbe, id, hand int32) {
	p.t.Helper()
	var use protocol.Buffer
	use.VarInt(id)
	use.VarInt(hand)
	use.Byte(0)
	use.Bool(false)
	sendChatWirePacket(p.t, p.client, server.IDPlayInteractSB, use.Bytes())
}

// The four registered neutral voices have random pitch and seed. Only
// these holders, at the summoned merchant, enter the comparison.
func tradeVoice(t *testing.T, pkt conformance.Packet, baby bool) int32 {
	t.Helper()
	return tradeVoiceAt(t, pkt, baby, 4)
}
func tradeVoiceAt(t *testing.T, pkt conformance.Packet, baby bool, wantZ int32) int32 {
	t.Helper()
	if pkt.ID != server.LatestVersion().IDs.PlaySound && pkt.ID != server.LatestVersion().IDs.PlaySoundEntity {
		return 0
	}
	r := protocol.NewPacketReader(pkt.Data)
	holder, err := r.VarInt()
	if err != nil {
		t.Fatal(err)
	}
	sound := holder - 1
	if sound != 1699 && sound != 1701 && sound != 1731 && sound != 1734 {
		return 0
	}
	if pkt.ID != server.LatestVersion().IDs.PlaySound {
		t.Fatalf("entity sound instead of positional merchant voice: %x", pkt.Data)
	}
	source, a := r.VarInt()
	x, b := r.Int()
	y, c := r.Int()
	z, d := r.Int()
	vol, e := r.Float()
	pitch, f := r.Float()
	_, g := r.Long()
	center := 1.0
	if baby {
		center = 1.5
	}
	if a != nil || b != nil || c != nil || d != nil || e != nil || f != nil || g != nil || r.Remaining() != 0 || source != 6 || x != 84 || y != -480 || z != wantZ || vol != 1 || !(math.Abs(float64(pitch)-center) <= .200001) {
		t.Fatalf("invalid merchant voice %x", pkt.Data)
	}
	return sound
}

func TestMerchantRefusalParity(t *testing.T) {
	const user = "ShopRefuse"
	runMobAirProbe(t, user, func(probe *mobAirProbe) {
		p := probe.entityReachProbe
		t := p.t
		p.command("gamemode survival")
		p.command("gamerule minecraft:spawn_mobs false")
		enableInventoryClock(p)
		p.command("scoreboard objectives add Speak minecraft.custom:minecraft.talked_to_villager")
		p.command("scoreboard objectives setdisplay sidebar Speak")
		var talks int32
		for i, tc := range []struct {
			kind, extra                     string
			hand                            int32
			baby, silent, shake, talk, step bool
		}{
			{kind: "villager", shake: true, talk: true},
			{kind: "villager", hand: 1},
			{kind: "villager", extra: `,VillagerData:{profession:"nitwit"}`, shake: true, talk: true},
			{kind: "villager", extra: `,VillagerData:{profession:"farmer"},Offers:{Recipes:[]}`, shake: true, talk: true},
			{kind: "wandering_trader", extra: ",Offers:{Recipes:[]}", talk: true},
			{kind: "wandering_trader", extra: ",Offers:{Recipes:[]}", hand: 1},
			{kind: "villager", extra: ",Age:-600", baby: true, shake: true},
			{kind: "villager", extra: ",Age:-600", hand: 1, baby: true, shake: true},
			{kind: "villager", extra: ",Age:-600,Silent:1b", hand: 1, baby: true, silent: true, shake: true},
			{kind: "villager", extra: ",Silent:1b", silent: true, shake: true, talk: true, step: true},
		} {
			t.Logf("%d %s hand %d %s", i, tc.kind, tc.hand, tc.extra)
			tag := fmt.Sprintf("refuse%d", i)
			cmd := fmt.Sprintf(`summon %s 10.5 -60 .5 {Tags:[%q],NoAI:1b,NoGravity:1b%s}`, tc.kind, tag, tc.extra)
			if err := p.client.Command(cmd); err != nil {
				t.Fatal(err)
			}
			id := waitEntityAtBB(t, p.client, tc.kind, 10.5, -60, .5)
			p.query(id, nil)
			waitInventoryFrames(p, func(conformance.Packet) {})
			var seen []string
			observe := func(q conformance.Packet) {
				if sound := tradeVoice(t, q, tc.baby); sound != 0 {
					seen = append(seen, fmt.Sprintf("voice%d", sound))
				}
				switch q.ID {
				case server.IDPlayUpdateScore:
					seen = append(seen, fmt.Sprintf("stat%x", q.Data))
				case server.IDPlayEntityMetadata:
					r := protocol.NewPacketReader(q.Data)
					eid, err := r.VarInt()
					if err != nil || eid != id {
						return
					}
					if len(q.Data) > 4 && bytes.Equal(q.Data[len(q.Data)-4:len(q.Data)-2], []byte{18, 1}) && q.Data[len(q.Data)-1] == 255 {
						seen = append(seen, fmt.Sprintf("shake%d", q.Data[len(q.Data)-2]))
					}
				case server.IDPlayOpenScreen, server.IDPlayMerchantOffers, server.IDPlayContainerContent, server.IDPlayEntityAnimation:
					t.Fatalf("unexpected packet %x %x", q.ID, q.Data)
				}
			}
			check := func(want []string) {
				t.Helper()
				if !slices.Equal(seen, want) {
					t.Fatalf("received %v, want %v", seen, want)
				}
				seen = nil
			}
			for attempt := range 2 {
				askMerchant(p, id, tc.hand)
				waitInventoryFrames(p, observe)
				data := p.query(id, observe)
				offers, ok := data["Offers"].(map[string]any)
				if ok == tc.baby || len(offers) != 0 {
					t.Fatalf("offers after refusal %#v", data["Offers"])
				}
				var want []string
				if tc.shake && !tc.silent {
					want = append(want, "voice1699")
				}
				if tc.talk {
					talks++
					var score protocol.Buffer
					score.String(user)
					score.String("Speak")
					score.VarInt(talks)
					score.Bool(false)
					score.Bool(false)
					want = append(want, fmt.Sprintf("stat%x", score.Bytes()))
				}
				if tc.shake && attempt == 0 {
					want = append(want, "shake40")
				}
				check(want)
			}
			if tc.step {
				probe.stepWatching(42, observe)
				waitInventoryFrames(p, observe)
				var want []string
				for n := 39; n >= 0; n-- {
					want = append(want, fmt.Sprintf("shake%d", n))
				}
				check(want)
			}
			p.command("tp @e[tag=" + tag + ",limit=1] 70.5 -60 30.5")
		}
	})
}
