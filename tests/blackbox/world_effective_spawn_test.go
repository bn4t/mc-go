//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"net"
	"path/filepath"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	publicserver "mc-go/server"
)

const effectiveDriverName, effectiveSpyName = "EffSpawnDriver", "EffSpawnSpy"

func decodeEffectiveSpawnPacket(t *testing.T, p conformance.Packet) savedWorldSpawn {
	t.Helper()
	r := protocol.NewPacketReader(p.Data)
	dim, dimErr := r.String()
	x, y, z, posErr := r.Position()
	yaw, yawErr := r.Float()
	pitch, pitchErr := r.Float()
	if dimErr != nil || posErr != nil || yawErr != nil || pitchErr != nil || r.Remaining() != 0 {
		t.Fatalf("invalid Default Spawn packet %x", p.Data)
	}
	return savedWorldSpawn{dimension: dim, pos: [3]int32{x, y, z}, yaw: yaw, pitch: pitch}
}

func effectiveSpawnJoin(t *testing.T, ctx context.Context, addr, name string, diameter float64, raw, effective savedWorldSpawn) {
	t.Helper()
	client := compactSaveOpen(t, ctx, addr, 776, name)
	defer client.Close()
	if got := readBorderLerpJoin(t, client); got != (borderLerpState{diameter, diameter, 0}) {
		t.Fatalf("%s join border = %+v, want static diameter %g", name, got, diameter)
	}
	var notice, physical bool
	for _, p := range client.InitialPackets() {
		switch p.ID {
		case server.IDPlayDefaultSpawn:
			got := decodeEffectiveSpawnPacket(t, p)
			t.Logf("%s Default Spawn = %+v", name, got)
			if got != effective {
				t.Errorf("%s Default Spawn = %+v, want %+v", name, got, effective)
			}
			notice = true
		case server.IDPlaySyncPos:
			if physical {
				continue
			}
			r := protocol.NewPacketReader(p.Data)
			if _, err := r.VarInt(); err != nil {
				t.Fatal(err)
			}
			var pos [3]float64
			for axis := range pos {
				v, err := r.Double()
				if err != nil {
					t.Fatal(err)
				}
				pos[axis] = v
			}
			if _, err := r.Read(24); err != nil { // velocity
				t.Fatal(err)
			}
			yaw, yawErr := r.Float()
			pitch, pitchErr := r.Float()
			flags, flagsErr := r.Int()
			if yawErr != nil || pitchErr != nil || flagsErr != nil || flags != 0 || r.Remaining() != 0 {
				t.Fatalf("invalid absolute initial position %x", p.Data)
			}
			t.Logf("%s physical initial position %v, yaw=%g pitch=%g", name, pos, yaw, pitch)
			want := [3]float64{float64(raw.pos[0]) + 0.5, float64(raw.pos[1]), float64(raw.pos[2]) + 0.5}
			if pos != want || yaw != raw.yaw || pitch != raw.pitch {
				t.Errorf("%s physical join = %v (%g,%g), want raw position %v (%g,%g)", name, pos, yaw, pitch, want, raw.yaw, raw.pitch)
			}
			physical = true
		}
	}
	if !notice || !physical {
		t.Fatalf("%s join had Default Spawn=%t and Sync Position=%t", name, notice, physical)
	}
}

const effectiveSpawnFrameObjective = "EffSpawnFrame"

