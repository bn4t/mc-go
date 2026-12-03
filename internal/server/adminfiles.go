package server

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// The admin json files live in the server directory in vanilla's
// exact format — two-space indent, "forever" expiry, a
// "yyyy-MM-dd HH:mm:ss -0700" created stamp — so the four files are
// interchangeable with a real server's and diff cleanly in the
// blackbox suite.

type adminOpEntry struct {
	UUID                string `json:"uuid"`
	Name                string `json:"name"`
	Level               int    `json:"level"`
	BypassesPlayerLimit bool   `json:"bypassesPlayerLimit"`
}

type adminWLEntry struct {
	UUID string `json:"uuid"`
	Name string `json:"name"`
}

type adminBanEntry struct {
	UUID    string  `json:"uuid"`
	Name    string  `json:"name"`
	Created string  `json:"created"`
	Source  string  `json:"source"`
	Expires string  `json:"expires"`
	Reason  *string `json:"reason,omitempty"`
}

func (e adminBanEntry) profileReason() profileBanReason {
	if e.Reason == nil {
		return profileBanReason{useDefault: true}
	}
	return profileBanReason{text: *e.Reason}
}

type adminIPBanEntry struct {
	IP      string `json:"ip"`
	Created string `json:"created"`
	Source  string `json:"source"`
	Expires string `json:"expires"`
	Reason  string `json:"reason"`
}

// adminStamp renders created the way vanilla's ban entries do.
func adminStamp(t time.Time) string {
	return t.Format("2006-01-02 15:04:05 -0700")
}

// writeAdminFile writes one file under ServerDir, pretty-printed like
// vanilla (a missing ServerDir turns every write into a no-op, which
// keeps library embeddings and tests file-free).
func (s *Server) writeAdminFile(name string, v any) {
	if s.ServerDir == "" {
		return
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return
	}
	_ = os.WriteFile(filepath.Join(s.ServerDir, name),
		bytes.TrimSuffix(buf.Bytes(), []byte("\n")), 0o644)
}

// LoadAdminFiles reads the four admin lists from ServerDir, creating
// each as "[]" when absent — vanilla creates them at boot.
func (s *Server) LoadAdminFiles() error {
	if s.ServerDir == "" {
		return nil
	}
	read := func(name string, out any) error {
		b, err := os.ReadFile(filepath.Join(s.ServerDir, name))
		if os.IsNotExist(err) {
			s.writeAdminFile(name, out)
			return nil
		}
		if err != nil {
			return err
		}
		return json.Unmarshal(b, out)
	}
	var ops []adminOpEntry
	if err := read("ops.json", &ops); err != nil {
		return err
	}
	s.rulesMu.Lock()
	if s.ops == nil {
		s.ops = map[string]int{}
	}
	for _, e := range ops {
		s.ops[e.Name] = e.Level
	}
	s.opsList = ops
	s.rulesMu.Unlock()

	var wl []adminWLEntry
	if err := read("whitelist.json", &wl); err != nil {
		return err
	}
	var bans []adminBanEntry
	if err := read("banned-players.json", &bans); err != nil {
		return err
	}
	var ips []adminIPBanEntry
	if err := read("banned-ips.json", &ips); err != nil {
		return err
	}
	s.banMu.Lock()
	s.setWhitelistEntries(wl)
	if s.bannedNames == nil {
		s.bannedNames = map[string]profileBanReason{}
	}
	for _, e := range bans {
		s.bannedNames[e.Name] = e.profileReason()
	}
	s.bansList = bans
	s.rebuildBannedUUIDs()
	if s.bannedIPs == nil {
		s.bannedIPs = map[string]string{}
	}
	for _, e := range ips {
		s.bannedIPs[e.IP] = e.Reason
	}
	s.ipBansList = ips
	s.banMu.Unlock()
	return nil
}

