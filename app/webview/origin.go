package webview

import (
	"net/url"
	"strconv"
	"strings"
)

// The two engines disagree about whether default ports are explicit.
func originPort(scheme, port string) string {
	if port == "" || port == "0" {
		switch scheme {
		case "https":
			return "443"
		case "http":
			return "80"
		}
	}
	return port
}

func httpURL(s string) *url.URL {
	u, err := url.Parse(s)
	if err != nil || u.User != nil || u.Hostname() == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return nil
	}
	if port := u.Port(); port != "" {
		if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
			return nil
		}
	}
	return u
}

func sameOrigin(doc *url.URL, scheme, host, port string) bool {
	return doc != nil && doc.Scheme == scheme && strings.EqualFold(doc.Hostname(), host) &&
		originPort(doc.Scheme, doc.Port()) == originPort(scheme, port)
}

func (o *Options) documentAllowed(s string) bool {
	if o.DocumentURL == "" {
		return true
	}
	want, got := httpURL(o.DocumentURL), httpURL(s)
	return got != nil && sameOrigin(want, got.Scheme, got.Hostname(), got.Port()) &&
		want.EscapedPath() == got.EscapedPath()
}
