// SPDX-License-Identifier: AGPL-3.0-only
import {api, files, filePath, folder, multipart, response, id, ApiError, type Entry, type Data} from './api'
import {
  h, div, row, btn, go, input, title, hint, t, lang, state, toast,
  modal, size, date, closeText, retry, done, message, notifSync, validateEntryName, views,
  writeFocusIntent, clearFocusIntent, type Action
} from './ui'

class FolderCreateConflictError extends Error {
 folderName:string
 suggestedName:string
 relDirPath:string
 causeErr:ApiError
 constructor(folderName:string,suggestedName:string,relDirPath:string,causeErr:ApiError){
  super(causeErr.message)
  this.folderName=folderName
  this.suggestedName=suggestedName
  this.relDirPath=relDirPath
  this.causeErr=causeErr
 }
}
function formatLocalModified(ms:number):string{
 if(!Number.isFinite(ms)||ms<=0)return '—'
 try{return date(new Date(ms).toISOString())}catch{return '—'}
}
function overwrittenMessage(savedName=''):string{
 const l=lang()
 if(savedName){
  if(l==='en')return `Replaced existing file "${savedName}" (previous version kept).`
  if(l==='ja')return `既存ファイル「${savedName}」を置き換えました（以前のバージョンは保持されています）。`
  return `已覆盖原文件「${savedName}」（旧版本已保留）。`
 }
 return t('已覆盖原文件（旧版本已保留）。|Replaced existing file (previous version kept).|既存ファイルを置き換えました（以前のバージョンは保持されています）。')
}
function savedNewAfterTargetGoneMessage(fileName:string):string{
 const l=lang()
 if(l==='en')return `Original same-name file no longer existed; saved as new file "${fileName}".`
 if(l==='ja')return `元の同名ファイルが存在しなかったため、新規ファイル「${fileName}」として保存しました。`
 return `原同名文件已不存在，已保存为新文件「${fileName}」。`
}
function savedNameUnconfirmedMessage(autoRenameRequested:boolean):string{
 return t(autoRenameRequested
  ?'已完成上传，但服务端回执未返回实际落盘文件名；请点击「查看文件」核对实际名称（未按本地原名假定为最终名称）。|Upload completed, but the server receipt did not include the actual saved filename. Click "View file" to check the saved name (the original local name is not assumed to be final).|アップロードは完了しましたが、サーバーのレシートに実際の保存ファイル名が含まれていませんでした。「ファイルを表示」で実際の名前を確認してください（元のファイル名を最終名とはみなしていません）。'
  :'已完成上传，但服务端回执未返回实际落盘文件名；请点击「查看文件」核对实际名称。|Upload completed, but the server receipt did not include the actual saved filename. Click "View file" to check the saved name.|アップロードは完了しましたが、サーバーのレシートに実際の保存ファイル名が含まれていませんでした。「ファイルを表示」で実際の名前を確認してください。')
}
function folderCreateConflictMessage(err:FolderCreateConflictError):string{
 const l=lang()
 const sug=err.suggestedName
 if(l==='en'){
  return sug
   ?`Cannot create folder "${err.relDirPath}": an item with the same name already exists in the destination (suggested folder name: "${sug}"; folders are not merged or renamed automatically). Rename the local folder or clear the destination conflict before retrying, or skip/cancel.`
   :`Cannot create folder "${err.relDirPath}": an item with the same name already exists in the destination (folders are not merged or renamed automatically). Rename the local folder or clear the destination conflict before retrying, or skip/cancel.`
 }
 if(l==='ja'){
  return sug
   ?`フォルダ「${err.relDirPath}」を作成できません：保存先に同名の項目がすでに存在します（候補名「${sug}」、フォルダの自動統合・自動改名は行いません）。保存先を整理するかローカルのフォルダ名を変更してから再試行するか、スキップまたは中止してください。`
   :`フォルダ「${err.relDirPath}」を作成できません：保存先に同名の項目がすでに存在します（フォルダの自動統合・自動改名は行いません）。保存先を整理するかローカルのフォルダ名を変更してから再試行するか、スキップまたは中止してください。`
 }
 return sug
  ?`无法创建目录「${err.relDirPath}」：目标位置已存在同名项目（建议目录名「${sug}」，系统不会自动合并或改名目录）。请先整理目标目录或调整本地文件夹名称后重试，也可跳过或取消。`
  :`无法创建目录「${err.relDirPath}」：目标位置已存在同名项目（系统不会自动合并或改名目录）。请先整理目标目录或调整本地文件夹名称后重试，也可跳过或取消。`
}

function readHeaderEncodedName(r:Response,headerName:string):string{
 const raw=(r.headers.get(headerName)||'').trim()
 if(!raw)return ''
 try{return decodeURIComponent(raw)}catch{return raw}
}
function readConflictCopyFromResponse(r:Response):{conflictCopy:boolean;conflictCopyName:string}{
 if(r.headers.get('Upload-Conflict-Copy')!=='1')return {conflictCopy:false,conflictCopyName:''}
 return {conflictCopy:true,conflictCopyName:readHeaderEncodedName(r,'Upload-Conflict-Name')}
}
function collapseQueueForNavigation(){
 if(tasks.isConnected&&!tasks.classList.contains('mini')){
  tasks.classList.add('mini')
  syncQueueToggle(true)
 }
}
function openCompletedFile(fileId:string,parentId?:string,expectedUid?:string){
 if(expectedUid&&state.user?.id!==expectedUid)return
 if(fileId){
  writeFocusIntent(fileId,'files',parentId||'',expectedUid||state.user?.id||'')
 }else{
  clearFocusIntent()
 }
 collapseQueueForNavigation()
 go(parentId?'files/'+id(parentId):'files')
}
function openTargetFolder(parentId:string,expectedUid?:string){
 if(expectedUid&&state.user?.id!==expectedUid)return
 clearFocusIntent()
 collapseQueueForNavigation()
 go(parentId?'files/'+id(parentId):'files')
}
const selectedFolderFallback='指定文件夹|Selected folder|指定フォルダ'
function resolveTaskDestination(parentId:string,targetLabel?:string):string{
 const clean=(targetLabel||'').trim()
 if(clean)return clean
 return parentId?t(selectedFolderFallback):t(views.files)
}
function formatEntryLocation(entry:Entry):string{
 const rootName=(entry.sharedWithMe||entry.shareRootId)?t(views.shared):t(views.files)
 const segs=typeof entry.path==='string'&&entry.path?entry.path.split('/').filter(Boolean):[]
 if(entry.kind==='folder'&&typeof entry.name==='string'&&entry.name)segs.push(entry.name)
 return segs.length?`${rootName} / ${segs.join(' / ')}`:rootName
}
async function resolveVisibleEntryMeta(entryId:string):Promise<Entry|null>{
 if(!entryId)return null
 try{
  const entry=await api<Entry>(filePath(entryId),'GET')
  return entry&&typeof entry==='object'?entry:null
 }catch{
  return null
 }
}
function formatDestinationText(label:string):string{
 const l=lang()
 if(l==='en')return `Destination: ${label}`
 if(l==='ja')return `保存先：${label}`
 return `目标位置：${label}`
}
function savedAsMessage(fileName:string):string{
 const l=lang()
 if(l==='en')return `Saved as "${fileName}".`
 if(l==='ja')return `「${fileName}」として保存しました。`
 return `已保存为「${fileName}」。`
}
function conflictCopyMessage(savedName:string):string{
 const l=lang()
 if(savedName){
  if(l==='en')return `Original file changed elsewhere; saved as conflict copy "${savedName}" (both versions preserved).`
  if(l==='ja')return `元のファイルが変更されていたため、競合コピー「${savedName}」として保存しました（両方の内容を保持）。`
  return `原文件已被其他窗口或设备修改，已另存为冲突副本「${savedName}」（两份内容均已保留）。`
 }
 if(l==='en')return 'Original file changed elsewhere; saved as a conflict copy (both versions preserved).'
 if(l==='ja')return '元のファイルが変更されていたため、競合コピーとして保存しました（両方の内容を保持）。'
 return '原文件已被其他窗口或设备修改，已另存为冲突副本（两份内容均已保留）。'
}
function recoveredCompletedMessage(fileName:string):string{
 const l=lang()
 if(fileName){
  if(l==='en')return `"${fileName}" already finished uploading and was saved (no need to upload again).`
  if(l==='ja')return `「${fileName}」はすでにアップロード完了して保存済みです（再アップロード不要）。`
  return `「${fileName}」已完成上传并保存（无需重复上传）。`
 }
 if(l==='en')return 'This file already finished uploading and was saved (no need to upload again).'
 if(l==='ja')return 'このファイルはすでにアップロード完了して保存済みです（再アップロード不要）。'
 return '该文件已完成上传并保存（无需重复上传）。'
}
function recoveredRenamedMessage(fileName:string):string{
 const l=lang()
 if(fileName){
  if(l==='en')return `Already finished uploading and auto-renamed to "${fileName}" (no need to upload again).`
  if(l==='ja')return `すでにアップロード完了し、「${fileName}」へ自動改名して保存済みです（再アップロード不要）。`
  return `已完成上传并因同名自动改名为「${fileName}」（无需重复上传）。`
 }
 return recoveredCompletedMessage('')
}

function notifyUploadFilesChanged(uid?:string,parentId?:string){
 const detail:{uid?:string;parentId?:string;handled:boolean}={uid,handled:false,...(parentId!==undefined?{parentId}:{})}
 window.dispatchEvent(new CustomEvent('fileschanged',{detail}))
 if(!detail.handled&&uid)notifSync.broadcastFilesChanged(uid)
}
function notifyUploadSpaceChanged(uid?:string,broadcastCrossTab=true){
 window.dispatchEvent(new CustomEvent('spacechanged',{detail:uid?{uid}:{}}))
 if(broadcastCrossTab&&uid)notifSync.broadcastSpaceChanged(uid)
}
function notifyUploadFilesAndSpaceChanged(uid?:string,parentId?:string){
 notifyUploadFilesChanged(uid,parentId)
 notifyUploadSpaceChanged(uid,false)
}
function notifyUploadStateChanged(uid?:string,uploadId?:string){
 window.dispatchEvent(new CustomEvent('uploadstatechanged',{detail:{uid:uid||state.user?.id||'',id:uploadId||''}}))
}

const tasks=h('aside','tasks stack')
const upload='上传文件|Upload files|ファイルをアップロード'
const smallLimit=4*1024**2
const chunkSize=4*1024**2
const maxRetries=4
const isOffline=():boolean=>typeof navigator!=='undefined'&&navigator.onLine===false

type TaskControl={
 abortLocal:(removeUI:boolean)=>void
 cancel:(silent?:boolean)=>Promise<CancelUploadResult>
 onOnline:()=>void
 onOffline:()=>void
 onForeground:()=>void
 onPageHide:()=>void
 onPageShow:()=>void
 onStorageChange:()=>void
 sessionId:()=>string
 canReopenResume:()=>boolean
 state:()=>TaskRowState
 label:()=>string
 abandonCancelAndResume:()=>void
 verifyWithServer:(signal?:AbortSignal)=>Promise<'completed'|'active'|'gone'|'unconfirmed'|'skipped'>
 focus:()=>void
}

export type TaskRowState='queued'|'uploading'|'waiting'|'paused'|'cancelling'|'cancel_pending'|'uncertain'|'error'|'done'|'skipped'
export type CancelUploadOutcome='cancelled'|'completed'|'unconfirmed'
export type CancelUploadResult={
 outcome:CancelUploadOutcome
 offset?:number
 error?:unknown
 fromConflict?:boolean
 alreadyGone?:boolean
 fileId?:string
 fileName?:string
 parentId?:string
 conflictCopy?:boolean
 conflictCopyName?:string
 message:string
}
export type ReconcileUploadsSummary={
 completed:number
 gone:number
 unconfirmed:number
 unconfirmedNames:string[]
}
export type VerifyUploadResult={
 outcome:'completed'|'active'|'gone'|'unconfirmed'
 offset?:number
 message:string
}

const activeTasks=new Set<TaskControl>()
const pendingCancels=new Map<string,Promise<CancelUploadResult>>()
const reconcilingUploads=new Map<string,Promise<boolean>>()
const reconciledSessions=new Map<string,number>()
let queueEpoch=0
let taskSeq=0
let needsReceiptReconcile=false
let toggleQueueBtn:HTMLButtonElement|null=null
let closeQueueBtn:HTMLButtonElement|null=null
let queueTitleEl:HTMLElement|null=null
let queueSummaryEl:HTMLElement|null=null
let queueBarEl:HTMLElement|null=null
let clearDoneBtn:HTMLButtonElement|null=null
let unfinishedQueueBtn:HTMLButtonElement|null=null
let queueLiveEl:HTMLElement|null=null
let uploadBeforeUnloadBound=false

function onUploadBeforeUnload(ev:BeforeUnloadEvent){
 if(!state.user||!tasks.isConnected)return
 ev.preventDefault()
 ev.returnValue=''
}
function syncUploadBeforeUnload(hasInFlight:boolean){
 if(typeof window==='undefined')return
 if(hasInFlight&&!uploadBeforeUnloadBound){
  window.addEventListener('beforeunload',onUploadBeforeUnload)
  uploadBeforeUnloadBound=true
 }else if(!hasInFlight&&uploadBeforeUnloadBound){
  window.removeEventListener('beforeunload',onUploadBeforeUnload)
  uploadBeforeUnloadBound=false
 }
}
function resetQueueRefs(){
 tasks.classList.remove('mini','hasError','hasWarn','allDone')
 toggleQueueBtn=null
 closeQueueBtn=null
 queueTitleEl=null
 queueSummaryEl=null
 queueBarEl=null
 clearDoneBtn=null
 unfinishedQueueBtn=null
 queueLiveEl=null
 syncUploadBeforeUnload(false)
}
function announceQueue(msg:string){
 if(!queueLiveEl||!tasks.isConnected)return
 queueLiveEl.textContent=''
 queueMicrotask(()=>{if(queueLiveEl&&tasks.isConnected)queueLiveEl.textContent=msg})
}
function clearCompletedTasks(){
 const doneRows=Array.from(tasks.querySelectorAll<HTMLElement>('.taskItem[data-task-state="done"],.taskItem[data-task-state="skipped"]'))
 if(!doneRows.length)return
 const hadFocus=tasks.contains(document.activeElement)
 for(const el of doneRows)el.remove()
 pruneTasksBox()
 syncDuplicateTaskLabels()
 syncQueueSummary()
 if(!tasks.isConnected){
  if(hadFocus&&!document.querySelector('dialog[open]'))focusFallbackAfterQueueRemoved()
  return
 }
 const rem=tasks.querySelectorAll('.taskItem').length
 const l=lang()
 announceQueue(l==='en'
  ?`Cleared ${doneRows.length} finished item(s); ${rem} item(s) remaining.`
  :l==='ja'
   ?`終了済み ${doneRows.length} 件をクリアしました（残り ${rem} 件）。`
   :`已清除 ${doneRows.length} 项已结束记录，剩余 ${rem} 项待处理。`)
 if(hadFocus&&!document.querySelector('dialog[open]')){
  const act=document.activeElement
  if(!act||act===document.body||!act.isConnected||!tasks.contains(act)||(act instanceof HTMLElement&&act.hidden)){
   const nextTarget=tasks.querySelector<HTMLElement>('.taskItem button:not(:disabled)')||toggleQueueBtn
   nextTarget?.focus({preventScroll:true})
  }
 }
}

function syncQueueSummary(){
 if(!tasks.isConnected&&!queueSummaryEl&&!queueTitleEl){
  syncUploadBeforeUnload(false)
  return
 }
 const rows=Array.from(tasks.querySelectorAll<HTMLElement>('.taskItem'))
 const curUid=state.user?.id||''
 let uploading=0,waiting=0,cancelling=0,queued=0,paused=0,unsavedPaused=0,serverSessions=0,doneCount=0,renamedCount=0,overwrittenCount=0,conflictCopyCount=0,nameUnconfirmedCount=0,skippedCount=0,uncertainCount=0,cancelPendingCount=0,errCount=0
 for(const r of rows){
  const st=(r.dataset.taskState||'') as TaskRowState|''
  const sid=r.dataset.sessionId||''
  const hasSess=r.dataset.hasSession==='1'&&sid!==''
  if(st!=='done'&&st!=='skipped'&&hasSess)serverSessions++
  if(st==='uploading')uploading++
  else if(st==='waiting')waiting++
  else if(st==='cancelling')cancelling++
  else if(st==='queued')queued++
  else if(st==='paused'){
   paused++
   const taskCtl=sid?findActiveTask(sid):undefined
   const resumableOnReopen=taskCtl?taskCtl.canReopenResume():(hasSess&&hasReadableResumeStamp(sid,curUid))
   if(!resumableOnReopen)unsavedPaused++
  }
  else if(st==='done'){
   doneCount++
   if(r.dataset.taskConflictCopy==='1')conflictCopyCount++
   else if(r.dataset.taskRenamed==='1')renamedCount++
   else if(r.dataset.taskOverwritten==='1')overwrittenCount++
   if(r.dataset.taskNameUnconfirmed==='1')nameUnconfirmedCount++
  }
  else if(st==='skipped')skippedCount++
  else if(st==='uncertain')uncertainCount++
  else if(st==='cancel_pending')cancelPendingCount++
  else if(st==='error')errCount++
 }
 const l=lang()
 const total=rows.length
 const finishedCount=doneCount+skippedCount
 const unconfirmed=uncertainCount+cancelPendingCount
 const attention=errCount+unconfirmed
 const inFlight=uploading+waiting+cancelling+queued
 syncUploadBeforeUnload(inFlight>0||unsavedPaused>0)
 tasks.classList.toggle('hasError',errCount>0||cancelPendingCount>0)
 tasks.classList.toggle('hasWarn',errCount===0&&cancelPendingCount===0&&(uncertainCount>0||waiting>0))
 tasks.classList.toggle('allDone',total>0&&doneCount===total)
 let headline=t(upload)
 if(attention>0){
  if(errCount>0&&unconfirmed>0){
   headline=l==='en'?`⚠ ${errCount} failed · ${unconfirmed} unconfirmed`:l==='ja'?`⚠ ${errCount} 件失敗 · ${unconfirmed} 件未確認`:`⚠ ${errCount} 项失败 · ${unconfirmed} 项待核实`
  }else if(errCount>0){
   headline=l==='en'?`⚠ ${errCount} failed`:l==='ja'?`⚠ ${errCount} 件失敗`:`⚠ ${errCount} 项失败`
  }else{
   headline=l==='en'?`? ${unconfirmed} outcome(s) unconfirmed`:l==='ja'?`? ${unconfirmed} 件の結果が未確認`:`? ${unconfirmed} 项结果待核实`
  }
 }else if(waiting>0){
  headline=l==='en'?`↻ Waiting to retry (${waiting})`:l==='ja'?`↻ 再試行待機 ${waiting} 件`:`↻ 等待重试 ${waiting} 项`
 }else if(cancelling>0){
  headline=l==='en'?`↻ Cancelling (${cancelling})`:l==='ja'?`↻ 中止確認中 ${cancelling} 件`:`↻ 正在取消 ${cancelling} 项`
 }else if(paused>0){
  headline=l==='en'?`⏸ ${paused} paused`:l==='ja'?`⏸ 一時停止 ${paused} 件`:`⏸ 已暂停 ${paused} 项`
 }else if(uploading+queued>0){
  const n=uploading+queued
  headline=l==='en'?`⬆ Uploading ${n}`:l==='ja'?`⬆ アップロード中 ${n} 件`:`⬆ 上传中 ${n} 项`
 }else if(doneCount>0&&skippedCount>0){
  headline=l==='en'?`✓ ${doneCount} uploaded · ${skippedCount} skipped`:l==='ja'?`✓ 完了 ${doneCount} 件 · スキップ ${skippedCount} 件`:`✓ 已完成 ${doneCount} 项 · 已跳过 ${skippedCount} 项`
 }else if(skippedCount>0&&doneCount===0){
  headline=l==='en'?`⊘ ${skippedCount} skipped`:l==='ja'?`⊘ スキップ ${skippedCount} 件`:`⊘ 已跳过 ${skippedCount} 项`
 }else if(total>0&&doneCount===total){
  headline=l==='en'?`✓ ${doneCount} uploaded`:l==='ja'?`✓ アップロード完了 ${doneCount} 件`:`✓ 上传完成 ${doneCount} 项`
 }
 const parts:string[]=[]
 if(errCount)parts.push(l==='en'?`${errCount} failed`:l==='ja'?`失敗 ${errCount}`:`失败 ${errCount}`)
 if(uncertainCount)parts.push(l==='en'?`${uncertainCount} unknown`:l==='ja'?`結果不明 ${uncertainCount}`:`结果未知 ${uncertainCount}`)
 if(cancelPendingCount)parts.push(l==='en'?`${cancelPendingCount} cancel pending`:l==='ja'?`中止未確認 ${cancelPendingCount}`:`待确认取消 ${cancelPendingCount}`)
 if(waiting)parts.push(l==='en'?`${waiting} waiting`:l==='ja'?`再試行待機 ${waiting}`:`等待重试 ${waiting}`)
 if(paused)parts.push(l==='en'?`${paused} paused`:l==='ja'?`一時停止 ${paused}`:`已暂停 ${paused}`)
 if(uploading)parts.push(l==='en'?`${uploading} uploading`:l==='ja'?`送信中 ${uploading}`:`上传中 ${uploading}`)
 if(cancelling)parts.push(l==='en'?`${cancelling} cancelling`:l==='ja'?`中止中 ${cancelling}`:`取消中 ${cancelling}`)
 if(queued)parts.push(l==='en'?`${queued} queued`:l==='ja'?`待機 ${queued}`:`排队 ${queued}`)
 if(doneCount){
  const doneSubs:string[]=[]
  if(renamedCount>0)doneSubs.push(l==='en'?`${renamedCount} renamed`:l==='ja'?`改名 ${renamedCount}`:`改名 ${renamedCount}`)
  if(overwrittenCount>0)doneSubs.push(l==='en'?`${overwrittenCount} replaced`:l==='ja'?`上書き ${overwrittenCount}`:`覆盖 ${overwrittenCount}`)
  if(conflictCopyCount>0)doneSubs.push(l==='en'?`${conflictCopyCount} conflict copy`:l==='ja'?`競合コピー ${conflictCopyCount}`:`冲突副本 ${conflictCopyCount}`)
  if(nameUnconfirmedCount>0)doneSubs.push(l==='en'?`${nameUnconfirmedCount} name unconfirmed`:l==='ja'?`保存名未確認 ${nameUnconfirmedCount}`:`名称待核对 ${nameUnconfirmedCount}`)
  const subTxt=doneSubs.join(l==='en'?', ':'、')
  const doneTxt=subTxt
   ?(l==='en'?`${doneCount} done (${subTxt})`:l==='ja'?`完了 ${doneCount}（${subTxt}）`:`已完成 ${doneCount}（${subTxt}）`)
   :(l==='en'?`${doneCount} done`:l==='ja'?`完了 ${doneCount}`:`已完成 ${doneCount}`)
  parts.push(doneTxt)
 }
 if(skippedCount)parts.push(l==='en'?`${skippedCount} skipped`:l==='ja'?`スキップ ${skippedCount}`:`已跳过 ${skippedCount}`)
 const summary=(parts.length>1||renamedCount>0||overwrittenCount>0||conflictCopyCount>0||nameUnconfirmedCount>0)?parts.join(' · '):''
 if(queueTitleEl)queueTitleEl.textContent=headline
 if(queueSummaryEl){
  queueSummaryEl.textContent=summary
  queueSummaryEl.hidden=!summary
 }
 if(clearDoneBtn){
  clearDoneBtn.hidden=finishedCount===0
  if(finishedCount>0){
   if(skippedCount===0){
    clearDoneBtn.textContent=l==='en'?`Clear completed (${doneCount})`:l==='ja'?`完了済みをクリア (${doneCount})`:`清除已完成 (${doneCount})`
   }else if(doneCount===0){
    clearDoneBtn.textContent=l==='en'?`Clear skipped (${skippedCount})`:l==='ja'?`スキップ済みをクリア (${skippedCount})`:`清除已跳过 (${skippedCount})`
   }else{
    clearDoneBtn.textContent=l==='en'?`Clear finished (${finishedCount})`:l==='ja'?`終了済みをクリア (${finishedCount})`:`清除已结束 (${finishedCount})`
   }
  }
 }
 if(unfinishedQueueBtn){
  const showUnfinished=cancelPendingCount>0||serverSessions>0
  unfinishedQueueBtn.hidden=!showUnfinished
  if(showUnfinished){
   unfinishedQueueBtn.textContent=t('查看未完成上传|Unfinished uploads|未完了アップロード')
  }
 }
 if(queueBarEl){
  queueBarEl.hidden=(!clearDoneBtn||clearDoneBtn.hidden)&&(!unfinishedQueueBtn||unfinishedQueueBtn.hidden)
 }
 if(closeQueueBtn){
  const hasPending=activeTasks.size>0||total>finishedCount
  const closeLabel=t(hasPending
   ?'收起上传队列（有未完成任务，关闭将仅折叠不取消）|Minimize upload queue (unfinished tasks remain active; closing minimizes without cancelling)|アップロードキューを折りたたむ（未完了タスクがあるため中止せず折りたたみます）'
   :'关闭上传面板|Close upload panel|アップロードパネルを閉じる')
  closeQueueBtn.title=closeLabel
  closeQueueBtn.setAttribute('aria-label',closeLabel)
 }
 tasks.setAttribute('aria-label',summary?`${headline} · ${summary}`:headline)
}

function setTaskRowState(line:HTMLElement,st:TaskRowState){
 const prev=line.dataset.taskState
 line.dataset.taskState=st
 syncQueueSummary()
 if(prev!==st&&line.dataset.hasSession==='1'&&state.user?.id){
  notifyUploadStateChanged(state.user.id,line.dataset.sessionId||'')
 }
}

function syncDuplicateTaskLabels(){
 const rows=Array.from(tasks.querySelectorAll<HTMLElement>('.taskItem'))
 const counts=new Map<string,number>()
 for(const r of rows){
  const name=r.dataset.taskName||''
  counts.set(name,(counts.get(name)||0)+1)
 }
 for(const r of rows){
  const name=r.dataset.taskName||''
  const tid=r.dataset.taskId||''
  const isDup=(counts.get(name)||0)>1
  const display=isDup&&tid?`${name} #${tid}`:name
  const heading=r.querySelector<HTMLElement>('.taskName')
  if(heading){
   if(heading.textContent!==display)heading.textContent=display
   heading.title=display
  }
  const targetTxt=r.dataset.taskTarget||''
  const accessibleItem=isDup&&targetTxt?`${display} · ${targetTxt}`:display
  const prog=r.querySelector<HTMLProgressElement>('progress')
  if(prog)prog.setAttribute('aria-label',`${t('上传进度|Upload progress|アップロード進捗')} · ${accessibleItem}`)
  r.setAttribute('aria-label',targetTxt?`${display} · ${targetTxt}`:display)
  for(const b of r.querySelectorAll<HTMLButtonElement>('button[data-base-label]')){
   const base=b.dataset.baseLabel||''
   if(base)b.setAttribute('aria-label',`${base} · ${accessibleItem}`)
  }
 }
}

function findActiveTask(uploadId:string):TaskControl|undefined{
 if(!uploadId)return undefined
 for(const ctl of activeTasks){
  if(ctl.sessionId()===uploadId)return ctl
 }
 return undefined
}
export function getActiveUploadTaskState(uploadId:string):TaskRowState|''{
 const task=findActiveTask(uploadId)
 return task?task.state():''
}
export function focusActiveUploadTask(uploadId:string):boolean{
 const task=findActiveTask(uploadId)
 if(!task)return false
 tasks.classList.remove('mini')
 syncQueueToggle(false)
 task.focus()
 return true
}

function syncQueueToggle(mini:boolean){
 if(!toggleQueueBtn)return
 toggleQueueBtn.textContent=mini?'+':'−'
 toggleQueueBtn.setAttribute('aria-expanded',String(!mini))
 toggleQueueBtn.title=t(mini?'展开上传队列|Expand upload queue|アップロードキューを展開':'收起上传队列|Minimize upload queue|アップロードキューを折りたたむ')
 toggleQueueBtn.setAttribute('aria-label',toggleQueueBtn.title)
 if(mini&&tasks.contains(document.activeElement)&&!tasks.firstElementChild?.contains(document.activeElement)){
  toggleQueueBtn.focus({preventScroll:true})
 }
}

function isVisibleFocusable(el:HTMLElement):boolean{
 if(!el.isConnected||el.hidden||el.closest('[hidden],[inert]'))return false
 if((el as HTMLButtonElement).disabled)return false
 return el.getClientRects().length>0
}

function focusFallbackAfterQueueRemoved(){
 if(document.querySelector('dialog[open]'))return
 const selectors=[
  '.explorer .filename',
  '.explorer button:not(:disabled)',
  '.scroll button:not(:disabled),.scroll a[href],.scroll input:not(:disabled),.scroll select:not(:disabled)',
  '.top button:not(:disabled),.top a[href]',
  '.bottom button:not(:disabled)'
 ]
 for(const sel of selectors){
  for(const el of document.querySelectorAll<HTMLElement>(sel)){
   if(isVisibleFocusable(el)){el.focus({preventScroll:true});return}
  }
 }
}

function removeTaskItem(line:HTMLElement){
 const hadFocus=line.contains(document.activeElement)
 const nextEl=line.nextElementSibling instanceof HTMLElement&&line.nextElementSibling.classList.contains('taskItem')?line.nextElementSibling:null
 const prevEl=line.previousElementSibling instanceof HTMLElement&&line.previousElementSibling.classList.contains('taskItem')?line.previousElementSibling:null
 const neighbor=nextEl||prevEl
 line.remove()
 pruneTasksBox()
 syncDuplicateTaskLabels()
 syncQueueSummary()
 if(hadFocus&&!document.querySelector('dialog[open]')){
  if(tasks.isConnected){
   if(tasks.classList.contains('mini')){
    toggleQueueBtn?.focus({preventScroll:true})
   }else{
    const target=neighbor?.querySelector<HTMLElement>('button:not(:disabled)')||neighbor||toggleQueueBtn
    target?.focus({preventScroll:true})
   }
  }else{
   focusFallbackAfterQueueRemoved()
  }
 }
}

