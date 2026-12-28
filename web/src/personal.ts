// SPDX-License-Identifier: AGPL-3.0-only
import {connections} from './access'
import {canResume, cancelUploadSession, resumeTransfer} from './upload'
import {attachImageCropPicker, formatTermsConsent} from './pages'
import {renderQR} from './qr'
import {api, post, patch, del, list, response, id, query, base, ApiError, type Data, type User} from './api'
import {
  h, div, row, card, btn, link, go, form, input, field, itemField,
  title, hint, t, state, toast, fail, message, load, modal, ask, copyStrict, facts,
  size, date, appearance, userAvatar, labels, save, remove, done, empty, back, refresh, type Child
} from './ui'

import {password, oauth, providerName, verified} from './auth'
export const sections:Data={settings:'个人设置|Settings|個人設定',notifications:'通知中心|Notifications|通知',uploads:'上传记录|Transfers|転送',devices:'设备访问|Device access|デバイス',connections:'外部存储|External storage|外部ストレージ'}
const session='登录设备|Sessions|セッション',security='二次验证|Two-step verification|二段階認証',reauthLabel='重新验证|Verify identity|再認証'
const verifyReturnKey='drive.verify.return',postLoginKey='drive.postLogin'
const safeInternalRoute=(p:string)=>/^(settings|files|notifications|space|links|recent|favorites|trash|shared|uploads|verify)$/.test(p)?p:''
export function saveVerifyReturn(path='settings'){
 const safe=safeInternalRoute(path)||'settings'
 try{sessionStorage.setItem(verifyReturnKey,safe)}catch{}
}
export function readVerifyReturn(){
 try{return safeInternalRoute(sessionStorage.getItem(verifyReturnKey)||'')||'settings'}catch{return 'settings'}
}
export function clearVerifyReturn(){
 try{sessionStorage.removeItem(verifyReturnKey)}catch{}
}
export function savePostLogin(path:string){
 const safe=safeInternalRoute(path)
 if(!safe)return
 try{sessionStorage.setItem(postLoginKey,safe)}catch{}
}
export function consumePostLogin(){
 try{
  const raw=sessionStorage.getItem(postLoginKey)||''
  sessionStorage.removeItem(postLoginKey)
  return safeInternalRoute(raw)
 }catch{return ''}
}
function notifyUnreadChanged(uid:string,unread:number,extra?:{type?:'read'|'read_all'|'sync';itemId?:string;refreshList?:boolean;source?:'local'|'sse'|'tab'|'poll'}){
 if(!uid||state.user?.id!==uid)return
 const clean=Number.isFinite(unread)&&unread>0?Math.floor(unread):0
 state.user.unreadNotifications=clean
 window.dispatchEvent(new CustomEvent('notificationschanged',{detail:{uid,unread:clean,...extra}}))
}
export type NotifSyncMode='idle'|'sse'|'polling'|'reconnecting'
const notifChannelName='untitleddrive.notifications.v1'
const notifStorageKey='drive.notif.sync.v1'
const notifTabId=Math.random().toString(36).slice(2)+Date.now().toString(36)
const sseBackoffMs=[2000,5000,10000,20000,30000]
const pollFallbackMs=30000

interface NotifCrossTabMessage{
 uid:string
 tabId:string
 type:'read'|'read_all'|'sync'|'logout'
 unread?:number
 itemId?:string
 ts:number
}

function createNotificationSync(){
 let activeUid=''
 let activeRole=''
 let mode:NotifSyncMode='idle'
 let es:EventSource|null=null
 let bc:BroadcastChannel|null=null
 let reconnectTimer=0
 let pollTimer=0
 let coalesceTimer=0
 let failCount=0
 let lastKnownId=''
 let wasDisconnected=false
 let checkingAuth=false
 let listenersBound=false

 const setMode=(next:NotifSyncMode)=>{
  if(mode===next)return
  mode=next
  window.dispatchEvent(new CustomEvent('notificationssyncstate',{detail:{uid:activeUid,mode}}))
 }

 const clearTimers=()=>{
  if(reconnectTimer){clearTimeout(reconnectTimer);reconnectTimer=0}
  if(pollTimer){clearInterval(pollTimer);pollTimer=0}
  if(coalesceTimer){clearTimeout(coalesceTimer);coalesceTimer=0}
 }

 const closeES=()=>{
  if(es){try{es.close()}catch{};es=null}
 }

 const dispatchRefresh=(uid:string,source:'sse'|'tab'|'poll',unread?:number)=>{
  if(!uid||uid!==activeUid||state.user?.id!==uid)return
  if(typeof unread==='number'&&Number.isFinite(unread)){
   notifyUnreadChanged(uid,unread,{refreshList:true,source})
  }else{
   window.dispatchEvent(new CustomEvent('notificationschanged',{detail:{uid,sync:true,refreshList:true,source}}))
  }
 }

 const scheduleCoalescedRefresh=(uid:string,source:'sse'|'poll')=>{
  if(!uid||uid!==activeUid||state.user?.id!==uid)return
  if(coalesceTimer)return
  coalesceTimer=window.setTimeout(()=>{
   coalesceTimer=0
   dispatchRefresh(uid,source)
  },250)
 }

 const verifyAuthAndSession=async(expectedUid:string,expectedRole:string)=>{
  if(checkingAuth||!expectedUid||expectedUid!==activeUid)return
  checkingAuth=true
  try{
   const fresh=await api<User>('/me')
   if(expectedUid!==activeUid)return
   if(fresh.id!==expectedUid||fresh.role!==expectedRole){
    stop()
    state.user=fresh
    state.refresh()
    return
   }
   if(typeof fresh.unreadNotifications==='number')notifyUnreadChanged(expectedUid,fresh.unreadNotifications)
  }catch(e){
   if(e instanceof ApiError&&e.status===401){
    stop()
    window.dispatchEvent(new Event('expired'))
   }
  }finally{
   checkingAuth=false
  }
 }

 const probeUnreadOnce=async(expectedUid:string,refreshList:boolean):Promise<boolean>=>{
  if(!expectedUid||expectedUid!==activeUid||state.user?.id!==expectedUid)return false
  try{
   const r=await api('/notifications?limit=1')
   if(expectedUid!==activeUid||state.user?.id!==expectedUid)return false
   const items:Data[]=Array.isArray(r.items)?r.items:[]
   const topId=items[0]?.id?String(items[0].id):''
   const changed=Boolean(topId&&topId!==lastKnownId)
   if(topId&&/^\d+$/.test(topId))lastKnownId=topId
   if(typeof r.unread==='number'){
    if(refreshList||changed)notifyUnreadChanged(expectedUid,r.unread,{refreshList:true,source:'poll'})
    else notifyUnreadChanged(expectedUid,r.unread,{source:'poll'})
   }
   return true
  }catch(e){
   if(e instanceof ApiError&&e.status===401){
    stop()
    return false
   }
   return false
  }
 }

 const startPolling=()=>{
  if(!activeUid||pollTimer)return
  if(mode!=='reconnecting')setMode('polling')
  pollTimer=window.setInterval(()=>{
   if(!activeUid||document.hidden||navigator.onLine===false)return
   void probeUnreadOnce(activeUid,false)
  },pollFallbackMs)
 }

 const stopPolling=()=>{
  if(pollTimer){clearInterval(pollTimer);pollTimer=0}
 }

 const scheduleReconnect=()=>{
  if(!activeUid||reconnectTimer)return
  const delay=sseBackoffMs[Math.min(failCount,sseBackoffMs.length-1)]
  failCount=Math.min(failCount+1,sseBackoffMs.length)
  reconnectTimer=window.setTimeout(()=>{
   reconnectTimer=0
   if(!activeUid)return
   if(navigator.onLine===false){scheduleReconnect();return}
   connectSSE()
  },delay)
 }

 const connectSSE=()=>{
  if(!activeUid)return
  if(typeof EventSource==='undefined'){
   startPolling()
   return
  }
  closeES()
  const myUid=activeUid
  const myRole=activeRole
  const url=base+'/notifications/stream'+(lastKnownId?'?after='+id(lastKnownId):'')
  let stream:EventSource
  try{
   stream=new EventSource(url,{withCredentials:true})
  }catch{
   startPolling()
   return
  }
  es=stream
  stream.addEventListener('ready',ev=>{
   if(es!==stream||activeUid!==myUid||state.user?.id!==myUid){try{stream.close()}catch{};return}
   let d:Data={}
   try{d=JSON.parse((ev as MessageEvent).data||'{}')}catch{return}
   if(d.uid&&String(d.uid)!==myUid)return
   if(d.role&&state.user?.role&&String(d.role)!==state.user.role){
    closeES()
    void verifyAuthAndSession(myUid,myRole)
    return
   }
   const prevId=lastKnownId
   const nextId=typeof d.latestId==='string'&&/^\d+$/.test(d.latestId)&&d.latestId!=='0'?d.latestId:''
   if(nextId)lastKnownId=nextId
   const needCatchUp=wasDisconnected||d.missed===true||Boolean(prevId&&nextId&&nextId!==prevId)
   wasDisconnected=false
   failCount=0
   stopPolling()
   setMode('sse')
   if(typeof d.unread==='number'){
    notifyUnreadChanged(myUid,d.unread,{refreshList:needCatchUp,source:'sse'})
   }else if(needCatchUp){
    dispatchRefresh(myUid,'sse')
   }
  })
  stream.addEventListener('notification',ev=>{
   if(es!==stream||activeUid!==myUid||state.user?.id!==myUid)return
   let d:Data={}
   try{d=JSON.parse((ev as MessageEvent).data||'{}')}catch{return}
   if(d.uid&&String(d.uid)!==myUid)return
   if(typeof d.latestId==='string'&&/^\d+$/.test(d.latestId)&&d.latestId!=='0'){
    lastKnownId=d.latestId
   }
   if(d.reason==='read'&&typeof d.unread==='number'){
    notifyUnreadChanged(myUid,d.unread,{refreshList:true,source:'sse'})
    return
   }
   scheduleCoalescedRefresh(myUid,'sse')
  })
  stream.addEventListener('auth_invalid',()=>{
   if(es!==stream)return
   closeES()
   clearTimers()
   setMode('idle')
   void verifyAuthAndSession(myUid,myRole)
  })
  stream.onerror=()=>{
   if(es!==stream)return
   closeES()
   if(activeUid!==myUid||state.user?.id!==myUid)return
   wasDisconnected=true
   setMode('reconnecting')
   void probeUnreadOnce(myUid,false).then(ok=>{
    if(activeUid!==myUid||state.user?.id!==myUid)return
    if(!ok&&!activeUid)return
    startPolling()
    scheduleReconnect()
   })
  }
 }

 const handleCrossTab=(raw:unknown)=>{
  if(!raw||typeof raw!=='object')return
  const msg=raw as Partial<NotifCrossTabMessage>
  if(!msg.uid||msg.tabId===notifTabId)return
  if(!activeUid||msg.uid!==activeUid||state.user?.id!==activeUid)return
  if(msg.type==='logout'){
   closeES()
   clearTimers()
   setMode('idle')
   void verifyAuthAndSession(activeUid,activeRole)
   return
  }
  if((msg.type==='read'||msg.type==='read_all')&&typeof msg.unread==='number'){
   notifyUnreadChanged(activeUid,msg.unread,{type:msg.type,itemId:msg.itemId,source:'tab'})
   return
  }
  if(msg.type==='sync'){
   dispatchRefresh(activeUid,'tab',typeof msg.unread==='number'?msg.unread:undefined)
  }
 }

 const onStorage=(ev:StorageEvent)=>{
  if(ev.key!==notifStorageKey||!ev.newValue)return
  try{handleCrossTab(JSON.parse(ev.newValue))}catch{}
 }

 const onVisibility=()=>{
  if(document.hidden||!activeUid||state.user?.id!==activeUid)return
  if(!es&&typeof EventSource!=='undefined'){
   if(reconnectTimer){clearTimeout(reconnectTimer);reconnectTimer=0}
   connectSSE()
  }else if(!es){
   void probeUnreadOnce(activeUid,true)
  }
 }

 const onOnline=()=>{
  if(!activeUid||state.user?.id!==activeUid)return
  if(!es&&typeof EventSource!=='undefined'){
   if(reconnectTimer){clearTimeout(reconnectTimer);reconnectTimer=0}
   failCount=0
   connectSSE()
  }else{
   void probeUnreadOnce(activeUid,true)
  }
 }

 const bindGlobalListeners=()=>{
  if(listenersBound)return
  listenersBound=true
  window.addEventListener('storage',onStorage)
  document.addEventListener('visibilitychange',onVisibility)
  window.addEventListener('online',onOnline)
  if(typeof BroadcastChannel!=='undefined'){
   try{
    bc=new BroadcastChannel(notifChannelName)
    bc.onmessage=ev=>handleCrossTab(ev.data)
   }catch{bc=null}
  }
 }

 const unbindGlobalListeners=()=>{
  if(!listenersBound)return
  listenersBound=false
  window.removeEventListener('storage',onStorage)
  document.removeEventListener('visibilitychange',onVisibility)
  window.removeEventListener('online',onOnline)
  if(bc){try{bc.close()}catch{};bc=null}
 }

 const emitCrossTab=(msg:NotifCrossTabMessage)=>{
  if(bc){
   try{bc.postMessage(msg);return}catch{}
  }
  try{
   localStorage.setItem(notifStorageKey,JSON.stringify(msg))
   localStorage.removeItem(notifStorageKey)
  }catch{}
 }

 const stop=()=>{
  closeES()
  clearTimers()
  unbindGlobalListeners()
  activeUid=''
  activeRole=''
  lastKnownId=''
  failCount=0
  wasDisconnected=false
  checkingAuth=false
  setMode('idle')
 }

 return {
  ensure(uid:string,role:string){
   if(!uid){stop();return}
   if(activeUid===uid&&activeRole===role){
    if(!es&&!pollTimer&&!reconnectTimer)connectSSE()
    return
   }
   stop()
   activeUid=uid
   activeRole=role
   bindGlobalListeners()
   connectSSE()
  },
  stop,
  getMode():NotifSyncMode{return mode},
  broadcastRead(uid:string,unread:number,itemId?:string){
   if(!uid||state.user?.id!==uid)return
   emitCrossTab({uid,tabId:notifTabId,type:itemId?'read':'read_all',unread,itemId,ts:Date.now()})
  },
  broadcastLogout(uid:string){
   if(!uid)return
   emitCrossTab({uid,tabId:notifTabId,type:'logout',ts:Date.now()})
  }
 }
}

