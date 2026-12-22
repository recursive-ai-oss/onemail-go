package imap

import (
	"bytes"
	"io"
	"math"
	"slices"

	"recursiveai.org/go/onemail/item"
)

// values reads the values from pos to the end of the response. With literals,
// a literal announced at the end of a line is read, and the values go on in the
// line that follows it. Lists are kept on an explicit stack.
func (r *Reader) values(res *Response, line []byte, pos int, literals bool) ([]Value, error) {
	stack := append(r.stack[:0], nil)
	defer func() {
		clear(stack)
		r.stack = stack[:0]
	}()
	add := func(v Value) error {
		if r.count++; r.count > r.lim.MaxItems {
			return &item.LimitError{Limit: "response items", Max: int64(r.lim.MaxItems)}
		}
		top := len(stack) - 1
		stack[top] = append(stack[top], v)
		return nil
	}
	pop := func() {
		top := len(stack) - 1
		list := stack[top]
		stack[top] = nil
		stack = stack[:top]
		stack[top-1] = append(stack[top-1], Value{Kind: KindList, List: list})
	}
	lastClose := bytes.LastIndexByte(line, ']')
	for {
		for pos < len(line) && line[pos] == ' ' {
			pos++
		}
		if pos >= len(line) {
			break
		}
		var err error
		switch c := line[pos]; {
		case c == '(':
			if len(stack) > r.lim.MaxNesting {
				r.defect(res, DefectNestingTooDeep, pos)
				if err := add(Value{Kind: KindAtom, Data: line[pos:]}); err != nil {
					return nil, err
				}
				if literals {
					if err := r.discardRest(res, line); err != nil {
						return nil, err
					}
				}
				for len(stack) > 1 {
					pop()
				}
				return stack[0], nil
			}
			stack = append(stack, nil)
			pos++
		case c == ')':
			if len(stack) == 1 {
				r.defect(res, DefectMalformed, pos)
			} else {
				if r.count++; r.count > r.lim.MaxItems {
					return nil, &item.LimitError{Limit: "response items", Max: int64(r.lim.MaxItems)}
				}
				pop()
			}
			pos++
		case c == '"':
			data, end, closed := unquote(line, pos+1)
			if !closed {
				r.defect(res, DefectUnterminatedQuoted, pos)
			}
			pos = end
			err = add(Value{Kind: KindQuoted, Data: data})
		default:
			if literals {
				if size, ok := literalAt(line, pos); ok {
					var name []byte
					if top := stack[len(stack)-1]; len(top) > 0 {
						name = top[len(top)-1].Data
					}
					v, err := r.literal(res, name, size, pos)
					if err != nil {
						return nil, err
					}
					if err := add(v); err != nil {
						return nil, err
					}
					if line, err = r.nextLine(res, line, size); err != nil {
						return nil, err
					}
					pos, lastClose = 0, bytes.LastIndexByte(line, ']')
					continue
				}
			}
			end := pos
		atom:
			for ; end < len(line); end++ {
				switch line[end] {
				case ' ', '(', ')', '"':
					break atom
				case '[':
					// A section specifier keeps its spaces and parentheses.
					// lastClose keeps a line of "[" from being searched again
					// and again.
					if end < lastClose {
						end += bytes.IndexByte(line[end:], ']')
					}
				}
			}
			v := Value{Kind: KindAtom, Data: line[pos:end:end]}
			if len(v.Data) == 3 && equalFold(string(v.Data), "NIL") {
				v.Kind = KindNil
			}
			pos = end
			err = add(v)
		}
		if err != nil {
			return nil, err
		}
	}
	if len(stack) > 1 {
		r.defect(res, DefectUnterminatedList, pos)
		for len(stack) > 1 {
			pop()
		}
	}
	return slices.Clip(stack[0]), nil
}

// unquote reads a quoted string from pos, just after its opening quote.
func unquote(line []byte, pos int) (data []byte, end int, closed bool) {
	for i := pos; i < len(line); i++ {
		switch line[i] {
		case '"':
			if data == nil {
				return line[pos:i:i], i + 1, true
			}
			return data, i + 1, true
		case '\\':
			if data == nil {
				data = append(make([]byte, 0, i-pos+16), line[pos:i]...)
			}
			if i+1 < len(line) {
				i++
			}
		}
		if data != nil {
			data = append(data, line[i])
		}
	}
	if data == nil {
		data = line[pos:]
	}
	return data, len(line), false
}

