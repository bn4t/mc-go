//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/server"
)

const (
	consoleSpawnOverworld = "minecraft:overworld"
	consoleSpawnNether    = "minecraft:the_nether"
	consoleSpawnOp        = "ConsoleSpawnOp"
	consoleSpawnNetherOp  = "ConsoleNetherOp"
)

func TestDedicatedConsoleSpawnParity(t *testing.T) {
	properties := map[string]string{
		"server-ip": "127.0.0.1", "gamemode": "adventure", "view-distance": "2", "simulation-distance": "2",
		"network-compression-threshold": "-1", "broadcast-console-to-ops": "true",
	}
	files := map[string]string{"ops.json": opsJSONFor(consoleSpawnOp, consoleSpawnNetherOp)}
	t.Run("vanilla", func(t *testing.T) {
		jar := blackboxJar(t)
		port, ok := freePort()
		if !ok {
			t.Skip("loopback unavailable")
		}
		dir := t.TempDir()
		addr, send, wait := vanillaConsole(t, jar, port, properties, files, dir)
		checkDedicatedConsoleSpawn(t, addr, dir, send, wait)
	})
	t.Run("mc-go", func(t *testing.T) {
		port, ok := freePort()
		if !ok {
			t.Skip("loopback unavailable")
		}
		dir := t.TempDir()
		writeVanillaServerDir(t, dir, port, properties, files)
		process := startDedicatedConsole(t, dir, port)
		checkDedicatedConsoleSpawn(t, process.addr, dir, func(line string) {
			if _, err := io.WriteString(process.input, line+"\n"); err != nil {
				t.Fatal(err)
			}
		}, process.wait)
	})
}

type consoleSpawnCell struct {
	dim string
	pos [3]int32
}

func checkDedicatedConsoleSpawn(t *testing.T, addr, dir string, send func(string), wait func() int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Second)
	defer cancel()
	operator := compactSaveOpen(t, ctx, addr, 776, consoleSpawnOp)
	defer operator.Close()
	d := movingBorderDriver{t: t, ctx: ctx, client: operator}
	command := func(line, reply string) {
		t.Helper()
		movingBorderReply(t, d.command(line), reply)
	}
	command("tick freeze", "commands.tick.status.frozen")
	command("setblock -5 -49 -8 minecraft:stone", "commands.setblock.success")
	requireAnchorHandoffState(&d, "console-projection-floor", "if block -5 -49 -8 minecraft:stone if block -5 -48 -8 minecraft:air if block 20 -61 19 minecraft:grass_block if block 20 -60 19 minecraft:air")
	command("worldborder center -4.25 -7.75", "commands.worldborder.center.success")
	command("worldborder set 24", "commands.worldborder.set.immediate")
	raw := savedWorldSpawn{dimension: consoleSpawnOverworld, pos: [3]int32{20, -60, 19}, yaw: 90, pitch: 30}
	command(raw.command(), "commands.setworldspawn.success")
	d.step(d.age(), 1)
	effective := raw
	effective.pos = [3]int32{-5, -48, -8}
	effectiveSpawnJoin(t, ctx, addr, "ConsoleSpawnJoin", 24, raw, effective)
	checkConsoleSpawnPlacement(&d, send, "projected-overworld", "emerald_block", []consoleSpawnCell{
		{consoleSpawnOverworld, [3]int32{-5, -46, -4}},  // Effective lower corner with zero rotation.
		{consoleSpawnOverworld, [3]int32{-4, -46, -3}},  // Effective centered origin.
		{consoleSpawnOverworld, [3]int32{20, -58, 23}},  // Stored lower corner.
		{consoleSpawnOverworld, [3]int32{21, -58, 24}},  // Stored centered origin.
		{consoleSpawnOverworld, [3]int32{-11, -49, -8}}, // Effective lower corner with stored rotation.
	})

	command("worldborder set 128", "commands.worldborder.set.immediate")
	netherOperator := compactSaveOpen(t, ctx, addr, 776, consoleSpawnNetherOp)
	defer netherOperator.Close()
	nether := movingBorderDriver{t: t, ctx: ctx, client: netherOperator}
	approachAnchorForHandoff(&nether, [3]float64{8.5, 132, 4.5}, [2]float32{0, 0})
	raw = savedWorldSpawn{dimension: consoleSpawnNether, pos: [3]int32{12, 200, -9}, yaw: 90, pitch: 30}
	command(raw.command(), "commands.setworldspawn.success")
	d.step(d.age(), 1)
	checkConsoleSpawnPlacement(&d, send, "nether-dimension", "diamond_block", []consoleSpawnCell{
		{consoleSpawnNether, [3]int32{12, 202, -5}},    // Nether lower corner with zero rotation.
		{consoleSpawnNether, [3]int32{13, 202, -4}},    // Nether centered origin.
		{consoleSpawnOverworld, [3]int32{12, 202, -5}}, // Overworld with the same lower corner.
		{consoleSpawnOverworld, [3]int32{13, 202, -4}}, // Overworld with the same centered origin.
		{consoleSpawnNether, [3]int32{6, 199, -9}},     // Nether lower corner with stored rotation.
	})

	send("stop")
	if code := wait(); code != 0 {
		t.Fatalf("console stop exited %d", code)
	}
	checkSavedWorldSpawn(t, filepath.Join(dir, "world"), raw)
}

