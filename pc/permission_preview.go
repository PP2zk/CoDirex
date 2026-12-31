package main

import (
	"context"
	"strings"
	"syscall"
	"time"
)

// Even an ephemeral thread emits thread/started. Keep the probe off the
// desktop transport and end its process without sending a turn.
var previewSlot = make(chan struct{}, 1)

func (s *service) previewMode(parent context.Context, project string, roots []string) string {
	desktop, ok := s.rpc.(*broker)
	if !ok || desktop.previewCommand == nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(parent, 6*time.Second)
	defer cancel()
	select {
	case previewSlot <- struct{}{}:
		defer func() { <-previewSlot }()
	case <-ctx.Done():
		return ""
	}
	cmd := desktop.previewCommand(ctx)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	in, err := cmd.StdinPipe()
	if err != nil {
		return ""
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		in.Close()
		return ""
	}
	if cmd.Start() != nil {
		return ""
	}
	probe := newBroker(in)
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		lines(out, func(line []byte) error { probe.consume(line); return nil })
		cancel()
	}()
	defer func() { in.Close(); <-drained; cmd.Wait() }()
	init := object{"clientInfo": object{"name": "codirex_preview", "version": "1"}, "capabilities": object{"experimentalApi": true}}
	if probe.call(ctx, "initialize", init, nil) != nil {
		return ""
	}
	var config struct {
		Config struct {
			Servers map[string]any `json:"mcp_servers"`
		}
	}
	if probe.call(ctx, "config/read", object{"cwd": roots[0]}, &config) != nil {
		return ""
	}
	overrides := object{}
	for key := range config.Config.Servers {
		if !strings.ContainsAny(key, ".[]\"'") {
			overrides["mcp_servers."+key+".enabled"] = false
		}
	}
	params := workspaceParams(project, roots)
	params["ephemeral"] = true
	params["config"] = overrides
	var started struct {
		accessMetadata
		Thread struct {
			Ephemeral bool
			ProjectID string
		}
	}
	if probe.call(ctx, "thread/start", params, &started) != nil || !started.Thread.Ephemeral || started.Thread.ProjectID != project {
		return ""
	}
	mode := desktop.accessMode(started.access())
	if mode == "" && started.ApprovalPolicy != nil {
		return "custom"
	}
	return mode
}
