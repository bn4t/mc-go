//go:build blackbox

package blackbox

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"mc-go/internal/protocol"
)

func TestSpearPlayerParity(t *testing.T) {
	tg := requireBlackboxFiles(t, map[string]string{"view-distance": "2"}, map[string]string{"ops.json": opsJSONFor("Walker", "Watcher")}, nil)
	defer tg.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			w, sink, actor := joinCombatPlayer(t, target.addr, "Walker", "2.5 -60 0.5")
			_, peer, victim := joinCombatPlayer(t, target.addr, "Watcher", "2.5 -60 4.5")

			setupPlayerTickBarrierBB(t, w)
			sendCommand(t, w, "gamerule minecraft:natural_health_regeneration false")
			sendCommand(t, w, "item replace entity @s weapon.mainhand with iron_spear")
			// Measured LpVec3 bodies after the target entity ID. Grounded
			// knockback includes half of the pre-hit vertical velocity.
			const standing = "f9ff7ffeebed"
			const full = "f9ffb3315c59"
			const half = "f9ff99992925"
			for _, step := range []struct {
				name                         string
				hp, wear                     float64
				attackerMotion, victimMotion string
				hit                          bool
			}{
				{"adventure", 17, 1, standing, full, true},
				{"resist", 14, 2, "", half, true},
				{"fullResistance", 11, 3, "", standing, true},
				{"pvpOff", 11, 3, "", "", false},
				{"team", 11, 3, "", "", false},
				{"creative", 11, 4, full, "", true},
				{"spectator", 11, 4, "", "", false},
			} {
				stage := step.name
				ticks := 32
				switch stage {
				case "fullResistance":
					sendCommand(t, w, "attribute Watcher knockback_resistance base set 1")
				case "pvpOff":
					sendCommand(t, w, "attribute Watcher knockback_resistance base set 0")
					sendCommand(t, w, "gamerule minecraft:pvp false")
				case "team":
					sendCommand(t, w, "gamerule minecraft:pvp true")
					sendCommand(t, w, "team add pals")
					sendCommand(t, w, "team join pals @a")
					sendCommand(t, w, "team modify pals friendlyFire false")
				case "adventure":
					ticks = 75
				case "resist":
					sendCommand(t, w, "attribute Watcher knockback_resistance base set 0.5")
				default:
					sendCommand(t, w, "team leave @a")
					sendCommand(t, w, "attribute Watcher knockback_resistance base set 0")
					sendCommand(t, w, "gamemode "+stage+" Watcher")
				}
				lines, observer := captureSpearJabs(t, w, sink, peer, stage, ticks, 1)
				var damage, health protocol.Buffer
				if step.victimMotion != "" {
					damage.VarInt(victim)
					damage.VarInt(37) // spear
					damage.VarInt(actor + 1)
					damage.VarInt(actor + 1)
					damage.Bool(false)
					health.Float(float32(step.hp))
					health.VarInt(20)
					health.Float(5)
				}
				for i, ls := range [][]string{lines, observer} {
					var want []string
					var sounds []int32
					if step.hit {
						sounds = append(sounds, 1528)
					}
					if i == 1 {
						sounds = append(sounds, 1529, 0)
					}
					if got := piercingEvents(t, ls, actor); !slices.Equal(got, sounds) {
						t.Errorf("%s viewer %d spear events %v, want %v", stage, i, got, sounds)
					}
					if i == 1 && stage == "adventure" {
						want = append(want, "0x43:")
					}
					if len(damage.Bytes()) > 0 {
						want = append(want, fmt.Sprintf("0x19:%x", damage.Bytes()))
						if i == 0 {
							want = append(want, "hurt")
						}
					}
					if velocity := []string{step.attackerMotion, step.victimMotion}[i]; velocity != "" {
						want = append(want, "motion:"+velocity)
					}
					if i == 1 && len(health.Bytes()) > 0 {
						want = append(want, fmt.Sprintf("0x68:%x", health.Bytes()))
					}
					if got := spearPlayerPackets(t, ls, victim); !slices.Equal(got, want) {
						t.Errorf("%s viewer %d packets %v, want %v", stage, i, got, want)
					}
				}
				if hp := nbtFloatOf(t, sink, w, "Watcher", "Health"); hp != step.hp {
					t.Errorf("%s health %g want %g", stage, hp, step.hp)
				}
				if wear := nbtFloatOf(t, sink, w, "@s", `SelectedItem.components."minecraft:damage"`); wear != step.wear {
					t.Errorf("%s wear %g want %g", stage, wear, step.wear)
				}
			}
		})
	}
}

func spearPlayerPackets(t *testing.T, lines []string, victim int32) []string {
	t.Helper()
	var got []string
	for _, l := range lines {
		pre, b, _ := strings.Cut(l, ":")
		switch pre {
		case "0x19", "0x43", "0x68", "0x2a":
			got = append(got, fmt.Sprintf("%s:%x", pre, b))
		case "0x65", "0x75":
			id, n, err := protocol.ReadVarIntFromBytes([]byte(b))
			if err != nil {
				t.Fatal(err)
			}
			if pre == "0x65" && id == victim {
				got = append(got, fmt.Sprintf("motion:%x", b[n:]))
			}
			if pre == "0x75" && id == 1313 {
				// Hurt sound at the victim's feet, players category, volume and pitch 1.
				if len(b) != n+29 || fmt.Sprintf("%x", b[n:n+21]) != "0700000014fffffe20000000243f8000003f800000" {
					t.Fatalf("hurt sound %x", b)
				}
				got = append(got, "hurt")
			}
		}
	}
	return got
}
