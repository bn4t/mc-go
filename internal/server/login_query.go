package server

import (
	"bytes"
	"errors"
	"strings"

	"mc-go/internal/protocol"
)

const maxLoginQueryPayload = 1 << 20

// LoginCustomQuery describes a Login plugin request. Receive runs on the
// connection goroutine and receives the response bytes after the transaction
// ID, including any presence byte the client supplied.
type LoginCustomQuery struct {
	Channel string
	Payload []byte
	Receive func(name string, payload []byte)
}

// SetLoginCustomQueries schedules the supplied requests in order for new 26.2
// logins before Login Success. Passing an empty slice disables the exchange.
func (s *Server) SetLoginCustomQueries(queries []LoginCustomQuery) error {
	if len(queries) == 0 {
		s.loginQueries.Store(nil)
		return nil
	}
	prepared := make([]LoginCustomQuery, 0, len(queries))
	for _, query := range queries {
		if strings.HasPrefix(query.Channel, ":") {
			query.Channel = "minecraft" + query.Channel
		} else {
			query.Channel = normalizeID(query.Channel)
		}
		if len(query.Channel) > protocol.MaxStringLen || !validJavaIdentifier(query.Channel) {
			return errors.New("invalid Java Login query channel")
		}
		if len(query.Payload) > maxLoginQueryPayload {
			return protocol.ErrPacketTooLarge
		}
		query.Payload = bytes.Clone(query.Payload)
		prepared = append(prepared, query)
	}
	s.loginQueries.Store(&prepared)
	return nil
}

func readLoginCustomQueryTransaction(r *protocol.PacketReader) (int32, error) {
	transaction, err := r.VarInt()
	if err != nil {
		return 0, err
	}
	if r.Remaining() > maxLoginQueryPayload {
		return 0, protocol.ErrPacketTooLarge
	}
	return transaction, nil
}

func (s *Server) runLoginCustomQueries(sess *Session, name string, queries []LoginCustomQuery) bool {
	for i, query := range queries {
		var body protocol.Buffer
		body.VarInt(int32(i))
		body.String(query.Channel)
		body.Raw(query.Payload)
		if err := sess.write(sess.ids().LoginCustomQuery, body.Bytes()); err != nil {
			return false
		}
		packet, err := sess.pr.ReadPacket()
		if err != nil {
			return false
		}
		if packet.ID != IDLoginCustomQueryAnswer {
			s.rejectInvalidLoginPacket(sess, packet, IDLoginCustomQueryAnswer)
			return false
		}
		reader := protocol.NewPacketReader(packet.Data)
		transaction, err := readLoginCustomQueryTransaction(reader)
		if err != nil {
			s.sendLoginPacketDecodeError(sess, "custom_query_answer", "ServerboundCustomQueryAnswerPacket", 0)
			return false
		}
		if transaction != int32(i) {
			s.sendLoginDisconnect(sess, `{"translate":"multiplayer.disconnect.unexpected_query_response"}`)
			return false
		}
		if query.Receive != nil {
			query.Receive(name, packet.Data[len(packet.Data)-reader.Remaining():])
		}
	}
	return true
}
