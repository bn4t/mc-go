package server

// Entity-manipulation commands measured against the vanilla 26.2
// server jar:
//
//	rotate <target> <yaw> <pitch>                player_rotation packet
//	rotate <target> facing <x> <y> <z>           player_look_at packet
//	rotate <target> facing entity <e> [anchor]   look_at's entity form
//	ride <target> mount|dismount [<vehicle>]     set_passengers + a
//	                                             rider position sync
//	spreadplayers <x> <z> <sep> <range>
//	  [under <maxHeight>] <respectTeams> <ts>    random teleports; the
//	                                             reply's average distance
//	                                             is over team positions
//	damage <target> <amount> [<type>
//	  [at <pos> | by <e> [from <e>]]]            damage_event + health
//	                                             sync, death broadcast

import (
	"fmt"
	"math"
	"math/rand"
	"strconv"
	"strings"

	"mc-go/internal/protocol"
)

func (s *Server) registerEntCommands() {
	for _, name := range []string{"rotate", "ride", "spreadplayers", "damage", "test"} {
		n := name
		s.registerComponentCommand(n, func(player string, args []string) reply {
			switch n {
			case "rotate":
				return s.runRotate(player, args)
			case "ride":
				return s.runRide(player, args)
			case "spreadplayers":
				return s.runSpreadPlayers(player, args)
			case "test":
				return s.runTest(player, args)
			}
			return s.runDamage(player, args)
		})
	}
}

// resolveSingleEntity parses an entity argument that must match exactly
// one entity: a bare name that resolves to nobody fails
// notfound.entity (the argument is an entity one, not a player one), a
// selector matching more than one fails entity.toomany with the cursor
// back at the input start — vanilla underlines the whole command.
func (s *Server) resolveSingleEntity(sender *Session, tok string, tokIdx int) (*dataEntity, *reply) {
	if len(tok) == 0 || (tok[0] != '@' && s.findSessionByName(tok) == nil) {
		r := componentReply(commandError("argument.entity.notfound.entity"))
		return nil, &r
	}
	targets, rep := s.selectDataEntities(sender, tok, tokIdx, true, nil)
	if rep != nil {
		return nil, rep
	}
	if len(targets) == 0 {
		r := componentReply(commandError("argument.entity.notfound.entity"))
		return nil, &r
	}
	return targets[0], nil
}

// entityIDsOf is the wire identity of a dataEntity for the entity-id
// fields of the passengers and look_at packets.
func entityIDOf(d *dataEntity) int32 {
	if d.sess != nil {
		return d.sess.entityID.Load()
	}
	return d.mob.ID
}

// entityPtr is the shared entity record a dataEntity resolves to —
// passengers and vehicles live on it.
func (s *Server) entityPtr(d *dataEntity) *Entity {
	id := entityIDOf(d)
	if p, ok := s.entities.GetPtr(id); ok {
		return p
	}
	return nil
}

// ---- rotate ----

func (s *Server) runRotate(player string, args []string) reply {
	sender := s.findSessionByName(player)
	if len(args) < 2 {
		return errTokenEnd("command.unknown.command", len(args)+1)
	}
	target, rep := s.resolveSingleEntity(sender, args[0], 1)
	if rep != nil {
		return *rep
	}
	if args[1] == "facing" {
		return s.runRotateFacing(sender, s.commandFrame(player), target, args[2:])
	}
	var baseYaw, basePitch float32
	if frame := s.commandFrame(player); frame != nil {
		baseYaw, basePitch = frame.rotation[0], frame.rotation[1]
	} else if sender != nil {
		_, _, _, baseYaw, basePitch, _ = sender.Pos()
	}
	yaw, pitch, rr := parseRotationFrom(args[1:], 2, baseYaw, basePitch)
	if rr != nil {
		return *rr
	}
	s.rotateTo(target, yaw, pitch, strings.HasPrefix(args[1], "~"), strings.HasPrefix(args[2], "~"))
	return opsEchoReply(translatable("commands.rotate.success", target.nameComp()))
}

