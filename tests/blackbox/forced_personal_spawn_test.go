//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

type forcedSpawnTerrain struct {
	name, floor, feet, head string
	missing                 bool
	reuseAssignment         bool
}

func TestForcedPersonalSpawnParity(t *testing.T) {
	const (
		air   = "minecraft:air"
		stone = "minecraft:stone"
		water = "minecraft:water[level=0]"
		lava  = "minecraft:lava[level=0]"
	)
	groups := []struct {
		name    string
		terrain []forcedSpawnTerrain
	}{
		{"cells", []forcedSpawnTerrain{
			{name: "valid", feet: air, head: air},
			{name: "blocked-head", feet: air, head: stone, missing: true, reuseAssignment: true},
			{name: "blocked-feet", feet: stone, head: air, missing: true},
		}},
		{"fluids", []forcedSpawnTerrain{
			{name: "dry-sign-feet", feet: "minecraft:oak_sign[rotation=0,waterlogged=false]", head: air},
			{name: "waterlogged-sign-feet", feet: "minecraft:oak_sign[rotation=0,waterlogged=true]", head: air},
			{name: "source-water-feet", feet: water, head: air, missing: true},
			{name: "source-water-head", feet: air, head: water, missing: true},
			{name: "source-lava-feet", feet: lava, head: air, missing: true},
			{name: "source-lava-head", feet: air, head: lava, missing: true},
		}},
		{"materials", []forcedSpawnTerrain{
			{name: "cobweb-feet", feet: "minecraft:cobweb", head: air, missing: true},
			{name: "waterlogged-lichen-feet", feet: "minecraft:glow_lichen[down=true,east=false,north=false,south=false,up=false,waterlogged=true,west=false]", head: air},
			{name: "bubble-column-feet", floor: "minecraft:soul_sand", feet: "minecraft:bubble_column[drag=false]", head: air, missing: true},
		}},
	}
	for _, group := range groups {
		t.Run(group.name, func(t *testing.T) {
			withEffectiveSpawnServers(t, func(t *testing.T, addr, worldDir string, save func() error) {
				runForcedPersonalSpawn(t, addr, worldDir, save, group.terrain)
			})
		})
	}
}

