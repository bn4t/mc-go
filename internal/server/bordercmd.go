package server

import (
	"math"
	"strconv"

	"mc-go/internal/protocol"
)

const (
	maxBorderCoordinate = 29999984
	maxBorderSize       = 2 * maxBorderCoordinate
)

func borderCenterInRange(x, z float64) bool {
	return x >= -maxBorderCoordinate && x <= maxBorderCoordinate && z >= -maxBorderCoordinate && z <= maxBorderCoordinate
}

// border is one dimension's world border state, mirrored from the
// vanilla WorldBorder fields the command and join packet read.
type border struct {
	centerX, centerZ float64
	size             float64
	warnBlocks       int32
	warnTimeTicks    int32
	damagePerBlock   float64
	damageSafeZone   float64
	lerp             borderLerp
}

type borderLerp struct {
	from, target, previous float64
	duration, remaining    int64
}

func (b *border) resize(target float64, ticks int64) {
	if ticks > 0 && b.size != target {
		b.lerp = borderLerp{from: b.size, target: target, previous: b.size, duration: ticks, remaining: ticks}
		return
	}
	b.size = target
	b.lerp = borderLerp{}
}

func (b *border) targetSize() float64 {
	if b.lerp.remaining > 0 {
		return b.lerp.target
	}
	return b.size
}

func (b *border) bounds() (minX, maxX, minZ, maxZ float64) {
	diameter := b.size
	if b.lerp.remaining > 0 {
		// Geometry queries use the previous tick's diameter during a transition.
		diameter = b.lerp.previous
	}
	half := diameter / 2
	return max(-maxBorderCoordinate, b.centerX-half), min(maxBorderCoordinate, b.centerX+half),
		max(-maxBorderCoordinate, b.centerZ-half), min(maxBorderCoordinate, b.centerZ+half)
}

// borderContainsBlock tests the block containing (x, z) against this
// tick's geometry, including the previous diameter during a transition.
func (s *Server) borderContainsBlock(dim string, x, z float64) bool {
	b := s.borderFor(dim)
	s.borderMu.Lock()
	minX, maxX, minZ, maxZ := b.bounds()
	s.borderMu.Unlock()
	bx, bz := math.Floor(x), math.Floor(z)
	return bx >= minX && bx < maxX && bz >= minZ && bz < maxZ
}

// advanceWorldBordersOwned caches the diameter at each admitted world tick.
func (s *Server) advanceWorldBordersOwned() {
	s.borderMu.Lock()
	defer s.borderMu.Unlock()
	for _, b := range s.borders {
		l := &b.lerp
		if l.remaining == 0 {
			continue
		}
		l.remaining--
		if l.remaining == 0 {
			b.resize(l.target, 0)
			continue
		}
		fraction := (float64(l.duration) - float64(l.remaining)) / float64(l.duration)
		l.previous = b.size
		b.size = l.target
		if fraction < 1 {
			b.size = l.from + float64(fraction*(l.target-l.from))
		}
	}
}

func defaultBorder() *border {
	return &border{
		size:           maxBorderSize,
		warnBlocks:     5,
		warnTimeTicks:  300,
		damagePerBlock: 0.2,
		damageSafeZone: 5,
	}
}

// borderFor returns the sender-dimension border, creating it lazily.
func (s *Server) borderFor(dim string) *border {
	s.borderMu.Lock()
	defer s.borderMu.Unlock()
	b, ok := s.borders[dim]
	if !ok {
		b = defaultBorder()
		s.borders[dim] = b
	}
	return b
}

// registerWorldBorder wires /worldborder.
func (s *Server) registerWorldBorder() {
	s.registerComponentCommand("worldborder", func(player string, args []string) reply {
		return s.runWorldBorder(player, args)
	})
}

