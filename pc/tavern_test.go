package main

import (
	"crypto/sha256"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTavernScope(t *testing.T) {
	h := sha256.Sum256([]byte("paired"))
	b := tavernBridge{pair: &pairing{identity: identity{Devices: []device{{Digest: h[:]}}}}, serial: make(chan struct{}, 1)}
	const body = `{"id":"4adf007e-cae3-4cc9-9bf4-3aa255fcbfc6","action":"cards"}`
	for _, test := range []struct {
		path, token, query, origin string
		want                       int
	}{
		{"/threads", "paired", body, "", 404},
		{"/upload", "paired", body, "", 404},
		{"/tavern", "wrong", body, "", 401},
		{"/tavern", "paired", body, "https://example.com", 405},
		{"/tavern", "paired", strings.Replace(body, "cards", "action", 1), "", 400},
		{"/tavern", "paired", body, "", 503},
	} {
		r := httptest.NewRequest("POST", test.path, strings.NewReader(test.query))
		r.Header.Set("Authorization", "Bearer "+test.token)
		r.Header.Set("Origin", test.origin)
		w := httptest.NewRecorder()
		b.ServeHTTP(w, r)
		if w.Code != test.want {
			t.Errorf("%s got %d want %d", test.path, w.Code, test.want)
		}
	}
}
