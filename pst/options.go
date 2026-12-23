package pst

import (
	"math"

	"recursiveai.org/go/onemail/pst/ltp"
	"recursiveai.org/go/onemail/pst/ndb"
)

// Limits bound what reading a store may use. A zero field keeps the default; a
// negative one removes the limit. Each value is the largest accepted.
//
// Reaching a limit is not an error: what is over it is left out and a defect
// records that.
type Limits struct {
	// MaxFolderDepth is the number of levels of folders below the root folder.
	// Default 256.
	MaxFolderDepth int
	// MaxFolders is the number of folders of a store. Default 100,000.
	MaxFolders int
	// MaxProperties is the number of properties of one folder, message,
	// recipient or attachment. Default 1,048,576.
	MaxProperties int
	// MaxRecipients is the number of recipients of one message. Default 65,536.
	MaxRecipients int
	// MaxAttachments is the number of attachments of one message. Default
	// 65,536.
	MaxAttachments int
	// MaxEmbeddingDepth is the number of levels of messages embedded below a
	// message of a folder. Default 32.
	MaxEmbeddingDepth int
	// MaxEmbeddedMessages is the number of embedded messages of one message of
	// a folder, all levels together. It stops a small file whose messages hold
	// each other from expanding without bound. Default 10,000.
	MaxEmbeddedMessages int
	// MaxExpandedBytes is the number of bytes one message may load, embedded
	// messages included: its heaps, the values held outside them as their
	// data trees list them, and 512 for each recipient, attachment and
	// embedded message. A value that does not fit is left out, so that an
	// attachment has no data. Default 64 MiB, or 4 times the file (32 times
	// one with compressed blocks) if that is more.
	MaxExpandedBytes int64
	// MaxWalkBytes is the same bound for all messages of a store together,
	// each counted once however often it is read. A store may name the same
	// data from any number of messages; this keeps what reading it, and
	// converting it, costs in proportion to the file. A message that does not
	// fit is listed with the cells of its table row only. Default 256 MiB, or
	// 16 times the file (32 times one with compressed blocks) if that is more.
	MaxWalkBytes int64
	// MaxWalkObjects is the number of recipients, attachments and embedded
	// messages of all messages together, each message counted once. Default
	// 65,536, or one for each 64 bytes of the file if that is more. The rows
	// of folder tables, which tables sharing their data multiply, are bounded
	// apart from it at one for each 16 bytes of the file and at least
	// 1,048,576; a negative value removes that bound too.
	MaxWalkObjects int
	// MaxFolderName is the number of bytes of a folder's name; a longer one
	// is cut. Default 1,024.
	MaxFolderName int
	// MaxNamedProperties is the number of entries read from the name-to-ID map.
	// Default 32,768.
	MaxNamedProperties int
	// MaxMessageBytes bounds the memory the properties of one message of a
	// folder may take, with its recipients, attachments and embedded messages:
	// the heaps they are read from and an allowance for each property and
	// value. Values read from the file when asked for are not counted. Default
	// 256 MiB.
	MaxMessageBytes int64
	// MaxFolderBytes is the same bound for the properties of all folders
	// together, which a [Store] keeps. A folder beyond it has its name alone.
	// Default 256 MiB.
	MaxFolderBytes int64
	// MaxDefects is the number of defects a [Store] keeps from this layer and
	// the list and table layer. Further ones are counted by
	// [Store.DroppedDefects] and replaced by a single
	// [recursiveai.org/go/onemail/item.DefectLimitExceeded]. Default 10,000.
	MaxDefects int
	// Database bounds the node database.
	Database ndb.Limits
	// Structure bounds each heap, B-tree and table. Its MaxValueBytes is also
	// the longest value kept in a heap that is read; longer values held in
	// subnodes are still streamed.
	Structure ltp.Limits
}

// DefaultLimits returns the limits used when none are given.
func DefaultLimits() Limits {
	return Limits{
		MaxFolderDepth:      256,
		MaxFolders:          100_000,
		MaxProperties:       1 << 20,
		MaxRecipients:       1 << 16,
		MaxAttachments:      1 << 16,
		MaxEmbeddingDepth:   32,
		MaxEmbeddedMessages: 10_000,
		MaxFolderName:       1024,
		MaxNamedProperties:  1 << 15,
		MaxDefects:          10_000,
		MaxMessageBytes:     256 << 20,
		MaxFolderBytes:      256 << 20,
		Database:            ndb.DefaultLimits(),
		Structure:           ltp.DefaultLimits(),
	}
}

// Option configures how a store is read.
type Option func(*Limits)

// WithLimits sets resource limits.
func WithLimits(l Limits) Option { return func(c *Limits) { *c = l } }

func newLimits(opts []Option) Limits {
	var l Limits
	for _, o := range opts {
		o(&l)
	}
	d := DefaultLimits()
	for _, f := range []struct {
		v   *int
		def int
	}{
		{&l.MaxFolderDepth, d.MaxFolderDepth}, {&l.MaxFolders, d.MaxFolders},
		{&l.MaxProperties, d.MaxProperties}, {&l.MaxRecipients, d.MaxRecipients},
		{&l.MaxAttachments, d.MaxAttachments}, {&l.MaxEmbeddingDepth, d.MaxEmbeddingDepth},
		{&l.MaxEmbeddedMessages, d.MaxEmbeddedMessages}, {&l.MaxNamedProperties, d.MaxNamedProperties},
		{&l.MaxDefects, d.MaxDefects}, {&l.MaxFolderName, d.MaxFolderName},
	} {
		switch {
		case *f.v == 0:
			*f.v = f.def
		case *f.v < 0:
			*f.v = math.MaxInt
		}
	}
	for _, f := range []struct {
		v   *int64
		def int64
	}{{&l.MaxMessageBytes, d.MaxMessageBytes}, {&l.MaxFolderBytes, d.MaxFolderBytes}} {
		switch {
		case *f.v == 0:
			*f.v = f.def
		case *f.v < 0:
			*f.v = math.MaxInt64
		}
	}
	// The heaps take their own zero and negative values; the value limit is
	// also applied here.
	switch {
	case l.Structure.MaxValueBytes == 0:
		l.Structure.MaxValueBytes = d.Structure.MaxValueBytes
	case l.Structure.MaxValueBytes < 0:
		l.Structure.MaxValueBytes = math.MaxInt64
	}
	return l
}
