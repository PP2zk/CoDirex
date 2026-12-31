package main

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/Microsoft/go-winio"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDesktopEditEligibility(t *testing.T) {
	allowed, denied := true, false
	for _, test := range []struct {
		status string
		direct *bool
		want   bool
	}{{"idle", &allowed, true}, {"idle", &denied, false}, {"active", &allowed, false}, {"notLoaded", nil, true}, {"", nil, false}} {
		th := thread{CanAcceptDirectInput: test.direct}
		th.Status.Type = test.status
		if th.acceptsEdit() != test.want {
			t.Fatal(test.status, test.direct)
		}
	}
}

func TestLateEditConfirmation(t *testing.T) {
	pipe := fmt.Sprintf("\\\\.\\pipe\\CoDirex-late-%d-%d", os.Getpid(), time.Now().UnixNano())
	ln, err := winio.ListenPipe(pipe, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	committed := make(chan struct{})
	release := make(chan struct{})
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		dec, enc := json.NewDecoder(c), json.NewEncoder(c)
		var input editInput
		if dec.Decode(&input) != nil {
			return
		}
		enc.Encode("ready")
		var op string
		if dec.Decode(&op) != nil || op != "commit" {
			return
		}
		close(committed)
		<-release
		enc.Encode("sent")
	}()
	receipt := &editReceipt{thread: "chat", done: make(chan struct{}), expired: make(chan struct{})}
	s := &service{}
	s.editResults.Store("id", receipt)
	q := request{ID: "chat", RequestID: "id", receipt: receipt}
	result := make(chan error, 1)
	go func() { result <- desktopEditor(pipe)(ctx, q, func() error { return nil }) }()
	select {
	case <-committed:
	case <-time.After(3 * time.Second):
		t.Fatal("no commit")
	}
	cancel()
	if err := <-result; err != uncertainEdit {
		t.Fatal(err)
	}
	close(release)
	check, stop := context.WithTimeout(context.Background(), 2*time.Second)
	defer stop()
	if s.editStatus(check, q)["confirmed"] != true {
		t.Fatal("late ACK lost")
	}
	q.ID = "other"
	if s.editStatus(check, q)["confirmed"] != false {
		t.Fatal("wrong chat confirmed")
	}
	q.ID = "chat"
	q.RequestID = "different"
	if s.editStatus(check, q)["confirmed"] != false {
		t.Fatal("wrong request confirmed")
	}
}

