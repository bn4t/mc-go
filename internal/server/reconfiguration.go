package server

import (
	"errors"
	"net"
	"sync"
	"time"

	"mc-go/internal/protocol"
)

// playReconfiguration keeps the last committed persistent cut while the
// connection has no admitted player. The reader performs the return handshake.
type playReconfiguration struct {
	saved         playerPersist
	mu            sync.Mutex
	automatic     bool
	resetChat     bool
	returning     bool
	closed        bool
	cookieRequest *javaCookieRequest
}

func (s *Server) handleUnexpectedConfigurationAcknowledgment(sess *Session, packet protocol.Packet) {
	if sess.ver.Protocol != ProtocolVersion {
		return
	}
	reason := "Internal Exception: java.lang.IllegalStateException: Client acknowledged config, but none was requested"
	if len(packet.Data) != 0 {
		reason = malformedConfigurationAcknowledgmentReason(len(packet.Data))
	}
	s.disconnectPlayOwned(sess, translatable("disconnect.genericReason", reason), "unexpected configuration acknowledgment")
}

func malformedConfigurationAcknowledgmentReason(extra int) string {
	return playPacketTrailingDataReason("configuration_acknowledged", "ServerboundConfigurationAcknowledgedPacket", extra)
}

// BeginJavaReconfiguration starts an operator-controlled 26.2 Configuration
// hold for an admitted Java player. It releases the Play slot and queues
// Start Configuration on the existing connection. The peer's acknowledgment
// completes the protocol switch.
func (s *Server) BeginJavaReconfiguration(name string) bool {
	return s.beginJavaReconfiguration(name, false, false)
}

func (s *Server) ReconfigurePlayer(name string) bool {
	return s.beginJavaReconfiguration(name, true, false)
}

func (s *Server) ReconfigurePlayerWithChatReset(name string) bool {
	return s.beginJavaReconfiguration(name, true, true)
}

func (s *Server) beginJavaReconfiguration(name string, automatic, resetChat bool) bool {
	var started bool
	s.simulationAction(func() {
		player := s.findPlayerByNameOwned(name)
		if player == nil || player.java == nil || s.ShuttingDown() {
			return
		}
		sess := player.java
		if sess.ver.Protocol != ProtocolVersion || sess.gone() || !sess.spawned.Load() || sess.state.Load() != StatePlay {
			return
		}

		s.releasePlayerWorldLinksOwned(sess)
		s.dismount(sess)
		sess.endCookieRequests()
		sess.finishJavaCookieRequestOwned(JavaCookieResult{Err: net.ErrClosed})
		var clone dataSaveCloner
		reentry := &playReconfiguration{saved: clone.player(snapshotPlayer(sess)), automatic: automatic, resetChat: resetChat}
		sess.reconfiguration.Store(reentry)
		sess.state.Store(stateAwaitingReconfigurationAck)
		sess.spawned.Store(false)
		sess.loaded.Store(false)
		s.releasePlayerSlotOwned(player)
		if removed := s.deactivatePlayerPresenceOwned(player, "Reconfiguring"); removed != nil {
			s.publishPlayerUpdateOwned(*removed, nil)
		}
		s.entities.Remove(sess.entityID.Load())
		sess.setEntityID(0)
		sess.cancelLivePreparationOwned()
		sess.resetChunks()
		sess.sentMu.Lock()
		sess.centerSet, sess.opened = false, false
		sess.rate, sess.burst, sess.interval, sess.cool = 0, 0, 0, 0
		sess.desiredChunkRate, sess.chunkQuota = 0, 0
		sess.sentMu.Unlock()
		sess.trackMu.Lock()
		sess.trackedEnts = nil
		sess.trackedBars = nil
		sess.lastTrackSect = [3]int{}
		sess.trackMu.Unlock()
		s.savedPlayersMu.Lock()
		s.rememberPlayerLocked(name, reentry.saved)
		s.savedPlayersMu.Unlock()
		s.reparkDim(sess.dimName())

		_, timeout := s.keepAliveDurations()
		if err := sess.conn.SetReadDeadline(time.Now().Add(timeout)); err != nil {
			sess.closeQueue()
			return
		}
		started = sess.write(sess.ids().PlayStartConfiguration, nil) == nil
	})
	return started
}

