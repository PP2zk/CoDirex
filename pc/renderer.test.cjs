const assert = require("node:assert/strict");
const test = require("node:test");
const vm = require("node:vm");
const fs = require("node:fs");
const source = fs.readFileSync(__dirname+"/renderer.js","utf8")
    .replace("import(entry.src)", "importMock(entry.src)");

function run(scripts, importMock, action = async (_,runtime,report)=>{
    const load=await runtime();
    if (load) report("ready");
    return load?.("test");
}) {
    const window={};
    window.top=window;
    return vm.runInNewContext("("+source+")("+action+",null)",{
        window,location:{origin:"app://-"},document:{scripts},importMock
    });
}

test("runtime follows the installed module entry even after renumbering",async()=>{
    for(const name of ["348410.05d7693a3f.js","348410.cfc74671e2.js","999999.12345abcd.js"]) {
        const src="app://-/assets/"+name;
        const scripts=[src,"app://-/assets/25888.abcdef.js","https://example.com/assets/348410.abc.js",
            "app://-/assets/async/348410.abc.js"].map(src=>({type:"module",src}));
        const calls=[];
        const result=await run(scripts,path=>{
            calls.push(path);
            return path===src ? {__webpack_require__:k=>k} : {};
        });
        assert.deepEqual(calls,[scripts[1].src,src]);
        assert.equal(result.value,"test");
        assert.equal(result.status,"ready");
        assert.equal(result.build,name);
    }
});

test("failed imports, missing runtime and incompatible picker produce safe diagnostics",async()=>{
    const scripts=[{type:"module",src:"app://-/assets/348410.abcd.js"}];
    assert.equal((await run([],()=>{})).status,"entry");
    assert.equal((await run(scripts,()=>({}))).status,"runtime");
    const failed=await run(scripts,()=>{throw Error("private data")});
    assert.equal(failed.status,"import");
    assert.ok(!JSON.stringify(failed).includes("private data"));
    const load=Object.assign(()=>({}),{c:{moNn:{},Q3tq:{}}});
    const picker=fs.readFileSync(__dirname+"/efforts.js","utf8");
    assert.equal((await run(scripts,()=>({__webpack_require__:load}),picker)).status,"picker-api");
});

const scripts = [{type:"module",src:"app://-/assets/999999.123abc.js"}];
test("renumbered services resolve without executing unrelated factories",async()=>{
    const calls=[];
    const load=Object.assign(id=>{calls.push(id);return id;},{m:{
        GaA7:"unrelated", service:"{appServices:()=>a}",
        auth:"chatGptAuthenticatedAccountId$:()=>a,chatGptAuthenticatedUserId$:()=>b",
        title:"thread-title-app-tool-inventory setThreadTitle",
        composer:'"user-saved-config" queryKey staleTime },{J:',
        query:'"cumberbatch" q.setQueryDefaults() q.removeQueries()',
        levels:'"minimal","xhigh","persistent" },{c:',
        noise:"appServices"
    }});
    const result=await run(scripts,()=>({__webpack_require__:load}),async(_,runtime)=>{
        const load=await runtime();
        return ["GaA7","SPnB","cdei","YWOa","Kqqw","dl1g"].map(id=>load(id));
    });
    assert.deepEqual(calls,["service","auth","title","composer","query","levels"]);
    assert.deepEqual([...result.value],calls);
});

test("a new chunk resolves a miss and an ambiguous service never runs",async()=>{
    const calls=[];
    const load=Object.assign(id=>calls.push(id),{m:{}});
    const read=()=>run(scripts,()=>({__webpack_require__:load}),async(_,runtime)=>{
        const load=await runtime();
        if (load.factoryFor("xzPv")) load("xzPv");
    });
    await read();
    assert.deepEqual(calls,[]);
    load.m.next="permission-selection-by-host-id:";
    await read();
    assert.deepEqual(calls,["next"]);
    load.m.duplicate=load.m.next;
    assert.equal((await read()).status,"exception");
    assert.deepEqual(calls,["next"]);
});