func (s *Server) runWorldBorder(player string, args []string) reply {
	if len(args) == 0 {
		return errTokenEnd("command.unknown.command", 1)
	}
	dim := s.dimOf(player).name
	b := s.borderFor(dim)
	switch args[0] {
	case "get":
		if len(args) > 1 {
			return errToken("command.unknown.argument", 2)
		}
		size := int(math.Floor(b.size + 0.5))
		r := componentReply(translatable("commands.worldborder.get", strconv.Itoa(size)))
		r.result, r.hasResult = size, true
		return r
	case "center":
		return s.runWorldBorderCenter(player, b, dim, args)
	case "set":
		return s.runWorldBorderSet(b, dim, args, false)
	case "add":
		return s.runWorldBorderSet(b, dim, args, true)
	case "damage":
		return s.runWorldBorderDamage(b, args)
	case "warning":
		return s.runWorldBorderWarning(b, dim, args)
	default:
		return errToken("command.unknown.argument", 1)
	}
}

// runWorldBorderCenter implements /worldborder center <x> <z>.
func (s *Server) runWorldBorderCenter(player string, b *border, dim string, args []string) reply {
	if len(args) < 3 {
		return errTokenEnd("command.unknown.command", len(args)+1)
	}
	origin := s.execOrigin(player)
	x, err := parseDouble(args[1], origin[0], true)
	if err != nil {
		return errToken("parsing.double.expected", 2)
	}
	z, err := parseDouble(args[2], origin[2], true)
	if err != nil {
		return errToken("parsing.double.expected", 3)
	}
	if len(args) > 3 {
		return errToken("command.unknown.argument", 4)
	}
	// The two command coordinates arrive at the border as a float vector.
	x, z = float64(float32(x)), float64(float32(z))
	if x == b.centerX && z == b.centerZ {
		return componentReply(commandError("commands.worldborder.center.failed"))
	}
	if !borderCenterInRange(x, z) {
		return componentReply(commandError("commands.worldborder.set.failed.far", float64(maxBorderCoordinate)))
	}
	b.centerX, b.centerZ = x, z
	var pkt protocol.Buffer
	pkt.Double(x)
	pkt.Double(z)
	s.broadcastToDim(dim, nil, LatestVersion().IDs.PlaySetBorderCenter, pkt.Bytes())
	return opsEchoReply(translatable("commands.worldborder.center.success",
		strconv.FormatFloat(x, 'f', 2, 64), strconv.FormatFloat(z, 'f', 2, 64)))
}

// runWorldBorderSet implements /worldborder set|add <size> [time].
func (s *Server) runWorldBorderSet(b *border, dim string, args []string, add bool) reply {
	if len(args) < 2 {
		return errTokenEnd("command.unknown.command", len(args)+1)
	}
	v, err := strconv.ParseFloat(args[1], 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return errToken("parsing.double.expected", 2)
	}
	if v < -maxBorderSize {
		return errToken("argument.double.low", 2, float64(-maxBorderSize), v)
	}
	if v > maxBorderSize {
		return errToken("argument.double.big", 2, float64(maxBorderSize), v)
	}
	var ticks int32
	if len(args) > 2 {
		var bad int32
		var ok bool
		ticks, bad, ok = parseTimeArg(args[2])
		if !ok {
			return errToken("parsing.float.expected", 3)
		}
		if bad < 0 {
			return errTokenEnd("argument.time.tick_count_too_low", 3, int32(0), bad)
		}
	}
	if len(args) > 3 {
		return errToken("command.unknown.argument", 4)
	}
	old := b.size
	duration := int64(ticks)
	if add {
		v += old
		if len(args) > 2 {
			duration += b.lerp.remaining
		}
	}
	if old == v {
		return componentReply(commandError("commands.worldborder.set.failed.nochange"))
	}
	if v < 1 {
		return componentReply(commandError("commands.worldborder.set.failed.small"))
	}
	if v > maxBorderSize {
		return componentReply(commandError("commands.worldborder.set.failed.big", float64(maxBorderSize)))
	}
	b.resize(v, duration)
	if duration <= 0 {
		var pkt protocol.Buffer
		pkt.Double(v)
		s.broadcastToDim(dim, nil, LatestVersion().IDs.PlaySetBorderSize, pkt.Bytes())
		return opsEchoReply(translatable("commands.worldborder.set.immediate",
			strconv.FormatFloat(v, 'f', 1, 64)))
	}
	var pkt protocol.Buffer
	pkt.Double(old)
	pkt.Double(v)
	pkt.VarLong(duration)
	s.broadcastToDim(dim, nil, LatestVersion().IDs.PlaySetBorderLerpSize, pkt.Bytes())
	key := "commands.worldborder.set.grow"
	if v < old {
		key = "commands.worldborder.set.shrink"
	}
	return opsEchoReply(translatable(key,
		strconv.FormatFloat(v, 'f', 1, 64),
		strconv.FormatFloat(float64(duration)/20, 'f', 2, 64)))
}

