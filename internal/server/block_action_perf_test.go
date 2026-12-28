package server

import (
	"fmt"
	"math"
	"testing"

	"mc-go/api/player"
	"mc-go/internal/event"
	"mc-go/internal/world"
)

func TestSpatialPlacementAndSoundParity(t *testing.T) {
	s := New("unused")
	t.Cleanup(func() {
		for _, d := range s.dims {
			d.w.Stop()
		}
	})
	const n = 64
	s.MaxPlayers = n + 4
	sessions := make([]*Session, n)
	s.simulationAction(func() {
		for i := range n {
			name := fmt.Sprintf("Sp%03d", i)
			q := &Session{id: s.nextID.Add(1), server: s, ver: LatestVersion(), done: make(chan struct{})}
			q.java, q.core = q, s
			q.initOutbound()
			q.setIdentity(name, offlineUUID(name))
			q.dim.Store(s.dims[dimOverworld])
			q.state.Store(StatePlay)
			s.track(q)
			if err := s.reservePlayerOwned(t.Context(), &q.playerRecord); err != nil {
				t.Fatal(err)
			}
			// Spread players across multiple 64x64 cells.
			q.setPos(float64(i*20)+0.5, -60, float64((i%5)*20)+0.5, 0, 0, true)
			e := s.entities.Spawn(&Entity{Type: EntityTypePlayer, UUID: q.getUUID(), Dim: dimOverworld, javaPlayer: q})
			q.setEntityID(e.ID)
			s.commitPlayerAdmissionOwned(&q.playerRecord)
			q.spawned.Store(true)
			sessions[i] = q
		}
	})
	d := s.dims[dimOverworld]
	// Direct placement collision on player 20's position must be blocked.
	target := world.Pos{X: 20 * 20, Y: -60, Z: 0}
	if s.placeUnobstructed(d, world.Stone, target) {
		t.Fatal("failed to detect player obstructing placement")
	}
	// Placement 2 blocks away from every player must be unobstructed.
	clearPos := world.Pos{X: 20*20 + 2, Y: -60, Z: 0}
	if !s.placeUnobstructed(d, world.Stone, clearPos) {
		t.Fatal("false obstruction on clear cell")
	}
	// Large-scale player (scale 16 -> half-width 4.8) obstructing a block 4 blocks away.
	sessions[20].collisionScale = 16
	if s.placeUnobstructed(d, world.Stone, world.Pos{X: 20*20 + 4, Y: -60, Z: 0}) {
		t.Fatal("failed to detect scale-16 player obstructing placement")
	}
	sessions[20].collisionScale = 1

	// Neutral avatar in s.avatarReceivers must also block placement when len(players) > 16.
	avatar := &playerRecord{core: s, incarnation: player.ID{1, 2, 3}}
	avatar.active.Store(true)
	avatar.dim.Store(d)
	avatar.setPosition(sessions[20].position())
	avatar.px = float64(clearPos.X) + 0.5
	avatar.pz = float64(clearPos.Z) + 0.5
	s.avatarReceivers = append(s.avatarReceivers, avatar)
	if s.placeUnobstructed(d, world.Stone, clearPos) {
		t.Fatal("failed to detect neutral avatar obstructing placement")
	}
	s.avatarReceivers = nil

	// Positioned sound with vol=1.0 (radius 16): only sessions within strict 3D radius 16 receive it.
	drainAll := func() []int {
		var got []int
		for i, q := range sessions {
			count := 0
			for len(q.sendCh) > 0 {
				pkt := <-q.sendCh
				if pkt.id == q.ids().PlaySound {
					count++
				}
				q.retireOutbound(pkt)
			}
			if count > 0 {
				got = append(got, i)
			}
		}
		return got
	}
	drainAll()
	// Place player 1 right inside radius 16 of player 0, and player 2 right at/outside radius 16.
	sessions[0].setPos(100.5, -60, 100.5, 0, 0, true)
	sessions[1].setPos(116.0, -60, 100.5, 0, 0, true)  // dist 15.5 < 16
	sessions[2].setPos(116.5, -60, 100.5, 0, 0, true)  // dist 16.0 (excluded by >= r2)
	sessions[3].setPos(100.5, -60, 116.49, 0, 0, true) // dist 15.99 < 16
	s.playSoundSrc(dimOverworld, 100.5, -60, 100.5, 1, 4, 1.0, 1.0, sessions[0])
	heard := drainAll()
	if len(heard) != 2 || heard[0] != 1 || heard[1] != 3 {
		t.Fatalf("local sound recipients = %v, want [1 3]", heard)
	}
	// Huge volume (> 32 -> r > 512) falls back to full scan and reaches distant players.
	s.playSoundSrc(dimOverworld, 100.5, -60, 100.5, 1, 4, 100.0, 1.0, sessions[0])
	heardFar := drainAll()
	if len(heardFar) != n-1 {
		t.Fatalf("global sound recipients = %d, want %d", len(heardFar), n-1)
	}

	// Direct-session block write publishes exact actor name and position on the event bus.
	bus := event.New()
	s.bus = bus
	ch, unsub := bus.Subscribe(event.TopicBlockChange, 8)
	defer unsub()
	s.simulationAction(func() {
		s.setBlockAndBroadcastBySession(sessions[1], world.Pos{X: 118, Y: -60, Z: 100}, world.Stone)
	})
	var gotChange BlockChange
	select {
	case ev := <-ch:
		gotChange = ev.Data.(BlockChange)
	default:
		t.Fatal("missing block change event")
	}
	if gotChange.Player != sessions[1].getName() || gotChange.PX != 116.0 || gotChange.PZ != 100.5 || gotChange.Block != world.Stone {
		t.Fatalf("unexpected block change event: %+v", gotChange)
	}

	// Untracked test sessions admitted into s.players (without s.track) must still obstruct placement.
	s2 := New("unused")
	t.Cleanup(func() {
		for _, d := range s2.dims {
			d.w.Stop()
		}
	})
	s2.MaxPlayers = 32
	d2 := s2.dims[dimOverworld]
	s2.simulationAction(func() {
		for i := range 20 {
			name := fmt.Sprintf("Untr%02d", i)
			q := &Session{id: s2.nextID.Add(1), server: s2, ver: LatestVersion(), done: make(chan struct{})}
			q.java, q.core = q, s2
			q.setIdentity(name, offlineUUID(name))
			q.dim.Store(d2)
			q.state.Store(StatePlay)
			q.spawned.Store(true)
			q.setPos(float64(i*4)+0.5, -60, 0.5, 0, 0, true)
			if err := s2.reservePlayerOwned(t.Context(), &q.playerRecord); err != nil {
				t.Fatal(err)
			}
			s2.commitPlayerAdmissionOwned(&q.playerRecord)
		}
	})
	if s2.placeUnobstructed(d2, world.Stone, world.Pos{X: 12, Y: -60, Z: 0}) {
		t.Fatal("failed to detect untracked session obstructing placement")
	}
	if !s2.placeUnobstructed(d2, world.Stone, world.Pos{X: 14, Y: -60, Z: 0}) {
		t.Fatal("false obstruction for untracked sessions on clear cell")
	}
}

