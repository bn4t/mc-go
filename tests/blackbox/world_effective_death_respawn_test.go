//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

const effectiveDeathDay, effectiveDeathEnd = 6000, 42

func TestWorldEffectiveDeathRespawnParity(t *testing.T) {
	const name = "EffDeathSpawn"
	props := map[string]string{"gamemode": "adventure", "view-distance": "2", "simulation-distance": "2"}
	targets := requireBlackboxFiles(t, props, map[string]string{"ops.json": opsJSONFor(name)}, func(s *server.Server) {
		s.GameMode = server.GameModeAdventure
		s.ViewDistance, s.SimulationDistance = 2, 2
	})
	defer targets.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
			defer cancel()
			client := compactSaveOpen(t, ctx, target.addr, 776, name)
			defer client.Close()
			driver := movingBorderDriver{t: t, ctx: ctx, client: client}
			command := func(cmd, key string) {
				t.Helper()
				movingBorderReply(t, driver.command(cmd), key)
			}
			command("tick freeze", "commands.tick.status.frozen")
			age := driver.age()
			command(fmt.Sprintf("time of overworld set %d", effectiveDeathDay), "commands.time.set.absolute")
			command(fmt.Sprintf("time of the_end set %d", effectiveDeathEnd), "commands.time.set.absolute")
			command("setblock -5 -49 -8 minecraft:stone", "commands.setblock.success")
			command("worldborder center -4.25 -7.75", "commands.worldborder.center.success")
			command("worldborder set 24", "commands.worldborder.set.immediate")
			raw := savedWorldSpawn{dimension: "minecraft:overworld", pos: [3]int32{20, -60, 19}, yaw: -37.5, pitch: 12.25}
			command(raw.command(), "commands.setworldspawn.success")
			const token = "effective-death-bedless-terrain"
			packets := driver.command(`execute if entity @s[gamemode=adventure] unless data entity @s respawn if block -5 -49 -8 minecraft:stone if block -5 -48 -8 minecraft:air if block -5 -47 -8 minecraft:air if block 20 -61 19 minecraft:grass_block if block 20 -60 19 minecraft:air run tellraw @s "` + token + `"`)
			if !slices.ContainsFunc(packets, func(p conformance.Packet) bool { return compactSaveLiteralToken(p, token) }) {
				t.Fatal("Adventure, bedless, and both spawn terrain predicates were not confirmed")
			}
			driver.expectAge(age)
			t.Logf("frozen age %d, raw spawn %+v, static border center=(-4.25,-7.75) diameter=24", age, raw)

			effective := raw
			effective.pos = [3]int32{-5, -48, -8}
			checkEffectiveDeathArrival(t, ctx, client, effective, [3]float64{-4.5, -48, -7.5}, age)
			driver.expectAge(age)
		})
	}
}

