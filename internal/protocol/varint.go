package protocol

import (
	"errors"
	"io"
)

// Minecraft Java Edition uses signed 32-bit VarInts, max 5 bytes.
// See https://minecraft.wiki/w/Java_Edition_protocol/Data_types

var ErrVarIntTooBig = errors.New("varint too big")

func WriteVarInt(w io.Writer, v int32) error {
	u := uint32(v)
	if u < 0x80 {
		if bw, ok := w.(io.ByteWriter); ok {
			return bw.WriteByte(byte(u))
		}
	}
	var buf [5]byte
	_, err := w.Write(AppendVarInt(buf[:0], v))
	return err
}

func ReadVarInt(r io.Reader) (int32, error) {
	if br, ok := r.(io.ByteReader); ok {
		b, err := br.ReadByte()
		if err != nil {
			return 0, err
		}
		if b < 0x80 {
			return int32(b), nil
		}
		result := uint32(b & 0x7F)
		for shift := uint(7); shift < 35; shift += 7 {
			b, err = br.ReadByte()
			if err != nil {
				return 0, err
			}
			result |= uint32(b&0x7F) << shift
			if b < 0x80 {
				return int32(result), nil
			}
		}
		return 0, ErrVarIntTooBig
	}
	var result uint32
	var shift uint
	var b [1]byte
	for i := 0; i < 5; i++ {
		if _, err := io.ReadFull(r, b[:]); err != nil {
			return 0, err
		}
		result |= uint32(b[0]&0x7F) << shift
		shift += 7
		if b[0]&0x80 == 0 {
			return int32(result), nil
		}
	}
	return 0, ErrVarIntTooBig
}

// AppendVarInt appends to dst without allocating a writer.
func AppendVarInt(dst []byte, v int32) []byte {
	u := uint32(v)
	if u < 0x80 {
		return append(dst, byte(u))
	}
	if u < 0x4000 {
		return append(dst, byte(u&0x7F|0x80), byte(u>>7))
	}
	for {
		b := byte(u & 0x7F)
		u >>= 7
		if u != 0 {
			b |= 0x80
		}
		dst = append(dst, b)
		if u == 0 {
			return dst
		}
	}
}

// ReadVarIntFromBytes reads a VarInt from the front of buf.
func ReadVarIntFromBytes(buf []byte) (int32, int, error) {
	if len(buf) == 0 {
		return 0, 0, io.ErrUnexpectedEOF
	}
	if buf[0] < 0x80 {
		return int32(buf[0]), 1, nil
	}
	var result uint32
	var shift uint
	limit := len(buf)
	if limit > 5 {
		limit = 5
	}
	for i := 0; i < limit; i++ {
		b := buf[i]
		result |= uint32(b&0x7F) << shift
		shift += 7
		if b&0x80 == 0 {
			return int32(result), i + 1, nil
		}
	}
	if len(buf) >= 5 {
		return 0, 0, ErrVarIntTooBig
	}
	return 0, 0, io.ErrUnexpectedEOF
}

func VarIntLen(v int32) int {
	u := uint32(v)
	switch {
	case u < 1<<7:
		return 1
	case u < 1<<14:
		return 2
	case u < 1<<21:
		return 3
	case u < 1<<28:
		return 4
	default:
		return 5
	}
}

// Varlongs are the 64-bit variant, max 10 bytes.

func appendVarLong(dst []byte, v int64) []byte {
	u := uint64(v)
	if u < 0x80 {
		return append(dst, byte(u))
	}
	for {
		b := byte(u & 0x7F)
		u >>= 7
		if u != 0 {
			b |= 0x80
		}
		dst = append(dst, b)
		if u == 0 {
			return dst
		}
	}
}

func WriteVarLong(w io.Writer, v int64) error {
	u := uint64(v)
	if u < 0x80 {
		if bw, ok := w.(io.ByteWriter); ok {
			return bw.WriteByte(byte(u))
		}
	}
	var buf [10]byte
	_, err := w.Write(appendVarLong(buf[:0], v))
	return err
}

func ReadVarLong(r io.Reader) (int64, error) {
	if br, ok := r.(io.ByteReader); ok {
		var result uint64
		for shift := uint(0); shift < 70; shift += 7 {
			b, err := br.ReadByte()
			if err != nil {
				return 0, err
			}
			result |= uint64(b&0x7F) << shift
			if b < 0x80 {
				return int64(result), nil
			}
		}
		return 0, ErrVarIntTooBig
	}
	var result uint64
	var shift uint
	var b [1]byte
	for i := 0; i < 10; i++ {
		if _, err := io.ReadFull(r, b[:]); err != nil {
			return 0, err
		}
		result |= uint64(b[0]&0x7F) << shift
		shift += 7
		if b[0]&0x80 == 0 {
			return int64(result), nil
		}
	}
	return 0, ErrVarIntTooBig
}
