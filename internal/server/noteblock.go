package server

import (
	"math"
	"strconv"

	"mc-go/internal/world"
)

const noteBlockSoundSource = 2 // records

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
	s.noteBlockPlay(d, pos)
	s.queueNoteBlockPlayback(d, pos, d.w.GetBlock(pos))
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
		s.queueNoteBlockPlayback(d, pos, next)
	}
}

func (s *Server) queueNoteBlockPlayback(d *dimension, pos world.Pos, blk world.Block) {
	if _, pending := d.pendingNotes[pos]; pending {
		return
	}
	instrument, ok := world.StateProperty(blk, "instrument")
	if !ok || instrument == "custom_head" {
		return
	}
	if noteHeadSound(instrument) == "" && !isAirCell(d.w.GetBlock(posAbove(pos, 1))) {
		return
	}
	if d.pendingNotes == nil {
		d.pendingNotes = make(map[world.Pos]struct{})
	}
	d.pendingNotes[pos] = struct{}{}
	s.blockEvents = append(s.blockEvents, rsBlockEvent{dim: d.name, pos: pos, blk: blk})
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
	if !ok || instrument == "custom_head" {
		return false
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
	s.playSoundSrc(d.name, float64(pos.X)+0.5, float64(pos.Y)+0.5, float64(pos.Z)+0.5, id, noteBlockSoundSource, 3, pitch, nil)
	return true
}
