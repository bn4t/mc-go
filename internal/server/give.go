package server

// The 776 client sees a separate toss for each maximum-size portion of
// a grant. Only a fully consumed portion forces an immediate menu update.
func (s *Server) giveStack(sess *Session, stack ItemStack) {
	remainder := s.queuePickupStack(sess, stack)
	visual := remainder.Empty() || sess.mode() == GameModeCreative
	if visual {
		remainder = stack.withCount(1)
	}
	drop := s.newPlayerToss(sess, remainder)
	if visual {
		drop.FakeItem = true
	} else {
		drop.PickupDelay = 0
		drop.Owner, drop.HasOwner = sess.getUUID(), true
	}
	s.entities.Spawn(drop)
	s.broadcastEntitySpawn(nil, *drop)
	if !visual {
		return
	}
	x, y, z, _, _, _ := sess.Pos()
	draw := func() float32 { return float32(s.rng.next()>>40) / (1 << 24) }
	pitch := (float32((draw()-draw())*.7) + 1) * 2
	body := registeredSoundBody(soundEventIDs["entity.item.pickup"], 7, x, y, z, .2, pitch, int64(s.rng.next()))
	s.broadcastPositionedSound(sess.dimName(), x, y, z, .2, body, nil)
	s.flushInventoryChanges(sess)
}
