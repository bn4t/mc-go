package server

import "math"

// playerPoseEyeHeight uses Avatar.POSES / LivingEntity.SLEEPING_DIMENSIONS
// float facts measured on the official26.2 jar with Temurin25 javap.
func playerPoseEyeHeight(pose int32) float64 {
	switch pose {
	case 1, 3, 4:
		return float64(float32(0.4))
	case 5:
		return float64(float32(1.27))
	case 2:
		return float64(float32(0.2))
	default:
		return float64(float32(1.62))
	}
}

func (s *Server) startBundleUse(sess *Session, hand int32, st ItemStack) {
	if !s.startHeldUse(sess, hand, st.ID) {
		return
	}
	_, sess.bundleUseSlot = sess.stackForHand(hand)
	sess.bundleUseRemaining = 200
	sess.bundleUseItem = st
}

// BundleItem.onUseTick ejects one complete selected stack at remaining200,
// then after ten ticks on even remaining ticks. The active use lasts200 ticks.
func (s *Server) bundleUseTick(sess *Session) {
	if sess.bundleUseRemaining == 0 {
		return
	}
	st, slot := sess.stackForHand(sess.useHand())
	expected := sess.bundleUseItem
	if sess.ver.Protocol == ProtocolVersion {
		// Changing the selected entry leaves the held bundle in use.
		expected.BundleSelected = st.BundleSelected
	}
	if sess.dead || slot != sess.bundleUseSlot || st != expected {
		s.stopHeldUse(sess)
		return
	}
	remaining := sess.bundleUseRemaining
	if remaining == 200 || remaining < 190 && remaining%2 == 0 {
		dropped := bundleRemove(&st)
		if !dropped.Empty() {
			sess.setStack(slot, st)
			sess.bundleUseItem = st
			if sess.ver.Protocol == ProtocolVersion {
				sess.invState.Store((sess.invState.Load() + 1) & 32767)
			}
			_ = s.sendContainerSlot(sess, slot, st)
			s.throwPlayerStack(sess, dropped)
			sess.addItemStat(statUsed, st.ID, 1)
			x, y, z, _, _, _ := sess.Pos()
			pitch := float32(0.8) + float32(float32(s.rng.next()>>40)*(1.0/16777216.0)*0.4)
			if id, ok := SoundEventID("item.bundle.remove_one"); ok {
				s.playSoundSrc(sess.dimName(), x, y, z, id, 7, 0.8, pitch, sess)
			}
			pitch = float32(0.8) + float32(float32(s.rng.next()>>40)*(1.0/16777216.0)*0.4)
			if id, ok := SoundEventID("item.bundle.drop_contents"); ok {
				s.playSoundSrc(sess.dimName(), math.Floor(x)+0.5, math.Floor(y)+0.5, math.Floor(z)+0.5, id, 7, 0.8, pitch, nil)
			}
		}
	}
	sess.bundleUseRemaining--
	if sess.bundleUseRemaining <= 0 {
		s.stopHeldUse(sess)
	}
}
