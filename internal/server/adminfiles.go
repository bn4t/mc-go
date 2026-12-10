package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"slices"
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

type adminWLEntry = adminProfile

type adminBanEntry struct {
	UUID    string  `json:"uuid"`
	Name    string  `json:"name"`
	Created string  `json:"created"`
	Source  string  `json:"source"`
	Expires string  `json:"expires"`
	Reason  *string `json:"reason,omitempty"`
	expiry  time.Time
}

func (e adminBanEntry) profileReason() profileBanReason {
	if e.Reason == nil {
		return profileBanReason{useDefault: true}
	}
	return profileBanReason{text: *e.Reason}
}

type adminIPBanEntry struct {
	IP      string  `json:"ip"`
	Created string  `json:"created"`
	Source  string  `json:"source"`
	Expires string  `json:"expires"`
	Reason  *string `json:"reason,omitempty"`
	expiry  time.Time
}

const adminTimeLayout = "2006-01-02 15:04:05 -0700"

// adminStamp renders created the way vanilla's ban entries do.
func adminStamp(t time.Time) string {
	return t.Format(adminTimeLayout)
}

func adminBanExpiry(value string) time.Time {
	if value == "" || value == "forever" {
		return time.Time{}
	}
	parsed, err := time.Parse(adminTimeLayout, value)
	if err != nil {
		return time.Time{}
	}
	return parsed
}

