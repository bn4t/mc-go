package blackbox

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/server"
)

// TestConcurrentColdPlayJoins measures client admission and the first window
// at an untracked flat-world destination. The measured cohort shares neither
// a preflight view of that window nor a warmed reference session.
func TestConcurrentColdPlayJoins(t *testing.T) {
	for _, count := range []int{1, 4} {
		t.Run(fmt.Sprintf("clients=%d", count), func(t *testing.T) {
			var running *server.Server
			addr := requireMcGoOnlyCfg(t, func(s *server.Server) {
				running = s
				s.LevelType = server.LevelTypeFlat
				s.GameMode = server.GameModeAdventure
				s.ViewDistance = 2
				s.SimulationDistance = 2
				s.SetOpLevel("ColdObserver", 4)
			})
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
			defer cancel()
			shape := liveWindowShape(t, 776)
			open := func(name string) (*conformance.PlayClient, error) {
				return conformance.OpenPlay(ctx, conformance.Config{
					Endpoint: addr, Protocol: 776, Username: name, Timeout: 90 * time.Second,
				})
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

			center := [2]int32{256, -256}
			x, z := center[0]*16+8, center[1]*16+8
			mixedBarrier(t, observer, "gamerule minecraft:respawn_radius 0")
			mixedBarrier(t, observer, fmt.Sprintf("setworldspawn %d -60 %d", x, z))
			if gotX, gotY, gotZ := running.WorldSpawn(); gotX != float64(x)+0.5 || gotY != -60 || gotZ != float64(z)+0.5 {
				t.Fatalf("configured world spawn = (%g, %g, %g)", gotX, gotY, gotZ)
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
			for dx := int32(-3); dx <= 3; dx++ {
				var row strings.Builder
				for dz := int32(-3); dz <= 3; dz++ {
					fmt.Fprintf(&row, "unless loaded %d -60 %d ", x+dx*16, z+dz*16)
				}
				expect(strings.TrimSpace(row.String()), fmt.Sprintf("cold-window-row-%d", dx))
			}
			t.Logf("cold window center=%v untracked_columns=49 observer_center=%v", center, origin)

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
						result.columns, result.err = readStationaryJoinWindow(ctx, result.client, shape, center, result.client.InitialPackets())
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
				t.Logf("join client=%d play_ns=%d ready_ns=%d", result.index, result.playReady.Nanoseconds(), result.finished.Nanoseconds())
			}
			if t.Failed() {
				return
			}
			expect(fmt.Sprintf("if loaded %d -60 %d", x, z), "cohort-window-loaded")
			reference, err := open("WarmReference")
			if err != nil {
				t.Fatal(err)
			}
			defer reference.Close()
			warm, err := readStationaryJoinWindow(ctx, reference, shape, center, reference.InitialPackets())
			if err != nil {
				t.Fatalf("warm reference window: %v", err)
			}
			digest := sha256.New()
			for cx := center[0] - 3; cx <= center[0]+3; cx++ {
				for cz := center[1] - 3; cz <= center[1]+3; cz++ {
					key := [2]int32{cx, cz}
					body := warm[key]
					for _, result := range samples {
						if !bytes.Equal(result.columns[key], body) {
							t.Errorf("join %d received different column %v", result.index, key)
						}
					}
					digest.Write(binary.BigEndian.AppendUint32(nil, uint32(len(body))))
					digest.Write(body)
				}
			}
			var during int
			for _, received := range observation.replies {
				if received <= elapsed {
					during++
				}
			}
			if !t.Failed() {
				t.Logf("cold cohort clients=%d gomaxprocs=%d ready_ns=%d joins_per_second=%.2f observer_replies=%d observer_before_ready=%d observer_max_ns=%d window_sha256=%x",
					count, runtime.GOMAXPROCS(0), elapsed.Nanoseconds(), float64(count)/elapsed.Seconds(), len(observation.replies), during, observation.maxLatency.Nanoseconds(), digest.Sum(nil))
			}
		})
	}
}