func (s *Server) acknowledgeReconfiguration(sess *Session) *playReconfiguration {
	var reentry *playReconfiguration
	s.simulationAction(func() {
		if sess.state.Load() == stateAwaitingReconfigurationAck && !sess.gone() && !s.ShuttingDown() {
			reentry = sess.reconfiguration.Load()
			if reentry != nil {
				sess.configBroadcastMu.Lock()
				sess.configBroadcastOpen = true
				sess.state.Store(StateConfiguration)
				sess.configBroadcastMu.Unlock()
			}
		}
	})
	return reentry
}

// FinishJavaReconfiguration requests return of a held profile with no pending
// cookie request. The reader owns Finish Configuration, its acknowledgment,
// and the subsequent join.
func (s *Server) FinishJavaReconfiguration(uuid [16]byte) bool {
	var requested bool
	s.simulationAction(func() {
		sess, reentry := s.heldJavaConfigurationOwned(uuid)
		if reentry == nil {
			return
		}
		reentry.mu.Lock()
		defer reentry.mu.Unlock()
		if reentry.returning || reentry.closed || reentry.cookieRequest != nil {
			return
		}
		// A read timeout preserves the partially received frame. Publish
		// the request with the wake so it cannot interrupt the Finish ack.
		if err := sess.conn.SetReadDeadline(time.Now()); err != nil {
			sess.closeQueue()
			return
		}
		reentry.returning, requested = true, true
	})
	return requested
}

func (s *Server) heldJavaConfigurationOwned(uuid [16]byte) (*Session, *playReconfiguration) {
	if s.ShuttingDown() {
		return nil, nil
	}
	var session *Session
	var reentry *playReconfiguration
	s.sessions.Range(func(_, value any) bool {
		sess := value.(*Session)
		hold := sess.reconfiguration.Load()
		if hold == nil || sess.ver.Protocol != ProtocolVersion || sess.state.Load() != StateConfiguration ||
			sess.getUUID() != uuid || sess.gone() || sess.persistenceSuperseded {
			return true
		}
		session, reentry = sess, hold
		return false
	})
	return session, reentry
}

func (reentry *playReconfiguration) returnRequested() bool {
	reentry.mu.Lock()
	defer reentry.mu.Unlock()
	return reentry.returning
}

func (s *Server) holdReconfiguration(sess *Session, reentry *playReconfiguration) bool {
	defer reentry.closeCookies()
	keepAlive := newConfigurationKeepAlive(s, time.Now())
	if reentry.resetChat {
		s.simulationAction(func() {
			sess.chatDelivery = chatDeliveryState{}
			sess.signedChat = signedChatChain{}
			sess.chatSession = nil
			sess.chatIndex.Store(0)
		})
		if err := sess.write(sess.ids().ConfigResetChat, nil); err != nil {
			return false
		}
	}
	for !reentry.automatic && !reentry.returnRequested() {
		if err := keepAlive.prepareRead(sess, time.Now()); err != nil {
			return false
		}
		// prepareRead may have replaced the return request's wake deadline.
		if reentry.returnRequested() {
			break
		}
		packet, err := sess.pr.ReadPacket()
		if err != nil {
			var timeout net.Error
			if errors.As(err, &timeout) && timeout.Timeout() {
				continue
			}
			return false
		}
		if err := sess.handleConfigurationPacket(packet, &keepAlive); err != nil {
			return false
		}
	}
	if err := keepAlive.finish(sess); err != nil {
		return false
	}
	if !sess.finishConfiguration(finishConfigurationTimeout, &keepAlive) {
		return false
	}

	return s.reserveJavaPlaySlot(sess, reentry)
}

func (s *Server) restoreReconfiguredPlayer(sess *Session, reentry *playReconfiguration) {
	// Reuse the Session's persistent state and rebuild the fresh body's
	// client projections from the held cut.
	p := reentry.saved
	sess.setDimension(s.dimensionByName(p.Dim))
	sess.setPos(p.X, p.Y, p.Z, p.Yaw, p.Pitch, p.OnGround)
	s.restoreSavedPlayerEffects(sess, p.Effects)
	sess.advMu.Lock()
	sess.pendingAdv = p.Advancements
	sess.advDirty, sess.advDirtyOrder = nil, nil
	sess.advMu.Unlock()
	sess.equipInit = false
	sess.invSnapOK = false
	sess.carriedMaps = nil
}
