package plugin

import (
	"context"
	"errors"
	"sort"
	"sync"
	"sync/atomic"

	"mc-go/api/player"
)

var ErrHooksClosed = errors.New("plugin: hooks closed")

// Position is a protocol-neutral player pose.
type Position struct {
	X, Y, Z    float64
	Yaw, Pitch float32
	OnGround   bool
}

// Move is an uncommitted client movement. Handlers may edit To; the host
// preserves Player and From and validates the resulting destination again.
type Move struct {
	ID       player.ID
	Player   string
	From, To Position
}

// MoveHandler runs synchronously on the authoritative action owner. Return
// false to cancel the action and stop further handlers. Do not retain proposal
// pointers or block on other server actions; use the plugin API's queued
// enforcement requests for mutations. Cancellation during a callback rejects
// that action; canceling an idle subscription removes it from future actions.
type MoveHandler func(context.Context, *Move) bool

// hookLifetime checks the caller and owner directly. The linked context
// delivers cancellation to active handlers and removes expired entries.
type hookLifetime struct {
	ctx          context.Context
	subscription context.Context
	owner        *Hooks
}

func (l hookLifetime) err() error {
	if err := l.ctx.Err(); err != nil {
		return err
	}
	if l.subscription != nil {
		if err := l.subscription.Err(); err != nil {
			return err
		}
	}
	for scope := l.owner; scope != nil && scope.root != nil; scope = scope.root {
		if err := scope.scope.Err(); err != nil {
			return err
		}
	}
	return nil
}

func (l hookLifetime) linkScope(scope context.Context) (hookLifetime, func()) {
	if l.subscription == nil {
		l.subscription = l.ctx
	}
	ctx, cancel := context.WithCancel(l.ctx)
	stop := context.AfterFunc(scope, cancel)
	l.ctx = ctx
	return l, func() { stop(); cancel() }
}

// invoke admits the actual handler only while its subscription is
// active. Scope cancellation after admission still rejects its decision.
func (l hookLifetime) invoke(action context.Context, plugin, phase string, fn func(context.Context)) error {
	if err := action.Err(); err != nil {
		return err
	}
	if l.err() != nil {
		return nil
	}
	ctx, cancel := context.WithCancel(action)
	stop := context.AfterFunc(l.ctx, cancel)
	defer cancel()
	defer stop()
	return callPlugin(plugin, phase, func() error {
		if err := action.Err(); err != nil {
			return err
		}
		if l.err() != nil {
			return nil
		}
		fn(ctx)
		if err := ctx.Err(); err != nil {
			return err
		}
		return l.err()
	})
}

type moveHook struct {
	id       uint64
	priority int
	lifetime hookLifetime
	fn       MoveHandler
	plugin   string
}

// Hooks separates lossless before-commit decisions from the lossy event bus.
// Lower priorities run first; ties run in registration order. A panic cancels
// the action. Close rejects future dispatch and waits for in-flight handlers.
type Hooks struct {
	root        *Hooks
	scope       context.Context
	scopeCancel context.CancelFunc
	plugin      string
	mu          sync.Mutex
	next        uint64
	moves       []moveHook
	moveCount   atomic.Int32
	admissions  []admissionHook
	blockEdits  []blockEditHook
	closed      bool
	closedFlag  atomic.Bool
	running     sync.WaitGroup
}

func NewHooks() *Hooks { return &Hooks{} }

func (h *Hooks) withContext(ctx context.Context) *Hooks {
	scoped, cancel := context.WithCancel(ctx)
	return &Hooks{root: h, scope: scoped, scopeCancel: cancel}
}

// OnMove subscribes until unsubscribe, context cancellation, or Close.
func (h *Hooks) OnMove(ctx context.Context, priority int, fn MoveHandler) func() {
	return h.onMove(hookLifetime{ctx: ctx, owner: h}, priority, fn, h.plugin)
}

