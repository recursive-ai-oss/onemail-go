package eml

import (
	"bytes"
	"errors"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"recursiveai.org/go/onemail/item"
)

// ReportKind says what a multipart/report carries.
type ReportKind uint8

// The kinds.
const (
	// ReportOther is a report whose machine-readable part this package does
	// not read, or that has none.
	ReportOther ReportKind = iota
	// ReportDeliveryStatus is a delivery status notification (RFC 3464, and
	// RFC 6533 for internationalised ones).
	ReportDeliveryStatus
	// ReportDisposition is a message disposition notification, such as a read
	// receipt (RFC 8098).
	ReportDisposition
	// ReportFeedback is an abuse or other feedback report (RFC 5965).
	ReportFeedback
)

// String returns the report-type of the kind, or "unknown".
func (k ReportKind) String() string {
	switch k {
	case ReportDeliveryStatus:
		return "delivery-status"
	case ReportDisposition:
		return "disposition-notification"
	case ReportFeedback:
		return "feedback-report"
	}
	return "unknown"
}

func reportKind(mediaType string) ReportKind {
	switch mediaType {
	case "message/delivery-status", "message/global-delivery-status":
		return ReportDeliveryStatus
	case "message/disposition-notification", "message/global-disposition-notification":
		return ReportDisposition
	case "message/feedback-report":
		return ReportFeedback
	}
	return ReportOther
}

// ErrReportKind is returned when a report is read as a kind it is not.
var ErrReportKind = errors.New("eml: the report is of another kind")

// Report is a view of a multipart/report entity (RFC 6522): a text for people,
// a part for programs and, optionally, the message reported on. It reads the
// tree and changes nothing.
type Report struct {
	// Entity is the multipart/report itself.
	Entity *Entity
	// Type is the report-type parameter in lower case, "" when absent.
	Type string
	// Kind is decided by the media type of Machine, whatever Type says.
	Kind ReportKind
	// Human, Machine and Original are the first, second and third parts; nil
	// when the report has no such part.
	Human, Machine, Original *Entity
	// Defects says where the structure is not that of RFC 6522.
	Defects []item.Defect
}

// ReportOf returns the view of e, and false when e is not a multipart/report.
func ReportOf(e *Entity) (*Report, bool) {
	t, params := e.ContentType()
	if t != "multipart/report" || e.kind != KindMultipart {
		return nil, false
	}
	r := &Report{Entity: e, Type: authLower(params.Get("report-type"))}
	for i, p := range []**Entity{&r.Human, &r.Machine, &r.Original} {
		if i < len(e.parts) {
			*p = e.parts[i]
		}
	}
	if r.Machine != nil {
		mt := r.Machine.mediaType()
		r.Kind = reportKind(mt)
	}
	if r.Type == "" || r.Machine == nil || r.Kind != ReportOther && r.Type != r.Kind.String() {
		at := max(e.start, 0)
		if e.src == nil {
			at = -1
		}
		r.Defects = []item.Defect{{Family: Family, Code: DefectReportStructureInvalid, Offset: at}}
	}
	return r, true
}

// FindReport returns the view of the first multipart/report in e, in document
// order, attached messages included.
func FindReport(e *Entity) (*Report, bool) {
	// The first in document order is the same when each entity is looked at
	// once, however often a built tree holds it.
	for _, x := range e.distinct() {
		if r, ok := ReportOf(x); ok {
			return r, true
		}
	}
	return nil, false
}

// HeadersOnly reports that the returned message is given by its header block
// alone.
func (r *Report) HeadersOnly() bool {
	if r.Original == nil {
		return false
	}
	switch t := r.Original.mediaType(); t {
	case "text/rfc822-headers", "message/rfc822-headers", "message/global-headers":
		return true
	}
	return false
}

