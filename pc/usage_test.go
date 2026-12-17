package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

type resetFixture struct {
	rpc
	data, outcome string
	calls         int
	t             *testing.T
}

const resetKey = "7082d308-7c36-48e4-88b6-000000000000"

func (f *resetFixture) call(_ context.Context, method string, p object, out any) error {
	switch method {
	case "account/rateLimits/read":
		if p["excludeResetCreditDetails"] != false {
			f.t.Fatal(p)
		}
		return json.Unmarshal([]byte(f.data), out)
	case "account/rateLimitResetCredit/consume":
		f.calls++
		if p["creditId"] != "specific credit" || p["idempotencyKey"] != resetKey {
			f.t.Fatal(p)
		}
		return json.Unmarshal([]byte(`{"outcome":"`+f.outcome+`"}`), out)
	}
	f.t.Fatal(method)
	return nil
}

func TestUsagePlan(t *testing.T) {
	for raw, want := range map[string]string{"free": "Free", "go": "Go", "plus": "Plus", "prolite": "Pro 100", "pro": "Pro 200", "promax": "Pro 500", "unknown": "", "other": ""} {
		f := &resetFixture{t: t, data: `{"accountId":"private","rateLimits":{"planType":"` + raw + `"}}`}
		page := (&service{rpc: f}).usage(context.Background())
		got, _ := page["plan"].(string)
		if got != want || page["accountId"] != nil {
			t.Fatal(raw, page)
		}
	}
	for raw, want := range map[string]string{"prolite": "Pro 100", "unknown": "Plus", "": "Plus"} {
		f := &resetFixture{t: t, data: `{"rateLimits":{"planType":"plus"},"rateLimitsByLimitId":{"codex":{"planType":"` + raw + `"}}}`}
		if page := (&service{rpc: f}).usage(context.Background()); page["plan"] != want {
			t.Fatal(raw, page)
		}
	}
}

func TestBankedReset(t *testing.T) {
	f := &resetFixture{t: t}
	hash := sha256.Sum256([]byte("phone"))
	a := api{&service{rpc: f}, &pairing{identity: identity{Devices: []device{{Digest: hash[:]}}}}}
	read := func(data string) object { f.data = data; return a.usage(context.Background()) }
	source := `{"accountId":"private","rateLimitResetCredits":{"availableCount":7,"credits":[
 {"id":"permanent","resetType":"codexRateLimits","status":"available","expiresAt":null},
 {"id":"later","resetType":"codexRateLimits","status":"available","expiresAt":4200000000},
 {"id":"specific credit","resetType":"codexRateLimits","status":"available","expiresAt":4100000000}]}}`
	page := read(source)
	encoded, _ := json.Marshal(page)
	if page["bankedResets"] != int64(7) || page["resetExpiresAt"] != int64(4100000000) || strings.Contains(string(encoded), "private") || strings.Contains(string(encoded), "specific credit") {
		t.Fatal(page)
	}
	send := func(confirmed bool) (int, object) {
		body, _ := json.Marshal(object{"confirmed": confirmed, "credit": page["resetCredit"], "requestId": resetKey})
		r := httptest.NewRequest("POST", "/usage/reset", strings.NewReader(string(body)))
		r.Header.Set("Authorization", "Bearer phone")
		return a.route(r)
	}
	if code, _ := send(false); code != 400 {
		t.Fatal(code)
	}
	for _, row := range []string{"null", "[]", `[{"id":"a","resetType":"codexRateLimits","status":"available"}]`, `[{"id":"a","resetType":"codexRateLimits","status":"available","expiresAt":1}]`, `[{"id":"a","resetType":"codexRateLimits","status":"redeeming","expiresAt":4100000000}]`, `[{"id":"a","resetType":"unknown","status":"available","expiresAt":4100000000}]`} {
		got := read(`{"rateLimitResetCredits":{"availableCount":2,"credits":` + row + `}}`)
		if got["bankedResets"] != int64(2) || got["resetCredit"] != nil {
			t.Fatal(got)
		}
		if _, result := send(true); result["outcome"] != "unavailable" {
			t.Fatal(result)
		}
	}
	for _, data := range []string{strings.Replace(source, "private", "changed", 1), strings.Replace(source, "specific credit", "other", 1), strings.Replace(source, ":7", ":0", 1)} {
		f.data = data
		if _, result := send(true); result["outcome"] != "unavailable" {
			t.Fatal(result)
		}
	}
	if f.calls != 0 {
		t.Fatal(f.calls)
	}
	f.data = source
	for i, outcome := range []string{"reset", "alreadyRedeemed", "nothingToReset", "noCredit", "unexpected"} {
		f.outcome = outcome
		code, result := send(true)
		if f.calls != i+1 || (outcome == "unexpected" && code != 502) || (outcome != "unexpected" && result["outcome"] != outcome) {
			t.Fatal(code, result)
		}
	}
}
