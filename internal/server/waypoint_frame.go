package server

// A receiver sees a position and a published chunk center. They can
// disagree until the next cache-center packet, even within a single move.
type wpView struct {
	session        *Session
	dimension      string
	id             int32
	uuid           [16]byte
	x, y, z        float64
	cx, cz, radius int32
	spectator      bool
	receive        float64
}

func (s *Server) wpViewOf(r *Session) wpView {
	id := r.entityID.Load()
	pe, _ := s.entities.GetPtr(id)
	return s.wpViewForBody(r, id, pe)
}

func (s *Server) wpViewForBody(r *Session, id int32, pe *Entity) wpView {
	v := wpView{session: r, dimension: r.dimName(), id: id, uuid: r.getUUID(), spectator: r.mode() == GameModeSpectator, receive: 6e7}
	v.x, v.y, v.z, _, _, _ = r.Pos()
	if pe != nil {
		v.receive = s.mobAttr(pe, "player", "waypoint_receive_range", 6e7)
	}
	r.sentMu.Lock()
	centered, cx, cz := r.centerSet, r.centerX, r.centerZ
	r.sentMu.Unlock()
	if !centered && r.changingDimension {
		v.radius = -1
		return v
	}
	if !centered {
		cx, cz = chunkCenterAt(v.x, v.z)
	}
	v.cx, v.cz = int32(cx), int32(cz)
	v.radius = int32(r.viewRadius(s.currentViewDistance()))
	return v
}

func (s *Server) wpViewMatchesRegular(r *Session, v *wpView, serverVD int) bool {
	if v.receive != 6e7 || r.dimName() != v.dimension || (r.mode() == GameModeSpectator) != v.spectator || r.getUUID() != v.uuid {
		return false
	}
	x, y, z, _, _, _ := r.Pos()
	if x != v.x || y != v.y || z != v.z {
		return false
	}
	r.sentMu.Lock()
	centered, cx, cz := r.centerSet, r.centerX, r.centerZ
	r.sentMu.Unlock()
	if !centered && r.changingDimension {
		return v.radius == -1 && v.cx == 0 && v.cz == 0
	}
	if !centered {
		cx, cz = chunkCenterAt(x, z)
	}
	if int32(cx) != v.cx || int32(cz) != v.cz {
		return false
	}
	return int32(r.viewRadius(serverVD)) == v.radius
}

// wpMoverSnapshot captures both receiver view and transmitter source for a
// single moving player in one lock pass, falling back to the general helpers
// whenever attributes, protocol, or entity binding deviate from regular defaults.
func (s *Server) wpMoverSnapshot(q *Session, body *Entity) (wpView, wpSource) {
	id := q.entityID.Load()
	if id != body.ID || body.javaPlayer != q || body.Type != EntityTypePlayer || q.ver.Protocol != ProtocolVersion || !q.active.Load() ||
		q.wpSourceWithdrawn || len(body.AttrBase) != 0 || len(body.AttrMods) != 0 || !wpDefaultRanges {
		return s.wpViewOf(q), s.wpSourceOf(body, nil)
	}
	x, y, z, _, _, _ := q.Pos()
	spectator := q.mode() == GameModeSpectator
	v := wpView{
		session:   q,
		dimension: q.dimName(),
		id:        id,
		uuid:      q.getUUID(),
		x:         x,
		y:         y,
		z:         z,
		spectator: spectator,
		receive:   6e7,
	}
	q.sentMu.Lock()
	centered, cx, cz := q.centerSet, q.centerX, q.centerZ
	q.sentMu.Unlock()
	if !centered && q.changingDimension {
		v.radius = -1
	} else {
		if !centered {
			cx, cz = chunkCenterAt(x, z)
		}
		v.cx, v.cz = int32(cx), int32(cz)
		v.radius = int32(q.viewRadius(s.currentViewDistance()))
	}
	src := wpSource{
		id:        body.ID,
		uuid:      body.UUID,
		transmit:  6e7,
		spectator: spectator,
		alive:     true,
	}
	src.setPos([3]float64{x, y, z})
	return v, src
}

