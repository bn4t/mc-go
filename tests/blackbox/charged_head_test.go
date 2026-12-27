//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Hold every victim in place until a single, witnessed world step.
// Compare the damage sequence and resulting skull independently.
func TestChargedHeadOrderParity(t *testing.T) {
	withEffectiveSpawnServers(t, func(t *testing.T, addr, dir string, save func() error) {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
		defer cancel()
		p := compactSaveOpen(t, ctx, addr, 776, effectiveDriverName)
		defer p.Close()
		d := newRespawnBlockDriver(t, ctx, p)
		d.enter("minecraft:overworld")
		d.require("time set 18000", "commands.time.set.absolute")
		const blastPos = "10.5 132 10.5"
		i := 0
		run := func(pair [3]string, kinds, via string, powered, drops, grief bool, first int, head string) {
			t.Helper()
			i++
			d.require(fmt.Sprintf("gamerule mob_griefing %t", grief), "commands.gamerule.set")
			d.reset()
			d.command("kill @e[type=item]")
			if !d.matches("unless entity @e[type=item]") {
				t.Fatal("leftover drops", i)
			}
			if pair[0] == "10.5 1 10.5" {
				d.require("tp @s 10.5 4 10.5", "commands.teleport.success.location.single")
			}
			d.require(fmt.Sprintf("gamerule mob_drops %t", drops), "commands.gamerule.set")
			var ids []int32
			for j, kind := range strings.Fields(kinds) {
				tag := fmt.Sprintf("head%dv%d", i, j)
				id := d.summonTracked(kind, pair[j+1], fmt.Sprintf("{Tags:[\"%s\"],Health:1f,NoAI:1b,Silent:1b,NoGravity:1b,PersistenceRequired:1b}", tag))
				ids = append(ids, id)
				if !d.matches(fmt.Sprintf("if data entity @e[tag=%s,limit=1] {Health:1f}", tag)) {
					t.Fatal("setup victim", i, j)
				}
			}
			if via != "" {
				sel := fmt.Sprintf("@e[tag=head%dv0,limit=1]", i)
				d.require("tp "+sel+" "+via, "commands.teleport.success.location.single")
				d.require("tp "+sel+" "+pair[1], "commands.teleport.success.location.single")
				if !d.matches("if data entity " + sel + " {Pos:[11.5d,132d,10.5d]}") {
					t.Fatal("tp", i)
				}
			}
			charge := ""
			if powered {
				charge = ",powered:1b"
			}
			src := d.summonTracked("creeper", pair[0], "{Tags:[\"headsrc\"],Fuse:1s,NoAI:1b,NoGravity:1b,Silent:1b,ignited:1b"+charge+"}")
			if !d.matches("if data entity @e[tag=headsrc,limit=1] {Fuse:1s,ignited:1b" + charge + "}") {
				t.Fatal("source setup", i)
			}
			var seq []int32
			var blast []explodePkt
			read := func(command, key string) []any {
				packets := capturePlayCommand(t, p, command, server.IDPlayDamageEvent, 0x24, server.IDPlaySystemChatCB)
				for _, q := range packets {
					switch q.ID {
					case server.IDPlayDamageEvent:
						r := protocol.NewPacketReader(q.Data)
						id, e := r.VarInt()
						if e != nil {
							t.Fatal(e)
						}
						if slices.Contains(ids, id) {
							seq = append(seq, id)
							if !bytes.Equal(q.Data, damageBodyBB(id, 35, src, src, nil)) {
								t.Fatalf("victim damage %d %x", i, q.Data)
							}
						}
					case 0x24:
						blast = append(blast, decodeExplode(t, q.Data))
					}
				}
				return movingBorderReply(t, packets, key)
			}
			read("tick step 1", "commands.tick.step.success")
			d.frozenAge++
			for j := 0; j < 80; j++ {
				args := read("time query gametime", "commands.time.query.gametime")
				if len(args) == 1 && fmt.Sprint(args[0]) == fmt.Sprint(d.frozenAge) {
					break
				}
				time.Sleep(10 * time.Millisecond)
			}
			read("time query gametime", "commands.time.query.gametime")
			if !d.matches("unless entity @e[tag=headsrc]") {
				t.Fatal("source alive", i)
			}
			for j := range strings.Fields(kinds) {
				if d.matches(fmt.Sprintf("if entity @e[tag=head%dv%d]", i, j)) {
					t.Fatal("live victim", i, j)
				}
			}
			if first == 1 {
				slices.Reverse(ids)
			}
			if !slices.Equal(seq, ids) {
				t.Errorf("trial %d damage order %v want %v", i, seq, ids)
			}
			radius, particle := float32(3), int32(30)
			if powered {
				radius = 6
			}
			if grief {
				particle = 29
			}
			if len(blast) != 1 {
				t.Fatalf("trial %d got %d blasts", i, len(blast))
			}
			e := blast[0]
			if fmt.Sprintf("%g %g %g", e.x, e.y, e.z) != pair[0] || e.radius != radius || e.particleID != particle || e.soundHolder != 700 || fmt.Sprintf("%x", e.blockParticles) != "02423f0000003f80000001453f8000003f80000001" {
				t.Errorf("trial %d blast %+v", i, e)
			}
			var heads []string
			for _, q := range d.command("execute as @e[type=item] run data get entity @s Item.id") {
				if q.ID != server.IDPlaySystemChatCB {
					continue
				}
				key, args, ok := componentArgs(fmt.Sprintf("%#x:%s", q.ID, q.Data))
				if ok && key == "commands.data.entity.query" && len(args) == 2 {
					item := strings.Trim(playerRotationTextBB(args[1]), "\"")

					if strings.Contains(item, "_head") || strings.Contains(item, "_skull") {
						heads = append(heads, item)
					}
				}
			}
			if head != "" {
				head = "minecraft:" + head
			}
			if strings.Join(heads, " ") != head {
				t.Errorf("trial %d %s heads %v want %q", i, kinds, heads, head)
			}
			d.expectAge(d.frozenAge)
		}
		for _, example := range []struct {
			kinds          string
			powered, drops bool
			head           string
		}{
			{"zombie", true, true, "zombie_head"},
			{"zombie zombie", true, true, "zombie_head"},
			{"zombie", false, true, ""},
			{"zombie", true, false, ""},
			{"skeleton", true, true, "skeleton_skull"},
			{"creeper", true, true, "creeper_head"},
			{"piglin", true, true, "piglin_head"},
			{"wither_skeleton", true, true, "wither_skeleton_skull"},
			{"cow", true, true, ""},
			{"cow zombie", true, true, "zombie_head"},
			{"zombie skeleton", true, true, "zombie_head"},
			{"skeleton zombie", true, true, "skeleton_skull"},
		} {
			run([3]string{blastPos, "13.5 132 10.5", "13.5 132 11.5"}, example.kinds, "", example.powered, example.drops, false, 0, example.head)
		}
		// A zombie and skeleton straddle section boundaries. The last
		// three checks move the zombie away and return it before the step.
		for _, pair := range []struct {
			source, zombie, skeleton, via string
			first                         int
		}{
			{"10.5 132 10.5", "16.5 132 10.5", "15.5 132 10.5", "", 1},
			{"10.5 132 10.5", "15.5 132 10.5", "16.5 132 10.5", "", 0},
			{"10.5 132 10.5", "10.5 132 16.5", "10.5 132 15.5", "", 1},
			{"10.5 132 10.5", "10.5 132 15.5", "10.5 132 16.5", "", 0},
			{"10.5 140 10.5", "10.5 144 10.5", "10.5 143 10.5", "", 1},
			{"10.5 140 10.5", "10.5 143 10.5", "10.5 144 10.5", "", 0},
			{"0.5 132 10.5", "-1.5 132 10.5", "1.5 132 10.5", "", 0},
			{"0.5 132 10.5", "1.5 132 10.5", "-1.5 132 10.5", "", 1},
			{"10.5 132 0.5", "10.5 132 -1.5", "10.5 132 1.5", "", 1},
			{"10.5 132 0.5", "10.5 132 1.5", "10.5 132 -1.5", "", 0},
			{"15.5 132 15.5", "16.5 132 14.5", "14.5 132 16.5", "", 1},
			{"15.5 132 15.5", "14.5 132 16.5", "16.5 132 14.5", "", 0},
			{"10.5 143 15.5", "10.5 144 14.5", "10.5 142 16.5", "", 0},
			{"10.5 143 15.5", "10.5 142 16.5", "10.5 144 14.5", "", 1},
			{"10.5 132 10.5", "14.5 132 10.5", "11.5 132 10.5", "", 0},
			{"10.5 132 10.5", "11.5 132 10.5", "14.5 132 10.5", "", 0},
			{"10.5 1 10.5", "11.5 -1 10.5", "13.5 1 10.5", "", 1},
			{"10.5 1 10.5", "13.5 1 10.5", "11.5 -1 10.5", "", 0},
			{"10.5 132 10.5", "11.5 132 10.5", "14.5 132 10.5", "17.5 132 10.5", 1},
			{"10.5 132 10.5", "11.5 132 10.5", "14.5 132 10.5", "13.5 132 10.5", 0},
			{"10.5 132 10.5", "11.5 132 10.5", "14.5 132 10.5", "11.5 144 10.5", 1},
		} {
			head := "zombie_head"
			if pair.first == 1 {
				head = "skeleton_skull"
			}
			run([3]string{pair.source, pair.zombie, pair.skeleton}, "zombie skeleton", pair.via, true, true, false, pair.first, head)
		}
		for _, power := range []bool{false, true} {
			head := ""
			if power {
				head = "zombie_head"
			}
			run([3]string{blastPos, "13.5 132 10.5", "12.5 132 10.5"}, "zombie skeleton", "", power, true, true, 0, head)
		}
	})
}
