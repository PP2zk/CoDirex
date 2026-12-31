const test = require("node:test");
const assert = require("node:assert/strict");
const vm = require("node:vm");
const fs = require("node:fs");
const path = require("node:path");

test("a retained row cannot submit during navigation or claim a failed invocation was safe to retry", async () => {
    const state = {location:{pathname:"/local/chat"}, navigation:{location:{pathname:"/local/chat"}}};
    let calls = 0;
    const row = {conversationId:"chat", hostId:"local", turnId:"t", isMostRecentTurn:true,
        mcpTurn:{turnId:"t",status:"completed"}, onEditUserMessage:async () => { calls++; throw Error("private"); }};
    const current = {memoizedProps:{router:{state}}, child:{memoizedProps:row}};
    const root = {__reactContainer$test:{stateNode:{current}}};
    const window = {};
    window.top = window;
    const source = fs.readFileSync(path.join(__dirname,"desktop_edit.js"),"utf8");
    const submit = vm.runInNewContext("("+source+")",{location:{origin:"app://-"},window,document:{getElementById:()=>root}});
    const input = {ID:"chat",TurnID:"t",HeadID:"t",Text:"edit",Commit:true};
    assert.equal(await submit(input),"loading");
    state.navigation = {};
    assert.equal(await submit({...input,Commit:false}),"ready");
    assert.equal(calls,0);
    assert.equal(await submit(input),"invokeError");
    assert.equal(calls,1);
});
