package rtf

// starred handles the control word of a group that starts with \*, which a
// reader may skip when it does not know it.
func (c *converter) starred(tok *Token) {
	if string(tok.Name) == "ud" && c.st.upr {
		c.st.dest, c.st.upr = c.st.base, false
		return
	}
	if c.st.dest == destSkip {
		return
	}
	switch string(tok.Name) {
	case "picprop":
		// Shape properties of a picture, such as its description.
		c.st.dest = destPictureProperties
		c.shapes, c.st.opens = append(c.shapes, shape{}), opensShape
	case "fldinst", "listtable", "listoverridetable", "shpinst", "pn":
		c.word(tok)
	case "shppict":
		// Its \pict is read; the copy under \nonshppict is not.
	default:
		c.st.dest = destSkip
	}
}

// word handles a control word of the converter.
func (c *converter) word(tok *Token) {
	name := string(tok.Name)
	v := int(tok.Param)
	on := !tok.HasParam || tok.Param != 0
	if name == "uc" {
		c.st.uc = 1
		if tok.HasParam && v >= 0 {
			c.st.uc = v
		}
		return
	}
	switch c.st.dest {
	case destSkip:
		return
	case destFontTable:
		c.fonts.table(tok)
		return
	case destColorTable:
		shift := -1
		switch name {
		case "red":
			shift = 16
		case "green":
			shift = 8
		case "blue":
			shift = 0
		}
		if shift >= 0 {
			if c.rgb == noColor {
				c.rgb = 0
			}
			c.rgb = c.rgb&^(0xff<<shift) | uint32(v&0xff)<<shift
		}
		return
	case destStyles:
		if name == "s" {
			c.st.style = v
		}
		return
	case destListTable:
		c.listWord(name, v)
		return
	case destOverrides:
		switch name {
		case "listid":
			c.pendingID = v
		case "ls":
			if c.overrides == nil {
				c.overrides = map[int]int{}
			}
			c.overrides[v] = c.pendingID
		}
		return
	case destPicture:
		if c.pict != nil {
			c.pict.control(tok)
		}
		return
	case destOldList:
		c.oldListWord(name, v)
		return
	}
	if c.fonts.header(tok) {
		return
	}

	// Destinations.
	switch name {
	case "fonttbl":
		c.st.dest = destFontTable
	case "colortbl":
		c.st.dest, c.rgb = destColorTable, noColor
	case "stylesheet":
		c.st.dest, c.st.style = destStyles, 0
	case "listtable":
		c.st.dest = destListTable
	case "listoverridetable":
		c.st.dest = destOverrides
	case "info", "header", "headerl", "headerr", "headerf", "footer", "footerl", "footerr", "footerf",
		"footnote", "listtext", "pntext", "nonshppict", "nonesttables", "nesttableprops", "objdata",
		"xe", "tc", "annotation", "atnid", "atnauthor", "bkmkstart", "bkmkend", "filetbl", "revtbl",
		"private", "template", "do":
		c.st.dest = destSkip
	case "upr":
		// The ANSI form is skipped in favour of the \ud group inside.
		c.st.base, c.st.dest, c.st.upr = c.st.dest, destSkip, true
	case "field":
		c.fields = append(c.fields, field{})
		c.st.field = len(c.fields)
	case "fldinst":
		c.st.dest = destInstruction
	case "fldrslt":
		if n := c.st.field; n > 0 {
			if link := c.fieldLink(n - 1); link > 0 {
				c.st.link = link
			}
			if c.st.dest == destInstruction {
				c.st.dest = destBody
			}
		}
	case "pict":
		if c.pict == nil {
			c.a.flush(c.at)
			c.pict = &picture{half: -1, at: c.at}
			if n := len(c.shapes); n > 0 {
				c.pict.description = c.shapes[n-1].description
			}
			c.st.dest, c.st.opens = destPicture, opensPicture
		}
	case "object":
		c.a.flush(c.at)
		c.st.base, c.st.dest = c.st.dest, destObject
		c.st.opens, c.st.mark = opensObject, c.nodes
	case "result":
		if c.st.dest == destObject {
			c.st.dest = c.st.base
		}
	case "shp":
		c.shapes = append(c.shapes, shape{})
		c.st.base, c.st.opens = c.st.dest, opensShape
	case "shpinst":
		if n := len(c.shapes); n > 0 {
			c.shapes[n-1].instance = true
			c.st.dest = destShape
		}
	case "shptxt":
		if c.st.dest == destShape {
			c.st.dest = c.st.base
		}
	case "shprslt":
		if n := len(c.shapes); n > 0 && c.shapes[n-1].instance {
			c.st.dest = destSkip
		}
	case "sn":
		if n := len(c.shapes); n > 0 {
			c.shapes[n-1].name = c.shapes[n-1].name[:0]
			c.st.dest = destShapeName
		}
	case "sv":
		if len(c.shapes) > 0 {
			c.st.dest = destShapeValue
		}
	case "pn":
		c.st.p.oldList = &oldList{kind: '1', start: 1}
		c.st.dest = destOldList

	// Paragraphs and tables.
	case "pard":
		c.st.p = paraFormat{}
	case "plain":
		c.st.f = charFormat{font: -1}
	case "qc":
		c.st.p.align = 'c'
	case "qr":
		c.st.p.align = 'r'
	case "qj":
		c.st.p.align = 'j'
	case "ql":
		c.st.p.align = 0
	case "rtlpar":
		c.st.p.rtl = true
	case "ltrpar":
		c.st.p.rtl = false
	case "s":
		c.st.p.style = v
	case "ls":
		c.st.p.list = v
	case "ilvl":
		c.st.p.level = v
	case "intbl":
		c.st.p.intbl = on
	case "itap":
		c.st.p.itap = v
		if v > 1 {
			c.nested()
		}
	}
	if c.st.dest != destBody {
		return
	}

	// Content.
	switch name {
	case "par", "sect", "page":
		c.endParagraph()
	case "line":
		c.a.flush(c.at)
		c.addInline(inline{kind: inBreak, f: c.st.f, link: c.st.link})
	case "trowd":
		c.rowDefined = true
	case "cell":
		c.a.flush(c.at)
		if c.st.p.intbl || c.rowDefined {
			c.endCell()
		} else {
			c.defects.add(DefectAmbiguousBareCell, c.at)
			c.a.str("\t", c.key(), c.at)
		}
	case "row":
		c.a.flush(c.at)
		if c.cur != nil && c.cur.format.intbl {
			c.cell = append(c.cell, c.cur)
			c.cur = nil
		}
		c.endRow()
	case "nestcell":
		c.nested()
		c.a.str(" ", c.key(), c.at)
	case "nestrow":
		c.nested()
		c.a.flush(c.at)
		c.addInline(inline{kind: inBreak, f: c.st.f})

	// Characters.
	case "b":
		c.st.f.bold = on
	case "i":
		c.st.f.italic = on
	case "ul", "uld", "uldash", "uldashd", "uldashdd", "uldb", "ulth", "ulw", "ulwave":
		c.st.f.underline = on
	case "ulnone":
		c.st.f.underline = false
	case "strike", "striked":
		c.st.f.strike = on
	case "super":
		c.st.f.script = 1
	case "sub":
		c.st.f.script = -1
	case "nosupersub":
		c.st.f.script = 0
	case "v":
		c.st.f.hidden = on
	case "deleted":
		c.st.f.deleted = on
	case "caps":
		c.st.f.caps = on
	case "scaps":
		c.st.f.scaps = on
	case "f":
		c.st.f.font = v
	case "fs":
		c.st.f.size = max(min(v, 3276), 0)
	case "cf":
		c.st.f.color = c.color(v)
	case "cb", "chcbpat", "highlight":
		c.st.f.background = c.color(v)
	default:
		if s := wordCharacter(tok.Name); s != "" {
			c.a.str(s, c.key(), c.at)
		}
	}
}

