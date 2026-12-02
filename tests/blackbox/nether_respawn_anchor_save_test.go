//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"math"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

func TestNetherRespawnAnchorSaveHandoffParity(t *testing.T) {
	jar := blackboxJar(t)
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute)
	defer cancel()
	const playerA, playerB = effectiveDriverName, effectiveSpyName
	raw := savedWorldSpawn{dimension: "minecraft:overworld", pos: [3]int32{-5, -60, -8}, yaw: -37.5, pitch: 12.25}
	stand := [3]float64{11.5, 132, 5.5}
	standRot := [2]float32{math.Float32frombits(0xb6a5cfad), 0}
	fromVanilla := [3]float64{11.5, 132, 7.5}
	fromVanillaRot := [2]float32{176, 14}
	fromMcGo := [3]float64{10.5, 132, 6.5}
	fromMcGoRot := [2]float32{-90, 11}
	vanillaDir := t.TempDir()
	vanillaWorld := filepath.Join(vanillaDir, "world")
	goWorld := filepath.Join(t.TempDir(), "world")
	readbackDir := t.TempDir()
	readbackWorld := filepath.Join(readbackDir, "world")

	startVanilla := func(t *testing.T, dir string) (addr string, stop func()) {
		t.Helper()
		port, ok := freePort()
		if !ok {
			t.Skip("loopback unavailable")
		}
		addr, say, wait := vanillaConsole(t, jar, port, map[string]string{
			"gamemode": "adventure", "view-distance": "2", "simulation-distance": "2",
		}, map[string]string{"ops.json": opsJSONFor(playerA, playerB)}, dir)
		return addr, func() {
			say("stop")
			if code := wait(); code != 0 {
				t.Fatalf("vanilla exited %d:\n%s", code, vanillaLogTailText(dir))
			}
		}
	}

	if !t.Run("vanilla writes", func(t *testing.T) {
		addr, stop := startVanilla(t, vanillaDir)
		c := compactSaveOpen(t, ctx, addr, 776, playerA)
		d := movingBorderDriver{t: t, ctx: ctx, client: c}
		age := freezeAnchorHandoff(&d)
		anchorHandoffReply(&d, raw.command(), "commands.setworldspawn.success")
		approachAnchorForHandoff(&d, fromVanilla, fromVanillaRot)
		anchorHandoffReply(&d, "fill 8 131 3 14 131 9 minecraft:stone", "commands.fill.success")
		anchorHandoffReply(&d, "setblock 11 132 6 minecraft:respawn_anchor[charges=2]", "commands.setblock.success")
		checkLiveAnchorHandoff(&d, 2, false)
		clickAnchorForHandoff(&d)
		checkLiveAnchorHandoff(&d, 2, true)
		d.expectAge(age)
		anchorHandoffReply(&d, "save-all flush", "commands.save.success")
		_ = c.Close()
		stop()
		checkAnchorHandoffRegion(t, vanillaWorld, 2)
		checkAnchorHandoffPlayer(t, vanillaWorld, playerA, fromVanilla, fromVanillaRot)
		checkSavedWorldSpawn(t, vanillaWorld, raw)
	}) {
		return
	}

	if !t.Run("mc-go cold loads and writes", func(t *testing.T) {
		cpWorld(t, vanillaWorld, goWorld)
		s, addr, stop := nativeSavePublicServer(t, goWorld)
		c := compactSaveOpen(t, ctx, addr, 776, playerA)
		d := movingBorderDriver{t: t, ctx: ctx, client: c}
		checkAnchorHandoffJoin(&d, fromVanilla, fromVanillaRot)
		age := freezeAnchorHandoff(&d)
		anchorHandoffReply(&d, "defaultgamemode adventure", "commands.defaultgamemode.success")
		checkLiveAnchorHandoff(&d, 2, true)
		collectAnchorDeath(t, ctx, c, "loaded-from-vanilla", anchorNether, stand, standRot[0], standRot[1], false, raw)
		checkLiveAnchorHandoff(&d, 1, true)
		d.expectAge(age)

		other := compactSaveOpen(t, ctx, addr, 776, playerB)
		writer := movingBorderDriver{t: t, ctx: ctx, client: other}
		approachAnchorForHandoff(&writer, fromMcGo, fromMcGoRot)
		checkLiveAnchorHandoff(&writer, 1, false)
		clickAnchorForHandoff(&writer)
		checkLiveAnchorHandoff(&writer, 1, true)
		writer.expectAge(age)
		if err := s.SaveWorld(); err != nil {
			t.Fatal(err)
		}
		cpWorld(t, goWorld, readbackWorld)
		_ = other.Close()
		_ = c.Close()
		stop()
		checkAnchorHandoffRegion(t, readbackWorld, 1)
		checkAnchorHandoffPlayer(t, readbackWorld, playerA, stand, standRot)
		checkAnchorHandoffPlayer(t, readbackWorld, playerB, fromMcGo, fromMcGoRot)
		checkSavedWorldSpawn(t, readbackWorld, raw)
	}) {
		return
	}

	t.Run("vanilla cold loads and uses", func(t *testing.T) {
		addr, stop := startVanilla(t, readbackDir)
		c := compactSaveOpen(t, ctx, addr, 776, playerB)
		d := movingBorderDriver{t: t, ctx: ctx, client: c}
		checkAnchorHandoffJoin(&d, fromMcGo, fromMcGoRot)
		age := freezeAnchorHandoff(&d)
		checkLiveAnchorHandoff(&d, 1, true)
		collectAnchorDeath(t, ctx, c, "loaded-from-mc-go", anchorNether, stand, standRot[0], standRot[1], false, raw)
		checkLiveAnchorHandoff(&d, 0, true)
		d.expectAge(age)
		anchorHandoffReply(&d, "save-all flush", "commands.save.success")
		_ = c.Close()
		stop()
		checkAnchorHandoffRegion(t, readbackWorld, 0)
		checkAnchorHandoffPlayer(t, readbackWorld, playerB, stand, standRot)
		checkSavedWorldSpawn(t, readbackWorld, raw)
	})
}

