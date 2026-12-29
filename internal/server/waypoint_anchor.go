package server

import "math"

// A horizontal step inside either endpoint's disk changes their
// relative vector by at most twice this radius. The disk check is
// independent of the entity's height. Near-vertical directions and
// the 332-block transition always take the ordinary visit.
const wpAnchorRadius = 1.25

type wpAnchor struct{ x, z float64 }

func wpAnchorAt(pos [3]float64) wpAnchor { return wpAnchor{pos[0], pos[2]} }

func (a wpAnchor) contains(pos [3]float64) bool {
	x, z := pos[0]-a.x, pos[2]-a.z
	return float64(x*x)+float64(z*z) <= wpAnchorRadius*wpAnchorRadius
}

// A limit accepts a bearing between two lines. For horizontal vector
// v from one anchor to the other, test an entire disk around v. Each
// cross - slope*dot boundary has normal length |basis|*sqrt(1+slope²).
// Both slopes have magnitude below .02, so 1.001*|basis| safely
// covers it. Extra distance also protects the strict sign cut, dot
// product and range comparisons from floating-point roundoff.
func (l *wpLimit) coversAnchors(a, b wpAnchor) bool {
	const r = 2*wpAnchorRadius + .000001
	x, z := b.x-a.x, b.z-a.z
	if l.kind != wpInCone || math.Abs(x) <= r || l.x*x <= 0 || float64(x*x)+float64(z*z) <= (wpAzimuthDist+r)*(wpAzimuthDist+r) {
		return false
	}
	if l.lower <= -.02 || l.upper >= .02 {
		return false
	}
	dot, cross := float64(l.x*x)+float64(l.z*z), float64(l.x*z)-float64(l.z*x)
	margin := 1.001 * r * math.Sqrt(float64(l.x*l.x)+float64(l.z*l.z))
	return dot > margin && cross-float64(float64(l.lower)*dot) > margin && float64(float64(l.upper)*dot)-cross > margin
}

// A proven bearing stays dormant only in the candidate mask. Keep the
// original exact limit for dense rows, new anchors and changed centers.
func (a *wpMotionPeer) movementKind(j int, b *wpMotionPeer) uint8 {
	l := &a.limits[j]
	if l.kind == wpInCone && l.coversAnchors(a.anchor, b.anchor) {
		return wpOnChunk
	}
	return l.kind
}

// Both directions use the intersection of their cone limits.
func (a *wpMotionPeer) updateMotionKinds(i, j int, b *wpMotionPeer) {
	if len(a.byMove.words) == 0 {
		return
	}
	kind := a.movementKind(j, b)
	a.byMove.set(j, kind)
	if a.limits[j].kind != wpInCone {
		kind = b.limits[i].kind
	}
	b.byMove.set(i, kind)
}

// shareMotionKinds is updateMotionKinds for workers that own different pairs.
func (a *wpMotionPeer) shareMotionKinds(i, j int, b *wpMotionPeer) {
	kind := a.movementKind(j, b)
	a.byMove.setShared(j, kind)
	if a.limits[j].kind != wpInCone {
		kind = b.limits[i].kind
	}
	b.byMove.setShared(i, kind)
}