function pruneTasksBox(){
 if(!tasks.querySelector('.taskItem')){
  tasks.replaceChildren()
  tasks.remove()
  resetQueueRefs()
 }
}

function haltAllTasks(removeUI:boolean){
 queueEpoch++
 needsReceiptReconcile=false
 reconciledSessions.clear()
 for(const ctl of [...activeTasks])ctl.abortLocal(removeUI)
 activeTasks.clear()
 if(removeUI){
  tasks.replaceChildren()
  tasks.remove()
  resetQueueRefs()
 }else{
  syncUploadBeforeUnload(false)
  syncQueueSummary()
 }
}

window.addEventListener('expired',()=>haltAllTasks(true))
window.addEventListener('accountchanged',()=>haltAllTasks(true))
window.addEventListener('pagehide',ev=>{
 if(ev.persisted){
  for(const ctl of [...activeTasks])ctl.onPageHide()
 }else{
  haltAllTasks(false)
 }
})
window.addEventListener('pageshow',ev=>{
 if(!ev.persisted)return
 if(tasks.querySelector('.taskItem')&&activeTasks.size===0&&tasks.querySelector('.taskItem:not([data-task-state="done"]):not([data-task-state="skipped"])')){
  haltAllTasks(true)
 }
 for(const ctl of [...activeTasks])ctl.onPageShow()
 syncQueueSummary()
 if(state.user?.id)void reconcilePendingUploadReceipts(state.user.id,undefined,{force:true})
})
window.addEventListener('offline',()=>{
 for(const ctl of [...activeTasks])ctl.onOffline()
})
window.addEventListener('online',()=>{
 for(const ctl of [...activeTasks])ctl.onOnline()
 if(needsReceiptReconcile&&state.user?.id)void reconcilePendingUploadReceipts(state.user.id,undefined,{force:true})
})
document.addEventListener('visibilitychange',()=>{
 if(document.hidden)return
 for(const ctl of [...activeTasks])ctl.onForeground()
})
window.addEventListener('storage',ev=>{
 if(ev.key!==null&&!ev.key.startsWith('drive.upload.'))return
 for(const ctl of [...activeTasks])ctl.onStorageChange()
 syncQueueSummary()
})

export function dropUploadTask(uploadId:string){
 if(!uploadId)return
 for(const ctl of [...activeTasks]){
  if(ctl.sessionId()===uploadId)ctl.abortLocal(true)
 }
}

type ResumeStamp={lm?:number;uid?:string;name?:string;size?:number;tus?:boolean;cancelPending?:boolean}
const uploadKey=(uploadId:string)=>'drive.upload.'+uploadId

function readStamp(uploadId:string):ResumeStamp|null{
 if(!uploadId)return null
 let raw:string|null=null
 try{raw=localStorage.getItem(uploadKey(uploadId))}catch{return null}
 if(raw===null)return null
 if(/^\d+$/.test(raw))return {lm:Number(raw)}
 try{
  const parsed=JSON.parse(raw) as Data
  if(!parsed||typeof parsed!=='object')return null
  const lm=typeof parsed.lm==='number'&&Number.isFinite(parsed.lm)?parsed.lm:undefined
  const cancelPending=parsed.cancelPending===true
  if(lm===undefined&&!cancelPending)return null
  return {
   lm,
   uid:typeof parsed.uid==='string'?parsed.uid:undefined,
   name:typeof parsed.name==='string'?parsed.name:undefined,
   size:typeof parsed.size==='number'&&Number.isSafeInteger(parsed.size)&&parsed.size>=0?parsed.size:undefined,
   tus:typeof parsed.tus==='boolean'?parsed.tus:undefined,
   cancelPending:cancelPending||undefined
  }
 }catch{}
 return null
}
function hasReadableResumeStamp(uploadId:string,uid=state.user?.id||''):boolean{
 if(!uploadId)return false
 const stamp=readStamp(uploadId)
 if(!stamp||typeof stamp.lm!=='number')return false
 return !stamp.uid||stamp.uid===uid
}
function canResumeFileAfterLeave(uploadId:string,uid:string,file:File):boolean{
 if(!uploadId)return false
 const stamp=readStamp(uploadId)
 if(!stamp||typeof stamp.lm!=='number'||stamp.lm!==file.lastModified)return false
 if(stamp.name!==undefined&&stamp.name!==file.name)return false
 if(stamp.size!==undefined&&stamp.size!==file.size)return false
 return !stamp.uid||stamp.uid===uid
}
function saveStamp(uploadId:string,file:File,tus:boolean):boolean{
 const uid=state.user?.id||''
 try{
  localStorage.setItem(uploadKey(uploadId),JSON.stringify({lm:file.lastModified,uid:state.user?.id,name:file.name,size:file.size,tus}))
 }catch{
  return false
 }
 return canResumeFileAfterLeave(uploadId,uid,file)
}
function markCancelPending(uploadId:string,info?:{uid?:string;name?:string;size?:number;tus?:boolean}){
 if(!uploadId)return
 const uid=info?.uid||state.user?.id||''
 if(!uid)return
 const prev=readStamp(uploadId)
 const next:ResumeStamp={
  ...(prev&&(!prev.uid||prev.uid===uid)?prev:{}),
  uid,
  cancelPending:true
 }
 if(info?.name!==undefined&&!next.name)next.name=info.name
 if(typeof info?.size==='number'&&Number.isSafeInteger(info.size)&&info.size>=0&&next.size===undefined)next.size=info.size
 if(typeof info?.tus==='boolean'&&next.tus===undefined)next.tus=info.tus
 try{localStorage.setItem(uploadKey(uploadId),JSON.stringify(next))}catch{}
 if(!prev?.cancelPending)notifyUploadStateChanged(uid,uploadId)
}
function clearCancelPending(uploadId:string){
 if(!uploadId)return
 const uid=state.user?.id||''
 const prev=readStamp(uploadId)
 if(!prev||!prev.cancelPending||(prev.uid&&uid&&prev.uid!==uid))return
 if(typeof prev.lm==='number'){
  try{
   localStorage.setItem(uploadKey(uploadId),JSON.stringify({lm:prev.lm,uid:prev.uid,name:prev.name,size:prev.size,tus:prev.tus}))
  }catch{}
 }else{
  forgetUpload(uploadId)
 }
 notifyUploadStateChanged(prev.uid||uid,uploadId)
}
export function forgetUpload(uploadId:string){
 if(!uploadId)return
 try{localStorage.removeItem(uploadKey(uploadId))}catch{}
}
export function canResume(record:Data):boolean{
 const stamp=readStamp(String(record.id||''))
 if(!stamp||typeof stamp.lm!=='number')return false
 return !stamp.uid||stamp.uid===state.user?.id
}
export function isCancelPending(record:Data):boolean{
 const uid=state.user?.id||''
 if(!uid)return false
 const stamp=readStamp(String(record.id||''))
 return Boolean(stamp?.cancelPending&&stamp.uid===uid)
}
function b64(s:string):string{
 let bin=''
 for(const b of new TextEncoder().encode(s))bin+=String.fromCharCode(b)
 return btoa(bin)
}
function encodeMeta(meta:Record<string,string>):string{
 return Object.entries(meta).map(([k,v])=>v?k+' '+b64(v):k).join(',')
}
async function sha1Header(chunk:Blob):Promise<Record<string,string>>{
 if(!globalThis.crypto?.subtle)return {}
 const digest=await crypto.subtle.digest('SHA-1',await chunk.arrayBuffer())
 let bin=''
 for(const b of new Uint8Array(digest))bin+=String.fromCharCode(b)
 return {'Upload-Checksum':'sha1 '+btoa(bin)}
}
const transient503Codes=new Set(['busy','offline','pool_unavailable','pool_staging_full','mount','upload_storage','storage','database'])
const completedToastText='该文件已完成上传，已保留在网盘中。|This file had already finished uploading and was kept.|このファイルはすでにアップロード完了しており、保持されています。'
const unconfirmedCancelText='未能取消也未能确认上传已完成，暂保留当前记录，请刷新核实或稍后重试取消。|Could not cancel or confirm completion. Keeping the local record for now; refresh to verify or retry cancelling later.|中止または完了を確認できませんでした。現在の記録を保持しています。更新して確認するか後で中止を再試行してください。'
const cancellingBusyText='该上传正在取消或核实状态，请稍候。|This upload is being cancelled or verified. Please wait.|このアップロードを中止または確認中です。しばらくお待ちください。'
const offlineWaitText='⏸ 网络已断开，已暂停自动重试；网络恢复后将先核对服务端进度再继续，您也可手动暂停或取消。|⏸ Offline. Auto-retry is paused until the network returns (server offset will be checked before continuing); you can pause or cancel anytime.|⏸ オフラインのため自動再試行を一時停止中です。ネットワーク復旧後にサーバー位置を確認して続行します（手動で一時停止・中止も可能）。'
const confirmingUploadText='↻ 正在确认上传结果…|↻ Confirming upload…|↻ アップロード結果を確認しています…'
const retryCancelLabel='重试取消|Retry cancel|中止を再試行'

type SessionProbe={
 offset:number
 length:number|null
 fileId:string
 fileName:string
 parentId?:string
 completed:boolean
 conflictCopy:boolean
 conflictCopyName:string
}

