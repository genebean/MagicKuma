package main

import (
	"bytes"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestValidateSuccessResponse(t *testing.T) {
	const receipt = `{"changed":false,"acceptedAt":"2026-11-25T12:00:00Z"}`
	const status = `{"declared":0,"stale":true,"lastPublication":"0001-01-01T00:00:00Z"}`
	for _, tc := range []struct {
		cmd, media, body string
		valid            bool
	}{
		{"publish", "text/html", "<html>Login required</html>", false},
		{"publish", "application/json", receipt, true},
		{"publish", "application/json", receipt + receipt, false},
		{"publish", "application/json", status, false},
		{"publish", "application/json", `{"acceptedAt":"2026-11-25T12:00:00Z"}`, false},
		{"publish", "application/json", strings.Repeat(" ", 4<<20+1), false},
		{"status", "application/json; charset=utf-8", status, true},
		{"status", "application/json", receipt, false},
		{"status", "application/json", "{}", false},
	} {
		var out bytes.Buffer
		resp := &http.Response{Header: http.Header{"Content-Type": {tc.media}}, Body: io.NopCloser(strings.NewReader(tc.body))}
		err := printResponse(tc.cmd, resp, &out)
		if (err == nil) != tc.valid || (!tc.valid && out.Len() != 0) || (tc.valid && out.String() != tc.body) {
			t.Errorf("%s %s valid=%t, got %v", tc.cmd, tc.media, tc.valid, err)
		}
	}
}