func (h *Hooks) onMove(lifetime hookLifetime, priority int, fn MoveHandler, owner string) func() {
	if h.root != nil {
		if lifetime.err() != nil || fn == nil {
			return func() {}
		}
		linked, unlink := lifetime.linkScope(h.scope)
		unsubscribe := h.root.onMove(linked, priority, fn, owner)
		return func() { unlink(); unsubscribe() }
	}
	h.mu.Lock()
	if h.closed || lifetime.err() != nil || fn == nil {
		h.mu.Unlock()
		return func() {}
	}
	h.next++
	id := h.next
	h.moves = append(h.moves, moveHook{id: id, priority: priority, lifetime: lifetime, fn: fn, plugin: owner})
	sort.SliceStable(h.moves, func(i, j int) bool { return h.moves[i].priority < h.moves[j].priority })
	h.moveCount.Store(int32(len(h.moves)))
	h.mu.Unlock()
	remove := func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		for i, entry := range h.moves {
			if entry.id == id {
				h.moves = append(h.moves[:i], h.moves[i+1:]...)
				h.moveCount.Store(int32(len(h.moves)))
				break
			}
		}
	}
	stop := context.AfterFunc(lifetime.ctx, remove)
	return func() { stop(); remove() }
}

// HasMoveHooks reports whether any movement hooks are registered or the
// hook set is closed (requiring BeforeMoveE to report ErrHooksClosed).
func (h *Hooks) HasMoveHooks() bool {
	if h.root != nil {
		return h.scope.Err() != nil || h.root.HasMoveHooks()
	}
	return h.moveCount.Load() > 0 || h.closedFlag.Load()
}

// BeforeMove is called by the host before committing canonical movement.
// Dispatch captures the active subscriptions; changes affect the next action.
func (h *Hooks) BeforeMove(ctx context.Context, proposal Move) (result Move, accepted bool) {
	result, accepted, _ = h.BeforeMoveE(ctx, proposal)
	return
}

// BeforeMoveE additionally identifies cancellation and contained callback panics.
// A false result with no error is an intentional policy veto.
func (h *Hooks) BeforeMoveE(ctx context.Context, proposal Move) (Move, bool, error) {
	if h.root != nil {
		if err := h.scope.Err(); err != nil {
			return proposal, false, err
		}
		return h.root.BeforeMoveE(ctx, proposal)
	}
	if h.moveCount.Load() == 0 && !h.closedFlag.Load() {
		if err := ctx.Err(); err != nil {
			return proposal, false, err
		}
		return proposal, true, nil
	}
	return h.beforeMoveSlow(ctx, proposal)
}

func (h *Hooks) beforeMoveSlow(ctx context.Context, proposal Move) (result Move, accepted bool, err error) {
	h.mu.Lock()
	closed := h.closed
	if closed || ctx.Err() != nil {
		h.mu.Unlock()
		if closed {
			return proposal, false, ErrHooksClosed
		}
		return proposal, false, ctx.Err()
	}
	callbacks := append([]moveHook(nil), h.moves...)
	h.running.Add(1)
	h.mu.Unlock()
	defer h.running.Done()
	result, accepted = proposal, true
	for _, callback := range callbacks {
		ok := true
		if err = callback.lifetime.invoke(ctx, callback.plugin, "movement hook", func(action context.Context) {
			ok = callback.fn(action, &result)
		}); err != nil {
			return proposal, false, err
		}
		if !ok {
			return proposal, false, nil
		}
		result.ID, result.Player, result.From = proposal.ID, proposal.Player, proposal.From
	}
	if err = ctx.Err(); err != nil {
		return proposal, false, err
	}
	return result, true, nil
}

// Close must be called outside a handler, after the host stops accepting actions.
func (h *Hooks) Close() {
	if h.root != nil {
		h.scopeCancel()
		return
	}
	h.mu.Lock()
	h.closed = true
	h.closedFlag.Store(true)
	h.moves = nil
	h.moveCount.Store(0)
	h.admissions = nil
	h.blockEdits = nil
	h.mu.Unlock()
	h.running.Wait()
}