// setWhitelistEntries rebuilds the admission and command indexes from the
// persisted rows. The caller holds banMu.
func (s *Server) setWhitelistEntries(wl []adminWLEntry) {
	names := make(map[string]bool, len(wl))
	uuids := make(map[string]struct{}, len(wl))
	for _, e := range wl {
		names[e.Name] = true
		uuids[strings.ToLower(e.UUID)] = struct{}{}
	}
	s.whitelisted = names
	s.whitelistedUUIDs = uuids
	s.whitelistList = wl
}

// hasPlayerLimitException checks the flag on the configured profile UUID.
// A nil UUID checks whether an online login at capacity needs authentication
// before the server can make the UUID-specific decision.
func (s *Server) hasPlayerLimitException(uuid *[16]byte) bool {
	var id string
	if uuid != nil {
		id = DashUUID(*uuid)
	}
	s.rulesMu.RLock()
	defer s.rulesMu.RUnlock()
	for _, entry := range s.opsList {
		if entry.BypassesPlayerLimit && (uuid == nil || strings.EqualFold(entry.UUID, id)) {
			return true
		}
	}
	return false
}

// persistOpsLocked writes ops.json from opsList (rulesMu held).
func (s *Server) persistOpsLocked() {
	out := make([]adminOpEntry, len(s.opsList))
	copy(out, s.opsList)
	adminFilesOrder(out, func(e adminOpEntry) string { return e.UUID })
	s.writeAdminFile("ops.json", out)
}

// opListAdd records an op; opListDel removes it. rulesMu held.
func (s *Server) opListAdd(name string, level int) {
	for _, e := range s.opsList {
		if e.Name == name {
			return
		}
	}
	s.opsList = append(s.opsList, adminOpEntry{
		UUID: DashUUID(offlineUUID(name)), Name: name, Level: level,
	})
	s.persistOpsLocked()
}

func (s *Server) opListDel(name string) {
	keep := s.opsList[:0]
	for _, e := range s.opsList {
		if e.Name != name {
			keep = append(keep, e)
		}
	}
	s.opsList = append([]adminOpEntry(nil), keep...)
	s.persistOpsLocked()
}

// whitelistAdd/whitelistRemove keep list and map together (banMu held).
func (s *Server) whitelistAdd(name string) {
	for _, e := range s.whitelistList {
		if e.Name == name {
			return
		}
	}
	s.setWhitelistEntries(append(s.whitelistList, adminWLEntry{
		UUID: DashUUID(offlineUUID(name)), Name: name,
	}))
	out := append([]adminWLEntry(nil), s.whitelistList...)
	adminFilesOrder(out, func(e adminWLEntry) string { return e.UUID })
	s.writeAdminFile("whitelist.json", out)
}

func (s *Server) whitelistRemove(name string) {
	keep := s.whitelistList[:0]
	for _, e := range s.whitelistList {
		if e.Name != name {
			keep = append(keep, e)
		}
	}
	s.setWhitelistEntries(append([]adminWLEntry(nil), keep...))
	out := append([]adminWLEntry(nil), s.whitelistList...)
	adminFilesOrder(out, func(e adminWLEntry) string { return e.UUID })
	s.writeAdminFile("whitelist.json", out)
}

// reloadWhitelist re-reads whitelist.json from ServerDir — vanilla's
// /whitelist reload replaces the list from disk.
func (s *Server) reloadWhitelist() {
	if s.ServerDir == "" {
		return
	}
	b, err := os.ReadFile(filepath.Join(s.ServerDir, "whitelist.json"))
	if err != nil {
		return
	}
	var wl []adminWLEntry
	if json.Unmarshal(b, &wl) == nil {
		s.banMu.Lock()
		s.setWhitelistEntries(wl)
		s.banMu.Unlock()
	}
}

// banListAdd/banListDel keep the banned-players list in vanilla order
// (banMu held); the name-keyed reason map is updated by the caller.
func (s *Server) banListAdd(name string, reason *string, source string) {
	for _, e := range s.bansList {
		if e.Name == name {
			return
		}
	}
	s.bansList = append(s.bansList, adminBanEntry{
		UUID:    DashUUID(offlineUUID(name)),
		Name:    name,
		Created: adminStamp(time.Now()),
		Source:  source,
		Expires: "forever",
		Reason:  reason,
	})
	s.saveBanList()
}

