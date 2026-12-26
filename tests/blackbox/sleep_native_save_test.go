//go:build blackbox

package blackbox

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestSleepingPlayerNativeSaveParity(t *testing.T) {
	withEffectiveSpawnServers(t, func(t *testing.T, addr, world string, save func() error) {
		ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
		defer cancel()
		peer := compactSaveOpen(t, ctx, addr, 776, effectiveDriverName)
		d := movingBorderDriver{t: t, ctx: ctx, client: peer}
		captureSleepingPlayerSave(&d, world, save)
		const occupiedBed = "if block 10 -60 11 minecraft:red_bed[part=head,facing=south,occupied=true] if block 10 -60 10 minecraft:red_bed[part=foot,facing=south,occupied=true]"
		requireSleepingPlayerCondition(&d, occupiedBed, "live-rested-bed-occupied")

		var wake protocol.Buffer
		wake.VarInt(peer.EntityID)
		wake.VarInt(0) // Leave bed.
		wake.VarInt(0)
		mixedSend(t, peer, server.IDPlayPlayerCommandSB, wake.Bytes())
		const awakeBed = "unless data entity @s sleeping_pos if block 10 -60 11 minecraft:red_bed[part=head,facing=south,occupied=false] if block 10 -60 10 minecraft:red_bed[part=foot,facing=south,occupied=false]"
		const awakeMarker = "live-player-left-bed"
		start := d.age()
		for {
			for _, p := range d.command(`execute ` + awakeBed + ` run tellraw @s "` + awakeMarker + `"`) {
				if compactSaveLiteralToken(p, awakeMarker) {
					return
				}
			}
			if d.age() >= start+20 {
				for _, cmd := range []string{
					"data get entity @s sleeping_pos",
					`execute if block 10 -60 11 minecraft:red_bed[occupied=true] run tellraw @s "head-occupied"`,
					`execute if block 10 -60 10 minecraft:red_bed[occupied=true] run tellraw @s "foot-occupied"`,
				} {
					for _, p := range d.command(cmd) {
						if p.ID == server.IDPlaySystemChatCB {
							t.Logf("%s: %s %q", cmd, chatKey(p.Data), p.Data)
						}
					}
				}
				t.Fatal("player did not leave a free bed")
			}
			time.Sleep(50 * time.Millisecond)
		}
	})
}