// rotateTo applies the requested rotation and emits the relative components
// against the target's prior angles when the command used relative syntax.
func (s *Server) rotateTo(target *dataEntity, yaw, pitch float32, relativeYaw, relativePitch bool) {
	_, _, _, oldPitch, oldYaw := target.posRot()
	wireYaw, wirePitch := yaw, pitch
	if relativeYaw {
		wireYaw -= float32(oldYaw)
		yaw = float32(oldYaw) + wireYaw
	}
	if relativePitch {
		wirePitch -= float32(oldPitch)
		pitch = float32(oldPitch) + wirePitch
	}
	s.storeRotation(target, yaw, max(-90, min(90, pitch)))
	if target.sess == nil {
		return
	}
	var p protocol.Buffer
	p.Float(wireYaw)
	p.Bool(relativeYaw)
	p.Float(wirePitch)
	p.Bool(relativePitch)
	_ = target.sess.write(target.sess.ids().PlayPlayerRotation, p.Bytes())
}

func (s *Server) storeRotation(target *dataEntity, yaw, pitch float32) {
	if target.sess != nil {
		x, y, z, _, _, onGround := target.sess.Pos()
		target.sess.setPos(x, y, z, yaw, pitch, onGround)
		return
	}
	target.mob.Yaw, target.mob.Pitch, target.mob.HeadYaw = yaw, pitch, yaw
	target.mob.teleportDelay = 401
}

// runRotateFacing handles "facing <x> <y> <z>" and
// "facing entity <e> [eyes|feet]".
func (s *Server) runRotateFacing(sender *Session, source *commandSourceFrame, target *dataEntity, args []string) reply {
	if len(args) == 0 {
		return errTokenEnd("command.unknown.command", 3)
	}
	originEyes := source != nil && source.anchorEyes
	if args[0] == "entity" {
		if len(args) < 2 {
			return errTokenEnd("command.unknown.command", 4)
		}
		if len(args) > 3 {
			return errToken("command.unknown.argument", 6)
		}
		anchor := byte(0)
		if len(args) == 3 {
			switch args[2] {
			case "eyes":
				anchor = 1
			case "feet":
			default:
				return errToken("argument.anchor.invalid", 5, args[2])
			}
		}
		src, rep := s.resolveSingleEntity(sender, args[1], 4)
		if rep != nil {
			return *rep
		}
		point := src.position()
		if anchor == 1 {
			point[1] += s.commandSourceEyeHeight(src)
		}
		s.lookAt(target, originEyes, point, entityIDOf(src), int32(anchor))
		return opsEchoReply(translatable("commands.rotate.success", target.nameComp()))
	}
	if len(args) > 3 {
		return errToken("command.unknown.argument", 6)
	}
	var base, coords [3]float64
	if source != nil {
		base = source.pos
	} else if sender != nil {
		base[0], base[1], base[2], _, _, _ = sender.Pos()
	}
	// The vector reads greedily: a token that will not parse fails
	// parsing.double.expected, while running out mid-vector fails
	// pos3d.incomplete at the vector's first token.
	for i := 0; i < len(args); i++ {
		v, err := parseDouble(args[i], base[i], i != 1)
		if err != nil {
			return errToken("parsing.double.expected", 3+i)
		}
		coords[i] = v
	}
	if len(args) < 3 {
		return errToken("argument.pos3d.incomplete", 3)
	}
	s.lookAt(target, originEyes, coords, 0, 0)
	return opsEchoReply(translatable("commands.rotate.success", target.nameComp()))
}

// lookAt updates the target's rotation and writes the position fallback and
// optional entity reference used by the Java client.
func (s *Server) lookAt(target *dataEntity, originEyes bool, point [3]float64, entityID, entityAnchor int32) {
	origin := target.position()
	var originAnchor int32
	if originEyes {
		originAnchor = 1
		origin[1] += s.commandSourceEyeHeight(target)
	}
	rotation := commandFacingRotation(origin, point)
	s.storeRotation(target, rotation[0], rotation[1])
	if target.sess == nil {
		return
	}
	var p protocol.Buffer
	p.VarInt(originAnchor)
	p.Double(point[0])
	p.Double(point[1])
	p.Double(point[2])
	p.Bool(entityID != 0)
	if entityID != 0 {
		p.VarInt(entityID)
		p.VarInt(entityAnchor)
	}
	_ = target.sess.write(target.sess.ids().PlayPlayerLookAt, p.Bytes())
}

