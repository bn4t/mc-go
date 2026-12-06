package server

// Native item-use codecs reject a hand outside the two enum values before
// dispatch, including before terrain/interaction readiness gates.
func (s *Server) rejectInvalidItemHand(sess *Session, hand int32, packet string) bool {
	if hand == 0 || hand == 1 {
		return false
	}
	reason := "Internal Exception: " + javaPacketDecodeDetail(PacketStatePlay, packet, "", 0)
	s.disconnectWithComponent(sess, translatable("disconnect.genericReason", reason))
	return true
}
