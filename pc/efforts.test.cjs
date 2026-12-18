const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const vm = require("node:vm");
const source = require("./renderer-fixture.cjs")("efforts");
const levels = ["none","minimal","low","medium","high","xhigh","max","ultra","persistent"];

test("catalog controls restored and new composers without changing account preferences", async () => {
    const prefs = new Set(["low","medium","high","xhigh"]);
    const signal = () => ({get:()=>prefs, latest:value=>value, read(){return this.get()}});
    const existing = signal(), next = signal();
    const visibility = {resolve:()=>next};
    const scope = {cachedBindings:new WeakMap([[visibility,existing]])};
    const current = {type:{$$typeof:Symbol.for("react.context")},memoizedProps:{value:new Map([[1,scope]])}};
    const root = {__reactContainer$1:{stateNode:{current}}};
    const tables = Array.from({length:4},()=>Object.fromEntries(levels.map(e=>[e,{id:e,defaultMessage:"Light"}])));
    const labels = {$:(pro,type)=>tables[Number(pro)+(type?2:0)]};
    const modules = {Q3tq:{p:visibility}, moNn:labels, dl1g:{n:levels}};
    const load = name=>modules[name];
    load.c={};
    const window = {};
    window.top=window;
    const document={getElementById:()=>root,scripts:[{src:"app://-/assets/348410.05d7693a3f.js"}]};
    let retry;
    const run=vm.runInNewContext("("+source.replace("import(entry.src)","({__webpack_require__:globalThis.load})")+")",
        {window,document,location:{origin:"app://-"},load,Set,Map,setInterval:fn=>retry=fn,clearInterval:()=>{}});
    assert.equal(await run(),"");
    load.c=modules;
    retry();
    await new Promise(resolve=>setImmediate(resolve));
    const original=visibility.resolve;
    assert.equal(await run(),"ready");
    assert.equal(visibility.resolve,original);
    assert.equal(visibility.resolve().latest("missing"),"missing");
    const show=(model,signal,table)=>model.filter(e=>signal.read().has(e)).map(e=>table[e].defaultMessage);
    for(const t of tables) {
        assert.deepEqual(show(["low","high","max"],existing,t),["Low","High","Max"]);
        assert.deepEqual(show(["low","medium","high","xhigh","max","ultra","persistent"],visibility.resolve(),t),
            ["Low","Medium","High","Extra High","Max","Ultra","Persistent"]);
        assert.deepEqual(show(["high","low"],existing,t),["High","Low"]);
        assert.deepEqual(show([],next,t),[]);
    }
    assert.equal(prefs.has("max"),false);
    assert.equal(existing.read(),existing.read());
});

test("renumbered picker modules reuse the native cached implementations",async()=>{
    const labels=Object.fromEntries(levels.map(id=>[id,{id}]));
    const modules={newLabels:{$:()=>labels},newVisibility:{p:{resolve(){}}},dl1g:{n:levels}};
    const load=Object.assign(id=>modules[id],{c:modules,m:{
        newLabels:"composer.mode.local.reasoning.low.label {$:function(",
        newVisibility:"reasoningEffortVisibility?.enabled"
    }});
    const window={};
    window.top=window;
    const document={getElementById:()=>null,scripts:[{type:"module",src:"app://-/assets/99999.abcdef.js"}]};
    const run=vm.runInNewContext("("+source.replace("import(entry.src)","({__webpack_require__:globalThis.load})")+")",
        {window,document,location:{origin:"app://-"},load,Set,Map});
    assert.equal(await run(),"ready");
    assert.equal(labels.xhigh.defaultMessage,"Extra High");
});
