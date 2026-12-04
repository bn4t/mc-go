package server

import (
	"math"
	"math/rand"
	"strconv"

	"mc-go/internal/world"
)

const (
	noteBlockSoundSource    = 2 // records
	noteBlockSoundField     = "note_block_sound"
	noteBlockSoundComponent = "minecraft:" + noteBlockSoundField
	skullBlockEntityID      = "minecraft:skull"
)

func isNoteBlock(b world.Block) bool {
	return isBlockNamed(b, "note_block")
}

// noteBlockUse publishes the tuning immediately. Playback waits for the
// world block-event phase, which can use a newer pitch from another tune.
func (s *Server) noteBlockUse(sess *Session, d *dimension, pos world.Pos) {
	blk := d.w.GetBlock(pos)
	if !isNoteBlock(blk) {
		return
	}
	if value, ok := world.StateProperty(blk, "note"); ok {
		if note, err := strconv.Atoi(value); err == nil {
			if tuned, ok := world.WithProperty(blk, "note", strconv.Itoa((note+1)%25)); ok {
				s.setBlockAndBroadcastInOwned(d, sess.getName(), pos, tuned, false)
				s.flushBlockStateAt(d, pos)
			}
		}
	}
	sess.addCustomStat("tune_noteblock", 1)
	s.queueNoteBlockPlayback(d, pos, d.w.GetBlock(pos), sess.getUUID())
}

func (s *Server) noteBlockPowerChanged(d *dimension, pos world.Pos, blk world.Block, powered bool) {
	if propIs(blk, "powered", "true") == powered {
		return
	}
	next, ok := world.WithProperty(blk, "powered", boolStr(powered))
	if !ok {
		return
	}
	s.rsWriteBlock(d, pos, next, next, nil)
	if powered {
		s.queueNoteBlockPlayback(d, pos, next, [16]byte{})
	}
}

func (s *Server) queueNoteBlockPlayback(d *dimension, pos world.Pos, blk world.Block, source [16]byte) {
	instrument, ok := world.StateProperty(blk, "instrument")
	if !ok {
		return
	}
	if instrument != "custom_head" && noteHeadSound(instrument) == "" && !isAirCell(d.w.GetBlock(posAbove(pos, 1))) {
		return
	}
	if _, pending := d.pendingNotes[pos]; !pending {
		if d.pendingNotes == nil {
			d.pendingNotes = make(map[world.Pos]struct{})
		}
		d.pendingNotes[pos] = struct{}{}
		s.blockEvents = append(s.blockEvents, rsBlockEvent{dim: d.name, pos: pos, blk: blk})
	}
	s.allayNoteEvent(d, pos, source)
}

func noteHeadSound(instrument string) string {
	switch instrument {
	case "zombie", "skeleton", "creeper", "wither_skeleton", "piglin":
		return "block.note_block.imitate." + instrument
	case "dragon":
		return "block.note_block.imitate.ender_dragon"
	default:
		return ""
	}
}

// playQueuedNote uses the live state and sends its sound before the queued
// Block Event. The client sees the note state before the zero-parameter event.
func (s *Server) playQueuedNote(d *dimension, pos world.Pos, blk world.Block) bool {
	instrument, ok := world.StateProperty(blk, "instrument")
	if !ok {
		return false
	}
	x, y, z := float64(pos.X)+0.5, float64(pos.Y)+0.5, float64(pos.Z)+0.5
	if instrument == "custom_head" {
		name := storedNoteHeadSound(d, posAbove(pos, 1))
		if name == "" {
			return false
		}
		s.flushBlockStateAt(d, pos)
		body := directSoundBody(name, noteBlockSoundSource, x, y, z, 3, 1, rand.Int63())
		s.broadcastPositionedSound(d.name, x, y, z, 3, body, nil)
		return true
	}
	name, pitch := noteHeadSound(instrument), float32(1)
	if name == "" {
		name = "block.note_block." + instrument
		value, _ := world.StateProperty(blk, "note")
		note, err := strconv.Atoi(value)
		if err != nil {
			return false
		}
		pitch = float32(math.Exp2(float64(note-12) / 12))
	}
	id, ok := soundEventIDs[name]
	if !ok {
		return false
	}
	s.flushBlockStateAt(d, pos)
	s.playSoundSrc(d.name, x, y, z, id, noteBlockSoundSource, 3, pitch, nil)
	return true
}

// loadCommandPlayerHeadSound handles a command's saved skull sound field.
func (s *Server) loadCommandPlayerHeadSound(d *dimension, pos world.Pos, tag *snbtTag) {
	var input *snbtTag
	if tag != nil {
		input = tag.vals[noteBlockSoundField]
	}
	sound := ""
	if input != nil && input.kind == snbtString {
		sound = structureName(input.str)
	}
	s.storePlayerHeadSound(d, pos, sound, input != nil)
}

// storePlayerHeadSound also creates the empty skull record for a plain head.
func (s *Server) storePlayerHeadSound(d *dimension, pos world.Pos, sound string, explicit bool) {
	spec, ok := blockEntityOf(d.w.GetBlock(pos))
	if !ok || spec.name != skullBlockEntityID {
		return
	}
	current, _, _ := genericBlockEntityAt(d, pos)
	if current != nil && !explicit {
		return
	}

	be := blockEntityNBT(pos, spec, func(fields map[string]any) {
		if current != nil {
			for key, value := range current.fields {
				fields[key] = value
			}
		}
		delete(fields, noteBlockSoundField)
		if sound != "" {
			fields[noteBlockSoundField] = sound
		}
	})
	s.restoreBlockEntity(d, be)
	if explicit {
		s.queueBlockEntityDirty(d, pos)
	}
}

func storedNoteHeadSound(d *dimension, pos world.Pos) string {
	head, _, ok := genericBlockEntityAt(d, pos)
	if !ok || head.id != skullBlockEntityID {
		return ""
	}
	name, _ := head.fields[noteBlockSoundField].(string)
	return structureName(name)
}
