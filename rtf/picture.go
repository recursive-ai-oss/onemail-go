package rtf

import (
	"bytes"
	"encoding/binary"
	"math"
	"strconv"
)

// Image is a picture found in a document.
type Image struct {
	// ContentType is "image/png", "image/jpeg", "image/gif", "image/bmp",
	// "image/x-emf", "image/x-wmf" or "image/x-pict".
	ContentType string
	// Data is the picture's bytes; a device-independent bitmap is given as a
	// complete BMP file.
	Data []byte
	// Displayable is true for the formats a browser shows. The HTML holds an
	// empty span for the others, which are not rendered.
	Displayable bool
	// Width and Height are the display size in pixels, 0 when the document
	// gives none.
	Width, Height int
	// Description is the alternative text, or "".
	Description string
	// ContentID is what "cid:" references use with [WithContentIDs].
	ContentID string
}

// picture collects a \pict group.
type picture struct {
	declared    string
	data        []byte
	half        int // a hex digit waiting for its pair, or -1
	over        bool
	bitmap      bool // \wbitmap: a device bitmap, which has no file form
	goalW       int
	goalH       int
	scaleX      int
	scaleY      int
	description []byte
	at          int
}

func (p *picture) control(tok *Token) {
	v := int(tok.Param)
	switch string(tok.Name) {
	case "pngblip":
		p.declared = "image/png"
	case "jpegblip":
		p.declared = "image/jpeg"
	case "emfblip":
		p.declared = "image/x-emf"
	case "wmetafile":
		p.declared = "image/x-wmf"
	case "macpict":
		p.declared = "image/x-pict"
	case "dibitmap":
		p.declared = "image/bmp"
	case "wbitmap":
		p.bitmap = true
	case "picwgoal":
		p.goalW = v
	case "pichgoal":
		p.goalH = v
	case "picscalex":
		p.scaleX = v
	case "picscaley":
		p.scaleY = v
	}
}

// add appends bytes, unless the picture would pass room.
func (p *picture) add(b []byte, room int) {
	if p.over || len(b) > room-len(p.data) {
		p.over, p.data = true, nil
		return
	}
	p.data = append(p.data, b...)
}

func (p *picture) hex(text []byte, room int) {
	for _, c := range text {
		v := unhex(c)
		switch {
		case v < 0:
		case p.half < 0:
			p.half = v
		default:
			p.add([]byte{byte(p.half<<4 | v)}, room)
			p.half = -1
		}
	}
}

// pixels converts twips and a percentage to pixels at 96 per inch.
func pixels(twips, scale int) int {
	if twips <= 0 {
		return 0
	}
	if scale <= 0 {
		scale = 100
	}
	return int(math.Min(float64(twips)*float64(scale)/1500+0.5, 100000))
}

func sniff(b []byte) string {
	has := func(at int, magic string) bool {
		return len(b) >= at+len(magic) && string(b[at:at+len(magic)]) == magic
	}
	switch {
	case has(0, "\x89PNG\r\n\x1a\n"):
		return "image/png"
	case has(0, "\xff\xd8\xff"):
		return "image/jpeg"
	case has(0, "GIF87a"), has(0, "GIF89a"):
		return "image/gif"
	case has(0, "BM") && len(b) > 26:
		return "image/bmp"
	case has(0, "\x01\x00\x00\x00") && has(40, " EMF"):
		return "image/x-emf"
	case has(0, "\xd7\xcd\xc6\x9a"), has(0, "\x01\x00\x09\x00"), has(0, "\x02\x00\x09\x00"):
		return "image/x-wmf"
	}
	return ""
}

// bitmapFile puts the file header before a device-independent bitmap.
func bitmapFile(dib []byte) []byte {
	if len(dib) < 40 {
		return nil
	}
	le := binary.LittleEndian
	size, bits, compression, used := le.Uint32(dib), le.Uint16(dib[14:]), le.Uint32(dib[16:]), le.Uint32(dib[32:])
	if size < 40 || uint64(size) > uint64(len(dib)) {
		return nil
	}
	if used == 0 && bits <= 8 {
		used = 1 << bits
	}
	offset := 14 + uint64(size) + uint64(used)*4
	if compression == 3 && size == 40 {
		offset += 12
	}
	if offset > uint64(len(dib))+14 {
		return nil
	}
	out := make([]byte, 14, 14+len(dib))
	copy(out, "BM")
	le.PutUint32(out[2:], uint32(14+len(dib)))
	le.PutUint32(out[10:], uint32(offset))
	return append(out, dib...)
}

// finish identifies the picture by its bytes, which win over the declaration.
func (p *picture) finish(d *defects) (Image, bool) {
	if p.over {
		d.add(DefectPictureLimitExceeded, p.at)
		return Image{}, false
	}
	data := p.data
	type_ := sniff(data)
	if type_ == "" && p.declared == "image/bmp" {
		if data = bitmapFile(data); data != nil {
			type_ = "image/bmp"
		}
	}
	switch {
	case len(data) == 0 || p.bitmap:
		type_ = ""
	case type_ == "":
		// Metafiles come without a signature often enough, and are not
		// rendered anyway.
		if p.declared == "image/x-wmf" || p.declared == "image/x-emf" || p.declared == "image/x-pict" {
			type_ = p.declared
		}
	case p.declared != "" && p.declared != type_:
		d.add(DefectAmbiguousPictureFormat, p.at)
	}
	if type_ == "" {
		d.add(DefectInvalidPictureData, p.at)
		return Image{}, false
	}
	img := Image{
		ContentType: type_, Data: data, Description: string(p.description),
		Width: pixels(p.goalW, p.scaleX), Height: pixels(p.goalH, p.scaleY),
	}
	switch type_ {
	case "image/png", "image/jpeg", "image/gif", "image/bmp":
		img.Displayable = true
	}
	return img, true
}

func contentID(n int) string { return "rtfimage" + strconv.Itoa(n+1) }

func isWordDescription(name []byte) bool {
	return bytes.EqualFold(bytes.TrimSpace(name), []byte("wzDescription"))
}
