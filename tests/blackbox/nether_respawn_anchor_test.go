//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"reflect"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

const anchorNether = "minecraft:the_nether"

type anchorRespawnScenario struct {
	name             string
	charges          int
	forced, depleted bool
	northFloor       string
	borderEdge       bool
	standWest        bool
}

func TestNetherRespawnAnchorParity(t *testing.T) {
	runAnchorRespawnScenarios(t, []anchorRespawnScenario{
		{name: "click-and-consume", charges: 1},
		{name: "depleted-fallback", charges: 1, depleted: true},
		{name: "forced-no-cost", charges: 1, forced: true},
		{name: "forced-zero-charge", forced: true},
	})
}

func TestNetherAnchorStandUpTerrainParity(t *testing.T) {
	runAnchorRespawnScenarios(t, []anchorRespawnScenario{
		{name: "dangerous-north", charges: 2, northFloor: "minecraft:magma_block", standWest: true},
		{name: "north-aabb-crosses-border", charges: 2, borderEdge: true, standWest: true},
		{name: "north-slab-below", charges: 2, northFloor: "minecraft:stone_slab[type=bottom,waterlogged=false]", standWest: true},
		{name: "north-pane-below", charges: 2, northFloor: "minecraft:glass_pane[east=true,north=true,south=true,waterlogged=false,west=true]"},
	})
}

func runAnchorRespawnScenarios(t *testing.T, scenarios []anchorRespawnScenario) {
	t.Helper()
	for _, scenario := range scenarios {
		t.Run(scenario.name, func(t *testing.T) {
			withEffectiveSpawnServers(t, func(t *testing.T, addr, worldDir string, save func() error) {
				runNetherRespawnAnchorMeasurement(t, addr, worldDir, save, scenario)
			})
		})
	}
}

