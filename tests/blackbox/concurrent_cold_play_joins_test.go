package blackbox

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/server"
)

// TestConcurrentColdPlayJoins measures client admission and complete first
// windows at untracked destinations. Each warm reference connects after the
// measured cohort has received its windows.
func TestConcurrentColdPlayJoins(t *testing.T) {
	center := [2]int32{256, -256}
	distinct := [][2]int32{center, {256, 256}, {-256, 256}, {-256, -256}}
	for _, tc := range []struct {
		name     string
		centers  [][2]int32
		distinct bool
		normal   bool
	}{
		{"clients=1", [][2]int32{center}, false, false},
		{"clients=4", [][2]int32{center, center, center, center}, false, false},
		{"distinct=4", distinct, true, false},
		{"normal-distinct=4", distinct, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			height := -60.0
			timeout, clientTimeout := 3*time.Minute, 90*time.Second
			if tc.normal {
				if os.Getenv(enableProp) != "1" {
					t.Skipf("set %s=1 to run the generated terrain workload", enableProp)
				}
				height = 300
				timeout, clientTimeout = 6*time.Minute, 4*time.Minute
			}
			count := len(tc.centers)
			targets := tc.centers[:1]
			dataPath := ""
			if tc.distinct {
				targets = tc.centers
				dataPath = distinctColdJoinData(t, targets, height)
			}
			var running *server.Server
			addr := requireMcGoOnlyCfg(t, func(s *server.Server) {
				running = s
				s.LevelType = server.LevelTypeFlat
				if tc.normal {
					s.LevelType = server.LevelTypeNormal
					s.WorldSeed = 12345
					s.GenerateStructures = false
				}
				s.GameMode = server.GameModeAdventure
				s.ViewDistance = 2
				s.SimulationDistance = 2
				s.SetOpLevel("ColdObserver", 4)
				if dataPath != "" {
					s.DataPath = dataPath
					if err := s.LoadServerData(); err != nil {
						s.Stop()
						t.Fatal(err)
					}
				}
			})
			ctx, cancel := context.WithTimeout(t.Context(), timeout)
			defer cancel()
			shape := liveWindowShape(t, 776)
			open := func(name string) (*conformance.PlayClient, error) {
				return conformance.OpenPlay(ctx, conformance.Config{
					Endpoint: addr, Protocol: 776, Username: name, Timeout: clientTimeout,
				})
			}
			readWindow := func(c *conformance.PlayClient, center [2]int32) (map[[2]int32][]byte, error) {
				initial := c.InitialPackets()
				if tc.distinct {
					if err := checkColdJoinPosition(initial, coldJoinSavedPosition(center, height)); err != nil {
						return nil, err
					}
				}
				return readStationaryJoinWindow(ctx, c, shape, center, initial)
			}

			observer, err := open("ColdObserver")
			if err != nil {
				t.Fatal(err)
			}
			defer observer.Close()
			initial := observer.InitialPackets()
			origin, err := liveWindowCenter(initial)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := readStationaryJoinWindow(ctx, observer, shape, origin, initial); err != nil {
				t.Fatalf("observer window: %v", err)
			}
			if tc.normal {
				mixedBarrier(t, observer, "tick freeze")
				assertColdNormalJoinColumns(t, running, origin, targets)
			}

			if !tc.distinct {
				x, z := center[0]*16+8, center[1]*16+8
				mixedBarrier(t, observer, "gamerule minecraft:respawn_radius 0")
				mixedBarrier(t, observer, fmt.Sprintf("setworldspawn %d -60 %d", x, z))
				if gotX, gotY, gotZ := running.WorldSpawn(); gotX != float64(x)+0.5 || gotY != -60 || gotZ != float64(z)+0.5 {
					t.Fatalf("configured world spawn = (%g, %g, %g)", gotX, gotY, gotZ)
				}
			}
			if online := running.OnlineCount(); online != 1 {
				t.Fatalf("cold window check has %d online, want only observer", online)
			}
			expect := func(conditions, token string) {
				t.Helper()
				if err := observer.Command(`execute ` + conditions + ` run tellraw @s "` + token + `"`); err != nil {
					t.Fatal(err)
				}
				var seen bool
				err := compactSaveFence(ctx, observer, "cold-window-owner-fence", func(p conformance.Packet) {
					seen = seen || compactSaveLiteralToken(p, token)
				})
				if err != nil || !seen {
					t.Fatalf("missing %s for %s: %v", token, conditions, err)
				}
			}
			expect(fmt.Sprintf("if loaded %d -60 %d", origin[0]*16+8, origin[1]*16+8), "observer-window-loaded")
			for i, center := range targets {
				x, z := center[0]*16+8, center[1]*16+8
				for dx := int32(-3); dx <= 3; dx++ {
					var row strings.Builder
					for dz := int32(-3); dz <= 3; dz++ {
						fmt.Fprintf(&row, "unless loaded %d -60 %d ", x+dx*16, z+dz*16)
					}
					expect(strings.TrimSpace(row.String()), fmt.Sprintf("cold-%d-row-%d", i, dx))
				}
				t.Logf("cold window center=%v untracked_columns=49 observer_center=%v", center, origin)
			}

			type joinResult struct {
				client              *conformance.PlayClient
				columns             map[[2]int32][]byte
				playReady, finished time.Duration
				index               int
				err                 error
			}
			type observerProbe struct {
				sent, received time.Duration
			}
			type observerResult struct {
				probes []observerProbe
				err    error
			}
			start, done := make(chan struct{}), make(chan struct{})
			results := make(chan joinResult, count)
			observed := make(chan observerResult, 1)
			var parked sync.WaitGroup
			parked.Add(count + 1)
			var release time.Time
			go func() {
				result := observerResult{probes: make([]observerProbe, 0, 1024)}
				parked.Done()
				<-start
				defer func() { observed <- result }()
				for i := 0; ; i++ {
					sent := time.Now()
					result.err = compactSaveFence(ctx, observer, fmt.Sprintf("cold-window-observer-%d", i), nil)
					if result.err != nil {
						return
					}
					result.probes = append(result.probes, observerProbe{sent.Sub(release), time.Since(release)})
					delay := time.NewTimer(20 * time.Millisecond)
					select {
					case <-done:
						delay.Stop()
						return
					case <-delay.C:
					}
				}
			}()
			for i := range count {
				go func() {
					parked.Done()
					<-start
					result := joinResult{index: i}
					result.client, result.err = open(fmt.Sprintf("ColdJoin%d", i))
					if result.err == nil {
						result.playReady = time.Since(release)
						result.columns, result.err = readWindow(result.client, tc.centers[i])
						result.finished = time.Since(release)
					}
					results <- result
				}()
			}
			parked.Wait()
			release = time.Now()
			close(start)

			samples := make([]joinResult, count)
			for range count {
				result := <-results
				samples[result.index] = result
				if result.client != nil {
					defer result.client.Close()
				}
			}
			close(done)
			observation := <-observed
			if observation.err != nil || len(observation.probes) == 0 {
				t.Fatalf("observer command replies = %d: %v", len(observation.probes), observation.err)
			}
			if online := running.OnlineCount(); online != count+1 {
				t.Errorf("cohort completed with %d online, want %d including observer", online, count+1)
			}

			ids := map[int32]bool{observer.EntityID: true}
			var elapsed time.Duration
			for _, result := range samples {
				if result.err != nil {
					t.Errorf("join %d: %v", result.index, result.err)
					continue
				}
				id := result.client.EntityID
				if id <= 0 || ids[id] {
					t.Errorf("join %d received invalid or repeated entity ID %d", result.index, id)
				}
				ids[id] = true
				elapsed = max(elapsed, result.finished)
				t.Logf("join client=%d play_ns=%d ready_ns=%d center=%v", result.index, result.playReady.Nanoseconds(), result.finished.Nanoseconds(), tc.centers[result.index])
			}
			if t.Failed() {
				return
			}
			digest := sha256.New()
			for i, center := range targets {
				x, z := center[0]*16+8, center[1]*16+8
				expect(fmt.Sprintf("if loaded %d -60 %d", x, z), fmt.Sprintf("cohort-window-%d-loaded", i))
				if tc.normal {
					for cx := center[0] - 3; cx <= center[0]+3; cx++ {
						for cz := center[1] - 3; cz <= center[1]+3; cz++ {
							base := running.World().PeekBaseChunk(int(cx), int(cz))
							if base == nil || base.Height != 384 || len(base.Biomes) != 1536 {
								t.Errorf("generated Overworld base column (%d, %d) absent or malformed", cx, cz)
							}
						}
					}
				}
				name := "WarmReference"
				if tc.distinct {
					name = fmt.Sprintf("WarmReference%d", i)
				}
				reference, err := open(name)
				if err != nil {
					t.Fatal(err)
				}
				defer reference.Close()
				warm, err := readWindow(reference, center)
				if err != nil {
					t.Fatalf("warm reference window at %v: %v", center, err)
				}
				for cx := center[0] - 3; cx <= center[0]+3; cx++ {
					for cz := center[1] - 3; cz <= center[1]+3; cz++ {
						key := [2]int32{cx, cz}
						body := warm[key]
						for _, result := range samples {
							if tc.centers[result.index] == center && !bytes.Equal(result.columns[key], body) {
								t.Errorf("join %d received different column %v (cold SHA-256 %x, warm %x)", result.index, key,
									sha256.Sum256(result.columns[key]), sha256.Sum256(body))
							}
						}
						digest.Write(binary.BigEndian.AppendUint32(nil, uint32(len(body))))
						digest.Write(body)
					}
				}
				t.Logf("warm reference center=%v matched_columns=%d", center, len(warm))
			}
			var during int
			var peak time.Duration
			latencies := make([]time.Duration, 0, len(observation.probes))
			for _, probe := range observation.probes {
				latency := probe.received - probe.sent
				peak = max(peak, latency)
				if probe.received <= elapsed {
					during++
				}
				if probe.sent <= elapsed {
					latencies = append(latencies, latency)
				}
			}
			if !t.Failed() {
				t.Logf("cold cohort clients=%d gomaxprocs=%d ready_ns=%d joins_per_second=%.2f observer_replies=%d observer_before_ready=%d observer_max_ns=%d window_sha256=%x destinations=%d",
					count, runtime.GOMAXPROCS(0), elapsed.Nanoseconds(), float64(count)/elapsed.Seconds(), len(observation.probes), during, peak.Nanoseconds(), digest.Sum(nil), len(targets))
				if len(latencies) > 0 {
					slices.Sort(latencies)
					nearestRank := func(percentile int) int64 {
						return latencies[(percentile*len(latencies)-1)/100].Nanoseconds()
					}
					t.Logf("observer latency probes=%d p50_ns=%d p95_ns=%d p99_ns=%d max_ns=%d",
						len(latencies), nearestRank(50), nearestRank(95), nearestRank(99), nearestRank(100))
				}
			}
		})
	}
}

