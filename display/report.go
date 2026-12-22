package display

// ResourceKind says what a URL in a body is for.
type ResourceKind uint8

// The kinds.
const (
	KindImage ResourceKind = iota + 1
	KindBackground
	KindFont
	KindLink
	KindStylesheet
	KindMedia
)

// String returns the lower-case name of the kind.
func (k ResourceKind) String() string {
	switch k {
	case KindImage:
		return "image"
	case KindBackground:
		return "background"
	case KindFont:
		return "font"
	case KindLink:
		return "link"
	case KindStylesheet:
		return "stylesheet"
	case KindMedia:
		return "media"
	}
	return "other"
}

// Outcome is what became of a remote URL.
type Outcome uint8

// The outcomes. Removed means the element or rule that named the URL was
// dropped, whatever the policy would say.
const (
	Allowed Outcome = iota + 1
	Blocked
	Rewritten
	Removed
)

// String returns the lower-case name of the outcome.
func (o Outcome) String() string {
	switch o {
	case Allowed:
		return "allowed"
	case Blocked:
		return "blocked"
	case Rewritten:
		return "rewritten"
	case Removed:
		return "removed"
	}
	return "unknown"
}

// RemoteReference is one place where a body names something on the network.
type RemoteReference struct {
	URL     string
	Kind    ResourceKind
	Outcome Outcome
	// Where names the place, such as "img src" or "@import".
	Where string
}

// Request is what a policy decides.
type Request struct {
	// URL is the cleaned http or https URL.
	URL  string
	Kind ResourceKind
}

// Decision is a policy's answer. The zero value blocks.
type Decision struct {
	allow bool
	to    string
}

// The fixed decisions.
var (
	Allow = Decision{allow: true}
	Block = Decision{}
)

// Rewrite keeps the reference with another URL, such as one of a proxy. A URL
// that is not acceptable (see [WebURLsOnly] and
// [AllowSchemes]) blocks.
func Rewrite(url string) Decision { return Decision{allow: true, to: url} }

// Reference is what a resolver is asked for.
type Reference struct {
	// Value is the URL as cleaned; for a "cid:" reference it is the content ID
	// alone, percent-decoded.
	Value string
	// ContentID reports a "cid:" reference.
	ContentID bool
	Kind      ResourceKind
}

// ChangeKind says how the output differs from the input.
type ChangeKind uint8

// The changes.
const (
	ElementRemoved ChangeKind = iota + 1
	ElementUnwrapped
	AttributeRemoved
	URLRejected
	CSSRuleRemoved
	CSSDeclarationRemoved
	RemoteBlocked
	LimitReached
)

var changeNames = [...]string{"", "element-removed", "element-unwrapped", "attribute-removed", "url-rejected",
	"css-rule-removed", "css-declaration-removed", "remote-blocked", "limit-reached"}

// String returns the name of the change, such as "element-removed".
func (k ChangeKind) String() string {
	if int(k) < len(changeNames) {
		return changeNames[k]
	}
	return ""
}

// Change is one thing the sanitiser left out or altered.
type Change struct {
	Kind ChangeKind
	// Name is the element, attribute, property or limit concerned.
	Name string
}

// TrackingReason says why an image looks like an open tracker.
type TrackingReason uint8

// The reasons.
const (
	// TinySize: a width or height of at most one pixel.
	TinySize TrackingReason = iota + 1
	// HiddenImage: styled so that it is not seen.
	HiddenImage
	// KnownPattern: the URL has a path common to open tracking.
	KnownPattern
)

// String returns the name of the reason.
func (r TrackingReason) String() string {
	switch r {
	case TinySize:
		return "tiny-size"
	case HiddenImage:
		return "hidden"
	case KnownPattern:
		return "known-pattern"
	}
	return ""
}

// Tracker is a remote image that looks like an open tracker. It is information
// only: the policy decides it like any other image.
type Tracker struct {
	URL     string
	Reasons []TrackingReason
}

// Result is sanitised HTML and what was done to make it.
type Result struct {
	// HTML is a fragment: a style element followed by a div that clips the
	// message to its box.
	HTML string
	// References lists the remote URLs in document order.
	References []RemoteReference
	// Unresolved lists the "cid:" and relative references that nothing
	// resolved; they are not in the output.
	Unresolved []string
	// Changes lists what was left out or altered, at most the MaxReported
	// limit; ChangeCount counts all of it.
	Changes     []Change
	ChangeCount int
	// Tracking lists images that look like open trackers.
	Tracking []Tracker
	// Truncated reports that a limit left content out.
	Truncated bool
}
