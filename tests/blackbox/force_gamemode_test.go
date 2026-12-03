//go:build blackbox

package blackbox

import (
	"bytes"
	"compress/gzip"
	"context"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

const (
	forceGameModeActor   = "ModeRestore"
	forceGameModeFresh   = "ModeFresh"
	forceGameModeDefault = server.GameModeSurvival
)

type forceGameModePair struct {
	current, previous int32
}

type forceGameModeJoin struct {
	modes     forceGameModePair
	abilities [9]byte
	tabMode   int32
}

type forceGameModeFile struct {
	modes  forceGameModePair
	flying int8
}

type forceGameModeBoot struct {
	restoredJoin, freshJoin forceGameModeJoin
	restoredFile            forceGameModeFile
	freshFileMode           int32
}

func TestJavaForceGameModeParity(t *testing.T) {
	if os.Getenv(targetProp) != "" {
		t.Skip("force-gamemode comparison requires local servers and saved worlds")
	}
	jar := blackboxJar(t)
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute)
	defer cancel()
	seed := t.TempDir()
	addr, stop := startForceGameModeWorld(t, jar, seed, false)
	actor := compactSaveOpen(t, ctx, addr, 776, forceGameModeActor)
	first := observeForceGameModeJoin(t, ctx, actor, forceGameModeActor)
	if first.modes != (forceGameModePair{forceGameModeDefault, -1}) {
		t.Fatalf("official seed first Join modes = %+v", first.modes)
	}
	driver := movingBorderDriver{t: t, ctx: ctx, client: actor}
	for _, mode := range []string{"adventure", "spectator"} {
		movingBorderReply(t, driver.command("gamemode "+mode), "commands.gamemode.success.self")
	}
	movingBorderReply(t, driver.command("save-all flush"), "commands.save.success")
	stop()
	seedWorld := filepath.Join(seed, "world")
	saved := readForceGameModeFile(t, seedWorld, forceGameModeActor)
	if want := (forceGameModeFile{forceGameModePair{server.GameModeSpectator, server.GameModeAdventure}, 1}); saved != want {
		t.Fatalf("official source save = %+v, want %+v", saved, want)
	}

	for _, force := range []bool{false, true} {
		t.Run("force="+strconv.FormatBool(force), func(t *testing.T) {
			var native forceGameModeBoot
			if !t.Run("vanilla", func(t *testing.T) {
				native = observeForceGameModeBoot(t, ctx, jar, seedWorld, force)
				want := saved
				if force {
					want.modes.current = forceGameModeDefault
					want.flying = 0
				}
				if native.restoredJoin.modes != want.modes || native.restoredFile != want {
					t.Fatalf("official restored modes = Join %+v / saved %+v, want saved %+v",
						native.restoredJoin.modes, native.restoredFile, want)
				}
				if fresh := (forceGameModePair{forceGameModeDefault, -1}); native.freshJoin.modes != fresh || native.freshFileMode != fresh.current {
					t.Fatalf("official fresh modes = Join %+v / saved current %d, want Join %+v / saved current %d",
						native.freshJoin.modes, native.freshFileMode, fresh, fresh.current)
				}
			}) {
				return
			}
			t.Run("mc-go", func(t *testing.T) {
				got := observeForceGameModeBoot(t, ctx, "", seedWorld, force)
				if got.restoredJoin != native.restoredJoin {
					t.Errorf("restored Join = %+v, official %+v", got.restoredJoin, native.restoredJoin)
				}
				if got.freshJoin != native.freshJoin {
					t.Errorf("fresh Join = %+v, official %+v", got.freshJoin, native.freshJoin)
				}
				if got.restoredFile != native.restoredFile || got.freshFileMode != native.freshFileMode {
					t.Errorf("saved modes restored/fresh = %+v/%d, official %+v/%d",
						got.restoredFile, got.freshFileMode, native.restoredFile, native.freshFileMode)
				}
			})
		})
	}
	t.Run("legacy-sentinel", func(t *testing.T) { checkLegacyPreviousMode(t, ctx, seedWorld) })
}

