package server

import (
	"context"
	"crypto/rand"
	"fmt"
	"log"
	"net"
	"slices"
	"strings"
	"time"

	"mc-go/api/player"
	"mc-go/internal/event"
)

const serverFullTranslation = "multiplayer.disconnect.server_full"

var errPlayerCapacity = fmt.Errorf("%w: server is full", player.ErrAdmissionRejected)

// reservePlayerOwned admits a new identity and registers it for host lifecycle
// and capacity accounting. An existing held Java identity reuses its record.
func (s *Server) reservePlayerOwned(ctx context.Context, p *playerRecord) error {
	if p.counted {
		return nil
	}
	if err := actionContextError(ctx); err != nil {
		return err
	}
	if s.ShuttingDown() {
		return player.ErrClosed
	}
	profile := p.profile()
	if profile.Name == "" || len(profile.Name) > 16 || profile.UUID == [16]byte{} {
		return fmt.Errorf("%w: invalid identity", player.ErrAdmissionRejected)
	}
	s.banMu.Lock()
	_, banned := s.profileBanLocked(profile, p.java)
	s.banMu.Unlock()
	if banned || !s.whitelistAllows(p, false) {
		return fmt.Errorf("%w: identity policy", player.ErrAdmissionRejected)
	}
	s.playersMu.RLock()
	conflict := false
	for _, other := range s.players {
		identity := other.profile()
		if other != p && !other.left && (identity.Name == profile.Name || identity.UUID == profile.UUID) {
			// Java retains exact-profile replacement at owned play entry.
			// Neutral avatars reject duplicates, including pending Java login.
			if p.java == nil || identity != profile {
				conflict = true
				break
			}
		}
	}
	s.playersMu.RUnlock()
	if conflict {
		return fmt.Errorf("%w: identity already reserved", player.ErrAdmissionRejected)
	}
	decision, err := s.hooks.BeforeAdmission(ctx, profile)
	if err != nil {
		return err
	}
	if decision.Denied {
		return fmt.Errorf("%w: %s", player.ErrAdmissionRejected, decision.Reason)
	}
	if err := actionContextError(ctx); err != nil {
		return err
	}
	if s.ShuttingDown() {
		return player.ErrClosed
	}
	if p.incarnation == (player.ID{}) {
		if _, err := rand.Read(p.incarnation[:]); err != nil {
			return err
		}
	}
	if p.java != nil && p.java.ver.Protocol == ProtocolVersion && p.java.state.Load() == StateLogin {
		// In 26.2 the initial Login and Configuration phases track an
		// identity while the connection waits to claim a Java Play slot.
		if err := s.checkPlayerCapacityOwned(p); err != nil {
			return err
		}
		s.countPlayerOwned(p)
	} else if err := s.reservePlayerSlotOwned(p); err != nil {
		return err
	}
	p.core = s
	s.playersMu.Lock()
	if s.players == nil {
		s.players = make(map[player.ID]*playerRecord)
	}
	s.players[p.ID()] = p
	s.playersMu.Unlock()
	return nil
}

func (s *Server) javaAdmissionCount(version int32) int {
	if version == ProtocolVersion {
		return int(s.occupiedSlots.Load())
	}
	return s.OnlineCount()
}

func (s *Server) checkPlayerCapacityOwned(p *playerRecord) error {
	count := s.OnlineCount()
	if p.java != nil {
		count = s.javaAdmissionCount(p.java.ver.Protocol)
	}
	if count >= s.MaxPlayers {
		uuid := p.profile().UUID
		if p.java == nil || !s.hasPlayerLimitException(&uuid) {
			return errPlayerCapacity
		}
	}
	return nil
}

func (s *Server) countPlayerOwned(p *playerRecord) {
	if !p.counted {
		p.counted = true
		s.online.Add(1)
	}
}

func (s *Server) reservePlayerSlotOwned(p *playerRecord) error {
	if p.hasSlot {
		return nil
	}
	if err := s.checkPlayerCapacityOwned(p); err != nil {
		return err
	}
	s.countPlayerOwned(p)
	p.hasSlot = true
	s.occupiedSlots.Add(1)
	if p.java != nil && p.java.acceptedSocket {
		s.pendingJava.Add(-1)
	}
	return nil
}

