package blackbox

import (
	"bytes"
	"context"
	"fmt"
	"runtime"
	"sync"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/server"
)

// TestConcurrentPlayJoins measures a warm, stationary play workload through
// TCP. Every client must decode an entire window and finish the current batch.
// Only liveness is time-bounded. Elapsed times include the scripted clients.
func TestConcurrentPlayJoins(t *testing.T) {
	for _, count := range []int{1, 4} {
		t.Run(fmt.Sprintf("clients=%d", count), func(t *testing.T) {
			var running *server.Server
			addr := requireMcGoOnlyCfg(t, func(s *server.Server) {
				running = s
				s.ViewDistance = 2
				s.SimulationDistance = 2
				// Each cohort must receive byte-identical warmed columns.
				s.GameMode = server.GameModeAdventure
			})
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			shape := liveWindowShape(t, 776)
			open := func(name string) (*conformance.PlayClient, error) {
				return conformance.OpenPlay(ctx, conformance.Config{
					Endpoint: addr, Protocol: 776, Username: name, Timeout: 30 * time.Second,
				})
			}

			observer, err := open("WarmObserver")
			if err != nil {
				t.Fatal(err)
			}
			defer observer.Close()
			initial := observer.InitialPackets()
			center, err := liveWindowCenter(initial)
			if err != nil {
				t.Fatal(err)
			}
			warmColumns, err := readStationaryJoinWindow(ctx, observer, shape, center, initial)
			if err != nil {
				t.Fatalf("warmup window: %v", err)
			}

			type joinResult struct {
				client                 *conformance.PlayClient
				columns                map[[2]int32][]byte
				playReady, windowReady time.Duration
				index                  int
				err                    error
			}
			start := make(chan struct{})
			results := make(chan joinResult, count)
			var parked sync.WaitGroup
			parked.Add(count)
			var release time.Time
			for i := range count {
				go func() {
					parked.Done()
					<-start
					result := joinResult{index: i}
					result.client, result.err = open(fmt.Sprintf("WarmJoin%d", i))
					if result.err == nil {
						result.playReady = time.Since(release)
						initial := result.client.InitialPackets()
						result.columns, result.err = readStationaryJoinWindow(ctx, result.client, shape, center, initial)
						result.windowReady = time.Since(release)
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
			if online := running.OnlineCount(); online != count+1 {
				t.Errorf("cohort completed with %d online, want %d including observer", online, count+1)
			}

			ids := map[int32]bool{observer.EntityID: true}
			var elapsed time.Duration
			for index, result := range samples {
				if result.err != nil {
					t.Errorf("join %d: %v", index, result.err)
					continue
				}
				id := result.client.EntityID
				if id <= 0 || ids[id] {
					t.Errorf("join %d received invalid or repeated entity ID %d", index, id)
				}
				ids[id] = true
				for position, body := range warmColumns {
					if !bytes.Equal(result.columns[position], body) {
						t.Errorf("join %d received different warmed column %v", index, position)
					}
				}
				elapsed = max(elapsed, result.windowReady)
				t.Logf("join client=%d play_ns=%d ready_ns=%d", index, result.playReady.Nanoseconds(), result.windowReady.Nanoseconds())
			}
			if !t.Failed() {
				t.Logf("cohort clients=%d gomaxprocs=%d ready_ns=%d joins_per_second=%.2f",
					count, runtime.GOMAXPROCS(0), elapsed.Nanoseconds(), float64(count)/elapsed.Seconds())
			}
		})
	}
}

func readStationaryJoinWindow(ctx context.Context, client *conformance.PlayClient, shape conformance.ChunkShape, center [2]int32, initial []conformance.Packet) (map[[2]int32][]byte, error) {
	gotCenter, err := liveWindowCenter(initial)
	if err != nil {
		return nil, err
	}
	if gotCenter != center {
		return nil, fmt.Errorf("spawn center %v, want warm center %v", gotCenter, center)
	}
	var window liveWindowTrace
	if err := readLiveWindow(ctx, client, shape, &window, center, initial, nil); err != nil {
		return nil, err
	}
	if window.chunks != 49 || len(window.loaded) != 49 || window.forgets != 0 {
		return nil, fmt.Errorf("stationary window had %d deliveries, %d loaded columns and %d forgets", window.chunks, len(window.loaded), window.forgets)
	}
	return window.loaded, nil
}