func (s *Server) banListDel(name string) {
	keep := s.bansList[:0]
	for _, e := range s.bansList {
		if e.Name != name {
			keep = append(keep, e)
		}
	}
	s.bansList = append([]adminBanEntry(nil), keep...)
	s.saveBanList()
}

// rebuildBannedUUIDs derives the offline 776 admission index from the saved
// rows. Rebuilding keeps other entries for the same UUID after a name-based
// pardon. The caller holds banMu.
func (s *Server) rebuildBannedUUIDs() {
	uuids := make(map[string]profileBanReason, len(s.bansList))
	for _, entry := range s.bansList {
		uuids[strings.ToLower(entry.UUID)] = entry.profileReason()
	}
	s.bannedUUIDs = uuids
}

func (s *Server) saveBanList() {
	s.rebuildBannedUUIDs()
	out := append([]adminBanEntry(nil), s.bansList...)
	adminFilesOrder(out, func(e adminBanEntry) string { return e.UUID })
	s.writeAdminFile("banned-players.json", out)
}

func (s *Server) ipBanListAdd(ip, reason, source string) {
	for _, e := range s.ipBansList {
		if e.IP == ip {
			return
		}
	}
	s.ipBansList = append(s.ipBansList, adminIPBanEntry{
		IP:      ip,
		Created: adminStamp(time.Now()),
		Source:  source,
		Expires: "forever",
		Reason:  reason,
	})
	out := append([]adminIPBanEntry(nil), s.ipBansList...)
	adminFilesOrder(out, func(e adminIPBanEntry) string { return e.IP })
	s.writeAdminFile("banned-ips.json", out)
}

func (s *Server) ipBanListDel(ip string) {
	keep := s.ipBansList[:0]
	for _, e := range s.ipBansList {
		if e.IP != ip {
			keep = append(keep, e)
		}
	}
	s.ipBansList = append([]adminIPBanEntry(nil), keep...)
	out := append([]adminIPBanEntry(nil), s.ipBansList...)
	adminFilesOrder(out, func(e adminIPBanEntry) string { return e.IP })
	s.writeAdminFile("banned-ips.json", out)
}

func (s *Server) usesOfflineUUIDAdmission(protocol int32) bool {
	return protocol == ProtocolVersion && !s.OnlineMode
}

// whitelistAllows uses the established offline 26.2 profile UUID. Other
// admissions retain their name lookup and existing Play operator exception.
func (s *Server) whitelistAllows(p *playerRecord, playAdmission bool) bool {
	if !s.whitelistOn.Load() {
		return true
	}
	profile := p.profile()
	id := DashUUID(profile.UUID)
	matchUUID := p.java != nil && s.usesOfflineUUIDAdmission(p.java.ver.Protocol)
	s.banMu.Lock()
	var listed bool
	if matchUUID {
		_, listed = s.whitelistedUUIDs[id]
	} else {
		listed = s.whitelisted[profile.Name]
	}
	s.banMu.Unlock()
	if listed {
		return true
	}
	if !matchUUID && !playAdmission {
		return false
	}
	s.rulesMu.RLock()
	defer s.rulesMu.RUnlock()
	for _, entry := range s.opsList {
		if strings.EqualFold(entry.UUID, id) {
			return true
		}
	}
	return false
}

// adminFilesOrder sorts entries the way vanilla writes them: each
// StoredUserList iterates its HashMap<String, entry>, so file order
// is bucket order of the spread String hash of the key — the dashed
// uuid for player lists, the ip for banned-ips — with insertion
// order inside a bucket.
func adminFilesOrder[T any](items []T, key func(T) string) {
	if len(items) < 2 {
		return
	}
	c := hashMapCap(len(items))
	spread := func(h int32) int32 { return h ^ int32(uint32(h)>>16) }
	sort.SliceStable(items, func(i, j int) bool {
		return spread(javaStringHash(key(items[i])))&int32(c-1) <
			spread(javaStringHash(key(items[j])))&int32(c-1)
	})
}
