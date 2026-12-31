// SPDX-License-Identifier: AGPL-3.0-only
import {ApiError,api,base,download,response,type Entry} from './api'
import {btn,card,closeText,copyStrict,date,div,h,hint,input,lang,message,modal,row,select,size,t,title,toast,retry,empty,trackIme} from './ui'
import {markdown} from './pages'

export function param(path:string,k:string,value:string){
 const url=new URL(path,location.origin)
 if(value)url.searchParams.set(k,value)
 else url.searchParams.delete(k)
 return url.pathname+url.search
}

function formatDecimalLimit(bytes:number){
 if(!Number.isFinite(bytes)||bytes<=0)return ''
 const units=['B','KB','MB','GB','TB']
 let v=bytes,i=0
 while(v>=1000&&i<units.length-1){v/=1000;i++}
 return `${i===0?Math.round(v):Number(v.toFixed(2))} ${units[i]}`
}

function conversionLimitReason(e:unknown):'tmp_limit_exceeded'|'cache_limit_exceeded'|''{
 if(!(e instanceof ApiError))return ''
 const raw=typeof e.data?.reason==='string'?e.data.reason:typeof e.data?.jobErrorReason==='string'?e.data.jobErrorReason:''
 if(raw==='tmp_limit_exceeded'||raw==='cache_limit_exceeded')return raw
 if(e.code==='conversion'||e.code==='transcoding'){
  const msg=String(e.data?.jobError||e.message||'')
  if(msg.includes('tmp/'))return 'tmp_limit_exceeded'
  if(msg.includes('预览缓存上限'))return 'cache_limit_exceeded'
 }
 return ''
}

function conversionLimitMessage(reason:'tmp_limit_exceeded'|'cache_limit_exceeded',limitBytes:number,kind:'office'|'media'|'transcode',previewOnly:boolean){
 const cap=formatDecimalLimit(limitBytes)
 const capSuffix=cap?`（${cap}）`:''
 const capSuffixEn=cap?` (${cap})`:''
 if(reason==='tmp_limit_exceeded'){
  const headline=lang()==='en'
   ?`Temporary conversion space limit${capSuffixEn} was exceeded; this conversion was stopped and its temporary files were cleaned up.`
   :lang()==='ja'
    ?`一時変換領域の上限${capSuffix}を超えたため、この変換を中止して一時ファイルを解放しました。`
    :`转换临时空间已达上限${capSuffix}，当前转换已中止并释放本次临时文件。`
  if(kind==='office'){
   const guide=t(previewOnly
    ?'当前为仅预览分享且未开放下载；其他正在进行的任务不受影响，请稍后重试或联系分享者提供 PDF 版本。|This preview-only share disables downloads. Other active tasks are unaffected; try again later or ask the sharer for a PDF copy.|プレビュー専用でダウンロード無効です。他の実行中タスクには影響しません。しばらくしてから再試行するか共有元に PDF 版をご依頼ください。'
    :'其他正在进行的任务不受影响；您可稍后重试，或直接下载原文件查看，也可联系管理员调整媒体临时空间上限。|Other active tasks are unaffected. Try again later, download the original file to view locally, or ask an administrator to adjust the temporary conversion limit.|他の実行中タスクには影響しません。後で再試行するか元ファイルをダウンロードしてください。必要であれば管理者に一時領域上限の調整をご依頼ください。')
   return {headline,guide}
  }
  const guide=t(previewOnly
   ?'当前为仅预览分享且未开放下载；可稍后重试，或切换仅音频模式，也可联系分享者。|This preview-only share disables downloads. Try again later, switch to audio-only, or contact the sharer.|プレビュー専用でダウンロード無効です。後で再試行するか、音声のみへの切替・共有元へのご連絡をご検討ください。'
   :'其他正在进行的任务不受影响；可稍后重试、切换仅音频或下载原文件查看，必要时联系管理员调整媒体临时空间上限。|Other active tasks are unaffected. Try again later, switch to audio-only, download the original file, or ask an administrator to adjust the temporary conversion limit.|他の実行中タスクには影響しません。後で再試行・音声のみへ切替・元ファイルのダウンロードをお試しください。必要であれば管理者に一時領域上限の調整をご依頼ください。')
  return {headline,guide}
 }
 const headline=lang()==='en'
  ?`Generated preview output exceeds the site preview cache limit${capSuffixEn}; existing cache was kept untouched.`
  :lang()==='ja'
   ?`生成されたプレビュー出力がサイトのプレビューキャッシュ上限${capSuffix}を超えたため中止しました（既存キャッシュは保持されます）。`
   :`生成的预览文件超出站点预览缓存上限${capSuffix}，当前转换已中止（原有缓存未受影响）。`
 if(kind==='office'){
  const guide=t(previewOnly
   ?'当前为仅预览分享且未开放下载，请联系分享者提供更小的文档或 PDF 版本，或联系管理员调整预览缓存上限。|This preview-only share disables downloads. Contact the sharer for a smaller copy or PDF, or ask an administrator to raise the preview cache limit.|プレビュー専用でダウンロード無効です。共有元に軽量版・PDF 版を依頼するか、管理者にキャッシュ上限の調整をご相談ください。'
   :'请下载原文件到本地查看，或联系管理员调整预览缓存上限。|Download the original file to view locally, or ask an administrator to adjust the preview cache limit.|元ファイルをダウンロードしてご覧いただくか、管理者にプレビューキャッシュ上限の調整をご相談ください。')
  return {headline,guide}
 }
 const guide=t(previewOnly
  ?'当前为仅预览分享且未开放下载；可切换仅音频模式，或联系管理员调整预览缓存上限。|This preview-only share disables downloads. Try audio-only or ask an administrator to raise the preview cache limit.|プレビュー専用でダウンロード無効です。音声のみへ切り替えるか、管理者にキャッシュ上限の調整をご相談ください。'
  :'可切换仅音频、下载原文件查看，或联系管理员调整预览缓存上限。|Try audio-only, download the original file, or ask an administrator to adjust the preview cache limit.|音声のみへの切替・元ファイルのダウンロードをお試しいただくか、管理者にキャッシュ上限の調整をご相談ください。')
 return {headline,guide}
}

export interface OfficePreviewInfo{
 enabled?:boolean
 state?:string
 maxBytes?:number
}

export interface DocumentViewOptions{
 isOffice?:boolean
 isPublic?:boolean
 previewOnly?:boolean
 officePreview?:OfficePreviewInfo
 onDownload?:()=>void
 onAuthLost?:()=>void
 signal?:AbortSignal
 tools?:HTMLElement
}

function canRecoverPreviewFocus(dialog:HTMLDialogElement|null,body:HTMLElement):boolean{
 const isDisabledActive=(el:Element|null)=>el instanceof HTMLButtonElement||el instanceof HTMLSelectElement||el instanceof HTMLInputElement?el.disabled:false
 if(dialog){
  if(!dialog.open)return false
  const openDialogs=document.querySelectorAll('dialog[open]')
  if(openDialogs[openDialogs.length-1]!==dialog)return false
  const active=document.activeElement
  return !active||active===document.body||!active.isConnected||active===dialog||body.contains(active)||isDisabledActive(active)
 }
 const active=document.activeElement
 return body.isConnected&&(!active||active===document.body||!active.isConnected||body.contains(active)||isDisabledActive(active))
}

export function documentView(body:HTMLElement,dialog:HTMLDialogElement,x:Entry,path:string,opts?:DocumentViewOptions){
 let url=''
 let ctrl:AbortController|null=null
 let activeFrame:HTMLIFrameElement|null=null
 let reqSeq=0
 let disposed=false
 let focusAfterRun=false
 let lastAlertKey=''
 const canNightRead=!opts?.isOffice&&!opts?.isPublic&&Boolean(opts?.tools)
 const isDarkOrBlack=()=>document.documentElement.dataset.mode==='dark'||document.documentElement.dataset.mode==='black'
 let nightMode=false
 let nightBtn:HTMLButtonElement|null=null
 let modeObserver:MutationObserver|null=null
 const nightLive=canNightRead?h('span','srOnly'):null
 if(nightLive){
  nightLive.setAttribute('aria-live','polite')
  nightLive.setAttribute('aria-atomic','true')
 }
 const announceNight=(msg:string)=>{
  if(!nightLive)return
  nightLive.textContent=''
  queueMicrotask(()=>{
   if(!disposed&&dialog.open&&nightLive.isConnected)nightLive.textContent=msg
  })
 }
 const syncNightUI=()=>{
  if(!canNightRead)return
  const dark=isDarkOrBlack()
  if(!dark&&nightMode)nightMode=false
  const show=dark&&Boolean(activeFrame)
  if(activeFrame)activeFrame.classList.toggle('pdfNight',show&&nightMode)
  if(nightBtn){
   nightBtn.hidden=!show
   nightBtn.setAttribute('aria-pressed',String(nightMode))
   nightBtn.textContent=t(nightMode
    ?'夜间阅读：开|Night reading: On|夜間閲覧：オン'
    :'夜间阅读：关|Night reading: Off|夜間閲覧：オフ')
  }
 }
 if(canNightRead&&opts?.tools){
  nightBtn=btn('夜间阅读：关|Night reading: Off|夜間閲覧：オフ',()=>{
   if(disposed||!dialog.open||!activeFrame||!isDarkOrBlack())return
   nightMode=!nightMode
   syncNightUI()
   announceNight(t(nightMode
    ?'已开启 PDF 夜间阅读（亮度 85%）|PDF night reading enabled (85% brightness)|PDF 夜間閲覧をオンにしました（明るさ 85%）'
    :'已关闭 PDF 夜间阅读（恢复原始亮度）|PDF night reading disabled (original brightness)|PDF 夜間閲覧をオフにしました（元の明るさに戻しました）'))
  },'outline')
  nightBtn.hidden=true
  nightBtn.setAttribute('aria-pressed','false')
  opts.tools.append(nightBtn)
  if(typeof MutationObserver==='function'){
   modeObserver=new MutationObserver(()=>{if(!disposed)syncNightUI()})
   modeObserver.observe(document.documentElement,{attributes:true,attributeFilter:['data-mode']})
  }
 }
 const revokeURL=()=>{if(url){URL.revokeObjectURL(url);url=''}}
 const releaseFrame=()=>{
  if(activeFrame){
   try{activeFrame.src='about:blank'}catch{}
   activeFrame=null
  }
  syncNightUI()
 }
 const disposeView=()=>{disposed=true;reqSeq++;ctrl?.abort();ctrl=null;modeObserver?.disconnect();modeObserver=null;nightBtn?.remove();nightBtn=null;releaseFrame();revokeURL()}
 dialog.addEventListener('close',disposeView,{once:true})
 opts?.signal?.addEventListener('abort',disposeView,{once:true})
 const run=async()=>{
  if(disposed||!dialog.open)return
  ctrl?.abort()
  const cur=new AbortController()
  ctrl=cur
  const seq=++reqSeq
  releaseFrame()
  revokeURL()
  body.replaceChildren(h('div','loading',t(opts?.isOffice
   ?'正在准备文档预览…|Preparing document preview…|文書プレビューを準備中…'
   :'正在加载 PDF 文档…|Loading PDF document…|PDF を読み込み中…')))
  try{
   const result=await response(path.slice(base.length),'GET',undefined,{},cur.signal)
   if(disposed||!dialog.open||cur.signal.aborted||ctrl!==cur||seq!==reqSeq)return
   if(result.headers.get('Content-Type')?.split(';')[0]?.trim().toLowerCase()!=='application/pdf'){
    throw Error(t('未能获取有效的 PDF 预览文件|Could not load a valid PDF preview|有効な PDF プレビューを取得できませんでした'))
   }
   const clRaw=result.headers.get('Content-Length')
   const cl=clRaw&&/^\d+$/.test(clRaw.trim())?Number(clRaw.trim()):NaN
   const blob=await result.blob()
   if(disposed||!dialog.open||cur.signal.aborted||ctrl!==cur||seq!==reqSeq)return
   if(Number.isFinite(cl)&&blob.size<cl){
    throw new ApiError(503,{code:'preview_read_interrupted',message:''})
   }
   if(blob.size===0){
    throw Error(t('未能获取有效的 PDF 预览文件|Could not load a valid PDF preview|有効な PDF プレビューを取得できませんでした'))
   }
   url=URL.createObjectURL(blob)
   const frame=h('iframe')
   frame.title=x.name;frame.src=url
   activeFrame=frame
   if(opts?.isOffice&&!opts?.isPublic){
    body.replaceChildren(h('p','viewerNotice wrap',t('预览效果可能与原文件略有不同。|Preview may differ slightly from the original file.|プレビューは元のファイルと若干異なる場合があります。')),frame)
   }else if(nightLive){
    body.replaceChildren(frame,nightLive)
   }else{
    body.replaceChildren(frame)
   }
   lastAlertKey=''
   syncNightUI()
   if(focusAfterRun&&canRecoverPreviewFocus(dialog,body)){
    focusAfterRun=false
    dialog.querySelector<HTMLElement>('button:not(:disabled)')?.focus({preventScroll:true})
   }else{
    focusAfterRun=false
   }
  }catch(e){
   if(disposed||!dialog.open||cur.signal.aborted||ctrl!==cur||seq!==reqSeq)return
   const shouldFocus=focusAfterRun&&canRecoverPreviewFocus(dialog,body)
   focusAfterRun=false
   if(opts?.isPublic&&e instanceof ApiError&&e.code==='password_required'){
    const errMsg=message(e)
    const errKey='pwd:'+errMsg
    const unlockBtn=btn('重新验证分享密码|Unlock link again|パスワードを再入力',()=>{dialog.close();opts.onAuthLost?.()},'outline')
    const st=h('div','mediaStatus stack',
     h('p','wrap',errMsg),
     h('div','row mediaActions',unlockBtn)
    )
    if(errKey!==lastAlertKey){lastAlertKey=errKey;st.setAttribute('role','alert')}
    body.replaceChildren(st)
    if(shouldFocus)unlockBtn.focus({preventScroll:true})
    return
   }
   if(e instanceof ApiError&&(e.status===401||e.status===403||e.status===404||e.status===410||e.status===429)){
    const errMsg=message(e)
    const errKey='auth:'+e.status+':'+errMsg
    const st=h('div','mediaStatus stack',h('p','wrap',errMsg))
    if(errKey!==lastAlertKey){lastAlertKey=errKey;st.setAttribute('role','alert')}
    body.replaceChildren(st)
    if(shouldFocus)dialog.querySelector<HTMLElement>('button:not(:disabled)')?.focus({preventScroll:true})
    return
   }
   const code=e instanceof ApiError?e.code:''
   const limitReason=conversionLimitReason(e)
   const limitBytes=e instanceof ApiError&&typeof e.data?.limitBytes==='number'&&e.data.limitBytes>0?e.data.limitBytes:0
   const storageDown=code==='offline'||code==='storage'||code==='mount'||code==='pool_unavailable'
   const retryable=!code||code==='preview_read_interrupted'||code==='office_timeout'||code==='busy'||code==='office_conversion_failed'||code==='office_invalid_output'||storageDown||limitReason==='tmp_limit_exceeded'
   const maxBytes=e instanceof ApiError&&typeof e.data?.maxBytes==='number'&&e.data.maxBytes>0
    ?e.data.maxBytes
    :typeof opts?.officePreview?.maxBytes==='number'&&opts.officePreview.maxBytes>0
     ?opts.officePreview.maxBytes
     :0
   let headline=message(e)
   let guide=''
   if(code==='office_disabled'){
    guide=t(opts?.previewOnly
     ?'此分享链接为仅预览模式且未开放下载，请联系分享者开放下载或提供 PDF 版本。|This link is preview-only with downloads disabled. Ask the sharer to enable downloads or share a PDF copy.|この共有リンクはプレビュー専用でダウンロードが無効です。共有元にダウンロード許可または PDF 版をご依頼ください。'
     :'请下载原文件到本地查看。|Download the original file to view it on your device.|元ファイルをダウンロードして端末でご確認ください。')
   }else if(code==='office_unavailable'||code==='office_isolation'){
    guide=t(opts?.previewOnly
     ?'您的文档不会被发送给外部服务。由于此分享链接为仅预览模式且未开放下载，请联系分享者开放下载或提供 PDF 版本。|Your document is never sent to external services. Because this link is preview-only with downloads disabled, ask the sharer to allow downloads or provide a PDF copy.|文書は外部サービスに送信されません。プレビュー専用でダウンロードが無効なため、共有元にダウンロード許可または PDF 版をご依頼ください。'
     :'您的文档不会被发送给外部服务。请下载原文件到本地使用办公软件打开。|Your document is never sent to external services. Download the original file to open it locally.|文書は外部サービスに送信されません。元ファイルをダウンロードして端末のアプリで開いてください。')
   }else if(code==='office_too_large'){
    if(maxBytes>0)headline=`${t('该文档超过在线预览大小上限|This document exceeds the online preview size limit|この文書はオンラインプレビューのサイズ上限を超えています')}（${size(maxBytes)}）`
    guide=t(opts?.previewOnly
     ?'当前为仅预览分享且未开放下载，无法在线查看超大文档，请联系分享者开放下载或提供 PDF 版本。|This preview-only share disables downloads, so oversized documents cannot be opened here. Contact the sharer for download access or a PDF copy.|プレビュー専用のため上限を超える文書は閲覧できません。共有元へお問い合わせください。'
     :'请下载原文件到本地查看。|Please download the file to view it locally.|元ファイルをダウンロードしてご覧ください。')
   }else if(code==='office_timeout'){
    guide=t(opts?.previewOnly
     ?'文档内容较复杂时耗时较长；您可稍后点击重试，或联系分享者提供 PDF 版本。|Complex documents may take longer; try again shortly or ask the sharer for a PDF copy.|複雑な文書は処理に時間がかかる場合があります。後で再試行するか、共有元に PDF 版をご依頼ください。'
     :'文档内容较复杂时耗时较长；您可稍后重试，或直接下载原文件查看。|Complex documents may take longer; try again shortly or download the original file.|複雑な文書は時間がかかる場合があります。後で再試行するか、元ファイルをダウンロードしてください。')
   }else if(code==='office_conversion_failed'||code==='office_invalid_output'){
    guide=t(opts?.previewOnly
     ?'文档可能受密码保护、已损坏或包含暂不支持的格式；您可稍后重试，或联系分享者提供 PDF 版本。|The document may be password-protected, damaged, or in an unsupported format. Try again or ask the sharer for a PDF copy.|パスワード保護・破損・非対応形式の可能性があります。再試行するか、共有元に PDF 版をご依頼ください。'
     :'文档可能受密码保护、已损坏或包含暂不支持的格式；您可重试或下载原文件查看。|The document may be password-protected, damaged, or in an unsupported format. Try again or download the original file.|パスワード保護・破損・非対応形式の可能性があります。再試行するか、元ファイルをダウンロードしてください。')
   }else if(limitReason){
    const msg=conversionLimitMessage(limitReason,limitBytes,'office',Boolean(opts?.previewOnly))
    headline=msg.headline
    guide=msg.guide
   }else if(code==='busy'){
    guide=t('当前有其他文档正在生成预览，请稍后点击重试。|Another document preview is being prepared. Please try again shortly.|別の文書プレビューを生成中です。しばらくしてから再試行してください。')
   }else if(opts?.previewOnly){
    guide=t('当前为仅预览分享，未开放下载原文件。|This is a preview-only share; downloading the original file is disabled.|プレビュー専用共有のため、元ファイルのダウンロードは無効です。')
   }
   const actions:HTMLElement[]=[]
   if(!opts?.previewOnly&&!storageDown&&opts?.onDownload){
    actions.push(btn('下载原文件|Download file|ファイルをダウンロード',opts.onDownload,'primary'))
   }
   if(retryable){
    actions.push(btn(retry,()=>{focusAfterRun=true;void run()},'outline'))
   }
   const meta=x.kind==='file'&&Number.isFinite(Number(x.size))?size(x.size):''
   const errBox=h('div','mediaStatus stack',
    h('strong','wrap',x.name),
    meta?h('small','muted',meta):null,
    h('p','wrap',headline),
    guide?h('p','muted wrap',guide):null,
    actions.length?h('div','row mediaActions',...actions):null
   )
   const errKey='err:'+code+':'+headline+'\n'+guide
   if(errKey!==lastAlertKey){lastAlertKey=errKey;errBox.setAttribute('role','alert')}
   body.replaceChildren(errBox)
   if(shouldFocus)(actions[actions.length-1]||dialog.querySelector<HTMLElement>('button:not(:disabled)'))?.focus({preventScroll:true})
  }finally{
   if(ctrl===cur)ctrl=null
  }
 }
 void run()
}

const CSV_MAX_ROWS=1000

function detectTextEncoding(buffer:ArrayBuffer,partial:boolean):'utf-8'|'gb18030'|'shift_jis'|'utf-16le'|'utf-16be'{
 const bytes=new Uint8Array(buffer)
 const len=bytes.length
 if(len===0)return 'utf-8'
 if(len>=3&&bytes[0]===0xef&&bytes[1]===0xbb&&bytes[2]===0xbf)return 'utf-8'
 if(len>=2&&bytes[0]===0xff&&bytes[1]===0xfe)return 'utf-16le'
 if(len>=2&&bytes[0]===0xfe&&bytes[1]===0xff)return 'utf-16be'
 const sampleLen=Math.min(len,4096)
 if(sampleLen>=4){
  const pairs=Math.floor(sampleLen/2)
  let evenZero=0,oddZero=0
  for(let i=0;i<pairs*2;i+=2){
   if(bytes[i]===0)evenZero++
   if(bytes[i+1]===0)oddZero++
  }
  if(oddZero/pairs>=0.25&&evenZero/pairs<0.05)return 'utf-16le'
  if(evenZero/pairs>=0.25&&oddZero/pairs<0.05)return 'utf-16be'
 }
 let utf8End=len
 if(partial&&utf8End>0){
  let start=Math.max(0,utf8End-3)
  for(let i=utf8End-1;i>=start;i--){
   const b=bytes[i]
   if((b&0xc0)!==0x80){
    const expected=b>=0xf0&&b<=0xf4?4:b>=0xe0&&b<=0xef?3:b>=0xc2&&b<=0xdf?2:1
    if(utf8End-i<expected)utf8End=i
    break
   }
  }
 }
 try{
  new TextDecoder('utf-8',{fatal:true}).decode(utf8End===len?bytes:bytes.subarray(0,utf8End))
  return 'utf-8'
 }catch{}
 const sjSample=bytes.subarray(0,Math.min(len,65536))
 let sjText=''
 try{
  sjText=new TextDecoder('shift_jis',{fatal:true}).decode(sjSample)
 }catch{
  if((len>65536||partial)&&sjSample.length>1){
   try{sjText=new TextDecoder('shift_jis',{fatal:true}).decode(sjSample.subarray(0,sjSample.length-1))}catch{}
  }
 }
 if(sjText){
  let kana=0
  for(let i=0;i<sjText.length;i++){
   const ch=sjText.charCodeAt(i)
   if((ch>=0x3040&&ch<=0x30ff)||(ch>=0xff66&&ch<=0xff9f))kana++
  }
  if(kana>=2||(lang()==='ja'&&kana>=1))return 'shift_jis'
 }
 return 'gb18030'
}

function parseCSV(text:string,maxRows:number):{rows:string[][];truncated:boolean}{
 const rows:string[][]=[]
 let row:string[]=[]
 let cell=''
 let inQuotes=false
 let truncated=false
 const pushRow=()=>{
  row.push(cell)
  rows.push(row)
  row=[]
  cell=''
 }
 for(let i=0;i<text.length;i++){
  const ch=text[i]
  if(inQuotes){
   if(ch==='"'){
    if(i+1<text.length&&text[i+1]==='"'){cell+='"';i++}
    else inQuotes=false
   }else{
    cell+=ch
   }
   continue
  }
  if(rows.length>=maxRows){
   if((ch==='\r'||ch==='\n')&&cell===''&&row.length===0){
    const next=ch==='\r'&&i+1<text.length&&text[i+1]==='\n'?i+2:i+1
    if(next>=text.length)break
   }
   truncated=true
   break
  }
  if(ch==='"'&&cell===''){
   inQuotes=true
   continue
  }
  if(ch===','){
   row.push(cell)
   cell=''
   continue
  }
  if(ch==='\r'||ch==='\n'){
   if(ch==='\r'&&i+1<text.length&&text[i+1]==='\n')i++
   pushRow()
   continue
  }
  cell+=ch
 }
 if(!truncated&&(cell!==''||row.length>0)){
  if(rows.length>=maxRows)truncated=true
  else pushRow()
 }
 if(!truncated&&rows.length>1){
  const last=rows[rows.length-1]
  if(last.length===1&&last[0]==='')rows.pop()
 }
 return {rows,truncated}
}