func runNetherRespawnAnchorMeasurement(t *testing.T, addr, worldDir string, save func() error, scenario anchorRespawnScenario) {
	charges := scenario.charges
	const actor = effectiveDriverName
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	c := compactSaveOpen(t, ctx, addr, 776, actor)
	defer c.Close()
	d := movingBorderDriver{t: t, ctx: ctx, client: c}
	command := func(cmd, key string) {
		t.Helper()
		movingBorderReply(t, d.command(cmd), key)
	}
	match := func(label, condition string) bool {
		token := "anchor-" + label
		packets := d.command("execute " + condition + ` run tellraw @s "` + token + `"`)
		return slices.ContainsFunc(packets, func(p conformance.Packet) bool { return compactSaveLiteralToken(p, token) })
	}
	setup := func(label, condition string) {
		t.Helper()
		if !match(label, condition) {
			t.Fatalf("%s did not satisfy %s", label, condition)
		}
	}
	state := func(label, condition string) {
		t.Helper()
		if !match(label, condition) {
			t.Errorf("%s did not satisfy %s", label, condition)
			return
		}
		t.Logf("%s verified %s", label, condition)
	}
	command("tick freeze", "commands.tick.status.frozen")
	age := d.age()
	raw := savedWorldSpawn{dimension: "minecraft:overworld", pos: [3]int32{-5, -60, -8}, yaw: -37.5, pitch: 12.25}
	command(raw.command(), "commands.setworldspawn.success")
	setup("default-terrain", "if entity @s[gamemode=adventure] if block -5 -61 -8 minecraft:grass_block if block -5 -60 -8 minecraft:air if block -5 -59 -8 minecraft:air")
	const approach = "tp @s 11.5 132 7.5 176.25 14.5"
	if err := c.Command("execute in " + anchorNether + " run " + approach); err != nil {
		t.Fatal(err)
	}
	teleport := mixedWait(t, c, func(p conformance.Packet) bool { return p.ID == server.IDPlayRespawn })
	if info := decodeRespawnBlackbox(t, "anchor approach", teleport.Data); info.dim != anchorNether || info.mode != server.GameModeAdventure {
		t.Fatalf("Nether approach Respawn = %+v", info)
	}
	packet := mixedWait(t, c, func(p conformance.Packet) bool { return p.ID == server.IDPlaySyncPos })
	checkAnchorSync(t, "approach", packet.Data, [3]float64{11.5, 132, 7.5}, 176.25, 14.5)
	mixedSend(t, c, server.IDPlayPlayerLoadedSB, nil)
	columnCtx, cancelColumn := context.WithTimeout(ctx, 25*time.Second)
	defer cancelColumn()
	var haveColumn bool
	if _, err := c.WaitPacket(columnCtx, func(p conformance.Packet) bool {
		switch p.ID {
		case server.IDPlayChunkData:
			r := protocol.NewPacketReader(p.Data)
			x, xErr := r.Int()
			z, zErr := r.Int()
			haveColumn = haveColumn || xErr == nil && zErr == nil && x == 0 && z == 0
		case server.IDPlayChunkBatchDone:
			return haveColumn
		}
		return false
	}); err != nil {
		t.Fatalf("Nether anchor column and batch receipt: %v", err)
	}
	command("fill 8 131 3 14 131 9 minecraft:stone", "commands.fill.success")
	northFloor := "minecraft:stone"
	if scenario.northFloor != "" {
		northFloor = scenario.northFloor
		command("setblock 11 131 5 "+northFloor, "commands.setblock.success")
	}
	if scenario.borderEdge {
		checkAnchorTerrainBorder(t, ctx, c)
	}
	northSupport := "if block 11 131 5 " + northFloor
	anchorState := func(charges int) string {
		return fmt.Sprintf("if block 11 132 6 minecraft:respawn_anchor[charges=%d]", charges)
	}
	command(fmt.Sprintf("setblock 11 132 6 minecraft:respawn_anchor[charges=%d]", charges), "commands.setblock.success")
	setup("forge-terrain", "if dimension "+anchorNether+" "+anchorState(charges)+" "+northSupport+" if block 11 132 5 minecraft:air if block 11 133 5 minecraft:air if block 10 131 6 minecraft:stone if block 10 132 6 minecraft:air if block 10 133 6 minecraft:air")
	setup("approach", `if data entity @s {Pos:[11.5d,132.0d,7.5d],Rotation:[176.25f,14.5f]} unless data entity @s respawn unless data entity @s Inventory[0]`)
	d.expectAge(age)

	record := map[string]any{"dimension": anchorNether, "pos": []int32{11, 132, 6}, "yaw": float32(0), "pitch": float32(0)}
	const matchRecord = `if data entity @s {respawn:{dimension:"minecraft:the_nether",pos:[I;11,132,6],yaw:0.0f,pitch:0.0f}}`
	liveRecord := matchRecord + " unless data entity @s respawn.forced"
	if scenario.forced {
		command("spawnpoint @s 11 132 6 0 0", "commands.spawnpoint.success.single")
		record["forced"] = int8(1)
		liveRecord = matchRecord + ` if data entity @s {respawn:{forced:1b}}`
	} else {
		var use protocol.Buffer
		use.VarInt(0)
		use.Position(11, 132, 6)
		use.VarInt(1)
		use.Float(0.5)
		use.Float(1)
		use.Float(0.5)
		use.Bool(false)
		use.Bool(false)
		const seq = 41
		use.VarInt(seq)
		mixedSend(t, c, server.IDPlayUseItemOnSB, use.Bytes())
		var chat []string
		var ack bool
		var sounds int
		collect := func(p conformance.Packet) {
			switch p.ID {
			case server.IDPlaySystemChatCB:
				if key, _, ok := componentArgs(fmt.Sprintf("%#x:%s", p.ID, p.Data)); ok {
					chat = append(chat, fmt.Sprintf("%s/%d", key, p.Data[len(p.Data)-1]))
				}
			case server.IDPlayBlockChangedAck:
				r := protocol.NewPacketReader(p.Data)
				n, err := r.VarInt()
				ack = ack || err == nil && n == seq && r.Remaining() == 0
			}
			if checkAnchorSound(t, p, "block.respawn_anchor.set_spawn", [3]float64{11.5, 132.5, 6.5}) {
				sounds++
			}
		}
		mixedWait(t, c, func(p conformance.Packet) bool {
			collect(p)
			return ack
		})
		fenceCtx, release := context.WithTimeout(ctx, 10*time.Second)
		defer release()
		if err := compactSaveFence(fenceCtx, c, "anchor-click-fence", collect); err != nil {
			t.Fatal(err)
		}
		t.Logf("click seq=%d ACK=%t, chat=%v, set-spawn sounds=%d", seq, ack, chat, sounds)
		if !slices.Equal(chat, []string{"block.minecraft.set_spawn/0"}) || sounds != 1 {
			t.Errorf("anchor click got %v and %d sounds, want one set-spawn chat and sound", chat, sounds)
		}
	}
	state("registered-record", liveRecord+" "+anchorState(charges)+" "+northSupport)
	checkSave := func(label string, want map[string]any) {
		t.Helper()
		if save == nil {
			command("save-all flush", "commands.save.success")
		} else if err := save(); err != nil {
			t.Fatalf("%s SaveWorld: %v", label, err)
		}
		got, exists := readPlayerSaveNBT(t, worldDir, actor)["respawn"]
		if want == nil && exists || want != nil && !reflect.DeepEqual(got, want) {
			t.Errorf("%s typed respawn = %#v present=%t, want %#v", label, got, exists, want)
		}
		checkSavedWorldSpawn(t, worldDir, raw)
		d.expectAge(age)
		t.Logf("%s at game age %d, typed respawn=%#v present=%t, raw world spawn=%+v", label, age, got, exists, raw)
	}
	checkSave("registered", record)
	if scenario.depleted {
		// Keep the Nether column available for the charge receipt after the
		// dying player returns to the Overworld.
		command("forceload add 11 6", "commands.forceload.added.single")
		command("setblock 11 132 6 minecraft:respawn_anchor[charges=0]", "commands.setblock.success")
		state("depleted-before-death", liveRecord+" "+anchorState(0))
		fallback := [3]float64{-4.5, -60, -7.5}
		collectAnchorDeath(t, ctx, c, "depleted", raw.dimension, fallback, raw.yaw, raw.pitch, true, raw)
		state("depleted-cleared", "unless data entity @s respawn")
		state("depleted-charge", "in "+anchorNether+" "+anchorState(0))
		checkSave("depleted", nil)
		return
	}
	standUp := [3]float64{11.5, 132, 5.5}
	yaw := math.Float32frombits(0xb6a5cfad)
	if scenario.standWest {
		standUp = [3]float64{10.5, 132, 6.5}
		yaw = -90
	}
	collectAnchorDeath(t, ctx, c, "first-stand-up", anchorNether, standUp, yaw, 0, false, raw)
	if !scenario.forced {
		charges--
	}
	state("used-record", liveRecord+" "+anchorState(charges)+" "+northSupport)
	checkSave("first-stand-up", record)
}

