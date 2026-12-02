//go:build blackbox

package blackbox

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func checkLastDeathLocation(t *testing.T, packet conformance.Packet, want *[3]int32) {
	t.Helper()
	r := protocol.NewPacketReader(packet.Data)
	skip := func(n int) {
		t.Helper()
		if _, err := r.Read(n); err != nil {
			t.Fatal(err)
		}
	}
	integer := func() int32 {
		t.Helper()
		n, err := r.VarInt()
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	str := func() string {
		t.Helper()
		s, err := r.String()
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	if packet.ID == server.IDPlayJoinGame {
		skip(5) // entity ID and hardcore
		n := integer()
		if n <= 0 || n > 64 {
			t.Fatalf("dimension count = %d", n)
		}
		for range n {
			str()
		}
		for range 3 {
			integer() // max players, view and simulation distances
		}
		skip(3) // reduced debug, respawn screen and limited crafting
	}
	integer() // dimension type
	str()     // current dimension
	skip(12)  // seed, game modes, debug and flat flags
	present, err := r.Read(1)
	if err != nil || present[0] > 1 {
		t.Fatalf("packet %#x death location presence = %x, error %v", packet.ID, present, err)
	}
	if (present[0] == 1) != (want != nil) {
		t.Errorf("packet %#x death location presence = %t, want %t", packet.ID, present[0] == 1, want != nil)
		return
	}
	if want != nil {
		dim := str()
		x, y, z, err := r.Position()
		if dim != "minecraft:overworld" || [3]int32{x, y, z} != *want || err != nil {
			t.Errorf("packet %#x death location = %q (%d, %d, %d), error %v, want overworld %v", packet.ID, dim, x, y, z, err, *want)
		}
	}
	integer() // portal cooldown
	integer() // sea level
	if packet.ID == server.IDPlayJoinGame {
		skip(2) // 776 online mode and secure chat flags
	} else {
		skip(1) // respawn data-kept mask
	}
	if r.Remaining() != 0 {
		t.Errorf("packet %#x has %d trailing bytes", packet.ID, r.Remaining())
	}
}

func checkJoinLastDeathLocation(t *testing.T, client *conformance.PlayClient, want *[3]int32) {
	t.Helper()
	for _, p := range client.InitialPackets() {
		if p.ID == server.IDPlayJoinGame {
			checkLastDeathLocation(t, p, want)
			return
		}
	}
	t.Fatal("Join Game packet missing")
}

func recordTestDeathLocation(t *testing.T, client *conformance.PlayClient, position [3]float64, want [3]int32, trigger func()) {
	mixedBarrier(t, client, "gamemode survival @s")
	teleportToZeroHeight(t, client, position)
	mixedSend(t, client, server.IDPlayPlayerLoadedSB, nil)
	mixedBarrier(t, client, "tellraw @s \"ready for death fixture\"")
	trigger()
	mixedWait(t, client, func(p conformance.Packet) bool {
		if p.ID == server.IDPlayCombatDeath {
			return true
		}
		if p.ID != server.IDPlaySetHealth {
			return false
		}
		health, err := protocol.NewPacketReader(p.Data).Float()
		return err == nil && health == 0
	})
	mixedSend(t, client, server.IDPlayClientStatusSB, []byte{0})
	packet := mixedWait(t, client, func(p conformance.Packet) bool { return p.ID == server.IDPlayRespawn })
	checkLastDeathLocation(t, packet, &want)
}

func TestPlayerLastDeathNativeSaveParity(t *testing.T) {
	jar := blackboxJar(t)
	port, ok := freePort()
	if !ok {
		t.Skip("loopback binds blocked in this environment")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	const actor = "DeathLocation"
	ops := map[string]string{"ops.json": opsJSONFor(actor)}
	fromVanilla, fromMcGo := [3]int32{-17, 0, -1}, [3]int32{22, 0, -34}
	checkSave := func(t *testing.T, world string, pos [3]int32) {
		t.Helper()
		want := map[string]any{"dimension": "minecraft:overworld", "pos": pos[:]}
		if got := readPlayerSaveNBT(t, world, actor)["LastDeathLocation"]; !reflect.DeepEqual(got, want) {
			t.Errorf("LastDeathLocation = %#v, want %#v", got, want)
		}
	}
	vanillaDir := t.TempDir()
	addr, say, wait := vanillaConsole(t, jar, port, nil, ops, vanillaDir)
	t.Cleanup(func() {
		if t.Failed() {
			log, err := os.ReadFile(filepath.Join(vanillaDir, "vanilla.log"))
			if err != nil {
				t.Log(err)
			}
			for line := range strings.SplitSeq(string(log), "\n") {
				if strings.Contains(line, actor) {
					t.Log(line)
				}
			}
		}
	})
	client := compactSaveOpen(t, ctx, addr, 776, actor)
	checkJoinLastDeathLocation(t, client, nil)
	recordTestDeathLocation(t, client, [3]float64{-16.5, 0, -0.5}, fromVanilla, func() { say("kill " + actor) })
	_ = client.Close()
	say("save-all flush")
	say("stop")
	if code := wait(); code != 0 {
		t.Fatalf("vanilla setup exited %d:\n%s", code, vanillaLogTailText(vanillaDir))
	}
	vanillaWorld := filepath.Join(vanillaDir, "world")
	t.Run("vanilla source", func(t *testing.T) { checkSave(t, vanillaWorld, fromVanilla) })

	mcgoWorld := filepath.Join(t.TempDir(), "world")
	cpWorld(t, vanillaWorld, mcgoWorld)
	s, addr, stop := nativeSavePublicServer(t, mcgoWorld)
	client = compactSaveOpen(t, ctx, addr, 776, actor)
	if err := s.SaveWorld(); err != nil {
		t.Fatal(err)
	}
	t.Run("mc-go restores", func(t *testing.T) {
		checkJoinLastDeathLocation(t, client, &fromVanilla)
		checkSave(t, mcgoWorld, fromVanilla)
	})

	recordTestDeathLocation(t, client, [3]float64{22.75, 0, -33.5}, fromMcGo, func() {
		if err := client.Command("kill @s"); err != nil {
			t.Fatal(err)
		}
	})
	if err := s.SaveWorld(); err != nil {
		t.Fatal(err)
	}
	readbackDir := t.TempDir()
	readbackWorld := filepath.Join(readbackDir, "world")
	cpWorld(t, mcgoWorld, readbackWorld)
	_ = client.Close()
	stop()
	t.Run("mc-go writes", func(t *testing.T) { checkSave(t, readbackWorld, fromMcGo) })

	t.Run("vanilla restores", func(t *testing.T) {
		port, ok := freePort()
		if !ok {
			t.Fatal("no loopback port for vanilla readback")
		}
		addr, say, wait := vanillaConsole(t, jar, port, nil, ops, readbackDir)
		client := compactSaveOpen(t, ctx, addr, 776, actor)
		checkJoinLastDeathLocation(t, client, &fromMcGo)
		_ = client.Close()
		say("save-all flush")
		say("stop")
		if code := wait(); code != 0 {
			t.Fatalf("vanilla readback exited %d:\n%s", code, vanillaLogTailText(readbackDir))
		}
		checkSave(t, readbackWorld, fromMcGo)
	})
}
