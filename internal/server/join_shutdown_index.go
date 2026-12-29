package server

import (
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"mc-go/api/player"
	"mc-go/internal/protocol"
)

type commandTreeCacheKey struct {
	protocol int32
	level    int
}

type commandTreeCacheEntry struct {
	names []string
	body  []byte
}

// joinShutdownState holds auxiliary indexes and caches that eliminate O(N²)
// scans and repeated static encoding across high-concurrency joins, disconnects,
// and server shutdowns. Every field is either guarded by an existing Server lock,
// simulation-owned, or independently synchronized as documented below.
type joinShutdownState struct {
	// Guarded by Server.savedPlayersMu. Lazily rebuilt if Server.savedPlayers
	// is replaced or mutated directly outside rememberPlayerLocked.
	savedByUUID map[[16]byte][]string
	savedMapPtr uintptr
	savedMapLen int

	// Guarded by Server.playersMu. Synchronized with Server.players when
	// records enter/leave through reservePlayerOwned/retirePlayerStateOwned;
	// validated against map pointer and length so direct test mutations safely
	// fall back to linear scans.
	playersByName  map[string][]*playerRecord
	playersByUUID  map[[16]byte][]*playerRecord
	playersMapPtr  uintptr
	playersIndexed int

	// Simulation-owned committed-presence roster strictly ordered by
	// admissionRevision (monotonically appended on commitPlayerAdmissionOwned).
	admittedPlayers []*playerRecord

	// Simulation-owned index of admitted Java sessions still tracked in
	// Server.sessions, keyed by profile UUID. Entries are removed in untrack
	// alongside s.sessions.Delete so no retired transport is ever retained.
	admittedSessionsByUUID map[[16]byte][]*Session

	// Cache of encoded PlayCommands packet bodies keyed by (protocol, opLevel).
	cmdMu    sync.RWMutex
	cmdCache map[commandTreeCacheKey]commandTreeCacheEntry

	// Set by shutdown() immediately after every Play session has been marked
	// disconnecting with a terminal PlayDisconnect queued.
	disconnected atomic.Bool
}

func effectiveSavedPlayerUUID(alias string, p playerPersist) [16]byte {
	uuid := p.UUID
	if uuid == ([16]byte{}) && strings.Count(alias, "-") != 4 {
		uuid = offlineUUID(alias)
	}
	return uuid
}

func savedPlayersMapPtr(m map[string]playerPersist) uintptr {
	if m == nil {
		return 0
	}
	return reflect.ValueOf(m).Pointer()
}

func (s *Server) invalidateSavedPlayersIndexLocked() {
	s.joinShutdown.savedByUUID = nil
	s.joinShutdown.savedMapPtr = 0
	s.joinShutdown.savedMapLen = 0
}

func (s *Server) ensureSavedPlayersIndexLocked() {
	if s.savedPlayers == nil {
		s.savedPlayers = make(map[string]playerPersist)
	}
	ptr := savedPlayersMapPtr(s.savedPlayers)
	if s.joinShutdown.savedByUUID != nil &&
		s.joinShutdown.savedMapPtr == ptr &&
		s.joinShutdown.savedMapLen == len(s.savedPlayers) {
		return
	}
	index := make(map[[16]byte][]string, len(s.savedPlayers))
	for alias, previous := range s.savedPlayers {
		if uuid := effectiveSavedPlayerUUID(alias, previous); uuid != ([16]byte{}) {
			index[uuid] = append(index[uuid], alias)
		}
	}
	s.joinShutdown.savedByUUID = index
	s.joinShutdown.savedMapPtr = ptr
	s.joinShutdown.savedMapLen = len(s.savedPlayers)
}