func freezeAnchorHandoff(d *movingBorderDriver) int64 {
	d.t.Helper()
	anchorHandoffReply(d, "tick freeze", "commands.tick.status.frozen")
	return d.age()
}

func anchorHandoffReply(d *movingBorderDriver, cmd, key string) {
	d.t.Helper()
	movingBorderReply(d.t, d.command(cmd), key)
}

func requireAnchorHandoffState(d *movingBorderDriver, token, condition string) {
	d.t.Helper()
	packets := d.command("execute " + condition + ` run tellraw @s "` + token + `"`)
	if !slices.ContainsFunc(packets, func(p conformance.Packet) bool { return compactSaveLiteralToken(p, token) }) {
		d.t.Fatalf("missing %s receipt for %s", token, condition)
	}
}

func approachAnchorForHandoff(d *movingBorderDriver, pos [3]float64, rot [2]float32) {
	d.t.Helper()
	c := d.client
	if err := c.Command(fmt.Sprintf("execute in %s run tp @s %g %g %g %g %g", anchorNether, pos[0], pos[1], pos[2], rot[0], rot[1])); err != nil {
		d.t.Fatal(err)
	}
	respawn := mixedWait(d.t, c, func(p conformance.Packet) bool { return p.ID == server.IDPlayRespawn })
	if got := decodeRespawnBlackbox(d.t, "anchor transfer", respawn.Data); got.dim != anchorNether || got.mode != server.GameModeAdventure {
		d.t.Fatalf("anchor transfer Respawn = %+v", got)
	}
	p := mixedWait(d.t, c, func(p conformance.Packet) bool { return p.ID == server.IDPlaySyncPos })
	checkAnchorSync(d.t, "anchor transfer", p.Data, pos, rot[0], rot[1])
	mixedSend(d.t, c, server.IDPlayPlayerLoadedSB, nil)
	awaitHandoffAnchorColumn(d, nil)
}

func checkAnchorHandoffJoin(d *movingBorderDriver, pos [3]float64, rot [2]float32) {
	d.t.Helper()
	packets := d.client.InitialPackets()
	for _, p := range packets {
		if p.ID == server.IDPlaySyncPos {
			checkAnchorSync(d.t, "cold anchor join", p.Data, pos, rot[0], rot[1])
			awaitHandoffAnchorColumn(d, packets)
			return
		}
	}
	d.t.Fatal("cold anchor join lacked a Sync Position")
}

