package tnef

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"

	"recursiveai.org/go/onemail/internal/formaterr"
	"recursiveai.org/go/onemail/item"
)

// ErrFormat is returned for input that does not start with the TNEF signature
// and a legacy key.
var ErrFormat = formaterr.New("tnef: not a TNEF stream")

const (
	signature  = 0x223E9F78
	headerLen  = 6 // signature and legacy key
	attrHeader = 9 // level, ID and length
)

// Detect reports whether data starts with the TNEF signature. Four bytes are
// enough.
func Detect(data []byte) bool {
	return len(data) >= 4 && binary.LittleEndian.Uint32(data) == signature
}

// Level says what an attribute belongs to.
type Level uint8

// The levels.
const (
	LevelMessage    Level = 1
	LevelAttachment Level = 2
)

// AttributeID identifies an attribute: its type in the high half and its
// number in the low one.
type AttributeID uint32

// The attributes of MS-OXTNEF section 2.1.3.2.
const (
	AttTnefVersion          AttributeID = 0x00089006
	AttOemCodepage          AttributeID = 0x00069007
	AttMessageClass         AttributeID = 0x00078008
	AttOriginalMessageClass AttributeID = 0x00070600
	AttFrom                 AttributeID = 0x00008000
	AttSubject              AttributeID = 0x00018004
	AttDateSent             AttributeID = 0x00038005
	AttDateRecd             AttributeID = 0x00038006
	AttMessageStatus        AttributeID = 0x00068007
	AttMessageID            AttributeID = 0x00018009
	AttBody                 AttributeID = 0x0002800C
	AttPriority             AttributeID = 0x0004800D
	AttDateModified         AttributeID = 0x00038020
	AttMsgProps             AttributeID = 0x00069003
	AttRecipTable           AttributeID = 0x00069004
	AttOwner                AttributeID = 0x00060000
	AttSentFor              AttributeID = 0x00060001
	AttDelegate             AttributeID = 0x00060002
	AttDateStart            AttributeID = 0x00030006
	AttDateEnd              AttributeID = 0x00030007
	AttAidOwner             AttributeID = 0x00050008
	AttRequestRes           AttributeID = 0x00040009
	AttAttachData           AttributeID = 0x0006800F
	AttAttachTitle          AttributeID = 0x00018010
	AttAttachMetaFile       AttributeID = 0x00068011
	AttAttachCreateDate     AttributeID = 0x00038012
	AttAttachModifyDate     AttributeID = 0x00038013
	AttAttachTransportName  AttributeID = 0x00069001
	AttAttachRendData       AttributeID = 0x00069002
	AttAttachment           AttributeID = 0x00069005
)

// String returns the ID as "0x00018004".
func (id AttributeID) String() string { return fmt.Sprintf("0x%08X", uint32(id)) }

// Attribute is one attribute of a stream.
type Attribute struct {
	Level Level
	ID    AttributeID
	// Data is the bytes present, which are fewer than Length when the stream
	// is cut.
	Data item.Content
	// Length is the length the stream states.
	Length uint32
	// Checksum is the checksum stored, 0 when the stream ends before it.
	Checksum uint16
	// ChecksumValid reports that the data adds up to Checksum. It is false for
	// a truncated attribute, and true without verification.
	ChecksumValid bool
	// Truncated reports that the stream ends inside the attribute.
	Truncated bool
	// Offset is the position of the attribute in its stream.
	Offset int64
}

// NewAttribute returns an attribute holding data, with its checksum. The slice
// is retained.
func NewAttribute(level Level, id AttributeID, data []byte) Attribute {
	return Attribute{Level: level, ID: id, Data: item.Bytes(data), Length: uint32(len(data)),
		Checksum: sumBytes(data), ChecksumValid: true}
}

// Document is a stream read attribute by attribute. It keeps the input, so
// that it writes back exactly, damage included.
type Document struct {
	src        source
	base, size int64
	key        uint16
	attributes []Attribute
	trailing   int64
	defects    defects
}

