// SPDX-License-Identifier: AGPL-3.0-only
import {canResume, isCancelPending, cancelUploadSession, reconcileUploadsWithServer, verifyUploadRecord, getActiveUploadTaskState, focusActiveUploadTask, resumeTransfer, type TaskRowState} from './upload'
import {attachImageCropPicker, formatTermsConsent, normalizeLangCode, remoteStorageDisclosure, type CropVerifyResult} from './pages'
import {api, post, patch, del, list, response, id, query, base, ApiError, type Data, type User} from './api'
import {
  h, div, row, card, btn, link, go, topErrorForm, input, field, itemField,
  title, hint, t, lang, state, toast, fail, message, load, modal, ask, confirmAssetAction, copyStrict, facts,
  size, date, appearance, customSchemeFallbackNotice, userAvatar, safeAssetURL, labels, save, retry, empty, back, refresh,
  views, sections, saveVerifyReturn, readVerifyReturn, clearVerifyReturn, savePostLogin, consumePostLogin, writeFocusIntent,
  notifyUnreadChanged, notifSync, validateDisplayNameInput, lazyChunk, lazyMount, stopMiniPlayers, registerUnsavedGuard, syncUnsavedBeforeUnload,
  nextSpaceSyncSeq, canApplySpaceSync, markSpaceSyncApplied,
  nextNotifSyncSeq, canApplyNotifSync, markNotifSyncApplied, type NotifSyncMode, type Child
} from './ui'

