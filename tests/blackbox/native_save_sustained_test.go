package blackbox

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

const (
	sustainedSaveFirstColumn = 28
	sustainedSaveWindow      = 8
	sustainedSaveSections    = 8
	sustainedSaveGenerations = 3
	sustainedSaveBurst       = 4
)

type sustainedSaveMarker struct {
	position world.Pos
	state    world.Block
}

type sustainedSaveCopy struct {
	path    string
	markers []sustainedSaveMarker
}

type sustainedSaveProbe struct {
	protocol int32
	batch    int
	index    int
	tail     bool
	startNS  int64
	endNS    int64
}

// TestSustainedNativeSaveResponsiveness writes three generations of a flat
// overworld across an Anvil region junction. Both clients remain connected
// across the saves. Copies taken immediately on return are reopened after
// the source runtime stops, so disconnect writes cannot repair the evidence.
func TestSustainedNativeSaveResponsiveness(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	dir := t.TempDir()
	source := filepath.Join(dir, "source")
	s, addr, stopServer := nativeSavePublicServer(t, source)
	var observers []*conformance.PlayClient
	for _, protocol := range []int32{775, 776} {
		client := compactSaveOpen(t, ctx, addr, protocol, fmt.Sprintf("SaveLoad%d", protocol))
		initial := client.InitialPackets()
		center, err := liveWindowCenter(initial)
		if err != nil {
			t.Fatal(err)
		}
		var trace liveWindowTrace
		if err := readLiveWindow(ctx, client, liveWindowShape(t, protocol), &trace, center, initial, nil); err != nil {
			t.Fatal(err)
		}
		observers = append(observers, client)
	}
	mixedBarrier(t, observers[0], "tick freeze")

	var states []world.Block
	for _, axis := range []string{"x", "y", "z"} {
		value, ok := world.WithProperty(world.BlockStateMust("oak_log"), "axis", axis)
		if !ok {
			t.Fatalf("oak log axis %s is unavailable", axis)
		}
		states = append(states, value)
	}
	runtime.GC()
	var copies []sustainedSaveCopy
	for generation := 1; generation <= sustainedSaveGenerations; generation++ {
		var markers []sustainedSaveMarker
		for cx := sustainedSaveFirstColumn; cx < sustainedSaveFirstColumn+sustainedSaveWindow; cx++ {
			for cz := sustainedSaveFirstColumn; cz < sustainedSaveFirstColumn+sustainedSaveWindow; cz++ {
				for section := range sustainedSaveSections {
					position := world.Pos{
						X: cx*16 + 2 + (section%4)*3,
						Y: -40 + section*16 + cz%3,
						Z: cz*16 + 2 + (section/4)*5 + (cx+cz)%4,
					}
					state := states[(cx+2*cz+section+generation)%len(states)]
					s.World().SetBlock(position, state)
					markers = append(markers, sustainedSaveMarker{position, state})
				}
			}
		}
		copied := filepath.Join(dir, fmt.Sprintf("save-%d", generation))
		if err := runSustainedNativeSave(t, ctx, generation, observers, s.SaveWorld, func() {
			copyTree(t, source, copied)
		}); err != nil {
			t.Fatal(err)
		}
		copies = append(copies, sustainedSaveCopy{copied, markers})
	}
	for _, observer := range observers {
		_ = observer.Close()
	}
	stopServer()
	for index, copied := range copies {
		checkSustainedNativeSave(t, index+1, copied, observers)
	}
}

func runSustainedNativeSave(t *testing.T, ctx context.Context, generation int, observers []*conformance.PlayClient, save func() error, copyCompleted func()) error {
	t.Helper()
	type result struct {
		probes []sustainedSaveProbe
		err    error
	}
	epoch := time.Now()
	submitted := make(chan error, len(observers))
	finished := make(chan struct{})
	results := make(chan result, len(observers))
	for _, observer := range observers {
		go func() {
			probes, err := observeSustainedNativeSave(ctx, generation, observer, epoch, submitted, finished)
			results <- result{probes, err}
		}()
	}
	var submitErr error
	for range observers {
		if err := <-submitted; err != nil {
			submitErr = err
		}
	}
	callNS := time.Since(epoch).Nanoseconds()
	var saveErr error
	if submitErr == nil {
		saveErr = save()
	}
	endNS := time.Since(epoch).Nanoseconds()
	close(finished)
	if submitErr == nil && saveErr == nil {
		copyCompleted()
	}
	var observeErr error
	for range observers {
		result := <-results
		if result.err != nil {
			observeErr = result.err
		}
		for _, probe := range result.probes {
			t.Logf("sustained_save_probe generation=%d protocol=%d batch=%d index=%d tail=%t start_ns=%d end_ns=%d",
				generation, probe.protocol, probe.batch, probe.index, probe.tail, probe.startNS, probe.endNS)
		}
	}
	if submitErr != nil || saveErr != nil || observeErr != nil {
		return fmt.Errorf("generation %d, traffic submission: %v, save: %v, observer: %v", generation, submitErr, saveErr, observeErr)
	}
	t.Logf("sustained_save gomaxprocs=%d generation=%d call_ns=%d end_ns=%d", runtime.GOMAXPROCS(0), generation, callNS, endNS)
	return nil
}

