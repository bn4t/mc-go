package blackbox

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"runtime"
	"sort"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/server"
)

type generatedEndPhase struct {
	Name         string          `json:"name"`
	CommandNS    int64           `json:"command_ns"`
	RespawnNS    int64           `json:"respawn_ns"`
	FirstChunkNS int64           `json:"first_chunk_ns"`
	ReadyNS      int64           `json:"ready_ns"`
	WindowSHA256 string          `json:"window_sha256"`
	Probes       []coldJoinProbe `json:"probes"`
}

// TestGeneratedEndWindowResponsiveness measures the same generated End
// window on its first visit and after a complete return to Overworld.
// Observers stay in Overworld and issue one request at a time.
func TestGeneratedEndWindowResponsiveness(t *testing.T) {
	if os.Getenv(enableProp) != "1" {
		t.Skipf("set %s=1 to run the generated terrain workload", enableProp)
	}
	addr := requireMcGoOnlyCfg(t, func(s *server.Server) {
		s.LevelType = server.LevelTypeNormal
		s.WorldSeed = 12345
		s.GenerateStructures = false
		s.ViewDistance, s.SimulationDistance = 2, 2
	})
	const timeout = 6 * time.Minute
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	open := func(number int32, name string) (*conformance.PlayClient, [2]int32) {
		t.Helper()
		c, err := conformance.OpenPlay(ctx, conformance.Config{Endpoint: addr, Protocol: number, Username: name, Timeout: timeout})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		initial := c.InitialPackets()
		center, err := liveWindowCenter(initial)
		if err != nil {
			t.Fatal(err)
		}
		shape := liveWindowShape(t, number)
		w := &liveWindowTrace{}
		if err := readLiveWindow(ctx, c, shape, w, center, initial, nil); err != nil {
			t.Fatal(err)
		}
		liveWindowFence(t, ctx, c, shape, w, name+"-ready")
		return c, center
	}
	older, _ := open(775, "EndObserverOld")
	newer, _ := open(776, "EndObserverNew")
	mover, home := open(776, "EndWindowMover")
	overworld := liveWindowShape(t, 776)
	end := overworld
	end.Sections = 16
	destination := [2]int32{100, 100}
	const endCommand = "execute in minecraft:the_end run tp @s 1608.5 150 1608.5"
	const endSync = "sync(1608.5,150.0,1608.5)"
	epoch := time.Now()
	var phases []generatedEndPhase
	var cold map[[2]int32][]byte
	for _, name := range []string{"cold", "warm"} {
		if name == "warm" {
			x, z := float64(home[0]*16)+8.5, float64(home[1]*16)+8.5
			command := fmt.Sprintf("execute in minecraft:overworld run tp @s %.1f 150 %.1f", x, z)
			sync := fmt.Sprintf("sync(%.1f,150.0,%.1f)", x, z)
			_, w := measureGeneratedWindow(t, ctx, mover, overworld, epoch, command, "minecraft:overworld", sync, home)
			liveWindowFence(t, ctx, mover, overworld, w, "end-warm-return")
		}
		phase, w := probeGeneratedEndWindow(t, ctx, mover, []*conformance.PlayClient{older, newer}, end, epoch, name, endCommand, endSync, destination)
		if name == "cold" {
			cold = w.loaded
		} else {
			for position, body := range cold {
				if !bytes.Equal(w.loaded[position], body) {
					t.Errorf("warm End column %v differs from the cold visit", position)
				}
			}
		}
		liveWindowFence(t, ctx, mover, end, w, "end-"+name+"-fence")
		if w.chunks != 49 || w.forgets != 0 || w.open {
			t.Fatalf("%s fence observed chunks=%d forgets=%d batch open=%t", name, w.chunks, w.forgets, w.open)
		}
		digest := sha256.New()
		for dz := int32(-3); dz <= 3; dz++ {
			for dx := int32(-3); dx <= 3; dx++ {
				digest.Write(w.loaded[[2]int32{destination[0] + dx, destination[1] + dz}])
			}
		}
		phase.WindowSHA256 = fmt.Sprintf("%x", digest.Sum(nil))
		phases = append(phases, phase)
		t.Logf("%s GOMAXPROCS=%d: Respawn %v, first column %v, all 49 acknowledged %v; observer samples=%d", name, runtime.GOMAXPROCS(0),
			time.Duration(phase.RespawnNS-phase.CommandNS), time.Duration(phase.FirstChunkNS-phase.CommandNS),
			time.Duration(phase.ReadyNS-phase.CommandNS), len(phase.Probes))
	}
	if path := os.Getenv("MCGO_GENERATED_END_REPORT"); path != "" {
		file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0644)
		if err != nil {
			t.Fatal(err)
		}
		record := struct {
			GOMAXPROCS int                 `json:"gomaxprocs"`
			Phases     []generatedEndPhase `json:"phases"`
		}{runtime.GOMAXPROCS(0), phases}
		err = json.NewEncoder(file).Encode(record)
		closeErr := file.Close()
		if err != nil || closeErr != nil {
			t.Fatalf("write End window report: %v/%v", err, closeErr)
		}
	}
}