func checkEffectiveDeathArrival(t *testing.T, ctx context.Context, client *conformance.PlayClient, spawn savedWorldSpawn, pos [3]float64, age int64) {
	t.Helper()
	if err := client.Command("kill @s"); err != nil {
		t.Fatal(err)
	}
	death := mixedWait(t, client, func(p conformance.Packet) bool { return p.ID == server.IDPlayCombatDeath })
	eid, err := protocol.NewPacketReader(death.Data).VarInt()
	if err != nil || eid != client.EntityID {
		t.Fatalf("Combat Death entity = %d, error %v, want %d", eid, err, client.EntityID)
	}
	t.Logf("Combat Death confirmed for entity %d", eid)
	mixedSend(t, client, server.IDPlayClientStatusSB, []byte{0})

	var order []string
	var records []savedWorldSpawn
	collect := func(p conformance.Packet) {
		switch p.ID {
		case server.IDPlayAbilitiesCB:
			order = append(order, "Abilities")
			r := protocol.NewPacketReader(p.Data)
			flags, flagsErr := r.Byte()
			fly, flyErr := r.Float()
			walk, walkErr := r.Float()
			if flagsErr != nil || flyErr != nil || walkErr != nil || r.Remaining() != 0 || flags != 0 || fly != 0.05 || walk != 0.1 {
				t.Errorf("Adventure Abilities body = %x, want flags 0, fly speed .05 and walk speed .1", p.Data)
			}
		case server.IDPlayRespawn:
			order = append(order, "Respawn")
			f := decodeRespawnBlackbox(t, t.Name(), p.Data)
			if f.dim != spawn.dimension || f.mode != server.GameModeAdventure || !f.flat || !f.deathLoc || f.cooldown != 0 || f.dataKept != 0 {
				t.Errorf("unexpected death Respawn %+v", f)
			}
		case server.IDPlaySyncPos:
			order = append(order, "Sync Position")
			r := protocol.NewPacketReader(p.Data)
			if _, err := r.VarInt(); err != nil {
				t.Fatal(err)
			}
			for i, want := range [6]float64{pos[0], pos[1], pos[2], 0, 0, 0} {
				if got, err := r.Double(); err != nil || got != want {
					t.Errorf("Sync Position field %d = %g, error %v, want %g", i, got, err, want)
				}
			}
			yaw, yawErr := r.Float()
			pitch, pitchErr := r.Float()
			flags, flagsErr := r.Int()
			if yawErr != nil || pitchErr != nil || flagsErr != nil || r.Remaining() != 0 || flags != 0 || yaw != spawn.yaw || pitch != spawn.pitch {
				t.Errorf("Sync Position angles=(%g,%g), flags=%#x, trailing=%d, errors=%v/%v/%v, want (%g,%g) and absolute", yaw, pitch, flags, r.Remaining(), yawErr, pitchErr, flagsErr, spawn.yaw, spawn.pitch)
			}
		case server.IDPlayDefaultSpawn:
			order = append(order, "Default Spawn")
			records = append(records, decodeEffectiveSpawnPacket(t, p))
		case server.IDPlayDifficulty:
			order = append(order, "Difficulty")
			r := protocol.NewPacketReader(p.Data)
			difficulty, difficultyErr := r.Byte()
			locked, lockedErr := r.Bool()
			if difficultyErr != nil || lockedErr != nil || r.Remaining() != 0 || difficulty != server.DifficultyNormal || locked {
				t.Errorf("Difficulty body = %x, want Normal and unlocked", p.Data)
			}
		case server.IDPlaySetExperience:
			// The new player's periodic XP sync can follow the arrival packets.
			if len(records) < 2 {
				order = append(order, "Experience")
				r := protocol.NewPacketReader(p.Data)
				progress, progressErr := r.Float()
				level, levelErr := r.VarInt()
				total, totalErr := r.VarInt()
				if progressErr != nil || levelErr != nil || totalErr != nil || r.Remaining() != 0 || progress != 0 || level != 0 || total != 0 {
					t.Errorf("Experience body = %x, want zero progress, level and total", p.Data)
				}
			}
		case server.IDPlayInitializeBorder:
			order = append(order, "Initialize Border")
			r := protocol.NewPacketReader(p.Data)
			x, xErr := r.Double()
			z, zErr := r.Double()
			lerp := readBorderLerpState(t, r)
			boundary, boundaryErr := r.VarInt()
			warning, warningErr := r.VarInt()
			warningTime, warningTimeErr := r.VarInt()
			if xErr != nil || zErr != nil || boundaryErr != nil || warningErr != nil || warningTimeErr != nil || r.Remaining() != 0 ||
				x != -4.25 || z != -7.75 || lerp != (borderLerpState{24, 24, 0}) || boundary != 29999984 || warning != 5 || warningTime != 300 {
				t.Errorf("Initialize Border body = %x, want center (-4.25,-7.75), static diameter 24, boundary 29999984, and warnings 5, 300", p.Data)
			}
		case server.IDPlayUpdateTime:
			packet := worldClockPacketsBB(t, []string{fmt.Sprintf("%#x:%s", p.ID, p.Data)})[0]
			if len(packet.rows) == 0 {
				// The periodic time packet carries only the game age.
				return
			}
			order = append(order, "Update Time")
			want := []worldClockRowBB{{id: 0, total: effectiveDeathDay, rate: 1}, {id: 1, total: effectiveDeathEnd, rate: 1}}
			if packet.age != age || !slices.Equal(packet.rows, want) {
				t.Errorf("Update Time = age %d, clocks %+v, want age %d, clocks %+v", packet.age, packet.rows, age, want)
			}
		case server.IDPlayGameEvent:
			order = append(order, "Game Event")
			r := protocol.NewPacketReader(p.Data)
			event, eventErr := r.Byte()
			value, valueErr := r.Float()
			if eventErr != nil || valueErr != nil || r.Remaining() != 0 || event != 13 || value != 0 {
				t.Errorf("Game Event body = %x, want chunks-start event 13 with value zero", p.Data)
			}
		case server.IDPlayTickingState:
			order = append(order, "Ticking State")
			r := protocol.NewPacketReader(p.Data)
			rate, rateErr := r.Float()
			frozen, frozenErr := r.Bool()
			if rateErr != nil || frozenErr != nil || r.Remaining() != 0 || rate != 20 || !frozen {
				t.Errorf("Ticking State body = %x, want 20 TPS and frozen", p.Data)
			}
		case server.IDPlayTickingStep:
			order = append(order, "Ticking Step")
			r := protocol.NewPacketReader(p.Data)
			step, err := r.VarInt()
			if err != nil || r.Remaining() != 0 || step != 0 {
				t.Errorf("Ticking Step body = %x, want zero steps", p.Data)
			}
		}
	}
	mixedWait(t, client, func(p conformance.Packet) bool {
		collect(p)
		if p.ID != server.IDPlaySetHealth {
			return false
		}
		hp, err := protocol.NewPacketReader(p.Data).Float()
		return err == nil && hp == 20
	})
	mixedSend(t, client, server.IDPlayPlayerLoadedSB, nil)
	const token = "effective-death-live-arrival"
	condition := fmt.Sprintf(`execute if entity @s[x=%g,y=%g,z=%g,distance=..0.01] if data entity @s {Health:20.0f} run tellraw @s "%s"`, pos[0], pos[1], pos[2], token)
	if err := client.Command(condition); err != nil {
		t.Fatal(err)
	}
	fenceCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var arrived bool
	if err := compactSaveFence(fenceCtx, client, "effective-death-after-load", func(p conformance.Packet) {
		collect(p)
		arrived = arrived || compactSaveLiteralToken(p, token)
	}); err != nil {
		t.Fatal(err)
	}
	if !arrived {
		t.Errorf("live player was not confirmed at %v with 20 health", pos)
	}
	wantOrder := []string{
		"Abilities", "Respawn", "Sync Position", "Default Spawn", "Difficulty", "Experience", "Initialize Border",
		"Update Time", "Default Spawn", "Game Event", "Ticking State", "Ticking Step",
	}
	t.Logf("arrival packet order %v, Default Spawn records %+v, live position confirmed=%t", order, records, arrived)
	if !slices.Equal(order, wantOrder) || !slices.Equal(records, []savedWorldSpawn{spawn, spawn}) {
		t.Errorf("arrival order=%v, Default Spawn=%+v, want %v and two %+v", order, records, wantOrder, spawn)
	}
}
