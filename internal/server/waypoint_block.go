package server

// A one-block Manhattan step updates an existing vector marker. A
// diagonal or longer step can replace it, even within the same chunk.
func wpAdjacentBlocks(a, b [3]int32) bool {
	var dist int64
	for i := range a {
		d := int64(a[i]) - int64(b[i])
		dist += max(d, -d)
	}
	return dist == 1
}

// Local to one source movement. wpLinkLimits only retains wpOnBlock
// when the reverse direction is a block or chunk marker. With unchanged
// centers, regular ranges and the other player stationary that reverse
// marker cannot change. Neither limit needs to be rebuilt.
type wpBlockUpdate struct {
	icon wpMarker
	body []byte
}

// The receiver owns its marker history. A previous icon can differ
// across receivers, so only share bytes after comparing that icon.
// Called under the receiver's waypoint lock.
func (u *wpBlockUpdate) send(s *Server, r *Session, c *wpConn, src *wpSource, before [3]int32) bool {
	if c == nil || c.kind != wpKindVec3i || c.uuid != src.uuid || c.lastPos != before {
		return false
	}
	c.lastPos = src.blockPos
	icon := wpMarker{style: c.style, hasColor: c.hasColor, color: c.color}
	if u.body == nil || u.icon != icon {
		u.icon = icon
		u.body = wpEncodeOp(2, c)
	}
	s.wpSend(r, u.body)
	return true
}
