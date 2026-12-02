package blackbox

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"mc-go/internal/server"
)

func TestStatusCountsAdmittedPlayersParity(t *testing.T) {
	peers := requireBlackboxCfg(t, map[string]string{
		"view-distance": "2", "simulation-distance": "2",
	}, blackboxProperties(t, "view-distance=2\nsimulation-distance=2\n"))
	defer peers.cleanup()

	const pendingName, admittedName = "StatusPending", "StatusAdmitted"
	named := statusSampleJSON{Name: admittedName, ID: server.DashUUID(server.OfflineUUID(admittedName))}
	anonymous := statusSampleJSON{Name: "Anonymous Player", ID: "00000000-0000-0000-0000-000000000000"}
	for _, peer := range []struct{ name, addr string }{{"vanilla", peers.vanilla}, {"mc-go", peers.mcgo}} {
		t.Run(peer.name, func(t *testing.T) {
			pending, reader, writer := loginStart(t, peer.addr, pendingName)
			defer pending.Close()
			if err := pending.SetDeadline(time.Now().Add(30 * time.Second)); err != nil {
				t.Fatal(err)
			}
			_, loginName := readLoginSuccess(t, reader, writer, peer.addr)
			if loginName != pendingName {
				t.Fatalf("login identity = %q, want %q", loginName, pendingName)
			}
			if err := writer.WritePacket(server.IDLoginAcknowledged, nil); err != nil {
				t.Fatal(err)
			}
			scanConfigForKnownPacks(t, peer.addr, reader)
			sendKnownPacks(t, writer, "26.2")
			for {
				packet, err := reader.ReadPacket()
				if err != nil {
					t.Fatalf("configuration: %v", err)
				}
				if packet.ID == server.IDConfigFinish {
					if len(packet.Data) != 0 {
						t.Fatalf("configuration finish body = %x", packet.Data)
					}
					break
				}
			}

			empty := fetchStatus(t, peer.addr)
			if empty.Players.Online != 0 || len(empty.Players.Sample) != 0 {
				t.Errorf("status with held Configuration = %+v, want zero players", empty.Players)
			}

			admitted := openStatusPlayer(t, peer.addr, admittedName)
			setStatusListingAndWait(t, admitted, true)
			checkSample := func(stage string, want ...statusSampleJSON) {
				t.Helper()
				// Wait for the changed sample so the count comes from a
				// response that has observed the Play transition.
				status := waitForStatusVisibility(t, peer.addr, func(status statusVisibilityFields) bool {
					var got []statusSampleJSON
					if json.Unmarshal(status.Players.Sample, &got) != nil || len(got) != len(want) {
						return false
					}
					for _, item := range want {
						if !slices.Contains(got, item) {
							return false
						}
					}
					return true
				})
				if status.Players.Online != len(want) || status.Players.Max != 20 {
					t.Errorf("%s count = %d/%d, want %d/20", stage, status.Players.Online, status.Players.Max, len(want))
				}
			}
			checkSample("one admitted and one held", named)

			if err := writer.WritePacket(server.IDConfigFinishAck, nil); err != nil {
				t.Fatal(err)
			}
			drainToJoinBlackbox(t, peer.addr, reader)
			checkSample("both admitted", named, anonymous)
			if err := pending.Close(); err != nil {
				t.Fatal(err)
			}
			checkSample("second player disconnected", named)
		})
	}
}
