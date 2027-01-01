// SPDX-License-Identifier: AGPL-3.0-only
import {glyph} from './icons'
import {api, post, files, id, base, ApiError, type Data, type Entry, type User} from './api'
import {
  h, div, row, card, btn, link, go, topErrorForm, input, select,
  field, title, hint, t, lang, state, toast, fail, message, load, modal, size,
  appearance, abortPendingLangPref, customSchemeFallbackNotice, logo, brand, footer, pages, back, userAvatar, syncBrandIcons, syncTheme,
  announcementBanner, verifyEmailBanner, colors, normalizeLangCode, views, sections, adminPages,
  clearVerifyReturn, savePostLogin, clearPostLogin, consumePostLogin, clearFocusIntent, sanitizeInternalReturnRoute, notifSync, confirmLeaveIfUnsaved, clearUnsavedGuards, syncUnsavedBeforeUnload,
  hasSetupOutcomeHint, setDrRiskDismissed, clearSetupDraftStorage, lazyChunk, isChunkLoadError, isModuleExecError, showChunkLoadNotice, lazyMount, retry, refreshPageLabel,
  imeEvent, trackIme, entryLocation, stopMiniPlayers, classifyErrorPage, statusStateCard,
  nextSpaceSyncSeq, canApplySpaceSync, markSpaceSyncApplied,
  nextNotifSyncSeq, canApplyNotifSync, markNotifSyncApplied, type PageLang, type Child
} from './ui'