// rememberPlayerIndexedLocked applies normalizeRememberedPlayers semantics for
// one player in O(1) amortized time using the reverse UUID alias index.
// Callers hold s.savedPlayersMu.
func (s *Server) rememberPlayerIndexedLocked(key string, p playerPersist) {
	s.ensureSavedPlayersIndexLocked()
	if p.UUID != ([16]byte{}) {
		if aliases := s.joinShutdown.savedByUUID[p.UUID]; len(aliases) > 0 {
			kept := aliases[:0]
			for _, alias := range aliases {
				previous, ok := s.savedPlayers[alias]
				if !ok || effectiveSavedPlayerUUID(alias, previous) != p.UUID {
					continue
				}
				s.savedPlayers[alias] = p
				kept = append(kept, alias)
			}
			if len(kept) == 0 {
				delete(s.joinShutdown.savedByUUID, p.UUID)
			} else {
				s.joinShutdown.savedByUUID[p.UUID] = kept
			}
		}
	}
	s.savedPlayers[key] = p
	if eff := effectiveSavedPlayerUUID(key, p); eff != ([16]byte{}) {
		aliases := s.joinShutdown.savedByUUID[eff]
		if !slices.Contains(aliases, key) {
			s.joinShutdown.savedByUUID[eff] = append(aliases, key)
		}
	}
	s.joinShutdown.savedMapPtr = savedPlayersMapPtr(s.savedPlayers)
	s.joinShutdown.savedMapLen = len(s.savedPlayers)
}

func playersMapPtr(m map[player.ID]*playerRecord) uintptr {
	if m == nil {
		return 0
	}
	return reflect.ValueOf(m).Pointer()
}

func (s *Server) playersIndexValidLocked() bool {
	if len(s.players) == 0 {
		return true
	}
	return s.joinShutdown.playersByName != nil &&
		s.joinShutdown.playersMapPtr == playersMapPtr(s.players) &&
		s.joinShutdown.playersIndexed == len(s.players)
}

func (s *Server) rebuildPlayerIndexesLocked() {
	if len(s.players) == 0 {
		s.joinShutdown.playersByName = nil
		s.joinShutdown.playersByUUID = nil
		s.joinShutdown.playersMapPtr = playersMapPtr(s.players)
		s.joinShutdown.playersIndexed = 0
		return
	}
	byName := make(map[string][]*playerRecord, len(s.players))
	byUUID := make(map[[16]byte][]*playerRecord, len(s.players))
	for _, rec := range s.players {
		prof := rec.profile()
		byName[prof.Name] = append(byName[prof.Name], rec)
		byUUID[prof.UUID] = append(byUUID[prof.UUID], rec)
	}
	s.joinShutdown.playersByName = byName
	s.joinShutdown.playersByUUID = byUUID
	s.joinShutdown.playersMapPtr = playersMapPtr(s.players)
	s.joinShutdown.playersIndexed = len(s.players)
}

func (s *Server) indexPlayerRecordLocked(p *playerRecord) {
	ptr := playersMapPtr(s.players)
	if s.joinShutdown.playersByName == nil {
		if len(s.players) > 1 {
			s.rebuildPlayerIndexesLocked()
			return
		}
		s.joinShutdown.playersByName = make(map[string][]*playerRecord)
		s.joinShutdown.playersByUUID = make(map[[16]byte][]*playerRecord)
		s.joinShutdown.playersMapPtr = ptr
		s.joinShutdown.playersIndexed = 0
	}
	if s.joinShutdown.playersMapPtr != ptr || s.joinShutdown.playersIndexed != len(s.players)-1 {
		s.rebuildPlayerIndexesLocked()
		return
	}
	prof := p.profile()
	s.joinShutdown.playersByName[prof.Name] = append(s.joinShutdown.playersByName[prof.Name], p)
	s.joinShutdown.playersByUUID[prof.UUID] = append(s.joinShutdown.playersByUUID[prof.UUID], p)
	s.joinShutdown.playersIndexed = len(s.players)
}

func removePlayerRecordFromSlice(list []*playerRecord, target *playerRecord) []*playerRecord {
	idx := slices.Index(list, target)
	if idx < 0 {
		return list
	}
	last := len(list) - 1
	list[idx] = list[last]
	list[last] = nil
	return list[:last]
}

