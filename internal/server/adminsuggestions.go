package server

import (
	"cmp"
	"slices"
	"strings"
)

var banSelectorNames = []string{"@a", "@e", "@n", "@p", "@r", "@s"}

var banSelectorTooltips = map[string]string{
	"@a": "argument.entity.selector.allPlayers",
	"@e": "argument.entity.selector.allEntities",
	"@n": "argument.entity.selector.nearestEntity",
	"@p": "argument.entity.selector.nearestPlayer",
	"@r": "argument.entity.selector.randomPlayer",
	"@s": "argument.entity.selector.self",
}

func (s *Server) suggestAdminArguments(sess *Session, prior []string, word string) ([]string, map[string]string, bool) {
	if sess == nil || sess.ver.Protocol != ProtocolVersion || sess.state.Load() != StatePlay {
		return nil, nil, false
	}
	command := prior[0]
	switch command {
	case "whitelist":
		if len(prior) != 2 || (prior[1] != "add" && prior[1] != "remove") {
			return nil, nil, false
		}
	case "ban", "pardon":
		if len(prior) != 1 {
			return nil, nil, false
		}
	default:
		return nil, nil, false
	}
	if sess.opLevel() < commandLevel(command) {
		return nil, nil, true
	}

	if command == "ban" && word == "@" {
		return banSelectorNames, banSelectorTooltips, true
	}
	var names []string
	var tooltips map[string]string
	switch command {
	case "ban":
		names = s.onlinePlayerNames()
		if word == "" {
			names = append(names, banSelectorNames...)
			tooltips = banSelectorTooltips
		}
	case "pardon":
		s.banMu.Lock()
		names = make([]string, 0, len(s.bansList))
		for _, entry := range s.bansList {
			names = append(names, entry.Name)
		}
		s.banMu.Unlock()
	case "whitelist":
		names = s.whitelistSuggestionNames(prior[1])
	}

	prefix := strings.ToLower(word)
	foldedNames := make(map[string]string, len(names))
	matches := names[:0]
	for _, name := range names {
		if _, alreadyMatched := foldedNames[name]; alreadyMatched || name == word {
			continue
		}
		folded := strings.ToLower(name)
		if suggestionWordPrefix(folded, prefix) {
			foldedNames[name] = folded
			matches = append(matches, name)
		}
	}
	slices.SortFunc(matches, func(a, b string) int {
		return cmp.Or(cmp.Compare(foldedNames[a], foldedNames[b]), cmp.Compare(a, b))
	})
	return matches, tooltips, true
}

func (s *Server) whitelistSuggestionNames(action string) []string {
	s.banMu.Lock()
	defer s.banMu.Unlock()
	if action == "remove" {
		names := make([]string, 0, len(s.whitelistList))
		for _, entry := range s.whitelistList {
			names = append(names, entry.Name)
		}
		return names
	}

	names := make([]string, 0, len(s.statusPlayers))
	for _, player := range s.statusPlayers {
		if player.gone() || player.state.Load() != StatePlay {
			continue
		}
		profile := player.playerRecord.profile()
		if _, listed := s.whitelistedUUIDs[DashUUID(profile.UUID)]; !listed {
			names = append(names, profile.Name)
		}
	}
	return names
}
