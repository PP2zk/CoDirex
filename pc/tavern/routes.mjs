import fs from 'node:fs';
import path from 'node:path';
const __dirname=import.meta.dirname;
function replace(s,a,b){
    if(s.split(a).length!==2)throw Error('Unexpected Tavern source '+a);
    return s.replace(a,()=>b);
}
const read=file=>fs.readFileSync(file,'utf8').replaceAll('\r','');
export async function load(url,context,next){
    const result=await next(url,context);
    if(url.endsWith('/src/endpoints/chats.js')){
        let s=result.source.toString().replaceAll('\r','');
        s=replace(s,"router.post('/save',",read(path.join(__dirname,'revision.inc'))+"\nrouter.post('/save',");
        s=replace(s,`            await trySaveChat(chatData, chatFilePath, request.body.force, handle, cardName, request.user.directories.backups);
            return response.send({ ok: true });`,'            return await tavernSave(request,response,chatFilePath,handle,cardName);');
        s=replace(s,'        return response.send(getChatData(chatFilePath));','        return tavernRead(request,response,chatFilePath);');
        s=replace(s,"fs.mkdirSync(directoryPath);\n            return response.send({});","fs.mkdirSync(directoryPath);");
        return {...result,source:s};
    }
    if(url.endsWith('/src/endpoints/tokenizers.js')){
        let s=result.source.toString().replaceAll('\r','');
        const a="router.post('/openai/count', async function (req, res) {";
        s=replace(s,a,"router.post('/openai/count', tavernCount);\nasync function tavernCount(req,res){");
        s=replace(s,"});\n\nrouter.post('/remote/kobold/count',",`}

router.post('/tavern-count',async (req,res)=>{
    if(!Array.isArray(req.body)||req.body.length>32||req.body.some(m=>typeof m?.content!=='string'||typeof m.role!=='string'))return res.sendStatus(400);
    const counts=[];
    for(const message of req.body){
        await tavernCount({query:req.query,body:[message]},{send:x=>counts.push(x.token_count)});
    }
    res.json(counts);
});

router.post('/remote/kobold/count',`);
        return {...result,source:s};
    }
    return result;
}