const TEXT_PREVIEW_CAP=524288
const COPY_ALL_MAX_BYTES=1048576
const HIGHLIGHT_MAX_CHARS=131072
const HIGHLIGHT_MAX_LINES=4000
const HIGHLIGHT_MAX_TOKENS=20000

type CodeLang=''|'js'|'go'|'py'|'json'|'css'|'markup'|'yaml'
type HlClass='hl-kw'|'hl-str'|'hl-num'|'hl-com'|'hl-key'|'hl-tag'
interface HlSpan{cls:HlClass;start:number;end:number}

const JS_KW=new Set(['abstract','as','async','await','break','case','catch','class','const','continue','debugger','declare','default','delete','do','else','enum','export','extends','finally','for','from','function','if','implements','import','in','infer','instanceof','interface','keyof','let','namespace','new','of','override','package','private','protected','public','readonly','return','satisfies','static','super','switch','this','throw','try','type','typeof','var','void','while','with','yield'])
const JS_LIT=new Set(['true','false','null','undefined','NaN','Infinity'])
const JS_TYPES=new Set(['any','Array','bigint','boolean','Date','Error','Map','never','number','object','Omit','Partial','Pick','Promise','Readonly','Record','RegExp','Required','Set','string','symbol','unknown'])
const GO_KW=new Set(['break','case','chan','const','continue','default','defer','else','fallthrough','for','func','go','goto','if','import','interface','map','package','range','return','select','struct','switch','type','var'])
const GO_LIT=new Set(['true','false','iota','nil'])
const GO_TYPES=new Set(['any','append','bool','byte','cap','clear','close','comparable','complex64','complex128','copy','delete','error','float32','float64','int','int8','int16','int32','int64','len','make','max','min','new','panic','recover','rune','string','uint','uint8','uint16','uint32','uint64','uintptr'])
const PY_KW=new Set(['and','as','assert','async','await','break','case','class','continue','def','del','elif','else','except','finally','for','from','global','if','import','in','is','lambda','match','nonlocal','not','or','pass','raise','return','try','while','with','yield'])
const PY_LIT=new Set(['True','False','None'])
const PY_TYPES=new Set(['bool','bytes','classmethod','dict','Exception','float','int','KeyError','len','list','object','open','print','property','range','RuntimeError','set','staticmethod','str','super','tuple','TypeError','ValueError'])
const YAML_KW=new Set(['true','false','null','yes','no','on','off','~'])

function detectCodeLang(name:string):CodeLang{
 const m=/\.([a-z0-9]+)$/i.exec(name)
 if(!m)return ''
 switch(m[1].toLowerCase()){
  case 'js':case 'ts':return 'js'
  case 'go':return 'go'
  case 'py':return 'py'
  case 'json':return 'json'
  case 'css':return 'css'
  case 'html':case 'xml':case 'svg':return 'markup'
  case 'yaml':case 'yml':return 'yaml'
  default:return ''
 }
}

function isIdentStart(c:number){return (c>=65&&c<=90)||(c>=97&&c<=122)||c===95||c===36}
function isIdentPart(c:number){return isIdentStart(c)||(c>=48&&c<=57)}
function isDigit(c:number){return c>=48&&c<=57}
function isHex(c:number){return isDigit(c)||(c>=65&&c<=70)||(c>=97&&c<=102)}
function isHorizWs(c:number){return c===32||c===9}
function isAnyWs(c:number){return c===32||c===9||c===10||c===13}

function scanQuoted(src:string,start:number,quote:number,multiline:boolean):number{
 let i=start+1
 const n=src.length
 while(i<n){
  const c=src.charCodeAt(i)
  if(c===92){i=Math.min(n,i+2);continue}
  if(c===quote)return i+1
  if(!multiline&&c===10)return i
  i++
 }
 return n
}

function scanTripleQuoted(src:string,start:number,quote:number):number{
 let i=start+3
 const n=src.length
 while(i<n){
  const c=src.charCodeAt(i)
  if(c===92){i=Math.min(n,i+2);continue}
  if(c===quote&&i+2<n&&src.charCodeAt(i+1)===quote&&src.charCodeAt(i+2)===quote)return i+3
  i++
 }
 return n
}

function scanNumber(src:string,start:number):number{
 const n=src.length
 let i=start
 if(src.charCodeAt(i)===48&&i+1<n){
  const nx=src.charCodeAt(i+1)
  if(nx===120||nx===88){
   i+=2
   while(i<n&&(isHex(src.charCodeAt(i))||src.charCodeAt(i)===95))i++
   return i
  }
  if(nx===98||nx===66||nx===111||nx===79){
   i+=2
   while(i<n&&(isDigit(src.charCodeAt(i))||src.charCodeAt(i)===95))i++
   return i
  }
 }
 while(i<n&&(isDigit(src.charCodeAt(i))||src.charCodeAt(i)===95))i++
 if(i<n&&src.charCodeAt(i)===46&&i+1<n&&isDigit(src.charCodeAt(i+1))){
  i++
  while(i<n&&(isDigit(src.charCodeAt(i))||src.charCodeAt(i)===95))i++
 }
 if(i<n&&(src.charCodeAt(i)===101||src.charCodeAt(i)===69)){
  let j=i+1
  if(j<n&&(src.charCodeAt(j)===43||src.charCodeAt(j)===45))j++
  if(j<n&&isDigit(src.charCodeAt(j))){
   i=j
   while(i<n&&(isDigit(src.charCodeAt(i))||src.charCodeAt(i)===95))i++
  }
 }
 if(i<n&&(src.charCodeAt(i)===110||src.charCodeAt(i)===105))i++
 return i
}

function tokenizeCode(src:string,langId:CodeLang):HlSpan[]|null{
 if(!langId||src.length>HIGHLIGHT_MAX_CHARS)return null
 const spans:HlSpan[]=[]
 const n=src.length
 const push=(cls:HlClass,start:number,end:number):boolean=>{
  if(end<=start)return true
  if(spans.length>=HIGHLIGHT_MAX_TOKENS)return false
  spans.push({cls,start,end})
  return true
 }
 if(langId==='js'||langId==='go'){
  const kwSet=langId==='js'?JS_KW:GO_KW
  const litSet=langId==='js'?JS_LIT:GO_LIT
  const typeSet=langId==='js'?JS_TYPES:GO_TYPES
  let i=0
  while(i<n){
   const prev=i
   const c=src.charCodeAt(i)
   if(c===47&&i+1<n){
    const nx=src.charCodeAt(i+1)
    if(nx===47){
     let j=i+2
     while(j<n&&src.charCodeAt(j)!==10)j++
     if(!push('hl-com',i,j))return null
     i=j;continue
    }
    if(nx===42){
     const end=src.indexOf('*/',i+2)
     const j=end>=0?end+2:n
     if(!push('hl-com',i,j))return null
     i=j;continue
    }
   }
   if(c===34||c===39){
    const j=scanQuoted(src,i,c,false)
    if(!push('hl-str',i,j))return null
    i=j;continue
   }
   if(c===96){
    let j=i+1
    if(langId==='go'){
     const end=src.indexOf('`',j)
     j=end>=0?end+1:n
    }else{
     j=scanQuoted(src,i,96,true)
    }
    if(!push('hl-str',i,j))return null
    i=j;continue
   }
   if(langId==='js'&&c===64&&i+1<n&&isIdentStart(src.charCodeAt(i+1))){
    let j=i+2
    while(j<n&&(isIdentPart(src.charCodeAt(j))||src.charCodeAt(j)===46))j++
    if(!push('hl-tag',i,j))return null
    i=j;continue
   }
   if(isDigit(c)||(c===46&&i+1<n&&isDigit(src.charCodeAt(i+1)))){
    const j=scanNumber(src,i)
    if(!push('hl-num',i,j))return null
    i=j;continue
   }
   if(isIdentStart(c)){
    let j=i+1
    while(j<n&&isIdentPart(src.charCodeAt(j)))j++
    const word=src.slice(i,j)
    if(kwSet.has(word)){if(!push('hl-kw',i,j))return null}
    else if(litSet.has(word)){if(!push('hl-num',i,j))return null}
    else if(typeSet.has(word)){if(!push('hl-tag',i,j))return null}
    i=j;continue
   }
   i=prev+1
  }
  return spans
 }
 if(langId==='py'){
  let i=0
  let lineStart=true
  while(i<n){
   const prev=i
   const c=src.charCodeAt(i)
   if(c===10){lineStart=true;i++;continue}
   if(isHorizWs(c)){i++;continue}
   if(c===35){
    let j=i+1
    while(j<n&&src.charCodeAt(j)!==10)j++
    if(!push('hl-com',i,j))return null
    lineStart=false;i=j;continue
   }
   if(lineStart&&c===64&&i+1<n&&isIdentStart(src.charCodeAt(i+1))){
    let j=i+2
    while(j<n&&(isIdentPart(src.charCodeAt(j))||src.charCodeAt(j)===46))j++
    if(!push('hl-tag',i,j))return null
    lineStart=false;i=j;continue
   }
   lineStart=false
   if(c===34||c===39){
    const triple=i+2<n&&src.charCodeAt(i+1)===c&&src.charCodeAt(i+2)===c
    const j=triple?scanTripleQuoted(src,i,c):scanQuoted(src,i,c,false)
    if(!push('hl-str',i,j))return null
    i=j;continue
   }
   if(isIdentStart(c)){
    let qPos=i
    while(qPos<n&&qPos-i<2&&'rRuUbBfF'.includes(src[qPos]))qPos++
    if(qPos>i&&qPos<n&&(src.charCodeAt(qPos)===34||src.charCodeAt(qPos)===39)){
     const q=src.charCodeAt(qPos)
     const triple=qPos+2<n&&src.charCodeAt(qPos+1)===q&&src.charCodeAt(qPos+2)===q
     const j=triple?scanTripleQuoted(src,qPos,q):scanQuoted(src,qPos,q,false)
     if(!push('hl-str',i,j))return null
     i=j;continue
    }
    let j=i+1
    while(j<n&&isIdentPart(src.charCodeAt(j)))j++
    const word=src.slice(i,j)
    if(PY_KW.has(word)){if(!push('hl-kw',i,j))return null}
    else if(PY_LIT.has(word)){if(!push('hl-num',i,j))return null}
    else if(PY_TYPES.has(word)){if(!push('hl-tag',i,j))return null}
    i=j;continue
   }
   if(isDigit(c)||(c===46&&i+1<n&&isDigit(src.charCodeAt(i+1)))){
    const j=scanNumber(src,i)
    if(!push('hl-num',i,j))return null
    i=j;continue
   }
   i=prev+1
  }
  return spans
 }
 if(langId==='json'){
  let i=0
  while(i<n){
   const prev=i
   const c=src.charCodeAt(i)
   if(c===34){
    const j=scanQuoted(src,i,34,false)
    let k=j
    while(k<n&&isAnyWs(src.charCodeAt(k)))k++
    const cls:HlClass=k<n&&src.charCodeAt(k)===58?'hl-key':'hl-str'
    if(!push(cls,i,j))return null
    i=j;continue
   }
   if(isDigit(c)||(c===45&&i+1<n&&isDigit(src.charCodeAt(i+1)))){
    const j=scanNumber(src,c===45?i+1:i)
    if(!push('hl-num',i,j))return null
    i=j;continue
   }
   if(c===116&&src.startsWith('true',i)&&(i+4>=n||!isIdentPart(src.charCodeAt(i+4)))){
    if(!push('hl-kw',i,i+4))return null
    i+=4;continue
   }
   if(c===102&&src.startsWith('false',i)&&(i+5>=n||!isIdentPart(src.charCodeAt(i+5)))){
    if(!push('hl-kw',i,i+5))return null
    i+=5;continue
   }
   if(c===110&&src.startsWith('null',i)&&(i+4>=n||!isIdentPart(src.charCodeAt(i+4)))){
    if(!push('hl-kw',i,i+4))return null
    i+=4;continue
   }
   i=prev+1
  }
  return spans
 }
 if(langId==='css'){
  let i=0
  let depth=0
  let inVal=false
  const isCssIdent=(ch:number)=>isIdentPart(ch)||ch===45
  while(i<n){
   const prev=i
   const c=src.charCodeAt(i)
   if(c===47&&i+1<n&&src.charCodeAt(i+1)===42){
    const end=src.indexOf('*/',i+2)
    const j=end>=0?end+2:n
    if(!push('hl-com',i,j))return null
    i=j;continue
   }
   if(c===34||c===39){
    const j=scanQuoted(src,i,c,false)
    if(!push('hl-str',i,j))return null
    i=j;continue
   }
   if(c===123){depth++;inVal=false;i++;continue}
   if(c===125){if(depth>0)depth--;inVal=false;i++;continue}
   if(c===59){inVal=false;i++;continue}
   if(c===58&&depth>0&&!inVal){inVal=true;i++;continue}
   if(c===64&&i+1<n&&isCssIdent(src.charCodeAt(i+1))){
    let j=i+2
    while(j<n&&isCssIdent(src.charCodeAt(j)))j++
    if(!push('hl-kw',i,j))return null
    i=j;continue
   }
   if(c===45&&i+2<n&&src.charCodeAt(i+1)===45&&isCssIdent(src.charCodeAt(i+2))){
    let j=i+2
    while(j<n&&isCssIdent(src.charCodeAt(j)))j++
    if(!push('hl-tag',i,j))return null
    i=j;continue
   }
   if(depth>0&&inVal){
    if(c===35){
     let j=i+1
     while(j<n&&isHex(src.charCodeAt(j)))j++
     const hl=j-(i+1)
     if((hl===3||hl===4||hl===6||hl===8)&&(j>=n||!isCssIdent(src.charCodeAt(j)))){
      if(!push('hl-num',i,j))return null
      i=j;continue
     }
    }
    if(isDigit(c)||((c===45||c===46)&&i+1<n&&isDigit(src.charCodeAt(i+1)))||(c===45&&i+2<n&&src.charCodeAt(i+1)===46&&isDigit(src.charCodeAt(i+2)))){
     let j=scanNumber(src,c===45?i+1:i)
     if(j<n&&src.charCodeAt(j)===37)j++
     else while(j<n&&((src.charCodeAt(j)>=65&&src.charCodeAt(j)<=90)||(src.charCodeAt(j)>=97&&src.charCodeAt(j)<=122)))j++
     if(!push('hl-num',i,j))return null
     i=j;continue
    }
    if(c===33&&src.slice(i,i+10).toLowerCase()==='!important'&&(i+10>=n||!isCssIdent(src.charCodeAt(i+10)))){
     if(!push('hl-kw',i,i+10))return null
     i+=10;continue
    }
   }else if(depth>0&&!inVal&&(isIdentStart(c)||c===45)){
    let j=i+1
    while(j<n&&isCssIdent(src.charCodeAt(j)))j++
    let k=j
    while(k<n&&isHorizWs(src.charCodeAt(k)))k++
    if(k<n&&src.charCodeAt(k)===58){
     if(!push('hl-key',i,j))return null
     i=j;continue
    }
    i=j;continue
   }
   i=prev+1
  }
  return spans
 }
 if(langId==='markup'){
  let i=0
  const isNameChar=(ch:number)=>isIdentPart(ch)||ch===45||ch===58||ch===46
  while(i<n){
   const prev=i
   if(src.charCodeAt(i)!==60){
    const nextLt=src.indexOf('<',i+1)
    i=nextLt>=0?nextLt:n
    continue
   }
   if(src.startsWith('<!--',i)){
    const end=src.indexOf('-->',i+4)
    const j=end>=0?end+3:n
    if(!push('hl-com',i,j))return null
    i=j;continue
   }
   if(src.startsWith('<![CDATA[',i)){
    const end=src.indexOf(']]>',i+9)
    const j=end>=0?end+3:n
    if(!push('hl-str',i,j))return null
    i=j;continue
   }
   if(i+1<n&&(src.charCodeAt(i+1)===33||src.charCodeAt(i+1)===63)){
    const end=src.indexOf('>',i+2)
    const j=end>=0?end+1:n
    if(!push('hl-tag',i,j))return null
    i=j;continue
   }
   let j=i+1
   if(j<n&&src.charCodeAt(j)===47)j++
   if(j<n&&((src.charCodeAt(j)>=65&&src.charCodeAt(j)<=90)||(src.charCodeAt(j)>=97&&src.charCodeAt(j)<=122))){
    const tagStart=j
    while(j<n&&isNameChar(src.charCodeAt(j)))j++
    if(!push('hl-kw',tagStart,j))return null
    while(j<n){
     const tc=src.charCodeAt(j)
     if(tc===62){j++;break}
     if(tc===60)break
     if(isAnyWs(tc)||tc===47){j++;continue}
     if(tc===34||tc===39){
      const endPos=src.indexOf(tc===34?'"':"'",j+1)
      const endQ=endPos>=0?endPos+1:n
      if(!push('hl-str',j,endQ))return null
      j=endQ;continue
     }
     if(isNameChar(tc)){
      const attrStart=j
      while(j<n&&isNameChar(src.charCodeAt(j)))j++
      if(!push('hl-key',attrStart,j))return null
      while(j<n&&isAnyWs(src.charCodeAt(j)))j++
      if(j<n&&src.charCodeAt(j)===61){
       j++
       while(j<n&&isAnyWs(src.charCodeAt(j)))j++
       if(j<n&&(src.charCodeAt(j)===34||src.charCodeAt(j)===39)){
        const endPos=src.indexOf(src.charCodeAt(j)===34?'"':"'",j+1)
        const endQ=endPos>=0?endPos+1:n
        if(!push('hl-str',j,endQ))return null
        j=endQ
       }else if(j<n&&src.charCodeAt(j)!==62&&src.charCodeAt(j)!==60){
        const valStart=j
        while(j<n&&!isAnyWs(src.charCodeAt(j))&&src.charCodeAt(j)!==62&&src.charCodeAt(j)!==60)j++
        if(!push('hl-str',valStart,j))return null
       }
      }
      continue
     }
     j++
    }
    i=j;continue
   }
   i=prev+1
  }
  return spans
 }
 // yaml
 let i=0
 while(i<n){
  let lineEnd=src.indexOf('\n',i)
  if(lineEnd<0)lineEnd=n
  let p=i
  while(p<lineEnd&&isHorizWs(src.charCodeAt(p)))p++
  if(p<lineEnd){
   const first=src.charCodeAt(p)
   if(first===35){
    if(!push('hl-com',p,lineEnd))return null
    i=lineEnd<n?lineEnd+1:n;continue
   }
   if(p===i&&((src.startsWith('---',p)&&(p+3===lineEnd||isHorizWs(src.charCodeAt(p+3))))||(src.startsWith('...',p)&&(p+3===lineEnd||isHorizWs(src.charCodeAt(p+3)))))){
    if(!push('hl-tag',p,p+3))return null
    i=lineEnd<n?lineEnd+1:n;continue
   }
   // Skip optional YAML sequence dash prefix "- "
   while(p+1<lineEnd&&src.charCodeAt(p)===45&&isHorizWs(src.charCodeAt(p+1))){
    p+=2
    while(p<lineEnd&&isHorizWs(src.charCodeAt(p)))p++
   }
   // Detect mapping key before ": " or ":\n"
   let valStart=p
   if(p<lineEnd&&(src.charCodeAt(p)===34||src.charCodeAt(p)===39)){
    const q=src.charCodeAt(p)
    let clamped=p+1
    if(q===39){
     while(clamped<lineEnd){
      if(src.charCodeAt(clamped)===39){
       if(clamped+1<lineEnd&&src.charCodeAt(clamped+1)===39){clamped+=2;continue}
       clamped++;break
      }
      clamped++
     }
    }else{
     clamped=Math.min(scanQuoted(src,p,34,false),lineEnd)
    }
    let afterQ=clamped
    while(afterQ<lineEnd&&isHorizWs(src.charCodeAt(afterQ)))afterQ++
    if(afterQ<lineEnd&&src.charCodeAt(afterQ)===58&&(afterQ+1===lineEnd||isHorizWs(src.charCodeAt(afterQ+1)))){
     if(!push('hl-key',p,clamped))return null
     valStart=afterQ+1
    }
   }else{
    let colon=-1
    for(let k=p;k<lineEnd;k++){
     const ch=src.charCodeAt(k)
     if(ch===35&&(k===p||isHorizWs(src.charCodeAt(k-1))))break
     if(ch===58&&(k+1===lineEnd||isHorizWs(src.charCodeAt(k+1)))){colon=k;break}
    }
    if(colon>p){
     let keyEnd=colon
     while(keyEnd>p&&isHorizWs(src.charCodeAt(keyEnd-1)))keyEnd--
     if(!push('hl-key',p,keyEnd))return null
     valStart=colon+1
    }
   }
   // Scan remainder of line for strings, comments, tags/anchors, keywords, numbers
   let q=valStart
   while(q<lineEnd){
    const prevQ=q
    const ch=src.charCodeAt(q)
    if(isHorizWs(ch)){q++;continue}
    if(ch===35&&(q===valStart||isHorizWs(src.charCodeAt(q-1)))){
     if(!push('hl-com',q,lineEnd))return null
     break
    }
    if(ch===34||ch===39){
     let endQ=q+1
     if(ch===39){
      while(endQ<lineEnd){
       if(src.charCodeAt(endQ)===39){
        if(endQ+1<lineEnd&&src.charCodeAt(endQ+1)===39){endQ+=2;continue}
        endQ++;break
       }
       endQ++
      }
     }else{
      endQ=Math.min(scanQuoted(src,q,34,false),lineEnd)
     }
     if(!push('hl-str',q,endQ))return null
     q=endQ;continue
    }
    if((ch===38||ch===42||ch===33)&&q+1<lineEnd&&!isHorizWs(src.charCodeAt(q+1))){
     let endT=q+1
     while(endT<lineEnd&&!isHorizWs(src.charCodeAt(endT))&&src.charCodeAt(endT)!==44&&src.charCodeAt(endT)!==93&&src.charCodeAt(endT)!==125)endT++
     if(!push('hl-tag',q,endT))return null
     q=endT;continue
    }
    // Check standalone token up to whitespace/delimiter
    let tokEnd=q
    while(tokEnd<lineEnd&&!isHorizWs(src.charCodeAt(tokEnd))&&src.charCodeAt(tokEnd)!==44&&src.charCodeAt(tokEnd)!==91&&src.charCodeAt(tokEnd)!==93&&src.charCodeAt(tokEnd)!==123&&src.charCodeAt(tokEnd)!==125)tokEnd++
    if(tokEnd>q){
     const tok=src.slice(q,tokEnd)
     const low=tok.toLowerCase()
     if(YAML_KW.has(low)){
      if(!push('hl-kw',q,tokEnd))return null
     }else if(/^-?(?:0x[0-9a-f]+|\d+(?:\.\d+)?(?:e[+-]?\d+)?)$/i.test(tok)){
      if(!push('hl-num',q,tokEnd))return null
     }
     q=tokEnd;continue
    }
    q=prevQ+1
   }
  }
  i=lineEnd<n?lineEnd+1:n
 }
 return spans
}

function buildHighlightedFragment(src:string,spans:HlSpan[]):DocumentFragment{
 const frag=document.createDocumentFragment()
 let pos=0
 for(const sp of spans){
  if(sp.start>pos)frag.append(document.createTextNode(src.slice(pos,sp.start)))
  const el=document.createElement('span')
  el.className=sp.cls
  el.textContent=src.slice(sp.start,sp.end)
  frag.append(el)
  pos=sp.end
 }
 if(pos<src.length)frag.append(document.createTextNode(src.slice(pos)))
 return frag
}

function buildFilteredHighlightedFragment(src:string,lines:string[],spans:HlSpan[],matchedIdx:number[]):DocumentFragment{
 const frag=document.createDocumentFragment()
 let lineStart=0,mi=0,si=0,emitted=0
 for(let li=0;li<lines.length&&mi<matchedIdx.length;li++){
  const lineEnd=lineStart+lines[li].length
  if(matchedIdx[mi]===li){
   if(emitted>0)frag.append(document.createTextNode('\n'))
   emitted++
   mi++
   while(si<spans.length&&spans[si].end<=lineStart)si++
   let pos=lineStart
   for(let j=si;j<spans.length&&spans[j].start<lineEnd;j++){
    const sp=spans[j]
    const s=sp.start>lineStart?sp.start:lineStart
    const e=sp.end<lineEnd?sp.end:lineEnd
    if(s>pos)frag.append(document.createTextNode(src.slice(pos,s)))
    if(e>s){
     const el=document.createElement('span')
     el.className=sp.cls
     el.textContent=src.slice(s,e)
     frag.append(el)
     pos=e
    }
   }
   if(pos<lineEnd)frag.append(document.createTextNode(src.slice(pos,lineEnd)))
  }
  lineStart=lineEnd+1
 }
 return frag
}

