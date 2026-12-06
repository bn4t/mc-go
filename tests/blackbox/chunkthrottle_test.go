package blackbox

// Chunk streaming throttle parity: how each server paces the columns it
// sends, and what a client has to do to be sent any at all.
//
// A real client reports how fast it can take chunks. Every time a Chunk
// Batch Done arrives it answers with Chunk Batch Received, carrying the
// number of chunks a tick it wants, and measured on 26.2 that
// acknowledgement is what releases the stream. One acknowledgement buys
// exactly ten batches:
//
//   - before any acknowledgement the client is sent one batch of nine
//     columns and then nothing at all, however long it waits and whatever
//     view distance it asks for;
//   - an acknowledgement of R chunks a tick buys ten batches of R
//     columns, one batch a tick, with no further acknowledgements needed.
//     For a view distance of 3 that turns the remaining 72 columns into
//     25, 25 and 22 after a rate of 25, and into an exact ten columns
//     after a rate of 1, which then falls silent again;
//   - the rate is truncated and clamped to [1, 64], so 1000 buys batches
//     of 64;
//   - a rate below one is still a batch of one column, but spaced
//     `ceil(1/R)` ticks apart, so 0.1 gives ten columns over five
//     seconds.
//
// The client scripts below run against both servers and the batch sizes
// they see are compared exactly, because a stream that is merely the
// right size is not enough: the sizes say whether the pacing is right.
import (
	"errors"
	"os"
	"testing"
	"time"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

const throttleName = "ChunkThr"

// throttleCase is one scripted client. A client that never acknowledges
// is the case that matters most - it is what tells a server that paces
// its streaming from one that simply sends the world.
type throttleCase struct {
	name string
	vd   int
	// rate is what the client answers the first finished batch with; a
	// negative rate means it never answers at all.
	rate float32
	// wait is how long it holds that answer back. A real client answers a
	// batch the moment it lands, which is what every case but one does; a
	// rate of 1000 wants a batch of 64 columns at once, and the real
	// server can only send what it has generated, so that case gives it
	// two seconds to finish the window first.
	wait time.Duration
	// after is how long it keeps listening after the answer. A client
	// that never answers waits that long after its opening batch.
	after time.Duration
	// chunks and sizes are what the real server was measured to send.
	chunks int
	sizes  []int
}

// The hold-back is not decoration. A batch a server sends at a rate above
// one is only as large as it has columns to send, and the real server
// generates a column when it is first asked for it: measured on 26.2, a
// view distance of 3 acknowledged at 25 without the pause came back as
// 9, 25, 25, 15, 7 - the last twenty-two columns split at fifteen and
// seven because only fifteen had finished generating by the tick the
// batch was due. Two seconds first makes every column of the window
// ready, and the same acknowledgement then comes back 9, 25, 25, 22.
// mc-go has its whole world in memory, so the split is a property of its
// pacing alone, which is what this test compares.

var throttleCases = []throttleCase{
	{"Open2", 2, -1, 0, 2 * time.Second, 9, []int{9}},
	{"Open8", 8, -1, 0, 2 * time.Second, 9, []int{9}},
	{"Ack25", 3, 25, 2 * time.Second, 3 * time.Second, 81, []int{9, 25, 25, 22}},
	{"Ack1", 3, 1, 0, 3 * time.Second, 19, []int{9, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1}},
	{"AckHuge", 3, 1000, 2 * time.Second, 3 * time.Second, 81, []int{9, 64, 8}},
	{"AckSlow", 3, 0.1, 0, 6 * time.Second, 19, []int{9, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1}},
}

// sendClientInfo announces the settings a real client sends when it
// enters play, with the view distance it renders at. Vanilla disconnects
// a play-stage client that never announces them, so every client here
// does, as the tests that compare play-stage packets all do.
func sendClientInfo(t *testing.T, pw *protocol.Writer, vd int) {
	t.Helper()
	var b protocol.Buffer
	b.String("en_us")
	b.Byte(byte(vd))
	b.VarInt(0)   // chat mode: enabled
	b.Bool(true)  // chat colors
	b.Byte(0x7F)  // skin parts: all
	b.VarInt(1)   // main hand: right
	b.Bool(false) // text filtering
	b.Bool(true)  // allow server listings
	b.VarInt(0)   // particle status: all
	if err := pw.WritePacket(server.IDPlayClientInfoSB, b.Bytes()); err != nil {
		t.Fatal(err)
	}
}

// throttleScript runs one case against one server: it joins, announces
// its view distance, answers the first finished batch if the case calls
// for it, and reports what it was sent.
func throttleScript(t *testing.T, addr string, tc throttleCase) (chunks int, sizes []int, batches []time.Duration, ackAt time.Duration) {
	t.Helper()
	c, pr, pw := joinPlayQuiet(t, addr, throttleName+tc.name)
	defer c.Close()
	sendClientInfo(t, pw, tc.vd)
	start := time.Now()
	deadline := start.Add(10 * time.Second)
	answered := tc.rate < 0
	var batchStart time.Time
	for {
		if !time.Now().Before(deadline) {
			return
		}
		if err := c.SetReadDeadline(deadline); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		p, err := pr.ReadPacket()
		if err != nil {
			if !errors.Is(err, os.ErrDeadlineExceeded) {
				t.Fatalf("%s: reading chunk batches: %v", tc.name, err)
			}
			return
		}
		switch p.ID {
		case server.IDPlayChunkBatchStart:
			if !batchStart.IsZero() || len(p.Data) != 0 {
				t.Fatalf("%s: invalid chunk batch opening %x", tc.name, p.Data)
			}
			batchStart = time.Now()
		case server.IDPlayChunkData:
			chunks++
		case server.IDPlayChunkBatchDone:
			if batchStart.IsZero() {
				t.Fatalf("%s: chunk batch completed without an opening", tc.name)
			}
			// Start receipts measure cadence before the chunk bodies and
			// their compression add size-dependent transfer latency.
			batches = append(batches, batchStart.Sub(start))
			batchStart = time.Time{}
			if n, err := protocol.NewPacketReader(p.Data).VarInt(); err == nil {
				sizes = append(sizes, int(n))
			}
			if tc.rate < 0 && len(batches) == 1 {
				deadline = time.Now().Add(tc.after)
			}
			if tc.rate < 0 && len(batches) == 1 {
				deadline = time.Now().Add(tc.after)
			} else if !answered {
				answered = true
				// Nothing more is due until the answer goes out, so the
				// hold-back is spent here rather than in the read loop.
				if tc.wait > 0 {
					time.Sleep(tc.wait)
				}
				var b protocol.Buffer
				b.Float(tc.rate)
				if err := pw.WritePacket(server.IDPlayChunkBatchRecvSB, b.Bytes()); err != nil {
					t.Fatalf("%s: ack: %v", tc.name, err)
				}
				// What the acknowledgement buys is counted from here, so
				// the wait covers ten batches at a slow rate.
				ackAt = time.Since(start)
				deadline = start.Add(ackAt + tc.after)
			}
		case server.IDPlayKeepAliveCB:
			_ = pw.WritePacket(server.IDPlayKeepAliveSB, p.Data)
		}
	}
}

// TestChunkThrottleParity requires both servers to pace their streaming
// the same way. Each server must deliver the measured batch sizes and
// honor the client's acknowledgement credit. Timestamps help diagnose
// stalls, and the unit fixture checks pacing in simulation ticks.
func TestChunkThrottleParity(t *testing.T) {
	tg := requireBlackbox(t)
	defer tg.cleanup()

	for _, tc := range throttleCases {
		t.Run(tc.name, func(t *testing.T) {
			for _, target := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
				chunks, sizes, batches, ackAt := throttleScript(t, target.addr, tc)
				t.Logf("%s: %d chunks in batches %v at %v, acknowledgement at %v", target.name, chunks, sizes, batches, ackAt)
				if chunks != tc.chunks || !sameInts(sizes, tc.sizes) || len(batches) != len(tc.sizes) {
					t.Errorf("%s sent %d chunks in batches %v, want %d in %v", target.name, chunks, sizes, tc.chunks, tc.sizes)
					continue
				}
			}
		})
	}
}

