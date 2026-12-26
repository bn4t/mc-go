// Package nbt is a clean-room Named Binary Tag codec, implemented from
// the public spec (https://minecraft.wiki/w/NBT_format). NBT carries
// Registry Data, chunk sections, and item components, so this is the
// foundation of the registry-data milestone.
//
// Value model (all tags covered):
//
//	int8, int16, int32, int64, float32, float64,
//	[]byte (ByteArray), string, List{Elem, Items []any},
//	map[string]any (Compound), []int32 (IntArray), []int64 (LongArray)
package nbt

import (
	"errors"
	"io"
	"math"
	"sort"
)

// Tag type ids.
const (
	TagEnd       byte = 0
	TagByte      byte = 1
	TagShort     byte = 2
	TagInt       byte = 3
	TagLong      byte = 4
	TagFloat     byte = 5
	TagDouble    byte = 6
	TagByteArray byte = 7
	TagString    byte = 8
	TagList      byte = 9
	TagCompound  byte = 10
	TagIntArray  byte = 11
	TagLongArray byte = 12
)

// List is a homogeneous NBT list.
type List struct {
	Elem  byte
	Items []any
}

var (
	ErrUnknownTag = errors.New("nbt: unknown tag")
	ErrBadString  = errors.New("nbt: bad string")
	ErrTruncated  = errors.New("nbt: truncated")
	ErrBadList    = errors.New("nbt: list element type mismatch")
)

const maxString = 1 << 20 // 1 MiB cap for a single string/array

type regionOutput struct{ io.Writer }

// WriteRegion encodes the unnamed root compound of an Anvil record.
// Region storage substitutes an empty string for values that exceed the
// unsigned short length in modified UTF-8. Packet encoders stay strict.
func WriteRegion(w io.Writer, v map[string]any) error {
	return WriteNamed(regionOutput{w}, "", v)
}

// WriteNamed writes a named root tag: type + name + payload.
func WriteNamed(w io.Writer, name string, v any) error {
	tag, err := tagOf(v)
	if err != nil {
		return err
	}
	if err := writeByte(w, tag); err != nil {
		return err
	}
	if err := writeString(w, name); err != nil {
		return err
	}
	return writePayload(w, tag, v, nil)
}

// WriteUnnamed writes a packet-style NBT value: type byte + payload,
// no name. This is the "NBT Tag" protocol type used by Registry Data.
func WriteUnnamed(w io.Writer, v any) error { return WriteUnnamedSeq(w, v, nil) }

// WriteUnnamedSeq uses the supplied insertion order for compound
// keys that occupy the same bucket, including nested compounds and
// list members. A nil order keeps the regular alphabetical tie break.
func WriteUnnamedSeq(w io.Writer, v any, seq []string) error {
	if seq == nil {
		return WriteUnnamedWithOrder(w, v, nil)
	}
	return WriteUnnamedWithOrder(w, v, func(map[string]any) []string { return seq })
}

// WriteUnnamedWithOrder gets each compound's insertion order separately.
// It breaks ties within a bucket. A nil result uses the regular key order.
func WriteUnnamedWithOrder(w io.Writer, v any, order func(map[string]any) []string) error {
	tag, err := tagOf(v)
	if err != nil {
		return err
	}
	if err := writeByte(w, tag); err != nil {
		return err
	}
	return writePayload(w, tag, v, order)
}

// ReadUnnamed reads a packet-style NBT value.
func ReadUnnamed(r io.Reader) (any, error) { return ReadUnnamedWithOrder(r, nil) }

// ReadUnnamedWithOrder reports the original key sequence of each decoded
// compound to remember. Repeated keys keep their first position.
func ReadUnnamedWithOrder(r io.Reader, remember func(map[string]any, []string)) (any, error) {
	tag, err := readByte(r)
	if err != nil {
		return nil, err
	}
	if !validTag(tag) {
		return nil, ErrUnknownTag
	}
	return decodePayload(r, tag, nil, 0, remember)
}

// ValidateOptionalUnnamed checks an unnamed NBT value against the Java
// tag accounting and nesting limits. TAG_End represents an absent value.
// The caller chooses whether the enclosing packet allows trailing bytes.
func ValidateOptionalUnnamed(r io.Reader, byteBudget uint64, maxDepth int) error {
	tag, err := readByte(r)
	if err != nil || tag == TagEnd {
		return err
	}
	budget := readBudget{remaining: byteBudget, maxDepth: maxDepth}
	_, err = decodePayload(r, tag, &budget, 0, nil)
	return err
}

// ReadNamed reads a named root tag.
func ReadNamed(r io.Reader) (string, any, error) {
	tag, err := readByte(r)
	if err != nil {
		return "", nil, err
	}
	name, err := readString(r)
	if err != nil {
		return "", nil, err
	}
	v, err := readPayload(r, tag)
	return name, v, err
}

// OrderedKeys exposes compoundKeyOrder to renderers outside the wire
// writer — /data's pretty print must walk a compound in the same order
// the save form is emitted.
func OrderedKeys(m map[string]any) []string { return compoundKeyOrder(m) }

