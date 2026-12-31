import {writer} from './writer.js';
import {sync} from './sync.js';
import {eventSource,event_types,getRequestHeaders} from '/script.js';

export function install(){
    const run=writer();
    const dispatch=sync(run);
    if(location.origin!=='http://127.0.0.1:8000')return;
    let socket,timer,paused=false,chain=Promise.resolve();
    function retry(){
        clearTimeout(timer);
        if(!paused)timer=setTimeout(connect,3000);
    }
    async function connect(){
        if(paused||socket)return;
        try{
            const res=await fetch('/api/chats/codirex',{method:'POST',headers:getRequestHeaders(),body:'{}'});
            if(!res.ok)return;
            const {key,url}=await res.json();
            if(paused||socket)return;
            const ws=socket=new WebSocket(url);
            ws.onopen=()=>ws.send(JSON.stringify({key}));
            ws.onclose=()=>{if(socket===ws){socket=null;retry();}};
            ws.onmessage=e=>{
                const {id,q,until}=JSON.parse(e.data);
                const live=()=>socket===ws&&ws.readyState===1&&!paused;
                chain=chain.then(async()=>{
                    const valid=()=>live()&&Date.now()<until;
                    let result;
                    try{if(valid())result=await dispatch({...q,valid});}catch{}
                    if(live())ws.send(JSON.stringify({id,result}));
                }).catch(()=>ws.close());
            };
        }catch{retry();}
    }
    const suspend=()=>{paused=true;clearTimeout(timer);socket?.close();socket=null;};
    const resume=()=>{if(paused){paused=false;connect();}};
    document.addEventListener('freeze',suspend);
    document.addEventListener('resume',resume);
    window.addEventListener('pagehide',suspend);
    window.addEventListener('pageshow',resume);
    eventSource.once(event_types.APP_READY,()=>{run.restore();connect();});
}
