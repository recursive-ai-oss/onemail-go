package openpgp

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"recursiveai.org/go/onecrypto"
	pgp "recursiveai.org/go/onecrypto/openpgp"
	"recursiveai.org/go/onemail/eml"
)

// maxAutocrypt is the most headers of each kind read.
const maxAutocrypt = 64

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
	// Selected is the header to use: the only valid one naming From, or nil. It
	// is nil too when a header was too large to read.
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

// keyDataSize is about the number of bytes the keydata attribute decodes to.
func keyDataSize(value string) int {
	for part := range strings.SplitSeq(value, ";") {
		if name, data, ok := strings.Cut(part, "="); ok && strings.TrimSpace(name) == "keydata" {
			space := strings.Count(data, " ") + strings.Count(data, "\t")
			return (len(data) - space) / 4 * 3
		}
	}
	return 0
}

// ReadAutocrypt reads the Autocrypt headers of a message, or of the decrypted
// content of one.
func ReadAutocrypt(m *eml.Message) *Autocrypt {
	a := &Autocrypt{}
	if m == nil || m.Root == nil {
		return a
	}
	if from := fromList(m); len(from) == 1 {
		a.From = from[0]
	}
	for f := range m.Root.Header.All() {
		list := &a.Headers
		switch lower(f.Name()) {
		case "autocrypt":
		case "autocrypt-gossip":
			list = &a.Gossip
		default:
			continue
		}
		if len(*list) >= maxAutocrypt {
			continue
		}
		e := AutocryptEntry{Value: unfold(f)}
		// The key data is a stranger's, so its size is checked before it is
		// parsed.
		if keyDataSize(e.Value) > defaultCertificateBytes {
			e.Err = fmt.Errorf("openpgp: Autocrypt key data over the size limit: %w", onecrypto.ErrLimit)
			*list = append(*list, e)
			continue
		}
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
	// More than one header naming the sender means none (Autocrypt Level 1,
	// section 2.1). One too large to read may name the sender as well.
	if n != 1 || overSize(a.Headers) {
		a.Selected = nil
	}
	return a
}

// overSize reports a header that was too large to read.
func overSize(list []AutocryptEntry) bool {
	return slices.ContainsFunc(list, func(e AutocryptEntry) bool { return errors.Is(e.Err, onecrypto.ErrLimit) })
}

// AutocryptMessage returns what of a received message a peer's state depends
// on, for [pgp.AutocryptPeer.Update].
func AutocryptMessage(m *eml.Message, received time.Time, spam bool) pgp.AutocryptMessage {
	if m == nil || m.Root == nil {
		return pgp.AutocryptMessage{Received: received, Spam: spam}
	}
	ct, _ := m.Root.ContentType()
	out := pgp.AutocryptMessage{From: fromList(m), Received: received, Spam: spam, Report: ct == "multipart/report"}
	if d, ok := m.Sent(); ok {
		out.Date = d.Time
	}
	// With a header too large to read, none is passed on: it may be the second
	// one that names the sender, which leaves neither to be used.
	if headers := ReadAutocrypt(m).Headers; !overSize(headers) {
		for _, e := range headers {
			out.Headers = append(out.Headers, e.Value)
		}
	}
	return out
}
