package blackbox

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

type statusVisibilityFields struct {
	Description        json.RawMessage `json:"description"`
	EnforcesSecureChat json.RawMessage `json:"enforcesSecureChat"`
	Players            struct {
		Max    int             `json:"max"`
		Online int             `json:"online"`
		Sample json.RawMessage `json:"sample"`
	} `json:"players"`
}

func waitForStatusVisibility(t *testing.T, addr string, match func(statusVisibilityFields) bool) statusVisibilityFields {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for {
		body := fetchStatusBody(t, addr)
		var status statusVisibilityFields
		if err := json.Unmarshal([]byte(body), &status); err != nil {
			t.Fatalf("invalid status %s: %v", body, err)
		}
		if match(status) {
			return status
		}
		if time.Now().After(deadline) {
			t.Errorf("status did not reach expected state: %s", body)
			return status
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func offlineStatusSample(name string) statusSampleJSON {
	return statusSampleJSON{Name: name, ID: server.DashUUID(offlineUUIDBlackbox(name))}
}

func checkReentryStatus(t *testing.T, addr, phase string, want ...statusSampleJSON) {
	t.Helper()
	status := waitForStatusVisibility(t, addr, func(status statusVisibilityFields) bool {
		var sample []statusSampleJSON
		if err := json.Unmarshal(status.Players.Sample, &sample); err != nil || len(sample) != len(want) {
			return false
		}
		for _, entry := range want {
			if !slices.Contains(sample, entry) {
				return false
			}
		}
		return true
	})
	t.Logf("%s Status online=%d sample=%s", phase, status.Players.Online, status.Players.Sample)
	if status.Players.Online != len(want) {
		t.Errorf("%s Status online=%d, want %d", phase, status.Players.Online, len(want))
	}
}

func openStatusPlayer(t *testing.T, addr, name string) *conformance.PlayClient {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	client, err := conformance.OpenPlay(ctx, conformance.Config{Endpoint: addr, Protocol: 776, Username: name, Timeout: 30 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return client
}

func setStatusListing(t *testing.T, client *conformance.PlayClient, allow bool) {
	t.Helper()
	var info protocol.Buffer
	info.String("en_US")
	info.Byte(2)
	info.VarInt(0)
	info.Bool(true)
	info.Byte(0x7f)
	info.VarInt(1)
	info.Bool(false)
	info.Bool(allow)
	info.VarInt(0)
	if err := client.SendPacket(server.IDPlayClientInfoSB, info.Bytes()); err != nil {
		t.Fatal(err)
	}
}

func TestStatusVisibilityParity(t *testing.T) {
	const motd = "Status Fixture"
	const viewer = "StatusViewer"
	checkHeader := func(t *testing.T, s statusVisibilityFields) {
		t.Helper()
		if string(s.Description) != `"Status Fixture"` || s.EnforcesSecureChat != nil || s.Players.Max != 20 {
			t.Errorf("status description = %s, secure-chat field = %s, max players = %d", s.Description, s.EnforcesSecureChat, s.Players.Max)
		}
	}
	checkAbsentSample := func(t *testing.T, s statusVisibilityFields) {
		t.Helper()
		if s.Players.Sample != nil {
			t.Errorf("status sample = %s, want an absent field", s.Players.Sample)
		}
	}
	for _, scenario := range []struct {
		name string
		key  string
	}{
		{"visible offline", ""},
		{"hidden", "hide-online-players"},
		{"secure online", "online-mode"},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			props := map[string]string{"motd": motd, "enforce-secure-profile": "true"}
			settings := "motd=" + motd + "\nenforce-secure-profile=true\n"
			if scenario.key != "" {
				props[scenario.key] = "true"
				settings += scenario.key + "=true\n"
			}
			tg := requireBlackboxCfg(t, props, blackboxProperties(t, settings))
			defer tg.cleanup()
			for _, target := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
				t.Run(target.name, func(t *testing.T) {
					waitForOnline := func(n int) statusVisibilityFields {
						return waitForStatusVisibility(t, target.addr, func(s statusVisibilityFields) bool { return s.Players.Online == n })
					}
					empty := waitForOnline(0)
					checkHeader(t, empty)
					checkAbsentSample(t, empty)
					if scenario.key == "online-mode" {
						return
					}
					client := openStatusPlayer(t, target.addr, viewer)
					joined := waitForOnline(1)
					if scenario.key == "hide-online-players" {
						checkAbsentSample(t, joined)
						return
					}
					anonymous := statusSampleJSON{Name: "Anonymous Player", ID: "00000000-0000-0000-0000-000000000000"}
					named := statusSampleJSON{Name: viewer, ID: server.DashUUID(server.OfflineUUID(viewer))}
					matches := func(s statusVisibilityFields, want statusSampleJSON) bool {
						var sample []statusSampleJSON
						return s.Players.Online == 1 && json.Unmarshal(s.Players.Sample, &sample) == nil && len(sample) == 1 && sample[0] == want
					}
					if !matches(joined, anonymous) {
						t.Errorf("initial sample = %s, want %+v", joined.Players.Sample, anonymous)
					}
					setStatusListing(t, client, true)
					waitForStatusVisibility(t, target.addr, func(s statusVisibilityFields) bool { return matches(s, named) })
					setStatusListing(t, client, false)
					waitForStatusVisibility(t, target.addr, func(s statusVisibilityFields) bool { return matches(s, anonymous) })
				})
			}
		})
	}
}
