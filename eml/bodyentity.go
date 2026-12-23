package eml

// BodyEntity returns the part that holds the body of a media type, such as
// "text/plain" or "text/html", chosen as [Message.TextBody] and
// [Message.HTMLBody] choose it, or nil when there is none. It gives what the
// shared view does not, such as the part's Content-Type parameters.
// It is nil too for a tree that shares entities without bound, for which
// [Message.TextBody] returns the error.
func (m *Message) BodyEntity(mediaType string) *Entity {
	e, _ := m.bodyEntity(mediaType)
	return e
}
