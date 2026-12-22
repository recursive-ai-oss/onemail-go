// Package olm reads Outlook for Mac archives (.olm files): zip files of XML
// records and attachment files, holding mail, appointments, contacts, tasks,
// notes, contact groups and categories. It only reads.
//
//	a, err := olm.Open("export.olm")
//	...
//	defer a.Close()
//	for it, err := range a.Items() {
//		if err != nil {
//			return err
//		}
//		subject, _ := it.Subject()
//		...
//	}
//
// Every record is an [Item], which answers the shared [item.Item] view and also
// gives the whole XML record as an [Element] tree, so nothing the file says is
// out of reach. What a record is comes from its element name, never from the
// name of the file that holds it.
//
// Listing builds one record at a time and reads attachments only when asked, so
// memory does not grow with the number of records or the size of the data. Two
// small indexes are kept once they are needed: one entry for each attachment
// file, and, when folders are listed one by one with [Folder.Messages], one for
// each record file.
//
// # Damage
//
// Reading does not fail on damaged content. A bad entry, a record over a limit
// or an attachment that is missing is recorded as an [item.Defect] and the rest
// of the archive is still read. Errors are returned only for I/O and for input
// that is not an archive at all ([ErrFormat]).
//
// Document type definitions are skipped: no entity they declare is expanded and
// nothing outside the file is ever opened.
//
// Dates in an archive carry no zone. They are read as UTC, with ZoneKnown false
// and the defect [DefectAmbiguousDateZone].
//
// The element names follow the XML schemas published with the OLMReader project.
package olm
