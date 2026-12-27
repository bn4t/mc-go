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

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

const respawnBlockStand = "tp @s 10.5 132 8.5 0 0"

// A dry, loaded platform at exactly the same position in each world.
// Keep the dimension change, teleport and terrain receipts separate.
type respawnBlockDriver struct {
	*movingBorderDriver
	frozenAge int64
}

func (d *respawnBlockDriver) require(c, key string) {
	d.t.Helper()
	movingBorderReply(d.t, d.command(c), key)
}

func (d *respawnBlockDriver) matches(condition string) bool {
	const token = "respawn-block-condition"
	return slices.ContainsFunc(d.command("execute "+condition+" run tellraw @s \""+token+"\""), func(p conformance.Packet) bool { return compactSaveLiteralToken(p, token) })
}

func newRespawnBlockDriver(t *testing.T, ctx context.Context, p *conformance.PlayClient) *respawnBlockDriver {
	t.Helper()
	d := &respawnBlockDriver{movingBorderDriver: &movingBorderDriver{t: t, ctx: ctx, client: p}}
	awaitSleepColumn(t, p, 0, 0)
	cmd := d.require
	cmd("tick freeze", "commands.tick.status.frozen")
	d.frozenAge = d.age()
	cmd("gamerule spawn_mobs false", "commands.gamerule.set")
	cmd("gamerule mob_griefing false", "commands.gamerule.set")
	cmd("gamerule tnt_explodes false", "commands.gamerule.set")
	cmd("gamerule block_explosion_drop_decay false", "commands.gamerule.set")
	cmd("time set 6000", "commands.time.set.absolute")
	cmd("gamemode creative", "commands.gamemode.success.self")

	return d
}

func (d *respawnBlockDriver) enter(dim string) {
	d.t.Helper()
	t, p, cmd, match := d.t, d.client, d.require, d.matches
	if dim != "minecraft:overworld" {
		if err := p.Command("execute in " + dim + " run " + respawnBlockStand); err != nil {
			t.Fatal(err)
		}
		resp := mixedWait(t, p, func(q conformance.Packet) bool { return q.ID == server.IDPlayRespawn })
		info := decodeRespawnBlackbox(t, dim, resp.Data)
		if info.dim != dim {
			t.Fatal(info.dim)
		}
		at := mixedWait(t, p, func(q conformance.Packet) bool { return q.ID == server.IDPlaySyncPos })
		checkAnchorSync(t, dim, at.Data, [3]float64{10.5, 132, 8.5}, 0, 0)
		mixedSend(t, p, server.IDPlayPlayerLoadedSB, nil)
		have := false
		mixedWait(t, p, func(q conformance.Packet) bool {
			if q.ID == server.IDPlayChunkData {
				r := protocol.NewPacketReader(q.Data)
				x, e := r.Int()
				z, u := r.Int()
				have = have || e == nil && u == nil && x == 0 && z == 0
			}
			return have && q.ID == server.IDPlayChunkBatchDone
		})
	} else {
		cmd(respawnBlockStand, "commands.teleport.success.location.single")
	}
	cmd("fill 4 131 4 15 131 15 bedrock", "commands.fill.success")
	if !match("if dimension " + dim + " if block 10 131 11 bedrock if data entity @s {Pos:[10.5d,132.0d,8.5d]}") {
		t.Fatal("dimension setup", dim)
	}
	d.expectAge(d.frozenAge)
}

func (d *respawnBlockDriver) reset() {
	d.t.Helper()
	d.require(respawnBlockStand, "commands.teleport.success.location.single")
	d.command("fill 6 132 6 14 136 14 air")
	d.step(d.frozenAge, 8)
	d.frozenAge += 8
	d.require(respawnBlockStand, "commands.teleport.success.location.single")
}