func (s *Server) unindexPlayerRecordLocked(p *playerRecord) {
	if len(s.players) == 0 {
		s.joinShutdown.playersByName = nil
		s.joinShutdown.playersByUUID = nil
		s.joinShutdown.playersMapPtr = playersMapPtr(s.players)
		s.joinShutdown.playersIndexed = 0
		return
	}
	ptr := playersMapPtr(s.players)
	if s.joinShutdown.playersByName == nil ||
		s.joinShutdown.playersMapPtr != ptr ||
		s.joinShutdown.playersIndexed != len(s.players)+1 {
		s.rebuildPlayerIndexesLocked()
		return
	}
	prof := p.profile()
	if list := removePlayerRecordFromSlice(s.joinShutdown.playersByName[prof.Name], p); len(list) == 0 {
		delete(s.joinShutdown.playersByName, prof.Name)
	} else {
		s.joinShutdown.playersByName[prof.Name] = list
	}
	if list := removePlayerRecordFromSlice(s.joinShutdown.playersByUUID[prof.UUID], p); len(list) == 0 {
		delete(s.joinShutdown.playersByUUID, prof.UUID)
	} else {
		s.joinShutdown.playersByUUID[prof.UUID] = list
	}
	s.joinShutdown.playersIndexed = len(s.players)
}

func (s *Server) hasPlayerConflictLocked(p *playerRecord, profile player.Profile) bool {
	if len(s.players) == 0 {
		return false
	}
	if s.playersIndexValidLocked() {
		for _, other := range s.joinShutdown.playersByName[profile.Name] {
			if other != p && !other.left && (p.java == nil || other.profile() != profile) {
				return true
			}
		}
		for _, other := range s.joinShutdown.playersByUUID[profile.UUID] {
			if other != p && !other.left && (p.java == nil || other.profile() != profile) {
				return true
			}
		}
		return false
	}
	for _, other := range s.players {
		identity := other.profile()
		if other != p && !other.left && (identity.Name == profile.Name || identity.UUID == profile.UUID) {
			if p.java == nil || identity != profile {
				return true
			}
		}
	}
	return false
}

func (s *Server) findPlayerByNameIndexedLocked(name string) *playerRecord {
	if len(s.players) == 0 {
		return nil
	}
	if s.playersIndexValidLocked() {
		for _, p := range s.joinShutdown.playersByName[name] {
			if p.active.Load() && p.profile().Name == name {
				return p
			}
		}
		return nil
	}
	for _, p := range s.players {
		if p.active.Load() && p.profile().Name == name {
			return p
		}
	}
	return nil
}

// findExactProfileActiveOwned returns active records matching profile (excluding
// p) for exact-profile Java replacement in O(1) when the player index is valid.
func (s *Server) findExactProfileActiveOwned(p *playerRecord, profile player.Profile) []*playerRecord {
	if p.java == nil {
		return nil
	}
	s.playersMu.RLock()
	if len(s.players) == 0 {
		s.playersMu.RUnlock()
		return nil
	}
	if s.playersIndexValidLocked() {
		var matches []*playerRecord
		for _, other := range s.joinShutdown.playersByUUID[profile.UUID] {
			if other != p && other.active.Load() && other.profile() == profile {
				matches = append(matches, other)
			}
		}
		s.playersMu.RUnlock()
		return matches
	}
	s.playersMu.RUnlock()
	var matches []*playerRecord
	for _, previous := range s.activePlayersOwned() {
		if previous != p && previous.profile() == profile {
			matches = append(matches, previous)
		}
	}
	return matches
}

func (s *Server) addAdmittedPlayerOwned(p *playerRecord) {
	s.joinShutdown.admittedPlayers = append(s.joinShutdown.admittedPlayers, p)
}

