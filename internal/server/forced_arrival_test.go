package server

import (
	"testing"

	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

func TestForcedNetherArrivalPacingAndRetarget(t *testing.T) {
	s := joinPrepTestServer(t, nil)
	sess := livePrepSession(t, s, "ForcedArrival")
	d := s.dims[dimNether]
	s.simulationAction(func() {
		// Stay inside a single owner turn, so no scheduler work can
		// supply missing terrain between the transfer and these ticks.
		s.forceLoadSet(dimNether)[chunkLong(-2, 1)] = true
		if err := s.moveToDimension(sess, d, -24, 159, 24, 0, 0, true, false, func() {}); err != nil {
			t.Fatal(err)
		}
		defer sess.cancelLivePreparationOwned()
		center := [2]int{-2, 1}
		if sess.livePreparation == nil || sess.arrivalBatch != 9 || len(sess.pending) != 9 || sess.pending[0] != center {
			t.Fatalf("arrival prefix %d, queue %v", sess.arrivalBatch, sess.pending)
		}
		for _, key := range buildLivePreparationPlan(sess, sess.liveTarget, false).facts {
			if sess.queued[key] {
				t.Fatalf("queued arrival column %v also in deferred plan", key)
			}
		}
		readPumpQueue(t, sess) // cache center
		s.chunkTickStep()
		if len(sess.sent) != 0 || len(sess.sendCh) != 0 {
			t.Fatal("unacknowledged arrival streamed terrain")
		}
		var ack protocol.Buffer
		ack.Float(2)
		s.handleChunkBatchReceived(sess, protocol.Packet{Data: ack.Bytes()})
		s.chunkTickStep()
		assertPumpBatch(t, readPumpQueue(t, sess), 2)
		if sess.arrivalBatch != 7 || !sess.sent[center] || len(sess.pending) != 7 {
			t.Fatalf("arrival after two columns: prefix %d, sent %v, pending %v", sess.arrivalBatch, sess.sent, sess.pending)
		}
		if err := s.sendWindow(sess, 40, 40); err != nil {
			t.Fatal(err)
		}
		s.chunkTickStep()
		if sess.arrivalBatch != 0 || len(sess.sendCh) != 0 || len(sess.sent) != 2 {
			t.Fatal("retarget pumped obsolete arrival columns")
		}
	})
}

func TestForcedNetherArrivalSkipsColdNeighbors(t *testing.T) {
	s := joinPrepTestServer(t, nil)
	sess := livePrepSession(t, s, "PartialArrival")
	d := s.dims[dimNether]
	provider := &scheduledPolicyProvider{}
	d.w.Stop()
	d.w = world.NewProvided(nil, 8, provider)
	s.simulationAction(func() {
		s.forceLoadSet(dimNether)[0] = true
		for x := -1; x <= 1; x++ {
			for z := -1; z <= 1; z++ {
				d.w.BaseChunk(x, z)
			}
		}
		if err := s.moveToDimension(sess, d, 8, 159, 8, 0, 0, true, false, func() {}); err != nil {
			t.Fatal(err)
		}
		defer sess.cancelLivePreparationOwned()
		if provider.calls.Load() != 9 || sess.arrivalBatch != 1 || len(sess.pending) != 1 || sess.pending[0] != ([2]int{}) {
			t.Fatalf("provider calls=%d, prefix=%d, pending=%v", provider.calls.Load(), sess.arrivalBatch, sess.pending)
		}
		sess.resetChunks()
		if sess.arrivalBatch != 0 || len(sess.pending) != 0 {
			t.Fatal("reset retained a partial arrival")
		}
	})
}
