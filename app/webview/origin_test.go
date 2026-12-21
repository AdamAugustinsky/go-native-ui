package webview

import "testing"

func TestDocumentBoundary(t *testing.T) {
	o := Options{DocumentURL: "https://team.example/app.html"}
	for u, want := range map[string]bool{
		"https://TEAM.example:443/app.html?theme=dark#tab": true,
		"http://team.example/app.html":                     false,
		"https://team.example:8443/app.html":               false,
		"https://team.example:0/app.html":                  false,
		"https://team.example.evil/app.html":               false,
		"https://team.example/another.html":                false,
		"https://user@team.example/app.html":               false,
		"data:text/html,test":                              false,
	} {
		if o.documentAllowed(u) != want {
			t.Errorf("documentAllowed(%q) should be %t", u, want)
		}
	}
}