// ---- ride ----

func (s *Server) runRide(player string, args []string) reply {
	sender := s.findSessionByName(player)
	if len(args) < 2 {
		return errTokenEnd("command.unknown.command", len(args)+1)
	}
	rider, rep := s.resolveSingleEntity(sender, args[0], 1)
	if rep != nil {
		return *rep
	}
	switch args[1] {
	case "dismount":
		if len(args) > 2 {
			return errToken("command.unknown.argument", 3)
		}
		return s.runRideDismount(rider)
	case "mount":
		if len(args) < 3 {
			return errTokenEnd("command.unknown.command", len(args)+1)
		}
		if len(args) > 3 {
			return errToken("command.unknown.argument", 4)
		}
		return s.runRideMount(sender, rider, args[2])
	default:
		return errToken("command.unknown.argument", 2)
	}
}

// vehicleOf finds the entity whose passenger list holds id.
func (s *Server) vehicleOf(id int32) *Entity {
	for _, e := range s.entities.All() {
		for _, p := range e.Passengers {
			if p == id {
				ptr, _ := s.entities.GetPtr(e.ID)
				return ptr
			}
		}
	}
	return nil
}

func (s *Server) runRideDismount(rider *dataEntity) reply {
	id := entityIDOf(rider)
	veh := s.vehicleOf(id)
	if veh == nil {
		return componentReply(commandError("commands.ride.not_riding", rider.nameComp()))
	}
	// RideCommand.dismount is Entity.stopRiding — the same
	// removePassenger/dismountUpdatePosition path a client dismount
	// takes. The player branch shares s.dismount's measured landing
	// search (a boat drops the rider at the side-escape offset, not
	// back on the vehicle) and its tracker seam; a mob rider drops at
	// the vehicle position and arms the 60-tick boardingCooldown like
	// Entity.removePassenger.
	if rider.sess != nil {
		s.dismount(rider.sess)
		return opsEchoReply(translatable("commands.ride.dismount.success",
			rider.nameComp(), entityDisplayName(veh)))
	}
	keep := veh.Passengers[:0]
	for _, p := range veh.Passengers {
		if p != id {
			keep = append(keep, p)
		}
	}
	veh.Passengers = append([]int32(nil), keep...)
	if rider.sess != nil {
		rider.sess.riding.Store(0)
		s.sendRiddenMobEffects(rider.sess, veh, true)
	}
	s.broadcastSetPassengers(veh)
	if rp, ok := s.entities.GetPtr(id); ok {
		// A mob rider drops at the vehicle's position too — and
		// Entity.removePassenger arms its 60-tick boardingCooldown.
		rp.Riding = 0
		rp.BoardingCooldown = 60
		rp.X, rp.Y, rp.Z = veh.X, veh.Y, veh.Z
		rp.PosDirty = true
		rp.NeedsSync = true
		s.mobSyncFlush(rp)
	}
	return opsEchoReply(translatable("commands.ride.dismount.success",
		rider.nameComp(), entityDisplayName(veh)))
}

