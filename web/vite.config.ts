import {createHash} from 'node:crypto'
import {readFileSync} from 'node:fs'
import {lstat, readdir, readFile, utimes, writeFile} from 'node:fs/promises'
import {join, posix, resolve} from 'node:path'
import {brotliCompressSync, brotliDecompressSync, constants as zlibConstants, gunzipSync, gzipSync} from 'node:zlib'
import {appleCallback} from './callback'
import {bundleLicenseBanner} from './src/notices'
import {defineConfig, type Plugin} from 'vite'

const target='http://127.0.0.1:8080'
const firstPaintJsGzipLimit=300_000
const firstPaintJsGzipWarn=270_000
const fixedPublicStatic=['theme.js','tokens.css','app.css','fonts/fonts.css'] as const
const publicAssetURL=(rel:string)=>new URL('./public/'+rel.replace(/^\/+/,''),import.meta.url)
const publicAssetDigest8=(rel:string)=>createHash('sha256').update(readFileSync(publicAssetURL(rel))).digest('hex').slice(0,8)
const fontNoticeVersion=publicAssetDigest8('fonts/NOTICE.txt')
const fontOflVersion=publicAssetDigest8('fonts/OFL.txt')
const fontNoticeHref=`/fonts/NOTICE.txt?v=${fontNoticeVersion}`
const fontOflHref=`/fonts/OFL.txt?v=${fontOflVersion}`
type BuiltChunkInfo={fileName:string;name:string;isEntry:boolean;facadeModuleId:string|null;imports:string[]}
type AssetSize={raw:number;gz:number;br:number}
const needsRuntimeLicenseBanner=(chunk:{isEntry:boolean;moduleIds:readonly string[]})=>
  chunk.isEntry||chunk.moduleIds.some(m=>/node_modules[\\/](react|react-dom|scheduler)[\\/]/.test(m))
