package blackbox

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/server"
)

func setStatusListingAndWait(t *testing.T, client *conformance.PlayClient, allow bool) {
	t.Helper()
	setStatusListing(t, client, allow)
	if err := client.Command("list"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	// The list response is an owner-handled receipt on the same connection.
	_, err := client.WaitPacket(ctx, func(p conformance.Packet) bool {
		if p.ID != server.IDPlaySystemChatCB {
			return false
		}
		root, err := nbt.ReadUnnamed(bytes.NewReader(p.Data))
		component, _ := root.(map[string]any)
		return err == nil && component["translate"] == "commands.list.players"
	})
	if err != nil {
		t.Fatalf("listing receipt for %s: %v", client.Username(), err)
	}
}

func TestStatusSampleWindowParity(t *testing.T) {
	const players, sampleSize, privatePlayer = 16, 12, 8
	peers := requireBlackboxCfg(t, map[string]string{
		"view-distance": "2", "simulation-distance": "2",
	}, blackboxProperties(t, "view-distance=2\nsimulation-distance=2\n"))
	defer peers.cleanup()

	anonymous := statusSampleJSON{Name: "Anonymous Player", ID: "00000000-0000-0000-0000-000000000000"}
	// The names deliberately differ from admission order.
	names := make([]string, players)
	for i := range names {
		names[i] = fmt.Sprintf("Sample%02d", i*7%players)
	}
	for _, peer := range []struct{ name, addr string }{{"vanilla", peers.vanilla}, {"mc-go", peers.mcgo}} {
		t.Run(peer.name, func(t *testing.T) {
			clients := make([]*conformance.PlayClient, 0, players)
			for _, name := range names {
				client := openStatusPlayer(t, peer.addr, name)
				setStatusListingAndWait(t, client, true)
				clients = append(clients, client)
			}
			checkSample := func(allowPrivate bool, retired int) {
				t.Helper()
				indices := make(map[statusSampleJSON]int, players)
				for i, name := range names {
					if i == retired {
						continue
					}
					entry := statusSampleJSON{Name: name, ID: server.DashUUID(server.OfflineUUID(name))}
					if i == privatePlayer && !allowPrivate {
						entry = anonymous
					}
					indices[entry] = len(indices)
				}
				validWindow := func(status statusVisibilityFields) bool {
					var entries []statusSampleJSON
					if status.Players.Online != len(indices) || status.Players.Max != 20 ||
						json.Unmarshal(status.Players.Sample, &entries) != nil || len(entries) != sampleSize {
						return false
					}
					first, last := players, -1
					var seen [players]bool
					for _, entry := range entries {
						index, ok := indices[entry]
						if !ok || seen[index] {
							return false
						}
						seen[index] = true
						first, last = min(first, index), max(last, index)
					}
					return last-first == sampleSize-1
				}
				// Allow for refresh after admission or a listing change, then
				// check every subsequent sample against the same contract.
				waitForStatusVisibility(t, peer.addr, validWindow)
				for i := 0; i < 8; i++ {
					status := waitForStatusVisibility(t, peer.addr, func(statusVisibilityFields) bool { return true })
					if !validWindow(status) {
						t.Fatalf("sample %d is outside an admission window: %s", i, status.Players.Sample)
					}
				}
			}
			checkSample(true, -1)
			// Every legal window contains this player. The selection keeps
			// the slot and substitutes the anonymous identity.
			setStatusListingAndWait(t, clients[privatePlayer], false)
			checkSample(false, -1)
			const retired = 5
			if err := clients[retired].Close(); err != nil {
				t.Fatal(err)
			}
			checkSample(false, retired)
		})
	}
}
