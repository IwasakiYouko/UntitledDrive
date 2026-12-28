import {appleCallback} from './callback'
// Dependency-free local build for isolated workspaces. Shares all page code and assets.
import {cp, mkdir, writeFile} from 'node:fs/promises'
import {createServer, request} from 'node:http'
import {resolve} from 'node:path'
const out=resolve('dist')
await mkdir(out,{recursive:true})
const result=await Bun.build({entrypoints:['src/local.ts'],outdir:out,target:'browser',minify:true})
if(!result.success) throw new AggregateError(result.logs,'Build failed')
await cp('public',out,{recursive:true})
await writeFile(out+'/index.html',(await Bun.file('index.html').text()).replace('/src/main.tsx','/local.js'))
console.log('Built',result.outputs[0].size,'bytes')
if(process.argv[2]!=='build'){
  createServer(async(req,res)=>{
    if(appleCallback(req,res,()=>Bun.file(out+'/index.html').text()))return
    const path=new URL(req.url!,'http://localhost').pathname
    const callback=/^\/api\/v1\/auth\/(oauth2|oidc|wechat|wechat-in|qq|alipay)\/callback$/.test(path)&&req.headers.accept?.includes('text/html')
    if(!callback&&(path.startsWith('/api/v1/')||path==='/api/upload/tus'||path.startsWith('/api/upload/tus/')||path.startsWith('/d/'))){
      const proxy=request({host:'127.0.0.1',port:8080,path:req.url,headers:{...req.headers,host:"127.0.0.1:8080"},method:req.method},up=>{
        res.writeHead(up.statusCode!,up.headers)
        up.pipe(res)
      })
      proxy.on('error',()=>res.writeHead(502).end())
      req.pipe(proxy)
      return
    }
    const asset=resolve(out,'.'+path)
    if(!asset.startsWith(out+'/')) return res.writeHead(404).end()
    const file=Bun.file(path==='/' || !await Bun.file(asset).exists()?out+'/index.html':asset)
    res.writeHead(200,{'Content-Type':file.type,'Cache-Control':'no-store'})
    res.end(Buffer.from(await file.arrayBuffer()))
  }).listen(5173,'127.0.0.1',()=>console.log('http://127.0.0.1:5173'))
}