func assertColdNormalJoinColumns(t *testing.T, running *server.Server, origin [2]int32, targets [][2]int32) {
	t.Helper()
	w := running.World()
	if !w.Provided() || w.PeekBaseChunk(int(origin[0]), int(origin[1])) == nil {
		t.Fatal("observer has no generated Overworld base column")
	}
	for _, center := range targets {
		dx, dz := center[0]-origin[0], center[1]-origin[1]
		if dx >= -32 && dx <= 32 && dz >= -32 && dz <= 32 {
			t.Fatalf("destination %v may overlap the observer generation area at %v", center, origin)
		}
		// The window radius is three, lighting extends two columns, and
		// the terrain provider can prefetch a further three. Peeking does
		// not generate a column or leave a base-cache entry behind.
		for cx := center[0] - 8; cx <= center[0]+8; cx++ {
			for cz := center[1] - 8; cz <= center[1]+8; cz++ {
				if w.PeekBaseChunk(int(cx), int(cz)) != nil {
					t.Fatalf("destination %v has a preexisting base column at (%d, %d)", center, cx, cz)
				}
			}
		}
		t.Logf("cold generated cache center=%v absent_base_columns=289", center)
	}
}

func coldJoinSavedPosition(center [2]int32, height float64) [3]float64 {
	return [3]float64{float64(center[0]*16+8) + 0.5, height, float64(center[1]*16+8) + 0.5}
}