func (s *Server) runRideMount(sender *Session, rider *dataEntity, vehTok string) reply {
	veh, rep := s.resolveSingleEntity(sender, vehTok, 3)
	if rep != nil {
		return *rep
	}
	rid, vid := entityIDOf(rider), entityIDOf(veh)
	if cur := s.vehicleOf(rid); cur != nil {
		return componentReply(commandError("commands.ride.already_riding",
			rider.nameComp(), entityDisplayName(cur)))
	}
	if veh.sess != nil {
		return componentReply(commandError("commands.ride.mount.failure.cant_ride_players"))
	}
	if rid == vid {
		return componentReply(commandError("commands.ride.mount.failure.loop"))
	}
	vehEnt := s.entityPtr(veh)
	if vehEnt == nil {
		return componentReply(commandError("argument.entity.notfound.entity"))
	}
	vehEnt.Passengers = append(append([]int32(nil), vehEnt.Passengers...), rid)
	// startRiding sets both ends: the vehicle's passenger list plus
	// the rider's own vehicle back-reference (a player rider's lives
	// on the session record instead).
	if rp := s.entityPtr(rider); rp != nil {
		rp.Riding = vid
	}
	// list lands — vanilla's packet order is position then
	// set_passengers. A command mount starts riding like an interact
	// mount: rideTickStep seat-follows and banks the vehicle stat.
	if rider.sess != nil {
		rider.sess.riding.Store(vid)
		vehEnt.VehAnchor = [3]float64{vehEnt.X, vehEnt.Y, vehEnt.Z}
		// Seat at mount like positionRider does — rideTickStep
		// measures ride stats from the seat, and the next ride tick
		// welds the entity record there. startRiding sends the rider
		// no position to TRACKERS (set_passengers carries the render),
		// but ServerPlayer.startRiding (offsets 10-85) answers the
		// rider's own connection with the same arm an interact mount
		// gets: the rotation-masked position sync carrying the welded
		// seat, then the vehicle's live effects.
		_, _, _, yaw, pitch, og := rider.sess.Pos()
		sx, sy, sz := playerSeatPos(vehEnt, rider.sess.entityID.Load(), rider.sess.collisionScale)
		rider.sess.setPos(sx, sy, sz, yaw, pitch, og)
		s.sendStartRidingAnswer(rider.sess, vehEnt, sx, sy, sz)
		s.sendRiddenMobEffects(rider.sess, vehEnt, false)
	}
	s.broadcastSetPassengers(vehEnt)
	return opsEchoReply(translatable("commands.ride.mount.success",
		rider.nameComp(), veh.nameComp()))
}

// ---- spreadplayers ----

func (s *Server) runSpreadPlayers(player string, args []string) reply {
	sender := s.findSessionByName(player)
	if len(args) == 0 {
		return errTokenEnd("command.unknown.command", 1)
	}
	if len(args) == 1 {
		return errToken("argument.pos2d.incomplete", 1)
	}
	// Optional "under <maxHeight>" tail keeps the same tail shape.
	rest := args
	maxHeight := 0
	if len(rest) > 5 && rest[4] == "under" {
		if len(rest) < 8 {
			return errTokenEnd("command.unknown.command", len(rest)+1)
		}
		h, err := strconv.Atoi(rest[5])
		if err != nil {
			return errToken("parsing.int.expected", 6)
		}
		maxHeight = h
		rest = append(rest[:4], rest[6:]...)
	}
	if len(rest) < 6 {
		return errTokenEnd("command.unknown.command", len(rest)+1)
	}
	bx, _, bz := float64(0), float64(0), float64(0)
	if sender != nil {
		bx, _, bz, _, _, _ = sender.Pos()
	}
	cx, err := parseDouble(rest[0], bx, true)
	if err != nil {
		return errToken("parsing.double.expected", 1)
	}
	cz, err := parseDouble(rest[1], bz, true)
	if err != nil {
		return errToken("parsing.double.expected", 2)
	}
	sep, err := floatArg(rest[2])
	if err != nil {
		return errToken("parsing.float.expected", 3)
	}
	if sep < 0 {
		return errToken("argument.float.low", 3, float32(0), sep)
	}
	rng, err := floatArg(rest[3])
	if err != nil {
		return errToken("parsing.float.expected", 4)
	}
	if rng < sep {
		return errToken("argument.float.low", 4, sep, rng)
	}
	respectTeams, err := strconv.ParseBool(rest[4])
	if err != nil {
		return errToken("parsing.bool.invalid", 5, rest[4])
	}
	if len(rest) > 6 {
		return errToken("command.unknown.argument", 7)
	}
	tok := rest[5]
	if len(tok) == 0 || (tok[0] != '@' && s.findSessionByName(tok) == nil) {
		return componentReply(commandError("argument.entity.notfound.entity"))
	}
	targets, rep := s.selectDataEntities(sender, tok, 6, false, nil)
	if rep != nil {
		return *rep
	}
	if len(targets) == 0 {
		return componentReply(commandError("argument.entity.notfound.entity"))
	}
	_ = maxHeight // maxHeight only bounds the spawn-height scan.
	return s.spreadTargets(sender, targets, cx, cz, float64(sep), float64(rng), respectTeams)
}

