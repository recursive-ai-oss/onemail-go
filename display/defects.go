package display

import "recursiveai.org/go/onemail/item"

// The defects of bodies and their conversions. A code that starts with
// "ambiguous" says which way a message that can be read two ways was read.
const (
	DefectInputTruncated    item.Code = "input-truncated"
	DefectOutputTruncated   item.Code = "output-truncated"
	DefectHTMLLimit         item.Code = "html-limit-exceeded"
	DefectNestingTooDeep    item.Code = "nesting-too-deep"
	DefectTableTooLarge     item.Code = "table-too-large"
	DefectWhitespaceBounded item.Code = "whitespace-run-bounded"
	DefectQuoteDepthCapped  item.Code = "quote-depth-capped"
	DefectControlsRemoved   item.Code = "control-characters-removed"
	DefectAlternativeOrder  item.Code = "ambiguous-alternative-order"
	DefectStaleText         item.Code = "ambiguous-stale-text"
	DefectEmptyHTML         item.Code = "ambiguous-empty-html"
	DefectOnlyRTF           item.Code = "only-rtf-available"
)

// addDefect adds a code to the list once.
func addDefect(list *[]item.Defect, code item.Code) {
	for _, d := range *list {
		if d.Code == code {
			return
		}
	}
	*list = append(*list, item.Defect{Family: Family, Code: code, Offset: -1})
}
