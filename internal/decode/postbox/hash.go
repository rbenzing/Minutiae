package postbox

import (
	"encoding/binary"
	"math/bits"
)

// hashSeed is the app's seed, -137723950 as an int32 (PB/Coding.swift:436).
const hashSeed = 0xF7CA7FD2

// TypeHash is the Postbox type hash of a class name: MurmurHash3 x86-32 of the name's UTF-8
// bytes (no terminator) with the seed 0xF7CA7FD2, blocks read little-endian (design section 4.6).
// It is written from the published algorithm.
func TypeHash(name string) uint32 {
	const (
		c1 = 0xcc9e2d51
		c2 = 0x1b873593
	)
	b := []byte(name)
	h := uint32(hashSeed)
	n := len(b) / 4 * 4
	for i := 0; i < n; i += 4 {
		k := binary.LittleEndian.Uint32(b[i:])
		k *= c1
		k = bits.RotateLeft32(k, 15)
		k *= c2
		h ^= k
		h = bits.RotateLeft32(h, 13)
		h = h*5 + 0xe6546b64
	}
	var k uint32
	switch tail := b[n:]; len(tail) {
	case 3:
		k ^= uint32(tail[2]) << 16
		fallthrough
	case 2:
		k ^= uint32(tail[1]) << 8
		fallthrough
	case 1:
		k ^= uint32(tail[0])
		k *= c1
		k = bits.RotateLeft32(k, 15)
		k *= c2
		h ^= k
	}
	h ^= uint32(len(b)) //nolint:gosec // G115: a class name is far below 4 GiB
	h ^= h >> 16
	h *= 0x85ebca6b
	h ^= h >> 13
	h *= 0xc2b2ae35
	h ^= h >> 16
	return h
}