// OriginalMessage returns the message reported on, or its header block as a
// message without a body. It is nil, without an error, when the report returns
// neither. A message that was not parsed with the tree is parsed with opts.
func (r *Report) OriginalMessage(opts ...Option) (*Message, error) {
	o := r.Original
	if o == nil {
		return nil, nil
	}
	if o.kind == KindMessage && o.embedded != nil {
		return NewMessage(o.embedded), nil
	}
	t := o.mediaType()
	if !r.HeadersOnly() && t != "message/rfc822" && t != "message/global" {
		return nil, nil
	}
	data, err := readPrefix(o.Content(), newConfig(opts).limits.MaxTotalBytes)
	if err != nil {
		return nil, err
	}
	return Parse(data, opts...)
}

// readPrefix reads at most max bytes of content, which may be nil.
func readPrefix(c item.Content, max int64) ([]byte, error) {
	if c == nil {
		return nil, nil
	}
	rc, err := c.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	var r io.Reader = rc
	if max > 0 && max < 1<<62 {
		r = io.LimitReader(rc, max)
	}
	return io.ReadAll(r)
}

// machine reads the body of the machine-readable part, one byte past the limit
// so that the parser sees that it was cut.
func (r *Report) machine(kind ReportKind, opts []Option) ([]byte, error) {
	if r.Kind != kind || r.Machine == nil {
		return nil, ErrReportKind
	}
	max := newConfig(opts).limits.MaxReportBytes
	if max > 0 && max < 1<<62 {
		max++
	}
	return readPrefix(r.Machine.Content(), max)
}

// DeliveryStatus reads the machine-readable part of a delivery status report.
// The error is ErrReportKind for another kind of report.
func (r *Report) DeliveryStatus(opts ...Option) (*DeliveryStatus, error) {
	b, err := r.machine(ReportDeliveryStatus, opts)
	if err != nil {
		return nil, err
	}
	return ParseDeliveryStatus(b, opts...), nil
}

// DispositionNotification reads the machine-readable part of a disposition
// notification. The error is ErrReportKind for another kind of report.
func (r *Report) DispositionNotification(opts ...Option) (*DispositionNotification, error) {
	b, err := r.machine(ReportDisposition, opts)
	if err != nil {
		return nil, err
	}
	return ParseDispositionNotification(b, opts...), nil
}

// FeedbackReport reads the machine-readable part of a feedback report. The
// error is ErrReportKind for another kind of report.
func (r *Report) FeedbackReport(opts ...Option) (*FeedbackReport, error) {
	b, err := r.machine(ReportFeedback, opts)
	if err != nil {
		return nil, err
	}
	return ParseFeedbackReport(b, opts...), nil
}

// checker collects the defects found in the values of fields.
type checker struct{ found }

func (c *checker) at(code item.Code, f *ReportField) {
	c.add(code, int(max(f.Offset, 0)))
}

// block checks the fields of one block: repeats of those that may stand once,
// and the presence of those that must be there.
func (c *checker) block(b ReportBlock, single, required []string) {
	seen := make(map[string]bool, len(single))
	for i := range b {
		name := authLower(b[i].Name)
		if !slices.Contains(single, name) {
			continue
		}
		if seen[name] {
			c.at(DefectAmbiguousReportDuplicateField, &b[i])
		}
		seen[name] = true
	}
	for _, name := range required {
		if !seen[name] {
			offset := 0
			if len(b) > 0 {
				offset = int(max(b[0].Offset, 0))
			}
			c.add(DefectReportMissingField, offset)
		}
	}
}

// values checks every field of a block that has a syntax of its own.
func (c *checker) values(b ReportBlock, valid map[string]func(string) bool) {
	for i := range b {
		if ok := valid[authLower(b[i].Name)]; ok != nil && !ok(b[i].Value) {
			c.at(DefectReportInvalidFieldValue, &b[i])
		}
	}
}