// North center Z=5.5 is inside, while its north AABB edge is about
// 5.2 and crosses minZ=5.25. West's whole footprint remains inside.
func checkAnchorTerrainBorder(t *testing.T, ctx context.Context, c *conformance.PlayClient) {
	t.Helper()
	const centerX, centerZ, diameter = 11.5, 17.25, 24.0
	for _, cmd := range []string{
		fmt.Sprintf("worldborder center %g %g", centerX, centerZ),
		fmt.Sprintf("worldborder set %g", diameter),
	} {
		if err := c.Command(cmd); err != nil {
			t.Fatal(err)
		}
	}
	ids := server.LatestVersion().IDs
	var centerCount, diameterCount int
	var receipts []conformance.Packet
	fenceCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := compactSaveFence(fenceCtx, c, "anchor-terrain-border-fence", func(p conformance.Packet) {
		r := protocol.NewPacketReader(p.Data)
		switch p.ID {
		case ids.PlaySetBorderCenter:
			centerCount++
			x, a := r.Double()
			z, b := r.Double()
			if x != centerX || z != centerZ || a != nil || b != nil || r.Remaining() != 0 {
				t.Fatalf("Nether Set Border Center body %x", p.Data)
			}
		case ids.PlaySetBorderSize:
			diameterCount++
			size, err := r.Double()
			if size != diameter || err != nil || r.Remaining() != 0 {
				t.Fatalf("Nether Set Border Size body %x", p.Data)
			}
		case ids.PlaySystemChatCB:
			receipts = append(receipts, p)
		}
	}); err != nil {
		t.Fatal(err)
	}
	movingBorderReply(t, receipts, "commands.worldborder.center.success")
	movingBorderReply(t, receipts, "commands.worldborder.set.immediate")
	if centerCount != 1 || diameterCount != 1 {
		t.Fatalf("Nether border packet counts center=%d size=%d", centerCount, diameterCount)
	}
	t.Logf("Nether border center=(%g,%g), diameter=%g, Z min=%g", centerX, centerZ, diameter, centerZ-diameter/2)
}

