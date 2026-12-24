package server

// Living entity metadata index 8 keeps the selected hand after release.
// The active bit also distinguishes an idle main hand from an active one.
const (
	useActive  byte = 1
	useOffhand byte = 2
)

func (sess *Session) useHand() int32 {
	if sess.useFlags&useOffhand != 0 {
		return 1
	}
	return 0
}

func (s *Server) startHeldUse(sess *Session, hand, itemID int32) bool {
	if hand < 0 || hand > 1 || sess.usingItemID != 0 {
		return false
	}
	sess.usingItemID = itemID
	sess.usingItemOffhand = hand == 1
	sess.useFlags = useActive
	if hand == 1 {
		sess.useFlags |= useOffhand
	}
	sess.useDirty = true
	x, y, z, _, _, _ := sess.Pos()
	s.emitGameEvent(sess.dimension(), "item_interact_start", x, y, z, sess, "")
	return true
}

func (s *Server) stopHeldUse(sess *Session) {
	if sess.useFlags&useActive == 0 {
		return
	}
	sess.useFlags &^= useActive
	sess.useDirty = true
	sess.usingItemID = 0
	sess.usingItemOffhand = false
	sess.eatingTicks = 0
	sess.hornUseRemaining = 0
	sess.bundleUseRemaining = 0
	sess.bundleUseItem = ItemStack{}
	x, y, z, _, _, _ := sess.Pos()
	s.emitGameEvent(sess.dimension(), "item_interact_finish", x, y, z, sess, "")
}

// Validate the selected stack before firing use criteria or a spear hit.
// Bundles separately check their slot and components as they empty.
func (s *Server) heldUseTick(sess *Session) {
	if sess.bundleUseRemaining > 0 {
		s.bundleUseTick(sess)
	} else if sess.useFlags&useActive != 0 {
		st, _ := sess.stackForHand(sess.useHand())
		if sess.dead || st.Empty() || st.ID != sess.usingItemID {
			s.stopHeldUse(sess)
		}
	}
	if sess.useDirty {
		s.broadcastEntityMetadata(sess.entityID.Load(), []byte{8, 0, sess.useFlags, 0xff})
		sess.useDirty = false
	}
}