// OrderedKeysSeq is compoundKeyOrder with an explicit write order:
// HashMap emits same-bucket keys in insertion order, so a compound
// whose put order is known (an entity save, say) renders its keys
// bucket-ascending with seq as the tie-break.
func OrderedKeysSeq(m map[string]any, seq []string) []string {
	idx := make(map[string]int, len(seq))
	for i, k := range seq {
		if _, ok := idx[k]; !ok {
			idx[k] = i
		}
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	cap := 16
	for int(float64(cap)*0.75) < len(keys) {
		cap *= 2
	}
	sort.SliceStable(keys, func(i, j int) bool {
		bi, bj := javaBucket(keys[i], cap), javaBucket(keys[j], cap)
		if bi != bj {
			return bi < bj
		}
		si, sj := len(seq)+1, len(seq)+1
		if v, ok := idx[keys[i]]; ok {
			si = v
		}
		if v, ok := idx[keys[j]]; ok {
			sj = v
		}
		if si != sj {
			return si < sj
		}
		return keys[i] < keys[j]
	})
	return keys
}

// compoundKeyOrder returns the keys of an NBT compound in the order a
// real server's CompoundTag would store them: Java HashMap iteration
// order, which walks hash buckets ascending.
func compoundKeyOrder(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	// HashMap resizes past capacity*0.75.
	cap := 16
	for int(float64(cap)*0.75) < len(keys) {
		cap *= 2
	}
	sort.SliceStable(keys, func(i, j int) bool {
		bi, bj := javaBucket(keys[i], cap), javaBucket(keys[j], cap)
		if bi != bj {
			return bi < bj
		}
		return keys[i] < keys[j]
	})
	return keys
}

// javaBucket computes a String key's HashMap bucket index: the spread
// hash h ^ (h >>> 16) masked by the table capacity.
func javaBucket(s string, cap int) int {
	var h uint32
	for i := 0; i < len(s); i++ {
		h = 31*h + uint32(s[i])
	}
	h ^= h >> 16
	return int(h) & (cap - 1)
}

func tagOf(v any) (byte, error) {
	switch v.(type) {
	case int8:
		return TagByte, nil
	case int16:
		return TagShort, nil
	case int32:
		return TagInt, nil
	case int64:
		return TagLong, nil
	case float32:
		return TagFloat, nil
	case float64:
		return TagDouble, nil
	case []byte:
		return TagByteArray, nil
	case string:
		return TagString, nil
	case List:
		return TagList, nil
	case map[string]any:
		return TagCompound, nil
	case []int32:
		return TagIntArray, nil
	case []int64:
		return TagLongArray, nil
	}
	return 0, ErrUnknownTag
}

func writePayload(w io.Writer, tag byte, v any, order func(map[string]any) []string) error {
	switch tag {
	case TagByte:
		return writeByte(w, byte(v.(int8)))
	case TagShort:
		return writeUint(w, 2, uint64(uint16(v.(int16))))
	case TagInt:
		return writeUint(w, 4, uint64(uint32(v.(int32))))
	case TagLong:
		return writeUint(w, 8, uint64(v.(int64)))
	case TagFloat:
		return writeUint(w, 4, uint64(math.Float32bits(v.(float32))))
	case TagDouble:
		return writeUint(w, 8, math.Float64bits(v.(float64)))
	case TagByteArray:
		b := v.([]byte)
		if err := writeUint(w, 4, uint64(len(b))); err != nil {
			return err
		}
		_, err := w.Write(b)
		return err
	case TagString:
		return writeString(w, v.(string))
	case TagList:
		l := v.(List)
		if l.Elem != TagEnd && !validTag(l.Elem) {
			return ErrUnknownTag
		}
		for _, it := range l.Items {
			tag, err := tagOf(it)
			if err != nil {
				return err
			}
			if tag != l.Elem {
				return ErrBadList
			}
		}
		if err := writeByte(w, l.Elem); err != nil {
			return err
		}
		if err := writeUint(w, 4, uint64(len(l.Items))); err != nil {
			return err
		}
		for _, it := range l.Items {
			if err := writePayload(w, l.Elem, it, order); err != nil {
				return err
			}
		}
		return nil
	case TagCompound:
		m := v.(map[string]any)
		var keys []string
		var seq []string
		if order != nil {
			seq = order(m)
		}
		if seq == nil {
			keys = compoundKeyOrder(m)
		} else {
			keys = OrderedKeysSeq(m, seq)
		}
		for _, name := range keys {
			item := m[name]
			t, err := tagOf(item)
			if err != nil {
				return err
			}
			if err := writeByte(w, t); err != nil {
				return err
			}
			if err := writeString(w, name); err != nil {
				return err
			}
			if err := writePayload(w, t, item, order); err != nil {
				return err
			}
		}
		return writeByte(w, TagEnd)
	case TagIntArray:
		a := v.([]int32)
		if err := writeUint(w, 4, uint64(len(a))); err != nil {
			return err
		}
		for _, n := range a {
			if err := writeUint(w, 4, uint64(uint32(n))); err != nil {
				return err
			}
		}
		return nil
	case TagLongArray:
		a := v.([]int64)
		if err := writeUint(w, 4, uint64(len(a))); err != nil {
			return err
		}
		for _, n := range a {
			if err := writeUint(w, 8, uint64(n)); err != nil {
				return err
			}
		}
		return nil
	}
	return ErrUnknownTag
}
