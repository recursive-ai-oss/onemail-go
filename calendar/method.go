package calendar

import (
	"slices"

	cl "recursiveai.org/go/onemail/contentline"
)

// Method is an iTIP method (RFC 5546).
type Method string

// The methods.
const (
	Publish        Method = "PUBLISH"
	Request        Method = "REQUEST"
	Reply          Method = "REPLY"
	Add            Method = "ADD"
	Cancel         Method = "CANCEL"
	Refresh        Method = "REFRESH"
	Counter        Method = "COUNTER"
	DeclineCounter Method = "DECLINECOUNTER"
)

var methods = []Method{Publish, Request, Reply, Add, Cancel, Refresh, Counter, DeclineCounter}

// ParseMethod returns the method named, in any letter case, or "".
func ParseMethod(s string) Method {
	m := Method(cl.UpperASCII(s))
	if !slices.Contains(methods, m) {
		return ""
	}
	return m
}
