//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestPrimedTNTBlastParity(t *testing.T) {
	withEffectiveSpawnServers(t, func(t *testing.T, addr, dir string, save func() error) {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
		defer cancel()
		p := compactSaveOpen(t, ctx, addr, 776, effectiveDriverName)
		defer p.Close()
		d := newRespawnBlockDriver(t, ctx, p)
		d.enter("minecraft:overworld")
		d.require("gamerule mob_drops false", "commands.gamerule.set")
		d.require("gamerule tnt_explodes true", "commands.gamerule.set")
		const owner = "[I;224,235,549,612]"
		const still = "[0.0d,0.0d,0.0d]"
		ownerID := d.summonTracked("iron_golem", "13.5 132 7.5", "{Tags:[\"owner\"],NoAI:1b,NoGravity:1b,Silent:1b,Invulnerable:1b,UUID:"+owner+"}")
		if ownerID <= 0 || !d.matches("if data entity @e[tag=owner,limit=1] {UUID:"+owner+"}") {
			t.Fatal("owner identity")
		}
		for i, trial := range []struct {
			tag, edit                       string
			radius                          float32
			owner, health, motion, velocity string
		}{
			{"explosion_power:0f", "", 0, "none", "100.0f", still, ""},
			{"explosion_power:-1f", "", 0, "none", "100.0f", still, ""},
			{"explosion_power:0.75f", "", 0.75, "none", "100.0f", still, ""},
			{"explosion_power:1.99f", "", 1.99, "none", "100.0f", still, ""},
			{"explosion_power:2.0f", "", 2, "none", "100.0f", still, ""},
			{"explosion_power:2.25f", "", 2.25, "none", "97.05756f", "[0.09691868326287026d,0.05412302900430228d,0.0d]", "99317fff0dda"},
			{"explosion_power:3.75f", "", 3.75, "none", "81.03651f", "[0.407385994549417d,0.22749962398005077d,0.0d]", "89d07fff3a3a"},
			{"explosion_power:4.0f", "", 4, "none", "78.00328f", "[0.4364923049825307d,0.2437536797590272d,0.0d]", "71df7fff3e62"},
			{"explosion_power:4.0f,owner:" + owner, "", 4, owner, "78.00328f", "[0.4364923049825307d,0.2437536797590272d,0.0d]", "71df7fff3e62"},
			{"explosion_power:4.0f,owner:[I;4,5,6,7]", "", 4, "[I;4,5,6,7]", "78.00328f", "[0.4364923049825307d,0.2437536797590272d,0.0d]", "71df7fff3e62"},
			{"explosion_power:4.0f", "{explosion_power:2.75f}", 2.75, "none", "92.32072f", "[0.23804018839311877d,0.13293057217509704d,0.0d]", "d9797fff2206"},
			{"explosion_power:3.0f", "{explosion_power:0f}", 0, "none", "100.0f", still, ""},
			{"explosion_power:0.5f", "{explosion_power:4.5f,owner:" + owner + "}", 4.5, owner, "71.78124f", "[0.48500282237105363d,0.2708437727239879d,0.0d]", "49f87fff4552"},
			{"explosion_power:3.0f", "disabled", 3, "none", "100.0f", still, ""},
		} {
			d.reset()
			disabled := trial.edit == "disabled"
			if disabled {
				d.require("gamerule tnt_explodes false", "commands.gamerule.set")
			}
			tag := fmt.Sprintf("blastMob%d", i)
			sel := "@e[tag=" + tag + ",limit=1]"
			victim := d.summonTracked("iron_golem", "14.5 132 10.5", fmt.Sprintf("{Tags:[\"%s\"],NoAI:1b,NoGravity:1b,Silent:1b}", tag))
			src := d.summonTracked("tnt", "10.5 132 10.5", "{Tags:[\"bSrc\"],fuse:1,NoGravity:1b,"+trial.tag+"}")
			const source = "@e[tag=bSrc,limit=1]"
			if strings.HasPrefix(trial.edit, "{") {
				d.require("data merge entity "+source+" "+trial.edit, "commands.data.entity.modified")
			}
			if victim <= 0 || src <= victim || !d.matches("if data entity "+sel+" {Health:100f,Pos:[14.5d,132d,10.5d]} if data entity "+source+" {fuse:1s,Pos:[10.5d,132d,10.5d]}") {
				t.Fatalf("trial %d setup", i)
			}
			if got := d.entityField(source, "owner"); got != trial.owner {
				t.Fatalf("trial %d owner %s", i, got)
			}
			if trial.radius == 4 {
				if !d.matches("unless data entity " + source + " explosion_power") {
					t.Fatalf("trial %d explicit default", i)
				}
			} else if !d.matches(fmt.Sprintf("if data entity %s {explosion_power:%gf}", source, trial.radius)) {
				t.Fatalf("trial %d power", i)
			}
			step := blastStepBB{victim: victim, y: 132.0612500011921, radius: trial.radius}
			hurt, packets := "0s", "blast"
			if disabled {
				packets = ""
			}
			if trial.velocity != "" {
				step.damage = damageBodyBB(victim, 9, -1, src, nil)
				if trial.owner == owner {
					step.damage = damageBodyBB(victim, 35, ownerID, src, nil)
				}
				step.motions = 2
				hurt, packets = "10s", "damage blast "+trial.velocity+" "+trial.velocity
			}
			row, blast := d.observeExplosion(step)
			if !disabled {
				particle := int32(30)
				if trial.radius >= 2 {
					particle = 29
				}
				// The ray sampler is randomized. Zero power visits no blocks.
				if blast.blockCount < 0 || (blast.blockCount == 0) != (trial.radius == 0) || blast.particleID != particle || blast.soundHolder != 700 || fmt.Sprintf("%x", blast.blockParticles) != "02423f0000003f80000001453f8000003f80000001" {
					t.Errorf("trial %d presentation %+v", i, blast)
				}
			}
			if !d.matches("unless entity @e[tag=bSrc]") {
				t.Fatalf("trial %d retained TNT", i)
			}
			after, motion, age := d.entityField(sel, "Health"), d.entityField(sel, "Motion"), d.entityField(sel, "HurtTime")
			if after != trial.health || motion != trial.motion || age != hurt || strings.Join(row, " ") != packets {
				t.Errorf("trial %d got %s %s %s %v want %s %s %s %s", i, after, motion, age, row, trial.health, trial.motion, hurt, packets)
			}
			d.require("tp "+sel+" 0.5 132 0.5", "commands.teleport.success.location.single")
			d.expectAge(d.frozenAge)
		}
	})
}

