package dkim

import (
	"encoding/binary"
	"errors"
	"strings"
	"time"
)

// Bounds on a DNS reply.
const (
	maxPointers = 32
	maxAnswers  = 128
	maxTXTBytes = 64 << 10
	maxAliases  = 8
)

const (
	typeCNAME = 5
	typeTXT   = 16
	typeOPT   = 41
	classIN   = 1
)

var errDNSMessage = errors.New("dkim: malformed DNS message")

// dnsName encodes the name of a query (RFC 1035 section 3.1).
func dnsName(name string) ([]byte, bool) {
	name = strings.TrimSuffix(name, ".")
	var out []byte
	if name != "" {
		for label := range strings.SplitSeq(name, ".") {
			if label == "" || len(label) > 63 {
				return nil, false
			}
			out = append(append(out, byte(len(label))), label...)
			if len(out) > 254 {
				return nil, false
			}
		}
	}
	return append(out, 0), true
}

// dnsQuery builds a recursive TXT query with an EDNS0 record (RFC 6891).
func dnsQuery(id uint16, name []byte, payload int) []byte {
	b := binary.BigEndian.AppendUint16(nil, id)
	b = append(b, 1, 0, 0, 1, 0, 0, 0, 0, 0, 1)
	b = append(b, name...)
	b = append(b, 0, typeTXT, 0, classIN)
	b = append(b, 0, 0, typeOPT)
	b = binary.BigEndian.AppendUint16(b, uint16(payload))
	return append(b, 0, 0, 0, 0, 0, 0)
}

// readName reads a possibly compressed name at off, in lower case without the
// final dot, and returns the offset after it. A pointer must point before the
// labels being read, so reading ends.
func readName(msg []byte, off int) (string, int, error) {
	var b []byte
	next, jumps, start := -1, 0, off
	for {
		if off >= len(msg) {
			return "", 0, errDNSMessage
		}
		n := int(msg[off])
		switch n & 0xC0 {
		case 0xC0:
			if off+1 >= len(msg) {
				return "", 0, errDNSMessage
			}
			target := (n&0x3F)<<8 | int(msg[off+1])
			if target >= start || jumps == maxPointers {
				return "", 0, errDNSMessage
			}
			if next < 0 {
				next = off + 2
			}
			off, start = target, target
			jumps++
		case 0:
			if n == 0 {
				if next < 0 {
					next = off + 1
				}
				return string(b), next, nil
			}
			if off+1+n > len(msg) || len(b)+n+1 > 255 {
				return "", 0, errDNSMessage
			}
			if len(b) > 0 {
				b = append(b, '.')
			}
			for _, c := range msg[off+1 : off+1+n] {
				// A dot inside a label must not pass for a label boundary.
				if c == '.' {
					c = 0
				}
				b = append(b, lowerByte(c))
			}
			off += 1 + n
		default:
			return "", 0, errDNSMessage
		}
	}
}

// replyMatches reports whether msg is a response to the query: same ID, the
// response bit, and the one question asked (RFC 5452 section 9.1). It returns
// the offset of the answers.
func replyMatches(msg []byte, id uint16, name string) (int, bool) {
	if len(msg) < 12 || binary.BigEndian.Uint16(msg) != id || msg[2]&0x80 == 0 ||
		binary.BigEndian.Uint16(msg[4:]) != 1 {
		return 0, false
	}
	got, off, err := readName(msg, 12)
	if err != nil || off+4 > len(msg) || got != name ||
		binary.BigEndian.Uint16(msg[off:]) != typeTXT || binary.BigEndian.Uint16(msg[off+2:]) != classIN {
		return 0, false
	}
	return off + 4, true
}

type dnsAnswer struct {
	truncated bool
	records   []string
	ttl       time.Duration
}

type dnsRecord struct {
	ttl    uint32
	target string
	texts  string
}

// parseReply reads the answers of a matched reply, following aliases from name.
// The error is ErrNameNotFound, ErrNoRecords, ErrDNS or errDNSMessage.
func parseReply(msg []byte, off int, name string) (dnsAnswer, error) {
	var a dnsAnswer
	if msg[2]&0x02 != 0 {
		a.truncated = true
		return a, nil
	}
	switch msg[3] & 0x0F {
	case 0:
	case 3:
		return a, ErrNameNotFound
	default:
		return a, ErrDNS
	}
	count := int(binary.BigEndian.Uint16(msg[6:]))
	texts := map[string][]dnsRecord{}
	aliases := map[string]dnsRecord{}
	for range min(count, maxAnswers) {
		owner, next, err := readName(msg, off)
		if err != nil || next+10 > len(msg) {
			return a, errDNSMessage
		}
		kind := binary.BigEndian.Uint16(msg[next:])
		class := binary.BigEndian.Uint16(msg[next+2:])
		r := dnsRecord{ttl: binary.BigEndian.Uint32(msg[next+4:])}
		if r.ttl > 1<<31-1 {
			r.ttl = 0 // RFC 2181 section 8
		}
		data := next + 10
		off = data + int(binary.BigEndian.Uint16(msg[next+8:]))
		if off > len(msg) {
			return a, errDNSMessage
		}
		switch {
		case class != classIN:
		case kind == typeCNAME:
			target, end, err := readName(msg, data)
			if err != nil || end != off {
				return a, errDNSMessage
			}
			r.target = target
			aliases[owner] = r
		case kind == typeTXT:
			var text []byte
			p := data
			for p < off {
				n := int(msg[p])
				if p+1+n > off {
					break
				}
				text = append(text, msg[p+1:p+1+n]...)
				p += 1 + n
			}
			// Strings that do not fill the record exactly spoil it alone.
			if p == off && off > data {
				r.texts = string(text)
				texts[owner] = append(texts[owner], r)
			}
		}
	}
	ttl := uint32(1<<31 - 1)
	for range maxAliases + 1 {
		if found := texts[name]; found != nil {
			size := 0
			for _, r := range found {
				size += len(r.texts)
				if size > maxTXTBytes {
					return a, ErrDNS
				}
				a.records = append(a.records, r.texts)
				ttl = min(ttl, r.ttl)
			}
			a.ttl = time.Duration(ttl) * time.Second
			return a, nil
		}
		alias, ok := aliases[name]
		if !ok {
			return a, ErrNoRecords
		}
		name, ttl = alias.target, min(ttl, alias.ttl)
	}
	return a, ErrDNS
}
