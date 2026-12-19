//go:build blackbox

package blackbox

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"mc-go/internal/protocol"
)

func TestSpearPiercingParity(t *testing.T) {
	tg := requireBlackboxFiles(t, map[string]string{"view-distance": "2"}, map[string]string{"ops.json": opsJSONFor("Walker", "Watcher")}, nil)
	defer tg.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			w, sink, eid := joinCombatPlayer(t, target.addr, "Walker", "2.5 -60 0.5")
			_, peer, _ := joinCombatPlayer(t, target.addr, "Watcher", "5 -60 3")
			setupPlayerTickBarrierBB(t, w)
			sendCommand(t, w, "item replace entity @s weapon.mainhand with iron_spear")
			positions := []string{"1", "3", "4.9", "5.5"}
			for _, step := range []struct {
				name            string
				health          []float64
				owner, observer []int32
			}{
				// Sound holder IDs on the wire. Zero marks the actor's main-hand animation.
				{"miss", nil, nil, []int32{1529, 0}},
				{"hit", []float64{20, 17, 17, 20}, []int32{1528}, []int32{1528, 1529, 0}},
				{"wall", []float64{20, 17, 17, 20}, nil, []int32{1529, 0}},
				{"wood", []float64{20, 16, 16, 20}, []int32{1531}, []int32{1531, 1532, 0}},
				{"creative", []float64{20, 15, 15, 19}, []int32{1531}, []int32{1531, 1532, 0}},
				{"spectator", []float64{20, 15, 15, 19}, nil, nil},
			} {
				switch step.name {
				case "hit":
					for _, z := range positions {
						sendCommand(t, w, "summon villager 2.5 -60 "+z+" {NoAI:1b,NoGravity:1b,Silent:1b}")
					}
				case "creative", "spectator":
					sendCommand(t, w, "gamemode "+step.name+" @s")
				case "wall":
					sendCommand(t, w, "setblock 2 -59 2 stone")
				case "wood":
					sendCommand(t, w, "setblock 2 -59 2 air")
					sendCommand(t, w, "item replace entity @s weapon.mainhand with wooden_spear")
				}
				// Even a miss consumes the charge. The immediate repeat must be silent.
				lines, observer := captureSpearJabs(t, w, sink, peer, step.name, 32, 2)
				if got := piercingEvents(t, lines, eid); !slices.Equal(got, step.owner) {
					t.Errorf("%s user events %v, want %v", step.name, got, step.owner)
				}
				if got := piercingEvents(t, observer, eid); !slices.Equal(got, step.observer) {
					t.Errorf("%s observer events %v, want %v", step.name, got, step.observer)
				}
				if step.health == nil {
					continue
				}
				if got := nbtFloatOf(t, sink, w, "@s", `SelectedItem.components."minecraft:damage"`); got != 2 {
					t.Errorf("%s wear %g, want 2", step.name, got)
				}
				for i, want := range step.health {
					sel := "@e[type=villager,x=2.5,y=-60,z=" + positions[i] + ",sort=nearest,limit=1]"
					if got := nbtFloatOf(t, sink, w, sel, "Health"); got != want {
						t.Errorf("%s target z=%s health %g, want %g", step.name, positions[i], got, want)
					}
				}
			}
		})
	}
}

// Wait for charge, then retain both clients' packets through the health
// and motion updates that can follow the initial attack by a player tick.
func captureSpearJabs(t *testing.T, w *protocol.Writer, sink, peer *chatSink, stage string, chargeTicks, count int) ([]string, []string) {
	t.Helper()
	t.Helper()
	return captureCombatAction(t, w, sink, peer, stage, chargeTicks, func() {
		for range count {
			sendDig(t, w, 7, 0, 0, 0, 0)
		}
	})
}

func piercingEvents(t *testing.T, lines []string, eid int32) []int32 {
	t.Helper()
	var events []int32
	for _, line := range lines {
		prefix, b, _ := strings.Cut(line, ":")
		if prefix != "0x2" && prefix != "0x75" {
			continue
		}
		id, n, err := protocol.ReadVarIntFromBytes([]byte(b))
		if err != nil {
			t.Fatal(err)
		}
		if prefix == "0x2" {
			if id == eid {
				if b[n:] != "\x00" {
					t.Fatalf("swing %x", b)
				}
				events = append(events, 0)
			}
			continue
		}
		if id < 1527 || id > 1532 {
			continue
		}
		var body protocol.Buffer
		body.VarInt(7)
		body.Int(20)
		body.Int(-480)
		body.Int(4)
		body.Float(1)
		body.Float(1)
		// Only the random seed varies.
		if len(b) != n+len(body.Bytes())+8 || !bytes.HasPrefix([]byte(b[n:]), body.Bytes()) {
			t.Fatalf("spear sound %x", b)
		}
		events = append(events, id)
	}
	return events
}
