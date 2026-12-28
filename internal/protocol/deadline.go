package protocol

import (
	"crypto/cipher"
	"io"
	"time"
)

const (
	// minAmortizedWriteTimeout is the minimum write timeout eligible for
	// SetWriteDeadline amortization. Shorter timeouts always arm an exact
	// deadline on every write so tight timeouts never drift.
	minAmortizedWriteTimeout = 500 * time.Millisecond

	// maxWriteDeadlineRefreshInterval caps the time between SetWriteDeadline
	// refreshes regardless of how large the configured timeout is.
	maxWriteDeadlineRefreshInterval = 500 * time.Millisecond
)

// WriteDeadlineSetter matches net.Conn.SetWriteDeadline.
type WriteDeadlineSetter interface {
	SetWriteDeadline(time.Time) error
}

// WriteDeadlineCache amortizes SetWriteDeadline calls for long write timeouts
// while preserving immediate exact deadlines for:
//   - the first write when no deadline is armed,
//   - short timeouts (< 500ms),
//   - tightened or widened timeouts where the armed deadline no longer matches,
//   - explicit clears (timeout <= 0 or Clear),
//   - refreshes once min(timeout/4, 500ms) has elapsed or <= half the timeout remains.
//
// Callers must serialize access to a WriteDeadlineCache (for example under
// Writer.mu or a connection write mutex).
type WriteDeadlineCache struct {
	target      WriteDeadlineSetter
	lastSet     time.Time
	armed       time.Time
	lastTimeout time.Duration
	now         func() time.Time // nil uses time.Now; overridable in tests
}

// NewWriteDeadlineCache returns a cache bound to target.
func NewWriteDeadlineCache(target WriteDeadlineSetter) WriteDeadlineCache {
	return WriteDeadlineCache{target: target}
}

// SetTarget replaces the deadline target and invalidates any cached deadline.
func (c *WriteDeadlineCache) SetTarget(target WriteDeadlineSetter) {
	c.target = target
	c.lastSet = time.Time{}
	c.armed = time.Time{}
	c.lastTimeout = 0
}

// Invalidate clears the cached deadline without calling SetWriteDeadline,
// forcing the next Refresh to re-arm the underlying connection.
func (c *WriteDeadlineCache) Invalidate() {
	c.lastSet = time.Time{}
	c.armed = time.Time{}
	c.lastTimeout = 0
}

// Clear immediately removes any write deadline on the target and resets the cache.
func (c *WriteDeadlineCache) Clear() error {
	c.lastSet = time.Time{}
	c.armed = time.Time{}
	c.lastTimeout = 0
	if c.target == nil {
		return nil
	}
	return c.target.SetWriteDeadline(time.Time{})
}

func (c *WriteDeadlineCache) currentTime() time.Time {
	if c.now != nil {
		return c.now()
	}
	return time.Now()
}

// Refresh ensures an active write deadline covering up to timeout from now and
// returns the timestamp at which the check occurred.
//
// A non-positive timeout clears any active write deadline immediately.
func (c *WriteDeadlineCache) Refresh(timeout time.Duration) (time.Time, error) {
	now := c.currentTime()
	if c.target == nil {
		return now, nil
	}
	if timeout <= 0 {
		err := c.target.SetWriteDeadline(time.Time{})
		c.lastSet = time.Time{}
		c.armed = time.Time{}
		c.lastTimeout = 0
		return now, err
	}
	deadline := now.Add(timeout)
	if timeout >= minAmortizedWriteTimeout && !c.armed.IsZero() && timeout == c.lastTimeout {
		refreshEvery := timeout / 4
		if refreshEvery > maxWriteDeadlineRefreshInterval {
			refreshEvery = maxWriteDeadlineRefreshInterval
		}
		elapsed := now.Sub(c.lastSet)
		remaining := c.armed.Sub(now)
		if elapsed >= 0 && elapsed < refreshEvery && remaining > timeout/2 && !deadline.Before(c.armed) {
			return now, nil
		}
	}
	if err := c.target.SetWriteDeadline(deadline); err != nil {
		c.lastSet = time.Time{}
		c.armed = time.Time{}
		c.lastTimeout = 0
		return now, err
	}
	c.lastSet = now
	c.armed = deadline
	c.lastTimeout = timeout
	return now, nil
}

// extractWriteDeadlineSetter unwraps known stdlib stream wrappers (such as
// cipher.StreamWriter used for encrypted sessions) to find an underlying
// WriteDeadlineSetter.
func extractWriteDeadlineSetter(w io.Writer) WriteDeadlineSetter {
	if s, ok := w.(WriteDeadlineSetter); ok {
		return s
	}
	if sw, ok := w.(*cipher.StreamWriter); ok {
		if s, ok := sw.W.(WriteDeadlineSetter); ok {
			return s
		}
	}
	return nil
}
