package blackbox

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/server"
)

// This is the same public runner used by the standalone CLI. The harness only
// supplies an endpoint; every assertion crosses the TCP boundary, and an
// MCGO_TARGET can be another implementation without a vanilla oracle.
func TestPortableConformanceProfile(t *testing.T) {
	addr := requireMcGoOnly(t)
	report := conformance.Run(context.Background(), conformance.Config{
		Endpoint: addr, Protocol: 776, Version: "26.2", Username: "Conformance",
		Capabilities: []string{"status", "ping", "offline-login", "configuration", "malformed"},
		Timeout:      10 * time.Second,
	})
	assertPortableDeclaredPasses(t, report, 7)
}

// The exact same public profile must also accept the independently running
// vanilla oracle. It remains explicitly gated with the differential suite;
// missing Java/jar requirements skip and are not a portable-runner pass.
func TestPortableConformanceVanilla(t *testing.T) {
	runPortableConformanceOracle(t, blackboxJar(t), 776, "26.2")
}

// The independent 775 runner profile is also checked against the official
// oracle. Server admission and mixed gameplay have separate TCP regressions.
func TestPortableConformanceVanilla775(t *testing.T) {
	runPortableConformanceOracle(t, blackboxJar775(t), 775, "26.1")
}

func blackboxJar775(t *testing.T) string {
	t.Helper()
	if os.Getenv(enableProp) != "1" {
		t.Skipf("set %s=1 to run the protocol 775 vanilla oracle", enableProp)
	}
	if out, err := exec.Command("java", "-version").CombinedOutput(); err != nil {
		t.Skipf("no working java runtime (%v): %s", err, firstLine(out))
	}
	jar := os.Getenv("MCGO_VANILLA_775_JAR")
	if jar == "" {
		jar = filepath.Join("..", "..", "vanilla", "server-26.1.jar")
	}
	if _, err := os.Stat(jar); err != nil {
		t.Skipf("protocol 775 vanilla jar not found at %s: %v", jar, err)
	}
	jar, err := filepath.Abs(jar)
	if err != nil {
		t.Fatal(err)
	}
	return jar
}

func runPortableConformanceOracle(t *testing.T, jar string, protocol int32, version string) {
	t.Helper()
	port, ok := freePort()
	if !ok {
		t.Skip("loopback binds blocked in this environment")
	}
	addr, stop := startVanilla(t, jar, port)
	defer stop()
	report := conformance.Run(context.Background(), conformance.Config{
		Endpoint: addr, Protocol: protocol, Version: version, Username: "Conformance",
		Capabilities: []string{"status", "ping", "offline-login", "configuration", "malformed"}, Timeout: 10 * time.Second,
	})
	if path := os.Getenv("MCGO_CONFORMANCE_REPORT"); path != "" {
		if protocol == 775 {
			ext := filepath.Ext(path)
			base := strings.TrimSuffix(path, ext)
			if ext == "" {
				ext = ".json"
			}
			path = base + ".775" + ext
		}
		data, err := json.MarshalIndent(report, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(path, append(data, '\n'), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, result := range report.Results {
		t.Logf("%s: %s (%dms)", result.Scenario, result.Status, result.DurationMS)
	}
	assertPortableDeclaredPasses(t, report, 7)
}

// An omitted capability remains visible as unsupported. Keep smoke coverage
// explicit so an accidentally omitted declaration cannot turn a check into a
// skipped result while this test still reports success.
func assertPortableDeclaredPasses(t *testing.T, report conformance.Report, want int) {
	t.Helper()
	declared := 0
	for _, result := range report.Results {
		if result.Declared {
			declared++
			if result.Status != conformance.Pass {
				t.Errorf("%s: %s: %s", result.Scenario, result.Status, result.Detail)
			}
		} else if result.Status != conformance.Unsupported {
			t.Errorf("omitted %s: %s, want unsupported", result.Scenario, result.Status)
		}
	}
	if declared != want {
		t.Errorf("declared scenarios = %d, want %d", declared, want)
	}
	if report.ExitCode() != 0 {
		t.Errorf("report exit code = %d, want 0", report.ExitCode())
	}
}

func TestCompressionThresholdParity(t *testing.T) {
	for _, mode := range []struct {
		name, value string
		firstID     int32
		firstHex    string
	}{
		{name: "disabled", value: "-1", firstID: 2},
		{name: "every packet", value: "0", firstID: 3, firstHex: "020300"},
	} {
		t.Run(mode.name, func(t *testing.T) {
			targets := requireBlackboxCfg(t, map[string]string{"network-compression-threshold": mode.value}, func(s *server.Server) {
				applyHandshakeFixtureProperties(t, s, "network-compression-threshold="+mode.value)
			})
			defer targets.cleanup()
			for _, target := range []struct{ name, address string }{
				{"vanilla", targets.vanilla},
				{"mc-go", targets.mcgo},
			} {
				t.Run(target.name, func(t *testing.T) {
					report := conformance.Run(t.Context(), conformance.Config{
						Endpoint: target.address, Protocol: 776, Version: "26.2", Username: "CompressionWire",
						Capabilities: []string{"configuration"}, Timeout: 20 * time.Second,
					})
					assertPortableDeclaredPasses(t, report, 1)
					for _, result := range report.Results {
						if !result.Declared {
							continue
						}
						for _, event := range result.Transcript {
							if event.Direction != "clientbound" {
								continue
							}
							if event.PacketID != mode.firstID || mode.firstHex != "" && event.WireHex != mode.firstHex {
								t.Errorf("first login reply = %#x %s, want ID %#x with framing %q", event.PacketID, event.WireHex, mode.firstID, mode.firstHex)
							}
							return
						}
					}
					t.Fatal("no clientbound login packet in the transcript")
				})
			}
		})
	}
}
