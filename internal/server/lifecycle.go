package server

import (
	"errors"
	"math"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"mc-go/internal/world"
)

// addListener tracks a serving listener for Shutdown.
func (s *Server) addListener(ln net.Listener) {
	s.listenersMu.Lock()
	defer s.listenersMu.Unlock()
	if s.listeners == nil {
		s.listeners = make(map[net.Listener]struct{})
	}
	s.listeners[ln] = struct{}{}
}

// removeListener untracks a closed listener.
func (s *Server) removeListener(ln net.Listener) {
	s.listenersMu.Lock()
	defer s.listenersMu.Unlock()
	delete(s.listeners, ln)
}

// ShuttingDown reports whether Shutdown has begun. main uses it to
// treat the resulting Accept error as a clean exit, not a crash.
func (s *Server) ShuttingDown() bool { return s.shuttingDown.Load() }

// SaveWorld persists every dimension's block overrides. WorldDir, when
// set, saves in the real server's own world format so the world can be
// handed to vanilla and back; otherwise it writes the compact JSON
// save file. Compact JSON captures a coherent cut under simulation ownership,
// then sorts, serializes and writes it outside ownership. This call waits for
// the actual write result. Native saves likewise detach before writing. It
// reports an error when persistence is disabled so /save-all answers honestly.
func (s *Server) SaveWorld() error {
	return s.saveWorld(false)
}

// AutosaveWorld writes a periodic save. With save-off active, the native
// format retains its server metadata and player save without a dimension pass.
func (s *Server) AutosaveWorld() error {
	return s.saveWorld(true)
}

func (s *Server) saveWorld(automatic bool) error {
	for {
		var job *compactWorldSaveJob
		var native *nativeWorldSaveJob
		var nativeTail <-chan struct{}
		var admitted bool
		var err error
		s.simulationAction(func() {
			if s.ShuttingDown() {
				err = net.ErrClosed
				return
			}
			if automatic && s.PausedWhenEmpty() {
				return
			}
			full := !automatic || !s.autosaveOff.Load()
			if s.WorldDir != "" {
				if native = s.pendingNativeWorldSaveOwned(); native != nil {
					return
				}
				if tail := s.nativeWriteTail; tail != nil {
					select {
					case <-tail:
					default:
						nativeTail = tail
						return
					}
				}
				native, err = s.startNativeWorldSaveOwned(full)
				admitted = err == nil
				return
			}
			if !full {
				return
			}
			if job = s.pendingCompactWorldSaveOwned(); job != nil {
				return
			}
			job, err = s.startCompactWorldSaveOwned()
			admitted = err == nil
		})
		if err != nil {
			return err
		}
		if nativeTail != nil {
			<-nativeTail
			continue
		}
		if native != nil {
			<-native.done
			if admitted {
				s.simulationAction(func() { s.recordNativeSaveOwned(native) })
				return native.err
			}
			continue
		}
		if job == nil {
			return err
		}
		// A busy caller waits without ownership or a reserved snapshot. Retry
		// admission afterward, including the shutdown check, to capture its own
		// coherent state rather than reporting an earlier save as its result.
		<-job.done
		if admitted {
			return job.err
		}
	}
}

// saveWorldOwned preserves synchronous command completion. Commands join any
// earlier submitted write before capturing their own ordered save.
// Waiting here still pauses gameplay; workers must never need the owner to
// complete. Public SaveWorld waits outside ownership instead.
func (s *Server) saveWorldOwned() error {
	if s.WorldDir != "" {
		return s.saveWorldDir(true)
	}
	if job := s.pendingCompactWorldSaveOwned(); job != nil {
		<-job.done
	}
	job, err := s.startCompactWorldSaveOwned()
	if err != nil {
		return err
	}
	<-job.done
	return job.err
}

// LoadWorld restores block overrides at boot, per dimension. Missing
// files mean a fresh world, not an error, mirroring vanilla's
// first-boot generate.
//
// It is idempotent, and Serve calls it: a server configured with a
// world directory serves that world whether or not its caller
// remembered to load it, and a caller that did (main does) pays nothing
// for the second call.
func (s *Server) LoadWorld() error {
	return s.loadWorldOnce(s.loadWorld)
}

// LoadDedicatedWorld checks the current native generator record on startup.
func (s *Server) LoadDedicatedWorld() error {
	if s.WorldDir == "" {
		return s.LoadWorld()
	}
	return s.loadWorldOnce(func() error { return s.loadWorldDir(true) })
}