func awaitHandoffAnchorColumn(d *movingBorderDriver, initial []conformance.Packet) {
	d.t.Helper()
	var column bool
	arrived := func(p conformance.Packet) bool {
		switch p.ID {
		case server.IDPlayChunkData:
			r := protocol.NewPacketReader(p.Data)
			x, xErr := r.Int()
			z, zErr := r.Int()
			column = column || xErr == nil && zErr == nil && x == 0 && z == 0
		case server.IDPlayChunkBatchDone:
			return column
		}
		return false
	}
	if slices.ContainsFunc(initial, arrived) {
		return
	}
	ctx, cancel := context.WithTimeout(d.ctx, 30*time.Second)
	defer cancel()
	if _, err := d.client.WaitPacket(ctx, arrived); err != nil {
		d.t.Fatalf("Nether anchor column did not arrive: %v", err)
	}
}

func checkLiveAnchorHandoff(d *movingBorderDriver, charges int, assigned bool) {
	d.t.Helper()
	point := "unless data entity @s respawn"
	if assigned {
		point = `if data entity @s {respawn:{dimension:"minecraft:the_nether",pos:[I;11,132,6],yaw:0.0f,pitch:0.0f}} unless data entity @s respawn.forced`
	}
	condition := fmt.Sprintf("if dimension %s if entity @s[gamemode=adventure] if block 11 132 6 minecraft:respawn_anchor[charges=%d] if block 11 131 5 minecraft:stone if block 11 132 5 minecraft:air if block 11 133 5 minecraft:air %s", anchorNether, charges, point)
	requireAnchorHandoffState(d, "anchor-save-live-state", condition)
	d.t.Logf("live anchor charge=%d assigned=%t in Nether, north floor and stand cells verified", charges, assigned)
}

func clickAnchorForHandoff(d *movingBorderDriver) {
	d.t.Helper()
	requireAnchorHandoffState(d, "anchor-save-empty-hand", "unless data entity @s Inventory[0]")
	const seq = 48
	var use protocol.Buffer
	use.VarInt(0)
	use.Position(11, 132, 6)
	use.VarInt(1)
	use.Float(0.5)
	use.Float(1)
	use.Float(0.5)
	use.Bool(false)
	use.Bool(false)
	use.VarInt(seq)
	mixedSend(d.t, d.client, server.IDPlayUseItemOnSB, use.Bytes())
	mixedWait(d.t, d.client, func(p conformance.Packet) bool {
		if p.ID != server.IDPlayBlockChangedAck {
			return false
		}
		r := protocol.NewPacketReader(p.Data)
		got, err := r.VarInt()
		return err == nil && got == seq && r.Remaining() == 0
	})
	d.t.Logf("actual anchor click ACK %d", seq)
}

func checkAnchorHandoffRegion(t *testing.T, root string, charges int) {
	t.Helper()
	region := filepath.Join(world.DimensionDir(root, anchorNether), "region")
	chunk := readSavedChunk(t, region, 0, 0, 0, 256)
	for _, expected := range []struct {
		x, y, z int
		state   string
	}{
		{11, 132, 6, fmt.Sprintf("respawn_anchor[charges=%d]", charges)},
		{11, 131, 5, "stone"},
		{11, 132, 5, "air"},
		{11, 133, 5, "air"},
	} {
		if got := chunk.blocks[(expected.y*16+expected.z)*16+expected.x]; got != expected.state {
			t.Errorf("Nether region block (%d,%d,%d)=%q, want %q", expected.x, expected.y, expected.z, got, expected.state)
		}
	}
	t.Logf("decoded Nether region charge=%d and stand-up terrain", charges)
}

func checkAnchorHandoffPlayer(t *testing.T, root, name string, pos [3]float64, rot [2]float32) {
	t.Helper()
	player := readPlayerSaveNBT(t, root, name)
	want := map[string]any{"dimension": anchorNether, "pos": []int32{11, 132, 6}, "yaw": float32(0), "pitch": float32(0)}
	if got := player["respawn"]; !reflect.DeepEqual(got, want) {
		t.Errorf("%s typed respawn=%#v, want %#v", name, got, want)
	}
	wantPos := nbt.List{Elem: nbt.TagDouble, Items: []any{pos[0], pos[1], pos[2]}}
	wantRot := nbt.List{Elem: nbt.TagFloat, Items: []any{rot[0], rot[1]}}
	if player["Dimension"] != anchorNether || !reflect.DeepEqual(player["Pos"], wantPos) || !reflect.DeepEqual(player["Rotation"], wantRot) {
		t.Errorf("%s saved current dimension=%#v pos=%#v rotation=%#v, want Nether %v %v", name, player["Dimension"], player["Pos"], player["Rotation"], pos, rot)
	}
	t.Logf("%s typed personal respawn=%#v, saved dimension=%s pos=%v rotation=%v", name, player["respawn"], player["Dimension"], pos, rot)
}