func isTyped(s string) bool  { _, ok := ParseTypedValue(s); return ok }
func isStatus(s string) bool { _, ok := ParseStatusCode(s); return ok }
func isAction(s string) bool { return deliveryAction(s) != ActionUnknown }
func isDispositionValue(s string) bool {
	_, ok := ParseDisposition(s)
	return ok
}
func isReportDate(s string) bool { _, ok := reportDate(s); return ok }
func isCount(s string) bool      { _, ok := reportCount(s); return ok }

func reportDate(s string) (item.Date, bool) {
	if s == "" {
		return item.Date{}, false
	}
	d, _ := ParseDate([]byte(s))
	return d, !d.Time.IsZero()
}

func reportCount(s string) (int, bool) {
	n, err := strconv.ParseUint(strings.Trim(stripCommentString(s), " \t"), 10, 31)
	return int(n), err == nil
}

func (b ReportBlock) typed(name string) (TypedValue, bool) {
	return ParseTypedValue(b.Get(name))
}

func (b ReportBlock) date(name string) (item.Date, bool) { return reportDate(b.Get(name)) }

// DeliveryAction is what was done with a message for one recipient (RFC 3464
// section 2.3.3).
type DeliveryAction string

// The actions. ActionUnknown stands for a missing or unregistered one.
const (
	ActionUnknown   DeliveryAction = "unknown"
	ActionFailed    DeliveryAction = "failed"
	ActionDelayed   DeliveryAction = "delayed"
	ActionDelivered DeliveryAction = "delivered"
	ActionRelayed   DeliveryAction = "relayed"
	ActionExpanded  DeliveryAction = "expanded"
)

func deliveryAction(s string) DeliveryAction {
	switch a := DeliveryAction(authLower(strings.Trim(stripCommentString(s), " \t"))); a {
	case ActionFailed, ActionDelayed, ActionDelivered, ActionRelayed, ActionExpanded:
		return a
	}
	return ActionUnknown
}

// DeliveryStatus is the content of a message/delivery-status part. The fields
// are what it holds; the methods read them.
type DeliveryStatus struct {
	// Message is the block about the message as a whole.
	Message ReportBlock
	// Recipients has one entry for each recipient reported on.
	Recipients []RecipientStatus
	// Defects is what was repaired or found wrong in reading.
	Defects []item.Defect
}

var deliveryMessageFields = []string{"original-envelope-id", "reporting-mta", "dsn-gateway", "received-from-mta", "arrival-date"}

var deliveryRecipientFields = []string{"original-recipient", "final-recipient", "action", "status", "remote-mta",
	"diagnostic-code", "last-attempt-date", "final-log-id", "will-retry-until"}

// ParseDeliveryStatus reads the body of a message/delivery-status or
// message/global-delivery-status part, transfer encoding removed, as
// ParseReportFields does.
func ParseDeliveryStatus(body []byte, opts ...Option) *DeliveryStatus {
	fields := ParseReportFields(body, opts...)
	c := checker{fields.Defects}
	d := &DeliveryStatus{}
	if len(fields.Blocks) > 0 {
		d.Message = fields.Blocks[0]
		c.block(d.Message, deliveryMessageFields, []string{"reporting-mta"})
		c.values(d.Message, map[string]func(string) bool{"reporting-mta": isTyped, "dsn-gateway": isTyped,
			"received-from-mta": isTyped, "arrival-date": isReportDate})
	}
	if len(fields.Blocks) < 2 {
		c.add(DefectReportMissingGroup, 0)
	}
	valid := map[string]func(string) bool{"original-recipient": isTyped, "final-recipient": isTyped,
		"action": isAction, "status": isStatus, "remote-mta": isTyped, "diagnostic-code": isTyped,
		"last-attempt-date": isReportDate, "will-retry-until": isReportDate}
	for i := 1; i < len(fields.Blocks); i++ {
		b := fields.Blocks[i]
		d.Recipients = append(d.Recipients, RecipientStatus{Fields: b})
		c.block(b, deliveryRecipientFields, []string{"final-recipient", "action", "status"})
		c.values(b, valid)
	}
	d.Defects = c.found
	return d
}