async function readBoundedPreview(r:Response,maxBytes:number,signal:AbortSignal):Promise<{buffer:ArrayBuffer;reachedCap:boolean}>{
 if(!r.body){
  const raw=await r.arrayBuffer()
  if(raw.byteLength>maxBytes)return {buffer:raw.slice(0,maxBytes),reachedCap:true}
  return {buffer:raw,reachedCap:false}
 }
 const reader=r.body.getReader()
 const chunks:Uint8Array[]=[]
 let total=0
 let reachedCap=false
 try{
  while(true){
   if(signal.aborted){
    await reader.cancel().catch(()=>{})
    throw new DOMException('Aborted','AbortError')
   }
   const {done:eof,value}=await reader.read()
   if(eof)break
   if(!value||!value.byteLength)continue
   const remain=maxBytes-total
   if(value.byteLength>remain){
    if(remain>0){
     chunks.push(value.subarray(0,remain))
     total+=remain
    }
    reachedCap=true
    await reader.cancel().catch(()=>{})
    break
   }
   chunks.push(value)
   total+=value.byteLength
  }
 }finally{
  try{reader.releaseLock()}catch{}
 }
 const out=new Uint8Array(total)
 let off=0
 for(const c of chunks){out.set(c,off);off+=c.byteLength}
 return {buffer:out.buffer,reachedCap}
}

export function textView(body:HTMLElement,tools:HTMLElement,path:string,name:string,opts?:{notice?:string;onNonText?:()=>void;signal?:AbortSignal;previewOnly?:boolean;isPublic?:boolean;onAuthLost?:()=>void;allowCopyAll?:boolean;copyFullPath?:string;isCopyAuthorized?:()=>boolean}){
 const coding=select('encoding',{'utf-8':'UTF-8',gb18030:'GB18030',shift_jis:'Shift JIS','utf-16le':'UTF-16LE','utf-16be':'UTF-16BE'})
 coding.setAttribute('aria-label',t('文本编码|Text encoding|文字コード'))
 const find=input('query','search')
 find.placeholder=t('在文本中查找|Find in text|テキストを検索')
 find.setAttribute('aria-label',t('在文本中查找|Find in text|テキストを検索'))
 const area=div();area.className='reading'
 const isMD=/\.md$/i.test(name)
 const isCSV=/\.csv$/i.test(name)
 const codeLang=detectCodeLang(name)
 let renderMD=isMD
 let renderCSV=isCSV
 let wordWrap=true
 const ctrl=new AbortController()
 let reqCtrl:AbortController|null=null
 let copyCtrl:AbortController|null=null
 let reqSeq=0
 let copySeq=0
 let focusAfterRetry=false
 let lastAlertKey=''
 const findIme=trackIme(find,ctrl.signal)
 const dialog=body.closest('dialog')
 const abort=()=>{ctrl.abort();reqCtrl?.abort();reqCtrl=null;copyCtrl?.abort();copyCtrl=null}
 dialog?.addEventListener('close',abort,{once:true})
 opts?.signal?.addEventListener('abort',abort,{once:true})
 function show(buffer:ArrayBuffer,partial:boolean,totalBytes?:number,initialEtag=''){
 if(ctrl.signal.aborted||(dialog&&!dialog.open))return
 lastAlertKey=''
 coding.value=detectTextEncoding(buffer,partial)
 const statusLive=h('span','srOnly')
 statusLive.setAttribute('aria-live','polite')
 statusLive.setAttribute('aria-atomic','true')
 body.replaceChildren(area,statusLive)
 let mdToggle:HTMLButtonElement|null=null
 let csvToggle:HTMLButtonElement|null=null
 let wrapToggle:HTMLButtonElement|null=null
 let copyBtn:HTMLButtonElement|null=null
 let copyBusy=false
 let verifiedFullBuf:ArrayBuffer|null=null
 const syncToggles=(showingPlainPre:boolean)=>{
  if(mdToggle)mdToggle.setAttribute('aria-pressed',String(renderMD))
  if(csvToggle)csvToggle.setAttribute('aria-pressed',String(renderCSV))
  if(wrapToggle){
   wrapToggle.hidden=!showingPlainPre
   wrapToggle.setAttribute('aria-pressed',String(wordWrap))
   wrapToggle.textContent=t(wordWrap
    ?'自动换行：开|Word wrap: On|折り返し：オン'
    :'自动换行：关|Word wrap: Off|折り返し：オフ')
  }
 }
 const announceStatus=(msg:string)=>{
  statusLive.textContent=''
  queueMicrotask(()=>{
   if(!ctrl.signal.aborted&&statusLive.isConnected)statusLive.textContent=msg
  })
 }
 const announceWrap=()=>{
  announceStatus(t(wordWrap
   ?'已开启自动换行|Word wrap enabled|折り返しをオンにしました'
   :'已关闭自动换行，长行可横向滚动|Word wrap disabled; long lines scroll horizontally|折り返しをオフにしました。長い行は横スクロールできます'))
 }
 const decodeBytes=(buf:ArrayBuffer):string=>{
  try{return new TextDecoder(coding.value).decode(buf)}
  catch{return new TextDecoder('utf-8').decode(buf)}
 }
 const isCopyActive=()=>!ctrl.signal.aborted&&(!dialog||dialog.open)&&(!opts?.isCopyAuthorized||opts.isCopyAuthorized())
 const canCopyAll=Boolean(
  opts?.allowCopyAll
  &&!opts?.previewOnly
  &&!opts?.isPublic
  &&(!opts?.isCopyAuthorized||opts.isCopyAuthorized())
  &&buffer.byteLength>0
  &&(
   (!partial&&buffer.byteLength<=COPY_ALL_MAX_BYTES)
   ||(partial&&typeof totalBytes==='number'&&Number.isFinite(totalBytes)&&totalBytes>buffer.byteLength&&totalBytes<=COPY_ALL_MAX_BYTES&&Boolean(initialEtag)&&Boolean(opts?.copyFullPath))
  )
 )
 const copyAllLabel=()=>t('复制全部|Copy all|すべてコピー')
 const restoreCopyFocus=()=>{
  if(copyBtn&&copyBtn.isConnected&&!copyBtn.hidden&&!copyBtn.disabled)copyBtn.focus({preventScroll:true})
 }
 const failCopy=(msg:string)=>{
  if(!isCopyActive())return
  toast(msg,true)
 }
 const runCopyAll=async()=>{
  if(!canCopyAll||copyBusy||!isCopyActive())return
  const hadCopyFocus=Boolean(copyBtn&&document.activeElement===copyBtn)
  copyBusy=true
  try{
  let fullBuf:ArrayBuffer|null=!partial?buffer:verifiedFullBuf
  if(!fullBuf){
   if(!opts?.copyFullPath||!initialEtag||typeof totalBytes!=='number'||!Number.isFinite(totalBytes)||totalBytes<=buffer.byteLength||totalBytes>COPY_ALL_MAX_BYTES)return
   if(copyBtn){
    copyBtn.disabled=true
    copyBtn.setAttribute('aria-busy','true')
    copyBtn.textContent=t('正在读取全文…|Loading full text…|全文を読み込み中…')
   }
   copyCtrl?.abort()
   const cc=new AbortController()
   copyCtrl=cc
   const mySeq=++copySeq
   const stale=()=>!isCopyActive()||cc.signal.aborted||mySeq!==copySeq
   try{
    const r=await response(opts.copyFullPath.slice(base.length),'GET',undefined,{Range:'bytes=0-'+(COPY_ALL_MAX_BYTES-1)},cc.signal)
    if(stale()){await r.body?.cancel().catch(()=>{});return}
    const ct=(r.headers.get('Content-Type')||'').split(';')[0].trim().toLowerCase()
    if(ct&&!ct.startsWith('text/')&&ct!=='application/json'&&ct!=='application/xml'){
     await r.body?.cancel().catch(()=>{})
     failCopy(t('读取完整原文失败，未复制；请稍后重试。|Failed to load full text; nothing was copied. Please try again.|全文の読み込みに失敗したためコピーを中止しました。しばらくしてからお試しください。'))
     return
    }
    const fullEtag=(r.headers.get('ETag')||'').trim()
    if(!fullEtag||fullEtag!==initialEtag){
     await r.body?.cancel().catch(()=>{})
     failCopy(t('文件版本已变化，未复制；请重新打开预览后再试。|File version changed; nothing was copied. Reopen preview and try again.|ファイルのバージョンが変更されたためコピーを中止しました。プレビューを開き直してお試しください。'))
     return
    }
    if(r.headers.get('X-Preview-Truncated')==='1'){
     await r.body?.cancel().catch(()=>{})
     failCopy(t('未能校验完整原文（文件已超过 1 MB 或传输被截断），未复制。|Could not verify full text (file exceeds 1 MB or transfer was truncated); nothing was copied.|全文の完全性を確認できなかったため（1 MB 超または転送中断）、コピーを中止しました。'))
     return
    }
    const {buffer:fetched,reachedCap}=await readBoundedPreview(r,COPY_ALL_MAX_BYTES,cc.signal)
    if(stale())return
    const totalHdrRaw=r.headers.get('X-Preview-Total-Bytes')
    const totalHdr=totalHdrRaw&&/^\d+$/.test(totalHdrRaw.trim())?Number(totalHdrRaw.trim()):NaN
    const clRaw=r.headers.get('Content-Length')
    const cl=clRaw&&/^\d+$/.test(clRaw.trim())?Number(clRaw.trim()):NaN
    let complete=false
    if(!reachedCap&&(!Number.isFinite(totalHdr)||totalHdr===totalBytes)&&fetched.byteLength===totalBytes&&totalBytes<=COPY_ALL_MAX_BYTES){
     if(r.status===206){
      const m=/^bytes\s+(\d+)-(\d+)\/(\d+)$/i.exec((r.headers.get('Content-Range')||'').trim())
      if(m&&Number(m[1])===0&&Number(m[3])===totalBytes&&Number(m[2])===totalBytes-1)complete=true
     }else if(r.status===200){
      if(!Number.isFinite(cl)||cl===totalBytes)complete=true
     }
    }
    if(!complete){
     failCopy(t('未能校验完整原文（文件已超过 1 MB 或传输被截断），未复制。|Could not verify full text (file exceeds 1 MB or transfer was truncated); nothing was copied.|全文の完全性を確認できなかったため（1 MB 超または転送中断）、コピーを中止しました。'))
     return
    }
    const headBytes=new Uint8Array(buffer)
    const fullBytes=new Uint8Array(fetched)
    if(fullBytes.length<headBytes.length){
     failCopy(t('未能校验完整原文（文件已超过 1 MB 或传输被截断），未复制。|Could not verify full text (file exceeds 1 MB or transfer was truncated); nothing was copied.|全文の完全性を確認できなかったため（1 MB 超または転送中断）、コピーを中止しました。'))
     return
    }
    for(let k=0;k<headBytes.length;k++){
     if(headBytes[k]!==fullBytes[k]){
      failCopy(t('文件版本已变化，未复制；请重新打开预览后再试。|File version changed; nothing was copied. Reopen preview and try again.|ファイルのバージョンが変更されたためコピーを中止しました。プレビューを開き直してお試しください。'))
      return
     }
    }
    verifiedFullBuf=fetched
    fullBuf=fetched
   }catch(e){
    if(stale())return
    if(e instanceof ApiError&&(e.status===401||e.status===403||e.status===404||e.status===410||e.status===429)){
     failCopy(message(e))
    }else{
     failCopy(t('读取完整原文失败，未复制；请稍后重试。|Failed to load full text; nothing was copied. Please try again.|全文の読み込みに失敗したためコピーを中止しました。しばらくしてからお試しください。'))
    }
    return
   }finally{
    if(copyCtrl===cc)copyCtrl=null
    if(copyBtn&&!ctrl.signal.aborted){
     copyBtn.disabled=false
     copyBtn.removeAttribute('aria-busy')
     copyBtn.textContent=copyAllLabel()
    }
   }
  }
  if(!fullBuf||!isCopyActive())return
  const fullText=decodeBytes(fullBuf)
  if(!fullText){
   failCopy(t('当前编码下文本内容为空，未复制。|Decoded text is empty under the current encoding; nothing was copied.|現在の文字コードではテキストが空のためコピーしませんでした。'))
   return
  }
  const clipboardUnavailable=typeof navigator==='undefined'||!navigator.clipboard?.writeText
  const copied=await copyStrict(fullText,'已复制全部文本|Copied full text|全文をコピーしました',false,restoreCopyFocus,{signal:ctrl.signal,isActive:isCopyActive})
  if(copied&&isCopyActive()){
   announceStatus(t('已复制全部文本|Copied full text|全文をコピーしました'))
  }else if(!copied&&isCopyActive()&&!document.querySelector('dialog.manualCopyDlg[open]')){
   failCopy(t(clipboardUnavailable
    ?'当前环境不支持自动写入剪贴板，未自动复制。|Automatic clipboard write is unavailable in this environment; nothing was copied.|この環境ではクリップボードへの自動書き込みを利用できません。自動コピーは行っていません。'
    :'浏览器拒绝或阻止了自动复制，未自动复制。|Automatic copy was denied or blocked by the browser; nothing was copied.|ブラウザにより自動コピーが拒否または制限されました。自動コピーは行っていません。'))
  }
  }finally{
   copyBusy=false
   if(hadCopyFocus&&isCopyActive()&&!document.querySelector('dialog.manualCopyDlg[open]')){
    const active=document.activeElement
    if(!active||active===document.body||!active.isConnected)restoreCopyFocus()
   }
  }
 }
 const partialNotice=()=>{
  const hasTotal=typeof totalBytes==='number'&&Number.isFinite(totalBytes)&&totalBytes>buffer.byteLength
  const totalTxt=hasTotal?size(totalBytes):''
  const l=lang()
  if(opts?.previewOnly){
   return hasTotal
    ?(l==='en'?`Showing first 512 KB (total file size ${totalTxt}); this share is preview-only with downloads disabled.`:l==='ja'?`先頭 512 KB のみ表示しています（ファイル合計 ${totalTxt}）。プレビュー専用のためダウンロードできません。`:`仅显示前 512 KB（文件总计 ${totalTxt}）；当前为仅预览模式，未开放下载。`)
    :t('仅显示前 512 KB；当前为仅预览模式，未开放下载。|Showing first 512 KB; this share is preview-only with downloads disabled.|先頭 512 KB のみ表示しています。プレビュー専用のためダウンロードできません。')
  }
  return hasTotal
   ?(l==='en'?`Showing first 512 KB (total file size ${totalTxt}); download the file to view the full content.`:l==='ja'?`先頭 512 KB のみ表示しています（ファイル合計 ${totalTxt}）。全文はダウンロードしてご確認ください。`:`仅显示前 512 KB（文件总计 ${totalTxt}）；如需查看完整内容请下载。`)
   :t('仅显示前 512 KB；如需查看完整内容请下载。|Showing first 512 KB; download the file to view the full content.|先頭 512 KB のみ表示しています。全文はダウンロードしてご確認ください。')
 }
 let cachedEnc=''
 let cachedRaw=''
 let cachedText=''
 let cachedLines:string[]=[]
 let cachedSpans:HlSpan[]|null=null
 let cachedDowngraded=false
 let activePre:HTMLPreElement|null=null
 const applyPreWrapState=(pre:HTMLPreElement)=>{
  pre.className=wordWrap?'wrap':'codeScroll'
  if(wordWrap){
   pre.removeAttribute('tabindex')
   pre.removeAttribute('role')
   pre.removeAttribute('aria-label')
   pre.scrollLeft=0
  }else{
   pre.tabIndex=0
   pre.setAttribute('role','region')
   pre.setAttribute('aria-label',t('文本内容（不自动换行，支持键盘横向滚动）|Text content (word wrap off, keyboard horizontally scrollable)|テキスト内容（折り返しオフ・キーボード横スクロール対応）'))
  }
 }
 const toggleWordWrap=()=>{
  const pre=activePre&&activePre.isConnected&&area.contains(activePre)?activePre:null
  if(!pre){
   wordWrap=!wordWrap
   render()
   announceWrap()
   return
  }
  const prevScrollTop=body.scrollTop
  const bodyRect=body.getBoundingClientRect()
  const preRectBefore=pre.getBoundingClientRect()
  const bodyMaxScrollBefore=Math.max(0,body.scrollHeight-body.clientHeight)
  const preTopInBodyBefore=preRectBefore.top-bodyRect.top+prevScrollTop
  const offsetInPreBefore=prevScrollTop-preTopInBodyBefore
  const preHeightBefore=pre.scrollHeight
  const focusWasInPre=Boolean(document.activeElement&&(document.activeElement===pre||pre.contains(document.activeElement)))
  const focusWasOnToggle=document.activeElement===wrapToggle
  let anchorNode:Node|null=null
  let anchorOffset=0
  let anchorRelY=0
  const visLeft=Math.max(preRectBefore.left,bodyRect.left)
  const visRight=Math.min(preRectBefore.right,bodyRect.right)
  const visTop=Math.max(preRectBefore.top,bodyRect.top)
  const visBottom=Math.min(preRectBefore.bottom,bodyRect.bottom)
  if(offsetInPreBefore>0&&visRight>visLeft&&visBottom>visTop){
   const probeX=visLeft+Math.min(12,(visRight-visLeft)/2)
   const probeY=visTop+Math.min(12,(visBottom-visTop)/2)
   const doc=document as unknown as {
    caretPositionFromPoint?:(x:number,y:number)=>{offsetNode?:Node|null;offset:number}|null
    caretRangeFromPoint?:(x:number,y:number)=>Range|null
   }
   let probeNode:Node|null=null
   let probeOff=0
   try{
    const pos=doc.caretPositionFromPoint?.(probeX,probeY)
    if(pos?.offsetNode){probeNode=pos.offsetNode;probeOff=pos.offset}
    else{
     const rng=doc.caretRangeFromPoint?.(probeX,probeY)
     if(rng?.startContainer){probeNode=rng.startContainer;probeOff=rng.startOffset}
    }
   }catch{}
   if(probeNode&&pre.contains(probeNode)){
    try{
     const r=document.createRange()
     const maxOff=probeNode.nodeType===Node.TEXT_NODE?(probeNode.textContent?.length||0):probeNode.childNodes.length
     if(probeNode.nodeType===Node.TEXT_NODE&&maxOff>0){
      const s=Math.max(0,Math.min(probeOff,maxOff-1))
      r.setStart(probeNode,s)
      r.setEnd(probeNode,s+1)
      const rect=r.getBoundingClientRect()
      if(rect.height>0){anchorNode=probeNode;anchorOffset=s;anchorRelY=rect.top-bodyRect.top}
     }else{
      const clamped=Math.max(0,Math.min(probeOff,maxOff))
      r.setStart(probeNode,clamped)
      r.collapse(true)
      const rect=r.getBoundingClientRect()
      if(rect.height>0){anchorNode=probeNode;anchorOffset=clamped;anchorRelY=rect.top-bodyRect.top}
     }
    }catch{}
   }
  }
  wordWrap=!wordWrap
  syncToggles(true)
  applyPreWrapState(pre)
  const maxTop=Math.max(0,body.scrollHeight-body.clientHeight)
  if(offsetInPreBefore<=0){
   body.scrollTop=Math.max(0,Math.min(maxTop,prevScrollTop))
  }else{
   let scrollRestored=false
   if(anchorNode&&pre.contains(anchorNode)){
    try{
     const r=document.createRange()
     const maxOff=anchorNode.nodeType===Node.TEXT_NODE?(anchorNode.textContent?.length||0):anchorNode.childNodes.length
     if(anchorNode.nodeType===Node.TEXT_NODE&&maxOff>0){
      const s=Math.max(0,Math.min(anchorOffset,maxOff-1))
      r.setStart(anchorNode,s)
      r.setEnd(anchorNode,s+1)
     }else{
      r.setStart(anchorNode,Math.max(0,Math.min(anchorOffset,maxOff)))
      r.collapse(true)
     }
     const newRect=r.getBoundingClientRect()
     const bodyRectAfter=body.getBoundingClientRect()
     if(newRect.height>0){
      const delta=(newRect.top-bodyRectAfter.top)-anchorRelY
      body.scrollTop=Math.max(0,Math.min(maxTop,body.scrollTop+delta))
      scrollRestored=true
     }
    }catch{}
   }
   if(!scrollRestored){
    const bodyRectAfter=body.getBoundingClientRect()
    const preRectAfter=pre.getBoundingClientRect()
    const preTopInBodyAfter=preRectAfter.top-bodyRectAfter.top+body.scrollTop
    const preScrollableBefore=Math.max(1,preHeightBefore-Math.min(body.clientHeight,preHeightBefore))
    const preScrollableAfter=Math.max(0,pre.scrollHeight-Math.min(body.clientHeight,pre.scrollHeight))
    const ratio=bodyMaxScrollBefore>0&&prevScrollTop>=bodyMaxScrollBefore-1?1:Math.max(0,Math.min(1,offsetInPreBefore/preScrollableBefore))
    body.scrollTop=Math.max(0,Math.min(maxTop,preTopInBodyAfter+ratio*preScrollableAfter))
   }
  }
  if(wrapToggle&&wrapToggle.isConnected&&!wrapToggle.hidden&&!wrapToggle.disabled){
   const active=document.activeElement
   if(focusWasOnToggle||focusWasInPre||!active||active===document.body||!active.isConnected){
    if(active!==wrapToggle)wrapToggle.focus({preventScroll:true})
   }
  }
  announceWrap()
 }
 const render=()=>{
 if(cachedEnc!==coding.value){
  cachedEnc=coding.value
  cachedRaw=decodeBytes(buffer)
  cachedLines=cachedRaw.split(/\r?\n/)
  cachedText=cachedLines.join('\n')
  if(codeLang){
   if(cachedText.length>HIGHLIGHT_MAX_CHARS||cachedLines.length>HIGHLIGHT_MAX_LINES){
    cachedSpans=null
    cachedDowngraded=true
   }else{
    cachedSpans=tokenizeCode(cachedText,codeLang)
    cachedDowngraded=cachedSpans===null
   }
  }else{
   cachedSpans=null
   cachedDowngraded=false
  }
 }
 const text=cachedRaw
 const q=find.value.toLocaleLowerCase()
 const showingPlainPre=!(isCSV&&renderCSV)&&!(buffer.byteLength===0&&!partial)&&!(renderMD&&!q)
 syncToggles(showingPlainPre)
 if(isCSV&&renderCSV){
  activePre=null
  const parsed=parseCSV(text,CSV_MAX_ROWS)
  const notices:HTMLElement[]=[]
  if(opts?.notice)notices.push(hint(opts.notice))
  if(partial)notices.push(h('p','muted wrap',partialNotice()))
  if(parsed.truncated)notices.push(hint(opts?.previewOnly
   ?'CSV 表格仅展示前 1,000 行；当前为仅预览模式，未开放下载。|CSV table shows the first 1,000 rows; this share is preview-only with downloads disabled.|CSV テーブルは先頭 1,000 行のみ表示しています。プレビュー専用のためダウンロードできません。'
   :'CSV 表格仅展示前 1,000 行；如需查看完整内容请下载。|CSV table shows the first 1,000 rows; download the file for the full dataset.|CSV テーブルは先頭 1,000 行のみ表示しています。全データはダウンロードしてご確認ください。'))
  if(!parsed.rows.length){
   area.replaceChildren(...notices,hint(empty))
   return
  }
  const headRow=parsed.rows[0]
  const dataRows=parsed.rows.slice(1)
  const shownRows=q?dataRows.filter(r=>r.some(cell=>cell.toLocaleLowerCase().includes(q))):dataRows
  if(q)notices.push(hint(shownRows.length+' '+t('行|rows|行')))
  let colCount=Math.max(headRow.length,1)
  for(const r of shownRows)if(r.length>colCount)colCount=r.length
  const table=h('table','mdTable csvTable')
  const thead=document.createElement('thead')
  const htr=document.createElement('tr')
  for(let c=0;c<colCount;c++){
   const th=document.createElement('th')
   th.scope='col'
   th.textContent=headRow[c]??''
   htr.append(th)
  }
  thead.append(htr)
  const tbody=document.createElement('tbody')
  for(const r of shownRows){
   const tr=document.createElement('tr')
   for(let c=0;c<colCount;c++){
    const td=document.createElement('td')
    td.textContent=r[c]??''
    tr.append(td)
   }
   tbody.append(tr)
  }
  table.append(thead,tbody)
  const wrap=h('div','tableScroll',table)
  wrap.tabIndex=0
  wrap.setAttribute('role','region')
  wrap.setAttribute('aria-label',t('CSV 表格预览（支持横向滚动）|CSV table preview (horizontally scrollable)|CSV テーブルプレビュー（横スクロール対応）'))
  area.replaceChildren(...notices,wrap)
  return
 }
 if(buffer.byteLength===0&&!partial){
  activePre=null
  area.replaceChildren(...(opts?.notice?[hint(opts.notice)]:[]),hint('此文件为空|This file is empty|このファイルは空です'))
  return
 }
 const matchedIdx:number[]=[]
 if(q){
  for(let li=0;li<cachedLines.length;li++){
   if(cachedLines[li].toLocaleLowerCase().includes(q))matchedIdx.push(li)
  }
 }
 let result:HTMLElement
 if(renderMD&&!q){
  activePre=null
  result=markdown(text)
 }else{
  const pre=h('pre')
  if(cachedSpans){
   if(q)pre.append(buildFilteredHighlightedFragment(cachedText,cachedLines,cachedSpans,matchedIdx))
   else pre.append(buildHighlightedFragment(cachedText,cachedSpans))
  }else{
   pre.textContent=q?matchedIdx.map(li=>cachedLines[li]).join('\n'):cachedText
  }
  applyPreWrapState(pre)
  activePre=pre
  result=pre
 }
 area.replaceChildren(...(opts?.notice?[hint(opts.notice)]:[]),...(partial?[h('p','muted wrap',partialNotice())]:[]),...(cachedDowngraded&&!(renderMD&&!q)?[hint('文件较大，已以纯文本显示以保证浏览流畅。|Large code file; showing plain text to keep preview responsive.|ファイルが大きいため、快適に表示できるようプレーンテキストで表示しています。')]:[]),...(q?[hint(matchedIdx.length+' '+t('行|lines|行'))]:[]),result)
 }
 coding.onchange=render
 find.oninput=()=>{if(!findIme.active)render()}
 find.addEventListener('compositionend',()=>render(),{signal:ctrl.signal})
 if(!coding.isConnected)tools.append(coding,find)
 if(isMD&&!mdToggle){
  mdToggle=btn('原文 / 排版|Source / Rendered|原文 / 表示',()=>{renderMD=!renderMD;render()})
  tools.append(mdToggle)
 }
 if(isCSV&&!csvToggle){
  csvToggle=btn('表格 / 原文|Table / Source|表 / 原文',()=>{renderCSV=!renderCSV;render()})
  tools.append(csvToggle)
 }
 if(!wrapToggle){
  wrapToggle=btn('自动换行：开|Word wrap: On|折り返し：オン',toggleWordWrap,'outline')
  tools.append(wrapToggle)
 }
 if(canCopyAll&&!copyBtn){
  copyBtn=btn('复制全部|Copy all|すべてコピー',()=>{void runCopyAll()},'outline')
  tools.append(copyBtn)
 }
 render()
 if(focusAfterRetry&&canRecoverPreviewFocus(dialog,body)){
  focusAfterRetry=false
  if(find.isConnected)find.focus({preventScroll:true})
  else if(coding.isConnected)coding.focus({preventScroll:true})
 }else{
  focusAfterRetry=false
 }
 }
 const run=async()=>{
  if(ctrl.signal.aborted||(dialog&&!dialog.open))return
  reqCtrl?.abort()
  const rc=new AbortController()
  reqCtrl=rc
  const seq=++reqSeq
  body.replaceChildren(h('div','loading',t('加载中…|Loading…|読み込み中…')))
  try{
   const r=await response(path.slice(base.length),'GET',undefined,{Range:'bytes=0-524287'},rc.signal)
   if(ctrl.signal.aborted||rc.signal.aborted||seq!==reqSeq||(dialog&&!dialog.open))return
   const ct=(r.headers.get('Content-Type')||'').split(';')[0].trim().toLowerCase()
   if(opts?.onNonText&&ct&&!ct.startsWith('text/')&&ct!=='application/json'&&ct!=='application/xml'){
    await r.body?.cancel().catch(()=>{})
    if(!ctrl.signal.aborted&&!rc.signal.aborted&&seq===reqSeq&&(!dialog||dialog.open))opts.onNonText()
    return
   }
   const {buffer,reachedCap}=await readBoundedPreview(r,TEXT_PREVIEW_CAP,rc.signal)
   if(ctrl.signal.aborted||rc.signal.aborted||seq!==reqSeq||(dialog&&!dialog.open))return
   const crRaw=r.headers.get('Content-Range')||''
   const clRaw=r.headers.get('Content-Length')
   const cl=clRaw&&/^\d+$/.test(clRaw.trim())?Number(clRaw.trim()):NaN
   const totalHdrRaw=r.headers.get('X-Preview-Total-Bytes')
   const totalHdr=totalHdrRaw&&/^\d+$/.test(totalHdrRaw.trim())?Number(totalHdrRaw.trim()):NaN
   let totalBytes=Number.isFinite(totalHdr)?totalHdr:NaN
   if(r.status===206){
    const m=/^bytes\s+(\d+)-(\d+)\/(\d+|\*)$/i.exec(crRaw.trim())
    if(!m){
     throw new ApiError(503,{code:'preview_read_interrupted',message:''})
    }
    const start=Number(m[1]),end=Number(m[2])
    const expectedChunk=end-start+1
    if(start!==0||end<0||buffer.byteLength<expectedChunk){
     throw new ApiError(503,{code:'preview_read_interrupted',message:''})
    }
    if(!Number.isFinite(totalBytes)&&m[3]!=='*')totalBytes=Number(m[3])
   }else{
    if(Number.isFinite(cl)&&!reachedCap&&cl<=TEXT_PREVIEW_CAP&&buffer.byteLength<cl){
     throw new ApiError(503,{code:'preview_read_interrupted',message:''})
    }
    if(!Number.isFinite(totalBytes)&&Number.isFinite(cl))totalBytes=cl
   }
   const etagRaw=(r.headers.get('ETag')||'').trim()
   const partial=r.headers.get('X-Preview-Truncated')==='1'||reachedCap||(Number.isFinite(totalBytes)&&totalBytes>buffer.byteLength)
   show(buffer,partial,Number.isFinite(totalBytes)&&totalBytes>0?totalBytes:undefined,etagRaw)
  }catch(e){
   if(ctrl.signal.aborted||rc.signal.aborted||seq!==reqSeq||(dialog&&!dialog.open))return
   const shouldFocus=focusAfterRetry&&canRecoverPreviewFocus(dialog,body)
   focusAfterRetry=false
   if(opts?.onNonText&&e instanceof ApiError&&(e.code==='transcoding'||e.code==='transcode_disabled'||e.code==='probe'||e.status===415)){
    opts.onNonText()
    return
   }
   if(opts?.isPublic&&e instanceof ApiError&&e.code==='password_required'){
    const errMsg=message(e)
    const errKey='pwd:'+errMsg
    const unlockBtn=btn('重新验证分享密码|Unlock link again|パスワードを再入力',()=>{dialog?.close();opts.onAuthLost?.()},'outline')
    const st=h('div','mediaStatus stack',h('p','wrap',errMsg),h('div','row mediaActions',unlockBtn))
    if(errKey!==lastAlertKey){lastAlertKey=errKey;st.setAttribute('role','alert')}
    body.replaceChildren(st)
    if(shouldFocus)unlockBtn.focus({preventScroll:true})
    return
   }
   if(e instanceof ApiError&&(e.status===401||e.status===403||e.status===404||e.status===410||e.status===429)){
    const errMsg=message(e)
    const errKey='auth:'+e.status+':'+errMsg
    const st=h('div','mediaStatus stack',h('p','wrap',errMsg))
    if(errKey!==lastAlertKey){lastAlertKey=errKey;st.setAttribute('role','alert')}
    body.replaceChildren(st)
    if(shouldFocus)dialog?.querySelector<HTMLElement>('button:not(:disabled)')?.focus({preventScroll:true})
    return
   }
   const shownErr=(!(e instanceof ApiError)||e.status===502||e.status===504)?new ApiError(503,{code:'preview_read_interrupted',message:''}):e
   const errMsg=message(shownErr)
   const errKey='err:'+errMsg
   const errEl=h('div','error',errMsg)
   if(errKey!==lastAlertKey){lastAlertKey=errKey;errEl.setAttribute('role','alert')}
   const retryBtn=btn(retry,()=>{focusAfterRetry=true;void run()},'outline')
   body.replaceChildren(errEl,retryBtn)
   if(shouldFocus)retryBtn.focus({preventScroll:true})
  }finally{
   if(reqCtrl===rc)reqCtrl=null
  }
 }
 void run()
}

