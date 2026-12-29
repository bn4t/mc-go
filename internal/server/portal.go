package server

import (
	"fmt"
	"math"
	"strconv"

	"mc-go/internal/world"
)

const playerPortalCooldown = 10

// Nether portal travel, the player-visible part of the dimension
// milestone. Vanilla's rules the code mirrors:
//   - standing inside a nether_portal block counts ticks toward a
//     departure: players_nether_portal_default_delay (80) in
//     survival/adventure, players_nether_portal_creative_delay (0) in
//     creative; spectators never travel;
//   - allow_entering_nether_using_portals gates the mechanic;
//   - arriving coordinates scale by source/destination coordinate
//     scale (8:1 between the overworld and the nether);
//   - a destination portal is built when none is nearby, and the
//     traveler lands beside it with a re-entry cooldown.

// portalDelay reads the per-mode portal wait from the game-rule table.
func (s *Server) portalDelay(sess *Session) int {
	key := "minecraft:players_nether_portal_default_delay"
	if sess.mode() == GameModeCreative {
		key = "minecraft:players_nether_portal_creative_delay"
	}
	s.rulesMu.RLock()
	v := s.gameRules[key]
	s.rulesMu.RUnlock()
	if n, err := strconv.Atoi(v); err == nil {
		return n
	}
	return 80
}

// gameRuleBool reads a boolean game rule ("true"/"false").
func (s *Server) gameRuleBool(name string) bool {
	s.rulesMu.RLock()
	defer s.rulesMu.RUnlock()
	return s.gameRules[name] == "true"
}

// A portal contact is recorded before it contributes to the charge.
// The first eligible player frame after contact can transfer with zero
// delay. Each point of configured delay costs one more player frame.
type portalCharge struct {
	crossing world.Pos
	crossed  bool
	entry    world.Pos
	pending  bool
	elapsed  int
}

func (p *portalCharge) advance(cell world.Pos, inside bool, delay int) (world.Pos, bool) {
	if !p.pending {
		p.elapsed = max(0, p.elapsed-4)
	} else if p.elapsed >= delay {
		entry := p.entry
		*p = portalCharge{}
		return entry, true
	} else {
		p.elapsed++
	}
	if !inside {
		cell = world.Pos{}
	}
	p.entry, p.pending = cell, inside
	return world.Pos{}, false
}

// A portal occupies the whole cell for contact, including the section
// outside the visible plane. Use the player's current pose and scale.
func (s *Server) playerNetherPortalContact(sess *Session, from, to [3]float64) (world.Pos, bool) {
	if sess.terrain.airBits != 0 {
		half, height := s.playerCollisionDims(&sess.playerRecord)
		if sess.terrain.airSweep(sess.world(), from, to, half, height) {
			return world.Pos{}, false
		}
	}
	var cell world.Pos
	test := func(begin, end [3]float64) bool {
		return s.visitPlayerMovementCells(sess, begin, end, netherPortalContactHeight, func(p world.Pos, _ world.Block) bool {
			cell = p
			return true
		})
	}
	if from == to {
		hit := test(from, to)
		return cell, hit
	}
	// The body covers one axis at a time. On diagonal crossings,
	// reversing the packet can therefore change which cells it visits.
	// Resolve Y, then the larger horizontal displacement, with X first
	// when both horizontal distances are equal.
	order := [3]int{1, 0, 2}
	if math.Abs(to[2]-from[2]) > math.Abs(to[0]-from[0]) {
		order[1], order[2] = 2, 0
	}
	for _, axis := range order {
		if from[axis] == to[axis] {
			continue
		}
		end := from
		end[axis] = to[axis]
		if test(from, end) {
			return cell, true
		}
		from = end
	}
	return cell, false
}

func netherPortalContactHeight(_ *world.World, _ world.Pos, b world.Block) float64 {
	if isNetherPortal(b) {
		return 1
	}
	return 0
}

var netherPortalMin, netherPortalMax world.Block

func init() {
	states := world.StatesOfBlock("nether_portal")
	if len(states) > 0 {
		netherPortalMin, netherPortalMax = states[0], states[len(states)-1]
	}
}

