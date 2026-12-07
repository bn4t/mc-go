package server

import (
	"maps"
	"slices"

	"mc-go/internal/nbt"
)

var teamVisibilityNames = [...]string{"always", "never", "hideForOtherTeams", "hideForOwnTeam"}
var teamCollisionNames = [...]string{"always", "never", "pushOtherTeams", "pushOwnTeam"}

func (b *scoreboard) orderedTeamsLocked() []string {
	names := slices.Sorted(maps.Keys(b.teams))
	javaHashOrder(names, func(name string) string { return name })
	return names
}

func (t *team) savedMemberOrder() []string {
	members := slices.Clone(t.order)
	javaHashOrder(members, func(name string) string { return name })
	return members
}

func (t *team) saveNBT() map[string]any {
	row := map[string]any{"Name": t.name, "DisplayName": cloneNativeNBT(t.display)}
	if color := chatFormattingID[t.color]; color != "" {
		row["TeamColor"] = color
	}
	if t.flags&1 == 0 {
		row["AllowFriendlyFire"] = int8(0)
	}
	if t.flags&2 == 0 {
		row["SeeFriendlyInvisibles"] = int8(0)
	}
	if t.prefix != "" {
		row["MemberNamePrefix"] = cloneNativeNBT(t.prefix)
	}
	if t.suffix != "" {
		row["MemberNameSuffix"] = cloneNativeNBT(t.suffix)
	}
	if t.vis != 0 {
		row["NameTagVisibility"] = teamVisibilityNames[t.vis]
	}
	if t.deathVis != 0 {
		row["DeathMessageVisibility"] = teamVisibilityNames[t.deathVis]
	}
	if t.coll != 0 {
		row["CollisionRule"] = teamCollisionNames[t.coll]
	}
	if len(t.order) != 0 {
		list := nbt.List{Elem: nbt.TagString}
		for _, member := range t.savedMemberOrder() {
			list.Items = append(list.Items, member)
		}
		row["Players"] = list
	}
	return row
}

func teamFromNBT(row map[string]any) *team {
	name, _ := row["Name"].(string)
	t := &team{name: name, display: name, prefix: "", suffix: "", color: -1, flags: 0x03, members: map[string]bool{}}
	if display := row["DisplayName"]; display != nil {
		t.display = display
	}
	if prefix := row["MemberNamePrefix"]; prefix != nil {
		t.prefix = prefix
	}
	if suffix := row["MemberNameSuffix"]; suffix != nil {
		t.suffix = suffix
	}
	if color, _ := row["TeamColor"].(string); color != "" {
		if id, ok := chatFormattingName[color]; ok {
			t.color = id
		}
	}
	if value, present := row["AllowFriendlyFire"]; present && !nbtTruth(value) {
		t.flags &^= 1
	}
	if value, present := row["SeeFriendlyInvisibles"]; present && !nbtTruth(value) {
		t.flags &^= 2
	}
	vis, _ := row["NameTagVisibility"].(string)
	deathVis, _ := row["DeathMessageVisibility"].(string)
	coll, _ := row["CollisionRule"].(string)
	t.vis, _, _ = teamVisID(vis)
	t.deathVis, _, _ = teamVisID(deathVis)
	t.coll, _, _ = teamCollID(coll)
	players, _ := row["Players"].(nbt.List)
	for _, item := range players.Items {
		if player, ok := item.(string); ok && !t.members[player] {
			t.members[player] = true
			t.order = append(t.order, player)
		}
	}
	return t
}
