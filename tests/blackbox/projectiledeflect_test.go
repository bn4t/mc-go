// Projectile deflection parity — vanilla
// (Player.deflectProjectile / Projectile.deflect /
// ProjectileDeflection javap + entity_type tags): a player punch on
// a #redirectable_projectile entity (fireball, wind_charge,
// breeze_wind_charge) deflects it AIM-style — delta := the
// attacker's look angle, owner := the attacker, and
// AbstractHurtingProjectile.onDeflection(flag=true) resets
// accelerationPower to 0.1 — then plays PLAYER_ATTACK_NODAMAGE and
// the attack returns before any damage math. A wither_skull is not
// in the tag: the attack falls through to Projectile.hurtServer
// (always false) and the projectile flies on unchanged.
//
// Projectile.addAdditionalSaveData persists the shared tail:
// Owner as the [I;] uuid array while set, LeftOwner once latched
// (ownerless projectiles latch on their first tick — the expanded
// box never overlaps a missing owner), HasBeenShot unconditionally.
package blackbox

import (
	"math"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// A larger requested view does not mean the client has the columns yet.
// Keep the initial teleport and batch acknowledgements flowing until the
// skull and the whole 64-block fireball tracking lane are resident.
func awaitDeflectionLane(t *testing.T, peer playSession) {
	t.Helper()
	if err := peer.conn.SetDeadline(time.Now().Add(45 * time.Second)); err != nil {
		t.Fatal(err)
	}
	defer peer.conn.SetDeadline(time.Time{})
	missing := map[[2]int32]bool{{-1, 0}: true}
	for z := int32(0); z <= 4; z++ {
		missing[[2]int32{0, z}] = true
	}
	for {
		p, err := peer.pr.ReadPacket()
		if err != nil {
			t.Fatalf("deflection lane missing %v: %v", missing, err)
		}
		switch p.ID {
		case server.IDPlaySyncPos:
			confirmMovePos(p.Data, peer.pw)
		case server.IDPlayChunkData:
			r := protocol.NewPacketReader(p.Data)
			x, a := r.Int()
			z, b := r.Int()
			if a != nil || b != nil {
				t.Fatal("malformed chunk coordinates")
			}
			delete(missing, [2]int32{x, z})
		case server.IDPlayChunkBatchDone:
			if err := ackChunkBatch(peer.pw); err != nil {
				t.Fatal(err)
			}
			if len(missing) == 0 {
				return
			}
		case server.IDPlayKeepAliveCB:
			answerLiveness(t, peer, p)
		}
	}
}

// motionSample is one decoded set_entity_motion delta for a hurting
// projectile (blocks/tick). 26.2 ships deltas as LpVec3 — decoded by
// the shared decodeLpVec3 in wear_parity_test.go.
type motionSample struct {
	x, y, z float64
}

func TestProjectileDeflectParity(t *testing.T) {
	targets := requireBlackboxFiles(t, nil, map[string]string{
		"ops.json": opsJSONFor("Defl"),
	}, nil)
	defer targets.cleanup()

	type obs struct {
		fbMotions  []motionSample
		fbPowers   []float64
		skMotions  []motionSample
		fb2Motions []motionSample // breeze-deflected fireball
		fb2Powers  []float64
		removed    bool
		sounds     []int32 // PlaySound registry ids (soundID+1 on the wire)
	}
	perLeg := map[string]*obs{}
	ownerInts := map[string][]string{}

	for _, tg := range []struct{ tag, addr string }{
		{"vanilla", targets.vanilla},
		{"mc-go", targets.mcgo},
	} {
		conn, pr, pw := joinPlayBlackbox(t, tg.addr, "Defl")
		t.Cleanup(func() { conn.Close() })
		sendClientInformationVD(t, pw, 24)
		awaitDeflectionLane(t, playSession{conn: conn, pr: pr, pw: pw})
		sink := newChatSinkTP(pr, pw)
		sendCommand(t, pw, "tp @s 0 -59 0 0 0")
		// dataGetLine drains mc-go's synchronous command queue —
		// the sendWindow stall would otherwise burst the setup.
		dataGetLine(t, sink, pw, "@s", "Pos")

		// Clean corridors + entity sweep so no stale mob or block
		// eats a fireball mid-flight. The punch lane flies +z from
		// z=2, the breeze lane approaches -z from z=9 — both need
		// clear air along the z axis, not just x.
		sendCommand(t, pw, "fill -6 -61 0 40 -56 4 minecraft:air")
		sendCommand(t, pw, "fill -2 -61 4 2 -56 60 minecraft:air")
		sendCommand(t, pw, "kill @e[type=!minecraft:player,x=-8,y=-64,z=-2,dx=50,dy=10,dz=66]")
		dataGetLine(t, sink, pw, "@s", "Pos")

		// Still fireball in reach at z=2; a second skull lane at
		// x=-2 proves the non-redirectable branch.
		sendCommand(t, pw, "summon minecraft:fireball 0 -59 2 {Motion:[0.0d,0.0d,0.0d]}")
		sendCommand(t, pw, "summon minecraft:wither_skull -2 -59 2 {Motion:[0.0d,0.0d,0.0d]}")

		fbType, _ := server.EntityTypeID("fireball")
		skType, _ := server.EntityTypeID("wither_skull")
		var fbEid, skEid, fb2Eid int32
		o := &obs{}
		// collect parses every drained line — entity spawns feed the
		// eid harvest, wire packets feed the obs — so no take() can
		// silently discard an emit between phases.
		collect := func(l string) {
			pref, rest, ok := strings.Cut(l, ":")
			if !ok {
				return
			}
			r := protocol.NewPacketReader([]byte(rest))
			switch pref {
			case "0x1": // add_entity: id + UUID16 + type + pos + rot
				id, e1 := r.VarInt()
				_, e2 := r.Read(16)
				typ, e3 := r.VarInt()
				if e1 != nil || e2 != nil || e3 != nil {
					return
				}
				if typ == fbType && fbEid == 0 {
					fbEid = id
				} else if typ == fbType && fb2Eid == 0 {
					fb2Eid = id
				}
				if typ == skType && skEid == 0 {
					skEid = id
				}
			case "0x65": // set_entity_motion: id + LpVec3
				id, e1 := r.VarInt()
				mx, my, mz, _ := decodeLpVec3(r)
				if e1 != nil {
					return
				}
				if id == fbEid {
					o.fbMotions = append(o.fbMotions, motionSample{mx, my, mz})
				}
				if id == skEid {
					o.skMotions = append(o.skMotions, motionSample{mx, my, mz})
				}
				if id == fb2Eid {
					o.fb2Motions = append(o.fb2Motions, motionSample{mx, my, mz})
				}
			case "0x87": // projectile_power: id + double power
				id, e1 := r.VarInt()
				pw2, e2 := r.Double()
				if e1 != nil || e2 != nil {
					return
				}
				if id == fbEid {
					o.fbPowers = append(o.fbPowers, pw2)
				}
				if id == fb2Eid {
					o.fb2Powers = append(o.fb2Powers, pw2)
				}
			case "0x4d": // remove_entities
				for {
					id, e1 := r.VarInt()
					if e1 != nil {
						break
					}
					if id == fbEid || id == skEid || id == fb2Eid {
						o.removed = true
					}
				}
			case "0x75": // sound: VarInt id(+1), source, x*8, y*8, z*8, vol, pitch, seed
				snd, e1 := r.VarInt()
				if e1 != nil {
					return
				}
				o.sounds = append(o.sounds, snd)
			case "0x74": // sound_entity: VarInt id(+1), source, entityID, vol, pitch, seed
				snd, e1 := r.VarInt()
				if e1 != nil {
					return
				}
				o.sounds = append(o.sounds, snd)
			}
		}
		// dataGetLine would clear the sink and eat the add_entity
		// packets — harvest with take() until both eids land.
		deadline := time.Now().Add(5 * time.Second)
		for (fbEid == 0 || skEid == 0) && time.Now().Before(deadline) {
			for _, l := range sink.take() {
				collect(l)
			}
			if fbEid == 0 || skEid == 0 {
				time.Sleep(50 * time.Millisecond)
			}
		}
		if fbEid == 0 || skEid == 0 {
			conn.Close()
			t.Fatalf("%s: spawns missing (fb=%d sk=%d)", tg.tag, fbEid, skEid)
		}

		// Player at (0,-59,0) yaw 0 pitch 0 → look angle (0,0,1) —
		// the post-deflect delta both legs must emit exactly.
		_ = sendMovePosRotPitch(pw, 0, -59, 0, 0, 0)
		time.Sleep(150 * time.Millisecond)

		attack := func(eid int32) {
			var b protocol.Buffer
			b.VarInt(eid)
			_ = pw.WritePacket(server.IDPlayAttackSB, b.Bytes())
		}
		attack(fbEid)
		time.Sleep(120 * time.Millisecond)
		attack(skEid)
		// The deflect emit lands within a tracker tick; the drift
		// gates then keep emitting while |Δv| clears the floor —
		// ~2s covers several updateInterval-10 boundaries.
		time.Sleep(2000 * time.Millisecond)

		// Lane C: a breeze (the only deflects_projectiles member)
		// reverses an incoming fireball — hitTargetOrDeflectSelf
		// fires before onHit, so the fireball bounces instead of
		// exploding: delta *= -0.5 (z -0.5 -> +0.25), acceleration
		// power halves to 0.05, yaw flips ~180.
		sendCommand(t, pw, "summon minecraft:breeze 0 -59 4 {NoAI:1b}")
		sendCommand(t, pw, "summon minecraft:fireball 0 -59 9 {Motion:[0.0d,0.0d,-0.5d]}")
		deadline = time.Now().Add(5 * time.Second)
		for fb2Eid == 0 && time.Now().Before(deadline) {
			for _, l := range sink.take() {
				collect(l)
			}
			if fb2Eid == 0 {
				time.Sleep(50 * time.Millisecond)
			}
		}
		if fb2Eid == 0 {
			conn.Close()
			t.Fatalf("%s: lane-C fireball spawn missing", tg.tag)
		}
		// ~8 ticks to reach the breeze box plus drift-gate time.
		time.Sleep(2000 * time.Millisecond)
		for _, l := range sink.take() {
			collect(l)
		}
		perLeg[tg.tag] = o
		t.Logf("%s eids fb=%d sk=%d fb2=%d | fb motions=%v powers=%v | sk=%v | fb2 motions=%v powers=%v | sounds=%v removed=%v",
			tg.tag, fbEid, skEid, fb2Eid, o.fbMotions, o.fbPowers, o.skMotions, o.fb2Motions, o.fb2Powers, o.sounds, o.removed)

		// NBT tail: Owner [I;], LeftOwner/HasBeenShot bools on the
		// PUNCHED fireball — it outruns the reversed one, so
		// sort=furthest picks it deterministically. The skull's
		// Motion must still be zeroed.
		owner := dataGetLine(t, sink, pw, "@e[type=minecraft:fireball,limit=1,sort=furthest]", "Owner")
		shot := dataGetLine(t, sink, pw, "@e[type=minecraft:fireball,limit=1,sort=furthest]", "HasBeenShot")
		left := dataGetLine(t, sink, pw, "@e[type=minecraft:fireball,limit=1,sort=furthest]", "LeftOwner")
		motion := dataGetLine(t, sink, pw, "@e[type=minecraft:wither_skull,limit=1,sort=nearest]", "Motion")
		t.Logf("%s Owner=%q HasBeenShot=%q LeftOwner=%q skullMotion=%q", tg.tag, owner, shot, left, motion)
		ownerInts[tg.tag] = snbtIntDigits(owner)
		if len(ownerInts[tg.tag]) != 4 {
			t.Errorf("%s: fireball Owner not a 4-int uuid array (%q)", tg.tag, owner)
		}
		if !strings.Contains(shot, "text\x00\x011") || !strings.Contains(shot, "text\x00\x01b") {
			t.Errorf("%s: HasBeenShot not 1b (%q)", tg.tag, shot)
		}
		if !strings.Contains(left, "text\x00\x011") || !strings.Contains(left, "text\x00\x01b") {
			t.Errorf("%s: LeftOwner not 1b (%q)", tg.tag, left)
		}
		if strings.Contains(motion, "0.5") || strings.Contains(motion, "1.0d") {
			t.Errorf("%s: wither_skull was deflected (%q)", tg.tag, motion)
		}
		conn.Close()
	}

	mv, mg := perLeg["vanilla"], perLeg["mc-go"]

	// Owner uuid ints must be identical — same offline-player uuid
	// on both legs.
	if len(ownerInts["vanilla"]) == 4 && len(ownerInts["mc-go"]) == 4 {
		for i := 0; i < 4; i++ {
			if ownerInts["vanilla"][i] != ownerInts["mc-go"][i] {
				t.Errorf("Owner int %d: vanilla %s mc-go %s", i, ownerInts["vanilla"][i], ownerInts["mc-go"][i])
			}
		}
	}

	bad := false
	// The fireball's post-punch emits: the first is the deflect
	// delta itself — the attacker's look angle (0,0,1) — and every
	// later emit is a drift gate. The gates can land one tick
	// apart between legs (the punch is processed mid-tick against
	// each server's entity pass), so each leg's trajectory is
	// pinned against the analytic applyInertia sequence
	// v_n = 1.9 - 0.9·0.95ⁿ (delta unit + accel 0.1, inertia 0.95)
	// with strictly increasing step counts, and emit counts must
	// match.
	if len(mg.fbMotions) == 0 {
		t.Fatalf("mc-go emitted no fireball motion after the punch")
	}
	if len(mv.fbMotions) == 0 {
		t.Fatalf("vanilla emitted no fireball motion after the punch")
	}
	if math.Abs(mv.fbMotions[0].z-1.0) > 0.02 || math.Abs(mg.fbMotions[0].z-1.0) > 0.02 {
		t.Errorf("deflect delta not the look angle: vanilla %v mc-go %v", mv.fbMotions[0], mg.fbMotions[0])
		bad = true
	}
	for tag, leg := range perLeg {
		if len(leg.fbPowers) != len(leg.fbMotions) {
			t.Errorf("%s fireball motion count %d, power count %d", tag, len(leg.fbMotions), len(leg.fbPowers))
			bad = true
		}
		for i, power := range leg.fbPowers {
			if power != 0.1 {
				t.Errorf("%s fireball power %d = %v, want 0.1", tag, i, power)
				bad = true
			}
		}
	}
	// onCurve fits every emitted magnitude against the analytic
	// applyInertia sequence v_n = asym − (asym−v0)·0.95ⁿ where
	// asym = accel·19 (the fixed point of v += (unit·accel)·0.95);
	// each emit must match an n strictly past the previous hit —
	// drift gates may land one tick apart between legs.
	onCurve := func(samples []motionSample, tag string, v0, accel float64) {
		asym := accel * 19.0
		lastN := -1
		for i, s := range samples {
			mag := math.Sqrt(s.x*s.x + s.y*s.y + s.z*s.z)
			nHit := -1
			for n := lastN + 1; n < 200; n++ {
				v := asym - (asym-v0)*math.Pow(0.95, float64(n))
				if math.Abs(mag-v) < 0.02 {
					nHit = n
					break
				}
			}
			if nHit < 0 {
				t.Errorf("%s emit %d (%v) lies off the inertia curve", tag, i, s)
				bad = true
				return
			}
			lastN = nHit
		}
	}
	onCurve(mv.fbMotions, "vanilla", 1.0, 0.1)
	onCurve(mg.fbMotions, "mc-go", 1.0, 0.1)
	if len(mv.fbMotions) != 5 || len(mg.fbMotions) != 5 {
		t.Errorf("fireball emit count: vanilla %d mc-go %d, want 5 each", len(mv.fbMotions), len(mg.fbMotions))
		bad = true
	}
	if len(mv.skMotions) != len(mg.skMotions) {
		t.Errorf("wither_skull emit count: vanilla %d mc-go %d", len(mv.skMotions), len(mg.skMotions))
		bad = true
	}
	// NODAMAGE thud on the punch — one sound per attack, both legs.
	countSound := func(o *obs, id int32) int {
		c := 0
		for _, s := range o.sounds {
			if s == id {
				c++
			}
		}
		return c
	}
	if countSound(mv, 1305) != countSound(mg, 1305) {
		t.Errorf("nodamage sound count: vanilla %d mc-go %d", countSound(mv, 1305), countSound(mg, 1305))
		bad = true
	}
	// The breeze's PROJECTILE_DEFLECTION lambda wraps REVERSE with
	// entity.breeze.deflect (id 199 → 200 on the wire) played at the
	// deflector's position for every listener in range.
	if countSound(mv, 200) != countSound(mg, 200) {
		t.Errorf("breeze_deflect sound count: vanilla %d mc-go %d", countSound(mv, 200), countSound(mg, 200))
		bad = true
	}

	// Lane C — the breeze reversal. Each leg's fb2 emit sequence
	// splits at the sign flip: approach on the −z curve (seed 0.5,
	// accel 0.1 → asymptote 1.9 magnitude) then post-reversal on
	// the +z curve (seed = 0.5·|approach at hit|, accel 0.05 →
	// asymptote 0.95). The reversal emit itself is the approach
	// delta × −0.5 — somewhere in +0.2..+0.6 — and the power
	// bundle halves to 0.05.
	revIdx := func(o *obs) int {
		for i, s := range o.fb2Motions {
			if s.z > 0.1 {
				return i
			}
		}
		return -1
	}
	checkLaneC := func(o *obs, tag string) int {
		rev := revIdx(o)
		if rev < 0 {
			t.Errorf("%s: fireball never reversed on the breeze (%v)", tag, o.fb2Motions)
			bad = true
			return -1
		}
		if o.fb2Motions[rev].z < 0.2 || o.fb2Motions[rev].z > 0.6 {
			t.Errorf("%s: reversal emit %v out of the ±0.5·approach bound", tag, o.fb2Motions[rev])
			bad = true
		}
		onCurve(o.fb2Motions[:rev], tag, 0.5, 0.1)
		onCurve(o.fb2Motions[rev:], tag, o.fb2Motions[rev].z, 0.05)
		half := false
		for _, p := range o.fb2Powers {
			if math.Abs(p-0.05) < 1e-6 {
				half = true
			}
		}
		if !half {
			t.Errorf("%s: no 0.05 power emit after breeze deflect (%v)", tag, o.fb2Powers)
			bad = true
		}
		return rev
	}
	rv := checkLaneC(mv, "vanilla")
	rg := checkLaneC(mg, "mc-go")
	if rv >= 0 && rg >= 0 && math.Abs(mv.fb2Motions[rv].z-mg.fb2Motions[rg].z) > 0.05 {
		t.Errorf("reversal emit diverged: vanilla %v mc-go %v", mv.fb2Motions[rv], mg.fb2Motions[rg])
		bad = true
	}

	if bad {
		t.FailNow()
	}
}

// snbtIntDigits extracts the signed ints of an [I;] uuid array from a
// /data get reply — the reply renders [, I, ; as separate components,
// so the int digits land per text fragment. Both servers store the
// same offline-player uuid, so the four ints compare across legs.
func snbtIntDigits(line string) []string {
	var out []string
	for m := 0; m+6 < len(line); m++ {
		if line[m:m+5] != "text\x00" {
			continue
		}
		j := m + 6
		start := j
		for j < len(line) && (line[j] == '-' || (line[j] >= '0' && line[j] <= '9')) {
			j++
		}
		if j-start >= 2 || (j-start == 1 && line[start] != '-') {
			out = append(out, line[start:j])
			m = j
		}
	}
	return out
}

// dataGetVec3 reads a 3-component NBT list through /data get —
// the sign-aware sibling of dataGetVec2 for paths that can go
// negative (a reversed arrow's Motion).
func dataGetVec3(t *testing.T, sink *chatSink, pw *protocol.Writer, sel, path string) [3]float64 {
	t.Helper()
	var out [3]float64
	for i := 0; i < 3; i++ {
		sendCommand(t, pw, "data get entity "+sel+" "+path+"["+strconv.Itoa(i)+"]")
		sendCommand(t, pw, "say ZEND")
		deadline := time.Now().Add(6 * time.Second)
		for time.Now().Before(deadline) {
			end := false
			for _, line := range sink.take() {
				if j := strings.Index(line, "data.entity.query"); j >= 0 {
					out[i] = lastNumberSigned(line[:j])
				}
				if strings.Contains(line, "ZEND") {
					end = true
				}
			}
			if end {
				break
			}
			time.Sleep(30 * time.Millisecond)
		}
	}
	return out
}

// TestProjectileDeflectHitsParity pins the remaining deflect arms.
// A projectile's swept segment lands on the single closest entity —
// a redirectable_projectile target (fireball, wind_charge,
// breeze_wind_charge) then takes AIM_DEFLECT inside
// Projectile.onHit: delta := the shooter's look angle, owner :=
// the shooter, accelerationPower := 0.1 — and the shooter's own
// onHitEntity runs after: AbstractHurtingProjectile.hurtServer
// always fails, so a hurting shooter flies on while an
// AbstractArrow deflects REVERSE then ×0.2 (net −0.1, javap
// measured). Breeze.deflection returns NONE for both charge types,
// so a breeze_wind_charge landing on a breeze hurts it and bursts
// instead of deflecting. And hitTargetOrDeflectSelf's border arm
// bounces arrows (REVERSE ×0.2) while non-arrow types take the
// world-border clip as a BLOCK hit and run onHitBlock at the face.
func TestProjectileDeflectHitsParity(t *testing.T) {
	targets := requireBlackboxFiles(t, nil, map[string]string{
		"ops.json": opsJSONFor("DeflH"),
	}, nil)
	defer targets.cleanup()

	fbType, _ := server.EntityTypeID("fireball")
	arType, _ := server.EntityTypeID("arrow")

	type legObs struct {
		ar1Motions []motionSample // lane-A arrow: reversed emit −0.1·delta
		fb1Motions []motionSample // lane-A fireball: look-angle delta
		fb1Powers  []float64
		arMissMots []motionSample // lane-A low arrow: margin-0 under-flight
		ar2Motions []motionSample // lane-C arrow: border bounce emit
		sounds     []int32
		removed    map[int32]bool
		breezeHp   float64
		chargeGone bool
		fbOwner    []string
		fb2Gone    bool
	}
	obs := map[string]*legObs{}

	for _, tg := range []struct{ tag, addr string }{
		{"vanilla", targets.vanilla}, {"mcgo", targets.mcgo},
	} {
		peer := openChatTestPeer(t, tg.addr, "DeflH")
		c := &combatClock{t: t, peer: peer}
		// Wait for all four columns on each side of the X seam, then
		// count world steps instead of assuming a fixed tick rate.
		needed := map[[2]int32]bool{}
		for x := int32(-1); x <= 0; x++ {
			for z := int32(-2); z <= 1; z++ {
				needed[[2]int32{x, z}] = true
			}
		}
		c.freezeAt(24, 0, -59, 0, needed)
		c.capture("fill -10 -62 -40 10 -54 40 minecraft:air")
		c.command("fill -10 -61 -40 10 -61 40 minecraft:stone", "commands.fill.success")
		c.capture("kill @e[type=!minecraft:player]")
		c.advance(8)
		field := func(path string) string {
			t.Helper()
			args := c.command("data get entity "+path, "commands.data.entity.query")
			if len(args) != 2 {
				t.Fatal(path, args)
			}
			return strings.ReplaceAll(mobKBComponentTextBB(args[1]), " ", "")
		}
		uuid := field("@s UUID")
		if !strings.HasPrefix(uuid, "[I;") || !strings.HasSuffix(uuid, "]") {
			t.Fatal("UUID", uuid)
		}
		owner := strings.Split(uuid[3:len(uuid)-1], ",")
		if len(owner) != 4 {
			t.Fatal("UUID", uuid)
		}
		o := &legObs{removed: map[int32]bool{}}
		var arrows, fbs []int32
		var charge int32
		chargeType := mustEType(t, "breeze_wind_charge")
		c.extra = []int32{server.IDPlayEntityMotion, 0x87, 0x74}
		c.observe = func(q conformance.Packet) {
			r := protocol.NewPacketReader(q.Data)
			switch q.ID {
			case server.IDPlaySpawnEntity:
				id, idErr := r.VarInt()
				_, uuidErr := r.UUID()
				kind, typeErr := r.VarInt()
				if idErr != nil || uuidErr != nil || typeErr != nil {
					t.Fatalf("spawn %x", q.Data)
				}
				switch kind {
				case arType:
					arrows = append(arrows, id)
				case fbType:
					fbs = append(fbs, id)
				case chargeType:
					if charge != 0 {
						t.Fatal("duplicate charge")
					}
					charge = id
				}
			case server.IDPlayEntityMotion:
				id, e1 := r.VarInt()
				mx, my, mz, err := r.ReadLpVec3()
				if e1 != nil || err != nil || r.Remaining() != 0 {
					t.Fatalf("motion %x", q.Data)
				}
				if len(arrows) > 0 && id == arrows[0] {
					o.arMissMots = append(o.arMissMots, motionSample{mx, my, mz})
				}
				if len(arrows) > 1 && id == arrows[1] {
					o.ar1Motions = append(o.ar1Motions, motionSample{mx, my, mz})
				}
				if len(arrows) > 2 && id == arrows[2] {
					o.ar2Motions = append(o.ar2Motions, motionSample{mx, my, mz})
				}
				if len(fbs) > 0 && id == fbs[0] {
					o.fb1Motions = append(o.fb1Motions, motionSample{mx, my, mz})
				}
			case 0x87:
				id, e1 := r.VarInt()
				p2, e2 := r.Double()
				if e1 != nil || e2 != nil || r.Remaining() != 0 {
					t.Fatalf("power %x", q.Data)
				}
				if len(fbs) > 0 && id == fbs[0] {
					o.fb1Powers = append(o.fb1Powers, p2)
				}
			case server.IDPlayRemoveEntity:
				n, err := r.VarInt()
				if err != nil || n < 0 {
					t.Fatal("malformed removal")
				}
				for range n {
					id, err := r.VarInt()
					if err != nil {
						t.Fatal(err)
					}
					o.removed[id] = true
				}
			case 0x75, 0x74:
				snd, err := r.VarInt()
				if err != nil {
					t.Fatal(err)
				}
				o.sounds = append(o.sounds, snd)
			}
		}
		summon := func(cmd string) { t.Helper(); c.command("summon minecraft:"+cmd, "commands.summon.success") }
		// Lane A: an owner'd arrow sweeps a hovering fireball — the
		// fireball takes the shooter's look (0,0,1) as its new delta
		// at power 0.1; the arrow reverses at −0.1 of its approach.
		// The low arrow is a computeMargin pin: a fresh projectile's
		// pick margin is 0 for its first two ticks, so the clip is
		// the target's exact box — the center ray at the box's
		// bottom edge drops under it and the arrow sails through.
		summon("fireball 0 -59 4 {Motion:[0.0d,0.0d,0.0d]}")
		summon("arrow 0 -59 1 {Motion:[0.0d,0.0d,2.0d],Owner:" + uuid + "}")
		summon("arrow 0 -58.7 1 {Motion:[0.0d,0.0d,2.0d],Owner:" + uuid + "}")
		c.advance(18)
		if value := field("@e[type=minecraft:fireball,limit=1] Owner"); value != uuid {
			t.Fatal("redirected owner", value, uuid)
		}
		o.fbOwner = owner
		c.capture("kill @e[type=!minecraft:player]")
		c.advance(6)
		// Lane B: a breeze_wind_charge aimed at a breeze — the
		// breeze's deflection is NONE for charge types, so the
		// charge hurts it (1.0) and bursts instead of bouncing.
		summon("breeze 0 -59 20 {NoAI:1b}")
		summon("breeze_wind_charge 0 -59 27 {Motion:[0.0d,0.0d,-0.5d]}")
		c.advance(50)
		hp, err := strconv.ParseFloat(strings.TrimSuffix(field("@e[type=minecraft:breeze,limit=1] Health"), "f"), 64)
		if err != nil {
			t.Fatal(err)
		}
		o.breezeHp = hp
		c.command("execute unless entity @e[type=minecraft:breeze_wind_charge]", "commands.execute.conditional.pass")
		o.chargeGone = charge > 0 && o.removed[charge]
		c.capture("kill @e[type=!minecraft:player]")
		c.advance(6)
		// Lane C: border wall — arrows bounce (REVERSE then ×0.2);
		// hurting types take the clip as a block hit and explode.
		c.command("worldborder center 0 -20", "commands.worldborder.center.success")
		c.command("worldborder set 10", "commands.worldborder.set.immediate")
		summon("arrow -2 -59 -20 {Motion:[4.0d,0.0d,0.0d]}")
		summon("fireball -2 -59 -24 {Motion:[1.0d,0.0d,0.0d]}")
		c.advance(44)
		c.command("execute unless entity @e[type=minecraft:fireball,x=-10,y=-62,z=-30,dx=20,dy=8,dz=12]", "commands.execute.conditional.pass")
		if len(arrows) != 3 || len(fbs) != 2 {
			t.Fatalf("%s arrows %v fireballs %v", tg.tag, arrows, fbs)
		}
		o.fb2Gone = o.removed[fbs[1]]
		obs[tg.tag] = o
		t.Logf("%s: ar1=%v fb1=%v pows=%v ar2=%v sounds=%v breezeHp=%.1f chargeGone=%v fb2Gone=%v owner=%v",
			tg.tag, o.ar1Motions, o.fb1Motions, o.fb1Powers, o.ar2Motions,
			o.sounds, o.breezeHp, o.chargeGone, o.fb2Gone, o.fbOwner)
		_ = peer.Close()
	}

	v, g := obs["vanilla"], obs["mcgo"]

	if !slices.Equal(v.ar1Motions, g.ar1Motions) || !slices.Equal(v.ar2Motions, g.ar2Motions) {
		t.Errorf("arrow motion at fireball and border: vanilla %v %v mc-go %v %v", v.ar1Motions, v.ar2Motions, g.ar1Motions, g.ar2Motions)
	}

	// Lane A — the redirectable hit deflects the fireball along the
	// shooter's look (0,0,1) at power 0.1 and reverses the arrow.
	for tag, o := range obs {
		if len(o.fb1Motions) == 0 {
			t.Errorf("%s: no fireball motion after the arrow hit", tag)
			continue
		}
		if math.Abs(o.fb1Motions[0].z-1.0) > 0.15 {
			t.Errorf("%s: fireball deflect delta %v, want ≈(0,0,1)", tag, o.fb1Motions[0])
		}
		if len(o.fb1Powers) == 0 || math.Abs(o.fb1Powers[0]-0.1) > 1e-6 {
			t.Errorf("%s: deflect power %v, want 0.1", tag, o.fb1Powers)
		}
		rev := -1
		for i, m := range o.ar1Motions {
			if m.z < -0.05 {
				rev = i
				break
			}
		}
		if rev < 0 {
			t.Errorf("%s: arrow never reversed off the fireball (%v)", tag, o.ar1Motions)
		} else if o.ar1Motions[rev].z < -0.35 || o.ar1Motions[rev].z > -0.1 {
			t.Errorf("%s: reversal emit %v outside −0.1·2±decay", tag, o.ar1Motions[rev])
		}
		// The low arrow's center ray slides under the fireball's
		// exact box — computeMargin is 0 that early — so it must
		// never reverse: only forward/stuck emits allowed.
		for _, m := range o.arMissMots {
			if m.z < -0.05 {
				t.Errorf("%s: low arrow reversed (%v) — pick margin should be 0 at tick 2", tag, o.arMissMots)
				break
			}
		}
	}
	if len(v.fb1Motions) > 0 && len(g.fb1Motions) > 0 {
		if d := math.Abs(v.fb1Motions[0].z - g.fb1Motions[0].z); d > 0.15 {
			t.Errorf("fireball deflect delta diverged: vanilla %v mc-go %v",
				v.fb1Motions[0], g.fb1Motions[0])
		}
	}
	if len(v.fbOwner) == 4 && len(g.fbOwner) == 4 {
		for i := 0; i < 4; i++ {
			if v.fbOwner[i] != g.fbOwner[i] {
				t.Errorf("fireball Owner int %d: vanilla %s mc-go %s", i, v.fbOwner[i], g.fbOwner[i])
			}
		}
	} else {
		t.Errorf("fireball Owner not a 4-int uuid: vanilla %v mc-go %v", v.fbOwner, g.fbOwner)
	}

	// Lane B — the charge lands its hit on the breeze (Health drops
	// from 30 by the 1.0 hurt) and is consumed by the burst; the
	// deflect sound must NOT have played for either leg.
	for tag, o := range obs {
		if !o.chargeGone {
			t.Errorf("%s: breeze_wind_charge still present — it should burst on the breeze", tag)
		}
		if o.breezeHp >= 30 || o.breezeHp < 28 {
			t.Errorf("%s: breeze Health %.1f, want ~29 (1.0 hurt)", tag, o.breezeHp)
		}
		for _, s := range o.sounds {
			if s == 200 {
				t.Errorf("%s: breeze_deflect sound played for a charge hit — deflection should be NONE", tag)
			}
		}
	}
	if v.breezeHp != g.breezeHp {
		t.Errorf("breeze Health diverged: vanilla %.1f mc-go %.1f", v.breezeHp, g.breezeHp)
	}

	// Lane C — the border arrow reverses (net −0.1 of its +4
	// approach → ≈−0.4 before drift) and the fireball explodes at
	// the face instead of sailing through.
	for tag, o := range obs {
		rev := -1
		for i, m := range o.ar2Motions {
			if m.x < -0.05 {
				rev = i
				break
			}
		}
		if rev < 0 {
			t.Errorf("%s: arrow never bounced off the world border (%v)", tag, o.ar2Motions)
		} else if o.ar2Motions[rev].x < -0.6 || o.ar2Motions[rev].x > -0.2 {
			t.Errorf("%s: border reversal emit %v outside −0.1·4±decay", tag, o.ar2Motions[rev])
		}
		if !o.fb2Gone {
			t.Errorf("%s: fireball still present past the border — should explode at the face", tag)
		}
	}
}
