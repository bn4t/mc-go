//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

type staticBorderSaveSentinel struct {
	x, z, diameter          float64
	warnDistance, warnTicks int32
}

func (b staticBorderSaveSentinel) commands() []string {
	return []string{
		fmt.Sprintf("worldborder center %g %g", b.x, b.z),
		fmt.Sprintf("worldborder set %g", b.diameter),
		fmt.Sprintf("worldborder warning distance %d", b.warnDistance),
	}
}

func checkStaticBorderSaveJoin(t *testing.T, client *conformance.PlayClient, want staticBorderSaveSentinel) {
	t.Helper()
	var packet conformance.Packet
	for _, initial := range client.InitialPackets() {
		if initial.ID == server.IDPlayInitializeBorder {
			packet = initial
			break
		}
	}
	if packet.ID != server.IDPlayInitializeBorder {
		packet = mixedWait(t, client, func(p conformance.Packet) bool {
			return p.ID == server.IDPlayInitializeBorder
		})
	}
	r := protocol.NewPacketReader(packet.Data)
	x, xErr := r.Double()
	z, zErr := r.Double()
	oldSize, oldErr := r.Double()
	newSize, newErr := r.Double()
	lerp, lerpErr := r.VarLong()
	boundary, boundaryErr := r.VarInt()
	warning, warningErr := r.VarInt()
	warningTime, warningTimeErr := r.VarInt()
	if xErr != nil || zErr != nil || oldErr != nil || newErr != nil || lerpErr != nil || boundaryErr != nil || warningErr != nil || warningTimeErr != nil || r.Remaining() != 0 {
		t.Fatalf("malformed Initialize Border body %x", packet.Data)
	}
	got := staticBorderSaveSentinel{x: x, z: z, diameter: newSize, warnDistance: warning, warnTicks: warningTime}
	if got != want || oldSize != want.diameter || lerp != 0 {
		t.Errorf("Initialize Border = %+v, old diameter %g, lerp %d, want %+v and a static diameter", got, oldSize, lerp, want)
	}
	const wantBoundary = 29999984
	if boundary != wantBoundary {
		t.Errorf("Initialize Border boundary = %d, want %d", boundary, wantBoundary)
	}
}

func checkStaticBorderSaveFiles(t *testing.T, world string, overworld staticBorderSaveSentinel) {
	t.Helper()
	defaultBorder := staticBorderSaveSentinel{diameter: 59999968, warnDistance: 5, warnTicks: 300}
	for _, dim := range []struct {
		name string
		want staticBorderSaveSentinel
	}{
		{"overworld", overworld},
		{"the_nether", defaultBorder},
		{"the_end", defaultBorder},
	} {
		path := filepath.Join(world, "dimensions", "minecraft", dim.name, "data", "minecraft", "world_border.dat")
		file, err := os.Open(path)
		if err != nil {
			t.Error(err)
			continue
		}
		decoded, err := readGzipNBTBlackbox(file)
		_ = file.Close()
		if err != nil {
			t.Errorf("decode %s: %v", path, err)
			continue
		}
		root, _ := decoded.(map[string]any)
		if version := root["DataVersion"]; version != int32(4903) {
			t.Errorf("%s DataVersion = %T(%v), want int32(4903)", path, version, version)
		}
		got, _ := root["data"].(map[string]any)
		want := map[string]any{
			"center_x": dim.want.x, "center_z": dim.want.z,
			"size": dim.want.diameter, "lerp_target": dim.want.diameter, "lerp_time": int64(0),
			"warning_blocks": dim.want.warnDistance, "warning_time": dim.want.warnTicks,
			"damage_per_block": float64(0.2), "safe_zone": float64(5),
		}
		if len(got) != len(want) {
			t.Errorf("%s contains %d data fields, want %d", path, len(got), len(want))
		}
		for key, value := range want {
			if actual := got[key]; actual != value {
				t.Errorf("%s data.%s = %T(%v), want %T(%v)", path, key, actual, actual, value, value)
			}
		}
	}
}

// TestWorldBorderNativeSaveParity covers a static diameter, including the
// stationary lerp fields in the save and the join packet. A running border
// interpolation needs a separate test for tick progression and resume.
func TestWorldBorderNativeSaveParity(t *testing.T) {
	jar := blackboxJar(t)
	port, ok := freePort()
	if !ok {
		t.Skip("loopback binds blocked in this environment")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	vanillaBorder := staticBorderSaveSentinel{x: -23.25, z: 31.75, diameter: 4096, warnDistance: 13, warnTicks: 300}
	mcgoBorder := staticBorderSaveSentinel{x: 48.75, z: -61.25, diameter: 6144, warnDistance: 19, warnTicks: 45}
	vanillaDir := t.TempDir()
	addr, say, wait := vanillaConsole(t, jar, port, nil, nil, vanillaDir)
	for _, command := range vanillaBorder.commands() {
		say(command)
	}
	client := compactSaveOpen(t, ctx, addr, 776, "BorderSource")
	t.Run("vanilla source wire", func(t *testing.T) { checkStaticBorderSaveJoin(t, client, vanillaBorder) })
	_ = client.Close()
	say("save-all flush")
	say("stop")
	if code := wait(); code != 0 {
		t.Fatalf("vanilla setup exited %d:\n%s", code, vanillaLogTailText(vanillaDir))
	}
	vanillaWorld := filepath.Join(vanillaDir, "world")
	t.Run("vanilla source files", func(t *testing.T) { checkStaticBorderSaveFiles(t, vanillaWorld, vanillaBorder) })

	mcgoWorld := filepath.Join(t.TempDir(), "world")
	cpWorld(t, vanillaWorld, mcgoWorld)
	s, addr, stop := nativeSavePublicServer(t, mcgoWorld)
	client = compactSaveOpen(t, ctx, addr, 776, "BorderEditor")
	t.Run("mc-go reads vanilla", func(t *testing.T) { checkStaticBorderSaveJoin(t, client, vanillaBorder) })
	// A different live tuple guards the reverse leg against a stale source file.
	for _, command := range mcgoBorder.commands() {
		mixedBarrier(t, client, command)
	}
	mixedBarrier(t, client, "worldborder warning time 2.25s")
	mixedBarrier(t, client, "worldborder set NaN")
	mixedBarrier(t, client, "worldborder set 0.5")
	mixedBarrier(t, client, "worldborder add -6144")
	mixedBarrier(t, client, "worldborder damage amount NaN")
	observer := compactSaveOpen(t, ctx, addr, 776, "BorderObserver")
	t.Run("mc-go edited wire", func(t *testing.T) { checkStaticBorderSaveJoin(t, observer, mcgoBorder) })
	if err := s.SaveWorld(); err != nil {
		t.Fatal(err)
	}
	readbackDir := t.TempDir()
	readbackWorld := filepath.Join(readbackDir, "world")
	cpWorld(t, mcgoWorld, readbackWorld)
	_ = observer.Close()
	_ = client.Close()
	stop()
	t.Run("mc-go files", func(t *testing.T) { checkStaticBorderSaveFiles(t, readbackWorld, mcgoBorder) })

	t.Run("vanilla reads mc-go", func(t *testing.T) {
		port, ok := freePort()
		if !ok {
			t.Fatal("no loopback port for vanilla readback")
		}
		addr, stop := startVanillaInDir(t, jar, port, nil, nil, readbackDir)
		defer stop()
		client := compactSaveOpen(t, ctx, addr, 776, "BorderReadback")
		defer client.Close()
		checkStaticBorderSaveJoin(t, client, mcgoBorder)
	})
}