// ParseDocument reads the attributes of data, which is retained. It returns
// [ErrFormat] when data is not TNEF. Of the options it takes [WithLimits] and
// [WithoutChecksums].
func ParseDocument(data []byte, opts ...Option) (*Document, error) {
	cfg := newConfig(opts)
	return readDocument(source{mem: data}, 0, int64(len(data)), &cfg)
}

// NewDocument is [ParseDocument] over size bytes of r. Attribute data is read
// from r when asked for.
func NewDocument(r io.ReaderAt, size int64, opts ...Option) (*Document, error) {
	cfg := newConfig(opts)
	return readDocument(source{r: r}, 0, size, &cfg)
}

func readDocument(src source, base, size int64, cfg *config) (*Document, error) {
	if size < headerLen {
		return nil, ErrFormat
	}
	head, err := src.read(base, headerLen)
	if err != nil {
		return nil, err
	}
	if !Detect(head) {
		return nil, ErrFormat
	}
	d := &Document{src: src, base: base, size: size, key: binary.LittleEndian.Uint16(head[4:]),
		defects: defects{max: cfg.limits.MaxDefects}}
	at := int64(headerLen)
	var data contents
	for at < size {
		offset := base + at
		if len(d.attributes) >= cfg.limits.MaxAttributes {
			d.defects.add(DefectLimitReached, offset)
			break
		}
		if size-at < attrHeader {
			d.trailing = size - at
			d.defects.add(DefectTrailingBytes, offset)
			break
		}
		h, err := src.read(offset, attrHeader)
		if err != nil {
			return nil, err
		}
		a := Attribute{Level: Level(h[0]), ID: AttributeID(binary.LittleEndian.Uint32(h[1:])),
			Length: binary.LittleEndian.Uint32(h[5:]), Offset: at}
		if int64(a.Length) > cfg.limits.MaxAttributeBytes {
			d.defects.add(DefectLimitReached, offset)
			break
		}
		if a.Level != LevelMessage && a.Level != LevelAttachment {
			d.defects.add(DefectInvalidLevel, offset)
		}
		rest := size - at - attrHeader
		available := min(int64(a.Length), rest)
		if d.attributes == nil {
			d.attributes = make([]Attribute, 0, 16)
		}
		a.Data = data.of(src, offset+attrHeader, available)
		if int64(a.Length)+2 > rest {
			a.Truncated = true
			d.attributes = append(d.attributes, a)
			d.defects.add(DefectTruncatedAttribute, offset)
			break
		}
		stored, err := src.read(offset+attrHeader+available, 2)
		if err != nil {
			return nil, err
		}
		a.Checksum = binary.LittleEndian.Uint16(stored)
		a.ChecksumValid = true
		if !cfg.noChecksums {
			total, _, err := sum(a.Data)
			if err != nil {
				return nil, err
			}
			if total != a.Checksum {
				a.ChecksumValid = false
				code := DefectChecksumMismatch
				if a.ID == AttMessageClass || a.ID == AttOriginalMessageClass {
					code = DefectAmbiguousClassChecksum
				}
				d.defects.add(code, offset)
			}
		}
		d.attributes = append(d.attributes, a)
		at += attrHeader + available + 2
	}
	return d, nil
}

// Key returns the legacy key.
func (d *Document) Key() uint16 { return d.key }

// Attributes returns the attributes in stream order. The slice must not be
// modified; to change a stream, write another with a [Writer].
func (d *Document) Attributes() []Attribute { return d.attributes }

// TrailingBytes is the number of bytes after the last attribute that are too
// few to make another.
func (d *Document) TrailingBytes() int64 { return d.trailing }

// Defects returns what was found wrong with the attributes.
func (d *Document) Defects() []item.Defect { return d.defects.all() }