import {password, attachPasswordMeter, oauth, providerName, resolveVisibleProviderLabels, verified} from './auth'
export {sections, saveVerifyReturn, readVerifyReturn, clearVerifyReturn, savePostLogin, consumePostLogin, notifSync, type NotifSyncMode}
const session='登录设备|Sessions|セッション',security='二次验证|Two-step verification|二段階認証',reauthLabel='重新验证|Verify identity|再認証'
let activeReauth:HTMLDialogElement|null=null
let pendingSettingsFocus:string|null=null
function restoreDialogOpener(opener?:HTMLElement|null){
 if(opener?.isConnected&&!(opener as HTMLButtonElement).disabled&&!document.querySelector('dialog[open]')){
  opener.focus({preventScroll:true})
 }
}
export function reauth(opener?:HTMLElement|null,signal?:AbortSignal){
 if(signal?.aborted||activeReauth?.open)return
 const noPwd=state.user?.hasPassword===false
 if(noPwd&&!state.user?.totp){
  const d=modal(reauthLabel,
   h('p','envNotice wrap',t('当前账号尚未设置本地密码或二次验证。如需刷新 10 分钟近期身份验证窗口，请重新使用第三方账号登录；若需要设置本地密码，请先确认账号已添加邮箱后再操作。|This account does not have a local password or two-step verification yet. Sign in again with your linked third-party account to refresh the 10-minute verification window.|このアカウントにはローカルパスワードも二段階認証も未設定です。10分間の本人確認を更新するには、連携済みの外部アカウントで再ログインしてください。'))
  )
  activeReauth=d
  if(opener)d.dataset.customFocus='1'
  d.addEventListener('close',()=>{if(activeReauth===d)activeReauth=null;if(opener)restoreDialogOpener(opener)},{once:true})
  return
 }
 let closed=false,confirmed=false
 const actor=state.user,uid=actor?.id||''
 const d=modal(reauthLabel,topErrorForm(reauthLabel,async v=>{
  await post('/reauth',v)
  if(signal&&(!d.open||signal.aborted||state.user!==actor)){d.close();return}
  if(state.user&&state.user.id===uid){
   try{
    const fresh=await api<User>('/me')
    if(signal&&(signal.aborted||!d.open||state.user!==actor||fresh.id!==uid||fresh.role!==actor?.role)){d.close();return}
    if(state.user&&fresh.id===uid){
     Object.assign(state.user,fresh)
     if(typeof fresh.unreadNotifications==='number')notifyUnreadChanged(uid,fresh.unreadNotifications)
    }
   }catch(e){
    if(signal)throw e
    if(state.user&&state.user.id===uid)state.user.recentAuth=true
   }
  }
  if(closed||!d.open||signal?.aborted||!state.user||state.user.id!==uid)return
  confirmed=true
  d.close()
  window.dispatchEvent(new CustomEvent('reauthdone'))
  toast(t('身份验证已通过（10 分钟内有效），可继续当前操作。|Identity verified (valid for 10 minutes). You can continue your action.|本人確認が完了しました（10分間有効）。操作を続行してください。'))
 },!noPwd&&password(),(noPwd||state.user?.totp)&&field('验证器 6 位码或恢复码|6-digit authenticator or recovery code|認証アプリの6桁コードまたは復旧コード',input('code'),true)))
 activeReauth=d
 if(opener)d.dataset.customFocus='1'
 d.addEventListener('close',()=>{closed=true;if(activeReauth===d)activeReauth=null;if(opener)restoreDialogOpener(opener)},{once:true})
 if(!signal)return
 // Only the dialog opened by this caller can complete its pending action.
 return new Promise<boolean>(resolve=>{
  const cancel=()=>d.close()
  signal.addEventListener('abort',cancel,{once:true})
  d.addEventListener('close',()=>{
   signal.removeEventListener('abort',cancel)
   resolve(confirmed&&!signal.aborted)
  },{once:true})
 })
}
function showRecoveryCodesModal(codes:string[],mode:'enable'|'regenerate',onDone:()=>void){
 const modalCtrl=new AbortController()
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
  toast(t('已开始下载恢复码文件，请妥善离线保管。|Recovery codes download started. Store the file safely offline.|復旧コードのダウンロードを開始しました。安全なオフライン環境に保管してください。'))
 }
 let m:HTMLDialogElement
 const copyCodesBtn:HTMLButtonElement=btn('复制全部恢复码|Copy all codes|すべてコピー',()=>copyStrict(
  plainText,
  '已复制恢复码|Recovery codes copied|復旧コードをコピーしました',
  false,
  ()=>{if(m.open&&copyCodesBtn.isConnected&&!copyCodesBtn.disabled)copyCodesBtn.focus({preventScroll:true})},
  {signal:modalCtrl.signal,isActive:()=>m.open&&copyCodesBtn.isConnected}
 ),'outline')
 const actions=row(
  copyCodesBtn,
  btn('下载 .txt|Download .txt|テキスト保存',saveTxt,'outline'),
  btn('我已妥善保存，关闭|I have saved them, close|保存しました（閉じる）',()=>m.close(),'primary')
 )
 actions.classList.add('totpActions')
 m=modal(mode==='regenerate'?'新的一次性恢复码|New recovery codes|新しい復旧コード':'请保存一次性恢复码|Save recovery codes|復旧コードを保存',notice,listEl,actions)
 m.dataset.customFocus='1'
 m.addEventListener('close',()=>{
  modalCtrl.abort()
  for(const u of blobURLs)URL.revokeObjectURL(u)
  blobURLs.length=0
  plainText=''
  listEl.replaceChildren()
  onDone()
 },{once:true})
}
function presentRecoveryCodesWhenClear(uid:string,codes:string[],mode:'enable'|'regenerate',onDone:()=>void){
 if(state.user?.id!==uid){codes.length=0;return}
 const openDlg=document.querySelector<HTMLDialogElement>('dialog[open]')
 if(openDlg){
  openDlg.addEventListener('close',()=>{queueMicrotask(()=>presentRecoveryCodesWhenClear(uid,codes,mode,onDone))},{once:true})
  return
 }
 showRecoveryCodesModal(codes,mode,onDone)
}
export async function enroll(signal?:AbortSignal,onCompleted?:()=>void,opener?:HTMLElement|null){
 const uid=state.user?.id||''
 let data:Data
 try{
  data=await post('/totp/start')
 }catch(e){
  if(e instanceof ApiError&&e.code==='reauth'){
   if(state.user)state.user.recentAuth=false
   toast(t('请先完成近期身份验证，通过后再次点击「开启验证 / 立即设置二次验证」。|Verify your identity first, then click Enable / Set up two-step verification again.|先に本人確認を完了してから、もう一度「有効化 / 二段階認証を設定する」を押してください。'))
   return
  }
  throw e
 }
 if(signal?.aborted||state.user?.id!==uid||document.querySelector('dialog[open]'))return
 let secret=String(data.secret||'')
 let uri=String(data.uri||'')
 if(!secret||!uri)throw Error(t('无法获取验证器绑定信息，请重试。|Unable to start authenticator enrollment. Please retry.|認証アプリの登録情報を取得できません。再試行してください。'))
 const {renderQR}=await lazyChunk(()=>import('./qr'))
 if(signal?.aborted||state.user?.id!==uid||document.querySelector('dialog[open]'))return
 const dlgCtrl=new AbortController()
 const qrSlot=h('div','qrBox')
 const secretEl=h('code','wrap secretCode',secret)
 const renderEnrollmentKey=(nextSecret:string,nextUri:string)=>{
  secret=nextSecret
  uri=nextUri
  secretEl.textContent=nextSecret
  qrSlot.replaceChildren()
  const svg=renderQR(nextUri,t('二次验证绑定二维码|Two-step verification setup QR code|二段階認証セットアップ用QRコード'))
  if(svg){
   qrSlot.append(svg)
  }else{
   qrSlot.append(h('p','muted wrap',t('无法生成二维码，请使用下方 Base32 密钥手动添加到验证器。|Unable to generate QR code. Add the Base32 key below manually in your authenticator app.|QRコードを生成できませんでした。下のBase32キーを認証アプリに手動入力してください。')))
  }
 }
 renderEnrollmentKey(secret,uri)
 let d:HTMLDialogElement
 const copyKeyBtn:HTMLButtonElement=btn('复制密钥|Copy key|キーをコピー',()=>copyStrict(
  secret,
  '已复制密钥|Setup key copied|キーをコピーしました',
  false,
  ()=>{if(d.open&&copyKeyBtn.isConnected&&!copyKeyBtn.disabled)copyKeyBtn.focus({preventScroll:true})},
  {signal:dlgCtrl.signal,isActive:()=>d.open&&copyKeyBtn.isConnected}
 ),'outline')
 const manualBox=h('div','stack manualKeyBox',
  h('strong','',t('手动添加备用方式（Base32 密钥）|Manual backup (Base32 key)|手動入力用バックアップ（Base32キー）')),
  secretEl,
  row(copyKeyBtn),
  hint('参数：TOTP (SHA-1) · 6 位数字 · 30 秒步长|Settings: TOTP (SHA-1) · 6 digits · 30-second step|設定：TOTP (SHA-1)・6桁・30秒間隔')
 )
 const codeEl=input('code','text','')
 codeEl.inputMode='numeric'
 codeEl.autocomplete='one-time-code'
 codeEl.maxLength=6
 codeEl.pattern='[0-9]{6}'
 codeEl.placeholder='000000'
 let completed=false
 const confirmForm=topErrorForm('确认并开启二次验证|Verify & enable|確認して有効化',async v=>{
  const code=String(v.code||'').trim()
  let r:Data
  try{
   r=await post('/totp/confirm',{code})
  }catch(e){
   if(signal?.aborted||!d.open||state.user?.id!==uid)return
   if(e instanceof ApiError&&e.code==='totp_secret_regenerated'&&typeof e.data?.secret==='string'&&typeof e.data?.uri==='string'){
    renderEnrollmentKey(e.data.secret,e.data.uri)
    codeEl.value=''
    codeEl.focus()
   }
   throw e
  }
  completed=true
  if(state.user?.id!==uid){if(d.open)d.close();return}
  const codes=Array.isArray(r.recoveryCodes)?r.recoveryCodes.map(String):[]
  if(state.user){
   state.user.totp=true
   state.user.totpSetupRequired=false
   state.user.recoveryCodesRemaining=typeof r.remaining==='number'?r.remaining:codes.length
  }
  dlgCtrl.abort()
  if(d.open)d.close()
  queueMicrotask(()=>{
   presentRecoveryCodesWhenClear(uid,codes,'enable',()=>{
    if(state.user?.id!==uid)return
    if(onCompleted){if(!signal?.aborted)onCompleted();return}
    if(signal?.aborted)return
    pendingSettingsFocus='totp-rotate'
    state.refresh()
    queueMicrotask(()=>toast(t('二次验证已开启，其他设备已下线。|Two-step verification enabled; other devices were signed out.|二段階認証を有効にしました。他の端末はログアウトされました。')))
   })
  })
 },field('第 2 步：输入验证器显示的 6 位验证码|Step 2: Enter the 6-digit code from your authenticator|ステップ2：認証アプリに表示された6桁コードを入力',codeEl,true))
 const cancelRow=h('div','row totpActions',btn('取消|Cancel|キャンセル',()=>d.close(),'outline'))
 d=modal(security,
  hint('第 1 步：使用验证器应用扫描下方二维码，或手动输入 Base32 密钥（二维码在本地生成，不外送或缓存）。|Step 1: Scan the QR code below with your authenticator app, or enter the Base32 key manually (generated locally; never sent externally or cached).|ステップ1：認証アプリで下のQRコードをスキャンするか、Base32キーを手動入力してください（端末内でローカル生成され、外部送信・保存されません）。'),
  qrSlot,
  manualBox,
  confirmForm,
  cancelRow
 )
 if(opener)d.dataset.customFocus='1'
 const cleanup=()=>{
  qrSlot.replaceChildren()
  secretEl.textContent=''
  codeEl.value=''
  secret=''
  uri=''
 }
 const onAbort=()=>{dlgCtrl.abort();if(d.open)d.close();else cleanup()}
 signal?.addEventListener('abort',onAbort,{once:true})
 d.addEventListener('close',()=>{
  signal?.removeEventListener('abort',onAbort)
  dlgCtrl.abort()
  cleanup()
  if(!completed&&opener)restoreDialogOpener(opener)
 },{once:true})
}
async function rotateAuthenticator(user:User,signal?:AbortSignal,opener?:HTMLElement|null){
 if(user.recentAuth===false){
  reauth(opener)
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
 if(signal?.aborted||state.user?.id!==user.id||document.querySelector('dialog[open]')){
  if(state.user?.id===user.id)void del('/totp/rotate').catch(()=>{})
  return
 }
 let secret=String(data.secret||'')
 let uri=String(data.uri||'')
 if(!secret||!uri){
  if(state.user?.id===user.id)void del('/totp/rotate').catch(()=>{})
  throw Error(t('无法获取新验证器绑定信息，原有验证器保持不变，请重试。|Unable to start authenticator switch. Your existing authenticator is unchanged; please retry.|新しい認証アプリの登録情報を取得できませんでした。現在の認証アプリは維持されています。再試行してください。'))
 }
 let confirmed=false
 const {renderQR}=await lazyChunk(()=>import('./qr'))
 if(signal?.aborted||state.user?.id!==user.id||document.querySelector('dialog[open]')){
  if(state.user?.id===user.id)void del('/totp/rotate').catch(()=>{})
  return
 }
 const dlgCtrl=new AbortController()
 const qrSlot=h('div','qrBox')
 const svg=renderQR(uri,t('新验证器绑定二维码|New authenticator setup QR code|新しい認証アプリ設定用QRコード'))
 if(svg){
  qrSlot.append(svg)
 }else{
  qrSlot.append(h('p','muted wrap',t('无法生成二维码，请使用下方 Base32 密钥手动添加到新验证器。|Unable to generate QR code. Add the Base32 key below manually in your new authenticator app.|QRコードを生成できませんでした。下のBase32キーを新しい認証アプリに手動入力してください。')))
 }
 const secretEl=h('code','wrap secretCode',secret)
 let d:HTMLDialogElement
 const copyKeyBtn:HTMLButtonElement=btn('复制密钥|Copy key|キーをコピー',()=>copyStrict(
  secret,
  '已复制密钥|Setup key copied|キーをコピーしました',
  false,
  ()=>{if(d.open&&copyKeyBtn.isConnected&&!copyKeyBtn.disabled)copyKeyBtn.focus({preventScroll:true})},
  {signal:dlgCtrl.signal,isActive:()=>d.open&&copyKeyBtn.isConnected}
 ),'outline')
 const manualBox=h('div','stack manualKeyBox',
  h('strong','',t('手动添加备用方式（Base32 密钥）|Manual backup (Base32 key)|手動入力用バックアップ（Base32キー）')),
  secretEl,
  row(copyKeyBtn),
  hint('参数：TOTP (SHA-1) · 6 位数字 · 30 秒步长|Settings: TOTP (SHA-1) · 6 digits · 30-second step|設定：TOTP (SHA-1)・6桁・30秒間隔')
 )
 const codeEl=input('code','text','')
 codeEl.inputMode='numeric'
 codeEl.autocomplete='one-time-code'
 codeEl.maxLength=6
 codeEl.pattern='[0-9]{6}'
 codeEl.placeholder='000000'
 const confirmForm=topErrorForm('确认并更换验证器|Verify & switch authenticator|確認して変更する',async v=>{
  const code=String(v.code||'').trim()
  try{
   const r=await post('/totp/rotate/confirm',{code})
   confirmed=true
   if(state.user?.id!==user.id){if(d.open)d.close();return}
   user.totp=true
   if(typeof r.recoveryCodesRemaining==='number')user.recoveryCodesRemaining=r.recoveryCodesRemaining
   try{
    const fresh=await api<User>('/me')
    if(state.user&&fresh.id===user.id){
     Object.assign(state.user,fresh)
     if(typeof fresh.unreadNotifications==='number')notifyUnreadChanged(user.id,fresh.unreadNotifications)
    }
   }catch{}
   if(signal?.aborted||state.user?.id!==user.id){if(d.open)d.close();return}
   pendingSettingsFocus='totp-rotate'
   if(d.open)d.close()
   state.refresh()
   queueMicrotask(()=>toast(t('已更换二次验证器，原有验证器已失效，当前剩余恢复码保持不变。|Authenticator switched. Your previous authenticator is now invalid and remaining recovery codes are preserved.|認証アプリを変更しました。旧認証アプリは無効になり、残りの復旧コードは保持されています。')))
  }catch(e){
   if(signal?.aborted||!d.open||state.user?.id!==user.id)return
   if(e instanceof ApiError&&e.code==='reauth')user.recentAuth=false
   throw e
  }
 },field('第 2 步：输入新验证器显示的 6 位验证码|Step 2: Enter the 6-digit code from your new authenticator|ステップ2：新しい認証アプリに表示された6桁コードを入力',codeEl,true))
 const cancelRow=h('div','row totpActions',btn('取消（保留原验证器）|Cancel (keep current)|キャンセル（現在の設定を維持）',()=>d.close(),'outline'))
 d=modal('更换验证器|Switch authenticator|認証アプリを変更',
  h('p','envNotice wrap',t('无需先关闭当前二次验证。完成第 2 步确认前，原有验证器持续有效；取消、超时或失败都不会影响现有保护。更换成功后将保留当前剩余恢复码（如原设备可能泄露，请另行重新生成恢复码）。|No need to disable protection first. Your current authenticator stays valid until Step 2 succeeds; cancelling, timing out, or failing leaves existing settings untouched. Remaining recovery codes are preserved after switching (regenerate them separately if your old device may be compromised).|現在の二段階認証を先に無効化する必要はありません。ステップ2の確認が完了するまで旧認証アプリは有効で、キャンセルや失敗でも設定は維持されます。切り替え後も残りの復旧コードは保持されます（旧端末の紛失・漏洩が疑われる場合は別途再生成してください）。')),
  hint('第 1 步：用新验证器扫描下方二维码，或手动输入 Base32 密钥（二维码在本地生成，不外送或缓存）。|Step 1: Scan the QR code below with your new authenticator app, or enter the Base32 key manually (generated locally; never sent externally or cached).|ステップ1：新しい認証アプリで下のQRコードをスキャンするか、Base32キーを手動入力してください（端末内でローカル生成され、外部送信・保存されません）。'),
  qrSlot,
  manualBox,
  confirmForm,
  cancelRow
 )
 if(opener)d.dataset.customFocus='1'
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
 const onAbort=()=>{dlgCtrl.abort();if(d.open)d.close();else cleanup()}
 signal?.addEventListener('abort',onAbort,{once:true})
 d.addEventListener('close',()=>{
  signal?.removeEventListener('abort',onAbort)
  dlgCtrl.abort()
  cleanup()
  if(!confirmed&&opener)restoreDialogOpener(opener)
 },{once:true})
}
function confirmRegenerateRecoveryCodes(user:User,signal?:AbortSignal,opener?:HTMLElement|null){
 const titleText='重新生成恢复码|Regenerate recovery codes|復旧コードを再生成'
 let regenerated=false,closed=false
 const d=modal(titleText,
  h('p','wrap',t('重新生成将创建 10 个新的一次性恢复码并立即作废全部旧恢复码（需 10 分钟内近期身份验证）。新恢复码仅展示一次，不提供旧码明文查询。|Regenerating creates 10 new one-time recovery codes and immediately invalidates all previous codes (requires recent authentication within 10 minutes). New codes are shown only once; old codes cannot be retrieved.|再生成すると新しい復旧コード10件が作成され、以前のコードはすべて即時無効になります（10分以内の本人確認が必要）。新しいコードは一度だけ表示されます。')),
  h('div','row totpActions',
   btn('取消|Cancel|キャンセル',()=>d.close(),'outline'),
   btn('确认重新生成|Regenerate now|再生成する',async()=>{
    if(user.recentAuth===false){
     d.close()
     reauth(opener)
     toast(t('请先完成近期身份验证，通过后再次重新生成恢复码。|Verify your identity first, then regenerate recovery codes again.|先に本人確認を完了してから、再度復旧コードを再生成してください。'))
     return
    }
    try{
     const r=await post('/totp/recovery')
     regenerated=true
     if(state.user?.id!==user.id){if(d.open)d.close();return}
     const codes=Array.isArray(r.recoveryCodes)?r.recoveryCodes.map(String):[]
     user.recoveryCodesRemaining=typeof r.remaining==='number'?r.remaining:codes.length
     if(d.open)d.close()
     queueMicrotask(()=>{
      presentRecoveryCodesWhenClear(user.id,codes,'regenerate',()=>{
       if(signal?.aborted||state.user?.id!==user.id)return
       pendingSettingsFocus='totp-recovery'
       state.refresh()
       queueMicrotask(()=>toast(t('已更新 10 个一次性恢复码，旧恢复码已全部失效。|10 new one-time recovery codes are active; all previous codes are now invalid.|新しい使い捨て復旧コード10件を有効にしました。以前のコードはすべて無効です。')))
      })
     })
    }catch(e){
     if(closed||signal?.aborted||state.user?.id!==user.id)return
     if(e instanceof ApiError&&e.code==='reauth'){
      user.recentAuth=false
      if(d.open)d.close()
      activeReauth?.querySelector<HTMLElement>('input,button')?.focus()
      toast(t('请先完成近期身份验证，通过后再次重新生成恢复码。|Verify your identity first, then regenerate recovery codes again.|先に本人確認を完了してから、再度復旧コードを再生成してください。'))
      return
     }
     throw e
    }
   },'danger')
  )
 )
 if(opener)d.dataset.customFocus='1'
 const onAbort=()=>{if(d.open)d.close()}
 signal?.addEventListener('abort',onAbort,{once:true})
 d.addEventListener('close',()=>{
  closed=true
  signal?.removeEventListener('abort',onAbort)
  if(!regenerated&&!signal?.aborted&&opener)restoreDialogOpener(opener)
 },{once:true})
}
function confirmDisableTotp(user:User,signal?:AbortSignal,opener?:HTMLElement|null){
 let disabledOk=false,closed=false
 const d=modal(security,
  h('p','wrap',t('确定关闭账号二次验证？关闭后将清除所有剩余恢复码并注销其他设备（需 10 分钟内近期身份验证）。|Disable two-step verification? Remaining recovery codes will be cleared and other sessions signed out (requires recent authentication within 10 minutes).|二段階認証を無効化しますか？残りの復旧コードは削除され、他の端末からログアウトされます（10分以内の本人確認が必要）。')),
  h('div','row totpActions',
   btn('取消|Cancel|キャンセル',()=>d.close(),'outline'),
   btn('确认关闭|Disable|無効化',async()=>{
    if(user.recentAuth===false){
     d.close()
     reauth(opener)
     toast(t('请先完成近期身份验证，通过后再次关闭二次验证。|Verify your identity first, then disable two-step verification again.|先に本人確認を完了してから、再度二段階認証を無効化してください。'))
     return
    }
    try{
     await del('/totp')
     disabledOk=true
     if(state.user?.id!==user.id){if(d.open)d.close();return}
     user.totp=false
     user.recoveryCodesRemaining=0
     if(d.open)d.close()
     if(signal?.aborted)return
     pendingSettingsFocus='totp-enable'
     state.refresh()
     queueMicrotask(()=>toast(t('已关闭二次验证，所有剩余恢复码已清除，其他设备已下线。|Two-step verification disabled. Remaining recovery codes were cleared and other devices were signed out.|二段階認証を無効化しました。残りの復旧コードは削除され、他の端末はログアウトされました。')))
    }catch(e){
     if(closed||signal?.aborted||state.user?.id!==user.id)return
     if(e instanceof ApiError&&e.code==='reauth'){
      user.recentAuth=false
      if(d.open)d.close()
      activeReauth?.querySelector<HTMLElement>('input,button')?.focus()
      toast(t('请先完成近期身份验证，通过后再次关闭二次验证。|Verify your identity first, then disable two-step verification again.|先に本人確認を完了してから、再度二段階認証を無効化してください。'))
      return
     }
     if(e instanceof ApiError&&e.code==='totp_required'){
      user.totpRequired=true
      disabledOk=true
      pendingSettingsFocus='totp-rotate'
      if(d.open)d.close()
      toast(message(e),true)
      state.refresh()
      return
     }
     throw e
    }
   },'danger')
  )
 )
 if(opener)d.dataset.customFocus='1'
 const onAbort=()=>{if(d.open)d.close()}
 signal?.addEventListener('abort',onAbort,{once:true})
 d.addEventListener('close',()=>{
  closed=true
  signal?.removeEventListener('abort',onAbort)
  if(!disabledOk&&!signal?.aborted&&opener)restoreDialogOpener(opener)
 },{once:true})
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
 let emailTouched=false
 let meSeq=0
 let meCtrl:AbortController|null=null
 let renderedFormKey=''
 let justVerifiedEmail=''
 let reauthReturnTarget:'send'|'submit'|'email'|null=null
 let activeSendBtn:HTMLButtonElement|null=null
 let activeSubmitBtn:HTMLButtonElement|null=null
 const verifyLive=h('span','srOnly')
 verifyLive.setAttribute('aria-live','polite')
 const announceVerify=(msg:string)=>{verifyLive.textContent='';queueMicrotask(()=>{if(!signal?.aborted)verifyLive.textContent=msg})}
 const emailEl=input('email','email',user.email||'')
 emailEl.autocomplete='email'
 emailEl.placeholder='name@example.com'
 const codeEl=input('code','text','')
 codeEl.inputMode='numeric'
 codeEl.maxLength=6
 codeEl.autocomplete='one-time-code'
 codeEl.placeholder=t('6 位数字验证码|6-digit verification code|6桁の確認コード')
 const setVerifyInvalid=(which:'none'|'email'|'code'|'both')=>{
  if(which==='email'||which==='both')emailEl.setAttribute('aria-invalid','true')
  else emailEl.removeAttribute('aria-invalid')
  if(which==='code'||which==='both')codeEl.setAttribute('aria-invalid','true')
  else codeEl.removeAttribute('aria-invalid')
 }
 emailEl.addEventListener('input',()=>{emailTouched=true;if(emailEl.getAttribute('aria-invalid')==='true')emailEl.removeAttribute('aria-invalid')})
 codeEl.addEventListener('input',()=>{if(codeEl.getAttribute('aria-invalid')==='true')codeEl.removeAttribute('aria-invalid')})
 const statusMsg=h('div','verifyBanner')
 const errBox=h('div','error formErrorTop');errBox.role='alert'
 const infoBox=h('p','envNotice wrap');infoBox.hidden=true;infoBox.role='status';infoBox.setAttribute('aria-live','polite')
 const formHost=div()

 const renderBanner=()=>{
  const hadBannerFocus=statusMsg.contains(document.activeElement)
  const cur=state.user
  if(!cur||cur.id!==uid){
   const expAlert=h('p','error snapAlert wrap',t('登录状态已失效或账号已切换，请重新登录后再验证邮箱。|Your session expired or the account changed. Sign in again to verify your email.|ログイン状態が失効したかアカウントが切り替わりました。再ログインしてください。'))
   expAlert.setAttribute('role','alert')
   const reloginBtn=btn('重新登录|Sign in again|再ログイン',()=>{
    stopMiniPlayers()
    state.user=undefined
    savePostLogin('verify')
    go('login')
   },'primary')
   statusMsg.replaceChildren(
    expAlert,
    row(reloginBtn)
   )
   if(hadBannerFocus&&!signal?.aborted&&!document.querySelector('dialog[open]')&&reloginBtn.isConnected)reloginBtn.focus({preventScroll:true})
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
  let nextBannerReauthBtn:HTMLButtonElement|null=null
  if(cur.emailVerificationAvailable===false){
   const smtpAlert=h('p','error snapAlert wrap',t('站点当前未开启邮件服务，暂无法发送或完成邮箱验证码校验。请联系管理员开启邮件服务后重试。|Email service is currently disabled on this site. Verification codes cannot be sent or confirmed until an administrator enables SMTP.|このサイトでは現在メールサービスが無効のため、確認コードの送信・検証はできません。管理者に有効化を依頼してください。'))
   smtpAlert.setAttribute('role','alert')
   kids.push(smtpAlert)
  }else if(cur.recentAuth===false){
   const bannerReauthBtn:HTMLButtonElement=btn('先重新验证身份|Verify identity now|先に本人確認を行う',()=>{
    reauthReturnTarget=emailEl.value.trim()?'send':'email'
    reauth(bannerReauthBtn)
   },'primary')
   nextBannerReauthBtn=bannerReauthBtn
   kids.push(card(
    h('p','wrap',t('! 需要近期身份验证：发送验证码与确认邮箱均要求 10 分钟内重新验证密码（及二次验证）。完成验证后将留在当前页面，保留已填内容与返回位置。|! Recent authentication required: sending and confirming email codes requires verifying your password (and two-step code if enabled) within the last 10 minutes. You will stay on this page with your inputs and return location preserved.|! 直近の本人確認が必要です。コード送信と確認には10分以内のパスワード確認（設定済みの場合は二段階認証も）が必要です。入力内容と戻り先を保持したままこのページに留まります。')),
    row(bannerReauthBtn)
   ))
  }else if(cur.recentAuth===true){
   kids.push(hint('✓ 近期身份验证有效（10 分钟内有效），可直接发送并确认验证码。|✓ Recent authentication is active (10-minute window). You can send and confirm a verification code.|✓ 直近の本人確認は有効です（10分間）。そのまま確認コードを送信・検証できます。'))
  }
  statusMsg.replaceChildren(...kids.filter((x):x is Node=>x instanceof Node))
  if(hadBannerFocus&&!signal?.aborted&&!document.querySelector('dialog[open]')){
   const fallback=nextBannerReauthBtn||(activeSendBtn?.isConnected&&!activeSendBtn.disabled?activeSendBtn:null)||(emailEl.isConnected?emailEl:null)
   fallback?.focus({preventScroll:true})
  }
 }

 let verifyCooldownEnd=0,verifyCooldownTimer=0
 signal?.addEventListener('abort',()=>{meSeq++;meCtrl?.abort();meCtrl=null;if(verifyCooldownTimer){clearInterval(verifyCooldownTimer);verifyCooldownTimer=0}},{once:true})
 const renderForm=(force=false,focusAfter:'none'|'return'|'email'='none')=>{
  const cur=state.user
  const smtpOff=cur?.emailVerificationAvailable===false
  const key=!cur||cur.id!==uid?'unauth':(!showForm&&cur.verified&&cur.email?'verified':`form:${smtpOff}`)
  if(!force&&key===renderedFormKey)return
  renderedFormKey=key
  if(verifyCooldownTimer){clearInterval(verifyCooldownTimer);verifyCooldownTimer=0}
  activeSendBtn=null
  activeSubmitBtn=null
  if(!cur||cur.id!==uid){formHost.replaceChildren();return}
  if(!showForm&&cur.verified&&cur.email){
   const returnBtn=btn(returnRouteLabel(returnTo),goReturn,'primary')
   const changeBtn=btn('验证或更换其他邮箱|Verify or change email|別のメールを確認・変更',()=>{userOpenedForm=true;showForm=true;renderForm(false,'email')},'outline')
   formHost.replaceChildren(h('div','row verifyActions',returnBtn,changeBtn))
   if(focusAfter==='return'&&returnBtn.isConnected&&!document.querySelector('dialog[open]'))returnBtn.focus({preventScroll:true})
   return
  }
  const sendLabel='发送验证码|Send code|コード送信'
  const syncVerifyCooldown=()=>{
   if(!sendBtn.isConnected){if(verifyCooldownTimer){clearInterval(verifyCooldownTimer);verifyCooldownTimer=0};return}
   const rem=Math.ceil((verifyCooldownEnd-Date.now())/1000)
   if(rem>0){
    sendBtn.disabled=true
    sendBtn.textContent=lang()==='en'?`Resend (${rem}s)`:lang()==='ja'?`再送信 (${rem}秒)`:`重新发送 (${rem}s)`
   }else{
    if(verifyCooldownTimer){clearInterval(verifyCooldownTimer);verifyCooldownTimer=0}
    verifyCooldownEnd=0
    sendBtn.disabled=smtpOff
    sendBtn.textContent=t(sendLabel)
   }
  }
  const startVerifyCooldown=()=>{
   verifyCooldownEnd=Date.now()+60000
   if(verifyCooldownTimer)clearInterval(verifyCooldownTimer)
   verifyCooldownTimer=window.setInterval(syncVerifyCooldown,500)
   queueMicrotask(syncVerifyCooldown)
  }
  const sendBtn:HTMLButtonElement=btn(sendLabel,async()=>{
   if(Date.now()<verifyCooldownEnd)return
   errBox.textContent='';infoBox.hidden=true;setVerifyInvalid('none')
   const target=emailEl.value.trim()
   emailEl.value=target
   if(!target||!emailEl.reportValidity()){setVerifyInvalid('email');emailEl.focus();return}
   if(state.user?.recentAuth===false){
    errBox.textContent=t('请先完成近期身份验证后再发送验证码。|Complete recent identity verification before sending a code.|先に本人確認を完了してから確認コードを送信してください。')
    reauthReturnTarget='send'
    reauth(sendBtn)
    return
   }
   try{
    await verified('email','/email/send',{email:target,purpose:'verify',lang:lang()})
    if(signal?.aborted||state.user?.id!==uid)return
    startVerifyCooldown()
    infoBox.hidden=false
    infoBox.textContent=t('验证码已发送（10 分钟内有效），请查收邮件并在下方输入 6 位验证码后手动提交确认。|Verification code sent (valid for 10 minutes). Check your inbox and submit the 6-digit code below.|確認コードを送信しました（10分間有効）。メールを確認し、下の入力欄に6桁コードを入力して確定してください。')
    toast(t('验证码已发送|Code sent|送信しました'))
    if(!document.querySelector('dialog[open]')&&codeEl.isConnected)codeEl.focus({preventScroll:true})
   }catch(e){
    if(signal?.aborted)return
    if(e instanceof ApiError&&e.status===401){
     stopMiniPlayers()
     state.user=undefined
     renderBanner();renderForm()
     return
    }
    if(e instanceof ApiError&&e.code==='reauth'){
     if(state.user&&state.user.id===uid)state.user.recentAuth=false
     reauthReturnTarget='send'
     renderBanner()
     errBox.textContent=t('需要重新验证身份（10 分钟内有效），请在弹出的窗口验证后重试发送。|Recent authentication is required (10-minute window). Complete verification in the dialog and retry.|本人確認が必要です（10分間有効）。表示された画面で確認後に再送信してください。')
     return
    }
    if(e instanceof ApiError&&e.code==='smtp'){
     if(state.user&&state.user.id===uid)state.user.emailVerificationAvailable=false
     renderBanner();renderForm()
     return
    }
    if(e instanceof ApiError&&(e.code==='conflict'||e.code==='email_in_use'||e.code==='invalid')){
     setVerifyInvalid('email')
     if(!document.querySelector('dialog[open]')&&emailEl.isConnected)emailEl.focus({preventScroll:true})
    }
    errBox.textContent=message(e)
   }
  },'outline')
  activeSendBtn=sendBtn
  if(smtpOff)sendBtn.disabled=true
  else if(verifyCooldownEnd>Date.now()){
   verifyCooldownTimer=window.setInterval(syncVerifyCooldown,500)
   syncVerifyCooldown()
  }

  const submitBtn=h('button','primary',t('确认验证邮箱|Confirm email|メールアドレスを確認'))
  submitBtn.type='submit'
  if(smtpOff)submitBtn.disabled=true
  activeSubmitBtn=submitBtn
  const f=h('form','stack',
   errBox,
   infoBox,
   field(labels.email,emailEl,true),
   h('div','row verifyCodeRow',field(labels.code,codeEl,true),sendBtn),
   hint('请手动点击「确认验证邮箱」提交，不会在输入满 6 位时自动提交。|Submit manually with Confirm email; entering 6 digits does not auto-submit.|6桁入力しても自動送信されません。「メールアドレスを確認」を押して確定してください。'),
   h('div','row verifyActions',submitBtn,btn(returnRouteLabel(returnTo),goReturn,'outline'))
  )
  f.onsubmit=async ev=>{
   ev.preventDefault()
   if(submitBtn.disabled)return
   errBox.textContent='';infoBox.hidden=true;setVerifyInvalid('none')
   const target=emailEl.value.trim(),codeVal=codeEl.value.trim()
   emailEl.value=target;codeEl.value=codeVal
   if(!target||!emailEl.reportValidity()){setVerifyInvalid('email');emailEl.focus();return}
   if(!codeVal){
    setVerifyInvalid('code')
    errBox.textContent=t('请输入 6 位邮箱验证码。|Enter the 6-digit email verification code.|6桁の確認コードを入力してください。')
    codeEl.focus()
    return
   }
   if(state.user?.recentAuth===false){
    errBox.textContent=t('请先完成近期身份验证后再提交确认。|Complete recent identity verification before confirming.|先に本人確認を完了してから確定してください。')
    reauthReturnTarget='submit'
    reauth(submitBtn)
    return
   }
   submitBtn.disabled=true
   try{
    await post('/email/verify',{email:target,code:codeVal})
    if(signal?.aborted)return
    meSeq++
    meCtrl?.abort()
    meCtrl=null
    const fresh=await api<User>('/me','GET',undefined,signal)
    if(signal?.aborted||state.user?.id!==uid)return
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
     renderForm(false,'return')
    }else{
     errBox.textContent=t('服务端尚未返回已验证状态，请刷新后重试。|The server has not confirmed verified status yet. Refresh and retry.|サーバーで確認済み状態が反映されませんでした。更新して再試行してください。')
    }
   }catch(e){
    if(signal?.aborted)return
    if(e instanceof ApiError&&e.status===401){
     stopMiniPlayers()
     state.user=undefined
     renderBanner();renderForm()
     return
    }
    if(e instanceof ApiError&&e.code==='reauth'){
     if(state.user&&state.user.id===uid)state.user.recentAuth=false
     reauthReturnTarget='submit'
     renderBanner()
     errBox.textContent=t('近期身份验证已过期，请先完成弹出窗口中的身份验证，再点击确认（输入内容已保留）。|Recent authentication expired. Verify your identity in the dialog, then confirm again (your inputs are kept).|本人確認の有効期限が切れました。表示された画面で確認後に再度確定してください（入力は保持されています）。')
     return
    }
    if(e instanceof ApiError&&e.code==='forbidden'){
     setVerifyInvalid('code')
     errBox.textContent=t('验证码错误、已过期或与所填邮箱不匹配，请核对后重试或重新发送。|Verification code is invalid, expired, or does not match this email. Check and retry or send a new code.|確認コードが誤っているか期限切れ、またはメールアドレスと一致しません。確認するか再送信してください。')
     if(!document.querySelector('dialog[open]')&&codeEl.isConnected)codeEl.focus({preventScroll:true})
     return
    }
    if(e instanceof ApiError&&(e.code==='conflict'||e.code==='email_in_use')){
     setVerifyInvalid('email')
     errBox.textContent=t('该邮箱不可用，请更换其他邮箱。|This email address is unavailable. Please use a different email.|このメールアドレスは使用できません。別のアドレスを指定してください。')
     if(!document.querySelector('dialog[open]')&&emailEl.isConnected)emailEl.focus({preventScroll:true})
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
  if(focusAfter==='email'&&emailEl.isConnected)emailEl.focus({preventScroll:true})
 }

 window.addEventListener('reauthdone',()=>{
  if(signal?.aborted||state.user?.id!==uid)return
  errBox.textContent=''
  setVerifyInvalid('none')
  renderBanner()
  const want=reauthReturnTarget
  reauthReturnTarget=null
  queueMicrotask(()=>{
   if(signal?.aborted||document.querySelector('dialog[open]'))return
   const active=document.activeElement
   if(active instanceof HTMLElement&&box.contains(active)&&(active.tagName==='INPUT'||active.tagName==='TEXTAREA'||active.tagName==='SELECT'))return
   if(want==='submit'&&codeEl.value.trim()&&activeSubmitBtn?.isConnected&&!activeSubmitBtn.disabled){
    activeSubmitBtn.focus({preventScroll:true});return
   }
   if(want==='send'&&activeSendBtn?.isConnected&&!activeSendBtn.disabled){
    activeSendBtn.focus({preventScroll:true});return
   }
   if(emailEl.isConnected&&!emailEl.value.trim()){emailEl.focus({preventScroll:true});return}
   if(activeSendBtn?.isConnected&&!activeSendBtn.disabled){activeSendBtn.focus({preventScroll:true});return}
   if(codeEl.isConnected)codeEl.focus({preventScroll:true})
  })
 },{signal})

 const refreshStatusBtn:HTMLButtonElement=btn('刷新状态|Refresh status|状態を更新',async()=>{
  const seq=++meSeq
  meCtrl?.abort()
  const ctrl=new AbortController()
  meCtrl=ctrl
  try{
   const fresh=await api<User>('/me','GET',undefined,ctrl.signal)
   if(signal?.aborted||ctrl.signal.aborted||seq!==meSeq||state.user?.id!==uid||fresh.id!==uid)return
   Object.assign(state.user,fresh)
   if(typeof fresh.unreadNotifications==='number')notifyUnreadChanged(uid,fresh.unreadNotifications)
   if(!emailTouched&&!emailEl.value&&fresh.email)emailEl.value=fresh.email
   renderBanner();renderForm()
   const msg=t('邮箱验证状态已更新|Email verification status refreshed|メール確認状態を更新しました')
   announceVerify(msg)
   toast(msg)
   const act=document.activeElement
   if(!document.querySelector('dialog[open]')&&refreshStatusBtn.isConnected&&(!act||act===document.body||!act.isConnected||act===refreshStatusBtn)){
    refreshStatusBtn.focus({preventScroll:true})
   }
  }catch(e){
   if(signal?.aborted||ctrl.signal.aborted||seq!==meSeq)return
   if(e instanceof ApiError&&e.status===401){stopMiniPlayers();state.user=undefined;renderBanner();renderForm();return}
   fail(e)
  }finally{
   if(meCtrl===ctrl)meCtrl=null
  }
 },'outline')
 const topRow=row(
  btn('← '+returnRouteLabel(returnTo),goReturn,'outline'),
  refreshStatusBtn
 )
 box.append(verifyLive,card(topRow,statusMsg,formHost))
 renderBanner()
 renderForm()
 // Refresh live /me state on entry so recentAuth & emailVerificationAvailable reflect current server state.
 const initSeq=++meSeq
 const initCtrl=new AbortController()
 meCtrl=initCtrl
 void api<User>('/me','GET',undefined,initCtrl.signal).then(fresh=>{
  if(signal?.aborted||initCtrl.signal.aborted||initSeq!==meSeq||state.user?.id!==uid||fresh.id!==uid)return
  Object.assign(state.user,fresh)
  if(typeof fresh.unreadNotifications==='number')notifyUnreadChanged(uid,fresh.unreadNotifications)
  if(!emailTouched&&!emailEl.value&&fresh.email)emailEl.value=fresh.email
  if(fresh.verified&&fresh.email&&!justVerifiedEmail&&showForm&&!userOpenedForm&&!codeEl.value)showForm=false
  renderBanner();renderForm()
 }).catch(e=>{
  if(signal?.aborted||initCtrl.signal.aborted||initSeq!==meSeq)return
  if(e instanceof ApiError&&e.status===401){stopMiniPlayers();state.user=undefined;renderBanner();renderForm()}
 }).finally(()=>{
  if(meCtrl===initCtrl)meCtrl=null
 })
 return box
}
const pendingReads=new Map<string,{actor:User;session:AbortSignal;task:Promise<void>}>()
// A background PATCH must not dispatch navigation or login prompts into a later page.
async function sendNotificationRead(itemId:string,session:AbortSignal){
 const ctrl=new AbortController()
 const send=async()=>{
  const res=await fetch(base+'/notifications/'+id(itemId),{
   method:'PATCH',credentials:'same-origin',cache:'no-store',signal:ctrl.signal,
   headers:{'Content-Type':'application/json'},body:JSON.stringify({read:true})
  })
  if(!res.ok){
   const data=await res.json().catch(()=>null)
   throw new ApiError(res.status,data||{},res.headers.get('Retry-After'))
  }
  const data=await res.json().catch(e=>{if(e instanceof SyntaxError)return null;throw e})
  const unread:unknown=data?.unread
  if(typeof unread!=='number'||!Number.isSafeInteger(unread)||unread<0)
   throw Error(t('无法确认已读状态，请刷新通知。|Read status could not be confirmed. Refresh notifications.|既読状態を確認できません。通知を更新してください。'))
  return unread
 }
 // Bound the entire attempt (including the body), even if the transport is slow to abort.
 const cancelled=new Promise<never>((_,reject)=>{
  ctrl.signal.addEventListener('abort',()=>reject(new TypeError()),{once:true})
 })
 const cancel=()=>ctrl.abort()
 session.addEventListener('abort',cancel,{once:true})
 const timer=window.setTimeout(cancel,10000)
 try{
  return await Promise.race([send(),cancelled])
 }finally{
  clearTimeout(timer)
  session.removeEventListener('abort',cancel)
 }
}
function notificationsView(user:User,signal?:AbortSignal){
 const uid=user.id
 const pageSize=20
 const box=div()
 let filter:'all'|'unread'='all'
 let items:Data[]=[]
 let unread=typeof user.unreadNotifications==='number'&&Number.isFinite(user.unreadNotifications)&&user.unreadNotifications>0?Math.floor(user.unreadNotifications):0
 let hasMore=false
 let nextBefore=''
 let reqGen=0
 let reqCtrl:AbortController|null=null
 let activeReads=0
 const viewHash=location.hash
 const here=()=>!signal?.aborted&&box.isConnected&&location.hash===viewHash
 let mutationGen=0
 let loadingFresh=false
 let hasRenderedList=false
 let pendingSilentRefresh=false
 let pendingRestoreFocus=false
 let lastLocalReadUnread:number|null=null
 let lastLocalReadAt=0
 let announceSeq=0
 const abortListReq=()=>{reqGen++;loadingFresh=false;if(reqCtrl){reqCtrl.abort();reqCtrl=null}}
 signal?.addEventListener('abort',()=>{announceSeq++;abortListReq()},{once:true})

 const summaryText=h('strong','')
 const notifLive=h('span','srOnly')
 notifLive.setAttribute('role','status')
 notifLive.setAttribute('aria-live','polite')
 notifLive.setAttribute('aria-atomic','true')
 const announceNotif=(msg:string)=>{
  if(!msg||signal?.aborted||!box.isConnected)return
  const s=++announceSeq
  notifLive.textContent=''
  window.setTimeout(()=>{if(!signal?.aborted&&s===announceSeq&&box.isConnected)notifLive.textContent=msg},50)
 }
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
 const flushDeferredRefresh=()=>{
  if(activeReads===0&&!loadingFresh&&pendingSilentRefresh&&!signal?.aborted&&state.user?.id===uid){
   const restore=pendingRestoreFocus
   pendingSilentRefresh=false
   pendingRestoreFocus=false
   void fetchPage(false,hasRenderedList,restore)
  }
 }
 const switchFilter=(next:'all'|'unread',restoreFocus=false)=>{
  if(filter===next)return
  filter=next
  items=[];hasMore=false;nextBefore=''
  pendingSilentRefresh=false
  pendingRestoreFocus=false
  updateControls()
  void fetchPage(false,false,restoreFocus)
 }
 const allBtn=btn('全部|All|すべて',()=>switchFilter('all',false),'outline')
 const unreadBtn=btn('仅未读|Unread only|未読のみ',()=>switchFilter('unread',false),'outline')
 const markAllBtn=btn('全部标为已读|Mark all read|すべて既読',async()=>{
  const startFilter=filter
  const nSeq=nextNotifSyncSeq()
  const targetIds=new Set(items.map(x=>String(x.id||'')).filter(Boolean))
  const wasLoadingFresh=loadingFresh
  if(wasLoadingFresh||activeReads>0)pendingSilentRefresh=true
  mutationGen++
  abortListReq()
  activeReads++
  try{
   const r:unknown=await patch('/notifications/all',{read:true})
   if(signal?.aborted||state.user?.id!==uid)return
   mutationGen++
   const rObj=r&&typeof r==='object'&&!Array.isArray(r)?r as Data:null
   const hasValidUnread=Boolean(rObj&&typeof rObj.unread==='number'&&Number.isSafeInteger(rObj.unread)&&rObj.unread>=0)
   const appliedSeq=canApplyNotifSync(uid,nSeq)
   const cleanUnread=hasValidUnread?rObj!.unread as number:null
   if(cleanUnread!==null&&appliedSeq){
    unread=cleanUnread
    lastLocalReadUnread=cleanUnread
    lastLocalReadAt=Date.now()
    notifyUnreadChanged(uid,cleanUnread,{type:'read_all',seq:nSeq,source:'local'})
    if(cleanUnread===0)notifSync.broadcastRead(uid,cleanUnread)
    if(cleanUnread>0)pendingSilentRefresh=true
   }else{
    pendingSilentRefresh=true
   }
   const doneMsg=t(cleanUnread!==null&&cleanUnread>0
    ?'已将此前未读通知标为已读，仍有新通知未读|Previous notifications marked read; newer unread notifications remain|これまでの未読通知を既読にしました（新しい未読通知があります）'
    :'已将全部通知标为已读|All notifications marked read|すべての通知を既読にしました')
   toast(doneMsg)
   announceNotif(doneMsg)
   if(wasLoadingFresh||loadingFresh||filter!==startFilter||!hasRenderedList){
    updateControls()
    pendingSilentRefresh=true
    return
   }
   if(filter==='unread'){
    items=items.filter(it=>{const k=String(it.id||'');return Boolean(k)&&!targetIds.has(k)})
    if(!items.length){hasMore=false;nextBefore=''}
   }else{
    items=items.map(it=>{const k=String(it.id||'');return !k||targetIds.has(k)?{...it,read:true}:it})
   }
   renderList({kind:'markAll'})
  }finally{
   activeReads--
   flushDeferredRefresh()
  }
 },'outline')
 const reloadBtn=btn('刷新|Refresh|更新',()=>fetchPage(false),'outline')
 const bar=h('div','row notifBar',row(summaryText,syncTag),h('div','row end',allBtn,unreadBtn,markAllBtn,reloadBtn))
 const listHost=div()
 box.append(notifLive,bar,listHost)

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

 type NotifFocusPlan={kind:'afterRemove';index:number}|{kind:'item';id:string}|{kind:'markAll'}|{kind:'firstNew';id:string}|{kind:'listStart'}
 const renderList=(focusPlan?:NotifFocusPlan)=>{
  if(signal?.aborted||!box.isConnected)return
  hasRenderedList=true
  const activeEl=document.activeElement instanceof HTMLElement?document.activeElement:null
  const hadFocusInList=Boolean(activeEl&&listHost.contains(activeEl))
  const hadFocusOnMarkAll=activeEl===markAllBtn
  const focusFree=!activeEl||activeEl===document.body||!activeEl.isConnected
  const canFocusHere=!signal?.aborted&&box.isConnected&&!document.querySelector('dialog[open]')&&(hadFocusInList||focusFree||(focusPlan?.kind==='markAll'&&hadFocusOnMarkAll))
  const prevCardEls=Array.from(listHost.querySelectorAll<HTMLElement>('.notifCard'))
  const activeCardId=hadFocusInList?(activeEl?.closest<HTMLElement>('.notifCard')?.dataset.notifId||''):''
  const activeRole=hadFocusInList?(activeEl?.dataset.notifRole||''):''
  const activeCardIdx=activeCardId?prevCardEls.findIndex(el=>el.dataset.notifId===activeCardId):-1
  const shouldRestoreFocus=canFocusHere&&Boolean(focusPlan||hadFocusInList)
  updateControls()
  if(!items.length){
   if(filter==='unread'&&unread>0){
    const loadRemBtn=btn('加载剩余未读|Load remaining unread|残りの未読を読み込む',()=>fetchPage(false,false,true),'primary')
    const viewAllBtn=btn('查看全部通知|View all notifications|すべての通知を表示',()=>switchFilter('all',true),'outline')
    listHost.replaceChildren(card(
     hint(`${t('当前页未读已处理完，仍有未读通知|This page is cleared; remaining unread notifications|このページの未読は処理済みです（残り未読）')}：${unread}`),
     row(loadRemBtn,viewAllBtn)
    ))
    if(shouldRestoreFocus)loadRemBtn.focus({preventScroll:true})
    return
   }
   const viewAllBtn=filter==='unread'?btn('查看全部通知|View all notifications|すべての通知を表示',()=>switchFilter('all',true),'outline'):null
   listHost.replaceChildren(card(
    hint(filter==='unread'
     ?'当前没有未读通知。|You have no unread notifications.|未読の通知はありません。'
     :'暂无站内通知。站内共享、分享提醒、账号安全或管理事件发生后会显示在这里（网站公告显示在页面顶部，不进入通知中心）。|No notifications yet. In-site sharing, link alerts, account security, and admin events will appear here (site announcements appear in the top banner, not here).|通知はまだありません。共有・リンク通知・セキュリティ・管理イベントがここに表示されます（サイトお知らせは上部バナーに表示され、ここには入りません）。'),
    viewAllBtn?row(viewAllBtn):null
   ))
   if(shouldRestoreFocus)(viewAllBtn||allBtn||reloadBtn).focus({preventScroll:true})
   return
  }
  const classifyNotif=(msg:string):{icon:string;label:string;route?:string;action?:string}=>{
   const headLine=msg.split('\n')[0]||msg
   if(/退出共享/.test(headLine)){
    return {icon:'↩',label:'退出共享|Left share|共有から退出',route:'links',action:'查看共享管理|Manage shares|共有管理を開く'}
   }
   if(/共享了文件夹|共享文件夹/.test(headLine)){
    return {icon:'⇄',label:'站内共享|In-site share|サイト内共有',route:'shared',action:'前往与我共享|Open Shared|共有フォルダを開く'}
   }
   if(/密码连续输错|暂时锁定.*分钟/.test(headLine)){
    return {icon:'🔒',label:'分享锁定|Share locked|共有ロック',route:'links',action:'前往我的分享|Open My Links|共有リンクを開く'}
   }
   if(/我的分享|分享链接/.test(headLine)){
    return {icon:'🔗',label:'分享提醒|Share link|共有リンク',route:'links',action:'前往我的分享|Open My Links|共有リンクを開く'}
   }
   if(/等待审核|注册申请/.test(headLine)){
    const canReview=user.role==='admin'||user.role==='superadmin'
    return {icon:'👤',label:'注册审核|Registration|登録審査',...(canReview?{route:'admin/users',action:'前往用户审核|Review users|ユーザー審査へ'}:{})}
   }
   if(/存储与灾备|备份|灾备|快照|存储池|对账/.test(headLine)){
    return {icon:'⚠',label:'存储与灾备|Storage & recovery|ストレージと復旧',...(user.role==='superadmin'?{route:'admin/storage',action:'前往存储与灾备|Open storage & recovery|ストレージと復旧へ'}:{})}
   }
   if(/导入|迁移任务|复制任务/.test(headLine)){
    return {icon:'📦',label:'后台任务|Background job|バックグラウンドタスク',...(user.role==='superadmin'?{route:'admin/jobs',action:'前往后台任务|Open Jobs|タスクを開く'}:{})}
   }
   if(/默认正文|站点页面|服务条款|隐私政策/.test(headLine)){
    return {icon:'📄',label:'站点页面|Site pages|サイトページ',...(user.role==='superadmin'?{route:'admin/pages',action:'前往站点页面查看差异|Inspect in Site pages|サイトページで差分確認'}:{})}
   }
   if(/新设备登录|密码|二次验证|恢复码|邮箱|下线|授权已撤销|登录失败|删除计划|协议访问规则|快捷登录/.test(headLine)){
    return {icon:'🛡',label:'账号安全|Account security|セキュリティ',route:'settings',action:'前往个人设置|Open Settings|個人設定を開く'}
   }
   return {icon:'🔔',label:'系统通知|System notice|通知'}
  }
  const nodes:Child[]=items.map((r,idx)=>{
   const isRead=!!r.read
   const itemId=String(r.id||'')
   const msgText=String(r.message||'')
   const whenText=date(String(r.createdAt||''))
   const cls=classifyNotif(msgText)
   const iconEl=h('span','',cls.icon+' ')
   iconEl.setAttribute('aria-hidden','true')
   const typeTag=h('span','stateTag unknown notifTypeTag',iconEl,t(cls.label))
   const tag=h('span','stateTag'+(isRead?' unknown':''),t(isRead?'✓ 已读|✓ Read|✓ 既読':'● 未读|● Unread|● 未読'))
   const head=row(typeTag,tag,h('small','muted',whenText))
   const identityNotice=/^(已绑定|已解除|管理员已解除)快捷登录方式（([a-z0-9-]+)）$/.exec(msgText)
   const noticeText=identityNotice
    ?t(identityNotice[1]==='管理员已解除'
     ?'管理员已解除登录方式|An administrator unlinked your sign-in method|管理者がログイン方法の連携を解除しました'
     :identityNotice[1]==='已绑定'?'已绑定登录方式|Sign-in method linked|ログイン方法を連携しました':'已解除登录方式|Sign-in method unlinked|ログイン方法の連携を解除しました')+' · '+providerName(identityNotice[2])
    :msgText
   const body=h('p','wrap',noticeText)
   const markRead=async(actor:User,session:AbortSignal)=>{
    const sameLogin=()=>!session.aborted&&state.user===actor&&actor.id===uid
    const startFilter=filter
    const nSeq=nextNotifSyncSeq()
    const wasLoadingFresh=loadingFresh
    if(wasLoadingFresh||activeReads>0)pendingSilentRefresh=true
    mutationGen++
    abortListReq()
    activeReads++
    try{
     let cleanUnread:number
     try{cleanUnread=await sendNotificationRead(itemId,session)}catch(e){
      if(!sameLogin())return
      if(!(e instanceof TypeError||e instanceof ApiError&&!e.retryAfterMs&&(e.status===408||e.status>=500)))throw e
      cleanUnread=await sendNotificationRead(itemId,session)
     }
     if(!sameLogin())return
     const local=here()
     if(canApplyNotifSync(uid,nSeq)){
      notifyUnreadChanged(uid,cleanUnread,{type:'read',itemId,seq:nSeq,source:local?'local':undefined})
      notifSync.broadcastRead(uid,cleanUnread,itemId)
      if(local){
       unread=cleanUnread
       lastLocalReadUnread=cleanUnread
       lastLocalReadAt=Date.now()
      }
     }else{
      // The destination may have fetched its badge before this PATCH committed.
      notifSync.reconcileRead(uid)
     }
     if(!local)return
     mutationGen++
     if(wasLoadingFresh||loadingFresh||filter!==startFilter||!hasRenderedList){
      updateControls()
      pendingSilentRefresh=true
      return
     }
     if(filter==='unread'){
      const curIdx=items.findIndex(x=>String(x.id||'')===itemId)
      items=items.filter(x=>String(x.id||'')!==itemId)
      renderList({kind:'afterRemove',index:curIdx>=0?curIdx:idx})
     }else{
      items=items.map(x=>String(x.id||'')===itemId?{...x,read:true}:x)
      renderList({kind:'item',id:itemId})
     }
    }catch(e){
     if(!sameLogin())return
     if(here())pendingSilentRefresh=true
     throw e
    }finally{
     if(here()){
      activeReads--
      if(sameLogin())flushDeferredRefresh()
     }
    }
   }
   const readOnce=(actor:User,session:AbortSignal)=>{
    if(!itemId||isRead||!items.some(x=>String(x.id)===itemId&&!x.read))return
    const pending=pendingReads.get(itemId)
    if(pending?.actor===actor&&pending.session===session)return pending.task
    const task:Promise<void>=markRead(actor,session).finally(()=>{
     if(pendingReads.get(itemId)?.task===task)pendingReads.delete(itemId)
    })
    pendingReads.set(itemId,{actor,session,task})
    return task
   }
   const gotoBtn=cls.route&&cls.action?btn(cls.action,()=>{
    const actor=state.user
    if(!actor||actor.id!==uid||!here())return
    const session=notifSync.readSignal(uid)
    if(session)void readOnce(actor,session)?.catch(()=>{})
    go(cls.route!)
   },'outline'):null
   if(gotoBtn){
    gotoBtn.dataset.notifRole='goto'
    gotoBtn.setAttribute('aria-label',`${t(cls.action!)} · ${t(cls.label)} · ${whenText}`)
   }
   const markBtn=!isRead&&itemId?btn('标为已读|Mark read|既読にする',()=>{
    const actor=state.user
    if(!actor||actor.id!==uid||!here())return
    const session=notifSync.readSignal(uid)
    if(!session)return
    const current=()=>!session.aborted&&state.user===actor&&here()
    return readOnce(actor,session)?.then(()=>{
     if(current())announceNotif(t('通知已标为已读|Notification marked read|通知を既読にしました'))
    },e=>{if(current())fail(e)})
   },'outline'):null
   if(markBtn){
    markBtn.dataset.notifRole='mark'
    markBtn.setAttribute('aria-label',`${t('标为已读|Mark read|既読にする')} · ${t(cls.label)} · ${whenText}`)
   }
   const actions=(markBtn||gotoBtn)?row(gotoBtn,markBtn):null
   const c=card(head,body,actions)
   c.classList.add('notifCard')
   if(itemId)c.dataset.notifId=itemId
   if(!isRead)c.classList.add('unread')
   return c
  })
  if(hasMore&&nextBefore){
   const moreBtn=btn('加载更多|Load more|さらに読み込む',()=>fetchPage(true,false,true),'outline')
   moreBtn.dataset.notifMore='1'
   moreBtn.dataset.notifRole='more'
   nodes.push(row(moreBtn))
  }else{
   nodes.push(hint('已显示全部记录|All notifications loaded|すべての通知を表示しました'))
  }
  listHost.replaceChildren(...nodes.filter((x):x is Node=>x instanceof Node))
  if(shouldRestoreFocus){
   const cardEls=Array.from(listHost.querySelectorAll<HTMLElement>('.notifCard'))
   if(focusPlan?.kind==='afterRemove'){
    const targetCard=cardEls[Math.min(focusPlan.index,cardEls.length-1)]
    ;(targetCard?.querySelector<HTMLElement>('button:not(:disabled)')||allBtn||reloadBtn).focus({preventScroll:true})
   }else if(focusPlan?.kind==='item'){
    const sameCard=cardEls.find(el=>el.dataset.notifId===focusPlan.id)
    const fallbackBtn=sameCard?.querySelector<HTMLElement>('button:not(:disabled)')||listHost.querySelector<HTMLElement>('button:not(:disabled)')||reloadBtn
    fallbackBtn.focus({preventScroll:true})
   }else if(focusPlan?.kind==='firstNew'){
    const newCard=focusPlan.id?cardEls.find(el=>el.dataset.notifId===focusPlan.id):undefined
    const moreEl=listHost.querySelector<HTMLElement>('[data-notif-more]')
    ;(newCard?.querySelector<HTMLElement>('button:not(:disabled)')||moreEl||reloadBtn).focus({preventScroll:true})
   }else if(focusPlan?.kind==='markAll'){
    ;(markAllBtn.disabled?reloadBtn:markAllBtn).focus({preventScroll:true})
   }else if(focusPlan?.kind==='listStart'){
    ;(listHost.querySelector<HTMLElement>('button:not(:disabled)')||allBtn||reloadBtn).focus({preventScroll:true})
   }else if(activeRole==='more'){
    const moreEl=listHost.querySelector<HTMLElement>('[data-notif-more]')
    ;(moreEl||cardEls[cardEls.length-1]?.querySelector<HTMLElement>('button:not(:disabled)')||reloadBtn).focus({preventScroll:true})
   }else if(activeCardId){
    const sameCard=cardEls.find(el=>el.dataset.notifId===activeCardId)
    if(sameCard){
     const sameRoleBtn=activeRole?sameCard.querySelector<HTMLElement>(`[data-notif-role="${activeRole}"]:not(:disabled)`):null
     ;(sameRoleBtn||sameCard.querySelector<HTMLElement>('button:not(:disabled)')||reloadBtn).focus({preventScroll:true})
    }else if(activeCardIdx>=0&&cardEls.length){
     const neighbor=cardEls[Math.min(activeCardIdx,cardEls.length-1)]
     ;(neighbor?.querySelector<HTMLElement>('button:not(:disabled)')||allBtn||reloadBtn).focus({preventScroll:true})
    }else{
     ;(listHost.querySelector<HTMLElement>('button:not(:disabled)')||allBtn||reloadBtn).focus({preventScroll:true})
    }
   }else{
    ;(listHost.querySelector<HTMLElement>('button:not(:disabled)')||reloadBtn).focus({preventScroll:true})
   }
  }
 }

 const fetchPage=async(append:boolean,silent=false,restoreFocus=false)=>{
  if(signal?.aborted||state.user?.id!==uid)return
  const reqFilter=filter
  const gen=++reqGen
  reqCtrl?.abort()
  const ctrl=new AbortController()
  reqCtrl=ctrl
  const nSeq=nextNotifSyncSeq()
  const startMutGen=mutationGen
  const startedDuringReads=activeReads>0
  if(!append&&!silent){
   loadingFresh=true
   hasRenderedList=false
   listHost.replaceChildren(h('div','loading',t('加载中…|Loading…|読み込み中…')))
  }
  const reqLimit=!append&&silent&&items.length>pageSize?Math.min(200,items.length):pageSize
  const params:Record<string,string>={limit:String(reqLimit)}
  if(reqFilter==='unread')params.unread='true'
  if(append&&nextBefore)params.before=nextBefore
  try{
   const data:unknown=await api('/notifications'+query(params),'GET',undefined,ctrl.signal)
   if(signal?.aborted||ctrl.signal.aborted||gen!==reqGen||reqFilter!==filter||state.user?.id!==uid)return
   if(!append&&!silent)loadingFresh=false
   if(!canApplyNotifSync(uid,nSeq)||startedDuringReads||startMutGen!==mutationGen||activeReads>0){
    pendingSilentRefresh=true
    if(restoreFocus)pendingRestoreFocus=true
    flushDeferredRefresh()
    return
   }
   if(!data||typeof data!=='object'||Array.isArray(data)||!Array.isArray((data as Data).items)){
    throw Error(t('通知列表返回格式异常，请稍后重试。|Invalid notifications response. Please retry.|通知一覧の応答形式が不正です。再試行してください。'))
   }
   const payload=data as Data
   const rawBatch:unknown[]=payload.items
   if(rawBatch.some(x=>!x||typeof x!=='object'||Array.isArray(x))){
    throw Error(t('通知列表返回格式异常，请稍后重试。|Invalid notifications response. Please retry.|通知一覧の応答形式が不正です。再試行してください。'))
   }
   const batch=rawBatch as Data[]
   let firstNewId=''
   if(append){
    const seen=new Set(items.map(x=>String(x.id||'')))
    for(const rowItem of batch){
     const k=String(rowItem.id||'')
     if(!k||!seen.has(k)){
      if(!firstNewId&&k)firstNewId=k
      items.push(rowItem)
      if(k)seen.add(k)
     }
    }
   }else{
    items=batch
    lastLocalReadUnread=null
   }
   if(typeof payload.unread==='number'&&Number.isSafeInteger(payload.unread)&&payload.unread>=0){
    const cleanUnread=payload.unread
    unread=cleanUnread
    notifyUnreadChanged(uid,cleanUnread,{seq:nSeq,source:'local'})
   }else{
    markNotifSyncApplied(uid,nSeq)
   }
   hasMore=!!payload.hasMore
   nextBefore=typeof payload.nextBefore==='string'?payload.nextBefore:''
   renderList(restoreFocus?(append?{kind:'firstNew',id:firstNewId}:{kind:'listStart'}):undefined)
   flushDeferredRefresh()
  }catch(e){
   if(signal?.aborted||ctrl.signal.aborted||gen!==reqGen||reqFilter!==filter)return
   if(!append&&!silent)loadingFresh=false
   if(!append&&!silent){
    const errEl=h('div','error',message(e))
    errEl.setAttribute('role','alert')
    const retryBtn=btn('重试|Retry|再試行',()=>fetchPage(false,false,true),'outline')
    listHost.replaceChildren(errEl,retryBtn)
    const active=document.activeElement
    const focusFree=!active||active===document.body||!active.isConnected||listHost.contains(active)
    if(restoreFocus&&focusFree&&!signal?.aborted&&box.isConnected&&!document.querySelector('dialog[open]'))retryBtn.focus({preventScroll:true})
   }else if(!silent)fail(e)
  }finally{
   if(reqCtrl===ctrl)reqCtrl=null
  }
 }

 window.addEventListener('notificationschanged',ev=>{
  const d=(ev as CustomEvent<{uid?:string;unread?:number;type?:string;itemId?:string;refreshList?:boolean;source?:string}>).detail
  if(!here()||!d||d.uid!==uid||state.user?.id!==uid)return
  if(d.source==='local')return
  const prevUnread=unread
  if(typeof d.unread==='number'&&Number.isSafeInteger(d.unread)&&d.unread>=0){
   unread=d.unread
  }
  if(loadingFresh){
   if(d.type==='read'&&d.itemId)mutationGen++
   updateControls()
   if(d.refreshList||d.type==='read'||d.type==='read_all')pendingSilentRefresh=true
   return
  }
  if(d.type==='read'&&d.itemId){
   if(activeReads===0)abortListReq()
   else pendingSilentRefresh=true
   if(filter==='unread')items=items.filter(x=>String(x.id||'')!==d.itemId)
   else items=items.map(x=>String(x.id||'')===d.itemId?{...x,read:true}:x)
   renderList()
   return
  }
  if(d.type==='read_all'){
   if(unread>0){
    updateControls()
    pendingSilentRefresh=true
    flushDeferredRefresh()
    return
   }
   if(activeReads===0)abortListReq()
   else pendingSilentRefresh=true
   if(filter==='unread'){items=[];hasMore=false;nextBefore=''}
   else items=items.map(x=>({...x,read:true}))
   renderList()
   return
  }
  if(d.refreshList){
   if(d.source==='sse'&&d.type==='read_sync'&&lastLocalReadUnread!==null&&unread===lastLocalReadUnread&&prevUnread===unread&&Date.now()-lastLocalReadAt<2500){
    updateControls()
    return
   }
   lastLocalReadUnread=null
   if(activeReads>0){
    updateControls()
    pendingSilentRefresh=true
    return
   }
   void fetchPage(false,true)
   return
  }
  updateControls()
 },{signal})

 updateControls()
 void fetchPage(false)
 return box
}
function jumpToSpaceFile(parentId:string,fileId:string,expectedUid?:string){
 if(expectedUid&&state.user?.id!==expectedUid)return
 if(fileId)writeFocusIntent(fileId,'files',parentId||'',expectedUid||state.user?.id||'')
 go(parentId?'files/'+id(parentId):'files')
}
function spaceView(user:User,signal?:AbortSignal){
 const uid=user.id
 const spaceLive=h('span','srOnly')
 spaceLive.setAttribute('aria-live','polite')
 const syncAlertHost=div()
 syncAlertHost.hidden=true
 const contentHost=div()
 const box=div(spaceLive,syncAlertHost,contentHost)
 const announceSpace=(msg:string)=>{spaceLive.textContent='';queueMicrotask(()=>{if(!signal?.aborted)spaceLive.textContent=msg})}
 const tagSpace=<T extends HTMLElement>(el:T,key:string,ariaLabel?:string):T=>{
  el.dataset.spaceAction=key
  if(ariaLabel)el.setAttribute('aria-label',ariaLabel)
  return el
 }
 let fetchSeq=0,refreshTimer=0,reqCtrl:AbortController|null=null,mountedOnce=false,needsOnlineRefresh=false
 let pendingSpaceFocus:string|null=null
 const clearRefreshTimer=()=>{if(refreshTimer){clearTimeout(refreshTimer);refreshTimer=0}}
 const abortReq=()=>{if(reqCtrl){reqCtrl.abort();reqCtrl=null}}
 const clearSyncAlert=()=>{syncAlertHost.hidden=true;syncAlertHost.replaceChildren()}
 const showSyncAlert=(reason:string)=>{
  const msg=h('span','wrap',`${t('最近一次空间用量刷新失败，当前仍显示上次成功获取的数据：|Latest storage usage refresh failed; still showing previously loaded data: |前回の容量更新に失敗したため、前回取得時のデータを表示しています：')}${reason}`)
  const retrySyncBtn=btn(retry,()=>void refreshSpace(false,true),'outline')
  const banner=h('div','envNotice snapAlert row',msg,retrySyncBtn)
  banner.setAttribute('role','alert')
  syncAlertHost.replaceChildren(banner)
  syncAlertHost.hidden=false
 }
 const canRestoreFocusHere=()=>{
  if(signal?.aborted||state.user?.id!==uid||document.querySelector('dialog[open]'))return false
  const act=document.activeElement
  return !act||act===document.body||!act.isConnected||contentHost.contains(act)||syncAlertHost.contains(act)
 }
 signal?.addEventListener('abort',()=>{fetchSeq++;clearRefreshTimer();abortReq()},{once:true})
 const refreshSpace=async(showLoading=!mountedOnce,manual=false)=>{
  if(signal?.aborted||state.user?.id!==uid)return
  const activeBefore=document.activeElement
  const hadBefore=activeBefore instanceof HTMLElement&&contentHost.contains(activeBefore)
  if(hadBefore&&!pendingSpaceFocus)pendingSpaceFocus=activeBefore.dataset.spaceAction||'refresh'
  if(typeof navigator!=='undefined'&&navigator.onLine===false){
   needsOnlineRefresh=true
   if(!mountedOnce){
    clearSyncAlert()
    const errEl=h('div','error',message(new TypeError()))
    errEl.setAttribute('role','alert')
    const retryBtn=tagSpace(btn(retry,()=>{pendingSpaceFocus='refresh';void refreshSpace(true,true)},'outline'),'retry')
    contentHost.replaceChildren(errEl,retryBtn)
    const shouldFocus=Boolean(pendingSpaceFocus)&&canRestoreFocusHere()
    pendingSpaceFocus=null
    if(shouldFocus)retryBtn.focus({preventScroll:true})
   }else{
    showSyncAlert(message(new TypeError()))
    if(manual)toast(message(new TypeError()),true)
   }
   return
  }
  clearRefreshTimer()
  abortReq()
  const mySeq=++fetchSeq
  const mySpaceSeq=nextSpaceSyncSeq()
  const ctrl=new AbortController()
  reqCtrl=ctrl
  if(showLoading)contentHost.replaceChildren(h('div','loading',t('加载中…|Loading…|読み込み中…')))
  try{
   const data=await api('/space','GET',undefined,ctrl.signal)
   if(signal?.aborted||ctrl.signal.aborted||state.user?.id!==uid||mySeq!==fetchSeq)return
   if(!canApplySpaceSync(uid,mySpaceSeq)){
    scheduleSpaceRefresh()
    return
   }
   markSpaceSyncApplied(uid,mySpaceSeq)
   needsOnlineRefresh=false
   clearSyncAlert()
   const activeEl=document.activeElement
   const hadFocusInside=activeEl instanceof HTMLElement&&(contentHost.contains(activeEl)||syncAlertHost.contains(activeEl))
   const focusFree=!activeEl||activeEl===document.body||!activeEl.isConnected
   const restoreKey=pendingSpaceFocus||(activeEl instanceof HTMLElement&&contentHost.contains(activeEl)?(activeEl.dataset.spaceAction||''):'')
   pendingSpaceFocus=null
   const used=numOrNull(data.used)
   const quota=numOrNull(data.quota)
   const active=numOrNull(data.active)
   const versions=numOrNull(data.versions)
   const trash=numOrNull(data.trash)
   const reserved=numOrNull(data.reserved)
   const uploadReserved=numOrNull(data.uploadReserved)
   const copyReserved=numOrNull(data.copyReserved)
   const available=numOrNull(data.available)
   if(used!==null)user.used=used
   if(quota!==null)user.quota=quota
   if(reserved!==null)user.reserved=reserved
   else delete user.reserved
   window.dispatchEvent(new CustomEvent('spacechanged',{detail:{uid,used:used??undefined,quota:quota??undefined,reserved:reserved??undefined,seq:mySpaceSeq,source:'space'}}))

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
   [copyReserved&&copyReserved>0?'在途任务预占（上传/复制）|In-flight reservations (upload/copy)|進行中タスクの予約（アップロード・コピー）':'在途上传预占|Upload reservations|アップロード予約',fmtBytesOrUnknown(reserved)],
   ['当前可用额度|Available allowance|利用可能残量',fmtBytesOrUnknown(available)]
  ]
  const metricsGrid=h('div','spaceMetrics',...metricsData.map(([lbl,val])=>h('div','spaceMetricCard stack',h('small','muted',t(lbl)),h('strong','wrap',val))))
  const topVer=rawVersioned[0]
  const topVerName=topVer?String(topVer.path||topVer.name||''):''
  const cleanVersionsBtn=versions&&versions>0&&topVer?.id
   ?tagSpace(btn('清理历史版本|Clean up versions|履歴バージョンを整理',()=>jumpToSpaceFile(String(topVer.parentId||''),String(topVer.id),uid),'outline'),'clean-versions-top',topVerName?`${t('清理历史版本|Clean up versions|履歴バージョンを整理')}：${topVerName}`:undefined)
   :null
  const refreshBtn=tagSpace(btn('刷新|Refresh|更新',()=>void refreshSpace(false,true),'outline'),'refresh',t('刷新空间分析|Refresh storage analysis|ストレージ分析を更新'))
  const hasUploadReserved=reserved!==null&&reserved>0&&(uploadReserved===null||uploadReserved>0)
  const summaryCard=card(
   h('div','row spaceHead',h('h2','',`${fmtBytesOrUnknown(used)} / ${fmtBytesOrUnknown(quota)}`),badge),
   bar,
   metricsGrid,
   hint('配额口径：已计入配额 = 当前有效文件 + 历史版本 + 回收站（不含他人共享给您的文件夹）；在途上传/复制预占独立扣除可用额度，不计入已用文件。缩略图、预览缓存与服务端备份不计入个人配额。|Quota accounting: Counted used = active files + historical versions + trash (excluding folders shared with you by others); in-flight upload/copy reservations deduct separately from available allowance without inflating used bytes. Thumbnails, preview cache, and server backups do not count toward personal quota.|容量基準：使用済み＝有効ファイル＋履歴バージョン＋ゴミ箱（他者から共有されたフォルダは対象外）。アップロード・コピー予約は利用可能残量から別途控除され、使用済みには合算されません。サムネイル・プレビューキャッシュ・バックアップも対象外です。'),
   row(
    refreshBtn,
    tagSpace(link('查看大文件|Large files|大容量ファイル','large','outline'),'large'),
    tagSpace(link(labels.trash,'trash','outline'),'trash'),
    cleanVersionsBtn,
    hasUploadReserved?tagSpace(link('查看本人未完成上传|View my unfinished uploads|自分の未完了アップロード','uploads','outline'),'uploads'):null
   )
  )

  // Donut chart + keyboard/screen-reader equivalent breakdown (FILE-12 / UI-15)
  const hasCategories=Array.isArray(data.categories)
  const catMeta:Array<{key:string; label:string; sym:string; colorVar:string; route:string}>=[
   {key:'images',label:'图片|Images|画像',sym:'■',colorVar:'var(--donut-1)',route:'images'},
   {key:'videos',label:'视频|Videos|動画',sym:'▶',colorVar:'var(--donut-2)',route:'videos'},
   {key:'audio',label:'音乐|Audio|音楽',sym:'♪',colorVar:'var(--donut-3)',route:'audio'},
   {key:'documents',label:'文档|Documents|文書',sym:'≡',colorVar:'var(--donut-4)',route:'documents'},
   {key:'archives',label:'压缩包|Archives|圧縮ファイル',sym:'◆',colorVar:'var(--donut-5)',route:'archives'},
   {key:'other',label:'其他有效文件|Other active files|その他の有効ファイル',sym:'○',colorVar:'var(--donut-6)',route:'other'}
  ]
  const catMap=new Map<string,{size:number|null;count:number|null}>()
  if(hasCategories){
   for(const c of rawCategories){
    const k=String(c.category||'other')
    catMap.set(k,{size:numOrNull(c.size),count:numOrNull(c.count)})
   }
  }
  type DonutSlice={key:string;label:string;sym:string;colorVar:string;bytes:number|null;count:number|null|undefined;onClean:(()=>void)|null}
  const slices:DonutSlice[]=[]
  for(const cm of catMeta){
   const found=hasCategories?(catMap.get(cm.key)||{size:0,count:0}):{size:null,count:null}
   slices.push({
    key:cm.key,label:cm.label,sym:cm.sym,colorVar:cm.colorVar,
    bytes:found.size,count:found.count,
    onClean:((found.count??0)>0||(found.size??0)>0)?()=>go(cm.route):null
   })
  }
  slices.push({
   key:'versions',label:'历史版本|Historical versions|履歴バージョン',sym:'◷',colorVar:'var(--donut-7)',
   bytes:versions,count:undefined,
   onClean:versions!==null&&versions>0?(topVer?.id?()=>jumpToSpaceFile(String(topVer.parentId||''),String(topVer.id),uid):()=>go('large')):null
  })
  slices.push({
   key:'trash',label:'回收站|Trash|ゴミ箱',sym:'✕',colorVar:'var(--donut-8)',
   bytes:trash,count:undefined,
   onClean:trash!==null&&trash>0?()=>go('trash'):null
  })
  const allSlicesKnown=slices.every(s=>s.bytes!==null)
  const sliceTotal=slices.reduce((a,s)=>a+(s.bytes??0),0)
  const svgNS='http://www.w3.org/2000/svg'
  const svg=document.createElementNS(svgNS,'svg')
  svg.setAttribute('viewBox','0 0 180 180')
  svg.setAttribute('class','spaceDonutSvg')
  svg.setAttribute('role','img')
  const nonZeroDesc=allSlicesKnown?slices.filter(s=>(s.bytes??0)>0).map(s=>{
   const b=s.bytes!
   const pct=sliceTotal>0?((b/sliceTotal)*100).toFixed(1)+'%':'0%'
   return `${t(s.label)} ${size(b)} (${pct})`
  }).join('；'):''
  svg.setAttribute('aria-label',`${t('按类型占用环形图|Storage breakdown donut chart|種類別ストレージ内訳ドーナツグラフ')}：${t('已计入配额|Counted used|計上合計')} ${fmtBytesOrUnknown(used)}${nonZeroDesc?' · '+nonZeroDesc:(!allSlicesKnown?' · '+t('部分分类未知|Some breakdown values unknown|一部内訳不明'):'')}`)
  const cx=90,cy=90,r=64,circ=2*Math.PI*r
  const track=document.createElementNS(svgNS,'circle')
  track.setAttribute('cx',String(cx));track.setAttribute('cy',String(cy));track.setAttribute('r',String(r))
  track.setAttribute('fill','none');track.setAttribute('stroke','var(--border)');track.setAttribute('stroke-width','22')
  svg.append(track)
  let offset=0
  if(allSlicesKnown&&sliceTotal>0){
   for(const s of slices){
    const b=s.bytes!
    if(b<=0)continue
    const frac=b/sliceTotal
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
   const b=s.bytes
   const pct=allSlicesKnown&&b!==null
    ?(sliceTotal>0
     ?(b>0&&b/sliceTotal<0.001?'<0.1%':((b/sliceTotal)*100).toFixed(1)+'%')
     :'0%')
    :''
   const swatch=h('span','donutSwatch',s.sym)
   swatch.style.setProperty('--swatch',s.colorVar)
   swatch.setAttribute('aria-hidden','true')
   const detailText=(s.count!==undefined?fmtFileCount(s.count)+' · ':'')+fmtBytesOrUnknown(s.bytes)+(pct?' ('+pct+')':'')
   const cleanBtn=s.onClean?tagSpace(btn('去清理|Clean up|整理する',s.onClean,'outline'),`donut:${s.key}`,`${t('去清理|Clean up|整理する')}：${t(s.label)}`):null
   legendList.append(h('li','spaceDonutRow row',
    swatch,
    h('strong','wrap',t(s.label)),
    h('span','end muted',detailText),
    cleanBtn
   ))
  }
  const donutCard=card(
   title('按类型空间分布|Storage breakdown by type|種類別ストレージ内訳'),
   hint('环形图与下方列表展示互斥的已计入配额构成（各有效文件分类合计等于当前有效文件，叠加历史版本与回收站等于已计入配额，无重复累计）；在途上传与复制预占不混入环形图。点击每项「去清理」直接跳转对应视图。|The donut chart and accessible list show mutually exclusive slices of counted quota (active categories sum to active files, plus historical versions and trash = counted used, with zero double-counting). Upload and copy reservations stay separate. Use Clean up on any row to jump directly to its view.|ドーナツグラフと一覧は重複のない容量内訳（有効ファイル分類＋履歴バージョン＋ゴミ箱＝使用済み）を表示します。アップロード・コピー予約は別枠です。各項目の「整理する」から該当画面へ移動できます。'),
   !hasCategories?hint('按类型分类数据暂不可用（未知），下方未标明具体数值的分类不按 0 B 处理。|Category breakdown data is currently unavailable (unknown); missing categories are not treated as 0 B.|種類別の内訳データは現在不明です。未取得の分類は 0 B として扱いません。'):null,
   h('div','spaceDonutLayout',donutVisual,legendList),
   reserved!==null&&reserved>0?h('div','envNotice stack',
    h('p','wrap',copyReserved!==null&&copyReserved>0
     ?`${t('另存在途任务预占|Additional in-flight reservations|別途進行中タスクの予約')}：${size(reserved)}（${t('上传预占|Upload|アップロード')} ${fmtBytesOrUnknown(uploadReserved??Math.max(0,reserved-copyReserved))} · ${t('跨所有者复制预占|Cross-owner copy|所有者間コピー')} ${size(copyReserved)}）${t('；已从可用额度扣除，未计入上方已用环形图。跨所有者复制预占随文件完成自动结算，失败或取消时立即释放。|; deducted from available allowance separately from counted used bytes. Cross-owner copy reservations settle as items finish and release immediately on failure or cancellation.|；利用可能残量から控除され、上の使用済みグラフとは別枠です。所有者間コピーの予約は完了時に精算され、失敗・中止時は直ちに解放されます。')}`
     :`${t('另存在途上传预占|Additional in-flight upload reservations|別途アップロード予約')}：${size(reserved)}${t('（已从可用额度扣除，未计入上方已用环形图；仅可取消由您本人发起的未完成上传，若包含他人向您共享文件夹发起的上传，将在其完成、取消或过期后释放）| (deducted from available allowance, separate from counted used chart; you can only cancel unfinished uploads started by your account—any uploads into folders you shared release once they finish, cancel, or expire)|（利用可能残量から控除・上の使用済みグラフとは別枠。ご自身が開始した未完了アップロードのみ中止でき、共有フォルダへの他者のアップロードは完了・中止・期限切れ後に解放されます）')}`),
    hasUploadReserved?row(tagSpace(link('查看本人未完成上传|View my unfinished uploads|自分の未完了アップロード','uploads','outline'),'uploads-notice')):null
   ):null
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
    const folderLabel=String(f.path||f.name||t('未命名文件夹|Untitled folder|名称未設定フォルダ'))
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
    const openBtn=fid?tagSpace(btn('去清理|Clean up|整理する',()=>go('files/'+id(fid)),'outline'),`folder:${fid}`,`${t('去清理|Clean up|整理する')}：${folderLabel}`):null
    const li=h('li','spaceGroupRow stack',
     h('div','row spaceGroupMeta',
      h('strong','wrap',folderLabel),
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
    const fileLabel=String(f.path||f.name||'')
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
    const cleanBtn=fid?tagSpace(btn('去清理|Clean up|整理する',()=>jumpToSpaceFile(pid,fid,uid),'outline'),`file:${fid}`,`${t('去清理|Clean up|整理する')}：${fileLabel}`):null
    ol.append(h('li','spaceGroupRow stack',
     h('div','row spaceGroupMeta',
      h('strong','wrap',fileLabel),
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
   h('strong','',t('历史版本占用靠前的文件（最多 20 个）|Files using the most historical version space (top 20)|履歴バージョン容量上位ファイル（最大20件）')),
   hint('包含全部仍在保留中的历史版本（含策略调整或超过按天保留期后仍留存、尚未被新写入覆盖或手动删除的旧版），均实时计入个人配额；点击「去清理版本」打开文件详情即可预览、还原或手动删除单个旧版本并立即释放配额。|Includes all retained historical versions—including older versions still kept after policy changes or past a day-retention window until overwritten or manually deleted—all counted toward your quota. Click Clean versions to open Details and preview, restore, or manually delete old versions to free quota immediately.|ポリシー変更後や保持日数経過後も上書き・手動削除されるまで残っている旧版を含め、保持中の全履歴バージョンが個人容量に計上されます。「履歴を整理」から詳細を開いて個別に削除すると容量が即時解放されます。'),
   h('ul','spaceGroups',...rawVersioned.map(vf=>{
    const vfId=String(vf.id||'')
    const vfLabel=String(vf.path||vf.name||'')
    const oldVerCount=numOrNull(vf.versionCount)
    const oldVerLabel=oldVerCount!==null?`${Math.max(0,Math.trunc(oldVerCount)-1)} ${t('个旧版本|older version(s)|件の旧版')}`:t('旧版本数未知|Older version count unknown|旧版数不明')
    const verBytes=numOrNull(vf.versionsBytes)
    return h('li','spaceGroupRow row',
     h('strong','wrap',vfLabel),
     h('span','end muted',`${oldVerLabel} · ${fmtBytesOrUnknown(verBytes)}`),
     tagSpace(btn('去清理版本|Clean versions|履歴を整理',()=>jumpToSpaceFile(String(vf.parentId||''),vfId,uid),'outline'),`ver:${vfId}`,`${t('去清理版本|Clean versions|履歴を整理')}：${vfLabel}`)
    )
   }))
  ):(versions&&versions>0?div(
   hint('当前历史版本占用均计入个人配额（含策略调整或超过按天保留期后仍留存的旧版）；可前往对应文件详情或回收站手动清理不需要的旧版本。|All retained historical versions count toward your quota (including versions kept after policy changes or past a day window); open file details or Trash to manually clean up unneeded versions.|保持中の全履歴バージョン（設定変更後や保持日数経過後に残る旧版を含む）が個人容量に計上されます。不要な旧版はファイル詳細またはゴミ箱から手動で削除できます。')
  ):null)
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

  mountedOnce=true
  contentHost.replaceChildren(summaryCard,donutCard,foldersCard,largestFilesCard,groupsCard)
  if((hadFocusInside||(Boolean(restoreKey)&&focusFree))&&canRestoreFocusHere()){
   let target:HTMLElement|null=null
   if(restoreKey){
    for(const el of contentHost.querySelectorAll<HTMLElement>('[data-space-action]')){
     if(el.dataset.spaceAction===restoreKey){target=el;break}
    }
   }
   if(!target&&refreshBtn?.isConnected)target=refreshBtn
   target?.focus({preventScroll:true})
  }
  if(manual){
   const msg=t('空间分析已更新|Storage analysis updated|ストレージ分析を更新しました')
   announceSpace(msg)
   toast(msg)
  }
  }catch(e){
   if(signal?.aborted||ctrl.signal.aborted||state.user?.id!==uid||mySeq!==fetchSeq)return
   if(e instanceof DOMException&&e.name==='AbortError')return
   needsOnlineRefresh=true
   if(!mountedOnce){
    clearSyncAlert()
    const errEl=h('div','error',message(e))
    errEl.setAttribute('role','alert')
    const retryBtn=tagSpace(btn(retry,()=>{pendingSpaceFocus='refresh';void refreshSpace(true,true)},'outline'),'retry')
    contentHost.replaceChildren(errEl,retryBtn)
    const shouldFocus=Boolean(pendingSpaceFocus)&&canRestoreFocusHere()
    pendingSpaceFocus=null
    if(shouldFocus)retryBtn.focus({preventScroll:true})
   }else{
    showSyncAlert(message(e))
    if(manual)toast(message(e),true)
   }
  }finally{
   if(reqCtrl===ctrl)reqCtrl=null
  }
 }
 const scheduleSpaceRefresh=()=>{
  if(signal?.aborted||state.user?.id!==uid)return
  if(typeof navigator!=='undefined'&&navigator.onLine===false){
   needsOnlineRefresh=true
   if(mountedOnce&&reqCtrl){fetchSeq++;abortReq()}
   return
  }
  if(reqCtrl){fetchSeq++;abortReq()}
  if(refreshTimer)return
  refreshTimer=window.setTimeout(()=>{
   refreshTimer=0
   void refreshSpace(false)
  },120)
 }
 const onSpaceChange=(ev:Event)=>{
  const d=(ev as CustomEvent<{uid?:string;used?:number;source?:string}>).detail
  if(d?.uid&&(d.uid!==uid||state.user?.id!==uid))return
  if(typeof d?.used==='number'||d?.source==='space')return
  scheduleSpaceRefresh()
 }
 window.addEventListener('fileschanged',onSpaceChange,{signal})
 window.addEventListener('spacechanged',onSpaceChange,{signal})
 window.addEventListener('offline',()=>{
  needsOnlineRefresh=true
  if(mountedOnce&&(reqCtrl||refreshTimer)){fetchSeq++;clearRefreshTimer();abortReq()}
 },{signal})
 window.addEventListener('pagehide',ev=>{
  if(!ev.persisted||signal?.aborted)return
  if(reqCtrl||refreshTimer){fetchSeq++;clearRefreshTimer();abortReq();needsOnlineRefresh=true}
 },{signal})
 window.addEventListener('pageshow',ev=>{
  if(!ev.persisted||signal?.aborted||state.user?.id!==uid)return
  if(typeof navigator!=='undefined'&&navigator.onLine===false){needsOnlineRefresh=true;return}
  needsOnlineRefresh=false
  scheduleSpaceRefresh()
 },{signal})
 window.addEventListener('online',()=>{
  if(signal?.aborted||state.user?.id!==uid)return
  if(typeof navigator!=='undefined'&&navigator.onLine===false)return
  if(!needsOnlineRefresh&&mountedOnce)return
  needsOnlineRefresh=false
  scheduleSpaceRefresh()
 },{signal})
 document.addEventListener('visibilitychange',()=>{
  if(document.hidden||signal?.aborted||state.user?.id!==uid)return
  if(typeof navigator!=='undefined'&&navigator.onLine===false)return
  if(!needsOnlineRefresh&&mountedOnce)return
  needsOnlineRefresh=false
  scheduleSpaceRefresh()
 },{signal})
 void refreshSpace(true)
 return box
}
function uploadsView(user:User,signal?:AbortSignal){
 const uid=user.id
 const uploadsLive=h('span','srOnly')
 uploadsLive.setAttribute('aria-live','polite')
 const contentHost=div()
 const box=div(uploadsLive,contentHost)
 const announceUploads=(msg:string)=>{uploadsLive.textContent='';queueMicrotask(()=>{if(!signal?.aborted)uploadsLive.textContent=msg})}
 let fetchSeq=0,refreshTimer=0,reqCtrl:AbortController|null=null,mountedOnce=false,needsOnlineRefresh=false
 let activeCancels=0,activeVerifies=0,reconcilingInFetch=false,pendingRefreshAfterCancel=false
 let pendingFocusKey:string|null=null
 const lastUnconfirmedError=new Map<string,string>()
 const openCancelDialogs=new Set<HTMLDialogElement>()
 const clearRefreshTimer=()=>{if(refreshTimer){clearTimeout(refreshTimer);refreshTimer=0}}
 const abortReq=()=>{if(reqCtrl){reqCtrl.abort();reqCtrl=null}}
 const canRestoreFocusHere=()=>{
  if(signal?.aborted||state.user?.id!==uid||document.querySelector('dialog[open]'))return false
  const act=document.activeElement
  return !act||act===document.body||!act.isConnected||contentHost.contains(act)
 }
 const focusUploadTarget=(preferredKey:string,fallbackBtn?:HTMLElement|null)=>{
  if(!canRestoreFocusHere())return
  let target:HTMLElement|null=null
  if(preferredKey){
   for(const el of contentHost.querySelectorAll<HTMLElement>('[data-upload-focus]')){
    if(el.dataset.uploadFocus===preferredKey&&!(el as HTMLButtonElement).disabled){target=el;break}
   }
  }
  if(!target)target=contentHost.querySelector<HTMLElement>('[data-upload-focus^="cancel:"],[data-upload-focus="refresh"]')||fallbackBtn||null
  if(target?.isConnected)target.focus({preventScroll:true})
 }
 signal?.addEventListener('abort',()=>{
  fetchSeq++;clearRefreshTimer();abortReq()
  for(const dlg of [...openCancelDialogs]){if(dlg.open)dlg.close()}
  openCancelDialogs.clear()
 },{once:true})
 const fetchUploads=async(opts?:{showLoading?:boolean;notifyError?:boolean;manual?:boolean}):Promise<'ok'|'aborted'|'failed'>=>{
  if(signal?.aborted||state.user?.id!==uid)return 'aborted'
  const showLoading=opts?.showLoading??!mountedOnce
  if(typeof navigator!=='undefined'&&navigator.onLine===false){
   needsOnlineRefresh=true
   if(!mountedOnce){
    const errEl=h('div','error',message(new TypeError()))
    errEl.setAttribute('role','alert')
    const retryBtn=btn(retry,()=>{pendingFocusKey='refresh';void fetchUploads({showLoading:true,manual:true})},'outline')
    contentHost.replaceChildren(errEl,retryBtn)
    const shouldFocus=Boolean(pendingFocusKey)&&canRestoreFocusHere()
    pendingFocusKey=null
    if(shouldFocus)retryBtn.focus({preventScroll:true})
   }else if(opts?.notifyError){
    toast(message(new TypeError()),true)
   }
   return 'failed'
  }
  clearRefreshTimer()
  abortReq()
  const mySeq=++fetchSeq
  const mySpaceSeq=nextSpaceSyncSeq()
  const ctrl=new AbortController()
  reqCtrl=ctrl
  if(showLoading)contentHost.replaceChildren(h('div','loading',t('加载中…|Loading…|読み込み中…')))
  try{
   const [data,spaceData0]=await Promise.all([
    api('/uploads','GET',undefined,ctrl.signal),
    api('/space','GET',undefined,ctrl.signal).catch(()=>null as Data|null)
   ])
   if(signal?.aborted||ctrl.signal.aborted||state.user?.id!==uid||mySeq!==fetchSeq)return 'aborted'
   needsOnlineRefresh=false
   const activeEl=document.activeElement
   const hadFocusInside=activeEl instanceof HTMLElement&&contentHost.contains(activeEl)
   const focusFree=!activeEl||activeEl===document.body||!activeEl.isConnected
   const restoreKey=pendingFocusKey||(hadFocusInside?(activeEl.dataset.uploadFocus||''):'')
   pendingFocusKey=null
   const items:Data[]=Array.isArray(data.items)?data.items:[]
   const activeIds=new Set(items.map(r=>String(r.id||'')).filter(Boolean))
   for(const k of [...lastUnconfirmedError.keys()]){
    if(!activeIds.has(k))lastUnconfirmedError.delete(k)
   }
   reconcilingInFetch=true
   let rec:{completed:number;gone:number;unconfirmed:number;unconfirmedNames:string[]}={completed:0,gone:0,unconfirmed:0,unconfirmedNames:[]}
   try{
    rec=await reconcileUploadsWithServer(uid,activeIds,ctrl.signal,{silentToast:Boolean(opts?.manual)})
   }finally{
    reconcilingInFetch=false
   }
   if(signal?.aborted||ctrl.signal.aborted||state.user?.id!==uid||mySeq!==fetchSeq)return 'aborted'
   let spaceData=spaceData0
   let effectiveSpaceSeq=mySpaceSeq
   if(rec.completed>0||rec.gone>0){
    const postRecSeq=nextSpaceSyncSeq()
    const freshSpace=await api('/space','GET',undefined,ctrl.signal).catch(()=>null as Data|null)
    if(signal?.aborted||ctrl.signal.aborted||state.user?.id!==uid||mySeq!==fetchSeq)return 'aborted'
    if(freshSpace&&typeof freshSpace==='object'&&!Array.isArray(freshSpace)){
     spaceData=freshSpace
     effectiveSpaceSeq=postRecSeq
    }
   }
   const sUsed=spaceData?numOrNull(spaceData.used):null
   const sQuota=spaceData?numOrNull(spaceData.quota):null
   const sReserved=spaceData?numOrNull(spaceData.reserved):null
   const sAvail=spaceData?numOrNull(spaceData.available):null
   const spaceFresh=Boolean(spaceData&&canApplySpaceSync(uid,effectiveSpaceSeq))
   if(spaceData&&!spaceFresh){
    if(mountedOnce){
     scheduleUploadsRefresh()
     return 'aborted'
    }
   }else if(spaceFresh){
    markSpaceSyncApplied(uid,effectiveSpaceSeq)
    if(sUsed!==null)user.used=sUsed
    if(sQuota!==null)user.quota=sQuota
    if(sReserved!==null)user.reserved=sReserved
    else delete user.reserved
    window.dispatchEvent(new CustomEvent('spacechanged',{detail:{uid,used:sUsed??undefined,quota:sQuota??undefined,reserved:sReserved??undefined,seq:effectiveSpaceSeq,source:'uploads'}}))
   }else{
    needsOnlineRefresh=true
   }
   const summaryMetrics=spaceFresh?h('div','spaceMetrics',
    ...([
     ['本人配额在途预占|Reservations on your quota|ご自身の容量の予約',fmtBytesOrUnknown(sReserved)],
     ['本人当前可用额度|Your available allowance|ご自身の利用可能残量',fmtBytesOrUnknown(sAvail)],
     ['本人已计入配额|Your counted used|ご自身の容量計上合計',`${fmtBytesOrUnknown(sUsed)} / ${fmtBytesOrUnknown(sQuota)}`]
    ] as Array<[string,string]>).map(([lbl,val])=>h('div','spaceMetricCard stack',h('small','muted',t(lbl)),h('strong','wrap',val)))
   ):(!spaceData?h('p','envNotice wrap',t('空间配额统计暂时获取失败，当前仅显示未完成上传列表；请点击「刷新」重试（不会自行推算额度）。|Could not fetch space quota stats right now; showing unfinished uploads only. Click Refresh to retry (quotas are never estimated locally).|容量統計を取得できなかったため未完了アップロード一覧のみ表示しています。「更新」で再試行してください（ローカルで残量を推測しません）。')):null)
   const refreshBtn=btn('刷新|Refresh|更新',()=>{pendingFocusKey='refresh';void fetchUploads({showLoading:false,notifyError:true,manual:true})},'outline')
   refreshBtn.dataset.uploadFocus='refresh'
   refreshBtn.setAttribute('aria-label',t('刷新未完成上传列表|Refresh unfinished uploads|未完了アップロード一覧を更新'))
   const spaceLink=link(views.space,'space','outline')
   spaceLink.dataset.uploadFocus='space'
   const summaryCard=card(
    row(
     h('strong','',t('由您发起的未完成上传|Unfinished uploads you started|ご自身が開始した未完了アップロード')),
     refreshBtn,
     spaceLink
    ),
    summaryMetrics,
    hint('此处仅列出由您发起且尚未过期的未完成上传（不含他人向您共享文件夹发起的上传）。任务大小计入目标文件夹所有者的预留配额：上传至本人目录时取消会释放本人预留；上传至他人共享文件夹时，预留计入该文件夹所有者，取消不会增加您的个人可用额度。须经服务端确认后才会从列表移除并按真实返回刷新空间用量；若未能确认，将保留该记录及操作入口，不影响已完成的文件。|Lists only unfinished uploads started by your account that have not expired (uploads started by others in folders you shared are not shown and cannot be cancelled here). Each upload’s size reserves quota on the destination folder’s owner: cancelling releases your own reservation only for your own folders, whereas uploads to another user’s shared folder reserve that owner’s quota and cancelling them will not increase your personal available allowance. Items are removed and space usage refreshes only after server confirmation; unconfirmed failures keep the item and controls intact without affecting completed files.|ご自身が開始した未期限切れの未完了アップロードのみを表示します（共有フォルダへ他者が開始したアップロードは表示されず、ここから中止できません）。各タスクのサイズは保存先フォルダ所有者の予約容量に計上されるため、ご自身のフォルダ宛てでない場合（他者の共有フォルダへのアップロード）は中止してもご自身の利用可能残量は増えません。サーバー確認後にのみ一覧から削除して容量を再取得し、未確認の失敗時は項目と操作を残します（完了済みファイルには影響しません）。')
   )
   const l=lang()
   const unconfirmedBanner=rec.unconfirmed>0?(()=>{
    const names=rec.unconfirmedNames.slice(0,5).join(l==='en'?', ':'、')
    const more=rec.unconfirmedNames.length>5?(l==='en'?` (+${rec.unconfirmedNames.length-5} more)`:l==='ja'?`（他 ${rec.unconfirmedNames.length-5} 件）`:` 等共 ${rec.unconfirmed} 项`):''
    const msg=l==='en'
     ?`${rec.unconfirmed} local upload record(s) could not be verified with the server due to a network or server error (they may be completed, still pending cancellation, or expired; nothing was auto-retried or cancelled): ${names}${more}. Click Refresh to verify again.`
     :l==='ja'
      ?`ネットワークまたはサーバー障害により、本端末のアップロード記録 ${rec.unconfirmed} 件の最終状態を確認できませんでした（完了済み・中止未確認・期限切れの可能性があります。自動再送信や中止は行っていません）：${names}${more}。「更新」で再度確認してください。`
      :`因网络或服务异常，有 ${rec.unconfirmed} 项本机上传记录暂未能向服务端核实最终状态（可能已完成、仍待取消或已过期，系统未自动重传或取消）：${names}${more}。请稍后点击「刷新」重试核实。`
    const boxEl=card(h('p','envNotice wrap',msg))
    boxEl.setAttribute('role','alert')
    return boxEl
   })():null
   const manualRefreshMessage=()=>{
    if(rec.unconfirmed>0){
     return {
      bad:true,
      msg:l==='en'
       ?`List updated, but ${rec.unconfirmed} local record(s) still could not be verified due to network or server errors (not auto-retried or cancelled).`
       :l==='ja'
        ?`一覧を更新しましたが、ネットワーク・サーバー障害のため本端末の記録 ${rec.unconfirmed} 件は未確認のままです（自動再送信・中止なし）。`
        :`列表已更新，但仍有 ${rec.unconfirmed} 项本机记录因网络或服务异常未能核实最终状态（未自动重传或取消）。`
     }
    }
    if(rec.completed>0){
     return {
      bad:false,
      msg:l==='en'
       ?`Verified ${rec.completed} completed upload(s) saved on the server; open "View file" in the upload queue.`
       :l==='ja'
        ?`${rec.completed} 件のアップロード完了を確認しました。アップロードキューの「ファイルを表示」から確認できます。`
        :`已核实 ${rec.completed} 项上传已完成并保存，可在上传队列点击「查看文件」。`
     }
    }
    if(rec.gone>0){
     return {
      bad:false,
      msg:l==='en'
       ?`Verified ${rec.gone} previous upload record(s) are no longer on the server; list and space usage updated.`
       :l==='ja'
        ?`以前の記録 ${rec.gone} 件がサーバー上に存在しないことを確認し、一覧と容量を更新しました。`
        :`已核实 ${rec.gone} 项历史记录已不在服务端，列表与空间用量已更新。`
     }
    }
    return {bad:false,msg:t('未完成上传列表已更新|Unfinished uploads updated|未完了アップロード一覧を更新しました')}
   }
   const restoreUploadsFocus=()=>{
    if(!restoreKey&&!hadFocusInside)return
    if(!hadFocusInside&&!focusFree)return
    focusUploadTarget(restoreKey,refreshBtn)
   }
   if(!items.length){
    const emptyKids:Child[]=[
     summaryCard,
     unconfirmedBanner,
     card(
      hint('当前没有由您发起的未完成上传。|No unfinished uploads started by your account.|現在、未完了のアップロードはありません。'),
      spaceFresh&&sReserved&&sReserved>0
       ?h('p','envNotice wrap',`${t('当前您的个人配额仍有在途上传预占|Your personal quota still has in-flight upload reservations|ご自身の容量には別途アップロード予約が残っています')}：${size(sReserved)}${t('（可能来自他人向您共享文件夹发起的上传或其他尚未结束的会话；此处不显示他人任务且无法代为取消，待其完成、取消或过期后自动释放）。| (which may come from uploads into folders you shared or other active sessions; others’ uploads are not shown and cannot be cancelled here, and release once finished, cancelled, or expired).|（共有フォルダへの他者のアップロードや他の進行中セッションによる場合があります。他者のタスクは表示されず中止もできませんが、完了・中止・期限切れ後に自動解放されます）。')}`)
       :null
     )
    ]
    mountedOnce=true
    contentHost.replaceChildren(...emptyKids.filter((x):x is Node|string=>!!x))
    restoreUploadsFocus()
    if(spaceData&&!spaceFresh)scheduleUploadsRefresh()
    if(opts?.manual){
     const m=manualRefreshMessage()
     announceUploads(m.msg)
     toast(m.msg,m.bad)
    }
    return 'ok'
   }
   const liveStateLabel=(st:TaskRowState):string=>{
    if(st==='uploading')return t('当前队列上传中|Uploading in queue|キューで送信中')
    if(st==='waiting')return t('当前队列等待重试|Waiting in queue|キューで再試行待機')
    if(st==='paused')return t('当前队列已暂停|Paused in queue|キューで一時停止中')
    if(st==='uncertain')return t('当前队列结果待核实|Unconfirmed in queue|キューで結果未確認')
    if(st==='cancel_pending')return t('当前队列待确认取消|Cancel pending in queue|キューで中止未確認')
    if(st==='cancelling')return t('当前队列取消中|Cancelling in queue|キューで中止中')
    if(st==='error')return t('当前队列已出错|Failed in queue|キューでエラー')
    if(st==='skipped')return t('当前队列已跳过|Skipped in queue|キューでスキップ済み')
    return t('当前队列排队中|Queued in queue|キューで待機中')
   }
   const cards=items.map((r,idx)=>{
    const uploadId=String(r.id||'')
    const itemName=String(r.name||uploadId)
    const nextNeighbor=items[idx+1]||items[idx-1]
    const nextFocusKey=nextNeighbor?.id?`cancel:${String(nextNeighbor.id)}`:'refresh'
    const total=typeof r.size==='number'&&Number.isFinite(r.size)&&r.size>=0?r.size:0
    const off=typeof r.offset==='number'&&Number.isFinite(r.offset)&&r.offset>=0?r.offset:0
    const pct=total>0?Math.min(100,Math.floor((off/total)*100)):0
    const pendingCancel=isCancelPending(r)
    const liveState=getActiveUploadTaskState(uploadId)
    const pctTag=h('span','stateTag warn poolTag',total>0?`${pct}% · ${size(off)} / ${size(total)}`:size(total))
    const liveTag=liveState?h('span','stateTag poolTag',liveStateLabel(liveState)):null
    const pendingTag=pendingCancel?h('span','stateTag bad poolTag',t('待确认取消|Cancel unconfirmed|中止未確認')):null
    const pendingNotice=pendingCancel
     ?h('p','envNotice wrap',t('本设备此前曾请求取消此上传，但服务端尚未确认，该会话仍在服务端保留且对应预留尚未释放。系统不会自动重发取消或自动恢复上传；请点击「重试取消」向服务端确认，或仅在确需继续时手动选择原文件放弃取消并续传。|Cancellation was previously requested on this device, but the server has not confirmed it yet—this session is still open and its reservation has not been released. Nothing will auto-cancel or auto-resume; click "Retry cancel" to confirm with the server, or explicitly choose the original file only if you want to abandon cancellation and resume.|以前この端末で中止を要求しましたが、サーバー側でまだ確認できておらずセッションと予約が残っています。自動で再中止・再開は行いません。「中止を再試行」でサーバーへ確認するか、続行したい場合のみ元のファイルを選択して中止を取りやめて再開してください。'))
     :null
    const prevErr=lastUnconfirmedError.get(uploadId)||''
    const errBox=h('p','error snapAlert wrap',prevErr)
    errBox.setAttribute('role','alert')
    errBox.hidden=!prevErr
    const hasParentField=typeof r.parentId==='string'
    const destHint=hasParentField
     ?hint(`${t('目标位置|Destination|保存先')}：${r.parentId?t('指定文件夹|Selected folder|指定フォルダ'):t(views.files)}`)
     :null
    const meta=h('div','row poolFacts',
     destHint,
     hint(`${t('任务大小|Upload size|アップロードサイズ')}：${size(total)}`),
     hint(`${t('服务端已收|Server received|サーバー受信済み')}：${size(off)}`),
     r.expires?hint(`${t(labels.expires)}：${date(String(r.expires))}`):null,
     hint(`${t(labels.tus)}：${t(r.tus?'是|Yes|はい':'否|No|いいえ')}`)
    )
    const cancelLabel=pendingCancel?'重试取消|Retry cancel|中止を再試行':'取消上传|Cancel upload|アップロードを中止'
    const cancelTitle=pendingCancel?'重试取消未完成上传|Retry cancelling unfinished upload|未完了アップロードの中止を再試行':'取消未完成上传|Cancel unfinished upload|未完了アップロードを中止'
    const cancelDetails=`${itemName} (${size(total)}) — ${t('将向服务端请求取消该未完成上传，并按服务端规则释放目标文件夹所有者对应的预留配额（仅当目标为本人目录时会释放您的个人预留；上传至他人共享文件夹时不会增加您的个人可用额度，且不影响已完成的文件）；须经服务端确认后才会从列表移除。|Requests server cancellation for this unfinished upload and releases the reservation on the destination folder owner’s quota (this increases your personal available space only when uploading to your own folder; uploads to another user’s shared folder do not change your personal allowance, and completed files are unaffected). Removed only after server confirmation.|サーバーへこの未完了アップロードの中止を要求し、保存先フォルダ所有者の予約容量を解放します（ご自身のフォルダ宛ての場合のみご自身の予約が解放され、他者の共有フォルダへのアップロードを中止してもご自身の利用可能残量は増えません。完了済みファイルには影響しません）。サーバー確認後に一覧から削除されます。')}`
    const resumeLabel=pendingCancel?'放弃取消并继续|Abandon cancel & resume|中止を取りやめて再開':'选择原文件并继续|Select original and resume|元のファイルで再開'
    const inLiveQueueNonCancel=Boolean(liveState&&liveState!=='cancel_pending')
    const canLocalResume=canResume(r)||liveState==='cancel_pending'
    const resumeBtn=inLiveQueueNonCancel
     ?btn('在队列中查看|Show in queue|キューで表示',()=>{focusActiveUploadTask(uploadId)},'outline')
     :(canLocalResume?btn(resumeLabel,()=>resumeTransfer(r),'outline'):null)
    if(resumeBtn){
     resumeBtn.dataset.uploadFocus=`resume:${uploadId}`
     resumeBtn.setAttribute('aria-label',`${inLiveQueueNonCancel?t('在队列中查看|Show in queue|キューで表示'):t(resumeLabel)}：${itemName}`)
    }
    const noLocalResumeHint=!inLiveQueueNonCancel&&!canLocalResume
     ?hint('本设备未保存原文件续传记录（可能由其他设备或清理浏览器数据前的会话发起），此处可核实状态或取消以释放预占。|This device does not have the original file resume fingerprint (started on another device or before clearing browser storage). You can verify its status or cancel it here to release reserved space.|この端末には元のファイルの再開記録がありません（別端末またはブラウザデータ削除前の開始）。ここで状態を確認するか中止して予約容量を解放できます。')
     :null
    const verifyLabel='核实状态|Verify status|状態を確認'
    const verifyBtn=btn(verifyLabel,async()=>{
     if(signal?.aborted||state.user?.id!==uid)return
     errBox.hidden=true
     errBox.textContent=''
     lastUnconfirmedError.delete(uploadId)
     let ranFreshFetch=false
     activeVerifies++
     if(reqCtrl){fetchSeq++;abortReq();pendingRefreshAfterCancel=true}
     clearRefreshTimer()
     let res:Awaited<ReturnType<typeof verifyUploadRecord>>
     try{
      res=await verifyUploadRecord({
       id:uploadId,
       tus:!!r.tus,
       size:typeof r.size==='number'&&Number.isSafeInteger(r.size)&&r.size>=0?r.size:undefined,
       name:typeof r.name==='string'?r.name:undefined
      },signal)
     }catch(e){
      if(e instanceof DOMException&&e.name==='AbortError')return
      throw e
     }finally{
      activeVerifies--
     }
     try{
      if(signal?.aborted||state.user?.id!==uid)return
      if(res.outcome==='unconfirmed'){
       lastUnconfirmedError.set(uploadId,res.message)
       errBox.textContent=res.message
       errBox.hidden=false
       announceUploads(res.message)
       toast(res.message,true)
       return
      }
      pendingFocusKey=res.outcome==='active'?`verify:${uploadId}`:nextFocusKey
      if(activeCancels===0&&activeVerifies===0)pendingRefreshAfterCancel=false
      const refreshRes=await fetchUploads({showLoading:false})
      ranFreshFetch=true
      if(signal?.aborted||state.user?.id!==uid)return
      if(refreshRes==='failed'){
       needsOnlineRefresh=true
       const warnMsg=`${res.message} ${t('但刷新列表与空间用量失败，请点击「刷新」核实最新状态。|However, refreshing the list and space usage failed; click Refresh to verify.|ただし一覧と容量の更新に失敗しました。「更新」で最新状態を確認してください。')}`
       announceUploads(warnMsg)
       toast(warnMsg,true)
       return
      }
      announceUploads(res.message)
      toast(res.message)
     }finally{
      if(!ranFreshFetch&&activeCancels===0&&activeVerifies===0&&pendingRefreshAfterCancel&&!signal?.aborted&&state.user?.id===uid){
       pendingRefreshAfterCancel=false
       scheduleUploadsRefresh()
      }
     }
    },'outline')
    verifyBtn.dataset.uploadFocus=`verify:${uploadId}`
    verifyBtn.setAttribute('aria-label',`${t(verifyLabel)}：${itemName}`)
    let itemCard:HTMLElement|null=null
    const cancelBtn=btn(cancelLabel,()=>{
     let confirmed=false
     const d=modal(cancelTitle,h('p','wrap',cancelDetails),row(
      btn('取消|Cancel|キャンセル',()=>d.close(),'outline'),
      btn(cancelTitle,async()=>{
       errBox.hidden=true
       errBox.textContent=''
       lastUnconfirmedError.delete(uploadId)
       let ranFreshFetch=false
       activeCancels++
       if(reqCtrl){fetchSeq++;abortReq();pendingRefreshAfterCancel=true}
       clearRefreshTimer()
       let res:Awaited<ReturnType<typeof cancelUploadSession>>
       try{
        res=await cancelUploadSession({
         id:uploadId,
         tus:!!r.tus,
         size:typeof r.size==='number'&&Number.isSafeInteger(r.size)&&r.size>=0?r.size:undefined,
         name:typeof r.name==='string'?r.name:undefined,
         silent:true
        })
       }finally{
        activeCancels--
       }
       try{
        if(signal?.aborted||state.user?.id!==uid){
         if(d.open)d.close()
         return
        }
        if(res.outcome==='unconfirmed'){
         lastUnconfirmedError.set(uploadId,res.message)
         errBox.textContent=res.message
         errBox.hidden=false
         pendingRefreshAfterCancel=true
         throw Error(res.message)
        }
        const okNote=res.outcome==='completed'
         ?res.message
         :res.alreadyGone
          ?t('该未完成上传已不在服务端（此前已取消或已过期），列表与空间用量已按服务端最新状态更新。|This unfinished upload is no longer on the server (already cancelled or expired). List and space usage refreshed from server.|この未完了アップロードはサーバー上に存在しません（中止済みまたは期限切れ）。一覧と容量をサーバーの最新状態に更新しました。')
          :t('未完成上传已取消，列表与空间用量已按服务端最新状态更新。|Unfinished upload cancelled. List and space usage refreshed from server.|未完了アップロードを中止しました。一覧と容量をサーバーの最新状態に更新しました。')
        pendingFocusKey=nextFocusKey
        if(activeCancels===0&&activeVerifies===0)pendingRefreshAfterCancel=false
        const refreshRes=await fetchUploads({showLoading:false})
        ranFreshFetch=true
        if(signal?.aborted||state.user?.id!==uid){
         if(d.open)d.close()
         return
        }
        let finalNote=okNote
        let isWarnToast=false
        if(refreshRes==='failed'){
         needsOnlineRefresh=true
         isWarnToast=true
         if(itemCard?.isConnected){
          itemCard.remove()
          if(!contentHost.querySelector('[data-upload-card]')&&!contentHost.querySelector('[data-upload-sync-warn]')){
           const warnCard=card(h('p','envNotice wrap',t('服务端已确认当前操作，但刷新列表与空间用量失败；请点击上方「刷新」核实最新列表与可用额度。|Server confirmed this action, but refreshing the list and space usage failed. Click Refresh above to verify the latest list and available space.|サーバー側で処理を確認しましたが、一覧と容量の更新に失敗しました。上の「更新」から最新状態を確認してください。')))
           warnCard.dataset.uploadSyncWarn='1'
           contentHost.append(warnCard)
          }
         }
         finalNote=res.outcome==='completed'
          ?`${res.message} ${t('但刷新列表与空间用量失败，请点击「刷新」核实最新状态。|However, refreshing the list and space usage failed; click Refresh to verify.|ただし一覧と容量の更新に失敗しました。「更新」で最新状態を確認してください。')}`
          :t('服务端已确认取消该未完成上传，但刷新列表与空间用量失败；请点击「刷新」核实最新状态。|Server confirmed cancellation, but refreshing the list and space usage failed; click Refresh to verify.|サーバー側で中止を確認しましたが、一覧と容量の更新に失敗しました。「更新」で最新状態を確認してください。')
        }else if(refreshRes==='aborted'){
         finalNote=res.outcome==='completed'
          ?res.message
          :t('服务端已确认取消该未完成上传，正在同步最新列表与空间用量。|Server confirmed cancellation; syncing latest list and space usage.|サーバー側で中止を確認しました。最新の一覧と容量を同期しています。')
        }
        confirmed=true
        d.dataset.customFocus='1'
        if(d.open)d.close()
        queueMicrotask(()=>{if(!signal?.aborted&&state.user?.id===uid)toast(finalNote,isWarnToast)})
       }finally{
        if(!ranFreshFetch&&activeCancels===0&&activeVerifies===0&&pendingRefreshAfterCancel&&!signal?.aborted&&state.user?.id===uid){
         pendingRefreshAfterCancel=false
         scheduleUploadsRefresh()
        }
       }
      },'danger')
     ))
     openCancelDialogs.add(d)
     d.addEventListener('close',()=>{
      openCancelDialogs.delete(d)
      if(signal?.aborted||state.user?.id!==uid||document.querySelector('dialog[open]'))return
      if(confirmed){
       focusUploadTarget(nextFocusKey,refreshBtn)
      }else if(!cancelBtn.isConnected){
       focusUploadTarget(`cancel:${uploadId}`,refreshBtn)
      }
     },{once:true})
    },'danger')
    cancelBtn.dataset.uploadFocus=`cancel:${uploadId}`
    cancelBtn.setAttribute('aria-label',`${t(cancelLabel)}：${itemName}`)
    const ops=pendingCancel?row(cancelBtn,verifyBtn,resumeBtn):row(resumeBtn,verifyBtn,cancelBtn)
    itemCard=card(
     row(h('strong','wrap',itemName),liveTag,pendingTag,pctTag),
     pendingNotice,
     noLocalResumeHint,
     meta,
     errBox,
     ops
    )
    itemCard.dataset.uploadCard=uploadId
    return itemCard
   })
   mountedOnce=true
   contentHost.replaceChildren(summaryCard,...(unconfirmedBanner?[unconfirmedBanner]:[]),...cards)
   restoreUploadsFocus()
   if(spaceData&&!spaceFresh)scheduleUploadsRefresh()
   if(opts?.manual){
    const m=manualRefreshMessage()
    announceUploads(m.msg)
    toast(m.msg,m.bad)
   }
   return 'ok'
  }catch(e){
   if(signal?.aborted||ctrl.signal.aborted||state.user?.id!==uid||mySeq!==fetchSeq)return 'aborted'
   if(e instanceof DOMException&&e.name==='AbortError')return 'aborted'
   if(!(e instanceof ApiError&&e.status===401))needsOnlineRefresh=true
   if(!mountedOnce){
    const errEl=h('div','error',message(e))
    errEl.setAttribute('role','alert')
    const retryBtn=btn(retry,()=>{pendingFocusKey='refresh';void fetchUploads({showLoading:true,manual:true})},'outline')
    contentHost.replaceChildren(errEl,retryBtn)
    const shouldFocus=Boolean(pendingFocusKey)&&canRestoreFocusHere()
    pendingFocusKey=null
    if(shouldFocus)retryBtn.focus({preventScroll:true})
   }else if(opts?.notifyError){
    toast(message(e),true)
   }
   return 'failed'
  }finally{
   if(reqCtrl===ctrl)reqCtrl=null
  }
 }
 const scheduleUploadsRefresh=()=>{
  if(signal?.aborted||state.user?.id!==uid)return
  if(activeCancels>0||activeVerifies>0||reconcilingInFetch){pendingRefreshAfterCancel=true;return}
  if(typeof navigator!=='undefined'&&navigator.onLine===false){
   needsOnlineRefresh=true
   if(mountedOnce&&reqCtrl){fetchSeq++;abortReq()}
   return
  }
  if(reqCtrl){fetchSeq++;abortReq()}
  if(refreshTimer)return
  refreshTimer=window.setTimeout(()=>{
   refreshTimer=0
   if(activeCancels>0||activeVerifies>0||reconcilingInFetch){pendingRefreshAfterCancel=true;return}
   void fetchUploads({showLoading:false})
  },120)
 }
 const onUploadsChange=(ev:Event)=>{
  const d=(ev as CustomEvent<{uid?:string;used?:number;source?:string}>).detail
  if(d?.uid&&(d.uid!==uid||state.user?.id!==uid))return
  if(typeof d?.used==='number'||d?.source==='uploads')return
  if(reconcilingInFetch)return
  if(activeCancels>0||activeVerifies>0){pendingRefreshAfterCancel=true;return}
  scheduleUploadsRefresh()
 }
 window.addEventListener('fileschanged',onUploadsChange,{signal})
 window.addEventListener('spacechanged',onUploadsChange,{signal})
 window.addEventListener('uploadstatechanged',onUploadsChange,{signal})
 window.addEventListener('offline',()=>{
  needsOnlineRefresh=true
  if(mountedOnce&&(reqCtrl||refreshTimer)&&activeCancels===0&&activeVerifies===0&&!reconcilingInFetch){fetchSeq++;clearRefreshTimer();abortReq()}
 },{signal})
 window.addEventListener('pagehide',ev=>{
  if(!ev.persisted||signal?.aborted)return
  if((reqCtrl||refreshTimer)&&activeCancels===0&&activeVerifies===0){fetchSeq++;clearRefreshTimer();abortReq();needsOnlineRefresh=true}
 },{signal})
 window.addEventListener('pageshow',ev=>{
  if(!ev.persisted||signal?.aborted||state.user?.id!==uid)return
  if(activeCancels>0||activeVerifies>0){pendingRefreshAfterCancel=true;needsOnlineRefresh=true;return}
  if(typeof navigator!=='undefined'&&navigator.onLine===false){needsOnlineRefresh=true;return}
  needsOnlineRefresh=false
  scheduleUploadsRefresh()
 },{signal})
 window.addEventListener('online',()=>{
  if(signal?.aborted||state.user?.id!==uid)return
  if(activeCancels>0||activeVerifies>0){pendingRefreshAfterCancel=true;needsOnlineRefresh=true;return}
  if(typeof navigator!=='undefined'&&navigator.onLine===false)return
  if(!needsOnlineRefresh&&mountedOnce)return
  needsOnlineRefresh=false
  scheduleUploadsRefresh()
 },{signal})
 document.addEventListener('visibilitychange',()=>{
  if(document.hidden||signal?.aborted||state.user?.id!==uid)return
  if(activeCancels>0||activeVerifies>0){pendingRefreshAfterCancel=true;needsOnlineRefresh=true;return}
  if(typeof navigator!=='undefined'&&navigator.onLine===false)return
  if(!needsOnlineRefresh&&mountedOnce)return
  needsOnlineRefresh=false
  scheduleUploadsRefresh()
 },{signal})
 void fetchUploads({showLoading:true})
 return box
}
function storageNotice(user:User,nextHeading:HTMLElement,signal?:AbortSignal){
 // A language change can leave this settings view mounted to protect an unsaved draft.
 const readLang=normalizeLangCode(lang()),loading=t('加载中…|Loading…|読み込み中…')
 const summary=h('p','wrap'),status=h('p','error wrap')
 const retryLabel=t(retry),retryBtn=btn(retryLabel,()=>void read())
 const section=card(title('存储|Storage|ストレージ'),summary,status,retryBtn)
 section.lang=readLang
 section.hidden=true
 status.role='status'
 const current=()=>!signal?.aborted&&section.isConnected&&state.user?.id===user.id
 async function read(){
  if(!current()||retryBtn.getAttribute('aria-disabled')==='true')return
  // Keep the retry button mounted and focusable until the result is known.
  retryBtn.setAttribute('aria-disabled','true')
  retryBtn.textContent=loading
  const data=await api('/pages/privacy','GET',undefined,signal).catch(()=>null)
  if(!current())return
  const {text,warning}=remoteStorageDisclosure(data?.services?.remoteStorageTypes,readLang)
  const moveFocus=!warning&&section.contains(document.activeElement)&&!document.querySelector('dialog[open]')
  section.hidden=!text&&!warning
  summary.hidden=!text
  summary.textContent=text
  status.textContent=warning
  retryBtn.hidden=!warning
  retryBtn.removeAttribute('aria-disabled')
  retryBtn.textContent=retryLabel
  if(moveFocus){
   const target=text?summary:nextHeading
   target.tabIndex=-1
   target.focus({preventScroll:true})
  }
 }
 requestAnimationFrame(()=>void read())
 return section
}

export function account(page:string,signal?:AbortSignal){
 if(page!=='settings')pendingSettingsFocus=null
 if(page==='devices'||page==='connections')return lazyMount(async ()=>(await lazyChunk(()=>import('./access'))).connections(page,signal),signal)
 const box=div(),user=state.user!
 if(page==='verify')return verifyEmailView(user,signal)
 if(page==='notifications')return notificationsView(user,signal)
 if(page==='space')return spaceView(user,signal)
 if(page==='uploads')return uploadsView(user,signal)
 if(page==='settings'){
 const settingsActive=()=>!signal?.aborted&&box.isConnected&&state.user?.id===user.id
 const sessions=div(),sessionsGeo=div()
 const sessionsLive=h('span','srOnly')
 sessionsLive.setAttribute('aria-live','polite')
 const kickOthersBtn=btn('退出其他设备|Sign out other devices|他の端末からログアウト',()=>kick('others',t('确定让其他所有已登录设备立即下线？当前设备会话将保持登录。|Sign out all other devices immediately? Your current session will remain signed in.|現在の端末を除くすべてのログイン済み端末を即時ログアウトしますか？現在のセッションは維持されます。')),'outline')
 kickOthersBtn.dataset.settingsFocus='sessions-others'
 let sessionsSeq=0
 let sessionsCtrl:AbortController|null=null
 signal?.addEventListener('abort',()=>{sessionsSeq++;sessionsCtrl?.abort();sessionsCtrl=null},{once:true})
 const refreshSessions=(manual=false)=>{
  if(!settingsActive()||!sessions.isConnected)return
  const seq=++sessionsSeq
  sessionsCtrl?.abort()
  const ctrl=new AbortController()
  sessionsCtrl=ctrl
  void load(sessions,async()=>{
   if(!settingsActive())return []
   const r=await api('/sessions','GET',undefined,ctrl.signal)
   if(!settingsActive()||!sessions.isConnected||ctrl.signal.aborted||seq!==sessionsSeq)return []
   const geoAvail=Boolean(r?.geoStatus?.available===true)
   sessionsGeo.replaceChildren(
    row(
     geoAvail
      ?h('span','stateTag poolTag','✓ '+t('已接入离线地区库|Offline GeoIP active|オフライン地域DB有効'))
      :h('span','stateTag unknown poolTag','? '+t('离线地区库：未配置（如实显示未知）|Offline region lookup: not configured (shown as Unknown)|オフライン地域DB：未設定（不明表示）'))
    ),
    hint(geoAvail
     ?'设备大致地区由服务器离线 IP 库推算，不访问外部定位服务。|Approximate session region is derived from the server offline IP database without external lookups.|端末のおおよその地域はサーバー内のオフラインIPデータベースで算出され、外部サービスへ送信しません。'
     :'当前尚未接入离线 IP 地区库，绝不联网查询外部定位服务、不编造归属地，也不额外记录登录 IP 明细；各会话地区均如实显示为「未知」。|No offline IP region database is configured yet. External geo lookups, fabricated locations, and extra login IP logging are strictly avoided; session region is shown as Unknown.|オフラインIP地域データベースは未導入のため、外部API参照・推測表示・追加IP記録は行いません。各セッションの地域は「不明」と表示されます。')
   )
   const items:Data[]=Array.isArray(r?.items)?r.items:[]
   const otherCount=items.filter(s=>!s.current).length
   const wasOnKickOthers=document.activeElement===kickOthersBtn
   kickOthersBtn.disabled=otherCount===0
   kickOthersBtn.setAttribute('aria-disabled',String(otherCount===0))
   if(wasOnKickOthers&&otherCount===0&&!signal?.aborted&&!document.querySelector('dialog[open]')&&sessionsRefreshBtn.isConnected){
    sessionsRefreshBtn.focus({preventScroll:true})
   }
   if(manual){
    const msg=t('登录设备列表已更新|Active sessions refreshed|ログイン端末一覧を更新しました')
    sessionsLive.textContent=''
    queueMicrotask(()=>{if(!signal?.aborted&&!ctrl.signal.aborted&&seq===sessionsSeq)sessionsLive.textContent=msg})
    toast(msg)
   }
   const signOutDevice='下线此设备|Sign out device|この端末をログアウト'
   return items.map(s=>{
    const devDesc=[String(s.agent||'').trim(),s.lastSeen?date(String(s.lastSeen)):''].filter(Boolean).join(' · ')||String(s.id||'')
    let kickBtn:HTMLButtonElement|null=null
    if(!s.current){
     kickBtn=btn(signOutDevice,()=>kick(id(s.id),`${devDesc} · ${t('确定结束该设备的登录会话？|End the sign-in session on this device?|この端末のログインセッションを終了しますか？')}`),'danger')
     kickBtn.setAttribute('aria-label',`${t(signOutDevice)}：${devDesc}`)
    }
    return card(facts(s),kickBtn)
   })
  },ctrl.signal)
 }
 const sessionsRefreshBtn=btn('刷新|Refresh|更新',()=>refreshSessions(true),'outline')
 sessionsRefreshBtn.dataset.settingsFocus='sessions-refresh'
 sessionsRefreshBtn.setAttribute('aria-label',t('刷新登录设备列表|Refresh active sessions|ログイン端末一覧を更新'))
 const kick=(key:string,details:string)=>ask(session,details,async()=>{
  await del('/sessions/'+key)
 },()=>{
  if(signal?.aborted||state.user?.id!==user.id)return
  pendingSettingsFocus=key==='others'?'sessions-refresh':'sessions-others'
  state.refresh()
  queueMicrotask(()=>toast(t(key==='others'?'已让其他登录设备下线，当前会话保持登录。|All other devices were signed out; your current session remains active.|他の端末をすべてログアウトしました（現在のセッションは維持されています）。':'已结束所选设备会话。|Selected device session ended.|選択した端末のセッションを終了しました。')))
 })
 // lazyMount attaches the settings view after account() returns. An earlier refresh wins.
 requestAnimationFrame(()=>{if(sessionsSeq===0)refreshSessions()})
 let pendingServerUser:User|null=null
 let avatarBeforeSave={hasAvatar:Boolean(user.hasAvatar),avatarUrl:String(user.avatarUrl||'')}
 const syncMeAvatar=async(reqSignal:AbortSignal)=>{
  const fresh=await api<User>('/me','GET',undefined,reqSignal)
  if(reqSignal.aborted||signal?.aborted||state.user?.id!==user.id)return
  if(!fresh||typeof fresh!=='object'||fresh.id!==user.id)throw new TypeError('invalid profile response')
  pendingServerUser=null
  Object.assign(user,fresh)
  avatarBeforeSave={hasAvatar:Boolean(fresh.hasAvatar),avatarUrl:String(fresh.avatarUrl||'')}
  state.refresh()
 }
 const verifyAvatarSave=async(reqSignal:AbortSignal):Promise<CropVerifyResult>=>{
  const fresh=await api<User>('/me','GET',undefined,reqSignal)
  if(reqSignal.aborted||signal?.aborted)return
  if(state.user?.id!==user.id)throw Error(t('当前账号状态已变更，请重新登录后再试|Account session changed. Sign in again and retry.|アカウント状態が変更されました。再ログインしてやり直してください。'))
  if(!fresh||typeof fresh!=='object'||fresh.id!==user.id)throw new TypeError('invalid profile response')
  const freshHas=Boolean(fresh.hasAvatar)
  const freshRawUrl=String(fresh.avatarUrl||'')
  const freshSafeUrl=freshHas?(safeAssetURL(fresh.avatarUrl,'/api/v1/users/')||safeAssetURL(fresh.avatarUrl,'/api/v1/me/avatar')):''
  const sameAsBefore=freshHas===avatarBeforeSave.hasAvatar&&freshRawUrl===avatarBeforeSave.avatarUrl
  const serverDiffersFromPage=freshHas!==Boolean(user.hasAvatar)||freshRawUrl!==String(user.avatarUrl||'')
  pendingServerUser=fresh
  const fallbackPreview=userAvatar({displayName:fresh.displayName,username:fresh.username,avatarUrl:''},'avatarLg')
  const previewAlt=t('服务端当前头像|Current avatar on server|サーバー上の現在のアバター')
  if(sameAsBefore){
   return {
    status:'unchanged',
    serverDiffersFromPage,
    hasImage:freshHas&&!!freshSafeUrl,
    previewUrl:freshSafeUrl||undefined,
    fallbackPreview,
    previewAlt,
    summary:t('截至本次核实，服务端仍显示先前头像；但若上次提交仍在服务端处理中，稍后仍可能生效。当前裁剪已保留：建议稍等片刻再次点击「刷新核实状态」，或确认需要后点击「使用当前裁剪重新保存」。|As of this check, the server still shows the previous avatar, though an in-flight upload may still finish shortly. Your current crop is preserved: wait a moment and click Refresh to verify again, or click Save current crop again to retry.|この確認時点ではサーバー上は元のアバターのままですが、先の送信がサーバー側で処理中の場合は後から反映されることがあります。現在のトリミングは保持されているため、少し待ってから再度「状態を更新して確認」するか、必要に応じて「現在のトリミングで再保存」を押してください。')
   }
  }
  if(freshHas&&freshSafeUrl){
   return {
    status:'changed',
    serverDiffersFromPage:true,
    hasImage:true,
    previewUrl:freshSafeUrl,
    fallbackPreview,
    previewAlt,
    summary:t('服务端当前头像已变更，但现有接口无法确切区分是否来自本次提交（也可能是同账号其他标签页或设备刚做的更新）。当前裁剪已保留：请核对服务端预览，若已符合预期可点击「采用服务端当前图像」（不重复提交）；若需使用当前裁剪覆盖，请点击「使用当前裁剪重新保存」。|The avatar on the server has changed, but existing server fields cannot prove whether it came from this submission or from another tab/device on the same account. Your current crop is preserved: inspect the server preview, click Use current server image to keep it without re-submitting, or click Save current crop again to overwrite.|サーバー上のアバターが変更されていますが、現在のAPI項目だけでは今回の送信による変更か、同一アカウントの別タブ・別端末による更新かを特定できません。現在のトリミングは保持されています。サーバープレビューを確認し、問題なければ「サーバーの現在の画像を使う」（再送信なし）、現在のトリミングで上書きする場合は「現在のトリミングで再保存」を選んでください。')
   }
  }
  return {
   status:'changed',
   serverDiffersFromPage:true,
   hasImage:false,
   fallbackPreview,
   previewAlt:t('服务端当前头像（默认首字母）|Current avatar on server (default initial)|サーバー上の現在のアバター（既定の頭文字）'),
   summary:t('截至本次核实，服务端头像已变为默认首字母头像（可能由其他标签页或管理员清除；若先前提交仍在处理中，稍后仍可能生效）。当前裁剪已保留：您可再次点击「刷新核实状态」、点击「使用当前裁剪重新保存」，或点击「采用服务端当前图像」关闭。|As of this check, the server shows the default initial-letter avatar (it may have been cleared in another tab or by an administrator, or an earlier upload may still be finishing). Your current crop is preserved: you can Refresh to verify again, Save current crop again, or Use current server image to close.|この確認時点ではサーバー上のアバターは既定の頭文字に戻っています（別タブや管理者による削除、または先の送信が処理中の可能性があります）。現在のトリミングは保持されているため、再度「状態を更新して確認」、「現在のトリミングで再保存」、または「サーバーの現在の画像を使う」を選択できます。')
  }
 }
 const uploadAvatarBtn=h('button','outline',t(user.hasAvatar?'更换头像|Change avatar|アバターを変更':'上传头像|Upload avatar|アバターをアップロード'))
 uploadAvatarBtn.type='button'
 const avatarInput=attachImageCropPicker({
  trigger:uploadAvatarBtn,
  triggerKey:'personal-avatar',
  title:'裁剪个人头像|Crop personal avatar|アバターをトリミング',
  circular:true,
  signal,
  onConfirm:async(blob,reqSignal)=>{
   const baseUser=pendingServerUser||user
   avatarBeforeSave={hasAvatar:Boolean(baseUser.hasAvatar),avatarUrl:String(baseUser.avatarUrl||'')}
   const body=new FormData()
   body.append('file',blob,'avatar.png')
   const r=await response('/me/avatar','PUT',body,{},reqSignal)
   const updated=await r.json()
   if(reqSignal.aborted||signal?.aborted)return
   if(state.user?.id!==user.id)throw Error(t('当前账号状态已变更，请重新登录后再试|Account session changed. Sign in again and retry.|アカウント状態が変更されました。再ログインしてやり直してください。'))
   if(!updated||typeof updated!=='object'||updated.id!==user.id||updated.hasAvatar!==true||typeof updated.avatarUrl!=='string'||!updated.avatarUrl){
    throw new TypeError('invalid avatar response')
   }
   pendingServerUser=null
   Object.assign(user,updated)
   avatarBeforeSave={hasAvatar:true,avatarUrl:String(updated.avatarUrl)}
  },
  onSaved:outcome=>{
   if((outcome==='kept_server'||outcome==='closed_synced')&&pendingServerUser&&state.user?.id===user.id){
    Object.assign(user,pendingServerUser)
    pendingServerUser=null
   }
   pendingSettingsFocus='avatar-upload'
   state.refresh()
   if(outcome==='kept_server')toast(t('已同步并保留服务端当前头像（未重复提交）。|Synced and kept the current avatar on the server (nothing was re-submitted).|サーバー上の現在のアバターを同期して保持しました（再送信していません）。'))
   else if(outcome==='closed_synced')toast(t('已关闭裁剪弹窗，并同步显示服务端当前头像（未再次提交）。|Closed the crop dialog and synced the current avatar from the server (nothing was re-submitted).|トリミングを閉じ、サーバー上の現在のアバターを同期しました（再送信していません）。'))
   else toast(t('头像已保存|Avatar saved|アバターを保存しました'))
  },
  onVerify:verifyAvatarSave
 })
 uploadAvatarBtn.dataset.settingsFocus='avatar-upload'
 const avatarOps=h('div','row assetActions',uploadAvatarBtn)
 if(user.hasAvatar){
  avatarOps.append(btn('移除头像|Remove avatar|アバターを削除',()=>confirmAssetAction({
   label:'移除头像|Remove avatar|アバターを削除',
   details:t('移除后将恢复默认首字母头像。|Removing restores your initial-letter avatar.|削除すると頭文字アバターに戻ります。'),
   confirmCls:'danger',
   signal,
   action:async reqSignal=>{
    await api('/me/avatar','DELETE',undefined,reqSignal)
    if(reqSignal.aborted||signal?.aborted)return
    user.hasAvatar=false
    user.avatarUrl=''
   },
   onDone:()=>{pendingSettingsFocus='avatar-upload';return refresh()},
   onVerify:syncMeAvatar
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
 const policyRequired=Boolean(user.totpRequired)
 const totpStatusBadge=h('span','stateTag'+(user.totp?'':policyRequired?' bad':' warn'),t(
  user.totp
   ?(policyRequired?'✓ 已开启（站点要求保持开启）|✓ Enabled (required by site)|✓ 有効（サイト規定により必須）':'✓ 已开启|✓ Enabled|✓ 有効')
   :(policyRequired?'! 未开启（站点已要求普通用户开启）|! Not enabled (required for standard users)|! 未設定（一般ユーザーは必須）':'○ 未开启|○ Not enabled|○ 無効')
 ))
 const totpPolicyNotice=policyRequired
  ?(!user.totp
   ?h('p','envNotice wrap',t('站点管理员已要求普通用户开启二次验证。当前已登录会话仍可继续使用，但下次登录时须先完成验证器绑定；建议现在即绑定验证器并妥善保存一次性恢复码。|Site policy requires standard users to enable two-step verification. Your current session can continue, but your next sign-in will require completing setup first. We recommend binding an authenticator and saving recovery codes now.|一般ユーザーには二段階認証が必須です。現在のセッションはそのまま利用できますが、次回ログイン時は先に設定が必要になります。今のうちに認証アプリを登録し、復旧コードを保存してください。'))
   :hint('当前站点已开启「普通用户强制开启二次验证」，本人无法自助关闭；如需更换设备请使用「更换验证器」，验证器丢失请联系管理员重置。|Standard-user mandatory two-step verification is enabled, so you cannot disable it here. Use Switch authenticator to change devices, or contact an administrator if you lost access.|一般ユーザー二段階認証の必須化が有効なため、自身では無効化できません。端末変更には「認証アプリを変更」を利用し、紛失時は管理者へご連絡ください。'))
  :null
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
 const disableLockedBtn=btn('关闭验证（站点要求保持开启）|Disable (required by site)|無効化（サイト規定により不可）',()=>{},'outline')
 disableLockedBtn.disabled=true
 disableLockedBtn.setAttribute('aria-disabled','true')
 const reauthBtn:HTMLButtonElement=btn(reauthLabel,()=>reauth(reauthBtn),'outline')
 reauthBtn.dataset.settingsFocus='totp-reauth'
 const rotateBtn:HTMLButtonElement|null=user.totp?btn('更换验证器|Switch authenticator|認証アプリを変更',()=>rotateAuthenticator(user,signal,rotateBtn),'outline'):null
 if(rotateBtn)rotateBtn.dataset.settingsFocus='totp-rotate'
 const regenBtn:HTMLButtonElement|null=user.totp?btn('重新生成恢复码|Regenerate recovery codes|復旧コードを再生成',()=>confirmRegenerateRecoveryCodes(user,signal,regenBtn),'outline'):null
 if(regenBtn)regenBtn.dataset.settingsFocus='totp-recovery'
 const disableBtn:HTMLButtonElement|null=user.totp&&!policyRequired?btn('关闭验证|Disable|無効化',()=>confirmDisableTotp(user,signal,disableBtn),'danger'):null
 if(disableBtn)disableBtn.dataset.settingsFocus='totp-disable'
 const enableBtn:HTMLButtonElement|null=!user.totp?btn(policyRequired?'立即开启二次验证|Enable two-step verification|今すぐ二段階認証を有効化':'开启验证|Enable|有効化',()=>enroll(signal,undefined,enableBtn),'primary'):null
 if(enableBtn)enableBtn.dataset.settingsFocus='totp-enable'
 const totpButtons=h('div','row totpActions',
  reauthBtn,
  rotateBtn,
  regenBtn,
  user.totp?(policyRequired?disableLockedBtn:disableBtn):enableBtn
 )
 const passwordBlock:Child=user.hasPassword===false
  ?(!user.email
   ?div(
    h('p','envNotice wrap',t('当前账号尚未设置本地密码，且未绑定邮箱。请先添加并验证邮箱，再设置本地密码（设置后可使用邮箱 + 密码登录）；若站点未开启邮件服务，请联系管理员在后台设置邮箱并签发一次性设密链接。|This account has no local password or email yet. Add and verify an email address first before setting a local password (so you can sign in with email and password). If email service is disabled, ask an administrator to set your email and issue a one-time setup link.|ローカルパスワードとメールアドレスが未設定です。先にメールアドレスを追加・確認してからローカルパスワードを設定してください（メールサービスが無効な場合は管理者へ依頼してください）。')),
    row(btn('添加 / 验证邮箱|Add / verify email|メールを追加・確認',()=>{saveVerifyReturn('settings');go('verify')},'primary'))
   )
   :(()=>{
    const newPwEl=input('newPassword','password');newPwEl.autocomplete='new-password'
    const confirmPwEl=input('confirmPassword','password');confirmPwEl.autocomplete='new-password'
    const meterEl=attachPasswordMeter(newPwEl,{confirmInput:confirmPwEl,getRefs:()=>[user.username,user.displayName||'',user.email||'']})
    const setPwForm:HTMLFormElement=topErrorForm('设置本地密码|Set local password|ローカルパスワードを設定',async v=>{
     if(v.newPassword!==v.confirmPassword)throw Error(t('两次输入的新密码不一致|New passwords do not match|新しいパスワードが一致しません'))
     await notifSync.withSessionRotation(()=>post('/me/password',{newPassword:v.newPassword}))
     if(signal?.aborted||state.user?.id!==user.id)return
     setPwForm.reset()
     user.hasPassword=true
     pendingSettingsFocus='totp-reauth'
     toast(t('本地密码已设置，现在可使用邮箱和密码登录；其他登录设备已全部下线。|Local password set. You can now sign in with email and password; all other devices were signed out.|ローカルパスワードを設定しました。メールとパスワードでログインでき、他の端末はすべてログアウトしました。'))
     await refresh()
    },field('新密码|New password|新しいパスワード',newPwEl,true),meterEl,field('确认新密码|Confirm new password|新しいパスワード（確認）',confirmPwEl,true))
    return div(
     hint('当前账号尚未设置本地密码。完成 10 分钟内近期身份验证后即可为账号设置密码，设置后可使用邮箱 + 密码登录，当前会话保留、其他设备会全部下线。|This account does not have a local password yet. With recent authentication (within 10 minutes), you can set a password to sign in with email and password; your current session is kept and other devices are signed out.|ローカルパスワードは未設定です。10分以内の本人確認が有効な状態でパスワードを設定するとメール＋パスワードでログイン可能になり、現在のセッション以外はログアウトされます。'),
     setPwForm
    )
   })())
  :(()=>{
   const newPwEl=input('newPassword','password');newPwEl.autocomplete='new-password'
   const confirmPwEl=input('confirmPassword','password');confirmPwEl.autocomplete='new-password'
   const meterEl=attachPasswordMeter(newPwEl,{confirmInput:confirmPwEl,getRefs:()=>[user.username,user.displayName||'',user.email||'']})
   const pwForm:HTMLFormElement=topErrorForm('修改密码|Change password|パスワード変更',async v=>{
    if(v.newPassword!==v.confirmPassword)throw Error(t('两次输入的新密码不一致|New passwords do not match|新しいパスワードが一致しません'))
    if(v.newPassword===v.password)throw Error(t('新密码不能与当前密码相同|New password must differ from current password|新しいパスワードは現在のパスワードと異なるものを指定してください'))
    await notifSync.withSessionRotation(()=>post('/me/password',{password:v.password,newPassword:v.newPassword}))
    if(signal?.aborted||state.user?.id!==user.id)return
    pwForm.reset()
    pendingSettingsFocus='totp-reauth'
    toast(t('密码已修改，当前会话已刷新并保留，其他登录设备已全部下线。|Password changed. Your current session was refreshed and kept; all other devices were signed out.|パスワードを変更しました。現在のセッションは更新して維持され、他の端末はすべてログアウトしました。'))
    await refresh()
   },password(),field('新密码|New password|新しいパスワード',newPwEl,true),meterEl,field('确认新密码|Confirm new password|新しいパスワード（確認）',confirmPwEl,true))
   return div(
    hint('修改密码后，当前会话将换发新凭证并保持登录，其他设备的会话会全部下线。|Changing your password rotates your current session and signs out all other devices.|パスワード変更後、現在のセッションは新しい認証情報で維持され、他の端末はすべてログアウトします。'),
    pwForm
   )
  })()
 const displayNameEl=input('displayName','text',user.displayName||user.username)
 displayNameEl.autocomplete='name'
 displayNameEl.placeholder=t('1–40 字符|1–40 chars|1〜40文字')
 const detectedTz=(()=>{try{return Intl.DateTimeFormat().resolvedOptions().timeZone||''}catch{return ''}})()
 const savedTz=typeof user.preferences?.timezone==='string'&&user.preferences.timezone?user.preferences.timezone:'auto'
 const tzSel=h('select')
 tzSel.name='timezone'
 tzSel.dataset.settingsFocus='profile-tz'
 tzSel.setAttribute('aria-label',t('时区|Timezone|タイムゾーン'))
 tzSel.add(new Option(detectedTz
  ?t(`自动（跟随浏览器：${detectedTz}）|Auto (browser: ${detectedTz})|自動（ブラウザ：${detectedTz}）`)
  :t('自动（跟随浏览器）|Auto (follow browser)|自動（ブラウザに従う）'),'auto'))
 const commonTzs=['UTC','Asia/Shanghai','Asia/Tokyo','Asia/Hong_Kong','Asia/Taipei','Asia/Singapore','Asia/Seoul','Asia/Bangkok','Asia/Kolkata','Asia/Dubai','Europe/London','Europe/Paris','Europe/Berlin','Europe/Moscow','America/New_York','America/Chicago','America/Denver','America/Los_Angeles','America/Toronto','America/Sao_Paulo','Australia/Sydney','Pacific/Auckland']
 const tzSet=new Set(commonTzs)
 if(detectedTz&&!tzSet.has(detectedTz)){commonTzs.unshift(detectedTz);tzSet.add(detectedTz)}
 if(savedTz!=='auto'&&!tzSet.has(savedTz)){commonTzs.unshift(savedTz);tzSet.add(savedTz)}
 for(const tz of commonTzs)tzSel.add(new Option(tz,tz))
 tzSel.value=savedTz
 const termsConsentEl=h('span','wrap',formatTermsConsent(user))
 let curTz=savedTz
 tzSel.onchange=async()=>{
  const nextTz=tzSel.value||'auto'
  const prevTz=curTz
  tzSel.disabled=true
  try{
   const updated=await patch('/me',{preferences:{timezone:nextTz}})
   if(signal?.aborted||state.user?.id!==user.id)return
   if(updated&&typeof updated==='object')Object.assign(user,updated)
   else user.preferences={...(user.preferences||{}),timezone:nextTz}
   curTz=nextTz
   termsConsentEl.textContent=formatTermsConsent(user)
   refreshSessions(false)
   toast(t('已保存时区偏好|Timezone preference saved|タイムゾーン設定を保存しました'))
  }catch(e){
   if(signal?.aborted||state.user?.id!==user.id)return
   tzSel.value=prevTz
   fail(e)
  }finally{
   tzSel.disabled=false
   if(!signal?.aborted&&tzSel.isConnected&&!document.querySelector('dialog[open]')&&(!document.activeElement||document.activeElement===document.body||!document.activeElement.isConnected)){
    tzSel.focus({preventScroll:true})
   }
  }
 }
 const notifPrefLive=h('span','srOnly')
 notifPrefLive.setAttribute('aria-live','polite')
 const buildNotifToggle=(prefKey:'notifShare'|'notifLink'|'notifAdmin',label:string,desc:string)=>{
  const cb=input(prefKey,'checkbox',user.preferences?.[prefKey]!==false)
  const descEl=h('small','muted wrap',t(desc))
  const descId=`notif-pref-${prefKey}`
  descEl.id=descId
  cb.setAttribute('aria-describedby',descId)
  cb.onchange=async()=>{
   const nextVal=cb.checked
   const prevVal=user.preferences?.[prefKey]
   cb.disabled=true
   try{
    const updated=await patch('/me',{preferences:{[prefKey]:nextVal}})
    if(signal?.aborted||state.user?.id!==user.id)return
    if(updated&&typeof updated==='object')Object.assign(user,updated)
    else user.preferences={...(user.preferences||{}),[prefKey]:nextVal}
    const statusTxt=`${t(label)}：${t(nextVal?'已开启|Enabled|有効':'已关闭|Disabled|無効')}`
    notifPrefLive.textContent=''
    queueMicrotask(()=>{if(!signal?.aborted&&cb.isConnected)notifPrefLive.textContent=statusTxt})
    toast(statusTxt)
   }catch(e){
    if(signal?.aborted||state.user?.id!==user.id)return
    cb.checked=prevVal!==false
    fail(e)
   }finally{
    cb.disabled=false
    if(!signal?.aborted&&cb.isConnected&&!document.querySelector('dialog[open]')&&(!document.activeElement||document.activeElement===document.body||!document.activeElement.isConnected)){
     cb.focus({preventScroll:true})
    }
   }
  }
  return h('div','stack',field(label,cb),descEl)
 }
 const secNotifCb=input('notifSecurity','checkbox',true)
 secNotifCb.disabled=true
 secNotifCb.setAttribute('aria-describedby','notif-pref-security')
 const secNotifDesc=h('small','muted wrap',t('包含新设备登录、密码/邮箱/二次验证变更、登录与分享密码锁定、灾备与存储异常等安全告警，始终开启且不可关闭。|Includes new-device sign-ins, password/email/2FA changes, sign-in & share-password lockouts, and disaster-recovery alerts. Always enabled and cannot be turned off.|新端末ログイン・パスワード／メール／二段階認証変更・ログイン／共有パスワードロック・災害復旧アラートを含みます。常時オンで無効化できません。'))
 secNotifDesc.id='notif-pref-security'
 const notifCardKids:Child[]=[
  title('站内通知偏好|In-app notifications|サイト内通知設定'),
  hint('控制通知中心接收的站内通知分类；网站公告仅显示在顶部横幅且不受此处影响（邮件通知分类开关未在本版提供）。|Controls which in-app notification categories appear in Notifications; site announcements appear in the top banner separately.|通知センターで受け取るカテゴリを設定します（サイトお知らせは上部バナーに表示されます）。'),
  notifPrefLive,
  h('div','stack',row(field('账号安全与重要告警|Account security & critical alerts|セキュリティと重要アラート',secNotifCb),h('span','stateTag',t('始终开启|Always on|常時オン'))),secNotifDesc),
  buildNotifToggle('notifShare','站内共享动态|In-site sharing activity|サイト内共有の動き','他人向您共享文件夹或成员退出共享时的站内提醒。|In-app notices when someone shares a folder with you or leaves a shared folder.|フォルダが共有された時やメンバーが退出した時の通知。'),
  buildNotifToggle('notifLink','分享链接提醒|Share link reminders|共有リンクのお知らせ','分享链接即将到期或因全站规则收紧同步缩短有效期时的提醒（分享密码锁定属于安全类，始终开启）。|Reminders when a share link nears expiry or is shortened by site policy (share-password lockouts are security alerts and always stay on).|共有リンクの期限間近やサイト規則による短縮のお知らせ（パスワードロック通知はセキュリティ扱いのため常時オン）。'),
  ...(user.role==='admin'||user.role==='superadmin'
   ?[buildNotifToggle('notifAdmin','后台待审核与运维任务|Admin reviews & operational notices|管理審査・運用タスク','新用户注册待审核、后台任务完成及站点页面内置正文更新提示（灾备与安全告警始终开启）。|Notices for pending registrations, operational jobs, and standard legal-page updates (disaster-recovery and security alerts always stay on).|登録承認待ち・運用タスク完了・規約標準文面の更新通知（災害復旧やセキュリティ警告は常時オン）。')]
   :[])
 ]
 let displayNameDirty=false
 let displayNameRev=0
 displayNameEl.dataset.settingsFocus='profile-display-name'
 const syncDisplayNameDraft=()=>{displayNameRev++;displayNameDirty=displayNameEl.value!==String(user.displayName||'');syncUnsavedBeforeUnload()}
 displayNameEl.addEventListener('input',syncDisplayNameDraft)
 displayNameEl.addEventListener('compositionend',syncDisplayNameDraft)
 registerUnsavedGuard(()=>displayNameDirty,signal)
 const securityHeading=title(security)
 box.append(card(appearance(),customSchemeFallbackNotice(),field('时区（IANA，跨设备同步）|Timezone (IANA, synced across devices)|タイムゾーン（IANA・端末間で同期）',tzSel),avatarBox,topErrorForm(save,async v=>{
  const dn=validateDisplayNameInput(String(v.displayName||''),false)
  if(dn.error)throw Error(dn.error)
  const sentRev=displayNameRev
  const updated=await patch('/me',{displayName:dn.value})
  if(signal?.aborted||state.user?.id!==user.id)return
  if(updated&&typeof updated==='object')Object.assign(user,updated)
  else user.displayName=dn.value
  const stillDirty=displayNameEl.value!==String(user.displayName||'')
  if(displayNameRev!==sentRev&&stillDirty){
   displayNameDirty=true;syncUnsavedBeforeUnload()
   toast(t('已保存提交时的显示名；保存期间的新输入已保留为未保存内容（未被覆盖）。|Submitted display name saved; newer edits made during save remain unsaved.|送信時の表示名を保存しました。保存中の追加編集は未保存として保持されています。'))
   return
  }
  displayNameDirty=false;syncUnsavedBeforeUnload()
  pendingSettingsFocus='profile-display-name'
  await refresh()
 },field(labels.displayName,displayNameEl,true)),facts({username:user.username,role:user.role,quota:user.quota}),row(h('small','muted',t('服务条款同意记录|Terms agreement record|利用規約の同意記録')),termsConsentEl,link('查看条款|View terms|規約を見る','terms','outline')),emailRow),
 storageNotice(user,securityHeading,signal),
 card(row(securityHeading,totpStatusBadge),totpPolicyNotice,totpInfo,totpButtons,passwordBlock),
 card(...notifCardKids),
 card(title(session),sessionsLive,sessionsGeo,row(sessionsRefreshBtn,kickOthersBtn),sessions))
 if(user.role==='user'){
 const providers=div()
 const providersHeading=title('快捷登录|Linked accounts|外部ログイン')
 providersHeading.tabIndex=-1
 providersHeading.dataset.settingsFocus='linked-section'
 box.append(card(providersHeading,providers))
 const providersActive=()=>settingsActive()&&providers.isConnected&&state.user?.role==='user'
 const readProviders=async():Promise<Child[]>=>{
 if(!providersActive())return []
 const bound=await list('/identities',signal)
 if(!providersActive())return []
 const options=(state.site.providers||[]).filter((p:Data)=>!bound.some(x=>x.provider===p.id||x.provider==='wechat-union'&&p.id.startsWith('wechat')))
 const unbind='解除绑定|Unlink|連携解除'
 const boundNames=bound.map(p=>providerName(p.provider))
 const optionLabels=resolveVisibleProviderLabels(options,{extraVisibleLabels:boundNames})
 return [...bound.map((p,idx)=>{
  const pName=boundNames[idx]
  const unbindBtn=btn(unbind,()=>ask(unbind,pName,async()=>{await del('/identities/'+id(p.provider))},()=>{if(signal?.aborted||state.user?.id!==user.id)return;pendingSettingsFocus='linked-section';void refresh()}),'danger')
  unbindBtn.setAttribute('aria-label',`${t(unbind)}：${pName}`)
  const linkedAt=t('绑定时间|Linked on|連携日時')+' · '+date(String(p.createdAt||''))
  const lastUse=t('最近登录|Last sign-in|最終ログイン')+' · '+(p.lastUsedAt?date(String(p.lastUsedAt)):t('暂无记录|No record|記録なし'))
  const info=div(h('strong','wrap',pName),h('small','muted wrap',linkedAt),h('small','muted wrap',lastUse))
  if(bound.length===1&&user.hasPassword===false){
   const guidance=hint('这是唯一的登录方式。解绑前请先添加邮箱并设置密码，或绑定其他登录方式。|This is your only sign-in method. Before unlinking, add an email and set a password, or link another method.|唯一のログイン方法です。解除する前にメールアドレスとパスワードを設定するか、別のログイン方法を連携してください。')
   guidance.id='last-linked-method'
   unbindBtn.setAttribute('aria-describedby',guidance.id)
   info.append(guidance)
  }
  const item=row(info,unbindBtn)
  item.setAttribute('role','group')
  item.setAttribute('aria-label',pName)
  return item
 }),
 options.length>0&&h('strong','wrap',t('绑定新的登录方式|Link another sign-in method|新しいログイン方法を連携')),
 ...options.map((p:Data)=>{
  const pid=String(p.id||'').trim()
  const resolved=optionLabels.get(pid)
  const lbl=resolved?.label||providerName(pid,String(p.name||''))
  const labelText=t('绑定|Link|連携')+' '+lbl
  const b=btn('',()=>oauth(pid,true))
  b.textContent=labelText
  if(resolved?.disambiguated)b.title=labelText
  return b
 }),!options.length&&!bound.length&&hint('暂无可用方式|No providers enabled|利用できるサービスはありません')]
 }
 requestAnimationFrame(()=>{if(providersActive())void load(providers,readProviders,signal)})
 }
 if(pendingSettingsFocus){
  const want=pendingSettingsFocus
  pendingSettingsFocus=null
  queueMicrotask(()=>{
   if(signal?.aborted||!box.isConnected||document.querySelector('dialog[open]'))return
   const act=document.activeElement
   if(act&&act!==document.body&&act.isConnected&&!box.contains(act))return
   let target:HTMLElement|null=null
   for(const el of box.querySelectorAll<HTMLElement>('[data-settings-focus]')){
    if(el.dataset.settingsFocus===want&&!(el as HTMLButtonElement).disabled){target=el;break}
   }
   if(!target&&want.startsWith('totp-'))target=box.querySelector<HTMLElement>('.totpActions button:not(:disabled)')
   if(!target&&want.startsWith('sessions-'))target=sessionsRefreshBtn.isConnected?sessionsRefreshBtn:null
   target?.focus({preventScroll:true})
  })
 }
 }else void load(box,async()=>{
 const data=await api('/'+page,'GET',undefined,signal)
 if(signal?.aborted)return []
 if(data.enabled===false)return [hint('管理员尚未启用此功能。|This feature is disabled.|この機能は無効です。')]
 const items:Data[]=data.items||[]
 if(!items.length)return [hint(empty)]
 return items.map(r=>card(facts(r)))
 })
 return box
}
