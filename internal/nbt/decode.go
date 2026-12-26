package nbt

import (
	"encoding/binary"
	"errors"
	"io"
	"math"
)

var errReadBudget = errors.New("NBT read budget exceeded")

type readBudget struct {
	remaining uint64
	maxDepth  int
}

func (b *readBudget) take(size uint64) bool {
	if b == nil {
		return true
	}
	if size > b.remaining {
		return false
	}
	b.remaining -= size
	return true
}

func readPayload(r io.Reader, tag byte) (any, error) {
	return decodePayload(r, tag, nil, 0, nil)
}

var scalarPayloadCost = [...]uint64{
	TagByte: 9, TagShort: 10, TagInt: 12, TagLong: 16, TagFloat: 12, TagDouble: 16,
}

func decodePayload(r io.Reader, tag byte, budget *readBudget, depth int, remember func(map[string]any, []string)) (any, error) {
	if tag >= TagByte && tag <= TagDouble && !budget.take(scalarPayloadCost[tag]) {
		return nil, errReadBudget
	}
	switch tag {
	case TagByte:
		b, err := readByte(r)
		return int8(b), err
	case TagShort:
		n, err := readUint(r, 2)
		return int16(n), err
	case TagInt:
		n, err := readUint(r, 4)
		return int32(n), err
	case TagLong:
		n, err := readUint(r, 8)
		return int64(n), err
	case TagFloat:
		n, err := readUint(r, 4)
		return math.Float32frombits(uint32(n)), err
	case TagDouble:
		n, err := readUint(r, 8)
		return math.Float64frombits(n), err
	case TagByteArray:
		n, err := readUint(r, 4)
		if err != nil {
			return nil, err
		}
		if n > maxString {
			return nil, ErrBadString
		}
		if !budget.take(24 + n) {
			return nil, errReadBudget
		}
		b := make([]byte, n)
		_, err = io.ReadFull(r, b)
		return b, err
	case TagString:
		return readAccountedString(r, budget, 36)
	case TagList:
		if budget != nil && (depth >= budget.maxDepth || !budget.take(36)) {
			return nil, errReadBudget
		}
		elem, err := readByte(r)
		if err != nil {
			return nil, err
		}
		n, err := readUint(r, 4)
		if err != nil {
			return nil, err
		}
		if n > maxString {
			return nil, ErrBadString
		}
		if budget == nil {
			if elem != TagEnd && !validTag(elem) {
				return nil, ErrUnknownTag
			}
		} else if (n > 0 && !validTag(elem)) || !budget.take(4*n) {
			return nil, errReadBudget
		}
		items := make([]any, 0, n)
		for i := uint64(0); i < n; i++ {
			it, err := decodePayload(r, elem, budget, depth+1, remember)
			if err != nil {
				return nil, err
			}
			items = append(items, it)
		}
		return List{Elem: elem, Items: items}, nil
	case TagCompound:
		if budget != nil && (depth >= budget.maxDepth || !budget.take(48)) {
			return nil, errReadBudget
		}
		m := make(map[string]any)
		var keys []string
		for {
			t, err := readByte(r)
			if err != nil {
				return nil, err
			}
			if t == TagEnd {
				if remember != nil {
					remember(m, keys)
				}
				return m, nil
			}
			if !validTag(t) {
				return nil, ErrUnknownTag
			}
			name, err := readAccountedString(r, budget, 28)
			if err != nil {
				return nil, err
			}
			v, err := decodePayload(r, t, budget, depth+1, remember)
			if err != nil {
				return nil, err
			}
			if budget != nil {
				if _, exists := m[name]; !exists && !budget.take(36) {
					return nil, errReadBudget
				}
			}
			if remember != nil {
				if _, found := m[name]; !found {
					keys = append(keys, name)
				}
			}
			m[name] = v
		}
	case TagIntArray:
		n, err := readUint(r, 4)
		if err != nil {
			return nil, err
		}
		if n > maxString {
			return nil, ErrBadString
		}
		if !budget.take(24 + 4*n) {
			return nil, errReadBudget
		}
		a := make([]int32, 0, n)
		for i := uint64(0); i < n; i++ {
			v, err := readUint(r, 4)
			if err != nil {
				return nil, err
			}
			a = append(a, int32(v))
		}
		return a, nil
	case TagLongArray:
		n, err := readUint(r, 4)
		if err != nil {
			return nil, err
		}
		if n > maxString {
			return nil, ErrBadString
		}
		if !budget.take(24 + 8*n) {
			return nil, errReadBudget
		}
		a := make([]int64, 0, n)
		for i := uint64(0); i < n; i++ {
			v, err := readUint(r, 8)
			if err != nil {
				return nil, err
			}
			a = append(a, int64(v))
		}
		return a, nil
	}
	return nil, ErrUnknownTag
}

func validTag(t byte) bool { return t >= TagByte && t <= TagLongArray }

func writeByte(w io.Writer, b byte) error {
	_, err := w.Write([]byte{b})
	return err
}

func readByte(r io.Reader) (byte, error) {
	var b [1]byte
	if _, err := io.ReadFull(r, b[:]); err != nil {
		return 0, errTrunc(err)
	}
	return b[0], nil
}

func errTrunc(err error) error {
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return ErrTruncated
	}
	return err
}

func writeUint(w io.Writer, size int, v uint64) error {
	var b [8]byte
	switch size {
	case 2:
		binary.BigEndian.PutUint16(b[:2], uint16(v))
		_, err := w.Write(b[:2])
		return err
	case 4:
		binary.BigEndian.PutUint32(b[:4], uint32(v))
		_, err := w.Write(b[:4])
		return err
	case 8:
		binary.BigEndian.PutUint64(b[:], v)
		_, err := w.Write(b[:])
		return err
	}
	return ErrUnknownTag
}

func readUint(r io.Reader, size int) (uint64, error) {
	var b [8]byte
	if _, err := io.ReadFull(r, b[:size]); err != nil {
		return 0, errTrunc(err)
	}
	switch size {
	case 2:
		return uint64(binary.BigEndian.Uint16(b[:2])), nil
	case 4:
		return uint64(binary.BigEndian.Uint32(b[:4])), nil
	case 8:
		return binary.BigEndian.Uint64(b[:]), nil
	}
	return 0, ErrUnknownTag
}

func writeString(w io.Writer, s string) error {
	_, fallback := w.(regionOutput)
	encoded, err := encodeModifiedUTF8(s, fallback)
	if err != nil {
		return err
	}
	if err := writeUint(w, 2, uint64(len(encoded))); err != nil {
		return err
	}
	_, err = w.Write(encoded)
	return err
}

func readString(r io.Reader) (string, error) {
	return readAccountedString(r, nil, 0)
}

func readAccountedString(r io.Reader, budget *readBudget, base uint64) (string, error) {
	n, err := readUint(r, 2)
	if err != nil {
		return "", err
	}
	if n > maxString {
		return "", ErrBadString
	}
	b := make([]byte, n)
	if _, err := io.ReadFull(r, b); err != nil {
		return "", errTrunc(err)
	}
	if budget != nil {
		// Each modified UTF-8 character encodes one UTF-16 code unit.
		units := uint64(0)
		for _, char := range b {
			if char&0xc0 != 0x80 {
				units++
			}
		}
		if !budget.take(base + 2*units) {
			return "", errReadBudget
		}
	}
	return decodeModifiedUTF8(b)
}