func observeSustainedNativeSave(ctx context.Context, generation int, client *conformance.PlayClient, epoch time.Time, submitted chan<- error, finished <-chan struct{}) ([]sustainedSaveProbe, error) {
	var probes []sustainedSaveProbe
	protocol := client.Protocol()
	tail := false
	for batch := 0; ; batch++ {
		count := sustainedSaveBurst
		if tail {
			count = 1
		}
		var tokens [sustainedSaveBurst]string
		var requests [sustainedSaveBurst]sustainedSaveProbe
		var sendErr error
		for index := range count {
			tokens[index] = fmt.Sprintf("sustained-save-%d-%d-%d-%d", generation, protocol, batch, index)
			requests[index] = sustainedSaveProbe{protocol: protocol, batch: batch, index: index, tail: tail, startNS: time.Since(epoch).Nanoseconds()}
			sendErr = client.Command("tellraw @s \"" + tokens[index] + "\"")
			if sendErr != nil {
				break
			}
		}
		if batch == 0 {
			submitted <- sendErr
		}
		if sendErr != nil {
			return probes, fmt.Errorf("protocol %d batch %d send: %w", protocol, batch, sendErr)
		}
		for index := range count {
			// If a later token arrives early, consume it here and fail with the
			// observed sequence number instead of waiting for a missing token.
			observed := -1
			_, err := client.WaitPacket(ctx, func(packet conformance.Packet) bool {
				for candidate, token := range tokens[:count] {
					if compactSaveLiteralToken(packet, token) {
						observed = candidate
						return true
					}
				}
				return false
			})
			if err != nil {
				return probes, fmt.Errorf("protocol %d batch %d reply %d: %w", protocol, batch, index, err)
			}
			if observed != index {
				return probes, fmt.Errorf("protocol %d batch %d reply %d, want %d", protocol, batch, observed, index)
			}
			requests[index].endNS = time.Since(epoch).Nanoseconds()
			probes = append(probes, requests[index])
		}
		if tail {
			return probes, nil
		}
		timer := time.NewTimer(10 * time.Millisecond)
		select {
		case <-finished:
			timer.Stop()
			tail = true
		case <-ctx.Done():
			timer.Stop()
			return probes, ctx.Err()
		case <-timer.C:
		}
	}
}

func checkSustainedNativeSave(t *testing.T, generation int, copied sustainedSaveCopy, observers []*conformance.PlayClient) {
	t.Helper()
	if _, err := world.ReadLevel(copied.path); err != nil {
		t.Fatalf("generation %d level: %v", generation, err)
	}
	for _, observer := range observers {
		id := server.DashUUID(server.OfflineUUID(observer.Username()))
		path := filepath.Join(copied.path, "players", "data", id+".dat")
		info, err := os.Stat(path)
		if err != nil || info.Size() == 0 {
			t.Fatalf("generation %d missing player data for %s: %v", generation, observer.Username(), err)
		}
	}
	columnCount := 0
	var regionBytes int64
	const dimension = "minecraft:overworld"
	for rx := range 2 {
		for rz := range 2 {
			path := filepath.Join(world.DimensionDir(copied.path, dimension), "region", fmt.Sprintf("r.%d.%d.mca", rx, rz))
			info, err := os.Stat(path)
			if err != nil {
				t.Fatalf("generation %d region (%d,%d): %v", generation, rx, rz, err)
			}
			columns, err := world.ReadRegionFile(path)
			if len(columns) != 16 || err != nil {
				t.Fatalf("generation %d region (%d,%d) has %d columns, want 16: %v", generation, rx, rz, len(columns), err)
			}
			for local, data := range columns {
				cx, cz := int32(rx)*32+local[0], int32(rz)*32+local[1]
				if cx < sustainedSaveFirstColumn || cx >= sustainedSaveFirstColumn+sustainedSaveWindow ||
					cz < sustainedSaveFirstColumn || cz >= sustainedSaveFirstColumn+sustainedSaveWindow || data["xPos"] != cx || data["zPos"] != cz {
					t.Fatalf("generation %d region (%d,%d) contains unexpected column (%d,%d) at %v,%v", generation, rx, rz, cx, cz, data["xPos"], data["zPos"])
				}
			}
			columnCount += len(columns)
			regionBytes += info.Size()
		}
	}
	reopened := world.New(nil, 8)
	defer reopened.Stop()
	if err := reopened.LoadDimension(copied.path, dimension, -64, 384); err != nil {
		t.Fatalf("generation %d reopened terrain: %v", generation, err)
	}
	for _, marker := range copied.markers {
		if got := reopened.GetBlock(marker.position); got != marker.state {
			t.Errorf("generation %d reopened block %v = %d, want %d", generation, marker.position, got, marker.state)
		}
	}
	t.Logf("sustained_save_readback generation=%d regions=4 columns=%d markers=%d region_bytes=%d player_files=%d",
		generation, columnCount, len(copied.markers), regionBytes, len(observers))
}
