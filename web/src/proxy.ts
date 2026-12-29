// SPDX-License-Identifier: AGPL-3.0-only
import {ApiError, response, type Data} from './api'
import {btn, card, copyStrict, div, facts, h, hint, message, retry, row, t, title} from './ui'

type CheckState='pass'|'fail'|'unknown'
type CheckResult={name:string; state:CheckState; detail:string; extra?:Data}
export type ProxyDiagSummary={failCount:number; failedNames:string[]}

const bodyProbeBytes=(1<<20)+(64<<10) // 1 MiB + 64 KiB, exceeds Nginx 1 MB default
const pathProbeSample='测试 100%#?'

const stateLabels:Record<CheckState,string>={
 pass:'✓ 通过|✓ Pass|✓ 合格',
 fail:'✕ 失败|✕ Fail|✕ 失敗',
 unknown:'? 无法判断|? Inconclusive|? 判定不可'
}

const proxySnippets:Record<string,string>={
 Nginx:`# Root-path same-origin layout: static UI from Actions web.tar.gz + backend on 127.0.0.1:8080
# Put proxy directives in server {} (none of the API locations override proxy_set_header)
root /usr/share/nginx/html;
index index.html;

proxy_http_version 1.1;
proxy_redirect off;
client_max_body_size 0;
proxy_request_buffering off;
proxy_buffering off;
proxy_max_temp_file_size 0;
gzip off;
proxy_read_timeout 3600s;
proxy_send_timeout 3600s;
client_body_timeout 3600s;
send_timeout 3600s;
proxy_set_header Host $http_host;
proxy_set_header X-Forwarded-For $remote_addr;
proxy_set_header X-Forwarded-Proto $scheme;
proxy_set_header X-Forwarded-Host $http_host;
proxy_set_header Forwarded "";
proxy_set_header X-Real-IP "";
# Set DRIVE_TRUST_LOCAL_PROXY=1 on drive ONLY when port 8080 is unpublished on loopback and exclusively fronted by this overwriting proxy.
# client_body_temp_path /mnt/hdd/proxy-tmp/nginx; # Must be on HDD outside BULK_DIR

# Gate public /setup through drive so missing/wrong tokens and post-install return real HTTP 404.
location = /_internal/index.html { internal; alias /usr/share/nginx/html/index.html; add_header Cache-Control "private, no-store" always; }
location = /setup                { proxy_pass http://127.0.0.1:8080; }
location ^~ /setup/              { proxy_pass http://127.0.0.1:8080; }

# Keep proxy_pass without a trailing slash so paths, methods (OPTIONS/POST/HEAD/PATCH/DELETE),
# and Location / Tus-* / Upload-* headers pass through intact.
location = /api/upload/tus   { proxy_pass http://127.0.0.1:8080; }
location ^~ /api/upload/tus/ { proxy_pass http://127.0.0.1:8080; }
location ^~ /api/v1/         { proxy_pass http://127.0.0.1:8080; }
location ^~ /d/              { proxy_pass http://127.0.0.1:8080; }
location ^~ /api/            { return 404; }
location ^~ /assets/         { gzip_static on; gzip_vary on; gzip_proxied any; add_header Cache-Control "public, max-age=31536000, immutable"; try_files $uri =404; }
location = /theme.js         { gzip_static on; gzip_vary on; gzip_proxied any; add_header Cache-Control "public, no-cache"; try_files $uri =404; }
location = /tokens.css       { gzip_static on; gzip_vary on; gzip_proxied any; add_header Cache-Control "public, no-cache"; try_files $uri =404; }
location = /app.css          { gzip_static on; gzip_vary on; gzip_proxied any; add_header Cache-Control "public, no-cache"; try_files $uri =404; }
location = /fonts/fonts.css  { gzip_static on; gzip_vary on; gzip_proxied any; add_header Cache-Control "public, no-cache"; try_files $uri =404; }
location ^~ /brand/          { add_header Cache-Control "public, no-cache"; try_files $uri =404; }
location ^~ /fonts/          { charset utf-8; add_header Cache-Control "no-store"; try_files $uri =404; }
location = /index.html       { add_header Cache-Control "private, no-store" always; try_files $uri =404; }
location /                   { add_header Cache-Control "no-store"; try_files $uri $uri/ /index.html; }`,
 'Apache httpd':`# Forward /api/v1, /api/upload/tus, and /d with nocanon before any SPA fallback
ProxyPass /api/upload/tus http://127.0.0.1:8080/api/upload/tus nocanon
ProxyPass /api/v1 http://127.0.0.1:8080/api/v1 nocanon
ProxyPass /d http://127.0.0.1:8080/d nocanon
LimitRequestBody 0
ProxyPreserveHost On
SetEnv proxy-sendchunked 1
SetEnv no-gzip 1
ProxyTimeout 3600
RequestHeader set X-Forwarded-Proto "expr=%{REQUEST_SCHEME}"
RequestHeader set X-Forwarded-Host "expr=%{HTTP_HOST}"
# Exclude /api/ and /d/ from FallbackResource /index.html.
# Allow OPTIONS/POST/HEAD/PATCH/DELETE and do not strip Location, Tus-*, Upload-* headers.
# Set TMPDIR to an HDD directory outside BULK_DIR in the service unit.`,
 Caddy:`@backend path /api/v1/* /api/upload/tus /api/upload/tus/* /d/*
handle @backend {
  reverse_proxy 127.0.0.1:8080 {
    flush_interval -1
    transport http {
      read_timeout 1h
      write_timeout 1h
    }
  }
}
handle /api/* {
  respond 404
}
handle {
  root * /usr/share/nginx/html
  try_files {path} /index.html
  file_server
}
# Do not enable encode/compression or strip Location, Tus-*, Upload-* headers.`
}