function extractLocalRefs(html:string,tag:'script'|'link',relFilter?:string):string[]{
  const refs:string[]=[]
  const re=new RegExp(`<${tag}\\b([^>]*)>`,'gi')
  for(const match of html.matchAll(re)){
    const attrs=match[1]||''
    if(relFilter){
      const rel=attrs.match(/\brel\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s>]+))/i)
      const relVal=(rel?.[1]??rel?.[2]??rel?.[3]??'').trim().toLowerCase()
      if(!relVal.split(/\s+/).includes(relFilter))continue
    }
    const attrName=tag==='script'?'src':'href'
    const ref=attrs.match(new RegExp(`\\b${attrName}\\s*=\\s*(?:"([^"]*)"|'([^']*)'|([^\\s>]+))`,'i'))
    const raw=(ref?.[1]??ref?.[2]??ref?.[3]??'').trim()
    if(!raw.startsWith('/')||raw.startsWith('//'))continue
    const clean=raw.split(/[?#]/,1)[0].replace(/^\/+/,'')
    if(clean&&!clean.includes('..'))refs.push(clean)
  }
  return refs
}
function staticPrecompressAndBudgetPlugin():Plugin{
  let outDir=resolve('dist')
  const chunks=new Map<string,BuiltChunkInfo>()
  const builtStaticAssets=new Set<string>()
  return {
    name:'drive-static-precompress-and-budget',
    apply:'build',
    enforce:'post',
    configResolved(config){
      outDir=resolve(config.root,config.build.outDir)
    },
    generateBundle(_options,bundle){
      chunks.clear()
      builtStaticAssets.clear()
      for(const item of Object.values(bundle)){
        if(/^assets\/[a-zA-Z0-9_-]+\.(js|css)$/.test(item.fileName)){
          builtStaticAssets.add(item.fileName)
        }
        if(item.type==='chunk'){
          chunks.set(item.fileName,{
            fileName:item.fileName,
            name:item.name||'',
            isEntry:Boolean(item.isEntry),
            facadeModuleId:item.facadeModuleId??null,
            imports:Array.isArray(item.imports)?[...item.imports]:[]
          })
        }
      }
    },
    async closeBundle(error){
      if(error||chunks.size===0)return
      const html=await readFile(join(outDir,'index.html'),'utf8')
      const entryScripts=extractLocalRefs(html,'script')
      const entryPreloads=extractLocalRefs(html,'link','modulepreload')
      const entryStyles=extractLocalRefs(html,'link','stylesheet')
      if(!entryScripts.includes('theme.js'))throw Error('Missing /theme.js script reference in built index.html')
      const targets=new Set<string>([...builtStaticAssets,...fixedPublicStatic])
      for(const ref of [...entryScripts,...entryPreloads,...entryStyles]){
        if(/\.(js|css)$/.test(ref))targets.add(ref)
      }
      const metrics=new Map<string,AssetSize>()
      let gzWritten=0,brWritten=0
      for(const rel of [...targets].sort()){
        if(!/\.(js|css)$/.test(rel))continue
        const full=join(outDir,rel)
        const st=await lstat(full)
        if(!st.isFile()||st.isSymbolicLink()){
          throw Error(`Unexpected static asset for pre-compression: ${rel}`)
        }
        const raw=await readFile(full)
        if(raw.length===0){
          throw Error(`Empty static asset for pre-compression: ${rel}`)
        }
        const gz=gzipSync(raw,{level:9})
        if(!gunzipSync(gz).equals(raw))throw Error(`Gzip round-trip mismatch: ${rel}`)
        const br=brotliCompressSync(raw,{
          params:{
            [zlibConstants.BROTLI_PARAM_QUALITY]:11,
            [zlibConstants.BROTLI_PARAM_MODE]:zlibConstants.BROTLI_MODE_TEXT,
            [zlibConstants.BROTLI_PARAM_SIZE_HINT]:raw.length
          }
        })
        if(!brotliDecompressSync(br).equals(raw))throw Error(`Brotli round-trip mismatch: ${rel}`)
        if(gz.length<raw.length){
          await writeFile(full+'.gz',gz)
          await utimes(full+'.gz',st.atime,st.mtime)
          gzWritten++
        }
        if(br.length<raw.length){
          await writeFile(full+'.br',br)
          await utimes(full+'.br',st.atime,st.mtime)
          brWritten++
        }
        metrics.set(rel,{raw:raw.length,gz:gz.length,br:br.length})
      }
      const entryChunk=[...chunks.values()].find(c=>c.isEntry)
      if(!entryChunk)throw Error('Missing entry JS chunk for first-paint budget check')
      const findRouteChunk=(route:'auth'|'drive'|'media'|'admin'|'pages')=>{
        const suffix=`/src/${route}.ts`
        for(const c of chunks.values()){
          if(c.facadeModuleId&&c.facadeModuleId.replaceAll('\\','/').endsWith(suffix))return c.fileName
        }
        for(const c of chunks.values()){
          if(c.name===route)return c.fileName
        }
        throw Error(`Missing expected route chunk for build check: ${route}`)
      }
      const resolveDep=(fromRel:string,dep:string)=>{
        if(chunks.has(dep))return dep
        return posix.normalize(dep.startsWith('/')?dep.slice(1):posix.join(posix.dirname(fromRel),dep))
      }
      const collectJs=(roots:readonly string[])=>{
        const seen=new Set<string>()
        const queue=[...roots]
        while(queue.length){
          const rel=queue.shift()!
          if(!rel.endsWith('.js')||seen.has(rel))continue
          seen.add(rel)
          const info=chunks.get(rel)
          if(info){
            for(const dep of info.imports)queue.push(resolveDep(rel,dep))
          }
        }
        return [...seen].sort()
      }
      const sum=(list:readonly string[])=>{
        let raw=0,gz=0,br=0
        for(const rel of list){
          const m=metrics.get(rel)
          if(!m)throw Error(`Missing size metric for ${rel}`)
          raw+=m.raw;gz+=m.gz;br+=m.br
        }
        return {raw,gz,br}
      }
      const entryJsRoots=[...new Set([...entryScripts,...entryPreloads,entryChunk.fileName].filter(f=>f.endsWith('.js')))]
      const budgets:[string,string[],boolean][]=[
        ['login',collectJs([...entryJsRoots,findRouteChunk('auth')]),true],
        ['files',collectJs([...entryJsRoots,findRouteChunk('drive')]),true],
        ['public',collectJs([...entryJsRoots,findRouteChunk('media')]),true],
        ['admin',collectJs([...entryJsRoots,findRouteChunk('admin')]),false]
      ]
      const cssList=[...new Set(entryStyles.filter(f=>f.endsWith('.css')))].sort()
      if(cssList.length===0)throw Error('Missing entry CSS references in built index.html')
      console.log(`[web-precompress] generated .gz (${gzWritten}/${metrics.size}) and .br (${brWritten}/${metrics.size}) for static JS/CSS; originals intact; index.html & fonts/*.woff2 untouched`)
      for(const [label,list,enforced] of budgets){
        const total=sum(list)
        const suffix=enforced?`/ ${firstPaintJsGzipLimit} B`:'(UQ-08 separate, not gated)'
        console.log(`[web-budget] ${label} JS (${list.length} files): raw=${total.raw} B, gzip9=${total.gz} B ${suffix}, br11=${total.br} B (info only) [${list.join(', ')}]`)
        if(enforced&&total.gz>firstPaintJsGzipLimit){
          throw Error(`First-paint JS gzip budget exceeded for ${label}: ${total.gz} B > ${firstPaintJsGzipLimit} B`)
        }
        if(enforced&&total.gz>=firstPaintJsGzipWarn){
          console.warn(`[web-budget] warning: ${label} first-paint JS gzip ${total.gz} B is approaching ${firstPaintJsGzipLimit} B`)
        }
      }
      const cssTotal=sum(cssList)
      console.log(`[web-budget] entry CSS (${cssList.length} files, separate): raw=${cssTotal.raw} B, gzip9=${cssTotal.gz} B, br11=${cssTotal.br} B [${cssList.join(', ')}]`)

      // D43 font slices & standalone license integrity verification
      const fontsCss=await readFile(join(outDir,'fonts/fonts.css'),'utf8')
      if(/\bSource\b/.test(fontsCss))throw Error('Unexpected reserved font name Source in fonts/fonts.css')
      if(!fontsCss.includes('"YZ Round UI"')||!/font-display\s*:\s*swap\b/i.test(fontsCss))throw Error('fonts/fonts.css missing expected YZ Round UI or font-display: swap')
      const fontRefs=new Set<string>()
      for(const m of fontsCss.matchAll(/url\(\s*['"]?([^)'"\s]+)['"]?\s*\)/gi)){
        const rawRef=(m[1]||'').split(/[?#]/,1)[0]
        const norm=posix.normalize(rawRef.startsWith('/')?rawRef.slice(1):posix.join('fonts',rawRef))
        if(!norm.startsWith('fonts/')||!norm.endsWith('.woff2')||norm.includes('..')){
          throw Error(`Unexpected font slice URL in fonts/fonts.css: ${rawRef}`)
        }
        fontRefs.add(norm)
      }
      const distFontDir=join(outDir,'fonts')
      const actualWoff2=new Set<string>()
      for(const name of await readdir(distFontDir)){
        if(!name.endsWith('.woff2'))continue
        actualWoff2.add(`fonts/${name}`)
      }
      if(fontRefs.size===0||fontRefs.size!==actualWoff2.size){
        throw Error(`Font slice mismatch between fonts.css (${fontRefs.size}) and dist/fonts/*.woff2 (${actualWoff2.size})`)
      }
      for(const rel of [...fontRefs].sort()){
        if(!actualWoff2.has(rel))throw Error(`Font slice referenced in fonts.css missing from dist: ${rel}`)
        const fp=join(outDir,rel)
        const st=await lstat(fp)
        if(!st.isFile()||st.isSymbolicLink())throw Error(`Invalid font slice file in dist: ${rel}`)
        const [builtBytes,srcBytes]=await Promise.all([readFile(fp),readFile(publicAssetURL(rel))])
        if(builtBytes.length<4||builtBytes.subarray(0,4).toString('ascii')!=='wOF2'){
          throw Error(`Invalid WOFF2 magic in ${rel}`)
        }
        if(!builtBytes.equals(srcBytes))throw Error(`Built font slice differs from web/public: ${rel}`)
      }
      for(const licRel of ['fonts/NOTICE.txt','fonts/OFL.txt'] as const){
        const lp=join(outDir,licRel)
        const st=await lstat(lp)
        if(!st.isFile()||st.isSymbolicLink())throw Error(`Invalid font license file in dist: ${licRel}`)
        const [builtBytes,srcBytes]=await Promise.all([readFile(lp),readFile(publicAssetURL(licRel))])
        if(builtBytes.length===0||!builtBytes.equals(srcBytes))throw Error(`Built font license differs from web/public: ${licRel}`)
        const text=builtBytes.toString('utf8')
        if(licRel==='fonts/NOTICE.txt'&&/\bSource\b/.test(text))throw Error('Unexpected reserved font name Source in fonts/NOTICE.txt')
        if(licRel==='fonts/OFL.txt'&&!text.includes('SIL OPEN FONT LICENSE Version 1.1'))throw Error('fonts/OFL.txt missing SIL OFL 1.1 text')
      }
      const entryText=await readFile(join(outDir,entryChunk.fileName),'utf8')
      if(!entryText.includes(bundleLicenseBanner))throw Error(`Entry chunk ${entryChunk.fileName} missing bundled runtime license banner`)
      const pagesChunk=findRouteChunk('pages')
      const pagesText=await readFile(join(outDir,pagesChunk),'utf8')
      if(!pagesText.includes(fontNoticeHref)||!pagesText.includes(fontOflHref)){
        throw Error(`Pages chunk ${pagesChunk} missing versioned font license links`)
      }
      console.log(`[web-fonts-license] verified ${fontRefs.size}/${actualWoff2.size} fonts.css <-> .woff2 slices (wOF2, 1-to-1), NOTICE.txt (${fontNoticeVersion}) & OFL.txt (${fontOflVersion}) match public/, runtime MIT banner & versioned About links intact`)
    }
  }
}
export default defineConfig({
  define:{
    __DRIVE_FONT_NOTICE_HREF__:JSON.stringify(fontNoticeHref),
    __DRIVE_FONT_OFL_HREF__:JSON.stringify(fontOflHref)
  },
  plugins:[{name:'drive-form-post',configureServer(server){
    server.middlewares.use(async(req,res,next)=>{
      const rawUrl=req.url||''
      if((req.method==='GET'||req.method==='HEAD')&&(rawUrl==='/setup'||rawUrl.startsWith('/setup?')||rawUrl.startsWith('/setup/'))){
        try{
          const up=await fetch(target+rawUrl,{method:req.method,redirect:'manual'})
          if(up.status===200&&up.headers.get('x-accel-redirect')==='/_internal/index.html'){
            const html=await server.transformIndexHtml(rawUrl,await readFile('index.html','utf8'))
            res.statusCode=200
            res.setHeader('Content-Type','text/html; charset=utf-8')
            res.setHeader('Cache-Control','private, no-store')
            res.end(req.method==='HEAD'?undefined:html)
            return
          }
          res.statusCode=up.status
          const ct=up.headers.get('content-type')
          if(ct)res.setHeader('Content-Type',ct)
          res.setHeader('Cache-Control','private, no-store')
          res.end(req.method==='HEAD'?undefined:await up.text())
          return
        }catch{
          res.statusCode=502
          res.end('Bad Gateway')
          return
        }
      }
      if(!appleCallback(req,res,async()=>server.transformIndexHtml('/',await readFile('index.html','utf8'))))next()
    })
  }},{
    name:'drive-runtime-license-banner',
    apply:'build',
    enforce:'post',
    augmentChunkHash(chunk){
      if(needsRuntimeLicenseBanner(chunk))return bundleLicenseBanner
    },
    generateBundle(_options,bundle){
      for(const item of Object.values(bundle)){
        if(item.type==='chunk'&&needsRuntimeLicenseBanner(item)&&!item.code.includes(bundleLicenseBanner)){
          item.code=bundleLicenseBanner+'\n'+item.code
        }
      }
    }
  },{
    name:'drive-public-asset-version',
    apply:'build',
    transformIndexHtml:{
      order:'post',
      async handler(html){
        const versioned=['/theme.js','/fonts/fonts.css','/tokens.css','/app.css']
        let out=html
        for(const p of versioned){
          const v=createHash('sha256').update(await readFile(new URL('./public'+p,import.meta.url))).digest('hex').slice(0,8)
          const from=`"${p}"`
          if(!out.includes(from))throw Error(`Missing expected public asset reference in index.html: ${p}`)
          out=out.replaceAll(from,`"${p}?v=${v}"`)
        }
        return out
      }
    }
  },staticPrecompressAndBudgetPlugin()],
  server:{
    strictPort:true,
    proxy:{
      '/d/':{target,changeOrigin:true},
      '/api/upload/tus':{target,changeOrigin:true},
      '/api/v1/':{
        target,changeOrigin:true,
        bypass(req){
          if(/^\/api\/v1\/auth\/(oauth2|oidc|wechat|wechat-in|qq|alipay)\/callback\?/.test(req.url||'') &&
            req.headers.accept?.includes('text/html'))return '/index.html'
        }
      }
    }
  },
  build:{target:'safari16'}
})
