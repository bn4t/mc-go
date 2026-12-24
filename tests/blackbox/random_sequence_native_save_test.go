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

func TestRandomSequenceResetPersistenceParity(t *testing.T) {
	const actor = "ColdSeq"
	const id = "minecraft:trade_set/farmer/level_1"
	goWorld := filepath.Join(t.TempDir(), "world")
	targets := requireBlackboxFiles(t, map[string]string{"view-distance": "2", "simulation-distance": "2", "level-seed": "1109"}, map[string]string{"ops.json": opsJSONFor(actor)}, func(s *server.Server) {
		s.WorldSeed = 1109
		s.WorldDir = goWorld
		s.SetOpLevel(actor, 4)
	})
	defer targets.cleanup()
	for _, target := range []struct{ name, addr, world string }{
		{"vanilla", targets.vanilla, filepath.Join(vanillaDirForDebug, "world")},
		{"mc-go", targets.mcgo, goWorld},
	} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.addr, actor)
			defer peer.Close()
			draw := func(seq string, want int32) {
				t.Helper()
				checkRandomSequenceCommand(t, peer, "random value 0..999999 "+seq, "commands.random.sample.success", want)
			}
			reset := func(seed string) {
				t.Helper()
				checkRandomSequenceCommand(t, peer, "random reset "+id+" "+seed+" false false", "commands.random.reset.success", id)
			}
			clearAll := func(seed string, count int32) {
				t.Helper()
				checkRandomSequenceCommand(t, peer, "random reset * "+seed+" false false", "commands.random.reset.all.success", count)
			}
			flush := func(salt int32, want map[string]any) {
				t.Helper()
				movingBorderReply(t, capturePlayCommand(t, peer, "save-all flush"), "commands.save.success")
				checkSequenceFile(t, target.world, salt, want)
			}
			stream := func(lo, hi int64) map[string]any { return map[string]any{"source": []int64{lo, hi}} }
			empty := map[string]any{}
			checkSequenceFile(t, target.world, 0, empty)
			reset("12345")
			flush(0, empty)
			clearAll("33", 1)
			flush(0, empty)
			reset("12345")
			draw("test:witness", 361259)
			rows := map[string]any{
				id:             stream(733019005196230046, -3494074583369400597),
				"test:witness": stream(7757949556503495912, 966813719358268355),
			}
			flush(33, rows)
			reset("99")
			flush(33, rows)
			draw(id, 282234)
			rows[id] = stream(-5318727685706930748, 1153393266631013278)
			flush(33, rows)
			reset("12345")
			flush(33, rows)
			draw(id, 13314)
			rows[id] = stream(6337434385292392412, -5702130835548083308)
			flush(33, rows)
			clearAll("17", 2)
			flush(33, rows)

			// A reset between a draw and the save changes the snapshot.
			draw(id, 14165)
			clearAll("66", 1)
			flush(66, empty)
			reset("12345")
			draw(id, 13314)
			reset("99")
			rows = map[string]any{id: stream(-7498121061835768837, -1578956421939221775)}
			flush(66, rows)
			flush(66, rows)
		})
	}
}

func TestRandomSequenceLootRegistrationParity(t *testing.T) {
	const actor = "LootSeq"
	const chest = "minecraft:blocks/chest"
	const fish = "minecraft:gameplay/fishing/fish"
	goWorld := filepath.Join(t.TempDir(), "world")
	targets := requireBlackboxFiles(t, map[string]string{"view-distance": "2", "simulation-distance": "2"}, map[string]string{"ops.json": opsJSONFor(actor)}, func(s *server.Server) {
		s.WorldDir = goWorld
		s.SetOpLevel(actor, 4)
	})
	defer targets.cleanup()
	for _, target := range []struct{ name, addr, world string }{
		{"vanilla", targets.vanilla, filepath.Join(vanillaDirForDebug, "world")},
		{"mc-go", targets.mcgo, goWorld},
	} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.addr, actor)
			defer peer.Close()
			run := func(cmd, key string) {
				t.Helper()
				movingBorderReply(t, capturePlayCommand(t, peer, cmd), key)
			}
			reset := func(count int32) {
				t.Helper()
				checkRandomSequenceCommand(t, peer, "random reset * 17 false false", "commands.random.reset.all.success", count)
			}
			flush := func(salt int32, want map[string]any) {
				t.Helper()
				run("save-all flush", "commands.save.success")
				checkSequenceFile(t, target.world, salt, want)
			}
			initial := map[string]any{"source": []int64{1197581755100974417, -866068697295436453}}
			advanced := map[string]any{"source": []int64{5972910779531474074, -7940575666096415979}}
			reset(0)
			run("setblock ~ ~2 ~ chest", "commands.setblock.success")
			run("setblock ~ ~2 ~ air destroy", "commands.setblock.success")
			flush(0, map[string]any{})
			checkRandomSequenceCommand(t, peer, "random value 0..999999 test:witness", "commands.random.sample.success", int32(14165))
			before := map[string]any{chest: initial, "test:witness": advanced}
			flush(17, before)
			reset(2)
			run("loot replace entity @s hotbar.0 1 loot "+chest, "commands.drop.success.single")
			flush(17, before)
			checkRandomSequenceCommand(t, peer, "random value 0..999999 test:second", "commands.random.sample.success", int32(14165))
			flush(17, map[string]any{chest: initial, "test:second": advanced})
			reset(2)
			run("loot replace entity @s hotbar.0 1 loot "+fish, "commands.drop.success.single")
			flush(17, map[string]any{fish: advanced})
		})
	}
}

func checkRandomSequenceSave(t *testing.T, world string, streams map[string]any) {
	t.Helper()
	checkSequenceFile(t, world, -17, streams)
}

// All nonzero salts in this study use explicit false seed flags.
func checkSequenceFile(t *testing.T, world string, salt int32, streams map[string]any) {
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
	data := map[string]any{"salt": salt, "sequences": streams}
	if salt != 0 {
		data["include_world_seed"] = int8(0)
		data["include_sequence_id"] = int8(0)
	}
	want := map[string]any{"DataVersion": int32(4903), "data": data}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("native random sequences = %#v, want %#v", got, want)
	}
}
