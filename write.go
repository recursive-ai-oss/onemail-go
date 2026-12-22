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
	"recursiveai.org/go/onemail/smtp"
)

// outlook returns the Outlook model of an item that has one.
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
// written. Stores are converted by [ConvertStore].
func Convert(w io.Writer, it item.Item, to item.Format) (item.LossReport, error) {
	m, isOutlook := mapi.Of(it)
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
		return append(report, convert.MessageFileLosses(findings)...), err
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

// ConvertStore converts the store, message file or directory at source into a
// new destination in the form of the target, as [convert.Store] does: folders
// are kept where the target has them, nothing already there is overwritten,
// and what was skipped or not carried is in the report.
func ConvertStore(ctx context.Context, source, destination string, to convert.Target, opts ...convert.Option) (convert.StoreReport, error) {
	return convert.Store(ctx, source, destination, to, opts...)
}

// Send submits a message through the server at address (host:port), as
// [smtp.SendMail] does: the connection is encrypted unless an option says
// otherwise, and the envelope comes from the message's fields, which Bcc does
// not leave with.
func Send(ctx context.Context, address string, m *eml.Message, opts ...smtp.Option) (*smtp.Result, error) {
	return smtp.SendMail(ctx, address, smtp.FromMessage(m), opts...)
}

// Reply makes a reply to the sender of original, as [compose.Reply] does. Use
// [ReplyAll] to answer everybody.
func Reply(original item.Item, opts ...compose.Option) (*compose.Result, error) {
	return compose.Reply(original, opts...)
}

// ReplyAll makes a reply to the sender and the other recipients of original, as
// [compose.ReplyAll] does.
func ReplyAll(original item.Item, opts ...compose.Option) (*compose.Result, error) {
	return compose.ReplyAll(original, append([]compose.Option{compose.WithExporter(export)}, opts...)...)
}

// Forward makes a forward of original, as [compose.Forward] does, with an
// attached Outlook item converted to MIME. It has no recipients.
func Forward(original item.Item, opts ...compose.Option) (*compose.Result, error) {
	return compose.Forward(original, opts...)
}
