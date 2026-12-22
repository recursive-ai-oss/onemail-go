package ndb

import (
	"bytes"
	"compress/flate"
	"compress/zlib"
	"io"
)

// ReadBlock returns the data of a block of the block B-tree, decompressed and
// decoded. A block that fails a check of its trailer is still returned, with a
// defect; one that cannot be read at all gives nil, a defect and no error. The
// caller owns the result.
func (f *File) ReadBlock(b Block) ([]byte, error) {
	layout := f.header.Layout
	if b.Size > layout.MaxBlockData() || b.Size < 0 {
		f.report(DefectBlockTooLarge, b.Offset)
		return nil, nil
	}
	n := layout.BlockExtent(b.Size)
	if b.Offset < 0 || b.Offset >= f.size {
		f.report(DefectBlockOutOfRange, b.Offset)
		return nil, nil
	}
	if b.Offset > f.size-int64(n) {
		f.report(DefectBlockTruncated, b.Offset)
		return nil, nil
	}
	raw := make([]byte, n)
	if err := f.read(raw, b.Offset); err != nil {
		return nil, err
	}
	t := trailer(raw[n-layout.geometry().blockTrailer:], layout)
	data := raw[:b.Size]
	if t.DataLength != b.Size {
		f.report(DefectBlockSizeMismatch, b.Offset)
	}
	if t.Signature != Signature(b.Offset, t.BID) {
		f.report(DefectBlockSignatureMismatch, b.Offset)
	}
	if t.CRC != CRC(0, data) {
		f.report(DefectBlockCRCMismatch, b.Offset)
	}
	if t.BID.key() != b.BID.key() {
		f.report(DefectBlockBIDMismatch, b.Offset)
	}
	compressed := layout == Unicode4K && !b.BID.IsInternal() && t.UncompressedLength != b.Size
	if compressed {
		var err error
		if data, err = inflate(data, t.UncompressedLength); err != nil {
			f.report(DefectBlockDecompressionFailed, b.Offset)
			return nil, nil
		}
	}
	if enc := f.header.Encryption; !b.BID.IsInternal() && (enc == EncryptionPermute || enc == EncryptionCyclic) {
		if compressed {
			f.report(DefectAmbiguousCompressedEncoded, b.Offset)
		}
		Decode(data, enc, b.BID)
	}
	return data, nil
}

// inflate decompresses a zlib or raw deflate stream that must give exactly n
// bytes, n being at most 65,535.
func inflate(data []byte, n int) ([]byte, error) {
	var r io.Reader
	if len(data) > 2 && data[0]&0x0f == 8 && (int(data[0])<<8|int(data[1]))%31 == 0 {
		z, err := zlib.NewReader(bytes.NewReader(data))
		if err != nil {
			return nil, err
		}
		r = z
	} else {
		r = flate.NewReader(bytes.NewReader(data))
	}
	out := make([]byte, n)
	if _, err := io.ReadFull(r, out); err != nil {
		return nil, err
	}
	return out, nil
}

// lookup finds a block that something refers to.
func (f *File) lookup(id BID) (Block, bool, error) {
	b, ok, err := f.Block(id)
	if err == nil && !ok {
		f.report(DefectBlockNotFound, -1)
	}
	return b, ok, err
}

// BlockData looks a block up and reads it as [File.ReadBlock] does. It returns
// nil, with a defect, when there is no such block.
func (f *File) BlockData(id BID) ([]byte, error) {
	b, ok, err := f.lookup(id)
	if !ok || err != nil {
		return nil, err
	}
	return f.ReadBlock(b)
}

// dataLength returns the length ReadBlock's result will have, 0 for a block
// that cannot be read.
func (f *File) dataLength(b Block) (int, error) {
	layout := f.header.Layout
	if b.Size < 0 || b.Size > layout.MaxBlockData() {
		return 0, nil
	}
	n := int64(layout.BlockExtent(b.Size))
	if b.Offset < 0 || b.Offset > f.size-n {
		return 0, nil
	}
	if layout != Unicode4K || b.BID.IsInternal() {
		return b.Size, nil
	}
	var t [24]byte
	if err := f.read(t[:], b.Offset+n-int64(len(t))); err != nil {
		return 0, err
	}
	return trailer(t[:], layout).UncompressedLength, nil
}
