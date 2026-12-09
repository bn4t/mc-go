package server

import (
	"slices"
	"strings"
)

type biomePredicate struct {
	name    string
	tag     bool
	members []string
}

func (s *Server) executeBiomeCondition(ctx *executeContext, player string, args []string, bx, by, bz, tokBase int) (int, bool, *reply) {
	pos, err := s.executeSourceBlockPosition(ctx, args, bx, by, bz, tokBase)
	if err != nil {
		return 0, false, err
	}
	if len(args) < 5 {
		r := errTokenEnd("command.unknown.command", tokBase+len(args)-1)
		return 0, false, &r
	}
	profile, _ := s.javaProfileFor(ProtocolVersion)
	predicate, err := profile.parseBiomeArgument(args[4], tokBase+4, true)
	if err != nil {
		return 0, false, err
	}
	if !ctx.alive || ctx.dim == nil {
		return 5, false, nil
	}
	frame := s.commandFrame(player)
	if !s.executePositionReadReady(ctx, pos, frame != nil && frame.rcon) {
		return 5, false, nil
	}
	return 5, slices.Contains(predicate.members, s.spawnBiomeAt(ctx.dim, pos)), nil
}

func (p *javaProfile) parseBiomeArgument(token string, at int, allowTag bool) (biomePredicate, *reply) {
	raw, tag := token, false
	if allowTag {
		raw, tag = strings.CutPrefix(token, "#")
	}
	start := len(token) - len(raw)
	n := reslocRead(raw)
	name, valid := biomeResourceID(raw[:n])
	if !valid {
		r := errTokenOff("argument.id.invalid", at, start)
		return biomePredicate{}, &r
	}
	var names []string
	var exists bool
	missing := "argument.resource.not_found"
	if tag {
		missing = "argument.resource_tag.not_found"
		names, exists = p.config.biomeTags[name]
	} else if p.registryEntryID(biomeRegistryKey, name) >= 0 {
		names = []string{name}
		exists = true
	}
	// An empty tag is distinct from a missing tag.
	if !exists {
		r := errTokenOff(missing, at, start+n, name, biomeRegistryKey)
		return biomePredicate{}, &r
	}
	if n != len(raw) {
		r := errTokenOff("command.expected.separator", at, start+n)
		return biomePredicate{}, &r
	}
	return biomePredicate{name: name, tag: tag, members: names}, nil
}
