package render

import (
	"encoding/base64"
	"errors"
	"strings"

	"recursiveai.org/go/oneimage"
	"recursiveai.org/go/onerender"
)

const maxUnserved = 1000

// resource answers the engine's requests for addresses other than the data:
// addresses it decodes itself. The caller's function is the only source.
func (j *job) resource(url string) (data []byte, ok bool) {
	if isData(url) {
		return nil, false
	}
	if j.o.resources != nil && j.ctx.Err() == nil {
		data, ok = j.fetch(url)
	}
	if !ok {
		if len(j.unserved) < maxUnserved && !j.unserved[url] {
			if j.unserved == nil {
				j.unserved = map[string]bool{}
			}
			j.unserved[url] = true
			j.res.Unserved = append(j.res.Unserved, url)
			j.res.defect(DefectResourceNotServed)
		}
		return nil, false
	}
	return data, true
}

// fetch asks the caller once for an address, so that the bytes that were
// measured are the bytes that are drawn.
func (j *job) fetch(url string) ([]byte, bool) {
	f, seen := j.fetched[url]
	if !seen {
		func() {
			defer func() {
				if recover() != nil {
					f = fetched{}
				}
			}()
			f.data, f.ok = j.o.resources(url)
		}()
		if j.fetched == nil {
			j.fetched = map[string]fetched{}
		}
		j.fetched[url] = f
	}
	return f.data, f.ok
}

type fetched struct {
	data []byte
	ok   bool
}

func isData(url string) bool { return len(url) >= 5 && strings.EqualFold(url[:5], "data:") }

// The engine keeps the decoded pixels of every image, so a few small files that
// declare huge sizes would take all memory. Each image is therefore measured
// before the engine sees it: those carried in the document by limitImages,
// those from the caller's function by imageSource.

// limitImages blanks the data: images of the document that are over the limits.
// The sanitiser writes each as "data:image/type;base64," followed by the base64
// alphabet alone, in attributes and style sheets alike (RFC 2397).
func (j *job) limitImages(doc string) string {
	const start, mark = "data:image/", ";base64,"
	var b strings.Builder
	done := 0
	for at := 0; ; {
		i := strings.Index(doc[at:], start)
		if i < 0 {
			break
		}
		i += at
		at = i + len(start)
		n := at
		for n < len(doc) && (doc[n] >= 'a' && doc[n] <= 'z' || doc[n] == '-' || doc[n] == '+' || doc[n] == '.') {
			n++
		}
		if !strings.HasPrefix(doc[n:], mark) {
			continue
		}
		body := n + len(mark)
		end := body
		for end < len(doc) && base64Byte(doc[end]) {
			end++
		}
		at = end
		if j.allow(doc[i:end], func() ([]byte, bool) {
			data, err := base64.RawStdEncoding.DecodeString(strings.TrimRight(doc[body:end], "="))
			return data, err == nil
		}) {
			continue
		}
		b.WriteString(doc[done:i])
		b.WriteString("data:,")
		done = end
	}
	if done == 0 {
		return doc
	}
	b.WriteString(doc[done:])
	return b.String()
}

func base64Byte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '+' || c == '/' || c == '='
}

// imageSource is asked for every image address but data: before the engine
// loads it. An image that may not be drawn is answered as one that failed to
// load; anything else is left to the engine.
func (j *job) imageSource(address string) (onerender.ImageInfo, bool) {
	if isData(address) || j.o.resources == nil || j.ctx.Err() != nil {
		return onerender.ImageInfo{}, false
	}
	if _, found := j.fetch(address); !found {
		return onerender.ImageInfo{}, false // resource reports it
	}
	allowed := j.allow(address, func() ([]byte, bool) { return j.fetch(address) })
	return onerender.ImageInfo{}, !allowed
}

// allow says whether an image may be drawn, counting each different one once.
func (j *job) allow(address string, data func() ([]byte, bool)) bool {
	ok, seen := j.images[address]
	if !seen {
		if b, found := data(); found {
			ok = j.takeImage(b)
		}
		if j.images == nil {
			j.images = map[string]bool{}
		}
		j.images[address] = ok
	}
	return ok
}

// takeImage counts an image's pixels against the limits and reports one that is
// over them. What cannot be measured is not drawn either: the engine could not
// decode it, and SVG, which it might, is not wanted.
func (j *job) takeImage(data []byte) bool {
	info, err := oneimage.IdentifyBytes(data)
	var over *oneimage.LimitError
	if errors.As(err, &over) {
		j.res.defect(DefectImageLimited)
		return false
	}
	if err != nil || info.Width <= 0 || info.Height <= 0 || info.Format == "svg" {
		return false
	}
	frame := int64(info.Width) * int64(info.Height)
	frames := int64(max(info.NumFrames, 1))
	if frame > j.o.limits.MaxImagePixels || frames > j.o.limits.MaxImagePixels/frame ||
		frame*frames > j.o.limits.MaxTotalImagePixels-j.pixels {
		j.res.defect(DefectImageLimited)
		return false
	}
	j.pixels += frame * frames
	return true
}
