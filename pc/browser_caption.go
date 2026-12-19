package main

import (
	"encoding/json"
	"maps"
	"regexp"
	"strings"
)

const browserPrefix = "::browser-complete{"

var browserDirective = regexp.MustCompile(`^::browser-complete\{\s*title\s*=\s*("(?:[^"\\\r\n]|\\.)*")\s*\}\s*$`)

func browserHeadline(text string) string {
	if !strings.HasPrefix(text, browserPrefix) {
		return ""
	}
	match := browserDirective.FindStringSubmatch(text)
	var title string
	if match == nil || json.Unmarshal([]byte(match[1]), &title) != nil {
		return ""
	}
	return strings.TrimSpace(title)
}

// Deltas have no phase. Defer a possible marker until the complete item
// supplies it. Ordinary prose and fenced examples continue streaming.
func pendingBrowserMarker(text string) bool {
	if strings.HasPrefix(browserPrefix, text) {
		return true
	}
	if !strings.HasPrefix(text, browserPrefix) {
		return false
	}
	return !strings.ContainsAny(text, "\r\n") || browserHeadline(text) != ""
}

// Called after normal label assignment, in chronological order. Keep the
// original turn cache intact for later snapshots and partially loaded pages.
func browserCaptions(rows []object) []object {
	out := rows[:0]
	for _, row := range rows {
		if row["streaming"] == true {
			text, _ := row["text"].(string)
			if row["browserComplete"] == true || (text != "" && pendingBrowserMarker(text)) {
				continue
			}
		}
		if row["browserComplete"] != true {
			out = append(out, row)
			continue
		}
		id, _ := row["id"].(string)
		turn, _ := row["sourceTurn"].(string)
		first := len(out)
		for first > 0 && turn != "" && id != "" {
			prev := out[first-1]
			if prev["sourceTurn"] != turn || prev["browserCall"] != true || prev["browserComplete"] == true {
				break
			}
			first--
		}
		if first == len(out) {
			out = append(out, row)
			continue
		}
		for j := first; j < len(out); j++ {
			tool := maps.Clone(out[j])
			tool["activityGroup"] = "browser:" + id
			tool["activityPast"] = row["text"]
			tool["browserComplete"] = true
			delete(tool, "activitySummary")
			out[j] = tool
		}
	}
	return out
}