async function sha256Hex(buf:ArrayBuffer):Promise<string|null>{
 if(!globalThis.crypto?.subtle)return null
 const digest=await crypto.subtle.digest('SHA-256',buf)
 return Array.from(new Uint8Array(digest),b=>b.toString(16).padStart(2,'0')).join('')
}

async function probeAll(basePath:string,headers:Record<string,string>,signal:AbortSignal):Promise<CheckResult[]>{
 const out:CheckResult[]=[]

 // 1. Forwarded headers, HTTPS & origin
 try{
  const r=await response(basePath+'?check=headers','GET',undefined,{...headers},signal)
  const d=await r.json() as Data
  const isLocal=location.hostname==='127.0.0.1'||location.hostname==='localhost'
  const httpsOK=location.protocol==='https:'
  const originMatch=!d.expectedOrigin||d.expectedOrigin===location.origin
  let state:CheckState='pass'
  let detail=t('HTTPS 与同源检查通过。|HTTPS and same-origin checks passed.|HTTPSと同一オリジン確認に合格しました。')
  if(d.forwardedForInvalid){
   state='unknown'
   detail=t('来自受信回环代理的 X-Forwarded-For 含多个值或格式异常，已安全回退为直连地址；请在代理层使用 $remote_addr 覆盖而非追加。|X-Forwarded-For from the trusted local proxy had multiple values or invalid syntax and fell back to direct peer; configure the proxy to overwrite with $remote_addr instead of appending.|信頼済みローカルプロキシからの X-Forwarded-For が複数または不正のため直接接続元へフォールバックしました。$remote_addr で上書き設定してください。')
  }else if(d.ambiguousForwarded){
   state='unknown'
   detail=t('检测到多个 X-Forwarded-Proto 或 X-Forwarded-Host 值，无法判断代理头；请在代理层覆盖而非追加。|Multiple X-Forwarded-Proto/Host values detected; configure the proxy to overwrite rather than append.|複数の転送ヘッダーが検出され判定できません。プロキシで上書き設定してください。')
  }else if(!originMatch){
   state='fail'
   detail=t('当前访问源与后端预期源不一致，写请求将被拒绝。|Browser origin does not match expected server origin; write requests will fail.|アクセス元オリジンがサーバー想定と一致しません。')
  }else if(d.hasForwarded&&!d.trustedProxyConfigured){
   state='unknown'
   detail=t('检测到代理转发头，但当前服务未启用站内回环代理信任（DRIVE_TRUST_LOCAL_PROXY=1）；来源 IP 暂按直连地址计算。|Forwarded headers detected, but in-stack local proxy trust (DRIVE_TRUST_LOCAL_PROXY=1) is disabled; client IP uses direct peer.|転送ヘッダーを検出しましたが内部ローカルプロキシ信頼（DRIVE_TRUST_LOCAL_PROXY=1）が無効のため直接接続元を使用します。')
  }else if(d.hasForwarded&&d.trustedProxyConfigured&&!d.clientIpFromProxy){
   state='unknown'
   detail=t('已启用站内回环代理信任（仅限 127.0.0.1/::1），但当前请求并非经受信回环代理携带单一规范化 X-Forwarded-For，来源 IP 仍按直连地址计算（外部代理白名单待 ADR 0009 签批）。|In-stack loopback proxy trust (127.0.0.1/::1 only) is enabled, but this request did not arrive from a trusted loopback peer with a single normalized X-Forwarded-For; client IP still uses direct peer (external proxy CIDRs require ADR 0009).|内部ループバック代理信頼（127.0.0.1/::1 のみ）は有効ですが、信頼済みループバック経由の単一正規化 X-Forwarded-For ではないため直接接続元を使用します（外部代理CIDRは ADR 0009 待ち）。')
  }else if(!httpsOK&&!isLocal){
   state='fail'
   detail=t('非本机访问未使用 HTTPS，会话与凭据存在泄露风险。|Non-local access is not using HTTPS.|ローカル以外でHTTPSが使用されていません。')
  }else if(!httpsOK&&isLocal){
   state='unknown'
   detail=d.clientIpFromProxy
    ?t('已通过站内回环代理识别单一规范化来源 IP；当前为本机回环 HTTP 连接，对外提供服务时须在反向代理启用 HTTPS（外部代理与域名规则待 ADR 0009 签批）。|Single normalized client IP from the in-stack loopback proxy is active; local loopback HTTP detected, so enable HTTPS on the reverse proxy for external access (external origin & proxy CIDRs await ADR 0009).|内部ループバック代理の単一正規化送信元IPを採用中です。ローカルHTTP接続のため外部公開時はHTTPSを有効にしてください（外部代理・ドメイン規則は ADR 0009 待ち）。')
    :t('当前为本机回环 HTTP 开发连接，对外提供服务时须在反向代理启用 HTTPS。|Local loopback HTTP detected. Enable HTTPS on the reverse proxy for external access.|ローカルHTTP接続です。外部公開時はリバースプロキシでHTTPSを有効にしてください。')
  }
  out.push({
   name:'HTTPS、来源与转发头|HTTPS, origin and forwarded headers|HTTPS・オリジン・転送ヘッダー',
   state,detail,
   extra:{
    clientIp:d.clientIp||d.remoteAddr||'—',
    remoteAddr:d.remoteAddr||'—',
    trustedProxyScope:d.trustedProxyScope||(d.trustedProxyConfigured?'local_loopback_only':'none'),
    clientIpFromProxy:!!d.clientIpFromProxy,
    host:d.host||'—',
    expectedOrigin:d.expectedOrigin||'—',
    forwardedFor:d.forwardedFor||'—',
    forwardedProto:d.forwardedProto||'—',
    forwardedHost:d.forwardedHost||'—'
   }
  })
 }catch(e){
  if(signal.aborted)throw e
  out.push({name:'HTTPS、来源与转发头|HTTPS, origin and forwarded headers|HTTPS・オリジン・転送ヘッダー',state:'fail',detail:message(e)})
 }

 // 2. No proxy caching
 try{
  const a=await (await response(basePath+'?check=cache','GET',undefined,{...headers},signal)).json() as Data
  const b=await (await response(basePath+'?check=cache','GET',undefined,{...headers},signal)).json() as Data
  const ok=!!a.nonce&&!!b.nonce&&a.nonce!==b.nonce
  out.push({
   name:'接口防缓存|API no-cache|APIキャッシュ無効',
   state:ok?'pass':'fail',
   detail:t(ok?'两次请求返回不同随机值，未发现接口响应被缓存。|Distinct nonces returned; API responses are not cached.|異なるノンスを確認しました。キャッシュされていません。':'两次请求返回相同随机值，代理可能缓存了接口响应。|Identical nonces returned; proxy may be caching API responses.|同一ノンスが返されました。代理キャッシュを無効にしてください。')
  })
 }catch(e){
  if(signal.aborted)throw e
  out.push({name:'接口防缓存|API no-cache|APIキャッシュ無効',state:'fail',detail:message(e)})
 }

 // 3. Range, strong ETag & no compression
 try{
  const r=await response(basePath+'?check=range','GET',undefined,{...headers,Range:'bytes=16-47'},signal)
  const buf=new Uint8Array(await r.arrayBuffer())
  const cr=r.headers.get('Content-Range')||''
  const etag=r.headers.get('ETag')||''
  const enc=r.headers.get('Content-Encoding')||''
  let bytesOK=buf.byteLength===32
  for(let i=0;bytesOK&&i<32;i++)if(buf[i]!==(((i+16)*31+17)&0xff))bytesOK=false
  const ok=r.status===206&&cr==='bytes 16-47/4096'&&etag==='"diag-range-v1"'&&!enc&&bytesOK
  out.push({
   name:'Range、ETag 与禁止压缩|Range, ETag and no compression|Range・ETag・非圧縮',
   state:ok?'pass':'fail',
   detail:ok
    ?t('206 分段、强 ETag 与原始内容均原样透传。|206 partial content, strong ETag and bytes passed through intact.|206部分応答・ETag・内容がそのまま通過しました。')
    :t('分段或响应头异常|Unexpected Range/ETag/compression behavior|Rangeまたはヘッダーが異常です')+' (HTTP '+r.status+', Range='+cr+', ETag='+etag+(enc?', Encoding='+enc:'')+')'
  })
 }catch(e){
  if(signal.aborted)throw e
  out.push({name:'Range、ETag 与禁止压缩|Range, ETag and no compression|Range・ETag・非圧縮',state:'fail',detail:message(e)})
 }

 // 4. Special-character path passthrough
 try{
  const r=await response(basePath+'/path/'+encodeURIComponent(pathProbeSample),'GET',undefined,{...headers},signal)
  const d=await r.json() as Data
  const ok=d.received===pathProbeSample
  out.push({
   name:'特殊字符路径透传|Special-character path passthrough|特殊文字パス透過',
   state:ok?'pass':'fail',
   detail:t(ok?'中文、空格与百分号编码路径原样到达后端。|UTF-8, spaces and percent-encoded characters arrived intact.|日本語・空白・パーセント記号パスが正常に到達しました。':'代理改写了特殊字符路径，可能影响直链与文件名。|Proxy altered encoded path characters.|プロキシがパスを改変した可能性があります。')
  })
 }catch(e){
  if(signal.aborted)throw e
  out.push({name:'特殊字符路径透传|Special-character path passthrough|特殊文字パス透過',state:'fail',detail:message(e)})
 }

 // 5. Request body > 1 MiB integrity + honest request-buffering note
 try{
  const buf=new ArrayBuffer(bodyProbeBytes)
  const view=new Uint8Array(buf)
  for(let i=0;i<bodyProbeBytes;i++)view[i]=(i*131+7)&0xff
  const expectedHash=await sha256Hex(buf)
  const r=await response(basePath+'?check=body','POST',new Blob([buf],{type:'application/octet-stream'}),{...headers,'Content-Type':'application/octet-stream'},signal)
  const d=await r.json() as Data
  const lenOK=d.received===bodyProbeBytes
  const hashOK=!expectedHash||d.sha256===expectedHash
  const state:CheckState=!lenOK||!hashOK?'fail':!expectedHash?'unknown':'pass'
  const detail=!lenOK||!hashOK
   ?t('大于 1 MiB 的测试请求体长度或哈希不匹配。|1.06 MiB test body size or SHA-256 mismatch.|1 MiB超テスト本体の長さまたはハッシュが一致しません。')
   :!expectedHash
    ?t('1.06 MiB 长度匹配，但当前非安全上下文无法在浏览器端核对 SHA-256。|1.06 MiB length matched, but browser crypto.subtle is unavailable to verify SHA-256.|1.06 MiB長は一致しましたが、ブラウザでSHA-256を検証できません。')
    :t('1.06 MiB 请求体完整通过且 SHA-256 一致（Apache 默认 1 GiB 上限须另行核对配置）。|1.06 MiB body passed with matching SHA-256 (verify Apache 1 GiB limit separately).|1.06 MiB本体がSHA-256一致で通過しました（Apacheの1 GiB上限は別途確認）。')
  out.push({name:'请求体上限与完整性（> 1 MiB）|Request body (> 1 MiB) integrity|リクエスト本体上限と整合性',state,detail})
 }catch(e){
  if(signal.aborted)throw e
  const detail=e instanceof ApiError&&e.status===413
   ?t('请求体被拒绝（413），请将代理请求体上限设为不限（如 client_max_body_size 0）。|Request rejected with 413. Set proxy body limit to unlimited (e.g. client_max_body_size 0).|413で拒否されました。プロキシの上限を無制限にしてください。')
   :message(e)
  out.push({name:'请求体上限与完整性（> 1 MiB）|Request body (> 1 MiB) integrity|リクエスト本体上限と整合性',state:'fail',detail})
 }
 out.push({
  name:'请求缓冲检测|Request buffering|リクエストバッファリング',
  state:'unknown',
  detail:t('本地或高速网络下无法仅靠短探测判断是否落盘缓冲，请按参考配置关闭请求缓冲并将临时目录指向 HDD。|Cannot reliably distinguish request buffering on fast links; verify buffering is disabled and temp paths point to HDD.|高速回線では判定できません。設定でバッファ無効化とHDD一時領域を確認してください。')
 })

 // 6. Response streaming / buffering
 try{
  const started=performance.now()
  const r=await response(basePath+'?check=stream','GET',undefined,{...headers},signal)
  const reader=r.body?.getReader()
  if(!reader){
   out.push({name:'响应流式透传（反缓冲）|Response streaming (no buffering)|レスポンス逐次送信',state:'unknown',detail:t('当前浏览器不支持读取流式分块时间。|Streaming reader unavailable in this browser.|このブラウザではストリーム読み取りに対応していません。')})
  }else{
   const marks:number[]=[]
   const dec=new TextDecoder()
   let text=''
   const onAbortStream=()=>{void reader.cancel().catch(()=>{})}
   signal.addEventListener('abort',onAbortStream,{once:true})
   try{
    while(true){
     const {done,value}=await reader.read()
     if(done)break
     text+=dec.decode(value,{stream:true})
     while(text.includes('\n')){
      const idx=text.indexOf('\n')
      if(text.slice(0,idx).startsWith('chunk-'))marks.push(performance.now())
      text=text.slice(idx+1)
     }
    }
   }finally{
    signal.removeEventListener('abort',onAbortStream)
   }
   const total=performance.now()-started
   const spread=marks.length>=2?marks[marks.length-1]-marks[0]:0
   let state:CheckState='unknown'
   let detail=t('未能收齐足够流式分块，无法判断响应缓冲。|Insufficient stream chunks to judge response buffering.|チャンク不足のため判定できません。')
   if(marks.length>=3&&spread>=450){
    state='pass'
    detail=t('流式分块按预期间隔逐段到达，未发现响应整包缓冲。|Streamed chunks arrived incrementally without full buffering.|チャンクが間隔どおり到着し、一括バッファリングはありません。')+' ('+Math.round(spread)+' ms)'
   }else if(marks.length>=3&&total>=500&&spread<120){
    state='fail'
    detail=t('所有分块在末尾集中到达，代理可能开启了响应缓冲（如 proxy_buffering on）。|All chunks arrived in one burst at the end; response buffering may be enabled.|全チャンクが末尾で一括到着しました。proxy_buffering 等を確認してください。')+' ('+Math.round(spread)+' ms)'
   }
   out.push({name:'响应流式透传（反缓冲）|Response streaming (no buffering)|レスポンス逐次送信',state,detail})
  }
 }catch(e){
  if(signal.aborted)throw e
  out.push({name:'响应流式透传（反缓冲）|Response streaming (no buffering)|レスポンス逐次送信',state:'fail',detail:message(e)})
 }

 // 7. tus upload route & response headers
 try{
  const r=await response('/api/upload/tus','OPTIONS',undefined,{},signal)
  const ver=r.headers.get('Tus-Resumable')||''
  const alg=r.headers.get('Tus-Checksum-Algorithm')||''
  const ext=r.headers.get('Tus-Extension')||''
  const ok=r.status===204&&ver==='1.0.0'&&alg.split(',').map(s=>s.trim()).includes('sha1')&&ext.includes('creation')
  out.push({
   name:'tus 能力头探测（仅 OPTIONS）|tus capability headers (OPTIONS only)|tus 機能ヘッダー確認（OPTIONS のみ）',
   state:ok?'pass':'fail',
   detail:ok
    ?t('OPTIONS /api/upload/tus 返回 204，Tus-Resumable 与校验能力头原样透传（仅只读探测，未验证实际文件上传与断点续传）。|OPTIONS /api/upload/tus returned 204 with intact Tus-Resumable and checksum headers (read-only check only; actual upload and resumable continuation are not verified).|OPTIONS /api/upload/tus が 204 と Tus ヘッダーを返しました（読み取り専用確認のみで、実際のアップロードや再開は未検証です）。')
    :t('tus 路由或响应头异常|Unexpected tus route or headers|tus経路またはヘッダーが異常です')+' (HTTP '+r.status+', Tus-Resumable='+ver+', Algorithm='+alg+')'
  })
 }catch(e){
  if(signal.aborted)throw e
  out.push({name:'tus 能力头探测（仅 OPTIONS）|tus capability headers (OPTIONS only)|tus 機能ヘッダー確認（OPTIONS のみ）',state:'fail',detail:message(e)})
 }

 return out
}