func collectAnchorDeath(t *testing.T, ctx context.Context, c *conformance.PlayClient, label, dim string, pos [3]float64, yaw, pitch float32, missing bool, raw savedWorldSpawn) {
	t.Helper()
	if err := c.Command("kill @s"); err != nil {
		t.Fatal(err)
	}
	deathCtx, stop := context.WithTimeout(ctx, 10*time.Second)
	death, err := c.WaitPacket(deathCtx, func(p conformance.Packet) bool { return p.ID == server.IDPlayCombatDeath })
	stop()
	if err != nil {
		t.Fatalf("%s Combat Death: %v", label, err)
	}
	if entity, err := protocol.NewPacketReader(death.Data).VarInt(); err != nil || entity != c.EntityID {
		t.Fatalf("%s death entity = %d, err=%v, want %d", label, entity, err, c.EntityID)
	}
	mixedSend(t, c, server.IDPlayClientStatusSB, []byte{0})
	var order []string
	var defaults []savedWorldSpawn
	collect := func(p conformance.Packet) {
		switch p.ID {
		case server.IDPlayAbilitiesCB:
			order = append(order, "Abilities")
		case server.IDPlayGameEvent:
			if len(p.Data) != 0 && p.Data[0] == 0 {
				if !bytes.Equal(p.Data, []byte{0, 0, 0, 0, 0}) {
					t.Fatalf("%s malformed missing-spawn event %x", label, p.Data)
				}
				order = append(order, "Missing Spawn")
			}
		case server.IDPlayRespawn:
			order = append(order, "Respawn")
			got := decodeRespawnBlackbox(t, label, p.Data)
			t.Logf("%s Respawn %+v", label, got)
			if got.dim != dim || got.mode != server.GameModeAdventure || !got.flat || !got.deathLoc || got.dataKept != 0 || got.cooldown != 0 {
				t.Errorf("%s Respawn %+v, want Adventure death in %s", label, got, dim)
			}
		case server.IDPlaySyncPos:
			order = append(order, "Sync Position")
			checkAnchorSync(t, label, p.Data, pos, yaw, pitch)
		case server.IDPlayDefaultSpawn:
			order = append(order, "Default Spawn")
			defaults = append(defaults, decodeEffectiveSpawnPacket(t, p))
		}
		if checkAnchorSound(t, p, "block.respawn_anchor.deplete", [3]float64{11, 132, 6}) {
			order = append(order, "Deplete Sound")
		}
	}
	deathCtx, stop = context.WithTimeout(ctx, 10*time.Second)
	defer stop()
	if _, err := c.WaitPacket(deathCtx, func(p conformance.Packet) bool {
		collect(p)
		if p.ID != server.IDPlaySetHealth {
			return false
		}
		hp, err := protocol.NewPacketReader(p.Data).Float()
		return err == nil && hp == 20
	}); err != nil {
		t.Fatalf("%s health restored: %v", label, err)
	}
	mixedSend(t, c, server.IDPlayPlayerLoadedSB, nil)
	token := "anchor-death-arrival-" + label
	if err := c.Command(fmt.Sprintf(`execute if dimension %s if entity @s[x=%g,y=%g,z=%g,distance=..0.01] if data entity @s {Health:20.0f} run tellraw @s "%s"`, dim, pos[0], pos[1], pos[2], token)); err != nil {
		t.Fatal(err)
	}
	var live bool
	if err := compactSaveFence(deathCtx, c, token+"-fence", func(p conformance.Packet) {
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
	if !missing {
		want = append(want, "Deplete Sound")
	}
	if !slices.Equal(order, want) || !slices.Equal(defaults, []savedWorldSpawn{raw, raw}) || !live {
		t.Errorf("%s order=%v defaults=%+v live=%t, want %v and two unchanged defaults", label, order, defaults, live, want)
	}
	t.Logf("%s arrival order=%v defaults=%+v live=%t", label, order, defaults, live)
}

func checkAnchorSync(t *testing.T, phase string, data []byte, pos [3]float64, yaw, pitch float32) {
	t.Helper()
	r := protocol.NewPacketReader(data)
	if _, err := r.VarInt(); err != nil {
		t.Fatal(err)
	}
	var got [6]float64
	for i := range got {
		v, err := r.Double()
		if err != nil {
			t.Fatal(err)
		}
		got[i] = v
	}
	y, a := r.Float()
	p, b := r.Float()
	flags, cc := r.Int()
	t.Logf("%s Sync Position xyz/velocity=%v yaw=%g (%08x) pitch=%g flags=%d", phase, got, y, math.Float32bits(y), p, flags)
	if got != [6]float64{pos[0], pos[1], pos[2]} || y != yaw || p != pitch || flags != 0 || a != nil || b != nil || cc != nil || r.Remaining() != 0 {
		t.Errorf("%s Sync Position=%v yaw=%g pitch=%g flags=%d, want %v yaw=%g pitch=%g absolute", phase, got, y, p, flags, pos, yaw, pitch)
	}
}

func checkAnchorSound(t *testing.T, p conformance.Packet, name string, pos [3]float64) bool {
	t.Helper()
	if p.ID != 0x75 { // clientbound Sound
		return false
	}
	id, registered := server.SoundEventID(name)
	r := protocol.NewPacketReader(p.Data)
	sound, err := r.VarInt()
	if !registered || err != nil || sound != id+1 {
		return false
	}
	const blocks = 4
	source, sourceErr := r.VarInt()
	var fixed [3]int32
	for i := range fixed {
		v, err := r.Int()
		if err != nil {
			t.Errorf("%s sound coordinate %d: %v", name, i, err)
			return true
		}
		fixed[i] = v
	}
	volume, volumeErr := r.Float()
	pitch, pitchErr := r.Float()
	_, seedErr := r.Long()
	want := [3]int32{int32(pos[0] * 8), int32(pos[1] * 8), int32(pos[2] * 8)}
	if sourceErr != nil || volumeErr != nil || pitchErr != nil || seedErr != nil || r.Remaining() != 0 || source != blocks || fixed != want || volume != 1 || pitch != 1 {
		t.Errorf("%s sound body %x, want BLOCKS at %v with volume and pitch 1 and a complete seed", name, p.Data, pos)
	}
	t.Logf("%s registered sound source=%d fixed position=%v volume=%g pitch=%g", name, source, fixed, volume, pitch)
	return true
}
