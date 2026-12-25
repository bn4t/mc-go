package server

import (
	"bytes"
	"maps"
	"math"
	"strconv"
	"strings"
	"sync"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

// signText is one sign block entity's state: the four lines of each side,
// and how each side is drawn.
//
// A sign's styling is part of the block entity and not of the block: the
// real server keeps the dye colour's name and whether the text glows per
// side, and whether the whole sign is waxed, all three of which travel to
// the client in the chunk packet and are written to the chunk file. A
// sign with no colour is "black", which is what a fresh sign is.
type signText struct {
	Front [4]string
	Back  [4]string
	// Alternate lines are immutable once installed. A nil set uses
	// the ordinary text on that side.
	frontFiltered, backFiltered *[4]string
	// frontColor and backColor name the dye colour of each side.
	frontColor string
	backColor  string
	// frontGlowing and backGlowing are the glowing-ink state of each
	// side.
	frontGlowing bool
	backGlowing  bool
	// waxed is the honeycomb state of the whole sign, which stops its
	// text being edited.
	waxed bool
}

// signColor is the colour name a side is drawn in, which the real server
// always writes: a side that has never been dyed is black rather than
// absent.
func signColor(name string) string {
	if name == "" {
		return "black"
	}
	return name
}

// signStore keeps block-entity state by position. Signs are the first
// block entity; chests and the rest extend this map with typed state.
//
// editors is which player, if any, has each sign's editor open. The real
// server shows a sign's editor to one player at a time and answers
// another player's use of that sign with nothing at all - not even the
// block entity data a dye would bring - so a use has to consult this
// before it does anything.
type signStore struct {
	mu      sync.Mutex
	signs   map[world.Pos]*signText
	editors map[world.Pos]*Session
}

// signSpecOf reports whether a block is a sign - hanging or standing -
// and which block entity type it carries, which is 7 for a sign and 8
// for a hanging sign.
func signSpecOf(b world.Block) (blockEntitySpec, bool) {
	spec, ok := blockEntityOf(b)
	if !ok || (spec.name != "minecraft:sign" && spec.name != "minecraft:hanging_sign") {
		return blockEntitySpec{}, false
	}
	return spec, true
}

// isSignBlock reports whether a block state is a standing or wall sign.
func isSignBlock(b world.Block) bool {
	name, ok := world.StateOwner(b)
	if !ok {
		return false
	}
	return strings.HasSuffix(name, "_sign") && !strings.HasSuffix(name, "_hanging_sign")
}

// isSignLikeBlock reports whether a block is a sign of any kind, hanging
// signs included: the real server's hanging sign is a sign with a
// different block and block entity type, and every interaction below
// treats it exactly like a standing one.
func isSignLikeBlock(b world.Block) bool {
	name, ok := world.StateOwner(b)
	return ok && strings.HasSuffix(name, "_sign")
}

// A sign presents its front within 90 degrees of its yaw. Standing
// rotations use signed angles. Wall facings use 0 through 270. These
// differ at exact edges because the bearing is rounded before subtraction.
func signSideFor(px, pz float64, pos world.Pos, b world.Block) (front, ok bool) {
	cx, cz := .5, .5
	var yaw float32
	if facing, wall := world.StateProperty(b, "facing"); wall {
		// A wall sign is two pixels deep. Wall hanging signs instead
		// share the centered pivot used by the two rotating variants.
		inset := 0.0
		if isSignBlock(b) {
			inset = 7.0 / 16
		}
		switch facing {
		case "south":
			cz -= inset
		case "north":
			yaw = 180
			cz += inset
		case "west":
			yaw = 90
			cx += inset
		case "east":
			yaw = 270
			cx -= inset
		default:
			return true, false
		}
	} else {
		rotation, present := world.StateProperty(b, "rotation")
		n, err := strconv.Atoi(rotation)
		if !present || err != nil || n < 0 || n >= 16 {
			return true, false
		}
		yaw = wrapDegreesF(float32(n) * 22.5)
	}
	dx := px - float64(pos.X) - cx
	dz := pz - float64(pos.Z) - cz
	const toDegrees = float64(float32(180) / float32(math.Pi))
	bearing := float32(math.Atan2(dz, dx)*toDegrees) - 90
	delta := wrapDegreesF(yaw - bearing)
	return delta >= -90 && delta <= 90, true
}

// signSideStyled is one side's lines, colour and glow, as one value.
type signSideStyled struct {
	lines    [4]string
	filtered *[4]string
	color    string
	glowing  bool
}

func signSideOf(st signText, front bool) signSideStyled {
	if front {
		return signSideStyled{st.Front, st.frontFiltered, st.frontColor, st.frontGlowing}
	}
	return signSideStyled{st.Back, st.backFiltered, st.backColor, st.backGlowing}
}

// setSignSide writes one side's lines, colour and glow back into st.
func setSignSide(st *signText, front bool, s signSideStyled) {
	if front {
		st.Front, st.frontFiltered, st.frontColor, st.frontGlowing = s.lines, s.filtered, s.color, s.glowing
		return
	}
	st.Back, st.backFiltered, st.backColor, st.backGlowing = s.lines, s.filtered, s.color, s.glowing
}

// signSideHasText reports whether a side holds anything the client can
// see, which is what a dye and a glow ink sac need before they apply:
// measured on 26.2, both take on a side that has visible text and neither does
// on one that has none, where the use opens the editor instead.
func signSideHasText(s signSideStyled, filtered bool) bool {
	text := s.lines
	if filtered && s.filtered != nil {
		text = *s.filtered
	}
	for _, l := range text {
		if l != "" {
			return true
		}
	}
	return false
}

// dyeColor is the colour a dye item paints with, if the item is a dye.
func dyeColor(item string) (string, bool) {
	if !strings.HasSuffix(item, "_dye") {
		return "", false
	}
	return strings.TrimSuffix(item, "_dye"), true
}

// signAt returns a copy of the sign text at pos in dimension d.
func (s *Server) signAt(d *dimension, pos world.Pos) (signText, bool) {
	d.signs.mu.Lock()
	defer d.signs.mu.Unlock()
	st, ok := d.signs.signs[pos]
	if !ok {
		return signText{}, false
	}
	return *st, true
}

// ensureSign creates an empty sign block entity when absent.
func (s *Server) ensureSign(d *dimension, pos world.Pos) {
	d.signs.mu.Lock()
	if d.signs.signs == nil {
		d.signs.signs = make(map[world.Pos]*signText)
	}
	if _, ok := d.signs.signs[pos]; !ok {
		d.signs.signs[pos] = &signText{}
	}
	d.signs.mu.Unlock()
}

// clearSign removes a block entity when its block is replaced.
func (s *Server) clearSign(d *dimension, pos world.Pos) {
	d.signs.mu.Lock()
	delete(d.signs.signs, pos)
	delete(d.signs.editors, pos)
	d.signs.mu.Unlock()
}

// A sign loses its editor on a world tick or disconnect. A frozen
// world keeps the editor while the player moves.
func (s *Server) tickSignEditors() {
	for _, d := range s.dims {
		d.signs.mu.Lock()
		if len(d.signs.editors) == 0 {
			d.signs.mu.Unlock()
			continue
		}
		// Reading an avatar's position and attributes can take other locks.
		owners := maps.Clone(d.signs.editors)
		d.signs.mu.Unlock()
		for pos, holder := range owners {
			if holder.state.Load() != StatePlay || holder.dimension() != d || !withinPlayerBlockInteractionRange(holder, pos, 4) {
				s.releaseSignEditor(d, pos, holder)
			}
		}
	}
}

func (s *Server) signEditorHolder(d *dimension, pos world.Pos) *Session {
	d.signs.mu.Lock()
	holder := d.signs.editors[pos]
	d.signs.mu.Unlock()
	if holder == nil || holder.state.Load() != StatePlay {
		return nil
	}
	return holder
}

// signEditorHeldByOther reports whether somebody else's editor is open
// on this sign.
func (s *Server) signEditorHeldByOther(d *dimension, pos world.Pos, sess *Session) bool {
	holder := s.signEditorHolder(d, pos)
	return holder != nil && holder != sess
}

// claimSignEditor records one session as the player editing a sign. A
// player who already holds the sign keeps it: measured on 26.2, the
// holder can ask its own sign for the editor again and again.
func (s *Server) claimSignEditor(d *dimension, pos world.Pos, sess *Session) {
	d.signs.mu.Lock()
	if d.signs.editors == nil {
		d.signs.editors = make(map[world.Pos]*Session)
	}
	d.signs.editors[pos] = sess
	d.signs.mu.Unlock()
}

// releaseSignEditor lets go of one sign, which the real server does when
// the holder writes it: measured, the next player to use a sign the
// holder has just finished writing is given the editor straight away.
func (s *Server) releaseSignEditor(d *dimension, pos world.Pos, sess *Session) {
	d.signs.mu.Lock()
	if d.signs.editors[pos] == sess {
		delete(d.signs.editors, pos)
	}
	d.signs.mu.Unlock()
}

// releaseSignEdits lets go of every sign one session was editing, which
// is what a player leaving the game does. Measured: a sign whose holder
// has disconnected is free at once.
func (s *Server) releaseSignEdits(sess *Session) {
	for _, d := range s.dims {
		d.signs.mu.Lock()
		for pos, holder := range d.signs.editors {
			if holder == sess {
				delete(d.signs.editors, pos)
			}
		}
		d.signs.mu.Unlock()
	}
}

// signNBT builds the sign block entity's NBT payload, which is the data
// a client is given both in the chunk packet and in a block entity data
// update: the two sides and the waxed flag, and nothing else - no id, no
// position and no saved-only fields, which is what the real server sends.
func signNBT(st signText) []byte {
	var buf bytes.Buffer
	_ = nbt.WriteUnnamed(&buf, signData(st))
	return buf.Bytes()
}

func (st signText) writeFields(data map[string]any) {
	data["front_text"] = signSideOf(st, true).nbt()
	data["back_text"] = signSideOf(st, false).nbt()
	data["is_waxed"] = boolByte(st.waxed)
}

func signData(st signText) map[string]any {
	data := make(map[string]any, 3)
	st.writeFields(data)
	return data
}

// boolByte is the byte the real server writes for a boolean field.
func boolByte(v bool) int8 {
	if v {
		return 1
	}
	return 0
}

// broadcastBlockEntityData sends one Block Entity Data packet to every
// session tracking the chunk in dimension d.
func (s *Server) broadcastBlockEntityData(d *dimension, pos world.Pos, beType int32, payload []byte) {
	var b protocol.Buffer
	b.Position(int32(pos.X), int32(pos.Y), int32(pos.Z))
	b.VarInt(beType)
	b.Raw(payload)
	body := b.Bytes()
	s.sessions.Range(func(_, v any) bool {
		sess := v.(*Session)
		if sess.state.Load() != StatePlay || sess.dimName() != d.name || !sess.hasChunk(pos.X>>4, pos.Z>>4) {
			return true
		}
		_ = sess.write(sess.ids().PlayBlockEntityData, body)
		return true
	})
}

// Placing a sign opens the front editor unless the player applied
// changed block entity data. An explicitly empty or default compound
// still allows editing. Restoring the data requires creative op access.
func (s *Server) placeSignEditor(sess *Session, d *dimension, pos world.Pos, spec blockEntitySpec, item itemBlockEntityData) {
	s.ensureSign(d, pos)
	if item.Type == spec.name && sess.mode() == GameModeCreative && sess.opLevel() >= 2 {
		fresh, _ := s.signAt(d, pos)
		data := signData(fresh)
		if nbtMergeInto(data, item.compound()) {
			// A sign text record must have four lines. A bad side resets
			// as a whole and the other side remains independent.
			for _, key := range [...]string{"front_text", "back_text"} {
				side, _ := data[key].(map[string]any)
				lines, _ := side["messages"].(nbt.List)
				if len(lines.Items) != 4 {
					delete(data, key)
				}
			}
			data["id"] = spec.name
			data["x"], data["y"], data["z"] = int32(pos.X), int32(pos.Y), int32(pos.Z)
			s.restoreBlockEntity(d, data)
			s.queueBlockEntityDirty(d, pos)
			return
		}
	}
	s.claimSignEditor(d, pos, sess)
	s.sendOpenSignEditor(sess, pos, true)
}

// sendOpenSignEditor opens the sign editor for one session.
func (s *Server) sendOpenSignEditor(sess *Session, pos world.Pos, front bool) {
	var b protocol.Buffer
	b.Position(int32(pos.X), int32(pos.Y), int32(pos.Z))
	b.Bool(front)
	_ = sess.write(sess.ids().PlayOpenSignEditor, b.Bytes())
}

// useSign handles a use of a sign block: one of the four items that can
// change a sign, or the editor opening on the side the player is on.
//
// A dye paints the side the player is on, a glow ink sac makes that
// side's text glow, an ink sac takes the glow away again, and a honeycomb
// waxes the whole sign. The dye and the glow take only on a side that has
// text and the ink sac only on a side that is glowing; anything else -
// including any use of a waxed sign, by hand or by item - falls through
// to the editor, which is how a sign is written on in the first place.
// A waxed sign is the one that does nothing at all: measured on 26.2, a
// waxed sign answers no use, not even with an editor.
//
// A sign another player is editing answers nothing either, whatever is in
// hand: measured on 26.2, a dye aimed at a sign whose editor another
// player holds changes no colour and sends no packet, while the holder
// itself goes on dyeing and writing its own sign as usual.
func (s *Server) useSign(sess *Session, d *dimension, pos world.Pos, b world.Block) {
	s.useSignInHand(sess, d, pos, b, 0)
}

func (s *Server) useSignInHand(sess *Session, d *dimension, pos world.Pos, b world.Block, hand int32) bool {
	if st, ok := s.signAt(d, pos); ok && st.waxed {
		return hand == 0
	}
	if s.signEditorHeldByOther(d, pos, sess) {
		return hand == 0
	}
	px, _, pz, _, _, _ := sess.Pos()
	front, _ := signSideFor(px, pz, pos, b)
	held, slot := sess.stackForHand(hand)
	name, _ := world.ItemName(held.ID)
	s.ensureSign(d, pos)
	d.signs.mu.Lock()
	st := *d.signs.signs[pos]
	d.signs.mu.Unlock()

	side := signSideOf(st, front)
	visible := signSideHasText(side, sess.clientSettings().TextFiltering)
	changed := false
	switch {
	case name == "glow_ink_sac" && visible && !side.glowing:
		side.glowing, changed = true, true
	case name == "ink_sac" && visible && side.glowing:
		side.glowing, changed = false, true
	case name == "honeycomb":
		st.waxed, changed = true, true
	default:
		if c, isDye := dyeColor(name); isDye && visible && c != side.color {
			side.color, changed = c, true
		}
	}
	if !changed {
		if hand != 0 {
			return false
		}
		s.claimSignEditor(d, pos, sess)
		s.sendOpenSignEditor(sess, pos, front)
		return true
	}
	d.signs.mu.Lock()
	cur := d.signs.signs[pos]
	setSignSide(cur, front, side)
	cur.waxed = st.waxed
	snapshot := *cur
	d.signs.mu.Unlock()
	if spec, ok := signSpecOf(b); ok {
		s.broadcastBlockEntityData(d, pos, spec.id, signNBT(snapshot))
	}
	// Survival spends the item and syncs the slot; creative keeps it.
	if sess.mode() != GameModeCreative {
		sess.consumeSlot(slot, 1)
	}
	return true
}

// The editor packet suggests which side to show. An authorized
// submission explicitly chooses the side to write and consumes the
// edit once. Wax prevents submission even if applied after opening.
func (s *Server) handleUpdateSign(sess *Session, p protocol.Packet) {
	const maxLineLength = 384
	r := protocol.NewPacketReader(p.Data)
	x, y, z, err := r.Position()
	var front bool
	if err == nil {
		front, err = readPlayBool(r, sess.ver.Protocol)
	}
	var lines [4]string
	for i := range lines {
		if err != nil {
			break
		}
		if sess.ver.Protocol == ProtocolVersion {
			lines[i], err = readJavaString(r, maxLineLength)
		} else {
			lines[i], err = r.String()
			if len(lines[i]) > maxLineLength {
				lines[i] = lines[i][:maxLineLength]
			}
		}
	}
	if !s.checkDecodedPlayBody(sess, p, "ServerboundSignUpdatePacket", err, r.Remaining()) {
		return
	}
	sess.recordPlayerAction()
	pos := world.Pos{X: int(x), Y: int(y), Z: int(z)}
	d := sess.dimension()
	blk := d.w.GetBlock(pos)
	if !isSignLikeBlock(blk) {
		return
	}
	for i, line := range lines {
		lines[i] = legacyFormatCodes.ReplaceAllString(line, "")
	}
	d.signs.mu.Lock()
	st := d.signs.signs[pos]
	if st == nil || st.waxed || d.signs.editors[pos] != sess {
		d.signs.mu.Unlock()
		return
	}
	delete(d.signs.editors, pos)
	if front {
		st.Front, st.frontFiltered = lines, nil
	} else {
		st.Back, st.backFiltered = lines, nil
	}
	snapshot := *st
	d.signs.mu.Unlock()
	if spec, ok := signSpecOf(blk); ok {
		s.broadcastBlockEntityData(d, pos, spec.id, signNBT(snapshot))
	}
}
