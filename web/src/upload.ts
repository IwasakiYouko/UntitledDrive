// SPDX-License-Identifier: AGPL-3.0-only
import {folder, multipart, response, id, ApiError, type Entry, type Data} from './api'
import {
  h, div, row, btn, input, title, hint, t, lang, state, toast,
  modal, size, closeText, retry, done, message, type Action
} from './ui'

const tasks=h('aside','tasks stack')
const upload='上传文件|Upload files|ファイルをアップロード'
const smallLimit=4*1024**2
const chunkSize=4*1024**2
const maxRetries=4

type TaskControl={
 abortLocal:(removeUI:boolean)=>void
 cancel:(silent?:boolean)=>Promise<CancelUploadResult>
 onOnline:()=>void
 sessionId:()=>string
 focus:()=>void
}

export type CancelUploadOutcome='cancelled'|'completed'|'unconfirmed'
export type CancelUploadResult={
 outcome:CancelUploadOutcome
 offset?:number
 error?:unknown
 fromConflict?:boolean
 message:string
}

const activeTasks=new Set<TaskControl>()
const pendingCancels=new Map<string,Promise<CancelUploadResult>>()
let queueEpoch=0
let taskSeq=0
let toggleQueueBtn:HTMLButtonElement|null=null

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
  const display=(counts.get(name)||0)>1&&tid?`${name} #${tid}`:name
  const heading=r.querySelector<HTMLElement>('strong.ellipsis')
  if(heading&&heading.textContent!==display)heading.textContent=display
  r.setAttribute('aria-label',display)
  for(const b of r.querySelectorAll<HTMLButtonElement>('button[data-base-label]')){
   const base=b.dataset.baseLabel||''
   if(base)b.setAttribute('aria-label',`${base} · ${display}`)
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

function syncQueueToggle(mini:boolean){
 if(!toggleQueueBtn)return
 toggleQueueBtn.setAttribute('aria-expanded',String(!mini))
 toggleQueueBtn.title=t(mini?'展开上传队列|Expand upload queue|アップロードキューを展開':'收起上传队列|Minimize upload queue|アップロードキューを折りたたむ')
 toggleQueueBtn.setAttribute('aria-label',toggleQueueBtn.title)
}

function pruneTasksBox(){
 if(tasks.childElementCount<=1){
  tasks.replaceChildren()
  tasks.remove()
  toggleQueueBtn=null
 }
}

function haltAllTasks(removeUI:boolean){
 queueEpoch++
 for(const ctl of [...activeTasks])ctl.abortLocal(removeUI)
 activeTasks.clear()
 if(removeUI){
  tasks.replaceChildren()
  tasks.remove()
  toggleQueueBtn=null
 }
}

window.addEventListener('expired',()=>haltAllTasks(true))
window.addEventListener('pagehide',()=>haltAllTasks(false))
window.addEventListener('online',()=>{
 for(const ctl of activeTasks)ctl.onOnline()
})

export function dropUploadTask(uploadId:string){
 if(!uploadId)return
 for(const ctl of [...activeTasks]){
  if(ctl.sessionId()===uploadId)ctl.abortLocal(true)
 }
}

type ResumeStamp={lm:number;uid?:string;name?:string;size?:number;tus?:boolean}
const uploadKey=(uploadId:string)=>'drive.upload.'+uploadId

function readStamp(uploadId:string):ResumeStamp|null{
 if(!uploadId)return null
 const raw=localStorage.getItem(uploadKey(uploadId))
 if(raw===null)return null
 if(/^\d+$/.test(raw))return {lm:Number(raw)}
 try{
  const parsed=JSON.parse(raw) as Data
  if(parsed&&typeof parsed.lm==='number'&&Number.isFinite(parsed.lm)){
   return {
    lm:parsed.lm,
    uid:typeof parsed.uid==='string'?parsed.uid:undefined,
    name:typeof parsed.name==='string'?parsed.name:undefined,
    size:typeof parsed.size==='number'?parsed.size:undefined,
    tus:typeof parsed.tus==='boolean'?parsed.tus:undefined
   }
  }
 }catch{}
 return null
}
function saveStamp(uploadId:string,file:File,tus:boolean){
 try{
  localStorage.setItem(uploadKey(uploadId),JSON.stringify({lm:file.lastModified,uid:state.user?.id,name:file.name,size:file.size,tus}))
 }catch{}
}
export function forgetUpload(uploadId:string){
 if(uploadId)localStorage.removeItem(uploadKey(uploadId))
}
export function canResume(record:Data):boolean{
 const stamp=readStamp(String(record.id||''))
 if(!stamp)return false
 return !stamp.uid||stamp.uid===state.user?.id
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
function sleep(ms:number,signal:AbortSignal):Promise<void>{
 return new Promise((resolve,reject)=>{
  if(signal.aborted){reject(new DOMException('Aborted','AbortError'));return}
  const onAbort=()=>{clearTimeout(timer);reject(new DOMException('Aborted','AbortError'))}
  const timer=window.setTimeout(()=>{signal.removeEventListener('abort',onAbort);resolve()},ms)
  signal.addEventListener('abort',onAbort,{once:true})
 })
}
const transient503Codes=new Set(['busy','offline','pool_unavailable','mount','upload_storage','storage','database'])
const completedToastText='该文件已完成上传，已保留在网盘中。|This file had already finished uploading and was kept.|このファイルはすでにアップロード完了しており、保持されています。'
const unconfirmedCancelText='未能取消也未能确认上传已完成，已保留可恢复进度，请刷新核实或稍后重试。|Could not cancel or confirm completion. Recoverable progress is preserved; refresh to verify or retry later.|中止または完了を確認できませんでした。再開可能な進捗を保持しているため、更新して確認するか後で再試行してください。'
const cancellingBusyText='该上传正在取消或核实状态，请稍候。|This upload is being cancelled or verified. Please wait.|このアップロードを中止または確認中です。しばらくお待ちください。'

type SessionProbe={
 offset:number
 length:number|null
 fileId:string
 completed:boolean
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
 let bodyFileId=''
 let bodyOffset:number|null=null
 let bodyMismatch=false
 if(fromGet){
  const data=await r.json().catch(()=>null) as Data|null
  if(data&&typeof data==='object'){
   if(typeof data.fileId==='string')bodyFileId=data.fileId.trim()
   if(typeof data.offset==='number'&&Number.isSafeInteger(data.offset)&&data.offset>=0)bodyOffset=data.offset
  }
  if(bodyOffset!==null&&bodyOffset!==offset)bodyMismatch=true
  if(hdrFileId&&bodyFileId&&hdrFileId!==bodyFileId)bodyMismatch=true
 }
 const fileId=bodyMismatch?'':(hdrFileId||bodyFileId)
 const targetSize=expectedSize!==undefined?expectedSize:length
 const sizeMatches=targetSize!==null&&offset===targetSize&&(length===null||length===targetSize)
 const completed=!bodyMismatch&&fileId!==''&&length!==null&&sizeMatches
 return {offset,length,fileId,completed}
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
  return await inspectUploadResponse(r,false,expectedSize)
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
 if(e instanceof TypeError)return true
 if(!(e instanceof ApiError))return false
 if(isNonTransient503(e))return false
 return e.status===502||e.status===503||e.status===504
}
function cancelFailureText(e:unknown,fromConflict=false):string{
 if(e instanceof ApiError&&e.status===401){
  return t('登录状态已失效，请重新登录后再试。|Session expired. Sign in again and retry.|ログイン期限が切れました。再ログインしてください。')
 }
 if(e instanceof ApiError&&e.status===403){
  return t('当前无权操作该上传会话，已保留可恢复进度，请刷新后确认。|No permission to modify this upload session. Recoverable progress is preserved; refresh to verify.|このアップロードを操作する権限がありません。再開可能な進捗を保持しています。更新して確認してください。')
 }
 if(e instanceof ApiError&&e.status===503&&(e.code==='authorization_required'||e.code==='profile')){
  return t('存储服务需要管理员恢复授权或配置，未能确认上传状态，已保留可恢复进度。|Storage service requires administrator recovery. Upload status could not be confirmed; recoverable progress is preserved.|ストレージの復旧または再承認が必要です。状態を確認できないため進捗を保持しています。')
 }
 if(fromConflict||(e instanceof ApiError&&e.status===409)){
  return t(unconfirmedCancelText)
 }
 return t('未能取消服务端上传，已保留可恢复进度，请稍后重试或刷新核实。|Could not cancel the server upload. Recoverable progress is preserved; retry later or refresh to verify.|サーバー上のアップロードを中止できませんでした。再開可能な進捗を保持しているため、後で再試行するか更新して確認してください。')
}
async function deleteOrVerifyUpload(path:string,tus:boolean,expectedSize?:number):Promise<CancelUploadResult>{
 const headers=tusHeadersFor(tus)
 try{
  await response(path,'DELETE',undefined,headers)
  return {outcome:'cancelled',message:''}
 }catch(delErr){
  if(delErr instanceof ApiError&&(delErr.status===404||delErr.status===410)){
   return {outcome:'cancelled',message:''}
  }
  if(delErr instanceof ApiError&&delErr.status===409){
   try{
    const probed=await probeUploadSession(path,tus,expectedSize,undefined,true)
    if(probed.completed)return {outcome:'completed',offset:probed.offset,message:t(completedToastText)}
    return {outcome:'unconfirmed',offset:probed.offset,error:delErr,fromConflict:true,message:cancelFailureText(delErr,true)}
   }catch(probeErr){
    return {outcome:'unconfirmed',error:probeErr,fromConflict:true,message:cancelFailureText(probeErr,true)}
   }
  }
  return {outcome:'unconfirmed',error:delErr,fromConflict:false,message:cancelFailureText(delErr,false)}
 }
}
export function cancelUploadSession(opts:{id:string;tus:boolean;size?:number;silent?:boolean}):Promise<CancelUploadResult>{
 const uid=opts.id
 if(!uid)return Promise.resolve({outcome:'cancelled',message:''})
 const task=findActiveTask(uid)
 if(task)return task.cancel(!!opts.silent)
 const existing=pendingCancels.get(uid)
 if(existing)return existing
 const expectedSize=typeof opts.size==='number'&&Number.isSafeInteger(opts.size)&&opts.size>=0?opts.size:undefined
 const work=(async():Promise<CancelUploadResult>=>{
  const res=await deleteOrVerifyUpload(sessionPath(uid,opts.tus),opts.tus,expectedSize)
  if(res.outcome==='cancelled'){
   forgetUpload(uid)
   dropUploadTask(uid)
  }else if(res.outcome==='completed'){
   forgetUpload(uid)
   dropUploadTask(uid)
   if(!opts.silent)toast(res.message)
   window.dispatchEvent(new Event('fileschanged'))
  }else if(!opts.silent){
   toast(res.message,true)
  }
  return res
 })()
 pendingCancels.set(uid,work)
 work.finally(()=>{if(pendingCancels.get(uid)===work)pendingCancels.delete(uid)})
 return work
}
function retryWaitMs(e:unknown,attempt:number,notBefore:number):number{
 const base=1000*2**attempt
 const ra=e instanceof ApiError&&e.retryAfterMs!==undefined?e.retryAfterMs:0
 const rem=Math.max(0,notBefore-Date.now())
 return Math.max(base,ra,rem)
}
function waitRetryText(sec:number,step:number):string{
 if(lang()==='en')return `↻ Connection or storage temporarily unavailable. Checking server offset and retrying in ${sec}s (${step}/${maxRetries})…`
 if(lang()==='ja')return `↻ 接続またはストレージが一時的に利用できません。${sec}秒後にサーバー位置を確認して再試行します（${step}/${maxRetries}）…`
 return `↻ 网络、代理或存储暂时不可用，将在 ${sec} 秒后核对服务端进度并重试（${step}/${maxRetries}）…`
}
function describeUploadError(e:unknown,hasSession:boolean):{text:string;kind:'expired'|'auth'|'capacity'|'conflict'|'transient'|'other'}{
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
  if(e.status===503&&(e.code==='authorization_required'||e.code==='profile')){
   return {
    kind:'auth',
    text:t(hasSession
     ?'存储服务需要管理员恢复授权或配置，当前断点已保留；待恢复后点击重试将按服务端进度继续，也可取消。|Storage service requires administrator recovery. Your progress is preserved; retry once restored or cancel.|ストレージの復旧または再承認が必要です。進捗は保持されています。復旧後に再試行するか中止してください。'
     :'存储服务当前需要管理员恢复授权或配置，请联系管理员处理后再重试。|Storage service requires administrator recovery. Contact an administrator before retrying.|ストレージの復旧または再承認が必要です。管理者に連絡してから再試行してください。')
   }
  }
  if(e.status===503&&e.code==='readonly'){
   return {
    kind:'other',
    text:t(hasSession
     ?'目标存储当前为只读状态，当前断点已保留；待管理员恢复写入后点击重试将继续上传，也可取消。|Target storage is currently read-only. Your progress is preserved; retry after an administrator restores write access, or cancel.|保存先ストレージは現在読み取り専用です。進捗は保持されています。書き込み復旧後に再試行するか中止してください。'
     :'目标存储当前为只读状态，请联系管理员处理后再重试。|Target storage is currently read-only. Contact an administrator before retrying.|保存先ストレージは現在読み取り専用です。管理者に連絡してから再試行してください。')
   }
  }
  if(e.status===507&&e.code==='quota'){
   return {kind:'capacity',text:t('您的个人存储配额不足，请清理文件或回收站后再重试。|Your personal quota is full. Free up space or empty Trash, then retry.|個人容量の上限に達しています。不要なファイルやゴミ箱を整理してから再試行してください。')}
  }
  if(e.status===507){
   return {
    kind:'capacity',
    text:t(hasSession
     ?'服务器可用存储空间不足，请联系管理员处理后再重试（当前断点已保留）。|Server storage space is full. Contact an administrator before retrying (your progress is preserved).|サーバーの空き容量が不足しています。管理者に連絡してから再試行してください（進捗は保持されます）。'
     :'服务器可用存储空间不足，请联系管理员处理后再重试。|Server storage space is full. Contact an administrator before retrying.|サーバーの空き容量が不足しています。管理者に連絡してから再試行してください。')
   }
  }
  if(e.status===429&&e.code==='uploads'){
   return {kind:'transient',text:t('未完成上传会话已达上限（20 个），请先完成或取消其他上传后再重试。|Unfinished upload limit (20) reached. Finish or cancel other uploads, then retry.|未完了のアップロード上限（20件）に達しました。他のアップロードを完了または中止してから再試行してください。')}
  }
  if(e.status===409){
   return {kind:'conflict',text:t('目标位置已存在同名项目或状态发生变化，可先点击重试核对服务端状态，或选择保留两份/覆盖。|A name or state conflict occurred. Retry to check server state, or choose Keep both / Replace.|同名項目または状態の変更が検出されました。再試行して確認するか、両方残す／上書きを選択してください。')}
  }
  if(e.status===502||e.status===504||e.status===503||e.status===429||e.status===460){
   const waitSec=e.retryAfterMs!==undefined&&e.retryAfterMs>0?Math.ceil(e.retryAfterMs/1000):0
   if(waitSec>0){
    const msg=lang()==='en'
     ?`Server or storage is busy. Retry after ${waitSec}s${hasSession?' (progress is preserved and will align with server offset)':''}.`
     :lang()==='ja'
      ?`サーバーまたはストレージが混み合っています。${waitSec}秒後に再試行してください${hasSession?'（サーバー位置に合わせて再開します）':''}。`
      :`服务或存储暂时繁忙，请在 ${waitSec} 秒后重试${hasSession?'（已保留断点，重试将先按服务端进度对齐）':''}。`
    return {kind:'transient',text:msg}
   }
   if(e.status===503&&!e.code){
    return {
     kind:'other',
     text:t(hasSession
      ?'服务、代理或存储当前不可用（未能确认具体原因），已保留当前断点；请稍后或联系管理员确认后点击重试，将先按服务端进度续传。|Service, proxy, or storage is unavailable (details unavailable). Progress is preserved; retry after confirming availability to align with server offset.|サービス・プロキシまたはストレージが利用できません（詳細不明）。進捗は保持されています。復旧確認後に再試行するとサーバー位置から再開します。'
      :'服务、代理或存储当前不可用（未能确认具体原因），请稍后或联系管理员确认后重试。|Service, proxy, or storage is unavailable (details unavailable). Retry later or contact an administrator.|サービス・プロキシまたはストレージが利用できません（詳細不明）。後で再試行するか管理者に確認してください。')
    }
   }
   return {
    kind:'transient',
    text:t(hasSession
     ?'代理、网络或存储暂时不可用，已保留当前断点；恢复后点击重试将先按服务端进度续传，不会从头重传。|Proxy, network, or storage is temporarily unavailable. Progress is preserved; Retry aligns with server offset.|プロキシ・ネットワークまたはストレージが一時的に利用できません。進捗は保持され、再試行時にサーバー位置から再開します。'
     :'代理、网络或存储暂时不可用，请稍后重试。|Proxy, network, or storage is temporarily unavailable. Retry later.|プロキシ・ネットワークまたはストレージが一時的に利用できません。しばらくしてから再試行してください。')
   }
  }
 }
 if(e instanceof TypeError){
  return {
   kind:'transient',
   text:t(hasSession
    ?'网络或代理连接中断，已保留当前断点；恢复后点击重试将先按服务端进度续传。|Connection interrupted. Progress is preserved; Retry will align with server offset once reconnected.|接続が中断されました。進捗は保持され、復旧後の再試行でサーバー位置から再開します。'
    :'网络或代理连接中断，请检查网络后重试。|Connection interrupted. Check your network and retry.|接続が中断されました。ネットワークを確認して再試行してください。')
  }
 }
 return {kind:'other',text:message(e)}
}
export function pick(parent:string,dir=false,camera=false){
 const el=input('files','file');el.multiple=!camera
 if(dir)el.setAttribute('webkitdirectory','')
 if(camera){el.accept='image/*';el.capture='environment'}
 el.onchange=()=>enqueue(parent,Array.from(el.files||[]));el.click()
}
export function resumeTransfer(record:Data){
 const rid=String(record.id||'')
 if(rid&&pendingCancels.has(rid)){
  toast(t(cancellingBusyText))
  return
 }
 const existingTask=findActiveTask(rid)
 if(existingTask){
  tasks.classList.remove('mini')
  syncQueueToggle(false)
  existingTask.focus()
  toast(t('该上传任务已在队列中|This upload is already in the queue|このアップロードはすでにキューにあります'))
  return
 }
 const picker=input('file','file')
 picker.onchange=()=>{
  if(rid&&pendingCancels.has(rid)){
   toast(t(cancellingBusyText))
   return
  }
  const file=picker.files?.[0]
  if(!file)return
  const stamp=readStamp(rid)
  if(file.size!==record.size||file.name!==record.name||!stamp||stamp.lm!==file.lastModified||(stamp.uid&&stamp.uid!==state.user?.id)){
   toast(t('请选择本机最初上传的文件|Choose the original file on this device|元のファイルを選択してください'),true);return
  }
  enqueue(String(record.parentId||''),[file],rid,record.tus!==false&&stamp.tus!==false)
 }
 picker.click()
}
function ensureTasksHost(){
 tasks.setAttribute('aria-label',t(upload))
 if(!tasks.childElementCount){
  const toggleBtn=btn('−',()=>syncQueueToggle(tasks.classList.toggle('mini')),'end icon','收起上传队列|Minimize upload queue|アップロードキューを折りたたむ')
  toggleQueueBtn=toggleBtn
  syncQueueToggle(false)
  const closeAll=btn('×',()=>{
   if(!tasks.querySelector('progress')){tasks.replaceChildren();tasks.remove();toggleQueueBtn=null}
   else{tasks.classList.add('mini');syncQueueToggle(true)}
  },'icon',closeText)
  tasks.append(row(title(upload),toggleBtn,closeAll))
 }
 document.body.append(tasks)
 tasks.classList.remove('mini')
 syncQueueToggle(false)
}
export function enqueue(parent:string,batch:File[],resumeId='',resumeTus=true){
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
 const owner=state.user
 const dirs=new Map<string,Promise<Entry>>()
 async function resolve(file:File){
  let current=parent
  for(const name of file.webkitRelativePath.split('/').slice(0,-1)){
   const key=current+'/'+name
   if(!dirs.has(key))dirs.set(key,folder(current,name).catch(e=>{dirs.delete(key);throw e}))
   current=(await dirs.get(key))!.id
  }
  return current
 }
 const queue=batch.map(file=>{
  const taskNo=++taskSeq
  const baseName=file.webkitRelativePath||file.name
  const line=div()
  line.classList.add('taskItem')
  line.tabIndex=-1
  line.dataset.taskId=String(taskNo)
  line.dataset.taskName=baseName
  const heading=h('strong','ellipsis',baseName)
  const bar=h('progress'),ops=row()
  bar.max=1;bar.value=0
  const status=hint('等待上传|Queued|待機中')
  status.setAttribute('role','status')
  status.setAttribute('aria-live','polite')
  line.append(heading,bar,status,ops)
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

  let conflict=''
  let session=resumeId?sessionPath(resumeId,resumeTus):''
  let isTus=resumeId?resumeTus:true
  let paused=false,cancelled=false,cancelling=false,resolving=false,running=false,waitingOnline=false
  let lastOffset=0,runSeq=0,retryNotBefore=0
  let controller:AbortController|null=null
  let waitTimer:number|null=null
  let cancelPromise:Promise<CancelUploadResult>|null=null
  let resolveDelete:Promise<CancelUploadResult>|null=null

  const clearWaitTimer=()=>{
   if(waitTimer!==null){clearTimeout(waitTimer);waitTimer=null}
  }
  const noteRetryAfter=(e:unknown)=>{
   if(e instanceof ApiError&&e.retryAfterMs!==undefined&&e.retryAfterMs>0){
    retryNotBefore=Math.max(retryNotBefore,Date.now()+e.retryAfterMs)
   }
  }
  const gateRetryButton=(b:HTMLButtonElement,seq:number,onReady?:()=>void)=>{
   clearWaitTimer()
   const rem=retryNotBefore-Date.now()
   if(rem<=0)return
   b.disabled=true
   waitTimer=window.setTimeout(()=>{
    waitTimer=null
    if(!alive(seq)||running||cancelling||resolving||!b.isConnected)return
    b.disabled=false
    onReady?.()
   },rem)
  }

  const alive=(seq=runSeq)=>!cancelled&&epoch===queueEpoch&&state.user===owner&&line.isConnected&&seq===runSeq
  const uploadId=()=>session?decodeURIComponent(session.split('/').pop()||''):''
  const tusHeader=():Record<string,string>=>tusHeadersFor(isTus)
  const forget=()=>{const k=uploadId();if(k)forgetUpload(k)}
  const setStatus=(text:string,isErr=false)=>{
   status.textContent=text
   status.classList.toggle('taskError',isErr)
   status.setAttribute('role',isErr?'alert':'status')
  }
  const setOpsDisabled=(disabled:boolean)=>{
   for(const b of ops.querySelectorAll('button'))b.disabled=disabled
  }
  const report=(v:number)=>{
   const clamped=Math.max(0,Math.min(1,Number.isFinite(v)?v:0))
   bar.value=clamped
   setStatus('↑ '+Math.floor(clamped*100)+'% · '+size(file.size))
  }
  const cleanupTask=()=>{
   activeTasks.delete(ctl)
   line.remove()
   pruneTasksBox()
   syncDuplicateTaskLabels()
  }

  async function alignOffset(seq:number,signal:AbortSignal):Promise<{offset:number;completed:boolean}>{
   const probed=await probeUploadSession(session,isTus,file.size,signal,false)
   if(!alive(seq))throw new DOMException('Aborted','AbortError')
   lastOffset=probed.offset
   if(probed.completed){
    return {offset:file.size,completed:true}
   }
   if(file.size>0)report(probed.offset/file.size)
   return {offset:probed.offset,completed:false}
  }

  function renderRecoveryActions(seq:number,info:{kind:'expired'|'auth'|'capacity'|'conflict'|'transient'|'other'},err:unknown){
   const actions:HTMLElement[]=[]
   if(!(err instanceof ApiError&&err.status===401)){
    const retryLabel=info.kind==='expired'?'重新上传|Upload again|再アップロード':retry
    const retryBtn=taskBtn(retryLabel,()=>{if(alive(seq))return run()})
    gateRetryButton(retryBtn,seq,()=>{
     setStatus(t(session
      ?'↻ 等待时间已到，可点击“重试”按服务端进度续传。|↻ Wait elapsed. Click Retry to align with server offset and resume.|↻ 待機時間が経過しました。「再試行」でサーバー位置から再開できます。'
      :'↻ 等待时间已到，可点击“重试”。|↻ Wait elapsed. Click Retry.|↻ 待機時間が経過しました。「再試行」できます。'))
    })
    actions.push(retryBtn)
   }
   if(info.kind==='conflict'){
    for(const [k,s] of Object.entries({rename:'保留两份|Keep both|両方残す',overwrite:'覆盖|Replace|上書き'})){
     actions.push(taskBtn(s,async()=>{
      if(!alive(seq)||running||cancelling||resolving)return
      const oldId=uploadId()
      if(oldId&&pendingCancels.has(oldId)){toast(t(cancellingBusyText));return}
      if(session){
       resolving=true;waitingOnline=false;clearWaitTimer();setOpsDisabled(true)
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
        cancelled=true;forget();session='';lastOffset=0
        activeTasks.delete(ctl);bar.remove()
        setStatus('✓ '+t(done))
        ops.replaceChildren(btn('×',()=>{line.remove();pruneTasksBox();syncDuplicateTaskLabels()},'icon',closeText))
        window.dispatchEvent(new Event('fileschanged'))
        return
       }
       if(res.outcome==='unconfirmed'){
        const rSeq=++runSeq
        if(typeof res.offset==='number'){
         lastOffset=res.offset
         if(file.size>0)bar.value=Math.max(0,Math.min(1,res.offset/file.size))
        }
        noteRetryAfter(res.error)
        waitingOnline=isTransientRetryHint(res.error)
        setStatus('! '+res.message,true)
        renderRecoveryActions(rSeq,{kind:'conflict'},res.error)
        return
       }
       forget();session='';lastOffset=0
      }
      if(!alive(seq)||cancelling)return
      conflict=k
      return run()
     }))
    }
   }
   actions.push(makeCancelBtn())
   ops.replaceChildren(...actions)
  }

  function cancelTask(silent=false):Promise<CancelUploadResult>{
   if(cancelPromise)return cancelPromise
   if(cancelled)return Promise.resolve({outcome:'cancelled',message:''})
   const uid=uploadId()
   const work=(async():Promise<CancelUploadResult>=>{
    cancelling=true;paused=true;waitingOnline=false;running=false
    const cSeq=++runSeq
    clearWaitTimer()
    setOpsDisabled(true)
    controller?.abort();controller=null
    let res:CancelUploadResult={outcome:'cancelled',message:''}
    if(session&&state.user===owner&&epoch===queueEpoch){
     setStatus('↻ '+t('正在取消并核实状态…|Cancelling and verifying…|中止して状態を確認中…'))
     res=resolveDelete?await resolveDelete:await deleteOrVerifyUpload(session,isTus,file.size)
    }
    if(epoch!==queueEpoch||state.user!==owner||!line.isConnected||cSeq!==runSeq){
     cancelling=false
     return res
    }
    if(res.outcome==='cancelled'){
     cancelled=true;cancelling=false
     forget();session='';lastOffset=0
     cleanupTask()
     return res
    }
    if(res.outcome==='completed'){
     cancelled=true;cancelling=false
     forget();session='';lastOffset=0
     cleanupTask()
     if(!silent)toast(res.message)
     window.dispatchEvent(new Event('fileschanged'))
     return res
    }
    cancelling=false;cancelled=false;running=false;paused=false
    if(typeof res.offset==='number'){
     lastOffset=res.offset
     if(file.size>0)bar.value=Math.max(0,Math.min(1,res.offset/file.size))
    }
    noteRetryAfter(res.error)
    waitingOnline=isTransientRetryHint(res.error)
    setStatus('! '+res.message,true)
    renderRecoveryActions(cSeq,{kind:'other'},res.error)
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

  const ctl:TaskControl={
   abortLocal:(removeUI:boolean)=>{
    cancelled=true;paused=true;waitingOnline=false;running=false;runSeq++
    clearWaitTimer()
    controller?.abort();controller=null
    activeTasks.delete(ctl)
    if(removeUI){line.remove();pruneTasksBox();syncDuplicateTaskLabels()}
   },
   cancel:cancelTask,
   onOnline:()=>{
    if(!waitingOnline||running||paused||cancelling||resolving||cancelled||!line.isConnected||Date.now()<retryNotBefore)return
    setStatus(t(session
     ?'↻ 网络已恢复，点击“重试”将先核对服务端进度并续传。|↻ Network restored. Click Retry to align with server offset and resume.|↻ ネットワークが復旧しました。「再試行」でサーバー位置から再開できます。'
     :'↻ 网络已恢复，可点击“重试”继续上传。|↻ Network restored. Click Retry to upload.|↻ ネットワークが復旧しました。「再試行」で続行できます。'))
   },
   sessionId:uploadId,
   focus:()=>line.focus()
  }
  activeTasks.add(ctl)

  const makeCancelBtn=()=>taskBtn('取消|Cancel|キャンセル',()=>cancelTask(false))
  ops.replaceChildren(makeCancelBtn())

  async function run(){
   if(running||cancelling||resolving||cancelled||epoch!==queueEpoch||state.user!==owner||!line.isConnected||Date.now()<retryNotBefore)return
   clearWaitTimer()
   running=true;paused=false;waitingOnline=false
   const seq=++runSeq
   controller=new AbortController()
   const signal=controller.signal
   const pauseBtn=taskBtn('暂停|Pause|一時停止',()=>{
    if(!running||!alive(seq)||cancelling||resolving)return
    paused=true;waitingOnline=false
    const pauseSeq=++runSeq
    clearWaitTimer()
    controller?.abort();controller=null;running=false
    bar.value=file.size>0?Math.max(0,Math.min(1,lastOffset/file.size)):0
    const pct=file.size>0?Math.floor((lastOffset/file.size)*100)+'% · ':''
    const pausedText='⏸ '+t('已暂停|Paused|一時停止')+' · '+pct+size(file.size)
    const resumeBtn=taskBtn('继续|Resume|再開',()=>{if(alive(pauseSeq))return run()})
    const remSec=Math.ceil((retryNotBefore-Date.now())/1000)
    if(remSec>0){
     setStatus(pausedText+' · '+t(`请等待 ${remSec} 秒后再继续|Wait ${remSec}s before resuming|${remSec}秒待ってから再開してください`))
     gateRetryButton(resumeBtn,pauseSeq,()=>setStatus(pausedText))
    }else setStatus(pausedText)
    ops.replaceChildren(resumeBtn,makeCancelBtn())
   })
   ops.replaceChildren(pauseBtn,makeCancelBtn())
   try{
    const parentId=await resolve(file)
    if(!alive(seq))return
    if(!session&&file.size<=smallLimit){
     await multipart(file,parentId,conflict,v=>{if(alive(seq))report(v)},signal)
    }else{
     let offset=0,completed=false
     if(!session){
      isTus=true
      const meta=encodeMeta({parentId,filename:file.name,...(conflict?{conflict}:{})})
      const r=await response('/api/upload/tus','POST',undefined,{'Tus-Resumable':'1.0.0','Upload-Length':String(file.size),'Upload-Metadata':meta},signal)
      const data=await r.json().catch(()=>({})) as Data
      const loc=r.headers.get('Location')?.split('/').pop()||''
      const createdId=String(data.id||(loc?decodeURIComponent(loc):''))
      if(cancelled||cancelling||epoch!==queueEpoch||state.user!==owner||!line.isConnected){
       if(createdId&&state.user===owner&&epoch===queueEpoch){
        void cancelUploadSession({id:createdId,tus:true,size:file.size,silent:true})
       }
       return
      }
      if(!createdId)throw Error(t('无法创建上传会话|Failed to start upload|アップロードを開始できません'))
      session=sessionPath(createdId,true)
      const rawOff=r.headers.get('Upload-Offset')
      offset=rawOff!==null?parseOffset(r,file.size):Number(data.offset??0)
      lastOffset=offset
      saveStamp(createdId,file,true)
      if(offset===file.size&&(r.headers.get('Upload-File-Id')||'').trim())completed=true
      if(!alive(seq))return
     }else{
      setStatus('↻ '+t('正在核对服务端进度…|Checking server offset…|サーバー位置を確認中…'))
      const synced=await alignOffset(seq,signal)
      if(!alive(seq))return
      offset=synced.offset;completed=synced.completed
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
        needAlign=false
        if(completed||offset>=file.size)break
       }catch(headErr){
        if(!alive(seq))return
        noteRetryAfter(headErr)
        if(isAutoRetryableError(headErr)&&retries<maxRetries){
         const wait=retryWaitMs(headErr,retries,retryNotBefore)
         retries++
         setStatus(waitRetryText(Math.max(1,Math.ceil(wait/1000)),retries))
         await sleep(wait,signal)
         if(!alive(seq))return
         continue
        }
        throw headErr
       }
      }
      const end=Math.min(offset+chunkSize,file.size)
      const chunk=file.slice(offset,end)
      const checksum=isTus?await sha1Header(chunk):{}
      if(!alive(seq))return
      try{
       const r=await response(session,'PATCH',chunk,{...tusHeader(),'Upload-Offset':String(offset),'Content-Type':'application/offset+octet-stream',...checksum},signal)
       if(!alive(seq))return
       retries=0;retryNotBefore=0
       const position=parseOffset(r,file.size)
       if(position!==end)throw Error(t('上传位置不一致，请重试|Upload offset mismatch. Retry.|転送位置が一致しません'))
       offset=position;lastOffset=offset;report(offset/file.size)
       if(offset===file.size&&(r.headers.get('Upload-File-Id')||'').trim())completed=true
      }catch(err){
       if(!alive(seq))return
       noteRetryAfter(err)
       if(err instanceof ApiError&&err.status===409){
        const synced=await alignOffset(seq,signal)
        if(!alive(seq))return
        if(synced.completed){offset=file.size;completed=true;break}
        if(synced.offset!==offset){offset=synced.offset;continue}
        if(end<file.size&&retries<maxRetries){
         const wait=retryWaitMs(err,retries,retryNotBefore)
         retries++
         setStatus(waitRetryText(Math.max(1,Math.ceil(wait/1000)),retries))
         await sleep(wait,signal)
         if(!alive(seq))return
         needAlign=true
         continue
        }
        throw err
       }
       if(isAutoRetryableError(err)&&retries<maxRetries){
        const wait=retryWaitMs(err,retries,retryNotBefore)
        retries++
        setStatus(waitRetryText(Math.max(1,Math.ceil(wait/1000)),retries))
        await sleep(wait,signal)
        if(!alive(seq))return
        needAlign=true
        continue
       }
       throw err
      }
     }
     if(!alive(seq))return
     if(!completed){
      try{
       await response(session+'/complete','POST',{},tusHeader(),signal)
       if(!alive(seq))return
      }catch(compErr){
       if(!alive(seq))return
       noteRetryAfter(compErr)
       if(isUncertainOutcome(compErr)&&Date.now()>=retryNotBefore){
        try{
         const synced=await alignOffset(seq,signal)
         if(!alive(seq))return
         if(synced.completed)completed=true
         else throw compErr
        }catch(headErr){
         if(!alive(seq))return
         noteRetryAfter(headErr)
         if(headErr instanceof ApiError&&(headErr.status===410||headErr.status===401||headErr.status===403||isNonTransient503(headErr)))throw headErr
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
    activeTasks.delete(ctl)
    bar.remove()
    setStatus('✓ '+t(done))
    ops.replaceChildren(btn('×',()=>{line.remove();pruneTasksBox();syncDuplicateTaskLabels()},'icon',closeText))
    window.dispatchEvent(new Event('fileschanged'))
   }catch(e){
    if(seq===runSeq){running=false;controller=null}
    if(!alive(seq))return
    noteRetryAfter(e)
    if(e instanceof ApiError&&e.status===410){forget();session='';lastOffset=0;retryNotBefore=0}
    const info=describeUploadError(e,!!session)
    waitingOnline=info.kind==='transient'
    setStatus('! '+info.text,true)
    renderRecoveryActions(seq,info,e)
   }
  }
  return run
 })
 void (async()=>{
  for(const run of queue){
   if(epoch!==queueEpoch||state.user!==owner)break
   await run()
  }
 })()
}
export function uploadMenu(parent:string,create:Action){
 const d=modal('上传|Upload|アップロード')
 const choose=(fn:Action)=>()=>{d.close();return fn()}
 d.append(btn(upload,choose(()=>pick(parent))),btn('上传文件夹|Upload folder|フォルダをアップロード',choose(()=>pick(parent,true))),btn('拍照上传|Camera|カメラ',choose(()=>pick(parent,false,true))),btn('新建文件夹|New folder|新規フォルダ',choose(create)))
}
