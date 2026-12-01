package ext4

import (
	"bytes"
	"encoding/binary"
	"testing"
)

type countingInodeReader struct {
	*bytes.Reader
	reads int
}

func (r *countingInodeReader) ReadAt(buf []byte, offset int64) (int, error) {
	r.reads++
	return r.Reader.ReadAt(buf, offset)
}

func TestReadInodeSharesTableBlocks(t *testing.T) {
	const blockSize = 4096
	const inodeSize = 256
	const inodeCount = 32
	data := make([]byte, 3*blockSize)
	for index := range inodeCount {
		start := blockSize + index*inodeSize
		binary.LittleEndian.PutUint16(data[start:], uint16(S_IFREG|index))
	}

	reader := &countingInodeReader{Reader: bytes.NewReader(data)}
	fs := &FileSystem{
		dev:        reader,
		sb:         &SuperBlock{S_inodes_per_group: inodeCount},
		Bgds:       []GroupDescriptor{{BG_inode_table_lo: 1}},
		GroupCount: 1,
		BlockSize:  blockSize,
		InodeSize:  inodeSize,
	}
	for range 2 {
		for index := range inodeCount {
			inode, err := fs.ReadInode(uint32(index + 1))
			if err != nil {
				t.Fatal(err)
			}
			if want := uint16(S_IFREG | index); inode.I_mode != want {
				t.Fatalf("inode %d mode = %#o, want %#o", index+1, inode.I_mode, want)
			}
		}
	}
	if reader.reads != 2 {
		t.Fatalf("read %d inode-table blocks, want 2", reader.reads)
	}
}
