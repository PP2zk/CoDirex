const test = require("node:test");
const assert = require("node:assert/strict");
const vm = require("node:vm");
const source = require("./renderer-fixture.cjs")("prediction");

test("background predictions only read the exact authenticated Desktop cache entry", async () => {
    const token={id:1}, route={}, composer={}, dismissed={};
    let data={text:"Next step",sourceTurnId:"turn"}, invalid=false, hidden=false, reads=0;
    const auth={account:"a",user:"u",enabled:true};
    const stored={value:{kind:"local",conversationId:"chat"},
        signalBindings:new Map([[dismissed,{get:()=>hidden?"turn":null}]])};
    const parent={retainedScopeEntries:new Map([[composer,new Map([[1,{node:stored}]])]])};
    const app={token,retainedScopeEntries:new Map([[route,new Map([[1,{node:parent}]])]]),
        queryClient:{getQueryState:()=>data===undefined?undefined:{isInvalidated:invalid},getQueryData:key=>{
            reads++;
            return JSON.stringify(key)===JSON.stringify(["cumberbatch","a","u",
                {hostId:"local",threadId:"chat",latestTurnId:"turn"}])?data:undefined;
        }}};
    const modules={RxZZ:{y:"enabled"},B4HU:{W:()=>({enabled:{}})},OWtl:{u:token},SPnB:{chatGptAuthenticatedAccountId$:"account",o:"user"},
        kCjN:{G:()=>({get:k=>auth[k]})},Kqqw:{p:(a,u,t)=>["cumberbatch",a,u,t]},
        Sd8U:{P:composer},tSEg:{G:route},dlg1:{u:dismissed}};
    const load=Object.assign(k=>modules[k],{m:modules});
    const state={location:{pathname:"/local/other"}};
    const current={memoizedProps:{router:{state}},child:{type:{$$typeof:Symbol.for("react.context")},
        memoizedProps:{value:new Map([[1,app]])}}};
    const root={__reactContainer$1:{stateNode:{current}}},window={};
    window.top=window;
    const document={getElementById:()=>root,scripts:[{src:"app://-/assets/348410.05d7693a3f.js"}]};
    const run=vm.runInNewContext("("+source.replace("await import(entry.src)",
        "await Promise.resolve({__webpack_require__:mock})")+")",{mock:load,window,Map,document,setTimeout,clearTimeout,location:{origin:"app://-"}});
    const read=async(id="chat",turn="turn")=>JSON.parse(await run([id,turn])||"{}").text||"";
    assert.equal(await read(),"Next step");
    assert.equal(await read("other-chat"),"");
    assert.equal(await read("chat","next"),"");
    auth.account="b";assert.equal(await read(),"");auth.account="a";
    auth.user="other";assert.equal(await read(),"");auth.user="u";
    invalid=true;assert.equal(await read(),"");invalid=false;
    // Retained dismissal state must not override the current background cache.
    hidden=true;assert.equal(await read(),"Next step");hidden=false;
    data.sourceTurnId="old";assert.equal(await read(),"");data.sourceTurnId="turn";
    data.sourceThreadId="other";assert.equal(await read(),"");delete data.sourceThreadId;
    const count=reads;
    state.navigation={location:{pathname:"/local/chat"}};
    assert.equal(await run(["chat","turn"]),"");
    delete state.navigation;
    state.location.pathname="/local/chat";
    assert.equal(await run(["chat","turn"]),"");
    const view={dom:{querySelector:()=>true},state:{plugins:[{key:"cumberbatch$",getState:()=>({prediction:data})}]}};
    current.child.child={memoizedProps:{editor:{view}}};
    assert.equal(await read(),"Next step");
    view.dom.querySelector=()=>false;
    assert.equal(await run(["chat","turn"]),"");
    view.state.doc={textContent:"draft"};
    assert.equal(JSON.parse(await run(["chat","turn"])).text,"");
    delete view.state.doc;
    view.composing=true;assert.equal(await read(),"");
    assert.equal(reads,count);
    // A completed query is still cacheable when the active editor is composing.
    const probe=async()=>JSON.parse(await run(["chat","turn",true])||"{}");
    data.responseId="r";
    assert.equal((await probe()).responseId,"r");
    assert.equal((await probe()).owner,JSON.stringify(["a","u"]));
    invalid=true;assert.equal((await probe()).text,"");invalid=false;
    data=undefined;
    assert.equal(await run(["chat","turn"]),'{"foreground":true,"text":""}');
    state.location.pathname="/local/other";
    assert.equal(JSON.parse(await run(["chat","turn"])).owner,JSON.stringify(["a","u"]));
    auth.enabled=false;assert.equal(JSON.parse(await run(["chat","turn"])).clear,true);
    auth.enabled=true;data=null;assert.equal(JSON.parse(await run(["chat","turn"])).clear,true);
    const originalState=app.queryClient.getQueryState;
    app.queryClient.getQueryState=()=>({status:"pending",fetchStatus:"fetching"});
    assert.equal(await run(["chat","turn"]),"");
    app.queryClient.getQueryState=originalState;
    auth.user=null;assert.equal((await probe()).owner,undefined);
    auth.user="u";
    state.location.pathname="/local/chat";
    const client=app.queryClient;
    const queryKey=modules.Kqqw.p("a","u",{hostId:"local",threadId:"chat",latestTurnId:"turn"});
    const q={queryKey,getObserversCount:()=>1,state:{data:null,status:"success",fetchStatus:"idle",
        dataUpdatedAt:10,dataUpdateCount:1}};
    let writes=0, enabled=true, beforeCheck=()=>{};
    modules.GaA7={appServices:{cumberbatch:{isEnabledByRemoteConfig:async()=>{beforeCheck();return enabled}}}};
    client.getQueryCache=()=>({findAll:()=>[q],find:()=>q});
    client.getQueryState=k=>JSON.stringify(k)===JSON.stringify(queryKey)?q.state:undefined;
    client.setQueryData=(key,item)=>{assert.equal(key,queryKey);writes++;q.state.data=item};
    const lookup=()=>run(["chat","","lookup"]);
    // A cold composer creates the query after the timeline mounts. Do not
    // wait out the backoff or accept an event from a different thread.
    const normalCache=client.getQueryCache;
    let listener, mounted=false;
    client.getQueryCache=()=>({
        findAll:()=>mounted?[q]:[],
        subscribe:fn=>{listener=fn;return ()=>{listener=null}}
    });
    const startLookup=async(switchChat=false)=>{
        const result=run(["chat","","lookup",1200]);
        await new Promise(resolve=>setImmediate(resolve));
        assert.equal(typeof listener,"function");
        listener({query:{...q,queryKey:["cumberbatch","a","u",{...queryKey[3],threadId:"other"}]}});
        assert.equal(typeof listener,"function");
        mounted=true;
        if(switchChat) state.location.pathname="/local/other";
        listener({query:q});
        assert.equal(listener,null);
        return result;
    };
    assert.equal(JSON.parse(await startLookup()).turn,"turn");
    mounted=false;
    assert.equal(await startLookup(true),"inactive");
    state.location.pathname="/local/chat";
    mounted=false;
    assert.equal(await run(["chat","","lookup",5]),"unavailable");
    assert.equal(listener,null);
    assert.equal(writes,0);
    client.getQueryCache=normalCache;
    const payload={...JSON.parse(await lookup()),text:"Previously accepted",responseId:"r"};
    const restore=()=>run(["chat","turn","restore",payload]);
    auth.enabled=false;assert.equal(await lookup(),"inactive");auth.enabled=true;
    enabled=false;assert.equal(await restore(),"disabled");enabled=true;
    auth.user="other";assert.equal(await restore(),"unavailable");auth.user="u";
    q.state.fetchStatus="fetching";assert.equal(await lookup(),"busy");q.state.fetchStatus="idle";
    q.state.isInvalidated=true;assert.equal(await restore(),"");q.state.isInvalidated=false;
    q.state.data={text:"Existing"};assert.equal(await restore(),"");q.state.data=null;
    q.state.dataUpdateCount++;assert.equal(await restore(),"");q.state.dataUpdateCount--;
    queryKey[3].latestTurnId="new";assert.equal(await restore(),"");queryKey[3].latestTurnId="turn";
    beforeCheck=()=>state.location.pathname="/local/other";
    assert.equal(await restore(),"");state.location.pathname="/local/chat";beforeCheck=()=>{};
    assert.equal(writes,0);
    assert.equal(await restore(),"restored");
    assert.equal(await lookup(),"present");
    assert.equal(q.state.data.text,payload.text);
    assert.equal(q.state.data.sourceTurnId,"turn");
    assert.equal(await restore(),"");
    q.state.data=undefined;q.state.status="pending";
    Object.assign(payload,JSON.parse(await lookup()));
    assert.equal(await restore(),"restored");
    // Native catch-up is already fetching while waiting for its cache.
    let cancelled=0;
    q.cancel=async options=>{
        assert.equal(options.revert,true);
        cancelled++;
        q.state={...q.state,fetchStatus:"idle"};
    };
    q.state={status:"pending",fetchStatus:"fetching",dataUpdatedAt:0,dataUpdateCount:0,errorUpdateCount:0};
    Object.assign(payload,JSON.parse(await lookup()));
    enabled=false;assert.equal(await restore(),"disabled");enabled=true;
    beforeCheck=()=>state.location.pathname="/local/other";
    assert.equal(await restore(),"");state.location.pathname="/local/chat";beforeCheck=()=>{};
    assert.equal(cancelled,0);
    assert.equal(await restore(),"restored-waiting");
    assert.equal(cancelled,1);
    assert.equal(q.state.data.responseId,"r");
    q.state.data=undefined;q.state.fetchStatus="fetching";
    await run(["chat","turn",true,true]);
    assert.equal(await restore(),"");
    assert.equal(cancelled,1);
    q.state.data=null;q.state.status="success";q.state.fetchStatus="idle";
    await run(["chat","turn",true,true]);
    assert.equal(await lookup(),"sampled");
    assert.equal(writes,3);
    assert.doesNotMatch(source,/requestUserMessagePrediction|fetchQuery|ensureQueryData|thread\/sample/);
});
