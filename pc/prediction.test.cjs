const test = require("node:test");
const assert = require("node:assert/strict");
const vm = require("node:vm");
const source = require("node:fs").readFileSync(__dirname+"/prediction.js","utf8");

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
        "await Promise.resolve({__webpack_require__:mock})")+")",{mock:load,window,Map,document,location:{origin:"app://-"}});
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
    state.location.pathname="/local/chat";
    assert.equal(await read(),"");
    const view={dom:{querySelector:()=>true},state:{plugins:[{key:"cumberbatch$",getState:()=>({prediction:data})}]}};
    current.child.child={memoizedProps:{editor:{view}}};
    assert.equal(await read(),"Next step");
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
    auth.enabled=false;assert.equal(await run(["chat","turn"]),"");
    auth.enabled=true;data=null;assert.equal(await run(["chat","turn"]),"");
    auth.user=null;assert.equal((await probe()).owner,undefined);
    assert.doesNotMatch(source,/requestUserMessagePrediction|fetchQuery|ensureQueryData|thread\/sample/);
});
