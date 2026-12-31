// SPDX-License-Identifier: AGPL-3.0-only
import {
  localURL, api, post, patch, del, list, query, response, idempotencyKey,
  id, base, filePath, content, download, ApiError, type Entry, type Data, type LinkPolicy
} from './api'
import {
  h, div, row, card, btn, go, topErrorForm, input, select,
  field, itemField, img, title, hint, t, lang, state, toast, fail, message, load, modal, ask,
  registerUnsavedGuard, syncUnsavedBeforeUnload,
  copyStrict, facts, date, size, pref, prefs, labels, save, retry, back, closeText,
  empty, done, userAvatar, category, downloadText, lazyChunk, isChunkLoadError, refreshPageLabel, stopMiniPlayers, imeEvent, trackIme, type Action
} from './ui'

export {category, downloadText}
function appendQueryParam(path:string,key:string,val:string){
 return path+(path.includes('?')?'&':'?')+encodeURIComponent(key)+'='+encodeURIComponent(val)
}
function formatDecimalBytes(n:number){
 if(!Number.isFinite(n)||n<0)return '—'
 const units=['B','KB','MB','GB','TB']
 let v=n,i=0
 while(v>=1000&&i<units.length-1){v/=1000;i++}
 return `${i===0?Math.round(v):Number(v.toFixed(2))} ${units[i]}`
}
let bundleSessionSeq=0
let supersedeBundle:(()=>void)|null=null
export function downloadFolderBundle(apiPath:string,filename:string,folderName:string,postBody?:Data,opts?:{signal?:AbortSignal;onAccessLost?:()=>void}):Promise<void>{
 if(opts?.signal?.aborted)return Promise.resolve()
 supersedeBundle?.()
 const mySeq=++bundleSessionSeq
 const initHash=location.hash
 const isPublic=apiPath.startsWith('/public/')
 const origOpener=document.activeElement instanceof HTMLElement&&document.activeElement!==document.body?document.activeElement:null
 return new Promise<void>(resolve=>{
  let settled=false,handedOff=false,started=false,finished=false,cancelled=false,closedByNav=false,accessLost=false,cancelNotified=false
  let activeReader:{cancel():Promise<void>}|null=null
  const finish=()=>{if(!settled){settled=true;resolve()}}
  const ctrl=new AbortController()
  const isDead=()=>cancelled||ctrl.signal.aborted||mySeq!==bundleSessionSeq||Boolean(opts?.signal?.aborted)
  const abortQueue=()=>{
   ctrl.abort()
   if(activeReader){const rd=activeReader;activeReader=null;void rd.cancel().catch(()=>{})}
  }
  const notifyCancelled=()=>{
   if(cancelNotified)return
   cancelNotified=true
   toast(t('已取消打包下载排队。|ZIP download queue cancelled.|ZIPダウンロードの待機をキャンセルしました。'))
  }
  const meta=h('p','muted wrap',t('正在检查打包内容并获取下载槽位…|Checking folder contents and requesting a ZIP slot…|フォルダ内容を確認してスロットを取得しています…'))
  meta.setAttribute('aria-live','polite')
  const statusEl=h('p','wrap',t('阶段：排队等待中（尚未开始下载）|Stage: Queuing (download has not started yet)|状態：待機中（ダウンロード未開始）'))
  statusEl.setAttribute('role','status')
  statusEl.setAttribute('aria-live','polite')
  const errEl=h('p','error wrap','')
  errEl.role='alert'
  errEl.hidden=true
  const noticeEl=hint('打包下载（ZIP 流）不支持断点续传；交由浏览器开始后不代表下载已完成，请保持网络稳定并以浏览器下载记录为准。|Folder ZIP download streams directly without resume support. Handoff to your browser does not mean the download has finished; keep your connection stable and check your browser’s downloads list.|フォルダZIPダウンロードは再開（レジューム）非対応です。ブラウザへの引き継ぎは完了を意味しないため、通信を安定させブラウザのダウンロード一覧で完了をご確認ください。')
  const cancelBtn=btn('取消排队|Cancel|キャンセル',()=>{
   if(!handedOff&&!started&&!finished){
    cancelled=true
    finished=true
    abortQueue()
    notifyCancelled()
   }
   if(d.open)d.close()
  },'outline')
  const closeBtn=btn(closeText,()=>{if(d.open)d.close()},'primary')
  closeBtn.hidden=true
  const d=modal('打包下载|Folder ZIP download|フォルダZIPダウンロード',h('strong','wrap',folderName),meta,statusEl,errEl,noticeEl,row(cancelBtn,closeBtn))
  d.dataset.customFocus='1'
  const focusIfTop=(el:HTMLElement)=>{
   if(!d.open||isDead()||!el.isConnected||(el as HTMLButtonElement).disabled)return
   const openDialogs=document.querySelectorAll('dialog[open]')
   if(openDialogs[openDialogs.length-1]===d)el.focus({preventScroll:true})
  }
  const leaveOrSupersede=(isSupersede:boolean)=>{
   closedByNav=true
   if(!handedOff&&!started){
    cancelled=true
    finished=true
   }
   abortQueue()
   if(d.open)d.close()
   if(isSupersede)finish()
  }
  const mySupersede=()=>leaveOrSupersede(true)
  supersedeBundle=mySupersede
  const onLeave=()=>leaveOrSupersede(false)
  window.addEventListener('hashchange',onLeave)
  window.addEventListener('pagehide',onLeave)
  opts?.signal?.addEventListener('abort',onLeave,{once:true})
  d.addEventListener('close',()=>{
   window.removeEventListener('hashchange',onLeave)
   window.removeEventListener('pagehide',onLeave)
   opts?.signal?.removeEventListener('abort',onLeave)
   if(supersedeBundle===mySupersede)supersedeBundle=null
   if(!handedOff&&!started&&!finished){
    cancelled=true
    finished=true
    abortQueue()
    if(!closedByNav&&mySeq===bundleSessionSeq&&!opts?.signal?.aborted&&location.hash===initHash){
     notifyCancelled()
    }
   }else if(!started){
    abortQueue()
   }
   finish()
   if(closedByNav||location.hash!==initHash||mySeq!==bundleSessionSeq||opts?.signal?.aborted||document.querySelector('dialog[open]'))return
   if(accessLost&&opts?.onAccessLost){
    opts.onAccessLost()
    return
   }
   const active=document.activeElement
   if(origOpener?.isConnected&&!(origOpener as HTMLButtonElement).disabled&&(!active||active===document.body||!active.isConnected)){
    origOpener.focus({preventScroll:true})
   }
  },{once:true})
  const showError=(msg:string)=>{
   if(isDead()||finished)return
   finished=true
   if(!d.open)return
   errEl.textContent=msg
   errEl.hidden=false
   statusEl.textContent=''
   cancelBtn.hidden=true
   cancelBtn.disabled=true
   closeBtn.hidden=false
   focusIfTop(closeBtn)
  }
  const formatQueue=(q:Data)=>{
   const pos=Number(q.position||1),qLen=Number(q.queueLength||pos),active=Number(q.activeGlobal||0),maxG=Number(q.maxGlobal||3),l=lang()
   if(q.reason==='requester'){
    return l==='en'
     ?`Queued at position #${pos} (1 active folder ZIP download per user; yours will start automatically once the previous one finishes).`
     :l==='ja'
     ?`待機中：${pos} 番目（ユーザーあたり同時 1 件のため、先行の完了後に自動で開始します）。`
     :`正在排队：第 ${pos} 位（每用户同时 1 个打包下载，前序结束后将自动开始）。`
   }
   return l==='en'
    ?`Queued at position #${pos} of ${qLen} (${active}/${maxG} site-wide ZIP slots in use; yours will start automatically when a slot frees up).`
    :l==='ja'
    ?`待機中：${pos} / ${qLen} 番目（サイト全体 ${active}/${maxG} 枠を使用中。空き次第自動で開始します）。`
    :`正在排队：第 ${pos} 位（共 ${qLen} 个排队，全站并发 ${active}/${maxG}，空闲后将自动开始）。`
  }
  const formatSummary=(info:Data)=>{
   const n=Number(info.fileCount||0),bytes=Number(info.totalBytes||0),l=lang()
   const mf=typeof info.maxFiles==='number'&&info.maxFiles>0?info.maxFiles:null
   const mb=typeof info.maxBytes==='number'&&info.maxBytes>0?info.maxBytes:null
   const limText=mf!==null&&mb!==null
    ?(l==='en'?` · limit ${mf.toLocaleString()} files / ${formatDecimalBytes(mb)}`:l==='ja'?` · 上限 ${mf.toLocaleString()} 件 / ${formatDecimalBytes(mb)}`:` · 当前上限：${mf.toLocaleString()} 个文件 / ${formatDecimalBytes(mb)}`)
    :''
   return (l==='en'
    ?`${n} file(s) · ${formatDecimalBytes(bytes)}`
    :l==='ja'
    ?`${n} 件のファイル · ${formatDecimalBytes(bytes)}`
    :`共 ${n} 个文件 · ${formatDecimalBytes(bytes)}`)+limText
  }
  const formatBundleErr=(e:unknown)=>{
   if(e instanceof ApiError&&e.status===413&&e.code==='too_large'){
    const mf=typeof e.data?.maxFiles==='number'&&e.data.maxFiles>0?e.data.maxFiles:100000
    const mb=typeof e.data?.maxBytes==='number'&&e.data.maxBytes>0?e.data.maxBytes:50000000000
    const fc=typeof e.data?.fileCount==='number'?e.data.fileCount:null
    const tb=typeof e.data?.totalBytes==='number'?e.data.totalBytes:null
    const exceeded=String(e.data?.limitExceeded||'')
    const early=Boolean(e.data?.stoppedEarly)
    const l=lang()
    const limBytes=formatDecimalBytes(mb)
    const subjectZh=postBody?'所选打包内容':'文件夹内'
    const subjectEn=postBody?'Selected items':'Folder'
    const subjectJa=postBody?'選択項目':'フォルダ内'
    const curPart=fc!==null&&tb!==null
     ?(early
      ?(l==='en'?` (stopped scanning early at ≥${fc.toLocaleString()} file(s), ≥${formatDecimalBytes(tb)})`
       :l==='ja'?`（少なくとも ${fc.toLocaleString()} 件・${formatDecimalBytes(tb)} を検出した時点で走査を停止）`
       :`（已遍历至少 ${fc.toLocaleString()} 个文件、${formatDecimalBytes(tb)} 即提前停止）`)
      :(l==='en'?` (${postBody?'selection':'this folder'} has ${fc.toLocaleString()} file(s), ${formatDecimalBytes(tb)})`
       :l==='ja'?`（対象：${fc.toLocaleString()} 件・${formatDecimalBytes(tb)}）`
       :`（本次含 ${fc.toLocaleString()} 个文件、${formatDecimalBytes(tb)}）`))
     :''
    if(exceeded==='files'){
     return l==='en'
      ?`${subjectEn} file count exceeds the current single-archive limit (max ${mf.toLocaleString()} file(s), ${limBytes})${curPart}. Please download in smaller batches.`
      :l==='ja'
      ?`${subjectJa}のファイル数が1回あたりの上限（最大 ${mf.toLocaleString()} 件・${limBytes}）を超えています${curPart}。分割してダウンロードしてください。`
      :`${subjectZh}文件数超出当前单次打包上限（最多 ${mf.toLocaleString()} 个文件、${limBytes}）${curPart}，请分批下载。`
    }
    if(exceeded==='bytes'){
     return l==='en'
      ?`${subjectEn} total size exceeds the current single-archive limit (max ${mf.toLocaleString()} file(s), ${limBytes})${curPart}. Please download in smaller batches.`
      :l==='ja'
      ?`${subjectJa}の合計サイズが1回あたりの上限（最大 ${mf.toLocaleString()} 件・${limBytes}）を超えています${curPart}。分割してダウンロードしてください。`
      :`${subjectZh}总大小超出当前单次打包上限（最多 ${mf.toLocaleString()} 个文件、${limBytes}）${curPart}，请分批下载。`
    }
    return l==='en'
     ?`ZIP download exceeds the current single-archive limit (max ${mf.toLocaleString()} file(s) and ${limBytes})${curPart}. Please download in smaller batches.`
     :l==='ja'
     ?`ZIPダウンロードが現在の1回あたりの上限（最大 ${mf.toLocaleString()} 件・${limBytes}）を超えています${curPart}。分割してダウンロードしてください。`
     :`打包下载超出当前单次上限（最多 ${mf.toLocaleString()} 个文件且不超过 ${limBytes}）${curPart}，请分批下载。`
   }
   if(e instanceof ApiError){
    if(e.status===401){
     accessLost=true
     if(!isPublic)window.dispatchEvent(new Event('expired'))
     return t('登录状态已失效，请重新登录后重试打包下载。|Your session has expired. Sign in again and retry the ZIP download.|ログイン状態が期限切れです。再度ログインしてからZIPダウンロードをお試しください。')
    }
    if(isPublic&&(e.status===403||e.status===404||e.status===410||e.code==='password_required'||e.code==='gone'||e.code==='limit')){
     if(e.code!=='referer_forbidden')accessLost=true
     return message(e)
    }
    if(!isPublic&&(e.status===403||e.status===404||e.status===410)&&(!e.code||e.code==='not_found'||e.code==='forbidden'||e.code==='denied'||e.code==='gone')){
     accessLost=true
     return t(postBody
      ?'部分所选项目已不存在、已移入回收站或访问权限已取消，无法打包下载；请刷新列表后重新选择。|One or more selected items no longer exist, were moved to Trash, or access was revoked. Refresh the list and select again.|選択した項目の一部が存在しないか、ゴミ箱へ移動またはアクセス権が取り消されたためZIPダウンロードできません。一覧を更新して再選択してください。'
      :'目标文件夹已不存在、已移入回收站或访问权限已取消，无法打包下载。|This folder no longer exists, was moved to Trash, or access was revoked.|対象フォルダが存在しないか、ゴミ箱へ移動またはアクセス権が取り消されたためZIPダウンロードできません。')
    }
   }
   return message(e)
  }
  const handleEvent=(ev:string,raw:string)=>{
   if(isDead()||finished)return
   let payload:Data={}
   try{payload=raw?JSON.parse(raw):{}}catch{payload={}}
   if(ev==='info'){
    if(d.open)meta.textContent=formatSummary(payload)
   }else if(ev==='queue'){
    if(d.open&&!handedOff)statusEl.textContent=formatQueue(payload)
   }else if(ev==='ready'){
    if(!d.open||handedOff)return
    if(typeof payload.fileCount==='number'||typeof payload.totalBytes==='number')meta.textContent=formatSummary(payload)
    const ticket=String(payload.ticket||'')
    if(!ticket){showError(t('未能获取下载凭证，请重试。|Failed to obtain download ticket. Please try again.|ダウンロード資格情報を取得できませんでした。再試行してください。'));return}
    handedOff=true
    cancelBtn.hidden=true
    cancelBtn.disabled=true
    closeBtn.hidden=false
    statusEl.textContent=t('槽位已就绪，正在交由浏览器发起下载（不代表已完成）…|Slot ready — handing off download to your browser (not yet completed)…|スロット確保済み。ブラウザへダウンロードを引き継いでいます（完了ではありません）…')
    const dlName=postBody&&typeof payload.folderName==='string'&&payload.folderName.endsWith('.zip')?payload.folderName:filename
    download(base+appendQueryParam(apiPath,'bundleTicket',ticket),dlName)
   }else if(ev==='started'){
    started=true;finished=true
    if(d.open){
     statusEl.textContent=t('打包下载已交由浏览器开始（不代表下载已完成）：不支持断点续传，请保持网络稳定；实际进度与完成状态请以浏览器下载记录为准，若途中中断或失败，请重新发起打包。|Folder ZIP download handed off to your browser (not yet completed): resuming is not supported; keep your connection stable and check your browser’s downloads list for completion. If interrupted, start a new ZIP download.|フォルダZIPダウンロードをブラウザへ引き継ぎました（完了ではありません）：再開非対応のため通信を安定させ、完了状況はブラウザのダウンロード一覧でご確認ください。途中で中断した場合は再度開始してください。')
     cancelBtn.hidden=true
     cancelBtn.disabled=true
     closeBtn.hidden=false
     focusIfTop(closeBtn)
    }
    finish()
   }else if(ev==='error'){
    showError(formatBundleErr(new ApiError(Number(payload.status||0),payload)))
   }
  }
  void (async()=>{
   try{
    const r=await response(appendQueryParam(apiPath,'queue','1'),postBody?'POST':'GET',postBody,{Accept:'text/event-stream'},ctrl.signal)
    if(isDead()||!d.open){void r.body?.cancel?.().catch(()=>{});return}
    if(!r.body){
     if(postBody){
      showError(t('当前浏览器暂不支持流式排队，请更新浏览器后重试。|Streaming queue is unavailable in this browser. Please update and try again.|このブラウザでは待機ストリームを利用できません。'))
      return
     }
     if(isDead()||!d.open||handedOff)return
     handedOff=true;started=true;finished=true
     download(base+apiPath,filename)
     if(d.open)d.close()
     return
    }
    const reader=r.body.getReader(),dec=new TextDecoder()
    activeReader=reader
    if(isDead()||!d.open){abortQueue();return}
    let buf=''
    while(true){
     if(isDead()||finished)break
     const {done:eof,value}=await reader.read()
     if(isDead()||finished)break
     if(value)buf+=dec.decode(value,{stream:true}).replace(/\r\n/g,'\n')
     let idx=buf.indexOf('\n\n')
     while(idx>=0){
      if(isDead()||finished)break
      const block=buf.slice(0,idx)
      buf=buf.slice(idx+2)
      let ev='',dataLines:string[]=[]
      for(const line of block.split('\n')){
       if(!line||line.startsWith(':'))continue
       if(line.startsWith('event:'))ev=line.slice(6).trim()
       else if(line.startsWith('data:'))dataLines.push(line.slice(5).trimStart())
      }
      if(ev)handleEvent(ev,dataLines.join('\n'))
      idx=buf.indexOf('\n\n')
     }
     if(eof)break
    }
    if(activeReader===reader)activeReader=null
    if(!finished&&!isDead()){
     if(handedOff){
      finished=true
      if(d.open){
       statusEl.textContent=t('已交由浏览器发起下载（未收到服务端开始确认，不代表已完成），请以浏览器下载记录为准；若未开始下载请重试。|Download request was handed off to your browser without a server start confirmation (does not mean completed). Check your browser’s downloads list or retry if it did not start.|ブラウザへダウンロードを引き継ぎました（開始確認は未受信・完了ではありません）。ブラウザのダウンロード一覧をご確認のうえ、開始されていない場合は再試行してください。')
       cancelBtn.hidden=true
       cancelBtn.disabled=true
       closeBtn.hidden=false
       focusIfTop(closeBtn)
      }
      finish()
     }else{
      showError(t('排队连接已中断，请重试。|Queue connection closed unexpectedly. Please try again.|待機接続が切断されました。再試行してください。'))
     }
    }
   }catch(e){
    activeReader=null
    if(isDead()||finished)return
    showError(formatBundleErr(e))
   }
  })()
 })
}
export function downloadMultiBundle(ids:string[],filename:string,titleLabel:string,opts?:{signal?:AbortSignal;onAccessLost?:()=>void}):Promise<void>{
 return downloadFolderBundle('/files/download',filename,titleLabel,{ids},opts)
}
const unavailable='无法预览此文件|Preview unavailable|プレビューできません',permission={read:'只读|Read only|読み取り',write:'读写|Read and write|読み書き'}
const copyWebLabel='复制网页链接|Copy web link|共有リンクをコピー'
const qrWebLabel='网页二维码|Web QR|QRコード'
const copyDirectLabel='复制直链|Copy direct link|直接リンクをコピー'
const revoke='撤销|Revoke|取り消す'
const removeRecordLabel='移除历史记录|Remove record|履歴を削除'
const editLabel='编辑|Edit|編集'
const MAX_SHARE_NOTE_CHARS=200
const normalizeShareNote=(raw:string)=>raw.replace(/\r\n?/g,'\n').trim()
const countUnicodeChars=(s:string)=>Array.from(s).length
function renderPlainShareNote(note:string):HTMLElement{
 const box=h('p','shareNoteBox wrap')
 box.append(h('strong','',t('附言：|Note: |メモ：')),document.createTextNode(note))
 return box
}

const noteURLPattern=/https?:\/\/[^\s<>"'`]+/gi
function trimNoteURL(raw:string):[string,string]{
 let u=raw,trail=''
 while(u.length>0){
  const last=u[u.length-1]
  if(/[.,!?;:，。！？；：、'"」』】》〉\]}]/.test(last)){
   trail=last+trail;u=u.slice(0,-1);continue
  }
  if(last===')'){
   const opens=(u.match(/\(/g)||[]).length
   const closes=(u.match(/\)/g)||[]).length
   if(closes>opens){trail=last+trail;u=u.slice(0,-1);continue}
  }
  break
 }
 return [u,trail]
}
function renderNote(note:string):HTMLElement{
 const p=h('p','wrap noteText')
 let lastIdx=0
 noteURLPattern.lastIndex=0
 for(const m of note.matchAll(noteURLPattern)){
  const idx=m.index??0
  if(idx>lastIdx)p.append(document.createTextNode(note.slice(lastIdx,idx)))
  const [candidate,trail]=trimNoteURL(m[0])
  let validHref=''
  try{
   const parsed=new URL(candidate)
   if((parsed.protocol==='http:'||parsed.protocol==='https:')&&parsed.hostname&&!parsed.username&&!parsed.password){
    validHref=parsed.href
   }
  }catch{}
  if(validHref){
   const a=h('a','noteLink')
   a.href=validHref
   a.target='_blank'
   a.rel='noopener noreferrer nofollow'
   a.textContent=candidate
   p.append(a)
   if(trail)p.append(document.createTextNode(trail))
  }else{
   p.append(document.createTextNode(m[0]))
  }
  lastIdx=idx+m[0].length
 }
 if(lastIdx<note.length)p.append(document.createTextNode(note.slice(lastIdx)))
 return p
}
const shareAccessLimitError='访问次数上限须为 0（不限）或 1 至 100000 之间的整数|The access limit must be 0 (unlimited) or a whole number from 1 to 100000.|アクセス上限は 0（無制限）または 1〜100000 の整数で指定してください。'
function describeRuleSummary(opts:{hasPassword:boolean;previewOnly:boolean;direct:boolean;cap:number;expiryText:string}){
 const l=lang()
 const access=opts.hasPassword
  ?(l==='en'?'Anyone with password':l==='ja'?'パスワードを知る人が':'凭密码访问')
  :(l==='en'?'Anyone with link':l==='ja'?'リンクを知る人が':'持链接者')
 const mode=opts.previewOnly
  ?(l==='en'?'can preview only':l==='ja'?'プレビューのみ可':'仅可预览')
  :opts.direct
  ?(l==='en'?'can preview, download, and use direct link':l==='ja'?'プレビュー・ダウンロード・直接リンク可':'可预览、下载及直链访问')
  :(l==='en'?'can preview and download':l==='ja'?'プレビュー・ダウンロード可':'可预览和下载')
 const capPart=opts.cap>0
  ?(l==='en'?`, access limit of ${opts.cap}`:l==='ja'?`・アクセス上限 ${opts.cap} 回`:`，访问次数上限为 ${opts.cap} 次`)
  :''
 return l==='en'?`${access} ${mode}${capPart}; ${opts.expiryText}.`:l==='ja'?`${access}${mode}${capPart}（${opts.expiryText}）`:`${access}${mode}${capPart}，${opts.expiryText}。`
}

type AudioPlayOrder='sequential'|'loop-one'|'shuffle'
export interface AudioPlaylistLoader{
 hasMore():boolean
 loadNext(signal?:AbortSignal):Promise<{added:Entry[];hasMore:boolean;accept():boolean}>
}

function isVisibleFocusable(el:HTMLElement):boolean{
 if(!el.isConnected||el.hidden||el.closest('[hidden],[inert]'))return false
 if((el as HTMLButtonElement).disabled)return false
 return el.getClientRects().length>0
}
function focusVisibleFallback():void{
 const selectors=[
  'dialog[open]:last-of-type button:not(:disabled)',
  'dialog[open]:last-of-type [tabindex]:not([tabindex="-1"])',
  '.explorer .filename',
  '.explorer button:not(:disabled),.explorer input:not(:disabled),.explorer select:not(:disabled)',
  '.scroll button:not(:disabled),.scroll a[href],.scroll input:not(:disabled),.scroll select:not(:disabled)',
  'main button:not(:disabled),main a[href],main input:not(:disabled),main select:not(:disabled)',
  '.top button:not(:disabled),.top a[href],.top input:not(:disabled)'
 ]
 for(const sel of selectors){
  for(const el of document.querySelectorAll<HTMLElement>(sel)){
   if(isVisibleFocusable(el)){el.focus({preventScroll:true});return}
  }
 }
}
const playbackStateLabel=(paused:boolean):string=>t(paused?'已暂停|Paused|一時停止':'正在播放|Playing|再生中')
let reparentSeq=0
function reparentAudio(el:HTMLMediaElement,moveFn:()=>void,canResume:()=>boolean,onSettled?:()=>void){
 const wasPlaying=!el.paused&&!el.ended
 const token=wasPlaying?String(++reparentSeq):''
 if(token)el.dataset.reparentPause=token
 else delete el.dataset.reparentPause
 moveFn()
 if(token){
  if(el.paused&&!el.ended&&canResume()&&el.dataset.reparentPause===token)void el.play().catch(()=>{})
  queueMicrotask(()=>{
   if(el.isConnected&&el.paused&&!el.ended&&canResume()&&el.dataset.reparentPause===token)void el.play().catch(()=>{})
   window.setTimeout(()=>{
    if(el.dataset.reparentPause!==token)return
    delete el.dataset.reparentPause
    onSettled?.()
   },0)
  })
 }
}
let previewHistorySeq=0
function buildPreviewUrl(entryId:string|null):string{
 const url=new URL(location.href)
 if(entryId)url.searchParams.set('preview',entryId)
 else url.searchParams.delete('preview')
 return url.pathname+url.search+url.hash
}
interface PublicPreviewCloseExpectation{
 previewToken:string
 baseEntryId:string
}
interface PublicActivePreviewHandle{
 previewToken:string
 getBaseEntryId:()=>string
 isOpen:()=>boolean
 onBrowseSync:(mode:'push'|'replace',snap:unknown)=>'pushed'|'deferred_replace'|'not_active'
}
interface PublicShareHistorySession{
 routeKey:string
 onPreviewOpen:()=>void
 setActivePreview:(handle:PublicActivePreviewHandle)=>void
 clearActivePreview:(handle:PublicActivePreviewHandle)=>void
 hasPendingRelease:(previewToken:string)=>boolean
 setDeferredPreviewCommit:(commit:()=>void)=>void
 clearDeferredPreviewCommit:(commit:()=>void)=>void
 onPreviewReleaseStart:(previewToken:string,baseEntryId:string)=>void
 onPreviewReleaseAbort:(previewToken:string)=>void
}
let publicShareViewSeq=0
let publicShareEntrySeq=0
const publicShareSessions=new Map<string,PublicShareHistorySession>()
function cloneHistoryStateObject(raw:unknown):Record<string,unknown>{
 return raw&&typeof raw==='object'&&!Array.isArray(raw)?{...(raw as Record<string,unknown>)}:{}
}
export function preview(x:Entry,all:Entry[],publicPath='',previewOnly=false,onAuthLost?:()=>void,officePreview?:{enabled?:boolean;state?:string;maxBytes?:number},navOpts?:{onExit?:(lastEntry:Entry)=>void;initialFocus?:'prev'|'next'|'key';playlist?:AudioPlaylistLoader;opener?:HTMLElement|null;historyToken?:string;historyPushed?:boolean;openedHash?:string;openedRouteKey?:string;publicSessionId?:string;reuseExistingQuery?:boolean}){
 const origOpener=navOpts?.opener!==undefined?navOpts.opener:(document.activeElement instanceof HTMLElement&&document.activeElement!==document.body?document.activeElement:null)
 document.querySelectorAll<HTMLDialogElement>('dialog.viewer[open]').forEach(old=>old.close())
 let cur=x
 const offInfo=officePreview||(!publicPath&&state.site?.officePreview&&typeof state.site.officePreview==='object'?state.site.officePreview:undefined)
 const kind=category(x)
 const trackSrc=(entry:Entry,action:string)=>publicPath?base+publicPath+'/'+action+query({fileId:entry.id}):content(entry,action)+(entry.previewVersion?query({versionId:entry.previewVersion}):'')
 const src=(action:string)=>trackSrc(cur,action)
 const isSVG=x.kind==='file'&&/\.svg$/i.test(x.name)
 const isTS=x.kind==='file'&&/\.ts$/i.test(x.name)
 const isZip=x.kind==='file'&&/\.zip$/i.test(x.name)
 const isPinnedVersion=Boolean(!publicPath&&x.previewVersion)
 const isHistoricalVersion=Boolean(isPinnedVersion&&x.previewVersionIsHistorical!==false)
 const pinnedVerLabel=isPinnedVersion&&typeof x.previewVersionLabel==='string'?x.previewVersionLabel.trim():''
 const buildMediaOpts=(entry:Entry)=>{
  const pinned=Boolean(!publicPath&&entry.previewVersion)
  const historical=Boolean(pinned&&entry.previewVersionIsHistorical!==false)
  const initVer=String(entry.previewVersion||entry.versionId||'')
  const keyBase=(publicPath?'pub:':'u:'+(state.user?.id||'')+':')+entry.id
  return {
   fileKeyBase:keyBase,
   fileKey:keyBase+':'+initVer,
   previewOnly,
   onDownload:previewOnly?undefined:()=>download(trackSrc(entry,'download'),entry.name),
   isPinnedVersion:pinned,
   isHistoricalVersion:historical,
   initialVersionId:initVer
  }
 }
 const mediaOpts=buildMediaOpts(x)
 const publicNotice=publicPath?h('p','viewerNotice wrap',t(previewOnly
  ?'预览效果可能与原文件略有不同；仅预览模式只隐藏下载入口，无法阻止截图或录屏。|Preview may differ slightly from the original. Preview-only hides download controls only and cannot prevent screenshots or recording.|プレビューは元のファイルと若干異なる場合があります。プレビュー専用はダウンロード入口を隠すのみで、画面キャプチャは防げません。'
  :'预览效果可能与原文件略有不同。|Preview may differ slightly from the original file.|プレビューは元のファイルと若干異なる場合があります。')):null
 const versionNotice=isPinnedVersion?h('p','viewerNotice wrap',pinnedVerLabel
  ?(isHistoricalVersion
   ?(lang()==='en'?`Previewing historical version ${pinnedVerLabel} (does not affect or replace the current version).`:lang()==='ja'?`履歴バージョン ${pinnedVerLabel} をプレビュー中です（現在のバージョンには影響しません）。`:`当前正在预览历史版本 ${pinnedVerLabel}（不影响或替换当前版本）。`)
   :(lang()==='en'?`Preview is pinned to selected version ${pinnedVerLabel}.`:lang()==='ja'?`選択したバージョン ${pinnedVerLabel} に固定してプレビュー中です。`:`当前预览已锁定至所选版本 ${pinnedVerLabel}。`))
  :t(isHistoricalVersion
   ?'当前正在预览历史版本（不影响或替换当前版本）。|Previewing a historical version (does not affect or replace the current version).|履歴バージョンをプレビュー中です（現在のバージョンには影響しません）。'
   :'当前预览已锁定至所选版本。|Preview is pinned to the selected file version.|選択したファイルバージョンに固定してプレビュー中です。')):null
 let audioHeadingInfo:((entry:Entry)=>{idx:number;len:number;more:boolean}|null)|null=null
 const headingFor=(entry:Entry)=>{
  const aud=audioHeadingInfo?.(entry)
  if(aud){
   const pos=(aud.len>1||aud.more)&&aud.idx>=0?` (${aud.idx+1} / ${aud.len}${aud.more?'+':''})`:''
   return `${t('预览|Preview|プレビュー')} · ${entry.name}${pos}`
  }
  if(!publicPath&&entry.previewVersion&&typeof entry.previewVersionLabel==='string'&&entry.previewVersionLabel.trim()){
   return `${t('预览|Preview|プレビュー')} · ${entry.name} (${entry.previewVersionLabel.trim()})`
  }
  const idx=all.indexOf(entry)
  const pos=all.length>1&&idx>=0?` (${idx+1} / ${all.length})`:''
  return `${t('预览|Preview|プレビュー')} · ${entry.name}${pos}`
 }
 const headingText=headingFor(x)
 const announceFor=(entry:Entry,extra?:string)=>{
  const aud=audioHeadingInfo?.(entry)
  const l=lang()
  let baseTxt=''
  if(aud&&(aud.len>1||aud.more)&&aud.idx>=0){
   baseTxt=l==='en'?`Preview: ${entry.name}, item ${aud.idx+1} of ${aud.len}${aud.more?'+':''}`:l==='ja'?`プレビュー：${entry.name}、${aud.len}${aud.more?'+':''} 件中 ${aud.idx+1} 件目`:`预览：${entry.name}，第 ${aud.idx+1} 项，共 ${aud.len}${aud.more?'+':''} 项`
  }else{
   const idx=all.indexOf(entry)
   if(all.length>1&&idx>=0){
    baseTxt=l==='en'?`Preview: ${entry.name}, item ${idx+1} of ${all.length}`:l==='ja'?`プレビュー：${entry.name}、${all.length} 件中 ${idx+1} 件目`:`预览：${entry.name}，第 ${idx+1} 项，共 ${all.length} 项`
   }else{
    baseTxt=l==='en'?`Preview: ${entry.name}`:l==='ja'?`プレビュー：${entry.name}`:`预览：${entry.name}`
   }
  }
  return extra?`${baseTxt} · ${extra}`:baseTxt
 }
 const viewerLive=h('span','srOnly')
 viewerLive.setAttribute('aria-live','polite')
 viewerLive.setAttribute('aria-atomic','true')
 const liveNotice=h('div','envNotice row viewerNotice')
 liveNotice.setAttribute('role','status')
 liveNotice.hidden=true
 const body=h('div','stage'),tools=row()
 tools.setAttribute('role','toolbar')
 tools.setAttribute('aria-label',t('预览操作|Preview controls|プレビュー操作'))
 const d=modal('预览|Preview|プレビュー',publicNotice,versionNotice,liveNotice,viewerLive,body,tools)
 d.classList.add('viewer')
 const closeBtn=d.querySelector<HTMLButtonElement>(':scope > .row:first-child button')
 const h2=d.querySelector('h2')
 if(h2){h2.textContent=headingText;h2.title=x.name}
 d.addEventListener('click',e=>{
  if(e.target!==d&&e.target!==body)return
  if(window.getSelection()?.toString())return
  const openDialogs=document.querySelectorAll('dialog[open]')
  if(openDialogs[openDialogs.length-1]!==d)return
  d.close()
 })
 let stepping=false
 let minimizeClosePending=0
 let liveAccessLost=false
 let inPlaceAudioStep:((n:number,fromControl?:'prev'|'next'|'key')=>boolean)|null=null
 let activeMiniOpen=():boolean=>false
 let onDialogExitClose:(()=>void)|null=null
 let stopActivePreview:((reasonMsg:string)=>void)|null=null
 let onLiveMetaSync:((fresh:Entry)=>void)|null=null
 let onLiveTrackUnavailable:((reasonMsg:string,permanent:boolean)=>boolean)|null=null
 const closeDialogQuietly=(dlg:HTMLDialogElement|null)=>{
  if(!dlg)return
  dlg.dataset.customFocus='1'
  if(dlg.open)dlg.close()
 }
 const liveViewCtrl=new AbortController()
 let liveCheckCtrl:AbortController|null=null
 let liveCheckTimer=0
 let liveCheckSeq=0
 let liveDetached=false
 const clearLiveNotice=()=>{liveNotice.hidden=true;liveNotice.replaceChildren()}
 const detachLiveWatch=()=>{
  if(liveDetached)return
  liveDetached=true
  liveCheckSeq++
  if(liveCheckTimer){clearTimeout(liveCheckTimer);liveCheckTimer=0}
  liveCheckCtrl?.abort();liveCheckCtrl=null
  window.removeEventListener('fileschanged',onFilesChanged)
 }
 d.dataset.customFocus='1'
 const restoreExitFocus=()=>{
  if(stepping||activeMiniOpen()||d.dataset.skipExitFocus==='1'||(!publicPath&&location.hash!==openedHash)||(publicPath&&(location.hash||(location.pathname+location.search))!==openedRouteKey))return
  const openDlgs=document.querySelectorAll<HTMLDialogElement>('dialog[open]')
  const topDlg=openDlgs.length?openDlgs[openDlgs.length-1]:null
  // Native focus restoration precedes the queued close event. Respect a
  // newer interaction, but still move from the opener to the last file.
  const focused=document.activeElement
  if(publicPath&&focused&&focused!==document.body&&focused!==origOpener&&focused.isConnected&&!d.contains(focused))return
  if(navOpts?.onExit&&!topDlg){
   navOpts.onExit(cur)
  }
  const afterExit=document.activeElement
  if((!afterExit||afterExit===document.body||!afterExit.isConnected)&&origOpener?.isConnected&&!(origOpener as HTMLButtonElement).disabled&&(!topDlg||topDlg.contains(origOpener))){
   origOpener.focus({preventScroll:true})
  }
  const active=document.activeElement
  if(!active||active===document.body||!active.isConnected){
   if(topDlg){
    ;(topDlg.querySelector<HTMLElement>('button:not(:disabled)')||topDlg).focus({preventScroll:true})
   }else{
    focusVisibleFallback()
   }
  }
 }
 const pureInSiteAudio=!publicPath&&!isPinnedVersion&&kind==='audio'&&all.every(y=>category(y)==='audio')&&(all.length>1||Boolean(navOpts?.playlist?.hasMore()))
 const manageHistory=!publicPath&&!isPinnedVersion&&!pureInSiteAudio
 const managePublicHistory=Boolean(publicPath)
 const trackHistory=manageHistory||managePublicHistory
 let myHistoryToken=''
 let historyPushed=false
 let historyCommitted=false
 let deferredCommitFn:(()=>void)|null=null
 let openedHash=navOpts?.openedHash??location.hash
 let openedRouteKey=navOpts?.openedRouteKey??(location.hash||(location.pathname+location.search))
 let closedByPop=false
 const initHistState=managePublicHistory?cloneHistoryStateObject(history.state):null
 const initHistTok=typeof initHistState?.publicPreviewToken==='string'?initHistState.publicPreviewToken:''
 const initHistInst=typeof initHistState?.publicShareInstance==='string'?initHistState.publicShareInstance:''
 const initPendingSess=managePublicHistory&&initHistInst&&initHistTok?publicShareSessions.get(initHistInst):undefined
 const publicSessionId=managePublicHistory?(navOpts?.publicSessionId||(navOpts?.historyToken&&(initHistTok===navOpts.historyToken||Boolean(initPendingSess?.hasPendingRelease(initHistTok)))?initHistInst:'')):''
 let publicBaseEntryId=''
 const readPreviewHistoryToken=()=>{
  if(!history.state||typeof history.state!=='object')return ''
  const st=history.state as {drivePreviewToken?:string;publicPreviewToken?:string}
  return managePublicHistory?(st.publicPreviewToken||''):(st.drivePreviewToken||'')
 }
 let activePreviewHandle:PublicActivePreviewHandle|null=null
 const clearActivePreviewHandle=()=>{
  if(!activePreviewHandle)return
  const handle=activePreviewHandle
  activePreviewHandle=null
  const pubSess=publicSessionId?publicShareSessions.get(publicSessionId):undefined
  pubSess?.clearActivePreview(handle)
 }
 const onPreviewPopState=()=>{
  if(stepping||!d.open)return
  if(readPreviewHistoryToken()===myHistoryToken)return
  clearActivePreviewHandle()
  closedByPop=true
  d.close()
 }
 const clearDeferredPublicCommit=()=>{
  if(!deferredCommitFn)return
  const fn=deferredCommitFn
  deferredCommitFn=null
  const pubSess=publicSessionId?publicShareSessions.get(publicSessionId):undefined
  pubSess?.clearDeferredPreviewCommit(fn)
 }
 const resetPublicHistoryTracking=()=>{
  clearActivePreviewHandle()
  historyPushed=false
  historyCommitted=false
  publicBaseEntryId=''
 }
 const writePublicPreviewState=(mode:'push'|'replace')=>{
  const baseState=cloneHistoryStateObject(history.state)
  delete baseState.publicShareEntryId
  baseState.publicPreviewToken=myHistoryToken
  baseState.publicPreviewId=cur.id
  if(publicSessionId)baseState.publicShareInstance=publicSessionId
  if(publicBaseEntryId)baseState.publicPreviewBaseId=publicBaseEntryId
  if(mode==='push')history.pushState(baseState,'',location.href)
  else history.replaceState(baseState,'',location.href)
 }
 const syncPublicBrowseUnderPreview=(mode:'push'|'replace',snap:unknown):'pushed'|'deferred_replace'|'not_active'=>{
  if(!managePublicHistory||!d.open||stepping||closedByPop||!historyCommitted||!historyPushed)return 'not_active'
  if((location.hash||(location.pathname+location.search))!==openedRouteKey)return 'not_active'
  if(readPreviewHistoryToken()!==myHistoryToken)return 'not_active'
  if(mode==='replace'){
   try{
    const curState=cloneHistoryStateObject(history.state)
    curState.publicShareBrowse=snap
    history.replaceState(curState,'',location.href)
   }catch{}
   return 'deferred_replace'
  }
  const nextBaseId='pe-'+(++publicShareEntrySeq)
  const browseState=cloneHistoryStateObject(history.state)
  delete browseState.publicPreviewToken
  delete browseState.publicPreviewId
  delete browseState.publicPreviewBaseId
  if(publicSessionId)browseState.publicShareInstance=publicSessionId
  browseState.publicShareEntryId=nextBaseId
  browseState.publicShareBrowse=snap
  try{
   history.replaceState(browseState,'',location.href)
  }catch{
   return 'not_active'
  }
  publicBaseEntryId=nextBaseId
  try{
   writePublicPreviewState('push')
   historyPushed=true
   historyCommitted=true
   return 'pushed'
  }catch{
   window.removeEventListener('popstate',onPreviewPopState)
   resetPublicHistoryTracking()
   return 'pushed'
  }
 }
 const registerActivePreviewHandle=(pubSess:PublicShareHistorySession|undefined)=>{
  clearActivePreviewHandle()
  if(!pubSess||!historyCommitted||!historyPushed||!myHistoryToken)return
  const handle:PublicActivePreviewHandle={
   previewToken:myHistoryToken,
   getBaseEntryId:()=>publicBaseEntryId,
   isOpen:()=>d.open&&!stepping&&!closedByPop&&historyCommitted&&historyPushed,
   onBrowseSync:syncPublicBrowseUnderPreview
  }
  activePreviewHandle=handle
  pubSess.setActivePreview(handle)
 }
 const deferPublicPreviewCommit=(pubSess:PublicShareHistorySession,baseId:string)=>{
  publicBaseEntryId=baseId
  historyPushed=false
  historyCommitted=false
  const commit=()=>{
   if(deferredCommitFn!==commit)return
   deferredCommitFn=null
   if(!d.open||stepping||closedByPop)return
   if((location.hash||(location.pathname+location.search))!==openedRouteKey)return
   const curSess=publicSessionId?publicShareSessions.get(publicSessionId):undefined
   if(publicSessionId&&(!curSess||curSess.routeKey!==openedRouteKey))return
   const curState=cloneHistoryStateObject(history.state)
   const curInst=typeof curState.publicShareInstance==='string'?curState.publicShareInstance:''
   const curEntryId=typeof curState.publicShareEntryId==='string'?curState.publicShareEntryId:''
   const curPrevTok=typeof curState.publicPreviewToken==='string'?curState.publicPreviewToken:''
   if(publicSessionId&&curInst===publicSessionId&&curEntryId&&!curPrevTok){
    publicBaseEntryId=curEntryId
   }
   historyPushed=true
   try{
    writePublicPreviewState('push')
    historyCommitted=true
    registerActivePreviewHandle(curSess)
    window.addEventListener('popstate',onPreviewPopState)
   }catch{
    historyPushed=false
    historyCommitted=false
   }
  }
  deferredCommitFn=commit
  pubSess.setDeferredPreviewCommit(commit)
 }
 const acquirePublicPreviewHistory=(reuseToken?:string,reusePushed=false)=>{
  if(!managePublicHistory||!d.open)return
  window.removeEventListener('popstate',onPreviewPopState)
  clearDeferredPublicCommit()
  closedByPop=false
  resetPublicHistoryTracking()
  if((location.hash||(location.pathname+location.search))!==openedRouteKey)return
  const pubSess=publicSessionId?publicShareSessions.get(publicSessionId):undefined
  if(publicSessionId&&(!pubSess||pubSess.routeKey!==openedRouteKey))return
  const curState=cloneHistoryStateObject(history.state)
  const curInst=typeof curState.publicShareInstance==='string'?curState.publicShareInstance:''
  const curEntryId=typeof curState.publicShareEntryId==='string'?curState.publicShareEntryId:''
  const curPrevTok=typeof curState.publicPreviewToken==='string'?curState.publicPreviewToken:''
  const curPrevBaseId=typeof curState.publicPreviewBaseId==='string'?curState.publicPreviewBaseId:''
  if(reuseToken&&curPrevTok===reuseToken&&(!publicSessionId||curInst===publicSessionId)&&!(pubSess&&pubSess.hasPendingRelease(curPrevTok))){
   myHistoryToken=reuseToken
   publicBaseEntryId=curPrevBaseId
   historyPushed=reusePushed
   historyCommitted=true
   try{writePublicPreviewState('replace')}catch{}
   registerActivePreviewHandle(pubSess)
   window.addEventListener('popstate',onPreviewPopState)
   return
  }
  myHistoryToken='pp-'+(++previewHistorySeq)
  const waitingPriorRelease=Boolean(pubSess&&publicSessionId&&curInst===publicSessionId&&curPrevTok&&curPrevBaseId&&pubSess.hasPendingRelease(curPrevTok))
  if(waitingPriorRelease&&pubSess){
   deferPublicPreviewCommit(pubSess,curPrevBaseId)
   return
  }
  const reusePreviewEntry=Boolean(publicSessionId&&curInst===publicSessionId&&curPrevTok&&curPrevBaseId)
  if(reusePreviewEntry){
   publicBaseEntryId=curPrevBaseId
  }else if(publicSessionId&&curInst===publicSessionId&&curEntryId&&!curPrevTok){
   publicBaseEntryId=curEntryId
  }else{
   publicBaseEntryId='pe-'+(++publicShareEntrySeq)
   const baseEntryState=cloneHistoryStateObject(history.state)
   delete baseEntryState.publicPreviewToken
   delete baseEntryState.publicPreviewId
   delete baseEntryState.publicPreviewBaseId
   if(publicSessionId)baseEntryState.publicShareInstance=publicSessionId
   baseEntryState.publicShareEntryId=publicBaseEntryId
   try{history.replaceState(baseEntryState,'',location.href)}catch{}
  }
  if(pubSess){
   pubSess.onPreviewOpen()
  }
  historyPushed=true
  try{
   writePublicPreviewState(reusePreviewEntry?'replace':'push')
   historyCommitted=true
  }catch{
   historyPushed=false
   historyCommitted=false
  }
  if(historyCommitted){
   registerActivePreviewHandle(pubSess)
   window.addEventListener('popstate',onPreviewPopState)
  }
 }
 if(trackHistory){
  if(managePublicHistory){
   if(!navOpts?.historyToken){
    openedHash=location.hash
    openedRouteKey=location.hash||(location.pathname+location.search)
   }
   acquirePublicPreviewHistory(navOpts?.historyToken,Boolean(navOpts?.historyPushed))
  }else if(navOpts?.historyToken){
   myHistoryToken=navOpts.historyToken
   historyPushed=Boolean(navOpts.historyPushed)
   historyCommitted=true
   try{history.replaceState({drivePreviewToken:myHistoryToken,drivePreviewId:cur.id},'',buildPreviewUrl(cur.id))}catch{}
   window.addEventListener('popstate',onPreviewPopState)
  }else{
   myHistoryToken='dp-'+(++previewHistorySeq)
   openedHash=location.hash
   openedRouteKey=location.hash||(location.pathname+location.search)
   if(navOpts?.reuseExistingQuery){
    historyPushed=false
    historyCommitted=true
    try{history.replaceState({drivePreviewToken:myHistoryToken,drivePreviewId:cur.id},'',buildPreviewUrl(cur.id))}catch{}
    window.addEventListener('popstate',onPreviewPopState)
   }else{
    historyPushed=true
    historyCommitted=true
    try{history.pushState({drivePreviewToken:myHistoryToken,drivePreviewId:cur.id},'',buildPreviewUrl(cur.id))}catch{historyPushed=false}
    window.addEventListener('popstate',onPreviewPopState)
   }
  }
 }
 const releasePreviewHistory=()=>{
  if(!trackHistory)return
  if(managePublicHistory){
   if(!historyCommitted){
    resetPublicHistoryTracking()
    return
   }
   const curToken=readPreviewHistoryToken()
   const relToken=myHistoryToken
   const relBaseId=publicBaseEntryId
   const wasPushed=historyPushed
   resetPublicHistoryTracking()
   if(curToken!==relToken)return
   if((location.hash||(location.pathname+location.search))!==openedRouteKey)return
   if(wasPushed){
    const pubSess=publicSessionId?publicShareSessions.get(publicSessionId):undefined
    if(pubSess&&pubSess.routeKey===openedRouteKey&&relBaseId){
     pubSess.onPreviewReleaseStart(relToken,relBaseId)
    }
    try{
     history.back()
    }catch{
     if(pubSess&&pubSess.routeKey===openedRouteKey)pubSess.onPreviewReleaseAbort(relToken)
    }
   }else{
    const baseState=cloneHistoryStateObject(history.state)
    delete baseState.publicPreviewToken
    delete baseState.publicPreviewId
    delete baseState.publicPreviewBaseId
    if(publicSessionId&&relBaseId){
     baseState.publicShareInstance=publicSessionId
     baseState.publicShareEntryId=relBaseId
    }
    try{history.replaceState(baseState,'',location.href)}catch{}
   }
   return
  }
  if(readPreviewHistoryToken()!==myHistoryToken)return
  if(location.hash===openedHash){
   if(historyPushed){
    try{history.back()}catch{}
   }else{
    try{history.replaceState(null,'',buildPreviewUrl(null))}catch{}
   }
  }
 }
 const closeViewerForMinimize=()=>{
  if(!d.open)return
  resetTouch()
  minimizeClosePending++
  if(managePublicHistory){
   window.removeEventListener('popstate',onPreviewPopState)
   clearDeferredPublicCommit()
   if(!closedByPop)releasePreviewHistory()
   else resetPublicHistoryTracking()
  }
  d.close()
 }
 const disposeViewer=()=>{
  if(managePublicHistory&&liveViewCtrl.signal.aborted)return
  detachLiveWatch()
  liveViewCtrl.abort()
  onDialogExitClose?.()
 }
 if(managePublicHistory){
  // close fires in a later task. Retire the old player before another
  // ticket response or playback event can run, except during mini playback.
  const watchClose=new MutationObserver(()=>{
   if(!d.open&&!activeMiniOpen())disposeViewer()
  })
  watchClose.observe(d,{attributes:true,attributeFilter:['open']})
  liveViewCtrl.signal.addEventListener('abort',()=>watchClose.disconnect(),{once:true})
  d.addEventListener('close',ev=>{
   // A fast expand can reopen this same dialog before its minimize event.
   if(minimizeClosePending>0&&d.open){
    minimizeClosePending--
    ev.stopImmediatePropagation()
   }
  },true)
 }
 d.addEventListener('close',()=>{
  if(minimizeClosePending>0){
   minimizeClosePending--
   if(d.open)return
   if(!managePublicHistory){
    if(trackHistory)window.removeEventListener('popstate',onPreviewPopState)
    if(!closedByPop)releasePreviewHistory()
   }
   return
  }
  if(d.open)return
  if(trackHistory)window.removeEventListener('popstate',onPreviewPopState)
  clearDeferredPublicCommit()
  clearActivePreviewHandle()
  if(!stepping&&!closedByPop&&!activeMiniOpen()){
   releasePreviewHistory()
  }else if(managePublicHistory&&!stepping){
   resetPublicHistoryTracking()
  }
  if(!activeMiniOpen())disposeViewer()
  restoreExitFocus()
 })
 const boundedStep=!pureInSiteAudio&&all.length>1
 const syncFileBounds=()=>{
  if(!boundedStep||!prevBtn||!nextBtn)return
  const idx=Math.max(0,all.indexOf(cur))
  prevBtn.disabled=idx===0
  nextBtn.disabled=idx===all.length-1
  for(const button of [prevBtn,nextBtn]){
   if(button.disabled)button.setAttribute('aria-disabled','true')
   else button.removeAttribute('aria-disabled')
  }
 }
 const step=(n:number,fromControl?:'prev'|'next'|'key')=>{
  if(liveAccessLost||(managePublicHistory&&!d.open))return
  if(inPlaceAudioStep&&inPlaceAudioStep(n,fromControl))return
  const idx=Math.max(0,all.indexOf(cur))
  let targetIdx=idx+n
  if(boundedStep){
   if(targetIdx<0||targetIdx>=all.length)return
  }else{
   targetIdx=(targetIdx+all.length)%all.length
  }
  stepping=true
  d.dataset.customFocus='1'
  d.close()
  if(managePublicHistory)disposeViewer()
  preview(all[targetIdx],all,publicPath,previewOnly,onAuthLost,offInfo,{
   onExit:navOpts?.onExit,
   initialFocus:fromControl,
   playlist:navOpts?.playlist,
   opener:origOpener,
   openedHash,
   openedRouteKey,
   ...(publicSessionId?{publicSessionId}:{}),
   ...(trackHistory&&(!managePublicHistory||historyCommitted)?{historyToken:myHistoryToken,historyPushed}:{})
  })
 }
 let prevBtn:HTMLButtonElement|null=null,nextBtn:HTMLButtonElement|null=null
 if(all.length>1||pureInSiteAudio){
  prevBtn=btn('‹',()=>step(-1,'prev'),'outline',pureInSiteAudio?'上一首|Previous track|前の曲':'上一个文件|Previous file|前のファイル')
  nextBtn=btn('›',()=>step(1,'next'),'outline',pureInSiteAudio?'下一首|Next track|次の曲':'下一个文件|Next file|次のファイル')
  syncFileBounds()
  tools.append(prevBtn,nextBtn)
 }
 if(navOpts?.initialFocus==='prev'){
  if(prevBtn&&!prevBtn.disabled)prevBtn.focus({preventScroll:true})
  else if(nextBtn&&!nextBtn.disabled)nextBtn.focus({preventScroll:true})
  else closeBtn?.focus({preventScroll:true})
 }else if(navOpts?.initialFocus==='next'){
  if(nextBtn&&!nextBtn.disabled)nextBtn.focus({preventScroll:true})
  else if(prevBtn&&!prevBtn.disabled)prevBtn.focus({preventScroll:true})
  else closeBtn?.focus({preventScroll:true})
 }
 const endpointCue=navOpts?.initialFocus&&boundedStep
  ?(prevBtn?.disabled?t('已到第一项|First item|先頭の項目'):nextBtn?.disabled?t('已到最后一项|Last item|最後の項目'):'')
  :''
 queueMicrotask(()=>{if(d.open)viewerLive.textContent=announceFor(cur,endpointCue)})
 // Keep native scrolling, selection and system zoom outside the preview gestures.
 let picture:{node:HTMLImageElement;scale:()=>number;resize:(value:number)=>void;toggle:()=>void}|undefined
 let lastTap:{time:number;x:number;y:number}|undefined
 let swipe:{id:number;x:number;y:number;entry:Entry;horizontalOnly:boolean;axis?:'x'|'y';tap?:{time:number;second:boolean}}|undefined
 let pinch:{distance:number;scale:number;moved?:boolean}|undefined
 const resetTouch=()=>{swipe=undefined;pinch=undefined;lastTap=undefined}
 const touchOptions={signal:liveViewCtrl.signal,passive:false}
 const viewerReady=()=>{
  if(!d.open||stepping||liveAccessLost||(window.visualViewport?.scale??1)!==1)return false
  const dialogs=document.querySelectorAll('dialog[open]')
  return dialogs[dialogs.length-1]===d
 }
 const touchReady=()=>viewerReady()&&window.getSelection()?.isCollapsed!==false
 const touchDistance=(points:TouchList)=>Math.hypot(points[0].clientX-points[1].clientX,points[0].clientY-points[1].clientY)
 d.addEventListener('touchstart',ev=>{
  const points=ev.touches
  const previous=lastTap
  resetTouch()
  if(ev.defaultPrevented||!touchReady())return
  if(points.length===2&&picture&&body.contains(picture.node)&&ev.cancelable){
   // Both fingers must start on this picture or its canvas, at least one on the image.
   const targets=[points[0].target,points[1].target]
   const image=picture.node
   if(!targets.includes(image)||!targets.every(el=>el===image||el===body))return
   const distance=touchDistance(points)
   if(distance>0){
    ev.preventDefault()
    pinch={distance,scale:picture.scale()}
   }
   return
  }
  if(points.length!==1||!(ev.target instanceof Element))return
  const target=ev.target
  const reading=target.closest('.reading')
  if(target!==d&&target!==h2&&target!==d.firstElementChild&&target!==body&&target!==picture?.node
    &&!target.closest('.audioStage')&&!reading)return
  if(target.closest('a,button,input,textarea,select,label,[contenteditable],[role="button"],.codeScroll,.tableScroll,pre'))return
  const {identifier:id,clientX:x,clientY:y}=points[0]
  swipe={id,x,y,entry:cur,horizontalOnly:!!reading||(body.contains(target)&&body.scrollHeight>body.clientHeight)}
  if(target===picture?.node){
   const second=!!previous&&ev.timeStamp-previous.time<=300&&Math.hypot(x-previous.x,y-previous.y)<=24
   swipe.tap={time:ev.timeStamp,second}
  }
 },touchOptions)
 d.addEventListener('touchmove',ev=>{
  if(!swipe&&!pinch)return
  if(!ev.cancelable||ev.defaultPrevented||!touchReady())return resetTouch()
  const points=ev.touches
  if(pinch&&picture&&points.length===2&&body.contains(picture.node)){
   ev.preventDefault()
   pinch.moved=true
   picture.resize(pinch.scale*touchDistance(points)/pinch.distance)
   return
  }
  if(!swipe||points.length!==1||points[0].identifier!==swipe.id||swipe.entry!==cur)return resetTouch()
  const dx=Math.abs(points[0].clientX-swipe.x),dy=points[0].clientY-swipe.y
  if(swipe.tap&&Math.hypot(dx,dy)>=8)swipe.tap=undefined
  if(Math.max(dx,Math.abs(dy))<8)return
  if(picture&&picture.scale()>1)return resetTouch()
  const axis=dx>1.5*Math.abs(dy)?'x':dy>1.5*dx?'y':null
  if(!axis||(swipe.axis&&axis!==swipe.axis)||(axis==='y'&&swipe.horizontalOnly)
    ||(axis==='x'&&body.scrollWidth>body.clientWidth))return resetTouch()
  swipe.axis=axis
  ev.preventDefault()
 },touchOptions)
 d.addEventListener('touchend',ev=>{
  // Never promote the remaining finger of a pinch to a new swipe.
  const gesture=swipe,finishedPinch=pinch
  resetTouch()
  if(ev.defaultPrevented||!touchReady())return
  if(finishedPinch?.moved&&picture&&body.contains(picture.node)){
   const scale=picture.scale()
   if(scale>=.97&&scale<=1.03)picture.resize(1)
   return
  }
  if(!gesture||ev.touches.length||ev.changedTouches.length!==1||gesture.entry!==cur)return
  const end=ev.changedTouches[0]
  if(end.identifier!==gesture.id)return
  const dx=end.clientX-gesture.x,dy=end.clientY-gesture.y
  if(gesture.tap&&picture&&ev.target===picture.node&&ev.timeStamp-gesture.tap.time<=250&&Math.hypot(dx,dy)<8){
   if(gesture.tap.second){
    if(ev.cancelable)ev.preventDefault()
    picture.toggle()
   }else lastTap={time:ev.timeStamp,x:end.clientX,y:end.clientY}
   return
  }
  if(!gesture.axis||(picture&&picture.scale()>1))return
  if(ev.cancelable)ev.preventDefault()
  if(gesture.axis==='y'&&dy>120&&dy>1.5*Math.abs(dx))return d.close()
  if(gesture.axis==='x'&&Math.abs(dx)>=48&&Math.abs(dx)>1.5*Math.abs(dy)){
   const control=dx<0?nextBtn:prevBtn
   if(control&&!control.hidden&&!control.disabled)step(dx<0?1:-1,dx<0?'next':'prev')
  }
 },touchOptions)
 d.addEventListener('touchcancel',resetTouch,touchOptions)
 d.addEventListener('contextmenu',resetTouch,touchOptions)
 d.addEventListener('close',resetTouch,{capture:true,signal:liveViewCtrl.signal})
 liveViewCtrl.signal.addEventListener('abort',resetTouch,{once:true})
 const viewerIme=trackIme(d,liveViewCtrl.signal)
 d.onkeydown=e=>{
  if(liveAccessLost||e.repeat||viewerIme.guard(e)||e.isComposing||e.keyCode===229||e.ctrlKey||e.metaKey||e.altKey)return
  const openDialogs=document.querySelectorAll('dialog[open]')
  if(openDialogs[openDialogs.length-1]!==d)return
  const el=e.target instanceof Element?e.target:null
  if(el?.closest('input,textarea,select,[contenteditable]:not([contenteditable="false"])'))return
  if(all.length<=1&&!pureInSiteAudio)return
  if(d.dataset.mediaActive==='1'){
   if((e.shiftKey&&e.key==='ArrowRight')||(!e.shiftKey&&e.key==='PageDown')){e.preventDefault();step(1,'key')}
   else if((e.shiftKey&&e.key==='ArrowLeft')||(!e.shiftKey&&e.key==='PageUp')){e.preventDefault();step(-1,'key')}
   return
  }
  if(el?.closest('audio,video'))return
  const hScroll=el?.closest('.codeScroll,.tableScroll')
  if(hScroll&&hScroll.scrollWidth>hScroll.clientWidth&&(e.key==='ArrowLeft'||e.key==='ArrowRight'))return
  if(e.key==='ArrowRight')step(1,'key')
  else if(e.key==='ArrowLeft')step(-1,'key')
 }
 const canShareEntry=(entry:Entry)=>!publicPath&&(!entry.permission||entry.permission==='owner')&&!entry.shareRootId
 let downloadBtn:HTMLButtonElement|null=null
 if(!previewOnly){
  const downloadLabel=publicPath&&isZip?'下载完整 ZIP|Download entire ZIP|ZIP 全体をダウンロード':downloadText
  downloadBtn=btn(downloadLabel,()=>download(trackSrc(cur,'download'),cur.name),'outline')
  tools.append(downloadBtn)
 }
 let shareBtn:HTMLButtonElement|null=null
 if(!publicPath){
  shareBtn=btn('分享|Share|共有',()=>share(cur),'outline')
  shareBtn.hidden=!canShareEntry(cur)
  tools.append(shareBtn)
 }
 const reloadLatestVersion=(fresh:Entry)=>{
  const updated:Entry={...cur,...fresh}
  const idx=all.indexOf(cur)
  if(idx>=0)all[idx]=updated
  stepping=true
  detachLiveWatch()
  liveViewCtrl.abort()
  d.dataset.customFocus='1'
  d.close()
  preview(updated,all,publicPath,previewOnly,onAuthLost,offInfo,{
   onExit:navOpts?.onExit,
   playlist:navOpts?.playlist,
   opener:origOpener,
   openedHash,
   openedRouteKey,
   ...(publicSessionId?{publicSessionId}:{}),
   ...(trackHistory&&(!managePublicHistory||historyCommitted)?{historyToken:myHistoryToken,historyPushed}:{})
  })
 }
 const showRevokedPreview=(reasonMsg:string)=>{
  if(onLiveTrackUnavailable&&onLiveTrackUnavailable(reasonMsg,true))return
  if(liveAccessLost)return
  liveAccessLost=true
  detachLiveWatch()
  clearLiveNotice()
  liveViewCtrl.abort()
  if(downloadBtn){downloadBtn.hidden=true;downloadBtn.disabled=true}
  if(shareBtn){shareBtn.hidden=true;shareBtn.disabled=true}
  if(prevBtn){prevBtn.hidden=true;prevBtn.disabled=true}
  if(nextBtn){nextBtn.hidden=true;nextBtn.disabled=true}
  if(stopActivePreview){
   stopActivePreview(reasonMsg)
   return
  }
  if(!d.open)return
  const errP=h('p','wrap',reasonMsg)
  errP.setAttribute('role','alert')
  body.replaceChildren(h('div','stack mediaStatus',h('strong','wrap',cur.name),errP))
  const openDialogs=document.querySelectorAll('dialog[open]')
  const active=document.activeElement
  if(openDialogs[openDialogs.length-1]===d&&(!active||active===document.body||!active.isConnected||active===d||body.contains(active))){
   d.querySelector<HTMLElement>('button:not(:disabled)')?.focus({preventScroll:true})
  }
 }
 const verifyCurrentAccess=async()=>{
  if(publicPath||liveDetached||liveAccessLost||(!d.open&&!activeMiniOpen()))return
  const target=cur
  const targetId=target.id
  const seq=++liveCheckSeq
  liveCheckCtrl?.abort()
  const ctrl=new AbortController()
  liveCheckCtrl=ctrl
  try{
   const fresh=await api<Entry>(filePath(targetId),'GET',undefined,ctrl.signal)
   if(liveDetached||liveAccessLost||ctrl.signal.aborted||seq!==liveCheckSeq||cur.id!==targetId)return
   cur.permission=fresh.permission
   cur.shareRootId=fresh.shareRootId
   if(fresh.name&&fresh.name!==cur.name){
    cur.name=fresh.name
    if(h2){h2.textContent=headingFor(cur);h2.title=cur.name}
   }
   cur.unavailable=fresh.unavailable===true
   if(shareBtn)shareBtn.hidden=!canShareEntry(cur)
   if(!isPinnedVersion&&fresh.unavailable===true){
    const unavailMsg=t('该文件当前存储暂时不可用，已停止播放；可稍后重试或切换其他曲目。|This file’s storage is temporarily unavailable; playback stopped. Retry later or switch to another track.|このファイルの保存先が一時的に利用できないため再生を停止しました。後で再試行するか別の曲へ切り替えてください。')
    if(onLiveTrackUnavailable&&onLiveTrackUnavailable(unavailMsg,false))return
   }
   onLiveMetaSync?.(fresh)
   const pinned=Boolean(!publicPath&&cur.previewVersion)
   if(pinned&&cur.previewVersion){
    try{
     const vres=await api<{items?:Data[]}>(filePath(targetId)+'/versions','GET',undefined,ctrl.signal)
     if(liveDetached||liveAccessLost||ctrl.signal.aborted||seq!==liveCheckSeq||cur.id!==targetId)return
     const vitems=Array.isArray(vres?.items)?vres.items:[]
     const matchedVer=vitems.find(v=>String(v?.id||v?.versionId||'')===String(cur.previewVersion))
     if(!matchedVer){
      const msg=t('所选文件版本已被删除或不可用，已停止预览。|The selected file version was deleted or is no longer available. Preview stopped.|選択したファイルバージョンは削除されたか利用できなくなったため、プレビューを停止しました。')
      showRevokedPreview(msg)
      return
     }
     if(matchedVer.unavailable===true){
      const unavailMsg=t('所选文件版本当前存储暂时不可用，已停止播放；可稍后重试或关闭预览。|The selected file version’s storage is temporarily unavailable; playback stopped. Retry later or close preview.|選択したファイルバージョンの保存先が一時的に利用できないため停止しました。後で再試行するかプレビューを閉じてください。')
      if(onLiveTrackUnavailable&&onLiveTrackUnavailable(unavailMsg,false))return
      if(downloadBtn)downloadBtn.disabled=true
      liveNotice.replaceChildren(h('span','wrap',unavailMsg))
      liveNotice.hidden=false
     }else{
      if(downloadBtn&&!liveAccessLost)downloadBtn.disabled=false
      clearLiveNotice()
     }
    }catch(ve){
     if(liveDetached||liveAccessLost||ctrl.signal.aborted||seq!==liveCheckSeq||cur.id!==targetId)return
     if(ve instanceof ApiError&&(ve.status===403||ve.status===404||ve.status===410)){
      const msg=t('所选文件版本已移除、原文件已移入回收站或共享访问权限已取消，已停止预览。|The selected version was removed, the file was moved to Trash, or share access was revoked. Preview stopped.|選択したバージョンが削除されたか、ファイルがゴミ箱へ移動または共有アクセス権が取り消されたためプレビューを停止しました。')
      showRevokedPreview(msg)
      return
     }
    }
   }else if(!pinned&&fresh.versionId&&cur.versionId&&fresh.versionId!==cur.versionId){
    const msg=t('检测到该文件已更新为新版本；当前预览仍显示打开时的版本。|A newer version of this file is available; preview still shows the version opened earlier.|このファイルの新しいバージョンが保存されました（現在は開いた時点のバージョンを表示中です）。')
    liveNotice.replaceChildren(
     h('span','wrap',msg),
     btn('加载最新版本|Load latest version|最新版を読み込む',()=>reloadLatestVersion(fresh),'outline')
    )
    liveNotice.hidden=false
   }
  }catch(e){
   if(liveDetached||liveAccessLost||ctrl.signal.aborted||seq!==liveCheckSeq||cur.id!==targetId)return
   if(e instanceof ApiError&&(e.status===403||e.status===404||e.status===410)){
    const msg=t(isPinnedVersion
     ?'所选文件版本已移除、原文件已移入回收站或共享访问权限已取消，已停止预览。|The selected version was removed, the file was moved to Trash, or share access was revoked. Preview stopped.|選択したバージョンが削除されたか、ファイルがゴミ箱へ移動または共有アクセス権が取り消されたためプレビューを停止しました。'
     :'原文件已不存在、已移入回收站或共享访问权限已取消，已停止预览。|This file no longer exists, was moved to Trash, or share access was revoked. Preview stopped.|ファイルが存在しないか、ゴミ箱へ移動または共有アクセス権が取り消されたためプレビューを停止しました。')
    showRevokedPreview(msg)
   }
  }finally{
   if(liveCheckCtrl===ctrl)liveCheckCtrl=null
  }
 }
 function onFilesChanged(ev:Event){
  if(publicPath||liveDetached||liveAccessLost||(!d.open&&!activeMiniOpen()))return
  const detail=(ev as CustomEvent<{uid?:string;reason?:string;resync?:boolean}>).detail
  if(detail?.uid&&detail.uid!==state.user?.id)return
  if(liveCheckTimer){clearTimeout(liveCheckTimer);liveCheckTimer=0}
  const urgent=detail?.reason==='revoke'||detail?.resync===true
  if(urgent){
   void verifyCurrentAccess()
   return
  }
  liveCheckTimer=window.setTimeout(()=>{
   liveCheckTimer=0
   void verifyCurrentAccess()
  },400)
 }
 if(!publicPath){
  window.addEventListener('fileschanged',onFilesChanged)
 }
 const error=(extra?:string)=>{
  const meta=x.kind==='file'&&Number.isFinite(Number(x.size))?size(x.size):''
  const errP=h('p','wrap',t(extra||unavailable))
  errP.role='alert'
  body.replaceChildren(h('div','stack mediaStatus',
   h('strong','wrap',x.name),
   meta?h('small','muted',meta):null,
   errP,
   !previewOnly?h('div','row mediaActions',btn(downloadText,()=>download(src('download'),x.name),'primary')):null
  ))
 }
 if(!isTS&&kind==='image'){
  const image=img(src('preview'));image.alt=x.name
  image.onerror=()=>{
   if(d.open&&!liveAccessLost)error(publicPath&&previewOnly
    ?'图片未能加载，可能是网络异常或浏览器不支持此格式。此分享仅供预览，无法下载。请关闭预览后重新打开图片，或联系分享者。|The image couldn’t load. There may be a network problem, or your browser may not support this format. This share is preview-only, so downloads are disabled. Close the preview and reopen the image, or contact the person who shared it.|画像を読み込めませんでした。通信に問題があるか、ブラウザがこの形式に対応していない可能性があります。この共有はプレビュー専用のため、ダウンロードできません。プレビューを閉じて画像を開き直すか、共有元にお問い合わせください。'
    :'当前浏览器暂无法直接显示此图片格式，可下载查看。|This browser cannot display this image format directly. Download to view.|このブラウザではこの画像形式を直接表示できません。ダウンロードしてご確認ください。')
  }
  const clearImage=()=>{image.onerror=null;image.removeAttribute('src')}
  d.addEventListener('close',clearImage,{once:true})
  liveViewCtrl.signal.addEventListener('abort',clearImage,{once:true})
  body.append(image)
  let zoom=1,angle=0
  function update(rotate=false){
   // Keep the image point at the centre of the viewport when zooming or rotating.
   const frame=body.getBoundingClientRect(),before=image.getBoundingClientRect()
   const x=before.width?(frame.left+body.clientWidth/2-before.left)/before.width:.5
   const y=before.height?(frame.top+body.clientHeight/2-before.top)/before.height:.5
   if(rotate)angle+=90
   image.style.transform='scale('+zoom+') rotate('+angle+'deg)'
   // Move any negative overflow into the native scroll range after every transform.
   const full=image.getBoundingClientRect()
   const left=Math.max(0,frame.left-full.left-body.scrollLeft)
   const top=Math.max(0,frame.top-full.top-body.scrollTop)
   if(left||top)image.style.transform='translate('+left+'px,'+top+'px) '+image.style.transform
   body.scrollLeft=(rotate?1-y:x)*full.width-body.clientWidth/2
   body.scrollTop=(rotate?x:y)*full.height-body.clientHeight/2
  }
  const resize=(value:number)=>{zoom=Math.max(.25,value);update()}
  // The fitted CSS box can be much smaller than the source. Its bounds
  // already include the current scale and quarter-turn rotation.
  const toggle=()=>{
   if(!viewerReady()||!body.contains(image)||!image.complete||!image.naturalWidth||!image.naturalHeight)return
   const sideways=angle%180!==0
   const width=sideways?image.naturalHeight:image.naturalWidth
   const height=sideways?image.naturalWidth:image.naturalHeight
   const box=image.getBoundingClientRect()
   if(!box.width||!box.height)return
   const ratio=Math.max(width/box.width,height/box.height)
   if(Math.abs(ratio-1)<.0001){
    resize(1)
    const fit=image.getBoundingClientRect()
    if(fit.width&&fit.height)resize(Math.min(1,body.clientWidth/fit.width,body.clientHeight/fit.height))
   }else{
    resize(zoom*ratio)
    // New scrollbars may have changed the max-width constraint.
    const actual=image.getBoundingClientRect()
    if(!actual.width||!actual.height)return
    resize(zoom*Math.max(width/actual.width,height/actual.height))
   }
  }
  picture={node:image,scale:()=>zoom,resize,toggle}
  image.style.userSelect='none'
  image.style.setProperty('-webkit-user-select','none')
  image.style.touchAction='manipulation'
  let touchInput=false
  image.addEventListener('touchstart',()=>{touchInput=true},{passive:true,signal:liveViewCtrl.signal})
  image.addEventListener('pointerdown',ev=>{
   touchInput=ev.pointerType==='touch'
   if(!touchInput)resetTouch()
  },touchOptions)
  image.addEventListener('dblclick',ev=>{
   if(ev.target!==image||ev.button!==0||touchInput||ev.defaultPrevented)return
   ev.preventDefault()
   toggle()
  },touchOptions)
  tools.append(
   btn('−',()=>resize(zoom-.25),'outline','缩小|Zoom out|縮小'),
   btn('+',()=>resize(zoom+.25),'outline','放大|Zoom in|拡大'),
   btn('↻',()=>update(true),'outline','顺时针旋转 90°|Rotate 90° clockwise|時計回りに90度回転'),
   btn('1:1',()=>{zoom=1;angle=0;update()},'outline','恢复原始比例|Reset zoom and rotation|元のサイズに戻す')
  )
 }else if(isTS||kind==='video'||kind==='audio'||kind==='pdf'||kind==='office'||kind==='text'||isZip){
  if(!isTS&&(kind==='video'||kind==='audio'))stopMiniPlayers()
  let readersLoadSeq=0
  let readersMounted=false
  const loadReaders=(fromRetry=false)=>{
   if(readersMounted||!d.open||liveAccessLost||liveViewCtrl.signal.aborted)return
   const myLoadSeq=++readersLoadSeq
   body.replaceChildren(h('div','loading',t('加载中…|Loading…|読み込み中…')))
   void lazyChunk(()=>import('./readers')).then(({archiveView,documentView,mediaControls,param,textView})=>{
    if(readersMounted||myLoadSeq!==readersLoadSeq||!d.open||liveAccessLost||liveViewCtrl.signal.aborted)return
    readersMounted=true
    body.replaceChildren()
   const hasInSiteCopyPerm=(entry:Entry)=>!publicPath&&!previewOnly&&(entry.permission==='owner'||entry.permission==='write'||entry.permission==='read')
   const allowCopyAll=hasInSiteCopyPerm(cur)
   const copyVer=String(cur.previewVersion||cur.versionId||'')
   const copyPathFor=(basePath:string)=>allowCopyAll&&copyVer?param(basePath,'versionId',copyVer):undefined
   const isCopyAuth=()=>!liveAccessLost&&hasInSiteCopyPerm(cur)
   if(isTS){
    const modeTools=row()
    let tsMode:'text'|'video'='text'
    let cleanup:(()=>void)|null=null
    const switchBtn=btn('',()=>{if(tsMode==='text')openVideo();else openText(true)},'outline')
    tools.append(switchBtn,modeTools)
    const openText=(explicit:boolean)=>{
     cleanup?.();cleanup=null
     tsMode='text'
     switchBtn.textContent=t('切换为视频流 (MPEG-TS)|Switch to MPEG-TS video|動画ストリーム (MPEG-TS) に切替')
     modeTools.replaceChildren()
     const ctrl=new AbortController()
     cleanup=()=>ctrl.abort()
     const textPath=explicit?param(src('preview'),'mode','text'):src('preview')
     textView(body,modeTools,textPath,x.name,{
      signal:ctrl.signal,
      previewOnly,
      isPublic:!!publicPath,
      onAuthLost,
      allowCopyAll,
      copyFullPath:copyPathFor(textPath),
      isCopyAuthorized:isCopyAuth,
      notice:'当前按纯文本（TypeScript）预览，不执行文件内容；若是 MPEG-TS 传输流，可切换为视频流播放。|Previewing as plain text (TypeScript); file content is never executed. Switch to video stream if this is an MPEG-TS transport stream.|プレーンテキスト（TypeScript）として表示中（実行しません）。MPEG-TS動画の場合は動画ストリームへ切替できます。',
      onNonText:explicit?undefined:()=>openVideo()
     })
    }
    const openVideo=()=>{
     cleanup?.();cleanup=null
     stopMiniPlayers()
     tsMode='video'
     switchBtn.textContent=t('切换为纯文本 (TypeScript)|Switch to TypeScript text|テキスト (TypeScript) に切替')
     modeTools.replaceChildren();body.replaceChildren()
     const player=h('video');player.controls=true;player.autoplay=true;player.playsInline=true;player.setAttribute('aria-label',x.name);body.append(player)
     player.playbackRate=Number(pref('speed','1'))
     const speed=select('speed',{'0.5':'0.5×','1':'1×','1.5':'1.5×','2':'2×'},String(player.playbackRate))
     speed.setAttribute('aria-label',t('播放倍速|Playback speed|再生速度'))
     speed.onchange=()=>{if(!player.isConnected)return;player.playbackRate=Number(speed.value);void prefs({speed:speed.value}).catch(fail)}
     const disposeMedia=mediaControls('video',player,body,modeTools,src,!!publicPath,onAuthLost,{
      ...mediaOpts,
      onSpeedChange:r=>{speed.value=String(r);void prefs({speed:String(r)}).catch(fail)}
     })
     modeTools.append(speed)
     cleanup=()=>{disposeMedia();player.pause()}
    }
    d.addEventListener('close',()=>{cleanup?.();cleanup=null},{once:true})
    liveViewCtrl.signal.addEventListener('abort',()=>{cleanup?.();cleanup=null;switchBtn.hidden=true;switchBtn.disabled=true;modeTools.replaceChildren()},{once:true})
    openText(false)
   }else if(kind==='video'||kind==='audio'){
    stopMiniPlayers()
    const player=h(kind);player.controls=true;player.autoplay=true;player.setAttribute('aria-label',x.name)
    if(player instanceof HTMLVideoElement)player.playsInline=true
    body.append(player)
    const initRate=Number(pref('speed','1'))||1
    player.defaultPlaybackRate=initRate
    player.playbackRate=initRate
    const speed=select('speed',{'0.5':'0.5×','1':'1×','1.5':'1.5×','2':'2×'},String(player.playbackRate))
    speed.setAttribute('aria-label',t('播放倍速|Playback speed|再生速度'))
    let mediaCleaned=false
    if(kind==='audio'&&!publicPath){
     const baseSongs=all.filter(y=>category(y)==='audio')
     const songs=baseSongs.includes(x)?[...baseSongs]:[x,...baseSongs]
     const playlist=isPinnedVersion?undefined:navOpts?.playlist
     const playlistCtrl=new AbortController()
     let playlistExhausted=!playlist||!playlist.hasMore()
     let loadingMoreTracks=false
     let moreTracksPromise:Promise<{added:number;hasMore:boolean;failed:boolean}>|null=null
     let playlistErr=''
     let stepGen=0
     const unavailableTracks=new Map<string,{reason:string;permanent:boolean}>()
     const latestTrackVersions=new Map<string,string>()
     const trackTempUnavailMsg='该文件当前存储暂时不可用，无法播放；可稍后重试或切换其他曲目。|This track’s storage is temporarily unavailable. Retry later or switch to another track.|この曲の保存先が一時的に利用できません。後で再試行するか別の曲へ切り替えてください。'
     const trackGoneMsg='原文件已不存在、已移入回收站或共享访问权限已取消，无法继续播放。|This track no longer exists, was moved to Trash, or share access was revoked.|この曲は存在しないか、ゴミ箱へ移動または共有アクセス権が取り消されました。'
     const trackMissingInDirMsg='该曲目已不在当前目录中（可能已移动或删除）。|This track is no longer in this folder (it may have been moved or deleted).|この曲は現在のフォルダに見つかりません（移動または削除された可能性があります）。'
     const hasMoreTracks=():boolean=>Boolean(playlist&&!playlistExhausted&&playlist.hasMore())
     const canNavigateTracks=():boolean=>songs.length>1||hasMoreTracks()
     if(pureInSiteAudio){
      audioHeadingInfo=(entry:Entry)=>({idx:songs.indexOf(entry),len:songs.length,more:hasMoreTracks()})
     }
     const mediaTools=h('div','row mediaToolGroup')
     tools.append(mediaTools,speed)
     const ownerUid=state.user?.id||''
     let playOrder:AudioPlayOrder='sequential'
     let shuffleOrder:number[]=[]
     let isMinimized=false
     interface AudioTrackMeta{title:string;artist:string;album:string;coverUrl:string}
     const trackMetaCache=new Map<string,AudioTrackMeta>()
     let metaCtrl:AbortController|null=null
     let metaSeq=0
     const trackMetaKey=(entry:Entry)=>`${entry.id}:${entry.previewVersion||entry.versionId||''}`
     const currentTrackMeta=():AudioTrackMeta|undefined=>trackMetaCache.get(trackMetaKey(cur))
     const abortTrackMeta=()=>{metaSeq++;metaCtrl?.abort();metaCtrl=null}
     const audioCoverGlyph=h('span','audioCoverGlyph','♫')
     audioCoverGlyph.setAttribute('aria-hidden','true')
     const audioCoverImg=h('img','audioCoverImg')
     audioCoverImg.alt=''
     audioCoverImg.hidden=true
     const audioCoverBox=h('div','audioCover',audioCoverGlyph,audioCoverImg)
     const audioTitleEl=h('h3','audioTrackTitle wrap')
     const audioSubEl=h('p','audioTrackSub wrap')
     audioSubEl.hidden=true
     const audioFileEl=h('small','audioFileName wrap')
     audioFileEl.hidden=true
     const audioCard=h('div','audioStage',audioCoverBox,h('div','stack audioMeta',audioTitleEl,audioSubEl,audioFileEl))
     let miniBar:HTMLElement|null=null,miniTitleEl:HTMLElement|null=null,miniSubEl:HTMLElement|null=null,miniStateEl:HTMLElement|null=null,miniLiveEl:HTMLElement|null=null
     let miniCoverImg:HTMLImageElement|null=null,miniCoverGlyph:HTMLElement|null=null
     let miniPrevBtn:HTMLButtonElement|null=null,miniNextBtn:HTMLButtonElement|null=null,miniQueueBtn:HTMLButtonElement|null=null,miniExpandBtn:HTMLButtonElement|null=null
     let minBtn:HTMLButtonElement|null=null,queueBtn:HTMLButtonElement|null=null
     let miniAnnounceSeq=0
     let openQueueDlg:HTMLDialogElement|null=null
     let syncQueueUI:(()=>void)|null=null
     let announceQueue:((msg:string)=>void)|null=null
     let disposeMedia:(()=>void)|null=null
     const curUnavailable=()=>unavailableTracks.get(cur.id)||(cur.unavailable===true?{reason:t(trackTempUnavailMsg),permanent:false}:undefined)
     const allOrderLabels:Record<AudioPlayOrder,string>={
      sequential:'顺序播放|Sequential|順番再生',
      'loop-one':'单曲循环|Repeat one|1曲リピート',
      shuffle:'随机播放|Shuffle|シャッフル'
     }
     const buildOrderOptions=(el:HTMLSelectElement):void=>{
      const allowShuffle=canNavigateTracks()
      const keys:AudioPlayOrder[]=allowShuffle?['sequential','loop-one','shuffle']:['sequential','loop-one']
      const curKeys=Array.from(el.options).map(o=>o.value)
      if(curKeys.length===keys.length&&curKeys.every((k,i)=>k===keys[i])){el.value=playOrder;return}
      el.replaceChildren(...keys.map(k=>new Option(t(allOrderLabels[k]),k)))
      if(!allowShuffle&&playOrder==='shuffle'){playOrder='sequential';shuffleOrder=[]}
      el.value=playOrder
     }
     const orderSelect=h('select')
     orderSelect.name='playOrder'
     orderSelect.setAttribute('aria-label',t('播放顺序|Playback order|再生順'))
     buildOrderOptions(orderSelect)
     function rebuildShuffle(anchorIdx:number):void{
      const rest:number[]=[]
      for(let i=0;i<songs.length;i++)if(i!==anchorIdx)rest.push(i)
      for(let i=rest.length-1;i>0;i--){
       const j=Math.floor(Math.random()*(i+1))
       const tmp=rest[i];rest[i]=rest[j];rest[j]=tmp
      }
      shuffleOrder=[anchorIdx,...rest]
     }
     function syncNavButtons():void{
      const multi=canNavigateTracks()
      const activeEl=document.activeElement
      const hidingMiniFocus=!multi&&Boolean((miniPrevBtn&&activeEl===miniPrevBtn)||(miniNextBtn&&activeEl===miniNextBtn))
      const hidingDlgFocus=!multi&&pureInSiteAudio&&Boolean((prevBtn&&activeEl===prevBtn)||(nextBtn&&activeEl===nextBtn))
      buildOrderOptions(orderSelect)
      if(miniPrevBtn)miniPrevBtn.hidden=!multi
      if(miniNextBtn)miniNextBtn.hidden=!multi
      if(pureInSiteAudio){
       if(prevBtn)prevBtn.hidden=!multi
       if(nextBtn)nextBtn.hidden=!multi
      }
      if(hidingMiniFocus){
       const fallback=miniQueueBtn||miniExpandBtn
       if(fallback?.isConnected&&!fallback.hidden&&!fallback.disabled)fallback.focus({preventScroll:true})
      }else if(hidingDlgFocus&&d.open){
       const openDialogs=document.querySelectorAll('dialog[open]')
       if(openDialogs[openDialogs.length-1]===d){
        const fallback=queueBtn&&!queueBtn.hidden&&!queueBtn.disabled?queueBtn:(minBtn&&!minBtn.hidden&&!minBtn.disabled?minBtn:d.querySelector<HTMLElement>('button:not(:disabled)'))
        fallback?.focus({preventScroll:true})
       }
      }
     }
     function syncMediaSession(active:boolean):void{
      if(typeof navigator==='undefined'||!('mediaSession' in navigator))return
      const ms=navigator.mediaSession
      if(!active){
       try{ms.metadata=null}catch{}
       try{ms.playbackState='none'}catch{}
       for(const act of ['play','pause','previoustrack','nexttrack'] as const){
        try{ms.setActionHandler(act,null)}catch{}
       }
       return
      }
      try{
       const meta=currentTrackMeta()
       const displayTitle=meta?.title||cur.name
       const init:MediaMetadataInit={title:displayTitle}
       if(meta?.artist)init.artist=meta.artist
       if(meta?.album)init.album=meta.album
       if(meta?.coverUrl){
        try{
         init.artwork=[{src:new URL(meta.coverUrl,location.href).href,type:'image/jpeg'}]
        }catch{}
       }
       if(typeof MediaMetadata!=='undefined')ms.metadata=new MediaMetadata(init)
      }catch{}
      try{ms.playbackState=curUnavailable()?'none':(player.paused?'paused':'playing')}catch{}
      try{ms.setActionHandler('play',()=>{if(!mediaCleaned&&!curUnavailable())void player.play().catch(()=>{})})}catch{}
      try{ms.setActionHandler('pause',()=>{if(!mediaCleaned)player.pause()})}catch{}
      try{ms.setActionHandler('previoustrack',canNavigateTracks()?()=>{if(!mediaCleaned)void stepSong(-1,d.open,false)}:null)}catch{}
      try{ms.setActionHandler('nexttrack',canNavigateTracks()?()=>{if(!mediaCleaned)void stepSong(1,d.open,false)}:null)}catch{}
     }
     const syncMediaPlaybackState=():void=>{
      if(typeof navigator==='undefined'||!('mediaSession' in navigator))return
      try{navigator.mediaSession.playbackState=curUnavailable()?'none':(player.paused?'paused':'playing')}catch{}
     }
     const onSessionPlay=():void=>{
      if(mediaCleaned)return
      if((curUnavailable()||!disposeMedia)&&!player.paused)player.pause()
      syncMediaPlaybackState()
      syncMiniLabel()
      syncQueueUI?.()
     }
     const onSessionPause=():void=>{
      if(mediaCleaned||Boolean(player.dataset.reparentPause))return
      syncMediaPlaybackState()
      syncMiniLabel()
      syncQueueUI?.()
     }
     player.addEventListener('play',onSessionPlay)
     player.addEventListener('pause',onSessionPause)
     const announceMini=(msg:string):void=>{
      if(!miniLiveEl||!miniBar?.isConnected||!msg)return
      const seq=++miniAnnounceSeq
      miniLiveEl.textContent=''
      window.setTimeout(()=>{if(seq===miniAnnounceSeq&&miniLiveEl&&miniBar?.isConnected&&!mediaCleaned)miniLiveEl.textContent=msg},60)
     }
     const miniPosSuffix=():string=>{
      const idx=songs.indexOf(cur)
      const moreMark=hasMoreTracks()?'+':''
      return (songs.length>1||hasMoreTracks())&&idx>=0?` (${idx+1} / ${songs.length}${moreMark})`:''
     }
     function applyCoverImage(imgEl:HTMLImageElement,glyphEl:HTMLElement,coverUrl:string,track:Entry,cacheKey:string):void{
      if(!coverUrl){
       imgEl.onload=null
       imgEl.onerror=null
       delete imgEl.dataset.src
       imgEl.removeAttribute('src')
       imgEl.hidden=true
       glyphEl.hidden=false
       return
      }
      if(imgEl.dataset.src===coverUrl){
       if(imgEl.complete&&imgEl.naturalWidth>0){
        imgEl.hidden=false
        glyphEl.hidden=true
       }
       return
      }
      imgEl.dataset.src=coverUrl
      imgEl.hidden=true
      glyphEl.hidden=false
      imgEl.onload=()=>{
       if(mediaCleaned||cur!==track||imgEl.dataset.src!==coverUrl)return
       imgEl.hidden=false
       glyphEl.hidden=true
      }
      imgEl.onerror=()=>{
       if(mediaCleaned||cur!==track||imgEl.dataset.src!==coverUrl)return
       delete imgEl.dataset.src
       imgEl.removeAttribute('src')
       imgEl.hidden=true
       glyphEl.hidden=false
       const cached=trackMetaCache.get(cacheKey)
       if(cached&&cached.coverUrl===coverUrl){
        cached.coverUrl=''
        if(imgEl!==audioCoverImg)applyCoverImage(audioCoverImg,audioCoverGlyph,'',track,cacheKey)
        if(miniCoverImg&&miniCoverGlyph&&imgEl!==miniCoverImg)applyCoverImage(miniCoverImg,miniCoverGlyph,'',track,cacheKey)
        syncMediaSession(true)
       }
      }
      imgEl.src=coverUrl
     }
     function syncTrackMetaUI():void{
      const track=cur
      const cacheKey=trackMetaKey(track)
      const meta=trackMetaCache.get(cacheKey)
      const displayTitle=meta?.title||track.name
      const artist=meta?.artist||''
      const album=meta?.album||''
      const coverUrl=meta?.coverUrl||''
      audioTitleEl.textContent=displayTitle
      if(artist||album){
       const parts:Array<string|HTMLElement>=[]
       if(artist){
        const lbl=h('span','srOnly',t('艺术家：|Artist: |アーティスト：'))
        parts.push(lbl,artist)
       }
       if(artist&&album){
        const sep=h('span','',' · ')
        sep.setAttribute('aria-hidden','true')
        parts.push(sep)
       }
       if(album){
        const lbl=h('span','srOnly',t('专辑：|Album: |アルバム：'))
        parts.push(lbl,album)
       }
       audioSubEl.replaceChildren(...parts)
       audioSubEl.hidden=false
      }else{
       audioSubEl.replaceChildren()
       audioSubEl.hidden=true
      }
      if(meta?.title&&meta.title!==track.name){
       audioFileEl.textContent=track.name
       audioFileEl.hidden=false
      }else{
       audioFileEl.textContent=''
       audioFileEl.hidden=true
      }
      applyCoverImage(audioCoverImg,audioCoverGlyph,coverUrl,track,cacheKey)
      if(miniCoverImg&&miniCoverGlyph){
       applyCoverImage(miniCoverImg,miniCoverGlyph,coverUrl,track,cacheKey)
      }
     }
     async function loadTrackMeta(track:Entry):Promise<void>{
      abortTrackMeta()
      if(mediaCleaned||cur!==track)return
      const cacheKey=trackMetaKey(track)
      if(trackMetaCache.has(cacheKey)){
       syncTrackMetaUI()
       syncMiniLabel()
       syncMediaSession(true)
       return
      }
      const mc=new AbortController()
      metaCtrl=mc
      const mySeq=metaSeq
      try{
       const res=await api<{audioMeta?:{title?:unknown;artist?:unknown;album?:unknown;hasCover?:unknown}}>(trackSrc(track,'media').slice(base.length),'GET',undefined,mc.signal)
       if(mediaCleaned||mySeq!==metaSeq||metaCtrl!==mc||mc.signal.aborted||cur!==track)return
       const am=res?.audioMeta
       const title=typeof am?.title==='string'?am.title.trim():''
       const artist=typeof am?.artist==='string'?am.artist.trim():''
       const album=typeof am?.album==='string'?am.album.trim():''
       const ver=track.previewVersion||track.versionId||''
       const coverUrl=am?.hasCover===true
        ?(track.previewVersion?trackSrc(track,'thumbnail'):(ver?appendQueryParam(trackSrc(track,'thumbnail'),'v',ver):trackSrc(track,'thumbnail')))
        :''
       if(trackMetaCache.size>=200)trackMetaCache.clear()
       trackMetaCache.set(cacheKey,{title,artist,album,coverUrl})
       syncTrackMetaUI()
       syncMiniLabel()
       syncMediaSession(true)
      }catch{
       // Metadata/cover lookup is best-effort and must not disrupt audio playback.
      }finally{
       if(metaCtrl===mc)metaCtrl=null
      }
     }
     function syncMiniLabel():void{
      if(!miniBar||!miniTitleEl)return
      const unavail=curUnavailable()
      const stateTxt=unavail?t('不可用|Unavailable|利用不可'):playbackStateLabel(player.paused)
      const meta=currentTrackMeta()
      const displayTitle=meta?.title||cur.name
      const artist=meta?.artist||''
      const album=meta?.album||''
      const subText=artist||album
      miniTitleEl.textContent=displayTitle
      miniTitleEl.title=[displayTitle,artist,album].filter(Boolean).join(' · ')
      if(miniSubEl){
       miniSubEl.textContent=subText
       miniSubEl.title=subText
       miniSubEl.hidden=!subText
      }
      if(miniStateEl){
       miniStateEl.textContent=(unavail?'⚠ ':(player.paused?'⏸ ':'▶ '))+stateTxt
       miniStateEl.className=unavail?'playerState warn':(player.paused?'playerState':'playerState playing')
      }
      miniBar.setAttribute('aria-label',`${t('迷你音频播放器|Mini audio player|ミニオーディオプレーヤー')} · ${stateTxt} · ${displayTitle}${artist?` · ${artist}`:''}${miniPosSuffix()} · ${t(allOrderLabels[playOrder])}`)
     }
     function syncTrackUI(announceChange:boolean,switchingTrack=false):void{
      const nextHeading=headingFor(cur)
      const unavail=curUnavailable()
      if(h2){h2.textContent=nextHeading;h2.title=cur.name}
      if(downloadBtn){downloadBtn.hidden=Boolean(unavail?.permanent);downloadBtn.disabled=Boolean(unavail)}
      if(shareBtn){shareBtn.hidden=Boolean(unavail?.permanent)||!canShareEntry(cur);shareBtn.disabled=Boolean(unavail?.permanent)}
      player.setAttribute('aria-label',cur.name)
      syncNavButtons()
      syncTrackMetaUI()
      syncMiniLabel()
      syncQueueUI?.()
      syncMediaSession(true)
      if(announceChange){
       const stateTxt=unavail?t('不可用|Unavailable|利用不可'):playbackStateLabel(player.paused)
       const miniMsg=unavail||!switchingTrack?`${stateTxt} · ${cur.name}${miniPosSuffix()}`:`${cur.name}${miniPosSuffix()}`
       if(openQueueDlg?.open&&announceQueue){
        announceQueue(miniMsg)
       }else if(d.open){
        viewerLive.textContent=''
        queueMicrotask(()=>{if(d.open&&!mediaCleaned)viewerLive.textContent=nextHeading})
       }else if(miniBar?.isConnected){
        announceMini(miniMsg)
       }
      }
     }
     function setPlayOrder(next:AudioPlayOrder):void{
      if(next==='shuffle'&&!canNavigateTracks())next='sequential'
      playOrder=next
      orderSelect.value=next
      if(next==='shuffle')rebuildShuffle(Math.max(0,songs.indexOf(cur)))
      else shuffleOrder=[]
      syncQueueUI?.()
      syncMiniLabel()
     }
     orderSelect.onchange=()=>setPlayOrder(orderSelect.value as AudioPlayOrder)
     async function fetchMoreTracks(interactive:boolean):Promise<{added:number;hasMore:boolean;failed:boolean}>{
      if(mediaCleaned||!playlist||!hasMoreTracks())return {added:0,hasMore:false,failed:false}
      const leftAudioViewer=()=>stepping||(!d.open&&!activeMiniOpen())
      if(leftAudioViewer())return {added:0,hasMore:false,failed:true}
      if(moreTracksPromise){
       const existing=await moreTracksPromise
       if(interactive&&existing.failed&&!mediaCleaned&&!leftAudioViewer()&&playlistErr){
        toast(t('无法加载后续目录曲目：|Could not load more folder tracks: |以降のフォルダ曲を読み込めませんでした：')+playlistErr,true)
       }
       return existing
      }
      loadingMoreTracks=true
      playlistErr=''
      syncQueueUI?.()
      let settled=false
      const task=(async()=>{
       try{
        const res=await playlist.loadNext(playlistCtrl.signal)
        if(mediaCleaned||playlistCtrl.signal.aborted)return {added:0,hasMore:false,failed:false}
        if(leftAudioViewer()||!res.accept())return {added:0,hasMore:false,failed:true}
        if(!res.hasMore)playlistExhausted=true
        const songIds=new Set(songs.map(y=>y.id))
        const allIds=new Set(all.map(y=>y.id))
        const addedIndices:number[]=[]
        for(const it of res.added){
         if(!songIds.has(it.id)){
          songIds.add(it.id)
          const nextIndex=songs.push(it)-1
          addedIndices.push(nextIndex)
         }
         if(!allIds.has(it.id)){
          allIds.add(it.id)
          all.push(it)
         }
        }
        if(addedIndices.length>0)syncFileBounds()
        if(addedIndices.length>0&&playOrder==='shuffle'){
         const curIdx=Math.max(0,songs.indexOf(cur))
         if(shuffleOrder.length<songs.length-addedIndices.length){
          rebuildShuffle(curIdx)
         }else{
          for(let i=addedIndices.length-1;i>0;i--){
           const j=Math.floor(Math.random()*(i+1))
           const tmp=addedIndices[i];addedIndices[i]=addedIndices[j];addedIndices[j]=tmp
          }
          const curPos=shuffleOrder.indexOf(curIdx)
          if(curPos<0)rebuildShuffle(curIdx)
          else shuffleOrder.push(...addedIndices)
         }
        }
        if(h2){h2.textContent=headingFor(cur);h2.title=cur.name}
        syncNavButtons()
        syncMiniLabel()
        syncQueueUI?.()
        syncMediaSession(true)
        return {added:addedIndices.length,hasMore:hasMoreTracks(),failed:false}
       }catch(e){
        if(mediaCleaned||playlistCtrl.signal.aborted)return {added:0,hasMore:false,failed:false}
        if(leftAudioViewer())return {added:0,hasMore:false,failed:true}
        if(e instanceof DOMException&&e.name==='AbortError')return {added:0,hasMore:false,failed:false}
        if(e instanceof ApiError&&(e.status===401||e.status===403||e.status===404||e.status===410)){
         playlistExhausted=true
        }
        playlistErr=message(e)
        syncNavButtons()
        syncMiniLabel()
        syncQueueUI?.()
        syncMediaSession(true)
        if(interactive)toast(t('无法加载后续目录曲目：|Could not load more folder tracks: |以降のフォルダ曲を読み込めませんでした：')+playlistErr,true)
        return {added:0,hasMore:hasMoreTracks(),failed:true}
       }finally{
        settled=true
        moreTracksPromise=null
        loadingMoreTracks=false
        if(!mediaCleaned&&!leftAudioViewer())syncQueueUI?.()
       }
      })()
      if(!settled)moreTracksPromise=task
      return task
     }
     function onTrackEnded():void{
      if(mediaCleaned||!player.isConnected||!player.ended)return
      if(playOrder==='loop-one'){
       try{player.currentTime=0}catch{}
       void player.play().catch(()=>{})
       return
      }
      if(canNavigateTracks())void stepSong(1,true,true)
     }
     function renderCurUnavailableBody(reasonMsg:string,permanent:boolean):void{
      if(mediaCleaned||!d.open||isMinimized)return
      const errP=h('p','wrap',reasonMsg)
      errP.setAttribute('role','alert')
      const actions:HTMLElement[]=[]
      if(!permanent){
       actions.push(btn(retry,()=>{
        if(mediaCleaned)return
        unavailableTracks.delete(cur.id)
        cur.unavailable=false
        mountTrack(cur,true)
       },'outline'))
      }
      if(canNavigateTracks()){
       actions.push(btn('播放列表|Queue|再生リスト',openQueue,'outline'))
      }
      body.replaceChildren(h('div','stack mediaStatus',
       h('strong','wrap',cur.name),
       errP,
       actions.length?h('div','row mediaActions',...actions):null
      ))
      const openDialogs=document.querySelectorAll('dialog[open]')
      const active=document.activeElement
      if(openDialogs[openDialogs.length-1]===d&&(!active||active===document.body||!active.isConnected||active===d||body.contains(active))){
       ;(actions[0]||d.querySelector<HTMLElement>('button:not(:disabled)'))?.focus({preventScroll:true})
      }
     }
     function markCurrentUnavailable(reasonMsg:string,permanent:boolean,keepReadersDialogBody=false):boolean{
      if(mediaCleaned)return true
      abortTrackMeta()
      unavailableTracks.set(cur.id,{reason:reasonMsg,permanent})
      cur.unavailable=true
      clearLiveNotice()
      if(permanent&&!canNavigateTracks()){
       liveAccessLost=true
       detachLiveWatch()
       liveViewCtrl.abort()
       if(downloadBtn){downloadBtn.hidden=true;downloadBtn.disabled=true}
       if(shareBtn){shareBtn.hidden=true;shareBtn.disabled=true}
       if(prevBtn){prevBtn.hidden=true;prevBtn.disabled=true}
       if(nextBtn){nextBtn.hidden=true;nextBtn.disabled=true}
       orderSelect.hidden=true;orderSelect.disabled=true
       speed.hidden=true;speed.disabled=true
       if(minBtn){minBtn.hidden=true;minBtn.disabled=true}
       if(queueBtn){queueBtn.hidden=true;queueBtn.disabled=true}
       stopActivePreview?.(reasonMsg)
       return true
      }
      if(permanent||!keepReadersDialogBody){
       player.removeEventListener('ended',onTrackEnded)
       disposeMedia?.();disposeMedia=null
       mediaTools.replaceChildren()
       player.pause()
       player.removeAttribute('src')
       player.load()
      }
      syncTrackUI(false)
      if(isMinimized&&miniBar?.isConnected){
       toast(reasonMsg,true)
       announceMini(`${t('不可用|Unavailable|利用不可')} · ${cur.name} · ${reasonMsg}`)
       return true
      }
      if(d.open&&(!keepReadersDialogBody||permanent)){
       renderCurUnavailableBody(reasonMsg,permanent)
      }
      return true
     }
     function mountTrack(nextEntry:Entry,announceChange=false):void{
      if(mediaCleaned)return
      abortTrackMeta()
      stepGen++
      liveCheckSeq++
      if(liveCheckTimer){clearTimeout(liveCheckTimer);liveCheckTimer=0}
      liveCheckCtrl?.abort();liveCheckCtrl=null
      clearLiveNotice()
      player.removeEventListener('ended',onTrackEnded)
      disposeMedia?.();disposeMedia=null
      const prevTrack=cur
      if(prevTrack&&prevTrack!==nextEntry){
       const pendingPrevVer=latestTrackVersions.get(prevTrack.id)
       if(pendingPrevVer){
        prevTrack.versionId=pendingPrevVer
        latestTrackVersions.delete(prevTrack.id)
       }
      }
      const pendingNextVer=latestTrackVersions.get(nextEntry.id)
      if(pendingNextVer&&!nextEntry.previewVersion){
       nextEntry.versionId=pendingNextVer
       latestTrackVersions.delete(nextEntry.id)
      }
      const track=nextEntry
      resetTouch()
      cur=track
      // Adjacent audio files in a mixed list can change without reopening the viewer.
      if(boundedStep&&prevBtn&&nextBtn){
       const focused=document.activeElement
       syncFileBounds()
       if(focused===prevBtn&&prevBtn.disabled)nextBtn.focus({preventScroll:true})
       if(focused===nextBtn&&nextBtn.disabled)prevBtn.focus({preventScroll:true})
      }
      const knownUnavail=unavailableTracks.get(track.id)
      if(knownUnavail?.permanent){
       mediaTools.replaceChildren()
       syncTrackUI(announceChange)
       if(!isMinimized&&d.open)renderCurUnavailableBody(knownUnavail.reason||t(trackGoneMsg),true)
       else if(isMinimized&&miniBar?.isConnected){
        const msg=knownUnavail.reason||t(trackGoneMsg)
        toast(msg,true)
        announceMini(`${t('不可用|Unavailable|利用不可')} · ${track.name} · ${msg}`)
       }
       return
      }
      if(knownUnavail){
       unavailableTracks.delete(track.id)
       track.unavailable=false
      }
      for(const node of [...body.childNodes])if(node!==player)node.remove()
      body.append(audioCard)
      if(!isMinimized&&!body.contains(player))body.append(player)
      mediaTools.replaceChildren()
      const rate=Number(speed.value)||1
      player.defaultPlaybackRate=rate
      player.playbackRate=rate
      syncTrackUI(announceChange,true)
      void loadTrackMeta(track)
      disposeMedia=mediaControls('audio',player,body,mediaTools,action=>trackSrc(track,action),false,onAuthLost,{
       ...buildMediaOpts(track),
       onSpeedChange:r=>{if(!mediaCleaned){speed.value=String(r);player.defaultPlaybackRate=r;void prefs({speed:String(r)}).catch(fail)}},
       onTrackUnavailable:info=>{
        if(mediaCleaned||cur!==track)return true
        return markCurrentUnavailable(info.reason,info.permanent,!info.permanent)
       },
       onTrackReady:()=>{
        if(mediaCleaned||cur!==track)return
        if(unavailableTracks.has(track.id)||track.unavailable){
         unavailableTracks.delete(track.id)
         track.unavailable=false
         syncTrackUI(false)
        }
       }
      })
      player.addEventListener('ended',onTrackEnded)
     }
     const currentPlayOrder=():AudioPlayOrder=>playOrder
     const pickStepCandidate=(dir:-1|1):Entry|null=>{
      if(songs.length<=1)return null
      const idx=Math.max(0,songs.indexOf(cur))
      if(currentPlayOrder()==='shuffle'){
       if(shuffleOrder.length!==songs.length)rebuildShuffle(idx)
       let pos=shuffleOrder.indexOf(idx)
       if(pos<0){rebuildShuffle(idx);pos=0}
       return songs[shuffleOrder[(pos+dir+shuffleOrder.length)%shuffleOrder.length]]||null
      }
      if(dir===1)return songs[(idx+1)%songs.length]||null
      return songs[(idx-1+songs.length)%songs.length]||null
     }
     async function stepSong(dir:-1|1,announceChange=false,fromEnded=false):Promise<void>{
      if(mediaCleaned||!canNavigateTracks())return
      const myStep=++stepGen
      const startCur=cur
      const staleStep=():boolean=>mediaCleaned||myStep!==stepGen||cur!==startCur||(fromEnded&&(!player.ended||currentPlayOrder()==='loop-one'))
      const curIdx=Math.max(0,songs.indexOf(cur))
      if(currentPlayOrder()==='shuffle'){
       if(shuffleOrder.length!==songs.length)rebuildShuffle(curIdx)
       let pos=shuffleOrder.indexOf(curIdx)
       if(pos<0){rebuildShuffle(curIdx);pos=0}
       if(dir===1&&pos===shuffleOrder.length-1&&hasMoreTracks()){
        const r=await fetchMoreTracks(true)
        if(staleStep()||r.failed)return
        if(r.added===0&&r.hasMore){
         toast(t('后续分页暂未发现更多音频，目录仍有未加载项；可再次点下一首或在播放列表中继续加载。|No audio found in the next pages yet; more folder items remain. Try Next again or load more from Queue.|後続ページに音声がまだ見つかりません（未読込の項目あり）。「次の曲」または再生リストから続けて読み込めます。'))
         return
        }
        const nextTrack=pickStepCandidate(dir)
        if(nextTrack)mountTrack(nextTrack,announceChange)
        return
       }
       if(songs.length<=1)return
       const nextIdx=shuffleOrder[(pos+dir+shuffleOrder.length)%shuffleOrder.length]
       mountTrack(songs[nextIdx],announceChange)
       return
      }
      if(dir===1){
       if(curIdx+1<songs.length){
        const nextTrack=songs[curIdx+1]
        if(curIdx+1>=songs.length-2&&hasMoreTracks()&&!loadingMoreTracks)void fetchMoreTracks(false)
        mountTrack(nextTrack,announceChange)
        return
       }
       if(hasMoreTracks()){
        const r=await fetchMoreTracks(true)
        if(staleStep()||r.failed)return
        if(currentPlayOrder()==='shuffle'){
         const nextTrack=pickStepCandidate(dir)
         if(nextTrack){mountTrack(nextTrack,announceChange);return}
        }
        const nextIdx=Math.max(0,songs.indexOf(cur))
        if(nextIdx+1<songs.length){
         mountTrack(songs[nextIdx+1],announceChange)
         return
        }
        if(r.hasMore){
         toast(t('后续分页暂未发现更多音频，目录仍有未加载项；可再次点下一首或在播放列表中继续加载。|No audio found in the next pages yet; more folder items remain. Try Next again or load more from Queue.|後続ページに音声がまだ見つかりません（未読込の項目あり）。「次の曲」または再生リストから続けて読み込めます。'))
         return
        }
       }
       if(songs.length>1){
        const nextTrack=pickStepCandidate(dir)
        if(nextTrack)mountTrack(nextTrack,announceChange)
       }else if(!fromEnded){
        toast(t('当前目录没有其他可播放的音频|No other audio tracks in this folder|このフォルダに他の再生可能な音声はありません'))
       }
       return
      }
      if(curIdx>0){
       mountTrack(songs[curIdx-1],announceChange)
       return
      }
      if(songs.length>1){
       mountTrack(songs[songs.length-1],announceChange)
      }else if(hasMoreTracks()){
       const r=await fetchMoreTracks(true)
       if(staleStep()||r.failed)return
       const nextTrack=pickStepCandidate(dir)
       if(nextTrack)mountTrack(nextTrack,announceChange)
       else if(!r.hasMore)toast(t('当前目录没有其他可播放的音频|No other audio tracks in this folder|このフォルダに他の再生可能な音声はありません'))
       else toast(t('后续分页暂未发现更多音频，目录仍有未加载项；可在播放列表中继续加载。|No audio found in the next pages yet; more folder items remain. Load more from Queue.|後続ページに音声がまだ見つかりません（未読込の項目あり）。再生リストから続けて読み込めます。'))
      }
     }
     if(!isPinnedVersion&&(all.length>1||pureInSiteAudio)){
      inPlaceAudioStep=(n:number)=>{
       if(mediaCleaned)return false
       if(pureInSiteAudio){
        void stepSong(n>0?1:-1,true,false)
        return true
       }
       const idx=Math.max(0,all.indexOf(cur))
       const nextEntry=all[idx+n]
       if(nextEntry&&category(nextEntry)==='audio'){
        mountTrack(nextEntry,true)
        return true
       }
       return false
      }
     }
     activeMiniOpen=()=>!mediaCleaned&&isMinimized&&Boolean(miniBar?.isConnected)
     onLiveMetaSync=(fresh:Entry)=>{
      if(mediaCleaned)return
      if(fresh.unavailable!==true&&unavailableTracks.get(cur.id)?.permanent===false&&Boolean(disposeMedia)){
       unavailableTracks.delete(cur.id)
       cur.unavailable=false
      }
      syncTrackUI(false)
      if(!curUnavailable()&&!trackMetaCache.has(trackMetaKey(cur)))void loadTrackMeta(cur)
     }
     onLiveTrackUnavailable=(reasonMsg:string,permanent:boolean)=>markCurrentUnavailable(reasonMsg,permanent,false)
     const onFolderListUpdated=(ev:Event):void=>{
      if(mediaCleaned)return
      const detail=(ev as CustomEvent<{uid?:string;parent?:string;items?:Entry[];complete?:boolean}>).detail
      if(!detail||!Array.isArray(detail.items))return
      if(detail.uid&&ownerUid&&detail.uid!==ownerUid)return
      const byId=new Map<string,Entry>()
      for(const it of detail.items)byId.set(it.id,it)
      let changed=false
      let curWentUnavail=false
      let curVersionDrifted=false
      for(const y of songs){
       const fresh=byId.get(y.id)
       if(fresh){
        if(fresh.name&&fresh.name!==y.name){y.name=fresh.name;changed=true}
        if(fresh.permission!==y.permission){y.permission=fresh.permission;changed=true}
        if(fresh.shareRootId!==y.shareRootId){y.shareRootId=fresh.shareRootId;changed=true}
        if(fresh.versionId&&fresh.versionId!==y.versionId){
         if(y===cur){
          if(!isPinnedVersion){
           latestTrackVersions.set(y.id,fresh.versionId)
           curVersionDrifted=true
          }
         }else{
          y.versionId=fresh.versionId
          latestTrackVersions.delete(y.id)
          changed=true
         }
        }
        const isUnavail=fresh.unavailable===true
        if(isUnavail!==Boolean(y.unavailable)&&(y!==cur||isUnavail||Boolean(disposeMedia))){y.unavailable=isUnavail;changed=true}
        if(isUnavail){
         const wasTracked=unavailableTracks.has(y.id)
         if(!wasTracked){
          unavailableTracks.set(y.id,{reason:t(trackTempUnavailMsg),permanent:false})
          changed=true
         }
         if(y===cur&&(!wasTracked||Boolean(disposeMedia)))curWentUnavail=true
        }else if(unavailableTracks.get(y.id)?.permanent===false&&(y!==cur||Boolean(disposeMedia))){
         unavailableTracks.delete(y.id)
         changed=true
        }
       }else if(detail.complete&&(y.parentId||'')===(detail.parent||'')&&y!==cur){
        if(!unavailableTracks.has(y.id)){
         unavailableTracks.set(y.id,{reason:t(trackMissingInDirMsg),permanent:false})
         changed=true
        }
       }
      }
      if(curWentUnavail){
       markCurrentUnavailable(t(trackTempUnavailMsg),false,false)
      }else{
       if(changed)syncTrackUI(false)
       if(curVersionDrifted&&!liveAccessLost)void verifyCurrentAccess()
      }
     }
     window.addEventListener('folderlistupdated',onFolderListUpdated)
     stopActivePreview=(reasonMsg:string)=>{
      const miniEl=miniBar
      const hadMiniFocus=Boolean(miniEl&&miniEl.contains(document.activeElement))||Boolean(openQueueDlg?.open&&openQueueDlg.contains(document.activeElement))
      cleanupMedia()
      if(miniEl){
       miniEl.remove()
       toast(reasonMsg,true)
       if(hadMiniFocus)restoreExitFocus()
       return
      }
      if(!d.open)return
      const errP=h('p','wrap',reasonMsg)
      errP.setAttribute('role','alert')
      body.replaceChildren(h('div','stack mediaStatus',h('strong','wrap',cur.name),errP))
      const openDialogs=document.querySelectorAll('dialog[open]')
      const active=document.activeElement
      if(openDialogs[openDialogs.length-1]===d&&(!active||active===document.body||!active.isConnected||active===d||body.contains(active))){
       d.querySelector<HTMLElement>('button:not(:disabled)')?.focus({preventScroll:true})
      }
     }
     const cleanupMedia=():void=>{
      if(mediaCleaned)return
      mediaCleaned=true
      detachLiveWatch()
      liveViewCtrl.abort()
      window.removeEventListener('folderlistupdated',onFolderListUpdated)
      abortTrackMeta()
      stepGen++
      miniAnnounceSeq++
      playlistCtrl.abort()
      isMinimized=false
      miniBar=null;miniTitleEl=null;miniSubEl=null;miniStateEl=null;miniLiveEl=null;miniCoverImg=null;miniCoverGlyph=null;miniPrevBtn=null;miniNextBtn=null;miniQueueBtn=null;miniExpandBtn=null
      player.removeEventListener('ended',onTrackEnded)
      player.removeEventListener('play',onSessionPlay)
      player.removeEventListener('pause',onSessionPause)
      syncMediaSession(false)
      closeDialogQuietly(openQueueDlg)
      openQueueDlg=null;syncQueueUI=null;announceQueue=null
      disposeMedia?.();disposeMedia=null
     }
     speed.onchange=()=>{
      if(mediaCleaned||!player.isConnected)return
      const rate=Number(speed.value)||1
      player.defaultPlaybackRate=rate
      player.playbackRate=rate
      void prefs({speed:speed.value}).catch(fail)
     }
     function openQueue():void{
      if(mediaCleaned)return
      closeDialogQuietly(openQueueDlg)
      const qOrder=h('select')
      qOrder.name='queuePlayOrder'
      qOrder.setAttribute('aria-label',t('播放顺序|Playback order|再生順'))
      buildOrderOptions(qOrder)
      const metaEl=h('small','muted wrap')
      const qLive=h('span','srOnly')
      qLive.setAttribute('role','status')
      qLive.setAttribute('aria-live','polite')
      qLive.setAttribute('aria-atomic','true')
      let qAnnounceSeq=0
      const announceInQueue=(msg:string):void=>{
       if(!q.open||!msg)return
       const seq=++qAnnounceSeq
       qLive.textContent=''
       window.setTimeout(()=>{if(seq===qAnnounceSeq&&q.open&&!mediaCleaned)qLive.textContent=msg},60)
      }
      const listEl=h('div','stack queueList')
      const moreRow=h('div','row queueMoreRow')
      moreRow.hidden=true
      let q:HTMLDialogElement
      const closeQueueBtn=btn(closeText,()=>q.close(),'end outline')
      const loadMoreFromQueue=async():Promise<void>=>{
       const prevLen=songs.length
       const r=await fetchMoreTracks(true)
       if(mediaCleaned||!q.open)return
       if(r.added>0){
        const l=lang()
        announceInQueue(l==='en'?`Loaded ${r.added} more track(s)`:l==='ja'?`${r.added} 曲を追加読み込みしました`:`已加载后续 ${r.added} 首曲目`)
       }
       const openDialogs=document.querySelectorAll('dialog[open]')
       const activeEl=document.activeElement
       if(openDialogs[openDialogs.length-1]===q&&(!activeEl||!q.contains(activeEl))){
        const firstNew=r.added>0&&songs[prevLen]?renderedBtns.get(songs[prevLen].id)?.btn:null
        const nextMore=moreRow.querySelector<HTMLButtonElement>('button:not(:disabled)')
        ;(firstNew||nextMore||renderedBtns.get(cur.id)?.btn||closeQueueBtn).focus({preventScroll:true})
       }
      }
      const renderedBtns=new Map<string,{btn:HTMLButtonElement;nameEl:HTMLElement;stateEl:HTMLElement}>()
      const ensureSongBtn=(y:Entry)=>{
       const existing=renderedBtns.get(y.id)
       if(existing)return existing
       const nameEl=h('span','queueItemName',y.name)
       const stateEl=h('span','queueItemState')
       stateEl.hidden=true
       const b=btn('',()=>{
        const unavail=unavailableTracks.get(y.id)
        if(unavail?.permanent){
         const msg=unavail.reason||t(trackGoneMsg)
         toast(msg,true)
         announceInQueue(msg)
         return
        }
        q.close()
        if(mediaCleaned)return
        if(y===cur){
         if(unavail||cur.unavailable===true){
          mountTrack(y,true)
          return
         }
         if(player.paused)void player.play().catch(()=>{})
         return
        }
        mountTrack(y,true)
       },'outline queueItem')
       b.append(nameEl,stateEl)
       const rec={btn:b,nameEl,stateEl}
       renderedBtns.set(y.id,rec)
       return rec
      }
      const refreshQueue=():void=>{
       const idx=songs.indexOf(cur)
       buildOrderOptions(qOrder)
       const more=hasMoreTracks()
       const l=lang()
       const posLabel=songs.length>1&&idx>=0
        ?(l==='en'?`Track ${idx+1} of ${songs.length}${more?'+':''}`:l==='ja'?`${idx+1} / ${songs.length}${more?'+':''} 曲目`:`第 ${idx+1} / ${songs.length}${more?'+':''} 首`)
        :(l==='en'?`${songs.length}${more?'+':''} track`:l==='ja'?`${songs.length}${more?'+':''} 曲`:`已加载 ${songs.length} 首`)
       const moreNote=more
        ?(l==='en'?' (more folder items not yet loaded)':l==='ja'?'（未読込のフォルダ項目あり）':'（目录仍有更多未加载项）')
        :''
       const curUnavail=curUnavailable()
       const playTxt=curUnavail?t('不可用|Unavailable|利用不可'):playbackStateLabel(player.paused)
       metaEl.textContent=`${posLabel}${moreNote} · ${playTxt} · ${t(allOrderLabels[playOrder])}`
       const nodes:HTMLButtonElement[]=[]
       const activePlayTxt=playbackStateLabel(player.paused)
       const stateBadge=(player.paused?'⏸ ':'▶ ')+activePlayTxt
       const unavailTxt=t('不可用|Unavailable|利用不可')
       for(let i=0;i<songs.length;i++){
        const y=songs[i]
        const rec=ensureSongBtn(y)
        const active=y===cur
        const unavail=unavailableTracks.get(y.id)||(y.unavailable===true?{reason:t(trackTempUnavailMsg),permanent:false}:undefined)
        rec.btn.className=(active?'primary queueItem':'outline queueItem')+(unavail?' unavailable':'')
        if(rec.nameEl.textContent!==y.name)rec.nameEl.textContent=y.name
        if(unavail){
         rec.stateEl.hidden=false
         rec.stateEl.textContent='⚠ '+unavailTxt
         if(active)rec.btn.setAttribute('aria-current','true')
         else rec.btn.removeAttribute('aria-current')
         if(unavail.permanent)rec.btn.setAttribute('aria-disabled','true')
         else rec.btn.removeAttribute('aria-disabled')
         rec.btn.setAttribute('aria-label',`${i+1} / ${songs.length}${more?'+':''} · ${y.name}${active?` · ${t('当前曲目|Current track|現在の曲')}`:''} · ${unavailTxt}`)
        }else if(active){
         rec.stateEl.hidden=false
         rec.stateEl.textContent=stateBadge
         rec.btn.setAttribute('aria-current','true')
         rec.btn.removeAttribute('aria-disabled')
         rec.btn.setAttribute('aria-label',`${i+1} / ${songs.length}${more?'+':''} · ${y.name} · ${t('当前曲目|Current track|現在の曲')} · ${activePlayTxt}`)
        }else{
         rec.stateEl.hidden=true
         rec.stateEl.textContent=''
         rec.btn.removeAttribute('aria-current')
         rec.btn.removeAttribute('aria-disabled')
         rec.btn.setAttribute('aria-label',`${i+1} / ${songs.length}${more?'+':''} · ${y.name}`)
        }
        nodes.push(rec.btn)
       }
       const existingCount=listEl.childElementCount
       let prefixMatches=existingCount<=nodes.length
       if(prefixMatches){
        for(let i=0;i<existingCount;i++){
         if(listEl.children[i]!==nodes[i]){prefixMatches=false;break}
        }
       }
       if(prefixMatches){
        if(nodes.length>existingCount)listEl.append(...nodes.slice(existingCount))
       }else{
        listEl.replaceChildren(...nodes)
       }
       if(more||loadingMoreTracks||playlistErr){
        moreRow.hidden=false
        if(loadingMoreTracks){
         const loadingBtn=moreRow.querySelector<HTMLButtonElement>('button')
         if(loadingBtn&&document.activeElement===loadingBtn){
          loadingBtn.disabled=true
          loadingBtn.textContent=t('正在加载后续曲目…|Loading more tracks…|さらに曲を読み込み中…')
         }else{
          moreRow.replaceChildren(h('small','muted',t('正在加载后续曲目…|Loading more tracks…|さらに曲を読み込み中…')))
         }
        }else if(playlistErr){
         const errSpan=h('small','error wrap',playlistErr)
         errSpan.role='alert'
         moreRow.replaceChildren(errSpan,...(more?[btn(retry,()=>void loadMoreFromQueue(),'outline')]:[]))
        }else if(more){
         const curBtn=moreRow.querySelector<HTMLButtonElement>('button')
         const loadLabel=t('加载更多曲目|Load more tracks|さらに曲を読み込む')
         if(moreRow.childElementCount===1&&curBtn&&!curBtn.disabled&&curBtn.textContent===loadLabel){
          // keep existing button instance to preserve keyboard focus
         }else{
          moreRow.replaceChildren(btn('加载更多曲目|Load more tracks|さらに曲を読み込む',()=>void loadMoreFromQueue(),'outline'))
         }
        }
       }else{
        moreRow.hidden=true
        moreRow.replaceChildren()
       }
      }
      qOrder.onchange=()=>setPlayOrder(qOrder.value as AudioPlayOrder)
      q=modal('播放列表|Queue|再生リスト',qLive,row(metaEl,qOrder),listEl,moreRow,row(closeQueueBtn))
      openQueueDlg=q
      syncQueueUI=refreshQueue
      announceQueue=announceInQueue
      refreshQueue()
      const activeRec=renderedBtns.get(cur.id)
      if(activeRec){
       activeRec.btn.scrollIntoView({block:'nearest'})
       activeRec.btn.focus({preventScroll:true})
      }
      q.addEventListener('close',()=>{qAnnounceSeq++;if(openQueueDlg===q){openQueueDlg=null;syncQueueUI=null;announceQueue=null}},{once:true})
     }
     const mini=()=>{
      if(mediaCleaned||(isMinimized&&miniBar?.isConnected))return
      closeDialogQuietly(openQueueDlg)
      stopMiniPlayers()
      const closeMini=btn('×',()=>{
       const hadFocus=bar.contains(document.activeElement)||Boolean(openQueueDlg?.open&&openQueueDlg.contains(document.activeElement))
       cleanupMedia()
       bar.remove()
       if(hadFocus)restoreExitFocus()
      },'icon miniClose','关闭播放器|Close player|プレーヤーを閉じる')
      const expandLabel='展开播放器|Expand player|プレーヤーを拡大'
      const expandMini=():void=>{
       if(mediaCleaned||!isMinimized||miniBar!==bar||!bar.isConnected||d.open)return
       closeDialogQuietly(openQueueDlg)
       stepping=false
       isMinimized=false
       const curUnavail=curUnavailable()
       miniBar=null;miniTitleEl=null;miniSubEl=null;miniStateEl=null;miniLiveEl=null;miniCoverImg=null;miniCoverGlyph=null;miniPrevBtn=null;miniNextBtn=null;miniQueueBtn=null;miniExpandBtn=null
       document.querySelectorAll<HTMLDialogElement>('dialog.viewer[open]').forEach(old=>{if(old!==d)old.close()})
       document.body.append(d)
       d.showModal()
       syncTrackUI(false)
       if(curUnavail&&!disposeMedia){
        bar.remove()
        renderCurUnavailableBody(curUnavail.reason,curUnavail.permanent)
        return
       }
       reparentAudio(player,()=>{
        const liveNode=body.querySelector('.srOnly')
        if(liveNode)body.insertBefore(player,liveNode)
        else body.append(player)
        bar.remove()
       },()=>!mediaCleaned&&d.open&&!isMinimized&&!curUnavailable(),()=>{
        if(!mediaCleaned)syncTrackUI(false)
       })
       const closeDlgBtn=d.querySelector<HTMLButtonElement>('.row:first-child button')
       ;(closeDlgBtn||player).focus({preventScroll:true})
      }
      const expandBtn=btn('↗',expandMini,'icon',expandLabel)
      const queueMini=btn('☰',openQueue,'icon','播放列表|Queue|再生リスト')
      const prevMini=btn('‹',()=>void stepSong(-1,true,false),'icon','上一首|Previous track|前の曲')
      const nextMini=btn('›',()=>void stepSong(1,true,false),'icon','下一首|Next track|次の曲')
      miniPrevBtn=prevMini;miniNextBtn=nextMini;miniQueueBtn=queueMini;miniExpandBtn=expandBtn
      const ctrls=h('div','row playerCtrls',prevMini,nextMini,queueMini,expandBtn,closeMini)
      const coverGlyph=h('span','','♫')
      coverGlyph.setAttribute('aria-hidden','true')
      const coverImg=h('img','playerCoverImg')
      coverImg.alt=''
      coverImg.hidden=true
      coverImg.draggable=false
      const coverBox=btn('',expandMini,'playerCover',expandLabel)
      coverBox.append(coverGlyph,coverImg)
      const stateEl=h('span','playerState')
      const titleEl=h('span','ellipsis playerTitle',cur.name)
      const subEl=h('small','ellipsis playerSub')
      subEl.hidden=true
      const metaCol=h('span','playerMeta',titleEl,subEl)
      const head=h('div','row playerHead',coverBox,stateEl,metaCol,ctrls)
      const liveEl=h('span','srOnly')
      liveEl.setAttribute('role','status')
      liveEl.setAttribute('aria-live','polite')
      liveEl.setAttribute('aria-atomic','true')
      const bar=h('div','row player',head,liveEl)
      bar.setAttribute('role','region')
      if(ownerUid)bar.dataset.ownerUid=ownerUid
      miniBar=bar;miniTitleEl=titleEl;miniSubEl=subEl;miniStateEl=stateEl;miniLiveEl=liveEl;miniCoverImg=coverImg;miniCoverGlyph=coverGlyph;isMinimized=true
      syncNavButtons()
      syncTrackMetaUI()
      syncMiniLabel()
      document.body.append(bar)
      reparentAudio(player,()=>{
       bar.insertBefore(player,liveEl)
       closeViewerForMinimize()
      },()=>!mediaCleaned&&isMinimized&&Boolean(bar.isConnected)&&!curUnavailable(),()=>{
       if(!mediaCleaned){syncMiniLabel();syncQueueUI?.()}
      })
      expandBtn.focus({preventScroll:true})
      announceMini(`${t('已最小化播放器|Player minimized|プレーヤーを最小化しました')} · ${cur.name}${miniPosSuffix()}`)
     }
     minBtn=btn('最小化|Minimize|最小化',mini,'outline')
     queueBtn=btn('播放列表|Queue|再生リスト',openQueue,'outline')
     tools.append(orderSelect,minBtn,queueBtn)
     mountTrack(x,false)
     onDialogExitClose=()=>{if(!isMinimized){cleanupMedia();player.pause()}}
    }else{
     const playbackTools=kind==='audio'?h('div','row mediaToolGroup'):tools
     if(playbackTools!==tools)tools.append(playbackTools)
     const bindPlayback=(entry:Entry)=>mediaControls(kind,player,body,playbackTools,kind==='audio'?action=>trackSrc(entry,action):src,!!publicPath,onAuthLost,{
      ...(entry===x?mediaOpts:buildMediaOpts(entry)),
      onSpeedChange:r=>{if(!mediaCleaned){speed.value=String(r);player.defaultPlaybackRate=r;void prefs({speed:String(r)}).catch(fail)}}
     })
     let disposeMedia=bindPlayback(x)
     const cleanupMedia=()=>{if(mediaCleaned)return;mediaCleaned=true;detachLiveWatch();player.onended=null;disposeMedia()}
     if(!publicPath){
      stopActivePreview=(reasonMsg:string)=>{
       cleanupMedia()
       speed.hidden=true;speed.disabled=true
       for(const ctrlEl of tools.querySelectorAll<HTMLButtonElement|HTMLSelectElement>('button,select')){
        ctrlEl.hidden=true
        ctrlEl.disabled=true
       }
       if(!d.open)return
       const errP=h('p','wrap',reasonMsg)
       errP.setAttribute('role','alert')
       body.replaceChildren(h('div','stack mediaStatus',h('strong','wrap',cur.name),errP))
       const openDialogs=document.querySelectorAll('dialog[open]')
       const active=document.activeElement
       if(openDialogs[openDialogs.length-1]===d&&(!active||active===document.body||!active.isConnected||active===d||body.contains(active))){
        d.querySelector<HTMLElement>('button:not(:disabled)')?.focus({preventScroll:true})
       }
      }
     }
     speed.onchange=()=>{if(mediaCleaned||!player.isConnected)return;const rate=Number(speed.value)||1;player.defaultPlaybackRate=rate;player.playbackRate=rate;void prefs({speed:speed.value}).catch(fail)}
     tools.append(speed)
     if(kind==='audio'){
      const songs=all.filter(y=>category(y)==='audio')
      let pubMini:{bar:HTMLElement;stateEl:HTMLElement;titleEl:HTMLElement;liveEl:HTMLElement}|null=null
      const sameShare=()=>(location.hash||(location.pathname+location.search))===openedRouteKey&&
       (!publicSessionId||publicShareSessions.get(publicSessionId)?.routeKey===openedRouteKey)
      let openPubQueueDlg:HTMLDialogElement|null=null
      let syncPubQueue:(()=>void)|null=null
      let onPublicLeave:(()=>void)|null=null
      let onPublicPopLeave:(()=>void)|null=null
      const detachPublicLeave=()=>{
       if(onPublicLeave){window.removeEventListener('hashchange',onPublicLeave);onPublicLeave=null}
       if(onPublicPopLeave){window.removeEventListener('popstate',onPublicPopLeave);onPublicPopLeave=null}
      }
      activeMiniOpen=()=>!mediaCleaned&&Boolean(pubMini?.bar.isConnected)
      const syncPubMini=():void=>{
       if(!pubMini)return
       const {bar,stateEl}=pubMini
       const stateTxt=playbackStateLabel(player.paused)
       stateEl.textContent=(player.paused?'⏸ ':'▶ ')+stateTxt
       stateEl.className=player.paused?'playerState':'playerState playing'
       bar.setAttribute('aria-label',`${t('迷你音频播放器|Mini audio player|ミニオーディオプレーヤー')} · ${stateTxt} · ${cur.name}`)
      }
      const onPubState=():void=>{if(!mediaCleaned&&!player.dataset.reparentPause){syncPubMini();syncPubQueue?.()}}
      player.addEventListener('play',onPubState)
      player.addEventListener('pause',onPubState)
      const detachPubState=()=>{
       detachPublicLeave()
       player.removeEventListener('play',onPubState)
       player.removeEventListener('pause',onPubState)
       closeDialogQuietly(openPubQueueDlg)
       openPubQueueDlg=null
       pubMini=null;syncPubQueue=null
      }
      const mini=()=>{
       if(mediaCleaned||pubMini?.bar.isConnected)return
       closeDialogQuietly(openPubQueueDlg)
       stopMiniPlayers()
       const closeMini=btn('×',()=>{
        const hadFocus=bar.contains(document.activeElement)||Boolean(openPubQueueDlg?.open&&openPubQueueDlg.contains(document.activeElement))
        detachPubState();cleanupMedia();liveViewCtrl.abort();bar.remove()
        if(hadFocus)restoreExitFocus()
       },'icon miniClose','关闭播放器|Close player|プレーヤーを閉じる')
       const expandBtn=btn('↗',()=>{
        if(mediaCleaned||d.open)return
        if(!sameShare()){
         detachPubState();cleanupMedia();liveViewCtrl.abort();bar.remove()
         return
        }
        detachPublicLeave()
        closeDialogQuietly(openPubQueueDlg)
        stepping=false
        pubMini=null
        document.querySelectorAll<HTMLDialogElement>('dialog.viewer[open]').forEach(old=>{if(old!==d)old.close()})
        document.body.append(d)
        d.showModal()
        if(managePublicHistory)acquirePublicPreviewHistory()
        reparentAudio(player,()=>{
         const liveNode=body.querySelector('.srOnly')
         if(liveNode)body.insertBefore(player,liveNode)
         else body.append(player)
         bar.remove()
        },()=>!mediaCleaned&&d.open,()=>{
         if(!mediaCleaned){syncPubMini();syncPubQueue?.()}
        })
        const closeDlgBtn=d.querySelector<HTMLButtonElement>('.row:first-child button')
        ;(closeDlgBtn||player).focus({preventScroll:true})
       },'icon','展开播放器|Expand player|プレーヤーを拡大')
       const stateEl=h('span','playerState')
       const titleEl=h('span','ellipsis playerTitle',cur.name)
       titleEl.title=cur.name
       const head=h('div','row playerHead',stateEl,titleEl,expandBtn,closeMini)
       const liveEl=h('span','srOnly')
       liveEl.setAttribute('role','status')
       liveEl.setAttribute('aria-live','polite')
       liveEl.setAttribute('aria-atomic','true')
       const bar=h('div','row player',head,liveEl)
       bar.setAttribute('role','region')
       pubMini={bar,stateEl,titleEl,liveEl}
       syncPubMini()
       if(publicPath){
        onPublicLeave=()=>{detachPubState();cleanupMedia();liveViewCtrl.abort();bar.remove()}
        onPublicPopLeave=()=>{if(!sameShare())onPublicLeave?.()}
        window.addEventListener('hashchange',onPublicLeave,{once:true})
        window.addEventListener('popstate',onPublicPopLeave)
       }
       document.body.append(bar)
       reparentAudio(player,()=>{
        bar.insertBefore(player,liveEl)
        closeViewerForMinimize()
       },()=>!mediaCleaned&&Boolean(bar.isConnected),()=>{
        if(!mediaCleaned){syncPubMini();syncPubQueue?.()}
       })
       expandBtn.focus({preventScroll:true})
       window.setTimeout(()=>{if(bar.isConnected&&!mediaCleaned&&!liveEl.textContent)liveEl.textContent=`${t('已最小化播放器|Player minimized|プレーヤーを最小化しました')} · ${cur.name}`},60)
      }
      tools.append(btn('最小化|Minimize|最小化',mini,'outline'),btn('播放列表|Queue|再生リスト',()=>{
       if(mediaCleaned)return
       closeDialogQuietly(openPubQueueDlg)
       const listEl=h('div','stack queueList')
       const q=modal('播放列表|Queue|再生リスト',listEl,row(btn(closeText,()=>q.close(),'end outline')))
       openPubQueueDlg=q
       let activeBtn:HTMLButtonElement|null=null
       let activeStateEl:HTMLElement|null=null
       let activeIdx=-1
       const refreshPubActive=():void=>{
        if(!activeBtn||!activeStateEl||activeIdx<0)return
        const playTxt=playbackStateLabel(player.paused)
        activeStateEl.textContent=(player.paused?'⏸ ':'▶ ')+playTxt
        activeBtn.setAttribute('aria-label',`${activeIdx+1} / ${songs.length} · ${cur.name} · ${t('当前曲目|Current track|現在の曲')} · ${playTxt}`)
       }
       songs.forEach((y,i)=>{
        const active=y===cur
        const b=btn('',()=>{
         if(y===cur){
          q.close()
          if(mediaCleaned)return
          if(player.paused)void player.play().catch(()=>{})
          return
         }
         closeDialogQuietly(q)
         if(mediaCleaned)return
         const oldMini=pubMini?.bar||player.closest('.player')
         detachPubState();cleanupMedia();liveViewCtrl.abort();oldMini?.remove()
         stepping=true;d.dataset.customFocus='1';d.close()
         preview(y,all,publicPath,previewOnly,onAuthLost,offInfo,{onExit:navOpts?.onExit,initialFocus:'key',opener:origOpener,openedHash,openedRouteKey,...(publicSessionId?{publicSessionId}:{}),...(trackHistory&&(!managePublicHistory||historyCommitted)?{historyToken:myHistoryToken,historyPushed}:{})})
        },active?'primary queueItem':'outline queueItem')
        const stateEl=active?h('span','queueItemState'):null
        b.append(h('span','queueItemName',y.name))
        if(stateEl)b.append(stateEl)
        if(active){
         b.setAttribute('aria-current','true')
         activeBtn=b;activeStateEl=stateEl;activeIdx=i
        }else{
         b.setAttribute('aria-label',`${i+1} / ${songs.length} · ${y.name}`)
        }
        listEl.append(b)
       })
       refreshPubActive()
       syncPubQueue=refreshPubActive
       q.addEventListener('close',()=>{if(openPubQueueDlg===q)openPubQueueDlg=null;if(syncPubQueue===refreshPubActive)syncPubQueue=null},{once:true})
       const focusTarget=activeBtn as HTMLButtonElement|null
       if(focusTarget){
        focusTarget.scrollIntoView({block:'nearest'})
        focusTarget.focus({preventScroll:true})
       }
      },'outline'))
      const onPublicEnded=()=>{
       if(mediaCleaned||liveViewCtrl.signal.aborted||!player.ended||songs.length<2||!sameShare())return
       const idx=songs.indexOf(cur)
       if(idx<0)return
       const next=songs[(idx+1)%songs.length]
       if(!d.open){
        if(!pubMini?.bar.isConnected||!pubMini.bar.contains(player))return
        // Keep the mini player mounted and leave the share's browsing history alone.
        player.onended=null
        disposeMedia()
        body.replaceChildren()
        playbackTools.replaceChildren()
        resetTouch()
        cur=next
        player.setAttribute('aria-label',cur.name)
        pubMini.titleEl.textContent=pubMini.titleEl.title=cur.name
        pubMini.liveEl.textContent=cur.name
        syncPubMini()
        if(h2){h2.textContent=headingFor(cur);h2.title=cur.name}
        viewerLive.textContent=announceFor(cur)
        syncFileBounds()
        player.playbackRate=player.defaultPlaybackRate
        disposeMedia=bindPlayback(cur)
        player.onended=onPublicEnded
        return
       }
       if(!body.contains(player))return
       const openDialogs=document.querySelectorAll('dialog[open]')
       if(openDialogs[openDialogs.length-1]!==d)return
       detachPubState();cleanupMedia();liveViewCtrl.abort();stepping=true;d.dataset.customFocus='1';d.close()
       preview(next,all,publicPath,previewOnly,onAuthLost,offInfo,{onExit:navOpts?.onExit,initialFocus:'key',opener:origOpener,openedHash,openedRouteKey,...(publicSessionId?{publicSessionId}:{}),...(trackHistory&&(!managePublicHistory||historyCommitted)?{historyToken:myHistoryToken,historyPushed}:{})})
      }
      player.onended=onPublicEnded
      onDialogExitClose=()=>{if(body.contains(player)){detachPubState();cleanupMedia();player.pause()}}
     }else{
      onDialogExitClose=()=>{if(body.contains(player)){cleanupMedia();player.pause()}}
     }
    }
   }else if(kind==='pdf'||kind==='office')documentView(body,d,x,src('preview'),{isOffice:kind==='office',isPublic:!!publicPath,previewOnly,officePreview:offInfo,onDownload:previewOnly?undefined:()=>download(src('download'),x.name),onAuthLost,signal:liveViewCtrl.signal,tools:kind==='pdf'&&!publicPath?tools:undefined})
   else if(kind==='text'){
    const textPath=src('preview')
    textView(body,tools,textPath,x.name,{
     previewOnly,
     isPublic:!!publicPath,
     onAuthLost,
     signal:liveViewCtrl.signal,
     allowCopyAll,
     copyFullPath:copyPathFor(textPath),
     isCopyAuthorized:isCopyAuth,
     ...(isSVG?{notice:'SVG 仅按纯文本源码预览，不会作为可执行文档渲染。|SVG is previewed strictly as plain text source and is never executed.|SVG は安全のためプレーンテキストとしてのみ表示され、実行されません。'}:{})
    })
   }
    else if(isZip)archiveView(body,src,{readOnly:!!publicPath||previewOnly,previewOnly,isPublic:!!publicPath,onAuthLost,signal:liveViewCtrl.signal})
    if(fromRetry&&d.open&&!liveAccessLost){
     const openDialogs=document.querySelectorAll('dialog[open]')
     const active=document.activeElement
     if(openDialogs[openDialogs.length-1]===d&&(!active||active===document.body||!active.isConnected||active===d)){
      const nextFocus=body.querySelector<HTMLElement>('video,audio,iframe,input:not(:disabled),select:not(:disabled),button:not(:disabled)')||d.querySelector<HTMLElement>('button:not(:disabled)')
      nextFocus?.focus({preventScroll:true})
     }
    }
   },e=>{
    if(readersMounted||myLoadSeq!==readersLoadSeq||!d.open||liveAccessLost||liveViewCtrl.signal.aborted)return
    const errEl=h('div','error',message(e))
    errEl.role='alert'
    const retryBtn=btn(retry,()=>loadReaders(true),'primary')
    const reloadBtn=btn(refreshPageLabel,()=>location.reload(),'outline')
    body.replaceChildren(errEl,row(retryBtn,reloadBtn))
    const openDialogs=document.querySelectorAll('dialog[open]')
    const active=document.activeElement
    if(openDialogs[openDialogs.length-1]===d&&(!active||active===document.body||!active.isConnected||active===d||body.contains(active))){
     retryBtn.focus({preventScroll:true})
    }
   })
  }
  loadReaders(false)
 }else if(kind==='zip')error(publicPath&&previewOnly
  ?'此格式的压缩包无法在线预览，此分享也未开放下载。请联系分享者单独分享所需文件。|This archive format can’t be previewed online. Downloads are disabled for this share. Ask the sender for the individual files you need.|この形式の圧縮ファイルはオンラインでプレビューできず、この共有ではダウンロードもできません。必要なファイルを個別に共有するよう、共有元に依頼してください。'
  :'暂仅支持在线预览 ZIP 压缩包目录，其他归档格式请下载查看。|Only ZIP directory preview is supported online; please download other archive formats to view.|オンラインでのディレクトリ閲覧は ZIP のみ対応しています。他の圧縮形式はダウンロードしてご確認ください。')
 else error()
}

function normalizePolicy(p?:Data):LinkPolicy{
 const src=p||state.user?.linkPolicy
 const def=Math.max(1,Number(src?.defaultDays||7))
 const max=Math.max(def,Number(src?.maxDays||90))
 const rem=typeof src?.remindDays==='number'&&Number.isFinite(src.remindDays)?Math.max(0,Math.trunc(src.remindDays)):1
 const sources=src?.sources&&typeof src.sources==='object'?src.sources as LinkPolicy['sources']:undefined
 return {allowCreate:src?.allowCreate!==false,defaultDays:def,maxDays:max,allowPermanent:!!src?.allowPermanent,remindDays:rem,roleException:!!src?.roleException,userException:!!src?.userException,sources}
}
function linkCreateDisabledMessage(scope?:string){
 if(scope==='user'){
  return t('管理员已限制你的账号新建公开分享链接。已有分享链接仍可查看、复制、编辑或撤销，站内文件夹共享不受影响。|Your account is currently restricted from creating new public share links. Existing links can still be viewed, copied, edited, or revoked, and in-site folder sharing is unaffected.|このアカウントでは公開共有リンクの新規作成が制限されています。既存リンクの確認・コピー・編集・失効や、ユーザーとのフォルダ共有には影響しません。')
 }
 return t('管理员已暂停全站新建公开分享链接。已有分享链接仍可查看、复制、编辑或撤销，站内文件夹共享不受影响。|Creating new public share links is currently paused site-wide. Existing links can still be viewed, copied, edited, or revoked, and in-site folder sharing is unaffected.|サイト全体で公開共有リンクの新規作成が一時停止されています。既存リンクの確認・コピー・編集・失効や、ユーザーとのフォルダ共有には影響しません。')
}
function toLocalInputValue(dt:Date):string{
 const pad=(n:number)=>String(n).padStart(2,'0')
 return `${dt.getFullYear()}-${pad(dt.getMonth()+1)}-${pad(dt.getDate())}T${pad(dt.getHours())}:${pad(dt.getMinutes())}`
}
function policyHintText(pol:LinkPolicy):string{
 const permZh=pol.allowPermanent?'支持永久链接':'未开启永久链接'
 const permEn=pol.allowPermanent?'permanent links allowed':'permanent links disabled'
 const permJa=pol.allowPermanent?'無期限リンク可':'無期限リンク不可'
 const exZh=pol.userException?'，已应用单用户例外':pol.roleException?'，已应用角色例外':''
 const exEn=pol.userException?', per-user exception applied':pol.roleException?', role exception applied':''
 const exJa=pol.userException?'・個別例外適用中':pol.roleException?'・権限別例外適用中':''
 return `生效策略：默认 ${pol.defaultDays} 天，最长 ${pol.maxDays} 天（${permZh}${exZh}）|Effective policy: default ${pol.defaultDays}d, max ${pol.maxDays}d (${permEn}${exEn})|適用ルール：既定 ${pol.defaultDays}日・最大 ${pol.maxDays}日（${permJa}${exJa}）`
}
function buildExpiryPicker(pol:LinkPolicy,opts?:{mode:'create'|'edit';currentExpiresAt?:string}){
 const mode=opts?.mode||'create'
 const choices:Data={}
 if(mode==='edit'){
  choices.keep=opts?.currentExpiresAt?'保持当前到期时间|Keep current expiry|現在の有効期限を維持':'保持永久有效|Keep no expiry|無期限を維持'
 }else{
  choices.default=`默认（${pol.defaultDays} 天）|Default (${pol.defaultDays} days)|既定（${pol.defaultDays}日）`
 }
 for(const d of [1,7,30]){
  if(d<=pol.maxDays)choices['d'+d]=`${d} 天|${d} day${d>1?'s':''}|${d}日`
 }
 choices.custom='自定义时间|Custom date & time|カスタム日時'
 if(pol.allowPermanent)choices.permanent='永久有效|No expiry|無期限'
 const preset=select('expiryPreset',choices,mode==='edit'?'keep':'default')
 const dtInput=input('customExpiresAt','datetime-local')
 const customWrap=field(labels.expiresAt,dtInput)
 const syncCustom=()=>{
  const show=preset.value==='custom'
  customWrap.hidden=!show
  dtInput.disabled=!show
  if(show){
   const now=new Date()
   const maxDt=new Date(now.getTime()+pol.maxDays*86400000)
   dtInput.min=toLocalInputValue(new Date(now.getTime()+60000))
   dtInput.max=toLocalInputValue(maxDt)
   if(!dtInput.value){
    const defDt=opts?.currentExpiresAt&&Date.parse(opts.currentExpiresAt)>now.getTime()?new Date(Math.min(Date.parse(opts.currentExpiresAt),maxDt.getTime())):new Date(now.getTime()+Math.min(pol.defaultDays,pol.maxDays)*86400000)
    dtInput.value=toLocalInputValue(defDt)
   }
  }
 }
 preset.onchange=syncCustom
 syncCustom()
 return {
  el:div(field('有效期|Lifetime|有効期限',preset),customWrap,hint(policyHintText(pol))),
  preset,
  dtInput,syncCustom,
  summary(){
   const v=preset.value,l=lang()
   if(v==='keep')return opts?.currentExpiresAt?(l==='en'?`expires ${date(opts.currentExpiresAt)}`:l==='ja'?`${date(opts.currentExpiresAt)} まで`:`${date(opts.currentExpiresAt)} 失效`):t('永久有效|no expiry|無期限')
   if(v==='default')return l==='en'?`expires in ${pol.defaultDays} day(s)`:l==='ja'?`${pol.defaultDays} 日後に失効`:`${pol.defaultDays} 天后失效`
   if(v==='permanent')return t('永久有效|no expiry|無期限')
   if(v.startsWith('d')){const n=Number(v.slice(1));return l==='en'?`expires in ${n} day(s)`:l==='ja'?`${n} 日後に失効`:`${n} 天后失效`}
   return dtInput.value?(l==='en'?`expires ${date(new Date(dtInput.value).toISOString())}`:l==='ja'?`${date(new Date(dtInput.value).toISOString())} まで`:`${date(new Date(dtInput.value).toISOString())} 失效`):t('自定义到期时间|custom expiry|カスタム期限')
  },
  apply(target:Data){
   const v=preset.value
   if(v==='keep'||v==='default')return
   if(v==='permanent'){
    if(!pol.allowPermanent)throw Error(t('站点未开放永久链接|Permanent links are disabled|無期限リンクは許可されていません'))
    target.permanent=true
    return
   }
   if(v.startsWith('d')){
    const days=Number(v.slice(1))
    target.expiresAt=new Date(Date.now()+days*86400000).toISOString()
    target.permanent=false
    return
   }
   if(v==='custom'){
    const ms=Date.parse(dtInput.value)
    if(!Number.isFinite(ms)||ms<=Date.now())throw Error(t('请选择晚于当前时间的到期时间|Choose an expiry time in the future|現在より後の日時を指定してください'))
    if(ms>Date.now()+pol.maxDays*86400000)throw Error(t(`到期时间不能超过 ${pol.maxDays} 天|Expiry cannot exceed ${pol.maxDays} days|有効期限は最大 ${pol.maxDays} 日までです`))
    target.expiresAt=new Date(ms).toISOString()
    target.permanent=false
   }
  }
 }
}
function bindPreviewDirectExclusion(isFile:boolean,initPreview=false,initDirect=false){
 const previewCb=input('previewOnly','checkbox',initPreview)
 const directCb=isFile?input('direct','checkbox',initDirect&&!initPreview):null
 const sync=(changed?:'preview'|'direct')=>{
  if(changed==='preview'&&previewCb.checked&&directCb)directCb.checked=false
  if(changed==='direct'&&directCb?.checked)previewCb.checked=false
  if(directCb){
   directCb.disabled=previewCb.checked
   previewCb.disabled=directCb.checked
  }
 }
 previewCb.onchange=()=>sync('preview')
 if(directCb)directCb.onchange=()=>sync('direct')
 sync()
 const controls=div(
  field('仅预览|Preview only|プレビューのみ',previewCb),
  directCb&&field('直链|Direct link|直接リンク',directCb),
  hint(isFile?'仅预览仅隐藏下载按钮（无法阻止截图或录屏），且与直链互斥。|Preview-only hides download controls (cannot block screenshots) and cannot be combined with direct links.|プレビューのみはダウンロードを非表示にし（画面撮影は防げません）、直接リンクと併用できません。':'仅预览仅隐藏下载按钮（无法阻止截图或录屏）；文件夹不支持直链。|Preview-only hides download controls (cannot block screenshots); folders do not support direct links.|プレビューのみはダウンロードを非表示にします（画面撮影は防げません）。フォルダは直接リンク非対応です。')
 )
 return {el:controls,previewCb,directCb}
}
function linkState(r:Data):'active'|'soon'|'expired'|'exhausted'|'revoked'{
 if(r.revokedAt)return 'revoked'
 if(r.exhausted||(Number(r.maxDownloads||0)>0&&Number(r.downloads||0)>=Number(r.maxDownloads)))return 'exhausted'
 if(r.expired||(r.expiresAt&&Date.parse(r.expiresAt)<=Date.now()))return 'expired'
 if(r.expiresAt&&Date.parse(r.expiresAt)-Date.now()<86400000*3)return 'soon'
 return 'active'
}
function linkStatusBadge(st:ReturnType<typeof linkState>){
 const map:Record<typeof st,[string,string]>={
  active:['生效中|Active|有効','stateTag'],
  soon:['即将过期|Expiring soon|期限間近','stateTag warn'],
  expired:['已过期|Expired|期限切れ','stateTag bad'],
  exhausted:['次数已用尽|Limit reached|上限到達','stateTag bad'],
  revoked:['已撤销|Revoked|失効済み','stateTag bad']
 }
 const [label,cls]=map[st]
 return h('span',cls,t(label))
}
const clipboardUnavailableHint='无法自动写入剪贴板（浏览器拒绝或当前环境不支持），当前链接已保留在下方，请选中后按 Ctrl/Cmd+C 手动复制。|Clipboard write was blocked or unavailable in this browser. The current link is kept below—select it and press Ctrl/Cmd+C to copy manually.|クリップボードへの書き込みが拒否されたか利用できません。下のリンクを選択し、Ctrl/Cmd+C で手動コピーしてください。'
const selectLinkLabel='全选链接|Select link|リンクを選択'
const retryCopyLabel='重试复制|Retry copy|再コピー'
const dismissCopyLabel='隐藏提示|Dismiss|閉じる'
let shareUrlFieldSeq=0
function makeSelectableShareUrlField(url:string,ariaLabel:string,opts?:{initialError?:string}){
 const urlField=h('textarea','qrUrlText')
 urlField.readOnly=true
 urlField.spellcheck=false
 urlField.rows=3
 urlField.value=url
 urlField.setAttribute('aria-label',ariaLabel)
 const alertEl=h('p','envNotice wrap')
 alertEl.id='share-copy-err-'+(++shareUrlFieldSeq)
 alertEl.setAttribute('role','alert')
 if(opts?.initialError){
  alertEl.textContent=opts.initialError
  alertEl.hidden=false
  urlField.setAttribute('aria-describedby',alertEl.id)
 }else{
  alertEl.hidden=true
 }
 const selectBtn=btn(selectLinkLabel,()=>{urlField.focus({preventScroll:true});urlField.select()},'outline')
 const showCopyFailed=(msg?:string)=>{
  const text=msg||t(clipboardUnavailableHint)
  const sameVisible=!alertEl.hidden&&alertEl.textContent===text
  alertEl.hidden=false
  urlField.setAttribute('aria-describedby',alertEl.id)
  if(sameVisible){
   alertEl.textContent=''
   queueMicrotask(()=>{if(alertEl.isConnected&&!alertEl.hidden)alertEl.textContent=text})
  }else{
   alertEl.textContent=text
  }
 }
 const clearCopyFailed=()=>{
  alertEl.textContent=''
  alertEl.hidden=true
  urlField.removeAttribute('aria-describedby')
 }
 const clear=()=>{
  urlField.value=''
  clearCopyFailed()
 }
 return {field:urlField,alertEl,selectBtn,showCopyFailed,clearCopyFailed,clear}
}
interface LinkCopySession{
 copyLink:(linkId:string,which:'web'|'direct',slot:HTMLElement,triggerBtn:HTMLButtonElement,itemLabel?:string,onInvalidated?:()=>void)=>Promise<void>
 cancel:()=>void
}
function createLinkCopySession(parentSignal?:AbortSignal):LinkCopySession{
 let seq=0
 let activeCtrl:AbortController|null=null
 let clearActiveFallback:(()=>void)|null=null
 const clearFallback=()=>{clearActiveFallback?.();clearActiveFallback=null}
 const cancel=()=>{
  seq++
  activeCtrl?.abort()
  activeCtrl=null
  clearFallback()
 }
 parentSignal?.addEventListener('abort',cancel,{once:true})
 return {
  cancel,
  async copyLink(linkId:string,which:'web'|'direct',slot:HTMLElement,triggerBtn:HTMLButtonElement,itemLabel?:string,onInvalidated?:()=>void){
   if(parentSignal?.aborted||!slot.isConnected)return
   const mySeq=++seq
   activeCtrl?.abort()
   clearFallback()
   const ctrl=new AbortController()
   activeCtrl=ctrl
   const isStillActive=()=>mySeq===seq&&!ctrl.signal.aborted&&!parentSignal?.aborted&&slot.isConnected
   const okText=which==='direct'?'已复制直链|Direct link copied|直接リンクをコピーしました':'已复制网页链接|Share link copied|共有リンクをコピーしました'
   const typeLabel=t(which==='direct'?'文件直链|Direct file link|直接リンク':'网页分享链接|Web share link|共有ページリンク')
   try{
    const r=await api('/links/'+id(linkId)+'/copy','POST',{},ctrl.signal)
    if(!isStillActive())return
    const raw=which==='direct'?r.directUrl:r.url
    if(!raw){
     toast(t('该链接当前不可用此类型地址，请刷新后重试。|This URL type is not available for this link. Refresh and retry.|この種類のURLは利用できません。更新してください。'),true)
     onInvalidated?.()
     return
    }
    const targetUrl=localURL(raw)
    const copied=await copyStrict(targetUrl,okText,true,undefined,{signal:ctrl.signal,isActive:isStillActive})
    if(copied||!isStillActive())return
    const fieldAria=itemLabel?`${typeLabel}：${itemLabel}`:typeLabel
    const urlField=makeSelectableShareUrlField(targetUrl,fieldAria,{initialError:t(clipboardUnavailableHint)})
    let panel:HTMLElement|null=null
    const closeFallback=(refocusTrigger:boolean)=>{
     urlField.clear()
     slot.replaceChildren()
     slot.hidden=true
     if(clearActiveFallback===wipeOnly)clearActiveFallback=null
     if(refocusTrigger&&!parentSignal?.aborted&&triggerBtn.isConnected&&!triggerBtn.disabled){
      const openDialogs=document.querySelectorAll('dialog[open]')
      const topDialog=openDialogs[openDialogs.length-1]||null
      if(!topDialog||topDialog.contains(triggerBtn))triggerBtn.focus({preventScroll:true})
     }
    }
    const wipeOnly=()=>closeFallback(false)
    const retryBtn:HTMLButtonElement=btn(retryCopyLabel,async()=>{
     const retryActive=()=>mySeq===seq&&!ctrl.signal.aborted&&!parentSignal?.aborted&&Boolean(panel?.isConnected)
     if(!retryActive())return
     const wasOnRetry=document.activeElement===retryBtn
     const ok=await copyStrict(targetUrl,okText,true,undefined,{signal:ctrl.signal,isActive:retryActive})
     if(!retryActive())return
     if(ok){
      const shouldRefocus=wasOnRetry&&(document.activeElement===retryBtn||document.activeElement===document.body||document.activeElement===null)
      closeFallback(shouldRefocus)
     }else{
      urlField.showCopyFailed()
     }
    },'outline')
    const dismissBtn=btn(dismissCopyLabel,()=>closeFallback(true),'outline')
    const headLabel=itemLabel?`${typeLabel} · ${itemLabel}`:typeLabel
    panel=h('div','stack qrUrlRow',h('small','muted wrap',headLabel),urlField.alertEl,urlField.field,row(urlField.selectBtn,retryBtn,dismissBtn))
    slot.replaceChildren(panel)
    slot.hidden=false
    clearActiveFallback=wipeOnly
   }catch(e){
    if(!isStillActive()||(e instanceof DOMException&&e.name==='AbortError'))return
    if(e instanceof ApiError&&(e.status===410||e.status===404||e.status===422||['gone','limit','link_unrecoverable'].includes(e.code))){
     const text=e.code==='link_unrecoverable'
      ?'无法取回原链接（密文缺失或不可恢复），如需分享请重新创建链接。|Original link cannot be recovered. Create a new share link.|元のリンクを取得できません。新しく共有リンクを作成してください。'
      :e.code==='limit'
      ?'分享访问次数已用尽，当前不可复制（提高上限后可继续复制）。|Share access limit reached. Raise the limit to copy the link.|アクセス上限に達しているためコピーできません（上限を引き上げると再開できます）。'
      :'链接已失效、已过期或已撤销，无法复制。|Link is expired, revoked, or unavailable and cannot be copied.|リンクは期限切れまたは失効済みのためコピーできません。'
     toast(t(text),true)
     onInvalidated?.()
     return
    }
    toast(t('暂时无法取回链接，请稍后重试。|Temporarily unable to retrieve the link. Please retry later.|一時的にリンクを取得できません。後で再試行してください。'),true)
   }
  }
 }
}
type LinkNoteGuard={
 note:HTMLTextAreaElement
 state:()=>'clean'|'pending'|'blocked'
 flush:()=>void
}
function linkRuleEditor(r:Data,pol:LinkPolicy,signal:AbortSignal,isCurrent:()=>boolean,revokeBtn:HTMLButtonElement|null,onSaved:()=>void,onUnavailable:(missing:boolean,ruleFocused:boolean,keepDraft:boolean)=>void,changed:()=>void){
 const lid=String(r.id)
 const summaryText=h('span')
 summaryText.setAttribute('aria-live','polite')
 const saving=h('span','',t('正在保存… |Saving… |保存中… '))
 saving.setAttribute('aria-hidden','true')
 const summary=h('p','summaryNote wrap',saving,summaryText)
 const pw=input('newPassword','password')
 const clear=input('clearPassword','checkbox')
 const clearLabel=field('清除密码，允许无密码访问|Remove password and allow access without it|パスワードを解除して閲覧を許可',clear)
 const pwState=h('small','wrap')
 const savePassword='保存密码|Save password|パスワードを保存'
 const show=btn('显示|Show|表示',()=>{
  pw.type=pw.type==='password'?'text':'password'
  show.textContent=t(pw.type==='password'?'显示|Show|表示':'隐藏|Hide|非表示')
 },'outline')
 const generate=btn('生成新密码|Generate password|パスワードを生成',()=>{
  const chars='ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_'
  const bytes=crypto.getRandomValues(new Uint8Array(16))
  pw.value=Array.from(bytes,n=>chars[n%chars.length]).join('')
  passwordRow.set('')
  pw.type='text'
  show.textContent=t('隐藏|Hide|非表示')
  pw.focus()
  pw.select()
 },'outline')
 const resetPassword=()=>{
  pw.value=''
  pw.type='password'
  show.textContent=t('显示|Show|表示')
  clear.checked=false
  submitPassword.textContent=t(savePassword)
  pw.disabled=show.disabled=generate.disabled=false
 }
 clear.onchange=()=>{
  passwordRow.set('')
  submitPassword.textContent=t(clear.checked?'确认清除密码|Confirm password removal|パスワードの解除を確定':savePassword)
  if(clear.checked){
   pw.value=''
   pw.type='password'
   show.textContent=t('显示|Show|表示')
  }
  pw.disabled=show.disabled=generate.disabled=clear.checked
 }
 const opts={mode:'edit' as const,currentExpiresAt:r.expiresAt||''}
 const expiry=buildExpiryPicker(pol,opts)
 const allow=input('allowDownload','checkbox',!r.previewOnly)
 const direct=r.kind==='file'?input('direct','checkbox',!!r.direct):null
 const directHint=hint('请先关闭直链，再关闭下载。|Turn off the direct link before disabling downloads.|ダウンロードを禁止するには、先に直接リンクをオフにしてください。')
 const downloadHint=direct&&hint('请先允许下载，再开启直链。|Allow downloads before enabling a direct link.|直接リンクを有効にするには、先にダウンロードを許可してください。')
 const cap=input('maxDownloads','number',r.maxDownloads??0)
 cap.max='100000'
 cap.step='1'
 const note=h('textarea')
 note.name='note'
 note.rows=3
 note.value=r.note||''
 const noteCount=h('small')
 const savedNote=()=>String(r.note||'').replace(/\r\n?/g,'\n')
 const previewHint=hint('仅预览只隐藏下载入口，无法阻止截图或录屏。|Preview only hides download controls. It cannot prevent screenshots or screen recording.|プレビューのみでも画面撮影や録画は防げません。')
 const savingLabel='正在保存…|Saving…|保存中…'
 const feedback=()=>{
  const progress=h('progress')
  progress.hidden=true
  progress.style.width='16px'
  progress.setAttribute('aria-hidden','true')
  const status=h('small','wrap')
  status.setAttribute('role','status')
  status.tabIndex=-1
  let retryAction:(()=>void)|undefined
  const again=btn(retry,()=>retryAction?.(),'outline')
  again.hidden=true
  let timer=0
  const set=(text:string,repeat?:()=>void,saved=false)=>{
   clearTimeout(timer)
   progress.hidden=text!==savingLabel
   status.className=text&&!saved&&text!==savingLabel?'error wrap':'wrap'
   status.textContent=t(text)
   retryAction=repeat
   again.hidden=!repeat
   if(saved)timer=window.setTimeout(()=>{if(valid())status.textContent=''},1500)
  }
  return {el:row(progress,status,again),status,again,set}
 }
 const passwordRow=feedback(),expiryRow=feedback(),downloadRow=feedback()
 const noteRow=feedback(),capRow=feedback(),directRow=feedback()
 let noteTimer=0,composing=false
 let noteDirty=false,noteDue=false,missingLink=false
 let failedNote:string|undefined
 const unconfirmed=new Set<string>()
 const noteUnconfirmed=()=>note.value===''
  ?'无法确认备注是否已清空。请重新打开分享核对。|Could not confirm that the note was cleared. Reopen sharing to check.|メモの消去を確認できません。共有を開き直して確認してください。'
  :'备注是否已保存尚未确认。草稿已保留，可选中复制后重新打开分享核对。|Save not confirmed. Select and copy the draft before reopening sharing to check.|メモの保存結果を確認できません。下書きを選択してコピーし、共有を開き直して確認してください。'
 const paused=()=>missingLink||failedNote===note.value||unconfirmed.has(note.value)
 let noteFlight:Promise<void>|undefined
 let press:Promise<void>|undefined
 const cancelNote=()=>{
  clearTimeout(noteTimer)
  noteDirty=noteDue=false
 }
 const countNote=()=>{noteCount.textContent=countUnicodeChars(note.value)+'/500'}
 const scheduleNote=(delay:number)=>{
  clearTimeout(noteTimer)
  noteDue=false
  if(!noteDirty||composing||paused()||!valid())return
  if(countUnicodeChars(note.value)>500){
   noteRow.set('备注不能超过 500 个字符。|Use at most 500 characters for the note.|メモは500文字以内で入力してください。')
   return
  }
  noteTimer=window.setTimeout(()=>{noteDue=true;flushNote()},delay)
 }
 const editNote=()=>{
  if(!valid()||missingLink)return
  if(failedNote!==note.value)failedNote=undefined
  noteDirty=true
  if(unconfirmed.has(note.value))noteRow.set(noteUnconfirmed())
  else if(failedNote===undefined)noteRow.set('')
  countNote()
  scheduleNote(document.activeElement===note?800:0)
  changed()
 }
 note.addEventListener('compositionstart',()=>{
  composing=true
  cancelNote()
  changed()
 })
 note.addEventListener('compositionend',()=>{
  composing=false
  if(missingLink)countNote()
  else editNote()
 })
 note.addEventListener('input',ev=>{
  if(missingLink){countNote();return}
  if((ev as InputEvent).isComposing)composing=true
  editNote()
 })
 // A pointer press blurs the note before click. Keep the target in place through release.
 const holdForClick=(ev:PointerEvent)=>{
  if(press||document.activeElement!==note||!ev.isPrimary||ev.button!==0)return
  if(!(ev.target instanceof Element)||!ev.target.closest('button,label.check'))return
  press=new Promise<void>(resolve=>{
   const ctrl=new AbortController()
   const finish=()=>{
    ctrl.abort()
    signal.removeEventListener('abort',finish)
    window.setTimeout(()=>{press=undefined;resolve();flushNote();changed()},0)
   }
   const release=(e:PointerEvent)=>{if(e.pointerId===ev.pointerId)finish()}
   window.addEventListener('pointerup',release,{capture:true,signal:ctrl.signal})
   window.addEventListener('pointercancel',release,{capture:true,signal:ctrl.signal})
   window.addEventListener('pointerdown',finish,{capture:true,signal:ctrl.signal})
   window.addEventListener('blur',finish,{signal:ctrl.signal})
   signal.addEventListener('abort',finish,{once:true})
  })
 }
 note.onfocus=()=>note.closest('dialog')?.addEventListener('pointerdown',holdForClick,{capture:true,signal})
 note.onblur=()=>{
  note.closest('dialog')?.removeEventListener('pointerdown',holdForClick,true)
  scheduleNote(0)
 }
 signal.addEventListener('abort',cancelNote,{once:true})
 const saveCap=btn('保存访问次数上限|Save access limit|アクセス上限を保存',()=>{
  const n=cap.valueAsNumber
  if(!Number.isSafeInteger(n)||n<0||n>100000){
   capRow.set(shareAccessLimitError)
   cap.focus()
   return
  }
  if(n!==Number(r.maxDownloads))void persist(capRow,{maxDownloads:n},cap)
 },'outline')
 const syncCap=()=>{saveCap.disabled=cap.valueAsNumber===Number(r.maxDownloads)}
 cap.oninput=()=>{capRow.set('');syncCap()}
 pw.oninput=()=>passwordRow.set('')
 const submitPassword:HTMLButtonElement=btn(savePassword,()=>{
  if(!clear.checked&&(countUnicodeChars(pw.value)<4||countUnicodeChars(pw.value)>64)){
   passwordRow.set('请输入 4–64 个字符的密码。|Enter a password of 4–64 characters.|パスワードは4〜64文字で入力してください。')
   pw.focus()
   return
  }
  void persist(passwordRow,clear.checked?{clearPassword:true}:{password:pw.value},submitPassword)
 },'outline')
 const applyTime=btn('确定时间|Apply date and time|日時を確定',()=>saveExpiry(),'outline')
 applyTime.hidden=true
 const rules=div(summary,
  pwState,field('新访问密码（4–64 个字符）|New access password (4–64 characters)|新しいパスワード（4〜64文字）',pw),
  row(show,generate),clearLabel,row(submitPassword,passwordRow.el),
  expiry.el,row(applyTime,expiryRow.el),
  row(field('允许下载|Allow downloads|ダウンロードを許可',allow),downloadRow.el),directHint,previewHint,
  direct&&row(field('直链|Direct link|直接リンク',direct),directRow.el),downloadHint,
  field('访问次数上限（0 表示不限）|Access limit (0 for unlimited)|アクセス上限（0 は無制限）',cap),row(saveCap,capRow.el))
 const selectNote=btn('选中备注|Select note|メモを選択',()=>{note.focus();note.select()},'outline')
 const editor=div(rules,field(labels.note,note),row(noteCount,selectNote,noteRow.el))
 const unsaved=()=>composing||!!noteFlight||unconfirmed.size>0||failedNote!==undefined||note.value!==savedNote()
 const retireRules=(missing:boolean)=>{
  // A 410 for access rules does not prevent a separate note PATCH.
  const keepDraft=missing&&unsaved()
  if(missing){
   missingLink=true
   cancelNote()
   note.readOnly=true
   if(keepDraft){
    failedNote=note.value
    noteRow.set(unconfirmed.has(note.value)?noteUnconfirmed():
     '备注草稿已保留，请复制后核对链接状态。|Draft retained. Copy it and check the link status.|下書きを保持しています。コピーしてリンクの状態を確認してください。')
   }
  }
  resetPassword()
  onUnavailable(missing,rules.contains(document.activeElement),keepDraft)
  rules.hidden=true
 }
 const resetExpiry=()=>{
  opts.currentExpiresAt=r.expiresAt||''
  expiry.preset.options[0].text=t(r.expiresAt?'保持当前到期时间|Keep current expiry|現在の有効期限を維持':'保持永久有效|Keep no expiry|無期限を維持')
  expiry.preset.value='keep'
  expiry.dtInput.value=''
  expiry.syncCustom()
  applyTime.hidden=true
 }
 const describe=(pending?:Data)=>{
  const expires=pending?.permanent?'':pending?.expiresAt??r.expiresAt
  const previewOnly=pending?.previewOnly??r.previewOnly
  previewHint.hidden=!previewOnly
  saving.hidden=!pending
  const text=describeRuleSummary({
   hasPassword:pending?.clearPassword?false:!!(pending?.password||r.protected),
   previewOnly,direct:pending?.direct??!!r.direct,cap:Number(pending?.maxDownloads??r.maxDownloads??0),
   expiryText:expires?t(`${date(expires)} 失效|expires ${date(expires)}|${date(expires)} まで`):t('永久有效|no expiry|無期限')
  })
  if(summaryText.textContent!==text)summaryText.textContent=text
 }
 const sync=()=>{
  pwState.textContent=t(r.protected?'已设置密码。更换后，原密码和已解锁的访问凭证将失效。|Password set. Changing it invalidates the old password and existing unlocks.|設定済みです。変更すると以前のパスワードと認証済みのアクセスが無効になります。':'未设置密码。|No password set.|パスワード未設定です。')
  clearLabel.hidden=!r.protected
  if(!r.protected&&clear.checked)resetPassword()
  allow.checked=!r.previewOnly
  allow.disabled=!!r.direct
  directHint.hidden=!r.direct
  if(direct&&downloadHint){
   downloadHint.hidden=!r.previewOnly
   direct.checked=!!r.direct
   direct.disabled=!!r.previewOnly
   if(direct.disabled)directRow.set('')
  }
  if(allow.disabled)downloadRow.set('')
  countNote()
  syncCap()
  describe()
 }
 let busy=false
 const valid=()=>!signal.aborted&&isCurrent()&&editor.isConnected&&String(r.id)===lid
 async function patchRule(change:Data){
  const result=await api('/links/'+id(lid),'PATCH',change,signal)
  if(result.id!==lid||result.fileId!==r.fileId||result.ownerId!==r.ownerId||
     typeof result.protected!=='boolean'||typeof result.previewOnly!=='boolean'||typeof result.direct!=='boolean'||
     typeof result.note!=='string'||!Number.isSafeInteger(result.maxDownloads))throw Error()
  return result
 }
 const unavailable=(e:unknown)=>{
  if(!(e instanceof ApiError)||!((e.status===404&&e.code==='not_found')||(e.status===410&&e.code==='gone')))return false
  retireRules(e.status===404)
  return true
 }
 const uncertainSave=(e:unknown)=>!(e instanceof ApiError)||e.status===408||e.status>=500
 const saveError=(e:unknown)=>uncertainSave(e)
  ?t('无法确认是否已保存。当前显示上次确认的设置，请重新打开分享核对。|Save not confirmed. Showing the last known settings. Reopen sharing to check.|保存結果を確認できません。前回の設定を表示しています。共有を開き直して確認してください。')
  :t('未保存。|Not saved. |保存できませんでした。')+message(e)
 const mergeLink=(updated:Data)=>{
  // A PATCH returns the entire link. Keep unsaved drafts in other rows.
  if(!noteDirty&&!unsaved()&&note.value!==updated.note)note.value=updated.note
  if(updated.maxDownloads!==r.maxDownloads&&cap.valueAsNumber===Number(r.maxDownloads))cap.value=String(updated.maxDownloads)
  Object.assign(r,updated)
  r.expiresAt=updated.expiresAt||''
  // Notes can still be saved after revocation or trashing. Expiry and caps are reversible.
  if(!rules.hidden&&(r.revokedAt||r.active===false&&!r.expired&&!r.exhausted))retireRules(false)
  onSaved()
 }
 // Serialize full-row responses without disabling the textarea or the next click target.
 function flushNote(){
  if(!noteDue||!noteDirty||composing||press||busy||noteFlight||paused()||!valid())return
  cancelNote()
  if((note.value===savedNote()&&!unconfirmed.size)||countUnicodeChars(note.value)>500)return
  noteFlight=saveNote(note.value).finally(()=>{
   noteFlight=undefined
   if(!valid())return
   flushNote()
   // A rule click queued behind this note still needs the current view.
   if(!busy||unsaved())changed()
  })
 }
 async function saveNote(value:string){
  noteRow.set(savingLabel)
  describe({note:value})
  let updated:Data
  try{
   updated=await patchRule({note:value}).finally(()=>press)
   if(updated.note!==value)throw Error()
  }catch(e){
   if(!valid())return
   const retired=unavailable(e)
   if(missingLink)return
   const unknown=uncertainSave(e)
   if(unknown)unconfirmed.add(value)
   if(note.value===value){
    cancelNote()
    if(!unknown)failedNote=value
    noteRow.set(unknown?noteUnconfirmed():saveError(e),unknown||retired?undefined:()=>{
     if(!valid()||composing||missingLink||failedNote!==value||note.value!==value)return
     if(document.activeElement===noteRow.again)note.focus()
     failedNote=undefined
     noteDirty=noteDue=true
     flushNote()
    })
   }else if(unknown&&countUnicodeChars(note.value)<=500){
    noteRow.set('上一次备注更改的保存结果未确认。已保留当前输入。|The previous note update is unconfirmed. Your current input was kept.|前回のメモの保存結果を確認できません。現在の入力は保持されています。')
   }
   if(!busy)describe()
   return
  }
  if(!valid())return
  if(!unconfirmed.has(note.value))unconfirmed.clear()
  failedNote=undefined
  mergeLink(updated)
  if(!composing&&note.value===value){
   cancelNote()
   noteRow.set('已保存|Saved|保存しました',undefined,true)
  }
  if(!busy)sync()
 }
 async function persist(part:ReturnType<typeof feedback>,change:Data,control:HTMLElement){
  if(busy||!valid()||rules.hidden)return
  if((part===directRow&&direct?.disabled)||(part===downloadRow&&allow.disabled))return
  busy=true
  const changedPassword=part===passwordRow
  const replacing=changedPassword&&r.protected&&!change.clearPassword
  const focused=document.activeElement
  part.set(savingLabel)
  if(focused===part.again||focused===control||focused===applyTime||focused===saveCap)part.status.focus({preventScroll:true})
  const controls=Array.from(rules.querySelectorAll<HTMLInputElement|HTMLButtonElement|HTMLSelectElement>('input:enabled,button:enabled,select:enabled'))
  if(revokeBtn)controls.push(revokeBtn)
  for(const el of controls)el.disabled=true
  describe(change)
  if(changedPassword)pw.value=''
  let updated:Data|undefined
  try{
   if(noteFlight)await noteFlight
   if(!valid()||rules.hidden)return
   updated=await patchRule(change)
  }catch(e){
   if(!valid()||unavailable(e))return
   const text=saveError(e)
   if(uncertainSave(e))part.set(text)
   else if(changedPassword){
    const remove=!!change.clearPassword
    part.set(text+t(remove?' 请重新确认清除密码。| Confirm password removal again.|パスワードの解除を再度確認してください。':' 请重新输入新密码。| Enter the new password again.|新しいパスワードを再入力してください。'),
     ()=>{if(valid())(remove?clear:pw).focus()})
   }else part.set(text,()=>{if(valid())void persist(part,change,control)})
  }finally{
   busy=false
   for(const el of controls)el.disabled=false
   queueMicrotask(()=>{if(valid()){flushNote();changed()}})
  }
  if(!valid())return
  if(updated){
   mergeLink(updated)
   part.set(replacing?'已保存，原密码已失效。|Saved. The old password no longer works.|保存しました。以前のパスワードは無効です。':'已保存|Saved|保存しました',undefined,true)
  }
  if(changedPassword)resetPassword()
  if(part===expiryRow)resetExpiry()
  if(part===capRow)cap.value=String(r.maxDownloads)
  sync()
  if(document.activeElement===part.status)control.focus({preventScroll:true})
 }
 function saveExpiry(){
  if(expiry.preset.value==='keep')return
  const change:Data={}
  try{expiry.apply(change)}catch(e){
   expiryRow.set(message(e))
   expiry.dtInput.focus()
   return
  }
  void persist(expiryRow,change,expiry.preset)
 }
 expiry.preset.addEventListener('change',()=>{
  expiryRow.set('')
  applyTime.hidden=expiry.preset.value!=='custom'
  if(applyTime.hidden)saveExpiry()
 })
 allow.onchange=()=>{void persist(downloadRow,{previewOnly:!allow.checked},allow)}
 if(direct)direct.onchange=()=>{void persist(directRow,{direct:direct.checked},direct)}
 signal.addEventListener('abort',resetPassword,{once:true})
 const guard:LinkNoteGuard={
  note,
  state(){
   if(!valid()||!unsaved())return 'clean'
   if(composing||paused()||countUnicodeChars(note.value)>500)return 'blocked'
   return noteFlight||noteDirty?'pending':'blocked'
  },
  flush(){
   if(!valid()||!noteDirty||composing||paused()||countUnicodeChars(note.value)>500)return
   clearTimeout(noteTimer)
   noteDue=true
   flushNote()
  }
 }
 sync()
 return {editor,guard}
}
function editLinkModal(r:Data,pol:LinkPolicy,onSaved:()=>void){
 const revoked=!!r.revokedAt
 const noteInput=input('note','text',r.note||'')
 const expiry=revoked?null:buildExpiryPicker(pol,{mode:'edit',currentExpiresAt:r.expiresAt||''})
 const capInput=revoked?null:input('maxDownloads','number',Number(r.maxDownloads||0))
 if(capInput){capInput.min='0';capInput.max='100000';capInput.step='1'}
 const excl=revoked?null:bindPreviewDirectExclusion((r.kind||'file')==='file',!!r.previewOnly,!!r.direct)
 const pwInput=revoked?null:input('newPassword','password')
 if(pwInput){
  pwInput.autocomplete='new-password'
  pwInput.placeholder=t(r.protected?'留空保持当前密码（4–64 位）|Leave blank to keep current password (4–64 chars)|空欄で現在のパスワードを維持（4〜64文字）':'留空不设密码（4–64 位）|Leave blank for no password (4–64 chars)|空欄でパスワードなし（4〜64文字）')
 }
 const clearPwCb=!revoked&&r.protected?input('clearPassword','checkbox',false):null
 const summaryEl=!revoked?h('p','summaryNote'):null
 const updateSummary=()=>{
  if(!summaryEl)return
  const rawCap=capInput&&capInput.value!==''?Number(capInput.value):0
  const safeCap=Number.isFinite(rawCap)&&rawCap>0?Math.trunc(rawCap):0
  const hasPassword=clearPwCb?.checked?false:(pwInput&&pwInput.value.length>0?true:Boolean(r.protected))
  summaryEl.textContent=describeRuleSummary({
   hasPassword,
   previewOnly:!!excl?.previewCb.checked,
   direct:!!excl?.directCb?.checked,
   cap:safeCap,
   expiryText:expiry?expiry.summary():''
  })
 }
 if(summaryEl){
  summaryEl.setAttribute('aria-live','polite')
  pwInput?.addEventListener('input',updateSummary)
  capInput?.addEventListener('input',updateSummary)
  expiry?.preset.addEventListener('change',updateSummary)
  expiry?.dtInput.addEventListener('input',updateSummary)
  excl?.previewCb.addEventListener('change',updateSummary)
  excl?.directCb?.addEventListener('change',updateSummary)
 }
 if(clearPwCb&&pwInput){
  clearPwCb.onchange=()=>{
   pwInput.disabled=clearPwCb.checked
   if(clearPwCb.checked)pwInput.value=''
   updateSummary()
  }
 }
 updateSummary()
 const d=modal(editLabel,topErrorForm(save,async v=>{
  const noteStr=String(v.note||'')
  if(countUnicodeChars(noteStr)>500)throw Error(t('备注不能超过 500 个字符|Note cannot exceed 500 characters|メモは500文字以内で入力してください'))
  const payload:Data={note:noteStr}
  if(!revoked){
   if(clearPwCb?.checked){
    payload.clearPassword=true
   }else if(pwInput&&pwInput.value!==''){
    const chars=[...pwInput.value].length
    if(chars<4||chars>64)throw Error(t('分享密码长度需为 4–64 个字符|Share password must be 4–64 characters|共有パスワードは4〜64文字で入力してください'))
    payload.password=pwInput.value
   }
   expiry?.apply(payload)
   if(capInput&&capInput.value!==''){
   const n=Number(capInput.value)
   if(!Number.isSafeInteger(n)||n<0||n>100000)throw Error(t(shareAccessLimitError))
   payload.maxDownloads=n
  }else{
   payload.maxDownloads=0
  }
   payload.previewOnly=!!excl?.previewCb.checked
   if(excl?.directCb)payload.direct=!!excl.directCb.checked
  }
  await patch('/links/'+id(r.id),payload)
  d.close()
  toast(t(done))
  onSaved()
 },
  revoked&&hint('已撤销链接不可恢复或修改规则，仅可修改备注。|Revoked links cannot be re-enabled or changed; only the note can be edited.|失効済みリンクはルール変更できません（メモのみ編集可）。'),
  summaryEl,
  !revoked&&hint(r.protected?'当前已设访问密码；修改或清除密码将立即使已解锁访客重新验证。|Password is currently set; changing or clearing it immediately invalidates existing unlock sessions.|現在パスワード設定済みです。変更・解除すると既存の認証状態は即時無効になります。':'当前未设访问密码；设置新密码后访客须验证密码方可访问。|No password is set; setting one requires visitors to unlock before viewing.|現在パスワード未設定です。設定すると閲覧にパスワードが必要になります。'),
  pwInput&&field(r.protected?'修改访问密码（可选）|Change password (optional)|パスワードを変更（任意）':'设置访问密码（可选）|Set password (optional)|パスワードを設定（任意）',pwInput),
  clearPwCb&&field('清除访问密码（改为无需密码）|Clear password (allow access without password)|パスワードを解除（パスワード不要にする）',clearPwCb),
  field(labels.note,noteInput),
  expiry?.el,
  capInput&&field('访问次数上限（0 表示不限）|Access limit (0 for unlimited)|アクセス上限（0 は無制限）',capInput),
  excl?.el
 ))
}
function openLinkVisitsModal(linkId:string,opts?:{label?:string;signal?:AbortSignal}){
 const parentSignal=opts?.signal
 if(parentSignal?.aborted)return
 const cleanId=String(linkId||'').trim()
 if(!cleanId)return
 for(const prev of Array.from(document.querySelectorAll<HTMLDialogElement>('dialog.linkVisitsDlg[open]'))){
  prev.dataset.customFocus='1'
  prev.close()
 }
 const key='/links/'+id(cleanId),area=div(),geoStatusBox=div()
 const scopeLabel=String(opts?.label||'').trim()
 const scopeNote=h('p','muted wrap',scopeLabel
  ?`${t('当前分享|Current share|対象の共有')}：${scopeLabel} (${cleanId})`
  :`${t('当前分享编号|Current share ID|対象の共有ID')}：${cleanId}`)
 let closed=false
 let listSeq=0
 let listCtrl:AbortController|null=null
 let exportSeq=0
 let exportCtrl:AbortController|null=null
 let exporting=false
 let dlg:HTMLDialogElement|null=null
 const isDead=()=>closed||Boolean(parentSignal?.aborted)||!dlg?.open
 const abortExport=()=>{
  exportSeq++
  exportCtrl?.abort()
  exportCtrl=null
  exporting=false
  exportBtn.disabled=false
  exportBtn.removeAttribute('aria-busy')
 }
 const abortList=()=>{
  listSeq++
  listCtrl?.abort()
  listCtrl=null
 }
 const exportBtn=btn('导出 CSV|Export CSV|CSV出力',async()=>{
  if(isDead()||exporting)return
  abortExport()
  const mySeq=++exportSeq
  const ctrl=new AbortController()
  exportCtrl=ctrl
  exporting=true
  exportBtn.disabled=true
  exportBtn.setAttribute('aria-busy','true')
  try{
   const data=await response(key+'/visits/export','GET',undefined,{},ctrl.signal)
   if(isDead()||ctrl.signal.aborted||mySeq!==exportSeq)return
   const mediaType=(data.headers.get('content-type')||'').split(';')[0].trim().toLowerCase()
   if(data.status!==200||mediaType!=='text/csv'){
    throw Error(t('未收到有效的 CSV 导出文件，未保存响应内容。|Did not receive a valid CSV export file; response was not saved.|有効なCSVファイルを受信できなかったため保存しませんでした。'))
   }
   const blob=await data.blob()
   if(isDead()||ctrl.signal.aborted||mySeq!==exportSeq)return
   if(blob.size===0){
    throw Error(t('收到的 CSV 导出内容为空，未保存文件，请重试。|Received an empty CSV export; nothing was saved. Please retry.|受信したCSVデータが空のため保存しませんでした。再試行してください。'))
   }
   const clRaw=(data.headers.get('content-length')||'').trim()
   if(!data.headers.get('content-encoding')&&/^\d+$/.test(clRaw)&&blob.size<Number(clRaw)){
    throw Error(t('CSV 导出内容不完整（传输中断），未保存文件，请重试。|CSV export was truncated before completion; nothing was saved. Please retry.|CSVデータが途中で途切れたため保存しませんでした。再試行してください。'))
   }
   const headChunk=await blob.slice(0,256).text()
   if(isDead()||ctrl.signal.aborted||mySeq!==exportSeq)return
   const cleanHead=headChunk.replace(/^\uFEFF/,'')
   if(!cleanHead.trim()){
    throw Error(t('收到的 CSV 导出内容为空，未保存文件，请重试。|Received an empty CSV export; nothing was saved. Please retry.|受信したCSVデータが空のため保存しませんでした。再試行してください。'))
   }
   const firstLine=cleanHead.split(/\r?\n/,1)[0]
   if(firstLine!=='id,fileId,fileName,action,ip,agent,createdAt,region'){
    throw Error(t('未收到有效的个人分享访问记录 CSV 表头，未保存响应内容。|Did not receive a valid personal share visits CSV header; response was not saved.|個人共有アクセス記録の有効なCSVヘッダーを受信できなかったため保存しませんでした。'))
   }
   const url=URL.createObjectURL(blob)
   const a=h('a');a.href=url;a.download='link-visits.csv';a.rel='noopener';a.style.display='none'
   document.body.append(a)
   a.click()
   a.remove()
   setTimeout(()=>URL.revokeObjectURL(url),30000)
   toast(t('该分享的访问记录 CSV 已导出（最多 10,000 条）|Share visit CSV exported (up to 10,000 rows)|この共有のアクセス記録 CSV を出力しました（最大 10,000 件）'))
  }catch(e){
   if(isDead()||ctrl.signal.aborted||mySeq!==exportSeq)return
   throw e
  }finally{
   if(exportCtrl===ctrl){
    exportCtrl=null
    exporting=false
    exportBtn.disabled=false
    exportBtn.removeAttribute('aria-busy')
   }
  }
 },'outline')
 const refreshVisits=()=>{
  if(isDead())return
  const mySeq=++listSeq
  listCtrl?.abort()
  const ctrl=new AbortController()
  listCtrl=ctrl
  geoStatusBox.replaceChildren()
  void load(area,async()=>{
   if(isDead()||ctrl.signal.aborted||mySeq!==listSeq)return []
   const r:unknown=await api(key+'/visits','GET',undefined,ctrl.signal)
   if(isDead()||ctrl.signal.aborted||mySeq!==listSeq)return []
   if(!r||typeof r!=='object'||Array.isArray(r)||!Array.isArray((r as Data).items)){
    throw Error(t('访问记录返回格式异常，请稍后重试。|Invalid visit records response. Please retry.|アクセス記録の応答形式が不正です。再試行してください。'))
   }
   const payload=r as Data
   const rawItems:unknown[]=payload.items
   if(rawItems.some(v=>!v||typeof v!=='object'||Array.isArray(v))){
    throw Error(t('访问记录返回格式异常，请稍后重试。|Invalid visit records response. Please retry.|アクセス記録の応答形式が不正です。再試行してください。'))
   }
   const geoObj=payload.geoStatus&&typeof payload.geoStatus==='object'&&!Array.isArray(payload.geoStatus)?payload.geoStatus as Data:null
   const geoValid=Boolean(geoObj&&typeof geoObj.available==='boolean')
   geoStatusBox.replaceChildren(
    !geoValid
     ?h('span','stateTag unknown poolTag','? '+t('地区库状态未知|Region DB status unknown|地域DB状態不明'))
     :geoObj!.available===true
      ?h('span','stateTag poolTag','✓ '+t('已接入离线地区库|Offline GeoIP active|オフライン地域DB有効'))
      :h('span','stateTag unknown poolTag','? '+t('离线地区库：未配置（如实显示未知）|Offline region lookup: not configured (shown as Unknown)|オフライン地域DB：未設定（不明表示）'))
   )
   const a=rawItems as Data[]
   return a.length?a.map(v=>card(facts(v))):[hint(empty)]
  },ctrl.signal)
 }
 dlg=modal('访问记录|Visits|アクセス履歴',
  scopeNote,
  geoStatusBox,
  hint('显示最近最多 200 条记录，CSV 导出支持最多 10,000 条并与界面字段一致（按站点隐私设置保留及截断 IP；站点未配置离线地区库，地区均如实显示为「未知」，绝不联网查询外部定位服务）。|Shows up to 200 latest visits; CSV export includes up to 10,000 rows matching these fields (subject to site retention and IP truncation; offline region lookup is not configured, so region is shown as Unknown without external lookups).|最新200件を表示します。CSV出力は最大1万件で同一項目を出力します（保持期間・IP短縮に準拠。オフライン地域DB未設定のため外部参照せず地域は「不明」と表示されます）。'),
  row(btn('刷新|Refresh|更新',refreshVisits,'outline'),exportBtn),
  area
 )
 dlg.classList.add('linkVisitsDlg')
 dlg.append(row(btn(closeText,()=>dlg?.close(),'end outline')))
 const onParentAbort=()=>{
  closed=true
  abortList()
  abortExport()
  if(dlg?.open)dlg.close()
 }
 parentSignal?.addEventListener('abort',onParentAbort,{once:true})
 dlg.addEventListener('close',()=>{
  parentSignal?.removeEventListener('abort',onParentAbort)
  closed=true
  abortList()
  abortExport()
 },{once:true})
 refreshVisits()
}
async function buildShareQRBlock(webURL:string,opts:{protectedLink:boolean;hasDirect:boolean}){
 const {renderQR}=await lazyChunk(()=>import('./qr'))
 const qrSlot=h('div','qrBox')
 const svg=renderQR(webURL,t('网页分享链接二维码|Web share link QR code|共有ページリンクのQRコード'))
 if(svg){
  qrSlot.append(svg)
 }else{
  qrSlot.classList.add('qrFallback')
  qrSlot.append(h('p','wrap',t('当前网页链接过长，无法生成二维码，请直接复制下方链接。|This web link is too long to encode as a QR code. Copy the link below instead.|URLが長すぎるためQRコードを生成できません。下のリンクをコピーしてください。')))
 }
 const notes=h('div','stack qrNotes',
  hint('二维码仅包含网页分享链接（在本地生成，不经第三方服务）。|QR code encodes the web share link only (generated locally without external services).|QRコードには共有ページURLのみが含まれます（端末内でローカル生成され外部送信されません）。'),
  opts.protectedLink&&h('p','envNotice wrap',t('访问密码不会写入二维码，请另行告知访客。|The share password is NOT embedded in the QR code; share it separately with visitors.|共有パスワードはQRコードに含まれません。訪問者へ別途お伝えください。')),
  opts.hasDirect&&hint('此二维码打开网页分享页，不包含文件直链；如需直链请单独复制直链地址。|This QR code opens the web share page and is separate from the direct file link.|このQRコードは共有ページ用であり、直接リンクとは別です。')
 )
 const el=h('div','stack qrBlock',qrSlot,notes)
 return {el,clear(){qrSlot.replaceChildren()}}
}
const retryQRLabel='重试生成二维码|Retry QR code|QRコードを再生成'
async function mountShareQR(
 qrMount:HTMLElement,
 webURL:string,
 opts:{protectedLink:boolean;hasDirect:boolean},
 isStillActive:()=>boolean,
 onRegisterClear:(fn:(()=>void)|null)=>void,
 alertRole:'alert'|'status'='status',
 onRetrySuccessFocus?:()=>void
):Promise<boolean>{
 if(!isStillActive())return false
 onRegisterClear(null)
 qrMount.replaceChildren(h('p','muted wrap',t('正在本地生成二维码…|Generating QR code locally…|QRコードをローカル生成中…')))
 try{
  const qr=await buildShareQRBlock(webURL,opts)
  if(!isStillActive()){qr.clear();return false}
  onRegisterClear(()=>{qr.clear();qrMount.replaceChildren()})
  qrMount.replaceChildren(qr.el)
  return true
 }catch(err){
  if(!isStillActive())return false
  onRegisterClear(()=>{qrMount.replaceChildren()})
  const chunkErr=isChunkLoadError(err)
  const msgEl=h('p','wrap',t(chunkErr
   ?'二维码模块加载失败（可能已断网或站点已更新）；下方分享链接仍可直接复制或全选，无需重新创建分享。|The QR code module failed to load (you may be offline or the site was updated). The share link below remains ready to copy or select—no need to create a new share.|QRコードモジュールの読み込みに失敗しました（オフラインまたはサイト更新の可能性があります）。下の共有リンクはそのままコピー・選択でき、共有を再作成する必要はありません。'
   :'二维码暂无法生成；下方分享链接仍可直接复制或全选，无需重新创建分享。|Unable to render the QR code right now. The share link below remains ready to copy or select—no need to create a new share.|現在QRコードを生成できません。下の共有リンクはそのままコピー・選択でき、共有を再作成する必要はありません。'))
  const retryQrBtn:HTMLButtonElement=btn(retryQRLabel,async()=>{
   const wasFocused=document.activeElement===retryQrBtn
   const ok=await mountShareQR(qrMount,webURL,opts,isStillActive,onRegisterClear,alertRole,onRetrySuccessFocus)
   if(!isStillActive()||!wasFocused)return
   if(document.activeElement!==document.body&&document.activeElement!==null)return
   if(ok){
    onRetrySuccessFocus?.()
   }else{
    const nextRetry=qrMount.querySelector<HTMLButtonElement>('button:not(:disabled)')
    nextRetry?.focus({preventScroll:true})
   }
  },'outline')
  const ops=row(retryQrBtn,chunkErr&&btn(refreshPageLabel,()=>location.reload(),'outline'))
  ops.classList.add('qrActions')
  const notice=h('div','envNotice stack',msgEl,ops)
  notice.setAttribute('role',alertRole)
  qrMount.replaceChildren(notice)
  return false
 }
}
function openLinkQRModal(r:Data,onInvalidated:()=>void,parentSignal?:AbortSignal){
 if(parentSignal?.aborted)return
 document.querySelectorAll<HTMLDialogElement>('dialog.shareQrDlg[open]').forEach(old=>old.close())
 const body=div()
 const d=modal('网页分享二维码|Web share QR code|共有リンクのQRコード',body)
 d.classList.add('shareQrDlg')
 let closed=false
 let reqCtrl:AbortController|null=null
 let activeClear:(()=>void)|null=null
 let currentUrl=''
 const wipe=()=>{
  activeClear?.()
  activeClear=null
  currentUrl=''
  body.replaceChildren()
 }
 const closeOnParentAbort=()=>{if(d.open)d.close()}
 parentSignal?.addEventListener('abort',closeOnParentAbort,{once:true})
 d.addEventListener('close',()=>{
  closed=true
  parentSignal?.removeEventListener('abort',closeOnParentAbort)
  reqCtrl?.abort();reqCtrl=null
  wipe()
 },{once:true})
 const fetchFresh=async()=>{
  reqCtrl?.abort()
  const ctrl=new AbortController()
  reqCtrl=ctrl
  wipe()
  body.replaceChildren(h('div','loading',t('正在取回网页链接并本地生成二维码…|Retrieving web link and generating QR code locally…|共有リンクを取得しQRコードをローカル生成中…')))
  try{
   const res=await api('/links/'+id(r.id)+'/copy','POST',{},ctrl.signal)
   if(closed||!d.open||ctrl.signal.aborted||parentSignal?.aborted)return
   const raw=typeof res.url==='string'?res.url:''
   if(!raw){
    const errEl=h('div','error',t('当前无法取回有效的网页分享链接，请刷新后重试。|No valid web share URL is available for this link. Refresh and retry.|有効な共有ページURLを取得できません。更新して再試行してください。'))
    errEl.role='alert'
    const closeErrBtn=btn(closeText,()=>d.close(),'primary')
    body.replaceChildren(errEl,row(closeErrBtn))
    if(d.open)closeErrBtn.focus({preventScroll:true})
    onInvalidated()
    return
   }
   const url=localURL(raw)
   currentUrl=url
   const hasDirect=!!(res.direct&&!res.previewOnly&&res.directUrl)
   const itemTitle=String(r.fileName||r.name||'')
   const urlField=makeSelectableShareUrlField(url,itemTitle?`${t('网页分享链接|Web share link|共有ページリンク')}：${itemTitle}`:t('网页分享链接|Web share link|共有ページリンク'))
   const qrMount=h('div','stack')
   let qrClear:(()=>void)|null=null
   activeClear=()=>{qrClear?.();qrClear=null;urlField.clear()}
   const isQrActive=()=>!closed&&d.open&&!ctrl.signal.aborted&&!parentSignal?.aborted&&currentUrl===url
   const copyBtn:HTMLButtonElement=btn(copyWebLabel,async()=>{
    const ok=await copyStrict(url,'已复制网页链接|Share link copied|共有リンクをコピーしました',true,undefined,{signal:ctrl.signal,isActive:isQrActive})
    if(!isQrActive())return
    if(ok)urlField.clearCopyFailed()
    else urlField.showCopyFailed()
   },'primary')
   const closeBtn=btn(closeText,()=>d.close(),'outline')
   const ops=row(copyBtn,urlField.selectBtn,closeBtn)
   ops.classList.add('qrActions')
   body.replaceChildren(
    h('strong','wrap',itemTitle),
    qrMount,
    h('div','stack qrUrlRow',h('small','muted',t('网页分享链接|Web share link|共有ページリンク')),urlField.field,urlField.alertEl),
    ...(hasDirect?[hint('如需文件直链，请关闭后使用列表中的「复制直链」按钮单独获取。|To copy the direct file link, use "Copy direct link" in the list.|直接リンクは一覧の「直接リンクをコピー」から個別に取得してください。')]:[]),
    ops
   )
   if(isQrActive()){
    const openDialogs=document.querySelectorAll('dialog[open]')
    if(openDialogs[openDialogs.length-1]===d)copyBtn.focus({preventScroll:true})
   }
   await mountShareQR(qrMount,url,{protectedLink:!!r.protected,hasDirect},isQrActive,fn=>{qrClear=fn},'alert',()=>{if(isQrActive()&&copyBtn.isConnected&&!copyBtn.disabled)copyBtn.focus({preventScroll:true})})
  }catch(e){
   if(closed||!d.open||ctrl.signal.aborted||parentSignal?.aborted||(e instanceof DOMException&&e.name==='AbortError'))return
   wipe()
   if(e instanceof ApiError&&(e.status===410||e.status===404||e.status===422||['gone','limit','link_unrecoverable'].includes(e.code))){
    const text=e.code==='link_unrecoverable'
     ?'无法取回原链接（密文缺失或不可恢复），无法生成二维码，请重新创建分享链接。|Original link cannot be recovered; cannot generate QR code. Create a new share link.|元のリンクを取得できないためQRコードを生成できません。新しく共有リンクを作成してください。'
     :e.code==='limit'
     ?'分享访问次数已用尽，当前不可取回或生成二维码（提高上限后可恢复）。|Share access limit reached. Raise the limit to retrieve the link or generate a QR code.|アクセス上限に達しているため取得・QR表示できません（上限を引き上げると再開できます）。'
     :'链接已失效、已过期或已撤销，不会复用旧地址或生成二维码。|Link is expired, revoked, or unavailable; no stale link or QR code is shown.|リンクは期限切れまたは失効済みのため、旧URLやQRコードは表示しません。'
    const errEl=h('div','error',t(text))
    errEl.role='alert'
    const closeErrBtn=btn(closeText,()=>d.close(),'primary')
    body.replaceChildren(errEl,row(closeErrBtn))
    if(d.open)closeErrBtn.focus({preventScroll:true})
    onInvalidated()
    return
   }
   const errEl=h('div','error',t('暂时无法取回链接，请稍后重试（未显示旧地址）。|Temporarily unable to retrieve the link (no stale URL shown). Please retry.|一時的にリンクを取得できませんでした（旧URLは表示していません）。再試行してください。'))
   errEl.role='alert'
   const retryBtn=btn(retry,()=>void fetchFresh(),'primary')
   body.replaceChildren(
    errEl,
    row(retryBtn,btn(closeText,()=>d.close(),'outline'))
   )
   if(d.open)retryBtn.focus({preventScroll:true})
  }
 }
 void fetchFresh()
}
function linkCopyButtons(r:Data,onInvalidated:()=>void,copySession:LinkCopySession,fallbackSlot:HTMLElement,itemLabel?:string,focusPrefix?:string,parentSignal?:AbortSignal){
 const out:HTMLElement[]=[]
 if(!r.copyable)return out
 const webBtn:HTMLButtonElement=btn(copyWebLabel,()=>copySession.copyLink(String(r.id),'web',fallbackSlot,webBtn,itemLabel,onInvalidated),'outline')
 if(itemLabel)webBtn.setAttribute('aria-label',`${t(copyWebLabel)}：${itemLabel}`)
 if(focusPrefix)webBtn.dataset.linkFocus=`${focusPrefix}:copyWeb`
 out.push(webBtn)
 const qrBtn=btn(qrWebLabel,()=>{copySession.cancel();openLinkQRModal(r,onInvalidated,parentSignal)},'outline')
 if(itemLabel)qrBtn.setAttribute('aria-label',`${t(qrWebLabel)}：${itemLabel}`)
 if(focusPrefix)qrBtn.dataset.linkFocus=`${focusPrefix}:qr`
 out.push(qrBtn)
 if(r.direct&&!r.previewOnly){
  const directBtn:HTMLButtonElement=btn(copyDirectLabel,()=>copySession.copyLink(String(r.id),'direct',fallbackSlot,directBtn,itemLabel,onInvalidated),'outline')
  if(itemLabel)directBtn.setAttribute('aria-label',`${t(copyDirectLabel)}：${itemLabel}`)
  if(focusPrefix)directBtn.dataset.linkFocus=`${focusPrefix}:copyDirect`
  out.push(directBtn)
 }
 return out
}

const shareExits=new WeakMap<HTMLDialogElement,(next:()=>void)=>void>()
export function share(x:Entry,onChanged?:()=>void,opts?:{opener?:HTMLElement|null;onClose?:()=>void;signal?:AbortSignal}){
 if(opts?.signal?.aborted)return
 const previous=document.querySelector<HTMLDialogElement>('dialog.shareDlg[open]')
 const leavePrevious=previous&&shareExits.get(previous)
 if(previous&&leavePrevious){
  leavePrevious(()=>{
   if(opts?.signal?.aborted)return
   previous.close()
   share(x,onChanged,opts)
  })
  return
 }
 document.querySelectorAll<HTMLDialogElement>('dialog.shareDlg[open],dialog.shareQrDlg[open],dialog.manualCopyDlg[open]').forEach(old=>old.close())
 const bindRouteAbort=(d:HTMLDialogElement)=>{
  if(!opts?.signal)return
  const closeOnAbort=()=>{if(d.open)d.close()}
  opts.signal.addEventListener('abort',closeOnAbort,{once:true})
  d.addEventListener('close',()=>{opts.signal?.removeEventListener('abort',closeOnAbort)},{once:true})
 }
 const bindReturnFocus=(d:HTMLDialogElement)=>{
  if(!opts?.opener&&!opts?.onClose)return
  d.dataset.customFocus='1'
  d.addEventListener('close',()=>{
   if(opts.signal?.aborted||document.querySelector('dialog[open]'))return
   if(opts.opener?.isConnected&&!(opts.opener as HTMLButtonElement).disabled){
    opts.opener.focus({preventScroll:true})
    return
   }
   opts.onClose?.()
  },{once:true})
 }
 if((x.permission&&x.permission!=='owner')||Boolean(x.shareRootId)){
  const dlgCtrl=new AbortController()
  const box=div(),d=modal('共享信息|Share info|共有情報',h('strong','wrap',x.name),box)
  d.classList.add('shareDlg')
  d.addEventListener('close',()=>{dlgCtrl.abort()},{once:true})
  bindRouteAbort(d)
  bindReturnFocus(d)
  void load(box,async()=>{
   const info=await api<Entry>(filePath(x.id),'GET',undefined,dlgCtrl.signal)
   if(!d.open||dlgCtrl.signal.aborted)return []
   const perm=String(info.permission||x.permission||'read')
   const permText=t(perm==='write'?permission.write:permission.read)
   const scopeText=t(info.shareScope==='root'
    ?'直接共享给我的文件夹|Directly shared with me|自分に直接共有されたフォルダ'
    :'继承自上级共享文件夹|Inherited from shared folder|親の共有フォルダから継承')
   const boundary=perm==='read'
    ?'只读权限：仅可查看、预览、下载或复制到个人空间，不能修改、删除、分享或管理成员；不占您的个人配额，归属文件夹所有者。|Read-only: you can view, preview, download, or copy to your own space; editing, deleting, sharing, and managing members are disabled. Does not use your personal quota (counted toward the folder owner).|読み取り専用：閲覧・プレビュー・ダウンロード・自分の領域へのコピーのみ可能で、変更・削除・共有・メンバー管理はできません。ご自身の容量は消費せず、フォルダ所有者に計上されます。'
    :'读写权限：可在当前共享目录内新建、上传、编辑并还原本人删除项，不能移出共享根、分享或创建链接；在此上传计入文件夹所有者配额。|Read & write: you can create, upload, edit, and restore items you deleted within this shared folder, but cannot move items out, share, or create links. Uploads count toward the folder owner’s quota.|読み書き可能：この共有フォルダ内で作成・アップロード・編集および自分が削除した項目の復元が可能ですが、共有外への移動・共有・リンク作成はできません。アップロードはフォルダ所有者の容量に計上されます。'
   const kids:Node[]=[
    facts({ownerName:info.ownerName||x.ownerName||null,permission:permText,shareScope:scopeText,sharedAt:info.sharedAt||x.sharedAt||null}),
    ...(typeof info.shareNote==='string'&&info.shareNote.trim()?[renderPlainShareNote(info.shareNote)]:[]),
    hint(boundary)
   ]
   if(info.shareScope==='root'&&info.shareId){
    const sid=String(info.shareId)
    const leaveLabel='退出共享|Leave share|共有から退出'
    const leaveConfirm=lang()==='en'
     ?`Leave shared folder "${x.name}"? This removes that share (if another valid share path still covers it, access follows the remaining share); the original folder remains unaffected and the owner will be notified.`
     :lang()==='ja'
      ?`共有フォルダ「${x.name}」から退出しますか？この共有が解除されます（別の有効な共有経路が残る場合は残りの共有に従います）。元のフォルダには影響せず、所有者に通知されます。`
      :`确定退出共享文件夹「${x.name}」？退出后将取消该共享关系（若仍有其他有效共享路径，将自动同步为剩余路径与权限），不影响原文件夹内容，所有者将收到通知。`
    kids.push(row(btn(leaveLabel,()=>ask(leaveLabel,leaveConfirm,async()=>{
     await api('/shares/'+id(sid),'DELETE',undefined,dlgCtrl.signal)
     if(dlgCtrl.signal.aborted)return
     toast(t(done))
     onChanged?.()
     window.dispatchEvent(new CustomEvent('fileschanged',{detail:{uid:state.user?.id,reason:'revoke',resync:true}}))
     if(d.open)d.close()
    }),'danger'),btn(closeText,()=>d.close(),'outline')))
   }else{
    kids.push(row(btn(closeText,()=>d.close(),'primary')))
   }
   return kids
  },dlgCtrl.signal)
  return
 }
 const dlgCtrl=new AbortController()
 let tabCtrl:AbortController|null=null
 let tabSeq=0
 const box=div(),d=modal('分享|Share|共有',h('strong','wrap',x.name),box)
 d.classList.add('shareDlg')
 bindRouteAbort(d)
 bindReturnFocus(d)
 let clearCreated:(()=>void)|null=null
 let linksTabBtn:HTMLButtonElement|null=null
 let membersTabBtn:HTMLButtonElement|null=null
 type ShareFocusTarget=boolean|{memberId?:string;memberIndex?:number;linkId?:string}
 const focusDialogContent=(fallbackTab:HTMLButtonElement|null,targetSpec?:ShareFocusTarget)=>{
  if(!d.open||dlgCtrl.signal.aborted)return
  const openDialogs=document.querySelectorAll('dialog[open]')
  if(openDialogs[openDialogs.length-1]!==d)return
  let target:HTMLElement|null=null
  if(targetSpec&&typeof targetSpec==='object'){
   if(targetSpec.memberId){
    const rowEl=Array.from(box.querySelectorAll<HTMLElement>('[data-member-id]')).find(el=>el.dataset.memberId===targetSpec.memberId)
    target=rowEl?.querySelector<HTMLElement>('select:not(:disabled),button:not(:disabled)')||null
   }else if(typeof targetSpec.memberIndex==='number'){
    const memberRows=Array.from(box.querySelectorAll<HTMLElement>('[data-member-id]'))
    if(memberRows.length){
     const rowEl=memberRows[Math.max(0,Math.min(memberRows.length-1,targetSpec.memberIndex))]
     target=rowEl?.querySelector<HTMLElement>('select:not(:disabled),button:not(:disabled)')||null
    }
   }else if(targetSpec.linkId){
    const rowEl=Array.from(box.querySelectorAll<HTMLElement>('[data-link-id]')).find(el=>el.dataset.linkId===targetSpec.linkId)
    target=rowEl?.querySelector<HTMLElement>('button:not(:disabled)')||null
   }
  }
  if(!target){
   target=box.querySelector<HTMLElement>('input:not(:disabled),select:not(:disabled),textarea:not(:disabled),button:not(:disabled)')||fallbackTab||d.querySelector<HTMLElement>('button:not(:disabled)')
  }
  target?.focus({preventScroll:true})
 }
 const syncDialogTabs=(membersActive:boolean)=>{
  if(linksTabBtn){
   linksTabBtn.className=membersActive?'outline':'primary'
   linksTabBtn.setAttribute('aria-pressed',String(!membersActive))
  }
  if(membersTabBtn){
   membersTabBtn.className=membersActive?'primary':'outline'
   membersTabBtn.setAttribute('aria-pressed',String(membersActive))
  }
 }
 const purgeCreated=()=>{clearCreated?.();clearCreated=null}
 const owner=state.user?.id
 const currentDialog=()=>d.open&&!dlgCtrl.signal.aborted&&!opts?.signal?.aborted&&state.user?.id===owner
 const notes:LinkNoteGuard[]=[]
 const pendingNote=()=>notes.find(g=>g.state()!=='clean')
 let leaving:(()=>void)|undefined
 const leaveText=h('p','wrap')
 leaveText.setAttribute('role','status')
 const stay=()=>{
  leaving=undefined
  leaveBar.hidden=true
 }
 const leaveBar=div(leaveText,row(
  btn('继续编辑|Keep editing|編集を続ける',()=>{
   if(!currentDialog())return
   stay()
   pendingNote()?.note.focus()
  },'outline'),
  btn('放弃未保存的备注并离开|Discard unsaved notes and leave|未保存のメモを破棄して移動',()=>{
   if(!currentDialog()||!leaving)return
   const next=leaving
   stay()
   next()
  },'danger')))
 leaveBar.hidden=true
 d.insertBefore(leaveBar,box)
 const changed=()=>{
  if(!currentDialog())return
  syncUnsavedBeforeUnload()
  if(!leaving)return
  const blocked=notes.some(g=>g.state()==='blocked')
  if(!blocked&&!pendingNote()){
   const next=leaving
   stay()
   next()
   return
  }
  const text=t(blocked
   ?'仍有备注未确认保存。请检查输入或选中复制后再离开。|Some notes are not confirmed saved. Check the drafts or select and copy them before leaving.|保存を確認できないメモがあります。入力を確認するか、選択してコピーしてから移動してください。'
   :'正在保存备注。现在离开，已发出的更改仍可能生效。|Saving notes. Changes already sent may still take effect if you leave now.|メモを保存中です。今移動しても送信済みの変更が反映される場合があります。')
  if(leaveText.textContent!==text)leaveText.textContent=text
  if(leaveBar.hidden){
   leaveBar.hidden=false
   leaveBar.scrollIntoView({block:'nearest'})
  }
 }
 const leaveLinks=(next:()=>void)=>{
  if(!currentDialog()){if(d.open)d.close();return}
  if(!pendingNote()){stay();next();return}
  leaving=next
  for(const guard of notes)guard.flush()
  changed()
 }
 shareExits.set(d,leaveLinks)
 registerUnsavedGuard(()=>currentDialog()&&!!pendingNote(),dlgCtrl.signal)
 const close=()=>leaveLinks(()=>d.close())
 const closeButton=d.firstElementChild?.querySelector('button')
 if(closeButton)closeButton.onclick=close
 // Run after the modal's IME guard, before Escape can request a native close.
 d.addEventListener('keydown',ev=>{
  if(ev.key!=='Escape'||ev.defaultPrevented||ev.isComposing||!pendingNote())return
  ev.preventDefault()
  close()
 })
 d.addEventListener('cancel',ev=>{
  if(ev.defaultPrevented)return
  ev.preventDefault()
  close()
 })
 // Cancel an earlier exit before a new edit can make the old draft look clean.
 d.addEventListener('input',stay,true)
 d.addEventListener('compositionstart',stay,true)
 d.addEventListener('close',()=>{
  shareExits.delete(d)
  stay()
  notes.length=0
  tabSeq++
  tabCtrl?.abort();tabCtrl=null
  dlgCtrl.abort()
  purgeCreated()
  box.replaceChildren()
 },{once:true})
 const showLinks=(refocus:ShareFocusTarget=false)=>leaveLinks(()=>{
  notes.length=0
  const mySeq=++tabSeq
  tabCtrl?.abort()
  const ctrl=new AbortController()
  tabCtrl=ctrl
  syncDialogTabs(false)
  purgeCreated()
  void load(box,async()=>{
  const current=()=>currentDialog()&&!ctrl.signal.aborted&&mySeq===tabSeq
  const existingRes=await api('/links'+query({fileId:x.id}),'GET',undefined,ctrl.signal).catch(err=>{
   if(ctrl.signal.aborted||dlgCtrl.signal.aborted||(err instanceof DOMException&&err.name==='AbortError'))throw err
   return {items:[],policy:state.user?.linkPolicy}
  })
  if(!current())return []
  const pol=normalizePolicy(existingRes.policy)
  if(state.user)state.user.linkPolicy=pol
  const existing:Data[]=existingRes.items||[]
  const linksCopySession=createLinkCopySession(ctrl.signal)
  const rulesCtrl=new AbortController()
  ctrl.signal.addEventListener('abort',()=>rulesCtrl.abort(),{once:true})
  const listSection=h('section','stack shareSection',h('h3','',t('此项目的已有链接|Existing links for this item|この項目の既存リンク')))
  if(!existing.length){
   listSection.append(hint('暂未创建分享链接|No share links yet|共有リンクはまだありません'))
  }else{
   for(let idx=0;idx<existing.length;idx++){
    const r=existing[idx]
    const lid=String(r.id)
    const linkCtx='#'+(idx+1)
    let fallbackSlot=h('div','stack')
    fallbackSlot.hidden=true
    const inline=!!r.active&&r.fileId===x.id&&r.ownerId===owner&&!!owner
    const refresh=()=>{if(current()&&!leaving)showLinks({linkId:lid})}
    const editBtn=inline?null:btn(editLabel,()=>{if(current())editLinkModal(r,pol,refresh)},'outline')
    editBtn?.setAttribute('aria-label',`${t(editLabel)}：${linkCtx}`)
    const visitsBtn=btn('访问记录|Visits|アクセス履歴',()=>openLinkVisitsModal(lid,{label:`${x.name} · ${linkCtx}`,signal:ctrl.signal}),'outline')
    visitsBtn.setAttribute('aria-label',`${t('访问记录|Visits|アクセス履歴')}：${linkCtx}`)
    const heading=row()
    const ops=row(editBtn,visitsBtn)
    const notePreview=div()
    const itemEl=h('div','stack shareItem',heading,notePreview,ops,fallbackSlot)
    let copyButtons:HTMLElement[]=[]
    let copyMode='',shownNote='',gone=false
    const resetCopySlot=()=>{
     const next=h('div','stack')
     next.hidden=true
     fallbackSlot.replaceWith(next)
     fallbackSlot=next
    }
    const unavailable=(missing:boolean,ruleFocused:boolean,keepDraft:boolean)=>{
     const focused=document.activeElement
     const restore=missing?itemEl.contains(focused):ruleFocused||ops.contains(focused)||fallbackSlot.contains(focused)
     gone=true
     const notice=h('p','error wrap',linkCtx+' · '+t(missing
      ?'找不到此链接或你已无权访问。|Link not found or no longer accessible.|リンクが見つからないか、アクセス権がありません。'
      :'此链接已失效，无法修改访问设置。|This link is no longer available. Access settings cannot be changed.|リンクは無効です。アクセス設定は変更できません。'))
     notice.setAttribute('role','alert')
     notice.tabIndex=-1
     if(missing&&!keepDraft)itemEl.replaceChildren(notice)
     else{
      heading.replaceChildren(notice)
      if(missing){
       ops.replaceChildren()
       notePreview.replaceChildren()
      }else ops.replaceChildren(visitsBtn)
      resetCopySlot()
     }
     if(restore)notice.focus({preventScroll:true})
    }
    const syncLink=()=>{
     if(shownNote!==r.note){
      shownNote=r.note||''
      notePreview.replaceChildren(...(shownNote?[renderNote(shownNote)]:[]))
     }
     notePreview.hidden=!shownNote
     if(gone)return
     const summary=r.expiresAt?`${t(labels.expiresAt)}: ${date(r.expiresAt)}`:t('永久有效|No expiry|無期限')
     heading.replaceChildren(h('strong','wrap',linkCtx+' · '+summary),linkStatusBadge(linkState(r)))
     const mode=!r.copyable?'none':r.direct&&!r.previewOnly?'direct':'web'
     if(mode===copyMode)return
     const restore=copyButtons.some(b=>b===document.activeElement)||fallbackSlot.contains(document.activeElement)
     if(copyMode)resetCopySlot()
     copyMode=mode
     for(const b of copyButtons)b.remove()
     copyButtons=linkCopyButtons(r,refresh,linksCopySession,fallbackSlot,linkCtx,undefined,ctrl.signal)
     ops.prepend(...copyButtons)
     if(restore)(copyButtons[0]||editBtn||visitsBtn).focus({preventScroll:true})
    }
    syncLink()
    const revBtn=r.revokedAt?null:btn(revoke,()=>ask(revoke,x.name,async()=>{await api('/links/'+id(lid),'DELETE',undefined,dlgCtrl.signal)},refresh),'danger')
    if(revBtn){
     revBtn.setAttribute('aria-label',`${t(revoke)}：${linkCtx}`)
     ops.append(revBtn)
    }
    itemEl.dataset.linkId=lid
    if(inline){
     itemEl.setAttribute('role','group')
     itemEl.setAttribute('aria-label',t('分享链接|Share link|共有リンク')+' '+linkCtx)
     const {editor,guard}=linkRuleEditor(r,pol,rulesCtrl.signal,current,revBtn,syncLink,unavailable,()=>{
      if(current()&&!rulesCtrl.signal.aborted)changed()
     })
     notes.push(guard)
     itemEl.append(editor)
    }
    listSection.append(itemEl)
   }
  }
  if(pol.allowCreate===false){
   const scope=pol.sources?.allowCreate==='user'?'user':'site'
   const disabledNotice=h('div','envNotice stack',
    h('strong','',t('当前无法新建公开分享链接|Creating public share links is disabled|公開共有リンクの作成は制限中です')),
    h('p','wrap',linkCreateDisabledMessage(scope)),
    x.kind==='folder'&&row(btn('切换到站内共享|Switch to in-site sharing|ユーザーとの共有へ切替',()=>showMembers(true),'outline'))
   )
   disabledNotice.setAttribute('role','status')
   return [disabledNotice,listSection]
  }
  const expiry=buildExpiryPicker(pol,{mode:'create'})
  const excl=bindPreviewDirectExclusion(x.kind==='file')
  const pwInput=input('password','password')
  const noteInput=input('note','text')
  const capInput=input('maxDownloads','number')
  capInput.min='0';capInput.max='100000';capInput.step='1'
  const summaryEl=h('p','summaryNote')
  summaryEl.setAttribute('aria-live','polite')
  const updateSummary=()=>{
   const rawCap=capInput.value!==''?Number(capInput.value):0
   const safeCap=Number.isFinite(rawCap)&&rawCap>0?Math.trunc(rawCap):0
   summaryEl.textContent=describeRuleSummary({
    hasPassword:pwInput.value.length>0,
    previewOnly:excl.previewCb.checked,
    direct:!!excl.directCb?.checked,
    cap:safeCap,
    expiryText:expiry.summary()
   })
  }
  pwInput.addEventListener('input',updateSummary)
  capInput.addEventListener('input',updateSummary)
  expiry.preset.addEventListener('change',updateSummary)
  expiry.dtInput.addEventListener('input',updateSummary)
  excl.previewCb.addEventListener('change',updateSummary)
  excl.directCb?.addEventListener('change',updateSummary)
  updateSummary()
  const createForm:HTMLFormElement=topErrorForm('创建分享链接|Create share link|共有リンクを作成',async v=>{
   const payload:Data={fileId:x.id}
   if(v.password){
    const pwStr=String(v.password)
    const pwChars=countUnicodeChars(pwStr)
    if(pwChars<4||pwChars>64)throw Error(t('分享密码长度需为 4–64 个字符|Share password must be 4–64 characters|共有パスワードは4〜64文字で入力してください'))
    payload.password=pwStr
   }
   if(v.note){
    const noteStr=String(v.note)
    if(countUnicodeChars(noteStr)>500)throw Error(t('备注不能超过 500 个字符|Note cannot exceed 500 characters|メモは500文字以内で入力してください'))
    payload.note=noteStr
   }
   if(capInput.value!==''){
    const n=Number(capInput.value)
    if(!Number.isSafeInteger(n)||n<0||n>100000)throw Error(t(shareAccessLimitError))
    payload.maxDownloads=n
   }
   payload.previewOnly=!!excl.previewCb.checked
   if(excl.directCb)payload.direct=!!excl.directCb.checked
   expiry.apply(payload)
   const createdSummary=summaryEl.textContent||''
   const hasPassword=!!payload.password
   let r:Data
   try{
    r=await api('/links','POST',payload,ctrl.signal)
   }catch(e){
    if(!d.open||dlgCtrl.signal.aborted||ctrl.signal.aborted||mySeq!==tabSeq)return
    if(e instanceof ApiError&&e.code==='link_create_disabled'){
     const scope=typeof e.data?.scope==='string'?e.data.scope:'site'
     toast(linkCreateDisabledMessage(scope),true)
     if(!leaving)showLinks(true)
     return
    }
    throw e
   }
   const isCreatedActive=current
   if(!isCreatedActive())return
   linksCopySession.cancel()
   const webURL=r.url?localURL(r.url):''
   const directURL=r.directUrl?localURL(r.directUrl):''
   const autoCopied=webURL?await copyStrict(webURL,'已创建并复制网页链接|Created and copied share link|リンクを作成してコピーしました',true,undefined,{signal:ctrl.signal,isActive:isCreatedActive}):false
   if(!isCreatedActive())return
   const qrMount=webURL?h('div','stack'):null
   let qrClear:(()=>void)|null=null
   const webField=webURL?makeSelectableShareUrlField(webURL,`${t('网页分享链接|Web share link|共有ページリンク')}：${x.name}`):null
   const directField=directURL?makeSelectableShareUrlField(directURL,`${t('文件直链|Direct file link|直接リンク')}：${x.name}`):null
   clearCreated=()=>{
    qrClear?.()
    qrClear=null
    webField?.clear()
    directField?.clear()
   }
   const copyNotice=autoCopied
    ?hint('已自动复制网页链接，可扫码打开网页链接或分别复制网页/直链。|Web link copied. Scan the QR code for the web page, or copy the web/direct link below.|共有リンクをコピーしました。QRコードで共有ページを開くか、下から個別にコピーできます。')
    :(webURL
     ?h('p','envNotice wrap',t('链接已创建，但浏览器未允许自动复制到剪贴板；请点击下方按钮或直接选中链接手动复制，也可扫描二维码。|Link created, but the browser blocked automatic clipboard copy. Use the button or select the link below to copy manually, or scan the QR code.|リンクを作成しましたが、ブラウザにより自動コピーが制限されました。下のボタンまたはテキスト選択で手動コピーするか、QRコードをご利用ください。'))
     :hint('链接已创建，可在下方查看或复制链接。|Link created. View or copy the link below.|リンクを作成しました。下から確認またはコピーできます。'))
   if(!autoCopied&&webURL)copyNotice.setAttribute('role','status')
   const copyWebBtn:HTMLButtonElement|null=webURL&&webField?btn(copyWebLabel,async()=>{
    const ok=await copyStrict(webURL,'已复制网页链接|Share link copied|共有リンクをコピーしました',true,undefined,{signal:ctrl.signal,isActive:isCreatedActive})
    if(!isCreatedActive())return
    if(ok){
     webField.clearCopyFailed()
     if(!autoCopied){
      copyNotice.className='muted wrap'
      copyNotice.textContent=t('已复制网页链接，可扫码打开网页链接或分别复制网页/直链。|Web link copied. Scan the QR code for the web page, or copy the web/direct link below.|共有リンクをコピーしました。QRコードで共有ページを開くか、下から個別にコピーできます。')
     }
    }else{
     webField.showCopyFailed()
    }
   },'primary'):null
   const copyDirectBtn:HTMLButtonElement|null=directURL&&directField?btn(copyDirectLabel,async()=>{
    const ok=await copyStrict(directURL,'已复制直链|Direct link copied|直接リンクをコピーしました',true,undefined,{signal:ctrl.signal,isActive:isCreatedActive})
    if(!isCreatedActive())return
    if(ok)directField.clearCopyFailed()
    else directField.showCopyFailed()
   },'outline'):null
   const backLinksBtn=btn('返回列表|Back to links|一覧に戻る',()=>showLinks(true),'outline')
   const closeCreatedBtn=btn(closeText,close,'primary')
   const footerRow=row(backLinksBtn,closeCreatedBtn)
   footerRow.classList.add('qrActions')
   const webOps=webURL&&webField?row(copyWebBtn,webField.selectBtn):null
   webOps?.classList.add('qrActions')
   const directOps=directURL&&directField?row(copyDirectBtn,directField.selectBtn):null
   directOps?.classList.add('qrActions')
   const linksOut=div(
    title(done),
    createdSummary&&h('p','summaryNote',createdSummary),
    copyNotice,
    webURL&&webField&&card(
     h('strong','',t('网页分享链接与二维码|Web share link & QR code|共有ページリンクとQRコード')),
     qrMount,
     webField.field,
     webField.alertEl,
     webOps
    ),
    directURL&&directField&&card(
     h('strong','',t('文件直链（独立于上方网页二维码）|Direct file link (separate from web QR above)|直接リンク（上の共有ページQRとは別）')),
     directField.field,
     directField.alertEl,
     directOps
    ),
    footerRow
   )
   // Creating a link must not detach another link's draft or interrupt its save.
   const keepNotes=!!pendingNote()
   if(keepNotes)createForm.replaceWith(linksOut)
   else{
    notes.length=0
    rulesCtrl.abort()
    box.replaceChildren(linksOut)
   }
   const openDialogs=document.querySelectorAll('dialog[open]')
   if(!keepNotes&&isCreatedActive()&&openDialogs[openDialogs.length-1]===d)(copyWebBtn||copyDirectBtn||closeCreatedBtn).focus({preventScroll:true})
   if(webURL&&qrMount){
    void mountShareQR(qrMount,webURL,{protectedLink:hasPassword,hasDirect:!!directURL},isCreatedActive,fn=>{qrClear=fn},'status',()=>{const tBtn=copyWebBtn||copyDirectBtn||closeCreatedBtn;if(isCreatedActive()&&tBtn.isConnected&&!tBtn.disabled)tBtn.focus({preventScroll:true})})
   }
  },
   summaryEl,
   field('访问密码（可选，4–64 位）|Password (optional, 4–64 chars)|パスワード（任意・4〜64文字）',pwInput),
   expiry.el,
   field('访问次数上限（0 或留空不限）|Access limit (0 or blank for unlimited)|アクセス上限（0 または空欄で無制限）',capInput),
   field(labels.note,noteInput),
   excl.el
  )
  return [createForm,listSection]
  },ctrl.signal).then(()=>{if(refocus&&d.open&&!dlgCtrl.signal.aborted&&!ctrl.signal.aborted&&mySeq===tabSeq)focusDialogContent(linksTabBtn,refocus)})
 })
 const showMembers=(refocus:ShareFocusTarget=false)=>leaveLinks(()=>{
  notes.length=0
  const mySeq=++tabSeq
  tabCtrl?.abort()
  const ctrl=new AbortController()
  tabCtrl=ctrl
  syncDialogTabs(true)
  purgeCreated()
  void load(box,async()=>{
  const allShares=await list('/shares',ctrl.signal)
  if(!d.open||dlgCtrl.signal.aborted||ctrl.signal.aborted||mySeq!==tabSeq)return []
  const members=allShares.filter(v=>v.fileId===x.id&&v.ownerId===state.user?.id)
  const emitShareChange=()=>{
   onChanged?.()
   window.dispatchEvent(new CustomEvent('fileschanged',{detail:{uid:state.user?.id,reason:'share'}}))
  }
  const noteInput=document.createElement('textarea')
  noteInput.name='note'
  noteInput.rows=2
  noteInput.placeholder=t('可选，最多 200 字，仅纯文本展示给对方|Optional, up to 200 chars, shown as plain text to recipient|任意・200文字以内（相手にプレーンテキストで表示）')
  const noteCountId='share-note-count-'+Math.random().toString(36).slice(2,8)
  const noteCount=h('small','muted shareNoteCount')
  noteCount.id=noteCountId
  noteCount.setAttribute('aria-live','polite')
  noteInput.setAttribute('aria-describedby',noteCountId)
  const updateNoteCount=()=>{
   const n=countUnicodeChars(normalizeShareNote(noteInput.value))
   const over=n>MAX_SHARE_NOTE_CHARS
   noteCount.classList.toggle('over',over)
   noteInput.setAttribute('aria-invalid',over?'true':'false')
   noteCount.textContent=over
    ?(lang()==='en'?`${n} / ${MAX_SHARE_NOTE_CHARS} characters (exceeds limit)`:lang()==='ja'?`${n} / ${MAX_SHARE_NOTE_CHARS} 文字（上限超過）`:`${n} / ${MAX_SHARE_NOTE_CHARS} 字（超出上限）`)
    :`${n} / ${MAX_SHARE_NOTE_CHARS}`
  }
  const targetInput=input('username')
  targetInput.placeholder=t(state.site.shareByName
   ?'输入对方完整邮箱或用户名|Enter recipient’s exact email or username|相手のメールアドレスまたはユーザー名を入力'
   :'输入对方完整已验证邮箱|Enter recipient’s exact verified email|相手の確認済みメールアドレスを入力')
  const permInput=select('permission',permission)
  let pendingKey=''
  let pendingSig=''
  const resetPendingKey=()=>{pendingKey='';pendingSig=''}
  targetInput.addEventListener('input',resetPendingKey)
  permInput.addEventListener('change',resetPendingKey)
  noteInput.addEventListener('input',()=>{updateNoteCount();resetPendingKey()})
  updateNoteCount()
  const addForm=topErrorForm('添加成员|Add member|メンバーを追加',async v=>{
   const payload:Data={fileId:x.id,permission:v.permission}
   const target=String(v.username||'').trim()
   if(target.includes('@'))payload.email=target;else payload.username=target
   const noteVal=normalizeShareNote(String(v.note||''))
   if(countUnicodeChars(noteVal)>MAX_SHARE_NOTE_CHARS){
    throw Error(t('共享附言不能超过 200 个字符|Share note cannot exceed 200 characters|共有メモは 200 文字以内で入力してください'))
   }
   if(noteVal)payload.note=noteVal
   const sig=JSON.stringify([
    x.id,
    String(payload.email||'').toLowerCase(),
    String(payload.username||'').toLowerCase(),
    String(payload.permission||''),
    payload.note!==undefined,
    String(payload.note||'')
   ])
   if(!pendingKey||pendingSig!==sig){
    pendingKey=idempotencyKey()
    pendingSig=sig
   }
   const reqKey=pendingKey
   let created:Data|null=null
   try{
    created=await api('/shares','POST',payload,ctrl.signal,{'Idempotency-Key':reqKey})
    if(pendingKey===reqKey)resetPendingKey()
   }catch(e){
    if(e instanceof ApiError&&e.status>=400&&e.status<500&&pendingKey===reqKey)resetPendingKey()
    throw e
   }
   if(!d.open||dlgCtrl.signal.aborted||ctrl.signal.aborted||mySeq!==tabSeq)return
   toast(t(done))
   emitShareChange()
   showMembers(created?.id?{memberId:String(created.id)}:true)
  },field('完整邮箱（或站点允许的用户名）|Full email (or allowed username)|メールアドレス（または許可されたユーザー名）',targetInput,true),field(labels.permission,permInput),field('附言（可选，最多 200 字，纯文本）|Note (optional, max 200 chars, plain text)|メモ（任意・200文字以内・プレーンテキスト）',noteInput),noteCount)
  const revokeNotice=hint('修改权限或撤销共享后将立即生效；对方已下载到本地设备的内容无法收回。|Permission changes and revocations take effect promptly; content already downloaded to the recipient’s device cannot be recalled.|権限変更や共有の取り消しは速やかに反映されますが、相手が端末へダウンロード済みの内容は回収できません。')
  const listSection=h('section','stack shareSection',h('h3','',t('已共享成员|Shared members|共有メンバー')),revokeNotice)
  if(!members.length){
   listSection.append(hint('暂未与站内用户共享|Not shared with any users yet|共有メンバーはまだいません'))
  }else{
   for(let mIdx=0;mIdx<members.length;mIdx++){
    const m=members[mIdx]
    const mid=String(m.id)
    const permSelect=select('permission',permission,m.permission)
    const key='/shares/'+id(mid)
    const peer={username:m.username,displayName:m.userDisplayName,avatarUrl:m.userAvatarUrl}
    const peerName=String(m.userDisplayName||m.username||'')
    permSelect.setAttribute('aria-label',`${peerName} · ${t(labels.permission)}`)
    const revokeConfirm=lang()==='en'
     ?`Revoke in-site access for "${peerName}"? They will lose access to this folder, while content already downloaded to their device cannot be recalled.`
     :lang()==='ja'
      ?`「${peerName}」の共有アクセスを取り消しますか？このフォルダへのアクセスは停止されますが、端末へダウンロード済みの内容は回収できません。`
      :`确定撤销「${peerName}」对该文件夹的站内共享？撤销后对方将无法继续访问，但已下载到对方设备的内容无法收回。`
    const saveMemberBtn=btn(save,async()=>{
     await api(key,'PATCH',{permission:permSelect.value},ctrl.signal)
     if(!d.open||dlgCtrl.signal.aborted||ctrl.signal.aborted||mySeq!==tabSeq)return
     toast(t(done))
     emitShareChange()
     showMembers({memberId:mid})
    },'outline')
    saveMemberBtn.setAttribute('aria-label',`${t(save)}：${peerName}`)
    const revokeMemberBtn=btn(revoke,()=>ask(revoke,revokeConfirm,async()=>{
     await api(key,'DELETE',undefined,dlgCtrl.signal)
     if(dlgCtrl.signal.aborted)return
     toast(t(done))
     emitShareChange()
    },()=>{if(d.open&&!dlgCtrl.signal.aborted&&mySeq===tabSeq)showMembers({memberIndex:mIdx})}),'danger')
    revokeMemberBtn.setAttribute('aria-label',`${t(revoke)}：${peerName}`)
    const itemEl=h('div','stack shareItem',
     row(userAvatar(peer,'userAvatar'),h('strong','wrap',peerName),m.userDisplayName&&m.username&&m.userDisplayName!==m.username&&h('small','muted','@'+m.username),m.createdAt&&h('small','muted end',`${t(labels.sharedAt)}：${date(m.createdAt)}`)),
     typeof m.note==='string'&&m.note.trim()?renderPlainShareNote(m.note):null,
     row(permSelect,saveMemberBtn,revokeMemberBtn)
    )
    itemEl.dataset.memberId=mid
    listSection.append(itemEl)
   }
  }
  return [addForm,listSection]
  },ctrl.signal).then(()=>{if(refocus&&d.open&&!dlgCtrl.signal.aborted&&!ctrl.signal.aborted&&mySeq===tabSeq)focusDialogContent(membersTabBtn,refocus)})
 })
 if(x.kind==='folder'){
  const internal='站内共享|Share with users|ユーザーと共有'
  linksTabBtn=btn('分享链接|Link|リンク',()=>showLinks(false),'primary')
  membersTabBtn=btn(internal,()=>showMembers(false),'outline')
  d.insertBefore(row(linksTabBtn,membersTabBtn),box)
 }
 showLinks(false)
}

function batchFailureReason(f:Data):string{
 if(lang()!=='zh'&&f.code){
  return message(new ApiError(Number(f.status||400),{code:String(f.code),message:String(f.message||'')}))
 }
 return String(f.message||f.code||'')
}
function showLinkBatchOutcome(actionLabel:string,res:Data,names:Map<string,string>,onClose?:()=>void,expectedCount?:number){
 const okList:Data[]=Array.isArray(res.succeeded)?res.succeeded:[]
 const badList:Data[]=Array.isArray(res.failed)?res.failed:[]
 const l=lang()
 if(!badList.length){
  if(expectedCount!==undefined&&expectedCount>0&&okList.length<expectedCount){
   const missing=expectedCount-okList.length
   const summary=l==='en'
    ?`Updated ${okList.length} item(s); ${missing} item(s) were not confirmed. Refresh the list to verify.`
    :l==='ja'
     ?`${okList.length} 件更新しましたが、${missing} 件の結果を確認できませんでした。一覧を更新して確認してください。`
     :`已确认处理 ${okList.length} 项，另有 ${missing} 项结果未返回，请刷新列表核实。`
   const sumEl=h('strong','',summary)
   sumEl.setAttribute('role','alert')
   const d=modal(actionLabel,sumEl,btn(closeText,()=>d.close(),'primary'))
   if(onClose){
    d.dataset.customFocus='1'
    d.addEventListener('close',()=>{onClose()},{once:true})
   }
   return
  }
  toast(l==='en'?`${t(actionLabel)}: ${okList.length} item(s) updated.`:l==='ja'?`${t(actionLabel)}：${okList.length} 件完了しました。`:`${t(actionLabel)}完成，共处理 ${okList.length} 项。`)
  onClose?.()
  return
 }
 const listEl=h('ul','batchResultList')
 for(const f of badList){
  const label=names.get(String(f.id))||String(f.id)
  listEl.append(h('li','',`${label}：${batchFailureReason(f)}`))
 }
 const summary=l==='en'?`Succeeded: ${okList.length}, Failed: ${badList.length}`:l==='ja'?`成功 ${okList.length} 件・失敗 ${badList.length} 件`:`成功 ${okList.length} 项，失败 ${badList.length} 项`
 const sumEl=h('strong','',summary)
 sumEl.setAttribute('role','alert')
 const d=modal(actionLabel,sumEl,listEl,btn(closeText,()=>d.close(),'primary'))
 if(onClose){
  d.dataset.customFocus='1'
  d.addEventListener('close',()=>{onClose()},{once:true})
 }
}
function openBatchExtendModal(ids:string[],pol:LinkPolicy,names:Map<string,string>,onDone:(okIds:string[],fromOpenModal:boolean)=>void,onOutcomeClose?:(fromOpenModal:boolean)=>void,signal?:AbortSignal){
 const modeChoices:Data={}
 for(const d of [1,7,30]){
  if(d<=pol.maxDays)modeChoices['d'+d]=`延长 ${d} 天|Extend +${d} day${d>1?'s':''}|+${d} 日延長`
 }
 modeChoices.customDays='自定义延长天数|Custom days|任意の日数延長'
 modeChoices.customDate='统一延长至指定时间|Extend until date|指定日時まで延長'
 const modeSelect=select('extendMode',modeChoices,Object.keys(modeChoices)[0])
 const daysInput=input('days','number',String(Math.min(7,pol.maxDays)))
 daysInput.min='1';daysInput.max=String(pol.maxDays)
 const daysWrap=field('延长天数|Days to add|延長日数',daysInput)
 const dtInput=input('expiresAt','datetime-local')
 const dtWrap=field(labels.expiresAt,dtInput)
 const sync=()=>{
  const v=modeSelect.value
  daysWrap.hidden=v!=='customDays';daysInput.disabled=v!=='customDays'
  dtWrap.hidden=v!=='customDate';dtInput.disabled=v!=='customDate'
  if(v==='customDate'){
   const now=new Date(),maxDt=new Date(now.getTime()+pol.maxDays*86400000)
   dtInput.min=toLocalInputValue(new Date(now.getTime()+60000))
   dtInput.max=toLocalInputValue(maxDt)
   if(!dtInput.value)dtInput.value=toLocalInputValue(new Date(now.getTime()+Math.min(pol.defaultDays,pol.maxDays)*86400000))
  }
 }
 modeSelect.onchange=sync;sync()
 const titleText='批量延长有效期|Batch extend expiry|一括延長'
 const d=modal(titleText,topErrorForm(save,async()=>{
  const payload:Data={action:'extend',ids}
  const v=modeSelect.value
  if(v.startsWith('d')){
   payload.days=Number(v.slice(1))
  }else if(v==='customDays'){
   const n=Number(daysInput.value)
   if(!Number.isInteger(n)||n<1||n>pol.maxDays)throw Error(t(`请输入 1 到 ${pol.maxDays} 之间的天数|Enter a number of days between 1 and ${pol.maxDays}|1〜${pol.maxDays} の整数を入力してください`))
   payload.days=n
  }else{
   const ms=Date.parse(dtInput.value)
   if(!Number.isFinite(ms)||ms<=Date.now())throw Error(t('请选择晚于当前时间的到期时间|Choose an expiry time in the future|現在より後の日時を指定してください'))
   if(ms>Date.now()+pol.maxDays*86400000)throw Error(t(`到期时间不能超过 ${pol.maxDays} 天|Expiry cannot exceed ${pol.maxDays} days|有効期限は最大 ${pol.maxDays} 日までです`))
   payload.expiresAt=new Date(ms).toISOString()
  }
  const res=await post('/links/batch',payload)
  const wasOpen=d.open
  if(wasOpen){d.dataset.customFocus='1';d.close()}
  if(signal?.aborted)return
  const okIds=(Array.isArray(res.succeeded)?res.succeeded:[]).map((x:Data)=>String(x.id))
  onDone(okIds,wasOpen)
  showLinkBatchOutcome(titleText,res,names,()=>onOutcomeClose?.(wasOpen),ids.length)
 },
  hint(policyHintText(pol)),
  hint('每条链接在原到期时间（若已过期则从当前时间）基础上顺延；延长后超出最长期限、永久链接或已撤销项将逐条报错且不影响其他项。|Each link extends from its current expiry (or now if expired). Items exceeding the maximum lifetime, permanent links, or revoked links are reported individually without blocking others.|各リンクの現在期限（期限切れは現在時刻）から延長します。最大日数超過・無期限・失効済みの項目は個別に報告され、他項目の処理を妨げません。'),
  field('延长方式|Extend method|延長方法',modeSelect),
  daysWrap,
  dtWrap
 ))
}

export function shares(signal?:AbortSignal){
 const statusLive=h('span','srOnly')
 statusLive.setAttribute('aria-live','polite')
 const announce=(msg:string)=>{statusLive.textContent='';queueMicrotask(()=>{if(!signal?.aborted)statusLive.textContent=msg})}
 const box=div(),batchBar=h('div','row linkBatchBar'),createNotice=h('div','envNotice stack')
 batchBar.hidden=true
 createNotice.hidden=true
 createNotice.setAttribute('role','status')
 const filter=select('status',{'':'全部|All|すべて',active:'生效中|Active|有効',soon:'即将过期|Expiring|期限間近',expired:'已过期/用尽|Expired / limit reached|期限切れ・上限',revoked:'已撤销|Revoked|失効'})
 filter.setAttribute('aria-label',t('按状态筛选|Filter by status|ステータスで絞り込み'))
 const selectedIds=new Set<string>()
 const linksCopySession=createLinkCopySession(signal)
 let loadSeq=0,tabGen=0,filterGen=0,selGen=0,loadCtrl:AbortController|null=null,currentInternal=false
 let linksLoaded=false,linksLoading=false,linksLoadErr=false
 let latestRows:Data[]=[],latestVisible:Data[]=[],latestPolicy:LinkPolicy=normalizePolicy()
 let latestOwnedShareIds:string[]=[],latestReceivedShareIds:string[]=[]
 let pendingFocusKey:string|null=null
 signal?.addEventListener('abort',()=>{tabGen++;loadCtrl?.abort();loadCtrl=null;linksCopySession.cancel()},{once:true})
 const rowNames=()=>{
  const m=new Map<string,string>()
  for(const r of latestRows)m.set(String(r.id),String(r.fileName||r.name||r.id))
  return m
 }
 const findFocusTarget=(key:string):HTMLElement|null=>{
  for(const el of [batchBar,box]){
   for(const node of el.querySelectorAll<HTMLElement>('[data-link-focus]')){
    if(node.dataset.linkFocus===key&&!(node as HTMLButtonElement).disabled&&!node.hidden)return node
   }
  }
  return null
 }
 const restoreFocus=(overrideKey?:string)=>{
  const key=overrideKey||pendingFocusKey
  if(!key||signal?.aborted||document.querySelector('dialog[open]'))return
  pendingFocusKey=null
  const exact=findFocusTarget(key)
  if(exact&&exact.isConnected){exact.focus({preventScroll:true});return}
  if(key==='reload'&&reloadBtn.isConnected){reloadBtn.focus({preventScroll:true});return}
  if(key.startsWith('batch:')){
   const batchFallback=batchBar.hidden?null:batchBar.querySelector<HTMLButtonElement>('button:not(:disabled)')
   if(batchFallback?.isConnected){batchFallback.focus({preventScroll:true});return}
  }
  const listFallback=box.querySelector<HTMLElement>('input[name="linkSelected"]:not(:disabled),button:not(:disabled)')
  if(listFallback?.isConnected){listFallback.focus({preventScroll:true});return}
  const fallback=!currentInternal&&!filter.hidden&&filter.isConnected?filter:(currentInternal?usersTab:linksTab)
  if(fallback.isConnected)fallback.focus({preventScroll:true})
 }
 const nextLinkFocusAfter=(removedIds:Set<string>):string=>{
  const vis=latestVisible.map(r=>String(r.id))
  const firstIdx=vis.findIndex(k=>removedIds.has(k))
  if(firstIdx>=0){
   for(let i=firstIdx+1;i<vis.length;i++)if(!removedIds.has(vis[i]))return `check:${vis[i]}`
   for(let i=firstIdx-1;i>=0;i--)if(!removedIds.has(vis[i]))return `check:${vis[i]}`
  }
  return 'batch:pickAll'
 }
 const nextShareFocusAfter=(removedSid:string,isOwner:boolean):string=>{
  const group=isOwner?latestOwnedShareIds:latestReceivedShareIds
  const other=isOwner?latestReceivedShareIds:latestOwnedShareIds
  const idx=group.indexOf(removedSid)
  const suffix=isOwner?'save':'leave'
  if(idx>=0){
   if(idx+1<group.length)return `share:${group[idx+1]}:${suffix}`
   if(idx-1>=0)return `share:${group[idx-1]}:${suffix}`
  }
  if(other.length)return `share:${other[0]}:${isOwner?'leave':'save'}`
  return 'reload'
 }
 const confirmLinkBatch=(action:'revoke'|'delete',ids:string[],label:string,details:string,focusKey:string)=>{
  const names=rowNames()
  const startTabGen=tabGen,startSelGen=selGen,startFilterGen=filterGen
  let outcome:Data|null=null
  let finalized=false
  const finish=(fromClose:boolean)=>{
   if(finalized||!outcome||signal?.aborted)return
   finalized=true
   const okList:Data[]=Array.isArray(outcome.succeeded)?outcome.succeeded:[]
   if(!currentInternal&&tabGen===startTabGen&&selGen===startSelGen){
    for(const ok of okList)selectedIds.delete(String(ok.id))
   }
   const canRefocus=fromClose&&!currentInternal&&tabGen===startTabGen&&filterGen===startFilterGen
   if(!currentInternal&&tabGen===startTabGen){
    if(canRefocus)pendingFocusKey=focusKey
    void show(false)
   }
   showLinkBatchOutcome(label,outcome,names,()=>{if(canRefocus)restoreFocus(focusKey)},ids.length)
  }
  ask(label,details,async()=>{
   outcome=await post('/links/batch',{action,ids})
   if(!document.querySelector('dialog[open]'))finish(false)
  },()=>finish(true))
 }
 const syncBatchBar=()=>{
  if(currentInternal||!latestVisible.length){batchBar.hidden=true;return}
  batchBar.hidden=false
  const visIds=latestVisible.map(r=>String(r.id))
  const chosen=visIds.filter(k=>selectedIds.has(k))
  const allPicked=visIds.length>0&&chosen.length===visIds.length
  const pickAllBtn=btn(allPicked?'取消全选|Deselect all|選択解除':'全选当前筛选|Select filtered|表示中を全選択',()=>{
   selGen++
   if(allPicked)visIds.forEach(k=>selectedIds.delete(k))
   else visIds.forEach(k=>selectedIds.add(k))
   renderLinksList()
   batchBar.querySelector<HTMLButtonElement>('button')?.focus({preventScroll:true})
  },'outline')
  pickAllBtn.dataset.linkFocus='batch:pickAll'
  const countEl=h('small','muted',chosen.length+' '+t('项已选|selected|件選択中'))
  const extendBtn=btn('批量延长|Extend|一括延長',()=>{
   const chosenIds=[...chosen]
   const startTabGen=tabGen,startSelGen=selGen,startFilterGen=filterGen
   openBatchExtendModal(chosenIds,latestPolicy,rowNames(),(okIds,fromOpen)=>{
    if(signal?.aborted)return
    if(!currentInternal&&tabGen===startTabGen&&selGen===startSelGen){
     okIds.forEach(k=>selectedIds.delete(k))
    }
    if(!currentInternal&&tabGen===startTabGen){
     if(fromOpen&&filterGen===startFilterGen)pendingFocusKey='batch:pickAll'
     void show(false)
    }
   },fromOpen=>{
    if(fromOpen&&!signal?.aborted&&!currentInternal&&tabGen===startTabGen&&filterGen===startFilterGen){
     restoreFocus('batch:pickAll')
    }
   },signal)
  },'outline')
  extendBtn.dataset.linkFocus='batch:extend'
  const revokeBtn=btn('批量撤销|Revoke selected|一括失効',()=>{
   const chosenIds=[...chosen]
   const msg=t('确定撤销所选分享链接？撤销后链接立即失效并清除密文，保留历史记录与审计日志。|Revoke selected links? Access stops immediately and ciphertexts are cleared while keeping history records and audit logs.|選択した共有リンクを失効しますか？アクセスは即時停止し、履歴と監査ログは保持されます。')
   confirmLinkBatch('revoke',chosenIds,'批量撤销|Revoke selected|一括失効',`${chosenIds.length} ${t('项|items|件')} · ${msg}`,'batch:pickAll')
  },'outline')
  revokeBtn.dataset.linkFocus='batch:revoke'
  const removeBtn=btn(removeRecordLabel,()=>{
   const chosenIds=[...chosen]
   const focusAfter=nextLinkFocusAfter(new Set(chosenIds))
   const msg=t('仅从「我的分享」移除已撤销、已过期或次数已用尽的历史记录；生效中的链接将被拒绝且保持有效。移除后不可再复制、编辑或延长；后台访问与流量统计及审计日志仍按站点保留期限留存。|Removes only inactive historical records (revoked, expired, or exhausted) from My Links. Active links are rejected and stay active. Removed records cannot be copied, edited, or extended; admin visit/traffic statistics and audit logs remain per site retention policy.|失効済み・期限切れ・上限到達の履歴のみ「共有リンク」から削除します（有効なリンクは拒否され維持されます）。削除後はコピー・編集・延長できません。管理画面のアクセス・転送統計と監査ログは保持期間に従い保持されます。')
   confirmLinkBatch('delete',chosenIds,removeRecordLabel,`${chosenIds.length} ${t('项|items|件')} · ${msg}`,focusAfter)
  },'danger')
  removeBtn.dataset.linkFocus='batch:remove'
  extendBtn.disabled=!chosen.length
  revokeBtn.disabled=!chosen.length
  removeBtn.disabled=!chosen.length
  batchBar.replaceChildren(pickAllBtn,countEl,extendBtn,revokeBtn,removeBtn)
 }
 const renderLinksList=()=>{
  const listTabGen=tabGen
  linksCopySession.cancel()
  latestVisible=latestRows.filter(r=>{
   if(!filter.value)return true
   const st=linkState(r)
   if(filter.value==='expired')return st==='expired'||st==='exhausted'
   return st===filter.value
  })
  syncBatchBar()
  if(!latestVisible.length){
   box.replaceChildren(hint(empty))
   restoreFocus()
   return
  }
  box.replaceChildren(...latestVisible.map(r=>{
   const key='/links/'+id(r.id),rid=String(r.id),st=linkState(r),inactive=st==='revoked'||st==='expired'||st==='exhausted'
   const itemTitle=String(r.fileName||r.name||rid)
   const isSel=selectedIds.has(rid)
   const cb=input('linkSelected','checkbox',isSel)
   cb.className='checkInput'
   cb.dataset.linkCheck=rid
   cb.dataset.linkFocus=`check:${rid}`
   cb.setAttribute('aria-label',itemTitle)
   cb.onchange=()=>{
    selGen++
    if(cb.checked)selectedIds.add(rid);else selectedIds.delete(rid)
    renderLinksList()
    for(const el of box.querySelectorAll<HTMLInputElement>('input[name="linkSelected"]')){
     if(el.dataset.linkCheck===rid){el.focus({preventScroll:true});break}
    }
   }
   const cbBox=h('span','checkBox');cbBox.setAttribute('aria-hidden','true')
   const cbWrap=h('label','rowCheck inlineCheck',cb,cbBox)
   const fallbackSlot=h('div','stack')
   fallbackSlot.hidden=true
   const ops=row(...linkCopyButtons(r,()=>{
    if(signal?.aborted||currentInternal||tabGen!==listTabGen)return
    pendingFocusKey=`check:${rid}`
    void show(false)
   },linksCopySession,fallbackSlot,itemTitle,`act:${rid}`,signal))
   if(!r.revokedAt&&r.expiresAt&&st==='soon'){
    const quickDays=Math.min(latestPolicy.defaultDays,latestPolicy.maxDays)
    const qLabel=`一键延长 +${quickDays} 天|Quick extend +${quickDays}d|ワンクリック延長 +${quickDays}日`
    const quickBtn=btn(qLabel,async()=>{
     const startTabGen=tabGen,startSelGen=selGen,startFilterGen=filterGen
     const names=new Map<string,string>([[rid,itemTitle]])
     const res=await post('/links/batch',{action:'extend',ids:[rid],days:quickDays})
     if(signal?.aborted)return
     const okList:Data[]=Array.isArray(res.succeeded)?res.succeeded:[]
     if(okList.length&&!currentInternal&&tabGen===startTabGen&&selGen===startSelGen){
      selectedIds.delete(rid)
     }
     const canRefocus=!currentInternal&&tabGen===startTabGen&&filterGen===startFilterGen
     if(!currentInternal&&tabGen===startTabGen){
      if(canRefocus)pendingFocusKey=`check:${rid}`
      void show(false)
     }
     showLinkBatchOutcome('一键延长|Quick extend|ワンクリック延長',res,names,()=>{if(canRefocus)restoreFocus(`check:${rid}`)},1)
    },'primary')
    quickBtn.setAttribute('aria-label',`${t(qLabel)}：${itemTitle}`)
    quickBtn.dataset.linkFocus=`act:${rid}:quick`
    ops.append(quickBtn)
   }
   const editBtn=btn(editLabel,()=>{
    const startTabGen=tabGen,startFilterGen=filterGen
    editLinkModal(r,latestPolicy,()=>{
     if(signal?.aborted||currentInternal||tabGen!==startTabGen)return
     if(filterGen===startFilterGen)pendingFocusKey=`act:${rid}:edit`
     void show(false)
    })
   },'outline')
   editBtn.setAttribute('aria-label',`${t(editLabel)}：${itemTitle}`)
   editBtn.dataset.linkFocus=`act:${rid}:edit`
   const visitsBtn=btn('访问记录|Visits|アクセス履歴',()=>openLinkVisitsModal(rid,{label:itemTitle,signal}),'outline')
   visitsBtn.setAttribute('aria-label',`${t('访问记录|Visits|アクセス履歴')}：${itemTitle}`)
   visitsBtn.dataset.linkFocus=`act:${rid}:visits`
   ops.append(editBtn,visitsBtn)
   if(!r.revokedAt){
    const revBtn=btn(revoke,()=>{
     const startTabGen=tabGen,startSelGen=selGen,startFilterGen=filterGen
     let doneOnce=false
     const finishRevoke=(fromClose:boolean)=>{
      if(doneOnce||signal?.aborted)return
      doneOnce=true
      const msg=t('已撤销该分享链接。|Share link revoked.|共有リンクを失効しました。')
      toast(msg)
      announce(msg)
      if(!currentInternal&&tabGen===startTabGen&&selGen===startSelGen)selectedIds.delete(rid)
      if(!currentInternal&&tabGen===startTabGen){
       if(fromClose&&filterGen===startFilterGen)pendingFocusKey=`check:${rid}`
       void show(false)
      }
     }
     ask(revoke,`${r.name||r.fileName||''} · ${t('撤销后链接立即失效但保留记录与审计日志。|Revoking stops access immediately while preserving the record and audit log.|失効するとアクセスは即時停止し、履歴と監査ログは保持されます。')}`,async()=>{
      await del(key)
      if(!document.querySelector('dialog[open]'))finishRevoke(false)
     },()=>finishRevoke(true))
    },'danger')
    revBtn.setAttribute('aria-label',`${t(revoke)}：${itemTitle}`)
    revBtn.dataset.linkFocus=`act:${rid}:revoke`
    ops.append(revBtn)
   }
   if(inactive){
    const focusAfter=nextLinkFocusAfter(new Set([rid]))
    const delRecBtn=btn(removeRecordLabel,()=>{
     confirmLinkBatch('delete',[rid],removeRecordLabel,`${r.name||r.fileName||''} · ${t('将从「我的分享」移除该历史记录（不可再复制、编辑或延长），后台访问与流量统计及审计日志仍按站点保留期限留存。|Removes this historical link from My Links (cannot be copied, edited, or extended); admin visit/traffic statistics and audit logs are preserved per retention policy.|この履歴を「共有リンク」から削除します（再コピー・編集・延長不可）。管理画面の統計と監査ログは保持されます。')}`,focusAfter)
    },'outline')
    delRecBtn.setAttribute('aria-label',`${t(removeRecordLabel)}：${itemTitle}`)
    delRecBtn.dataset.linkFocus=`act:${rid}:remove`
    ops.append(delRecBtn)
   }
   const info:Data={...r};delete info.note
   const c=card(
    h('div','row linkCardHead',cbWrap,h('h3','wrap',r.fileName||r.name||r.username),linkStatusBadge(st)),
    r.note&&renderNote(String(r.note)),
    facts(info),
    ops,
    fallbackSlot
   )
   c.classList.add('linkCard')
   if(isSel)c.classList.add('selected')
   return c
  }))
  restoreFocus()
 }
 const show=async(internal:boolean,manual=false)=>{
  if(signal?.aborted)return
  linksCopySession.cancel()
  if(internal!==currentInternal){
   tabGen++
   pendingFocusKey=null
  }
  currentInternal=internal
  linksTab.className=internal?'outline':'primary'
  usersTab.className=internal?'primary':'outline'
  linksTab.setAttribute('aria-pressed',String(!internal))
  usersTab.setAttribute('aria-pressed',String(internal))
  filter.hidden=internal
  if(internal){selectedIds.clear();selGen++;batchBar.hidden=true;createNotice.hidden=true}
  else{linksLoading=true;linksLoadErr=false}
  loadCtrl?.abort()
  const ctrl=new AbortController()
  loadCtrl=ctrl
  const seq=++loadSeq
  const path=internal?'/shares':'/links'
  box.replaceChildren(h('div','loading',t('加载中…|Loading…|読み込み中…')))
  try{
   const res=await response(path,'GET',undefined,{},ctrl.signal)
   const resp:Data=res.status===204?{}:await res.json()
   if(seq!==loadSeq||ctrl.signal.aborted||signal?.aborted)return
   if(internal){
    const rows:Data[]=resp.items||[]
    const owned=rows.filter(r=>r.ownerId===state.user?.id)
    const received=rows.filter(r=>r.ownerId!==state.user?.id)
    latestOwnedShareIds=owned.map(r=>String(r.id))
    latestReceivedShareIds=received.map(r=>String(r.id))
    const permText=(p:unknown)=>t(p==='write'?permission.write:p==='read'?permission.read:String(p||'read'))
    const openLabel='打开文件夹|Open folder|フォルダを開く'
    const leaveLabel='退出共享|Leave share|共有から退出'
    const intro=hint('站内共享仅面向文件夹。调整权限或撤销后将尽快生效，对方已下载到设备的内容无法收回；退出共享不影响原文件夹及其中内容。|In-site sharing applies to folders only. Permission changes and revocations take effect promptly, though content already downloaded to another device cannot be recalled. Leaving a share does not affect the original folder.|サイト内共有はフォルダ単位で行います。権限変更や取り消しは速やかに反映されますが、端末へダウンロード済みの内容は回収できません。共有からの退出は元のフォルダに影響しません。')
    const renderCard=(r:Data,isOwner:boolean)=>{
     const sid=String(r.id),key=path+'/'+id(r.id),folderName=String(r.name||r.fileName||'')
     const peer=isOwner
      ?{username:r.username,displayName:r.userDisplayName,avatarUrl:r.userAvatarUrl}
      :{username:r.ownerUsername,displayName:r.ownerDisplayName,avatarUrl:r.ownerAvatarUrl}
     const peerLabel=String(peer.displayName||peer.username||'')
     const peerSub=peer.displayName&&peer.username&&peer.displayName!==peer.username?` (@${peer.username})`:''
     const ctxLabel=peerLabel?`${folderName} · ${peerLabel}`:folderName
     const finishShareChange=(startTabGen:number,msg:string,focusAfter:string,fromClose:boolean)=>{
      if(signal?.aborted)return
      toast(msg)
      announce(msg)
      window.dispatchEvent(new Event('fileschanged'))
      if(currentInternal&&tabGen===startTabGen){
       if(fromClose)pendingFocusKey=focusAfter
       void show(true)
      }
     }
     const run=async(fn:Action,msg:string,focusAfter:string)=>{
      const startTabGen=tabGen
      await fn()
      finishShareChange(startTabGen,msg,focusAfter,true)
     }
     const confirmShareDelete=(label:string,details:string,msg:string,focusAfter:string)=>{
      const startTabGen=tabGen
      let doneOnce=false
      const finish=(fromClose:boolean)=>{
       if(doneOnce||signal?.aborted)return
       doneOnce=true
       finishShareChange(startTabGen,msg,focusAfter,fromClose)
      }
      ask(label,details,async()=>{
       await del(key)
       if(!document.querySelector('dialog[open]'))finish(false)
      },()=>finish(true))
     }
     const ops=row()
     if(r.fileId){
      const openBtn=btn(openLabel,()=>go('files/'+id(String(r.fileId))),'outline')
      openBtn.setAttribute('aria-label',`${t(openLabel)}：${ctxLabel}`)
      openBtn.dataset.linkFocus=`share:${sid}:open`
      ops.append(openBtn)
     }
     if(isOwner){
      const e=select('permission',permission,r.permission)
      e.setAttribute('aria-label',`${folderName} · ${peerLabel} · ${t(labels.permission)}`)
      const saveBtn=btn(save,()=>{
       const nextPerm=e.value
       const nextPermTxt=permText(nextPerm)
       const l=lang()
       const msg=l==='en'
        ?`Updated "${peerLabel}" permission on "${folderName}" to ${nextPermTxt}.`
        :l==='ja'
         ?`「${folderName}」の「${peerLabel}」の権限を「${nextPermTxt}」に更新しました。`
         :`已将「${peerLabel}」对「${folderName}」的权限更新为${nextPermTxt}。`
       return run(()=>patch(key,{permission:nextPerm}),msg,`share:${sid}:save`)
      },'outline')
      saveBtn.setAttribute('aria-label',`${t(save)}：${ctxLabel}`)
      saveBtn.dataset.linkFocus=`share:${sid}:save`
      ops.append(e,saveBtn)
      const revokeConfirm=lang()==='en'
       ?`Revoke "${peerLabel}"'s access to "${folderName}"? Content already downloaded to their device cannot be recalled.`
       :lang()==='ja'
        ?`「${folderName}」に対する「${peerLabel}」の共有を取り消しますか？端末へダウンロード済みの内容は回収できません。`
        :`确定撤销「${peerLabel}」对「${folderName}」的站内共享？撤销后对方无法再访问，已下载到对方设备的内容无法收回。`
      const revokeDoneMsg=lang()==='en'
       ?`Revoked "${peerLabel}"'s access to "${folderName}".`
       :lang()==='ja'
        ?`「${folderName}」に対する「${peerLabel}」の共有を取り消しました。`
        :`已撤销「${peerLabel}」对「${folderName}」的站内共享。`
      const revBtn=btn(revoke,()=>confirmShareDelete(revoke,revokeConfirm,revokeDoneMsg,nextShareFocusAfter(sid,true)),'danger')
      revBtn.setAttribute('aria-label',`${t(revoke)}：${ctxLabel}`)
      revBtn.dataset.linkFocus=`share:${sid}:revoke`
      ops.append(revBtn)
     }else{
      const leaveConfirm=lang()==='en'
       ?`Leave shared folder "${folderName}"? You will lose access, while the original folder remains intact and the owner will be notified.`
       :lang()==='ja'
        ?`共有フォルダ「${folderName}」から退出しますか？アクセス権は失われますが、元のフォルダには影響せず、所有者に通知されます。`
        :`确定退出共享文件夹「${folderName}」？退出后将无法继续访问，不影响原文件夹内容，所有者将收到通知。`
      const leaveDoneMsg=lang()==='en'
       ?`Left shared folder "${folderName}".`
       :lang()==='ja'
        ?`共有フォルダ「${folderName}」から退出しました。`
        :`已退出共享文件夹「${folderName}」。`
      const lvBtn=btn(leaveLabel,()=>confirmShareDelete(leaveLabel,leaveConfirm,leaveDoneMsg,nextShareFocusAfter(sid,false)),'danger')
      lvBtn.setAttribute('aria-label',`${t(leaveLabel)}：${ctxLabel}`)
      lvBtn.dataset.linkFocus=`share:${sid}:leave`
      ops.append(lvBtn)
     }
     const meta=h('div','shareCardMeta',
      h('span','wrap',`${t(isOwner?'共享成员|Member|共有相手':'所有者|Owner|所有者')}：${peerLabel}${peerSub}`),
      h('span','detailBadge',permText(r.permission)),
      r.createdAt&&h('span','wrap',`${t(labels.sharedAt)}：${date(r.createdAt)}`)
     )
     return card(
      h('div','row shareCardHead',row(userAvatar(peer,'userAvatar'),h('h3','wrap',folderName)),!isOwner&&h('span','muted',t('与我共享|Shared with me|共有された項目'))),
      meta,
      typeof r.note==='string'&&r.note.trim()?renderPlainShareNote(r.note):null,
      ops
     )
    }
    if(!rows.length){
     box.replaceChildren(intro,hint(empty))
     restoreFocus()
     if(manual)announce(t('已刷新站内共享列表|In-site shares refreshed|サイト内共有を更新しました'))
     return
    }
    const sections:HTMLElement[]=[intro]
    if(owned.length){
     sections.push(h('section','stack shareManageSection',h('h3','',`${t('我共享出的文件夹|Folders I shared|共有したフォルダ')} (${owned.length})`),...owned.map(r=>renderCard(r,true))))
    }
    if(received.length){
     sections.push(h('section','stack shareManageSection',h('h3','',`${t('与我共享的文件夹|Folders shared with me|共有されたフォルダ')} (${received.length})`),...received.map(r=>renderCard(r,false))))
    }
    box.replaceChildren(...sections)
    restoreFocus()
    if(manual)announce(t('已刷新站内共享列表|In-site shares refreshed|サイト内共有を更新しました'))
    return
   }
   latestPolicy=normalizePolicy(resp.policy)
   if(state.user)state.user.linkPolicy=latestPolicy
   if(latestPolicy.allowCreate===false){
    const scope=latestPolicy.sources?.allowCreate==='user'?'user':'site'
    createNotice.replaceChildren(
     h('strong','',t('新建公开分享链接已暂停|Creating new public share links is disabled|公開共有リンクの新規作成は制限中')),
     h('p','wrap',linkCreateDisabledMessage(scope))
    )
    createNotice.hidden=false
   }else{
    createNotice.hidden=true
    createNotice.replaceChildren()
   }
   latestRows=resp.items||[]
   linksLoaded=true
   linksLoading=false
   linksLoadErr=false
   const existingIds=new Set(latestRows.map(r=>String(r.id)))
   for(const k of [...selectedIds])if(!existingIds.has(k))selectedIds.delete(k)
   renderLinksList()
   if(manual)announce(t('已刷新分享链接列表|Share links refreshed|共有リンクを更新しました'))
  }catch(e){
   if(seq!==loadSeq||ctrl.signal.aborted||signal?.aborted)return
   if(!internal){linksLoading=false;linksLoadErr=true}
   batchBar.hidden=true
   createNotice.hidden=true
   const errEl=h('div','error',message(e));errEl.role='alert'
   const retryBtn=btn(retry,()=>void show(internal,true))
   box.replaceChildren(errEl,retryBtn)
   if(manual&&retryBtn.isConnected)retryBtn.focus({preventScroll:true})
  }
 }
 filter.onchange=()=>{
  filterGen++
  pendingFocusKey=null
  if(!currentInternal&&linksLoaded&&!linksLoading&&!linksLoadErr){
   renderLinksList()
   const n=latestVisible.length
   const l=lang()
   announce(l==='en'?`${n} share link(s) shown`:l==='ja'?`${n} 件の共有リンクを表示中`:`当前筛选显示 ${n} 条分享链接`)
  }
 }
 const linksTab=btn('分享链接|Links|リンク',()=>void show(false))
 const usersTab=btn('站内共享|Users|ユーザー',()=>void show(true))
 const reloadBtn=btn('刷新|Refresh|更新',()=>{pendingFocusKey='reload';void show(currentInternal,true)},'outline')
 void show(false)
 return div(statusLive,row(linksTab,usersTab,filter,reloadBtn),createNotice,batchBar,box)
}
function formatPublicRemaining(expiresAt?:string):string{
 const l=lang()
 if(!expiresAt)return l==='en'?'No expiry':l==='ja'?'無期限':'永久有效'
 const ms=Date.parse(expiresAt)-Date.now()
 if(!Number.isFinite(ms))return date(expiresAt)
 if(ms<=0)return l==='en'?'Expired':l==='ja'?'期限切れ':'已过期'
 const totalMin=Math.max(1,Math.ceil(ms/60000))
 const days=Math.floor(totalMin/1440)
 const hours=Math.floor((totalMin%1440)/60)
 const mins=totalMin%60
 const rem=days>0
  ?(l==='en'?`${days}d ${hours}h left`:l==='ja'?`残り ${days} 日 ${hours} 時間`:`剩余 ${days} 天 ${hours} 小时`)
  :hours>0
   ?(l==='en'?`${hours}h ${mins}m left`:l==='ja'?`残り ${hours} 時間 ${mins} 分`:`剩余 ${hours} 小时 ${mins} 分钟`)
   :(l==='en'?`${mins}m left`:l==='ja'?`残り ${mins} 分`:`剩余 ${mins} 分钟`)
 return `${rem} (${date(expiresAt)})`
}
export function publicView(token:string,signal?:AbortSignal){
 interface PublicCrumb{id:string;name:string;viaSearch?:boolean}
 interface PublicBrowseReq{
  parent:string
  trail:PublicCrumb[]
  query:string
  order:'asc'|'desc'
  historyMode?:'push'|'replace'|'none'
  syncSearchInput?:boolean
  focusKind?:'heading'|'entry'|'search'|'sort'|'retry'|'refresh'
  focusEntryId?:string
 }
 interface PublicHistoryState{
  token:string
  parent:string
  trail:PublicCrumb[]
  query:string
  order:'asc'|'desc'
 }
 interface PublicFolderShell{
  parent:string
  headingEl:HTMLHeadingElement
  metaSlot:HTMLElement
  crumbSlot:HTMLElement
  backBtn:HTMLButtonElement
  sortBtn:HTMLButtonElement
  zipSlot:HTMLElement
  searchEl:HTMLInputElement
  searchIme:ReturnType<typeof trackIme>
  clearSearchBtn:HTMLButtonElement
  searchErrEl:HTMLParagraphElement
  listSlot:HTMLElement
  setSearchError:(msg:string)=>void
  syncClearBtn:()=>void
  syncSortBtn:(order:'asc'|'desc')=>void
 }
 const key='/public/'+id(token),box=div()
 const onlyNodes=(...xs:(Node|false|null|undefined)[]):Node[]=>xs.filter((x):x is Node=>Boolean(x))
 const mountRouteKey=location.hash||(location.pathname+location.search)
 const viewId='pv-'+(++publicShareViewSeq)
 let pendingPreviewClose:PublicPreviewCloseExpectation|null=null
 let deferredPreviewCommit:(()=>void)|null=null
 let activePreview:PublicActivePreviewHandle|null=null
 let pendingBrowseSync:{mode:'push'|'replace';snap:PublicHistoryState}|null=null
 let pendingBaseReplace:{baseEntryId:string;snap:PublicHistoryState}|null=null
 if(signal){
  publicShareSessions.set(viewId,{
   routeKey:mountRouteKey,
   onPreviewOpen:()=>{
    pendingPreviewClose=null
    deferredPreviewCommit=null
    pendingBrowseSync=null
   },
   setActivePreview:(handle)=>{activePreview=handle},
   clearActivePreview:(handle)=>{if(activePreview===handle)activePreview=null},
   hasPendingRelease:(previewToken)=>Boolean(pendingPreviewClose&&pendingPreviewClose.previewToken===previewToken),
   setDeferredPreviewCommit:(commit)=>{deferredPreviewCommit=commit},
   clearDeferredPreviewCommit:(commit)=>{if(deferredPreviewCommit===commit)deferredPreviewCommit=null},
   onPreviewReleaseStart:(previewToken,baseEntryId)=>{
    deferredPreviewCommit=null
    pendingPreviewClose={previewToken,baseEntryId}
   },
   onPreviewReleaseAbort:(previewToken)=>{
    if(pendingPreviewClose?.previewToken===previewToken)pendingPreviewClose=null
   }
  })
 }
 const readPublicHistoryState=(raw:unknown):PublicHistoryState|null=>{
  if(!raw||typeof raw!=='object')return null
  const st=(raw as Data).publicShareBrowse
  if(!st||typeof st!=='object')return null
  const rec=st as Data
  if(rec.token!==token||typeof rec.parent!=='string'||typeof rec.query!=='string')return null
  if(rec.order!=='asc'&&rec.order!=='desc')return null
  const trail:PublicCrumb[]=[]
  if(Array.isArray(rec.trail)){
   for(const item of rec.trail.slice(0,64)){
    if(!item||typeof item!=='object')continue
    const c=item as Data
    if(typeof c.id==='string'&&typeof c.name==='string'){
     trail.push({id:c.id,name:c.name,...(c.viaSearch===true?{viaSearch:true}:{})})
    }
   }
  }
  return {token,parent:rec.parent,trail,query:rec.query,order:rec.order}
 }
 const samePublicNavState=(a:Pick<PublicHistoryState,'parent'|'query'|'order'>,b:Pick<PublicHistoryState,'parent'|'query'|'order'>)=>
  a.parent===b.parent&&a.query===b.query&&a.order===b.order
 const writeBrowseHistory=(mode:'push'|'replace',snap:PublicHistoryState)=>{
  if(signal?.aborted||!box.isConnected)return
  if((location.hash||(location.pathname+location.search))!==mountRouteKey)return
  try{
   const cur=readPublicHistoryState(history.state)
   const effectiveMode=mode==='push'&&cur&&samePublicNavState(cur,snap)?'replace':mode
   const baseState=cloneHistoryStateObject(history.state)
   const curInst=typeof baseState.publicShareInstance==='string'?baseState.publicShareInstance:''
   const curEntryId=typeof baseState.publicShareEntryId==='string'?baseState.publicShareEntryId:''
   delete baseState.publicPreviewToken
   delete baseState.publicPreviewId
   delete baseState.publicPreviewBaseId
   baseState.publicShareInstance=viewId
   baseState.publicShareEntryId=effectiveMode==='replace'&&curInst===viewId&&curEntryId?curEntryId:('pe-'+(++publicShareEntrySeq))
   baseState.publicShareBrowse=snap
   if(effectiveMode==='push')history.pushState(baseState,'',location.href)
   else history.replaceState(baseState,'',location.href)
  }catch{}
 }
 const syncHistory=(mode:'push'|'replace'|'none',snap:PublicHistoryState)=>{
  if(mode==='none'||signal?.aborted||!box.isConnected)return
  if((location.hash||(location.pathname+location.search))!==mountRouteKey)return
  const cur=readPublicHistoryState(history.state)
  const effectiveMode:'push'|'replace'=mode==='push'&&cur&&samePublicNavState(cur,snap)?'replace':mode
  if(pendingPreviewClose){
   const nextMode:'push'|'replace'=pendingBrowseSync?.mode==='push'||effectiveMode==='push'?'push':'replace'
   pendingBrowseSync={mode:nextMode,snap}
   return
  }
  if(activePreview&&activePreview.isOpen()){
   const res=activePreview.onBrowseSync(effectiveMode,snap)
   if(res==='pushed'){
    pendingBaseReplace=null
    return
   }
   if(res==='deferred_replace'){
    const baseId=activePreview.getBaseEntryId()
    pendingBaseReplace=baseId?{baseEntryId:baseId,snap}:null
    return
   }
  }
  pendingBaseReplace=null
  writeBrowseHistory(effectiveMode,snap)
 }
 let browseCtrl:AbortController|null=null
 let browseSeq=0
 let pubSearchErrSeq=0
 let activeReq:PublicBrowseReq|null=null
 let failedReq:PublicBrowseReq|null=null
 let folderShell:PublicFolderShell|null=null
 let committed:{parent:string;trail:PublicCrumb[];query:string;order:'asc'|'desc'}={parent:'',trail:[],query:'',order:'asc'}
 signal?.addEventListener('abort',()=>{browseSeq++;browseCtrl?.abort();browseCtrl=null;activeReq=null;failedReq=null;folderShell=null;pendingPreviewClose=null;deferredPreviewCommit=null;pendingBrowseSync=null;pendingBaseReplace=null;activePreview=null;publicShareSessions.delete(viewId)},{once:true})
 const canFocusBox=()=>!signal?.aborted&&box.isConnected&&!document.querySelector('dialog[open]')
 const publicPrivacyNotice='访问声明：本分享页会按站点策略记录访问时间、操作、来源地址（可按站点设置截断）与浏览器类型，详见隐私政策。|Notice: Visits to this share page (time, action, source address subject to site truncation settings, and browser type) are logged per the Privacy Policy.|お知らせ：この共有ページへのアクセス（日時・操作・サイト設定に応じた接続元アドレス・ブラウザ種別）はプライバシーポリシーに従い記録されます。'
 const renderCrumbs=(crumbs:PublicCrumb[],order:'asc'|'desc',allowClickCurrent=false):HTMLElement|null=>{
  if(crumbs.length<2)return null
  const nav=h('nav','row')
  nav.setAttribute('aria-label',t('当前目录路径|Current folder path|現在のフォルダ階層'))
  for(let idx=0;idx<crumbs.length;idx++){
   const c=crumbs[idx]
   if(idx>0){
    const sep=h('span','muted','/')
    sep.setAttribute('aria-hidden','true')
    nav.append(sep)
   }
   const isLast=idx===crumbs.length-1
   if(isLast&&!allowClickCurrent){
    const curEl=h('span','wrap',c.name)
    curEl.setAttribute('aria-current','page')
    nav.append(curEl)
   }else{
    const targetTrail=crumbs.slice(0,idx+1)
    const nextChildId=crumbs[idx+1]?.id
    const cBtn=btn('',()=>void browse({
     parent:c.id,
     trail:targetTrail,
     query:'',
     order:activeReq?activeReq.order:failedReq?failedReq.order:(committed.order||order),
     historyMode:'push',
     syncSearchInput:true,
     focusKind:nextChildId?'entry':'heading',
     focusEntryId:nextChildId
    }))
    cBtn.textContent=c.name
    nav.append(cBtn)
   }
  }
  return nav
 }
 const createFolderShell=(parent:string,initialQuery:string,initialOrder:'asc'|'desc'):PublicFolderShell=>{
  const headingEl=h('h2','wrap','')
  headingEl.tabIndex=-1
  const metaSlot=h('div','stack')
  const crumbSlot=h('div','stack')
  const currentTarget=()=>(activeReq&&activeReq.parent===parent)?activeReq:(failedReq&&failedReq.parent===parent)?failedReq:committed
  const backBtn=btn(back,()=>{
   if(signal?.aborted||!box.isConnected)return
   if(committed.query){clearSearch();return}
   const curTrail=committed.trail
   const prevTrail=curTrail.length>1?curTrail.slice(0,-1):[]
   const prevParent=prevTrail.length?prevTrail[prevTrail.length-1].id:''
   const curOrder=currentTarget().order
   void browse({
    parent:prevParent,
    trail:prevTrail,
    query:'',
    order:curOrder,
    historyMode:'push',
    syncSearchInput:true,
    focusKind:committed.parent?'entry':'heading',
    focusEntryId:committed.parent||undefined
   })
  })
  backBtn.hidden=!parent
  const syncSortBtn=(order:'asc'|'desc')=>{
   sortBtn.textContent=t(order==='asc'?'名称 A→Z|Name A→Z|名前 A→Z':'名称 Z→A|Name Z→A|名前 Z→A')
  }
  const sortBtn=btn(
   initialOrder==='asc'?'名称 A→Z|Name A→Z|名前 A→Z':'名称 Z→A|Name Z→A|名前 Z→A',
   ()=>{
    const baseState=currentTarget()
    const nextOrder:'asc'|'desc'=baseState.order==='asc'?'desc':'asc'
    const curQuery=baseState.query
    const pendingHist=(activeReq&&activeReq.parent===parent)?activeReq.historyMode:(failedReq&&failedReq.parent===parent)?failedReq.historyMode:undefined
    const nextHistMode:'push'|'replace'=pendingHist==='push'?'push':'replace'
    syncSortBtn(nextOrder)
    void browse({parent:committed.parent,trail:committed.trail,query:curQuery,order:nextOrder,historyMode:nextHistMode,syncSearchInput:true,focusKind:'sort'})
   },
   'outline',
   '切换名称排序方向|Toggle name sort order|名前順を切替'
  )
  const zipSlot=h('span','')
  const searchEl=input('q','search',initialQuery)
  searchEl.autocomplete='off'
  searchEl.placeholder=t('搜索当前链接内文件名…|Search files in this share…|この共有内のファイル名を検索…')
  searchEl.setAttribute('aria-label',searchEl.placeholder)
  const searchIme=trackIme(searchEl,signal)
  const searchErrEl=h('p','error wrap')
  searchErrEl.id='pub-search-err-'+(++pubSearchErrSeq)
  searchErrEl.role='alert'
  searchErrEl.hidden=true
  const setSearchError=(msg:string)=>{
   if(msg){
    searchErrEl.textContent=msg
    searchErrEl.hidden=false
    searchEl.setAttribute('aria-invalid','true')
    searchEl.setAttribute('aria-describedby',searchErrEl.id)
   }else{
    searchErrEl.textContent=''
    searchErrEl.hidden=true
    searchEl.removeAttribute('aria-invalid')
    searchEl.removeAttribute('aria-describedby')
   }
  }
  const clearSearchBtn=btn('清空|Clear|クリア',()=>clearSearch(),'outline')
  const syncClearBtn=()=>{
   clearSearchBtn.hidden=!(searchEl.value!==''||currentTarget().query!=='')
  }
  const runSearch=()=>{
   searchIme.clearRecent()
   const next=searchEl.value.trim()
   if(countUnicodeChars(next)>100){
    setSearchError(t('搜索关键词不能超过 100 个字符|Search query cannot exceed 100 characters|検索キーワードは100文字以内で入力してください'))
    if(canFocusBox()&&searchEl.isConnected)searchEl.focus({preventScroll:true})
    return
   }
   setSearchError('')
   const curOrder=currentTarget().order
   void browse({parent:committed.parent,trail:committed.trail,query:next,order:curOrder,historyMode:'push',syncSearchInput:true,focusKind:'search'})
  }
  const clearSearch=()=>{
   searchIme.clearRecent()
   searchEl.value=''
   setSearchError('')
   const baseState=currentTarget()
   const hadFailedSameDir=Boolean(failedReq&&failedReq.parent===parent)
   const hadActiveQuery=baseState.query!==''||hadFailedSameDir
   const curOrder=baseState.order
   const nextHistMode:'push'|'replace'=hadFailedSameDir&&failedReq?.historyMode==='none'?'replace':'push'
   if(hadActiveQuery){
    void browse({parent:committed.parent,trail:committed.trail,query:'',order:curOrder,historyMode:nextHistMode,syncSearchInput:true,focusKind:'search'})
   }else{
    syncClearBtn()
   }
   if(canFocusBox()&&searchEl.isConnected)searchEl.focus({preventScroll:true})
  }
  const searchBtn=btn('搜索|Search|検索',runSearch,'outline')
  searchEl.addEventListener('input',ev=>{
   syncClearBtn()
   if(searchIme.active||(ev instanceof InputEvent&&ev.isComposing))return
   if(countUnicodeChars(searchEl.value.trim())<=100)setSearchError('')
  })
  searchEl.addEventListener('compositionend',()=>{
   syncClearBtn()
   if(countUnicodeChars(searchEl.value.trim())<=100)setSearchError('')
  })
  searchEl.addEventListener('keydown',ev=>{
   if(ev.key==='Enter'){
    if(!searchIme.guard(ev)){ev.preventDefault();runSearch()}
   }else if(ev.key==='Escape'||(ev.code==='Escape'&&imeEvent(ev))){
    if(searchIme.guard(ev)){
     if(ev.key==='Escape')ev.preventDefault()
     ev.stopPropagation()
    }
   }else if(!searchIme.active&&!imeEvent(ev)){
    searchIme.clearRecent()
   }
  })
  searchEl.addEventListener('search',()=>{
   if(searchIme.active)return
   if(searchEl.value==='')clearSearch()
  })
  const listSlot=h('div','stack')
  const folderTools=div(
   crumbSlot,
   row(backBtn,sortBtn,zipSlot),
   row(searchEl,searchBtn,clearSearchBtn),
   searchErrEl
  )
  box.replaceChildren(headingEl,metaSlot,folderTools,listSlot,hint(publicPrivacyNotice))
  syncClearBtn()
  return {
   parent,headingEl,metaSlot,crumbSlot,backBtn,sortBtn,zipSlot,
   searchEl,searchIme,clearSearchBtn,searchErrEl,listSlot,
   setSearchError,syncClearBtn,syncSortBtn
  }
 }
 const renderTerminalState=(err:ApiError,focusHeading:boolean)=>{
  folderShell=null
  failedReq=null
  pendingBrowseSync=null
  pendingBaseReplace=null
  const isExpired=err.status===410&&err.data?.reason==='expired'
  const isLimit=err.status===410&&err.code==='limit'
  const heading=isExpired
   ?'分享链接已过期|Share link expired|共有リンクの期限切れ'
   :isLimit
    ?'访问次数已用完|Access limit reached|アクセス上限到達'
    :err.status===410
     ?'分享链接已失效|Share link unavailable|共有リンクは無効です'
     :'找不到分享内容|Share link not found|共有リンクが見つかりません'
  const detailText=isExpired
   ?'链接已过期，请联系分享者重新获取。|This link has expired. Contact the sharer for a new link.|リンクは期限切れです。共有元に再発行をご依頼ください。'
   :isLimit
    ?'分享访问次数已用完，请联系分享者重新获取。|This share link has reached its access limit. Contact the sharer for a new link.|この共有リンクのアクセス上限に達しました。共有元へお問い合わせください。'
    :err.status===410
     ?'此分享链接已失效或已被撤销，请联系分享者重新获取。|This share link is no longer valid or has been revoked. Contact the sharer for a new link.|この共有リンクは無効または取り消されました。共有元に再発行をご依頼ください。'
     :'找不到此分享链接，可能已撤销、已删除或地址有误。|This share link could not be found. It may have been revoked, deleted, or mistyped.|この共有リンクは見つかりませんでした。取り消し・削除されたかURLに誤りがある可能性があります。'
  const visual=state.site.mascot!==false
   ?img('/brand/yoko-full.webp','smallMascot')
   :(()=>{const ic=h('span','pubStateIcon',isExpired?'⏱':err.status===410?'✕':'?');ic.setAttribute('aria-hidden','true');return ic})()
  const stHeading=title(heading)
  stHeading.tabIndex=-1
  const stBox=h('div','blank stack pubStateBox',visual,stHeading,hint(detailText))
  stBox.setAttribute('role','status')
  box.replaceChildren(stBox,hint(publicPrivacyNotice))
  if(focusHeading&&canFocusBox())stHeading.focus({preventScroll:true})
 }
 const browse=async(req:PublicBrowseReq):Promise<void>=>{
  if(signal?.aborted)return
  browseCtrl?.abort()
  const ctrl=new AbortController()
  browseCtrl=ctrl
  const seq=++browseSeq
  const reqTrail=req.trail.map(c=>({...c}))
  failedReq=null
  activeReq={...req,trail:reqTrail}
  const reuseShell=Boolean(folderShell&&folderShell.parent===req.parent&&folderShell.listSlot.isConnected)
  if(reuseShell&&folderShell){
   if(req.syncSearchInput){
    folderShell.searchIme.clearRecent()
    folderShell.searchEl.value=req.query
    folderShell.setSearchError('')
   }
   folderShell.syncSortBtn(req.order)
   folderShell.syncClearBtn()
   folderShell.listSlot.replaceChildren(h('div','loading',t('加载中…|Loading…|読み込み中…')))
  }else{
   folderShell=null
   box.replaceChildren(h('div','loading',t('加载中…|Loading…|読み込み中…')))
  }
  // A slow search must not pull focus back from a newer interaction.
  const requestFocus=document.activeElement
  const canFocusResult=()=>canFocusBox()&&(document.activeElement===requestFocus||document.activeElement===document.body)
  try{
   // LNK-10 searches the whole share. Keep the originating folder in
   // navigation state for Clear, without narrowing the search request.
   const params:Record<string,string>={order:req.order}
   if(req.query)params.q=req.query
   else params.parentId=req.parent
   const r=await api(key+query(params),'GET',undefined,ctrl.signal)
   if(seq!==browseSeq||ctrl.signal.aborted||signal?.aborted||!box.isConnected)return
   const rootName=String(r.file?.name||'')
   let nextTrail:PublicCrumb[]
   if(!req.parent){
    nextTrail=[{id:'',name:rootName}]
   }else if(req.query){
    nextTrail=reqTrail
   }else if(reqTrail.length){
    nextTrail=reqTrail.map((c,i)=>i===reqTrail.length-1&&!c.viaSearch&&rootName?{...c,name:rootName}:c)
    if(nextTrail[nextTrail.length-1].id!==req.parent){
     nextTrail.push({id:req.parent,name:rootName})
    }
   }else{
    nextTrail=[{id:'',name:t('根目录|Root|ルート')},{id:req.parent,name:rootName}]
   }
   committed={parent:req.parent,trail:nextTrail,query:req.query,order:req.order}
   failedReq=null
   const currentParent=req.parent
   const currentTrail=nextTrail.map(c=>({...c}))
   const currentQuery=req.query
   const resultTrail=currentQuery?[{id:'',name:rootName}]:currentTrail
   const currentOrder=req.order
   const rawAll:Entry[]=r.file.kind==='file'?[r.file]:(Array.isArray(r.items)?r.items:[])
   const seenIds=new Set<string>()
   const all:Entry[]=[]
   for(const item of rawAll){
    if(!item||typeof item.id!=='string'||seenIds.has(item.id))continue
    seenIds.add(item.id)
    all.push(item)
   }
   const previewableFiles=all.filter(y=>y.kind==='file'&&y.unavailable!==true)
   const offInfo=r.officePreview&&typeof r.officePreview==='object'?r.officePreview:undefined
   const hasOffice=all.some(y=>y.kind==='file'&&category(y)==='office')
   const offState=String(offInfo?.state||'')
   const officeNotice=hasOffice&&(offState==='disabled'||offState==='unavailable')
    ?h('p','envNotice wrap',t(r.previewOnly
      ?'当前站点暂不支持 Office 文档在线预览，且此链接设为仅预览模式（未开放下载）。如需查看，请联系分享者开放下载或提供 PDF 版本。|Office online preview is currently unavailable on this site, and this link is set to preview-only (downloads disabled). Ask the sharer to enable downloads or share a PDF copy.|このサイトでは現在 Office 文書のオンラインプレビューを利用できず、このリンクはプレビュー専用（ダウンロード無効）です。共有元にダウンロード許可または PDF 版をご依頼ください。'
      :offState==='disabled'
       ?'站点未开启 Office 文档在线预览，您可以直接下载原文件到本地查看。|Office online preview is turned off on this site. Download the original file to view it locally.|このサイトでは Office 文書のオンラインプレビューが無効です。元ファイルをダウンロードしてご覧ください。'
       :'当前站点暂不支持 Office 文档在线预览，您可以直接下载原文件到本地查看。|Office online preview is currently unavailable on this site. Download the original file to view it locally.|このサイトでは現在 Office 文書のオンラインプレビューを利用できません。元ファイルをダウンロードしてご覧ください。'))
    :null
   const metaParts:string[]=[]
   if(typeof r.sharerName==='string'&&r.sharerName.trim()){
    metaParts.push(`${t('分享者|Shared by|共有者')}：${r.sharerName.trim()}`)
   }
   if(r.file.kind==='file'&&typeof r.file.size==='number'){
    metaParts.push(`${t(labels.size)}：${size(r.file.size)}`)
   }
   metaParts.push(`${t(labels.expiresAt)}：${formatPublicRemaining(r.expiresAt?String(r.expiresAt):undefined)}`)
   const metaLine=hint(metaParts.join(' · '))
   metaLine.classList.add('wrap')
   const entries=all.map(x=>{
    const isUnavail=x.kind==='file'&&x.unavailable===true
    const unavailHint=t('该文件当前暂时不可用，无法打开、预览或下载。|This file is temporarily unavailable and cannot be opened, previewed, or downloaded.|このファイルは現在一時的に利用できないため、開く・プレビュー・ダウンロードはできません。')
    const openBtn=btn('',()=>{
     if(seq!==browseSeq||signal?.aborted||!box.isConnected)return
     if(isUnavail){toast(unavailHint,true);return}
     if(x.kind==='folder'){
      const relPath=currentQuery&&x.path?String(x.path):''
      const crumbName=relPath?`${relPath} / ${x.name}`:x.name
      void browse({
       parent:x.id,
       trail:[...resultTrail,{id:x.id,name:crumbName,viaSearch:Boolean(currentQuery)}],
       query:'',
       order:currentOrder,
       historyMode:'push',
       syncSearchInput:true,
       focusKind:'heading'
      })
      return
     }
     preview(x,previewableFiles,key,r.previewOnly,()=>{if(seq!==browseSeq||signal?.aborted||!box.isConnected||(location.hash||(location.pathname+location.search))!==mountRouteKey)return;void browse({parent:currentParent,trail:currentTrail,query:currentQuery,order:currentOrder,historyMode:'none',focusKind:'heading'})},offInfo,{
      publicSessionId:viewId,
      onExit:last=>{
       if(signal?.aborted||!box.isConnected||document.querySelector('dialog[open]')||(location.hash||(location.pathname+location.search))!==mountRouteKey)return
       if(!activeReq&&!failedReq&&committed.parent===currentParent&&committed.query===currentQuery){
        for(const el of box.querySelectorAll<HTMLButtonElement>('[data-pub-entry-id]')){
         if(el.dataset.pubEntryId===last.id&&!el.disabled){el.scrollIntoView({block:'nearest'});el.focus({preventScroll:true});return}
        }
       }
       const pwdEl=box.querySelector<HTMLInputElement>('input[name="password"]:not(:disabled)')
       if(pwdEl?.isConnected){pwdEl.scrollIntoView({block:'nearest'});pwdEl.focus({preventScroll:true});return}
       if(failedReq){
        const errFocus=(folderShell?.listSlot||box).querySelector<HTMLElement>('button:not(:disabled)')||folderShell?.headingEl||box.querySelector<HTMLElement>('h2')
        if(errFocus?.isConnected){errFocus.scrollIntoView({block:'nearest'});errFocus.focus({preventScroll:true});return}
       }
       const fallbackEl=(seq===browseSeq?box.querySelector<HTMLElement>('[data-pub-entry-id]:not(:disabled)'):null)||folderShell?.headingEl||box.querySelector<HTMLElement>('[data-pub-entry-id]:not(:disabled)')||box.querySelector<HTMLElement>('h2')
       if(fallbackEl?.isConnected){fallbackEl.scrollIntoView({block:'nearest'});fallbackEl.focus({preventScroll:true})}
      }
     })
    })
    openBtn.textContent=(x.kind==='folder'?'▰ ':'')+x.name
    openBtn.dataset.pubEntryId=x.id
    if(isUnavail){
     openBtn.disabled=true
     openBtn.setAttribute('aria-disabled','true')
     openBtn.setAttribute('aria-label',`${x.name}（${t('暂时不可用|Temporarily unavailable|一時的に利用不可')}）`)
     openBtn.title=unavailHint
    }
    const unavailTag=isUnavail?h('span','stateTag bad poolTag','! '+t('暂时不可用|Temporarily unavailable|一時的に利用不可')):null
    const sizeTag=x.kind==='file'&&typeof x.size==='number'?h('small','muted',size(x.size)):null
    const pathTag=currentQuery&&x.path?h('small','muted wrap','/'+String(x.path)):null
    const dlBtn=!r.previewOnly?(()=>{
     const b=btn(downloadText,()=>x.kind==='folder'?downloadFolderBundle(key+'/download'+query({fileId:x.id}),x.name+'.zip',x.name,undefined,{signal,onAccessLost:()=>{if(seq!==browseSeq||signal?.aborted||!box.isConnected||(location.hash||(location.pathname+location.search))!==mountRouteKey)return;void browse({parent:currentParent,trail:currentTrail,query:currentQuery,order:currentOrder,historyMode:'none',focusKind:'heading'})}}):download(base+key+'/download'+query({fileId:x.id}),x.name),'end outline',x.kind==='folder'?'打包下载（ZIP 流，不支持断点续传）|Download folder as ZIP stream (resuming not supported)|フォルダをZIPストリームでダウンロード（再開非対応）':'')
     b.setAttribute('aria-label',`${t(x.kind==='folder'?'打包下载|Download folder (.zip)|フォルダをZIPダウンロード':downloadText)}：${x.name}${isUnavail?'（'+t('暂时不可用|Temporarily unavailable|一時的に利用不可')+'）':''}`)
     if(isUnavail){
      b.disabled=true
      b.setAttribute('aria-disabled','true')
      b.title=unavailHint
     }
     return b
    })():null
    return row(openBtn,unavailTag,sizeTag,pathTag,dlBtn)
   })
   const hasUnavailable=all.some(y=>y.kind==='file'&&y.unavailable===true)
   const allUnavailable=!currentQuery&&!r.hasMore&&all.length>0&&all.every(y=>y.kind==='file'&&y.unavailable===true)
   const pubUnavailNotice=hasUnavailable?(()=>{
    const noticeText=r.file.kind==='file'
     ?'! 该文件当前暂时不可用，暂不能打开、预览或下载；请稍后刷新状态或联系分享者。|! This file is temporarily unavailable and cannot be opened, previewed, or downloaded. Refresh status later or contact the sharer.|! このファイルは現在一時的に利用できないため、開く・プレビュー・ダウンロードはできません。後で状態を更新するか共有元へご連絡ください。'
     :allUnavailable
      ?'! 当前文件夹内全部文件暂时不可用，暂不能打开、预览或下载；请稍后刷新状态或联系分享者。|! All files in this folder are temporarily unavailable and cannot be opened, previewed, or downloaded. Refresh status later or contact the sharer.|! このフォルダ内の全ファイルが一時的に利用できないため、開く・プレビュー・ダウンロードはできません。後で状態を更新するか共有元へご連絡ください。'
      :'! 部分文件当前暂时不可用，暂不能打开、预览或下载，其他文件不受影响；请稍后刷新状态或联系分享者。|! Some files are temporarily unavailable and cannot be opened, previewed, or downloaded; other files are unaffected. Refresh status later or contact the sharer.|! 一部のファイルは現在一時的に利用できないため、開く・プレビュー・ダウンロードはできません（他のファイルには影響しません）。後で状態を更新するか共有元へご連絡ください。'
    const refBtn=btn('刷新状态|Refresh status|状態を更新',()=>void browse({parent:currentParent,trail:currentTrail,query:currentQuery,order:currentOrder,historyMode:'replace',focusKind:'refresh'}),'outline')
    refBtn.dataset.pubRefresh='1'
    const n=h('div','envNotice stack',h('p','wrap',t(noticeText)),row(refBtn))
    n.setAttribute('role','status')
    return n
   })():null
   const previewOnlyHint=r.previewOnly?hint('仅预览（仅隐藏下载入口，无法阻止截图或录屏）|Preview only (hides download controls only; cannot prevent screenshots or recording)|プレビューのみ（ダウンロードボタンを隠すのみで、画面キャプチャは防げません）'):null
   const noteEl=r.note?renderNote(String(r.note)):null
   const crumbNav=r.file.kind==='folder'?renderCrumbs(resultTrail,currentOrder):null
   let headingEl:HTMLHeadingElement
   let searchInputEl:HTMLInputElement|null=null
   let sortBtnEl:HTMLButtonElement|null=null
   if(r.file.kind==='folder'){
    syncHistory(req.historyMode||'none',{token,parent:currentParent,trail:currentTrail,query:currentQuery,order:currentOrder})
    const shell=folderShell&&folderShell.parent===currentParent&&folderShell.listSlot.isConnected
     ?folderShell
     :(folderShell=createFolderShell(currentParent,currentQuery,currentOrder))
    headingEl=shell.headingEl
    headingEl.textContent=rootName
    shell.metaSlot.replaceChildren(...onlyNodes(metaLine,noteEl,previewOnlyHint))
    shell.crumbSlot.replaceChildren(...(crumbNav?[crumbNav]:[]))
    shell.crumbSlot.hidden=!crumbNav
    shell.backBtn.hidden=!currentParent
    shell.syncSortBtn(currentOrder)
    const zipBtn=!r.previewOnly&&!currentQuery?(()=>{
     const zb=btn('打包下载当前文件夹|Download folder (.zip)|このフォルダをZIPダウンロード',()=>downloadFolderBundle(key+'/download'+query({fileId:r.file.id}),r.file.name+'.zip',r.file.name,undefined,{signal,onAccessLost:()=>{if(seq!==browseSeq||signal?.aborted||!box.isConnected||(location.hash||(location.pathname+location.search))!==mountRouteKey)return;void browse({parent:currentParent,trail:currentTrail,query:currentQuery,order:currentOrder,historyMode:'none',focusKind:'heading'})}}),'outline','打包下载（ZIP 流，不支持断点续传）|Download folder as ZIP stream (resuming not supported)|フォルダをZIPストリームでダウンロード（再開非対応）')
     if(allUnavailable){
      const unavailZipText=t('当前文件夹内全部文件暂时不可用，无法打包下载。|All files in this folder are temporarily unavailable and cannot be downloaded as ZIP.|このフォルダ内の全ファイルが一時的に利用できないためZIPダウンロードできません。')
      zb.disabled=true
      zb.setAttribute('aria-disabled','true')
      zb.title=unavailZipText
      zb.setAttribute('aria-label',`${t('打包下载当前文件夹|Download folder (.zip)|このフォルダをZIPダウンロード')}（${t('暂时不可用|Temporarily unavailable|一時的に利用不可')}）`)
     }
     return zb
    })():null
    shell.zipSlot.replaceChildren(...(zipBtn?[zipBtn]:[]))
    shell.zipSlot.hidden=!zipBtn
    const searchStatusEl=currentQuery&&entries.length?(()=>{
     const l=lang()
     const capped=entries.length>=500
     const summary=l==='en'
      ?`Search results for "${currentQuery}" (${entries.length} shown${capped?', display cap reached':''}).`
      :l==='ja'
       ?`「${currentQuery}」の検索結果（${entries.length} 件表示${capped?'・表示上限に達しました':''}）。`
       :`搜索「${currentQuery}」的结果（共显示 ${entries.length} 项${capped?'，已达单次展示上限 500 项':''}）。`
     const p=h('p','muted wrap',summary)
     p.setAttribute('role','status')
     return p
    })():null
    shell.listSlot.replaceChildren(...onlyNodes(officeNotice,pubUnavailNotice,searchStatusEl,...(entries.length?entries:[hint(currentQuery?'当前分享内未找到匹配文件。|No matching files in this share.|この共有内に一致するファイルはありません。':empty)])))
    // Reused inputs were synced before the request. Keep edits made in flight.
    shell.syncClearBtn()
    searchInputEl=shell.searchEl
    sortBtnEl=shell.sortBtn
   }else{
    folderShell=null
    failedReq=null
    const goBack=()=>{
     if(seq!==browseSeq||signal?.aborted||!box.isConnected)return
     const prevTrail=currentTrail.length>1?currentTrail.slice(0,-1):[]
     const prevParent=prevTrail.length?prevTrail[prevTrail.length-1].id:''
     void browse({
      parent:prevParent,
      trail:prevTrail,
      query:'',
      order:currentOrder,
      historyMode:'push',
      syncSearchInput:true,
      focusKind:currentParent?'entry':'heading',
      focusEntryId:currentParent||undefined
     })
    }
    const folderTools=currentParent?div(crumbNav,row(btn(back,goBack))):null
    headingEl=h('h2','wrap',rootName)
    headingEl.tabIndex=-1
    box.replaceChildren(...onlyNodes(headingEl,metaLine,noteEl,previewOnlyHint,officeNotice,pubUnavailNotice,folderTools,...(entries.length?entries:[hint(empty)]),hint(publicPrivacyNotice)))
   }
   if(canFocusResult()){
    const userEditingSearch=Boolean(folderShell&&(document.activeElement===folderShell.searchEl||folderShell.searchIme.active))
    if(req.focusKind==='search'&&searchInputEl?.isConnected){
     if(document.activeElement!==searchInputEl)searchInputEl.focus({preventScroll:true})
    }else if(req.focusKind==='sort'&&sortBtnEl?.isConnected){
     if(!userEditingSearch&&document.activeElement!==sortBtnEl)sortBtnEl.focus({preventScroll:true})
    }else if(req.focusKind==='entry'&&req.focusEntryId){
     let matched:HTMLButtonElement|null=null
     for(const el of box.querySelectorAll<HTMLButtonElement>('[data-pub-entry-id]')){
      if(el.dataset.pubEntryId===req.focusEntryId&&!el.disabled){matched=el;break}
     }
     if(matched){matched.scrollIntoView({block:'nearest'});matched.focus({preventScroll:true})}
     else{headingEl.scrollIntoView({block:'nearest'});headingEl.focus({preventScroll:true})}
    }else if(req.focusKind==='refresh'){
     if(hasUnavailable){
      if(!userEditingSearch)(box.querySelector<HTMLElement>('[data-pub-refresh="1"]')||headingEl).focus({preventScroll:true})
      toast(t('已刷新状态：仍有文件暂时不可用|Status refreshed: some files are still unavailable|状態を更新しました：まだ一時的に利用できないファイルがあります'))
     }else{
      if(!userEditingSearch)(box.querySelector<HTMLElement>('[data-pub-entry-id]:not(:disabled)')||headingEl).focus({preventScroll:true})
      toast(t('已刷新状态：文件已恢复可用|Status refreshed: files are available again|状態を更新しました：ファイルが再び利用可能になりました'))
     }
    }else if((req.focusKind==='heading'||req.focusKind==='retry')&&!userEditingSearch){
     headingEl.scrollIntoView({block:'nearest'})
     headingEl.focus({preventScroll:true})
    }
   }
  }catch(e){
   if(seq!==browseSeq||ctrl.signal.aborted||signal?.aborted||!box.isConnected)return
   if(e instanceof ApiError&&e.code==='password_required'){
    folderShell=null
    failedReq=null
    pendingBrowseSync=null
    pendingBaseReplace=null
    const lockAlert=h('p','error snapAlert wrap')
    lockAlert.role='alert'
    lockAlert.hidden=true
    box.replaceChildren(lockAlert,topErrorForm('打开分享|Unlock|共有を開く',async v=>{
     lockAlert.hidden=true
     try{
      const {verified}=await lazyChunk(()=>import('./auth'))
      if(seq!==browseSeq||signal?.aborted||!box.isConnected)return
      await verified('unlock',key+'/unlock',v)
      if(seq!==browseSeq||signal?.aborted||!box.isConnected)return
      await browse({...req,trail:reqTrail,focusKind:'heading'})
     }catch(err){
      if(seq!==browseSeq||signal?.aborted||!box.isConnected)return
      if(err instanceof ApiError&&(err.status===410||err.status===404)){
       renderTerminalState(err,true)
       return
      }
      // LNK-04 / LNK-04.1: failure #20 activates the 15-min lock & notifies owner (still returns 403);
      // attempt #21 is the first request returning HTTP 423 share_locked, displaying wait minutes here.
      if(err instanceof ApiError&&(err.status===423||err.code==='share_locked')){
       const sec=typeof err.data?.retryAfterSeconds==='number'&&err.data.retryAfterSeconds>0?err.data.retryAfterSeconds:err.retryAfterMs?Math.ceil(err.retryAfterMs/1000):900
       const mins=Math.max(1,Math.ceil(sec/60))
       const l=lang()
       lockAlert.textContent=l==='en'
        ?`Too many wrong password attempts from this source. Access to unlock is temporarily locked for about ${mins} minute(s) (HTTP 423). Already-verified visitors and other sources are unaffected.`
        :l==='ja'
        ?`この接続元からのパスワード誤入力が多すぎるため、ロック解除は約 ${mins} 分間一時制限されています（HTTP 423）。認証済みの訪問者や他の接続元には影響しません。`
        :`密码连续输入错误过多，当前来源解锁已暂时锁定（HTTP 423），请约 ${mins} 分钟后再试。已验证访客及其他来源不受影响。`
       lockAlert.hidden=false
       lockAlert.scrollIntoView({block:'nearest'})
       return
      }
      if(err instanceof ApiError&&err.status===403&&err.code==='forbidden'){
       throw Error(t('分享密码错误，请核对后重试|Incorrect share password. Please check and try again.|共有パスワードが正しくありません。確認して再入力してください'))
      }
      throw err
     }
    },itemField('password','password','',true)),hint(publicPrivacyNotice))
    if(canFocusResult())box.querySelector<HTMLInputElement>('input[name="password"]')?.focus({preventScroll:true})
    return
   }
   if(e instanceof ApiError&&(e.status===410||(e.status===404&&(!req.parent||req.query)))){
    renderTerminalState(e,Boolean(req.focusKind)&&canFocusResult())
    return
   }
   const retryBtn=btn(retry,()=>void browse({...req,trail:reqTrail,syncSearchInput:true,focusKind:'retry'}),'primary')
   const clearSearchRetryBtn=req.query?btn('返回当前目录（清除搜索）|Clear search & open folder|検索をクリアして戻る',()=>{
    if(folderShell&&folderShell.parent===req.parent){
     folderShell.searchEl.value=''
     folderShell.setSearchError('')
    }
    void browse({
     parent:req.parent,
     trail:reqTrail,
     query:'',
     order:req.order,
     historyMode:'push',
     syncSearchInput:true,
     focusKind:'heading'
    })
   },'outline'):null
   if(reuseShell&&folderShell&&folderShell.listSlot.isConnected&&!(e instanceof ApiError&&e.status===404&&req.parent)){
    failedReq={...req,trail:reqTrail}
    folderShell.syncSortBtn(req.order)
    folderShell.syncClearBtn()
    const tempBanner=h('p','envNotice wrap',t('网络暂时断开或服务繁忙，分享链接本身可能仍然有效；请检查网络连接后重试。|Network temporarily disconnected or server busy. The share link itself may still be valid—check your connection and retry.|一時的なネットワーク切断または通信エラーです。共有リンク自体は有効な可能性があります。接続を確認して再試行してください。'))
    const errEl=h('div','error wrap',message(e));errEl.role='alert'
    folderShell.listSlot.replaceChildren(tempBanner,errEl,row(retryBtn,clearSearchRetryBtn))
    const userEditingSearch=document.activeElement===folderShell.searchEl||folderShell.searchIme.active
    if(!userEditingSearch&&req.focusKind&&retryBtn.isConnected&&canFocusResult())retryBtn.focus({preventScroll:true})
    return
   }
   folderShell=null
   failedReq={...req,trail:reqTrail}
   const errTrail=reqTrail.length?reqTrail:committed.trail
   const errCrumbs=renderCrumbs(errTrail,req.order,true)
   const parentCrumb=errTrail.length>1?errTrail[errTrail.length-2]:null
   const backParentBtn=req.parent&&parentCrumb&&parentCrumb.id!==''?btn('返回上一级|Up one level|上のフォルダへ',()=>void browse({
    parent:parentCrumb.id,
    trail:errTrail.slice(0,-1),
    query:'',
    order:req.order,
    historyMode:'push',
    syncSearchInput:true,
    focusKind:'entry',
    focusEntryId:req.parent
   }),'outline'):null
   const backRootBtn=req.parent?btn('返回分享根目录|Back to share root|共有ルートへ戻る',()=>void browse({
    parent:'',
    trail:[],
    query:'',
    order:req.order,
    historyMode:'push',
    syncSearchInput:true,
    focusKind:parentCrumb&&parentCrumb.id===''?'entry':'heading',
    focusEntryId:parentCrumb&&parentCrumb.id===''?req.parent:undefined
   }),'outline'):null
   if(e instanceof ApiError&&e.status===404&&req.parent){
    const errEl=h('div','error wrap',t('无法打开该子目录：该目录可能已被删除、移动，或分享链接已失效。|Unable to open this subfolder: it may have been moved or deleted, or the share link may no longer be valid.|このサブフォルダを開けません。移動・削除されたか、共有リンクが無効になった可能性があります。'))
    errEl.role='alert'
    const ops=row(backParentBtn,backRootBtn,retryBtn)
    box.replaceChildren(...onlyNodes(errCrumbs,errEl,ops,hint(publicPrivacyNotice)))
    const focusEl=backParentBtn||backRootBtn||retryBtn
    if(req.focusKind&&focusEl.isConnected&&canFocusResult())focusEl.focus({preventScroll:true})
    return
   }
   const tempBanner=h('p','envNotice wrap',t('网络暂时断开或服务繁忙，分享链接本身可能仍然有效；请检查网络连接后重试。|Network temporarily disconnected or server busy. The share link itself may still be valid—check your connection and retry.|一時的なネットワーク切断または通信エラーです。共有リンク自体は有効な可能性があります。接続を確認して再試行してください。'))
   const errEl=h('div','error wrap',message(e));errEl.role='alert'
   const ops=row(retryBtn,clearSearchRetryBtn,backParentBtn,backRootBtn)
   box.replaceChildren(...onlyNodes(errCrumbs,tempBanner,errEl,ops,hint(publicPrivacyNotice)))
   if(req.focusKind&&retryBtn.isConnected&&canFocusResult())retryBtn.focus({preventScroll:true})
  }finally{
   if(browseCtrl===ctrl){
    browseCtrl=null
    activeReq=null
    folderShell?.syncClearBtn()
   }
  }
 }
 const onPopState=(ev:PopStateEvent)=>{
  if(signal?.aborted||!box.isConnected)return
  if((location.hash||(location.pathname+location.search))!==mountRouteKey){
   pendingPreviewClose=null
   deferredPreviewCommit=null
   pendingBrowseSync=null
   pendingBaseReplace=null
   activePreview=null
   return
  }
  const rawState=ev.state&&typeof ev.state==='object'&&!Array.isArray(ev.state)?(ev.state as Record<string,unknown>):null
  const evInst=typeof rawState?.publicShareInstance==='string'?rawState.publicShareInstance:''
  const evEntryId=typeof rawState?.publicShareEntryId==='string'?rawState.publicShareEntryId:''
  const evPreviewTok=typeof rawState?.publicPreviewToken==='string'?rawState.publicPreviewToken:''
  if(pendingPreviewClose){
   const expected=pendingPreviewClose
   const deferred=deferredPreviewCommit
   const deferredBrowse=pendingBrowseSync
   pendingPreviewClose=null
   deferredPreviewCommit=null
   pendingBrowseSync=null
   const matchedBase=evInst===viewId&&evEntryId===expected.baseEntryId&&!evPreviewTok
   const matchedPreview=evInst===viewId&&evPreviewTok===expected.previewToken
   if(matchedBase||matchedPreview){
    if(matchedBase){
     if(deferredBrowse){
      pendingBaseReplace=null
      writeBrowseHistory(deferredBrowse.mode,deferredBrowse.snap)
     }else if(pendingBaseReplace&&pendingBaseReplace.baseEntryId===expected.baseEntryId){
      const rep=pendingBaseReplace
      pendingBaseReplace=null
      writeBrowseHistory('replace',rep.snap)
     }
     if(deferred){
      deferred()
      return
     }
    }
    if(!activeReq&&!failedReq&&folderShell){
     const evNav=readPublicHistoryState(history.state)
     if(evNav&&!samePublicNavState(committed,evNav)){
      writeBrowseHistory(matchedPreview?'replace':'push',{token,parent:committed.parent,trail:committed.trail.map(c=>({...c})),query:committed.query,order:committed.order})
     }
    }
    return
   }
  }
  if(activePreview&&activePreview.isOpen()){
   const activeBaseId=activePreview.getBaseEntryId()
   if(activeBaseId&&evInst===viewId&&evEntryId===activeBaseId&&!evPreviewTok){
    if(pendingBaseReplace&&pendingBaseReplace.baseEntryId===activeBaseId){
     const rep=pendingBaseReplace
     pendingBaseReplace=null
     writeBrowseHistory('replace',rep.snap)
    }
    return
   }
  }
  pendingBaseReplace=null
  pendingBrowseSync=null
  const st=readPublicHistoryState(ev.state)??(ev.state==null?{token,parent:'',trail:[],query:'',order:'asc' as const}:null)
  if(!st)return
  if(!activeReq&&!failedReq&&samePublicNavState(committed,st))return
  const prevParent=activeReq?.parent||failedReq?.parent||committed.parent
  browseSeq++
  document.querySelectorAll<HTMLDialogElement>('dialog[open]').forEach(dlg=>{dlg.dataset.skipExitFocus='1';dlg.close()})
  const returningToParent=Boolean(prevParent&&(st.query
   ?!committed.query&&prevParent===committed.parent&&committed.trail[committed.trail.length-1]?.viaSearch
   :prevParent!==st.parent))
  void browse({
   parent:st.parent,
   trail:st.trail,
   query:st.query,
   order:st.order,
   historyMode:'none',
   syncSearchInput:true,
   focusKind:returningToParent?'entry':'heading',
   focusEntryId:returningToParent?prevParent:undefined
  })
 }
 if(signal)window.addEventListener('popstate',onPopState,{signal})
 const initialHist=readPublicHistoryState(history.state)
 void browse(initialHist
  ?{parent:initialHist.parent,trail:initialHist.trail,query:initialHist.query,order:initialHist.order,historyMode:'replace'}
  :{parent:'',trail:[],query:'',order:'asc',historyMode:'replace'})
 return box
}
