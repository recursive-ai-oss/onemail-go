package calendar

import (
	"slices"

	"recursiveai.org/go/onemail/item"
)

// Family is the defect family of expansion and zone resolution. Defects of
// reading are in the contentline family.
const Family item.Family = "calendar"

// Defects of expansion and time zones. Each is reported once by an expansion
// or a [Zones].
const (
	DefectAmbiguousExdateType          item.Code = "ambiguous-exdate-type"
	DefectAmbiguousRepeatedLocalTime   item.Code = "ambiguous-repeated-local-time"
	DefectAmbiguousSkippedLocalTime    item.Code = "ambiguous-skipped-local-time"
	DefectAmbiguousUnsynchronizedStart item.Code = "ambiguous-unsynchronized-start"
	DefectAmbiguousUntilType           item.Code = "ambiguous-until-type"
	DefectAmbiguousWindowsZone         item.Code = "ambiguous-windows-zone"
	DefectAmbiguousZoneName            item.Code = "ambiguous-zone-name"
	DefectDuplicateOverride            item.Code = "duplicate-override"
	DefectInvalidRule                  item.Code = "invalid-rule"
	DefectInvalidTimeZone              item.Code = "invalid-time-zone"
	DefectIterationLimit               item.Code = "iteration-limit"
	DefectMissingStart                 item.Code = "missing-start"
	DefectOccurrenceLimit              item.Code = "occurrence-limit"
	DefectOrdinalIgnored               item.Code = "ordinal-ignored"
	DefectOrphanOverride               item.Code = "orphan-override"
	DefectScanLimit                    item.Code = "scan-limit"
	DefectTimeRuleOnDate               item.Code = "time-rule-on-date"
	DefectUnknownTimeZone              item.Code = "unknown-time-zone"
	DefectUnsupportedRScale            item.Code = "unsupported-rscale"
)

type report struct{ list []item.Defect }

func (r *report) add(code item.Code, offset int64) {
	if !slices.ContainsFunc(r.list, func(d item.Defect) bool { return d.Code == code }) {
		r.list = append(r.list, item.Defect{Family: Family, Code: code, Offset: offset})
	}
}