func distinctColdJoinData(t *testing.T, centers [][2]int32, height float64) string {
	t.Helper()
	players := make(map[string]any, len(centers)*2)
	for i, center := range centers {
		pos := coldJoinSavedPosition(center, height)
		entry := map[string]any{
			"dim": "minecraft:overworld", "x": pos[0], "y": pos[1], "z": pos[2], "position_saved": true,
			"health": 20, "food": 20, "saturation": 5, "xp_seed": 1, "on_ground": true,
		}
		players[fmt.Sprintf("ColdJoin%d", i)] = entry
		players[fmt.Sprintf("WarmReference%d", i)] = entry
	}
	data, err := json.Marshal(map[string]any{"version": 3, "players": players})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "players.json")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func checkColdJoinPosition(packets []conformance.Packet, want [3]float64) error {
	var seen bool
	for _, p := range packets {
		if p.ID != server.IDPlaySyncPos {
			continue
		}
		x, y, z, ok := parseSyncPos(p.Data)
		if !ok || seen || [3]float64{x, y, z} != want {
			return fmt.Errorf("initial Sync Position = (%g, %g, %g), valid=%t duplicate=%t, want %v", x, y, z, ok, seen, want)
		}
		seen = true
	}
	if !seen {
		return fmt.Errorf("initial Sync Position absent, want %v", want)
	}
	return nil
}
