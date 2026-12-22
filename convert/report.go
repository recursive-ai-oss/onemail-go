package convert

import (
	"recursiveai.org/go/onemail/internal/losslog"
	"recursiveai.org/go/onemail/item"
)

// Codes used in either direction.
const (
	// CodeStoreBookkeeping marks identifiers, flags and sizes that belong to
	// the store an item was in.
	CodeStoreBookkeeping item.Code = "store-bookkeeping"
	// CodeDerivedProperty marks a value that follows from others that were
	// carried.
	CodeDerivedProperty item.Code = "derived-property"
	// CodeMessageClassNotCarried says the class of the item has no form in the
	// target.
	CodeMessageClassNotCarried item.Code = "message-class-not-carried"
	// CodeLimitExceeded says that a limit of the conversion left something out.
	CodeLimitExceeded item.Code = "limit-exceeded"
	// CodeDamagedStructure says that a binary structure was damaged and only
	// part of it could be used.
	CodeDamagedStructure item.Code = "damaged-structure"
	// CodeMissingTime says a time the target requires is absent.
	CodeMissingTime item.Code = "missing-time"
)

// reporter gathers the report of one conversion.
type reporter struct{ losslog.Log }
