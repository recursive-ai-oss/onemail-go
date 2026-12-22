package onemail

import (
	"context"
	"io"

	"recursiveai.org/go/onemail/compose"
	"recursiveai.org/go/onemail/convert"
	"recursiveai.org/go/onemail/eml"
	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/mapi"
	"recursiveai.org/go/onemail/msg"
	"recursiveai.org/go/onemail/pst"
	"recursiveai.org/go/onemail/smtp"
)

// outlook returns the Outlook model of an item that has one.
func outlook(it item.Item) (*mapi.Message, bool) {
	switch m := it.(type) {
	case *mapi.Message:
		return m, true
	case *pst.Message:
		return m.Message, true
	}
	return nil, false
}

// Convert writes one item to w in another format and reports what that did not
// carry:
//
//   - [item.FormatEML]: a MIME message as it is, or an Outlook item converted;
//   - [item.FormatMSG] and [item.FormatOFT]: a message file or template, from
//     an Outlook item or a MIME message;
//   - [item.FormatICS]: the iCalendar form of an Outlook appointment, meeting
//     message or task.
//
// Any other format or kind of item gives a [*FormatError], and nothing is
// written. Stores are not written by this call.
func Convert(w io.Writer, it item.Item, to item.Format) (item.LossReport, error) {
	m, isOutlook := outlook(it)
	mime, isMIME := it.(*eml.Message)
	switch {
	case to == item.FormatEML && isMIME:
		_, err := mime.WriteTo(w)
		return nil, err
	case to == item.FormatEML && isOutlook:
		out, report, err := convert.ToMIME(m)
		if err != nil {
			return nil, err
		}
		_, err = out.WriteTo(w)
		return report, err
	case (to == item.FormatMSG || to == item.FormatOFT) && (isOutlook || isMIME):
		var report item.LossReport
		if isMIME {
			var err error
			if m, report, err = convert.FromMIME(mime); err != nil {
				return nil, err
			}
		}
		var opts []msg.WriteOption
		if to == item.FormatOFT {
			opts = append(opts, msg.AsTemplate())
		}
		findings, err := msg.Write(w, m, opts...)
		return append(report, losses(findings)...), err
	case to == item.FormatICS && isOutlook:
		cal, report, err := convert.ToICalendar(m)
		if err != nil {
			return nil, err
		}
		if len(cal.Items()) == 0 {
			return report, &FormatError{to}
		}
		_, err = cal.WriteTo(w)
		return report, err
	}
	return nil, &FormatError{to}
}

// losses puts what writing a message file changed into a loss report.
func losses(findings []msg.Finding) item.LossReport {
	var out item.LossReport
	for _, f := range findings {
		kind := item.LossDropped
		switch f.Code {
		// Nothing of content: an empty string says no more than a missing one.
		case msg.FindingPropertyAdjusted, msg.FindingStringConverted, msg.FindingEmptyStringDropped:
			kind = item.LossInternal
		case msg.FindingDuplicateProperty, msg.FindingStringNotRepresentable, msg.FindingUnsupportedCodePage,
			msg.FindingFixedValueResized, msg.FindingOddStringLength:
			kind = item.LossApproximated
		}
		out = append(out, item.Loss{Family: item.FamilyMAPI, Name: f.Property, Kind: kind, Code: f.Code,
			Reason: f.String(), Path: f.Location})
	}
	return out
}

// Send submits a message through the server at address (host:port), as
// [smtp.SendMail] does: the connection is encrypted unless an option says
// otherwise, and the envelope comes from the message's fields, which Bcc does
// not leave with.
func Send(ctx context.Context, address string, m *eml.Message, opts ...smtp.Option) (*smtp.Result, error) {
	return smtp.SendMail(ctx, address, smtp.FromMessage(m), opts...)
}

// export is how an Outlook item attached to a new message is converted.
func export(it item.Item) (*eml.Message, item.LossReport, error) {
	if m, ok := outlook(it); ok {
		return convert.ToMIME(m)
	}
	return nil, nil, nil
}

// Reply makes a reply to the sender of original, as [compose.Reply] does. Use
// [compose.ReplyAll] to answer everybody.
func Reply(original item.Item, opts ...compose.Option) (*compose.Result, error) {
	return compose.Reply(original, append([]compose.Option{compose.WithExporter(export)}, opts...)...)
}

// Forward makes a forward of original, as [compose.Forward] does, with an
// attached Outlook item converted to MIME. It has no recipients.
func Forward(original item.Item, opts ...compose.Option) (*compose.Result, error) {
	return compose.Forward(original, append([]compose.Option{compose.WithExporter(export)}, opts...)...)
}
