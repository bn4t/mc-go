//go:build blackbox

package blackbox

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/server"
)

func TestRandomSequenceNativeSaveParity(t *testing.T) {
	const actor = "RandomNative"
	props := map[string]string{"view-distance": "2", "simulation-distance": "2", "level-seed": "1109"}
	ops := map[string]string{"ops.json": opsJSONFor(actor)}
	goWorld := filepath.Join(t.TempDir(), "world")
	targets := requireBlackboxFiles(t, props, ops, func(s *server.Server) {
		s.WorldDir = goWorld
		s.WorldSeed = 1109
		s.SetOpLevel(actor, 4)
	})
	defer targets.cleanup()
	toGo, toVanilla := filepath.Join(t.TempDir(), "world"), t.TempDir()
	for _, target := range []struct{ name, addr, world, copy string }{
		{"vanilla", targets.vanilla, filepath.Join(vanillaDirForDebug, "world"), toGo},
		{"mc-go", targets.mcgo, goWorld, filepath.Join(toVanilla, "world")},
	} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.addr, actor)
			defer peer.Close()
			checkRandomSequenceCommand(t, peer, "random reset * -17 false false", "commands.random.reset.all.success", int32(0))
			checkRandomDraw(t, peer, "test:alpha", -39)
			checkRandomDraw(t, peer, "test:beta", -39)
			checkRandomDraw(t, peer, "test:alpha", 53)
			checkRandomSequenceCommand(t, peer, "random reset test:beta 29 true true", "commands.random.reset.success", "test:beta")
			checkRandomDraw(t, peer, "test:beta", -5)
			checkRandomDraw(t, peer, "test:alpha", 49)
			checkRandomDraw(t, peer, "test:beta", 37)
			checkRandomSequenceCommand(t, peer, "random reset test:gamma", "commands.random.reset.success", "test:gamma")
			checkRandomDraw(t, peer, "test:gamma", -39)
			movingBorderReply(t, capturePlayCommand(t, peer, "save-all flush"), "commands.save.success")
			checkRandomSequenceSave(t, target.world, map[string]any{
				"test:alpha": map[string]any{"source": []int64{6233109866129223635, -3584880449739558906}},
				"test:beta":  map[string]any{"source": []int64{8539424119444313669, 7002359194277197231}},
				"test:gamma": map[string]any{"source": []int64{-7272307812414862617, -4125032291549151173}},
			})
			cpWorld(t, target.world, target.copy)
		})
	}
	if t.Failed() {
		return
	}
	targets.cleanup()
	t.Run("vanilla-to-go", func(t *testing.T) {
		s, addr, stop := nativeSavePublicServer(t, toGo)
		defer stop()
		s.SetOpLevel(actor, 4)
		checkColdRandomSequences(t, addr, toGo, actor)
	})
	t.Run("go-to-vanilla", func(t *testing.T) {
		port, ok := freePort()
		if !ok {
			t.Fatal("no loopback port for official readback")
		}
		addr, stop := startVanillaInDir(t, blackboxJar(t), port, props, ops, toVanilla)
		defer stop()
		checkColdRandomSequences(t, addr, filepath.Join(toVanilla, "world"), actor)
	})
}

func checkColdRandomSequences(t *testing.T, addr, world, actor string) {
	t.Helper()
	peer := openChatTestPeer(t, addr, actor)
	defer peer.Close()
	checkRandomSequenceCommand(t, peer, "execute in minecraft:the_nether run random value -40..80 test:alpha", "commands.random.sample.success", int32(62))
	checkRandomDraw(t, peer, "test:beta", 51)
	checkRandomDraw(t, peer, "test:gamma", 53)
	checkRandomDraw(t, peer, "test:alpha", 56)
	checkRandomDraw(t, peer, "test:beta", -24)
	checkRandomSequenceCommand(t, peer, "random reset *", "commands.random.reset.all.success", int32(3))
	checkRandomDraw(t, peer, "test:new", -39)
	movingBorderReply(t, capturePlayCommand(t, peer, "save-all flush"), "commands.save.success")
	checkRandomSequenceSave(t, world, map[string]any{
		"test:new": map[string]any{"source": []int64{-7272307812414862617, -4125032291549151173}},
	})
}

func checkRandomDraw(t *testing.T, peer *conformance.PlayClient, id string, value int32) {
	t.Helper()
	checkRandomSequenceCommand(t, peer, "random value -40..80 "+id, "commands.random.sample.success", value)
}

func checkRandomSequenceCommand(t *testing.T, peer *conformance.PlayClient, command, key string, arg any) {
	t.Helper()
	if got := movingBorderReply(t, capturePlayCommand(t, peer, command), key); !reflect.DeepEqual(got, []any{arg}) {
		t.Fatalf("/%s receipt args = %#v, want %#v", command, got, []any{arg})
	}
}

func checkRandomSequenceSave(t *testing.T, world string, streams map[string]any) {
	t.Helper()
	f, err := os.Open(filepath.Join(world, "data", "minecraft", "random_sequences.dat"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	got, err := readGzipNBTBlackbox(f)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"DataVersion": int32(4903), "data": map[string]any{
		"salt": int32(-17), "include_world_seed": int8(0), "include_sequence_id": int8(0), "sequences": streams,
	}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("native random sequences = %#v, want %#v", got, want)
	}
}
