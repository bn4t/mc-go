package server

import "mc-go/internal/protocol"

// The entity owns its bar across changes of observer. Its UUID is
// distinct from the mob UUID used in the title's hover information.
type witherBossBar struct {
	id       [16]byte
	progress float32
}

// The add arrives after the entity's pairing bundle. Keep the ID
// with the recipient as the entity may already have left the world
// when the removal is sent.
func (sess *Session) trackWitherBar(e *Entity) error {
	bar := e.witherBar
	sess.trackMu.Lock()
	if sess.trackedBars == nil {
		sess.trackedBars = make(map[int32][16]byte)
	}
	sess.trackedBars[e.ID] = bar.id
	sess.trackMu.Unlock()
	payload := bossbarAppearance(entityDisplayName(e).content(), bar.progress, bossBarColors["purple"].idx, bossBarStyles["progress"], 1)
	return sess.write(sess.ids().PlayBossEvent, bossbarEvent(bar.id, 0, payload))
}

func (s *Server) sendWitherBar(e *Entity, op int32, payload []byte) {
	if e.witherBar == nil {
		return
	}
	body := bossbarEvent(e.witherBar.id, op, payload)
	s.broadcastToTrackers(e, body, func(ids idSet) int32 { return ids.PlayBossEvent })
}

func (s *Server) tickWitherBar(e *Entity) {
	if e.NoAI || e.witherBar == nil {
		return
	}
	v := e.Health / effectiveMobAttributeMaxHealth(e)
	bar := e.witherBar
	if v == bar.progress {
		return
	}
	bar.progress = v
	var b protocol.Buffer
	b.Float(v)
	s.sendWitherBar(e, 2, b.Bytes())
}
