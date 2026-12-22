package eml

import "recursiveai.org/go/onemail/item"

// Address is one entry of an address list: a mailbox, or a named group of
// mailboxes (RFC 5322 section 3.4).
type Address struct {
	// Name is the decoded display name of a mailbox, or the name of a group.
	Name string
	// Addr is the mailbox's address, as [item.Address] describes it; "" for a
	// group, and for the empty address "<>".
	Addr string
	// Group marks a group; Members holds its mailboxes, possibly none.
	Group   bool
	Members []item.Address
}

// FormatParameters writes a value and its parameters, quoting values and using
// RFC 2231 extended and continued forms where needed. It returns
// [ErrInvalidHeader] if value or a parameter name is not a valid token.
func FormatParameters(value string, params Params) (string, error) {
	return "", errNotImplemented
}
