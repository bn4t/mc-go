//go:build blackbox

package blackbox

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

const normalColdSaveActor = "NormalColdSave"

func TestNormalColdJoinNativeSaveHandoff(t *testing.T) {
	jar := blackboxJar(t)
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Minute)
	defer cancel()
	const seed = 12345
	center := [2]int32{256, -256}
	pos := coldJoinSavedPosition(center, 300)
	shape := liveWindowShape(t, 776)
	markers := [2][3]int32{{center[0]*16 + 4, 300, center[1]*16 + 6}, {center[0]*16 + 10, 301, center[1]*16 + 5}}
	const air, stone int32 = 0, 1 // Official 776 states from external-world/facts.json.
	index := func(p [3]int32) int32 { return (p[1]+64)*256 + (p[2]&15)*16 + (p[0] & 15) }
	open := func(label, addr string, expected [2]int32) *conformance.PlayClient {
		t.Helper()
		c, err := conformance.OpenPlay(ctx, conformance.Config{
			Endpoint: addr, Protocol: 776, Username: normalColdSaveActor, Timeout: 4 * time.Minute,
		})
		if err != nil {
			t.Fatalf("%s open: %v", label, err)
		}
		t.Cleanup(func() { _ = c.Close() })
		initial := c.InitialPackets()
		if err := checkColdJoinPosition(initial, pos); err != nil {
			t.Fatalf("%s: %v", label, err)
		}
		for _, p := range initial {
			if p.ID == server.IDPlayJoinGame || p.ID == server.IDPlaySyncPos {
				t.Logf("%s initial packet %#x %x", label, p.ID, p.Data)
			}
		}
		columns, err := readStationaryJoinWindow(ctx, c, shape, center, initial)
		if err != nil {
			t.Fatalf("%s window: %v", label, err)
		}
		chunk, err := conformance.DecodeChunk(776, columns[center], shape)
		if err != nil {
			t.Fatalf("%s center chunk: %v", label, err)
		}
		states := [2]int32{chunk.Blocks[index(markers[0])], chunk.Blocks[index(markers[1])]}
		if states != expected {
			t.Fatalf("%s initial wire states %v, want %v at %v", label, states, expected, markers)
		}
		digest := sha256.New()
		for dx := int32(-3); dx <= 3; dx++ {
			for dz := int32(-3); dz <= 3; dz++ {
				body := columns[[2]int32{center[0] + dx, center[1] + dz}]
				digest.Write(binary.BigEndian.AppendUint32(nil, uint32(len(body))))
				digest.Write(body)
			}
		}
		t.Logf("%s actor window center=%v columns=%d wire SHA-256 %x center SHA-256 %x marker states=%v",
			label, center, len(columns), digest.Sum(nil), sha256.Sum256(columns[center]), states)
		return c
	}
	checkLive := func(d *movingBorderDriver, label string, states [2]string) {
		t.Helper()
		condition := "if dimension minecraft:overworld"
		for i, p := range markers {
			condition += fmt.Sprintf(" if block %d %d %d minecraft:%s", p[0], p[1], p[2], states[i])
		}
		requireAnchorHandoffState(d, label, condition)
	}
	setStone := func(d *movingBorderDriver, p [3]int32) {
		t.Helper()
		movingBorderReply(t, d.command(fmt.Sprintf("setblock %d %d %d minecraft:stone", p[0], p[1], p[2])), "commands.setblock.success")
	}
	checkSaved := func(label, root string, expected [2]string) {
		t.Helper()
		level, err := world.ReadLevel(root)
		if err != nil || level.Generator != "normal" || !level.HasSeed || level.Seed != seed || level.GenerateStructures {
			t.Fatalf("%s native generator metadata %+v: %v", label, level, err)
		}
		region := filepath.Join(world.DimensionDir(root, "minecraft:overworld"), "region")
		chunk := readSavedChunk(t, region, center[0], center[1], -64, 384)
		if chunk.raw["xPos"] != center[0] || chunk.raw["zPos"] != center[1] {
			t.Fatalf("%s native chunk coordinates %v,%v, want %v", label, chunk.raw["xPos"], chunk.raw["zPos"], center)
		}
		states := [2]string{chunk.blocks[index(markers[0])], chunk.blocks[index(markers[1])]}
		if states != expected {
			t.Fatalf("%s native region states %v, want %v at %v", label, states, expected, markers)
		}
		player := readPlayerSaveNBT(t, root, normalColdSaveActor)
		saved, _ := player["Pos"].(nbt.List)
		if player["Dimension"] != "minecraft:overworld" || saved.Elem != nbt.TagDouble || !slices.Equal(saved.Items, []any{pos[0], pos[1], pos[2]}) {
			t.Fatalf("%s native player dimension=%v pos=%#v, want %v", label, player["Dimension"], saved, pos)
		}
		t.Logf("%s native save normal seed=%d structures=false center=%v marker states=%v player=%v", label, seed, center, states, pos)
	}
	goWorld := filepath.Join(t.TempDir(), "world")
	seedPath := filepath.Join(t.TempDir(), "initial-actor.json")
	data, err := json.Marshal(map[string]any{
		"version": 3,
		"players": map[string]any{normalColdSaveActor: map[string]any{
			"dim": "minecraft:overworld", "x": pos[0], "y": pos[1], "z": pos[2], "position_saved": true,
			"health": 20, "food": 20, "saturation": 5, "xp_seed": 1, "on_ground": true,
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(seedPath, data, 0o600); err != nil {
		t.Fatal(err)
	}
	startGo := func(root string, first bool) (*server.Server, string) {
		t.Helper()
		port, ok := freePort()
		if !ok {
			t.Skip("loopback unavailable")
		}
		var runtime *server.Server
		addr := startMcGoCfg(t, port, func(s *server.Server) {
			runtime = s
			s.WorldDir = root
			s.GameMode = server.GameModeAdventure
			s.ViewDistance, s.SimulationDistance = 2, 2
			s.GenerateStructures = false
			s.StartFrozen = true
			s.SetOpLevel(normalColdSaveActor, 4)
			if first {
				s.LevelType, s.WorldSeed, s.DataPath = server.LevelTypeNormal, seed, seedPath
				if err := s.LoadServerData(); err != nil {
					s.Stop()
					t.Fatal(err)
				}
			}
		})
		return runtime, addr
	}
	goSource, goAddr := startGo(goWorld, true)
	if goSource.OnlineCount() != 0 {
		t.Fatal("generated window absence must be checked before any player connects")
	}
	sx, _, sz := goSource.WorldSpawn()
	origin := [2]int32{int32(math.Floor(sx / 16)), int32(math.Floor(sz / 16))}
	assertColdNormalJoinColumns(t, goSource, origin, [][2]int32{center})
	checkNormalColdRegionAbsent(t, goWorld, center)
	goActor := open("Go generated cold join", goAddr, [2]int32{air, air})
	goDriver := movingBorderDriver{t: t, ctx: ctx, client: goActor}
	checkLive(&goDriver, "go-generated-air", [2]string{"air", "air"})
	setStone(&goDriver, markers[0])
	checkLive(&goDriver, "go-first-edit", [2]string{"stone", "air"})
	if err := goSource.SaveWorld(); err != nil {
		t.Fatal(err)
	}
	checkSaved("Go completed write", goWorld, [2]string{"stone", "air"})
	javaDir := t.TempDir()
	javaWorld := filepath.Join(javaDir, "world")
	copyVerifiedNormalColdWorld(t, goWorld, javaWorld, "Go to Java")
	_ = goActor.Close()
	goSource.Stop()

	port, ok := freePort()
	if !ok {
		t.Fatal("no loopback port for Java handoff")
	}
	javaAddr, say, wait := vanillaConsole(t, jar, port, map[string]string{
		"level-type": "minecraft:normal", "generator-settings": "{}", "level-seed": fmt.Sprint(seed),
		"generate-structures": "false", "gamemode": "adventure", "view-distance": "2", "simulation-distance": "2",
	}, map[string]string{"ops.json": opsJSONFor(normalColdSaveActor)}, javaDir)
	javaActor := open("Java cold readback", javaAddr, [2]int32{stone, air})
	javaDriver := movingBorderDriver{t: t, ctx: ctx, client: javaActor}
	checkLive(&javaDriver, "java-read-go-edit", [2]string{"stone", "air"})
	setStone(&javaDriver, markers[1])
	checkLive(&javaDriver, "java-second-edit", [2]string{"stone", "stone"})
	movingBorderReply(t, javaDriver.command("save-all flush"), "commands.save.success")
	say("stop")
	if code := wait(); code != 0 {
		t.Fatalf("Java save shutdown exited %d:\n%s", code, vanillaLogTailText(javaDir))
	}
	checkSaved("Java completed write", javaWorld, [2]string{"stone", "stone"})
	goReturnWorld := filepath.Join(t.TempDir(), "world")
	copyVerifiedNormalColdWorld(t, javaWorld, goReturnWorld, "Java to Go")
	goReturn, goReturnAddr := startGo(goReturnWorld, false)
	if goReturn.LevelType != server.LevelTypeNormal || goReturn.WorldSeed != seed || !goReturn.World().Provided() {
		t.Fatal("Go return never restored the native normal terrain generator")
	}
	returnActor := open("Go cold readback", goReturnAddr, [2]int32{stone, stone})
	returnDriver := movingBorderDriver{t: t, ctx: ctx, client: returnActor}
	checkLive(&returnDriver, "go-read-both-edits", [2]string{"stone", "stone"})
}

func checkNormalColdRegionAbsent(t *testing.T, root string, center [2]int32) {
	t.Helper()
	region := filepath.Join(world.DimensionDir(root, "minecraft:overworld"), "region")
	headers := map[[2]int32][]byte{}
	for cx := center[0] - 8; cx <= center[0]+8; cx++ {
		for cz := center[1] - 8; cz <= center[1]+8; cz++ {
			key := [2]int32{cx >> 5, cz >> 5}
			header, scanned := headers[key]
			if !scanned {
				path := filepath.Join(region, fmt.Sprintf("r.%d.%d.mca", key[0], key[1]))
				file, err := os.Open(path)
				switch {
				case err == nil:
					header = make([]byte, 4096)
					_, err = io.ReadFull(file, header)
					_ = file.Close()
					if err != nil {
						t.Fatalf("read location header %s: %v", path, err)
					}
				case os.IsNotExist(err):
				default:
					t.Fatal(err)
				}
				headers[key] = header
			}
			slot := (cz&31)*32 + (cx & 31)
			if header != nil && binary.BigEndian.Uint32(header[slot*4:]) != 0 {
				t.Fatalf("cold destination already has a native region record for %d,%d", cx, cz)
			}
		}
	}
	t.Logf("cold native terrain center=%v absent_region_slots=289", center)
}

func copyVerifiedNormalColdWorld(t *testing.T, source, dest, label string) {
	t.Helper()
	digest := func(root string) ([32]byte, int) {
		t.Helper()
		hash := sha256.New()
		var count int
		err := fs.WalkDir(os.DirFS(root), ".", func(path string, entry fs.DirEntry, walkErr error) error {
			if walkErr != nil || entry.IsDir() {
				return walkErr
			}
			info, err := entry.Info()
			if err != nil {
				return err
			}
			if !info.Mode().IsRegular() {
				return fmt.Errorf("unexpected nonregular native world file %s", path)
			}
			file, err := os.Open(filepath.Join(root, filepath.FromSlash(path)))
			if err != nil {
				return err
			}
			defer file.Close()
			fmt.Fprintf(hash, "%d:%s:%d:", len(path), path, info.Size())
			n, err := io.Copy(hash, file)
			if err == nil && n != info.Size() {
				return fmt.Errorf("native world file %s size changed during copy verification", path)
			}
			count++
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		return [32]byte(hash.Sum(nil)), count
	}
	want, count := digest(source)
	copyTree(t, source, dest)
	got, copied := digest(dest)
	if count == 0 || got != want || copied != count {
		t.Fatalf("%s completed copy files/hash %d/%x, source %d/%x", label, copied, got, count, want)
	}
	t.Logf("%s verified native copy files=%d tree SHA-256 %x", label, count, want)
}
