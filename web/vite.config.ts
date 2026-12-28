import {createHash} from 'node:crypto'
import {appleCallback} from './callback'
import {bundleLicenseBanner} from './src/notices'
import {readFile} from 'node:fs/promises'
import {defineConfig} from 'vite'

const target='http://127.0.0.1:8080'
const needsRuntimeLicenseBanner=(chunk:{isEntry:boolean;moduleIds:readonly string[]})=>
  chunk.isEntry||chunk.moduleIds.some(m=>/node_modules[\\/](react|react-dom|scheduler)[\\/]/.test(m))
export default defineConfig({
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
  }],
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
