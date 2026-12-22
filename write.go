package onemail

import (
	"context"
	"errors"
	"io"

	"recursiveai.org/go/onemail/compose"
	"recursiveai.org/go/onemail/convert"
	"recursiveai.org/go/onemail/display"
	"recursiveai.org/go/onemail/eml"
	"recursiveai.org/go/onemail/item"
	"recursiveai.org/go/onemail/smtp"
)

// Convert writes one item to w in another format, as [convert.To] does, and
// reports what that did not carry:
//
//   - [item.FormatEML], [item.FormatMbox], [item.FormatMaildir] and
//     [item.FormatEMLX]: the MIME message;
//   - [item.FormatMSG], [item.FormatOFT] and [item.FormatTNEF]: a message
//     file, template or TNEF stream of an Outlook item or a MIME message;
//   - [item.FormatICS], [item.FormatJCal] and [item.FormatXCal]: an
//     appointment or task;
//   - [item.FormatVCard], [item.FormatJCard] and [item.FormatXCard]: a
//     contact.
//
// An appointment or contact written to a mail format is its iCalendar or vCard
// file. A format that is not written, or one that cannot hold the item, gives
// a [*FormatError], and nothing is written. Stores are converted by
// [ConvertStore].
func Convert(w io.Writer, it item.Item, to item.Format) (item.LossReport, error) {
	content, report, err := convert.To(it, to)
	switch {
	case errors.Is(err, convert.ErrSource):
		return nil, &FormatError{Format: to}
	case err != nil:
		return report, err
	case content == nil:
		return report, &FormatError{Format: to}
	}
	_, err = w.Write(content)
	return report, err
}

// ConvertStore converts the store, message file or directory at source into a
// new destination in the form of the target, as [convert.Store] does: folders
// are kept where the target has them, nothing already there is overwritten,
// and what was skipped or not carried is in the report.
func ConvertStore(ctx context.Context, source, destination string, to item.Format, opts ...convert.Option) (convert.StoreReport, error) {
	return convert.Store(ctx, source, destination, to, opts...)
}

// Send submits a message through the server at address (host:port), as
// [smtp.SendMail] does: the connection is encrypted unless an option says
// otherwise, and the envelope comes from the message's fields, which Bcc does
// not leave with. It takes the client's options; options of the submission
// itself, such as a delivery status notification, are passed through
// [smtp.WithSendOptions].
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
	return compose.ReplyAll(original, opts...)
}

// Forward makes a forward of original, as [compose.Forward] does, with an
// attached Outlook item converted to MIME. It has no recipients.
func Forward(original item.Item, opts ...compose.Option) (*compose.Result, error) {
	return compose.Forward(original, opts...)
}

// Cards returns the calendar cards of an item, as [display.Cards] does, and also
// of an Outlook appointment, meeting message or task.
func Cards(it item.Item, opts ...display.CardOption) ([]display.Card, error) {
	return display.Cards(it, append([]display.CardOption{display.WithCardCalendar(convert.CalendarOf)}, opts...)...)
}