// portalTickStep handles contact and cooldown on the player frame.
func (s *Server) portalTickStep() {
	s.sessions.Range(func(_, v any) bool {
		sess := v.(*Session)
		if !sess.gameplayTickReady() || sess.dead || sess.mode() == GameModeSpectator || sess.wonGame {
			sess.portalCharge = portalCharge{}
			return true
		}
		// Contact by a passenger cannot start a separate trip. A vehicle's
		// own contact is evaluated against its own box.
		if sess.riding.Load() != 0 {
			sess.portalCharge = portalCharge{}
			if sess.portalCooldownTicks > 0 && !sess.changingDimension {
				sess.portalCooldownTicks--
			}
			return true
		}
		x, y, z, _, _, _ := sess.Pos()
		d := sess.dimension()
		entry, contact := sess.portalCharge.crossing, sess.portalCharge.crossed
		sess.portalCharge.crossing, sess.portalCharge.crossed = world.Pos{}, false
		insideEnd := false
		if !contact {
			scale := sess.collisionScale
			if scale == 0 {
				scale = 1
			}
			maxHalf := max(0.1, float64(float32(.6)*scale/2))
			maxHeight := max(0.2, float64(float32(1.8)*scale))
			if sess.terrain.portalFreeAt(d.w, x, y, z, maxHalf, maxHeight) {
				if sess.portalCooldownTicks > 0 && !sess.changingDimension {
					sess.portalCooldownTicks--
				}
				if !sess.portalCharge.pending && sess.portalCharge.elapsed == 0 {
					return true
				}
				if sess.portalCooldownTicks > 0 || !s.gameRuleBool("minecraft:allow_entering_nether_using_portals") {
					sess.portalCharge.pending = false
				}
				if entry, ready := sess.portalCharge.advance(world.Pos{}, false, s.portalDelay(sess)); ready {
					s.travelNetherPortal(sess, entry)
				}
				return true
			}
			insideEnd = endPortalTouch(d, x, y, z)
		} else {
			insideEnd = endPortalTouch(d, x, y, z)
		}
		// First credits bypass the travel gate. Other End trips have no
		// dwell time once the cooldown clears.
		firstCredits := d.name == dimEnd && !sess.seenCredits
		if insideEnd && (firstCredits || sess.portalCooldownTicks <= 0) {
			s.travelEndPortal(sess)
			return true
		}
		if !contact {
			at := [3]float64{x, y, z}
			entry, contact = s.playerNetherPortalContact(sess, at, at)
		}
		insidePortal := insideEnd || contact
		// Vanilla (Entity.handlePortal + setAsInsidePortal +
		// PortalProcessor): the cooldown decrements every tick; while a
		// cooling entity stands inside a portal, entry re-arms the
		// cooldown to the full dimension-changing delay instead of
		// marking the processor inside — travel can only fire after
		// stepping out long enough for the cooldown to drain. Outside a
		// portal the accumulated portal time decays 4/tick rather than
		// resetting. A player's dimension-changing delay is 10 ticks;
		// non-players get 300 (only players travel here).
		if insidePortal && sess.portalCooldownTicks > 0 {
			sess.portalCooldownTicks = playerPortalCooldown
		} else if sess.portalCooldownTicks > 0 && !sess.changingDimension {
			sess.portalCooldownTicks--
		}
		if !insidePortal && !sess.portalCharge.pending && sess.portalCharge.elapsed == 0 {
			return true
		}
		if sess.portalCooldownTicks > 0 || !s.gameRuleBool("minecraft:allow_entering_nether_using_portals") {
			sess.portalCharge.pending = false
			insidePortal = false
		}
		if entry, ready := sess.portalCharge.advance(entry, insidePortal && !insideEnd, s.portalDelay(sess)); ready {
			s.travelNetherPortal(sess, entry)
		}
		return true
	})
}

func isNetherPortal(b world.Block) bool {
	if b == world.Air {
		return false
	}
	return netherPortalMin != 0 && b >= netherPortalMin && b <= netherPortalMax
}

// portalCooldownStep is Entity.baseTick's handlePortal opener —
// processPortalCooldown decrements every ticking entity's
// portalCooldown by one per tick while positive. Non-living
// entities (items, carts, projectiles) tick it the same way mobs
// do, so the pass sweeps the whole entity table.
// portalCooldownFrame is the shared base-frame cooldown operation. It leaves
// zero and negative persisted values untouched.
func portalCooldownFrame(e *Entity) {
	if e.PortalCooldown > 0 {
		e.PortalCooldown--
	}
}

func frozenMountedPortalEligible(e *Entity) bool {
	if e == nil || !e.Living || e.Dying || e.dragon != nil {
		return false
	}
	name, _ := EntityTypeName(e.Type)
	return name != "player"
}