// ReportingMTA returns the server that made the report.
func (d *DeliveryStatus) ReportingMTA() (TypedValue, bool) { return d.Message.typed("Reporting-MTA") }

// DSNGateway returns the gateway that translated a foreign report.
func (d *DeliveryStatus) DSNGateway() (TypedValue, bool) { return d.Message.typed("DSN-Gateway") }

// ReceivedFromMTA returns the server the message was received from.
func (d *DeliveryStatus) ReceivedFromMTA() (TypedValue, bool) {
	return d.Message.typed("Received-From-MTA")
}

// OriginalEnvelopeID returns the sender's envelope identifier, or "".
func (d *DeliveryStatus) OriginalEnvelopeID() string { return d.Message.Get("Original-Envelope-Id") }

// ArrivalDate returns when the reporting server received the message.
func (d *DeliveryStatus) ArrivalDate() (item.Date, bool) { return d.Message.date("Arrival-Date") }

// RecipientStatus is what a delivery status says about one recipient.
type RecipientStatus struct{ Fields ReportBlock }

// FinalRecipient returns the address the server tried to deliver to.
func (r RecipientStatus) FinalRecipient() (TypedValue, bool) {
	return r.Fields.typed("Final-Recipient")
}

// OriginalRecipient returns the address the sender gave.
func (r RecipientStatus) OriginalRecipient() (TypedValue, bool) {
	return r.Fields.typed("Original-Recipient")
}

// Action returns what was done.
func (r RecipientStatus) Action() DeliveryAction { return deliveryAction(r.Fields.Get("Action")) }

// Status returns the enhanced status code.
func (r RecipientStatus) Status() (StatusCode, bool) { return ParseStatusCode(r.Fields.Get("Status")) }

// RemoteMTA returns the server that answered for the recipient.
func (r RecipientStatus) RemoteMTA() (TypedValue, bool) { return r.Fields.typed("Remote-MTA") }

// DiagnosticCode returns the remote server's own answer.
func (r RecipientStatus) DiagnosticCode() (TypedValue, bool) {
	return r.Fields.typed("Diagnostic-Code")
}

// LastAttemptDate returns when delivery was last tried.
func (r RecipientStatus) LastAttemptDate() (item.Date, bool) {
	return r.Fields.date("Last-Attempt-Date")
}

// WillRetryUntil returns when a delayed delivery will be given up.
func (r RecipientStatus) WillRetryUntil() (item.Date, bool) {
	return r.Fields.date("Will-Retry-Until")
}

// FinalLogID returns the server's log identifier, or "".
func (r RecipientStatus) FinalLogID() string { return r.Fields.Get("Final-Log-ID") }

// RecipientDraft describes the status of one recipient for a new report.
type RecipientDraft struct {
	// FinalRecipient is a mail address; required.
	FinalRecipient    string
	OriginalRecipient string
	// Action and Status are required.
	Action DeliveryAction
	Status StatusCode
	// RemoteMTA is a host name and Diagnostic an SMTP reply.
	RemoteMTA, Diagnostic string
}

// Recipient builds the fields in the order RFC 3464 lists them. It returns
// ErrInvalidHeader when a required value is missing or one holds a line break.
func (d RecipientDraft) Recipient() (RecipientStatus, error) {
	if d.FinalRecipient == "" || d.Action == "" || d.Action == ActionUnknown || d.Status == (StatusCode{}) {
		return RecipientStatus{}, ErrInvalidHeader
	}
	typed := func(kind, value string) string {
		if value == "" {
			return ""
		}
		return TypedValue{kind, value}.String()
	}
	address := func(a string) string {
		if a == "" {
			return ""
		}
		return AddressValue(a).String()
	}
	b, err := newBlock(
		"Original-Recipient", address(d.OriginalRecipient),
		"Final-Recipient", address(d.FinalRecipient),
		"Action", string(d.Action),
		"Status", d.Status.String(),
		"Remote-MTA", typed("dns", d.RemoteMTA),
		"Diagnostic-Code", typed("smtp", d.Diagnostic))
	return RecipientStatus{b}, err
}