func TestPrimedTNTDataParity(t *testing.T) {
	withEffectiveSpawnServers(t, func(t *testing.T, addr, dir string, save func() error) {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
		defer cancel()
		p := compactSaveOpen(t, ctx, addr, 776, effectiveDriverName)
		defer p.Close()
		d := newRespawnBlockDriver(t, ctx, p)
		d.enter("minecraft:overworld")
		d.require("gamerule tnt_explodes true", "commands.gamerule.set")
		const defaultBlock = `{Properties:{unstable:"false"},Name:"minecraft:tnt"}`
		cases := []struct {
			tag                          string
			fuse                         int
			power, gravity, block, owner string
		}{
			{``, 80, "none", "none", defaultBlock, "none"},
			{`fuse:21,explosion_power:4f`, 21, "none", "none", defaultBlock, "none"},
			{`fuse:101s,NoGravity:1b,explosion_power:500.5f`, 101, "128.0f", "1b", defaultBlock, "none"},
			{`fuse:74.9d,explosion_power:127.25d`, 74, "127.25f", "none", defaultBlock, "none"},
			{`fuse:70200,explosion_power:128.5f`, 4664, "128.0f", "none", defaultBlock, "none"},
			{`fuse:32,explosion_power:-0.5f,block_state:{Name:"minecraft:stone"}`, 32, "0.0f", "none", `{Name:"minecraft:stone"}`, "none"},
			{`fuse:32,block_state:{Name:"minecraft:air"}`, 32, "none", "none", `{Name:"minecraft:air"}`, "none"},
			{`fuse:32,block_state:{Name:"minecraft:unknown_block"}`, 32, "none", "none", defaultBlock, "none"},
			{`fuse:32,block_state:{Name:"minecraft:tnt",Properties:{unstable:"true"}}`, 32, "none", "none", `{Properties:{unstable:"true"},Name:"minecraft:tnt"}`, "none"},
			{`fuse:32,block_state:{Name:"oak_slab"}`, 32, "none", "none", `{Properties:{waterlogged:"false",type:"bottom"},Name:"minecraft:oak_slab"}`, "none"},
			{`fuse:32,Owner:[I;1,2,3,4],owner:[I;4,5,6,7]`, 32, "none", "none", defaultBlock, "[I;4,5,6,7]"},
			{`fuse:32,explosion_power:3.5f,block_state:{Name:"minecraft:sand"},Silent:1b,NoGravity:1b`, 32, "3.5f", "1b", `{Name:"minecraft:sand"}`, "none"},
			{`fuse:"20",explosion_power:"3"`, 80, "none", "none", defaultBlock, "none"},
			{`Fuse:45s,ExplosionPower:5`, 80, "none", "none", defaultBlock, "none"},
		}
		selector := func(i int) string { return fmt.Sprintf("@e[type=tnt,tag=pow%d,limit=1]", i) }
		for i, c := range cases {
			tag := c.tag
			if tag != "" {
				tag = "," + tag
			}
			d.require(fmt.Sprintf("summon tnt %d.5 135 %d.5 {Tags:[\"pow%d\"]%s}", 5+i%7, 5+i/7, i, tag), "commands.summon.success")
		}
		check := func(phase string) {
			t.Helper()
			d.expectAge(d.frozenAge)
			for i, c := range cases {
				sel := selector(i)
				want := [...]string{fmt.Sprintf("%ds", c.fuse), c.power, c.gravity, c.block, c.owner, "none"}
				for j, key := range []string{"fuse", "explosion_power", "NoGravity", "block_state", "owner", "Owner"} {
					if got := d.entityField(sel, key); got != want[j] {
						t.Errorf("%s trial %d %s got %q want %q", phase, i, key, got, want[j])
					}
				}
			}
			d.expectAge(d.frozenAge)
		}
		check("spawn")
		d.step(d.frozenAge, 1)
		d.frozenAge++
		for i := range cases {
			cases[i].fuse--
		}
		check("step")
		const sand = `{Name:"minecraft:sand"}`
		d.require("data merge entity "+selector(2)+" {fuse:32,explosion_power:3.75f,NoGravity:0b,block_state:"+sand+"}", "commands.data.entity.modified")
		cases[2].fuse, cases[2].power, cases[2].gravity, cases[2].block = 32, "3.75f", "none", sand
		d.require("data remove entity "+selector(5)+" fuse", "commands.data.entity.modified")
		cases[5].fuse = 80
		d.require("data remove entity "+selector(8)+" block_state", "commands.data.entity.modified")
		cases[8].block = defaultBlock
		d.require("data remove entity "+selector(11)+" explosion_power", "commands.data.entity.modified")
		cases[11].power = "none"
		check("edit")
	})
}
