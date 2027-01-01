// SPDX-License-Identifier: AGPL-3.0-only
import {ApiError, api, base, id, type Data, type Entry, type User} from './api'
import {glyph} from './icons'
export const state:{user?:User;site:Data;refresh:()=>void}={site:{},refresh:()=>{}}
export const lang=()=>document.documentElement.lang.slice(0,2)
export const t=(s:string)=>{
 const parts=s.split('|')
 return parts.length===3?parts[lang()==='en'?1:lang()==='ja'?2:0]:s
}
export const size=(n:number|undefined)=>{
 if(n==null||!Number.isFinite(n)||n<0)return '—'
 if(n===0)return '0 B'
 const i=Math.max(0,Math.min(4,Math.floor(Math.log2(n)/10)))
 return Number((n/1024**i).toFixed(1))+' '+['B','KB','MB','GB','TB'][i]
}
export function activeTimezone():string|undefined{
 const raw=state.user?.preferences?.timezone
 if(typeof raw!=='string'||!raw||raw==='auto')return undefined
 try{
  Intl.DateTimeFormat(undefined,{timeZone:raw})
  return raw
 }catch{return undefined}
}
export const date=(s:string)=>{
 if(!s)return '—'
 const tz=activeTimezone()
 try{
  return new Date(s).toLocaleString(lang(),{dateStyle:'medium',timeStyle:'short',...(tz?{timeZone:tz}:{})})
 }catch{
  return new Date(s).toLocaleString(lang(),{dateStyle:'medium',timeStyle:'short'})
 }
}
export type Child=Node|string|false|null|undefined
export function h<K extends keyof HTMLElementTagNameMap>(tag:K,cls='',...kids:Child[]){
 const el=document.createElement(tag);el.className=cls
 el.append(...kids.filter((k):k is Node|string=>!!k));return el
}
export const div=(...kids:Child[])=>h('div','stack',...kids)
export const row=(...kids:Child[])=>h('div','row',...kids)
export const title=(s:string)=>h('h2','',t(s))
export const hint=(s:string)=>h('p','muted',t(s))
export const card=(...kids:Child[])=>h('section','card stack',...kids)
export function img(src:string,cls=''){const e=h('img',cls);e.src=src;e.alt='';return e}
export function toast(s:string,bad=false){
 const host=document.querySelector('dialog[open]:last-of-type')||document.body
 const el=h('div','toast'+(bad?' error':''),s);el.role=bad?'alert':'status';host.append(el)
 setTimeout(()=>el.remove(),bad?6500:3200)
}
let actionToastSeq=0
export interface ActionToastOptions{
 expiresAt?:number
 showCountdown?:boolean
 expiredActionLabel?:string
 onExpiredAction?:Action
 expiredMessage?:string
}
export function actionToast(s:string,actionLabel:string,onAction:Action,ms=5000,bad=false,onDismissFocus?:()=>void,opts?:ActionToastOptions){
 const hasDeadline=opts?.expiresAt!==undefined
 const effectiveMs=hasDeadline?Math.max(0,opts!.expiresAt!-Date.now()):ms
 if(hasDeadline&&effectiveMs<=0)return ()=>{}
 let settled=false,expired=false,hovered=false,focused=false
 const msgEl=h('span','wrap',s)
 msgEl.id='action-toast-'+(++actionToastSeq)
 const el=h('div','toast toastAction'+(bad?' error':''),msgEl)
 el.role=bad?'alert':'status'
 const removeToast=(wasFocusedOverride=false)=>{
  if(!el.isConnected)return
  const wasFocused=wasFocusedOverride||el.contains(document.activeElement)
  el.remove()
  if(wasFocused&&!document.querySelector('dialog[open]')&&(!document.activeElement||document.activeElement===document.body||!document.activeElement.isConnected)){
   onDismissFocus?.()
  }
 }
 const b=h('button','outline toastBtn',t(actionLabel))
 b.type='button'
 b.setAttribute('aria-describedby',msgEl.id)
 const markExpired=()=>{
  if(expired||settled)return
  expired=true
  el.querySelector('.toastTimer')?.remove()
  if(!hovered&&!focused){
   removeToast(false)
   return
  }
  if(!hasDeadline)return
  if(opts?.expiredActionLabel&&opts?.onExpiredAction){
   b.textContent=t(opts.expiredActionLabel)
   b.dataset.expiredAction='1'
  }else{
   b.setAttribute('aria-disabled','true')
   b.classList.add('expired')
   b.textContent=t('已过期|Expired|期限切れ')
  }
 }
 el.addEventListener('mouseenter',()=>{hovered=true})
 el.addEventListener('mouseleave',()=>{
  hovered=false
  if(expired&&!focused&&!settled)removeToast(false)
 })
 el.addEventListener('focusin',()=>{focused=true})
 el.addEventListener('focusout',ev=>{
  if(!(ev.relatedTarget instanceof Node&&el.contains(ev.relatedTarget))){
   focused=false
   if(expired&&!hovered&&!settled)removeToast(false)
  }
 })
 const timer=window.setTimeout(markExpired,effectiveMs)
 b.onclick=async()=>{
  if(settled)return
  const pastDeadline=hasDeadline&&(expired||Date.now()>opts!.expiresAt!)
  if(pastDeadline){
   settled=true
   clearTimeout(timer)
   const wasFocused=el.contains(document.activeElement)
   b.disabled=true
   try{
    if(b.dataset.expiredAction==='1'&&opts?.onExpiredAction)await opts.onExpiredAction()
    else if(opts?.expiredMessage)toast(opts.expiredMessage,false)
    else if(opts?.onExpiredAction)await opts.onExpiredAction()
   }catch(e){fail(e)}finally{removeToast(wasFocused)}
   return
  }
  settled=true
  clearTimeout(timer)
  const wasFocused=el.contains(document.activeElement)
  b.disabled=true
  try{await onAction()}catch(e){fail(e)}finally{removeToast(wasFocused)}
 }
 el.append(b)
 if(opts?.showCountdown&&effectiveMs>0){
  const bar=h('span','toastTimer')
  bar.setAttribute('aria-hidden','true')
  bar.style.animationDuration=`${effectiveMs}ms`
  el.classList.add('hasTimer')
  el.append(bar)
 }
 document.body.append(el)
 return ()=>{settled=true;clearTimeout(timer);removeToast(false)}
}
const errors:Data={
 invalid:'请检查输入内容|Check the supplied values|入力内容を確認してください',
 password:'请使用 10 到 128 个字符的强密码。|Use a strong password of 10–128 characters.|10～128文字の強いパスワードを使用してください。',
 invalid_password:'当前密码错误|Current password is incorrect|現在のパスワードが正しくありません',
 password_same:'新密码不能与当前密码相同|New password must differ from current password|新しいパスワードは現在のパスワードと異なるものを指定してください',
 reset_link_expired:'重置链接已失效或已使用，请联系管理员重新签发|This reset link has expired or was already used. Contact an administrator for a new one.|このリセットリンクは期限切れまたは使用済みです。管理者に再発行をご依頼ください。',
 credentials:'用户名或密码错误|Incorrect username or password|ユーザー名またはパスワードが違います',
 unauthorized:'请重新登录|Sign in again|再ログインしてください',
 forbidden:'没有操作权限|Access denied|操作権限がありません',
 challenge_required:'验证未通过，请重试。|Verification failed. Try again.|認証できません。再試行してください。',
 reauth:'请重新验证身份|Verify your identity again|本人確認が必要です',
 totp_setup_required:'站点已要求普通用户开启二次验证，请先完成验证器绑定后再继续使用|Your site requires standard users to enable two-step verification. Complete authenticator setup to continue.|一般ユーザーには二段階認証が必須です。続行するには先に認証アプリを登録してください。',
 totp_required:'站点已开启普通用户强制二次验证，当前无法关闭；如需更换设备请使用「更换验证器」|Two-step verification is required for standard users and cannot be disabled. Use Switch authenticator to change devices.|一般ユーザー二段階認証の必須化が有効なため無効化できません。端末変更には「認証アプリを変更」をご利用ください。',
 totp_not_enabled:'尚未开启二次验证，无法执行此操作|Two-step verification is not enabled|二段階認証が有効でないため実行できません',
 totp_rotate_expired:'更换验证器会话已超时或已取消，原有验证器保持不变，请重新发起更换。|Authenticator switch session expired or was cancelled. Your existing authenticator is unchanged; please start again.|認証アプリの変更セッションが期限切れまたは中止されました。現在の認証アプリは維持されています。やり直してください。',
 totp_challenge_expired:'二次验证已过期或已作废，请返回重新登录|Two-step verification expired or was invalidated. Sign in again.|二段階認証が期限切れまたは無効になりました。もう一度ログインしてください。',
 totp_challenge_invalidated:'二次验证连续错误 5 次，本次登录已作废，请重新输入第一因素登录|Too many invalid codes (5). This sign-in attempt was invalidated; sign in again from the first step.|確認コードを5回連続で間違えたため、このログインは無効になりました。最初からログインし直してください。',
 totp_secret_regenerated:'验证码连续错误 5 次，已自动重新生成新密钥，请重新添加验证器后再试|Too many invalid codes (5). A new secret key was generated; add the new key to your authenticator and retry.|確認コードを5回連続で間違えたため、新しいシークレットキーを再生成しました。認証アプリに再登録してからお試しください。',
 otp_invalidated:'验证码连续错误 5 次已作废，请重新获取验证码|Verification code invalidated after 5 failed attempts. Request a new code.|確認コードを5回連続で間違えたため無効になりました。新しいコードを再送信してください。',
 unbound:'这个第三方账号还没有绑定到本站账号。已有账号请先登录并在个人设置中绑定；没有账号请使用邀请链接|This third-party account is not linked yet. Sign in to an existing account to link it in Settings, or use an invite link.|この外部アカウントはまだ連携されていません。既存アカウントでログインして設定から連携するか、招待リンクをご利用ください。',
 admin_local_only:'管理员不能使用快捷登录，请使用本地账号和密码登录|Administrators cannot use third-party sign-in. Sign in with your local username and password.|管理者は外部ログインを利用できません。ローカルのアカウントとパスワードでログインしてください。',
 oauth_register_expired:'首次登录注册会话已过期或已完成，请重新发起快捷登录|First-time sign-in registration session expired or already completed. Start third-party sign-in again.|初回ログイン登録セッションが期限切れまたは完了しています。もう一度外部ログインを開始してください。',
 already_signed_in:'你当前已登录，使用邀请注册新账号前请先退出登录|You are already signed in. Sign out first to register a new account with this invite.|現在ログイン中です。この招待で新規登録するには先にログアウトしてください。',
 last_login_method:'这是你唯一的登录方式，无法解绑；请先绑定其他登录方式或联系管理员协助|This is your only sign-in method and cannot be unlinked. Link another method or contact an administrator first.|唯一のログイン方法のため連携解除できません。先に別の方法を連携するか管理者へご連絡ください。',
 last_superadmin:'系统至少须保留一位可用的超级管理员|The system must retain at least one active super administrator|システムには有効な最高管理者が少なくとも1人必要です',
 email_in_use:'邮箱已被使用|This email address is already in use|このメールアドレスは既に使用されています',
 email_required:'发送邀请邮件须先填写限定精确邮箱|An exact email address is required to send an invitation email|招待メールを送信するには限定メールアドレスを入力してください',
 invite_invalid:'邀请无效或已过期|Invitation is invalid or expired|招待リンクが無効または期限切れです',
 invite_email_mismatch:'该邀请仅限指定邮箱使用|This invitation is restricted to a specific email address|この招待は指定されたメールアドレス専用です',
 invite_domain_mismatch:'该邀请仅限指定邮箱域名使用|This invitation is restricted to a specific email domain|この招待は指定されたメールドメイン専用です',
 email_domain_not_allowed:'该邮箱域名不在站点允许的公开注册白名单内|This email domain is not on the site’s public registration allowlist|このメールドメインは公開登録の許可リストに含まれていません',
 account_pending:'账号正在等待管理员审核，审核通过后方可登录使用|Your account is pending administrator approval. You can sign in once approved.|アカウントは管理者の承認待ちです。承認完了後にログインできます。',
 account_disabled:'账号已停用，请联系管理员|This account is disabled. Please contact an administrator.|このアカウントは無効化されています。管理者にお問い合わせください。',
 account_pending_delete:'账号已进入删除等待期，无法登录，请联系管理员|This account is scheduled for deletion and cannot sign in. Contact an administrator.|このアカウントは削除待ち期間中のためログインできません。管理者にお問い合わせください。',
 not_found:'找不到该项目|Item not found|項目が見つかりません',
 invalid_target:'不能将文件夹移动或复制到自身或其子文件夹中，也不能将文件覆盖复制到自身|Cannot move or copy a folder into itself or its subfolder, or overwrite a file onto itself|フォルダを自身や配下のフォルダへ移動・コピーしたり、ファイルを自身へ上書きコピーしたりはできません',
 conflict:'名称重复或内容已变更，请刷新后重试。|Duplicate name or changed content. Refresh and retry.|名前の重複または内容の変更です。更新して再試行してください。',
 modified:'无法操作：项目已被修改、移动或版本已变化。|Cannot proceed: item was modified, moved, or updated concurrently.|操作できません：項目が変更・移動または更新されています。',
 parent_missing:'无法撤销：原目录已不存在或已移入回收站。|Cannot undo: original folder no longer exists or is in Trash.|取り消せません：元のフォルダが存在しないかゴミ箱に移動されています。',
 job_exists:'已存在未结束的相关迁移或复制任务，请在后台任务中查看、重试、继续或取消。|An unfinished migration or replication job already exists for this pool. Open Jobs to view, retry, resume, or cancel it.|未完了の移行・複製タスクがすでに存在します。「タスク」で確認・再試行・中止してください。',
 not_admitted:'该协议尚未开放|Protocol not available|プロトコルは未公開です',
 locked:'登录暂时锁定|Sign-in temporarily locked|ログインは一時ロック中です',
 limited:'请求过于频繁，请稍后重试。|Too many requests. Try later.|しばらくしてから再試行してください。',
 backup:'请先在服务器配置独立备份目录|Configure a separate server backup directory|独立したバックアップ先を設定してください',
 authorization_required:'请检查远端授权或证书后手动重试|Check remote authorization and certificates before retrying|認証情報と証明書を確認してください',
 cooldown:'远端连接冷却中，请稍后再试|Remote connection cooling down. Try later.|リモート接続は待機中です',
 transcode_disabled:'管理员尚未开启转码|Transcoding is disabled|変換は無効です',
 transcode_source_missing:'原文件版本已移除或不存在，无法重试该旧转码任务；若已上传新版本，请直接预览最新文件|The source file version was removed or no longer exists, so this stale transcode job cannot be retried. Preview the latest file version instead.|元のファイルバージョンが削除されているため古い変換タスクを再試行できません。最新版をプレビューしてください。',
 transcode_source_trashed:'原文件已移入回收站，请先还原后再重试转码|The source file is in Trash. Restore it before retrying transcoding.|元ファイルがゴミ箱にあります。復元してから変換を再試行してください。',
 transcode_obsolete:'转码分辨率设置已变更，旧任务已失效，请取消旧任务并从最新预览重新触发|Transcode resolution setting changed; this old job is obsolete. Cancel it and trigger a fresh preview.|変換解像度設定が変更されたため旧タスクは無効です。中止して最新プレビューからやり直してください。',
 office:'文档暂无法在线预览|Document preview is unavailable|文書をオンラインでプレビューできません',
 office_disabled:'站点未开启 Office 文档在线预览|Office online preview is turned off on this site|このサイトでは Office 文書のオンラインプレビューが無効です',
 office_unavailable:'当前站点暂不支持 Office 文档在线预览|Office online preview is not available on this site|このサイトでは現在 Office 文書のオンラインプレビューを利用できません',
 office_isolation:'当前站点暂不支持 Office 文档在线预览|Office online preview is not available on this site|このサイトでは現在 Office 文書のオンラインプレビューを利用できません',
 office_too_large:'该文档超过在线预览大小上限|This document exceeds the online preview size limit|この文書はオンラインプレビューのサイズ上限を超えています',
 office_timeout:'文档预览生成超时，请稍后重试或下载查看|Document preview timed out. Try again later or download the file|文書プレビューの生成がタイムアウトしました。後で再試行するかダウンロードしてください',
 office_conversion_failed:'无法生成该文档的在线预览|Unable to generate an online preview for this document|この文書のオンラインプレビューを生成できませんでした',
 office_invalid_output:'未能生成有效的文档预览|Could not generate a valid document preview|有効な文書プレビューを生成できませんでした',
 oauth_declined:'授权已取消或未获同意|Sign-in authorization was cancelled or declined|認証がキャンセルされたか、許可されませんでした',
 provider:'登录服务不可用|Sign-in service unavailable|ログインサービスを利用できません',
 test_login_required:'启用前请先完成该快捷登录渠道的测试登录|Complete test sign-in for this provider before enabling it|有効化する前に、この外部ログイン方式のテストログインを完了してください',
 quota:'空间不足，可在空间分析中清理|Insufficient space — clean up in Storage space|空き容量が不足しています。「ストレージ分析」から整理できます',
 capacity:'服务器存储空间不足（非个人配额问题），请联系管理员处理；清理个人文件不一定能解决|Server storage space is insufficient (not your personal quota). Contact an administrator; deleting your files may not help.|サーバーの空き容量が不足しています（個人容量ではありません）。管理者に連絡してください（ご自身のファイルを整理しても解決しない場合があります）',
 pool_no_single_fit:'没有能放下这个文件的存储空间，请联系管理员；清理你的文件不一定能解决|There is no storage space large enough for this file. Contact your administrator; deleting your files may not help.|このファイルが入る保存領域がありません。管理者に連絡してください（自分のファイルを整理しても解決しない場合があります）',
 pool_file_too_large:'文件超过当前存储支持的大小限制，请联系管理员|This file is larger than the current storage supports. Contact your administrator.|ファイルが現在の保存先で扱えるサイズ上限を超えています。管理者に連絡してください',
 pool_staging_full:'服务器正在处理较多文件，请稍后重试|The server is busy processing files. Try again shortly.|サーバーが多くのファイルを処理しています。しばらくしてから再試行してください',
 uploads:'未完成上传已达上限|Too many unfinished uploads|未完了のアップロードが上限に達しました',
 expired:'上传已过期或取消，请重新上传|Upload expired or cancelled. Upload again.|期限切れまたは中止済みです。再アップロードしてください',
 tus_version:'上传协议版本不匹配|Unsupported tus protocol version|アップロードプロトコルが一致しません',
 checksum:'数据校验失败，请重试|Checksum verification failed. Retry.|チェックサム検証に失敗しました',
 too_large:'上传内容超出大小限制|Upload exceeds the declared limit|サイズ上限を超えています',
 upload_storage:'暂存文件不可用|Upload staging storage unavailable|一時保存先を利用できません',
 upload_short:'暂存数据不完整，请重新上传|Staging data incomplete. Upload again.|一時データが不完全です。再アップロードしてください',
 upload_corrupt:'上传校验状态损坏，请重新上传|Upload checksum state damaged. Upload again.|チェックサム状態が破損しています。再アップロードしてください',
 version:'目标文件版本已变化|Target file version changed|対象バージョンが変更されました',
 corrupt:'文件内容校验失败|File integrity verification failed|ファイルの整合性検証に失敗しました',
 content_type:'请求内容类型不受支持|Unsupported content type|サポートされていない形式です',
 readonly:'存储当前为只读状态，暂时不可写入|Storage is currently read-only and cannot accept writes|ストレージは現在読み取り専用で書き込めません',
 offline:'存储暂时不可用，请稍后重试或联系管理员|Storage is temporarily unavailable. Try again later or contact an administrator.|ストレージが一時的に利用できません。しばらくしてから再試行するか管理者に連絡してください',
 pool_unavailable:'存储暂时不可用，请稍后重试或联系管理员|Storage is temporarily unavailable. Try again later or contact an administrator.|ストレージが一時的に利用できません。しばらくしてから再試行するか管理者に連絡してください',
 profile:'远端配置已变更或不可用|Remote profile changed or unavailable|接続先設定が変更または利用不可です',
 mount:'存储暂时不可用，已阻止异常写入；请稍后重试或联系管理员核查|Storage is temporarily unavailable and writes are blocked. Try again later or contact an administrator.|ストレージが一時的に利用できないため書き込みを遮断しました。後で再試行するか管理者へ確認してください',
 integrity:'远端或备份校验失败|Integrity verification failed|整合性の検証に失敗しました',
 busy:'服务繁忙，请稍后重试|Server busy. Try again later.|サーバーが混み合っています',
 remote:'远端传输失败|Remote transfer failed|リモート転送失敗',
 traffic:'本月分享流量已用完|Monthly transfer limit reached|今月の転送量上限に達しました',
 gone:'分享链接已失效或过期|Share link expired or revoked|共有リンクは無効または期限切れです',
 limit:'分享访问次数已用完|Share access limit reached|共有のアクセス上限に達しました',
 link_unrecoverable:'无法取回原链接，请重新创建分享链接|Original link cannot be recovered. Create a new link.|元のリンクを取得できません。新しく作成してください',
 max_days_exceeded:'到期时间超过站点允许的最长期限|Expiry exceeds the site maximum lifetime|有効期限がサイトの最大日数を超えています',
 already_permanent:'该链接已是永久有效，无需延长|This link already has no expiry|このリンクはすでに無期限です',
 already_revoked:'该链接已处于撤销状态|This link is already revoked|このリンクはすでに失効済みです',
 link_active:'生效中的链接不能直接移除记录，请先撤销访问|Active links cannot be removed directly; revoke access first|有効なリンクは直接削除できません。先に失効してください',
 link_create_disabled:'当前无法新建公开分享链接，已有链接与站内共享不受影响|Creating new public share links is currently disabled; existing links and in-site sharing are unaffected|公開共有リンクの新規作成は現在制限されています（既存リンクやユーザーとの共有には影響しません）',
 referer_forbidden:'当前来源不在公开链接允许的 Referer 白名单内|Request origin is not in the public link Referer whitelist|この参照元は公開リンクの Referer ホワイトリストに含まれていません',
 share_target_unavailable:'无法共享给该用户|Cannot share with this user|このユーザーには共有できません',
 share_note_too_long:'共享附言不能超过 200 个字符|Share note cannot exceed 200 characters|共有メモは 200 文字以内で入力してください',
 idempotency_conflict:'重复提交标识与先前的共享请求不一致，请核对后重新提交|This submission key conflicts with an earlier share request; review the details and submit again|この送信キーは先の共有リクエストと内容が一致しません。内容を確認して再送信してください',
 password_required:'需要输入或重新验证分享密码|Share password verification required|共有パスワードの認証が必要です',
 share_locked:'分享密码连续输入错误过多，当前来源已暂时锁定（最长 15 分钟），请稍后再试（已验证访客及其他来源不受影响）|Too many incorrect share password attempts; this source is temporarily locked (up to 15 minutes; already-verified visitors and other sources are unaffected)|共有パスワードの誤入力が多すぎるため、この接続元は一時ロックされています（最大15分・認証済みの訪問者や他の接続元には影響しません）',
 ticket_expired:'播放凭证已失效，正在重新获取|Playback ticket expired|再生チケットの有効期限が切れました',
 bundle_ticket_invalid:'打包下载凭证无效或已失效，请重新发起下载|Folder ZIP download ticket is invalid or expired. Please start again.|フォルダZIPのダウンロード資格情報が無効または期限切れです。もう一度開始してください。',
 unsupported:'暂不支持此预览格式|Preview format not supported|この形式のプレビューは非対応です',
 probe:'无法识别媒体或未安装检测工具|Cannot inspect media file|メディアを解析できません',
 probe_timeout:'媒体探测超时（30 秒）|Media probing timed out (30s)|メディア解析がタイムアウトしました（30秒）',
 probe_source_missing:'原文件版本已移除或不存在，无法重试媒体探测|The source file version was removed or no longer exists, so media probing cannot be retried.|元のファイルバージョンが削除されているためメディア解析を再試行できません。',
 probe_source_trashed:'原文件已移入回收站，请先还原后再重试媒体探测|The source file is in Trash. Restore it before retrying media probing.|元ファイルがゴミ箱にあります。復元してからメディア解析を再試行してください。',
 conversion:'媒体转换失败或超时|Media conversion failed or timed out|メディア変換に失敗またはタイムアウトしました',
 hls:'该媒体无法转封装为 HLS|Media cannot be remuxed to HLS|HLS形式へ変換できません',
 transcoding:'正在后台准备视频，请稍后重试|Video is being prepared in the background|動画を変換中です。しばらくお待ちください',
 smtp:'邮件服务未配置或未开启|Email service not configured or disabled|メールサービスが未設定または無効です',
 benchmark_running:'磁盘基准测试正在执行中，同时仅允许运行一个任务|A disk benchmark is already running; only one run is allowed at a time|ディスクベンチマークが実行中です（同時実行は1件のみ）',
 no_runnable_target:'当前没有已核验可测速的目标目录（请检查 BULK_DIR/FAST_DIR 挂载、权限与空间）|No verified target directory is available for benchmarking (check BULK_DIR/FAST_DIR mount, permissions, and free space)|計測可能な対象ディレクトリがありません（BULK_DIR/FAST_DIR を確認してください）',
 scheduled_exists:'当前已有待生效的计划版本，请先取消后再发布或重新安排|A scheduled version is already pending; cancel it before publishing or rescheduling.|発効予定の版がすでにあります。取り消してから公開または再設定してください。',
 invalid_effective_at:'定时生效时间必须晚于当前时间（立即发布请留空生效时间）|Scheduled effective time must be in the future (leave blank to publish immediately).|予約発効日時は現在時刻より後を指定してください（即時公開は空欄のままにしてください）。',
 terms_updated:'服务条款已更新，请先查看新版《服务条款》后再重新提交注册|The Terms of Service have been updated. Please review the new Terms before submitting again.|利用規約が更新されました。新しい利用規約をご確認のうえ、再度登録を送信してください。',
 repo_mismatch:'官方仓库身份核对不通过，已停用关于同步与更新检查；请先点击「重新核对」确认仓库身份。|The official repository failed its identity check, so About sync and update checks are disabled until re-verification succeeds.|公式リポジトリの確認に失敗したため、概要同期と更新確認を停止しています。先に「再確認」を実行してください。',
 rate_limited:'GitHub 限制了请求次数，请稍后再试。|GitHub rate-limited requests. Try again after the cooldown window.|GitHub のリクエスト制限に達しました。時間をおいて再試行してください。',
 archive_read_interrupted:'读取压缩包目录时连接或存储中断，请稍后重试|Reading the archive directory was interrupted. Please try again.|アーカイブ一覧の読み込みが中断されました。しばらくしてから再試行してください。',
 preview_read_interrupted:'读取预览内容时连接或存储中断，未完整加载，请重试|Reading the preview was interrupted before it finished. Please retry.|プレビューの読み込みが途中で中断されました。再試行してください。',
 invalid_archive:'无法解析该压缩包目录，文件可能不是有效的 ZIP 格式或已损坏|Unable to read this archive directory; the file may not be a valid ZIP archive or may be corrupted.|アーカイブ一覧を読み取れません。有効な ZIP 形式ではないか破損している可能性があります。',
 archive_too_many_entries:'压缩包内条目超过 10,000 项，暂不支持在线预览目录|This archive contains more than 10,000 entries and cannot be previewed online.|アーカイブ内の項目が 10,000 件を超えているためオンライン一覧表示に対応していません。',
 storage:'存储暂不可用|Storage unavailable|ストレージを利用できません',
 server:'服务器错误|Server error|サーバーエラー'
}
export const connectionErrorLabel='无法连接服务器，请稍后重试|Cannot reach server. Try again.|サーバーに接続できません'
export function pageRequestError(e:ApiError,localize:(s:string)=>string){
 const label=Object.hasOwn(errors,e.code)?errors[e.code]
  :e.code==='maintenance'?'系统维护中|Scheduled maintenance|システムメンテナンス中'
  :e.status===501?'此服务尚未启用|Service unavailable|このサービスは無効です'
  :e.status===503?'服务暂时不可用|Service temporarily unavailable|サービスを一時的に利用できません'
  :e.status>=500?errors.server:'页面读取失败，请稍后重试|Could not load the page. Try again later.|ページを読み込めませんでした。しばらくしてから再試行してください。'
 const requestId=e.data.requestId??e.data.request_id
 const suffix=typeof requestId==='string'&&requestId?` (${localize('错误编号|Error ID|エラーID')}: ${requestId})`:''
 return localize(label)+suffix
}
export function message(e:unknown){
 const reqSuffix=(e instanceof ApiError&&e.status>=500&&typeof e.data?.requestId==='string'&&e.data.requestId)?` (${t('错误编号|Error ID|エラーID')}: ${e.data.requestId})`:''
 if(e instanceof ApiError&&e.code==='locked'){
  const rawMins=typeof e.data?.retryAfterMinutes==='number'&&Number.isFinite(e.data.retryAfterMinutes)&&e.data.retryAfterMinutes>0
   ?Math.ceil(e.data.retryAfterMinutes)
   :(typeof e.retryAfterMs==='number'&&Number.isFinite(e.retryAfterMs)&&e.retryAfterMs>0?Math.ceil(e.retryAfterMs/60000):0)
  if(rawMins>0){
   const l=lang()
   if(l==='en')return `Temporarily locked. Try again in ${rawMins} minute${rawMins===1?'':'s'}.`+reqSuffix
   if(l==='ja')return `一時ロック中です。${rawMins} 分後に再試行してください。`+reqSuffix
   if(e.message&&/\d/.test(e.message))return e.message+reqSuffix
   return `暂时锁定，请 ${rawMins} 分钟后再试`+reqSuffix
  }
 }
 if(e instanceof ApiError&&e.status===410&&e.code==='gone'&&e.data?.reason==='expired'){
  return t('链接已过期，请联系分享者重新获取|This link has expired. Contact the sharer for a new link.|リンクは期限切れです。共有元に再発行をご依頼ください')+reqSuffix
 }
 if(e instanceof ApiError&&e.status===410&&e.code==='limit'){
  return t('分享访问次数已用完，请联系分享者重新获取|This share link has reached its access limit. Contact the sharer for a new link.|この共有リンクのアクセス上限に達しました。共有元へお問い合わせください')+reqSuffix
 }
 if(e instanceof ApiError&&lang()!=='zh'&&Object.hasOwn(errors,e.code))return t(errors[e.code])+reqSuffix
 if(e instanceof ApiError&&e.status===501)return t('此服务尚未启用|Service unavailable|このサービスは無効です')
 return e instanceof Error&&!(e instanceof TypeError)?e.message+reqSuffix:t(connectionErrorLabel)
}
export class ChunkLoadError extends Error{
 constructor(readonly labels:string){super(t(labels));this.name='ChunkLoadError'}
}
export class ModuleExecError extends Error{
 constructor(readonly labels:string){super(t(labels));this.name='ModuleExecError'}
}
export const isChunkLoadError=(e:unknown):e is ChunkLoadError=>e instanceof ChunkLoadError
export const isModuleExecError=(e:unknown):e is ModuleExecError=>e instanceof ModuleExecError
export const refreshPageLabel='刷新页面|Refresh page|ページを再読み込み'
export function showChunkLoadNotice(msg:string,opts?:{onRetry?:()=>void;signal?:AbortSignal;focusRetry?:boolean}){
 if(opts?.signal?.aborted)return
 document.querySelectorAll('.chunkUpdateToast').forEach(el=>el.remove())
 const openDlgs=document.querySelectorAll<HTMLDialogElement>('dialog[open]')
 const host=openDlgs[openDlgs.length-1]||document.body
 const el=h('div','toast toastAction error chunkUpdateToast',h('span','wrap',msg))
 el.role='alert'
 const closeNotice=()=>{
  const hadFocus=el.contains(document.activeElement)
  el.remove()
  if(hadFocus){
   const curDlgs=document.querySelectorAll<HTMLDialogElement>('dialog[open]')
   const topDlg=curDlgs[curDlgs.length-1]
   if(topDlg)topDlg.querySelector<HTMLElement>('button:not(:disabled)')?.focus({preventScroll:true})
   else document.querySelector<HTMLElement>('main button:not(:disabled),main a[href],main input:not(:disabled)')?.focus({preventScroll:true})
  }
 }
 let retryBtn:HTMLButtonElement|null=null
 let retryClicked=false
 if(opts?.onRetry){
  retryBtn=h('button','primary toastBtn',t(retry))
  retryBtn.type='button'
  retryBtn.onclick=()=>{
   if(retryClicked||opts.signal?.aborted)return
   retryClicked=true
   el.remove()
   opts.onRetry?.()
  }
  el.append(retryBtn)
 }
 const reloadBtn=h('button',(retryBtn?'outline':'primary')+' toastBtn',t(refreshPageLabel))
 reloadBtn.type='button'
 reloadBtn.onclick=()=>location.reload()
 const dismissBtn=h('button','outline toastBtn',t(closeText))
 dismissBtn.type='button'
 dismissBtn.onclick=closeNotice
 el.append(reloadBtn,dismissBtn)
 if(opts?.signal){
  opts.signal.addEventListener('abort',()=>el.remove(),{once:true})
 }
 host.append(el)
 const active=document.activeElement
 const canStealFree=!active||active===document.body||!active.isConnected
 const focusEl=retryBtn||reloadBtn
 if(opts?.focusRetry&&focusEl.isConnected&&canStealFree){
  focusEl.focus({preventScroll:true})
 }
}
export const fail=(e:unknown)=>{
 if(isChunkLoadError(e)||isModuleExecError(e)){showChunkLoadNotice(message(e));return}
 toast(message(e),true)
}
export type Action=()=>unknown
let lastActivatedBtn:HTMLButtonElement|null=null,lastActivatedAt=0
export const btn=(label:string,action:Action,cls='',tooltip='')=>{
 const b=h('button',cls,t(label));b.type='button';b.title=t(tooltip)
 if(tooltip)b.setAttribute('aria-label',b.title)
 let busy=false
 b.onclick=async()=>{
  if(busy)return
  busy=true
  const wasFocused=document.activeElement===b
  lastActivatedBtn=b;lastActivatedAt=Date.now()
  let disabledByBtn=false
  try{
   const res=action()
   if(res&&(typeof res==='object'||typeof res==='function')&&typeof (res as PromiseLike<unknown>).then==='function'){
    b.disabled=true
    disabledByBtn=true
    await res
   }
  }catch(e){fail(e)}finally{
   busy=false
   if(disabledByBtn)b.disabled=false
   if(lastActivatedBtn===b)lastActivatedBtn=null
   const openDialogs=document.querySelectorAll('dialog[open]')
   const topDialog=openDialogs[openDialogs.length-1]||null
   if(wasFocused&&b.isConnected&&!b.disabled&&(!topDialog||topDialog.contains(b))&&(document.activeElement===document.body||document.activeElement===null)){
    b.focus({preventScroll:true})
   }
  }
 }
 return b
}
const unsavedGuards=new Set<()=>boolean>()
let beforeUnloadBound=false
const onBeforeUnload=(e:BeforeUnloadEvent)=>{
 if(hasUnsavedChanges()){e.preventDefault();e.returnValue=''}
}
export function hasUnsavedChanges():boolean{
 for(const fn of unsavedGuards){
  try{if(fn())return true}catch{}
 }
 return false
}
export function syncUnsavedBeforeUnload(){
 const dirty=hasUnsavedChanges()
 if(dirty&&!beforeUnloadBound){
  window.addEventListener('beforeunload',onBeforeUnload)
  beforeUnloadBound=true
 }else if(!dirty&&beforeUnloadBound){
  window.removeEventListener('beforeunload',onBeforeUnload)
  beforeUnloadBound=false
 }
}
export function clearUnsavedGuards(){
 unsavedGuards.clear()
 syncUnsavedBeforeUnload()
}
export function confirmLeaveIfUnsaved():boolean{
 if(!hasUnsavedChanges())return true
 return window.confirm(t('当前页面有尚未保存的改动，确定离开吗？未保存的草稿将会丢失。|You have unsaved changes on this page. Leave anyway and discard them?|未保存の変更があります。このまま移動して破棄しますか？'))
}
export function registerUnsavedGuard(isDirty:()=>boolean,signal?:AbortSignal){
 if(signal?.aborted)return ()=>{}
 unsavedGuards.add(isDirty)
 syncUnsavedBeforeUnload()
 const dispose=()=>{
  unsavedGuards.delete(isDirty)
  signal?.removeEventListener('abort',dispose)
  syncUnsavedBeforeUnload()
 }
 signal?.addEventListener('abort',dispose,{once:true})
 return dispose
}
export const go=(path:string)=>{
 // Keep direct registration links (including the invite query) in browser history.
 if((path==='terms'||path==='privacy')&&!location.hash&&/^\/(register|invite|oauth-welcome)(\/|$)/.test(location.pathname)){
  if(!confirmLeaveIfUnsaved())return
  history.pushState(null,'','/#/'+path)
  state.refresh()
  return
 }
 if(location.hash==='#/'+path){
  if(!confirmLeaveIfUnsaved())return
  if(location.pathname!=='/'||location.search)history.replaceState(null,'','/'+location.hash)
  state.refresh()
 }else{
  if(location.pathname!=='/'||location.search)history.replaceState(null,'','/'+location.hash)
  location.hash='/'+path
 }
}
export const link=(s:string,path:string,cls='')=>btn(s,()=>go(path),cls)
export function input(name:string,type='text',value:any=''){
 const e=h('input');e.type=type;e.name=name
 if(type==='checkbox')e.checked=!!value;else e.value=value??''
 if(type==='number')e.min='0'
 if(type==='password')e.autocomplete=name==='password'?'current-password':'new-password'
 return e
}
export function select(name:string,opts:Data,value?:string){
 const e=h('select');e.name=name
 for(const [k,v] of Object.entries(opts))e.add(new Option(t(v),k))
 if(value!=null)e.value=value;return e
}
export function field(s:string,el:HTMLElement,required=false){
 if(required)el.setAttribute('required','')
 return h('label',el instanceof HTMLInputElement&&['checkbox','radio'].includes(el.type)?'check':'field',h('span','',t(s)),el)
}
export function imeEvent(e:KeyboardEvent){
 return e.isComposing||e.keyCode===229||e.key==='Process'||e.key==='Dead'
}
export function trackIme(el:EventTarget,signal?:AbortSignal){
 let active=false,endedAt=0
 const opts:AddEventListenerOptions=signal?{capture:true,signal}:{capture:true}
 el.addEventListener('compositionstart',()=>{active=true},opts)
 el.addEventListener('compositionend',()=>{active=false;endedAt=Date.now()},opts)
 el.addEventListener('blur',()=>{if(active)active=false},opts)
 return {
  get active(){return active},
  guard(e?:KeyboardEvent){
   if(active)return true
   if(e&&imeEvent(e))return true
   return endedAt>0&&Date.now()-endedAt<60
  },
  clearRecent(){endedAt=0}
 }
}
function buildForm(label:string,submit:(v:Data)=>unknown,topError:boolean,kids:Child[]){
 const b=h('button','primary',t(label)),err=h('div',topError?'error formErrorTop':'error'),errActions=h('div','row')
 err.role='alert'
 errActions.hidden=true
 const f=topError?h('form','stack',err,errActions,...kids,b):h('form','stack',...kids,err,errActions,b)
 const ime=trackIme(f)
 f.addEventListener('click',ev=>{
  if(ev.target instanceof Element&&ev.target.closest('button:not([type]),button[type="submit"],input[type="submit"]'))ime.clearRecent()
 },true)
 f.addEventListener('keydown',ev=>{
  if(ev.key==='Enter'){
   if(ime.guard(ev))ev.preventDefault()
  }else if(!ime.active&&!imeEvent(ev)){
   ime.clearRecent()
  }
 })
 if(topError){
  f.addEventListener('input',ev=>{
   const el=ev.target
   if(el instanceof HTMLElement&&el.getAttribute('aria-invalid')==='true'&&el.dataset.liveInvalid!=='1')el.removeAttribute('aria-invalid')
  })
 }
 const shakeErrorFields=(e:unknown,codeGroup:HTMLElement|null)=>{
  const allTextInputs=Array.from(f.querySelectorAll<HTMLInputElement|HTMLTextAreaElement>('input:not([type="checkbox"]):not([type="radio"]):not([type="hidden"]):not(:disabled),textarea:not(:disabled)')).filter(el=>el.offsetParent!==null)
  let targets:HTMLElement[]=[]
  if(codeGroup)targets=allTextInputs.filter(el=>codeGroup.contains(el))
  else if(e instanceof ApiError){
   if(['password','invalid_password','password_same'].includes(e.code)){
    targets=allTextInputs.filter(el=>['password','confirmPassword','newPassword'].includes(el.name))
   }else if(['email_in_use','invite_email_mismatch','invite_domain_mismatch','email_domain_not_allowed','email_required'].includes(e.code)){
    targets=allTextInputs.filter(el=>el.name==='email')
   }else if(['otp_invalidated','totp_challenge_invalidated'].includes(e.code)){
    targets=allTextInputs.filter(el=>el.name==='code')
   }
  }
  if(!targets.length)targets=allTextInputs
  for(const el of targets){
   el.setAttribute('aria-invalid','true')
   el.classList.remove('fieldShake')
   void el.offsetWidth
   el.classList.add('fieldShake')
   el.addEventListener('animationend',()=>el.classList.remove('fieldShake'),{once:true})
  }
 }
 f.onsubmit=async ev=>{
 ev.preventDefault();if(b.disabled||ime.guard())return
 const v:Data={}
 for(const el of f.elements){
 if(!(el instanceof HTMLInputElement||el instanceof HTMLTextAreaElement||el instanceof HTMLSelectElement)||!el.name||el.disabled||el instanceof HTMLInputElement&&el.type==='radio'&&!el.checked)continue
 v[el.name]=el.type==='checkbox'?(el as HTMLInputElement).checked:el.type==='number'&&el.value!==''?Number(el.value):el.value
 }
 if(topError){
  for(const el of f.querySelectorAll<HTMLElement>('[aria-invalid="true"]'))el.removeAttribute('aria-invalid')
 }
 b.disabled=true;err.textContent='';errActions.hidden=true;errActions.replaceChildren()
 try{await submit(v)}catch(e){
  const remaining=e instanceof ApiError&&e.code==='forbidden'?e.data?.attemptsRemaining:undefined
  const entry=topError?f.querySelector<HTMLElement>('.authCode'):null
  const codeGroup=typeof remaining==='number'||(e instanceof ApiError&&e.code==='otp_invalidated')?entry:null
  err.textContent=codeGroup&&typeof remaining==='number'
   ?t('输入有误，还可重试 '+remaining+' 次。|Incorrect code. Attempts remaining: '+remaining+'.|コードが正しくありません。あと '+remaining+' 回試せます。')
   :message(e)
  if(topError){
   shakeErrorFields(e,codeGroup)
   err.scrollIntoView({block:'nearest'})
   if(entry?.isConnected&&(document.activeElement===document.body||f.contains(document.activeElement))){
    const first=codeGroup?.querySelector('input')
    if(first){first.focus();first.select()}
    else{err.tabIndex=-1;err.focus()}
   }
  }
  if(isChunkLoadError(e)||isModuleExecError(e)){
   errActions.replaceChildren(btn(refreshPageLabel,()=>location.reload(),'outline'))
   errActions.hidden=false
  }
 }finally{if(b.dataset.keepDisabled!=='1')b.disabled=false}
 };return f
}
export function form(label:string,submit:(v:Data)=>unknown,...kids:Child[]){
 return buildForm(label,submit,false,kids)
}
export function topErrorForm(label:string,submit:(v:Data)=>unknown,...kids:Child[]){
 return buildForm(label,submit,true,kids)
}
export const closeText='关闭|Close|閉じる',save='保存|Save|保存',retry='重试|Retry|再試行',remove='删除|Delete|削除',empty='暂无内容|Nothing here yet|まだありません',done='操作成功|Done|完了',back='返回|Back|戻る'
export function stopMiniPlayers(expectedUid?:string){
 document.querySelectorAll<HTMLElement>('.player').forEach(el=>{
  if(expectedUid!==undefined){
   const owner=el.dataset.ownerUid
   if(!owner||owner===expectedUid)return
  }
  const closeBtn=el.querySelector<HTMLButtonElement>('.miniClose')
  if(closeBtn)closeBtn.click()
  else el.remove()
 })
}
let modalSeq=0
export function modal(label:string,...kids:Child[]){
 const active=document.activeElement instanceof HTMLElement?document.activeElement:null
 const opener=active&&active!==document.body?active:(lastActivatedBtn?.isConnected&&(lastActivatedBtn.disabled||Date.now()-lastActivatedAt<5000)?lastActivatedBtn:null)
 lastActivatedBtn=null
 const heading=title(label)
 heading.id='dlg-title-'+(++modalSeq)
 const d=h('dialog','stack')
 d.setAttribute('aria-labelledby',heading.id)
 d.append(row(heading,btn('×',()=>d.close(),'end icon',closeText)),...kids.filter((k):k is Node|string=>!!k))
 const ime=trackIme(d)
 let escBlocked=false,escBlockedUntil=0
 d.addEventListener('keydown',ev=>{
  if(ev.key==='Escape'||(ev.code==='Escape'&&imeEvent(ev))){
   if(ime.guard(ev)){
    escBlocked=true
    escBlockedUntil=Date.now()+300
    if(ev.key==='Escape'){ev.preventDefault();ev.stopPropagation()}
   }else{
    escBlocked=false
    escBlockedUntil=0
   }
  }else if(!ime.active&&!imeEvent(ev)){
   ime.clearRecent()
   escBlocked=false
   escBlockedUntil=0
  }
 },true)
 d.addEventListener('keyup',ev=>{
  if((ev.key==='Escape'||ev.code==='Escape')&&escBlocked){
   escBlocked=false
   escBlockedUntil=Math.max(escBlockedUntil,Date.now()+80)
  }
 },true)
 d.addEventListener('cancel',ev=>{
  if(ime.guard()||escBlocked||Date.now()<escBlockedUntil)ev.preventDefault()
 })
 d.onclose=()=>{
  d.remove()
  if(d.dataset.customFocus==='1')return
  if(opener?.isConnected&&!(opener as HTMLButtonElement).disabled){
   opener.focus({preventScroll:true})
   return
  }
  const openDialogs=document.querySelectorAll('dialog[open]')
  const topDialog=openDialogs[openDialogs.length-1]
  if(topDialog){
   const fallback=topDialog.querySelector<HTMLElement>('button:not(:disabled)')
   fallback?.focus({preventScroll:true})
  }
 }
 document.body.append(d);d.showModal();return d
}
export function ask(label:string,details:string,action:Action,afterConfirm?:()=>void){
 let confirmed=false
 const d=modal(label,h('p','wrap',details),row(btn('取消|Cancel|キャンセル',()=>d.close(),'outline'),btn(label,async()=>{await action();confirmed=true;if(afterConfirm)d.dataset.customFocus='1';d.close()},'danger')))
 if(afterConfirm){
  d.addEventListener('close',()=>{if(confirmed&&!document.querySelector('dialog[open]'))afterConfirm()},{once:true})
 }
 return d
}
export function isUncertainResponse(e:unknown){
 return !(e instanceof ApiError)||e.status===502||e.status===504
}
export function confirmAssetAction(opts:{
 label:string
 details:string
 confirmCls?:string
 signal?:AbortSignal
 action:(reqSignal:AbortSignal)=>Promise<void>
 onDone?:()=>Promise<void>|void
 onVerify?:(reqSignal:AbortSignal)=>Promise<void>
}){
 const err=h('div','error');err.role='alert'
 const cancelIdle=t('取消|Cancel|キャンセル')
 const cancelBusy=t('停止等待并关闭|Stop waiting and close|待機を中止して閉じる')
 let busy=false,closed=false,reqSeq=0,inflightKind:''|'action'|'verify'=''
 let reqCtrl:AbortController|null=null
 let d:HTMLDialogElement
 const stopInflight=(fromUser:boolean)=>{
  const kind=inflightKind
  inflightKind=''
  reqSeq++
  if(reqCtrl){reqCtrl.abort();reqCtrl=null}
  if(fromUser&&kind){
   const msg=kind==='verify'
    ?t('已停止等待状态核实并关闭弹窗（不会自动重发）；先前更改结果仍未确认，请稍后刷新页面核实当前图像。|Stopped waiting for status verification and closed the dialog (nothing will be re-sent). The earlier change remains unconfirmed; refresh later to verify the current image.|状態確認の待機を中止して閉じました（自動再送は行いません）。先の変更結果は未確認のままのため、後で画面を更新して確認してください。')
    :t('已停止等待并关闭弹窗（不会自动重发）；无法确认服务端是否已处理该更改，请刷新页面核实当前图像状态。|Stopped waiting and closed the dialog (nothing will be re-sent automatically). It is uncertain whether the server processed the change; refresh to verify the current image.|待機を中止して閉じました（自動再送は行いません）。サーバー側で変更が処理されたかは未確認のため、画面を更新して現在の画像を確認してください。')
   window.setTimeout(()=>{if(!opts.signal?.aborted)toast(msg,true)},0)
  }
 }
 const cancelBtn=btn('取消|Cancel|キャンセル',()=>{
  const wasBusy=busy
  stopInflight(wasBusy)
  closed=true
  if(d.open)d.close()
 },'outline')
 const verifyBtn=btn('刷新核实状态|Refresh to verify|状態を更新して確認',async()=>{
  if(busy||closed||!opts.onVerify)return
  const seq=++reqSeq
  const ctrl=new AbortController()
  reqCtrl=ctrl;inflightKind='verify'
  setBusy(true);err.textContent=''
  try{
   await opts.onVerify(ctrl.signal)
   if(closed||ctrl.signal.aborted||seq!==reqSeq||opts.signal?.aborted)return
   inflightKind='';reqCtrl=null;closed=true
   if(d.open)d.close()
  }catch(e){
   if(closed||ctrl.signal.aborted||seq!==reqSeq||opts.signal?.aborted)return
   err.textContent=message(e)
   window.setTimeout(()=>{if(d.open&&!busy&&!closed)verifyBtn.focus({preventScroll:true})},0)
  }finally{
   if(reqCtrl===ctrl){reqCtrl=null;inflightKind=''}
   if(seq===reqSeq)setBusy(false)
  }
 },'outline')
 verifyBtn.hidden=true
 const confirmBtn=btn(opts.label,async()=>{
  if(busy||closed)return
  const seq=++reqSeq
  const ctrl=new AbortController()
  reqCtrl=ctrl;inflightKind='action'
  setBusy(true);err.textContent='';verifyBtn.hidden=true
  try{
   await opts.action(ctrl.signal)
   if(closed||ctrl.signal.aborted||seq!==reqSeq||opts.signal?.aborted)return
   inflightKind='';reqCtrl=null;closed=true
   if(d.open)d.close()
   if(opts.onDone&&!opts.signal?.aborted){
    try{await opts.onDone()}catch(e){fail(e)}
   }
  }catch(e){
   if(closed||ctrl.signal.aborted||seq!==reqSeq||opts.signal?.aborted)return
   if(isUncertainResponse(e)){
    err.textContent=t('未收到服务器完整响应，无法确认移除是否已生效。请先点击「刷新核实状态」确认当前图像后再决定是否重试。|Did not receive a complete server response, so it is uncertain whether removal took effect. Click Refresh to verify the current image before retrying.|サーバーから完全な応答を受信できなかったため、削除が反映されたか確認できません。「状態を更新して確認」で現在の画像を確認してから再試行してください。')
    if(opts.onVerify)verifyBtn.hidden=false
   }else{
    err.textContent=message(e)+t('（当前图像未变更，可直接重试或取消。）| (Current image was not changed; you can retry or cancel.)|（現在の画像は変更されていません。再試行またはキャンセルできます。）')
   }
   window.setTimeout(()=>{if(d.open&&!busy&&!closed)(verifyBtn.hidden?confirmBtn:verifyBtn).focus({preventScroll:true})},0)
  }finally{
   if(reqCtrl===ctrl){reqCtrl=null;inflightKind=''}
   if(seq===reqSeq)setBusy(false)
  }
 },opts.confirmCls||'danger')
 function setBusy(next:boolean){
  busy=next
  cancelBtn.textContent=next?cancelBusy:cancelIdle
  verifyBtn.disabled=next
  confirmBtn.disabled=next
 }
 d=modal(opts.label,h('p','wrap',opts.details),err,row(cancelBtn,verifyBtn,confirmBtn))
 const onAbort=()=>{stopInflight(false);closed=true;if(d.open)d.close()}
 opts.signal?.addEventListener('abort',onAbort,{once:true})
 d.addEventListener('close',()=>{
  opts.signal?.removeEventListener('abort',onAbort)
  if(!closed){
   const wasBusy=busy
   stopInflight(wasBusy)
   closed=true
  }
 },{once:true})
 return d
}
export async function load(el:HTMLElement,fn:()=>Promise<Child[]>,signal?:AbortSignal){
 const canFocus=()=>{
  if(signal?.aborted||!el.isConnected)return false
  const dlg=el.closest('dialog')
  const openDialogs=document.querySelectorAll('dialog[open]')
  const topDialog=openDialogs[openDialogs.length-1]||null
  if(dlg){
   if(!dlg.open||topDialog!==dlg)return false
  }else if(topDialog){
   return false
  }
  const active=document.activeElement
  return !active||active===document.body||!active.isConnected||active===dlg||el.contains(active)
 }
 let loadSeq=0
 const run=async(fromRetry=false)=>{
  if(signal?.aborted||!el.isConnected)return
  const mySeq=++loadSeq
  el.replaceChildren(h('div','loading',t('加载中…|Loading…|読み込み中…')))
  try{
   const kids=await fn()
   if(signal?.aborted||!el.isConnected||mySeq!==loadSeq)return
   el.replaceChildren(...kids.filter((x):x is Node|string=>!!x))
   if(fromRetry&&canFocus()){
    const target=el.querySelector<HTMLElement>('button:not(:disabled),a[href],input:not(:disabled),select:not(:disabled),textarea:not(:disabled),[tabindex]:not([tabindex="-1"])')
    target?.focus({preventScroll:true})
   }
  }catch(e){
   if(signal?.aborted||!el.isConnected||mySeq!==loadSeq)return
   const errEl=h('div','error',message(e))
   errEl.role='alert'
   if(isModuleExecError(e)){
    const reloadBtn=btn(refreshPageLabel,()=>location.reload(),'primary')
    el.replaceChildren(errEl,row(reloadBtn))
    if(fromRetry&&reloadBtn.isConnected&&canFocus())reloadBtn.focus({preventScroll:true})
    return
   }
   const retryBtn=btn(retry,()=>void run(true),isChunkLoadError(e)?'outline':'')
   el.replaceChildren(
    errEl,
    isChunkLoadError(e)
     ?row(btn(refreshPageLabel,()=>location.reload(),'primary'),retryBtn)
     :retryBtn
   )
   if(fromRetry&&retryBtn.isConnected&&canFocus())retryBtn.focus({preventScroll:true})
  }
 }
 await run(false)
}
const statusNames:Data={
 queued:'排队中|Queued|待機中',done:'完成|Done|完了',failed:'失败|Failed|失敗',cancelled:'已取消|Cancelled|中止済み',paused:'已暂停|Paused|一時停止',running:'进行中|Running|実行中',
 migrate:'存储池迁移|Pool migration|プール移行',replicate:'存储池复制|Pool replication|プール複製',transcode:'视频转码|Video transcoding|動画変換',probe:'媒体探测|Media probe|メディア解析',
 pending:'待审核|Pending approval|承認待ち',active:'正常|Active|有効',disabled:'停用|Disabled|無効',pending_delete:'待删除|Pending deletion|削除待ち',readonly:'只读|Read-only|読み取り専用',ready:'就绪|Ready|準備完了',error:'异常|Error|エラー',
 issued:'待登记|Code issued|コード発行済み',approved:'已批准|Approved|承認済み',rejected:'已拒绝|Rejected|却下済み',revoked:'已撤销|Revoked|取り消し済み',
 user:'用户|User|ユーザー',admin:'管理员|Administrator|管理者',superadmin:'超级管理员|Super admin|最高管理者',certificate:'证书验证失败|Certificate check failed|証明書の検証失敗',authorization:'需要更新授权|Update authorization|認証情報の更新が必要です',
 unavailable:'不可用|Unavailable|利用不可',pending_auth:'待授权|Authorization required|認証待ち',full:'容量已满|Full|容量上限',
 offline:'离线或标识不符|Offline or marker mismatch|オフラインまたは識別子不一致',mount:'挂载异常或独立挂载已丢失|Mount unavailable or lost|マウント異常または喪失',
 profile:'远端配置不可用|Remote profile unavailable|接続先設定が利用不可',storage:'存储读取或写入异常|Storage read/write failed|ストレージ読み書きエラー',
 over_budget:'已达预算上限|Budget exhausted|予算上限に到達',staging_full:'远端暂存已满（仅暂停新远端写入）|Remote staging full (new remote writes paused)|リモート一時領域が満杯（新規リモート書込を一時停止）',disk_full:'可用磁盘空间不足|Disk writable space full|ディスク空き容量不足',
 filesystem:'文件系统实测|Filesystem measured|ファイルシステム実測',budget:'仅预算上限（物理剩余未知）|Budget only (physical free unknown)|予算上限のみ（物理空き不明）',
 default_root:'默认存储根下（无法单凭容器证明物理硬盘）|Under BULK_DIR root (physical disk unverified)|BULK_DIR 配下（物理ディスク種別は未証明）',
 separate_fs:'独立文件系统挂载点（设备号不同于存储根，非物理单盘证明）|Distinct filesystem mount (different st.Dev; not physical-disk proof)|独立ファイルシステムマウント（BULK_DIRと異なるst.Dev・物理単盤証明ではない）',
 same_fs_as_bulk:'与默认存储根同一文件系统（共用容量组）|Same filesystem as BULK_DIR (shared capacity group)|BULK_DIR と同一ファイルシステム（容量グループ共有）',
 mount_lost:'独立挂载已丢失（已阻止回落父盘）|Separate mount lost (parent-disk fallback blocked)|独立マウント喪失（親ディスクへのフォールバック遮断）',
 network_mount:'已核验共享挂载（SMB/NFS）|Verified network mount (SMB/NFS)|検証済み共有マウント（SMB/NFS）',
 mount_invalid:'共享挂载缺失或类型不符（已阻止落入父盘）|Missing or invalid mount type (parent fallback blocked)|共有マウント異常（親ディスクへの書き込み遮断）',
 remote_endpoint:'远端协议端点（本地目录仅作暂存）|Remote endpoint (local dir is staging only)|リモート接続先（ローカルは一時領域のみ）',
 passed:'已通过（读写同步与回读校验）|Passed (write/readback verified)|合格（書込・読戻検証済み）',
 skipped_readonly:'只读跳过（已核验哨兵与挂载，未写入）|Skipped (read-only; sentinel & mount checked without writing)|読み取り専用のため省略（マーカーとマウントのみ検証）',
 cgroup:'容器内存配额|Container memory limit|コンテナメモリ上限',
 proc_meminfo:'主机内存 (/proc/meminfo)|Host memory (/proc/meminfo)|ホストメモリ (/proc/meminfo)',
 create:'新建|Created|作成',edit:'修改|Edited|編集',overwrite:'覆盖更新|Overwritten|上書き更新',move:'移动|Moved|移動',copy:'复制|Copied|コピー',delete:'移入回收站|Moved to trash|ゴミ箱へ移動',restore:'还原|Restored|復元',version:'版本变更|Version updated|バージョン更新',favorite:'收藏|Favorited|お気に入り追加',unfavorite:'取消收藏|Unfavorited|お気に入り解除',share:'添加共享|Shared|共有を追加','share-create':'添加共享|Shared|共有を追加','share-update':'调整共享权限|Share permission updated|共有権限を変更','share-revoke':'撤销共享|Share revoked|共有を取り消し','share-leave':'退出共享|Left share|共有から退出',
 view:'打开分享|Opened|閲覧',preview:'预览|Preview|プレビュー',playback:'播放|Playback|再生',download:'下载|Download|ダウンロード',password_failed:'密码错误|Wrong password|パスワード誤り',
 expired:'已过期|Expired|期限切れ',exhausted:'次数已用尽|Limit reached|上限到達',
 success:'成功|Success|成功',failure:'失败|Failure|失敗',system:'系统|System|システム',node:'节点|Node|ノード',
 sent:'已送达|Sent|送信済み',unverified:'未验证|Unverified|未検証',
 smtp_unconfigured:'未配置本地 SMTP 中继|Local SMTP relay not configured|ローカルSMTPリレー未設定',
 smtp_connect_failed:'SMTP 中继连接失败|SMTP relay connection failed|SMTPリレー接続失敗',
 smtp_delivery_failed:'SMTP 投递失败|SMTP delivery failed|SMTP送信失敗',
 test:'测试邮件|Test email|テストメール',login:'邮箱登录|Email sign-in|メールログイン',reset:'重设密码|Password reset|パスワード再設定',verify:'邮箱验证|Email verification|メール確認',invite:'邀请邮件|Invitation email|招待メール',security:'安全通知|Security notice|セキュリティ通知',
 none:'未启用（仅直连地址）|Disabled (direct peer only)|無効（直接接続元のみ）',
 local_loopback_only:'仅站内回环代理（127.0.0.1 / ::1）|In-stack loopback proxy only (127.0.0.1 / ::1)|内部ループバック代理のみ（127.0.0.1 / ::1）',
 current:'当前版本|Current version|現在のバージョン',
 historical:'历史版本（非当前）|Historical version (superseded)|履歴バージョン（最新版ではない）',
 trashed:'原文件在回收站|Source in Trash|ゴミ箱に移動済み',
 missing:'原版本已移除|Source version removed|元バージョン削除済み',
 source_missing:'原版本已移除|Source version removed|元バージョン削除済み',
 source_trashed:'原文件在回收站|Source in Trash|ゴミ箱に移動済み',
 config_obsolete:'转码分辨率设置已变更|Transcode height changed|変換解像度設定変更済み',
 transcode_disabled:'完整转码已关闭|Full transcoding disabled|完全再エンコード無効',
 auto:'自动（按当前可写容量）|Auto (by current writable capacity)|自動（現在の書き込み可能容量）',
 manual:'手动数值权重|Manual numeric weight|手動数値重み',
 info:'普通|Normal|通常',
 important:'重要|Important|重要',
 logged_in:'仅登录后|Signed-in users only|ログイン後のみ',
 public:'含登录前与分享页|Signed-in, login & share pages|ログイン前・公開共有ページ含む',
 unknown:'未知|Unknown|不明'
}
export const statusName=(s:string)=>Object.hasOwn(statusNames,s)?t(statusNames[s]):s
export const labels:Data={
 poolId:'存储池编号|Pool ID|プールID',groupName:'所属存储用户组|Storage group|保存先グループ',pinnedRules:'关联分配规则数|Referencing pool rules|参照中の割り当てルール数',allowOverflow:'允许溢出至全站默认|Allow overflow to site default|サイト既定へのオーバーフロー許可',weightMode:'权重模式|Weight mode|重みモード',effectiveWeightBytes:'当前自动权重（可写容量）|Effective auto weight (writable)|現在の自動重み（書き込み可能容量）',bulkRelativePath:'程序可见子目录|Program-visible subdir|プログラム可視サブディレクトリ',sentinelOk:'池哨兵（.drive）|Pool sentinel (.drive)|プールマーカー（.drive）',mountStatus:'挂载身份|Mount identity|マウント種別',sharedCapacityGroup:'共用容量组|Shared capacity group|共有容量グループ',writeProbe:'写入探测|Write probe|書き込み確認',objectId:'对象编号|Object ID|オブジェクトID',attempts:'尝试次数|Attempts|試行回数',retryAt:'重试时间|Retry at|再試行時刻',suspendedReason:'暂停原因|Suspension reason|停止理由',deadBytes:'打包暂未释放空间|Unreleased pack space|パック内未解放容量',sourceName:'来源存储池|Source pool|移行元プール',targetName:'目标存储池|Target pool|移行先プール',sourceState:'源文件版本状态|Source version state|元バージョン状態',versionId:'任务绑定版本|Target version ID|対象バージョンID',currentVersionId:'文件当前版本|Current file version ID|現在のバージョンID',versionCreatedAt:'版本创建时间|Version created|バージョン作成日時',matchedCurrentCount:'匹配当前版本数|Current version matches|最新版一致数',matchedHistoricalCount:'匹配历史版本数|Historical version matches|履歴版一致数',transcodeEnabled:'完整转码开关|Full transcoding enabled|再エンコード有効',configObsolete:'转码设置已变更|Transcode setting changed|変換設定変更済み',canRetry:'允许重试|Retryable|再試行可能',retryBlockedReason:'禁止重试原因|Retry blocked reason|再試行不可の理由',maxUses:'可用次数上限|Max uses|利用上限回数',domain:'限定邮箱域名|Allowed email domain|許可メールドメイン',expiresHours:'有效期（小时）|Lifetime (hours)|有効期間（時間）',emailed:'已发送邀请邮件|Invitation email sent|招待メール送信済み',mailLang:'邮件语言|Email language|メール言語',announcementEnabled:'启用网站公告|Announcement enabled|お知らせ有効',announcementLevel:'公告级别|Announcement level|お知らせ重要度',announcementScope:'公告显示范围|Announcement audience|お知らせ表示範囲',announcementStart:'公告开始时间|Announcement start|お知らせ開始日時',announcementEnd:'公告结束时间|Announcement end|お知らせ終了日時',
remaining:'当前剩余对象|Remaining objects|残りオブジェクト',remainingBytes:'当前剩余大小|Remaining size|残りサイズ',reservedBytes:'用户配额预占|User quota reserved|ユーザー容量予約',totalBytes:'总大小|Total size|合計サイズ',totalItems:'总项目数|Total items|総項目数',doneItems:'已完成项目|Completed items|完了項目数',failedItems:'失败项目|Failed items|失敗項目数',skippedItems:'跳过项目|Skipped items|スキップ項目数',cancelledItems:'已取消项目|Cancelled items|中止項目数',actorUsername:'发起人|Initiated by|実行ユーザー',destOwnerUsername:'目标所有者|Destination owner|保存先所有者',destFolderName:'目标文件夹|Destination folder|保存先フォルダ',remotePending:'本次远端待传|Job remote queued|本タスク転送待ち',remoteFailed:'本次远端失败|Job remote failed|本タスク転送失敗',remoteUnverified:'缺少完成依据|Unverified objects|完了根拠なし',trackedObjects:'已关联对象|Tracked objects|関連付け済み対象',targetPoolPending:'目标池全池待传|Target pool total queued|移行先プール全体待機',targetPoolFailed:'目标池全池失败|Target pool total failed|移行先プール全体失敗',done:'已处理对象|Processed objects|処理済みオブジェクト',effectiveStatus:'运行状态|Effective status|稼働状態',unavailableReason:'不可用原因|Unavailable reason|利用不可の理由',canWrite:'当前可写|Writable now|現在書き込み可能',physicalFree:'物理剩余|Physical free|物理空き容量',writable:'实际可写|Actual writable|実際の書き込み可能容量',budgetRemaining:'预算剩余|Budget remaining|予算残量',capacityGroup:'容量组|Capacity group|容量グループ',capacitySource:'容量来源|Capacity source|容量の算出元',poolSummary:'存储池容量汇总|Pool capacity summary|プール容量サマリー',knownWritable:'已核实可写合计|Verified writable total|検証済み書き込み可能合計',knownPhysicalFree:'已核实物理剩余|Verified physical free|検証済み物理空き容量',unwrittenReserved:'在途未写预占|Unwritten reserved|未書き込み予約容量',unknownCapacityPools:'物理容量未知池数|Unknown-capacity pools|物理容量不明のプール数',writablePools:'可写池数|Writable pools|書き込み可能プール数',totalPools:'池总数|Total pools|プール総数',profile:'配置名|Profile|プロファイル',endpoint:'节点地址|Endpoint|エンドポイント',nodeId:'节点编号|Node ID|ノードID',fingerprint:'证书指纹|Certificate fingerprint|証明書フィンガープリント',pin:'固定指纹|Pin|ピン',expires:'过期时间|Expires|有効期限',tus:'断点续传协议|Resumable tus|再開可能転送',step:'恢复步骤|Resume step|再開手順',clientIp:'生效来源 IP|Effective client IP|有効クライアントIP',remoteAddr:'直连地址|Direct peer|直接接続元',trustedProxyScope:'可信代理范围|Trusted proxy scope|信頼プロキシ範囲',clientIpFromProxy:'采用站内代理来源|Client IP from local proxy|内部代理の送信元を採用',host:'请求 Host|Request Host|リクエストHost',expectedOrigin:'预期源|Expected origin|想定オリジン',forwardedFor:'X-Forwarded-For',forwardedProto:'X-Forwarded-Proto',forwardedHost:'X-Forwarded-Host',tools:'可用工具|Tools|ツール',cpu:'CPU',arch:'架构|Architecture|アーキテクチャ',os:'操作系统|Operating system|OS',heap:'堆内存|Heap|ヒープ',goroutines:'协程数|Goroutines|ゴルーチン数',memoryTotal:'总内存|Total memory|総メモリ',memoryAvailable:'可用内存|Available memory|利用可能メモリ',memorySource:'内存来源|Memory source|メモリ取得元',hardwareProfile:'硬件档案|Hardware profile|ハードウェアプロファイル',
 bytes:'本月流量|Monthly traffic|今月の転送量',lastBackup:'最近备份|Latest backup|最新のバックアップ',locked:'暂时锁定|Locked|ロック中',risk:'登录风险|Sign-in risk|ログインリスク',traffic:'分享流量|Share traffic|共有転送量',pending:'待传输|Pending|転送待ち',failed:'失败|Failed|失敗',failedOver24h:'失败状态超 24 小时（按最近失败更新）|Failed >24h (last failed update)|失敗状態24時間超（最終失敗更新基準）',oldestFailedAt:'最早一项最近失败更新|Oldest last-failed update|最古の最終失敗更新',oldestFailedTransferAt:'最早一项最近失败更新|Oldest last-failed update|最古の最終失敗更新',failedTransfersOver24h:'失败状态超 24 小时转存数|Transfers failed >24h (last failed update)|失敗状態24時間超の転送数',remoteTransferFailed24hAlert:'远端转存超 24 小时提示|Remote transfer >24h alert|リモート転送24時間超アラート',reserved:'池级写入预占（合计）|Pool write reserved (total)|プール書き込み予約（合計）',uploadReserved:'其中：上传预占|Incl. upload reserved|うちアップロード予約',copyReserved:'其中：复制写入预占|Incl. active copy write reserved|うちコピー書き込み予約',verified:'上次校验|Last verified|検証日時',created:'创建时间|Created|作成日時',source:'来源|Source|移行元',kind:'类型|Type|種類',error:'错误|Error|エラー',updated:'更新时间|Updated|更新日時',allowed:'生效权限|Effective access|有効な権限',available:'可用|Available|利用可能',firstRelease:'首版范围|First release|初版対象',
 
 files:'文件|Files|ファイル',users:'用户|Users|ユーザー',jobs:'任务|Jobs|タスク',sessions:'会话|Sessions|セッション',hardware:'硬件|Hardware|ハードウェア',free:'可用空间|Free space|空き容量',backup:'灾备|Recovery|災害復旧',storage:'存储|Storage|ストレージ',pools:'存储池|Storage pools|ストレージプール',
 groups:'文件分类|File groups|ファイル分類',extension:'扩展名|Extension|拡張子',count:'数量|Count|件数',method:'登录方式|Method|ログイン方法',agent:'设备|Device|端末',current:'当前|Current|現在',lastSeen:'最近活动|Last active|最終利用',action:'操作|Action|操作',actor:'操作人|Actor|実行者',actorName:'操作人|Actor|実行者',target:'对象|Target|対象',section:'设置项|Section|項目',version:'版本|Version|バージョン',message:'消息|Message|メッセージ',read:'已读|Read|既読',downloads:'下载次数|Downloads|ダウンロード数',maxDownloads:'访问次数上限|Access limit|アクセス上限',protected:'密码保护|Password protected|パスワード保護',previewOnly:'仅预览|Preview only|表示のみ',direct:'直链|Direct link|直接リンク',revokedAt:'撤销时间|Revoked|失効日時',hiddenAt:'用户移除时间|Removed by user|ユーザー削除日時',visits:'访问记录数|Visit records|アクセス記録数',expired:'已过期|Expired|期限切れ',exhausted:'次数用尽|Limit reached|上限到達',linkId:'链接编号|Link ID|リンクID',fileId:'文件编号|File ID|ファイルID',fileName:'文件名|File name|ファイル名',ownerId:'所有者编号|Owner ID|所有者ID',ownerUsername:'所有者|Owner|所有者',ip:'IP 地址|IP address|IPアドレス',region:'地区（离线库）|Region (offline DB)|地域（オフラインDB）',visitDays:'访问记录保留天数|Visit log retention (days)|アクセス記録保持日数',allowCreate:'允许创建分享链接|Allow creating share links|共有リンクの作成を許可',blockHotlink:'阻止外站引用|Block hotlinks|外部サイトからの参照を禁止',refererWhitelist:'公开链接 Referer 白名单|Public link Referer whitelist|公開リンクの Referer ホワイトリスト',bytesPerSecond:'全站单连接限速|Site-wide per-connection speed limit|サイト全体の接続速度上限',monthlyBytes:'按所有者月流量上限|Per-owner monthly traffic limit|所有者別月間転送量上限',bundleMaxFiles:'单次打包文件数上限|Max files per ZIP bundle|1回のZIP梱包ファイル数上限',bundleMaxBytes:'单次打包总大小上限|Max total size per ZIP bundle|1回のZIP梱包総サイズ上限',retentionDays:'审计日志保留天数|Audit log retention (days)|監査ログ保持日数',mailLogDays:'邮件发送记录保留天数|Mail log retention (days)|メール送信履歴保持日数',recipientMasked:'脱敏收件人|Masked recipient|マスク済み宛先',purpose:'用途|Purpose|用途',channel:'渠道|Channel|チャネル',durationMs:'耗时（毫秒）|Duration (ms)|所要時間（ms）',errorCode:'错误类别|Error category|エラー種別',fromMasked:'发件地址（脱敏）|Sender (masked)|送信元（マスク済み）',result:'结果|Result|結果',summary:'摘要|Summary|概要',truncateIp:'截断访问 IP（IPv4 前三段 / IPv6 前 48 位）|Truncate visit IP (IPv4 /24, IPv6 /48)|アクセスIP短縮（IPv4 /24・IPv6 /48）',currentMonthBytes:'本月全站分享流量|Current month share traffic|今月のサイト共有転送量',
 name:'名称|Name|名前',username:'用户名|Username|ユーザー名',password:'密码|Password|パスワード',displayName:'显示名称|Display name|表示名',email:'邮箱|Email|メール',code:'验证码|Code|確認コード',quota:'配额|Quota|容量制限',defaultQuota:'默认配额|Default quota|既定容量',cacheBytes:'预览缓存总上限|Total preview cache cap|プレビューキャッシュ総上限',thumbnailCacheBytes:'缩略图缓存上限|Thumbnail cache limit|サムネイルキャッシュ上限',officeCacheBytes:'文档预览缓存上限|Document preview cache limit|文書プレビューキャッシュ上限',hlsCacheBytes:'HLS 与音视频播放缓存上限|HLS & media cache limit|HLS・動画キャッシュ上限',tmpCacheBytes:'处理临时目录 tmp/ 上限|Temp workspace tmp/ limit|一時領域 tmp/ 上限',used:'已用|Used|使用済み',status:'状态|Status|状態',role:'角色|Role|権限',createdAt:'创建时间|Created|作成日時',lastLoginAt:'最近登录|Last sign-in|最終ログイン',updatedAt:'修改时间|Modified|更新日時',deleteAfter:'计划清除时间|Scheduled purge|削除予定日時',statusChangedAt:'状态变更时间|Status changed|状態変更日時',effectiveAt:'生效时间|Effective time|発効日時',acceptedTermsVersion:'同意条款版本|Accepted terms version|同意済み規約バージョン',acceptedTermsAt:'同意条款时间|Terms accepted at|規約同意日時',acceptedTermsLang:'同意条款语言|Terms language at signup|規約同意時の言語',size:'大小|Size|サイズ',hash:'SHA-256|SHA-256|SHA-256',author:'作者|Author|作成者',authorName:'作者|Author|作成者',itemType:'类型|Type|種類',location:'位置|Location|場所',originalLocation:'原位置|Original location|元の場所',createdByName:'创建人|Created by|作成者',updatedByName:'修改人|Modified by|更新者',deletedAt:'移入回收站时间|Moved to trash|ゴミ箱へ移動',deletedByName:'删除人|Deleted by|削除者',remainingDays:'剩余天数|Days left|残り日数',favoritedAt:'收藏时间|Favorited|お気に入り日時',shareStatus:'站内共享|In-site sharing|サイト内共有',shareScope:'共享范围|Share scope|共有範囲',linkStatus:'分享链接|Share links|共有リンク',ownerName:'所有者|Owner|所有者',sharedAt:'授予时间|Shared on|共有日時',shareNote:'共享附言|Share note|共有メモ',mediaContainer:'容器格式|Container|コンテナ',mediaCodecs:'编码|Codecs|コーデック',mediaResolution:'分辨率|Resolution|解像度',mediaDuration:'时长|Duration|再生時間',mediaAudioTracks:'音轨|Audio tracks|音声トラック',mediaSubtitleTracks:'内嵌字幕|Embedded subtitles|埋め込み字幕',expiresAt:'到期时间|Expires|有効期限',note:'备注|Note|メモ',siteName:'站点名称|Site name|サイト名',token:'安装令牌|Setup token|セットアップトークン',permission:'权限|Permission|権限',title:'标题|Title|タイトル',body:'正文|Body|本文',trash:'回收站|Trash|ゴミ箱',versions:'版本|Versions|バージョン',maxVersions:'保留版本数|Version limit|バージョン数',versionDays:'按天保留全部版本（天，0 关闭）|Retain all versions within N days (0 = off)|指定日数内の全バージョン保持（日・0 は無効）',trashDays:'回收站保留天数|Trash retention (days)|ゴミ箱保持日数',uploadDays:'未完成上传最长保留天数|Upload session limit (days)|未完了アップロード保持日数',packMiB:'小文件打包阈值（MiB）|Small-file pack threshold (MiB)|小ファイル梱包しきい値（MiB）',budget:'预算|Budget|予算',weight:'权重|Weight|重み',driver:'驱动|Driver|ドライバー',registration:'公开注册|Public registration|公開登録',emailLogin:'邮箱登录|Email login|メールログイン',requireUserTotp:'普通用户强制开启二次验证|Require two-step verification for standard users|一般ユーザーに二段階認証を必須化',oauthAutoRegister:'第三方首次登录自动建号|Auto-register on first third-party sign-in|初回外部ログイン時の自動アカウント作成'}
