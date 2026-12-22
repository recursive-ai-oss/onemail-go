package item

import "strings"

// Family groups defect codes by the layer that raises them, such as "mime" or
// "mapi". Each package that reads a format declares its family.
type Family string

// Code names one kind of defect, or the rule behind a [Loss], in lower case with
// hyphens, such as "missing-final-boundary". Each package that raises one
// declares its codes. A code keeps its meaning across releases; new ones may be
// added.
type Code string

// Ambiguous reports whether the code marks a choice between readings that mail
// software makes differently, rather than plain damage. Such codes begin with
// "ambiguous-".
func (c Code) Ambiguous() bool { return strings.HasPrefix(string(c), "ambiguous-") }

// DefectLimitExceeded says that more defects were found than are kept. Every
// family uses it, as the last defect of a list that was cut.
const DefectLimitExceeded Code = "defect-limit-exceeded"

// Defect is something a reader repaired, guessed or refused. Defects are data:
// they never stop reading.
type Defect struct {
	Family Family
	Code   Code
	// Offset is the byte position in the item's own bytes, or in the input of
	// the function that reported it. It is -1 when there is no position.
	Offset int64
	// File is the name of the file Offset belongs to, within a store made of
	// several; otherwise "".
	File string
}

// String returns the defect as "family: code at offset n in file", leaving out
// what it does not have.
func (d Defect) String() string {
	s := string(d.Family) + ": " + string(d.Code)
	if d.Offset >= 0 {
		s += " at offset " + itoa(d.Offset)
	}
	if d.File != "" {
		s += " in " + d.File
	}
	return s
}