// literalAt reads "{n}" or "~{n}" (RFC 3516) that ends the line at pos.
func literalAt(line []byte, pos int) (size int64, ok bool) {
	if pos < len(line) && line[pos] == '~' {
		pos++
	}
	if len(line)-pos < 3 || line[pos] != '{' || line[len(line)-1] != '}' {
		return 0, false
	}
	for _, c := range line[pos+1 : len(line)-1] {
		if c < '0' || c > '9' {
			return 0, false
		}
		if size > (math.MaxInt64-9)/10 {
			size = math.MaxInt64 // beyond any limit
		} else {
			size = size*10 + int64(c-'0')
		}
	}
	return size, true
}

// trustedLiteral is how much room is made for a literal before its bytes are
// there, so that most messages are read into one buffer of their own size.
const trustedLiteral = 4 << 20

// literal reads the bytes of a literal of the given size.
func (r *Reader) literal(res *Response, name []byte, size int64, pos int) (Value, error) {
	if size > r.lim.MaxLiteral {
		return Value{}, &item.LimitError{Limit: "literal size", Max: r.lim.MaxLiteral}
	}
	if r.handler != nil && res.Kind == Untagged && res.HasNumber && res.Name == "FETCH" {
		body := &literalReader{r: r.src, n: size}
		taken, err := r.handler(Literal{Seq: res.Number, Item: string(name), Size: size}, body)
		if err != nil {
			return Value{}, err
		}
		if taken || body.n < size {
			_, err := io.Copy(io.Discard, body)
			return Value{Kind: KindStreamed, Size: size}, err
		}
	}
	if size > r.lim.MaxBufferedLiteral {
		r.defect(res, DefectLiteralSkipped, pos)
		_, err := io.Copy(io.Discard, &literalReader{r: r.src, n: size})
		return Value{Kind: KindSkipped, Size: size}, err
	}
	if err := r.hold(size); err != nil {
		return Value{}, err
	}
	// The announced size is only a claim: beyond trustedLiteral the buffer
	// grows as the bytes arrive.
	data := make([]byte, 0, min(size, trustedLiteral))
	for int64(len(data)) < size {
		if len(data) == cap(data) {
			data = slices.Grow(data, int(min(size-int64(len(data)), int64(len(data)))))
		}
		n, err := r.src.Read(data[len(data):min(int64(cap(data)), size)])
		data = data[:len(data)+n]
		if err != nil && int64(len(data)) < size {
			if err == io.EOF {
				err = io.ErrUnexpectedEOF
			}
			return Value{}, err
		}
	}
	return Value{Kind: KindLiteral, Data: data}, nil
}

// nextLine reads the line that continues a response after a literal.
func (r *Reader) nextLine(res *Response, line []byte, size int64) ([]byte, error) {
	r.offset += int64(len(line)) + 2 + size
	return r.readLine(res, false)
}

// discardRest reads past the literals and lines still belonging to a response
// that is no longer being parsed, so the next one starts in the right place.
func (r *Reader) discardRest(res *Response, line []byte) error {
	for {
		open := bytes.LastIndexByte(line, '{')
		if open < 0 {
			return nil
		}
		size, ok := literalAt(line, open)
		if !ok {
			return nil
		}
		if size > r.lim.MaxLiteral {
			return &item.LimitError{Limit: "literal size", Max: r.lim.MaxLiteral}
		}
		if _, err := io.Copy(io.Discard, &literalReader{r: r.src, n: size}); err != nil {
			return err
		}
		var err error
		if line, err = r.nextLine(res, line, size); err != nil {
			return err
		}
	}
}

// literalReader yields exactly n bytes of r.
type literalReader struct {
	r io.Reader
	n int64
}

func (l *literalReader) Read(p []byte) (int, error) {
	if l.n <= 0 {
		return 0, io.EOF
	}
	if int64(len(p)) > l.n {
		p = p[:l.n]
	}
	n, err := l.r.Read(p)
	l.n -= int64(n)
	if err == io.EOF {
		if l.n > 0 {
			err = io.ErrUnexpectedEOF
		} else {
			err = nil
		}
	}
	return n, err
}
