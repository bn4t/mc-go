# mc-go

A clean-room, multithreaded Minecraft Java Edition server written in Go
using only the standard library. The target is **full behavioral parity
with the vanilla 26.2 server (protocol 776)**, verified by blackbox
tests that run scripted protocol clients against both mc-go and the real
Mojang server and diff the observable behavior. Parity covers packet contents,
ordering, and game-tick rules where they affect clients. Runtime benchmarks
report wall-clock latency, throughput, and allocations separately.

This is the consolidated repository at [bn4t/mc-go](https://github.com/bn4t/mc-go).
The active implementation comes from `mc-go-parity`. Earlier experiments
are preserved as independent modules in [`legacy/`](legacy/README.md),
along with their original Git history. See [MIGRATION.md](MIGRATION.md)
for source commits, preserved branches, and validation notes.

The living parity matrix and the slice-by-slice progress log are in
[GOAL.md](GOAL.md). [ARCHITECTURE.md](ARCHITECTURE.md) documents runtime
ownership, public extension boundaries, canonical block identities, detached
chunk encoding and measured costs. Gameplay still uses one simulation owner.
Shard workers handle bulk terrain reads in parallel and reuse bounded
response buffers after callers copy their results.
Measured Java 26.1/775 and 26.2/776 clients, neutral presence/movement avatars
and finite canonical block views share that world. Parallel regions, remaining
numeric-save migrations and complete neutral world/gameplay replication remain
future stages.

## Implementation status

The server is under active parity development. The detailed supported cases
and remaining work are tracked in [GOAL.md](GOAL.md); a checked scenario does
not establish complete vanilla behavior for its entire subsystem.

The protocol 776 Commands packet carries all 90 stock command trees. Wire
tests compare their argument graphs, redirects and visibility at permission
levels 0 through 4 with the official server. The
[protocol 776 wire inventory](internal/server/testdata/protocol776-wire-inventory.tsv)
links conformance evidence for all 256 packet entries and records which
payload cases each comparison exercises.

The `/version` build timestamp uses the server’s time zone at the 26.2
release instant. Java and Go can use different abbreviations for some
regional zones.

Use `/help time query` to see what can follow a command prefix.
Topics respect your command permissions and keep your original spelling.
A valid topic with no visible children returns zero lines. For example,
`/help tp` is silent. `execute store result` records the number of lines,
and `execute store success` distinguishes a silent result from an unknown
topic. Some specialized argument types still accept unchecked input.

Night skipping uses the `minecraft:players_sleeping_percentage` gamerule.
The two-player differential test verifies that one fully rested sleeper can
advance to morning at 50% and remains in bed at 51%.
Entering or leaving a bed updates the sleep count in that dimension.
Spectators see the count but do not contribute. Above 100%, only the
person entering the bed gets a warning. The sky determines when a bed
can be used. Rain widens the night window and a strong thunderstorm
allows daytime sleep. Daylight wakes a sleeper even when the required
percentage cannot be reached. This also applies as a storm fades.
After 100 player ticks, enough sleepers can wake
even while the world is frozen. The `advance_time` and `advance_weather`
rules independently control the jump to morning and clearing of rain.
Sky thresholds are verified after level updates. The first interaction
immediately after a clock change is still under investigation.
A successful bed entry counts once and resets the rest timer. The timer stays
at zero throughout sleep, including in a saved player's statistics.
A native save made during sleep includes the current sleep timer and the
coordinates of the bed's head. A player joining from that save wakes at the
saved pose and releases the intact bed. Entering and leaving an intact bed
updates both halves' occupied state. Use Leave Bed to stand beside an intact
bed and face it. Nearby players see the wake animation and head turn.
The sleeper receives the position correction. Repeating the request
while awake has no effect.
At night, nearby monsters can prevent sleep even through walls. The
check uses the monster's body and the head of the bed. A zombified
piglin only counts when angry at the player. Creative mode bypasses
this check. An unsafe bed still sets the player's spawn point.
Teleport commands, a positive damage attempt, entering spectator mode,
and losing the bed interrupt sleep and reset the sleep timer. Relative
teleport offsets apply to the standing position after waking. Changing
to creative or survival mode and zero damage leave the player in bed.

The Statistics screen receives changed counters on each request. A
stack drop adds its full size to the item count and one to the number
of drop actions. Large updates preserve the order used by the 26.2
server, including on later requests with only a few changes. A counter
stops at 2,147,483,647. An objective tracking that statistic still gets
the full increase. A negative value from a save increases from its
stored value. Statistics also survive a complete world transfer in
either direction. For example, a player who drops three items on
vanilla and four more on mc-go gains seven dropped items and two
drop actions when the world returns to vanilla.

Native world saves carry scoreboard objectives, display assignments and
player scores, including the lock state of trigger scores. They also restore
team settings and membership and send the team state to joining clients.
On 26.2 the joining client receives the visible scoreboard before its first
position correction. Its player list contains existing players in join order,
followed by its own profile. When a player leaves, nearby players see
the departure notice, then the body disappears and the player list updates.
Players outside tracking range receive the notice and list update.
Nearby players can see a moving player in a column their client has
received. Moving into an undelivered column removes the body from view.
Returning to a delivered column brings it back with the same identity.
The receiving client sees the previous tracked position first, followed
by the movement to the current position. The two-client movement test
checks the starting position on both connections after the boundary
columns have arrived.
With the locator bar enabled, the joining player sees nearby positions,
more distant chunks and bearings for players over 332 blocks away.
Waypoints appear before the opening inventory. Leaving clears the marker
before the profile disappears, including while the world is frozen.
On a dimension change, the traveler loses the old bodies and markers
after the respawn packet. The first nearby marker in the destination
shows a chunk. It gains a precise position after the position sync.
Go shows the traveler nearby players on the first accepted movement.
On the official server a nearby Nether player can also appear between
the position sync and the more precise marker.
After teleporting into a Nether portal, the player receives the dimension
change one player frame after the configured delay, even in a frozen world.
For a default Survival entry that is frame 81. Both the Nether and story
advancements follow on frame 82. Contact uses the player's body, including
scale and pose. A single step can cross the portal even if both ends are
clear. If only the rider touches the portal the rider stays seated.
Moving a vehicle itself through a portal still needs work.
`/waypoint modify` refreshes an existing marker immediately. Hex colors
accept three or six digits. Resetting the color restores the team color
when present. Switching `locator_bar` off clears the markers, and switching
it back on shows each player's current position and icon.
Explicit player and living mob icons survive native world saves. A named
color and a hex color can look identical on the bar but store different
integers in `locator_bar_icon`. Resetting both overrides omits the field.
A world already saved without an override cannot recover it from that save.
Walking and teleporting also update the marker while the world is frozen.
A change of section can bring a player into view for someone standing
still. Within the same section, accepting the next movement can change
who sees whom. After a distant return the client can see a chunk marker
first, then the player and a precise marker when it echoes the position.
A summoned mob with a positive transmit range first appears on the
locator bar on its first world tick. Range and entity data edits refresh
its marker on the next world tick. Teleports and direct waypoint edits
reach viewers immediately.
A small move can keep the previous marker type for another block or
chunk. For an airborne player, the bar can show the downward movement
and return to the last position reported by the client in the same tick.
Edits to `waypoint_transmit_range` and `waypoint_receive_range` take effect
on the player's next tick. A player exactly at the range limit is outside
it. A zero receive range also withdraws the player's own marker.
The team display name, prefix and suffix accept styled chat components. Command
storage also survives native world saves and restarts by namespace. Custom
bossbars retain their settings and assigned players across native restarts.
An embedded host can call `SetBossbarProperties` with a `BossbarProperties`
value to change screen darkening, boss music and fog. The server reports
each change to online members in that order. A hidden bar keeps its
settings until it becomes visible again.
A Wither's purple bar follows each viewer's tracking range and dimension.
Its title reflects name changes immediately. With AI enabled its progress
follows health on the next entity tick. The two-viewer test waits for the
destination chunk and completed batch in each dimension before
checking the returning viewer's bar.
A native world starts with a saved random sequence file. Named `/random`
draws mark it for saving. A reset changes the live generator or defaults
immediately. A save includes the reset only if a draw from any named
sequence is pending. Registering a chest loot stream without drawing
follows the same rule. The 26.2 command tree includes named draws and
resets for operators. Sequence suggestions reflect the currently registered names.
A roll sends System Chat using the executing entity's display name and
respects each recipient's chat visibility. Value draws reply to the source.
Direct `/loot` and `/loot … fish` commands share named streams with
`/random` for tables handled by the exact loot evaluator. Mob drops use
their species’ named sequence. For example, `/random reset minecraft:entities/pig`
resets the stream used to roll porkchops. Looting III can add zero, one,
two or three to an eligible stack. Entity loot reads the bundled drop
tables, including wool colors, cooked meat and fish, potion arrows,
rare drops and the ordered disc choices for skeleton kills. Baby zombies
still roll their table. A reflected large fireball must have a player
as its responsible attacker to trigger the ghast's special hit.
A ghast warns ten ticks before launch, starts charging on the next tick
and clears its charge when it fires. With a target in sight, subsequent
shots are sixty ticks apart. The spawn packet carries the shooter's ID
and the original projectile velocity. Ghasts and large fireballs
store `ExplosionPower` as a signed byte. A ghast passes that value to
its shots, including after a restart. Removing the field restores
the default of one. Fractional values round down before conversion.
Supported block and vehicle containers with a zero loot seed use the same stream for both
rolling items and assigning slots.

Slimes, magma cubes and sulfur cubes read a zero-based `Size` from
entity data. The collision box and eye height use the resulting size,
including for baby sulfur cubes. Size also sets initial health and movement
speed. Explicit attributes can override both. A growing sulfur cube becomes
size two and heals to its new maximum. A locked baby keeps its age and size
across a native save and reload. Sulfur cubes save `from_bucket`,
`pickup_timer` and the remaining `fuse`. The pickup delay pauses with AI
disabled. An adult with an empty body slot can swallow one eligible
ground item when the delay expires and `mob_griefing` is enabled. It
keeps any remaining items on the ground and shows the new body item
on the next game tick. The fuse continues counting down even with AI
disabled. Ignition and explosion behavior still need separate verification.

Living entities read both hands, all four armor slots, body and saddle
from `equipment` on summon, data edits and native reload. A cleared
slot disappears from the entity data. Drop chances are independent. A
piglin that picked up an ingot keeps it in the offhand across a restart.
Item components outside the modeled set still need separate coverage.
For repeatable first-step tests across a chunk boundary, wait for a
temporary item’s age to advance in every involved column on the same
step. The equipment test removes those items before it summons the mobs.

The frozen-world checks use the player’s play time to wait for a
tracker update after a world step. A command can report the new state
before the client has received the matching flag.

Skeletons keep their stray conversion timer in commands and saves.
The inactive value is `-1`. A skeleton with its AI disabled holds an
armed timer. With AI enabled, the previous step’s powder snow contact
determines whether the countdown continues. A skeleton still in the
snow at zero becomes a stray on the following step.
A cow in powder snow gains one freeze tick per step up to 140 and
thaws by two on its first dry step. Leather in an armor or body slot
protects it, even when placed there by a command. At full freeze, damage
falls on every 40th tick of the mob’s life. Skeletons can convert to
strays in the snow while their freeze counter falls.

Piglins, piglin brutes and hoglins preserve zombification immunity and
the signed Overworld counter across commands and native saves. Disabling
AI holds the saved counter. An immune mob with active AI clears it on
its next step. In the Overworld, a piglin or piglin brute
starting at zero becomes a 20-health zombified piglin on tick 301.
A hoglin becomes a 40-health zoglin at the same point. The new mob
gets 200 ticks of nausea. The timer also runs when the mob is a rider.
Its replacement can take the vacated seat if there’s room. If a
converting mount has several forced passengers, the first moves to the
new mount and the others dismount.
When you ride a piglin during a world freeze, the piglin’s conversion
clock follows your player ticks. If it converts, you move to the new
mount and see its remaining effects and 200 ticks of nausea. Dismounting
leaves the effects paused until the next world step.

Piglins that can pick up loot take one loved item into the offhand.
Gold nuggets follow a separate rule. A piglin needs storage space for
at least one nugget, then takes the whole stack. It equips the stack
in an empty main hand or stores it and tosses back any excess. A
nearby piglin or sulfur cube checks a moving drop at its own point in the
tick. A mob that existed before the player dropped an item sees the last
tick of pickup delay before the item clears it. The next tick can award
the thrower’s advancement.

An ordinary piglin stores up to eight stacks separately from its hands.
You can inspect its `Inventory` and `CannotHunt` with `/data`. Use an empty
list to clear the inventory. Removing the field leaves the current contents
in place. Both fields survive a native save and restart. Item selection,
hunting and bartering still have gaps.

For `/summon`, a numeric UUID array or list uses the first four values.
The server preserves an explicit zero UUID and generates a new one when
the value is missing or malformed. A root UUID already in the destination
world rejects the summon, even while the previous entity is dying. The
identity becomes available on removal. The same check includes nested passengers.
A rejected group leaves a gap in runtime IDs. Within one new group,
only the first entity with a given UUID enters world selectors. Later
copies can still appear in seat lists, passenger data and
`execute on passengers`. Entity data queries preserve the saved field
order inside passenger lists and on indexed riders, including nested
vehicles. Cold restore of these collisions and nonliving passenger
loading still need coverage.

Cat and wolf collars keep their dye color across command edits and
reloads. A missing or nonnumeric value selects red. Numeric IDs outside
0 through 15 select white. A vanilla → Go → vanilla transfer checks
two boats with llama, cat and sheep passengers, including the cat's
owner and collar, the llama's temper and the sheep's wool color.

Tagged living passengers now use the same field loader as standalone
summons. This preserves owner links across seat levels, chicken timers,
llama strength and cargo, pet poses, custom names, rotation, motion and
age fields in the tested cases. A fresh horse-family mount sets a rider's
body yaw to zero and passes on its pitch. Riders keep their head angle.
For `/summon` and `/data`, `Rotation` takes the first two numbers of
a list or primitive array. Both angles wrap at 360 degrees before pitch
is limited to −90 through 90. Removing the field or loading a short or
nonnumeric pair resets the angles.
`/data get` uses each NBT number's own precision. Nonzero floats and
doubles below 0.001 in magnitude or at least ten million in magnitude
use scientific notation, such as `1.0E-4f` or `1.0E7d`. The same
digits appear when `/data modify` converts a number to text.
Boats, rafts and ordinary minecarts can be riders inside a summoned
`Passengers` tree. A nested storage cart keeps its cargo and its own
rider on save. Command block minecarts still use a separate loader.
A tagged living summon clamps numeric health to its loaded maximum,
including when the tag omits the attribute list. Nonnumeric health
uses the maximum. Zero health removes the entity from ordinary
selectors while its saved data is still available by runtime ID.
At one health, the client gets the initial health update after the
spawn bundle. If every metadata field is at its default, the bundle
has no separate metadata packet.
Bats keep the full `BatFlags` byte. Bit zero marks a resting bat.
With AI disabled a resting bat stops below the ceiling of its current
block, while an awake bat keeps 60 percent of its vertical speed per
tick. Damage wakes a resting bat unless it is invulnerable to that hit.
While the game is frozen, tracked mobs still show the dying pose and
zero health before the next world step.

On an ordinary mob hit, the tracker sends changed velocity before
health and a second velocity update after health. A stronger hit within
ten ticks applies only the excess damage, without another push or hurt
sound. Equal and weaker hits leave health and movement unchanged.
Drowning skips the impact update.
Modern attributes and permanent modifiers
also apply to the measured scale and health consumers. Class-specific
loading remains partial. The bare summon equipment comparison checks
188 animals and monsters in a loaded column during one frozen world tick.
It counts each group before querying equipment and baby or handedness
flags. Bare pig and zombie summons report their permanent spawn-bonus
modifiers in attribute data; cold restart for these bonuses remains unverified.
In the measured frozen-world case, pig and donkey movement-speed attributes
appear on their first living frame rather than during tracker-only frames;
mounted and other mob cases remain unverified.
Wolf checks distinguish initial loaded health, the wild maximum reset and later
damage/frame clamps, including valid Owner removal. Recent
persistence checks retain supported living corpses and
resume their saved death countdown without replaying drops. Container menus and item commands now
unpack latent loot using the owning container's biome. Execute biome conditions
use the zoomed biome at their bound dimension and block position, including
local caret coordinates resolved from source rotation and feet/eyes anchors. The
same source-frame resolver now covers `if blocks`, `if items block`, `if data
block`, `store ... block`, `positioned` and `facing` caret triples, and the
direct `/setblock`, `/fill`, `/clone`, `/data`, `/item`, `/spawnpoint`,
`/setworldspawn`, `/place`, both `/fillbiome` corners, and the `/loot` spawn,
insert, replace-block, fish and mine positions. Fillbiome reports and writes the
normalized quart box for local or unaligned endpoints, including reversed
corners. No production caller still invokes the old block-position parser
directly. Local parse failures use native cursor offsets: the argument start for
mixed triples, after the caret for numeric failures and after the numeric
prefix for exponents. Measured chest/barrel
hopper automation does the same without granting later menu loot credit. Hopper
`/setblock` loads item slots and transfer cooldowns, including explicit zero and
replacement defaults, through measured menus, transfers and copied-save restarts. Player powder-snow melt,
inactive fire counters and stationary fire/soul-fire warmup have native
comparisons. Fixed-position powder freezing distinguishes supported contact from
travel into a new powder row; mixed hazards and swept paths remain partial. Creeper ignition, signed fuse/radius values and live fuse
edits preserve measured packet and countdown behavior. An observer placed
within five blocks checks both ignition sounds.
`TestCreeperSwellParity` checks the stop during the fuse and then a
separate escape from an armed creeper. It starts each countdown on the
observed swell flag. On level ground a creeper follows cell centers,
releases forward input as it starts swelling and slides to a stop.
It arms below three blocks and keeps the fuse lit through seven blocks
with a clear view. Five controlled routes match position, motion and
rotation each tick. The comparison moves the observer out of view
and levels the target’s eyes with the creeper during the slide to
isolate random head movements. Slopes, moving targets and the exact stop after
an uncontrolled escape remain open. Creeper restart checks
cover saved flags and transient swell, including native readback of Go entity
exports. Nonplayer scale changes
refresh physical bounds on living frames, with measured collision adjustment and
movement packets. Selected scaled living mounts have independent saved/live seat
checks; broader attachment and collision contexts remain partial. Each claim is scoped to the cases recorded in GOAL.md.
An axolotl starts with 6,000 ticks of air and a dolphin with 4,800.
An explicit `Air` value on `/summon` takes effect before the first
tick. A dolphin with `NoAI` returns to full air on that tick.

For horses, llamas, trader llamas, parrots, rabbits, axolotls, salmon,
tropical fish, pandas and goats, a bare `/summon` rolls the animal’s traits.
An explicit compound such as `{}` loads saved defaults instead. A
chested llama summoned this way starts with one column unless
`Strength` specifies more. Removing a panda gene or a salmon’s `type`
restores the default and updates the client.

A goat summoned with `{}` has two horns and an ordinary voice.
`HasLeftHorn`, `HasRightHorn` and `IsScreamingGoat` survive growth.
Changing the voice also changes the sounds for milking, injury and
death. Ramming and horn drops remain incomplete.

For cats, wolves, cows, pigs, chickens, frogs and zombie nautiluses,
`variant` accepts a registered short or namespaced name. The first
five also have a `sound_variant`. Removing a name or supplying an
unknown one preserves the last valid choice. A zombie nautilus
defaults to temperate and can use the warm variant.

Chested donkeys and mules have 15 cargo cells. Llamas and trader llamas
have three cells per point of strength. Saved cargo starts at slot 0,
which appears in menu slot 2 after saddle and body equipment. Removing
the chest clears its contents. Replacing the saved item list with a
command only overwrites the cells it names. The restart checks include
a saddle, a damaged tool and cargo edited on Go and reopened on vanilla.
They also cover editing the repair cost on a donkey's saddle between saves.

Tamed nautiluses and zombie nautiluses have a two-slot inventory for a
saddle and nautilus armor. Sneaking beside a tamed adult opens its
inventory. With an empty hand, another player can also board it.
With a saddle, the animal turns toward the rider’s gaze. Without one,
it keeps its heading. Players can reopen the inventory while riding.
The owner and sitting state survive a restart. Removing the owner
blocks future inventory requests.
A player riding either kind of nautilus receives Breath of the Nautilus
for 60 ticks. It renews on multiples of 40 world ticks and lasts for the
remaining duration after dismount. During a freeze the rider's timer
continues to run, so the effect can expire and return even when the
world clock stays still.
The server also reads older owner names and numeric UUID lists on
summon and live edit. An uncached name in offline mode uses its
lowercase spelling to derive the owner UUID. Horses, camels, llamas
and their relatives also read these forms. Their `Owner` and `Tame`
fields can be edited independently. Removing `Owner` clears the
reference. An explicit all-zero UUID remains in the data.

An owned wolf with no saved attributes starts at eight health points
and keeps its attribute list empty. A wild wolf records its maximum
health of eight. Removing an owner, or loading an invalid owner, sets
that base after the wolf reads its health from the supplied attributes.
Taming a wolf with a bone sets the saved base to 40. The wolf gains
up to 40 health, capped by its modified maximum. A wolf with a
permanent −4 modifier starts at 36 and keeps the modifier on reload.
`TestTameAnimalParity` follows each bone in survival and checks that
only a successful tame awards the `tamed_animal` criterion.

A stick interaction makes an untamed horse rear for 20 world ticks.
Feeding it wheat opens its mouth for 30 ticks and adds three temper points
in the tested survival interaction. These timers pause with the world.

The driver of a saddled mount can trigger a jump. Horses, donkeys and
mules rear for 20 ticks. Camels and camel husks dash after standing up.
Their ready sound plays on tick 55. A nautilus or zombie nautilus ends
its visible dash after seven ticks and sounds ready on tick 40. A silent
mount still sends the same dash or rear flag changes. The jump and
recovery sounds change underwater. These timers keep running while
a player rides the animal in a frozen world. A custom saddle works for
jumps when its `equippable` component names the saddle slot and permits
the animal. Removing that component disables the saddle.

Mount inventories use the item's slot and allowed entities for both
saddles and body gear. While ticks are frozen, the rider and nearby
viewers see changes on the next rider tick. After dismount, a change
made from beside the animal reaches viewers on the next world tick.

Swapping a stack of bottles into a brewing stand places one bottle.
If the displaced bottle fits back in the same stack, the repeated
swap leaves both slots and the menu revision unchanged.

Shift-clicking an item in a mount menu equips it when compatible, then
uses available cargo space. Matching stacks fill before empty cells.
When storage fills, the remaining items move between the hotbar and the
main inventory if there is room. Taking cargo uses the player inventory
from the last hotbar slot backwards. The stock client moved three
emeralds out of a donkey and back without any slot corrections.
The clicks and the menu contents matched on both servers.

Horses, llamas and camels try to let you off on your main-hand side.
They can step onto slabs or higher floors and try the other side if
the way is blocked. Striders look for a landing in the direction
you face and skip lava.

A survival rider on a saddled strider earns the overworld lava distance
advancement at 50 horizontal blocks. Tests check the boundary and the
separate boost with a warped fungus on a stick.

When you summon a living mount with passengers, the client sees each
parent before its riders. During a freeze they start at the summon
coordinates. The first simulation step places the riders on their seats,
including a rider on another passenger.

While the world is frozen, status effects on a player’s mount still
advance once per player tick. Hidden effects keep counting down and
infinite regeneration follows the mount’s age. Once the last rider
leaves, the mount’s effects wait for world ticks again. The regeneration
checks use piglins so passive healing by horses and camels cannot change
the measured health gain.

The frozen-world age checks follow a calf riding a second camel on a
player’s mount. They verify the ordered seats, growth metadata and
position changes through a scale adjustment and world steps. Fire and hurt
timers on the mounted animals follow player ticks through a world freeze.
Living entities load both counters as signed shorts. The cold restart test follows a cow’s
countdowns through a vanilla → Go → vanilla world transfer. Using a cow
keeps passive equine healing out of the damage check. Each living
horse, donkey, mule, llama or camel variant has a 1 in 900 chance per
living tick of recovering one health point, including with AI disabled.
A nonzero saved `DeathTime` prevents this heal even on a living animal. Pigs and blazes
also have packet checks for silent pairing and dry burns. A pig that starts
a tick with one fire tick left never lights up. A longer burn can update
its fire flag and health together.

A stock 26.2 client also rejoined a world saved with a pig partway
through a fall. Both servers retained the pig’s identity, motion and
fall distance. Three steps after AI resumed, the client saw the pig
land with five health points. On a fresh copy of the save, the first
AI reset cleared the client’s flag without repeating health or silence.
With that reset received before stepping, twelve packets matched from
pairing through impact, including the full landing velocity. The comparison
ignores assigned entity IDs and idle zero-displacement updates.

When a command teleports a living entity into another player’s view, the
new viewer first receives the last tracked position. Both viewers then
receive the move and head turn. A two-player test checks the exact
coordinates and packet order for a frozen armor stand. A separate
check follows a stationary camel and dropped item for over 8,000 player
ticks with the world frozen. The item sends its first absolute position
at tick 8,000. Both entities continue sending zero deltas every 60 ticks
unless an absolute update occupies that tick.

Command block and minecart editors accept commands up to 32,767 UTF-16
units. Minecart viewers receive the full command, including multi-byte
text, when tracking begins or the data changes. If a command exceeds
65,535 bytes in modified UTF-8, the server shows a delivery warning
with a short preview. A region save writes an empty string for that
field. An operator can still replace the live command.

Jigsaw edits send a block update and the new fields even for a repeated
value. Operator queries preserve the field order seen by a tracking
client. Generation uses the controller's facing and the selected pool
and anchor. The single-block template comparison covers all six
directions, retained jigsaws and their final blocks.

For `/test pos`, the command source receives the relative coordinates
and the executing player sees the highlight. The coordinates arrive
first when both go to one player. Disabling command feedback still
allows the highlight. Nested `/execute` commands preserve this order.
When several tests contain the target, the first controller in the
world's point-of-interest traversal provides the relative origin.
The closest controller can be a different one.

Test instance controllers retain formatted error messages during edits,
saves and transfers between servers. Both implementations read the same
three records in a vanilla to Go to vanilla world transfer. A malformed
component can end the connection. Some oversized player profile maps
instead leave the controller without a saved data field until it is
edited again.

Structure blocks can save a template, prepare a load when the dimensions
differ and place it once they match. A size scan uses the controller
as the opposite corner for one marker. With multiple matching markers
it uses their bounds. The packet checks cover all 16 action and mode
pairs, including unsuccessful requests and their feedback.

Picking a block works across rotations, waterlogging and growth stages.
For example, wheat gives seeds, a potted plant gives the plant and a
candle cake gives the cake. Picks preserve light levels, test
block modes and copper golem statue poses. A creative player can copy
the honey level from a hive or nest by requesting stored block data.
A regular pick keeps a decorated pot's four sides. Request stored data
to copy its contents, other components and pending loot. Placing a
pot uses slot zero of the held container. A pending block loot table
can hide a placed item from saves while it remains available to pick.
Standing and wall banners return their base color, name and ordered
layers with either pick mode. Placing a banner uses the held item's
name and patterns even when the block data includes its own copies.
The stored data request also copies machine timers, sensor records,
sign text and editor fields. An empty copper chest carries an explicit
empty container. Filled storage and processing blocks keep their item
slots and custom names. Picking the same filled container again selects
the existing stack, including when a stored item has contents of its own.
Selected blocks also copy lock predicates and pending loot without
opening the container. The creative slot packet accepts both components.
A key can require a component to be present, for example any custom
name. An exact name checks the text and its styling. Stack and damage
limits on the held item affect whether the key opens the container.
Tagged brewing stands, crafters and comparators keep their settings
when picked. A tagged replacement clears omitted settings, including
slot locks and timers. The crafter menu reports all nine slot settings
and the trigger state on opening.
The repeated-pick test waits for the previous item to be cleared
before it checks the next machine's contents.
Shelves, chiseled bookshelves and campfires keep up to three, six
and four items respectively. Picking with stored data also copies
shelf alignment, the last bookshelf slot used or the campfire timers.
When placing the item, its contents replace any saved `Items` list.
A stored-data pick on a placed shelf or campfire also returns the
item's retained components, including custom names, enchantments,
locks and loot. Their relative order survives live placement.
These checks cover storage, placement and save compatibility. Shelf
swaps, book interactions and cooking still need gameplay verification.

Hand placement restores copied inventories,
lock predicates, pending loot and supported machine settings. The
inventory is limited to the destination size. Hoppers keep pending loot
through picks and placement. An eligible transfer tick, direct slot access
or an authorized opening can generate the contents. Block data queries
and blocked menu attempts keep the loot sealed. If the hopper generates
its contents without moving an item, a forced save can still contain the
original table and seed. Editing a block in the same chunk saves the new
contents on the next flush. Coverage of special block records and other
access paths remains partial.

With a chest open, picking an item refreshes the player inventory
first. The chest screen then receives any changes to its player rows
on the player tick. Each window advances its own slot revisions.

Recent measured coverage includes command-block execution and editors,
command-minecart activator rails, structure-block save/load and redstone actions
with native templates, jigsaw editor/generation, test-block editors and
test-instance controller records/reset/native saves,
block-entity update coalescing, moving-piston collision timing from confirmed
player positions, measured dropped-item pushes, retracting source-base ejection of NoGravity armor stands
and NoGravity dropped items in all six directions,
container validity, chest events and ordinary main/offhand placement and consumption.
Double-click collection in an ordinary Java 26.2 chest uses live slots and
returns a full inventory view when the click carries an older menu state.
The chest comparison waits for the requested window's full slot list and
cursor after reopening a chest or returning to the player inventory. The scripted
client keeps its remote chest column loaded throughout. The ender-chest
comparison waits for the slots changed by each click, including both
ends of a quick move and the carried stack after a partial placement. In the menu
removal comparison, the observer waits for its destination chunk and
reports its position before checking the other player's spawn.

Crafting tables, anvils, smithing tables, stonecutters, grindstones,
looms, cartography tables and enchanting tables keep each player's inputs
and previews private. Walking out of range or replacing the work block
closes the screen, even with the world clock frozen. The owner gets the
original inputs back. A second player opening and closing the same
station cannot collect them. Anvils remain usable as they wear down. An anvil
remembers a name entered before the first input. Repeating the same
filtered name leaves the preview and cost alone. Switching to spectator
can still change an open preview. The original item comes back unrenamed
if the player leaves without taking the result.
The anvil name comparison checks the pickaxe in the opening screen,
on the cursor, and in the input slot before testing preview changes.

Storage menus close if you move out of reach or someone replaces the
block, even if an identical one goes back before the next tick. Turning
a block in place keeps the menu open. Replacing an ender chest closes
access without removing the player's stored items. On a forced close
the server returns the stack on your cursor and reports its new slot.

Lecterns placed with `/setblock` read their book and page. The block
state controls whether the menu opens. The stack needs a readable book
component to keep it open. Removing the book with `/data` updates the
slot and any changed page before the menu closes. Region saves keep the
book and its current page when you restart or hand the world back to
vanilla. A lectern ignores an `Items` list. If you have an older mc-go
world with books stored that way, keep a backup. Those files lack the
selected page, and loading the lectern as empty can lose the old stack
on the next save.

In the [stock client lectern check](GOAL.md#slice--survival-book-exchange-in-the-stock-client-2026-12-25),
a player wrote and signed a book on vanilla, took it from a lectern on
mc-go, then wrote and signed a second book. The second book reopened on
page two after a cold restart and again on vanilla. Taking the book put
both signed originals in the same inventory.

A Java 26.2 left click carrying an older revision also applies to the live
crafting grid or cartography table's additional-input slot, then refreshes
the menu.
Use `/recipe give` and `/recipe take` with a player name or a selector
such as `@a`. Players receive updates only for displays that change.
The success message reports the requested recipe count and the targets.
Of 1,585 built-in recipe names, 1,561 have book entries. Map cloning
has eight displays, bringing the full book to 1,568 entries.
`/execute store result` counts changed displays across players. For
example, unlocking map cloning for two new recipients returns 16.
When a player runs `/execute as @a run recipe give @s stick`, each
recipient gets their own unlock. The original sender sees each success
and other operators see the name of the player who executed that step.

On 26.2, `/reload` refreshes the recipe list, the book settings and the
known recipes, even for an empty book. The open and craftable-only
settings for crafting, smelting, blasting and smoking survive a native
player save. Unread recipes stay highlighted. Taking away the crafting
table recipe after its advancement is complete keeps it locked on rejoin.

In a [stock client check](GOAL.md#slice--crafting-and-smelting-across-world-copies-2026-12-27),
a Survival player crafted oak shelves, refueled a cooling furnace and
collected iron ingots across server restarts. Both servers showed
24 crafted shelves and 15 smelted ingots. The crafting and furnace
filters remained independent.

A partly cooked item can resume at an earlier point after a restart.
The controlled save comparison uses a flat world to isolate these changes.
In both directions, a copy opened by the other server resumes from the
stored timers. Further ticks leave those values on disk until a change
in the same chunk triggers another write.
If only the cooking, fuel and hopper timers have advanced, a forced
save preserves the previous values on disk. The timers in the open menu
keep running. Completing a smelt, changing a block in that chunk or
editing a timer with `/data` saves the current values on the next flush.
Changing a block in the neighboring chunk leaves them alone.

`/item replace block` updates the visible inventory immediately. Writing
a hopper slot, a furnace's fuel or output, or more of the same input
can leave the old contents on disk and nearby comparators unchanged.
Starting a different batch or changing a chest slot marks the chunk
for saving and wakes the affected comparators. A player changing either
machine through its menu also commits the live slots on the next save.

The 26.2 recipe book shows a ghost recipe when ingredients run short
at the crafting table or in the player's 2×2 grid. The table centers a
one-column or one-row pattern. Both menus check the full ingredient list
before placing it, even when a client asks the small grid for a larger
recipe. The resulting preview depends on what actually fits. This includes
dyeing, tipped arrows, and cloning a filled map into one to eight blanks.
Shelves need an empty row between the two rows of stripped wood. Dyeing
a bundle or shulker box its current color leaves the result slot empty.
For cake, place one milk bucket in each top-row cell. Taking the cake
leaves three empty buckets in that row.
Repairing two items of the same type in either grid uses each item's
remaining durability, plus 5% of the larger maximum rounded down. The
result takes that larger maximum and keeps curses. Both single items
need damage and maximum damage components, even for custom tools.
Shift-clicking a crafting table result merges existing stacks first,
then fills the last free hotbar slot and works backwards. If only part
of the result fits, the rest drops and the crafted statistic counts
the items that fit. With no room the ingredients stay on the table.
In either crafting grid, right-clicking the result with an empty cursor
picks up the whole output and counts half of it, rounded up, in the
crafted statistic. Merging it into a held stack counts the full output.
At the crafting table you can drag stacks across cells, double-click
to collect items, swap with the hotbar or offhand, throw ingredients
and clone stacks in Creative. Removing the last item in a cell sends
two result previews. A click from an older menu revision acts on the
current contents and sends a full update.
In either grid, a bundle on the cursor can take a crafting result only
when the whole output fits. A bundle with space for three planks leaves
a four-plank result and its log in place. Individual ingredients can
still enter the bundle a few at a time. Dyeing a filled bundle keeps its
contents. The dyed bundle can go straight into another bundle with
enough space, and a shulker box stays out.
A completely full inventory can block a recipe change in survival. If
only part of a stack merges, excess ingredients can drop at the player.
Furnaces, blast furnaces and smokers accept single, repeated and maximum
recipe requests. Changing recipes returns the old input and output, leaves
the fuel in place and refreshes cooking progress for everyone watching.
The three blocks honor saved timers, cool by two ticks when heat runs out
without a refill, and light up on ignition. Lava leaves a bucket. A wet
sponge can fill the bucket when it dries. A result with different components
blocks cooking even when the item type matches.
All 280 fuels in the default 26.2 item set work, including wooden shelves,
boats and wool carpets. Smokers and blast furnaces halve burn times,
rounding down. Custom fuel tags are outside this comparison.
An open furnace sends only changed slots and timers as cooking advances.
Each player gets an independent sequence of slot revisions, including when
joining a smelt in progress.
Adding more of the same input preserves cooking progress. Replacing it with
a different item or changing its components starts a new batch. A hopper
can insert an empty bucket from the side. A hopper below takes the result
first, then an empty or water-filled bucket if it has room.
A hopper placed before its furnace can supply fuel or ingredients for
that same tick. A hopper below a furnace can collect a new result on
the tick it finishes if the furnace runs first. Breaking and replacing
either block moves it after the one left in place.
An empty hopper that receives items from another hopper, a dropper
or a crafter normally ends the tick with seven ticks of cooldown left.
An already occupied hopper keeps its own timing. A custom delay above
eight at the moment of insertion is preserved.
A hopper can collect a whole dropped stack in one tick. A stack that
overlaps two hoppers can split between them in placement order. An
item already in the bowl can transfer before the cooldown counts down.
For pickup above the bowl, a container takes priority even when empty.
Full blocks such as glass stop pickup from above. Half slabs, beehives and
bee nests allow it.
A new hopper checks for power even when you place it against a wall.
An adjacent power source locks transfers while the cooldown continues
to count down. Removing the last source lets transfers resume.
In furnace menus you can put any stack in the input by hand. Shift-click
tries a matching cooking recipe before fuel and stops if the chosen slot
is blocked. A Shift-clicked result goes to a matching stack first, then
an empty slot starting at the right end of the hotbar. Picking up a
matching result onto the cursor requires room for the entire result.
With no ingredients, the player grid and furnace show a ghost for each
unlocked display. An empty crafting table previews crafting displays only.
The furnace output test checks XP, the smelting unlock and the crafted
count for partial pickup, quick move, collect, hotbar and offhand swaps.
Emptying a result with Shift-click also creates a zero crafted count
for air. Swapping a result into an empty hotbar slot or the offhand
records a zero increment for that product. Both affect the statistics
response and any matching scoreboard objectives.
Survival players need room to return the input. Excess output can drop.
When ingredients are missing, the menu shows the requested preview.
The choice among several suitable materials can differ across servers.
Creative inventory drops spawn the supplied stack without changing either
hand. The drop records the throwing player's UUID and increments the drop
statistics. The allowance recovers on player ticks, including while the
world is frozen.
An ordinary player throw preserves its thrower UUID in native saves.
After a restart, picking up that item can satisfy a criterion that
checks who threw it.
Ordinary main-hand use tunes a note block before held-item placement.
The tuning comparison covers an empty hand, a stick, a placeable block,
and the offhand and sneak controls. Registered playback covers measured
harp, bass and skeleton sounds, with glass obstruction and a frozen world step.
A redstone rise preserves the note and tuning stat and queues playback when
the instrument and cover permit it.
Allays can hear playable notes from both manual tuning and redstone. A glass
cover prevents the note memory from forming.
An Allay can pick up a dropped item when it holds a sample of the same type.
A carrying Allay can fly into delivery range of a remembered note or
the player who gave it the sample. Playable remembered notes have priority.
An unlocked tadpole grows into a frog on world steps. Growth preserves
the tadpole's name and position, and plays the positional grow-up sound.
Feeding an unlocked tadpole a slime ball shortens its remaining growth time.
Floor player heads can supply a stored custom note sound from a command or
from the placed item's `note_block_sound` component. Blank heads stay silent.
Named and blank floor heads survive native save handoffs in both directions.
With operator data enabled, picking a head or skull also copies its
profile, display name and note sound. A plain pick gives the base item.
Held components determine those fields on placement, including on mob
heads. Stored profiles keep valid appearance overrides when another
override is malformed. Profile lookup from remote services is untested.
A plain pick on a nest or hive returns its base item. Operator data
picks also copy honey, individual occupants, the saved flower position
and retained components. A placed item's occupant list takes precedence
over any list inside its block entity data. Malformed saved occupants
are skipped individually. Flower positions use the first three numeric
coordinates. Both block types survive a native world handoff.
Occupant timers advance in ticking chunks. Bees wait for a clear
entrance and, in the Overworld, for daylight and dry weather. A bee
bringing nectar back raises the honey level on its scheduled exit.
Nearby fire can force bees out at night or through a blocked entrance.
Other stored entity types stay in the hive.
Tree features such as `super_birch_bees` and `fancy_oak_bees` can
place a south-facing nest with a clear exit. Each generated nest
starts with two or three occupants and individual stay timers.
Either empty hand can extinguish a lit candle while preserving the stack's
candle count. An occupied hand retains its usual item interaction.
A candle cake can be extinguished with an upper empty-hand hit. A hungry
player can take its first bite, which drops the candle and leaves bitten cake.
Ordinary cake advances by one slice and disappears after the last bite.
Using a candle on an untouched cake makes an unlit candle cake.
Boat placement checks the remaining slice of a partly eaten cake.
Opening a written book resolves literal content, tested player selectors,
scoreboard references and supported NBT text on first use. NBT sources include
command storage, the opening player, selected entities and existing chests
at absolute or relative positions. Values from multiple entities follow
selector order and use an authored separator or a comma and space. Player
selectors preserve team-decorated names and custom separators.
Successful resolution sends the held-slot update before the book screen.
With a chest menu open, the selected hotbar book updates that menu's slot.
An oversized expansion keeps the original pages and refreshes the slot after opening.
Book edits update the visible hotbar slot in a chest or crafting screen.
An offhand edit waits until the chest closes. A lectern hides the whole
hotbar. Repeating the same pages leaves the menu revision unchanged.
Removing `writable_book_content` from a writable book disables edits and
signing. A lectern containing that book closes immediately. An empty list
of pages retains the normal editing behavior.
A book can hold 100 pages of up to 1,024 UTF-16 units each and a title
of up to 32 units. Drafts, signatures and explicit removal of the writable
component survive a native save exchange with the official server.
Placing a written book in a lectern resolves fixed scores at placement.
Self selectors and wildcard scores have an empty result there.
The lectern menu exposes a single book slot and uses its take button to
return the book to the player's inventory.
New entities receive random version 4 UUIDs. Reusing a runtime entity
number after restart leaves a restored mob's identity intact. Existing
duplicate UUIDs in old saves are not automatically repaired.

Dying mobs continue to obstruct block placement until their actual removal.
The tested dying pig also remains visible to nearby and newly arriving observers
until its 20-tick retirement; other dying-entity tracking cases remain partial.
Current player bounds refresh on player frames or pose changes; hypothetical
pose-fit dimensions use live attributes. Settled scale requires player ticks.
Embedded dropped items now move with collision bypass, gravity-before-escape
ordering and float drag in measured single-exit chambers. Partial-shape escape
selection remains in progress. XP-orb escape uses precise shape overlap and
full-cube escape candidates, with measured first-tick movement and damping;
fluids and broader trajectories remain partial. Nearby XP pickup now follows
player ticks during world freeze and emits the client collect animation.
Players can also collect dropped items while the world is frozen.
The pickup delay only counts down when the world steps. If just four
stones fit in a Survival inventory, six of a ten-stone drop stay on
the ground.
A recent player hit can earn XP when a mob dies. Rewards account for the
victim's species, age, cube size and remaining equipment. A new award
splits into orb values. If a nearby orb of the same value passes the ID
check, it gains another payout and its age resets. Body armor can add XP
when retained. Saddles don't add XP.
Mob equipment drop chances save only the slots that differ from 8.5%.
You can edit or clear them with `/data`. Equipping a patrol captain
with its banner sets a guaranteed helmet drop. Setting the leader flag
alone leaves the helmet chance unchanged.
On 26.2 a ground item pickup updates the active player or chest menu
between the collect animation and item removal. If only part fits,
the remaining items stay on the ground. Pickups respect custom stack
limits. A drop of three fresh iron swords fills three slots. If all
three arrive in one drop with damage already on them, they go into
one empty slot together.

When two players can reach the same drop, the first eligible connection
gets the first chance to take it. The second player can pick up what
remains. This order holds even if the first connection finishes login
last. Pickup order across section boundaries remains unverified.
Measured contact
physics now preserves tiny free movement, clips near-plane contacts and retains
slime bounce support when collision leaves a small gap above the surface.
For the tested dry, targetless slime and magma cube hops, movement input now
alternates between goal-selector frames and coasting frames while the body is
airborne. Both hop tests confirm that the two spawn columns are ticking
before counting the first movement step. Fluid transitions and exact
randomized jump delays remain unverified.
Invalid hand values in protocol 776 item-use packets disconnect without
item actions. During terrain loading, a malformed block-use packet still
disconnects the player. An early valid block use is discarded without
an acknowledgment.
Player movement, item use, digging, dropping items and swapping hands wait
for an empty Player Loaded report or the terrain grace period. The grace
counts admitted player frames during world freeze. Spectators cannot drop
items or swap hands. On protocol 776, spectator clicks in the active
inventory or chest return a fresh snapshot without moving stacks. The
lectern page and take buttons leave the book and inventory untouched.
When a survival player takes a written book from page two, the lectern
clears its book slot, resets the page and closes before the player
receives the book in the hotbar. Other menu-specific property updates
need further comparison.
On protocol 776, picking or right-clicking an entity requires the nearest
point of its hitbox to be closer than the effective entity interaction
range plus three blocks. That gives Survival a six-block limit and Creative
an eight-block limit by default. The border blocks right-clicks on entities
outside it. A nearby entity across the border can still be picked.

Spectator camera selection on protocol 776 also waits for terrain
readiness and checks the target's distance against entity interaction
range plus three blocks. It checks the target's block against the live
world border and skips targets such as other spectators, dropped items
and marker armor stands. An invisible ordinary armor stand remains
selectable. A successful selection sends the position correction before
the camera target. Dragon parts and custom projectile tags need further
comparison.
Protocol 776 closes the connection with a typed Play disconnect if the
Player Loaded or Client Tick End report contains trailing data.
An ordinary same-dimension death respawn begins a fresh grace period.
Protocol 776 Swing sends hand animations to observers tracking the player.
Repeat timing accounts for Haste, Conduit Power and Mining Fatigue.
The held item supplies the base duration. Custom swing animation additions
and removals survive creative slot updates and player saves.
Placing a sign with either hand opens the front editor. Creative operators
can restore text and wax from a matching `block_entity_data` item component.
If applying the data changes the block entity, placement skips the editor.
Commands accept direct and quoted SNBT compounds for this component.
Applying other block entity types on placement remains incomplete.
Clicking an existing sign opens the side visible from the player’s position. An
editor can write either side once. Recognized section-sign formatting
codes are removed. Waxing the sign blocks further edits. A world tick
releases an editor beyond block interaction range plus four blocks.

A sign can keep different ordinary and filtered lines on each side.
Dyes and both ink sacs use the clicking player's text filter. When
that version is blank, the main hand opens the editor. Honeycomb
still waxes the sign. Editing a side replaces its two text versions
and preserves the opposite side. Each new line keeps the style of
the text the editor saw, including its color and emphasis. Translation
and keybind lines prevent opening the editor on that side. Ordinary
strings that look like formatting instructions still display literally.

Selected-hand interactions include signs, hive harvesting, ignition, growth,
end items and disc insertion. Jukebox command, disk and interaction paths share
typed records with measured component, count/default and playback-clock
preservation. Paired ejection sends STOP before the item spawn. Arbitrary
component patches and custom song overrides remain in progress.
Empty, fluid and mob buckets share the measured use path: cod, salmon, pufferfish,
tropical fish, axolotl and tadpole buckets place water and release the mob at that
cell, from a player's use or a dispenser, leaving the measured empty-bucket result.
Water replacing a flower honors the `minecraft:block_drops` game rule.
A caught bucket carries its mob's health and spawn flags into the release, with
its custom name as a separate component. The tested named tadpoles retain their
age and age-lock state through pickup and release, including an explicit false
lock; unlocked age advances on the measured world steps. The tested named baby
axolotls likewise retain age and lock, baby metadata and their smaller bounding
box through pickup and release. One near-adult named axolotl also grows after
release, with adult metadata and a larger box.
Cod checks cover literal and selected styled, translated, nested and list names,
including explicit empty names, formatting flags, integer and selected
RGBA-vector shadow colors, font and click/hover events, keybinds, translation
fallbacks, selector, score and NBT contents, and mixed or nested siblings,
through pickup and release; the cases include both hands. Tested numeric style
flags normalize zero to false and nonzero values to true, with explicit false
retained and unrelated item-hover custom data unchanged. A short-valued flag
also survives item and creative-slot ingress; a caught bucket with short, double
and long flags survives a chest save and cold restart. Item commands reject
tested nonnumeric formatting flags; the tested creative-slot flag disconnects
creative players but is ignored in survival. Entity NBT loading keeps the tested
partial name without invalid root or sibling flags through pickup, release and
a chest save/restart. An invalid flag in the tested NBT-content separator is
omitted, while unrelated item-hover custom data remains untouched. Other
malformed flag combinations and nonfinite numeric flags remain unverified.
Tested shadow values accept numeric scalars, mixed numeric vectors and numeric
arrays; invalid vectors report component errors rather than crashing the server.
Creative-slot failures and entity-name partial results differ as on the tested
native paths. Mixed SNBT values in unrelated item-hover custom data retain their
typed wire values instead of being rejected as malformed shadows. Other shadow
inputs and mixed-list consumers remain unverified.
The tested NBT-content
`interpret` flag instead omits false as its default and serializes true as a
boolean byte. A tested shadow vector inside show-text, show-entity and show-item
hover names is also retained; an
item hover's separate custom data remains unchanged. The tested item-hover IDs
and component keys also receive their default namespace, including a removal key.
Bare font and entity-hover IDs in the tested names are likewise normalized,
while an explicitly namespaced font is retained. An explicit empty namespace
also defaults to `minecraft` in these tested font and hover fields. Item
commands reject the tested malformed or non-string font identifiers without
replacing the held item, but accept an empty font path. An invalid font in the
tested NBT-content separator is omitted; unrelated item-hover custom data is
left intact. The tested invalid creative-slot font disconnects creative players
and is ignored in survival. Entity NBT loading instead keeps the tested partial
name without invalid root or sibling fonts through cod pickup, release and a
chest save/restart.
Other invalid-font combinations remain unverified.
The tested hexadecimal RGB styles are normalized to six uppercase digits in
cod names, sibling text and item-hover names, while named colors and unrelated
item custom data remain unchanged. One hexadecimal name also survives item and
creative-slot ingress, and a caught cod bucket survives chest save and cold
restart. Item commands reject the tested invalid color names, values, ranges
and non-string colors without replacing the held item; invalid colors in an
NBT-content separator are omitted and unrelated custom data remains unchanged.
The tested invalid creative-slot color disconnects creative players but is
ignored in survival. Entity NBT loading instead retains the tested partial name
without invalid root or sibling colors; that name survives cod pickup, release
and a chest save/restart. Other malformed color paths remain unverified.
The same vector is normalized in the tested tellraw, title and bossbar command
components, including item-hover name and lore examples.
The tested entity display names retain formatting while removing root and sibling
click actions without removing them from the stored bucket name. The tested
keybind, fallback and unresolved selector names also compare correctly against
the rendered name in an anvil. For the tested translated bucket names, invalid
format arguments or escapes leave the whole translation pattern unexpanded;
valid indexed, sequential, percent and selected numeric substitutions still
render. An explicitly empty translation key retains its fallback and arguments,
including in the tested nested anvil names and bossbar replies. A cod name with
an empty key also survives pickup and player release. Tested empty translation
argument lists are omitted from saved names, unlike empty sibling lists: the
tested item commands reject the latter without replacing the existing item,
including in selector separators and entity- and item-hover names. The tested
invalid NBT-content separator is instead omitted, including on a caught and
released cod. The tested item commands also reject an empty component list,
including nested examples, while retaining empty item-hover lore. In creative,
the tested empty component or sibling list causes a packet-decode disconnect;
the same packets in survival leave the held item unchanged. An empty
NBT-content separator is omitted on item/creative ingress and cod pickup/release.
Other malformed-component paths are not fully validated. Tested
command-SNBT negative floating zero becomes positive zero, even inside unrelated
item-hover custom data. Mixed structured names also survive pickup and release
for pufferfish and for small, medium and large salmon. Salmon
size is retained as a separate component through
those catches, item commands, creative slots, player and dispenser release; small
and large named buckets also retain it through anvil renaming. Named axolotls of
all five variants preserve their separate variant component through pickup and
player release; command and creative-slot ingress are checked for the Lucy and
blue variants. Selected named tropical fish retain pattern and both colors as
independent components through pickup and player release. Command and creative-slot
inputs retain each tested component independently; absent components use the
spawned fish's variant.
Catching a cod preserves its health, `NoAI` and `Silent` in the bucket.
Releasing it places water and a new fish with those values and `FromBucket`.
Anvil renames preserve bucket data and replace or clear the name as measured.
Creative pickup uses a free hotbar slot before the main inventory, even when an
identical named cod bucket is already held; with full storage it removes the fish
without dropping the bucket and keeps the water bucket. A caught empty-named cod
bucket and command-created styled cod and large salmon buckets retain their
names and data through a chest save, cold restart and player release. Other
component shapes, fish names and variants, restart paths and broader
duplicate-bucket cases remain partial or unverified.
Literal entity names now retain their exact text in entity NBT, including spaces
and JSON-looking strings; the tested structured-name form stays a compound.
Axes, shovels, hoes and honeycomb support measured selected-hand transformations,
costs and effect recipients. Copper chest menus preserve named cargo and stay
usable while another player waxes or scrapes the same live chest. Mixed copper
double-chest variants, arbitrary item overrides and styled names remain partial.
`/clear` takes items from the hotbar before main storage, then checks
worn gear, the offhand, crafting inputs and the cursor. Even counting items
or finding no match refreshes the crafting result. During a trade, commands
update visible storage in the merchant window. Changes to hidden equipment
appear when the window closes.
Item commands retain the order of custom data, name, damage and repair cost
on the wire. A chest uses the saved compound’s key order for the tested
swords and named fish buckets. Reordering components leaves stack matching
unchanged.
A bundle in either hand keeps emptying when the player changes the selected
entry. Each ejection advances the inventory revision.
The selection packet accepts `-1` to clear the entry. Lower indices
trigger a packet decoding disconnect.
Extracting an entry from a hotbar or chest bundle and putting it back
uses the client’s cursor prediction. Stale clicks return the updated
contents. Component hashes and other menu types have partial coverage.
Picking up a bundle from a chest clears its selection. Hotbar swaps and
shift-clicking it into the player inventory retain the selected entry.
Selection from the player rows of a trading screen survives closing the
screen. Selecting a furnace input leaves its cooking time unchanged.
Reopening a chest preserves the selected entry. Another viewer can take
that entry or clear the selection by choosing it again. Changes to the
shared slots leave the other player’s cursor alone.
When the cursor holds the bundle, a correct prediction can suppress
the destination slot, the empty bundle on the cursor, or both. The
player inventory still sends its crafting result first.
Ordinary melee reaches the same distance as entity interaction and accepts
a hit exactly at the limit. A larger player presents a wider target.
Attacks check the block containing the target
against the world border. After a dimension transfer, entity IDs from
the previous dimension cannot be used to equip or attack targets there.
Targeting yourself, an arrow, a spectral arrow or a trident with a sword
inside the world border and in range triggers an invalid-attack disconnect.
A small fireball starting inside a player or villager can hit a second
target farther along its path. Two wind charges traveling together no
longer deflect each other. A punched fireball follows the player's aim. The deflection comparison
checks motion and acceleration after the client receives the flight path's
chunks. Tracking during the initial chunk stream remains unverified.

`TestProjectileDeflectHitsParity` waits for all eight lane columns
before launching the projectiles. The test checks who owns the
redirected fireball, which entities disappear, and whether the
border reverses the arrow.

Arrows, spectral arrows and tridents now rebound from the face of
a fireball. They start moving away on the following step. A live
shooter supplies the new direction. An unresolved owner UUID can
transfer even when there is no aim to copy. An ordinary wind charge
must have ticked five times before a hit changes its aim. A breeze
wind charge can turn immediately. Both can stop and reverse an
incoming arrow during those first ticks.

An arrow striking a living target uses its speed before drag.
Knockback follows its flight even if its owner is off to one side.
When the shot starts inside one target, it can still hit the next
one in line. A trident deals eight points before armor and bounces
away. It can then lodge in a block without hurting another target.
`DealtDamage` records that state. A trident embedded for six ticks
also becomes spent, independent of its saved lifetime.

A piercing arrow with level one can hit two distinct targets.
It keeps flying until it hits a block or reaches a third target.
Raising the level in flight lets it hit more targets. Moving the
same arrow back along the line does not let it hit earlier targets
again. A rejected hit reverses the velocity used for later hits
within that step. A trident still damages just one target.

A stray’s arrow applies 600 ticks of slowness and a bogged’s arrow
applies 100 ticks of poison. Players see the arrow tint at spawn and
on the first tracking update. Plain skeleton arrows carry neither tint
nor effect. Bow attacks respect the shooter’s movement speed attribute.

Ordinary arrows stay visible on a mob after a hit. The first arrow
starts a 580-tick countdown on the next living tick. Later hits leave
that countdown running. After each removal, the number of remaining
arrows determines the next wait. Piercing shots and tridents leave
no visible arrows.

A player hit by an arrow receives their health update before the
shared health and visible arrow count. A new observer sees the current
count immediately. A player’s countdown advances on player ticks even
when the world is frozen. Respawning clears it.

A spectral arrow gives a villager 200 ticks of Glowing by default.
`Duration` sets the length in ticks. A value of −1 lasts indefinitely.
Zero and other negative values last through the impact update and
expire on the next living tick. A permanent `Glowing` tag keeps the
outline after the particles disappear. A stronger effect can hide a
longer one, whose remaining duration continues to decrease.

A player hit by a spectral arrow receives the effect before the
health update. Other players see the outline and particles while
the effect lasts. Durations of one tick, zero or less than −1 end
before the first shared outline update. Players continue to lose
effect time while the world is frozen.

A fast wind charge can hit a player, mob or large fireball between
ticks. The burst starts at the first face it enters before a wall.
A charge starting inside one target can still strike another farther
along its path. A direct hit pushes along the shot as well as away
from the burst. A spectator lets it pass through.

Thrown items, spit, fireballs, wither skulls and shulker bullets
keep an absent shooter’s UUID. Editing `Owner` changes who gets
credit for later hits. A minecart can own a fireball, but only a
living shooter gets credit for the blast. A lethal skull hit heals
its living shooter by up to five health points. Spit can hit one
target per tick and continue through to another on the next tick.

`TestThrownHitParity` waits for all three columns of the firing
range. It checks the return teleport after a pearl hit and confirms
that the last villager is visible before summoning the shulker bullet.

A summoned egg, snowball, pearl, bottle, potion or fireball carries
one item. Use `Item` to change the stack, including its potion
contents. Removing it or giving an unknown item restores the
default. A fireball’s default is a fire charge.

A wind charge keeps its shooter’s UUID even while that player or mob
is absent. The initial packet gives the live shooter’s ID when one is
available. A charge can cross its shooter safely until their collision
boxes separate far enough. A returning charge can then hit the shooter.
Editing `Owner`, `LeftOwner` or `HasBeenShot` changes the live charge.

Both kinds of wind charge can resume flight from a native world save.
A charge waits for its column to load. The save keeps the shooter’s
UUID, launch flags, position, velocity and acceleration. A charge
removed after loading stays gone on the next restart.

Throwing a wind charge from either hand launches it at eye level.
Crouching and the player’s scale change that height. It carries the
thrower’s horizontal movement and, while airborne, vertical movement.
It keeps its speed in open air. A charge summoned without an explicit
power still accelerates.

A dispenser launches a wind charge from the center of the neighboring
block after four ticks. It spends one charge and plays the launch and
smoke events. A solid block in that space makes the charge burst and
disappear in the same tick.

Dispensers aim arrows, eggs, snowballs, bottles, potions, fire charges
and fireworks along the selected face. Bottles and potions launch
faster and with less spread than eggs. Rockets leave just beyond the
face, while fire charges start in the next block. A dispensed arrow
can be picked up, including the tipped and spectral types.

Both kinds of wind charge burst when leaving the world border. The
minimum edge is inside and the maximum edge is outside. A shot that
starts beyond an edge can fly back in. A wall on the way out can
change the height of the burst.

Arrows, spectral arrows and tridents bounce at the world border. A
shaft can slip past the edge of a fence or between iron bars. When it
strikes a solid face, it stops just short of the face and records the
block state. Removing its support releases it. Starting inside a solid
shape stops the shaft in place without the usual seven-tick shake.

A fast arrow or trident can cross powder snow between ticks. The
server counts contact along the flight path, including diagonal
crossings. A shaft lodged next to snow keeps collecting frozen ticks
while its body touches the snow, up to 140.

Thrown items, llama spit, fireballs, wither skulls and shulker bullets
hit the world border on the way out. They can travel back in from
outside. Partial blocks stop a shot only where their shapes block
the flight path. A nearby egg or snowball breaks visibly before it
disappears. Experience orbs emerge a quarter block along the impact
normal. Untargeted shulker bullets fall as they fly and show the
hit effect at the end of the movement step.

A shot that passes through several mobs in one tick hits the first
body it enters. It can leave a mob that enclosed its starting point
and hit one farther ahead. A dragon fireball can center its breath
cloud on a nearby mob while the splash marks the actual impact.
An explicit zero-power fireball can hurt the mob it strikes without
damaging its neighbors.

Both kinds of wind charge account for solid and partial cover when
pushing players and mobs. The push uses the target’s size, eye height
and explosion knockback resistance. A wall can stop the entire push.
A player inside the radius still receives the zero vector in the blast
packet. An unaffected player outside the radius receives no vector.

Fireballs, wither skulls and both kinds of wind charge preserve explicit
zero and negative acceleration. A float tag keeps its precision when
read back as a double. Removing `acceleration_power` restores 0.1.
Editing power alone leaves the client’s velocity unchanged. The next
velocity update carries the current power in the same packet bundle.

The server reads the first three numeric entries of an entity’s
`Motion` value. A short list or a nonnumeric component resets the
whole vector. A component outside −10 to 10 resets only that axis.
The spawn packet uses the full velocity before packing it for the
client, including very small launches and fast throws.

Eggs, snowballs, pearls, experience bottles and potions apply gravity
and drag before moving. Arrows, tridents and llama spit move first.
An arrow summoned without `Motion` starts at rest. Summoned projectiles
use the supplied `Rotation` as their initial heading. A projectile
starting in water uses air drag on its first tick. On later ticks,
water drag depends on the previous tick’s final position.

When an ender pearl has a non-player owner in the same dimension,
the owner moves to the pearl’s position at the start of the impact
tick. The move resets fall distance and preserves velocity. The owner
takes no teleport damage. This includes items, vehicles and other
projectiles.

For continuously tracked arrows, movement updates follow a 20-frame
interval. A world freeze stops travel while the tracking clock keeps
running. If the relative displacement exceeds the packet’s signed
16-bit range, the full correction includes position, velocity and rotation.

Player melee damage combines attack-damage overrides and modifiers with
generated weapon values, including measured copper weapons. Attack speed also
uses player overrides and modifiers, with zero-speed and default-delay controls.
Generated main-hand damage/speed modifiers now participate in attribute queries
and are reapplied to retained weapons after respawn.
Explicit removal survives an identical stack rewrite; renaming or re-equipping
reapplies them. Attack-speed updates reach the owner and tracked observers.
The `/item` command checks the item's effective `equippable` slot for
chest, legs, feet, body and saddle on players and mobs. It accepts overrides
regardless of the allowed-entity filter. The hands and head accept
arbitrary items. Removing the component blocks placement in the
restricted slots.

Armor stands reject body gear and saddles. Some mounts also check age
or taming. For example, an untamed donkey rejects a saddle, while an
adult camel can take one. A sulfur cube accepts a swallowable block in
its body slot even without an `equippable` component. Overriding the
block's slot to feet or saddle does not move it there.

The `armor.body` slot accepts wolf, horse and nautilus armor, wool carpets
and harnesses by default. Both `armor.body` and `saddle` are absent from
the inventory screen. Nearby players see equipment
updates, including changes in stack count. Both slots persist under
`equipment` in the native player file.
The two-player test waits for the new observer's play-time counter
to start before checking those updates.
The selected main-hand stack stays in `Inventory`. If it is the only
equipped item, the player file and entity query include an empty
`equipment` compound. Commands also expose the stack as `SelectedItem`.
Selecting an empty slot removes both fields when no other gear remains.

Item commands and creative inventory updates preserve
`minecraft:equippable`, including explicit removal, equipment sounds,
asset and overlay IDs, entity filters and behavior flags. An empty list
of allowed entities and an omitted filter remain distinct. The server
compares overrides with the 84 equipment defaults and omits unchanged
values from saved and network items. Support for individual actions is
tracked separately. To regenerate these defaults and the registry tables,
run `go run ./tools/genregistries` with the official reports in
`vanilla/reports` or the default `vanilla/generated/reports` directory.
The generator also records which item IDs have each component by default.
It requires all item reports for the selected registry.

`/damage` accepts absolute, relative (`~`) and local (`^`) source
positions after `at`. For example, `/execute anchored eyes run damage @s 1
generic at ^ ^ ^1` places the source one block in front of the executor's
eyes. Attach an entity source with `by` and a separate cause with `from`.
During the damage cooldown, a weaker or equal repeat fails. A stronger
hit succeeds and applies only the difference. A hit fully covered by
absorption can still succeed. Use `execute store success` to test the
outcome. A successful `/damage` returns one regardless of health lost.

Nearby players hear a hurt sound at the victim's feet. The victim's
client plays its own sound from the damage event. Drowning, fire,
freezing and sweet berry bushes have distinct sounds. A lethal hit
plays the death sound.

Slimes, magma cubes and sulfur cubes use different hurt and death
sounds at their smallest size. Volume grows by 0.4 per size unit.
Slimes and magma cubes use the hostile sound category. Sulfur cubes
use the neutral category.

The player damage rules apply to environmental hits and `/damage`.
Set `/gamerule minecraft:fall_damage false` to prevent damage from
falls, ender pearls and stalagmites. A landing still counts toward the
fall distance statistic. A gliding collision with a wall can still hurt.
`fire_damage`, `drowning_damage` and `freeze_damage` likewise follow the
corresponding damage types. These rules leave hits on mobs unchanged.

Gliding works from either hand or any of the six other equipment slots
when the item has `glider` and the matching `equippable` slot. For example,
`/item replace entity @s armor.chest with iron_chestplate[glider={}]`
allows gliding in an iron chestplate. Use `elytra[!glider]` to remove
that ability. In Survival, one eligible item takes wear every 20 player
ticks. An item with one durability point left can no longer sustain a glide.
Creative flight blocks a glide start. Gliding distance includes vertical
movement. After you switch to creative flight, horizontal movement
counts toward flight distance. Nearby players see one combined
update for glide, crouch and sprint inputs sent in the same tracking
interval. If a glider wears out, they see the worn item first, then the
player return to a standing pose. Water touching the player's body can
block deployment even when the block at the feet is dry. The height of
the water surface matters. A ladder can end a new glide before the
player changes pose.

While gliding, use a firework rocket in the air to boost. A block click
alone leaves it in your hand. A boost starts the rocket's configured
cooldown, including in Creative. A launch from a block waits for any
active cooldown to expire and leaves the item ready for the next launch.
Creative players keep their rockets. A rocket starting inside a creature
can fly out without hitting it. An angled rocket with no explosion
stays against a wall until its fuse runs out. A rocket with a star
explodes on impact. During a boost the rocket follows your preferred
arm, switching sides when only the offhand holds a rocket. The pilot and
nearby observers see movement relative to the last tracked position. Large
jumps use a position correction that includes the rocket's velocity.
`/data get` exposes its flight time, fuse, stack and projectile owner.
A saved rocket resumes its flight when its column becomes active. Its
owner and remaining fuse survive a restart. A boost ends when the server
stops because the save has no link to the boosted player. Rocket passenger
trees and stacks that cannot round-trip stay on disk as opaque records.

In the [stock client flight check](GOAL.md#slice--survival-gliding-across-server-restarts-2026-12-26),
the same Survival player flew with a custom chest item on both servers.
After restarting mc-go and moving the save back to vanilla, the Statistics
screen showed 473.33 m by Elytra and four rocket uses. The chest item
retained its components and 15 points of wear.

While gliding, impact checks use the latest
reported position and current velocity. A player who sends no movement
can hit a wall within one tick's reach. A distant wall stays out of reach.

In 26.2 creative inventory packets, each added component has its own byte
limit. The server skips padding within that limit and rejects truncated
fields. When a type occurs more than once, the last value or removal wins.
An unknown equipment slot number selects the main hand. An unknown entity
type tag causes a disconnect.

The `weapon` component controls wear on a landed melee hit. For example,
`/give @s iron_sword[weapon={item_damage_per_attack:4}]` spends four
durability points per hit. A cost of zero still counts a weapon use.
`[!weapon]` removes both the cost and that use. The server preserves
`disable_blocking_for_seconds` in slots and saves. The effect of this
value on a blocking player remains unverified.

Item commands and creative slots recognize `max_stack_size`,
`max_damage`, `damage` and `unbreakable`. For example,
`/item replace entity @s weapon.mainhand with stick[max_stack_size=1,max_damage=12,damage=0,weapon={}]`
creates a stick that wears by one point per successful hit. Both damage
components must be present for wear. `[!damage]` removes a sword's initial
zero, and `[unbreakable={}]` prevents wear without removing either value.
Removing `max_stack_size` gives a limit of one. Commands reject a maximum
damage value on a stackable item. Creative slots accept that combination
and enforce the supplied count limit. A nonempty count above 99 causes
a disconnect. A positive count with air clears the slot.

Armor slots use the equipped item's `damage_on_hurt` setting. A custom
wearable can lose durability without adding defense. A falling anvil,
block or stalactite wears a helmet first and then applies the regular
armor wear. Each affected slot shows one final update after any breaks.

`/item modify entity @s weapon.mainhand {function:"set_damage",damage:0.8}`
sets the fraction of durability left. On a 250-use iron sword this leaves
49 points of damage after single-precision rounding. With `add:true` the
fraction is added to the remaining durability. The same modifier on
`/item replace ... from` changes the copy. An empty conditions list
allows the modifier to run. A successful edit that leaves the item
unchanged keeps its slot revision.

`/item modify entity @s weapon.mainhand {function:"set_count",count:3,add:true}`
adds three items. A list of modifiers applies in order and the final
stack respects the item's stack limit. A direct `limit_count` value
sets an exact count. A range such as `limit:{min:3,max:8}` leaves
counts inside the range alone. A count of zero clears the slot. On
a chest, a second in-place edit can raise the count again until the
slot is replaced or reloaded. Copying the empty slot yields air.

Count and damage modifiers accept constants, uniform ranges, binomial
providers, sums, scores and command storage. A score with `target:"this"`
belongs to the command executor, including when copying from a block.
Storage paths need a single numeric match. An absent value or multiple
matches give zero. A nested `sequence` applies its functions in order
before the final stack limit. Conditions include random chance, inversion,
groups, `value_check` and `entity_scores`. A score condition needs an
existing score for each objective, even if the range includes zero.
`execute as` changes the holder for `this`. `execute at` changes the
location and keeps the holder.

An item command has no enchantment level. Reading one fails at the
point of use. A skipped condition can prevent that lookup. Failed
edits to a player slot or a copy leave the destination alone. An
in-place block edit can retain earlier changes even if a later
operation fails. A count above 99 is omitted from the block's NBT
item list until a live edit restores it to the encodable range.
An `environment_attribute` number provider reads the command's
dimension, clock, weather and biome cell. Seventeen of the 48 built-in
attributes yield numbers. For example, the gameplay sky light level
rounds up to 15 at tick 52 on a clear morning. The visual light factor
uses a separate timeline. A color or a boolean produces a conversion
error, and an unknown key produces a registry error.
Other providers and conditions remain incomplete.

Repair cost zero uses the item's default. Explicit removal with
`[!repair_cost]` survives inventory transfers and native player saves.
An anvil or grindstone writes a fresh repair cost when it produces an
item. The client can predict a removed component independently of other
changes on the same stack.

Default head, chest, leg, foot and body armor modifiers also use the canonical
attribute map, including zero toughness entries and slot restrictions. Armor
and toughness reduce damage without counting equipped items twice; retained
armor reapplies after respawn. Soul Speed boots update movement speed and
efficiency for the wearer and nearby observers. Sprint jumps use the
destination block’s speed factor and the takeoff movement efficiency.
Player knockback uses effective resistance,
including command modifiers and explicit removal of equipped modifiers.
Direct player melee carries the target’s travel velocity into the hit.
Observers receive changes to the underlying velocity when the hit lands.
Airborne mobs retain vertical velocity through direct melee and sword sweeps.
Ordinary mob damage and melee pushes use effective resistance and generated
species defaults. Mace waves use effective mob resistance, measured heavy-fall
strength and fixed additive lift. Spear pushes use effective mob resistance.
Held spear use tracks either hand and stops on release, swap or replacement.
The two-player spear replay checks that frozen player frames advance use,
while the contact cooldown advances with world ticks.
Main-hand spear jabs check charge, reach, walls and player eligibility.
When a spear is selected, the ordinary targeted Attack packet does no damage.
After respawn, targeted attacks have no effect until the player reports
terrain loaded or the loading grace period ends. This also applies to
the disconnect for attacking oneself.
Measured kinetic damage uses the raw attack-damage base and sampled target
displacement. Mounted wooden-spear controls and ordinary NPC boat dismounts are pinned,
including seat placement, blocked escape and cooldown/invulnerability behavior. Pig, minecart and boat exits
check partial floors and neighboring collision shapes. Other mounts,
arbitrary item attribute components, player smash
motion and broader mob consumers remain partial.
Scoreboard objective and score updates reach connected players only while the
objective is displayed. First display sends the objective and score snapshot;
slot changes and score resets follow measured packet behavior. Joining players
receive visible objectives and scores without rebroadcasting them to existing
viewers. Scoreboard commands expose measured numeric results to execute-store,
including multi-target sums, successful zero values and runtime failures.
Scoreboard persistence remains separate work.
Measured team-list replies stay with the command issuer, and team mutations
relay the issuer's pre-command display name to other operators. This is checked
for the tested unsigned and signed command packets; broader command-source
rebinding remains separate work.
Attribute getters supply scaled integer results to `execute store` while keeping
feedback unscaled; successful zero values and runtime failures retain distinct
execution status. Effective attribute queries use generated registry ranges;
raw base/modifier queries preserve their values. Broader equipment projection
and physical attribute consumers remain partial.
The [attribute supplier table](tools/genattrs/README.md) includes inherited
bases for all 93 living types in 26.2. Armor stands report a default
movement speed of 0.7 to viewers. Camels and camel husks use a safe fall
distance of six blocks and a fall damage multiplier of 0.5.
An untouched living entity reports an empty `attributes` list. Setting a
base for the first time creates an entry even at its default. Repeating
that value sends no further update to viewers. Resetting an untouched base
leaves the list empty. Removing a missing modifier can create the entry.
Dry mob travel applies the current velocity before gravity and drag prepare
the next tick. `NoGravity` preserves carried motion. A native world save
keeps the remaining motion and distance fallen. A falling pig has resumed
across vanilla, Go and vanilla again and landed on the expected tick.
The checks cover stone, hay and honey with custom damage thresholds.
Living mobs kick up block particles when a fall exceeds their safe distance
by at least one whole block before the last downward move. A cushioned or
immune landing can still produce particles. Bottom slabs stop a fall at
half height. When a taller neighbor supports the mob, its surface supplies
the impact block and the particle position follows that block’s edge.
Jump Boost from `/effect give` raises the safe distance. Loading an effect
record alone leaves the attribute unchanged.
Successful armor stand equipment swaps show the acting player a swing
of the hand used. Reaching into an empty slot with an empty hand leaves
both the animation and the equipment unchanged.

Armor stands read and save all six `Pose` rotations and `NoBasePlate`.
Each angle wraps at 360 degrees. Setting a limb to its default omits
it from saved data. To reset every limb, use
`/data modify entity @e[type=armor_stand,limit=1] Pose set value {}`.
Removing the whole `Pose` field leaves the live angles in place.
Numeric stand flags use the low byte after rounding down. For example,
`ShowArms:256` hides the arms and `ShowArms:257` shows them. The
`DisabledSlots` mask retains all 32 bits. Poses, flags and masks were
checked through a vanilla → Go → vanilla world transfer.

With `/damage`, a first `player_attack`, `spear` or `mace_smash` makes
an armor stand wobble. A second hit within five game ticks breaks it.
An arrow can break it in one hit. The recovered stand keeps its name.
Equipment drops one block higher, except for items with Curse of
Vanishing. Creative breaks drop nothing. Explosions can break the
stand and release equipment even when the command reports failure.
`/kill` removes the stand immediately without dropping anything.

A direct hit on an armor stand can use an iron sword without dealing
health damage. A rejected hit leaves the sword unchanged. Successful
creative hits count as uses and cost no durability. Fire Aspect sets
the burn timer. Knockback can move the stand without the usual push
away from the attacker. A charged sweep sends a directional particle
at half the attacker’s height.

A burning armor stand loses four health every 20 ticks if it starts
above half a point. If that leaves at most half a point, it breaks.
Direct contact with a flame can still break an already burning stand
at half a point. Its equipment drops above it when `block_drops` is
enabled. Marker, invisible and invulnerable stands survive ordinary burns.
On grass, armor stands make landing sounds without losing health. Horses
can make a landing sound on a short drop. Llamas have a separate six-block
damage threshold. Silent mobs still report damage to nearby clients.
A punch before a llama's first living tick hurts it without provoking a shot.
After that first tick, a nearby Survival attacker can trigger one spit.
Against a stationary player in an open lane, the llama fires after 41 or
42 ticks. A silent llama launches the projectile without the spit sound.
Fluid transitions, other surfaces and special movement goals remain partial.
Camel interaction checks cover two cactus feeds, rabbit-foot healing for
camel husks and the passenger list seen by each of two riders.
Feeding an unlocked baby advances its age by ten percent of the
remaining whole seconds, rounded down to whole seconds. It can still
eat when the gain is zero. Several species have their own interactions.
Axolotls return a water bucket. For bees, an open eyeblossom gives
25 ticks of poison and a wither rose gives 40 ticks of wither.
Using a golden dandelion on an eligible baby switches its growth lock.
Each switch returns it to its starting age. Most babies start at −24000,
sniffers at −48000 and tadpoles at 0. Wait 40 world ticks before trying
again. Locking makes the animal persistent. The lock survives a restart,
and the 40-tick delay clears. Skeleton horses, zombie horses and villagers
are excluded. Wandering traders load as adults.
Either hand opens a merchant with saved offers. A merchant without
saved offers draws from its profession and level or from the wandering
trader’s three pools on the first eligible interaction. Explicit empty
lists stay empty. Supported draws include regional recipes, secondary
costs, suspicious stew and potion components. Subsequent openings reuse
the generated stock. Only one buyer can trade
with a merchant at a time. A main-hand opening counts as a conversation.
Changing merchants, losing reach, or the merchant dying or teleporting
closes the old window and returns the cursor before the unused payments.
Switching to spectator with a trade open still lets the player select
an offer and move payment stacks. Clicking the result refreshes the
screen without a purchase. Closing returns the unused payments.
The initial inventory
precedes the offers. The screen uses the entity’s display name, and the
offer packet includes its current level, experience and stock. Native saves
retain the measured recipe fields, input requirements and result components.
Selecting an offer gathers matching payments and shows the result when
the adjusted price and stock allow it. Buying spends the required inputs
and updates the offer, merchant experience and player trade statistic.
Shift-clicking can buy several times. Dragging distributes items across
payment and storage slots, skipping the result. Double-clicking does not
collect stacks in a merchant window. Closing the window returns the
cursor stack and unused payments, with overflow dropped into the world.
A stock 26.2 client verified purchases, returned inputs and sold-out
offers after transferring copies of the world between the two servers.
Hero of the Village discounts the first cost when a villager opens the
window. The quoted price survives effect removal until the window closes.
Each villager also uses its reputation records for the current buyer.
Trading can improve the next quote. Several purchases before the next
AI tick earn one increase. Disabling AI delays that credit. The daily
reputation clock keeps running, and native worlds retain the records
and their last update time.
At 10, 70, 150 and 250 total XP, a qualifying purchase starts a
40-tick promotion delay. The clock pauses while the villager has a
buyer or its AI is disabled. On promotion it keeps existing stock,
adds offers from the next level and gains 200 ticks of regeneration.
Villager price adjustments clear on close. Wandering traders keep them.
A villager with no available offers shakes its head on a main-hand
interaction. Babies refuse either hand. Silent villagers still shake
their heads.
Merchants respond to the first nonempty payment they see. A partial
payment can prompt a negative response even if the remaining items arrive
in the same click. A purchase or a response starts a 20-tick quiet period.
An open trade pauses the wandering trader’s despawn timer. The countdown
resumes when the window closes, even with AI disabled.
Recipes with unsupported item components stay in the save, and their menu
stays closed to avoid issuing an incomplete trade. Equipment trades roll
enchantments and include their cost. Book prices include the enchantment
level, any treasure multiplier and the emerald stack limit. Leather armor
uses the mixed dye color and tipped arrows retain the selected potion.
Cartographers in generated worlds can sell explorer maps. Offers point to
villages, monuments, mansions, trial chambers, jungle temples or swamp huts.
The maps show water and shoreline outlines. Reopening a trade keeps the
same map IDs. After a restart, new offers skip destinations used by earlier
maps. Each destination keeps its reference count in the native structure
start, even if the player has never visited the chunk. Flat worlds discard
offers with no destination. A failed draw
leaves stock, map IDs and random streams unchanged.
Restocking and other sources of reputation remain partial.
Regenerate the trade definitions and ordered pools with
`go run ./tools/gendata -only trades` using the 26.2 server bundle.
Feeding a breedable adult starts a 600-tick `InLove` window. A native save
retains its remaining time and the feeder’s `LoveCause` UUID. The reference
can outlast the timer. The restart checks follow a fed camel from vanilla to
mc-go and back. Breeding checks cover horses, mules, llamas and camels.
When two players feed different fox parents, their baby trusts both
players. The first two metadata updates carry the UUIDs in the same
order as the newborn’s `Trusted` list.
For goats, a visible pair waits 60–109 ticks after finding each other.
One active parent can breed with a goat whose AI is off. Kids start
with both horns. A randomly selected screaming parent passes on its
voice, and an ordinary parent gives the kid a 2% chance of screaming.
Goat ramming, long jumps and competition among several mates still
need separate checks.
Native player saves retain raw attribute bases, permanent modifiers and active
effect lifetimes. Effect modifiers expire with the associated effect; command
modifiers with the same ID remain when no effect owns them. Reload reapplies
held gear and uses saved walking ability speed for the movement base, matching
native behavior. Compact JSON saves preserve nonfinite attribute values through
an explicit bit representation. Ordinary death keeps raw bases but drops old
modifiers/effects and their dependent absorption state; respawn resets walking
ability and initializes health from the copied maximum-health base. Retained
equipment reapplies. Player instant healing, regeneration and food healing use
effective maximum health. Exhaustion can spend saturation in Peaceful difficulty
while preserving food level. The health display refreshes when health or food
changes or when saturation reaches or leaves zero. It includes the current
saturation on each refresh. Lowering maximum health clamps excess health on the
living frame, while raising it grants no free healing. Complete ability and
effect mechanics remain partial. Finite regeneration, poison and wither on
players and mobs use native zero-interval and amplifier-wrap scheduling,
including the final active callback; loaded zero-duration instances remain inert.
Infinite regeneration, poison, wither, hunger and saturation use living entity
age and actual tick eligibility. Players continue through world freeze while
ordinary mobs pause; ordinary respawn resets the body clock. Command-created
instant health, instant damage and saturation use tick durations (default one);
finite/infinite active Health/Harm instances deliver on living ticks without an
extra dose when stored. Direct potion doses remain a separate path, with direct
saturation classification and broader effect mechanics still partial.
In the tested zombie-villager cure, sampled effects retain their remaining
duration on the replacement, and instant damage first pulses on its next living
tick. Transferred zero-duration effects expire without a pulse; a tested hidden
Speed effect is not carried. Movement-effect attribute transfer and other
conversion paths remain partial.
The tested village Bad Omen conversion sends the fresh Raid Omen effect with
visible-particle, icon and blend flags. Native observations include runs with
and without an additional no-blend refresh; its cause remains unverified.

Native NoGravity projects to client metadata at pairing and on true/false changes
across measured living, item and boat paths. Crystal reloads retain dirty updates
even when a flag changes back within one tick. Summoned crystal tags support
selectors, deduplication and measured data replacement/removal. Summoned
arrows, spectral arrows and tridents retain distinct scoreboard tags for
selectors, entity queries and removal with `/tag`. The same tag rules
apply to the dragon and the other tested entities. Loading reads up to
1,024 list entries and keeps one copy of each tag. A full set rejects
another `/tag add` until you remove a tag.
Vehicle gravity, travel and generic entity movement remain partial.

A 26.2 viewer starts tracking existing nearby entities on an accepted
movement packet, including a ground status or rotation alone. Teleporting
across a section boundary also starts tracking. Newly summoned entities
can appear immediately in a delivered chunk. Player spawn bundles carry
only occupied equipment slots. The same timing applies after reconnecting
at a saved position or returning to Play from Configuration.
After a mounted boat transfer to the Nether, the rider sees the boat and
its passenger list on the first accepted movement after terrain loading.
The server keeps the rider in the assigned seat.
A stationary oak boat continues to send position updates every 60 ticks
while occupied. Its forced position correction follows the first grounded
update by 1,203 ticks. A nearby player sees no rider movement during the
quiet ride. On a command dismount the rider gets the empty list and the
new position immediately. A nearby observer sees the rider leave the
seat while airborne and land two player frames later. The rider's
regular position updates continue on the original 60-frame schedule.

On a clear floor, pressing Shift changes the sneaking flag one player
frame before the crouching pose. Shift and sprint changes within
one frame send a single update with the final flags. Under a low
ceiling, releasing Shift leaves the player crouching or crawling
until there is room to stand.

Dying with an open menu keeps the cursor and temporary inputs on the
old body. They drop when the body disappears on player frame 20, or
sooner if you respawn early. This also happens with `keep_inventory`
enabled. The stored inventory follows the game rule separately.
With the rule off, stored items and equipment scatter from just below
eye height at death. Items with Curse of Vanishing disappear. Open
screens clear only the slots they display. With the rule on, even
cursed equipment stays with you.

A death respawn clears held Shift and sprint. The replacement starts
standing. Nearby viewers see its health in the spawn bundle and again
with the owner on the first tracking pass. The new body's position updates
restart at frame zero. Both clients receive the copied attribute bases
before the owner's health bar refreshes. Creative reach bonuses follow
at frame two, including when the player has custom interaction ranges.
This timing has been checked for stationary same-dimension respawns.

Gravity starts on the replacement's first player frame, even before the
client reports terrain loaded. At a forced spawn 0.1 blocks above stone,
a client that keeps its coordinates fixed alternates between falling and
floor contact. A ground-only report preserves the downward velocity.

A Shift tap within one player frame leaves a rider seated. Holding
Shift through the frame dismounts the rider. On a stationary oak boat,
minecart or pig, the rider receives the updated passenger list and
landing position before other viewers see the exit.
Entity clicks also update Shift, even when the target is missing or
out of reach. A normal minecart click releases Shift and seats the
player. After respawn, entity clicks wait for the terrain-ready signal
or the end of the loading grace period. On a fresh respawn with no
movement or Player Loaded message, the first accepted entity click
and targeted attack follow 60 player frames, even in a frozen world.

Boats and rafts without a player at the controls fall and coast on
dry land. Boats and off-rail carts stop at the first solid face of
a wall or floor. Slime and beds can bounce them, ice lets a boat
glide farther, and honey and soul sand slow both vehicles. These
checks cover server movement between ticks. Packet timing while
coasting still needs separate checks.

A boat falling into water settles at the surface on entry. A boat
summoned in water starts with buoyancy on its first tick. Submerged
boats respond differently to source blocks and flowing water.
An off-rail minecart starts using the lower speed limit and weaker
gravity on the step after it touches water.

A ridden minecart keeps moving on player ticks during `/tick freeze`.
On a straight unpowered rail, holding forward nudges a slow cart and
releasing the key lets the rail brake it. A powered activator ejects
the rider immediately. Other viewers see the empty seat on the next
tick, before the cart starts shaking. Once empty, the cart waits for
a world step to count down the damage.

The front player controls the boat paddles. A second rider can take over
when the driver leaves. The first simulation tick without a player in
front clears active paddles, including when a mob occupies that seat.
Boat speed checks use the position at the start of the player frame.
An excessive move sends the driver back to the last accepted position
and rotation. A blocked move can turn the boat in place. The server
checks the path through solid blocks and other bodies, including players
outside spectator mode, and sends corrections only to the driver.
Boats send `Silent` before `NoGravity` when both flags change. A boat
ignores the mob-only `NoAI` tag.
If a player changes a paddle several times before the next tracker
update, the server sends its final state once. A press followed by a
release still sends the release.
All 20 boat and raft types, including the chest variants, accept these
inputs. A rider on a minecart or pig produces no paddle updates.
When a boat takes damage, new viewers see the current wobble, damage
and active paddles together. The first empty tick can clear the paddles
and reduce damage in one update. During `/tick freeze`, a player aboard
keeps the countdown running. An empty boat waits for a world tick.
A stepped countdown sends each change on a separate player frame,
including the last update when the world is frozen again.

For bulk edits in a frozen world, the order in which entities started
and stopped being tracked affects the order of metadata packets.
This has been checked on groups of up to 55 armor stands with two
players watching.

Native boats and most minecart variants preserve measured cargo, subtype state
and supported passenger trees through vanilla-compatible saves. Minecart
displays accept `DisplayState` and `DisplayOffset`. Removing the offset
restores 8 on chest carts, 1 on hopper carts and 6 on the others.
A saved air display stays distinct from an absent display. A native
handoff covers six cart types, including the command block cart.
Spawner cart persistence and display edits during travel remain open.
Boat and minecart name tags, visibility and base flags update together
with changed display fields. A later viewer sees the current name in
the spawn bundle, including supported text styles and nested text.
Chest boats and
chest/hopper minecarts provide measured shared cargo menus, clicks and spectator
restrictions. Killing cargo vehicles with `/kill` spills their inventory even
when entity drops are disabled. Creative and survival attack destruction also
preserve cargo; only survival with entity drops enabled drops the vehicle item.
Item commands access the same cargo slots. Player remount, spawner carts and
complete vehicle runtime behavior remain in progress.
Startup folder datapacks can supply displayed and displayless advancement
definitions with XP, built-in loot, recipe and function rewards. Measured
display fields, layout, built-in tab overrides and completion announcements
are supported. Tab selection uses the loaded definitions, including hidden
roots, custom namespaces and built-in overrides. A known child or displayless
definition clears the selection. Unknown IDs and closing the screen leave it
unchanged. Icon counts and reward XP follow measured native JSON integer
coercion, including fractions and overflow wrapping. Location triggers observe the live
biome even after a biome edit. Plain biome lists share one lookup per
player check. Additional conditions and biome tags use the player predicate
evaluator. Placement and item-on-block triggers select listeners by block
from the active definitions. Custom tick criteria support
measured player mode/level, flags, NBT, equipment, location/biome and boolean
conditions, plus advancement completion and individual criterion requirements.
The player `input` predicate reads forward, backward, left, right, jump,
sneak and sprint keys separately. Opposite keys can both match. Changing
the player’s sprinting state does not change which keys match.
Rewards fire once per completion; startup recipe replacements use
their own progress and rewards. Advancement selector IDs default to
`minecraft`. Selectors query custom advancement completion
and criterion maps using that server's definitions; unknown IDs or criteria
remain nonmatching.

An ordinary reconnect restores advancement progress in one initial reset.
New awards still display their advancement toasts.
Inventory advancement checks include equipment, storage, the hotbar
and offhand. Ingredients in the 2×2 grid and items shown in the result
preview do not count toward inventory criteria.

Registered startup file functions support `/schedule function` with append or
replace and `/schedule clear`. Duration delimiters and trailing syntax are
validated before function lookup, without creating events for rejected requests.
Deadlines follow world time and frozen-world
controls; scheduled functions can summon from the server's world-spawn source.
File and function-tag callbacks and absolute deadlines survive native saves
and restart. Startup folder function tags support merge/replace and measured
required/optional references. The load tag runs once and tick tag each world
tick before time advances. Function calls now share a bounded action queue for
measured nested, recursive, conditional and forked execution. The default
65536-action limit terminates recursive work without growing the Go call stack;
queued calls retain their invocation source. Supported execute forms compile
before evaluation and share outer command and fork budgets, batched predicates
and ordered score-store callbacks. This covers basic function/tag, scoreboard
player and clear leaves. `execute on vehicle`, `controller` and `passengers`
can select a mount, its driver or each direct rider. The command keeps the
source position and dimension until a separate modifier changes them.
Nested seats require one step per link. The measured driver checks cover
boats and a saddled pig with a carrot on a stick. `execute on owner`
selects the living owner of a wolf, cat, parrot, nautilus or horse-family
mount by UUID, including a living mob. The command skips an absent
owner and can find it again when it returns. Other vehicle families
and entity relations still need coverage.
Source rotation propagates through measured rotated/as/at
chains and nested functions into local teleport coordinates. Measured eyes/feet
anchors use cached player pose/scale and generated entity eye constants. Other grammar uses
the existing dispatcher; macros,
returns, full syntax validation and optional-cycle ordering remain partial.
Complete player-predicate and rich-text/icon schemas, datapack selection/ZIP/reload,
custom loot overlays and several vehicle/physical interactions remain in
progress. See individual slice entries for exact tests and limitations.

Creative operators with permission level two or higher can edit a
loaded test block outside normal interaction range. The editor accepts
up to 32,767 UTF-16 units. A message that exceeds 65,535 bytes in NBT
disconnects players tracking the block when the server sends its update.
Region saves store an empty message in that case. A remote operator can
replace the live message with a shorter one.

Test-instance controllers query registered templates and reset rotated volumes.
Startup folder packs can add function/block-based tests and difficulty, weather
and builtin-clock environments composed with `all_of`. Accepted RUN applies its environment
immediately, including while frozen; runner setup and completion progress on
world ticks. Completion and accepted replacement restore captured settings.
START/ACCEPT/FAIL and typed failure/timeout workflows remain supported. Other
environments, arbitrary test functions, LOG reports and the full GameTest runner
remain partial. Pack selection, ZIP loading, metadata compatibility and reload
are not implemented for these registry overlays.

Startup folder-pack item tags feed Configuration Update Tags. Beacon payment
slots use the same resolved membership, including a pack's replacement for
`minecraft:beacon_payment_items`. Each viewer holds a private payment slot
that accepts one item. Shift-click a single eligible item to pay. Larger
stacks, ineligible items and items offered to an occupied slot move between
the main inventory and hotbar. Shift-clicking the payment returns it to the
player, searching from the end of the hotbar for room. Players
looking at the same beacon hear the selection sound and see changed powers
and pyramid levels. The two-player checks cover exposed beacons through all
four levels, including repeated choices, cleared powers and effect refreshes.
The open screen follows the player's block interaction range. Closing the
screen or moving out of reach returns the cursor and drops an unused payment
at the player's eye height minus 0.3 blocks. Breaking the beacon also closes
the screen, even when the world clock is frozen. Beacon names and powers
survive native world transfers. A loaded beacon recomputes its level from
the pyramid. Commands can set either power independently and ignore
unsupported effects. Open menus and joining clients see the edited fields.
Switching to spectator after paying still allows confirmation. A selection
after the screen closes or switches to a chest has no effect. The server
checks both effect fields for protocol errors even without an open menu.
An unpaid or invalid choice in an active menu disconnects the player.
At level four a paid request to boost a missing primary power leaves the menu
and payment intact.
On disconnect, nearby players see the player disappear, then the cursor
stack and unspent payment drop separately.
If another open request arrives before the player closes the first screen,
the server closes the old menu before sending the new contents. Reopening
a beacon returns the cursor stack and drops an unspent payment once.
Other viewers keep their own payments.

Beacons accept a native `lock` item predicate. For example,
`/setblock ~ ~ ~ beacon{lock:{items:"stick"}}` requires a stick in the
main hand. Spectators can inspect the beacon without a key. Nearby players
hear a locked chest sound on denial and only the user sees the message.
Checks cover item lists, startup item tags, counts, custom names, damage
and custom data. Some component predicates still lack matchers. These
deny access until the lock is removed or replaced.

The same keys work on storage blocks. Both locks on a double chest must
accept the held item. Joining or splitting the chest keeps each half's
name and key. Spectators can inspect locked items once loot has been
generated. A spectator or a failed key leaves unopened loot untouched.
Closed shulker boxes check the half block in front of the lid before
trying the key. A locked container can still count toward the
player's interaction statistic. A chest or shulker box with a blocked
lid gives no credit. Spectators earn no interaction credit and cannot
open an Ender Chest. A solid block above an Ender Chest also prevents
opening it.

Beacons scan ten cells per tick. Clear glass, stained glass and bedrock
let the beam through. Stone and tinted glass block it. An obstruction
suspends effects and sound while keeping the last pyramid level. The
selection sound follows the last completed scan. Pyramid checks and
effect refreshes run every 80 ticks of world age, including after restart.
A player's body must overlap the relevant area to receive a power or earn
construction credit. A larger player can reach farther across an edge.
The construction area extends ten blocks horizontally, nine below and five
above the beacon's block coordinates. Effects reach farther and extend up
through the dimension. Spectators receive neither.

The stock 26.2 client verified a Survival payment, live level changes and
the return of a blocked beam through red glass. After a cold restart the
same player reopened the beacon with Speed II and two of the original three
ingots. Cancelling a new payment dropped one ingot, which the player walked
over and recovered. See [the beacon client check](GOAL.md#slice--survival-beacon-payment-and-cold-reconnect-in-the-stock-client-2026-12-25)
for reproduction steps and build hashes.

Overworld and End clocks retain independent totals, fractions, rates and pause
state across native saves and restart. `/time set` and `/time add` use the source
dimension's default clock; Nether has none, and day markers belong to Overworld.
Clock environments restore the captured integer total and clear its fraction.
Missing native clock data starts each clock at zero; legacy level time does not
seed absent clocks. Builtin clocks support `/time of <clock>` selection and
`pause`, `resume` and `rate` controls, with rates from 0.00001 through 1000.
Explicit selection works from the Nether. Absolute and four builtin timeline
queries include repetition counts. Decimal time arguments support days, seconds
and ticks with native float32 rounding. Builtin markers, including hidden
markers and default-namespace aliases, advance to their next occurrence.
Time syntax checks numeric-unit boundaries, marker identifiers and extra
arguments before changing clocks; nested execute errors retain their input
positions. Builtin time completion includes clock/marker/timeline choices and
numeric unit suffixes. Root completion combines builtin and plugin commands.
Java 26.2 also completes live profiles for `/ban` and `/whitelist add`, saved
profiles for `/pardon` and `/whitelist remove`, and the top-level `/ban`
selector names with their tooltips. These suggestions require command permission.
Custom resources, nested completions and broader parser cases remain partial.

Weather intensities preserve native float32 steps and project rain/thunder
changes to clients, including initial weather for late joins. `/weather`
accepts ticks by default. For example, `/weather rain 30s` requests 600
ticks and `/weather clear 0.5d` requests 12,000. The duration rounds to
a whole tick and must be at least one. Omitting it samples a duration
for that weather type and returns -1 to `execute store result`.
Setting `advance_weather` to false holds all three countdowns. Rain and
thunder still fade toward their selected levels. When a rain or thunder
timer expires, its flag flips. The next tick with the rule enabled picks
a new duration or delay. A clear interval holds both flags off through
its last tick. The next tick normally enables both. Exact random sequences,
sleep-driven resets and natural storm effects remain partial.

Scheduled block and fluid callbacks retain the registered type that queued them;
source and flowing fluid types remain distinct. Duplicate pending requests
preserve their first deadline and priority. Clone copies scheduled block
work across the full source box, including collected callbacks and empty filtered
selections. GameTest resets cancel queued and collected block callbacks. Native
chunk saves now write pending block/fluid callbacks with their registered owner,
relative deadline and priority. Go restores valid full-chunk queues, retaining
duplicate records, rejecting stale owners and preserving measured expiry and
clone behavior across real restarts. Saved delays remain relative until measured
player/forced chunk admission activates them; due dispatch separately requires
simulation readiness. Loaded queries do not generate their own result. General
unload/repack, the complete ticket lifecycle and native sub-tick order remain open.

Native structure-template lookups cache both present and missing results until
corner unload or `/reload`; unreadable generated NBT can fall back to bundled
templates. Complete datapack selection and reload coverage remains partial.

Execute if/unless block, fill replace and clone filtered support built-in block
tags, member properties and typed nested block-entity NBT subsets. Execute block, biome and loaded conditions also resolve local caret positions
in the command source frame. Clone also
preserves measured native block-entity payloads and supported item components
across copies, moves and overlapping force copies. Barrel native data access
uses its live container storage, including supported stored item components. Strict clone suppresses callbacks and shape updates at destinations and moved
source cells. Ordinary clone notifies neighbors after copied block entities
are hydrated, including measured redstone-driven structure actions. Exact native
placement grouping, datapack tags and exhaustive parser diagnostics remain in
progress.

The official Java 26.2 client joined mc-go on a loopback connection with
`online-mode=false`. After a native save and full server restart, the client
rendered the saved blocks and the restored hotbar stack. See the
[real-client skill](.agents/skills/testing-mc-go-real-client/SKILL.md).

## Clean-room rules

- Go standard library only — no Minecraft libraries, no generated Mojang
  code.
- No copied Mojang source, decompiled source, disassembly, or copied
  implementation structure. The Go implementation is independently written.
- Current evidence sources include the running vanilla jar as a black-box
  oracle, public protocol documentation, official reports and bundled data
  packs. Existing workflows also inspect bytecode with `javap` to measure
  constants, operation ordering and branch behavior; some generators extract
  factual tables from that output. This is the repository's existing
  provenance, not a claim of a formal independent-team clean-room process.
  Bytecode measurement does not authorize translating or copying Mojang's
  implementation. See [AGENTS.md](AGENTS.md) for contribution rules and
  [ARCHITECTURE.md](ARCHITECTURE.md) for evidence boundaries and remaining work.
- Public protocol documentation (minecraft.wiki, protocol 776) is the
  reference for packet IDs, shapes, and semantics.
- Every behavior change is proven by a blackbox test comparing mc-go and
  vanilla, or by a scripted-client test where vanilla has no counterpart.

## Layout

- `cmd/mc-go/` — the server binary.
- `internal/protocol/` — wire framing, VarInt, compression, encryption.
- `internal/server/` — sessions, game tick, commands (Brigadier-style
  tree), entities/mobs and their goals, survival mechanics, world save
  and admin files.
- `internal/world/` — sharded block world, block-state registry, Anvil
  region files, level.dat.
- `internal/data/` — registries, recipes, tags, advancements, loot
  tables generated from the vanilla data packs (`*_gen.go`).
- `internal/nbt/`, `internal/loot/`, `internal/event/`,
  `internal/plugin/` — NBT codec, loot engine, event bus, plugin API.
- `api/event/`, `api/plugin/`, `api/frontend/`, `api/player/`, `api/worldview/`,
  `api/registry/`, `server/` — public
  extension contracts and runtime constructor, usable by external modules.
  Frontends can admit transient presence/movement avatars and submit privileged
  player actions; Java accepts measured 26.1/775 and 26.2/776 wire profiles.
- `plugins/` — example plugins (`hello`, `anticheat`); the `cmd/mc-go`
  binary links only `hello`.
- `conformance/`, `cmd/mc-conformance/` — portable TCP smoke profile,
  endpoint manifests, JSON results and bounded wire transcripts for measured
  Java 775 and 776 profiles. Smoke coverage is separate from gameplay coverage.
- `tests/blackbox/` — the differential parity suite (build tag
  compatibility retained; oracle execution is enabled at runtime).
  The spawn command and message selector tests use distinct `/say`
  receipts to separate commands even when the server is busy.
  Each participant completes Play admission first. The remote summon
  test waits for the destination chunk and checks all three coordinates.
  Run the remote summon check with `-tags blackbox`. Selector volume
  tests move the player across a known boundary. Player names in
  `/data get entity` replies include team colors, prefixes and suffixes.
- `tools/gen*` — generators that read the vanilla jar/datagen output and
  emit the `*_gen.go` tables. `vanilla/` holds the oracle jar and the
  generated data packs; it is gitignored and must be recreated locally.

## Requirements

- Go 1.27.1+
- JDK 25 — only needed to run the vanilla oracle and the datagen, not
  to build mc-go.
- `vanilla/server-26.2.jar` — the Mojang server jar, pinned by sha1:

  ```sh
  mkdir -p vanilla
  curl -LsSf https://piston-data.mojang.com/v1/objects/823e2250d24b3ddac457a60c92a6a941943fcd6a/server.jar -o vanilla/server-26.2.jar
  echo "823e2250d24b3ddac457a60c92a6a941943fcd6a  vanilla/server-26.2.jar" | sha1sum -c -
  ```

- Regenerate the bundled data packs/registries after fetching the jar:

  ```sh
  (cd vanilla && java -DbundlerMainClass=net.minecraft.data.Main -jar server-26.2.jar --all)
  ```

## Build and run

```sh
go build -o mc-go ./cmd/mc-go
./mc-go -addr :25565 -gamemode creative -world world.json
```

Useful flags (see `cmd/mc-go/main.go` for all of them):

- `-world-dir` — read/write a vanilla-format world directory
  (level.dat + region files) instead of the flat `world.json`
  block-override file. On Unix the dedicated server holds a vanilla-compatible
  `session.lock` while it owns this directory.
- `-server-dir` — directory for vanilla-format admin files and `server-icon.png`.
- `-simulation-workers` sets the maximum workers for parallel simulation
  phases, including the owner. The default (0) follows Go's `GOMAXPROCS`.
  Use 1 for serial phases. Locator updates, eligible movement group
  calculations and player attribute refreshes use this setting.
  Movement commits and most world changes still use one simulation owner.
  See [single-world capacity](ARCHITECTURE.md#single-world-capacity) for
  workload commands and current limits.
- `-tracking-write-interval` optionally groups small movement, head and
  locator updates for each viewer on a shared timer. The default is
  `0` (immediate). Values up to `20ms` can reduce socket writes at
  the cost of waiting up to a timer interval plus scheduling delay.
  Other packet types release the pending group in order.
- `-chunk-encoding-workers` limits concurrent column encoders. The default
  follows `GOMAXPROCS` at pool startup. `-chunk-encoding-jobs` and
  `-chunk-encoding-bytes` bound outstanding snapshots, including active
  work. The defaults are 128 jobs and 64 MiB. Increase both if a larger
  machine can encode more columns at once. Leave memory for simulation,
  per-client queues and network buffers.
- `-chunk-terrain-cache-bytes` sets a separate budget for reusable terrain.
  Zero uses 1/128 of the Go soft memory limit or 32 MiB when unset.
  Use -1 to disable reuse.
- `-gamemode` — default game mode (survival, creative, adventure,
  spectator).
- `-frontend` — protocol frontend; `java` accepts Java Edition 26.1 and 26.2.
- `-rcon-password`, `-enable-query` — vanilla RCON/GameSpy4 surfaces.
- `-save-interval` — autosave period. A native world selected through
  `server.properties` stores player data in the world directory. Autosave
  and shutdown write a separate JSON data file only when a compact world
  or explicit data path is configured.
- `-level-type normal` — generate the vanilla overworld, nether and end
  from `-seed` (the flat preset is the default without a
  server.properties).

Run it like the real server instead: put a `server.properties` in the
`-server-dir` (or pass `-properties <file>`) and mc-go reads it, fills
every missing key with vanilla's default and rewrites it the way the
real server does. Its world is then the vanilla-layout directory
`level-name` (default `world`), generated (`level-type`, `level-seed`)
on first start. On reopen, saved generator type, flat layers and biome, seed,
and explicit structure-generation setting take precedence over the startup
configuration. A saved zero seed is valid. The public `server.New`
default is seed 1; assigning `WorldSeed = 0` explicitly uses zero. This changes
the in-process normal generator’s former implicit seed 0 to 1. `server-ip`, `server-port`,
`motd`, `max-players`, `enable-status`, `hide-online-players`, `online-mode`, `accepts-transfers`,
`network-compression-threshold`, `white-list`, `enforce-whitelist`,
`gamemode`, `difficulty`, `hardcore`, the view/simulation distances,
`region-file-compression` (deflate/none/lz4 region record codec),
RCON and query come from the file. Worlds mc-go saves under any of the
three codecs are verified to open in the real server, including chunks
large enough for the external `.mcc` side files.
Command-line flags still win over it.
`server-ip` accepts bare or bracketed IPv6 literals for the game, RCON and
Query listeners. Query advertises the configured spelling.
`pause-when-empty-seconds` defaults to 60 for the dedicated CLI. Set it to
zero to keep the world ticking while empty. The server saves and pauses at the
timeout, continues serving connections and commands, and resumes on Play admission.
`hardcore=true` creates a fresh world on Hard difficulty. On restart
a saved world keeps its hardcore flag and difficulty lock. The server
applies the difficulty from `server.properties` even to a locked world.
Hardcore worlds stay on Hard. When no difficulty property has been
applied, the loader keeps the saved difficulty.
Difficulty commands leave the effective difficulty of a hardcore world at Hard.
After death, the respawn request returns the player in Spectator mode.
The difficulty lock blocks client difficulty requests. Operators can still
use `/difficulty`.
Set `force-gamemode=true` to apply the world default game mode when entering
Play, including after a 26.2 Configuration hold. With the default `false`,
returning players resume their recorded mode. `/defaultgamemode` sets the
world default. With forcing enabled, it also updates admitted Play players
and returns how many changed mode.
The 26.2 game-mode switcher uses the same permission and feedback rules
as `/gamemode`. The target receives the abilities and mode event. Everyone
receives the tab-list update. Players tracking the target also see the
Creative reach modifiers on top of any custom interaction ranges.
The dedicated executable reads commands from standard input. `stop` saves
the world and server data before shutdown. Closing standard input leaves the
server running. Set `broadcast-console-to-ops=false` to suppress console
command feedback in operator chat while keeping the console replies.
Dedicated servers use the player levels in `ops.json` for operator commands.
Players without an entry start at level zero. The `op-permission-level`
property sets the level assigned by `op <player>` and defaults to `4`.
Set `broadcast-rcon-to-ops=false` to suppress RCON command feedback in
operator chat. RCON still returns the command result and players receive
the command's ordinary state updates.
Use `player-idle-timeout` to set the Java Play inactivity limit in minutes.
The default `0` disables retirement. `/setidletimeout` changes the live
setting and saves it when a properties file is configured. Ordinary player
chat, successful unsigned commands and accepted coordinate changes refresh
activity. So do valid hotbar selections, including reselecting the current
slot, input reports, arm swings, statistics requests, and menu actions.
Block use must be within reach with a valid hit. A spectator camera request
counts only in spectator mode. Keepalives and Play pings alone still time out.

Native worlds preserve the default spawn dimension, block position and
rotation in `level.dat`. Fresh Java players enter the configured spawn
dimension when that level is loaded. Returning players resume their saved
dimension and position. Players without a personal spawn search from the
effective default spawn after death and when leaving the End. An End return
keeps the player's health, inventory and experience.
End returns also use an unobstructed command-set forced point in ordinary
terrain or a stand-up position beside an intact personal bed. A blocked
forced point or a removed bed sends the missing-spawn notice and uses the
effective default. The first credits return clears the failed point. Later
portal exits keep it.
For a valid saved point in the End, the later exit updates position and
facing in that dimension and moves the chunk center if needed. Physical End
entry and later exits start a portal cooldown. Closing the credits clears it.
Contact with another portal refreshes an active cooldown. Move clear and let
the cooldown expire before entering again.
After an ordinary dimension transfer, the countdown waits for the client's
matching position confirmation.
Command teleports between dimensions carry the current cooldown in Respawn.
Respawn after death clears it from the new player body and its save.

After a teleport, the player can turn while the server waits for the
client to confirm the new position. Old position and ground reports are
ignored. If movement arrives after more than 20 player ticks without
confirmation, the server sends the destination again with a new ID.
This also applies when the client reports vehicle movement.

For a stationary player teleported into open air by a same-dimension
command, observers see a grounded position followed by an airborne one.
The next absolute update follows 802 player frames later. The first
packet carries zero vertical velocity when the command lands on a tracking
frame. A command between updates includes one frame of gravity. Short
moves along a floor can use relative positions, and a rotation alone
can update the observer without sending new coordinates.
If the client immediately reports the destination again, the next tracking
update uses the reported ground flag. An airborne report on stone lasts
until the second player frame, when the downward movement meets the floor.
For airborne reports one or two frames after teleport, an observer sees
the brief loss of ground contact only if a tracking update falls between
the report and the next collision.
If the player moves before the first tracking update, observers receive
that newer position. A step off the teleport platform starts a fall even
when the client initially reports ground contact.
After a command teleport into air, a rising move with the ground flag
cleared can still start a jump through the first player frame. Once the
player starts falling, the same input leaves the fall in progress.
Observers receive the takeoff position immediately. Repeated jumps at the
same velocity can omit the separate velocity packet.
If a second airborne position arrives in the same frame, observers see
only the final position with the original jump velocity. The server
counts one jump and charges exhaustion once.
If that second move returns to the original height and reports ground
contact, the update includes that ground flag. The upward velocity
continues and clears the flag on the next player frame.

When a command moves a Java 26.2 player between dimensions, the client
receives the full inventory and selected hotbar slot again. A teleport
within the same dimension leaves the inventory view in place.
An unmodified client placed a block in the Nether, rejoined there after
a restart and returned to the Overworld with the remaining items.
On transfers to a force-loaded Nether platform, resident terrain can
now arrive in the first player tick. Cold destinations and clients
without chunk credit can still wait for terrain.

A command-set personal spawn in ordinary terrain checks the feet and head
cells on death. Interacting with a usable Overworld bed sets a personal
spawn at the head even during the day. Death at a valid bed uses a nearby
stand-up position. When a personal point in a loaded dimension fails, the
client receives the missing-spawn notice and the player uses the effective
default spawn. The failed point is cleared from the player save.

Outside the Overworld, using a bed blows up its head and removes the
other half if present. A charged anchor also explodes in the Overworld
and End. Water above or flowing into the anchor can protect nearby
blocks while the explosion still damages and pushes players. Spectator
clicks leave both types of block intact.

Solid cover reduces explosion damage and knockback. Slabs, panes and
fences shield different portions of a body. Explosion knockback
resistance reduces the push independently of damage. The player sees
the impulse in the explosion packet, then the resulting velocity if
hurt. Nearby mobs also receive the push, including iron golems.
When an explosive and its target tick in the same step, summon order
determines whether the target has already advanced its hurt timer.
An unowned TNT blast identifies the TNT as the direct source. A
creeper also receives credit as the living cause of its explosion.
A charged creeper can drop one head per blast. Among eligible victims,
section order and then entry order determine whose head drops. A mob
that leaves its section and comes back moves to the end of the queue.
With mob griefing disabled, creepers, large fireballs and wither
skulls leave blocks intact and show a single explosion puff. The
explosion packet still reports how many positions the blast reached
and carries both block particle entries. The resistance table covers all 1,196
registered blocks, including wool, beds and the colored glass family.
Primed TNT accepts a signed short `fuse`, a named `block_state`,
an optional `owner` UUID and fractional `explosion_power` from 0 to 128.
The default strength of 4 is omitted from entity data. Zero power
still sends a blast with no damage. When `tnt_explodes` is false,
the expired charge disappears quietly.
Moving TNT collides with floors, partial blocks, walls and ceilings.
The charge slides after it lands and responds to slime blocks and
beds. Disabling gravity leaves existing motion and drag in effect.
Primed TNT in native entity regions resumes from its saved position,
velocity and fuse. A parked charge waits for its column to load.
Charges with an unknown display block remain intact on disk.
Clients see a primed charge’s current fuse and displayed block.
Editing the block, name, visibility, silence or gravity while frozen
updates the client without spending a tick of the fuse.

Glowstone in either hand can charge a respawn anchor up to four times.
Each charge consumes one block outside Creative and raises the comparator
output to 3, 7, 11 or 15. A full anchor cannot accept more fuel.
Using a charged Nether respawn anchor sets a personal spawn there. Death
uses a nearby stand-up position and spends one charge on a successful
ordinary respawn. A forced point can use an empty anchor and preserves its
charge count. End returns use the stand-up position for charged anchors and
forced empty anchors, preserving the charge. A depleted non-forced anchor
follows the same End fallback and saved-point rules as a removed bed. A forced
point whose anchor was removed can still use the ordinary forced landing when
its feet and head cells are clear.

Fresh Overworld players in Survival, Creative and Spectator search for a
standable column around the stored spawn. `minecraft:respawn_radius` and the
nearest world border edge limit that search. Adventure checks the stored
column directly. The server sends the default spawn record separately from
the player's physical position. If the stored spawn lies outside its
dimension's border, the join record uses the border center column and the
height one block above its highest motion-blocking cell. An unloaded center
column uses the dimension's minimum height. `/setworldspawn` broadcasts the
stored coordinates to players already online, and `level.dat` saves them.
A change to the sign bit of a zero yaw or pitch triggers an update.
The server compares the full block coordinates before packing the
12-bit height into a packet, so two distinct heights can send identical
positions.

Native 26.2 worlds preserve world borders per dimension. The saved settings
include center, current and target diameters, remaining ticks, warnings and
damage settings. A moving border resumes after restart and advances on game
ticks. `/tick freeze` holds it until the game advances. Border commands accept
durations such as `15s` or `8t`. With `/execute in`, the command uses the
selected dimension and resolves relative centers from the transformed origin.

`/tick rate` accepts decimal rates from 1 to 10,000 ticks per second
at single precision. The reply shows one decimal place and
`/execute store result` records the integer part of the rate. Players
joining during a step receive the remaining count. Freezing again cancels
a pending step and sends a zero count before the frozen state.
During `/tick step` a projectile uses one tracking pass per frame.
After the last step, players continue receiving due motion updates
while the projectile stays at its final position.
A completed `/tick sprint N` advances the world and each admitted player
by N + 1 frames, including the request tick. For example, a sprint of 35
increments `play_time` 36 times between the start and completion messages.
Resuming after a freeze advances the world once per player frame.
Players keep earning play time while frozen, and those elapsed frames
do not advance the world on resume.
Starting a sprint while frozen returns the world to that state afterward.

The overworld patrol timer pauses while any of `spawn_mobs`,
`spawn_monsters` or `spawn_patrols` is false. Turning all three on resumes
the countdown. The flat-world test checks the first patrol's crossbows
and leader banner. The raider flags `PatrolLeader` and `Patrolling` and
the optional `patrol_target` survive saves and can be edited independently.
On level, dry ground pillagers follow paths through block centers. Leaders
share each new waypoint with nearby raiders, who finish their current
paths before turning. The flat-world checks include a pair that bump
into each other. Routes over uneven ground, recovery after a blocked
path and movement during combat can still differ from vanilla.

On protocol 776, block use and mining measure from the player's eyes to
the nearest point of the selected block. The distance must be less than
the effective block interaction range plus one block. Extended reach works
for chest opening and placement on the far face. If the block is too far
away or the hit coordinates are invalid, the server acknowledges the
action without changing the block.

Block use and mining starts also check the dimension's border.
When a nearby block lies outside,
the server resends its state before acknowledging the action. A use also
resends the adjacent block on the clicked face. Creative breaks blocks
on start. A Creative finish packet leaves a replacement block intact.

In Survival, canceling a dig clears the cracks. A later finish at the
same block still uses the time since the start. Reducing reach can
prevent a cancel or finish from taking effect. Moving the border past
a block after digging starts still allows an in-range finish.

Within each chunk, the server sends changed sections from the bottom up.
Repeated writes in one tick report the final state of each changed block.
A section with one changed position uses a single block update. Larger
batches preserve the entry order observed in 26.2, up to all 4,096 positions.
That order also applies when teleporting into a column already sent to the
player. Per-viewer block mapping preserves each coordinate. While the
world is frozen, ordinary changes still accumulate until the next player
tick. Two commands can therefore share one section update.

Mining speed accounts for the block break speed attribute, Haste,
Conduit Power and Mining Fatigue. A tool that speeds up mining also
benefits from the mining efficiency attribute and Efficiency enchantment.
Water that reaches the player's eyes applies the submerged mining speed
attribute. By default this reduces speed to one fifth. A helmet with
Aqua Affinity restores normal speed. Equipping and replacing the helmet
or an Efficiency tool also updates the corresponding player attribute.
A native save stores the enchanted gear and the base attributes. Both
servers rebuild the bonuses from equipped items when the player returns.

Use `/execute if items entity @s hotbar.* *[count~{min:4}]` to count
items in hotbar stacks of four or more. The `*` matches any nonempty
stack. You can also select an item or a tag from the active packs.
Commas require every condition, `|` offers alternatives within a condition
and `!` negates a test. A stack that matches two alternatives counts once.
Supported filters include stack size, damage, durability, custom data and
several component defaults. Some component predicates remain unsupported.

Trailing spaces matter in commands. For example, a trailing space after
`/setblock 7 -59 8 stone` rejects the request before placing stone.
The server also checks the syntax of supported `run` commands when an
item condition has no matches. A tab in a console command can be part
of an unquoted NBT key or a score holder. Coverage varies by command.

You can supply block entity data in `/fill`, for example
`/fill 2 132 2 4 132 2 sculk_sensor{last_vibration_frequency:7} strict`.
The command counts cells whose state or stored data changed. On an
unchanged block, omitting the compound preserves its data. An empty
compound resets the supported fields to their defaults. Filters apply
before loading the data. Each container gets its own inventory.

`/setblock` accepts decimal offsets such as `~1.25` and floors the
resulting position. The command checks block names, properties and
placement modes before testing whether the target chunk is loaded.
A repeated property highlights its second occurrence. An unavailable
chunk or a position outside the world reports a runtime error.
Use one space before the placement mode. Extra spaces there reject the
edit. If a local coordinate such as `^1e2` breaks the first or second
axis, the error highlights the whole coordinate argument.

`/data get` and `/execute if data` distinguish malformed NBT paths
from paths that match nothing. For example, `Items[0]id` needs a dot
before `id`, while `Items[0].id.` still addresses the item ID. Errors
show up to ten UTF-16 code units before the failure, including in
commands with accented characters or emoji.

`/execute if items` also counts cargo in chest and hopper minecarts,
chest boats and chest rafts. For example, use
`/execute if items entity @e[type=chest_minecart] container.* apple`
to count apples across matching carts. An unavailable slot in a valid
inventory contributes zero. A missing entity or a block without an
inventory stops both `if` and `unless`, including a following `run`.

Slot names include `contents` for slot zero and `weapon` for the main
hand. Numbered slots use unpadded decimal indices. `horse.*` spans 15
slots and overlaps the four player crafting slots. A command that
expects a single slot reports a separate error for a known range.
Item conditions validate names, selectors, positions and filters even
when execution is skipped. Errors in nested `execute run execute`
commands point into the original command text.

`/execute if items` and `unless items` can test for the presence or exact
contents of `enchantments` and `stored_enchantments`. For example,
`stone_shovel[enchantments={efficiency:2}]` matches a shovel with only
Efficiency II. A second enchantment prevents an exact match.

When tuning a note block, the player receives the tuned state and the
neighbor on the clicked face before the shared update reaches everyone
tracking the block. Playback still waits for a world tick.

`enable-status=false` turns off server-list status and ping. Players can
still connect normally. The server-list count includes Java players after
Play admission. `hide-online-players=true` hides the sample while keeping
that count and the player limit. A visible sample contains up to 12
admitted Java players. Players who disable server listings appear
anonymously when selected.

Commands such as `/give` and `/tp` resolve live player targets after Play
admission. The `/give` limit is 100 stacks at the item's effective stack size.
The `profile` component accepts a player name or a record with a name,
UUID, properties and optional texture, cape, elytra and model settings.
Commands and creative inventory edits retain empty profiles and signed
properties. A blank `note_block_sound` identifier becomes `minecraft:`.
For `pot_decorations`, list up to four registered items in back, left,
right and front order. Missing sides use bricks. Four bricks give a
plain decorated pot, including at the crafting table. Other items keep
that list as an explicit component. `!pot_decorations` removes the
built-in sides of a decorated pot.
The `bees` component keeps each occupant's registered entity type,
additional entity data, `ticks_in_hive` and `min_ticks_in_hive`.
Both timers are required. Hives and nests supply an empty list by
default. An empty addition on another item remains an explicit patch.
Old stacks with only a positive bee count use bees with timers 0 and 600.
Silk Touch takes the current occupants with their entity data and
timers, plus the honey level. The same fields appear in `/loot`
mining results and in the item tooltip sent with the command reply.
The Silk Touch comparison mines a nest from four blocks away so the
survival player cannot collect the item during the drop check.
The `block_state` item component replaces the full property map.
Lights, test blocks, nests, hives and copper golem statues have
one property by default. A matching map uses that default. An
empty map and a removed default are distinct. Container templates
keep explicit patches until the item is taken out. Commas and
equals signs in a string never create extra placement properties.

Use `bundle_contents` to put items in a bundle. For example,
`/give @s bundle[bundle_contents=["stone",{id:"paper",count:3}]]`
puts one stone and three sheets of paper in the bundle. A template
can carry its own components, including a nested bundle. Command
tooltips show the contents and custom data. An empty bundle has
its default contents, while `bundle[!bundle_contents]` removes
the component. Outgoing item slots support up to 64 nested templates.
Bundle capacity follows each item's effective stack limit. A bundle
half full of stone can take five more items with a stack limit of ten.
A nested bundle adds one sixteenth of the total capacity to the weight
of its contents. A hive with occupants takes the entire bundle. A bundle
with its contents component removed uses ordinary inventory clicks.
Right-clicking an empty chest slot with a filled bundle extracts
the newest stack by default. Selecting another stack changes which
one comes out first.

Item commands accept signed and unsigned SNBT integers, binary and
hexadecimal literals, and byte, int and long arrays. For example,
`/give @s stone[custom_data={x:0b1010,y:255ub,z:[I;0xffub,2]}]`
stores 10 in `x`, a byte with value −1 in `y` and the integers −1
and 2 in `z`. A narrower array element keeps its sign when widened.

On item commands the `container` component accepts a nested item name
or a stack with components. Counts must be in 1–99 and respect each
item's own stack limit. Invalid counts leave the held stack unchanged.
Container components can address slots 0–255. A placed block receives
only the slots it can hold. In creative mode the item in hand keeps
its full contents, including any slots beyond the block's capacity.
Item commands also accept `lock` and `container_loot`. Locks can refer
to item tags from the active packs, item counts, exact components and
component predicates. A pending loot table keeps its optional signed
64-bit seed. Invalid identifiers, reversed ranges and repeated fields
produce command errors before the item changes.
An empty `container=[]` matches the built-in contents of a barrel.
On a stone item the same command adds a component. Removing the
component with `!container` changes the barrel and leaves stone alone.
Nested item templates keep explicit additions and removals. Creative
inventory copies also keep trailing empty slots. Native item saves
record only occupied positions.
Stacks with matching contents can merge up to the item's stack
limit. The slots, counts and components of the stored items must
match, even inside another container.
For example, `/give @s stick[max_stack_size=4] 9` grants two stacks of
four and one extra stick in an empty inventory. Its feedback shows nine
items and a single stick in the hover. Air grants report the quantity
without adding an item. Each fully granted stack produces a visual toss and
pickup sound, followed by changed slots in the active menu. In Survival,
excess items drop for the recipient. If part of that stack fit, its slot
updates follow the command feedback on the next player tick.
The inventory command tests read back both scores written by
`execute store result` and `execute store success` for `clear` and `recipe`.

On 26.2, dropping one item or a whole stack from the hotbar uses the
player's position, eye height and aim. The client predicts the hotbar
change. The server records the thrower and applies a 40-tick pickup delay.
The first frozen update sends the item’s position between the initial
stack and the repeated stack metadata.

Dropped items report their launch velocity at full protocol precision.
A `Motion` list can use mixed numeric tags. The first three entries matter.
If any of those entries is missing or nonnumeric the item stops. A component
outside −10 to 10 resets just that axis.
Dropped stacks can land on a hopper's rim or settle into the bowl at
11/16 of a block. A stack moving below the rim can pass through empty
space beside the outlet. Hitting the underside leaves it airborne.

On a dropped item, `/data` can replace the stack, edit its count or
change the saved age and pickup delay. Removing `Item` or setting an
invalid item ID discards the entity even during a tick freeze. Editing
a resting item’s motion can send its new velocity, absolute position
and stack before you resume simulation. Editing an item’s age changes its
despawn time without resetting its movement or merge schedule. Nearby
stacks check for merges every 40 ticks, or every two ticks when crossing
a block boundary. Items with permanent age or pickup delay stay separate.

When a server restarts, dropped items and unmounted ordinary mobs in a
native save wait for their chunk to load. Their timers stay at the saved
values while the chunk is inactive. A forced chunk can admit them before
a player joins. This protects pending throws, including pickup credit for
a returning player. Vehicle trees and later chunk unloading have separate
rules.

The player’s `Inventory` list uses native slot order in entity queries,
`/data` and saved player files. Occupied hotbar slots 0–8 come first,
then main storage slots 9–35. The list skips empty slots. Armor and
the offhand are stored under `equipment`.

Ender pearls and wind charges cool down for 20 and 10 player ticks,
respectively. The timers advance even during `/tick freeze`. Using the same
item before the timer ends still receives an acknowledgment. It consumes
nothing and spawns no projectile. A successful Survival throw from either
hand refreshes all 46 inventory slots before the acknowledgment. Creative
throws leave the inventory unchanged.

The `minecraft:use_cooldown` component can override a throw’s duration,
remove a default or share a timer between stacks. For example,
`/give @s egg[use_cooldown={seconds:1.5f,cooldown_group:'demo:throw'}] 4`
sets a 30-tick timer. A snowball in the other hand with the same group
must wait for it. Even when a timer rounds down to zero ticks, the server
acknowledges the throw before sending the cooldown expiry. The server checks the active key even when the stack
has no cooldown of its own. Custom components on every type of item
interaction have yet to be verified.

A goat horn starts a 140-tick timer on its group. Finishing the use starts
the stack’s custom cooldown, if present. Releasing early keeps the original
timer running. The client sees the active hand and the completion event
even while world time is frozen.

Empty maps and fishing rods accept custom cooldowns in either hand.
In Survival the last map turns into a filled map in place. A stack
shrinks by one and the filled map goes into storage. In Creative the
original hand stays intact. With a crafting table, cartography table,
furnace, chest, hopper or anvil open, Survival refreshes the player
inventory before updating the open menu. A stack on the menu cursor
stays there. Creative sends only the slot that received the map.

A fishing rod starts its timer on both
casting and retrieval. Trying to reel in early leaves the line out.

Ender pearls and wind charges still throw at full hunger. Their timers
apply independently of the hunger checks for food and drinks.

Food and drinks use the selected hand. Releasing early cancels the
action. Selecting a different hotbar slot interrupts a main-hand
drink while an offhand drink continues. Finishing a drink applies
its custom cooldown even in Creative. In Survival the player sees
the resulting bucket or bottle on the next player frame.

Closing the 26.2 player inventory returns the cursor stack first, then
the inputs from the 2×2 crafting grid. The preview clears without
crafting the displayed item. Items that cannot fit drop at the player.
The close checks cover ordinary Survival stacks, including merges into
the offhand. Death and disconnect use separate cleanup paths.

For ordinary clicks in the hotbar, main inventory and 2×2 inputs,
the server checks the client's predicted stacks and cursor. Matching
plain stacks need no correction. Crafting previews still update, and
incorrect predictions are corrected in slot order. Either pickup button
takes a whole 2×2 crafting result when it fits on the cursor. The server
updates the preview as each ingredient is consumed, even when the
next result is the same. Comparisons of component-bearing stacks remain
conservative.

Shift-clicking a 2×2 result repeats the recipe while it produces the
same item and storage accepts more. The cursor stays in place. Output
merges into existing stacks before filling empty slots from the end of
the hotbar backwards. A full inventory leaves the ingredients intact.
When only part of one result fits, the rest drops at the player. Only
the stored items count toward the crafting statistic. Shift-clicking
an ingredient returns it to storage starting at the first main slot.

Shift-clicks between main storage and the hotbar merge compatible stacks
first. Items that cannot fit stay in their original slot. Armor and
shields go to an empty matching equipment slot first. For a stack of
carved pumpkins, one goes on the head and the rest can move to storage.
Curse of Binding prevents shift-click removal in Survival.

Left and right clicks also respect Curse of Binding. An empty armor
slot accepts one matching item. Swapping with worn armor requires the
whole cursor stack to fit. The offhand allows ordinary stacks, including
splits and merges. Both use the same prediction checks as storage.

In the player inventory, number keys and the offhand key swap stacks
without moving the cursor. Swapping a stack of pumpkins onto the head
equips one and returns the displaced helmet to storage. A full Survival
inventory drops the helmet and credits the drop to the player. An empty
hotbar slot or offhand can take one 2×2 crafting result per key press.

Closing a chest during a drag returns the carried stack to inventory.
In the measured empty-hotbar case, all three items return to the first slot.
Dragging over player inventory slots checks the predicted cursor at
each step. A correctly predicted merge into one hotbar slot stays
silent. Distributing ingredients across the 2×2 grid sends a preview
after each placement, before any slot corrections or full resync.

With an empty cursor, Q drops one item from the selected inventory
slot and Ctrl+Q drops the stack. On a 2×2 crafting result, Q drops
the whole output of one craft and increments the crafting statistic
by one. Ctrl+Q repeats the recipe while the output item stays the same.
Each craft produces a separate dropped stack.

Double-clicking an empty player inventory slot with items on the cursor
collects matching stacks, visiting partial stacks first. Ingredients can
join the stack. The recipe output stays in the grid. In Creative mode,
middle-clicking an item with an empty cursor copies a full stack. Copying
a 2×2 result leaves the ingredients and crafting statistic unchanged.
Player inventory clicks use the item's custom stack limit, including
Shift-click, drag, double-click and Creative copies. For example, moving
four sticks onto three with a limit of five leaves two on the cursor.

On 26.2, the server checks the client's inventory predictions for damage,
repair cost, literal names, enchantments, map IDs, map colors, target markers,
translated explorer map names, potion duration, ominous
bottle level, dye and dyed color, instruments, note block sounds and selected
fish and axolotl variants. It also checks removal of the instrument and swing
animation. Unsupported components still receive corrections.

Place a 64 × 64 PNG at `server-icon.png` in `-server-dir` to add a server-list
icon. If that file is missing, a native world can supply its own `icon.png`.
mc-go loads the icon at startup. If the icon and other fields make the
serialized status response exceed 32,767 UTF-16 code units, the status
request connection closes without a reply. Players can still log in.

Transfer handshakes are refused by default. With `accepts-transfers=true`,
they enter the same login and configuration sequence as a regular connection.
The network compression threshold defaults to 256 bytes. A negative value
disables compression. After Set Compression, mc-go compresses outbound
packets whose body, including the packet ID, meets or exceeds the threshold.
Zero compresses every outbound packet after negotiation.

Set `bug-report-link` to an HTTP or HTTPS URI to display a built-in bug report
link in the Java client's Server Links menu. The server sends it during
Configuration and leaves it out when the setting is blank or invalid. A valid
link longer than 32,767 UTF-16 code units disconnects the configuring client.

To require a code of conduct, set `enable-code-of-conduct=true` and put
UTF-8 `.txt` files in `codeofconduct/` under `-server-dir` or beside the
properties file. Name each file for its client locale, such as `en_us.txt`.
The server falls back to `en_us.txt` and then to the first `.txt` file in
directory order. The client must accept the text before Configuration
continues. The server normalizes line endings and strips legacy formatting
codes. An empty folder skips the prompt.

Set `resource-pack` to the client download URL to offer a pack during
Java Configuration. Set `resource-pack-sha1` to the pack's SHA-1, and
optionally set `resource-pack-id` to a UUID and `resource-pack-prompt` to a
JSON text component. The server derives the UUID from the URL when omitted.
With `require-resource-pack=true`, explicitly declining the pack disconnects
the client. The server exchanges keepalives while Configuration waits for a
terminal pack response.
The stock Java 26.2 client has been verified to download, apply and enter
Play with a required pack. [Resource pack verification](GOAL.md#verification--stock-client-application-of-a-required-resource-pack-2026-12-04).

Go embeddings can call `BeginJavaReconfiguration` and
`FinishJavaReconfiguration` to hold and return an admitted 26.2 connection.
The return uses the same socket and a fresh Play entity. The measured path
preserves the profile UUID, position, rotation, game mode and experience
level, and restores the selected hotbar slot. Java Status excludes the
held profile until it returns to Play. Starting the hold frees an
admission slot before the client's Start acknowledgment. Returning checks
capacity after the client acknowledges Finish. A return above the limit
requires the operator exception. Otherwise the connection receives the
server-full reason and closes.
The stock Java 26.2 client returned on the same connection and displayed
its restored hotbar. [Configuration reentry verification](GOAL.md#verification--stock-client-configuration-reentry-2026-12-04).

An initial 26.2 Login reserves its identity through Configuration. It takes
a Play slot after the client acknowledges Finish, provided a slot is still
available or the configured operator exception applies. A capacity refusal
at that boundary sends the server-full Play Disconnect and closes.
The server rechecks profile bans, whitelist membership and offline 26.2
IPv4 bans at that boundary before capacity. A matching ban sends the Play
Disconnect with its custom or default reason. A configured operator UUID
passes the whitelist check. Other profiles removed from the whitelist
receive the not-whitelisted Play Disconnect.
The operator command replay checks the banned player's Play disconnect
and connection closure together with the other player's departure notice.

Profile bans use the custom text or translated default at Login, including
after restart. The ban file omits the reason for a default ban. A player
already in Play receives the generic profile-ban disconnect when banned.
A fresh Login after pardon can restore the player's inventory as soon
as their prior Play session retires.
Dated profile and IP bans take effect until their saved expiry. A lookup
prunes expired entries from live admission policy and preserves the ban file.
`banlist` shows the current in-memory entries with profiles first, and
`banlist players` and `banlist ips` show the individual lists.

Offline 26.2 Java connections use the profile UUID for profile bans and
whitelist membership at Login and when entering Play. A matching configured
operator UUID passes the whitelist checks. The `white-list` property sets
admission policy at startup. `/whitelist on` and `/whitelist off` save the
new value in the configured properties file. `/whitelist list` follows
Java's UUID-based ordering. When the whitelist is active,
offline 26.2 Login checks profile bans, whitelist membership, IP bans, and
capacity in that order. Offline 26.2 IPv4 refusals use literal custom text
or the translated default when the saved ban omits its reason. The
`ban-ip` command omits the saved reason when called without one. A player
or RCON operator issuing `ban-ip` on a connected address sends the
address-banned Play Disconnect to the affected connections. With
`enforce-whitelist=true`, enabling or reloading the whitelist or removing
an entry disconnects connected Play players absent from the current list,
including unlisted operators. An admitted offline 26.2 operator can use a
name from `usercache.json` or a previously admitted player with `/ban`,
`/pardon`, `/whitelist add` and `/whitelist remove`. These commands use the
resolved profile UUID and name. A 26.2 Java operator can also add the
current players with `/whitelist add @a` and filter by name with
`/whitelist add @a[name=Name]`.
For an unseen name they derive and cache the lowercase offline profile.
An ordinary Play admission also writes or refreshes the player's cache
entry. The file stores up to 1,000 of the most recently used profiles.
Login derives its offline UUID from the exact spelling entered.
For IPv6, `ban-ip <player>` stores the bare address and disconnects the
player. Go enforces that address on reconnect and accepts both `::1` and
`[::1]` forms with `pardon-ip`. Java 26.2's measured IPv6 reconnect admits
the banned address and its pardon command rejects both literals. Existing
Go bracketed rows continue to work when loaded.

An operator entry with `bypassesPlayerLimit: true` in `ops.json` can exceed
the configured limit during ordinary Java Login, Login after an enabled
Transfer, and return from a server-triggered Configuration hold. The server
matches the offline UUID or the verified online UUID. The flag is independent
of the operator's command permission level.

For 26.2 Login, an embedding can set `SelectLoginJavaCookie` before Serve.
It selects one key after the server checks and reserves the identity,
and receives the client response through a buffered result channel. Return
promptly and collect the result outside the selector. Requests precede Set
Compression and use `KeepAliveTimeout` as their read budget. Online requests
travel inside the verified connection's encrypted stream.

Go embeddings can call `StoreJavaCookie` and `RequestJavaCookie` by player
name during 26.2 Play. Keys are Minecraft identifiers and values are
client-side bytes up to 5 KiB. Store success confirms outbound queue
admission. A request delivers one result on a buffered channel and closes
it. `Present` distinguishes a missing cookie from an empty value. Call
and wait outside synchronous simulation hooks. A second request returns
`player.ErrBusy` until the previous response arrives or the connection
leaves Play. Leaving Play completes a pending request with `net.ErrClosed`.
The official 26.2 client retained a stored cookie across an offline Transfer
between two mc-go servers and returned it to the destination during Login.

During an acknowledged 26.2 Configuration hold, embeddings can use
`StoreHeldJavaCookie` and `RequestHeldJavaCookie` by profile UUID. They use
the same keys, size limit and buffered result as the Play methods.
`FinishJavaReconfiguration` returns false while a cookie request is
pending. A held disconnect completes the request with `net.ErrClosed`.
After the client acknowledges Finish, the server checks profile bans,
current whitelist membership and offline 26.2 IPv4 bans before returning
to Play. A configured operator UUID passes the whitelist check. A refusal
sends the corresponding typed Play Disconnect and closes the connection.

For initial 26.2 Configuration, an embedding can configure
`SelectInitialJavaCookie` before Serve. The selector receives the login profile,
its admission ID and a result channel. Return nil to skip the exchange, or
return a key to request with optional Store bytes. Return promptly and collect
the result outside the selector. The exchange runs after conduct and resource
pack completion and uses `KeepAliveTimeout` as its time budget.

The last Client Information packet in Configuration sets the player's visible
skin parts and main hand on join. Changes made in Play update the player and
clients tracking them. Tab-list rows carry the current game mode, hat visibility and
measured latency. Play updates reach every connected Play client.
Chat Visibility from Configuration or Play controls which chat messages the
client receives. System mode keeps system messages and action bars. Hidden
mode keeps action bars and returns a disabled-chat notice for attempted chat.

Incoming transfers are disabled by default. Set `accepts-transfers=true` to
accept the transfer handshake and continue through the server's usual login.
Set `enable-status=false` to close server-list status connections without a
reply while continuing to accept logins.
Set `network-compression-threshold` to the minimum packet size to compress
after login negotiation. The default is 256 bytes. Negative values disable
compression, and zero compresses every subsequent packet.
Set `resource-pack` to a pack URL to offer it during configuration.
`resource-pack-id`, `resource-pack-sha1`, and `resource-pack-prompt`
can supply the pack UUID, hash, and JSON prompt. With
`require-resource-pack=true`, declining the offer disconnects the client.
Server embeddings can call `PopResourcePack` to remove one pack by UUID or
pass nil to clear all server resource packs on connected 26.2 clients.
`PushClientResourcePack` offers a pack to a named 26.2 client in initial
Configuration or Play.
Before Finish Configuration, embeddings can call `ShowConfigurationDialog`
with an unnamed NBT dialog definition for a connecting 26.2 client or call
`ClearConfigurationDialog` to dismiss the current dialog.
In Play, `ShowPlayDialog` sends an inline unnamed NBT dialog definition to
a named 26.2 client, and `ClearPlayDialog` dismisses it.
Embeddings can call `SendClientMapUpdate` in Play to send a rectangular map
color patch, replace decorations, or send both in one packet.
`StoreClientCookie` sends a namespaced cookie of up to 5,120 bytes to a named
26.2 client in initial Configuration or Play.
`RequestClientCookie` retrieves a cookie in either phase and reports whether
the client has a value. Embeddings can use `SetLoginCookieRequest` to register
an optional cookie exchange before Login Success.
`SetLoginCustomQueries` configures optional Login plugin transactions with
an opaque response callback for each request.
`SendClientPing` queues a signed 32-bit Ping token in either phase for the
client to echo in Pong.
`SendClientReportDetails` sets the client's custom crash-report details in
initial Configuration or Play. Pass an empty map to clear the details.
`TransferClient` asks a named 26.2 client to connect to another server from
initial Configuration or Play. The destination must accept transfer logins.
In Play, `SetClientTabList` sets the tab-list header and footer, and
`UpdateClientChatCompletions` adds, removes, or replaces custom chat suggestions.
`SendClientCustomPayload` queues a plugin message in either phase.
`DeleteClientChat` removes a signed message during Play. Embeddings can clear
retained chat with `ResetConfigurationChat` or `ReconfigurePlayerWithChatReset`.
Set `initial-enabled-packs=vanilla,minecart_improvements` to advertise the
experimental minecart feature to 26.2 clients and send the cart simulation's
movement as interpolated track steps.
Set `enable-code-of-conduct=true` and put UTF-8 locale files such as
`codeofconduct/en_us.txt` in the server directory to require acceptance
during configuration. The server uses the client's locale, then `en_us`,
then the first available file in filename order.
Set `bug-report-link` to an HTTP or HTTPS URL to include a bug-report entry
in the client's Server Links menu.
`SetClientServerLinks` replaces that menu for a named 26.2 client in initial
Configuration or Play, with built-in link types or custom text labels.
Set `hide-online-players=true` to omit the player sample while keeping the
online count and capacity in the server-list response.
Put a 64-by-64 `server-icon.png` in the server directory to include an icon
in Status and Play Server Data. The world directory's `icon.png` is the
fallback when the server icon is absent.
In a visible sample, players who disable Allow Server Listings appear as
anonymous entries. The last Client Information packet before the Finish
Configuration acknowledgment sets the player's initial preference.

```sh
printf 'online-mode=false\n' > server.properties
./mc-go
```

Join with a vanilla 26.1 or 26.2 client at `localhost:25565`; the server
runs offline mode, so any username works.

Java profile metadata is available through `server.JavaProfiles`. Both profiles
share one authoritative world and 26.2 gameplay rules. The 775 block mapping
represents 29,873 states; 2,493 newer states have no exact representation. Strict
mandatory-state failures retire the affected viewer; projection never
substitutes or rewrites authoritative state, and compatible viewers continue.
Some newer optional counters, attributes and cosmetics are omitted. The server
rejects unknown or unmodeled component input before mutation. This does not
establish complete 26.1 gameplay or client-physics parity.

Public `frontend.Core.Admit` accepts a trusted frontend's authenticated profile
and returns an `api/player.Connection` controlling that avatar. Java observers
see the same authoritative entity. A detached player snapshot precedes ordered,
revisioned presence, movement and correction updates, including Java dimension
and mode changes. Updates coalesce committed state at ownership boundaries;
they do not report every intermediate setter. Avatars support presence and
movement only: no inventory,
combat, survival simulation, persistence or world/chunk replication. Frontends
remain responsible for transport, authentication and authorization.

The attachment and admission context own each connection's lifetime. Detachment
now revokes retained `Core.Snapshot` and `Core.Execute` handles as well as avatar
connections; earlier releases retained those core handles until server shutdown.
Other attachments continue. Queue defaults are 128 updates and 1 MiB of queued
detached values; overflow retires the affected avatar. Dequeued adapter copies
and total process memory are outside this budget. One admission per attachment
and one move per connection can wait for simulation ownership; concurrent calls
return `player.ErrBusy`. Cancellation is rechecked before commit, but cannot
interrupt that mutex wait. `Next` cancellation and `Close` signal immediately;
retirement completes under simulation ownership.

Frontends can type-assert their supplied Core to the optional `frontend.Blocks`
capability.
`WatchBlocks` returns a fixed, finite box of canonical block states, followed
by ordered final-state deltas. A view contains at most 65,536 cells; snapshots
carry an immutable catalog for resolving runtime handles to complete state keys.
This covers owner-committed gameplay, commands and typed edits, including owned
direct block writes/restores. Snapshot capture and registration share that owner;
raw concurrent world access is not a new atomic transaction API. Views omit
lighting, block entities/NBT, entities and moving windows. Overflow terminates
the affected view while avatars and other views continue.

`EditBlock` is a privileged single-cell operation using an explicit dimension,
complete canonical state key and optional expected-state comparison. It reuses
the existing write side effects; it is not player placement or a rollback
transaction. Plugins can veto or modify this typed entry point and submit
callback-safe deferred edits with one completion receipt. The result describes
that edit's immediate side effects, independently of later scheduled changes
or coalesced stream revisions. Existing frontend interfaces and legacy block
observations remain compatible.

JSON block override saves write complete canonical state keys in version 2 and
read historical version 1 IDs through their 776 mapping. Native region-format
persistence keeps its existing names/properties encoding. Legacy item JSON
numeric persistence has not been migrated to catalog-independent keys.

Public `SaveWorld` in compact `-world` mode captures overrides under ownership,
then writes the detached snapshot outside it while the caller waits. Public
`-world-dir` saves also capture native world, entity and player state before
writing outside ownership. Capture can still pause gameplay and increase memory;
owned disconnect saves and `/save-all` still wait under ownership.
Native worlds preserve the rain and thunder flags and all three weather
timers across restarts. Cold joins receive the restored weather before the
initial chunk stream.
Filled maps share one ID sequence across dimensions. Native world saves
preserve the sequence and newly created map records across restarts and between
mc-go and official 26.2, including maps created by cartography and crafting.
Locked and decorated maps send their saved pixels even in an unselected
inventory slot. Explorer maps show the destination and track the player
beyond the map edge. An active explorer marker prevents scaling a copy
with a ring of paper. A cartography table still offers scaling. Terrain
changes made with a map in either hand persist in its native record.
A locked copy keeps its original pixels.

When scaling a map with a ring of paper, Shift-clicking with no space
leaves the scaled map in the result slot. Making room and trying again
transfers that same map. With room on the first Shift-click, a second
map ID is also allocated and the first goes to the player.
On Linux and macOS, completed native saves check the world filesystem and
notify connected 26.2 operators with permission level 3 or higher when
available space falls below 64 MiB. Each notification uses the current operator list,
including changes made after login.
Public `SaveServerData` also writes a detached player/block-entity JSON snapshot;
its schema-three numeric item IDs are unchanged, and remembered offline players
survive subsequent saves. A committed newer Java session also prevents delayed
older cleanup from overwriting its remembered and native player state. Ordinary
disconnects and native player-file loading synchronize remembered aliases for
that UUID before later offline saves. Native player files preserve fractional
rotation, health, absorption, experience progress, food saturation and
exhaustion across cold joins in both directions between mc-go and official 26.2.
Personal Score also survives native handoffs. XP point awards update the
score shown on the death screen, and keep-inventory respawns retain it.
The initial Play slot reflects the saved hotbar selection, including
nonzero slots.
The normal Overworld save handoff checks terrain edits and the saved player
pose through mc-go, official 26.2 and back to mc-go.
Native player fall distance retains double precision across the same handoff
and uses vanilla's per-move rounding for landing damage.
A restored ordinary airborne pose opens with zero live velocity. Gravity and
drag advance on the player's first admitted frame. Restored poses resting on
solid support settle through the same player tracker.
Cold joins restore the player's look direction for the owner and observers and
announce the saved portal cooldown in Join Game. Player frames advance the
cooldown while the player is clear of portals. A cold join with saved zero
health also restores the dead body and accepts the client's respawn request.
The handoff checks native dead-player files written by both servers.
The owner's opening entity metadata and Health packet both reflect saved
health, including fractional values and zero.
The admitted dead body's age and Play Time advance on player frames,
including while world time is frozen. The death animation ends at age 20
and both sides remove entity tracking while the client can still respawn.
When a late dead body loads from a save, an existing watcher sees its
retirement. The returning player sees that watcher after accepted movement.
A cold join sends saved effects before the opening attributes, health and
chunk batch. Saved absorption also sends the pool and restored cap before
health and experience.
See [ARCHITECTURE.md](ARCHITECTURE.md#compact-world-saves) for ordering,
shutdown and persistence boundaries.

## Testing

```sh
go build ./...
go vet ./...
go test ./...                          # core, public APIs and Java-free TCP checks
MCGO_BLACKBOX=1 go test -tags blackbox -timeout 45m -count=1 ./tests/blackbox/
```

The [runtime verification matrix](GOAL.md#runtime-verification) records
concurrency checks, benchmark workloads and reproduction commands. The
generated-terrain cold join workload uses `MCGO_BLACKBOX=1` and runs without
Java.
Initial joins in the built-in Normal Overworld with structures disabled
prepare raw terrain on bounded workers while the simulation can serve
existing players.
Parity tests verify functional behavior, including ordering and tick-based
rules. Wall-clock deadlines catch stalls, and benchmarks track performance.
The furnace and hopper save tests wait for chunk (0, 0) to load and for
the official server to confirm each disk flush. Before saving, they
check the last input slot in the live world and change a distant air
cell to stone and back. They then check the starting slots on disk
before comparing the two servers' results.
For example, `TestBlockEntityPiggybackParity` observes each chest, sign and
furnace update before placing the next block. It checks the exact bytes and
requires the sign data immediately after the sign's block update.

The firework and player hurt sound probes wait for a positive
`minecraft.custom:minecraft.play_time` score before using it as a clock.
They can run with the level frozen because player frames still advance.
The sound probe checks both listeners and the result of each hit.
The mob sound test waits for the summon and a matching selector. It
captures each hit through its command reply and steps the world 12
ticks before the kill. It also exercises four fish and a small sulfur
cube.

The tool-wear and attack replays confirm the player's position and
equipment before acting. They follow player time through the digs and
swings and check the main-hand break event, attack sounds and health.

Differential blackbox tests boot mc-go and the vanilla jar and compare wire
behavior using scripted protocol clients. The suite also exercises mc-go
directly in tests that need a single runtime. Paired tests start vanilla
first. The local Go server binds an available loopback port and keeps
that socket through setup, readiness checks and the test.
Oracle comparisons skip with
an explicit reason unless `MCGO_BLACKBOX=1` is set and Java and the oracle jar
are available. Environment knobs:

- `MCGO_VANILLA_JAR` — path to the oracle jar (default
  `vanilla/server-26.2.jar`).
- `MCGO_VANILLA_775_JAR` — optional 26.1 oracle for the measured
  775 profile (default `vanilla/server-26.1.jar`).
- `MCGO_DEDICATED_CONSOLE_BINARY` — absolute path to a built `mc-go`
  executable for the dedicated stdin, shutdown and native Statistics
  handoff tests, including `TestNativeStatisticsHandoff`.
- `MCGO_TARGET=host:port` — run the same suite against an already
  running external server instead of an in-process mc-go; this is how
  other implementations get parity-checked. Fixtures that seed player files
  or configure the embedded server run with local targets.

`TestPotAndBannerUpdatesParity` sets `random_tick_speed` to zero before
covering grass with the test floor. This keeps unrelated dirt changes
out of the single-block update comparison.

The test package is also discoverable without `-tags blackbox`. Oracle
comparisons explicitly skip when their prerequisites are absent; tests never
download the jar. A default test run therefore does not establish vanilla
parity for skipped scenarios. For a Java-free check of another TCP endpoint:

```sh
go run ./cmd/mc-conformance -endpoint 127.0.0.1:25565
```

The default profile checks status and ping. Opt into offline login,
configuration and rejection checks with an endpoint manifest; see
[conformance/README.md](conformance/README.md) for capabilities, report
statuses and limitations.

The handshake address is limited to 255 UTF-16 code units, and the handshake
packet must end after the next-state field.
Packet frame lengths use at most three VarInt bytes, for a maximum encoded
body of 2,097,151 bytes. A compressed packet can inflate to 8,388,608 bytes.
mc-go accepts one status request per connection. It closes the connection on
duplicate status requests or trailing bytes in a status request or ping.
Malformed Login Start and Encryption Response packets produce a Login
Disconnect before compression. Protocol 776 checks username length in
UTF-16 code units and accepts printable non-space ASCII characters.
When `prevent-proxy-connections` is enabled, online login includes the
client IP in the session-server lookup. A rejected session and an
unavailable session service send their respective encrypted disconnects.
The Login Acknowledged and Finish Configuration acknowledgment packets must
have empty bodies to advance to the next protocol state.
An unsolicited Configuration Acknowledged packet or an unregistered Play
packet ID disconnects a 26.2 client.
In packet identifiers, the exact namespace `..` is invalid. For example,
`..:entry` causes a decode error. The unqualified name `..` is a path
in the default namespace and passes the identifier check. File-backed
templates have additional path checks.
An embedding host can call `Server.ReconfigurePlayer(name)` to move a 26.2
client out of Play, finish Configuration, and return it on the same
connection with its existing registry data. The call reports whether the
server queued the transition.
Unregistered packet IDs in 26.2 Login and Configuration also trigger a
disconnect. During either phase's final acknowledgement window, the server
closes the connection without a Disconnect packet.
An invalid Known Packs reply triggers a Configuration Disconnect before
registry data is sent.
Unsolicited Cookie Responses trigger a disconnect in Login, Configuration,
and Play. While awaiting an acknowledgement of Login Success or Finish
Configuration, the server closes the connection without a Disconnect packet.
When a 26.2 client echoes the advertised core pack exactly, the server
sends built-in registry entry names in wire order and the client supplies
their data from its local core pack. Server-authored registry overrides
still carry their data in the packet. Other valid replies receive full registry data.
When a player creates a map that lands in their unselected inventory, the
server sends the initial blank color patch and player marker. The unselected
map receives marker-only updates as the player moves out of range and back.
Holding an unlocked map in either hand paints terrain at scales 0 through 4.
Tests cover Overworld surfaces, the Nether ceiling pattern and an edited
platform in the End. A copy in storage receives other players' edits but
doesn't explore. Returning carriers rejoin at the end of the marker list.
Banner interactions and map display in item frames remain incomplete.
Ordinary and calibrated sculk sensors start with a last vibration
frequency of zero. Setting a frequency through `/setblock` preserves
the supplied integer in live queries, saves and creative data picks.
Removing the field resets it to zero.
The 26.2 game-event debug subscription reports events that reach sculk
sensor listeners to authorized players tracking the source chunk.
The hive debug subscription reports occupant count, honey level and smoke
state for hives in streamed chunks.
The bee debug subscription reports hive and flower positions for tracked
bees with AI disabled.
The raid debug subscription reports raid centers by streamed chunk and
updates the list when a raid starts or ends.
Raid and hive debug snapshots follow the columns the client has received,
including the outer row and column at negative fractional positions.
Moving away and back or resubscribing restores the visible values.
Server embeddings can update the live chunk and simulation distances with
`SetViewDistance` and `SetSimulationDistance`. Connected 26.2 clients receive
distance updates, and joining clients receive the current values in Join Game.
Both fields preserve signed 32-bit settings, including zero and repeated
updates. A value outside that range in `server.properties` defaults to 10.
The server limits the effective view distance to 2–32 and honors a smaller
client request down to 2. Until a client sends its settings, the terrain
radius defaults to 2 and the entity tracking cap is 32 blocks. A tracked
living entity that moves past that cap inside its section still sends
movement. Moving into a new 16-block section, even vertically, checks
horizontal distance again. With no change in ground state, a command
teleport can use a relative move from −8 up to just below +8 blocks on
each axis. Receiving a column does not by itself bring all its entities into view. In a frozen world,
a teleport across a section boundary refreshes which entities the player
can see. A teleport inside one section can leave that list unchanged until
the next movement packet. The measured windows contain 49 columns at distance 2, 733 at 13 and 3,725 at 32. The
unmodified client also verified
1,873 columns at distance 22 before and after two teleports. Individual packet
order, cold resends and simulation at unusual settings remain under test.
The scripted movement tests read all 49 opening column coordinates at
distance 2 before moving. They acknowledge the first nine and check the
next 40 against the remaining positions in the window.
Removing the last light source from an isolated section clears its
brightness, including light that reached a neighboring chunk. Clients at
the edge of the view receive the light update even when all four masks
are empty. Placing another source elsewhere in that section starts with
the old source gone. The light tests also follow water from height 40 to
the ground and across the floor. They compare the full light updates
in three columns at the edge of the client's view. A separate comparison
runs with the clock advancing normally, following both neighboring
columns until the light at floor level changes.
The protocol 776 writer waits for each batch's columns before sending its
opening marker. It combines frames in a 64 KiB buffer while retaining the
client's requested rate, compression settings and queue limits.
During `/tick freeze`, chunk streaming continues within the client's
acknowledgement credits. Periodic world-age sync follows server ticks and
reports a constant world age while frozen.
On protocol 776, mc-go validates Play Chat Message framing and limits
the message to 256 UTF-16 code units. Slash-prefixed Chat Message text is
relayed as chat. The unsigned Chat Command packet carries one string of up
to 32,767 UTF-16 code units.
Command Suggestion requests allow up to 32,500 UTF-16 code units. Empty
results have a zero replacement range. Operator message and teleport
selector suggestions include translated tooltips.
The 26.2 game-rule screen sends a list of rule edits. Valid edits apply in
packet order, and operators receive a message for each accepted entry. The
client requests the current table separately. Recipe-book settings are
restored when the player reconnects.
The server verifies 26.2 chat session certificates with Mojang's public
player-certificate keys. It announces verified sessions in Player Info
Update. With online mode and `enforce-secure-profile` enabled, the server
advertises secure chat while the certificate keys are available. Players
can join and run commands such as `/list` before their chat key is verified.
Chat messages and signable commands require a verified key in that mode.
Signed Player Chat preserves the original signature, timestamp,
and salt. The server tracks each recipient's acknowledgements and
signature cache. Direct signed `/me`, `/say`, `/msg`, `/tell`, `/w`,
`/teammsg`, and `/tm` arguments use the same chain as ordinary chat.
Private and team messages use separate wire decorations for the sender
and addressed players. An offline client can use the signed-command
envelope without a key and receive unsigned Player Chat. Signatures are
rejected for commands reached through a redirect to the command root.
Client Information controls player chat visibility. Full mode receives player
chat. System-only mode can send it. Hidden mode returns a chat-disabled
message when the player tries to send chat.
With chat colors disabled the server still sends color and emphasis.
All three particle settings receive nearby normal and forced smoke. In
offline play, switching the text filter changes which sign lines players
can edit. Signing a book still sends a single version of its title and pages.

Play Ping Requests and Keep Alive replies must contain exactly one eight-byte
value. The server keeps one Play Keep Alive challenge outstanding at a time.
By default it sends challenges 15 seconds apart and allows 15 seconds from
delivery for the matching echo.
The latency shown in the player list weights the previous value three to one
against the latest keepalive round trip. The server broadcasts the player
list's latency entries together every 601 server ticks, in the order the
players entered Play.
On disconnect, nearby viewers see the departing player's entity removed
before the player-list entry disappears. Distant viewers receive only the
list removal. This also applies to kicks and to a new login that replaces
the old connection. A replacement publishes the profile again before
spawning the new player entity. A nearby 26.1 viewer also sees entity
removal before list removal on a normal disconnect. The 26.2 operator
who kicks a player sees the leave notice before command success.
Server embeddings can call `SetPlayerListPresentation` to change a 26.2
player's list visibility, display name and order for connected and
newly joining clients.
Configuration uses the same heartbeat while waiting for the client's Known
Packs reply, conduct acknowledgment, or resource-pack status. A matching
reply to an outstanding challenge remains valid after Finish Configuration.
The server gives the client 15 seconds to acknowledge Finish Configuration.

Before publication, validate a clean export of the actual committed tree with
`git archive HEAD`, build it, and run the public `server` package tests. Their
separate consumer module imports the runtime constructor, profile metadata and
canonical registry API; working-tree success alone can miss ignored sources.

Single test:

```sh
MCGO_BLACKBOX=1 go test -tags blackbox -count=1 -run TestEnderStareParity ./tests/blackbox/
```

For playtesting mc-go with a real (unmodified, offline-mode) 26.2
client see `.agents/skills/testing-mc-go-real-client/SKILL.md`.


In generated worlds with structures enabled, `/locate structure` also handles
the ten destination tags for cartographer maps. It reports the selected
structure and coordinates even after an explorer search has used that location.

Recent bounded gameplay support includes persistent natural swamp-hut residents,
`/place structure` for swamp huts, desert pyramids (cellar, chests and
suspicious sand), jungle pyramids (moss selector, traps, chests and
dispensers), igloos (top/laboratory templates, chest, sign and furnace),
ocean/beached shipwrecks (supply/treasure/map chests), cold/warm ocean ruins
(large/cluster ruins, archaeology blocks and underwater ruin chests) and
jungle/swamp/desert ruined portals (portal chests) and nether fortresses (bridge/
castle pieces, nether-bridge chests and blaze spawners); correct `/fill`
result counts and loaded endpoint checks; and player powder-snow freezing while
world time is paused.
Native item saves preserve modeled fireworks, instrument removal, ominous
banners and explicit black dye. Missing base mount bounds and selected static
seats use measured dimensions and precision. These are measured subsets; see
`GOAL.md` for their tests and remaining
world, gameplay and compatibility gaps.

Ocean ruined portals are also available through `/place structure` on flat and
standard normal overworlds. Coldness follows the original generator biome even
after `/fillbiome` edits. Normal placement uses the actual terrain seed, including
zero. Standard ruined portals also support selected surface and underground
setups in the standard normal overworld; other generator and dimension contexts
remain unsupported.

NPC `/tag` mutations retain canonical string-list NBT through world save and
cold reload, including duplicate rejection and removal of the last tag. Native
storage decoding accepts measured Go output; broader lifecycle parity remains
scoped to the tests recorded in `GOAL.md`.


Creeper effect clouds retain a fixed copy of the source's remaining effect
duration for every recipient, scaled to one quarter; infinite source effects
remain infinite. Native checks bind actual source/cloud IDs, early and delayed
cow doses, an outside no-dose control and eventual cloud retirement. This covers
copied dose lifetime; source effects expiring on the exploding tick, complete
cloud damage attribution and broader explosion behavior remain separate.