func captureSleepingPlayerSave(d *movingBorderDriver, world string, save func() error) {
	t := d.t
	t.Helper()
	awaitSleepColumn(t, d.client, 0, 0)
	command := func(cmd, receipt string) {
		t.Helper()
		movingBorderReply(t, d.command(cmd), receipt)
	}
	readSave := func() map[string]any {
		t.Helper()
		if save == nil {
			command("save-all flush", "commands.save.success")
		} else if err := save(); err != nil {
			t.Fatal(err)
		}
		return readPlayerSaveNBT(t, world, effectiveDriverName)
	}
	awake := readSave()
	if _, present := awake["sleeping_pos"]; present || awake["SleepTimer"] != int16(0) {
		t.Fatalf("awake file has sleeping_pos=%#v and SleepTimer=%#v", awake["sleeping_pos"], awake["SleepTimer"])
	}

	command("gamerule minecraft:spawn_mobs false", "commands.gamerule.set")
	command("gamerule minecraft:players_sleeping_percentage 101", "commands.gamerule.set")
	command("setblock 10 -60 10 minecraft:red_bed[part=foot,facing=south,occupied=false]", "commands.setblock.success")
	command("setblock 10 -60 11 minecraft:red_bed[part=head,facing=south,occupied=false]", "commands.setblock.success")
	command("time set 18000", "commands.time.set.absolute")
	command("tp @s 10.5 -60 9.5", "commands.teleport.success.location.single")

	clickAndConfirmSleep(t, d.client, [3]int32{10, -60, 10}, 73)

	startAge := d.age()
	for d.age() < startAge+105 {
		select {
		case <-d.ctx.Done():
			t.Fatal("world age did not advance through the sleep window")
		case <-time.After(200 * time.Millisecond):
		}
	}
	const marker = "sleep-save-rested"
	var rested bool
	for _, p := range d.command(`execute if data entity @s {SleepTimer:100s,sleeping_pos:[I;10,-60,11]} if block 10 -60 11 minecraft:red_bed[occupied=true] run tellraw @s "` + marker + `"`) {
		rested = rested || compactSaveLiteralToken(p, marker)
	}
	if !rested {
		t.Fatal("missing live 100-tick sleep and occupied bed receipt")
	}
	asleep := readSave()
	raw, err := os.ReadFile(filepath.Join(world, "players", "stats", server.DashUUID(server.OfflineUUID(effectiveDriverName))+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var top struct {
		Stats map[string]map[string]int32 `json:"stats"`
	}
	if err := json.Unmarshal(raw, &top); err != nil {
		t.Fatal(err)
	}
	custom := top.Stats["minecraft:custom"]
	if elapsed, ok := custom["minecraft:time_since_rest"]; !ok || elapsed != 0 || custom["minecraft:sleep_in_bed"] != 1 {
		t.Errorf("sleeping custom stats = %v, want one sleep and explicit time_since_rest 0", custom)
	}
	if got := asleep["SleepTimer"]; got != int16(100) {
		t.Errorf("asleep SleepTimer = %#v (%T), want short(100)", got, got)
	}
	if got, want := asleep["sleeping_pos"], []int32{10, -60, 11}; !reflect.DeepEqual(got, want) {
		t.Errorf("asleep sleeping_pos = %#v, want %#v", got, want)
	}
}

func TestColdSleepingPlayerNativeSaveParity(t *testing.T) {
	jar := blackboxJar(t)
	props := map[string]string{"gamemode": "adventure", "view-distance": "2", "simulation-distance": "2"}
	ops := map[string]string{"ops.json": opsJSONFor(effectiveDriverName, effectiveSpyName)}
	startVanilla := func(t *testing.T, dir string) (string, func()) {
		t.Helper()
		port, ok := freePort()
		if !ok {
			t.Skip("loopback unavailable")
		}
		return startVanillaInDir(t, jar, port, props, ops, dir)
	}

	source, snapshot := t.TempDir(), filepath.Join(t.TempDir(), "world")
	damagedSnapshot := filepath.Join(t.TempDir(), "world")
	func() {
		addr, stop := startVanilla(t, source)
		defer stop()
		ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
		defer cancel()
		peer := compactSaveOpen(t, ctx, addr, server.ProtocolVersion, effectiveDriverName)
		defer peer.Close()
		d := movingBorderDriver{t: t, ctx: ctx, client: peer}
		world := filepath.Join(source, "world")
		captureSleepingPlayerSave(&d, world, nil)
		cpWorld(t, world, snapshot)

		observer := compactSaveOpen(t, ctx, addr, server.ProtocolVersion, effectiveSpyName)
		defer observer.Close()
		watch := movingBorderDriver{t: t, ctx: ctx, client: observer}
		movingBorderReply(t, watch.command("setblock 10 -60 10 minecraft:stone strict"), "commands.setblock.success")
		requireSleepingPlayerCondition(&watch, "if block 10 -60 10 minecraft:stone if block 10 -60 11 minecraft:red_bed[part=head,facing=south,occupied=true]", "damaged-bed-before-save")
		movingBorderReply(t, watch.command("save-all flush"), "commands.save.success")
		cpWorld(t, world, damagedSnapshot)

		// Pair the earlier sleeping player file with the later damaged terrain.
		playerFile := filepath.Join("players", "data", server.DashUUID(server.OfflineUUID(effectiveDriverName))+".dat")
		sleeping, err := os.ReadFile(filepath.Join(snapshot, playerFile))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(damagedSnapshot, playerFile), sleeping, 0600); err != nil {
			t.Fatal(err)
		}
	}()

	checkNativeSnapshot := func(t *testing.T, snapshot string, footReplaced bool) {
		t.Helper()
		for _, target := range []string{"vanilla", "mc-go"} {
			t.Run(target, func(t *testing.T) {
				dir := t.TempDir()
				world := filepath.Join(dir, "world")
				cpWorld(t, snapshot, world)
				if target == "vanilla" {
					addr, stop := startVanilla(t, dir)
					defer stop()
					verifyColdSleepingPlayer(t, addr, world, footReplaced)
				} else {
					s, addr, stop := nativeSavePublicServer(t, world)
					defer stop()
					s.SetOpLevel(effectiveDriverName, 4)
					s.SetOpLevel(effectiveSpyName, 4)
					verifyColdSleepingPlayer(t, addr, world, footReplaced)
				}
			})
		}
	}
	checkNativeSnapshot(t, snapshot, false)
	t.Run("foot-replaced", func(t *testing.T) {
		checkNativeSnapshot(t, damagedSnapshot, true)
	})

	t.Run("go-to-vanilla", func(t *testing.T) {
		dir := t.TempDir()
		world := filepath.Join(dir, "world")
		func() {
			source := filepath.Join(t.TempDir(), "world")
			s, addr, stop := nativeSavePublicServer(t, source)
			defer stop()
			s.SetOpLevel(effectiveDriverName, 4)
			ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
			defer cancel()
			peer := compactSaveOpen(t, ctx, addr, server.ProtocolVersion, effectiveDriverName)
			d := movingBorderDriver{t: t, ctx: ctx, client: peer}
			captureSleepingPlayerSave(&d, source, s.SaveWorld)
			cpWorld(t, source, world)
		}()
		addr, stop := startVanilla(t, dir)
		defer stop()
		verifyColdSleepingPlayer(t, addr, world, false)
	})
}

func verifyColdSleepingPlayer(t *testing.T, addr, world string, footReplaced bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 35*time.Second)
	defer cancel()
	observer := compactSaveOpen(t, ctx, addr, server.ProtocolVersion, effectiveSpyName)
	watch := movingBorderDriver{t: t, ctx: ctx, client: observer}
	defer observer.Close()
	occupiedFoot := "minecraft:red_bed[part=foot,facing=south,occupied=true]"
	clearFoot := "minecraft:red_bed[part=foot,facing=south,occupied=false]"
	if footReplaced {
		occupiedFoot, clearFoot = "minecraft:stone", "minecraft:stone"
	}
	const bed = "if block 10 -60 11 minecraft:red_bed[part=head,facing=south,occupied="
	const foot = "] if block 10 -60 10 "
	requireSleepingPlayerCondition(&watch, bed+"true"+foot+occupiedFoot, "bed-occupied-before-cold-login")

	peer := compactSaveOpen(t, ctx, addr, server.ProtocolVersion, effectiveDriverName)
	defer peer.Close()
	d := movingBorderDriver{t: t, ctx: ctx, client: peer}
	var syncFound bool
	for _, p := range peer.InitialPackets() {
		if p.ID == server.IDPlaySyncPos {
			syncFound = true
			checkBedSpawnSync(t, p.Data, [6]float64{10.5, -59.3125, 11.5}, 0, 0)
			break
		}
	}
	if !syncFound {
		t.Fatal("cold join did not send a position")
	}
	requireSleepingPlayerCondition(&d, "if data entity @s {Pos:[10.5d,-59.3125d,11.5d],Rotation:[0.0f,0.0f],SleepTimer:0s} unless data entity @s sleeping_pos", "cold-player-awake")
	requireSleepingPlayerCondition(&watch, bed+"false"+foot+clearFoot, "bed-free-after-cold-login")

	movingBorderReply(t, d.command("save-all flush"), "commands.save.success")
	saved := readPlayerSaveNBT(t, world, effectiveDriverName)
	wantPos := nbt.List{Elem: nbt.TagDouble, Items: []any{10.5, -59.3125, 11.5}}
	if got := saved["Pos"]; !reflect.DeepEqual(got, wantPos) {
		t.Errorf("cold file Pos = %#v, want %#v", got, wantPos)
	}
	if _, sleeping := saved["sleeping_pos"]; sleeping || saved["SleepTimer"] != int16(0) {
		t.Errorf("cold file has sleeping_pos=%#v and SleepTimer=%#v", saved["sleeping_pos"], saved["SleepTimer"])
	}
}