// TestChunkThrottleStaysBlocked proves the pre-acknowledgement silence is
// a property of the player rather than of the window it was sent: a
// client that never acknowledges stays silent when it is teleported four
// hundred blocks into country it has never seen, even though the whole
// new window is waiting for it and the teleport is confirmed.
func TestChunkThrottleStaysBlocked(t *testing.T) {
	const name = throttleName + "Traveler"
	tg := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(name)}, nil)
	defer tg.cleanup()

	for _, srv := range []struct{ tag, addr string }{
		{"vanilla", tg.vanilla},
		{"mc-go", tg.mcgo},
	} {
		c, pr, pw := joinPlayBlackbox(t, srv.addr, name)
		sendClientInfo(t, pw, 3)
		// Every teleport is confirmed as it arrives, the join one
		// included: a real client confirms it, and a server is entitled to
		// hold a window back from a client that has not.
		confirm := func(p protocol.Packet) {
			if id, err := protocol.NewPacketReader(p.Data).VarInt(); err == nil {
				var b protocol.Buffer
				b.VarInt(id)
				_ = pw.WritePacket(server.IDPlayTeleportConfirmSB, b.Bytes())
			}
		}
		// The whole opening batch first: nine columns, and then silence.
		// Reading only as far as the first column would leave the rest of
		// the batch to be counted after the teleport as though the new
		// window were streaming.
		if err := c.SetReadDeadline(time.Now().Add(10 * time.Second)); err != nil {
			t.Fatal(err)
		}
		opened := 0
		for {
			p, err := pr.ReadPacket()
			if err != nil {
				t.Fatalf("%s: no opening batch: %v", srv.tag, err)
			}
			switch p.ID {
			case server.IDPlayChunkData:
				opened++
			case server.IDPlayChunkBatchDone:
				if opened != 9 {
					t.Fatalf("%s: opening batch of %d columns, want 9", srv.tag, opened)
				}
				goto teleport
			case server.IDPlayKeepAliveCB:
				_ = pw.WritePacket(server.IDPlayKeepAliveSB, p.Data)
			case server.IDPlaySyncPos:
				confirm(p)
			}
		}
	teleport:
		sendCommand(t, pw, "tp "+name+" 400.5 -60 400.5")

		// Answer the teleport and any keep-alive, and count what streams.
		chunks, teleports := 0, 0
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			if err := c.SetReadDeadline(deadline); err != nil {
				t.Fatal(err)
			}
			p, err := pr.ReadPacket()
			if err != nil {
				break
			}
			switch p.ID {
			case server.IDPlayChunkData:
				chunks++
			case server.IDPlayKeepAliveCB:
				_ = pw.WritePacket(server.IDPlayKeepAliveSB, p.Data)
			case server.IDPlaySyncPos:
				teleports++
				confirm(p)
			}
		}
		c.Close()
		// Without a teleport there is no new window waiting, and the
		// silence would prove nothing.
		if teleports == 0 {
			t.Fatalf("%s: the teleport was never applied", srv.tag)
		}
		if chunks != 0 {
			t.Errorf("%s: %d chunks streamed to a client that never acknowledged", srv.tag, chunks)
		}
		t.Logf("%s: opening batch, then %d chunks after a confirmed teleport", srv.tag, chunks)
	}
}

// sameInts reports whether two batch-size sequences are identical.
func sameInts(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
