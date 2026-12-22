package ndb

import (
	"slices"
	"sync"

	"recursiveai.org/go/onemail/item"
)

// Family is the defect family of everything this package reports.
const Family item.Family = "ndb"

// The defects. A defect's offset is that of the page or block concerned, 0 for
// the header, or -1 when there is none. A list cut at Limits.MaxDefects ends
// with [item.DefectLimitExceeded].
const (
	// Header.

	DefectUnknownClientMagic       item.Code = "unknown-client-magic"
	DefectHeaderPartialCRCMismatch item.Code = "header-partial-crc-mismatch"
	DefectHeaderFullCRCMismatch    item.Code = "header-full-crc-mismatch"
	DefectBadSentinel              item.Code = "bad-sentinel"
	DefectUnknownEncryption        item.Code = "unknown-encryption"
	// DefectProtectedContent: the data is protected by Windows Information
	// Protection and is returned as stored.
	DefectProtectedContent item.Code = "protected-content"
	DefectAMapFlagInvalid  item.Code = "amap-flag-invalid"
	DefectFileSizeMismatch item.Code = "file-size-mismatch"
	DefectRootOutOfRange   item.Code = "root-out-of-range"
	// DefectAmbiguousPageSize: a version above 36 whose node B-tree root does
	// not show which page size it has; 512 bytes is taken.
	DefectAmbiguousPageSize item.Code = "ambiguous-page-size"

	// Pages.

	DefectPageOutOfRange         item.Code = "page-out-of-range"
	DefectPageTruncated          item.Code = "page-truncated"
	DefectPageTypeMismatch       item.Code = "page-type-mismatch"
	DefectPageTypeRepeatMismatch item.Code = "page-type-repeat-mismatch"
	DefectPageSignatureMismatch  item.Code = "page-signature-mismatch"
	DefectPageCRCMismatch        item.Code = "page-crc-mismatch"
	DefectPageBIDMismatch        item.Code = "page-bid-mismatch"

	// B-trees.

	DefectBTreeBadGeometry   item.Code = "btree-bad-geometry"
	DefectBTreeLevelMismatch item.Code = "btree-level-mismatch"
	DefectBTreeTooDeep       item.Code = "btree-too-deep"
	DefectBTreeKeyOrder      item.Code = "btree-key-order"
	DefectBTreeTooManyPages  item.Code = "btree-too-many-pages"

	// Blocks. A block that fails a trailer check is still returned.

	DefectBlockOutOfRange          item.Code = "block-out-of-range"
	DefectBlockTruncated           item.Code = "block-truncated"
	DefectBlockTooLarge            item.Code = "block-too-large"
	DefectBlockSizeMismatch        item.Code = "block-size-mismatch"
	DefectBlockSignatureMismatch   item.Code = "block-signature-mismatch"
	DefectBlockCRCMismatch         item.Code = "block-crc-mismatch"
	DefectBlockBIDMismatch         item.Code = "block-bid-mismatch"
	DefectBlockNotFound            item.Code = "block-not-found"
	DefectBlockDecompressionFailed item.Code = "block-decompression-failed"
	// DefectAmbiguousCompressedEncoded: a block is both compressed and
	// obfuscated and nothing says in which order; it is decompressed first.
	DefectAmbiguousCompressedEncoded item.Code = "ambiguous-compressed-encoded-block"

	// Data and subnode trees.

	DefectDataTreeBadHeader    item.Code = "data-tree-bad-header"
	DefectDataTreeTooDeep      item.Code = "data-tree-too-deep"
	DefectDataTreeTooLarge     item.Code = "data-tree-too-large"
	DefectDataTreeSizeMismatch item.Code = "data-tree-size-mismatch"
	DefectDataTreeChildMissing item.Code = "data-tree-child-missing"
	DefectSubnodeBadHeader     item.Code = "subnode-bad-header"
	DefectSubnodeTooLarge      item.Code = "subnode-too-large"
	DefectSubnodeChildMissing  item.Code = "subnode-child-missing"

	// Allocation.

	DefectAllocationPageInvalid item.Code = "allocation-page-invalid"
	DefectAMapFreeSpaceMismatch item.Code = "amap-free-space-mismatch"
	DefectDensityListInvalid    item.Code = "density-list-invalid"
)

func defect(code item.Code, offset int64) item.Defect {
	return item.Defect{Family: Family, Code: code, Offset: offset}
}

// defectLog collects each distinct defect once, however often the same bytes
// are read.
type defectLog struct {
	mu   sync.Mutex
	max  int
	seen map[item.Defect]struct{}
	list []item.Defect
	full bool
}

func (l *defectLog) add(d item.Defect) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, ok := l.seen[d]; ok || l.full {
		return
	}
	if len(l.seen) >= l.max {
		l.full = true
		l.list = append(l.list, defect(item.DefectLimitExceeded, -1))
		return
	}
	if l.seen == nil {
		l.seen = make(map[item.Defect]struct{})
	}
	l.seen[d] = struct{}{}
	l.list = append(l.list, d)
}

func (l *defectLog) defects() []item.Defect {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.list)
}
