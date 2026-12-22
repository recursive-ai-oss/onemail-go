package mapi

import "sync"

// PropertyInfo describes a property MS-OXPROPS names.
type PropertyInfo struct {
	// Name is the canonical name, such as "PidTagSubject".
	Name string
	// Key is its ID or property name.
	Key Key
	// Type is the type MS-OXPROPS gives it. Stored properties may differ.
	Type PropType
}

var nameIndex = sync.OnceValues(func() (byName map[string]PropertyInfo, byKey map[Key]PropertyInfo) {
	byName, byKey = make(map[string]PropertyInfo, len(canonical)), make(map[Key]PropertyInfo, len(canonical))
	for _, p := range canonical {
		byName[p.Name] = p
		if _, ok := byKey[p.Key]; !ok {
			byKey[p.Key] = p
		}
	}
	return byName, byKey
})

// LookupName returns the property with a canonical name, such as
// "PidLidLocation".
func LookupName(name string) (PropertyInfo, bool) {
	byName, _ := nameIndex()
	p, ok := byName[name]
	return p, ok
}

// LookupKey returns the canonical name and declared type of a property. Where
// several names share a tagged ID, one of them is returned.
func LookupKey(k Key) (PropertyInfo, bool) {
	_, byKey := nameIndex()
	p, ok := byKey[k]
	return p, ok
}

// SetName returns the name of a property set, such as "PSETID_Common", or "".
func SetName(set GUID) string {
	for _, s := range setNames {
		if s.set == set {
			return s.name
		}
	}
	return ""
}

// LookupSet returns the property set with a name, such as
// "PS_PUBLIC_STRINGS".
func LookupSet(name string) (GUID, bool) {
	for _, s := range setNames {
		if s.name == name {
			return s.set, true
		}
	}
	return GUID{}, false
}

// Properties Outlook stores that MS-OXPROPS does not list.
const (
	// PidTagAttachContentDisposition is the Content-Disposition of the MIME
	// part an attachment came from.
	PidTagAttachContentDisposition ID = 0x3716
)