export interface ArchiveViewOptions{
 readOnly?:boolean
 previewOnly?:boolean
 isPublic?:boolean
 onAuthLost?:()=>void
 signal?:AbortSignal
}

export function archiveView(body:HTMLElement,src:(action:string)=>string,opts?:ArchiveViewOptions){
 const ctrl=new AbortController()
 let reqCtrl:AbortController|null=null
 let reqSeq=0
 let focusAfterRetry=false
 let lastAlertKey=''
 const dialog=body.closest('dialog')
 const abort=()=>{ctrl.abort();reqCtrl?.abort();reqCtrl=null}
 dialog?.addEventListener('close',abort,{once:true})
 opts?.signal?.addEventListener('abort',abort,{once:true})
 const readOnly=!!opts?.readOnly||!!opts?.previewOnly||!!opts?.isPublic
 const run=async()=>{
  if(ctrl.signal.aborted||(dialog&&!dialog.open))return
  reqCtrl?.abort()
  const rc=new AbortController()
  reqCtrl=rc
  const seq=++reqSeq
  body.replaceChildren(h('div','loading',t('加载中…|Loading…|読み込み中…')))
  try{
   const r=await api<{items?:Array<{name:string;size:number;modifiedAt?:string}>}>(src('archive').slice(base.length),'GET',undefined,rc.signal)
   if(ctrl.signal.aborted||rc.signal.aborted||seq!==reqSeq||(dialog&&!dialog.open))return
   if(!r||!Array.isArray(r.items)){
    throw new ApiError(503,{code:'archive_read_interrupted',message:''})
   }
   lastAlertKey=''
   const entries=r.items
 const box=div(),path=row(),filter=input('entry','search')
 path.classList.add('archivePath')
 filter.placeholder=t('查找压缩包内的文件|Search archive|アーカイブを検索')
 filter.setAttribute('aria-label',t('查找压缩包内的文件|Search archive|アーカイブを検索'))
 const filterIme=trackIme(filter,ctrl.signal)
 const noticeText=opts?.previewOnly
  ?'仅预览分享：仅可浏览 ZIP 目录结构，不提供单个条目或压缩包下载（无法阻止截图或录屏）。|Preview-only share: ZIP directory preview only; downloading entries or the archive is disabled (cannot prevent screenshots or recording).|プレビュー専用共有：ZIP内のディレクトリ構成のみ閲覧できます。個別ファイル・アーカイブのダウンロードは無効です（画面キャプチャは防げません）。'
  :opts?.isPublic
  ?'可以浏览 ZIP 目录或下载完整压缩包。无法单独打开或下载包内文件。|You can browse the ZIP directory or download the entire archive. You cannot open or download individual files inside it.|ZIP 内の一覧を確認したり、ZIP 全体をダウンロードしたりできます。中のファイルを個別に開いたりダウンロードしたりすることはできません。'
  :''
 const banner=noticeText?h('p','archiveBanner wrap',t(noticeText)):null
 const area=h('section','reading stack',banner,filter,path,box)
 let curDir=''
 function show(dir:string,focusAfter?:'dir'){
 curDir=dir
 const parts=dir.split('/').filter(Boolean)
 const rootBtn=btn('ZIP',()=>{filter.value='';show('','dir')},'outline')
 rootBtn.setAttribute('aria-label',t('压缩包根目录|Archive root|アーカイブのルート'))
 if(!parts.length)rootBtn.setAttribute('aria-current','location')
 path.replaceChildren(rootBtn)
 let prefix=''
 let lastCrumb:HTMLButtonElement=rootBtn
 parts.forEach((part,idx)=>{
 prefix+=part+'/'
 const p=prefix
 const crumbBtn=btn(part,()=>show(p,'dir'),'outline')
 if(idx===parts.length-1)crumbBtn.setAttribute('aria-current','location')
 lastCrumb=crumbBtn
 path.append('›',crumbBtn)
 })
 const folders=new Set<string>(),items:HTMLElement[]=[]
 for(const file of entries){
 if(!file.name.startsWith(dir))continue
 const rest=file.name.slice(dir.length)
 if(filter.value&&!rest.toLowerCase().includes(filter.value.toLowerCase()))continue
 if(!filter.value&&rest.includes('/'))folders.add(rest.split('/')[0])
 else{
  const meta=size(file.size)+(file.modifiedAt?' · '+date(file.modifiedAt):'')
  if(readOnly)items.push(h('div','row archiveRow',h('span','wrap',rest),h('small','end muted',meta)))
  else{
   const dlBtn=btn(rest,()=>download(param(src('download'),'entry',file.name),rest.split('/').pop()),'outline archiveItemBtn')
   dlBtn.setAttribute('aria-label',`${t('下载压缩包内文件|Download archive entry|アーカイブ内ファイルをダウンロード')}：${rest}`)
   items.push(h('div','row archiveRow',dlBtn,h('small','end muted',meta)))
  }
 }
 }
 const folderBtns=Array.from(folders).sort().map(k=>{
  const b=btn('▰ '+k,()=>show(dir+k+'/','dir'),'outline archiveItemBtn')
  b.setAttribute('aria-label',`${t('打开压缩包目录|Open archive folder|アーカイブ内フォルダを開く')}：${k}`)
  return b
 })
 box.replaceChildren(...folderBtns,...items)
 if(!box.childElementCount){
  const emptyText=!entries.length
   ?'此压缩包为空，不包含可预览的文件。|This archive is empty and contains no previewable files.|このアーカイブは空で、プレビュー可能なファイルはありません。'
   :filter.value
    ?'未找到匹配的压缩包条目。|No matching entries found in this archive.|一致するアーカイブ項目が見つかりません。'
    :empty
  box.append(hint(emptyText))
 }
 if(focusAfter==='dir'&&(!dialog||dialog.open)){
  const nextFocus=box.querySelector<HTMLElement>('button:not(:disabled)')||lastCrumb||filter
  nextFocus.focus({preventScroll:true})
 }
 }
 filter.oninput=()=>{if(!filterIme.active)show(curDir)}
 filter.addEventListener('compositionend',()=>show(curDir),{signal:ctrl.signal})
 show('')
   body.replaceChildren(area)
   if(focusAfterRetry&&canRecoverPreviewFocus(dialog,body)){
    focusAfterRetry=false
    if(filter.isConnected)filter.focus({preventScroll:true})
    else body.querySelector<HTMLElement>('button:not(:disabled)')?.focus({preventScroll:true})
   }else{
    focusAfterRetry=false
   }
  }catch(e){
   if(ctrl.signal.aborted||rc.signal.aborted||seq!==reqSeq||(dialog&&!dialog.open))return
   const shouldFocus=focusAfterRetry&&canRecoverPreviewFocus(dialog,body)
   focusAfterRetry=false
   if(opts?.isPublic&&e instanceof ApiError&&e.code==='password_required'){
    const errMsg=message(e)
    const errKey='pwd:'+errMsg
    const unlockBtn=btn('重新验证分享密码|Unlock link again|パスワードを再入力',()=>{dialog?.close();opts.onAuthLost?.()},'outline')
    const st=h('div','mediaStatus stack',h('p','wrap',errMsg),h('div','row mediaActions',unlockBtn))
    if(errKey!==lastAlertKey){lastAlertKey=errKey;st.setAttribute('role','alert')}
    body.replaceChildren(st)
    if(shouldFocus)unlockBtn.focus({preventScroll:true})
    return
   }
   if(e instanceof ApiError&&(e.status===401||e.status===403||e.status===404||e.status===410||e.status===429)){
    const errMsg=message(e)
    const errKey='auth:'+e.status+':'+errMsg
    const st=h('div','mediaStatus stack',h('p','wrap',errMsg))
    if(errKey!==lastAlertKey){lastAlertKey=errKey;st.setAttribute('role','alert')}
    body.replaceChildren(st)
    if(shouldFocus)dialog?.querySelector<HTMLElement>('button:not(:disabled)')?.focus({preventScroll:true})
    return
   }
   const shownErr=(!(e instanceof ApiError)||e.status===502||e.status===504)?new ApiError(503,{code:'archive_read_interrupted',message:''}):e
   const errMsg=message(shownErr)
   const errKey='err:'+errMsg
   const errEl=h('div','error',errMsg)
   if(errKey!==lastAlertKey){lastAlertKey=errKey;errEl.setAttribute('role','alert')}
   const retryBtn=btn(retry,()=>{focusAfterRetry=true;void run()},'outline')
   body.replaceChildren(errEl,retryBtn)
   if(shouldFocus)retryBtn.focus({preventScroll:true})
  }finally{
   if(reqCtrl===rc)reqCtrl=null
  }
 }
 void run()
}

const RESUME_STORAGE_KEY='drive.playback.resume'
const RESUME_MAX_ITEMS=64
type ResumeRecord={t:number;u:number}

function formatClock(sec:number){
 const total=Math.max(0,Math.floor(sec))
 const hrs=Math.floor(total/3600)
 const mins=Math.floor((total%3600)/60)
 const secs=total%60
 const pad=(n:number)=>String(n).padStart(2,'0')
 return hrs>0?`${hrs}:${pad(mins)}:${pad(secs)}`:`${pad(mins)}:${pad(secs)}`
}

function readResumeStore():Record<string,ResumeRecord>{
 try{
  const raw=localStorage.getItem(RESUME_STORAGE_KEY)
  if(!raw)return {}
  const parsed=JSON.parse(raw)
  return parsed&&typeof parsed==='object'&&!Array.isArray(parsed)?parsed:{}
 }catch{return {}}
}

function readSavedResume(key:string):number{
 if(!key)return 0
 const rec=readResumeStore()[key]
 return rec&&Number.isFinite(rec.t)&&rec.t>=5?rec.t:0
}

function writeSavedResume(key:string,sec:number){
 if(!key||!Number.isFinite(sec)||sec<5)return
 try{
  const store=readResumeStore()
  store[key]={t:Math.floor(sec),u:Date.now()}
  const entries=Object.entries(store)
  if(entries.length>RESUME_MAX_ITEMS){
   entries.sort((a,b)=>(b[1]?.u||0)-(a[1]?.u||0))
   const trimmed:Record<string,ResumeRecord>={}
   for(const [k,v] of entries.slice(0,RESUME_MAX_ITEMS))trimmed[k]=v
   localStorage.setItem(RESUME_STORAGE_KEY,JSON.stringify(trimmed))
  }else{
   localStorage.setItem(RESUME_STORAGE_KEY,JSON.stringify(store))
  }
 }catch{}
}

function clearSavedResume(key:string){
 if(!key)return
 try{
  const store=readResumeStore()
  if(Object.hasOwn(store,key)){
   delete store[key]
   localStorage.setItem(RESUME_STORAGE_KEY,JSON.stringify(store))
  }
 }catch{}
}

function browserCanDecodeHEVC(el:HTMLMediaElement):boolean|undefined{
 const probes=['video/mp4; codecs="hvc1.1.6.L93.B0"','video/mp4; codecs="hev1.1.6.L93.B0"']
 try{
  if(typeof MediaSource!=='undefined'&&typeof MediaSource.isTypeSupported==='function'&&probes.some(p=>MediaSource.isTypeSupported(p)))return true
  const support=probes.map(p=>el.canPlayType(p))
  if(support.some(s=>s==='probably'||s==='maybe'))return true
  if(support.every(s=>s===''))return false
 }catch{/* An unavailable capability check must not block playback. */}
 return undefined
}

function isAuthLoss(e:unknown){
 return e instanceof ApiError&&(e.status===401||e.status===404||e.status===410||e.status===429||(e.status===403&&e.code!=='ticket_expired'))
}

function isSubtitleAuthLoss(e:unknown){
 return e instanceof ApiError&&(e.status===401||e.status===410||(e.status===403&&e.code!=='ticket_expired'))
}

function knownDuration(el:HTMLMediaElement):number{
 return Number.isFinite(el.duration)&&el.duration>0?el.duration:0
}

function isResumeOutOfBounds(pos:number,dur:number):boolean{
 if(!Number.isFinite(pos)||pos<5)return true
 if(dur<=0)return false
 return pos>=dur||(dur>15&&pos>=dur-5)
}

function isStorageUnavailableErr(e:unknown){
 return e instanceof ApiError&&(e.status===503||e.code==='offline'||e.code==='pool_unavailable'||e.code==='storage'||e.code==='mount')
}

export interface MediaControlOptions{
 fileKey?:string
 fileKeyBase?:string
 previewOnly?:boolean
 onDownload?:()=>void
 isPinnedVersion?:boolean
 isHistoricalVersion?:boolean
 initialVersionId?:string
 onSpeedChange?:(rate:number)=>void
 onTrackUnavailable?:(info:{reason:string;permanent:boolean})=>boolean|void
 onTrackReady?:()=>void
}

interface SubtitleTrackItem{
 id:string
 name:string
 label?:string
 format?:string
}