func TestDesktopEditHandshake(t *testing.T) {
	for _, test := range []string{"ok", "changed", "disconnected", "unavailable"} {
		t.Run(test, func(t *testing.T) {
			pipe := fmt.Sprintf("\\\\.\\pipe\\CoDirex-test-%d-%d", os.Getpid(), time.Now().UnixNano())
			ln, err := winio.ListenPipe(pipe, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer ln.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			committed := make(chan bool, 1)
			go func() {
				c, err := ln.Accept()
				if err != nil {
					return
				}
				defer c.Close()
				dec, enc := json.NewDecoder(c), json.NewEncoder(c)
				var q editInput
				if dec.Decode(&q) != nil || q.Text != "unchanged" {
					return
				}
				if test == "unavailable" {
					committed <- false
					return
				}
				enc.Encode("ready")
				var ack string
				committed <- dec.Decode(&ack) == nil && ack == "commit"
				if test == "ok" {
					enc.Encode("sent")
				}
			}()
			err = desktopEditor(pipe)(ctx, request{Text: "unchanged"}, func() error {
				if test == "changed" {
					return changed
				}
				return nil
			})
			if err != map[string]error{"changed": changed, "disconnected": uncertainEdit, "unavailable": noEditor}[test] {
				t.Fatal(err)
			}
			select {
			case sent := <-committed:
				if sent != (test == "ok" || test == "disconnected") {
					t.Fatal("unexpected commit", sent)
				}
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
		})
	}
}

// Optional, signed-out Windows application smoke check. No real edit or account.
func TestDesktopPipe(t *testing.T) {
	if os.Getenv("CODIREX_TEST_PIPE") != "1" {
		t.Skip("set CODIREX_TEST_PIPE=1 for disposable profile")
	}
	dir := t.TempDir()
	cmd := exec.Command(desktopAlias(), "--user-data-dir="+dir)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "CODEX_HOME="+filepath.Join(dir, "codex"), "CODEX_ELECTRON_USER_DATA_PATH="+dir)
	d, err := startPipedDesktop(cmd)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { cmd.Process.Kill(); cmd.Wait(); d.writer.Close(); d.reader.Close(); time.Sleep(time.Second) }()
	ctx, cancel := context.WithTimeout(context.Background(), 14*time.Second)
	defer cancel()
	var sid string
	for sid == "" {
		time.Sleep(350 * time.Millisecond)
		var pages struct {
			TargetInfos []struct{ Type, URL, TargetID string }
		}
		if err = d.call(ctx, "", "Target.getTargets", object{}, &pages); err != nil {
			t.Fatal(err)
		}
		for _, p := range pages.TargetInfos {
			if p.Type != "page" || !desktopPage(p.URL) {
				continue
			}
			var attached struct{ SessionID string }
			if err = d.call(ctx, "", "Target.attachToTarget", object{"targetId": p.TargetID, "flatten": true}, &attached); err != nil {
				t.Fatal(err)
			}
			sid = attached.SessionID
			break
		}
	}
	time.Sleep(1800 * time.Millisecond)
	if got := d.evaluate(ctx, sid, editInput{ID: "fixture"}, false, false); got != "missing" {
		t.Fatal("unexpected probe", got)
	}
	expr := `(async()=>{
 const turn={turnId:"t",status:"completed"}, calls=[];
 const props={conversationId:"chat",turnId:"t",hostId:"local",isMostRecentTurn:true,mcpTurn:turn,onEditUserMessage:async text=>calls.push(text)};
 const root={__reactContainer$test:{stateNode:{current:{child:{memoizedProps:props}}}}};
 const document={getElementById:()=>root};
 const run=(` + desktopScript + `);
 const data={ID:"chat",TurnID:"t",HeadID:"t",Text:"hello"};
 const tree=root.__reactContainer$test.stateNode;
 const original=tree.current;
 tree.current={memoizedProps:{hostId:"local",conversationId:"chat"},child:{memoizedProps:{...props,conversationId:"other"}}};
 if(await run(data)!=="missing"||calls.length)return false;
 const state={location:{pathname:"/local/other"},navigation:{}};
 tree.current={memoizedProps:{router:{state}},child:original};
 if(await run({...data,Commit:true})!=="missing"||calls.length)return false;
 state.navigation.location={pathname:"/local/chat"};
 if(await run(data)!=="loading")return false;
 state.location=state.navigation.location;
 state.navigation={};
 if(await run(data)!=="ready")return false;
 state.navigation.location={pathname:"/local/other"};
 if(await run({...data,Commit:true})!=="missing"||calls.length)return false;
 state.navigation={};
 tree.current.child=null;
 if(await run(data)!=="loading")return false;
 tree.current=original;
 if(await run(data)!=="ready"||calls.length)return false;
 for (const k of ["ID","TurnID","HeadID"])await run({...data,[k]:"other",Commit:true});
 if(calls.length)return false;
 if(await run({...data,Commit:true})!=="sent"||calls.length!==1||calls[0]!=="hello")return false;
 // Start with the head only, page in an older row, then mount it via scrollToKey.
 const row={conversationId:"chat",hostId:"local",turnId:"old",turnKey:"row"};
 const latest={...row,turnId:"t",isMostRecentTurn:true};
 const entries=[latest];
 let pages=0,scrolls=0;
 const timeline={memoizedProps:{entries,listRef:{current:{scrollToKey(key){
  scrolls++;
  if(key==="row")timeline.child={memoizedProps:{...props,turnId:"old",mcpTurn:{turnId:"old"},isMostRecentTurn:false}};
 }}}},return:{memoizedProps:{onUserScrollToTop(){pages++;entries.unshift(row)}}}};
 root.__reactContainer$test.stateNode.current=timeline;
 const old={...data,TurnID:"old",Prepare:true};
 await run({...old,ID:"different"});
 await run({...old,HeadID:"different"});
 await run({...old,Commit:true});
 if(pages||scrolls||calls.length!==1)return false;
 if(await run(old)!=="paged"||await run(old)!=="revealed"||await run(old)!=="ready")return false;
 if(pages!==1||scrolls!==1||calls.length!==1)return false;
 latest.turnId="changed";
 if(await run({...old,Commit:true})!=="stale"||calls.length!==1)return false;
 latest.turnId="t";
 return await run({...old,Commit:true})==="sent"&&calls.length===2;
 })()`
	var result struct{ Result struct{ Value bool } }
	if err = d.call(ctx, sid, "Runtime.evaluate", object{"expression": expr, "awaitPromise": true, "returnByValue": true}, &result); err != nil || !result.Result.Value {
		t.Fatal("callback fixture", err)
	}
}

type discoveryFixture struct {
	d                      *desktopPipe
	scans, opens, prepared int
	tray                   bool
	ignoreLink             bool
	loading                bool
	ambiguous              bool
}

func (f *discoveryFixture) Close() error { return nil }
func (f *discoveryFixture) Write(b []byte) (int, error) {
	var q struct {
		ID                int
		Method, SessionID string
		Params            struct{ TargetID, Expression string }
	}
	if err := json.Unmarshal(b[:len(b)-1], &q); err != nil {
		return 0, err
	}
	result := object{}
	switch q.Method {
	case "Target.getTargets":
		f.scans++
		pages := []object{}
		if !f.tray {
			pages = append(pages, object{"type": "page", "targetId": "first", "url": "app://-/index.html"})
		}
		if !f.ignoreLink && f.scans >= 3 {
			pages = append(pages, object{"type": "page", "targetId": "new", "url": "app://-/index.html?restoreLastRoute=1"})
		}
		result["targetInfos"] = pages
	case "Target.attachToTarget":
		result["sessionId"] = q.Params.TargetID
	case "Runtime.evaluate":
		state := "missing"
		if f.ambiguous {
			state = "ambiguous"
		} else if q.SessionID == "new" && f.loading {
			state = "loading"
		} else if q.SessionID == "new" {
			state = "older"
			if f.prepared > 0 {
				state = "ready"
			} else if strings.Contains(q.Params.Expression, "\"Prepare\":true") {
				f.prepared++
				state = "paged"
			}
		}
		result["result"] = object{"value": state}
	}
	raw, _ := json.Marshal(result)
	f.d.deliver(browserReply{ID: q.ID, Result: raw})
	return len(b), nil
}
func TestEditorFailuresReturnOnFirstScan(t *testing.T) {
	for _, ambiguous := range []bool{true, false} {
		f := &discoveryFixture{ambiguous: ambiguous}
		f.d = &desktopPipe{writer: f, closed: make(chan struct{})}
		_, state := f.d.findEditor(context.Background(), editInput{ID: "chat"}, func(string) error { f.opens++; return noEditor }, time.Second, time.Millisecond)
		if f.scans != 1 || (ambiguous && (state != "ambiguous" || f.opens != 0)) || (!ambiguous && (state != "open" || f.opens != 1)) {
			t.Fatal(state, f.scans, f.opens)
		}
	}
}

func TestIgnoredEditorLink(t *testing.T) {
	f := &discoveryFixture{ignoreLink: true}
	f.d = &desktopPipe{writer: f, closed: make(chan struct{})}
	start := time.Now()
	_, state := f.d.findEditor(context.Background(), editInput{ID: "chat"}, func(string) error { f.opens++; return nil }, editDiscoveryTimeout, 100*time.Millisecond)
	if elapsed := time.Since(start); state != "open" || f.opens != 1 || elapsed < 4*time.Second || elapsed > 5*time.Second {
		t.Fatal(state, f.opens, elapsed)
	}
}

func TestEditorDiscoveryIncludesNavigation(t *testing.T) {
	f := &discoveryFixture{loading: true}
	f.d = &desktopPipe{writer: f, closed: make(chan struct{})}
	start := time.Now()
	_, state := f.d.findEditor(context.Background(), editInput{ID: "chat"}, func(string) error { f.opens++; return nil }, editDiscoveryTimeout, 400*time.Millisecond)
	if elapsed := time.Since(start); state != "history" || f.opens != 1 || elapsed < 7*time.Second || elapsed > 8*time.Second {
		t.Fatal(state, f.opens, elapsed)
	}
}

func TestDiscoverEditor(t *testing.T) {
	for _, tray := range []bool{true, false} {
		f := &discoveryFixture{tray: tray}
		f.d = &desktopPipe{writer: f, closed: make(chan struct{})}
		sid, state := f.d.findEditor(context.Background(), editInput{ID: "chat"}, func(id string) error { f.opens++; return nil }, time.Second, time.Millisecond)
		if sid != "new" || state != "ready" || f.opens != 1 || f.prepared != 1 {
			t.Fatal(tray, sid, state, f.opens, f.prepared)
		}
	}
}

func TestEditRediscovery(t *testing.T) {
	for _, tc := range []struct {
		ack, next string
		want      error
		checks    int
	}{
		{"loading", "sent", nil, 2}, {"loading", "loading", editorLoading, 2}, {"loading", "changed", changed, 2},
		{"stale", "", changed, 1}, {"missing", "", noEditor, 1}, {"invokeError", "", uncertainEdit, 1},
		{"evaluateError", "", uncertainEdit, 1}, {"disconnected", "", uncertainEdit, 1}, {"privatePayload", "", uncertainEdit, 1},
	} {
		t.Run(tc.ack+tc.next, func(t *testing.T) {
			pipe := fmt.Sprintf("\\\\.\\pipe\\CoDirex-test-%d-%d", os.Getpid(), time.Now().UnixNano())
			ln, err := winio.ListenPipe(pipe, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer ln.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			calls := make(chan int, 1)
			go func() {
				count := 0
				defer func() { calls <- count }()
				for i, ack := range []string{tc.ack, tc.next} {
					if ack == "" {
						return
					}
					c, err := ln.Accept()
					if err != nil {
						return
					}
					defer c.Close()
					enc, dec := json.NewEncoder(c), json.NewDecoder(c)
					var input editInput
					if dec.Decode(&input) != nil || input.Rediscover != (i == 1) {
						return
					}
					enc.Encode("ready")
					var commit string
					if dec.Decode(&commit) != nil || commit != "commit" {
						return
					}
					count++
					if ack != "disconnected" {
						enc.Encode(ack)
					}
				}
			}()
			trace := &editTrace{start: time.Now()}
			q := request{trace: trace, receipt: &editReceipt{trace: trace, done: make(chan struct{})}}
			checks := 0
			err = desktopEditor(pipe)(ctx, q, func() error {
				checks++
				if checks == 2 && tc.next == "changed" {
					return changed
				}
				return nil
			})
			if err != tc.want || checks != tc.checks {
				t.Fatalf("got %v, checked %d times", err, checks)
			}
			want := tc.checks
			if tc.next == "changed" {
				want--
			}
			if n := <-calls; n != want {
				t.Fatalf("commit count %d", n)
			}
			if strings.Contains(trace.stages.String(), "privatePayload") {
				t.Fatal("logged raw result")
			}
		})
	}
}

func TestEditResumeScope(t *testing.T) {
	var r desktopResidency
	r.track("thread/resume", json.RawMessage("1"), fixtureThread)
	r.track("thread/resume", json.RawMessage("2"), fixtureThread)
	r.track("thread/unsubscribe", json.RawMessage("3"), queueThread)
	if !r.resuming(fixtureThread) || r.resuming(queueThread) {
		t.Fatal("wrong scope")
	}
	r.reply([]byte("{\"id\":1,\"error\":{}}"))
	if !r.resuming(fixtureThread) {
		t.Fatal("still resuming")
	}
	r.reply([]byte("{\"id\":2,\"result\":{}}"))
	if r.resuming(fixtureThread) {
		t.Fatal("already finished")
	}
}