function parseNonNegInt(raw:string|null):number|null{
 if(raw===null||!/^\d+$/.test(raw.trim()))return null
 const n=Number(raw.trim())
 return Number.isSafeInteger(n)&&n>=0?n:null
}
function sessionPath(uploadId:string,tus:boolean):string{
 return (tus?'/api/upload/tus/':'/uploads/')+id(uploadId)
}
function tusHeadersFor(tus:boolean):Record<string,string>{
 return tus?{'Tus-Resumable':'1.0.0'}:{}
}
function parseOffset(r:Response,max:number):number{
 const raw=r.headers.get('Upload-Offset')
 if(raw===null||!/^\d+$/.test(raw.trim())){
  throw Error(t('服务器未返回有效的上传位置，请检查代理配置后重试。|Server did not return a valid upload offset. Check proxy settings and retry.|サーバーから有効なアップロード位置が返されませんでした。プロキシ設定を確認して再試行してください。'))
 }
 const n=Number(raw.trim())
 if(!Number.isSafeInteger(n)||n<0||n>max){
  throw Error(t('服务端返回的上传位置超出范围，请稍后重试。|Server returned an out-of-range upload offset. Retry later.|サーバーから不正なアップロード位置が返されました。しばらくしてから再試行してください。'))
 }
 return n
}
async function inspectUploadResponse(r:Response,fromGet:boolean,expectedSize?:number):Promise<SessionProbe>{
 const length=parseNonNegInt(r.headers.get('Upload-Length'))
 const maxOffset=expectedSize!==undefined?expectedSize:(length??Number.MAX_SAFE_INTEGER)
 const offset=parseOffset(r,maxOffset)
 const hdrFileId=(r.headers.get('Upload-File-Id')||'').trim()
 const hdrFileName=readHeaderEncodedName(r,'Upload-File-Name')
 const hdrCC=readConflictCopyFromResponse(r)
 let bodyFileId=''
 let bodyFileName=''
 let bodyParentId:string|undefined
 let bodyOffset:number|null=null
 let bodyConflictCopy=false
 let bodyConflictName=''
 let bodyMismatch=false
 if(fromGet){
  const data=await r.json().catch(()=>null) as Data|null
  if(data&&typeof data==='object'){
   if(typeof data.fileId==='string')bodyFileId=data.fileId.trim()
   if(typeof data.name==='string')bodyFileName=data.name.trim()
   if(typeof data.parentId==='string')bodyParentId=data.parentId
   if(typeof data.offset==='number'&&Number.isSafeInteger(data.offset)&&data.offset>=0)bodyOffset=data.offset
   if(data.conflictCopy===true){
    bodyConflictCopy=true
    if(bodyFileName)bodyConflictName=bodyFileName
   }
  }
  if(bodyOffset!==null&&bodyOffset!==offset)bodyMismatch=true
  if(hdrFileId&&bodyFileId&&hdrFileId!==bodyFileId)bodyMismatch=true
 }
 const fileId=bodyMismatch?'':(hdrFileId||bodyFileId)
 const targetSize=expectedSize!==undefined?expectedSize:length
 const sizeMatches=targetSize!==null&&offset===targetSize&&(length===null||length===targetSize)
 const completed=!bodyMismatch&&fileId!==''&&length!==null&&sizeMatches
 const conflictCopy=completed&&(hdrCC.conflictCopy||bodyConflictCopy)
 const conflictCopyName=conflictCopy?(bodyConflictName||hdrCC.conflictCopyName||bodyFileName||hdrFileName):''
 const fileName=completed?(conflictCopyName||bodyFileName||hdrFileName):''
 const parentId=completed?bodyParentId:undefined
 return {offset,length,fileId,fileName,parentId,completed,conflictCopy,conflictCopyName}
}
async function probeUploadSession(
 path:string,
 tus:boolean,
 expectedSize?:number,
 signal?:AbortSignal,
 preferGet=false
):Promise<SessionProbe>{
 const headers=tusHeadersFor(tus)
 if(preferGet){
  try{
   const r=await response(path,'GET',undefined,headers,signal)
   return await inspectUploadResponse(r,true,expectedSize)
  }catch(e){
   if(e instanceof ApiError&&e.status===405&&!signal?.aborted){
    const r=await response(path,'HEAD',undefined,headers,signal)
    return await inspectUploadResponse(r,false,expectedSize)
   }
   throw e
  }
 }
 try{
  const r=await response(path,'HEAD',undefined,headers,signal)
  const probed=await inspectUploadResponse(r,false,expectedSize)
  if(probed.completed&&(!probed.fileName||probed.parentId===undefined)&&!signal?.aborted){
   try{
    const gr=await response(path,'GET',undefined,headers,signal)
    const getProbed=await inspectUploadResponse(gr,true,expectedSize)
    if(getProbed.completed)return getProbed
   }catch(getErr){
    if(getErr instanceof DOMException&&getErr.name==='AbortError')throw getErr
   }
  }
  return probed
 }catch(e){
  // HTTP HEAD carries no body, so a 503 loses its JSON code (e.g. authorization_required/profile/readonly).
  // Inspect once with read-only GET on the same session URL unless Retry-After already requires waiting.
  if(
   e instanceof ApiError&&
   e.status===503&&
   !e.code&&
   !(e.retryAfterMs!==undefined&&e.retryAfterMs>0)&&
   !signal?.aborted
  ){
   try{
    const r=await response(path,'GET',undefined,headers,signal)
    return await inspectUploadResponse(r,true,expectedSize)
   }catch(getErr){
    if(getErr instanceof DOMException&&getErr.name==='AbortError')throw getErr
    if(getErr instanceof ApiError){
     if(getErr.status===503&&getErr.code)throw getErr
     if(getErr.status===401||getErr.status===403||getErr.status===404||getErr.status===410||getErr.status===412)throw getErr
     if(getErr.retryAfterMs!==undefined&&(e.retryAfterMs===undefined||getErr.retryAfterMs>e.retryAfterMs)){
      e.retryAfterMs=getErr.retryAfterMs
     }
    }
    throw e
   }
  }
  throw e
 }
}
function isNonTransient503(e:unknown):boolean{
 return e instanceof ApiError&&e.status===503&&(e.code==='authorization_required'||e.code==='profile'||e.code==='readonly')
}
function isAutoRetryableError(e:unknown):boolean{
 if(e instanceof TypeError)return true
 if(!(e instanceof ApiError))return false
 if(e.status===460)return true
 if(e.status===503)return !!e.code&&transient503Codes.has(e.code)
 return false
}
function isTransientRetryHint(e:unknown):boolean{
 if(e instanceof TypeError)return true
 if(!(e instanceof ApiError))return false
 if(e.status===502||e.status===504)return true
 return e.status===503&&!!e.code&&transient503Codes.has(e.code)
}
function isUncertainOutcome(e:unknown):boolean{
 if(e instanceof TypeError||e instanceof SyntaxError)return true
 if(!(e instanceof ApiError))return false
 if(e.status>=200&&e.status<300)return true
 if(isNonTransient503(e))return false
 return e.status===502||e.status===503||e.status===504
}
function isDirectUploadUncertain(e:unknown):boolean{
 if(e instanceof TypeError||e instanceof SyntaxError)return true
 if(!(e instanceof ApiError))return false
 if(e.status===0)return true
 if(e.status>=200&&e.status<300)return true
 if(e.status===502||e.status===504)return true
 if(e.status===503)return !e.code||e.code==='database'||e.code==='commit_uncertain'
 return false
}
function directUncertainText(cause:unknown,waitSecOverride?:number):string{
 const l=lang()
 if(cause==='pagehide'){
  if(l==='en')return 'Outcome unknown: leaving the page interrupted this upload request, so the file may already be saved. Check the target folder first; manually uploading again may create a duplicate/conflict copy or use extra space.'
  if(l==='ja')return '結果不明：ページ離脱により送信が中断され、ファイルはすでに保存されている可能性があります。先に保存先フォルダを確認してください。手動で再アップロードすると重複・競合コピーの作成や追加の容量消費につながる場合があります。'
  return '结果未知：离开页面中断了此次上传请求，文件可能已保存。建议先查看目标目录确认；若手动重新上传，可能产生重复副本、冲突副本或额外占用空间。'
 }
 if(cause==='pause'){
  if(l==='en')return 'Outcome unknown: stopping this small-file upload interrupted the in-flight request, so the file may already be saved. Check the target folder first; manually uploading again may create a duplicate/conflict copy or use extra space.'
  if(l==='ja')return '結果不明：送信中の小容量ファイルアップロードを中断したため、ファイルはすでに保存されている可能性があります。先に保存先フォルダを確認してください。手動で再アップロードすると重複・競合コピーの作成や追加の容量消費につながる場合があります。'
  return '结果未知：中止进行中的小文件直传请求后，文件可能已保存到服务器。建议先查看目标目录确认；若手动重新上传，可能产生重复副本、冲突副本或额外占用空间。'
 }
 if(cause==='cancel'){
  if(l==='en')return 'Outcome unknown: cancelling this in-flight small-file upload interrupted the request, so the file may already be saved on the server. Check the target folder first; manually uploading again may create a duplicate/conflict copy or use extra space.'
  if(l==='ja')return '結果不明：送信中の小容量ファイルアップロードを中止したため、ファイルはすでにサーバーへ保存されている可能性があります。先に保存先フォルダを確認してください。手動で再アップロードすると重複・競合コピーの作成や追加の容量消費につながる場合があります。'
  return '结果未知：取消进行中的小文件直传请求后，文件可能已保存到服务器。建议先查看目标目录确认；若手动重新上传，可能产生重复副本、冲突副本或额外占用空间。'
 }
 const waitSec=waitSecOverride!==undefined?waitSecOverride:(cause instanceof ApiError&&cause.retryAfterMs!==undefined&&cause.retryAfterMs>0?Math.ceil(cause.retryAfterMs/1000):0)
 if(waitSec>0){
  if(l==='en')return `Outcome unknown: no valid response was received, so the file may already be saved. Check the target folder first; if not saved, wait ${waitSec}s before manually uploading again (re-uploading may create a duplicate/conflict copy or use extra space).`
  if(l==='ja')return `結果不明：サーバーから有効な応答を受信できず、ファイルはすでに保存されている可能性があります。先に保存先フォルダを確認し、未保存の場合は${waitSec}秒後に手動で再アップロードしてください（重複・競合コピーや追加の容量消費が発生する場合があります）。`
  return `结果未知：未收到服务器有效响应，文件可能已保存。建议先查看目标目录确认；如确未保存请在 ${waitSec} 秒后手动重新上传（重传可能产生重复副本、冲突副本或额外占用空间）。`
 }
 if(l==='en')return 'Outcome unknown: no valid response was received, so the file may already be saved. Check the target folder first; manually uploading again may create a duplicate/conflict copy or use extra space.'
 if(l==='ja')return '結果不明：サーバーから有効な応答を受信できず、ファイルはすでに保存されている可能性があります。先に保存先フォルダを確認してください。手動で再アップロードすると重複・競合コピーの作成や追加の容量消費につながる場合があります。'
 return '结果未知：未收到服务器有效响应，文件可能已保存。建议先查看目标目录确认；若手动重新上传，可能产生重复副本、冲突副本或额外占用空间。'
}
function directUncertainRestoredText(fromWait=false):string{
 const l=lang()
 if(fromWait){
  if(l==='en')return 'Wait elapsed, but the previous upload outcome is still unknown (the file may already be saved). Check the target folder first; only click "Upload again" if it was not saved, to avoid duplicates or extra space usage.'
  if(l==='ja')return '待機時間が経過しましたが、先ほどのアップロード結果は依然不明です（すでに保存済みの可能性があります）。先に保存先フォルダを確認し、未保存の場合のみ手動で「再アップロード」を押してください（重複や追加容量消費を防ぐため）。'
  return '等待时间已到，但此前上传结果仍未知（文件可能已保存）。建议先查看目标目录确认；如确未保存再手动点击“重新上传”，以免产生重复副本、冲突副本或额外占用空间。'
 }
 if(l==='en')return 'Network restored, but the previous upload outcome is still unknown (the file may already be saved). Check the target folder first; only click "Upload again" if it was not saved, to avoid duplicates or extra space usage.'
 if(l==='ja')return 'ネットワークが復旧しましたが、先ほどのアップロード結果は依然不明です（すでに保存済みの可能性があります）。先に保存先フォルダを確認し、未保存の場合のみ手動で「再アップロード」を押してください（重複や追加容量消費を防ぐため）。'
 return '网络已恢复，但此前上传结果仍未知（文件可能已保存）。建议先查看目标目录确认；如确未保存再手动点击“重新上传”，以免产生重复副本、冲突副本或额外占用空间。'
}
function cancelFailureText(e:unknown,fromConflict=false,waitSecOverride?:number):string{
 if(e instanceof ApiError&&e.status===401){
  return t('登录状态已失效，请重新登录后再试。|Session expired. Sign in again and retry.|ログイン期限が切れました。再ログインしてください。')
 }
 if(e instanceof ApiError&&e.status===403){
  return t('当前无权操作该上传会话，暂未确认状态，请刷新后核实。|No permission to modify this upload session; status could not be confirmed. Refresh to verify.|このアップロードを操作する権限がないため状態を確認できませんでした。更新して確認してください。')
 }
 if(e instanceof ApiError&&e.status===503&&(e.code==='authorization_required'||e.code==='profile')){
  return t('服务器存储暂时不可用，未能确认上传状态，请稍后重试或联系管理员确认。|Server storage is temporarily unavailable so upload status could not be confirmed. Retry later or contact an administrator.|サーバーのストレージが一時的に利用できないため状態を確認できませんでした。後で再試行するか管理者に確認してください。')
 }
 if(fromConflict||(e instanceof ApiError&&e.status===409)){
  return t(unconfirmedCancelText)
 }
 const waitSec=waitSecOverride!==undefined?waitSecOverride:(e instanceof ApiError&&e.retryAfterMs!==undefined&&e.retryAfterMs>0?Math.ceil(e.retryAfterMs/1000):0)
 if(e instanceof TypeError||(isOffline()&&waitSec<=0)){
  return t('当前网络已断开或连接中断，已停止本地上传，但服务端尚未确认取消（可能仍占预留）；网络恢复后请点击「重试取消」或刷新未完成上传列表核实。|Network disconnected or interrupted. Local upload stopped, but the server has not confirmed cancellation yet (reservation may still be held). Click "Retry cancel" after reconnecting or refresh unfinished uploads to verify.|ネットワークが切断または中断されました。ローカル送信は停止しましたが、サーバー側の中止はまだ確認できていません（予約容量が残る場合があります）。復旧後に「中止を再試行」を押すか未完了アップロード一覧を更新して確認してください。')
 }
 if(waitSec>0){
  const l=lang()
  if(l==='en')return `Server is busy and could not confirm cancellation yet. Wait ${waitSec}s, then click "Retry cancel" or refresh to verify.`
  if(l==='ja')return `サーバーが混み合っており中止を確認できませんでした。${waitSec}秒後に「中止を再試行」を押すか更新して確認してください。`
  return `服务器暂时繁忙，未能确认服务端取消，请在 ${waitSec} 秒后点击「重试取消」或刷新核实。`
 }
 return t('未能取消服务端上传，暂未确认最终状态，请稍后点击「重试取消」或刷新核实。|Could not cancel the server upload; final status could not be confirmed. Click "Retry cancel" later or refresh to verify.|サーバー上のアップロードを中止できず最終状態を確認できませんでした。後で「中止を再試行」を押すか更新して確認してください。')
}
async function deleteOrVerifyUpload(path:string,tus:boolean,expectedSize?:number):Promise<CancelUploadResult>{
 const headers=tusHeadersFor(tus)
 try{
  await response(path,'DELETE',undefined,headers)
  return {outcome:'cancelled',message:''}
 }catch(delErr){
  if(delErr instanceof ApiError&&(delErr.status===404||delErr.status===410)){
   return {outcome:'cancelled',alreadyGone:true,message:''}
  }
  if(delErr instanceof ApiError&&delErr.status===409){
   try{
    const probed=await probeUploadSession(path,tus,expectedSize,undefined,true)
    if(probed.completed){
     const actualName=(probed.conflictCopy?probed.conflictCopyName:'')||probed.fileName
     return {
      outcome:'completed',
      offset:probed.offset,
      fileId:probed.fileId,
      fileName:probed.fileName,
      parentId:probed.parentId,
      conflictCopy:probed.conflictCopy,
      conflictCopyName:probed.conflictCopyName,
      message:probed.conflictCopy?conflictCopyMessage(actualName):(actualName?recoveredCompletedMessage(actualName):t(completedToastText))
     }
    }
    return {outcome:'unconfirmed',offset:probed.offset,error:delErr,fromConflict:true,message:cancelFailureText(delErr,true)}
   }catch(probeErr){
    return {outcome:'unconfirmed',error:probeErr,fromConflict:true,message:cancelFailureText(probeErr,true)}
   }
  }
  return {outcome:'unconfirmed',error:delErr,fromConflict:false,message:cancelFailureText(delErr,false)}
 }
}
export function cancelUploadSession(opts:{id:string;tus:boolean;size?:number;name?:string;silent?:boolean}):Promise<CancelUploadResult>{
 const uid=opts.id
 if(!uid)return Promise.resolve({outcome:'cancelled',message:''})
 const task=findActiveTask(uid)
 if(task)return task.cancel(!!opts.silent)
 const existing=pendingCancels.get(uid)
 if(existing)return existing
 const starterUid=state.user?.id||''
 const expectedSize=typeof opts.size==='number'&&Number.isSafeInteger(opts.size)&&opts.size>=0?opts.size:undefined
 // Persist pending cancel intent after explicit confirmation and before sending DELETE so a reload/close
 // while the request is in flight still preserves the user's cancel intent across reopening.
 if(starterUid)markCancelPending(uid,{uid:starterUid,name:opts.name,size:expectedSize,tus:opts.tus})
 const work=(async():Promise<CancelUploadResult>=>{
  const res=await deleteOrVerifyUpload(sessionPath(uid,opts.tus),opts.tus,expectedSize)
  if(starterUid&&state.user?.id!==starterUid){
   if(res.outcome==='unconfirmed'){
    markCancelPending(uid,{uid:starterUid,name:opts.name,size:expectedSize,tus:opts.tus})
   }else{
    const st=readStamp(uid)
    if(st&&(!st.uid||st.uid===starterUid))forgetUpload(uid)
   }
   return res
  }
  if(res.outcome==='cancelled'){
   forgetUpload(uid)
   dropUploadTask(uid)
   notifyUploadSpaceChanged(starterUid)
  }else if(res.outcome==='completed'){
   const stampName=readStamp(uid)?.name||opts.name||''
   forgetUpload(uid)
   dropUploadTask(uid)
   showRecoveredReceipt(stampName,{
    offset:res.offset??0,
    length:null,
    fileId:res.fileId||'',
    fileName:res.fileName||'',
    parentId:res.parentId,
    completed:true,
    conflictCopy:Boolean(res.conflictCopy),
    conflictCopyName:res.conflictCopyName||''
   },false,starterUid)
   if(!opts.silent)toast(res.message)
   notifyUploadFilesAndSpaceChanged(starterUid,res.parentId)
  }else{
   markCancelPending(uid,{uid:starterUid,name:opts.name,size:expectedSize,tus:opts.tus})
   if(!opts.silent)toast(res.message,true)
  }
  return res
 })()
 pendingCancels.set(uid,work)
 work.finally(()=>{if(pendingCancels.get(uid)===work)pendingCancels.delete(uid)})
 return work
}
function showRecoveredReceipt(label:string,probed:SessionProbe,showToast=true,expectedUid=''){
 if(!state.user||(expectedUid&&state.user.id!==expectedUid))return
 const ownerUid=expectedUid||state.user.id
 const epoch=queueEpoch
 ensureTasksHost()
 const taskNo=++taskSeq
 const resolvedConflictName=probed.conflictCopy
  ?(probed.conflictCopyName||(probed.fileName&&probed.fileName!==label?probed.fileName:''))
  :''
 const hasConfirmedName=probed.conflictCopy?Boolean(resolvedConflictName):Boolean(probed.fileName)
 const wasAutoRenamed=!probed.conflictCopy&&Boolean(probed.fileName&&label&&probed.fileName!==label)
 const actualName=resolvedConflictName||probed.fileName||label
 const baseName=actualName||t('已完成上传|Completed upload|完了したアップロード')
 const line=div()
 line.classList.add('taskItem')
 line.tabIndex=-1
 line.dataset.taskId=String(taskNo)
 line.dataset.taskName=baseName
 const heading=h('strong','taskName',baseName)
 heading.title=baseName
 const destEl=h('small','muted taskTarget')
 const applyDest=(destLabel:string)=>{
  const destText=formatDestinationText(destLabel)
  destEl.textContent=destText
  destEl.title=destText
  destEl.hidden=false
  line.dataset.taskTarget=destText
 }
 let liveParentId:string|undefined=probed.parentId
 if(typeof liveParentId==='string'){
  applyDest(resolveTaskDestination(liveParentId,''))
 }else{
  destEl.hidden=true
 }
 const ops=row()
 ops.classList.add('taskOps')
 const msg=probed.conflictCopy
  ?conflictCopyMessage(resolvedConflictName)
  :(wasAutoRenamed
   ?recoveredRenamedMessage(probed.fileName)
   :recoveredCompletedMessage(hasConfirmedName?actualName:''))
 const status=hint('')
 status.textContent=(probed.conflictCopy?'! ':'✓ ')+msg
 status.setAttribute('role','status')
 status.setAttribute('aria-live','polite')
 const closeBtn=btn('×',()=>removeTaskItem(line),'icon',closeText)
 let viewBtn:HTMLButtonElement|null=null
 const ensureViewBtn=()=>{
  if(viewBtn||!probed.fileId||liveParentId===undefined)return
  const viewLabel=probed.conflictCopy
   ?'查看冲突副本|View conflict copy|競合コピーを表示'
   :'查看文件|View file|ファイルを表示'
  viewBtn=btn(viewLabel,()=>{if(liveParentId!==undefined)openCompletedFile(probed.fileId,liveParentId,ownerUid)},'outline')
  const baseView=t(viewLabel)
  viewBtn.dataset.baseLabel=baseView
  viewBtn.setAttribute('aria-label',`${baseView} · ${heading.textContent||baseName}`)
  ops.insertBefore(viewBtn,closeBtn)
 }
 ops.append(closeBtn)
 ensureViewBtn()
 line.append(heading,destEl,status,ops)
 if(probed.conflictCopy)line.dataset.taskConflictCopy='1'
 else if(wasAutoRenamed)line.dataset.taskRenamed='1'
 if(!hasConfirmedName)line.dataset.taskNameUnconfirmed='1'
 line.dataset.taskState='done'
 tasks.append(line)
 syncDuplicateTaskLabels()
 syncQueueSummary()
 if(showToast)toast(msg)
 if(probed.fileId&&(!hasConfirmedName||liveParentId===undefined||liveParentId!=='')){
  void resolveVisibleEntryMeta(probed.fileId).then(entry=>{
   if(!entry||!line.isConnected||epoch!==queueEpoch||state.user?.id!==ownerUid)return
   applyDest(formatEntryLocation(entry))
   if(typeof entry.parentId==='string')liveParentId=entry.parentId
   if(typeof entry.name==='string'&&entry.name&&!hasConfirmedName){
    delete line.dataset.taskNameUnconfirmed
    line.dataset.taskName=entry.name
    heading.textContent=entry.name
    heading.title=entry.name
    if(probed.conflictCopy){
     status.textContent='! '+conflictCopyMessage(entry.name)
    }else if(label&&entry.name!==label){
     line.dataset.taskRenamed='1'
     status.textContent='✓ '+recoveredRenamedMessage(entry.name)
    }else{
     status.textContent='✓ '+recoveredCompletedMessage(entry.name)
    }
   }
   ensureViewBtn()
   syncDuplicateTaskLabels()
   syncQueueSummary()
  })
 }
}
export async function reconcileUploadsWithServer(
 uid:string,
 activeServerIds:Set<string>,
 signal?:AbortSignal,
 opts?:{silentToast?:boolean}
):Promise<ReconcileUploadsSummary>{
 const summary:ReconcileUploadsSummary={completed:0,gone:0,unconfirmed:0,unconfirmedNames:[]}
 if(!uid||state.user?.id!==uid)return summary
 if(isOffline()){
  needsReceiptReconcile=true
  for(const ctl of [...activeTasks]){
   const sid=ctl.sessionId()
   if(!sid||activeServerIds.has(sid)||pendingCancels.has(sid))continue
   const st=ctl.state()
   if(st==='uploading'||st==='cancelling'||st==='done'||st==='skipped')continue
   summary.unconfirmed++
   summary.unconfirmedNames.push(ctl.label()||sid)
  }
  try{
   const prefix='drive.upload.'
   for(let i=0;i<localStorage.length;i++){
    const k=localStorage.key(i)
    if(!k||!k.startsWith(prefix))continue
    const uploadId=k.slice(prefix.length)
    if(!uploadId||activeServerIds.has(uploadId)||findActiveTask(uploadId)||pendingCancels.has(uploadId))continue
    const stamp=readStamp(uploadId)
    if(!stamp||(stamp.uid&&stamp.uid!==uid))continue
    summary.unconfirmed++
    summary.unconfirmedNames.push(stamp.name||uploadId)
   }
  }catch{}
  return summary
 }
 const epoch=queueEpoch
 for(const ctl of [...activeTasks]){
  if(signal?.aborted||state.user?.id!==uid||epoch!==queueEpoch)return summary
  const sid=ctl.sessionId()
  if(!sid||activeServerIds.has(sid)||pendingCancels.has(sid))continue
  try{
   const res=await ctl.verifyWithServer(signal)
   if(res==='completed')summary.completed++
   else if(res==='gone')summary.gone++
   else if(res==='unconfirmed'){
    summary.unconfirmed++
    summary.unconfirmedNames.push(ctl.label()||sid)
   }
  }catch(e){
   if(e instanceof DOMException&&e.name==='AbortError')return summary
   summary.unconfirmed++
   summary.unconfirmedNames.push(ctl.label()||sid)
  }
 }
 const candidates:Array<{uploadId:string;stamp:ResumeStamp}>=[]
 try{
  const prefix='drive.upload.'
  for(let i=0;i<localStorage.length;i++){
   const k=localStorage.key(i)
   if(!k||!k.startsWith(prefix))continue
   const uploadId=k.slice(prefix.length)
   if(!uploadId||activeServerIds.has(uploadId)||findActiveTask(uploadId)||pendingCancels.has(uploadId))continue
   const stamp=readStamp(uploadId)
   if(!stamp||(stamp.uid&&stamp.uid!==uid))continue
   candidates.push({uploadId,stamp})
   if(candidates.length>=20)break
  }
 }catch{
  return summary
 }
 for(const {uploadId,stamp} of candidates){
  if(signal?.aborted||state.user?.id!==uid||epoch!==queueEpoch)break
  if(activeServerIds.has(uploadId)||findActiveTask(uploadId)||pendingCancels.has(uploadId))continue
  const existing=reconcilingUploads.get(uploadId)
  if(existing){
   const ok=await existing.catch(()=>false)
   if(!ok&&readStamp(uploadId)&&!activeServerIds.has(uploadId)){
    summary.unconfirmed++
    summary.unconfirmedNames.push(stamp.name||uploadId)
   }
   continue
  }
  const tus=stamp.tus!==false
  const expectedSize=typeof stamp.size==='number'&&Number.isSafeInteger(stamp.size)&&stamp.size>=0?stamp.size:undefined
  const work=(async():Promise<boolean>=>{
   try{
    const probed=await probeUploadSession(sessionPath(uploadId,tus),tus,expectedSize,signal,true)
    if(state.user?.id!==uid||epoch!==queueEpoch||findActiveTask(uploadId)||pendingCancels.has(uploadId))return false
    if(probed.completed){
     forgetUpload(uploadId)
     showRecoveredReceipt(stamp.name||'',probed,!opts?.silentToast,uid)
     notifyUploadFilesAndSpaceChanged(uid,probed.parentId)
     summary.completed++
     return true
    }
    return false
   }catch(e){
    if(e instanceof DOMException&&e.name==='AbortError')throw e
    if(state.user?.id===uid&&epoch===queueEpoch&&e instanceof ApiError&&(e.status===410||(e.status===404&&stamp.uid===uid))){
     forgetUpload(uploadId)
     notifyUploadSpaceChanged(uid)
     summary.gone++
    }else if(!(e instanceof ApiError&&(e.status===401||e.status===403))){
     summary.unconfirmed++
     summary.unconfirmedNames.push(stamp.name||uploadId)
    }
    return false
   }
  })()
  reconcilingUploads.set(uploadId,work)
  try{
   await work
  }catch(e){
   if(e instanceof DOMException&&e.name==='AbortError')break
  }finally{
   if(reconcilingUploads.get(uploadId)===work)reconcilingUploads.delete(uploadId)
  }
 }
 if(!signal?.aborted&&state.user?.id===uid&&epoch===queueEpoch){
  if(summary.unconfirmed===0){
   needsReceiptReconcile=false
   reconciledSessions.set(uid,epoch)
  }else{
   needsReceiptReconcile=true
  }
 }
 return summary
}
export async function verifyUploadRecord(
 opts:{id:string;tus:boolean;size?:number;name?:string},
 signal?:AbortSignal
):Promise<VerifyUploadResult>{
 const uploadId=opts.id
 const starterUid=state.user?.id||''
 if(!uploadId||!starterUid){
  return {outcome:'unconfirmed',message:t('当前会话不可用，请刷新后重试。|Current session unavailable; refresh and try again.|現在のセッションが利用できません。更新して再試行してください。')}
 }
 if(pendingCancels.has(uploadId)){
  return {outcome:'unconfirmed',message:t(cancellingBusyText)}
 }
 const expectedSize=typeof opts.size==='number'&&Number.isSafeInteger(opts.size)&&opts.size>=0?opts.size:undefined
 const existing=findActiveTask(uploadId)
 if(existing){
  const curState=existing.state()
  if(curState==='uploading'||curState==='cancelling'){
   return {outcome:'active',message:t('该上传正在当前队列中执行，请在上传队列面板查看实时状态。|This upload is currently active in your queue; check the upload panel for live status.|このアップロードは現在のキューで進行中です。アップロードパネルで最新状態を確認してください。')}
  }
  try{
   const res=await existing.verifyWithServer(signal)
   if(res==='completed'){
    return {outcome:'completed',message:t('已核实：该文件已在服务端完成保存，可在上传队列点击「查看文件」。|Verified: this file is already saved on the server. Click "View file" in the upload queue.|確認済み：このファイルはサーバーに保存完了しています。アップロードキューの「ファイルを表示」から確認できます。')}
   }
   if(res==='gone'){
    return {outcome:'gone',message:t('已核实：该上传会话已不在服务端（已取消或已过期），列表、队列与空间用量已同步更新。|Verified: this upload session is no longer on the server (cancelled or expired). List, queue, and space usage have been updated.|確認済み：このアップロードセッションはサーバー上に存在しません（中止済みまたは期限切れ）。一覧・キュー・容量を更新しました。')}
   }
   if(res==='active'||res==='skipped'){
    const isPendingCancel=isCancelPending({id:uploadId})
    return {
     outcome:'active',
     message:t(isPendingCancel
      ?'已核实：该上传会话仍在服务端保留，先前取消尚未生效；请点击「重试取消」或「放弃取消并继续」。|Verified: this upload session is still open on the server (previous cancellation has not taken effect). Click "Retry cancel" or "Abandon cancel & resume".|確認済み：このセッションはサーバー上に残っており、先ほどの中止はまだ反映されていません。「中止を再試行」または「中止を取りやめて再開」を選択してください。'
      :'已核实：该上传会话仍在服务端保留，可在上传队列中继续或取消。|Verified: this upload session is still open on the server; you can resume or cancel it in the upload queue.|確認済み：このセッションはサーバー上に残っています。アップロードキューから再開または中止できます。')
    }
   }
   return {outcome:'unconfirmed',message:t('网络或服务暂时不可用，未能核实服务端最新状态（未自动重传或取消）；请稍后重试核实。|Network or server unavailable; could not verify the latest server status (nothing was auto-retried or cancelled). Try again later.|ネットワークまたはサーバー障害のため最新状態を確認できませんでした（自動再送信・中止は行いません）。後で再度確認してください。')}
  }catch(e){
   if(e instanceof DOMException&&e.name==='AbortError')throw e
   return {outcome:'unconfirmed',message:message(e)}
  }
 }
 try{
  const probed=await probeUploadSession(sessionPath(uploadId,opts.tus),opts.tus,expectedSize,signal,true)
  if(state.user?.id!==starterUid){
   return {outcome:'unconfirmed',message:t('登录状态已变化，未应用核实结果。|Signed-in account changed; verification result discarded.|ログイン状態が変更されたため確認結果を破棄しました。')}
  }
  if(probed.completed){
   const stampName=readStamp(uploadId)?.name||opts.name||''
   forgetUpload(uploadId)
   dropUploadTask(uploadId)
   showRecoveredReceipt(stampName,probed,false,starterUid)
   notifyUploadFilesAndSpaceChanged(starterUid,probed.parentId)
   const resolvedConflictName=probed.conflictCopy
    ?(probed.conflictCopyName||(probed.fileName&&probed.fileName!==stampName?probed.fileName:''))
    :''
   const wasAutoRenamed=!probed.conflictCopy&&Boolean(probed.fileName&&stampName&&probed.fileName!==stampName)
   const actualName=resolvedConflictName||probed.fileName||stampName
   const msg=probed.conflictCopy
    ?conflictCopyMessage(resolvedConflictName)
    :(wasAutoRenamed?recoveredRenamedMessage(probed.fileName):recoveredCompletedMessage(actualName))
   return {outcome:'completed',offset:probed.offset,message:msg}
  }
  const l=lang()
  const progressStr=expectedSize!==undefined?`${size(probed.offset)} / ${size(expectedSize)}`:size(probed.offset)
  const pending=isCancelPending({id:uploadId})
  const msg=pending
   ?(l==='en'
    ?`Verified: server still holds this session (${progressStr}); previous cancellation has not taken effect. Click "Retry cancel" or "Abandon cancel & resume".`
    :l==='ja'
     ?`確認済み：サーバー上にセッションが残っています（${progressStr}）。先ほどの中止は未反映のため「中止を再試行」または「中止を取りやめて再開」を押してください。`
     :`已核实：该会话仍在服务端保留（已收 ${progressStr}），先前取消尚未生效；请点击「重试取消」或「放弃取消并继续」。`)
   :(l==='en'
    ?`Verified: server holds ${progressStr} and this session is still active. Choose the original file to resume, or cancel to free reserved space.`
    :l==='ja'
     ?`確認済み：サーバーに ${progressStr} が保存されておりセッションは有効です。元のファイルを選択して再開するか、中止して予約容量を解放できます。`
     :`已核实：服务端已确认收到 ${progressStr}，会话仍有效；可选择原文件继续，或取消以释放预占空间。`)
  return {outcome:'active',offset:probed.offset,message:msg}
 }catch(e){
  if(e instanceof DOMException&&e.name==='AbortError')throw e
  if(state.user?.id===starterUid&&e instanceof ApiError&&(e.status===404||e.status===410)){
   forgetUpload(uploadId)
   dropUploadTask(uploadId)
   notifyUploadSpaceChanged(starterUid)
   return {
    outcome:'gone',
    message:t('已核实：该上传会话已不在服务端（已取消或已过期），列表与空间用量已同步更新。|Verified: this upload session is no longer on the server (cancelled or expired). List and space usage have been updated.|確認済み：このアップロードセッションはサーバー上に存在しません（中止済みまたは期限切れ）。一覧と容量を更新しました。')
   }
  }
  const waitSec=e instanceof ApiError&&e.retryAfterMs!==undefined&&e.retryAfterMs>0?Math.ceil(e.retryAfterMs/1000):0
  const l=lang()
  const errMsg=e instanceof TypeError||isOffline()
   ?t('网络连接中断，未能向服务端核实该上传的最新状态（未自动重传或取消）；恢复网络后请重试核实。|Connection interrupted; could not verify the latest server status (no auto-retry or cancel was triggered). Try again once back online.|ネットワークが切断され最新状態を確認できませんでした（自動再送信・中止は行いません）。復旧後に再度確認してください。')
   :waitSec>0
    ?(l==='en'?`Server is busy; could not verify status right now (no auto-retry or cancel). Try verifying again after ${waitSec}s.`
     :l==='ja'?`サーバーが混み合っており現在状態を確認できません（自動再送信・中止は行いません）。${waitSec}秒後に再度確認してください。`
     :`服务器暂时繁忙，暂未能核实状态（未自动重传或取消），请在 ${waitSec} 秒后重试核实。`)
    :message(e)
  return {outcome:'unconfirmed',message:errMsg}
 }
}
export async function reconcilePendingUploadReceipts(
 uid:string,
 signal?:AbortSignal,
 opts?:{skipIds?:Set<string>;force?:boolean}
):Promise<boolean>{
 if(!uid||state.user?.id!==uid)return false
 if(isOffline()){needsReceiptReconcile=true;return false}
 const epoch=queueEpoch
 if(!opts?.force&&reconciledSessions.get(uid)===epoch)return true
 const candidates:Array<{uploadId:string;stamp:ResumeStamp}>=[]
 try{
  const prefix='drive.upload.'
  for(let i=0;i<localStorage.length;i++){
   const k=localStorage.key(i)
   if(!k||!k.startsWith(prefix))continue
   const uploadId=k.slice(prefix.length)
   if(!uploadId||opts?.skipIds?.has(uploadId)||findActiveTask(uploadId)||pendingCancels.has(uploadId))continue
   const stamp=readStamp(uploadId)
   if(!stamp||(stamp.uid&&stamp.uid!==uid))continue
   candidates.push({uploadId,stamp})
   if(candidates.length>=20)break
  }
 }catch{
  return false
 }
 let aborted=false
 let hadTransientError=false
 for(const {uploadId,stamp} of candidates){
  if(signal?.aborted||state.user?.id!==uid||epoch!==queueEpoch){aborted=true;break}
  if(opts?.skipIds?.has(uploadId)||findActiveTask(uploadId)||pendingCancels.has(uploadId))continue
  const existing=reconcilingUploads.get(uploadId)
  if(existing){
   const ok=await existing.catch(()=>false)
   if(!ok&&readStamp(uploadId)&&!opts?.skipIds?.has(uploadId))hadTransientError=true
   continue
  }
  const tus=stamp.tus!==false
  const expectedSize=typeof stamp.size==='number'&&Number.isSafeInteger(stamp.size)&&stamp.size>=0?stamp.size:undefined
  const work=(async():Promise<boolean>=>{
   try{
    const probed=await probeUploadSession(sessionPath(uploadId,tus),tus,expectedSize,signal,true)
    if(state.user?.id!==uid||epoch!==queueEpoch||findActiveTask(uploadId)||pendingCancels.has(uploadId))return false
    if(probed.completed){
     forgetUpload(uploadId)
     showRecoveredReceipt(stamp.name||'',probed,true,uid)
     notifyUploadFilesAndSpaceChanged(uid,probed.parentId)
     return true
    }
    return false
   }catch(e){
    if(e instanceof DOMException&&e.name==='AbortError')throw e
    if(state.user?.id===uid&&epoch===queueEpoch&&e instanceof ApiError&&(e.status===410||(e.status===404&&stamp.uid===uid))){
     forgetUpload(uploadId)
     notifyUploadSpaceChanged(uid)
    }else if(!(e instanceof ApiError&&(e.status===401||e.status===403))){
     hadTransientError=true
    }
    return false
   }
  })()
  reconcilingUploads.set(uploadId,work)
  try{
   await work
  }catch(e){
   if(e instanceof DOMException&&e.name==='AbortError'){aborted=true;break}
  }finally{
   if(reconcilingUploads.get(uploadId)===work)reconcilingUploads.delete(uploadId)
  }
 }
 if(!aborted&&!hadTransientError&&state.user?.id===uid&&epoch===queueEpoch){
  needsReceiptReconcile=false
  reconciledSessions.set(uid,epoch)
  return true
 }
 if(!aborted&&hadTransientError&&state.user?.id===uid&&epoch===queueEpoch){
  needsReceiptReconcile=true
 }
 return false
}
function retryWaitMs(e:unknown,attempt:number,notBefore:number):number{
 const base=1000*2**attempt
 const ra=e instanceof ApiError&&e.retryAfterMs!==undefined
  ?(e.retryAfterUntil!==undefined?Math.max(0,e.retryAfterUntil-Date.now()):e.retryAfterMs)
  :0
 const rem=Math.max(0,notBefore-Date.now())
 return Math.max(base,ra,rem)
}
function offlineResumeWaitText(sec:number):string{
 const l=lang()
 if(l==='en')return `↻ Network restored. Waiting ${sec}s as requested by the server before checking offset and retrying…`
 if(l==='ja')return `↻ ネットワークが復旧しました。サーバー指定の待機時間のため、${sec}秒後に位置を確認して再試行します…`
 return `↻ 网络已恢复，按服务端限流要求将在 ${sec} 秒后核对进度并重试…`
}
function pausedWaitSuffix(sec:number):string{
 const l=lang()
 if(l==='en')return `Wait ${sec}s before resuming`
 if(l==='ja')return `${sec}秒待ってから再開してください`
 return `请等待 ${sec} 秒后再继续`
}
function conflictCancelWaitText(sec:number,noOverwrite:boolean):string{
 const l=lang()
 if(sec>0){
  if(l==='en')return noOverwrite
   ?`Server is busy and could not clear the previous conflicting session yet. Wait ${sec}s before choosing Keep both, Skip, or Retry, or click Cancel.`
   :`Server is busy and could not clear the previous conflicting session yet. Wait ${sec}s before choosing Keep both, Replace, Skip, or Retry, or click Cancel.`
  if(l==='ja')return noOverwrite
   ?`サーバーが混み合っており元の競合セッションを解除できませんでした。${sec}秒後に「両方残す」「スキップ」「再試行」を選ぶか、「キャンセル」を押してください。`
   :`サーバーが混み合っており元の競合セッションを解除できませんでした。${sec}秒後に「両方残す」「置き換える」「スキップ」「再試行」を選ぶか、「キャンセル」を押してください。`
  return noOverwrite
   ?`服务器暂时繁忙，未能取消原冲突会话，请在 ${sec} 秒后再点击「保留两者（自动改名）」「跳过」或「重试」，也可直接点击「取消」。`
   :`服务器暂时繁忙，未能取消原冲突会话，请在 ${sec} 秒后再点击「保留两者（自动改名）」「覆盖（保留旧版本）」「跳过」或「重试」，也可直接点击「取消」。`
 }
 if(l==='en')return noOverwrite
  ?'↻ Wait elapsed. Choose Keep both, Skip, or Retry to resolve the name conflict, or click Cancel.'
  :'↻ Wait elapsed. Choose Keep both, Replace, Skip, or Retry to resolve the name conflict, or click Cancel.'
 if(l==='ja')return noOverwrite
  ?'↻ 待機時間が経過しました。「両方残す」「スキップ」または「再試行」で同名競合を処理するか、「キャンセル」を押してください。'
  :'↻ 待機時間が経過しました。「両方残す」「置き換える」「スキップ」または「再試行」で同名競合を処理するか、「キャンセル」を押してください。'
 return noOverwrite
  ?'↻ 等待时间已到，可点击「保留两者（自动改名）」「跳过」或「重试」处理同名冲突，也可点击「取消」。'
  :'↻ 等待时间已到，可点击「保留两者（自动改名）」「覆盖（保留旧版本）」「跳过」或「重试」处理同名冲突，也可点击「取消」。'
}
function waitRetryText(sec:number,step:number,e?:unknown):string{
 const l=lang()
 if(e instanceof ApiError&&e.status===503&&e.code==='pool_staging_full'){
  if(l==='en')return `↻ The server is busy processing files. Retrying automatically in ${sec}s (${step}/${maxRetries})…`
  if(l==='ja')return `↻ サーバーが多くのファイルを処理しています。${sec}秒後に自動で再試行します（${step}/${maxRetries}）…`
  return `↻ 服务器正在处理较多文件，将在 ${sec} 秒后自动重试（${step}/${maxRetries}）…`
 }
 if(e instanceof ApiError&&e.status===503&&e.code==='busy'){
  if(l==='en')return `↻ Server is busy. Retrying automatically in ${sec}s (${step}/${maxRetries})…`
  if(l==='ja')return `↻ サーバーが混み合っています。${sec}秒後に自動で再試行します（${step}/${maxRetries}）…`
  return `↻ 服务器繁忙，将在 ${sec} 秒后自动重试（${step}/${maxRetries}）…`
 }
 if(l==='en')return `↻ Connection or storage temporarily unavailable. Checking server offset and retrying in ${sec}s (${step}/${maxRetries})…`
 if(l==='ja')return `↻ 接続またはストレージが一時的に利用できません。${sec}秒後にサーバー位置を確認して再試行します（${step}/${maxRetries}）…`
 return `↻ 网络或存储暂时不可用，将在 ${sec} 秒后核对服务端进度并重试（${step}/${maxRetries}）…`
}
function describeUploadError(e:unknown,hasSession:boolean,maybeCompleted=false,waitSecOverride?:number):{text:string;kind:'expired'|'auth'|'capacity'|'conflict'|'folder_conflict'|'transient'|'other'}{
 if(e instanceof FolderCreateConflictError){
  return {kind:'folder_conflict',text:folderCreateConflictMessage(e)}
 }
 if(e instanceof ApiError){
  if(e.status===410){
   return {
    kind:'expired',
    text:t('上传会话已过期或暂存数据不完整，无法继续断点续传，请点击“重新上传”从头开始。|Upload session expired or staging data is incomplete. Click "Upload again" to start a new upload.|アップロードセッションが期限切れか一時データが不完全です。「再アップロード」からやり直してください。')
   }
  }
  if(e.status===401){
   return {kind:'auth',text:t('登录状态已失效，请重新登录后再上传。|Session expired. Sign in again to upload.|ログイン期限が切れました。再ログインしてください。')}
  }
  if(e.status===403){
   return {kind:'auth',text:t('当前目标目录已无写入权限，可取消本次上传或在恢复权限后重试。|Write access to this folder was revoked. Cancel or retry after permission is restored.|このフォルダへの書き込み権限がありません。中止するか権限の復旧後に再試行してください。')}
  }
  if(e.status===413){
   return {
    kind:'other',
    text:t(hasSession
     ?'本次上传数据超出允许范围或服务端限制。可尝试重试核对进度，或取消后重新上传。|This upload chunk exceeded the allowed size or server limit. Retry to check progress, or cancel and upload again.|送信データが許容範囲またはサーバー上限を超えました。再試行して進捗を確認するか、中止して再アップロードしてください。'
     :'本次上传超出当前允许大小（可能受空间配额、服务器可用存储或单次上传限制影响，暂无法进一步区分）。请核对文件大小与可用空间，或联系管理员确认后再尝试重试。|This upload exceeded the allowed size (which may be due to account quota, available server storage, or a request size limit). Check the file size and available space, or contact an administrator before retrying.|このアップロードは現在の許容サイズを超えています（アカウント容量・サーバーの空き容量・リクエストサイズ上限のいずれかによるもので、詳細を判別できませんでした）。ファイルサイズや空き容量を確認するか、管理者へ確認してから再試行してください。')
   }
  }
  if(e.status===503&&(e.code==='authorization_required'||e.code==='profile')){
   return {
    kind:'auth',
    text:t(hasSession
     ?'服务器存储当前暂时不可写入或暂不可用（非您的个人配额问题）。可先取消本次上传，或联系管理员处理后再尝试重试（若会话仍有效将尝试继续，过期则需重新上传）。|Server storage is currently unavailable or not writable (not your personal quota). Cancel now or contact an administrator before retrying (if the session is still valid it will try to continue; otherwise upload again).|サーバーのストレージは現在利用できないか書き込み不可です（個人容量の問題ではありません）。中止するか、管理者へ連絡してから再試行してください（セッションが有効であれば続行を試み、期限切れの場合は再アップロードが必要です）。'
     :'服务器存储当前暂时不可写入或暂不可用（非您的个人配额问题），请联系管理员处理后再尝试重试。|Server storage is currently unavailable or not writable (not your personal quota). Contact an administrator before retrying.|サーバーのストレージは現在利用できないか書き込み不可です（個人容量の問題ではありません）。管理者へ連絡してから再試行してください。')
   }
  }
  if(e.status===503&&e.code==='readonly'){
   return {
    kind:'other',
    text:t(hasSession
     ?'服务器存储当前处于只读状态，暂时不可写入（非您的个人配额问题，删除个人文件无法解决）。可先取消本次上传，或待管理员恢复写入后再尝试重试（若会话仍有效将尝试继续，过期则需重新上传）。|Server storage is currently read-only and cannot accept writes (not your personal quota; deleting your files will not resolve this). Cancel now or retry after an administrator restores write access (if the session is still valid it will try to continue; otherwise upload again).|サーバーのストレージは現在読み取り専用で書き込めません（個人容量の問題ではなく、ファイル削除では解消しません）。中止するか、管理者が書き込みを復旧した後に再試行してください（セッションが有効であれば続行を試み、期限切れの場合は再アップロードが必要です）。'
     :'服务器存储当前处于只读状态，暂时不可写入（非您的个人配额问题，删除个人文件无法解决），请联系管理员处理后再尝试重试。|Server storage is currently read-only and cannot accept writes (not your personal quota; deleting your files will not resolve this). Contact an administrator before retrying.|サーバーのストレージは現在読み取り専用で書き込めません（個人容量の問題ではなく、ファイル削除では解消しません）。管理者へ連絡してから再試行してください。')
   }
  }
  if(e.status===507&&e.code==='quota'){
   return {
    kind:'capacity',
    text:t(hasSession
     ?'目标空间配额不足（若上传至他人共享文件夹，则受文件夹所有者配额限制）。如为个人空间，可彻底删除不需要的文件、清空回收站、清理历史版本或取消其他未完成上传后再尝试重试（仅移入回收站不会释放配额；若会话仍有效将尝试继续，过期则需重新上传），也可取消本次上传。|Destination account quota is insufficient (for a shared folder, the folder owner’s quota applies). For your own space, permanently delete unneeded files, empty Trash, clear old versions, or cancel other unfinished uploads before retrying (moving to Trash alone does not free quota; if the session is still valid it will try to continue, otherwise upload again), or cancel now.|保存先アカウントの容量上限に達しています（共有フォルダの場合はフォルダ所有者の容量が適用されます）。ご自身の領域であれば、不要なファイルの完全削除・ゴミ箱を空にする・履歴バージョンの整理・他の未完了アップロードの中止を行ってから再試行してください（ゴミ箱への移動だけでは空きません。セッションが有効であれば続行を試み、期限切れの場合は再アップロードが必要です）。中止することもできます。'
     :'目标空间配额不足（若上传至他人共享文件夹，则受文件夹所有者配额限制）。如为个人空间，可彻底删除不需要的文件、清空回收站、清理历史版本或取消未完成上传后再尝试重试（仅移入回收站不会释放配额）。|Destination account quota is insufficient (for a shared folder, the folder owner’s quota applies). For your own space, permanently delete unneeded files, empty Trash, clear old versions, or cancel unfinished uploads before retrying (moving files to Trash alone does not free quota).|保存先アカウントの容量上限に達しています（共有フォルダの場合はフォルダ所有者の容量が適用されます）。ご自身の領域であれば、不要なファイルの完全削除・ゴミ箱を空にする・履歴バージョンの整理・未完了アップロードの中止を行ってから再試行してください（ゴミ箱へ移動しただけでは空きません）。')
   }
  }
  if(e.status===507&&e.code==='pool_no_single_fit'){
   return {
    kind:'capacity',
    text:t(hasSession
     ?'没有能放下这个文件的存储空间（非您的个人配额问题），请联系管理员；清理您的文件不一定能解决。可先取消本次上传，或待管理员处理后再尝试重试（若会话仍有效将尝试继续，过期则需重新上传）。|There is no storage space large enough for this file (not your personal quota). Contact your administrator; deleting your files may not help. Cancel now or retry after an administrator resolves it (if the session is still valid it will try to continue; otherwise upload again).|このファイルが入る保存領域がありません（個人容量の問題ではありません）。管理者に連絡してください（ご自身のファイルを整理しても解決しない場合があります）。中止するか、管理者の対応後に再試行してください（セッションが有効であれば続行を試み、期限切れの場合は再アップロードが必要です）。'
     :'没有能放下这个文件的存储空间，请联系管理员。清理你的文件不一定能解决。|There is no storage space large enough for this file. Contact your administrator. Deleting your files may not help.|このファイルが入る保存領域がありません。管理者に連絡してください。自分のファイルを整理しても解決しない場合があります。')
   }
  }
  if(e.status===507&&e.code==='pool_file_too_large'){
   const maxRaw=e.data?.maxBytes
   const maxLabel=typeof maxRaw==='number'&&Number.isFinite(maxRaw)&&maxRaw>0?size(maxRaw):''
   const l=lang()
   const text=maxLabel
    ?(l==='en'?`This file is larger than the current storage supports (${maxLabel}). Contact your administrator.`
     :l==='ja'?`ファイルが、現在の保存先で扱えるサイズ（${maxLabel}）を超えています。管理者に連絡してください。`
     :`文件超过当前存储支持的大小（${maxLabel}），请联系管理员。`)
    :t('文件超过当前存储支持的大小限制，请联系管理员。|This file is larger than the current storage supports. Contact your administrator.|ファイルが現在の保存先で扱えるサイズ上限を超えています。管理者に連絡してください。')
   return {kind:'capacity',text}
  }
  if(e.status===507&&e.code==='capacity'){
   return {
    kind:'capacity',
    text:t(hasSession
     ?'服务器存储暂无可写空间（并非您的个人配额用完）；删除个人文件不一定能立即恢复上传。可先取消本次上传，或联系管理员处理后再尝试重试（若会话仍有效将尝试继续，过期则需重新上传）。|Server storage currently has no writable space (this is not your personal quota). Deleting your own files may not restore uploads immediately. Cancel now or contact an administrator before retrying (if the session is still valid it will try to continue; otherwise upload again).|サーバーのストレージに書き込み可能な空き容量がありません（個人容量の上限ではありません）。ご自身のファイルを削除しても直ちに回復しない場合があります。中止するか、管理者へ連絡してから再試行してください（セッションが有効であれば続行を試み、期限切れの場合は再アップロードが必要です）。'
     :'服务器存储暂无可写空间（并非您的个人配额用完）；删除个人文件不一定能立即恢复上传，请联系管理员处理后再尝试重试。|Server storage currently has no writable space (this is not your personal quota). Deleting your own files may not restore uploads immediately; contact an administrator before retrying.|サーバーのストレージに書き込み可能な空き容量がありません（個人容量の上限ではありません）。ご自身のファイルを削除しても直ちに回復しない場合があるため、管理者へ連絡してから再試行してください。')
   }
  }
  if(e.status===507){
   return {
    kind:'capacity',
    text:t(hasSession
     ?'存储空间不足，暂无法确认是账号空间配额还是服务器存储空间已满。请先核对可用空间或联系管理员确认后再尝试重试（若会话仍有效将尝试继续，过期则需重新上传），也可先取消本次上传。|Insufficient storage space, and the server did not specify whether an account quota or server storage limit was reached. Check your available space or contact an administrator before retrying (if the session is still valid it will try to continue; otherwise upload again), or cancel now.|ストレージ容量が不足しています（アカウント容量上限かサーバー側容量不足かを判別できませんでした）。空き容量を確認するか管理者へ確認してから再試行してください（有効なセッションであれば続行を試み、期限切れの場合は再アップロードが必要です）。中止することもできます。'
     :'存储空间不足，暂无法确认是账号空间配额还是服务器存储空间已满。请先核对可用空间，或联系管理员确认后再尝试重试。|Insufficient storage space, and the server did not specify whether an account quota or server storage limit was reached. Check your available space or contact an administrator before retrying.|ストレージ容量が不足しています（アカウント容量上限かサーバー側容量不足かを判別できませんでした）。空き容量を確認するか、管理者へ確認してから再試行してください。')
   }
  }
  if(e.status===429&&e.code==='uploads'){
   return {kind:'transient',text:t('未完成上传会话已达上限（20 个），请先完成或取消其他上传后再重试。|Unfinished upload limit (20) reached. Finish or cancel other uploads, then retry.|未完了のアップロード上限（20件）に達しました。他のアップロードを完了または中止してから再試行してください。')}
  }
  if(e.status===409){
   if(hasSession&&!e.data?.conflictKind&&!e.data?.conflictId){
    return {kind:'transient',text:t('该上传正在其他窗口处理或服务端位置暂时冲突，请稍后点击“重试”核对服务端进度后继续。|This upload is active in another window or its server offset conflicted. Click Retry shortly to check server progress and continue.|このアップロードは別のウィンドウで処理中か、サーバー位置が一時的に競合しています。しばらくしてから「再試行」で位置を確認して続行してください。')}
   }
   if(e.data?.conflictKind==='folder'){
    return {kind:'conflict',text:t('目标位置已存在同名文件夹，不能覆盖，可选择「保留两者（自动改名）」或「跳过」（仅作用于当前项）。|A folder with the same name already exists here and cannot be replaced. Choose Keep both (auto-rename) or Skip (this item only).|同じ名前のフォルダがすでに存在するため上書きできません。「両方残す（名前を自動で変更）」または「スキップ」を選択してください（この項目のみ）。')}
   }
   return {kind:'conflict',text:t('目标位置已存在同名文件，可选择「保留两者（自动改名）」「覆盖（保留旧版本）」或「跳过」（仅作用于当前项；若覆盖前原文件被其他窗口修改，将自动另存为冲突副本以防数据丢失）。|A file with the same name already exists here. Choose Keep both (auto-rename), Replace (keeps old version), or Skip (this item only; if the file changes elsewhere before replacement completes, a conflict copy is saved automatically so neither version is lost).|同じ名前のファイルがすでに存在します。「両方残す（名前を自動で変更）」「置き換える（以前のバージョンは残ります）」または「スキップ」を選択してください（この項目のみ。上書き完了前に他で変更された場合は競合コピーとして保存されます）。')}
  }
  if(e.status===412&&e.code==='version'){
   return {kind:'conflict',text:t('目标文件版本已被其他窗口或设备修改，请点击“重试”核对最新状态，或选择「保留两者（自动改名）」「跳过」。|Target file version changed elsewhere. Click Retry to check the latest state, or choose Keep both (auto-rename) or Skip.|対象ファイルのバージョンが変更されています。「再試行」で最新状態を確認するか、「両方残す（名前を自動で変更）」「スキップ」を選択してください。')}
  }
  if(e.status===502||e.status===504||e.status===503||e.status===429||e.status===460){
   const waitSec=waitSecOverride!==undefined?waitSecOverride:(e.retryAfterMs!==undefined&&e.retryAfterMs>0?Math.ceil(e.retryAfterMs/1000):0)
   if(e.status===503&&e.code==='pool_staging_full'){
    const l=lang()
    const verifyFirst=hasSession&&maybeCompleted
    const tail=hasSession
     ?(verifyFirst
      ?(l==='en'?' (final part may already be saved; "Verify & continue" checks the completion receipt first without re-uploading)'
       :l==='ja'?'（最終パートは保存済みの可能性があります。「確認して続行」で完了レシートを先に確認し、再送信せず確定します）'
       :'（最后一段可能已保存，届时“核实并继续”将先核对完成回执，已完成则直接确认不重复上传）')
      :(l==='en'?' (your progress is kept and server offset will be checked first)'
       :l==='ja'?'（アップロード済みの進捗は保持され、サーバー位置を確認して続行します）'
       :'（已上传进度已保留，重试将先核对服务端进度）'))
     :''
    const msg=waitSec>0
     ?(l==='en'
      ?`The server is busy processing files. ${verifyFirst?'Verify & continue':'Retry'} after ${waitSec}s${tail}.`
      :l==='ja'
       ?`サーバーが多くのファイルを処理しています。${waitSec}秒後に${verifyFirst?'「確認して続行」を押してください':'再試行してください'}${tail}。`
       :`服务器正在处理较多文件，请在 ${waitSec} 秒后点击${verifyFirst?'“核实并继续”':'重试'}${tail}。`)
     :(l==='en'
      ?`The server is busy processing files. Click ${verifyFirst?'"Verify & continue"':'Retry'} shortly${tail}.`
      :l==='ja'
       ?`サーバーが多くのファイルを処理しています。しばらくしてから${verifyFirst?'「確認して続行」を押してください':'再試行してください'}${tail}。`
       :`服务器正在处理较多文件，请稍后点击${verifyFirst?'“核实并继续”':'重试'}${tail}。`)
    return {kind:'transient',text:msg}
   }
   if(waitSec>0){
    const l=lang()
    const verifyFirst=hasSession&&maybeCompleted
    const tail=hasSession
     ?(verifyFirst
      ?(l==='en'?' (final part may already be saved; "Verify & continue" checks the completion receipt first without re-uploading)'
       :l==='ja'?'（最終パートは保存済みの可能性があります。「確認して続行」で先に完了レシートを確認します）'
       :'（最后一段可能已保存，届时“核实并继续”将先核对完成回执，不重复上传）')
      :(l==='en'?' (if the session is still valid it will check server progress first)'
       :l==='ja'?'（セッションが有効であればサーバー位置を確認して続行を試みます）'
       :'（若会话仍有效将先核对服务端进度）'))
     :''
    const msg=l==='en'
     ?`Server or storage is busy. ${verifyFirst?'Verify & continue':'Retry'} after ${waitSec}s${tail}.`
     :l==='ja'
      ?`サーバーまたはストレージが混み合っています。${waitSec}秒後に${verifyFirst?'「確認して続行」を押してください':'再試行してください'}${tail}。`
      :`服务或存储暂时繁忙，请在 ${waitSec} 秒后${verifyFirst?'点击“核实并继续”':'尝试重试'}${tail}。`
    return {kind:'transient',text:msg}
   }
   if(e.status===503&&!e.code&&!maybeCompleted){
    return {
     kind:'other',
     text:t(hasSession
      ?'服务或存储当前暂时不可用（未能确认具体原因）。请稍后或联系管理员确认后再尝试重试（若会话仍有效将尝试继续，过期则需重新上传），也可先取消本次上传。|Service or storage is currently unavailable (exact reason unavailable). Retry later or after confirming with an administrator (if the session is still valid it will try to continue; otherwise upload again), or cancel now.|サービスまたはストレージが現在利用できません（詳細不明）。後で、または管理者に確認してから再試行してください（有効なセッションであれば続行を試み、期限切れの場合は再アップロードが必要です）。中止することもできます。'
      :'服务或存储当前暂时不可用（未能确认具体原因），请稍后重试或联系管理员确认。|Service or storage is currently unavailable (exact reason unavailable). Retry later or contact an administrator.|サービスまたはストレージが現在利用できません（詳細不明）。後で再試行するか管理者に確認してください。')
    }
   }
   if(e.status===503&&(e.code==='pool_unavailable'||e.code==='offline'||e.code==='mount'||e.code==='upload_storage'||e.code==='storage')){
    return {
     kind:'transient',
     text:t(hasSession
      ?'服务器存储暂时不可写入或暂不可用（非您的个人配额问题，删除个人文件无法解决）。请稍后或联系管理员确认后再尝试重试（若会话仍有效将尝试继续，过期则需重新上传），也可先取消本次上传。|Server storage is temporarily unavailable or not writable (not your personal quota; deleting personal files will not resolve this). Retry later or after confirming with an administrator (if the session is still valid it will try to continue; otherwise upload again), or cancel now.|サーバーのストレージが一時的に利用できないか書き込み不可です（個人容量の問題ではなく、ファイル削除では解消しません）。しばらくしてから、または管理者に確認のうえ再試行してください（有効なセッションであれば続行を試み、期限切れの場合は再アップロードが必要です）。中止することもできます。'
      :'服务器存储暂时不可写入或暂不可用（非您的个人配额问题，删除个人文件无法解决），请稍后重试；如持续出现请联系管理员。|Server storage is temporarily unavailable or not writable (not your personal quota; deleting personal files will not resolve this). Retry later, or contact an administrator if it persists.|サーバーのストレージが一時的に利用できないか書き込み不可です（個人容量の問題ではなく、ファイル削除では解消しません）。しばらくしてから再試行するか、続く場合は管理者へ連絡してください。')
    }
   }
   return {
    kind:'transient',
    text:t(hasSession
     ?(maybeCompleted
      ?'网络、服务或存储暂时不可用，最后一段可能已完成。恢复后点击“核实并继续”将先核对服务端完成回执（已完成则直接确认，不会重复上传；未完成则续传），也可取消本次上传。|Network, service, or storage is temporarily unavailable; the final part may already be saved on the server. Click "Verify & continue" to check the completion receipt first (confirms without re-uploading if already saved, or resumes otherwise), or cancel now.|ネットワーク・サービスまたはストレージが一時的に利用できません（最終パートは完了済みの可能性があります）。「確認して続行」で先に完了レシートを確認し、保存済みなら再送信せず確定します（未完了なら再開、中止も可能）。'
      :'网络、服务或存储暂时不可用。恢复后点击重试将先核对服务端进度（若会话仍有效则继续上传，过期则需重新上传），也可取消本次上传。|Network, service, or storage is temporarily unavailable. Retrying checks server progress first (continues if the session is still valid; otherwise upload again), or cancel now.|ネットワーク・サービスまたはストレージが一時的に利用できません。再試行時にサーバー位置を確認し、有効なセッションであれば続行します（期限切れの場合は再アップロードが必要です）。中止することもできます。')
     :'网络、服务或存储暂时不可用，请稍后重试。|Network, service, or storage is temporarily unavailable. Retry later.|ネットワーク・サービスまたはストレージが一時的に利用できません。しばらくしてから再試行してください。')
   }
  }
 }
 if(hasSession&&maybeCompleted&&(e instanceof SyntaxError||(e instanceof ApiError&&e.status>=200&&e.status<300))){
  return {
   kind:'transient',
   text:t('未收到服务端完整完成回执，文件可能已保存。点击“核实并继续”将先核对服务端完成回执（已完成则直接确认，不会重复上传；未完成则续传），也可取消本次上传。|Did not receive a complete server confirmation receipt; the file may already be saved. Click "Verify & continue" to check the completion receipt first (confirms without re-uploading if already saved, or resumes otherwise), or cancel now.|サーバーから完全な完了レシートを受信できませんでした（すでに保存済みの可能性があります）。「確認して続行」で先に完了レシートを確認し、保存済みなら再送信せず確定します（未完了なら再開、中止も可能）。')
  }
 }
 if(e instanceof TypeError){
  return {
   kind:'transient',
   text:t(hasSession
    ?(maybeCompleted
     ?'网络连接中断，最后一段可能已完成。恢复后点击“核实并继续”将先核对服务端完成回执（已完成则直接确认，不会重复上传；未完成则续传），也可取消本次上传。|Connection interrupted; the final part may already be saved on the server. Click "Verify & continue" after reconnecting to check the completion receipt first (confirms without re-uploading if already saved, or resumes otherwise), or cancel now.|接続が中断されました（最終パートはサーバー側で完了済みの可能性があります）。復旧後に「確認して続行」を押すと先に完了レシートを確認し、保存済みなら再送信せず確定します（未完了なら再開、中止も可能）。'
     :'网络连接中断。恢复后点击重试将先核对服务端进度（若会话仍有效则继续上传，过期则需重新上传），也可取消本次上传。|Connection interrupted. Retrying checks server progress first (continues if the session is still valid; otherwise upload again), or cancel now.|接続が中断されました。復旧後に再試行するとサーバー位置を確認し、有効なセッションであれば続行します（期限切れの場合は再アップロードが必要です）。中止することもできます。')
    :'网络连接中断，请检查网络后重试。|Connection interrupted. Check your network and retry.|接続が中断されました。ネットワークを確認して再試行してください。')
  }
 }
 return {kind:'other',text:message(e)}
}
let activePickerCleanup:(()=>void)|null=null
export function pick(parent:string,dir=false,camera=false,targetLabel=''){
 activePickerCleanup?.()
 const expectedUid=state.user?.id||''
 const el=input('files','file');el.multiple=!camera
 el.className='srOnly'
 el.tabIndex=-1
 el.setAttribute('aria-hidden','true')
 if(dir)el.setAttribute('webkitdirectory','')
 if(camera){el.accept='image/*';el.capture='environment'}
 let consumed=false
 const cleanup=()=>{
  if(consumed)return
  consumed=true
  el.removeEventListener('change',onChange)
  el.removeEventListener('cancel',cleanup)
  if(activePickerCleanup===cleanup)activePickerCleanup=null
  el.value=''
  el.remove()
 }
 const onChange=()=>{
  if(consumed)return
  const picked=Array.from(el.files||[])
  cleanup()
  if(expectedUid&&state.user?.id!==expectedUid)return
  if(!picked.length)return
  enqueue(parent,picked,'',true,targetLabel)
 }
 el.addEventListener('change',onChange)
 el.addEventListener('cancel',cleanup)
 activePickerCleanup=cleanup
 document.body.append(el)
 try{
  el.click()
 }catch(e){
  cleanup()
  throw e
 }
}
export function resumeTransfer(record:Data,opts?:{allowAbandonCancel?:boolean}){
 const rid=String(record.id||'')
 if(rid&&pendingCancels.has(rid)){
  toast(t(cancellingBusyText))
  return
 }
 const existingTask=findActiveTask(rid)
 if(existingTask){
  if(existingTask.state()==='cancel_pending'){
   if(!opts?.allowAbandonCancel){
    const d=modal(
     '放弃待确认取消并继续上传|Abandon pending cancel and resume|未確認の中止を取りやめて再開',
     h('p','wrap',t('此上传此前曾在本设备请求取消，但服务端尚未确认取消（会话仍在服务端保留，对应预留尚未释放）。继续上传将放弃先前的取消意图并尝试续传；如仍想取消，请关闭此框并点击「重试取消」。|You previously requested cancellation for this upload on this device, but the server has not confirmed it yet (the session is still open and its reservation has not been released). Continuing will abandon that pending cancel and resume uploading; if you still want to cancel, close this dialog and click "Retry cancel".|このアップロードは以前この端末で中止を要求しましたが、サーバー側でまだ確認できていません（セッションと予約が残っています）。続行すると先ほどの中止を取りやめて再開します。中止したい場合は閉じて「中止を再試行」を押してください。')),
     row(
      btn('取消|Cancel|キャンセル',()=>d.close(),'outline'),
      btn('放弃取消并继续|Abandon cancel & resume|中止を取りやめて再開',()=>{
       d.close()
       resumeTransfer(record,{allowAbandonCancel:true})
      },'primary')
     )
    )
    return
   }
   tasks.classList.remove('mini')
   syncQueueToggle(false)
   existingTask.abandonCancelAndResume()
   existingTask.focus()
   return
  }
  tasks.classList.remove('mini')
  syncQueueToggle(false)
  existingTask.focus()
  toast(t('该上传任务已在队列中|This upload is already in the queue|このアップロードはすでにキューにあります'))
  return
 }
 if(isCancelPending(record)&&!opts?.allowAbandonCancel){
  const d=modal(
   '放弃待确认取消并继续上传|Abandon pending cancel and resume|未確認の中止を取りやめて再開',
   h('p','wrap',t('此上传此前曾在本设备请求取消，但服务端尚未确认取消（会话仍在服务端保留，对应预留尚未释放）。继续上传将放弃先前的取消意图并尝试续传；如仍想取消，请关闭此框并点击「重试取消」。|You previously requested cancellation for this upload on this device, but the server has not confirmed it yet (the session is still open and its reservation has not been released). Continuing will abandon that pending cancel and resume uploading; if you still want to cancel, close this dialog and click "Retry cancel".|このアップロードは以前この端末で中止を要求しましたが、サーバー側でまだ確認できていません（セッションと予約が残っています）。続行すると先ほどの中止を取りやめて再開します。中止したい場合は閉じて「中止を再試行」を押してください。')),
   row(
    btn('取消|Cancel|キャンセル',()=>d.close(),'outline'),
    btn('放弃取消并选择原文件|Abandon cancel & choose file|中止を取りやめてファイルを選択',()=>{
     d.close()
     resumeTransfer(record,{allowAbandonCancel:true})
    },'primary')
   )
  )
  return
 }
 const expectedUid=state.user?.id||''
 const picker=input('file','file')
 picker.onchange=()=>{
  if(expectedUid&&state.user?.id!==expectedUid)return
  if(rid&&pendingCancels.has(rid)){
   toast(t(cancellingBusyText))
   return
  }
  const file=picker.files?.[0]
  if(!file)return
  const stamp=readStamp(rid)
  if(file.size!==record.size||file.name!==record.name||!stamp||typeof stamp.lm!=='number'||stamp.lm!==file.lastModified||(stamp.uid&&stamp.uid!==state.user?.id)){
   toast(t('请选择本机最初上传的文件|Choose the original file on this device|元のファイルを選択してください'),true);return
  }
  if(stamp.cancelPending){
   if(!opts?.allowAbandonCancel)return
   clearCancelPending(rid)
  }
  enqueue(String(record.parentId||''),[file],rid,record.tus!==false&&stamp.tus!==false)
 }
 picker.click()
}
function ensureTasksHost(){
 tasks.setAttribute('aria-label',t(upload))
 if(!tasks.childElementCount){
  const headingEl=title(upload)
  queueTitleEl=headingEl
  const summaryEl=h('small','muted tasksSummary')
  summaryEl.hidden=true
  queueSummaryEl=summaryEl
  const liveEl=h('span','srOnly')
  liveEl.setAttribute('aria-live','polite')
  queueLiveEl=liveEl
  const titleWrap=h('div','tasksTitleWrap',headingEl,summaryEl,liveEl)
  const toggleBtn=btn('−',()=>syncQueueToggle(tasks.classList.toggle('mini')),'end icon','收起上传队列|Minimize upload queue|アップロードキューを折りたたむ')
  toggleQueueBtn=toggleBtn
  syncQueueToggle(false)
  const closeAll=btn('×',()=>{
   const hasPending=activeTasks.size>0||Boolean(tasks.querySelector('.taskItem:not([data-task-state="done"]):not([data-task-state="skipped"])'))
   if(!hasPending){
    const hadFocus=tasks.contains(document.activeElement)
    tasks.replaceChildren();tasks.remove();resetQueueRefs()
    if(hadFocus)focusFallbackAfterQueueRemoved()
   }else{
    tasks.classList.add('mini')
    syncQueueToggle(true)
    if(tasks.contains(document.activeElement)&&document.activeElement!==toggleBtn){
     toggleBtn.focus({preventScroll:true})
    }
   }
  },'icon',closeText)
  closeQueueBtn=closeAll
  const head=row(titleWrap,toggleBtn,closeAll)
  head.classList.add('tasksHead')
  const clearBtn=btn('清除已完成|Clear completed|完了済みをクリア',clearCompletedTasks,'outline')
  clearBtn.hidden=true
  clearDoneBtn=clearBtn
  const unfinishedBtn=btn('查看未完成上传|Unfinished uploads|未完了アップロード',()=>{
   if(!state.user)return
   collapseQueueForNavigation()
   go('uploads')
  },'outline')
  unfinishedBtn.hidden=true
  unfinishedQueueBtn=unfinishedBtn
  const barRow=row(clearBtn,unfinishedBtn)
  barRow.classList.add('tasksBar')
  barRow.hidden=true
  queueBarEl=barRow
  tasks.append(head,barRow)
 }
 document.body.append(tasks)
 tasks.classList.remove('mini')
 syncQueueToggle(false)
 syncQueueSummary()
}
type DroppedFile={file:File;relativePath:string}
export async function enqueueDroppedEntries(parent:string,entries:(FileSystemEntry|File)[],targetLabel:string,canRead:()=>boolean,blocked:()=>boolean){
 const batch:DroppedFile[]=[]
 let skippedEmpty=false
 const epoch=queueEpoch
 const valid=()=>epoch===queueEpoch&&canRead()
 async function collect(entry:FileSystemEntry,prefix:string):Promise<void>{
  if(!entry.name||entry.name.includes('/'))throw Error()
  if(entry.isFile){
   const file=await new Promise<File>((resolve,reject)=>(entry as FileSystemFileEntry).file(resolve,reject))
   batch.push({file,relativePath:prefix+file.name})
   return
  }
  if(!entry.isDirectory)throw Error()
  const reader=(entry as FileSystemDirectoryEntry).createReader()
  let empty=true
  // The reader is a cursor. Only an empty page ends this directory.
  while(valid()){
   const page=await new Promise<FileSystemEntry[]>((resolve,reject)=>reader.readEntries(resolve,reject))
   if(!page.length){
    if(empty)skippedEmpty=true
    return
   }
   empty=false
   for(const child of page){
    if(!valid())return
    await collect(child,prefix+entry.name+'/')
   }
  }
 }
 const hasFolders=entries.some(x=>'isDirectory' in x&&x.isDirectory)
 if(hasFolders)toast(t('正在读取拖入的文件夹…|Reading dropped folders…|ドロップしたフォルダを読み込んでいます…'))
 try{
  for(const entry of entries){
   if(!valid())return
   if('isDirectory' in entry){
    await collect(entry,'')
   }else{
    // Reject unreadable placeholders before queueing any item. Read at most one byte.
    const probe=await (entry.size===0?entry:entry.slice(0,1)).arrayBuffer()
    if(probe.byteLength!==Math.min(entry.size,1))throw Error()
    batch.push({file:entry,relativePath:entry.webkitRelativePath||entry.name})
   }
  }
 }catch{
  if(valid())toast(t('部分项目无法读取，本次未上传。请检查文件和文件夹后重新拖入。|Some items could not be read. Nothing was uploaded. Check the files and folders and drop them again.|一部の項目を読み取れなかったため、アップロードを中止しました。内容を確認してもう一度ドロップしてください。'),true)
  return
 }
 if(!valid())return
 // Recheck the live destination once per drop, not once per file in a large directory.
 if(blocked()){
  toast(t('目标文件夹或权限已变化，本次未上传。请确认位置后重新拖入。|The destination or permissions changed. Nothing was uploaded. Check the folder and drop the items again.|保存先または権限が変更されたため、アップロードを中止しました。保存先を確認してもう一度ドロップしてください。'),true)
  return
 }
 if(!batch.length){
  toast(t('没有可上传的文件。空文件夹不会自动创建。|No files to upload. Empty folders are not created automatically.|アップロードできるファイルがありません。空のフォルダは自動作成されません。'),true)
  return
 }
 const n=batch.length
 if(hasFolders)toast(t(`正在准备 ${n} 个文件…|Preparing ${n} files…|${n} 件のファイルを準備しています…`)+(skippedEmpty?t(' 已跳过空文件夹。| Empty folders skipped.|空のフォルダはスキップしました。'):''),skippedEmpty)
 enqueue(parent,batch,'',true,targetLabel,skippedEmpty)
}
export function enqueue(parent:string,batch:(File|DroppedFile)[],resumeId='',resumeTus=true,targetLabel='',skippedEmpty=false){
 if(!batch.length||!state.user)return
 if(resumeId){
  if(pendingCancels.has(resumeId)){
   toast(t(cancellingBusyText))
   return
  }
  const existingTask=findActiveTask(resumeId)
  if(existingTask){
   tasks.classList.remove('mini')
   syncQueueToggle(false)
   existingTask.focus()
   return
  }
 }
 ensureTasksHost()
 const epoch=queueEpoch
 let batchInterrupted=false
 const owner=state.user
 const dirs=new Map<string,Promise<Entry>>()
 const createdDirIds=new Set<string>()
 const batchFolder409s=new Map<string,FolderCreateConflictError>()
 type BatchConflictPolicy=''|'rename'|'overwrite'|'skip'
 let batchConflictPolicy:BatchConflictPolicy=''
 const folderIndexCache=new Map<string,{complete:boolean;byLower:Map<string,Entry>}>()
 const invalidateFolderCache=(dirId:string)=>{
  createdDirIds.delete(dirId)
  folderIndexCache.delete(dirId)
 }
 async function lookupExistingInFolder(dirId:string,fileName:string,signal:AbortSignal):Promise<Entry|null>{
  if(createdDirIds.has(dirId))return null
  const lower=fileName.toLowerCase()
  try{
   let cached=folderIndexCache.get(dirId)
   if(!cached){
    const listing=await files(dirId,{limit:'200'},signal)
    const byLower=new Map<string,Entry>()
    for(const it of listing.items||[]){
     if(it&&typeof it.name==='string')byLower.set(it.name.toLowerCase(),it)
    }
    cached={complete:!listing.hasMore,byLower}
    folderIndexCache.set(dirId,cached)
   }
   const hit=cached.byLower.get(lower)
   if(hit)return hit
   if(cached.complete)return null
   const filtered=await files(dirId,{filter:fileName,limit:'200'},signal)
   for(const it of filtered.items||[]){
    if(it&&typeof it.name==='string'&&it.name.toLowerCase()===lower)return it
   }
   return null
  }catch(err){
   if(err instanceof DOMException&&err.name==='AbortError')throw err
   return null
  }
 }
 async function resolve(subDirs:string[],fromBatch:boolean){
  let current=parent
  const relParts:string[]=[]
  for(const name of subDirs){
   relParts.push(name)
   const relDirPath=relParts.join('/')
   const key=current+'/'+name
   if(!fromBatch)batchFolder409s.delete(key)
   else{
    const prevConflict=batchFolder409s.get(key)
    if(prevConflict)throw prevConflict
   }
   if(!dirs.has(key)){
    dirs.set(key,folder(current,name).then(created=>{
     if(created?.id)createdDirIds.add(created.id)
     batchFolder409s.delete(key)
     return created
    }).catch(e=>{
     dirs.delete(key)
     if(e instanceof ApiError&&e.status===409){
      const sug=typeof e.data?.suggestedName==='string'?e.data.suggestedName:''
      const ferr=new FolderCreateConflictError(name,sug,relDirPath,e)
      if(fromBatch)batchFolder409s.set(key,ferr)
      throw ferr
     }
     throw e
    }))
   }
   current=(await dirs.get(key))!.id
   if(epoch!==queueEpoch||state.user!==owner)throw new DOMException('','AbortError')
  }
  return current
 }
 type BatchQueueItem={
  run:(opts?:{fromBatch?:boolean;autoConflictApplied?:boolean})=>Promise<void>
  getOutcome:()=>{state:TaskRowState|'cancelled'|'';renamed:boolean;conflictCopy:boolean;overwritten:boolean;nameUnconfirmed:boolean}
  isQueued:()=>boolean
 }
 const rootDestLabel=resolveTaskDestination(parent,targetLabel)
 const rootDestUpdaters:Array<(nextRoot:string)=>void>=[]
 const queue:BatchQueueItem[]=batch.map((source,batchIdx)=>{
  const taskNo=++taskSeq
  const file='file' in source?source.file:source
  const relativePath='file' in source?source.relativePath:source.webkitRelativePath
  const baseName=relativePath||file.name
  const relSubDirs=relativePath?relativePath.split('/').slice(0,-1):[]
  const line=div()
  line.classList.add('taskItem')
  line.tabIndex=-1
  line.dataset.taskId=String(taskNo)
  line.dataset.taskName=baseName
  line.dataset.taskState='queued'
  const heading=h('strong','taskName',baseName)
  heading.title=baseName
  let currentDestLabel=relSubDirs.length?`${rootDestLabel} / ${relSubDirs.join(' / ')}`:rootDestLabel
  let destMovedElsewhere=false
  const targetEl=h('small','muted taskTarget')
  const setTaskDestination=(dest:string)=>{
   currentDestLabel=dest
   const full=formatDestinationText(dest)
   targetEl.textContent=full
   targetEl.title=full
   line.dataset.taskTarget=full
  }
  setTaskDestination(currentDestLabel)
  rootDestUpdaters.push(nextRoot=>{
   if(destMovedElsewhere||!line.isConnected)return
   setTaskDestination(relSubDirs.length?`${nextRoot} / ${relSubDirs.join(' / ')}`:nextRoot)
   syncDuplicateTaskLabels()
  })
  const bar=h('progress'),ops=row()
  ops.classList.add('taskOps')
  bar.max=1;bar.value=0
  bar.setAttribute('aria-label',`${t('上传进度|Upload progress|アップロード進捗')} · ${baseName}`)
  bar.setAttribute('aria-valuetext','0%')
  const status=hint('等待上传|Queued|待機中')
  status.setAttribute('role','status')
  status.setAttribute('aria-live','polite')
  line.append(heading,targetEl,bar,status,ops)
  tasks.append(line)
  const currentLabel=()=>heading.textContent||baseName
  const taskBtn=(label:string,action:Action,cls='')=>{
   const b=btn(label,action,cls)
   const base=t(label)
   b.dataset.baseLabel=base
   b.setAttribute('aria-label',`${base} · ${currentLabel()}`)
   return b
  }
  syncDuplicateTaskLabels()
  syncQueueSummary()

  let conflict=''
  let matchVersion=''
  let conflictKind=''
  let conflictId=''
  let overwriteTargeted=false
  let completedRenamed=false
  let completedConflictCopy=false
  let completedOverwritten=false
  let completedNameUnconfirmed=false
  let targetParentId=parent
  let session=''
  const setSession=(next:string)=>{
   session=next
   if(next){
    line.dataset.hasSession='1'
    line.dataset.sessionId=decodeURIComponent(next.split('/').pop()||'')
   }else{
    delete line.dataset.hasSession
    delete line.dataset.sessionId
   }
   syncQueueSummary()
  }
  if(resumeId)setSession(sessionPath(resumeId,resumeTus))
  let isTus=resumeId?resumeTus:true
  let paused=false,cancelled=false,completedDone=false,skippedDone=false,cancelling=false,cancelPending=false,cancelWaitingOnline=false,resolving=false,running=false,waitingOnline=false,onlinePrompted=false,sawOffline=false,waitingForNetwork=false,started=false,interruptedByPageHide=false,pageShowProbing=false,directInFlight=false,directUncertain=false,directUncertainNeedsRefresh=false,sessionUncertain=false,inFlightMaybeCompleted=false
  let lastOffset=0,runSeq=0,retryNotBefore=0
  let controller:AbortController|null=null
  let pageShowProbeCtrl:AbortController|null=null
  let waitTimer:number|null=null
  let syncWaitGate:(()=>void)|null=null
  let wakeWaiter:((fromOnline?:boolean)=>void)|null=null
  let cancelPromise:Promise<CancelUploadResult>|null=null
  let resolveDelete:Promise<CancelUploadResult>|null=null
  let activeConfirmDlg:HTMLDialogElement|null=null
  const closeActiveConfirmDlg=()=>{
   const dlg=activeConfirmDlg
   activeConfirmDlg=null
   if(dlg?.open)dlg.close()
  }

  const alive=(seq=runSeq)=>!completedDone&&!skippedDone&&!cancelled&&epoch===queueEpoch&&state.user===owner&&line.isConnected&&seq===runSeq
  const uploadId=()=>session?decodeURIComponent(session.split('/').pop()||''):''
  const tusHeader=():Record<string,string>=>tusHeadersFor(isTus)
  const forget=()=>{const k=uploadId();if(k)forgetUpload(k)}
  const formatPausedStatus=()=>{
   const pct=file.size>0?Math.floor((lastOffset/file.size)*100)+'% · ':''
   let note=''
   if(!session){
    note=t('（尚未建立服务端断点，关闭页面将丢失此任务）| (no server checkpoint yet; closing the page will lose this task)|（サーバー中断位置が未作成のため、ページを閉じると失われます）')
   }else if(canResumeFileAfterLeave(uploadId(),owner?.id||'',file)){
    note=t('（已保存断点，离页后可在「未完成上传」续传）| (checkpoint saved; resumable in Unfinished uploads after leaving)|（中断位置を保存済み。離脱後も「未完了アップロード」から再開可能）')
   }else{
    note=t('（服务端已保留当前进度，但本机续传记录未保存，请留在本页继续；关闭页面后将无法从「未完成上传」续传，仅可核实状态或取消）| (server progress is kept, but the local resume record could not be saved; stay on this page to continue—closing it prevents resuming from Unfinished uploads, leaving only verify or cancel)|（サーバー側の進捗は保持されますが、本端末の再開記録を保存できなかったため、このページのまま再開してください。閉じると「未完了アップロード」からは再開できず、状態確認または中止のみになります）')
   }
   return '⏸ '+t('已暂停|Paused|一時停止')+' · '+pct+size(file.size)+note
  }
  const setStatus=(text:string,isErr=false,live:'polite'|'assertive'|'off'=isErr?'assertive':'polite',isUncertain=false)=>{
   status.textContent=text
   status.classList.toggle('taskError',isErr)
   status.classList.toggle('taskUncertain',isUncertain)
   status.classList.remove('taskSkipped')
   line.classList.toggle('isError',isErr)
   line.classList.toggle('isUncertain',isUncertain)
   line.classList.remove('isSkipped')
   if(live==='off'){
    status.removeAttribute('role')
    status.setAttribute('aria-live','off')
   }else{
    status.setAttribute('role',(isErr||isUncertain)?'alert':'status')
    status.setAttribute('aria-live',live)
   }
  }
  const abortPageShowProbe=()=>{
   if(pageShowProbeCtrl){pageShowProbeCtrl.abort();pageShowProbeCtrl=null}
   pageShowProbing=false
  }

  const clearWaitTimer=()=>{
   if(waitTimer!==null){clearTimeout(waitTimer);waitTimer=null}
   syncWaitGate=null
  }
  const clearBackoffWaiter=()=>{
   wakeWaiter=null
   waitingForNetwork=false
  }
  const waitBackoff=(
   ms:number,
   signal:AbortSignal,
   offlineOnly:boolean,
   onTick?:(remSec:number)=>void,
   onOfflineResumeWait?:(remSec:number)=>void
  ):Promise<void>=>{
   return new Promise((resolve,reject)=>{
    if(signal.aborted){reject(new DOMException('Aborted','AbortError'));return}
    let settled=false
    let timer:number|null=null
    const waitUntil=offlineOnly?0:Date.now()+ms
    const clearTimer=()=>{if(timer!==null){clearTimeout(timer);timer=null}}
    const finish=()=>{
     if(settled)return
     if(offlineOnly&&isOffline()){
      clearTimer()
      return
     }
     settled=true
     clearTimer()
     signal.removeEventListener('abort',onAbort)
     if(wakeWaiter===wake)wakeWaiter=null
     waitingForNetwork=false
     resolve()
    }
    const scheduleNext=(targetTime:number,tickFn:((remSec:number)=>void)|undefined,emitNow:boolean)=>{
     clearTimer()
     if(settled||signal.aborted)return
     const rem=targetTime-Date.now()
     if(rem<=0){
      finish()
      return
     }
     if(tickFn){
      if(emitNow)tickFn(Math.max(1,Math.ceil(rem/1000)))
      const stepDelay=Math.min(rem,(rem%1000)||1000)
      timer=window.setTimeout(()=>scheduleNext(targetTime,tickFn,true),Math.max(50,stepDelay))
     }else{
      timer=window.setTimeout(finish,rem)
     }
    }
    const wake=(fromOnline=false)=>{
     if(settled)return
     if(offlineOnly){
      if(isOffline()){
       clearTimer()
       setStatus(t(offlineWaitText),false,'off')
       return
      }
      const rem=retryNotBefore-Date.now()
      if(rem>0){
       scheduleNext(retryNotBefore,onOfflineResumeWait,true)
       return
      }
      finish()
      return
     }
     if(fromOnline&&isOffline())return
     const wakeTarget=fromOnline?retryNotBefore:Math.max(waitUntil,retryNotBefore)
     if(wakeTarget<=Date.now()){
      finish()
      return
     }
     scheduleNext(Math.max(waitUntil,retryNotBefore),onTick,true)
    }
    const onAbort=()=>{
     if(settled)return
     settled=true
     clearTimer()
     if(wakeWaiter===wake)wakeWaiter=null
     waitingForNetwork=false
     reject(new DOMException('Aborted','AbortError'))
    }
    waitingForNetwork=offlineOnly
    wakeWaiter=wake
    signal.addEventListener('abort',onAbort,{once:true})
    if(!offlineOnly){
     scheduleNext(Math.max(waitUntil,retryNotBefore),onTick,false)
    }
   })
  }
  const noteRetryAfter=(e:unknown)=>{
   if(e instanceof ApiError&&e.retryAfterMs!==undefined&&e.retryAfterMs>0){
    const until=e.retryAfterUntil!==undefined?e.retryAfterUntil:Date.now()+e.retryAfterMs
    retryNotBefore=Math.max(retryNotBefore,until)
   }
  }
  const currentRetryWaitSec=():number=>{
   const rem=retryNotBefore-Date.now()
   return rem>0?Math.max(1,Math.ceil(rem/1000)):0
  }
  const waitElapsedText=(isSessionReceiptCheck:boolean):string=>t(session
   ?(isSessionReceiptCheck
    ?'↻ 等待时间已到，可点击“核实并继续”先核对服务端完成回执（已完成则直接确认，不会重复上传）。|↻ Wait elapsed. Click "Verify & continue" to check the server completion receipt first (confirms without re-uploading if saved).|↻ 待機時間が経過しました。「確認して続行」で先に完了レシートを確認できます（保存済みなら再送信せず確定）。'
    :'↻ 等待时间已到，可点击“重试”核对服务端进度并尝试继续上传。|↻ Wait elapsed. Click Retry to check server progress and try to continue.|↻ 待機時間が経過しました。「再試行」でサーバー位置を確認し続行を試みられます。')
   :'↻ 等待时间已到，可点击“重试”。|↻ Wait elapsed. Click Retry.|↻ 待機時間が経過しました。「再試行」できます。')
  const gateRetryButton=(b:HTMLButtonElement,seq:number,onReady?:()=>void,onTick?:(remSec:number)=>void,extraButtons:HTMLButtonElement[]=[]):number=>{
   clearWaitTimer()
   const baseText=b.dataset.baseLabel||b.textContent||''
   const rem0=retryNotBefore-Date.now()
   if(rem0<=0)return 0
   const restoreLabel=()=>{if(baseText)b.textContent=baseText}
   let syncFn:(()=>void)|null=null
   const step=(fromTimer:boolean):number=>{
    if(waitTimer!==null){clearTimeout(waitTimer);waitTimer=null}
    if(!alive(seq)||running||cancelling||resolving||(fromTimer&&!b.isConnected)){
     if(syncWaitGate===syncFn)syncWaitGate=null
     restoreLabel()
     return 0
    }
    const rem=retryNotBefore-Date.now()
    if(rem<=0){
     if(syncWaitGate===syncFn)syncWaitGate=null
     b.disabled=false
     for(const eb of extraButtons)eb.disabled=false
     restoreLabel()
     if(!isOffline())sawOffline=false
     onReady?.()
     return 0
    }
    const remSec=Math.max(1,Math.ceil(rem/1000))
    b.disabled=true
    for(const eb of extraButtons)eb.disabled=true
    if(baseText)b.textContent=`${baseText} (${remSec}s)`
    if(fromTimer)onTick?.(remSec)
    const nextDelay=Math.min(rem,(rem%1000)||1000)
    waitTimer=window.setTimeout(()=>step(true),Math.max(50,nextDelay))
    return remSec
   }
   syncFn=()=>{step(true)}
   syncWaitGate=syncFn
   return step(false)
  }

  const replaceOps=(...nodes:HTMLElement[])=>{
   const hadFocus=ops.contains(document.activeElement)
   ops.replaceChildren(...nodes)
   if(hadFocus&&!tasks.classList.contains('mini')&&!document.querySelector('dialog[open]')){
    const nextFocus=ops.querySelector<HTMLElement>('button:not(:disabled)')||line
    nextFocus.focus({preventScroll:true})
   }
  }
  const setOpsDisabled=(disabled:boolean)=>{
   for(const b of ops.querySelectorAll('button'))b.disabled=disabled
  }
  const report=(v:number)=>{
   const clamped=Math.max(0,Math.min(1,Number.isFinite(v)?v:0))
   const pct=Math.floor(clamped*100)
   bar.value=clamped
   bar.setAttribute('aria-valuetext',`${pct}%`)
   if(pct>=100){
    const confirmingStr=`${t(confirmingUploadText)} · ${size(file.size)}`
    setStatus(confirmingStr,false,status.textContent===confirmingStr?'off':'polite')
   }else{
    setStatus('↑ '+pct+'% · '+size(file.size),false,'off')
   }
  }
  const cleanupTask=()=>{
   activeTasks.delete(ctl)
   removeTaskItem(line)
  }
  const dirPrefix=relSubDirs.length?relSubDirs.join('/')+'/':''
  const completeTaskUI=(info:{
   fileId:string
   fileName:string
   parentId?:string
   conflictCopy:boolean
   conflictCopyName:string
   recovered:boolean
  },showToast=true)=>{
   if(completedDone||skippedDone)return
   completedDone=true
   cancelled=false;paused=false;running=false;cancelling=false;cancelPending=false;cancelWaitingOnline=false;waitingOnline=false;onlinePrompted=false;sawOffline=false;interruptedByPageHide=false;directInFlight=false;directUncertain=false;directUncertainNeedsRefresh=false;sessionUncertain=false;inFlightMaybeCompleted=false;retryNotBefore=0
   abortPageShowProbe()
   closeActiveConfirmDlg()
   clearWaitTimer()
   clearBackoffWaiter()
   setSession('')
   const movedElsewhere=info.parentId!==undefined&&info.parentId!==targetParentId
   if(movedElsewhere)destMovedElsewhere=true
   const prefixForDisplay=movedElsewhere?'':dirPrefix
   const resolvedConflictName=info.conflictCopy
    ?(info.conflictCopyName||(info.fileName&&info.fileName!==file.name?info.fileName:''))
    :''
   const hasConfirmedName=info.conflictCopy?Boolean(resolvedConflictName):Boolean(info.fileName)
   const actualName=resolvedConflictName||info.fileName||file.name
   const displayName=prefixForDisplay+actualName
   const conflictCopyDisplayName=resolvedConflictName?prefixForDisplay+resolvedConflictName:''
   const targetGoneNewFile=!info.conflictCopy&&overwriteTargeted&&Boolean(conflictId&&info.fileId&&info.fileId!==conflictId)
   const wasOverwritten=!info.conflictCopy&&overwriteTargeted&&!targetGoneNewFile&&(Boolean(conflictId&&info.fileId&&info.fileId===conflictId)||(hasConfirmedName&&actualName.toLowerCase()===file.name.toLowerCase()))
   const wasAutoRenamed=!info.conflictCopy&&!wasOverwritten&&hasConfirmedName&&actualName!==file.name
   const nameUnconfirmed=!hasConfirmedName&&!wasOverwritten
   completedRenamed=wasAutoRenamed
   completedConflictCopy=info.conflictCopy
   completedOverwritten=wasOverwritten
   completedNameUnconfirmed=nameUnconfirmed
   delete line.dataset.taskConflictCopy
   delete line.dataset.taskRenamed
   delete line.dataset.taskOverwritten
   delete line.dataset.taskNameUnconfirmed
   if(info.conflictCopy)line.dataset.taskConflictCopy='1'
   else if(wasAutoRenamed)line.dataset.taskRenamed='1'
   else if(wasOverwritten)line.dataset.taskOverwritten='1'
   if(nameUnconfirmed)line.dataset.taskNameUnconfirmed='1'
   if(movedElsewhere||(hasConfirmedName&&actualName!==file.name)){
    line.dataset.taskName=displayName
    heading.textContent=displayName
    heading.title=displayName
   }
   const finalParentId=info.parentId!==undefined?info.parentId:targetParentId
   invalidateFolderCache(finalParentId)
   if(movedElsewhere&&info.parentId!==undefined){
    targetParentId=info.parentId
    setTaskDestination(info.parentId?t(selectedFolderFallback):t(views.files))
   }
   activeTasks.delete(ctl)
   bar.remove()
   const opsNodes:HTMLElement[]=[]
   if(info.fileId&&info.parentId!==undefined){
    const viewLabel=info.conflictCopy
     ?'查看冲突副本|View conflict copy|競合コピーを表示'
     :'查看文件|View file|ファイルを表示'
    opsNodes.push(taskBtn(viewLabel,()=>openCompletedFile(info.fileId,info.parentId,owner?.id),'outline'))
   }
   opsNodes.push(btn('×',()=>removeTaskItem(line),'icon',closeText))
   const l=lang()
   const toastDestSuffix=!dirPrefix&&finalParentId
    ?(l==='en'?` (${formatDestinationText(currentDestLabel)})`:`（${formatDestinationText(currentDestLabel)}）`)
    :''
   if(info.conflictCopy){
    const ccMsg=conflictCopyMessage(conflictCopyDisplayName)
    setStatus('! '+ccMsg)
    if(showToast)toast(ccMsg+toastDestSuffix)
   }else if(info.recovered&&wasAutoRenamed){
    const recMsg=recoveredRenamedMessage(displayName)
    setStatus('✓ '+recMsg)
    if(showToast)toast(recMsg+toastDestSuffix)
   }else if(info.recovered&&wasOverwritten){
    const recMsg=overwrittenMessage(hasConfirmedName&&actualName!==file.name?displayName:'')
    setStatus('✓ '+recMsg)
    if(showToast)toast(recMsg+toastDestSuffix)
   }else if(info.recovered){
    const recMsg=recoveredCompletedMessage(hasConfirmedName?displayName:'')
    setStatus('✓ '+recMsg)
    if(showToast)toast(recMsg+toastDestSuffix)
   }else if(nameUnconfirmed){
    setStatus('✓ '+savedNameUnconfirmedMessage(conflict==='rename'))
   }else if(targetGoneNewFile){
    setStatus('✓ '+savedNewAfterTargetGoneMessage(displayName))
   }else if(wasAutoRenamed){
    setStatus('✓ '+savedAsMessage(displayName))
   }else if(wasOverwritten){
    setStatus('✓ '+overwrittenMessage(hasConfirmedName&&actualName!==file.name?displayName:''))
   }else{
    setStatus('✓ '+t(done))
   }
   setTaskRowState(line,'done')
   replaceOps(...opsNodes)
   syncDuplicateTaskLabels()
   notifyUploadFilesAndSpaceChanged(owner?.id,info.parentId)
   const needEntryLookup=Boolean(info.fileId&&((movedElsewhere&&info.parentId)||!hasConfirmedName))
   if(needEntryLookup&&info.fileId){
    void resolveVisibleEntryMeta(info.fileId).then(entry=>{
     if(!entry||!line.isConnected||epoch!==queueEpoch||state.user!==owner)return
     if(movedElsewhere&&info.parentId){
      setTaskDestination(formatEntryLocation(entry))
     }
     if(!hasConfirmedName&&typeof entry.name==='string'&&entry.name){
      const resolvedDisp=prefixForDisplay+entry.name
      const resolvedGone=!info.conflictCopy&&overwriteTargeted&&Boolean(conflictId&&entry.id&&entry.id!==conflictId)
      const resolvedOverwritten=!info.conflictCopy&&overwriteTargeted&&!resolvedGone&&Boolean((conflictId&&entry.id===conflictId)||entry.name.toLowerCase()===file.name.toLowerCase())
      const resolvedRenamed=!info.conflictCopy&&!resolvedOverwritten&&entry.name!==file.name
      completedNameUnconfirmed=false
      completedRenamed=resolvedRenamed
      completedOverwritten=resolvedOverwritten
      delete line.dataset.taskNameUnconfirmed
      delete line.dataset.taskRenamed
      delete line.dataset.taskOverwritten
      if(resolvedRenamed)line.dataset.taskRenamed='1'
      else if(resolvedOverwritten)line.dataset.taskOverwritten='1'
      if(movedElsewhere||entry.name!==file.name){
       line.dataset.taskName=resolvedDisp
       heading.textContent=resolvedDisp
       heading.title=resolvedDisp
      }
      if(info.conflictCopy){
       setStatus('! '+conflictCopyMessage(resolvedDisp),false,'polite')
      }else if(resolvedGone){
       setStatus('✓ '+savedNewAfterTargetGoneMessage(resolvedDisp),false,'polite')
      }else if(resolvedOverwritten){
       setStatus('✓ '+overwrittenMessage(entry.name!==file.name?resolvedDisp:''),false,'polite')
      }else if(resolvedRenamed){
       setStatus('✓ '+(info.recovered?recoveredRenamedMessage(resolvedDisp):savedAsMessage(resolvedDisp)),false,'polite')
      }else{
       setStatus('✓ '+(info.recovered?recoveredCompletedMessage(resolvedDisp):t(done)),false,'polite')
      }
     }
     syncDuplicateTaskLabels()
     syncQueueSummary()
    })
   }
  }
  const completeSkippedUI=(reason:'file_conflict'|'folder_conflict'|'folder_create'='file_conflict')=>{
   if(completedDone||skippedDone||cancelled)return
   skippedDone=true
   paused=false;running=false;cancelling=false;cancelPending=false;cancelWaitingOnline=false;waitingOnline=false;onlinePrompted=false;sawOffline=false;interruptedByPageHide=false;directInFlight=false;directUncertain=false;directUncertainNeedsRefresh=false;sessionUncertain=false;inFlightMaybeCompleted=false;retryNotBefore=0
   abortPageShowProbe()
   closeActiveConfirmDlg()
   clearWaitTimer()
   clearBackoffWaiter()
   setSession('')
   activeTasks.delete(ctl)
   bar.remove()
   const text=reason==='folder_conflict'
    ?t('⊘ 已跳过（目标位置已有同名文件夹，未上传）|⊘ Skipped (a folder with the same name already exists; not uploaded)|⊘ スキップ済み（保存先に同名フォルダが存在するため未アップロード）')
    :reason==='folder_create'
     ?t('⊘ 已跳过（目标目录已存在同名项目，未创建也未上传）|⊘ Skipped (a same-name item already exists at the target folder path; not created or uploaded)|⊘ スキップ済み（保存先に同名項目が存在するため未作成・未アップロード）')
     :t('⊘ 已跳过（目标位置已有同名文件，未覆盖也未上传）|⊘ Skipped (same-name file exists; not replaced or uploaded)|⊘ スキップ済み（同名ファイルが存在するため上書きせず未アップロード）')
   setStatus(text,false,'polite',false)
   status.classList.add('taskSkipped')
   line.classList.add('isSkipped')
   setTaskRowState(line,'skipped')
   replaceOps(btn('×',()=>removeTaskItem(line),'icon',closeText))
   syncDuplicateTaskLabels()
  }

  async function alignOffset(seq:number,signal:AbortSignal):Promise<SessionProbe>{
   const probed=await probeUploadSession(session,isTus,file.size,signal,false)
   if(!alive(seq))throw new DOMException('Aborted','AbortError')
   lastOffset=probed.offset
   if(probed.completed){
    return {...probed,offset:file.size}
   }
   if(file.size>0)report(probed.offset/file.size)
   return probed
  }

  function confirmDirectUncertainReupload(seq:number,openerBtn:HTMLButtonElement){
   if(!alive(seq)||running||cancelling||cancelPending||resolving||Date.now()<retryNotBefore)return
   closeActiveConfirmDlg()
   const itemLabel=currentLabel()
   const l=lang()
   const bodyText=l==='en'
    ?`The previous upload outcome for "${itemLabel}" is still unknown, so it may already be saved in the target folder. Uploading again may create a duplicate/conflict copy or use extra space. Continue only after checking that it is not in the target folder.`
    :l==='ja'
     ?`「${itemLabel}」の先ほどのアップロード結果は依然不明で、すでに保存先フォルダに保存されている可能性があります。再アップロードすると重複・競合コピーの作成や追加の容量消費につながる場合があります。保存先フォルダに未保存であることを確認してから続行してください。`
     :`「${itemLabel}」此前的上传结果仍未知，文件可能已保存到目标目录。重新上传可能产生重复副本、冲突副本或额外占用空间；请确认目标目录中确未保存后再继续。`
   let d:HTMLDialogElement
   let openedFolder=false
   const openBtn=btn('查看目标目录|Open target folder|保存先フォルダを開く',()=>{
    openedFolder=true
    if(d.open)d.close()
    if(!alive(seq))return
    notifyUploadFilesAndSpaceChanged(owner?.id,targetParentId)
    openTargetFolder(targetParentId,owner?.id)
   },'outline')
   const cancelDlgBtn=btn('取消|Cancel|キャンセル',()=>{if(d.open)d.close()},'outline')
   const proceedBtn=btn('确认重新上传|Confirm upload again|再アップロードを確定',()=>{
    if(d.open)d.close()
    if(!alive(seq)||running||cancelling||cancelPending||resolving||Date.now()<retryNotBefore)return
    setOpsDisabled(true)
    return run()
   },'primary')
   d=modal('确认重新上传|Confirm upload again|再アップロードの確認',h('small','muted wrap',formatDestinationText(currentDestLabel)),h('p','wrap',bodyText),row(cancelDlgBtn,openBtn,proceedBtn))
   activeConfirmDlg=d
   d.dataset.customFocus='1'
   d.addEventListener('close',()=>{
    if(activeConfirmDlg===d)activeConfirmDlg=null
    if(!openedFolder&&alive(seq)&&!running&&!document.querySelector('dialog[open]')&&openerBtn.isConnected&&!openerBtn.disabled){
     openerBtn.focus({preventScroll:true})
    }
   },{once:true})
  }

  function remainingQueuedCount():number{
   let n=0
   for(let i=batchIdx+1;i<queue.length;i++){
    if(queue[i].isQueued())n++
   }
   return n
  }
  async function resolveConflictChoice(
   seq:number,
   choice:'rename'|'overwrite'|'skip',
   fromBatch=false,
   skipReason:'file_conflict'|'folder_conflict'|'folder_create'='file_conflict'
  ):Promise<void>{
   if(!alive(seq)||running||cancelling||cancelPending||resolving)return
   if((choice!=='skip'||session)&&Date.now()<retryNotBefore)return
   const oldId=uploadId()
   if(oldId&&pendingCancels.has(oldId)){toast(t(cancellingBusyText));return}
   if(session){
    resolving=true;waitingOnline=false;clearWaitTimer();setOpsDisabled(true)
    setTaskRowState(line,'cancelling')
    const delWork=deleteOrVerifyUpload(session,isTus,file.size)
    resolveDelete=delWork
    if(oldId)pendingCancels.set(oldId,delWork)
    let res:CancelUploadResult
    try{res=await delWork}
    finally{
     resolving=false
     if(resolveDelete===delWork)resolveDelete=null
     if(oldId&&pendingCancels.get(oldId)===delWork)pendingCancels.delete(oldId)
    }
    if(!alive(seq)||cancelling)return
    if(res.outcome==='completed'){
     cancelled=false;forget();setSession('');lastOffset=0
     completeTaskUI({
      fileId:res.fileId||'',
      fileName:res.fileName||'',
      parentId:res.parentId!==undefined?res.parentId:targetParentId,
      conflictCopy:Boolean(res.conflictCopy),
      conflictCopyName:res.conflictCopyName||'',
      recovered:true
     },true)
     return
    }
    if(res.outcome==='unconfirmed'){
     const rSeq=++runSeq
     if(typeof res.offset==='number'){
      lastOffset=res.offset
      if(file.size>0){
       const ratio=Math.max(0,Math.min(1,res.offset/file.size))
       bar.value=ratio
       bar.setAttribute('aria-valuetext',`${Math.floor(ratio*100)}%`)
      }
     }
     retryNotBefore=0
     noteRetryAfter(res.error)
     const waitSec=currentRetryWaitSec()
     const hasCancelWait=waitSec>0&&!(res.error instanceof ApiError&&(res.error.status===401||res.error.status===403||isNonTransient503(res.error)||res.error.status===409))&&!(res.error instanceof TypeError)
     if(choice==='skip'){
      paused=true;waitingOnline=false;cancelPending=true;onlinePrompted=false
      if(oldId)markCancelPending(oldId,{uid:owner?.id,name:file.name,size:file.size,tus:isTus})
      cancelWaitingOnline=isTransientRetryHint(res.error)||isOffline()
      sawOffline=isOffline()||res.error instanceof TypeError
      setStatus('! '+(hasCancelWait?cancelFailureText(res.error,!!res.fromConflict,waitSec):res.message),true)
      setTaskRowState(line,'cancel_pending')
      const gated=renderCancelPendingActions(
       rSeq,
       res.error,
       hasCancelWait?s=>setStatus('! '+cancelFailureText(res.error,!!res.fromConflict,s),true,'off'):undefined,
       hasCancelWait
      )
      if(hasCancelWait&&gated===0){
       setStatus(t('↻ 等待时间已到，可点击「重试取消」向服务端确认取消并核实状态。|↻ Wait elapsed. Click "Retry cancel" to confirm cancellation with the server and verify status.|↻ 待機時間が経過しました。「中止を再試行」でサーバーへ中止を確認できます。'))
      }
      return
     }
     const noOverwrite=conflictKind==='folder'||!matchVersion.trim()
     waitingOnline=isTransientRetryHint(res.error)
     sawOffline=isOffline()||res.error instanceof TypeError
     setStatus('! '+(hasCancelWait?conflictCancelWaitText(waitSec,noOverwrite):res.message),true)
     setTaskRowState(line,'error')
     const gated=renderRecoveryActions(
      rSeq,
      {kind:'conflict'},
      res.error,
      false,
      hasCancelWait?s=>setStatus('! '+conflictCancelWaitText(s,noOverwrite),true,'off'):undefined,
      hasCancelWait?()=>setStatus(conflictCancelWaitText(0,noOverwrite),false,'polite'):undefined,
      {canOverwrite:!noOverwrite}
     )
     if(hasCancelWait&&gated===0)setStatus(conflictCancelWaitText(0,noOverwrite),false,'polite')
     return
    }
    forget();setSession('');lastOffset=0
    notifyUploadSpaceChanged(owner?.id)
   }
   if(!alive(seq)||cancelling)return
   if(choice==='skip'){
    completeSkippedUI(skipReason)
    return
   }
   if(choice==='overwrite'){
    if(!matchVersion.trim()){
     setStatus('! '+t('未能确认目标文件版本号，为防止覆盖他人修改已阻止覆盖，请选择「保留两者（自动改名）」或「跳过」。|Target file version could not be confirmed; replacement was blocked to prevent overwriting concurrent edits. Choose "Keep both (auto-rename)" or "Skip".|対象ファイルのバージョンを確認できなかったため、競合上書き防止のため置き換えを中止しました。「両方残す（名前を自動で変更）」または「スキップ」を選択してください。'),true,'assertive')
     setTaskRowState(line,'error')
     renderRecoveryActions(seq,{kind:'conflict'},new ApiError(409,{code:'conflict',conflictKind,conflictId}),false,undefined,undefined,{canOverwrite:false})
     return
    }
    conflict='overwrite'
    overwriteTargeted=true
   }else{
    conflict=choice
    matchVersion=''
    overwriteTargeted=false
   }
   return run({fromBatch,autoConflictApplied:true})
  }
  function openConflictDialog(
   seq:number,
   opts:{
    canOverwrite:boolean
    folderCollision:boolean
    readOnlyTarget:boolean
    missingVersion:boolean
    fromBatchReplaceBlocked:boolean
    cachedExisting:Entry|null
    remainingInBatch:number
   }
  ):Promise<{action:'rename'|'overwrite'|'skip'|'aborted';applyAll:boolean}>{
   return new Promise(resolveChoice=>{
    if(!alive(seq)||document.querySelector('dialog[open]')){
     resolveChoice({action:'aborted',applyAll:false})
     return
    }
    closeActiveConfirmDlg()
    const l=lang()
    const dlgTitle=l==='en'
     ?`"${file.name}" already exists`
     :l==='ja'
      ?`「${file.name}」はすでに存在します`
      :`「${file.name}」已存在`
    const locLineText=dirPrefix
     ?(l==='en'?`File: ${baseName} · Destination: ${currentDestLabel}`:l==='ja'?`ファイル：${baseName} · 保存先：${currentDestLabel}`:`文件：${baseName} · 目标位置：${currentDestLabel}`)
     :formatDestinationText(currentDestLabel)
    const incomingSizeLabel=l==='en'?`Size: ${size(file.size)}`:l==='ja'?`サイズ：${size(file.size)}`:`大小：${size(file.size)}`
    const incomingModLabel=l==='en'?`Modified: ${formatLocalModified(file.lastModified)}`:l==='ja'?`更新日時：${formatLocalModified(file.lastModified)}`:`修改时间：${formatLocalModified(file.lastModified)}`
    const incomingCard=h(
     'div',
     'conflictSide',
     h('strong','',t('待上传文件|Incoming file|アップロードするファイル')),
     h('small','',incomingSizeLabel),
     h('small','',incomingModLabel)
    )
    const existingTitleEl=h('strong','',t(opts.folderCollision?'目标位置已有文件夹|Existing folder|保存先の既存フォルダ':'目标位置已有文件|Existing file|保存先の既存ファイル'))
    const existingSizeEl=h('small','')
    const existingModEl=h('small','')
    const renderExistingMeta=(entry:Entry|null,stateKind:'loaded'|'loading'|'unavailable')=>{
     if(stateKind==='loading'){
      existingSizeEl.textContent=t('正在读取已有项目大小与修改时间…|Loading existing item size and modified time…|既存項目のサイズと更新日時を読み込み中…')
      existingModEl.textContent=''
      existingModEl.hidden=true
      return
     }
     if(stateKind==='unavailable'||!entry){
      existingSizeEl.textContent=t('暂无法读取已有项目的大小与修改时间|Existing item size and modified time unavailable|既存項目のサイズと更新日時を取得できませんでした')
      existingModEl.textContent=''
      existingModEl.hidden=true
      return
     }
     const isDir=entry.kind==='folder'
     const baseExistingLabel=t(isDir?'目标位置已有文件夹|Existing folder|保存先の既存フォルダ':'目标位置已有文件|Existing file|保存先の既存ファイル')
     existingTitleEl.textContent=entry.name&&entry.name!==file.name
      ?(l==='en'?`${baseExistingLabel} "${entry.name}"`:`${baseExistingLabel}「${entry.name}」`)
      :baseExistingLabel
     existingSizeEl.textContent=isDir
      ?(l==='en'?'Type: Folder':l==='ja'?'種類：フォルダ':'类型：文件夹')
      :(l==='en'?`Size: ${size(entry.size)}`:l==='ja'?`サイズ：${size(entry.size)}`:`大小：${size(entry.size)}`)
     existingModEl.textContent=l==='en'?`Modified: ${date(entry.updatedAt)}`:l==='ja'?`更新日時：${date(entry.updatedAt)}`:`修改时间：${date(entry.updatedAt)}`
     existingModEl.hidden=false
    }
    const existingCard=h('div','conflictSide',existingTitleEl,existingSizeEl,existingModEl)
    const compareBox=h('div','conflictCompare',incomingCard,existingCard)
    const noteEl=h('small','muted wrap','')
    const scopeAndCloseNote=opts.remainingInBatch>0
     ?(opts.fromBatchReplaceBlocked
      ?t('不勾选下方复选框时仅处理当前项（本批其余文件冲突仍沿用先前的「覆盖」）；勾选后将改为按新选择处理本批其余同名冲突；直接关闭此窗口将改为跳过当前项及本批其余未决定的同名冲突。|Leave the box unchecked to handle only this item (keeping your earlier "Replace" batch choice for remaining file conflicts); check it to switch the rest of this batch; closing this dialog skips this item and any remaining undecided conflicts in this batch.|下のチェックを入れない場合はこの項目のみ処理します（残りのファイル競合には先の「置き換える」を維持）。チェックすると残りの同名競合の方針を切り替えます。ダイアログを閉じるとこの項目と残りの未決定の同名競合をスキップします。')
      :t('不勾选下方复选框时仅作用于当前项；直接关闭此窗口将跳过当前项及本批其余未决定的同名冲突。|Without checking the box below, your choice applies to this item only. Closing this dialog skips this item and any remaining undecided conflicts in this batch.|下のチェックを入れない場合はこの項目のみに適用されます。ダイアログを閉じると、この項目と本バッチの未決定の同名競合をスキップします。'))
     :t('此选择仅作用于当前项；直接关闭此窗口将跳过此文件。|This choice applies to this item only. Closing this dialog skips this file.|この選択はこの項目のみに適用されます。ダイアログを閉じるとこのファイルをスキップします。')
    const joinNote=(head:string)=>(l==='en'?`${head} ${scopeAndCloseNote}`:`${head}${scopeAndCloseNote}`)
    const syncNote=(canOverwriteNow:boolean,isFolderNow:boolean,isReadOnlyNow:boolean,isMissingVerNow:boolean,versionChangedNow=false)=>{
     if(isFolderNow){
      noteEl.textContent=joinNote(opts.fromBatchReplaceBlocked
       ?t('此项与目标位置的同名文件夹冲突，不能覆盖（先前选择的「全部覆盖」不适用于文件夹冲突），请选择「保留两者（自动改名）」或「跳过」。|This item conflicts with an existing folder and cannot be replaced ("Replace all" does not apply to folder conflicts). Choose "Keep both (auto-rename)" or "Skip".|保存先の同名フォルダと競合しているため上書きできません（先の「すべて上書き」はフォルダ競合には適用されません）。「両方残す（名前を自動で変更）」または「スキップ」を選択してください。')
       :t('目标位置已存在同名文件夹，不能覆盖，可选择「保留两者（自动改名）」或「跳过」。|A folder with the same name already exists here and cannot be replaced. Choose "Keep both (auto-rename)" or "Skip".|保存先に同名のフォルダがすでに存在するため上書きできません。「両方残す（名前を自動で変更）」または「スキップ」を選択してください。'))
     }else if(isMissingVerNow){
      noteEl.textContent=joinNote(opts.fromBatchReplaceBlocked
       ?t('未能确认目标文件当前版本号，为防覆盖他人修改，本次不能自动或手动覆盖，请选择「保留两者（自动改名）」或「跳过」。|Could not confirm the target file’s current version, so replacement is disabled to prevent overwriting concurrent edits. Choose "Keep both (auto-rename)" or "Skip".|対象ファイルの現在のバージョンを確認できなかったため、競合上書き防止のため自動・手動とも上書きできません。「両方残す（名前を自動で変更）」または「スキップ」を選択してください。')
       :t('未能确认目标文件当前版本号，为防覆盖他人修改，暂不提供「覆盖（保留旧版本）」，请选择「保留两者（自动改名）」或「跳过」。|Could not confirm the target file’s current version, so "Replace (keeps old version)" is unavailable to prevent overwriting concurrent edits. Choose "Keep both (auto-rename)" or "Skip".|対象ファイルの現在のバージョンを確認できなかったため、競合上書き防止のため「置き換える」は利用できません。「両方残す（名前を自動で変更）」または「スキップ」を選択してください。'))
     }else if(isReadOnlyNow||!canOverwriteNow){
      noteEl.textContent=joinNote(t('当前目标位置或已有项目不可覆盖，可选择「保留两者（自动改名）」或「跳过」。|The existing item cannot be replaced here. Choose "Keep both (auto-rename)" or "Skip".|既存項目は上書きできません。「両方残す（名前を自動で変更）」または「スキップ」を選択してください。'))
     }else if(versionChangedNow){
      noteEl.textContent=joinNote(t('注意：目标文件刚被其他窗口或设备更新。若选择「覆盖（保留旧版本）」，系统将按版本保护把此文件另存为冲突副本（不会覆盖对方刚保存的内容）。|Note: the existing file was just updated elsewhere. Choosing "Replace (keeps old version)" will save this upload as a conflict copy under version protection instead of overwriting those newer changes.|注意：対象ファイルは別のウィンドウや端末で更新されたばかりです。「置き換える（以前のバージョンは残ります）」を選ぶと、バージョン保護により相手の新規保存を上書きせず競合コピーとして保存されます。'))
     }else{
      noteEl.textContent=joinNote(t('选择「覆盖（保留旧版本）」时，若提交前原文件已被他人修改，系统将自动另存为冲突副本以防数据丢失。|With "Replace (keeps old version)", if the existing file changes elsewhere before saving completes, a conflict copy is saved automatically so neither version is lost.|「置き換える（以前のバージョンは残ります）」を選んだ場合、完了前に他で変更されていたときは競合コピーとして保存されます。'))
     }
    }
    let canOverwriteNow=opts.canOverwrite
    let folderNow=opts.folderCollision
    syncNote(canOverwriteNow,folderNow,opts.readOnlyTarget,opts.missingVersion)
    let applyAllCheck:HTMLInputElement|null=null
    let applyAllWrap:HTMLElement|null=null
    if(opts.remainingInBatch>0){
     applyAllCheck=h('input')
     applyAllCheck.type='checkbox'
     const applyText=opts.fromBatchReplaceBlocked
      ?(l==='en'
       ?`Switch remaining conflicts in this batch to this action (${opts.remainingInBatch} item(s) left; this batch only)`
       :l==='ja'
        ?`このバッチの残りの同名競合もこの処理へ切り替える（残り ${opts.remainingInBatch} 件・今回のみ）`
        :`同时改用此处理方式处理本批其余同名冲突（本批剩余 ${opts.remainingInBatch} 项，仅作用于本批）`)
      :(l==='en'
       ?`Apply to remaining conflicts in this batch (${opts.remainingInBatch} item(s) left; this batch only)`
       :l==='ja'
        ?`このバッチの残りの同名競合にも同じ処理を適用（残り ${opts.remainingInBatch} 件・今回のみ）`
        :`对本批其余同名冲突都这样处理（本批剩余 ${opts.remainingInBatch} 项，仅作用于本批）`)
     applyAllWrap=h('label','check',h('span','',applyText),applyAllCheck)
    }
    let d:HTMLDialogElement
    let settled=false
    let chosen:{action:'rename'|'overwrite'|'skip';applyAll:boolean}|null=null
    const pickChoice=(action:'rename'|'overwrite'|'skip')=>{
     chosen={action,applyAll:Boolean(applyAllCheck?.checked)}
     if(d.open)d.close()
    }
    const keepBothBtn=btn('保留两者（自动改名）|Keep both (auto-rename)|両方残す（名前を自動で変更）',()=>pickChoice('rename'),'primary')
    const replaceBtn=canOverwriteNow
     ?btn('覆盖（保留旧版本）|Replace (keeps old version)|置き換える（以前のバージョンは残ります）',()=>{if(canOverwriteNow)pickChoice('overwrite')},'outline')
     :null
    const skipBtn=btn('跳过|Skip|スキップ',()=>pickChoice('skip'),'outline')
    const actionNodes:HTMLElement[]=[keepBothBtn]
    if(replaceBtn)actionNodes.push(replaceBtn)
    actionNodes.push(skipBtn)
    const actionsRow=row(...actionNodes)
    actionsRow.classList.add('conflictActions')
    d=modal(
     '同名文件处理|Name conflict|同名ファイルの処理',
     h('small','muted wrap',locLineText),
     compareBox,
     noteEl,
     applyAllWrap,
     actionsRow
    )
    const dlgHeading=d.querySelector('h2')
    if(dlgHeading)dlgHeading.textContent=dlgTitle
    activeConfirmDlg=d
    keepBothBtn.focus({preventScroll:true})
    const metaCtrl=new AbortController()
    if(opts.cachedExisting){
     renderExistingMeta(opts.cachedExisting,'loaded')
    }else if(conflictId){
     renderExistingMeta(null,'loading')
     void api<Entry>(filePath(conflictId),'GET',undefined,metaCtrl.signal).then(entry=>{
      if(!d.open||!alive(seq))return
      renderExistingMeta(entry,'loaded')
      if(entry.kind==='folder'||entry.permission==='read'){
       if(entry.kind==='folder'){conflictKind='folder';folderNow=true}
       canOverwriteNow=false
       if(replaceBtn){
        const focusedReplace=document.activeElement===replaceBtn
        replaceBtn.disabled=true
        replaceBtn.hidden=true
        if(focusedReplace)keepBothBtn.focus({preventScroll:true})
       }
       syncNote(false,folderNow,entry.permission==='read',false)
      }else if(canOverwriteNow&&typeof entry.versionId==='string'&&entry.versionId.trim()!==''&&matchVersion.trim()!==''&&entry.versionId.trim()!==matchVersion.trim()){
       syncNote(true,false,false,false,true)
      }
     }).catch(()=>{
      if(!d.open||!alive(seq))return
      renderExistingMeta(null,'unavailable')
     })
    }else{
     renderExistingMeta(null,'unavailable')
    }
    d.addEventListener('close',()=>{
     metaCtrl.abort()
     if(activeConfirmDlg===d)activeConfirmDlg=null
     if(settled)return
     settled=true
     if(!alive(seq)){
      resolveChoice({action:'aborted',applyAll:false})
      return
     }
     if(chosen){
      resolveChoice(chosen)
      return
     }
     resolveChoice({action:'skip',applyAll:opts.remainingInBatch>0})
    },{once:true})
   })
  }
  async function handleFileNameConflict(
   seq:number,
   fromBatch:boolean,
   autoConflictApplied:boolean,
   cachedExisting:Entry|null,
   readOnlyTarget:boolean,
   err?:unknown
  ):Promise<void>{
   if(!alive(seq))return
   const folderCollision=conflictKind==='folder'
   const hasMatchVersion=matchVersion.trim()!==''
   const missingVersion=!folderCollision&&!readOnlyTarget&&!hasMatchVersion
   const canOverwrite=!folderCollision&&!readOnlyTarget&&hasMatchVersion
   if(fromBatch&&!autoConflictApplied&&batchConflictPolicy){
    if(batchConflictPolicy==='skip'){
     await resolveConflictChoice(seq,'skip',fromBatch,folderCollision?'folder_conflict':'file_conflict')
     return
    }
    if(batchConflictPolicy==='rename'){
     await resolveConflictChoice(seq,'rename',fromBatch)
     return
    }
    if(batchConflictPolicy==='overwrite'&&canOverwrite){
     await resolveConflictChoice(seq,'overwrite',fromBatch)
     return
    }
   }
   const conflictErr=err??new ApiError(409,{code:'conflict',conflictKind,conflictId})
   const conflictInfo=describeUploadError(conflictErr,!!session,false,0)
   const statusText=missingVersion
    ?t('目标位置已存在同名文件，但未能确认其当前版本号；为防覆盖他人修改，请选择「保留两者（自动改名）」或「跳过」（仅作用于当前项）。|A file with the same name already exists, but its current version could not be confirmed; to prevent overwriting concurrent edits, choose Keep both (auto-rename) or Skip (this item only).|同じ名前のファイルが存在しますが現在のバージョンを確認できませんでした。競合上書きを防ぐため「両方残す（名前を自動で変更）」または「スキップ」を選択してください（この項目のみ）。')
    :conflictInfo.text
   setStatus('! '+statusText,true,'assertive')
   setTaskRowState(line,'error')
   renderRecoveryActions(seq,{kind:'conflict'},conflictErr,false,undefined,undefined,{canOverwrite})
   if(!alive(seq)||document.querySelector('dialog[open]')||Date.now()<retryNotBefore)return
   const choice=await openConflictDialog(seq,{
    canOverwrite,
    folderCollision,
    readOnlyTarget,
    missingVersion,
    fromBatchReplaceBlocked:fromBatch&&batchConflictPolicy==='overwrite'&&!canOverwrite,
    cachedExisting,
    remainingInBatch:fromBatch?remainingQueuedCount():0
   })
   if(!alive(seq)||choice.action==='aborted')return
   const finalFolderCollision=conflictKind==='folder'
   const finalCanOverwrite=!finalFolderCollision&&!readOnlyTarget&&matchVersion.trim()!==''
   if(choice.applyAll&&fromBatch){
    if(choice.action==='rename'||choice.action==='skip'||(choice.action==='overwrite'&&finalCanOverwrite)){
     batchConflictPolicy=choice.action
    }
   }
   await resolveConflictChoice(seq,choice.action,fromBatch,finalFolderCollision?'folder_conflict':'file_conflict')
  }

  function renderRecoveryActions(
   seq:number,
   info:{kind:'expired'|'auth'|'capacity'|'conflict'|'folder_conflict'|'transient'|'uncertain'|'other'},
   err:unknown,
   isSessionReceiptCheck=false,
   onWaitTick?:(remSec:number)=>void,
   onWaitReady?:()=>void,
   opts?:{canOverwrite?:boolean}
  ):number{
   clearWaitTimer()
   const actions:HTMLElement[]=[]
   let gatedSec=0
   if(info.kind==='uncertain'){
    actions.push(taskBtn('查看目标目录|Open target folder|保存先フォルダを開く',()=>{
     if(!alive(seq))return
     notifyUploadFilesAndSpaceChanged(owner?.id,targetParentId)
     openTargetFolder(targetParentId,owner?.id)
    },'primary'))
   }
   const conflictBtns:HTMLButtonElement[]=[]
   let skipBtn:HTMLButtonElement|null=null
   if(info.kind==='conflict'&&!(err instanceof ApiError&&err.status===401)){
    const allowOverwrite=(opts?.canOverwrite!==undefined?opts.canOverwrite:conflictKind!=='folder')&&matchVersion.trim()!==''
    const choices:Array<['rename'|'overwrite',string,string]>=allowOverwrite
     ?[
       ['rename','保留两者（自动改名）|Keep both (auto-rename)|両方残す（名前を自動で変更）','primary'],
       ['overwrite','覆盖（保留旧版本）|Replace (keeps old version)|置き換える（以前のバージョンは残ります）','outline']
      ]
     :[['rename','保留两者（自动改名）|Keep both (auto-rename)|両方残す（名前を自動で変更）','primary']]
    for(const [k,s,cls] of choices){
     conflictBtns.push(taskBtn(s,()=>resolveConflictChoice(seq,k,false),cls))
    }
    skipBtn=taskBtn('跳过|Skip|スキップ',()=>resolveConflictChoice(seq,'skip',false,conflictKind==='folder'?'folder_conflict':'file_conflict'),'outline')
   }else if(info.kind==='folder_conflict'&&!(err instanceof ApiError&&err.status===401)){
    skipBtn=taskBtn('跳过|Skip|スキップ',()=>resolveConflictChoice(seq,'skip',false,'folder_create'),'outline')
   }
   if(conflictBtns.length)actions.push(...conflictBtns)
   if(skipBtn)actions.push(skipBtn)
   if(!(err instanceof ApiError&&err.status===401)){
    const retryLabel=isSessionReceiptCheck
     ?'核实并继续|Verify & continue|確認して続行'
     :(info.kind==='expired'||info.kind==='uncertain')
      ?'重新上传|Upload again|再アップロード'
      :retry
    const retryBtn:HTMLButtonElement=taskBtn(retryLabel,()=>{
     if(!alive(seq)||running||cancelling||cancelPending||resolving||Date.now()<retryNotBefore)return
     if(info.kind==='uncertain'&&!session){
      confirmDirectUncertainReupload(seq,retryBtn)
      return
     }
     setOpsDisabled(true)
     return run()
    },(info.kind==='uncertain'||info.kind==='conflict')?'outline':'')
    const gatedExtras=session&&skipBtn?[...conflictBtns,skipBtn]:conflictBtns
    gatedSec=gateRetryButton(retryBtn,seq,()=>{
     if(onWaitReady){
      onWaitReady()
      return
     }
     if(info.kind==='uncertain'){
      setStatus('? '+directUncertainRestoredText(true),false,'polite',true)
      return
     }
     if(info.kind!=='transient')return
     setStatus(waitElapsedText(isSessionReceiptCheck),false,'polite',isSessionReceiptCheck)
    },onWaitTick,gatedExtras)
    actions.push(retryBtn)
   }
   if(info.kind==='uncertain'&&!session){
    const dismissBtn=taskBtn('关闭记录|Dismiss|閉じる',()=>cancelTask(false),'outline')
    dismissBtn.title=t('仅关闭此队列记录，不会删除服务端可能已保存的文件。|Closes this queue entry only; does not delete any file already saved on the server.|このキュー表示のみを閉じます（サーバーに保存済みのファイルは削除されません）。')
    actions.push(dismissBtn)
   }else{
    actions.push(makeCancelBtn())
   }
   replaceOps(...actions)
   return gatedSec
  }

  function renderCancelPendingActions(seq:number,err:unknown,onWaitTick?:(remSec:number)=>void,notifyReady=true):number{
   clearWaitTimer()
   if(err instanceof ApiError&&err.status===401){
    replaceOps()
    return 0
   }
   const retryCancelBtn=taskBtn(retryCancelLabel,()=>{if(alive(seq)&&Date.now()>=retryNotBefore)return cancelTask(false)},'danger')
   const gatedSec=gateRetryButton(retryCancelBtn,seq,notifyReady?()=>{
    setStatus(t('↻ 等待时间已到，可点击「重试取消」向服务端确认取消并核实状态。|↻ Wait elapsed. Click "Retry cancel" to confirm cancellation with the server and verify status.|↻ 待機時間が経過しました。「中止を再試行」でサーバーへ中止を確認できます。'))
   }:undefined,onWaitTick)
   replaceOps(retryCancelBtn)
   return gatedSec
  }

  function cancelTask(silent=false):Promise<CancelUploadResult>{
   if(cancelPromise)return cancelPromise
   if(completedDone)return Promise.resolve({outcome:'completed',message:t(completedToastText)})
   if(skippedDone||cancelled)return Promise.resolve({outcome:'cancelled',message:''})
   if(!silent&&directInFlight&&!session){
    const uSeq=++runSeq
    abortPageShowProbe()
    closeActiveConfirmDlg()
    clearWaitTimer()
    clearBackoffWaiter()
    controller?.abort();controller=null
    running=false;paused=false;cancelling=false;directInFlight=false;inFlightMaybeCompleted=false
    waitingOnline=true;onlinePrompted=!isOffline();sawOffline=isOffline()
    directUncertain=true
    if(isOffline()){
     directUncertainNeedsRefresh=true
    }else{
     directUncertainNeedsRefresh=false
     notifyUploadFilesAndSpaceChanged(owner?.id,targetParentId)
    }
    const msg=directUncertainText('cancel')
    setStatus('? '+msg,false,'assertive',true)
    setTaskRowState(line,'uncertain')
    renderRecoveryActions(uSeq,{kind:'uncertain'},new TypeError())
    return Promise.resolve({outcome:'unconfirmed',message:msg})
   }
   const uid=uploadId()
   const work=(async():Promise<CancelUploadResult>=>{
    cancelling=true;paused=true;waitingOnline=false;cancelWaitingOnline=false;onlinePrompted=false;running=false;interruptedByPageHide=false;directInFlight=false;directUncertain=false;directUncertainNeedsRefresh=false;sessionUncertain=false;inFlightMaybeCompleted=false
    const cSeq=++runSeq
    abortPageShowProbe()
    closeActiveConfirmDlg()
    clearWaitTimer()
    clearBackoffWaiter()
    setOpsDisabled(true)
    setTaskRowState(line,'cancelling')
    controller?.abort();controller=null
    const hadSession=!!session
    let res:CancelUploadResult={outcome:'cancelled',message:''}
    if(session&&state.user===owner&&epoch===queueEpoch){
     if(uid)markCancelPending(uid,{uid:owner?.id,name:file.name,size:file.size,tus:isTus})
     setStatus('↻ '+t('正在取消并核实状态…|Cancelling and verifying…|中止して状態を確認中…'))
     res=resolveDelete?await resolveDelete:await deleteOrVerifyUpload(session,isTus,file.size)
    }
    if(epoch!==queueEpoch||state.user!==owner||!line.isConnected||cSeq!==runSeq){
     cancelling=false
     if(uid&&(res.outcome==='cancelled'||res.outcome==='completed')){
      const st=readStamp(uid)
      if(st&&(!st.uid||st.uid===owner?.id))forgetUpload(uid)
     }
     if(state.user===owner&&epoch===queueEpoch){
      if(res.outcome==='cancelled'&&hadSession)notifyUploadSpaceChanged(owner?.id)
      else if(res.outcome==='completed')notifyUploadFilesAndSpaceChanged(owner?.id,res.parentId!==undefined?res.parentId:targetParentId)
     }
     return res
    }
    if(res.outcome==='cancelled'){
     cancelled=true;cancelling=false;cancelPending=false;cancelWaitingOnline=false
     forget();setSession('');lastOffset=0
     cleanupTask()
     if(hadSession)notifyUploadSpaceChanged(owner?.id)
     return res
    }
    if(res.outcome==='completed'){
     cancelled=false;cancelling=false;cancelPending=false;cancelWaitingOnline=false
     forget();setSession('');lastOffset=0
     completeTaskUI({
      fileId:res.fileId||'',
      fileName:res.fileName||'',
      parentId:res.parentId!==undefined?res.parentId:targetParentId,
      conflictCopy:Boolean(res.conflictCopy),
      conflictCopyName:res.conflictCopyName||'',
      recovered:true
     },!silent)
     return res
    }
    cancelling=false;cancelled=false;running=false;paused=true;waitingOnline=false;cancelPending=true;onlinePrompted=false
    if(uid)markCancelPending(uid,{uid:owner?.id,name:file.name,size:file.size,tus:isTus})
    if(typeof res.offset==='number'){
     lastOffset=res.offset
     if(file.size>0){
      const ratio=Math.max(0,Math.min(1,res.offset/file.size))
      bar.value=ratio
      bar.setAttribute('aria-valuetext',`${Math.floor(ratio*100)}%`)
     }
    }
    retryNotBefore=0
    noteRetryAfter(res.error)
    const waitSec=currentRetryWaitSec()
    const hasCancelWait=waitSec>0&&!(res.error instanceof ApiError&&(res.error.status===401||res.error.status===403||isNonTransient503(res.error)||res.error.status===409))&&!(res.error instanceof TypeError)
    cancelWaitingOnline=isTransientRetryHint(res.error)||isOffline()
    sawOffline=isOffline()||res.error instanceof TypeError
    setStatus('! '+(hasCancelWait?cancelFailureText(res.error,!!res.fromConflict,waitSec):res.message),true)
    setTaskRowState(line,'cancel_pending')
    const gated=renderCancelPendingActions(
     cSeq,
     res.error,
     hasCancelWait?s=>setStatus('! '+cancelFailureText(res.error,!!res.fromConflict,s),true,'off'):undefined,
     hasCancelWait
    )
    if(hasCancelWait&&gated===0){
     setStatus(t('↻ 等待时间已到，可点击「重试取消」向服务端确认取消并核实状态。|↻ Wait elapsed. Click "Retry cancel" to confirm cancellation with the server and verify status.|↻ 待機時間が経過しました。「中止を再試行」でサーバーへ中止を確認できます。'))
    }
    return res
   })()
   cancelPromise=work
   if(uid)pendingCancels.set(uid,work)
   work.finally(()=>{
    if(cancelPromise===work)cancelPromise=null
    if(uid&&pendingCancels.get(uid)===work)pendingCancels.delete(uid)
   })
   return work
  }

  const notifyNetworkRestored=(fromOnline:boolean)=>{
   if(completedDone||skippedDone||cancelled||cancelling||resolving||!line.isConnected)return
   if(isOffline()){
    sawOffline=true
    onlinePrompted=false
    if(cancelPending)cancelWaitingOnline=true
    if(running&&wakeWaiter)wakeWaiter(false)
    else if(!running)syncWaitGate?.()
    return
   }
   if(running){
    sawOffline=false
    if(wakeWaiter)wakeWaiter(fromOnline)
    return
   }
   const networkRecovered=fromOnline||sawOffline
   syncWaitGate?.()
   if(cancelPending){
    if(!networkRecovered||!cancelWaitingOnline||onlinePrompted||Date.now()<retryNotBefore)return
    sawOffline=false
    onlinePrompted=true
    setStatus(t('↻ 网络已恢复，先前的取消尚未经服务端确认，请点击「重试取消」向服务端确认取消并核实状态。|↻ Network restored. Your previous cancellation is not confirmed by the server yet; click "Retry cancel" to confirm and verify status.|↻ ネットワークが復旧しました。先ほどの中止はまだサーバー側で確認できていません。「中止を再試行」を押して確認してください。'))
    return
   }
   if(directUncertain&&!session&&directUncertainNeedsRefresh&&!paused){
    directUncertainNeedsRefresh=false
    notifyUploadFilesAndSpaceChanged(owner?.id,targetParentId)
   }
   if(paused){
    if(Date.now()>=retryNotBefore)sawOffline=false
    return
   }
   if(!networkRecovered||!waitingOnline||onlinePrompted||Date.now()<retryNotBefore)return
   sawOffline=false
   onlinePrompted=true
   if(directUncertain&&!session){
    setStatus('? '+directUncertainRestoredText(false),false,'polite',true)
    return
   }
   if(sessionUncertain&&session){
    setStatus('? '+t('网络已恢复，正在核对服务端完成回执（已完成则直接确认，不会重复上传）…|Network restored. Checking server completion receipt (confirms without re-uploading if already saved)…|ネットワークが復旧しました。サーバーの完了レシートを確認しています（保存済みなら再送信せず確定します）…'),false,'polite',true)
    return
   }
   setStatus(t(session
    ?'↻ 网络已恢复，点击“重试”将先核对服务端进度，若会话仍有效则继续上传。|↻ Network restored. Click Retry to check server progress and continue if the session is still valid.|↻ ネットワークが復旧しました。「再試行」でサーバー位置を確認し、セッションが有効であれば続行します。'
    :'↻ 网络已恢复，可点击“重试”继续上传。|↻ Network restored. Click Retry to upload.|↻ ネットワークが復旧しました。「再試行」で続行できます。'))
  }

  const reconcileInterruptedOnRestore=()=>{
   if((!interruptedByPageHide&&!sessionUncertain)||!session||completedDone||skippedDone||cancelled||cancelling||paused||cancelPending||resolving||running||!line.isConnected||pageShowProbing||isOffline()||Date.now()<retryNotBefore)return
   const probeSeq=runSeq
   const probeSession=session
   const probeTus=isTus
   const wasSessionUncertain=sessionUncertain
   pageShowProbing=true
   const ctrl=new AbortController()
   pageShowProbeCtrl=ctrl
   void probeUploadSession(probeSession,probeTus,file.size,ctrl.signal,true).then(probed=>{
    if(pageShowProbeCtrl===ctrl){pageShowProbeCtrl=null;pageShowProbing=false}
    if(!alive(probeSeq)||running||cancelling||resolving||session!==probeSession)return
    interruptedByPageHide=false
    sessionUncertain=false
    if(probed.completed){
     forget();setSession('');lastOffset=file.size;waitingOnline=false;retryNotBefore=0
     clearWaitTimer();clearBackoffWaiter()
     completeTaskUI({
      fileId:probed.fileId,
      fileName:probed.fileName,
      parentId:probed.parentId!==undefined?probed.parentId:targetParentId,
      conflictCopy:probed.conflictCopy,
      conflictCopyName:probed.conflictCopyName,
      recovered:true
     },true)
     return
    }
    if(probed.offset>lastOffset){
     lastOffset=probed.offset
     if(file.size>0){
      const ratio=Math.max(0,Math.min(1,probed.offset/file.size))
      bar.value=ratio
      bar.setAttribute('aria-valuetext',`${Math.floor(ratio*100)}%`)
     }
    }
    if(wasSessionUncertain){
     setStatus(t('↻ 已核对服务端状态：该文件尚未完成保存，可点击“重试”从已上传进度继续，或取消本次上传。|↻ Server status verified: this file has not finished saving yet. Click Retry to resume from uploaded progress, or cancel.|↻ サーバー状態を確認しました：このファイルはまだ保存完了していません。「再試行」で続きから再開するか中止できます。'))
     setTaskRowState(line,'error')
     renderRecoveryActions(probeSeq,{kind:'transient'},new TypeError())
    }
   }).catch(e=>{
    if(pageShowProbeCtrl===ctrl){pageShowProbeCtrl=null;pageShowProbing=false}
    if(!alive(probeSeq)||running||cancelling||resolving||session!==probeSession)return
    if(e instanceof DOMException&&e.name==='AbortError')return
    if(e instanceof ApiError&&e.status===410){
     interruptedByPageHide=false;sessionUncertain=false
     forget();setSession('');lastOffset=0;waitingOnline=false;retryNotBefore=0
     const info=describeUploadError(e,false)
     setStatus('! '+info.text,true)
     setTaskRowState(line,'error')
     renderRecoveryActions(probeSeq,info,e)
     notifyUploadSpaceChanged(owner?.id)
     return
    }
    if(e instanceof ApiError&&e.status===404){
     interruptedByPageHide=false;sessionUncertain=false
     forget();setSession('');lastOffset=0;waitingOnline=false;retryNotBefore=0
     setStatus(t('⏸ 原上传会话已不在服务端（可能已在其他页面取消或已过期），可点击“重新上传”从头开始，或取消关闭此任务。|⏸ The original upload session is no longer on the server (it may have been cancelled elsewhere or expired). Click "Upload again" to start a new upload, or cancel to dismiss.|⏸ 元のアップロードセッションはサーバー上に存在しません（他で中止されたか期限切れの可能性があります）。「再アップロード」からやり直すか、中止して閉じてください。'))
     setTaskRowState(line,'error')
     renderRecoveryActions(probeSeq,{kind:'expired'},e)
     notifyUploadSpaceChanged(owner?.id)
     return
    }
    if(e instanceof ApiError&&(e.status===401||e.status===403)){
     interruptedByPageHide=false;sessionUncertain=false
     return
    }
    if(e instanceof ApiError&&e.retryAfterMs!==undefined&&e.retryAfterMs>0){
     noteRetryAfter(e)
     const waitSec=currentRetryWaitSec()
     const info=describeUploadError(e,true,wasSessionUncertain,waitSec)
     setStatus((wasSessionUncertain?'? ':'! ')+info.text,!wasSessionUncertain,'polite',wasSessionUncertain)
     const onWaitTick=info.kind==='transient'
      ?(s:number)=>{
        const next=describeUploadError(e,true,wasSessionUncertain,s)
        setStatus((wasSessionUncertain?'? ':'! ')+next.text,!wasSessionUncertain,'off',wasSessionUncertain)
       }
      :undefined
     const gated=renderRecoveryActions(probeSeq,info,e,wasSessionUncertain,onWaitTick)
     if(waitSec>0&&gated===0&&info.kind==='transient')setStatus(waitElapsedText(wasSessionUncertain),false,'polite',wasSessionUncertain)
    }
   })
  }

  const ctl:TaskControl={
   abortLocal:(removeUI:boolean)=>{
    cancelled=true;paused=true;waitingOnline=false;cancelPending=false;cancelWaitingOnline=false;onlinePrompted=false;sawOffline=false;running=false;interruptedByPageHide=false;directInFlight=false;directUncertain=false;directUncertainNeedsRefresh=false;sessionUncertain=false;inFlightMaybeCompleted=false;runSeq++
    abortPageShowProbe()
    closeActiveConfirmDlg()
    clearWaitTimer()
    clearBackoffWaiter()
    controller?.abort();controller=null
    activeTasks.delete(ctl)
    if(removeUI)removeTaskItem(line)
   },
   cancel:cancelTask,
   onOnline:()=>{notifyNetworkRestored(true);reconcileInterruptedOnRestore()},
   onOffline:()=>{
    if(completedDone||skippedDone||cancelled||!line.isConnected)return
    sawOffline=true
    onlinePrompted=false
    if(cancelPending)cancelWaitingOnline=true
    if(directUncertain&&!session)directUncertainNeedsRefresh=true
    if(running&&waitingForNetwork&&wakeWaiter)wakeWaiter(false)
   },
   onForeground:()=>{notifyNetworkRestored(false);reconcileInterruptedOnRestore()},
   onPageShow:()=>{notifyNetworkRestored(false);reconcileInterruptedOnRestore()},
   onStorageChange:()=>{
    if(!paused||sessionUncertain||!session||running||cancelling||cancelPending||resolving||completedDone||skippedDone||cancelled||!line.isConnected||epoch!==queueEpoch||state.user!==owner)return
    const remSec=currentRetryWaitSec()
    const nextText=formatPausedStatus()
    setStatus(remSec>0?nextText+' · '+pausedWaitSuffix(remSec):nextText,false,'off')
   },
   onPageHide:()=>{
    batchInterrupted=true
    abortPageShowProbe()
    if(activeConfirmDlg?.open){
     runSeq++
     closeActiveConfirmDlg()
    }
    if(completedDone||skippedDone||cancelled||cancelling||paused||cancelPending||resolving||!line.isConnected)return
    if(!running&&started){
     if(waitingOnline&&session)interruptedByPageHide=true
     return
    }
    const wasDirectInFlight=directInFlight&&!session
    const wasSessionMaybeCompleted=Boolean(session&&inFlightMaybeCompleted)
    directInFlight=false
    inFlightMaybeCompleted=false
    started=true
    const hSeq=++runSeq
    clearWaitTimer()
    clearBackoffWaiter()
    controller?.abort();controller=null;running=false
    waitingOnline=true;onlinePrompted=!isOffline();sawOffline=isOffline()
    interruptedByPageHide=!!session
    if(wasDirectInFlight){
     directUncertain=true
     directUncertainNeedsRefresh=true
     setStatus('? '+directUncertainText('pagehide'),false,'assertive',true)
     setTaskRowState(line,'uncertain')
     renderRecoveryActions(hSeq,{kind:'uncertain'},new TypeError())
     return
    }
    if(wasSessionMaybeCompleted){
     sessionUncertain=true
     setStatus('? '+t('离开页面时中断了最后一段确认，文件可能已保存。返回后将先核对完成回执，或点击“核实并继续”确认（已完成则直接确认，不重复上传），也可取消。|Leaving the page interrupted final confirmation, so the file may already be saved. On return, click "Verify & continue" to check the completion receipt first without re-uploading, or cancel.|ページ離脱により最終確認が中断され、ファイルは保存済みの可能性があります。「確認して続行」で先に完了レシートを確認（保存済みなら再送信せず確定）するか中止できます。'),false,'assertive',true)
     setTaskRowState(line,'uncertain')
     renderRecoveryActions(hSeq,{kind:'transient'},new TypeError(),true)
     return
    }
    setStatus(t(session
     ?'⏸ 离开页面时已中断当前上传；返回后点击“重试”将先核对服务端进度再继续，也可取消。|⏸ Upload interrupted when leaving the page. Click Retry to check server progress and continue, or cancel.|⏸ ページを離れたためアップロードを中断しました。「再試行」でサーバー位置を確認して続行するか、中止してください。'
     :'⏸ 离开页面时已中断当前上传，返回后可点击“重试”或取消。|⏸ Upload interrupted when leaving the page. Click Retry or cancel.|⏸ ページを離れたためアップロードを中断しました。「再試行」または中止できます。'))
    setTaskRowState(line,'paused')
    renderRecoveryActions(hSeq,{kind:'transient'},new TypeError())
   },
   sessionId:uploadId,
   canReopenResume:()=>Boolean(session&&canResumeFileAfterLeave(uploadId(),owner?.id||'',file)),
   state:()=>((line.dataset.taskState||'queued') as TaskRowState),
   label:currentLabel,
   abandonCancelAndResume:()=>{
    if(!cancelPending||cancelling||running||completedDone||skippedDone||cancelled||!line.isConnected||epoch!==queueEpoch||state.user!==owner)return
    const uid=uploadId()
    cancelPending=false;cancelWaitingOnline=false;paused=true
    if(uid){
     clearCancelPending(uid)
     if(!canResumeFileAfterLeave(uid,owner?.id||'',file))saveStamp(uid,file,isTus)
    }
    clearWaitTimer()
    const aSeq=++runSeq
    if(Date.now()>=retryNotBefore){
     void run()
     return
    }
    const pausedRatio=file.size>0?Math.max(0,Math.min(1,lastOffset/file.size)):0
    bar.value=pausedRatio
    bar.setAttribute('aria-valuetext',`${Math.floor(pausedRatio*100)}%`)
    const resumeBtn=taskBtn('继续|Resume|再開',()=>{if(alive(aSeq)&&Date.now()>=retryNotBefore)return run()})
    const gatedSec=gateRetryButton(resumeBtn,aSeq,()=>setStatus(formatPausedStatus()),s=>setStatus(formatPausedStatus()+' · '+pausedWaitSuffix(s),false,'off'))
    const pausedText=formatPausedStatus()
    setStatus(gatedSec>0?pausedText+' · '+pausedWaitSuffix(gatedSec):pausedText)
    setTaskRowState(line,'paused')
    replaceOps(resumeBtn,makeCancelBtn())
   },
   verifyWithServer:async(sig?:AbortSignal):Promise<'completed'|'active'|'gone'|'unconfirmed'|'skipped'>=>{
    if(completedDone||skippedDone||cancelled||running||cancelling||resolving||!session||!line.isConnected||epoch!==queueEpoch||state.user!==owner)return 'skipped'
    const vSeq=runSeq
    const vSession=session
    const vTus=isTus
    const vUid=uploadId()
    const wasCancelPending=cancelPending
    try{
     const probed=await probeUploadSession(vSession,vTus,file.size,sig,true)
     if(sig?.aborted||vSeq!==runSeq||running||cancelling||resolving||completedDone||cancelled||session!==vSession||!line.isConnected||epoch!==queueEpoch||state.user!==owner)return 'skipped'
     if(probed.completed){
      forget();setSession('');lastOffset=file.size;waitingOnline=false;cancelPending=false;cancelWaitingOnline=false;retryNotBefore=0
      clearWaitTimer();clearBackoffWaiter()
      completeTaskUI({
       fileId:probed.fileId,
       fileName:probed.fileName,
       parentId:probed.parentId!==undefined?probed.parentId:targetParentId,
       conflictCopy:probed.conflictCopy,
       conflictCopyName:probed.conflictCopyName,
       recovered:true
      },false)
      return 'completed'
     }
     if(probed.offset>lastOffset){
      lastOffset=probed.offset
      if(file.size>0){
       const ratio=Math.max(0,Math.min(1,probed.offset/file.size))
       bar.value=ratio
       bar.setAttribute('aria-valuetext',`${Math.floor(ratio*100)}%`)
      }
     }
     return 'active'
    }catch(e){
     if(e instanceof DOMException&&e.name==='AbortError')throw e
     if(sig?.aborted||vSeq!==runSeq||running||cancelling||resolving||completedDone||cancelled||session!==vSession||!line.isConnected||epoch!==queueEpoch||state.user!==owner)return 'skipped'
     if(e instanceof ApiError&&(e.status===410||e.status===404)){
      forget();setSession('');lastOffset=0;waitingOnline=false;retryNotBefore=0
      clearWaitTimer();clearBackoffWaiter()
      if(wasCancelPending){
       cancelled=true;cancelPending=false;cancelWaitingOnline=false
       cleanupTask()
       if(vUid)notifyUploadSpaceChanged(owner?.id)
       return 'gone'
      }
      sessionUncertain=false;interruptedByPageHide=false;paused=false
      const expiredText=e.status===410
       ?describeUploadError(e,false).text
       :t('⏸ 原上传会话已不在服务端（可能已在其他页面取消或已过期），可点击“重新上传”从头开始，或取消关闭此任务。|⏸ The original upload session is no longer on the server (it may have been cancelled elsewhere or expired). Click "Upload again" to start a new upload, or cancel to dismiss.|⏸ 元のアップロードセッションはサーバー上に存在しません（他で中止されたか期限切れの可能性があります）。「再アップロード」からやり直すか、中止して閉じてください。')
      setStatus(e.status===410?'! '+expiredText:expiredText,e.status===410)
      setTaskRowState(line,'error')
      renderRecoveryActions(vSeq,{kind:'expired'},e)
      notifyUploadSpaceChanged(owner?.id)
      return 'gone'
     }
     return 'unconfirmed'
    }
   },
   focus:()=>line.focus()
  }
  activeTasks.add(ctl)

  const makeCancelBtn=()=>taskBtn('取消|Cancel|キャンセル',()=>cancelTask(false))
  replaceOps(makeCancelBtn())

  async function run(opts?:{fromBatch?:boolean;autoConflictApplied?:boolean}){
   const fromBatch=Boolean(opts?.fromBatch)
   const autoConflictApplied=Boolean(opts?.autoConflictApplied)
   if(completedDone||skippedDone||running||cancelling||cancelPending||resolving||cancelled||epoch!==queueEpoch||state.user!==owner||!line.isConnected||Date.now()<retryNotBefore)return
   started=true
   interruptedByPageHide=false
   abortPageShowProbe()
   closeActiveConfirmDlg()
   clearWaitTimer()
   clearBackoffWaiter()
   running=true;paused=false;waitingOnline=false;onlinePrompted=false;sawOffline=false;directInFlight=false;directUncertain=false;directUncertainNeedsRefresh=false;sessionUncertain=false;inFlightMaybeCompleted=false
   setTaskRowState(line,'uploading')
   const seq=++runSeq
   controller=new AbortController()
   const signal=controller.signal
   const pauseBtn=taskBtn('暂停|Pause|一時停止',()=>{
    if(!running||!alive(seq)||cancelling||resolving)return
    const wasDirectInFlight=directInFlight&&!session
    const wasSessionMaybeCompleted=Boolean(session&&inFlightMaybeCompleted)
    const pauseSeq=++runSeq
    clearWaitTimer()
    clearBackoffWaiter()
    controller?.abort();controller=null;running=false
    directInFlight=false
    inFlightMaybeCompleted=false
    if(wasDirectInFlight){
     paused=false;waitingOnline=true;onlinePrompted=!isOffline();sawOffline=isOffline()
     directUncertain=true
     if(isOffline()){
      directUncertainNeedsRefresh=true
     }else{
      directUncertainNeedsRefresh=false
      notifyUploadFilesAndSpaceChanged(owner?.id,targetParentId)
     }
     setStatus('? '+directUncertainText('pause'),false,'assertive',true)
     setTaskRowState(line,'uncertain')
     renderRecoveryActions(pauseSeq,{kind:'uncertain'},new TypeError())
     return
    }
    paused=true;waitingOnline=false;onlinePrompted=false;directUncertain=false
    const pausedRatio=file.size>0?Math.max(0,Math.min(1,lastOffset/file.size)):0
    bar.value=pausedRatio
    bar.setAttribute('aria-valuetext',`${Math.floor(pausedRatio*100)}%`)
    if(wasSessionMaybeCompleted){
     sessionUncertain=true
     const pausedUncertainText='? '+t('已暂停，但最后一段已发出，服务端结果尚未确认（文件可能已保存）。点击“核实并继续”将先核对完成回执（已完成则直接确认，不重复上传），也可取消本次上传。|Paused, but the final part was already sent and the server outcome is unconfirmed (the file may already be saved). Click "Verify & continue" to check the completion receipt first without re-uploading, or cancel.|一時停止しましたが、最終パートはすでに送信済みでサーバー結果が未確認です（保存済みの可能性があります）。「確認して続行」で先に完了レシートを確認（保存済みなら再送信せず確定）するか中止できます。')
     const verifyResumeBtn=taskBtn('核实并继续|Verify & continue|確認して続行',()=>{if(alive(pauseSeq)&&Date.now()>=retryNotBefore)return run()})
     const gatedSec=gateRetryButton(
      verifyResumeBtn,
      pauseSeq,
      ()=>setStatus(pausedUncertainText,false,'polite',true),
      s=>setStatus(pausedUncertainText+' · '+pausedWaitSuffix(s),false,'off',true)
     )
     setStatus(gatedSec>0?pausedUncertainText+' · '+pausedWaitSuffix(gatedSec):pausedUncertainText,false,'assertive',true)
     setTaskRowState(line,'uncertain')
     replaceOps(verifyResumeBtn,makeCancelBtn())
     return
    }
    const curSid=uploadId()
    if(curSid&&!canResumeFileAfterLeave(curSid,owner?.id||'',file)){
     saveStamp(curSid,file,isTus)
    }
    const resumeBtn=taskBtn('继续|Resume|再開',()=>{if(alive(pauseSeq)&&Date.now()>=retryNotBefore)return run()})
    const gatedSec=gateRetryButton(resumeBtn,pauseSeq,()=>setStatus(formatPausedStatus()),s=>setStatus(formatPausedStatus()+' · '+pausedWaitSuffix(s),false,'off'))
    const pausedText=formatPausedStatus()
    setStatus(gatedSec>0?pausedText+' · '+pausedWaitSuffix(gatedSec):pausedText)
    setTaskRowState(line,'paused')
    replaceOps(resumeBtn,makeCancelBtn())
   })
   let invalidNameErr=''
   for(const seg of relSubDirs){
    const segErr=validateEntryName(seg,{preserveWhitespace:true})
    if(segErr){
     const l=lang()
     invalidNameErr=l==='en'
      ?`Folder name "${seg}" is invalid: ${segErr} Rename it locally before uploading.`
      :l==='ja'
      ?`フォルダ名「${seg}」が無効です：${segErr} 端末側で名前を変更してから再アップロードしてください。`
      :`文件夹名称「${seg}」不符合规则：${segErr}请在本地重命名后再上传。`
     break
    }
   }
   if(!invalidNameErr){
    const fileErr=validateEntryName(file.name,{preserveWhitespace:true})
    if(fileErr){
     const l=lang()
     invalidNameErr=l==='en'
      ?`Invalid file name: ${fileErr} Rename the file locally before uploading.`
      :l==='ja'
      ?`ファイル名が無効です：${fileErr} 端末側で名前を変更してから再アップロードしてください。`
      :`文件名不符合规则：${fileErr}请在本地重命名后再上传。`
    }
   }
   if(invalidNameErr){
    running=false;controller=null;waitingOnline=false;onlinePrompted=false;directUncertain=false
    setStatus('! '+invalidNameErr,true)
    setTaskRowState(line,'error')
    replaceOps(makeCancelBtn())
    return
   }
   replaceOps(pauseBtn,makeCancelBtn())
   let maybeCompleted=false
   const setMaybeCompleted=(v:boolean)=>{maybeCompleted=v;inFlightMaybeCompleted=v}
   let directSent=false
   let sessionRequested=false
   try{
    const parentId=await resolve(relSubDirs,fromBatch)
    if(!alive(seq))return
    targetParentId=parentId
    if(fromBatch&&!conflict&&!session&&!resumeId&&batchConflictPolicy){
     if(batchConflictPolicy==='rename'){
      conflict='rename';matchVersion='';overwriteTargeted=false
     }else if(batchConflictPolicy==='skip'){
      const existing=await lookupExistingInFolder(parentId,file.name,signal)
      if(!alive(seq))return
      if(existing){
       running=false;controller=null;retryNotBefore=0
       clearWaitTimer();clearBackoffWaiter()
       completeSkippedUI(existing.kind==='folder'?'folder_conflict':'file_conflict')
       return
      }
     }else if(batchConflictPolicy==='overwrite'){
      const existing=await lookupExistingInFolder(parentId,file.name,signal)
      if(!alive(seq))return
      if(existing){
       conflictId=existing.id
       conflictKind=existing.kind
       if(existing.kind==='folder'||existing.permission==='read'){
        running=false;controller=null;retryNotBefore=0;matchVersion='';overwriteTargeted=false
        clearWaitTimer();clearBackoffWaiter()
        await handleFileNameConflict(seq,fromBatch,true,existing,existing.permission==='read')
        return
       }
       const existingVer=typeof existing.versionId==='string'?existing.versionId.trim():''
       if(existingVer){
        conflict='overwrite'
        matchVersion=existingVer
        overwriteTargeted=true
       }else{
        conflict=''
        matchVersion=''
        overwriteTargeted=false
       }
      }
     }
    }
    let savedFileId=''
    let savedFileName=''
    let savedParentId:string|undefined=parentId
    let conflictCopy=false
    let conflictCopyName=''
    let recoveredFromReceipt=false
    const applyConflictCopy=(flag:boolean,savedName:string)=>{
     if(flag){
      conflictCopy=true
      if(savedName)conflictCopyName=savedName
     }
    }
    const applyCompletedMeta=(meta:{fileId?:string;fileName?:string;parentId?:string;conflictCopy?:boolean;conflictCopyName?:string;recovered?:boolean})=>{
     if(meta.fileId)savedFileId=meta.fileId
     if(meta.fileName)savedFileName=meta.fileName
     if(meta.parentId!==undefined)savedParentId=meta.parentId
     if(meta.conflictCopy)applyConflictCopy(true,meta.conflictCopyName||meta.fileName||'')
     if(meta.recovered)recoveredFromReceipt=true
    }
    const applyProbeCompleted=(probed:SessionProbe,recovered:boolean)=>{
     applyCompletedMeta({
      fileId:probed.fileId,
      fileName:probed.fileName,
      parentId:probed.parentId,
      conflictCopy:probed.conflictCopy,
      conflictCopyName:probed.conflictCopyName,
      recovered
     })
    }
    if(!session&&file.size<=smallLimit){
     if(isOffline())throw new TypeError()
     directSent=true
     directInFlight=true
     let uploaded:Entry
     const activeMatch=conflict==='overwrite'?matchVersion.trim():''
     const effectiveConflict=(conflict==='overwrite'&&!activeMatch)?'':conflict
     try{
      uploaded=await multipart(file,parentId,effectiveConflict,v=>{if(alive(seq))report(v)},signal,activeMatch)
     }finally{
      if(seq===runSeq)directInFlight=false
     }
     if(!alive(seq)){
      if(uploaded?.id&&state.user===owner&&epoch===queueEpoch){
       const doneParent=typeof uploaded.parentId==='string'?uploaded.parentId:parentId
       invalidateFolderCache(doneParent)
       notifyUploadFilesAndSpaceChanged(owner?.id,doneParent)
      }
      return
     }
     applyCompletedMeta({
      fileId:typeof uploaded?.id==='string'?uploaded.id:'',
      fileName:typeof uploaded?.name==='string'?uploaded.name:'',
      parentId:typeof uploaded?.parentId==='string'?uploaded.parentId:parentId,
      conflictCopy:Boolean(uploaded?.conflictCopy),
      conflictCopyName:uploaded?.conflictCopy&&typeof uploaded?.name==='string'?uploaded.name:''
     })
    }else{
     let offset=0,completed=false
     if(!session){
      isTus=true
      const activeMatch=conflict==='overwrite'?matchVersion.trim():''
      const effectiveConflict=(conflict==='overwrite'&&!activeMatch)?'':conflict
      const meta=encodeMeta({parentId,filename:file.name,...(effectiveConflict?{conflict:effectiveConflict}:{}),...(activeMatch?{ifMatch:activeMatch}:{})})
      const createHeaders:Record<string,string>={'Tus-Resumable':'1.0.0','Upload-Length':String(file.size),'Upload-Metadata':meta}
      if(activeMatch)createHeaders['If-Match']='"'+activeMatch+'"'
      const r=await response('/api/upload/tus','POST',undefined,createHeaders,signal)
      const data=await r.json().catch(()=>({})) as Data
      const loc=r.headers.get('Location')?.split('/').pop()||''
      const createdId=String(data.id||(loc?decodeURIComponent(loc):''))
      const createdFileId=(r.headers.get('Upload-File-Id')||'').trim()
      const rawOff=r.headers.get('Upload-Offset')
      const createdOffset=rawOff!==null?parseOffset(r,file.size):Number(data.offset??0)
      if(seq!==runSeq||completedDone||cancelled||cancelling||cancelPending||epoch!==queueEpoch||state.user!==owner||!line.isConnected){
       const keepForInactive=runSeq===seq+1&&!completedDone&&!cancelled&&!cancelling&&!cancelPending&&!running&&(paused||waitingOnline)&&!session&&epoch===queueEpoch&&state.user===owner&&line.isConnected
       if(keepForInactive&&createdId){
        if(createdOffset===file.size&&createdFileId){
         const cc=readConflictCopyFromResponse(r)
         completeTaskUI({
          fileId:createdFileId,
          fileName:readHeaderEncodedName(r,'Upload-File-Name')||cc.conflictCopyName,
          parentId,
          conflictCopy:cc.conflictCopy,
          conflictCopyName:cc.conflictCopyName,
          recovered:false
         },true)
        }else{
         saveStamp(createdId,file,true)
         lastOffset=createdOffset
         setSession(sessionPath(createdId,true))
         if(paused&&!sessionUncertain){
          const remSec=currentRetryWaitSec()
          const pausedText=formatPausedStatus()
          setStatus(remSec>0?pausedText+' · '+pausedWaitSuffix(remSec):pausedText,false,'off')
         }
         if(waitingOnline&&!paused)interruptedByPageHide=true
         notifyUploadSpaceChanged(owner?.id)
        }
        return
       }
       if(createdId&&state.user===owner&&epoch===queueEpoch){
        if(createdOffset===file.size&&createdFileId){
         invalidateFolderCache(parentId)
         notifyUploadFilesAndSpaceChanged(owner?.id,parentId)
        }else{
         saveStamp(createdId,file,true)
         markCancelPending(createdId,{uid:owner?.id,name:file.name,size:file.size,tus:true})
         void cancelUploadSession({id:createdId,tus:true,size:file.size,name:file.name,silent:false})
        }
       }
       return
      }
      if(!createdId)throw Error(t('无法创建上传会话|Failed to start upload|アップロードを開始できません'))
      saveStamp(createdId,file,true)
      offset=createdOffset
      lastOffset=offset
      setSession(sessionPath(createdId,true))
      if(offset===file.size&&createdFileId){
       completed=true
       const cc=readConflictCopyFromResponse(r)
       applyCompletedMeta({
        fileId:createdFileId,
        fileName:readHeaderEncodedName(r,'Upload-File-Name')||cc.conflictCopyName,
        parentId,
        conflictCopy:cc.conflictCopy,
        conflictCopyName:cc.conflictCopyName
       })
      }else{
       notifyUploadSpaceChanged(owner?.id)
      }
     }else{
      sessionRequested=true
      setStatus('↻ '+t('正在核对服务端进度…|Checking server offset…|サーバー位置を確認中…'))
      const synced=await alignOffset(seq,signal)
      if(!alive(seq))return
      offset=synced.offset;completed=synced.completed
      if(synced.completed){
       applyProbeCompleted(synced,true)
      }
     }
     let retries=0
     let needAlign=false
     while(!completed&&offset<file.size&&alive(seq)){
      if(needAlign){
       try{
        setStatus('↻ '+t('正在核对服务端进度…|Checking server offset…|サーバー位置を確認中…'))
        const synced=await alignOffset(seq,signal)
        if(!alive(seq))return
        retryNotBefore=0
        offset=synced.offset;completed=synced.completed
        if(synced.completed){
         applyProbeCompleted(synced,true)
        }else{
         setMaybeCompleted(false)
        }
        needAlign=false
        if(completed||offset>=file.size)break
       }catch(headErr){
        if(!alive(seq))return
        noteRetryAfter(headErr)
        if(isAutoRetryableError(headErr)){
         if(isOffline()){
          setStatus(t(offlineWaitText))
          setTaskRowState(line,'waiting')
          await waitBackoff(0,signal,true,undefined,s=>setStatus(offlineResumeWaitText(s),false,'off'))
          if(!alive(seq))return
          setTaskRowState(line,'uploading')
          continue
         }
         if(retries<maxRetries){
          const wait=retryWaitMs(headErr,retries,retryNotBefore)
          retries++
          const stepNo=retries
          setStatus(waitRetryText(Math.max(1,Math.ceil(wait/1000)),stepNo,headErr))
          setTaskRowState(line,'waiting')
          await waitBackoff(wait,signal,false,s=>setStatus(waitRetryText(s,stepNo,headErr),false,'off'))
          if(!alive(seq))return
          if(isOffline()){
           setStatus(t(offlineWaitText))
           setTaskRowState(line,'waiting')
           await waitBackoff(0,signal,true,undefined,s=>setStatus(offlineResumeWaitText(s),false,'off'))
           if(!alive(seq))return
          }
          setTaskRowState(line,'uploading')
          continue
         }
        }
        throw headErr
       }
      }
      const end=Math.min(offset+chunkSize,file.size)
      const chunk=file.slice(offset,end)
      const checksum=isTus?await sha1Header(chunk):{}
      if(!alive(seq))return
      const isFinalAutoComplete=isTus&&end===file.size
      setMaybeCompleted(isFinalAutoComplete)
      try{
       sessionRequested=true
       const r=await response(session,'PATCH',chunk,{...tusHeader(),'Upload-Offset':String(offset),'Content-Type':'application/offset+octet-stream',...checksum},signal)
       if(!alive(seq))return
       setMaybeCompleted(false)
       retries=0;retryNotBefore=0
       const position=parseOffset(r,file.size)
       if(position!==end)throw Error(t('上传位置不一致，请重试|Upload offset mismatch. Retry.|転送位置が一致しません'))
       offset=position;lastOffset=offset;report(offset/file.size)
       const doneFileId=(r.headers.get('Upload-File-Id')||'').trim()
       if(offset===file.size&&doneFileId){
        completed=true
        const cc=readConflictCopyFromResponse(r)
        applyCompletedMeta({
         fileId:doneFileId,
         fileName:readHeaderEncodedName(r,'Upload-File-Name')||cc.conflictCopyName,
         parentId,
         conflictCopy:cc.conflictCopy,
         conflictCopyName:cc.conflictCopyName
        })
       }
      }catch(err){
       if(!alive(seq))return
       noteRetryAfter(err)
       if(err instanceof ApiError&&err.status===409){
        if((typeof err.data?.conflictKind==='string'&&err.data.conflictKind)||(typeof err.data?.conflictId==='string'&&err.data.conflictId)){
         setMaybeCompleted(false)
         throw err
        }
        const synced=await alignOffset(seq,signal)
        if(!alive(seq))return
        if(synced.completed){
         offset=file.size;completed=true;setMaybeCompleted(false)
         applyProbeCompleted(synced,true)
         break
        }
        setMaybeCompleted(false)
        if(synced.offset!==offset){offset=synced.offset;continue}
        if(end<file.size&&retries<maxRetries){
         const wait=retryWaitMs(err,retries,retryNotBefore)
         retries++
         const stepNo=retries
         setStatus(waitRetryText(Math.max(1,Math.ceil(wait/1000)),stepNo,err))
         setTaskRowState(line,'waiting')
         await waitBackoff(wait,signal,false,s=>setStatus(waitRetryText(s,stepNo,err),false,'off'))
         if(!alive(seq))return
         if(isOffline()){
          setStatus(t(offlineWaitText))
          setTaskRowState(line,'waiting')
          await waitBackoff(0,signal,true,undefined,s=>setStatus(offlineResumeWaitText(s),false,'off'))
          if(!alive(seq))return
         }
         setTaskRowState(line,'uploading')
         needAlign=true
         continue
        }
        throw err
       }
       if(isFinalAutoComplete&&isUncertainOutcome(err)&&!isOffline()&&Date.now()>=retryNotBefore){
        try{
         setStatus('↻ '+t('正在核对服务端完成回执…|Checking server completion receipt…|サーバーの完了レシートを確認中…'))
         const synced=await alignOffset(seq,signal)
         if(!alive(seq))return
         if(synced.completed){
          offset=file.size;completed=true;setMaybeCompleted(false)
          applyProbeCompleted(synced,true)
          break
         }
         setMaybeCompleted(false)
         if(synced.offset!==offset){offset=synced.offset}
        }catch(probeErr){
         if(!alive(seq))return
         noteRetryAfter(probeErr)
         if(probeErr instanceof ApiError&&(probeErr.status===410||probeErr.status===401||probeErr.status===403||isNonTransient503(probeErr))){
          setMaybeCompleted(false)
          throw probeErr
         }
        }
       }
       if(isAutoRetryableError(err)){
        if(isOffline()){
         setStatus(t(offlineWaitText))
         setTaskRowState(line,'waiting')
         await waitBackoff(0,signal,true,undefined,s=>setStatus(offlineResumeWaitText(s),false,'off'))
         if(!alive(seq))return
         setTaskRowState(line,'uploading')
         needAlign=true
         continue
        }
        if(retries<maxRetries){
         const wait=retryWaitMs(err,retries,retryNotBefore)
         retries++
         const stepNo=retries
         setStatus(waitRetryText(Math.max(1,Math.ceil(wait/1000)),stepNo,err))
         setTaskRowState(line,'waiting')
         await waitBackoff(wait,signal,false,s=>setStatus(waitRetryText(s,stepNo,err),false,'off'))
         if(!alive(seq))return
         if(isOffline()){
          setStatus(t(offlineWaitText))
          setTaskRowState(line,'waiting')
          await waitBackoff(0,signal,true,undefined,s=>setStatus(offlineResumeWaitText(s),false,'off'))
          if(!alive(seq))return
         }
         setTaskRowState(line,'uploading')
         needAlign=true
         continue
        }
       }
       throw err
      }
     }
     if(!alive(seq))return
     if(!completed){
      setMaybeCompleted(true)
      bar.value=1
      bar.setAttribute('aria-valuetext','100%')
      setStatus(`${t(confirmingUploadText)} · ${size(file.size)}`,false,'polite')
      try{
       sessionRequested=true
       const compRes=await response(session+'/complete','POST',{},tusHeader(),signal)
       if(!alive(seq))return
       const hdrCC=readConflictCopyFromResponse(compRes)
       const hdrFileId=(compRes.headers.get('Upload-File-Id')||'').trim()
       const hdrFileName=readHeaderEncodedName(compRes,'Upload-File-Name')
       const compData=await compRes.json().catch(()=>null) as Data|null
       if(!alive(seq))return
       const resolvedFileId=(typeof compData?.id==='string'?compData.id.trim():'')||hdrFileId
       if(!resolvedFileId){
        throw new ApiError(compRes.status,{})
       }
       setMaybeCompleted(false)
       applyCompletedMeta({
        fileId:resolvedFileId,
        fileName:(typeof compData?.name==='string'?compData.name:'')||hdrFileName,
        parentId:typeof compData?.parentId==='string'?compData.parentId:parentId,
        conflictCopy:Boolean(compData?.conflictCopy||hdrCC.conflictCopy),
        conflictCopyName:(compData?.conflictCopy&&typeof compData?.name==='string'?compData.name:'')||hdrCC.conflictCopyName
       })
      }catch(compErr){
       if(!alive(seq))return
       noteRetryAfter(compErr)
       const isDefiniteNameConflict=compErr instanceof ApiError&&compErr.status===409&&((typeof compErr.data?.conflictKind==='string'&&compErr.data.conflictKind!=='' )||(typeof compErr.data?.conflictId==='string'&&compErr.data.conflictId!==''))
       const canProbeReceipt=!isDefiniteNameConflict&&(isUncertainOutcome(compErr)||(compErr instanceof ApiError&&compErr.status===409))&&!isOffline()&&Date.now()>=retryNotBefore
       if(canProbeReceipt){
        try{
         setStatus('↻ '+t('正在核对服务端完成回执…|Checking server completion receipt…|サーバーの完了レシートを確認中…'))
         const synced=await alignOffset(seq,signal)
         if(!alive(seq))return
         if(synced.completed){
          completed=true;setMaybeCompleted(false)
          applyProbeCompleted(synced,true)
         }else{
          setMaybeCompleted(false)
          throw compErr
         }
        }catch(headErr){
         if(!alive(seq))return
         noteRetryAfter(headErr)
         if(headErr instanceof ApiError&&(headErr.status===410||headErr.status===401||headErr.status===403||isNonTransient503(headErr))){
          setMaybeCompleted(false)
          throw headErr
         }
         throw compErr
        }
       }else throw compErr
      }
     }
     if(!alive(seq))return
     forget()
    }
    if(!alive(seq))return
    running=false;controller=null;retryNotBefore=0
    clearWaitTimer()
    clearBackoffWaiter()
    completeTaskUI({
     fileId:savedFileId,
     fileName:savedFileName,
     parentId:savedParentId,
     conflictCopy,
     conflictCopyName,
     recovered:recoveredFromReceipt
    },true)
   }catch(e){
    if(seq===runSeq){running=false;controller=null;inFlightMaybeCompleted=false;clearBackoffWaiter()}
    if(!alive(seq))return
    noteRetryAfter(e)
    if(e instanceof ApiError&&e.status===409){
     const cv=typeof e.data?.conflictVersionId==='string'?e.data.conflictVersionId.trim():''
     const ck=typeof e.data?.conflictKind==='string'?e.data.conflictKind:''
     const cid=typeof e.data?.conflictId==='string'?e.data.conflictId:''
     if(ck||cid||!session){
      matchVersion=cv
      conflictKind=ck
      conflictId=cid
      directUncertain=false
      directUncertainNeedsRefresh=false
      waitingOnline=false
      onlinePrompted=false
      sawOffline=false
      sessionUncertain=false
      await handleFileNameConflict(seq,fromBatch,autoConflictApplied,null,false,e)
      return
     }
     if(cv)matchVersion=cv
     if(ck)conflictKind=ck
     if(cid)conflictId=cid
    }
    if(e instanceof ApiError&&e.status===410){
     const hadSess=!!session
     forget();setSession('');lastOffset=0;retryNotBefore=0
     if(hadSess)notifyUploadSpaceChanged(owner?.id)
    }
    if(session&&sessionRequested&&e instanceof ApiError&&e.status===404){
     forget();setSession('');lastOffset=0;retryNotBefore=0
     waitingOnline=false;onlinePrompted=false;sawOffline=false;directUncertain=false;directUncertainNeedsRefresh=false;sessionUncertain=false
     setStatus(t('⏸ 原上传会话已不在服务端（可能已在其他页面取消或已过期），可点击“重新上传”从头开始，或取消关闭此任务。|⏸ The original upload session is no longer on the server (it may have been cancelled elsewhere or expired). Click "Upload again" to start a new upload, or cancel to dismiss.|⏸ 元のアップロードセッションはサーバー上に存在しません（他で中止されたか期限切れの可能性があります）。「再アップロード」からやり直すか、中止して閉じてください。'))
     setTaskRowState(line,'error')
     renderRecoveryActions(seq,{kind:'expired'},e)
     notifyUploadSpaceChanged(owner?.id)
     return
    }
    if(directSent&&!session&&isDirectUploadUncertain(e)){
     directUncertain=true
     waitingOnline=true
     onlinePrompted=false
     sawOffline=isOffline()||e instanceof TypeError
     if(isOffline()){
      directUncertainNeedsRefresh=true
     }else{
      directUncertainNeedsRefresh=false
      notifyUploadFilesAndSpaceChanged(owner?.id,targetParentId)
     }
     const waitSec=currentRetryWaitSec()
     setStatus('? '+directUncertainText(e,waitSec),false,'assertive',true)
     setTaskRowState(line,'uncertain')
     const gated=renderRecoveryActions(seq,{kind:'uncertain'},e,false,waitSec>0?s=>setStatus('? '+directUncertainText(e,s),false,'off',true):undefined)
     if(waitSec>0&&gated===0)setStatus('? '+directUncertainRestoredText(true),false,'polite',true)
     return
    }
    directUncertain=false
    directUncertainNeedsRefresh=false
    const waitSec=currentRetryWaitSec()
    const info=describeUploadError(e,!!session,maybeCompleted,waitSec)
    waitingOnline=info.kind==='transient'
    onlinePrompted=false
    sawOffline=isOffline()||e instanceof TypeError
    const isSessionUncertain=!!session&&maybeCompleted&&isUncertainOutcome(e)
    sessionUncertain=isSessionUncertain
    setStatus((isSessionUncertain?'? ':'! ')+info.text,!isSessionUncertain,'assertive',isSessionUncertain)
    setTaskRowState(line,isSessionUncertain?'uncertain':'error')
    const onWaitTick=info.kind==='transient'
     ?(s:number)=>{
       const next=describeUploadError(e,!!session,isSessionUncertain,s)
       setStatus((isSessionUncertain?'? ':'! ')+next.text,!isSessionUncertain,'off',isSessionUncertain)
      }
     :undefined
    const gated=renderRecoveryActions(seq,info,e,isSessionUncertain,onWaitTick)
    if(waitSec>0&&gated===0&&info.kind==='transient')setStatus(waitElapsedText(isSessionUncertain),false,'polite',isSessionUncertain)
   }
  }
  return {
   run,
   getOutcome:():{state:TaskRowState|'cancelled'|'';renamed:boolean;conflictCopy:boolean;overwritten:boolean;nameUnconfirmed:boolean}=>{
    let st:TaskRowState|'cancelled'|''
    if(completedDone)st='done'
    else if(skippedDone)st='skipped'
    else if(cancelled)st='cancelled'
    else if(cancelPending)st='cancel_pending'
    else if(cancelling)st='cancelling'
    else if(directUncertain||sessionUncertain)st='uncertain'
    else if(paused)st='paused'
    else if(running)st=(line.dataset.taskState==='waiting'?'waiting':'uploading')
    else st=(line.isConnected?(line.dataset.taskState||''):'') as TaskRowState|''
    return {state:st,renamed:completedRenamed,conflictCopy:completedConflictCopy,overwritten:completedOverwritten,nameUnconfirmed:completedNameUnconfirmed}
   },
   isQueued:()=>!started&&!completedDone&&!skippedDone&&!cancelled&&!cancelling&&line.isConnected&&line.dataset.taskState==='queued'
  }
 })
 if(parent&&!targetLabel.trim()){
  void resolveVisibleEntryMeta(parent).then(entry=>{
   if(!entry||epoch!==queueEpoch||state.user!==owner)return
   const loc=formatEntryLocation(entry)
   for(const fn of rootDestUpdaters)fn(loc)
  })
 }
 void (async()=>{
  for(const item of queue){
   if(batchInterrupted||epoch!==queueEpoch||state.user!==owner)break
   await item.run({fromBatch:true})
  }
  if((batch.length<=1&&!skippedEmpty)||batchInterrupted||epoch!==queueEpoch||state.user!==owner)return
  let doneCnt=0,renamedCnt=0,conflictCopyCnt=0,overwrittenCnt=0,nameUnconfirmedCnt=0,skippedCnt=0,uncertainCnt=0,errCnt=0,pausedCnt=0,waitingCnt=0,cancelPendingCnt=0,cancelledCnt=0,cancellingCnt=0,activeCnt=0
  for(const item of queue){
   const out=item.getOutcome()
   const st=out.state
   if(st==='done'){
    doneCnt++
    if(out.renamed)renamedCnt++
    if(out.conflictCopy)conflictCopyCnt++
    if(out.overwritten)overwrittenCnt++
    if(out.nameUnconfirmed)nameUnconfirmedCnt++
   }
   else if(st==='skipped')skippedCnt++
   else if(st==='uncertain')uncertainCnt++
   else if(st==='error')errCnt++
   else if(st==='waiting')waitingCnt++
   else if(st==='paused')pausedCnt++
   else if(st==='cancel_pending')cancelPendingCnt++
   else if(st==='cancelled')cancelledCnt++
   else if(st==='cancelling')cancellingCnt++
   else if(st==='uploading'||st==='queued')activeCnt++
  }
  const l=lang()
  const buildDoneDetail=()=>{
   const subs:string[]=[]
   if(renamedCnt>0)subs.push(l==='en'?`${renamedCnt} auto-renamed`:l==='ja'?`自動改名 ${renamedCnt} 件`:`自动改名 ${renamedCnt} 项`)
   if(overwrittenCnt>0)subs.push(l==='en'?`${overwrittenCnt} replaced`:l==='ja'?`上書き ${overwrittenCnt} 件`:`覆盖更新 ${overwrittenCnt} 项`)
   if(conflictCopyCnt>0)subs.push(l==='en'?`${conflictCopyCnt} conflict copy`:l==='ja'?`競合コピー ${conflictCopyCnt} 件`:`冲突副本 ${conflictCopyCnt} 项`)
   if(nameUnconfirmedCnt>0)subs.push(l==='en'?`${nameUnconfirmedCnt} filename unconfirmed`:l==='ja'?`保存名未確認 ${nameUnconfirmedCnt} 件`:`实际名称待核对 ${nameUnconfirmedCnt} 项`)
   return subs.join(l==='en'?', ':'、')
  }
  const buildParts=()=>{
   const parts:string[]=[]
   if(doneCnt>0){
    const detail=buildDoneDetail()
    if(l==='en')parts.push(detail?`${doneCnt} confirmed (${detail})`:`${doneCnt} confirmed`)
    else if(l==='ja')parts.push(detail?`保存確認 ${doneCnt} 件（うち${detail}）`:`保存確認 ${doneCnt} 件`)
    else parts.push(detail?`已确认成功 ${doneCnt} 项（其中${detail}）`:`已确认成功 ${doneCnt} 项`)
   }
   if(skippedEmpty)parts.push(t('已跳过空文件夹|Empty folders skipped|空のフォルダはスキップしました'))
   if(skippedCnt>0){
    parts.push(l==='en'?`${skippedCnt} skipped`:l==='ja'?`スキップ ${skippedCnt} 件`:`已跳过 ${skippedCnt} 项`)
   }
   if(uncertainCnt>0){
    parts.push(l==='en'?`${uncertainCnt} unknown (check folder before uploading again)`:l==='ja'?`結果不明 ${uncertainCnt} 件（再送信前に保存先を確認）`:`结果未知 ${uncertainCnt} 项（请先核实目标目录，勿盲目重传）`)
   }
   if(errCnt>0){
    parts.push(l==='en'?`${errCnt} failed`:l==='ja'?`失敗 ${errCnt} 件`:`明确失败 ${errCnt} 项`)
   }
   if(waitingCnt>0){
    parts.push(l==='en'?`${waitingCnt} waiting`:l==='ja'?`再試行待機 ${waitingCnt} 件`:`等待重试 ${waitingCnt} 项`)
   }
   if(pausedCnt>0){
    parts.push(l==='en'?`${pausedCnt} paused`:l==='ja'?`一時停止 ${pausedCnt} 件`:`已暂停 ${pausedCnt} 项`)
   }
   if(cancelPendingCnt>0){
    parts.push(l==='en'?`${cancelPendingCnt} cancel pending`:l==='ja'?`中止未確認 ${cancelPendingCnt} 件`:`待确认取消 ${cancelPendingCnt} 项`)
   }
   if(cancellingCnt>0){
    parts.push(l==='en'?`${cancellingCnt} cancelling`:l==='ja'?`中止確認中 ${cancellingCnt} 件`:`正在取消 ${cancellingCnt} 项`)
   }
   if(cancelledCnt>0){
    parts.push(l==='en'?`${cancelledCnt} cancelled`:l==='ja'?`中止済み ${cancelledCnt} 件`:`已取消 ${cancelledCnt} 项`)
   }
   if(activeCnt>0){
    parts.push(l==='en'?`${activeCnt} still uploading`:l==='ja'?`アップロード中 ${activeCnt} 件`:`仍在上传 ${activeCnt} 项`)
   }
   return parts
  }
  if(uncertainCnt>0||errCnt>0||cancelPendingCnt>0){
   const head=l==='en'?'Batch upload finished: ':l==='ja'?'一括アップロード結果：':'本批上传结束：'
   toast(head+buildParts().join(l==='en'?', ':l==='ja'?'、':'，')+(l==='en'?'.':'。'),true)
  }else if(!skippedEmpty&&doneCnt===batch.length&&skippedCnt===0&&waitingCnt===0&&pausedCnt===0&&cancelledCnt===0&&cancellingCnt===0&&activeCnt===0){
   const detail=buildDoneDetail()
   toast(l==='en'
    ?(detail?`Batch upload complete: ${doneCnt} item(s) confirmed saved (${detail}).`:`Batch upload complete: ${doneCnt} item(s) confirmed saved.`)
    :l==='ja'
     ?(detail?`一括アップロード完了：${doneCnt} 件の保存を確認しました（うち${detail}）。`:`一括アップロード完了：${doneCnt} 件の保存を確認しました。`)
     :(detail?`本批上传已完成，已确认保存 ${doneCnt} 项（其中${detail}）。`:`本批上传已完成，已确认保存 ${doneCnt} 项。`))
  }else if(!skippedEmpty&&activeCnt===0&&doneCnt===0&&skippedCnt===batch.length){
   toast(l==='en'
    ?`Batch upload finished: skipped all ${skippedCnt} item(s) (same-name items already exist; nothing uploaded).`
    :l==='ja'
     ?`一括アップロード終了：全 ${skippedCnt} 件をスキップしました（保存先に同名項目が存在するため未アップロード）。`
     :`本批上传结束：已跳过全部 ${skippedCnt} 项（目标位置已有同名项目，未上传）。`)
  }else if(activeCnt===0&&(doneCnt>0||skippedCnt>0||pausedCnt>0||waitingCnt>0)){
   const head=l==='en'?'Batch upload ended (not all completed): ':l==='ja'?'一括アップロード終了（全件完了していません）：':'本批上传结束（未全部完成）：'
   toast(head+buildParts().join(l==='en'?', ':l==='ja'?'、':'，')+(l==='en'?'.':'。'))
  }
 })()
}
export function uploadMenu(
 parent:string,
 create:Action,
 targetLabel='',
 opts?:{opener?:HTMLButtonElement|null;signal?:AbortSignal;blocked?:()=>boolean;blockedMessage?:string}
){
 const d=modal('上传|Upload|アップロード')
 d.dataset.customFocus='1'
 const onAbort=()=>{if(d.open)d.close()}
 opts?.signal?.addEventListener('abort',onAbort,{once:true})
 d.addEventListener('close',()=>{
  opts?.signal?.removeEventListener('abort',onAbort)
  if(opts?.signal?.aborted||document.querySelector('dialog[open]'))return
  const opener=opts?.opener
  if(opener?.isConnected&&!opener.disabled&&!opener.hidden){
   opener.focus({preventScroll:true})
  }else if(!document.activeElement||document.activeElement===document.body){
   document.querySelector<HTMLElement>('main button:not(:disabled),main a[href],main input:not(:disabled)')?.focus({preventScroll:true})
  }
 },{once:true})
 const choose=(fn:Action)=>()=>{
  if(d.open)d.close()
  if(opts?.signal?.aborted)return
  if(opts?.blocked?.()){
   if(opts.blockedMessage)toast(t(opts.blockedMessage),true)
   return
  }
  return fn()
 }
 const cleanTarget=targetLabel.trim()
 const menuTarget=cleanTarget||(parent?t('当前文件夹|Current folder|現在のフォルダ'):t(views.files))
 d.append(
  h('small','muted wrap',formatDestinationText(menuTarget)),
  btn(upload,choose(()=>pick(parent,false,false,cleanTarget))),
  btn('上传文件夹|Upload folder|フォルダをアップロード',choose(()=>pick(parent,true,false,cleanTarget))),
  btn('拍照上传|Camera|カメラ',choose(()=>pick(parent,false,true,cleanTarget))),
  btn('新建文件夹|New folder|新規フォルダ',choose(create))
 )
 return d
}