func (s *Server) portalCooldownStep() {
	// A frozen world step may run before the next owner frame. Select the
	// graph now so a later player frame does not add a second body phase.
	mounted := map[int32]bool{}
	s.forEachFrozenMountedEntityOwned(func(e *Entity) {
		if frozenMountedPortalEligible(e) {
			mounted[e.ID] = true
		}
	})
	s.entities.mu.RLock()
	list := make([]*Entity, 0, len(s.entities.byID))
	for _, e := range s.entities.byID {
		list = append(list, e)
	}
	s.entities.mu.RUnlock()
	for _, e := range list {
		if e.presenceOnly || mounted[e.ID] {
			continue
		}
		portalCooldownFrame(e)
	}
}

// frozenMountedPortalContact handles the measured cooling root's contact
// after its base frame. Riding entities cannot enter a nether portal. This is
// only the positive-cooldown reset; portal entry at zero remains separate.
func (s *Server) frozenMountedPortalContact(e *Entity) {
	if e.Riding != 0 || e.Health <= 0 || e.PortalCooldown <= 0 {
		return
	}
	w := s.dimWorld(e.Dim)
	if w == nil {
		return
	}
	dims := entityBBDims(e)
	if dims[0] <= 0 || dims[1] <= 0 {
		return
	}
	// Factual 26.2 inside-block inset is the widened float32 1e-5.
	const margin = float64(float32(1e-5))
	minX := int(math.Floor(e.X - dims[0]/2 + margin))
	maxX := int(math.Floor(e.X + dims[0]/2 - margin))
	minY := int(math.Floor(e.Y + margin))
	maxY := int(math.Floor(e.Y + dims[1] - margin))
	minZ := int(math.Floor(e.Z - dims[0]/2 + margin))
	maxZ := int(math.Floor(e.Z + dims[0]/2 - margin))
	for x := minX; x <= maxX; x++ {
		for y := minY; y <= maxY; y++ {
			for z := minZ; z <= maxZ; z++ {
				if !isNetherPortal(w.GetBlock(world.Pos{X: x, Y: y, Z: z})) {
					continue
				}
				delay := int32(300)
				if len(e.Passengers) > 0 {
					if first, ok := s.entities.GetPtr(e.Passengers[0]); ok {
						if name, _ := EntityTypeName(first.Type); name == "player" {
							delay = 10
						}
					}
				}
				e.PortalCooldown = delay
				return
			}
		}
	}
}

// travelNetherPortal moves the player through the portal: overworld
// and nether trade places at 8:1 coordinate scale. A destination
// portal is created when none is found near the arrival point, and the
// player lands next to it with a re-entry cooldown.
func (s *Server) travelNetherPortal(sess *Session, feet world.Pos) {
	cur := sess.dimension()
	var dst *dimension
	switch cur.name {
	case dimOverworld:
		dst = s.dims[dimNether]
	case dimNether:
		dst = s.dims[dimOverworld]
	default:
		return // portals bridge overworld and nether only
	}
	x, y, z, yaw, pitch, _ := sess.Pos()
	ax, ay, az, turn, ok := s.portalExit(cur, dst, feet, x, y, z, sess)
	if !ok {
		return
	}
	// Player.getDimensionChangingDelay is 10 ticks; Entity's 300 only
	// applies to non-player travelers (a ridden vehicle defers to its
	// player passenger).
	sess.portalCooldownTicks = playerPortalCooldown
	s.changeDimensionFacing(sess, dst, ax, ay, az, yaw+turn, pitch, true, turn)
}

// runExecuteTeleport implements "tp/teleport [@s|<player>] x y z"
// inside an execute-in chain, moving the target into the dimension.
func (s *Server) runExecuteTeleport(player string, d *dimension, args []string) string {
	target := player
	coords := args
	if len(args) == 4 {
		target = args[0]
		coords = args[1:]
	} else if len(args) != 3 {
		return "Usage: execute in <dim> run tp [@s|<player>] <x> <y> <z>"
	}
	if target == "@s" || target == "@p" {
		target = player
	}
	ts := s.findSessionByName(target)
	if ts == nil {
		return "Unknown player: " + target
	}
	bx, by, bz := s.baseExactPos(target)
	x, err := parseDouble(coords[0], bx, true)
	if err != nil {
		return "Invalid x: " + coords[0]
	}
	y, err := parseDouble(coords[1], by, false)
	if err != nil {
		return "Invalid y: " + coords[1]
	}
	z, err := parseDouble(coords[2], bz, true)
	if err != nil {
		return "Invalid z: " + coords[2]
	}
	s.changeDimension(ts, d, x, y, z)
	return fmt.Sprintf("Teleported %s to %s %.2f %.2f %.2f", target, d.name, x, y, z)
}
