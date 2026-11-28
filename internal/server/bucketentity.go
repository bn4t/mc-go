package server

import (
	"math/rand"
	"sort"
	"strconv"
	"strings"
)

// Bucketable.saveDefaultDataToBucketTag's payload. Vanilla stores it in
// the minecraft:bucket_entity_data component as a compound: Health
// always, then each spawn flag only while set (NoAI, Silent, NoGravity,
// Glowing, Invulnerable, PersistenceRequired). Tadpole and Axolotl add
// Age/AgeLocked. mc-go keeps the component as a canonical, comparable
// "Key=value" string sorted by key; ItemStack stays usable with == and
// the encoders render the typed compound back.
//
// Glowing has no modeled entity field (it is a tag, not the glow
// effect). Axolotl/TropicalFish variants travel separately in vanilla,
// so they are not carried in this compound.

// Names and wire IDs measured from Axolotl.Variant on 26.2; an unknown
// wire ID selects lucy, whereas an invalid command name is rejected.
var axolotlVariants = [...]string{"lucy", "wild", "gold", "cyan", "blue"}

func axolotlVariantID(name string) (int32, bool) {
	for i, variant := range axolotlVariants {
		if name == variant {
			return int32(i), true
		}
	}
	return 0, false
}

func axolotlVariantName(id int32) string {
	if id < 0 || id >= int32(len(axolotlVariants)) {
		id = 0
	}
	return axolotlVariants[id]
}

// TropicalFish.Pattern uses sparse wire IDs: six small-body patterns
// and six large-body patterns, each numbered by the high byte.
var tropicalPatterns = [...]string{
	"kob", "sunstreak", "snooper", "dasher", "brinely", "spotty",
	"flopper", "stripey", "glitter", "blockfish", "betty", "clayfish",
}

func tropicalPatternID(name string) (int32, bool) {
	for i, pattern := range tropicalPatterns {
		if name == pattern {
			return int32(i%6<<8 | i/6), true
		}
	}
	return 0, false
}

func tropicalPatternName(id int32) string {
	shape, pattern := id&255, id>>8
	if shape > 1 || pattern < 0 || pattern > 5 {
		return tropicalPatterns[0]
	}
	return tropicalPatterns[pattern+shape*6]
}

func tropicalColorID(name string) (int32, bool) {
	for i, color := range dyeColorName {
		if name == color {
			return int32(i), true
		}
	}
	return 0, false
}

func tropicalColorName(id int32) string {
	if id < 0 || id >= int32(len(dyeColorName)) {
		id = 0
	}
	return dyeColorName[id]
}

// The 22 common pattern/color triples measured from TropicalFish on
// 26.2. Bucket-spawned fish choose from these or a random triple before
// the stack's independently present components are applied.
var tropicalCommonVariants = [...][3]string{
	{"stripey", "orange", "gray"}, {"flopper", "gray", "gray"},
	{"flopper", "gray", "blue"}, {"clayfish", "white", "gray"},
	{"sunstreak", "blue", "gray"}, {"kob", "orange", "white"},
	{"spotty", "pink", "light_blue"}, {"blockfish", "purple", "yellow"},
	{"clayfish", "white", "red"}, {"spotty", "white", "yellow"},
	{"glitter", "white", "gray"}, {"clayfish", "white", "orange"},
	{"dasher", "cyan", "pink"}, {"brinely", "lime", "light_blue"},
	{"betty", "red", "white"}, {"snooper", "gray", "red"},
	{"blockfish", "red", "white"}, {"flopper", "white", "yellow"},
	{"kob", "red", "white"}, {"sunstreak", "gray", "white"},
	{"dasher", "cyan", "yellow"}, {"flopper", "yellow", "yellow"},
}

func randomTropicalBucketVariant() int32 {
	var pattern, base, color int32
	if float64(rand.Float32()) < 0.9 {
		triple := tropicalCommonVariants[rand.Intn(len(tropicalCommonVariants))]
		pattern, _ = tropicalPatternID(triple[0])
		base, _ = tropicalColorID(triple[1])
		color, _ = tropicalColorID(triple[2])
	} else {
		pattern, _ = tropicalPatternID(tropicalPatterns[rand.Intn(len(tropicalPatterns))])
		base, color = int32(rand.Intn(len(dyeColorName))), int32(rand.Intn(len(dyeColorName)))
	}
	return pattern | base<<16 | color<<24
}

