package server

import (
	"slices"
	"sort"
	"strings"
	"unicode/utf16"

	"mc-go/internal/nbt"
)

// registerTagCommand wires /tag — entity tags feeding [tag=...]
// selectors.
func (s *Server) registerTagCommand() {
	s.registerComponentCommand("tag", func(player string, args []string) reply {
		return s.runTag(player, args)
	})
}

func (s *Server) suggestTagRemove(sess *Session, args []string, word string) []string {
	if sess.opLevel() < 2 || len(args) != 2 || args[1] != "remove" {
		return nil
	}
	targets, err := s.selectDataEntities(sess, args[0], 1, false, nil)
	if err != nil {
		return nil
	}
	prefix := strings.ToLower(word)
	seen := make(map[string]bool)
	var matches []string
	for _, target := range targets {
		for _, tag := range tagList(target) {
			if tag != word && !seen[tag] && suggestionWordPrefix(strings.ToLower(tag), prefix) {
				seen[tag] = true
				matches = append(matches, tag)
			}
		}
	}
	sort.Slice(matches, func(i, j int) bool { return strings.ToLower(matches[i]) < strings.ToLower(matches[j]) })
	return matches
}

// runTag implements /tag <targets> add|remove|list [name].
func (s *Server) runTag(player string, args []string) (out reply) {
	defer func() {
		if out.fail == nil {
			out.hasResult = true
		}
	}()
	if len(args) < 2 {
		return errTokenEnd("command.unknown.command", len(args)+1)
	}
	sender := s.findSessionByName(player)
	var targets []*dataEntity
	if len(args[0]) > 0 && args[0][0] == '@' {
		var rep *reply
		targets, rep = s.selectDataEntities(sender, args[0], 1, false, nil)
		if rep != nil {
			return *rep
		}
	} else if sess := s.findSessionByName(args[0]); sess != nil {
		targets = []*dataEntity{{sess: sess}}
	}
	if len(targets) == 0 {
		return componentReply(commandError("argument.entity.notfound.entity"))
	}
	sub := args[1]
	if sub != "add" && sub != "remove" && sub != "list" {
		return errToken("command.unknown.argument", 2)
	}
	if sub == "list" {
		if len(args) > 2 {
			return errToken("command.unknown.argument", 3)
		}
		return tagListReply(targets)
	}
	if len(args) < 3 {
		return errTokenEnd("command.unknown.command", len(args)+1)
	}
	if len(args) > 3 {
		return errToken("command.unknown.argument", 3)
	}
	tag := args[2]
	change := addEntityTag
	if sub == "remove" {
		change = removeEntityTag
	}
	var changed int32
	for _, d := range targets {
		if change(d, tag) {
			changed++
		}
	}
	key := "commands.tag." + sub
	if changed == 0 {
		return componentReply(commandError(key + ".failed"))
	}
	tagArg := nestedCompound{key: "", value: tag}
	if len(targets) == 1 {
		out = opsEchoReply(translatable(key+".success.single", tagArg, targets[0].nameComp()))
	} else {
		out = opsEchoReply(translatable(key+".success.multiple", tagArg, changed))
	}
	out.result = int(changed)
	return out
}

// tagListReply reports the sorted union of the selected entities' tags.
func tagListReply(targets []*dataEntity) reply {
	unique := make(map[string]bool)
	for _, target := range targets {
		for _, tag := range tagList(target) {
			unique[tag] = true
		}
	}
	if len(unique) == 0 {
		if len(targets) == 1 {
			return componentReply(translatable("commands.tag.list.single.empty", targets[0].nameComp()))
		}
		return componentReply(translatable("commands.tag.list.multiple.empty", int32(len(targets))))
	}
	tags := make([]string, 0, len(unique))
	for tag := range unique {
		tags = append(tags, tag)
	}
	// Java compares the displayed strings by their UTF-16 code units.
	slices.SortFunc(tags, func(a, b string) int {
		return slices.Compare(utf16.Encode([]rune(a)), utf16.Encode([]rune(b)))
	})
	list := component{text: ""}
	if len(tags) == 1 {
		list = component{color: "green", text: tags[0]}
	} else {
		for i, t := range tags {
			if i > 0 {
				list.extra = append(list.extra, component{color: "gray", text: ", "})
			}
			list.extra = append(list.extra, component{color: "green", text: t})
		}
	}
	count := nestedCompound{key: "", value: int32(len(tags))}
	var out reply
	if len(targets) == 1 {
		out = componentReply(translatable("commands.tag.list.single.success", targets[0].nameComp(), count, list))
	} else {
		out = componentReply(translatable("commands.tag.list.multiple.success", nestedCompound{key: "", value: int32(len(targets))}, count, list))
	}
	out.result = len(tags)
	return out
}

// entityTags reads the tag list off a dataEntity — the mob's ExtraNBT
// Tags for entities, the session's tag set for players.
func tagList(d *dataEntity) []string {
	if d.sess != nil {
		d.sess.tagMu.Lock()
		defer d.sess.tagMu.Unlock()
		out := make([]string, 0, len(d.sess.tags))
		for _, t := range d.sess.tags {
			out = append(out, t)
		}
		return out
	}
	return mobTagList(d.mob)
}

func addEntityTag(d *dataEntity, tag string) bool {
	if d.sess != nil {
		d.sess.tagMu.Lock()
		defer d.sess.tagMu.Unlock()
		if len(d.sess.tags) >= maxEntityTags {
			return false
		}
		for _, t := range d.sess.tags {
			if t == tag {
				return false
			}
		}
		d.sess.tags = append(d.sess.tags, tag)
		return true
	}
	tags := mobTagList(d.mob)
	if len(tags) >= maxEntityTags {
		return false
	}
	for _, t := range tags {
		if t == tag {
			return false
		}
	}
	setMobTagList(d.mob, append(tags, tag))
	return true
}

func removeEntityTag(d *dataEntity, tag string) bool {
	if d.sess != nil {
		d.sess.tagMu.Lock()
		defer d.sess.tagMu.Unlock()
		for i, t := range d.sess.tags {
			if t == tag {
				d.sess.tags = append(d.sess.tags[:i:i], d.sess.tags[i+1:]...)
				return true
			}
		}
		return false
	}
	tags := mobTagList(d.mob)
	for i, t := range tags {
		if t == tag {
			setMobTagList(d.mob, append(tags[:i:i], tags[i+1:]...))
			return true
		}
	}
	return false
}

// mobTagList reads typed saved tags or a legacy in-memory list. Mutations
// always replace the value with a privately owned persistent string list.
func mobTagList(e *Entity) []string {
	if e == nil {
		return nil
	}
	var items []any
	switch tv := e.ExtraNBT["Tags"].(type) {
	case []any:
		items = tv
	case nbt.List:
		items = tv.Items
	default:
		return nil
	}
	out := make([]string, 0, len(items))
	for _, v := range items {
		if s, ok := v.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func setMobTagList(e *Entity, tags []string) {
	// Native Entity.save omits Tags when the set is empty.
	if len(tags) == 0 {
		delete(e.ExtraNBT, "Tags")
		return
	}
	if e.ExtraNBT == nil {
		e.ExtraNBT = map[string]any{}
	}
	e.ExtraNBT["Tags"] = encodeEntityTags(tags)
}

func encodeEntityTags(tags []string) nbt.List {
	items := make([]any, len(tags))
	for i, tag := range tags {
		items[i] = tag
	}
	return nbt.List{Elem: nbt.TagString, Items: items}
}
