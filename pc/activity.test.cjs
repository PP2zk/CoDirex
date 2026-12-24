const test = require("node:test");
const assert = require("node:assert/strict");
const vm = require("node:vm");
const source = require("node:fs").readFileSync(__dirname + "/activity.js", "utf8");

test("notify on a desktop phase change without a new tool event", async () => {
    const phase = {id:"local:a", summary:"Validating candidate replays", past:"Validated candidate replays"};
    const exec = {type:"exec", callId:"a", commandExecutionItemId:"cmd", cmd:"secret", activityPhase:phase};
    const unit = {kind:"group", phase, headerState:{kind:"between-tools"},
        items:[{item:exec},{item:{type:"web-search",sourceItemId:"search"}}]};
    const props = {conversationId:"chat",unit};
    const route = {location:{pathname:"/local/chat"}};
    const group = {memoizedProps:props};
    const current = {memoizedProps:{router:{state:route}},child:group};
    const root = {__reactContainer$1:{stateNode:{current}}};
    let notify, stopped=false;
    class MutationObserver {
        constructor(fn){notify=fn}
        observe(){}
        disconnect(){stopped=true}
    }
    const window = {};
    window.top=window;
    const run = vm.runInNewContext("("+source+")",{document:{getElementById:()=>root},
        window, location:{origin:"app://-"}, MutationObserver, setTimeout, clearTimeout});
    const before=run(["chat","turn",""]);
    assert.equal(JSON.parse(before).cmd.live,undefined);
    assert.equal(JSON.parse(before).search.group,"local:a");
    assert.ok(!before.includes("secret"));
    unit.headerState.kind="summary";
    group.sibling={memoizedProps:{historical:false,status:{kind:"live",label:phase.summary}}};
    assert.equal(run(["chat","turn",""]),before);
    const waiting=run(["chat","turn",before]);
    phase.past="Validated replays";
    notify();
    const result=JSON.parse(await waiting);
    assert.ok(stopped);
    assert.equal(result.cmd.past,phase.past);
    assert.equal(run(["other","turn",""]),"");
    group.tag=22;group.memoizedState={};
    assert.equal(run(["chat","turn",""]),"{}");
    current.updateQueue={memoCache:{data:[[[exec,{type:"reasoning",summary:"secret"}]]]}};
    assert.equal(JSON.parse(run(["chat","turn",""])).cmd.past,phase.past);
    route.navigation={location:{pathname:"/local/other"}};
    assert.equal(run(["chat","turn",""]),"");
});

test("background phase cache is isolated by host, thread, turn and command", () => {
    const key = "local\0chat\0turn";
    const phase = {id:"local:a",summary:"Checking changes",past:"Checked changes"};
    const data = new Map([["a",phase],["mixed:a",{...phase,summary:"Checking files",past:"Checked files"}],
        ["other",phase],["pending","pending"]]);
    const bindings = new Map([[key,{cacheKey:key,value:{get:()=>data}}]]);
    const scope = {familyBindings:new Map([[{},bindings]])};
    const provider = {type:{$$typeof:Symbol.for("react.context")},memoizedProps:{value:new Map([[1,scope]])}};
    const current = {memoizedProps:{router:{state:{location:{pathname:"/local/different"}}}},
        child:{tag:22,memoizedState:{},child:provider}};
    const root = {__reactContainer$1:{stateNode:{current}}};
    const window = {};
    window.top=window;
    const run=vm.runInNewContext("("+source+")",{Map,document:{getElementById:()=>root},window,location:{origin:"app://-"}});
    const rows=JSON.parse(run(["chat","turn",""]));
    assert.deepEqual(Object.keys(rows),["a"]);
    assert.equal(rows.a.cached,true);
    assert.equal(rows.a.summary,"Checking files");
    assert.equal(run(["different","turn",""]),"{}");
    assert.equal(run(["chat","other",""]),"");
    bindings.clear();
    provider.child={memoizedProps:{hostId:"local",conversationId:"chat",turnId:"turn"},
        updateQueue:{memoCache:{data:[[[{type:"exec",callId:"a",activityPhase:phase}]]]}}};
    assert.equal(JSON.parse(run(["chat","turn",""])).a.past,phase.past);
    provider.child.memoizedProps.hostId="remote";
    assert.equal(run(["chat","turn",""]),"");
});

