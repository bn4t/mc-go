package server

import (
	"encoding/binary"
	"errors"
	"time"

	"mc-go/internal/protocol"
)

var errConfigurationKeepAlive = errors.New("Configuration keep alive expired or mismatched")
var errConfigurationKeepAliveBody = errors.New("invalid Configuration keep alive body")

const javaKeepAliveReplyBytes = 8

// configurationKeepAlive belongs to the reader for one Configuration stage.
// The FIFO writer only publishes completion to the current challenge's receipt.
type configurationKeepAlive struct {
	every, timeout time.Duration
	nextPing       time.Time
	token          int64
	writtenAt      <-chan time.Time
	expiresAt      time.Time
}

func (s *Server) keepAliveDurations() (every, timeout time.Duration) {
	every, timeout = s.KeepAliveEvery, s.KeepAliveTimeout
	if every <= 0 {
		every = defaultKeepAliveInterval
	}
	if timeout <= 0 {
		timeout = defaultKeepAliveInterval
	}
	return every, timeout
}

func newConfigurationKeepAlive(s *Server, now time.Time) configurationKeepAlive {
	every, timeout := s.keepAliveDurations()
	return configurationKeepAlive{every: every, timeout: timeout, nextPing: now.Add(every)}
}

func (k *configurationKeepAlive) prepareRead(sess *Session, now time.Time) error {
	return k.prepareReadUntil(sess, now, time.Time{})
}

func (k *configurationKeepAlive) prepareReadUntil(sess *Session, now, limit time.Time) error {
	setDeadline := func(deadline time.Time) error {
		if !limit.IsZero() && limit.Before(deadline) {
			deadline = limit
		}
		return sess.conn.SetReadDeadline(deadline)
	}
	if k.nextPing.IsZero() {
		if !limit.IsZero() {
			return sess.conn.SetReadDeadline(limit)
		}
		return nil
	}
	if k.writtenAt != nil {
		if k.expiresAt.IsZero() {
			select {
			case written := <-k.writtenAt:
				k.expiresAt = written.Add(k.timeout)
			default:
				// Wake to check the writer without counting queue delay against the peer.
				return setDeadline(now.Add(min(k.every, k.timeout)))
			}
		}
		if !now.Before(k.expiresAt) {
			return k.fail(sess)
		}
		return setDeadline(k.expiresAt)
	}
	if now.Before(k.nextPing) {
		return setDeadline(k.nextPing)
	}
	k.token++
	var body protocol.Buffer
	body.Long(k.token)
	id := sess.ids().ConfigKeepAliveCB
	writtenAt := make(chan time.Time, 1)
	if err := sess.enqueue(sendPkt{id: id, data: body.Bytes(), charge: int64(body.Len() + protocol.VarIntLen(id)), writtenAt: writtenAt}); err != nil {
		return err
	}
	k.writtenAt = writtenAt
	k.nextPing = now.Add(k.every)
	return setDeadline(now.Add(min(k.every, k.timeout)))
}

func (k *configurationKeepAlive) acceptEcho(sess *Session, data []byte) error {
	if k.every == 0 {
		return nil
	}
	if len(data) != javaKeepAliveReplyBytes {
		return errConfigurationKeepAliveBody
	}
	if k.writtenAt == nil || int64(binary.BigEndian.Uint64(data)) != k.token {
		return k.fail(sess)
	}
	k.writtenAt = nil
	k.expiresAt = time.Time{}
	return nil
}

func (k *configurationKeepAlive) finish(sess *Session) error {
	if k.nextPing.IsZero() {
		return nil
	}
	// Finish terminates outbound Configuration. Its ACK has not yet closed
	// the inbound direction, so an already pending echo can still arrive.
	k.nextPing = time.Time{}
	return sess.conn.SetReadDeadline(time.Time{})
}

func (k *configurationKeepAlive) fail(sess *Session) error {
	if !k.nextPing.IsZero() {
		sess.sendConfigurationDisconnect(translatable("disconnect.timeout"))
	}
	return errConfigurationKeepAlive
}
