import {randomUUID as tavernId,createHash as tavernHash} from 'node:crypto';
const pageKey=process.env.CODIREX_SECRET, pageUrl=process.env.CODIREX_PAGE;
delete process.env.CODIREX_SECRET;
delete process.env.CODIREX_PAGE;
router.post('/codirex',(req,res)=>{
    if(req.headers.host!=='127.0.0.1:8000'||req.headers.origin!=='http://127.0.0.1:8000'||req.user.profile.handle!=='default-user')return res.sendStatus(403);
    res.set('Cache-Control','no-store').json({key:pageKey,url:pageUrl});
});
const tavernVersions=new Map(), tavernTails=new Map();
const tavernKey=file=>path.resolve(file).toLowerCase();
function tavernStat(file){
    const s=fs.statSync(file,{bigint:true,throwIfNoEntry:false});
    return s?[s.dev,s.ino,s.size,s.mtimeNs,s.ctimeNs].join(':'):'missing';
}
function tavernVersion(file,renew=false){
    const key=tavernKey(file),stamp=tavernStat(file);
    let v=tavernVersions.get(key);
    if(renew||!v||v.stamp!==stamp){
        v={stamp,revision:tavernId()};
        tavernVersions.set(key,v);
    }
    return v;
}
function tavernRead(req,res,file){
    const v=tavernVersion(file);
    res.set({'Cache-Control':'no-store','X-Revision':v.revision});
    if(req.get('X-Revision-Only')==='1')return res.json({revision:v.revision});
    const rows=v.stamp==='missing'?[]:getChatData(file);
    if(v.stamp!=='missing'&&(!rows.length||tavernVersion(file)!==v))return res.sendStatus(409);
    return res.json(rows);
}
async function tavernSave(req,res,file,handle,card){
    const expected=req.get('X-Expected-Revision'),op=req.get('X-Operation');
    if(!expected||!op)return res.sendStatus(428);
    const key=tavernKey(file);
    const work=(tavernTails.get(key)||Promise.resolve()).catch(()=>{}).then(async()=>{
        const v=tavernVersion(file);
        if(v.revision!==expected)return res.sendStatus(412);
        const rows=req.body.chat;
        const slug=rows[0]?.chat_metadata?.integrity;
        if(checkIntegrity&&slug&&!await checkChatIntegrity(file,slug))throw new IntegrityMismatchError('integrity');
        if(tavernVersion(file)!==v)return res.sendStatus(412);
        // Same serialization, atomic persistence and backup as trySaveChat.
        const bytes=rows.map(m=>JSON.stringify(m)).join('\n');
        tryWriteFileSync(file,bytes);
        const next=tavernVersion(file,true);
        getBackupFunction(handle)(req.user.directories.backups,card,bytes);
        const digest=tavernHash('sha256').update(bytes).digest('hex');
        return res.json({ok:true,op,revision:next.revision,digest});
    });
    tavernTails.set(key,work);
    try{return await work;}finally{if(tavernTails.get(key)===work)tavernTails.delete(key);}
}