export const itemField=(k:string,type='text',val:any='',required=false)=>field(labels[k]||k,input(k,type,val),required)
export function entryLocation(x:Entry){
 const root=t(x.shareRootId?views.shared:views.files)
 const rel=String(x.path||'').trim()
 return rel?root+' / '+rel.split('/').join(' / '):root
}
export function facts(data:Data):HTMLElement{
 const box=div()
 for(const [k,v] of Object.entries(data)){
 if(v==null||/password|secret|token|^id$|^preferences$|^url$|^directUrl$|^active$|^copyable$|^shareRootId$|^recoveryCodesRemaining$|^recoveryUsed$|^(hasAvatar|avatarUrl|logoUrl|faviconUrl|touchIconUrl|customLogo|userAvatarUrl|ownerAvatarUrl)$/i.test(k))continue
 if(k==='actor'&&data.actorName)continue
 if(k==='author'&&data.authorName)continue
 if(k==='acceptedTermsLang'&&v==='')continue
 if(k==='mailLang'&&v==='')continue
 const fmtVal=k==='acceptedTermsVersion'&&typeof v==='number'
  ?(v===0?t('内置通用提示（未发布正式条款，v0）|Built-in generic notice (unpublished, v0)|組み込み案内（未公開・v0）'):'v'+v)
  :(k==='acceptedTermsLang'||k==='mailLang')
   ?(v==='zh'?'简体中文':v==='en'?'English':v==='ja'?'日本語':String(v))
   :k==='bytesPerSecond'&&typeof v==='number'
    ?(v===0?t('不限|Unlimited|無制限'):(()=>{const units=['B','KB','MB','GB','TB'];let x=v,i=0;while(x>=1000&&i<units.length-1){x/=1000;i++}return `${i===0?Math.round(x):Number(x.toFixed(2))} ${units[i]}/s（${v.toLocaleString()} ${t('字节/秒|B/s|バイト/秒')}）`})())
    :k==='monthlyBytes'&&typeof v==='number'
     ?(v===0?t('不限|Unlimited|無制限'):(()=>{const units=['B','KB','MB','GB','TB'];let x=v,i=0;while(x>=1000&&i<units.length-1){x/=1000;i++}return `${i===0?Math.round(x):Number(x.toFixed(2))} ${units[i]}（${v.toLocaleString()} ${t('字节|bytes|バイト')}）`})())
     :(k==='bundleMaxBytes'||k==='thumbnailCacheBytes'||k==='officeCacheBytes'||k==='hlsCacheBytes'||k==='tmpCacheBytes')&&typeof v==='number'
      ?(()=>{const units=['B','KB','MB','GB','TB'];let x=v,i=0;while(x>=1000&&i<units.length-1){x/=1000;i++}return `${i===0?Math.round(x):Number(x.toFixed(2))} ${units[i]}（${v.toLocaleString()} ${t('字节|bytes|バイト')}）`})()
      :k==='versionDays'&&typeof v==='number'
       ?(v===0?t('关闭（仅按保留版本数）|Off (count limit only)|無効（バージョン数上限のみ）'):(lang()==='en'?`${v} day(s)`:lang()==='ja'?`${v} 日`:`${v} 天`))
       :k==='refererWhitelist'&&Array.isArray(v)
        ?(v.length?v.map(String).join(', '):t('不限（留空）|Empty (not restricted)|未設定（制限なし）'))
        :k==='budget'&&typeof v==='number'&&v===0&&typeof data.driver==='string'
         ?(data.driver==='local'?t('不限预算（0 B）|No budget limit (0 B)|予算上限なし（0 B）'):t('未知|Unknown|不明'))
         :null
 const value=fmtVal!==null?h('span','wrap',fmtVal):typeof v==='object'?facts(v):h('span','wrap',['role','status','kind','action','region','effectiveStatus','unavailableReason','suspendedReason','capacitySource','mountStatus','writeProbe','storage','memorySource','trustedProxyScope','sourceState','retryBlockedReason','weightMode','announcementLevel','announcementScope'].includes(k)?statusName(String(v)):typeof v==='boolean'?t(v?'是|Yes|はい':'否|No|いいえ'):/(At$|^verified$|^created$|^updated$|^expires$|^announcementStart$|^announcementEnd$)/.test(k)?date(v):/^(quota|defaultQuota|cacheBytes|used|size|trash|versions|budget|free|heap|total|bytes|currentMonthBytes|reserved|uploadReserved|copyReserved|deadBytes|physicalFree|writable|budgetRemaining|knownWritable|knownPhysicalFree|fsWritable|unwrittenReserved|remainingBytes|reservedBytes|totalBytes|memoryTotal|memoryAvailable|effectiveWeightBytes)$/.test(k)&&typeof v==='number'?size(v):String(v))
 box.append(row(h('small','muted',t(labels[k]||k)),value))
 };return box
}
export const defaultBrandLogo='/brand/yoko-avatar-64.png',defaultFavicon='/brand/favicon-32.png',defaultTouchIcon='/brand/yoko-touch-180.png'
export function safeAssetURL(u:unknown,prefix:string){
 return typeof u==='string'&&u.startsWith(prefix)&&!/[\s"'<>]/.test(u)?u:''
}
export function siteLogoSrc(){
 return safeAssetURL(state.site.logoUrl,'/api/v1/site/logo')||defaultBrandLogo
}
export function syncBrandIcons(){
 const fav=document.querySelector<HTMLLinkElement>('link[rel="icon"]')
 if(fav)fav.href=safeAssetURL(state.site.faviconUrl,'/api/v1/site/logo')||defaultFavicon
 const touch=document.querySelector<HTMLLinkElement>('link[rel="apple-touch-icon"]')
 if(touch)touch.href=safeAssetURL(state.site.touchIconUrl,'/api/v1/site/logo')||defaultTouchIcon
}
export function userAvatar(person:{displayName?:string;username?:string;avatarUrl?:string},cls=''){
 const initial=Array.from(person.displayName||person.username||'?')[0]||'?'
 const wrap=h('span',('avatarChip '+cls).trim())
 const url=safeAssetURL(person.avatarUrl,'/api/v1/users/')||safeAssetURL(person.avatarUrl,'/api/v1/me/avatar')
 if(url){
  const pic=img(url,'avatarImg')
  pic.onerror=()=>{wrap.textContent=initial}
  wrap.append(pic)
 }else wrap.textContent=initial
 return wrap
}
export const brand=()=>state.site.siteName||'阳子云空间'
export const logo=()=>{
 const src=siteLogoSrc()
 return row(img(src,src===defaultBrandLogo?'avatar':'avatar customLogo'),h('strong','word',brand()))
}
export const pages:Data={privacy:'隐私政策|Privacy|プライバシー',terms:'服务条款|Terms|利用規約',about:'关于|About|概要',operator:'运营者|Operator|運営者'}
export type ErrorPageKind='404'|'403'|'500'|'503'|'file_unavailable'|'readonly'|'maintenance'
export function classifyErrorPage(e:unknown):{kind:ErrorPageKind;requestId:string;detail:string}{
 const requestId=e instanceof ApiError&&typeof e.data?.requestId==='string'?e.data.requestId.trim():''
 if(e instanceof ApiError){
  if(e.status===404)return {kind:'404',requestId,detail:''}
  if(e.status===403)return {kind:'403',requestId,detail:''}
  if(e.status===503){
   if(e.code==='readonly')return {kind:'readonly',requestId,detail:''}
   if(e.code==='pool_unavailable')return {kind:'file_unavailable',requestId,detail:''}
   if(e.code==='maintenance')return {kind:'maintenance',requestId,detail:''}
   return {kind:'503',requestId,detail:''}
  }
  if(e.status>=500)return {kind:'500',requestId,detail:''}
 }
 return {kind:'503',requestId,detail:''}
}
export function statusStateCard(opts:{
 kind:ErrorPageKind
 standalone?:boolean
 detail?:string
 requestId?:string
 onHome?:()=>void
 onRetry?:()=>void
 homeLabel?:string
}){
 const copy:Record<ErrorPageKind,{title:string;body:string}>={
  '404':{
   title:'页面不存在或无权访问|Page not found or inaccessible|ページが見つからないかアクセスできません',
   body:'找不到所请求的页面或当前无权访问，请检查地址或返回首页。|The requested page could not be found or you do not have access. Check the link or return home.|お探しのページが見つからないか、アクセス権限がありません。URLをご確認のうえホームへお戻りください。'
  },
  '403':{
   title:'无权执行此操作|Access denied|アクセスが拒否されました',
   body:'当前账号没有查看或操作此内容的权限；如需访问请联系管理员。|Your account does not have permission to view or perform this action. Contact an administrator if needed.|現在のアカウントにはこの操作の権限がありません。必要な場合は管理者にお問い合わせください。'
  },
  '500':{
   title:'服务暂时遇到错误|Something went wrong|サーバーエラーが発生しました',
   body:'服务器处理请求时发生内部错误，请稍后重试；若问题持续，请将下方错误编号提供给管理员排查。|The server encountered an internal error. Please try again later; if the issue persists, share the Error ID below with your administrator.|サーバーで内部エラーが発生しました。しばらくしてから再試行し、解消しない場合は下のエラーIDを管理者へお知らせください。'
  },
  '503':{
   title:'服务或存储暂时不可用|Service or storage temporarily unavailable|サービスまたはストレージが一時的に利用できません',
   body:'当前系统存储或后端服务暂时不可用，请稍后重试或联系管理员核查状态。|System storage or backend service is temporarily unavailable. Please try again later or contact an administrator.|現在ストレージまたはサーバーが一時的に利用できません。時間をおいて再試行するか管理者へお問い合わせください。'
  },
  'file_unavailable':{
   title:'文件暂时不可用|File temporarily unavailable|ファイルが一時的に利用できません',
   body:'该文件所在的存储位置当前不可访问，其他文件不受影响；请稍后重试或联系管理员。|This file is temporarily unavailable while other files remain accessible. Try again later or contact an administrator.|このファイルは現在一時的に利用できません（他のファイルには影響しません）。時間をおいて再試行するか管理者へご連絡ください。'
  },
  'readonly':{
   title:'系统当前处于只读模式|System is in read-only mode|システムは現在読み取り専用モードです',
   body:'存储暂时仅支持浏览与下载，写入操作已暂停；请待维护结束后重试或联系管理员。|Storage is currently read-only: browsing and downloads remain available, while writes are paused. Try again after maintenance or contact an administrator.|現在ストレージは読み取り専用です。閲覧・ダウンロードは可能ですが書き込みは一時停止しています。'
  },
  'maintenance':{
   title:'系统维护中|Scheduled maintenance|システムメンテナンス中',
   body:'站点正在进行系统维护，请稍后刷新重试；如需帮助请联系管理员。|The site is currently undergoing maintenance. Please refresh and try again later, or contact an administrator.|現在システムメンテナンスを実施しています。しばらくしてから再読み込みするか管理者へお問い合わせください。'
  }
 }
 const meta=copy[opts.kind]||copy['500']
 const visual=state.site.mascot!==false
  ?img('/brand/yoko-full.webp','smallMascot')
  :(()=>{const icon=glyph('alert');icon.classList.add('statusIcon');return h('div','statusIconWrap',icon)})()
 const reqEl=opts.requestId
  ?h('p','muted statusReqId wrap',`${t('错误编号|Error ID|エラーID')}：${opts.requestId}`)
  :null
 const retryBtn=opts.onRetry?btn(retry,opts.onRetry,'primary'):null
 if(retryBtn)retryBtn.dataset.statusAction='retry'
 const homeBtn=opts.onHome?btn(opts.homeLabel||'返回首页|Return home|ホームへ戻る',opts.onHome,opts.onRetry?'outline':'primary'):null
 if(homeBtn)homeBtn.dataset.statusAction='home'
 const actRow=row(retryBtn,homeBtn)
 const msgEl=h('p','muted wrap',opts.detail||t(meta.body))
 msgEl.role='alert'
 const kids:Child[]=[
  opts.standalone&&appearance(),
  opts.standalone&&logo(),
  visual,
  title(meta.title),
  msgEl,
  reqEl,
  actRow,
  opts.standalone&&footer(true)
 ]
 return card(...kids)
}
export const footer=(showCopyright=!state.user,currentPage='')=>{
 const fb=String(state.site?.locale||'').slice(0,2)
 const cp=state.site?.copyright
 const cpOrder=[lang(),fb==='en'||fb==='ja'?fb:'zh','zh','en','ja']
 let cpText='',cpLang=''
 if(typeof cp==='string')cpText=cp
 else if(cp&&typeof cp==='object'){
  for(const l of cpOrder)if(cp[l]){cpText=String(cp[l]);cpLang=l;break}
 }
 const cpEl=cpText.trim()&&showCopyright?h('small','muted footerCopyright wrap',cpText):null
 if(cpEl&&cpLang)cpEl.lang=cpLang==='zh'?'zh-CN':cpLang
 return h('footer','row',...['privacy','terms','about'].map(k=>{
  if(k===currentPage){
   const cur=h('span','footerCurrent',t(pages[k]))
   cur.setAttribute('aria-current','page')
   return cur
  }
  return link(pages[k],k)
 }),cpEl)
}
export function syncTheme(){
 const fn=(window as any).driveTheme
 if(typeof fn==='function')fn({user:state.user?(state.user.preferences||{}):null,fallbackLanguage:String(state.site?.locale||''),defaultMode:String(state.site?.theme||'')})
}
function autoLangLabel(){
 const fn=(window as any).driveAutoLang
 const resolved=typeof fn==='function'?fn(String(state.site?.locale||'')):(lang()==='ja'?'ja':lang()==='en'?'en':'zh-CN')
 const shown=resolved==='ja'?'日本語':resolved==='en'?'English':'简体中文'
 return `自动（${shown}）|Auto (${shown})|自動（${shown}）`
}
const prefAria:Record<string,string>={
 language:'界面语言|Language|言語',
 scheme:'配色方案|Color scheme|配色',
 mode:'明暗模式|Appearance mode|表示モード'
}
function readGuestLangCookie():string{
 try{
  for(const part of (document.cookie||'').split(';')){
   const seg=part.trim()
   if(seg.startsWith('drive_lang=')){
    const v=decodeURIComponent(seg.slice(11)).trim()
    if(v==='zh-CN'||v==='zh')return 'zh'
    if(v==='en'||v==='ja')return v
   }
  }
 }catch{}
 return ''
}
export function pref(k:string,fallback=''){
 if(state.user){
  const v=state.user.preferences?.[k]
  const s=v!==undefined&&v!==''?String(v):fallback
  return k==='language'&&s==='zh-CN'?'zh':s
 }
 if(k==='language'){
  const ck=readGuestLangCookie()
  if(ck)return ck
 }
 try{
  const stored=localStorage.getItem('drive.'+k)||fallback
  return k==='language'&&stored==='zh-CN'?'zh':stored
 }catch{return fallback}
}
let guestLangSeq=0
let guestLangCtrl:AbortController|null=null
let guestLangBaseline:string|null=null
let userPrefUid=''
let userPrefCommitted:Data={}
let userPrefPending=0
const userPrefKeySeq=new Map<string,number>()
let userLangSeq=0
let userLangCtrl:AbortController|null=null
let cancelPendingAppearanceRefresh:(()=>void)|null=null
export function abortPendingLangPref(){
 guestLangSeq++
 if(guestLangCtrl){guestLangCtrl.abort();guestLangCtrl=null}
 guestLangBaseline=null
 userLangSeq++
 if(userLangCtrl){userLangCtrl.abort();userLangCtrl=null}
 if(cancelPendingAppearanceRefresh){const fn=cancelPendingAppearanceRefresh;cancelPendingAppearanceRefresh=null;fn()}
}
async function savePrefs(values:Data):Promise<boolean>{
 if(state.user){
  const uid=state.user.id
  const keys=Object.keys(values)
  const isLangOnly=keys.length===1&&keys[0]==='language'
  if(userPrefUid!==uid||userPrefPending===0){
   userPrefUid=uid
   userPrefCommitted={...(state.user.preferences||{})}
  }
  const myKeySeqs:Record<string,number>={}
  for(const k of keys){
   const nextSeq=(userPrefKeySeq.get(k)||0)+1
   userPrefKeySeq.set(k,nextSeq)
   myKeySeqs[k]=nextSeq
  }
  if(isLangOnly){
   if(userLangCtrl)userLangCtrl.abort()
   const ctrl=new AbortController()
   userLangCtrl=ctrl
   const myLangSeq=++userLangSeq
   const nextPrefs={...(state.user.preferences||{}),language:values.language}
   userPrefPending++
   try{
    await api('/me','PATCH',{preferences:nextPrefs},ctrl.signal)
   }catch(e){
    if(ctrl.signal.aborted||myLangSeq!==userLangSeq||state.user?.id!==uid||(e instanceof DOMException&&e.name==='AbortError'))return false
    if(userPrefKeySeq.get('language')!==myKeySeqs.language)return false
    syncTheme()
    throw e
   }finally{
    userPrefPending=Math.max(0,userPrefPending-1)
    if(userLangCtrl===ctrl)userLangCtrl=null
   }
   const curUser=state.user
   if(ctrl.signal.aborted||myLangSeq!==userLangSeq||!curUser||curUser.id!==uid||userPrefKeySeq.get('language')!==myKeySeqs.language)return false
   curUser.preferences={...(curUser.preferences||{}),language:values.language}
   userPrefCommitted.language=values.language
   syncTheme()
   return true
  }
  state.user.preferences={...(state.user.preferences||{}),...values}
  syncTheme()
  userPrefPending++
  try{
   await api('/me','PATCH',{preferences:state.user.preferences})
  }catch(e){
   const curUser=state.user
   if(!curUser||curUser.id!==uid)return false
   let anyLatest=false
   const curPrefs={...(curUser.preferences||{})}
   for(const k of keys){
    if(userPrefKeySeq.get(k)!==myKeySeqs[k])continue
    anyLatest=true
    if(Object.hasOwn(userPrefCommitted,k))curPrefs[k]=userPrefCommitted[k]
    else delete curPrefs[k]
   }
   if(!anyLatest)return false
   curUser.preferences=curPrefs
   syncTheme()
   throw e
  }finally{
   userPrefPending=Math.max(0,userPrefPending-1)
  }
  if(!state.user||state.user.id!==uid)return false
  for(const k of keys){
   if(userPrefKeySeq.get(k)===myKeySeqs[k])userPrefCommitted[k]=values[k]
  }
  return keys.every(k=>userPrefKeySeq.get(k)===myKeySeqs[k])
 }
 if('language' in values){
  if(guestLangBaseline===null)guestLangBaseline=pref('language','auto')
  if(guestLangCtrl)guestLangCtrl.abort()
  const ctrl=new AbortController()
  guestLangCtrl=ctrl
  const mySeq=++guestLangSeq
  try{
   await api('/site/language','POST',{language:String(values.language||'auto')},ctrl.signal)
  }catch(e){
   if(ctrl.signal.aborted||mySeq!==guestLangSeq||state.user||(e instanceof DOMException&&e.name==='AbortError'))return false
   const restore=guestLangBaseline??'auto'
   guestLangBaseline=null
   try{localStorage.setItem('drive.language',restore)}catch{}
   syncTheme()
   throw e
  }finally{
   if(guestLangCtrl===ctrl)guestLangCtrl=null
  }
  if(ctrl.signal.aborted||mySeq!==guestLangSeq||state.user)return false
  guestLangBaseline=null
 }
 try{
  for(const [k,v] of Object.entries(values))localStorage.setItem('drive.'+k,String(v))
 }catch{}
 syncTheme()
 return true
}
export async function prefs(values:Data):Promise<void>{
 await savePrefs(values)
}
export function customSchemeFallbackNotice():HTMLElement|null{
 if(pref('scheme','sakura')!=='custom'||state.site.primary)return null
 const el=h('p','envNotice wrap',t('管理员已停用站点配色，当前已改用全站默认配色（若日后重新启用，您原先的「站点配色」选择将自动恢复；您也可手动切换为樱粉或蔚蓝）。|Site color has been disabled by the administrator, so the site default scheme is active (your Site color preference will restore automatically if re-enabled, or you can manually pick Sakura or Azure).|サイト配色は管理者により無効化されたため、現在はサイト既定の配色を使用しています（再有効化時に元の設定が自動復元されます。桜色・青へ手動で切り替えることもできます）。'))
 el.role='status'
 return el
}
export function appearance(){
 const box=row()
 const rawScheme=pref('scheme','sakura')
 const customDisabled=rawScheme==='custom'&&!state.site.primary
 const siteDefMode=['light','dark','black'].includes(String(state.site?.theme||''))?String(state.site.theme):'auto'
 const rawMode=pref('mode','')
 for(const [k,opts] of Object.entries({language:{auto:autoLangLabel(),zh:'简体中文',en:'English',ja:'日本語'},scheme:{sakura:'樱粉|Sakura|桜色',azure:'蔚蓝|Azure|青',...(state.site.primary?{custom:'站点配色|Site color|サイト配色'}:{})},mode:{auto:'跟随系统|System|システム',light:'浅色|Light|ライト',dark:'深色|Dark|ダーク',black:'纯黑|Black|黒'}})){
 const val=k==='scheme'?(customDisabled?'sakura':rawScheme):k==='mode'?(rawMode||siteDefMode):pref(k,Object.keys(opts)[0])
 const e=select(k,opts,val);e.setAttribute('aria-label',t(prefAria[k]||k))
 let prevVal=e.value,selSeq=0
 e.onchange=()=>{
  const willRefresh=k==='language'||(k==='scheme'&&customDisabled)
  const nextVal=e.value
  const hadUnsavedAtStart=willRefresh&&hasUnsavedChanges()
  if(willRefresh&&!confirmLeaveIfUnsaved()){e.value=prevVal;return}
  const mySel=++selSeq
  let composing=false
  let composeTarget:EventTarget|null=null
  let editedDuringReq=false
  let pendingRefresh:(()=>void)|null=null
  let deferTimer=0
  let tempBound=false
  const flushDeferred=()=>{
   if(!pendingRefresh)return
   const fn=pendingRefresh
   pendingRefresh=null
   if(deferTimer)clearTimeout(deferTimer)
   deferTimer=window.setTimeout(()=>{deferTimer=0;fn()},0)
  }
  const onCompStart=(ev:Event)=>{composing=true;composeTarget=ev.target;editedDuringReq=true}
  const onCompEnd=()=>{composing=false;composeTarget=null;flushDeferred()}
  const onCompBlur=(ev:Event)=>{
   if(composing&&(!composeTarget||ev.target===composeTarget)){
    composing=false;composeTarget=null;flushDeferred()
   }
  }
  const onDocEdit=(ev:Event)=>{if(ev.target!==e)editedDuringReq=true}
  const unbindTemp=()=>{
   if(deferTimer){clearTimeout(deferTimer);deferTimer=0}
   pendingRefresh=null
   composing=false;composeTarget=null
   if(cancelPendingAppearanceRefresh===unbindTemp)cancelPendingAppearanceRefresh=null
   if(!tempBound)return
   tempBound=false
   document.removeEventListener('compositionstart',onCompStart,true)
   document.removeEventListener('compositionend',onCompEnd,true)
   document.removeEventListener('blur',onCompBlur,true)
   document.removeEventListener('input',onDocEdit,true)
   document.removeEventListener('change',onDocEdit,true)
  }
  if(willRefresh){
   if(cancelPendingAppearanceRefresh){const old=cancelPendingAppearanceRefresh;cancelPendingAppearanceRefresh=null;old()}
   tempBound=true
   cancelPendingAppearanceRefresh=unbindTemp
   document.addEventListener('compositionstart',onCompStart,true)
   document.addEventListener('compositionend',onCompEnd,true)
   document.addEventListener('blur',onCompBlur,true)
   document.addEventListener('input',onDocEdit,true)
   document.addEventListener('change',onDocEdit,true)
  }
  void savePrefs({[k]:nextVal}).then(applied=>{
   if(!applied||mySel!==selSeq){unbindTemp();return}
   prevVal=nextVal
   if(!willRefresh){unbindTemp();return}
   const runRefresh=()=>{
    unbindTemp()
    if(mySel!==selSeq||!e.isConnected)return
    if(hasUnsavedChanges()&&(!hadUnsavedAtStart||editedDuringReq)){
     toast(t(k==='language'
      ?'界面语言已保存；为避免丢失当前未保存的编辑，暂未刷新页面。|Language preference saved; page refresh was skipped to keep your unsaved edits.|言語設定を保存しました。未保存の入力を守るため画面は再読み込みしていません。'
      :'外观偏好已保存；为避免丢失当前未保存的编辑，暂未刷新页面。|Appearance preference saved; page refresh was skipped to keep your unsaved edits.|外観設定を保存しました。未保存の入力を守るため画面は再読み込みしていません。'))
     return
    }
    const curActive=document.activeElement
    const restoreToSelect=curActive===e
    let fieldFocus:{tag:'input'|'textarea';name:string;selStart:number|null;selEnd:number|null}|null=null
    if(!restoreToSelect&&(curActive instanceof HTMLInputElement||curActive instanceof HTMLTextAreaElement)&&curActive.name&&curActive.closest('main')){
     let selStart:number|null=null,selEnd:number|null=null
     try{selStart=curActive.selectionStart;selEnd=curActive.selectionEnd}catch{}
     fieldFocus={tag:curActive instanceof HTMLTextAreaElement?'textarea':'input',name:curActive.name,selStart,selEnd}
    }
    const refreshHash=location.hash
    const restoreFocus=()=>{
     if(location.hash!==refreshHash||document.querySelector('dialog[open]'))return
     const active=document.activeElement
     if(active&&active!==document.body&&active.isConnected)return
     if(restoreToSelect){
      document.querySelector<HTMLElement>(`select[name="${k}"]`)?.focus({preventScroll:true})
      return
     }
     if(fieldFocus){
      const match=Array.from(document.querySelectorAll<HTMLInputElement|HTMLTextAreaElement>('main '+fieldFocus.tag)).find(el=>el.name===fieldFocus!.name&&!el.disabled)
      if(match){
       match.focus({preventScroll:true})
       if(fieldFocus.selStart!==null&&fieldFocus.selEnd!==null){
        try{match.setSelectionRange(fieldFocus.selStart,fieldFocus.selEnd)}catch{}
       }
      }
     }
    }
    state.refresh()
    if(restoreToSelect||fieldFocus){
     restoreFocus()
     queueMicrotask(restoreFocus)
     void Promise.resolve().then(()=>queueMicrotask(restoreFocus))
    }
   }
   if(composing){pendingRefresh=runRefresh;return}
   runRefresh()
  },err=>{
   unbindTemp()
   if(mySel!==selSeq)return
   if(e.isConnected)e.value=prevVal
   fail(err)
  })
 }
 box.append(e)
 };return box
}
let manualCopySeq=0
export interface CopyStrictOptions{
 signal?:AbortSignal
 isActive?:()=>boolean
}
export async function copyStrict(s:string,okText='已复制|Copied|コピーしました',silentFallback=false,onManualClose?:()=>void,opts?:CopyStrictOptions):Promise<boolean>{
 const isStale=()=>Boolean(opts?.signal?.aborted||(opts?.isActive&&!opts.isActive()))
 if(!s||isStale())return false
 const openAtStart=document.querySelectorAll<HTMLDialogElement>('dialog[open]')
 const expectedTopDialog=openAtStart[openAtStart.length-1]||null
 const isTopDialogChanged=()=>{
  const cur=document.querySelectorAll<HTMLDialogElement>('dialog[open]')
  return (cur[cur.length-1]||null)!==expectedTopDialog
 }
 const unavailable=typeof navigator==='undefined'||!navigator.clipboard?.writeText
 try{
  if(unavailable)throw Error('clipboard unavailable')
  await navigator.clipboard.writeText(s)
  if(!isStale())toast(t(okText))
  return true
 }catch{
  if(!silentFallback&&!isStale()&&!isTopDialogChanged()){
   document.querySelectorAll<HTMLDialogElement>('dialog.manualCopyDlg[open]').forEach(old=>old.close())
   const tip=hint(unavailable
    ?'当前环境不支持自动写入剪贴板，未自动复制；请选中下方内容手动复制。|Automatic clipboard write is unavailable in this environment; nothing was copied. Select and copy the text below.|この環境ではクリップボードへの自動書き込みを利用できません。自動コピーは行っていません。下の内容を選択して手動でコピーしてください。'
    :'浏览器拒绝或阻止了自动复制，未自动复制；请选中下方内容手动复制。|Automatic copy was denied or blocked by the browser; nothing was copied. Select and copy the text below.|ブラウザにより自動コピーが拒否または制限されました。自動コピーは行っていません。下の内容を選択して手動でコピーしてください。')
   tip.id='copy-manual-tip-'+(++manualCopySeq)
   tip.classList.add('wrap')
   tip.setAttribute('role','alert')
   const selLive=h('span','srOnly')
   selLive.setAttribute('aria-live','polite')
   selLive.setAttribute('aria-atomic','true')
   const e=h('textarea');e.readOnly=true;e.value=s;e.spellcheck=false
   e.rows=s.includes('\n')?Math.min(8,Math.max(3,s.split('\n').length)):2
   e.setAttribute('aria-label',t('待手动复制的内容|Text to copy manually|手動コピーする内容'))
   e.setAttribute('aria-describedby',tip.id)
   const selectAllBtn=btn('全选|Select all|すべて選択',()=>{
    e.focus({preventScroll:true})
    e.select()
    selLive.textContent=''
    queueMicrotask(()=>{if(selLive.isConnected)selLive.textContent=t('已全选内容，请按 Ctrl/Cmd+C 手动复制|All text selected; press Ctrl/Cmd+C to copy manually|内容をすべて選択しました。Ctrl/Cmd+C で手動コピーしてください')})
   },'outline')
   let d:HTMLDialogElement
   const closeBtn=btn(closeText,()=>d.close(),'end outline')
   d=modal('请手动复制|Copy manually|手動でコピー',tip,selLive,e,row(selectAllBtn,closeBtn))
   d.classList.add('manualCopyDlg')
   const closeOnAbort=()=>{if(d.open)d.close()}
   opts?.signal?.addEventListener('abort',closeOnAbort,{once:true})
   if(onManualClose)d.dataset.customFocus='1'
   d.addEventListener('close',()=>{
    opts?.signal?.removeEventListener('abort',closeOnAbort)
    e.value=''
    const openAfter=document.querySelectorAll<HTMLDialogElement>('dialog[open]')
    const topAfter=openAfter[openAfter.length-1]||null
    if(onManualClose&&!isStale()&&topAfter===expectedTopDialog)onManualClose()
   },{once:true})
   e.focus({preventScroll:true})
   e.select()
  }
  return false
 }
}
export async function copy(s:string){await copyStrict(s)}
export const refresh=async()=>{state.refresh();toast(t(done))}

export type PageLang='zh'|'en'|'ja'
export type ProxyDiagSummary={failCount:number; failedNames:string[]}
export function normalizeLangCode(raw:unknown):PageLang{
 const s=String(raw||'').toLowerCase()
 if(s.startsWith('en'))return 'en'
 if(s.startsWith('ja'))return 'ja'
 return 'zh'
}
export function siteTextInfo(k:string):{text:string;lang:PageLang|''}{
 const v=state.site[k]
 if(typeof v==='string')return {text:v,lang:''}
 if(!v||typeof v!=='object')return {text:'',lang:''}
 const fb=normalizeLangCode(state.site?.locale)
 for(const l of [normalizeLangCode(lang()),fb,'zh','en','ja'] as PageLang[]){
  if(v[l])return {text:String(v[l]),lang:l}
 }
 return {text:'',lang:''}
}
export function siteText(k:string){
 return siteTextInfo(k).text
}
const guestDismissKey='drive.dismissedAnnouncement'
export function announcementBanner():HTMLElement|null{
 const info=siteTextInfo('announcement')
 const text=info.text.trim()
 if(!text)return null
 const meta=(state.site.announcementMeta&&typeof state.site.announcementMeta==='object'?state.site.announcementMeta:{}) as Data
 const level=meta.level==='important'?'important':'info'
 const hash=typeof meta.hash==='string'&&meta.hash?meta.hash:level+':'+text
 let dismissed=false
 if(state.user){
  dismissed=String(state.user.preferences?.dismissedAnnouncement||'')===hash
 }else{
  try{dismissed=localStorage.getItem(guestDismissKey)===hash}catch{}
 }
 if(dismissed)return null
 const badge=h('span','stateTag '+(level==='important'?'warn':'unknown'),t(level==='important'?'⚠ 重要公告|⚠ Important notice|⚠ 重要なお知らせ':'ℹ 公告|ℹ Notice|ℹ お知らせ'))
 const msgEl=h('p','siteAnnouncementText wrap',text)
 if(info.lang)msgEl.lang=info.lang==='zh'?'zh-CN':info.lang
 const collapsible=text.length>56||text.includes('\n')
 if(collapsible)msgEl.classList.add('collapsed')
 let expandBtn:HTMLButtonElement|null=null
 if(collapsible){
  expandBtn=btn('展开|Expand|展開',()=>{
   const nowCollapsed=msgEl.classList.toggle('collapsed')
   if(expandBtn){
    expandBtn.textContent=t(nowCollapsed?'展开|Expand|展開':'收起|Collapse|折りたたむ')
    expandBtn.setAttribute('aria-expanded',String(!nowCollapsed))
   }
  },'outline siteAnnouncementToggle')
  expandBtn.setAttribute('aria-expanded','false')
 }
 const el=h('aside','siteAnnouncement'+(level==='important'?' important':''))
 el.setAttribute('role','region')
 el.setAttribute('aria-label',t('网站公告|Site announcement|サイトお知らせ'))
 const closeBtn=btn('×',()=>{
  el.remove()
  if(state.user){
   void prefs({dismissedAnnouncement:hash}).catch(fail)
  }else{
   try{localStorage.setItem(guestDismissKey,hash)}catch{}
  }
 },'icon siteAnnouncementClose','关闭公告|Dismiss announcement|お知らせを閉じる')
 const ops=h('div','row siteAnnouncementOps',expandBtn,closeBtn)
 el.append(h('div','siteAnnouncementMain',badge,msgEl),ops)
 return el
}
export function validateEntryName(raw:string,opts?:{preserveWhitespace?:boolean}):string{
 const name=opts?.preserveWhitespace?raw:raw.trim()
 if(!name)return t('请输入名称。|Please enter a name.|名前を入力してください。')
 if(opts?.preserveWhitespace&&name.trim()!==name)return t('名称首尾不能包含空格或空白字符。|Name cannot start or end with whitespace.|名前の先頭または末尾に空白は使用できません。')
 if(name==='.'||name==='..')return t('名称不能为 . 或 ..。|Name cannot be . or ..|名前に . または .. は指定できません。')
 if(/[\\/]/.test(name))return t('名称不能包含路径分隔符 / 或 \\。|Name cannot contain path separators / or \\.|名前にパス区切り文字（/ または \\）は含められません。')
 if(/[\u0000-\u001f\u007f-\u009f]/.test(name))return t('名称不能包含控制字符或换行符。|Name cannot contain control or newline characters.|名前に制御文字や改行は含められません。')
 const utf8Len=new TextEncoder().encode(name).length
 if(utf8Len>255){
  const l=lang()
  return l==='en'
   ?`Name is too long (${utf8Len} UTF-8 bytes; maximum is 255 bytes).`
   :l==='ja'
   ?`名前が長すぎます（UTF-8 で ${utf8Len} バイト・上限 255 バイト）。`
   :`名称过长（当前 UTF-8 长度 ${utf8Len} 字节，上限 255 字节）。`
 }
 return ''
}
export function validateDisplayNameInput(raw:string,allowEmpty=false):{value:string;error?:string}{
 const value=raw.trim()
 if(!value){
  if(allowEmpty)return {value:''}
  return {value:'',error:t('显示名称长度须为 1 至 40 个字符|Display name must be 1 to 40 characters|表示名は 1〜40 文字で入力してください')}
 }
 if(Array.from(value).length>40){
  return {value,error:t('显示名称长度须为 1 至 40 个字符|Display name must be 1 to 40 characters|表示名は 1〜40 文字で入力してください')}
 }
 if(/[\u0000-\u001f\u007f-\u009f]/.test(value)){
  return {value,error:t('显示名称不能包含控制字符|Display name cannot contain control characters|表示名に制御文字は使用できません')}
 }
 return {value}
}
export function verifyEmailBanner(currentPage:string):HTMLElement|null{
 const u=state.user
 if(!u||!u.email||!u.email.trim()||u.verified)return null
 const canVerifyEmail=typeof u.emailVerificationAvailable==='boolean'?u.emailVerificationAvailable:Boolean(state.site.emailReset)
 if(!canVerifyEmail)return null
 if(currentPage==='verify')return null
 const dismissKey=`${u.id}:${u.email.trim().toLowerCase()}`
 try{if(sessionStorage.getItem('drive.verifyBannerDismissed')===dismissKey)return null}catch{}
 const badge=h('span','stateTag warn',t('✉ 待验证邮箱|✉ Email unverified|✉ メール未確認'))
 const msg=h('p','siteAnnouncementText wrap',t(state.site.emailReset
  ?'您的邮箱尚未验证，验证后可用于自助找回密码。|Your email address is not verified yet. Verify it to enable self-service password recovery.|メールアドレスが未確認です。確認するとパスワードの再設定に利用できます。'
  :'您的邮箱尚未验证，请及时验证以确认账号绑定邮箱。|Your email address is not verified yet. Verify it to confirm your account email.|メールアドレスが未確認です。アカウントのメールアドレス確認を完了してください。'))
 const verifyBtn=btn('请验证邮箱|Verify email|メールを確認',()=>{
  saveVerifyReturn(currentPage||'files')
  go('verify')
 },'outline')
 const el=h('aside','siteAnnouncement important verifyEmailBanner')
 el.setAttribute('role','region')
 el.setAttribute('aria-label',t('邮箱验证提醒|Email verification reminder|メール確認のお知らせ'))
 const closeBtn=btn('×',()=>{
  el.remove()
  try{sessionStorage.setItem('drive.verifyBannerDismissed',dismissKey)}catch{}
 },'icon siteAnnouncementClose','本次暂不提醒|Dismiss for now|今は閉じる')
 el.append(h('div','siteAnnouncementMain',badge,msg),h('div','row siteAnnouncementOps',verifyBtn,closeBtn))
 return el
}
export function colors(){
 const html=document.documentElement
 const customVars=['primary','primary-hover','primary-press','on-primary','brand','focus','selected']
 for(const name of customVars)html.style.removeProperty('--'+name)
 const pt=state.site.primaryTheme
 const active=pref('scheme','sakura')==='custom'&&Boolean(state.site.primary)&&pt&&typeof pt==='object'
 if(!active)return
 const mode=html.dataset.mode==='black'?'black':html.dataset.mode==='dark'?'dark':'light'
 const m=pt[mode]
 if(!m||typeof m!=='object')return
 if(typeof m.primary==='string')html.style.setProperty('--primary',m.primary)
 if(typeof m.hover==='string')html.style.setProperty('--primary-hover',m.hover)
 if(typeof m.press==='string')html.style.setProperty('--primary-press',m.press)
 if(typeof m.onPrimary==='string')html.style.setProperty('--on-primary',m.onPrimary)
 if(typeof m.brand==='string')html.style.setProperty('--brand',m.brand)
 if(typeof m.focus==='string')html.style.setProperty('--focus',m.focus)
 if(typeof m.selected==='string')html.style.setProperty('--selected',m.selected)
}
if(typeof window!=='undefined'){
 window.addEventListener('themechange',()=>{colors()})
}
export const views:Data={files:'我的文件|My files|マイファイル',recent:'最近|Recent|最近',favorites:'收藏|Favorites|お気に入り',shared:'与我共享|Shared with me|共有された項目',links:'我的分享|My links|共有リンク',images:'图片|Images|画像',videos:'视频|Videos|動画',audio:'音乐|Music|音楽',documents:'文档|Documents|文書',archives:'压缩包|Archives|圧縮ファイル',trash:labels.trash,space:'空间分析|Storage|ストレージ'}
export const sections:Data={settings:'个人设置|Settings|個人設定',notifications:'通知中心|Notifications|通知',uploads:'未完成上传|Unfinished uploads|未完了アップロード',devices:'设备访问|Device access|デバイス',connections:'外部存储|External storage|外部ストレージ'}
export const adminPages:Data={dashboard:'仪表盘|Dashboard|ダッシュボード',users:'用户与配额|Users and quotas|ユーザーと容量',links:'分享与流量|Link traffic|共有と転送',auth:'登录与账号|Sign-in policy|ログイン設定',captcha:'人机验证|Verification|認証',storage:'存储与灾备|Storage and recovery|ストレージと復旧',media:'媒体与预览|Media and preview|メディア',site:'站点与代理|Site and proxy|サイトとプロキシ',audit:'审计日志|Audit log|監査ログ',history:'设置历史|Settings history|変更履歴',performance:'性能与硬件|Hardware|ハードウェア',providers:'快捷登录|Identity providers|外部ログイン',smtp:'邮件|Email|メール',access:'设备与外部存储|Devices and storage|デバイスと外部ストレージ',jobs:'后台任务|Jobs|タスク',pools:'存储池|Storage pools|ストレージプール',invites:'邀请|Invites|招待',pages:'站点页面|Site pages|サイトページ'}
export const downloadText='下载|Download|ダウンロード'
export function category(x:Entry){
 if(x.kind==='folder')return 'folder'
 const parts=x.name.toLowerCase().split('.')
 if(parts.length<2)return 'other'
 const ext=parts.pop()!
 for(const [k,v] of Object.entries({
  image:'jpg jpeg png gif webp avif bmp',
  audio:'mp3 ogg m4a wav flac aac',
  video:'mov mp4 webm m4v mkv avi',
  office:'doc docx ppt pptx xls xlsx odt ods odp rtf',
  pdf:'pdf',
  zip:'zip tar gz rar 7z',
  text:'txt md csv json log css html xml js go py yaml yml srt svg ts'
 }))if(v.split(' ').includes(ext))return k
 return 'other'
}
const verifyReturnKey='drive.verify.return',postLoginKey='drive.postLogin'
const verifyReturnTopRe=/^(settings|files|notifications|space|links|recent|favorites|trash|shared|uploads|verify)$/
export function sanitizeInternalReturnRoute(raw:string):string{
 const s=String(raw||'').trim()
 if(!s||s.length>512||/[\x00-\x1f\x7f\\]/.test(s))return ''
 const low=s.toLowerCase()
 if(low.startsWith('//')||low.includes('://')||/^[a-z][a-z0-9+.-]*:/i.test(s)||low.startsWith('%2f%2f')||low.startsWith('/%2f'))return ''
 try{
  const parsed=new URL(s,'https://drive.invalid')
  if(parsed.origin!=='https://drive.invalid'||parsed.username||parsed.password)return ''
 }catch{return ''}
 let clean=s.split('?')[0]
 if(clean.startsWith('/#/'))clean=clean.slice(3)
 else if(clean.startsWith('#/'))clean=clean.slice(2)
 else if(clean.startsWith('/'))clean=clean.slice(1)
 else if(clean.startsWith('#'))clean=clean.slice(1)
 clean=clean.replace(/\/+$/,'')
 if(!clean||clean.startsWith('/')||clean.includes('//')||clean.includes(':'))return ''
 const segs=clean.split('/')
 if(segs.some(seg=>!seg||seg==='.'||seg==='..'||seg.includes('@')))return ''
 if(segs.length===1&&verifyReturnTopRe.test(segs[0]))return segs[0]
 if(segs.length===2&&segs[0]==='files')return `files/${segs[1]}`
 if((segs.length===2||segs.length===3)&&segs[0]==='search')return segs.join('/')
 if(segs.length===2&&segs[0]==='admin'&&Object.hasOwn(adminPages,segs[1]))return `admin/${segs[1]}`
 return ''
}
const safeVerifyRoute=(p:string)=>verifyReturnTopRe.test(p)?p:''
export function saveVerifyReturn(path='settings'){
 const safe=safeVerifyRoute(path)||'settings'
 try{sessionStorage.setItem(verifyReturnKey,safe)}catch{}
}
export function readVerifyReturn(){
 try{return safeVerifyRoute(sessionStorage.getItem(verifyReturnKey)||'')||'settings'}catch{return 'settings'}
}
export function clearVerifyReturn(){
 try{sessionStorage.removeItem(verifyReturnKey)}catch{}
}
export function savePostLogin(path:string){
 const safe=sanitizeInternalReturnRoute(path)
 if(!safe)return
 try{sessionStorage.setItem(postLoginKey,safe)}catch{}
}
export function readPostLogin(){
 try{return sanitizeInternalReturnRoute(sessionStorage.getItem(postLoginKey)||'')}catch{return ''}
}
export function clearPostLogin(){
 try{sessionStorage.removeItem(postLoginKey)}catch{}
}
export function consumePostLogin(){
 try{
  const raw=sessionStorage.getItem(postLoginKey)||''
  sessionStorage.removeItem(postLoginKey)
  return sanitizeInternalReturnRoute(raw)
 }catch{return ''}
}
const focusIntentKey='drive.focusFile'
const focusIntentTtlMs=30000
interface FocusIntent{
 id:string
 page:'files'|'trash'
 parent:string
 uid:string
 ts:number
}
export function clearFocusIntent(){
 try{sessionStorage.removeItem(focusIntentKey)}catch{}
}
export function writeFocusIntent(fileId:string,page:'files'|'trash',parentId='',uid=''){
 if(!fileId)return
 const payload:FocusIntent={id:fileId,page,parent:parentId,uid,ts:Date.now()}
 try{sessionStorage.setItem(focusIntentKey,JSON.stringify(payload))}catch{}
}
export function consumeFocusIntent(page:string,parentId:string,uid:string):string{
 let raw=''
 try{raw=sessionStorage.getItem(focusIntentKey)||''}catch{return ''}
 if(!raw)return ''
 if(!raw.startsWith('{')){
  clearFocusIntent()
  return page==='files'?raw:''
 }
 try{
  const parsed=JSON.parse(raw) as Partial<FocusIntent>
  const idVal=typeof parsed?.id==='string'?parsed.id:''
  const pg=parsed?.page
  const par=typeof parsed?.parent==='string'?parsed.parent:''
  const intentUid=typeof parsed?.uid==='string'?parsed.uid:''
  const ts=typeof parsed?.ts==='number'?parsed.ts:0
  if(!idVal||(pg!=='files'&&pg!=='trash')||(ts>0&&Date.now()-ts>focusIntentTtlMs)||(intentUid&&intentUid!==uid)){
   clearFocusIntent()
   return ''
  }
  if(pg===page&&par===parentId){
   clearFocusIntent()
   return idVal
  }
  const rawHash=location.hash.slice(1).split('?')[0].replace(/^\//,'')
  const segs=rawHash?rawHash.split('/'):[]
  const hashPage=segs[0]||''
  let hashParent=''
  if(hashPage==='files'||hashPage==='trash'){
   try{hashParent=decodeURIComponent(segs[1]||'')}catch{hashParent=''}
  }
  if(hashPage===pg&&hashParent===par)return ''
  clearFocusIntent()
  return ''
 }catch{
  clearFocusIntent()
  return ''
 }
}
const setupDraftSlot='drive.setup.v1',setupOutcomeSlot='drive.setup.outcome.v1',setupProxyWarnSlot='drive.setup.proxy.v1'
export function hasSetupOutcomeHint(){
 try{return Boolean(sessionStorage.getItem(setupOutcomeSlot))}catch{return false}
}
export function clearSetupDraftStorage(){
 try{sessionStorage.removeItem(setupDraftSlot)}catch{}
}
// The user object is replaced on login. Keep dismissals local to that login if storage is unavailable.
const drRiskKey='drive.admin.drRisk.hide'
const drRiskByLogin=new WeakMap<User,boolean>()
export function isDrRiskDismissed(){
 const local=state.user&&drRiskByLogin.get(state.user)
 if(local!==undefined)return local
 try{return sessionStorage.getItem(drRiskKey)==='1'}catch{return false}
}
export function setDrRiskDismissed(hidden:boolean){
 if(state.user)drRiskByLogin.set(state.user,hidden)
 try{
  if(hidden)sessionStorage.setItem(drRiskKey,'1')
  else sessionStorage.removeItem(drRiskKey)
 }catch{}
}
export function saveProxyWarn(summary:ProxyDiagSummary){
 try{
  if(summary.failCount>0)sessionStorage.setItem(setupProxyWarnSlot,JSON.stringify({failCount:summary.failCount,failedNames:summary.failedNames.slice(0,12),ts:Date.now()}))
  else sessionStorage.removeItem(setupProxyWarnSlot)
 }catch{}
}
export function readProxyWarn():ProxyDiagSummary|null{
 let raw:string|null=null
 try{raw=sessionStorage.getItem(setupProxyWarnSlot)}catch{return null}
 if(!raw)return null
 try{
  const parsed=JSON.parse(raw)
  if(!parsed||typeof parsed.failCount!=='number'||parsed.failCount<=0||!Array.isArray(parsed.failedNames)){
   try{sessionStorage.removeItem(setupProxyWarnSlot)}catch{}
   return null
  }
  return {failCount:parsed.failCount,failedNames:parsed.failedNames.map(String)}
 }catch{
  try{sessionStorage.removeItem(setupProxyWarnSlot)}catch{}
  return null
 }
}
export function clearProxyWarn(){
 try{sessionStorage.removeItem(setupProxyWarnSlot)}catch{}
}
function isDynamicImportFetchError(e:unknown):boolean{
 if(e instanceof ChunkLoadError)return true
 const msg=e instanceof Error?String(e.message||''):String(e||'')
 if(/unable to preload css|failed to preload|loading chunk|chunkloaderror/i.test(msg))return true
 if(e instanceof TypeError){
  if(/dynamically imported module|importing a module script|module script|failed to fetch|load failed|networkerror|failed to load resource|mime type|cancelled/i.test(msg))return true
  if(typeof navigator!=='undefined'&&navigator.onLine===false&&!/is not a function|is not an object|is not iterable|is not a constructor|cannot read propert|cannot set propert|cannot destructure|assignment to constant|cannot convert|reading '|undefined is not|null is not/i.test(msg))return true
 }
 return false
}
export function lazyChunk<T>(loader:()=>Promise<T>):Promise<T>{
 return loader().catch(e=>{
  if(e instanceof ChunkLoadError||e instanceof ModuleExecError)throw e
  if(isDynamicImportFetchError(e)){
   const offline=typeof navigator!=='undefined'&&navigator.onLine===false
   throw new ChunkLoadError(offline
    ?'当前处于离线状态，无法加载页面组件；恢复网络后可重试，或刷新页面。|You appear to be offline and this page component could not load. Reconnect and retry, or refresh the page.|オフラインのためページコンポーネントを読み込めませんでした。ネットワーク回復後に再試行するか、ページを再読み込みしてください。'
    :'页面组件加载失败（可能因网络波动或站点已更新），请重试；如仍失败请刷新页面。|Failed to load page component (network error or site update). Retry, or refresh the page if it persists.|ページコンポーネントを読み込めませんでした（通信エラーまたはサイト更新の可能性があります）。再試行しても解決しない場合はページを再読み込みしてください。')
  }
  throw new ModuleExecError('页面组件初始化失败（模块运行错误，非网络问题）；请刷新页面，若问题持续请联系管理员。|Failed to initialize page component (module execution error, not a network issue). Refresh the page, or contact an administrator if it persists.|ページコンポーネントの初期化に失敗しました（通信エラーではなくモジュール実行エラーです）。ページを再読み込みし、解消しない場合は管理者へご連絡ください。')
 })
}
export function lazyMount(loader:(signal?:AbortSignal)=>Promise<HTMLElement>,signal?:AbortSignal){
 const box=div(h('div','loading',t('加载中…|Loading…|読み込み中…')))
 let mountSeq=0
 let attemptCtrl:AbortController|null=null
 const stopAttempt=()=>{
  mountSeq++
  if(attemptCtrl){attemptCtrl.abort();attemptCtrl=null}
 }
 signal?.addEventListener('abort',stopAttempt,{once:true})
 const canFocusBox=()=>{
  if(signal?.aborted||!box.isConnected||document.querySelector('dialog[open]'))return false
  const active=document.activeElement
  return !active||active===document.body||!active.isConnected||box.contains(active)
 }
 const run=(fromRetry=false)=>{
  if(signal?.aborted||(fromRetry&&!box.isConnected))return
  stopAttempt()
  const mySeq=mountSeq
  const ctrl=new AbortController()
  attemptCtrl=ctrl
  box.setAttribute('aria-busy','true')
  box.replaceChildren(h('div','loading',t('加载中…|Loading…|読み込み中…')))
  void loader(ctrl.signal).then(el=>{
   if(signal?.aborted||ctrl.signal.aborted||mySeq!==mountSeq||(fromRetry&&!box.isConnected))return
   box.setAttribute('aria-busy','false')
   box.replaceChildren(el)
   if(fromRetry&&canFocusBox()){
    const target=box.querySelector<HTMLElement>('button:not(:disabled),a[href],input:not(:disabled),select:not(:disabled),textarea:not(:disabled),[tabindex]:not([tabindex="-1"])')
    target?.focus({preventScroll:true})
   }
  },e=>{
   if(signal?.aborted||ctrl.signal.aborted||mySeq!==mountSeq||(fromRetry&&!box.isConnected))return
   box.setAttribute('aria-busy','false')
   const errEl=h('div','error',message(e))
   errEl.role='alert'
   const refreshBtn=btn(refreshPageLabel,()=>location.reload(),'primary')
   const retryBtn=isModuleExecError(e)?null:btn(retry,()=>run(true),'outline')
   box.replaceChildren(errEl,row(refreshBtn,retryBtn))
   const focusTarget=retryBtn||refreshBtn
   if(fromRetry&&focusTarget.isConnected&&canFocusBox()){
    focusTarget.focus({preventScroll:true})
   }
  })
 }
 run()
 return box
}
let notifReqSeq=0
const notifAppliedSeq=new Map<string,number>()
export const nextNotifSyncSeq=()=>++notifReqSeq
export const canApplyNotifSync=(uid:string,seq:number)=>seq>=(notifAppliedSeq.get(uid)||0)
export const markNotifSyncApplied=(uid:string,seq:number)=>{
 const prev=notifAppliedSeq.get(uid)||0
 if(seq>prev)notifAppliedSeq.set(uid,seq)
}
export function notifyUnreadChanged(uid:string,unread:number,extra?:{type?:'read'|'read_all'|'read_sync'|'sync';itemId?:string;refreshList?:boolean;seq?:number;source?:'local'|'sse'|'tab'|'poll'}){
 if(!uid||state.user?.id!==uid)return
 if(typeof extra?.seq==='number'){
  if(!canApplyNotifSync(uid,extra.seq))return
  markNotifSyncApplied(uid,extra.seq)
 }else{
  markNotifSyncApplied(uid,nextNotifSyncSeq())
 }
 const clean=Number.isFinite(unread)&&unread>0?Math.floor(unread):0
 state.user.unreadNotifications=clean
 window.dispatchEvent(new CustomEvent('notificationschanged',{detail:{uid,unread:clean,...extra}}))
}
export type NotifSyncMode='idle'|'sse'|'polling'|'reconnecting'
const notifChannelName='untitleddrive.notifications.v1'
const notifStorageKey='drive.notif.sync.v1'
const notifTabId=Math.random().toString(36).slice(2)+Date.now().toString(36)
const sseBackoffMs=[2000,5000,10000,20000,30000]
const sseConnectTimeoutMs=10000
const pollFallbackMs=30000
interface NotifCrossTabMessage{
 uid:string
 tabId:string
 type:'read'|'read_all'|'sync'|'logout'|'files'|'space'
 unread?:number
 itemId?:string
 reason?:string
 ts:number
}
export function isCursorId(raw:unknown):raw is string{
 return typeof raw==='string'&&/^[1-9]\d*$/.test(raw)
}
export function cursorGreater(a:string,b:string){
 if(!a)return false
 if(!b)return true
 return a.length!==b.length?a.length>b.length:a>b
}
export function fileReasonPriority(reason:string){
 return reason==='revoke'?5:reason==='share'?4:reason==='version'?3:reason==='change'?2:reason==='favorite'?1:0
}
function createNotificationSync(){
 let activeUid=''
 let activeRole=''
 // Single-item reads outlive route changes, but never a change of login context.
 let readSession:AbortController|null=null
 const endReadSession=()=>{readSession?.abort();readSession=null}
 let mode:NotifSyncMode='idle'
 let es:EventSource|null=null
 let bc:BroadcastChannel|null=null
 let reconnectTimer=0
 let connectTimer=0
 let pollTimer=0
 let coalesceTimer=0
 let fileCoalesceTimer=0
 let failCount=0
 let lastKnownId=''
 let lastChangeId=''
 let lastDeliveredChangeId=''
 let lastQueuedChangeId=''
 let lastListingCatchUpCursor=''
 let pendingCatchUpTarget=''
 let changeCursorReady=false
 let wasDisconnected=false
 let checkingAuth=false
 let syncingChanges=false
 let pendingChangeSync=false
 let pendingChangeForce=false
 let pendingChangeSource:'sse'|'poll'='poll'
 let pendingChangeFallbackCursor=''
 let syncGen=0
 let connGen=0
 let lastVisibilityCheckAt=0
 let pageHidden=false
 let changeReqCtrl:AbortController|null=null
 let probeReqCtrl:AbortController|null=null
 let authReqCtrl:AbortController|null=null
 let pendingFileSync:{reason:string;resync:boolean;source:'sse'|'tab'|'poll';targetCursor:string;force?:boolean;opaque?:boolean}|null=null
 let listenersBound=false

 const abortInflightSync=()=>{
  if(changeReqCtrl){changeReqCtrl.abort();changeReqCtrl=null}
  if(probeReqCtrl){probeReqCtrl.abort();probeReqCtrl=null}
  if(authReqCtrl){authReqCtrl.abort();authReqCtrl=null}
 }

 const setMode=(next:NotifSyncMode)=>{
  if(mode===next)return
  mode=next
  window.dispatchEvent(new CustomEvent('notificationssyncstate',{detail:{uid:activeUid,mode}}))
 }
 const clearConnectTimer=()=>{
  if(connectTimer){clearTimeout(connectTimer);connectTimer=0}
 }
 const clearTimers=()=>{
  clearConnectTimer()
  if(reconnectTimer){clearTimeout(reconnectTimer);reconnectTimer=0}
  if(pollTimer){clearInterval(pollTimer);pollTimer=0}
  if(coalesceTimer){clearTimeout(coalesceTimer);coalesceTimer=0}
  if(fileCoalesceTimer){clearTimeout(fileCoalesceTimer);fileCoalesceTimer=0}
  if(pendingFileSync?.force)lastListingCatchUpCursor=''
  pendingFileSync=null
 }
 const closeES=()=>{
  clearConnectTimer()
  if(es){try{es.close()}catch{};es=null}
 }
 const dispatchRefresh=(uid:string,source?:'sse'|'tab'|'poll',unread?:number)=>{
  if(!uid||uid!==activeUid||state.user?.id!==uid)return
  if(typeof unread==='number'&&Number.isSafeInteger(unread)&&unread>=0){
   notifyUnreadChanged(uid,unread,{refreshList:true,source})
  }else{
   markNotifSyncApplied(uid,nextNotifSyncSeq())
   window.dispatchEvent(new CustomEvent('notificationschanged',{detail:{uid,sync:true,refreshList:true,source}}))
  }
 }
 const dispatchFilesChanged=(uid:string,detail:{remote:boolean;resync:boolean;reason:string;source:'sse'|'tab'|'poll';targetCursor?:string;opaque?:boolean})=>{
  if(!uid||uid!==activeUid||state.user?.id!==uid)return
  const targetCursor=isCursorId(detail.targetCursor)?detail.targetCursor:''
  let settled=false
  const ack=(ok:boolean,appliedCursor?:string)=>{
   if(settled)return
   settled=true
   if(uid!==activeUid||state.user?.id!==uid)return
   if(!ok){
    lastListingCatchUpCursor=''
    return
   }
   const applied=isCursorId(appliedCursor)?appliedCursor:''
   if(detail.resync){
    if(applied){
     changeCursorReady=true
     lastChangeId=applied
     if(cursorGreater(applied,lastDeliveredChangeId))lastDeliveredChangeId=applied
     if(pendingCatchUpTarget&&!cursorGreater(pendingCatchUpTarget,applied))pendingCatchUpTarget=''
    }else if(targetCursor){
     changeCursorReady=true;lastChangeId=targetCursor
     if(pendingCatchUpTarget&&!cursorGreater(pendingCatchUpTarget,targetCursor))pendingCatchUpTarget=''
    }else{
     changeCursorReady=true;lastChangeId=''
     pendingCatchUpTarget=''
    }
    return
   }
   if(applied){
    advanceChangeCursor(applied)
    if(cursorGreater(applied,lastDeliveredChangeId))lastDeliveredChangeId=applied
    if(pendingCatchUpTarget&&!cursorGreater(pendingCatchUpTarget,applied))pendingCatchUpTarget=''
    return
   }
   if(targetCursor){
    advanceChangeCursor(targetCursor)
    if(pendingCatchUpTarget&&!cursorGreater(pendingCatchUpTarget,targetCursor))pendingCatchUpTarget=''
   }
  }
  const payload={uid,remote:detail.remote,resync:detail.resync,reason:detail.reason,source:detail.source,targetCursor,opaque:Boolean(detail.opaque),handled:false,ack}
  window.dispatchEvent(new CustomEvent('fileschanged',{detail:payload}))
  if(!payload.handled){pendingCatchUpTarget='';ack(true)}
 }
 const scheduleFileSync=(uid:string,reason:string,resync:boolean,source:'sse'|'tab'|'poll',targetCursor='',force=false)=>{
  if(!uid||uid!==activeUid||state.user?.id!==uid)return
  const cleanCursor=isCursorId(targetCursor)?targetCursor:''
  const isOpaque=!cleanCursor&&!resync
  if(cleanCursor&&cursorGreater(cleanCursor,lastQueuedChangeId))lastQueuedChangeId=cleanCursor
  if(!pendingFileSync){
   pendingFileSync={reason:reason||'change',resync,source,targetCursor:cleanCursor,force,opaque:isOpaque}
  }else{
   if(resync&&!pendingFileSync.resync){
    pendingFileSync.resync=true
    if(cleanCursor)pendingFileSync.targetCursor=cleanCursor
   }else{
    if(resync)pendingFileSync.resync=true
    if(cleanCursor&&cursorGreater(cleanCursor,pendingFileSync.targetCursor))pendingFileSync.targetCursor=cleanCursor
   }
   if(force)pendingFileSync.force=true
   if(isOpaque)pendingFileSync.opaque=true
   if(fileReasonPriority(reason)>fileReasonPriority(pendingFileSync.reason))pendingFileSync.reason=reason
   pendingFileSync.source=source
  }
  const urgent=pendingFileSync.resync||pendingFileSync.reason==='revoke'||pendingFileSync.reason==='share'
  if(urgent){
   if(fileCoalesceTimer){clearTimeout(fileCoalesceTimer);fileCoalesceTimer=0}
   const next=pendingFileSync
   pendingFileSync=null
   dispatchFilesChanged(uid,{remote:true,resync:next.resync,reason:next.reason,source:next.source,targetCursor:next.targetCursor,opaque:next.opaque})
   return
  }
  if(fileCoalesceTimer)return
  fileCoalesceTimer=window.setTimeout(()=>{
   fileCoalesceTimer=0
   const next=pendingFileSync
   pendingFileSync=null
   if(!next)return
   if(!next.force&&!next.opaque&&!next.resync&&next.reason!=='revoke'&&next.reason!=='share'&&next.targetCursor&&!cursorGreater(next.targetCursor,lastChangeId))return
   dispatchFilesChanged(uid,{remote:true,resync:next.resync,reason:next.reason,source:next.source,targetCursor:next.targetCursor,opaque:next.opaque})
  },200)
 }
 const advanceChangeCursor=(raw:unknown):boolean=>{
  if(!isCursorId(raw))return false
  changeCursorReady=true
  if(cursorGreater(raw,lastChangeId)){
   lastChangeId=raw
   return true
  }
  return false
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
  const myGen=syncGen
  const nSeq=nextNotifSyncSeq()
  if(authReqCtrl){authReqCtrl.abort();authReqCtrl=null}
  const ctrl=new AbortController()
  authReqCtrl=ctrl
  try{
   const fresh=await api<User>('/me','GET',undefined,ctrl.signal)
   if(myGen!==syncGen||ctrl.signal.aborted||expectedUid!==activeUid)return
   if(fresh.id!==expectedUid||fresh.role!==expectedRole){
    const switchedUser=fresh.id!==expectedUid
    stop()
    if(switchedUser){
     stopMiniPlayers(fresh.id)
     window.dispatchEvent(new Event('accountchanged'))
     try{sessionStorage.removeItem('drive.notice')}catch{}
    }
    state.user=fresh
    if(switchedUser)syncTheme()
    state.refresh()
    return
   }
   if(typeof fresh.unreadNotifications==='number')notifyUnreadChanged(expectedUid,fresh.unreadNotifications,{seq:nSeq})
   if(!es&&!pageHidden&&!pollTimer&&!reconnectTimer){
    connectSSE()
   }
  }catch(e){
   if(myGen!==syncGen||ctrl.signal.aborted)return
   if(e instanceof ApiError&&e.status===401){
    stop()
    window.dispatchEvent(new Event('expired'))
   }
  }finally{
   if(authReqCtrl===ctrl)authReqCtrl=null
   if(myGen===syncGen)checkingAuth=false
  }
 }
 const probeUnreadOnce=async(expectedUid:string,refreshList:boolean):Promise<boolean>=>{
  if(!expectedUid||expectedUid!==activeUid||state.user?.id!==expectedUid)return false
  const myGen=syncGen
  const nSeq=nextNotifSyncSeq()
  if(probeReqCtrl){probeReqCtrl.abort();probeReqCtrl=null}
  const ctrl=new AbortController()
  probeReqCtrl=ctrl
  try{
   const r=await api('/notifications?limit=1','GET',undefined,ctrl.signal)
   if(myGen!==syncGen||ctrl.signal.aborted||expectedUid!==activeUid||state.user?.id!==expectedUid)return false
   if(!canApplyNotifSync(expectedUid,nSeq))return true
   const items:Data[]=Array.isArray(r?.items)?r.items:[]
   const topId=items[0]?.id?String(items[0].id):''
   const changed=Boolean(isCursorId(topId)&&cursorGreater(topId,lastKnownId))
   if(changed)lastKnownId=topId
   if(typeof r?.unread==='number'&&Number.isSafeInteger(r.unread)&&r.unread>=0){
    const prevKnown=typeof state.user?.unreadNotifications==='number'?state.user.unreadNotifications:-1
    const unreadChanged=prevKnown>=0&&r.unread!==prevKnown
    if(refreshList||changed||unreadChanged)notifyUnreadChanged(expectedUid,r.unread,{refreshList:true,seq:nSeq,source:'poll'})
    else notifyUnreadChanged(expectedUid,r.unread,{seq:nSeq,source:'poll'})
   }
   return true
  }catch(e){
   if(myGen!==syncGen||ctrl.signal.aborted)return false
   if(e instanceof ApiError&&e.status===401){
    stop()
    return false
   }
   return false
  }finally{
   if(probeReqCtrl===ctrl)probeReqCtrl=null
  }
 }
 const syncChangesOnce=async(expectedUid:string,source:'sse'|'poll',forceRefresh=false,fallbackCursor=''):Promise<'unchanged'|'changed'|'error'>=>{
  if(!expectedUid||expectedUid!==activeUid||state.user?.id!==expectedUid)return 'error'
  const cleanFallback=isCursorId(fallbackCursor)?fallbackCursor:''
  if(syncingChanges){
   pendingChangeSync=true
   if(forceRefresh){
    pendingChangeForce=true
    pendingChangeSource=source
    if(cleanFallback&&cursorGreater(cleanFallback,pendingChangeFallbackCursor))pendingChangeFallbackCursor=cleanFallback
   }
   return 'unchanged'
  }
  syncingChanges=true
  const myGen=syncGen
  const ctrl=new AbortController()
  changeReqCtrl=ctrl
  try{
   const hadBaseline=changeCursorReady
   let cursor=lastChangeId||'0'
   let readCursor=''
   let resyncTarget=''
   let gotDelta=false
   let needResync=false
   let bestReason='change'
   for(let page=0;page<5;page++){
    const r=await api('/changes?after='+id(cursor),'GET',undefined,ctrl.signal)
    if(myGen!==syncGen||ctrl.signal.aborted||expectedUid!==activeUid||state.user?.id!==expectedUid)return 'error'
    if(!hadBaseline&&page===0){
     changeCursorReady=true
     const latest=isCursorId(r.latest)?r.latest:isCursorId(r.cursor)?r.cursor:''
     if(forceRefresh){
      scheduleFileSync(expectedUid,'change',Boolean(r.resync),source,latest,true)
      return 'changed'
     }
     if(latest)advanceChangeCursor(latest)
     return 'unchanged'
    }
    if(r.resync===true){
     changeCursorReady=true
     const nextTarget=isCursorId(r.cursor)?r.cursor:isCursorId(r.latest)?r.latest:''
     lastDeliveredChangeId=nextTarget
     lastQueuedChangeId=nextTarget
     pendingCatchUpTarget=''
     scheduleFileSync(expectedUid,'change',true,source,nextTarget,true)
     return 'changed'
    }
    const items:Data[]=Array.isArray(r.items)?r.items:[]
    if(items.length>0){
     gotDelta=true
     for(const item of items){
      const act=String(item?.action||'')
      if(act==='share-revoke'||act==='share-revoked'){
       bestReason='revoke'
       needResync=true
      }else if((act==='share'||act==='share-update')&&fileReasonPriority('share')>fileReasonPriority(bestReason)){
       bestReason='share'
      }else if(act==='version'&&fileReasonPriority('version')>fileReasonPriority(bestReason)){
       bestReason='version'
      }else if((act==='favorite'||act==='unfavorite')&&fileReasonPriority('favorite')>fileReasonPriority(bestReason)){
       bestReason='favorite'
      }
     }
    }
    const nextCursor=isCursorId(r.cursor)?r.cursor:''
    if(nextCursor){
     readCursor=nextCursor
     cursor=nextCursor
    }
    if(r.hasMore!==true)break
    if(page===4||!nextCursor){
     resyncTarget=isCursorId(r.latest)?r.latest:readCursor
     needResync=true
     break
    }
   }
   const commitCursor=needResync?(resyncTarget||readCursor):readCursor
   if(gotDelta||needResync||forceRefresh){
    scheduleFileSync(expectedUid,bestReason,needResync,source,commitCursor,forceRefresh)
    return 'changed'
   }
   if(commitCursor){
    advanceChangeCursor(commitCursor)
   }
   return 'unchanged'
  }catch(e){
   if(myGen!==syncGen||ctrl.signal.aborted)return 'error'
   if(e instanceof ApiError&&e.status===401){
    stop()
    return 'error'
   }
   return 'error'
  }finally{
   if(changeReqCtrl===ctrl)changeReqCtrl=null
   if(myGen===syncGen){
    syncingChanges=false
    if(pendingChangeSync&&expectedUid===activeUid&&state.user?.id===expectedUid){
     const nextForce=pendingChangeForce
     const nextSource=nextForce?pendingChangeSource:source
     const nextFallback=nextForce?pendingChangeFallbackCursor:''
     pendingChangeSync=false
     pendingChangeForce=false
     pendingChangeSource='poll'
     pendingChangeFallbackCursor=''
     const followConn=connGen
     void syncChangesOnce(expectedUid,nextSource,nextForce,nextFallback).then(res=>{
      if(nextForce&&res==='error'&&followConn===connGen&&activeUid===expectedUid&&state.user?.id===expectedUid){
       scheduleFileSync(expectedUid,'change',true,nextSource,nextFallback,true)
      }
     })
    }
   }
  }
 }
 const startPolling=()=>{
  if(!activeUid||pollTimer)return
  if(mode!=='reconnecting')setMode('polling')
  pollTimer=window.setInterval(()=>{
   if(!activeUid||document.hidden||navigator.onLine===false)return
   void probeUnreadOnce(activeUid,false)
   void syncChangesOnce(activeUid,'poll',false)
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
  pageHidden=false
  if(reconnectTimer){clearTimeout(reconnectTimer);reconnectTimer=0}
  const myConn=++connGen
  if(typeof EventSource==='undefined'){
   void syncChangesOnce(activeUid,'poll',false)
   startPolling()
   return
  }
  closeES()
  const myUid=activeUid
  const myRole=activeRole
  const qs=new URLSearchParams({files:'1'})
  if(lastKnownId)qs.set('after',lastKnownId)
  if(lastChangeId)qs.set('afterChange',lastChangeId)
  else if(changeCursorReady)qs.set('afterChange','0')
  const url=base+'/notifications/stream?'+qs.toString()
  let stream:EventSource
  try{
   stream=new EventSource(url,{withCredentials:true})
  }catch{
   void syncChangesOnce(myUid,'poll',false)
   startPolling()
   return
  }
  es=stream
  let readyReceived=false
  connectTimer=window.setTimeout(()=>{
   connectTimer=0
   if(es!==stream||myConn!==connGen||readyReceived||activeUid!==myUid||state.user?.id!==myUid)return
   closeES()
   wasDisconnected=true
   setMode('reconnecting')
   startPolling()
   scheduleReconnect()
   void probeUnreadOnce(myUid,false)
   void syncChangesOnce(myUid,'poll',!changeCursorReady||Boolean(pendingCatchUpTarget),pendingCatchUpTarget)
  },sseConnectTimeoutMs)
  stream.addEventListener('ready',ev=>{
   if(es!==stream||activeUid!==myUid||state.user?.id!==myUid){try{stream.close()}catch{};return}
   readyReceived=true
   clearConnectTimer()
   let d:Data={}
   try{d=JSON.parse((ev as MessageEvent).data||'{}')}catch{return}
   if(d.uid&&String(d.uid)!==myUid){
    closeES()
    void verifyAuthAndSession(myUid,myRole)
    return
   }
   if(d.role&&state.user?.role&&String(d.role)!==state.user.role){
    closeES()
    void verifyAuthAndSession(myUid,myRole)
    return
   }
   const wasDisconn=wasDisconnected
   const prevId=lastKnownId
   const nextId=isCursorId(d.latestId)?d.latestId:''
   if(nextId&&cursorGreater(nextId,lastKnownId))lastKnownId=nextId
   const needCatchUp=wasDisconn||d.missed===true||Boolean(prevId&&nextId&&cursorGreater(nextId,prevId))
   const prevChangeId=lastChangeId
   const hadChangeBaseline=changeCursorReady
   const nextChangeId=isCursorId(d.latestChangeId)?d.latestChangeId:''
   const changesResync=d.changesResync===true
   if(changesResync){
    lastDeliveredChangeId=nextChangeId
    lastQueuedChangeId=nextChangeId
    pendingCatchUpTarget=''
   }else if(nextChangeId&&cursorGreater(nextChangeId,lastDeliveredChangeId)){
    lastDeliveredChangeId=nextChangeId
   }
   const catchUpTarget=cursorGreater(pendingCatchUpTarget,nextChangeId)?pendingCatchUpTarget:nextChangeId
   const needChangeCatchUp=!changesResync&&(d.changesMissed===true||Boolean(pendingCatchUpTarget)||(hadChangeBaseline&&cursorGreater(nextChangeId,prevChangeId)))
   wasDisconnected=false
   failCount=0
   stopPolling()
   setMode('sse')
   if(typeof d.unread==='number'&&Number.isSafeInteger(d.unread)&&d.unread>=0){
    const prevKnown=typeof state.user?.unreadNotifications==='number'?state.user.unreadNotifications:-1
    const unreadChanged=prevKnown>=0&&d.unread!==prevKnown
    notifyUnreadChanged(myUid,d.unread,{refreshList:needCatchUp||unreadChanged,source:'sse'})
   }else if(needCatchUp){
    dispatchRefresh(myUid,'sse')
   }
   if(changesResync||(wasDisconn&&!hadChangeBaseline)){
    changeCursorReady=true
    scheduleFileSync(myUid,'change',true,'sse',nextChangeId,true)
   }else if(needChangeCatchUp){
    changeCursorReady=true
    void syncChangesOnce(myUid,'sse',true,catchUpTarget).then(res=>{
     if(res==='error'&&myConn===connGen&&activeUid===myUid&&state.user?.id===myUid){
      scheduleFileSync(myUid,'change',true,'sse',catchUpTarget,true)
     }
    })
   }else{
    changeCursorReady=true
    if(nextChangeId)advanceChangeCursor(nextChangeId)
    if(wasDisconn){
     window.dispatchEvent(new CustomEvent('spacechanged',{detail:{uid:myUid,remote:true,source:'sse'}}))
    }
   }
  })
  stream.addEventListener('notification',ev=>{
   if(es!==stream||activeUid!==myUid||state.user?.id!==myUid)return
   let d:Data={}
   try{d=JSON.parse((ev as MessageEvent).data||'{}')}catch{return}
   if(d.uid&&String(d.uid)!==myUid){
    closeES()
    void verifyAuthAndSession(myUid,myRole)
    return
   }
   if(isCursorId(d.latestId)&&cursorGreater(d.latestId,lastKnownId)){
    lastKnownId=d.latestId
   }
   if(d.reason==='read'&&typeof d.unread==='number'&&Number.isSafeInteger(d.unread)&&d.unread>=0){
    notifyUnreadChanged(myUid,d.unread,{type:'read_sync',refreshList:true,source:'sse'})
    return
   }
   markNotifSyncApplied(myUid,nextNotifSyncSeq())
   scheduleCoalescedRefresh(myUid,'sse')
  })
  stream.addEventListener('files',ev=>{
   if(es!==stream||activeUid!==myUid||state.user?.id!==myUid)return
   let d:Data={}
   try{d=JSON.parse((ev as MessageEvent).data||'{}')}catch{return}
   if(d.uid&&String(d.uid)!==myUid){
    closeES()
    void verifyAuthAndSession(myUid,myRole)
    return
   }
   const latestCursor=isCursorId(d.latestChangeId)?d.latestChangeId:''
   if(latestCursor&&cursorGreater(latestCursor,lastDeliveredChangeId))lastDeliveredChangeId=latestCursor
   const queuedCursor=pendingFileSync?.targetCursor||''
   const newerThanConfirmed=!latestCursor||cursorGreater(latestCursor,lastChangeId)
   const newerThanQueued=!latestCursor||!queuedCursor||cursorGreater(latestCursor,queuedCursor)
   const resync=d.resync===true
   const reason=typeof d.reason==='string'&&d.reason?d.reason:'change'
   const higherReason=Boolean(pendingFileSync&&fileReasonPriority(reason)>fileReasonPriority(pendingFileSync.reason))
   if(resync||reason==='revoke'||reason==='share'||higherReason||(newerThanConfirmed&&newerThanQueued)){
    scheduleFileSync(myUid,reason,resync,'sse',latestCursor)
   }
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
   startPolling()
   scheduleReconnect()
   void probeUnreadOnce(myUid,false)
   void syncChangesOnce(myUid,'poll',Boolean(pendingCatchUpTarget),pendingCatchUpTarget)
  }
 }
 const handleCrossTab=(raw:unknown)=>{
  if(!raw||typeof raw!=='object')return
  const msg=raw as Partial<NotifCrossTabMessage>
  if(!msg.uid||msg.tabId===notifTabId)return
  if(!activeUid||msg.uid!==activeUid||state.user?.id!==activeUid)return
  if(msg.type==='logout'){
   endReadSession()
   closeES()
   clearTimers()
   setMode('idle')
   void verifyAuthAndSession(activeUid,activeRole)
   return
  }
  if((msg.type==='read'||msg.type==='read_all')&&typeof msg.unread==='number'&&Number.isSafeInteger(msg.unread)&&msg.unread>=0){
   notifyUnreadChanged(activeUid,msg.unread,{type:msg.type,itemId:msg.itemId,source:'tab'})
   return
  }
  if(msg.type==='files'){
   const reason=typeof msg.reason==='string'&&msg.reason?msg.reason:'change'
   scheduleFileSync(activeUid,reason,false,'tab')
   return
  }
  if(msg.type==='space'){
   window.dispatchEvent(new CustomEvent('spacechanged',{detail:{uid:activeUid,remote:true,source:'tab'}}))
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
  if(typeof navigator!=='undefined'&&navigator.onLine===false){
   pageHidden=false
   wasDisconnected=true
   closeES()
   stopPolling()
   if(reconnectTimer){clearTimeout(reconnectTimer);reconnectTimer=0}
   setMode('reconnecting')
   return
  }
  if(typeof EventSource!=='undefined'){
   if(!es||es.readyState===EventSource.CLOSED){
    lastVisibilityCheckAt=Date.now()
    if(reconnectTimer){clearTimeout(reconnectTimer);reconnectTimer=0}
    wasDisconnected=true
    failCount=0
    connectSSE()
    return
   }
   if(es.readyState===EventSource.CONNECTING)return
  }
  const now=Date.now()
  if(es&&now-lastVisibilityCheckAt<1000)return
  lastVisibilityCheckAt=now
  const myUid=activeUid
  const myConn=connGen
  const beforeDelivered=cursorGreater(lastDeliveredChangeId,lastChangeId)?lastDeliveredChangeId:lastChangeId
  const forcePending=Boolean(pendingCatchUpTarget)
  const pendingFallback=pendingCatchUpTarget
  void probeUnreadOnce(myUid,false)
  void syncChangesOnce(myUid,'poll',forcePending,pendingFallback).then(res=>{
   if(res==='changed'&&es&&myConn===connGen&&activeUid===myUid&&state.user?.id===myUid){
    const afterKnown=pendingFileSync?.targetCursor||(cursorGreater(lastQueuedChangeId,lastChangeId)?lastQueuedChangeId:lastChangeId)
    const latestDelivered=cursorGreater(lastDeliveredChangeId,beforeDelivered)?lastDeliveredChangeId:beforeDelivered
    if(afterKnown&&cursorGreater(afterKnown,latestDelivered)){
     wasDisconnected=true
     failCount=0
     connectSSE()
    }
   }
  })
 }
 const onOffline=()=>{
  if(!activeUid)return
  syncGen++
  connGen++
  wasDisconnected=true
  checkingAuth=false
  syncingChanges=false
  pendingChangeSync=false
  pendingChangeForce=false
  pendingChangeSource='poll'
  pendingChangeFallbackCursor=''
  lastListingCatchUpCursor=''
  closeES()
  clearTimers()
  abortInflightSync()
  setMode('reconnecting')
 }
 const onOnline=()=>{
  if(!activeUid||state.user?.id!==activeUid)return
  pageHidden=false
  wasDisconnected=true
  lastVisibilityCheckAt=Date.now()
  if(typeof EventSource!=='undefined'){
   if(reconnectTimer){clearTimeout(reconnectTimer);reconnectTimer=0}
   failCount=0
   connectSSE()
  }else{
   void probeUnreadOnce(activeUid,true)
   void syncChangesOnce(activeUid,'poll',!changeCursorReady||Boolean(pendingCatchUpTarget),pendingCatchUpTarget)
   startPolling()
  }
 }
 const onPageHide=()=>{
  endReadSession()
  if(!activeUid)return
  pageHidden=true
  syncGen++
  connGen++
  wasDisconnected=true
  checkingAuth=false
  syncingChanges=false
  pendingChangeSync=false
  pendingChangeForce=false
  pendingChangeSource='poll'
  pendingChangeFallbackCursor=''
  lastListingCatchUpCursor=''
  closeES()
  clearTimers()
  abortInflightSync()
 }
 const onPageShow=(ev:PageTransitionEvent)=>{
  if(!ev.persisted||!activeUid||state.user?.id!==activeUid)return
  lastVisibilityCheckAt=Date.now()
  if(typeof navigator!=='undefined'&&navigator.onLine===false){
   pageHidden=false
   wasDisconnected=true
   closeES()
   stopPolling()
   if(reconnectTimer){clearTimeout(reconnectTimer);reconnectTimer=0}
   setMode('reconnecting')
   return
  }
  if(typeof EventSource!=='undefined'){
   if(!pageHidden&&es&&es.readyState!==EventSource.CLOSED)return
   pageHidden=false
   wasDisconnected=true
   failCount=0
   if(reconnectTimer){clearTimeout(reconnectTimer);reconnectTimer=0}
   connectSSE()
  }else{
   if(!pageHidden&&pollTimer)return
   pageHidden=false
   wasDisconnected=true
   failCount=0
   void probeUnreadOnce(activeUid,true)
   void syncChangesOnce(activeUid,'poll',!changeCursorReady||Boolean(pendingCatchUpTarget),pendingCatchUpTarget)
   startPolling()
  }
 }
 const bindGlobalListeners=()=>{
  if(listenersBound)return
  listenersBound=true
  window.addEventListener('storage',onStorage)
  document.addEventListener('visibilitychange',onVisibility)
  window.addEventListener('online',onOnline)
  window.addEventListener('offline',onOffline)
  window.addEventListener('pagehide',onPageHide)
  window.addEventListener('pageshow',onPageShow)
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
  window.removeEventListener('offline',onOffline)
  window.removeEventListener('pagehide',onPageHide)
  window.removeEventListener('pageshow',onPageShow)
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
  endReadSession()
  syncGen++
  connGen++
  abortInflightSync()
  closeES()
  clearTimers()
  unbindGlobalListeners()
  activeUid=''
  activeRole=''
  lastKnownId=''
  lastChangeId=''
  lastDeliveredChangeId=''
  lastQueuedChangeId=''
  lastListingCatchUpCursor=''
  pendingCatchUpTarget=''
  lastVisibilityCheckAt=0
  pageHidden=false
  changeCursorReady=false
  failCount=0
  wasDisconnected=false
  checkingAuth=false
  syncingChanges=false
  pendingChangeSync=false
  pendingChangeForce=false
  pendingChangeSource='poll'
  pendingChangeFallbackCursor=''
  setMode('idle')
 }
 return {
  ensure(uid:string,role:string){
   if(!uid){stop();return}
   if(activeUid===uid&&activeRole===role){
    if((!es||es.readyState===EventSource.CLOSED)&&!pollTimer&&!reconnectTimer)connectSSE()
    return
   }
   stop()
   activeUid=uid
   activeRole=role
   bindGlobalListeners()
   connectSSE()
  },
  stop,
  readSignal(uid:string){
   if(!uid||uid!==activeUid||state.user?.id!==uid||pageHidden)return
   return (readSession??=new AbortController()).signal
  },
  reconcileRead(uid:string){
   if(uid!==activeUid||state.user?.id!==uid)return
   dispatchRefresh(uid)
   emitCrossTab({uid,tabId:notifTabId,type:'sync',ts:Date.now()})
  },
  async withSessionRotation<T>(fn:()=>Promise<T>):Promise<T>{
   endReadSession()
   const prevUid=activeUid
   closeES()
   clearTimers()
   try{
    return await fn()
   }finally{
    if(prevUid&&activeUid===prevUid&&state.user?.id===prevUid&&!pageHidden){
     connectSSE()
    }
   }
  },
  getMode():NotifSyncMode{return mode},
  noteListingCursor(uid:string,rawCursor:unknown,fromInitial=false){
   if(!uid||uid!==activeUid||state.user?.id!==uid)return
   const raw=typeof rawCursor==='string'?rawCursor.trim():''
   if(raw!=='0'&&!isCursorId(raw))return
   const norm=raw==='0'?'':raw
   if(!changeCursorReady){
    changeCursorReady=true
    if(norm)lastChangeId=norm
    if(norm&&cursorGreater(norm,lastDeliveredChangeId))lastDeliveredChangeId=norm
    return
   }
   if(norm&&cursorGreater(norm,lastChangeId)){
    lastChangeId=norm
    if(cursorGreater(norm,lastDeliveredChangeId))lastDeliveredChangeId=norm
   }
   if(lastListingCatchUpCursor&&norm&&!cursorGreater(lastListingCatchUpCursor,norm)){
    lastListingCatchUpCursor=''
   }
   if(pendingCatchUpTarget&&norm&&!cursorGreater(pendingCatchUpTarget,norm)){
    pendingCatchUpTarget=''
   }
   if(pendingFileSync?.force&&pendingFileSync.targetCursor&&norm&&!cursorGreater(pendingFileSync.targetCursor,norm)){
    pendingFileSync.force=false
   }
   const target=cursorGreater(lastDeliveredChangeId,lastChangeId)?lastDeliveredChangeId:lastChangeId
   if(fromInitial&&target&&cursorGreater(target,norm)){
    if(cursorGreater(target,pendingCatchUpTarget))pendingCatchUpTarget=target
    if(lastListingCatchUpCursor!==target){
     lastListingCatchUpCursor=target
     scheduleFileSync(uid,'change',false,'sse',target,true)
    }
   }
  },
  broadcastRead(uid:string,unread:number,itemId?:string){
   if(!uid||state.user?.id!==uid)return
   emitCrossTab({uid,tabId:notifTabId,type:itemId?'read':'read_all',unread,itemId,ts:Date.now()})
  },
  broadcastFilesChanged(uid:string,reason?:string){
   if(!uid||state.user?.id!==uid)return
   emitCrossTab({uid,tabId:notifTabId,type:'files',...(reason?{reason}:{}),ts:Date.now()})
  },
  broadcastSpaceChanged(uid:string){
   if(!uid||state.user?.id!==uid)return
   emitCrossTab({uid,tabId:notifTabId,type:'space',ts:Date.now()})
  },
  broadcastLogout(uid:string){
   if(!uid)return
   emitCrossTab({uid,tabId:notifTabId,type:'logout',ts:Date.now()})
  }
 }
}
export const notifSync=createNotificationSync()
let spaceReqSeq=0
const spaceAppliedSeq=new Map<string,number>()
export const nextSpaceSyncSeq=()=>++spaceReqSeq
export const canApplySpaceSync=(uid:string,seq:number)=>seq>=(spaceAppliedSeq.get(uid)||0)
export const markSpaceSyncApplied=(uid:string,seq:number)=>{
 const prev=spaceAppliedSeq.get(uid)||0
 if(seq>prev)spaceAppliedSeq.set(uid,seq)
}