func (s *Server) loadWorldOnce(load func() error) error {
	s.loadMu.Lock()
	defer s.loadMu.Unlock()
	if s.worldLoaded {
		return nil
	}
	if err := load(); err != nil {
		return err
	}
	s.worldLoaded = true
	return nil
}

// loadWorld is LoadWorld's body, run once under loadMu.
func (s *Server) loadWorld() error {
	if s.WorldDir != "" {
		return s.loadWorldDir(false)
	}
	if err := s.applyLevelType(); err != nil {
		return err
	}
	if s.WorldPath == "" {
		return nil
	}
	for name, d := range s.dims {
		path := s.WorldPath
		if name != dimOverworld {
			path += "." + strings.TrimPrefix(name, "minecraft:")
		}
		if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err := d.w.Load(path); err != nil {
			return err
		}
	}
	return nil
}

// saveWorldDir joins earlier native writes, captures the save under simulation
// ownership, and waits for completion. A partial save includes server-wide
// data and admitted players.
func (s *Server) saveWorldDir(full bool) error {
	if full {
		s.waitNativeWorldSaveOwned()
	} else {
		s.waitNativeWriteLaneOwned()
	}
	job, err := s.startNativeWorldSaveOwned(full)
	if err != nil {
		return err
	}
	<-job.done
	s.recordNativeSaveOwned(job)
	return job.err
}

// loadWorldDir reads a world in the real server's format: the level
// metadata first (time of day, spawn, game rules), then each
// dimension's chunks. A world directory that does not exist is a fresh
// world, not an error.
func (s *Server) loadWorldDir(dedicated bool) error {
	load := world.LoadLevel
	if dedicated {
		load = world.LoadDedicatedLevel
	}
	lv, err := load(s.WorldDir)
	if err != nil {
		return err
	}
	var savedPacks *world.DataPackConfig
	if lv != nil {
		savedPacks = lv.DataPacks
		if lv.LevelName != "" && s.LevelName == "" {
			s.LevelName = lv.LevelName
		}
		if lv.HasSeed {
			s.WorldSeed = lv.Seed
		}
		if lv.Generator != "" {
			s.LevelType = lv.Generator
			s.FlatPreset = lv.Flat
			s.flatGeneratorOptions = lv.FlatOptions
		}
		if lv.HasGenerateStructures {
			s.GenerateStructures = lv.GenerateStructures
		}
		s.bonusChest = lv.BonusChest
		if lv.HasSpawn {
			s.setWorldSpawnSettings(lv.SpawnDimension, lv.Spawn, lv.SpawnYaw, lv.SpawnPitch)
		}
		if lv.DayTime != 0 {
			s.setDayTime(lv.DayTime)
		}
		s.setGameTimeBase(lv.GameTime)
		s.rulesMu.Lock()
		s.difficultyLocked = lv.DifficultyLocked
		s.hardcore = lv.Hardcore
		// Dedicated difficulty applies even to a locked save. The save
		// decides whether this world is hardcore. Preserve the saved
		// difficulty for an embedded server with no configured value.
		switch {
		case s.propertyDifficulty != nil && s.hardcore:
			s.difficulty = DifficultyHard
		case s.propertyDifficulty != nil:
			s.difficulty = *s.propertyDifficulty
		case lv.Difficulty != "":
			s.difficulty = difficultyByte(lv.Difficulty)
		}
		for k, v := range lv.GameRules {
			if _, ok := s.gameRules[k]; ok {
				s.gameRules[k] = v
			}
		}
		s.rulesMu.Unlock()
	}
	s.folderPacks = selectFolderPacks(s.WorldDir, savedPacks)
	if err := s.loadBiomeRegistry(); err != nil {
		return err
	}
	if dedicated && lv != nil && lv.Flat != nil {
		lv.Flat.Biome = s.resolveSavedBiome(lv.Flat.Biome)
	}
	s.loadWorldBorders()
	if err := s.maps.loadNative(s.WorldDir); err != nil {
		return err
	}
	if err := s.applyLevelType(); err != nil {
		return err
	}
	for name, d := range s.dims {
		if err := d.w.LoadDimensionWithBiomeResolver(s.WorldDir, name, d.minY, d.height, s.resolveSavedBiome); err != nil {
			return err
		}
		d.restoreExplorerDestinations()
		d.biomes = d.w.TakeSavedFlatBiomes()
		s.loadNativeForcedChunks(name)
	}
	// Native container locks can refer to a tag from a world pack.
	if err := s.loadConfigurationItemTags(); err != nil {
		return err
	}
	s.rebuildForcedTerrainOwned()
	// The chunks brought their block entities with them; without this a
	// loaded chest would stand there open and empty.
	s.restoreBlockEntities()
	s.restoreScheduledChunkTicks()
	for _, d := range s.dims {
		if err := s.restoreEntities(d); err != nil {
			return err
		}
	}
	if err := s.loadPlayerFiles(); err != nil {
		return err
	}
	s.loadPlayerMetaFiles()
	if err := s.loadNativeRandomSequences(); err != nil {
		return err
	}
	if err := s.loadNativeBossbars(); err != nil {
		return err
	}
	if err := s.loadNativeScoreboard(); err != nil {
		return err
	}
	if err := s.loadNativeCommandStorage(); err != nil {
		return err
	}
	s.loadFunctions()
	s.loadFunctionTags()
	s.loadFunctionSchedule()
	s.loadWorldClocks()
	s.loadAdvancementPacks()
	if err := s.loadTestInstancePacks(); err != nil {
		return err
	}
	// Publish cold weather after all required world resources have loaded.
	s.loadNativeWeather()
	return nil
}

