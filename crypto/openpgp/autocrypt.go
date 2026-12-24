package openpgp

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"time"

	"recursiveai.org/go/onecrypto"
	pgp "recursiveai.org/go/onecrypto/openpgp"
	"recursiveai.org/go/onemail/eml"
)

// maxAutocrypt is the most headers of each kind parsed.
const maxAutocrypt = 64

// maxAutocryptHeader is the largest header field, with its name and folding,
// that is valid: a sender may not send a larger one, and a reader should treat
// one as invalid (Autocrypt Level 1, section "The Autocrypt Header").
const maxAutocryptHeader = 10 << 10

// AutocryptEntry is one Autocrypt or Autocrypt-Gossip header field.
type AutocryptEntry struct {
	// Value is the field's value, unfolded.
	Value string
	// Address, Certificate and PreferEncrypt are set when Err is nil. The
	// certificate has not been judged.
	Address       string
	Certificate   *pgp.Certificate
	PreferEncrypt bool
	Err           error
	// MatchesFrom reports that Address is the one address in From.
	MatchesFrom bool
}

// Autocrypt is what a message's header says about keys (Autocrypt Level 1).
type Autocrypt struct {
	// From is the address of From when it names exactly one.
	From    string
	Headers []AutocryptEntry
	// Gossip lists Autocrypt-Gossip fields. They count only from the decrypted
	// content of a message, for that message's recipients.
	Gossip []AutocryptEntry
	// Selected is the header to use: the only valid one naming From, or nil.
	Selected *AutocryptEntry
}

func fromList(m *eml.Message) []string {
	var from []string
	for f := range m.Root.Header.All() {
		if lower(f.Name()) == "from" {
			from = append(from, addresses(f)...)
		}
	}
	return from
}

func unfold(f eml.Field) string {
	return strings.TrimSpace(strings.NewReplacer("\r", "", "\n", "").Replace(string(f.Raw())))
}

// fieldSize is the length of a header field as sent: name, colon and value,
// with every line break of the folding counted as CR LF, whatever the message
// is stored with, and without the one that ends the field.
func fieldSize(f eml.Field) int {
	raw := f.Raw()
	return len(f.Name()) + 1 + len(raw) + bytes.Count(raw, []byte("\n")) - bytes.Count(raw, []byte("\r\n"))
}

// ReadAutocrypt reads the Autocrypt headers of a message, or of the decrypted
// content of one.
//
// A field over 10 KiB is invalid: its Err matches [onecrypto.ErrLimit], its key
// is not parsed, and like any other invalid field it is discarded, so it does
// not stand in the way of a single valid one. Someone able to add fields to a
// message can therefore have a key of their own selected where the sender's
// field is over the limit; Autocrypt Level 1 does not defend against that, as
// the same party could replace the field. Of each kind, the first 64 fields
// within the limit are parsed.
func ReadAutocrypt(m *eml.Message) *Autocrypt {
	a := &Autocrypt{}
	if m == nil || m.Root == nil {
		return a
	}
	if from := fromList(m); len(from) == 1 {
		a.From = from[0]
	}
	var parsed, parsedGossip int
	for f := range m.Root.Header.All() {
		list, n := &a.Headers, &parsed
		switch lower(f.Name()) {
		case "autocrypt":
		case "autocrypt-gossip":
			list, n = &a.Gossip, &parsedGossip
		default:
			continue
		}
		// The field is a stranger's, so its size is checked before anything
		// is made of it. Fields over it take none of the places of the others.
		if fieldSize(f) > maxAutocryptHeader {
			if len(*list) < maxAutocrypt {
				*list = append(*list, AutocryptEntry{Value: unfold(f), Err: fmt.Errorf("openpgp: an Autocrypt header over 10 KiB is invalid: %w", onecrypto.ErrLimit)})
			}
			continue
		}
		if *n >= maxAutocrypt {
			continue
		}
		*n++
		e := AutocryptEntry{Value: unfold(f)}
		address, cert, mutual, err := pgp.ParseAutocryptHeader(e.Value)
		switch {
		case err != nil:
			e.Err = err
		case cert.HasSecret():
			e.Err = errors.New("openpgp: an Autocrypt header carries a secret key")
		default:
			e.Address, e.Certificate, e.PreferEncrypt = address, cert, mutual
			e.MatchesFrom = a.From != "" && lower(address) == lower(a.From)
		}
		*list = append(*list, e)
	}
	n := 0
	for i := range a.Headers {
		if a.Headers[i].MatchesFrom {
			a.Selected = &a.Headers[i]
			n++
		}
	}
	// More than one valid header naming the sender means none (Autocrypt
	// Level 1, section "Updating Autocrypt Peer State").
	if n != 1 {
		a.Selected = nil
	}
	return a
}

// AutocryptMessage returns what of a received message a peer's state depends
// on, for [pgp.AutocryptPeer.Update]. Its headers are those [ReadAutocrypt]
// finds no fault with; invalid ones, one over 10 KiB among them, are left out.
func AutocryptMessage(m *eml.Message, received time.Time, spam bool) pgp.AutocryptMessage {
	if m == nil || m.Root == nil {
		return pgp.AutocryptMessage{Received: received, Spam: spam}
	}
	ct, _ := m.Root.ContentType()
	out := pgp.AutocryptMessage{From: fromList(m), Received: received, Spam: spam, Report: ct == "multipart/report"}
	if d, ok := m.Sent(); ok {
		out.Date = d.Time
	}
	for _, e := range ReadAutocrypt(m).Headers {
		if e.Err == nil {
			out.Headers = append(out.Headers, e.Value)
		}
	}
	return out
}
