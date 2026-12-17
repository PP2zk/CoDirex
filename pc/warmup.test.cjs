const test = require("node:test");
const assert = require("node:assert/strict");
const vm = require("node:vm");
const source = require("node:fs").readFileSync(__dirname + "/warmup.js", "utf8");

test("record only a mounted matching local timeline, including manual navigation", async () => {
    const a="11111111-1111-1111-1111-111111111111", b="22222222-2222-2222-2222-222222222222";
    const row = {hostId:"local",conversationId:a,turnId:"turn"};
    const timeline = {memoizedProps:{listRef:{},entries:[row]}};
    const router = {state:{location:{pathname:"/local/"+a}}};
    const current = {memoizedProps:{router},child:timeline};
    const root = {__reactContainer$1:{stateNode:{current}}};
    let notify;
    class MutationObserver {
        constructor(fn){notify=fn}
        observe(){}
        disconnect(){}
    }
    const window = {};
    window.top=window;
    const run = vm.runInNewContext("("+source+")",{document:{getElementById:()=>root},
        window, location:{origin:"app://-"}, MutationObserver, setTimeout, clearTimeout});
    assert.equal(run(null),a);
    timeline.tag=22;timeline.memoizedState={};
    assert.equal(run(null),"loading:"+a);
    timeline.memoizedState=null;
    router.state.navigation={location:{pathname:"/local/"+b}};
    assert.equal(run(null),"navigating");
    router.state={location:{pathname:"/local/"+b}};
    assert.equal(run(null),"loading:"+b);
    const pending=run("loading:"+b);
    row.conversationId=b;
    notify();
    assert.equal(await pending,b);
    row.hostId="remote";
    assert.equal(run(null),"loading:"+b);
});