// newBlock builds a block from name and value pairs, leaving out empty values.
func newBlock(pairs ...string) (ReportBlock, error) {
	var b ReportBlock
	for i := 0; i < len(pairs); i += 2 {
		if pairs[i+1] == "" {
			continue
		}
		if err := b.Add(pairs[i], pairs[i+1]); err != nil {
			return nil, err
		}
	}
	return b, nil
}

// Body returns the part's body as it is written: each block followed by an
// empty line.
func (d *DeliveryStatus) Body() []byte {
	blocks := []ReportBlock{d.Message}
	for _, r := range d.Recipients {
		blocks = append(blocks, r.Fields)
	}
	return appendBlocks(blocks)
}

func appendBlocks(blocks []ReportBlock) []byte {
	var out []byte
	for _, b := range blocks {
		out = append(b.Append(out), '\r', '\n')
	}
	return out
}

// RequiresGlobal reports that a field holds non-ASCII text, so that the part
// must be message/global-delivery-status (RFC 6533).
func (d *DeliveryStatus) RequiresGlobal() bool {
	return d.Message.nonASCII() || slices.ContainsFunc(d.Recipients, func(r RecipientStatus) bool {
		return r.Fields.nonASCII()
	})
}

// MediaType returns the media type the part is written with.
func (d *DeliveryStatus) MediaType() string {
	if d.RequiresGlobal() {
		return "message/global-delivery-status"
	}
	return "message/delivery-status"
}

func (d *DeliveryStatus) reportKind() ReportKind { return ReportDeliveryStatus }

// DispositionNotification is the content of a
// message/disposition-notification part (RFC 8098).
type DispositionNotification struct {
	// Fields is the notification's block.
	Fields ReportBlock
	// Extra holds blocks after the first, which should not be there.
	Extra   []ReportBlock
	Defects []item.Defect
}

// singleBlockReport reads a body that should hold one block.
func singleBlockReport(body []byte, opts []Option) (ReportBlock, []ReportBlock, checker) {
	fields := ParseReportFields(body, append(slices.Clip(opts), WithSingleBlock())...)
	c := checker{fields.Defects}
	var first ReportBlock
	var extra []ReportBlock
	if len(fields.Blocks) > 0 {
		first, extra = fields.Blocks[0], fields.Blocks[1:]
	}
	if len(extra) > 0 {
		c.add(DefectAmbiguousReportExtraBlocks, int(max(extraOffset(extra), 0)))
	} else {
		extra = nil
	}
	return first, extra, c
}

func extraOffset(extra []ReportBlock) int64 {
	for _, b := range extra {
		if len(b) > 0 {
			return b[0].Offset
		}
	}
	return 0
}

// ParseDispositionNotification reads the body of a disposition notification
// part, transfer encoding removed, as ParseReportFields does.
func ParseDispositionNotification(body []byte, opts ...Option) *DispositionNotification {
	first, extra, c := singleBlockReport(body, opts)
	c.block(first, []string{"reporting-ua", "mdn-gateway", "original-recipient", "final-recipient",
		"original-message-id", "disposition"}, []string{"final-recipient", "disposition"})
	c.values(first, map[string]func(string) bool{"mdn-gateway": isTyped, "original-recipient": isTyped,
		"final-recipient": isTyped, "disposition": isDispositionValue})
	return &DispositionNotification{Fields: first, Extra: extra, Defects: c.found}
}

// ReportingUA returns the mail program that made the notification, or "".
func (n *DispositionNotification) ReportingUA() string { return n.Fields.Get("Reporting-UA") }

// MDNGateway returns the gateway that translated a foreign notification.
func (n *DispositionNotification) MDNGateway() (TypedValue, bool) {
	return n.Fields.typed("MDN-Gateway")
}