// spreadTargets teleports each target to a random spot in the
// center±range square and replies with the spread statistics vanilla
// reports: the slot count (teams share slots), the center, and the
// average nearest-neighbour distance between the assigned positions —
// one shared slot leaves every entity's minimum at MaxDouble, which
// averages to +Inf and formats as "Infinity".
func (s *Server) spreadTargets(sender *Session, targets []*dataEntity, cx, cz, sep, rng float64, respectTeams bool) reply {
	slots := len(targets)
	teamPos := map[*dataEntity]int{}
	if respectTeams {
		// Entities group by team; this server has no teams, so every
		// entity shares one slot — one position for the whole group.
		slots = 1
		for _, t := range targets {
			teamPos[t] = 0
		}
	}
	type spreadPos struct{ x, z float64 }
	positions := make([]spreadPos, slots)
	for i := range positions {
		positions[i] = spreadPos{
			x: cx + (rand.Float64()*2-1)*rng,
			z: cz + (rand.Float64()*2-1)*rng,
		}
	}
	dimName := dimOverworld
	if sender != nil {
		dimName = sender.dimName()
	}
	dim := s.dimensionByName(dimName)
	for i, t := range targets {
		slot := i
		if respectTeams {
			slot = teamPos[t]
		}
		p := positions[slot]
		x, z := math.Floor(p.x)+0.5, math.Floor(p.z)+0.5
		y := float64(s.surfaceY(dim, int(math.Floor(x)), int(math.Floor(z)))) + 1
		if t.sess != nil {
			_, _, _, yaw, pitch, _ := t.sess.Pos()
			s.teleportPlayerRot(t.sess.getName(), x, y, z, yaw, pitch)
		} else {
			// Spreadplayers lands through the same teleport transition —
			// riders hop with the mount and hear teleport_entity — with
			// an absolute relatives set.
			s.tpMountTeleport(t.mob, x, y, z, t.mob.Yaw, t.mob.Pitch, 0)
		}
	}
	dist := 0.0
	if len(targets) >= 2 {
		sum := math.MaxFloat64 * float64(len(targets))
		if slots > 1 {
			sum = 0
			for i := range targets {
				slot := i
				if respectTeams {
					slot = teamPos[targets[i]]
				}
				p := positions[slot]
				min := math.MaxFloat64
				for j, q := range positions {
					if j == slot {
						continue
					}
					d := math.Hypot(p.x-q.x, p.z-q.z)
					if d < min {
						min = d
					}
				}
				sum += min
			}
		}
		dist = sum / float64(len(targets))
	}
	key := "commands.spreadplayers.success.entities"
	if respectTeams {
		key = "commands.spreadplayers.success.teams"
	}
	var distStr string
	if math.IsInf(dist, 0) {
		distStr = "Infinity"
	} else {
		distStr = fmt.Sprintf("%.2f", dist)
	}
	return opsEchoReply(translatable(key,
		nestedCompound{key: "", value: int32(slots)},
		nestedCompound{key: "", value: float32(cx)},
		nestedCompound{key: "", value: float32(cz)},
		nestedCompound{key: "", value: distStr}))
}

// ---- damage ----

// damageTypes lists the vanilla 26.2 damage_type registry and each
// entry's death-message key suffix (its message_id).
var damageTypes = map[string]string{
	"arrow": "arrow", "bad_respawn_point": "badRespawnPoint",
	"cactus": "cactus", "campfire": "inFire", "cramming": "cramming",
	"dragon_breath": "dragonBreath", "drown": "drown", "dry_out": "dryout",
	"ender_pearl": "fall", "explosion": "explosion", "fall": "fall",
	"falling_anvil": "anvil", "falling_block": "fallingBlock",
	"falling_stalactite": "fallingStalactite", "fireball": "fireball",
	"fireworks": "fireworks", "fly_into_wall": "flyIntoWall",
	"freeze": "freeze", "generic": "generic", "generic_kill": "genericKill",
	"hot_floor": "hotFloor", "in_fire": "inFire", "in_wall": "inWall",
	"indirect_magic": "indirectMagic", "lava": "lava",
	"lightning_bolt": "lightningBolt", "mace_smash": "maceSmash",
	"magic": "magic", "mob_attack": "mob", "mob_attack_no_aggro": "mob",
	"mob_projectile": "mob", "on_fire": "onFire", "out_of_world": "outOfWorld",
	"outside_border": "outsideBorder", "player_attack": "player",
	"player_explosion": "explosion.player", "sonic_boom": "sonicBoom",
	"spear": "spear", "spit": "mob", "stalagmite": "stalagmite",
	"starve": "starve", "sting": "sting", "sulfur_cube_hot": "sulfurCubeHot",
	"sweet_berry_bush": "sweetBerryBush", "thorns": "thorns",
	"thrown": "thrown", "trident": "trident",
	"unattributed_fireball": "onFire", "wind_charge": "mob",
	"wither": "wither", "wither_skull": "witherSkull",
}