func checkConsoleSpawnPlacement(d *movingBorderDriver, send func(string), label, block string, cells []consoleSpawnCell) {
	d.t.Helper()
	probe := func(cell consoleSpawnCell, token, state string) bool {
		pos := cell.pos
		line := fmt.Sprintf("execute in %s if block %d %d %d minecraft:%s run tellraw @s %q", cell.dim, pos[0], pos[1], pos[2], state, token)
		return slices.ContainsFunc(d.command(line), func(p conformance.Packet) bool { return compactSaveLiteralToken(p, token) })
	}
	for i, cell := range cells {
		if !probe(cell, fmt.Sprintf("console-%s-before-%d", label, i), "air") {
			d.t.Fatalf("%s precondition: %s %v is not air or its column is unavailable", label, cell.dim, cell.pos)
		}
	}
	send("setblock ^0.75 ^2.25 ^4.75 minecraft:" + block)
	var got [3]int32
	mixedWait(d.t, d.client, func(p conformance.Packet) bool {
		if p.ID != server.IDPlaySystemChatCB {
			return false
		}
		body, err := nbt.ReadUnnamed(bytes.NewReader(p.Data))
		if err != nil {
			d.t.Fatal(err)
		}
		root, _ := body.(map[string]any)
		args := nbtArgs(root)
		if root["translate"] != "chat.type.admin" || len(args) != 2 || componentPlain(unwrapComponentArgument(args[0])) != "Server" {
			return false
		}
		inner, _ := unwrapComponentArgument(args[1]).(map[string]any)
		coords := nbtArgs(inner)
		if inner["translate"] != "commands.setblock.success" || len(coords) != 3 {
			d.t.Fatalf("%s unexpected Server echo %#v", label, body)
		}
		for axis, coord := range coords {
			var ok bool
			if got[axis], ok = unwrapComponentArgument(coord).(int32); !ok {
				d.t.Fatalf("%s non-integer Server position coordinate %#v", label, coord)
			}
		}
		return true
	})
	d.t.Logf("%s Server setblock success %v", label, got)
	if got != cells[0].pos {
		d.t.Errorf("%s Server receipt %v, want %v", label, got, cells[0].pos)
	}
	for i, cell := range cells {
		state := "air"
		if i == 0 {
			state = block
		}
		if !probe(cell, fmt.Sprintf("console-%s-after-%d", label, i), state) {
			d.t.Errorf("%s absolute %s %v missing expected %s", label, cell.dim, cell.pos, state)
		} else {
			d.t.Logf("%s absolute %s %v = %s", label, cell.dim, cell.pos, state)
		}
	}
}
