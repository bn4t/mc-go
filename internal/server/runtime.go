package server

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sort"
	"sync"
	"time"

	"mc-go/api/frontend"
)

// Start initializes one authoritative runtime. It is idempotent while running;
// after Stop the server cannot restart because its world workers are retired.
// Configure the server before the first call.
func (s *Server) Start() error {
	s.runtimeMu.Lock()
	defer s.runtimeMu.Unlock()
	if s.ShuttingDown() {
		return net.ErrClosed
	}
	if s.runtimeStarted {
		return nil
	}
	if err := s.LoadWorld(); err != nil {
		return err
	}
	if s.WorldDir != "" {
		var err error
		s.simulationAction(func() {
			err = s.initializeRandomSequencesOwned()
			if err == nil {
				s.parkNativeRootsOwned()
			}
		})
		if err != nil {
			return err
		}
	}
	s.loadServerIcon()
	stopRcon, err := s.startRcon()
	if err != nil {
		return err
	}
	stopQuery, err := s.startQuery()
	if err != nil {
		stopRcon()
		return err
	}
	s.statusFavicon = s.loadStatusFavicon()
	if s.StartFrozen {
		s.SetFrozen(true)
	}
	s.simulationAction(s.refreshDefaultSpawnOwned)
	s.simulation.workers.start()
	stopTicks := s.startRuntimeTicks()
	stopTime := s.startRuntimeTimeSync()
	// World shard workers are already live. Their optional standalone tick
	// loops must not run here: GameTick is the server's sole game clock.
	s.runtimeStop = func() {
		stopRcon()
		stopQuery()
		stopTime()
		stopTicks()
	}
	s.runtimeStarted = true
	return nil
}

// Stop shuts down all attachments and runtime resources. It is terminal and
// idempotent. Use listener.Close to stop one frontend while retaining the world.
// Gameplay hooks and command callbacks must request Stop asynchronously because
// it joins the simulation action they are running inside.
func (s *Server) Stop() { s.Shutdown("Server closed") }

// Attach serves a protocol-neutral frontend against this runtime. The frontend
// receives a restricted core boundary rather than the concrete server. Callers
// retain ownership of ln and should close it when Attach returns.
func (s *Server) Attach(fe frontend.Frontend, ln net.Listener) error {
	if fe == nil {
		return errors.New("nil frontend")
	}
	return s.attach(ln, func(ctx context.Context) error {
		ctx, cancel := context.WithCancel(ctx)
		attachment := &frontendAttachment{ctx: ctx, label: fmt.Sprintf("%T", fe)}
		defer func() {
			cancel()
			s.closeAttachmentPlayers(attachment)
		}()
		return serveFrontend(ctx, attachmentCore{frontendCore: frontendCore{s}, attachment: attachment}, ln, fe)
	})
}

func (s *Server) attach(ln net.Listener, serve func(context.Context) error) error {
	if ln == nil {
		return errors.New("nil listener")
	}
	if err := s.Start(); err != nil {
		return err
	}
	s.runtimeMu.Lock()
	if s.ShuttingDown() {
		s.runtimeMu.Unlock()
		return net.ErrClosed
	}
	s.listenersMu.Lock()
	if _, exists := s.listeners[ln]; exists {
		s.listenersMu.Unlock()
		s.runtimeMu.Unlock()
		return errors.New("listener already attached")
	}
	if s.listeners == nil {
		s.listeners = make(map[net.Listener]struct{})
	}
	s.listeners[ln] = struct{}{}
	s.listenersMu.Unlock()
	ctx, cancel := context.WithCancel(s.runtimeCtx)
	s.runtimeMu.Unlock()
	defer cancel()
	defer s.removeListener(ln)
	return serve(ctx)
}

func (s *Server) startRuntimeTimeSync() func() {
	stop, done := make(chan struct{}), make(chan struct{})
	every := s.TimeSyncEvery
	legacyOnly := every == 0
	if every == 0 {
		every = time.Second
	}
	go func() {
		defer close(done)
		if every < 0 {
			return
		}
		ticker := time.NewTicker(every)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				s.simulationAction(func() {
					if legacyOnly {
						s.sendPeriodicAgeToProfile(false)
					} else {
						s.broadcastUpdateTime()
					}
				})
			}
		}
	}()
	var once sync.Once
	return func() { once.Do(func() { close(stop) }); <-done }
}

type frontendCore struct{ s *Server }

func (c frontendCore) Snapshot(ctx context.Context) (snapshot frontend.Snapshot, err error) {
	if err = actionContextError(ctx); err != nil {
		return
	}
	if c.s.ShuttingDown() {
		return snapshot, net.ErrClosed
	}
	c.s.simulationAction(func() {
		if err = actionContextError(ctx); err != nil {
			return
		}
		if c.s.ShuttingDown() {
			err = net.ErrClosed
			return
		}
		c.s.flushPlayerUpdatesOwned()
		snapshot = frontend.Snapshot{MOTD: c.s.MOTD, MaxPlayers: c.s.MaxPlayers,
			Tick: c.s.TickCount(), Frozen: c.s.clock.isFrozen()}
		for _, p := range c.s.activePlayersOwned() {
			state := p.snapshot()
			latency := time.Duration(0)
			if p.java != nil {
				latency = p.java.latency()
			}
			snapshot.Players = append(snapshot.Players, frontend.Player{Name: state.Profile.Name,
				X: state.Pose.X, Y: state.Pose.Y, Z: state.Pose.Z, Yaw: state.Pose.Yaw, Pitch: state.Pose.Pitch,
				OnGround: state.Pose.OnGround, Latency: latency, Gamemode: state.Gamemode})
		}
	})
	sort.Slice(snapshot.Players, func(i, j int) bool { return snapshot.Players[i].Name < snapshot.Players[j].Name })
	return
}

func (c frontendCore) Execute(ctx context.Context, action frontend.Action) (result frontend.Result, err error) {
	if err = actionContextError(ctx); err != nil {
		return
	}
	c.s.simulationAction(func() {
		if err = actionContextError(ctx); err != nil {
			return
		}
		if c.s.ShuttingDown() {
			err = net.ErrClosed
			return
		}
		switch action.Kind {
		case frontend.Command:
			result = frontend.Result{Applied: true, Output: c.s.rconRunOwned(action.Command)}
		case frontend.Teleport:
			m := action.Movement
			if badFloat(m.X) || badFloat(m.Y) || badFloat(m.Z) {
				err = errors.New("invalid teleport coordinates")
				return
			}
			result.Applied = c.s.teleportPlayerOwned(action.Player, m.X, m.Y, m.Z)
		case frontend.Kick:
			result.Applied = c.s.kickPlayerOwned(action.Player, action.Reason)
		case frontend.Move:
			p := c.s.findPlayerByNameOwned(action.Player)
			if p == nil {
				return
			}
			result.Applied = c.s.applyPlayerRecordMoveContextOwned(ctx, p, action.Movement)
			if !result.Applied {
				err = actionContextError(ctx)
			}
		default:
			err = frontend.ErrUnsupportedAction
		}
	})
	return
}
