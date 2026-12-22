package convert

import (
	"recursiveai.org/go/onemail/calendar"
	"recursiveai.org/go/onemail/mapi"
)

// Limits bound what a conversion will do. A zero field keeps the default; a
// negative one removes the limit. Each value is the largest accepted. What is
// over a limit is left out and reported with [CodeLimitExceeded].
type Limits struct {
	// MaxRecipients is the number of recipients of one message. Default 65,536.
	MaxRecipients int
	// MaxAttachments is the number of attachments of one message. Default
	// 65,536.
	MaxAttachments int
	// MaxTimeZoneRules, MaxInstanceDates and MaxExceptions bound the Outlook
	// time zone and recurrence structures, as [mapi.BlobLimits] does. Defaults
	// 1,024, 100,000 and 4,096.
	MaxTimeZoneRules int
	MaxInstanceDates int
	MaxExceptions    int
	// MaxRepeatedBytes bounds the text and attendees of a series that are
	// written again in its changed instances. Default 16 MiB.
	MaxRepeatedBytes int
}

// DefaultLimits returns the limits used when none are given.
func DefaultLimits() Limits {
	return Limits{
		MaxRecipients:    65_536,
		MaxAttachments:   65_536,
		MaxTimeZoneRules: 1_024,
		MaxInstanceDates: 100_000,
		MaxExceptions:    4_096,
		MaxRepeatedBytes: 16 << 20,
	}
}

// Option configures a conversion. Each says which it affects; the others ignore
// it.
type Option func(*config)

type config struct {
	limits       Limits
	productID    string
	noExtensions bool
}

// WithLimits sets the limits of a conversion.
func WithLimits(l Limits) Option { return func(c *config) { c.limits = l } }

// WithProductID sets the PRODID of iCalendar written by [ToICalendar]. The
// default is [calendar.ProductID].
func WithProductID(id string) Option { return func(c *config) { c.productID = id } }

// WithoutMicrosoftExtensions makes [ToICalendar] leave out the
// X-MICROSOFT-CDO properties that carry what RFC 5545 cannot say.
func WithoutMicrosoftExtensions() Option { return func(c *config) { c.noExtensions = true } }

func newConfig(opts []Option) *config {
	c := &config{}
	for _, o := range opts {
		o(c)
	}
	d := DefaultLimits()
	for _, f := range []struct {
		v        *int
		fallback int
	}{
		{&c.limits.MaxRecipients, d.MaxRecipients},
		{&c.limits.MaxAttachments, d.MaxAttachments},
		{&c.limits.MaxTimeZoneRules, d.MaxTimeZoneRules},
		{&c.limits.MaxInstanceDates, d.MaxInstanceDates},
		{&c.limits.MaxExceptions, d.MaxExceptions},
		{&c.limits.MaxRepeatedBytes, d.MaxRepeatedBytes},
	} {
		switch {
		case *f.v == 0:
			*f.v = f.fallback
		case *f.v < 0:
			*f.v = int(^uint(0) >> 1)
		}
	}
	if c.productID == "" {
		c.productID = calendar.ProductID
	}
	return c
}

func (c *config) blob(o *mapi.Object) []mapi.BlobOption {
	return []mapi.BlobOption{
		mapi.WithBlobLimits(mapi.BlobLimits{
			TimeZoneRules: c.limits.MaxTimeZoneRules,
			InstanceDates: c.limits.MaxInstanceDates,
			Exceptions:    c.limits.MaxExceptions,
		}),
		mapi.WithBlobEncoding(o.Encoding()),
	}
}