// fieldLink returns the link of a field, as an index into the links plus one,
// or 0.
func (c *converter) fieldLink(n int) int {
	f := &c.fields[n]
	if !f.resolved {
		f.resolved = true
		if url, safe := linkTarget(string(f.instruction)); safe {
			c.links = append(c.links, url)
			f.link = len(c.links)
		} else if url != "" {
			c.defects.add(DefectUnsafeLink, c.at)
		}
	}
	return f.link
}

func (c *converter) color(n int) int {
	if n < 0 || n >= len(c.colors) {
		if len(c.colors) > 0 {
			c.defects.add(DefectUndefinedReference, c.at)
		}
		return 0
	}
	if c.colors[n] == noColor {
		return 0
	}
	return n
}

func (c *converter) nested() {
	if !c.nestedSeen {
		c.nestedSeen = true
		c.defects.add(DefectNestedTableFlattened, c.at)
	}
}

func (c *converter) listWord(name string, v int) {
	if name == "list" {
		if len(c.lists) < maxColors {
			c.lists = append(c.lists, listDef{})
		}
		return
	}
	if len(c.lists) == 0 {
		return
	}
	l := &c.lists[len(c.lists)-1]
	switch name {
	case "listlevel":
		if len(l.levels) < maxLevels {
			l.levels = append(l.levels, listLevel{kind: '1', start: 1})
		}
	case "listid":
		l.id = v
	case "levelnfc", "levelnfcn":
		if n := len(l.levels); n > 0 {
			l.levels[n-1].kind = numberKind(v)
		}
	case "levelstartat":
		if n := len(l.levels); n > 0 {
			l.levels[n-1].start = max(v, 0)
		}
	}
}

// numberKind maps the number format codes of a list level (RTF 1.9.1).
func numberKind(nfc int) byte {
	switch nfc {
	case 1:
		return 'I'
	case 2:
		return 'i'
	case 3:
		return 'A'
	case 4:
		return 'a'
	case 23:
		return 'b'
	case 255:
		return 'n'
	}
	return '1'
}

func (c *converter) oldListWord(name string, v int) {
	l := c.st.p.oldList
	if l == nil {
		return
	}
	switch name {
	case "pnlvlblt":
		l.kind = 'b'
	case "pnlvlbody":
		l.level = 0
	case "pnlvlcont":
		l.kind = 'n'
	case "pnlvl":
		l.level = max(0, min(v-1, maxLevels-1))
	case "pndec":
		l.kind = '1'
	case "pnucrm":
		l.kind = 'I'
	case "pnlcrm":
		l.kind = 'i'
	case "pnucltr":
		l.kind = 'A'
	case "pnlcltr":
		l.kind = 'a'
	case "pnstart":
		l.start = max(v, 0)
	}
	// The description belongs to the paragraphs of the group around it.
	if n := len(c.stack); n > 0 {
		c.stack[n-1].p.oldList = l
	}
}
