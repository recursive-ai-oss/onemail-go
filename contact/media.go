package contact

import (
	"net/url"
	"strings"

	cl "recursiveai.org/go/onemail/contentline"
)

// Media is a PHOTO, LOGO, SOUND or KEY: data in the card, or a URI naming it.
type Media struct {
	// Inline reports that the card holds the data, a data URI included.
	Inline bool
	// URI is set when the card names the data instead.
	URI string
	// MediaType is the type in lower case, or "".
	MediaType string
	// Data is the decoded content; nil for a URI and for data that cannot be
	// decoded.
	Data []byte
	// Property is the line.
	Property *cl.Property
}

// mediaType completes the short TYPE values of vCard 2.1 and 3.0.
func mediaType(prop, t string) string {
	if t == "" || strings.Contains(t, "/") {
		return t
	}
	switch prop {
	case "SOUND":
		return "audio/" + t
	case "KEY":
		switch t {
		case "x509":
			return "application/pkix-cert"
		case "pgp":
			return "application/pgp-keys"
		}
		return "application/" + t
	}
	if t == "jpg" {
		t = "jpeg"
	}
	return "image/" + t
}

func (c *Card) media(name string) []Media {
	var out []Media
	for _, p := range c.Properties(name) {
		m := Media{Property: p}
		if t, ok := p.Param("MEDIATYPE"); ok {
			m.MediaType = strings.ToLower(t)
		} else {
			for _, t := range types(p) {
				switch t {
				case "pref", "home", "work":
				default:
					if m.MediaType == "" {
						m.MediaType = mediaType(name, t)
					}
				}
			}
		}
		v := p.Value()
		switch {
		case p.Encoding() != "":
			m.Inline = true
			if data, ok := p.Bytes(); ok {
				m.Data = data
			}
		case len(v) >= 5 && strings.EqualFold(v[:5], "data:"):
			m.Inline = true
			head, body, ok := strings.Cut(v[5:], ",")
			if !ok {
				break
			}
			parts := strings.Split(head, ";")
			if parts[0] != "" {
				m.MediaType = strings.ToLower(parts[0])
			}
			if strings.EqualFold(parts[len(parts)-1], "base64") {
				if data, ok := cl.DecodeBase64(cl.UnescapeText(body)); ok {
					m.Data = data
				}
			} else if s, err := url.PathUnescape(body); err == nil {
				m.Data = []byte(s)
			}
		default:
			m.URI = c.Text(p)
		}
		out = append(out, m)
	}
	return out
}

// Photos returns the PHOTO values.
func (c *Card) Photos() []Media { return c.media("PHOTO") }

// Logos returns the LOGO values.
func (c *Card) Logos() []Media { return c.media("LOGO") }

// Sounds returns the SOUND values.
func (c *Card) Sounds() []Media { return c.media("SOUND") }

// Keys returns the KEY values.
func (c *Card) Keys() []Media { return c.media("KEY") }