// OriginalRecipient returns the address the sender gave.
func (n *DispositionNotification) OriginalRecipient() (TypedValue, bool) {
	return n.Fields.typed("Original-Recipient")
}

// FinalRecipient returns the address the message reached.
func (n *DispositionNotification) FinalRecipient() (TypedValue, bool) {
	return n.Fields.typed("Final-Recipient")
}

// OriginalMessageID returns the identifier of the message reported on,
// without angle brackets, or "".
func (n *DispositionNotification) OriginalMessageID() string {
	ids, _ := ParseMessageIDs([]byte(n.Fields.Get("Original-Message-ID")))
	if len(ids) == 0 {
		return ""
	}
	return ids[0]
}

// Disposition returns what happened to the message.
func (n *DispositionNotification) Disposition() (Disposition, bool) {
	return ParseDisposition(n.Fields.Get("Disposition"))
}

// Body returns the part's body as it is written.
func (n *DispositionNotification) Body() []byte {
	return appendBlocks(append([]ReportBlock{n.Fields}, n.Extra...))
}

// MediaType returns message/disposition-notification, or its global form
// (RFC 6533) when a field holds non-ASCII text.
func (n *DispositionNotification) MediaType() string {
	if n.Fields.nonASCII() {
		return "message/global-disposition-notification"
	}
	return "message/disposition-notification"
}

func (n *DispositionNotification) reportKind() ReportKind { return ReportDisposition }

// NotificationDraft describes a new disposition notification.
type NotificationDraft struct {
	// ReportingUA names the program, such as "host.example; Mailer 1.0".
	ReportingUA string
	// FinalRecipient is a mail address; required.
	FinalRecipient    string
	OriginalMessageID string
	// Disposition is required.
	Disposition Disposition
}

// Notification builds the fields in the order RFC 8098 lists them. It returns
// ErrInvalidHeader when a required value is missing or one holds a line break.
func (d NotificationDraft) Notification() (*DispositionNotification, error) {
	if d.FinalRecipient == "" || d.Disposition.Type == "" {
		return nil, ErrInvalidHeader
	}
	id := strings.Trim(d.OriginalMessageID, "<> \t")
	if id != "" {
		id = "<" + id + ">"
	}
	b, err := newBlock("Reporting-UA", d.ReportingUA,
		"Final-Recipient", AddressValue(d.FinalRecipient).String(),
		"Original-Message-ID", id,
		"Disposition", d.Disposition.String())
	if err != nil {
		return nil, err
	}
	return &DispositionNotification{Fields: b}, nil
}

// FeedbackReport is the content of a message/feedback-report part (RFC 5965,
// with the authentication failure fields of RFC 6591).
type FeedbackReport struct {
	Fields ReportBlock
	// Extra holds blocks after the first, which should not be there.
	Extra   []ReportBlock
	Defects []item.Defect
}

// ParseFeedbackReport reads the body of a feedback report part, transfer
// encoding removed, as ParseReportFields does.
func ParseFeedbackReport(body []byte, opts ...Option) *FeedbackReport {
	first, extra, c := singleBlockReport(body, opts)
	c.block(first, []string{"feedback-type", "user-agent", "version", "original-mail-from", "arrival-date",
		"reporting-mta", "source-ip", "incidents", "original-envelope-id"},
		[]string{"feedback-type", "user-agent", "version"})
	c.values(first, map[string]func(string) bool{"version": isCount, "incidents": isCount,
		"source-ip": isIPAddress, "arrival-date": isReportDate, "received-date": isReportDate,
		"reporting-mta": isTyped})
	return &FeedbackReport{Fields: first, Extra: extra, Defects: c.found}
}

// FeedbackType returns the type of feedback in lower case, such as "abuse",
// "fraud", "virus", "not-spam", "auth-failure" or "other", or "".
func (f *FeedbackReport) FeedbackType() string {
	return authLower(strings.Trim(stripCommentString(f.Fields.Get("Feedback-Type")), " \t"))
}

