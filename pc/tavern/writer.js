import { shouldSendOnEnter } from '/scripts/RossAscends-mods.js';
import { Popup } from '/scripts/popup.js';
import * as api from '/script.js';

const ctx=()=>SillyTavern.getContext();
const editor=()=>document.querySelector('#send_textarea');
const id=p=>JSON.stringify([p.avatar_url,p.file_name]);
const current=()=>{
    const ch=ctx().characters[ctx().characterId];
    return {ch_name:ch?.name,avatar_url:ch?.avatar,file_name:ctx().chatId};
};
async function decode(opts){
    if(typeof opts.body==='string')return JSON.parse(opts.body);
    const stream=new Response(opts.body).body.pipeThrough(new DecompressionStream('gzip'));
    return new Response(stream).json();
}

export function writer(){
    const headers=()=>({...ctx().getRequestHeaders(),'X-Revision-Only':'1'});
    async function commit(p,key,opts){
        const expected=baseline.get(key);
        if(!expected||invalid.has(key))throw Error('stale');
        const op=crypto.randomUUID();
        const h=new Headers(opts.headers);
        h.set('X-Expected-Revision',expected);
        h.set('X-Operation',op);
        const serialized=p.chat.map(row=>JSON.stringify(row)).join('\n');
        const hash=crypto.subtle.digest('SHA-256',new TextEncoder().encode(serialized));
        const res=await raw('/api/chats/save',{...opts,headers:h});
        if(!res.ok)throw Error(res.status===412?'stale':'save');
        const receipt=await res.clone().json();
        const digest=Array.from(new Uint8Array(await hash),b=>b.toString(16).padStart(2,'0')).join('');
        if(!receipt.ok||!receipt.revision||receipt.op!==op||receipt.digest!==digest||
            baseline.get(key)!==expected)throw Error('unconfirmed');
        baseline.set(key,receipt.revision);
        event('verified',p.chat.length-1);
        return res;
    }
    const raw=window.fetch.bind(window);
    const baseline=new Map();
    const invalid=new Set();
    let session, pending=false;
    const event=(type,reason)=>window.dispatchEvent(new CustomEvent('tavern-writer',{detail:{type,reason}}));
    const lock=(key,fn)=>navigator.locks.request('tavern:'+key,{ifAvailable:true},held=>{
        if(!held)throw Error('busy');
        return fn();
    });
    async function version(p){
        const res=await raw('/api/chats/get',{method:'POST',headers:headers(),
            cache:'no-store',body:JSON.stringify({ch_name:p.ch_name,avatar_url:p.avatar_url,file_name:p.file_name})});
        if(!res.ok)throw Error('read');
        const rows=await res.json();
        if(!rows?.revision)throw Error('read');
        return rows.revision;
    }
    async function check(p){
        const key=id(p);
        if(invalid.has(key)||!baseline.has(key)||baseline.get(key)!==await version(p))throw Error('stale');
    }
    // Session storage survives refresh but is isolated between independent tabs.
    const draftKey=()=> 'tavern-conflict:'+id(current());
    function restore(){
        const text=sessionStorage.getItem(draftKey());
        if(!text||editor().value)return;
        editor().value=text;
        editor().dispatchEvent(new Event('input',{bubbles:true}));
        event('restored',text.length);
    }
    api.eventSource.on(api.event_types.CHAT_LOADED,restore);
    editor().addEventListener('input',()=>{
        const k=draftKey();
        if(sessionStorage.getItem(k)===null)return;
        if(editor().value)sessionStorage.setItem(k,editor().value);
        else sessionStorage.removeItem(k);
    });
    function conflict(reason,draft){
        event('blocked',reason);
        if(draft&&!editor().value){
            editor().value=draft;
            editor().dispatchEvent(new Event('input',{bubbles:true}));
        }
        if(editor().value)sessionStorage.setItem(draftKey(),editor().value);
        toastr.warning((editor().value?'Draft kept. ':'')+'Refresh the chat and review before sending again.',
            reason==='busy'?'Another send is in progress':'Chat changed or save unconfirmed');
    }
    // Only a native load can advance a stale tab's baseline. History probes cannot.
    window.fetch=async(url,opts)=>{
        if(url==='/api/chats/get' && opts.cache==='no-cache'){
            const p=await decode(opts);
            const res=await raw(url,opts);
            if(res.ok){
                // New chats auto-save the greeting before CHAT_LOADED fires.
                const value=res.headers.get('X-Revision');
                if(!value){invalid.add(id(p));return res;}
                baseline.set(id(p),value);
                invalid.delete(id(p));
            }
            return res;
        }
        if(url!=='/api/chats/save')return raw(url,opts);
        const p=await decode(opts);
        const key=id(p);
        const owner=session?.key===key?session:null;
        const save=()=>commit(p,key,opts);
        try{
            if(!owner)return await lock(key,save);
            const work=owner.tail.then(save);
            owner.tail=work.catch(()=>{owner.failed=true;});
            return await work;
        }catch(err){
            invalid.add(key);
            const last=p.chat.at(-1);
            conflict(err.message,key===id(current())&&last.is_user?last.mes:'');
            return Response.json({error:'conflict'},{status:409,statusText:'Reload chat'});
        }
    };
    // Resolve admission immediately for the mobile RPC, retain the lock for generation.
    function run(valid,operation){
        if(pending||session){conflict('busy');return Promise.resolve(false);}
        const target=current(), key=id(target);
        pending=true;
        return new Promise(resolve=>{
            lock(key,async()=>{
                await check(target);
                if(id(current())!==key||!valid())throw Error('changed');
                session={key,tail:Promise.resolve(),failed:false};
                event('acquired');
                try{
                    const work=operation();
                    resolve(true);
                    await work;
                    await session.tail;
                    if(session.failed)throw Error('save');
                    await check(target);
                    if(id(current())===key&&!editor().value)sessionStorage.removeItem(draftKey());
                    event('confirmed');
                }finally{session=null;}
            }).catch(err=>{resolve(false);conflict(err.message);}).finally(()=>{pending=false;});
        });
    }
    function send(e){
        if(!current().avatar_url||ctx().groupId)return;
        e.preventDefault();
        e.stopImmediatePropagation();
        const draft=editor().value;
        run(()=>editor().value===draft&&!api.isGenerating(),()=>api.sendTextareaMessage());
    }
    document.addEventListener('click',e=>{
        if(e.target.closest?.('#send_but'))send(e);
    },true);
    document.addEventListener('keydown',e=>{
        if(e.target!==editor()||e.key!=='Enter'||e.isComposing||e.altKey||e.shiftKey||
            Popup.util.isPopupOpen()||!shouldSendOnEnter())return;
        if(e.ctrlKey&&(!editor().value||$('.mes_edit_done:visible,.mes_reasoning_edit_done:visible').length))return;
        send(e);
    },true);
    run.restore=restore;
    run.changed=async()=>baseline.get(id(current()))!==await version(current());
    return run;
}
