import * as api from '/script.js';
const ctx=()=>SillyTavern.getContext();
const input=()=>document.querySelector('#send_textarea');
const visible=rows=>rows.filter(m=>!m.is_system).map(m=>({label:m.mes,user:!!m.is_user}));
const equal=(a,b)=>a.label===b.label && a.user===b.user;
const same=(a,b)=>a.length===b.length&&a.every((v,i)=>equal(v,b[i]));
const assert=test=>{if(!test)throw Error('Unavailable');};

export function sync(run){
    const session=crypto.randomUUID();
    let selected, rows=[], base=[], revision=0, status='', phase='', ending=false, timer, reconciling=false;
    const ids=new Set();
    let failure='';
    const failed=()=>{failure='Check the latest messages before retrying.';};
    window.addEventListener('tavern-writer',e=>{
        if(e.detail.type==='blocked'&&ending)failed();
    });
    const active=()=>selected && ctx().chatId===selected.chat && ctx().characters[ctx().characterId]?.avatar===selected.card;
    const busy=()=>phase || api.isGenerating();
    const info=()=>({...selected,session,revision,mode:'chat',state:status,busy:!!busy()});
    function publish(){
        if(!active())return;
        const next=visible(ctx().chat);
        let from=0;
        while(from<rows.length&&from<next.length&&equal(rows[from],next[from]))from++;
        const state=phase||(api.isGenerating()?'Writing…':failure||'Ready');
        if(from===next.length&&from===rows.length&&state===status)return;
        rows=next;
        status=state;
        revision++;

    }
    function schedule(){
        if(!timer)timer=setTimeout(()=>{timer=null;publish();},100);
    }
    async function disk(){
        const {title,chat,card}=selected;
        const res=await fetch('/api/chats/get',{method:'POST',headers:ctx().getRequestHeaders(),
            body:JSON.stringify({ch_name:title,file_name:chat,avatar_url:card}),cache:'no-store'});
        assert(res.ok);
        const messages=await res.json();
        assert(Array.isArray(messages)&&messages.length);
        return visible(messages.slice(1));
    }
    async function reconcile(){
        if(!active()||reconciling||api.isGenerating()||(phase&&!ending))return;
        reconciling=true;
        const target=selected;
        try{
            const saved=await disk();
            if(!active()||target!==selected||api.isGenerating()||(phase&&!ending))return;
            const memory=visible(ctx().chat);
            if(same(saved,memory)){
                base=saved;
                if(ending){
                    ending=false;
                    phase='';

                }
            }else if(!phase&&same(base,memory)&&!input().value){
                phase='Syncing…';
                await api.reloadCurrentChat();
                assert(active()&&same(saved,visible(ctx().chat)));
                base=saved;
                phase='';

            }
        }catch{failed();if(phase==='Syncing…')phase='';}
        finally{reconciling=false;publish();}
    }
    function finish(){
        if(!phase||ending)return;
        // A desktop-only turn has no mobile selection to reconcile.
        if(!active()){phase='';return;}
        ending=true;
        phase='Saving…';
        publish();
        const target=selected;
        for(const delay of [100,500,1500,4000])setTimeout(()=>{
            if(ending&&target===selected)reconcile();
        },delay);
        setTimeout(()=>{
            if(ending&&target===selected){failed();ending=false;phase='';publish();}
        },12000);
    }
    const on=(name,fn)=>api.eventSource.on(api.event_types[name],fn);
    on('GENERATION_STARTED',(_,opts,dry)=>{
        if(dry)return;
        failure='';phase='Writing…';ending=false;publish();
    });
    on('GENERATION_ENDED',finish);
    for(const name of ['MESSAGE_SENT','MESSAGE_RECEIVED','MESSAGE_EDITED','MESSAGE_DELETED','MESSAGE_SWIPED','STREAM_TOKEN_RECEIVED'])on(name,schedule);
    for(const type of ['click','keydown'])document.addEventListener(type,e=>{
        if(phase&&(e.target.closest?.('#send_but')||e.target===input()&&e.key==='Enter'&&!e.shiftKey)){
            e.preventDefault();e.stopImmediatePropagation();
        }
    },true);
    let lastCheck=0;
    return async q=>{
        const chars=ctx().characters;
        if(q.action==='cards'){
            const items=chars.filter(c=>c.avatar).map(c=>({id:c.avatar,label:c.name}));
            return {mode:'cards',title:'SillyTavern',state:items.length===1?'1 character':items.length+' characters',items};
        }
        const index=chars.findIndex(c=>c.avatar===q.card);
        assert(index>=0);
        const ch=chars[index];
        const history=async()=> (await api.getPastCharacterChats(index)).map(x=>x.file_name.replace(/\.jsonl$/,''));
        if(q.action==='history'){
            const items=(await history()).map(id=>({id,label:id}));
            return {mode:'history',title:ch.name,state:items.length===1?'1 conversation':items.length+' conversations',items};
        }
        if(q.action==='open'||q.action==='new'){
            const valid=()=>!busy()&&!input().value&&q.valid()&&chars[index]?.avatar===q.card;
            assert(valid());
            const existing=await history();
            if(q.action==='open')assert(existing.includes(q.chat));
            assert(valid());
            selected=null;
            if(ctx().groupId||Number(ctx().characterId)!==index||ctx().characterId==null)
                await ctx().selectCharacterById(String(index),{switchMenu:false});
            assert(valid()&&!ctx().groupId&&ctx().characters[ctx().characterId]?.avatar===q.card);
            if(q.action==='new'){
                const previous=ctx().chatId;
                // Selecting a character for the first time already creates its greeting.
                if(existing.length||!previous){
                    await api.doNewChat();
                    assert(ctx().chatId&&previous!==ctx().chatId);
                }
                assert((await history()).includes(ctx().chatId));
                q.chat=ctx().chatId;
            }else if(ctx().chatId!==q.chat)await ctx().openCharacterChat(q.chat);
            selected={chat:q.chat,card:q.card,title:ch.name};
            assert(active());
            base=rows=visible(ctx().chat);
            revision++;status='Ready';
            failure='';
        }
        assert(active()&&selected.card===q.card&&selected.chat===q.chat);
        if(q.action==='tail'&&!busy()&&Date.now()-lastCheck>1500){
            lastCheck=Date.now();
            if(await run.changed())await reconcile();
        }
        let rejected;
        if(q.action==='send'){
            const valid=()=>active()&&!busy()&&!reconciling&&q.valid()&&!input().value&&q.session===session&&q.revision===revision;
            if(!ids.has(q.id)){
                if(!valid() || !same(await disk(),visible(ctx().chat)) || !valid() ||
                   ctx().onlineStatus==='no_connection'||!q.text?.trim()||q.text.trim().startsWith('/')||q.text.includes('{{')){
                    rejected=true;

                }else{
                    rejected=!await run(valid,()=>{
                        ids.add(q.id);
                        phase='Writing…';
                        input().value=q.text;
                        return ctx().generate('normal').catch(failed).finally(finish);
                    });
                }
            }
        }
        publish();
        const end=q.action==='older'&&q.session===session&&q.revision===revision?Math.max(0,Math.min(q.before,rows.length)):rows.length;
        if(q.action==='tail'&&q.session===session&&q.revision===revision)return {...info(),unchanged:true};
        const offset=Math.max(0,end-40);
        return {...info(),title:ch.name,offset,items:rows.slice(offset,end),rejected};
    };

}
