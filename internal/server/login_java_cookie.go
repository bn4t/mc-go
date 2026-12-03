package server

import (
	"context"
	"errors"
	"io"
	"net"
	"time"

	"mc-go/api/player"
	"mc-go/internal/protocol"
)

var errLoginCookieResponse = errors.New("invalid Login cookie response")

// LoginJavaCookieSelector chooses one key for a 26.2 Login after the server's
// identity and admission checks. Return promptly and collect the buffered
// result outside the selector. A false selection closes the result channel.
type LoginJavaCookieSelector func(player.Profile, player.ID, <-chan JavaCookieResult) (key string, selected bool)

func (s *Server) requestLoginJavaCookie(sess *Session) bool {
	selector := s.SelectLoginJavaCookie
	if selector == nil || sess.ver.Protocol != ProtocolVersion {
		return true
	}
	receipt := make(chan JavaCookieResult, 1)
	defer close(receipt)
	rawKey, selected := selector(sess.playerRecord.profile(), sess.ID(), receipt)
	if !selected {
		return true
	}
	key, err := javaCookieKey(rawKey)
	if err != nil {
		receipt <- JavaCookieResult{Err: err}
		return true
	}
	_, timeout := s.keepAliveDurations()
	result := sess.exchangeLoginJavaCookie(key, timeout)
	receipt <- result
	if errors.Is(result.Err, context.DeadlineExceeded) {
		s.sendLoginDisconnect(sess, `{"translate":"disconnect.timeout"}`)
	}
	return result.Err == nil
}

func (sess *Session) exchangeLoginJavaCookie(key string, timeout time.Duration) JavaCookieResult {
	if err := sess.conn.SetReadDeadline(time.Now().Add(timeout)); err != nil {
		return JavaCookieResult{Err: err}
	}
	var request protocol.Buffer
	request.String(key)
	if err := sess.write(sess.ids().LoginCookieRequest, request.Bytes()); err != nil {
		return JavaCookieResult{Err: err}
	}
	packet, err := sess.pr.ReadPacket()
	if err != nil {
		var readTimeout net.Error
		if errors.As(err, &readTimeout) && readTimeout.Timeout() {
			err = context.DeadlineExceeded
		} else if errors.Is(err, io.EOF) {
			err = net.ErrClosed
		}
		return JavaCookieResult{Err: err}
	}
	if packet.ID != sess.ids().LoginCookieResponse {
		return JavaCookieResult{Err: errLoginCookieResponse}
	}
	result, ok := decodeJavaCookieResponse(key, packet.Data)
	if !ok {
		return JavaCookieResult{Err: errLoginCookieResponse}
	}
	if err := sess.conn.SetReadDeadline(time.Time{}); err != nil {
		return JavaCookieResult{Err: err}
	}
	return result
}
