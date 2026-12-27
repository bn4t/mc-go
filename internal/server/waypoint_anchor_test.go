package server

import (
	"math"
	"math/rand"
	"testing"
)

func TestWaypointAnchorBounds(t *testing.T) {
	rng := rand.New(rand.NewSource(809))
	var a, b wpMotionPeer
	a.limits = make([]wpLimit, 2)
	b.limits = make([]wpLimit, 2)
	a.byMove.words = make([]wpMovementWord, 1)
	b.byMove.words = make([]wpMovementWord, 1)
	move := func(c wpAnchor, radius float64) wpAnchor {
		sin, cos := math.Sincos(rng.Float64() * 2 * math.Pi)
		return wpAnchor{c.x + radius*sin, c.z + radius*cos}
	}
	safe := 0
	for i := range 60000 {
		a.anchor = wpAnchor{rng.Float64()*2e7 - 1e7, rng.Float64()*2e7 - 1e7}
		distance := rng.Float64() * 1500
		switch i % 6 {
		case 0:
			distance = wpAzimuthDist + 3*rng.Float64()
		case 1:
			distance = 2e6 * rng.Float64()
		}
		b.anchor = move(a.anchor, distance)
		if i%7 == 0 {
			b.anchor.x = a.anchor.x + 5*(rng.Float64()-.5)
		}
		p, q := move(a.anchor, wpAnchorRadius*rng.Float64()), move(b.anchor, wpAnchorRadius*rng.Float64())
		x, z := q.x-p.x, q.z-p.z
		y := rng.Float64() * 2500
		last := float32(mthAtan2(x, -z)) + float32((2*rng.Float64()-1)*wpAzimuthEpsilon)
		back := float32(mthAtan2(-x, z)) + float32((2*rng.Float64()-1)*wpAzimuthEpsilon)
		if !wpLinkLimits(&a, &b, 0, 1, wpAngleLimit(x, y, z, last), wpAngleLimit(-x, -y, -z, back)) {
			continue
		}
		ab, ba := &a.limits[1], &b.limits[0]
		accept := ab.coversAnchors(a.anchor, b.anchor)
		if accept != ba.coversAnchors(b.anchor, a.anchor) || accept != (a.byMove.position == 0) || accept != (b.byMove.position == 0) {
			t.Fatal("asymmetric disk classification", i)
		}
		if !accept {
			continue
		}
		safe++
		for j := range 24 {
			u := move(a.anchor, wpAnchorRadius)
			v := move(b.anchor, wpAnchorRadius)
			if j%2 == 0 { // Opposite edges attain the full relative radius.
				v = wpAnchor{b.anchor.x + (a.anchor.x - u.x), b.anchor.z + (a.anchor.z - u.z)}
			}
			dx, dz := v.x-u.x, v.z-u.z
			angle, opposite := float32(mthAtan2(dx, -dz)), float32(mthAtan2(-dx, dz))
			if !ab.contains(dx, 0, dz) || !ba.contains(-dx, 0, -dz) || math.Hypot(dx, dz) <= wpAzimuthDist ||
				math.Abs(float64(angle-last)) > wpAzimuthEpsilon || math.Abs(float64(opposite-back)) > wpAzimuthEpsilon {
				t.Fatalf("unsafe disk %d offset %d at %g %g", i, j, dx, dz)
			}
		}
	}
	if safe < 6000 {
		t.Fatalf("only %d covered disks", safe)
	}
	t.Logf("%d pairs with both directions covered", safe)
	start := wpAnchor{}
	if !start.contains([3]float64{wpAnchorRadius, 5e5, 0}) || start.contains([3]float64{math.Nextafter(wpAnchorRadius, math.Inf(1)), 0, 0}) {
		t.Fatal("disk edge")
	}
	for _, b := range []wpAnchor{{0, 1000}, {2.5, -1000}, {wpAzimuthDist + 2.5, 0}, {1, 1}} {
		l := wpAngleLimit(b.x, 500, b.z, float32(mthAtan2(b.x, -b.z)))
		if l.coversAnchors(start, b) {
			t.Fatal("admitted sign cut or sphere", b)
		}
	}
}