// UserAgent returns the program that made the report, or "".
func (f *FeedbackReport) UserAgent() string { return f.Fields.Get("User-Agent") }

// Version returns the format's version.
func (f *FeedbackReport) Version() (int, bool) { return reportCount(f.Fields.Get("Version")) }

// OriginalMailFrom returns the envelope sender of the message reported.
func (f *FeedbackReport) OriginalMailFrom() string { return f.Fields.Get("Original-Mail-From") }

// OriginalRcptTo returns its envelope recipients.
func (f *FeedbackReport) OriginalRcptTo() []string { return f.Fields.Values("Original-Rcpt-To") }

// RemovalRecipients returns the addresses to remove from a mailing list.
func (f *FeedbackReport) RemovalRecipients() []string {
	return f.Fields.Values("Removal-Recipient")
}

// ReportedDomains returns the domains complained of.
func (f *FeedbackReport) ReportedDomains() []string { return f.Fields.Values("Reported-Domain") }

// ReportedURIs returns the URIs complained of.
func (f *FeedbackReport) ReportedURIs() []string { return f.Fields.Values("Reported-URI") }

// AuthenticationResults returns the values of the Authentication-Results
// fields; see ParseAuthenticationResults.
func (f *FeedbackReport) AuthenticationResults() []string {
	return f.Fields.Values("Authentication-Results")
}

// ArrivalDate returns when the reporter received the message, from
// Arrival-Date or the older Received-Date.
func (f *FeedbackReport) ArrivalDate() (item.Date, bool) {
	if d, ok := f.Fields.date("Arrival-Date"); ok {
		return d, true
	}
	return f.Fields.date("Received-Date")
}

// ReportingMTA returns the reporting server.
func (f *FeedbackReport) ReportingMTA() (TypedValue, bool) { return f.Fields.typed("Reporting-MTA") }

// SourceIP returns "Source-IP" as written when it is an address, else "".
func (f *FeedbackReport) SourceIP() string {
	if s := f.Fields.Get("Source-IP"); isIPAddress(s) {
		return s
	}
	return ""
}

// Incidents returns how many times the message was seen.
func (f *FeedbackReport) Incidents() (int, bool) { return reportCount(f.Fields.Get("Incidents")) }

// AuthFailure returns the kind of authentication failure in lower case
// (RFC 6591), or "".
func (f *FeedbackReport) AuthFailure() string { return authLower(f.Fields.Get("Auth-Failure")) }

// DeliveryResult returns what happened to the message, in lower case, or "".
func (f *FeedbackReport) DeliveryResult() string { return authLower(f.Fields.Get("Delivery-Result")) }

// DKIMDomain returns the signing domain of a failed signature, or "".
func (f *FeedbackReport) DKIMDomain() string { return f.Fields.Get("DKIM-Domain") }

// DKIMSelector returns its selector, or "".
func (f *FeedbackReport) DKIMSelector() string { return f.Fields.Get("DKIM-Selector") }

// DKIMIdentity returns its identity, or "".
func (f *FeedbackReport) DKIMIdentity() string { return f.Fields.Get("DKIM-Identity") }

// Body returns the part's body as it is written.
func (f *FeedbackReport) Body() []byte {
	return appendBlocks(append([]ReportBlock{f.Fields}, f.Extra...))
}

// MediaType returns message/feedback-report.
func (f *FeedbackReport) MediaType() string { return "message/feedback-report" }

func (f *FeedbackReport) reportKind() ReportKind { return ReportFeedback }

// FeedbackDraft describes a new feedback report.
type FeedbackDraft struct {
	// FeedbackType and UserAgent are required.
	FeedbackType, UserAgent string
	// SourceIP is written when it is not empty, ArrivalDate when not zero.
	SourceIP    string
	ArrivalDate time.Time
}