// bucketEntityDataString renders one mob's bucket payload.
func bucketEntityDataString(e *Entity, name string) string {
	parts := []string{"Health=" + strconv.FormatFloat(float64(e.Health), 'g', -1, 32)}
	addBool := func(key string, v bool) {
		if v {
			parts = append(parts, key+"=1")
		}
	}
	addBool("NoAI", e.NoAI)
	addBool("Silent", e.Silent)
	addBool("NoGravity", e.NoGravity)
	addBool("Invulnerable", e.Invulnerable)
	addBool("PersistenceRequired", e.PersistenceRequired)
	if name == "tadpole" || name == "axolotl" {
		parts = append(parts, "Age="+strconv.Itoa(int(e.Age)))
		lock := "0"
		if e.AgeLocked {
			lock = "1"
		}
		parts = append(parts, "AgeLocked="+lock)
	}
	sort.Strings(parts)
	return strings.Join(parts, ",")
}

// bucketEntityDataNBT renders the canonical string as the component's
// compound, with the native tag types (Health float, booleans byte,
// Age int).
func bucketEntityDataNBT(data string) map[string]any {
	m := map[string]any{}
	for _, part := range strings.Split(data, ",") {
		key, val, ok := strings.Cut(part, "=")
		if !ok || key == "" || val == "" {
			continue
		}
		switch key {
		case "Health":
			if f, err := strconv.ParseFloat(val, 32); err == nil {
				m[key] = float32(f)
			}
		case "Age":
			if n, err := strconv.Atoi(val); err == nil {
				m[key] = int32(n)
			}
		case "AgeLocked":
			if val == "0" || val == "1" {
				m[key] = int8(val[0] - '0')
			}
		case "NoAI", "Silent", "NoGravity", "Invulnerable", "PersistenceRequired":
			if val == "1" {
				m[key] = int8(1)
			}
		}
	}
	return m
}

// bucketEntityDataFromNBT canonicalizes a bucket-data compound read
// from a slot patch, a save, or an item command.
func bucketEntityDataFromNBT(v any) string {
	m, ok := v.(map[string]any)
	if !ok {
		return ""
	}
	var parts []string
	for _, key := range []string{"Age", "AgeLocked", "Health", "Invulnerable", "NoAI", "NoGravity", "PersistenceRequired", "Silent"} {
		raw, ok := m[key]
		if !ok {
			continue
		}
		switch key {
		case "Health":
			if f, ok := nbtFloat(raw); ok {
				parts = append(parts, "Health="+strconv.FormatFloat(float64(f), 'g', -1, 32))
			}
		case "Age":
			if n, ok := nbtInt32(raw); ok {
				parts = append(parts, "Age="+strconv.Itoa(int(n)))
			}
		case "AgeLocked":
			if nbtTruth(raw) {
				parts = append(parts, "AgeLocked=1")
			} else {
				parts = append(parts, "AgeLocked=0")
			}
		default:
			if nbtTruth(raw) {
				parts = append(parts, key+"=1")
			}
		}
	}
	sort.Strings(parts)
	return strings.Join(parts, ",")
}

// applyBucketEntityData loads a released mob's payload, the native
// Bucketable.loadDefaultDataFromBucketTag plus the Age pair.
func applyBucketEntityData(e *Entity, data string) {
	for _, part := range strings.Split(data, ",") {
		key, val, ok := strings.Cut(part, "=")
		if !ok || val == "" {
			continue
		}
		switch key {
		case "Health":
			if f, err := strconv.ParseFloat(val, 32); err == nil {
				h := float32(f)
				if h > e.MaxHealth {
					h = e.MaxHealth
				}
				if h > 0 {
					e.Health = h
				}
			}
		case "Age":
			if n, err := strconv.Atoi(val); err == nil {
				e.Age = int32(n)
				if name, _ := EntityTypeName(e.Type); ageableTypes[name] {
					e.Baby = e.Age < 0
				}
			}
		case "AgeLocked":
			if val == "0" || val == "1" {
				e.AgeLocked = val == "1"
			}
		case "NoAI", "Silent", "NoGravity", "Invulnerable", "PersistenceRequired":
			if val != "1" {
				continue
			}
			switch key {
			case "NoAI":
				e.NoAI = true
			case "Silent":
				e.Silent = true
			case "NoGravity":
				e.NoGravity = true
			case "Invulnerable":
				e.Invulnerable = true
			case "PersistenceRequired":
				e.PersistenceRequired = true
			}
		}
	}
}
