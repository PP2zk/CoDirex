// In-memory adapter for the supported local SillyTavern installation.
const fs=require('node:fs'),path=require('node:path');
const {register}=require('node:module');
if(!require('node:worker_threads').isMainThread)return;
if(require(path.resolve('package.json')).version!=='1.18.0')throw Error('Expected SillyTavern 1.18.0');
process.stdin.resume();
process.stdin.once('end',()=>process.exit(0));
function replace(s,a,b){
    if(s.split(a).length!==2)throw Error('Unexpected Tavern source '+a);
    return s.replace(a,()=>b);
}
const read=file=>fs.readFileSync(file,'utf8').replaceAll('\r','');
register(require('node:url').pathToFileURL(path.join(__dirname,'routes.mjs')));
const express=require(path.resolve('node_modules/express')),serve=express.static;
const scripts=new Map([
    ['/script.js',replace(read('public/script.js'),'    await initExtensions();',`    await initExtensions();
    await (await import('/codirex/page.js')).install();`)],
    ['/scripts/tokenizers.js',read('public/scripts/tokenizers.js')+'\n'+read(path.join(__dirname,'prefetch.inc'))],
    ['/scripts/openai.js',replace(read('public/scripts/openai.js'),'const chatPrompt = chatPool[index];',`
        if(index%32===0){
            await tavernPrefetch(chatPool.slice(index,index+32));
        }
        const chatPrompt = chatPool[index];`)+"\nimport {tavernPrefetch} from './tokenizers.js';"]
]);
for(const name of ['page.js','sync.js','writer.js'])scripts.set('/codirex/'+name,read(path.join(__dirname,name)));
express.static=(dir,...args)=>{
    const handler=serve(dir,...args);
    return (req,res,next)=>scripts.has(req.path)?res.set('Cache-Control','no-store').type('js').send(scripts.get(req.path)):handler(req,res,next);
};