// levelName is the name level.dat carries: the configured one, or the
// world directory's own name, which is how vanilla names a world.
func (s *Server) levelName() string {
	if s.LevelName != "" {
		return s.LevelName
	}
	return filepath.Base(filepath.Clean(s.WorldDir))
}

// difficultyName renders a difficulty byte the way level.dat holds it.
func difficultyName(v byte) string {
	switch v {
	case DifficultyPeaceful:
		return "peaceful"
	case DifficultyEasy:
		return "easy"
	case DifficultyHard:
		return "hard"
	default:
		return "normal"
	}
}

// difficultyByte parses level.dat's difficulty name.
func difficultyByte(name string) byte {
	switch name {
	case "peaceful":
		return DifficultyPeaceful
	case "easy":
		return DifficultyEasy
	case "hard":
		return DifficultyHard
	default:
		return DifficultyNormal
	}
}

// floor converts a world coordinate to its containing block coordinate.
func floor(v float64) int { return int(math.Floor(v)) }

// WorldSpawn returns the centered coordinates of the stored spawn block.
// A world without a stored spawn uses its generator's suggestion.
func (s *Server) WorldSpawn() (x, y, z float64) {
	s.spawnMu.Lock()
	defer s.spawnMu.Unlock()
	if s.haveSpawn {
		return float64(s.spawnPos[0]) + 0.5, float64(s.spawnPos[1]), float64(s.spawnPos[2]) + 0.5
	}
	return s.world.Spawn()
}

func (s *Server) worldSpawnSettings() (dim string, pos [3]int, yaw, pitch float32, present bool) {
	s.spawnMu.Lock()
	defer s.spawnMu.Unlock()
	dim = s.spawnDimension
	if dim == "" {
		dim = dimOverworld
	}
	return dim, s.spawnPos, s.spawnYaw, s.spawnPitch, s.haveSpawn
}

func (s *Server) worldSpawnLevel() (*dimension, float32, float32) {
	dim, _, yaw, pitch, _ := s.worldSpawnSettings()
	return s.defaultSpawnDimension(dim), yaw, pitch
}

// setWorldSpawn records a generated spawn block.
func (s *Server) setWorldSpawn(px, py, pz int) {
	s.spawnMu.Lock()
	s.spawnPos = [3]int{px, py, pz}
	s.spawnDimension = dimOverworld
	s.haveSpawn = true
	s.spawnMu.Unlock()
}

// setWorldSpawnSettings reports changes to the dimension, position or rotation.
func (s *Server) setWorldSpawnSettings(dim string, pos [3]int, yaw, pitch float32) bool {
	if dim == "" {
		dim = dimOverworld
	}
	s.spawnMu.Lock()
	defer s.spawnMu.Unlock()
	// The Java spawn record distinguishes signed zeros. Both rotations
	// go out as floats, even when the change is only a sign bit.
	changed := !s.haveSpawn || s.spawnDimension != dim || s.spawnPos != pos ||
		math.Float32bits(s.spawnYaw) != math.Float32bits(yaw) ||
		math.Float32bits(s.spawnPitch) != math.Float32bits(pitch)
	s.spawnDimension = dim
	s.spawnPos = pos
	s.spawnYaw, s.spawnPitch = yaw, pitch
	s.haveSpawn = true
	return changed
}

