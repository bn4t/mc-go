package server

import (
	"cmp"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	adminProfileCacheFile  = "usercache.json"
	adminProfileCacheLimit = 1000
)

type adminProfile struct {
	UUID string `json:"uuid"`
	Name string `json:"name"`
}

func offlineAdminProfile(name string) adminProfile {
	return adminProfile{UUID: DashUUID(offlineUUID(name)), Name: name}
}

type cachedAdminProfile struct {
	adminProfile
	ExpiresOn string `json:"expiresOn"`
	expiry    time.Time
	order     uint64
}

// adminProfileCache keeps offline command resolution independent of Login's
// case-sensitive identity. Writes serialize detached rows outside the index
// lock so a slow replacement does not block a new admission's cache update.
type adminProfileCache struct {
	saveMu   sync.Mutex
	mu       sync.Mutex
	profiles map[string]cachedAdminProfile // UUID
	names    map[string]string             // folded name to UUID
	order    uint64
	dirty    bool
	canSave  bool
}

// loadAdminProfiles reports whether startup needs to rewrite the saved cache.
func (s *Server) loadAdminProfiles() bool {
	cache := &s.adminProfiles
	cache.saveMu.Lock()
	defer cache.saveMu.Unlock()
	rows, err := readAdminProfiles(filepath.Join(s.ServerDir, adminProfileCacheFile))
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if err != nil {
		cache.canSave = false
		log.Printf("read admin profiles: %v", err)
		return false
	}
	cache.profiles = make(map[string]cachedAdminProfile, len(rows))
	cache.names = make(map[string]string, len(rows))
	rewrite := len(rows) > adminProfileCacheLimit
	cache.dirty, cache.canSave = rewrite, true
	for i := len(rows) - 1; i >= 0; i-- {
		cache.put(rows[i])
	}
	return rewrite
}

func readAdminProfiles(path string) ([]cachedAdminProfile, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var rows []cachedAdminProfile
	if err := json.Unmarshal(data, &rows); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	for i := range rows {
		row := &rows[i]
		id, err := hex.DecodeString(strings.ReplaceAll(row.UUID, "-", ""))
		if err != nil || len(id) != 16 || !validAdminProfileName(row.Name) {
			return nil, fmt.Errorf("%s: invalid profile row %d", path, i+1)
		}
		row.UUID = DashUUID([16]byte(id))
		row.expiry, err = time.Parse(adminTimeLayout, row.ExpiresOn)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
	}
	return rows, nil
}

func validAdminProfileName(name string) bool {
	if len(name) == 0 || len(name) > 16 {
		return false
	}
	for _, c := range name {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_') {
			return false
		}
	}
	return true
}

func (c *adminProfileCache) put(row cachedAdminProfile) {
	if c.profiles == nil {
		c.profiles = make(map[string]cachedAdminProfile)
		c.names = make(map[string]string)
	}
	name := strings.ToLower(row.Name)
	if previous, ok := c.profiles[row.UUID]; ok {
		priorName := strings.ToLower(previous.Name)
		if priorName != name && c.names[priorName] == row.UUID {
			delete(c.names, priorName)
		}
	}
	c.order++
	row.order = c.order
	c.profiles[row.UUID] = row
	c.names[name] = row.UUID
}

func (c *adminProfileCache) remember(profile adminProfile, now time.Time) {
	expiry := now.AddDate(0, 1, 0)
	if expiry.Day() != now.Day() {
		expiry = expiry.AddDate(0, 0, -expiry.Day())
	}
	c.put(cachedAdminProfile{adminProfile: profile, ExpiresOn: adminStamp(expiry), expiry: expiry})
	c.dirty = true
}

func (s *Server) rememberAdmittedAdminProfile(sess *Session) {
	identity := sess.playerRecord.profile()
	if !validAdminProfileName(identity.Name) {
		return
	}
	profile := adminProfile{UUID: DashUUID(identity.UUID), Name: identity.Name}
	cache := &s.adminProfiles
	cache.mu.Lock()
	defer cache.mu.Unlock()
	cache.remember(profile, time.Now())
}

func (s *Server) resolveOfflineAdminProfile(issuer *Session, name string) (adminProfile, bool) {
	if issuer == nil || !issuer.active.Load() || !s.usesOfflineUUIDAdmission(issuer.ver.Protocol) || !validAdminProfileName(name) {
		return adminProfile{}, false
	}
	if target := s.findSessionByName(name); target != nil && target.ver.Protocol != ProtocolVersion {
		return adminProfile{}, false
	}
	key := strings.ToLower(name)
	cache := &s.adminProfiles
	cache.mu.Lock()
	now := time.Now()
	if row, ok := cache.profiles[cache.names[key]]; ok {
		if now.Before(row.expiry) {
			cache.order++
			row.order = cache.order
			cache.profiles[row.UUID] = row
			cache.mu.Unlock()
			return row.adminProfile, true
		}
		delete(cache.profiles, row.UUID)
		delete(cache.names, key)
	}
	profile := offlineAdminProfile(key)
	cache.remember(profile, now)
	cache.mu.Unlock()
	s.saveAdminProfiles()
	return profile, true
}

// saveAdminProfiles replaces the optional cache atomically. Multiple joins
// may update the index during a write. Their rows remain dirty for the next
// write, and a failed replacement also marks the snapshot for retry.
func (s *Server) saveAdminProfiles() {
	if s.ServerDir == "" {
		return
	}
	cache := &s.adminProfiles
	cache.saveMu.Lock()
	defer cache.saveMu.Unlock()
	cache.mu.Lock()
	if !cache.dirty || !cache.canSave {
		cache.mu.Unlock()
		return
	}
	rows := make([]cachedAdminProfile, 0, len(cache.profiles))
	for _, row := range cache.profiles {
		rows = append(rows, row)
	}
	cache.dirty = false
	cache.mu.Unlock()

	slices.SortFunc(rows, func(a, b cachedAdminProfile) int { return cmp.Compare(b.order, a.order) })
	// Older profiles stay resolvable in memory and may be saved after a lookup.
	rows = rows[:min(len(rows), adminProfileCacheLimit)]
	if err := replaceAdminProfileCache(s.ServerDir, rows); err != nil {
		cache.mu.Lock()
		cache.dirty = true
		cache.mu.Unlock()
		log.Printf("write admin profiles: %v", err)
	}
}

func replaceAdminProfileCache(dir string, rows []cachedAdminProfile) error {
	f, err := os.CreateTemp(dir, ".usercache-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	writeErr := json.NewEncoder(f).Encode(rows)
	closeErr := f.Close()
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), filepath.Join(dir, adminProfileCacheFile))
}