func TestColumnTopParity(t *testing.T) {
	refColumnTop := func(d *dimension, x, z int) int32 {
		if d.height <= 0 {
			return int32(d.minY - 1)
		}
		buf := make([]world.Block, d.height)
		d.w.FillBox(
			world.Pos{X: x, Y: d.minY, Z: z},
			world.Pos{X: x, Y: d.minY + d.height - 1, Z: z},
			buf,
		)
		for y := len(buf) - 1; y >= 0; y-- {
			if blocksSky(buf[y]) {
				return int32(d.minY + y)
			}
		}
		return int32(d.minY - 1)
	}

	s := New("unused")
	t.Cleanup(func() {
		for _, d := range s.dims {
			d.w.Stop()
		}
	})
	d := s.dims[dimOverworld]
	check := func(dim *dimension, x, z int, label string) {
		t.Helper()
		got := columnTop(dim, x, z)
		want := refColumnTop(dim, x, z)
		if got != want {
			t.Fatalf("%s (%d,%d): columnTop=%d want %d", label, x, z, got, want)
		}
	}

	// Default flat column (-61 grass top).
	check(d, 5, -7, "flat")
	// Transparent block above ground (glass) must not raise columnTop.
	d.w.SetBlock(world.Pos{X: 5, Y: 40, Z: -7}, world.BlockStateMust("glass"))
	check(d, 5, -7, "glass above flat")
	// Opaque block raises top; removing it drops back.
	d.w.SetBlock(world.Pos{X: 5, Y: 25, Z: -7}, world.Stone)
	check(d, 5, -7, "stone at 25")
	d.w.SetBlock(world.Pos{X: 5, Y: 25, Z: -7}, world.Air)
	check(d, 5, -7, "stone removed")
	// Empty column (void).
	emptyW := world.NewGen(nil, 2, func(world.Pos) world.Block { return world.Air })
	t.Cleanup(emptyW.Stop)
	emptyDim := &dimension{name: "empty", w: emptyW, minY: -64, height: 384}
	check(emptyDim, 0, 0, "empty column")
	// Tall dimension (> 512 stack buffer) exercises heap fallback cleanly.
	tallDim := &dimension{name: "tall", w: emptyW, minY: -64, height: 600}
	emptyW.SetBlock(world.Pos{X: 3, Y: 520, Z: 4}, world.Stone)
	check(tallDim, 3, 4, "tall dimension stone at 520")
	// Zero-height guard.
	zeroDim := &dimension{name: "zero", w: emptyW, minY: -64, height: 0}
	check(zeroDim, 0, 0, "zero height")
}

