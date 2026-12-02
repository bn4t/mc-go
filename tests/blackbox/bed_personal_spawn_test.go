//go:build blackbox

package blackbox

import (
	"bytes"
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

func TestBedPersonalSpawnParity(t *testing.T) {
	withEffectiveSpawnServers(t, runBedPersonalSpawn)
}

func runBedPersonalSpawn(t *testing.T, addr, worldDir string, save func() error) {
	const actor = effectiveDriverName
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	c := compactSaveOpen(t, ctx, addr, 776, actor)
	d := movingBorderDriver{t: t, ctx: ctx, client: c}
	command := func(cmd, key string) {
		t.Helper()
		movingBorderReply(t, d.command(cmd), key)
	}
	predicate := func(condition, token string) {
		t.Helper()
		for _, p := range d.command("execute " + condition + ` run tellraw @s "` + token + `"`) {
			if compactSaveLiteralToken(p, token) {
				t.Logf("confirmed %s", condition)
				return
			}
		}
		t.Fatalf("missing predicate receipt for %s", condition)
	}
	command("tick freeze", "commands.tick.status.frozen")
	age := d.age()
	command("time set 1000", "commands.time.set.absolute")
	defaultSpawn := savedWorldSpawn{dimension: "minecraft:overworld", pos: [3]int32{-5, -60, -8}, yaw: -37.5, pitch: 12.25}
	command(defaultSpawn.command(), "commands.setworldspawn.success")
	predicate("if entity @s[gamemode=adventure] if block -5 -61 -8 minecraft:grass_block if block -5 -60 -8 minecraft:air if block -5 -59 -8 minecraft:air", "bed-default-control")
	command("setblock 11 -60 6 minecraft:red_bed[part=foot,facing=south,occupied=false]", "commands.setblock.success")
	command("setblock 11 -60 7 minecraft:red_bed[part=head,facing=south,occupied=false]", "commands.setblock.success")
	predicate("if block 11 -60 6 minecraft:red_bed[part=foot,facing=south,occupied=false] if block 11 -60 7 minecraft:red_bed[part=head,facing=south,occupied=false] if block 12 -61 7 minecraft:grass_block if block 12 -60 7 minecraft:air if block 12 -59 7 minecraft:air unless data entity @s respawn", "bed-pre-contact")
	if err := c.Command("tp @s 11.5 -60 5.5 41.25 -16.5"); err != nil {
		t.Fatal(err)
	}
	approach := mixedWait(t, c, func(p conformance.Packet) bool { return p.ID == server.IDPlaySyncPos })
	checkBedSpawnSync(t, approach.Data, [6]float64{11.5, -60, 5.5}, 41.25, -16.5)
	predicate(`if data entity @s {Pos:[11.5d,-60.0d,5.5d],Rotation:[41.25f,-16.5f]} if block 11 -59 6 minecraft:air if block 11 -59 7 minecraft:air`, "bed-post-teleport")

	// Use Item On at the foot. The daytime interaction sets the spawn
	// before reporting that the player cannot sleep yet.
	clickFoot := func(seq int32, wantMessages ...string) {
		t.Helper()
		var use protocol.Buffer
		use.VarInt(0)
		use.Position(11, -60, 6)
		use.VarInt(1)
		use.Float(0.5)
		use.Float(1)
		use.Float(0.5)
		use.Bool(false)
		use.Bool(false)
		use.VarInt(seq)
		mixedSend(t, c, server.IDPlayUseItemOnSB, use.Bytes())
		var messages []string
		var ack bool
		inspect := func(p conformance.Packet) {
			switch p.ID {
			case server.IDPlaySystemChatCB:
				if key, _, ok := componentArgs(fmt.Sprintf("%#x:%s", p.ID, p.Data)); ok {
					messages = append(messages, fmt.Sprintf("%s/%d", key, p.Data[len(p.Data)-1]))
				}
			case server.IDPlayBlockChangedAck:
				r := protocol.NewPacketReader(p.Data)
				actual, err := r.VarInt()
				ack = ack || err == nil && actual == seq && r.Remaining() == 0
			}
		}
		mixedWait(t, c, func(p conformance.Packet) bool {
			inspect(p)
			return ack
		})
		if err := compactSaveFence(ctx, c, fmt.Sprintf("bed-interaction-%d-fence", seq), inspect); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(messages, wantMessages) {
			t.Fatalf("foot click %d with prediction ACK %t got chat %v, want %v", seq, ack, messages, wantMessages)
		}
		t.Logf("actual foot click seq=%d ack=%t, chat keys and overlay bytes %v", seq, ack, messages)
	}
	clickFoot(41, "block.minecraft.set_spawn/0", "block.minecraft.bed.no_sleep/1")

	const recordMatch = `if data entity @s {respawn:{dimension:"minecraft:overworld",pos:[I;11,-60,7],yaw:41.25f,pitch:-16.5f}} unless data entity @s respawn.forced`
	predicate(recordMatch, "bed-live-respawn")
	wantRecord := map[string]any{"dimension": "minecraft:overworld", "pos": []int32{11, -60, 7}, "yaw": float32(41.25), "pitch": float32(-16.5)}
	checkDisk := func(stage string, want map[string]any) {
		t.Helper()
		if save == nil {
			command("save-all flush", "commands.save.success")
		} else if err := save(); err != nil {
			t.Fatalf("%s saving world: %v", stage, err)
		}
		got, present := readPlayerSaveNBT(t, worldDir, actor)["respawn"]
		if want == nil && present || want != nil && !reflect.DeepEqual(got, want) {
			t.Fatalf("%s player file respawn = %#v present=%t, want %#v", stage, got, present, want)
		}
		checkSavedWorldSpawn(t, worldDir, defaultSpawn)
		t.Logf("%s typed player file respawn %#v present=%t", stage, got, present)
	}
	checkDisk("after click", wantRecord)

	respawn := func(stage string, want [6]float64, yaw, pitch float32, missing bool) {
		t.Helper()
		if err := c.Command("kill @s"); err != nil {
			t.Fatal(err)
		}
		deathCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		death, err := c.WaitPacket(deathCtx, func(p conformance.Packet) bool { return p.ID == server.IDPlayCombatDeath })
		cancel()
		if err != nil {
			t.Fatalf("%s Combat Death: %v", stage, err)
		}
		t.Logf("%s received Combat Death", stage)
		if eid, err := protocol.NewPacketReader(death.Data).VarInt(); err != nil || eid != c.EntityID {
			t.Fatalf("%s Combat Death entity %d/%v, want %d", stage, eid, err, c.EntityID)
		}
		mixedSend(t, c, server.IDPlayClientStatusSB, []byte{0})
		var order []string
		var defaults []savedWorldSpawn
		collect := func(p conformance.Packet) {
			switch p.ID {
			case server.IDPlayAbilitiesCB:
				order = append(order, "Abilities")
				r := protocol.NewPacketReader(p.Data)
				flags, flagsErr := r.Byte()
				fly, flyErr := r.Float()
				walk, walkErr := r.Float()
				if flagsErr != nil || flyErr != nil || walkErr != nil || r.Remaining() != 0 || flags != 0 || fly != 0.05 || walk != 0.1 {
					t.Errorf("%s Adventure Abilities body = %x, want flags 0, fly speed .05 and walk speed .1", stage, p.Data)
				}
			case server.IDPlayGameEvent:
				if len(p.Data) != 0 && p.Data[0] == 0 {
					if !bytes.Equal(p.Data, []byte{0, 0, 0, 0, 0}) {
						t.Fatalf("%s malformed Missing Spawn %x", stage, p.Data)
					}
					order = append(order, "Missing Spawn")
				}
			case server.IDPlayRespawn:
				record := decodeRespawnBlackbox(t, stage, p.Data)
				if record.dim != "minecraft:overworld" || record.mode != server.GameModeAdventure || !record.flat || record.dataKept != 0 || !record.deathLoc || record.cooldown != 0 {
					t.Fatalf("%s Respawn = %+v", stage, record)
				}
				order = append(order, "Respawn")
			case server.IDPlaySyncPos:
				checkBedSpawnSync(t, p.Data, want, yaw, pitch)
				order = append(order, "Sync Position")
			case server.IDPlayDefaultSpawn:
				order = append(order, "Default Spawn")
				defaults = append(defaults, decodeEffectiveSpawnPacket(t, p))
			}
		}
		mixedWait(t, c, func(p conformance.Packet) bool {
			collect(p)
			if p.ID != server.IDPlaySetHealth {
				return false
			}
			health, err := protocol.NewPacketReader(p.Data).Float()
			return err == nil && health == 20
		})
		mixedSend(t, c, server.IDPlayPlayerLoadedSB, nil)

		token := "bed-arrived-" + stage
		if err := c.Command(fmt.Sprintf(`execute if entity @s[x=%g,y=%g,z=%g,distance=..0.01] if data entity @s {Health:20.0f} run tellraw @s "%s"`, want[0], want[1], want[2], token)); err != nil {
			t.Fatal(err)
		}
		fenceCtx, done := context.WithTimeout(ctx, 10*time.Second)
		defer done()
		var arrived bool
		if err := compactSaveFence(fenceCtx, c, token+"-fence", func(p conformance.Packet) {
			collect(p)
			arrived = arrived || compactSaveLiteralToken(p, token)
		}); err != nil {
			t.Fatal(err)
		}
		if !arrived {
			t.Fatalf("%s missing live arrival at %v", stage, want[:3])
		}
		wantOrder := []string{"Abilities"}
		if missing {
			wantOrder = append(wantOrder, "Missing Spawn")
		}
		wantOrder = append(wantOrder, "Respawn", "Sync Position", "Default Spawn", "Default Spawn")
		if !slices.Equal(order, wantOrder) || !slices.Equal(defaults, []savedWorldSpawn{defaultSpawn, defaultSpawn}) {
			t.Fatalf("%s arrival = %v defaults %+v, want %v defaults %+v twice", stage, order, defaults, wantOrder, defaultSpawn)
		}
		t.Logf("%s arrival %v, Default Spawn %+v twice", stage, order, defaultSpawn)
	}
	// The native look-back angle rounds to the float32 immediately below 90.
	respawn("valid-bed", [6]float64{12.5, -60, 7.5}, 0x1.67fffep6, 0, false)
	predicate(recordMatch, "bed-post-death-respawn")
	checkDisk("after valid death", wantRecord)

	command("tp @s 11.5 -60 5.5 -63.75 12.5", "commands.teleport.success.location.single")
	predicate(`if data entity @s {Pos:[11.5d,-60.0d,5.5d],Rotation:[-63.75f,12.5f]}`, "bed-repeat-approach")
	clickFoot(42, "block.minecraft.bed.no_sleep/1")
	const repeatRecordMatch = `if data entity @s {respawn:{dimension:"minecraft:overworld",pos:[I;11,-60,7],yaw:-63.75f,pitch:12.5f}} unless data entity @s respawn.forced`
	predicate(repeatRecordMatch, "bed-repeat-rotation")
	repeatRecord := map[string]any{"dimension": "minecraft:overworld", "pos": []int32{11, -60, 7}, "yaw": float32(-63.75), "pitch": float32(12.5)}
	checkDisk("after same-bed click", repeatRecord)

	command("setblock 11 -60 7 minecraft:air", "commands.setblock.success")
	d.command("execute if block 11 -60 6 minecraft:red_bed run setblock 11 -60 6 minecraft:air")
	predicate("if block 11 -60 6 minecraft:air if block 11 -60 7 minecraft:air "+repeatRecordMatch, "bed-removed-with-record")
	command("tp @s 0.5 -60 0.5", "commands.teleport.success.location.single")
	predicate(`if data entity @s {Pos:[0.5d,-60.0d,0.5d],Health:20.0f}`, "bed-missing-death-start")
	respawn("removed-bed", [6]float64{-4.5, -60, -7.5}, -37.5, 12.25, true)
	predicate("unless data entity @s respawn", "bed-missing-cleared")
	checkDisk("after removed-bed death", nil)
	d.expectAge(age)
}

func checkBedSpawnSync(t *testing.T, data []byte, want [6]float64, wantYaw, wantPitch float32) {
	t.Helper()
	r := protocol.NewPacketReader(data)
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
	yaw, a := r.Float()
	pitch, b := r.Float()
	flags, cc := r.Int()
	t.Logf("Sync Position xyz+velocity=%v yaw=%g pitch=%g flags=%d", actual, yaw, pitch, flags)
	if actual != want || yaw != wantYaw || pitch != wantPitch || flags != 0 || a != nil || b != nil || cc != nil || r.Remaining() != 0 {
		t.Fatalf("Sync Position = %v yaw=%g pitch=%g flags=%d, want %v yaw=%g pitch=%g absolute", actual, yaw, pitch, flags, want, wantYaw, wantPitch)
	}
}
