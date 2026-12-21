package webview

import (
	"strconv"

	"gonativeui/internal/ffi"
	"gonativeui/internal/objc"
)

func urlString(u objc.ID) string {
	return string(objc.AppendUTF8(nil, objc.Send(u, selAbsoluteString)))
}

// WebKit supplies a WKSecurityOrigin and the initiating WKFrameInfo. Never
// use a page's own description of where a permission request came from.
func (v *view) trustedFrame(origin, frame objc.ID) bool {
	if v.opt.DocumentURL == "" {
		return true
	}
	if origin == 0 || frame == 0 || !objc.SendBool(frame, objc.Sel("isMainFrame")) || !v.opt.documentAllowed(v.st.URL) {
		return false
	}
	scheme := string(objc.AppendUTF8(nil, objc.Send(origin, objc.Sel("protocol"))))
	host := string(objc.AppendUTF8(nil, objc.Send(origin, objc.Sel("host"))))
	port := int(objc.Send(origin, objc.Sel("port")))
	return sameOrigin(httpURL(v.opt.DocumentURL), scheme, host, strconv.Itoa(port))
}

// WebKit accepts only one source type per system picker. The handler
// chooses the kind of prompt, never grants access or returns page data.
func displaySource(c *ffi.CB) {
	v := viewOf(objc.ID(c.Int(0)), wk.delDef)
	if v == nil || v.opt.DocumentURL == "" || v.opt.Allow&PermDisplay == 0 {
		return
	}
	message := objc.ID(c.Int(3))
	frame := objc.Send(message, objc.Sel("frameInfo"))
	if !v.trustedFrame(objc.Send(frame, objc.Sel("securityOrigin")), frame) {
		return
	}
	body := objc.Send(message, objc.Sel("body"))
	if objc.SendBool1(body, selIsKindOfClass, uintptr(clsNSString)) {
		v.windowPicker = objc.SendBool1(body, selIsEqualString, uintptr(objc.Str("window")))
	}
}

func displayPermission(c *ffi.CB) {
	v := viewOf(objc.ID(c.Int(0)), wk.delDef)
	decision := uintptr(0) // WKDisplayCapturePermissionDecisionDeny
	if v != nil {
		if v.opt.DocumentURL != "" && v.opt.Allow&PermDisplay != 0 && v.trustedFrame(objc.ID(c.Int(3)), objc.ID(c.Int(4))) {
			decision = 1 // screen prompt
			if v.windowPicker {
				decision = 2 // window prompt
			}
		} else {
			v.post(PermissionDenied, PermDisplay, 0)
		}
		v.windowPicker = false
	}
	objc.CallBlock(c.Frame(), objc.ID(c.Int(6)), decision)
}
