package blackbox

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/server"
)

func TestStatusSampleRefreshParity(t *testing.T) {
	peers := requireBlackboxCfg(t, map[string]string{
		"view-distance": "2", "simulation-distance": "2",
	}, blackboxProperties(t, "view-distance=2\nsimulation-distance=2\n"))
	defer peers.cleanup()

	names := []string{"RefreshOne", "RefreshTwo", "RefreshThree", "RefreshFour"}
	anonymous := statusSampleJSON{Name: "Anonymous Player", ID: "00000000-0000-0000-0000-000000000000"}
	want := make([]statusSampleJSON, len(names))
	for i, name := range names {
		want[i] = statusSampleJSON{Name: name, ID: server.DashUUID(server.OfflineUUID(name))}
	}
	containsPlayers := func(status statusVisibilityFields, entries []statusSampleJSON) bool {
		var sample []statusSampleJSON
		if status.Players.Online != len(entries) ||
			json.Unmarshal(status.Players.Sample, &sample) != nil || len(sample) != len(entries) {
			return false
		}
		for _, entry := range entries {
			if !slices.Contains(sample, entry) {
				return false
			}
		}
		return true
	}
	for _, peer := range []struct{ name, addr string }{{"vanilla", peers.vanilla}, {"mc-go", peers.mcgo}} {
		t.Run(peer.name, func(t *testing.T) {
			players := make([]*conformance.PlayClient, 0, len(names))
			for _, name := range names {
				client := openStatusPlayer(t, peer.addr, name)
				setStatusListingAndWait(t, client, true)
				players = append(players, client)
			}
			first := waitForStatusVisibility(t, peer.addr, func(status statusVisibilityFields) bool {
				return containsPlayers(status, want)
			})

			// A short burst may straddle a refresh. It must reuse the order
			// across requests within a generation.
			previous := string(first.Players.Sample)
			changes := 0
			for i := 0; i < 16; i++ {
				status := waitForStatusVisibility(t, peer.addr, func(statusVisibilityFields) bool { return true })
				if !containsPlayers(status, want) {
					t.Fatalf("sample membership changed during steady play: %s", status.Players.Sample)
				}
				if order := string(status.Players.Sample); order != previous {
					changes++
					previous = order
				}
			}
			if changes > 1 {
				t.Errorf("sample order changed %d times in one status burst", changes)
			}

			held, reader, writer := client(t, peer.addr)
			defer held.Close()
			if err := held.SetDeadline(time.Now().Add(20 * time.Second)); err != nil {
				t.Fatal(err)
			}
			if err := handshake(writer, server.NextStatus); err != nil {
				t.Fatal(err)
			}
			setStatusListingAndWait(t, players[0], false)
			updated := slices.Clone(want)
			updated[0] = anonymous
			waitForStatusVisibility(t, peer.addr, func(status statusVisibilityFields) bool {
				return containsPlayers(status, updated)
			})
			if err := writer.WritePacket(server.IDStatusRequest, nil); err != nil {
				t.Fatal(err)
			}
			var earlier statusVisibilityFields
			if err := json.Unmarshal([]byte(readStatusResponseBody(t, reader, peer.addr)), &earlier); err != nil {
				t.Fatal(err)
			}
			if !containsPlayers(earlier, want) {
				t.Errorf("held handshake saw changed roster: %s", earlier.Players.Sample)
			}
		})
	}
}