func (s *Server) removeAdmittedPlayerOwned(p *playerRecord) {
	list := s.joinShutdown.admittedPlayers
	idx := slices.Index(list, p)
	if idx < 0 {
		return
	}
	copy(list[idx:], list[idx+1:])
	list[len(list)-1] = nil
	list = list[:len(list)-1]
	if cap(list) > 256 && len(list) < cap(list)/4 {
		list = append([]*playerRecord(nil), list...)
	}
	s.joinShutdown.admittedPlayers = list
}

// admittedPlayersInOrderOwned returns the committed roster in strict
// admissionRevision order when the player index is consistent with s.players.
// Callers must treat the returned slice as read-only.
func (s *Server) admittedPlayersInOrderOwned() ([]*playerRecord, bool) {
	s.playersMu.RLock()
	valid := s.playersIndexValidLocked()
	s.playersMu.RUnlock()
	if !valid {
		return nil, false
	}
	return s.joinShutdown.admittedPlayers, true
}

func (s *Server) addAdmittedSessionOwned(sess *Session) {
	if sess == nil {
		return
	}
	uuid := sess.playerRecord.profile().UUID
	if s.joinShutdown.admittedSessionsByUUID == nil {
		s.joinShutdown.admittedSessionsByUUID = make(map[[16]byte][]*Session)
	}
	list := s.joinShutdown.admittedSessionsByUUID[uuid]
	if !slices.Contains(list, sess) {
		s.joinShutdown.admittedSessionsByUUID[uuid] = append(list, sess)
	}
}

func (s *Server) removeAdmittedSessionOwned(sess *Session) {
	if sess == nil || len(s.joinShutdown.admittedSessionsByUUID) == 0 {
		return
	}
	uuid := sess.playerRecord.profile().UUID
	list := s.joinShutdown.admittedSessionsByUUID[uuid]
	if len(list) == 0 {
		return
	}
	idx := slices.Index(list, sess)
	if idx < 0 {
		return
	}
	last := len(list) - 1
	list[idx] = list[last]
	list[last] = nil
	list = list[:last]
	if len(list) == 0 {
		delete(s.joinShutdown.admittedSessionsByUUID, uuid)
	} else {
		s.joinShutdown.admittedSessionsByUUID[uuid] = list
	}
}

func (s *Server) supersedePlayerSavesIndexedOwned(p *playerRecord) {
	if p.java == nil {
		return
	}
	uuid := p.profile().UUID
	for _, previous := range s.joinShutdown.admittedSessionsByUUID[uuid] {
		if previous != p.java && previous.playerRecord.admitted && previous.playerRecord.profile().UUID == uuid {
			previous.persistenceSuperseded = true
			if previous.reconfiguration.Load() != nil {
				previous.closeQueue()
			}
		}
	}
}

func (s *Server) cachedCommandsBody(proto int32, level int, names []string) ([]byte, bool) {
	key := commandTreeCacheKey{protocol: proto, level: level}
	s.joinShutdown.cmdMu.RLock()
	entry, ok := s.joinShutdown.cmdCache[key]
	s.joinShutdown.cmdMu.RUnlock()
	if ok && slices.Equal(entry.names, names) {
		return entry.body, true
	}
	return nil, false
}

func (s *Server) storeCommandsBody(proto int32, level int, names []string, body []byte) {
	key := commandTreeCacheKey{protocol: proto, level: level}
	entry := commandTreeCacheEntry{
		names: slices.Clone(names),
		body:  body,
	}
	s.joinShutdown.cmdMu.Lock()
	if s.joinShutdown.cmdCache == nil {
		s.joinShutdown.cmdCache = make(map[commandTreeCacheKey]commandTreeCacheEntry, 8)
	}
	s.joinShutdown.cmdCache[key] = entry
	s.joinShutdown.cmdMu.Unlock()
}

func (sess *Session) disconnectPlayDataAfterWrite(data []byte) error {
	id := sess.ids().PlayDisconnect
	return sess.enqueue(sendPkt{
		id: id, data: data, charge: int64(len(data) + protocol.VarIntLen(id)),
		playOnly: true, closeAfter: true,
	})
}