func measureGeneratedWindow(t *testing.T, ctx context.Context, c *conformance.PlayClient, shape conformance.ChunkShape, epoch time.Time, command, name, sync string, center [2]int32) (generatedEndPhase, *liveWindowTrace) {
	t.Helper()
	phase := generatedEndPhase{CommandNS: time.Since(epoch).Nanoseconds()}
	if err := c.Command(command); err != nil {
		t.Fatal(err)
	}
	p, err := c.WaitPacket(ctx, func(p conformance.Packet) bool {
		return p.ID == server.IDPlayRespawn || p.ID == server.IDPlayDisconnect
	})
	if err != nil || p.ID != server.IDPlayRespawn {
		t.Fatalf("waiting for %s Respawn: packet %#x, error %v", name, p.ID, err)
	}
	phase.RespawnNS = time.Since(epoch).Nanoseconds()
	if got := decodeRespawnBlackbox(t, name, p.Data).dim; got != name {
		t.Fatalf("Respawn dimension = %s, want %s", got, name)
	}
	w := &liveWindowTrace{}
	if err := readLiveWindow(ctx, c, shape, w, center, nil, func(p conformance.Packet) {
		if p.ID == server.IDPlayChunkData && phase.FirstChunkNS == 0 {
			phase.FirstChunkNS = time.Since(epoch).Nanoseconds()
		}
	}); err != nil {
		t.Fatal(err)
	}
	phase.ReadyNS = time.Since(epoch).Nanoseconds()
	if len(w.events) == 0 || w.events[0] != sync || len(w.loaded) != 49 || w.chunks != 49 || w.forgets != 0 {
		t.Fatalf("%s window events=%v loaded=%d chunks=%d forgets=%d", name, w.events, len(w.loaded), w.chunks, w.forgets)
	}
	return phase, w
}

func probeGeneratedEndWindow(t *testing.T, ctx context.Context, mover *conformance.PlayClient, observers []*conformance.PlayClient, shape conformance.ChunkShape, epoch time.Time, name, command, sync string, center [2]int32) (generatedEndPhase, *liveWindowTrace) {
	t.Helper()
	type observation struct {
		probes []coldJoinProbe
		err    error
	}
	probeCtx, stop := context.WithCancel(ctx)
	defer stop()
	results := make(chan observation, len(observers))
	for _, observer := range observers {
		go func() {
			out := observation{}
			defer func() { results <- out }()
			for sequence := 0; ; sequence++ {
				probe := coldJoinProbe{Protocol: observer.Protocol(), Kind: "token", StartNS: time.Since(epoch).Nanoseconds()}
				token := fmt.Sprintf("end-window-%s-%d-%d", name, probe.Protocol, sequence)
				if out.err = coldJoinToken(ctx, observer, token, nil); out.err != nil {
					return
				}
				probe.EndNS = time.Since(epoch).Nanoseconds()
				out.probes = append(out.probes, probe)
				timer := time.NewTimer(20 * time.Millisecond)
				select {
				case <-probeCtx.Done():
					timer.Stop()
					return
				case <-timer.C:
				}
			}
		}()
	}
	phase, w := measureGeneratedWindow(t, ctx, mover, shape, epoch, command, "minecraft:the_end", sync, center)
	phase.Name = name
	// The goroutines finish one in-flight request before reporting results.
	stop()
	for range observers {
		out := <-results
		if out.err != nil || len(out.probes) == 0 {
			t.Fatalf("%s observer: %d replies, error %v", name, len(out.probes), out.err)
		}
		phase.Probes = append(phase.Probes, out.probes...)
	}
	sort.Slice(phase.Probes, func(i, j int) bool { return phase.Probes[i].StartNS < phase.Probes[j].StartNS })
	return phase, w
}
