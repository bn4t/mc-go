package server

import "mc-go/internal/protocol"

// The fuse in the entity save counts down. Tracker entry 19 holds the
// fuse at the last load or ignition, including a non-default value of 0.
type sulfurCubeTimers struct {
	pickup  int32
	fuse    int32
	maxFuse int32
	loaded  bool
}

func (e *Entity) sulfurTimers() sulfurCubeTimers {
	v := e.sulfur
	if !v.loaded {
		v.fuse, v.maxFuse = -1, -1
	}
	return v
}

func loadSulfurFields(e *Entity, pickup, fuse, bucket any) {
	remaining, valid := numericNBTElement[int32](fuse)
	if !valid {
		remaining = -1
	}
	delay, _ := numericNBTElement[int32](pickup)
	flag, _ := numericNBTElement[byte](bucket)
	e.sulfur = sulfurCubeTimers{pickup: delay, fuse: remaining, maxFuse: remaining, loaded: true}
	e.FromBucket = flag != 0
}

func sulfurMetadata(b *protocol.Buffer, e *Entity, last int32, bucket bool) {
	if initial := e.sulfurTimers().maxFuse; initial != last {
		b.Byte(19)
		b.Byte(1)
		b.VarInt(initial)
	}
	if e.FromBucket != bucket {
		b.Byte(20)
		b.Byte(8)
		b.Bool(e.FromBucket)
	}
}
