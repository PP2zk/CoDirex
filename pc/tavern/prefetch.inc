// Speculate only exact raw text keys. Native preparation and budget checks still
// run in sequence. Any transformed text/name or unsupported shape misses normally.
export async function tavernPrefetch(pool){
    const model=getTokenizerModel(),cache=getTokenCacheObject();
    const pending=new Map();
    for(const p of pool){
        if(!['user','assistant'].includes(p.role)||typeof p.content!=='string'||p.content.includes('{{')||p.media?.length||p.tool_invocations)continue;
        const m={role:p.role,content:p.content};
        const key=model+'-'+getStringHash(JSON.stringify(m));
        if(typeof cache[key]!=='number')pending.set(key,m);
    }
    if(!pending.size)return;
    try{
        const counts=await jQuery.ajax({type:'POST',url:'/api/tokenizers/tavern-count?model='+encodeURIComponent(model),
            data:JSON.stringify([...pending.values()]),dataType:'json',contentType:'application/json'});
        if(!Array.isArray(counts)||counts.length!==pending.size||!counts.every(Number.isSafeInteger))return;
        let i=0;
        for(const k of pending.keys()){cache[k]??=counts[i];i++;}
    }catch{/* The original per-message counter remains available. */}
}
