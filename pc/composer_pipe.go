package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"net"
	"time"

	"github.com/Microsoft/go-winio"
)

//go:embed composer.js
var composerJS string

type composerTask struct {
	Model                         string
	RequiredModels                []string
	Refresh, PermissionPreference bool
	Text, Provider, Cwd           string
}

func (s *service) refreshDefaults(id string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	s.composerRequest(ctx, id, composerTask{Refresh: true})
}

func (s *service) composerRequest(ctx context.Context, id string, task composerTask) string {
	c, err := winio.DialPipeContext(ctx, s.questionPipe)
	if err != nil {
		return ""
	}
	defer c.Close()
	if deadline, ok := ctx.Deadline(); ok {
		c.SetDeadline(deadline)
	}
	var result string
	if json.NewEncoder(c).Encode(editInput{ID: id, Composer: &task}) != nil || json.NewDecoder(c).Decode(&result) != nil {
		return ""
	}
	return result
}

func (d *desktopPipe) runComposerTask(c net.Conn, id string, task composerTask) {
	defer c.Close()
	wait := 45 * time.Second
	if task.Refresh || task.PermissionPreference {
		wait = 5 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()
	c.SetDeadline(time.Now().Add(wait))
	targets, err := d.windows(ctx)
	if err != nil {
		return
	}
	data, _ := json.Marshal([]any{id, task})
	for _, target := range targets {
		feature := "Chat titles"
		if task.PermissionPreference {
			feature = "Computer defaults"
		} else if task.Refresh {
			feature = "Composer refresh"
		}
		value := d.windowValue(ctx, target, composerJS, data, feature)
		if value == "\x00unavailable" || task.PermissionPreference && value == "" {
			continue
		}
		if !task.Refresh {
			// A timeout is ambiguous. Never repeat a paid generation in another window.
			json.NewEncoder(c).Encode(value)
			return
		}
	}
	if task.Refresh {
		json.NewEncoder(c).Encode("done")
	}
}
