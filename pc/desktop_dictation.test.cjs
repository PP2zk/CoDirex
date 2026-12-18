// Run with node --test desktop_dictation.test.cjs. No network or microphone access.
const fs=require("node:fs");
const assert=require("node:assert/strict");
const test=require("node:test");
const vm=require("node:vm");
const source = require("./renderer-fixture.cjs")("desktop_dictation");
const cases=[
    [{status:0,responseStatus:401},"auth"], [{status:403},"denied"],
    [{status:429},"limit"], [{status:503},"service"],
    [{status:0,errorCode:"ERR_TIMED_OUT"},"timeout"], [{name:"TimeoutError"},"timeout"],
    [{errorCode:"audio_too_short"},"short"], [{errorKind:"network"},"network"],
    [{},"unexpected"], [{text:"  "},"empty"], [{text:" ok "},"ok"]
];
for(const [reply,expected] of cases) test(JSON.stringify(reply),async()=>{
    let calls=0;
    const mock=id=>({$:async(blob,opts)=>{
        assert.equal(id,expected==="ok" ? "moved" : "Slyv");
        calls++;
        assert.equal(opts.durationMs,1000);
        assert.equal(blob.size,32044);
        if("text" in reply) return reply;
        throw Object.assign(Error("private details"),reply);
    }});
    mock.m={Slyv:"durationMs",mpID:'"/transcribe"'};
    if (expected==="ok") mock.m={moved:"durationMs completedParts audio/wav", endpoint:'"/transcribe" Transcription cancelled'};
    const window={};
    window.top=window;
    const run=vm.runInNewContext("("+source.replace("await import(entry.src)","({__webpack_require__:mock})")+")",{
        mock,window,location:{origin:"app://-"},document:{scripts:[{src:"app://-/assets/348410.abcdef.js"}]},
        atob,Blob,AbortSignal
    });
    const out=await run(Buffer.alloc(32044).toString("base64"));
    assert.equal(calls,1);
    assert.deepEqual({...out},expected==="ok"?{text:"ok"}:{failure:expected});
});
