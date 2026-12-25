package server

// effectNow follows entity ticks: the world tick for ordinary/sprint runs,
// and the paced player tick while the world is frozen. All writes belong to
// the simulation owner, just like the world's local tick counter.
func (sess *Session) effectNow() int64 {
	return sess.server.clock.count + sess.effectFrozenTicks
}

// Rider grants arrive before the player's score and the first duration
// tick. A paced step consumes the upcoming world age just like a running
// frame, while a frozen player sees the same age on successive frames.
func (s *Server) beginPlayerEffects() {
	s.clock.mu.Lock()
	frozen := s.clock.frozen && !s.clock.sprinting
	age := s.clock.count + s.clock.base
	if !frozen || s.clock.pacedStep {
		age++
	}
	s.clock.mu.Unlock()

	s.sessions.Range(func(_, value any) bool {
		player := value.(*Session)
		if player.gameplayTickReady() {
			s.nautilusRiderEffect(player, age)
			if frozen {
				player.effectFrozenTicks++
			}
		}
		return true
	})
	if frozen {
		s.playerEffectTickStep()
	}
}

// A nautilus grants its first player passenger sixty ticks of Breath of
// the Nautilus. The mount checks world time, even when the player clock
// continues to advance during a freeze. Grant before consuming this
// frame's effect duration so the first packet carries all sixty ticks.
func (s *Server) nautilusRiderEffect(rider *Session, age int64) {
	id := rider.riding.Load()
	if id == 0 {
		return
	}
	mount, ok := s.entities.GetPtr(id)
	if !ok || mount.Dying || mount.Dormant || mount.awaitingColumn || mount.Dim != rider.dimName() || len(mount.Passengers) == 0 || mount.Passengers[0] != rider.entityID.Load() {
		return
	}
	kind, _ := EntityTypeName(mount.Type)
	if !nautilusMount(kind) || !s.mobInSimulationRange(mount) {
		return
	}
	if age%40 != 0 && sessHasEffect(rider, effectNautilusBreath) {
		return
	}
	flags := mobEffectFlags(false) | 1 // ambient
	s.playerGiveEffectFlags(rider, effectNautilusBreath, 0, 60, false, &flags)
}

// A frozen /tick step advances the world; players already follow the paced
// player tick. Compensate that world-age change without moving any finite or
// infinite deadlines, including hidden instances.
func (s *Server) compensateFrozenPlayerEffectStep() {
	if !s.clock.isFrozen() {
		return
	}
	s.sessions.Range(func(_, value any) bool {
		value.(*Session).effectFrozenTicks--
		return true
	})
}
