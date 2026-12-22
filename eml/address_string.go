package eml

import (
	"strings"

	"recursiveai.org/go/onemail/item"
)

// String returns the entry as RFC 5322 section 3.4 writes it: a mailbox as
// [item.Address.String] does, or a group as "Name: a@example.org, b@example.org;".
func (a Address) String() string {
	if !a.Group {
		return item.Address{Name: a.Name, Addr: a.Addr}.String()
	}
	// The name is quoted and cleaned as that of a mailbox is.
	name := strings.TrimSuffix(item.Address{Name: a.Name}.String(), " <>")
	members := make([]string, len(a.Members))
	for i, m := range a.Members {
		members[i] = m.String()
	}
	if len(members) == 0 {
		return name + ":;"
	}
	return name + ": " + strings.Join(members, ", ") + ";"
}