func (s *Server) releasePlayerSlotOwned(p *playerRecord) {
	if p.hasSlot {
		p.hasSlot = false
		s.occupiedSlots.Add(-1)
		if p.java != nil && p.java.acceptedSocket {
			s.pendingJava.Add(1)
		}
	}
	if p.counted {
		p.counted = false
		s.online.Add(-1)
	}
}

// Replacement is committed only after admission policy and resource preflight
// succeed. Names retain Java's case-sensitive policy; UUID conflicts also share
// the same namespace. Pending configuring logins have an identity reservation.
func (s *Server) replacePlayersOwned(p *playerRecord) {
	profile := p.profile()
	for _, previous := range s.activePlayersOwned() {
		other := previous.profile()
		if p.java != nil && previous != p && other == profile {
			previous.replacement = true
			if previous.java != nil {
				s.disconnectWithComponent(previous.java, translatable("multiplayer.disconnect.duplicate_login"))
			}
			s.retirePlayerOwned(previous, "Replaced by a new admission")
		}
	}
}

func (s *Server) commitPlayerAdmissionOwned(p *playerRecord) {
	if p.left || p.active.Load() {
		return
	}
	s.supersedePlayerSavesOwned(p)
	if !p.admitted && p.java != nil && s.usesOfflineUUIDAdmission(p.java.ver.Protocol) {
		s.rememberAdmittedAdminProfile(p.java)
	}
	p.admitted = true
	p.bodyWithdrawn = false
	p.active.Store(true)
	if p.avatar != nil {
		// activePlayersOwned orders recipients by name. Keep that order
		// for simultaneous overflows without sorting the whole Java roster
		// on each move. Admitted avatar names are immutable.
		i, _ := slices.BinarySearchFunc(s.avatarReceivers, p.profile().Name, func(a *playerRecord, name string) int {
			return strings.Compare(a.profile().Name, name)
		})
		s.avatarReceivers = slices.Insert(s.avatarReceivers, i, p)
	}
	if p.java != nil {
		p.java.lastPlayerAction = time.Now()
		s.statusPlayers = append(s.statusPlayers, p.java)
		s.statusRefreshAt = time.Time{}
		s.refreshQueryRosterOwned()
	}
	state := p.snapshot()
	p.published.Store(&state)
	s.playerRevision++
	p.admissionRevision = s.playerRevision
	s.publishPlayerUpdateOwned(player.Update{Revision: p.admissionRevision, Kind: player.Added, Player: state}, p)
	if s.bus != nil {
		s.bus.Publish(event.TopicPlayerJoined, event.PlayerJoined{Player: state})
		s.bus.Publish(event.TopicPlayerJoin, map[string]string{"name": state.Profile.Name})
	}
}

// supersedePlayerSavesOwned transfers remembered/native authority only after
// Java admission succeeds. Retired transports can remain tracked during kick
// grace or delayed cleanup, so the active-player index alone is insufficient.
// One owner-only flag per retained session avoids a persistent identity map;
// admission scans O(tracked sessions), retaining no additional sessions.
func (s *Server) supersedePlayerSavesOwned(p *playerRecord) {
	if p.java == nil {
		return
	}
	uuid := p.profile().UUID
	s.sessions.Range(func(_, value any) bool {
		previous := value.(*Session)
		if previous != p.java && previous.playerRecord.admitted && previous.playerRecord.profile().UUID == uuid {
			previous.persistenceSuperseded = true
			if previous.reconfiguration.Load() != nil {
				previous.closeQueue()
			}
		}
		return true
	})
}

func (s *Server) retirePlayerStateOwned(p *playerRecord, reason string) *player.Update {
	if p == nil || p.left {
		return nil
	}
	if p.java != nil {
		p.java.retiredAttributes = snapshotPlayerAttributes(p.java)
		p.java.retiredEffects = snapshotPlayerEffects(p.java)
		if entity, ok := s.entities.GetPtr(p.entityID.Load()); ok {
			p.java.retiredTicksFrozen = entity.TicksFrozen
		}
		p.java.cancelLivePreparationOwned()
	}
	p.left = true
	s.playersMu.Lock()
	delete(s.players, p.ID())
	s.playersMu.Unlock()
	s.releasePlayerSlotOwned(p)
	if p.avatar != nil {
		p.avatar.finish(player.ErrClosed)
	}
	update := s.deactivatePlayerPresenceOwned(p, reason)
	if id := p.entityID.Load(); id != 0 {
		s.entities.Remove(id)
	}
	return update
}