// runWorldBorderDamage implements /worldborder damage amount|buffer
// <f> — values the client never sees a packet for.
func (s *Server) runWorldBorderDamage(b *border, args []string) reply {
	if len(args) < 2 {
		return errTokenEnd("command.unknown.command", len(args)+1)
	}
	var key string
	switch args[1] {
	case "amount":
		key = "commands.worldborder.damage.amount.success"
	case "buffer":
		key = "commands.worldborder.damage.buffer.success"
	default:
		return errToken("command.unknown.argument", 2)
	}
	if len(args) < 3 {
		return errTokenEnd("command.unknown.command", len(args)+1)
	}
	v, err := strconv.ParseFloat(args[2], 32)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return errToken("parsing.float.expected", 3)
	}
	if v < 0 {
		return errToken("argument.float.low", 3, float32(0), float32(v))
	}
	if len(args) > 3 {
		return errToken("command.unknown.argument", 4)
	}
	if args[1] == "amount" {
		b.damagePerBlock = v
	} else {
		b.damageSafeZone = v
	}
	return opsEchoReply(translatable(key, strconv.FormatFloat(v, 'f', 2, 32)))
}

// runWorldBorderWarning takes a tick duration or an integer distance.
// The time update and SavedData store ticks. The reply displays seconds.
func (s *Server) runWorldBorderWarning(b *border, dim string, args []string) reply {
	if len(args) < 2 {
		return errTokenEnd("command.unknown.command", len(args)+1)
	}
	if args[1] != "time" && args[1] != "distance" {
		return errToken("command.unknown.argument", 2)
	}
	if len(args) < 3 {
		return errTokenEnd("command.unknown.command", len(args)+1)
	}
	if len(args) > 3 {
		return errToken("command.unknown.argument", 4)
	}
	if args[1] == "time" {
		t, bad, ok := parseTimeArg(args[2])
		if !ok {
			return errToken("parsing.float.expected", 3)
		}
		if bad < 0 {
			return errTokenEnd("argument.time.tick_count_too_low", 3, int32(0), bad)
		}
		if t == b.warnTimeTicks {
			return componentReply(commandError("commands.worldborder.warning.time.failed"))
		}
		b.warnTimeTicks = t
		var pkt protocol.Buffer
		pkt.VarInt(t)
		s.broadcastToDim(dim, nil, LatestVersion().IDs.PlaySetBorderWarningDelay, pkt.Bytes())
		return opsEchoReply(translatable("commands.worldborder.warning.time.success",
			strconv.FormatFloat(float64(t)*0.05, 'f', 2, 64)))
	}
	n, err := strconv.ParseInt(args[2], 10, 32)
	if err != nil {
		return errToken("parsing.int.expected", 3)
	}
	if n < 0 {
		return errToken("argument.integer.low", 3, int32(0), int32(n))
	}
	if int32(n) == b.warnBlocks {
		return componentReply(commandError("commands.worldborder.warning.distance.failed"))
	}
	b.warnBlocks = int32(n)
	var pkt protocol.Buffer
	pkt.VarInt(int32(n))
	s.broadcastToDim(dim, nil, LatestVersion().IDs.PlaySetBorderWarnDistance, pkt.Bytes())
	return opsEchoReply(translatable("commands.worldborder.warning.distance.success",
		int32(n)))
}