test("watched background turn shares Desktop pending, completion and failure state", async () => {
    const id="12345678-1234-1234-1234-123456789012", turn="12345678-1234-1234-1234-123456789013";
    const key=["local",id,turn].join("\0"), token={id:1}, gate={};
    const row={turnId:turn,status:"inProgress",params:{threadId:id},items:[]};
    const chat={modelProvider:"openai",requests:[],threadRuntimeStatus:{type:"active"},
        turnHistory:{islands:[{entries:[{value:"k"}]}],entitiesByKey:{k:row}}};
    const manager={getConversation:k=>k===id?chat:null,getCachedConversationMetadata:()=>({latestTurnId:turn})};
    const seed={id:"local:seed",summary:"Reading",past:"Read"};
    let data=new Map([["seed",seed]]), enabled=true, resolve;
    const signal={get:()=>data,set:v=>data=v};
    const family={kind:"signal-family",resolve:(scope,chain,k)=>{assert.equal(k,key);return signal}};
    const client={getFeatureGate:()=>({value:enabled})};
    const scope={token,signalBindings:new Map([[gate,{get:()=>client}]]),
        familyBindings:new Map([[{kind:"signal-family"},new Map([["local",{value:{get:()=>manager}}]])],
            [family,new Map([[key,{cacheKey:key,value:signal}]])]])};
    const route={location:{pathname:"/local/other"}};
    const current={memoizedProps:{router:{state:route}},child:{type:{$$typeof:Symbol.for("react.context")},
        memoizedProps:{value:new Map([[1,scope]])}}};
    const root={__reactContainer$1:{stateNode:{current}}};
    const calls=[];
    const items=[{type:"assistant-message",phase:"commentary",completed:true,content:"Checking"},
        {type:"exec",callId:"a",parsedCmd:{type:"unknown",cmd:"git status secret"}}];
    const modules={GaA7:{appServices:{activityLabels:{generateActivityLabel(q){
        calls.push(q);return new Promise(r=>resolve=r);
    }}}},OMIV:{M:gate},OWtl:{u:token},Biv6:{Z:()=>false},G5p6:{j:()=>true},
        FkWE:{f:()=>({items,status:"in_progress"})},NQNw:{c:item=>({grouping:"groupable",item})}};
    const mock=Object.assign(k=>modules[k],{m:modules});
    const window={};window.top=window;
    const run=vm.runInNewContext("("+require("./renderer-fixture.cjs")("activity").replace(")).value","))").replace("await import(entry.src)","await Promise.resolve({__webpack_require__:mock})")+")",
        {window,mock,Map,location:{origin:"app://-"},document:{getElementById:()=>root,documentElement:{lang:"en"},
            scripts:[{src:"app://-/assets/348410.05d7693a3f.js"}]}});
    const hint={Key:"a",Turn:turn,Context:"Checking",Tool:"git status"};
    const evaluate=()=>run([id,turn,"","background",hint]);
    const read=async ()=>(await evaluate()).value;
    const tick=()=>new Promise(r=>setImmediate(r));
    enabled=false;read();await tick();enabled=true;
    chat.requests.push({});read();await tick();chat.requests=[];
    row.safetyBuffering={showBufferingUi:true};read();await tick();delete row.safetyBuffering;
    row.status="completed";read();await tick();row.status="inProgress";
    read();route.location.pathname="/local/"+id;await tick();read();await tick();
    assert.equal(calls.length,0);
    route.location.pathname="/local/other";
    read();read();await tick();
    assert.equal(calls.length,1);
    assert.equal(data.get("a"),"pending");
    assert.deepEqual([...calls[0].tools],["git status"]);
    assert.ok(!JSON.stringify(calls).includes("secret"));
    resolve({summary:"Checking",past:"Checked"});await tick();
    assert.equal(JSON.parse(await read()).a.past,"Checked");await tick();
    assert.equal(calls.length,1);
    hint.Key="b";
    read();await tick();resolve(null);await tick();read();await tick();
    assert.equal(calls.length,2);
    assert.equal(data.get("b"),null);
    const wrapped={context:"Checking",tools:["git status"],heading:seed};
    data=new Map([["seed",wrapped]]);
    hint.Key="new";
    const native=evaluate();await tick();
    assert.equal(data.get("new"),"pending");
    route.location.pathname="/local/"+id;
    resolve({summary:"Reviewing",past:"Reviewed"});
    assert.equal((await native).status,"ready");
    const result=data.get("new");
    assert.deepEqual([...result.tools],["git status"]);
    assert.equal(result.context,"Checking");
    assert.equal(result.heading.id,"local:new");
    assert.equal(JSON.parse(await read()).new.past,"Reviewed");
    route.location.pathname="/local/other";
    data.set("refined:new",{...wrapped,heading:{...result.heading,past:"Reviewed tests"}});
    assert.equal(JSON.parse(await read()).new.past,"Reviewed tests");
    assert.equal(calls.length,3);
    hint.Key="failed";
    const failed=read();await tick();resolve(null);await failed;
    assert.equal(data.get("failed").heading,null);
    hint.Key="race";
    const race=read();await tick();
    data.set("race",{...wrapped,heading:{...seed,id:"local:race"}});
    resolve({summary:"Late",past:"Late"});
    assert.equal(JSON.parse(await race).race.past,"Read");
    assert.equal(data.get("race").heading.past,"Read");
    const unrelated={kind:"signal-family"};
    scope.familyBindings.set(unrelated,new Map([[key,{value:{get:()=>null}}]]));
    let i=0;
    for(const [entries,reason] of [
        [[], "activity-empty"],
        [[["x",null]], "activity-empty"],
        [[["x","pending"]], "activity-pending"],
        [[["seed",{unknown:true}]], "activity-incompatible"],
        [[["seed",wrapped],["old",{...seed,id:"local:old"}]], "activity-incompatible"]
    ]){
        hint.Key="fallback"+i++;
        const original=data=new Map(entries), count=calls.length;
        const first=evaluate();await tick();
        const second=await evaluate();
        assert.equal(second.status,reason);
        assert.equal(calls.length,count+1);
        resolve({summary:"Working",past:"Worked"});
        const reply=await first;
        assert.equal(reply.status,reason);
        assert.equal(JSON.parse(reply.value)[hint.Key].past,"Worked");
        assert.equal(JSON.parse(await read())[hint.Key].past,"Worked");
        assert.equal(data,original);
        assert.equal(calls.length,count+1);
    }
    data=new Map([["seed",wrapped]]);
    const other={...family};
    scope.familyBindings.set(other,scope.familyBindings.get(family));
    assert.equal((await evaluate()).status,"activity-ambiguous");
    scope.familyBindings.delete(other);
    const write=signal.set;
    for(const [failAt,status] of [[1,"activity-reserve-failed"],[2,"activity-write-failed"],[0,"ready"]]){
        data=new Map([["seed",wrapped]]);
        hint.Key="write"+failAt;
        let writes=0;
        signal.set=v=>{if(++writes===failAt) throw Error("write failed");write(v)};
        const attempt=evaluate();await tick();
        resolve({summary:"Working",past:"Worked"});
        const reply=await attempt;
        assert.equal(reply.status,status);
        assert.equal(JSON.parse(reply.value)[hint.Key].past,"Worked");
        if(!failAt) assert.equal(data.get(hint.Key).heading.past,"Worked");
    }
    signal.set=write;
    const count=calls.length;
    // Offscreen turns can lose both the native projection and cache family.
    scope.familyBindings.clear();
    delete modules.FkWE;
    delete modules.NQNw;
    hint.Key="c";
    const pending=evaluate();await tick();
    assert.equal(calls.length,count+1);
    resolve({summary:"Checking",past:"Checked"});
    const offscreen=await pending;
    assert.equal(offscreen.status,"activity-empty");
    const response=JSON.parse(offscreen.value);
    assert.equal(response.c.past,"Checked");
    assert.equal(JSON.parse(await read()).c.past,"Checked");
    assert.equal(calls.length,count+1);
});
