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
	"strings"
	"sync"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/server"
)

// TestConcurrentColdPlayJoins measures client admission and complete first
// windows at untracked flat-world destinations. Each warm reference connects
// after the measured cohort has received its windows.
func TestConcurrentColdPlayJoins(t *testing.T) {
	center := [2]int32{256, -256}
	for _, tc := range []struct {
		name     string
		centers  [][2]int32
		distinct bool
	}{
		{"clients=1", [][2]int32{center}, false},
		{"clients=4", [][2]int32{center, center, center, center}, false},
		{"distinct=4", [][2]int32{center, {256, 256}, {-256, 256}, {-256, -256}}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			count := len(tc.centers)
			targets := tc.centers[:1]
			dataPath := ""
			if tc.distinct {
				targets = tc.centers
				dataPath = distinctColdJoinData(t, targets)
			}
			var running *server.Server
			addr := requireMcGoOnlyCfg(t, func(s *server.Server) {
				running = s
				s.LevelType = server.LevelTypeFlat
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
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
			defer cancel()
			shape := liveWindowShape(t, 776)
			open := func(name string) (*conformance.PlayClient, error) {
				return conformance.OpenPlay(ctx, conformance.Config{
					Endpoint: addr, Protocol: 776, Username: name, Timeout: 90 * time.Second,
				})
			}
			readWindow := func(c *conformance.PlayClient, center [2]int32) (map[[2]int32][]byte, error) {
				initial := c.InitialPackets()
				if tc.distinct {
					if err := checkColdJoinPosition(initial, coldJoinSavedPosition(center)); err != nil {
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
				err := coldJoinToken(ctx, observer, "cold-window-owner-fence", func(p conformance.Packet) error {
					seen = seen || p.ID == server.IDPlaySystemChatCB && bytes.Contains(p.Data, []byte(token))
					return nil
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
			type observerResult struct {
				replies    []time.Duration
				maxLatency time.Duration
				err        error
			}
			start, done := make(chan struct{}), make(chan struct{})
			results := make(chan joinResult, count)
			observed := make(chan observerResult, 1)
			var parked sync.WaitGroup
			parked.Add(count + 1)
			var release time.Time
			go func() {
				parked.Done()
				<-start
				var result observerResult
				defer func() { observed <- result }()
				for i := 0; ; i++ {
					sent := time.Now()
					result.err = coldJoinToken(ctx, observer, fmt.Sprintf("cold-window-observer-%d", i), nil)
					if result.err != nil {
						return
					}
					result.maxLatency = max(result.maxLatency, time.Since(sent))
					result.replies = append(result.replies, time.Since(release))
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
			if observation.err != nil || len(observation.replies) == 0 {
				t.Fatalf("observer command replies = %d: %v", len(observation.replies), observation.err)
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
								t.Errorf("join %d received different column %v", result.index, key)
							}
						}
						digest.Write(binary.BigEndian.AppendUint32(nil, uint32(len(body))))
						digest.Write(body)
					}
				}
				t.Logf("warm reference center=%v matched_columns=%d", center, len(warm))
			}
			var during int
			for _, received := range observation.replies {
				if received <= elapsed {
					during++
				}
			}
			if !t.Failed() {
				t.Logf("cold cohort clients=%d gomaxprocs=%d ready_ns=%d joins_per_second=%.2f observer_replies=%d observer_before_ready=%d observer_max_ns=%d window_sha256=%x destinations=%d",
					count, runtime.GOMAXPROCS(0), elapsed.Nanoseconds(), float64(count)/elapsed.Seconds(), len(observation.replies), during, observation.maxLatency.Nanoseconds(), digest.Sum(nil), len(targets))
			}
		})
	}
}

func coldJoinSavedPosition(center [2]int32) [3]float64 {
	return [3]float64{float64(center[0]*16+8) + 0.5, -60, float64(center[1]*16+8) + 0.5}
}

func distinctColdJoinData(t *testing.T, centers [][2]int32) string {
	t.Helper()
	players := make(map[string]any, len(centers)*2)
	for i, center := range centers {
		pos := coldJoinSavedPosition(center)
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
