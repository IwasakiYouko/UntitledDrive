import {appleCallback} from './callback'
// Dependency-free local preview build for isolated workspaces. Shares all page code and assets.
import {createHash} from 'node:crypto'
import {copyFile, mkdir, readdir, readFile, writeFile} from 'node:fs/promises'
import {createServer, request} from 'node:http'
import {resolve, sep} from 'node:path'
import {fileURLToPath} from 'node:url'

const webRoot=fileURLToPath(new URL('.',import.meta.url))
const entryPath=resolve(webRoot,'src/local.ts')
const publicDir=resolve(webRoot,'public')
const indexSrc=resolve(webRoot,'index.html')
const out=resolve(webRoot,'dist-offline')
const indexOut=resolve(out,'index.html')

const digest8=async(rel:string)=>createHash('sha256').update(await readFile(resolve(publicDir,rel))).digest('hex').slice(0,8)
const fontNoticeHref=`/fonts/NOTICE.txt?v=${await digest8('fonts/NOTICE.txt')}`
const fontOflHref=`/fonts/OFL.txt?v=${await digest8('fonts/OFL.txt')}`

await mkdir(out,{recursive:true})
const result=await Bun.build({
  entrypoints:[entryPath],
  outdir:out,
  target:'browser',
  minify:true,
  define:{
    __DRIVE_FONT_NOTICE_HREF__:JSON.stringify(fontNoticeHref),
    __DRIVE_FONT_OFL_HREF__:JSON.stringify(fontOflHref)
  }
})
if(!result.success) throw new AggregateError(result.logs,'Build failed')

// Track exact files written by this successful build so preview never serves stale leftovers
// and never deletes any existing directory or unrelated files.
const builtFiles=new Set<string>()
for(const output of result.outputs){
  builtFiles.add(resolve(out,output.path))
}
if(!builtFiles.has(resolve(out,'local.js'))){
  throw new Error('Expected local.js output missing from offline build')
}
async function copyPublicTree(srcDir:string,dstDir:string){
  await mkdir(dstDir,{recursive:true})
  for(const entry of await readdir(srcDir,{withFileTypes:true})){
    if(entry.isSymbolicLink()) throw new Error(`Unexpected symlink in public assets: ${entry.name}`)
    const sp=resolve(srcDir,entry.name)
    const dp=resolve(dstDir,entry.name)
    if(entry.isDirectory()) await copyPublicTree(sp,dp)
    else if(entry.isFile()){
      await copyFile(sp,dp)
      builtFiles.add(dp)
    }
  }
}
await copyPublicTree(publicDir,out)

const html=(await readFile(indexSrc,'utf8')).replace('/src/main.tsx','/local.js')
if(!html.includes('/local.js')) throw new Error('Missing /src/main.tsx entry script in index.html')
await writeFile(indexOut,html)
builtFiles.add(indexOut)
console.log('Built',result.outputs[0].size,'bytes into',out)

if(process.argv[2]!=='build'){
  const outPrefix=out.endsWith(sep)?out:out+sep
  createServer(async(req,res)=>{
    if(appleCallback(req,res,()=>readFile(indexOut,'utf8')))return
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
    if(asset!==out&&!asset.startsWith(outPrefix)) return res.writeHead(404).end()
    const inBuild=asset!==out&&builtFiles.has(asset)
    if(!inBuild&&(path.startsWith('/assets/')||path.startsWith('/fonts/')||path.startsWith('/brand/'))){
      return res.writeHead(404).end()
    }
    const target=inBuild?asset:indexOut
    const file=Bun.file(target)
    const contentType=target.endsWith('.txt')?'text/plain; charset=utf-8':file.type
    res.writeHead(200,{'Content-Type':contentType,'Cache-Control':'no-store'})
    res.end(Buffer.from(await file.arrayBuffer()))
  }).listen(5173,'127.0.0.1',()=>console.log('http://127.0.0.1:5173'))
}