// deactivatePlayerPresenceOwned removes visibility. The lifecycle caller
// manages the transport, identity, and capacity reservation.
func (s *Server) deactivatePlayerPresenceOwned(p *playerRecord, reason string) *player.Update {
	if !p.active.Swap(false) {
		return nil
	}
	if p.avatar != nil {
		if i := slices.Index(s.avatarReceivers, p); i >= 0 {
			s.avatarReceivers = slices.Delete(s.avatarReceivers, i, i+1)
		}
	}
	state := p.snapshot()
	p.published.Store(nil)
	s.playerDirtyMu.Lock()
	if s.playerDirtyOne == p {
		s.playerDirtyOne = nil
	}
	delete(s.playerDirty, p)
	s.playerDirtyMu.Unlock()
	if p.java != nil {
		p.java.finishJavaCookieRequestOwned(JavaCookieResult{Err: net.ErrClosed})
		if index := slices.Index(s.statusPlayers, p.java); index >= 0 {
			s.statusPlayers = slices.Delete(s.statusPlayers, index, index+1)
			s.statusRefreshAt = time.Time{}
			s.refreshQueryRosterOwned()
		}
	}
	if s.bus != nil {
		s.bus.Publish(event.TopicPlayerLeft, event.PlayerLeft{Player: state, Reason: reason})
		s.bus.Publish(event.TopicPlayerLeave, map[string]string{"name": state.Profile.Name})
	}
	log.Printf("%s left the game", state.Profile.Name)
	s.withdrawPlayerBodyOwned(p)
	s.broadcastPlayerInfoRemove([][16]byte{p.profile().UUID})
	return &player.Update{Kind: player.Removed, Player: state, Reason: reason}
}

func (s *Server) retirePlayerOwned(p *playerRecord, reason string) {
	if update := s.retirePlayerStateOwned(p, reason); update != nil {
		s.publishPlayerUpdateOwned(*update, nil)
	}
}

// Finish the current fanout before retiring failed recipients. An iterative
// worklist preserves revision order even when removal overflows another stream.
func (s *Server) publishPlayerUpdateOwned(update player.Update, except *playerRecord) {
	if len(s.avatarReceivers) == 0 {
		if update.Revision == 0 {
			s.playerRevision++
		}
		return
	}
	type publication struct {
		update player.Update
		except *playerRecord
	}
	queue := []publication{{update, except}}
	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]
		if current.update.Revision == 0 {
			s.playerRevision++
			current.update.Revision = s.playerRevision
		}
		var failed []*playerRecord
		// Java sessions consume protocol packets. A movement still advances
		// the shared revision when nobody is listening to the typed feed.
		for _, p := range s.avatarReceivers {
			if p != current.except && !p.avatar.mailbox.tryPublish(current.update) {
				failed = append(failed, p)
			}
		}
		for _, p := range failed {
			if removed := s.retirePlayerStateOwned(p, "Replication stream closed"); removed != nil {
				queue = append(queue, publication{update: *removed})
			}
		}
	}
}

func (s *Server) publishPlayerMovedOwned(p *playerRecord) {
	s.markPlayerDirty(p)
}

func (s *Server) correctPlayerOwned(p *playerRecord, pose player.Pose) {
	if p.java != nil {
		_ = s.sendSyncPos(p.java, pose.X, pose.Y, pose.Z)
		return
	}
	if !p.active.Load() || p.avatar == nil {
		return
	}
	s.playerRevision++
	state := p.snapshot()
	state.Pose = pose
	if !p.avatar.mailbox.tryPublish(player.Update{Revision: s.playerRevision, Kind: player.Correction, Player: state}) {
		s.retirePlayerOwned(p, "Replication stream closed")
	}
}

func (s *Server) retireAvatarsOwned(reason string) {
	for _, p := range s.activePlayersOwned() {
		if p.avatar != nil {
			s.retirePlayerOwned(p, reason)
		}
	}
}

func closedPlayerError(err error) error {
	if err == nil || err == net.ErrClosed {
		return player.ErrClosed
	}
	return err
}
