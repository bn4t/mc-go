package server

import (
	"bytes"
	"errors"
	"io"
	"unicode/utf8"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
)

// ChatCompletionAction selects how the client changes the custom suggestions
// it shows in the chat input.
type ChatCompletionAction int32

const (
	ChatCompletionsAdd ChatCompletionAction = iota
	ChatCompletionsRemove
	ChatCompletionsSet
)

// SetClientTabList sends header and footer text components to a named client
// in 26.2 Play. Components use NBT values such as strings and compounds. An
// empty string clears the corresponding field.
func (s *Server) SetClientTabList(name string, header, footer any) (bool, error) {
	var body bytes.Buffer
	for _, text := range []any{header, footer} {
		if err := writeClientTextComponent(&body, text); err != nil {
			return false, err
		}
	}
	if body.Len() > protocol.MaxPacketLen-2 {
		return false, protocol.ErrPacketTooLarge
	}
	return s.sendNamedPlayPacket776(name, LatestVersion().IDs.PlayTabList, body.Bytes()), nil
}

func writeClientTextComponent(w io.Writer, text any) error {
	switch text.(type) {
	case string, map[string]any, nbt.List:
		return nbt.WriteUnnamed(w, text)
	default:
		return errors.New("invalid Java text component")
	}
}

// UpdateClientChatCompletions updates the custom chat suggestions of a named
// 26.2 client in Play. A Set action with no entries clears the list.
func (s *Server) UpdateClientChatCompletions(name string, action ChatCompletionAction, entries []string) (bool, error) {
	if action < ChatCompletionsAdd || action > ChatCompletionsSet {
		return false, errors.New("invalid Java chat completion action")
	}
	if len(entries) >= protocol.MaxPacketLen {
		return false, protocol.ErrPacketTooLarge
	}
	var body protocol.Buffer
	body.VarInt(int32(action))
	body.VarInt(int32(len(entries)))
	for _, entry := range entries {
		if !utf8.ValidString(entry) || javaStringLength(entry) > protocol.MaxStringLen {
			return false, errors.New("invalid Java chat completion")
		}
		writeJavaString(&body, entry)
		if body.Len() > protocol.MaxPacketLen-2 {
			return false, protocol.ErrPacketTooLarge
		}
	}
	return s.sendNamedPlayPacket776(name, LatestVersion().IDs.PlayCustomChatCompletions, body.Bytes()), nil
}

func (s *Server) sendNamedPlayPacket776(name string, id int32, body []byte) bool {
	var sent bool
	s.simulationAction(func() {
		sess := s.findSessionByName(name)
		if sess != nil && sess.state.Load() == StatePlay && sess.ver.Protocol == ProtocolVersion {
			sent = sess.write(id, body) == nil
		}
	})
	return sent
}
