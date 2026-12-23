package pst

import (
	"fmt"
	"io"
	"os"
	"slices"
	"sync"
	"unicode/utf16"

	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/mapi"
	"recursiveai.org/go/onemail/pst/ltp"
	"recursiveai.org/go/onemail/pst/ndb"
)

// spoolRows is the bytes of table rows a folder keeps before spooling them.
const spoolRows = 32 << 10

// rowBuffers keeps the memory rows were held in for later folders and stores.
var rowBuffers sync.Pool

// rowStore holds the rows of one table until the table is written.
type rowStore struct {
	count  int
	buf    []byte
	chunks []rowChunk
}

type rowChunk struct {
	at int64
	n  int
}

// addRow keeps the row of a node: its identifier and the cells the columns take
// from its properties.
func (b *Builder) addRow(s *rowStore, columns []mapi.Tag, nid ndb.NID, f *fields) error {
	// A row is its identifier, the number of cells and for each the column,
	// the length and the value.
	rec := le.AppendUint16(le.AppendUint32(b.rec[:0], uint32(nid)), 0)
	n := 0
	for i, tag := range columns {
		v, ok := f.get(uint16(tag.ID()))
		if !ok || v.t != tag.Type() {
			continue
		}
		value, ok, err := v.view()
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		rec = append(le.AppendUint32(le.AppendUint16(rec, uint16(i)), uint32(len(value))), value...)
		n++
	}
	le.PutUint16(rec[4:], uint16(n))
	if len(s.buf) > 0 && len(s.buf)+len(rec) > spoolRows {
		if err := b.spoolOut(s); err != nil {
			return err
		}
	}
	if s.buf == nil {
		if p, ok := rowBuffers.Get().(*[]byte); ok {
			s.buf = *p
		}
	}
	s.buf = append(s.buf, rec...)
	b.rec = rec
	s.count++
	return nil
}

func (b *Builder) spoolOut(s *rowStore) error {
	if b.spool == nil {
		var err error
		if b.spool, err = b.openSpool(); err != nil {
			return err
		}
	}
	if _, err := b.spool.Write(s.buf); err != nil {
		return err
	}
	s.chunks = append(s.chunks, rowChunk{b.spoolEnd, len(s.buf)})
	b.spoolEnd += int64(len(s.buf))
	s.buf = s.buf[:0]
	return nil
}

func (b *Builder) openSpool() (ndb.Spool, error) {
	if b.cfg.spool != nil {
		return b.cfg.spool()
	}
	f, err := os.CreateTemp("", "onemail-rows-*")
	if err != nil {
		return ndb.NewMemorySpool(), nil
	}
	return removedOnClose{f}, nil
}

type removedOnClose struct{ *os.File }

func (r removedOnClose) Close() error {
	err := r.File.Close()
	if e := os.Remove(r.Name()); err == nil {
		err = e
	}
	return err
}

// rows gives a table the rows kept for it, in the order added, which is that of
// their identifiers. The table's columns are those the rows were made for, with
// the row identifier and version among them.
func (b *Builder) rows(s *rowStore, t *ltp.TableBuilder) error {
	columns := contentsColumns
	if _, ok := columnIndex(t.Columns(), 0x6800); ok {
		columns = associatedColumns
	}
	at := make([]int, len(columns))
	for i, tag := range columns {
		at[i], _ = columnIndex(t.Columns(), uint16(tag.ID()))
	}
	var row []ltp.Cell // used again for each row
	add := func(chunk []byte) error {
		for len(chunk) > 0 {
			id, n := le.Uint32(chunk), int(le.Uint16(chunk[4:]))
			chunk = chunk[6:]
			row = slices.Grow(row[:0], n)[:n]
			for i := range row {
				column, size := le.Uint16(chunk), int(le.Uint32(chunk[2:]))
				row[i] = ltp.Cell{Column: at[column], Value: item.Bytes(chunk[6 : 6+size])}
				chunk = chunk[6+size:]
			}
			if err := t.AddRow(id, row); err != nil {
				return err
			}
		}
		return nil
	}
	for _, c := range s.chunks {
		chunk := make([]byte, c.n)
		if _, err := b.spool.ReadAt(chunk, c.at); err != nil && err != io.EOF {
			return err
		}
		if err := add(chunk); err != nil {
			return err
		}
	}
	err := add(s.buf)
	// The table has its own copy of every row.
	if n := cap(s.buf); n > 0 && n <= 4*spoolRows {
		p := s.buf[:0]
		rowBuffers.Put(&p)
	}
	s.buf = nil
	return err
}