// disconnectSoon kicks one session and closes the socket after the
// writer flushes the kick.
func (s *Server) disconnectSoon(sess *Session, reason string) {
	if err := sess.writePlayOnly(sess.ids().PlayDisconnect, literal(reason).content()); err != nil {
		sess.closeQueue()
		return
	}
	sess.closing.Store(true)
	go func() {
		time.Sleep(200 * time.Millisecond)
		_ = sess.conn.Close()
	}()
}

// Shutdown stops the server like vanilla /stop: listeners close (Serve
// unblocks), every player is kicked with reason, and the world halts.
// Calls join runtime work and are idempotent across concurrent callers.
// A synchronous gameplay hook or command must request shutdown asynchronously
// (go s.Shutdown(reason)); it cannot join its own simulation action.
func (s *Server) Shutdown(reason string) {
	if reason == "" {
		reason = "Server closed"
	}
	s.shutdown(literal(reason))
}

func (s *Server) shutdown(reason component) {
	if !s.shuttingDown.CompareAndSwap(false, true) {
		if s.runtimeDone != nil {
			<-s.runtimeDone
		}
		return
	}
	if s.runtimeDone != nil {
		defer close(s.runtimeDone)
	}
	s.discardSimulationActions()
	// Exclude startup/attachment before taking ownership of the singleton
	// cleanup. No owner action is held while joining runtime goroutines.
	s.runtimeMu.Lock()
	stop := s.runtimeStop
	s.runtimeStop = nil
	if s.runtimeCancel != nil {
		s.runtimeCancel()
	}
	s.listenersMu.Lock()
	for ln := range s.listeners {
		_ = ln.Close()
	}
	s.listenersMu.Unlock()
	s.runtimeMu.Unlock()
	var reasonBody []byte
	var playConns []net.Conn
	s.sessions.Range(func(_, v any) bool {
		sess := v.(*Session)
		if sess.state.Load() == StatePlay {
			if reasonBody == nil {
				reasonBody = reason.content()
			}
			if err := sess.disconnectPlayDataAfterWrite(reasonBody); err != nil {
				sess.closing.Store(true)
				if sess.conn != nil {
					_ = sess.conn.Close()
				}
			} else if sess.conn != nil {
				playConns = append(playConns, sess.conn)
			}
		} else if sess.conn != nil {
			_ = sess.conn.Close()
		}
		return true
	})
	s.joinShutdown.disconnected.Store(true)
	doneWaiting := make(chan struct{})
	var closeTimerDone chan struct{}
	if len(playConns) > 0 {
		closeTimerDone = make(chan struct{})
		go func() {
			defer close(closeTimerDone)
			timer := time.NewTimer(200 * time.Millisecond)
			defer timer.Stop()
			select {
			case <-doneWaiting:
				return
			case <-timer.C:
				for _, conn := range playConns {
					_ = conn.Close()
				}
			}
		}()
	}
	if stop != nil {
		stop()
	}
	s.stopJoinPreparation()
	s.connections.Wait()
	close(doneWaiting)
	if closeTimerDone != nil {
		<-closeTimerDone
	}
	s.stopPlugins()
	// Drain an in-flight external action before retiring shard workers. Public
	// action ingress rejects shutdown, so no new world mutation can follow.
	s.simulationAction(func() {
		s.closeAllWorldviewsOwned()
		s.retireAvatarsOwned("Server closed")
	})
	s.saveAdminProfiles()
	// Admitted saves own detached values and must finish even after cancellation.
	// Disconnect cleanup may have submitted its last data save during shutdown;
	// connections have now joined. Read the latest receipts under ownership and
	// join outside it before retiring world workers.
	var save *compactWorldSaveJob
	var dataSave *serverDataSaveJob
	var nativeSave *nativeWorldSaveJob
	var nativeTail <-chan struct{}
	s.simulationAction(func() {
		save = s.compactSave
		dataSave = s.dataSave
		nativeSave = s.nativeSave
		nativeTail = s.nativeWriteTail
	})
	if save != nil {
		<-save.done
	}
	if dataSave != nil {
		<-dataSave.done
	}
	if nativeTail != nil {
		<-nativeTail
		s.simulationAction(func() { s.scheduledRetirementOwned(false) })
	}
	if nativeSave != nil {
		<-nativeSave.done
		s.simulationAction(func() { s.recordNativeSaveOwned(nativeSave) })
	}
	s.simulation.workers.stop()
	s.stopChunkEncoder()
	for _, d := range s.dims {
		d.w.Stop()
	}
}