func checkLegacyPreviousMode(t *testing.T, ctx context.Context, seedWorld string) {
	t.Helper()
	dir := t.TempDir()
	world := filepath.Join(dir, "world")
	// Keep the native record's UUID and distinct Spectator current mode.
	// Only project the previous-mode sentinel written by older Go saves.
	root := readPlayerSaveNBT(t, seedWorld, forceGameModeActor)
	root["previousPlayerGameType"] = int32(-1)
	players := filepath.Join(world, "players", "data")
	if err := os.MkdirAll(players, 0o700); err != nil {
		t.Fatal(err)
	}
	var raw bytes.Buffer
	zw := gzip.NewWriter(&raw)
	if err := nbt.WriteNamed(zw, "", root); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	id := server.DashUUID(server.OfflineUUID(forceGameModeActor))
	if err := os.WriteFile(filepath.Join(players, id+".dat"), raw.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	seed := readPlayerSaveNBT(t, world, forceGameModeActor)
	if seed["previousPlayerGameType"] != int32(-1) {
		t.Fatalf("old-save sentinel field = %#v, want TAG_Int -1", seed["previousPlayerGameType"])
	}
	addr, stop := startForceGameModeWorld(t, "", dir, false)
	defer stop()
	actor := compactSaveOpen(t, ctx, addr, 776, forceGameModeActor)
	defer actor.Close()
	join := observeForceGameModeJoin(t, ctx, actor, forceGameModeActor)
	if want := (forceGameModePair{server.GameModeSpectator, -1}); join.modes != want {
		t.Fatalf("legacy-sentinel Join modes = %+v, want %+v", join.modes, want)
	}
	driver := movingBorderDriver{t: t, ctx: ctx, client: actor}
	movingBorderReply(t, driver.command("save-all flush"), "commands.save.success")
	resaved := readPlayerSaveNBT(t, world, forceGameModeActor)
	if got := resaved["playerGameType"]; got != int32(server.GameModeSpectator) {
		t.Errorf("legacy-sentinel saved playerGameType = %v (%T), want Spectator TAG_Int", got, got)
	}
	checkAbsentSavedPreviousMode(t, "legacy-sentinel resave", resaved)
}

func checkAbsentSavedPreviousMode(t *testing.T, label string, root map[string]any) {
	t.Helper()
	if previous, present := root["previousPlayerGameType"]; present {
		t.Errorf("%s previousPlayerGameType = %v (%T), want absent", label, previous, previous)
	}
}

func observeForceGameModeBoot(t *testing.T, ctx context.Context, jar, seed string, force bool) forceGameModeBoot {
	t.Helper()
	dir := t.TempDir()
	world := filepath.Join(dir, "world")
	copyVerifiedNormalColdWorld(t, seed, world, "force-gamemode seed")
	addr, stop := startForceGameModeWorld(t, jar, dir, force)
	restored := compactSaveOpen(t, ctx, addr, 776, forceGameModeActor)
	restoredJoin := observeForceGameModeJoin(t, ctx, restored, forceGameModeActor)
	fresh := compactSaveOpen(t, ctx, addr, 776, forceGameModeFresh)
	freshJoin := observeForceGameModeJoin(t, ctx, fresh, forceGameModeFresh)
	driver := movingBorderDriver{t: t, ctx: ctx, client: restored}
	movingBorderReply(t, driver.command("save-all flush"), "commands.save.success")
	stop()
	freshNBT := readPlayerSaveNBT(t, world, forceGameModeFresh)
	checkAbsentSavedPreviousMode(t, forceGameModeFresh+" fresh save", freshNBT)
	freshMode, ok := freshNBT["playerGameType"].(int32)
	if !ok {
		t.Fatalf("%s playerGameType = %T, want TAG_Int", forceGameModeFresh, freshNBT["playerGameType"])
	}
	t.Logf("%s saved playerGameType=(TAG_Int)%d", forceGameModeFresh, freshMode)
	return forceGameModeBoot{
		restoredJoin:  restoredJoin,
		freshJoin:     freshJoin,
		restoredFile:  readForceGameModeFile(t, world, forceGameModeActor),
		freshFileMode: freshMode,
	}
}

func startForceGameModeWorld(t *testing.T, jar, dir string, force bool) (string, func()) {
	t.Helper()
	port, ok := freePort()
	if !ok {
		t.Fatal("loopback bind unavailable")
	}
	writeVanillaServerDir(t, dir, port, map[string]string{
		"gamemode": "survival", "force-gamemode": strconv.FormatBool(force),
		"view-distance": "2", "simulation-distance": "2",
	}, map[string]string{"ops.json": opsJSONFor(forceGameModeActor)})
	if jar != "" {
		addr, say, wait := vanillaConsoleExisting(t, jar, port, dir)
		return addr, func() {
			say("stop")
			if code := wait(); code != 0 {
				t.Fatalf("official server exit = %d:\n%s", code, vanillaLogTailText(dir))
			}
		}
	}
	addr := startMcGoCfg(t, port, func(s *server.Server) {
		properties, err := server.LoadServerProperties(filepath.Join(dir, "server.properties"))
		if err != nil {
			t.Fatal(err)
		}
		if err := s.ApplyProperties(properties, dir, map[string]bool{"server-port": true}); err != nil {
			t.Fatal(err)
		}
		s.ServerDir, s.OpsRequired = dir, true
		if err := s.LoadAdminFiles(); err != nil {
			t.Fatal(err)
		}
	})
	return addr, func() {}
}

func observeForceGameModeJoin(t *testing.T, ctx context.Context, c *conformance.PlayClient, name string) forceGameModeJoin {
	t.Helper()
	var result forceGameModeJoin
	var joins, abilityPackets, tabRows int
	observe := func(packet conformance.Packet) {
		switch packet.ID {
		case server.IDPlayJoinGame:
			result.modes.current, result.modes.previous = readJoinGameModes(t, protocol.Packet{ID: packet.ID, Data: packet.Data})
			joins++
		case server.IDPlayAbilitiesCB:
			if len(packet.Data) != len(result.abilities) {
				t.Fatalf("%s Player Abilities body = %x", name, packet.Data)
			}
			copy(result.abilities[:], packet.Data)
			abilityPackets++
		case server.IDPlayPlayerInfoUpdate:
			for _, row := range fullTabListRows(t, protocol.Packet{ID: packet.ID, Data: packet.Data}) {
				if row.uuid == offlineUUIDBlackbox(name) {
					if row.name != name {
						t.Fatalf("%s Player Info row has name %q", name, row.name)
					}
					result.tabMode = row.mode
					tabRows++
				}
			}
		}
	}
	for _, packet := range c.InitialPackets() {
		observe(packet)
	}
	var ping protocol.Buffer
	ping.Long(2630101)
	if err := c.SendPacket(server.IDPlayPingRequestSB, ping.Bytes()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	pong, err := c.WaitPacket(ctx, func(packet conformance.Packet) bool {
		observe(packet)
		return packet.ID == server.IDPlayPongResponseCB
	})
	if err != nil || !bytes.Equal(pong.Data, ping.Bytes()) {
		t.Fatalf("%s Play Pong body = %x, %v, want %x", name, pong.Data, err, ping.Bytes())
	}
	if joins != 1 || abilityPackets != 1 || tabRows != 1 {
		t.Fatalf("%s initial counts Join=%d Abilities=%d own Player Info=%d", name, joins, abilityPackets, tabRows)
	}
	if result.tabMode != result.modes.current {
		t.Errorf("%s current Join Game mode %d differs from Player Info mode %d", name, result.modes.current, result.tabMode)
	}
	t.Logf("%s Join=%+v Player Abilities=%x Player Info=%d", name, result.modes, result.abilities, result.tabMode)
	return result
}

func readForceGameModeFile(t *testing.T, dir, name string) forceGameModeFile {
	t.Helper()
	root := readPlayerSaveNBT(t, dir, name)
	current, currentOK := root["playerGameType"].(int32)
	previous, prevOK := root["previousPlayerGameType"].(int32)
	if !currentOK || !prevOK {
		t.Fatalf("%s saved modes = %T/%T, want both TAG_Int", name, root["playerGameType"], root["previousPlayerGameType"])
	}
	abilities, _ := root["abilities"].(map[string]any)
	flying, ok := abilities["flying"].(int8)
	if !ok || (flying != 0 && flying != 1) {
		t.Fatalf("%s saved abilities.flying = %#v, want a boolean TAG_Byte", name, abilities["flying"])
	}
	t.Logf("%s saved playerGameType=(TAG_Int)%d previousPlayerGameType=(TAG_Int)%d abilities.flying=(TAG_Byte)%d",
		name, current, previous, flying)
	return forceGameModeFile{forceGameModePair{current, previous}, flying}
}
