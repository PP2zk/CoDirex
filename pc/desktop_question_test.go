package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"github.com/Microsoft/go-winio"
	"net"
	"os"
	"os/exec"
	"testing"
	"time"
)

func newQuestionPipe(t *testing.T) net.Listener {
	t.Helper()
	pipe := fmt.Sprintf("\\\\.\\pipe\\CoDirex-question-test-%d-%s", os.Getpid(), rand.Text())
	ln, err := winio.ListenPipe(pipe, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	return ln
}

func simulateQuestionPanel(ln net.Listener, submit func(editInput) error) <-chan error {
	done := make(chan error, 1)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			done <- err
			return
		}
		defer c.Close()
		c.SetDeadline(time.Now().Add(5 * time.Second))
		dec, enc := json.NewDecoder(c), json.NewEncoder(c)
		var input editInput
		var ack string
		if dec.Decode(&input) != nil || input.Prompt == nil || enc.Encode("ready") != nil || dec.Decode(&ack) != nil || ack != "commit" {
			done <- fmt.Errorf("invalid question handshake")
			return
		}
		err = submit(input)
		enc.Encode("sent")
		done <- err
	}()
	return done
}

func TestNativeQuestionConfirmation(t *testing.T) {
	for _, mode := range []string{"confirmed", "different", "silent"} {
		t.Run(mode, func(t *testing.T) {
			w, s, q := questionFixture()
			ln := newQuestionPipe(t)
			s.questionPipe = ln.Addr().String()
			w.event("item/tool/requestUserInput", object{"itemId": "call", "questions": []object{{"id": "q", "question": "Choice?"}, {"id": "b", "question": "More?"}}})
			q.ItemID = "rpc:42"
			q.Answers = map[string]string{"q": "option", "b": "text"}
			done := simulateQuestionPanel(ln, func(input editInput) error {
				if input.Prompt.ItemID != "call" || string(input.Prompt.RequestID) != "42" || len(input.Prompt.Keys) != 2 || input.Answers["b"] != "text" {
					return fmt.Errorf("wrong question")
				}
				if mode == "silent" {
					return nil
				}
				if mode == "different" {
					input.Answers["b"] = "desktop"
				}
				result := object{}
				for k, v := range input.Answers {
					result[k] = object{"answers": []string{v}}
				}
				line, _ := json.Marshal(object{"id": 42, "result": object{"answers": result}})
				return w.b.forwardDesktop(line)
			})
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			_, err := s.answer(ctx, q)
			if failure := <-done; failure != nil {
				t.Fatal(failure)
			}
			if (err == nil) != (mode == "confirmed") || w.desktop.Len() != 0 {
				t.Fatal(mode, err, w.desktop.String())
			}
			if mode == "silent" {
				if len(w.writes) != 0 || len(w.b.questions.pending(chatID, "turn")) != 1 {
					t.Fatal("unexpected fallback")
				}
			} else if len(w.writes) != 1 || len(w.b.questions.pending(chatID, "turn")) != 0 {
				t.Fatal(w.writes)
			}
		})
	}
}

func TestQuestionCallback(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node not installed")
	}
	script := `
const assert=require("node:assert/strict");
const location={origin:"app://-"},window={};window.top=window;
const state={location:{pathname:"/local/other"},navigation:{}};
const root={__reactContainer$test:{stateNode:{current:{memoizedProps:{router:{state}}}}}};
const document={getElementById:()=>root};
const questions=[{id:"pick",question:"Choose",options:[{label:"B"}]},{id:"free",question:"Text",options:[]}];
const item={turnId:"turn",callId:"call",requestId:0,questions};
const panel={conversationId:"chat",hostId:"local",pendingRequest:{type:"userInput",item}};
const owner={memoizedProps:panel},calls=[];
owner.child={return:owner,memoizedProps:{isImmediateResponse:true,questionAndOptions:questions,onSubmit:values=>calls.push(values)}};
root.__reactContainer$test.stateNode.current.child=owner;
const run=(` + desktopScript + `);
const data={ID:"chat",TurnID:"turn",Prompt:{ItemID:"call",RequestID:0,Keys:["pick","free"]},Answers:{pick:"B",free:"typed"},Commit:true};
(async()=>{
 assert.equal(await run(data),"missing");
 state.location.pathname="/local/chat";
 assert.equal(await run({...data,Commit:false}),"ready");
 for(const overrides of [{RequestID:"0"},{ItemID:"other"},{Keys:["free","pick"]}])
    await run({...data,Prompt:{...data.Prompt,...overrides}});
 for(const key of ["awaitingReplay","environmentInput","isOnboardingDynamicInput"]){
   panel.pendingRequest[key]=true;await run(data);delete panel.pendingRequest[key];
 }
 panel.pendingRequest.type="permissionRequest";await run(data);
 panel.pendingRequest.type="userInput";
 assert.equal(calls.length,0);
 assert.equal(await run(data),"sent");
 assert.deepEqual(calls,[[{selectedOptionId:"B",freeformText:""},{selectedOptionId:null,freeformText:"typed"}]]);
})().catch(e=>{console.error(e);process.exitCode=1});
`
	if out, err := exec.Command(node, "-e", script).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
}
