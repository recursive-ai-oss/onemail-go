package eml

import "testing"

// A quoted string joined to the word before it belongs to the address, which is
// kept as written.
func TestAddressWithQuoteInLocalPart(t *testing.T) {
	list, defects := ParseAddresses([]byte(`munn"."mary@gw.example`))
	if len(list) != 1 || list[0].Addr != `munn"."mary@gw.example` || list[0].Name != "" {
		t.Fatalf("%+v", list)
	}
	if len(defects) != 1 || defects[0].Code != DefectInvalidAddressSyntax {
		t.Errorf("defects %v", defects)
	}
}