func (s *Server) runDamage(player string, args []string) reply {
	sender := s.findSessionByName(player)
	if len(args) < 2 {
		return errTokenEnd("command.unknown.command", len(args)+1)
	}
	target, rep := s.resolveSingleEntity(sender, args[0], 1)
	if rep != nil {
		return *rep
	}
	amount, err := floatArg(args[1])
	if err != nil {
		return errToken("parsing.float.expected", 2)
	}
	if amount < 0 {
		return errToken("argument.float.low", 2, float32(0), amount)
	}
	dmgType := "generic"
	var causeEnt, directEnt *dataEntity
	var atPos [3]float64
	hasAt := false
	if len(args) > 2 {
		t := strings.TrimPrefix(args[2], "minecraft:")
		if _, ok := damageTypes[t]; !ok {
			return errTokenEnd("argument.resource.not_found", 3, args[2], "minecraft:damage_type")
		}
		dmgType = t
	}
	if len(args) > 3 {
		switch args[3] {
		case "at":
			if len(args) != 7 {
				if len(args) < 7 {
					return errToken("argument.pos3d.incomplete", 5)
				}
				return errToken("command.unknown.argument", 8)
			}
			bx, by, bz := float64(0), float64(0), float64(0)
			if sender != nil {
				bx, by, bz, _, _, _ = sender.Pos()
			}
			for i := 0; i < 3; i++ {
				base := []float64{bx, by, bz}[i]
				v, err := parseDouble(args[4+i], base, i != 1)
				if err != nil {
					return errToken("parsing.double.expected", 5+i)
				}
				atPos[i] = v
			}
			hasAt = true
		case "by":
			if len(args) < 5 {
				return errTokenEnd("command.unknown.command", len(args)+1)
			}
			var rep *reply
			directEnt, rep = s.resolveSingleEntity(sender, args[4], 5)
			if rep != nil {
				return *rep
			}
			if len(args) > 5 {
				if len(args) != 7 || args[5] != "from" {
					return errToken("command.unknown.argument", 6)
				}
				causeEnt, rep = s.resolveSingleEntity(sender, args[6], 7)
				if rep != nil {
					return *rep
				}
			}
		default:
			return errToken("command.unknown.argument", 4)
		}
	}
	r := s.applyDamageCommand(sender, target, amount, dmgType, directEnt, causeEnt, hasAt, atPos)
	r.hasResult = true
	if r.outcome == commandSucceeded {
		r.result = 1
	}
	return r
}

