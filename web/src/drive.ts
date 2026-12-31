// SPDX-License-Identifier: AGPL-3.0-only
import {
  api, post, patch, del, list, query, files, filePath, folder, id,
  content, download, ApiError, type Entry, type Data, type Listing, type CopyJobSummary, type MediaInfo, type MediaTrackInfo
} from './api'
import {
  h, div, row, card, btn, link, go, topErrorForm, input, select,
  field, img, title, hint, t, lang, state, toast, actionToast, fail, message, modal,
  ask, isUncertainResponse, facts, date, activeTimezone, size, footer, pref, prefs, labels,
  save, remove, retry, closeText, empty, refresh,
  views, category, downloadText, lazyChunk, isChunkLoadError, isModuleExecError, showChunkLoadNotice, notifSync, isCursorId, cursorGreater, fileReasonPriority, imeEvent, trackIme, entryLocation, copyStrict, statusName, validateEntryName, writeFocusIntent, consumeFocusIntent, type Action, type ActionToastOptions, type Child
} from './ui'

import type {AudioPlaylistLoader} from './media'

export {views}
const FOLDER_PAGE_SIZE=200
const SILENT_REFRESH_MAX_PAGES=50
const SILENT_REFRESH_FILTER_MAX_PAGES=10
const BATCH_SELECT_MAX=1000
const FOLDER_FILTER_MAX_BYTES=255
let previewOpenSeq=0
const openPreview=(x:Entry,all:Entry[],onExit?:(lastEntry:Entry)=>void,playlist?:AudioPlaylistLoader,opts?:{signal?:AbortSignal;opener?:HTMLElement|null;isStillValid?:()=>boolean;reuseExistingQuery?:boolean;hasKeyFocus?:()=>boolean},fromRetry=false)=>{
 const seq=++previewOpenSeq
 const snapAll=all.slice()
 const canOpen=()=>seq===previewOpenSeq&&!opts?.signal?.aborted&&(!opts?.isStillValid||opts.isStillValid())
 const stillFocused=()=>fromRetry||!opts?.hasKeyFocus||opts.hasKeyFocus()
 document.querySelectorAll('.chunkUpdateToast').forEach(el=>el.remove())
 void lazyChunk(()=>import('./media')).then(m=>{
  if(!canOpen()||!stillFocused())return
  const nav:(Parameters<typeof m.preview>[6])=(onExit||playlist||opts?.opener!==undefined||opts?.reuseExistingQuery)?{onExit,playlist,opener:opts?.opener,reuseExistingQuery:opts?.reuseExistingQuery}:undefined
  m.preview(x,snapAll,'',false,undefined,undefined,nav)
 }).catch(e=>{
  if(!canOpen()||!stillFocused())return
  if(isChunkLoadError(e)){
   showChunkLoadNotice(message(e),{
    signal:opts?.signal,
    focusRetry:fromRetry,
    onRetry:()=>{if(canOpen())openPreview(x,snapAll,onExit,playlist,opts,true)}
   })
   return
  }
  fail(e)
 })
}
const notifySpaceAndFilesChanged=(reason?:string)=>{
 const uid=state.user?.id
 window.dispatchEvent(new CustomEvent('spacechanged',{detail:uid?{uid}:{}}))
 if(uid)notifSync.broadcastFilesChanged(uid,reason)
}
let shareOpenSeq=0
const openShare=(x:Entry,onChanged?:()=>void,opts?:{opener?:HTMLElement|null;onClose?:()=>void;signal?:AbortSignal})=>{
 const seq=++shareOpenSeq
 void lazyChunk(()=>import('./media')).then(m=>{
  if(seq!==shareOpenSeq||opts?.signal?.aborted)return
  m.share(x,onChanged,opts)
 }).catch(e=>{
  if(seq!==shareOpenSeq||opts?.signal?.aborted)return
  fail(e)
 })
}
const openFolderDownload=(apiPath:string,filename:string,folderName:string,signal?:AbortSignal)=>lazyChunk(()=>import('./media')).then(m=>m.downloadFolderBundle(apiPath,filename,folderName,undefined,{signal})).catch(fail)
const openMultiDownload=(ids:string[],filename:string,titleLabel:string,signal?:AbortSignal)=>lazyChunk(()=>import('./media')).then(m=>m.downloadMultiBundle(ids,filename,titleLabel,{signal})).catch(fail)
let pickOpenSeq=0
let uploadModuleSeq=0
let activePickReadyDialog:HTMLDialogElement|null=null
const isTransientActivationLost=(startedAt:number):boolean=>{
 const ua=typeof navigator!=='undefined'?(navigator as {userActivation?:{isActive?:boolean}}).userActivation:undefined
 if(typeof ua?.isActive==='boolean')return !ua.isActive
 return Date.now()-startedAt>=4000
}
const openPickReadyDialog=(
 onChoose:()=>void,
 targetLabel:string,
 parent:string,
 opts?:{signal?:AbortSignal;blocked?:()=>boolean;opener?:HTMLButtonElement|null}
)=>{
 if(activePickReadyDialog?.open)activePickReadyDialog.close()
 const cleanDest=targetLabel.trim()||(parent?t('指定文件夹|Selected folder|指定フォルダ'):t(views.files))
 const l=lang()
 const destLine=l==='en'?`Destination: ${cleanDest}`:l==='ja'?`保存先：${cleanDest}`:`目标位置：${cleanDest}`
 let picked=false
 let d:HTMLDialogElement
 const cancelBtn=btn('取消|Cancel|キャンセル',()=>{if(d.open)d.close()},'outline')
 const chooseBtn:HTMLButtonElement=btn('选择文件|Choose files|ファイルを選択',()=>{
  if(picked)return
  picked=true
  if(d.open)d.close()
  onChoose()
 },'primary')
 d=modal(
  '上传组件已就绪|Upload ready|アップロードの準備完了',
  h('small','muted wrap',destLine),
  h('p','wrap',t('上传组件已加载完成，因等待时间较长，请点击「选择文件」打开系统文件选择器。|The upload module is ready. Because loading took a while, click "Choose files" to open the file picker.|アップロードモジュールの読み込みが完了しました。待機時間が長かったため、「ファイルを選択」からファイル選択を開いてください。')),
  row(cancelBtn,chooseBtn)
 )
 d.dataset.customFocus='1'
 activePickReadyDialog=d
 const onAbort=()=>{if(d.open)d.close()}
 opts?.signal?.addEventListener('abort',onAbort,{once:true})
 d.addEventListener('close',()=>{
  opts?.signal?.removeEventListener('abort',onAbort)
  if(activePickReadyDialog===d)activePickReadyDialog=null
  const opener=opts?.opener
  if(!opts?.signal?.aborted&&!document.querySelector('dialog[open]')&&opener?.isConnected&&!opener.disabled){
   opener.focus({preventScroll:true})
  }
 },{once:true})
 if(chooseBtn.isConnected)chooseBtn.focus({preventScroll:true})
}
const uploadDropChunkFailText=()=>t(typeof navigator!=='undefined'&&navigator.onLine===false
 ?'当前处于离线状态，上传组件未能加载，本次拖入或粘贴的文件尚未开始上传；恢复网络后可点击「重试」加载上传组件，或刷新页面后重新选择或拖入文件。|You appear to be offline and the upload module could not load. The dropped or pasted files were not uploaded. Reconnect and click Retry to load the upload module, or refresh the page and add the files again.|オフラインのためアップロードモジュールを読み込めず、ドロップまたは貼り付けたファイルのアップロードは開始されていません。ネットワーク回復後に「再試行」でモジュールを読み込むか、ページを再読み込みして再度ファイルを追加してください。'
 :'上传组件加载失败（可能因网络波动或站点已更新），本次拖入或粘贴的文件尚未开始上传；可点击「重试」重新加载上传组件，如仍失败请刷新页面后重新选择或拖入文件。|Failed to load the upload module (network error or site update). The dropped or pasted files were not uploaded. Click Retry to reload the upload module, or refresh the page and add the files again.|アップロードモジュールを読み込めませんでした（通信エラーまたはサイト更新の可能性があります）。ドロップまたは貼り付けたファイルのアップロードは開始されていません。「再試行」で再読み込みするか、解決しない場合はページを再読み込みして再度追加してください。')
const retryUploadModuleLoad=(expectedUid:string,opts?:{signal?:AbortSignal;blocked?:()=>boolean},fromRetry=true)=>{
 const seq=++uploadModuleSeq
 const canRun=()=>seq===uploadModuleSeq&&!opts?.signal?.aborted&&!opts?.blocked?.()&&(!expectedUid||state.user?.id===expectedUid)
 document.querySelectorAll('.chunkUpdateToast').forEach(el=>el.remove())
 void lazyChunk(()=>import('./upload')).then(()=>{
  if(!canRun())return
  toast(t('上传组件已就绪，请重新选择或拖入文件以开始上传。|Upload module is ready. Select or drop files again to start uploading.|アップロードモジュールの準備ができました。ファイルを選択またはドロップしてアップロードを開始してください。'))
 }).catch(e=>{
  if(!canRun())return
  if(isChunkLoadError(e)){
   showChunkLoadNotice(uploadDropChunkFailText(),{
    signal:opts?.signal,
    focusRetry:fromRetry,
    onRetry:()=>{if(canRun())retryUploadModuleLoad(expectedUid,opts,true)}
   })
   return
  }
  if(isModuleExecError(e)){
   showChunkLoadNotice(message(e),{signal:opts?.signal,focusRetry:fromRetry})
   return
  }
  fail(e)
 })
}
const pickFiles=(
 parent:string,
 targetLabel:string,
 opts:UploadTargetGuard&{opener:HTMLButtonElement;canEnableOpener:()=>boolean},
 fromRetry=false
)=>{
 const expectedUid=state.user?.id||''
 const seq=++pickOpenSeq
 const startedAt=Date.now()
 const canRun=()=>{
  if(seq!==pickOpenSeq||opts.signal.aborted||!expectedUid||state.user?.id!==expectedUid)return false
  if(!opts.blocked())return true
  opts.onBlocked?.()
  return false
 }
 const opener=opts?.opener||null
 const wasFocused=!fromRetry&&Boolean(opener&&document.activeElement===opener)
 let pickedDirectly=false
 if(activePickReadyDialog?.open)activePickReadyDialog.close()
 if(opener&&opener.isConnected){
  opener.disabled=true
  opener.setAttribute('aria-busy','true')
  opener.setAttribute('aria-disabled','true')
 }
 document.querySelectorAll('.chunkUpdateToast').forEach(el=>el.remove())
 void lazyChunk(()=>import('./upload')).then(m=>{
  if(!canRun()||document.querySelector('dialog[open]'))return
  if(!isTransientActivationLost(startedAt)){
   pickedDirectly=true
   m.pick(parent,false,false,targetLabel)
   return
  }
  openPickReadyDialog(()=>{
   if(!canRun())return
   m.pick(parent,false,false,targetLabel)
  },targetLabel,parent,opts)
 }).catch(e=>{
  if(!canRun())return
  if(isChunkLoadError(e)){
   showChunkLoadNotice(message(e),{
    signal:opts?.signal,
    focusRetry:fromRetry,
    onRetry:()=>{if(canRun())pickFiles(parent,targetLabel,opts,true)}
   })
   return
  }
  if(isModuleExecError(e)){
   showChunkLoadNotice(message(e),{signal:opts?.signal,focusRetry:fromRetry})
   return
  }
  fail(e)
 }).finally(()=>{
  if(seq===pickOpenSeq&&opener&&opener.isConnected){
   // Same-account sign-in invalidates this pick, but the folder may still allow a new one.
   const blocked=!opts.canEnableOpener()
   opener.disabled=blocked
   opener.removeAttribute('aria-busy')
   opener.setAttribute('aria-disabled',String(blocked))
   if((wasFocused||(fromRetry&&pickedDirectly))&&!blocked&&!opts.blocked()&&!document.querySelector('dialog[open]')&&(!document.activeElement||document.activeElement===document.body)){
    opener.focus({preventScroll:true})
   }
  }
 })
}
type UploadTargetGuard={signal:AbortSignal;blocked:()=>boolean;onBlocked?:()=>void}
function pastedFiles(files:FileList):File[]{
 // Reserve original names first, including those later in the clipboard.
 const used=new Set(Array.from(files,file=>file.name.trim().toLowerCase()))
 const nextByExt=new Map<string,number>()
 let stamp=''
 return Array.from(files,file=>{
  // A name such as "image.png" can belong to an actual file. Never infer its origin.
  if(file.name!==''||file.webkitRelativePath||!file.size)return file
  const ext=/^image\/(png|jpeg|gif|webp|avif|bmp)$/.exec(file.type)?.[1]
  if(!ext)return file
  if(!stamp){
   const parts=new Intl.DateTimeFormat('en-GB',{
    timeZone:activeTimezone(),year:'numeric',month:'2-digit',day:'2-digit',
    hour:'2-digit',minute:'2-digit',second:'2-digit',hourCycle:'h23'
   }).formatToParts(new Date())
   const d=Object.fromEntries(parts.map(p=>[p.type,p.value]))
   stamp=d.year+d.month+d.day+'-'+d.hour+d.minute+d.second
  }
  let n=nextByExt.get(ext)??0
  let name:string
  do{
   name='粘贴的图片 '+stamp+(n?' ('+n+')':'')+'.'+ext
   n++
  }while(used.has(name.toLowerCase()))
  nextByExt.set(ext,n)
  used.add(name.toLowerCase())
  return new File([file],name,{type:file.type,lastModified:file.lastModified})
 })
}
function notifyPasteQueued(batch:File[]){
 const images=batch.filter(file=>file.type.startsWith('image/')).length
 const others=batch.length-images
 const l=lang()
 const items:string[]=[]
 if(images)items.push(l==='en'?`${images} image${images===1?'':'s'}`:l==='ja'?`画像 ${images} 枚`:`${images} 张图片`)
 if(others)items.push(l==='en'?`${others} ${images?'other ':''}file${others===1?'':'s'}`:l==='ja'?`${images?'その他の':''}ファイル ${others} 件`:`${others} 个${images?'其他':''}文件`)
 toast(l==='en'?`Added ${items.join(' and ')} from the clipboard to the upload queue.`
  :l==='ja'?`貼り付けた${items.join('と')}をアップロードキューに追加しました。`
  :`已将粘贴的 ${items.join('和 ')}加入上传队列。`)
}
type DropBatch=File[]|{entries:(FileSystemEntry|File)[]}
const enqueueDrop=(parent:string,data:DataTransfer|null,targetLabel:string,opts:UploadTargetGuard)=>{
 if(!data||opts.signal.aborted)return
 // Capture one source per item during drop. A dragged image can have a File but no entry.
 const items=Array.from(data.items||[]).filter(item=>item.kind==='file')
 const files=Array.from(data.files)
 const entries:(FileSystemEntry|File)[]=[]
 const uncertain:string[]=[]
 try{
  if(items.length&&files.length>items.length)throw Error()
  for(const [i,item] of items.entries()){
   let entry:FileSystemEntry|null=null
   try{entry=item.webkitGetAsEntry?.()??null}catch{/* Try the actual File below. */}
   if(entry){entries.push(entry);continue}
   const file=item.getAsFile?.()??(items.length===files.length?files[i]:null)
   if(!file)throw Error()
   if(file.size===0)uncertain.push(file.name)
   entries.push(file)
  }
 }catch{
  toast(t('无法读取拖入的项目，本次未上传。请重新选择文件或文件夹。|Could not read the dropped items. Nothing was uploaded. Select the files or folders again.|ドロップした項目を読み取れませんでした。アップロードせずに中止しました。ファイルまたはフォルダを選び直してください。'),true)
  return
 }
 const unsupported='此浏览器无法识别拖入的文件夹。若包含文件夹，请改用“上传文件夹”。|This browser cannot identify dropped folders. If you included a folder, use Upload folder instead.|このブラウザではドロップしたフォルダを識別できません。フォルダを含む場合は「フォルダをアップロード」を使ってください。'
 if(!entries.length){
  if(!files.length){
   if(Array.from(data.types).includes('Files'))toast(t(unsupported),true)
   return
  }
  for(const file of files)entries.push(file)
 }
 const batch:DropBatch=entries.length===files.length&&entries.every(x=>'isFile' in x&&x.isFile)?files:{entries}
 if(!items.length||uncertain.length){
  const owner=state.user
  const d=modal('确认拖入的文件|Confirm dropped files|ドロップしたファイルの確認',
   uncertain.length?div(hint('无法确认以下项目是空文件还是文件夹。仅当它们都是空文件时继续，否则请取消并改用“上传文件夹”。|These items may be empty files or folders. Continue only if they are all empty files. Otherwise cancel and use Upload folder.|次の項目が空のファイルかフォルダかを確認できません。すべて空のファイルの場合のみ続行してください。それ以外はキャンセルし、「フォルダをアップロード」を使ってください。'),h('p','wrap',uncertain.join('、'))):hint(unsupported),
   row(btn('取消|Cancel|キャンセル',()=>d.close(),'outline'),btn('确认并继续|Confirm and continue|確認して続行',()=>{
    if(!d.open)return
    d.close()
    if(owner===state.user&&!opts.signal.aborted)enqueueFiles(parent,batch,targetLabel,opts,true)
   },'primary')))
  const close=()=>d.close()
  opts.signal.addEventListener('abort',close,{once:true})
  d.addEventListener('close',()=>opts.signal.removeEventListener('abort',close),{once:true})
  return
 }
 enqueueFiles(parent,batch,targetLabel,opts,true)
}
const enqueueFiles=(parent:string,batch:DropBatch,targetLabel:string,opts:UploadTargetGuard,fromDrop=false)=>{
 const owner=state.user
 if(!owner||(Array.isArray(batch)&&!batch.length))return
 const expectedUid=owner.id
 const seq=++uploadModuleSeq
 const canRead=()=>!opts.signal.aborted&&state.user===owner&&owner.id===expectedUid
 const canShowErr=()=>{
  if(seq!==uploadModuleSeq||!canRead())return false
  if(fromDrop||!opts.blocked())return true
  opts.onBlocked?.()
  return false
 }
 document.querySelectorAll('.chunkUpdateToast').forEach(el=>el.remove())
 void lazyChunk(()=>import('./upload')).then(m=>{
  if(!canRead())return
  if(opts.blocked()){
   if(fromDrop)toast(t('无法确认原目标文件夹仍可上传，本次未上传。请确认位置和权限后重新拖入。|Could not confirm upload access to the original folder. Nothing was uploaded. Check the destination and permissions, then drop the items again.|元のフォルダにアップロードできるか確認できなかったため中止しました。保存先と権限を確認し、もう一度ドロップしてください。'),true)
   else if(seq===uploadModuleSeq)opts.onBlocked?.()
   return
  }
  if(!Array.isArray(batch))return m.enqueueDroppedEntries(parent,batch.entries,targetLabel,canRead,opts.blocked)
  m.enqueue(parent,batch,'',true,targetLabel)
  if(!fromDrop&&canRead()&&!opts.blocked())notifyPasteQueued(batch)
 }).catch(e=>{
  if(!canShowErr())return
  if(isChunkLoadError(e)){
   showChunkLoadNotice(uploadDropChunkFailText(),{
    signal:opts?.signal,
    onRetry:()=>{if(canShowErr())retryUploadModuleLoad(expectedUid,opts,true)}
   })
   return
  }
  if(isModuleExecError(e)){
   showChunkLoadNotice(message(e),{signal:opts?.signal})
   return
  }
  fail(e)
 })
}
const newFolder='新建文件夹|New folder|新規フォルダ',rename='重命名|Rename|名前変更',restore='还原|Restore|復元',purge='彻底删除|Delete forever|完全に削除',detail='详情|Details|詳細',shareText='分享|Share|共有',move='移动到|Move to|移動先',duplicate='复制到|Copy to|コピー先',activityLabel='活动|Activity|履歴'
const unavailLabel='暂时不可用|Temporarily unavailable|一時的に利用不可'
const unavailToast='该文件当前暂时不可用，无法打开、预览或下载，其他文件不受影响。|This file is temporarily unavailable and cannot be opened, previewed, or downloaded; other files are unaffected.|このファイルは現在一時的に利用できないため、開く・プレビュー・ダウンロードはできません（他のファイルには影響しません）。'
const unavailDetailText='! 该文件内容当前暂时不可用，暂不能打开、预览或下载；其他文件及改名、移动、删除操作不受影响，请稍后重试或联系管理员。|! This file’s content is temporarily unavailable and cannot be opened, previewed, or downloaded. Other files and rename, move, or delete actions remain available; try again later or contact an administrator.|! このファイルの内容は現在一時的に利用できないため、開く・プレビュー・ダウンロードはできません。他のファイルや名前変更・移動・削除は引き続き利用できます。時間をおいて再試行するか管理者へご連絡ください。'
const readOnlyDirText='当前共享文件夹为只读，无法新建、上传或修改。|This shared folder is read-only; creating, uploading, and modifying are disabled.|この共有フォルダは読み取り専用のため、作成・アップロード・変更はできません。'
function formatMediaDuration(ms:number):string{
 if(!Number.isFinite(ms)||ms<=0)return ''
 if(ms<1000)return (ms/1000).toFixed(1)+' '+t('秒|s|秒')
 const total=Math.round(ms/1000)
 const hrs=Math.floor(total/3600)
 const mins=Math.floor((total%3600)/60)
 const secs=total%60
 const pad=(n:number)=>String(n).padStart(2,'0')
 return hrs>0?`${hrs}:${pad(mins)}:${pad(secs)}`:`${mins}:${pad(secs)}`
}
function formatMediaTracks(tracks:MediaTrackInfo[]|undefined,kind:'audio'|'subtitle'):string{
 if(!Array.isArray(tracks)||!tracks.length)return ''
 const l=lang()
 const parts=tracks.slice(0,4).map(tr=>{
  const segs:string[]=[]
  if(tr.codec)segs.push(String(tr.codec))
  if(kind==='audio'&&typeof tr.channels==='number'&&tr.channels>0){
   segs.push(l==='en'?`${tr.channels} ch`:l==='ja'?`${tr.channels} ch`:`${tr.channels} 声道`)
  }
  if(tr.language)segs.push(String(tr.language))
  if(tr.title)segs.push(String(tr.title))
  return segs.join(' · ')
 }).filter(Boolean)
 const head=l==='en'?`${tracks.length} track(s)`:l==='ja'?`${tracks.length} トラック`:`${tracks.length} 轨`
 if(!parts.length)return head
 const more=tracks.length>4?(l==='en'?` (+${tracks.length-4} more)`:l==='ja'?`（他 ${tracks.length-4} 件）`:` 等共 ${tracks.length} 轨`):''
 return `${head}（${parts.join(', ')}${more}）`
}
function mediaInfoFacts(m?:MediaInfo):Data|null{
 if(!m||typeof m!=='object')return null
 const res:Data={}
 if(typeof m.width==='number'&&typeof m.height==='number'&&m.width>0&&m.height>0){
  res.mediaResolution=`${Math.round(m.width)} × ${Math.round(m.height)}`
 }
 if(typeof m.durationMs==='number'&&m.durationMs>0){
  const dur=formatMediaDuration(m.durationMs)
  if(dur)res.mediaDuration=dur
 }
 if(typeof m.container==='string'&&m.container.trim()){
  res.mediaContainer=m.container.trim()
 }
 const codecParts:string[]=[]
 if(typeof m.videoCodec==='string'&&m.videoCodec.trim())codecParts.push(m.videoCodec.trim())
 if(typeof m.audioCodec==='string'&&m.audioCodec.trim())codecParts.push(m.audioCodec.trim())
 if(codecParts.length)res.mediaCodecs=codecParts.join(' / ')
 const aud=formatMediaTracks(m.audioTracks,'audio')
 if(aud)res.mediaAudioTracks=aud
 const sub=formatMediaTracks(m.subtitleTracks,'subtitle')
 if(sub)res.mediaSubtitleTracks=sub
 return Object.keys(res).length?res:null
}
const openFolder=(key='')=>go('files/'+id(key))
function snapshotEntries(xs:Entry[]):Entry[]{
 const snap:Entry[]=[]
 const seen=new Set<string>()
 for(const item of xs){
  if(!item?.id||seen.has(item.id))continue
  seen.add(item.id)
  snap.push({...item})
 }
 return snap
}
function entryNameMap(xs:Entry[]):Map<string,string>{
 const m=new Map<string,string>()
 for(const y of xs)m.set(y.id,y.name)
 return m
}
function fileBatchFailureReason(f:Data):string{
 if(f?.code)return message(new ApiError(Number(f.status||400),{code:String(f.code),message:String(f.message||'')}))
 return String(f?.message||t('操作失败|Operation failed|操作に失敗しました'))
}
function showFileBatchFailures(actionLabel:string,okCount:number,failed:Data[],names:Map<string,string>,onClose?:()=>void,opts?:{signal?:AbortSignal;note?:string;unconfirmed?:Entry[];reasonFn?:(f:Data)=>string;queuedCount?:number;extraAction?:{label:string;onClick:()=>void;expiresAt?:number;expiredLabel?:string;onExpiredClick?:()=>void;expiredMessage?:string}}){
 const unconfirmed=opts?.unconfirmed||[]
 const queuedCount=typeof opts?.queuedCount==='number'&&opts.queuedCount>0?opts.queuedCount:0
 if(!failed.length&&!unconfirmed.length)return
 const l=lang()
 const maxShown=50
 const reasonOf=opts?.reasonFn||fileBatchFailureReason
 const summaryParts:string[]=[]
 if(queuedCount>0){
  if(okCount>0){
   summaryParts.push(l==='en'?`Completed: ${okCount}`:l==='ja'?`完了 ${okCount} 件`:`已完成 ${okCount} 项`)
  }
  summaryParts.push(l==='en'?`Queued for background copy: ${queuedCount}`:l==='ja'?`バックグラウンドコピー受付 ${queuedCount} 件`:`已受理后台复制 ${queuedCount} 项（完成后显示）`)
 }else{
  summaryParts.push(l==='en'?`Succeeded: ${okCount}`:l==='ja'?`成功 ${okCount} 件`:`成功 ${okCount} 项`)
 }
 summaryParts.push(l==='en'?`Failed: ${failed.length}`:l==='ja'?`失敗 ${failed.length} 件`:`失败 ${failed.length} 项`)
 if(unconfirmed.length>0){
  summaryParts.push(l==='en'?`Unconfirmed: ${unconfirmed.length}`:l==='ja'?`結果未確認 ${unconfirmed.length} 件`:`结果未知 ${unconfirmed.length} 项`)
 }
 const bodyNodes:Child[]=[h('strong','wrap',summaryParts.join(l==='en'?', ':'，'))]
 if(opts?.note)bodyNodes.push(h('p','muted wrap',opts.note))
 if(failed.length>0){
  const listEl=h('ul','batchResultList')
  for(const f of failed.slice(0,maxShown)){
   const fid=String(f?.id||'')
   const label=names.get(fid)||fid||t('未知项目|Unknown item|不明な項目')
   listEl.append(h('li','wrap',`${label}：${reasonOf(f)}`))
  }
  const moreHint=failed.length>maxShown
   ?hint(l==='en'?`Showing the first ${maxShown} of ${failed.length} failed items.`:l==='ja'?`失敗 ${failed.length} 件のうち先頭 ${maxShown} 件を表示しています。`:`仅展示前 ${maxShown} 条失败项（共 ${failed.length} 项失败）。`)
   :null
  bodyNodes.push(listEl,moreHint)
 }
 if(unconfirmed.length>0){
  const unkList=h('ul','batchResultList')
  for(const item of unconfirmed.slice(0,maxShown))unkList.append(h('li','wrap',item.name))
  const unkMore=unconfirmed.length>maxShown
   ?hint(l==='en'?`Showing the first ${maxShown} of ${unconfirmed.length} unconfirmed items.`:l==='ja'?`未確認 ${unconfirmed.length} 件のうち先頭 ${maxShown} 件を表示しています。`:`仅展示前 ${maxShown} 条结果未知项（共 ${unconfirmed.length} 项）。`)
   :null
  bodyNodes.push(h('section','stack detailSection',
   h('strong','wrap',t('未收到确认回执（结果未知，未自动重试，请刷新核实）：|No confirmation received (outcome uncertain; not retried automatically—refresh to verify):|確認応答なし（結果未確認・自動再試行なし。更新して確認してください）：')),
   unkList,
   unkMore
  ))
 }
 const closeBtn=btn(closeText,()=>d.close(),'primary')
 let extraClicked=false,extraExpired=false,extraTimer=0
 const extraAct=opts?.extraAction
 let extraBtn:HTMLButtonElement|null=null
 const applyExtraExpired=()=>{
  if(extraExpired||!extraBtn)return
  extraExpired=true
  if(extraAct?.expiredLabel&&extraAct?.onExpiredClick){
   extraBtn.textContent=t(extraAct.expiredLabel)
  }else{
   const wasFocused=document.activeElement===extraBtn
   extraBtn.disabled=true
   extraBtn.setAttribute('aria-disabled','true')
   extraBtn.textContent=t(extraAct?.expiredLabel||'5 秒撤销已过期|5s undo expired|5秒の取り消し期限切れ')
   if(wasFocused&&closeBtn.isConnected)closeBtn.focus({preventScroll:true})
  }
 }
 if(extraAct){
  extraBtn=btn(extraAct.label,()=>{
   if(extraClicked)return
   const pastDeadline=extraExpired||(extraAct.expiresAt!==undefined&&Date.now()>extraAct.expiresAt)
   if(pastDeadline){
    if(extraExpired&&extraAct.onExpiredClick){
     extraClicked=true
     if(extraTimer){clearTimeout(extraTimer);extraTimer=0}
     if(d.open)d.close()
     extraAct.onExpiredClick()
     return
    }
    if(extraTimer){clearTimeout(extraTimer);extraTimer=0}
    applyExtraExpired()
    if(extraAct.expiredMessage)toast(extraAct.expiredMessage,false)
    return
   }
   extraClicked=true
   if(extraTimer){clearTimeout(extraTimer);extraTimer=0}
   if(d.open)d.close()
   extraAct.onClick()
  },'outline')
  if(extraAct.expiresAt!==undefined){
   const rem=extraAct.expiresAt-Date.now()
   if(rem<=0)applyExtraExpired()
   else extraTimer=window.setTimeout(applyExtraExpired,rem)
  }
 }
 const d=modal(actionLabel,...bodyNodes,extraBtn?row(extraBtn,closeBtn):closeBtn)
 const sig=opts?.signal
 const closeOnAbort=()=>{if(d.open)d.close()}
 if(sig)sig.addEventListener('abort',closeOnAbort,{once:true})
 if(onClose||sig||extraTimer){
  if(onClose)d.dataset.customFocus='1'
  d.addEventListener('close',()=>{
   if(extraTimer){clearTimeout(extraTimer);extraTimer=0}
   if(sig)sig.removeEventListener('abort',closeOnAbort)
   if(onClose&&!extraClicked&&!sig?.aborted&&!document.querySelector('dialog[open]'))onClose()
  },{once:true})
 }
 closeBtn.focus({preventScroll:true})
}
const entryNameRulesHint='不能包含 /、\\ 或控制字符，不可为 . 或 ..，且 UTF-8 长度不超过 255 字节（首尾空白将自动去除）。|Cannot contain /, \\, or control characters, cannot be . or .., and must not exceed 255 UTF-8 bytes (leading/trailing spaces are trimmed).|/・\\・制御文字および .・.. は不可、UTF-8 で 255 バイト以内（前後の空白は除去されます）。'
let entryNameHintSeq=0
const entryNameUtf8Encoder=new TextEncoder()
function attachEntryNameField(e:HTMLInputElement){
 const seq=++entryNameHintSeq
 const ruleEl=hint(entryNameRulesHint)
 ruleEl.id=`name-rule-${seq}`
 const meterEl=h('small','muted wrap')
 meterEl.id=`name-meter-${seq}`
 const liveErrEl=h('p','error wrap')
 liveErrEl.id=`name-err-${seq}`
 liveErrEl.role='alert'
 liveErrEl.hidden=true
 e.autocomplete='off'
 e.setAttribute('aria-describedby',`${ruleEl.id} ${meterEl.id} ${liveErrEl.id}`)
 const fieldIme=trackIme(e)
 const sync=(showError:boolean)=>{
  const raw=e.value
  const trimmed=raw.trim()
  const bytes=entryNameUtf8Encoder.encode(trimmed).length
  const l=lang()
  meterEl.textContent=l==='en'
   ?`Current length: ${bytes} / 255 UTF-8 bytes`
   :l==='ja'
    ?`現在の長さ：${bytes} / 255 バイト（UTF-8）`
    :`当前 UTF-8 长度：${bytes} / 255 字节`
  meterEl.className=bytes>255?'error wrap':'muted wrap'
  if(!showError){
   delete e.dataset.liveInvalid
   return
  }
  const topErr=e.form?.querySelector<HTMLElement>('.formErrorTop')
  if(topErr&&topErr.textContent)topErr.textContent=''
  if(!trimmed){
   liveErrEl.textContent=''
   liveErrEl.hidden=true
   delete e.dataset.liveInvalid
   e.removeAttribute('aria-invalid')
   return
  }
  const errMsg=validateEntryName(raw)
  if(errMsg){
   liveErrEl.textContent=errMsg
   liveErrEl.hidden=false
   e.dataset.liveInvalid='1'
   e.setAttribute('aria-invalid','true')
  }else{
   liveErrEl.textContent=''
   liveErrEl.hidden=true
   delete e.dataset.liveInvalid
   e.removeAttribute('aria-invalid')
  }
 }
 const clearLiveError=()=>{
  liveErrEl.textContent=''
  liveErrEl.hidden=true
  delete e.dataset.liveInvalid
 }
 e.addEventListener('input',ev=>{
  if(fieldIme.active||(ev instanceof InputEvent&&ev.isComposing))return
  sync(true)
 })
 e.addEventListener('compositionend',()=>{
  sync(true)
 })
 e.addEventListener('paste',()=>{
  queueMicrotask(()=>{
   if(!fieldIme.active&&e.isConnected)sync(true)
  })
 })
 sync(false)
 return {ruleEl,meterEl,liveErrEl,sync,clearLiveError}
}
interface BatchMutationContext{
 signal:AbortSignal
 onRefresh:(clearIds?:string[],exitSelectIfEmpty?:boolean,focusIds?:string[],receipt?:'destination')=>void
 onFocusReturn:()=>void
 onFocusRestored?:(ids:string[])=>void
 offerUndoDetails?:(label:string,open:()=>void)=>void
 onCancelFocus?:(action:'move'|'copy'|'delete'|'restore'|'purge')=>void
 onFocusAfterTrash?:(retainedIds:string[],removedIds:string[])=>void
 isStaleView?:()=>boolean
 isViewActive?:()=>boolean
 guardUnreliable?:()=>boolean
 startMove?:()=>boolean
 endMove?:()=>void
 startCopy?:()=>boolean
 endCopy?:()=>void
 isCopyBusy?:()=>boolean
 isCurrentFolder?:(targetParentId:string)=>boolean
 startDelete?:()=>boolean
 endDelete?:()=>void
}
const UNDO_WINDOW_MS=5000
const RECENT_UNDO_MAX=8
const UNDO_EXPIRED_NOTICE_MS=30000
interface RecentUndoEntry{
 id:number
 kind:'move'|'trash'|'rename'
 uid:string
 expiresAt:number
 consumed:boolean
 expiredNotified:boolean
 dismiss?:()=>void
 run:()=>Promise<void>
}
let undoEntrySeq=0
let activeUndoToastDismiss:(()=>void)|null=null
const recentUndoStack:RecentUndoEntry[]=[]
const undoExpiredTrashMsg=()=>t('撤销时间已过，可以在回收站还原|Too late to undo. You can restore it from Trash.|元に戻せる時間を過ぎました。ごみ箱から復元できます')
const undoExpiredGenericMsg=()=>t('5 秒撤销时间已过，当前操作已无法直接撤销。|The 5-second undo window has expired.|元に戻せる5秒間の期限が過ぎました。')
function dismissActiveUndoToast(){
 const fn=activeUndoToastDismiss
 activeUndoToastDismiss=null
 fn?.()
}
function registerUndoEntry(kind:'move'|'trash'|'rename',uid:string,expiresAt:number,run:()=>Promise<void>):RecentUndoEntry{
 const now=Date.now()
 while(recentUndoStack.length&&now-recentUndoStack[0].expiresAt>UNDO_EXPIRED_NOTICE_MS)recentUndoStack.shift()
 const entry:RecentUndoEntry={id:++undoEntrySeq,kind,uid,expiresAt,consumed:false,expiredNotified:false,run}
 recentUndoStack.push(entry)
 if(recentUndoStack.length>RECENT_UNDO_MAX)recentUndoStack.splice(0,recentUndoStack.length-RECENT_UNDO_MAX)
 return entry
}
function showManagedUndoToast(entry:RecentUndoEntry,msg:string,onUndo:Action,bad:boolean,onDismissFocus?:()=>void,opts?:ActionToastOptions){
 if(entry.consumed||Date.now()>=entry.expiresAt)return
 dismissActiveUndoToast()
 let selfDismiss:(()=>void)|null=null
 selfDismiss=actionToast(msg,'撤销|Undo|元に戻す',onUndo,Math.max(1,entry.expiresAt-Date.now()),bad,()=>{
  if(activeUndoToastDismiss===selfDismiss)activeUndoToastDismiss=null
  if(entry.dismiss===selfDismiss)entry.dismiss=undefined
  onDismissFocus?.()
 },{showCountdown:true,...opts,expiresAt:entry.expiresAt})
 entry.dismiss=selfDismiss
 activeUndoToastDismiss=selfDismiss
}
function triggerKeyboardUndo():boolean{
 const now=Date.now()
 const curUid=state.user?.id||''
 let latestExpired:RecentUndoEntry|null=null
 for(let i=recentUndoStack.length-1;i>=0;i--){
  const entry=recentUndoStack[i]
  if(entry.uid&&curUid!==entry.uid)continue
  if(entry.consumed)continue
  if(now<=entry.expiresAt){
   void entry.run()
   return true
  }
  if(!latestExpired&&!entry.expiredNotified&&now-entry.expiresAt<=UNDO_EXPIRED_NOTICE_MS){
   latestExpired=entry
  }
 }
 if(latestExpired){
  latestExpired.expiredNotified=true
  toast(latestExpired.kind==='trash'?undoExpiredTrashMsg():undoExpiredGenericMsg(),false)
  return true
 }
 return false
}
function attachModalFocusReturn(d:HTMLDialogElement,opener?:HTMLElement|null,signal?:AbortSignal,fallbackFocus?:()=>void){
 if(!opener&&!fallbackFocus)return
 d.dataset.customFocus='1'
 d.addEventListener('close',()=>{
  if(signal?.aborted||document.querySelector('dialog[open]'))return
  if(opener?.isConnected&&!(opener as HTMLButtonElement).disabled){opener.focus({preventScroll:true});return}
  fallbackFocus?.()
 },{once:true})
}
function renameItem(x:Entry,opener?:HTMLElement|null,ctx?:BatchMutationContext){
 const oldName=x.name
 const snapUid=state.user?.id||''
 const e=input('name','text',oldName)
 const nameField=attachEntryNameField(e)
 const refreshAfter=(clearIds?:string[],focusIds?:string[])=>{if(ctx)ctx.onRefresh(clearIds,false,focusIds);else state.refresh()}
 let submitting=false,renamedOnce=false,authExpired=false,closedByRemoved=false
 let renamedEntry:Entry|null=null
 let d:HTMLDialogElement
 let headerCloseBtn:HTMLButtonElement|null=null
 let submitBtn:HTMLButtonElement|null=null
 const cancelBtn=btn('取消|Cancel|キャンセル',()=>{
  if(!submitting&&d.open)d.close()
 },'outline')
 const formEl=topErrorForm(save,async v=>{
  if(submitting||renamedOnce||!d.open||ctx?.signal.aborted)return
  nameField.clearLiveError()
  const nextName=String(v.name||'').trim()
  const nameErr=validateEntryName(nextName)
  if(nameErr){nameField.sync(false);e.focus({preventScroll:true});throw Error(nameErr)}
  if(nextName===oldName){d.close();return}
  submitting=true
  cancelBtn.disabled=true
  if(headerCloseBtn)headerCloseBtn.disabled=true
  let updated:Entry
  try{
   updated=await patch(filePath(x.id),{
    name:nextName,
    expectedName:oldName,
    expectedParentId:x.parentId||'',
    expectedUpdatedAt:x.updatedAt||'',
    expectedVersionId:x.versionId||''
   },x.versionId?{'If-Match':'"'+x.versionId+'"'}:{}) as Entry
  }catch(err){
   if(err instanceof ApiError&&err.status===401){
    authExpired=true
    if(d.open)d.close()
    return
   }
   if(snapUid&&state.user?.id!==snapUid){
    authExpired=true
    if(d.open)d.close()
    return
   }
   if(err instanceof ApiError&&err.status===409&&err.code==='modified'){
    if(d.open)d.close()
    refreshAfter()
    toast(t('该项目已被修改或重命名，已为您刷新列表；请确认最新状态后再重命名。|This item was modified or renamed elsewhere. The list has been refreshed—check the latest state before renaming again.|この項目は他で変更または改名されたため一覧を更新しました。最新状態を確認してから再度変更してください。'),true)
    return
   }
   if(err instanceof ApiError&&(err.status===404||err.status===403)){
    closedByRemoved=true
    if(d.open)d.close()
    refreshAfter([x.id])
    toast(message(err),true)
    return
   }
   if(err instanceof ApiError&&err.status===409)refreshAfter()
   if(ctx?.signal.aborted||!d.open)return
   e.focus({preventScroll:true})
   throw err
  }finally{
   submitting=false
   if(d.open){
    cancelBtn.disabled=false
    if(headerCloseBtn)headerCloseBtn.disabled=false
   }
  }
  if(snapUid&&state.user?.id!==snapUid){
   authExpired=true
   if(d.open)d.close()
   return
  }
  renamedOnce=true
  renamedEntry=updated
  if(submitBtn)submitBtn.dataset.keepDisabled='1'
  const actualName=updated?.name||nextName
  const focusId=updated?.id||x.id
  const canUndoUi=()=>!ctx||(ctx.isViewActive?ctx.isViewActive():!ctx.signal.aborted)
  refreshAfter(undefined,canUndoUi()&&focusId?[focusId]:undefined)
  if(d.open)d.close()
  if(state.user?.id)notifSync.broadcastFilesChanged(state.user.id)
  const l=lang()
  const undoDeadline=Date.now()+UNDO_WINDOW_MS
  const msg=l==='en'?`Renamed "${oldName}" to "${actualName}".`:l==='ja'?`「${oldName}」を「${actualName}」に変更しました。`:`已将「${oldName}」重命名为「${actualName}」。`
  let renameUndoSubmitted=false
  let renameEntry!:RecentUndoEntry
  const uncertainRenameUndoMsg=t('未收到服务器完整响应，无法确认撤销重命名是否已生效（未自动重试）；已触发刷新，请核实目录列表。|Did not receive a complete server response; it is uncertain whether Undo rename succeeded (not retried automatically). A refresh has been triggered—verify the folder listing.|サーバーから完全な応答を受信できなかったため、名前変更の取り消しが反映されたか確認できません（自動再送は行いません）。一覧を更新して確認してください。')
  const runRenameUndo=async(source:'toast'|'key')=>{
   if(renameUndoSubmitted)return
   if(snapUid&&state.user?.id!==snapUid)return
   if(Date.now()>undoDeadline){
    renameEntry.expiredNotified=true
    toast(undoExpiredGenericMsg(),false)
    return
   }
   renameUndoSubmitted=true
   renameEntry.consumed=true
   if(renameEntry.dismiss){
    const dFn=renameEntry.dismiss
    renameEntry.dismiss=undefined
    if(activeUndoToastDismiss===dFn)activeUndoToastDismiss=null
    if(source!=='toast')dFn()
   }
   try{
    await patch(filePath(focusId),{
     name:oldName,
     expectedName:actualName,
     expectedParentId:updated.parentId||'',
     expectedUpdatedAt:updated.updatedAt||'',
     expectedVersionId:updated.versionId||''
    },updated.versionId?{'If-Match':'"'+updated.versionId+'"'}:{})
    if(snapUid&&state.user?.id!==snapUid)return
    refreshAfter(undefined,canUndoUi()&&focusId?[focusId]:undefined)
    if(state.user?.id)notifSync.broadcastFilesChanged(state.user.id)
    toast(l==='en'?`Undid rename; restored "${oldName}".`:l==='ja'?`名前変更を取り消し、「${oldName}」に戻しました。`:`已撤销重命名，已恢复为「${oldName}」。`)
   }catch(err){
    if(err instanceof ApiError&&err.status===401)return
    if(snapUid&&state.user?.id!==snapUid)return
    refreshAfter()
    if(err instanceof ApiError&&err.status===409&&err.code==='modified'){
     toast(t('无法撤销：已被修改（项目已变更或移动）。|Can’t undo — it has been changed (modified or moved elsewhere).|変更されたため、元に戻せません（変更または移動されています）。'),true)
     return
    }
    if(err instanceof ApiError&&(err.status===409||err.status===403||err.status===404)){
     toast(l==='en'?'Cannot undo rename: item was modified, moved, lost access, or conflicts with an existing name.':l==='ja'?'名前変更を取り消せません：変更・移動・権限変更または同名競合が発生しました。':'无法撤销重命名：项目已被修改、移动、权限变更或存在同名冲突。',true)
     return
    }
    toast(isUncertainCopyResponse(err)?uncertainRenameUndoMsg:message(err),true)
   }
  }
  renameEntry=registerUndoEntry('rename',snapUid,undoDeadline,()=>runRenameUndo('key'))
  showManagedUndoToast(renameEntry,msg,()=>runRenameUndo('toast'),false,()=>{if(canUndoUi())ctx?.onFocusReturn?.()},{expiredMessage:undoExpiredGenericMsg()})
 },field(labels.name,e,true),nameField.liveErrEl,nameField.meterEl,nameField.ruleEl)
 formEl.noValidate=true
 submitBtn=formEl.querySelector<HTMLButtonElement>('button.primary')
 if(submitBtn)submitBtn.replaceWith(h('div','row destFooter',cancelBtn,submitBtn))
 d=modal(rename,formEl)
 d.dataset.customFocus='1'
 headerCloseBtn=d.querySelector<HTMLButtonElement>('.end.icon')
 d.addEventListener('cancel',ev=>{if(submitting)ev.preventDefault()})
 const closeOnAbort=()=>{if(d.open)d.close()}
 if(ctx)ctx.signal.addEventListener('abort',closeOnAbort,{once:true})
 d.addEventListener('close',()=>{
  if(ctx)ctx.signal.removeEventListener('abort',closeOnAbort)
  if(ctx?.signal.aborted||authExpired||document.querySelector('dialog[open]'))return
  if(renamedEntry){
   ctx?.onFocusReturn?.()
   return
  }
  if(closedByRemoved){
   if(ctx?.onFocusAfterTrash)ctx.onFocusAfterTrash([],[x.id])
   else ctx?.onFocusReturn?.()
   return
  }
  if(opener?.isConnected&&!(opener as HTMLButtonElement).disabled){opener.focus({preventScroll:true});return}
  ctx?.onFocusReturn?.()
 },{once:true})
 e.focus({preventScroll:true})
 const dot=x.kind==='file'?oldName.lastIndexOf('.'):-1
 if(dot>0)e.setSelectionRange(0,dot)
 else e.select()
}
function isUncertainCopyResponse(e:unknown):boolean{
 if(isUncertainResponse(e))return true
 if(e instanceof ApiError){
  if(e.status===0||(e.status>=200&&e.status<300))return true
  if(e.status===503)return !e.code||e.code==='database'||e.code==='commit_uncertain'
 }
 return false
}
interface MoveItemsOutcome{
 authExpired?:boolean
 busy?:boolean
 postClose?:()=>void
 openResult?:()=>void
 fallbackPostClose?:()=>void
 retainedIds?:string[]
 removedIds?:string[]
}
function moveUndoFailureReason(f:Data,targetLabel:string):string{
 const l=lang()
 if(f?.code==='conflict'){
  return l==='en'
   ?`A same-name item now exists in the original folder; undo could not overwrite it. The item remains in "${targetLabel}".`
   :l==='ja'
    ?`元のフォルダに同名項目が存在するため元に戻せませんでした。項目は「${targetLabel}」に残っています。`
    :`原目录已存在同名项目，无法直接撤销；该项目仍保留在「${targetLabel}」中。`
 }
 if(f?.code==='parent_missing'){
  return l==='en'
   ?`Original folder no longer exists or is in Trash. The item remains in "${targetLabel}".`
   :l==='ja'
    ?`元のフォルダが存在しないかゴミ箱に移動されています。項目は「${targetLabel}」に残っています。`
    :`原目录已不存在或已移入回收站；该项目仍保留在「${targetLabel}」中。`
 }
 if(f?.code==='not_found'){
  return l==='en'
   ?`Original folder or item no longer exists, is in Trash, or access was lost (check "${targetLabel}" and Trash).`
   :l==='ja'
    ?`元のフォルダまたは項目が存在しないか、ゴミ箱へ移動されたか、アクセス権が失われました（「${targetLabel}」やゴミ箱を確認してください）。`
    :`原目录或该项目已不存在、已移入回收站或已失去访问权限（请核实「${targetLabel}」与回收站）。`
 }
 if(f?.code==='modified'){
  return l==='en'
   ?`Can’t undo — it has been changed (renamed, moved again, or updated after the move; latest state kept).`
   :l==='ja'
    ?`変更されたため、元に戻せません（移動後に名前変更・再移動・更新されたため最新状態を保持しました）。`
    :`无法撤销：已被修改（该项目在移动后已被改名、再次移动或更新，已保留最新状态）。`
 }
 return fileBatchFailureReason(f)
}
let moveOpInFlight=false
const pendingCopyUsers=new Set<string>()
let deleteOpInFlight=false
async function moveItems(xs:Entry[],targetParentId:string,targetLabel:string,conflictMode='rename',ctx?:BatchMutationContext):Promise<MoveItemsOutcome>{
 const snapXs=snapshotEntries(xs)
 if(!snapXs.length)return {}
 if(ctx?.startMove){
  if(!ctx.startMove())return {busy:true}
 }else{
  if(moveOpInFlight)return {busy:true}
  moveOpInFlight=true
 }
 const allSnapIds=snapXs.map(y=>y.id)
 const snapUid=state.user?.id||''
 const uncertainMoveMsg=t('未收到服务器完整响应，无法确认哪些项目已完成移动（未自动重试）；已触发刷新，请核实目录列表后再决定是否重新移动。|Did not receive a complete server response; it is uncertain which items were moved (nothing will be re-sent automatically). A refresh has been triggered—verify the folder listing before moving again.|サーバーから完全な応答を受信できなかったため、移動が完了した項目を確認できません（自動再送は行いません）。一覧を更新して状態を確認してから再操作をご判断ください。')
 const batchItems=snapXs.map(y=>({
  id:y.id,
  parentId:targetParentId,
  expectedParentId:y.parentId||'',
  expectedName:y.name,
  expectedUpdatedAt:y.updatedAt||'',
  expectedVersionId:y.versionId||''
 }))
 let res:{succeeded?:string[];failed?:Data[];revokedLinks?:number;results?:Data[]}
 try{
  res=await post<{succeeded?:string[];failed?:Data[];revokedLinks?:number;results?:Data[]}>('/files/batch',{action:'move',partial:true,conflict:conflictMode,items:batchItems})
 }catch(e){
  if(e instanceof ApiError&&e.status===401)return {authExpired:true}
  if(snapUid&&state.user?.id!==snapUid)return {authExpired:true}
  if(isUncertainCopyResponse(e)){
   if(ctx)ctx.onRefresh(undefined,false)
   else state.refresh()
   notifySpaceAndFilesChanged()
   return {retainedIds:allSnapIds,postClose:()=>toast(uncertainMoveMsg,true)}
  }
  if(e instanceof ApiError&&e.status===503&&e.code==='readonly'){
   if(ctx)ctx.onRefresh(undefined,false)
   else state.refresh()
   notifySpaceAndFilesChanged()
   return {retainedIds:allSnapIds,postClose:()=>toast(t('服务器存储当前为只读状态，暂时无法移动，请联系管理员处理。|Server storage is currently read-only and cannot accept moves. Contact an administrator.|サーバーのストレージは現在読み取り専用のため移動できません。管理者へご連絡ください。'),true)}
  }
  if(e instanceof ApiError&&(e.status===403||e.status===404||e.status===409||e.status>=500)){
   if(ctx)ctx.onRefresh(undefined,false)
   else state.refresh()
   notifySpaceAndFilesChanged()
  }
  const errMsg=message(e)
  return {retainedIds:allSnapIds,postClose:()=>toast(errMsg,true)}
 }finally{
  if(ctx?.endMove)ctx.endMove()
  else moveOpInFlight=false
 }
 if(snapUid&&state.user?.id!==snapUid)return {authExpired:true}
 const parsed=parseBatchReceipt(res,snapXs,true)
 const {validProtocol,okIds,failed,failedIds,unaccounted}=parsed
 if(!validProtocol||(okIds.length===0&&failed.length===0&&snapXs.length>0)){
  if(ctx)ctx.onRefresh(undefined,false)
  else state.refresh()
  notifySpaceAndFilesChanged()
  return {retainedIds:allSnapIds,postClose:()=>toast(uncertainMoveMsg,true)}
 }
 const okIdSet=new Set(okIds)
 const okResults=parsed.results
 const okCount=okIds.length
 const names=entryNameMap(snapXs)
 const revokedLinks=Number(res.revokedLinks||0)
 const allClean=failed.length===0&&unaccounted.length===0
 const skippedResults=okResults.filter(r=>r.skipped===true)
 const overwrittenResults=okResults.filter(r=>r.overwritten===true)
 const seenMovedIds=new Set<string>()
 const movedResults=okResults.filter(r=>{
  if(r.skipped===true||r.overwritten===true)return false
  if(typeof r.id!=='string'||!r.id||!okIdSet.has(r.id)||seenMovedIds.has(r.id))return false
  if(typeof r.oldParentId!=='string'||typeof r.parentId!=='string'||r.oldParentId===r.parentId)return false
  seenMovedIds.add(r.id)
  return true
 })
 const inPlaceResults=okResults.filter(r=>r.skipped!==true&&r.overwritten!==true&&typeof r.oldParentId==='string'&&typeof r.parentId==='string'&&r.oldParentId===r.parentId)
 const stayedIds=new Set([...skippedResults,...inPlaceResults].map(batchSourceId))
 const removedIds=okIds.filter(oid=>!stayedIds.has(oid))
 const retainedIds=[...failedIds,...unaccounted.map(y=>y.id),...stayedIds]
 if(ctx)ctx.onRefresh(removedIds,allClean,undefined,'destination')
 else state.refresh()
 notifySpaceAndFilesChanged()
 const l=lang()
 const canModal=!ctx?.signal.aborted&&!ctx?.isStaleView?.()
 const focusAfterMove=()=>{
  if(ctx?.signal.aborted||ctx?.isStaleView?.())return
  if(ctx?.onFocusAfterTrash)ctx.onFocusAfterTrash(retainedIds,removedIds)
  else ctx?.onFocusReturn?.()
 }
 const retainedHint=t('未移动或结果未知的项目仍保留在当前列表中（原选中的未移动项仍保持选中），请核实后再操作。|Items that failed or remain unconfirmed stay in the current list (and stay selected) so you can review them.|移動できなかった項目や結果未確認の項目は一覧に残ります（選択も維持されます）。確認してから再操作してください。')
 const makeFailureModal=(extraNote='')=>()=>showFileBatchFailures(move,removedIds.length,failed,names,focusAfterMove,{
  signal:ctx?.signal,
  unconfirmed:unaccounted,
  note:extraNote?`${extraNote} ${retainedHint}`:retainedHint
 })
 if(!okCount&&!unaccounted.length){
  if(failed.length>1){
   const failMsg=l==='en'?`${failed.length} item(s) failed to move.`:l==='ja'?`${failed.length} 件の移動に失敗しました。`:`${failed.length} 项移动失败。`
   if(canModal)return {retainedIds,removedIds,openResult:makeFailureModal(),fallbackPostClose:()=>toast(failMsg,true)}
   return {retainedIds,removedIds,postClose:()=>toast(failMsg,true)}
  }
  const reason=failed[0]?fileBatchFailureReason(failed[0]):t('未能移动所选项目|Could not move selected items|選択項目を移動できませんでした')
  return {retainedIds,removedIds,postClose:()=>toast(reason,true)}
 }
 const renamedResults=movedResults.filter(r=>Boolean(r.renamedFrom))
 const notes:string[]=[]
 if(renamedResults.length===1&&movedResults.length===1){
  notes.push(l==='en'?`Auto-renamed to "${String(renamedResults[0].name)}".`:l==='ja'?`「${String(renamedResults[0].name)}」に自動改名しました。`:`因同名已自动重命名为「${String(renamedResults[0].name)}」。`)
 }else if(renamedResults.length>0){
  notes.push(l==='en'?`${renamedResults.length} auto-renamed.`:l==='ja'?`${renamedResults.length} 件を自動改名しました。`:`其中 ${renamedResults.length} 项因同名已自动重命名。`)
 }
 if(overwrittenResults.length>0&&movedResults.length>0){
  notes.push(l==='en'?`${overwrittenResults.length} overwritten as new version(s) (cannot be undone).`:l==='ja'?`${overwrittenResults.length} 件を新版として上書きしました（取り消し不可）。`:`另有 ${overwrittenResults.length} 项已覆盖生成新版本（不可撤销）。`)
 }
 if(skippedResults.length>0){
  notes.push(l==='en'?`${skippedResults.length} skipped due to same name.`:l==='ja'?`${skippedResults.length} 件を同名のためスキップしました。`:`${skippedResults.length} 项因同名已跳过。`)
 }
 if(inPlaceResults.length>0&&(movedResults.length>0||overwrittenResults.length>0||skippedResults.length>0)){
  notes.push(l==='en'?`${inPlaceResults.length} already in "${targetLabel}".`:l==='ja'?`${inPlaceResults.length} 件はすでに「${targetLabel}」内にあります。`:`${inPlaceResults.length} 项已在「${targetLabel}」中。`)
 }
 if(revokedLinks>0){
  notes.push(l==='en'?`${revokedLinks} source share link(s) revoked.`:l==='ja'?`元ファイルの共有リンク ${revokedLinks} 件を失効しました。`:`已撤销源文件关联的 ${revokedLinks} 个分享链接。`)
 }
 if(failed.length>0){
  notes.push(movedResults.length>0
   ?(l==='en'?`${failed.length} failed (undo reverts moved items only).`:l==='ja'?`${failed.length} 件失敗（元に戻すは通常移動分のみ戻します）。`:`${failed.length} 项失败（撤销仅恢复本次常规移动项）。`)
   :(l==='en'?`${failed.length} failed.`:l==='ja'?`${failed.length} 件失敗しました。`:`${failed.length} 项移动失败。`))
 }
 if(unaccounted.length>0){
  notes.push(l==='en'?`${unaccounted.length} unconfirmed (not retried; verify folder).`:l==='ja'?`${unaccounted.length} 件は結果未確認です（自動再送なし・一覧を確認）。`:`${unaccounted.length} 项结果未知（未自动重试，请核实目录）。`)
 }
 if(!movedResults.length&&!overwrittenResults.length){
  if(skippedResults.length>0){
   const head=l==='en'?`Skipped ${skippedResults.length} same-name item(s) in "${targetLabel}".`:l==='ja'?`「${targetLabel}」内の同名項目 ${skippedResults.length} 件をスキップしました。`:`目标「${targetLabel}」已有同名项目，已跳过 ${skippedResults.length} 项。`
   const extra=notes.slice(1)
   const msg=extra.length?head+' '+extra.join(' '):head
   if(!allClean&&canModal)return {retainedIds,removedIds,openResult:makeFailureModal(head),fallbackPostClose:()=>toast(msg,true)}
   return {retainedIds,removedIds,postClose:()=>toast(msg,!allClean)}
  }
  if(!okCount&&unaccounted.length>0){
   const msg=notes.join(' ')
   if(canModal)return {retainedIds,removedIds,openResult:makeFailureModal(),fallbackPostClose:()=>toast(msg,true)}
   return {retainedIds,removedIds,postClose:()=>toast(msg,true)}
  }
  const head=inPlaceResults.length>0
   ?(l==='en'?`${inPlaceResults.length} already in "${targetLabel}".`:l==='ja'?`${inPlaceResults.length} 件はすでに「${targetLabel}」内にあります。`:`${inPlaceResults.length} 项已在「${targetLabel}」中。`)
   :(l==='en'?`Moved ${okCount} item(s) to "${targetLabel}".`:l==='ja'?`${okCount} 件を「${targetLabel}」へ移動しました。`:`已移动 ${okCount} 项至「${targetLabel}」。`)
  const msg=notes.length?head+' '+notes.join(' '):head
  if(!allClean&&canModal)return {retainedIds,removedIds,openResult:makeFailureModal(head),fallbackPostClose:()=>toast(msg,true)}
  return {retainedIds,removedIds,postClose:()=>toast(msg,!allClean)}
 }
 if(!movedResults.length&&overwrittenResults.length>0){
  const head=overwrittenResults.length===1
   ?(l==='en'?`Overwrote "${String(overwrittenResults[0].name||snapXs[0]?.name||'')}" in "${targetLabel}" as a new version.`:l==='ja'?`「${targetLabel}」内の「${String(overwrittenResults[0].name||snapXs[0]?.name||'')}」を新版として上書きしました。`:`已将「${String(overwrittenResults[0].name||snapXs[0]?.name||'')}」覆盖至「${targetLabel}」并生成新版本。`)
   :(l==='en'?`Overwrote ${overwrittenResults.length} files in "${targetLabel}" as new versions.`:l==='ja'?`「${targetLabel}」内の ${overwrittenResults.length} 件を新版として上書きしました。`:`已将 ${overwrittenResults.length} 个同名文件覆盖至「${targetLabel}」并生成新版本。`)
  const msg=notes.length?head+' '+notes.join(' '):head
  if(!allClean&&canModal)return {retainedIds,removedIds,openResult:makeFailureModal(head),fallbackPostClose:()=>toast(msg,true)}
  return {retainedIds,removedIds,postClose:()=>toast(msg,!allClean)}
 }
 const head=movedResults.length===1
  ?(l==='en'?`Moved "${String(movedResults[0].name||snapXs[0]?.name||'')}" to "${targetLabel}".`:l==='ja'?`「${String(movedResults[0].name||snapXs[0]?.name||'')}」を「${targetLabel}」へ移動しました。`:`已将「${String(movedResults[0].name||snapXs[0]?.name||'')}」移动至「${targetLabel}」。`)
  :(l==='en'?`Moved ${movedResults.length} items to "${targetLabel}".`:l==='ja'?`${movedResults.length} 件を「${targetLabel}」へ移動しました。`:`已将 ${movedResults.length} 项移动至「${targetLabel}」。`)
 const summary=notes.length?head+' '+notes.join(' '):head
 const undoDeadline=Date.now()+UNDO_WINDOW_MS
 const canUndoUi=()=>!ctx||(!ctx.isStaleView?.()&&(ctx.isViewActive?ctx.isViewActive():!ctx.signal.aborted))
 let undoSubmitted=false
 let undoEntry!:RecentUndoEntry
 const restoreFocusIfLost=()=>{
  if(!canUndoUi()||document.querySelector('dialog[open]'))return
  const act=document.activeElement
  if(!act||act===document.body||!act.isConnected)ctx?.onFocusReturn?.()
 }
 const runUndo=async(source:'toast'|'modal'|'key')=>{
  if(undoSubmitted)return
  if(snapUid&&state.user?.id!==snapUid)return
  if(Date.now()>undoDeadline){
   undoEntry.expiredNotified=true
   toast(undoExpiredGenericMsg(),false)
   if(source==='modal')restoreFocusIfLost()
   return
  }
  if(moveOpInFlight){
   toast(t('正在移动所选项目，请等待当前移动完成。|Move is already in progress; wait for it to finish.|移動を実行中です。完了までお待ちください。'),true)
   if(source==='modal')restoreFocusIfLost()
   return
  }
  undoSubmitted=true
  undoEntry.consumed=true
  moveOpInFlight=true
  if(undoEntry.dismiss){
   const dFn=undoEntry.dismiss
   undoEntry.dismiss=undefined
   if(activeUndoToastDismiss===dFn)activeUndoToastDismiss=null
   if(source!=='toast')dFn()
  }
  const undoItems=movedResults.map(r=>({
   id:String(r.id||''),
   parentId:String(r.oldParentId||''),
   ...(r.renamedFrom?{name:String(r.renamedFrom)}:{}),
   expectedParentId:String(r.parentId||''),
   expectedName:String(r.name||''),
   expectedUpdatedAt:String(r.updatedAt||''),
   expectedVersionId:String(r.versionId||'')
  }))
  const undoSnapEntries:Entry[]=undoItems.map(u=>({id:u.id,name:names.get(u.id)||u.expectedName||u.id,kind:'file',size:0,updatedAt:''}))
  const uncertainUndoMsg=t('未收到服务器完整响应，无法确认撤销移动是否已生效（未自动重试）；已触发刷新，请核实目录列表。|Did not receive a complete server response; it is uncertain whether Undo move succeeded (not retried automatically). A refresh has been triggered—verify the folder listing.|サーバーから完全な応答を受信できなかったため、移動の取り消しが反映されたか確認できません（自動再送は行いません）。一覧を更新して確認してください。')
  let undoRes:{succeeded?:string[];failed?:Data[]}
  try{
   undoRes=await post<{succeeded?:string[];failed?:Data[]}>('/files/batch',{action:'move',partial:true,undo:true,items:undoItems})
  }catch(err){
   if(err instanceof ApiError&&err.status===401)return
   if(snapUid&&state.user?.id!==snapUid)return
   if(ctx)ctx.onRefresh(undefined,false)
   else state.refresh()
   notifySpaceAndFilesChanged()
   toast(isUncertainCopyResponse(err)?uncertainUndoMsg:message(err),true)
   if(source==='modal'||source==='key')restoreFocusIfLost()
   return
  }finally{
   moveOpInFlight=false
  }
  if(snapUid&&state.user?.id!==snapUid)return
  const undoParsed=parseBatchReceipt(undoRes,undoSnapEntries)
  const {validProtocol:undoValid,okIds:undone,failed:undoFailed,unaccounted:undoUnconfirmed}=undoParsed
  if(!undoValid||(undone.length===0&&undoFailed.length===0&&undoSnapEntries.length>0)){
   if(ctx)ctx.onRefresh(undefined,false)
   else state.refresh()
   notifySpaceAndFilesChanged()
   toast(uncertainUndoMsg,true)
   if(source==='modal'||source==='key')restoreFocusIfLost()
   return
  }
  if(ctx)ctx.onRefresh(undefined,false,canUndoUi()&&undone.length?undone:undefined)
  else state.refresh()
  notifySpaceAndFilesChanged()
  const resultLabel='撤销移动结果|Undo move results|移動取り消し結果'
  if(!undoFailed.length&&!undoUnconfirmed.length){
   toast(l==='en'?`Undid move for ${undone.length} item(s).`:l==='ja'?`${undone.length} 件の移動を取り消しました。`:`已撤销移动，共恢复 ${undone.length} 项至原位置。`)
   if(source==='modal'||source==='key')restoreFocusIfLost()
  }else if(canUndoUi()&&!document.querySelector('dialog[open]')){
   const undoFailNote=l==='en'
    ?`Items that could not be undone or remain unconfirmed stay in "${targetLabel}" (or their latest location); verify before moving again.`
    :l==='ja'
     ?`元に戻せなかった項目や結果未確認の項目は「${targetLabel}」（または最新の場所）に残っています。状態を確認してから再操作してください。`
     :`未能撤销或结果未知的项目仍保留在「${targetLabel}」（或其最新位置），请核实后再决定是否手动移动。`
   showFileBatchFailures(resultLabel,undone.length,undoFailed,names,()=>{
    if(!canUndoUi())return
    if(undone.length&&ctx?.onFocusRestored)ctx.onFocusRestored(undone)
    else ctx?.onFocusReturn?.()
   },{
    signal:ctx?.signal,
    unconfirmed:undoUnconfirmed,
    reasonFn:f=>moveUndoFailureReason(f,targetLabel),
    note:undoFailNote
   })
  }else if(undone.length===0&&undoFailed.length===1&&!undoUnconfirmed.length){
   toast(moveUndoFailureReason(undoFailed[0],targetLabel),true)
   if(source==='modal'||source==='key')restoreFocusIfLost()
  }else{
   ctx?.offerUndoDetails?.(resultLabel,()=>showFileBatchFailures(resultLabel,undone.length,undoFailed,names,undefined,{
    signal:ctx?.signal,unconfirmed:undoUnconfirmed,reasonFn:f=>moveUndoFailureReason(f,targetLabel)
   }))
   toast(l==='en'
    ?`Undo move: ${undone.length} restored, ${undoFailed.length} failed${undoUnconfirmed.length?`, ${undoUnconfirmed.length} unconfirmed`:''}.`
    :l==='ja'
     ?`移動取り消し：復元 ${undone.length} 件、失敗 ${undoFailed.length} 件${undoUnconfirmed.length?`、未確認 ${undoUnconfirmed.length} 件`:''}。`
     :`撤销移动：恢复 ${undone.length} 项，失败 ${undoFailed.length} 项${undoUnconfirmed.length?`，结果未知 ${undoUnconfirmed.length} 项`:''}。`,true)
   if(source==='modal'||source==='key')restoreFocusIfLost()
  }
 }
 undoEntry=registerUndoEntry('move',snapUid,undoDeadline,()=>runUndo('key'))
 const showUndoToast=()=>{
  if(undoSubmitted)return
  if(snapUid&&state.user?.id!==snapUid)return
  if(Date.now()>=undoDeadline)return
  if(undoEntry.id!==undoEntrySeq){
   if(!document.querySelector('.toastAction'))toast(summary,!allClean)
   return
  }
  showManagedUndoToast(undoEntry,summary,()=>runUndo('toast'),!allClean,()=>{if(canUndoUi())ctx?.onFocusReturn?.()},{expiredMessage:undoExpiredGenericMsg()})
 }
 if(!allClean&&canModal){
  const partialNotes:string[]=[head]
  if(renamedResults.length===1&&movedResults.length===1){
   partialNotes.push(l==='en'?`Auto-renamed to "${String(renamedResults[0].name)}".`:l==='ja'?`「${String(renamedResults[0].name)}」に自動改名しました。`:`因同名已自动重命名为「${String(renamedResults[0].name)}」。`)
  }else if(renamedResults.length>0){
   partialNotes.push(l==='en'?`${renamedResults.length} auto-renamed.`:l==='ja'?`${renamedResults.length} 件を自動改名しました。`:`其中 ${renamedResults.length} 项因同名已自动重命名。`)
  }
  if(overwrittenResults.length>0){
   partialNotes.push(l==='en'?`${overwrittenResults.length} overwritten as new version(s) (cannot be undone).`:l==='ja'?`${overwrittenResults.length} 件を新版として上書きしました（取り消し不可）。`:`另有 ${overwrittenResults.length} 项已覆盖生成新版本（不可撤销）。`)
  }
  if(skippedResults.length>0){
   partialNotes.push(l==='en'?`${skippedResults.length} skipped due to same name.`:l==='ja'?`${skippedResults.length} 件を同名のためスキップしました。`:`${skippedResults.length} 项因同名已跳过。`)
  }
  if(inPlaceResults.length>0){
   partialNotes.push(l==='en'?`${inPlaceResults.length} already in "${targetLabel}".`:l==='ja'?`${inPlaceResults.length} 件はすでに「${targetLabel}」内にあります。`:`${inPlaceResults.length} 项已在「${targetLabel}」中。`)
  }
  if(revokedLinks>0){
   partialNotes.push(l==='en'?`${revokedLinks} source share link(s) revoked.`:l==='ja'?`元ファイルの共有リンク ${revokedLinks} 件を失効しました。`:`已撤销源文件关联的 ${revokedLinks} 个分享链接。`)
  }
  partialNotes.push(t('未移动或结果未知的项目仍保留在当前列表中（原选中的未移动项仍保持选中）；撤销仅恢复本次常规移动项（5 秒内有效）。|Items that failed or remain unconfirmed stay in the current list (and stay selected); Undo reverts confirmed moved items only (within 5 seconds).|移動できなかった項目や結果未確認の項目は一覧に残ります（選択も維持されます）。取り消しは今回の通常移動分のみ戻します（5秒以内）。'))
  const partialFailureModal=()=>{
   dismissActiveUndoToast()
   showFileBatchFailures(move,removedIds.length,failed,names,()=>{
    if(ctx?.signal.aborted)return
    focusAfterMove()
    if(!undoSubmitted)showUndoToast()
   },{
    signal:ctx?.signal,
    unconfirmed:unaccounted,
    note:partialNotes.join(' '),
    extraAction:{
     label:'撤销本次已移动项|Undo moved items|移動済みを元に戻す',
     expiresAt:undoDeadline,
     expiredLabel:'5 秒撤销已过期|5s undo expired|5秒の取り消し期限切れ',
     expiredMessage:undoExpiredGenericMsg(),
     onClick:()=>{void runUndo('modal')}
    }
   })
  }
  return {retainedIds,removedIds,openResult:partialFailureModal,fallbackPostClose:showUndoToast}
 }
 return {retainedIds,removedIds,postClose:showUndoToast}
}
interface CopyItemsOutcome{
 authExpired?:boolean
 busy?:boolean
 postClose?:()=>void
 openResult?:()=>void
 fallbackPostClose?:()=>void
 retainedIds?:string[]
}
async function copyItems(xs:Entry[],targetParentId:string,targetLabel:string,conflictMode='rename',targetOwnerId='',ctx?:BatchMutationContext):Promise<CopyItemsOutcome>{
 const snapXs=snapshotEntries(xs)
 if(!snapXs.length)return {}
 const snapUid=state.user?.id
 if(ctx?.startCopy&&!ctx.startCopy())return {busy:true}
 const allSnapIds=snapXs.map(y=>y.id)
 const uncertainCopyMsg=t('未收到服务器完整响应，无法确认复制请求是否已受理或完成（未自动重试）；已触发刷新，请先核实目标目录及空间用量后再决定是否重新复制。|Did not receive a complete server response; it is uncertain whether the copy request was accepted or completed (nothing will be re-sent automatically). A refresh has been triggered—verify the target folder and quota before copying again.|サーバーから完全な応答を受信できなかったため、コピーが受付または完了したか確認できません（自動再送は行いません）。一覧と容量を更新して保存先フォルダを確認してから再操作をご判断ください。')
 let res:{succeeded?:string[];failed?:Data[];results?:Data[];copyJobs?:Data[]}
 try{
  res=await post<{succeeded?:string[];failed?:Data[];results?:Data[];copyJobs?:Data[]}>('/files/batch',{action:'copy',partial:true,conflict:conflictMode,ids:allSnapIds,parentId:targetParentId})
 }catch(e){
  if(state.user?.id!==snapUid)return {authExpired:true}
  if(e instanceof ApiError&&e.status===401)return {authExpired:true}
  if(e instanceof ApiError&&e.status===507&&e.code==='quota'){
   notifySpaceAndFilesChanged()
   const isOtherOwner=Boolean(targetOwnerId&&state.user?.id&&targetOwnerId!==state.user.id)
   const quotaMsg=t(isOtherOwner
    ?'目标文件夹所有者空间不足，整批复制已取消（未占用配额）。|Destination folder owner does not have enough quota; the copy batch was rejected without reserving space.|保存先フォルダ所有者の容量が不足しているため、一括コピーは受付されませんでした（容量予約なし）。'
    :'个人配额空间不足，整批复制已取消；可在空间分析中清理。|Insufficient personal quota; the copy batch was rejected. Free up space in Space analysis.|個人容量が不足しているため一括コピーできませんでした。容量分析で整理してください。')
   return {retainedIds:allSnapIds,postClose:()=>toast(quotaMsg,true)}
  }
  if(e instanceof ApiError&&e.status===507&&(e.code==='capacity'||e.code==='pool_no_single_fit'||e.code==='pool_file_too_large')){
   notifySpaceAndFilesChanged()
   const capMsg=t('服务器存储暂无足够可写空间，整批复制已取消（非个人配额问题，清理个人文件不一定能解决），请联系管理员处理。|Server storage does not have enough writable space; the copy batch was rejected (not your personal quota—deleting your files may not help). Contact an administrator.|サーバーのストレージに十分な空き容量がないため一括コピーは受付されませんでした（個人容量の問題ではなく、ファイル削除では解決しない場合があります）。管理者へご連絡ください。')
   return {retainedIds:allSnapIds,postClose:()=>toast(capMsg,true)}
  }
  if(e instanceof ApiError&&e.status===503&&(e.code==='readonly'||e.code==='pool_unavailable'||e.code==='offline'||e.code==='mount'||e.code==='authorization_required'||e.code==='profile'||e.code==='pool_staging_full'||e.code==='busy')){
   notifySpaceAndFilesChanged()
   const waitSec=e.retryAfterMs!==undefined&&e.retryAfterMs>0?Math.ceil(e.retryAfterMs/1000):0
   const l=lang()
   const msg=e.code==='readonly'
    ?t('服务器存储当前为只读状态，暂时无法复制，请联系管理员处理。|Server storage is currently read-only and cannot accept copies. Contact an administrator.|サーバーのストレージは現在読み取り専用のためコピーできません。管理者へご連絡ください。')
    :e.code==='pool_staging_full'
     ?(waitSec>0
      ?(l==='en'?`The server is busy processing files; copying was not started. Try again after ${waitSec}s.`:l==='ja'?`サーバーが多くのファイルを処理しているためコピーを開始できませんでした。${waitSec}秒後に再試行してください。`:`服务器正在处理较多文件，复制未能开始，请在 ${waitSec} 秒后重试。`)
      :t('服务器正在处理较多文件，复制未能开始，请稍后重试。|The server is busy processing files; copying was not started. Try again shortly.|サーバーが多くのファイルを処理しているためコピーを開始できませんでした。しばらくしてから再試行してください。'))
     :e.code==='busy'
      ?(waitSec>0
       ?(l==='en'?`The server is busy; copying was not started. Try again after ${waitSec}s.`:l==='ja'?`サーバーが混み合っているためコピーを開始できませんでした。${waitSec}秒後に再試行してください。`:`服务器暂时繁忙，复制未能开始，请在 ${waitSec} 秒后重试。`)
       :t('服务器暂时繁忙，复制未能开始，请稍后重试。|The server is busy; copying was not started. Try again shortly.|サーバーが混み合っているためコピーを開始できませんでした。しばらくしてから再試行してください。'))
      :t('服务器存储暂时不可用，复制未能开始，请稍后重试或联系管理员。|Server storage is temporarily unavailable so copying could not start. Retry later or contact an administrator.|サーバーのストレージが一時的に利用できないためコピーを開始できませんでした。後で再試行するか管理者へご連絡ください。')
   return {retainedIds:allSnapIds,postClose:()=>toast(msg,true)}
  }
  if(isUncertainCopyResponse(e)){
   if(ctx)ctx.onRefresh(undefined,false)
   else state.refresh()
   notifySpaceAndFilesChanged()
   return {retainedIds:allSnapIds,postClose:()=>toast(uncertainCopyMsg,true)}
  }
  if(e instanceof ApiError&&(e.status===403||e.status===404||e.status===409||e.status>=500)){
   if(ctx)ctx.onRefresh(undefined,false)
   else state.refresh()
   notifySpaceAndFilesChanged()
  }
  const errMsg=message(e)
  return {retainedIds:allSnapIds,postClose:()=>toast(errMsg,true)}
 }finally{
  ctx?.endCopy?.()
 }
 if(state.user?.id!==snapUid)return {authExpired:true}
 const parsed=parseBatchReceipt(res,snapXs,true)
 const {validProtocol,okIds,failed,failedIds,unaccounted}=parsed
 const rawCopyJobs=res&&typeof res==='object'&&Array.isArray(res.copyJobs)?res.copyJobs:[]
 if(!validProtocol||(okIds.length===0&&failed.length===0&&rawCopyJobs.length===0&&snapXs.length>0)){
  if(ctx)ctx.onRefresh(undefined,false)
  else state.refresh()
  notifySpaceAndFilesChanged()
  return {retainedIds:allSnapIds,postClose:()=>toast(uncertainCopyMsg,true)}
 }
 const okResults=parsed.results
 const okCount=okIds.length
 const names=entryNameMap(snapXs)
 const isOtherOwner=Boolean(targetOwnerId&&state.user?.id&&targetOwnerId!==state.user.id)
 const copyFailureReason=(f:Data):string=>{
  if(isOtherOwner&&f?.code==='quota'){
   return t('目标文件夹所有者空间不足（未占用您的个人配额）|Destination folder owner has insufficient quota (does not use your personal quota)|保存先フォルダ所有者の容量が不足しています（ご自身の容量は消費しません）')
  }
  return fileBatchFailureReason(f)
 }
 const allClean=failed.length===0&&unaccounted.length===0
 const isAsyncCopyResult=(r:Data)=>r.async===true||Boolean(r.jobId)||r.status==='queued'||r.status==='copying'
 const asyncResults=okResults.filter(isAsyncCopyResult)
 const skippedResults=okResults.filter(r=>r.skipped===true&&!isAsyncCopyResult(r))
 const skippedIds=new Set(skippedResults.map(batchSourceId))
 const acceptedIds=okIds.filter(id=>!skippedIds.has(id))
 const retainedIds=[...failedIds,...unaccounted.map(y=>y.id),...skippedIds]
 if(ctx)ctx.onRefresh(acceptedIds,allClean,undefined,'destination')
 else state.refresh()
 notifySpaceAndFilesChanged()
 const l=lang()
 const canModal=!ctx?.signal.aborted&&!ctx?.isStaleView?.()
 const focusAfterCopy=()=>{
  if(ctx?.signal.aborted||ctx?.isStaleView?.())return
  if(ctx?.onFocusAfterTrash)ctx.onFocusAfterTrash(retainedIds,[])
  else ctx?.onFocusReturn?.()
 }
 const retainedHint=t('未复制或结果未知的项目仍保留在当前列表中（原选中的失败项仍保持选中），请核实后再操作。|Items that failed or remain unconfirmed stay in the current list (and stay selected) so you can review them.|コピーできなかった項目や結果未確認の項目は一覧に残ります（選択も維持されます）。確認してから再操作してください。')
 if(!okCount&&!unaccounted.length){
  if(failed.length>1){
   const failMsg=l==='en'?`${failed.length} item(s) failed to copy.`:l==='ja'?`${failed.length} 件のコピーに失敗しました。`:`${failed.length} 项复制失败。`
   if(canModal){
    return {
     retainedIds,
     openResult:()=>showFileBatchFailures(duplicate,0,failed,names,focusAfterCopy,{signal:ctx?.signal,note:retainedHint,reasonFn:copyFailureReason}),
     fallbackPostClose:()=>toast(failMsg,true)
    }
   }
   return {retainedIds,postClose:()=>toast(failMsg,true)}
  }
  const f0=failed[0]
  const reason=f0?copyFailureReason(f0):t('未能复制所选项目|Could not copy selected items|選択項目をコピーできませんでした')
  return {retainedIds,postClose:()=>toast(reason,true)}
 }
 const overwrittenResults=okResults.filter(r=>r.overwritten===true&&!isAsyncCopyResult(r))
 const copiedResults=okResults.filter(r=>r.skipped!==true&&r.overwritten!==true&&!isAsyncCopyResult(r))
 const renamedResults=copiedResults.filter(r=>Boolean(r.renamedFrom))
 const queuedCount=asyncResults.length||(rawCopyJobs.length>0&&!copiedResults.length&&!overwrittenResults.length&&!skippedResults.length?okCount:0)
 const syncOkCount=Math.max(0,acceptedIds.length-queuedCount)
 const parts:string[]=[]
 if(asyncResults.length>0){
  parts.push(isOtherOwner
   ?(l==='en'
    ?`Accepted ${asyncResults.length} item(s) for background physical copy to "${targetLabel}" (not finished yet; destination owner’s quota reserved, items will appear once completed).`
    :l==='ja'
     ?`${asyncResults.length} 件の「${targetLabel}」へのバックグラウンド物理コピーを受け付けました（未完了・保存先所有者の容量を予約済み、完了後に表示されます）。`
     :`已受理 ${asyncResults.length} 项后台物理复制至「${targetLabel}」（尚未完成；目标所有者配额已预占，完成后自动显示）。`)
   :(l==='en'
    ?`Accepted ${asyncResults.length} item(s) for background physical copy to "${targetLabel}" (not finished yet; your personal quota reserved, items will appear once completed).`
    :l==='ja'
     ?`${asyncResults.length} 件の「${targetLabel}」へのバックグラウンド物理コピーを受け付けました（未完了・ご自身の容量を予約済み、完了後に表示されます）。`
     :`已受理 ${asyncResults.length} 项后台物理复制至「${targetLabel}」（尚未完成；本人配额已预占，完成后自动显示）。`))
 }
 if(copiedResults.length===1&&!queuedCount&&!overwrittenResults.length&&!skippedResults.length&&!failed.length&&!unaccounted.length){
  const nm=String(copiedResults[0].name||snapXs[0]?.name||'')
  parts.push(l==='en'?`Copied "${nm}" to "${targetLabel}".`:l==='ja'?`「${nm}」を「${targetLabel}」へコピーしました。`:`已将「${nm}」复制至「${targetLabel}」。`)
 }else if(copiedResults.length>0){
  parts.push(l==='en'?`Copied ${copiedResults.length} item(s) to "${targetLabel}".`:l==='ja'?`${copiedResults.length} 件を「${targetLabel}」へコピーしました。`:`已复制 ${copiedResults.length} 项至「${targetLabel}」。`)
 }
 if(renamedResults.length===1&&copiedResults.length===1){
  parts.push(l==='en'?`Auto-renamed to "${String(renamedResults[0].name)}".`:l==='ja'?`「${String(renamedResults[0].name)}」に自動改名しました。`:`因同名已自动重命名为「${String(renamedResults[0].name)}」。`)
 }else if(renamedResults.length>0){
  parts.push(l==='en'?`${renamedResults.length} auto-renamed.`:l==='ja'?`${renamedResults.length} 件を自動改名しました。`:`其中 ${renamedResults.length} 项因同名已自动重命名。`)
 }
 if(overwrittenResults.length===1&&!copiedResults.length&&!queuedCount){
  parts.push(l==='en'?`Overwrote "${String(overwrittenResults[0].name||snapXs[0]?.name||'')}" in "${targetLabel}" as a new version.`:l==='ja'?`「${targetLabel}」内の「${String(overwrittenResults[0].name||snapXs[0]?.name||'')}」を新版として上書きしました。`:`已将「${String(overwrittenResults[0].name||snapXs[0]?.name||'')}」覆盖至「${targetLabel}」并生成新版本。`)
 }else if(overwrittenResults.length>0){
  parts.push(l==='en'?`${overwrittenResults.length} overwritten as new version(s).`:l==='ja'?`${overwrittenResults.length} 件を新版として上書きしました。`:`${overwrittenResults.length} 个同名文件已覆盖生成新版本。`)
 }
 if(skippedResults.length>0){
  parts.push(l==='en'?`${skippedResults.length} skipped due to same name.`:l==='ja'?`${skippedResults.length} 件を同名のためスキップしました。`:`${skippedResults.length} 项因同名已跳过。`)
 }
 if(!parts.length&&okCount>0){
  parts.push(queuedCount>0
   ?(l==='en'?`Accepted ${queuedCount} item(s) for background copy to "${targetLabel}" (not finished yet; verify destination folder once completed).`:l==='ja'?`${queuedCount} 件の「${targetLabel}」へのバックグラウンドコピーを受け付けました（未完了・完了後に保存先をご確認ください）。`:`已受理 ${queuedCount} 项后台复制至「${targetLabel}」（尚未完成，请以目标目录最终状态为准）。`)
   :(l==='en'?`Copied ${okCount} item(s) to "${targetLabel}".`:l==='ja'?`${okCount} 件を「${targetLabel}」へコピーしました。`:`已复制 ${okCount} 项至「${targetLabel}」。`))
 }
 const headSummary=parts.join(' ')
 if(failed.length>0){
  parts.push(l==='en'?`${failed.length} failed.`:l==='ja'?`${failed.length} 件失敗しました。`:`${failed.length} 项复制失败。`)
 }
 if(unaccounted.length>0){
  parts.push(l==='en'?`${unaccounted.length} unconfirmed (not retried; verify target folder).`:l==='ja'?`${unaccounted.length} 件は結果未確認です（自動再送なし・保存先を確認）。`:`${unaccounted.length} 项结果未知（未自动重试，请核实目标目录）。`)
 }
 const summaryMsg=parts.join(' ')
 if(!allClean){
  const partialNote=headSummary?`${headSummary} ${retainedHint}`:retainedHint
  const openDestAct=queuedCount>0&&!ctx?.isCurrentFolder?.(targetParentId)
   ?{label:'查看目标目录|Open destination|保存先を開く',onClick:()=>openFolder(targetParentId)}
   :undefined
  if(canModal){
   return {
    retainedIds,
    openResult:()=>showFileBatchFailures(duplicate,syncOkCount,failed,names,focusAfterCopy,{
     signal:ctx?.signal,
     queuedCount,
     unconfirmed:unaccounted,
     note:partialNote,
     reasonFn:copyFailureReason,
     extraAction:openDestAct
    }),
    fallbackPostClose:()=>toast(summaryMsg,true)
   }
  }
  return {retainedIds,postClose:()=>toast(summaryMsg,true)}
 }
 if(queuedCount>0&&!ctx?.isCurrentFolder?.(targetParentId)){
  return {
   retainedIds:[],
   postClose:()=>{
    actionToast(summaryMsg,'查看目标目录|Open destination|保存先を開く',()=>openFolder(targetParentId),6500,false,()=>{
     if(!ctx?.signal.aborted&&!ctx?.isStaleView?.())ctx?.onFocusReturn?.()
    })
   }
  }
 }
 return {retainedIds:[],postClose:()=>toast(summaryMsg,false)}
}
function trashGuardSpec(y:Entry){
 return {
  id:y.id,
  expectedParentId:y.parentId||'',
  expectedName:y.name,
  expectedDeletedAt:String(y.deletedAt||''),
  expectedUpdatedAt:y.updatedAt||'',
  expectedVersionId:String(y.versionId||'')
 }
}
// Copy and overwrite receipts identify the destination by id. Skips and
// ordinary moves use the original id. Only reconcile once per source.
function batchSourceId(r:Data):string{
 return typeof r.sourceId==='string'&&r.sourceId?r.sourceId:typeof r.id==='string'?r.id:''
}
function parseBatchReceipt(res:unknown,snapXs:Entry[],bySource=false){
 const seenIds=new Set(snapXs.map(y=>y.id))
 const validProtocol=Boolean(res&&typeof res==='object'&&Array.isArray((res as Data).succeeded)&&Array.isArray((res as Data).failed))
 if(!validProtocol){
  return {validProtocol:false,okIds:[] as string[],failed:[] as Data[],failedIds:[] as string[],unaccounted:snapXs.slice(),results:[] as Data[]}
 }
 const rawOk=(res as Data).succeeded as unknown[]
 const rawFailed=(res as Data).failed as unknown[]
 const rawResults=Array.isArray((res as Data).results)?((res as Data).results as unknown[]):[]
 const okSet=new Set<string>()
 for(const item of rawOk){
  if(typeof item==='string'&&seenIds.has(item))okSet.add(item)
 }
 const failIdSet=new Set<string>()
 const failById=new Map<string,Data>()
 const extraFailed:Data[]=[]
 for(const item of rawFailed){
  if(item&&typeof item==='object'){
   const rec=item as Data
   const fid=typeof rec.id==='string'?rec.id:''
   if(fid&&seenIds.has(fid)){
    failIdSet.add(fid)
    if(!failById.has(fid))failById.set(fid,rec)
   }else{
    extraFailed.push(rec)
   }
  }
 }
 // Never relax a conflicting receipt (same ID in both succeeded and failed) into success:
 // classify conflicting IDs as unaccounted/unconfirmed so they remain retained for review.
 for(const fid of [...okSet]){
  if(failIdSet.has(fid)){
   okSet.delete(fid)
   failIdSet.delete(fid)
   failById.delete(fid)
  }
 }
 const okIds=[...okSet]
 const failed=[...failById.values(),...extraFailed]
 const failedIds=[...failIdSet]
 const unaccounted=snapXs.filter(y=>!okSet.has(y.id)&&!failIdSet.has(y.id))
 const results:Data[]=[]
 const seenResultIds=new Set<string>()
 for(const r of rawResults){
  if(r&&typeof r==='object'){
   const rec=r as Data
   const rid=bySource?batchSourceId(rec):typeof rec.id==='string'?rec.id:''
   if(rid&&okSet.has(rid)&&!seenResultIds.has(rid)){seenResultIds.add(rid);results.push(rec)}
  }
 }
 return {validProtocol:true,okIds,failed,failedIds,unaccounted,results}
}
function trashGuardFailureReason(f:Data):string{
 if(f?.code==='modified'){
  return t('已在其他设备还原、更新或重新移入回收站，已保留最新内容，请核对后再确认|Restored, updated, or re-trashed elsewhere; latest content kept—review before confirming again|別端末で復元・更新・再削除されたため最新の内容を保持しました。確認のうえ再操作してください')
 }
 return fileBatchFailureReason(f)
}
function trashUndoFailureReason(f:Data):string{
 if(f?.code==='modified'){
  return t('无法撤销：已被修改（已在其他设备还原、更新或重新移入回收站，已保留最新内容）。|Can’t undo — it has been changed (restored, updated, or re-trashed elsewhere; latest content kept).|変更されたため、元に戻せません（別端末で復元・更新・再削除されたため最新の内容を保持しました）。')
 }
 return fileBatchFailureReason(f)
}
function showPurgeBatchResult(snapXs:Entry[],okIds:string[],failed:Data[],unaccounted:Entry[],signal?:AbortSignal,onClose?:()=>void){
 const l=lang()
 const names=entryNameMap(snapXs)
 const summaryParts:string[]=[
  l==='en'?`Permanently deleted: ${okIds.length}`:l==='ja'?`完全削除済み ${okIds.length} 件`:`已彻底删除 ${okIds.length} 项`,
  l==='en'?`Failed: ${failed.length}`:l==='ja'?`失敗 ${failed.length} 件`:`失败 ${failed.length} 项`
 ]
 if(unaccounted.length>0){
  summaryParts.push(l==='en'?`Unconfirmed: ${unaccounted.length}`:l==='ja'?`結果未確認 ${unaccounted.length} 件`:`结果未知 ${unaccounted.length} 项`)
 }
 const sections:Child[]=[h('strong','wrap',summaryParts.join(l==='en'?' · ':'、'))]
 if(failed.length>0){
  const maxShown=50
  const failList=h('ul','batchResultList')
  for(const f of failed.slice(0,maxShown)){
   const fid=String(f?.id||'')
   const label=names.get(fid)||fid||t('未知项目|Unknown item|不明な項目')
   failList.append(h('li','wrap',`${label}：${trashGuardFailureReason(f)}`))
  }
  const failMore=failed.length>maxShown
   ?hint(l==='en'?`Showing the first ${maxShown} of ${failed.length} failed items.`:l==='ja'?`失敗 ${failed.length} 件のうち先頭 ${maxShown} 件を表示しています。`:`仅展示前 ${maxShown} 条失败项（共 ${failed.length} 项失败）。`)
   :null
  sections.push(h('section','stack detailSection',
   h('strong','wrap',t('未能彻底删除（已保留在回收站供核实）：|Could not delete forever (kept in Trash for review):|完全削除できなかった項目（確認のためゴミ箱に保持）：')),
   failList,
   failMore
  ))
 }
 if(unaccounted.length>0){
  const maxShown=50
  const unkList=h('ul','batchResultList')
  for(const item of unaccounted.slice(0,maxShown)){
   unkList.append(h('li','wrap',item.name))
  }
  const unkMore=unaccounted.length>maxShown
   ?hint(l==='en'?`Showing the first ${maxShown} of ${unaccounted.length} unconfirmed items.`:l==='ja'?`未確認 ${unaccounted.length} 件のうち先頭 ${maxShown} 件を表示しています。`:`仅展示前 ${maxShown} 条结果未知项（共 ${unaccounted.length} 项）。`)
   :null
  sections.push(h('section','stack detailSection',
   h('strong','wrap',t('未收到确认回执（结果未知，未自动重试，请刷新回收站核实）：|No confirmation received (outcome uncertain; not retried automatically—refresh Trash to verify):|確認応答なし（結果未確認・自動再試行なし。ゴミ箱を更新して確認してください）：')),
   unkList,
   unkMore
  ))
 }
 if(okIds.length>0){
  const maxShown=20
  const okList=h('ul','batchResultList')
  for(const oid of okIds.slice(0,maxShown)){
   okList.append(h('li','wrap',names.get(oid)||oid))
  }
  const okMore=okIds.length>maxShown
   ?hint(l==='en'?`Showing the first ${maxShown} of ${okIds.length} deleted items.`:l==='ja'?`完全削除済み ${okIds.length} 件のうち先頭 ${maxShown} 件を表示しています。`:`仅展示前 ${maxShown} 条已彻底删除项（共 ${okIds.length} 项）。`)
   :null
  sections.push(h('section','stack detailSection',
   h('strong','wrap',t('已彻底删除（不可恢复）：|Permanently deleted (cannot be recovered):|完全削除済み（復元不可）：')),
   okList,
   okMore
  ))
 }
 sections.push(hint('未删除或结果未知的项目已保留在回收站列表中（原选中的未删项仍保持选中），请核实最新状态后再决定是否重新操作。|Items that were not deleted or remain unconfirmed stay in Trash (previously selected failed items remain selected) so you can review them before taking further action.|削除されなかった項目や結果未確認の項目はゴミ箱に残ります（元の選択も維持されます）。最新状態を確認してから再操作をご判断ください。'))
 const closeBtn=btn(closeText,()=>d.close(),'primary')
 const d=modal(purge,...sections,row(closeBtn))
 d.dataset.customFocus='1'
 const closeOnAbort=()=>{if(d.open)d.close()}
 if(signal)signal.addEventListener('abort',closeOnAbort,{once:true})
 d.addEventListener('close',()=>{
  if(signal)signal.removeEventListener('abort',closeOnAbort)
  if(!signal?.aborted&&!document.querySelector('dialog[open]'))onClose?.()
 },{once:true})
 closeBtn.focus({preventScroll:true})
}
export const create=(parent:string,opener?:HTMLElement|null,ctx?:Partial<BatchMutationContext>,targetLabel?:string)=>{
 const snapUid=state.user?.id||''
 const abortSig=ctx?.signal
 const locLabel=(targetLabel||'').trim()
 const l0=lang()
 const locLine=locLabel
  ?h('p','muted wrap',l0==='en'?`Location: ${locLabel}`:l0==='ja'?`作成先：${locLabel}`:`新建位置：${locLabel}`)
  :null
 const e=input('name','text','')
 const nameField=attachEntryNameField(e)
 const refreshAfter=(focusIds?:string[]):boolean=>{
  if(ctx?.onRefresh){ctx.onRefresh(undefined,false,focusIds);return true}
  const ev=new CustomEvent<{uid?:string;reason?:string;parentId?:string;focusIds?:string[];handled?:boolean;focusHandled?:boolean}>('fileschanged',{detail:{uid:snapUid||state.user?.id,reason:'change',parentId:parent,focusIds}})
  window.dispatchEvent(ev)
  if(!ev.detail.handled)state.refresh()
  return Boolean(ev.detail.focusHandled)
 }
 let submitting=false,createdOnce=false,authExpired=false,handledInList=false
 let createdEntry:Entry|null=null
 let d:HTMLDialogElement
 let headerCloseBtn:HTMLButtonElement|null=null
 let submitBtn:HTMLButtonElement|null=null
 const cancelBtn=btn('取消|Cancel|キャンセル',()=>{
  if(!submitting&&d.open)d.close()
 },'outline')
 const formEl=topErrorForm('创建|Create|作成',async v=>{
  if(submitting||createdOnce||!d.open||abortSig?.aborted)return
  nameField.clearLiveError()
  const nextName=String(v.name||'').trim()
  const nameErr=validateEntryName(nextName)
  if(nameErr){nameField.sync(false);e.focus({preventScroll:true});throw Error(nameErr)}
  submitting=true
  cancelBtn.disabled=true
  if(headerCloseBtn)headerCloseBtn.disabled=true
  try{
   const created=await folder(parent,nextName)
   if(snapUid&&state.user?.id!==snapUid){
    authExpired=true
    if(d.open)d.close()
    return
   }
   createdOnce=true
   createdEntry=created
   if(submitBtn)submitBtn.dataset.keepDisabled='1'
   const actualName=created?.name||nextName
   const canFocusList=!abortSig?.aborted&&(!ctx?.isViewActive||ctx.isViewActive())
   handledInList=refreshAfter(canFocusList&&created?.id?[created.id]:undefined)
   if(d.open)d.close()
   if(state.user?.id)notifSync.broadcastFilesChanged(state.user.id)
   const l=lang()
   toast(locLabel
    ?(l==='en'?`Created folder "${actualName}" in "${locLabel}".`:l==='ja'?`「${locLabel}」にフォルダ「${actualName}」を作成しました。`:`已在「${locLabel}」中新建文件夹「${actualName}」。`)
    :(l==='en'?`Created folder "${actualName}".`:l==='ja'?`フォルダ「${actualName}」を作成しました。`:`已新建文件夹「${actualName}」。`))
  }catch(err){
   if(err instanceof ApiError&&err.status===401){
    authExpired=true
    if(d.open)d.close()
    return
   }
   if(snapUid&&state.user?.id!==snapUid){
    authExpired=true
    if(d.open)d.close()
    return
   }
   if(err instanceof ApiError&&err.status===409&&typeof err.data?.suggestedName==='string'&&err.data.suggestedName){
    refreshAfter()
    if(abortSig?.aborted||!d.open)return
    const sug=err.data.suggestedName
    e.value=sug
    nameField.sync(false)
    e.focus({preventScroll:true});e.select()
    const l=lang()
    throw Error(l==='en'
     ?`A folder with this name already exists. Suggested name "${sug}" has been filled in—submit again or edit.`
     :l==='ja'
      ?`同名の項目が既に存在します。候補名「${sug}」を入力しました。そのまま作成するか編集してください。`
      :`同名项目已存在，已自动填入建议名称「${sug}」，可直接创建或修改。`)
   }
   if((err instanceof ApiError&&(err.status===409||err.status===403||err.status===404))||isUncertainCopyResponse(err))refreshAfter()
   if(abortSig?.aborted||!d.open)return
   e.focus({preventScroll:true})
   throw err
  }finally{
   submitting=false
   if(d.open){
    cancelBtn.disabled=false
    if(headerCloseBtn)headerCloseBtn.disabled=false
   }
  }
 },field(labels.name,e,true),nameField.liveErrEl,nameField.meterEl,nameField.ruleEl)
 formEl.noValidate=true
 submitBtn=formEl.querySelector<HTMLButtonElement>('button.primary')
 if(submitBtn)submitBtn.replaceWith(h('div','row destFooter',cancelBtn,submitBtn))
 d=modal(newFolder,locLine,formEl)
 d.dataset.customFocus='1'
 headerCloseBtn=d.querySelector<HTMLButtonElement>('.end.icon')
 d.addEventListener('cancel',ev=>{if(submitting)ev.preventDefault()})
 const closeOnAbort=()=>{if(d.open)d.close()}
 if(abortSig)abortSig.addEventListener('abort',closeOnAbort,{once:true})
 d.addEventListener('close',()=>{
  if(abortSig)abortSig.removeEventListener('abort',closeOnAbort)
  if(abortSig?.aborted||authExpired||document.querySelector('dialog[open]'))return
  if(createdEntry){
   if(ctx?.onFocusReturn){ctx.onFocusReturn();return}
   if(!handledInList&&opener?.isConnected&&!(opener as HTMLButtonElement).disabled){opener.focus({preventScroll:true})}
   return
  }
  if(opener?.isConnected&&!(opener as HTMLButtonElement).disabled){opener.focus({preventScroll:true});return}
  ctx?.onFocusReturn?.()
 },{once:true})
 e.focus({preventScroll:true})
 e.select()
}
function describeEntries(xs:Entry[]){
 if(!xs.length)return ''
 if(xs.length===1)return xs[0].name
 const sep=lang()==='en'?', ':'、'
 const shown=xs.slice(0,3).map(y=>y.name).join(sep)
 const suffix=xs.length>3?t(' 等|…|ほか'):''
 return `${xs.length} ${t('项|items|件')}：${shown}${suffix}`
}
function destination(rawItems:Entry[],action:string,label:string,opener?:HTMLElement|null,ctx?:BatchMutationContext){
 const items=snapshotEntries(rawItems)
 if(!items.length)return
 const shareRoot=items[0]?.shareRootId||''
 const isSharedMove=action==='move'&&!!shareRoot
 const isCopy=action==='copy'
 const canCopyToCurrentShare=isCopy&&!!shareRoot&&items.every(y=>y.shareRootId===shareRoot&&y.permission!=='read')
 const SHARED_PICKER_ROOT='__shared__'
 const selectedIds=new Set(items.map(y=>y.id))
 const conflictSelect=select('conflict',{
  rename:'自动改名（保留原项目）|Auto-rename (keep existing)|自動改名（既存を保持）',
  skip:'跳过同名项目|Skip same-name items|同名項目をスキップ',
  overwrite:'覆盖同名文件（生成新版本）|Overwrite same-name files (new version)|同名ファイルを上書き（新版作成）'
 },'rename')
 const conflictHint=h('p',action==='move'?'envNotice wrap':'muted wrap',t(action==='move'
  ?'覆盖同名文件会将目标更新为新版本，同时移除源文件并使源文件的分享链接失效，且不能通过 5 秒撤销恢复；同名文件夹不支持覆盖。|Overwriting same-name files adds a new version to the target, removes the source file, revokes any share links on the source file, and cannot be undone with the 5-second Undo; same-name folders cannot be overwritten.|同名ファイルを上書きすると宛先に新版が追加され、元ファイルは削除されて元ファイルの共有リンクも失効します（5秒間の「元に戻す」では復元できません）。同名フォルダは上書きできません。'
  :'同名文件将在目标保留历史版本并追加新版本；同名文件夹不支持覆盖。|Same-name files keep existing version history and add a new version; same-name folders cannot be overwritten.|同名ファイルは履歴を保持したまま新版を追加します。同名フォルダは上書きできません。'))
 conflictHint.setAttribute('role','status')
 const syncConflictHint=()=>{conflictHint.hidden=conflictSelect.value!=='overwrite'}
 conflictSelect.onchange=syncConflictHint
 syncConflictHint()
 const statusEl=h('p','muted wrap')
 statusEl.setAttribute('role','status')
 statusEl.hidden=true
 const box=div(),d=modal(label,items.length?h('p','muted wrap',describeEntries(items)):null,field('同名冲突处理|If name exists|同名競合時の処理',conflictSelect),conflictHint,box,statusEl)
 d.classList.add('destDlg')
 d.dataset.customFocus='1'
 const headerCloseBtn=d.querySelector<HTMLButtonElement>('.end.icon')
 let activeRoot=isSharedMove?shareRoot:''
 let browseGen=0,browseCtrl:AbortController|null=null
 let browseLoading=false,browseLoadedOnce=false,browseErr=''
 let lastOkKey:string|null=null,lastOkLabel='',lastOkActiveRoot=activeRoot
 let curKey='',curFolderEntries:Entry[]=[],curNextCursor='',curHasMoreFolders=false,loadingMoreFolders=false,moreFoldersErr=''
 let curTargetReadOnly=false,curTargetLabel='',curTargetOwnerId='',curCrumbs:Entry[]=[]
 let selKey='',selLabel='',selReadOnly=false,selOwnerId='',selPath:string[]=[]
 let lastRenderedListKey=''
 interface DestTreeNode{
  entry:Entry
  ownerId:string
  expanded:boolean
  loaded:boolean
  loading:boolean
  loadingMore:boolean
  err:string
  moreErr:string
  children:Entry[]
  hasMore:boolean
  nextCursor:string
  gen:number
  ctrl:AbortController|null
 }
 type DestFocusReq='nav'|'pager'|'retry'|'confirm'|'newFolder'|'curCrumb'|{kind:'toggle'|'node'|'branchRetry'|'branchPager';id:string}
 const treeNodes=new Map<string,DestTreeNode>()
 const branchDomIds=new Map<string,string>()
 let branchDomSeq=0
 const domIdForBranch=(folderId:string)=>{
  let bid=branchDomIds.get(folderId)
  if(!bid){bid=`dest-branch-${++branchDomSeq}`;branchDomIds.set(folderId,bid)}
  return bid
 }
 const abortBranchCtrl=(node:DestTreeNode)=>{
  node.gen++
  node.ctrl?.abort()
  node.ctrl=null
  node.loading=false
  node.loadingMore=false
 }
 const abortAllBranches=(clearMap=false)=>{
  for(const n of treeNodes.values())abortBranchCtrl(n)
  if(clearMap)treeNodes.clear()
 }
 const abortDescendantBranches=(folderId:string,visited=new Set<string>())=>{
  if(visited.has(folderId))return
  visited.add(folderId)
  const parent=treeNodes.get(folderId)
  if(!parent)return
  for(const ch of parent.children){
   const cn=treeNodes.get(ch.id)
   if(cn){
    abortBranchCtrl(cn)
    abortDescendantBranches(ch.id,visited)
   }
  }
 }
 const currentRootPath=():string[]=>{
  if(curKey===SHARED_PICKER_ROOT)return [t(views.shared)]
  if(isSharedMove)return curCrumbs.length?curCrumbs.map(x=>x.name):[curTargetLabel]
  if(activeRoot==='')return curCrumbs.length?[t(views.files),...curCrumbs.map(x=>x.name)]:[t(views.files)]
  if(activeRoot===SHARED_PICKER_ROOT)return [t(views.shared),...curCrumbs.map(x=>x.name)]
  return curCrumbs.length?curCrumbs.map(x=>x.name):[curTargetLabel]
 }
 const syncSelectionToCurRoot=()=>{
  selKey=curKey
  selLabel=curTargetLabel
  selReadOnly=curTargetReadOnly
  selOwnerId=curTargetOwnerId
  selPath=currentRootPath()
 }
 let submitting=false,submitted=false,creatingFolder=false,doneAction=false,authExpired=false
 let openResult:(()=>void)|null=null,fallbackPostClose:(()=>void)|null=null,postCloseFn:(()=>void)|null=null
 let postCloseRetained:string[]=[],postCloseRemoved:string[]=[]
 d.addEventListener('cancel',ev=>{if(submitting||creatingFolder)ev.preventDefault()})
 const closeOnAbort=()=>{if(d.open)d.close()}
 if(ctx)ctx.signal.addEventListener('abort',closeOnAbort,{once:true})
 d.addEventListener('close',()=>{
  browseGen++;browseCtrl?.abort();browseCtrl=null
  abortAllBranches(true)
  if(ctx)ctx.signal.removeEventListener('abort',closeOnAbort)
  if(ctx?.signal.aborted||authExpired){
   if(!authExpired){
    if(openResult)fallbackPostClose?.()
    else postCloseFn?.()
   }
   openResult=null;fallbackPostClose=null;postCloseFn=null
   return
  }
  if(doneAction){
   if(openResult){
    const fn=openResult,fb=fallbackPostClose
    openResult=null;fallbackPostClose=null;postCloseFn=null
    if(!ctx?.isStaleView?.()&&!document.querySelector('dialog[open]'))fn()
    else fb?.()
    return
   }
   if(ctx?.onFocusAfterTrash)ctx.onFocusAfterTrash(postCloseRetained,postCloseRemoved)
   else ctx?.onFocusReturn?.()
   const pc=postCloseFn
   postCloseFn=null
   pc?.()
   return
  }
  if(opener?.isConnected&&!(opener as HTMLButtonElement).disabled){
   opener.focus({preventScroll:true})
   return
  }
  if(ctx?.onCancelFocus){
   ctx.onCancelFocus(isCopy?'copy':'move')
   return
  }
  ctx?.onFocusReturn?.()
 },{once:true})
 const allInFolder=(folderId:string,ownerId?:string)=>action==='move'&&items.every(y=>typeof y.parentId==='string'&&y.parentId===folderId&&(!ownerId||!y.ownerId||y.ownerId===ownerId))
 const makeLiteralBtn=(text:string,onClick:()=>void,cls='',aria?:string)=>{
  const b=btn('',onClick,cls)
  b.textContent=text
  if(aria)b.setAttribute('aria-label',aria)
  return b
 }
 const submitDest=async()=>{
  const selInSharedList=selKey===SHARED_PICKER_ROOT
  const readyDest=browseLoadedOnce&&!browseLoading&&!browseErr&&!selInSharedList
  const isSameParentMove=readyDest&&allInFolder(selKey,selOwnerId)
  if(selInSharedList||selReadOnly||isSameParentMove||!readyDest||submitting||submitted||creatingFolder||!d.open||ctx?.signal.aborted)return
  if(ctx?.guardUnreliable?.()){
   if(d.open)d.close()
   return
  }
  if(action==='move'&&moveOpInFlight){
   ctx?.startMove?.()
   return
  }
  if(isCopy&&ctx?.isCopyBusy?.()){
   ctx.startCopy?.()
   return
  }
  abortAllBranches(false)
  submitting=true
  submitted=true
  conflictSelect.disabled=true
  if(headerCloseBtn)headerCloseBtn.disabled=true
  for(const b of box.querySelectorAll<HTMLButtonElement>('button'))b.disabled=true
  statusEl.textContent=t(action==='move'
   ?'正在移动，请稍候…|Moving, please wait…|移動しています。しばらくお待ちください…'
   :'正在复制，请稍候…|Copying, please wait…|コピーしています。しばらくお待ちください…')
  statusEl.hidden=false
  const conflictMode=conflictSelect.value||'rename'
  const targetKey=selKey,targetLabel=selLabel,targetOwner=selOwnerId
  let outcome:MoveItemsOutcome|CopyItemsOutcome={}
  try{
   if(action==='move'){
    outcome=await moveItems(items,targetKey,targetLabel,conflictMode,ctx)
   }else{
    outcome=await copyItems(items,targetKey,targetLabel,conflictMode,targetOwner,ctx)
   }
  }finally{
   submitting=false
   statusEl.hidden=true
   if(d.open){
    if(headerCloseBtn)headerCloseBtn.disabled=false
    conflictSelect.disabled=false
    const cancelEl=box.querySelector<HTMLButtonElement>('[data-dest-cancel]')
    if(cancelEl)cancelEl.disabled=false
   }
  }
  if(outcome.busy){
   submitted=false
   if(d.open)renderDestBox()
   return
  }
  if(outcome.authExpired){
   authExpired=true
   if(d.open)d.close()
   return
  }
  postCloseRetained=outcome.retainedIds||[]
  postCloseRemoved=('removedIds' in outcome&&Array.isArray(outcome.removedIds))?outcome.removedIds:[]
  openResult=outcome.openResult||null
  fallbackPostClose=outcome.fallbackPostClose||null
  postCloseFn=outcome.postClose||null
  doneAction=true
  if(d.open){
   d.close()
  }else if(openResult){
   const fb=fallbackPostClose
   openResult=null;fallbackPostClose=null;postCloseFn=null
   fb?.()
  }else if(postCloseFn){
   const pc=postCloseFn
   postCloseFn=null
   pc()
  }
 }
 const loadBranch=async(entry:Entry,parentOwnerId:string,append=false,focusReq?:DestFocusReq):Promise<void>=>{
  if(submitting||creatingFolder||!d.open||ctx?.signal.aborted||selectedIds.has(entry.id))return
  let node=treeNodes.get(entry.id)
  if(!node){
   node={entry,ownerId:entry.ownerId||parentOwnerId,expanded:true,loaded:false,loading:false,loadingMore:false,err:'',moreErr:'',children:[],hasMore:false,nextCursor:'',gen:0,ctrl:null}
   treeNodes.set(entry.id,node)
  }
  if(append&&(!node.hasMore||!node.nextCursor||node.loadingMore))return
  const myBrowseGen=browseGen
  const myNodeGen=append?node.gen:++node.gen
  node.ctrl?.abort()
  const ctrl=new AbortController()
  node.ctrl=ctrl
  node.expanded=true
  if(!append){
   node.loading=true;node.err='';node.moreErr='';node.children=[];node.hasMore=false;node.nextCursor=''
  }else{
   node.loadingMore=true;node.moreErr=''
  }
  renderDestBox(focusReq)
  try{
   const params:Record<string,string>={sort:'name',order:'asc',limit:String(FOLDER_PAGE_SIZE)}
   if(append&&node.nextCursor)params.cursor=node.nextCursor
   const r=await files(entry.id,params,ctrl.signal)
   if(myBrowseGen!==browseGen||myNodeGen!==node.gen||ctrl.signal.aborted||!d.open)return
   node.ctrl=null
   if(!append&&r.current){
    node.ownerId=r.current.ownerId||node.ownerId
    node.entry={...node.entry,name:r.current.name||node.entry.name,permission:r.current.permission||node.entry.permission,ownerId:node.ownerId}
    if(selKey===entry.id){
     selReadOnly=r.current.permission==='read'
     if(r.current.ownerId)selOwnerId=r.current.ownerId
     if(r.current.name)selLabel=r.current.name
    }
   }
   const rows=r.items||[]
   const seen=new Set(node.children.map(y=>y.id))
   for(const it of rows){
    if(it.kind==='folder'&&!seen.has(it.id)){seen.add(it.id);node.children.push(it)}
   }
   const last=rows[rows.length-1]
   node.hasMore=Boolean(r.hasMore&&r.nextCursor&&last&&last.kind==='folder')
   node.nextCursor=node.hasMore?String(r.nextCursor):''
   node.loading=false;node.loadingMore=false;node.loaded=true;node.err='';node.moreErr=''
   renderDestBox(append?{kind:'branchPager',id:entry.id}:(focusReq==='newFolder'?'newFolder':undefined))
  }catch(e){
   if(myBrowseGen!==browseGen||myNodeGen!==node.gen||ctrl.signal.aborted||!d.open)return
   if(e instanceof DOMException&&e.name==='AbortError')return
   node.ctrl=null
   if(append){
    node.loadingMore=false
    node.moreErr=message(e)
    renderDestBox({kind:'branchPager',id:entry.id})
    return
   }
   node.loading=false
   node.err=message(e)
   renderDestBox(focusReq==='newFolder'?'newFolder':undefined)
  }
 }
 const toggleBranch=(entry:Entry,parentOwnerId:string)=>{
  if(submitting||creatingFolder||selectedIds.has(entry.id))return
  let node=treeNodes.get(entry.id)
  if(!node){
   node={entry,ownerId:entry.ownerId||parentOwnerId,expanded:false,loaded:false,loading:false,loadingMore:false,err:'',moreErr:'',children:[],hasMore:false,nextCursor:'',gen:0,ctrl:null}
   treeNodes.set(entry.id,node)
  }
  if(node.expanded){
   node.expanded=false
   abortBranchCtrl(node)
   node.err='';node.moreErr=''
   abortDescendantBranches(entry.id)
   renderDestBox({kind:'toggle',id:entry.id})
   return
  }
  node.expanded=true
  if(node.loaded&&!node.err){
   renderDestBox({kind:'toggle',id:entry.id})
   return
  }
  void loadBranch(entry,parentOwnerId,false,{kind:'toggle',id:entry.id})
 }
 const selectTreeNode=(entry:Entry,ownerId:string,path:string[])=>{
  if(submitting||creatingFolder||selectedIds.has(entry.id))return
  selKey=entry.id
  selLabel=entry.name
  selReadOnly=entry.permission==='read'
  selOwnerId=entry.ownerId||ownerId
  selPath=path.slice()
  renderDestBox({kind:'node',id:entry.id})
 }
 const openCreateInDest=()=>{
  const selInSharedList=selKey===SHARED_PICKER_ROOT
  const readyDest=browseLoadedOnce&&!browseLoading&&!browseErr&&!selInSharedList
  if(!readyDest||selReadOnly||submitting||submitted||creatingFolder||!d.open||ctx?.signal.aborted)return
  creatingFolder=true
  const snapUid=state.user?.id||''
  const targetParent=selKey
  const targetName=selLabel||t(views.files)
  const targetPathText=selPath.length?selPath.join(' › '):targetName
  const targetOwner=selOwnerId
  const targetWasCurRoot=targetParent===curKey
  const createBrowseGen=browseGen
  const createActiveRoot=activeRoot
  const l=lang()
  const locText=l==='en'
   ?`Location: ${targetPathText}`
   :l==='ja'
    ?`作成先：${targetPathText}`
    :`新建位置：${targetPathText}`
  const nameInput=input('name','text','')
  const nameField=attachEntryNameField(nameInput)
  let createSubmitting=false,createdOnce=false,createAuthExpired=false,needsPickerRefreshOnClose=false
  let createdEntry:Entry|null=null
  let createDlg:HTMLDialogElement
  let createHeaderCloseBtn:HTMLButtonElement|null=null
  let submitBtn:HTMLButtonElement|null=null
  const createCancelBtn=btn('取消|Cancel|キャンセル',()=>{
   if(!createSubmitting&&createDlg.open)createDlg.close()
  },'outline')
  const formEl=topErrorForm('创建|Create|作成',async v=>{
   if(createSubmitting||createdOnce||!createDlg.open||ctx?.signal.aborted)return
   nameField.clearLiveError()
   const nextName=String(v.name||'').trim()
   const nameErr=validateEntryName(nextName)
   if(nameErr){nameField.sync(false);nameInput.focus({preventScroll:true});throw Error(nameErr)}
   createSubmitting=true
   createCancelBtn.disabled=true
   if(createHeaderCloseBtn)createHeaderCloseBtn.disabled=true
   try{
    const created=await folder(targetParent,nextName)
    if(snapUid&&state.user?.id!==snapUid){
     createAuthExpired=true
     if(createDlg.open)createDlg.close()
     return
    }
    createdOnce=true
    createdEntry=created
    if(submitBtn)submitBtn.dataset.keepDisabled='1'
    if(ctx)ctx.onRefresh(undefined,false)
    else state.refresh()
    if(state.user?.id)notifSync.broadcastFilesChanged(state.user.id)
    if(createDlg.open)createDlg.close()
   }catch(err){
    if(err instanceof ApiError&&err.status===401){
     createAuthExpired=true
     if(createDlg.open)createDlg.close()
     return
    }
    if(snapUid&&state.user?.id!==snapUid){
     createAuthExpired=true
     if(createDlg.open)createDlg.close()
     return
    }
    if(err instanceof ApiError&&err.status===409&&typeof err.data?.suggestedName==='string'&&err.data.suggestedName){
     needsPickerRefreshOnClose=true
     if(ctx)ctx.onRefresh(undefined,false)
     else state.refresh()
     if(ctx?.signal.aborted||!createDlg.open)return
     const sug=err.data.suggestedName
     nameInput.value=sug
     nameField.sync(false)
     nameInput.focus({preventScroll:true});nameInput.select()
     const cl=lang()
     throw Error(cl==='en'
      ?`A folder with this name already exists. Suggested name "${sug}" has been filled in—submit again or edit.`
      :cl==='ja'
       ?`同名の項目が既に存在します。候補名「${sug}」を入力しました。そのまま作成するか編集してください。`
       :`同名项目已存在，已自动填入建议名称「${sug}」，可直接创建或修改。`)
    }
    if((err instanceof ApiError&&(err.status===409||err.status===403||err.status===404))||isUncertainCopyResponse(err)){
     needsPickerRefreshOnClose=true
     if(ctx)ctx.onRefresh(undefined,false)
     else state.refresh()
    }
    if(ctx?.signal.aborted||!createDlg.open)return
    nameInput.focus({preventScroll:true})
    throw err
   }finally{
    createSubmitting=false
    if(createDlg.open){
     createCancelBtn.disabled=false
     if(createHeaderCloseBtn)createHeaderCloseBtn.disabled=false
    }
   }
  },field(labels.name,nameInput,true),nameField.liveErrEl,nameField.meterEl,nameField.ruleEl)
  formEl.noValidate=true
  submitBtn=formEl.querySelector<HTMLButtonElement>('button.primary')
  if(submitBtn)submitBtn.replaceWith(h('div','row destFooter',createCancelBtn,submitBtn))
  createDlg=modal(newFolder,h('p','muted wrap',locText),formEl)
  createDlg.dataset.customFocus='1'
  createHeaderCloseBtn=createDlg.querySelector<HTMLButtonElement>('.end.icon')
  createDlg.addEventListener('cancel',ev=>{if(createSubmitting)ev.preventDefault()})
  const closeCreateOnAbort=()=>{if(createDlg.open)createDlg.close()}
  if(ctx)ctx.signal.addEventListener('abort',closeCreateOnAbort,{once:true})
  d.addEventListener('close',closeCreateOnAbort,{once:true})
  createDlg.addEventListener('close',()=>{
   creatingFolder=false
   if(ctx)ctx.signal.removeEventListener('abort',closeCreateOnAbort)
   d.removeEventListener('close',closeCreateOnAbort)
   if(createAuthExpired){
    authExpired=true
    if(d.open)d.close()
    return
   }
   if(ctx?.signal.aborted||!d.open)return
   if(createdEntry){
    if(browseGen!==createBrowseGen||selKey!==targetParent||activeRoot!==createActiveRoot)return
    const createdName=createdEntry.name||''
    const nextKey=createdEntry.id||targetParent
    const cl=lang()
    if(createdName){
     toast(action==='move'
      ?(cl==='en'?`Created folder "${createdName}". Confirm move here or choose another folder.`:cl==='ja'?`フォルダ「${createdName}」を作成しました。ここへ移動するか別の移動先を選べます。`:`已新建文件夹「${createdName}」，可确认移动至此目录或继续选择。`)
      :(cl==='en'?`Created folder "${createdName}". Confirm copy here or choose another folder.`:cl==='ja'?`フォルダ「${createdName}」を作成しました。ここへコピーするか別の保存先を選べます。`:`已新建文件夹「${createdName}」，可确认复制至此目录或继续选择。`))
    }
    void browse(nextKey,false,createdEntry.id?'confirm':'nav')
    return
   }
   if(needsPickerRefreshOnClose&&browseGen===createBrowseGen&&activeRoot===createActiveRoot){
    if(targetWasCurRoot&&curKey===targetParent){
     void browse(targetParent,false,'newFolder')
     return
    }
    const selNode=treeNodes.get(targetParent)
    if(selNode?.expanded){
     void loadBranch(selNode.entry,targetOwner,false,'newFolder')
     return
    }
    if(selNode)selNode.loaded=false
   }
   ;(box.querySelector<HTMLButtonElement>('[data-dest-new-folder]:not(:disabled)')||box.querySelector<HTMLButtonElement>('[data-dest-cancel]:not(:disabled)'))?.focus({preventScroll:true})
  },{once:true})
  nameInput.focus({preventScroll:true})
  nameInput.select()
 }
 const renderDestBox=(focusReq?:DestFocusReq)=>{
  const activeInBox=document.activeElement instanceof HTMLElement&&box.contains(document.activeElement)?document.activeElement:null
  const prevFocusKey=activeInBox?.dataset.destFocus||''
  const prevScrollTop=lastRenderedListKey===curKey&&!browseLoading?(box.querySelector<HTMLElement>('.destList')?.scrollTop||0):0
  const l=lang()
  const inSharedList=curKey===SHARED_PICKER_ROOT
  const readyBrowse=browseLoadedOnce&&!browseLoading&&!browseErr
  const selInSharedList=selKey===SHARED_PICKER_ROOT
  const readyDest=readyBrowse&&!selInSharedList
  const isSameParentMove=readyDest&&allInFolder(selKey,selOwnerId)
  const isCrossOwnerTarget=isCopy&&readyDest&&Boolean(selOwnerId)&&items.some(y=>Boolean(y.ownerId)&&y.ownerId!==selOwnerId)
  const makeRootTab=(lbl:string,target:string)=>{
   const on=activeRoot===target
   const b=btn(lbl,()=>{activeRoot=target;void browse(target,false,'nav')},on?'primary':'outline')
   b.setAttribute('aria-pressed',String(on))
   b.dataset.destFocus='tab:'+target
   if(submitting||creatingFolder)b.disabled=true
   return b
  }
  const rootTabs=isCopy?[h('div','row destTabs',
   makeRootTab(views.files,''),
   makeRootTab('与我共享（可写）|Shared with me (writable)|共有フォルダ（書込可）',SHARED_PICKER_ROOT),
   ...(canCopyToCurrentShare?[makeRootTab('当前共享目录|Current shared folder|現在の共有フォルダ',shareRoot)]:[])
  )]:[]
  let upTarget:string|null=null
  let upTargetName=''
  if(readyBrowse){
   if(inSharedList){
    upTarget=null
   }else if(activeRoot===''){
    if(curKey!==''){
     if(curCrumbs.length>1){
      upTarget=curCrumbs[curCrumbs.length-2].id
      upTargetName=curCrumbs[curCrumbs.length-2].name
     }else{
      upTarget=''
      upTargetName=t(views.files)
     }
    }
   }else if(activeRoot===SHARED_PICKER_ROOT){
    if(curCrumbs.length>1){
     upTarget=curCrumbs[curCrumbs.length-2].id
     upTargetName=curCrumbs[curCrumbs.length-2].name
    }else{
     upTarget=SHARED_PICKER_ROOT
     upTargetName=t('与我共享（可写）|Shared with me (writable)|共有フォルダ（書込可）')
    }
   }else if(curKey!==activeRoot){
    if(curCrumbs.length>1){
     upTarget=curCrumbs[curCrumbs.length-2].id
     upTargetName=curCrumbs[curCrumbs.length-2].name
    }else{
     upTarget=activeRoot
     upTargetName=curCrumbs[0]?.name||t('当前共享目录|Current shared folder|現在の共有フォルダ')
    }
   }
  }else if(browseErr&&lastOkKey!==null&&lastOkKey!==curKey&&lastOkActiveRoot===activeRoot){
   upTarget=lastOkKey
   upTargetName=lastOkLabel
  }
  let upBtn:HTMLButtonElement|null=null
  if(upTarget!==null){
   const goKey=upTarget
   const upAria=upTargetName
    ?(l==='en'?`Go up to ${upTargetName}`:l==='ja'?`「${upTargetName}」へ戻る`:`返回上一级「${upTargetName}」`)
    :t('返回上一级|Go up one level|上の階層へ戻る')
   upBtn=makeLiteralBtn('↑ '+t('上一级|Up|上へ'),()=>void browse(goKey,false,'nav'),'outline',upAria)
   upBtn.dataset.destFocus='up'
   if(submitting||creatingFolder)upBtn.disabled=true
  }
  const makeCurRootCrumb=(text:string,rawName:string):HTMLElement=>{
   if(selKey!==curKey&&!inSharedList){
    const aria=l==='en'?`Select current folder ${rawName}`:l==='ja'?`現在のフォルダ「${rawName}」を選択`:`选择当前目录「${rawName}」`
    const b=makeLiteralBtn(text,()=>{syncSelectionToCurRoot();renderDestBox('curCrumb')},'destCrumbPick',aria)
    b.dataset.destFocus='curCrumb'
    if(submitting||creatingFolder)b.disabled=true
    return b
   }
   const curEl=h('span','destCrumbCurrent',text)
   curEl.setAttribute('aria-current','location')
   return curEl
  }
  const crumbItems:Child[]=[]
  if(readyBrowse){
   if(inSharedList){
    const curEl=h('span','destCrumbCurrent',t('与我共享（可写）|Shared with me (writable)|共有フォルダ（書込可）'))
    curEl.setAttribute('aria-current','location')
    crumbItems.push(curEl)
   }else if(isSharedMove){
    curCrumbs.forEach((x,idx)=>{
     const prefix=idx?'› ':''
     if(idx===curCrumbs.length-1){
      crumbItems.push(makeCurRootCrumb(prefix+x.name,x.name))
     }else{
      const b=makeLiteralBtn(prefix+x.name,()=>void browse(x.id,false,'nav'))
      b.dataset.destFocus='crumb:'+x.id
      if(submitting||creatingFolder)b.disabled=true
      crumbItems.push(b)
     }
    })
   }else if(activeRoot===''){
    if(!curCrumbs.length){
     crumbItems.push(makeCurRootCrumb(t(views.files),t(views.files)))
    }else{
     const rootBtn=makeLiteralBtn(t(views.files),()=>void browse('',false,'nav'))
     rootBtn.dataset.destFocus='crumb:'
     if(submitting||creatingFolder)rootBtn.disabled=true
     crumbItems.push(rootBtn)
     curCrumbs.forEach((x,idx)=>{
      if(idx===curCrumbs.length-1){
       crumbItems.push(makeCurRootCrumb('› '+x.name,x.name))
      }else{
       const b=makeLiteralBtn('› '+x.name,()=>void browse(x.id,false,'nav'))
       b.dataset.destFocus='crumb:'+x.id
       if(submitting||creatingFolder)b.disabled=true
       crumbItems.push(b)
      }
     })
    }
   }else{
    if(activeRoot===SHARED_PICKER_ROOT){
     const shBtn=makeLiteralBtn(t(views.shared),()=>void browse(SHARED_PICKER_ROOT,false,'nav'))
     shBtn.dataset.destFocus='crumb:'+SHARED_PICKER_ROOT
     if(submitting||creatingFolder)shBtn.disabled=true
     crumbItems.push(shBtn)
    }
    curCrumbs.forEach((x,idx)=>{
     const prefix=(idx||activeRoot===SHARED_PICKER_ROOT)?'› ':''
     if(idx===curCrumbs.length-1){
      crumbItems.push(makeCurRootCrumb(prefix+x.name,x.name))
     }else{
      const b=makeLiteralBtn(prefix+x.name,()=>void browse(x.id,false,'nav'))
      b.dataset.destFocus='crumb:'+x.id
      if(submitting||creatingFolder)b.disabled=true
      crumbItems.push(b)
     }
    })
   }
  }else if(browseLoading){
   crumbItems.push(h('span','muted',t('正在打开目录…|Opening folder…|フォルダを開いています…')))
  }else if(browseErr){
   crumbItems.push(h('span','muted',t('目录加载失败|Could not load folder|フォルダを読み込めませんでした')))
  }
  const crumbsNav=h('nav','row destCrumbs',...crumbItems)
  crumbsNav.setAttribute('aria-label',t('目标路径|Destination path|保存先のパス'))
  let newFolderBtn:HTMLButtonElement|null=null
  if(readyDest&&!selReadOnly){
   const nfAria=selLabel
    ?(l==='en'?`New folder in ${selLabel}`:l==='ja'?`「${selLabel}」に新規フォルダを作成`:`在「${selLabel}」中新建文件夹`)
    :t(newFolder)
   newFolderBtn=makeLiteralBtn('＋ '+t(newFolder),openCreateInDest,'outline destNewFolderBtn',nfAria)
   newFolderBtn.dataset.destNewFolder='1'
   newFolderBtn.dataset.destFocus='newFolder'
   if(submitting||creatingFolder)newFolderBtn.disabled=true
  }
  const navBar=h('div','row destNavBar',...(upBtn?[upBtn]:[]),crumbsNav,...(newFolderBtn?[newFolderBtn]:[]))
  let selectedBar:HTMLElement|null=null
  if(readyDest&&selKey!==curKey){
   const pathLabel=selPath.length?selPath.join(' › '):selLabel
   const enterAria=l==='en'?`Open folder ${selLabel}`:l==='ja'?`フォルダ「${selLabel}」を開く`:`进入文件夹「${selLabel}」`
   const enterBtn=makeLiteralBtn(t('进入此目录|Open folder|開く'),()=>void browse(selKey,false,'nav'),'outline',enterAria)
   enterBtn.dataset.destFocus='enterSel'
   if(submitting||creatingFolder)enterBtn.disabled=true
   const selText=h('span','wrap destSelectedPath',t(action==='move'?'已选目标：|Selected destination: |選択中の移動先：':'已选目标：|Selected destination: |選択中のコピー先：')+pathLabel)
   selectedBar=h('div','row destSelectedBar',selText,enterBtn)
  }
  const listKids:Child[]=[]
  let retryBtn:HTMLButtonElement|null=null
  let pagerBtn:HTMLButtonElement|null=null
  const topFolderBtns:HTMLButtonElement[]=[]
  const renderFolderRows=(entries:Entry[],parentOwnerId:string,parentPath:string[],depth:number,ancestors:Set<string>):{rows:HTMLElement[];excludedSelf:number}=>{
   const outRows:HTMLElement[]=[]
   let excludedSelf=0
   for(const x of entries){
    if(x.kind!=='folder')continue
    if(selectedIds.has(x.id)){excludedSelf++;continue}
    if(ancestors.has(x.id))continue
    const nodeOwnerId=x.ownerId||parentOwnerId
    const nodePath=[...parentPath,x.name]
    const branch=treeNodes.get(x.id)
    const isExpanded=Boolean(branch?.expanded)
    const isSelected=selKey===x.id
    const isSourceHere=allInFolder(x.id,nodeOwnerId)
    const isReadOnlyNode=x.permission==='read'
    const branchDomId=domIdForBranch(x.id)
    const togAria=isExpanded
     ?(l==='en'?`Collapse subfolders of ${x.name}`:l==='ja'?`「${x.name}」のサブフォルダを閉じる`:`收起「${x.name}」的子文件夹`)
     :(l==='en'?`Expand subfolders of ${x.name}`:l==='ja'?`「${x.name}」のサブフォルダを展開`:`展开「${x.name}」的子文件夹`)
    const tog=makeLiteralBtn(isExpanded?'▾':'▸',()=>toggleBranch(x,parentOwnerId),'outline destTreeToggle',togAria)
    tog.setAttribute('aria-expanded',String(isExpanded))
    if(isExpanded)tog.setAttribute('aria-controls',branchDomId)
    tog.dataset.destFocus='toggle:'+x.id
    if(submitting||creatingFolder)tog.disabled=true
    const nameText='▰ '+x.name+(x.ownerName?' · '+x.ownerName:'')
    const fb=btn('',()=>selectTreeNode(x,nodeOwnerId,nodePath),'outline destFolderBtn'+(isSelected?' selected':''))
    fb.setAttribute('aria-pressed',String(isSelected))
    fb.dataset.destFocus='node:'+x.id
    fb.ondblclick=()=>{if(!submitting&&!creatingFolder)void browse(x.id,false,'nav')}
    fb.append(h('span','destFolderName',nameText))
    const ariaParts:string[]=[x.name]
    if(x.ownerName)ariaParts.push(x.ownerName)
    if(isSelected){
     fb.append(h('span','destFolderTag selectedTag','✓ '+t('已选|Selected|選択中')))
     ariaParts.push(t('已选为目标|selected as destination|選択中'))
    }else if(isSourceHere){
     fb.append(h('span','destFolderTag',t('原位置|Current|現在地')))
     ariaParts.push(t('原位置|current location|現在地'))
    }else if(isReadOnlyNode){
     fb.append(h('span','destFolderTag',t('只读|Read-only|閲覧のみ')))
     ariaParts.push(t('只读|read-only|閲覧のみ'))
    }
    fb.setAttribute('aria-label',ariaParts.join(' · '))
    if(submitting||creatingFolder)fb.disabled=true
    if(depth===0)topFolderBtns.push(fb)
    const rowEl=h('div','row destTreeRow',tog,fb)
    const itemEl=h('div','stack destTreeItem',rowEl)
    if(isExpanded&&branch){
     const kidsBox=h('div','stack destTreeKids'+(depth>=3?' deep':''))
     kidsBox.id=branchDomId
     kidsBox.setAttribute('role','group')
     kidsBox.setAttribute('aria-label',l==='en'?`Subfolders of ${x.name}`:l==='ja'?`「${x.name}」のサブフォルダ`:`「${x.name}」的子文件夹`)
     if(branch.loading){
      const ld=h('small','muted destTreeState',t('正在加载子文件夹…|Loading subfolders…|サブフォルダを読み込み中…'))
      ld.setAttribute('role','status')
      kidsBox.append(ld)
     }else if(branch.err){
      const er=h('small','error wrap',branch.err);er.role='alert'
      const rb=btn(retry,()=>void loadBranch(x,parentOwnerId,false,{kind:'branchRetry',id:x.id}),'outline')
      rb.dataset.destFocus='branchRetry:'+x.id
      if(submitting||creatingFolder)rb.disabled=true
      kidsBox.append(h('div','row destPager',er,rb))
     }else{
      const nextAnc=new Set(ancestors);nextAnc.add(x.id)
      const sub=renderFolderRows(branch.children,branch.ownerId||nodeOwnerId,nodePath,depth+1,nextAnc)
      if(!sub.rows.length&&!branch.hasMore){
       kidsBox.append(h('small','muted destTreeState',t(sub.excludedSelf>0
        ?'其余子文件夹均在当前选中项内，不可作为目标。|Remaining subfolders are in your selection and cannot be chosen.|残りのサブフォルダは選択項目に含まれるため選択できません。'
        :'没有子文件夹|No subfolders|サブフォルダはありません')))
      }else{
       kidsBox.append(...sub.rows)
       if(sub.excludedSelf>0){
        kidsBox.append(h('small','muted wrap destTreeState',l==='en'
         ?`Excluded ${sub.excludedSelf} selected folder(s).`
         :l==='ja'
          ?`選択中のフォルダ ${sub.excludedSelf} 件を除外しています。`
          :`已排除 ${sub.excludedSelf} 个当前选中的文件夹。`))
       }
      }
      if(branch.loadingMore){
       kidsBox.append(h('div','row destPager',h('small','muted',t('正在加载更多子文件夹…|Loading more subfolders…|さらにサブフォルダを読み込み中…'))))
      }else if(branch.moreErr){
       const me=h('small','error wrap',branch.moreErr);me.role='alert'
       const mp=btn(retry,()=>void loadBranch(x,parentOwnerId,true,{kind:'branchPager',id:x.id}),'outline')
       mp.dataset.destFocus='branchPager:'+x.id
       if(submitting||creatingFolder)mp.disabled=true
       kidsBox.append(h('div','row destPager',me,mp))
      }else if(branch.hasMore){
       const mp=btn('加载更多子文件夹|Load more subfolders|さらにサブフォルダを読み込む',()=>void loadBranch(x,parentOwnerId,true,{kind:'branchPager',id:x.id}),'outline')
       mp.dataset.destFocus='branchPager:'+x.id
       if(submitting||creatingFolder)mp.disabled=true
       kidsBox.append(h('div','row destPager',mp))
      }
     }
     itemEl.append(kidsBox)
    }
    outRows.push(itemEl)
   }
   return {rows:outRows,excludedSelf}
  }
  if(browseLoading){
   const loadingEl=h('div','loading',t('加载中…|Loading…|読み込み中…'))
   loadingEl.setAttribute('role','status')
   listKids.push(loadingEl)
  }else if(browseErr){
   const errEl=h('div','error wrap',browseErr);errEl.role='alert'
   retryBtn=btn(retry,()=>void browse(curKey,false,'retry'),'outline')
   retryBtn.dataset.destFocus='retry'
   if(submitting||creatingFolder)retryBtn.disabled=true
   const errOps:Child[]=[retryBtn]
   if(lastOkKey!==null&&lastOkKey!==curKey&&lastOkActiveRoot===activeRoot){
    const backKey=lastOkKey
    const backBtn=btn('返回上一级|Back to previous folder|前のフォルダへ戻る',()=>void browse(backKey,false,'nav'),'outline')
    backBtn.dataset.destFocus='back'
    if(submitting||creatingFolder)backBtn.disabled=true
    errOps.push(backBtn)
   }
   listKids.push(errEl,row(...errOps))
  }else{
   const topRes=renderFolderRows(curFolderEntries,curTargetOwnerId,currentRootPath(),0,new Set(curKey?[curKey]:[]))
   if(inSharedList&&!topRes.rows.length){
    listKids.push(hint('当前没有具有读写权限的共享文件夹。|No writable shared folders are available.|書き込み可能な共有フォルダはありません。'))
   }else if(!topRes.rows.length&&!curHasMoreFolders){
    listKids.push(hint(topRes.excludedSelf>0
     ?'此目录下其余子文件夹均在当前选中项内，不可移入或复制到自身或其子目录。|All subfolders here are part of your selection and cannot be chosen as the destination.|このフォルダ内のサブフォルダは選択項目に含まれるため保存先にできません。'
     :'此目录下没有子文件夹。|No subfolders in this folder.|このフォルダにサブフォルダはありません。'))
   }else{
    listKids.push(...topRes.rows)
    if(topRes.excludedSelf>0){
     listKids.push(h('small','muted wrap',l==='en'
      ?`Excluded ${topRes.excludedSelf} selected folder(s) (cannot choose a folder or its subfolder).`
      :l==='ja'
       ?`選択中のフォルダ ${topRes.excludedSelf} 件は除外しています（自身や配下は選択不可）。`
       :`已排除 ${topRes.excludedSelf} 个当前选中的文件夹（不可选自身及其子目录）。`))
    }
   }
   if(loadingMoreFolders){
    listKids.push(h('div','row destPager',h('small','muted',t('正在加载更多文件夹…|Loading more folders…|さらにフォルダを読み込み中…'))))
   }else if(moreFoldersErr){
    const errEl=h('small','error wrap',moreFoldersErr);errEl.role='alert'
    pagerBtn=btn(retry,()=>void browse(curKey,true,'pager'),'outline')
    pagerBtn.dataset.destFocus='pager'
    if(submitting||creatingFolder)pagerBtn.disabled=true
    listKids.push(h('div','row destPager',errEl,pagerBtn))
   }else if(curHasMoreFolders){
    pagerBtn=btn('加载更多文件夹|Load more folders|さらにフォルダを読み込む',()=>void browse(curKey,true,'pager'),'outline')
    pagerBtn.dataset.destFocus='pager'
    if(submitting||creatingFolder)pagerBtn.disabled=true
    listKids.push(h('div','row destPager',pagerBtn))
   }
  }
  const destListEl=h('div','stack destList',...listKids)
  const cancelBtn=btn('取消|Cancel|キャンセル',()=>{if(!submitting&&!creatingFolder&&d.open)d.close()},'outline')
  cancelBtn.dataset.destCancel='1'
  cancelBtn.dataset.destFocus='cancel'
  if(submitting||creatingFolder)cancelBtn.disabled=true
  let confirmLabel=t(label)
  if(readyBrowse){
   if(selInSharedList){
    confirmLabel=t('请选择共享文件夹|Choose a shared folder|共有フォルダを選択')
   }else if(isSameParentMove){
    confirmLabel=l==='en'?`Already in "${selLabel}"`:l==='ja'?`すでに「${selLabel}」にあります`:`已在这里（${selLabel}）`
   }else if(readyDest&&selLabel){
    confirmLabel=action==='move'
     ?(l==='en'?`Move to "${selLabel}"`:l==='ja'?`「${selLabel}」へ移動`:`移动到「${selLabel}」`)
     :(l==='en'?`Copy to "${selLabel}"`:l==='ja'?`「${selLabel}」へコピー`:`复制到「${selLabel}」`)
   }
  }
  const confirmBtn=makeLiteralBtn(confirmLabel,()=>{void submitDest()},'primary')
  confirmBtn.dataset.destFocus='confirm'
  const confirmDisabled=submitting||submitted||creatingFolder||!readyDest||selReadOnly||isSameParentMove
  if(confirmDisabled){
   confirmBtn.disabled=true
   confirmBtn.setAttribute('aria-disabled','true')
  }
  const footer=h('div','row destFooter',cancelBtn,confirmBtn)
  const kids:Node[]=[
   ...rootTabs,
   ...(isSharedMove?[hint('不能将所选项目移出当前共享文件夹。如有相应权限，可改用“复制到”。|You can’t move items outside this shared folder. If you have permission to copy them, use “Copy to” instead.|この共有フォルダの外には移動できません。コピーする権限がある場合は、代わりに「コピー先」を選択してください。')]:[]),
   ...(inSharedList&&selInSharedList&&readyBrowse?[hint('请选择一个具有读写权限的共享文件夹作为复制目标（可点击左侧箭头展开其子目录）。|Choose a writable shared folder as the copy destination (use the arrow to expand subfolders).|コピー先となる書き込み可能な共有フォルダを選択してください（矢印でサブフォルダを展開できます）。')]:[]),
   navBar,
   ...(selectedBar?[selectedBar]:[]),
   ...(isCrossOwnerTarget?[hint('跨所有者复制将由后台执行物理复制并预占目标所有者配额，完成前会在目标目录显示「复制中」。|Cross-owner copy runs in the background as a physical copy, reserving destination owner quota and showing "Copying" until finished.|異なる所有者へのコピーはバックグラウンドで物理複製され、保存先所有者の容量を予約して完了まで「コピー中」と表示されます。')]:[]),
   ...(readyDest&&selReadOnly?[hint(readOnlyDirText)]:[]),
   ...(isSameParentMove?[hint('所选项目已在此目录中，请选择其他目标目录。|Selected items are already in this folder; choose another destination.|選択項目はすでにこのフォルダ内にあります。別の移動先を選択してください。')]:[]),
   destListEl,
   footer
  ]
  box.replaceChildren(...kids)
  if(prevScrollTop>0&&lastRenderedListKey===curKey&&!browseLoading)destListEl.scrollTop=prevScrollTop
  if(!browseLoading)lastRenderedListKey=curKey
  const findFocusEl=(key:string):HTMLElement|null=>{
   for(const el of box.querySelectorAll<HTMLElement>('[data-dest-focus]')){
    if(el.dataset.destFocus===key&&!(el as HTMLButtonElement).disabled)return el
   }
   return null
  }
  if(focusReq){
   if(typeof focusReq==='object'){
    const targetKey=`${focusReq.kind}:${focusReq.id}`
    const el=findFocusEl(targetKey)
     ||(focusReq.kind==='branchPager'?findFocusEl('toggle:'+focusReq.id):null)
     ||(focusReq.kind==='branchRetry'?findFocusEl('toggle:'+focusReq.id):null)
     ||(!confirmBtn.disabled?confirmBtn:null)||upBtn||cancelBtn
    el?.focus({preventScroll:true})
   }else if(focusReq==='retry'){
    ;(retryBtn||upBtn||cancelBtn)?.focus({preventScroll:true})
   }else if(focusReq==='confirm'){
    ;((!confirmBtn.disabled?confirmBtn:null)||topFolderBtns[0]||newFolderBtn||upBtn||cancelBtn)?.focus({preventScroll:true})
   }else if(focusReq==='newFolder'){
    ;(newFolderBtn||topFolderBtns[0]||(!confirmBtn.disabled?confirmBtn:null)||upBtn||cancelBtn)?.focus({preventScroll:true})
   }else if(focusReq==='curCrumb'){
    ;((!confirmBtn.disabled?confirmBtn:null)||newFolderBtn||topFolderBtns[0]||upBtn||cancelBtn)?.focus({preventScroll:true})
   }else if(focusReq==='pager'){
    ;(pagerBtn||(!confirmBtn.disabled?confirmBtn:topFolderBtns[topFolderBtns.length-1])||upBtn||cancelBtn)?.focus({preventScroll:true})
   }else if(focusReq==='nav'){
    ;(topFolderBtns[0]||(!confirmBtn.disabled?confirmBtn:null)||upBtn||cancelBtn)?.focus({preventScroll:true})
   }
  }else if(prevFocusKey){
   const kept=findFocusEl(prevFocusKey)
    ||(prevFocusKey.startsWith('branchPager:')?findFocusEl('toggle:'+prevFocusKey.slice(12)):null)
    ||(prevFocusKey.startsWith('branchRetry:')?findFocusEl('toggle:'+prevFocusKey.slice(12)):null)
    ||(!confirmBtn.disabled?confirmBtn:null)||upBtn||cancelBtn
   kept?.focus({preventScroll:true})
  }
 }
 const browse=async(key:string,append=false,focusKind?:DestFocusReq):Promise<void>=>{
  if(submitting||creatingFolder)return
  if(append&&(!curHasMoreFolders||!curNextCursor||loadingMoreFolders))return
  const gen=append?browseGen:++browseGen
  browseCtrl?.abort()
  const ctrl=new AbortController()
  browseCtrl=ctrl
  if(!append){
   abortAllBranches(true)
   curKey=key;curFolderEntries=[];curNextCursor='';curHasMoreFolders=false;loadingMoreFolders=false;moreFoldersErr=''
   selKey=key;selLabel='';selReadOnly=false;selOwnerId='';selPath=[]
   browseLoading=true;browseErr=''
   renderDestBox()
  }else{
   loadingMoreFolders=true;moreFoldersErr=''
   renderDestBox()
  }
  try{
   if(key===SHARED_PICKER_ROOT){
    const r=await api<Listing>('/files'+query({view:'shared',sort:'name',order:'asc'}),'GET',undefined,ctrl.signal)
    if(gen!==browseGen||ctrl.signal.aborted||!d.open)return
    curTargetReadOnly=false
    curCrumbs=[]
    curTargetLabel=t(views.shared)
    curTargetOwnerId=''
    curFolderEntries=(r.items||[]).filter(it=>it.kind==='folder'&&it.permission==='write')
    curHasMoreFolders=false
    curNextCursor=''
    loadingMoreFolders=false
    browseLoading=false;browseLoadedOnce=true;browseErr=''
    lastOkKey=key;lastOkLabel=curTargetLabel;lastOkActiveRoot=activeRoot
    syncSelectionToCurRoot()
    renderDestBox(focusKind==='retry'?'nav':focusKind)
    return
   }
   const params:Record<string,string>={sort:'name',order:'asc',limit:String(FOLDER_PAGE_SIZE)}
   if(append&&curNextCursor)params.cursor=curNextCursor
   const r=await files(key,params,ctrl.signal)
   if(gen!==browseGen||ctrl.signal.aborted||!d.open)return
   if(!append){
    curTargetReadOnly=r.current?.permission==='read'
    curCrumbs=r.breadcrumbs||[]
    curTargetLabel=r.current?.name||(key===''?t(views.files):curCrumbs[curCrumbs.length-1]?.name||t(views.files))
    curTargetOwnerId=r.current?.ownerId||(key===''?String(state.user?.id||''):'')
   }
   const rows=r.items||[]
   const seen=new Set(curFolderEntries.map(y=>y.id))
   for(const it of rows){
    if(it.kind==='folder'&&!seen.has(it.id)){seen.add(it.id);curFolderEntries.push(it)}
   }
   const last=rows[rows.length-1]
   curHasMoreFolders=Boolean(r.hasMore&&r.nextCursor&&last&&last.kind==='folder')
   curNextCursor=curHasMoreFolders?String(r.nextCursor):''
   loadingMoreFolders=false
   browseLoading=false;browseLoadedOnce=true;browseErr=''
   lastOkKey=key;lastOkLabel=curTargetLabel;lastOkActiveRoot=activeRoot
   if(!append)syncSelectionToCurRoot()
   renderDestBox(focusKind==='retry'?'nav':focusKind)
  }catch(e){
   if(gen!==browseGen||ctrl.signal.aborted||!d.open)return
   if(e instanceof DOMException&&e.name==='AbortError')return
   if(append){
    loadingMoreFolders=false
    moreFoldersErr=message(e)
    renderDestBox(focusKind==='pager'?'pager':undefined)
    return
   }
   browseLoading=false
   browseErr=message(e)
   renderDestBox(focusKind?'retry':undefined)
  }
 }
 void browse(activeRoot,false)
}
function openActivity(x:Entry,opener?:HTMLElement|null,onCloseFallback?:()=>void,parentSignal?:AbortSignal){
 const listBox=div(),moreBox=row()
 const dlg=modal(activityLabel,h('strong','wrap',x.name),listBox,moreBox)
 let nextBefore='',loaded=0,reqSeq=0,reqCtrl:AbortController|null=null
 const onParentAbort=()=>{reqCtrl?.abort();reqCtrl=null;if(dlg.open)dlg.close()}
 if(parentSignal){
  if(parentSignal.aborted){onParentAbort();return}
  parentSignal.addEventListener('abort',onParentAbort,{once:true})
 }
 if(opener||onCloseFallback)dlg.dataset.customFocus='1'
 dlg.addEventListener('close',()=>{
  parentSignal?.removeEventListener('abort',onParentAbort)
  reqCtrl?.abort();reqCtrl=null
  if(!parentSignal?.aborted&&(opener||onCloseFallback)&&!document.querySelector('dialog[open]')){
   if(opener?.isConnected){opener.focus({preventScroll:true});return}
   onCloseFallback?.()
  }
 },{once:true})
 const fetchPage=async(append:boolean,fromUser=false)=>{
  reqCtrl?.abort()
  const seq=++reqSeq
  const ctrl=new AbortController()
  reqCtrl=ctrl
  if(!append){
   listBox.replaceChildren(h('div','loading',t('加载中…|Loading…|読み込み中…')))
   moreBox.replaceChildren()
  }
  try{
   const params:Record<string,string>={fileId:x.id,limit:'50'}
   if(append&&nextBefore)params.before=nextBefore
   const r=await api('/changes'+query(params),'GET',undefined,ctrl.signal)
   if(ctrl.signal.aborted||parentSignal?.aborted||!dlg.open||seq!==reqSeq)return
   const rows:Data[]=r.items||[]
   if(!append)listBox.replaceChildren()
   if(!rows.length&&!loaded){
    listBox.append(hint(empty))
   }else{
    loaded+=rows.length
    for(const item of rows)listBox.append(card(facts({action:item.action,actorName:item.actorName||item.actor||null,createdAt:item.createdAt})))
   }
   nextBefore=r.hasMore&&r.nextBefore?String(r.nextBefore):''
   const moreBtn=nextBefore?btn('加载更多|Load more|さらに読み込む',()=>void fetchPage(true,true),'outline'):null
   moreBox.replaceChildren(...(moreBtn?[moreBtn]:[]))
   if(fromUser){
    ;(moreBtn||dlg.querySelector<HTMLElement>('button:not(:disabled)'))?.focus({preventScroll:true})
   }
  }catch(e){
   if(ctrl.signal.aborted||parentSignal?.aborted||!dlg.open||seq!==reqSeq||(e instanceof DOMException&&e.name==='AbortError'))return
   const errEl=h('div','error',message(e));errEl.role='alert'
   if(!loaded){
    const retryBtn=btn(retry,()=>void fetchPage(false,true))
    listBox.replaceChildren(errEl,retryBtn)
    if(fromUser)retryBtn.focus({preventScroll:true})
   }else{
    const retryBtn=btn(retry,()=>void fetchPage(true,true),'outline')
    moreBox.replaceChildren(errEl,retryBtn)
    if(fromUser)retryBtn.focus({preventScroll:true})
   }
  }
 }
 void fetchPage(false,false)
}
interface TrashMoveOutcome{
 authExpired?:boolean
 busy?:boolean
 postClose?:()=>void
 openResult?:()=>void
 fallbackPostClose?:()=>void
 retainedIds?:string[]
 removedIds?:string[]
}
function trashMove(xs:Entry[],ctx?:BatchMutationContext):Promise<TrashMoveOutcome>{
 return (async():Promise<TrashMoveOutcome>=>{
  const snapXs=snapshotEntries(xs)
  if(!snapXs.length)return {}
  if(ctx?.startDelete){
   if(!ctx.startDelete())return {busy:true}
  }else{
   if(deleteOpInFlight)return {busy:true}
   deleteOpInFlight=true
  }
  const allSnapIds=snapXs.map(y=>y.id)
  const snapUid=state.user?.id||''
  const uncertainDeleteMsg=t('未收到服务器完整响应，无法确认哪些项目已移入回收站（未自动重试）；已触发刷新，请核实目录与回收站列表后再决定后续操作。|Did not receive a complete server response; it is uncertain which items were moved to trash (nothing will be re-sent automatically). A refresh has been triggered—verify the folder and Trash before taking further action.|サーバーから完全な応答を受信できなかったため、ゴミ箱へ移動できた項目を確認できません（自動再送は行いません）。一覧とゴミ箱を更新して確認してから次の操作をご判断ください。')
  const batchItems=snapXs.map(y=>({
   id:y.id,
   expectedParentId:y.parentId||'',
   expectedName:y.name,
   expectedUpdatedAt:y.updatedAt||'',
   expectedVersionId:y.versionId||''
  }))
  let res:{succeeded?:string[];failed?:Data[];revokedLinks?:number;results?:Data[]}
  try{
   res=await post<{succeeded?:string[];failed?:Data[];revokedLinks?:number;results?:Data[]}>('/files/batch',{action:'delete',items:batchItems,partial:true})
  }catch(e){
   if(e instanceof ApiError&&e.status===401)return {authExpired:true}
   if(snapUid&&state.user?.id!==snapUid)return {authExpired:true}
   if(isUncertainCopyResponse(e)){
    if(ctx)ctx.onRefresh(undefined,false)
    else state.refresh()
    notifySpaceAndFilesChanged()
    return {retainedIds:allSnapIds,postClose:()=>toast(uncertainDeleteMsg,true)}
   }
   if(e instanceof ApiError&&e.status===503&&e.code==='readonly'){
    if(ctx)ctx.onRefresh(undefined,false)
    else state.refresh()
    notifySpaceAndFilesChanged()
    return {retainedIds:allSnapIds,postClose:()=>toast(t('服务器存储当前为只读状态，暂时无法移入回收站，请联系管理员处理。|Server storage is currently read-only and cannot move items to trash. Contact an administrator.|サーバーのストレージは現在読み取り専用のためゴミ箱へ移動できません。管理者へご連絡ください。'),true)}
   }
   if(e instanceof ApiError&&(e.status===403||e.status===404||e.status===409||e.status>=500)){
    if(ctx)ctx.onRefresh(undefined,false)
    else state.refresh()
    notifySpaceAndFilesChanged()
   }
   const errMsg=message(e)
   return {retainedIds:allSnapIds,postClose:()=>toast(errMsg,true)}
  }finally{
   if(ctx?.endDelete)ctx.endDelete()
   else deleteOpInFlight=false
  }
  if(snapUid&&state.user?.id!==snapUid)return {authExpired:true}
  const parsed=parseBatchReceipt(res,snapXs)
  const {validProtocol,okIds,failed,failedIds,unaccounted,results:okResults}=parsed
  if(!validProtocol||(okIds.length===0&&failed.length===0&&snapXs.length>0)){
   if(ctx)ctx.onRefresh(undefined,false)
   else state.refresh()
   notifySpaceAndFilesChanged()
   return {retainedIds:allSnapIds,postClose:()=>toast(uncertainDeleteMsg,true)}
  }
  const names=entryNameMap(snapXs)
  const revokedLinks=Number(res.revokedLinks||0)
  const allClean=failed.length===0&&unaccounted.length===0
  const retainedIds=[...failedIds,...unaccounted.map(y=>y.id)]
  if(ctx)ctx.onRefresh(okIds,allClean)
  else state.refresh()
  notifySpaceAndFilesChanged()
  const l=lang()
  const stale=Boolean(ctx?.signal.aborted||ctx?.isStaleView?.())
  const focusRetained=()=>{
   if(ctx?.signal.aborted||ctx?.isStaleView?.())return
   if(ctx?.onFocusAfterTrash)ctx.onFocusAfterTrash(retainedIds,okIds)
   else ctx?.onFocusReturn?.()
  }
  if(!okIds.length){
   const failureModal=()=>showFileBatchFailures(remove,0,failed,names,focusRetained,{
    signal:ctx?.signal,
    unconfirmed:unaccounted,
    note:t('未能移入回收站或结果未知的项目仍保留在当前列表中（原选中的未删项仍保持选中），请核实后再操作。|Items that failed or remain unconfirmed stay in the current list (and stay selected) so you can review them.|ゴミ箱へ移動できなかった項目や結果未確認の項目は一覧に残ります（選択も維持されます）。確認してから再操作してください。')
   })
   if(unaccounted.length>0){
    const msg=l==='en'
     ?`Could not confirm moving ${unaccounted.length} item(s) to trash${failed.length?` (${failed.length} failed)`:''}; not retried automatically—verify the list.`
     :l==='ja'
      ?`${unaccounted.length} 件のゴミ箱移動結果を確認できませんでした${failed.length?`（${failed.length} 件失敗）`:''}（自動再送なし・一覧を確認してください）。`
      :`有 ${unaccounted.length} 项移入回收站结果未知${failed.length?`（另有 ${failed.length} 项失败）`:''}，未自动重试，请核实列表。`
    if(!stale)return {retainedIds,openResult:failureModal,fallbackPostClose:()=>toast(msg,true)}
    return {retainedIds,postClose:()=>toast(msg,true)}
   }
   if(failed.length>1){
    const failMsg=l==='en'?`${failed.length} item(s) failed to move to trash.`:l==='ja'?`${failed.length} 件をゴミ箱へ移動できませんでした。`:`${failed.length} 项未能移入回收站。`
    if(!stale)return {retainedIds,openResult:failureModal,fallbackPostClose:()=>toast(failMsg,true)}
    return {retainedIds,postClose:()=>toast(failMsg,true)}
   }
   const modified=failed.some(f=>f?.code==='modified')
   const reason=modified
    ?t('未能移入回收站：所选项目已被改名、移动或更新，列表已刷新。|Could not move to trash: selected item(s) were renamed, moved, or updated elsewhere. The list has been refreshed.|ゴミ箱へ移動できませんでした：選択項目は別端末で名前変更・移動・更新されています。一覧を更新しました。')
    :(failed[0]?fileBatchFailureReason(failed[0]):t('未能移入回收站|Could not move to trash|ゴミ箱へ移動できませんでした'))
   return {retainedIds,postClose:()=>toast(reason,true)}
  }
  const anyModified=failed.some(f=>f?.code==='modified')
  let text=failed.length
   ?(anyModified
    ?(l==='en'?`Moved ${okIds.length} item(s) to trash; ${failed.length} skipped because they were renamed, moved, or updated elsewhere (undo restores succeeded items only).`:l==='ja'?`${okIds.length} 件をゴミ箱へ移動しました。${failed.length} 件は名前変更・移動・更新済みのためスキップされました（元に戻すは成功分のみ復元）。`:`已将 ${okIds.length} 项移入回收站，${failed.length} 项因已在其他位置改名、移动或更新而跳过（撤销仅恢复本次成功项）。`)
    :(l==='en'?`Moved ${okIds.length} item(s) to trash, ${failed.length} failed (undo restores succeeded items only).`:l==='ja'?`${okIds.length} 件をゴミ箱へ移動、${failed.length} 件失敗（元に戻すは成功分のみ復元）。`:`已将 ${okIds.length} 项移入回收站，${failed.length} 项失败（撤销仅恢复本次成功项）。`))
   :(snapXs.length===1&&!unaccounted.length?(l==='en'?`Moved "${snapXs[0].name}" to trash.`:l==='ja'?`「${snapXs[0].name}」をゴミ箱へ移動しました。`:`已将「${snapXs[0].name}」移入回收站。`):(l==='en'?`Moved ${okIds.length} item(s) to trash.`:l==='ja'?`${okIds.length} 件をゴミ箱へ移動しました。`:`已将 ${okIds.length} 项移入回收站。`))
  if(unaccounted.length>0){
   text+=l==='en'
    ?` ${unaccounted.length} unconfirmed (not retried; undo restores confirmed items only).`
    :l==='ja'
     ?` ほかに ${unaccounted.length} 件は結果未確認です（自動再送なし・元に戻すは確認済み分のみ復元）。`
     :` 另有 ${unaccounted.length} 项结果未知（未自动重试，撤销仅恢复本次已确认项）。`
  }
  if(revokedLinks>0){
   text+=l==='en'?` ${revokedLinks} share link(s) revoked (undo will not restore links).`:l==='ja'?` 共有リンク ${revokedLinks} 件を失効しました（復元してもリンクは戻りません）。`:` 已撤销 ${revokedLinks} 个关联分享链接（撤销删除不会恢复链接）。`
  }
  const resultById=new Map<string,Data>()
  for(const r of okResults){
   if(typeof r.id==='string'&&r.id)resultById.set(r.id,r)
  }
  const sharedRoots=new Set(snapXs.map(y=>y.shareRootId||'').filter(Boolean))
  const trashTargetParent=sharedRoots.size===1&&snapXs.every(y=>Boolean(y.shareRootId))?[...sharedRoots][0]:''
  const trashRoute=trashTargetParent?'trash/'+id(trashTargetParent):'trash'
  const undoDeadline=Date.now()+UNDO_WINDOW_MS
  const canUndoUi=()=>!ctx||(!ctx.isStaleView?.()&&(ctx.isViewActive?ctx.isViewActive():!ctx.signal.aborted))
  let undoSubmitted=false
  let undoEntry!:RecentUndoEntry
  const restoreFocusIfLost=()=>{
   if(!canUndoUi()||document.querySelector('dialog[open]'))return
   const act=document.activeElement
   if(!act||act===document.body||!act.isConnected)ctx?.onFocusReturn?.()
  }
  const openTrashForIds=(ids:string[])=>{
   if(snapUid&&state.user?.id!==snapUid)return
   const firstId=ids.find(Boolean)||''
   if(firstId)writeFocusIntent(firstId,'trash',trashTargetParent,snapUid)
   go(trashRoute)
  }
  const openTrashForDeleted=()=>openTrashForIds(okIds)
  const runUndo=async(source:'toast'|'modal'|'key')=>{
   if(undoSubmitted)return
   if(snapUid&&state.user?.id!==snapUid)return
   if(Date.now()>undoDeadline){
    undoEntry.expiredNotified=true
    toast(undoExpiredTrashMsg(),false)
    if(source==='modal'||source==='key')restoreFocusIfLost()
    return
   }
   if(deleteOpInFlight){
    toast(t('正在执行移入回收站或撤销删除，请等待当前操作完成。|A trash or undo-delete operation is already in progress; wait for it to finish.|ゴミ箱への移動または取り消しを実行中です。完了までお待ちください。'),true)
    if(source==='modal'||source==='key')restoreFocusIfLost()
    return
   }
   undoSubmitted=true
   undoEntry.consumed=true
   deleteOpInFlight=true
   if(undoEntry.dismiss){
    const dFn=undoEntry.dismiss
    undoEntry.dismiss=undefined
    if(activeUndoToastDismiss===dFn)activeUndoToastDismiss=null
    if(source!=='toast')dFn()
   }
   const undoItems=okIds.map(idStr=>{
    const r=resultById.get(idStr)
    if(!r)return {id:idStr}
    return {
     id:idStr,
     expectedParentId:String(r.parentId||''),
     expectedName:String(r.name||''),
     expectedDeletedAt:String(r.deletedAt||''),
     expectedVersionId:String(r.versionId||'')
    }
   })
   const undoSnapEntries:Entry[]=okIds.map(idStr=>({id:idStr,name:names.get(idStr)||idStr,kind:'file',size:0,updatedAt:''}))
   const uncertainUndoMsg=t('未收到服务器完整响应，无法确认撤销删除是否已生效（未自动重试）；已触发刷新，请核实目录与回收站列表。|Did not receive a complete server response; it is uncertain whether Undo delete succeeded (not retried automatically). A refresh has been triggered—verify the folder and Trash.|サーバーから完全な応答を受信できなかったため、削除の取り消しが反映されたか確認できません（自動再送は行いません）。一覧とゴミ箱を更新して確認してください。')
   let undoRes:{succeeded?:string[];failed?:Data[]}
   try{
    undoRes=await post<{succeeded?:string[];failed?:Data[]}>('/files/batch',{action:'restore',partial:true,undo:true,items:undoItems})
   }catch(err){
    if(err instanceof ApiError&&err.status===401)return
    if(snapUid&&state.user?.id!==snapUid)return
    if(ctx)ctx.onRefresh(undefined,false)
    else state.refresh()
    notifySpaceAndFilesChanged()
    toast(isUncertainCopyResponse(err)?uncertainUndoMsg:message(err),true)
    if(source==='modal'||source==='key')restoreFocusIfLost()
    return
   }finally{
    deleteOpInFlight=false
   }
   if(snapUid&&state.user?.id!==snapUid)return
   const undoParsed=parseBatchReceipt(undoRes,undoSnapEntries)
   const {validProtocol:undoValid,okIds:restored,failed:undoFailed,unaccounted:undoUnconfirmed}=undoParsed
   if(!undoValid||(restored.length===0&&undoFailed.length===0&&undoSnapEntries.length>0)){
    if(ctx)ctx.onRefresh(undefined,false)
    else state.refresh()
    notifySpaceAndFilesChanged()
    toast(uncertainUndoMsg,true)
    if(source==='modal'||source==='key')restoreFocusIfLost()
    return
   }
   if(ctx)ctx.onRefresh(undefined,false,canUndoUi()&&restored.length?restored:undefined)
   else state.refresh()
   notifySpaceAndFilesChanged()
   const resultLabel='撤销删除结果|Undo delete results|削除取り消し結果'
   if(!undoFailed.length&&!undoUnconfirmed.length){
    const msg=revokedLinks>0
     ?(l==='en'?`Restored ${restored.length} item(s). Previously revoked share links remain inactive.`:l==='ja'?`${restored.length} 件を復元しました。失効した共有リンクは自動復活しません。`:`已撤销删除并恢复 ${restored.length} 项；原分享链接已失效不会自动恢复。`)
     :(l==='en'?`Restored ${restored.length} item(s).`:l==='ja'?`${restored.length} 件を復元しました。`:`已撤销删除，共恢复 ${restored.length} 项。`)
    toast(msg)
    if(source==='modal'||source==='key')restoreFocusIfLost()
   }else if(canUndoUi()&&!document.querySelector('dialog[open]')){
    const failedTrashIds=[...undoFailed.map(f=>String(f?.id||'')).filter(Boolean),...undoUnconfirmed.map(y=>y.id)]
    showFileBatchFailures(resultLabel,restored.length,undoFailed,names,()=>{
     if(!canUndoUi())return
     if(restored.length&&ctx?.onFocusRestored)ctx.onFocusRestored(restored)
     else ctx?.onFocusReturn?.()
    },{
     signal:ctx?.signal,
     unconfirmed:undoUnconfirmed,
     reasonFn:trashUndoFailureReason,
     note:t('未能撤销或结果未知的项目仍保留在回收站中，可前往回收站核实并还原（回收站还原遇同名项将自动重命名）。|Items that could not be undone or remain unconfirmed stay in Trash; open Trash to verify and restore them (Trash restore auto-renames same-name conflicts).|取り消せなかった項目や結果未確認の項目はゴミ箱に残ります。ゴミ箱で確認して復元できます（ゴミ箱からの復元時は同名項目を自動改名します）。'),
     extraAction:{
      label:'去回收站|Open Trash|ごみ箱を開く',
      onClick:()=>openTrashForIds(failedTrashIds.length?failedTrashIds:okIds)
     }
    })
   }else if(restored.length===0&&undoFailed.length===1&&!undoUnconfirmed.length){
    toast(trashUndoFailureReason(undoFailed[0]),true)
    if(source==='modal'||source==='key')restoreFocusIfLost()
   }else{
    ctx?.offerUndoDetails?.(resultLabel,()=>showFileBatchFailures(resultLabel,restored.length,undoFailed,names,undefined,{
     signal:ctx?.signal,unconfirmed:undoUnconfirmed,reasonFn:trashUndoFailureReason
    }))
    toast(l==='en'
     ?`Undo delete: ${restored.length} restored, ${undoFailed.length} failed${undoUnconfirmed.length?`, ${undoUnconfirmed.length} unconfirmed`:''}.`
     :l==='ja'
      ?`削除取り消し：復元 ${restored.length} 件、失敗 ${undoFailed.length} 件${undoUnconfirmed.length?`、未確認 ${undoUnconfirmed.length} 件`:''}。`
      :`撤销删除：恢复 ${restored.length} 项，失败 ${undoFailed.length} 项${undoUnconfirmed.length?`，结果未知 ${undoUnconfirmed.length} 项`:''}。`,true)
    if(source==='modal'||source==='key')restoreFocusIfLost()
   }
  }
  undoEntry=registerUndoEntry('trash',snapUid,undoDeadline,()=>runUndo('key'))
  const showUndoToast=()=>{
   if(undoSubmitted)return
   if(snapUid&&state.user?.id!==snapUid)return
   if(Date.now()>=undoDeadline)return
   if(undoEntry.id!==undoEntrySeq){
    if(!document.querySelector('.toastAction'))toast(text,!allClean)
    return
   }
   showManagedUndoToast(undoEntry,text,()=>runUndo('toast'),!allClean,()=>{if(canUndoUi())ctx?.onFocusReturn?.()},{
    expiredActionLabel:'去回收站|Open Trash|ごみ箱を開く',
    onExpiredAction:openTrashForDeleted,
    expiredMessage:undoExpiredTrashMsg()
   })
  }
  if(!allClean&&!stale){
   const partialNotes:string[]=[]
   if(revokedLinks>0){
    partialNotes.push(l==='en'?`${revokedLinks} share link(s) revoked (undo will not restore links).`:l==='ja'?`共有リンク ${revokedLinks} 件を失効しました（復元してもリンクは戻りません）。`:`已撤销 ${revokedLinks} 个关联分享链接（撤销删除不会恢复链接）。`)
   }
   partialNotes.push(t('未能移入回收站或结果未知的项目仍保留在当前列表中（原选中的未删项仍保持选中）；撤销仅恢复本次已确认移入回收站的项目（5 秒内有效，超时可前往回收站还原）。|Items that failed or remain unconfirmed stay in the current list (and stay selected); Undo only restores items confirmed moved to trash (within 5 seconds; restore from Trash after expiry).|ゴミ箱へ移動できなかった項目や結果未確認の項目は一覧に残ります（選択も維持されます）。取り消しは確認済みの移動分のみ復元します（5秒以内・期限後はゴミ箱から復元可能）。'))
   const partialFailureModal=()=>{
    dismissActiveUndoToast()
    showFileBatchFailures(remove,okIds.length,failed,names,()=>{
     if(ctx?.signal.aborted)return
     focusRetained()
     if(!undoSubmitted)showUndoToast()
    },{
     signal:ctx?.signal,
     unconfirmed:unaccounted,
     note:partialNotes.join(' '),
     extraAction:{
      label:'撤销本次已移入项|Undo moved items|移動済みを元に戻す',
      expiresAt:undoDeadline,
      expiredLabel:'去回收站|Open Trash|ごみ箱を開く',
      expiredMessage:undoExpiredTrashMsg(),
      onClick:()=>{void runUndo('modal')},
      onExpiredClick:openTrashForDeleted
     }
    })
   }
   return {retainedIds,removedIds:okIds,openResult:partialFailureModal,fallbackPostClose:showUndoToast}
  }
  return {retainedIds,removedIds:okIds,postClose:showUndoToast}
 })()
}
function versionCompareSummary(v:Data,cur?:Data):string{
 if(v.current||!cur)return ''
 if(v.hash&&cur.hash&&String(v.hash)===String(cur.hash)){
  return t('与当前版本内容一致（SHA-256 相同）|Identical to current version (same SHA-256)|現在のバージョンと同一内容（SHA-256 一致）')
 }
 if(typeof v.size==='number'&&typeof cur.size==='number'){
  const diff=v.size-cur.size
  const l=lang()
  if(diff===0)return t('与当前版本大小相同（内容不同）|Same size as current version (different content)|現在のバージョンと同サイズ（内容相違）')
  if(diff>0)return l==='en'?`${size(diff)} larger than current`:l==='ja'?`現在より +${size(diff)} 大きい`:`比当前大 +${size(diff)}`
  return l==='en'?`${size(-diff)} smaller than current`:l==='ja'?`現在より -${size(-diff)} 小さい`:`比当前小 -${size(-diff)}`
 }
 return ''
}
function versionRestorePrompt(name:string,vNum:number,created:string):string{
 const l=lang()
 const when=created?`（${created}）`:''
 const whenEn=created?` (${created})`:''
 if(l==='en')return `Restore "${name}" to version #${vNum}${whenEn}? This creates a new current version with that content without overwriting or deleting existing versions.`
 if(l==='ja')return `「${name}」をバージョン #${vNum}${when}へ復元しますか？この履歴内容で新しい現在バージョンが作成され、既存の履歴は削除されません。`
 return `确定将「${name}」还原到版本 #${vNum}${when} 吗？还原会以该历史内容生成一个全新的当前版本，原有历史版本不会被覆盖或删除。`
}
function versionDeletePrompt(name:string,vNum:number,created:string,bytes?:number):string{
 const l=lang()
 const when=created?`（${created}）`:''
 const whenEn=created?` (${created})`:''
 const sz=typeof bytes==='number'&&bytes>0?size(bytes):''
 if(l==='en')return `Permanently delete historical version #${vNum}${whenEn} of "${name}"${sz?` (${sz})`:''}? This cannot be undone and immediately frees its quota space.`
 if(l==='ja')return `「${name}」の履歴バージョン #${vNum}${when}${sz?`（${sz}）`:''}を完全に削除しますか？この操作は取り消せず、使用中の容量が解放されます。`
 return `确定永久删除「${name}」的历史版本 #${vNum}${when}${sz?`（${sz}）`:''} 吗？删除后无法恢复，并释放该版本占用的配额空间。`
}
function versionRestoredToast(vNum:number):string{
 const l=lang()
 if(l==='en')return `Restored version #${vNum} as the new current version`
 if(l==='ja')return `履歴バージョン #${vNum} を新しい現在バージョンとして復元しました`
 return `已将历史版本 #${vNum} 还原为新的当前版本`
}
function versionDeletedToast(vNum:number):string{
 const l=lang()
 if(l==='en')return `Permanently deleted version #${vNum} and freed quota`
 if(l==='ja')return `履歴バージョン #${vNum} を完全に削除し、容量を解放しました`
 return `已永久删除历史版本 #${vNum} 并释放配额`
}
let versionRestoreInFlight=false
function confirmVersionRestore(opts:{
 fileId:string
 fileName:string
 versionId:string
 vNum:number
 when:string
 verSize?:number
 verHash?:string
 opener?:HTMLElement|null
 signal?:AbortSignal
 onRefresh?:()=>void
 onSuccess?:()=>void
 onAfterDoneFocus?:()=>void
 onCancelFallbackFocus?:()=>void
}){
 if(opts.signal?.aborted)return
 if(versionRestoreInFlight){
  toast(t('正在还原历史版本，请等待当前操作完成。|A version restore is already in progress; wait for it to finish.|履歴バージョンの復元を実行中です。完了までお待ちください。'),true)
  return
 }
 const snapFileId=String(opts.fileId||'').trim()
 const snapVersionId=String(opts.versionId||'').trim()
 if(!snapFileId||!snapVersionId)return
 const snapFileName=opts.fileName
 const snapNum=opts.vNum
 const snapWhen=opts.when
 const targetUrl=filePath(snapFileId)+'/versions/'+id(snapVersionId)+'/restore'
 const metaParts=[
  snapFileName,
  `#${snapNum}`,
  snapWhen,
  typeof opts.verSize==='number'&&Number.isFinite(opts.verSize)?size(opts.verSize):'',
  opts.verHash?`SHA-256 ${opts.verHash.slice(0,12)}…`:''
 ].filter(Boolean)
 const statusEl=h('p','muted wrap')
 statusEl.setAttribute('role','status')
 statusEl.hidden=true
 const errEl=h('div','error wrap')
 errEl.role='alert'
 errEl.hidden=true
 let submitting=false,submittedOnce=false,doneAction=false,authExpired=false
 let dlg:HTMLDialogElement
 let headerCloseBtn:HTMLButtonElement|null=null
 const cancelBtn=btn('取消|Cancel|キャンセル',()=>{
  if(submitting)return
  if(dlg.open)dlg.close()
 },'outline')
 const notifyLocalVersionChanged=()=>{
  window.dispatchEvent(new CustomEvent('fileschanged',{detail:{uid:state.user?.id,reason:'version',remote:true,opaque:true}}))
 }
 const verifyCloseBtn=btn('刷新列表核实|Refresh list to verify|一覧を更新して確認',()=>{
  if(submitting)return
  notifyLocalVersionChanged()
  opts.onRefresh?.()
  notifySpaceAndFilesChanged('version')
  if(dlg.open)dlg.close()
 },'primary')
 verifyCloseBtn.hidden=true
 const showDialogAlert=(msgText:string)=>{
  confirmBtn.disabled=true
  confirmBtn.hidden=true
  confirmBtn.remove()
  verifyCloseBtn.hidden=false
  cancelBtn.textContent=t(closeText)
  errEl.textContent=msgText
  errEl.hidden=false
  queueMicrotask(()=>{if(dlg.open&&!submitting)verifyCloseBtn.focus({preventScroll:true})})
 }
 const uncertainMsg=t('未收到服务器完整响应，无法确认该历史版本是否已完成还原（不会自动重试，避免生成重复版本）。已触发刷新，请核实版本列表后再决定是否重新操作。|Did not receive a complete server response; it is uncertain whether the historical version was restored (not retried automatically to avoid creating duplicate versions). A refresh has been triggered—verify the version list before trying again.|サーバーから完全な応答を受信できなかったため、履歴バージョンの復元が完了したか確認できません（重複バージョン防止のため自動再送は行いません）。一覧を更新して確認してから再操作をご判断ください。')
 const confirmBtn=btn(restore,async()=>{
  if(submitting||submittedOnce||versionRestoreInFlight||!dlg.open||opts.signal?.aborted)return
  submitting=true
  submittedOnce=true
  versionRestoreInFlight=true
  confirmBtn.disabled=true
  cancelBtn.disabled=true
  if(headerCloseBtn)headerCloseBtn.disabled=true
  errEl.hidden=true;errEl.textContent=''
  statusEl.textContent=t('正在还原历史版本，请稍候…|Restoring historical version, please wait…|履歴バージョンを復元しています。しばらくお待ちください…')
  statusEl.hidden=false
  try{
   await post(targetUrl)
   notifySpaceAndFilesChanged('version')
   notifyLocalVersionChanged()
   doneAction=true
   if(dlg.open)dlg.close()
   if(!opts.signal?.aborted){
    opts.onSuccess?.()
    opts.onAfterDoneFocus?.()
   }else{
    toast(versionRestoredToast(snapNum))
   }
  }catch(err){
   if(err instanceof ApiError&&err.status===401){
    authExpired=true
    if(dlg.open)dlg.close()
    return
   }
   if(isUncertainCopyResponse(err)){
    notifyLocalVersionChanged()
    opts.onRefresh?.()
    notifySpaceAndFilesChanged()
    if(opts.signal?.aborted||!dlg.open){
     toast(uncertainMsg,true)
     return
    }
    showDialogAlert(uncertainMsg)
    return
   }
   if(err instanceof ApiError&&err.status===503&&err.code==='readonly'){
    notifyLocalVersionChanged()
    opts.onRefresh?.()
    notifySpaceAndFilesChanged()
    const roMsg=t('服务器存储当前为只读状态，暂时无法还原历史版本，请联系管理员处理。|Server storage is currently read-only and cannot restore versions. Contact an administrator.|サーバーのストレージは現在読み取り専用のため履歴バージョンを復元できません。管理者へご連絡ください。')
    if(opts.signal?.aborted||!dlg.open){toast(roMsg,true);return}
    showDialogAlert(roMsg)
    return
   }
   if(err instanceof ApiError&&(err.status===403||err.status===404||err.status===409||err.status===507||err.status>=500)){
    notifyLocalVersionChanged()
    opts.onRefresh?.()
    notifySpaceAndFilesChanged()
   }
   const errText=message(err)+t('（未自动重试，请刷新版本列表核实后再决定是否重新操作。）| (Not retried automatically; refresh the version list to verify before retrying.)|（自動再試行は行いません。バージョン一覧を更新して確認してから再操作をご判断ください。）')
   if(opts.signal?.aborted||!dlg.open){
    toast(errText,true)
    return
   }
   showDialogAlert(errText)
  }finally{
   submitting=false
   versionRestoreInFlight=false
   statusEl.hidden=true
   if(dlg.open){
    cancelBtn.disabled=false
    if(headerCloseBtn)headerCloseBtn.disabled=false
    if(submittedOnce)confirmBtn.disabled=true
   }
  }
 },'primary')
 dlg=modal(restore,h('p','wrap',versionRestorePrompt(snapFileName,snapNum,snapWhen)),h('p','muted wrap',metaParts.join(' · ')),statusEl,errEl,row(cancelBtn,verifyCloseBtn,confirmBtn))
 dlg.dataset.customFocus='1'
 headerCloseBtn=dlg.querySelector<HTMLButtonElement>('.end.icon')
 dlg.addEventListener('cancel',ev=>{if(submitting)ev.preventDefault()})
 const onAbort=()=>{if(dlg.open)dlg.close()}
 opts.signal?.addEventListener('abort',onAbort,{once:true})
 dlg.addEventListener('close',()=>{
  opts.signal?.removeEventListener('abort',onAbort)
  if(opts.signal?.aborted||authExpired||doneAction)return
  if(opts.opener?.isConnected&&!(opts.opener as HTMLButtonElement).disabled){
   opts.opener.focus({preventScroll:true})
   return
  }
  opts.onCancelFallbackFocus?.()
 },{once:true})
 confirmBtn.focus({preventScroll:true})
}
function versions(rawEntry:Entry,opener?:HTMLElement|null,onChanged?:()=>void,onCloseFallback?:()=>void,parentSignal?:AbortSignal){
 const x={...rawEntry}
 const box=div(),d=modal(labels.versions,h('strong','wrap',x.name),box),path=filePath(x.id)+'/versions'
 const canWriteVer=x.permission!=='read'
 let reqSeq=0,reqCtrl:AbortController|null=null,loadFailed=false,offlineDuringLoad=false,hasRendered=false,verRefreshTimer=0
 const clearVerRefreshTimer=()=>{if(verRefreshTimer){clearTimeout(verRefreshTimer);verRefreshTimer=0}}
 const modalCtrl=new AbortController()
 const restoreFocusAfterClose=()=>{
  if(parentSignal?.aborted)return
  if(opener?.isConnected){opener.focus({preventScroll:true});return}
  onCloseFallback?.()
 }
 const onParentAbort=()=>{clearVerRefreshTimer();modalCtrl.abort();reqCtrl?.abort();reqCtrl=null;if(d.open)d.close()}
 if(parentSignal){
  if(parentSignal.aborted){onParentAbort();return}
  parentSignal.addEventListener('abort',onParentAbort,{once:true})
 }
 if(opener||onCloseFallback)d.dataset.customFocus='1'
 d.addEventListener('close',()=>{
  parentSignal?.removeEventListener('abort',onParentAbort)
  clearVerRefreshTimer()
  modalCtrl.abort()
  reqCtrl?.abort();reqCtrl=null
  if(!parentSignal?.aborted&&(opener||onCloseFallback)&&!document.querySelector('dialog[open]'))restoreFocusAfterClose()
 },{once:true})
 const renderVersions=async(fromRetry=false,silent=false)=>{
  reqCtrl?.abort()
  const seq=++reqSeq
  const ctrl=new AbortController()
  reqCtrl=ctrl
  loadFailed=false
  offlineDuringLoad=false
  if(!silent||!hasRendered)box.replaceChildren(h('div','loading',t('加载中…|Loading…|読み込み中…')))
  try{
   const res=await api<{items?:Data[]}>(path,'GET',undefined,ctrl.signal)
   if(ctrl.signal.aborted||parentSignal?.aborted||!d.open||seq!==reqSeq)return
   const data=Array.isArray(res?.items)?res.items:[]
   const prevScrollTop=d.scrollTop
   const openDlgs=document.querySelectorAll<HTMLDialogElement>('dialog[open]')
   const isTopDialog=openDlgs[openDlgs.length-1]===d
   const activeEl=document.activeElement instanceof HTMLElement?document.activeElement:null
   const inBox=Boolean(isTopDialog&&activeEl&&box.contains(activeEl))
   const prevVerKey=inBox?(activeEl?.dataset.verKey||''):''
   const prevVerAct=inBox?(activeEl?.dataset.verAct||''):''
   hasRendered=true
   if(!data.length){
    box.replaceChildren(hint(empty))
    if((fromRetry||inBox)&&isTopDialog)d.querySelector<HTMLElement>('.end.icon')?.focus({preventScroll:true})
    return
   }
   const curVer=data.find(item=>item.current)
   const guide=hint(canWriteVer
    ?'还原历史版本会生成一个新的当前版本，原有历史不会被覆盖；全部保留版本均计入配额。|Restoring a historical version creates a new current version without overwriting older versions; all retained versions count toward quota.|履歴を復元すると新しい現在バージョンが作成され、過去の履歴は上書きされません。保持中の全バージョンが容量に計上されます。'
    :'您对当前文件仅有只读权限，可预览、下载历史版本或复制 SHA-256，无法还原或删除版本。|You have read-only access to this file: you can preview, download, or copy SHA-256 for historical versions, but cannot restore or delete them.|このファイルは閲覧のみ権限のため、履歴のプレビュー・ダウンロード・SHA-256 コピーのみ可能です（復元・削除不可）。')
   box.replaceChildren(guide,...data.map((v,idx)=>{
    const key=String(v.id||v.versionId||'').trim(),pathV=key?path+'/'+id(key):''
    const vNum=data.length-idx
    const when=v.createdAt?date(String(v.createdAt)):''
    const vLabel=`#${vNum}${when?' · '+when:''}`
    const cmp=versionCompareSummary(v,curVer)
    const act=(label:string,promptText:string,fn:Action,doneMsg:string,cls='',aria?:string)=>{
     const b=btn(label,()=>ask(label,promptText,async()=>{
      await fn()
      notifySpaceAndFilesChanged('version')
      if(d.open)d.close()
      if(parentSignal?.aborted)return
      if(onChanged){onChanged();toast(doneMsg)}
      else await refresh()
     },restoreFocusAfterClose),cls)
     if(aria)b.setAttribute('aria-label',aria)
     return b
    }
    const verFacts:Data={size:v.size,authorName:v.authorName||v.author||null,createdAt:v.createdAt,hash:v.hash||null}
    const verUnavail=v.unavailable===true
    const verMissingKey=!key
    const verSize=typeof v.size==='number'&&Number.isFinite(v.size)?v.size:x.size
    const prevBtn:HTMLButtonElement=btn('预览|Preview|プレビュー',()=>{
     if(!key)return
     openPreview({...x,size:verSize,previewVersion:key,previewVersionIsHistorical:!v.current,previewVersionLabel:vLabel},[],undefined,undefined,{
      signal:modalCtrl.signal,
      opener:prevBtn,
      isStillValid:()=>d.open&&!parentSignal?.aborted
     })
    },'outline')
    prevBtn.dataset.verKey=key
    prevBtn.dataset.verAct='preview'
    prevBtn.setAttribute('aria-label',`${t('预览|Preview|プレビュー')} ${vLabel}`)
    const dlBtn=btn(downloadText,()=>{if(key)download(content(x,'download')+query({versionId:key}),x.name)},'outline')
    dlBtn.dataset.verKey=key
    dlBtn.dataset.verAct='download'
    dlBtn.setAttribute('aria-label',`${t(downloadText)} ${vLabel}`)
    if(verUnavail||verMissingKey){
     prevBtn.disabled=true;prevBtn.setAttribute('aria-disabled','true');if(verUnavail)prevBtn.title=t(unavailToast)
     dlBtn.disabled=true;dlBtn.setAttribute('aria-disabled','true');if(verUnavail)dlBtn.title=t(unavailToast)
    }
    const acts:HTMLButtonElement[]=[prevBtn,dlBtn]
    if(v.hash){
     const cpBtn:HTMLButtonElement=btn('复制 SHA-256|Copy SHA-256|SHA-256 をコピー',()=>copyStrict(String(v.hash),'已复制 SHA-256|SHA-256 copied|SHA-256 をコピーしました',false,()=>{if(d.open&&cpBtn.isConnected)cpBtn.focus({preventScroll:true})}),'outline')
     cpBtn.dataset.verKey=key
     cpBtn.dataset.verAct='copy'
     cpBtn.setAttribute('aria-label',`${t('复制 SHA-256|Copy SHA-256|SHA-256 をコピー')} ${vLabel}`)
     acts.push(cpBtn)
    }
    if(canWriteVer&&!v.current&&pathV){
     const rstBtn:HTMLButtonElement=btn(restore,()=>confirmVersionRestore({
      fileId:x.id,
      fileName:x.name,
      versionId:key,
      vNum,
      when,
      verSize:typeof v.size==='number'&&Number.isFinite(v.size)?v.size:undefined,
      verHash:v.hash?String(v.hash):undefined,
      opener:rstBtn,
      signal:modalCtrl.signal,
      onRefresh:()=>{
       onChanged?.()
       if(d.open&&!parentSignal?.aborted)void renderVersions(false,hasRendered)
      },
      onSuccess:()=>{
       if(d.open)d.close()
       if(parentSignal?.aborted)return
       if(onChanged){onChanged();toast(versionRestoredToast(vNum))}
       else void refresh()
      },
      onAfterDoneFocus:restoreFocusAfterClose,
      onCancelFallbackFocus:()=>{
       if(!d.open||parentSignal?.aborted)return
       ;(box.querySelector<HTMLElement>('button:not(:disabled)')||d.querySelector<HTMLElement>('button:not(:disabled)'))?.focus({preventScroll:true})
      }
     }),'outline')
     rstBtn.dataset.verKey=key
     rstBtn.dataset.verAct='restore'
     rstBtn.setAttribute('aria-label',`${t(restore)} ${vLabel}`)
     const delBtn=act(remove,versionDeletePrompt(x.name,vNum,when,typeof v.size==='number'?v.size:undefined),()=>del(pathV),versionDeletedToast(vNum),'danger',`${t(remove)} ${vLabel}`)
     delBtn.dataset.verKey=key
     delBtn.dataset.verAct='delete'
     acts.push(rstBtn,delBtn)
    }
    const head=row(
     h('strong','',`#${vNum}`),
     v.current?h('span','stateTag poolTag','✓ '+t('当前版本|Current version|現在のバージョン')):null,
     verUnavail?h('span','stateTag bad poolTag','! '+t(unavailLabel)):null,
     cmp?h('small','muted wrap',cmp):null
    )
    return card(head,facts(verFacts),row(...acts))
   }))
   d.scrollTop=prevScrollTop
   if(isTopDialog){
    if(fromRetry){
     ;(box.querySelector<HTMLElement>('button:not(:disabled)')||d.querySelector<HTMLElement>('button:not(:disabled)'))?.focus({preventScroll:true})
    }else if(inBox){
     const buttons=Array.from(box.querySelectorAll<HTMLButtonElement>('button:not(:disabled)'))
     const exact=prevVerKey&&prevVerAct?buttons.find(b=>b.dataset.verKey===prevVerKey&&b.dataset.verAct===prevVerAct):undefined
     const sameVer=prevVerKey?buttons.find(b=>b.dataset.verKey===prevVerKey):undefined
     ;(exact||sameVer||buttons[0]||d.querySelector<HTMLElement>('button:not(:disabled)'))?.focus({preventScroll:true})
    }
   }
  }catch(e){
   if(ctrl.signal.aborted||parentSignal?.aborted||!d.open||seq!==reqSeq||(e instanceof DOMException&&e.name==='AbortError'))return
   loadFailed=true
   const gone=e instanceof ApiError&&(e.status===403||e.status===404)
   if(silent&&hasRendered&&!gone)return
   const errEl=h('div','error',message(e));errEl.role='alert'
   const retryBtn=btn(retry,()=>void renderVersions(true))
   box.replaceChildren(errEl,retryBtn)
   const openDlgs=document.querySelectorAll<HTMLDialogElement>('dialog[open]')
   if((fromRetry||gone)&&openDlgs[openDlgs.length-1]===d)retryBtn.focus({preventScroll:true})
  }finally{
   if(reqCtrl===ctrl)reqCtrl=null
  }
 }
 window.addEventListener('fileschanged',ev=>{
  if(!d.open||parentSignal?.aborted)return
  const det=(ev as CustomEvent<{uid?:string;reason?:string;resync?:boolean}>).detail
  if(det?.uid&&det.uid!==state.user?.id)return
  clearVerRefreshTimer()
  if(det?.reason==='version'||det?.reason==='revoke'||det?.resync===true){
   void renderVersions(false,hasRendered)
   return
  }
  verRefreshTimer=window.setTimeout(()=>{
   verRefreshTimer=0
   if(d.open&&!parentSignal?.aborted)void renderVersions(false,hasRendered)
  },250)
 },{signal:modalCtrl.signal})
 window.addEventListener('offline',()=>{if(d.open)offlineDuringLoad=true},{signal:modalCtrl.signal})
 window.addEventListener('online',()=>{
  if(!d.open||parentSignal?.aborted||(typeof navigator!=='undefined'&&navigator.onLine===false))return
  if(loadFailed||offlineDuringLoad)void renderVersions(false,hasRendered)
 },{signal:modalCtrl.signal})
 void renderVersions(false)
}
export function drive(page:string,arg:string,signal:AbortSignal,scope=''){
 const parent=page==='files'||page==='trash'?arg:scope,trash=page==='trash',home=page==='files',search=page==='search'
 const mountHash=location.hash
 const initialPreviewId=!trash?new URLSearchParams(location.search).get('preview'):null
 const isViewStale=()=>signal.aborted||location.hash!==mountHash
 let activeParent=parent
 const area=h('section','explorer'),pane=h('aside','inspector stack'),wrap=h('div','workspace',area,pane)
 pane.setAttribute('aria-label',t(detail))
 let inspect=matchMedia('(min-width:1280px)').matches
 let inspectOpener:HTMLElement|null=null
 pane.hidden=!inspect
 const inspectBtn=btn('ⓘ',()=>{if(inspect)closeInspector();else openInspector(inspectBtn)},'icon',detail)
 inspectBtn.setAttribute('aria-expanded',String(inspect))
 const filters:Record<string,string>={}
 if(search)filters.q=arg;else if(!home)filters.view=page
 const selected=new Set<Entry>()
 let items:Entry[]=[],visible:Entry[]=[],focus:Entry|undefined,pinnedFocus:Entry|null=null,anchor=0
 let focusLookupCtrl:AbortController|null=null
 const abortFocusLookup=()=>{focusLookupCtrl?.abort();focusLookupCtrl=null}
 signal.addEventListener('abort',abortFocusLookup,{once:true})
 let currentFolder:Listing['current'],currentCrumbs:Entry[]=[]
 type DetailBundle={detail?:Entry;versions?:Data[];versionsErr?:boolean;versionsErrMsg?:string;activities?:Data[];activitiesMore?:boolean;activitiesErr?:boolean;fetchedAt?:number}
 const detailCache=new Map<string,DetailBundle>()
 let detailGen=0,detailCtrl:AbortController|null=null,detailLoadingKey='',offlineDuringDetail=false,detailMismatchRetryKey=''
 let pendingPaneRetry:{section:'versions'|'activities';key:string}|null=null
 const abortDetailFetch=()=>{detailGen++;detailCtrl?.abort();detailCtrl=null;detailLoadingKey='';offlineDuringDetail=false}
 const invalidateDetailFor=(entryId:string)=>{
  const prefix=entryId+':'
  for(const k of Array.from(detailCache.keys())){
   if(k.startsWith(prefix))detailCache.delete(k)
  }
  if(detailLoadingKey.startsWith(prefix))abortDetailFetch()
  if(pendingPaneRetry&&pendingPaneRetry.key.startsWith(prefix))pendingPaneRetry=null
 }
 const focusInspectorAnchor=(sec:'versions'|'activities',entryId:string,verKey?:string)=>{
  if(isViewStale()||document.querySelector('dialog[open]'))return
  if(inspect&&!pane.hidden&&focus?.id===entryId){
   const verBtnEl=sec==='versions'&&verKey
    ?Array.from(pane.querySelectorAll<HTMLElement>('[data-ver-preview]')).find(b=>b.dataset.verPreview===verKey&&!(b as HTMLButtonElement).disabled)
    :null
   const targetBtn=verBtnEl||pane.querySelector<HTMLElement>(`[data-pane-focus="${sec}"]`)||pane.querySelector<HTMLElement>('.end.icon')
   if(targetBtn?.isConnected){targetBtn.focus({preventScroll:true});return}
  }
  if(visible.some(y=>y.id===entryId)){focusEntry(entryId,'name',true);return}
  const curFocus=focus
  if(curFocus&&visible.some(y=>y.id===curFocus.id)){focusEntry(curFocus.id,'name',true);return}
  if(filter.isConnected)filter.focus({preventScroll:true})
 }
 const onVersionsUpdated=(entryId:string)=>{
  invalidateDetailFor(entryId)
  scheduleSilentRefresh({reason:'version',opaque:true,immediate:true})
  if(inspect&&!pane.hidden&&focus?.id===entryId)renderPane()
 }
 const detailKey=(x:Entry)=>`${x.id}:${x.versionId||''}:${x.size??''}:${x.updatedAt||''}:${x.parentId||''}:${x.name}:${x.permission||''}:${x.shareRootId||''}:${x.shareId||''}:${x.shareCount||0}:${x.shareNote||''}:${x.deletedAt||''}:${x.deletedByName||''}:${x.deletedByOther?1:x.deletedBySelf?2:0}:${x.unavailable?1:0}`
 const isUnavailFile=(y:Entry)=>!trash&&y.kind==='file'&&y.unavailable===true
 const clearDetails=()=>{abortDetailFetch();pendingPaneRetry=null;detailMismatchRetryKey='';detailCache.clear()}
 const isReadOnlyDir=()=>home&&currentFolder?.permission==='read'
 const folderWriteBlocked=()=>home&&!!parent&&(!currentFolder||currentFolder.id!==parent||!currentFolder.ownerId||!['owner','write'].includes(currentFolder.permission))
 const folderWriteHint=()=>currentFolder?.id===parent&&isReadOnlyDir()?readOnlyDirText:'暂时无法确认此文件夹的写入权限。请在文件列表加载成功后重试。|Write access to this folder could not be confirmed. Try again once the file list has loaded.|このフォルダへの書き込み権限を確認できません。ファイル一覧の読み込みが完了してから、もう一度お試しください。'
 const folderUid=state.user?.id
 const sameFolderView=()=>!isViewStale()&&activeParent===parent&&!!folderUid&&state.user?.id===folderUid
 let readOnlyNotice=0
 const folderUploadGuard=()=>{
  const owner=state.user,notice=readOnlyNotice
  const current=()=>sameFolderView()&&state.user===owner
  return {signal,blocked:()=>!current()||folderWriteBlocked(),onBlocked:()=>{
   // A permission change may already have been announced while the module loaded.
   if(current()&&(!isReadOnlyDir()||notice===readOnlyNotice))toast(t(folderWriteHint()),true)
  }}
 }
 const isSharedEntry=(y:Entry)=>Boolean((y.permission&&y.permission!=='owner')||y.shareRootId)
 const isSharedRoot=(y:Entry)=>Boolean(isSharedEntry(y)&&((y.shareRootId&&y.id===y.shareRootId)||(page==='shared'&&Boolean(y.shareId))))
 const canModify=(y:Entry)=>y.permission!=='read'&&!(y.shareRootId&&y.id===y.shareRootId)
 const readonlyBanner=h('div','readonlyBar');readonlyBanner.hidden=true
 const sharedTrashLabel='回收站（我删除的）|Trash (deleted by me)|ゴミ箱（自分が削除）'
 const backToFolderLabel='返回文件夹|Back to folder|フォルダに戻る'
 const leaveShareLabel='退出共享|Leave share|共有から退出'
 const shareRootNameFor=(cf:NonNullable<Listing['current']>)=>{
  const rootId=cf.shareRootId||cf.id
  return currentCrumbs.find(c=>c.id===rootId)?.name||currentCrumbs[0]?.name||cf.name
 }
 const leaveShareConfirm=(folderName:string,subfolderName?:string)=>{
  const l=lang()
  if(subfolderName){
   return l==='en'
    ?`Leave shared folder "${folderName}" (currently inside subfolder "${subfolderName}")? This removes that share (if another valid share path still covers this folder, access updates to the remaining share); the original folder and its files remain unaffected and the owner will be notified.`
    :l==='ja'
     ?`共有フォルダ「${folderName}」（現在サブフォルダ「${subfolderName}」を閲覧中）から退出しますか？この共有が解除されます（別の有効な共有経路が残る場合は残りの権限で継続アクセスします）。元のフォルダやファイルには影響せず、所有者に通知されます。`
     :`确定退出共享文件夹「${folderName}」（当前位于子目录「${subfolderName}」）？退出后将取消该共享关系（若仍有其他有效共享路径，将自动同步为剩余路径与权限），不影响原文件夹及其中内容，所有者将收到通知。`
  }
  return l==='en'
   ?`Leave shared folder "${folderName}"? This removes that share (if another valid share path still covers it, access follows the remaining share); the original folder and its files remain unaffected and the owner will be notified.`
   :l==='ja'
    ?`共有フォルダ「${folderName}」から退出しますか？この共有が解除されます（別の有効な共有経路が残る場合は残りの共有に従います）。元のフォルダやファイルには影響せず、所有者に通知されます。`
    :`确定退出共享文件夹「${folderName}」？退出后将取消该共享关系（若仍有其他有效共享路径，将自动同步为剩余路径与权限），不影响原文件夹及其中内容，所有者将收到通知。`
 }
 let leavingCurrentShare=false
 let trashOpInFlight:''|'purge'|'restore'=''
 let trashRetentionDays:number|null=null
 const trashRemainingLabel=(x:Entry):string=>{
  if(trashRetentionDays===null||!x.deletedAt)return ''
  const deletedMs=Date.parse(String(x.deletedAt))
  if(!Number.isFinite(deletedMs))return ''
  const diffMs=deletedMs+trashRetentionDays*86_400_000-Date.now()
  if(diffMs<=0)return t('即将自动清理|Expiring soon|まもなく自動削除')
  if(diffMs<86_400_000)return t('不足 1 天|Less than 1 day|残り 1 日未満')
  const days=Math.ceil(diffMs/86_400_000)
  const l=lang()
  return l==='en'?`${days} day(s) left`:l==='ja'?`残り ${days} 日`:`剩余 ${days} 天`
 }
 const leaveShare=async(folderId:string,shareId?:string,reqSignal?:AbortSignal)=>{
  let sid=shareId||''
  if(!sid){
   const member=(await list('/shares',reqSignal)).find(v=>v.fileId===folderId&&v.userId===state.user?.id)
   if(!member)throw Error(t('没有找到共享关系|Share not found|共有が見つかりません'))
   sid=String(member.id)
  }
  await api('/shares/'+id(sid),'DELETE',undefined,reqSignal)
  notifySpaceAndFilesChanged()
 }
 let searchIncomplete=false
 const unavailBanner=h('div','envNotice searchWarn')
 unavailBanner.setAttribute('role','status')
 unavailBanner.hidden=true
 const copyBanner=h('div','envNotice stack')
 copyBanner.setAttribute('role','status')
 copyBanner.hidden=true
 const activeCopyJobIds=new Set<string>()
 let lastCopyJobsSig=''
 const cancellingCopyJobs=new Set<string>()
 const incompleteBanner=h('div','envNotice searchWarn')
 incompleteBanner.setAttribute('role','status')
 incompleteBanner.hidden=true
 const staleNoticeBar=h('div','envNotice searchWarn staleNotice')
 staleNoticeBar.setAttribute('role','status')
 staleNoticeBar.hidden=true
 const undoDetails=div()
 undoDetails.hidden=true
 undoDetails.setAttribute('aria-live','polite')
 const locateNoticeBar=h('div','envNotice')
 locateNoticeBar.setAttribute('role','status')
 locateNoticeBar.hidden=true
 const currentUploadTargetLabel=():string=>{
  if(!home||!parent)return t(views.files)
  const rel=currentCrumbs.map(c=>c.name).filter(Boolean)
  const rootTxt=t(currentFolder?.shareRootId?views.shared:views.files)
  if(rel.length)return rootTxt+' / '+rel.join(' / ')
  if(currentFolder?.name)return rootTxt+' / '+currentFolder.name
  return ''
 }
 const folderDropTargetLabel=(target:Entry):string=>{
  const isShared=Boolean(target.shareRootId||currentFolder?.shareRootId)
  const rootTxt=t(isShared?views.shared:views.files)
  const rel=currentCrumbs.map(c=>c.name).filter(Boolean)
  const parts=target.name?[...rel,target.name]:rel
  return parts.length?rootTxt+' / '+parts.join(' / '):rootTxt
 }
 const emitFolderState=()=>window.dispatchEvent(new CustomEvent('drivefolderstate',{detail:{writable:!folderWriteBlocked(),parentId:home?parent:'',targetLabel:home?currentUploadTargetLabel():'',sharedTarget:Boolean(home&&currentFolder?.shareRootId)}}))
 signal.addEventListener('abort',()=>window.dispatchEvent(new CustomEvent('drivefolderstate',{detail:{writable:true,parentId:'',targetLabel:'',sharedTarget:false}})))
 const table=h('div','table'),pagerBar=h('div','row listPager'),tools=row(),status=h('div','status'),filter=input('filter','search'),crumb=row(),toolbar=row()
 pagerBar.hidden=true
 const topSpacer=h('div','vSpacer'),bottomSpacer=h('div','vSpacer')
 topSpacer.setAttribute('aria-hidden','true');topSpacer.setAttribute('role','presentation')
 bottomSpacer.setAttribute('aria-hidden','true');bottomSpacer.setAttribute('role','presentation')
 let filterText=''
 let mountedOnce=false,initialLoading=false,listGen=0,fetchSeq=0,handledUrlPreview=false
 type RefreshAckEntry={targetCursor:string;resync:boolean;fn:(ok:boolean,appliedCursor?:string)=>void}
 type PendingRefresh={reason:string;resync:boolean;targetCursor:string;hasOpaque:boolean;acks:RefreshAckEntry[]}
 let refreshInFlight=false,refreshCtrl:AbortController|null=null,fetchCtrl:AbortController|null=null
 let pendingRefresh:PendingRefresh|null=null
 let refreshTimer=0,refreshRetryTimer=0,refreshErrCount=0,unsatisfiedCursorRetries=0,needsOnlineRefresh=false,needsOnlineRefreshReason='',inFlightRefreshReason='',needsFilterResume=false,needsLoadMoreResume=false,offlineDuringFetch=false,offlineDuringRefresh=false,offlineDuringLoadMore=false,offlineDuringFilter=false
 let skewUnreliable=false,skewStale=false
 const unreliableListMsg='当前目录存在跨页并发变动，暂未取得一致快照，为避免误操作已暂停修改；请等待同步完成或重新加载目录。|This folder changed across pages during refresh and has no consistent snapshot yet; edits are paused to avoid unintended changes. Wait for sync or reload the folder.|ページをまたぐ同時変更により一貫した一覧を取得できていません。誤操作防止のため変更操作を一時停止しています。同期完了を待つかフォルダを再読み込みしてください。'
 const guardUnreliableList=()=>{
  if(!skewUnreliable)return false
  toast(t(unreliableListMsg),true)
  announce(t(unreliableListMsg))
  if(!skewStale&&!refreshInFlight&&!initialLoading){
   scheduleSilentRefresh({reason:'change',opaque:true,immediate:true})
  }
  return true
 }
 let pageCursor='',pageHasMore=false,loadingMore=false,loadMoreErr=''
 let lastAppliedListingCursor='',lastAppliedListingCursorReady=false
 const recordAppliedListingCursor=(raw:unknown)=>{
  const s=typeof raw==='string'?raw.trim():''
  if(s==='0'){lastAppliedListingCursorReady=true;return}
  if(isCursorId(s)){
   lastAppliedListingCursorReady=true
   if(cursorGreater(s,lastAppliedListingCursor))lastAppliedListingCursor=s
  }
 }
 let loadMoreCtrl:AbortController|null=null
 let pendingPagerFocus=false,deferPagerFocus=false,pendingBlankFilterRetryFocus=false
 let filterExtra:Entry[]=[],filterCursor='',filterHasMore=false,filterLoading=false,filterErr='',filterChecked=false
 let filterCtrl:AbortController|null=null,filterTimer=0,filterSeq=0
 let measuredListRowH=0,measuredGridRowH=0
 let vStart=-1,vEnd=-1,vCols=1,vGrid=false
 let scrollIntoViewFn:((idx:number)=>void)|null=null
 let renderRowsFn:((force:boolean)=>void)|null=null
 let fetchFilesFn:((fromRetry?:boolean,fromUnavailRefresh?:boolean)=>Promise<void>)|null=null
 let fetchFilterTailFn:((append:boolean)=>Promise<void>)|null=null
 let applyFilterFn:(()=>void)|null=null
 const isFilterTailActive=()=>home&&Boolean(filterText)&&pageHasMore&&Boolean(pageCursor)
 const isFilterTailPending=()=>isFilterTailActive()&&(filterLoading||filterTimer!==0||(!filterChecked&&!filterErr))
 const hasMoreInCurrentView=()=>isFilterTailActive()?(filterHasMore||!filterChecked||Boolean(filterErr)):(home&&pageHasMore)
 const filterByteLen=(s:string)=>new TextEncoder().encode(s).length
 const abortLoadMore=(clearErr=false)=>{
  loadMoreCtrl?.abort();loadMoreCtrl=null
  loadingMore=false;offlineDuringLoadMore=false;needsLoadMoreResume=false
  if(clearErr)loadMoreErr=''
 }
 const resetFilterTail=()=>{
  filterSeq++
  if(filterTimer){clearTimeout(filterTimer);filterTimer=0}
  filterCtrl?.abort();filterCtrl=null
  filterExtra=[];filterCursor='';filterHasMore=false;filterLoading=false;filterErr='';filterChecked=false;needsFilterResume=false;offlineDuringFilter=false
 }
 const hideStaleNotice=()=>{
  if(staleNoticeBar.hidden)return
  const prevTop=table.isConnected?table.offsetTop:0
  staleNoticeBar.hidden=true
  staleNoticeBar.replaceChildren()
  if(table.isConnected&&area.scrollTop>0){
   const delta=table.offsetTop-prevTop
   if(delta)area.scrollTop=Math.max(0,area.scrollTop+delta)
  }
 }
 const live=h('span','srOnly');live.setAttribute('aria-live','polite');live.setAttribute('aria-atomic','true')
 const isMobile=()=>matchMedia('(max-width:639px)').matches
 let pressTimer=0,pressX=0,pressY=0,pressActive=false,pressEl:HTMLElement|null=null
 let pressPointerId:number|null=null,longPressPointerId:number|null=null,longPressId=''
 let suppressClickId='',suppressClickUntil=0,multiOriginId='',touchMode=false,selectMode=false
 let suppressOpenAfterExitUntil=0,suppressOpenAfterExitAnyTap=false
 let selGen=0,filterViewGen=0,pageAppendGen=0
 // Appending invalidates focus lookups, but preserves the selected source IDs.
 const notePageAppend=()=>{filterViewGen++;pageAppendGen++}
 let pendingRestoredFocusIds:string[]=[]
 const isSelecting=()=>selectMode||selected.size>0
 const clearSuppressedClick=()=>{suppressClickId='';suppressClickUntil=0}
 const clearSuppressedExitOpen=()=>{suppressOpenAfterExitUntil=0;suppressOpenAfterExitAnyTap=false}
 const cancelPress=()=>{
  if(pressTimer){clearTimeout(pressTimer);pressTimer=0}
  pressActive=false;pressPointerId=null
  if(pressEl){pressEl.classList.remove('pressing');pressEl=null}
 }
 const resetTouchGestures=()=>{
  cancelPress()
  longPressPointerId=null;longPressId=''
  clearSuppressedClick()
  clearSuppressedExitOpen()
 }
 const entryRow=(entryId:string)=>{
  for(const node of table.children){
   if(node instanceof HTMLElement&&node.dataset.entryId===entryId)return node
  }
  return null
 }
 const focusEntry=(entryId:string,kind:'name'|'check'|'more'='name',preventScroll=false)=>{
  let rowEl=entryId?entryRow(entryId):null
  if(!rowEl&&entryId){
   const idx=visible.findIndex(y=>y.id===entryId)
   if(idx>=0){
    scrollIntoViewFn?.(idx)
    renderRowsFn?.(true)
    rowEl=entryRow(entryId)
   }
  }
  const effectiveKind=kind==='check'&&isMobile()&&!isSelecting()?'name':kind
  const selector=effectiveKind==='check'?'input[name="selected"]':effectiveKind==='more'?'[data-row-action]':'.filename'
  const targetEl=rowEl?.querySelector<HTMLElement>(selector)||table.querySelector<HTMLElement>('.filename')||filter
  targetEl?.focus(preventScroll?{preventScroll:true}:undefined)
  if(!preventScroll&&rowEl?.contains(document.activeElement)&&area.offsetHeight>wrap.clientHeight){
   rowEl.scrollIntoView({block:'nearest',inline:'nearest'})
  }
 }
 const announce=(text:string)=>{live.textContent='';queueMicrotask(()=>{live.textContent=text})}
 const announceItemSelection=(x:Entry,picked:boolean)=>{
  const l=lang()
  announce(l==='en'
   ?`${picked?'Selected':'Deselected'} ${x.name}, ${selected.size} selected`
   :l==='ja'
    ?`${x.name} ${picked?'を選択しました':'の選択を解除しました'}（計 ${selected.size} 件選択中）`
    :`${picked?'已选中':'已取消选择'} ${x.name}，共 ${selected.size} 项已选`)
 }
 const enterSelectBtn=btn('多选|Select|選択',()=>{
  if(!visible.length)return
  selGen++
  selectMode=true
  announce(t('已进入多选模式，点选项目进行选择，点取消或按 Esc 退出|Entered selection mode. Tap items to select; tap Cancel or press Escape to exit.|複数選択モードに入りました。項目をタップして選択、キャンセルまたは Esc で終了します。'))
  draw()
  tools.querySelector<HTMLElement>('.exitSelect')?.focus({preventScroll:true})
 },'outline enterSelect','多选：进入批量选择模式|Select: enter multi-select mode|選択：複数選択モードに入る')
 const exitMultiSelect=(restoreId?:string)=>{
  const hadExplicit=selectMode&&!selected.size&&!restoreId
  const targetId=restoreId||focus?.id||multiOriginId||[...selected][0]?.id||''
  const targetEntry=!hadExplicit&&targetId?visible.find(y=>y.id===targetId):undefined
  selGen++
  selectMode=false;selected.clear();multiOriginId=''
  if(targetEntry){focus=targetEntry;anchor=visible.indexOf(targetEntry)}
  suppressOpenAfterExitUntil=Date.now()+400
  suppressOpenAfterExitAnyTap=isMobile()||touchMode
  announce(t('已退出多选|Exited selection|選択を終了しました'))
  draw()
  if(hadExplicit&&enterSelectBtn.isConnected&&!enterSelectBtn.hidden&&!enterSelectBtn.disabled){enterSelectBtn.focus({preventScroll:true});return}
  if(targetEntry){
   focusEntry(targetEntry.id,'name',true)
   entryRow(targetEntry.id)?.scrollIntoView({block:'nearest'})
   return
  }
  if(enterSelectBtn.isConnected&&!enterSelectBtn.hidden&&!enterSelectBtn.disabled){enterSelectBtn.focus({preventScroll:true});return}
  if(filter.isConnected)filter.focus({preventScroll:true})
 }
 const toggleSelection=(x:Entry,i:number,focusKind:'name'|'check'='name')=>{
  pendingRestoredFocusIds=[]
  abortFocusLookup()
  clearLocateNotice()
  selGen++
  const picked=!selected.has(x)
  if(picked){if(!selected.size)multiOriginId=x.id;selected.add(x)}
  else selected.delete(x)
  focus=x;anchor=i
  if(!selected.size&&!selectMode){exitMultiSelect(x.id);return}
  announceItemSelection(x,picked)
  draw()
  focusEntry(x.id,focusKind,true)
 }
 const wrapCheck=(cb:HTMLInputElement)=>{
  cb.className='checkInput'
  const box=h('span','checkBox');box.setAttribute('aria-hidden','true')
  const label=h('label','rowCheck',cb,box)
  label.addEventListener('pointerdown',e=>e.stopPropagation())
  label.addEventListener('click',e=>e.stopPropagation())
  return label
 }
 const sort=select('sort',{...(search?{rank:'相关度|Relevance|関連度'}:{}),...(page==='favorites'?{favoritedAt:labels.favoritedAt}:{}),...(page==='shared'?{sharedAt:labels.sharedAt}:{}),...(trash?{deletedAt:labels.deletedAt}:{}),name:labels.name,size:labels.size,...(trash?{}:{updatedAt:labels.updatedAt})},search?'rank':page==='favorites'?'favoritedAt':page==='shared'?'sharedAt':trash?'deletedAt':page==='large'?'size':pref('sort',home?'name':'updatedAt'))
 sort.setAttribute('aria-label',t('排序方式|Sort by|並び替え'))
 const type=select('type',{'':'全部类型|All types|全種類',folder:'文件夹|Folder|フォルダ',image:views.images,audio:views.audio,video:views.videos,doc:views.documents,zip:views.archives,other:'其他|Other|その他'})
 type.setAttribute('aria-label',t('按类型筛选|Filter by type|種類で絞り込み'))
 type.onchange=()=>{pendingRestoredFocusIds=[];abortFocusLookup();clearLocateNotice();filterViewGen++;selGen++;if(search){area.scrollTop=0;void fetchFilesFn?.()}else apply()}
 const searchScope=search&&scope?select('searchScope',{[scope]:'当前文件夹及子文件夹|Current folder & subfolders|このフォルダと配下','':'全部文件|All files|すべてのファイル'},scope):null
 if(searchScope){
  searchScope.setAttribute('aria-label',t('搜索范围|Search scope|検索範囲'))
  searchScope.onchange=()=>{pendingRestoredFocusIds=[];abortFocusLookup();clearLocateNotice();filterViewGen++;selGen++;activeParent=searchScope.value;area.scrollTop=0;void fetchFilesFn?.()}
 }
 let desc=(page==='favorites'||page==='shared'||trash||page==='large')?true:(pref('order',home?'asc':'desc')==='desc'),grid=pref('layout',page==='images'||page==='videos'?'grid':'list')==='grid'
 const spaceCleanup=home&&!!parent&&mountHash==='#/files/'+id(parent)+'?from=space'
 if(spaceCleanup){sort.value='size';desc=true}
 const savePref=(k:string,v:string)=>{
  if(spaceCleanup&&(k==='sort'||k==='order'))return
  return prefs({[k]:v}).catch(fail)
 }
 filter.placeholder=t('筛选当前列表|Filter this list|一覧を絞り込む')
 filter.setAttribute('aria-label',t('筛选当前列表|Filter this list|一覧を絞り込む'))
 filter.maxLength=FOLDER_FILTER_MAX_BYTES
 const root=t(search?'搜索结果|Results|検索結果':page==='large'?'大文件|Large files|大容量ファイル':page==='other'?'其他文件|Other files|その他のファイル':views[page])
 function createFolderAudioLoader():AudioPlaylistLoader{
  const snapParent=parent,snapSort=sort.value,snapOrder=desc?'desc':'asc',snapFilter=filterText,snapNeedle=filterText.toLowerCase()
  const useFilteredTail=Boolean(snapFilter&&filterChecked&&!filterErr)
  let snapCursor=useFilteredTail?(filterHasMore?filterCursor:''):(pageHasMore?pageCursor:'')
  const snapSeen=new Set<string>(items.map(y=>y.id))
  if(useFilteredTail){for(const y of filterExtra)snapSeen.add(y.id)}
  let requestSeq=0
  return {
   hasMore:()=>Boolean(snapCursor),
   async loadNext(reqSignal?:AbortSignal){
    const seq=++requestSeq
    const current=()=>seq===requestSeq&&!reqSignal?.aborted
    let cursor=snapCursor
    if(snapFilter&&filterByteLen(snapFilter)>FOLDER_FILTER_MAX_BYTES)cursor=''
    const seen=new Set<string>()
    const added:Entry[]=[]
    for(let pages=0;pages<3&&cursor;pages++){
     const params:Record<string,string>={sort:snapSort,order:snapOrder,type:'audio',limit:String(FOLDER_PAGE_SIZE),cursor}
     if(snapFilter)params.filter=snapFilter
     const r=await files(snapParent,params,reqSignal)
     if(!current())break
     cursor=r.hasMore&&r.nextCursor?String(r.nextCursor):''
     for(const it of (r.items||[])){
      if(snapSeen.has(it.id)||seen.has(it.id))continue
      seen.add(it.id)
      if(it.kind==='file'&&!it.unavailable&&category(it)==='audio'&&(!snapNeedle||it.name.toLowerCase().includes(snapNeedle))){
       added.push(it)
      }
     }
     if(added.length>0)break
    }
    // A replacement viewer shares this loader. Advance only when it accepts the page.
    return {added,hasMore:Boolean(cursor),accept(){
     if(!current())return false
     requestSeq++
     snapCursor=cursor
     for(const id of seen)snapSeen.add(id)
     return true
    }}
   }
  }
 }
 function open(x:Entry,openOpts?:{reuseExistingQuery?:boolean;hasKeyFocus?:()=>boolean}){
  if(trash){
   focus=x;anchor=Math.max(0,visible.indexOf(x))
   menu(x,document.activeElement instanceof HTMLElement?document.activeElement:null)
   return
  }
  if(x.kind==='folder'){openFolder(x.id);return}
  if(isUnavailFile(x)){toast(t(unavailToast),true);return}
  const openIdx=visible.indexOf(x)
  const openAnchor=openIdx>=0?openIdx:anchor
  if(openIdx>=0){focus=x;anchor=openIdx}
  const snapIndexById=new Map<string,number>(visible.map((y,idx)=>[y.id,idx]))
  const hasTailAudio=home&&category(x)==='audio'&&(filterText&&filterChecked&&!filterErr?Boolean(filterHasMore&&filterCursor):Boolean(pageHasMore&&pageCursor))
  const folderPlaylist=hasTailAudio?createFolderAudioLoader():undefined
  openPreview(x,visible.filter(y=>y.kind==='file'&&!isUnavailFile(y)),lastEntry=>{
   if(isViewStale()||document.querySelector('dialog[open]'))return
   const live=visible.find(y=>y.id===lastEntry.id)
   if(live){
    if(pinnedFocus&&pinnedFocus.id===live.id)pinnedFocus=null
    focus=live;anchor=Math.max(0,visible.indexOf(live));draw()
    focusEntry(live.id,'name',true)
    entryRow(live.id)?.scrollIntoView({block:'nearest'})
    return
   }
   if(pinnedFocus&&pinnedFocus.id===lastEntry.id&&inspect&&!pane.hidden&&focus?.id===lastEntry.id){
    const offBtn=pane.querySelector<HTMLButtonElement>('[data-pane-focus="offPageOpen"]')
    const targetBtn=(offBtn&&!offBtn.disabled?offBtn:null)||pane.querySelector<HTMLElement>('[data-pane-focus="unavailRefresh"]')||pane.querySelector<HTMLElement>('.end.icon')
    if(targetBtn){targetBtn.focus({preventScroll:true});return}
   }
   if(visible.length){
    const fallbackIdx=snapIndexById.get(lastEntry.id)??openAnchor
    const neighbor=visible[Math.max(0,Math.min(visible.length-1,fallbackIdx))]
    if(neighbor){
     focus=neighbor;anchor=visible.indexOf(neighbor);draw()
     focusEntry(neighbor.id,'name',true)
     entryRow(neighbor.id)?.scrollIntoView({block:'nearest'})
     return
    }
   }
   if(filter.isConnected)filter.focus({preventScroll:true})
  },folderPlaylist,{signal,isStillValid:()=>!isViewStale()&&!document.querySelector('dialog[open]'),reuseExistingQuery:openOpts?.reuseExistingQuery,hasKeyFocus:openOpts?.hasKeyFocus})
 }
 // A virtual row may already be rendered just outside the viewport.
 const focusBatchRow=(entry:Entry)=>{
  focusEntry(entry.id,'name',true)
  const target=entryRow(entry.id)
  if(target?.contains(document.activeElement))target.scrollIntoView({block:'nearest',inline:'nearest'})
 }
 const focusAfterListAction=()=>{
  if(isViewStale()||document.querySelector('dialog[open]'))return
  const active=document.activeElement instanceof HTMLElement?document.activeElement:null
  if(active&&active!==document.body&&active.isConnected)return
  if(focus&&visible.some(y=>y.id===focus!.id)){focusBatchRow(focus);return}
  if(selected.size){
   const kept=visible.find(y=>selected.has(y))
   if(kept){focus=kept;anchor=visible.indexOf(kept);focusBatchRow(kept);return}
  }
  if(visible.length){
   const neighbor=visible[Math.max(0,Math.min(visible.length-1,anchor))]
   if(neighbor){focus=neighbor;anchor=visible.indexOf(neighbor);focusBatchRow(neighbor);return}
  }
  if(filter.isConnected)filter.focus({preventScroll:true})
 }
 const refreshCurrentView=(clearIds?:string[],exitSelectIfEmpty=false,expectedSelGen?:number,expectedViewGen?:number,focusIds?:string[],appendOnly=false)=>{
  if(isViewStale()||!table.isConnected){
   if(state.user?.id){
    window.dispatchEvent(new CustomEvent('fileschanged',{detail:{uid:state.user.id,reason:'change'}}))
   }
   return
  }
  const sameSelection=expectedSelGen===undefined||expectedSelGen===selGen
  const sameView=expectedViewGen===undefined||expectedViewGen===filterViewGen
  // A late undo must not recreate a focus request cleared by a new filter.
  if(sameSelection&&sameView&&focusIds?.length){
   pendingRestoredFocusIds=focusIds.slice()
  }
  if(sameSelection&&sameView&&pinnedFocus&&Array.isArray(clearIds)&&clearIds.includes(pinnedFocus.id)){
   const droppedId=pinnedFocus.id
   pinnedFocus=null
   if(focus?.id===droppedId){focus=undefined;renderPane()}
  }
  let selChanged=false
  if(sameSelection&&(sameView||appendOnly)){
   if(Array.isArray(clearIds)&&clearIds.length&&selected.size){
    const drop=new Set(clearIds)
    for(const y of [...selected]){
     if(drop.has(y.id)){selected.delete(y);selChanged=true}
    }
   }
   if(exitSelectIfEmpty&&!selected.size&&(selectMode||multiOriginId)){
    selectMode=false
    multiOriginId=''
    selChanged=true
   }
  }
  const hadFocusInTools=Boolean(document.activeElement&&tools.contains(document.activeElement))
  if(selChanged&&mountedOnce){
   draw()
   if(hadFocusInTools&&!document.querySelector('dialog[open]')){
    const actNow=document.activeElement
    if(!actNow||actNow===document.body||!actNow.isConnected){
     const nextTool=isSelecting()?tools.querySelector<HTMLElement>('button:not(:disabled)'):null
     if(nextTool)nextTool.focus({preventScroll:true})
     else focusAfterListAction()
    }
   }
  }
  scheduleSilentRefresh({reason:'change',opaque:true,immediate:true})
 }
 const startMoveOp=()=>{
  if(moveOpInFlight){
   toast(t('正在移动所选项目，请等待当前移动完成。|Move is already in progress; wait for it to finish.|移動を実行中です。完了までお待ちください。'),true)
   return false
  }
  moveOpInFlight=true
  return true
 }
 const endMoveOp=()=>{moveOpInFlight=false}
 const startDeleteOp=()=>{
  if(deleteOpInFlight){
   toast(t('正在移入回收站，请等待当前操作完成。|Moving to trash is already in progress; wait for it to finish.|ゴミ箱への移動を実行中です。完了までお待ちください。'),true)
   return false
  }
  deleteOpInFlight=true
  return true
 }
 const endDeleteOp=()=>{deleteOpInFlight=false}
 // A pending POST outlives the folder view that opened the picker.
 const copyUid=state.user?.id||''
 const copyOpInFlight=()=>pendingCopyUsers.has(copyUid)
 const startCopyOp=()=>{
  if(copyOpInFlight()){
   toast(t('正在提交复制请求，请等待当前复制完成。|Copy request is already in progress; wait for it to finish.|コピーを実行中です。完了までお待ちください。'),true)
   return false
  }
  pendingCopyUsers.add(copyUid)
  return true
 }
 const endCopyOp=()=>{pendingCopyUsers.delete(copyUid)}
 const focusAfterTrashBatch=(retainedIds:string[],removedIds:string[],ctx:BatchMutationContext)=>{
  if(signal.aborted||document.querySelector('dialog[open]')||ctx.isStaleView?.())return
  for(const rid of retainedIds){
   const matched=visible.find(y=>y.id===rid)
   if(matched){
    focus=matched;anchor=visible.indexOf(matched)
    draw()
    focusBatchRow(matched)
    return
   }
  }
  if(removedIds.length){
   const dropped=new Set(removedIds)
   if(!focus||dropped.has(focus.id)||!visible.some(y=>y.id===focus!.id)){
    const startIdx=Math.max(0,Math.min(visible.length,anchor))
    const survivor=visible.slice(startIdx).find(y=>!dropped.has(y.id))||visible.slice(0,startIdx).reverse().find(y=>!dropped.has(y.id))
    if(survivor){
     focus=survivor;anchor=visible.indexOf(survivor)
     draw()
     focusBatchRow(survivor)
     return
    }
    focus=undefined;anchor=0
    draw()
    if(filter.isConnected){filter.focus({preventScroll:true});return}
   }
  }
  focusAfterListAction()
 }
 const focusRestoredItems=(ids:string[])=>{
  if(signal.aborted||!table.isConnected||document.querySelector('dialog[open]'))return
  for(const rid of ids){
   const matched=visible.find(y=>y.id===rid)
   if(matched){
    pendingRestoredFocusIds=[]
    if(pinnedFocus&&pinnedFocus.id===matched.id)pinnedFocus=null
    clearLocateNotice()
    focus=matched;anchor=visible.indexOf(matched)
    draw()
    focusBatchRow(matched)
    return
   }
  }
  focusAfterListAction()
  if(!refreshInFlight&&!pendingRefresh){
   pendingRestoredFocusIds=[]
   resolveOffPageFocus(ids,{allowFocus:true,expectNoFocus:false,myListGen:listGen})
  }
 }
 const makeMutCtx=():BatchMutationContext=>{
  const snapSel=selGen,snapView=filterViewGen,snapAppend=pageAppendGen,snapUid=state.user?.id
  const ctx:BatchMutationContext={
   signal,
   onRefresh:(clearIds,exitSelectIfEmpty,focusIds,receipt)=>{
    const appendOnly=receipt==='destination'&&home&&snapUid===state.user?.id&&pageAppendGen>snapAppend
     &&filterViewGen-snapView===pageAppendGen-snapAppend
    refreshCurrentView(clearIds,exitSelectIfEmpty,snapSel,snapView,focusIds,appendOnly)
   },
   onFocusReturn:focusAfterListAction,
   onFocusRestored:focusRestoredItems,
   offerUndoDetails:(label,open)=>{
    // Keep late results in this view. Only explicit activation opens a dialog.
    const current=()=>Boolean(snapUid&&state.user?.id===snapUid&&!isViewStale())
    if(!current())return
    const details=btn(label,()=>{
     if(current()&&undoDetails.isConnected&&!document.querySelector('dialog[open]'))open()
    },'outline')
    const dismiss=btn(closeText,()=>{
     const next=item.nextElementSibling||item.previousElementSibling
     item.remove()
     undoDetails.hidden=!undoDetails.childElementCount
     if(!current()||document.querySelector('dialog[open]'))return
     if(next)next.querySelector('button')?.focus({preventScroll:true})
     else focusAfterListAction()
    },'outline')
    const item=row(details,dismiss)
    undoDetails.hidden=false
    undoDetails.append(item)
   },
   onCancelFocus:(act:'move'|'copy'|'delete'|'restore'|'purge')=>{
    if(signal.aborted||document.querySelector('dialog[open]'))return
    if(isSelecting()){
     const liveBtn=tools.querySelector<HTMLButtonElement>(`button[data-batch-action="${act}"]:not(:disabled)`)
      ||tools.querySelector<HTMLButtonElement>('button:not(:disabled)')
     if(liveBtn?.isConnected){liveBtn.focus({preventScroll:true});return}
    }
    focusAfterListAction()
   },
   isStaleView:()=>isViewStale()||!table.isConnected||state.user?.id!==snapUid||selGen!==snapSel||filterViewGen!==snapView,
   isViewActive:()=>!signal.aborted&&table.isConnected,
   guardUnreliable:guardUnreliableList,
   startMove:startMoveOp,
   endMove:endMoveOp,
   startCopy:startCopyOp,
   endCopy:endCopyOp,
   isCopyBusy:copyOpInFlight,
   isCurrentFolder:(targetParentId:string)=>home&&activeParent===targetParentId,
   startDelete:startDeleteOp,
   endDelete:endDeleteOp
  }
  ctx.onFocusAfterTrash=(retainedIds,removedIds)=>focusAfterTrashBatch(retainedIds,removedIds,ctx)
  return ctx
 }
 const confirmTrashMove=(label:string,xs:Entry[],openerOverride?:HTMLElement|null,ctxOverride?:BatchMutationContext)=>{
  if(deleteOpInFlight){startDeleteOp();return}
  const snapXs=snapshotEntries(xs)
  if(!snapXs.length)return
  const ctx=ctxOverride||makeMutCtx()
  const openerEl=(openerOverride&&openerOverride.isConnected)?openerOverride:(document.activeElement instanceof HTMLElement&&document.activeElement!==document.body?document.activeElement:null)
  const statusEl=h('p','muted wrap')
  statusEl.setAttribute('role','status')
  statusEl.hidden=true
  let submitting=false,submittedOnce=false,doneAction=false,authExpired=false
  let openResult:(()=>void)|null=null
  let fallbackPostClose:(()=>void)|null=null
  let postCloseFn:(()=>void)|null=null
  let postCloseRetained:string[]=[],postCloseRemoved:string[]=[]
  let d:HTMLDialogElement
  let headerCloseBtn:HTMLButtonElement|null=null
  const cancelBtn=btn('取消|Cancel|キャンセル',()=>{
   if(submitting)return
   if(d.open)d.close()
  },'outline')
  const confirmBtn=btn(label,async()=>{
   if(submitting||submittedOnce||deleteOpInFlight||!d.open||signal.aborted)return
   submitting=true
   submittedOnce=true
   confirmBtn.disabled=true
   cancelBtn.disabled=true
   if(headerCloseBtn)headerCloseBtn.disabled=true
   statusEl.textContent=t('正在移入回收站，请稍候…|Moving to trash, please wait…|ゴミ箱へ移動しています。しばらくお待ちください…')
   statusEl.hidden=false
   let outcome:TrashMoveOutcome={}
   try{
    outcome=await trashMove(snapXs,ctx)
   }finally{
    submitting=false
    statusEl.hidden=true
    if(d.open){
     cancelBtn.disabled=false
     if(headerCloseBtn)headerCloseBtn.disabled=false
     if(submittedOnce)confirmBtn.disabled=true
    }
   }
   if(outcome.busy){
    submittedOnce=false
    if(d.open)confirmBtn.disabled=false
    return
   }
   if(outcome.authExpired){
    authExpired=true
    if(d.open)d.close()
    return
   }
   postCloseRetained=outcome.retainedIds||[]
   postCloseRemoved=outcome.removedIds||[]
   openResult=outcome.openResult||null
   fallbackPostClose=outcome.fallbackPostClose||null
   postCloseFn=outcome.postClose||null
   doneAction=true
   if(d.open){
    d.close()
   }else if(openResult){
    const fb=fallbackPostClose
    openResult=null;fallbackPostClose=null;postCloseFn=null
    fb?.()
   }else if(postCloseFn){
    const pc=postCloseFn
    postCloseFn=null
    pc()
   }
  },'danger')
  d=modal(label,h('p','wrap',describeEntries(snapXs)),statusEl,row(cancelBtn,confirmBtn))
  d.dataset.customFocus='1'
  headerCloseBtn=d.querySelector<HTMLButtonElement>('.end.icon')
  d.addEventListener('cancel',ev=>{if(submitting)ev.preventDefault()})
  const closeOnAbort=()=>{if(d.open)d.close()}
  signal.addEventListener('abort',closeOnAbort,{once:true})
  d.addEventListener('close',()=>{
   signal.removeEventListener('abort',closeOnAbort)
   if(signal.aborted||authExpired){
    if(!authExpired){
     if(openResult)fallbackPostClose?.()
     else postCloseFn?.()
    }
    openResult=null;fallbackPostClose=null;postCloseFn=null
    return
   }
   if(openResult){
    const fn=openResult,fb=fallbackPostClose
    openResult=null;fallbackPostClose=null;postCloseFn=null
    if(!ctx.isStaleView?.()&&!document.querySelector('dialog[open]'))fn()
    else fb?.()
    return
   }
   if(doneAction){
    focusAfterTrashBatch(postCloseRetained,postCloseRemoved,ctx)
    const pc=postCloseFn
    postCloseFn=null
    pc?.()
    return
   }
   if(openerEl?.isConnected&&!(openerEl as HTMLButtonElement).disabled){
    openerEl.focus({preventScroll:true})
    return
   }
   if(ctx.onCancelFocus){ctx.onCancelFocus('delete');return}
   if(!ctx.isStaleView?.())focusAfterListAction()
  },{once:true})
  cancelBtn.focus({preventScroll:true})
 }
 const trashBusyNotice=()=>toast(t(trashOpInFlight==='restore'
  ?'正在执行还原，请等待当前操作完成。|Restore is already in progress; wait for it to finish.|復元を実行中です。完了までお待ちください。'
  :'正在执行彻底删除，请等待当前操作完成。|Permanent deletion is already in progress; wait for it to finish.|完全削除を実行中です。完了までお待ちください。'),true)
 const snapshotBatchEntries=snapshotEntries
 const confirmTrashRestore=(xs:Entry[],openerOverride?:HTMLElement|null,ctxOverride?:BatchMutationContext)=>{
  if(trashOpInFlight){trashBusyNotice();return}
  const snapXs=snapshotBatchEntries(xs)
  if(!snapXs.length)return
  const allSnapIds=snapXs.map(y=>y.id)
  const snapById=new Map(snapXs.map(y=>[y.id,y]))
  const snapUid=state.user?.id||''
  const anySharedScope=snapXs.some(y=>Boolean(y.shareRootId)||(y.permission&&y.permission!=='owner'))
  const ctx=ctxOverride||makeMutCtx()
  const openerEl=(openerOverride&&openerOverride.isConnected)?openerOverride:(document.activeElement instanceof HTMLElement&&document.activeElement!==document.body?document.activeElement:null)
  const l=lang()
  const statusEl=h('p','muted wrap')
  statusEl.setAttribute('role','status')
  statusEl.hidden=true
  const errEl=h('div','error wrap')
  errEl.role='alert'
  errEl.hidden=true
  let submitting=false,submittedOnce=false,doneAction=false,authExpired=false
  let openResult:(()=>void)|null=null
  let fallbackPostClose:(()=>void)|null=null
  let postCloseFn:(()=>void)|null=null
  let postCloseRetained:string[]=[],postCloseRemoved:string[]=[]
  let d:HTMLDialogElement
  let headerCloseBtn:HTMLButtonElement|null=null
  const cancelBtn=btn('取消|Cancel|キャンセル',()=>{
   if(submitting)return
   if(d.open)d.close()
  },'outline')
  const verifyCloseBtn=btn('刷新列表核实|Refresh list to verify|一覧を更新して確認',()=>{
   if(submitting)return
   ctx.onRefresh(undefined,false)
   notifySpaceAndFilesChanged()
   doneAction=true
   if(d.open)d.close()
  },'primary')
  verifyCloseBtn.hidden=true
  const showDialogAlert=(msgText:string)=>{
   doneAction=true
   postCloseRetained=allSnapIds
   confirmBtn.disabled=true
   confirmBtn.hidden=true
   confirmBtn.remove()
   verifyCloseBtn.hidden=false
   cancelBtn.textContent=t(closeText)
   errEl.textContent=msgText
   errEl.hidden=false
   queueMicrotask(()=>{if(d.open&&!submitting)verifyCloseBtn.focus({preventScroll:true})})
  }
  const resolveRestoredDest=(r:Data,orig?:Entry)=>{
   const destParentId=typeof r.parentId==='string'?r.parentId:''
   const isFallback=r.restoredToFallback===true
   const isShared=Boolean(orig?.shareRootId)
   const origSegs=String(orig?.path||'').split('/').map(s=>s.trim()).filter(Boolean)
   let destName=''
   if(isFallback){
    if(isShared)destName=origSegs[0]||(currentFolder?.shareRootId===orig?.shareRootId?currentFolder?.name||'':'')||t(views.shared)
    else destName=t(views.files)
   }else if(!destParentId){
    destName=t(views.files)
   }else if(origSegs.length){
    destName=origSegs[origSegs.length-1]
   }else{
    destName=t('原目录|original folder|元のフォルダ')
   }
   return {
    id:typeof r.id==='string'?r.id:'',
    name:typeof r.name==='string'&&r.name?r.name:(orig?.name||''),
    parentId:destParentId,
    destName,
    isFallback,
    isShared,
    renamedFrom:typeof r.renamedFrom==='string'?r.renamedFrom:''
   }
  }
  const uncertainMsg=t('未收到服务器完整响应，无法确认哪些项目已完成还原（不会自动重发）。已触发刷新，请核实回收站列表后再决定后续操作。|Did not receive a complete server response; it is uncertain which items were restored (nothing will be re-sent automatically). A refresh has been triggered—verify Trash before taking further action.|サーバーから完全な応答を受信できなかったため、復元が完了した項目を確認できません（自動再送は行いません）。一覧を更新して状態を確認してから次の操作をご判断ください。')
  const confirmBtn=btn(restore,async()=>{
   if(submitting||submittedOnce||trashOpInFlight||!d.open||signal.aborted)return
   submitting=true
   submittedOnce=true
   trashOpInFlight='restore'
   confirmBtn.disabled=true
   cancelBtn.disabled=true
   if(headerCloseBtn)headerCloseBtn.disabled=true
   errEl.hidden=true;errEl.textContent=''
   statusEl.textContent=t('正在还原，请稍候…|Restoring, please wait…|復元しています。しばらくお待ちください…')
   statusEl.hidden=false
   try{
    const res=await post('/files/batch',{action:'restore',partial:true,conflict:'rename',items:snapXs.map(trashGuardSpec)})
    if(snapUid&&state.user?.id!==snapUid){
     authExpired=true
     if(d.open)d.close()
     return
    }
    const parsed=parseBatchReceipt(res,snapXs)
    const {validProtocol,okIds,failed,failedIds,unaccounted,results:okResults}=parsed
    if(!validProtocol||(okIds.length===0&&failed.length===0)){
     ctx.onRefresh(undefined,false)
     notifySpaceAndFilesChanged()
     if(signal.aborted||!d.open){
      toast(uncertainMsg,true)
      return
     }
     showDialogAlert(uncertainMsg)
     return
    }
    const allSucceeded=okIds.length===snapXs.length&&failed.length===0&&unaccounted.length===0
    ctx.onRefresh(okIds,allSucceeded)
    notifySpaceAndFilesChanged()
    const stale=Boolean(signal.aborted||ctx.isStaleView?.())
    const retainedIds=[...failedIds,...unaccounted.map(y=>y.id)]
    const anyModified=failed.some(f=>f?.code==='modified')
    if(!okIds.length&&!unaccounted.length){
     if(failed.length===1&&snapXs.length===1){
      const failReason=trashGuardFailureReason(failed[0])
      postCloseRetained=retainedIds
      postCloseFn=()=>toast(failReason,true)
      doneAction=true
      if(d.open)d.close()
      else{const pc=postCloseFn;postCloseFn=null;pc?.()}
      return
     }
     const failMsg=l==='en'?`${failed.length} item(s) failed to restore (kept in Trash).`:l==='ja'?`${failed.length} 件の復元に失敗しました（ゴミ箱に保持）。`:`${failed.length} 项还原失败（已保留在回收站中）。`
     postCloseRetained=retainedIds
     if(!stale){
      fallbackPostClose=()=>toast(failMsg,true)
      openResult=()=>showFileBatchFailures(restore,0,failed,entryNameMap(snapXs),()=>focusAfterTrashBatch(retainedIds,[],ctx),{
       signal,
       reasonFn:trashGuardFailureReason,
       note:t('未能还原的项目已保留在回收站列表中（原选中的失败项仍保持选中），请核实后再操作。|Items that failed to restore remain in Trash (and stay selected) so you can review them.|復元できなかった項目はゴミ箱に残ります（選択も維持されます）。確認してから再操作してください。')
      })
     }else{
      postCloseFn=()=>toast(failMsg,true)
     }
     doneAction=true
     if(d.open){
      d.close()
     }else if(openResult){
      const fb=fallbackPostClose
      openResult=null;fallbackPostClose=null;postCloseFn=null
      fb?.()
     }else if(postCloseFn){
      const pc=postCloseFn;postCloseFn=null;pc()
     }
     return
    }
    const restoredDests=okResults.map(r=>resolveRestoredDest(r,snapById.get(String(r.id||''))))
    const hasCompleteResults=okIds.length>0&&restoredDests.length===okIds.length
    const destGroups=new Map<string,{parentId:string;destName:string;focusId:string;isShared:boolean}>()
    for(const rd of restoredDests){
     const gk=(rd.isShared?'s:':'p:')+rd.parentId
     if(!destGroups.has(gk))destGroups.set(gk,{parentId:rd.parentId,destName:rd.destName,focusId:rd.id,isShared:rd.isShared})
    }
    const onlyDest=hasCompleteResults&&destGroups.size===1?[...destGroups.values()][0]:null
    let openRestoredTarget:(()=>void)|null=null
    let toastViewLabel=''
    let modalViewLabel=''
    if(onlyDest){
     toastViewLabel='查看|View|表示'
     modalViewLabel='查看已还原位置|View restored location|復元先を表示'
     openRestoredTarget=()=>{
      if(snapUid&&state.user?.id!==snapUid)return
      if(onlyDest.focusId)writeFocusIntent(onlyDest.focusId,'files',onlyDest.parentId,snapUid)
      go(onlyDest.parentId?'files/'+id(onlyDest.parentId):'files')
     }
    }else if(okIds.length>0&&okIds.every(oid=>!snapById.get(oid)?.shareRootId)&&(destGroups.size>1||!hasCompleteResults)){
     toastViewLabel='前往我的文件|Open My files|マイファイルを開く'
     modalViewLabel=toastViewLabel
     openRestoredTarget=()=>{
      if(snapUid&&state.user?.id!==snapUid)return
      go('files')
     }
    }
    const renamed=okResults.filter(r=>Boolean(r.renamedFrom))
    const fallbacks=okResults.filter(r=>r.restoredToFallback===true)
    const allFallbackSameDest=Boolean(onlyDest&&okIds.length>1&&fallbacks.length===okIds.length)
    const fallbackRootLabel=anySharedScope
     ?t('「我的文件」或共享根目录|"My files" or shared root|「マイファイル」または共有ルート')
     :t('「我的文件」|"My files"|「マイファイル」')
    let head=''
    const notes:string[]=[]
    if(okIds.length===1&&restoredDests.length===1){
     const rd=restoredDests[0]
     if(rd.isFallback&&rd.renamedFrom){
      head=l==='en'
       ?`Original folder no longer exists; restored to "${rd.destName}" and auto-renamed to "${rd.name}" due to name conflict.`
       :l==='ja'
        ?`元の場所がないため「${rd.destName}」に復元し、同名競合のため「${rd.name}」に自動改名しました。`
        :`原位置已不存在，已还原到「${rd.destName}」，因同名已自动重命名为「${rd.name}」。`
     }else if(rd.isFallback){
      head=l==='en'
       ?`The original location is gone. Restored to "${rd.destName}".`
       :l==='ja'
        ?`元の場所がないため、「${rd.destName}」に復元しました。`
        :`原位置已不存在，已还原到「${rd.destName}」。`
     }else if(rd.renamedFrom){
      head=l==='en'
       ?`Restored to "${rd.destName}" (auto-renamed to "${rd.name}" due to name conflict).`
       :l==='ja'
        ?`「${rd.destName}」に復元しました（同名競合のため「${rd.name}」に自動改名）。`
        :`已还原到「${rd.destName}」，因同名已自动重命名为「${rd.name}」。`
     }else{
      head=l==='en'
       ?`Restored to "${rd.destName}".`
       :l==='ja'
        ?`「${rd.destName}」に復元しました。`
        :`已还原到「${rd.destName}」。`
     }
    }else if(okIds.length>0){
     if(allFallbackSameDest&&onlyDest){
      head=l==='en'
       ?`Original folders no longer exist; restored ${okIds.length} item(s) to "${onlyDest.destName}".`
       :l==='ja'
        ?`元のフォルダが存在しないため、${okIds.length} 件を「${onlyDest.destName}」に復元しました。`
        :`原位置已不存在，已将 ${okIds.length} 项还原到「${onlyDest.destName}」。`
     }else if(onlyDest){
      head=l==='en'
       ?`Restored ${okIds.length} item(s) to "${onlyDest.destName}".`
       :l==='ja'
        ?`${okIds.length} 件を「${onlyDest.destName}」に復元しました。`
        :`已将 ${okIds.length} 项还原到「${onlyDest.destName}」。`
     }else{
      head=l==='en'?`Restored ${okIds.length} item(s).`:l==='ja'?`${okIds.length} 件を復元しました。`:`已还原 ${okIds.length} 项。`
     }
     if(renamed.length>0){
      notes.push(l==='en'?`${renamed.length} item(s) auto-renamed due to name conflicts.`:l==='ja'?`${renamed.length} 件を同名競合のため自動改名しました。`:`其中 ${renamed.length} 项因同名冲突已自动重命名。`)
     }
     if(fallbacks.length>0&&!allFallbackSameDest){
      notes.push(l==='en'?`${fallbacks.length} item(s) restored to ${fallbackRootLabel} because the original folder no longer exists.`:l==='ja'?`元のフォルダがないため ${fallbacks.length} 件を ${fallbackRootLabel} へ復元しました。`:`其中 ${fallbacks.length} 项因原位置不存在，已还原至${fallbackRootLabel}。`)
     }
    }else{
     head=l==='en'?`Could not confirm restore results.`:l==='ja'?`復元結果を確認できませんでした。`:`未能确认还原结果。`
    }
    if(failed.length>0){
     notes.push(anyModified
      ?(l==='en'?`${failed.length} item(s) skipped because their trash state or content changed elsewhere.`:l==='ja'?`${failed.length} 件は別端末で状態または内容が変更されたためスキップされました。`:`另有 ${failed.length} 项因回收站状态或内容已在其他设备变更而跳过。`)
      :(l==='en'?`${failed.length} item(s) failed to restore.`:l==='ja'?`${failed.length} 件の復元に失敗しました。`:`另有 ${failed.length} 项还原失败。`))
    }
    if(unaccounted.length>0){
     notes.push(l==='en'?`${unaccounted.length} item(s) unconfirmed (not retried; verify Trash).`:l==='ja'?`${unaccounted.length} 件は結果未確認です（自動再試行なし・一覧を確認）。`:`另有 ${unaccounted.length} 项结果未知（未自动重试，请核实回收站）。`)
    }
    const summaryMsg=notes.length?head+' '+notes.join(' '):head
    const showRestoreToast=()=>{
     if(openRestoredTarget&&toastViewLabel){
      actionToast(summaryMsg,toastViewLabel,openRestoredTarget,6500,!allSucceeded,()=>{
       if(!ctx.isStaleView?.())focusAfterListAction()
      })
     }else{
      toast(summaryMsg,!allSucceeded)
     }
    }
    postCloseRetained=retainedIds
    postCloseRemoved=okIds
    if(!allSucceeded&&!stale){
     fallbackPostClose=showRestoreToast
     const modalNotes:string[]=[]
     if(okIds.length>0&&head)modalNotes.push(head)
     if(okIds.length>1&&renamed.length>0){
      modalNotes.push(l==='en'?`${renamed.length} restored item(s) auto-renamed due to name conflicts.`:l==='ja'?`復元済みのうち ${renamed.length} 件を同名競合のため自動改名しました。`:`已还原项中 ${renamed.length} 项因同名冲突已自动重命名。`)
     }
     if(okIds.length>1&&fallbacks.length>0&&!allFallbackSameDest){
      modalNotes.push(l==='en'?`${fallbacks.length} restored item(s) placed in ${fallbackRootLabel} because the original folder no longer exists.`:l==='ja'?`元のフォルダがないため ${fallbacks.length} 件を ${fallbackRootLabel} へ復元しました。`:`已还原项中 ${fallbacks.length} 项因原位置不存在已还原至${fallbackRootLabel}。`)
     }
     modalNotes.push(t('未还原或结果未知的项目已保留在回收站列表中（原选中的未还原项仍保持选中），请核实后再操作。|Items not restored or unconfirmed remain in Trash (and stay selected) so you can review them.|未復元または結果未確認の項目はゴミ箱に残ります（選択も維持されます）。確認してから再操作してください。'))
     openResult=()=>showFileBatchFailures(restore,okIds.length,failed,entryNameMap(snapXs),()=>focusAfterTrashBatch(retainedIds,okIds,ctx),{
      signal,
      note:modalNotes.join(' '),
      unconfirmed:unaccounted,
      reasonFn:trashGuardFailureReason,
      ...(openRestoredTarget&&modalViewLabel?{extraAction:{label:modalViewLabel,onClick:openRestoredTarget}}:{})
     })
    }else{
     postCloseFn=showRestoreToast
    }
    doneAction=true
    if(d.open){
     d.close()
    }else if(openResult){
     const fb=fallbackPostClose
     openResult=null;fallbackPostClose=null;postCloseFn=null
     fb?.()
    }else if(postCloseFn){
     const pc=postCloseFn;postCloseFn=null;pc()
    }
   }catch(err){
    if(err instanceof ApiError&&err.status===401){
     authExpired=true
     if(d.open)d.close()
     return
    }
    if(snapUid&&state.user?.id!==snapUid){
     authExpired=true
     if(d.open)d.close()
     return
    }
    if(isUncertainCopyResponse(err)){
     ctx.onRefresh(undefined,false)
     notifySpaceAndFilesChanged()
     if(signal.aborted||!d.open){
      toast(uncertainMsg,true)
      return
     }
     showDialogAlert(uncertainMsg)
     return
    }
    if(err instanceof ApiError&&(err.status===403||err.status===404||err.status===409||err.status>=500)){
     ctx.onRefresh(undefined,false)
     notifySpaceAndFilesChanged()
    }
    const errText=message(err)+t('（未自动重试，请刷新列表核实后再决定是否重新操作。）| (Not retried automatically; refresh the list to verify before retrying.)|（自動再試行は行いません。一覧を更新して確認してから再操作をご判断ください。）')
    if(signal.aborted||!d.open){
     toast(errText,true)
     return
    }
    showDialogAlert(errText)
   }finally{
    submitting=false
    trashOpInFlight=''
    statusEl.hidden=true
    if(d.open){
     cancelBtn.disabled=false
     if(headerCloseBtn)headerCloseBtn.disabled=false
     if(submittedOnce)confirmBtn.disabled=true
    }
   }
  },'primary')
  const origLocNote=snapXs.length===1?h('p','muted wrap',t('原位置：|Original location: |元の場所：')+entryLocation(snapXs[0])):null
  const restoreRuleHint=anySharedScope
   ?'将还原至原位置；若原目录已不存在将还原至根目录或共享根目录，遇同名项将自动重命名保留现有文件。|Items restore to their original location (or root/shared root if missing); same-name collisions are auto-renamed to keep existing files.|元の場所（欠損時はルートまたは共有ルート）へ復元します。同名競合時は既存ファイルを残して自動改名します。'
   :'将还原至原位置；若原目录已不存在，将还原至「我的文件」；遇同名项将自动重命名以保留现有文件。|Items restore to their original location (or "My files" if the original folder no longer exists); same-name collisions are auto-renamed to keep existing files.|元の場所（元のフォルダがない場合は「マイファイル」）へ復元します。同名競合時は既存ファイルを残して自動改名します。'
  d=modal(restore,h('p','wrap',describeEntries(snapXs)),origLocNote,hint(restoreRuleHint),statusEl,errEl,row(cancelBtn,verifyCloseBtn,confirmBtn))
  d.dataset.customFocus='1'
  headerCloseBtn=d.querySelector<HTMLButtonElement>('.end.icon')
  d.addEventListener('cancel',ev=>{if(submitting)ev.preventDefault()})
  const closeOnAbort=()=>{if(d.open)d.close()}
  signal.addEventListener('abort',closeOnAbort,{once:true})
  d.addEventListener('close',()=>{
   signal.removeEventListener('abort',closeOnAbort)
   if(signal.aborted||authExpired){
    if(!authExpired){
     if(openResult)fallbackPostClose?.()
     else postCloseFn?.()
    }
    openResult=null;fallbackPostClose=null;postCloseFn=null
    return
   }
   if(openResult){
    const fn=openResult,fb=fallbackPostClose
    openResult=null;fallbackPostClose=null;postCloseFn=null
    if(!ctx.isStaleView?.()&&!document.querySelector('dialog[open]'))fn()
    else fb?.()
    return
   }
   if(doneAction){
    focusAfterTrashBatch(postCloseRetained,postCloseRemoved,ctx)
    const pc=postCloseFn
    postCloseFn=null
    pc?.()
    return
   }
   if(openerEl?.isConnected&&!(openerEl as HTMLButtonElement).disabled){
    openerEl.focus({preventScroll:true})
    return
   }
   if(ctx.onCancelFocus){ctx.onCancelFocus('restore');return}
   if(!ctx.isStaleView?.())focusAfterListAction()
  },{once:true})
  confirmBtn.focus({preventScroll:true})
 }
 const confirmTrashPurge=(xs:Entry[],openerOverride?:HTMLElement|null,ctxOverride?:BatchMutationContext)=>{
  if(trashOpInFlight){trashBusyNotice();return}
  const snapXs=snapshotBatchEntries(xs)
  if(!snapXs.length)return
  const ctx=ctxOverride||makeMutCtx()
  const openerEl=(openerOverride&&openerOverride.isConnected)?openerOverride:(document.activeElement instanceof HTMLElement&&document.activeElement!==document.body?document.activeElement:null)
  const l=lang()
  const targetNodes:Child[]=[]
  if(snapXs.length===1){
   targetNodes.push(h('p','wrap',l==='en'
    ?`Permanently delete "${snapXs[0].name}" (1 item)?`
    :l==='ja'
     ?`「${snapXs[0].name}」（1 件）を完全に削除しますか？`
     :`确定彻底删除「${snapXs[0].name}」（共 1 项）？`))
  }else{
   const previewCap=5
   const targetList=h('ul','batchResultList')
   for(const item of snapXs.slice(0,previewCap))targetList.append(h('li','wrap',item.name))
   targetNodes.push(
    h('strong','wrap',l==='en'
     ?`Permanently delete the following ${snapXs.length} items?`
     :l==='ja'
      ?`以下の ${snapXs.length} 件を完全に削除しますか？`
      :`确定彻底删除以下 ${snapXs.length} 项？`),
    targetList
   )
   if(snapXs.length>previewCap){
    const rest=snapXs.length-previewCap
    targetNodes.push(hint(l==='en'
     ?`...and ${rest} more item(s) (${snapXs.length} total).`
     :l==='ja'
      ?`ほか ${rest} 件（合計 ${snapXs.length} 件）。`
      :`其余 ${rest} 项未逐一展开，共 ${snapXs.length} 项。`))
   }
  }
  targetNodes.push(h('p','wrap',t('彻底删除后无法恢复（含所选文件夹内的全部内容）。|Permanently deleted items cannot be recovered (including all contents inside selected folders).|完全に削除した項目は元に戻せません（選択したフォルダ内の全内容を含みます）。')))
  const statusEl=h('p','muted wrap')
  statusEl.setAttribute('role','status')
  statusEl.hidden=true
  const errEl=h('div','error wrap')
  errEl.role='alert'
  errEl.hidden=true
  let submitting=false,submittedOnce=false,doneAction=false,authExpired=false
  let openResult:(()=>void)|null=null
  let postCloseRetained:string[]=[],postCloseRemoved:string[]=[]
  let d:HTMLDialogElement
  let headerCloseBtn:HTMLButtonElement|null=null
  const cancelBtn=btn('取消|Cancel|キャンセル',()=>{
   if(submitting)return
   if(d.open)d.close()
  },'outline')
  const verifyCloseBtn=btn('刷新列表核实|Refresh list to verify|一覧を更新して確認',()=>{
   if(submitting)return
   ctx.onRefresh(undefined,false)
   notifySpaceAndFilesChanged()
   doneAction=true
   if(d.open)d.close()
  },'primary')
  verifyCloseBtn.hidden=true
  const showDialogAlert=(msgText:string)=>{
   confirmBtn.disabled=true
   confirmBtn.hidden=true
   confirmBtn.remove()
   verifyCloseBtn.hidden=false
   cancelBtn.textContent=t(closeText)
   errEl.textContent=msgText
   errEl.hidden=false
   queueMicrotask(()=>{if(d.open&&!submitting)verifyCloseBtn.focus({preventScroll:true})})
  }
  const uncertainMsg=t('未收到服务器完整响应，无法确认彻底删除是否已生效（不会自动重发）。已触发刷新，请核实回收站列表后再决定后续操作。|Did not receive a complete server response; it is uncertain whether permanent deletion took effect (nothing will be re-sent automatically). A refresh has been triggered—verify the Trash list before taking further action.|サーバーから完全な応答を受信できなかったため、完全削除が反映されたか確認できません（自動再送は行いません）。一覧を更新して状態を確認してから次の操作を判断してください。')
  const confirmBtn=btn(purge,async()=>{
   if(submitting||submittedOnce||trashOpInFlight||!d.open||signal.aborted)return
   submitting=true
   submittedOnce=true
   trashOpInFlight='purge'
   confirmBtn.disabled=true
   cancelBtn.disabled=true
   if(headerCloseBtn)headerCloseBtn.disabled=true
   errEl.hidden=true;errEl.textContent=''
   statusEl.textContent=t('正在彻底删除，请稍候（请勿重复提交）…|Permanently deleting, please wait…|完全に削除しています。しばらくお待ちください…')
   statusEl.hidden=false
   try{
    const res=await post('/files/batch',{action:'purge',partial:true,items:snapXs.map(trashGuardSpec)})
    const {validProtocol,okIds,failed,failedIds,unaccounted}=parseBatchReceipt(res,snapXs)
    if(!validProtocol||(okIds.length===0&&failed.length===0)){
     ctx.onRefresh(undefined,false)
     notifySpaceAndFilesChanged()
     if(signal.aborted||!d.open){
      toast(uncertainMsg,true)
      return
     }
     showDialogAlert(uncertainMsg)
     return
    }
    const allSucceeded=okIds.length===snapXs.length&&failed.length===0&&unaccounted.length===0
    ctx.onRefresh(okIds,allSucceeded)
    notifySpaceAndFilesChanged()
    const stale=Boolean(signal.aborted||ctx.isStaleView?.())
    const retainedIds=[...failedIds,...unaccounted.map(y=>y.id)]
    if(allSucceeded){
     toast(snapXs.length===1
      ?(l==='en'?`Permanently deleted "${snapXs[0].name}".`:l==='ja'?`「${snapXs[0].name}」を完全に削除しました。`:`已彻底删除「${snapXs[0].name}」。`)
      :(l==='en'?`Permanently deleted ${okIds.length} items.`:l==='ja'?`${okIds.length} 件を完全に削除しました。`:`已彻底删除 ${okIds.length} 项。`))
     postCloseRemoved=okIds
     doneAction=true
     if(d.open)d.close()
     return
    }
    if(snapXs.length===1&&okIds.length===0&&failed.length===1&&unaccounted.length===0){
     toast(trashGuardFailureReason(failed[0]),true)
     postCloseRetained=retainedIds
     doneAction=true
     if(d.open)d.close()
     return
    }
    const summaryToast=okIds.length>0
     ?(unaccounted.length>0
      ?(l==='en'?`Permanently deleted ${okIds.length}, ${failed.length} failed, ${unaccounted.length} unconfirmed (review Trash).`:l==='ja'?`${okIds.length} 件を完全に削除、${failed.length} 件失敗、${unaccounted.length} 件結果未確認です。`:`已彻底删除 ${okIds.length} 项，失败 ${failed.length} 项，结果未知 ${unaccounted.length} 项（未删项已保留）。`)
      :(l==='en'?`Permanently deleted ${okIds.length} item(s), ${failed.length} failed (failed items kept in Trash).`:l==='ja'?`${okIds.length} 件を完全に削除、${failed.length} 件失敗しました（失敗項目はゴミ箱に保持）。`:`已彻底删除 ${okIds.length} 项，另有 ${failed.length} 项失败（失败项已保留）。`))
     :(unaccounted.length>0
      ?(l==='en'?`${failed.length} item(s) failed, ${unaccounted.length} unconfirmed (review Trash).`:l==='ja'?`${failed.length} 件失敗・${unaccounted.length} 件結果未確認です（ゴミ箱を確認してください）。`:`${failed.length} 项失败，${unaccounted.length} 项结果未知（请核实回收站）。`)
      :(l==='en'?`${failed.length} item(s) failed to delete forever (kept in Trash).`:l==='ja'?`${failed.length} 件の完全削除に失敗しました（ゴミ箱に保持）。`:`${failed.length} 项彻底删除失败（已保留在回收站中）。`))
    toast(summaryToast,true)
    postCloseRetained=retainedIds
    postCloseRemoved=okIds
    if(!stale){
     openResult=()=>showPurgeBatchResult(snapXs,okIds,failed,unaccounted,signal,()=>focusAfterTrashBatch(retainedIds,okIds,ctx))
    }
    doneAction=true
    if(d.open)d.close()
   }catch(err){
    if(err instanceof ApiError&&err.status===401){
     authExpired=true
     if(d.open)d.close()
     return
    }
    if(isUncertainCopyResponse(err)){
     ctx.onRefresh(undefined,false)
     notifySpaceAndFilesChanged()
     if(signal.aborted||!d.open){
      toast(uncertainMsg,true)
      return
     }
     showDialogAlert(uncertainMsg)
     return
    }
    if(err instanceof ApiError&&(err.status===403||err.status===404||err.status===409||err.status>=500)){
     ctx.onRefresh(undefined,false)
     notifySpaceAndFilesChanged()
    }
    const errText=message(err)+t('（未自动重试，请刷新列表核实后再决定是否重新操作。）| (Not retried automatically; refresh the list to verify before retrying.)|（自動再試行は行いません。一覧を更新して確認してから再操作をご判断ください。）')
    if(signal.aborted||!d.open){
     toast(errText,true)
     return
    }
    showDialogAlert(errText)
   }finally{
    submitting=false
    trashOpInFlight=''
    statusEl.hidden=true
    if(d.open){
     cancelBtn.disabled=false
     if(headerCloseBtn)headerCloseBtn.disabled=false
     if(submittedOnce)confirmBtn.disabled=true
    }
   }
  },'danger')
  d=modal(purge,...targetNodes,statusEl,errEl,row(cancelBtn,verifyCloseBtn,confirmBtn))
  d.dataset.customFocus='1'
  headerCloseBtn=d.querySelector<HTMLButtonElement>('.end.icon')
  d.addEventListener('cancel',ev=>{if(submitting)ev.preventDefault()})
  const closeOnAbort=()=>{if(d.open)d.close()}
  signal.addEventListener('abort',closeOnAbort,{once:true})
  d.addEventListener('close',()=>{
   signal.removeEventListener('abort',closeOnAbort)
   if(signal.aborted||authExpired)return
   if(openResult){
    const fn=openResult
    openResult=null
    if(!ctx.isStaleView?.())fn()
    return
   }
   if(doneAction){
    focusAfterTrashBatch(postCloseRetained,postCloseRemoved,ctx)
    return
   }
   if(openerEl?.isConnected&&!(openerEl as HTMLButtonElement).disabled){
    openerEl.focus({preventScroll:true})
    return
   }
   if(ctx.onCancelFocus){ctx.onCancelFocus('purge');return}
   if(!ctx.isStaleView?.())focusAfterListAction()
  },{once:true})
 }
 const singleShareOnlyText='一次只能分享一个文件或文件夹|Only one file or folder can be shared at a time|一度に共有できるのは 1 つのファイルまたはフォルダのみです'
 const canShareAnyOwn=(xs:Entry[])=>!trash&&xs.some(y=>(!y.permission||y.permission==='owner')&&!y.shareRootId)
 function actions(xs:Entry[],more=false,onInspect?:()=>void,menuOpener?:HTMLElement|null){
 const x=xs[0],one=xs.length===1,path=filePath(x.id),source=describeEntries(xs)
 const act=async(action:string)=>{
 if(guardUnreliableList())return
 const ctx=makeMutCtx()
 if(!one){
  const res=await post<{succeeded?:string[];failed?:Data[]}>('/files/batch',{action,partial:true,ids:xs.map(y=>y.id)})
  const okIds=Array.isArray(res?.succeeded)?res.succeeded:[]
  const failed=Array.isArray(res?.failed)?res.failed:[]
  ctx.onRefresh(okIds,failed.length===0)
  if(['delete','purge','restore'].includes(action))notifySpaceAndFilesChanged()
  else if(state.user?.id)notifSync.broadcastFilesChanged(state.user.id)
  const actTitle=action==='unfavorite'?'取消收藏|Unfavorite|お気に入り解除':action==='favorite'?views.favorites:action
  const l=lang()
  if(failed.length>0){
   if(!ctx.isStaleView?.()&&!document.querySelector('dialog[open]')){
    showFileBatchFailures(actTitle,okIds.length,failed,entryNameMap(xs),ctx.onFocusReturn)
   }else{
    toast(l==='en'?`${t(actTitle)}: ${okIds.length} succeeded, ${failed.length} failed.`:l==='ja'?`${t(actTitle)}：${okIds.length} 件成功・${failed.length} 件失敗しました。`:`${t(actTitle)}：成功 ${okIds.length} 项，失败 ${failed.length} 项。`,true)
   }
  }else if(okIds.length>0&&(action==='favorite'||action==='unfavorite')){
   toast(l==='en'?`${t(actTitle)}: ${okIds.length} item(s) updated.`:l==='ja'?`${t(actTitle)}：${okIds.length} 件完了しました。`:`${t(actTitle)}完成，共处理 ${okIds.length} 项。`)
  }
  return
 }
 try{
  if(action==='delete')await del(path)
  else if(action==='purge')await del(path+'/purge')
  else if(action==='restore')await post(path+'/restore')
  else await patch(path,{favorite:action==='favorite'})
 }catch(err){
  if(err instanceof ApiError&&(err.status===404||err.status===403)){
   ctx.onRefresh([x.id],false)
  }
  throw err
 }
 if(action==='favorite'||action==='unfavorite'){
  const live=items.find(y=>y.id===x.id)||filterExtra.find(y=>y.id===x.id)
  if(live)live.favorite=action==='favorite'
  const removeFromFav=page==='favorites'&&action==='unfavorite'
  ctx.onRefresh(removeFromFav?[x.id]:undefined,removeFromFav)
  if(state.user?.id)notifSync.broadcastFilesChanged(state.user.id)
  return
 }
 ctx.onRefresh([x.id],true)
 notifySpaceAndFilesChanged()
 }
 const singleMenuCtx=():BatchMutationContext=>{
  const baseCtx=makeMutCtx()
  if(!more)return baseCtx
  return {
   ...baseCtx,
   onCancelFocus:()=>{
    if(signal.aborted||document.querySelector('dialog[open]'))return
    if(visible.some(y=>y.id===x.id)){focusEntry(x.id,'more',true);return}
    focusAfterListAction()
   }
  }
 }
 const danger=(s:string,k:string)=>{
  const b:HTMLButtonElement=btn(s,()=>{
   if(guardUnreliableList())return
   const op=more?(menuOpener??null):(b.isConnected?b:null)
   if(k==='delete')confirmTrashMove(s,xs,op,singleMenuCtx())
   else if(k==='purge')confirmTrashPurge(xs,op,singleMenuCtx())
   else ask(s,source,()=>act(k))
  },'danger')
  if(!more&&(k==='delete'||k==='purge'))b.dataset.batchAction=k
  return b
 }
 if(trash){
  const resBtn:HTMLButtonElement=btn(restore,()=>{
   if(guardUnreliableList())return
   confirmTrashRestore(xs,more?(menuOpener??null):(resBtn.isConnected?resBtn:null),singleMenuCtx())
  })
  if(!more)resBtn.dataset.batchAction='restore'
  return [resBtn,...(xs.every(y=>!y.permission||y.permission==='owner')?[danger(purge,'purge')]:[])]
 }
 const fav=xs.every(y=>y.favorite),writable=page!=='shared'&&xs.every(canModify)
 const sameScope=xs.every(y=>(y.shareRootId||'')===(xs[0].shareRootId||'')&&(y.ownerId||'')===(xs[0].ownerId||''))
 const dlActionBtn=btn(one?downloadText:'打包下载|Download ZIP|ZIPダウンロード',()=>{
  if(one){
   if(isUnavailFile(x)){toast(t(unavailToast),true);return}
   if(x.kind==='file'){download(content(x,'download'),x.name);return}
   return openFolderDownload(filePath(x.id)+'/download',x.name+'.zip',x.name,signal)
  }
  if(xs.length>1000){
   toast(t('单次多选打包下载最多选择 1000 项，请分批下载|Multi-select ZIP download supports up to 1,000 items at a time. Please download in smaller batches.|一括ZIPダウンロードは1回あたり最大1,000項目までです。分割してダウンロードしてください。'),true)
   return
  }
  const zipName=`${xs[0].name} (${xs.length}).zip`
  return openMultiDownload(xs.map(y=>y.id),zipName,source,signal)
 },'',one?(isUnavailFile(x)?unavailToast:''):'打包下载所选项（ZIP 流，不支持断点续传）|Download selected items as ZIP stream (resuming not supported)|選択項目をZIPストリームでダウンロード（再開非対応）')
 if((one&&isUnavailFile(x))||(!one&&xs.every(isUnavailFile))){
  dlActionBtn.disabled=true
  dlActionBtn.setAttribute('aria-disabled','true')
 }
 const out=[dlActionBtn]
 if(one&&isSharedRoot(x)){
 if(x.permission==='write')out.push(btn(sharedTrashLabel,()=>go('trash/'+id(x.id))))
 out.push(btn(leaveShareLabel,()=>{
  if(guardUnreliableList())return
  if(home&&parent===x.id&&currentFolder){leaveCurrentShare(currentFolder);return}
  const ctx=makeMutCtx()
  ask(leaveShareLabel,leaveShareConfirm(x.name),async()=>{
   const sid=detailCache.get(detailKey(x))?.detail?.shareId||x.shareId
   try{
    await leaveShare(x.id,sid,signal)
   }catch(err){
    if(err instanceof ApiError&&(err.status===403||err.status===404)){
     scheduleSilentRefresh({reason:'revoke',resync:true,opaque:true,immediate:true})
    }
    throw err
   }
   if(signal.aborted)return
   const l=lang()
   toast(l==='en'?`Left shared folder "${x.name}".`:l==='ja'?`共有フォルダ「${x.name}」から退出しました。`:`已退出共享文件夹「${x.name}」。`)
   ctx.onRefresh([x.id],true)
   scheduleSilentRefresh({reason:'revoke',resync:true,opaque:true,immediate:true})
  },()=>{
   if(!signal.aborted&&!ctx.isStaleView?.())focusAfterListAction()
  })
 },'danger'))
 }
 if(one&&more){
  const openBtn=btn('打开|Open|開く',()=>open(x),'',isUnavailFile(x)?unavailToast:'')
  if(isUnavailFile(x)){openBtn.disabled=true;openBtn.setAttribute('aria-disabled','true')}
  out.unshift(openBtn)
 }
 if(one&&(!x.permission||x.permission==='owner')&&!x.shareRootId){const shareBtn:HTMLButtonElement=btn(shareText,()=>{if(guardUnreliableList())return;openShare(x,()=>scheduleSilentRefresh({reason:'share',opaque:true}),{opener:shareBtn,onClose:()=>focusEntry(x.id,'name',true),signal})});out.push(shareBtn)}
 else if(!more&&!one&&canShareAnyOwn(xs)){
  const singleOnlyTip=t(singleShareOnlyText)
  const shareBtn=btn(shareText,()=>{})
  shareBtn.disabled=true
  shareBtn.setAttribute('aria-disabled','true')
  shareBtn.title=singleOnlyTip
  shareBtn.setAttribute('aria-describedby','batch-share-note')
  out.push(shareBtn)
 }
 if(one&&writable){const renBtn:HTMLButtonElement=btn(rename,()=>{if(guardUnreliableList())return;renameItem(x,more?(menuOpener??null):renBtn,singleMenuCtx())});out.push(renBtn)}
 if(writable&&sameScope){const mvBtn:HTMLButtonElement=btn(move,()=>{if(guardUnreliableList())return;if(moveOpInFlight){startMoveOp();return}destination(xs,'move',move,more?(menuOpener??null):mvBtn,singleMenuCtx())});if(!more)mvBtn.dataset.batchAction='move';out.push(mvBtn)}
 const cpBtn:HTMLButtonElement=btn(duplicate,()=>{if(guardUnreliableList())return;if(copyOpInFlight()){startCopyOp();return}destination(xs,'copy',duplicate,more?(menuOpener??null):cpBtn,singleMenuCtx())})
 if(!more)cpBtn.dataset.batchAction='copy'
 out.push(cpBtn,btn(fav?'取消收藏|Unfavorite|解除':views.favorites,()=>act(fav?'unfavorite':'favorite')))
 if(more&&one){
 out.push(btn(detail,()=>{
  onInspect?.()
  focus=x;openInspector(null,true)
 }))
 if(!home&&page!=='shared')out.push(btn('打开所在文件夹|Show folder|場所を開く',()=>x.shareRootId&&!x.parentId?go('shared'):openFolder(x.parentId)))
 if(x.kind==='file'){
  const verBtn=btn(labels.versions,()=>{if(guardUnreliableList())return;versions(x,verBtn,()=>onVersionsUpdated(x.id),()=>focusEntry(x.id,'name',true),signal)})
  out.push(verBtn)
 }
 out.push(btn(activityLabel,()=>openActivity(x,null,()=>focusEntry(x.id,'name',true),signal)))
 }
 if(writable)out.push(danger(remove,'delete'))
 return out
 }
 const trashDeleterPhrase=(x:Entry)=>{
  if(!trash||!x.deletedByOther||!x.deletedByName)return ''
  const nm=String(x.deletedByName),l=lang()
  return l==='en'?`Deleted by ${nm}`:l==='ja'?`${nm} が削除`:`由 ${nm} 删除`
 }
 const trashDeleterDetail=(x:Entry)=>{
  if(!trash||!x.deletedByName)return null
  const nm=String(x.deletedByName)
  if(x.deletedByOther)return nm
  if(x.deletedBySelf){
   const l=lang()
   return l==='en'?`Me (${nm})`:l==='ja'?`自分（${nm}）`:`我（${nm}）`
  }
  return null
 }
 function menu(x:Entry,opener?:HTMLElement|null){
 let focusAfterClose:'check'|'name'|null=null
 let openedInspector=false
 const delNote=trashDeleterPhrase(x)||(trash&&x.deletedBySelf&&x.deletedByName?t('由您本人移入回收站|Moved to trash by you|ご自身でゴミ箱へ移動'):'')
 const locNote=trash?entryLocation(x):''
 const remNote=trash?trashRemainingLabel(x):''
 const trashPreviewHint=trash?t(x.kind==='folder'?'回收站中的文件夹需要先还原才能打开。|Folders in Trash must be restored before they can be opened.|ゴミ箱内のフォルダは復元してから開けます。':'回收站中的文件需要先还原才能预览。|Items in Trash must be restored before they can be previewed.|ゴミ箱内のファイルは復元してからプレビューできます。'):''
 const sameCur=Boolean(currentFolder?.shareRootId&&x.shareRootId&&currentFolder.shareRootId===x.shareRootId)
 const shOwn=!trash&&isSharedEntry(x)?(x.ownerName||(sameCur?currentFolder?.ownerName:'')):''
 const shPerm=!trash&&isSharedEntry(x)?permLabel(x.permission||'read'):''
 const shMenuLine=!trash&&isSharedEntry(x)
  ?(shOwn
    ?(lang()==='en'?`Shared by ${shOwn} · ${shPerm}`:lang()==='ja'?`${shOwn} から共有 · ${shPerm}`:`由「${shOwn}」共享 · ${shPerm}`)
    :(lang()==='en'?`Shared with me · ${shPerm}`:lang()==='ja'?`共有された項目 · ${shPerm}`:`他人与我共享 · ${shPerm}`))
  :''
 const shMenuNote=!trash&&isSharedEntry(x)&&typeof x.shareNote==='string'&&x.shareNote.trim()?x.shareNote.trim():''
 const shMenuNoteEl=shMenuNote?(()=>{const p=h('p','shareNoteBox wrap');p.append(h('strong','',t('附言：|Note: |メモ：')),document.createTextNode(shMenuNote));return p})():null
 const unavailMenuEl=isUnavailFile(x)?(()=>{const p=h('p','error snapAlert wrap',t(unavailDetailText));p.role='alert';return p})():null
 const d=modal(detail,h('strong','wrap',x.name),...(unavailMenuEl?[unavailMenuEl]:[]),...(shMenuLine?[h('p','muted wrap',shMenuLine)]:[]),...(shMenuNoteEl?[shMenuNoteEl]:[]),...(locNote?[h('p','muted wrap',t('原位置：|Original location: |元の場所：')+locNote)]:[]),...(remNote?[h('p','muted wrap',t('剩余天数：|Days left: |残り日数：')+remNote)]:[]),...(delNote?[h('p','muted wrap',delNote)]:[]),...(trashPreviewHint?[h('p','muted wrap',trashPreviewHint)]:[]))
 d.addEventListener('close',()=>{
  if(openedInspector)return
  if(focusAfterClose){focusEntry(x.id,focusAfterClose,true);return}
  if(opener?.isConnected)opener.focus({preventScroll:true})
  else if(document.activeElement===document.body)focusEntry(x.id,'name',true)
 })
 const picked=Array.from(selected).some(y=>y.id===x.id)
 const selectItemBtn=btn(picked?'取消选择|Deselect item|選択を解除':'选择此项|Select item|この項目を選択',()=>{
  const liveIdx=visible.findIndex(y=>y.id===x.id)
  if(liveIdx<0){
   toast(t('该项目已移出当前列表，无法更改选中状态|This item is no longer in the current list|この項目は現在の一覧から移動または削除されています'),true)
   return
  }
  const liveItem=visible[liveIdx]
  const nowPicked=selected.has(liveItem)
  if(!nowPicked)selectMode=true
  focusAfterClose=(!nowPicked||selectMode||selected.size>1)?'check':'name'
  toggleSelection(liveItem,liveIdx,focusAfterClose)
 },'outline')
 const listBtns=actions([x],true,()=>{openedInspector=true},opener)
 const insertAt=!trash&&listBtns.length?1:0
 listBtns.splice(insertAt,0,selectItemBtn)
 for(const b of listBtns){b.addEventListener('click',()=>d.close(),{capture:true});d.append(b)}
 }
 function icon(x:Entry){
 const kind=category(x)
 const e=h('span','fileIcon '+kind,({folder:'',image:'▧',audio:'♫',video:'▷',zip:'ZIP',pdf:'PDF',doc:'≡',other:'◇'} as Data)[kind]||'≡')
 if((kind==='image'||kind==='video')&&!trash){const thumb=img(content(x,'thumbnail'));thumb.loading='lazy';thumb.onerror=()=>thumb.remove();e.append(thumb)}
 return e
 }
 const cols:Data={size:labels.size,updatedAt:labels.updatedAt,deletedAt:labels.deletedAt,deletedByName:labels.deletedByName,remainingDays:labels.remainingDays,kind:labels.itemType,location:labels.location,originalLocation:labels.originalLocation,createdAt:labels.createdAt,createdByName:labels.createdByName,updatedByName:labels.updatedByName,permission:labels.permission,ownerName:labels.ownerName,sharedAt:labels.sharedAt}
 const pickableCols=['size','updatedAt','kind','location','createdAt','createdByName','updatedByName','permission']
 const widths:Data={size:85,updatedAt:145,deletedAt:145,deletedByName:140,remainingDays:105,createdAt:145,createdByName:120,updatedByName:120,location:160,originalLocation:160,kind:85,permission:85,ownerName:120,sharedAt:145}
 const defaults=['size','updatedAt']
 const storedRaw=state.user?.preferences?.columns
 let chosen:string[]=Array.isArray(storedRaw)?storedRaw.map(String).filter((k,idx,arr)=>pickableCols.includes(k)&&arr.indexOf(k)===idx):defaults.slice()
 function columns(){
 const box=div()
 const colLive=h('span','srOnly');colLive.setAttribute('aria-live','polite');colLive.setAttribute('aria-atomic','true')
 const update=(focusTarget?:{k:string;act:'cb'|'up'|'down'},note?:string)=>{
  const prev=chosen.slice()
  draw();render(focusTarget)
  if(note){colLive.textContent='';queueMicrotask(()=>{colLive.textContent=note})}
  void prefs({columns:[...chosen]}).catch(e=>{chosen=prev;draw();render(focusTarget);fail(e)})
 }
 const render=(focusTarget?:{k:string;act:'cb'|'up'|'down'})=>{
  box.replaceChildren()
  const ordered=[...chosen,...pickableCols.filter(k=>!chosen.includes(k))]
  for(const k of ordered){
   const cb=input(k,'checkbox',chosen.includes(k)),i=chosen.indexOf(k)
   cb.dataset.colKey=k
   cb.onchange=()=>{
    const colName=t(cols[k])
    chosen=cb.checked?[...chosen,k]:chosen.filter(c=>c!==k)
    update({k,act:'cb'},`${colName}：${t(cb.checked?'已显示|shown|表示':'已隐藏|hidden|非表示')}`)
   }
   const move=(j:number,dir:'up'|'down')=>{
    chosen.splice(i,1);chosen.splice(j,0,k)
    update({k,act:dir},`${t(cols[k])} · ${t(dir==='up'?'已上移|moved up|上へ移動':'已下移|moved down|下へ移動')}`)
   }
   const upBtn=i>0?btn('↑',()=>move(i-1,'up'),'end icon',`${t(cols[k])} · ${t('上移|Move up|上へ移動')}`):null
   if(upBtn){upBtn.dataset.colKey=k;upBtn.dataset.colMove='up'}
   const downBtn=i>=0&&i<chosen.length-1?btn('↓',()=>move(i+1,'down'),'icon',`${t(cols[k])} · ${t('下移|Move down|下へ移動')}`):null
   if(downBtn){downBtn.dataset.colKey=k;downBtn.dataset.colMove='down'}
   box.append(row(field(cols[k],cb),upBtn,downBtn))
  }
  if(focusTarget){
   const {k,act}=focusTarget
   const target=act==='cb'
    ?box.querySelector<HTMLElement>(`input[data-col-key="${k}"]`)
    :(box.querySelector<HTMLElement>(`button[data-col-key="${k}"][data-col-move="${act}"]`)
     ||box.querySelector<HTMLElement>(`button[data-col-key="${k}"]`)
     ||box.querySelector<HTMLElement>(`input[data-col-key="${k}"]`))
   target?.focus({preventScroll:true})
  }
 }
 render()
 const resetBtn=btn('恢复默认|Reset|初期化',()=>{chosen=defaults.slice();update(undefined,t('已恢复默认列设置|Restored default columns|既定の列設定に戻しました'))},'outline')
 const d=modal('列设置|Columns|列の設定',hint('始终显示名称和操作；修改将按账号保存，刷新后保持。|Name and actions are always visible; settings are saved to your account across refreshes.|名前と操作は常に表示されます。設定はアカウントに保存され再読み込み後も維持されます。'),colLive,box,row(resetBtn,btn(closeText,()=>d.close(),'end primary')))
 }
 const kindLabels:Data={folder:'文件夹|Folder|フォルダ',image:views.images,audio:views.audio,video:views.videos,office:views.documents,pdf:'PDF|PDF|PDF',text:views.documents,zip:views.archives,other:'其他|Other|その他'}
 const permLabel=(p?:string)=>t(({read:'只读|Read|読取',write:'读写|Write|書込',owner:'所有者|Owner|所有者'} as Data)[p||'owner']||'—')
 const resolvedLocation=(x:Entry,enriched?:Entry)=>{
  if(enriched&&enriched.path!==undefined)return entryLocation(enriched)
  if(x.path!==undefined)return entryLocation(x)
  if(home){
   const rel=currentCrumbs.map(c=>c.name).filter(Boolean).join('/')
   const isShared=Boolean(x.shareRootId||currentFolder?.shareRootId)
   const rootTxt=t(isShared?views.shared:views.files)
   return rel?rootTxt+' / '+rel.split('/').join(' / '):rootTxt
  }
  if(page==='shared')return t(views.shared)
  if(trash)return t(x.shareRootId?'回收站（共享目录）|Trash (shared folder)|ゴミ箱（共有フォルダ）':'回收站|Trash|ゴミ箱')
  return detailLoadingKey===detailKey(x)?t('加载中…|Loading…|読み込み中…'):''
 }
 const shareStatusText=(x:Entry,enriched?:Entry)=>{
  if(trash)return ''
  const src=enriched||x
  if(src.sharedWithMe===true||(src.permission&&src.permission!=='owner')||Boolean(src.shareRootId)){
   const perm=permLabel(src.permission||'read')
   const l=lang()
   return l==='en'?`Shared with me (${perm})`:l==='ja'?`共有された項目（${perm}）`:`他人与我共享（${perm}）`
  }
  if(!enriched)return detailLoadingKey===detailKey(x)?t('加载中…|Loading…|読み込み中…'):''
  const sc=Number(enriched.shareCount||0),inh=enriched.inheritedShare===true,l=lang()
  if(sc>0&&inh)return l==='en'?`Shared in-site (${sc} member(s), plus inherited)`:l==='ja'?`サイト内共有中（${sc} 人・親フォルダ継承あり）`:`已站内共享（${sc} 位成员，且随上级共享）`
  if(sc>0)return l==='en'?`Shared in-site (${sc} member(s))`:l==='ja'?`サイト内共有中（${sc} 人）`:`已站内共享（${sc} 位成员）`
  if(inh)return t('随上级文件夹共享|Inherited from shared folder|親フォルダの共有を継承')
  return t('未站内共享|Not shared in-site|サイト内未共有')
 }
 const linkStatusText=(x:Entry,enriched?:Entry)=>{
  if(trash||(x.permission&&x.permission!=='owner')||Boolean(x.shareRootId))return ''
  if(!enriched)return detailLoadingKey===detailKey(x)?t('加载中…|Loading…|読み込み中…'):''
  if(typeof enriched.activeLinkCount!=='number')return ''
  const lc=Number(enriched.activeLinkCount||0),l=lang()
  if(lc>0)return l==='en'?`${lc} active share link(s)`:l==='ja'?`有効な共有リンク ${lc} 件`:`已有 ${lc} 个有效分享链接`
  return t('暂无有效分享链接|No active share links|有効な共有リンクなし')
 }
 const clearVanishedPinnedFocus=(targetId:string,goneByAccess:boolean)=>{
  if(pinnedFocus?.id!==targetId)return
  const wasFocused=focus?.id===targetId
  const hadPaneFocus=wasFocused&&!document.querySelector('dialog[open]')&&Boolean(document.activeElement&&pane.contains(document.activeElement))
  pinnedFocus=null
  if(!wasFocused)return
  focus=undefined
  if(!matchMedia('(min-width:1280px)').matches&&inspect){
   inspect=false
   inspectOpener=null
  }
  renderPane()
  announce(t(goneByAccess
   ?'此前查看的项目已不可访问或已移除，已清除其详情显示。|The previously inspected item is no longer accessible or was removed; details cleared.|以前表示していた項目はアクセスできなくなったか削除されたため、詳細表示を解除しました。'
   :'此前查看的项目已移出当前目录，已清除其详情显示。|The previously inspected item was moved out of this folder; details cleared.|以前表示していた項目はこのフォルダから移動されたため、詳細表示を解除しました。'))
  if(hadPaneFocus){
   if(!pane.hidden){
    ;(pane.querySelector<HTMLElement>('.end.icon')||filter)?.focus({preventScroll:true})
   }else if(visible.length){
    focusEntry(visible[0].id,'name',true)
   }else if(filter.isConnected){
    filter.focus({preventScroll:true})
   }
  }
 }
 const loadDetail=(x:Entry,background=false)=>{
  const key=detailKey(x)
  if(trash||detailLoadingKey===key||(!background&&detailCache.has(key)))return
  const targetId=x.id
  const gen=++detailGen
  detailCtrl?.abort()
  const ctrl=new AbortController()
  detailCtrl=ctrl
  detailLoadingKey=key
  const detailReq=api<Entry>(filePath(targetId),'GET',undefined,ctrl.signal)
  const verReq=x.kind==='file'?api<{items?:Data[]}>(filePath(targetId)+'/versions','GET',undefined,ctrl.signal):Promise.resolve<{items?:Data[]}|null>(null)
  const actReq=api<{items?:Data[];hasMore?:boolean}>('/changes'+query({fileId:targetId,limit:'5'}),'GET',undefined,ctrl.signal)
  void Promise.allSettled([detailReq,verReq,actReq]).then(([dRes,vRes,aRes])=>{
   if(isViewStale()||ctrl.signal.aborted||gen!==detailGen)return
   if(detailCtrl===ctrl)detailCtrl=null
   detailLoadingKey=''
   const live=items.find(y=>y.id===targetId)||filterExtra.find(y=>y.id===targetId)||(focus?.id===targetId?focus:undefined)
   if(!live||detailKey(live)!==key)return
   if(dRes.status==='rejected'&&dRes.reason instanceof ApiError&&(dRes.reason.status===403||dRes.reason.status===404)){
    detailCache.delete(key)
    clearVanishedPinnedFocus(targetId,true)
    scheduleSilentRefresh({reason:'revoke',resync:true,opaque:true,immediate:true})
    return
   }
   const prevBundle=background?detailCache.get(key):undefined
   const versionChanged=dRes.status==='fulfilled'&&typeof dRes.value.versionId==='string'&&dRes.value.versionId!==''&&dRes.value.versionId!==(live.versionId||'')
   const bundle:DetailBundle={fetchedAt:Date.now()}
   if(dRes.status==='fulfilled')bundle.detail=dRes.value
   else if(prevBundle?.detail)bundle.detail=prevBundle.detail
   if(live.kind==='file'){
    if(vRes.status==='fulfilled'&&vRes.value){
     bundle.versions=Array.isArray(vRes.value.items)?vRes.value.items:[]
    }else if(prevBundle?.versions&&!versionChanged){
     bundle.versions=prevBundle.versions
    }else{
     bundle.versionsErr=true
     if(vRes.status==='rejected')bundle.versionsErrMsg=message(vRes.reason)
    }
   }
   if(aRes.status==='fulfilled'&&aRes.value){
    bundle.activities=Array.isArray(aRes.value.items)?aRes.value.items:[]
    bundle.activitiesMore=Boolean(aRes.value.hasMore)
   }else if(prevBundle?.activities){
    bundle.activities=prevBundle.activities
    bundle.activitiesMore=prevBundle.activitiesMore
   }else{
    bundle.activitiesErr=true
   }
   let finalKey=key
   let listChanged=false
   let folderShareDrift=false
   if(dRes.status==='fulfilled'){
    const fresh=dRes.value
    if(pinnedFocus?.id===targetId&&(Boolean(fresh.deletedAt)||(fresh.parentId||'')!==parent||(!parent&&Boolean(fresh.shareRootId)))){
     detailCache.delete(key)
     clearVanishedPinnedFocus(targetId,false)
     return
    }
    if(pinnedFocus?.id===targetId&&typeof fresh.name==='string'&&fresh.name&&live.name!==fresh.name){
     live.name=fresh.name
    }
    if(live.kind==='file'){
     const freshUnavail=fresh.unavailable===true
     if(Boolean(live.unavailable)!==freshUnavail){
      live.unavailable=freshUnavail?true:undefined
      listChanged=true
     }
     if(typeof fresh.size==='number'&&live.size!==fresh.size){
      live.size=fresh.size
      listChanged=true
     }
     if(typeof fresh.hash==='string'&&fresh.hash!==live.hash){
      live.hash=fresh.hash
     }
    }
    if(typeof fresh.updatedAt==='string'&&fresh.updatedAt&&live.updatedAt!==fresh.updatedAt){
     live.updatedAt=fresh.updatedAt
     listChanged=true
    }
    if(typeof fresh.versionId==='string'&&fresh.versionId!==(live.versionId||'')){
     live.versionId=fresh.versionId
    }
    if(typeof fresh.permission==='string'&&fresh.permission&&(live.permission||'')!==fresh.permission){
     live.permission=fresh.permission
     listChanged=true
     if(home&&currentFolder?.shareRootId&&(live.shareRootId||'')===(currentFolder.shareRootId||'')&&currentFolder.permission!==fresh.permission)folderShareDrift=true
    }
    if(fresh.sharedWithMe===true||fresh.permission==='owner'){
     const nextShareRoot=typeof fresh.shareRootId==='string'&&fresh.shareRootId?fresh.shareRootId:undefined
     if((live.shareRootId||'')!==(nextShareRoot||'')){
      live.shareRootId=nextShareRoot
      listChanged=true
      if(home&&currentFolder?.shareRootId)folderShareDrift=true
     }
    }
    if(typeof fresh.shareId==='string'&&fresh.shareId&&(live.shareId||'')!==fresh.shareId){
     live.shareId=fresh.shareId
     listChanged=true
    }
    finalKey=detailKey(live)
    if(finalKey!==key)detailCache.delete(key)
   }
   const freshVerId=dRes.status==='fulfilled'&&typeof dRes.value.versionId==='string'?dRes.value.versionId:''
   const curVerRow=bundle.versions?.find(v=>v?.current)
   const curVerId=curVerRow?String(curVerRow.id||curVerRow.versionId||''):''
   const versionListMismatch=Boolean(live.kind==='file'&&freshVerId&&bundle.versions&&curVerId!==freshVerId)
   if(versionListMismatch)bundle.fetchedAt=0
   detailCache.set(finalKey,bundle)
   const needVersionReconcile=versionListMismatch&&detailMismatchRetryKey!==finalKey
   if(needVersionReconcile)detailMismatchRetryKey=finalKey
   else if(!versionListMismatch&&detailMismatchRetryKey===finalKey)detailMismatchRetryKey=''
   const scheduleVersionReconcile=()=>{
    if(!needVersionReconcile||isViewStale()||!inspect||pane.hidden||focus?.id!==targetId)return
    queueMicrotask(()=>{
     if(!isViewStale()&&inspect&&!pane.hidden&&focus?.id===targetId&&detailKey(focus)===finalKey){
      loadDetail(focus,true)
     }
    })
   }
   if(folderShareDrift){
    scheduleSilentRefresh({reason:'share',resync:true,opaque:true,immediate:true})
   }
   if(listChanged){
    const hadDlg=Boolean(document.querySelector('dialog[open]'))
    const act=document.activeElement instanceof HTMLElement?document.activeElement:null
    const actRow=!hadDlg&&act&&table.contains(act)?act.closest<HTMLElement>('.fileRow'):null
    const keepRowId=actRow?.dataset.entryId||''
    const keepRowKind:'name'|'check'|'more'=act?.matches('input[name="selected"]')?'check':act?.closest('[data-row-action]')?'more':'name'
    const st=area.scrollTop,sl=area.scrollLeft
    draw()
    area.scrollTop=st;area.scrollLeft=sl
    renderVirtualRows(true)
    if(keepRowId&&visible.some(y=>y.id===keepRowId))focusEntry(keepRowId,keepRowKind,true)
    scheduleVersionReconcile()
    return
   }
   if(inspect&&!pane.hidden&&focus?.id===targetId&&detailKey(focus)===finalKey)renderPane()
   scheduleVersionReconcile()
  })
 }
 const shareScopeText=(scope:'root'|'inherited')=>t(scope==='root'
  ?'直接共享给我的文件夹|Directly shared with me|自分に直接共有されたフォルダ'
  :'继承自上级共享文件夹|Inherited from shared folder|親の共有フォルダから継承')
 const shareAccessNotice=(perm:string)=>perm==='read'
  ?'只读权限：仅可查看、预览、下载或复制到个人空间，不能修改、删除、分享或管理成员；不占您的个人配额，归属文件夹所有者。|Read-only: you can view, preview, download, or copy to your own space; editing, deleting, sharing, and managing members are disabled. Does not use your personal quota (counted toward the folder owner).|読み取り専用：閲覧・プレビュー・ダウンロード・自分の領域へのコピーのみ可能で、変更・削除・共有・メンバー管理はできません。ご自身の容量は消費せず、フォルダ所有者に計上されます。'
  :'读写权限：可在当前共享目录内新建、上传、编辑并还原本人删除项，不能移出共享根、分享或创建链接；在此上传计入文件夹所有者配额。|Read & write: you can create, upload, edit, and restore items you deleted within this shared folder, but cannot move items out, share, or create links. Uploads count toward the folder owner’s quota.|読み書き可能：この共有フォルダ内で作成・アップロード・編集および自分が削除した項目の復元が可能ですが、共有外への移動・共有・リンク作成はできません。アップロードはフォルダ所有者の容量に計上されます。'
 const buildShareInfoSection=(opts:{ownerName?:string;permission:string;scope:'root'|'inherited';sharedAt?:string;shareNote?:string;loading?:boolean;onLeave?:()=>void})=>{
  const infoFacts:Data={
   ownerName:opts.ownerName||null,
   permission:permLabel(opts.permission||'read'),
   shareScope:shareScopeText(opts.scope),
   sharedAt:opts.sharedAt||null
  }
  const kids:Child[]=[
   row(h('strong','',t('共享信息|Share info|共有情報')),h('span','detailBadge end',permLabel(opts.permission||'read'))),
   facts(infoFacts)
  ]
  if(opts.loading&&!opts.ownerName&&!opts.sharedAt){
   kids.push(hint('正在加载共享信息…|Loading share details…|共有情報を読み込み中…'))
  }
  const cleanNote=String(opts.shareNote||'').trim()
  if(cleanNote){
   const noteEl=h('p','shareNoteBox wrap')
   noteEl.append(h('strong','',t('附言：|Note: |メモ：')),document.createTextNode(cleanNote))
   kids.push(noteEl)
  }
  kids.push(hint(shareAccessNotice(opts.permission||'read')))
  if(opts.onLeave){
   kids.push(row(btn(leaveShareLabel,opts.onLeave,'danger')))
  }
  return h('section','stack detailSection',...kids)
 }
 function openInspector(opener:HTMLElement|null,forceFocus=false){
  inspectOpener=opener
  inspect=true
  draw()
  if(forceFocus||!matchMedia('(min-width:1280px)').matches){
   queueMicrotask(()=>{if(!isViewStale()&&!pane.hidden&&!document.querySelector('dialog[open]'))pane.querySelector<HTMLElement>('.end.icon')?.focus({preventScroll:true})})
  }
 }
 function closeInspector(){
  const backEl=inspectOpener
  inspectOpener=null
  inspect=false
  if(pinnedFocus&&focus?.id===pinnedFocus.id&&!visible.some(y=>y.id===pinnedFocus!.id)){
   pinnedFocus=null
   focus=undefined
  }
  draw()
  if(backEl&&backEl===inspectBtn&&backEl.isConnected){backEl.focus({preventScroll:true});return}
  if(focus&&visible.some(y=>y.id===focus!.id)){focusEntry(focus.id,'name',true);return}
  if(backEl?.isConnected){backEl.focus({preventScroll:true});return}
  if(inspectBtn.isConnected){inspectBtn.focus({preventScroll:true});return}
  if(filter.isConnected)filter.focus({preventScroll:true})
 }
 function renderPane(){
  const target=focus
  pane.hidden=!inspect
  inspectBtn.setAttribute('aria-expanded',String(inspect))
  if(!inspect){
   abortDetailFetch()
   pane.dataset.entryId=''
   return
  }
  if(!target){
   abortDetailFetch()
   pane.dataset.entryId=''
   const closeBtn=btn('×',()=>closeInspector(),'end icon',closeText)
   if(home&&currentFolder?.shareRootId){
    const cf=currentFolder
    const isRootDir=cf.id===cf.shareRootId
    const folderEntry:Entry={id:cf.id,name:cf.name,kind:'folder',size:0,updatedAt:'',permission:cf.permission,shareRootId:cf.shareRootId}
    const shareSec=buildShareInfoSection({
     ownerName:cf.ownerName,
     permission:cf.permission||'read',
     scope:isRootDir?'root':'inherited',
     sharedAt:cf.sharedAt,
     shareNote:cf.shareNote,
     onLeave:cf.shareId?()=>leaveCurrentShare(cf):undefined
    })
    pane.replaceChildren(
     row(title(detail),closeBtn),
     h('div','sample',icon(folderEntry)),
     h('h3','wrap',cf.name),
     shareSec,
     hint('当前显示所打开共享文件夹的共享信息；选择列表中任意项目可查看该项目详情。|Showing share info for the current shared folder. Select any item in the list to view its details.|現在開いている共有フォルダの共有情報を表示しています。一覧の項目を選択すると詳細を表示します。')
    )
    return
   }
   pane.replaceChildren(row(title(detail),closeBtn),hint('选择一个项目查看详情|Select an item to see details|項目を選択してください'))
   return
  }
  const prevScroll=pane.scrollTop
  const prevPaneEntryId=pane.dataset.entryId||''
  const hadDialog=Boolean(document.querySelector('dialog[open]'))
  const activeInPane=!hadDialog&&document.activeElement instanceof HTMLElement&&pane.contains(document.activeElement)?document.activeElement:null
  const prevPaneFocusKey=activeInPane?.dataset.paneFocus||''
  const prevPaneRetryKey=activeInPane?.dataset.paneRetry||''
  const prevPaneSection=activeInPane?.closest<HTMLElement>('[data-pane-section]')?.dataset.paneSection||''
  const prevPaneClose=Boolean(activeInPane?.classList.contains('end')&&activeInPane?.classList.contains('icon'))
  const prevPaneAria=activeInPane?.getAttribute('aria-label')||''
  const prevPaneText=activeInPane?.textContent||''
  const key=detailKey(target)
  if(trash||(detailLoadingKey&&detailLoadingKey!==key))abortDetailFetch()
  const bundle=detailCache.get(key)
  const enriched=bundle?.detail
  const isLoading=!trash&&!bundle
  if(isLoading&&detailLoadingKey!==key)loadDetail(target)
  const loc=resolvedLocation(target,enriched)
  const shareTxt=shareStatusText(target,enriched)
  const linkTxt=linkStatusText(target,enriched)
  const hashVal=target.kind==='file'?String((enriched?.hash??target.hash)||'').trim():''
  const isSharedTarget=Boolean(enriched?.sharedWithMe||isSharedEntry(target))
  const sameCurrentShare=Boolean(currentFolder?.shareRootId&&target.shareRootId&&currentFolder.shareRootId===target.shareRootId)
  const shOwner=isSharedTarget?(enriched?(enriched.ownerName||''):(target.ownerName||(sameCurrentShare?currentFolder?.ownerName:''))):''
  const shAt=isSharedTarget?(enriched?(enriched.sharedAt||''):(target.sharedAt||(sameCurrentShare?currentFolder?.sharedAt:''))):''
  const shNote=isSharedTarget?(enriched?(enriched.shareNote||''):(target.shareNote||(sameCurrentShare?currentFolder?.shareNote:''))):''
  const shScope:'root'|'inherited'=enriched?.shareScope==='root'||enriched?.shareScope==='inherited'?enriched.shareScope:(isSharedRoot(target)?'root':'inherited')
  const paneFacts:Data={
   itemType:t(kindLabels[category(target)]||category(target)),
   size:target.kind==='file'?(typeof enriched?.size==='number'?enriched.size:target.size):null,
   location:!trash&&loc?loc:null,
   originalLocation:trash&&loc?loc:null,
   createdAt:enriched?.createdAt||target.createdAt||null,
   createdByName:enriched?.createdByName||null,
   updatedAt:enriched?.updatedAt||target.updatedAt||null,
   updatedByName:enriched?.updatedByName||null,
   deletedAt:trash&&target.deletedAt?target.deletedAt:null,
   remainingDays:trash?(trashRemainingLabel(target)||null):null,
   deletedByName:trash?trashDeleterDetail(target):null,
   permission:permLabel(enriched?.permission||target.permission),
   shareStatus:shareTxt||null,
   linkStatus:linkTxt||null
  }
  const hashBlock=hashVal?(()=>{
   const cpHashBtn:HTMLButtonElement=btn('复制|Copy|コピー',()=>copyStrict(hashVal,'已复制 SHA-256|SHA-256 copied|SHA-256 をコピーしました',false,()=>{if(cpHashBtn.isConnected)cpHashBtn.focus({preventScroll:true})}),'outline end','复制文件 SHA-256 哈希|Copy file SHA-256 hash|ファイルの SHA-256 ハッシュをコピー')
   return h('div','stack hashBox',
    row(h('small','muted','SHA-256'),cpHashBtn),
    h('code','hashCode',hashVal)
   )
  })():null
  const reloadPane=(sec?:'versions'|'activities')=>{
   pendingPaneRetry=sec?{section:sec,key}:null
   detailCache.delete(key)
   abortDetailFetch()
   loadDetail(target)
   renderPane()
  }
  const extraSections:HTMLElement[]=[]
  if(!trash&&isSharedTarget){
   extraSections.push(buildShareInfoSection({
    ownerName:shOwner,
    permission:String(enriched?.permission||target.permission||'read'),
    scope:shScope,
    sharedAt:shAt,
    shareNote:shNote,
    loading:isLoading
   }))
  }
  if(!trash&&target.kind==='file'){
   const mFacts=mediaInfoFacts(enriched?.mediaInfo)
   if(mFacts){
    extraSections.push(h('section','stack detailSection',
     row(h('strong','',t('媒体信息|Media info|メディア情報'))),
     facts(mFacts)
    ))
   }
  }
  if(!trash&&target.kind==='file'){
   const verList=bundle?.versions
   const verCount=verList?` (${verList.length})`:''
   const allVerBtn=btn('查看全部|View all|すべて表示',()=>versions(target,allVerBtn,()=>onVersionsUpdated(target.id),()=>focusInspectorAnchor('versions',target.id),signal),'outline end')
   allVerBtn.dataset.paneFocus='versions'
   const verHead=row(h('strong','',t(labels.versions)+verCount),allVerBtn)
   const verBody=h('div','stack detailList')
   if(isLoading){
    verBody.append(hint('加载中…|Loading…|読み込み中…'))
   }else if(bundle?.versionsErr){
    const errText=bundle.versionsErrMsg
     ?`${t('未能加载版本列表|Could not load versions|バージョン一覧を読み込めませんでした')}：${bundle.versionsErrMsg}`
     :t('未能加载版本列表|Could not load versions|バージョン一覧を読み込めませんでした')
    const verErr=h('p','error wrap',errText)
    verErr.role='alert'
    const verRetry=btn(retry,()=>reloadPane('versions'),'outline')
    verRetry.dataset.paneRetry='versions'
    verBody.append(row(verErr,verRetry))
   }else if(!verList?.length){
    verBody.append(hint(empty))
   }else{
    const canWriteVer=(enriched?.permission||target.permission)!=='read'
    const targetSnap={...target,name:enriched?.name||target.name,permission:enriched?.permission||target.permission}
    const baseVerPath=filePath(targetSnap.id)+'/versions'
    const curVer=verList.find(item=>item.current)
    for(let idx=0;idx<Math.min(verList.length,3);idx++){
     const v=verList[idx]
     const vNum=verList.length-idx
     const vKey=String(v.id||v.versionId||'').trim()
     const vAuthor=String(v.authorName||v.author||'')
     const when=v.createdAt?date(String(v.createdAt)):''
     const vLabel=`#${vNum}${when?' · '+when:''}`
     const cmp=versionCompareSummary(v,curVer)
     const metaText=[`#${vNum}`,size(typeof v.size==='number'?v.size:undefined),vAuthor,when].filter(Boolean).join(' · ')
     const verUnavail=v.unavailable===true
     const verMissingKey=!vKey
     const verSize=typeof v.size==='number'&&Number.isFinite(v.size)?v.size:targetSnap.size
     const prevBtn:HTMLButtonElement=btn('预览|Preview|プレビュー',()=>{
      if(!vKey)return
      openPreview({...targetSnap,size:verSize,previewVersion:vKey,previewVersionIsHistorical:!v.current,previewVersionLabel:vLabel},[],()=>focusInspectorAnchor('versions',targetSnap.id,vKey),undefined,{
       signal,
       opener:prevBtn,
       isStillValid:()=>!isViewStale()&&!document.querySelector('dialog[open]')&&inspect&&!pane.hidden&&focus?.id===targetSnap.id
      })
     },'outline')
     prevBtn.dataset.verPreview=vKey
     prevBtn.setAttribute('aria-label',`${t('预览|Preview|プレビュー')} ${vLabel}`)
     const dlBtn=btn(downloadText,()=>{if(vKey)download(content(targetSnap,'download')+query({versionId:vKey}),targetSnap.name)},'outline')
     dlBtn.setAttribute('aria-label',`${t(downloadText)} ${vLabel}`)
     if(verUnavail||verMissingKey){
      prevBtn.disabled=true;prevBtn.setAttribute('aria-disabled','true');if(verUnavail)prevBtn.title=t(unavailToast)
      dlBtn.disabled=true;dlBtn.setAttribute('aria-disabled','true');if(verUnavail)dlBtn.title=t(unavailToast)
     }
     const vActs:HTMLButtonElement[]=[prevBtn,dlBtn]
     if(canWriteVer&&!v.current&&vKey){
      const rstBtn:HTMLButtonElement=btn(restore,()=>{
       if(guardUnreliableList())return
       confirmVersionRestore({
       fileId:targetSnap.id,
       fileName:targetSnap.name,
       versionId:vKey,
       vNum,
       when,
       verSize:typeof v.size==='number'&&Number.isFinite(v.size)?v.size:undefined,
       verHash:v.hash?String(v.hash):undefined,
       opener:rstBtn,
       signal,
       onRefresh:()=>{if(!signal.aborted)onVersionsUpdated(targetSnap.id)},
       onSuccess:()=>{
        if(signal.aborted)return
        onVersionsUpdated(targetSnap.id)
        toast(versionRestoredToast(vNum))
       },
       onAfterDoneFocus:()=>{
        if(!signal.aborted&&!document.querySelector('dialog[open]')&&focus?.id===targetSnap.id){
         focusInspectorAnchor('versions',targetSnap.id)
        }
       },
       onCancelFallbackFocus:()=>{
        if(!signal.aborted&&!document.querySelector('dialog[open]')&&focus?.id===targetSnap.id){
         focusInspectorAnchor('versions',targetSnap.id,vKey)
        }
       }
      })},'outline')
      rstBtn.setAttribute('aria-label',`${t(restore)} ${vLabel}`)
      const delBtn=btn(remove,()=>{if(guardUnreliableList())return;ask(remove,versionDeletePrompt(targetSnap.name,vNum,when,typeof v.size==='number'?v.size:undefined),async()=>{await del(baseVerPath+'/'+id(vKey));notifySpaceAndFilesChanged('version');if(!signal.aborted){onVersionsUpdated(targetSnap.id);toast(versionDeletedToast(vNum))}},()=>focusInspectorAnchor('versions',targetSnap.id))},'danger')
      delBtn.setAttribute('aria-label',`${t(remove)} ${vLabel}`)
      vActs.push(rstBtn,delBtn)
     }
     verBody.append(h('div','stack detailSubItem',
      row(v.current?h('span','detailBadge',t('当前|Current|現在')):null,verUnavail?h('span','stateTag bad poolTag','! '+t(unavailLabel)):null,h('small','muted wrap',metaText)),
      cmp?h('small','muted wrap',cmp):null,
      row(...vActs)
     ))
    }
   }
   const verSec=h('section','stack detailSection',verHead,verBody)
   verSec.dataset.paneSection='versions'
   extraSections.push(verSec)
  }
  if(!trash){
   const actList=bundle?.activities
   const allActBtn=btn('查看全部|View all|すべて表示',()=>openActivity(target,allActBtn,()=>focusInspectorAnchor('activities',target.id),signal),'outline end')
   allActBtn.dataset.paneFocus='activities'
   const actHead=row(h('strong','',t('最近活动|Recent activity|最近のアクティビティ')),allActBtn)
   const actBody=h('div','stack detailList')
   if(isLoading){
    actBody.append(hint('加载中…|Loading…|読み込み中…'))
   }else if(bundle?.activitiesErr){
    const actErr=h('p','error wrap',t('未能加载最近活动|Could not load recent activity|最近のアクティビティを読み込めませんでした'))
    actErr.role='alert'
    const actRetry=btn(retry,()=>reloadPane('activities'),'outline')
    actRetry.dataset.paneRetry='activities'
    actBody.append(row(actErr,actRetry))
   }else if(!actList?.length){
    actBody.append(hint(empty))
   }else{
    for(const a of actList.slice(0,5)){
     const who=String(a.actorName||a.actor||'')
     const sub=[who,date(String(a.createdAt||''))].filter(Boolean).join(' · ')
     actBody.append(h('div','stack detailSubItem',
      h('span','wrap',statusName(String(a.action||''))),
      h('small','muted wrap',sub)
     ))
    }
   }
   const actSec=h('section','stack detailSection',actHead,actBody)
   actSec.dataset.paneSection='activities'
   extraSections.push(actSec)
  }
  const targetUnavailable=!trash&&target.kind==='file'&&(enriched?enriched.unavailable===true:target.unavailable===true)
  const effectivePerm=enriched?.permission||target.permission
  const effectiveShareRoot=enriched&&(enriched.sharedWithMe===true||enriched.permission==='owner')?(enriched.shareRootId||undefined):target.shareRootId
  const effectiveShareId=enriched?.shareId||target.shareId
  const effectiveTarget=(
   (target.kind==='file'&&Boolean(target.unavailable)!==targetUnavailable)
   ||(target.permission||'')!==(effectivePerm||'')
   ||(target.shareRootId||'')!==(effectiveShareRoot||'')
   ||(target.shareId||'')!==(effectiveShareId||'')
  )?{...target,unavailable:target.kind==='file'?targetUnavailable:target.unavailable,permission:effectivePerm,shareRootId:effectiveShareRoot,shareId:effectiveShareId}:target
  const paneUnavailAlert=targetUnavailable?(()=>{
   const box=h('div','error snapAlert stack')
   const msg=h('p','wrap',t(unavailDetailText))
   msg.role='alert'
   const refBtn=btn('刷新状态|Refresh status|状態を更新',()=>reloadPane(),'outline')
   refBtn.dataset.paneFocus='unavailRefresh'
   box.append(msg,row(refBtn))
   return box
  })():null
  const isOffPagePinned=Boolean(home&&!trash&&pinnedFocus&&target.id===pinnedFocus.id&&!visible.some(y=>y.id===target.id))
  const paneOffPageNotice=isOffPagePinned?(()=>{
   const l=lang()
   const noteTxt=l==='en'
    ?`This item is on a later page of this folder (beyond the ${items.length} loaded item(s)); current sort and selection are unchanged.`
    :l==='ja'
     ?`この項目は後続ページにあります（読み込み済み ${items.length} 件の範囲外）。並び順と選択は保持されています。`
     :`此项目位于当前目录的后续分页中（未在当前已加载的 ${items.length} 项内），已保留原排序与选区。`
   const openBtn=btn('打开|Open|開く',()=>{
    if(effectiveTarget.kind==='folder'){openFolder(effectiveTarget.id);return}
    if(targetUnavailable){toast(t(unavailToast),true);return}
    openPreview(effectiveTarget,[effectiveTarget],lastEntry=>{
     if(isViewStale()||document.querySelector('dialog[open]'))return
     const live=visible.find(y=>y.id===lastEntry.id)
     if(live){
      if(pinnedFocus&&pinnedFocus.id===live.id)pinnedFocus=null
      focus=live;anchor=Math.max(0,visible.indexOf(live));draw()
      if(!matchMedia('(min-width:1280px)').matches&&inspect&&!pane.hidden){
       ;(pane.querySelector<HTMLElement>('.end.icon')||filter)?.focus({preventScroll:true})
      }else{
       focusEntry(live.id,'name',true)
       entryRow(live.id)?.scrollIntoView({block:'nearest'})
      }
      return
     }
     if(inspect&&!pane.hidden&&focus?.id===lastEntry.id){
      const offBtn=pane.querySelector<HTMLButtonElement>('[data-pane-focus="offPageOpen"]')
      const targetBtn=(offBtn&&!offBtn.disabled?offBtn:null)||pane.querySelector<HTMLElement>('[data-pane-focus="unavailRefresh"]')||pane.querySelector<HTMLElement>('.end.icon')
      if(targetBtn){targetBtn.focus({preventScroll:true});return}
     }
     if(inspect&&!pane.hidden){
      ;(pane.querySelector<HTMLElement>('.end.icon')||filter)?.focus({preventScroll:true})
      return
     }
     focusAfterListAction()
    },undefined,{signal,isStillValid:()=>!isViewStale()&&!document.querySelector('dialog[open]')})
   },'primary',targetUnavailable?unavailToast:'')
   openBtn.dataset.paneFocus='offPageOpen'
   if(targetUnavailable){openBtn.disabled=true;openBtn.setAttribute('aria-disabled','true')}
   const ops:Child[]=[openBtn]
   if(!filter.value.trim()&&filterByteLen(effectiveTarget.name)<=FOLDER_FILTER_MAX_BYTES){
    const locateBtn=btn('筛选定位列表行|Locate in list via filter|絞り込みで一覧表示',()=>{
     if(!matchMedia('(min-width:1280px)').matches){inspect=false;inspectOpener=null}
     filter.value=effectiveTarget.name
     applyFilterFn?.()
    },'outline')
    locateBtn.dataset.paneFocus='offPageFilter'
    ops.push(locateBtn)
   }
   const box=h('div','envNotice stack',h('p','wrap',noteTxt),row(...ops))
   box.setAttribute('role','status')
   return box
  })():null
  pane.replaceChildren(
   row(title(detail),btn('×',()=>closeInspector(),'end icon',closeText)),
   h('div','sample',icon(target)),
   h('h3','wrap',target.name),
   ...(paneOffPageNotice?[paneOffPageNotice]:[]),
   ...(paneUnavailAlert?[paneUnavailAlert]:[]),
   row(...actions([effectiveTarget])),
   facts(paneFacts),
   ...(hashBlock?[hashBlock]:[]),
   ...extraSections
  )
  pane.dataset.entryId=target.id
  pane.scrollTop=prevPaneEntryId===target.id?prevScroll:0
  if(pendingPaneRetry&&pendingPaneRetry.key!==key)pendingPaneRetry=null
  if(!hadDialog){
   if(pendingPaneRetry&&pendingPaneRetry.key===key&&!isLoading){
    const sec=pendingPaneRetry.section
    pendingPaneRetry=null
    const targetEl=pane.querySelector<HTMLElement>(`[data-pane-retry="${sec}"]`)||pane.querySelector<HTMLElement>(`[data-pane-focus="${sec}"]`)||pane.querySelector<HTMLElement>('.end.icon')
    targetEl?.focus({preventScroll:true})
   }else if(activeInPane){
    if(prevPaneEntryId===target.id){
     const targetEl=(prevPaneFocusKey?pane.querySelector<HTMLElement>(`[data-pane-focus="${prevPaneFocusKey}"]`):null)
      ||(prevPaneRetryKey?(pane.querySelector<HTMLElement>(`[data-pane-retry="${prevPaneRetryKey}"]`)||pane.querySelector<HTMLElement>(`[data-pane-focus="${prevPaneRetryKey}"]`)):null)
      ||(prevPaneClose?pane.querySelector<HTMLElement>('.end.icon'):null)
      ||(prevPaneAria?(Array.from(pane.querySelectorAll<HTMLElement>('button,a')).find(b=>b.getAttribute('aria-label')===prevPaneAria)||(prevPaneSection?pane.querySelector<HTMLElement>(`[data-pane-focus="${prevPaneSection}"]`):null)):null)
      ||(!prevPaneAria&&prevPaneText?Array.from(pane.querySelectorAll<HTMLElement>('button,a')).find(b=>b.textContent===prevPaneText):null)
      ||pane.querySelector<HTMLElement>('.end.icon')
     targetEl?.focus({preventScroll:true})
    }else{
     pane.querySelector<HTMLElement>('.end.icon')?.focus({preventScroll:true})
    }
   }
  }
 }
 let renderState:{shown:string[];selecting:boolean;target:Entry|undefined;heading:HTMLElement|null}={shown:[],selecting:false,target:undefined,heading:null}
 const getVirtualMetrics=()=>{
  const mob=isMobile()
  const w=table.clientWidth||area.clientWidth||760
  if(grid){
   const gap=mob?8:14
   const cols=mob?(matchMedia('(max-width:359px)').matches?1:2):Math.max(1,Math.floor((w+14)/204))
   const rowStride=measuredGridRowH>60?measuredGridRowH:(mob?168:214)
   return {cols,gap,rowStride}
  }
  const rowStride=measuredListRowH>40?measuredListRowH:((mob||w<800)?64:56)
  return {cols:1,gap:0,rowStride}
 }
 // The workspace stays below the header and notices. Only the scrollport extends above it.
 const coveredHeight=()=>Math.max(0,area.offsetHeight-wrap.clientHeight)
 const visibleHeight=(fallback=640)=>Math.max(0,area.clientHeight-coveredHeight())||fallback
 const computeVirtualWindow=()=>{
  const {cols,gap,rowStride}=getVirtualMetrics()
  const totalRows=Math.ceil(visible.length/cols)
  const smallCap=grid?48:60
  if(visible.length<=smallCap){
   return {startRow:0,endRow:totalRows,startIdx:0,endIdx:visible.length,cols,gap,rowStride,totalRows}
  }
  const viewTop=Math.max(0,area.scrollTop-table.offsetTop)
  const viewH=visibleHeight()
  const overscan=grid?4:8
  const startRow=Math.max(0,Math.floor((viewTop-coveredHeight())/rowStride)-overscan)
  const endRow=Math.min(totalRows,Math.ceil((viewTop+viewH)/rowStride)+overscan)
  return {startRow,endRow,startIdx:startRow*cols,endIdx:Math.min(visible.length,endRow*cols),cols,gap,rowStride,totalRows}
 }
 scrollIntoViewFn=(idx:number)=>{
  const {cols,rowStride}=getVirtualMetrics()
  const targetRow=Math.floor(idx/cols)
  const targetTop=table.offsetTop+targetRow*rowStride
  const viewH=visibleHeight(480)
  area.scrollTop=Math.max(0,targetTop-Math.floor(viewH/3))
 }
 const column=(k:string,x:Entry)=>k==='size'?x.kind==='folder'?'—':size(x.size):k==='updatedAt'||k==='deletedAt'?date(x.deletedAt||x.updatedAt):k==='remainingDays'?(trashRemainingLabel(x)||'—'):k==='createdAt'?date(x.createdAt):k==='sharedAt'?date(x.sharedAt||x.updatedAt):k==='location'||k==='originalLocation'?(resolvedLocation(x)||'—'):k==='createdByName'?(x.createdByName||'—'):k==='updatedByName'?(x.updatedByName||'—'):k==='ownerName'?(x.ownerName||'—'):k==='deletedByName'?(trashDeleterPhrase(x)||(x.deletedBySelf&&x.deletedByName?t('我|Me|自分'):'—')):k==='permission'?permLabel(x.permission):t(kindLabels[category(x)]||category(x))
 const renderCol=(k:string,x:Entry)=>{
  if(k==='deletedByName'){
   const phrase=trashDeleterPhrase(x)
   if(phrase){
    const tag=h('span','sharedMark trashDeleterTag',phrase)
    tag.title=phrase
    return h('span','desktop ellipsis',tag)
   }
   const txt=x.deletedBySelf&&x.deletedByName?t('我|Me|自分'):'—'
   const cell=h('span','desktop muted ellipsis',txt)
   if(x.deletedBySelf&&x.deletedByName)cell.title=String(x.deletedByName)
   return cell
  }
  const txt=column(k,x)
  const cell=h('span','desktop muted ellipsis',txt)
  if((k==='location'||k==='originalLocation'||k==='remainingDays'||k==='createdByName'||k==='updatedByName'||k==='ownerName')&&txt&&txt!=='—')cell.title=txt
  return cell
 }
 const sharedMarkBadge=(x:Entry)=>{
  if(trash||x.kind!=='folder'||(x.permission&&x.permission!=='owner')||typeof x.shareCount!=='number'||x.shareCount<=0)return null
  const n=x.shareCount,l=lang()
  const shortTxt=l==='en'?`⇄ Shared · ${n}`:l==='ja'?`⇄ 共有 · ${n}`:`⇄ 共享 · ${n}`
  const fullTxt=l==='en'?`Shared in-site with ${n} member(s)`:l==='ja'?`${n} 人のユーザーとサイト内共有中`:`已站内共享给 ${n} 位成员`
  const badge=h('span','sharedMark')
  badge.title=fullTxt
  const vis=h('span','',shortTxt);vis.setAttribute('aria-hidden','true')
  const sr=h('span','srOnly',fullTxt)
  badge.append(vis,sr)
  return badge
 }
 let activeDrag:{token:string;parent:string;entries:Entry[];openerId:string}|null=null
 let activeDropRow:HTMLElement|null=null
 const setDropRow=(rowEl:HTMLElement|null,blocked=false)=>{
  if(activeDropRow&&activeDropRow!==rowEl){
   activeDropRow.classList.remove('dropTarget','dropBlocked')
  }
  activeDropRow=rowEl
  if(rowEl){
   rowEl.classList.toggle('dropTarget',!blocked)
   rowEl.classList.toggle('dropBlocked',blocked)
  }
 }
 let dragTokenSeq=0
 window.addEventListener('dragend',()=>{activeDrag=null;area.classList.remove('drop');setDropRow(null)},{signal})
 signal.addEventListener('abort',()=>{activeDrag=null;setDropRow(null)})
 const dragSameScope=(list:Entry[],target:Entry)=>list.every(y=>(y.shareRootId||'')===(target.shareRootId||'')&&(y.ownerId||'')===(target.ownerId||''))
 const confirmDragMove=(dragEntries:Entry[],targetFolder:Entry,openerId:string)=>{
  if(signal.aborted||moveOpInFlight||document.querySelector('dialog[open]'))return
  const snapDragged=snapshotEntries(dragEntries)
  if(!snapDragged.length)return
  const targetSnap={...targetFolder}
  const targetPathLabel=folderDropTargetLabel(targetSnap)||targetSnap.name
  const ctx=makeMutCtx()
  const l=lang()
  const desc=describeEntries(snapDragged)
  const promptText=l==='en'
   ?`Move ${desc} into "${targetPathLabel}"? (Same-name items will be auto-renamed to keep both.)`
   :l==='ja'
    ?`${desc} を「${targetPathLabel}」へ移動しますか？（同名項目は自動改名して両方保持されます。）`
    :`将 ${desc} 移动至「${targetPathLabel}」？（同名项目将自动改名以保留两份。）`
  const statusEl=h('p','muted wrap')
  statusEl.setAttribute('role','status')
  statusEl.hidden=true
  let confirmed=false,submitting=false,submittedOnce=false,authExpired=false
  let openResult:(()=>void)|null=null
  let fallbackPostClose:(()=>void)|null=null
  let postCloseFn:(()=>void)|null=null
  let postCloseRetained:string[]=[],postCloseRemoved:string[]=[]
  let headerCloseBtn:HTMLButtonElement|null=null
  const cancelBtn=btn('取消|Cancel|キャンセル',()=>{if(!submitting&&d.open)d.close()},'outline')
  const confirmBtn=btn(move,async()=>{
   if(submitting||submittedOnce||moveOpInFlight||signal.aborted||!d.open)return
   if(isReadOnlyDir()){
    if(d.open)d.close()
    toast(t(readOnlyDirText),true)
    return
   }
   if(skewUnreliable){
    if(d.open)d.close()
    guardUnreliableList()
    return
   }
   const livePool=filterExtra.length?[...items,...filterExtra]:items
   const liveTargetNow=livePool.find(y=>y.id===targetSnap.id)
   if(!liveTargetNow||liveTargetNow.kind!=='folder'){
    if(d.open)d.close()
    toast(t('目标文件夹已不存在或已变更，已取消移动；请刷新核实。|Target folder no longer exists or changed; move cancelled. Refresh to verify.|移動先フォルダが存在しないか変更されたため移動を中止しました。更新して確認してください。'),true)
    return
   }
   if(liveTargetNow.permission==='read'){
    if(d.open)d.close()
    toast(t(readOnlyDirText),true)
    return
   }
   if(!dragSameScope(snapDragged,liveTargetNow)){
    if(d.open)d.close()
    toast(t('目标文件夹所属范围已变化，为避免跨范围误移动已取消操作，请刷新核实。|The target folder scope changed; move was cancelled to prevent a cross-scope move. Refresh to verify.|移動先フォルダの範囲が変更されたため、誤移動防止のため中止しました。更新して確認してください。'),true)
    return
   }
   submitting=true
   submittedOnce=true
   confirmBtn.disabled=true
   cancelBtn.disabled=true
   if(headerCloseBtn)headerCloseBtn.disabled=true
   statusEl.textContent=t('正在移动，请稍候…|Moving, please wait…|移動しています。しばらくお待ちください…')
   statusEl.hidden=false
   let outcome:MoveItemsOutcome={}
   try{
    outcome=await moveItems(snapDragged,liveTargetNow.id,liveTargetNow.name,'rename',ctx)
   }finally{
    submitting=false
    statusEl.hidden=true
    if(d.open){
     cancelBtn.disabled=false
     if(headerCloseBtn)headerCloseBtn.disabled=false
     if(submittedOnce)confirmBtn.disabled=true
    }
   }
   if(outcome.busy){
    submittedOnce=false
    if(d.open)confirmBtn.disabled=false
    return
   }
   if(outcome.authExpired){
    authExpired=true
    if(d.open)d.close()
    return
   }
   postCloseRetained=outcome.retainedIds||[]
   postCloseRemoved=outcome.removedIds||[]
   openResult=outcome.openResult||null
   fallbackPostClose=outcome.fallbackPostClose||null
   postCloseFn=outcome.postClose||null
   confirmed=true
   if(d.open){
    d.close()
   }else if(openResult){
    const fb=fallbackPostClose
    openResult=null;fallbackPostClose=null;postCloseFn=null
    fb?.()
   }else if(postCloseFn){
    const pc=postCloseFn
    postCloseFn=null
    pc()
   }
  },'primary')
  const d=modal(move,h('p','wrap',promptText),statusEl,row(cancelBtn,confirmBtn))
  headerCloseBtn=d.querySelector<HTMLButtonElement>('.end.icon')
  d.dataset.customFocus='1'
  d.addEventListener('cancel',e=>{if(submitting)e.preventDefault()})
  const closeOnAbort=()=>{if(d.open)d.close()}
  signal.addEventListener('abort',closeOnAbort,{once:true})
  d.addEventListener('close',()=>{
   signal.removeEventListener('abort',closeOnAbort)
   if(signal.aborted||authExpired){
    if(!authExpired){
     if(openResult)fallbackPostClose?.()
     else postCloseFn?.()
    }
    openResult=null;fallbackPostClose=null;postCloseFn=null
    return
   }
   if(document.querySelector('dialog[open]')){
    if(openResult)fallbackPostClose?.()
    else postCloseFn?.()
    openResult=null;fallbackPostClose=null;postCloseFn=null
    return
   }
   if(confirmed&&openResult){
    const fn=openResult,fb=fallbackPostClose
    openResult=null;fallbackPostClose=null;postCloseFn=null
    if(!ctx.isStaleView?.())fn()
    else fb?.()
    return
   }
   if(confirmed){
    focusAfterTrashBatch(postCloseRetained,postCloseRemoved,ctx)
    const pc=postCloseFn
    postCloseFn=null
    pc?.()
    return
   }
   const liveOpener=openerId?visible.find(y=>y.id===openerId):undefined
   if(liveOpener){focus=liveOpener;anchor=visible.indexOf(liveOpener);draw();focusEntry(liveOpener.id,'name',true);return}
   const liveTargetRow=targetSnap.id?visible.find(y=>y.id===targetSnap.id):undefined
   if(liveTargetRow){focus=liveTargetRow;anchor=visible.indexOf(liveTargetRow);draw();focusEntry(liveTargetRow.id,'name',true);return}
   if(!ctx.isStaleView?.())focusAfterListAction()
  },{once:true})
  confirmBtn.focus({preventScroll:true})
 }
 const buildEntryRow=(x:Entry,i:number,shown:string[],selecting:boolean,target:Entry|undefined)=>{
  const isSelected=selected.has(x),isCurrent=target===x,tapPicking=selectMode||(selecting&&(isMobile()||touchMode))
  const kindPrefix=x.kind==='folder'?t('文件夹|Folder|フォルダ')+' ':''
  const cb=input('selected','checkbox',isSelected);cb.setAttribute('aria-label',t('选择|Select|選択')+' '+kindPrefix+x.name)
  const cbWrap=wrapCheck(cb)
  const remText=trash?trashRemainingLabel(x):''
  const caption=page==='shared'
   ?[x.ownerName,permLabel(x.permission),date(x.sharedAt||x.updatedAt)].filter(Boolean).join(' · ')
   :[x.kind==='file'?size(x.size):'',date(x.deletedAt||x.updatedAt),remText].filter(Boolean).join(' · ')
  const loc=search||trash?entryLocation(x):''
  const shNote=page==='shared'&&typeof x.shareNote==='string'&&x.shareNote.trim()?x.shareNote.trim():''
  const delPhrase=trashDeleterPhrase(x)
  const shBadge=sharedMarkBadge(x)
  const unavailFile=isUnavailFile(x)
  const unavailBadge=unavailFile?h('span','stateTag bad poolTag','! '+t(unavailLabel)):null
  const name=btn('',()=>{
   pendingRestoredFocusIds=[];abortFocusLookup();clearLocateNotice()
   if((isSelecting()&&(isMobile()||touchMode))||selectMode){toggleSelection(x,i,'name');return}
   open(x)
  },'filename');name.title=[x.name,unavailFile?t(unavailLabel):'',loc,remText,shNote?t('附言：|Note: |メモ：')+shNote:'',delPhrase].filter(Boolean).join(' — ')
  if(tapPicking){
   name.setAttribute('aria-pressed',isSelected?'true':'false')
   name.setAttribute('aria-label',kindPrefix+x.name+(unavailFile?' · '+t(unavailLabel):'')+(loc?' · '+loc:'')+(remText?' · '+remText:'')+(shNote?' · '+t('附言：|Note: |メモ：')+shNote:'')+(delPhrase?' · '+delPhrase:'')+' · '+t(isSelected?'已选中，点按取消选择|Selected, tap to deselect|選択中、タップで解除':'未选中，点按选择|Not selected, tap to select|未選択、タップで選択'))
  }
  const pathMeta=loc?h('small',trash&&shown.includes('originalLocation')&&!grid?'muted ellipsis entryPath mobile':'muted ellipsis entryPath',h('span','srOnly',t(trash?'原位置：|Original location: |元の場所：':'位置：|Location: |場所：')),loc):null
  const noteMeta=shNote?h('small','muted ellipsis shareNoteLine',t('附言：|Note: |メモ：')+shNote):null
  const gridDeleter=delPhrase?(()=>{const tag=h('span','sharedMark trashDeleterTag',delPhrase);tag.title=delPhrase;return h('small','trashDeleterGrid',tag)})():null
  const mobDel=delPhrase?h('span','sharedMark trashDeleterMob',delPhrase):null
  const mobileMeta=h('small','mobile muted',isSelected?h('span','selectChip','✓ '+t('已选|Selected|選択中')):null,mobDel,caption)
  const nameLine=(shBadge||unavailBadge)?h('span','nameLine',h('span','ellipsis',(x.favorite?'★ ':'')+x.name),unavailBadge,shBadge):h('span','ellipsis',(x.favorite?'★ ':'')+x.name)
  const srSelected=isSelected&&!tapPicking?h('span','srOnly',' · '+t('已选中|Selected|選択中')):null
  name.append(nameLine,...(srSelected?[srSelected]:[]),...(pathMeta?[pathMeta]:[]),...(noteMeta?[noteMeta]:[]),...(gridDeleter?[gridDeleter]:[]),mobileMeta)
  const moreBtn=btn('•••',()=>{pendingRestoredFocusIds=[];abortFocusLookup();clearLocateNotice();focus=x;anchor=i;menu(x,moreBtn)},'icon rowAction',detail)
  moreBtn.dataset.rowAction='1'
  moreBtn.addEventListener('pointerdown',e=>e.stopPropagation())
  moreBtn.addEventListener('click',e=>e.stopPropagation())
  const el=h('div','fileRow'+(isSelected?' selected':'')+(isCurrent?' current':''),cbWrap,icon(x),name,...shown.map(k=>renderCol(k,x)),moreBtn)
  el.setAttribute('role','listitem')
  el.setAttribute('aria-posinset',String(i+1))
  el.setAttribute('aria-setsize',hasMoreInCurrentView()?'-1':String(visible.length))
  el.dataset.entryId=x.id
  el.dataset.selected=isSelected?'true':'false'
  cb.onchange=()=>toggleSelection(x,i,'check')
  el.addEventListener('pointerdown',e=>{
   if(e.pointerType==='mouse'){touchMode=false;clearSuppressedClick();return}
   if(!e.isPrimary||e.pointerType!=='touch')return
   touchMode=true
   if(isSelecting())return
   if(e.target instanceof Element&&e.target.closest('[data-row-action],.rowCheck,input,a'))return
   cancelPress()
   pressPointerId=e.pointerId;pressX=e.clientX;pressY=e.clientY;pressActive=true;pressEl=el
   el.classList.add('pressing')
   pressTimer=window.setTimeout(()=>{
    pressTimer=0;pressActive=false
    const pid=pressPointerId;pressPointerId=null
    if(pressEl){pressEl.classList.remove('pressing');pressEl=null}
    longPressPointerId=pid;longPressId=x.id
    try{navigator.vibrate?.(10)}catch{}
    selGen++
    if(!selected.size)multiOriginId=x.id
    selected.add(x);focus=x;anchor=i
    announceItemSelection(x,true)
    draw()
    focusEntry(x.id,'name',true)
   },480)
  })
  el.onclick=e=>{
   if(e.target instanceof Element&&e.target.closest('[data-row-action],.rowCheck,input,button'))return
   pendingRestoredFocusIds=[];abortFocusLookup();clearLocateNotice()
   if(isSelecting()&&(isMobile()||touchMode)){toggleSelection(x,i,'name');return}
   if(isMobile()||touchMode){open(x);return}
   if(selectMode&&!e.shiftKey){toggleSelection(x,i,'check');return}
   focus=x
   if(e.shiftKey){selGen++;if(!selected.size)multiOriginId=visible[anchor]?.id||x.id;visible.slice(Math.min(i,anchor),Math.max(i,anchor)+1).forEach(y=>selected.add(y))}
   else if(e.ctrlKey||e.metaKey){selGen++;if(selected.has(x))selected.delete(x);else{if(!selected.size)multiOriginId=x.id;selected.add(x)}}
   else{anchor=i;if(selected.size){selGen++;selected.clear()}multiOriginId=''}
   draw()
   if(document.activeElement===document.body)entryRow(x.id)?.querySelector<HTMLElement>('.filename')?.focus({preventScroll:true})
  }
  el.ondblclick=e=>{
   if(e.target instanceof Element&&e.target.closest('[data-row-action],.rowCheck,input,button'))return
   if(isMobile()||touchMode||selectMode)return
   if(suppressOpenAfterExitUntil){
    if(Date.now()<suppressOpenAfterExitUntil){clearSuppressedExitOpen();return}
    clearSuppressedExitOpen()
   }
   open(x)
  }
  if(home&&!isReadOnlyDir()&&canModify(x)){
   el.draggable=true
   el.ondragstart=e=>{
    if(signal.aborted||isReadOnlyDir()||!canModify(x)){e.preventDefault();return}
    if(skewUnreliable){e.preventDefault();guardUnreliableList();return}
    if(moveOpInFlight){e.preventDefault();startMoveOp();return}
    const baseEntries=selected.has(x)?[...selected]:[x]
    if(baseEntries.some(y=>!canModify(y))){
     e.preventDefault()
     toast(t('所选项目包含只读项或共享文件夹根目录，无法一起拖动移动。|Selected items include a read-only item or shared folder root and cannot be dragged to move together.|選択項目に読み取り専用項目または共有フォルダのルートが含まれるため一緒にドラッグ移動できません。'),true)
     return
    }
    const snap=snapshotEntries(baseEntries)
    if(!snap.length){e.preventDefault();return}
    if(snap.length>BATCH_SELECT_MAX){
     e.preventDefault()
     toast(t('一次最多处理 1000 项，请减少选择|Up to 1,000 items can be processed at once. Reduce your selection.|一度に処理できるのは最大 1,000 件です。選択を減らしてください。'),true)
     return
    }
    if(!dragSameScope(snap,snap[0])){
     e.preventDefault()
     toast(t('所选项目跨不同范围，无法一起拖动移动。|Selected items span different scopes and cannot be moved together.|選択項目が異なる範囲にまたがるため一緒に移動できません。'),true)
     return
    }
    const token=String(++dragTokenSeq)
    activeDrag={token,parent,entries:snap,openerId:x.id}
    e.dataTransfer?.setData('application/x-drive-ids',JSON.stringify({token,ids:snap.map(y=>y.id)}))
    if(e.dataTransfer)e.dataTransfer.effectAllowed='move'
   }
  }
  if(home&&x.kind==='folder'){
   el.ondragover=e=>{
    const dragPool=filterExtra.length?[...items,...filterExtra]:items
    const liveTarget=dragPool.find(y=>y.id===x.id)
    const blocked=signal.aborted||isReadOnlyDir()||skewUnreliable||!liveTarget||liveTarget.kind!=='folder'||liveTarget.permission==='read'||Boolean(activeDrag&&(activeDrag.parent!==parent||activeDrag.entries.some(y=>y.id===x.id)||!dragSameScope(activeDrag.entries,liveTarget)))
    e.preventDefault();e.stopPropagation()
    area.classList.remove('drop')
    if(blocked){
     if(e.dataTransfer)e.dataTransfer.dropEffect='none'
     setDropRow(el,true)
     return
    }
    if(e.dataTransfer)e.dataTransfer.dropEffect=activeDrag?'move':'copy'
    setDropRow(el,false)
   }
   el.ondragleave=e=>{
    if(activeDropRow===el&&(!(e.relatedTarget instanceof Node)||!el.contains(e.relatedTarget))){
     setDropRow(null)
    }
   }
   el.ondrop=e=>{
    e.preventDefault();e.stopPropagation();area.classList.remove('drop');setDropRow(null)
    if(signal.aborted)return
    const dragSnap=activeDrag
    activeDrag=null
    if(isReadOnlyDir()){toast(t(readOnlyDirText),true);return}
    if(guardUnreliableList())return
    const dragPool=filterExtra.length?[...items,...filterExtra]:items
    const liveTarget=dragPool.find(y=>y.id===x.id)
    if(!liveTarget||liveTarget.kind!=='folder'){
     toast(t('目标文件夹已不存在或已变更，已取消操作，请刷新核实。|Target folder no longer exists or changed; action cancelled. Refresh to verify.|移動先フォルダが存在しないか変更されたため中止しました。更新して確認してください。'),true)
     return
    }
    if(liveTarget.permission==='read'){toast(t(readOnlyDirText),true);return}
    const rawIds=e.dataTransfer?.getData('application/x-drive-ids')
    if(rawIds){
     if(document.querySelector('dialog[open]'))return
     if(moveOpInFlight){startMoveOp();return}
     let parsedToken=''
     let parsedIds:string[]=[]
     try{
      const parsed=JSON.parse(rawIds) as {token?:unknown;ids?:unknown}|unknown[]
      if(parsed&&typeof parsed==='object'&&!Array.isArray(parsed)&&typeof parsed.token==='string'&&Array.isArray(parsed.ids)){
       parsedToken=parsed.token
       parsedIds=parsed.ids.filter((k):k is string=>typeof k==='string'&&k.length>0)
      }
     }catch{return}
     if(!dragSnap||!parsedToken||dragSnap.token!==parsedToken||dragSnap.parent!==parent||!parsedIds.length)return
     const snapById=new Map<string,Entry>(dragSnap.entries.map(y=>[y.id,y]))
     const orderedIds=Array.from(new Set(parsedIds)).filter(k=>snapById.has(k))
     if(orderedIds.length!==dragSnap.entries.length)return
     if(orderedIds.includes(liveTarget.id)){
      toast(t('不能将文件夹移动到自身|Cannot move a folder into itself|フォルダを自身へ移動できません'),true)
      return
     }
     const liveById=new Map<string,Entry>(dragPool.map(y=>[y.id,y]))
     const liveDragged:Entry[]=[]
     for(const k of orderedIds){
      const liveItem=liveById.get(k)
      if(!liveItem||!canModify(liveItem)||!dragSameScope([liveItem],liveTarget)){
       toast(t('拖动期间目录、权限或项目状态已变化，为避免误操作已取消移动，请核对最新列表后重试。|Folder contents, permissions, or item state changed during the drag; move was cancelled to avoid unintended changes. Review the latest list and try again.|ドラッグ中に一覧・権限または項目状態が変化したため、誤操作防止のため移動を中止しました。最新一覧を確認してからやり直してください。'),true)
       return
      }
      liveDragged.push(liveItem)
     }
     if(liveDragged.length>BATCH_SELECT_MAX){
      toast(t('一次最多处理 1000 项，请减少选择|Up to 1,000 items can be processed at once. Reduce your selection.|一度に処理できるのは最大 1,000 件です。選択を減らしてください。'),true)
      return
     }
     confirmDragMove(liveDragged,liveTarget,dragSnap.openerId)
     return
    }
    const {id:targetId,parentId,ownerId,shareRootId,shareId,permission}=liveTarget
    enqueueDrop(targetId,e.dataTransfer,folderDropTargetLabel(liveTarget),{
     signal,
     blocked:()=>{
      if(isViewStale()||isReadOnlyDir()||skewUnreliable)return true
      const cur=items.find(y=>y.id===targetId)||filterExtra.find(y=>y.id===targetId)
      return !cur||cur.kind!=='folder'||cur.permission!==permission||cur.parentId!==parentId||cur.ownerId!==ownerId||
       cur.shareRootId!==shareRootId||cur.shareId!==shareId
     }
    })
   }
  }
  el.oncontextmenu=e=>{
   e.preventDefault()
   if(pressActive||longPressPointerId!==null||(suppressClickUntil>0&&Date.now()<suppressClickUntil)||('pointerType' in e&&e.pointerType==='touch'))return
   pendingRestoredFocusIds=[];abortFocusLookup();clearLocateNotice()
   focus=x;menu(x,moreBtn)
  }
  return el
 }
 const clearFilter=()=>{
  filterViewGen++;selGen++
  filter.value='';filterText=''
  pendingRestoredFocusIds=[]
  abortFocusLookup()
  clearLocateNotice()
  pendingPagerFocus=false;pendingBlankFilterRetryFocus=false
  abortLoadMore(true)
  resetFilterTail()
  apply()
  if(filter.isConnected)filter.focus({preventScroll:true})
 }
 const updateStatus=()=>{
  const pageStatusNote=isFilterTailActive()
   ?(isFilterTailPending()
    ?' · '+t('正在检索后续分页…|Searching remaining pages…|後続ページを検索中…')
    :filterErr
     ?' · '+t('后续分页检索失败|Remaining pages search failed|後続ページの検索に失敗')
     :filterHasMore
      ?' · '+t('还有更多匹配项未加载|More matching items not yet loaded|未読込の一致項目あり')
      :'')
   :(home&&pageHasMore?' · '+t('还有更多未加载|More items not yet loaded|未読込の項目あり'):'')
  const selItems=selected.size?[...selected]:[]
  const selFileBytes=selItems.reduce((a,x)=>a+(x.kind==='file'?Number(x.size||0):0),0)
  const hasSelFiles=selItems.some(x=>x.kind==='file')
  const selStatusNote=selected.size
   ?(lang()==='en'
     ?` · ${selected.size} selected${hasSelFiles?`, ${size(selFileBytes)} total`:''}`
     :lang()==='ja'
      ?` · ${selected.size} 件選択中${hasSelFiles?`（合計 ${size(selFileBytes)}）`:''}`
      :` · 已选 ${selected.size} 项${hasSelFiles?`，共 ${size(selFileBytes)}`:''}`)
   :''
  status.textContent=visible.length+' '+t('项|items|件')+' · '+size(visible.reduce((a,x)=>a+Number(x.size||0),0))+selStatusNote+pageStatusNote+(search&&searchIncomplete?' · '+t('结果可能不完整|Results may be incomplete|結果が不完全な可能性があります'):'')
 }
 const renderVirtualRows=(force:boolean)=>{
  if(!visible.length){
   vStart=0;vEnd=0;vGrid=grid
   table.removeAttribute('role')
   if(search&&searchIncomplete&&!items.length){
    table.replaceChildren(h('div','blank stack',state.site.mascot!==false&&img('/brand/yoko-full.webp','smallMascot'),title('搜索超时，结果可能不完整|Search timed out; results may be incomplete|検索タイムアウト（結果が不完全な可能性があります）'),hint('3 秒内尚未查到匹配项，不代表没有符合条件的文件。可缩小搜索范围或输入更具体的关键词后重试。|No matches were returned within 3 seconds; matching files may still exist. Narrow the scope or try a more specific keyword.|3秒以内に一致を取得できませんでした（該当ファイルが存在する可能性があります）。範囲を絞るか、より具体的なキーワードで再試行してください。'),btn(retry,()=>void fetchFilesFn?.(),'primary')))
   }else if(trash&&parent&&currentFolder?.shareRootId&&!items.length){
    const ro=currentFolder.permission==='read'
    table.replaceChildren(h('div','blank stack',
     state.site.mascot!==false&&img('/brand/yoko-full.webp','smallMascot'),
     title(ro?'当前为只读权限，无法还原|Read-only access; restore unavailable|読み取り専用のため復元できません':'暂无您在此共享文件夹中删除的项目|No items you deleted in this shared folder|この共有フォルダで自分が削除した項目はありません'),
     hint(ro
      ?'您当前没有此共享文件夹的编辑权限，无法查看或自行还原先前删除的条目；如需恢复请联系文件夹所有者。|You do not currently have write access to this shared folder, so previously deleted items cannot be viewed or restored here. Contact the folder owner if you need them recovered.|現在この共有フォルダの編集権限がないため、以前削除した項目を表示・復元できません。復元が必要な場合はフォルダ所有者にご連絡ください。'
      :'此处仅显示您本人删除且仍具编辑权限的条目；所有者和其他成员删除的内容不会在此显示。|Only items you deleted while retaining write access appear here; items deleted by the owner or other members are not shown.|ご自身が削除し編集権限を保持している項目のみ表示されます。所有者や他のメンバーが削除した項目は表示されません。'),
     btn(backToFolderLabel,()=>go('files/'+id(parent)),'outline')
    ))
   }else if(filterText&&items.length){
    if(home&&isFilterTailPending()){
     const st=title('正在检索后续分页中的匹配项…|Searching remaining pages for matches…|後続ページから一致項目を検索中…')
     st.setAttribute('role','status')
     table.replaceChildren(h('div','blank stack',st,hint('当前已加载分页暂无匹配，正在继续检索本文件夹后续分页。|No matches in the loaded pages yet; checking remaining pages in this folder.|読み込み済みページには一致がありません。このフォルダの後続ページを検索しています。'),btn('清除筛选|Clear filter|絞り込みをクリア',clearFilter,'outline')))
    }else if(home&&isFilterTailActive()&&filterErr){
     const errNote=h('p','error wrap',t('后续分页检索失败：|Failed to search remaining pages: |後続ページの検索に失敗しました：')+filterErr)
     errNote.role='alert'
     const tailRetryBtn=btn(retry,()=>{pendingBlankFilterRetryFocus=true;void fetchFilterTailFn?.(false)},'primary')
     tailRetryBtn.dataset.filterTailRetry='1'
     const clrBtn=btn('清除筛选|Clear filter|絞り込みをクリア',clearFilter,'outline')
     clrBtn.dataset.clearFilter='1'
     table.replaceChildren(h('div','blank stack',title('已加载项中暂无匹配|No matches in loaded items|読み込み済み項目に一致なし'),errNote,row(tailRetryBtn,clrBtn)))
     if(pendingBlankFilterRetryFocus&&!document.querySelector('dialog[open]')){
      const curAct=document.activeElement
      pendingBlankFilterRetryFocus=false
      if(!curAct||curAct===document.body||!curAct.isConnected||table.contains(curAct))tailRetryBtn.focus({preventScroll:true})
     }
    }else{
     const clrBtn=btn('清除筛选|Clear filter|絞り込みをクリア',clearFilter,'outline')
     clrBtn.dataset.clearFilter='1'
     table.replaceChildren(h('div','blank stack',state.site.mascot!==false&&img('/brand/yoko-full.webp','smallMascot'),title('未找到匹配的文件|No matching files found|一致するファイルが見つかりませんでした'),hint(home&&pageHasMore?'已检索当前文件夹全部分页，未找到匹配当前筛选条件的项目。|Checked all remaining pages in this folder; no items match your filter.|このフォルダ内の全ページを確認しましたが、一致する項目はありませんでした。':'当前列表中没有匹配此筛选条件的项目。|No items in this list match your filter.|この一覧に一致する項目はありません。'),clrBtn))
     if(pendingBlankFilterRetryFocus&&!document.querySelector('dialog[open]')){
      const curAct=document.activeElement
      pendingBlankFilterRetryFocus=false
      if(!curAct||curAct===document.body||!curAct.isConnected||table.contains(curAct))clrBtn.focus({preventScroll:true})
     }
    }
   }else if(search&&!items.length&&(type.value||activeParent)){
    const resetBtns:HTMLButtonElement[]=[]
    if(type.value){
     resetBtns.push(btn('查看全部类型|Show all types|すべての種類を表示',()=>{
      filterViewGen++;selGen++;type.value='';area.scrollTop=0;void fetchFilesFn?.(true)
     },'primary'))
    }
    if(activeParent&&searchScope){
     resetBtns.push(btn('搜索全部文件|Search all files|すべてのファイルを検索',()=>{
      filterViewGen++;selGen++;searchScope.value='';activeParent='';area.scrollTop=0;void fetchFilesFn?.(true)
     },resetBtns.length?'outline':'primary'))
    }
    table.replaceChildren(h('div','blank stack',
     state.site.mascot!==false&&img('/brand/yoko-full.webp','smallMascot'),
     title('未找到匹配的文件|No matching files found|一致するファイルが見つかりませんでした'),
     hint('当前类型或搜索范围下没有匹配项，可放宽类型筛选或切换至全部文件重试。|No matches under the current type or scope filter. Clear the type filter or search all files to try again.|現在の種類や検索範囲では一致がありません。種類の絞り込みを解除するか「すべてのファイル」で再試行してください。'),
     row(...resetBtns)
    ))
   }else{
    const emptyTitle=home&&!items.length?'这里还没有文件|No files yet|ファイルはありません':(search&&!items.length?'未找到匹配的文件|No matching files found|一致するファイルが見つかりませんでした':(trash&&!items.length?'回收站是空的|Trash is empty|ごみ箱は空です':(page==='favorites'&&!items.length?'还没有收藏|No favorites yet|お気に入りはまだありません':(page==='recent'&&!items.length?'最近没有动过的文件|No recent files|最近使ったファイルはありません':empty))))
    const trashEmptyMsg=trashRetentionDays!==null
     ?(lang()==='en'?`Deleted items stay here for ${trashRetentionDays} day(s) before being permanently deleted.`:lang()==='ja'?`削除した項目はここに ${trashRetentionDays} 日間保持され、その後自動で完全削除されます。`:`删除的文件会在这里保留 ${trashRetentionDays} 天，到期后自动彻底删除。`)
     :t('删除的文件会在这里暂存，到期后自动彻底删除。|Deleted items stay here temporarily before being permanently deleted.|削除した項目はここに一時保管され、期限後に自動で完全削除されます。')
    const emptySub=trash&&!items.length
     ?h('p','muted',trashEmptyMsg)
     :(page==='favorites'&&!items.length
      ?hint('按 S 或在项目菜单中收藏常用的文件与文件夹。|Press S or use the item menu to favorite frequently used files and folders.|S キーまたは項目メニューからよく使うファイルやフォルダをお気に入りに登録できます。')
      :(page==='recent'&&!items.length
       ?hint('30 天内上传、修改或打开的文件会显示在这里。|Files uploaded, modified, or opened in the last 30 days appear here.|過去 30 日間にアップロード・変更・閲覧したファイルがここに表示されます。')
       :null))
    const emptyNewBtn:HTMLButtonElement=btn(newFolder,()=>create(parent,emptyNewBtn,makeMutCtx(),currentUploadTargetLabel()),'outline')
    const emptyUploadBtn:HTMLButtonElement=btn('上传文件|Upload files|アップロード',()=>pickFiles(parent,currentUploadTargetLabel(),{
     ...folderUploadGuard(),opener:emptyUploadBtn,canEnableOpener:()=>sameFolderView()&&!folderWriteBlocked()
    }),'primary')
    table.replaceChildren(h('div','blank stack',state.site.mascot!==false&&img('/brand/yoko-full.webp','smallMascot'),title(emptyTitle),emptySub,home&&!items.length&&(folderWriteBlocked()?hint(folderWriteHint()):row(emptyUploadBtn,emptyNewBtn))))
   }
   return
  }
  const win=computeVirtualWindow()
  if(!force&&win.startIdx===vStart&&win.endIdx===vEnd&&win.cols===vCols&&grid===vGrid)return
  const activeEl=document.activeElement instanceof HTMLElement?document.activeElement:null
  const keepAll=!force&&Boolean(activeEl?.matches('input[name="all"]')&&renderState.heading?.contains(activeEl))
  const activeRow=activeEl&&table.contains(activeEl)?activeEl.closest<HTMLElement>('.fileRow'):null
  const keepId=!force&&activeRow?.dataset.entryId?activeRow.dataset.entryId:''
  const keepKind:'name'|'check'|'more'=activeEl?.matches('input[name="selected"]')?'check':activeEl?.closest('[data-row-action]')?'more':'name'
  vStart=win.startIdx;vEnd=win.endIdx;vCols=win.cols;vGrid=grid
  const topPx=win.startRow*win.rowStride
  const botPx=(win.totalRows-win.endRow)*win.rowStride
  topSpacer.hidden=topPx<=0
  topSpacer.style.height=Math.max(0,topPx-(grid?win.gap:0))+'px'
  bottomSpacer.hidden=botPx<=0
  bottomSpacer.style.height=Math.max(0,botPx-(grid?win.gap:0))+'px'
  const sliceNodes:HTMLElement[]=[]
  for(let i=win.startIdx;i<win.endIdx;i++){
   sliceNodes.push(buildEntryRow(visible[i],i,renderState.shown,renderState.selecting,renderState.target))
  }
  table.setAttribute('role','list')
  table.replaceChildren(...(renderState.heading?[renderState.heading]:[]),topSpacer,...sliceNodes,bottomSpacer)
  if(sliceNodes.length){
   if(!grid){
    const h0=sliceNodes[0].getBoundingClientRect().height
    if(h0>=44&&h0<=320)measuredListRowH=Math.round(h0)
   }else if(sliceNodes.length>win.cols&&sliceNodes[win.cols].offsetTop>sliceNodes[0].offsetTop){
    const stride=sliceNodes[win.cols].offsetTop-sliceNodes[0].offsetTop
    if(stride>=100&&stride<=640)measuredGridRowH=Math.round(stride)
   }
  }
  if(keepAll){
   renderState.heading?.querySelector<HTMLElement>('input[name="all"]')?.focus({preventScroll:true})
  }else if(keepId){
   const kept=entryRow(keepId)
   const effectiveKeepKind=keepKind==='check'&&isMobile()&&!isSelecting()?'name':keepKind
   const sel=effectiveKeepKind==='check'?'input[name="selected"]':effectiveKeepKind==='more'?'[data-row-action]':'.filename'
   kept?.querySelector<HTMLElement>(sel)?.focus({preventScroll:true})
  }
 }
 renderRowsFn=renderVirtualRows
 let loadMorePageFn:(()=>Promise<void>)|null=null
 const lastRenderedFileName=():HTMLElement|null=>{
  const btns=table.querySelectorAll<HTMLElement>('.fileRow .filename')
  return btns.length?btns[btns.length-1]:null
 }
 const preserveTableFocus=(fn:()=>void)=>{
  const hadDlg=Boolean(document.querySelector('dialog[open]'))
  const act=document.activeElement instanceof HTMLElement?document.activeElement:null
  const keepAll=!hadDlg&&Boolean(act?.matches('input[name="all"]')&&table.contains(act))
  const actRow=!hadDlg&&!keepAll&&act&&table.contains(act)?act.closest<HTMLElement>('.fileRow'):null
  const keepRowId=actRow?.dataset.entryId||''
  const keepRowKind:'name'|'check'|'more'=act?.matches('input[name="selected"]')?'check':act?.closest('[data-row-action]')?'more':'name'
  if(keepAll||keepRowId)pendingPagerFocus=false
  fn()
  if(hadDlg||document.querySelector('dialog[open]'))return
  if(keepAll){
   const nextAll=table.querySelector<HTMLElement>('input[name="all"]')
   if(nextAll)nextAll.focus({preventScroll:true})
  }else if(keepRowId&&visible.some(y=>y.id===keepRowId)){
   focusEntry(keepRowId,keepRowKind,true)
  }
 }
 const restorePagerFocus=(btnEl?:HTMLButtonElement|null,wasInPager=false)=>{
  if(deferPagerFocus){
   if(wasInPager)pendingPagerFocus=true
   return
  }
  if(!pendingPagerFocus&&!wasInPager)return
  pendingPagerFocus=false
  if(document.querySelector('dialog[open]'))return
  const act=document.activeElement
  if(!wasInPager&&act&&act!==document.body&&!pagerBar.contains(act))return
  if(btnEl?.isConnected){btnEl.focus({preventScroll:true});return}
  const lastRow=lastRenderedFileName()
  if(lastRow?.isConnected){lastRow.focus({preventScroll:true});return}
  if(filter.isConnected)filter.focus({preventScroll:true})
 }
 const renderPager=()=>{
  const wasInPager=Boolean(document.activeElement&&pagerBar.contains(document.activeElement))
  if(isFilterTailActive()){
   if(!visible.length){
    pagerBar.hidden=true
    pagerBar.replaceChildren()
    restorePagerFocus(null,wasInPager)
    return
   }
   if(isFilterTailPending()){
    if(wasInPager)pendingPagerFocus=true
    pagerBar.hidden=false
    const s=h('span','muted',t('正在检索后续分页中的匹配项…|Searching remaining pages for matches…|後続ページの一致項目を検索中…'))
    s.setAttribute('role','status')
    pagerBar.replaceChildren(s)
    return
   }
   if(filterErr){
    pagerBar.hidden=false
    const e=h('span','error wrap',t('检索后续匹配项失败：|Failed to search remaining matches: |後続の一致検索に失敗しました：')+filterErr)
    e.role='alert'
    const retryBtn=btn(retry,()=>{pendingPagerFocus=true;void fetchFilterTailFn?.(filterChecked)},'outline')
    pagerBar.replaceChildren(e,retryBtn)
    restorePagerFocus(retryBtn,wasInPager)
    return
   }
   if(filterHasMore&&filterCursor){
    pagerBar.hidden=false
    const l=lang()
    const infoText=l==='en'
     ?`Found ${visible.length} matching item(s); more matches remain in this folder.`
     :l==='ja'
      ?`${visible.length} 件の一致を表示中（このフォルダにさらに一致があります）。`
      :`已找到 ${visible.length} 个匹配项，目录后续分页还有更多匹配。`
    const moreBtn=btn('加载更多匹配项|Load more matches|さらに一致を読み込む',()=>{pendingPagerFocus=true;void fetchFilterTailFn?.(true)},'outline')
    pagerBar.replaceChildren(h('span','muted wrap',infoText),moreBtn)
    restorePagerFocus(moreBtn,wasInPager)
    return
   }
   pagerBar.hidden=true
   pagerBar.replaceChildren()
   restorePagerFocus(null,wasInPager)
   return
  }
  if(!home||(!loadingMore&&!loadMoreErr&&!pageHasMore)){
   pagerBar.hidden=true
   pagerBar.replaceChildren()
   restorePagerFocus(null,wasInPager)
   return
  }
  pagerBar.hidden=false
  if(loadingMore){
   if(wasInPager)pendingPagerFocus=true
   const s=h('span','muted',t('正在加载更多…|Loading more…|さらに読み込み中…'))
   s.setAttribute('role','status')
   pagerBar.replaceChildren(s)
   return
  }
  if(loadMoreErr){
   const e=h('span','error wrap',t('加载更多失败：|Failed to load more: |追加読み込みに失敗しました：')+loadMoreErr)
   e.role='alert'
   const retryBtn=btn(retry,()=>{pendingPagerFocus=true;void loadMorePageFn?.()},'outline')
   pagerBar.replaceChildren(e,retryBtn)
   restorePagerFocus(retryBtn,wasInPager)
   return
  }
  const l=lang()
  const infoText=l==='en'
   ?`Loaded ${items.length} item(s); more available in this folder.`
   :l==='ja'
    ?`${items.length} 件を読み込み済み（このフォルダにさらに項目があります）。`
    :`已加载 ${items.length} 项，目录还有更多内容。`
  const moreBtn=btn('加载更多|Load more|さらに読み込む',()=>{pendingPagerFocus=true;void loadMorePageFn?.()},'outline')
  pagerBar.replaceChildren(h('span','muted wrap',infoText),moreBtn)
  restorePagerFocus(moreBtn,wasInPager)
 }
 const maybePrefetch=()=>{
  if(!home||initialLoading||refreshInFlight||signal.aborted)return
  if(isFilterTailActive()){
   if(!filterChecked||!filterHasMore||!filterCursor||filterLoading||filterErr)return
   const {rowStride,totalRows}=computeVirtualWindow()
   const viewTop=Math.max(0,area.scrollTop-table.offsetTop)
   const viewH=visibleHeight()
   const rowsBelow=totalRows-Math.ceil((viewTop+viewH)/rowStride)
   if(rowsBelow<=(grid?5:20))void fetchFilterTailFn?.(true)
   return
  }
  if(!pageHasMore||loadingMore||loadMoreErr||filterText)return
  const {rowStride,totalRows}=computeVirtualWindow()
  const viewTop=Math.max(0,area.scrollTop-table.offsetTop)
  const viewH=visibleHeight()
  const rowsBelow=totalRows-Math.ceil((viewTop+viewH)/rowStride)
  if(rowsBelow<=(grid?5:20))void loadMorePageFn?.()
 }
 function syncUnavailBanner(){
  const hasUnavail=!trash&&(items.some(isUnavailFile)||filterExtra.some(isUnavailFile))
  if(!hasUnavail){
   if(!unavailBanner.hidden){unavailBanner.hidden=true;unavailBanner.replaceChildren()}
   return
  }
  unavailBanner.hidden=false
  if(unavailBanner.childElementCount>0)return
  const msg=h('span','wrap',t('! 部分文件当前暂时不可用，无法打开、预览或下载；其他文件及改名、移动、删除不受影响。存储恢复后请点击刷新状态。|! Some files are temporarily unavailable and cannot be opened, previewed, or downloaded; other files and rename, move, or delete actions remain available. Click Refresh status after storage recovers.|! 一部のファイルは現在一時的に利用できないため、開く・プレビュー・ダウンロードはできません（他のファイルや名前変更・移動・削除には影響しません）。ストレージ復旧後に「状態を更新」を押してください。'))
  const refBtn=btn('刷新状态|Refresh status|状態を更新',()=>void fetchFilesFn?.(false,true),'outline')
  refBtn.dataset.unavailRefresh='1'
  unavailBanner.replaceChildren(msg,refBtn)
 }
 const clearBatchBarPadding=()=>{
  area.style.removeProperty('--batch-bar-pad')
  area.style.removeProperty('--batch-bar-scroll-pad')
  pane.style.removeProperty('--batch-bar-pad')
  document.documentElement.style.removeProperty('--batch-bar-toast')
 }
 const syncBatchBarPadding=()=>{
  if(signal.aborted||!isSelecting()||!isMobile()){clearBatchBarPadding();return}
  const barH=Math.ceil(tools.getBoundingClientRect().height)
  if(barH>0){
   area.style.setProperty('--batch-bar-pad',`${barH+16}px`)
   area.style.setProperty('--batch-bar-scroll-pad',`${barH+24}px`)
   pane.style.setProperty('--batch-bar-pad',`${barH+16}px`)
   document.documentElement.style.setProperty('--batch-bar-toast',`${barH+12}px`)
  }
 }
 signal.addEventListener('abort',clearBatchBarPadding,{once:true})
 function draw(){
 const target=focus,selecting=isSelecting()
 syncUnavailBanner()
 pane.classList.toggle('selecting',selecting)
 renderPane()
 area.classList.toggle('selecting',selecting)
 tools.className='row tools'+(selecting?' selecting':'')
 const overBatchLimit=selected.size>BATCH_SELECT_MAX
 const moreInView=hasMoreInCurrentView()
 const selectAllLoadedLabel=moreInView?'全选已加载项|Select loaded|読込済みを全選択':'全选|Select all|すべて選択'
 if(selecting){
  tools.setAttribute('role','toolbar')
  tools.setAttribute('aria-label',t('批量操作|Batch actions|一括操作'))
  const allSelected=!!visible.length&&selected.size===visible.length
  const exitBtn=btn('取消|Cancel|キャンセル',()=>exitMultiSelect(),'outline exitSelect','取消并退出多选|Cancel and exit selection|キャンセルして選択を終了')
  const countLabel=lang()==='en'?`${selected.size} selected`:lang()==='ja'?`${selected.size} 件選択`:`已选 ${selected.size} 项`
  const countChip=h('span','selectCount',countLabel)
  const allBtn=btn(allSelected?'取消全选|Deselect all|選択解除':selectAllLoadedLabel,()=>{
   selGen++
   if(allSelected){
    if(selectMode){
     selected.clear();multiOriginId=''
     announce(t('已取消全选，当前已选 0 项|Deselected all, 0 selected|すべて解除しました（0 件選択）'))
     draw()
     tools.querySelector<HTMLButtonElement>('.selectAll')?.focus({preventScroll:true})
     return
    }
    exitMultiSelect();return
   }
   if(!multiOriginId&&visible.length)multiOriginId=focus?.id||visible[0].id
   visible.forEach(x=>selected.add(x))
   announce(selected.size+' '+t(moreInView?'项已选（仅含当前已加载项）|selected (loaded items only)|件選択中（読込済みのみ）':'项已选|selected|件選択中'))
   draw()
   tools.querySelector<HTMLButtonElement>('.selectAll')?.focus({preventScroll:true})
  },'outline selectAll')
  const selList=selected.size?[...selected]:[]
  const bodyItems=selList.length
   ?actions(selList)
   :[h('span','muted selectHint',t('点选项目进行选择|Tap items to select|項目をタップして選択'))]
  if(overBatchLimit){
   for(const el of bodyItems){
    if(el instanceof HTMLButtonElement){el.disabled=true;el.setAttribute('aria-disabled','true')}
   }
  }
  const limitNote=overBatchLimit?(()=>{const s=h('span','selectLimitNote',t('一次最多处理 1000 项，请减少选择|Up to 1,000 items can be processed at once. Reduce your selection.|一度に処理できるのは最大 1,000 件です。選択を減らしてください。'));s.setAttribute('role','status');return s})():null
  const shareMultiNote=selList.length>1&&canShareAnyOwn(selList)?(()=>{const s=h('span','muted selectNote',t(singleShareOnlyText));s.id='batch-share-note';return s})():null
  tools.replaceChildren(exitBtn,countChip,allBtn,...(limitNote?[limitNote]:[]),...bodyItems,...(shareMultiNote?[shareMultiNote]:[]))
 }else{
  tools.removeAttribute('role');tools.removeAttribute('aria-label')
  enterSelectBtn.hidden=!visible.length
  enterSelectBtn.disabled=!visible.length
  enterSelectBtn.setAttribute('aria-pressed','false')
  if(!(tools.childElementCount===2&&tools.firstElementChild===filter&&tools.lastElementChild===enterSelectBtn))tools.replaceChildren(filter,enterSelectBtn)
 }
 const all=input('all','checkbox');all.checked=!!visible.length&&selected.size===visible.length;all.indeterminate=!!selected.size&&!all.checked
 all.setAttribute('aria-label',t(selectAllLoadedLabel))
 all.onchange=()=>{
  selGen++
  if(all.checked){if(!multiOriginId&&visible.length)multiOriginId=focus?.id||visible[0].id;visible.forEach(x=>selected.add(x));announce(selected.size+' '+t(moreInView?'项已选（仅含当前已加载项）|selected (loaded items only)|件選択中（読込済みのみ）':'项已选|selected|件選択中'));draw()}
  else exitMultiSelect()
 }
 table.className='table'+(grid?' grid':'')+(selecting?' selecting':'')
 let room=(area.clientWidth||760)-345
 const trashCols=items.some(y=>Boolean(y.deletedByOther))?['originalLocation','deletedAt','deletedByName','remainingDays','size']:['originalLocation','deletedAt','remainingDays','size']
 const shown=(home?chosen:page==='shared'?['ownerName','permission','sharedAt']:trash?trashCols:defaults).filter(k=>(room-=widths[k])>=0)
 table.style.setProperty('--cols',shown.map(k=>widths[k]+'px').join(' ')||'')
 table.style.setProperty('--layout',['32px','48px','minmax(105px,1fr)',...shown.map(k=>widths[k]+'px'),'44px'].join(' '))
 const heading=visible.length&&!grid?(()=>{
  const hd=h('div','fileRow heading',wrapCheck(all),h('span',''),t(labels.name),...shown.map(k=>h('span','desktop',t(cols[k]))),home&&btn('⚙',columns,'icon','列设置|Columns|列の設定'))
  hd.setAttribute('role','presentation')
  return hd
 })():null
 renderState={shown,selecting,target,heading}
 renderVirtualRows(true)
 renderPager()
 updateStatus()
 syncBatchBarPadding()
 }
 function clearLocateNotice(restoreFocus=false){
  if(locateNoticeBar.hidden)return
  const hadFocus=Boolean(document.activeElement&&locateNoticeBar.contains(document.activeElement))
  locateNoticeBar.hidden=true
  locateNoticeBar.replaceChildren()
  if(restoreFocus&&hadFocus&&!signal.aborted&&!document.querySelector('dialog[open]'))focusAfterListAction()
 }
 function showLocateFeedback(msg:string,bad=false){
  if(!bad&&document.querySelector('.toastAction')){
   const dismissBtn=btn('×',()=>clearLocateNotice(true),'end icon',closeText)
   locateNoticeBar.replaceChildren(row(h('span','wrap',msg),dismissBtn))
   locateNoticeBar.hidden=false
   return
  }
  clearLocateNotice()
  toast(msg,bad)
 }
 function hasActiveFilter(){
  return Boolean(filterText||type.value)
 }
 function matchesActiveFilter(x:Entry){
  const needle=filterText.toLowerCase()
  return x.name.toLowerCase().includes(needle)&&(!type.value||type.value===category(x)||(type.value==='doc'&&['text','pdf','office'].includes(category(x)))||(type.value==='video'&&/\.ts$/i.test(x.name)))
 }
 function notifyFilterHidden(entry:Entry,totalCount=1){
  const l=lang()
  const extra=totalCount>1?(l==='en'?` (and ${totalCount-1} other item(s))`:l==='ja'?`（ほか ${totalCount-1} 件）`:`等 ${totalCount} 项`):''
  const place=home?(l==='en'?'this folder':l==='ja'?'このフォルダ':'当前目录'):(l==='en'?'this list':l==='ja'?'この一覧':'当前列表')
  const msg=l==='en'
   ?`"${entry.name}"${extra} is in ${place} but hidden by the current filter (filter unchanged).`
   :l==='ja'
    ?`「${entry.name}」${extra}は${place}にありますが、現在の絞り込み条件により非表示です（条件は変更していません）。`
    :`「${entry.name}」${extra}仍在${place}中，但被当前筛选条件隐藏（未清空筛选）。`
  showLocateFeedback(msg)
 }
 function notifyLaterPagePassive(entry:Entry,totalCount=1,matchingFilter=false){
  const l=lang()
  const extra=totalCount>1?(l==='en'?` (and ${totalCount-1} other item(s))`:l==='ja'?`（ほか ${totalCount-1} 件）`:`等 ${totalCount} 项`):''
  const msg=matchingFilter
   ?(l==='en'
    ?`"${entry.name}"${extra} is on a later matching page of this folder; click "Load more" to view it.`
    :l==='ja'
     ?`「${entry.name}」${extra}はこのフォルダの後続の一致ページにあります。「さらに読み込む」で表示できます。`
     :`「${entry.name}」${extra}位于当前目录后续匹配分页中，可点击「加载更多」查看。`)
   :(l==='en'
    ?`"${entry.name}"${extra} is on a later page of this folder (beyond the ${items.length} loaded item(s)); click "Load more" or filter to locate it.`
    :l==='ja'
     ?`「${entry.name}」${extra}はこのフォルダの後続ページにあります（読み込み済み ${items.length} 件の範囲外）。「さらに読み込む」または絞り込みで確認できます。`
     :`「${entry.name}」${extra}位于当前目录的后续分页中（未在当前已加载的 ${items.length} 项内），可点击「加载更多」或筛选定位。`)
  showLocateFeedback(msg)
 }
 function resolveOffPageFocus(targetIds:string[],opts:{allowFocus:boolean;expectNoFocus:boolean;myFetchSeq?:number;myListGen?:number;onFoundVisible?:(matched:Entry,idx:number)=>void}){
  const ids=targetIds.filter(Boolean)
  if(!ids.length||isViewStale()||document.querySelector('dialog[open]'))return
  const notifyMissing=()=>{
   if(home){
    showLocateFeedback(t('未能定位到目标文件，可能已被移动或删除。|Could not locate the target file; it may have been moved or removed.|対象ファイルが見つかりませんでした。移動または削除された可能性があります。'))
   }else if(trash){
    showLocateFeedback(t('未能定位到目标项目，可能已被还原或移除。|Could not locate the target item; it may have already been restored or removed.|対象項目が見つかりませんでした。すでに復元または削除された可能性があります。'))
   }
  }
  const hiddenLocal=ids.map(rid=>items.find(y=>y.id===rid)||filterExtra.find(y=>y.id===rid)).find((x):x is Entry=>Boolean(x))
  if(hiddenLocal){
   if(hasActiveFilter()&&!matchesActiveFilter(hiddenLocal)){
    notifyFilterHidden(hiddenLocal,ids.length)
   }
   return
  }
  if(home&&pageHasMore){
   const targetId=ids[0]
   const snapFilterGen=filterViewGen,snapSelGen=selGen
   const snapActiveEl=document.activeElement instanceof HTMLElement?document.activeElement:null
   const snapFocusId=focus?.id||''
   abortFocusLookup()
   const lookupCtrl=new AbortController()
   focusLookupCtrl=lookupCtrl
   const isLookupStale=()=>isViewStale()
    ||lookupCtrl.signal.aborted
    ||(opts.myFetchSeq!==undefined&&opts.myFetchSeq!==fetchSeq)
    ||(opts.myListGen!==undefined&&opts.myListGen!==listGen)
    ||filterViewGen!==snapFilterGen
    ||selGen!==snapSelGen
    ||Boolean(document.querySelector('dialog[open]'))
   const userMovedFocus=()=>{
    if(selected.size>0||selectMode)return true
    if(opts.expectNoFocus&&Boolean(focus))return true
    if(!opts.expectNoFocus&&focus&&focus.id!==snapFocusId)return true
    const curAct=document.activeElement instanceof HTMLElement?document.activeElement:null
    if(curAct&&curAct!==document.body&&curAct!==snapActiveEl)return true
    return false
   }
   const focusLateVisible=(lateIdx:number)=>{
    if(!opts.allowFocus||userMovedFocus())return
    if(opts.onFoundVisible){
     opts.onFoundVisible(visible[lateIdx],lateIdx)
     return
    }
    const m=visible[lateIdx]
    if(pinnedFocus&&pinnedFocus.id===m.id)pinnedFocus=null
    clearLocateNotice()
    focus=m;anchor=lateIdx
    draw()
    focusEntry(m.id,'name',true)
    entryRow(m.id)?.scrollIntoView({block:'nearest'})
   }
   void api<Entry>(filePath(targetId),'GET',undefined,lookupCtrl.signal).then(fetched=>{
    if(focusLookupCtrl===lookupCtrl)focusLookupCtrl=null
    if(isLookupStale())return
    const lateIdx=visible.findIndex(y=>y.id===targetId)
    if(lateIdx>=0){
     focusLateVisible(lateIdx)
     return
    }
    const inThisFolder=Boolean(fetched&&fetched.id===targetId&&!fetched.deletedAt&&(fetched.parentId||'')===parent&&(parent||!fetched.shareRootId))
    if(inThisFolder){
     if(hasActiveFilter()&&!matchesActiveFilter(fetched)){
      notifyFilterHidden(fetched,ids.length)
      return
     }
     if(pageHasMore){
      if(!hasActiveFilter()&&opts.allowFocus&&!userMovedFocus()){
       clearLocateNotice()
       pinnedFocus=fetched
       focus=fetched
       openInspector(null,true)
       const l=lang()
       const extra=ids.length>1?(l==='en'?` (and ${ids.length-1} other item(s))`:l==='ja'?`（ほか ${ids.length-1} 件）`:`等 ${ids.length} 项`):''
       announce(l==='en'
        ?`Located "${fetched.name}"${extra} in a later page of this folder. Details panel opened.`
        :l==='ja'
         ?`「${fetched.name}」${extra}は後続ページにあります。詳細パネルを開きました。`
         :`已定位到后续分页中的「${fetched.name}」${extra}，已打开详情面板。`)
      }else{
       notifyLaterPagePassive(fetched,ids.length,hasActiveFilter())
      }
     }else{
      notifyMissing()
     }
    }else{
     notifyMissing()
    }
   }).catch(err=>{
    if(focusLookupCtrl===lookupCtrl)focusLookupCtrl=null
    if(err instanceof DOMException&&err.name==='AbortError')return
    if(err instanceof ApiError&&err.status===401)return
    if(isLookupStale())return
    const lateIdx=visible.findIndex(y=>y.id===targetId)
    if(lateIdx>=0){
     focusLateVisible(lateIdx)
     return
    }
    if(err instanceof ApiError&&(err.status===403||err.status===404)){
     notifyMissing()
    }else{
     showLocateFeedback(t('未能检查后续分页中的目标项目，请点击「加载更多」或刷新重试。|Could not look up the target item in later pages; load more or refresh to try again.|後続ページの対象項目を確認できませんでした。「さらに読み込む」または更新をお試しください。'),true)
    }
   })
   return
  }
  notifyMissing()
 }
 const filterIme=trackIme(filter,signal)
 function apply(preserve=false){
 if(preserve)cancelPress()
 else resetTouchGestures()
 if(!filterIme.active)filterText=filter.value
 const prevSelectedIds=preserve?new Set([...selected].map(x=>x.id)):null
 const prevFocusId=preserve?(focus?.id||''):''
 const prevOriginId=preserve?multiOriginId:''
 const k=sort.value
 visible=items.filter(matchesActiveFilter)
 if(home&&filterText&&filterExtra.length){
  const seen=new Set(visible.map(y=>y.id))
  for(const x of filterExtra){
   if(!seen.has(x.id)&&matchesActiveFilter(x)){seen.add(x.id);visible.push(x)}
  }
 }
 if(!home&&page!=='recent'&&k!=='rank')visible.sort((a,b)=>(k==='favoritedAt'?0:Number(b.kind==='folder')-Number(a.kind==='folder'))||(desc?-1:1)*(k==='size'?a.size-b.size:k==='favoritedAt'?String(a.favoritedAt||a.updatedAt||'').localeCompare(String(b.favoritedAt||b.updatedAt||'')):k==='sharedAt'?String(a.sharedAt||a.updatedAt||'').localeCompare(String(b.sharedAt||b.updatedAt||'')):k==='deletedAt'?String(a.deletedAt||a.updatedAt||'').localeCompare(String(b.deletedAt||b.updatedAt||'')):String(a[k]??'').localeCompare(String(b[k]??''),lang(),{numeric:true})))
 selected.clear()
 if(preserve&&prevSelectedIds){
  for(const y of visible)if(prevSelectedIds.has(y.id))selected.add(y)
  if(!visible.length)selectMode=false
  const liveFocus=prevFocusId?visible.find(y=>y.id===prevFocusId):undefined
  if(liveFocus){
   focus=liveFocus
   if(pinnedFocus&&pinnedFocus.id===liveFocus.id)pinnedFocus=null
  }else if(pinnedFocus&&prevFocusId===pinnedFocus.id&&home&&pageHasMore&&!filterText&&!type.value){
   focus=pinnedFocus
  }else{
   focus=undefined
   if(pinnedFocus&&(!home||!pageHasMore||filterText||type.value))pinnedFocus=null
  }
  multiOriginId=prevOriginId&&visible.some(y=>y.id===prevOriginId)?prevOriginId:(selected.size?[...selected][0].id:'')
  if(focus){
   const fIdx=visible.indexOf(focus)
   if(fIdx>=0)anchor=fIdx
   else if(anchor>=visible.length)anchor=Math.max(0,visible.length-1)
  }else if(anchor>=visible.length)anchor=Math.max(0,visible.length-1)
  if(prevSelectedIds.size>selected.size){
   const l=lang()
   announce(l==='en'
    ?`Selection updated after refresh: ${selected.size} remaining.`
    :l==='ja'
    ?`一覧の更新に伴い選択項目が変更されました（現在 ${selected.size} 件選択）。`
    :`列表已同步更新，部分已选项已移出当前视图，当前已选 ${selected.size} 项。`)
  }
 }else{
  selGen++;selectMode=false;multiOriginId='';pinnedFocus=null;focus=undefined
 }
 draw()
 }
 const scheduleFilterTail=()=>{
  if(!isFilterTailActive()||signal.aborted)return
  if(filterTimer){clearTimeout(filterTimer);filterTimer=0}
  const seq=filterSeq
  filterTimer=window.setTimeout(()=>{
   filterTimer=0
   if(signal.aborted||seq!==filterSeq)return
   void fetchFilterTailFn?.(false)
  },220)
 }
 const applyFilter=()=>{
  if(filter.value===filterText)return
  filterViewGen++;selGen++
  pendingRestoredFocusIds=[]
  pendingPagerFocus=false;pendingBlankFilterRetryFocus=false
  abortFocusLookup()
  clearLocateNotice()
  abortLoadMore(true)
  resetFilterTail()
  filterText=filter.value
  if(isFilterTailActive())scheduleFilterTail()
  apply()
  if(filter.isConnected&&document.activeElement!==filter)filter.focus({preventScroll:true})
 }
 applyFilterFn=applyFilter
 filter.addEventListener('compositionend',()=>{applyFilter()},{signal})
 filter.addEventListener('keydown',ev=>{
  if(ev.key==='Escape'||(ev.code==='Escape'&&imeEvent(ev))){
   if(filterIme.guard(ev)){
    if(ev.key==='Escape')ev.preventDefault()
    ev.stopPropagation()
   }
  }else if(!filterIme.active&&!imeEvent(ev)){
   filterIme.clearRecent()
  }
 },{signal})
 filter.oninput=ev=>{
  if(filterIme.active||(ev instanceof InputEvent&&ev.isComposing))return
  applyFilter()
 }
 sort.onchange=()=>{pendingRestoredFocusIds=[];abortFocusLookup();clearLocateNotice();filterViewGen++;if(!['rank','favoritedAt','sharedAt','deletedAt'].includes(sort.value))void savePref('sort',sort.value);if(home){selGen++;area.scrollTop=0;void fetchFilesFn?.()}else apply(true)}
 const syncOrderBtn=(el:HTMLButtonElement)=>{
  el.textContent=desc?'↓':'↑'
  const tip=t(desc?'排序方向：降序（点击切换为升序）|Sort order: descending (switch to ascending)|並び順：降順（昇順に切替）':'排序方向：升序（点击切换为降序）|Sort order: ascending (switch to descending)|並び順：昇順（降順に切替）')
  el.title=tip;el.setAttribute('aria-label',tip)
 }
 const arrow=btn(desc?'↓':'↑',()=>{pendingRestoredFocusIds=[];abortFocusLookup();clearLocateNotice();filterViewGen++;desc=!desc;syncOrderBtn(arrow);void savePref('order',desc?'desc':'asc');if(home){selGen++;area.scrollTop=0;void fetchFilesFn?.()}else apply(true)},'icon')
 syncOrderBtn(arrow)
 const syncViewBtn=(el:HTMLButtonElement)=>{
  el.setAttribute('aria-pressed',String(grid))
  const tip=t(grid?'当前网格视图（切换为列表视图）|Grid view (switch to list view)|グリッド表示（リスト表示へ切替）':'当前列表视图（切换为网格视图）|List view (switch to grid view)|リスト表示（グリッド表示へ切替）')
  el.title=tip;el.setAttribute('aria-label',tip)
 }
 const viewBtn=btn('▦',()=>{grid=!grid;vStart=-1;vEnd=-1;syncViewBtn(viewBtn);void savePref('layout',grid?'grid':'list');draw()},'icon','视图|View|表示')
 syncViewBtn(viewBtn)
 toolbar.className='row toolbar';tools.className='row tools';crumb.className='row crumbs'
 toolbar.append(crumb,sort,arrow,viewBtn,inspectBtn)
 if(searchScope)toolbar.append(searchScope)
 if(search)toolbar.append(type)
 if(page==='recent'){sort.hidden=true;arrow.hidden=true}
 const newFolderBtn:HTMLButtonElement|null=home?btn('＋',()=>{if(folderWriteBlocked()){toast(t(folderWriteHint()),true);return}create(parent,newFolderBtn,makeMutCtx(),currentUploadTargetLabel())},'icon',newFolder):null
 const syncNewFolderBtn=()=>{
  if(newFolderBtn)newFolderBtn.hidden=newFolderBtn.disabled=folderWriteBlocked()
 }
 syncNewFolderBtn()
 if(newFolderBtn)toolbar.append(newFolderBtn)
 const clearTrashLabel='清空回收站|Empty trash|ゴミ箱を空にする'
 const clearTrashBtn=trash&&!parent?btn(clearTrashLabel,()=>{
  const ownedItems=items.filter(y=>!y.permission||y.permission==='owner')
  const hasShared=items.some(y=>Boolean(y.shareRootId)||(y.permission&&y.permission!=='owner'))
  const isFiltered=Boolean(filterText.trim()||type.value)
  const parts:string[]=[
   t('将彻底删除您本人回收站中的全部项目（含已移入回收站的文件夹内所有内容），此操作不可恢复。|This permanently deletes all items in your personal trash (including all contents inside trashed folders) and cannot be undone.|ご自身のゴミ箱内のすべての項目（ゴミ箱に入れたフォルダ内の全内容を含む）を完全に削除します。この操作は元に戻せません。')
  ]
  if(isFiltered){
   parts.push(t('注意：清空将删除您本人回收站的全部内容，不仅限于当前筛选显示的项目。|Note: emptying deletes your entire personal trash, not only the currently filtered items.|注意：現在の絞り込み表示に関係なく、ご自身のゴミ箱全体が空になります。'))
  }
  if(hasShared){
   parts.push(t('您在他人共享文件夹中删除的项目不受影响。|Items you deleted in others’ shared folders are not affected.|他人の共有フォルダ内で削除した項目には影響しません。'))
  }
  const detailMsg=parts.join(' ')
  const ctx=makeMutCtx()
  ask(clearTrashLabel,detailMsg,async()=>{
   const ownedIds=ownedItems.map(y=>y.id)
   await del('/trash')
   ctx.onRefresh(ownedIds,true)
   notifySpaceAndFilesChanged()
   toast(t(hasShared?'已清空您本人的回收站；您在他人共享文件夹中删除的项目未受影响。|Emptied your personal trash. Items you deleted in others’ shared folders were not affected.|ご自身のゴミ箱を空にしました（他人の共有フォルダ内で削除した項目は対象外です）。':'已清空回收站。|Trash emptied.|ゴミ箱を空にしました。'))
  },()=>{if(!signal.aborted&&!ctx.isStaleView?.())focusAfterListAction()})
 },'danger'):null
 if(clearTrashBtn){clearTrashBtn.hidden=true;toolbar.append(clearTrashBtn)}
 const syncFolderChrome=(nextItems:Entry[])=>{
  if(clearTrashBtn){
   const hasOwned=nextItems.some(y=>!y.permission||y.permission==='owner')
   clearTrashBtn.hidden=!hasOwned
   clearTrashBtn.disabled=!hasOwned
  }
  if(page==='shared'){
   readonlyBanner.replaceChildren(h('span','wrap',t('「与我共享」中的文件夹不占用您的个人配额；上传至他人可写共享文件夹的内容计入该文件夹所有者的配额。|Folders shared with you do not use your personal quota; uploads into a writable shared folder count toward the folder owner’s quota.|「共有された項目」のフォルダはご自身の容量を消費しません。書き込み可能な共有フォルダへのアップロードはフォルダ所有者の容量に計上されます。')))
   readonlyBanner.hidden=false
  }else if(trash&&parent&&currentFolder){
   const l=lang()
   const fname=currentFolder.name
   if(currentFolder.shareRootId){
    const ro=currentFolder.permission==='read'
    const own=currentFolder.ownerName||''
    const msg=ro
     ?(l==='en'?`Read-only shared folder "${fname}": you cannot restore deleted items yourself; contact the folder owner if recovery is needed.`:l==='ja'?`読み取り専用の共有フォルダ「${fname}」：削除済み項目を自分で復元できません。必要な場合はフォルダ所有者にご連絡ください。`:`共享文件夹「${fname}」当前为只读，无法自行还原已删除项目；如需恢复请联系文件夹所有者。`)
     :(own
      ?(l==='en'?`Shared folder trash (${fname}, owned by ${own}): shows only items you deleted while keeping write access. Restore returns them to their original location (or shared root if missing); you cannot view others’ deletions, delete forever, or empty trash.`:l==='ja'?`共有フォルダのゴミ箱（「${fname}」・所有者 ${own}）：編集権限のある状態で自分が削除した項目のみ表示され、元の場所（欠損時は共有ルート）へ復元できます。他者の削除項目閲覧・完全削除・空にする操作はできません。`:`共享文件夹回收站（「${fname}」，所有者：${own}）：仅显示您本人删除且仍具编辑权限的项目，可直接还原至原位置（原目录已删时还原至共享根）；不可查看他人删除项，也不能彻底删除或清空。`)
      :(l==='en'?`Shared folder trash (${fname}): shows only items you deleted while keeping write access. Restore returns them to their original location (or shared root if missing); you cannot view others’ deletions, delete forever, or empty trash.`:l==='ja'?`共有フォルダのゴミ箱（「${fname}」）：編集権限のある状態で自分が削除した項目のみ表示され、元の場所（欠損時は共有ルート）へ復元できます。他者の削除項目閲覧・完全削除・空にする操作はできません。`:`共享文件夹回收站（「${fname}」）：仅显示您本人删除且仍具编辑权限的项目，可直接还原至原位置（原目录已删时还原至共享根）；不可查看他人删除项，也不能彻底删除或清空。`))
    readonlyBanner.replaceChildren(h('span','wrap',msg),row(btn(backToFolderLabel,()=>go('files/'+id(parent)),'outline')))
   }else{
    const msg=l==='en'?`Showing trashed items from folder "${fname}".`:l==='ja'?`フォルダ「${fname}」からゴミ箱へ移動された項目を表示しています。`:`当前显示文件夹「${fname}」内移入回收站的项目。`
    readonlyBanner.replaceChildren(h('span','wrap',msg),row(btn(backToFolderLabel,()=>go('files/'+id(parent)),'outline'),btn('全部回收站|All trash|すべてのゴミ箱',()=>go('trash'),'outline')))
   }
   readonlyBanner.hidden=false
  }else if(trash&&!parent){
   const l=lang()
   const retentionText=trashRetentionDays!==null
    ?(l==='en'?`Items in Trash are permanently deleted automatically after ${trashRetentionDays} day(s) and still count toward your storage quota.`:l==='ja'?`ごみ箱内の項目は ${trashRetentionDays} 日後に自動で完全削除されます。削除されるまで容量に計上されます。`:`回收站中的文件会在 ${trashRetentionDays} 天后自动彻底删除，仍计入您的空间。`)
    :t('回收站中的文件会在保留期满后自动彻底删除，仍计入您的空间。|Items in Trash are permanently deleted automatically when the retention period ends and still count toward your storage quota.|ごみ箱内の項目は保持期間の満了後に自動で完全削除されます。削除されるまで容量に計上されます。')
   const hasSharedTrashItems=nextItems.some(y=>Boolean(y.shareRootId)||(y.permission&&y.permission!=='owner'))
   const sharedMixText=hasSharedTrashItems
    ?t('包含您在他人可写共享文件夹中删除的项目：您可直接还原这些项目至原位置，但不能彻底删除或清空它们。|Includes items you deleted in others’ writable shared folders: you can restore them, but cannot delete them forever or empty them from trash.|他人の書き込み可能な共有フォルダ内で自分が削除した項目が含まれています。復元は可能ですが、完全削除やゴミ箱を空にする操作の対象外です。')
    :''
   readonlyBanner.replaceChildren(h('span','wrap',sharedMixText?retentionText+' '+sharedMixText:retentionText))
   readonlyBanner.hidden=false
  }else if(home&&currentFolder?.shareRootId){
   const own=currentFolder.ownerName||''
   const l=lang()
   const barMsg=isReadOnlyDir()
    ?(own
      ?(l==='en'?`Shared by ${own} (Read-only) — creating, uploading, and modifying are disabled.`:l==='ja'?`${own} から共有（読取専用）— 作成・アップロード・変更はできません。`:`由「${own}」共享（只读）— 当前共享文件夹为只读，无法新建、上传或修改。`)
      :t(readOnlyDirText))
    :(own
      ?(l==='en'?`Shared by ${own} (Read & write) — uploads here count toward the folder owner’s quota.`:l==='ja'?`${own} から共有（読み書き可能）— ここへのアップロードはフォルダ所有者の容量に計上されます。`:`由「${own}」共享（读写）— 在此上传的内容计入该文件夹所有者的配额。`)
      :t('共享文件夹（读写）— 在此上传的内容计入该文件夹所有者的配额。|Shared folder (Read & write) — uploads here count toward the folder owner’s quota.|共有フォルダ（読み書き可能）— ここへのアップロードはフォルダ所有者の容量に計上されます。'))
   const barBtns:HTMLButtonElement[]=[]
   if(!isReadOnlyDir()){
    const trashRoot=currentFolder.shareRootId||currentFolder.id
    barBtns.push(btn(sharedTrashLabel,()=>go('trash/'+id(trashRoot)),'outline'))
   }
   if(currentFolder.shareId){
    const cf=currentFolder
    barBtns.push(btn(leaveShareLabel,()=>leaveCurrentShare(cf),'outline'))
   }
   const barInfo=h('div','stack shareBannerInfo',h('span','wrap',barMsg))
   if(typeof currentFolder.shareNote==='string'&&currentFolder.shareNote.trim()){
    const noteEl=h('p','shareNoteBanner wrap')
    noteEl.append(h('strong','',t('附言：|Note: |メモ：')),document.createTextNode(currentFolder.shareNote))
    barInfo.append(noteEl)
   }
   readonlyBanner.replaceChildren(barInfo,...(barBtns.length?[row(...barBtns)]:[]))
   readonlyBanner.hidden=false
  }else{
   readonlyBanner.replaceChildren()
   readonlyBanner.hidden=true
  }
  syncNewFolderBtn()
  emitFolderState()
 }
 const renderBreadcrumbs=(crumbs?:Entry[],fallbackName='')=>{
  const inSharedDir=home&&Boolean(currentFolder?.shareRootId)
  if(trash&&parent&&currentFolder){
   const sharedTrash=Boolean(currentFolder.shareRootId)
   crumb.replaceChildren(link(sharedTrash?views.shared:views.files,sharedTrash?'shared':'files'))
   for(const c of crumbs||[])if(c.id)crumb.append('›',link(c.name,'files/'+id(c.id)))
   crumb.append('›',h('strong','',t(labels.trash)))
  }else{
   crumb.replaceChildren(link(inSharedDir?views.shared:root,inSharedDir?'shared':home?'files':arg?(page+'/'+id(arg)+(activeParent?'/'+id(activeParent):'')):page))
   for(const c of crumbs||[])if(c.id)crumb.append('›',link(c.name,'files/'+id(c.id)))
   if(fallbackName)crumb.append('›',h('strong','',fallbackName))
   if(search)crumb.append('›',h('strong','',arg))
  }
 }
 const announceShareTransition=(prevFolder:Listing['current'],nextFolder:Listing['current'])=>{
  if(!prevFolder||!nextFolder||prevFolder.id!==nextFolder.id)return
  const permChanged=(prevFolder.permission||'')!==(nextFolder.permission||'')
  const rootChanged=(prevFolder.shareRootId||'')!==(nextFolder.shareRootId||'')
  if(!permChanged&&!rootChanged)return
  let msg=''
  if(rootChanged&&nextFolder.shareRootId){
   msg=nextFolder.permission==='read'
    ?t('原共享路径已变更或结束；当前目录仍通过其他有效共享路径访问，已同步更新路径并将权限切换为只读。|The previous share path changed or ended. This folder remains accessible through another active share; path updated and permissions are now read-only.|以前の共有経路が変更または終了しました。別の有効な共有経路でアクセス継続中（経路を更新し読み取り専用へ変更）。')
    :t('原共享路径已变更或结束；当前目录仍通过其他有效共享路径访问，已同步更新路径与权限。|The previous share path changed or ended. This folder remains accessible through another active share; path and permissions have been updated.|以前の共有経路が変更または終了しました。別の有効な共有経路でアクセス継続中（経路と権限を更新済み）。')
  }else if(permChanged){
   if(nextFolder.permission==='read'){
    msg=trash
     ?t('当前共享文件夹权限已变为只读，无法查看或自行还原已删除项目。|This shared folder is now read-only; viewing or restoring deleted items is disabled.|この共有フォルダは読み取り専用に変更されました。削除済み項目の閲覧・復元は無効になりました。')
     :t('当前共享文件夹权限已变为只读，新建、上传、编辑与删除操作已停用。|This shared folder is now read-only; creating, uploading, editing, and deleting have been disabled.|この共有フォルダは読み取り専用に変更されました。作成・アップロード・編集・削除は無効になりました。')
   }else if(nextFolder.permission==='write'){
    msg=t('当前共享文件夹权限已更新为读写。|This shared folder now grants read & write access.|この共有フォルダの権限が読み書き可能に更新されました。')
   }
  }
  if(!msg)return
  if(nextFolder.permission==='read')readOnlyNotice++
  toast(msg,nextFolder.permission==='read')
  announce(msg)
 }
 const captureShareChromeFocus=()=>{
  const activeEl=document.activeElement instanceof HTMLElement?document.activeElement:null
  const focusBanner=Boolean(activeEl&&readonlyBanner.contains(activeEl))
  const focusNewFolder=Boolean(newFolderBtn&&activeEl===newFolderBtn)
  const focusCrumb=Boolean(activeEl&&crumb.contains(activeEl))
  const focusTools=Boolean(activeEl&&activeEl!==filter&&tools.contains(activeEl))
  const focusPane=Boolean(activeEl&&pane.contains(activeEl))
  return {
   focusBanner,
   bannerLabel:focusBanner?(activeEl?.textContent||''):'',
   focusNewFolder,
   focusCrumb,
   crumbHref:focusCrumb?(activeEl?.getAttribute('href')||''):'',
   focusTools,
   toolKind:focusTools?(activeEl?.classList.contains('enterSelect')?'enter':activeEl?.classList.contains('exitSelect')?'exit':activeEl?.classList.contains('selectAll')?'all':'btn'):'',
   toolLabel:focusTools?(activeEl?.textContent||''):'',
   focusPane,
   paneEntryId:pane.dataset.entryId||'',
   paneFocusKey:focusPane?(activeEl?.dataset.paneFocus||''):'',
   paneRetryKey:focusPane?(activeEl?.dataset.paneRetry||''):'',
   paneSection:focusPane?(activeEl?.closest<HTMLElement>('[data-pane-section]')?.dataset.paneSection||''):'',
   paneClose:focusPane&&Boolean(activeEl?.classList.contains('end')&&activeEl?.classList.contains('icon')),
   paneAria:focusPane?(activeEl?.getAttribute('aria-label')||''):'',
   paneLabel:focusPane?(activeEl?.textContent||''):''
  }
 }
 const restoreShareChromeFocus=(snap:ReturnType<typeof captureShareChromeFocus>)=>{
  if(document.querySelector('dialog'))return
  if(snap.focusNewFolder&&(!newFolderBtn||newFolderBtn.hidden||newFolderBtn.disabled)){
   ;(crumb.querySelector<HTMLElement>('a')||filter)?.focus({preventScroll:true})
  }else if(snap.focusBanner){
   const m=snap.bannerLabel?Array.from(readonlyBanner.querySelectorAll<HTMLElement>('button:not(:disabled)')).find(b=>b.textContent===snap.bannerLabel):null
   ;(m||readonlyBanner.querySelector<HTMLElement>('button:not(:disabled)')||crumb.querySelector<HTMLElement>('a')||filter)?.focus({preventScroll:true})
  }else if(snap.focusCrumb){
   const m=snap.crumbHref?Array.from(crumb.querySelectorAll<HTMLElement>('a')).find(a=>a.getAttribute('href')===snap.crumbHref):null
   ;(m||crumb.querySelector<HTMLElement>('a')||filter)?.focus({preventScroll:true})
  }else if(snap.focusTools){
   if(isSelecting()){
    const m=snap.toolKind==='exit'?tools.querySelector<HTMLElement>('.exitSelect'):snap.toolKind==='all'?tools.querySelector<HTMLElement>('.selectAll'):Array.from(tools.querySelectorAll<HTMLElement>('button:not(:disabled)')).find(b=>b.textContent===snap.toolLabel)
    ;(m||tools.querySelector<HTMLElement>('.exitSelect')||filter)?.focus({preventScroll:true})
   }else if(snap.toolKind==='enter'&&enterSelectBtn.isConnected&&!enterSelectBtn.hidden){
    enterSelectBtn.focus({preventScroll:true})
   }else if(filter.isConnected){
    filter.focus({preventScroll:true})
   }
  }else if(snap.focusPane){
   if(!pane.hidden&&snap.paneEntryId&&focus?.id===snap.paneEntryId){
    const m=(snap.paneFocusKey?pane.querySelector<HTMLElement>(`[data-pane-focus="${snap.paneFocusKey}"]`):null)
     ||(snap.paneRetryKey?(pane.querySelector<HTMLElement>(`[data-pane-retry="${snap.paneRetryKey}"]`)||pane.querySelector<HTMLElement>(`[data-pane-focus="${snap.paneRetryKey}"]`)):null)
     ||(snap.paneClose?pane.querySelector<HTMLElement>('.end.icon'):null)
     ||(snap.paneAria?(Array.from(pane.querySelectorAll<HTMLElement>('button:not(:disabled),a')).find(b=>b.getAttribute('aria-label')===snap.paneAria)||(snap.paneSection?pane.querySelector<HTMLElement>(`[data-pane-focus="${snap.paneSection}"]`):null)):null)
     ||(!snap.paneAria&&snap.paneLabel?Array.from(pane.querySelectorAll<HTMLElement>('button:not(:disabled),a')).find(b=>b.textContent===snap.paneLabel):null)
    ;(m||pane.querySelector<HTMLElement>('.end.icon')||filter)?.focus({preventScroll:true})
   }else if(!pane.hidden&&!snap.paneEntryId&&!focus){
    const m=snap.paneClose?pane.querySelector<HTMLElement>('.end.icon'):(snap.paneLabel?Array.from(pane.querySelectorAll<HTMLElement>('button:not(:disabled),a')).find(b=>b.textContent===snap.paneLabel):null)
    ;(m||pane.querySelector<HTMLElement>('.end.icon')||filter)?.focus({preventScroll:true})
   }else if(filter.isConnected){
    filter.focus({preventScroll:true})
   }
  }
 }
 const syncShareStateFromPage=(r:Listing,freshItems?:Entry[])=>{
  const prevFolder=currentFolder
  if(!r.current)return {changed:false,prevFolder}
  const nextFolder=r.current
  const permChanged=(prevFolder?.permission||'')!==(nextFolder.permission||'')
  const rootChanged=(prevFolder?.shareRootId||'')!==(nextFolder.shareRootId||'')
  const shareIdChanged=(prevFolder?.shareId||'')!==(nextFolder.shareId||'')
  const metaChanged=permChanged||rootChanged||shareIdChanged
   ||(prevFolder?.ownerName||'')!==(nextFolder.ownerName||'')
   ||(prevFolder?.shareNote||'')!==(nextFolder.shareNote||'')
   ||(prevFolder?.sharedAt||'')!==(nextFolder.sharedAt||'')
  if(!metaChanged)return {changed:false,prevFolder}
  const prevRoot=prevFolder?.shareRootId||''
  currentFolder=nextFolder
  if(Array.isArray(r.breadcrumbs))currentCrumbs=r.breadcrumbs
  syncFolderChrome(items)
  renderBreadcrumbs(Array.isArray(r.breadcrumbs)?r.breadcrumbs:currentCrumbs)
  const shareChanged=permChanged||rootChanged||shareIdChanged
  if(shareChanged){
   const freshById=new Map<string,Entry>()
   for(const fi of freshItems||[])freshById.set(fi.id,fi)
   const nextPerm=nextFolder.permission
   const nextRoot=nextFolder.shareRootId||undefined
   const patchEntry=(it:Entry)=>{
    const fresh=freshById.get(it.id)
    if(fresh){
     if(fresh.permission)it.permission=fresh.permission
     it.shareRootId=fresh.shareRootId||undefined
     if(fresh.shareId)it.shareId=fresh.shareId
     return
    }
    if(!it.shareRootId||it.shareRootId===prevRoot){
     if(nextPerm)it.permission=nextPerm
     it.shareRootId=nextRoot
    }
   }
   for(const it of items)patchEntry(it)
   for(const it of filterExtra)patchEntry(it)
   clearDetails()
  }
  return {changed:shareChanged,prevFolder}
 }
 const triggerCopyViewAndSpaceRefresh=()=>{
  notifySpaceAndFilesChanged()
  if(isViewStale()){
   if(state.user?.id)window.dispatchEvent(new CustomEvent('fileschanged',{detail:{uid:state.user.id,reason:'change',resync:true}}))
   return
  }
  if(mountedOnce&&table.isConnected)scheduleSilentRefresh({reason:'change',resync:true,opaque:true,immediate:true})
  else void fetchFilesFn?.()
 }
 const renderCopyBanner=(rawJobs:CopyJobSummary[]|undefined,opts?:{announceCompletion?:boolean})=>{
  const activeCopyJobs:CopyJobSummary[]=home&&Array.isArray(rawJobs)?rawJobs:[]
  const hadActive=activeCopyJobIds.size>0
  const prevSig=lastCopyJobsSig
  activeCopyJobIds.clear()
  for(const cj of activeCopyJobs){
   if(cj?.id)activeCopyJobIds.add(cj.id)
  }
  const nextSig=activeCopyJobs
   .map(cj=>`${String(cj?.id||'')}:${String(cj?.status||'')}:${Number(cj?.doneItems||0)}:${Number(cj?.skippedItems||0)}:${Number(cj?.failedItems||0)}:${Number(cj?.remainingItems||0)}:${Number(cj?.reservedBytes||0)}`)
   .join('|')
  lastCopyJobsSig=nextSig
  const shouldSyncSpace=Boolean((hadActive&&!activeCopyJobs.length)||(activeCopyJobs.length>0&&nextSig!==prevSig))
  if(shouldSyncSpace&&!isViewStale()){
   const uid=state.user?.id
   window.dispatchEvent(new CustomEvent('spacechanged',{detail:uid?{uid}:{}}))
  }
  if(activeCopyJobs.length){
   const l=lang()
   const isSharedDir=Boolean(currentFolder?.shareRootId)
   const rowsEl=activeCopyJobs.map(cj=>{
    const names=Array.isArray(cj.itemNames)&&cj.itemNames.length?cj.itemNames.join(l==='en'?', ':'、'):''
    const stateLabel=cj.status==='paused'
     ?'复制已暂停|Copy paused|コピー一時停止'
     :cj.status==='queued'
      ?'等待复制|Copy queued|コピー待機中'
      :cj.status==='running'
       ?'复制中|Copying|コピー中'
       :'状态待确认|Status unknown|状態不明'
    const stateTag=h('span','stateTag warn poolTag',t(stateLabel))
    const skippedCnt=typeof cj.skippedItems==='number'&&cj.skippedItems>0?cj.skippedItems:0
    const failedCnt=typeof cj.failedItems==='number'&&cj.failedItems>0?cj.failedItems:0
    const detailParts:string[]=[
     l==='en'
      ?`${cj.doneItems}/${cj.totalItems} item(s) completed, ${cj.remainingItems} remaining`
      :l==='ja'
       ?`${cj.doneItems}/${cj.totalItems} 件完了・残り ${cj.remainingItems} 件`
       :`已完成 ${cj.doneItems}/${cj.totalItems} 项，剩余 ${cj.remainingItems} 项`
    ]
    if(skippedCnt>0){
     detailParts.push(l==='en'?`${skippedCnt} skipped`:l==='ja'?`スキップ ${skippedCnt} 件`:`已跳过 ${skippedCnt} 项`)
    }
    if(failedCnt>0){
     detailParts.push(l==='en'?`${failedCnt} failed`:l==='ja'?`失敗 ${failedCnt} 件`:`失败 ${failedCnt} 项`)
    }
    if(cj.reservedBytes>0){
     detailParts.push(isSharedDir
      ?(l==='en'?`Owner quota reserved ${size(cj.reservedBytes)}`:l==='ja'?`所有者容量予約 ${size(cj.reservedBytes)}`:`目标所有者预占 ${size(cj.reservedBytes)}`)
      :(l==='en'?`Reserved ${size(cj.reservedBytes)}`:l==='ja'?`予約 ${size(cj.reservedBytes)}`:`本人预占 ${size(cj.reservedBytes)}`))
    }
    const summaryText=detailParts.join(' · ')+(names?(l==='en'?` (${names})`:`（${names}）`):'')
    const refreshBtn=btn('刷新|Refresh|更新',()=>{
     const uid=state.user?.id
     window.dispatchEvent(new CustomEvent('spacechanged',{detail:uid?{uid}:{}}))
     if(mountedOnce&&table.isConnected)scheduleSilentRefresh({reason:'change',resync:true,opaque:true,immediate:true})
     else void fetchFilesFn?.()
    },'outline')
    refreshBtn.dataset.copyJobId=cj.id
    refreshBtn.dataset.copyBtn='refresh'
    let cancelBtn:HTMLButtonElement|null=null
    if(cj.canCancel){
     const cb=btn('取消复制|Cancel copy|コピーを中止',()=>{
      if(cancellingCopyJobs.has(cj.id))return
      ask('取消后台复制|Cancel background copy|バックグラウンドコピーを中止',t(isSharedDir
       ?'取消后已复制完成的文件将保留，未完成项目的目标所有者配额预占会立即释放（不涉及您的个人配额）。|Already-copied files remain intact, and unused quota reservations on the destination folder owner’s quota will be released immediately (does not affect your personal quota).|コピー済みのファイルは保持され、未完了項目に対する保存先所有者の予約容量は直ちに解放されます（ご自身の個人容量には影響しません）。'
       :'取消后已复制完成的文件将保留，未完成项目的本人配额预占会立即释放。|Already-copied files remain intact, and unused quota reservations on your personal quota will be released immediately.|コピー済みのファイルは保持され、未完了項目に対するご自身の予約容量は直ちに解放されます。'),async()=>{
       if(cancellingCopyJobs.has(cj.id))return
       cancellingCopyJobs.add(cj.id)
       if(cb.isConnected)cb.disabled=true
       try{
        const res=await post<{id?:string;status?:string;releasedBytes?:number;doneItems?:number}>('/files/copy-jobs/'+id(cj.id)+'/cancel')
        triggerCopyViewAndSpaceRefresh()
        if(!res||typeof res!=='object'||res.status!=='cancelled'){
         toast(t('未收到服务器明确的取消确认，无法确认取消是否已生效（未自动重试）；已触发刷新，请核实目录状态与空间用量。|Did not receive explicit cancellation confirmation from the server (not retried automatically). A refresh has been triggered—verify the folder and space usage.|サーバーから明確な中止確認を受信できませんでした（自動再試行なし）。一覧と容量を更新して状態を確認してください。'),true)
         return
        }
        const doneN=typeof res.doneItems==='number'&&Number.isFinite(res.doneItems)&&res.doneItems>0?Math.trunc(res.doneItems):0
        const relB=typeof res.releasedBytes==='number'&&Number.isFinite(res.releasedBytes)&&res.releasedBytes>0?res.releasedBytes:0
        const cl=lang()
        const doneMsg=doneN>0&&relB>0
         ?(cl==='en'?`Background copy cancelled: kept ${doneN} completed item(s) and released ${size(relB)} unused reservation.`:cl==='ja'?`バックグラウンドコピーを中止しました：完了済み ${doneN} 件を保持し、未使用の予約容量 ${size(relB)} を解放しました。`:`已取消后台复制：已保留已完成 ${doneN} 项，并释放未用预占 ${size(relB)}。`)
         :relB>0
          ?(cl==='en'?`Background copy cancelled and released ${size(relB)} unused reservation.`:cl==='ja'?`バックグラウンドコピーを中止し、未使用の予約容量 ${size(relB)} を解放しました。`:`已取消后台复制并释放未用预占 ${size(relB)}。`)
          :doneN>0
           ?(cl==='en'?`Background copy cancelled; kept ${doneN} completed item(s).`:cl==='ja'?`バックグラウンドコピーを中止しました（完了済み ${doneN} 件を保持）。`:`已取消后台复制（已保留已完成 ${doneN} 项）。`)
           :t('已取消后台复制并释放未用预占。|Background copy cancelled and unused reservation released.|バックグラウンドコピーを中止し、未使用の予約容量を解放しました。')
        toast(doneMsg)
       }catch(err){
        if(err instanceof ApiError&&err.status===401)return
        if(err instanceof ApiError&&err.status===409){
         triggerCopyViewAndSpaceRefresh()
         toast(t('该后台复制任务已完成或已取消，已刷新目录与空间用量。|This background copy job has already finished or been cancelled; refreshed the folder and space usage.|このバックグラウンドコピーはすでに完了または中止済みです。フォルダ一覧と容量を更新しました。'))
         return
        }
        if(err instanceof ApiError&&err.status===404){
         triggerCopyViewAndSpaceRefresh()
         toast(t('未找到该复制任务，已刷新最新状态。|This copy job was not found; refreshed to the latest status.|このコピータスクが見つかりませんでした。最新状態に更新しました。'))
         return
        }
        if(isUncertainCopyResponse(err)){
         triggerCopyViewAndSpaceRefresh()
         toast(t('未收到服务器完整响应，无法确认取消是否已生效（未自动重试）；已触发刷新，请核实目录状态与空间用量。|Did not receive a complete server response; it is uncertain whether cancellation took effect (not retried automatically). A refresh has been triggered—verify the folder and space usage.|サーバーから完全な応答を受信できなかったため、中止が反映されたか確認できません（自動再試行なし）。一覧と容量を更新して状態を確認してください。'),true)
         return
        }
        throw err
       }finally{
        cancellingCopyJobs.delete(cj.id)
        for(const liveBtn of copyBanner.querySelectorAll<HTMLButtonElement>('button[data-copy-btn="cancel"]')){
         if(liveBtn.dataset.copyJobId===cj.id)liveBtn.disabled=false
        }
       }
      },()=>{
       if(isViewStale()||document.querySelector('dialog[open]'))return
       const nextCopyBtn=!copyBanner.hidden?copyBanner.querySelector<HTMLElement>('button:not(:disabled)'):null
       if(nextCopyBtn)nextCopyBtn.focus({preventScroll:true})
       else focusAfterListAction()
      })
     },'outline')
     cb.dataset.copyJobId=cj.id
     cb.dataset.copyBtn='cancel'
     if(cancellingCopyJobs.has(cj.id))cb.disabled=true
     cancelBtn=cb
    }
    return h('div','row copyJobRow',stateTag,h('span','wrap copyJobSummary',summaryText),h('div','row copyJobOps',refreshBtn,cancelBtn))
   })
   copyBanner.replaceChildren(...rowsEl)
   copyBanner.hidden=false
  }else{
   copyBanner.hidden=true
   copyBanner.replaceChildren()
   if(hadActive&&opts?.announceCompletion){
    announce(t('当前目录的后台复制任务已结束，目录与空间用量已同步更新；请核对实际复制结果。|Background copy tasks in this folder have ended; the folder listing and space usage have been updated—verify the final copied items.|このフォルダのバックグラウンドコピーが終了し、一覧と容量を更新しました。実際のコピー結果をご確認ください。'))
   }
  }
 }
 const emitFolderListUpdated=()=>{
  if(!home||isViewStale())return
  const combined=filterExtra.length?[...items,...filterExtra]:items
  window.dispatchEvent(new CustomEvent('folderlistupdated',{detail:{
   uid:state.user?.id||'',
   parent,
   items:combined,
   complete:!pageHasMore&&!filterText
  }}))
 }
 const applyListing=async(r:Listing,preserve:boolean,reqSignal?:AbortSignal,expectedGen?:number,refreshedFilterTail?:{extra:Entry[];hasMore:boolean;cursor:string;checked:boolean;err:string},opts?:{suppressShareNotice?:boolean})=>{
  let fallbackName=''
  if(home&&parent&&!r.breadcrumbs?.some(x=>x.id===parent)){
   fallbackName=String((await api(filePath(parent),'GET',undefined,reqSignal)).name||'')
   if(reqSignal?.aborted||isViewStale()||(expectedGen!==undefined&&expectedGen!==listGen))return false
  }
  if(reqSignal?.aborted||isViewStale()||(expectedGen!==undefined&&expectedGen!==listGen))return false
  const prevFolder=currentFolder
  currentFolder=r.current
  currentCrumbs=r.breadcrumbs||[]
  skewUnreliable=false;skewStale=false
  hideStaleNotice()
  const nextItems=r.items||[]
  syncFolderChrome(nextItems)
  items=nextItems
  if(home){
   pageHasMore=Boolean(r.hasMore&&r.nextCursor)
   pageCursor=pageHasMore?String(r.nextCursor):''
   loadMoreErr=''
  }else{
   pageHasMore=false;pageCursor='';loadMoreErr=''
  }
  resetFilterTail()
  if(home&&filterText&&pageHasMore&&pageCursor&&refreshedFilterTail){
   filterExtra=refreshedFilterTail.extra
   filterHasMore=refreshedFilterTail.hasMore
   filterCursor=refreshedFilterTail.cursor
   filterChecked=refreshedFilterTail.checked
   filterErr=refreshedFilterTail.err
  }
  if(preserve){
   const liveKeys=new Set<string>(nextItems.map(detailKey))
   for(const ex of filterExtra)liveKeys.add(detailKey(ex))
   for(const k of Array.from(detailCache.keys())){
    if(!liveKeys.has(k))detailCache.delete(k)
   }
   if(detailLoadingKey&&!liveKeys.has(detailLoadingKey))abortDetailFetch()
   if(pendingPaneRetry&&!liveKeys.has(pendingPaneRetry.key))pendingPaneRetry=null
  }else{
   clearDetails()
  }
  renderCopyBanner(r.copyJobs,{announceCompletion:preserve})
  searchIncomplete=Boolean(search&&(r.incomplete||r.timedOut))
  if(searchIncomplete){
   const warnMsg=items.length
    ?'搜索超过 3 秒，已先显示找到的部分结果，结果可能不完整。可缩小搜索范围或输入更具体的关键词后重试。|Search exceeded 3 seconds. Showing partial results found so far; results may be incomplete. Narrow the scope or use a more specific keyword and retry.|検索が3秒を超えたため、これまでに一致した一部の結果を表示しています（結果が不完全な可能性があります）。範囲を絞るか、より具体的なキーワードで再試行してください。'
    :'搜索超过 3 秒，结果可能不完整；3 秒内暂未查到匹配项，不代表没有符合条件的文件。可缩小搜索范围或输入更具体的关键词后重试。|Search exceeded 3 seconds; results may be incomplete. No matches were returned within 3 seconds (matching files may still exist). Narrow the scope or use a more specific keyword and retry.|検索が3秒を超えたため、結果が不完全な可能性があります。3秒以内に一致が見つかりませんでした（該当ファイルが存在する可能性があります）。範囲を絞るか、より具体的なキーワードで再試行してください。'
   incompleteBanner.hidden=false
   incompleteBanner.replaceChildren(h('span','wrap',t(warnMsg)),btn(retry,()=>void fetchFilesFn?.(),'outline'))
  }else{
   incompleteBanner.hidden=true
   incompleteBanner.replaceChildren()
  }
  renderBreadcrumbs(r.breadcrumbs,fallbackName)
  apply(preserve)
  emitFolderListUpdated()
  if(preserve&&!opts?.suppressShareNotice)announceShareTransition(prevFolder,currentFolder)
  return true
 }
 const flushAckEntries=(entries:RefreshAckEntry[],ok:boolean,appliedCursor='')=>{for(const a of entries){try{a.fn(ok,appliedCursor||undefined)}catch{}}}
 const cancelRefreshTimers=()=>{
  if(refreshTimer){clearTimeout(refreshTimer);refreshTimer=0}
  if(refreshRetryTimer){clearTimeout(refreshRetryTimer);refreshRetryTimer=0}
 }
 const isUrgentRefresh=(p:PendingRefresh)=>p.resync||p.reason==='revoke'||p.reason==='share'
 const refreshCoalesceDelay=()=>home&&(items.length>FOLDER_PAGE_SIZE||isFilterTailActive())?400:150
 const mergePendingRefresh=(req:{reason?:string;resync?:boolean;targetCursor?:string;opaque?:boolean;ack?:(ok:boolean,appliedCursor?:string)=>void})=>{
  const cleanCur=isCursorId(req.targetCursor)?req.targetCursor:''
  const reason=req.reason||'change'
  const resync=Boolean(req.resync)
  const isOpaque=Boolean(req.opaque)||(!cleanCur&&!resync)
  if(!pendingRefresh){
   pendingRefresh={reason,resync,targetCursor:cleanCur,hasOpaque:isOpaque,acks:req.ack?[{targetCursor:cleanCur,resync,fn:req.ack}]:[]}
   return
  }
  if(fileReasonPriority(reason)>fileReasonPriority(pendingRefresh.reason))pendingRefresh.reason=reason
  if(resync)pendingRefresh.resync=true
  if(isOpaque)pendingRefresh.hasOpaque=true
  if(cleanCur&&cursorGreater(cleanCur,pendingRefresh.targetCursor))pendingRefresh.targetCursor=cleanCur
  if(req.ack)pendingRefresh.acks.push({targetCursor:cleanCur,resync,fn:req.ack})
 }
 const clearCoveredPending=(appliedCursor:string)=>{
  if(!pendingRefresh||!appliedCursor)return
  if(!pendingRefresh.hasOpaque&&!pendingRefresh.resync&&pendingRefresh.reason!=='revoke'&&pendingRefresh.reason!=='share'&&pendingRefresh.targetCursor&&!cursorGreater(pendingRefresh.targetCursor,appliedCursor)){
   const covered=pendingRefresh
   pendingRefresh=null
   cancelRefreshTimers()
   flushAckEntries(covered.acks,true,appliedCursor)
  }
 }
 const folderParams=(cursor=''):Record<string,string>=>home?{sort:sort.value,order:desc?'desc':'asc',limit:String(FOLDER_PAGE_SIZE),...(cursor?{cursor}:{})}:search?{...filters,...(type.value?{type:type.value}:{})}:filters
 signal.addEventListener('abort',()=>{pendingRestoredFocusIds=[];clearDetails();pendingPagerFocus=false;pendingBlankFilterRetryFocus=false;abortLoadMore(false);resetFilterTail();cancelRefreshTimers();listGen++;fetchSeq++;const dropped=pendingRefresh?.acks||[];pendingRefresh=null;flushAckEntries(dropped,false);refreshCtrl?.abort();refreshCtrl=null;fetchCtrl?.abort();fetchCtrl=null})
 const fetchFilterTail=async(append:boolean)=>{
  if(!isFilterTailActive()||initialLoading||isViewStale())return
  if(skewUnreliable){if(skewStale)guardUnreliableList();else needsFilterResume=true;return}
  if(refreshInFlight){needsFilterResume=true;filterErr='';return}
  if(filterLoading)return
  if(append&&(!filterHasMore||!filterCursor))return
  const gen=listGen,seq=filterSeq,reqFilter=filterText,reqSort=sort.value,reqDesc=desc
  const reqCursor=append?filterCursor:pageCursor
  if(!reqCursor)return
  if(filterTimer){clearTimeout(filterTimer);filterTimer=0}
  filterCtrl?.abort()
  if(filterByteLen(reqFilter)>FOLDER_FILTER_MAX_BYTES){
   filterCtrl=null;filterLoading=false;offlineDuringFilter=false;filterErr='';filterChecked=true;filterHasMore=false;filterCursor=''
   if(!append)filterExtra=[]
   renderVirtualRows(true)
   renderPager()
   updateStatus()
   return
  }
  const ctrl=new AbortController()
  filterCtrl=ctrl
  filterLoading=true
  offlineDuringFilter=false
  filterErr=''
  needsFilterResume=false
  if(!append){filterExtra=[];filterCursor='';filterHasMore=false;filterChecked=false}
  if(!visible.length)renderVirtualRows(true)
  renderPager()
  const manualPager=pendingPagerFocus||pendingBlankFilterRetryFocus
  updateStatus()
  let pagerSynced=false
  try{
   const r=await files(parent,{sort:reqSort,order:reqDesc?'desc':'asc',filter:reqFilter,limit:String(FOLDER_PAGE_SIZE),cursor:reqCursor},ctrl.signal)
   if(isViewStale()||ctrl.signal.aborted||gen!==listGen||seq!==filterSeq||reqFilter!==filterText||reqSort!==sort.value||reqDesc!==desc)return
   if(!r||!Array.isArray(r.items))throw new Error(t('服务器返回的分页数据不完整，请重试。|Incomplete page response from server; please retry.|サーバーから不完全なページ応答が返されました。再試行してください。'))
   const rawNextCur=typeof r.nextCursor==='string'?r.nextCursor.trim():''
   if(r.hasMore&&(!rawNextCur||rawNextCur===reqCursor))throw new Error(t('服务器返回的分页游标异常，请重试。|Invalid pagination cursor returned by server; please retry.|サーバーから無効なページカーソルが返されました。再試行してください。'))
   const scrollTop=area.scrollTop,scrollLeft=area.scrollLeft
   const chromeSnap=captureShareChromeFocus()
   const seen=new Set<string>(items.map(y=>y.id))
   for(const y of filterExtra)seen.add(y.id)
   for(const it of r.items){
    if(!seen.has(it.id)){seen.add(it.id);filterExtra.push(it)}
   }
   const shareSync=syncShareStateFromPage(r,r.items)
   filterHasMore=Boolean(r.hasMore&&rawNextCur)
   filterCursor=filterHasMore?rawNextCur:''
   filterChecked=true
   filterLoading=false
   offlineDuringFilter=false
   filterErr=''
   if(append)notePageAppend()
   deferPagerFocus=true
   try{
    preserveTableFocus(()=>{
     apply(true)
     if(append||shareSync.changed){
      area.scrollTop=scrollTop
      area.scrollLeft=scrollLeft
      renderVirtualRows(true)
     }
    })
   }finally{
    deferPagerFocus=false
   }
   if(needsLoadMoreResume&&(!home||Boolean(filterText)||!pageHasMore||!pageCursor))needsLoadMoreResume=false
   if(needsFilterResume&&(!isFilterTailActive()||(filterChecked&&(!filterHasMore||!filterCursor))))needsFilterResume=false
   if(shareSync.changed){
    announceShareTransition(shareSync.prevFolder,currentFolder)
    restoreShareChromeFocus(chromeSnap)
   }
   if(pendingBlankFilterRetryFocus&&!document.querySelector('dialog[open]')){
    pendingBlankFilterRetryFocus=false
    const curAct=document.activeElement
    if(!curAct||curAct===document.body||!curAct.isConnected){
     ;(table.querySelector<HTMLElement>('.fileRow .filename')||table.querySelector<HTMLElement>('[data-clear-filter]')||filter)?.focus({preventScroll:true})
    }
   }
   emitFolderListUpdated()
   pagerSynced=true
   renderPager()
   if(lastAppliedListingCursorReady&&items.length<=SILENT_REFRESH_MAX_PAGES*FOLDER_PAGE_SIZE&&filterExtra.length<=SILENT_REFRESH_FILTER_MAX_PAGES*FOLDER_PAGE_SIZE&&isCursorId(r.changeCursor)&&cursorGreater(r.changeCursor,lastAppliedListingCursor)){
    scheduleSilentRefresh({reason:'change',targetCursor:String(r.changeCursor)})
   }
   if(manualPager){
    const l=lang()
    announce(filterHasMore
     ?(l==='en'?`Found ${visible.length} matching item(s); more matches remain in this folder.`:l==='ja'?`${visible.length} 件の一致を表示中（このフォルダにさらに一致があります）。`:`已找到 ${visible.length} 个匹配项，目录后续分页还有更多匹配。`)
     :(l==='en'?`Finished searching folder: ${visible.length} matching item(s).`:l==='ja'?`フォルダ内の検索が完了しました（${visible.length} 件一致）。`:`已检索当前文件夹全部分页，共 ${visible.length} 个匹配项。`))
   }
  }catch(e){
   if(isViewStale()||ctrl.signal.aborted||gen!==listGen||seq!==filterSeq||reqFilter!==filterText||reqSort!==sort.value||reqDesc!==desc)return
   if(e instanceof DOMException&&e.name==='AbortError')return
   if(e instanceof ApiError&&(e.status===403||e.status===404)&&parent){
    const wasShared=Boolean(currentFolder?.shareRootId)
    toast(t(wasShared?'此共享文件夹的访问权限已被取消或已不可访问|Access to this shared folder was revoked or it is no longer available|この共有フォルダへのアクセス権が取り消されたか、利用できなくなりました':'当前文件夹已不存在或已不可访问|This folder is no longer available|このフォルダは存在しないか、利用できなくなりました'),true)
    go(wasShared?'shared':'files')
    return
   }
   filterLoading=false
   offlineDuringFilter=false
   filterErr=message(e)
   pagerSynced=true
   if(!visible.length)renderVirtualRows(true)
   renderPager()
   updateStatus()
  }finally{
   if(filterCtrl===ctrl){
    filterCtrl=null
    filterLoading=false
    offlineDuringFilter=false
    if(!pagerSynced&&!isViewStale()&&gen===listGen&&seq===filterSeq){
     if(!visible.length)renderVirtualRows(true)
     renderPager()
     updateStatus()
    }
   }
  }
 }
 fetchFilterTailFn=fetchFilterTail
 const loadMorePage=async()=>{
  if(!home||filterText||!pageHasMore||!pageCursor||loadingMore||initialLoading||isViewStale())return
  if(skewUnreliable){if(skewStale)guardUnreliableList();else needsLoadMoreResume=true;return}
  if(refreshInFlight){needsLoadMoreResume=true;return}
  const gen=listGen,reqSort=sort.value,reqDesc=desc,reqCursor=pageCursor
  loadMoreCtrl?.abort()
  const ctrl=new AbortController()
  loadMoreCtrl=ctrl
  loadingMore=true
  offlineDuringLoadMore=false
  loadMoreErr=''
  needsLoadMoreResume=false
  renderPager()
  const manualPager=pendingPagerFocus
  let pagerSynced=false
  try{
   const r=await files(parent,folderParams(reqCursor),ctrl.signal)
   if(isViewStale()||ctrl.signal.aborted||gen!==listGen||reqSort!==sort.value||reqDesc!==desc||Boolean(filterText))return
   if(!r||!Array.isArray(r.items))throw new Error(t('服务器返回的分页数据不完整，请重试。|Incomplete page response from server; please retry.|サーバーから不完全なページ応答が返されました。再試行してください。'))
   const rawNextCur=typeof r.nextCursor==='string'?r.nextCursor.trim():''
   if(r.hasMore&&(!rawNextCur||rawNextCur===reqCursor))throw new Error(t('服务器返回的分页游标异常，请重试。|Invalid pagination cursor returned by server; please retry.|サーバーから無効なページカーソルが返されました。再試行してください。'))
   const scrollTop=area.scrollTop,scrollLeft=area.scrollLeft
   const chromeSnap=captureShareChromeFocus()
   const seen=new Set(items.map(y=>y.id))
   for(const it of r.items){
    if(!seen.has(it.id)){seen.add(it.id);items.push(it)}
   }
   const shareSync=syncShareStateFromPage(r,r.items)
   pageHasMore=Boolean(r.hasMore&&rawNextCur)
   pageCursor=pageHasMore?rawNextCur:''
   loadingMore=false
   offlineDuringLoadMore=false
   notePageAppend()
   deferPagerFocus=true
   try{
    preserveTableFocus(()=>{
     apply(true)
     area.scrollTop=scrollTop
     area.scrollLeft=scrollLeft
     renderVirtualRows(true)
    })
   }finally{
    deferPagerFocus=false
   }
   if(needsLoadMoreResume&&(!home||Boolean(filterText)||!pageHasMore||!pageCursor))needsLoadMoreResume=false
   if(needsFilterResume&&(!isFilterTailActive()||(filterChecked&&(!filterHasMore||!filterCursor))))needsFilterResume=false
   if(shareSync.changed){
    announceShareTransition(shareSync.prevFolder,currentFolder)
    restoreShareChromeFocus(chromeSnap)
   }
   emitFolderListUpdated()
   pagerSynced=true
   renderPager()
   if(lastAppliedListingCursorReady&&items.length<=SILENT_REFRESH_MAX_PAGES*FOLDER_PAGE_SIZE&&isCursorId(r.changeCursor)&&cursorGreater(r.changeCursor,lastAppliedListingCursor)){
    scheduleSilentRefresh({reason:'change',targetCursor:String(r.changeCursor)})
   }
   if(manualPager){
    const l=lang()
    announce(pageHasMore
     ?(l==='en'?`Loaded ${items.length} item(s); more available in this folder.`:l==='ja'?`${items.length} 件を読み込み済み（このフォルダにさらに項目があります）。`:`已加载 ${items.length} 项，目录还有更多内容。`)
     :(l==='en'?`Loaded all ${items.length} item(s).`:l==='ja'?`全 ${items.length} 件を読み込みました。`:`已加载全部 ${items.length} 项。`))
   }
  }catch(e){
   if(isViewStale()||ctrl.signal.aborted||gen!==listGen||reqSort!==sort.value||reqDesc!==desc||Boolean(filterText))return
   if(e instanceof DOMException&&e.name==='AbortError')return
   if(e instanceof ApiError&&(e.status===403||e.status===404)&&parent){
    const wasShared=Boolean(currentFolder?.shareRootId)
    toast(t(wasShared?'此共享文件夹的访问权限已被取消或已不可访问|Access to this shared folder was revoked or it is no longer available|この共有フォルダへのアクセス権が取り消されたか、利用できなくなりました':'当前文件夹已不存在或已不可访问|This folder is no longer available|このフォルダは存在しないか、利用できなくなりました'),true)
    go(wasShared?'shared':'files')
    return
   }
   loadingMore=false
   offlineDuringLoadMore=false
   loadMoreErr=message(e)
   pagerSynced=true
   renderPager()
  }finally{
   if(loadMoreCtrl===ctrl){
    loadMoreCtrl=null
    loadingMore=false
    offlineDuringLoadMore=false
    if(!pagerSynced&&!isViewStale()&&gen===listGen&&!filterText)renderPager()
   }
  }
 }
 loadMorePageFn=loadMorePage
 const setAreaAfterToolbar=(...nodes:Node[])=>{
  if(toolbar.parentNode===area){
   while(area.firstChild&&area.firstChild!==toolbar)area.firstChild.remove()
   while(area.lastChild&&area.lastChild!==toolbar)area.lastChild.remove()
   area.append(...nodes)
  }else{
   area.replaceChildren(toolbar,...nodes)
  }
 }
 const fetchFiles=async(fromRetry=false,fromUnavailRefresh=false)=>{
  if(isViewStale())return
  const gen=++listGen,myFetchSeq=++fetchSeq,focusView=filterViewGen
  abortDetailFetch()
  abortFocusLookup()
  clearLocateNotice()
  cancelRefreshTimers()
  fetchCtrl?.abort()
  refreshCtrl?.abort()
  pendingRestoredFocusIds=[]
  pendingPagerFocus=false;pendingBlankFilterRetryFocus=false
  abortLoadMore(true)
  resetFilterTail()
  hideStaleNotice()
  skewUnreliable=false;skewStale=false
  refreshErrCount=0;unsatisfiedCursorRetries=0;needsOnlineRefresh=false;needsOnlineRefreshReason='';inFlightRefreshReason='';offlineDuringFetch=false;offlineDuringRefresh=false
  const preFetchAcks=pendingRefresh?pendingRefresh.acks:[]
  pendingRefresh=null
  pageCursor='';pageHasMore=false;lastAppliedListingCursor='';lastAppliedListingCursorReady=false
  const ctrl=new AbortController()
  fetchCtrl=ctrl
  initialLoading=true
  let settledPreAcks=false
  const activeNow=document.activeElement instanceof HTMLElement?document.activeElement:null
  const hadFocusInArea=Boolean(activeNow&&area.contains(activeNow))
  const refocusEl=(activeNow===type||activeNow===sort||activeNow===arrow||(searchScope&&activeNow===searchScope))?activeNow:null
  const keepToolbar=toolbar.parentNode===area
  const loadingEl=h('div','loading',t('加载中…|Loading…|読み込み中…'))
  loadingEl.setAttribute('role','status')
  loadingEl.setAttribute('aria-live','polite')
  if(keepToolbar)setAreaAfterToolbar(loadingEl)
  else area.replaceChildren(loadingEl)
  const isFocusLost=()=>{
   if(document.querySelector('dialog[open]'))return false
   const cur=document.activeElement
   return !cur||cur===document.body||!cur.isConnected||loadingEl.contains(cur)
  }
  try{
   const r=await files(activeParent,folderParams(),ctrl.signal)
   if(isViewStale()||ctrl.signal.aborted||gen!==listGen)return
   const applied=await applyListing(r,false,ctrl.signal,gen)
   if(!applied||isViewStale()||ctrl.signal.aborted||gen!==listGen)return
   mountedOnce=true
   setAreaAfterToolbar(readonlyBanner,unavailBanner,copyBanner,incompleteBanner,staleNoticeBar,locateNoticeBar,undoDetails,tools,live,table,pagerBar,status,footer())
   renderVirtualRows(true)
   renderPager()
   const wantFocus=consumeFocusIntent(page,parent,state.user?.id||'')
   if(!handledUrlPreview){
    handledUrlPreview=true
    if(initialPreviewId&&!wantFocus&&sameFolderView()&&!document.querySelector('dialog[open]')){
     const url=new URL(location.href)
     const previewTarget=visible.find(y=>y.id===initialPreviewId&&y.kind==='file')
     if(previewTarget&&url.searchParams.get('preview')===initialPreviewId){
      // An unavailable file gets open()'s alert but no dialog to consume the URL on close.
      if(isUnavailFile(previewTarget)){
       url.searchParams.delete('preview')
       try{history.replaceState(history.state,'',url)}catch{}
      }
      open(previewTarget,{reuseExistingQuery:true})
     }
    }
   }
   const focusLostNow=isFocusLost()
   if(!wantFocus&&fromUnavailRefresh){
    if(!unavailBanner.hidden){
     if(focusLostNow)unavailBanner.querySelector<HTMLElement>('[data-unavail-refresh="1"]')?.focus({preventScroll:true})
     announce(t('已刷新状态：仍有部分文件暂时不可用|Status refreshed: some files are still unavailable|状態を更新しました：まだ一時的に利用できないファイルがあります'))
    }else{
     if(focusLostNow)(table.querySelector<HTMLElement>('.fileRow .filename')||filter)?.focus({preventScroll:true})
     announce(t('已刷新状态：文件已恢复可用|Status refreshed: files are available again|状態を更新しました：ファイルが再び利用可能になりました'))
    }
   }else if(!wantFocus&&focusLostNow){
    if(refocusEl&&refocusEl.isConnected){
     refocusEl.focus({preventScroll:true})
    }else if(fromRetry||hadFocusInArea){
     ;(table.querySelector<HTMLElement>('.fileRow .filename,.blank button:not(:disabled)')||toolbar.querySelector<HTMLElement>('button:not(:disabled),a,input,select'))?.focus({preventScroll:true})
    }
   }
   if(!wantFocus&&!fromUnavailRefresh&&search&&(keepToolbar||fromRetry)){
    if(searchIncomplete){
     announce(visible.length
      ?t('搜索超时，已显示部分匹配结果|Search timed out; showing partial matches|検索がタイムアウトしました。一部の結果を表示しています')
      :t('搜索超时，3 秒内暂未查到匹配项|Search timed out; no matches returned within 3 seconds|検索がタイムアウトしました。3秒以内に一致がありません'))
    }else if(!visible.length){
     announce(t('未找到匹配的文件|No matching files found|一致するファイルが見つかりませんでした'))
    }else{
     announce(`${visible.length} ${t('项匹配结果|matching item(s)|件の一致結果')}`)
    }
   }
   if(wantFocus&&focusView===filterViewGen&&!document.querySelector('dialog[open]')){
    const announceLocated=(nameText:string)=>{
     const l=lang()
     announce(l==='en'?`Located "${nameText}".`:l==='ja'?`「${nameText}」を表示しました。`:`已定位到「${nameText}」。`)
    }
    const focusVisibleMatched=(matched:Entry,matchedIdx:number)=>{
     pinnedFocus=null
     clearLocateNotice()
     focus=matched;anchor=matchedIdx
     scrollIntoViewFn?.(matchedIdx)
     if(trash){
      draw()
      queueMicrotask(()=>{
       if(isViewStale()||myFetchSeq!==fetchSeq||document.querySelector('dialog[open]')||focus?.id!==matched.id)return
       focusEntry(matched.id,'name',true)
       entryRow(matched.id)?.scrollIntoView({block:'nearest'})
      })
     }else if(!matchMedia('(min-width:1280px)').matches){
      openInspector(null,true)
      queueMicrotask(()=>{
       if(isViewStale()||myFetchSeq!==fetchSeq||document.querySelector('dialog[open]')||focus?.id!==matched.id)return
       renderRowsFn?.(true)
       entryRow(matched.id)?.scrollIntoView({block:'nearest'})
      })
     }else{
      inspect=true
      draw()
      queueMicrotask(()=>{
       if(isViewStale()||myFetchSeq!==fetchSeq||document.querySelector('dialog[open]')||focus?.id!==matched.id)return
       focusEntry(matched.id,'name',true)
       entryRow(matched.id)?.scrollIntoView({block:'nearest'})
      })
     }
     announceLocated(matched.name)
    }
    const matchedIdx=visible.findIndex(y=>y.id===wantFocus)
    const matched=matchedIdx>=0?visible[matchedIdx]:undefined
    if(matched){
     focusVisibleMatched(matched,matchedIdx)
    }else{
     resolveOffPageFocus([wantFocus],{allowFocus:true,expectNoFocus:true,myFetchSeq,onFoundVisible:focusVisibleMatched})
    }
   }
   const appliedCursor=isCursorId(r.changeCursor)?String(r.changeCursor):''
   recordAppliedListingCursor(r.changeCursor)
   const satisfied:RefreshAckEntry[]=[],unsatisfied:RefreshAckEntry[]=[]
   for(const a of preFetchAcks){
    if((a.resync&&r.changeCursor==='0')||!a.targetCursor||!cursorGreater(a.targetCursor,appliedCursor))satisfied.push(a)
    else unsatisfied.push(a)
   }
   settledPreAcks=true
   flushAckEntries(satisfied,true,appliedCursor)
   if(state.user?.id&&r.changeCursor!=null)notifSync.noteListingCursor(state.user.id,r.changeCursor,true)
   for(const u of unsatisfied)mergePendingRefresh({reason:'change',resync:u.resync,targetCursor:u.targetCursor,ack:u.fn})
   clearCoveredPending(appliedCursor)
  }catch(e){
   if(isViewStale()||ctrl.signal.aborted||gen!==listGen)return
   if(e instanceof DOMException&&e.name==='AbortError')return
   const accessDenied=e instanceof ApiError&&(e.status===403||e.status===404)
   if(parent&&accessDenied){
    consumeFocusIntent(page,parent,state.user?.id||'')
    items=[];visible=[]
    selected.clear();selectMode=false;multiOriginId='';pinnedFocus=null;focus=undefined
    currentFolder=undefined
    clearDetails()
    if(home){
     window.dispatchEvent(new CustomEvent('drivefolderstate',{detail:{writable:false,parentId:parent,targetLabel:''}}))
    }
    renderPane()
   }
   const navFallback=parent&&accessDenied
    ?(trash?[btn(views.shared,()=>go('shared'),'outline'),btn(labels.trash,()=>go('trash'),'outline')]:home?[btn(views.shared,()=>go('shared'),'outline'),btn(views.files,()=>go('files'),'outline')]:[])
    :[]
   const errEl=h('div','error',message(e));errEl.role='alert'
   const retryBtn=btn(retry,()=>void fetchFiles(true))
   if(search||(keepToolbar&&!(parent&&accessDenied)))setAreaAfterToolbar(errEl,row(retryBtn,...navFallback))
   else area.replaceChildren(errEl,row(retryBtn,...navFallback))
   if((fromRetry||fromUnavailRefresh||hadFocusInArea)&&isFocusLost()&&retryBtn.isConnected)retryBtn.focus({preventScroll:true})
  }finally{
   if(!settledPreAcks)flushAckEntries(preFetchAcks,false)
   if(fetchCtrl===ctrl){
    fetchCtrl=null
    initialLoading=false
    offlineDuringFetch=false
    if(pendingRefresh&&!isViewStale()){
     if(mountedOnce)queueMicrotask(()=>{drainPendingIfReady(false)})
     else{
      const dropped=pendingRefresh.acks
      pendingRefresh=null
      flushAckEntries(dropped,false)
     }
    }else if(mountedOnce&&!isViewStale()&&isFilterTailActive()&&!filterChecked&&!filterLoading&&!filterErr&&!filterTimer){
     queueMicrotask(()=>{void fetchFilterTail(false)})
    }
   }
  }
 }
 fetchFilesFn=fetchFiles
 const runSilentRefresh=async(req:PendingRefresh)=>{
  if(isViewStale()||skewStale){flushAckEntries(req.acks,false);return}
  if(initialLoading||refreshInFlight||leavingCurrentShare){
   mergePendingRefresh({reason:req.reason,resync:req.resync,targetCursor:req.targetCursor,opaque:req.hasOpaque})
   for(const a of req.acks)pendingRefresh?.acks.push(a)
   return
  }
  if(!mountedOnce||!table.isConnected){
   mergePendingRefresh({reason:req.reason,resync:req.resync,targetCursor:req.targetCursor,opaque:req.hasOpaque})
   for(const a of req.acks)pendingRefresh?.acks.push(a)
   void fetchFiles()
   return
  }
  refreshInFlight=true
  inFlightRefreshReason=req.reason
  offlineDuringRefresh=false
  cancelRefreshTimers()
  const preemptedLoadMore=Boolean(loadMoreCtrl||loadingMore)
  const preemptedFilter=Boolean(filterCtrl||filterLoading)
  loadMoreCtrl?.abort();loadMoreCtrl=null;loadingMore=false;offlineDuringLoadMore=false
  filterCtrl?.abort();filterCtrl=null;filterLoading=false;offlineDuringFilter=false
  if(preemptedLoadMore&&home&&!filterText&&pageHasMore)needsLoadMoreResume=true
  if(preemptedFilter&&isFilterTailActive())needsFilterResume=true
  if(filterTimer){clearTimeout(filterTimer);filterTimer=0}
  const gen=++listGen
  const refreshStartedAt=Date.now()
  const ctrl=new AbortController()
  refreshCtrl=ctrl
  let acksSettled=false
  let pausedDeep=false
  let skewAborted=false
  let skewTarget=''
  let transientErr=false
  let appliedOk=false
  try{
   const loadedPages=home?Math.max(1,Math.ceil(items.length/FOLDER_PAGE_SIZE)):1
   const capItems=SILENT_REFRESH_MAX_PAGES*FOLDER_PAGE_SIZE
   const filterCapItems=SILENT_REFRESH_FILTER_MAX_PAGES*FOLDER_PAGE_SIZE
   const firstPage=await files(activeParent,folderParams(),ctrl.signal)
   if(isViewStale()||ctrl.signal.aborted||gen!==listGen||!table.isConnected)return
   let wouldLoseDeepState=false
   if(home&&(loadedPages>SILENT_REFRESH_MAX_PAGES||(Boolean(filterText)&&filterExtra.length>filterCapItems))){
    const itemPos=new Map<string,number>()
    for(let i=0;i<items.length;i++)itemPos.set(items[i].id,i)
    const extraPos=new Map<string,number>()
    for(let i=0;i<filterExtra.length;i++)extraPos.set(filterExtra[i].id,i)
    const isDeepId=(entryId:string)=>{
     if(!entryId)return false
     const p=itemPos.get(entryId)
     if(p!==undefined)return p>=capItems
     const fp=extraPos.get(entryId)
     if(fp!==undefined)return filterExtra.length>filterCapItems&&fp>=filterCapItems
     return false
    }
    const winNow=computeVirtualWindow()
    for(let i=winNow.startIdx;i<winNow.endIdx;i++){
     if(isDeepId(visible[i]?.id||'')){wouldLoseDeepState=true;break}
    }
    if(!wouldLoseDeepState&&focus&&isDeepId(focus.id))wouldLoseDeepState=true
    if(!wouldLoseDeepState){
     const activeElNow=document.activeElement instanceof HTMLElement?document.activeElement:null
     const activeIdNow=activeElNow?.closest<HTMLElement>('.fileRow')?.dataset.entryId||''
     if(isDeepId(activeIdNow))wouldLoseDeepState=true
    }
    if(!wouldLoseDeepState){
     for(const y of selected){
      if(isDeepId(y.id)){wouldLoseDeepState=true;break}
     }
    }
   }
   if(wouldLoseDeepState){
    const deepChromeSnap=captureShareChromeFocus()
    const shareSync=syncShareStateFromPage(firstPage,firstPage.items)
    const shareChanged=shareSync.changed
    const noticeMsg=loadedPages>SILENT_REFRESH_MAX_PAGES
     ?'当前目录有新变动；您已加载超过 50 页且正位于较深位置或已选较深项目，为保留当前位置与选择，暂未自动截断刷新。|This folder has new changes. More than 50 pages are loaded and your position or selection is beyond page 50, so automatic refresh was paused to keep your place.|このフォルダに新しい変更があります。50ページ超を読み込み中で深い位置を閲覧・選択中のため、位置と選択を保持するよう自動更新を一時停止しました。'
     :'当前目录有新变动；当前筛选已加载大量后续匹配且正位于较深位置或已选较深项目，为保留当前位置与选择，暂未自动截断刷新。|This folder has new changes. Many filtered matches are loaded and your position or selection is deep in the list, so automatic refresh was paused to keep your place.|このフォルダに新しい変更があります。絞り込み結果の深い位置を閲覧・選択中のため、位置と選択を保持するよう自動更新を一時停止しました。'
    const prevTop=table.isConnected?table.offsetTop:0
    const deepActiveEl=document.activeElement instanceof HTMLElement?document.activeElement:null
    const deepInCopyBanner=Boolean(deepActiveEl&&copyBanner.contains(deepActiveEl))
    const deepCopyJobId=deepInCopyBanner?(deepActiveEl?.dataset.copyJobId||''):''
    const deepCopyBtn=deepInCopyBanner?(deepActiveEl?.dataset.copyBtn||''):''
    renderCopyBanner(firstPage.copyJobs,{announceCompletion:true})
    staleNoticeBar.hidden=false
    staleNoticeBar.replaceChildren(
     h('span','wrap',t(noticeMsg)),
     row(
      btn('重新加载目录|Reload folder|フォルダを再読み込み',()=>{hideStaleNotice();area.scrollTop=0;void fetchFiles()},'outline'),
      btn('暂不刷新|Dismiss|閉じる',()=>{hideStaleNotice();if(focus?.id)focusEntry(focus.id,'name',true);else if(filter.isConnected)filter.focus({preventScroll:true})},'outline')
     )
    )
    if(table.isConnected&&area.scrollTop>0){
     const delta=table.offsetTop-prevTop
     if(delta)area.scrollTop=Math.max(0,area.scrollTop+delta)
    }
    if(deepInCopyBanner&&!document.querySelector('dialog[open]')){
     const matchCopy=!copyBanner.hidden&&deepCopyJobId&&deepCopyBtn
      ?Array.from(copyBanner.querySelectorAll<HTMLElement>('button:not(:disabled)')).find(b=>b.dataset.copyJobId===deepCopyJobId&&b.dataset.copyBtn===deepCopyBtn)
      :null
     const nextCopy=matchCopy||(!copyBanner.hidden?copyBanner.querySelector<HTMLElement>('button:not(:disabled)'):null)
     if(nextCopy)nextCopy.focus({preventScroll:true})
     else focusAfterListAction()
    }
    if(shareChanged){
     const st=area.scrollTop,sl=area.scrollLeft
     draw()
     area.scrollTop=st;area.scrollLeft=sl
     renderVirtualRows(true)
     announceShareTransition(shareSync.prevFolder,currentFolder)
     restoreShareChromeFocus(deepChromeSnap)
    }
    // Deliberately do NOT advance change cursor: items were NOT refreshed, so unprocessed cursor must not be skipped.
    pausedDeep=true
    acksSettled=true
    flushAckEntries(req.acks,false)
    if(pendingRefresh&&!isUrgentRefresh(pendingRefresh)){
     const skipped=pendingRefresh.acks
     pendingRefresh=null
     flushAckEntries(skipped,false)
    }
    return
   }
   const pagesToKeep=home?Math.max(1,Math.min(SILENT_REFRESH_MAX_PAGES,loadedPages)):1
   let r:Listing=firstPage
   let refreshedFilterTail:{extra:Entry[];hasMore:boolean;cursor:string;checked:boolean;err:string}|undefined
   let reqFilterForTail=filterText
   for(let attempt=0;attempt<2;attempt++){
    const curFirst=attempt===0?firstPage:await files(activeParent,folderParams(),ctrl.signal)
    if(isViewStale()||ctrl.signal.aborted||gen!==listGen||!table.isConnected)return
    if(!curFirst||!Array.isArray(curFirst.items))throw new Error('incomplete first page')
    const firstNextCur=typeof curFirst.nextCursor==='string'?curFirst.nextCursor.trim():''
    if(home&&curFirst.hasMore&&!firstNextCur)throw new Error('invalid first page cursor')
    const page1Cur=isCursorId(curFirst.changeCursor)?String(curFirst.changeCursor):''
    let maxPageCur=page1Cur
    let nextListing:Listing=curFirst
    if(home&&pagesToKeep>1&&curFirst.hasMore&&firstNextCur){
     const merged:Entry[]=[...curFirst.items]
     const seen=new Set(merged.map(y=>y.id))
     let curMore=true
     let curCursor=firstNextCur
     for(let p=1;p<pagesToKeep&&curMore&&curCursor;p++){
      const nextR=await files(parent,folderParams(curCursor),ctrl.signal)
      if(isViewStale()||ctrl.signal.aborted||gen!==listGen||!table.isConnected)return
      if(!nextR||!Array.isArray(nextR.items))throw new Error('incomplete page')
      const rawNextCur=typeof nextR.nextCursor==='string'?nextR.nextCursor.trim():''
      if(nextR.hasMore&&(!rawNextCur||rawNextCur===curCursor))throw new Error('invalid page cursor')
      if(isCursorId(nextR.changeCursor)&&cursorGreater(nextR.changeCursor,maxPageCur))maxPageCur=String(nextR.changeCursor)
      for(const it of nextR.items){
       if(!seen.has(it.id)){seen.add(it.id);merged.push(it)}
      }
      curMore=Boolean(nextR.hasMore&&rawNextCur)
      curCursor=curMore?rawNextCur:''
     }
     nextListing={...curFirst,items:merged,hasMore:curMore,nextCursor:curCursor||undefined}
    }
    let nextFilterTail:{extra:Entry[];hasMore:boolean;cursor:string;checked:boolean;err:string}|undefined
    const curFilterForTail=filterText
    if(home&&curFilterForTail&&nextListing.hasMore&&nextListing.nextCursor){
     if(filterByteLen(curFilterForTail)>FOLDER_FILTER_MAX_BYTES){
      nextFilterTail={extra:[],hasMore:false,cursor:'',checked:true,err:''}
     }else{
      const fPages=Math.max(1,Math.min(SILENT_REFRESH_FILTER_MAX_PAGES,Math.ceil(filterExtra.length/FOLDER_PAGE_SIZE)))
      const fExtra:Entry[]=[]
      const fSeen=new Set<string>((nextListing.items||[]).map(y=>y.id))
      let fMore=true,fCursor=String(nextListing.nextCursor)
      for(let fp=0;fp<fPages&&fMore&&fCursor;fp++){
       const fr=await files(parent,{sort:sort.value,order:desc?'desc':'asc',filter:curFilterForTail,limit:String(FOLDER_PAGE_SIZE),cursor:fCursor},ctrl.signal)
       if(isViewStale()||ctrl.signal.aborted||gen!==listGen||!table.isConnected)return
       if(!fr||!Array.isArray(fr.items))throw new Error('incomplete filter page')
       const rawFrCur=typeof fr.nextCursor==='string'?fr.nextCursor.trim():''
       if(fr.hasMore&&(!rawFrCur||rawFrCur===fCursor))throw new Error('invalid filter cursor')
       if(isCursorId(fr.changeCursor)&&cursorGreater(fr.changeCursor,maxPageCur))maxPageCur=String(fr.changeCursor)
       for(const it of fr.items){
        if(!fSeen.has(it.id)){fSeen.add(it.id);fExtra.push(it)}
       }
       fMore=Boolean(fr.hasMore&&rawFrCur)
       fCursor=fMore?rawFrCur:''
      }
      if(filterText===curFilterForTail){
       nextFilterTail={extra:fExtra,hasMore:fMore,cursor:fCursor,checked:true,err:''}
      }
     }
    }
    const crossPageSkew=Boolean(maxPageCur&&(!page1Cur||cursorGreater(maxPageCur,page1Cur)))
    if(crossPageSkew){
     if(attempt===0)continue
     const skewChromeSnap=captureShareChromeFocus()
     const shareSync=syncShareStateFromPage(curFirst,curFirst.items)
     if(shareSync.changed){
      const st=area.scrollTop,sl=area.scrollLeft
      draw()
      area.scrollTop=st;area.scrollLeft=sl
      renderVirtualRows(true)
      announceShareTransition(shareSync.prevFolder,currentFolder)
      restoreShareChromeFocus(skewChromeSnap)
     }
     skewAborted=true
     skewTarget=maxPageCur
     skewUnreliable=true
     return
    }
    r=nextListing
    refreshedFilterTail=nextFilterTail
    reqFilterForTail=curFilterForTail
    break
   }
   const scrollTop=area.scrollTop,scrollLeft=area.scrollLeft,paneScroll=pane.scrollTop
   const hasModal=Boolean(document.querySelector('dialog'))
   const activeEl=document.activeElement instanceof HTMLElement?document.activeElement:null
   const activeRow=activeEl?.closest<HTMLElement>('.fileRow')
   const activeEntryId=activeRow?.dataset.entryId||''
   const activeRowIdx=activeEntryId?visible.findIndex(y=>y.id===activeEntryId):-1
   const activeFocusKind:'name'|'check'|'more'=activeEl?.matches('input[name="selected"]')?'check':activeEl?.closest('[data-row-action]')?'more':'name'
   const focusOnFilter=activeEl===filter
   const focusOnSelectAll=Boolean(activeEl?.matches('input[name="all"]'))
   const focusInTools=Boolean(!focusOnFilter&&activeEl&&tools.contains(activeEl))
   const toolKind=focusInTools?(activeEl?.classList.contains('enterSelect')?'enter':activeEl?.classList.contains('exitSelect')?'exit':activeEl?.classList.contains('selectAll')?'all':'btn'):''
   const toolLabel=focusInTools?(activeEl?.textContent||''):''
   const focusInPane=Boolean(activeEl&&pane.contains(activeEl))
   const paneEntryId=pane.dataset.entryId||''
   const paneFocusKey=focusInPane?(activeEl?.dataset.paneFocus||''):''
   const paneRetryKey=focusInPane?(activeEl?.dataset.paneRetry||''):''
   const paneSection=focusInPane?(activeEl?.closest<HTMLElement>('[data-pane-section]')?.dataset.paneSection||''):''
   const paneClose=focusInPane&&Boolean(activeEl?.classList.contains('end')&&activeEl?.classList.contains('icon'))
   const paneAria=focusInPane?(activeEl?.getAttribute('aria-label')||''):''
   const paneLabel=focusInPane?(activeEl?.textContent||''):''
   const focusInCrumb=Boolean(activeEl&&crumb.contains(activeEl))
   const crumbHref=focusInCrumb?(activeEl?.getAttribute('href')||''):''
   const focusInBanner=Boolean(activeEl&&readonlyBanner.contains(activeEl))
   const bannerBtnLabel=focusInBanner?(activeEl?.textContent||''):''
   const focusInCopyBanner=Boolean(activeEl&&copyBanner.contains(activeEl))
   const copyFocusJobId=focusInCopyBanner?(activeEl?.dataset.copyJobId||''):''
   const copyFocusBtnKind=focusInCopyBanner?(activeEl?.dataset.copyBtn||''):''
   const focusOnNewFolder=Boolean(newFolderBtn&&activeEl===newFolderBtn)
   const focusInPager=Boolean(activeEl&&pagerBar.contains(activeEl))
   const focusInLocateBar=Boolean(activeEl&&(locateNoticeBar.contains(activeEl)||undoDetails.contains(activeEl)))
   if(focusInPager)pendingPagerFocus=true
   deferPagerFocus=true
   let applied=false
   try{
    applied=await applyListing(r,true,ctrl.signal,gen,filterText===reqFilterForTail?refreshedFilterTail:undefined)
    if(!applied||isViewStale()||ctrl.signal.aborted||gen!==listGen||!table.isConnected)return
    appliedOk=true
    area.scrollTop=scrollTop
    area.scrollLeft=scrollLeft
    pane.scrollTop=paneEntryId&&(focus?.id||'')===paneEntryId?paneScroll:0
    renderVirtualRows(true)
   }finally{
    deferPagerFocus=false
   }
   if(needsLoadMoreResume&&(!home||Boolean(filterText)||!pageHasMore||!pageCursor))needsLoadMoreResume=false
   if(needsFilterResume&&(!isFilterTailActive()||(filterChecked&&(!filterHasMore||!filterCursor))))needsFilterResume=false
   if(inspect&&!pane.hidden&&focus&&!trash){
    const curKey=detailKey(focus)
    const cached=detailCache.get(curKey)
    if(!cached||cached.versionsErr||cached.activitiesErr||!cached.detail||!cached.fetchedAt||(cached.fetchedAt<refreshStartedAt&&(req.resync||req.reason==='version'||req.reason==='share'||refreshStartedAt-cached.fetchedAt>3000))){
     loadDetail(focus,Boolean(cached))
    }
   }
   if(!hasModal){
    const curFocus=focus
    let appliedRestoredFocus=false
    let deferredOffPageIds:string[]=[]
    let deferredOffPageAllowFocus=false
    if(pendingRestoredFocusIds.length){
     let restoredMatch:Entry|undefined
     for(const rid of pendingRestoredFocusIds){
      const m=visible.find(y=>y.id===rid)
      if(m){restoredMatch=m;break}
     }
     const focusSafeForRestored=!focusInTools&&!focusInPane&&!focusInCrumb&&!focusInBanner&&!focusInCopyBanner&&!focusOnNewFolder&&!focusInPager&&!focusInLocateBar&&(!focusOnFilter||!filterText)
     if(restoredMatch){
      pendingRestoredFocusIds=[]
      if(pinnedFocus&&pinnedFocus.id===restoredMatch.id)pinnedFocus=null
      clearLocateNotice()
      if(focusSafeForRestored){
       focus=restoredMatch;anchor=visible.indexOf(restoredMatch)
       draw()
       area.scrollTop=scrollTop;area.scrollLeft=scrollLeft
       renderVirtualRows(true)
       focusBatchRow(restoredMatch)
       appliedRestoredFocus=true
      }
     }else if(!pendingRefresh){
      deferredOffPageIds=pendingRestoredFocusIds.slice()
      deferredOffPageAllowFocus=focusSafeForRestored
      pendingRestoredFocusIds=[]
     }
    }
    if(appliedRestoredFocus){
     // Focus already moved to restored item.
    }else if(focusOnFilter){
     if(filter.isConnected&&document.activeElement!==filter)filter.focus({preventScroll:true})
    }else if(focusOnSelectAll){
     const nextAll=table.querySelector<HTMLElement>('input[name="all"]')
     if(nextAll)nextAll.focus({preventScroll:true})
     else if(filter.isConnected)filter.focus({preventScroll:true})
    }else if(focusInTools){
     if(isSelecting()){
      const match=toolKind==='exit'?tools.querySelector<HTMLElement>('.exitSelect'):toolKind==='all'?tools.querySelector<HTMLElement>('.selectAll'):Array.from(tools.querySelectorAll<HTMLElement>('button:not(:disabled)')).find(b=>b.textContent===toolLabel)
      const nextTool=match||tools.querySelector<HTMLElement>('.exitSelect')||filter
      nextTool?.focus({preventScroll:true})
     }else if(toolKind==='enter'&&enterSelectBtn.isConnected&&!enterSelectBtn.hidden){
      enterSelectBtn.focus({preventScroll:true})
     }else if(curFocus&&visible.some(y=>y.id===curFocus.id)){
      focusEntry(curFocus.id,'name',true)
     }else if(visible.length){
      focusEntry(visible[0].id,'name',true)
     }else if(filter.isConnected){
      filter.focus({preventScroll:true})
     }
    }else if(focusInPane){
     if(!pane.hidden&&paneEntryId&&curFocus?.id===paneEntryId){
      const match=(paneFocusKey?pane.querySelector<HTMLElement>(`[data-pane-focus="${paneFocusKey}"]`):null)
       ||(paneRetryKey?(pane.querySelector<HTMLElement>(`[data-pane-retry="${paneRetryKey}"]`)||pane.querySelector<HTMLElement>(`[data-pane-focus="${paneRetryKey}"]`)):null)
       ||(paneClose?pane.querySelector<HTMLElement>('.end.icon'):null)
       ||(paneAria?(Array.from(pane.querySelectorAll<HTMLElement>('button:not(:disabled),a')).find(b=>b.getAttribute('aria-label')===paneAria)||(paneSection?pane.querySelector<HTMLElement>(`[data-pane-focus="${paneSection}"]`):null)):null)
       ||(!paneAria&&paneLabel?Array.from(pane.querySelectorAll<HTMLElement>('button:not(:disabled),a')).find(b=>b.textContent===paneLabel):null)
      const nextPane=match||pane.querySelector<HTMLElement>('.end.icon')||filter
      nextPane?.focus({preventScroll:true})
     }else if(!pane.hidden&&!paneEntryId&&!curFocus){
      const nextPane=paneClose?pane.querySelector<HTMLElement>('.end.icon'):(paneLabel?Array.from(pane.querySelectorAll<HTMLElement>('button:not(:disabled),a')).find(b=>b.textContent===paneLabel):null)
      ;(nextPane||pane.querySelector<HTMLElement>('.end.icon')||filter)?.focus({preventScroll:true})
     }else{
      if(!matchMedia('(min-width:1280px)').matches&&inspect&&paneEntryId&&!curFocus){
       inspect=false
       inspectOpener=null
       renderPane()
      }
      if(curFocus&&visible.some(y=>y.id===curFocus.id)){
       focusEntry(curFocus.id,'name',true)
      }else if(visible.length){
       focusEntry(visible[0].id,'name',true)
      }else if(filter.isConnected){
       filter.focus({preventScroll:true})
      }
     }
    }else if(focusOnNewFolder){
     if(newFolderBtn&&newFolderBtn.isConnected&&!newFolderBtn.hidden&&!newFolderBtn.disabled){
      if(document.activeElement!==newFolderBtn)newFolderBtn.focus({preventScroll:true})
     }else{
      ;(crumb.querySelector<HTMLElement>('a')||filter)?.focus({preventScroll:true})
     }
    }else if(focusInBanner){
     const match=bannerBtnLabel?Array.from(readonlyBanner.querySelectorAll<HTMLElement>('button:not(:disabled)')).find(b=>b.textContent===bannerBtnLabel):null
     ;(match||readonlyBanner.querySelector<HTMLElement>('button:not(:disabled)')||crumb.querySelector<HTMLElement>('a')||filter)?.focus({preventScroll:true})
    }else if(focusInCopyBanner){
     const matchCopy=!copyBanner.hidden&&copyFocusJobId&&copyFocusBtnKind
      ?Array.from(copyBanner.querySelectorAll<HTMLElement>('button:not(:disabled)')).find(b=>b.dataset.copyJobId===copyFocusJobId&&b.dataset.copyBtn===copyFocusBtnKind)
      :null
     const nextCopy=matchCopy||(!copyBanner.hidden?copyBanner.querySelector<HTMLElement>('button:not(:disabled)'):null)
     if(nextCopy)nextCopy.focus({preventScroll:true})
     else focusAfterListAction()
    }else if(focusInCrumb){
     const match=crumbHref?Array.from(crumb.querySelectorAll<HTMLElement>('a')).find(a=>a.getAttribute('href')===crumbHref):null
     const nextCrumb=match||crumb.querySelector<HTMLElement>('a')
     nextCrumb?.focus({preventScroll:true})
    }else if(focusInPager){
     renderPager()
    }else if(activeEntryId){
     if(visible.some(y=>y.id===activeEntryId)){
      const nextKind=activeFocusKind==='check'&&!isSelecting()&&isMobile()?'name':activeFocusKind
      focusEntry(activeEntryId,nextKind,true)
     }else if(visible.length){
      const neighborIdx=Math.max(0,Math.min(visible.length-1,activeRowIdx))
      const neighbor=visible[neighborIdx]
      if(neighbor){
       focus=neighbor;anchor=neighborIdx
       draw()
       area.scrollTop=scrollTop;area.scrollLeft=scrollLeft
       renderVirtualRows(true)
       focusBatchRow(neighbor)
      }
     }else if(filter.isConnected){
      filter.focus({preventScroll:true})
     }
    }else if(pendingPagerFocus&&!needsLoadMoreResume&&!needsFilterResume){
     renderPager()
    }
    if(deferredOffPageIds.length){
     resolveOffPageFocus(deferredOffPageIds,{allowFocus:deferredOffPageAllowFocus,expectNoFocus:false,myListGen:gen})
    }
   }
   const appliedCursor=isCursorId(r.changeCursor)?String(r.changeCursor):''
   recordAppliedListingCursor(r.changeCursor)
   const satisfied:RefreshAckEntry[]=[],unsatisfied:RefreshAckEntry[]=[]
   for(const a of req.acks){
    if((a.resync&&r.changeCursor==='0')||!a.targetCursor||!cursorGreater(a.targetCursor,appliedCursor))satisfied.push(a)
    else unsatisfied.push(a)
   }
   acksSettled=true
   refreshErrCount=0
   needsOnlineRefresh=false
   needsOnlineRefreshReason=''
   flushAckEntries(satisfied,true,appliedCursor)
   if(state.user?.id&&r.changeCursor!=null)notifSync.noteListingCursor(state.user.id,r.changeCursor,false)
   if(unsatisfied.length){
    if(unsatisfiedCursorRetries<2){
     unsatisfiedCursorRetries++
     for(const u of unsatisfied)mergePendingRefresh({reason:req.reason,resync:u.resync,targetCursor:u.targetCursor,ack:u.fn})
    }else{
     unsatisfiedCursorRetries=0
     flushAckEntries(unsatisfied,false)
    }
   }else{
    unsatisfiedCursorRetries=0
   }
   clearCoveredPending(appliedCursor)
  }catch(e){
   if(isViewStale()||ctrl.signal.aborted||gen!==listGen)return
   if(e instanceof DOMException&&e.name==='AbortError')return
   if(e instanceof ApiError&&(e.status===403||e.status===404)&&(home||trash)&&parent){
    acksSettled=true
    flushAckEntries(req.acks,true)
    const wasShared=Boolean(currentFolder?.shareRootId)||req.reason==='revoke'
    toast(t(wasShared?'此共享文件夹的访问权限已被取消或已不可访问|Access to this shared folder was revoked or it is no longer available|この共有フォルダへのアクセス権が取り消されたか、利用できなくなりました':'当前文件夹已不存在或已不可访问|This folder is no longer available|このフォルダは存在しないか、利用できなくなりました'),true)
    go(wasShared?'shared':trash?'trash':'files')
    return
   }
   if(!(e instanceof ApiError&&e.status===401))transientErr=true
  }finally{
   if(!acksSettled)flushAckEntries(req.acks,false)
   if(refreshCtrl===ctrl){
    refreshCtrl=null
    refreshInFlight=false
    inFlightRefreshReason=''
    offlineDuringRefresh=false
   }
   if(!refreshInFlight&&!isViewStale()&&gen===listGen){
    if(!appliedOk&&(preemptedLoadMore||preemptedFilter)){
     if(preemptedFilter&&!visible.length)renderVirtualRows(true)
     renderPager()
     if(preemptedFilter)updateStatus()
    }
    if(skewAborted&&mountedOnce&&table.isConnected){
     if(typeof navigator!=='undefined'&&navigator.onLine===false){
      needsOnlineRefresh=true
      if(fileReasonPriority(req.reason)>fileReasonPriority(needsOnlineRefreshReason))needsOnlineRefreshReason=req.reason
     }else if(refreshErrCount<3&&!refreshRetryTimer){
      const delay=1500*(2**refreshErrCount)
      refreshErrCount++
      const nextTarget=skewTarget&&cursorGreater(skewTarget,req.targetCursor)?skewTarget:req.targetCursor
      mergePendingRefresh({reason:req.reason,resync:req.resync,targetCursor:nextTarget,opaque:req.hasOpaque})
      refreshRetryTimer=window.setTimeout(()=>{
       refreshRetryTimer=0
       drainPendingIfReady(true)
      },delay)
     }else if(refreshErrCount>=3){
      skewStale=true
      needsOnlineRefresh=false
      needsOnlineRefreshReason=''
      needsLoadMoreResume=false
      needsFilterResume=false
      if(pendingRefresh){
       const dropped=pendingRefresh.acks
       pendingRefresh=null
       flushAckEntries(dropped,false)
      }
      if(selected.size||selectMode){
       selGen++
       selected.clear();selectMode=false;multiOriginId=''
       draw()
      }
      const skewMsg='当前目录连续发生跨页变动，多页同步暂未取得一致快照；为避免误操作已暂停自动刷新与修改，请重新加载目录。|This folder changed repeatedly across pages and could not load a consistent multi-page snapshot. Auto-refresh and edits are paused to avoid unintended changes—please reload the folder.|ページをまたぐ変更が連続し、一貫した複数ページ一覧を取得できませんでした。誤操作防止のため自動更新と変更操作を一時停止しています。フォルダを再読み込みしてください。'
      const prevTop=table.isConnected?table.offsetTop:0
      const reloadBtn=btn('重新加载目录|Reload folder|フォルダを再読み込み',()=>{hideStaleNotice();area.scrollTop=0;void fetchFiles()},'outline')
      staleNoticeBar.hidden=false
      staleNoticeBar.replaceChildren(h('span','wrap',t(skewMsg)),row(reloadBtn))
      if(table.isConnected&&area.scrollTop>0){
       const delta=table.offsetTop-prevTop
       if(delta)area.scrollTop=Math.max(0,area.scrollTop+delta)
      }
      if(!document.querySelector('dialog[open]')){
       const curAct=document.activeElement
       if(!curAct||curAct===document.body||!curAct.isConnected)reloadBtn.focus({preventScroll:true})
      }
      announce(t(skewMsg))
     }
    }else if(transientErr&&mountedOnce&&table.isConnected){
     if(typeof navigator!=='undefined'&&navigator.onLine===false){
      needsOnlineRefresh=true
      if(fileReasonPriority(req.reason)>fileReasonPriority(needsOnlineRefreshReason))needsOnlineRefreshReason=req.reason
     }else if(refreshErrCount<3&&!refreshRetryTimer){
      const delay=1500*(2**refreshErrCount)
      refreshErrCount++
      mergePendingRefresh({reason:req.reason,resync:req.resync,targetCursor:req.targetCursor,opaque:req.hasOpaque})
      refreshRetryTimer=window.setTimeout(()=>{
       refreshRetryTimer=0
       drainPendingIfReady(true)
      },delay)
     }else if(refreshErrCount>=3){
      needsOnlineRefresh=true
      if(fileReasonPriority(req.reason)>fileReasonPriority(needsOnlineRefreshReason))needsOnlineRefreshReason=req.reason
     }
    }else if(pendingRefresh){
     drainPendingIfReady(false)
    }else if(!pausedDeep&&isFilterTailActive()&&!filterChecked&&!filterLoading&&!filterErr&&!filterTimer){
     scheduleFilterTail()
    }else if(!pausedDeep&&needsFilterResume&&isFilterTailActive()&&!filterLoading&&!filterErr&&(!filterChecked||(filterHasMore&&filterCursor))){
     needsFilterResume=false
     queueMicrotask(()=>{void fetchFilterTail(filterChecked)})
    }else if(!pausedDeep&&needsLoadMoreResume&&home&&!filterText&&pageHasMore&&pageCursor&&!loadingMore&&!loadMoreErr){
     needsLoadMoreResume=false
     queueMicrotask(()=>{void loadMorePage()})
    }
   }
  }
 }
 function leaveCurrentShare(cf:NonNullable<Listing['current']>){
  if(leavingCurrentShare)return
  const rootId=cf.shareRootId||cf.id
  const rootName=shareRootNameFor(cf)
  const subName=cf.id!==rootId?cf.name:undefined
  let navigatedAway=false
  ask(leaveShareLabel,leaveShareConfirm(rootName,subName),async()=>{
   if(leavingCurrentShare||isViewStale())return
   leavingCurrentShare=true
   abortFocusLookup()
   fetchSeq++
   cancelRefreshTimers()
   fetchCtrl?.abort();fetchCtrl=null;initialLoading=false;offlineDuringFetch=false
   refreshCtrl?.abort();refreshCtrl=null;refreshInFlight=false;inFlightRefreshReason='';offlineDuringRefresh=false
   loadMoreCtrl?.abort();loadMoreCtrl=null;loadingMore=false;offlineDuringLoadMore=false
   filterCtrl?.abort();filterCtrl=null;filterLoading=false;offlineDuringFilter=false
   if(filterTimer){clearTimeout(filterTimer);filterTimer=0}
   const leaveGen=++listGen
   let probeTransientErr=false
   try{
    try{
     await leaveShare(rootId,cf.shareId,signal)
    }catch(err){
     if(err instanceof ApiError&&(err.status===403||err.status===404)){
      mergePendingRefresh({reason:'revoke',resync:true,opaque:true})
     }
     throw err
    }
    if(isViewStale()||leaveGen!==listGen)return
    const l=lang()
    try{
     const scrollTop=area.scrollTop,scrollLeft=area.scrollLeft,paneScroll=pane.scrollTop,paneEntryId=pane.dataset.entryId||''
     const probe=await files(parent,folderParams(),signal)
     if(isViewStale()||leaveGen!==listGen)return
     const applied=await applyListing(probe,true,signal,leaveGen,undefined,{suppressShareNotice:true})
     if(!applied||isViewStale()||leaveGen!==listGen)return
     area.scrollTop=scrollTop
     area.scrollLeft=scrollLeft
     pane.scrollTop=paneEntryId&&(focus?.id||'')===paneEntryId?paneScroll:0
     renderVirtualRows(true)
     renderPager()
     if(state.user?.id&&probe.changeCursor!=null)notifSync.noteListingCursor(state.user.id,probe.changeCursor,false)
     recordAppliedListingCursor(probe.changeCursor)
     if(isFilterTailActive()&&!filterChecked&&!filterLoading&&!filterErr&&!filterTimer)scheduleFilterTail()
     const stillRO=probe.current?.permission==='read'
     const msg=stillRO
      ?(l==='en'?`Left share "${rootName}". This folder remains accessible through another active share (Read-only); path and permissions have been updated.`:l==='ja'?`「${rootName}」の共有から退出しました。別の有効な共有経路により閲覧のみ継続できます（経路と権限を更新済み）。`:`已退出「${rootName}」的共享；当前目录仍通过其他有效共享路径可访问（只读），已同步更新路径与操作权限。`)
      :(l==='en'?`Left share "${rootName}". This folder remains accessible through another active share; path and permissions have been updated.`:l==='ja'?`「${rootName}」の共有から退出しました。別の有効な共有経路で引き続きアクセスできます（経路と権限を更新済み）。`:`已退出「${rootName}」的共享；当前目录仍通过其他有效共享路径可访问，已同步更新路径与操作权限。`)
     toast(msg)
     announce(msg)
    }catch(err){
     if(isViewStale()||leaveGen!==listGen||(err instanceof DOMException&&err.name==='AbortError'))return
     if(err instanceof ApiError&&(err.status===403||err.status===404)){
      const msg=l==='en'?`Left shared folder "${rootName}".`:l==='ja'?`共有フォルダ「${rootName}」から退出しました。`:`已退出共享文件夹「${rootName}」。`
      toast(msg)
      announce(msg)
      navigatedAway=true
      go('shared')
      return
     }
     if(err instanceof ApiError&&err.status===401)return
     const warnMsg=l==='en'
      ?`Left share "${rootName}", but verifying remaining folder access failed due to a network or server error. Refresh or wait for reconnection to confirm access.`
      :l==='ja'
       ?`「${rootName}」の共有から退出しましたが、ネットワークまたはサーバーエラーにより残り権限の確認に失敗しました。更新または再接続後に最新状態を確認してください。`
       :`已退出「${rootName}」的共享，但因网络或服务异常暂未能核实当前目录的剩余访问权限，请稍后刷新或待网络恢复后确认。`
     toast(warnMsg,true)
     announce(warnMsg)
     probeTransientErr=true
    }
   }finally{
    leavingCurrentShare=false
    if(!navigatedAway&&!isViewStale()){
     if(probeTransientErr){
      mergePendingRefresh({reason:'revoke',resync:true,opaque:true})
      if(typeof navigator!=='undefined'&&navigator.onLine===false){
       needsOnlineRefresh=true
       if(fileReasonPriority('revoke')>fileReasonPriority(needsOnlineRefreshReason))needsOnlineRefreshReason='revoke'
      }else if(!refreshRetryTimer){
       refreshErrCount=Math.max(refreshErrCount,1)
       refreshRetryTimer=window.setTimeout(()=>{
        refreshRetryTimer=0
        drainPendingIfReady(true)
       },1500)
      }
     }else if(pendingRefresh){
      queueMicrotask(()=>drainPendingIfReady(false))
     }
    }
   }
  },()=>{
   if(navigatedAway||isViewStale()||document.querySelector('dialog[open]'))return
   const active=document.activeElement
   if(!active||active===document.body||!active.isConnected){
    ;(crumb.querySelector<HTMLElement>('a')||filter)?.focus({preventScroll:true})
   }
  })
 }
 function drainPendingIfReady(immediate=false){
  if(isViewStale()||initialLoading||refreshInFlight||leavingCurrentShare||!pendingRefresh)return
  if(!mountedOnce||!table.isConnected){
   void fetchFiles()
   return
  }
  if(immediate||isUrgentRefresh(pendingRefresh)){
   cancelRefreshTimers()
   const next=pendingRefresh
   pendingRefresh=null
   void runSilentRefresh(next)
   return
  }
  if(refreshTimer)return
  refreshTimer=window.setTimeout(()=>{
   refreshTimer=0
   drainPendingIfReady(true)
  },refreshCoalesceDelay())
 }
 function scheduleSilentRefresh(req:{reason?:string;resync?:boolean;targetCursor?:string;opaque?:boolean;immediate?:boolean;ack?:(ok:boolean,appliedCursor?:string)=>void}){
  if(isViewStale()||skewStale){
   if(req.ack){try{req.ack(false)}catch{}}
   return
  }
  mergePendingRefresh(req)
  drainPendingIfReady(Boolean(req.immediate))
 }
 void fetchFiles()
 if(trash){
  void api<Data>('/pages/privacy','GET',undefined,signal).then(p=>{
   if(signal.aborted)return
   const rawDays=Number(p?.retention?.trashDays)
   if(Number.isInteger(rawDays)&&rawDays>=1&&rawDays<=365&&trashRetentionDays!==rawDays){
    trashRetentionDays=rawDays
    if(mountedOnce){
     preserveTableFocus(()=>{
      syncFolderChrome(items)
      draw()
     })
    }
   }
  }).catch(()=>{})
 }
 table.addEventListener('click',e=>{
  if(suppressOpenAfterExitUntil){
   if(Date.now()>=suppressOpenAfterExitUntil){
    clearSuppressedExitOpen()
   }else if(e.detail===0){
    clearSuppressedExitOpen()
   }else if(!isSelecting()&&!(e.target instanceof Element&&e.target.closest('[data-row-action],.rowCheck,input'))){
    const exitRow=e.target instanceof Element?e.target.closest<HTMLElement>('.fileRow'):null
    if(exitRow&&(e.detail>=2||suppressOpenAfterExitAnyTap||isMobile()||touchMode)){
     e.preventDefault();e.stopPropagation()
     return
    }
   }
  }
  if(!suppressClickUntil)return
  if(Date.now()>=suppressClickUntil){clearSuppressedClick();return}
  if(e.detail===0||('pointerType' in e&&e.pointerType!==''&&e.pointerType!=='touch')){clearSuppressedClick();return}
  if(e.target instanceof Element&&e.target.closest('[data-row-action]')){clearSuppressedClick();return}
  const rowEl=e.target instanceof Element?e.target.closest<HTMLElement>('.fileRow'):null
  if(rowEl?.dataset.entryId===suppressClickId){
   e.preventDefault();e.stopPropagation();clearSuppressedClick()
  }else{
   clearSuppressedClick()
  }
 },{capture:true})
 let scrollRaf=0
 const onAreaScroll=()=>{
  cancelPress()
  if(scrollRaf)return
  scrollRaf=requestAnimationFrame(()=>{
   scrollRaf=0
   if(signal.aborted)return
   area.classList.toggle('scrolled',area.scrollTop>0)
   renderVirtualRows(false)
   maybePrefetch()
  })
 }
 area.addEventListener('scroll',onAreaScroll,{passive:true,signal})
 signal.addEventListener('abort',()=>{if(scrollRaf){cancelAnimationFrame(scrollRaf);scrollRaf=0}})
 window.addEventListener('pointerdown',e=>{
  if(longPressPointerId===null||e.pointerId!==longPressPointerId)clearSuppressedClick()
 },{capture:true,signal})
 window.addEventListener('pointermove',e=>{
  if(pressActive&&e.pointerId===pressPointerId&&Math.hypot(e.clientX-pressX,e.clientY-pressY)>10)cancelPress()
 },{capture:true,passive:true,signal})
 window.addEventListener('pointerup',e=>{
  if(pressActive&&e.pointerId===pressPointerId)cancelPress()
  if(longPressPointerId!==null&&e.pointerId===longPressPointerId){
   suppressClickId=longPressId;suppressClickUntil=Date.now()+450
   longPressPointerId=null;longPressId=''
  }
 },{capture:true,signal})
 window.addEventListener('pointercancel',e=>{
  if(pressActive&&e.pointerId===pressPointerId)cancelPress()
  if(longPressPointerId!==null&&e.pointerId===longPressPointerId){
   longPressPointerId=null;longPressId='';clearSuppressedClick()
  }
 },{capture:true,signal})
 signal.addEventListener('abort',resetTouchGestures)
 if(typeof ResizeObserver!=='undefined'){
 let width=0
 const observer=new ResizeObserver(entries=>{
  let areaResized=false,toolsResized=false
  for(const entry of entries){
   if(entry.target===area&&width!==entry.contentRect.width){width=entry.contentRect.width;areaResized=true}
   else if(entry.target===tools){toolsResized=true}
   else if(entry.target===wrap&&wrap.isConnected&&!signal.aborted){
    const shell=wrap.closest('.shell')
    if(shell){
     const top=wrap.getBoundingClientRect().top-shell.getBoundingClientRect().top
     wrap.parentElement?.style.setProperty('--file-top',Math.max(0,top)+'px')
    }
   }
  }
  if(areaResized){measuredListRowH=0;measuredGridRowH=0;draw();maybePrefetch()}
  else if(toolsResized){syncBatchBarPadding()}
 })
 observer.observe(wrap);observer.observe(area);observer.observe(tools);signal.addEventListener('abort',()=>observer.disconnect())
 }
 window.addEventListener('fileschanged',ev=>{
  if(isViewStale())return
  const d=(ev as CustomEvent<{uid?:string;remote?:boolean;resync?:boolean;reason?:string;source?:string;targetCursor?:string;opaque?:boolean;parentId?:string;focusIds?:string[];handled?:boolean;focusHandled?:boolean;ack?:(ok:boolean,appliedCursor?:string)=>void}>).detail
  if(d?.uid&&d.uid!==state.user?.id)return
  if(d)d.handled=true
  if(!d?.remote&&state.user?.id)notifSync.broadcastFilesChanged(state.user.id)
  if(!d?.remote&&home&&typeof d?.parentId==='string'&&d.parentId!==parent)return
  if(!d?.remote&&home&&typeof d?.parentId==='string'&&d.parentId===parent&&Array.isArray(d?.focusIds)&&d.focusIds.length){
   pendingRestoredFocusIds=d.focusIds.slice()
   d.focusHandled=true
  }
  scheduleSilentRefresh({
   reason:d?.reason||'',
   resync:Boolean(d?.resync),
   targetCursor:typeof d?.targetCursor==='string'?d.targetCursor:'',
   opaque:!d?.remote||Boolean(d?.opaque),
   ack:d?.ack
  })
 },{signal})
 const retryIfUnmounted=()=>{
  if(isViewStale()||(typeof navigator!=='undefined'&&navigator.onLine===false))return
  refreshErrCount=0
  if(offlineDuringFetch&&fetchCtrl){
   offlineDuringFetch=false
   const staleCtrl=fetchCtrl
   fetchCtrl=null
   initialLoading=false
   listGen++
   staleCtrl.abort()
  }
  if(offlineDuringRefresh&&refreshCtrl){
   offlineDuringRefresh=false
   const staleCtrl=refreshCtrl
   refreshCtrl=null
   refreshInFlight=false
   inFlightRefreshReason=''
   listGen++
   staleCtrl.abort()
   needsOnlineRefresh=true
  }
  if(offlineDuringDetail&&detailCtrl){
   abortDetailFetch()
  }else if(offlineDuringDetail){
   offlineDuringDetail=false
  }
  let abortedLoadMore=false,abortedFilter=false
  if(offlineDuringLoadMore&&loadMoreCtrl){
   offlineDuringLoadMore=false
   const staleCtrl=loadMoreCtrl
   loadMoreCtrl=null
   loadingMore=false
   abortedLoadMore=true
   staleCtrl.abort()
   if(home&&!filterText&&pageHasMore)needsLoadMoreResume=true
  }else if(offlineDuringLoadMore){
   offlineDuringLoadMore=false
  }
  if(offlineDuringFilter&&filterCtrl){
   offlineDuringFilter=false
   const staleCtrl=filterCtrl
   filterCtrl=null
   filterLoading=false
   abortedFilter=true
   staleCtrl.abort()
   if(isFilterTailActive())needsFilterResume=true
  }else if(offlineDuringFilter){
   offlineDuringFilter=false
  }
  if((!mountedOnce||!table.isConnected)&&!initialLoading){void fetchFiles();return}
  if(inspect&&!pane.hidden&&focus&&!trash){
   const curKey=detailKey(focus)
   const curBundle=detailCache.get(curKey)
   if(!curBundle||curBundle.versionsErr||curBundle.activitiesErr||!curBundle.detail){
    if(detailLoadingKey!==curKey)loadDetail(focus,Boolean(curBundle))
   }
  }
  if(needsOnlineRefresh){
   if(abortedLoadMore||abortedFilter){
    if(abortedFilter&&!visible.length)renderVirtualRows(true)
    renderPager()
    if(abortedFilter)updateStatus()
   }
   const nextReason=needsOnlineRefreshReason||'change'
   needsOnlineRefresh=false
   needsOnlineRefreshReason=''
   scheduleSilentRefresh({reason:nextReason,resync:true,opaque:true,immediate:true})
   return
  }
  if(isFilterTailActive()&&(filterErr||needsFilterResume)&&!filterLoading&&!refreshInFlight&&!pendingRefresh){needsFilterResume=false;filterErr='';renderPager();void fetchFilterTail(filterChecked)}
  else if(home&&!filterText&&pageHasMore&&(loadMoreErr||needsLoadMoreResume)&&!loadingMore&&!refreshInFlight&&!pendingRefresh){
   const resumeManual=pendingPagerFocus
   needsLoadMoreResume=false;loadMoreErr='';renderPager()
   if(resumeManual)void loadMorePage()
   else maybePrefetch()
  }else if(abortedLoadMore||abortedFilter){
   if(abortedFilter&&!visible.length)renderVirtualRows(true)
   renderPager()
   if(abortedFilter)updateStatus()
  }
 }
 window.addEventListener('offline',()=>{
  if(isViewStale())return
  if(fetchCtrl||initialLoading)offlineDuringFetch=true
  if(refreshCtrl||refreshInFlight){
   offlineDuringRefresh=true
   if(fileReasonPriority(inFlightRefreshReason)>fileReasonPriority(needsOnlineRefreshReason))needsOnlineRefreshReason=inFlightRefreshReason
  }
  if(detailCtrl)offlineDuringDetail=true
  if(loadMoreCtrl||loadingMore)offlineDuringLoadMore=true
  if(filterCtrl||filterLoading)offlineDuringFilter=true
  if(activeCopyJobIds.size>0)needsOnlineRefresh=true
  if(refreshTimer||refreshRetryTimer||pendingRefresh){
   if(pendingRefresh&&fileReasonPriority(pendingRefresh.reason)>fileReasonPriority(needsOnlineRefreshReason))needsOnlineRefreshReason=pendingRefresh.reason
   cancelRefreshTimers()
   needsOnlineRefresh=true
  }
 },{signal})
 window.addEventListener('pagehide',ev=>{
  if(!ev.persisted||isViewStale())return
  offlineDuringFetch=false
  offlineDuringRefresh=false
  offlineDuringLoadMore=false
  offlineDuringFilter=false
  if(detailCtrl)abortDetailFetch()
  cancelPress()
  cancelRefreshTimers()
  if(activeCopyJobIds.size>0)needsOnlineRefresh=true
  if(fetchCtrl||initialLoading){
   listGen++
   fetchCtrl?.abort();fetchCtrl=null;initialLoading=false
  }
  if(refreshCtrl||refreshInFlight||pendingRefresh){
   if(fileReasonPriority(inFlightRefreshReason)>fileReasonPriority(needsOnlineRefreshReason))needsOnlineRefreshReason=inFlightRefreshReason
   if(pendingRefresh&&fileReasonPriority(pendingRefresh.reason)>fileReasonPriority(needsOnlineRefreshReason))needsOnlineRefreshReason=pendingRefresh.reason
   const dropped=pendingRefresh?.acks||[]
   pendingRefresh=null
   flushAckEntries(dropped,false)
   listGen++
   refreshCtrl?.abort();refreshCtrl=null;refreshInFlight=false;inFlightRefreshReason=''
   needsOnlineRefresh=true
   refreshErrCount=0
  }
  let hidFilter=false,hidLoadMore=false
  if(filterCtrl||filterLoading||filterTimer){
   if(filterTimer){clearTimeout(filterTimer);filterTimer=0}
   filterCtrl?.abort();filterCtrl=null;filterLoading=false
   hidFilter=true
   if(isFilterTailActive())needsFilterResume=true
  }
  if(loadMoreCtrl||loadingMore){
   loadMoreCtrl?.abort();loadMoreCtrl=null;loadingMore=false
   hidLoadMore=true
   if(home&&!filterText&&pageHasMore)needsLoadMoreResume=true
  }
  if(hidFilter||hidLoadMore){
   if(hidFilter&&!visible.length)renderVirtualRows(true)
   renderPager()
   if(hidFilter)updateStatus()
  }
 },{signal})
 window.addEventListener('online',retryIfUnmounted,{signal})
 window.addEventListener('pageshow',ev=>{if(ev.persisted)retryIfUnmounted()},{signal})
 document.addEventListener('visibilitychange',()=>{
  if(document.hidden){
   if(!isViewStale()&&activeCopyJobIds.size>0)needsOnlineRefresh=true
   return
  }
  if(isViewStale()||(typeof navigator!=='undefined'&&navigator.onLine===false))return
  if((!mountedOnce||!table.isConnected)&&!initialLoading){void fetchFiles();return}
  if(needsOnlineRefresh&&!initialLoading){
   const nextReason=needsOnlineRefreshReason||'change'
   needsOnlineRefresh=false
   needsOnlineRefreshReason=''
   refreshErrCount=0
   scheduleSilentRefresh({reason:nextReason,resync:true,opaque:true,immediate:true})
  }
 },{signal})
 if(home){
 area.ondragover=e=>{
  e.preventDefault()
  if(activeDrag){if(e.dataTransfer)e.dataTransfer.dropEffect='none';area.classList.remove('drop');setDropRow(null);return}
  if(isReadOnlyDir()){if(e.dataTransfer)e.dataTransfer.dropEffect='none';area.classList.remove('drop');setDropRow(null);return}
  setDropRow(null)
  area.classList.add('drop')
 }
 area.ondragleave=e=>{
  area.classList.remove('drop')
  if(!(e.relatedTarget instanceof Node)||!area.contains(e.relatedTarget))setDropRow(null)
 }
 area.ondrop=e=>{
  e.preventDefault();area.classList.remove('drop');setDropRow(null)
  if(e.dataTransfer?.getData('application/x-drive-ids')){activeDrag=null;return}
  if(isReadOnlyDir()){toast(t(readOnlyDirText),true);return}
  let target=currentFolder
  enqueueDrop(parent,e.dataTransfer,currentUploadTargetLabel(),{signal,blocked:()=>{
   if(isViewStale()||activeParent!==parent||isReadOnlyDir())return true
   if(!parent)return !!currentFolder
   const cur=currentFolder
   if(!cur||cur.id!==parent||!cur.ownerId||!['owner','write'].includes(cur.permission))return true
   // The first listing may have arrived while the upload module was loading.
   target??=cur
   return cur.id!==target.id||cur.ownerId!==target.ownerId||cur.permission!==target.permission||
    cur.shareRootId!==target.shareRootId||cur.shareId!==target.shareId
  }})
 }
 window.addEventListener('paste',e=>{
  if(!sameFolderView()||!e.clipboardData?.files.length||document.querySelector('dialog'))return
  if(folderWriteBlocked()){toast(t(folderWriteHint()),true);return}
  enqueueFiles(parent,pastedFiles(e.clipboardData.files),currentUploadTargetLabel(),folderUploadGuard())
 },{signal})
 }
 const winIme=trackIme(window,signal)
 window.addEventListener('keydown',e=>{
 clearSuppressedClick()
 clearSuppressedExitOpen()
 if(e.defaultPrevented||isViewStale()||winIme.guard(e)||document.querySelector('dialog'))return
 const elTarget=e.target instanceof Element?e.target:null
 if(!elTarget||elTarget!==document.activeElement||elTarget.closest('input:not([name="selected"]),textarea,select,[contenteditable]'))return
 const inList=table.contains(elTarget)
 const inDetails=!pane.hidden&&pane.contains(elTarget)
 const rowEl=inList?elTarget.closest<HTMLElement>('.fileRow'):null
 const rowIdx=rowEl?.dataset.entryId?visible.findIndex(y=>y.id===rowEl.dataset.entryId):-1
 if(rowIdx>=0&&e.repeat&&(e.key==='Enter'||e.key===' ')&&!elTarget?.closest('[data-row-action],input:not([name="selected"])')){
  e.preventDefault()
  return
 }
 const plain=!e.ctrlKey&&!e.metaKey&&!e.altKey
 if(elTarget.matches('input')&&(rowIdx<0||!elTarget.matches('.rowCheck > input[type="checkbox"]')))return
 if(plain&&(e.key.length===1||e.key==='F2'||e.key==='Delete')&&(e.repeat||(!inList&&!inDetails)))return
 if((e.key==='F10'&&e.shiftKey)||e.key==='ContextMenu'){
  const item=rowIdx>=0?visible[rowIdx]:focus||[...selected][0]
  if(!item)return
  e.preventDefault()
  focus=item
  menu(item,document.activeElement instanceof HTMLElement?document.activeElement:null)
  return
 }
 if(inList&&['ArrowUp','ArrowDown','Home','End'].includes(e.key)&&visible.length){
  pendingRestoredFocusIds=[]
  abortFocusLookup()
  clearLocateNotice()
  e.preventDefault()
  const idx=rowIdx>=0?rowIdx:focus?visible.indexOf(focus):-1
  const next=e.key==='Home'?0:e.key==='End'?visible.length-1:Math.max(0,Math.min(visible.length-1,idx+(e.key==='ArrowDown'?1:-1)))
  if(e.shiftKey){
   selGen++
   if(!selected.size&&idx>=0){anchor=idx;multiOriginId=visible[idx].id}
   else if(!multiOriginId)multiOriginId=visible[anchor]?.id||visible[next].id
   visible.slice(Math.min(anchor,next),Math.max(anchor,next)+1).forEach(y=>selected.add(y))
   announce(selected.size+' '+t('项已选|selected|件選択中'))
  }else{
   anchor=next
  }
  focus=visible[next];draw()
  focusEntry(visible[next].id)
  return
 }
 // Only the row's filename button owns Space. Suppress its native click even for
 // unsupported modifiers so Shift+Space cannot accidentally open a preview.
 if(rowIdx>=0&&elTarget.matches('button.filename')){
  const item=visible[rowIdx]
  const space=e.key===' '
  const pick=!e.shiftKey&&!e.altKey&&(space?e.ctrlKey!==e.metaKey:plain&&e.key.toLowerCase()==='x')
  if(space||pick){
   e.preventDefault()
   if(pick)toggleSelection(item,rowIdx,'name')
   else if(plain&&!e.shiftKey&&!trash&&item.kind==='file'){
    pendingRestoredFocusIds=[];abortFocusLookup();clearLocateNotice()
    open(item,{hasKeyFocus:()=>state.user?.id===folderUid&&visible.includes(item)&&
     document.activeElement===entryRow(item.id)?.querySelector('.filename')})
   }
   return
  }
 }
 if(e.key==='Escape'){
  if(inspect&&!matchMedia('(min-width:1280px)').matches){e.preventDefault();closeInspector();return}
  if(isSelecting()){e.preventDefault();exitMultiSelect();return}
  if(focus){const keepId=focus.id;focus=undefined;draw();focusEntry(keepId)}
  return
 }
 if(!e.ctrlKey&&!e.metaKey&&!e.altKey&&(e.key==='i'||e.key==='I')){if(inspect)closeInspector();else openInspector(document.activeElement instanceof HTMLElement?document.activeElement:null)}
 if(e.key.toLowerCase()==='z'&&(e.ctrlKey||e.metaKey)&&!e.shiftKey&&!e.altKey&&!e.repeat){
  if(triggerKeyboardUndo()){e.preventDefault();return}
 }
 if(e.key.toLowerCase()==='a'&&(e.ctrlKey||e.metaKey)){
  e.preventDefault()
  if(!visible.length)return
  selGen++
  if(!multiOriginId)multiOriginId=focus?.id||visible[0].id
  visible.forEach(x=>selected.add(x))
  announce(selected.size+' '+t(hasMoreInCurrentView()?'项已选（仅含当前已加载项）|selected (loaded items only)|件選択中（読込済みのみ）':'项已选|selected|件選択中'))
  preserveTableFocus(draw)
  return
 }
 if(plain&&e.key==='?'){
  e.preventDefault()
  const prevFocus=document.activeElement instanceof HTMLElement?document.activeElement:null
  const mod=/^(Mac|iPad|iPhone|iPod)/.test(navigator.platform)?'⌘':'Ctrl'
  const rows:[string,string][]=[
   [mod+' + K / /','聚焦全盘搜索|Focus global search|全体検索にフォーカス'],
   ['↑ / ↓ / Home / End','在列表中移动当前焦点|Move focus between items|項目間でフォーカスを移動'],
   ['Enter','打开文件夹或预览当前文件|Open folder or preview file|フォルダを開く／ファイルをプレビュー'],
   ['Space','预览聚焦的文件（回收站除外）|Preview the focused file outside Trash|フォーカス中のファイルをプレビュー（ゴミ箱を除く）'],
   ['X / '+mod+' + Space','切换当前项的选中状态|Toggle selection of the focused item|フォーカス中の項目の選択を切り替える'],
   ['Shift + ↑ / ↓ / Home / End','连续范围多选|Extend range selection|連続範囲を複数選択'],
   [mod+' + A','全选当前已加载项（批量操作单次上限 1,000 项）|Select all loaded items (up to 1,000 per batch action)|読込済み項目をすべて選択（一括操作の上限は 1,000 件）'],
   ['Esc','关闭详情面板、退出多选或清除焦点|Close details, exit multi-select, or clear focus|詳細を閉じる・選択解除・フォーカス解除'],
   ['Shift + F10 / Menu','打开当前项操作菜单|Open item action menu|項目アクションメニューを開く'],
   ['I','打开或关闭详情面板|Toggle details inspector|詳細パネルの表示切替'],
   ['F2','重命名单个可写项（只读目录、共享根与回收站不可用）|Rename single writable item (unavailable in read-only folders, shared roots, and Trash)|書き込み可能な単一項目の名前変更（閲覧専用・共有ルート・ゴミ箱では不可）'],
   ['S','收藏或取消收藏（支持多选，回收站不可用）|Favorite or unfavorite (supports multi-select; unavailable in Trash)|お気に入り登録・解除（複数選択可・ゴミ箱では不可）'],
   ['Delete','移入回收站（仅可写项；回收站中为彻底删除，需确认）|Move writable items to trash (permanently delete in Trash with confirmation)|書き込み可能項目をゴミ箱へ移動（ゴミ箱では完全削除・確認あり）'],
   [mod+' + Z','5 秒内撤销最近一次移动、重命名或移入回收站（按后进先出）|Undo recent move, rename, or move to trash within 5s (LIFO)|直近の移動・名前変更・ゴミ箱移動を5秒以内に取り消し（後入れ先出し）'],
   ['?','打开本快捷键说明|Show this shortcuts guide|このショートカット一覧を表示']
  ]
  const ctxNotice=isReadOnlyDir()
   ?h('p','envNotice wrap',t('当前处于只读共享目录：重命名（F2）与删除（Delete）不可用；打开、预览、详情（I）、收藏（S）与多选仍可使用。|Current folder is a read-only share: Rename (F2) and Delete are disabled; open, preview, details (I), favorite (S), and selection remain available.|現在は読み取り専用の共有フォルダです。名前変更（F2）と削除（Delete）は無効で、閲覧・詳細（I）・お気に入り（S）・選択は利用できます。'))
   :trash
    ?h('p','envNotice wrap',t('当前处于回收站：Delete 将触发彻底删除确认；重命名（F2）与收藏（S）在回收站中不可用。|You are in Trash: Delete prompts for permanent deletion; Rename (F2) and Favorite (S) are unavailable here.|現在はゴミ箱を表示中です。Delete で完全削除の確認が開き、名前変更（F2）とお気に入り（S）は利用できません。'))
    :null
  const helpDlg=modal('键盘快捷键|Keyboard shortcuts|キーボードショートカット',
   hint('单键快捷键仅在文件列表或详情栏获得焦点时生效。预览和切换选择时请聚焦项目名称。输入文字或使用输入法选词时暂停快捷键。播放器内按 ? 查看播放快捷键。|Single-key shortcuts work in the file list or details pane. Focus an item name to preview or toggle selection. Shortcuts pause during text input or IME composition. Press ? in the player for playback shortcuts.|単独キーはファイル一覧または詳細パネルにフォーカスがあるときに使用できます。プレビューや選択の切り替えは項目名にフォーカスしてください。文字入力・変換中は無効です。プレーヤーでは ? で再生用の一覧を表示します。'),
   ctxNotice,
   h('div','stack shortcutList',...rows.map(([k,desc])=>h('div','row shortcutRow',h('kbd','',k),h('span','wrap',t(desc)))))
  )
  helpDlg.append(row(btn(closeText,()=>helpDlg.close(),'end outline')))
  attachModalFocusReturn(helpDlg,prevFocus)
  return
 }
 const xs=selected.size?[...selected]:rowIdx>=0?[visible[rowIdx]]:focus?[focus]:[]
 if(!xs.length)return
 if(plain&&!e.repeat&&e.key==='Enter'&&rowIdx>=0&&!elTarget.closest('button,input,a')){
  e.preventDefault()
  if(selectMode||(isSelecting()&&(isMobile()||touchMode))){
   if(rowIdx>=0)toggleSelection(visible[rowIdx],rowIdx,(isMobile()||touchMode)?'name':'check')
   return
  }
  open(visible[rowIdx])
  return
 }
 const favShortcut=!e.ctrlKey&&!e.metaKey&&!e.altKey&&(e.key==='s'||e.key==='S')
 const label=!e.ctrlKey&&!e.metaKey&&!e.altKey?({F2:rename,Delete:trash?purge:remove} as Data)[e.key]:undefined
 if(favShortcut||label){
  e.preventDefault()
  if(guardUnreliableList())return
  if(xs.length>BATCH_SELECT_MAX){toast(t('一次最多处理 1000 项，请减少选择|Up to 1,000 items can be processed at once. Reduce your selection.|一度に処理できるのは最大 1,000 件です。選択を減らしてください。'),true);return}
  if(e.key==='F2'){
   if(trash){toast(t('回收站中的项目不可重命名，请先还原。|Items in Trash cannot be renamed; restore them first.|ゴミ箱内の項目は名前変更できません。先に復元してください。'),true);return}
   if(xs.length!==1){toast(t('重命名仅支持单个项目，请只选择一项。|Rename applies to a single item; select one item.|名前変更は単一項目のみ対応しています。1件のみ選択してください。'),true);return}
   if(!canModify(xs[0])){
    toast(t(isSharedRoot(xs[0])?'共享文件夹根目录仅所有者可重命名。|Only the owner can rename a shared folder root.|共有フォルダのルートは所有者のみ名前変更できます。':readOnlyDirText),true)
    return
   }
   renameItem(xs[0],document.activeElement instanceof HTMLElement?document.activeElement:null,makeMutCtx())
   return
  }
  if(e.key==='Delete'&&!trash&&xs.some(y=>!canModify(y))){
   toast(t(isReadOnlyDir()?readOnlyDirText:'所选项目包含只读项或共享文件夹根目录，无法删除。|Selection includes a read-only item or shared folder root and cannot be deleted.|読み取り専用項目または共有フォルダのルートが含まれるため削除できません。'),true)
   return
  }
  if(e.key==='Delete'&&trash&&xs.some(y=>Boolean(y.permission&&y.permission!=='owner'))){
   toast(t('在他人共享文件夹中删除的项目不能彻底删除，仅所有者可彻底删除；您可直接还原。|Items deleted in others’ shared folders cannot be permanently deleted; only the owner can delete them forever. You can still restore them.|他人の共有フォルダ内で削除した項目は完全削除できません（所有者のみ実行可）。復元は可能です。'),true)
   return
  }
  const acts=actions(xs)
  if(favShortcut){
   if(trash)return
   const favBtn=acts.find(b=>b.textContent===t(views.favorites)||b.textContent===t('取消收藏|Unfavorite|解除'))
   favBtn?.click()
  }else if(label){
   acts.find(b=>b.textContent===t(label))?.click()
  }
 }
 },{signal})
 return wrap
}
