package dkim

import "bytes"

// field is one header field of a message, located in its bytes.
type field struct {
	start, end int    // line ending included
	name       string // lower case; "" for a line without a colon
}

// message is the header block of a message indexed by name.
type message struct {
	data   []byte
	fields []field
	byName map[string][]int
	body   int
}

// splitMessage indexes the header block. ok is false when it has more than max
// fields (max < 0: no limit).
func splitMessage(data []byte, max int) (m *message, ok bool) {
	m = &message{data: data, byName: map[string][]int{}, body: len(data)}
	for at := 0; at < len(data); {
		end := len(data)
		if i := bytes.IndexByte(data[at:], '\n'); i >= 0 {
			end = at + i + 1
		}
		line := data[at:end]
		if string(line) == "\n" || string(line) == "\r\n" {
			m.body = end
			break
		}
		if (line[0] == ' ' || line[0] == '\t') && len(m.fields) > 0 {
			m.fields[len(m.fields)-1].end = end
		} else {
			if max >= 0 && len(m.fields) >= max {
				return m, false
			}
			f := field{start: at, end: end}
			if i := bytes.IndexByte(line, ':'); i >= 0 {
				f.name = lower(string(bytes.TrimRight(line[:i], " \t")))
			}
			if f.name != "" {
				m.byName[f.name] = append(m.byName[f.name], len(m.fields))
			}
			m.fields = append(m.fields, f)
		}
		at = end
	}
	return m, true
}

func (m *message) raw(i int) []byte { return m.data[m.fields[i].start:m.fields[i].end] }

// value returns the bytes after the colon without the last line ending, and the
// position of the first of them within the field.
func (m *message) value(i int) ([]byte, int) {
	raw := trimEOL(m.raw(i))
	c := bytes.IndexByte(raw, ':')
	return raw[c+1:], c + 1
}

// eol is the line ending the message uses, CRLF when it has none.
func (m *message) eol() string {
	if i := bytes.IndexByte(m.data, '\n'); i >= 0 && (i == 0 || m.data[i-1] != '\r') {
		return "\n"
	}
	return "\r\n"
}

// selection picks the fields a signature covers (RFC 6376 section 5.4.2): for
// each name, the nearest instance from the bottom not yet used. skip is the
// signature's own field, or -1.
func (m *message) selection(names []string, skip int) (picked []int, oversigned, unsigned []string) {
	used := map[string]int{}
	listed := map[string]int{}
	var order []string
	for _, n := range names {
		n = lower(n)
		if listed[n] == 0 {
			order = append(order, n)
		}
		listed[n]++
		at := m.byName[n]
		j := len(at) - 1 - used[n]
		if j >= 0 && at[j] == skip {
			used[n]++
			j--
		}
		if j >= 0 {
			picked = append(picked, at[j])
			used[n]++
		}
	}
	for _, n := range order {
		have := len(m.byName[n])
		if skip >= 0 && m.fields[skip].name == n {
			have--
		}
		if listed[n] > have {
			oversigned = append(oversigned, n)
		} else if have > listed[n] {
			unsigned = append(unsigned, n)
		}
	}
	return picked, oversigned, unsigned
}

func lower(s string) string {
	for i := 0; i < len(s); i++ {
		if s[i] >= 'A' && s[i] <= 'Z' {
			b := []byte(s)
			for j := i; j < len(b); j++ {
				b[j] = lowerByte(b[j])
			}
			return string(b)
		}
	}
	return s
}