func requireSleepingPlayerCondition(d *movingBorderDriver, predicate, token string) {
	d.t.Helper()
	for _, p := range d.command(`execute ` + predicate + ` run tellraw @s "` + token + `"`) {
		if compactSaveLiteralToken(p, token) {
			return
		}
	}
	d.t.Fatalf("missing receipt for %s", predicate)
}

// A setup command can see the bed before the clicking client has
// acknowledged the chunk containing it.
func awaitSleepColumn(t *testing.T, actor *conformance.PlayClient, chunkX, chunkZ int32) {
	t.Helper()
	var bedColumn bool
	chunkReady := func(p conformance.Packet) bool {
		if p.ID == server.IDPlayChunkData {
			r := protocol.NewPacketReader(p.Data)
			x, xErr := r.Int()
			z, zErr := r.Int()
			bedColumn = bedColumn || xErr == nil && zErr == nil && x == chunkX && z == chunkZ
		}
		return p.ID == server.IDPlayChunkBatchDone && bedColumn
	}
	if !slices.ContainsFunc(actor.InitialPackets(), chunkReady) {
		mixedWait(t, actor, chunkReady)
	}
}

func clickAndConfirmSleep(t *testing.T, actor *conformance.PlayClient, foot [3]int32, seq int32) {
	t.Helper()
	// Fence the movement on the sleeper's connection after its
	// Play client has answered the position synchronization.
	movingBorderReply(t, capturePlayCommand(t, actor, "data get entity @s Pos"), "commands.data.entity.query")
	// The world must tick after the time command before the bed uses the
	// new night's sky light. A clock setting receipt alone is too early.
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	clock := movingBorderDriver{t: t, ctx: ctx, client: actor}
	start := clock.age()
	for clock.age() < start+2 {
		select {
		case <-ctx.Done():
			t.Fatal("world did not advance after setting midnight")
		case <-time.After(30 * time.Millisecond):
		}
	}

	var use protocol.Buffer
	use.VarInt(0)
	use.Position(foot[0], foot[1], foot[2])
	use.VarInt(1)
	use.Float(.5)
	use.Float(1)
	use.Float(.5)
	use.Bool(false)
	use.Bool(false)
	use.VarInt(seq)
	mixedSend(t, actor, server.IDPlayUseItemOnSB, use.Bytes())
	var feedback []string
	mixedWait(t, actor, func(p conformance.Packet) bool {
		if p.ID == server.IDPlaySystemChatCB {
			feedback = append(feedback, chatKey(p.Data))
		}
		if p.ID != server.IDPlayBlockChangedAck {
			return false
		}
		r := protocol.NewPacketReader(p.Data)
		got, err := r.VarInt()
		return err == nil && got == seq && r.Remaining() == 0
	})
	for _, p := range capturePlayCommand(t, actor, "data get entity @s sleeping_pos") {
		if p.ID == server.IDPlaySystemChatCB {
			feedback = append(feedback, chatKey(p.Data))
		}
	}
	if !slices.Contains(feedback, "commands.data.entity.query") {
		t.Fatalf("sleeper did not enter the bed: %v", feedback)
	}
}
