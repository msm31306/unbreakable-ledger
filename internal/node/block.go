package node

import (
	"encoding/binary"
	"hash/crc32"
)

// Everything the node saves is wrapped in a block:
//
//	checksum  4 bytes  covers everything after it
//	kind      4 bytes  log, marker or snapshot
//	number    8 bytes  blocks count up from 1 with no gaps
//	length    4 bytes  size of the content
//	content
const headerSize = 20

type kind uint32

// The last digit of each kind is the version of the file format.
const (
	kindLog      kind = 0x4C4F4731 // "LOG1"
	kindMarker   kind = 0x4D524B31 // "MRK1"
	kindSnapshot kind = 0x534E5031 // "SNP1"
)

var checksumTable = crc32.MakeTable(crc32.Castagnoli)

func encodeBlock(k kind, number uint64, content []byte) []byte {
	b := make([]byte, headerSize+len(content))
	binary.LittleEndian.PutUint32(b[4:], uint32(k))
	binary.LittleEndian.PutUint64(b[8:], number)
	binary.LittleEndian.PutUint32(b[16:], uint32(len(content)))
	copy(b[headerSize:], content)
	binary.LittleEndian.PutUint32(b, crc32.Checksum(b[4:], checksumTable))
	return b
}

type block struct {
	number  uint64
	content []byte
	size    int64 // on disk, with the header
}

// decodeBlock reads the block at the start of data. It returns false if there
// is no complete, undamaged block of this kind there.
func decodeBlock(k kind, data []byte, skipChecksum bool) (block, bool) {
	if len(data) < headerSize {
		return block{}, false
	}
	size := headerSize + int64(binary.LittleEndian.Uint32(data[16:]))
	if size > int64(len(data)) || kind(binary.LittleEndian.Uint32(data[4:])) != k {
		return block{}, false
	}
	checksum := binary.LittleEndian.Uint32(data)
	if checksum != crc32.Checksum(data[4:size], checksumTable) && !skipChecksum {
		return block{}, false
	}
	return block{
		number:  binary.LittleEndian.Uint64(data[8:]),
		content: data[headerSize:size],
		size:    size,
	}, true
}