export function mediaControls(kind:'audio'|'video',player:HTMLMediaElement,body:HTMLElement,tools:HTMLElement,src:(s:string)=>string,isPublic:boolean,onAuthLost?:()=>void,opts?:MediaControlOptions){
 const publicPreviewOnly=isPublic&&opts?.previewOnly
 if(publicPreviewOnly)player.setAttribute('controlslist','nodownload')
 const nativeHLS=kind==='video'&&Boolean(player.canPlayType('application/vnd.apple.mpegurl')||player.canPlayType('application/x-mpegurl'))
 const modeLabels:Record<string,string>={
  '':kind==='video'&&!nativeHLS?'自动（直出 / MP4 转封装）|Auto (Direct / MP4 remux)|自動（直接 / MP4 再多重化）':'自动|Auto|自動',
  ...(nativeHLS?{hls:'HLS 流式播放|HLS streaming|HLS ストリーミング'}:{}),
  ...(kind==='video'?{remux:'仅转封装（MP4）|Remux (MP4)|再多重化（MP4）','audio-track':'转换音轨（MP4）|Convert audio track (MP4)|音声変換（MP4）',transcode:'完整转码（720p MP4）|Transcode (720p MP4)|再エンコード（720p MP4）'}:{}),
  audio:'仅音频（M4A）|Audio only (M4A)|音声のみ（M4A）'
 }
 const modes=select('mode',modeLabels)
 modes.setAttribute('aria-label',t('播放方式|Playback mode|再生方式'))
 const status=h('div','mediaStatus stack')
 const srLive=h('span','srOnly')
 srLive.setAttribute('aria-live','polite')
 srLive.setAttribute('aria-atomic','true')
 const announce=(text:string)=>{srLive.textContent='';queueMicrotask(()=>{if(!disposed)srLive.textContent=text})}
 const dialog=body.closest('dialog')
 if(dialog)dialog.dataset.mediaActive='1'
 const isTopDialog=():boolean=>{
  if(!dialog?.open)return false
  const openDialogs=document.querySelectorAll('dialog[open]')
  return openDialogs[openDialogs.length-1]===dialog
 }
 const fileKeyBase=opts?.fileKeyBase||''
 const makeFileKey=(ver:string)=>fileKeyBase?(ver?`${fileKeyBase}:${ver}`:''):(opts?.fileKey||'')
 let observedVersionId=opts?.initialVersionId||'',observedJobId='',versionChangedNotice=false
 let activeFileKey=makeFileKey(observedVersionId)
 const savedInitial=readSavedResume(activeFileKey)
 let resumeTime=0,pendingRestoreTime=0,pendingSavedResume=savedInitial,resumePromptHandled=savedInitial<5,lastSavedAt=0
 let lastFlushedKey='',lastFlushedSec=-1,lastKnownDuration=0
 let sequence=0,activeMetaSeq=0,activeMetaUrl='',activeMetaDuration=0,retryTimer=0,renewTimer=0,authTimer=0,lastAuthCheck=0
 let expires=0,nextRenewAt=0,renewFailures=0,currentUrl=''
 let starting=false,renewing=false,renewBlocking=false,resumeAfterRenew=false,revoked=false,disposed=false,ticketErrorRetries=0
 let loadedOnce=false,hasLoadedMetadata=false,suppressNextPause=false,wantPlaying=true,autoTriedFallback=false,focusAfterStatusAction=false
 let internalSeekTarget:number|null=null,internalSeekIsResume=false
 let runCtrl:AbortController|null=null,renewCtrl:AbortController|null=null,authCtrl:AbortController|null=null,errCtrl:AbortController|null=null
 let infoDlg:HTMLDialogElement|null=null,infoCtrl:AbortController|null=null,helpDlg:HTMLDialogElement|null=null
 let subItems:SubtitleTrackItem[]=[],subSelect:HTMLSelectElement|null=null,subRetryBtn:HTMLButtonElement|null=null
 let subListCtrl:AbortController|null=null,subCtrl:AbortController|null=null
 let subSeq=0,subListSeq=0,trackLoadPending=false,subListFailed=false
 let activeTrackEl:HTMLTrackElement|null=null,activeSubUrl='',activeSubId='',desiredSubId=''
 let internalTrackChange=false
 let videoShellEl:HTMLElement|null=null
 let syncVideoBar:(()=>void)|null=null
 let disableVideoBar:(()=>void)|null=null
 let toggleVideoFullscreen:(()=>void)|null=null
 let videoNativeBtn:HTMLButtonElement|null=null
 const dialogKeyCtrl=new AbortController()
 const playerIme=dialog?trackIme(dialog,dialogKeyCtrl.signal):null
 const closeInfoModal=()=>{
  infoCtrl?.abort();infoCtrl=null
  const dlg=infoDlg;infoDlg=null
  if(dlg?.open)dlg.close()
 }
 const closeHelpModal=()=>{
  const dlg=helpDlg;helpDlg=null
  if(dlg?.open)dlg.close()
 }
 const updateVideoPoster=(ver:string)=>{
  if(!isPublic&&player instanceof HTMLVideoElement){
   player.poster=ver?param(src('thumbnail'),'v',ver):src('thumbnail')
  }
 }

 const applyActiveSubtitle=()=>{
  const trackEl=activeTrackEl
  const tr=trackEl?.track
  if(disposed||revoked||!desiredSubId||activeSubId!==desiredSubId||!trackEl||!tr)return
  if(trackEl.readyState===3){
   clearSubtitle()
   if(subSelect)subSelect.value=''
   return
  }
  if(trackEl.readyState===2)trackLoadPending=false
  internalTrackChange=true
  try{tr.mode='showing'}finally{internalTrackChange=false}
 }

 const clearSubtitleTrack=()=>{
  trackLoadPending=false
  internalTrackChange=true
  try{
   for(let i=0;i<player.textTracks.length;i++)player.textTracks[i].mode='disabled'
   activeTrackEl?.remove();activeTrackEl=null
   player.querySelectorAll('track').forEach(el=>el.remove())
  }finally{
   internalTrackChange=false
  }
  if(activeSubUrl){URL.revokeObjectURL(activeSubUrl);activeSubUrl=''}
  activeSubId=''
 }

 const clearSubtitle=()=>{
  subSeq++
  desiredSubId=''
  subCtrl?.abort();subCtrl=null
  clearSubtitleTrack()
 }

 const disableSubtitleControls=()=>{
  subListSeq++
  subListCtrl?.abort();subListCtrl=null
  subListFailed=false
  clearSubtitle()
  subItems=[]
  if(subSelect){subSelect.value='';subSelect.disabled=true}
  if(subRetryBtn){subRetryBtn.disabled=true;subRetryBtn.remove();subRetryBtn=null}
 }

 const onTextTrackChange=()=>{
  if(disposed||revoked||internalTrackChange||!isCurrentMetaReady()||!desiredSubId||!activeTrackEl)return
  if(trackLoadPending){
   if(activeTrackEl.readyState!==2)return
   trackLoadPending=false
  }
  const tr=activeTrackEl.track
  if(tr&&tr.mode!=='showing'){
   clearSubtitle()
   if(subSelect)subSelect.value=''
   announce(t('已关闭外挂字幕|Subtitles turned off|外部字幕をオフにしました'))
  }
 }

 const loadSubtitle=async(subId:string)=>{
  if(disposed||revoked)return
  if(!subId){
   clearSubtitle()
   if(subSelect)subSelect.value=''
   announce(t('已关闭外挂字幕|Subtitles turned off|外部字幕をオフにしました'))
   return
  }
  const item=subItems.find(it=>it.id===subId)
  if(!item){clearSubtitle();if(subSelect)subSelect.value='';return}
  const mySubSeq=++subSeq
  desiredSubId=subId
  subCtrl?.abort()
  clearSubtitleTrack()
  const ctrl=new AbortController()
  subCtrl=ctrl
  try{
   const subUrl=param(src('subtitle'),'subtitleId',subId).slice(base.length)
   const r=await response(subUrl,'GET',undefined,{},ctrl.signal)
   const vttText=await r.text()
   if(disposed||revoked||mySubSeq!==subSeq||subCtrl!==ctrl||ctrl.signal.aborted||desiredSubId!==subId)return
   if(!vttText.trimStart().startsWith('WEBVTT'))throw Error(t('字幕内容格式无效|Invalid subtitle content|字幕データの形式が無効です'))
   clearSubtitleTrack()
   const blob=new Blob([vttText],{type:'text/vtt; charset=utf-8'})
   activeSubUrl=URL.createObjectURL(blob)
   const tr=document.createElement('track')
   tr.kind='subtitles'
   tr.label=item.label?`${item.label} (${(item.format||'vtt').toUpperCase()})`:item.name
   tr.src=activeSubUrl
   trackLoadPending=true
   let loadedAnnounced=false
   const markTrackLoaded=()=>{
    if(disposed||revoked||mySubSeq!==subSeq||activeTrackEl!==tr||desiredSubId!==subId)return
    trackLoadPending=false
    applyActiveSubtitle()
    if(!loadedAnnounced){
     loadedAnnounced=true
     announce(t('已加载字幕：|Subtitle loaded: |字幕を読み込みました：')+item.name)
    }
   }
   const markTrackParseError=()=>{
    if(disposed||revoked||mySubSeq!==subSeq||activeTrackEl!==tr||desiredSubId!==subId)return
    clearSubtitle()
    if(subSelect)subSelect.value=''
    const errMsg=t('无法解析所选字幕文件。|Could not parse the selected subtitle track.|選択した字幕ファイルを解析できませんでした。')
    toast(errMsg,true)
    announce(errMsg)
   }
   tr.addEventListener('load',markTrackLoaded,{once:true})
   tr.addEventListener('error',markTrackParseError,{once:true})
   player.append(tr)
   activeTrackEl=tr
   activeSubId=subId
   applyActiveSubtitle()
   queueMicrotask(()=>{
    if(disposed||revoked||mySubSeq!==subSeq||activeTrackEl!==tr||desiredSubId!==subId)return
    if(tr.readyState===2)markTrackLoaded()
    else if(tr.readyState===3)markTrackParseError()
   })
  }catch(e){
   if(disposed||revoked||mySubSeq!==subSeq||subCtrl!==ctrl||ctrl.signal.aborted||desiredSubId!==subId)return
   if(isSubtitleAuthLoss(e)){clearSubtitle();if(subSelect)subSelect.value='';stopOnAuthLoss(e);return}
   clearSubtitle()
   if(subSelect)subSelect.value=''
   const errMsg=t('无法加载所选字幕：|Could not load subtitle: |字幕を読み込めませんでした：')+message(e)
   toast(errMsg,true)
   announce(errMsg)
   if(e instanceof ApiError&&e.status===404&&modes.value!=='hls'&&loadedOnce&&currentUrl){
    void runAuthRecheck()
   }
  }finally{
   if(subCtrl===ctrl)subCtrl=null
  }
 }

 const loadSubtitleList=(fromRetry=false)=>{
  if(disposed||revoked||kind!=='video')return
  const hadRetryFocus=Boolean(subRetryBtn&&document.activeElement===subRetryBtn)
  const myListSeq=++subListSeq
  subListCtrl?.abort()
  const listCtrl=new AbortController()
  subListCtrl=listCtrl
  subListFailed=false
  if(subRetryBtn){
   subRetryBtn.disabled=true
   subRetryBtn.textContent=t('正在加载字幕…|Loading subtitles…|字幕を読み込み中…')
  }
  const canMoveFocus=()=>hadRetryFocus&&(!document.activeElement||document.activeElement===document.body||document.activeElement===subRetryBtn)
  void api<{items?:SubtitleTrackItem[]}>(src('subtitles').slice(base.length),'GET',undefined,listCtrl.signal).then(res=>{
   if(disposed||revoked||myListSeq!==subListSeq||subListCtrl!==listCtrl||listCtrl.signal.aborted)return
   const items=Array.isArray(res?.items)?res.items:[]
   if(!items.length){
    subItems=[]
    const shouldFocus=canMoveFocus()
    subRetryBtn?.remove();subRetryBtn=null
    if(fromRetry){
     announce(t('当前目录无匹配的同名字幕|No matching external subtitles|同名の外部字幕はありません'))
     if(shouldFocus)focusPlayerAfterResumeAction()
    }
    return
   }
   subItems=items
   const sel=h('select')
   sel.name='subtitle'
   sel.add(new Option(t('关闭字幕|Subtitles off|字幕オフ'),''))
   for(const it of items){
    const fmt=(it.format||'vtt').toUpperCase()
    sel.add(new Option(it.label?`${it.label} (${fmt})`:`${it.name} (${fmt})`,it.id))
   }
   sel.value=''
   sel.setAttribute('aria-label',t('外挂字幕|External subtitles|外部字幕'))
   sel.onchange=()=>{if(!disposed&&!revoked)void loadSubtitle(sel.value)}
   subSelect=sel
   const shouldFocus=canMoveFocus()
   if(subRetryBtn){
    subRetryBtn.replaceWith(sel)
    subRetryBtn=null
   }else{
    tools.append(sel)
   }
   if(fromRetry){
    announce(t('已加载外挂字幕列表|External subtitles list loaded|外部字幕一覧を読み込みました'))
    if(shouldFocus)sel.focus({preventScroll:true})
   }
  }).catch(e=>{
   if(disposed||revoked||myListSeq!==subListSeq||subListCtrl!==listCtrl||listCtrl.signal.aborted)return
   if(isSubtitleAuthLoss(e)){stopOnAuthLoss(e);return}
   if(e instanceof ApiError&&e.status===404){
    const shouldFocus=canMoveFocus()
    subRetryBtn?.remove();subRetryBtn=null
    if(fromRetry){
     announce(t('当前目录无匹配的同名字幕|No matching external subtitles|同名の外部字幕はありません'))
     if(shouldFocus)focusPlayerAfterResumeAction()
    }
    return
   }
   subListFailed=true
   const errMsg=t('未能加载外挂字幕列表：|Could not load external subtitles: |外部字幕一覧を読み込めませんでした：')+message(e)
   const shouldFocus=canMoveFocus()
   if(!subRetryBtn){
    const rb=btn('重试字幕|Retry subtitles|字幕を再読込',()=>loadSubtitleList(true),'outline')
    rb.setAttribute('aria-label',errMsg)
    rb.title=errMsg
    subRetryBtn=rb
    tools.append(rb)
   }else{
    subRetryBtn.disabled=false
    subRetryBtn.textContent=t('重试字幕|Retry subtitles|字幕を再読込')
    subRetryBtn.setAttribute('aria-label',errMsg)
    subRetryBtn.title=errMsg
   }
   if(fromRetry){
    toast(errMsg,true)
    announce(errMsg)
    if(shouldFocus)subRetryBtn?.focus({preventScroll:true})
   }
  }).finally(()=>{if(subListCtrl===listCtrl)subListCtrl=null})
 }

 const clearStatus=()=>{
  delete status.dataset.resumePromptAt
  status.replaceChildren()
 }
 const setStatusText=(text:string)=>{
  delete status.dataset.resumePromptAt
  if(!text){status.replaceChildren();return}
  const p=h('p','wrap',text)
  p.setAttribute('role','status')
  status.replaceChildren(p)
 }
 const outOfRangeText=()=>t('上次保存的播放进度超出当前媒体时长，已从头开始播放。|Saved playback position exceeds the current media duration; starting from the beginning.|保存された再生位置が現在のメディア長を超えているため、最初から再生します。')
 const versionUpdatedText=()=>t('检测到文件已更新为新版本，已从头开始播放。|This file was updated to a newer version; starting from the beginning.|ファイルが新しいバージョンに更新されたため、最初から再生します。')
 const matchesExpectedSrc=(expected:string):boolean=>{
  if(!expected||!player.currentSrc)return Boolean(expected)
  try{
   const actual=new URL(player.currentSrc,location.origin)
   const want=new URL(expected,location.origin)
   return actual.origin===want.origin
    &&actual.pathname===want.pathname
    &&(actual.searchParams.get('ticket')||'')===(want.searchParams.get('ticket')||'')
    &&(actual.searchParams.get('versionId')||'')===(want.searchParams.get('versionId')||'')
    &&(actual.searchParams.get('fileId')||'')===(want.searchParams.get('fileId')||'')
    &&(actual.searchParams.get('mode')||'')===(want.searchParams.get('mode')||'')
  }catch{return true}
 }
 const isCurrentMetaReady=():boolean=>hasLoadedMetadata&&!starting&&Boolean(currentUrl)&&activeMetaSeq===sequence&&activeMetaUrl===currentUrl&&matchesExpectedSrc(currentUrl)
 const pauseInternally=()=>{
  if(!player.paused)suppressNextPause=true
  player.pause()
 }
 const safeSeek=(target:number,internal=true,fromResume=false):boolean=>{
  if(!Number.isFinite(target))return false
  const clamped=Math.max(0,target)
  if(internal){
   internalSeekTarget=clamped
   internalSeekIsResume=fromResume&&clamped>0
  }else{
   internalSeekTarget=null
   internalSeekIsResume=false
  }
  try{
   player.currentTime=clamped
   return true
  }catch{
   if(internal&&internalSeekTarget===clamped){
    internalSeekTarget=null
    internalSeekIsResume=false
   }
   return false
  }
 }
 const focusPlayerAfterResumeAction=()=>{
  player.focus({preventScroll:true})
  if(document.activeElement!==player)dialog?.querySelector<HTMLElement>('button:not(:disabled)')?.focus({preventScroll:true})
 }
 const clearSavedResumeOnce=()=>{
  if(!activeFileKey)return
  if(lastFlushedKey===activeFileKey&&lastFlushedSec===0)return
  clearSavedResume(activeFileKey)
  lastFlushedKey=activeFileKey
  lastFlushedSec=0
 }
 const isPendingInternalResumeSeek=():boolean=>internalSeekTarget!==null&&internalSeekIsResume
 const recoverOutOfRangeToStart=(resumePlay:boolean,moveFocus=false)=>{
  internalSeekTarget=null
  internalSeekIsResume=false
  resumeTime=0
  pendingRestoreTime=0
  pendingSavedResume=0
  resumePromptHandled=true
  versionChangedNotice=false
  clearSavedResumeOnce()
  if(Number.isFinite(player.currentTime)&&player.currentTime>0)safeSeek(0,true,false)
  setStatusText(outOfRangeText())
  if(moveFocus)focusPlayerAfterResumeAction()
  if(resumePlay&&!disposed&&!revoked&&player.isConnected){
   wantPlaying=true
   void player.play().catch(()=>{})
  }
 }
 const hasPendingPrompt=()=>!resumePromptHandled&&pendingSavedResume>=5
 const flushResume=(force:boolean)=>{
  if(disposed||revoked||!activeFileKey||hasPendingPrompt())return
  const metaReady=isCurrentMetaReady()
  if(metaReady&&player.ended){clearSavedResumeOnce();return}
  const seekingInternal=isPendingInternalResumeSeek()
  if(!metaReady&&resumeTime<5)return
  const cur=metaReady&&pendingRestoreTime<=0&&!seekingInternal&&Number.isFinite(player.currentTime)?player.currentTime:resumeTime
  if(!Number.isFinite(cur))return
  const dur=metaReady?(knownDuration(player)||activeMetaDuration||lastKnownDuration):(activeMetaDuration||lastKnownDuration)
  if(dur>0&&(cur>=dur||(dur>15&&cur>=dur-5))){clearSavedResumeOnce();return}
  if(cur<5)return
  const wholeSec=Math.floor(cur)
  if(activeFileKey===lastFlushedKey&&wholeSec===lastFlushedSec)return
  const now=Date.now()
  if(!force&&now-lastSavedAt<30000)return
  lastSavedAt=now
  lastFlushedKey=activeFileKey
  lastFlushedSec=wholeSec
  writeSavedResume(activeFileKey,cur)
 }
 const syncObservedVersion=(nextVer:string,midPlayback:boolean):boolean=>{
  if(!nextVer||opts?.isPinnedVersion)return false
  if(!observedVersionId){
   observedVersionId=nextVer
   updateVideoPoster(nextVer)
   const nextKey=makeFileKey(nextVer)
   if(nextKey&&nextKey!==activeFileKey){
    activeFileKey=nextKey
    lastFlushedKey=''
    lastFlushedSec=-1
    if(!midPlayback&&resumeTime===0&&!hasLoadedMetadata){
     pendingSavedResume=readSavedResume(activeFileKey)
     resumePromptHandled=pendingSavedResume<5
    }
   }
   return false
  }
  if(nextVer===observedVersionId)return false
  if(midPlayback)flushResume(true)
  observedVersionId=nextVer
  observedJobId=''
  autoTriedFallback=false
  activeFileKey=makeFileKey(nextVer)
  activeMetaDuration=0
  lastKnownDuration=0
  versionChangedNotice=true
  updateVideoPoster(nextVer)
  closeInfoModal()
  clearSubtitle()
  if(subSelect)subSelect.value=''
  resumeTime=0
  pendingRestoreTime=0
  pendingSavedResume=readSavedResume(activeFileKey)
  resumePromptHandled=pendingSavedResume<5
  lastSavedAt=0
  lastFlushedKey=''
  lastFlushedSec=-1
  return true
 }
 const showSavedResumePrompt=(promptSeq:number,promptUrl:string)=>{
  if(disposed||revoked||promptSeq!==sequence||currentUrl!==promptUrl||resumePromptHandled||pendingSavedResume<5)return
  const dur=knownDuration(player)
  if(dur<=0)return
  const at=pendingSavedResume
  if(isResumeOutOfBounds(at,dur)){
   resumePromptHandled=true
   pendingSavedResume=0
   versionChangedNotice=false
   clearSavedResumeOnce()
   if(at>=dur){
    const wasEnded=player.ended
    resumeTime=0
    if(wasEnded||(Number.isFinite(player.currentTime)&&player.currentTime>=dur))safeSeek(0,true,false)
    setStatusText(outOfRangeText())
    if(wantPlaying&&(wasEnded||player.paused)&&!disposed&&!revoked&&player.isConnected)void player.play().catch(()=>{})
   }else clearStatus()
   return
  }
  const promptKey=String(Math.floor(at))
  if(status.dataset.resumePromptAt===promptKey&&status.childElementCount>0)return
  versionChangedNotice=false
  const clock=formatClock(at)
  const continueBtn=btn(`从 ${clock} 继续|Resume from ${clock}|${clock} から再開`,()=>{
   if(disposed||revoked||resumePromptHandled||promptSeq!==sequence||currentUrl!==promptUrl)return
   resumePromptHandled=true
   pendingSavedResume=0
   const curDur=knownDuration(player)
   if(curDur>0&&isResumeOutOfBounds(at,curDur)){
    if(at>=curDur){
     recoverOutOfRangeToStart(true,true)
    }else{
     resumeTime=0
     versionChangedNotice=false
     clearSavedResumeOnce()
     if(Number.isFinite(player.currentTime)&&player.currentTime>0)safeSeek(0,true,false)
     clearStatus()
     focusPlayerAfterResumeAction()
     wantPlaying=true
     void player.play().catch(()=>{})
    }
    return
   }
   resumeTime=at
   if(activeFileKey){
    lastFlushedKey=activeFileKey
    lastFlushedSec=Math.floor(at)
   }
   if(curDur>0&&(!safeSeek(at,true,true)||player.ended||(Number.isFinite(player.currentTime)&&player.currentTime>=curDur))){
    recoverOutOfRangeToStart(true,true)
    return
   }
   clearStatus()
   announce(t(`已从 ${clock} 继续播放|Resuming from ${clock}|${clock} から再開します`))
   focusPlayerAfterResumeAction()
   wantPlaying=true
   void player.play().catch(()=>{})
  },'primary')
  const restartBtn=btn('从头播放|Start over|最初から再生',()=>{
   if(disposed||revoked||resumePromptHandled||promptSeq!==sequence||currentUrl!==promptUrl)return
   resumePromptHandled=true
   pendingSavedResume=0
   resumeTime=0
   versionChangedNotice=false
   clearSavedResumeOnce()
   if(Number.isFinite(player.currentTime)&&player.currentTime>0)safeSeek(0,true,false)
   clearStatus()
   announce(t('已从头开始播放|Starting from the beginning|最初から再生します'))
   focusPlayerAfterResumeAction()
   wantPlaying=true
   void player.play().catch(()=>{})
  },'outline')
  status.dataset.resumePromptAt=promptKey
  const promptMsg=h('p','wrap',`${t('上次播放至|Last played at|前回の再生位置')} ${clock}`)
  promptMsg.setAttribute('role','status')
  status.replaceChildren(
   promptMsg,
   h('div','row mediaActions',continueBtn,restartBtn)
  )
 }
 const applyLoadedResume=(version:number,expectedUrl:string)=>{
  if(disposed||revoked||version!==sequence||currentUrl!==expectedUrl)return
  const dur=knownDuration(player)
  const restoreTarget=pendingRestoreTime>0?pendingRestoreTime:resumeTime
  if(restoreTarget>0){
   versionChangedNotice=false
   if(dur>0){
    pendingRestoreTime=0
    if(restoreTarget<dur){
     if(safeSeek(restoreTarget,true,true)&&!player.ended&&!(Number.isFinite(player.currentTime)&&player.currentTime>=dur))clearStatus()
     else recoverOutOfRangeToStart(wantPlaying)
    }else{
     recoverOutOfRangeToStart(wantPlaying)
    }
   }else{
    pendingRestoreTime=restoreTarget
    clearStatus()
   }
   return
  }
  if(!resumePromptHandled&&pendingSavedResume>=5){
   if(dur>0)showSavedResumePrompt(version,expectedUrl)
   else clearStatus()
   return
  }
  if(versionChangedNotice){
   versionChangedNotice=false
   setStatusText(versionUpdatedText())
   return
  }
  clearStatus()
 }

 const clearRenewTimer=()=>{clearTimeout(renewTimer);renewTimer=0}
 const clearAuthTimer=()=>{clearTimeout(authTimer);authTimer=0}

 const abortPending=()=>{
  clearTimeout(retryTimer);retryTimer=0
  clearRenewTimer()
  clearAuthTimer()
  runCtrl?.abort();runCtrl=null
  renewCtrl?.abort();renewCtrl=null
  authCtrl?.abort();authCtrl=null
  errCtrl?.abort();errCtrl=null
  delete status.dataset.resumePromptAt
  starting=false;renewing=false;renewBlocking=false;resumeAfterRenew=false;loadedOnce=false;hasLoadedMetadata=false;activeMetaSeq=0;activeMetaUrl='';activeMetaDuration=0;internalSeekTarget=null;internalSeekIsResume=false;suppressNextPause=false
 }

 const detachPlayerListeners=()=>{
  player.removeEventListener('pause',onPause)
  player.removeEventListener('play',onPlay)
  player.removeEventListener('ended',onEnded)
  player.removeEventListener('timeupdate',onTimeUpdate)
  player.removeEventListener('durationchange',onDurationChange)
  player.removeEventListener('seeked',onSeeked)
  player.textTracks?.removeEventListener('change',onTextTrackChange)
 }

 const stopOnAuthLoss=(e:unknown)=>{
  revoked=true
  sequence++
  abortPending()
  pendingRestoreTime=0
  closeInfoModal()
  closeHelpModal()
  disableSubtitleControls()
  modes.disabled=true
  if(document.pictureInPictureElement===player){
   void document.exitPictureInPicture?.().catch(()=>{})
  }
  if(document.fullscreenElement===videoShellEl||document.fullscreenElement===player){
   void document.exitFullscreen?.().catch(()=>{})
  }
  disableVideoBar?.()
  expires=0;nextRenewAt=0;renewFailures=0;currentUrl=''
  detachPlayerListeners()
  player.onerror=null
  player.onloadedmetadata=null
  player.onloadeddata=null
  delete player.dataset.reparentPause
  pauseInternally()
  player.removeAttribute('src')
  player.load()
  const needsUnlock=isPublic&&e instanceof ApiError&&e.code==='password_required'
  const extra=needsUnlock?[btn('重新验证分享密码|Unlock link again|パスワードを再入力',()=>{dialog?.close();onAuthLost?.()},'outline')]:[]
  let stopMsg=message(e)
  if(!isPublic&&e instanceof ApiError&&e.status===404){
   stopMsg=t(opts?.isPinnedVersion
    ?'所选文件版本已移除或原文件已移入回收站，已停止预览。|The selected file version was removed or the file was moved to Trash. Preview stopped.|選択したファイルバージョンは削除されたか、ファイルがゴミ箱へ移動されたためプレビューを停止しました。'
    :'原文件已不存在、已移入回收站或无权访问，已停止预览。|This file no longer exists, was moved to Trash, or access was revoked. Preview stopped.|ファイルが存在しないか、ゴミ箱へ移動またはアクセス権が取り消されたためプレビューを停止しました。')
  }
  const trackPermGone=!isPublic&&e instanceof ApiError&&(e.status===403||e.status===404||e.status===410)
  if(trackPermGone&&opts?.onTrackUnavailable?.({reason:stopMsg,permanent:true})===true){
   focusAfterStatusAction=false
   return
  }
  if(!body.contains(player)){
   const miniBar=player.closest('.player')
   if(miniBar){
    toast(stopMsg,true)
    const closeBtn=miniBar.querySelector<HTMLButtonElement>('.miniClose')
    if(closeBtn)closeBtn.click()
    else{dispose();miniBar.remove()}
    if(needsUnlock)onAuthLost?.()
    return
   }
  }
  const stopP=h('p','wrap',stopMsg)
  stopP.setAttribute('role','alert')
  status.replaceChildren(stopP,...(extra.length?[h('div','row mediaActions',...extra)]:[]))
  if(dialog&&isTopDialog()&&body.contains(player)&&(focusAfterStatusAction||canRecoverPreviewFocus(dialog,body))){
   focusAfterStatusAction=false
   ;(extra[0]||dialog.querySelector<HTMLElement>('button:not(:disabled)'))?.focus({preventScroll:true})
  }
  focusAfterStatusAction=false
 }

 const switchToMode=(nextMode:string,notice?:string)=>{
  if(disposed||revoked||!Object.hasOwn(modeLabels,nextMode))return
  modes.value=nextMode
  void start(0,notice)
 }

 const renderFailure=(reason:string,failedMode:string,restart:()=>void,preferredModes?:string[],allowRetry:boolean|string=true,suppressMiniToast=false)=>{
  const actions:HTMLElement[]=[]
  const candidates=(preferredModes||Object.keys(modeLabels).filter(m=>m!==''&&m!==failedMode)).filter(m=>m!==failedMode&&Object.hasOwn(modeLabels,m))
  const seen=new Set<string>()
  for(const m of candidates){
   if(seen.has(m))continue
   seen.add(m)
   actions.push(btn(modeLabels[m],()=>{focusAfterStatusAction=true;switchToMode(m)},'outline'))
  }
  if(allowRetry)actions.push(btn(typeof allowRetry==='string'?allowRetry:retry,()=>{focusAfterStatusAction=true;restart()},'outline'))
  if(!opts?.previewOnly&&opts?.onDownload)actions.push(btn('下载查看|Download|ダウンロード',opts.onDownload,'outline'))
  const reasonP=h('p','wrap',reason)
  reasonP.setAttribute('role','alert')
  status.replaceChildren(reasonP,...(actions.length?[h('div','row mediaActions',...actions)]:[]))
  if(focusAfterStatusAction){
   focusAfterStatusAction=false
   if(dialog&&isTopDialog()&&body.contains(player)){
    ;(actions[0]||dialog.querySelector<HTMLElement>('button:not(:disabled)'))?.focus({preventScroll:true})
   }
  }
  syncVideoBar?.()
  if(!suppressMiniToast&&!body.contains(player)&&player.closest('.player'))toast(reason,true)
 }

 async function fetchTicket(mode:string,signal:AbortSignal){
  const r=await response(param(src('playback'),'mode',mode).slice(base.length),'GET',undefined,{},signal)
  const ticket=await r.json()
  const lifetime=Date.parse(ticket.expiresAt)-Date.now()
  if(!Number.isFinite(lifetime)||lifetime<60000)throw Error(t('播放凭证已过期，请检查设备时间。|Playback ticket expired. Check your clock.|再生チケットの期限切れです。時刻を確認してください。'))
  const effective=Math.min(lifetime,600000)
  const expectedPath=new URL(param(src('preview'),'mode',mode),location.origin).pathname
  const stream=new URL(ticket.url,location.origin)
  if(stream.origin!==location.origin||stream.pathname!==expectedPath||!stream.searchParams.has('ticket')||(stream.searchParams.get('mode')||'')!==mode)throw Error(t('无法取得播放凭证|Missing playback ticket|再生チケットがありません'))
  const lead=Math.max(30000,Math.min(120000,Math.floor(effective*0.2)))+Math.floor(Math.random()*10000)
  const now=Date.now()
  return {
   url:stream.href.slice(location.origin.length),
   expires:now+effective,
   renewAt:now+Math.max(10000,effective-lead),
   directHEVC:ticket.directVideoCodec==='hevc',
   versionId:typeof ticket.versionId==='string'?ticket.versionId:''
  }
 }

 type PlaybackTicket=Awaited<ReturnType<typeof fetchTicket>>
 const videoClosed=()=>kind==='video'&&(!player.isConnected||Boolean(dialog&&!dialog.open))
 const hevcHint=()=>t(opts?.previewOnly||!opts?.onDownload
  ?'浏览器可能无法直接播放此 HEVC 视频。可尝试完整转码（需管理员开启）或仅播放音频。|Your browser may not play this HEVC video directly. Try full transcoding if enabled, or play audio only.|このブラウザでは HEVC 動画を直接再生できない場合があります。再エンコード（管理者による有効化が必要）または音声のみの再生をお試しください。'
  :'浏览器可能无法直接播放此 HEVC 视频。可尝试完整转码（需管理员开启）或下载后用本地播放器观看。|Your browser may not play this HEVC video directly. Try full transcoding if enabled, or download it to play locally.|このブラウザでは HEVC 動画を直接再生できない場合があります。再エンコード（管理者による有効化が必要）を試すか、ダウンロードして端末で再生してください。')
 const offerHEVCOptions=(ticket:PlaybackTicket)=>{
  if(kind!=='video'||modes.value!==''||!ticket.versionId||!ticket.directHEVC)return false
  if(browserCanDecodeHEVC(player)!==false)return false
  abortPending()
  const seq=++sequence
  currentUrl='';expires=0;nextRenewAt=0
  player.onerror=null;player.onloadedmetadata=null;player.onloadeddata=null
  pauseInternally()
  player.removeAttribute('src')
  player.load()
  renderFailure(hevcHint(),'',()=>{
   if(disposed||revoked||sequence!==seq||modes.value!==''||videoClosed())return
   void start(0,undefined,ticket)
  },['transcode','audio'],'仍尝试直接播放|Try direct playback anyway|直接再生を試す')
  return true
 }

 const scheduleRenew=()=>{
  clearRenewTimer()
  if(disposed||revoked||renewing||!expires||!nextRenewAt||player.paused||player.ended||!player.isConnected)return
  const wait=Math.max(1000,nextRenewAt-Date.now())
  const version=sequence
  renewTimer=window.setTimeout(()=>{
   renewTimer=0
   if(disposed||revoked||renewing||version!==sequence||!expires||!nextRenewAt||player.paused||player.ended||!player.isConnected)return
   if(Date.now()<nextRenewAt){scheduleRenew();return}
   void renewTicket(false)
  },wait)
 }

 const scheduleAuthRecheck=()=>{
  clearAuthTimer()
  if(disposed||revoked||modes.value==='hls'||!currentUrl||!loadedOnce||player.paused||player.ended||!player.isConnected)return
  const version=sequence
  authTimer=window.setTimeout(()=>{
   authTimer=0
   if(disposed||revoked||version!==sequence||modes.value==='hls'||!currentUrl||!loadedOnce||player.paused||player.ended||!player.isConnected)return
   void runAuthRecheck()
  },25000)
 }

 async function runAuthRecheck(){
  if(disposed||revoked||starting||modes.value==='hls'||!currentUrl||!loadedOnce||!player.isConnected)return
  const version=sequence
  const expected=currentUrl
  authCtrl?.abort()
  const ctrl=new AbortController()
  authCtrl=ctrl
  try{
   await response(expected.slice(base.length),'HEAD',undefined,{},ctrl.signal)
   if(disposed||revoked||version!==sequence||authCtrl!==ctrl||ctrl.signal.aborted||currentUrl!==expected)return
   lastAuthCheck=Date.now()
   if(!player.paused&&!player.ended)scheduleAuthRecheck()
  }catch(e){
   if(disposed||version!==sequence||authCtrl!==ctrl||ctrl.signal.aborted||currentUrl!==expected)return
   if(isAuthLoss(e)){stopOnAuthLoss(e);return}
   if(e instanceof ApiError&&e.status===403&&e.code==='ticket_expired'){
    if(ticketErrorRetries<1){
     ticketErrorRetries++
     if(renewing){if(!player.paused)resumeAfterRenew=true;return}
     void renewTicket(!player.paused)
     return
    }
    nextRenewAt=0
    clearRenewTimer()
    player.pause()
    renderFailure(t('播放凭证连续失效，请检查设备时间后重试。|Playback ticket keeps expiring. Check your clock and retry.|再生チケットの失効が続いています。時刻を確認して再試行してください。'),modes.value,()=>void start())
    return
   }
   if(!player.paused&&!player.ended)scheduleAuthRecheck()
  }finally{
   if(authCtrl===ctrl)authCtrl=null
  }
 }

 const attachError=(version:number,mode:string,attempt:number,restart:()=>void)=>{
  const ctrl=runCtrl
  const expectedUrl=currentUrl
  player.onerror=async()=>{
   if(disposed||revoked||version!==sequence||!expectedUrl||currentUrl!==expectedUrl||!matchesExpectedSrc(expectedUrl)||videoClosed())return
   clearAuthTimer()
   errCtrl?.abort()
   const ec=new AbortController()
   errCtrl=ec
   const onRunAbort=()=>ec.abort()
   ctrl?.signal.addEventListener('abort',onRunAbort,{once:true})
   const stale=()=>disposed||revoked||version!==sequence||currentUrl!==expectedUrl||errCtrl!==ec||ec.signal.aborted||Boolean(ctrl?.signal.aborted)||videoClosed()
   let reason=t(!nativeHLS&&kind==='video'
    ?'当前浏览器不支持原生 HLS，且此模式无法播放；请切换下方 MP4 转封装 / 转换音轨 / 完整转码或仅音频模式。|Native HLS is not supported in this browser and this playback mode failed. Switch to MP4 remux, audio-track conversion, transcode, or audio-only below.|このブラウザはネイティブ HLS 非対応のため、別のモード（MP4 再多重化・音声変換・再エンコード・音声のみ）へ切り替えてください。'
    :'此浏览器无法播放，请切换转换方式。|Choose another playback mode.|再生方式を変更してください。')
   let probeContentType=''
   let httpFailed=false
   let storageUnavailable=false
   let preferred:string[]|undefined
   let allowRetry=true
   try{
    try{
     const probe=await response(expectedUrl.slice(base.length),'GET',undefined,{Range:'bytes=0-0'},ec.signal)
     probeContentType=(probe.headers.get('Content-Type')||'').split(';')[0].trim().toLowerCase()
     await probe.body?.cancel()
    }catch(e){
     httpFailed=true
     if(stale())return
     if(isAuthLoss(e)){stopOnAuthLoss(e);return}
     if(e instanceof ApiError&&e.status===403&&e.code==='ticket_expired'){
      if(ticketErrorRetries<1){
       ticketErrorRetries++
       if(renewing){if(!player.paused)resumeAfterRenew=true;return}
       void renewTicket(!player.paused)
       return
      }
      nextRenewAt=0
      clearRenewTimer()
      player.pause()
      reason=t('播放凭证连续失效，请检查设备时间后重试。|Playback ticket keeps expiring. Check your clock and retry.|再生チケットの失効が続いています。時刻を確認して再試行してください。')
     }else{
      storageUnavailable=isStorageUnavailableErr(e)
      reason=message(e)
      if(e instanceof ApiError&&e.code==='transcoding'){
       const respVer=typeof e.data?.versionId==='string'?e.data.versionId:''
       const respJobId=typeof e.data?.jobId==='string'?e.data.jobId:''
       let nextAttempt=attempt
       if(!opts?.isPinnedVersion&&respVer&&respVer!==observedVersionId){
        if(syncObservedVersion(respVer,false))nextAttempt=0
       }else if(!opts?.isPinnedVersion&&respJobId&&observedJobId&&respJobId!==observedJobId){
        versionChangedNotice=true
        closeInfoModal()
        clearSubtitle()
        if(subSelect)subSelect.value=''
        resumeTime=0;pendingRestoreTime=0;pendingSavedResume=0;resumePromptHandled=true
        nextAttempt=0
       }
       if(respJobId)observedJobId=respJobId
       if(['queued','running'].includes(e.jobStatus||'')&&nextAttempt<120){
        const waitActions:HTMLElement[]=[]
        if(Object.hasOwn(modeLabels,'audio'))waitActions.push(btn(modeLabels.audio,()=>{focusAfterStatusAction=true;switchToMode('audio')},'outline'))
        if(!opts?.previewOnly&&opts?.onDownload)waitActions.push(btn('下载查看|Download|ダウンロード',opts.onDownload,'outline'))
        const waitText=versionChangedNotice
         ?'检测到文件已更新为新版本，正在为最新版本后台转码（720p MP4；旧版本任务不会覆盖当前版本），完成后将自动播放。|A newer file version was detected. Converting the latest version in the background (720p MP4; older jobs will not replace it). Playback will start automatically once ready.|新しいバージョンを検出しました。最新版をバックグラウンドで再エンコード中（720p MP4・旧タスクは上書きしません）です。完了後に自動再生します。'
         :opts?.isHistoricalVersion
          ?'正在后台转码所选历史版本（720p MP4，不影响当前版本），完成后将自动播放。|Converting the selected historical version in the background (720p MP4; does not affect the current version). Playback will start automatically once ready.|選択した履歴バージョンをバックグラウンドで再エンコード中（720p MP4・最新版には影響しません）です。完了後に自動再生します。'
          :'视频正在后台转码（720p MP4），完成后将自动播放。|Converting video in background (720p MP4). Playback will start automatically once ready.|バックグラウンドで再エンコード中（720p MP4）です。完了後に自動再生します。'
        const waitP=h('p','wrap',t(waitText))
        waitP.setAttribute('role','status')
        status.replaceChildren(
         waitP,
         ...(waitActions.length?[h('div','row mediaActions',...waitActions)]:[])
        )
        if(focusAfterStatusAction){
         focusAfterStatusAction=false
         if(dialog&&isTopDialog()&&body.contains(player)){
          ;(waitActions[0]||dialog.querySelector<HTMLElement>('button:not(:disabled)'))?.focus({preventScroll:true})
         }
        }
        clearTimeout(retryTimer)
        retryTimer=window.setTimeout(()=>{if(!disposed&&!revoked&&version===sequence&&player.isConnected)void start(nextAttempt+1)},5000)
        return
       }
       if(e.jobStatus==='paused'){
        reason=t(publicPreviewOnly
         ?'管理员已暂停此视频的转码。请等待恢复，或切换到仅音频模式。|An administrator paused conversion for this video. Wait for it to resume or switch to audio-only playback.|管理者がこの動画の変換を一時停止しました。再開を待つか、音声のみの再生に切り替えてください。'
         :'该版本的视频转码任务已被管理员暂停，请等待恢复，或切换仅音频 / 下载查看。|Transcoding for this video version is paused by an administrator. Wait for it to resume, or switch to audio-only / download.|このバージョンの動画再エンコードは管理者により一時停止中です。再開を待つか、音声のみ・ダウンロードをご利用ください。')
       }else if(e.jobStatus==='cancelled'){
        reason=t(publicPreviewOnly
         ?'此视频的转码已取消。可点击“重试”重新排队，或切换到仅音频模式。|Video conversion was cancelled. Select Retry to queue it again or switch to audio-only playback.|動画の変換がキャンセルされました。「再試行」で再登録するか、音声のみの再生に切り替えてください。'
         :'该版本的视频转码任务已被取消，可点击重试重新排队，或切换仅音频 / 下载查看。|Transcoding for this video version was cancelled. Click Retry to queue again, or switch to audio-only / download.|このバージョンの動画再エンコードは中止されました。再試行で再登録するか、音声のみ・ダウンロードをご利用ください。')
       }else if(e.jobStatus==='failed'){
        const limitReason=conversionLimitReason(e)
        if(limitReason){
         const msg=conversionLimitMessage(limitReason,0,'transcode',Boolean(opts?.previewOnly))
         reason=`${msg.headline} ${msg.guide}`
        }else{
         const jobErr=typeof e.data?.jobError==='string'?e.data.jobError.trim():''
         if(publicPreviewOnly){
          const l=lang()
          reason=l==='en'?`Conversion failed${jobErr?' ('+jobErr+')':''}. Try audio-only playback or ask an administrator to retry conversion.`
           :l==='ja'?`変換に失敗しました${jobErr?'（'+jobErr+'）':''}。音声のみの再生を試すか、管理者に再試行を依頼してください。`
           :`转码失败${jobErr?'（'+jobErr+'）':''}。可尝试仅播放音频，或联系管理员重试转码。`
         }else if(jobErr){
          const l=lang()
          reason=l==='en'?`Conversion failed (${jobErr}). Ask an administrator to check or retry the job, or try audio-only / download.`
           :l==='ja'?`変換に失敗しました（${jobErr}）。管理者に確認・再試行を依頼するか、音声のみ・ダウンロードをご利用ください。`
           :`转码失败（${jobErr}），请联系管理员核实或重试任务，或切换仅音频 / 下载查看。`
         }else{
          reason=t('转码失败，请联系管理员重试任务，或切换仅音频 / 下载查看。|Conversion failed. Ask an administrator to retry, or try audio-only / download.|変換に失敗しました。管理者に再試行を依頼するか、音声のみ・ダウンロードをご利用ください。')
         }
        }
       }
       preferred=['audio']
      }else if(e instanceof ApiError&&e.code==='conversion'&&conversionLimitReason(e)){
       const limitReason=conversionLimitReason(e) as 'tmp_limit_exceeded'|'cache_limit_exceeded'
       const limitBytes=typeof e.data?.limitBytes==='number'&&e.data.limitBytes>0?e.data.limitBytes:0
       const msg=conversionLimitMessage(limitReason,limitBytes,'media',Boolean(opts?.previewOnly))
       reason=`${msg.headline} ${msg.guide}`
       preferred=['audio']
       allowRetry=limitReason==='tmp_limit_exceeded'
      }else if(e instanceof ApiError&&e.code==='transcode_disabled'){
       reason=t(publicPreviewOnly
        ?'此视频需要完整转码，但管理员尚未开启。可尝试仅播放音频。|This video requires full transcoding, which is disabled. Try audio-only playback.|この動画には再エンコードが必要ですが、現在は無効です。音声のみの再生をお試しください。'
        :'该视频编码需要完整转码，管理员尚未开启完整转码；可改用仅音频或下载查看。|This video codec requires full transcoding, which is disabled by the administrator. Try audio-only or download the file.|この動画コーデックは再エンコードが必要ですが管理者が無効にしています。音声のみまたはダウンロードをご利用ください。')
       preferred=['audio']
       allowRetry=false
      }else if(mode==='remux'){
       preferred=['audio-track','transcode','audio']
      }else if(mode==='audio-track'){
       preferred=['transcode','audio']
      }else if(mode==='transcode'){
       preferred=['audio']
      }
     }
    }
    if(!httpFailed&&!stale()){
     if(probeContentType.startsWith('text/')){
      reason=t('该文件为纯文本内容，不是可播放的媒体流。|This file is plain text rather than a playable media stream.|このファイルはプレーンテキストであり、再生可能なメディアストリームではありません。')
      preferred=[]
      allowRetry=false
     }else if(kind==='audio'&&mode===''&&!autoTriedFallback){
      autoTriedFallback=true
      switchToMode('audio',t('浏览器无法直接播放该音频格式，已自动切换为 AAC（M4A）…|Direct audio playback failed; switching to AAC (M4A)…|直接再生できないため AAC（M4A）へ自動切替中…'))
      return
     }else if(kind==='video'&&mode===''&&!isPublic){
      try{
       const info=await api<{streams?:Array<Record<string,string>>}>(src('media').slice(base.length),'GET',undefined,ec.signal)
       if(stale())return
       const streams=Array.isArray(info.streams)?info.streams:[]
       const vid=(streams.find(s=>s.codec_type==='video')?.codec_name||'').toLowerCase()
       const aud=(streams.find(s=>s.codec_type==='audio')?.codec_name||'').toLowerCase()
       if((vid==='hevc'||vid==='h265')&&browserCanDecodeHEVC(player)===false){
        reason=t('当前浏览器不支持直接解码 HEVC（H.265）视频，需要完整转码或下载查看。|This browser cannot decode HEVC (H.265) directly. Use Transcode or download the file.|このブラウザは HEVC（H.265）を直接再生できません。再エンコードするかダウンロードしてください。')
        preferred=['transcode','audio']
        allowRetry=false
       }else if(vid==='h264'&&aud&&aud!=='aac'&&!autoTriedFallback){
        autoTriedFallback=true
        switchToMode('audio-track',t('直出音轨不兼容，已自动切换为转换音轨（MP4）…|Incompatible audio track; automatically switching to Convert audio track (MP4)…|音声トラック非互換のため音声変換（MP4）へ自動切替中…'))
        return
       }else if(vid==='h264'&&(!aud||aud==='aac')&&!autoTriedFallback){
        autoTriedFallback=true
        switchToMode('remux',t('直出封装不兼容，已自动切换为仅转封装（MP4）…|Container not natively playable; automatically switching to Remux (MP4)…|コンテナ非互換のため再多重化（MP4）へ自動切替中…'))
        return
       }else if(vid){
        reason=t(`当前浏览器无法直接解码视频编码（${vid}${aud?' / '+aud:''}），请切换下方转换方式或下载查看。|This browser cannot directly decode (${vid}${aud?' / '+aud:''}). Switch playback mode or download.|このブラウザは（${vid}${aud?' / '+aud:''}）を直接再生できません。下の再生方式へ切替またはダウンロードしてください。`)
        preferred=['remux','audio-track','transcode','audio']
       }
      }catch(me){
       if(stale())return
       if(isAuthLoss(me)){stopOnAuthLoss(me);return}
      }
     }
    }
    if(!stale()){
     nextRenewAt=0;clearRenewTimer();player.pause()
     const handledUnavail=!isPublic&&storageUnavailable&&opts?.onTrackUnavailable?.({reason,permanent:false})===true
     renderFailure(reason,mode,restart,preferred,allowRetry,handledUnavail)
    }
   }finally{
    ctrl?.signal.removeEventListener('abort',onRunAbort)
    if(errCtrl===ec)errCtrl=null
   }
  }
 }

 async function renewTicket(fromResume:boolean){
  if(disposed||revoked||starting||renewing||!player.isConnected)return
  const startSeq=sequence
  const activeMode=modes.value
  renewing=true
  renewBlocking=fromResume
  clearRenewTimer()
  clearAuthTimer()
  const ctrl=new AbortController()
  renewCtrl=ctrl
  if(fromResume){
   if(!hasPendingPrompt()&&isCurrentMetaReady()&&pendingRestoreTime<=0&&!isPendingInternalResumeSeek()&&Number.isFinite(player.currentTime)&&player.currentTime>0){
    const dur=knownDuration(player)
    if(player.ended||(dur>0&&player.currentTime>=dur))resumeTime=0
    else resumeTime=player.currentTime
   }
   pauseInternally()
   setStatusText(t('正在续签播放凭证…|Renewing playback ticket…|再生チケットを更新中…'))
  }
  try{
   const next=await fetchTicket(activeMode,ctrl.signal)
   if(disposed||revoked||startSeq!==sequence||renewCtrl!==ctrl||ctrl.signal.aborted||modes.value!==activeMode||videoClosed())return
   if(!hasPendingPrompt()&&isCurrentMetaReady()&&pendingRestoreTime<=0&&!isPendingInternalResumeSeek()&&Number.isFinite(player.currentTime)&&player.currentTime>0){
    const dur=knownDuration(player)
    if(player.ended||(dur>0&&player.currentTime>=dur))resumeTime=0
    else resumeTime=player.currentTime
   }
   const verSwapped=syncObservedVersion(next.versionId,true)
   if(verSwapped&&offerHEVCOptions(next))return
   const rate=player.playbackRate
   const shouldPlay=fromResume||resumeAfterRenew||(!player.paused&&!player.ended)
   wantPlaying=shouldPlay
   resumeAfterRenew=false
   clearTimeout(retryTimer);retryTimer=0
   runCtrl?.abort()
   errCtrl?.abort();errCtrl=null
   authCtrl?.abort();authCtrl=null
   runCtrl=new AbortController()
   const version=++sequence
   currentUrl=next.url
   const expectedUrl=currentUrl
   expires=next.expires
   nextRenewAt=next.renewAt
   renewCtrl=null
   renewing=false
   renewBlocking=false
   hasLoadedMetadata=false
   activeMetaSeq=0
   activeMetaUrl=''
   activeMetaDuration=0
   internalSeekTarget=null
   internalSeekIsResume=false
   pendingRestoreTime=!verSwapped&&resumeTime>0?resumeTime:0
   player.onloadedmetadata=()=>{
    if(disposed||revoked||version!==sequence||currentUrl!==expectedUrl||!matchesExpectedSrc(expectedUrl))return
    hasLoadedMetadata=true
    activeMetaSeq=version
    activeMetaUrl=expectedUrl
    activeMetaDuration=knownDuration(player)
    if(activeMetaDuration>0)lastKnownDuration=activeMetaDuration
    player.playbackRate=rate
    applyActiveSubtitle()
    applyLoadedResume(version,expectedUrl)
    if(shouldPlay)void player.play().catch(()=>{})
    scheduleRenew()
   }
   player.onloadeddata=()=>{
    if(disposed||revoked||version!==sequence||currentUrl!==expectedUrl||!matchesExpectedSrc(expectedUrl))return
    ticketErrorRetries=0
    renewFailures=0
    loadedOnce=true
    lastAuthCheck=Date.now()
    opts?.onTrackReady?.()
    if(activeMode!=='hls')scheduleAuthRecheck()
   }
   attachError(version,activeMode,0,()=>void start())
   player.src=currentUrl
   if(shouldPlay)void player.play().catch(()=>{})
   else scheduleRenew()
  }catch(e){
   if(disposed||startSeq!==sequence||renewCtrl!==ctrl||ctrl.signal.aborted||videoClosed())return
   if(isAuthLoss(e)){stopOnAuthLoss(e);return}
   renewFailures++
   const now=Date.now()
   if(!fromResume&&renewFailures<=3&&now+5000<expires&&!player.paused&&!player.ended&&player.isConnected){
    const delay=Math.min(5000*2**(renewFailures-1),Math.max(2000,expires-now-5000))
    nextRenewAt=now+delay
    renewCtrl=null
    renewing=false
    renewBlocking=false
    scheduleRenew()
    return
   }
   nextRenewAt=0
   clearRenewTimer()
   renewCtrl=null
   renewing=false
   renewBlocking=false
   player.pause()
   const handledUnavail=!isPublic&&isStorageUnavailableErr(e)&&opts?.onTrackUnavailable?.({reason:message(e),permanent:false})===true
   renderFailure(message(e),activeMode,()=>void start(),activeMode==='hls'?['remux','audio-track','transcode','audio']:undefined,true,handledUnavail)
  }finally{
   if(renewCtrl===ctrl){
    renewCtrl=null
    renewing=false
    renewBlocking=false
   }
  }
 }

 const onPause=()=>{
  if(disposed||revoked)return
  if(player.dataset.reparentPause)return
  if(suppressNextPause){suppressNextPause=false;return}
  if(starting||!isCurrentMetaReady())return
  wantPlaying=false
  clearRenewTimer()
  clearAuthTimer()
  resumeAfterRenew=false
  if(renewing&&!renewBlocking){
   renewCtrl?.abort();renewCtrl=null
   renewing=false
  }
  authCtrl?.abort();authCtrl=null
  if(!hasPendingPrompt()&&pendingRestoreTime<=0&&!isPendingInternalResumeSeek()&&Number.isFinite(player.currentTime)&&player.currentTime>0){
   const dur=knownDuration(player)
   if(player.ended||(dur>0&&(player.currentTime>=dur||(dur>15&&player.currentTime>=dur-5)))){
    resumeTime=0
   }else{
    resumeTime=player.currentTime
    resumePromptHandled=true
   }
  }
  flushResume(true)
 }
 const onPlay=()=>{
  delete player.dataset.reparentPause
  suppressNextPause=false
  if(disposed||revoked){pauseInternally();return}
  if(starting){pauseInternally();return}
  if(player.paused)return
  wantPlaying=true
  if(renewing){resumeAfterRenew=true;return}
  const now=Date.now()
  if(!expires||now>=expires){
   renewFailures=0
   void renewTicket(true)
   return
  }
  if(nextRenewAt===0){
   renewFailures=0
   void renewTicket(ticketErrorRetries>0||now+15000>=expires)
   return
  }
  if(now>=nextRenewAt){
   void renewTicket(now+15000>=expires)
   return
  }
  scheduleRenew()
  if(modes.value!=='hls'&&loadedOnce&&currentUrl){
   if(Date.now()-lastAuthCheck>=5000)void runAuthRecheck()
   else scheduleAuthRecheck()
  }
 }
 const onEnded=(ev:Event)=>{
  if(disposed||revoked||starting||renewing||!isCurrentMetaReady()){
   ev.stopImmediatePropagation()
   return
  }
  if(internalSeekTarget!==null&&internalSeekIsResume){
   ev.stopImmediatePropagation()
   recoverOutOfRangeToStart(wantPlaying)
   return
  }
  if(!player.ended){
   ev.stopImmediatePropagation()
   return
  }
  clearRenewTimer()
  clearAuthTimer()
  const hadPrompt=hasPendingPrompt()
  resumeTime=0
  pendingRestoreTime=0
  pendingSavedResume=0
  resumePromptHandled=true
  clearSavedResumeOnce()
  if(hadPrompt)clearStatus()
 }
 const onSeeked=()=>{
  if(disposed||revoked||starting||renewing||!isCurrentMetaReady())return
  if(internalSeekTarget!==null){
   const expected=internalSeekTarget
   const fromResume=internalSeekIsResume
   internalSeekTarget=null
   internalSeekIsResume=false
   const dur=knownDuration(player)
   if(fromResume&&(player.ended||(dur>0&&Number.isFinite(player.currentTime)&&(player.currentTime>=dur||(expected>=dur&&player.currentTime<expected-1.5))))){
    recoverOutOfRangeToStart(wantPlaying)
    return
   }
   if(Number.isFinite(player.currentTime)&&Math.abs(player.currentTime-expected)<=1.5)return
  }
  if(hasPendingPrompt()){
   resumePromptHandled=true
   pendingSavedResume=0
   clearStatus()
  }
  if(Number.isFinite(player.currentTime)){
   const dur=knownDuration(player)
   if(player.ended||(dur>0&&(player.currentTime>=dur||(dur>15&&player.currentTime>=dur-5)))){
    resumeTime=0
    clearSavedResumeOnce()
   }else if(player.currentTime>=5){
    resumeTime=player.currentTime
    flushResume(true)
   }else{
    resumeTime=player.currentTime
    clearSavedResumeOnce()
   }
  }
 }
 const onDurationChange=()=>{
  if(disposed||revoked||starting||renewing||!isCurrentMetaReady())return
  const dur=knownDuration(player)
  if(dur<=0)return
  activeMetaDuration=dur
  lastKnownDuration=dur
  if(pendingRestoreTime>0){
   const target=pendingRestoreTime
   pendingRestoreTime=0
   if(target<dur){
    if(!Number.isFinite(player.currentTime)||player.currentTime<5){
     if(!safeSeek(target,true,true)||player.ended||(Number.isFinite(player.currentTime)&&player.currentTime>=dur)){
      recoverOutOfRangeToStart(wantPlaying)
     }
    }
   }else{
    recoverOutOfRangeToStart(wantPlaying)
   }
   return
  }
  if(hasPendingPrompt()){
   showSavedResumePrompt(sequence,currentUrl)
  }
 }
 const onTimeUpdate=()=>{
  if(disposed||revoked||starting||renewing||!isCurrentMetaReady())return
  if(!hasPendingPrompt()&&!isPendingInternalResumeSeek()&&Number.isFinite(player.currentTime)&&player.currentTime>0){
   const dur=knownDuration(player)
   if(pendingRestoreTime>0){
    if(dur>0&&player.currentTime>=5){
     pendingRestoreTime=0
     if(player.currentTime<dur){
      resumeTime=player.currentTime
      resumePromptHandled=true
      flushResume(false)
     }
    }
   }else{
    if(dur<=0||player.currentTime<dur){
     resumeTime=player.currentTime
     if(resumeTime>=5)resumePromptHandled=true
    }
    flushResume(false)
   }
  }
  if(!disposed&&!revoked&&!starting&&!renewing&&expires&&nextRenewAt&&Date.now()>=nextRenewAt&&!player.paused&&!player.ended&&player.isConnected){
   void renewTicket(false)
  }
 }
 const reconcileActivePlaybackOnRestore=()=>{
  if(disposed||revoked||starting||renewing||player.paused||player.ended||!player.isConnected)return
  const now=Date.now()
  if(!expires||now>=expires){
   renewFailures=0
   void renewTicket(true)
   return
  }
  if(nextRenewAt===0){
   renewFailures=0
   void renewTicket(ticketErrorRetries>0||now+15000>=expires)
   return
  }
  if(now>=nextRenewAt){
   void renewTicket(now+15000>=expires)
   return
  }
  scheduleRenew()
  if(modes.value!=='hls'&&loadedOnce&&currentUrl){
   if(now-lastAuthCheck>=25000)void runAuthRecheck()
   else scheduleAuthRecheck()
  }
 }
 const onExpired=()=>{dispose()}
 const onPageHide=(ev:PageTransitionEvent)=>{
  if(disposed)return
  if(!ev.persisted){dispose();return}
  flushResume(true)
  clearRenewTimer()
  clearAuthTimer()
 }
 const onPageShow=(ev:PageTransitionEvent)=>{
  if(disposed||revoked||!ev.persisted)return
  reconcileActivePlaybackOnRestore()
 }
 const onVisibilityChange=()=>{
  if(disposed||revoked)return
  if(document.visibilityState==='hidden'){
   flushResume(true)
  }else if(document.visibilityState==='visible'){
   reconcileActivePlaybackOnRestore()
  }
 }

 const canPiP=()=>kind==='video'&&player instanceof HTMLVideoElement&&Boolean(document.pictureInPictureEnabled)&&!player.disablePictureInPicture
 if(kind==='video'&&player instanceof HTMLVideoElement){
  const vPlayer=player
  const barCtrl=new AbortController()
  const barSig=barCtrl.signal
  const videoShell=h('div','videoShell')
  videoShellEl=videoShell
  const seekTrack=h('div','videoSeekTrack')
  seekTrack.setAttribute('aria-hidden','true')
  const seekBuf=h('div','videoSeekBuf')
  const seekFill=h('div','videoSeekFill')
  seekTrack.append(seekBuf,seekFill)
  const seekTip=h('div','videoSeekTip')
  seekTip.setAttribute('aria-hidden','true')
  seekTip.hidden=true
  const seekInput=h('input','videoSeek')
  seekInput.type='range'
  seekInput.min='0'
  seekInput.max='0'
  seekInput.step='any'
  seekInput.value='0'
  seekInput.disabled=true
  seekInput.setAttribute('aria-label',t('播放进度|Playback progress|再生位置'))
  const seekWrap=h('div','videoSeekWrap',seekTrack,seekTip,seekInput)
  const timeEl=h('span','videoTime','0:00 / —')
  timeEl.setAttribute('aria-hidden','true')
  const togglePlay=()=>{
   if(disposed||revoked)return
   if(vPlayer.paused){void vPlayer.play().catch(()=>{});announce(t('继续播放|Playing|再生中'))}
   else{vPlayer.pause();announce(t('已暂停|Paused|一時停止'))}
  }
  const playBtn=btn('▶',togglePlay,'outline icon videoBarBtn','播放|Play|再生')
  const muteBtn=btn('🔊',()=>{
   if(disposed||revoked)return
   vPlayer.muted=!vPlayer.muted
   if(!vPlayer.muted&&vPlayer.volume===0)vPlayer.volume=0.5
   announce(t(vPlayer.muted?'已静音|Muted|ミュート':'已取消静音|Unmuted|ミュート解除'))
  },'outline icon videoBarBtn','静音|Mute|ミュート')
  const volInput=h('input','videoVol')
  volInput.type='range'
  volInput.min='0'
  volInput.max='1'
  volInput.step='0.05'
  volInput.value=String(vPlayer.muted?0:vPlayer.volume)
  volInput.setAttribute('aria-label',t('音量|Volume|音量'))
  const webkitVideo=vPlayer as HTMLVideoElement&{webkitEnterFullscreen?:()=>void}
  const canFs=typeof videoShell.requestFullscreen==='function'||typeof vPlayer.requestFullscreen==='function'||typeof webkitVideo.webkitEnterFullscreen==='function'
  let useNativeControls=false
  let tempNativeFs=false
  let webkitFsActive=false
  let idleTimer=0
  let barHovered=false
  let seekHovered=false
  let isPointerScrubbing=false
  let pendingScrubTarget:number|null=null
  let lastCommittedScrubAt=0
  let lastCommittedScrubTarget=-1
  let lastPointerType=''
  const clearIdleTimer=()=>{if(idleTimer){clearTimeout(idleTimer);idleTimer=0}}
  const isBarDisabled=()=>disposed||revoked
  const hideTip=()=>{seekTip.hidden=true}
  const enterNativePlayerFs=()=>{
   const markNativeFs=()=>{
    if(!useNativeControls){
     tempNativeFs=true
     vPlayer.controls=true
     videoBar.hidden=true
     hideTip()
     clearIdleTimer()
     videoShell.classList.remove('idle')
    }
   }
   if(typeof vPlayer.requestFullscreen==='function'){
    void vPlayer.requestFullscreen().then(markNativeFs).catch(()=>{})
   }else if(typeof webkitVideo.webkitEnterFullscreen==='function'){
    try{webkitVideo.webkitEnterFullscreen();markNativeFs()}catch{}
   }
  }
  const toggleFs=()=>{
   if(isBarDisabled()||!canFs)return
   if(document.fullscreenElement){
    void document.exitFullscreen().catch(()=>{})
    return
   }
   if(!useNativeControls&&typeof videoShell.requestFullscreen==='function'){
    void videoShell.requestFullscreen().catch(()=>enterNativePlayerFs())
    return
   }
   enterNativePlayerFs()
  }
  toggleVideoFullscreen=toggleFs
  const fsBtn=canFs?btn('⛶',toggleFs,'outline icon videoBarBtn end','进入全屏|Enter fullscreen|全画面表示'):null
  const ctrlRow=h('div','row videoCtrlRow',playBtn,timeEl,muteBtn,volInput,...(fsBtn?[fsBtn]:[]))
  const videoBar=h('div','videoBar',seekWrap,ctrlRow)
  videoBar.setAttribute('role','group')
  videoBar.setAttribute('aria-label',t('视频播放控制|Video playback controls|動画再生コントロール'))
  const shouldKeepVisible=():boolean=>isBarDisabled()||useNativeControls||tempNativeFs||vPlayer.paused||vPlayer.ended||starting||renewing||barHovered||seekHovered||isPointerScrubbing||videoBar.contains(document.activeElement)
  const scheduleAutoHide=()=>{
   clearIdleTimer()
   if(shouldKeepVisible()){videoShell.classList.remove('idle');return}
   idleTimer=window.setTimeout(()=>{
    idleTimer=0
    if(!shouldKeepVisible()){videoShell.classList.add('idle');hideTip()}
   },3000)
  }
  const revealBar=()=>{
   videoShell.classList.remove('idle')
   scheduleAutoHide()
  }
  const positionSeekTip=(ratio:number,sec:number)=>{
   const rect=seekTrack.getBoundingClientRect()
   if(rect.width<=0){hideTip();return}
   const clamped=Math.max(0,Math.min(1,ratio))
   seekTip.textContent=formatClock(sec)
   seekTip.hidden=false
   const tipW=seekTip.offsetWidth
   if(tipW>0&&rect.width>tipW){
    const half=tipW/2
    const px=Math.max(half,Math.min(rect.width-half,clamped*rect.width))
    seekTip.style.left=`${px}px`
   }else{
    seekTip.style.left=`${clamped*100}%`
   }
  }
  const updateSeekTipAtClientX=(clientX:number)=>{
   if(isBarDisabled()||useNativeControls||tempNativeFs){hideTip();return}
   const dur=knownDuration(vPlayer)
   if(dur<=0||seekInput.disabled){hideTip();return}
   const rect=seekTrack.getBoundingClientRect()
   if(rect.width<=0){hideTip();return}
   const ratio=Math.max(0,Math.min(1,(clientX-rect.left)/rect.width))
   positionSeekTip(ratio,ratio*dur)
  }
  const renderSeekVisual=(curSec:number,dur:number)=>{
   const safeCur=Number.isFinite(curSec)&&curSec>0?Math.min(dur>0?dur:curSec,curSec):0
   if(dur>0){
    const pct=Math.max(0,Math.min(100,(safeCur/dur)*100))
    seekFill.style.width=`${pct}%`
    seekInput.max=String(dur)
    seekInput.value=String(safeCur)
    seekInput.disabled=isBarDisabled()
    const curTxt=formatClock(safeCur),durTxt=formatClock(dur)
    timeEl.textContent=`${curTxt} / ${durTxt}`
    seekInput.setAttribute('aria-valuetext',`${curTxt} / ${durTxt}`)
   }else{
    seekFill.style.width='0%'
    seekBuf.style.width='0%'
    seekInput.max='0'
    seekInput.value='0'
    seekInput.disabled=true
    const curTxt=formatClock(safeCur)
    timeEl.textContent=`${curTxt} / —`
    seekInput.setAttribute('aria-valuetext',curTxt)
    hideTip()
   }
  }
  const renderBuffered=(dur:number)=>{
   if(dur<=0||!vPlayer.buffered||vPlayer.buffered.length===0){seekBuf.style.width='0%';return}
   const curSec=Number.isFinite(vPlayer.currentTime)?vPlayer.currentTime:0
   let end=0
   for(let i=0;i<vPlayer.buffered.length;i++){
    const s=vPlayer.buffered.start(i),e=vPlayer.buffered.end(i)
    if(curSec>=s-0.5&&curSec<=e+0.5){end=Math.max(end,e)}
    else if(e>end&&i===vPlayer.buffered.length-1&&end===0){end=e}
   }
   seekBuf.style.width=`${Math.max(0,Math.min(100,(end/dur)*100))}%`
  }
  const syncBar=()=>{
   const disabled=isBarDisabled()
   const dur=knownDuration(vPlayer)
   if(!isPointerScrubbing){
    renderSeekVisual(vPlayer.currentTime,dur)
   }
   renderBuffered(dur)
   const paused=vPlayer.paused||vPlayer.ended
   playBtn.textContent=paused?'▶':'⏸'
   const playLbl=t(paused?'播放|Play|再生':'暂停|Pause|一時停止')
   playBtn.setAttribute('aria-label',playLbl);playBtn.title=playLbl
   playBtn.disabled=disabled
   const muted=vPlayer.muted||vPlayer.volume===0
   muteBtn.textContent=muted?'🔇':'🔊'
   const muteLbl=t(muted?'取消静音|Unmute|ミュート解除':'静音|Mute|ミュート')
   muteBtn.setAttribute('aria-label',muteLbl);muteBtn.title=muteLbl
   muteBtn.setAttribute('aria-pressed',muted?'true':'false')
   muteBtn.disabled=disabled
   const volVal=muted?0:vPlayer.volume
   volInput.value=String(Math.round(volVal*100)/100)
   volInput.setAttribute('aria-valuetext',`${Math.round(volVal*100)}%`)
   volInput.disabled=disabled
   if(fsBtn){
    const inFs=document.fullscreenElement===videoShell||document.fullscreenElement===vPlayer||webkitFsActive
    fsBtn.textContent=inFs?'⤢':'⛶'
    const fsLbl=t(inFs?'退出全屏|Exit fullscreen|全画面を終了':'进入全屏|Enter fullscreen|全画面表示')
    fsBtn.setAttribute('aria-label',fsLbl);fsBtn.title=fsLbl
    fsBtn.setAttribute('aria-pressed',inFs?'true':'false')
    fsBtn.disabled=disabled
   }
   if(videoNativeBtn)videoNativeBtn.disabled=disabled
   scheduleAutoHide()
  }
  const setNativeControls=(next:boolean,announceChange:boolean)=>{
   if(isBarDisabled())return
   useNativeControls=next
   if(!tempNativeFs){
    vPlayer.controls=next
    videoBar.hidden=next
   }
   if(next){
    hideTip()
    clearIdleTimer()
    videoShell.classList.remove('idle')
   }else{
    syncBar()
    revealBar()
   }
   if(videoNativeBtn)videoNativeBtn.setAttribute('aria-pressed',next?'true':'false')
   if(announceChange){
    announce(t(next
     ?'已切换为浏览器原生视频控件|Switched to native browser video controls|ブラウザ標準の動画コントロールに切り替えました'
     :'已切换为内置视频控制条（支持进度条悬停查看时间点）|Switched to built-in video controls with seek-bar hover timestamp|シークバーのホバー時刻表示付きコントロールに切り替えました'))
   }
  }
  videoNativeBtn=btn('原生控件|Native controls|標準コントロール',()=>setNativeControls(!useNativeControls,true),'outline','切换浏览器原生视频控件|Toggle browser native video controls|ブラウザ標準の動画コントロールに切替')
  videoNativeBtn.setAttribute('aria-pressed','false')
  syncVideoBar=syncBar
  disableVideoBar=()=>{
   clearIdleTimer()
   barHovered=false;seekHovered=false;isPointerScrubbing=false;pendingScrubTarget=null
   hideTip()
   videoShell.classList.remove('idle')
   seekInput.disabled=true
   playBtn.disabled=true
   muteBtn.disabled=true
   volInput.disabled=true
   if(fsBtn)fsBtn.disabled=true
   if(videoNativeBtn)videoNativeBtn.disabled=true
   barCtrl.abort()
  }
  const commitScrub=()=>{
   const target=pendingScrubTarget
   pendingScrubTarget=null
   isPointerScrubbing=false
   if(!seekHovered)hideTip()
   if(target!==null&&!isBarDisabled()){
    lastCommittedScrubAt=Date.now()
    lastCommittedScrubTarget=target
    safeSeek(target,false)
    syncBar()
   }
   scheduleAutoHide()
  }
  seekInput.addEventListener('pointerenter',ev=>{
   if(ev.pointerType==='touch')return
   seekHovered=true
   updateSeekTipAtClientX(ev.clientX)
   revealBar()
  },{signal:barSig})
  seekInput.addEventListener('pointermove',ev=>{
   if(ev.pointerType!=='touch'){
    seekHovered=true
    updateSeekTipAtClientX(ev.clientX)
    revealBar()
   }else if(isPointerScrubbing){
    updateSeekTipAtClientX(ev.clientX)
   }
  },{signal:barSig})
  seekInput.addEventListener('pointerleave',()=>{
   seekHovered=false
   if(!isPointerScrubbing)hideTip()
   scheduleAutoHide()
  },{signal:barSig})
  seekInput.addEventListener('pointercancel',()=>{
   seekHovered=false
   isPointerScrubbing=false
   pendingScrubTarget=null
   hideTip()
   syncBar()
  },{signal:barSig})
  seekInput.addEventListener('blur',()=>{
   if(!seekHovered&&!isPointerScrubbing)hideTip()
  },{signal:barSig})
  seekInput.addEventListener('pointerdown',ev=>{
   if(isBarDisabled()||seekInput.disabled||knownDuration(vPlayer)<=0)return
   isPointerScrubbing=true
   pendingScrubTarget=null
   clearIdleTimer()
   videoShell.classList.remove('idle')
   updateSeekTipAtClientX(ev.clientX)
   const onUp=()=>{if(isPointerScrubbing)commitScrub()}
   const onCancel=()=>{
    if(!isPointerScrubbing)return
    isPointerScrubbing=false;pendingScrubTarget=null
    if(!seekHovered)hideTip()
    syncBar()
   }
   window.addEventListener('pointerup',onUp,{once:true,signal:barSig})
   window.addEventListener('pointercancel',onCancel,{once:true,signal:barSig})
  },{signal:barSig})
  seekInput.addEventListener('input',()=>{
   const dur=knownDuration(vPlayer)
   if(isBarDisabled()||dur<=0||seekInput.disabled)return
   const target=Math.max(0,Math.min(dur,Number(seekInput.value)||0))
   renderSeekVisual(target,dur)
   if(isPointerScrubbing){
    pendingScrubTarget=target
    positionSeekTip(target/dur,target)
    return
   }
   safeSeek(target,false)
  },{signal:barSig})
  seekInput.addEventListener('change',()=>{
   const dur=knownDuration(vPlayer)
   if(isBarDisabled()||dur<=0||seekInput.disabled)return
   const target=Math.max(0,Math.min(dur,Number(seekInput.value)||0))
   if(isPointerScrubbing||pendingScrubTarget!==null){
    pendingScrubTarget=target
    commitScrub()
    return
   }
   if(Date.now()-lastCommittedScrubAt<150&&Math.abs(target-lastCommittedScrubTarget)<0.01)return
   safeSeek(target,false)
   syncBar()
  },{signal:barSig})
  seekInput.addEventListener('keydown',ev=>{
   if(isBarDisabled()||ev.ctrlKey||ev.metaKey||ev.altKey)return
   if(ev.key===' '){
    ev.preventDefault()
    if(!ev.repeat)togglePlay()
    revealBar()
    return
   }
   const dur=knownDuration(vPlayer)
   if(dur<=0||seekInput.disabled)return
   if(ev.key==='ArrowLeft'||ev.key==='ArrowRight'||ev.key==='Home'||ev.key==='End'){
    ev.preventDefault()
    const baseSec=Number.isFinite(vPlayer.currentTime)?vPlayer.currentTime:0
    const target=ev.key==='Home'?0:ev.key==='End'?dur:Math.max(0,Math.min(dur,baseSec+(ev.key==='ArrowRight'?5:-5)))
    if(safeSeek(target,false)){
     renderSeekVisual(target,dur)
     announce(formatClock(target))
    }
    revealBar()
   }
  },{signal:barSig})
  volInput.addEventListener('input',()=>{
   if(isBarDisabled())return
   const v=Math.max(0,Math.min(1,Number(volInput.value)||0))
   vPlayer.volume=v
   vPlayer.muted=v===0
   revealBar()
  },{signal:barSig})
  volInput.addEventListener('keydown',ev=>{
   if(isBarDisabled()||ev.ctrlKey||ev.metaKey||ev.altKey)return
   if(ev.key===' '){ev.preventDefault();if(!ev.repeat)togglePlay();revealBar()}
  },{signal:barSig})
  videoBar.addEventListener('pointerenter',ev=>{if(ev.pointerType!=='touch'){barHovered=true;revealBar()}},{signal:barSig})
  videoBar.addEventListener('pointerleave',()=>{barHovered=false;scheduleAutoHide()},{signal:barSig})
  videoBar.addEventListener('focusin',()=>revealBar(),{signal:barSig})
  videoBar.addEventListener('focusout',()=>queueMicrotask(()=>scheduleAutoHide()),{signal:barSig})
  videoShell.addEventListener('pointermove',ev=>{if(ev.pointerType!=='touch'&&!useNativeControls&&!tempNativeFs)revealBar()},{signal:barSig})
  videoShell.addEventListener('pointerleave',()=>{barHovered=false;seekHovered=false;if(!isPointerScrubbing)hideTip();scheduleAutoHide()},{signal:barSig})
  vPlayer.addEventListener('pointerdown',ev=>{lastPointerType=ev.pointerType},{signal:barSig})
  vPlayer.addEventListener('click',()=>{
   if(isBarDisabled()||useNativeControls||tempNativeFs)return
   if(lastPointerType==='touch'&&videoShell.classList.contains('idle')){
    revealBar()
    return
   }
   togglePlay()
   revealBar()
  },{signal:barSig})
  for(const evName of ['play','pause','ended','timeupdate','durationchange','seeked','progress','volumechange','loadedmetadata','loadeddata'] as const){
   vPlayer.addEventListener(evName,syncBar,{signal:barSig})
  }
  document.addEventListener('fullscreenchange',()=>{
   const fsEl=document.fullscreenElement
   if(fsEl===vPlayer&&!useNativeControls){
    tempNativeFs=true;vPlayer.controls=true;videoBar.hidden=true;hideTip();clearIdleTimer();videoShell.classList.remove('idle')
   }else if(!fsEl&&!webkitFsActive&&tempNativeFs){
    tempNativeFs=false;vPlayer.controls=useNativeControls;videoBar.hidden=useNativeControls
   }
   syncBar()
  },{signal:barSig})
  vPlayer.addEventListener('webkitbeginfullscreen',()=>{
   webkitFsActive=true
   if(!useNativeControls){tempNativeFs=true;vPlayer.controls=true;videoBar.hidden=true;hideTip();clearIdleTimer();videoShell.classList.remove('idle')}
   syncBar()
  },{signal:barSig})
  vPlayer.addEventListener('webkitendfullscreen',()=>{
   webkitFsActive=false
   if(tempNativeFs){tempNativeFs=false;vPlayer.controls=useNativeControls;videoBar.hidden=useNativeControls}
   syncBar()
  },{signal:barSig})
  vPlayer.controls=false
  vPlayer.tabIndex=0
  if(vPlayer.parentNode===body)body.replaceChild(videoShell,vPlayer)
  else body.append(videoShell)
  videoShell.append(vPlayer,videoBar)
  syncBar()
 }
 const togglePiP=()=>{
  if(!(player instanceof HTMLVideoElement)||!canPiP())return
  if(document.pictureInPictureElement===player){
   void document.exitPictureInPicture().then(()=>announce(t('已退出画中画|Exited Picture-in-Picture|ピクチャインピクチャを終了しました'))).catch(()=>{})
  }else{
   void player.requestPictureInPicture().then(()=>announce(t('已开启画中画|Entered Picture-in-Picture|ピクチャインピクチャを開始しました'))).catch(()=>{
    if(!disposed)toast(t('当前浏览器暂无法开启画中画|Picture-in-Picture is unavailable in this browser|このブラウザではピクチャインピクチャを利用できません'),true)
   })
  }
 }
 const openShortcutHelp=()=>{
  if(disposed||revoked)return
  if(helpDlg?.open){helpDlg.querySelector<HTMLElement>('button:not(:disabled)')?.focus({preventScroll:true});return}
  const rows:[string,string][]=[
   ['Space / K','播放或暂停|Play / Pause|再生・一時停止'],
   ['← / →','后退或快进 5 秒|Seek −5 s / +5 s|5秒戻す・進める'],
   ['J / L','后退或快进 10 秒|Seek −10 s / +10 s|10秒戻す・進める'],
   ['↑ / ↓','增大或减小音量 10%|Volume +10% / −10%|音量 +10% / −10%'],
   ['M','静音或取消静音|Mute / Unmute|ミュート切替'],
   ['< / >','调慢或加快播放倍速（0.5×–2×）|Decrease / increase speed (0.5×–2×)|再生速度を変更（0.5×〜2×）'],
   ...(kind==='video'?[
    ['F','切换全屏|Toggle fullscreen|全画面切替'] as [string,string],
    ...(canPiP()?[['P','切换画中画|Toggle Picture-in-Picture|ピクチャインピクチャ切替'] as [string,string]]:[]),
    ['C','切换或关闭同目录外挂字幕|Cycle or turn off external subtitles|外部字幕を切替・オフ'] as [string,string]
   ]:[]),
   ['Shift + ← / → / PageUp / PageDown','切换上一个或下一个文件|Previous / next file|前・次のファイルへ移動'],
   ['?','打开本快捷键说明|Show this shortcuts guide|このショートカット一覧を表示']
  ]
  const dlg=modal('播放器快捷键|Player keyboard shortcuts|プレーヤーショートカット',
   hint('快捷键仅在播放器弹窗内生效，不会干扰输入框、下拉菜单、中文/日文输入法选字或全局快捷键；焦点位于原生音视频控件内时，空格与方向键由浏览器原生控件直接响应。|Shortcuts work only inside the active player dialog and never interfere with form inputs, IME composition, or global shortcuts. When focus is inside native audio/video controls, Space and arrow keys are handled directly by the browser controls.|ショートカットはプレーヤーダイアログ内でのみ有効で、入力欄・日本語/中国語変換・グローバル操作を妨げません。ネイティブの音声・動画コントロールにフォーカスがある間は、スペースと矢印キーはブラウザ標準コントロールで直接操作されます。'),
   div(...rows.map(([k,desc])=>row(h('kbd','',k),h('span','wrap',t(desc)))))
  )
  dlg.append(row(btn(closeText,()=>dlg.close(),'end outline')))
  helpDlg=dlg
  dlg.addEventListener('close',()=>{if(helpDlg===dlg)helpDlg=null},{once:true})
 }
 const speeds=[0.5,1,1.5,2]
 const stepSpeed=(dir:-1|1)=>{
  let idx=speeds.findIndex(s=>Math.abs(s-player.playbackRate)<0.05)
  if(idx<0)idx=1
  const next=speeds[Math.max(0,Math.min(speeds.length-1,idx+dir))]
  if(next===player.playbackRate)return
  player.playbackRate=next
  opts?.onSpeedChange?.(next)
  announce(`${t('播放倍速|Speed|再生速度')} ${next}×`)
 }
 const seekBy=(delta:number)=>{
  if(!Number.isFinite(player.currentTime))return
  const maxDur=Number.isFinite(player.duration)&&player.duration>0?player.duration:Number.POSITIVE_INFINITY
  const target=Math.max(0,Math.min(maxDur,player.currentTime+delta))
  if(safeSeek(target,false))announce(`${delta>0?'+':''}${delta}s (${formatClock(target)})`)
 }
 const onPlayerKeyDown=(e:KeyboardEvent)=>{
  if(disposed||revoked||!dialog||!body.contains(player))return
  const openDialogs=document.querySelectorAll('dialog[open]')
  if(openDialogs[openDialogs.length-1]!==dialog)return
  if(playerIme?.guard(e)||e.isComposing||e.keyCode===229)return
  if(e.ctrlKey||e.metaKey||e.altKey)return
  const el=e.target instanceof Element?e.target:null
  if(el?.closest('input,textarea,select,[contenteditable]:not([contenteditable="false"])'))return
  const onControl=Boolean(el?.closest('button,a,summary'))
  if(onControl&&(e.key===' '||e.key==='Enter'))return
  const onNativeMedia=Boolean(el?.closest('audio')||(el?.closest('video')&&player.controls))
  if(onNativeMedia&&!e.shiftKey&&(e.key===' '||e.key==='Enter'||e.key==='ArrowLeft'||e.key==='ArrowRight'||e.key==='ArrowUp'||e.key==='ArrowDown'))return
  if(e.shiftKey&&(e.key==='ArrowLeft'||e.key==='ArrowRight'))return
  const lower=e.key.toLowerCase()
  if(!e.shiftKey&&(e.key===' '||lower==='k')){
   e.preventDefault()
   if(e.repeat)return
   if(player.paused){void player.play().catch(()=>{});announce(t('继续播放|Playing|再生中'))}
   else{player.pause();announce(t('已暂停|Paused|一時停止'))}
  }else if(!e.shiftKey&&e.key==='ArrowLeft'){
   e.preventDefault();seekBy(-5)
  }else if(!e.shiftKey&&e.key==='ArrowRight'){
   e.preventDefault();seekBy(5)
  }else if(!e.shiftKey&&lower==='j'){
   e.preventDefault();seekBy(-10)
  }else if(!e.shiftKey&&lower==='l'){
   e.preventDefault();seekBy(10)
  }else if(!e.shiftKey&&e.key==='ArrowUp'){
   e.preventDefault()
   const nextVol=Math.min(1,Math.round((player.volume+0.1)*10)/10)
   player.volume=nextVol
   if(player.muted&&nextVol>0)player.muted=false
   announce(`${t('音量|Volume|音量')} ${Math.round(nextVol*100)}%`)
  }else if(!e.shiftKey&&e.key==='ArrowDown'){
   e.preventDefault()
   const nextVol=Math.max(0,Math.round((player.volume-0.1)*10)/10)
   player.volume=nextVol
   announce(`${t('音量|Volume|音量')} ${Math.round(nextVol*100)}%`)
  }else if(!e.shiftKey&&lower==='m'){
   e.preventDefault()
   if(e.repeat)return
   player.muted=!player.muted
   announce(t(player.muted?'已静音|Muted|ミュート':'已取消静音|Unmuted|ミュート解除'))
  }else if(e.key==='<'||(e.key===','&&e.shiftKey)){
   e.preventDefault();stepSpeed(-1)
  }else if(e.key==='>'||(e.key==='.'&&e.shiftKey)){
   e.preventDefault();stepSpeed(1)
  }else if(!e.shiftKey&&lower==='f'&&kind==='video'){
   e.preventDefault()
   if(e.repeat)return
   if(toggleVideoFullscreen)toggleVideoFullscreen()
   else if(document.fullscreenElement){void document.exitFullscreen().catch(()=>{})}
   else{void player.requestFullscreen?.().catch(()=>{})}
  }else if(!e.shiftKey&&lower==='p'&&canPiP()){
   e.preventDefault()
   if(e.repeat)return
   togglePiP()
  }else if(!e.shiftKey&&lower==='c'&&kind==='video'){
   e.preventDefault()
   if(e.repeat)return
   if(subListCtrl){
    announce(t('正在加载字幕列表…|Loading subtitles…|字幕一覧を読み込み中…'))
    return
   }
   if(subListFailed){
    announce(t('正在重新加载外挂字幕列表…|Retrying external subtitles list…|外部字幕一覧を再読込中…'))
    loadSubtitleList(true)
    return
   }
   if(!subSelect||subSelect.disabled||!subItems.length){
    announce(t('当前目录无匹配的同名字幕|No matching external subtitles|同名の外部字幕はありません'))
    return
   }
   const curSub=desiredSubId||activeSubId
   const idx=curSub?subItems.findIndex(it=>it.id===curSub):-1
   const nextId=idx+1<subItems.length?subItems[idx+1].id:''
   subSelect.value=nextId
   void loadSubtitle(nextId)
  }else if(e.key==='?'){
   e.preventDefault()
   if(e.repeat)return
   openShortcutHelp()
  }
 }
 if(dialog)dialog.addEventListener('keydown',onPlayerKeyDown)

 player.addEventListener('pause',onPause)
 player.addEventListener('play',onPlay)
 player.addEventListener('ended',onEnded)
 player.addEventListener('timeupdate',onTimeUpdate)
 player.addEventListener('durationchange',onDurationChange)
 player.addEventListener('seeked',onSeeked)
 player.textTracks?.addEventListener('change',onTextTrackChange)
 window.addEventListener('expired',onExpired)
 window.addEventListener('pagehide',onPageHide)
 window.addEventListener('pageshow',onPageShow)
 document.addEventListener('visibilitychange',onVisibilityChange)

 const onDialogClose=()=>{if(body.contains(player))dispose()}
 const dispose=()=>{
  if(disposed)return
  flushResume(true)
  disposed=true
  lastKnownDuration=0
  focusAfterStatusAction=false
  sequence++
  abortPending()
  pendingRestoreTime=0
  closeInfoModal()
  closeHelpModal()
  disableSubtitleControls()
  modes.disabled=true
  dialogKeyCtrl.abort()
  if(dialog){
   dialog.removeEventListener('keydown',onPlayerKeyDown)
   dialog.removeEventListener('close',onDialogClose)
   delete dialog.dataset.mediaActive
  }
  if(document.pictureInPictureElement===player){
   void document.exitPictureInPicture?.().catch(()=>{})
  }
  if(document.fullscreenElement===videoShellEl||document.fullscreenElement===player){
   void document.exitFullscreen?.().catch(()=>{})
  }
  disableVideoBar?.()
  expires=0;nextRenewAt=0;renewFailures=0;currentUrl=''
  detachPlayerListeners()
  window.removeEventListener('expired',onExpired)
  window.removeEventListener('pagehide',onPageHide)
  window.removeEventListener('pageshow',onPageShow)
  document.removeEventListener('visibilitychange',onVisibilityChange)
  player.onerror=null
  player.onloadedmetadata=null
  player.onloadeddata=null
  delete player.dataset.reparentPause
  pauseInternally()
  player.removeAttribute('src')
  player.load()
 }

 dialog?.addEventListener('close',onDialogClose)

 async function start(attempt=0,notice?:string,directAttempt?:PlaybackTicket){
  if(disposed)return
  if(!hasPendingPrompt()&&isCurrentMetaReady()&&pendingRestoreTime<=0&&!isPendingInternalResumeSeek()&&Number.isFinite(player.currentTime)&&player.currentTime>0){
   const dur=knownDuration(player)
   if(player.ended||(dur>0&&player.currentTime>=dur))resumeTime=0
   else{resumeTime=player.currentTime;resumePromptHandled=true}
  }
  flushResume(true)
  abortPending()
  const version=++sequence
  revoked=false
  ticketErrorRetries=0
  expires=0;nextRenewAt=0;renewFailures=0;currentUrl=''
  pendingRestoreTime=0
  const ctrl=new AbortController()
  runCtrl=ctrl
  const mode=modes.value
  const rate=player.playbackRate
  pauseInternally();player.onerror=null;player.onloadedmetadata=null;player.onloadeddata=null
  syncVideoBar?.()
  setStatusText(notice||t('正在准备播放…|Preparing playback…|再生準備中…'))
  const restart=()=>void start()
  try{
   starting=true
   // A user can try the same original without fetching a second ticket or disabling future checks.
   const ticket=directAttempt&&Date.now()<directAttempt.renewAt?directAttempt:await fetchTicket(mode,ctrl.signal)
   if(disposed||revoked||version!==sequence||runCtrl!==ctrl||ctrl.signal.aborted||mode!==modes.value||videoClosed())return
   starting=false
   syncObservedVersion(ticket.versionId,false)
   if(ticket.versionId!==directAttempt?.versionId&&offerHEVCOptions(ticket))return
   expires=ticket.expires
   nextRenewAt=ticket.renewAt
   currentUrl=ticket.url
   const expectedUrl=currentUrl
   wantPlaying=true
   player.onloadedmetadata=()=>{
    if(disposed||revoked||version!==sequence||currentUrl!==expectedUrl||!matchesExpectedSrc(expectedUrl))return
    hasLoadedMetadata=true
    activeMetaSeq=version
    activeMetaUrl=expectedUrl
    activeMetaDuration=knownDuration(player)
    if(activeMetaDuration>0)lastKnownDuration=activeMetaDuration
    player.playbackRate=rate
    applyActiveSubtitle()
    applyLoadedResume(version,expectedUrl)
    if(focusAfterStatusAction){
     focusAfterStatusAction=false
     if(dialog&&isTopDialog()&&body.contains(player)){
      player.focus({preventScroll:true})
      if(document.activeElement!==player)dialog.querySelector<HTMLElement>('button:not(:disabled)')?.focus({preventScroll:true})
     }
    }
    scheduleRenew()
   }
   player.onloadeddata=()=>{
    if(disposed||revoked||version!==sequence||currentUrl!==expectedUrl||!matchesExpectedSrc(expectedUrl))return
    ticketErrorRetries=0
    renewFailures=0
    loadedOnce=true
    lastAuthCheck=Date.now()
    opts?.onTrackReady?.()
    if(mode!=='hls')scheduleAuthRecheck()
   }
   attachError(version,mode,attempt,restart)
   player.src=currentUrl
   void player.play().catch(()=>{})
  }catch(e){
   if(runCtrl===ctrl)starting=false
   if(disposed||version!==sequence||runCtrl!==ctrl||ctrl.signal.aborted||videoClosed())return
   if(isAuthLoss(e)){stopOnAuthLoss(e);return}
   const handledUnavail=!isPublic&&isStorageUnavailableErr(e)&&opts?.onTrackUnavailable?.({reason:message(e),permanent:false})===true
   renderFailure(message(e),mode,restart,undefined,true,handledUnavail)
  }
 }
 modes.onchange=()=>{if(!disposed&&!revoked)void start()}
 if(!isPublic){
 const info='媒体信息|Media details|メディア情報'
 tools.append(btn(info,()=>{
 if(disposed||revoked)return
 closeInfoModal()
 const view=div()
 const dlg=modal(info,view)
 const infoCloseBtn=btn(closeText,()=>dlg.close(),'end outline')
 dlg.append(row(infoCloseBtn))
 infoDlg=dlg
 let focusInfoRetry=false
 const loadInfo=async()=>{
  infoCtrl?.abort()
  const ic=new AbortController()
  infoCtrl=ic
  view.replaceChildren(h('div','loading',t('加载中…|Loading…|読み込み中…')))
  try{
   const data=await api(src('media').slice(base.length),'GET',undefined,ic.signal)
   if(disposed||revoked||infoCtrl!==ic||ic.signal.aborted||!dlg.open)return
   const seconds=Number(data.format?.duration)
   const am=data.audioMeta&&typeof data.audioMeta==='object'?data.audioMeta as Record<string,unknown>:null
   const tagCards:HTMLElement[]=[]
   if(typeof am?.title==='string'&&am.title.trim())tagCards.push(card(title('标题|Title|タイトル'),h('p','muted wrap',am.title.trim())))
   if(typeof am?.artist==='string'&&am.artist.trim())tagCards.push(card(title('艺术家|Artist|アーティスト'),h('p','muted wrap',am.artist.trim())))
   if(typeof am?.album==='string'&&am.album.trim())tagCards.push(card(title('专辑|Album|アルバム'),h('p','muted wrap',am.album.trim())))
   const rawStreams=Array.isArray(data.streams)?data.streams:[]
   const streamCards:HTMLElement[]=rawStreams.map((stream:Record<string,unknown>)=>{
    const disp=stream.disposition&&typeof stream.disposition==='object'?stream.disposition as Record<string,unknown>:null
    const isCover=stream.codec_type==='video'&&Number(disp?.attached_pic)===1
    const w=Number(stream.width),hVal=Number(stream.height),ch=Number(stream.channels)
    const desc=isCover
     ?(w>0&&hVal>0?`${t('内嵌封面|Embedded cover|埋め込みカバー')} · ${w} × ${hVal}`:t('内嵌封面|Embedded cover|埋め込みカバー'))
     :(w>0&&hVal>0?`${w} × ${hVal}`:ch>0?`${ch} ${t('声道|channels|チャンネル')}`:String(stream.codec_type||'—'))
    return card(h('h2','',String(stream.codec_name||'—')),h('p','muted wrap',desc))
   })
   view.replaceChildren(...[...tagCards,h('p','muted wrap',String(data.format?.format_name||'—')),Number.isFinite(seconds)&&h('p','muted',Math.round(seconds)+' s'),...streamCards].filter((x):x is HTMLElement=>!!x))
   if(focusInfoRetry&&dlg.open){
    focusInfoRetry=false
    infoCloseBtn.focus({preventScroll:true})
   }
  }catch(e){
   if(disposed||revoked||infoCtrl!==ic||ic.signal.aborted||!dlg.open)return
   const errEl=h('div','error',message(e))
   errEl.setAttribute('role','alert')
   const retryBtn=btn(retry,()=>{focusInfoRetry=true;void loadInfo()},'outline')
   view.replaceChildren(errEl,retryBtn)
   if(focusInfoRetry&&dlg.open){
    focusInfoRetry=false
    retryBtn.focus({preventScroll:true})
   }
  }finally{
   if(infoCtrl===ic)infoCtrl=null
  }
 }
 dlg.addEventListener('close',()=>{if(infoDlg===dlg){infoDlg=null;infoCtrl?.abort();infoCtrl=null}},{once:true})
 void loadInfo()
 },'outline'))
 updateVideoPoster(observedVersionId)
 }
 if(kind==='video'){
  if(canPiP())tools.append(btn('画中画|PiP|ピクチャインピクチャ',togglePiP,'outline','切换画中画（P）|Toggle Picture-in-Picture (P)|ピクチャインピクチャ切替（P）'))
  if(videoNativeBtn)tools.append(videoNativeBtn)
  loadSubtitleList(false)
 }
 tools.append(btn('快捷键|Shortcuts|ショートカット',openShortcutHelp,'outline','播放器快捷键说明（?）|Player keyboard shortcuts (?)|プレーヤーショートカット（?）'))
 body.prepend(status);body.append(srLive);tools.append(modes);void start()
 return dispose
}
