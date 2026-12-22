package eml

import "bytes"

// HeaderBlock describes a run of bytes that reads as a header block.
type HeaderBlock struct {
	// Fields is the number of header fields.
	Fields int
	// Length is the size of the header lines, folded lines and line endings
	// included.
	Length int
	// BodyOffset is where the body starts: past the empty line, or Length when
	// there is none.
	BodyOffset int
	// Terminated reports that an empty line ends the block.
	Terminated bool
	// BareLineFeeds counts the lines, the empty one included, that end in LF
	// without CR.
	BareLineFeeds int
}

// ScanHeaderBlock tells whether data starts with a header block, to recognise a
// message among other bytes. It is stricter than [Parse]: a field name must be
// printable ASCII, followed by optional blanks and a colon. ok is false when
// data does not start with such a field.
//
// At most maxBytes are looked at, or 1 MiB when maxBytes is zero or less. A
// line cut short there is not counted.
func ScanHeaderBlock(data []byte, maxBytes int) (block HeaderBlock, ok bool) {
	if maxBytes <= 0 {
		maxBytes = DefaultLimits().MaxHeaderBlockBytes
	}
	cut := len(data) > maxBytes
	if cut {
		data = data[:maxBytes]
	}
	for at := 0; at < len(data); {
		end := len(data)
		if i := bytes.IndexByte(data[at:], '\n'); i >= 0 {
			end = at + i + 1
		} else if cut {
			break
		}
		line := data[at:end]
		bare := len(line) > 0 && line[len(line)-1] == '\n' && (len(line) == 1 || line[len(line)-2] != '\r')
		if string(line) == "\n" || string(line) == "\r\n" {
			if block.Fields > 0 {
				block.Terminated, block.BodyOffset = true, end
				if bare {
					block.BareLineFeeds++
				}
			}
			break
		}
		if line[0] == ' ' || line[0] == '\t' {
			if block.Fields == 0 {
				break
			}
		} else if isFieldStart(line) {
			block.Fields++
		} else {
			break
		}
		if bare {
			block.BareLineFeeds++
		}
		at, block.Length = end, end
	}
	if block.Fields == 0 {
		return HeaderBlock{}, false
	}
	if !block.Terminated {
		block.BodyOffset = block.Length
	}
	return block, true
}

func isFieldStart(line []byte) bool {
	i := 0
	for i < len(line) && line[i] > ' ' && line[i] < 0x7F && line[i] != ':' {
		i++
	}
	if i == 0 {
		return false
	}
	for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
		i++
	}
	return i < len(line) && line[i] == ':'
}
