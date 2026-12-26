//go:build blackbox

package blackbox

import "testing"

func TestExecuteRecipeFeedbackParity(t *testing.T) {
	checkRecipeRecipients(t, []string{
		"recipe take @a *",
		"execute as @a run recipe give @s map_cloning",
		"execute as @a run recipe give @s map_cloning",
		"execute as @a run recipe take @s map_cloning",
		"execute as BookWest run recipe give @s stick",
		"execute as @a run recipe give @s stick",
		"execute as @a run recipe take @a stick",
		"execute as BookWest run recipe give BookEast chest",
		"execute at BookWest run recipe give @s paper",
		"execute positioned as BookWest run recipe take @s paper",
		"execute as BookWest run recipe take @a chest",
		"execute as @a run recipe give @s nonexistent",
		"execute if entity @s run recipe give @a stick",
		"execute if entity @s as @a run recipe take @s stick",
		"execute as @a if entity @s run recipe give @s stick",
		"execute as @a at @s run recipe take @s stick",
		"execute as BookEast run recipe give @a chest",
		"execute as @a run recipe take @s chest",
		"execute as @a run experience add @s 1 points",
		"execute as @a run experience query @s points",
		"execute as @a run experience set @s 0 points",
		"execute as @a run tag @s add notice",
		"execute as @a run tag @s remove notice",
		"execute as BookWest run time set noon",
		"execute at BookWest run time set midnight",
		"execute as @a run recipe give @s chest",
		"execute as @a run recipe take @s chest",
		"execute if entity @s run recipe give @a paper",
		"execute as @a run recipe take @s paper",
		"recipe take @a *",
	}, "41a1aed474c0af694c4209cdb9d73c1b4b44407278d8ade9b70221d35508b2ec")
}

func TestExecuteBookOrderParity(t *testing.T) {
	checkRecipeRecipients(t, []string{
		"recipe take @a *",
		"execute as @a[sort=furthest] run recipe give @s map_cloning",
		"execute as @a[sort=furthest] run recipe take @s map_cloning",
		"execute as BookWest at @s run recipe give @p paper",
		"execute as BookWest positioned as BookEast run recipe take @p paper",
		"execute as BookEast run execute as BookWest run recipe take @s paper",
		"execute at BookWest as @a[sort=nearest] run recipe give @s stick",
		"execute as BookWest run execute as @a[sort=furthest] run recipe take @s stick",
		"execute as @a[sort=furthest] run experience add @s 1 points",
		"execute as @a[sort=furthest] run experience query @s points",
		"execute as @a[sort=furthest] run experience set @s 0 points",
		"execute as @a[sort=furthest] run tag @s add review",
		"execute as @a[sort=furthest] run tag @s remove review",
		"execute as BookWest run gamemode creative @s",
		"execute as BookWest run gamemode survival @s",
		"execute if entity @s run time set noon",
		"execute as @a run recipe give @s nowhere",
		"execute as @a run recipe give @s chest extra",
		"execute as @a[name=Absent] run recipe give @s map_cloning",
		"execute as @a run recipe take @s chest",
		"gamerule minecraft:send_command_feedback false",
		"execute as @a run recipe give @s map_cloning",
		"execute as @a run recipe take @s map_cloning",
		"gamerule minecraft:send_command_feedback true",
		"execute as @a run recipe give @s map_cloning",
		"recipe take @a *",
	}, "ff81bcc0e3abeb6851f7f7b32f51528351bf2eb40d7626625f25ccb5e66d04a6")
}