// DroppedDefects is the number of defects beyond Limits.MaxDefects.
func (d *Document) DroppedDefects() int { return d.defects.dropped }

// WriteTo writes the stream exactly as it was read.
func (d *Document) WriteTo(w io.Writer) (int64, error) {
	r, err := d.src.content(d.base, d.size).Open()
	if err != nil {
		return 0, err
	}
	defer r.Close()
	return io.Copy(w, r)
}

// Writer writes a stream attribute by attribute. It does not check that the
// attributes make a meaningful message; [Write] writes messages.
type Writer struct {
	w    io.Writer
	open bool // an attribute from Create is not closed
	err  error
}

// NewWriter writes the signature and legacy key to w.
func NewWriter(w io.Writer, key uint16) (*Writer, error) {
	head := binary.LittleEndian.AppendUint32(nil, signature)
	head = binary.LittleEndian.AppendUint16(head, key)
	if _, err := w.Write(head); err != nil {
		return nil, err
	}
	return &Writer{w: w}, nil
}

var errOpenAttribute = errors.New("tnef: the attribute before is not closed")

func (w *Writer) header(level Level, id AttributeID, size int64) error {
	switch {
	case w.err != nil:
		return w.err
	case w.open:
		return errOpenAttribute
	case size < 0 || size > math.MaxUint32:
		return &item.LimitError{Limit: "TNEF attribute size", Max: math.MaxUint32}
	}
	h := []byte{byte(level)}
	h = binary.LittleEndian.AppendUint32(h, uint32(id))
	h = binary.LittleEndian.AppendUint32(h, uint32(size))
	_, w.err = w.w.Write(h)
	return w.err
}

// Write writes a's data with a's checksum, which need not be right. The stated
// length is the size of the data.
func (w *Writer) Write(a Attribute) error {
	var size int64
	if a.Data != nil {
		var err error
		if size, err = a.Data.Size(); err != nil {
			return err
		}
	}
	if err := w.header(a.Level, a.ID, size); err != nil {
		return err
	}
	if a.Data != nil {
		if w.err = copyContent(w.w, a.Data, size); w.err != nil {
			return w.err
		}
	}
	_, w.err = w.w.Write(binary.LittleEndian.AppendUint16(nil, a.Checksum))
	return w.err
}

func copyContent(w io.Writer, c item.Content, size int64) error {
	r, err := c.Open()
	if err != nil {
		return err
	}
	defer r.Close()
	n, err := io.Copy(w, r)
	if err == nil && n != size {
		err = fmt.Errorf("tnef: content of %d bytes yielded %d", size, n)
	}
	return err
}

// Create starts an attribute of exactly size bytes, written to the result.
// Closing it writes the checksum.
func (w *Writer) Create(level Level, id AttributeID, size int64) (io.WriteCloser, error) {
	if err := w.header(level, id, size); err != nil {
		return nil, err
	}
	w.open = true
	return &attributeWriter{w: w, left: size}, nil
}

type attributeWriter struct {
	w      *Writer
	left   int64
	total  uint16
	closed bool
}

func (a *attributeWriter) Write(p []byte) (int, error) {
	if a.closed || int64(len(p)) > a.left {
		return 0, errors.New("tnef: write beyond the size of the attribute")
	}
	if a.w.err != nil {
		return 0, a.w.err
	}
	n, err := a.w.w.Write(p)
	a.total += sumBytes(p[:n])
	a.left -= int64(n)
	a.w.err = err
	return n, err
}

func (a *attributeWriter) Close() error {
	if a.closed {
		return a.w.err
	}
	a.closed, a.w.open = true, false
	if a.w.err == nil && a.left != 0 {
		a.w.err = fmt.Errorf("tnef: attribute closed %d bytes short", a.left)
	}
	if a.w.err == nil {
		_, a.w.err = a.w.w.Write(binary.LittleEndian.AppendUint16(nil, a.total))
	}
	return a.w.err
}
