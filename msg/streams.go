package msg

import (
	"context"

	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/mapi"
)

// Stream is one stream of a message file, as MS-OXMSG lays an object out.
type Stream struct {
	// Storage is the path of the recipient, attachment or embedded message
	// storage that holds the stream; nil for the top-level message.
	Storage []string
	// Name is the stream's name, such as "__substg1.0_0037001F".
	Name    string
	Content item.Content
}

// Streams encodes the property and value streams of a message and of its
// recipients, attachments and embedded messages just as the model has them:
// nothing is added, converted or renumbered, and the named property mapping is
// not part of the result. A named property must therefore have an ID, as one
// read from a file does. For a message read from a sound file, the streams are
// the file's own. The default limits of writing apply.
func Streams(m *mapi.Message) ([]Stream, error) {
	if err := m.Stale(); err != nil {
		return nil, err
	}
	c := newWriteConfig([]WriteOption{WithStrings(StringsAsGiven), WithoutRequiredProperties(), WithEmptyStrings()})
	var out []Stream
	p := &planner{writeConfig: c, ctx: context.Background(), names: map[mapi.PropertyName]int{}}
	p.emit = func(storage []string, name string, data []byte, content item.Content) {
		if content == nil {
			content = item.Bytes(data)
		}
		out = append(out, Stream{storage, name, content})
	}
	if m == nil {
		return nil, errNoMessage
	}
	err := p.messages(pending{m: m})
	if err == nil || err == errStop {
		err = p.refused()
	}
	if err != nil {
		return nil, err
	}
	return out, nil
}
