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

// TestNativeSaveResponsiveness measures public SaveWorld with two live TCP
// clients. It verifies an artifact copy taken before disconnect or shutdown.
// Deadlines guard liveness. Overlap and elapsed times are observations.
func TestNativeSaveResponsiveness(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	source := filepath.Join(t.TempDir(), "source")
	s, addr, stopServer := nativeSavePublicServer(t, source)
	var observers []*conformance.PlayClient
	for _, number := range []int32{775, 776} {
		client := compactSaveOpen(t, ctx, addr, number, fmt.Sprintf("SaveProbe%d", number))
		initial := client.InitialPackets()
		center, err := liveWindowCenter(initial)
		if err != nil {
			t.Fatal(err)
		}
		var trace liveWindowTrace
		if err := readLiveWindow(ctx, client, liveWindowShape(t, number), &trace, center, initial, nil); err != nil {
			t.Fatal(err)
		}
		observers = append(observers, client)
	}

	editor := observers[0]
	mixedBarrier(t, editor, "tick freeze")
	type edit struct {
		position world.Pos
		state    world.Block
	}
	var edits []edit
	for x := range 4 {
		for z := range 4 {
			at := world.Pos{X: 8 + 16*x, Y: 40, Z: 8 + 16*z}
			axis := "x"
			if (x+z)%2 != 0 {
				axis = "z"
			}
			if err := editor.Command(fmt.Sprintf("setblock %d %d %d minecraft:oak_log[axis=%s]", at.X, at.Y, at.Z, axis)); err != nil {
				t.Fatal(err)
			}
			want, ok := world.WithProperty(world.BlockStateMust("oak_log"), "axis", axis)
			if !ok {
				t.Fatalf("fixture has no oak log state for axis %s", axis)
			}
			edits = append(edits, edit{at, want})
		}
	}
	if err := compactSaveFence(ctx, editor, "native-save-seed", nil); err != nil {
		t.Fatal(err)
	}
	for _, item := range edits {
		if got := s.World().GetBlock(item.position); got != item.state {
			t.Fatalf("fixture block %v = %d, want %d", item.position, got, item.state)
		}
	}

	type observation struct {
		probes []coldJoinProbe
		err    error
	}
	runtime.GC()
	epoch := time.Now()
	submitted := make(chan error, len(observers))
	stopProbes := make(chan struct{})
	results := make(chan observation, len(observers))
	for _, client := range observers {
		go func() {
			probes, err := observeNativeSave(ctx, client, epoch, submitted, stopProbes)
			results <- observation{probes, err}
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
		saveErr = s.SaveWorld()
	}
	completeNS := time.Since(epoch).Nanoseconds()
	close(stopProbes)
	for range observers {
		result := <-results
		if result.err != nil {
			t.Errorf("observer traffic: %v", result.err)
		}
		for _, p := range result.probes {
			t.Logf("save_probe protocol=%d start_ns=%d end_ns=%d", p.Protocol, p.StartNS, p.EndNS)
		}
	}
	if submitErr != nil || saveErr != nil {
		t.Fatalf("traffic submission: %v, SaveWorld: %v", submitErr, saveErr)
	}
	if t.Failed() {
		return
	}

	// Snapshot the files while the original clients are still connected.
	copied := filepath.Join(t.TempDir(), "copy")
	copyTree(t, source, copied)
	if _, err := world.ReadLevel(copied); err != nil {
		t.Fatal(err)
	}
	for _, client := range observers {
		id := server.DashUUID(server.OfflineUUID(client.Username()))
		file := filepath.Join(copied, "players", "data", id+".dat")
		info, err := os.Stat(file)
		if err != nil || info.Size() == 0 {
			t.Fatalf("missing or empty saved player data for %s: %v", client.Username(), err)
		}
	}
	region := filepath.Join(world.DimensionDir(copied, "minecraft:overworld"), "region", "r.0.0.mca")
	regionInfo, err := os.Stat(region)
	if err != nil {
		t.Fatal(err)
	}
	columns, err := world.ReadRegionFile(region)
	if err != nil || len(columns) != len(edits) {
		t.Fatalf("saved region has %d columns, want %d: %v", len(columns), len(edits), err)
	}
	for _, item := range edits {
		key := [2]int32{int32(item.position.X >> 4), int32(item.position.Z >> 4)}
		if columns[key] == nil {
			t.Errorf("saved region missing column %v", key)
		}
	}
	for _, client := range observers {
		client.Close()
	}
	stopServer()
	restarted, restartAddr, _ := nativeSavePublicServer(t, copied)
	compactSaveOpen(t, ctx, restartAddr, 776, observers[1].Username())
	for _, item := range edits {
		if got := restarted.World().GetBlock(item.position); got != item.state {
			t.Errorf("restarted block %v = %d, want %d", item.position, got, item.state)
		}
	}
	t.Logf("native_save gomaxprocs=%d call_ns=%d end_ns=%d columns=%d region_bytes=%d",
		runtime.GOMAXPROCS(0), callNS, completeNS, len(columns), regionInfo.Size())
}

func observeNativeSave(ctx context.Context, client *conformance.PlayClient, epoch time.Time, submitted chan<- error, stop <-chan struct{}) ([]coldJoinProbe, error) {
	var probes []coldJoinProbe
	for index := 0; ; index++ {
		token := fmt.Sprintf("native-save-%d-%d", client.Protocol(), index)
		probe := coldJoinProbe{Protocol: client.Protocol(), StartNS: time.Since(epoch).Nanoseconds()}
		err := client.Command("tellraw @s \"" + token + "\"")
		if index == 0 {
			submitted <- err
		}
		if err != nil {
			return probes, err
		}
		_, err = client.WaitPacket(ctx, func(p conformance.Packet) bool {
			return compactSaveLiteralToken(p, token)
		})
		if err != nil {
			return probes, err
		}
		probe.EndNS = time.Since(epoch).Nanoseconds()
		probes = append(probes, probe)
		timer := time.NewTimer(20 * time.Millisecond)
		select {
		case <-stop:
			timer.Stop()
			return probes, nil
		case <-timer.C:
			select {
			case <-stop:
				return probes, nil
			default:
			}
		}
	}
}