func earlierBanExpiry(earliest, expiry time.Time) time.Time {
	if !expiry.IsZero() && (earliest.IsZero() || expiry.Before(earliest)) {
		return expiry
	}
	return earliest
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

// LoadAdminFiles reads the four admin lists from ServerDir and creates
// empty arrays for missing files.
func (s *Server) LoadAdminFiles() error {
	if s.ServerDir == "" {
		return nil
	}
	read := func(name string, out any) error {
		b, err := os.ReadFile(filepath.Join(s.ServerDir, name))
		missing := os.IsNotExist(err)
		if err != nil && !missing {
			return err
		}
		doc := bytes.TrimSpace(b)
		reset := missing || bytes.Equal(doc, []byte("null"))
		invalidOps := !reset && name == "ops.json" && (len(doc) == 0 || doc[0] != '[' || !json.Valid(b))
		if invalidOps {
			log.Print("Failed to load operators list: invalid ops.json")
		}
		if reset || invalidOps {
			s.writeAdminFile(name, json.RawMessage("[]"))
			return nil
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
	data, err := os.ReadFile(filepath.Join(s.ServerDir, "whitelist.json"))
	switch {
	case err == nil:
		wl = decodeWhitelistDocument(data)
	case os.IsNotExist(err):
		s.writeAdminFile("whitelist.json", json.RawMessage("[]"))
	default:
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
	for i := range bans {
		bans[i].expiry = adminBanExpiry(bans[i].Expires)
	}
	for i := range ips {
		if key, ok := canonicalIPv6BanKey(ips[i].IP); ok {
			ips[i].IP = key
		}
		ips[i].expiry = adminBanExpiry(ips[i].Expires)
	}
	s.banMu.Lock()
	s.setWhitelistEntries(wl)
	s.bansList = bans
	s.rebuildProfileBans()
	s.ipBansList = ips
	s.rebuildIPBans()
	s.banMu.Unlock()
	if !s.OnlineMode && s.loadAdminProfiles() {
		s.saveAdminProfiles()
	}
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
func (s *Server) whitelistAdd(profiles ...adminProfile) {
	s.setWhitelistEntries(append(s.whitelistList, profiles...))
	out := append([]adminWLEntry(nil), s.whitelistList...)
	adminFilesOrder(out, func(e adminWLEntry) string { return e.UUID })
	s.writeAdminFile("whitelist.json", out)
}

func (s *Server) whitelistRemove(profile adminProfile) bool {
	keep := slices.DeleteFunc(s.whitelistList, func(e adminWLEntry) bool {
		return profile.matchesEntry(e.UUID, e.Name)
	})
	if len(keep) == len(s.whitelistList) {
		return false
	}
	s.setWhitelistEntries(keep)
	out := append([]adminWLEntry{}, keep...)
	adminFilesOrder(out, func(e adminWLEntry) string { return e.UUID })
	s.writeAdminFile("whitelist.json", out)
	return true
}

// reloadWhitelist replaces the live list from a readable document.
// An unreadable file leaves the existing entries in place.
func (s *Server) reloadWhitelist() {
	if s.ServerDir == "" {
		return
	}
	b, err := os.ReadFile(filepath.Join(s.ServerDir, "whitelist.json"))
	if err != nil {
		return
	}
	wl := decodeWhitelistDocument(b)
	s.banMu.Lock()
	s.setWhitelistEntries(wl)
	s.banMu.Unlock()
}

func decodeWhitelistDocument(data []byte) []adminWLEntry {
	reader := json.NewDecoder(bytes.NewReader(data))
	reader.UseNumber()
	var rows []any
	if reader.Decode(&rows) != nil || reader.Decode(new(any)) != io.EOF {
		return nil
	}
	entries := make([]adminWLEntry, 0, len(rows))
	index := make(map[[16]byte]int, len(rows))
	for _, value := range rows {
		row, object := value.(map[string]any)
		if !object {
			// A non-object interrupts the load after the preceding rows.
			break
		}
		rawUUID, _ := row["uuid"].(string)
		uuid, ok := parseWhitelistUUID(rawUUID)
		if !ok {
			continue
		}
		var name string
		switch rawName := row["name"].(type) {
		case string:
			name = rawName
		case json.Number, bool:
			name = fmt.Sprint(rawName)
		default:
			continue
		}
		entry := adminWLEntry{UUID: DashUUID(uuid), Name: name}
		if at, exists := index[uuid]; exists {
			entries[at] = entry
		} else {
			index[uuid] = len(entries)
			entries = append(entries, entry)
		}
	}
	return entries
}

// Saved UUIDs use five hexadecimal groups. Short groups are left-padded
// before decoding so aliases of the same UUID share one membership entry.
func parseWhitelistUUID(text string) ([16]byte, bool) {
	widths := [...]int{8, 4, 4, 4, 12}
	if len(text) > 36 {
		return [16]byte{}, false
	}
	groups := strings.SplitN(text, "-", len(widths)+1)
	if len(groups) != len(widths) {
		return [16]byte{}, false
	}
	var compact strings.Builder
	compact.Grow(32)
	for i, group := range groups {
		if len(group) == 0 || len(group) > widths[i] {
			return [16]byte{}, false
		}
		compact.WriteString("000000000000"[:widths[i]-len(group)])
		compact.WriteString(group)
	}
	uuid, err := parseProfileUUID(compact.String())
	return uuid, err == nil
}

// banListAdd and banListDel update the ordered profile-ban rows under banMu.
func (s *Server) banListAdd(profile adminProfile, reason *string, source string) {
	s.bansList = append(s.bansList, adminBanEntry{
		UUID:    profile.UUID,
		Name:    profile.Name,
		Created: adminStamp(time.Now()),
		Source:  source,
		Expires: "forever",
		Reason:  reason,
	})
	s.saveBanList()
}

func (s *Server) banListDel(profile adminProfile) bool {
	keep := slices.DeleteFunc(s.bansList, func(e adminBanEntry) bool {
		return profile.matchesEntry(e.UUID, e.Name)
	})
	if len(keep) == len(s.bansList) {
		return false
	}
	s.bansList = keep
	s.saveBanList()
	return true
}

// Unresolved command profiles carry only the legacy exact-name key.
func (profile adminProfile) matchesEntry(uuid, name string) bool {
	if profile.UUID != "" {
		return strings.EqualFold(profile.UUID, uuid)
	}
	return profile.Name == name
}

// rebuildProfileBans refreshes both identity indexes and the earliest expiry.
// The caller holds banMu. Keep the map instances for an in-progress lookup.
func (s *Server) rebuildProfileBans() {
	if s.bannedNames == nil {
		s.bannedNames = make(map[string]profileBanReason, len(s.bansList))
	}
	if s.bannedUUIDs == nil {
		s.bannedUUIDs = make(map[string]profileBanReason, len(s.bansList))
	}
	clear(s.bannedNames)
	clear(s.bannedUUIDs)
	s.nextProfileBanExpiry = time.Time{}
	for _, entry := range s.bansList {
		reason := entry.profileReason()
		s.bannedNames[entry.Name] = reason
		s.bannedUUIDs[strings.ToLower(entry.UUID)] = reason
		s.nextProfileBanExpiry = earlierBanExpiry(s.nextProfileBanExpiry, entry.expiry)
	}
}

func (s *Server) saveBanList() {
	s.rebuildProfileBans()
	out := append([]adminBanEntry{}, s.bansList...)
	adminFilesOrder(out, func(e adminBanEntry) string { return e.UUID })
	s.writeAdminFile("banned-players.json", out)
}

func (s *Server) ipBanListAdd(ip string, reason *string, source string) {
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
	s.saveIPBanList()
}

func (s *Server) ipBanListDel(ip string) {
	keep := s.ipBansList[:0]
	for _, e := range s.ipBansList {
		if e.IP != ip {
			keep = append(keep, e)
		}
	}
	s.ipBansList = append([]adminIPBanEntry(nil), keep...)
	s.saveIPBanList()
}

func (s *Server) rebuildIPBans() {
	if s.bannedIPs == nil {
		s.bannedIPs = make(map[string]*string, len(s.ipBansList))
	}
	clear(s.bannedIPs)
	s.nextIPBanExpiry = time.Time{}
	for _, entry := range s.ipBansList {
		s.bannedIPs[entry.IP] = entry.Reason
		s.nextIPBanExpiry = earlierBanExpiry(s.nextIPBanExpiry, entry.expiry)
	}
}

func (s *Server) saveIPBanList() {
	s.rebuildIPBans()
	out := append([]adminIPBanEntry{}, s.ipBansList...)
	adminFilesOrder(out, func(e adminIPBanEntry) string { return e.IP })
	s.writeAdminFile("banned-ips.json", out)
}

// Ban lookups prune due entries in memory. An admin list mutation writes
// the new rows to disk through saveBanList or saveIPBanList.
func (s *Server) pruneExpiredProfileBans() bool {
	now := time.Now()
	if s.nextProfileBanExpiry.IsZero() || !s.nextProfileBanExpiry.Before(now) {
		return false
	}
	s.bansList = slices.DeleteFunc(s.bansList, func(entry adminBanEntry) bool {
		return !entry.expiry.IsZero() && entry.expiry.Before(now)
	})
	s.rebuildProfileBans()
	return true
}

func (s *Server) pruneExpiredIPBans() bool {
	now := time.Now()
	if s.nextIPBanExpiry.IsZero() || !s.nextIPBanExpiry.Before(now) {
		return false
	}
	s.ipBansList = slices.DeleteFunc(s.ipBansList, func(entry adminIPBanEntry) bool {
		return !entry.expiry.IsZero() && entry.expiry.Before(now)
	})
	s.rebuildIPBans()
	return true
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
	if s.whitelistContains(profile.Name, id, matchUUID) {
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

func (s *Server) whitelistContains(name, uuid string, matchUUID bool) bool {
	s.banMu.Lock()
	defer s.banMu.Unlock()
	if matchUUID {
		_, listed := s.whitelistedUUIDs[uuid]
		return listed
	}
	return s.whitelisted[name]
}

func (s *Server) enforceActiveWhitelistOwned(issuer string, feedback reply) reply {
	if !s.EnforceWhitelist || !s.whitelistOn.Load() {
		return feedback
	}
	for _, sess := range slices.Clone(s.statusPlayers) {
		if sess.gone() || sess.state.Load() != StatePlay {
			continue
		}
		profile := sess.playerRecord.profile()
		if s.whitelistContains(profile.Name, DashUUID(profile.UUID), s.usesOfflineUUIDAdmission(sess.ver.Protocol)) {
			continue
		}
		if profile.Name == issuer {
			// The issuing player receives the command reply before its
			// terminal packet seals the outbound queue.
			if s.gameRuleBool("minecraft:send_command_feedback") {
				s.sendReply(sess, feedback)
			}
			feedback = reply{outcome: feedback.outcome}
		}
		s.disconnectPlayOwned(sess, translatable(notWhitelistedTranslation), "Removed from the whitelist")
	}
	return feedback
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
