package olm

import (
	"recursiveai.org/go/onemail/internal/formaterr"
	"slices"
	"sync"

	"recursiveai.org/go/onemail/item"
)

// Family is the defect family of everything this package reports.
const Family item.Family = "olm"

// The defects. A defect's File is the name of the zip entry it was found in, ""
// for the archive as a whole, and its offset is -1. A list cut at
// Limits.MaxDefects ends with [item.DefectLimitExceeded].
const (
	// DefectXMLMalformed: a record file is not well-formed XML. Records that
	// end before the error are kept. A reference to an entity XML does not
	// predefine is left as written and also reported.
	DefectXMLMalformed item.Code = "olm-xml-malformed"
	// DefectXMLTooLarge: a record file is longer than Limits.MaxXMLBytes (the
	// records before the cut are kept), or a record holds more text than
	// Limits.MaxTextLength or Limits.MaxRecordBytes allow (it is dropped).
	DefectXMLTooLarge item.Code = "olm-xml-too-large"
	// DefectXMLTooDeep: a record nests deeper than Limits.MaxXMLDepth and is
	// dropped.
	DefectXMLTooDeep item.Code = "olm-xml-too-deep"
	// DefectXMLTooManyElements: a record has more than Limits.MaxElements
	// elements and is dropped.
	DefectXMLTooManyElements item.Code = "olm-xml-too-many-elements"
	// DefectUnrecognisedRoot: an XML file whose root element is none of those
	// that hold records. It is skipped.
	DefectUnrecognisedRoot item.Code = "olm-unrecognised-root"
	// DefectElementCountMismatch: a file states another number of records
	// than it holds.
	DefectElementCountMismatch item.Code = "olm-element-count-mismatch"
	// DefectEntryUnreadable: a zip entry is damaged, encrypted, compressed by
	// an unknown method or fails its checksum.
	DefectEntryUnreadable item.Code = "olm-entry-unreadable"
	// DefectArchiveLimit: a limit on the zip file left entries out, or cut
	// one short.
	DefectArchiveLimit item.Code = "olm-archive-limit-exceeded"
	// DefectArchiveUnreadable: the zip directory could not be read to its end.
	DefectArchiveUnreadable item.Code = "olm-archive-unreadable"
	// DefectAttachmentMissing: a record names an attachment file the archive
	// does not have. It is listed, empty.
	DefectAttachmentMissing item.Code = "olm-attachment-missing"
	// DefectBadDate: a date that cannot be read. It is left out.
	DefectBadDate item.Code = "olm-bad-date"
	// DefectBadNumber: a number or flag that cannot be read. It is ignored.
	DefectBadNumber item.Code = "olm-bad-number"
	// DefectBadBase64: a conversation index that is not base64. It is left out.
	DefectBadBase64 item.Code = "olm-bad-base64"
	// DefectAddressMissing: an address element with a name and no address.
	DefectAddressMissing item.Code = "olm-address-missing"
	// DefectUnrecognisedEntry: a link or device entry. It is not read.
	DefectUnrecognisedEntry item.Code = "olm-unrecognised-entry"
	// DefectFolderLimit: an entry is in a folder beyond Limits.MaxFolders or
	// Limits.MaxFolderDepth. It is left out.
	DefectFolderLimit item.Code = "olm-folder-limit-exceeded"
	// DefectArchiveRecovered: the archive was damaged and read by recovery.
	DefectArchiveRecovered item.Code = "olm-archive-recovered"
	// DefectRecoverySearchCut: recovery stopped at Limits.MaxRecoveryBytes, so
	// the archive may hold more than was found.
	DefectRecoverySearchCut item.Code = "olm-recovery-search-cut"
	// DefectEntryDamaged: with recovery, a record file that could only be read
	// in part. Its items are marked partial.
	DefectEntryDamaged item.Code = "olm-entry-damaged"
	// DefectAmbiguousDateZone: a date states no zone and was read as UTC.
	DefectAmbiguousDateZone item.Code = "ambiguous-olm-date-zone"
	// DefectAmbiguousBodyKind: a message does not say whether its body is HTML.
	DefectAmbiguousBodyKind item.Code = "ambiguous-olm-body-kind"
)

// ErrFormat is returned for input that is not an archive: not a zip file, one
// whose directory cannot be read, or one that holds nothing an archive holds.
var ErrFormat = formaterr.New("olm: not an Outlook for Mac archive")

// defectLog collects each distinct defect once, however often the same entries
// are read.
type defectLog struct {
	mu   sync.Mutex
	max  int
	seen map[item.Defect]struct{}
	list []item.Defect
	full bool
}

func (l *defectLog) add(code item.Code, entry string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	d := item.Defect{Family: Family, Code: code, Offset: -1, File: entry}
	if _, ok := l.seen[d]; ok || l.full {
		return
	}
	if len(l.seen) >= l.max {
		l.full = true
		l.list = append(l.list, item.Defect{Family: Family, Code: item.DefectLimitExceeded, Offset: -1})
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