export const notifSync=createNotificationSync()
let activeReauth:HTMLDialogElement|null=null
export function reauth(){
 if(activeReauth?.open)return
 const d=modal(reauthLabel,form(reauthLabel,async v=>{
  await post('/reauth',v)
  if(state.user){
   const uid=state.user.id
   try{
    const fresh=await api<User>('/me')
    if(state.user&&fresh.id===uid){
     Object.assign(state.user,fresh)
     if(typeof fresh.unreadNotifications==='number')notifyUnreadChanged(uid,fresh.unreadNotifications)
    }
   }catch{
    if(state.user&&state.user.id===uid)state.user.recentAuth=true
   }
  }
  d.close()
  window.dispatchEvent(new CustomEvent('reauthdone'))
  toast(t('身份验证已通过（10 分钟内有效），可继续当前操作。|Identity verified (valid for 10 minutes). You can continue your action.|本人確認が完了しました（10分間有効）。操作を続行してください。'))
 },password(),state.user?.totp&&itemField('code','text','',true)))
 activeReauth=d
 d.addEventListener('close',()=>{if(activeReauth===d)activeReauth=null},{once:true})
}
function showRecoveryCodesModal(codes:string[],mode:'enable'|'regenerate',onDone:()=>void){
 let plainText=codes.join('\n')
 const blobURLs:string[]=[]
 const listEl=h('ol','recoveryGrid')
 for(const code of codes){
  listEl.append(h('li','recoveryItem',h('code','recoveryCode',code)))
 }
 const notice=h('p','envNotice wrap',t(mode==='regenerate'
  ?'已生成新的 10 个一次性恢复码，原有恢复码已全部立即失效。关闭此窗口后无法再次查看明文，请立即保存。|10 new one-time recovery codes have been generated and all previous codes are immediately invalid. Plaintext codes cannot be viewed again after closing; save them now.|新しい使い捨て復旧コード10件を生成しました。以前のコードはすべて即時無効になりました。閉じると再表示できないため今すぐ保存してください。'
  :'二次验证已开启。以下 10 个一次性恢复码仅展示一次，关闭此窗口后无法再次查询明文；每个恢复码仅可使用一次。|Two-step verification is now enabled. These 10 one-time recovery codes are shown only once and cannot be viewed again after closing; each code works once.|二段階認証が有効になりました。以下の使い捨て復旧コード10件は一度しか表示されず、閉じると再表示できません。各コードは1回のみ有効です。'))
 notice.role='alert'
 const saveTxt=()=>{
  if(!plainText)return
  const url=URL.createObjectURL(new Blob([plainText+'\n'],{type:'text/plain;charset=utf-8'}))
  blobURLs.push(url)
  const a=h('a')
  a.href=url
  a.download='untitleddrive-recovery-codes.txt'
  a.click()
  setTimeout(()=>URL.revokeObjectURL(url),30000)
 }
 const actions=row(
  btn('复制全部恢复码|Copy all codes|すべてコピー',()=>copyStrict(plainText,'已复制恢复码|Recovery codes copied|復旧コードをコピーしました'),'outline'),
  btn('下载 .txt|Download .txt|テキスト保存',saveTxt,'outline'),
  btn('我已妥善保存，关闭|I have saved them, close|保存しました（閉じる）',()=>m.close(),'primary')
 )
 actions.classList.add('totpActions')
 const m=modal(mode==='regenerate'?'新的一次性恢复码|New recovery codes|新しい復旧コード':'请保存一次性恢复码|Save recovery codes|復旧コードを保存',notice,listEl,actions)
 m.addEventListener('close',()=>{
  for(const u of blobURLs)URL.revokeObjectURL(u)
  blobURLs.length=0
  plainText=''
  listEl.replaceChildren()
  onDone()
 },{once:true})
}
async function enroll(signal?:AbortSignal){
 let data:Data
 try{
  data=await post('/totp/start')
 }catch(e){
  if(e instanceof ApiError&&e.code==='reauth'){
   if(state.user)state.user.recentAuth=false
   toast(t('请先完成近期身份验证，通过后再次点击「开启验证」。|Verify your identity first, then click Enable again.|先に本人確認を完了してから、もう一度「有効化」を押してください。'))
   return
  }
  throw e
 }
 if(signal?.aborted)return
 let secret=String(data.secret||'')
 let uri=String(data.uri||'')
 if(!secret||!uri)throw Error(t('无法获取验证器绑定信息，请重试。|Unable to start authenticator enrollment. Please retry.|認証アプリの登録情報を取得できません。再試行してください。'))
 const qrSlot=h('div','qrBox')
 const svg=renderQR(uri,t('二次验证绑定二维码|Two-step verification setup QR code|二段階認証セットアップ用QRコード'))
 if(svg){
  qrSlot.append(svg)
 }else{
  qrSlot.append(h('p','muted wrap',t('无法生成二维码，请使用下方 Base32 密钥手动添加到验证器。|Unable to generate QR code. Add the Base32 key below manually in your authenticator app.|QRコードを生成できませんでした。下のBase32キーを認証アプリに手動入力してください。')))
 }
 const secretEl=h('code','wrap secretCode',secret)
 const manualBox=h('div','stack manualKeyBox',
  h('strong','',t('手动添加备用方式（Base32 密钥）|Manual backup (Base32 key)|手動入力用バックアップ（Base32キー）')),
  secretEl,
  row(btn('复制密钥|Copy key|キーをコピー',()=>copyStrict(secret,'已复制密钥|Setup key copied|キーをコピーしました'),'outline')),
  hint('参数：TOTP (SHA-1) · 6 位数字 · 30 秒步长|Settings: TOTP (SHA-1) · 6 digits · 30-second step|設定：TOTP (SHA-1)・6桁・30秒間隔')
 )
 const codeEl=input('code','text','')
 codeEl.inputMode='numeric'
 codeEl.autocomplete='one-time-code'
 codeEl.maxLength=6
 codeEl.pattern='[0-9]{6}'
 codeEl.placeholder='000000'
 const confirmForm=form('确认并开启二次验证|Verify & enable|確認して有効化',async v=>{
  const code=String(v.code||'').trim()
  const r=await post('/totp/confirm',{code})
  const codes=Array.isArray(r.recoveryCodes)?r.recoveryCodes.map(String):[]
  if(state.user){
   state.user.totp=true
   state.user.recoveryCodesRemaining=typeof r.remaining==='number'?r.remaining:codes.length
  }
  d.close()
  queueMicrotask(()=>showRecoveryCodesModal(codes,'enable',()=>state.refresh()))
 },field('第 2 步：输入验证器显示的 6 位验证码|Step 2: Enter the 6-digit code from your authenticator|ステップ2：認証アプリに表示された6桁コードを入力',codeEl,true))
 const d=modal(security,
  hint('第 1 步：使用验证器应用扫描下方二维码，或手动输入 Base32 密钥（二维码在本地生成，不外送或缓存）。|Step 1: Scan the QR code below with your authenticator app, or enter the Base32 key manually (generated locally; never sent externally or cached).|ステップ1：認証アプリで下のQRコードをスキャンするか、Base32キーを手動入力してください（端末内でローカル生成され、外部送信・保存されません）。'),
  qrSlot,
  manualBox,
  confirmForm
 )
 const cleanup=()=>{
  qrSlot.replaceChildren()
  secretEl.textContent=''
  codeEl.value=''
  secret=''
  uri=''
 }
 const onAbort=()=>{if(d.open)d.close();else cleanup()}
 signal?.addEventListener('abort',onAbort,{once:true})
 d.addEventListener('close',()=>{
  signal?.removeEventListener('abort',onAbort)
  cleanup()
 },{once:true})
}
async function rotateAuthenticator(user:User,signal?:AbortSignal){
 if(user.recentAuth===false){
  reauth()
  toast(t('请先完成近期身份验证，通过后再次点击「更换验证器」。|Verify your identity first, then click Switch authenticator again.|先に本人確認を完了してから、もう一度「認証アプリを変更」を押してください。'))
  return
 }
 let data:Data
 try{
  data=await post('/totp/rotate/start')
 }catch(e){
  if(e instanceof ApiError&&e.code==='reauth'){
   user.recentAuth=false
   toast(t('请先完成近期身份验证，通过后再次点击「更换验证器」。|Verify your identity first, then click Switch authenticator again.|先に本人確認を完了してから、もう一度「認証アプリを変更」を押してください。'))
   return
  }
  throw e
 }
 if(signal?.aborted){
  void del('/totp/rotate').catch(()=>{})
  return
 }
 let secret=String(data.secret||'')
 let uri=String(data.uri||'')
 if(!secret||!uri){
  void del('/totp/rotate').catch(()=>{})
  throw Error(t('无法获取新验证器绑定信息，原有验证器保持不变，请重试。|Unable to start authenticator switch. Your existing authenticator is unchanged; please retry.|新しい認証アプリの登録情報を取得できませんでした。現在の認証アプリは維持されています。再試行してください。'))
 }
 let confirmed=false
 const qrSlot=h('div','qrBox')
 const svg=renderQR(uri,t('新验证器绑定二维码|New authenticator setup QR code|新しい認証アプリ設定用QRコード'))
 if(svg){
  qrSlot.append(svg)
 }else{
  qrSlot.append(h('p','muted wrap',t('无法生成二维码，请使用下方 Base32 密钥手动添加到新验证器。|Unable to generate QR code. Add the Base32 key below manually in your new authenticator app.|QRコードを生成できませんでした。下のBase32キーを新しい認証アプリに手動入力してください。')))
 }
 const secretEl=h('code','wrap secretCode',secret)
 const manualBox=h('div','stack manualKeyBox',
  h('strong','',t('手动添加备用方式（Base32 密钥）|Manual backup (Base32 key)|手動入力用バックアップ（Base32キー）')),
  secretEl,
  row(btn('复制密钥|Copy key|キーをコピー',()=>copyStrict(secret,'已复制密钥|Setup key copied|キーをコピーしました'),'outline')),
  hint('参数：TOTP (SHA-1) · 6 位数字 · 30 秒步长|Settings: TOTP (SHA-1) · 6 digits · 30-second step|設定：TOTP (SHA-1)・6桁・30秒間隔')
 )
 const codeEl=input('code','text','')
 codeEl.inputMode='numeric'
 codeEl.autocomplete='one-time-code'
 codeEl.maxLength=6
 codeEl.pattern='[0-9]{6}'
 codeEl.placeholder='000000'
 const confirmForm=form('确认并更换验证器|Verify & switch authenticator|確認して変更する',async v=>{
  const code=String(v.code||'').trim()
  try{
   const r=await post('/totp/rotate/confirm',{code})
   confirmed=true
   user.totp=true
   if(typeof r.recoveryCodesRemaining==='number')user.recoveryCodesRemaining=r.recoveryCodesRemaining
   try{
    const fresh=await api<User>('/me')
    if(state.user&&fresh.id===user.id){
     Object.assign(state.user,fresh)
     if(typeof fresh.unreadNotifications==='number')notifyUnreadChanged(user.id,fresh.unreadNotifications)
    }
   }catch{}
   if(signal?.aborted)return
   if(d.open)d.close()
   state.refresh()
   queueMicrotask(()=>toast(t('已更换二次验证器，原有验证器已失效，当前剩余恢复码保持不变。|Authenticator switched. Your previous authenticator is now invalid and remaining recovery codes are preserved.|認証アプリを変更しました。旧認証アプリは無効になり、残りの復旧コードは保持されています。')))
  }catch(e){
   if(e instanceof ApiError&&e.code==='reauth')user.recentAuth=false
   throw e
  }
 },field('第 2 步：输入新验证器显示的 6 位验证码|Step 2: Enter the 6-digit code from your new authenticator|ステップ2：新しい認証アプリに表示された6桁コードを入力',codeEl,true))
 const cancelRow=h('div','row totpActions',btn('取消（保留原验证器）|Cancel (keep current)|キャンセル（現在の設定を維持）',()=>d.close(),'outline'))
 const d=modal('更换验证器|Switch authenticator|認証アプリを変更',
  h('p','envNotice wrap',t('无需先关闭当前二次验证。完成第 2 步确认前，原有验证器持续有效；取消、超时或失败都不会影响现有保护。更换成功后将保留当前剩余恢复码（如原设备可能泄露，请另行重新生成恢复码）。|No need to disable protection first. Your current authenticator stays valid until Step 2 succeeds; cancelling, timing out, or failing leaves existing settings untouched. Remaining recovery codes are preserved after switching (regenerate them separately if your old device may be compromised).|現在の二段階認証を先に無効化する必要はありません。ステップ2の確認が完了するまで旧認証アプリは有効で、キャンセルや失敗でも設定は維持されます。切り替え後も残りの復旧コードは保持されます（旧端末の紛失・漏洩が疑われる場合は別途再生成してください）。')),
  hint('第 1 步：用新验证器扫描下方二维码，或手动输入 Base32 密钥（二维码在本地生成，不外送或缓存）。|Step 1: Scan the QR code below with your new authenticator app, or enter the Base32 key manually (generated locally; never sent externally or cached).|ステップ1：新しい認証アプリで下のQRコードをスキャンするか、Base32キーを手動入力してください（端末内でローカル生成され、外部送信・保存されません）。'),
  qrSlot,
  manualBox,
  confirmForm,
  cancelRow
 )
 const cleanup=()=>{
  qrSlot.replaceChildren()
  secretEl.textContent=''
  codeEl.value=''
  secret=''
  uri=''
  if(!confirmed&&state.user?.id===user.id){
   void del('/totp/rotate').catch(()=>{})
  }
 }
 const onAbort=()=>{if(d.open)d.close();else cleanup()}
 signal?.addEventListener('abort',onAbort,{once:true})
 d.addEventListener('close',()=>{
  signal?.removeEventListener('abort',onAbort)
  cleanup()
 },{once:true})
}
function confirmRegenerateRecoveryCodes(user:User){
 const titleText='重新生成恢复码|Regenerate recovery codes|復旧コードを再生成'
 const d=modal(titleText,
  h('p','wrap',t('重新生成将创建 10 个新的一次性恢复码并立即作废全部旧恢复码（需 10 分钟内近期身份验证）。新恢复码仅展示一次，不提供旧码明文查询。|Regenerating creates 10 new one-time recovery codes and immediately invalidates all previous codes (requires recent authentication within 10 minutes). New codes are shown only once; old codes cannot be retrieved.|再生成すると新しい復旧コード10件が作成され、以前のコードはすべて即時無効になります（10分以内の本人確認が必要）。新しいコードは一度だけ表示されます。')),
  h('div','row totpActions',
   btn('取消|Cancel|キャンセル',()=>d.close(),'outline'),
   btn('确认重新生成|Regenerate now|再生成する',async()=>{
    if(user.recentAuth===false){
     d.close()
     reauth()
     toast(t('请先完成近期身份验证，通过后再次重新生成恢复码。|Verify your identity first, then regenerate recovery codes again.|先に本人確認を完了してから、再度復旧コードを再生成してください。'))
     return
    }
    try{
     const r=await post('/totp/recovery')
     const codes=Array.isArray(r.recoveryCodes)?r.recoveryCodes.map(String):[]
     user.recoveryCodesRemaining=typeof r.remaining==='number'?r.remaining:codes.length
     d.close()
     queueMicrotask(()=>showRecoveryCodesModal(codes,'regenerate',()=>state.refresh()))
    }catch(e){
     if(e instanceof ApiError&&e.code==='reauth'){
      user.recentAuth=false
      d.close()
      activeReauth?.querySelector<HTMLElement>('input,button')?.focus()
      toast(t('请先完成近期身份验证，通过后再次重新生成恢复码。|Verify your identity first, then regenerate recovery codes again.|先に本人確認を完了してから、再度復旧コードを再生成してください。'))
      return
     }
     throw e
    }
   },'danger')
  )
 )
}
function confirmDisableTotp(user:User){
 const d=modal(security,
  h('p','wrap',t('确定关闭账号二次验证？关闭后将清除所有剩余恢复码并注销其他设备（需 10 分钟内近期身份验证）。|Disable two-step verification? Remaining recovery codes will be cleared and other sessions signed out (requires recent authentication within 10 minutes).|二段階認証を無効化しますか？残りの復旧コードは削除され、他の端末からログアウトされます（10分以内の本人確認が必要）。')),
  h('div','row totpActions',
   btn('取消|Cancel|キャンセル',()=>d.close(),'outline'),
   btn('确认关闭|Disable|無効化',async()=>{
    if(user.recentAuth===false){
     d.close()
     reauth()
     toast(t('请先完成近期身份验证，通过后再次关闭二次验证。|Verify your identity first, then disable two-step verification again.|先に本人確認を完了してから、再度二段階認証を無効化してください。'))
     return
    }
    try{
     await del('/totp')
     user.totp=false
     user.recoveryCodesRemaining=0
     d.close()
     await refresh()
    }catch(e){
     if(e instanceof ApiError&&e.code==='reauth'){
      user.recentAuth=false
      d.close()
      activeReauth?.querySelector<HTMLElement>('input,button')?.focus()
      toast(t('请先完成近期身份验证，通过后再次关闭二次验证。|Verify your identity first, then disable two-step verification again.|先に本人確認を完了してから、再度二段階認証を無効化してください。'))
      return
     }
     throw e
    }
   },'danger')
  )
 )
}
const extNames:Record<string,string>={
 pdf:'PDF 文档|PDF documents|PDF文書',
 doc:'Word 文档|Word documents|Word文書',docx:'Word 文档|Word documents|Word文書',
 xls:'Excel 表格|Excel spreadsheets|Excel表計算',xlsx:'Excel 表格|Excel spreadsheets|Excel表計算',
 ppt:'演示文稿|Presentations|プレゼン資料',pptx:'演示文稿|Presentations|プレゼン資料',
 odt:'开放文档|OpenDocument text|ODT文書',ods:'开放表格|OpenDocument sheets|ODS表計算',odp:'开放演示文稿|OpenDocument slides|ODP資料',
 txt:'纯文本|Plain text|テキスト',md:'Markdown 文档|Markdown documents|Markdown文書',
 csv:'CSV 表格|CSV tables|CSVデータ',json:'JSON 数据|JSON data|JSONデータ',xml:'XML 文档|XML files|XMLファイル',
 yaml:'YAML 配置|YAML files|YAMLファイル',yml:'YAML 配置|YAML files|YAMLファイル',
 html:'HTML 网页|HTML pages|HTMLファイル',htm:'HTML 网页|HTML pages|HTMLファイル',css:'CSS 样式|CSS stylesheets|CSSファイル',
 js:'JavaScript 脚本|JavaScript files|JavaScriptファイル',mjs:'JavaScript 脚本|JavaScript files|JavaScriptファイル',
 ts:'TypeScript / TS 媒体|TypeScript / TS streams|TypeScript / TSファイル',tsx:'TypeScript JSX|TypeScript JSX|TypeScript JSX',jsx:'JavaScript JSX|JavaScript JSX|JavaScript JSX',
 py:'Python 脚本|Python scripts|Pythonスクリプト',go:'Go 源码|Go source|Goソース',rs:'Rust 源码|Rust source|Rustソース',
 java:'Java 源码|Java source|Javaソース',sh:'Shell 脚本|Shell scripts|シェルスクリプト',sql:'SQL 脚本|SQL scripts|SQLファイル',log:'日志文件|Log files|ログファイル',
 svg:'SVG 矢量图（纯文本）|SVG graphics (plain text)|SVG画像（テキスト）',
 png:'PNG 图片|PNG images|PNG画像',jpg:'JPEG 图片|JPEG images|JPEG画像',jpeg:'JPEG 图片|JPEG images|JPEG画像',
 webp:'WebP 图片|WebP images|WebP画像',gif:'GIF 动图|GIF images|GIF画像',bmp:'BMP 位图|BMP images|BMP画像',
 ico:'图标文件|Icons|アイコン',heic:'HEIC 图片|HEIC images|HEIC画像',heif:'HEIF 图片|HEIF images|HEIF画像',avif:'AVIF 图片|AVIF images|AVIF画像',
 mp4:'MP4 视频|MP4 videos|MP4動画',mkv:'MKV 视频|MKV videos|MKV動画',webm:'WebM 视频|WebM videos|WebM動画',
 mov:'QuickTime 视频|QuickTime videos|QuickTime動画',m4v:'M4V 视频|M4V videos|M4V動画',avi:'AVI 视频|AVI videos|AVI動画',
 mp3:'MP3 音频|MP3 audio|MP3音声',flac:'FLAC 无损音频|FLAC lossless audio|FLAC音声',wav:'WAV 音频|WAV audio|WAV音声',
 ogg:'OGG 音频|OGG audio|OGG音声',m4a:'M4A 音频|M4A audio|M4A音声',aac:'AAC 音频|AAC audio|AAC音声',opus:'Opus 音频|Opus audio|Opus音声',
 zip:'ZIP 压缩包|ZIP archives|ZIP圧縮',tar:'TAR 归档|TAR archives|TARアーカイブ',gz:'GZip 压缩包|GZip archives|GZip圧縮',
 tgz:'TAR.GZ 压缩包|TAR.GZ archives|TAR.GZ圧縮','7z':'7-Zip 压缩包|7-Zip archives|7-Zip圧縮',rar:'RAR 压缩包|RAR archives|RAR圧縮',
 xz:'XZ 压缩包|XZ archives|XZ圧縮',bz2:'BZip2 压缩包|BZip2 archives|BZip2圧縮',
 epub:'EPUB 电子书|EPUB ebooks|EPUB電子書籍',iso:'光盘镜像|Disc images|ディスクイメージ',dmg:'磁盘映像|Disk images|ディスクイメージ',apk:'Android 安装包|Android packages|Androidパッケージ'
}
function formatExtGroupName(rawExt:unknown){
 const ext=typeof rawExt==='string'?rawExt.trim().toLowerCase():''
 if(!ext)return t('无扩展名文件|Files without extension|拡張子なし')
 if(Object.hasOwn(extNames,ext))return `${t(extNames[ext])} (.${ext})`
 const upper=ext.toUpperCase()
 return `${upper} ${t('文件|files|ファイル')} (.${ext})`
}
function numOrNull(v:unknown):number|null{
 return typeof v==='number'&&Number.isFinite(v)&&v>=0?v:null
}
function fmtBytesOrUnknown(v:number|null){
 return v===null?t('未知|Unknown|不明'):size(v)
}
function fmtFileCount(v:unknown){
 const n=numOrNull(v)
 if(n===null)return t('未知|Unknown|不明')
 const count=Math.trunc(n)
 return `${count} ${count===1?t('个文件|file|件'):t('个文件|files|件')}`
}
function returnRouteLabel(route:string){
 if(route==='settings')return t('返回个人设置|Back to Settings|個人設定へ戻る')
 if(route==='files')return t('返回我的文件|Back to My files|マイファイルへ戻る')
 return t(back)
}
function verifyEmailView(user:User,signal?:AbortSignal){
 const uid=user.id
 const returnTo=readVerifyReturn()
 const box=div()
 const goReturn=()=>{clearVerifyReturn();go(returnTo)}
 let showForm=!(user.verified&&user.email)
 let userOpenedForm=false
 let renderedFormKey=''
 let justVerifiedEmail=''
 const emailEl=input('email','email',user.email||'')
 emailEl.autocomplete='email'
 emailEl.placeholder='name@example.com'
 const codeEl=input('code','text','')
 codeEl.inputMode='numeric'
 codeEl.maxLength=6
 codeEl.autocomplete='one-time-code'
 codeEl.placeholder=t('6 位数字验证码|6-digit verification code|6桁の確認コード')
 const statusMsg=h('div','verifyBanner')
 const errBox=h('div','error');errBox.role='alert'
 const infoBox=h('p','envNotice wrap');infoBox.hidden=true
 const formHost=div()

 const renderBanner=()=>{
  const cur=state.user
  if(!cur||cur.id!==uid){
   statusMsg.replaceChildren(
    h('p','error snapAlert wrap',t('登录状态已失效或账号已切换，请重新登录后再验证邮箱。|Your session expired or the account changed. Sign in again to verify your email.|ログイン状態が失効したかアカウントが切り替わりました。再ログインしてください。')),
    row(btn('重新登录|Sign in again|再ログイン',()=>{
     state.user=undefined
     savePostLogin('verify')
     go('login')
    },'primary'))
   )
   return
  }
  const kids:Child[]=[]
  const tag=h('span','stateTag'+(cur.verified&&cur.email?'':' warn'),t(cur.verified&&cur.email?'✓ 邮箱已验证|✓ Email verified|✓ メール確認済み':'! 邮箱未验证|! Email not verified|! メール未確認'))
  kids.push(row(
   h('strong','',t('当前绑定邮箱|Current email|現在のメールアドレス')+'：'+(cur.email||t('未设置|Not set|未設定'))),
   tag
  ))
  if(justVerifiedEmail){
   kids.push(h('p','envNotice wrap',t('已由服务端确认验证完成：|Confirmed by server: |サーバーで確認が完了しました：')+justVerifiedEmail))
  }
  if(cur.emailVerificationAvailable===false){
   kids.push(h('p','error snapAlert wrap',t('站点当前未开启邮件服务，暂无法发送或完成邮箱验证码校验。请联系管理员开启邮件服务后重试。|Email service is currently disabled on this site. Verification codes cannot be sent or confirmed until an administrator enables SMTP.|このサイトでは現在メールサービスが無効のため、確認コードの送信・検証はできません。管理者に有効化を依頼してください。')))
  }else if(cur.recentAuth===false){
   kids.push(card(
    h('p','wrap',t('! 需要近期身份验证：发送验证码与确认邮箱均要求 10 分钟内重新验证密码（及二次验证）。完成验证后将留在当前页面，保留已填内容与返回位置。|! Recent authentication required: sending and confirming email codes requires verifying your password (and two-step code if enabled) within the last 10 minutes. You will stay on this page with your inputs and return location preserved.|! 直近の本人確認が必要です。コード送信と確認には10分以内のパスワード確認（設定済みの場合は二段階認証も）が必要です。入力内容と戻り先を保持したままこのページに留まります。')),
    row(btn('先重新验证身份|Verify identity now|先に本人確認を行う',()=>reauth(),'primary'))
   ))
  }else if(cur.recentAuth===true){
   kids.push(hint('✓ 近期身份验证有效（10 分钟内有效），可直接发送并确认验证码。|✓ Recent authentication is active (10-minute window). You can send and confirm a verification code.|✓ 直近の本人確認は有効です（10分間）。そのまま確認コードを送信・検証できます。'))
  }
  statusMsg.replaceChildren(...kids.filter((x):x is Node=>x instanceof Node))
 }

 const renderForm=(force=false)=>{
  const cur=state.user
  const smtpOff=cur?.emailVerificationAvailable===false
  const key=!cur||cur.id!==uid?'unauth':(!showForm&&cur.verified&&cur.email?'verified':`form:${smtpOff}`)
  if(!force&&key===renderedFormKey)return
  renderedFormKey=key
  if(!cur||cur.id!==uid){formHost.replaceChildren();return}
  if(!showForm&&cur.verified&&cur.email){
   formHost.replaceChildren(row(
    btn(returnRouteLabel(returnTo),goReturn,'primary'),
    btn('验证或更换其他邮箱|Verify or change email|別のメールを確認・変更',()=>{userOpenedForm=true;showForm=true;renderForm()},'outline')
   ))
   return
  }
  const sendBtn=btn('发送验证码|Send code|コード送信',async()=>{
   errBox.textContent='';infoBox.hidden=true
   const target=emailEl.value.trim()
   emailEl.value=target
   if(!target||!emailEl.reportValidity()){emailEl.focus();return}
   if(state.user?.recentAuth===false){
    errBox.textContent=t('请先完成近期身份验证后再发送验证码。|Complete recent identity verification before sending a code.|先に本人確認を完了してから確認コードを送信してください。')
    reauth()
    return
   }
   try{
    await verified('email','/email/send',{email:target,purpose:'verify'})
    if(signal?.aborted||state.user?.id!==uid)return
    infoBox.hidden=false
    infoBox.textContent=t('验证码已发送（10 分钟内有效），请查收邮件并在下方输入 6 位验证码后手动提交确认。|Verification code sent (valid for 10 minutes). Check your inbox and submit the 6-digit code below.|確認コードを送信しました（10分間有効）。メールを確認し、下の入力欄に6桁コードを入力して確定してください。')
    toast(t('验证码已发送|Code sent|送信しました'))
    codeEl.focus()
   }catch(e){
    if(signal?.aborted)return
    if(e instanceof ApiError&&e.status===401){
     state.user=undefined
     renderBanner();renderForm()
     return
    }
    if(e instanceof ApiError&&e.code==='reauth'){
     if(state.user&&state.user.id===uid)state.user.recentAuth=false
     renderBanner()
     errBox.textContent=t('需要重新验证身份（10 分钟内有效），请在弹出的窗口验证后重试发送。|Recent authentication is required (10-minute window). Complete verification in the dialog and retry.|本人確認が必要です（10分間有効）。表示された画面で確認後に再送信してください。')
     return
    }
    if(e instanceof ApiError&&e.code==='smtp'){
     if(state.user&&state.user.id===uid)state.user.emailVerificationAvailable=false
     renderBanner();renderForm()
     return
    }
    errBox.textContent=message(e)
   }
  },'outline')
  if(smtpOff)sendBtn.disabled=true

  const submitBtn=h('button','primary',t('确认验证邮箱|Confirm email|メールアドレスを確認'))
  submitBtn.type='submit'
  if(smtpOff)submitBtn.disabled=true
  const f=h('form','stack',
   field(labels.email,emailEl,true),
   row(field(labels.code,codeEl,true),sendBtn),
   hint('请手动点击「确认验证邮箱」提交，不会在输入满 6 位时自动提交。|Submit manually with Confirm email; entering 6 digits does not auto-submit.|6桁入力しても自動送信されません。「メールアドレスを確認」を押して確定してください。'),
   infoBox,
   errBox,
   h('div','row verifyActions',submitBtn,btn(returnRouteLabel(returnTo),goReturn,'outline'))
  )
  f.onsubmit=async ev=>{
   ev.preventDefault()
   if(submitBtn.disabled)return
   errBox.textContent='';infoBox.hidden=true
   const target=emailEl.value.trim(),codeVal=codeEl.value.trim()
   emailEl.value=target;codeEl.value=codeVal
   if(!target||!emailEl.reportValidity()){emailEl.focus();return}
   if(!codeVal){
    errBox.textContent=t('请输入 6 位邮箱验证码。|Enter the 6-digit email verification code.|6桁の確認コードを入力してください。')
    codeEl.focus()
    return
   }
   if(state.user?.recentAuth===false){
    errBox.textContent=t('请先完成近期身份验证后再提交确认。|Complete recent identity verification before confirming.|先に本人確認を完了してから確定してください。')
    reauth()
    return
   }
   submitBtn.disabled=true
   try{
    await post('/email/verify',{email:target,code:codeVal})
    if(signal?.aborted)return
    const fresh=await api<User>('/me','GET',undefined,signal)
    if(signal?.aborted)return
    if(state.user&&fresh.id===uid){
     Object.assign(state.user,fresh)
     if(typeof fresh.unreadNotifications==='number')notifyUnreadChanged(uid,fresh.unreadNotifications)
    }
    if(fresh.verified){
     justVerifiedEmail=fresh.email||target
     codeEl.value=''
     showForm=false
     toast(t('邮箱已验证并已与服务端状态同步|Email verified and synced with server|メールアドレスを確認しサーバー状態を更新しました'))
     renderBanner()
     renderForm()
    }else{
     errBox.textContent=t('服务端尚未返回已验证状态，请刷新后重试。|The server has not confirmed verified status yet. Refresh and retry.|サーバーで確認済み状態が反映されませんでした。更新して再試行してください。')
    }
   }catch(e){
    if(signal?.aborted)return
    if(e instanceof ApiError&&e.status===401){
     state.user=undefined
     renderBanner();renderForm()
     return
    }
    if(e instanceof ApiError&&e.code==='reauth'){
     if(state.user&&state.user.id===uid)state.user.recentAuth=false
     renderBanner()
     errBox.textContent=t('近期身份验证已过期，请先完成弹出窗口中的身份验证，再点击确认（输入内容已保留）。|Recent authentication expired. Verify your identity in the dialog, then confirm again (your inputs are kept).|本人確認の有効期限が切れました。表示された画面で確認後に再度確定してください（入力は保持されています）。')
     return
    }
    if(e instanceof ApiError&&e.code==='forbidden'){
     errBox.textContent=t('验证码错误、已过期或与所填邮箱不匹配，请核对后重试或重新发送。|Verification code is invalid, expired, or does not match this email. Check and retry or send a new code.|確認コードが誤っているか期限切れ、またはメールアドレスと一致しません。確認するか再送信してください。')
     return
    }
    if(e instanceof ApiError&&e.code==='conflict'){
     errBox.textContent=t('该邮箱已被其他账号验证绑定，请更换其他邮箱。|This email address is already verified by another account. Use a different email.|このメールアドレスは別のアカウントで確認済みです。別のアドレスを指定してください。')
     return
    }
    if(e instanceof ApiError&&e.code==='smtp'){
     if(state.user&&state.user.id===uid)state.user.emailVerificationAvailable=false
     renderBanner();renderForm()
     return
    }
    errBox.textContent=message(e)
   }finally{
    if(submitBtn.isConnected&&state.user?.emailVerificationAvailable!==false)submitBtn.disabled=false
   }
  }
  formHost.replaceChildren(f)
 }

 window.addEventListener('reauthdone',()=>{
  if(signal?.aborted||state.user?.id!==uid)return
  errBox.textContent=''
  renderBanner()
 },{signal})

 const topRow=row(
  btn('← '+returnRouteLabel(returnTo),goReturn,'outline'),
  btn('刷新状态|Refresh status|状態を更新',async()=>{
   try{
    const fresh=await api<User>('/me','GET',undefined,signal)
    if(signal?.aborted||state.user?.id!==uid||fresh.id!==uid)return
    Object.assign(state.user,fresh)
    if(typeof fresh.unreadNotifications==='number')notifyUnreadChanged(uid,fresh.unreadNotifications)
    if(!emailEl.value&&fresh.email)emailEl.value=fresh.email
    renderBanner();renderForm()
   }catch(e){
    if(e instanceof ApiError&&e.status===401){state.user=undefined;renderBanner();renderForm();return}
    fail(e)
   }
  },'outline')
 )
 box.append(card(topRow,statusMsg,formHost))
 renderBanner()
 renderForm()
 // Refresh live /me state on entry so recentAuth & emailVerificationAvailable reflect current server state.
 void api<User>('/me','GET',undefined,signal).then(fresh=>{
  if(signal?.aborted||state.user?.id!==uid||fresh.id!==uid)return
  Object.assign(state.user,fresh)
  if(typeof fresh.unreadNotifications==='number')notifyUnreadChanged(uid,fresh.unreadNotifications)
  if(!emailEl.value&&fresh.email)emailEl.value=fresh.email
  if(fresh.verified&&fresh.email&&!justVerifiedEmail&&showForm&&!userOpenedForm&&!codeEl.value)showForm=false
  renderBanner();renderForm()
 }).catch(e=>{
  if(signal?.aborted)return
  if(e instanceof ApiError&&e.status===401){state.user=undefined;renderBanner();renderForm()}
 })
 return box
}
function notificationsView(user:User,signal?:AbortSignal){
 const uid=user.id
 const pageSize=20
 const box=div()
 let filter:'all'|'unread'='all'
 let items:Data[]=[]
 let unread=typeof user.unreadNotifications==='number'?user.unreadNotifications:0
 let hasMore=false
 let nextBefore=''
 let reqGen=0

 const summaryText=h('strong','')
 const syncTag=h('span','stateTag notifSyncTag')
 const renderSyncTag=()=>{
  const m=notifSync.getMode()
  if(m==='sse'){
   syncTag.className='stateTag poolTag notifSyncTag'
   syncTag.textContent='● '+t('实时同步|Live sync|リアルタイム同期')
  }else if(m==='reconnecting'){
   syncTag.className='stateTag warn notifSyncTag'
   syncTag.textContent='… '+t('重连中（查询兜底）|Reconnecting (query fallback)|再接続中（定期確認中）')
  }else{
   syncTag.className='stateTag unknown notifSyncTag'
   syncTag.textContent='↻ '+t('查询同步|Query sync|定期同期')
  }
 }
 renderSyncTag()
 window.addEventListener('notificationssyncstate',()=>{
  if(signal?.aborted||state.user?.id!==uid)return
  renderSyncTag()
 },{signal})
 const allBtn=btn('全部|All|すべて',()=>{if(filter!=='all'){filter='all';void fetchPage(false)}},'outline')
 const unreadBtn=btn('仅未读|Unread only|未読のみ',()=>{if(filter!=='unread'){filter='unread';void fetchPage(false)}},'outline')
 const markAllBtn=btn('全部标为已读|Mark all read|すべて既読',async()=>{
  const r=await patch('/notifications/all',{read:true})
  if(signal?.aborted||state.user?.id!==uid)return
  const nextUnread=typeof r.unread==='number'?r.unread:0
  unread=nextUnread
  notifyUnreadChanged(uid,nextUnread,{type:'read_all',source:'local'})
  notifSync.broadcastRead(uid,nextUnread)
  if(filter==='unread'){
   items=[];hasMore=false;nextBefore=''
  }else{
   items=items.map(it=>({...it,read:true}))
  }
  toast(t(done))
  renderList()
 },'outline')
 const reloadBtn=btn('刷新|Refresh|更新',()=>fetchPage(false),'outline')
 const bar=h('div','row notifBar',row(summaryText,syncTag),h('div','row end',allBtn,unreadBtn,markAllBtn,reloadBtn))
 const listHost=div()
 box.append(bar,listHost)

 const updateControls=()=>{
  allBtn.className=filter==='all'?'primary':'outline'
  allBtn.setAttribute('aria-pressed',String(filter==='all'))
  unreadBtn.className=filter==='unread'?'primary':'outline'
  unreadBtn.setAttribute('aria-pressed',String(filter==='unread'))
  markAllBtn.disabled=unread<=0
  summaryText.textContent=unread>0
   ?`${t('未读通知|Unread notifications|未読通知')}：${unread}`
   :t('全部通知已读|All notifications read|未読通知はありません')
 }

 const renderList=()=>{
  updateControls()
  if(!items.length){
   if(filter==='unread'&&unread>0){
    listHost.replaceChildren(card(
     hint(`${t('当前页未读已处理完，仍有未读通知|This page is cleared; remaining unread notifications|このページの未読は処理済みです（残り未読）')}：${unread}`),
     row(
      btn('加载剩余未读|Load remaining unread|残りの未読を読み込む',()=>fetchPage(false),'primary'),
      btn('查看全部通知|View all notifications|すべての通知を表示',()=>{filter='all';void fetchPage(false)},'outline')
     )
    ))
    return
   }
   listHost.replaceChildren(card(
    hint(filter==='unread'
     ?'当前没有未读通知。|You have no unread notifications.|未読の通知はありません。'
     :'暂无站内通知。系统公告或站点页面发布通知后会显示在这里。|No notifications yet. Site announcements and page updates will appear here.|通知はまだありません。サイト更新や重要なお知らせがここに表示されます。'),
    filter==='unread'?row(btn('查看全部通知|View all notifications|すべての通知を表示',()=>{filter='all';void fetchPage(false)},'outline')):null
   ))
   return
  }
  const nodes:Child[]=items.map(r=>{
   const isRead=!!r.read
   const itemId=String(r.id||'')
   const tag=h('span','stateTag'+(isRead?' unknown':''),t(isRead?'✓ 已读|✓ Read|✓ 既読':'● 未读|● Unread|● 未読'))
   const head=row(tag,h('small','muted',date(String(r.createdAt||''))))
   const msgText=String(r.message||'')
   const body=h('p','wrap',msgText)
   let gotoBtn:HTMLButtonElement|null=null
   if(/我的分享|分享链接/.test(msgText))gotoBtn=btn('前往我的分享|Open My Links|共有リンクを開く',()=>go('links'),'outline')
   else if(/共享了文件夹|共享文件夹/.test(msgText))gotoBtn=btn('前往与我共享|Open Shared|共有フォルダを開く',()=>go('shared'),'outline')
   else if(/等待审核/.test(msgText)&&(user.role==='admin'||user.role==='superadmin'))gotoBtn=btn('前往用户审核|Review users|ユーザー審査へ',()=>go('admin/users'),'outline')
   else if(/默认正文|站点页面/.test(msgText)&&user.role==='superadmin')gotoBtn=btn('前往站点页面查看差异|Inspect in Site pages|サイトページで差分確認',()=>go('admin/pages'),'outline')
   else if(/存储与灾备|备份/.test(msgText)&&user.role==='superadmin')gotoBtn=btn('前往存储与灾备|Open storage & recovery|ストレージと復旧へ',()=>go('admin/storage'),'outline')
   const markBtn=!isRead&&itemId?btn('标为已读|Mark read|既読にする',async()=>{
    const res=await patch('/notifications/'+id(itemId),{read:true})
    if(signal?.aborted||state.user?.id!==uid)return
    if(typeof res.unread==='number'){
     unread=res.unread
     notifyUnreadChanged(uid,res.unread,{type:'read',itemId,source:'local'})
     notifSync.broadcastRead(uid,res.unread,itemId)
    }
    if(filter==='unread'){
     items=items.filter(x=>String(x.id||'')!==itemId)
    }else{
     items=items.map(x=>String(x.id||'')===itemId?{...x,read:true}:x)
    }
    renderList()
   },'outline'):null
   const actions=(markBtn||gotoBtn)?row(gotoBtn,markBtn):null
   const c=card(head,body,actions)
   c.classList.add('notifCard')
   if(!isRead)c.classList.add('unread')
   return c
  })
  if(hasMore&&nextBefore){
   nodes.push(row(btn('加载更多|Load more|さらに読み込む',()=>fetchPage(true),'outline')))
  }else{
   nodes.push(hint('已显示全部记录|All notifications loaded|すべての通知を表示しました'))
  }
  listHost.replaceChildren(...nodes.filter((x):x is Node=>x instanceof Node))
 }

 const fetchPage=async(append:boolean,silent=false)=>{
  const gen=++reqGen
  if(!append&&!silent)listHost.replaceChildren(h('div','loading',t('加载中…|Loading…|読み込み中…')))
  const params:Record<string,string>={limit:String(pageSize)}
  if(filter==='unread')params.unread='true'
  if(append&&nextBefore)params.before=nextBefore
  try{
   const data=await api('/notifications'+query(params),'GET',undefined,signal)
   if(signal?.aborted||gen!==reqGen||state.user?.id!==uid)return
   const batch:Data[]=Array.isArray(data.items)?data.items:[]
   if(append){
    const seen=new Set(items.map(x=>String(x.id||'')))
    for(const rowItem of batch){
     const k=String(rowItem.id||'')
     if(!k||!seen.has(k)){items.push(rowItem);if(k)seen.add(k)}
    }
   }else{
    items=batch
   }
   if(typeof data.unread==='number'){
    unread=data.unread
    notifyUnreadChanged(uid,data.unread)
   }
   hasMore=!!data.hasMore
   nextBefore=typeof data.nextBefore==='string'?data.nextBefore:''
   renderList()
  }catch(e){
   if(signal?.aborted||gen!==reqGen)return
   if(!append&&!silent)listHost.replaceChildren(h('div','error',message(e)),btn('重试|Retry|再試行',()=>fetchPage(false)))
   else if(!silent)fail(e)
  }
 }

 window.addEventListener('notificationschanged',ev=>{
  const d=(ev as CustomEvent<{uid?:string;unread?:number;type?:string;itemId?:string;refreshList?:boolean;source?:string}>).detail
  if(signal?.aborted||!d||d.uid!==uid||state.user?.id!==uid)return
  if(d.source==='local')return
  if(d.type==='read'&&d.itemId){
   if(typeof d.unread==='number')unread=d.unread
   if(filter==='unread')items=items.filter(x=>String(x.id||'')!==d.itemId)
   else items=items.map(x=>String(x.id||'')===d.itemId?{...x,read:true}:x)
   renderList()
   return
  }
  if(d.type==='read_all'){
   if(typeof d.unread==='number')unread=d.unread
   if(filter==='unread'){items=[];hasMore=false;nextBefore=''}
   else items=items.map(x=>({...x,read:true}))
   renderList()
   return
  }
  if(d.refreshList){
   if(typeof d.unread==='number')unread=d.unread
   void fetchPage(false,true)
  }
 },{signal})

 updateControls()
 void fetchPage(false)
 return box
}
function jumpToSpaceFile(parentId:string,fileId:string){
 try{sessionStorage.setItem('drive.focusFile',fileId)}catch{}
 go(parentId?'files/'+id(parentId):'files')
}
function spaceView(user:User,signal?:AbortSignal){
 const uid=user.id
 const box=div()
 void load(box,async()=>{
  const data=await api('/space','GET',undefined,signal)
  if(signal?.aborted||state.user?.id!==uid)return []
  const used=numOrNull(data.used)
  const quota=numOrNull(data.quota)
  const active=numOrNull(data.active)
  const versions=numOrNull(data.versions)
  const trash=numOrNull(data.trash)
  const reserved=numOrNull(data.reserved)
  const available=numOrNull(data.available)
  if(used!==null)user.used=used
  if(quota!==null)user.quota=quota

  const rawCategories:Data[]=Array.isArray(data.categories)?data.categories:[]
  const rawLargest:Data[]=Array.isArray(data.largestFiles)?data.largestFiles:[]
  const rawVersioned:Data[]=Array.isArray(data.topVersionedFiles)?data.topVersionedFiles:[]

  let ratio:number|null=null
  if(used!==null&&quota!==null&&quota>0)ratio=used/quota
  const bar=h('progress','spaceBar')
  if(ratio!==null){
   bar.max=quota!
   bar.value=Math.min(used!,quota!)
   if(ratio>=0.95)bar.classList.add('danger')
   else if(ratio>=0.8)bar.classList.add('warn')
  }else if(quota===0){
   bar.max=1;bar.value=used&&used>0?1:0
  }else{
   bar.max=1;bar.value=0
  }

  let badge:HTMLElement
  if(quota===null||used===null){
   badge=h('span','stateTag unknown',t('容量未知|Quota unknown|容量不明'))
  }else if(quota===0){
   badge=h('span','stateTag warn',t('配额为 0 B|0 B quota|容量上限 0 B'))
  }else if(ratio!==null&&ratio>=0.95){
   const pct=Math.min(100,ratio*100)
   badge=h('span','stateTag bad',`! ${pct.toFixed(1)}% · ${t('空间即将耗尽|Almost full|容量逼迫')}`)
  }else if(ratio!==null&&ratio>=0.8){
   const pct=ratio*100
   badge=h('span','stateTag warn',`! ${pct.toFixed(1)}% · ${t('空间偏紧|Running low|残り少なめ')}`)
  }else{
   const pct=ratio!==null?ratio*100:0
   const pctText=used>0&&pct<0.1?'<0.1%':pct.toFixed(1)+'%'
   badge=h('span','stateTag',`${pctText} ${t('已使用|used|使用中')}`)
  }

  const metricsData:Array<[string,string]>=[
   ['已计入配额|Counted used|容量計上合計',fmtBytesOrUnknown(used)],
   ['个人总配额|Total quota|個人容量上限',fmtBytesOrUnknown(quota)],
   ['当前有效文件|Active files|現在の有効ファイル',fmtBytesOrUnknown(active)],
   ['历史版本|Historical versions|履歴バージョン',fmtBytesOrUnknown(versions)],
   ['回收站|Trash|ゴミ箱',fmtBytesOrUnknown(trash)],
   ['在途上传预占|Upload reservations|アップロード予約',fmtBytesOrUnknown(reserved)],
   ['当前可用额度|Available allowance|利用可能残量',fmtBytesOrUnknown(available)]
  ]
  const metricsGrid=h('div','spaceMetrics',...metricsData.map(([lbl,val])=>h('div','spaceMetricCard stack',h('small','muted',t(lbl)),h('strong','wrap',val))))
  const topVer=rawVersioned[0]
  const cleanVersionsBtn=versions&&versions>0&&topVer?.id
   ?btn('清理历史版本|Clean up versions|履歴バージョンを整理',()=>jumpToSpaceFile(String(topVer.parentId||''),String(topVer.id)),'outline')
   :null
  const summaryCard=card(
   h('div','row spaceHead',h('h2','',`${fmtBytesOrUnknown(used)} / ${fmtBytesOrUnknown(quota)}`),badge),
   bar,
   metricsGrid,
   hint('配额口径：已计入配额 = 当前有效文件 + 历史版本 + 回收站；在途上传预占独立扣除可用额度，不计入已用文件。缩略图、预览缓存与服务端备份不计入个人配额。|Quota accounting: Counted used = active files + historical versions + trash; upload reservations deduct separately from available allowance without inflating used bytes. Thumbnails, preview cache, and server backups do not count toward personal quota.|容量基準：使用済み＝有効ファイル＋履歴バージョン＋ゴミ箱（アップロード予約は利用可能残量から別途差し引かれます）。サムネイル・プレビューキャッシュ・バックアップは個人容量に含まれません。'),
   row(link('查看大文件|Large files|大容量ファイル','large','outline'),link(labels.trash,'trash','outline'),cleanVersionsBtn)
  )

  // Donut chart + keyboard/screen-reader equivalent breakdown (FILE-12 / UI-15)
  const catMeta:Array<{key:string; label:string; sym:string; colorVar:string; route:string}>=[
   {key:'images',label:'图片|Images|画像',sym:'■',colorVar:'var(--donut-1)',route:'images'},
   {key:'videos',label:'视频|Videos|動画',sym:'▶',colorVar:'var(--donut-2)',route:'videos'},
   {key:'audio',label:'音乐|Audio|音楽',sym:'♪',colorVar:'var(--donut-3)',route:'audio'},
   {key:'documents',label:'文档|Documents|文書',sym:'≡',colorVar:'var(--donut-4)',route:'documents'},
   {key:'archives',label:'压缩包|Archives|圧縮ファイル',sym:'◆',colorVar:'var(--donut-5)',route:'archives'},
   {key:'other',label:'其他有效文件|Other active files|その他の有効ファイル',sym:'○',colorVar:'var(--donut-6)',route:'other'}
  ]
  const catMap=new Map<string,{size:number;count:number}>()
  for(const c of rawCategories){
   const k=String(c.category||'other')
   catMap.set(k,{size:Math.max(0,numOrNull(c.size)||0),count:Math.max(0,numOrNull(c.count)||0)})
  }
  type DonutSlice={key:string;label:string;sym:string;colorVar:string;bytes:number;count:number|null;onClean:(()=>void)|null}
  const slices:DonutSlice[]=[]
  for(const cm of catMeta){
   const found=catMap.get(cm.key)||{size:0,count:0}
   slices.push({
    key:cm.key,label:cm.label,sym:cm.sym,colorVar:cm.colorVar,
    bytes:found.size,count:found.count,
    onClean:found.count>0||found.size>0?()=>go(cm.route):null
   })
  }
  slices.push({
   key:'versions',label:'历史版本|Historical versions|履歴バージョン',sym:'◷',colorVar:'var(--donut-7)',
   bytes:Math.max(0,versions||0),count:null,
   onClean:(versions||0)>0?(topVer?.id?()=>jumpToSpaceFile(String(topVer.parentId||''),String(topVer.id)):()=>go('large')):null
  })
  slices.push({
   key:'trash',label:'回收站|Trash|ゴミ箱',sym:'✕',colorVar:'var(--donut-8)',
   bytes:Math.max(0,trash||0),count:null,
   onClean:(trash||0)>0?()=>go('trash'):null
  })
  const sliceTotal=slices.reduce((a,s)=>a+s.bytes,0)
  const svgNS='http://www.w3.org/2000/svg'
  const svg=document.createElementNS(svgNS,'svg')
  svg.setAttribute('viewBox','0 0 180 180')
  svg.setAttribute('class','spaceDonutSvg')
  svg.setAttribute('role','img')
  const nonZeroDesc=slices.filter(s=>s.bytes>0).map(s=>{
   const pct=sliceTotal>0?((s.bytes/sliceTotal)*100).toFixed(1)+'%':'0%'
   return `${t(s.label)} ${size(s.bytes)} (${pct})`
  }).join('；')
  svg.setAttribute('aria-label',`${t('按类型占用环形图|Storage breakdown donut chart|種類別ストレージ内訳ドーナツグラフ')}：${t('已计入配额|Counted used|計上合計')} ${fmtBytesOrUnknown(used)}${nonZeroDesc?' · '+nonZeroDesc:''}`)
  const cx=90,cy=90,r=64,circ=2*Math.PI*r
  const track=document.createElementNS(svgNS,'circle')
  track.setAttribute('cx',String(cx));track.setAttribute('cy',String(cy));track.setAttribute('r',String(r))
  track.setAttribute('fill','none');track.setAttribute('stroke','var(--border)');track.setAttribute('stroke-width','22')
  svg.append(track)
  let offset=0
  if(sliceTotal>0){
   for(const s of slices){
    if(s.bytes<=0)continue
    const frac=s.bytes/sliceTotal
    const segLen=Math.max(0,frac*circ)
    const seg=document.createElementNS(svgNS,'circle')
    seg.setAttribute('cx',String(cx));seg.setAttribute('cy',String(cy));seg.setAttribute('r',String(r))
    seg.setAttribute('fill','none')
    seg.setAttribute('stroke',s.colorVar)
    seg.setAttribute('stroke-width','22')
    seg.setAttribute('stroke-dasharray',`${segLen.toFixed(2)} ${(circ-segLen).toFixed(2)}`)
    seg.setAttribute('stroke-dashoffset',`${(-offset).toFixed(2)}`)
    seg.setAttribute('transform',`rotate(-90 ${cx} ${cy})`)
    svg.append(seg)
    offset+=segLen
   }
  }
  const donutCenter=h('div','spaceDonutCenter stack',
   h('strong','',fmtBytesOrUnknown(used)),
   h('small','muted',t('已计入配额|Counted used|使用済み'))
  )
  const donutVisual=h('div','spaceDonutWrap',svg,donutCenter)
  const legendList=h('ul','spaceDonutLegend')
  for(const s of slices){
   const pct=sliceTotal>0
    ?(s.bytes>0&&s.bytes/sliceTotal<0.001?'<0.1%':((s.bytes/sliceTotal)*100).toFixed(1)+'%')
    :'0%'
   const swatch=h('span','donutSwatch',s.sym)
   swatch.style.setProperty('--swatch',s.colorVar)
   swatch.setAttribute('aria-hidden','true')
   const detailText=(s.count!==null?fmtFileCount(s.count)+' · ':'')+size(s.bytes)+' ('+pct+')'
   const cleanBtn=s.onClean?btn('去清理|Clean up|整理する',s.onClean,'outline'):null
   legendList.append(h('li','spaceDonutRow row',
    swatch,
    h('strong','wrap',t(s.label)),
    h('span','end muted',detailText),
    cleanBtn
   ))
  }
  const donutCard=card(
   title('按类型空间分布|Storage breakdown by type|種類別ストレージ内訳'),
   hint('环形图与下方列表展示互斥的已计入配额构成（各有效文件分类合计等于当前有效文件，叠加历史版本与回收站等于已计入配额，无重复累计）；在途上传预占不混入环形图。点击每项「去清理」直接跳转对应视图。|The donut chart and accessible list show mutually exclusive slices of counted quota (active categories sum to active files, plus historical versions and trash = counted used, with zero double-counting). Upload reservations stay separate. Use Clean up on any row to jump directly to its view.|ドーナツグラフと一覧は重複のない容量内訳（有効ファイル分類＋履歴バージョン＋ゴミ箱＝使用済み）を表示します。アップロード予約は別枠です。各項目の「整理する」から該当画面へ移動できます。'),
   h('div','spaceDonutLayout',donutVisual,legendList),
   reserved&&reserved>0?h('p','envNotice wrap',`${t('另存在途上传预占|Additional in-flight upload reservations|別途アップロード予約')}：${size(reserved)}（${t('已从可用额度扣除，未计入上方已用环形图|deducted from available allowance, separate from counted used chart|利用可能残量から控除・上の使用済みグラフとは別枠')}）`):null
  )

  // Top 20 Folders (incremental folder_stats, explicit non-additive parent/child marking)
  const foldersHost=div()
  if(!Array.isArray(data.folders)){
   foldersHost.append(hint('文件夹占用排行数据暂不可用（未知）。|Top folder usage breakdown is currently unavailable (unknown).|フォルダ別の使用量集計は現在不明です。'))
  }else if(data.folders.length===0){
   foldersHost.append(hint('当前没有占用空间的非回收站文件夹（根目录直放文件不计入文件夹排行，可在下方“占用最大的 20 个文件”或“查看大文件”清理）。|No non-trashed folders currently occupy space (root-level files are excluded here; check Top 20 largest files below).|容量を占有しているフォルダはまだありません（ルート直下のファイルは下の「上位20ファイル」から確認できます）。'))
  }else{
   const ol=h('ol','spaceGroups')
   const baseTotal=active&&active>0?active:0
   for(const f of data.folders as Data[]){
    const fSize=numOrNull(f.size)
    const fid=String(f.id||'')
    const shareText=baseTotal>0&&fSize!==null
     ?(fSize>0&&fSize/baseTotal<0.001?'<0.1%':((fSize/baseTotal)*100).toFixed(1)+'%')
     :(fSize===0?'0%':t('未知|Unknown|不明'))
    const fBar=h('progress','spaceGroupBar')
    fBar.setAttribute('aria-hidden','true')
    fBar.max=baseTotal>0?baseTotal:1
    fBar.value=fSize!==null&&baseTotal>0?Math.min(fSize,baseTotal):0
    const overlapTag=f.ancestorListed===true
     ?h('span','stateTag unknown',t('含于上级排行目录（不重复累计）|Nested in listed parent (not additive)|上位フォルダに包含（重複計上不可）'))
     :null
    const openBtn=fid?btn('去清理|Clean up|整理する',()=>go('files/'+id(fid)),'outline'):null
    const li=h('li','spaceGroupRow stack',
     h('div','row spaceGroupMeta',
      h('strong','wrap',String(f.path||f.name||t('未命名文件夹|Untitled folder|名称未設定フォルダ'))),
      overlapTag,
      h('span','end muted',`${fmtFileCount(f.fileCount)} · ${fmtBytesOrUnknown(fSize)} (${t('占有效文件|of active|有効比')} ${shareText})`),
      openBtn
     ),
     fBar
    )
    ol.append(li)
   }
   foldersHost.append(ol)
  }
  const foldersCard=card(
   title('占用最多的 20 个文件夹|Top 20 folders by size|使用量上位20フォルダ'),
   hint('数据来自增量维护的文件夹统计与部分索引（不扫物理盘），统计各文件夹（含子文件夹）下当前未进回收站有效文件的最新版本大小；父子文件夹存在包含关系，系统不对其进行重复累加。|Served from incremental folder statistics and indexes (no disk scans), measuring current-version size of active non-trashed files in each folder subtree. Parent and child folders overlap and are never summed together.|ディスク走査なしで増分集計されます。各フォルダ配下（サブフォルダ含む）の有効ファイル現在バージョン容量であり、親子フォルダは重複加算しません。'),
   foldersHost
  )

  // Top 20 Largest Files (FILE-12 / UI-15)
  const filesHost=div()
  if(!Array.isArray(data.largestFiles)){
   filesHost.append(hint('最大文件排行数据暂不可用（未知）。|Top largest files data is currently unavailable (unknown).|大容量ファイル一覧は現在不明です。'))
  }else if(rawLargest.length===0){
   filesHost.append(hint('当前没有未进回收站的有效文件。|No active non-trashed files yet.|ゴミ箱外の有効ファイルはまだありません。'))
  }else{
   const ol=h('ol','spaceGroups')
   const baseTotal=active&&active>0?active:0
   for(const f of rawLargest){
    const fSize=numOrNull(f.size)
    const fid=String(f.id||'')
    const pid=String(f.parentId||'')
    const vCount=numOrNull(f.versionCount)||0
    const vBytes=numOrNull(f.versionsBytes)||0
    const shareText=baseTotal>0&&fSize!==null
     ?(fSize>0&&fSize/baseTotal<0.001?'<0.1%':((fSize/baseTotal)*100).toFixed(1)+'%')
     :(fSize===0?'0%':t('未知|Unknown|不明'))
    const fBar=h('progress','spaceGroupBar')
    fBar.setAttribute('aria-hidden','true')
    fBar.max=baseTotal>0?baseTotal:1
    fBar.value=fSize!==null&&baseTotal>0?Math.min(fSize,baseTotal):0
    const verTag=vCount>1&&vBytes>0
     ?h('span','stateTag warn',`${t('另含历史版本|Plus older versions|旧履歴含む')} +${size(vBytes)} (${vCount-1})`)
     :null
    const cleanBtn=fid?btn('去清理|Clean up|整理する',()=>jumpToSpaceFile(pid,fid),'outline'):null
    ol.append(h('li','spaceGroupRow stack',
     h('div','row spaceGroupMeta',
      h('strong','wrap',String(f.path||f.name||'')),
      verTag,
      h('span','end muted',`${fmtBytesOrUnknown(fSize)} (${shareText})`),
      cleanBtn
     ),
     fBar
    ))
   }
   filesHost.append(ol)
  }
  const versionedHost=rawVersioned.length?div(
   h('strong','',t('历史版本占用靠前的文件|Files using the most historical version space|履歴バージョン容量上位ファイル')),
   h('ul','spaceGroups',...rawVersioned.map(vf=>h('li','spaceGroupRow row',
    h('strong','wrap',String(vf.path||vf.name||'')),
    h('span','end muted',`${Number(vf.versionCount||1)-1} ${t('个旧版本|older version(s)|件の旧版')} · ${size(Number(vf.versionsBytes||0))}`),
    btn('去清理版本|Clean versions|履歴を整理',()=>jumpToSpaceFile(String(vf.parentId||''),String(vf.id||'')),'outline')
   )))
  ):null
  const largestFilesCard=card(
   title('占用最大的 20 个文件|Top 20 largest files|容量上位20ファイル'),
   hint('按当前版本大小排序，仅列本人未进回收站的有效文件；点击「去清理」将定位至所在目录并选中该文件（含详情与历史版本入口）。|Ordered by current version size across your active non-trashed files. Clean up opens the containing folder and focuses the file for deletion or version cleanup.|現在バージョンのサイズ順に表示します。「整理する」で保存先フォルダを開き該当ファイルを選択します。'),
   filesHost,
   versionedHost
  )

  // Breakdown by file extension (existing)
  const groupsHost=div()
  if(!Array.isArray(data.groups)){
   groupsHost.append(hint('文件类型分布数据暂不可用（未知）。|File type breakdown is currently unavailable (unknown).|ファイル種別ごとの集計は現在不明です。'))
  }else if(data.groups.length===0){
   groupsHost.append(hint('当前没有未进回收站的有效文件。|No active files outside trash yet.|ゴミ箱外の有効なファイルはまだありません。'))
  }else{
   const ul=h('ul','spaceGroups')
   const baseTotal=active&&active>0?active:0
   for(const g of data.groups as Data[]){
    const gSize=numOrNull(g.size)
    const shareText=baseTotal>0&&gSize!==null
     ?(gSize>0&&gSize/baseTotal<0.001?'<0.1%':((gSize/baseTotal)*100).toFixed(1)+'%')
     :(gSize===0?'0%':t('未知|Unknown|不明'))
    const gBar=h('progress','spaceGroupBar')
    gBar.setAttribute('aria-hidden','true')
    gBar.max=baseTotal>0?baseTotal:1
    gBar.value=gSize!==null&&baseTotal>0?Math.min(gSize,baseTotal):0
    const li=h('li','spaceGroupRow stack',
     h('div','row spaceGroupMeta',
      h('strong','wrap',formatExtGroupName(g.extension)),
      h('span','end muted',`${fmtFileCount(g.count)} · ${fmtBytesOrUnknown(gSize)} (${shareText})`)
     ),
     gBar
    )
    ul.append(li)
   }
   groupsHost.append(ul)
  }
  const groupsCard=card(
   title('按扩展名分布|Breakdown by file extension|拡張子別の内訳'),
   hint('仅统计当前未进回收站的有效文件（按当前版本大小计；历史版本与回收站已在上方配额明细与环形图单独列出）。|Covers active files outside trash using current version size (historical versions and trash are listed separately above).|ゴミ箱外の有効ファイル（現在バージョンのサイズ）のみ集計します。履歴バージョンとゴミ箱は上の明細に表示されます。'),
   groupsHost
  )

  return [summaryCard,donutCard,foldersCard,largestFilesCard,groupsCard]
 })
 return box
}
export function account(page:string,signal?:AbortSignal){
 if(page==='devices'||page==='connections')return connections(page)
 const box=div(),user=state.user!
 if(page==='verify')return verifyEmailView(user,signal)
 if(page==='notifications')return notificationsView(user,signal)
 if(page==='space')return spaceView(user,signal)
 if(page==='settings'){
 const sessions=div()
 const kick=(key:string)=>ask(session,t('结束会话？|End session?|ログアウトしますか？'),async()=>{await del('/sessions/'+key);await refresh()})
 void load(sessions,async()=>(await list('/sessions')).map(r=>card(facts(r),!r.current&&btn(remove,()=>kick(id(r.id)),'danger'))))
 const uploadAvatarBtn=h('button','outline',t(user.hasAvatar?'更换头像|Change avatar|アバターを変更':'上传头像|Upload avatar|アバターをアップロード'))
 uploadAvatarBtn.type='button'
 const avatarInput=attachImageCropPicker({
  trigger:uploadAvatarBtn,
  triggerKey:'personal-avatar',
  title:'裁剪个人头像|Crop personal avatar|アバターをトリミング',
  circular:true,
  signal,
  onConfirm:async blob=>{
   const body=new FormData()
   body.append('file',blob,'avatar.png')
   const r=await response('/me/avatar','PUT',body)
   Object.assign(user,await r.json())
  },
  onSaved:refresh
 })
 const avatarOps=h('div','row assetActions',uploadAvatarBtn)
 if(user.hasAvatar){
  avatarOps.append(btn('移除头像|Remove avatar|アバターを削除',()=>ask('移除头像|Remove avatar|アバターを削除',t('移除后将恢复默认首字母头像。|Removing restores your initial-letter avatar.|削除すると頭文字アバターに戻ります。'),async()=>{
   await del('/me/avatar')
   user.hasAvatar=false
   user.avatarUrl=''
   await refresh()
  }),'danger'))
 }
 const avatarBox=div(
  row(userAvatar(user,'avatarLg'),div(h('strong','',t('个人头像|Personal avatar|プロフィール画像')),hint('支持 PNG、JPEG、WebP（≤2 MB、≤8000×8000），裁剪为 256×256 后由服务端重编码保存，不公开原图。|Accepts PNG, JPEG, or WebP (≤2 MB, ≤8000×8000). Saved as a server re-encoded 256×256 image; originals are never public.|PNG・JPEG・WebP（2 MB / 8000×8000以下）対応。256×256に再エンコードして保存され、元画像は公開されません。'))),
  avatarOps,
  avatarInput
 )
 const emailBadge=h('span','stateTag'+(user.verified&&user.email?'':' warn'),t(user.verified&&user.email?'✓ 已验证|✓ Verified|✓ 確認済み':'! 未验证|! Unverified|! 未確認'))
 const verifyBtn=btn(
  user.verified&&user.email?'更换 / 重新验证邮箱|Change / verify email|メール変更・確認':'验证邮箱|Verify email|メール確認',
  ()=>{saveVerifyReturn('settings');go('verify')},
  user.verified&&user.email?'outline':'primary'
 )
 const emailRow=card(
  row(
   h('strong','',t(labels.email)+'：'+(user.email||t('未设置|Not set|未設定'))),
   emailBadge
  ),
  hint(user.verified&&user.email
   ?'已验证邮箱可用于站内共享查找与账号恢复；更换绑定邮箱须通过近期身份验证及新邮箱验证码确认。|Your verified email is active for sharing and recovery; changing it requires recent authentication and confirming a new code.|確認済みメールは共有や復旧に利用できます。変更には本人確認と新しい確認コードが必要です。'
   :'邮箱尚未验证。验证邮箱须处于已登录状态并通过近期身份验证，确认后立即同步账号状态。|Email is not verified yet. Verification requires being signed in with recent authentication and refreshes your account status immediately.|メールは未確認です。確認にはログインと直近の本人確認が必要で、完了後に状態が即時反映されます。'),
  row(verifyBtn)
 )
 const remCount=typeof user.recoveryCodesRemaining==='number'&&Number.isFinite(user.recoveryCodesRemaining)?Math.max(0,Math.trunc(user.recoveryCodesRemaining)):null
 const totpStatusBadge=h('span','stateTag'+(user.totp?'':' warn'),t(user.totp?'✓ 已开启|✓ Enabled|✓ 有効':'○ 未开启|○ Not enabled|○ 無効'))
 const totpInfo=user.totp?(()=>{
  const low=remCount!==null&&remCount<3
  const emptyCodes=remCount===0
  const remTag=remCount===null
   ?h('span','stateTag warn',t('? 剩余未知|? Remaining unknown|? 残り不明'))
   :emptyCodes
   ?h('span','stateTag bad',t('! 剩余 0 个（已用尽）|! 0 remaining (exhausted)|! 残り 0 個（使い切り）'))
   :low
   ?h('span','stateTag warn',t(`! 剩余 ${remCount} 个（偏少）|! ${remCount} remaining (low)|! 残り ${remCount} 個（僅少）`))
   :h('span','stateTag',t(`✓ 剩余 ${remCount} 个|✓ ${remCount} remaining|✓ 残り ${remCount} 個`))
  const remHint=remCount===null
   ?'无法读取剩余恢复码数量，请刷新页面查看。|Unable to read remaining recovery code count. Refresh to check.|残りの復旧コード数を取得できません。更新して確認してください。'
   :emptyCodes
   ?'一次性恢复码已全部用尽。建议完成近期身份验证后立即重新生成，以防验证器丢失时无法恢复访问。|All one-time recovery codes have been used. Regenerate them after recent authentication to avoid lockout if you lose your authenticator.|復旧コードを使い切っています。認証アプリ紛失に備え、本人確認のうえ再生成してください。'
   :low
   ?'剩余一次性恢复码不足 3 个，建议尽快重新生成（生成后全部旧码立即失效）。|Fewer than 3 recovery codes remain. Regenerate a new set soon (all previous codes are invalidated immediately).|残りの復旧コードが3個未満です。早めの再生成をおすすめします（旧コードはすべて即時無効になります）。'
   :'恢复码仅在开启或重新生成时一次性展示，系统仅存哈希、不提供旧码明文查询。|Recovery codes are shown only once when created or regenerated; only hashes are stored and old codes cannot be viewed again.|復旧コードは生成時に一度だけ表示されます。システムはハッシュのみ保存し、既存コードの再表示はできません。'
  return h('div','stack totpSummary',
   row(h('strong','',t('一次性恢复码|One-time recovery codes|使い捨て復旧コード')),remTag),
   hint(remHint)
  )
 })():hint('开启后，登录时除第一因素外还须输入验证器 6 位动态码；支持本地生成二维码扫码或手动输入 Base32 密钥，并一次性生成 10 个恢复码。|When enabled, sign-in requires a 6-digit authenticator code in addition to your first factor (local QR code or manual Base32 key, plus 10 one-time recovery codes).|有効にするとログイン時に認証アプリの6桁コードが必要になります（ローカルQRコード・Base32手動入力・使い捨て復旧コード10件に対応）。')
 const totpButtons=h('div','row totpActions',
  btn(reauthLabel,reauth,'outline'),
  user.totp&&btn('更换验证器|Switch authenticator|認証アプリを変更',()=>rotateAuthenticator(user,signal),'outline'),
  user.totp&&btn('重新生成恢复码|Regenerate recovery codes|復旧コードを再生成',()=>confirmRegenerateRecoveryCodes(user),'outline'),
  user.totp
   ?btn('关闭验证|Disable|無効化',()=>confirmDisableTotp(user),'danger')
   :btn('开启验证|Enable|有効化',()=>enroll(signal),'primary')
 )
 box.append(card(appearance(),avatarBox,form(save,async v=>{await patch('/me',v);Object.assign(user,v);await refresh()},itemField('displayName','text',user.displayName||user.username,true)),facts({username:user.username,role:user.role,quota:user.quota}),row(h('small','muted',t('服务条款同意记录|Terms agreement record|利用規約の同意記録')),h('span','wrap',formatTermsConsent(user)),link('查看条款|View terms|規約を見る','terms','outline')),emailRow),
 card(row(title(security),totpStatusBadge),totpInfo,totpButtons,form('修改密码|Change password|パスワード変更',async v=>{await post('/me/password',v);location.replace('/')},password(),field('新密码|New password|新しいパスワード',input('newPassword','password'),true))),
 card(title(session),btn('退出其他设备|Sign out other devices|他の端末からログアウト',()=>kick('others')),sessions))
 if(user.role==='user'){
 const providers=div()
 box.append(card(title('快捷登录|Linked accounts|外部ログイン'),providers))
 void load(providers,async()=>{
 const bound=await list('/identities')
 const options=(state.site.providers||[]).filter((p:Data)=>!bound.some(x=>x.provider===p.id||x.provider==='wechat-union'&&p.id.startsWith('wechat')))
 const unbind='解除绑定|Unlink|連携解除'
 return [...bound.map(p=>row(providerName(p.provider),btn(unbind,()=>ask(unbind,providerName(p.provider),async()=>{await del('/identities/'+id(p.provider));await refresh()}),'danger'))),
 ...options.map((p:Data)=>btn(t('绑定|Link|連携')+' '+providerName(p.id,p.name),()=>oauth(p.id,true))),!options.length&&!bound.length&&hint('暂无可用方式|No providers enabled|利用できるサービスはありません')]
 })
 }
 }else void load(box,async()=>{
 const data=await api('/'+page,'GET',undefined,signal)
 if(signal?.aborted)return []
 if(data.enabled===false)return [hint('管理员尚未启用此功能。|This feature is disabled.|この機能は無効です。')]
 const items:Data[]=data.items||[]
 if(!items.length)return [hint(empty)]
 return items.map(r=>card(facts(r),page==='uploads'&&canResume(r)&&btn('选择原文件并继续|Select original and resume|元のファイルで再開',()=>resumeTransfer(r)),page==='uploads'&&btn(remove,()=>ask(remove,r.name,async()=>{
  const uploadId=String(r.id||'')
  const res=await cancelUploadSession({
   id:uploadId,
   tus:!!r.tus,
   size:typeof r.size==='number'&&Number.isSafeInteger(r.size)&&r.size>=0?r.size:undefined,
   silent:true
  })
  if(res.outcome==='unconfirmed')throw Error(res.message)
  state.refresh()
  const note=res.outcome==='completed'?res.message:t(done)
  queueMicrotask(()=>toast(note))
 }))))
 })
 return box
}
