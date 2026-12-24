package server

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"

	"mc-go/internal/worldgen"
)

type randomSequenceSeed struct {
	salt                  int32
	omitWorldSeed, omitID bool
}

func (seed randomSequenceSeed) stream(worldSeed int64, id string) *worldgen.Xoroshiro {
	if seed.omitWorldSeed {
		worldSeed = 0
	}
	if seed.omitID {
		id = ""
	}
	return worldgen.NewXoroshiroSequence(worldSeed^int64(seed.salt), id)
}

// Named streams and their defaults belong to the simulation owner.
type randomSequenceState struct {
	defaults randomSequenceSeed
	streams  map[string]*worldgen.Xoroshiro
	// Revision zero means no save was loaded or created. Only a draw
	// makes an existing file dirty. Resets change the next snapshot
	// without scheduling one or canceling a pending write.
	revision, savedRevision uint64
}

func (state *randomSequenceState) register(id string, rng *worldgen.Xoroshiro) {
	if state.streams == nil {
		state.streams = make(map[string]*worldgen.Xoroshiro)
	}
	state.streams[id] = rng
}

func (s *Server) randomSequence(id string) *worldgen.Xoroshiro {
	if rng := s.randomSequences.streams[id]; rng != nil {
		return rng
	}
	return s.randomSequences.defaults.stream(s.WorldSeed, id)
}

// randomSequenceForDraw is for a draw that will be made immediately.
func (s *Server) randomSequenceForDraw(id string) *worldgen.Xoroshiro {
	rng := s.randomSequence(id)
	s.randomSequences.register(id, rng)
	s.randomSequences.revision++
	return rng
}

func (s *Server) drawRandomSequence(id string, bound int32) int32 {
	return s.randomSequenceForDraw(id).NextIntN(bound)
}

// A detached trial can finish without drawing, e.g. a single-entry
// block loot table. Register its name either way for /random suggestions.
func (s *Server) commitRandomSequence(id string, trial *worldgen.Xoroshiro) {
	lo, hi := s.randomSequence(id).State()
	if a, b := trial.State(); a != lo || b != hi {
		s.randomSequences.revision++
	}
	s.randomSequences.register(id, trial)
}

func (s *Server) runRandomReset(player string, args []string) reply {
	if s.permissionLevel(player) < 2 {
		return errToken("command.unknown.argument", 1)
	}
	if len(args) < 2 {
		return errTokenEnd("command.unknown.command", len(args)+1)
	}
	id, valid := reslocID(args[1])
	all := args[1] == "*"
	if !all && !valid {
		return errToken("argument.id.invalid", 2)
	}
	if len(args) > 5 {
		return errToken("command.unknown.argument", 6)
	}
	state := &s.randomSequences
	seed := state.defaults
	if len(args) > 2 {
		salt, err := strconv.ParseInt(args[2], 10, 32)
		if err != nil {
			return errToken("parsing.int.expected", 3)
		}
		seed = randomSequenceSeed{salt: int32(salt)}
		for i, omit := range []*bool{&seed.omitWorldSeed, &seed.omitID} {
			if index := i + 3; index < len(args) {
				switch args[index] {
				case "true":
				case "false":
					*omit = true
				default:
					return errToken("parsing.bool.invalid", index+1, args[index])
				}
			}
		}
	}
	if all {
		count := len(state.streams)
		clear(state.streams)
		state.defaults = seed
		return randomCommandResult(translatable("commands.random.reset.all.success", int32(count)), count)
	}
	state.register(id, seed.stream(s.WorldSeed, id))
	return randomCommandResult(translatable("commands.random.reset.success", id), 1)
}

func randomCommandResult(message component, result int) reply {
	r := componentReply(message)
	r.result, r.hasResult = result, true
	return r
}

func nativeRandomSequencesPath(worldDir string) string {
	return filepath.Join(worldDir, "data", "minecraft", "random_sequences.dat")
}

func (state *randomSequenceState) capture() map[string]any {
	if state.revision == state.savedRevision {
		return nil
	}
	streams := make(map[string]any, len(state.streams))
	for id, rng := range state.streams {
		lo, hi := rng.State()
		streams[id] = map[string]any{"source": []int64{lo, hi}}
	}
	data := map[string]any{"salt": state.defaults.salt, "sequences": streams}
	if state.defaults.omitWorldSeed {
		data["include_world_seed"] = int8(0)
	}
	if state.defaults.omitID {
		data["include_sequence_id"] = int8(0)
	}
	return data
}

func (s *Server) loadNativeRandomSequences() error {
	path := nativeRandomSequencesPath(s.WorldDir)
	data, err := readNativeSavedDataPayload(path)
	if errors.Is(err, os.ErrNotExist) {
		// The first save creates the empty sequence file, even before a draw.
		s.randomSequences.revision++
		return nil
	}
	if err != nil {
		return fmt.Errorf("load random sequences %s: %w", path, err)
	}
	salt, validSalt := nbtInt32(data["salt"])
	streams, validStreams := data["sequences"].(map[string]any)
	if !validSalt || !validStreams {
		return fmt.Errorf("load random sequences %s: invalid settings or sequence map", path)
	}
	state := randomSequenceState{
		defaults: randomSequenceSeed{
			salt:          salt,
			omitWorldSeed: nbtNumberOr(data["include_world_seed"], 1) == 0,
			omitID:        nbtNumberOr(data["include_sequence_id"], 1) == 0,
		},
		revision: 1, savedRevision: 1,
	}
	for id, raw := range streams {
		row, _ := raw.(map[string]any)
		words, ok := row["source"].([]int64)
		id, valid := reslocID(id)
		if !valid || !ok || len(words) != 2 {
			return fmt.Errorf("load random sequences %s: invalid stream %q", path, id)
		}
		state.register(id, worldgen.NewXoroshiro128(words[0], words[1]))
	}
	s.randomSequences = state
	return nil
}

// Vanilla initializes a missing file before the first join. Keep LoadWorld
// read-only and publish it during startup, before admitting connections.
func (s *Server) initializeRandomSequencesOwned() error {
	state := &s.randomSequences
	if state.savedRevision != 0 {
		return nil
	}
	s.waitNativeWriteLaneOwned()
	if err := writeNativeRandomSequences(s.WorldDir, state.capture()); err != nil {
		return err
	}
	state.savedRevision = state.revision
	return nil
}

func writeNativeRandomSequences(worldDir string, data map[string]any) error {
	if data == nil {
		return nil
	}
	path := nativeRandomSequencesPath(worldDir)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return writeNativeSavedDataPayload(path, data)
}