func columnIndex(columns []ltp.Column, id uint16) (int, bool) {
	for i, c := range columns {
		if c.ID == id {
			return i, true
		}
	}
	return 0, false
}

// The property sets the name map knows without listing them.
const (
	guidNone = iota
	guidMAPI
	guidPublicStrings
	guidListed
)

const nameBuckets = 251

// psetidCommon is the property set of the common Outlook properties
// (MS-OXPROPS section 1.3.2).
var psetidCommon = mapi.GUID{0x08, 0x20, 0x06, 0, 0, 0, 0, 0, 0xc0, 0, 0, 0, 0, 0, 0, 0x46}

// nameMap writes the name-to-ID map (MS-PST section 2.4.7).
func (b *Builder) nameMap() error {
	// Some readers refuse a map with an empty stream: one name of each kind
	// stands in where the items have none.
	listed, texts := false, false
	for _, n := range b.items.names.names {
		listed = listed || n.Set != (mapi.GUID{}) && n.Set != mapi.PSMapi && n.Set != mapi.PSPublicStrings
		texts = texts || n.Name != ""
	}
	if !listed {
		b.items.names.id(mapi.PropertyName{Set: psetidCommon, LID: 0x8503}, maxNames+2)
	}
	if !texts {
		b.items.names.id(mapi.PropertyName{Set: mapi.PSPublicStrings, Name: "Keywords"}, maxNames+2)
	}

	m := newNameStreams()
	for i, n := range b.items.names.names {
		if err := m.add(i, n); err != nil {
			return err
		}
	}
	list := []field{
		int32Field(0x0001, nameBuckets),
		bytesField(nameGUIDs, mapi.TypeBinary, m.guids),
		bytesField(nameEntries, mapi.TypeBinary, m.entries),
		bytesField(nameStrings, mapi.TypeBinary, m.text),
	}
	for i, records := range m.buckets {
		if len(records) > 0 {
			list = append(list, bytesField(uint16(0x1000+i), mapi.TypeBinary, records))
		}
	}
	return b.propertyNode(ndb.NIDNameToIDMap, 0, list...)
}

// nameStreams builds the streams and hash buckets of a name map.
type nameStreams struct {
	guids, entries, text []byte
	index                map[mapi.GUID]int
	buckets              [][]byte
}

func newNameStreams() *nameStreams {
	return &nameStreams{index: map[mapi.GUID]int{{}: guidNone, mapi.PSMapi: guidMAPI, mapi.PSPublicStrings: guidPublicStrings},
		buckets: make([][]byte, nameBuckets)}
}

// add appends the name with property index i.
func (m *nameStreams) add(i int, n mapi.PropertyName) error {
	g, ok := m.index[n.Set]
	if !ok {
		g = guidListed + len(m.guids)/16
		m.index[n.Set] = g
		m.guids = append(m.guids, n.Set[:]...)
	}
	if g > 0x7fff {
		return fmt.Errorf("%w: too many property sets", ndb.ErrInvalid)
	}
	value, hash, kind := n.LID, n.LID, uint16(g<<1)
	if n.Name != "" {
		// The entry points into the string stream; the bucket holds the
		// checksum of the name.
		var s []byte
		for _, u := range utf16.Encode([]rune(n.Name)) {
			s = le.AppendUint16(s, u)
		}
		for len(m.text)%4 != 0 {
			m.text = append(m.text, 0)
		}
		value, hash, kind = uint32(len(m.text)), ndb.CRC(0, s), kind|1
		m.text = append(le.AppendUint32(m.text, uint32(len(s))), s...)
		for len(m.text)%4 != 0 {
			m.text = append(m.text, 0)
		}
	}
	m.entries = le.AppendUint16(le.AppendUint16(le.AppendUint32(m.entries, value), kind), uint16(i))
	at := (hash ^ uint32(kind)) % uint32(len(m.buckets))
	m.buckets[at] = le.AppendUint16(le.AppendUint16(le.AppendUint32(m.buckets[at], hash), kind), uint16(i))
	return nil
}
