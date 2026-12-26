//go:build blackbox

package blackbox

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestPotAndBannerUpdatesParity(t *testing.T) {
	inputs := []string{
		`decorated_pot`,
		`decorated_pot{item:{id:"minecraft:torch",count:4}}`,
		`decorated_pot{sherds:["minecraft:brick","minecraft:archer_pottery_sherd","minecraft:brick","minecraft:brick"],item:{id:"minecraft:diamond",count:4}}`,
		`decorated_pot{item:{id:"stone",count:12},LootTable:"minecraft:chests/simple_dungeon",LootTableSeed:-5L}`,
		`decorated_pot{components:{"minecraft:custom_name":"Label"},item:{id:"apple",count:3}}`,
		`decorated_pot{components:{"minecraft:custom_name":"Shown","minecraft:repair_cost":3},sherds:["archer_pottery_sherd"],item:{id:"torch",count:7}}`,
		`white_banner`,
		`white_banner{CustomName:"Flag",patterns:[{pattern:"minecraft:stripe_bottom",color:"red"},{pattern:"minecraft:cross",color:"blue"}]}`,
		`pink_banner{CustomName:{text:"Label",italic:0b,bold:1b},patterns:[{pattern:"base",color:"green"}]}`,
		`purple_banner{CustomName:{text:"Flag",extra:[{text:" two",bold:1b}]},patterns:[{pattern:"globe",color:"gray"}]}`,
		`white_banner{patterns:[{pattern:"stripe_top",color:"orange"}],CustomName:"Five",components:{"minecraft:custom_data":{a:1},"minecraft:repair_cost":3}}`,
	}
	runStorageUpdates(t, "PotUpdates", inputs, "a1d7cac846c72c548f8bead66d4a9577bcf10c43ba72629c09b6b762b0dfc461")
}

// Compare the two packets for each change, including the exact NBT
// component order. A full saved record need not appear in an update.
func runStorageUpdates(t *testing.T, actor string, inputs []string, digest string) {
	t.Helper()
	tg := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(actor)}, nil)
	defer tg.cleanup()
	var first [][]byte
	for _, target := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			c := &combatClock{t: t, peer: openChatTestPeer(t, target.addr, actor)}
			c.freezeAt(4, 8.5, -59, 15, map[[2]int32]bool{{0, 0}: true})
			c.waitForEntityTicks([2]int32{0, 0})
			c.command("scoreboard objectives add FlushTicks minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
			// Covered grass beneath the floor can otherwise turn to dirt on the
			// same step, combining two writes into a section update.
			c.command("gamerule minecraft:random_tick_speed 0", "commands.gamerule.set")
			c.command("fill 2 -60 4 14 -60 11 minecraft:stone", "commands.fill.success")
			c.advance(1)
			c.waitPlayerFrames("FlushTicks", 2)
			section := server.LatestVersion().IDs.PlaySectionBlocksUpdate
			c.extra = []int32{server.IDPlayBlockEntityData, server.IDPlayBlockUpdateCB, section}
			var events []conformance.Packet
			c.observe = func(q conformance.Packet) {
				if q.ID == server.IDPlayBlockEntityData || q.ID == server.IDPlayBlockUpdateCB || q.ID == section {
					events = append(events, q)
				}
			}
			h := sha256.New()
			var all [][]byte
			for i, block := range inputs {
				x, z := 3+i%10, 9-i/10
				events = nil
				c.command(fmt.Sprintf("setblock %d -59 %d minecraft:%s strict", x, z, block), "commands.setblock.success")
				c.advance(1)
				c.waitPlayerFrames("FlushTicks", 2)
				if len(events) != 2 || events[0].ID != server.IDPlayBlockUpdateCB || events[1].ID != server.IDPlayBlockEntityData {
					t.Fatalf("%s update sequence %+v", block, events)
				}
				for _, q := range events {
					r := protocol.NewPacketReader(q.Data)
					xx, yy, zz, err := r.Position()
					if err != nil || int(xx) != x || yy != -59 || int(zz) != z {
						t.Fatalf("%s update at %d %d %d err=%v", block, xx, yy, zz, err)
					}
					if first != nil && !bytes.Equal(first[len(all)], q.Data) {
						t.Errorf("%s packet %x got %x want %x", block, q.ID, q.Data, first[len(all)])
					}
					all = append(all, bytes.Clone(q.Data))
					fmt.Fprintf(h, "%d %d %x\n", i, q.ID, q.Data)
				}
			}
			if first == nil {
				first = all
			}
			if got := fmt.Sprintf("%x", h.Sum(nil)); got != digest {
				t.Errorf("%d update packets SHA-256 %s expected %s", len(all), got, digest)
			}
		})
	}
}