// Report builds the fields, the three required ones first. It returns
// ErrInvalidHeader when a required value is missing, the address is none, or a
// value holds a line break.
func (d FeedbackDraft) Report() (*FeedbackReport, error) {
	if d.FeedbackType == "" || d.UserAgent == "" || d.SourceIP != "" && !isIPAddress(d.SourceIP) {
		return nil, ErrInvalidHeader
	}
	date := ""
	if !d.ArrivalDate.IsZero() {
		date = FormatDate(d.ArrivalDate)
	}
	b, err := newBlock("Feedback-Type", d.FeedbackType, "User-Agent", d.UserAgent, "Version", "1",
		"Source-IP", d.SourceIP, "Arrival-Date", date)
	if err != nil {
		return nil, err
	}
	return &FeedbackReport{Fields: b}, nil
}

// ReportContent is the machine-readable part of a report: a *DeliveryStatus,
// *DispositionNotification or *FeedbackReport.
type ReportContent interface {
	// Body returns the part's body.
	Body() []byte
	// MediaType returns the part's media type.
	MediaType() string
	reportKind() ReportKind
}

// ReportDraft describes a new multipart/report.
type ReportDraft struct {
	// Text explains the report to a person.
	Text string
	// Content is required.
	Content ReportContent
	// Original is the message reported on; nil to return nothing of it. It is
	// read when the report is written and not changed.
	Original *Message
	// HeadersOnly returns the header block of Original alone.
	HeadersOnly bool
	// Boundary is the multipart boundary; a random one when empty.
	Boundary string
}

// Entity builds the multipart/report. Put it in a message with NewMessage and
// set the address and subject fields on its Header.
func (d *ReportDraft) Entity() (*Entity, error) {
	if d.Content == nil {
		return nil, errors.New("eml: a report needs content")
	}
	text, err := textPart(d.Text, "plain")
	if err != nil {
		return nil, err
	}
	// The empty line that ends the last block is the line ending of the
	// boundary line that follows. Writing both would make an empty group to
	// readers that split the part at empty lines.
	body := bytes.TrimSuffix(d.Content.Body(), []byte("\r\n"))
	machine, err := NewPart(d.Content.MediaType(), item.Bytes(body))
	if err != nil {
		return nil, err
	}
	parts := []*Entity{text, machine}
	if d.Original != nil && d.Original.Root != nil {
		original, err := d.original()
		if err != nil {
			return nil, err
		}
		parts = append(parts, original)
	}
	e, err := NewMultipart("report", parts...)
	if err != nil {
		return nil, err
	}
	value, err := FormatParameters("multipart/report", Params{
		{Name: "report-type", Value: d.Content.reportKind().String()}, {Name: "boundary", Value: e.boundary}})
	if err != nil {
		return nil, err
	}
	if err := e.Header.Set("Content-Type", value); err != nil {
		return nil, err
	}
	if d.Boundary != "" {
		if err := e.SetBoundary(d.Boundary); err != nil {
			return nil, err
		}
	}
	return e, nil
}

func (d *ReportDraft) original() (*Entity, error) {
	root := d.Original.Root
	ascii := true
	for f := range root.Header.All() {
		ascii = ascii && !bytes.ContainsFunc(f.Raw(), func(r rune) bool { return r >= 0x80 })
	}
	if d.HeadersOnly {
		var b bytes.Buffer
		w := NewWriter(&b)
		for f := range root.Header.All() {
			if err := w.WriteField(f); err != nil {
				return nil, err
			}
			if b.Len() > 0 && b.Bytes()[b.Len()-1] != '\n' {
				b.WriteString("\r\n")
			}
		}
		t := "text/rfc822-headers"
		if !ascii {
			t = "message/global-headers"
		}
		return NewPart(t, item.Bytes(b.Bytes()))
	}
	t := "message/rfc822"
	if !ascii {
		t = "message/global"
	}
	// The message is carried as its bytes, so that it stays where it is.
	return NewPart(t, treeContent{e: root})
}
