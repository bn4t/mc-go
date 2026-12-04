//go:build blackbox

package blackbox

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

type weatherSaveProbeState struct {
	clear, rain, thunder int32
	raining, thundering  int8
}

type weatherSaveProbeEvent struct {
	reason byte
	bits   uint32
}

// TestNativeWeatherSaveRoundTripParity pins typed world weather and its
// initial Play projection in both directions of a native save handoff.
func TestNativeWeatherSaveRoundTripParity(t *testing.T) {
	if os.Getenv(targetProp) != "" {
		t.Skip("weather handoff requires an embedded Go server and native world copies")
	}
	jar := blackboxJar(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancel()
	const sourcePlayer = "WeatherSource"
	const coldPlayer = "WeatherCold"
	startOfficial := func(dir string) (string, func()) {
		port, ok := freePort()
		if !ok {
			t.Skip("loopback binds unavailable")
		}
		return startVanillaInDir(t, jar, port, map[string]string{"view-distance": "2", "simulation-distance": "2"},
			map[string]string{"ops.json": opsJSONFor(sourcePlayer, coldPlayer)}, dir)
	}
	freeze := func(client *conformance.PlayClient) (*movingBorderDriver, int64) {
		d := &movingBorderDriver{t: t, ctx: ctx, client: client}
		movingBorderReply(t, d.command("tick freeze"), "commands.tick.status.frozen")
		return d, d.age()
	}

	source := t.TempDir()
	addr, stopOfficial := startOfficial(source)
	producer := compactSaveOpen(t, ctx, addr, 776, sourcePlayer)
	d, age := freeze(producer)
	worldDir := filepath.Join(source, "world")
	saveOfficial := func(mode, duration string, want weatherSaveProbeState) {
		movingBorderReply(t, d.command("weather "+mode+" "+duration), "commands.weather.set."+mode)
		movingBorderReply(t, d.command("save-all flush"), "commands.save.success")
		d.expectAge(age)
		got := recordWeatherSaveProbe(t, "official frozen "+mode, worldDir)
		if got != want {
			t.Fatalf("official /weather %s %s saved %+v, want %+v", mode, duration, got, want)
		}
	}
	copyOfficial := func(mode string) string {
		copyDir := filepath.Join(t.TempDir(), "world")
		copyVerifiedNormalColdWorld(t, worldDir, copyDir, "completed official "+mode)
		return copyDir
	}
	clearState := weatherSaveProbeState{clear: 17011}
	rainState := weatherSaveProbeState{rain: 19001, thunder: 19001, raining: 1}
	thunderState := weatherSaveProbeState{rain: 26003, thunder: 26003, raining: 1, thundering: 1}
	saveOfficial("clear", "17011t", clearState)
	saveOfficial("rain", "19001t", rainState)
	rainWorld := copyOfficial("rain")
	saveOfficial("thunder", "26003t", thunderState)
	thunderWorld := copyOfficial("thunder")
	_ = producer.Close()
	stopOfficial()

	observeOfficialCold := func(label, completedWorld string) []weatherSaveProbeEvent {
		instance := t.TempDir()
		copyVerifiedNormalColdWorld(t, completedWorld, filepath.Join(instance, "world"), label)
		address, stop := startOfficial(instance)
		defer stop()
		c := compactSaveOpen(t, ctx, address, 776, coldPlayer)
		defer c.Close()
		return recordWeatherHeaderProbe(t, label, c)
	}
	officialRain := observeOfficialCold("cold official rain", rainWorld)
	officialThunder := observeOfficialCold("cold official thunder", thunderWorld)
	requireWeatherHeaderProbe(t, "cold official rain", officialRain, 0)
	requireWeatherHeaderProbe(t, "cold official thunder", officialThunder, 1)

	goWorld := filepath.Join(t.TempDir(), "world")
	copyVerifiedNormalColdWorld(t, rainWorld, goWorld, "native rain to cold Go")
	s, addr, stopGo := nativeSavePublicServer(t, goWorld)
	defer stopGo()
	goClient := compactSaveOpen(t, ctx, addr, 776, coldPlayer)
	defer goClient.Close()
	goRain := recordWeatherHeaderProbe(t, "cold Go from official rain", goClient)
	if !slices.Equal(goRain, officialRain) {
		t.Errorf("cold Go rain header %+v, want official %+v", goRain, officialRain)
	}
	d, age = freeze(goClient)
	writeGo := func(mode, duration string, want weatherSaveProbeState) {
		movingBorderReply(t, d.command("weather "+mode+" "+duration), "commands.weather.set."+mode)
		if err := s.SaveWorld(); err != nil {
			t.Fatal(err)
		}
		d.expectAge(age)
		got := recordWeatherSaveProbe(t, "Go public SaveWorld after "+mode+" command", goWorld)
		if got != want {
			t.Errorf("Go /weather %s %s saved %+v, want %+v", mode, duration, got, want)
		}
	}
	writeGo("clear", "17011t", clearState)
	writeGo("thunder", "26003t", thunderState)
	completedGo := filepath.Join(t.TempDir(), "world")
	copyVerifiedNormalColdWorld(t, goWorld, completedGo, "completed Go thunder")
	_ = goClient.Close()
	stopGo()
	fromGo := observeOfficialCold("cold official from Go thunder", completedGo)
	if !slices.Equal(fromGo, officialThunder) {
		t.Errorf("cold official from Go thunder header %+v, want official %+v", fromGo, officialThunder)
	}
}

func recordWeatherSaveProbe(t *testing.T, label, worldDir string) weatherSaveProbeState {
	t.Helper()
	path := filepath.Join(worldDir, "data", "minecraft", "weather.dat")
	file, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	zr, err := gzip.NewReader(bytes.NewReader(file))
	if err != nil {
		t.Fatalf("weather gzip %s: %v", path, err)
	}
	raw, readErr := io.ReadAll(zr)
	closeErr := zr.Close()
	if readErr != nil || closeErr != nil {
		t.Fatalf("weather gzip %s read: %v close: %v", path, readErr, closeErr)
	}
	reader := bytes.NewReader(raw)
	name, value, err := nbt.ReadNamed(reader)
	root, _ := value.(map[string]any)
	data, _ := root["data"].(map[string]any)
	clear, clearOK := data["clear_weather_time"].(int32)
	rain, rainOK := data["rain_time"].(int32)
	thunder, thunderOK := data["thunder_time"].(int32)
	raining, rainingOK := data["raining"].(int8)
	thundering, thunderingOK := data["thundering"].(int8)
	if name != "" || err != nil || reader.Len() != 0 || root["DataVersion"] != int32(world.DataVersion26_2) ||
		!clearOK || !rainOK || !thunderOK || !rainingOK || !thunderingOK || raining < 0 || raining > 1 || thundering < 0 || thundering > 1 {
		t.Fatalf("weather %s has invalid native schema: name=%q data=%#v trailing=%d error=%v", path, name, root, reader.Len(), err)
	}
	state := weatherSaveProbeState{clear: clear, rain: rain, thunder: thunder, raining: raining, thundering: thundering}
	t.Logf("%s weather SHA-256 %x, DataVersion=%d typed state=%+v", label, sha256.Sum256(file), world.DataVersion26_2, state)
	return state
}

func recordWeatherHeaderProbe(t *testing.T, label string, client *conformance.PlayClient) []weatherSaveProbeEvent {
	t.Helper()
	var events []weatherSaveProbeEvent
	for _, p := range client.InitialPackets() {
		if p.ID != server.IDPlayGameEvent {
			continue
		}
		r := protocol.NewPacketReader(p.Data)
		reason, reasonErr := r.Byte()
		value, valueErr := r.Float()
		if reasonErr != nil || valueErr != nil || r.Remaining() != 0 {
			t.Fatalf("%s invalid Game Event %x: %v / %v", label, p.Data, reasonErr, valueErr)
		}
		switch reason {
		case 1, 2, 7, 8:
			bits := math.Float32bits(value)
			t.Logf("%s pre-chunk Game Event reason=%d value=%g bits=%08x", label, reason, value, bits)
			events = append(events, weatherSaveProbeEvent{reason: reason, bits: bits})
		case 13:
			t.Logf("%s measured %d weather events before chunk wait", label, len(events))
			return events
		}
	}
	t.Fatalf("%s missing chunk wait event in completed initial Play", label)
	return nil
}

func requireWeatherHeaderProbe(t *testing.T, label string, got []weatherSaveProbeEvent, thunder float32) {
	t.Helper()
	want := []weatherSaveProbeEvent{
		{reason: 1, bits: 0},
		{reason: 7, bits: math.Float32bits(1)},
		{reason: 8, bits: math.Float32bits(thunder)},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("%s weather header %+v, want %+v", label, got, want)
	}
}