func BenchmarkBlockPlacement1000Players(b *testing.B) {
	const n = 1000
	s := New("unused")
	s.dims[dimOverworld].skylight = false
	b.Cleanup(func() {
		for _, d := range s.dims {
			d.w.Stop()
		}
	})
	s.MaxPlayers = n
	width := int(math.Ceil(math.Sqrt(float64(n))))
	players := make([]*Session, n)
	s.simulationAction(func() {
		for i := range n {
			name := fmt.Sprintf("Place%04d", i)
			q := &Session{id: s.nextID.Add(1), server: s, ver: LatestVersion(), done: make(chan struct{})}
			q.java, q.core = q, s
			q.initOutbound()
			q.setIdentity(name, offlineUUID(name))
			q.dim.Store(s.dims[dimOverworld])
			q.state.Store(StatePlay)
			s.track(q)
			if err := s.reservePlayerOwned(b.Context(), &q.playerRecord); err != nil {
				b.Fatal(err)
			}
			x, z := 8.5+float64(i%width*16), 8.5+float64(i/width*16)
			q.setPos(x, -60, z, 0, 0, true)
			e := s.entities.Spawn(&Entity{Type: EntityTypePlayer, UUID: q.getUUID(), Dim: dimOverworld, X: x, Y: -60, Z: z, javaPlayer: q})
			q.setEntityID(e.ID)
			s.commitPlayerAdmissionOwned(&q.playerRecord)
			q.spawned.Store(true)
			players[i] = q
		}
	})
	d := s.dims[dimOverworld]
	// Warm each player's column section counts once, matching post-join gameplay.
	for _, q := range players {
		x, _, z, _, _, _ := q.Pos()
		pos := world.Pos{X: int(math.Floor(x)) + 2, Y: -60, Z: int(math.Floor(z))}
		s.setBlockAndBroadcastBySession(q, pos, world.Stone)
		s.setBlockAndBroadcastBySession(q, pos, world.Air)
	}
	b.ReportAllocs()
	b.ResetTimer()
	i := 0
	for b.Loop() {
		q := players[i%n]
		x, _, z, _, _, _ := q.Pos()
		pos := world.Pos{X: int(math.Floor(x)) + 2, Y: -60, Z: int(math.Floor(z))}
		blk := world.Stone
		if (i/n)%2 == 1 {
			blk = world.Air
		}
		if blk == world.Stone && !s.placeUnobstructed(d, blk, pos) {
			b.Fatal("unexpected obstruction")
		}
		s.setBlockAndBroadcastBySession(q, pos, blk)
		s.emitGameEvent(d, "block_place", float64(pos.X)+0.5, float64(pos.Y)+0.5, float64(pos.Z)+0.5, q, "stone")
		s.playSoundSrc(d.name, float64(pos.X)+0.5, float64(pos.Y)+0.5, float64(pos.Z)+0.5, 1, 4, 1.0, 0.8, q)
		for len(q.sendCh) > 0 {
			q.retireOutbound(<-q.sendCh)
		}
		i++
	}
}