const management='管理后台|Administration|管理画面',logout='退出登录|Sign out|ログアウト'
const spaceSyncDirty=new Set<string>()
function hasPendingLocalUploads(uid:string):boolean{
 if(!uid)return false
 try{
  for(let i=0;i<localStorage.length;i++){
   const k=localStorage.key(i)
   if(!k||!k.startsWith('drive.upload.'))continue
   const raw=localStorage.getItem(k)
   if(!raw)continue
   if(/^\d+$/.test(raw))return true
   try{
    const parsed=JSON.parse(raw)
    if(parsed&&typeof parsed==='object'&&(!parsed.uid||parsed.uid===uid))return true
   }catch{}
  }
 }catch{}
 return false
}
function shell(page:string,arg:string,signal:AbortSignal,scope:string){
 const me=state.user!,uid=me.id,manager=me.role==='admin'||me.role==='superadmin',isAdmin=manager&&page==='admin'
 const nav=h('nav','sidebar stack'),key=isAdmin?arg:page==='verify'?'settings':page
 nav.id='shell-nav'
 nav.setAttribute('aria-label',t(isAdmin?management:'主导航|Main navigation|メインナビゲーション'))
 const items:Data=isAdmin?adminPages:{...views,...sections}
 Object.entries(items as Data).forEach(([k,label])=>{
 if(isAdmin&&me.role!=='superadmin'&&!['dashboard','users','invites','links','media','site','audit','jobs','access','pages'].includes(k))return
 const b=link('',(isAdmin?'admin/':'')+k,k===key?'active':'')
 if(k===key)b.setAttribute('aria-current','page')
 const sym=h('span','symbol',glyph(k));sym.setAttribute('aria-hidden','true')
 b.title=t(label);b.setAttribute('aria-label',b.title);b.append(sym,h('span','navText',b.title));nav.append(b)
 })
 if(manager)nav.append(link(isAdmin?views.files:management,isAdmin?'files':'admin/dashboard','outline'))
 let refreshUsageScope:((shared:boolean)=>void)|null=null
 if(!isAdmin){
 const ring=h('span','ring')
 const usage=link('','space','capacity')
 let syncFailed=false
 let inSharedFolder=page==='shared'
 let lastUsedVal:unknown=me.used,lastQuotaVal:unknown=me.quota,lastResVal:unknown=me.reserved
 const numOrNull=(v:unknown):number|null=>typeof v==='number'&&Number.isFinite(v)&&v>=0?v:null
 const fmtKnown=(v:number|null)=>v===null?t('未知|Unknown|不明'):size(v)
 const sharedScopeNote='个人配额（当前共享目录计入所有者）|Personal quota (shared folder uses owner’s)|個人容量（共有フォルダは所有者計上）'
 const renderUsage=(usedVal:unknown,quotaVal:unknown,reservedVal:unknown)=>{
  lastUsedVal=usedVal;lastQuotaVal=quotaVal;lastResVal=reservedVal
  const u=numOrNull(usedVal)
  const q=numOrNull(quotaVal)
  const res=numOrNull(reservedVal)
  const resSuffix=res!==null&&res>0?' · '+t('预占|Reserved|予約')+' '+size(res):''
  const sub=`${fmtKnown(u)} / ${fmtKnown(q)}${resSuffix}`
  let level=''
  let ringPct=0
  let pctStr=''
  let alertTxt=''
  let statusCls=''
  if(u===null||q===null){
   level=''
   ringPct=0
   alertTxt=syncFailed
    ?t('! 容量刷新失败，数据暂未知|! Space refresh failed (unknown)|! 容量の更新に失敗（不明）')
    :t('容量未知|Quota unknown|容量不明')
   statusCls=syncFailed?'warn':'muted'
  }else if(q===0){
   const over=u>0
   level=over?'danger':'warn'
   ringPct=over?100:0
   pctStr=over?'>100%':''
   alertTxt=over
    ?t('! 已超出配额，请清理|! Over quota · Clean up|! 容量超過・整理する')
    :t('配额为 0 B|0 B quota|容量上限 0 B')
   statusCls=level
  }else{
   const ratio=u/q
   const over=u>q
   level=over||ratio>=0.95?'danger':ratio>=0.8?'warn':''
   ringPct=Math.min(100,ratio*100)
   pctStr=u>0&&ratio<0.001?'<0.1%':`${Math.min(999,ratio*100).toFixed(0)}%`
   alertTxt=over
    ?t('! 已超出配额，请清理|! Over quota · Clean up|! 容量超過・整理する')
    :ratio>=0.95
     ?t('! 即将满额，点击清理|! Almost full · Clean up|! 容量逼迫・整理する')
     :ratio>=0.8
      ?t('! 空间偏紧|! Running low|! 残り少なめ')
      :''
   statusCls=level
  }
  if(syncFailed&&u!==null&&q!==null){
   const failNote=t('刷新失败（显示上次数据）|Refresh failed (cached)|更新失敗（前回値）')
   alertTxt=alertTxt?`${alertTxt} · ${failNote}`:`! ${failNote}`
   if(!statusCls)statusCls='warn'
  }
  ring.className='ring'+(level?' '+level:'')
  usage.className='capacity'+(level?' '+level:'')
  ring.style.setProperty('--used',ringPct+'%')
  const scopeTxt=inSharedFolder?t(sharedScopeNote):''
  const ariaTxt=t(views.space)+'：'+sub+(pctStr?` (${pctStr})`:'')+(alertTxt?' · '+alertTxt:'')+(scopeTxt?' · '+scopeTxt:'')
  usage.title=ariaTxt
  usage.setAttribute('aria-label',ariaTxt)
  usage.replaceChildren(ring,div(h('strong','',t(views.space)),hint(sub),alertTxt?h('small','capacityStatus '+statusCls,alertTxt):null,scopeTxt?h('small','muted wrap',scopeTxt):null))
 }
 refreshUsageScope=(shared:boolean)=>{
  if(signal.aborted||inSharedFolder===shared)return
  inSharedFolder=shared
  renderUsage(lastUsedVal,lastQuotaVal,lastResVal)
 }
 renderUsage(me.used,me.quota,me.reserved)
 nav.append(usage)
 let syncSeq=0,syncTimer=0,syncCtrl:AbortController|null=null,needsOnlineSync=false
 const cancelPendingSync=()=>{
  if(syncTimer){clearTimeout(syncTimer);syncTimer=0}
  if(syncCtrl){syncCtrl.abort();syncCtrl=null}
 }
 signal.addEventListener('abort',()=>{syncSeq++;cancelPendingSync()},{once:true})
 const sync=async()=>{
  if(signal.aborted||state.user?.id!==uid)return
  if(typeof navigator!=='undefined'&&navigator.onLine===false){needsOnlineSync=true;spaceSyncDirty.add(uid);return}
  cancelPendingSync()
  const mySeq=++syncSeq
  const spaceSeq=nextSpaceSyncSeq()
  const ctrl=new AbortController()
  syncCtrl=ctrl
  try{
   const data=await api('/space','GET',undefined,ctrl.signal)
   const curUser=state.user
   if(signal.aborted||ctrl.signal.aborted||!curUser||curUser.id!==uid||mySeq!==syncSeq)return
   if(!data||typeof data!=='object'||Array.isArray(data))throw Error('invalid space response')
   if(!canApplySpaceSync(uid,spaceSeq))return
   markSpaceSyncApplied(uid,spaceSeq)
   needsOnlineSync=false
   spaceSyncDirty.delete(uid)
   syncFailed=false
   const nextUsed=numOrNull(data.used)
   const nextQuota=numOrNull(data.quota)
   const nextRes=numOrNull(data.reserved)
   if(nextUsed!==null)curUser.used=nextUsed
   if(nextQuota!==null)curUser.quota=nextQuota
   if(nextRes!==null)curUser.reserved=nextRes
   else delete curUser.reserved
   renderUsage(nextUsed,nextQuota,nextRes)
  }catch(e){
   const curUser=state.user
   if(signal.aborted||ctrl.signal.aborted||!curUser||curUser.id!==uid||mySeq!==syncSeq)return
   if(e instanceof DOMException&&e.name==='AbortError')return
   if(e instanceof ApiError&&e.status===401)return
   needsOnlineSync=true
   spaceSyncDirty.add(uid)
   syncFailed=true
   renderUsage(curUser.used,curUser.quota,curUser.reserved)
  }finally{
   if(syncCtrl===ctrl)syncCtrl=null
  }
 }
 const scheduleSync=()=>{
  if(signal.aborted||state.user?.id!==uid)return
  spaceSyncDirty.add(uid)
  if(syncCtrl){syncSeq++;syncCtrl.abort();syncCtrl=null}
  if(typeof navigator!=='undefined'&&navigator.onLine===false){needsOnlineSync=true;return}
  if(syncTimer)return
  syncTimer=window.setTimeout(()=>{
   syncTimer=0
   void sync()
  },150)
 }
 const onSpaceEvent=(ev:Event)=>{
  const d=(ev as CustomEvent<{uid?:string;used?:number;quota?:number;reserved?:number;seq?:number;source?:string}>).detail
  const curUser=state.user
  if(signal.aborted||!curUser||curUser.id!==uid)return
  if(d?.uid&&d.uid!==uid)return
  const fromAuthoritativeView=d?.source==='space'||d?.source==='uploads'
  const evUsed=numOrNull(d?.used)
  const evQuota=numOrNull(d?.quota)
  const evRes=numOrNull(d?.reserved)
  if((evUsed!==null&&evQuota!==null)||fromAuthoritativeView){
   if(typeof d?.seq==='number'&&!canApplySpaceSync(uid,d.seq))return
   if(typeof d?.seq==='number')markSpaceSyncApplied(uid,d.seq)
   syncSeq++
   cancelPendingSync()
   needsOnlineSync=false
   spaceSyncDirty.delete(uid)
   syncFailed=false
   if(evUsed!==null)curUser.used=evUsed
   if(evQuota!==null)curUser.quota=evQuota
   if(evRes!==null)curUser.reserved=evRes
   else if(d&&'reserved' in d)delete curUser.reserved
   renderUsage(evUsed!==null?evUsed:(fromAuthoritativeView?null:curUser.used),evQuota!==null?evQuota:(fromAuthoritativeView?null:curUser.quota),evRes!==null?evRes:(d&&'reserved' in d?null:curUser.reserved))
   return
  }
  scheduleSync()
 }
 window.addEventListener('fileschanged',onSpaceEvent,{signal})
 window.addEventListener('spacechanged',onSpaceEvent,{signal})
 window.addEventListener('offline',()=>{
  needsOnlineSync=true
  spaceSyncDirty.add(uid)
  if(syncCtrl||syncTimer){syncSeq++;cancelPendingSync()}
 },{signal})
 window.addEventListener('pagehide',ev=>{
  if(!ev.persisted||signal.aborted)return
  if(syncCtrl||syncTimer){syncSeq++;cancelPendingSync();needsOnlineSync=true;spaceSyncDirty.add(uid)}
 },{signal})
 window.addEventListener('pageshow',ev=>{
  if(!ev.persisted||signal.aborted||state.user?.id!==uid)return
  if(typeof navigator!=='undefined'&&navigator.onLine===false){needsOnlineSync=true;spaceSyncDirty.add(uid);return}
  needsOnlineSync=false
  scheduleSync()
 },{signal})
 window.addEventListener('online',()=>{
  if(signal.aborted||state.user?.id!==uid||(!needsOnlineSync&&!spaceSyncDirty.has(uid)))return
  if(typeof navigator!=='undefined'&&navigator.onLine===false)return
  needsOnlineSync=false
  scheduleSync()
 },{signal})
 document.addEventListener('visibilitychange',()=>{
  if(document.hidden||signal.aborted||state.user?.id!==uid||(!needsOnlineSync&&!spaceSyncDirty.has(uid)))return
  if(typeof navigator!=='undefined'&&navigator.onLine===false)return
  needsOnlineSync=false
  scheduleSync()
 },{signal})
 if(page!=='space'&&page!=='uploads'&&(spaceSyncDirty.has(uid)||numOrNull(me.used)===null||numOrNull(me.quota)===null||numOrNull(me.reserved)===null)){
  scheduleSync()
 }
 }
 const search=input('q','search');search.placeholder=t('搜索全部文件（/ 或 Ctrl+K）…|Search all files (/ or Ctrl+K)…|すべてのファイルを検索（/ または Ctrl+K）…')
 search.setAttribute('aria-label',t('搜索全部文件|Search all files|すべてのファイルを検索'))
 if(page==='search')search.value=arg
 const parent=page==='files'?arg:scope
 const scopeSelect=select('scope',{'':'全部|All|すべて',[parent||'-']:'此文件夹|This folder|このフォルダ'},scope)
 scopeSelect.setAttribute('aria-label',t('搜索范围|Search scope|検索範囲'))
 const searchPath=(q:string)=>'search/'+id(q)+(scopeSelect.value?'/'+id(scopeSelect.value):'')
 const searchBox=h('form','search',search,!!parent&&scopeSelect),suggest=div();suggest.classList.add('suggest');searchBox.append(suggest)
 let timer=0,version=0,suggestCtrl:AbortController|null=null,lastSuggestKey=scopeSelect.value+'\0'+search.value.trim()
 const cancelPendingSuggest=(clearList=false)=>{
  const hadPending=Boolean(timer||suggestCtrl)
  version++
  if(timer){clearTimeout(timer);timer=0}
  if(suggestCtrl){suggestCtrl.abort();suggestCtrl=null}
  if(clearList||hadPending)lastSuggestKey=''
  if(clearList)suggest.replaceChildren()
 }
 signal.addEventListener('abort',()=>cancelPendingSuggest())
 const appIme=trackIme(window,signal)
 const searchIme=trackIme(searchBox,signal)
 const runSuggest=(force=false)=>{
  const q=search.value.trim(),key=scopeSelect.value+'\0'+q
  if(!force&&key===lastSuggestKey)return
  lastSuggestKey=key
  const v=++version
  if(timer){clearTimeout(timer);timer=0}
  if(suggestCtrl){suggestCtrl.abort();suggestCtrl=null}
  suggest.replaceChildren()
  if(q&&Array.from(q).length>100){
   search.setAttribute('aria-invalid','true')
   const warn=h('small','muted suggestWarn',t('搜索关键词不能超过 100 个字符|Search query cannot exceed 100 characters|検索キーワードは100文字以内で入力してください'))
   warn.setAttribute('role','status')
   suggest.replaceChildren(warn)
   return
  }
  search.removeAttribute('aria-invalid')
  if(q)timer=window.setTimeout(async()=>{
   if(signal.aborted||v!==version)return
   timer=0
   const ctrl=new AbortController()
   suggestCtrl=ctrl
   try{
    const r=await files(scopeSelect.value,{q},ctrl.signal)
    if(!signal.aborted&&!ctrl.signal.aborted&&v===version){
     const warn=(r.incomplete||r.timedOut)?h('small','muted suggestWarn',t('搜索超时，结果可能不完整|Search timed out; results may be incomplete|検索タイムアウト：結果が不完全な可能性があります')):null
     if(warn)warn.setAttribute('role','status')
     suggest.replaceChildren(...(warn?[warn]:[]),...r.items.slice(0,8).map((x:Entry)=>{const loc=entryLocation(x);const b=link('',x.kind==='folder'?'files/'+id(x.id):searchPath(x.name),'suggestItem');b.title=x.name+' — '+loc;b.append(h('span','ellipsis',x.name),h('small','muted ellipsis',loc));return b}),link('查看全部结果|All results|すべて表示',searchPath(q)))
    }
   }catch(e){
    if(!signal.aborted&&!ctrl.signal.aborted){
     if(v===version)lastSuggestKey=''
     if(!(e instanceof DOMException&&e.name==='AbortError'))fail(e)
    }
   }finally{
    if(suggestCtrl===ctrl)suggestCtrl=null
   }
  },300)
 }
 searchBox.onsubmit=e=>{
  e.preventDefault()
  if(searchIme.guard())return
  const q=search.value.trim()
  if(!q)return
  if(Array.from(q).length>100){
   search.setAttribute('aria-invalid','true')
   toast(t('搜索关键词不能超过 100 个字符|Search query cannot exceed 100 characters|検索キーワードは100文字以内で入力してください'),true)
   return
  }
  search.removeAttribute('aria-invalid')
  cancelPendingSuggest(true)
  go(searchPath(q))
 }
 search.addEventListener('compositionstart',()=>{cancelPendingSuggest()},{signal})
 search.addEventListener('compositionend',()=>{runSuggest()},{signal})
 search.oninput=ev=>{if(searchIme.active||(ev instanceof InputEvent&&ev.isComposing)){cancelPendingSuggest();return}runSuggest()}
 scopeSelect.onchange=()=>{if(!searchIme.active)runSuggest()}
 searchBox.onkeydown=e=>{
  if(e.key==='Escape'||(e.code==='Escape'&&imeEvent(e))){
   const active=document.activeElement
   if(active&&active!==search&&suggest.contains(active)){
    if(searchIme.guard(e)){
     if(e.key==='Escape')e.preventDefault()
     e.stopPropagation()
     return
    }
    e.preventDefault()
    e.stopPropagation()
    cancelPendingSuggest(true)
    search.focus({preventScroll:true})
    return
   }
  }
  if(e.key==='Enter'||e.key==='ArrowDown'||e.key==='ArrowUp'){
   if(searchIme.guard(e)){if(e.key==='Enter')e.preventDefault();return}
  }else if(!searchIme.active&&!imeEvent(e)){
   searchIme.clearRecent()
  }
  if(e.key==='ArrowDown'||e.key==='ArrowUp'){
   const choices=[search,...suggest.querySelectorAll('button')]
   const index=choices.indexOf(document.activeElement as HTMLInputElement)
   choices[(index+(e.key==='ArrowDown'?1:-1)+choices.length)%choices.length].focus()
   e.preventDefault()
  }
 }
 search.onkeydown=e=>{
  if(e.key==='Escape'||(e.code==='Escape'&&imeEvent(e))){
   if(searchIme.guard(e)){
    if(e.key==='Escape')e.preventDefault()
    e.stopPropagation()
    return
   }
   cancelPendingSuggest(true)
   search.blur()
  }
 }
 window.addEventListener('keydown',e=>{
  if(appIme.guard(e)||document.querySelector('dialog[open]'))return
  if((e.metaKey||e.ctrlKey)&&e.key.toLowerCase()==='k'){e.preventDefault();search.focus();return}
  if(!e.ctrlKey&&!e.metaKey&&!e.altKey&&e.key==='/'){
   const tgt=e.target instanceof Element?e.target:null
   if(e.defaultPrevented||e.repeat||!tgt||tgt!==document.activeElement||tgt.closest('textarea,select,[contenteditable]'))return
   if(tgt.matches('input')&&!tgt.matches('.explorer .table > .fileRow[data-entry-id] > .rowCheck > input[type="checkbox"][name="selected"]'))return
   if(!tgt.closest('.workspace .explorer .table,.workspace .inspector'))return
   e.preventDefault()
   search.focus()
  }
 },{signal})
 const userMenu=()=>modal(sections.settings,logo(),row(userAvatar(me,'avatarLg'),hint(me.displayName||me.username)),appearance(),customSchemeFallbackNotice(),link(sections.settings,'settings'),link(pages.about,'about'),manager&&link(management,'admin/dashboard'),btn(logout,async()=>{
  if(!confirmLeaveIfUnsaved())return
  await post('/logout')
  clearUnsavedGuards()
  stopMiniPlayers()
  notifSync.broadcastLogout(uid)
  notifSync.stop()
  spaceSyncDirty.clear()
  state.user=undefined
  clearVerifyReturn()
  clearFocusIntent()
  try{sessionStorage.removeItem('drive.notice');sessionStorage.removeItem('drive.admin.drRisk.hide');sessionStorage.removeItem('drive.admin.jobs.kind')}catch{}
  clearPostLogin()
  location.replace('/')
 },'danger'))
 const bell=link('','notifications','icon bellBtn')
 const bellBadge=h('span','navBadge')
 bellBadge.hidden=true
 bell.append(glyph('notifications'),bellBadge)
 const setUnread=(n:number)=>{
  if(signal.aborted||state.user?.id!==uid)return
  const count=Number.isFinite(n)&&n>0?Math.floor(n):0
  me.unreadNotifications=count
  bellBadge.hidden=count===0
  bellBadge.textContent=count>99?'99+':String(count)
  const baseLabel=t(sections.notifications)
  const fullLabel=count>0
   ?`${baseLabel}（${count} ${t('条未读|unread|件の未読')}）`
   :`${baseLabel}（${t('无未读|no unread|未読なし')}）`
  bell.title=fullLabel
  bell.setAttribute('aria-label',fullLabel)
 }
 setUnread(Number(me.unreadNotifications||0))
 let unreadReqGen=0
 let unreadCtrl:AbortController|null=null
 const abortUnreadSync=()=>{if(unreadCtrl){unreadCtrl.abort();unreadCtrl=null}}
 signal.addEventListener('abort',()=>{unreadReqGen++;abortUnreadSync()},{once:true})
 const syncUnread=async()=>{
  if(signal.aborted||state.user?.id!==uid)return
  const myGen=++unreadReqGen
  abortUnreadSync()
  const ctrl=new AbortController()
  unreadCtrl=ctrl
  const nSeq=nextNotifSyncSeq()
  try{
   const r:unknown=await api('/notifications?limit=1','GET',undefined,ctrl.signal)
   if(signal.aborted||ctrl.signal.aborted||state.user?.id!==uid||myGen!==unreadReqGen)return
   const unreadVal=r&&typeof r==='object'&&!Array.isArray(r)?(r as Data).unread:undefined
   if(typeof unreadVal==='number'&&Number.isSafeInteger(unreadVal)&&unreadVal>=0&&canApplyNotifSync(uid,nSeq)){
    markNotifSyncApplied(uid,nSeq)
    setUnread(unreadVal)
   }
  }catch{}finally{
   if(unreadCtrl===ctrl)unreadCtrl=null
  }
 }
 window.addEventListener('notificationschanged',ev=>{
  const d=(ev as CustomEvent<{uid?:string;unread?:number;sync?:boolean}>).detail
  if(!d||d.uid!==uid||state.user?.id!==uid)return
  if(typeof d.unread==='number'){
   unreadReqGen++
   abortUnreadSync()
   setUnread(d.unread)
  }else if(d.sync&&page!=='notifications')void syncUnread()
 },{signal})
 if(page!=='notifications')void syncUnread()
 const profileLabel=(me.displayName||me.username)+' · '+t(sections.settings)
 const profileBtn=btn('',userMenu,'profile icon')
 profileBtn.title=profileLabel
 profileBtn.setAttribute('aria-label',profileLabel)
 profileBtn.append(userAvatar(me))
 let folderReadOnly=false
 let folderTargetId=''
 const waitingForFolder=()=>page==='files'&&!!arg&&folderTargetId!==arg
 let folderTargetLabel=''
 let uploadMenuSeq=0
 let uploadLoading=false
 let activeUploadMenu:HTMLDialogElement|null=null
 const uploadTitle='上传文件|Upload files|ファイルをアップロード'
 const uploadReadOnlyTitle='当前共享文件夹为只读，无法上传|This shared folder is read-only; uploads are disabled|この共有フォルダは読み取り専用のためアップロードできません'
 let uploadBtn:HTMLButtonElement|null=null
 const syncUploadBtn=()=>{
  if(!uploadBtn)return
  const blocked=waitingForFolder()||folderReadOnly
  const disabled=blocked||uploadLoading
  uploadBtn.hidden=blocked
  uploadBtn.disabled=disabled
  uploadBtn.setAttribute('aria-disabled',String(disabled))
  if(uploadLoading)uploadBtn.setAttribute('aria-busy','true')
  else uploadBtn.removeAttribute('aria-busy')
  const tip=t(folderReadOnly?uploadReadOnlyTitle:uploadTitle)
  uploadBtn.title=tip
  uploadBtn.setAttribute('aria-label',tip)
 }
 const openUploadMenu=(fromRetry=false)=>{
  if(signal.aborted||state.user?.id!==uid)return
  if(waitingForFolder())return
  if(folderReadOnly){toast(t(uploadReadOnlyTitle),true);return}
  if(uploadLoading)return
  const seq=++uploadMenuSeq
  const targetParent=page==='files'?arg:''
  const canOpen=()=>seq===uploadMenuSeq&&!signal.aborted&&!folderReadOnly&&state.user?.id===uid
  const wasFocused=!fromRetry&&Boolean(uploadBtn&&document.activeElement===uploadBtn)
  uploadLoading=true
  syncUploadBtn()
  document.querySelectorAll('.chunkUpdateToast').forEach(el=>el.remove())
  void lazyChunk(()=>import('./upload')).then(um=>{
   if(!canOpen()||document.querySelector('dialog[open]'))return
   const targetLabel=targetParent?(folderTargetId===targetParent?folderTargetLabel:''):t(views.files)
   const menuDlg=um.uploadMenu(targetParent,()=>{
    const openCreate=(retryCreate=false)=>{
     if(signal.aborted||folderReadOnly||state.user?.id!==uid)return
     document.querySelectorAll('.chunkUpdateToast').forEach(el=>el.remove())
     void lazyChunk(()=>import('./drive')).then(dm=>{
      if(signal.aborted||folderReadOnly||state.user?.id!==uid)return
      dm.create(targetParent,uploadBtn,{signal},targetLabel)
     }).catch(e=>{
      if(signal.aborted||folderReadOnly||state.user?.id!==uid)return
      if(isChunkLoadError(e)){
       showChunkLoadNotice(message(e),{
        signal,
        focusRetry:retryCreate,
        onRetry:()=>openCreate(true)
       })
       return
      }
      if(isModuleExecError(e)){
       showChunkLoadNotice(message(e),{signal,focusRetry:retryCreate})
       return
      }
      fail(e)
     })
    }
    openCreate(false)
   },targetLabel,{
    opener:uploadBtn,
    signal,
    blocked:()=>folderReadOnly,
    blockedMessage:uploadReadOnlyTitle
   })
   activeUploadMenu=menuDlg
   menuDlg.addEventListener('close',()=>{if(activeUploadMenu===menuDlg)activeUploadMenu=null},{once:true})
  }).catch(e=>{
   if(!canOpen())return
   if(isChunkLoadError(e)){
    showChunkLoadNotice(message(e),{
     signal,
     focusRetry:fromRetry,
     onRetry:()=>{if(canOpen())openUploadMenu(true)}
    })
    return
   }
   if(isModuleExecError(e)){
    showChunkLoadNotice(message(e),{signal,focusRetry:fromRetry})
    return
   }
   fail(e)
  }).finally(()=>{
   if(seq===uploadMenuSeq){
    uploadLoading=false
    syncUploadBtn()
    if(wasFocused&&!fromRetry&&uploadBtn?.isConnected&&!uploadBtn.disabled&&!document.querySelector('dialog[open]')&&(!document.activeElement||document.activeElement===document.body)){
     uploadBtn.focus({preventScroll:true})
    }
   }
  })
 }
 uploadBtn=!isAdmin?btn('↑ 上传|↑ Upload|↑ アップロード',()=>openUploadMenu(false),'primary',uploadTitle):null
 if(uploadBtn){
  if(waitingForFolder())syncUploadBtn()
  window.addEventListener('drivefolderstate',ev=>{
   const det=(ev as CustomEvent<{writable?:boolean;parentId?:string;targetLabel?:string;sharedTarget?:boolean}>).detail
   if(page==='files'&&det?.parentId!==arg)return
   const writable=det?.writable===true
   folderReadOnly=!writable
   folderTargetId=typeof det?.parentId==='string'?det.parentId:''
   folderTargetLabel=typeof det?.targetLabel==='string'?det.targetLabel:''
   refreshUsageScope?.(page==='shared'||det?.sharedTarget===true)
   syncUploadBtn()
   if(folderReadOnly&&activeUploadMenu?.open){
    activeUploadMenu.close()
    toast(t(uploadReadOnlyTitle),true)
   }
  },{signal})
 }
 const navMenuLabel='导航菜单|Navigation menu|ナビゲーションメニュー'
 let menuBtn:HTMLButtonElement|null=null
 const setNavOpen=(open:boolean,restoreFocus=false)=>{
  nav.classList.toggle('open',open)
  menuBtn?.setAttribute('aria-expanded',String(open))
  if(open){
   const target=nav.querySelector<HTMLElement>('.active,button')
   target?.focus({preventScroll:true})
  }else if(restoreFocus&&menuBtn?.isConnected){
   menuBtn.focus({preventScroll:true})
  }
 }
 menuBtn=btn('☰',()=>setNavOpen(!nav.classList.contains('open')),'mobile icon',navMenuLabel)
 menuBtn.setAttribute('aria-controls','shell-nav')
 menuBtn.setAttribute('aria-expanded','false')
 nav.addEventListener('click',ev=>{
  if(ev.target instanceof Element&&ev.target.closest('button')&&nav.classList.contains('open'))setNavOpen(false)
 },{signal})
 window.addEventListener('keydown',ev=>{
  if(appIme.guard(ev))return
  if(ev.key==='Escape'&&nav.classList.contains('open')&&!document.querySelector('dialog[open]')){
   ev.preventDefault()
   setNavOpen(false,true)
  }
 },{signal})
 document.addEventListener('click',ev=>{
  if(!nav.classList.contains('open'))return
  const target=ev.target instanceof Node?ev.target:null
  if(target&&(nav.contains(target)||menuBtn?.contains(target)))return
  setNavOpen(false)
 },{signal})
 const top=h('header','row top',menuBtn,logo(),searchBox,uploadBtn,bell,profileBtn)
 const bottom=h('nav','bottom mobile',...['files','recent','links','settings'].map(k=>{
  const b=link(views[k]||sections[k],k,page===k?'active':'')
  if(page===k)b.setAttribute('aria-current','page')
  return b
 }))
 bottom.setAttribute('aria-label',t('快捷导航|Quick navigation|クイックナビゲーション'))
 let body:HTMLElement
 if(isAdmin)body=lazyMount(async s=>(await lazyChunk(()=>import('./admin'))).admin(key,s),signal)
 else if(page==='links')body=lazyMount(async s=>(await lazyChunk(()=>import('./media'))).shares(s),signal)
 else if(Object.hasOwn(sections,page)||page==='space'||page==='verify')body=lazyMount(async s=>(await lazyChunk(()=>import('./personal'))).account(page,s),signal)
 else if(Object.hasOwn(views,page)||page==='search'||page==='large'||page==='other'){
  const slot=h('section','scroll',h('div','loading',t('加载中…|Loading…|読み込み中…')))
  const routeHash=location.hash
  let driveMountSeq=0
  let lastMountErrMsg=''
  const canFocusSlot=()=>{
   if(signal.aborted||location.hash!==routeHash||!slot.isConnected||document.querySelector('dialog[open]'))return false
   const active=document.activeElement
   return !active||active===document.body||!active.isConnected||slot.contains(active)
  }
  const mountDrive=(fromRetry=false)=>{
   if(signal.aborted||location.hash!==routeHash||(fromRetry&&!slot.isConnected))return
   const mySeq=++driveMountSeq
   slot.setAttribute('aria-busy','true')
   slot.replaceChildren(h('div','loading',t('加载中…|Loading…|読み込み中…')))
   void lazyChunk(()=>import('./drive')).then(m=>{
    if(signal.aborted||location.hash!==routeHash||mySeq!==driveMountSeq||!slot.isConnected)return
    lastMountErrMsg=''
    const shouldFocus=fromRetry&&canFocusSlot()
    slot.setAttribute('aria-busy','false')
    const driveEl=m.drive(page,arg,signal,scope)
    slot.replaceWith(driveEl)
    if(shouldFocus&&driveEl.isConnected&&!document.querySelector('dialog[open]')){
     const target=driveEl.querySelector<HTMLElement>('button:not(:disabled),a[href],input:not(:disabled),select:not(:disabled),textarea:not(:disabled),[tabindex]:not([tabindex="-1"])')
     target?.focus({preventScroll:true})
    }
   },e=>{
    if(signal.aborted||location.hash!==routeHash||mySeq!==driveMountSeq||!slot.isConnected)return
    slot.setAttribute('aria-busy','false')
    const errMsg=message(e)
    const errEl=h('div','error',errMsg)
    if(errMsg!==lastMountErrMsg){
     lastMountErrMsg=errMsg
     errEl.setAttribute('role','alert')
    }
    const refreshBtn=btn('刷新页面|Refresh page|ページを再読み込み',()=>location.reload(),'primary')
    const retryBtn=isModuleExecError(e)?null:btn(retry,()=>mountDrive(true),'outline')
    slot.replaceChildren(div(errEl,row(refreshBtn,retryBtn)))
    const focusEl=retryBtn||refreshBtn
    if(fromRetry&&focusEl.isConnected&&canFocusSlot()){
     focusEl.focus({preventScroll:true})
    }
   })
  }
  mountDrive()
  return h('main','shell',top,nav,h('div','shellMain',verifyEmailBanner(page),announcementBanner(),slot),bottom)
 }
 else body=statusStateCard({kind:'404',standalone:false,onHome:()=>go('files'),homeLabel:views.files})
 const heading=page==='verify'?'验证邮箱|Verify email|メール確認':(items[key]||'')
 return h('main','shell',top,nav,h('div','shellMain',verifyEmailBanner(page),announcementBanner(),h('section','scroll',div(title(heading),body,footer()))),bottom)
}
export function mount(root:HTMLElement){
 let ctrl=new AbortController(),ready=false
 let setupMod:typeof import('./setup')|null=null
 let authMod:typeof import('./auth')|null=null
 let reconciledUploadUid=''
 let legalReturnRoute=''
 let pendingPageReadLang:{page:string;lang:PageLang}|null=null
 let committedHash=location.hash
 let revertingHash=false
 let focusAfterStartupRetry=false
 let lastStartupErrKey=''
 function route(){
 const fromStartupRetry=focusAfterStartupRetry
 focusAfterStartupRetry=false
 ctrl.abort();ctrl=new AbortController()
 abortPendingLangPref()
 const signal=ctrl.signal
 if(ready)stopMiniPlayers(state.user?.id||'')
 committedHash=location.hash
 document.querySelectorAll('dialog').forEach(d=>d.close())
 const rawHash=location.hash.slice(1)
 const [rawPath,rawHashQuery='']=(rawHash||location.pathname).split('?')
 const paths=rawPath.replace(/^\//,'').split('/')
 let page=paths[0]||'files',arg='',scope='',localOnly=false,rawReturnTo=''
 try{
  const qs=new URLSearchParams(rawHash?rawHashQuery:location.search)
  const searchQs=new URLSearchParams(location.search)
  if(page==='search')scope=decodeURIComponent(paths[2]||'')
  arg=decodeURIComponent(paths[1]||qs.get(page==='register'?'invite':'token')||(page==='invite'?qs.get('invite'):'')||'')
  localOnly=qs.get('local')==='1'||searchQs.get('local')==='1'
  rawReturnTo=qs.get('returnTo')||qs.get('next')||searchQs.get('returnTo')||searchQs.get('next')||''
 }catch{}
 const challenge=document.querySelector<HTMLMetaElement>('meta[name=drive-challenge]')
 const cbMatch=location.pathname.match(/^\/api\/v1\/auth\/(oauth2|oidc|google|microsoft|github|wechat|wechat-in|qq|alipay)\/callback$/)
 if(challenge||cbMatch){
 const cbProvider=cbMatch?cbMatch[1]:(location.pathname==='/api/v1/auth/apple/callback'?'apple':'')
 const path=location.pathname.slice(base.length)+location.search
 history.replaceState(null,'','/')
 const box=div()
 root.replaceChildren(lazyMount(async ()=>{
  const {guest,providerName,secondFactorForm}=await lazyChunk(()=>import('./auth'))
  // load() requires a connected host. lazyMount attaches guest(box) after this loader returns.
  requestAnimationFrame(()=>void load(box,async()=>{
  try{
  const rawMetaChallenge=challenge?String(challenge.content||'').trim():''
  challenge?.remove()
  if(challenge&&!/^[a-zA-Z0-9_-]{20,128}$/.test(rawMetaChallenge)){
   throw Error(t('二次验证凭证无效或已失效，请返回登录页重试。|Two-step verification challenge is invalid or expired. Return to sign in and try again.|二段階認証のチャレンジが無効または期限切れです。ログイン画面へ戻って再試行してください。'))
  }
  const result:Record<string,any>=challenge?{challengeId:rawMetaChallenge}:await api(path)
  if(signal.aborted||!box.isConnected)return []
  if(result.testLogin){
   toast(t('快捷登录测试通过（未创建登录会话）|Test sign-in passed (no user session created)|テストログインに成功しました（セッションは作成していません）'))
   location.replace('/#/admin/providers?tested='+encodeURIComponent(String(result.provider||'')))
   return []
  }
  if(result.challengeId){
   const totpHeading=title('二次验证|Two-step verification|二段階認証')
   const provLabel=cbProvider?providerName(cbProvider,cbProvider):''
   const totpIntro=h('p','envNotice wrap',provLabel
    ?`${t('已通过|Signed in with |確認済み：')}「${provLabel}」${t('身份验证；本账号已开启本站二次验证，请输入验证器 6 位码或一次性恢复码以完成登录（完成后将返回原目标页面）。| — this account requires two-step verification. Enter your 6-digit authenticator code or a one-time recovery code to finish signing in (you will be returned to your destination afterward).| — このアカウントには二段階認証が有効です。6桁の確認コードまたは使い捨て復旧コードを入力してログインを完了してください（完了後に元のページへ戻ります）。')}`
    :t('已完成第一步身份验证；本账号已开启本站二次验证，请输入验证器 6 位码或一次性恢复码以完成登录（完成后将返回原目标页面）。|Step 1 verified — this account requires two-step verification. Enter your 6-digit authenticator code or a one-time recovery code to finish signing in (you will be returned to your destination afterward).|第一段階の認証が完了しました。このアカウントには二段階認証が有効です。6桁の確認コードまたは使い捨て復旧コードを入力してログインを完了してください。'))
   const safeCbRet=result.returnTo?sanitizeInternalReturnRoute(String(result.returnTo)):''
   requestAnimationFrame(()=>{
    if(!signal.aborted&&box.isConnected&&document.activeElement===document.body)box.querySelector('input')?.focus()
   })
   return [
    totpHeading,
    totpIntro,
    secondFactorForm('登录|Sign in|ログイン',async v=>{
     try{
      const res=await post('/login/totp',{...v,challengeId:result.challengeId})
      if(signal.aborted||!box.isConnected)return
      const dest=safeCbRet||consumePostLogin()
      if(res?.recoveryUsed){
       const rem=typeof res.recoveryCodesRemaining==='number'&&Number.isFinite(res.recoveryCodesRemaining)?Math.max(0,Math.trunc(res.recoveryCodesRemaining)):0
       const warn=rem<3
        ?`已使用一次性恢复码登录，当前仅剩 ${rem} 个，请尽快前往个人设置重新生成。|Signed in with a recovery code. Only ${rem} remaining — regenerate them soon in Settings.|復旧コードでログインしました。残り ${rem} 個です。個人設定で早めに再生成してください。`
        :`已使用一次性恢复码登录，当前剩余 ${rem} 个。|Signed in with a recovery code. ${rem} remaining.|復旧コードでログインしました（残り ${rem} 個）。`
       toast(t(warn),rem<3)
      }
      location.replace(dest?'/#/'+dest:'/')
     }catch(e){
      if(signal.aborted||!box.isConnected)return
      if(e instanceof ApiError&&(e.code==='totp_challenge_invalidated'||e.code==='totp_challenge_expired'||e.status===410||e.status===404)){
       toast(message(e),true);go('login');return
      }
      throw e
     }
    }),
    row(link(back,'login','outline'))
   ]
  }
  if(result.oauthRegister){location.replace('/#/oauth-welcome');return []}
  const safeCbRet=result.returnTo?sanitizeInternalReturnRoute(String(result.returnTo)):''
  const dest=result.provider?'':(safeCbRet||consumePostLogin())
  if(result.provider)clearPostLogin()
  location.replace(result.provider?'/#/settings':(dest?'/#/'+dest:'/'))
  return []
  }catch(e){
   const heading=title('快捷登录未完成|Quick sign-in could not be completed|外部ログインを完了できませんでした')
   heading.tabIndex=-1
   const provLabel=cbProvider?providerName(cbProvider,cbProvider):''
   const errText=e instanceof ApiError&&e.status===501&&e.code==='unavailable'
    ?(provLabel
      ?`${t('当前无法通过|Unable to sign in with |現在利用できません：')}「${provLabel}」${t('完成操作（该快捷登录方式当前不可用，可能已停用或服务端配置已变更）。请返回登录页改用账号密码或其他可用方式。| (this quick sign-in method is currently unavailable—it may have been disabled or reconfigured). Return to the sign-in page to use your password or another available method.|（この外部ログインは無効化または設定変更により利用できない可能性があります）。ログイン画面へ戻り、パスワードまたは他の方法をご利用ください。')}`
      :t('该快捷登录方式当前不可用（可能已停用或服务端配置已变更）。请返回登录页改用账号密码或其他可用方式。|This quick sign-in method is currently unavailable (it may have been disabled or reconfigured). Return to the sign-in page to use your password or another available method.|この外部ログインは現在利用できません（無効化または設定変更の可能性があります）。ログイン画面へ戻り、パスワードまたは他の方法をご利用ください。'))
    :message(e)
   const errEl=h('div','error wrap',errText)
   errEl.setAttribute('role','alert')
   const guidance=hint('您可以返回登录页改用账号密码或其他可用的登录方式；原访问目标在登录完成后仍会保留。|Return to the sign-in page to use your password or another available sign-in method; your return destination will be preserved after signing in.|ログイン画面へ戻り、パスワードまたは他の利用可能なログイン方法をお試しください（元の遷移先はログイン後に保持されます）。')
   queueMicrotask(()=>{if(!signal.aborted&&heading.isConnected)heading.focus({preventScroll:true})})
   return [
    heading,
    errEl,
    guidance,
    row(link('返回登录页并选择其他方式|Return to sign in|ログイン画面へ戻る','login','primary'))
   ]
  }
  },signal))
  return guest(box)
 },signal))
 return
 }
 if(page==='login'&&arg==='code')page='code'
 if(page==='d'){location.replace(base+'/d/'+id(arg));return}
 if(page==='s'||page==='public'){
 authMod?.clearAuthFormDraft()
 if(arg){
  legalReturnRoute='s/'+id(arg)
  try{sessionStorage.setItem('drive.publicReturn','s/'+id(arg))}catch{}
 }
 const shell=card()
 const render=()=>{
  if(signal.aborted)return
  const ab=announcementBanner()
  shell.replaceChildren(logo(),appearance(),...(ab?[ab]:[]),lazyMount(async s=>(await lazyChunk(()=>import('./media'))).publicView(arg,s),signal),footer(true))
 }
 root.replaceChildren(h('main','center',shell))
 void api('/site','GET',undefined,signal).then(site=>{if(signal.aborted)return;state.site=site;colors();syncBrandIcons()}).catch(e=>{if(!signal.aborted&&!(e instanceof DOMException&&e.name==='AbortError'))fail(e)}).finally(render)
 return
 }
 if(Object.hasOwn(pages,page)){
 let publicReturn=''
 try{
  const rawPubRet=sessionStorage.getItem('drive.publicReturn')||''
  if(/^s\/[A-Za-z0-9._~%-]+$/.test(rawPubRet))publicReturn=rawPubRet
 }catch{}
 const text=div(),contentSlot=div(),histSlot=div(),shellCard=card(),logoSlot=h('div','row'),bar=row(logoSlot,appearance())
 text.tabIndex=-1
 text.setAttribute('role','region')
 const legalDoc=page==='terms'||page==='privacy'
 const useReadingLanguage=legalDoc||page==='about'
 let userPickedReadLang=false
 let readLang:PageLang=pendingPageReadLang&&pendingPageReadLang.page===page?pendingPageReadLang.lang:normalizeLangCode(lang())
 if(pendingPageReadLang&&pendingPageReadLang.page===page)userPickedReadLang=true
 pendingPageReadLang=null
 let pageData:Data|null=null,unavailable=false,retrying=false,retryErr:string|TypeError|ApiError=''
 let pagesMod:typeof import('./pages')|null=null
 let chunkErr:unknown=null
 let lastChunkAlertMsg=''
 let lastApiAlertMsg=''
 let histEl:HTMLElement|null=null
 let histCtrl:AbortController|null=null
 let loadSeq=0
 let reqCtrl:AbortController|null=null
 const disposeHistory=()=>{
  if(histCtrl){histCtrl.abort();histCtrl=null}
  histEl=null
  histSlot.replaceChildren()
 }
 const abortInflight=()=>{
  loadSeq++
  if(reqCtrl){reqCtrl.abort();reqCtrl=null}
 }
 signal.addEventListener('abort',()=>{abortInflight();disposeHistory()},{once:true})
 const langBtns:Record<PageLang,HTMLButtonElement>={
  zh:btn('简体中文',()=>switchRead('zh'),'outline'),
  en:btn('English',()=>switchRead('en'),'outline'),
  ja:btn('日本語',()=>switchRead('ja'),'outline')
 }
 langBtns.zh.lang='zh-CN'
 langBtns.en.lang='en'
 langBtns.ja.lang='ja'
 const syncLangButtons=()=>{
  for(const l of ['zh','en','ja'] as PageLang[]){
   langBtns[l].className=readLang===l?'primary':'outline'
   langBtns[l].setAttribute('aria-pressed',String(readLang===l))
  }
 }
 const canFocusIn=(scope:HTMLElement)=>{
  if(signal.aborted||!scope.isConnected)return false
  if(document.querySelector('dialog[open]'))return false
  const active=document.activeElement
  return !active||active===document.body||!active.isConnected||scope.contains(active)
 }
 const pickPageLang=(l:PageLang,s:string)=>{
  const parts=s.split('|')
  return parts.length===3?parts[l==='en'?1:l==='ja'?2:0]:s
 }
 const readingLabel=(s:string)=>useReadingLanguage?pickPageLang(readLang,s):t(s)
 const loading=h('div','loading')
 const renderAboutChunkFallback=(execErr=false)=>{
  const L=(s:string)=>pickPageLang(readLang,s)
  const pUrl='https://github.com/IwasakiYouko/UntitledDrive'
  const repoA=h('a','',pUrl)
  repoA.href=pUrl;repoA.rel='noopener noreferrer nofollow';repoA.target='_blank'
  const arrow=h('span','',' ↗');arrow.setAttribute('aria-hidden','true')
  const sr=h('span','srOnly',L('（在新窗口打开外部链接）| (opens external link in a new tab)|（外部リンクを新しいタブで開きます）'))
  repoA.append(arrow,sr)
  const knownSiteName=typeof state.site?.siteName==='string'?state.site.siteName.trim():''
  const sec=h('section','stack legalBox',
   h('h1','',L(pages.about)),
   h('p','muted wrap',L(execErr
    ?'页面组件初始化失败，以下显示基础软件信息；请刷新页面以恢复完整内置说明与离线许可原文。|The page component failed to initialize; basic software details are shown below. Refresh the page to restore full built-in notices and offline license texts.|ページコンポーネントの初期化に失敗したため基本情報のみ表示しています。ページを再読み込みして組み込み案内とオフラインライセンス原文を表示してください。'
    :'页面组件暂未加载，以下显示基础软件信息；完整内置说明与离线许可原文将在恢复连接并重试后展示。|The page component could not be loaded yet; basic software details are shown below. Full built-in notices and offline license texts will appear after reconnecting and retrying.|ページコンポーネントを読み込めなかったため基本情報のみ表示しています。接続回復後に再試行すると組み込み案内とオフラインライセンス原文が表示されます。')),
   h('ul','stack',
    h('li','',L('站点名称：|Site name: |サイト名：'),knownSiteName
     ?h('strong','',knownSiteName)
     :h('span','muted',L('站点信息暂不可用，暂无法确认|Temporarily unavailable; cannot verify yet|サイト情報を読み込めないため確認できません'))),
    h('li','',L('所用软件：|Software: |使用ソフトウェア：'),h('strong','','UntitledDrive')),
    h('li','',L('官方项目（GitHub，仅在点击时打开，本页不主动联网）：|Official project (GitHub; opened only on click, never fetched automatically): |公式プロジェクト（GitHub・クリック時のみ開き自動接続しません）：'),repoA),
    h('li','',L('软件许可证：|Software license: |ソフトウェアライセンス：'),h('strong','','GNU Affero General Public License v3.0 only (AGPL-3.0-only)'))
   ),
   h('p','muted wrap',L('关于页默认不主动联网，且绝不向 GitHub 发送用户数据；任何升级均由站点运维在服务器手动完成。|The About page is offline by default and never sends user data to GitHub; upgrades are performed manually on the server.|概要ページは既定でオフラインであり、ユーザーデータを GitHub へ送信しません。アップグレードはサーバー上で手動実施します。'))
  )
  sec.lang=readLang==='zh'?'zh-CN':readLang
  return sec
 }
 const renderChunkFailure=(focusRetry=false,announceErr=false)=>{
  syncLangButtons()
  disposeHistory()
  const errMsg=isChunkLoadError(chunkErr)||isModuleExecError(chunkErr)?readingLabel(chunkErr.labels):message(chunkErr)
  const errEl=h('div','error',errMsg)
  if(announceErr&&errMsg!==lastChunkAlertMsg){
   lastChunkAlertMsg=errMsg
   errEl.role='alert'
  }
  const canRetry=!isModuleExecError(chunkErr)
  const refreshBtn=btn(readingLabel(refreshPageLabel),()=>location.reload(),'primary')
  const retryBtn=canRetry?btn(readingLabel(retrying?'正在重试…|Retrying…|再試行中…':retry),()=>void loadPage(true),'outline'):null
  if(retryBtn){
   retryBtn.dataset.pageRetry='1'
   retryBtn.disabled=retrying
   if(retrying)retryBtn.setAttribute('aria-busy','true')
  }
  const fallbackHeading=page!=='about'?h('h1','',pickPageLang(readLang,pages[page]||page)):null
  if(fallbackHeading)fallbackHeading.lang=readLang==='zh'?'zh-CN':readLang
  const kids:Child[]=[
   fallbackHeading,
   errEl,
   row(refreshBtn,retryBtn),
   page==='about'?renderAboutChunkFallback(!canRetry):null
  ]
  text.replaceChildren(...kids.filter((x):x is Node|string=>!!x))
  const focusEl=retryBtn||refreshBtn
  if(focusRetry&&focusEl.isConnected&&canFocusIn(text))focusEl.focus({preventScroll:true})
 }
 const renderLoaded=(rebuildHistory=false,announceRetryErr=false)=>{
  syncLangButtons()
  const mod=pagesMod,data=pageData
  if(!mod||!data)return
  const rendered=mod.renderPublicSitePage(page,data,readLang,{
   unavailable,
   onRetry:unavailable?()=>void loadPage(true):undefined,
   retrying,
   retryError:retryErr
  })
  if(retryErr){
   const alert=rendered.el.querySelector('[role="alert"]')
   const alertMsg=alert?.textContent||''
   if(announceRetryErr&&alertMsg!==lastApiAlertMsg){
    lastApiAlertMsg=alertMsg
   }else{
    alert?.removeAttribute('role')
   }
  }
  contentSlot.replaceChildren(rendered.el)
  if(rebuildHistory){
   disposeHistory()
   if(!unavailable){
    const hc=new AbortController()
    histCtrl=hc
    const onRouteAbort=()=>hc.abort()
    signal.addEventListener('abort',onRouteAbort,{once:true})
    hc.signal.addEventListener('abort',()=>signal.removeEventListener('abort',onRouteAbort),{once:true})
    histEl=mod.legalHistorySection(page,data,()=>readLang,hc.signal)
    if(histEl)histSlot.replaceChildren(histEl)
   }
  }else if(histEl){
   histEl.dispatchEvent(new Event('pagelangchange'))
  }
  if(contentSlot.parentElement!==text||histSlot.parentElement!==text){
   text.replaceChildren(contentSlot,histSlot)
  }
 }
 const switchRead=(next:PageLang)=>{
  userPickedReadLang=true
  readLang=next
  syncReading()
  syncLangButtons()
  if(pagesMod&&pageData)renderLoaded(false)
  else if(chunkErr)renderChunkFailure(false)
 }
 syncLangButtons()
 const readHint=h('small','muted')
 const readLangBar=h('div','row legalLangBar',readHint,langBtns.zh,langBtns.en,langBtns.ja)
 readLangBar.setAttribute('role','group')
 const resolveBack=()=>{
  const target=legalReturnRoute||publicReturn||(state.site?.installed===false?'setup':(state.user?'files':'login'))
  const label=/^s\//.test(target)
   ?'返回分享页|Back to share|共有ページに戻る'
   :target==='setup'
    ?'返回安装向导|Back to setup|セットアップに戻る'
    :legalDoc&&/^(register|invite|oauth-welcome)([/?]|$)/.test(target)?'返回注册页|Back to registration|登録画面に戻る':back
  return {target,label}
 }
 const backLink=btn('',()=>go(resolveBack().target),'outline')
 const footerWrap=div()
 const syncReading=()=>{
  if(useReadingLanguage)text.lang=readLangBar.lang=backLink.lang=readLang==='zh'?'zh-CN':readLang
  const label=readingLabel(pages[page]||page)
  text.setAttribute('aria-label',label)
  document.title=`${label} · ${brand()}`
  readHint.textContent=readingLabel('页内阅读语言（仅影响本页，不改界面语言）：|Reading language (this page only): |このページの表示言語（UI設定は変更しません）：')
  readLangBar.setAttribute('aria-label',readingLabel('页内阅读语言（仅影响本页，不改界面语言）|Reading language (this page only)|このページの表示言語（UI設定は変更しません）'))
  backLink.textContent=readingLabel(resolveBack().label)
  loading.textContent=readingLabel('加载中…|Loading…|読み込み中…')
 }
 const syncChrome=()=>{
  syncReading()
  logoSlot.replaceChildren(logo())
  if(!footerWrap.contains(document.activeElement)||!footerWrap.childElementCount){
   footerWrap.replaceChildren(footer(page==='about'||!state.user,page))
  }
 }
 shellCard.replaceChildren(bar,readLangBar,text,backLink,footerWrap)
 root.replaceChildren(h('main','center',shellCard))
 syncChrome()
 const loadPage=async(fromRetry=false)=>{
  if(signal.aborted||!text.isConnected)return
  const hadStaticPage=Boolean(pagesMod&&pageData)
  const hadChunkErr=Boolean(!pagesMod&&chunkErr)
  abortInflight()
  const mySeq=loadSeq
  const ctrl=new AbortController()
  reqCtrl=ctrl
  const onAbort=()=>ctrl.abort()
  signal.addEventListener('abort',onAbort,{once:true})
  try{
   if(hadStaticPage&&fromRetry){
    retrying=true;retryErr=''
    renderLoaded(false)
   }else if(hadChunkErr&&fromRetry){
    retrying=true;retryErr=''
    renderChunkFailure(false)
   }else{
    chunkErr=null
    retrying=false;retryErr=''
    disposeHistory()
    text.replaceChildren(loading)
   }
   if(!pagesMod){
    try{
     const mod=await lazyChunk(()=>import('./pages'))
     if(signal.aborted||ctrl.signal.aborted||mySeq!==loadSeq||!text.isConnected)return
     pagesMod=mod
     chunkErr=null
     lastChunkAlertMsg=''
     if(hadChunkErr&&fromRetry){
      retrying=false
      text.replaceChildren(loading)
     }
    }catch(e){
     if(signal.aborted||ctrl.signal.aborted||mySeq!==loadSeq||!text.isConnected)return
     retrying=false
     chunkErr=e
     renderChunkFailure(fromRetry,true)
     return
    }
   }
   if(!state.site?.siteName||typeof state.site?.installed!=='boolean'){
    try{
     const s=await api('/site','GET',undefined,ctrl.signal)
     if(signal.aborted||ctrl.signal.aborted||mySeq!==loadSeq||!text.isConnected)return
     if(s&&typeof s==='object'&&!Array.isArray(s)){
      const prevUiLang=lang()
      state.site=s;syncTheme();colors();syncBrandIcons()
      if(lang()!==prevUiLang){
       if(userPickedReadLang)pendingPageReadLang={page,lang:readLang}
       state.refresh()
       return
      }
      syncChrome()
     }
    }catch{}
   }
   try{
    const r=await api('/pages/'+page,'GET',undefined,ctrl.signal)
    if(signal.aborted||ctrl.signal.aborted||mySeq!==loadSeq||!text.isConnected)return
    if(!r||typeof r!=='object'||Array.isArray(r)||r.slug!==page||typeof r.published!=='boolean')throw new TypeError('invalid page response')
    pageData=r;unavailable=false;retrying=false;retryErr='';lastApiAlertMsg=''
    renderLoaded(true,false)
    if(fromRetry&&canFocusIn(text))text.focus({preventScroll:true})
   }catch(e){
    if(signal.aborted||ctrl.signal.aborted||mySeq!==loadSeq||!text.isConnected||(e instanceof DOMException&&e.name==='AbortError'))return
    retrying=false
    retryErr=fromRetry?(useReadingLanguage&&(e instanceof ApiError||e instanceof TypeError)?e:message(e)):''
    pageData={slug:page,published:false,operatorConfigured:false};unavailable=true
    renderLoaded(true,true)
    if(fromRetry&&canFocusIn(text)){
     text.querySelector<HTMLElement>('[data-page-retry="1"]')?.focus({preventScroll:true})
    }
   }
  }finally{
   signal.removeEventListener('abort',onAbort)
   if(reqCtrl===ctrl)reqCtrl=null
  }
 }
 void loadPage(false)
 return
 }
 if(!ready){
 try{sessionStorage.removeItem('drive.publicReturn')}catch{}
 const pending=h('main','center',h('div','loading',t('加载中…|Loading…|読み込み中…')))
 root.replaceChildren(pending)
 void (async()=>{
  try{
   const [site,me]=await Promise.all([api('/setup'),api<User>('/me').catch(e=>{if(e.status===401)return undefined;throw e})])
   if(signal.aborted)return
   lastStartupErrKey=''
   state.site=site;state.user=me;ready=true
   if(state.site.installed){
    clearSetupDraftStorage()
    if(setupMod||hasSetupOutcomeHint()){
     const sm=setupMod||await lazyChunk(()=>import('./setup'))
     setupMod=sm
     if(signal.aborted)return
     sm.forgetInstallation()
     sm.restoreSetupOutcome()
    }
   }
   syncTheme()
   queueMicrotask(()=>{
    if(signal.aborted)return
    const activeBefore=document.activeElement
    const canFocusAfterSuccess=fromStartupRetry&&!document.querySelector('dialog[open]')&&(!activeBefore||activeBefore===document.body||!activeBefore.isConnected||pending.contains(activeBefore))
    route()
    if(canFocusAfterSuccess&&!document.querySelector('dialog[open]')&&(document.activeElement===document.body||document.activeElement===null)){
     root.querySelector<HTMLElement>('main button:not(:disabled),main a[href],main input:not(:disabled),main select:not(:disabled),main textarea:not(:disabled)')?.focus({preventScroll:true})
    }
   })
  }catch(e){
   if(signal.aborted)return
   const activeBefore=document.activeElement
   const canFocusRetry=fromStartupRetry&&!document.querySelector('dialog[open]')&&(!activeBefore||activeBefore===document.body||!activeBefore.isConnected||pending.contains(activeBefore))
   const info=classifyErrorPage(e)
   const errKey=info.kind+':'+(info.requestId||'')
   const errCard=statusStateCard({
    kind:info.kind,
    standalone:true,
    requestId:info.requestId,
    onRetry:()=>{focusAfterStartupRetry=true;ready=false;route()},
    onHome:()=>{lastStartupErrKey='';if(location.pathname!=='/'||location.search)history.replaceState(null,'','/');location.hash='#/files';ready=false;route()}
   })
   if(errKey===lastStartupErrKey){
    errCard.querySelectorAll('[role="alert"]').forEach(el=>el.removeAttribute('role'))
   }else{
    lastStartupErrKey=errKey
   }
   root.replaceChildren(h('main','center',errCard))
   if(canFocusRetry&&errCard.isConnected&&!document.querySelector('dialog[open]')){
    errCard.querySelector<HTMLElement>('[data-status-action="retry"]')?.focus({preventScroll:true})
   }
  }
 })()
 return
 }
 document.title=brand()
 colors()
 syncBrandIcons()
 try{sessionStorage.removeItem('drive.publicReturn')}catch{}
 if(setupMod?.hasSetupCompletion()){
  if(!rawHash||page==='setup'){root.replaceChildren(setupMod.setup('',signal));return}
  setupMod.clearSetupCompletion()
 }
 if(state.site.installed===false||page==='setup'&&!state.site.installed){
  legalReturnRoute='setup'
  authMod?.clearAuthFormDraft()
  stopMiniPlayers()
  notifSync.stop()
  root.replaceChildren(lazyMount(async s=>{
   const sm=setupMod||await lazyChunk(()=>import('./setup'))
   setupMod=sm
   return sm.setup(page==='setup'?arg:'',s)
  },signal))
  return
 }
 if(page==='setup'){
  legalReturnRoute=''
  authMod?.clearAuthFormDraft()
  setupMod?.forgetInstallation()
  clearSetupDraftStorage()
  if(location.search||location.hash.includes('?'))history.replaceState(null,'','/setup')
  const exitHome=()=>{
   if(location.pathname!=='/'||location.search)history.replaceState(null,'','/')
   go(state.user?'files':'login')
  }
  root.replaceChildren(h('main','center',statusStateCard({
   kind:'404',
   standalone:true,
   onHome:exitHome,
   homeLabel:state.user?'返回首页|Go to files|ホームへ':'前往登录|Go to sign in|ログインへ'
  })))
  return
 }
 if(!state.user&&page==='verify'){
 legalReturnRoute='verify'
 authMod?.clearAuthFormDraft()
 root.replaceChildren(lazyMount(async ()=>(await lazyChunk(()=>import('./auth'))).guest(
  title('验证邮箱|Verify email|メール確認'),
  h('p','envNotice wrap',t('当前未登录。验证或更换邮箱须先登录对应账号，并通过近期身份验证。登录后将自动返回验证页面。|You are not signed in. Sign in to your account first to verify or change your email (recent authentication is required). You will return here after signing in.|ログインしていません。メールアドレスの確認・変更にはログインと直近の本人確認が必要です。ログイン後にこのページへ戻ります。')),
  row(
   btn('前往登录|Sign in|ログインへ',()=>{savePostLogin('verify');go('login')},'primary'),
   link(back,'login','outline')
  )
 ),signal))
 return
 }
 if(!state.user&&page==='oauth-welcome'){
  legalReturnRoute='oauth-welcome'
  notifSync.stop()
  root.replaceChildren(lazyMount(async s=>{
   const am=authMod||await lazyChunk(()=>import('./auth'))
   authMod=am
   return am.oauthWelcomeScreen(async invited=>{
    ready=false;state.user=undefined
    const rawDest=consumePostLogin()
    const dest=!invited&&rawDest&&!rawDest.startsWith('admin/')?rawDest:''
    if(dest)go(dest)
    else go('files')
   },s)
  },signal))
  return
 }
 const isInviteEntry=(page==='invite'||page==='register')&&Boolean(arg)
 if(state.user&&isInviteEntry){
  legalReturnRoute=rawPath.replace(/^\//,'')+(rawHash&&rawHashQuery?'?'+rawHashQuery:'')
  authMod?.clearAuthFormDraft()
  const who=state.user.displayName||state.user.username
  const l=lang()
  const msg=l==='en'
   ?`You are already signed in as ${who}. Sign out first if you want to register a new account with this invite link.`
   :l==='ja'
   ?`${who} としてログイン中です。この招待リンクで新しいアカウントを登録するには、先にログアウトしてください。`
   :`你当前已登录为「${who}」。若要使用此邀请链接注册新账号，请先退出当前账号。`
  root.replaceChildren(lazyMount(async ()=>(await lazyChunk(()=>import('./auth'))).guest(
   title('使用邀请链接|Invite link|招待リンク'),
   h('p','envNotice wrap',msg),
   row(
    btn('退出登录并使用此邀请|Sign out & use invite|ログアウトして続行',async()=>{
     const outUid=state.user?.id||''
     await post('/logout')
     stopMiniPlayers()
     if(outUid)notifSync.broadcastLogout(outUid)
     notifSync.stop()
     state.user=undefined
     legalReturnRoute=''
     authMod?.clearAuthFormDraft()
     clearVerifyReturn()
     clearPostLogin()
     clearFocusIntent()
     try{sessionStorage.removeItem('drive.admin.drRisk.hide');sessionStorage.removeItem('drive.admin.jobs.kind')}catch{}
     ready=false
     route()
    },'primary'),
    link('返回我的文件|Go to my files|マイファイルへ','files','outline')
   )
  ),signal))
  return
 }
 if(!state.user||page==='reset'||page==='invite'){
 if(!state.user){
  if(rawReturnTo){
   const safeRet=sanitizeInternalReturnRoute(rawReturnTo)
   if(safeRet)savePostLogin(safeRet)
   else clearPostLogin()
  }else if(rawPath&&!(page==='files'&&!arg)){
   savePostLogin(rawPath)
  }
 }
 const authRouteStr=!rawHash&&isInviteEntry
  ?page+'/'+id(arg)
  :rawPath.replace(/^\//,'')+(rawHash&&rawHashQuery?'?'+rawHashQuery:'')
 legalReturnRoute=['login','register','forgot','code','reset','invite'].includes(page)?(authRouteStr||page):(localOnly?'login?local=1':'login')
 reconciledUploadUid=''
 notifSync.stop()
 root.replaceChildren(lazyMount(async s=>{
  const am=authMod||await lazyChunk(()=>import('./auth'))
  authMod=am
  return am.authScreen(page,arg,async()=>{
  ready=false;state.user=undefined
  clearFocusIntent()
  try{sessionStorage.removeItem('drive.admin.drRisk.hide');sessionStorage.removeItem('drive.admin.jobs.kind')}catch{}
  const dest=consumePostLogin()
  if(page==='register'||page==='invite'){
   go('files')
  }else if(dest){
   go(dest)
  }else if(['login','forgot','code','reset'].includes(page)){
   go('files')
  }else{
   if(location.pathname!=='/'||location.search)history.replaceState(null,'','/'+(location.hash||'#/files'))
   route()
  }
  },s,localOnly)
 },signal));return
 }
 if(state.user.totpSetupRequired){
  legalReturnRoute=''
  authMod?.clearAuthFormDraft()
  stopMiniPlayers()
  notifSync.stop()
  const setupCard=card(
   logo(),
   appearance(),
   title('需要开启二次验证|Two-step verification required|二段階認証の設定が必要です'),
   h('p','envNotice wrap',t('站点管理员已要求普通用户开启二次验证。请先完成验证器应用绑定并妥善保存一次性恢复码，完成后即可继续访问网盘。|Your site requires standard users to enable two-step verification. Bind your authenticator app and save your one-time recovery codes to continue.|一般ユーザーには二段階認証の有効化が必須となっています。認証アプリを登録し、使い捨て復旧コードを保存してからご利用ください。')),
   hint('二维码在本地浏览器生成，不外送或缓存；若已超过 10 分钟近期验证窗口，请先完成身份验证再继续。管理员账号不受此要求约束。|QR codes are generated locally in your browser without external services or caching. If the 10-minute recent authentication window expired, confirm your identity first. Administrator accounts are exempt from this policy.|QRコードはブラウザ内でローカル生成されます。10分の本人確認期限が切れた場合は先に本人確認を行ってください。管理者アカウントは対象外です。'),
   row(
    btn('立即设置二次验证|Set up two-step verification|二段階認証を設定する',()=>{
     void lazyChunk(()=>import('./personal')).then(m=>m.enroll(signal,()=>{
      ready=false
      state.user=undefined
      const dest=consumePostLogin()
      if(dest)go(dest)
      else route()
     })).catch(fail)
    },'primary'),
    btn(logout,async()=>{
     const outUid=state.user?.id||''
     await post('/logout')
     stopMiniPlayers()
     if(outUid)notifSync.broadcastLogout(outUid)
     notifSync.stop()
     state.user=undefined
     clearVerifyReturn()
     clearFocusIntent()
     try{sessionStorage.removeItem('drive.notice');sessionStorage.removeItem('drive.admin.drRisk.hide');sessionStorage.removeItem('drive.admin.jobs.kind')}catch{}
  clearPostLogin()
     location.replace('/')
    },'outline')
   ),
   footer()
  )
  root.replaceChildren(h('main','center',setupCard))
  return
 }
 notifSync.ensure(state.user.id,state.user.role||'user')
 const curUid=state.user.id
 if(reconciledUploadUid!==curUid&&hasPendingLocalUploads(curUid)){
  void lazyChunk(()=>import('./upload')).then(um=>um.reconcilePendingUploadReceipts(curUid)).then(done=>{
   if(done&&state.user?.id===curUid)reconciledUploadUid=curUid
  }).catch(()=>{})
 }
 if(page==='admin'){
  if(state.user.role!=='admin'&&state.user.role!=='superadmin'){page='files';arg=''}
  else if(!Object.hasOwn(adminPages,arg))arg='dashboard'
 }
 if(!(page==='admin'&&arg==='jobs')){
  try{sessionStorage.removeItem('drive.admin.jobs.kind')}catch{}
 }
 if(['login','register','forgot','code','oauth-welcome'].includes(page))page='files'
 clearPostLogin()
 authMod?.clearAuthFormDraft()
 legalReturnRoute=page==='admin'?'admin/'+arg:(arg?(page==='search'&&scope?`${page}/${id(arg)}/${id(scope)}`:`${page}/${id(arg)}`):page)
 root.replaceChildren(shell(page,arg,signal,scope))
 }
 state.refresh=route
 window.addEventListener('themechange',colors)
 const clearSessionAndGoLogin=(preserveRoute=false)=>{
  if(preserveRoute){
   const curRoute=location.hash.replace(/^#\/?/,'')
   if(curRoute&&!/^(login|register|forgot|code|reset|setup|oauth-welcome)/.test(curRoute))savePostLogin(curRoute)
  }else{
   clearPostLogin()
  }
  legalReturnRoute=''
  authMod?.clearAuthFormDraft()
  reconciledUploadUid=''
  notifSync.stop()
  ctrl.abort()
  stopMiniPlayers()
  document.querySelectorAll('.player,.tasks,.toast').forEach(el=>el.remove())
  spaceSyncDirty.clear()
  state.user=undefined;clearVerifyReturn();clearFocusIntent()
  try{sessionStorage.removeItem('drive.notice');sessionStorage.removeItem('drive.admin.drRisk.hide');sessionStorage.removeItem('drive.admin.jobs.kind')}catch{}
  syncTheme();ready=false;route()
 }
 let idleReloginOpen=false
 const openAdminIdleRelogin=async(idleMins?:number)=>{
  if(idleReloginOpen||!state.user)return
  idleReloginOpen=true
  const prevUser=state.user
  const prevUid=prevUser.id
  const mins=typeof idleMins==='number'&&idleMins>0?Math.trunc(idleMins):(typeof prevUser.adminIdleMinutes==='number'&&prevUser.adminIdleMinutes>0?Math.trunc(prevUser.adminIdleMinutes):30)
  notifSync.stop()
  try{
   const authMod=await lazyChunk(()=>import('./auth'))
   let resumed=false
   const l=lang()
   const descText=l==='en'
    ?`Your admin session expired after ${mins} minutes of inactivity. Sign in here to stay on this page with unsaved settings drafts preserved.`
    :l==='ja'
    ?`管理セッションが ${mins} 分間の無操作により期限切れになりました。ここで再ログインすると、未保存の設定内容を保持したまま現在のページを続行できます。`
    :`后台会话已空闲超过 ${mins} 分钟而过期。在此重新登录可留在当前页面并保留未保存的设置草稿。`
   const box=div()
   const userInput=input('username','text',prevUser.username)
   userInput.autocomplete='username'
   let dlg:HTMLDialogElement|null=null
   const renderPasswordStep=()=>{
    box.replaceChildren(
     h('p','envNotice wrap',descText),
     topErrorForm('重新登录并继续|Sign in and continue|再ログインして続行',async v=>{
      await completeRelogin(await authMod.verified('login','/login',v))
     },
      field('用户名或邮箱|Username or email|ユーザー名またはメール',userInput,true),
      authMod.password(),
      field('记住我|Remember me|ログイン状態を保持する',input('remember','checkbox',true))
     )
    )
   }
   const completeRelogin=async(data:Data)=>{
    if(data?.challengeId){
     box.replaceChildren(
      h('p','envNotice wrap',t('请输入二次验证码以完成重新登录。|Enter your two-step verification code to finish signing in.|二段階認証コードを入力して再ログインを完了してください。')),
      authMod.secondFactorForm('确认登录|Verify & sign in|認証してログイン',async v=>{
       try{
        await post('/login/totp',{...v,challengeId:data.challengeId})
       }catch(e){
        if(e instanceof ApiError&&(e.code==='totp_challenge_invalidated'||e.code==='totp_challenge_expired'||e.status===410||e.status===404)){
         toast(message(e),true)
         renderPasswordStep()
         userInput.focus()
         return
        }
        throw e
       }
       await completeRelogin({})
      })
     )
     box.querySelector('input')?.focus()
     return
    }
    const fresh=await api<User>('/me')
    const currentLogin=dlg?.open&&state.user===prevUser
    resumed=true
    state.user=fresh
    if(currentLogin)setDrRiskDismissed(false)
    notifSync.ensure(fresh.id,fresh.role||'user')
    dlg?.close()
    if(fresh.id===prevUid){
     if(currentLogin&&(fresh.role==='admin'||fresh.role==='superadmin'))window.dispatchEvent(new Event('adminrelogin'))
     toast(t('已重新登录，当前页面未保存的内容已保留；请继续操作或再次点击保存。|Signed back in. Unsaved edits on this page were preserved; continue or click Save again.|再ログインしました。未保存の入力は保持されています。操作または保存を再実行してください。'))
    }else{
     spaceSyncDirty.clear()
     ready=false
     route()
    }
   }
   renderPasswordStep()
   dlg=modal(
    '为了安全，请重新登录|For your security, please sign in again|安全のため再ログインしてください',
    box,
    row(btn('前往登录页|Go to sign-in page|ログイン画面へ',()=>dlg?.close(),'outline'))
   )
   dlg.addEventListener('close',()=>{
    idleReloginOpen=false
    if(!resumed)clearSessionAndGoLogin(true)
   },{once:true})
  }catch{
   idleReloginOpen=false
   clearSessionAndGoLogin(true)
  }
 }
 const expired=(ev:Event)=>{if(state.user){
  const detail=(ev as CustomEvent<{code?:string;idleMinutes?:number}>)?.detail
  if(detail?.code==='admin_idle_expired'){
   void openAdminIdleRelogin(detail.idleMinutes)
   return
  }
  clearSessionAndGoLogin(false)
 }}
 const onHashChange=()=>{
  if(revertingHash){revertingHash=false;return}
  if(location.hash!==committedHash&&!confirmLeaveIfUnsaved()){
   clearFocusIntent()
   try{sessionStorage.removeItem('drive.admin.jobs.kind')}catch{}
   try{history.replaceState(null,'',committedHash||(location.pathname+location.search))}
   catch{revertingHash=true;location.hash=committedHash}
   return
  }
  committedHash=location.hash
  route()
 }
 const online=()=>toast(t(navigator.onLine?'已连接|Online|オンライン':'网络已断开|Offline|オフライン'))
 const onReauth=()=>{void lazyChunk(()=>import('./personal')).then(m=>m.reauth()).catch(fail)}
 const onPageHide=()=>{abortPendingLangPref()}
 const onPageShow=(ev:PageTransitionEvent)=>{if(ev.persisted){syncTheme();syncUnsavedBeforeUnload()}}
 window.addEventListener('hashchange',onHashChange)
 window.addEventListener('expired',expired)
 window.addEventListener('online',online);window.addEventListener('offline',online)
 window.addEventListener('reauth',onReauth)
 window.addEventListener('pagehide',onPageHide)
 window.addEventListener('pageshow',onPageShow)
 route()
 return ()=>{notifSync.stop();window.removeEventListener('themechange',colors);ctrl.abort();abortPendingLangPref();window.removeEventListener('hashchange',onHashChange);window.removeEventListener('expired',expired);window.removeEventListener('reauth',onReauth);window.removeEventListener('online',online);window.removeEventListener('offline',online);window.removeEventListener('pagehide',onPageHide);window.removeEventListener('pageshow',onPageShow)}
}