func runForcedPersonalSpawn(t *testing.T, addr, worldDir string, save func() error, terrain []forcedSpawnTerrain) {
	const actor = effectiveDriverName
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	c := compactSaveOpen(t, ctx, addr, 776, actor)
	defer c.Close()
	driver := movingBorderDriver{t: t, ctx: ctx, client: c}
	command := func(cmd, key string) {
		t.Helper()
		movingBorderReply(t, driver.command(cmd), key)
	}
	hasPredicate := func(condition, token string) bool {
		for _, p := range driver.command("execute " + condition + ` run tellraw @s "` + token + `"`) {
			if compactSaveLiteralToken(p, token) {
				return true
			}
		}
		return false
	}
	predicate := func(condition, token string) {
		t.Helper()
		if !hasPredicate(condition, token) {
			t.Fatalf("missing terrain or state receipt for %s", condition)
		}
	}
	command("tick freeze", "commands.tick.status.frozen")
	age := driver.age()
	command("setblock -5 -49 -8 minecraft:stone", "commands.setblock.success")
	command("worldborder center -4.25 -7.75", "commands.worldborder.center.success")
	command("worldborder set 24", "commands.worldborder.set.immediate")
	raw := savedWorldSpawn{dimension: "minecraft:overworld", pos: [3]int32{20, -60, 19}, yaw: -37.5, pitch: 12.25}
	effective := raw
	effective.pos = [3]int32{-5, -48, -8}
	command(raw.command(), "commands.setworldspawn.success")
	predicate("if entity @s[gamemode=adventure] if block -5 -49 -8 minecraft:stone if block -5 -48 -8 minecraft:air if block -5 -47 -8 minecraft:air if block 11 -61 6 minecraft:grass_block", "forced-spawn-terrain")
	forcedPos := [3]float64{11.5, -59.9, 6.5}
	fallbackPos := [3]float64{-4.5, -48, -7.5}
	forcedRecord := map[string]any{"dimension": "minecraft:overworld", "pos": []int32{11, -60, 6},
		"yaw": float32(41.25), "pitch": float32(-16.5), "forced": int8(1)}
	assign := func() { command("spawnpoint @s 11 -60 6 41.25 -16.5", "commands.spawnpoint.success.single") }
	checkFiles := func(stage string, missing bool) {
		t.Helper()
		if missing && !hasPredicate("unless data entity @s respawn", "forced-live-cleared-"+stage) {
			t.Errorf("%s live personal respawn was not cleared", stage)
		}
		if save == nil {
			command("save-all flush", "commands.save.success")
		} else if err := save(); err != nil {
			t.Fatalf("%s saving world: %v", stage, err)
		}
		player := readPlayerSaveNBT(t, worldDir, actor)
		got, exists := player["respawn"]
		if missing && exists || !missing && (!exists || !reflect.DeepEqual(got, forcedRecord)) {
			t.Errorf("%s saved personal respawn = %#v present=%t, missing=%t want=%#v", stage, got, exists, missing, forcedRecord)
		}
		checkSavedWorldSpawn(t, worldDir, raw)
		driver.expectAge(age)
		t.Logf("%s save at age %d: respawn=%#v present=%t, raw Data.spawn=%+v", stage, age, got, exists, raw)
	}
	respawn := func(stage string, pos [3]float64, yaw, pitch float32, missing bool) {
		t.Helper()
		if err := c.Command("kill @s"); err != nil {
			t.Fatal(err)
		}
		death := mixedWait(t, c, func(p conformance.Packet) bool { return p.ID == server.IDPlayCombatDeath })
		if eid, err := protocol.NewPacketReader(death.Data).VarInt(); err != nil || eid != c.EntityID {
			t.Fatalf("%s Combat Death entity %d/%v, want %d", stage, eid, err, c.EntityID)
		}
		mixedSend(t, c, server.IDPlayClientStatusSB, []byte{0})
		var order []string
		var spawnPackets []savedWorldSpawn
		collect := func(p conformance.Packet) {
			switch p.ID {
			case server.IDPlayAbilitiesCB:
				order = append(order, "Abilities")
			case server.IDPlayGameEvent:
				r := protocol.NewPacketReader(p.Data)
				id, err := r.Byte()
				if err == nil && id == 0 {
					value, err := r.Float()
					if err != nil || value != 0 || r.Remaining() != 0 {
						t.Fatalf("%s invalid missing-spawn Game Event %x", stage, p.Data)
					}
					order = append(order, "Missing Spawn")
				}
			case server.IDPlayRespawn:
				order = append(order, "Respawn")
				f := decodeRespawnBlackbox(t, stage, p.Data)
				if f.dim != "minecraft:overworld" || f.mode != server.GameModeAdventure || !f.flat || !f.deathLoc || f.dataKept != 0 || f.cooldown != 0 {
					t.Errorf("%s unexpected Respawn %+v", stage, f)
				}
			case server.IDPlaySyncPos:
				order = append(order, "Sync Position")
				r := protocol.NewPacketReader(p.Data)
				if _, err := r.VarInt(); err != nil {
					t.Fatal(err)
				}
				var actual [6]float64
				for i := range actual {
					v, err := r.Double()
					if err != nil {
						t.Fatal(err)
					}
					actual[i] = v
				}
				y, yErr := r.Float()
				pt, ptErr := r.Float()
				flags, flagsErr := r.Int()
				want := [6]float64{pos[0], pos[1], pos[2], 0, 0, 0}
				t.Logf("%s Sync Position %v, yaw=%g pitch=%g flags=%d", stage, actual, y, pt, flags)
				if actual != want || yErr != nil || ptErr != nil || flagsErr != nil || y != yaw || pt != pitch || flags != 0 || r.Remaining() != 0 {
					t.Errorf("%s Sync Position %v (%g,%g) flags=%d, want %v (%g,%g) absolute", stage, actual, y, pt, flags, want, yaw, pitch)
				}
			case server.IDPlayDefaultSpawn:
				order = append(order, "Default Spawn")
				spawnPackets = append(spawnPackets, decodeEffectiveSpawnPacket(t, p))
			}
		}
		mixedWait(t, c, func(p conformance.Packet) bool {
			collect(p)
			if p.ID != server.IDPlaySetHealth {
				return false
			}
			v, err := protocol.NewPacketReader(p.Data).Float()
			return err == nil && v == 20
		})
		mixedSend(t, c, server.IDPlayPlayerLoadedSB, nil)
		token := "forced-arrived-" + stage
		if err := c.Command(fmt.Sprintf(`execute if entity @s[x=%g,y=%g,z=%g,distance=..0.01] if data entity @s {Health:20.0f} run tellraw @s "%s"`, pos[0], pos[1], pos[2], token)); err != nil {
			t.Fatal(err)
		}
		fenceCtx, done := context.WithTimeout(ctx, 10*time.Second)
		defer done()
		var live bool
		if err := compactSaveFence(fenceCtx, c, token+"-fence", func(p conformance.Packet) {
			collect(p)
			live = live || compactSaveLiteralToken(p, token)
		}); err != nil {
			t.Fatal(err)
		}
		want := []string{"Abilities"}
		if missing {
			want = append(want, "Missing Spawn")
		}
		want = append(want, "Respawn", "Sync Position", "Default Spawn", "Default Spawn")
		if !slices.Equal(order, want) || !slices.Equal(spawnPackets, []savedWorldSpawn{effective, effective}) || !live {
			t.Errorf("%s packet order %v, effective defaults %+v, live=%t, want %v and two %+v", stage, order, spawnPackets, live, want, effective)
		}
		driver.expectAge(age)
		t.Logf("%s arrival order %v, effective defaults %+v, live=%t at age %d", stage, order, spawnPackets, live, age)
	}
	const air, grass = "minecraft:air", "minecraft:grass_block"
	floor, feet, head := grass, air, air
	for _, row := range terrain {
		command("tp @s 0.5 -60 0.5", "commands.teleport.success.location.single")
		if head != air && head != row.head {
			command("setblock 11 -59 6 "+air, "commands.setblock.success")
			head = air
		}
		wantFloor := row.floor
		if wantFloor == "" {
			wantFloor = grass
		}
		if floor != wantFloor {
			command("setblock 11 -61 6 "+wantFloor, "commands.setblock.success")
			floor = wantFloor
		}
		if feet != row.feet {
			command("setblock 11 -60 6 "+row.feet, "commands.setblock.success")
			feet = row.feet
		}
		if head != row.head {
			command("setblock 11 -59 6 "+row.head, "commands.setblock.success")
			head = row.head
		}
		predicate("if block 11 -61 6 "+floor+" if block 11 -60 6 "+feet+" if block 11 -59 6 "+head, "forced-terrain-"+row.name)
		driver.expectAge(age)
		t.Logf("%s terrain at age %d: floor=%s feet=%s head=%s", row.name, age, floor, feet, head)
		if !row.reuseAssignment {
			assign()
		}
		if row.missing {
			respawn(row.name, fallbackPos, raw.yaw, raw.pitch, true)
		} else {
			respawn(row.name, forcedPos, 41.25, -16.5, false)
		}
		checkFiles(row.name, row.missing)
	}
}
