package server

import "time"

type playReconfiguration struct {
	acknowledged chan struct{}
	entity       Entity
	resetChat    bool
}

// ReconfigurePlayer starts a configuration round trip for a live Java 26.2
// player. The client keeps its registry data and returns to Play on the same
// connection. The result reports whether Start Configuration was queued.
func (s *Server) ReconfigurePlayer(name string) bool {
	return s.reconfigurePlayer(name, false)
}

// ReconfigurePlayerWithChatReset also clears the client's retained chat
// history before it returns to Play.
func (s *Server) ReconfigurePlayerWithChatReset(name string) bool {
	return s.reconfigurePlayer(name, true)
}

func (s *Server) reconfigurePlayer(name string, resetChat bool) bool {
	var started bool
	s.simulationAction(func() {
		player := s.findPlayerByNameOwned(name)
		if player != nil && player.java != nil {
			started = s.beginReconfigurationOwned(player.java, resetChat)
		}
	})
	return started
}

func (s *Server) beginReconfigurationOwned(sess *Session, resetChat bool) bool {
	if s.ShuttingDown() || sess.gone() || sess.ver.Protocol != ProtocolVersion ||
		sess.state.Load() != StatePlay || !sess.spawned.Load() {
		return false
	}
	sess.stopPlayKeepAliveOwned()
	s.removePlayerMenus(sess)
	s.dismount(sess)
	s.releaseSignEdits(sess)
	s.wpDropAll(sess)
	entity, ok := playerEntity(sess)
	if !ok {
		return false
	}

	req := &playReconfiguration{acknowledged: make(chan struct{}), entity: entity, resetChat: resetChat}
	sess.reconfiguration = req
	sess.endCookieRequests()
	sess.state.Store(StateConfiguration)
	s.retirePlayerOwned(&sess.playerRecord, "Reconfiguring")
	s.saveDepartingPlayerOwned(sess)
	sess.spawned.Store(false)
	sess.loaded.Store(false)
	sess.cameraTarget = 0
	sess.blockAckPending = false
	sess.mainHandDirty, sess.skinPartsDirty = false, false
	sess.equipInit = false
	sess.setEntityID(0)
	sess.resetChunks()
	sess.sentMu.Lock()
	sess.rate, sess.burst, sess.interval, sess.cool = 0, 0, 0, 0
	sess.desiredChunkRate, sess.chunkQuota = 0, 0
	sess.opened, sess.centerSet = false, false
	sess.sentMu.Unlock()
	sess.trackMu.Lock()
	clear(sess.trackedEnts)
	sess.lastTrackSect = [3]int{}
	sess.trackMu.Unlock()

	delivered := make(chan struct{})
	if err := sess.writePacket(sendPkt{id: sess.ids().PlayStartConfiguration, delivered: delivered}); err != nil {
		return false
	}
	go sess.waitForReconfigurationAck(delivered, req.acknowledged)
	return true
}

func (sess *Session) waitForReconfigurationAck(delivered, acknowledged <-chan struct{}) {
	select {
	case <-sess.done:
		return
	case <-delivered:
	}
	timer := time.NewTimer(finishConfigurationTimeout)
	defer timer.Stop()
	select {
	case <-sess.done:
	case <-acknowledged:
	case <-timer.C:
		select {
		case <-acknowledged:
		default:
			sess.closeQueue()
		}
	}
}

func (sess *Session) stopPlayKeepAliveOwned() {
	if sess.stopPlayKeepAlive != nil {
		sess.stopPlayKeepAlive()
		sess.stopPlayKeepAlive = nil
	}
}

func (s *Server) resumeReconfiguration(sess *Session) bool {
	if pending := sess.reconfiguration; pending != nil && pending.resetChat {
		if err := sess.write(sess.ids().ConfigResetChat, nil); err != nil {
			return false
		}
	}
	if !sess.finishConfiguration(finishConfigurationTimeout, nil) {
		return false
	}
	var reserved bool
	s.simulationAction(func() {
		if sess.gone() || sess.persistenceSuperseded {
			return
		}
		if err := s.reservePlayerOwned(s.runtimeCtx, &sess.playerRecord); err == nil {
			sess.left = false
			sess.admitted = false
			reserved = true
		}
	})
	return reserved && s.joinPlayPrepared(sess)
}