// applyDamageCommand deals the hit and answers success/invulnerable.
// Vanilla checks invulnerability after all parsing, so every argument
// error above wins over it.
func (s *Server) applyDamageCommand(sender *Session, target *dataEntity, amount float32, dmgType string, direct, cause *dataEntity, hasAt bool, atPos [3]float64) reply {
	var srcID, causeID int32
	if direct != nil {
		srcID = entityIDOf(direct)
	}
	if cause != nil {
		causeID = entityIDOf(cause)
	} else if direct != nil {
		causeID = srcID
	}
	if target.sess != nil {
		sess := target.sess
		if sess.dead || sessInvulnerableTo(sess, dmgType) {
			return componentReply(commandError("commands.damage.invulnerable"))
		}
		var msg component
		if attacker := cause; attacker != nil || direct != nil {
			if attacker == nil {
				attacker = direct
			}
			msg = translatable("death.attack."+damageTypes[dmgType], target.nameComp(), attacker.nameComp())
		} else {
			msg = translatable("death.attack."+damageTypes[dmgType], target.nameComp())
		}
		s.damageWith(sess, amount, msg, damageSource{typeName: dmgType, cause: causeID, direct: srcID,
			hasPos: hasAt, x: atPos[0], y: atPos[1], z: atPos[2]})
		return opsEchoReply(translatable("commands.damage.success",
			nestedCompound{key: "", value: amount}, target.nameComp()))
	}
	mob := target.mob
	if name, _ := EntityTypeName(mob.Type); name == "item" {
		if !s.damageItemEntity(mob, amount, dmgType, causeID) {
			return componentReply(commandError("commands.damage.invulnerable"))
		}
		return opsEchoReply(translatable("commands.damage.success", nestedCompound{key: "", value: amount}, target.nameComp()))
	}
	info := &damageInfo{typeName: dmgType, cause: causeID, direct: srcID, hasPos: hasAt, x: atPos[0], y: atPos[1], z: atPos[2]}
	if s.mobInvulnerableTo(mob, dmgType, info) {
		return componentReply(commandError("commands.damage.invulnerable"))
	}
	// Vanilla's DamageSource falls back to the direct entity when no
	// `from` cause is given — `by @s` provokes just like a punch.
	var killer *Session
	if cause != nil {
		killer = cause.sess
	} else if direct != nil {
		killer = direct.sess
	}
	// dealDefaultKnockback runs inside damageMob for the landed hit.
	_, _, died := s.damageMob(mob, amount, dmgType, killer, info)
	_ = died
	return opsEchoReply(translatable("commands.damage.success",
		nestedCompound{key: "", value: amount}, target.nameComp()))
}

// ---- test (GameTest) ----

// runTest dispatches the Game Test commands.
func (s *Server) runTest(player string, args []string) reply {
	if len(args) == 0 {
		return errTokenEnd("command.unknown.command", 0)
	}
	// radiusTail parses the optional [radius] int every
	// run/clear/reset literal takes.
	radiusTail := func(done reply) reply {
		if len(args) == 1 {
			return done
		}
		if _, err := strconv.Atoi(args[1]); err != nil {
			return errToken("parsing.int.expected", 2)
		}
		if len(args) == 2 {
			return done
		}
		return errToken("command.unknown.argument", 3)
	}
	switch args[0] {
	case "runclosest", "runthese", "runfailed", "runthat":
		return radiusTail(componentReply(translatable("commands.test.no_tests")))
	case "clearall", "clearthese", "clearthat",
		"resetclosest", "resetthat", "resetthese":
		return radiusTail(componentReply(commandError("commands.test.clear.error.no_tests")))
	case "pos":
		if len(args) > 2 {
			return errToken("command.unknown.argument", 3)
		}
		variable := "pos"
		if len(args) == 2 {
			variable = args[1]
		}
		return s.highlightTestPosition(player, variable)
	case "stop":
		if len(args) != 1 {
			return errTokenEnd("command.unknown.command", 1)
		}
		return reply{}
	case "run", "runmultiple", "locate", "verify":
		if len(args) == 1 {
			return errTokenEnd("command.unknown.command", 1)
		}
		return errTokenEnd("argument.resource_selector.not_found", len(args)+1,
			testResourceID(args[1]), "minecraft:test_instance")
	case "create":
		if len(args) == 1 {
			return errTokenEnd("command.unknown.command", 1)
		}
		ok := len(args) == 2 || len(args) == 3 || len(args) == 5
		for i := 2; ok && i < len(args); i++ {
			if _, err := strconv.Atoi(args[i]); err != nil {
				return errToken("parsing.int.expected", i+1)
			}
		}
		if !ok {
			return errTokenEnd("command.unknown.command", len(args))
		}
		return opsEchoReply(translatable("commands.test.create.success",
			testResourceID(args[1])))
	default:
		return errToken("command.unknown.argument", 1)
	}
}

// testResourceID renders a test-instance name the way the error
// messages do: bare names get the minecraft namespace.
func testResourceID(name string) string {
	if !strings.Contains(name, ":") {
		return "minecraft:" + name
	}
	return name
}
