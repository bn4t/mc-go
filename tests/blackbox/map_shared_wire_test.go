//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"crypto/sha256"
	"mc-go/conformance"
	"mc-go/internal/server"
	"reflect"
	"testing"
	"time"
)

// Joining order differs from picking up this map. The second player to
// connect paints it, puts it down, then takes a copy after the peer.
func TestSharedMapTerrainParity(t *testing.T) {
	const first, second = "ExploreBag", "ExplorePaint"
	tg, _ := startHeldMaps(t, "minecraft:overworld", 0, []int8{0}, first, second)
	defer tg.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
			defer cancel()
			bag := compactSaveOpen(t, ctx, host.addr, 776, first)
			defer bag.Close()
			hand := compactSaveOpen(t, ctx, host.addr, 776, second)
			defer hand.Close()
			handPos, bagPos := [3]float64{8.5, -60, .5}, [3]float64{-11.5, -60, 7.5}
			placeNoteUsePlayer(t, ctx, bag, bagPos)
			placeNoteUsePlayer(t, ctx, hand, handPos)
			p := &entityReachProbe{movingBorderDriver: &movingBorderDriver{t: t, ctx: ctx, client: hand}}
			q := &entityReachProbe{movingBorderDriver: &movingBorderDriver{t: t, ctx: ctx, client: bag}}
			movingBorderReply(t, p.command("tick freeze"), "commands.tick.status.frozen")
			movingBorderReply(t, p.command("gamemode survival"), "commands.gamemode.success.self")
			movingBorderReply(t, q.command("gamemode survival"), "commands.gamemode.success.self")
			enableInventoryClock(p)
			age := p.age()
			var packets [2][]lockedMapWirePacket
			watch := func(i int) func(conformance.Packet) {
				return func(f conformance.Packet) {
					if f.ID != server.LatestVersion().IDs.PlayMapItemData {
						return
					}
					u := readLockedMapWirePacket(t, f.Data)
					packets[i] = append(packets[i], u)
				}
			}
			run := func(label string, observer int, cmd, key string) {
				t.Helper()
				owner := []*entityReachProbe{p, q}[observer]
				notePowerCommand(t, ctx, owner.client, cmd, key, label, watch(observer))
				for range 9 {
					waitInventoryFrames(p, watch(0))
				}
				noteUseFence(t, ctx, q.client, label+"-peer", watch(1))
				noteUseFence(t, ctx, p.client, label+"-holder", watch(0))
			}
			check := func(label string, holder, peer []lockedMapWirePacket) {
				t.Helper()
				for i, expected := range [2][]lockedMapWirePacket{holder, peer} {
					if len(packets[i]) != len(expected) {
						t.Fatalf("%s audience %d got %d map packets, want %d", label, i, len(packets[i]), len(expected))
					}
					for j, want := range expected {
						got := packets[i][j]
						if !reflect.DeepEqual(got, want) {
							actualColors, wantColors := sha256.Sum256(got.colors), sha256.Sum256(want.colors)
							got.colors, want.colors = nil, nil
							t.Fatalf("%s audience %d packet %d got %+v colors %x, want %+v colors %x", label, i, j, got, actualColors, want, wantColors)
						}
					}
				}
				packets = [2][]lockedMapWirePacket{}
			}
			full := func(colors []byte, markers ...lockedMapWireDecoration) lockedMapWirePacket {
				return lockedMapWirePacket{id: 12, decorationsPresent: true, decorations: markers, width: 128, height: 128, colors: colors}
			}
			dots := func(markers ...lockedMapWireDecoration) []lockedMapWirePacket {
				return []lockedMapWirePacket{{id: 12, decorationsPresent: true, decorations: markers}}
			}
			patch := func(x, z byte, colors ...byte) []lockedMapWirePacket {
				return []lockedMapWirePacket{{id: 12, x: x, y: z, width: 1, height: byte(len(colors)), colors: colors}}
			}
			holder := lockedMapWireDecoration{x: 17, z: 1, rotation: 8}
			peer := lockedMapWireDecoration{x: -22, z: 15, rotation: 8}
			grass := bytes.Repeat([]byte{5}, 128*128)
			initial := bytes.Clone(grass)
			for z := range 128 {
				initial[z*128] = 0
			}
			const changed = "commands.item.entity.set.success.single"
			const filled = "minecraft:filled_map[map_id=12]"
			run("first-hand", 0, "item replace entity @s hotbar.0 with "+filled, changed)
			requireLockedMapWireHeld(t, p.query(hand.EntityID, watch(0)), 12)
			check("first-hand", []lockedMapWirePacket{full(initial, holder), {id: 12, width: 1, height: 128, colors: grass[:128]}}, nil)
			run("peer-bag", 1, "item replace entity @s inventory.0 with "+filled, changed)
			requireLockedMapInBag(t, q.query(bag.EntityID, watch(1)), 12, true)
			check("peer-bag", dots(holder, peer), []lockedMapWirePacket{full(grass, holder, peer)})
			run("wool", 0, "setblock 4 -60 -5 red_wool", "commands.setblock.success")
			red := patch(68, 59, 114, 4)
			check("wool", red, red)
			run("retire", 0, "item replace entity @s hotbar.0 with air", changed)
			check("retire", nil, dots(peer))
			run("no-hand", 1, "setblock 4 -60 -5 air", "commands.setblock.success")
			check("no-hand", nil, nil)
			run("peer-paints", 1, "item replace entity @s weapon.offhand with "+filled, changed)
			check("peer-paints", nil, patch(68, 59, 5, 5))
			run("return", 0, "item replace entity @s inventory.1 with "+filled, changed)
			check("return", []lockedMapWirePacket{full(grass, peer, holder)}, dots(peer, holder))
			run("opposite", 1, "setblock -11 -60 -2 diamond_block", "commands.setblock.success")
			diamond := patch(53, 62, 126, 4)
			check("opposite", diamond, diamond)
			p.expectAge(age)
		})
	}
}
