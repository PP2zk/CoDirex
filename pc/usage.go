package main

import (
	"context"
	"crypto/sha256"
	"fmt"
	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"time"
)

// Never relay account identifiers, balance details or upstream errors.
type usageWindow struct {
	Used    *float64 `json:"usedPercent"`
	Minutes int64    `json:"windowDurationMins"`
	Reset   int64    `json:"resetsAt"`
}
type usageSnapshot struct {
	Primary, Secondary *usageWindow
	PlanType           string
}

func planLabel(plan string) string {
	switch plan {
	case "free":
		return "Free"
	case "go":
		return "Go"
	case "plus":
		return "Plus"
	case "prolite":
		return "Pro 100"
	case "pro":
		return "Pro 200"
	case "promax":
		return "Pro 500"
	case "team", "business":
		return "Business"
	case "enterprise":
		return "Enterprise"
	case "edu":
		return "Edu"
	}
	return ""
}

type resetCredit struct {
	ID, ResetType, Status string
	ExpiresAt             int64
}
type resetSummary struct {
	AvailableCount *int64
	Credits        []resetCredit
}

func (s *service) usage(ctx context.Context) object {
	page, _ := s.readUsage(ctx)
	return page
}

func (s *service) readUsage(ctx context.Context) (object, string) {
	var result struct {
		AccountID             string
		RateLimitResetCredits *resetSummary
		RateLimits            usageSnapshot
		RateLimitsByLimitID   map[string]usageSnapshot
	}
	if err := s.call(ctx, "account/rateLimits/read", object{"excludeResetCreditDetails": false}, &result); err != nil {
		return object{"unavailable": true}, ""
	}
	bucket, ok := result.RateLimitsByLimitID["codex"]
	if !ok {
		bucket = result.RateLimits
	}
	windows := object{}
	now := time.Now().Unix()
	for _, w := range []*usageWindow{bucket.Primary, bucket.Secondary} {
		if w == nil || w.Used == nil || *w.Used < 0 || *w.Used > 100 {
			continue
		}
		switch w.Minutes {
		case 300:
			windows["fiveHour"] = w
		case 10080:
			windows["weekly"] = w
		}
	}
	page := object{"windows": windows, "serverTime": now}
	plan := bucket.PlanType
	if plan == "" || plan == "unknown" {
		plan = result.RateLimits.PlanType
	}
	if label := planLabel(plan); label != "" {
		page["plan"] = label
	}
	summary := result.RateLimitResetCredits
	if summary == nil || summary.AvailableCount == nil || *summary.AvailableCount < 0 {
		return page, ""
	}
	count := *summary.AvailableCount
	page["bankedResets"] = count
	if count == 0 {
		return page, ""
	}
	// Bind confirmation to the same account and credit, even after a refresh.
	var next *resetCredit
	for _, c := range summary.Credits {
		if c.Status != "available" || c.ResetType != "codexRateLimits" || c.ID == "" || c.ExpiresAt <= now {
			continue
		}
		if next == nil || c.ExpiresAt < next.ExpiresAt {
			next = &c
		}
	}
	if next == nil {
		return page, ""
	}
	page["resetCredit"] = fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%q:%q:%d", result.AccountID, next.ID, next.ExpiresAt))))
	page["resetExpiresAt"] = next.ExpiresAt
	return page, next.ID
}

func (s *service) consumeReset(ctx context.Context, credit, key string) (int, object) {
	if !s.resetting.TryLock() {
		return fail(409, "Reset already in progress.")
	}
	defer s.resetting.Unlock()
	page, id := s.readUsage(ctx)
	if id == "" || page["resetCredit"] != credit {
		return 200, object{"outcome": "unavailable"}
	}
	var reply struct{ Outcome string }
	err := s.call(ctx, "account/rateLimitResetCredit/consume", object{"creditId": id, "idempotencyKey": key}, &reply)
	if err == nil {
		switch reply.Outcome {
		case "reset", "nothingToReset", "noCredit", "alreadyRedeemed":
			return 200, object{"outcome": reply.Outcome}
		}
	}
	return fail(502, "Reset result unknown.")
}

// Limit events may omit a window. Re-read the account snapshot on change,
// coalescing bursts, only for the lifetime of an open Usage screen.
func (a api) usageSocket(parent context.Context, c *websocket.Conn, b *broker, token string) {
	ctx := c.CloseRead(parent)
	changed := make(chan struct{}, 1)
	b.usageListeners.Store(changed, true)
	defer b.usageListeners.Delete(changed)
	beat := time.NewTicker(30 * time.Second)
	defer beat.Stop()
	var refresh <-chan time.Time = time.After(0)
	var last time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-beat.C:
			if !a.heartbeat(ctx, c, token) {
				return
			}
		case <-changed:
			if refresh == nil {
				refresh = time.After(max(300*time.Millisecond, time.Until(last.Add(5*time.Second))))
			}
		case <-refresh:
			refresh = nil
			if !a.allowed(token) {
				return
			}
			last = time.Now()
			read, cancel := context.WithTimeout(ctx, 12*time.Second)
			snapshot := a.usage(read)
			cancel()
			write, end := context.WithTimeout(ctx, 5*time.Second)
			err := wsjson.Write(write, c, snapshot)
			end()
			if err != nil {
				return
			}
		}
	}
}