func (d *respawnBlockDriver) click(hand, z, sequence int32, observe func(conformance.Packet)) {
	d.t.Helper()
	var use protocol.Buffer
	use.VarInt(hand)
	use.Position(10, 132, z)
	use.VarInt(1)
	use.Float(.5)
	use.Float(1)
	use.Float(.5)
	use.Bool(false)
	use.Bool(false)
	use.VarInt(sequence)
	mixedSend(d.t, d.client, server.IDPlayUseItemOnSB, use.Bytes())
	mixedWait(d.t, d.client, func(q conformance.Packet) bool {
		observe(q)
		if q.ID != server.IDPlayBlockChangedAck {
			return false
		}
		r := protocol.NewPacketReader(q.Data)
		got, err := r.VarInt()
		if err != nil || got != sequence || r.Remaining() != 0 {
			d.t.Fatalf("ack %x want %d", q.Data, sequence)
		}
		return true
	})
	ctx, stop := context.WithTimeout(d.ctx, 10*time.Second)
	defer stop()
	if err := compactSaveFence(ctx, d.client, fmt.Sprintf("respawn-block-%d", sequence), observe); err != nil {
		d.t.Fatal(err)
	}
}

func TestRespawnBlockExplosionParity(t *testing.T) {
	withEffectiveSpawnServers(t, func(t *testing.T, addr, world string, save func() error) {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
		defer cancel()
		p := compactSaveOpen(t, ctx, addr, 776, effectiveDriverName)
		defer p.Close()
		d := newRespawnBlockDriver(t, ctx, p)
		cmd, match, enter := d.require, d.matches, d.enter
		// Compare both the combat death message and the broadcast, including
		// the clickable issue link. componentTree normalizes the UUID array.
		const deathTemplate = `{"translate": "death.attack.badRespawnPoint.message", "with": [{"click_event": {"action": "suggest_command", "command": "/tell %[1]s "}, "hover_event": {"action": "show_entity", "id": "minecraft:player", "name": "%[1]s", "uuid": ia(4)}, "insertion": "%[1]s", "text": "%[1]s"}, {"click_event": {"action": "open_url", "url": "https://bugs.mojang.com/browse/MCPE-28723"}, "hover_event": {"action": "show_text", "value": "MCPE-28723"}, "translate": "chat.square_brackets", "with": [{"translate": "death.attack.badRespawnPoint.link"}]}]}`
		death := fmt.Sprintf(deathTemplate, effectiveDriverName)
		ix := 0
		type waterCase struct {
			name, water    string
			column, shield bool
		}
		run := func(label, kind string, z int32, mode string, wet *waterCase) {
			t.Helper()
			ix++
			d.reset()
			cmd("setblock 11 132 11 glass", "commands.setblock.success")
			put := func(z int, block string) {
				cmd(fmt.Sprintf("setblock 10 132 %d %s", z, block), "commands.setblock.success")
			}
			if strings.HasPrefix(kind, "anchor") {
				put(10, "respawn_anchor[charges="+strings.TrimPrefix(kind, "anchor")+"]")
			} else {
				occ := "false"
				if kind == "occupied" {
					occ = "true"
				}
				if kind != "head" {
					put(10, "red_bed[part=foot,facing=south,occupied="+occ+"]")
				}
				if kind != "foot" {
					put(11, "red_bed[part=head,facing=south,occupied="+occ+"]")
				}
			}
			if !match(fmt.Sprintf("unless block 10 132 %d air if block 11 132 11 glass if data entity @s {Pos:[10.5d,132.0d,8.5d]}", z)) {
				t.Fatal(label, "setup")
			}
			shield := wet != nil && wet.shield
			if wet != nil {
				if wet.column {
					cmd("setblock 9 131 10 water", "commands.setblock.success")
					defer cmd("setblock 9 131 10 bedrock", "commands.setblock.success")
				}
				cmd("setblock "+wet.water, "commands.setblock.success")
				if !match("if block " + wet.water + " if block 11 132 11 glass if block 10 132 10 respawn_anchor[charges=1]") {
					t.Fatal(label, "missing water, anchor or glass")
				}
			}
			spectator, lethal := mode == "spectator", mode == "survival"
			if mode != "creative" {
				cmd("gamemode "+mode, "commands.gamemode.success.self")
			}
			if !match("unless data entity @s respawn unless data entity @s Inventory[0] unless data entity @s equipment.offhand") {
				t.Fatal(label, "unexpected respawn or items")
			}
			seq := int32(65 + ix)
			anchor := strings.HasPrefix(kind, "anchor")
			silent := spectator || kind == "anchor0" || kind == "foot"
			center := [3]float64{10.5, 132.5, 11.5}
			kb := [3]float64{0, 0.24338058977223262, -0.6519122912572658}
			if anchor {
				center[2] = 10.5
				kb = [3]float64{0, 0.3878752052320442, -0.6926342921083489}
			}
			var row []string
			observe := func(q conformance.Packet) {
				switch q.ID {
				case server.IDPlayBlockChangedAck:
					row = append(row, "ack")
				case server.IDPlaySystemChatCB:
					key := chatKey(q.Data)
					if strings.HasPrefix(key, "death.") || strings.HasPrefix(key, "sleep.") || strings.HasPrefix(key, "block.minecraft.") {
						if strings.HasPrefix(key, "death.") {
							got, _ := componentTree(fmt.Sprintf("%#x:%s", q.ID, q.Data), true)
							if got != death {
								t.Errorf("%s broadcast %s", label, got)
							}
						}
						row = append(row, fmt.Sprintf("%s/%d", key, q.Data[len(q.Data)-1]))
					}
				case server.IDPlayEntityAnimation:
					r := protocol.NewPacketReader(q.Data)
					id, e := r.VarInt()
					anim, u := r.Byte()
					if e != nil || u != nil || r.Remaining() != 0 {
						t.Fatalf("malformed swing %x", q.Data)
					}
					if id == p.EntityID {
						row = append(row, fmt.Sprintf("swing-%d", anim))
					}
				case 0x24:
					b := decodeExplode(t, q.Data)
					// The ray sampler draws independent strengths on each run.
					if [3]float64{b.x, b.y, b.z} != center || b.radius != 5 || b.blockCount < 0 || (b.blockCount == 0) != shield ||
						!b.hasKB || b.kb != kb || b.particleID != 29 || b.soundHolder != 700 ||
						fmt.Sprintf("%x", b.blockParticles) != "02423f0000003f80000001453f8000003f80000001" {
						t.Errorf("%s explode %+v", label, b)
					}
					row = append(row, "explode")
				case server.IDPlayDamageEvent:
					// The End can include other tracked victims. Check their
					// damage sources too, but count only the clicking player
					// in the personal death sequence.
					id, err := protocol.NewPacketReader(q.Data).VarInt()
					if err != nil || !bytes.Equal(q.Data, damageBodyBB(id, 1, -1, -1, &center)) {
						t.Errorf("%s damage %x", label, q.Data)
					}
					if id == p.EntityID {
						row = append(row, "damage")
					}
				case server.IDPlayCombatDeath:
					r := protocol.NewPacketReader(q.Data)
					id, e := r.VarInt()
					body, u := r.Read(r.Remaining())
					if e != nil || u != nil || id != p.EntityID {
						t.Errorf("%s death victim %d", label, id)
					}
					comp, _ := componentTree(fmt.Sprintf("%#x:%s", server.IDPlaySystemChatCB, append(body, 0)), true)
					if comp != death {
						t.Errorf("%s death %s", label, comp)
					}
					row = append(row, "death")
				}
			}
			d.click(0, z, seq, observe)
			want := []string{"explode", "swing-0", "swing-0", "ack"}
			if silent {
				want = []string{"ack"}
			}
			if lethal {
				want = append([]string{"damage", "death", "death.attack.badRespawnPoint.message/0"}, want...)
			}
			if !slices.Equal(row, want) {
				t.Errorf("%s order %v want %v", label, row, want)
			}
			if !match("unless data entity @s sleeping_pos if block 10 131 11 bedrock") {
				t.Fatalf("%s sleep or floor changed", label)
			}
			if spectator {
				target := "if block 10 132 10 red_bed[part=foot,occupied=false] if block 10 132 11 red_bed[part=head,occupied=false]"
				if anchor {
					target = "if block 10 132 10 respawn_anchor[charges=1] if block 10 132 11 air"
				}
				if !match(target + " if block 11 132 11 glass unless data entity @s respawn") {
					t.Errorf("%s spectator changed a block or spawn", label)
				}
				// Leave spectator flight before testing creative knockback.
				cmd("gamemode survival", "commands.gamemode.success.self")
				cmd("gamemode creative", "commands.gamemode.success.self")
			} else if silent {
				target := "respawn_anchor[charges=0]"
				if kind == "foot" {
					target = "red_bed[part=foot,occupied=false]"
				}
				if !match("if block 10 132 10 " + target + " if block 10 132 11 air if block 11 132 11 glass") {
					t.Errorf("%s expected target and glass intact", label)
				}
			} else if shield {
				if !match("if block 10 132 10 air if block 11 132 11 glass") {
					t.Errorf("%s expected only the anchor to be removed", label)
				}
			} else {
				// Fire is randomized after destruction. Verify both cells and
				// the neighboring glass against the set of admissible outcomes.
				for _, at := range []string{"10 132 10", "10 132 11", "11 132 11"} {
					if !match("if block "+at+" air") && !match("if block "+at+" fire") {
						t.Errorf("%s unexpected block at %s", label, at)
					}
				}
			}
			d.expectAge(d.frozenAge)
		}
		spectatorPair := func() {
			t.Helper()
			run("spectator-anchor", "anchor1", 10, "spectator", nil)
			run("spectator-bed", "bed", 11, "spectator", nil)
		}
		enter("minecraft:overworld")
		spectatorPair()
		run("ow-empty", "anchor0", 10, "creative", nil)
		run("ow-fuel", "anchor1", 10, "creative", nil)
		run("ow-full", "anchor4", 10, "creative", nil)
		// Set water after the swing cooldown steps so all source and
		// flow levels are still exact when use_item_on is processed.
		for _, wet := range []waterCase{
			{"above", "10 133 10 water", false, true},
			{"thin-above", "10 133 10 water[level=7]", false, true},
			{"above-leaves", "10 133 10 oak_leaves[waterlogged=true,persistent=true]", false, true},
			{"side", "9 132 10 water", false, true},
			{"side-leaves", "9 132 10 oak_leaves[waterlogged=true,persistent=true]", false, true},
			{"side-last-flow", "9 132 10 water[level=6]", false, true},
			{"side-thin", "9 132 10 water[level=7]", false, false},
			{"falling", "9 132 10 water[level=8]", false, true},
			{"falling-high", "9 132 10 water[level=15]", false, true},
			{"column-source", "9 132 10 water", true, true},
			{"column-flow", "9 132 10 water[level=1]", true, false},
			{"column-fall", "9 132 10 water[level=8]", true, false},
			{"diagonal", "9 132 9 water", false, false},
			{"below", "10 131 10 water", false, false},
		} {
			run(wet.name, "anchor1", 10, "creative", &wet)
		}
		enter("minecraft:the_nether")
		spectatorPair()
		run("nether-foot", "bed", 10, "creative", nil)
		run("nether-head", "bed", 11, "creative", nil)
		run("nether-occupied", "occupied", 10, "creative", nil)
		run("nether-no-head", "foot", 10, "creative", nil)
		run("nether-no-foot", "head", 11, "creative", nil)
		enter("minecraft:the_end")
		spectatorPair()
		run("end-foot", "bed", 10, "creative", nil)
		run("end-anchor", "anchor3", 10, "creative", nil)
		run("end-death", "bed", 11, "survival", nil)
	})
}
