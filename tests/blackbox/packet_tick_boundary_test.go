package blackbox

import (
	"bytes"
	"context"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func suggestionRequest(tx int32) []byte {
	var b protocol.Buffer
	b.VarInt(tx)
	b.String("/list xyz")
	return b.Bytes()
}

// awaitPacketTick returns once the server has handled every gameplay packet
// that peer sent before it. A command reply does not show that, because
// commands do not wait for the tick. The next tick is a full period away.
func awaitPacketTick(t *testing.T, peer *conformance.PlayClient) {
	t.Helper()
	const tx = 0x7ac3
	if err := peer.SendPacket(server.IDPlayCommandSuggestionSB, suggestionRequest(tx)); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	want := protocol.AppendVarInt(nil, tx)
	if _, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool {
		return p.ID == server.IDPlayCommandSuggestionsCB && bytes.HasPrefix(p.Data, want)
	}); err != nil {
		t.Fatalf("waiting for queued packets: %v", err)
	}
}

// Vanilla 26.2 queues gameplay packets and handles them all directly before
// the next tick. Ping requests are answered on arrival and commands run
// between ticks. A slow tick rate makes the packet order show which is which.
func TestPlayPacketTickBoundaryParity(t *testing.T) {
	const name = "TickBoundary"
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(name)}, func(s *server.Server) {
		s.SetOpLevel(name, 4)
	})
	defer targets.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.addr, name)
			capturePlayCommand(t, peer, "tick rate 5")
			defer capturePlayCommand(t, peer, "tick rate 20")
			next := func(ids ...int32) conformance.Packet {
				t.Helper()
				ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
				defer cancel()
				p, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool {
					for _, id := range ids {
						if p.ID == id {
							return true
						}
					}
					return false
				})
				if err != nil {
					t.Fatal(err)
				}
				return p
			}

			// One second of requests spans five ticks. Replies handled on
			// arrival would alternate with the pongs, giving one run each.
			const requests = 100
			sent := make(chan error, 1)
			go func() {
				for i := range int32(requests) {
					var ping protocol.Buffer
					ping.Long(int64(i))
					err := peer.SendPacket(server.IDPlayCommandSuggestionSB, suggestionRequest(i))
					if err == nil {
						err = peer.SendPacket(server.IDPlayPingRequestSB, ping.Bytes())
					}
					if err != nil {
						sent <- err
						return
					}
					time.Sleep(10 * time.Millisecond)
				}
				sent <- nil
			}()
			var suggestions, pongs int32
			var last int32
			runs, longest, run := 0, 0, 0
			for suggestions < requests || pongs < requests {
				p := next(server.IDPlayCommandSuggestionsCB, server.IDPlayPongResponseCB)
				r := protocol.NewPacketReader(p.Data)
				if p.ID == server.IDPlayPongResponseCB {
					if id, err := r.Long(); err != nil || id != int64(pongs) {
						t.Fatalf("pong %d, want %d: %v", id, pongs, err)
					}
					pongs++
				} else {
					if tx, err := r.VarInt(); err != nil || tx != suggestions {
						t.Fatalf("suggestion %d, want %d: %v", tx, suggestions, err)
					}
					suggestions++
					if last != p.ID {
						runs, run = runs+1, 0
					}
					run++
					longest = max(longest, run)
				}
				last = p.ID
			}
			if err := <-sent; err != nil {
				t.Fatal(err)
			}
			t.Logf("runs=%d longest=%d", runs, longest)
			if runs < 3 || runs > 12 || longest < 10 {
				t.Errorf("%d suggestion runs, longest %d, want one run per tick", runs, longest)
			}

			// The command follows the request on the same connection but
			// overtakes it unless a tick falls between the two.
			const rounds = 12
			first := 0
			for i := range int32(rounds) {
				time.Sleep(time.Duration(17*i%100) * time.Millisecond)
				if err := peer.SendPacket(server.IDPlayCommandSuggestionSB, suggestionRequest(1000+i)); err != nil {
					t.Fatal(err)
				}
				if err := peer.Command("list"); err != nil {
					t.Fatal(err)
				}
				a := next(server.IDPlayCommandSuggestionsCB, server.IDPlaySystemChatCB)
				b := next(server.IDPlayCommandSuggestionsCB, server.IDPlaySystemChatCB)
				if a.ID == b.ID {
					t.Fatalf("round %d replies %#x twice", i, a.ID)
				}
				if a.ID == server.IDPlaySystemChatCB {
					first++
				}
			}
			t.Logf("commands ahead=%d of %d", first, rounds)
			if first < rounds*2/3 {
				t.Errorf("command ran first in %d of %d rounds", first, rounds)
			}
		})
	}
}

// A packet still waiting for its tick is lost when its connection closes.
func TestPlayPacketDisconnectBeforeTickParity(t *testing.T) {
	const admin, leaver = "BoundaryAdmin", "BoundaryLeaver"
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(admin)}, func(s *server.Server) {
		s.SetOpLevel(admin, 4)
	})
	defer targets.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			host := openChatTestPeer(t, target.addr, admin)
			// Select a slot, leave, and read the saved slot after a new join.
			slot := func(selected byte, handled bool) byte {
				t.Helper()
				peer := openChatTestPeer(t, target.addr, leaver)
				capturePlayCommand(t, host, "tick rate 1")
				// The first tick can still arrive on the old schedule. Two
				// receipts leave the next one a second away.
				awaitPacketTick(t, peer)
				awaitPacketTick(t, peer)
				if err := peer.SendPacket(server.IDPlayHeldChangeSB, []byte{0, selected}); err != nil {
					t.Fatal(err)
				}
				if handled {
					awaitPacketTick(t, peer)
				}
				_ = peer.Close()
				capturePlayCommand(t, host, "tick rate 20")
				time.Sleep(500 * time.Millisecond)
				peer = openChatTestPeer(t, target.addr, leaver)
				defer func() { _ = peer.Close(); time.Sleep(500 * time.Millisecond) }()
				for _, p := range capturePlayCommand(t, host, "data get entity "+leaver+" SelectedItemSlot") {
					// The queried value follows the name and its hover text.
					if i := bytes.LastIndexAny(p.Data, "012345678"); i >= 0 && bytes.Contains(p.Data, []byte("commands.data.entity.query")) {
						return p.Data[i] - '0'
					}
				}
				t.Fatal("no selected slot in reply")
				return 0
			}
			if got := slot(3, true); got != 3 {
				t.Fatalf("slot %d after its tick, want 3", got)
			}
			if got := slot(5, false); got != 3 {
				t.Errorf("slot %d after an early disconnect, want 3", got)
			}
		})
	}
}
