const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const vm = require("node:vm");
const source = require("./renderer-fixture.cjs")("composer");

async function preference(selection, legacy, derived, task={},modern=false) {
    const token = {id:1}, scope = {token};
    const current = {type:{$$typeof:Symbol.for("react.context")},memoizedProps:{value:new Map([[1,scope]])}};
    const root = {__reactContainer$1:{stateNode:{current}}};
    const document = {getElementById:()=>root,scripts:[{src:"app://-/assets/348410.05d7693a3f.js"}]};
    const window = {};
    window.top=window;
    const reader = {get(atom,host) {
        if (atom==="selection" && host==="local") return selection;
        if (atom==="legacy") return {local:legacy};
        if (atom==="derived") return {local:derived};
        throw Error("Unexpected preference read");
    }};
    const modules = {Y0tG:{q1:(rules,model)=>rules.autoReview.requiredOnModels.includes(model)},OWtl:{u:token},kCjN:{G:()=>reader},xzPv:{B:"selection"},NvK2:{m:"legacy",R:"derived"}};
    const load = key=>{
        if (["xzPv","NvK2"].includes(key)) assert.ok(load.m[key]);
        return modules[key];
    };
    load.m={};
    if (modern) {
        modules.vXOR={q:modules.Y0tG.q1};
        delete modules.Y0tG;
        load.m.vXOR=true;
        load.u=id=>id===632354?"632354.abcdef.js":id+".undefined.js";
    }
    load.e=async id=>{
        if (modern) {
            assert.equal(id,632354);
            load.m.xzPv=load.m.NvK2=true;
        } else {
            assert.ok([307804,153300].includes(id));
            load.m[id===307804?"xzPv":"NvK2"]=true;
        }
    };
    const run=vm.runInNewContext("("+source.replace("import(entry.src)","({__webpack_require__:globalThis.load})")+")",
        {window,document,location:{origin:"app://-"},load,Set,Map});
    return run(["",{PermissionPreference:true,...task}]);
}

test("New chat reads the current owner's local preference independently of the open thread",async ()=>{
    assert.equal(await preference({kind:"agent-mode",agentMode:"full-access"},"read-only"),"agent:full-access");
    assert.equal(await preference({kind:"profile",profileId:"work"},"full-access"),"profile:work");
    assert.equal(await preference(null,"full-access"),"agent:full-access");
    assert.equal(await preference(null,"full-access","full-access"),"server-default");
    assert.equal(await preference({kind:"custom"},"full-access"),"server-default");
    assert.equal(await preference({kind:"future"},"full-access"),"\0unavailable");
});

test("mandatory model review takes priority over saved Full access", async ()=>{
    const choice = {kind:"agent-mode",agentMode:"full-access"};
    assert.equal(await preference(choice,null,null,{RequiredModels:["A"],Model:"A"}),"agent:guardian-approvals");
    assert.equal(await preference(choice,null,null,{RequiredModels:["A"],Model:"B"}),"agent:full-access");
});

test("26.1215 reads the combined preferences chunk and enforces model review", async ()=>{
    const task={RequiredModels:["A"],Model:"B"};
    assert.equal(await preference(null,"full-access","auto",task,true),"agent:full-access");
    assert.equal(await preference(null,"full-access","auto",{...task,Model:"A"},true),"agent:guardian-approvals");
});