func (v *wpView) visible(chunk [2]int32) bool {
	dx, dz := chunk[0]-v.cx, chunk[1]-v.cz
	if dx < 0 {
		dx = -dx
	}
	if dz < 0 {
		dz = -dz
	}
	return dx <= v.radius && dz <= v.radius
}

func (v *wpView) ignores(src wpSource) bool {
	if v.spectator {
		return false
	}
	if src.spectator || src.passenger {
		return true
	}
	receive := v.receive
	if src.transmit < receive {
		receive = src.transmit
	}
	return wpDistance(src, v.x, v.y, v.z) >= receive
}

type wpMarker struct {
	style    string
	hasColor bool
	color    int32
}

type wpFrameSource struct {
	source     wpSource
	dimension  string
	marker     wpMarker
	passengers map[int32]bool
}

func (f *wpFrameSource) forPlayer(id int32) wpSource {
	src := f.source
	if f.passengers != nil {
		src.passenger = f.passengers[id]
	}
	return src
}

type wpFrame struct {
	byID    map[int32]*wpFrameSource
	senders []*wpFrameSource
}

// Capture all transmitter data under the owner. In particular the
// passenger graph and team colors are never traversed by workers.
func (s *Server) captureWaypointFrame() wpFrame {
	entities := s.entities.Live()
	entries := make([]wpFrameSource, len(entities))
	frame := wpFrame{byID: make(map[int32]*wpFrameSource, len(entities))}
	for i, e := range entities {
		f := &entries[i]
		f.source = s.wpSourceOf(e, nil)
		f.dimension = e.Dim
		frame.byID[e.ID] = f
		if len(e.Passengers) > 0 {
			f.passengers = make(map[int32]bool)
			stack := append([]int32(nil), e.Passengers...)
			for len(stack) > 0 {
				id := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				if f.passengers[id] {
					continue
				}
				f.passengers[id] = true
				if child, ok := s.entities.GetPtr(id); ok {
					stack = append(stack, child.Passengers...)
				}
			}
		}
		if f.source.transmit > 0 {
			f.marker.style, f.marker.hasColor, f.marker.color = s.wpIconFor(e)
			if wpCanTransmit(e) {
				frame.senders = append(frame.senders, f)
			}
		}
	}
	return frame
}

func (s *Server) refreshWaypointFrame(frame *wpFrame, v *wpView) {
	s.wpSettleReceiver(frame, v, nil)
}

// A nil list visits the entire row, including withdrawals. A restricted
// list only visits new sources. Preserve the existing-connection pass
// before the missing-connection pass in both cases.
func (s *Server) wpSettleReceiver(frame *wpFrame, v *wpView, sources []*wpFrameSource) bool {
	stable := true
	r := v.session
	r.wpMu.Lock()
	defer r.wpMu.Unlock()
	if sources == nil {
		sources = frame.senders
		for id, conn := range r.wpConns {
			f := frame.byID[id]
			if f == nil {
				s.wpSend(r, wpEncodeOp(1, conn))
				delete(r.wpConns, id)
				continue
			}
			if !s.wpRefresh(v, f.forPlayer(v.id), conn, &f.marker, false) {
				stable = false
			}
		}
	} else {
		for _, f := range sources {
			if c := r.wpConns[f.source.id]; c != nil && !s.wpRefresh(v, f.source, c, &f.marker, false) {
				stable = false
			}
		}
	}
	dim := v.dimension
	for _, f := range sources {
		id := f.source.id
		if id == v.id || dim != f.dimension || r.wpConns[id] != nil {
			continue
		}
		if !s.wpRefresh(v, f.forPlayer(v.id), nil, &f.marker, false) {
			stable = false
		}
	}
	return stable
}