export function proxyDiagnostics(basePath:string,getHeaders?:()=>Record<string,string>,onDone?:(summary:ProxyDiagSummary)=>void,outerSignal?:AbortSignal){
 const results=div()
 results.setAttribute('aria-live','polite')
 const statusLine=h('p','muted wrap')
 statusLine.setAttribute('role','status')
 statusLine.setAttribute('aria-live','polite')
 statusLine.hidden=true
 let ctrl:AbortController|null=null
 let runSeq=0
 outerSignal?.addEventListener('abort',()=>{runSeq++;ctrl?.abort();ctrl=null},{once:true})
 const runBtn:HTMLButtonElement=btn('运行代理诊断|Run proxy diagnostics|プロキシ診断を実行',()=>void run(false),'outline')
 async function run(fromRetry=false):Promise<void>{
  if(outerSignal?.aborted)return
  const hadFocusInResults=document.activeElement instanceof HTMLElement&&results.contains(document.activeElement)
  ctrl?.abort()
  ctrl=new AbortController()
  const signal=ctrl.signal
  const mySeq=++runSeq
  runBtn.setAttribute('aria-busy','true')
  statusLine.hidden=false
  statusLine.textContent=t('正在运行反向代理诊断…|Running reverse-proxy diagnostics…|リバースプロキシ診断を実行中…')
  results.replaceChildren(h('div','loading',t('正在运行反向代理诊断…|Running reverse-proxy diagnostics…|リバースプロキシ診断を実行中…')))
  try{
   const items=await probeAll(basePath,getHeaders?getHeaders():{},signal)
   if(mySeq!==runSeq||signal.aborted||outerSignal?.aborted||!results.isConnected)return
   const failed=items.filter(x=>x.state==='fail')
   const passed=items.filter(x=>x.state==='pass').length
   const unknown=items.filter(x=>x.state==='unknown').length
   onDone?.({failCount:failed.length,failedNames:failed.map(x=>x.name)})
   statusLine.hidden=false
   statusLine.textContent=t(`代理诊断完成（共 ${items.length} 项）：通过 ${passed} · 失败 ${failed.length} · 无法判断 ${unknown}|Proxy diagnostics finished (${items.length} checks): ${passed} passed · ${failed.length} failed · ${unknown} inconclusive|プロキシ診断完了（計 ${items.length} 項目）：合格 ${passed} · 失敗 ${failed.length} · 判定不可 ${unknown}`)
   results.replaceChildren(...items.map(item=>card(
    row(h('strong','wrap',t(item.name)),h('span',`stateTag ${item.state==='pass'?'ok':item.state==='fail'?'bad':'warn'} poolTag`,t(stateLabels[item.state]))),
    h('p','wrap',item.detail),
    item.extra&&facts(item.extra)
   )))
   if((fromRetry||hadFocusInResults)&&runBtn.isConnected&&!document.querySelector('dialog[open]')){
    runBtn.focus({preventScroll:true})
   }
  }catch(e){
   if(mySeq!==runSeq||signal.aborted||outerSignal?.aborted||!results.isConnected)return
   statusLine.hidden=true
   statusLine.textContent=''
   const errEl=h('p','error snapAlert wrap',message(e))
   errEl.role='alert'
   const retryBtn=btn(retry,()=>void run(true),'outline')
   results.replaceChildren(errEl,row(retryBtn))
   if((fromRetry||hadFocusInResults)&&retryBtn.isConnected&&!document.querySelector('dialog[open]')){
    retryBtn.focus({preventScroll:true})
   }
  }finally{
   if(mySeq===runSeq){
    runBtn.setAttribute('aria-busy','false')
    if(ctrl?.signal===signal)ctrl=null
   }
  }
 }

 const snippets=h('details')
 const snippetsSum=h('summary','',t('三种反向代理参考写法（Nginx / Apache / Caddy）|Reference configs (Nginx / Apache / Caddy)|リバースプロキシ参考設定（Nginx / Apache / Caddy）'))
 snippets.append(snippetsSum)
 snippets.addEventListener('keydown',e=>{
  if(e.key==='Escape'&&snippets.open){e.preventDefault();e.stopPropagation();snippets.open=false;snippetsSum.focus()}
 })
 for(const [name,code] of Object.entries(proxySnippets)){
  const cpBtn:HTMLButtonElement=btn('复制|Copy|コピー',()=>copyStrict(code,`${name} 配置片段已复制|${name} snippet copied|${name} の設定スニペットをコピーしました`,false,()=>{if(cpBtn.isConnected)cpBtn.focus({preventScroll:true})}),'end outline')
  cpBtn.setAttribute('aria-label',`${t('复制|Copy|コピー')}：${name}`)
  snippets.append(card(row(h('strong','',name),cpBtn),h('pre','wrap',code)))
 }

 const manual=h('details')
 const manualSum=h('summary','',t('须由运维手工核对的项目（无法自动判定为通过）|Operator manual checks (cannot auto-pass)|運用者による手動確認項目（自動合格不可）'))
 manual.append(manualSum)
 manual.addEventListener('keydown',e=>{
  if(e.key==='Escape'&&manual.open){e.preventDefault();e.stopPropagation();manual.open=false;manualSum.focus()}
 })
 manual.append(div(
  hint('1. 代理临时目录位于 HDD 且与 BULK_DIR 分离，未挂载时不得静默回退写入 SSD。|1. Proxy temp directories reside on HDD outside BULK_DIR and fail closed if unmounted.|1. 一時ディレクトリはBULK_DIR外のHDDに配置し、未マウント時にSSDへ書き込まないこと。'),
  hint('2. 从外部机器扫描端口，仅暴露 80/443，不得直连应用端口。|2. External port scan exposes only 80/443, never the app port directly.|2. 外部から80/443のみ公開し、アプリポートに直接接続できないこと。'),
  hint('3. 代理访问日志不记录 /s/、/d/、/invite/、/reset/、/setup 路径令牌与 Referer。|3. Proxy access logs redact tokens and Referer for /s/, /d/, /invite/, /reset/, /setup.|3. アクセスログにトークンやRefererを記録しないこと。'),
  hint('4. 撤权 ≤30 秒中断须在真实代理下实测，不可用单次诊断替代。|4. 30-second revocation cutoff requires live proxy testing; diagnostics cannot prove it.|4. 権限取消30秒以内の中断は実プロキシ環境で検証が必要です。')
 ))

 return card(
  title('反向代理诊断|Reverse-proxy diagnostics|リバースプロキシ診断'),
  hint('检查来源头、防缓存、Range/ETag、特殊路径、大请求体、流式反缓冲与 tus 路由/响应头；无法判断的项目不会显示通过。|Checks origin/forwarded headers, no-cache, Range/ETag, encoded paths, >1 MiB body, streaming and tus route/headers. Inconclusive checks never report pass.|ヘッダー、キャッシュ無効、Range/ETag、特殊パス、1 MiB超送信、逐次送信、tus経路/ヘッダーを診断します。判定不可は合格にしません。'),
  row(runBtn),
  statusLine,
  results,
  snippets,
  manual
 )
}
