import {appleCallback} from './callback'
// Dependency-free local build for isolated workspaces. Shares all page code and assets.
import {createHash} from 'node:crypto'
import {cp, mkdir, readFile, rm, stat, writeFile} from 'node:fs/promises'
import {createServer, request} from 'node:http'
import {resolve} from 'node:path'

const out=resolve('dist')
const digest8=async(rel:string)=>createHash('sha256').update(await readFile(resolve('public',rel))).digest('hex').slice(0,8)
const fontNoticeHref=`/fonts/NOTICE.txt?v=${await digest8('fonts/NOTICE.txt')}`
const fontOflHref=`/fonts/OFL.txt?v=${await digest8('fonts/OFL.txt')}`

await rm(out,{recursive:true,force:true})
await mkdir(out,{recursive:true})
const result=await Bun.build({
  entrypoints:['src/local.ts'],
  outdir:out,
  target:'browser',
  minify:true,
  define:{
    __DRIVE_FONT_NOTICE_HREF__:JSON.stringify(fontNoticeHref),
    __DRIVE_FONT_OFL_HREF__:JSON.stringify(fontOflHref)
  }
})
if(!result.success) throw new AggregateError(result.logs,'Build failed')
await cp('public',out,{recursive:true})
const html=(await Bun.file('index.html').text()).replace('/src/main.tsx','/local.js')
if(!html.includes('/local.js')) throw new Error('Missing /src/main.tsx entry script in index.html')
await writeFile(out+'/index.html',html)
console.log('Built',result.outputs[0].size,'bytes')
if(process.argv[2]!=='build'){
  createServer(async(req,res)=>{
    if(appleCallback(req,res,()=>Bun.file(out+'/index.html').text()))return
    const path=new URL(req.url!,'http://localhost').pathname
    const callback=/^\/api\/v1\/auth\/(oauth2|oidc|wechat|wechat-in|qq|alipay)\/callback$/.test(path)&&req.headers.accept?.includes('text/html')
    if(!callback&&(path.startsWith('/api/v1/')||path==='/api/upload/tus'||path.startsWith('/api/upload/tus/')||path.startsWith('/d/'))){
      const proxy=request({host:'127.0.0.1',port:8080,path:req.url,headers:{...req.headers,host:'127.0.0.1:8080'},method:req.method},up=>{
        res.writeHead(up.statusCode!,up.headers)
        up.pipe(res)
      })
      proxy.on('error',()=>res.writeHead(502).end())
      req.pipe(proxy)
      return
    }
    if(path.startsWith('/api/')) return res.writeHead(404).end()
    const asset=resolve(out,'.'+path)
    if(asset!==out&&!asset.startsWith(out+'/')) return res.writeHead(404).end()
    const isFile=asset!==out&&await stat(asset).then(s=>s.isFile(),()=>false)
    if(!isFile&&(path.startsWith('/assets/')||path.startsWith('/fonts/')||path.startsWith('/brand/'))){
      return res.writeHead(404).end()
    }
    const target=isFile?asset:out+'/index.html'
    const file=Bun.file(target)
    const contentType=target.endsWith('.txt')?'text/plain; charset=utf-8':file.type
    res.writeHead(200,{'Content-Type':contentType,'Cache-Control':'no-store'})
    res.end(Buffer.from(await file.arrayBuffer()))
  }).listen(5173,'127.0.0.1',()=>console.log('http://127.0.0.1:5173'))
}