func waitEffectiveSpawnFrames(t *testing.T, d *movingBorderDriver, stage string) {
	t.Helper()
	var initial int32
	haveInitial := false
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		for _, p := range d.command("scoreboard players get @s " + effectiveSpawnFrameObjective) {
			if p.ID != server.IDPlaySystemChatCB {
				continue
			}
			key, args, ok := componentArgs(fmt.Sprintf("%#x:%s", p.ID, p.Data))
			if !ok || key != "commands.scoreboard.players.get.success" {
				continue
			}
			if len(args) < 2 {
				t.Fatalf("missing Play Time score in %#v", args)
			}
			wrapped, _ := args[1].(map[string]any)
			score, ok := wrapped[""].(int32)
			if len(wrapped) != 1 || !ok {
				t.Fatalf("invalid Play Time score %T(%v)", args[1], args[1])
			}
			if !haveInitial {
				initial, haveInitial = score, true
			} else if score >= initial+2 {
				t.Logf("%s Play Time %d→%d", stage, initial, score)
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("%s did not observe two completed player frames", stage)
}

type effectiveSpawnUpdates struct {
	spawns  []savedWorldSpawn
	sizes   []float64
	centers [][2]float64
}

func runEffectiveSpawnMeasurement(t *testing.T, addr, worldDir string, save func() error, frozen bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	client := compactSaveOpen(t, ctx, addr, 776, effectiveDriverName)
	defer client.Close()
	spy := compactSaveOpen(t, ctx, addr, 776, effectiveSpyName)
	defer spy.Close()
	d := movingBorderDriver{t: t, ctx: ctx, client: client}
	command := func(cmd, reply string) {
		t.Helper()
		movingBorderReply(t, d.command(cmd), reply)
	}
	observe := func(token string) effectiveSpawnUpdates {
		t.Helper()
		readCtx, done := context.WithTimeout(ctx, 10*time.Second)
		defer done()
		var observed effectiveSpawnUpdates
		if err := compactSaveFence(readCtx, spy, token, func(p conformance.Packet) {
			switch p.ID {
			case server.IDPlayDefaultSpawn:
				observed.spawns = append(observed.spawns, decodeEffectiveSpawnPacket(t, p))
			case borderSizePacketID:
				r := protocol.NewPacketReader(p.Data)
				size, err := r.Double()
				if err != nil || r.Remaining() != 0 {
					t.Fatalf("invalid Border Size packet %x", p.Data)
				}
				observed.sizes = append(observed.sizes, size)
			case server.LatestVersion().IDs.PlaySetBorderCenter:
				r := protocol.NewPacketReader(p.Data)
				x, xErr := r.Double()
				z, zErr := r.Double()
				if xErr != nil || zErr != nil || r.Remaining() != 0 {
					t.Fatalf("invalid Border Center packet %x", p.Data)
				}
				observed.centers = append(observed.centers, [2]float64{x, z})
			}
		}); err != nil {
			t.Fatal(err)
		}
		return observed
	}
	flush := func() {
		t.Helper()
		if save == nil {
			command("save-all flush", "commands.save.success")
		} else if err := save(); err != nil {
			t.Fatal(err)
		}
	}
	command("tick freeze", "commands.tick.status.frozen")
	age := d.age()
	if !frozen {
		flush()
		want := savedWorldSpawn{dimension: "minecraft:overworld", pos: [3]int32{0, -60, 0}}
		checkSavedWorldSpawn(t, worldDir, want)
		var received bool
		for _, p := range client.InitialPackets() {
			if p.ID == server.IDPlayDefaultSpawn {
				initial := decodeEffectiveSpawnPacket(t, p)
				t.Logf("initial Default Spawn at age %d: %+v", age, initial)
				if initial != want {
					t.Errorf("initial Default Spawn = %+v, want %+v", initial, want)
				}
				received = true
				break
			}
		}
		if !received {
			t.Fatal("initial Default Spawn missing before edits")
		}
	}
	command("setblock -5 -49 -8 minecraft:stone", "commands.setblock.success")
	const terrainToken = "effective-spawn-terrain"
	condition := "execute if entity @s[gamemode=adventure] if block -5 -49 -8 minecraft:stone if block -5 -48 -8 minecraft:air if block 20 -61 19 minecraft:grass_block if block 20 -60 19 minecraft:air"
	if frozen {
		command("scoreboard objectives add "+effectiveSpawnFrameObjective+" minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
		command("setblock 3 -43 -4 minecraft:stone", "commands.setblock.success")
		condition += " if block 3 -43 -4 minecraft:stone if block 3 -42 -4 minecraft:air"
	}
	var terrainReady bool
	for _, p := range d.command(condition + ` run tellraw @s "` + terrainToken + `"`) {
		terrainReady = terrainReady || compactSaveLiteralToken(p, terrainToken)
	}
	if !terrainReady {
		t.Fatal("Adventure and floor predicates were not confirmed")
	}
	command("worldborder center -4.25 -7.75", "commands.worldborder.center.success")
	command("worldborder set 24", "commands.worldborder.set.immediate")
	d.expectAge(age)
	observe("effective-spawn-observer-ready")
	// The raw column lies outside this static border but has dry footing.
	raw := savedWorldSpawn{dimension: "minecraft:overworld", pos: [3]int32{20, -60, 19}, yaw: -37.5, pitch: 12.25}
	adjusted := raw
	adjusted.pos = [3]int32{-5, -48, -8}
	command(raw.command(), "commands.setworldspawn.success")
	observed := observe("effective-spawn-live-set")
	t.Logf("live /setworldspawn at age %d observer=%+v", age, observed)
	if len(observed.spawns) != 1 || observed.spawns[0] != raw || len(observed.sizes) != 0 || len(observed.centers) != 0 {
		t.Errorf("live /setworldspawn observer=%+v, want exactly raw Default Spawn %+v", observed, raw)
	}
	effectiveSpawnJoin(t, ctx, addr, "EffSpawnOut", 24, raw, adjusted)
	d.expectAge(age)

	if frozen {
		command("worldborder center 3.75 -3.25", "commands.worldborder.center.success")
		waitEffectiveSpawnFrames(t, &d, "border recenter")
		d.expectAge(age)
		observed := observe("effective-spawn-recenter")
		t.Logf("border recenter at age %d observer=%+v", age, observed)
		if len(observed.spawns) != 0 || len(observed.sizes) != 0 || len(observed.centers) != 1 || observed.centers[0] != ([2]float64{3.75, -3.25}) {
			t.Errorf("recenter observer=%+v, want only Border Center (3.75,-3.25)", observed)
		}
		adjusted.pos = [3]int32{3, -42, -4}
		effectiveSpawnJoin(t, ctx, addr, "EffSpawnMoved", 24, raw, adjusted)
		d.expectAge(age)
	}

	resize := func(stage, name string, diameter float64, want savedWorldSpawn) {
		t.Helper()
		command(fmt.Sprintf("worldborder set %g", diameter), "commands.worldborder.set.immediate")
		if frozen {
			waitEffectiveSpawnFrames(t, &d, stage)
			d.expectAge(age)
		} else {
			d.step(age, 1)
			age++
		}
		observed := observe("effective-spawn-" + stage)
		t.Logf("border %s at age %d observer=%+v", stage, age, observed)
		if len(observed.spawns) != 0 || len(observed.sizes) != 1 || observed.sizes[0] != diameter || len(observed.centers) != 0 {
			t.Errorf("%s observer=%+v, want only Border Size %g", stage, observed, diameter)
		}
		effectiveSpawnJoin(t, ctx, addr, name, diameter, raw, want)
		d.expectAge(age)
	}
	resize("grow", "EffSpawnIn", 64, raw)
	resize("shrink", "EffSpawnAgain", 24, adjusted)
	flush()
	checkSavedWorldSpawn(t, worldDir, raw)
	t.Logf("flushed level.dat raw Data.spawn = %+v", raw)
	d.expectAge(age)
}

func TestWorldEffectiveDefaultSpawnParity(t *testing.T) {
	withEffectiveSpawnServers(t, func(t *testing.T, addr, worldDir string, save func() error) {
		runEffectiveSpawnMeasurement(t, addr, worldDir, save, false)
	})
}

func TestWorldEffectiveDefaultSpawnFrozenParity(t *testing.T) {
	withEffectiveSpawnServers(t, func(t *testing.T, addr, worldDir string, save func() error) {
		runEffectiveSpawnMeasurement(t, addr, worldDir, save, true)
	})
}

func withEffectiveSpawnServers(t *testing.T, run func(t *testing.T, addr, worldDir string, save func() error)) {
	t.Helper()
	t.Run("vanilla", func(t *testing.T) {
		jar := blackboxJar(t)
		port, ok := freePort()
		if !ok {
			t.Skip("loopback unavailable")
		}
		dir := t.TempDir()
		addr, stop := startVanillaInDir(t, jar, port, map[string]string{
			"gamemode": "adventure", "view-distance": "2", "simulation-distance": "2",
		}, map[string]string{"ops.json": opsJSONFor(effectiveDriverName, effectiveSpyName)}, dir)
		defer stop()
		run(t, addr, filepath.Join(dir, "world"), nil)
	})
	t.Run("mc-go", func(t *testing.T) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Skipf("loopback unavailable: %v", err)
		}
		addr := ln.Addr().String()
		s := publicserver.New(addr)
		s.WorldDir = filepath.Join(t.TempDir(), "world")
		s.GameMode = server.GameModeAdventure
		s.ViewDistance, s.SimulationDistance = 2, 2
		t.Cleanup(func() { _ = ln.Close(); s.Stop() })
		if err := s.InitPlugins(); err != nil {
			t.Fatal(err)
		}
		go func() { _ = s.Serve(ln) }()
		run(t, addr, s.WorldDir, s.SaveWorld)
	})
}
