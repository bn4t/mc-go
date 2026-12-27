package server

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"mc-go/api/player"
)

// A removal caused by one overflowing observer is itself a reliable update.
// It can overflow a new admission's initial snapshot. That terminal admission
// must never announce a Java tab row after its removal has already gone out.
func TestPlayerReplicationAdmissionOverflowCascadeHasNoGhost(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	core := attachmentCore{frontendCore: frontendCore{s: s}, attachment: &frontendAttachment{ctx: ctx}}
	admit := func(name string, messages int) (player.Connection, error) {
		return core.Admit(ctx, player.Profile{Name: name, UUID: offlineUUID(name)}, player.Options{Limits: player.Limits{Messages: messages}})
	}
	healthy, err := admit("CascadeHealthy", 64)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = healthy.Close() })
	if first := nextAvatarUpdate(t, healthy, player.Snapshot); len(first.Players) != 1 {
		t.Fatalf("initial healthy players=%d", len(first.Players))
	}
	slow, err := admit("CascadeSlow", 1)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = slow.Close() })
	if added := nextAvatarUpdate(t, healthy, player.Added); added.Player.ID != slow.ID() {
		t.Fatal("missing old slow avatar")
	}
	// A genuine network Session is used only as a packet sink in this test;
	// neutral admissions allocate no Java transport or fake player Session.
	java, _ := outboundPipe(t, s, false)
	s.sessions.Store(java.id, java)
	t.Cleanup(func() { s.sessions.Delete(java.id) })
	connection, err := admit("CascadeNew", 1)
	if connection != nil || !errors.Is(err, player.ErrOverflow) {
		t.Fatalf("overflowed admission=%v,%v", connection, err)
	}
	var updates []player.Update
	for range 3 {
		readCtx, readCancel := context.WithTimeout(context.Background(), time.Second)
		update, readErr := healthy.Next(readCtx)
		readCancel()
		if readErr != nil {
			t.Fatal(readErr)
		}
		updates = append(updates, update)
	}
	if updates[0].Kind != player.Added || updates[0].Player.Profile.Name != "CascadeNew" || updates[1].Kind != player.Removed || updates[1].Player.ID != slow.ID() || updates[2].Kind != player.Removed || updates[2].Player.ID != updates[0].Player.ID {
		t.Fatalf("cascade ordering=%+v", updates)
	}
	if updates[0].Revision >= updates[1].Revision || updates[1].Revision >= updates[2].Revision {
		t.Fatal("cascade revisions rewound")
	}
	if _, err := slow.Next(context.Background()); !errors.Is(err, player.ErrOverflow) {
		t.Fatalf("slow terminal=%v", err)
	}
	s.simulationAction(func() {
		if len(s.avatarReceivers) != 1 || s.avatarReceivers[0] != s.findPlayerByIDOwned(healthy.ID()) {
			t.Errorf("after overflow expected just the healthy avatar, got %d recipients", len(s.avatarReceivers))
		}
		if s.OnlineCount() != 1 || len(s.activePlayersOwned()) != 1 || s.findPlayerByNameOwned("CascadeNew") != nil || s.findPlayerByNameOwned("CascadeSlow") != nil {
			t.Errorf("cascade left ghost actors/count: online=%d", s.OnlineCount())
		}
	})
	if healthy.(*avatarConnection).mailbox.Err() != nil {
		t.Fatal("healthy observer was retired")
	}
	for len(java.sendCh) > 0 {
		packet := <-java.sendCh
		if packet.id == java.ids().PlayPlayerInfoUpd && bytes.Contains(packet.data, []byte("CascadeNew")) {
			t.Fatal("retired admission announced a ghost Java tab row")
		}
		java.retireOutbound(packet)
	}
	s.simulationAction(func() {
		record := s.findPlayerByIDOwned(healthy.ID())
		if record == nil {
			t.Fatal("healthy recipient missing")
		}
		s.retirePlayerOwned(record, "test complete")
		if len(s.avatarReceivers) != 0 {
			t.Fatal("retired recipient retained")
		}
		before := s.playerRevision
		s.publishPlayerUpdateOwned(player.Update{Kind: player.Removed}, nil)
		if s.playerRevision != before+1 {
			t.Fatal("no-listener update lost its revision")
		}
	})
}

func TestAvatarReceiverOrder(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	ctx := t.Context()
	core := attachmentCore{frontendCore: frontendCore{s: s}, attachment: &frontendAttachment{ctx: ctx}}
	for _, name := range []string{"FeedZulu", "FeedAble", "FeedMid"} {
		c, err := core.Admit(ctx, player.Profile{Name: name, UUID: offlineUUID(name)}, player.Options{Limits: player.Limits{Messages: 16}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.Close() })
	}
	s.simulationAction(func() {
		check := func(want ...string) {
			t.Helper()
			if len(s.avatarReceivers) != len(want) {
				t.Fatalf("receivers=%d, want %v", len(s.avatarReceivers), want)
			}
			for i, p := range s.avatarReceivers {
				if got := p.profile().Name; got != want[i] {
					t.Fatalf("receiver %d got %s, want %s", i, got, want[i])
				}
			}
		}
		check("FeedAble", "FeedMid", "FeedZulu")
		s.retirePlayerOwned(s.avatarReceivers[1], "retire middle")
		check("FeedAble", "FeedZulu")
	})
}

// A Java-only world still publishes revisions for future snapshots.
func BenchmarkJavaOnlyPlayerFeed(b *testing.B) {
	s := &Server{players: make(map[player.ID]*playerRecord)}
	for i := range 1000 {
		p := &playerRecord{incarnation: player.ID{byte(i), byte(i >> 8), 1}}
		p.name = string(rune(0x41 + i))
		p.active.Store(true)
		s.players[p.ID()] = p
	}
	b.ReportAllocs()
	for b.Loop() {
		s.publishPlayerUpdateOwned(player.Update{Kind: player.Moved}, nil)
	}
}
