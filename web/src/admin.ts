// SPDX-License-Identifier: AGPL-3.0-only
import {ApiError,localURL, api, post, patch, del, list, id, query, type Data} from './api'
import {
  h, div, row, card, btn, link, go, topErrorForm, input, select, field,
  itemField, title, hint, t, lang, state, toast, fail, load, modal, ask, confirmAssetAction, isUncertainResponse, message,
  copyStrict, trackIme, facts, date, size, pages, labels, statusName, closeText, save, remove, back, empty,
  retry, done, refresh, userAvatar, adminPages, normalizeLangCode, syncTheme, colors,
  saveProxyWarn, readProxyWarn, clearProxyWarn, hasSetupOutcomeHint, registerUnsavedGuard, syncUnsavedBeforeUnload, confirmLeaveIfUnsaved,
  validateDisplayNameInput, lazyChunk, lazyMount, type PageLang, type Child, type Action
} from './ui'

import {backupDirHint,backupSameDiskNotice,backupSeparationUnknownNotice,backupSeparateFsNotice} from './backup_notices'
import {migrationPicker,migrationTraffic,migrationETA,scopeLabel,scopeText,matchesScope,migrationSkips,endedWithSkips,type MigrationScope} from './migration_scope'
export {adminPages}
const transfersLabel='远端传输|Remote transfers|リモート転送'
let permOpenSeq=0
const openPermissions=(uids:string[],opts?:{subject?:HTMLElement;onDone?:()=>unknown;signal?:AbortSignal})=>{
 const mySeq=++permOpenSeq
 return lazyChunk(()=>import('./access')).then(m=>{
  if(mySeq!==permOpenSeq||opts?.signal?.aborted||document.querySelector('dialog[open]'))return
  return m.permissions(uids,opts)
 })
}
let transfersOpenSeq=0
let activePoolAsyncCancel:(()=>void)|null=null
const cancelPendingTransfers=()=>{transfersOpenSeq++}
const openTransfers=(poolId='',opts?:{poolName?:string;signal?:AbortSignal})=>{
 activePoolAsyncCancel?.()
 const mySeq=++transfersOpenSeq
 const openDlgs=document.querySelectorAll<HTMLDialogElement>('dialog[open]')
 const baseTopDlg=openDlgs[openDlgs.length-1]||null
 void lazyChunk(()=>import('./operations')).then(m=>{
  if(mySeq!==transfersOpenSeq||opts?.signal?.aborted)return
  const nowDlgs=document.querySelectorAll<HTMLDialogElement>('dialog[open]')
  const curTopDlg=nowDlgs[nowDlgs.length-1]||null
  if(curTopDlg&&curTopDlg!==baseTopDlg&&!curTopDlg.classList.contains('transfersDlg'))return
  m.transfers(poolId,opts)
 }).catch(e=>{
  if(mySeq!==transfersOpenSeq||opts?.signal?.aborted)return
  fail(e)
 })
}
const root=()=>state.user?.role==='superadmin'
const smtpEnabled=()=>typeof state.user?.emailVerificationAvailable==='boolean'?state.user.emailVerificationAvailable:Boolean(state.site.emailReset)
const roles={user:'用户|User|ユーザー',admin:'管理员|Administrator|管理者',superadmin:'超级管理员|Super admin|最高管理者'}
const policies:Data={
 versionDays:'按天保留全部版本（天，0 关闭）|Retain all versions within N days (0 = off)|指定日数内の全バージョン保持（日・0 は無効）',
 uploadDays:'未完成上传最长保留天数|Upload session limit (days)|未完了アップロード保持日数',
 packMiB:'小文件打包阈值（MiB）|Small-file pack threshold (MiB)|小ファイル梱包しきい値（MiB）',
 intervalHours:'备份间隔（小时）|Backup interval (hours)|バックアップ間隔（時間）',
 retainDays:'保留天数|Retention (days)|保持日数',
 monthlyBytes:'按所有者月流量上限（0 不限）|Per-owner monthly traffic limit (0 = unlimited)|所有者ごとの月間転送量上限（0 は無制限）',
 bytesPerSecond:'全站单连接限速（0 不限）|Site-wide per-connection speed limit (0 = unlimited)|サイト全体の接続速度上限（0 は無制限）',
 blockHotlink:'阻止外站引用（白名单留空时仅允许本站来源）|Block hotlinks (same-origin only when whitelist is empty)|外部サイトからの参照を禁止（ホワイトリスト空欄時は自サイトのみ）',
 refererWhitelist:'公开链接 Referer 白名单（可选，每行一个来源）|Public link Referer whitelist (optional, one origin per line)|公開リンクの Referer ホワイトリスト（任意・1行1件）',
 visitDays:'访问记录保留天数|Visit log retention (days)|アクセス記録の保持日数',
 allowCreate:'允许创建分享链接（全站默认）|Allow creating share links (site default)|共有リンクの作成を許可（サイト既定）',
 bundleMaxFiles:'单次打包文件数上限（默认 100,000）|Max files per ZIP bundle (default 100,000)|1回のZIP梱包ファイル数上限（既定 100,000）',
 bundleMaxBytes:'单次打包总大小上限（十进制，默认 50 GB）|Max total size per ZIP bundle (decimal, default 50 GB)|1回のZIP梱包総サイズ上限（10進、既定 50 GB）',
 remindDays:'到期前站内提醒天数（0 关闭，出厂 1 天）|Expiry reminder lead time (days; 0 = off, default 1)|期限前リマインダー日数（0 で無効・既定 1 日）',
 roleExceptions:'按角色有效期例外|Role lifetime exceptions|権限別の有効期限例外',
 truncateIp:'截断访问 IP（IPv4 仅存前三段 /24，IPv6 仅存前 48 位 /48）|Truncate visit IP (IPv4 /24, IPv6 /48)|アクセスIPを短縮保存（IPv4 /24・IPv6 /48）',
 loginChallenge:'触发验证的失败次数|Failures before challenge|認証が必要になる失敗回数',
 loginLock:'触发锁定的失败次数|Failures before lockout|ロックまでの失敗回数',
 lockMinutes:'锁定时长（分钟）|Lockout (minutes)|ロック時間（分）',
 requireUserTotp:'普通用户强制开启二次验证|Require two-step verification for standard users|一般ユーザーに二段階認証を必須にする',
 minPasswordLength:'密码最小长度（10–64 字符）|Minimum password length (10–64 chars)|パスワード最小文字数（10〜64文字）',
 emailReset:'允许通过已验证邮箱自助找回密码|Allow self-service password reset via verified email|確認済みメールによるパスワード再設定を許可',
 emailDomains:'公开注册允许的邮箱域名白名单（可选，每行一个域名）|Allowed email domains for public registration (optional, one per line)|公開登録で許可するメールドメイン（任意・1行1件）',
 oauthAutoRegister:'第三方首次登录自动建号|Auto-register on first third-party sign-in|初回外部ログイン時の自動アカウント作成',
 office:'将办公文档隔离转换为 PDF|Convert Office files to PDF in isolation|隔離環境で文書をPDFに変換',
 officeMaxBytes:'Office 在线预览大小上限（默认 100 MiB）|Office preview max file size (default 100 MiB)|Office プレビュー上限サイズ（既定 100 MiB）',
 height:'视频转码高度（像素）|Video height (pixels)|動画の高さ（ピクセル）',
 cacheBytes:'预览缓存总上限（兼容旧总限额）|Total preview cache cap (legacy overall limit)|プレビューキャッシュ総上限（旧総上限互換）',
 thumbnailCacheBytes:'缩略图缓存上限（默认 30 GB）|Thumbnail cache limit (default 30 GB)|サムネイルキャッシュ上限（既定 30 GB）',
 officeCacheBytes:'文档预览缓存上限（默认 30 GB）|Document preview cache limit (default 30 GB)|文書プレビューキャッシュ上限（既定 30 GB）',
 hlsCacheBytes:'HLS 与音视频播放缓存上限（默认 100 GB）|HLS & media playback cache limit (default 100 GB)|HLS・動画再生キャッシュ上限（既定 100 GB）',
 tmpCacheBytes:'处理临时目录 tmp/ 上限（默认 50 GB）|Temp workspace tmp/ limit (default 50 GB)|処理用一時領域 tmp/ 上限（既定 50 GB）',
 shareByName:'允许按用户名共享|Share by username|ユーザー名で共有',attack:'加强验证|Enhanced verification|認証を強化',mode:'验证方式|Method|認証方法',enabled:'启用|Enable|有効',approval:'注册需要审核|Require approval|承認制',adminIdle:'管理员闲置超时（分钟）|Admin idle timeout (min)|管理者タイムアウト（分）',defaultQuota:'默认配额|Default quota|既定容量',trashDays:'回收站保留天数|Trash retention (days)|ゴミ箱保持日数',maxVersions:'保留版本数|Version limit|バージョン数',workers:'并行任务数|Workers|並列数',defaultDays:'默认有效天数|Default lifetime (days)|有効日数',maxDays:'最大有效天数|Maximum lifetime (days)|最大日数',allowPermanent:'允许永久链接|Allow permanent links|無期限リンク',locale:'备用语言|Fallback language|代替言語',theme:'默认主题|Theme|テーマ',transcode:'转码|Transcoding|変換',welcome:'欢迎语|Welcome|挨拶',announcement:'公告|Announcement|お知らせ',copyright:'版权信息|Copyright|著作権',mascot:'显示看板娘|Show mascot|キャラクター表示'
}
type ByteUnit='B'|'KiB'|'MiB'|'GiB'|'TiB'|'KB'|'MB'|'GB'|'TB'
const byteUnitFactors:Record<ByteUnit,bigint>={B:1n,KiB:1024n,MiB:1048576n,GiB:1073741824n,TiB:1099511627776n,KB:1000n,MB:1000000n,GB:1000000000n,TB:1000000000000n}
const binaryUnitOrder:ByteUnit[]=['TiB','GiB','MiB','KiB','B']
const decimalUnitOrder:ByteUnit[]=['TB','GB','MB','KB','B']
const binaryUnitChoices:ByteUnit[]=['B','KiB','MiB','GiB','TiB']
const decimalUnitChoices:ByteUnit[]=['B','KB','MB','GB','TB']
const byteUnitLabels:Record<ByteUnit,string>={B:'B',KiB:'KiB',MiB:'MiB',GiB:'GiB',TiB:'TiB',KB:'KB',MB:'MB',GB:'GB',TB:'TB'}
function formatDecimalSize(bytes:number){
 if(!Number.isFinite(bytes)||bytes<0)return '—'
 const units=['B','KB','MB','GB','TB']
 let v=bytes,i=0
 while(v>=1000&&i<units.length-1){v/=1000;i++}
 return `${i===0?Math.round(v):Number(v.toFixed(2))} ${units[i]}`
}
function pickExactByteUnit(bytes:number|null,fallbackUnit:ByteUnit='GiB',order:ByteUnit[]=binaryUnitOrder):ByteUnit{
 if(bytes===null||bytes===0)return fallbackUnit
 const bi=BigInt(bytes)
 for(const u of order){
  if(bi%byteUnitFactors[u]===0n)return u
 }
 return 'B'
}
function formatBytesInUnit(bytes:number|null,unit:ByteUnit):{text:string;exact:boolean}{
 if(bytes===null)return {text:'',exact:true}
 if(bytes===0)return {text:'0',exact:true}
 const mul=byteUnitFactors[unit]
 const bi=BigInt(bytes)
 if(bi%mul===0n)return {text:(bi/mul).toString(),exact:true}
 const scaled=bytes/Number(mul)
 const text=Number(scaled.toFixed(6)).toString()
 return {text,exact:false}
}
function parseExactByteInput(raw:string,unit:ByteUnit,allowEmpty:boolean):{ok:true;bytes:number|null}|{ok:false;error:string}{
 const s=raw.trim()
 if(!s){
  if(allowEmpty)return {ok:true,bytes:null}
  return {ok:false,error:t('请输入非负容量数值。|Enter a non-negative capacity value.|0以上の容量値を入力してください。')}
 }
 if(unit==='B'){
  if(!/^\d+$/.test(s))return {ok:false,error:t('按字节（B）输入时仅允许非负整数。|Byte (B) input requires a non-negative integer.|バイト（B）指定は0以上の整数のみ入力できます。')}
  const bi=BigInt(s)
  if(bi>BigInt(Number.MAX_SAFE_INTEGER))return {ok:false,error:t('数值超出安全整数范围。|Value exceeds safe integer range.|値が安全な整数範囲を超えています。')}
  return {ok:true,bytes:Number(bi)}
 }
 const m=/^(\d+)(?:\.(\d+))?$/.exec(s)
 if(!m)return {ok:false,error:t('请输入有效的非负数字。|Enter a valid non-negative number.|有効な0以上の数値を入力してください。')}
 const intPart=BigInt(m[1])
 const fracStr=m[2]||''
 if(fracStr.length>12)return {ok:false,error:t('小数位过多，请改用更小单位（如 B/KiB/MiB）输入精确值。|Too many decimal places; switch to a smaller unit (e.g. B/KiB/MiB) for exact bytes.|小数桁が多すぎます。より小さい単位（B/KiB/MiB）で指定してください。')}
 const mul=byteUnitFactors[unit]
 let total=intPart*mul
 if(fracStr){
  const scale=10n**BigInt(fracStr.length)
  const numer=BigInt(fracStr)*mul
  total+=(numer+(scale/2n))/scale
 }
 if(total>BigInt(Number.MAX_SAFE_INTEGER))return {ok:false,error:t('数值超出安全整数范围。|Value exceeds safe integer range.|値が安全な整数範囲を超えています。')}
 return {ok:true,bytes:Number(total)}
}
interface ByteControlOpts{
 label:string
 initialBytes:number|null
 allowEmpty?:boolean
 unitSystem?:'binary'|'decimal'
 defaultUnit?:ByteUnit
 perSecond?:boolean
 minBytes?:number
 emptyHint?:string
 zeroHint?:string
}
let byteFieldSeq=0
function createByteControl(opts:ByteControlOpts){
 const perSec=!!opts.perSecond
 const decimal=perSec||opts.unitSystem==='decimal'
 const unitOrder:ByteUnit[]=perSec?['MB','KB','B']:decimal?decimalUnitOrder:binaryUnitOrder
 const unitChoices:ByteUnit[]=perSec?['B','KB','MB']:decimal?decimalUnitChoices:binaryUnitChoices
 const initVal=typeof opts.initialBytes==='number'&&Number.isSafeInteger(opts.initialBytes)&&opts.initialBytes>=0?opts.initialBytes:null
 let exactBytes:number|null=initVal
 let dirty=false
 let unit:ByteUnit=pickExactByteUnit(exactBytes,opts.defaultUnit||(perSec?'KB':decimal?'GB':'GiB'),unitOrder)
 let parseError=''
 let unitSwitchedNote=false

 const fieldId='byte-ctrl-'+(++byteFieldSeq)
 const previewId=fieldId+'-preview'
 const errId=fieldId+'-err'
 const numEl=h('input')
 numEl.id=fieldId
 numEl.type='text'
 numEl.inputMode='decimal'
 numEl.autocomplete='off'
 numEl.placeholder=opts.allowEmpty?t('留空使用默认值|Leave blank for default|空欄で既定値'):opts.minBytes&&opts.minBytes>0?'1':'0'
 numEl.setAttribute('aria-describedby',`${previewId} ${errId}`)
 const unitEl=h('select','byteUnit')
 unitEl.setAttribute('aria-label',t('显示与输入单位|Display and input unit|表示・入力単位'))
 for(const u of unitChoices)unitEl.add(new Option(byteUnitLabels[u]+(perSec?'/s':''),u))
 unitEl.value=unit

 const preview=h('small','muted wrap')
 preview.id=previewId
 const errLine=h('small','error wrap')
 errLine.id=errId
 errLine.setAttribute('role','alert')

 const syncDisplay=(keepRawInput=false)=>{
  if(!keepRawInput){
   const formatted=formatBytesInUnit(exactBytes,unit)
   numEl.value=formatted.text
  }
  numEl.setAttribute('aria-invalid',parseError?'true':'false')
  errLine.textContent=parseError
  if(parseError){
   preview.textContent=''
   return
  }
  if(exactBytes===null){
   preview.textContent=t(opts.emptyHint||'留空：使用站点默认配额|Blank: uses site default quota|空欄：サイト既定容量を使用')
   return
  }
  const exactStr=exactBytes.toLocaleString()
  const byteUnitWord=perSec?t('字节/秒|B/s|バイト/秒'):t('字节|bytes|バイト')
  if(exactBytes===0){
   preview.textContent=`0 ${perSec?'B/s':'B'}（0 ${byteUnitWord}）${opts.zeroHint?' · '+t(opts.zeroHint):''}`
   return
  }
  const unitNote=unitSwitchedNote
   ?` · ${t('仅切换显示单位，精确字节值保持不变|Display unit changed only; exact byte value unchanged|表示単位のみ切替・正確なバイト値は不変')}`
   :''
  const humanVal=(decimal?formatDecimalSize(exactBytes):size(exactBytes))+(perSec?'/s':'')
  const extraHint=opts.zeroHint&&opts.minBytes&&opts.minBytes>0?` · ${t(opts.zeroHint)}`:''
  preview.textContent=`${t('保存值|Saved value|保存値')}：${humanVal}（${t('精确|exact|正確')} ${exactStr} ${byteUnitWord}）${extraHint}${unitNote}`
 }

 const validateParsed=(bytes:number|null)=>{
  if(bytes!==null&&opts.minBytes!==undefined&&bytes<opts.minBytes){
   return t('数值须大于 0（至少 1 字节）。|Value must be at least 1 byte.|1 バイト以上の値を入力してください。')
  }
  return ''
 }

 numEl.oninput=()=>{
  unitSwitchedNote=false
  const parsed=parseExactByteInput(numEl.value,unit,!!opts.allowEmpty)
  if(!parsed.ok){
   parseError=parsed.error
   dirty=true
   syncDisplay(true)
   return
  }
  const rangeErr=validateParsed(parsed.bytes)
  if(rangeErr){
   parseError=rangeErr
   dirty=true
   syncDisplay(true)
   return
  }
  parseError=''
  exactBytes=parsed.bytes
  dirty=true
  syncDisplay(true)
 }

 unitEl.onchange=()=>{
  unit=unitEl.value as ByteUnit
  if(parseError){
   const parsed=parseExactByteInput(numEl.value,unit,!!opts.allowEmpty)
   if(parsed.ok){
    const rangeErr=validateParsed(parsed.bytes)
    if(!rangeErr){
     parseError=''
     exactBytes=parsed.bytes
     dirty=true
     syncDisplay(true)
     return
    }
    parseError=rangeErr
    syncDisplay(true)
    return
   }
   parseError=parsed.error
   syncDisplay(true)
   return
  }
  // Critical: changing display unit alone NEVER alters exactBytes or marks the field dirty.
  unitSwitchedNote=exactBytes!==null&&exactBytes>0
  syncDisplay(false)
 }

 syncDisplay(false)
 const labelEl=h('label','',t(opts.label))
 labelEl.htmlFor=fieldId
 const el=h('div','field byteField',
  labelEl,
  h('div','row byteRow',numEl,unitEl),
  preview,
  errLine
 )
 return {
  el,
  read():{changed:boolean;value:number|null}{
   if(parseError)throw Error(parseError)
   return {changed:dirty,value:exactBytes}
  }
 }
}
const edit='编辑|Edit|編集',add='添加|Add|追加',disabled='服务器尚未启用此功能|Unavailable on this server|このサーバーでは利用できません'
const unknownCap='未知|Unknown|不明'
const finiteNonNeg=(n:unknown):n is number=>typeof n==='number'&&Number.isSafeInteger(n)&&n>=0
const isPlainObj=(v:unknown):v is Data=>Boolean(v)&&typeof v==='object'&&!Array.isArray(v)
const capSize=(n:unknown)=>finiteNonNeg(n)?size(n):t(unknownCap)
const poolUsedLabel='文件与副本已用|Files & copies used|ファイル・コピー使用量'
const poolReservedLabel='池级写入预占|Pool write reserved|プール書き込み予約'
function formatPoolReservedValue(p:Data):string{
 if(!finiteNonNeg(p.reserved))return t(unknownCap)
 const total=p.reserved
 const up=finiteNonNeg(p.uploadReserved)?p.uploadReserved:0
 const cp=finiteNonNeg(p.copyReserved)?p.copyReserved:0
 if(cp>0){
  const effUp=finiteNonNeg(p.uploadReserved)?up:Math.max(0,total-cp)
  return `${size(total)}（${t('含上传|incl. upload|うちアップロード')} ${size(effUp)} · ${t('正在写入的跨所有者复制|active cross-owner copy|書込中の所有者間コピー')} ${size(cp)}）`
 }
 return size(total)
}
function formatPoolReservedFact(p:Data):string{
 return `${t(poolReservedLabel)}：${formatPoolReservedValue(p)}`
}
function formatPoolBudgetPart(p:Data,inline=false):string{
 if(!finiteNonNeg(p.budget)){
  return inline?` · ${t(labels.budget)} ${t(unknownCap)}`:` · ${t(labels.budget)}：${t(unknownCap)}`
 }
 if(p.budget>0){
  return inline
   ?` · ${t(labels.budget)} ${size(p.budget)} · ${t(labels.budgetRemaining)} ${capSize(p.budgetRemaining)}`
   :` · ${t(labels.budget)}：${size(p.budget)} · ${t(labels.budgetRemaining)}：${capSize(p.budgetRemaining)}`
 }
 if(p.driver!=='local'){
  return inline?` · ${t(labels.budget)} ${t(unknownCap)}`:` · ${t(labels.budget)}：${t(unknownCap)}`
 }
 return t('（不限预算）| (No budget limit)|（予算上限なし）')
}
function poolEffectiveStatus(p:Data):string{
 const ms=typeof p.mountStatus==='string'?p.mountStatus.trim():''
 if(p.sentinelOk===false||ms==='mount_lost'||ms==='mount_invalid')return 'unavailable'
 const effSt=typeof p.effectiveStatus==='string'?p.effectiveStatus.trim():''
 if(!effSt){
  if(p.status==='readonly')return 'readonly'
  return p.canWrite===false?'unavailable':'unknown'
 }
 if(effSt==='active'){
  if(p.canWrite===false)return 'unavailable'
  if(typeof p.canWrite!=='boolean')return 'unknown'
 }
 return effSt
}
function poolBadge(p:Data){
 const st=poolEffectiveStatus(p)
 const prefix=st==='active'?'● ':st==='readonly'?'⊘ ':st==='full'?'▲ ':st==='pending_auth'?'! ':st==='unknown'?'? ':'✕ '
 const cls=st==='active'?'stateTag poolTag':st==='readonly'||st==='full'||st==='unknown'?'stateTag warn poolTag':'stateTag bad poolTag'
 return h('span',cls,prefix+statusName(st))
}
function formatPoolWritable(p:Data):string{
 const st=poolEffectiveStatus(p)
 if(p.canWrite===false||(st!=='active'&&st!=='unknown')){
  return finiteNonNeg(p.writable)
   ?size(p.writable)+t('（不可写）| (Not writable)|（書き込み不可）')
   :t('不可写|Not writable|書き込み不可')
 }
 if(finiteNonNeg(p.writable))return size(p.writable)
 if(p.canWrite===true&&p.capacitySource==='budget'&&finiteNonNeg(p.budgetRemaining)){
  return `${t('按预算余量|By budget remaining|予算残量ベース')} ${size(p.budgetRemaining)}${t('（物理剩余未知）| (physical free unknown)|（物理空き不明）')}`
 }
 return capSize(p.writable)
}
function poolCapacityNotice(p:Data):HTMLElement|null{
 const used=finiteNonNeg(p.used)?p.used:null
 const dead=finiteNonNeg(p.deadBytes)?p.deadBytes:null
 const reserved=finiteNonNeg(p.reserved)?p.reserved:null
 const budget=finiteNonNeg(p.budget)?p.budget:null
 const budgetRem=finiteNonNeg(p.budgetRemaining)?p.budgetRemaining:null
 const writable=finiteNonNeg(p.writable)?p.writable:null
 const physFree=finiteNonNeg(p.physicalFree)?p.physicalFree:null
 const reason=String(p.unavailableReason||'')
 const st=poolEffectiveStatus(p)
 const l=lang()
 if(reason==='over_budget'){
  const resText=formatPoolReservedValue(p)
  let msg=''
  if(budget!==null&&budget>0&&used!==null&&used<budget){
   msg=l==='en'
    ?`Why this pool is not writable even though files & copies used (${size(used)}) is below budget (${size(budget)}): pool budget deducts files & copies used + unreleased pack space (${capSize(dead)}) + pool-level write reservations (${resText}), leaving 0 B remaining (distinct from user quota reservations, which also cover queued or paused cross-owner copy items). Unreleased pack space is only reclaimed in the background after an entire small-file pack becomes empty—deleting or migrating small files does not free space immediately. Pool write reservations clear once uploads finish/cancel/expire or once actively writing cross-owner copies finish, cancel, or abort. To restore writes sooner, raise the pool budget (within available disk) or add another writable pool.`
    :l==='ja'
     ?`ファイル・コピー使用量（${size(used)}）が予算上限（${size(budget)}）未満でも書き込めない理由：プール予算は「ファイル・コピー使用量＋パック内未解放容量（${capSize(dead)}）＋プール書き込み予約（${resText}）」を合算して差し引くため、予算残量が 0 B になっています（待機・一時停止中の所有者間コピーも含むユーザー容量予約とは別集計です）。パック内未解放容量はパック全体が空になってからバックグラウンドで回収されるため、小ファイルの削除や移行では直ちに空きません。プール書き込み予約はアップロードの完了・中止・期限切れ、または書き込み中の所有者間コピーの完了・中止・中断後に解放されます。早めに書き込みを再開するには、ディスク空き範囲内で予算を引き上げるか、別の書き込み可能プールを追加してください。`
     :`为什么文件与副本已用（${size(used)}）未到预算上限（${size(budget)}）仍不可写：存储池预算按「文件与副本已用 + 打包暂未释放空间（${capSize(dead)}）+ 池级写入预占（${resText}）」合并扣减，当前预算剩余为 0 B（池级写入预占仅计入本池在途上传与正在写入此池的跨所有者复制，区别于覆盖排队/暂停项的用户配额预占）。打包暂未释放空间须等整个小文件包内全部对象清除后才由后台回收，删除或迁出小文件不会立即腾出空间；池级写入预占会在对应上传完成、取消或过期，或正在写入的跨所有者复制完成、取消或中止后释放。如需尽快恢复写入，请在磁盘剩余允许的范围内调高池预算，或新增其他可写存储池。`
  }else{
   msg=t('该池已达预算上限，当前不可写入新数据。池预算同时计入文件与保留副本、打包暂未释放空间与池级写入预占（上传及正在写入此池的跨所有者复制，区别于用户配额预占）；受保留期与小文件打包机制限制，删除或迁出文件不会立即腾出空间。如需尽快恢复写入，请在磁盘剩余允许的范围内调高预算，或新增其他可写存储池。|This pool has reached its budget limit and cannot accept new writes. Pool budget counts files, retained copies, unreleased pack space, and pool-level write reservations (uploads and cross-owner copies actively writing to this pool, distinct from user quota reservations). Deleting or migrating files does not free space immediately due to retention windows and small-file packing. Raise the pool budget (within available disk) or add another writable pool to restore writes sooner.|このプールは予算上限に達しており新規書き込みできません。プール予算にはファイル・保持コピー・パック内未解放容量・プール書き込み予約（アップロードおよび本プールへ書き込み中の所有者間コピー、ユーザー容量予約とは別枠）が含まれます。保持期間や小ファイルパックの仕組みにより、削除や移行では直ちに空きません。ディスク余力の範囲内で予算を引き上げるか、別の書き込み可能プールを追加してください。')
  }
  return h('p','envNotice wrap',msg)
 }
 if(reason==='staging_full'){
  return h('p','envNotice wrap',t('远端写入暂存预算或暂存盘空间已满，仅暂停新的远端写入（本地池写入不受影响）；待转存内容不会被自动删除，请等待后台转存完成、在「转存记录」处理失败项或扩容本地暂存空间。|Remote staging budget or staging disk space is full. Only new remote writes are paused (local pools are unaffected). Pending transfer data is never auto-deleted; wait for transfers to finish, retry failed transfers, or expand local staging space.|リモート書き込み用の一時領域予算またはディスク空きが満杯のため、新規リモート書き込みのみ一時停止中です（ローカルプールへの書き込みには影響しません）。転送待ちデータは自動削除されません。転送完了を待つか、失敗項目を再試行または一時領域を拡張してください。'))
 }
 if(reason==='disk_full'||st==='full'){
  const msg=p.capacitySource==='budget'
   ?t('该远端池本地暂存目录所在磁盘实际可写空间不足（已扣除 10% 磁盘安全预留及在途未写预占），当前不可写入新数据；删除文件不会立即腾出空间，请扩容本地暂存所在磁盘或等待在途上传与传输结束。|Actual writable space on the local staging disk for this remote pool is exhausted (after the 10% disk safety reserve and in-flight unwritten reservations), so new writes are blocked. Deleting files does not free space immediately; expand the staging disk or wait for active uploads/transfers to finish.|このリモートプールのローカル一時領域ディスクで実際の書き込み可能容量が不足しています（10% 安全予備と未書き込み予約を控除済み）。ファイル削除では直ちに空きません。一時領域ディスクを拡張するか進行中のアップロード・転送完了を待ってください。')
   :(l==='en'
    ?`Even if file usage is below budget${physFree&&physFree>0?' and physical free shows '+size(physFree):''}, actual writable capacity deducts the filesystem’s 10% safety reserve and in-flight unwritten reservations across this capacity group, leaving 0 B writable. Due to trash, retention/backup windows, and small-file packing, deleting or migrating files does not free space immediately; expand the disk or add a writable pool on another disk.`
    :l==='ja'
     ?`ファイル使用量が予算未満${physFree&&physFree>0?'・物理空きが '+size(physFree)+' ':''}でも、実際の書き込み可能容量はファイルシステムの 10% 安全予備と同一容量グループの未書き込み予約を差し引くため 0 B となっています。ゴミ箱・保持期間・バックアップ・小ファイルパックにより削除や移行では直ちに空きません。ディスクを拡張するか別ディスクに書き込み可能プールを追加してください。`
     :`尽管文件与副本已用可能未达预算上限${physFree&&physFree>0?'且物理剩余显示 '+size(physFree):''}，实际可写容量仍须扣除所在文件系统 10% 磁盘安全预留及同容量组在途未写预占，当前实际可写为 0 B。受回收站、保留期、备份窗口及小文件打包影响，删除或迁出文件不会立即腾出空间；请扩容磁盘或新增位于其他磁盘的可写存储池。`)
  return h('p','envNotice wrap',msg)
 }
 if(p.canWrite===true){
  const notes:string[]=[]
  if((dead!==null&&dead>0)||(reserved!==null&&reserved>0)){
   notes.push(t('容量口径：池预算同时扣除文件与副本已用、打包暂未释放空间与池级写入预占（上传及正在写入此池的跨所有者复制，不含仅在排队/暂停中扣减目标用户的配额预占）；打包暂未释放空间须待整个小文件包清空后才由后台回收，删除或迁出小文件不会立即释放。|Capacity note: pool budget deducts files & copies used, unreleased pack space, and pool-level write reservations (uploads and cross-owner copies actively writing to this pool, distinct from user quota reservations held by queued/paused copies). Unreleased pack space is only reclaimed in the background when an entire small-file pack becomes empty—deleting or migrating small files does not free it immediately.|容量の計算：プール予算からはファイル・コピー使用量・パック内未解放容量・プール書き込み予約（アップロードおよび本プールへ書き込み中の所有者間コピー。待機・一時停止中のユーザー容量予約とは別枠）が差し引かれます。パック内未解放容量はパック全体が空になってからバックグラウンドで回収され、小ファイルの削除や移行では直ちに解放されません。'))
  }
  if(writable!==null&&budgetRem!==null&&writable<budgetRem){
   notes.push(t('实际可写容量低于预算剩余：同时受所在文件系统剩余空间（已扣除 10% 磁盘安全预留及同容量组在途未写预占）限制。|Actual writable capacity is lower than budget remaining because it is also capped by filesystem free space (after the 10% safety reserve and in-flight unwritten reservations in this capacity group).|実際の書き込み可能容量が予算残量より少ないのは、ファイルシステムの空き容量（10% 安全予備および同一容量グループの未書き込み予約を控除後）の上限も適用されるためです。'))
  }
  if(notes.length)return hint(notes.join(' '))
 }
 return null
}
function isPoolCapacityJobError(err:unknown):boolean{
 const s=String(err||'')
 return s.includes('可用空间或预算不足')||s.includes('可用空间不足')||s.includes('空间或预算不足')
}
function formatPoolJobError(err:unknown):string{
 const s=String(err||'').trim()
 if(!s)return t('任务失败已停止|Job failed and stopped|タスクが失敗して停止しました')
 if(isPoolCapacityJobError(s))return t('目标存储池实际可写空间或预算不足，任务已停止。|The target storage pool lacks actual writable space or remaining budget, so the job stopped.|移行先ストレージプールの実際の書き込み可能容量または予算残量が不足しているため、タスクを停止しました。')
 if(s.includes('目标存储池只读'))return t('目标存储池当前为只读，请确认安全并恢复读写后再重试任务。|The target storage pool is read-only. Restore write access once ready, then retry the job.|移行先ストレージプールは読み取り専用です。書き込みを復旧してから再試行してください。')
 if(s.includes('哨兵标识不符'))return t('存储池离线或哨兵标识不符，请检查宿主机存储挂载后重试。|Storage pool is offline or its sentinel marker does not match. Check host mounts before retrying.|ストレージプールがオフラインまたはマーカー不一致です。ホストのマウントを確認してから再試行してください。')
 if(s.includes('存储挂载异常'))return t('存储挂载异常或独立挂载已丢失，请检查宿主机挂载后重试。|Storage mount is invalid or the separate mount was lost. Check host mounts before retrying.|ストレージマウント異常または独立マウント喪失です。ホストのマウントを確認してから再試行してください。')
 if(s.includes('目标存储池当前不可用'))return t('目标存储池当前不可用，请检查池状态后重试。|The target storage pool is currently unavailable. Inspect its status before retrying.|移行先ストレージプールが現在利用できません。状態を確認してから再試行してください。')
 if(s.includes('远端授权或证书校验失败'))return t('远端授权或证书校验失败已暂停，请核对凭据并重试远端传输。|Paused due to remote authorization or certificate failure. Check credentials and retry remote transfers.|リモート認証または証明書検証に失敗し停止しました。認証情報を確認して転送を再試行してください。')
 if(s.includes('远端配置已变更'))return t('远端配置已变更或节点未获批/已撤销，请核对配置或节点审批。|Remote profile changed or node is unapproved/revoked. Verify configuration or node enrollment.|リモート設定変更またはノード未承認・取消済みです。設定またはノード承認を確認してください。')
 if(s.includes('校验失败，已保留原数据'))return t('源对象或目标副本校验失败，已保留原数据。|Integrity verification failed for source or target copy; original data is preserved.|移行元または移行先コピーの整合性検証に失敗しました（元データは保持されています）。')
 if(s.includes('迁移的远端副本回读校验失败'))return t('从目标池读回的副本与原内容不一致，当前对象仍在源池。检查目标后重试此任务。|The copy read back from the target pool does not match the original. The object remains on the source pool. Check the target and retry this job.|移行先から読み戻したコピーが元の内容と一致しません。対象は移行元に残っています。移行先を確認してこのタスクを再試行してください。')
 if(s.includes('迁移的远端传输失败'))return t('远端传输失败，当前对象仍在源池。检查目标后重试此任务。|Remote transfer failed. The current object is still on the source pool. Check the target and retry this job.|リモート転送に失敗しました。対象は移行元に残っています。移行先を確認してこのタスクを再試行してください。')
 if(s.includes('目标池的旧副本尚未回收')){
  const reason=s.includes('备份保留期尚未结束')
   ?t('任务停止时，备份保留期尚未结束，目标池的旧副本暂不能回收。|When the job stopped, backup retention was preventing cleanup of the previous replica in the target pool. |タスク停止時はバックアップの保持期間中で、移行先プールの古いレプリカを回収できませんでした。')
   :t('任务停止时，目标池的旧副本尚未回收。|When the job stopped, the previous replica in the target pool was awaiting cleanup. |タスク停止時に移行先プールの古いレプリカが未回収でした。')
  return reason+t('源内容已保留。请在旧副本回收后重试此任务。|The source content is intact. Retry this job after cleanup.|元のデータは保持されています。回収後にこのタスクを再試行してください。')
 }
 if(s.includes('迁移缺少有效的远端传输记录'))return t('无法确认远端传输记录，当前对象仍在源池。|Remote transfer record unavailable. The current object remains on the source pool.|リモート転送記録を確認できません。対象は移行元に残っています。')
 if(s.includes('迁移范围已失效'))return t('迁移范围已失效或对象归属已变化，请核对后重试或取消任务。|The migration scope or object ownership changed. Check it before retrying or cancel the job.|移行範囲が無効になったか所有者が変わりました。確認して再試行するかタスクを中止してください。')
 if(s.includes('存储目录不可访问或不可写'))return t('存储目录不可访问或不可写，请检查磁盘挂载与权限后重试。|Storage directory is not accessible or writable. Check disk mounts and permissions before retrying.|ストレージディレクトリにアクセスまたは書き込みできません。マウントと権限を確認してから再試行してください。')
 return s
}
function formatCopyJobError(err:unknown):string{
 const s=String(err||'').trim()
 if(!s)return t('跨所有者复制部分或全部失败，未用预占已释放|Cross-owner copy failed; unused reservations were released|所有者間コピーが失敗しました（未使用の予約容量は解放済み）')
 if(s.includes('配额不足'))return t('目标文件夹所有者配额不足，已释放未用预占。|Destination owner quota is insufficient; unused reservations were released.|保存先所有者の容量上限に達したため中止しました（未使用の予約容量は解放済み）。')
 if(s.includes('目标存储池可用空间或预算不足')||s.includes('目标存储池可用空间不足'))return t('目标存储池可用空间或预算不足，已清理临时文件并释放预占。|Target storage pool lacks writable space or budget; temp files were cleaned and reservations released.|保存先ストレージプールの空き容量または予算が不足しています（一時ファイル削除・予約解放済み）。')
 if(s.includes('目标存储池只读')||s.includes('目标存储池状态已变更'))return t('目标存储池只读或状态已变更，已中止写入并释放预占。|Target storage pool became read-only or changed state; writes were aborted and reservations released.|保存先ストレージプールが読み取り専用になったか状態変更されたため中断しました（予約解放済み）。')
 if(s.includes('源存储池暂不可用')||s.includes('源远端存储暂不可用'))return t('源存储池暂不可用或授权受限，无法读取源文件，已释放未用预占。|Source storage pool is unavailable or requires authorization; source could not be read and reservations were released.|コピー元のストレージプールが利用できないか認証制限中のため読み込めませんでした（予約解放済み）。')
 if(s.includes('目标存储池暂不可用')||s.includes('目标远端存储暂不可用'))return t('目标存储池暂不可用或授权受限，已释放未用预占。|Target storage pool is unavailable or requires authorization; unused reservations were released.|保存先ストレージプールが利用できないか認証制限中のため中断しました（予約解放済み）。')
 if(s.includes('已失去源文件读取权限')||s.includes('已停用'))return t('权限或账号状态已变更，已释放未用预占。|Access permissions or account status changed; unused reservations were released.|アクセス権限またはアカウント状態が変更されたため中断しました（予約解放済み）。')
 if(s.includes('校验失败'))return t('文件完整性校验失败，已清理临时文件并释放预占。|File integrity verification failed; temp files were cleaned and reservations released.|ファイル整合性検証に失敗しました（一時ファイル削除・予約解放済み）。')
 if(s.includes('源文件版本已变更')||s.includes('源文件大小与预占记录不一致')||s.includes('源文件数据已不存在'))return t('源文件版本已变更或已移除，已释放未用预占。|Source file version changed or was removed; unused reservations were released.|コピー元ファイルのバージョンが変更または削除されました（予約解放済み）。')
 return s
}
function poolMountBadge(p:Data){
 const ms=String(p.mountStatus||'')
 if(!ms)return null
 if(ms==='separate_fs')return h('span','stateTag poolTag','◫ '+t('独立文件系统挂载点|Distinct FS mount|独立FSマウント'))
 if(ms==='same_fs_as_bulk')return h('span','stateTag warn poolTag','≡ '+t('同默认存储根文件系统|Same FS as BULK_DIR|BULK_DIRと同一FS'))
 if(ms==='default_root')return h('span','stateTag warn poolTag','◫ '+t('默认存储根下|Under BULK_DIR|BULK_DIR配下'))
 if(ms==='mount_lost')return h('span','stateTag bad poolTag','! '+t('独立挂载已丢失|Separate mount lost|独立マウント喪失'))
 if(ms==='network_mount')return h('span','stateTag poolTag','◫ '+t('已核验共享挂载|Verified share mount|検証済み共有マウント'))
 if(ms==='mount_invalid')return h('span','stateTag bad poolTag','! '+t('共享挂载异常|Invalid share mount|共有マウント異常'))
 if(ms==='remote_endpoint')return h('span','stateTag warn poolTag','⇄ '+t('远端端点（本地仅暂存）|Remote endpoint (local staging)|リモート接続先（ローカル一時領域）'))
 return h('span','stateTag warn poolTag','? '+t('挂载状态未知|Mount status unknown|マウント状態不明'))
}
function poolSentinelBadge(p:Data){
 if(typeof p.sentinelOk!=='boolean')return null
 return p.sentinelOk
  ?h('span','stateTag poolTag','✓ '+t('哨兵有效|Sentinel OK|マーカー有効'))
  :h('span','stateTag bad poolTag','✕ '+t('哨兵缺失或不符|Sentinel missing/mismatch|マーカー欠落または不一致'))
}
function poolMountNotice(p:Data):HTMLElement|null{
 const ms=String(p.mountStatus||'')
 if(ms==='mount_lost'){
  const el=h('p','error snapAlert',t('检测到该池曾位于独立文件系统，现已回落至父文件系统（BULK_DIR），服务端已阻止读写以防数据静默写入父盘；请核查宿主机硬盘挂载与容器绑定挂载并恢复。|This pool was previously observed on a distinct filesystem and has fallen back to BULK_DIR. Writes are blocked to prevent silent parent-disk fallback; verify host disk and container bind mounts.|独立ファイルシステム上で認識されていたプールが親ファイルシステム（BULK_DIR）へフォールバックしたため書き込みを遮断しました。ホストのマウントとコンテナのバインドマウントを確認してください。'))
  el.setAttribute('role','alert')
  return el
 }
 if(p.sentinelOk===false){
  const el=h('p','error snapAlert',t('未找到匹配的 .drive 池哨兵文件（服务绝不自动创建空目录或重造哨兵），已阻止写入以防落入未挂载空目录；请核查宿主机挂载、目录权限（0700 / UID 999）与 .drive 文件。|Matching .drive pool sentinel is missing (the server never auto-creates directories or sentinels). Writes are blocked to prevent writing into an unmounted empty directory; verify host mount, permissions (0700 / UID 999), and .drive sentinel.|一致する .drive プールマーカーが見つかりません（空ディレクトリやマーカーの自動生成は行いません）。未マウント空ディレクトリへの書き込みを防ぐため遮断済みです。マウント・権限（0700 / UID 999）・.drive を確認してください。'))
  el.setAttribute('role','alert')
  return el
 }
 if(ms==='mount_invalid'){
  const el=h('p','error snapAlert',t('网络共享挂载缺失或文件系统类型不符，服务端已阻止写入以防落入父盘；请先在宿主机挂载 SMB/NFS 并绑定挂载至容器。|Network share mount is missing or has an invalid filesystem type. Writes are blocked to prevent parent-disk fallback; mount SMB/NFS on the host and bind-mount into the container.|ネットワーク共有マウントが未接続または種別不一致のため親ディスクへの書き込みを遮断しました。ホストで SMB/NFS をマウントしコンテナへバインドしてください。'))
  el.setAttribute('role','alert')
  return el
 }
 if(p.driver==='local'&&p.id==='default'&&(ms==='default_root'||ms==='separate_fs')){
  return hint('位置与挂载核对：用户文件与预览派生物默认写入 BULK_DIR/default，程序状态与主密钥位于 DRIVE_STATE。当前「哨兵有效」与目录可写仅确认读写权限与池身份一致，不能单凭容器证明 BULK_DIR 已挂载在独立物理数据盘上；实际物理硬盘与 SSD/HDD 分盘状态请由部署者在宿主机核实。|Placement & mount check: user files and preview derivatives go to BULK_DIR/default, while program state and master key stay in DRIVE_STATE. "Sentinel OK" and directory writability confirm access and pool identity only—the container cannot by itself prove BULK_DIR is mounted on a separate physical data disk; verify physical SSD/HDD mounts on the host.|配置とマウント確認：ユーザーファイルと派生物は BULK_DIR/default、状態とマスターキーは DRIVE_STATE に保存されます。「マーカー有効」と書き込み可否はアクセス権と識別子のみを確認し、BULK_DIR が独立した物理データディスクにマウントされているかはコンテナ単体では証明できないため、ホスト側で SSD/HDD 分離を確認してください。')
 }
 if(p.driver==='local'&&p.id!=='default'&&ms==='separate_fs'){
  return hint('挂载核对：设备号（st.Dev）不同于默认存储根且 .drive 哨兵有效，属于独立文件系统挂载点；容器无法单凭设备号证明物理独立硬盘（如双分区/LVM），请由部署者在宿主机核对真实块设备，并点击「检测」验证实际写入权限。|Mount check: st.Dev differs from BULK_DIR with a valid .drive sentinel (distinct filesystem mountpoint). Container stat alone cannot prove a separate physical HDD (e.g. partitions/LVM); verify the host block device and run Probe to test actual write permissions.|マウント確認：st.Dev が BULK_DIR と異なり .drive マーカーも有効な独立ファイルシステムです。コンテナ単体では物理独立HDD（別パーティションやLVMとの区別）を証明できないため、ホスト側で実ディスクを確認し「確認」で実書き込みを検証してください。')
 }
 if(p.driver==='local'&&p.id!=='default'&&ms==='same_fs_as_bulk'){
  return hint('挂载核对：当前与默认存储根（BULK_DIR）设备号相同并共用容量组（合法同盘多池可正常使用，不重复累计空间）。若计划接入第二块独立硬盘，请勿直接写入，先保持/设为只读并按部署说明将 .drive 移至独立卷、在 compose.override.yml 中绑定挂载至 BULK_DIR/<池编号> 并重建 drive，再核对挂载身份与执行「检测」。|Mount check: same st.Dev as BULK_DIR (shared capacity group; valid for same-disk multi-pool without double-counting). If attaching a second HDD, keep read-only, move .drive onto the second disk, bind-mount BULK_DIR/<pool-id> in compose.override.yml, recreate drive, then verify mount identity and run Probe.|マウント確認：BULK_DIR と同一の st.Dev で容量グループを共有しています（同一ディスク複数プールとして有効・重複計上なし）。2台目の独立HDDを接続する場合は書き込み前に読み取り専用とし、.drive を独立ボリュームへ移動して compose.override.yml で BULK_DIR/<プールID> をバインドマウント、drive を再作成してからマウント種別と「確認」を検証してください。')
 }
 return null
}
function jobBadge(status:string){
 const known=['done','queued','running','paused','failed','cancelled'].includes(status)
 const prefix=status==='done'?'● ':(status==='queued'||status==='running')?'↻ ':status==='paused'?'⏸ ':status==='failed'?'! ':status==='cancelled'?'⊘ ':'? '
 const cls=status==='done'?'stateTag poolTag':status==='failed'?'stateTag bad poolTag':'stateTag warn poolTag'
 const label=known?statusName(status):(status?statusName(status):t('状态未知|Status unknown|状態不明'))
 return h('span',cls,prefix+label)
}
const jobOpToast:Record<string,string>={
 retry:'任务已重新加入后台队列（尚未完成），请刷新查看真实进展。|Job re-queued (not finished yet). Refresh to track real progress.|タスクを再キューしました（未完了）。更新して進捗を確認してください。',
 resume:'任务已恢复排队（尚未完成），请刷新查看真实进展。|Job resumed in queue (not finished yet). Refresh to track real progress.|タスクのキューを再開しました（未完了）。更新して進捗を確認してください。',
 pause:'任务已暂停，已处理数据已保留。|Job paused. Already-processed data is preserved.|タスクを一時停止しました。処理済みデータは保持されています。',
 cancel:'任务已取消，既有与已处理数据均保持不变。|Job cancelled. Existing and already-processed data is preserved.|タスクを中止しました。既存・処理済みデータは保持されます。'
}
function isUncertainAdminJobResponse(e:unknown):boolean{
 if(isUncertainResponse(e))return true
 if(e instanceof ApiError){
  if(e.status===0||(e.status>=200&&e.status<300))return true
  if(e.status===503)return !e.code||e.code==='database'||e.code==='commit_uncertain'
 }
 return false
}
function jobActionButtons(j:Data,onUpdated:(closedEarly?:boolean,startToken?:number)=>void,opts?:{signal?:AbortSignal;isStale?:()=>boolean;onRefreshOnly?:()=>void;captureContext?:()=>number}):HTMLElement[]{
 const out:HTMLElement[]=[]
 if(!root()||['done','cancelled'].includes(String(j.status||'')))return out
 const item='/admin/jobs/'+id(String(j.id))
 const isTranscode=String(j.kind||'')==='transcode'
 const isProbe=String(j.kind||'')==='probe'
 const isCopy=String(j.kind||'')==='copy'
 const scopePart=j.kind==='migrate'?' · '+t(scopeLabel)+'：'+scopeText(j.migrationScope):''
 const labelFor=(op:string)=>{
  if(isTranscode){
   const baseLabel=statusName('transcode')+' · '+String(j.fileName||j.source||j.id)+(j.ownerUsername?'（'+String(j.ownerUsername)+'）':'')
   if(String(j.sourceState||'')==='historical'&&(op==='retry'||op==='resume')){
    return baseLabel+' — '+t('注意：此任务对应的是较早的历史版本，文件已有更新的当前版本；重试仅为该历史版本生成预览，不会替换当前版本的预览。|Note: this job targets an older historical version while a newer current version exists; retrying only prepares that historical version and will not replace the current version preview.|注意：このタスクは古い履歴バージョン向けです（新しい最新版があります）。再試行しても履歴バージョンのみに使われ、最新版のプレビューは置き換わりません。')
   }
   return baseLabel
  }
  if(isProbe){
   return statusName('probe')+' · '+String(j.fileName||j.source||j.id)+(j.ownerUsername?'（'+String(j.ownerUsername)+'）':'')
  }
  if(isCopy){
   const baseLabel=t('跨所有者复制|Cross-owner copy|所有者間コピー')+' · '+String(j.actorUsername||j.source)+' → '+String(j.destOwnerUsername||j.target)+(j.destFolderName?' / '+String(j.destFolderName):'')
   if(op==='retry')return baseLabel+' — '+t('仅重新排队失败项目并在提交前复核目标所有者配额；已完成项不会重复复制或重复计费。|Re-queues failed items only after re-checking destination owner quota; completed items are never duplicated or double-billed.|失敗項目のみ保存先所有者の容量を再確認したうえで再キューします。完了済み項目は重複複製・二重計上されません。')
   if(op==='cancel')return baseLabel+' — '+t('取消后已完成项保持不变，未完成项的配额预占会立即释放。|Completed items stay intact; unused quota reservations for remaining items are released immediately.|完了済み項目は保持され、未完了分の予約容量は直ちに解放されます。')
   return baseLabel
  }
  const jid=typeof j.id==='string'?j.id.trim():''
  const idPart=jid?`（#${jid}）`:''
  const baseLabel=statusName(String(j.kind||''))+idPart+' · '+formatPoolJobEndpoint(j.sourceName,j.source,'source')+' → '+formatPoolJobEndpoint(j.targetName,j.target,'target')+scopePart
  if(op==='retry'&&isPoolCapacityJobError(j.error)){
   return baseLabel+' — '+t('请确认目标池已有足够实际可写空间或预算剩余（预算同时计入文件与副本已用、打包暂未释放空间与池级写入预占；删除小文件不会立即释放空间）。重试仅继续处理剩余对象，不会重复记账，服务端会在执行前重新核验目标池可写状态与容量。|Confirm the target pool now has enough actual writable space or remaining budget (budget deducts files/copies, unreleased pack space, and pool-level write reservations; deleting small files does not free space immediately). Retrying resumes remaining objects only without double-counting, and the server re-verifies target writability and capacity before running.|移行先プールに十分な実際の書き込み可能容量・予算残量があることを確認してください（予算にはファイル・コピー、パック内未解放容量、プール書き込み予約が含まれ、小ファイル削除では直ちに空きません）。再試行は残件のみ処理し重複計上せず、実行前にサーバーが書き込み可否と容量を再確認します。')
  }
  return baseLabel
 }
 const poolJobIdPart=typeof j.id==='string'&&j.id.trim()?`（#${j.id.trim()}）`:''
 const jobCtx=isTranscode
  ?`${statusName('transcode')} · ${String(j.fileName||j.source||j.id)}`
  :isProbe
   ?`${statusName('probe')} · ${String(j.fileName||j.source||j.id)}`
   :isCopy
    ?`${t('跨所有者复制|Cross-owner copy|所有者間コピー')} · ${String(j.actorUsername||j.source)} → ${String(j.destOwnerUsername||j.target)}`
    :`${statusName(String(j.kind||''))}${poolJobIdPart} · ${formatPoolJobEndpoint(j.sourceName,j.source,'source')} → ${formatPoolJobEndpoint(j.targetName,j.target,'target')}${scopePart}`
 const act=(name:string,op:string,cls='')=>{
  const expectedStatus=op==='pause'?'paused':op==='cancel'?'cancelled':'queued'
  const b=btn(name,()=>{
   const isStale=()=>Boolean(opts?.signal?.aborted||opts?.isStale?.())
   const startToken=opts?.captureContext?.()
   const cancelIdle=t('取消|Cancel|キャンセル')
   const cancelBusy=t('停止等待并关闭|Stop waiting and close|待機を中止して閉じる')
   const errEl=h('div','error')
   errEl.setAttribute('role','alert')
   let submitting=false,submittedOnce=false,closedEarly=false
   let d:HTMLDialogElement
   const triggerReadOnlyRefresh=()=>{
    if(isStale())return
    if(opts?.onRefreshOnly)opts.onRefreshOnly()
    else onUpdated(true,startToken)
   }
   const cancelBtn:HTMLButtonElement=btn('取消|Cancel|キャンセル',()=>{
    if(submitting&&!closedEarly){
     closedEarly=true
     if(d.open)d.close()
     if(!isStale()){
      toast(t('已停止等待并关闭弹窗（不会自动重发）；无法确认服务端是否已生效，请刷新后台任务列表核实。|Stopped waiting and closed the dialog (nothing will be re-sent automatically). It is uncertain whether the server applied the change; refresh Jobs to verify.|待機を中止して閉じました（自動再送は行いません）。サーバー側で反映されたかは未確認のため、タスク一覧を更新して確認してください。'),true)
     }
     return
    }
    if(d.open)d.close()
   },'outline')
   const confirmBtn:HTMLButtonElement=btn(name,async()=>{
    if(submitting||submittedOnce||isStale())return
    submitting=true
    submittedOnce=true
    confirmBtn.disabled=true
    cancelBtn.textContent=cancelBusy
    errEl.textContent=''
    try{
     const res:unknown=await post(item+'/'+op)
     submitting=false
     const closedByUser=closedEarly||!d.open
     if(d.open)d.close()
     if(isStale())return
     const returnedStatus=isPlainObj(res)&&typeof res.status==='string'?res.status.trim():''
     const knownStatus=['done','queued','running','paused','failed','cancelled'].includes(returnedStatus)
     if(returnedStatus===expectedStatus){
      onUpdated(closedByUser,startToken)
      const msg=t(jobOpToast[op]||done)
      queueMicrotask(()=>{if(!isStale())toast(msg)})
      return
     }
     triggerReadOnlyRefresh()
     if(knownStatus){
      const l=lang()
      const stLabel=statusName(returnedStatus)
      const msg=l==='en'
       ?`Server returned job status "${stLabel}"; refreshed the jobs list to verify.`
       :l==='ja'
        ?`サーバーはタスク状態「${stLabel}」を返しました。最新状態を確認するため一覧を更新しました。`
        :`服务器返回的最新任务状态为「${stLabel}」，已触发只读刷新以核实。`
      queueMicrotask(()=>{if(!isStale())toast(msg,returnedStatus==='failed')})
     }else if(!closedByUser){
      const uncMsg=t('未收到服务器明确的状态确认，无法确认该任务操作是否已生效（不会自动重发）；已触发只读刷新，请核实任务最新状态。|Did not receive explicit job status confirmation from the server (nothing will be re-sent automatically). A read-only refresh has been triggered—verify the job’s latest status.|サーバーから明確な状態確認を受信できませんでした（自動再送は行いません）。一覧を読み取り専用で更新して最新状態を確認してください。')
      queueMicrotask(()=>{if(!isStale())toast(uncMsg,true)})
     }
    }catch(e){
     submitting=false
     const closedByUser=closedEarly||!d.open
     if(e instanceof ApiError&&e.status===401){
      if(d.open)d.close()
      return
     }
     if(isStale()){
      if(d.open)d.close()
      return
     }
     if(isUncertainAdminJobResponse(e)){
      if(d.open)d.close()
      triggerReadOnlyRefresh()
      if(!closedByUser){
       toast(t('未收到服务器完整响应，无法确认该任务操作是否已生效（不会自动重发）；已触发只读刷新，请核实任务最新状态。|Did not receive a complete server response; it is uncertain whether the job action took effect (nothing will be re-sent automatically). A read-only refresh has been triggered—verify the latest job status.|サーバーから完全な応答を受信できなかったため、操作が反映されたか確認できません（自動再送は行いません）。一覧を更新して最新状態を確認してください。'),true)
      }
      return
     }
     if(e instanceof ApiError&&(e.status===404||e.status===409)){
      if(d.open)d.close()
      triggerReadOnlyRefresh()
      toast(message(e),true)
      return
     }
     if(isCopy&&op==='retry'&&e instanceof ApiError&&e.status===507&&e.code==='quota'){
      if(d.open)d.close()
      triggerReadOnlyRefresh()
      toast(t('目标文件夹所有者配额不足，未能重新排队复制任务（已完成项不受影响）。|Destination folder owner does not have enough quota to re-queue this copy job (completed items remain intact).|保存先フォルダ所有者の容量が不足しているため、このコピータスクを再キューできませんでした（完了済み項目は保持されます）。'),true)
      return
     }
     if(d.open){
      submittedOnce=false
      confirmBtn.disabled=false
      cancelBtn.textContent=cancelIdle
      errEl.textContent=message(e)
      confirmBtn.focus({preventScroll:true})
     }else{
      toast(message(e),true)
     }
    }
   },op==='cancel'?'danger':cls||'primary')
   d=modal(name,h('p','wrap',labelFor(op)),errEl,row(cancelBtn,confirmBtn))
   const onAbort=()=>{if(d.open)d.close()}
   opts?.signal?.addEventListener('abort',onAbort,{once:true})
   d.addEventListener('close',()=>{
    opts?.signal?.removeEventListener('abort',onAbort)
    if(submitting&&!closedEarly){
     closedEarly=true
     if(!isStale()){
      toast(t('已停止等待并关闭弹窗（不会自动重发）；无法确认服务端是否已生效，请刷新后台任务列表核实。|Stopped waiting and closed the dialog (nothing will be re-sent automatically). It is uncertain whether the server applied the change; refresh Jobs to verify.|待機を中止して閉じました（自動再送は行いません）。サーバー側で反映されたかは未確認のため、タスク一覧を更新して確認してください。'),true)
     }
    }
   },{once:true})
  },cls)
  b.dataset.jobRole=op
  b.setAttribute('aria-label',`${t(name)}：${jobCtx}`)
  return b
 }
 const allowQueue=(!isTranscode&&!isProbe&&!isCopy)||j.canRetry!==false
 if(j.status==='failed'){
  if(allowQueue)out.push(act('重新排队重试|Retry job|再試行','retry','primary'))
 }else if(j.status==='paused'){
  if(allowQueue)out.push(act('继续|Resume|再開','resume','primary'))
 }else out.push(act('暂停|Pause|一時停止','pause','outline'))
 out.push(act('取消|Cancel|中止','cancel','danger'))
 return out
}
function transcodeSourceBadge(stateVal:string){
 if(stateVal==='current')return h('span','stateTag poolTag','● '+t('当前版本|Current version|現在のバージョン'))
 if(stateVal==='historical')return h('span','stateTag warn poolTag','↺ '+t('历史版本（非当前）|Historical version (superseded)|履歴バージョン（最新版ではない）'))
 if(stateVal==='trashed')return h('span','stateTag bad poolTag','! '+t('原文件在回收站|Source in Trash|ゴミ箱に移動済み'))
 return h('span','stateTag bad poolTag','⊘ '+t('原版本已移除|Source version removed|元バージョン削除済み'))
}
function transcodeJobProgress(j:Data){
 if(String(j.kind||'')!=='transcode')return null
 const st=String(j.status||'')
 const ss=String(j.sourceState||'missing')
 const fileLabel=String(j.fileName||j.source||j.id)
 const ownerPart=j.ownerUsername?'（'+String(j.ownerUsername)+'）':''
 const parts:Child[]=[]
 if(j.ownerUsername)parts.push(hint(t(labels.ownerUsername)+'：'+String(j.ownerUsername)))
 if(j.versionId)parts.push(hint(t(labels.versionId)+'：'+String(j.versionId)))
 if(ss==='historical'&&j.currentVersionId&&j.currentVersionId!==j.versionId){
  parts.push(hint(t(labels.currentVersionId)+'：'+String(j.currentVersionId)))
 }
 if(j.updated)parts.push(hint(t(labels.updatedAt)+'：'+date(String(j.updated))))
 const box=h('div','stack jobBox',
  row(h('strong','wrap',statusName('transcode')+'：'+fileLabel+ownerPart),jobBadge(st),transcodeSourceBadge(ss)),
  parts.length?h('div','row poolFacts',...parts):null
 )
 if(ss==='historical'){
  box.append(hint('此任务绑定的是较早的历史版本，该文件当前已有更新版本；转码缓存按内容哈希独立存放，该任务结果仅用于对应历史版本预览，绝不会覆盖或替换当前版本预览。|This job is bound to an older historical version while the file has a newer current version. Transcode outputs are content-addressed, so its result serves only that historical version and never overwrites the current version preview.|このタスクは古い履歴バージョンに紐づいており、ファイルには新しい最新版があります。変換キャッシュは内容ハッシュ別に管理されるため、結果は履歴バージョンのみに使われ最新版のプレビューを上書きしません。'))
 }else if(ss==='trashed'){
  box.append(hint('原文件当前位于回收站，无法继续或重试转码；如需处理，请先还原原文件后再重试，或取消该任务。|The source file is in Trash and cannot be transcoded. Restore the file first before retrying, or cancel this job.|元ファイルがゴミ箱にあるため変換できません。復元してから再試行するか、このタスクを中止してください。'))
 }else if(ss==='missing'){
  box.append(hint(st==='done'||st==='cancelled'
   ?'该任务原对应的文件版本现已移除或被版本上限淘汰（不影响当前版本预览）。|The file version originally targeted by this job has since been removed or evicted (does not affect the current version preview).|このタスクが対象としていたバージョンは現在削除または整理済みです（最新版のプレビューには影響しません）。'
   :'该任务对应的源文件版本已移除或被版本上限淘汰，无法继续或重试；若文件已上传新版本，请直接预览最新文件触发新版本转码，并可取消此旧任务。|The source version for this job was removed or evicted and cannot run or be retried. If a newer version was uploaded, preview the latest file to trigger transcoding for it, and cancel this stale job.|元のバージョンは削除または世代上限で整理されたため実行・再試行できません。最新版をプレビューして新しい変換を開始し、この古いタスクは中止してください。'))
 }
 if(j.configObsolete&&st!=='done'&&st!=='cancelled'){
  box.append(hint('站点转码分辨率设置（media.height）已变更，旧任务标识不再匹配当前设置，无法重试；请取消旧任务并从文件预览重新触发。|Site transcode height (media.height) has changed so this job is obsolete and cannot be retried. Cancel it and re-trigger from file preview.|サイトの変換解像度設定（media.height）が変更されたためこのタスクは無効になりました。中止してファイルプレビューから再度開始してください。'))
 }
 if(j.transcodeEnabled===false&&st!=='done'&&st!=='cancelled'){
  box.append(hint('管理员已关闭完整转码，当前无法执行或重试；如需启用请在 A7 媒体设置中开启。|Full transcoding is disabled by the administrator. Enable it in A7 Media settings before retrying.|管理者により完全再エンコードが無効化されています。再試行するには A7 メディア設定で有効にしてください。'))
 }
 if(st==='failed'){
  const errReason=String(j.errorReason||'')
  const errText=errReason==='tmp_limit_exceeded'
   ?t('转换临时空间超出上限，该任务已中止并释放本次临时文件（不影响其他活跃任务，不写入 SSD）。请在 A7 媒体设置核对处理临时区上限后重试。|Conversion stopped because the temporary processing space limit was exceeded. Only this job’s temporary files were cleaned up (other active jobs are unaffected; SSD is never used). Review the temporary workspace limit in A7 Media settings before retrying.|一時変換領域の上限を超えたためこのタスクを中止し、一時ファイルを解放しました（他の実行中タスクには影響せず、SSD へは退避しません）。A7 メディア設定で一時処理領域の上限を確認してから再試行してください。')
   :errReason==='cache_limit_exceeded'
    ?t('转码输出超出站点预览缓存上限，任务已中止并释放临时文件（原有缓存未受影响）。请在 A7 媒体设置调整缓存上限后重试。|Transcode output exceeded the site preview cache limit. Temporary files were cleaned up and existing cache was preserved. Adjust the cache limit in A7 Media settings before retrying.|変換出力がサイトのプレビューキャッシュ上限を超えたため中止し、一時ファイルを解放しました（既存キャッシュは保持されます）。A7 メディア設定で上限を調整してから再試行してください。')
    :String(j.error||t('视频转换失败|Video conversion failed|動画変換に失敗しました'))
  const errBox=h('p','error snapAlert',errText)
  errBox.setAttribute('role','alert')
  box.append(errBox)
 }
 return box
}
function probeJobProgress(j:Data){
 if(String(j.kind||'')!=='probe')return null
 const st=String(j.status||'')
 const ss=String(j.sourceState||'missing')
 const fileLabel=String(j.fileName||j.source||j.id)
 const ownerPart=j.ownerUsername?'（'+String(j.ownerUsername)+'）':''
 const parts:Child[]=[]
 if(j.ownerUsername)parts.push(hint(t(labels.ownerUsername)+'：'+String(j.ownerUsername)))
 if(j.versionId)parts.push(hint(t(labels.versionId)+'：'+String(j.versionId)))
 if(ss==='historical'&&j.currentVersionId&&j.currentVersionId!==j.versionId){
  parts.push(hint(t(labels.currentVersionId)+'：'+String(j.currentVersionId)))
 }
 if(j.updated)parts.push(hint(t(labels.updatedAt)+'：'+date(String(j.updated))))
 const box=h('div','stack jobBox',
  row(h('strong','wrap',statusName('probe')+'：'+fileLabel+ownerPart),jobBadge(st),transcodeSourceBadge(ss)),
  parts.length?h('div','row poolFacts',...parts):null
 )
 if(ss==='trashed'){
  box.append(hint('原文件当前位于回收站，无法继续或重试媒体探测；如需处理，请先还原原文件后再重试，或取消该任务。|The source file is in Trash and cannot be probed. Restore it before retrying, or cancel this job.|元ファイルがゴミ箱にあるため解析できません。復元してから再試行するか、このタスクを中止してください。'))
 }else if(ss==='missing'){
  box.append(hint(st==='done'||st==='cancelled'
   ?'该探测任务原对应的文件版本现已移除（不会影响当前版本详情）。|The file version originally targeted by this probe job has since been removed (does not affect the current version).|この解析タスクが対象としていたバージョンは現在削除済みです（最新版の詳細には影響しません）。'
   :'该探测任务对应的源文件版本已移除，无法继续或重试，可取消此旧任务。|The source version for this probe job was removed and cannot be retried; cancel this stale job.|元のバージョンは削除済みのため再試行できません。この古いタスクは中止してください。'))
 }
 if(st==='failed'){
  const errBox=h('p','error snapAlert',String(j.error||t('媒体探测失败|Media probing failed|メディア解析に失敗しました')))
  errBox.setAttribute('role','alert')
  box.append(errBox)
 }
 return box
}
function copyJobProgress(j:Data){
 if(String(j.kind||'')!=='copy')return null
 const st=String(j.status||'')
 const actor=String(j.actorUsername||j.source||'')
 const destOwner=String(j.destOwnerUsername||j.target||'')
 const destFolder=j.destFolderName?' / '+String(j.destFolderName):''
 const parts:Child[]=[
  hint(`${t(labels.doneItems)}：${Number(j.doneItems??j.done??0)} / ${Number(j.totalItems||0)}`)
 ]
 if(typeof j.remaining==='number'&&j.remaining>0){
  const remBytes=typeof j.remainingBytes==='number'?'（'+size(j.remainingBytes)+'）':''
  parts.push(hint(`${t(labels.remaining)}：${j.remaining}${remBytes}`))
 }
 if(typeof j.reservedBytes==='number'&&j.reservedBytes>0){
  parts.push(hint(`${t(labels.reservedBytes)}：${size(j.reservedBytes)}`))
 }
 if(typeof j.skippedItems==='number'&&j.skippedItems>0){
  parts.push(hint(`${t(labels.skippedItems)}：${j.skippedItems}`))
 }
 if(typeof j.failedItems==='number'&&j.failedItems>0){
  parts.push(h('span','error',`${t(labels.failedItems)}：${j.failedItems}`))
 }
 if(j.updated)parts.push(hint(t(labels.updatedAt)+'：'+date(String(j.updated))))
 const box=h('div','stack jobBox',
  row(h('strong','wrap',t('跨所有者复制|Cross-owner copy|所有者間コピー')+'：'+actor+' → '+destOwner+destFolder),jobBadge(st)),
  h('div','row poolFacts',...parts)
 )
 if(['queued','running','paused'].includes(st)&&typeof j.reservedBytes==='number'&&j.reservedBytes>0){
  box.append(hint('口径区分：此处为目标所有者的用户配额预占（覆盖本任务全部未完成项，暂停期间保持不释放）；仅当前正在写入某存储池的单项会占用该池的「池级写入预占」。|Scope note: this is the destination owner’s user quota reservation (covering all remaining items, kept while paused); only the file currently writing to a target pool holds that pool’s write reservation.|区分：ここは保存先所有者のユーザー容量予約（未完了項目全体・一時停止中も維持）です。現在プールへ書き込み中の項目のみが当該プールの「プール書き込み予約」を占有します。'))
 }
 if(st==='failed'){
  const errBox=h('p','error snapAlert',formatCopyJobError(j.error))
  errBox.setAttribute('role','alert')
  box.append(errBox)
 }
 return box
}
function goAdminJobs(presetKind=''){
 try{
  if(presetKind)sessionStorage.setItem('drive.admin.jobs.kind',presetKind)
  else sessionStorage.removeItem('drive.admin.jobs.kind')
 }catch{}
 go('admin/jobs')
}
function formatPoolJobEndpoint(name:unknown,pid:unknown,role:'source'|'target'):string{
 const p=typeof pid==='string'?pid.trim():''
 const n=typeof name==='string'?name.trim():''
 if(n&&p&&n!==p)return `${n} (${p})`
 if(n&&p)return n
 if(p)return `${p}（${t('名称暂缺|name unavailable|名称未取得')}）`
 if(n)return `${n}（${t('池编号暂缺|pool ID unavailable|プールID未取得')}）`
 return role==='source'
  ?t('来源池信息暂缺|Source pool unavailable|移行元プール情報未取得')
  :t('目标池信息暂缺|Target pool unavailable|移行先プール情報未取得')
}
function poolJobRemoteScopeLabel(scope:string):string{
 if(scope==='job')return t('按本次任务对象单独关联|Per-job tracked objects|本タスク対象ごとに個別追跡')
 if(scope==='source_target_legacy')return t('升级前按来源→目标兜底关联|Pre-upgrade source→target fallback|アップグレード前（移行元→移行先暫定）')
 if(scope==='legacy_untracked')return t('升级前历史任务（无对象关联）|Pre-upgrade historical (untracked)|アップグレード前履歴（個別追跡なし）')
 return scope
}
function poolJobCleanupWait(j:Data):string{
 const wait=j.replicaCleanupWait
 if(j.kind!=='migrate'||j.status!=='queued'||!isPlainObj(wait))return ''
 if(wait.reason==='backup_retention'&&typeof wait.eligibleAt==='string'&&Number.isFinite(Date.parse(wait.eligibleAt))){
  return t('正在等待回收目标池的到期副本。受备份保留期限制，最早可于 %time 回收。实际完成时间取决于后台处理。|Waiting for cleanup of the expired replica in the target pool. Backup retention prevents cleanup before %time. Completion depends on background processing.|移行先プールの期限切れレプリカの回収を待っています。バックアップの保持期間が終了する %time 以降に回収可能になります。完了時刻はバックグラウンド処理によって異なります。').replace('%time',date(wait.eligibleAt))
 }
 return t('正在等待回收目标池的到期副本。|Waiting for the expired replica in the target pool to be reclaimed.|移行先プールの期限切れレプリカの回収を待っています。')
}
const migrationTimeLabel='预计剩余传输时间|Estimated remaining transfer time|残りの転送時間（目安）'
function poolJobDetailFacts(j:Data):HTMLElement{
 const box=div()
 const addRow=(labelKey:string,val:string)=>{
  box.append(row(h('small','muted',t(labelKey)),h('span','wrap',val)))
 }
 const jid=typeof j.id==='string'&&j.id.trim()?j.id.trim():''
 const kind=typeof j.kind==='string'?j.kind.trim():''
 const st=typeof j.status==='string'?j.status.trim():''
 const stText=st?(KNOWN_POOL_JOB_STATUSES.has(st)?statusName(st):`${t(unknownCap)}（${st}）`):t('状态未知|Status unknown|状態不明')
 const dstId=typeof j.target==='string'?j.target.trim():''
 const dstDriver=typeof j.targetDriver==='string'?j.targetDriver.trim():''
 const dstStatus=typeof j.targetStatus==='string'?j.targetStatus.trim():''
 const scope=typeof j.remoteScope==='string'?j.remoteScope.trim():''
 addRow('任务编号|Job ID|タスクID',jid||t(unknownCap))
 addRow(labels.kind,kind?statusName(kind):t(unknownCap))
 const skipped=migrationSkips(j)
 addRow(labels.status,st==='done'&&skipped?t(endedWithSkips):stText)
 const cleanupWait=poolJobCleanupWait(j)
 if(cleanupWait)addRow('等待原因|Reason for waiting|待機理由',cleanupWait)
 const eta=migrationETA(j)
 if(eta)addRow(migrationTimeLabel,eta)
 if(kind==='migrate')addRow(scopeLabel,scopeText(j.migrationScope))
 if(skipped)addRow('未迁移明细|Skipped items|未移行の内訳',skipped)
 addRow(labels.sourceName,formatPoolJobEndpoint(j.sourceName,j.source,'source'))
 addRow(labels.targetName,formatPoolJobEndpoint(j.targetName,j.target,'target'))
 if(dstDriver)addRow('目标存储池驱动|Target pool driver|移行先プールドライバ',dstDriver==='local'?t('本地文件系统|Local filesystem|ローカルファイルシステム'):dstDriver)
 else if(dstId)addRow('目标存储池驱动|Target pool driver|移行先プールドライバ',t('信息暂缺（未推断）|Unavailable (not inferred)|情報未取得（推測なし）'))
 if(dstStatus)addRow('目标存储池状态|Target pool status|移行先プール状態',statusName(dstStatus))
 else if(dstId)addRow('目标存储池状态|Target pool status|移行先プール状態',t('信息暂缺（未推断）|Unavailable (not inferred)|情報未取得（推測なし）'))
 if(scope)addRow('远端核对口径|Remote verification scope|リモート検証区分',poolJobRemoteScopeLabel(scope))
 if(typeof j.tracked==='boolean')addRow('按任务对象追踪|Per-job object tracking|タスク別オブジェクト追跡',t(j.tracked?'是|Yes|はい':'否|No|いいえ'))
 addRow(labels.done,finiteNonNeg(j.done)?String(j.done):t(unknownCap))
 if(st==='cancelled'){
  addRow(labels.remaining,t('任务已取消，不再统计|Not tracked after cancellation|中止後は集計しません'))
 }else{
  addRow(labels.remaining,finiteNonNeg(j.remaining)?String(j.remaining):t(unknownCap))
 }
 if(finiteNonNeg(j.remainingBytes))addRow(labels.remainingBytes,size(j.remainingBytes))
 if(finiteNonNeg(j.trackedObjects))addRow(labels.trackedObjects,String(j.trackedObjects))
 if(finiteNonNeg(j.remotePending))addRow(labels.remotePending,String(j.remotePending))
 if(finiteNonNeg(j.remoteFailed))addRow(labels.remoteFailed,String(j.remoteFailed))
 if(finiteNonNeg(j.remoteUnverified))addRow(labels.remoteUnverified,String(j.remoteUnverified))
 if(finiteNonNeg(j.targetPoolPending))addRow(labels.targetPoolPending,String(j.targetPoolPending))
 if(finiteNonNeg(j.targetPoolFailed))addRow(labels.targetPoolFailed,String(j.targetPoolFailed))
 const createdVal=j.created||j.createdAt
 if(createdVal)addRow(labels.created,date(String(createdVal)))
 const updatedVal=j.updated||j.updatedAt
 if(updatedVal)addRow(labels.updated,date(String(updatedVal)))
 if(typeof j.error==='string'&&j.error.trim())addRow(labels.error,formatPoolJobError(j.error))
 return box
}
function poolJobProgress(j:Data,compact=false,signal?:AbortSignal){
 const kind=String(j.kind||'')
 if(kind!=='migrate'&&kind!=='replicate')return null
 const srcId=typeof j.source==='string'?j.source.trim():''
 const srcName=typeof j.sourceName==='string'?j.sourceName.trim():''
 const dstId=typeof j.target==='string'?j.target.trim():''
 const dstName=typeof j.targetName==='string'?j.targetName.trim():''
 const srcLabel=formatPoolJobEndpoint(j.sourceName,j.source,'source')
 const dstLabel=formatPoolJobEndpoint(j.targetName,j.target,'target')
 const jid=typeof j.id==='string'?j.id.trim():''
 const st=typeof j.status==='string'?j.status.trim():''
 const doneCount=finiteNonNeg(j.done)?j.done:null
 const remCount=finiteNonNeg(j.remaining)?j.remaining:null
 const remPending=finiteNonNeg(j.remotePending)?j.remotePending:null
 const remFailed=finiteNonNeg(j.remoteFailed)?j.remoteFailed:null
 const remUnverified=finiteNonNeg(j.remoteUnverified)?j.remoteUnverified:null
 const hasRemoteCounts=remPending!==null||remFailed!==null||remUnverified!==null
 const poolPending=finiteNonNeg(j.targetPoolPending)?j.targetPoolPending:null
 const poolFailed=finiteNonNeg(j.targetPoolFailed)?j.targetPoolFailed:null
 const scope=typeof j.remoteScope==='string'?j.remoteScope.trim():''
 const isRemoteTarget=Boolean(scope)||(Boolean(j.targetDriver)&&j.targetDriver!=='local')
 const parts:Child[]=[
  hint(t('任务编号|Job ID|タスクID')+'：'+(jid||t(unknownCap))),
  kind==='migrate'&&h('p','muted wrap',t(scopeLabel)+'：'+scopeText(j.migrationScope)),
  hint(t(labels.done)+'：'+(doneCount===null?t(unknownCap):String(doneCount)))
 ]
 if(remCount!==null){
  const remBytes=finiteNonNeg(j.remainingBytes)?'（'+size(j.remainingBytes)+'）':''
  parts.push(hint(t(labels.remaining)+'：'+String(remCount)+remBytes))
 }else if(st==='cancelled'){
  parts.push(hint(t('剩余量：任务已取消，不再统计|Remaining: not tracked after cancellation|残り：中止後は集計しません')))
 }else{
  parts.push(hint(t(labels.remaining)+'：'+t(unknownCap)))
 }
 if(finiteNonNeg(j.trackedObjects)){
  parts.push(hint(t(labels.trackedObjects)+'：'+String(j.trackedObjects)))
 }
 if(hasRemoteCounts||(isRemoteTarget&&scope!=='legacy_untracked'&&st!=='cancelled')){
  parts.push(hint(t(labels.remotePending)+'：'+(remPending===null?t(unknownCap):String(remPending))))
  if(remFailed!==null&&remFailed>0)parts.push(h('span','error',t(labels.remoteFailed)+'：'+String(remFailed)))
  if(remUnverified!==null&&remUnverified>0)parts.push(h('span','error',t(labels.remoteUnverified)+'：'+String(remUnverified)))
 }
 const createdVal=j.created||j.createdAt
 if(createdVal)parts.push(hint(t(labels.created)+'：'+date(String(createdVal))))
 const updatedVal=j.updated||j.updatedAt
 if(updatedVal)parts.push(hint(t(labels.updatedAt)+'：'+date(String(updatedVal))))
 const hasUnfinishedCounts=(remCount!==null&&remCount>0)||(remPending!==null&&remPending>0)||(remFailed!==null&&remFailed>0)||(remUnverified!==null&&remUnverified>0)
 const skipped=migrationSkips(j)
 if(skipped)parts.push(h('p','wrap',skipped))
 const doneHasResidual=st==='done'&&hasUnfinishedCounts
 const badgeEl=doneHasResidual
  ?h('span','stateTag bad poolTag','! '+t('状态待核实（存在剩余/未校验）|Needs verification (unfinished counts)|要確認（残件・未検証あり）'))
  :st==='done'&&skipped?h('span','stateTag warn poolTag','! '+t(endedWithSkips)):jobBadge(st)
 const box=h('div',compact?'stack jobBox compact':'stack jobBox',
  row(h('strong','wrap',statusName(kind)+'：'+srcLabel+' → '+dstLabel),badgeEl),
  h('div','row poolFacts',...parts)
 )
 if(doneHasResidual){
  const incEl=h('p','error snapAlert wrap',t('回执状态虽标为完成，但仍报告存在剩余或未验证对象，切勿视为已全部完成；请刷新任务列表核实真实状态。|Receipt marks this job Done while still reporting remaining or unverified objects; do not treat it as fully completed—refresh Jobs to verify.|応答は完了となっていますが、残件または未検証オブジェクトが報告されています。完全完了とはみなさず一覧を更新して確認してください。'))
  incEl.setAttribute('role','alert')
  box.append(incEl)
 }else if(st==='done'&&(doneCount===null||remCount===null)){
  box.append(hint('回执缺少完整处理或剩余计数，当前仅按原始状态展示，不推断缺失数量。|Receipt is missing complete processed or remaining counts; showing raw status only without inferring missing numbers.|処理数または残件数が欠落しているため、元の状態のみ表示し欠落値は推測しません。'))
 }
 if(!srcId){
  box.append(hint('来源存储池编号暂缺，已按原样标注（未推断或归属其他存储池）。|Source pool ID is unavailable and shown as missing (not inferred or attributed to another pool).|移行元プールIDが未取得のためそのまま表示しています（他プールへ推測帰属しません）。'))
 }else if(!srcName){
  box.append(hint(t('来源存储池（%id）当前不在活跃存储池列表中（可能已退池或名称暂缺），以下仅展示该任务原始记录，不归属其他池。|Source pool (%id) is not in the active pool list (it may have been retired or its metadata is temporarily unavailable); showing this job’s record only without attributing it to another pool.|移行元プール（%id）は現在の稼働プール一覧にありません（削除済みまたは名称未取得の可能性があります）。本タスクの記録のみ表示し、他プールへ帰属しません。').replace('%id',srcId)))
 }
 if(!dstId){
  box.append(hint('目标存储池信息暂缺，已按原样标注（未匹配或显示其他存储池，不从该任务打开全池远端传输）。|Target pool info is unavailable and shown as missing (not attributed to another pool; target transfer shortcut disabled).|移行先プール情報が未取得のためそのまま表示しています（他プールへ帰属せず、転送リンクも無効化しています）。'))
 }else if(!dstName){
  box.append(hint(t('目标存储池（%id）当前不在活跃存储池列表中（可能已退池或名称暂缺），以下仅展示该任务原始记录，不推断目标池当前状态或归属其他池。|Target pool (%id) is not in the active pool list (it may have been retired or its metadata is temporarily unavailable); showing this job’s record only without inferring target state or attributing it to another pool.|移行先プール（%id）は現在の稼働プール一覧にありません（削除済みまたは名称未取得の可能性があります）。本タスクの記録のみ表示し、他プールへの帰属や状態推測は行いません。').replace('%id',dstId)))
 }
 if(doneCount!==null&&doneCount>0){
  if(st==='cancelled'){
   box.append(hint(t('部分已处理后已取消：已处理 %n 项（未全部完成），既有与已处理数据均保持不变。|Partially processed before cancellation: %n object(s) processed (not fully completed); existing and processed data remain intact.|一部処理後に中止：処理済み %n 件（完全完了ではありません）。既存・処理済みデータは保持されています。').replace('%n',String(doneCount))))
  }else if(st==='paused'&&(hasUnfinishedCounts||remCount===null)){
   box.append(hint(t('部分已处理（已暂停，尚未完成）：当前已处理 %n 项，已处理数据已保留，恢复后继续处理剩余对象。|Partially processed (paused, not finished): %n object(s) processed so far; processed data is preserved and resuming continues remaining objects.|一部処理済み（一時停止・未完了）：これまでに %n 件処理済みです。処理済みデータは保持され、再開後は残件を続行します。').replace('%n',String(doneCount))))
  }else if((st==='running'||st==='queued')&&hasUnfinishedCounts){
   box.append(hint(t('部分已处理（尚未完成）：当前已处理 %n 项，仍有剩余或待核对对象。|Partially processed (in progress, not finished): %n object(s) processed so far with remaining or pending verification items.|一部処理済み（進行中・未完了）：これまでに %n 件処理済みで、残件または検証待ちが残っています。').replace('%n',String(doneCount))))
  }else if(st==='failed'&&hasUnfinishedCounts){
   box.append(hint(t('部分已处理后失败（未全部完成）：当前已处理 %n 项，其余对象尚未完成。|Partially processed before failure (incomplete): %n object(s) processed; remaining objects did not complete.|一部処理後に失敗（未完了）：処理済み %n 件・残件は未完了です。').replace('%n',String(doneCount))))
  }
 }
 if(isRemoteTarget){
  if(scope==='job'){
   box.append(hint(st==='cancelled'
    ?'本任务已按实际处理对象单独记录；已取消的历史任务不再随目标池后续新传输变更状态，遗留未完成传输请在目标池“远端传输”查看。|This job tracked its own processed objects. Cancelled jobs do not change with later target transfers; inspect remaining items in target Remote transfers.|本タスクは処理対象ごとに記録されています。中止済みタスクは後続転送で変動しません。残件は移行先の「リモート転送」で確認してください。'
    :'远端进度按本次任务实际处理对象单独关联核对，不受同目标池其他或历史任务失败干扰；缺少追踪或完成记录绝不推定为成功。|Remote progress is verified strictly against objects processed by this job, isolated from other or prior jobs on the same target pool. Missing tracking or completion records never count as success.|リモート進捗は本タスクが処理した対象のみで検証し、同一ターゲット上の他タスクや過去タスクの失敗に影響されません。記録欠落は成功とみなしません。'))
  }else if(scope==='source_target_legacy'){
   box.append(hint('升级前创建的在途任务缺少单任务对象关联，当前按“来源→目标”关联对象兜底核对（同源同目标历史未完成项会一并计入）；缺少有效完成记录不推定为成功。|Pre-upgrade active job without per-job object tracking; falling back to source→target object relation (may include prior unfinished items for the same pair). Missing completion records never count as success.|アップグレード前に作成された進行中タスクのため、移行元→移行先の関連オブジェクトで暫定検証しています（同一ペアの過去未完了分を含む場合があります）。完了記録の欠落は成功とみなしません。'))
  }else if(scope==='legacy_untracked'){
   box.append(hint('历史任务（升级前创建，无按任务对象关联记录），仅展示原始任务状态，不回推或伪造远端传输归属。|Historical job created before per-job object tracking; shows original job status only without reconstructing or fabricating remote transfer attribution.|タスク別追跡導入前の履歴タスクです。元の状態のみ表示し、リモート転送の帰属は推測・再構成しません。'))
  }
 }
 const otherPending=poolPending!==null&&remPending!==null?Math.max(0,poolPending-remPending):0
 const otherFailed=poolFailed!==null&&remFailed!==null?Math.max(0,poolFailed-remFailed):0
 if(isRemoteTarget&&st!=='done'&&st!=='cancelled'&&(otherPending>0||otherFailed>0)){
  const l=lang()
  const poolNotice=l==='en'
   ?`Target pool-wide notice: ${otherPending} queued / ${otherFailed} failed transfer(s) belong to other uploads or prior jobs on this target pool and do not determine this job's status.`
   :l==='ja'
    ?`移行先プール全体通知：このターゲットプールには別アップロードや過去タスク由来の待機 ${otherPending} 件・失敗 ${otherFailed} 件がありますが、本タスクの完了判定には影響しません。`
    :`目标池全池提示：该目标池另有 ${otherPending} 项待传 / ${otherFailed} 项失败属于其他上传或历史任务对象（不误判本任务状态）。`
  box.append(hint(poolNotice))
 }
 const cleanupWait=poolJobCleanupWait(j)
 const eta=migrationETA(j)
 if(cleanupWait||eta){
  const notice=h('p','envNotice wrap',cleanupWait||(t(migrationTimeLabel)+'：'+eta))
  notice.setAttribute('role','status')
  box.append(notice)
 }else if(st==='queued'&&remCount===0&&remPending!==null&&remPending>0){
  box.append(hint('本地阶段已无剩余对象，正在等待目标远端写入与回读校验完成；未验证副本不计为完成，期间即便超过源副本原保留期限仍保留可读源数据。|No local objects remain; waiting for remote write and readback verification. Unverified copies never count as completed, and readable source copies remain protected even past retention expiry.|ローカル残件はありません。リモート書き込みと検証の完了待ちです（未検証コピーは完了扱いにならず、元データも保持期限経過後まで保護されます）。'))
 }
 if(st==='failed'){
  const capFailed=isPoolCapacityJobError(j.error)
  const errBox=h('p','error snapAlert',formatPoolJobError(j.error))
  errBox.setAttribute('role','alert')
  box.append(errBox)
  if(capFailed){
   box.append(hint('目标池提示：池预算同时扣除文件与副本已用、打包暂未释放空间与池级写入预占（上传及正在写入此池的跨所有者复制），实际可写容量同时受磁盘 10% 安全预留与在途未写预占限制；受保留期与小文件打包机制影响，删除或迁出文件不会立即腾出空间。请先前往「存储池」核对目标池实际可写容量与预算明细，在调高预算、扩容磁盘或待预占/保留期释放后再点击「重新排队重试」（已有完整本地保留副本的对象将由服务端复核是否可原位复用）。|Target pool note: pool budget deducts files & copies used, unreleased pack space, and pool-level write reservations (uploads and active cross-owner copies), and actual writable space is also capped by the 10% disk safety reserve and in-flight unwritten reservations. Deleting or migrating files does not free space immediately due to retention and small-file packing rules. Check the target pool’s actual writable space and budget breakdown in Storage pools before clicking Retry job (after raising budget, expanding disk, or waiting for reservations/retention to clear; intact local retained copies are re-checked on the server for in-place reuse).|移行先プールの注意：プール予算からはファイル・コピー使用量・パック内未解放容量・プール書き込み予約（アップロードおよび実行中の所有者間コピー）が差し引かれ、実際の書き込み可能容量にはディスクの 10% 安全予備と未書き込み予約の上限も適用されます。保持期間や小ファイルパックにより削除や移行では直ちに空きません。「ストレージプール」で実際の書き込み可能容量と内訳を確認し、予算引き上げ・ディスク拡張・予約や保持期限の解消後に「再試行」してください（正常なローカル保持コピーの再利用可否はサーバー側で再確認されます）。'))
  }
  box.append(
   hint('源池有效数据已保留（远端未确认完成前即便超期也不会清理最后一份已验证源副本），未校验副本不会算作成功；排除故障后点击“重新排队重试”仅继续处理剩余对象，不会重复记账。|Valid source data is preserved (retained even past expiry while remote transfer is unconfirmed) and unverified copies never count as succeeded. After resolving the issue, retrying resumes only remaining objects without double-counting.|移行元の有効データは保持され（リモート未確認の間は期限経過後も保護）、未検証コピーは完了扱いになりません。障害解消後に再試行すると残件のみ処理し、重複計上されません。')
  )
  const showTransfers=Boolean(dstId)&&((remFailed!==null&&remFailed>0)||(remUnverified!==null&&remUnverified>0)||otherFailed>0||isRemoteTarget)
  if(root()&&(showTransfers||!compact)){
   box.append(row(
    showTransfers&&btn(transfersLabel,()=>openTransfers(dstId,{poolName:dstLabel,signal}),'outline'),
    !compact&&link('前往存储池处理目标|Open storage pools|ストレージプールへ','admin/pools','outline')
   ))
  }
 }
 if(compact&&root()){
  const poolRouteHash=location.hash
  box.append(row(...jobActionButtons(j,()=>{if(!signal?.aborted&&location.hash===poolRouteHash)state.refresh()},{signal,isStale:()=>Boolean(signal?.aborted||location.hash!==poolRouteHash||!box.isConnected)}),btn('查看后台任务|View jobs|タスク一覧',()=>goAdminJobs(),'outline')))
 }
 return box
}
function retireBlockerEntries(pool:Data,retire:Data,onNav?:()=>void,onRefresh?:()=>void,signal?:AbortSignal):{text:string;actions?:HTMLElement[]}[]{
 const navLink=(label:string,dest:string)=>btn(label,()=>{
  onNav?.()
  if(dest==='admin/jobs')goAdminJobs()
  else go(dest)
 },'outline')
 const refreshAction=()=>btn('刷新复核|Refresh|再確認',()=>{
  if(onRefresh)onRefresh()
  else state.refresh()
 },'outline')
 const listOut:{text:string;actions?:HTMLElement[]}[]=[]
 const codes:string[]=Array.isArray(retire.blockers)?retire.blockers.map(String):[]
 const l=lang()
 for(const code of codes){
  if(code==='default'){
   listOut.push({text:t('默认存储池永久受保护，禁止退池。|The default storage pool is permanently protected and cannot be retired.|既定ストレージプールは恒久保護されており削除できません。')})
  }else if(code==='active_jobs'){
   const total=Number(retire.activeJobs||0)
   const hasBreakdown=typeof retire.activePoolJobs==='number'||typeof retire.activeCopyWriting==='number'||typeof retire.activeCopyCleaning==='number'
   const poolJobsCnt=hasBreakdown?Number(retire.activePoolJobs||0):Math.max(0,total-Number(retire.activeCopyItems||0))
   const copyWriting=typeof retire.activeCopyWriting==='number'?Number(retire.activeCopyWriting||0):Number(retire.activeCopyItems||0)
   const copyCleaning=typeof retire.activeCopyCleaning==='number'?Number(retire.activeCopyCleaning||0):0
   const actions:HTMLElement[]=[]
   if(poolJobsCnt>0||copyWriting>0||(poolJobsCnt===0&&copyWriting===0&&copyCleaning===0)){
    actions.push(navLink(adminPages.jobs,'admin/jobs'))
   }
   if(copyWriting>0||copyCleaning>0){
    actions.push(refreshAction())
   }
   let text=''
   if(poolJobsCnt>0&&copyWriting===0&&copyCleaning===0){
    text=l==='en'?`${poolJobsCnt} unfinished pool migration/replication job(s) reference this pool. Wait for completion or cancel them in Jobs.`
     :l==='ja'?`未完了のプール移行・複製タスクが ${poolJobsCnt} 件あります。「タスク」で完了を待つか中止してください。`
     :`存在 ${poolJobsCnt} 个未结束的池迁移或池复制任务，请先在「后台任务」等待完成或取消。`
   }else if(poolJobsCnt===0&&copyWriting>0&&copyCleaning===0){
    text=l==='en'?`${copyWriting} cross-owner copy item(s) are actively writing to this pool (holding pool-level write reservation). Wait for writing to finish, cancel in Jobs, or set this pool read-only to abort writing, then click Refresh to re-check.`
     :l==='ja'?`所有者間コピー ${copyWriting} 件がこのプールへ書き込み中です（プール書き込み予約を保持）。完了を待つか「タスク」で中止、または読み取り専用にして書き込みを中断し、終了後に「再確認」を押してください。`
     :`存在 ${copyWriting} 项跨所有者复制正在写入此存储池（占用本池写入预占）。请等待写入完成、在「后台任务」取消，或先将池设为只读以中止写入，结束后点击「刷新复核」。`
   }else if(poolJobsCnt===0&&copyWriting===0&&copyCleaning>0){
    text=l==='en'?`${copyCleaning} cancelled or stopped cross-owner copy item(s) are finishing temp-file cleanup on this pool (reservations already released). No further cancellation needed—wait briefly and click Refresh to verify clearance.`
     :l==='ja'?`中止・停止済みの所有者間コピー ${copyCleaning} 件がこのプール上の一時ファイルを終了処理・削除中です（予約容量は解放済み）。追加の中止操作は不要です。少し待ってから「再確認」を押して解除を確認してください。`
     :`存在 ${copyCleaning} 项已取消或中止的跨所有者复制正在收尾关闭并清理此池临时文件（预占已释放）；无需额外取消，请稍候片刻后点击「刷新复核」确认解除。`
   }else if(poolJobsCnt>0||copyWriting>0||copyCleaning>0){
    const parts:string[]=[]
    if(poolJobsCnt>0){
     parts.push(l==='en'?`${poolJobsCnt} pool migration/replication job(s)`:l==='ja'?`プール移行・複製 ${poolJobsCnt} 件`:`池迁移/池复制任务 ${poolJobsCnt} 个`)
    }
    if(copyWriting>0){
     parts.push(l==='en'?`${copyWriting} cross-owner copy item(s) actively writing`:l==='ja'?`所有者間コピー書き込み中 ${copyWriting} 件`:`跨所有者复制正在写入 ${copyWriting} 项`)
    }
    if(copyCleaning>0){
     parts.push(l==='en'?`${copyCleaning} cancelled/stopped copy item(s) finishing temp-file cleanup`:l==='ja'?`中止・停止後の一時ファイル終了処理中 ${copyCleaning} 件`:`取消/中止后正在收尾清理临时文件 ${copyCleaning} 项`)
    }
    text=l==='en'?`${total} active job/copy item(s) block retirement (incl. ${parts.join(', ')}). Handle active jobs in Jobs and wait for any temp-file cleanup to finish, then click Refresh to re-check.`
     :l==='ja'?`計 ${total} 件の進行中タスク／コピーにより退池できません（内訳：${parts.join('、')}）。未完了タスクの処理と一時ファイル終了処理の完了後に「再確認」を押してください。`
     :`共有 ${total} 项活跃任务阻塞退池（含${parts.join('、')}）。请先处理未结束任务并等待临时文件收尾完成后点击「刷新复核」。`
   }else{
    text=l==='en'?`${total} unfinished job(s) reference this pool. Wait for completion or cancel them in Jobs, then refresh.`
     :l==='ja'?`未完了のタスクが ${total} 件あります。「タスク」で完了を待つか中止してから更新してください。`
     :`存在 ${total} 个未结束的任务阻塞退池，请先在「后台任务」等待完成或取消后刷新。`
   }
   listOut.push({text,actions})
  }else if(code==='pinned_users'){
   const n=Number(retire.pinnedUsers||0)
   listOut.push({
    text:l==='en'?`${n} user(s) are pinned to this pool. Unassign their pool in Users and quotas first.`
     :l==='ja'?`${n} 人のユーザーがこのプールに固定されています。「ユーザーと容量」で指定を解除してください。`
     :`有 ${n} 位用户指定了此存储池，请先在「用户与配额」解除其存储池绑定。`,
    actions:[navLink(adminPages.users,'admin/users')]
   })
  }else if(code==='pinned_rules'){
   const n=Number(retire.pinnedRules||0)
   const jumpRulesBtn=btn('前往分配规则|Jump to allocation rules|割り当てルールへ移動',()=>{
    onNav?.()
    const heading=document.querySelector<HTMLElement>('[data-pool-rules-heading="1"]')
    if(heading){
     heading.scrollIntoView({block:'start'})
     heading.focus({preventScroll:true})
    }else{
     go('admin/pools')
    }
   },'outline')
   listOut.push({
    text:l==='en'?`${n} site-default or user-group storage rule(s) still reference this pool. Remove this pool from those allocation rules first.`
     :l==='ja'?`サイト既定またはユーザーグループの保存先ルール ${n} 件がこのプールを参照しています。先に割り当てルールから除外してください。`
     :`有 ${n} 条全站默认或用户组存储分配规则仍引用此存储池，请先在「存储池」下方的分配规则中移除该池。`,
    actions:[jumpRulesBtn]
   })
  }else if(code==='uploads'){
   const n=Number(retire.uploads||0)
   listOut.push({
    text:l==='en'?`${n} in-flight or uncleaned upload session(s) exist on this pool. Set the pool read-only to block new uploads and wait for sessions to finish, cancel, or expire.`
     :l==='ja'?`進行中または未整理のアップロードが ${n} 件あります。読み取り専用にして新規受付を止め、完了・中止・期限切れを待ってください。`
     :`存在 ${n} 个在途或未清理上传会话。建议先设为只读阻止新上传，待其完成、取消或到期回收。`
   })
  }else if(code==='blobs'){
   const n=Number(retire.blobs||0)
   listOut.push({
    text:l==='en'?`${n} active primary object(s) still reside on this pool. Set the pool read-only, run Migrate to a healthy writable pool, and wait until the job completes.`
     :l==='ja'?`有効な主オブジェクトが ${n} 件残っています。読み取り専用にした上で正常な書き込み可能プールへ「移行」し、完了を待ってください。`
     :`仍有 ${n} 个活跃主对象位于此池。请先设为只读阻止新写入，再发起「迁移」至健康可写池并等待迁移完成。`
   })
  }else if(code==='replicas'){
   const total=Number(retire.replicas||0)
   const timed=Number(retire.timedReplicas||0)
   const perm=Number(retire.permanentReplicas||0)
   const unconfirmed=Number(retire.unconfirmedRemoteReplicas||0)
   const until=retire.replicaKeepUntil?date(String(retire.replicaKeepUntil)):''
   const parts:string[]=[]
   if(timed>0){
    parts.push(l==='en'?`${timed} timed retention replica(s)${until?' (latest expiry: '+until+')':''} — wait for the natural retention period to expire (bypassing 7-day protection is prohibited).`
     :l==='ja'?`保持期限付きコピー ${timed} 件${until?'（最遅期限：'+until+'）':''} — 自然満了を待ってください（7日間保護の回避は禁止）。`
     :`含 ${timed} 个保留期副本${until?'（最晚到期：'+until+'）':''}，须等待保留期自然到期（禁止绕过 7 天保护）。`)
   }
   if(unconfirmed>0){
    parts.push(l==='en'?`${unconfirmed} replica(s) remain protected past expiry because the remote target has not confirmed verified transfer completion; complete remote transfer verification on the target pool first.`
     :l==='ja'?`うち ${unconfirmed} 件は移行先リモートでの検証済み転送が未完了のため期限経過後も継続保護されています。先に移行先プールの転送検証を完了してください。`
     :`其中 ${unconfirmed} 个副本因目标远端尚未确认传输完成而被持续保护（即便超过原保留期限也不会自动清理，以防丢失最后一份已验证源数据），请先在目标池完成远端传输验证。`)
   }
   if(perm>0){
    parts.push(l==='en'?`${perm} permanent replicated copy(ies) (no automatic expiry) — cannot retire until source file versions are purged or dereferenced per policy.`
     :l==='ja'?`恒久複製コピー ${perm} 件（自動期限なし）— 対象ファイル版が整理され参照が外れるまで退池できません。`
     :`含 ${perm} 个常规复制副本（无自动到期时间），须待对应对象版本清理并解除引用后方可退池。`)
   }
   if(!parts.length){
    parts.push(l==='en'?`${total} replica(s) still exist on this pool.`
     :l==='ja'?`コピーが ${total} 件残っています。`
     :`仍有 ${total} 个副本记录。`)
   }
   listOut.push({text:parts.join(' ')})
  }else if(code==='garbage'){
   const total=Number(retire.garbage||0)
   const readyCnt=Number(retire.garbageReady||0)
   const eligibleAt=retire.garbageEligibleAt?date(String(retire.garbageEligibleAt)):''
   let msg=''
   if(readyCnt===0&&eligibleAt){
    msg=l==='en'?`${total} pending garbage item(s) are deferred by backup retention until ${eligibleAt}.`
     :l==='ja'?`削除待ちゴミ ${total} 件はバックアップ保持のため ${eligibleAt} まで待機中です。`
     :`有 ${total} 条待清理垃圾处于备份保留延迟期（最晚至 ${eligibleAt}），到期后由后台回收。`
   }else if(readyCnt>0&&pool.status==='readonly'){
    msg=l==='en'?`${total} garbage item(s) (${readyCnt} eligible), but read-only pools do NOT run background GC. Schedule a no-new-write maintenance window, temporarily switch this pool to Active so GC can drain it (note: while Active it may be selected for new writes and is not guaranteed to be excluded), then re-verify before retiring.`
     :l==='ja'?`削除待ちゴミ ${total} 件（うち実行可能 ${readyCnt} 件）がありますが、読み取り専用プールはGCを実行しません。新規書き込みを避けるメンテナンス時間帯に一時的に「有効」へ戻してGC完了を待ち（有効中は新規書き込み先として選ばれる可能性があり自動除外は保証されません）、参照を再確認してから削除してください。`
     :`有 ${total} 条待清理垃圾（${readyCnt} 条已到期），但只读池不执行后台垃圾回收。请先安排避免新写入的维护窗口，临时恢复为「读写」待后台清理完成并复核引用（注意：恢复读写期间该池仍可能被选中承接新写入，不能保证自动排除），再执行退池。`
   }else if(pool.suspendedReason==='revoked'){
    msg=l==='en'?`${total} garbage item(s) waiting; node is unapproved or revoked so GC is skipped. Complete approval in Node enrollments first.`
     :l==='ja'?`削除待ちゴミ ${total} 件。ノード未承認または取消済みのためGCがスキップされています。先にノード登録で承認してください。`
     :`有 ${total} 条待清理垃圾，因节点未获批或已撤销被后台回收跳过，请先在「节点登记」完成审批。`
   }else if(pool.suspendedReason){
    msg=l==='en'?`${total} garbage item(s) waiting; remote pool is halted so GC is skipped. Verify credentials and retry remote transfers first.`
     :l==='ja'?`削除待ちゴミ ${total} 件。リモート一時停止中のためGCがスキップされています。認証確認後に転送を再試行してください。`
     :`有 ${total} 条待清理垃圾，因远端池已暂停被后台回收跳过，请核对凭据并手动重试恢复远端连接。`
   }else if(pool.driver&&pool.driver!=='local'){
    msg=l==='en'?`${total} remote garbage item(s) waiting for synchronous remote delete confirmation (HTTP 200/204 or SFTP 0). Unconfirmed deletes continue blocking retirement; no unapproved force-clear exists.`
     :l==='ja'?`リモート削除待ちゴミ ${total} 件。同期削除の成功確認（HTTP 200/204 または SFTP 0）が必要です。未確認項目は削除を阻止し続けます（強制消込はありません）。`
     :`有 ${total} 条远端待清理垃圾，需等待远端同步删除成功确认（HTTP 200/204 或 SFTP 0）；未确认删除会继续阻止退池，无强制清账入口。`
   }else{
    msg=l==='en'?`${total} garbage item(s) waiting for background GC and empty-pack reclamation. Refresh to re-check.`
     :l==='ja'?`削除待ちゴミ ${total} 件がバックグラウンドGC待機中です。更新して再確認してください。`
     :`有 ${total} 条待清理垃圾等待后台回收与空包释放，请稍后刷新复核。`
   }
   listOut.push({text:msg})
  }else if(code==='transfers'){
   const total=Number(retire.transfers||0)
   const qCnt=Number(retire.transfersQueued||0)
   const fCnt=Number(retire.transfersFailed||0)
   const dCnt=Number(retire.transfersDone||0)
   const text=l==='en'?`${total} remote transfer record(s) remain (queued ${qCnt}, failed ${fCnt}, synced ${dCnt}). Resolve failed/queued transfers and wait for confirmed remote deletion after references clear; no force-clear exists.`
    :l==='ja'?`リモート転送記録が ${total} 件残っています（待機 ${qCnt}・失敗 ${fCnt}・同期済 ${dCnt}）。失敗／待機を解消し、参照解除後の同期削除完了を待ってください（強制消込なし）。`
    :`仍有 ${total} 条远端转存记录（待传 ${qCnt}、失败 ${fCnt}、已同步 ${dCnt}）。请处理失败/在途传输，并待引用解除后经远端同步删除确认清空（无强制清账入口）。`
   listOut.push({text,actions:[btn(transfersLabel,()=>openTransfers(String(pool.id||''),{poolName:String(pool.name||pool.id||''),signal}),'outline')]})
  }else if(code==='packed_staging'){
   const n=Number(retire.packedStaging||0)
   listOut.push({
    text:l==='en'?`${n} packed staging record(s) awaiting background cleanup.`
     :l==='ja'?`パック一時記録が ${n} 件、バックグラウンド整理待ちです。`
     :`有 ${n} 条已打包暂存记录等待后台清理。`
   })
  }else if(code==='pack_entries'){
   const n=Number(retire.packEntries||0)
   listOut.push({
    text:l==='en'?`${n} active small-file pack entry(ies) remain. Migrate objects out, wait for retention expiry, and let background GC reclaim empty packs (partial packs are never compacted).`
     :l==='ja'?`小ファイルパック内の有効エントリが ${n} 件残っています。移行と保持期限満了後、バックグラウンドGCによる空パック回収を待ってください。`
     :`仍有 ${n} 条小文件包有效条目。须迁出对象、等保留期满并经后台清理空包后方可退池（不压实部分有效包）。`
   })
  }else{
   listOut.push({
    text:l==='en'?`Blocked by remaining pool reference (${code}). Refresh and verify before retiring.`
     :l==='ja'?`残存参照（${code}）により退池できません。更新して確認してください。`
     :`存在未清空的存储池引用（${code}），请核实并清理后再试。`
   })
  }
 }
 return listOut
}
function retireReadinessBox(pool:Data,retire:Data,inModal=false,onNav?:()=>void,onRefresh?:()=>void,signal?:AbortSignal){
 const isDef=retire.isDefault===true
 const ready=retire.ready===true
 const entries=retireBlockerEntries(pool,retire,onNav,onRefresh,signal)
 const badge=isDef
  ?h('span','stateTag warn poolTag','⊘ '+t('默认池禁止退池|Default pool protected|既定プールは削除不可'))
  :ready
   ?h('span','stateTag poolTag','✓ '+t('无引用与在途写入阻塞（可尝试退池）|No reference or in-flight write blockers (ready to attempt retirement)|参照・進行中書き込みなし（削除実行可能）'))
   :h('span','stateTag bad poolTag','⊘ '+t('暂不可退池|Retirement blocked|削除不可')+' ('+entries.length+')')
 const kids:Child[]=[row(h('strong','',t('退池检查|Retirement readiness|退池チェック')),badge)]
 if(ready&&!isDef){
  const emptyPacks=Number(retire.emptyPacks||0)
  const note=emptyPacks>0
   ?(lang()==='en'?`References and in-flight writes are clear. Server lock-time checks still run on delete; ${emptyPacks} empty pack record(s) will be reclaimed after commit. Unknown orphan files are never auto-deleted.`
    :lang()==='ja'?`参照および進行中の書き込みはありません。削除時にはサーバー側ロック内で再確認し、空パック ${emptyPacks} 件はコミット後に回収されます（不明ファイルは自動削除しません）。`
    :`引用与在途写入已清空；提交退池时服务端仍会在写锁内复核所有引用、在途复制与包文件锁，${emptyPacks} 个空包将在提交后自动回收（未知孤儿文件不会自动删除）。`)
   :t('引用与在途写入已清空；提交退池时服务端仍会在写锁内复核所有引用、在途复制与包文件锁（未知孤儿文件不会自动删除）。|References and in-flight writes are clear. Server lock-time checks still verify references, in-flight copies, and pack locks on delete (unknown orphan files are never auto-deleted).|参照および進行中の書き込みはありません。削除時にサーバー側ロック内で全参照・進行中コピー・パックロックを再確認します（不明ファイルは自動削除しません）。')
  kids.push(hint(note))
 }else if(entries.length){
  const ul=h('ul','retireList')
  for(const item of entries){
   const li=h('li','',h('span','wrap',item.text))
   if(item.actions?.length)li.append(h('div','row',...item.actions))
   ul.append(li)
  }
  kids.push(ul)
 }
 const el=h('div',inModal?'stack retireBox modalRetire':'stack retireBox',...kids)
 return el
}
function showRetireBlockedModal(pool:Data,retire:Data){
 for(const prev of Array.from(document.querySelectorAll<HTMLDialogElement>('dialog.retireBlockedDlg[open]'))){
  prev.dataset.customFocus='1'
  prev.close()
 }
 let dlg:HTMLDialogElement|null=null
 const modalCtrl=new AbortController()
 const poolHeader=hint(`${String(pool.name||pool.id)} (${String(pool.id||'')})`)
 const body=div()
 const statusLine=h('p','muted wrap')
 statusLine.setAttribute('role','status')
 statusLine.setAttribute('aria-live','polite')
 statusLine.hidden=true
 const policyNote=hint('系统不提供强制退池或未经批准的清账入口；请在完成上述前置条件后刷新再试。|Force retirement and unapproved ledger clearing are not permitted. Complete the steps above, refresh, and retry.|強制削除や未承認の強制消込は提供しません。上記を解消してから更新し再試行してください。')
 let refreshing=false
 let closed=false
 let reqCtrl:AbortController|null=null
 let refreshBtn:HTMLButtonElement|null=null
 let closeBtn:HTMLButtonElement|null=null
 const renderBody=(curPool:Data,curRetire:Data)=>{
  policyNote.hidden=curRetire.ready===true
  body.replaceChildren(retireReadinessBox(curPool,curRetire,true,()=>dlg?.close(),()=>{void recheck()},modalCtrl.signal))
 }
 const recheck=async()=>{
  if(refreshing||closed||modalCtrl.signal.aborted)return
  refreshing=true
  let nowReady=false
  reqCtrl?.abort()
  const ctrl=new AbortController()
  reqCtrl=ctrl
  if(refreshBtn)refreshBtn.disabled=true
  try{
   const res:unknown=await api('/admin/pools','GET',undefined,ctrl.signal)
   if(closed||modalCtrl.signal.aborted||ctrl.signal.aborted||!dlg?.open)return
   if(!isPlainObj(res)||!Array.isArray(res.items)){
    throw Error(t('存储池列表返回格式异常，无法复核退池状态，请稍后重试。|Invalid storage pools response; cannot verify retirement readiness. Please retry.|ストレージプール一覧の応答形式が不正なため退池状態を再確認できません。再試行してください。'))
   }
   const items:unknown[]=res.items
   const fresh=items.find((x):x is Data=>isPlainObj(x)&&String(x.id||'')===String(pool.id||''))
   if(!fresh){
    pendingPoolFocus='refresh'
    state.refresh()
    dlg?.close()
    queueMicrotask(()=>toast(t('该存储池已完成退池或不再存在。|This storage pool has already been retired or no longer exists.|このストレージプールはすでに退池済みか存在しません。')))
    return
   }
   const rawRetire:unknown=fresh.retire
   if(!isPlainObj(rawRetire)||typeof rawRetire.ready!=='boolean'){
    throw Error(t('存储池退池检查字段缺失或格式异常，请稍后重试。|Invalid retirement readiness fields in response. Please retry.|退池チェック項目が不足または形式不正のため再確認できません。再試行してください。'))
   }
   pendingPoolFocus=String(pool.id||'')
   state.refresh()
   const nextRetire=rawRetire
   poolHeader.textContent=`${String(fresh.name||fresh.id)} (${String(fresh.id||'')})`
   nowReady=nextRetire.ready===true
   renderBody(fresh,nextRetire)
   statusLine.className='muted wrap'
   statusLine.setAttribute('role','status')
   statusLine.textContent=nowReady
    ?t('退池阻塞已全部解除，可关闭此窗口并执行「退池删除」。|All retirement blockers have cleared. Close this dialog to run Retire pool.|退池の残存項目はすべて解消されました。このウィンドウを閉じて「プールを削除」を実行できます。')
    :t('已获取服务端最新退池检查结果。|Refreshed latest server retirement check.|サーバーから最新の退池チェック結果を取得しました。')
   statusLine.hidden=false
  }catch(e){
   if(closed||modalCtrl.signal.aborted||ctrl.signal.aborted||!dlg?.open)return
   statusLine.className='error wrap'
   statusLine.setAttribute('role','alert')
   statusLine.textContent=message(e)
   statusLine.hidden=false
  }finally{
   if(reqCtrl===ctrl)reqCtrl=null
   refreshing=false
   if(refreshBtn)refreshBtn.disabled=false
   if(!closed&&!modalCtrl.signal.aborted&&dlg?.open){
    const target=nowReady&&closeBtn?.isConnected?closeBtn:refreshBtn
    if(target?.isConnected&&!target.disabled)target.focus({preventScroll:true})
   }
  }
 }
 refreshBtn=btn('刷新复核|Refresh|再確認',()=>{void recheck()},'outline')
 closeBtn=btn(closeText,()=>dlg?.close(),'end outline')
 renderBody(pool,retire)
 dlg=modal('无法退池：存在阻塞项|Cannot retire pool: blockers remain|退池できません：残存項目あり',
  poolHeader,
  body,
  statusLine,
  policyNote
 )
 dlg.classList.add('retireBlockedDlg')
 const onRouteChange=()=>{
  closed=true;modalCtrl.abort();reqCtrl?.abort();reqCtrl=null
  if(dlg?.open)dlg.close()
 }
 window.addEventListener('hashchange',onRouteChange,{once:true})
 dlg.addEventListener('close',()=>{
  window.removeEventListener('hashchange',onRouteChange)
  closed=true;modalCtrl.abort();reqCtrl?.abort();reqCtrl=null
 },{once:true})
 dlg.append(row(refreshBtn,closeBtn))
 return dlg
}
function poolSummaryUnavailableCard(){
 const p=h('p','envNotice wrap',t('存储池容量汇总暂不可用（缺少或格式异常的汇总字段），各存储池信息仍按实际字段展示。|Pool capacity summary is unavailable (missing or malformed summary field); individual pools are still shown as reported.|プール容量サマリーが取得できません（サマリー欠落または形式不正）。各プールは取得済みフィールドのまま表示しています。'))
 p.setAttribute('role','status')
 return card(h('strong','',t(labels.poolSummary)),p)
}
function badPoolsNoticeEl(){
 const el=h('p','envNotice wrap',t('部分存储池记录格式异常，已跳过异常项；其余正常存储池已如实展示。|Some storage pool records were malformed and skipped; remaining pools are shown accurately.|一部のストレージプール記録の形式が不正なため省略しました。残りのプールはそのまま表示しています。'))
 el.setAttribute('role','status')
 return el
}
function poolSummaryCard(summary:Data){
 const hasGroups=Array.isArray(summary.capacityGroups)
 const rawGroups:unknown[]=hasGroups?summary.capacityGroups:[]
 const groups:Data[]=rawGroups.filter(isPlainObj)
 const badGroupCount=rawGroups.length-groups.length
 const unk=finiteNonNeg(summary.unknownCapacityPools)?summary.unknownCapacityPools:0
 const hasTotalPools=finiteNonNeg(summary.totalPools)
 const hasWritablePools=finiteNonNeg(summary.writablePools)
 const totalPools=hasTotalPools?summary.totalPools:0
 const writablePools=hasWritablePools?summary.writablePools:0
 const noWritable=hasTotalPools&&hasWritablePools&&totalPools>0&&writablePools===0
 const knownWritableText=noWritable
  ?(finiteNonNeg(summary.knownWritable)?size(summary.knownWritable)+t('（不可写）| (Not writable)|（書き込み不可）'):t('不可写|Not writable|書き込み不可'))
  :capSize(summary.knownWritable)
 const kids:Child[]=[
  row(
   h('strong','',t(labels.poolSummary)),
   h('span',noWritable?'stateTag bad poolTag':'poolMetric',t(labels.knownWritable)+'：'+knownWritableText),
   h('span','muted',t(labels.writablePools)+' '+(hasWritablePools?String(writablePools):t(unknownCap))+' / '+(hasTotalPools?String(totalPools):t(unknownCap))),
   noWritable&&h('span','stateTag bad poolTag','▲ '+t('当前无可写池|No writable pools|書き込み可能プールなし'))
  )
 ]
 if(groups.length){
  const bulkGrp=typeof summary.bulkCapacityGroup==='string'?summary.bulkCapacityGroup:''
  for(const g of groups){
   const names:string[]=Array.isArray(g.poolNames)?g.poolNames.map(String):[]
   const shared=Array.isArray(g.poolIds)&&g.poolIds.length>1
   const isBulk=Boolean(bulkGrp)&&String(g.id)===bulkGrp
   kids.push(row(
    h('strong','wrap',String(g.id||t(unknownCap))),
    h('span','wrap',names.join(' / ')),
    isBulk&&h('span','stateTag warn poolTag','◫ '+t('默认存储根容量组|BULK_DIR group|BULK_DIRグループ')),
    shared&&h('span','stateTag warn poolTag','≡ '+t('共用容量组（不重复累计）|Shared capacity group (counted once)|共有容量グループ（重複計上なし）')),
    hint(t(labels.writable)+' '+capSize(g.writable)+' · '+t(labels.physicalFree)+' '+capSize(g.physicalFree)+(finiteNonNeg(g.unwrittenReserved)&&g.unwrittenReserved>0?' · '+t(labels.unwrittenReserved)+' '+size(g.unwrittenReserved):'')+(finiteNonNeg(g.copyReserved)&&g.copyReserved>0?' · '+t('池级复制写入预占|Pool copy write reserved|プールコピー書込予約')+' '+size(g.copyReserved):'')+(finiteNonNeg(g.deadBytes)&&g.deadBytes>0?' · '+t(labels.deadBytes)+' '+size(g.deadBytes):''))
   ))
  }
  kids.push(hint('容量组按内核文件系统设备号（st.Dev）去重，仅反映挂载的文件系统边界，不代表已实测物理单盘隔离。|Capacity groups deduplicate by kernel st.Dev; they reflect mounted filesystem boundaries and do not by themselves prove separate physical hard drives.|容量グループはカーネルの st.Dev で重複排除されます。マウントされたファイルシステム境界を示すものであり、物理HDDの独立性そのものを証明するものではありません。'))
 }else if(!hasGroups){
  kids.push(hint('物理容量组信息暂不可用（未知），未计入已核实合计。|Physical capacity group information is unavailable (unknown) and excluded from verified totals.|物理容量グループの情報が取得できません（不明）。検証済み合計には含めていません。'))
 }else if(badGroupCount===0){
  kids.push(hint('尚无已核实物理文件系统的存储池。|No storage pools with verified physical filesystem capacity.|物理ファイルシステムを検証できたストレージプールはありません。'))
 }
 if(badGroupCount>0){
  const badGrpNote=h('p','envNotice wrap',t('部分容量组记录格式异常，已跳过异常条目；其余有效容量组已如实展示。|Some capacity group records were malformed and skipped; remaining valid groups are shown accurately.|一部の容量グループ記録の形式が不正なため省略しました。残りの有効なグループはそのまま表示しています。'))
  badGrpNote.setAttribute('role','status')
  kids.push(badGrpNote)
 }
 if(summary.hasUnknownCapacity===true||unk>0){
  kids.push(hint(
   unk>0
    ?(lang()==='en'
      ?`Includes ${unk} pool(s) with unknown physical free space or unavailable status; excluded from verified totals and never grouped by matching numbers.`
      :lang()==='ja'
       ?`物理空き容量が不明または利用不可のプールが ${unk} 件あります。検証済み合計には含めず、同一容量による推測グルーピングも行いません。`
       :`另含 ${unk} 个物理剩余空间未知或不可用的存储池，未计入已核实合计，也不按相同容量猜测分组。`)
    :t('包含物理剩余空间未知或不可用的存储池，未计入已核实合计，也不按相同容量猜测分组。|Includes storage pool(s) with unknown physical free space or unavailable status; excluded from verified totals and never grouped by matching numbers.|物理空き容量が不明または利用不可のプールが含まれています。検証済み合計には含めず、同一容量による推測グルーピングも行いません。')
  ))
 }
 const el=card(...kids)
 el.classList.add('poolSummaryCard')
 return el
}
function linkTrafficCard(summary:Data){
 const byMonth:Data[]=Array.isArray(summary.byMonth)?summary.byMonth:[]
 const byOwner:Data[]=Array.isArray(summary.byOwner)?summary.byOwner:[]
 const kids:Child[]=[
  row(h('strong','',t('全站分享流量统计|Site-wide share traffic|サイト全体の共有転送量')),h('span','poolMetric',t(labels.currentMonthBytes)+'：'+size(Number(summary.currentMonthBytes||0)))),
  hint('本月与历史按月流量包含用户已移除或过期 30 天后已清理的分享链接流量（外键已解耦，不随链接清理丢失）；跨月流量归档与清理周期尚未单独定稿，现有按月记录原样保留。|Monthly totals include traffic from links removed by users or cleaned up 30 days after expiry (decoupled from link deletion). Cross-month traffic archiving/pruning policy is undecided, so existing monthly rows remain untouched.|月間集計にはユーザー削除済み・期限切れ30日後に整理済みのリンク転送量も含まれます（外部キー分離済み）。月跨ぎのアーカイブ・削除方針は未定のため既存記録をそのまま保持します。')
 ]
 if(byMonth.length){
  kids.push(h('div','row poolFacts',h('small','muted',t('按月统计|By month|月別')+'：'),...byMonth.map(m=>hint(String(m.month||'')+' · '+size(Number(m.bytes||0))))))
 }
 if(byOwner.length){
  kids.push(h('div','row poolFacts',h('small','muted',t('本月按用户|Current month by user|今月ユーザー別')+'：'),...byOwner.map(o=>hint(String(o.username||o.ownerId||t('未知|Unknown|不明'))+' · '+size(Number(o.bytes||0))))))
 }
 return card(...kids)
}
function officeStatusCard(st:Data){
 const settingOn=st.settingEnabled===true
 const rt=String(st.runtimeStatus||'unavailable')
 const reason=String(st.reason||'')
 const missing:string[]=Array.isArray(st.missingTools)?st.missingTools.map(String):[]
 const userns=String(st.usernsCheck||'unverified')
 const maxB=typeof st.maxBytes==='number'&&Number.isFinite(st.maxBytes)?st.maxBytes:104857600
 const settingTag=h('span','stateTag poolTag'+(settingOn?'':' warn'),settingOn?'✓ '+t('管理员开关：已开启|Admin toggle: Enabled|管理者設定：有効'):'⊘ '+t('管理员开关：已关闭|Admin toggle: Disabled|管理者設定：無効'))
 const rtTag=rt==='unavailable'
  ?h('span','stateTag bad poolTag','✕ '+t('实例运行状态：不可用|Runtime status: Unavailable|実行環境：利用不可'))
  :h('span','stateTag unknown poolTag','? '+t('实例运行状态：未验证|Runtime status: Unverified|実行環境：未検証'))
 const verifiedTag=h('span','stateTag unknown poolTag','? '+t('真实隔离转换：未实测|Isolated conversion: Not verified|隔離変換：未実測'))

 let reasonText=''
 if(reason==='missing_tools'){
  reasonText=t('当前运行环境缺少必需的隔离转换组件：|Required isolated conversion components are missing on this instance: |この実行環境には必要な隔離変換コンポーネントが不足しています：')+(missing.length?missing.join(', '):'/usr/bin/soffice, bwrap, prlimit')+'。'+t('当前最小运行镜像默认不含文档转换组件，因此即使管理员开关保持开启，此实例也无法在线转换 Office 文档。|The default minimal runtime image does not include document conversion tools, so this instance cannot convert Office files online even while the setting is enabled.|既定の最小実行イメージには文書変換ツールが含まれないため、設定が有効でもこのインスタンスでは Office 文書をオンライン変換できません。')
 }else if(reason==='running_as_root'){
  reasonText=t('服务端当前以 root 身份运行，已按隔离策略拒绝执行 Office 转换（不会回退到非隔离执行）。|The server is running as root; Office conversion is refused to preserve process isolation (unsandboxed execution is never used).|サーバーが root で動作しているため Office 変換を拒否しています（非隔離実行は行いません）。')
 }else if(reason==='isolation_unavailable'){
  reasonText=t('当前系统已禁用非特权用户命名空间，隔离沙箱无法启动；请勿为转换放宽容器权限或关闭沙箱。|Unprivileged user namespaces are disabled on this host so the sandbox cannot start; do not weaken container security or disable isolation.|ホストで非特権ユーザー名前空間が無効のため隔離環境を起動できません。権限緩和や隔離無効化は行わないでください。')
 }else if(reason==='unsupported_os'){
  reasonText=t('当前操作系统不支持 Linux 隔离转换。|Linux isolated conversion is not supported on this OS.|この OS では Linux 隔離変換はサポートされていません。')
 }else{
  reasonText=t('已检测到本地转换组件，但仅凭文件存在不能证明容器隔离条件、字体与实际转换可用（尚未执行真实转换验证）。|Conversion executables were detected, but binary presence alone does not prove container isolation, fonts, or real conversion succeed (not runtime-verified).|変換コンポーネントの存在は検出されましたが、ファイルの存在だけでは隔離条件・フォント・実変換の成功は証明されません（未検証）。')
 }
 const usernsNote=userns==='restricted_by_apparmor'
  ?h('p','envNotice wrap',t('! 主机启用了 AppArmor 非特权用户命名空间限制，加固容器内隔离转换仍可能被拦截，请勿通过放宽容器权限绕过。|! AppArmor restricts unprivileged user namespaces on this host; sandboxed conversion may still be blocked inside hardened containers. Never weaken container privileges to bypass this.|! ホストで AppArmor 非特権ユーザー名前空間制限が有効のため、強化コンテナ内で隔離変換が遮断される場合があります。権限緩和で回避しないでください。'))
  :null
 const mismatchAlert=settingOn&&rt==='unavailable'
  ?h('p','error snapAlert wrap',t('! 状态提示：当前已开启「将办公文档隔离转换为 PDF」，但此运行实例缺少转换条件。访客与用户打开 Office 文档将收到暂不支持在线预览的提示并按权限引导下载（仅预览分享仍禁止下载）。如需与当前部署保持一致，超级管理员可在下方关闭此开关。|! Status notice: Office online preview is enabled in settings, but this instance cannot perform isolated conversion. Users opening Office files will see an unavailable notice and a Download option when permitted (preview-only shares still block downloads). Super administrators can turn the switch off below to match this deployment.|! 状態のお知らせ：設定では Office プレビューが有効ですが、このインスタンスでは変換を実行できません。ユーザーには利用不可の案内と、権限がある場合のみダウンロードボタンが表示されます。必要に応じて下で無効化できます。'))
  :null
 if(mismatchAlert)mismatchAlert.role='alert'

 return card(
  row(h('strong','wrap',t('Office 文档预览运行状态|Office document preview status|Office 文書プレビュー稼働状態')),settingTag,rtTag,verifiedTag),
  mismatchAlert,
  h('p','wrap',reasonText),
  usernsNote,
  hint(`${t('隔离与资源限制|Isolation & resource limits|隔離・リソース制限')}：${t('无网络、只读根、非 root、1 GiB 内存、60 秒超时、同时 1 项、禁止非隔离执行、不外送文件、不自动安装组件|no network, read-only root, non-root, 1 GiB RAM, 60s timeout, 1 task at a time, no unsandboxed fallback, no external upload, no auto-install|ネットワーク遮断・読み取り専用ルート・非root・メモリ1 GiB・60秒制限・同時1件・非隔離実行禁止・外部送信禁止')} · ${t('当前大小上限|Current size limit|現在の上限')}：${size(maxB)}`)
 )
}

function settings(key:string,onSaved?:()=>void,signal?:AbortSignal){
 const box=div()
 const path='/admin/settings/'+key
 void load(box,async()=>{
 if(key==='access'){
  const res=await api(path,'GET',undefined,signal)
  if(signal?.aborted)return []
  const {version,values}=res
  const accMod=await lazyChunk(()=>import('./access'))
  if(signal?.aborted)return []
  return [accMod.accessPolicy(values,version,signal)]
 }
 const [res,opsMod]=await Promise.all([api(path,'GET',undefined,signal),lazyChunk(()=>import('./operations'))])
 if(signal?.aborted)return []
 const {version,values}=res
 const bs=(key==='backup'&&res.backupStatus&&typeof res.backupStatus==='object'?res.backupStatus:null) as Data|null
 const offSt=(key==='media'&&res.officeStatus&&typeof res.officeStatus==='object'?res.officeStatus:null) as Data|null
 const label=key==='backup'?'灾备|Recovery|災害復旧':adminPages[key]
 if(!root()&&key!=='site')return [...(offSt?[officeStatusCard(offSt)]:[]),card(title(label),facts(values))]
 const siteEditableSet=key==='site'
  ?new Set<string>(Array.isArray(res.editableKeys)?res.editableKeys.map(String):(root()?['siteName','mascot','welcome','announcement','announcementEnabled','announcementLevel','announcementScope','announcementStart','announcementEnd','copyright','background','primary','locale','theme']:['siteName','mascot','welcome','announcement','announcementEnabled','announcementLevel','announcementScope','announcementStart','announcementEnd','copyright','background','primary']))
  :null
 const data=key==='auth'?{minPasswordLength:10,emailReset:true,shareByName:false,...values}:key==='providers'?{enabled:false,...values}:key==='captcha'?{attack:false,...values}:key==='site'?{mascot:true,...values}:key==='links'?{allowCreate:true,bytesPerSecond:0,monthlyBytes:0,blockHotlink:false,refererWhitelist:[],visitDays:90,truncateIp:false,remindDays:1,bundleMaxFiles:100000,bundleMaxBytes:50000000000,...values}:key==='storage'?{maxVersions:10,versionDays:0,trashDays:30,uploadDays:7,packMiB:4,...values}:values
 const authSmtpEnabled=key==='auth'?res.smtpEnabled!==false:true
 const topNotices:Child[]=[]
 if(key==='site'&&!root()){
  const roLocale=String(values.locale||'zh-CN')
  const roTheme=String(values.theme||'system')
  topNotices.push(h('div','siteReadOnlyBox stack',
   h('strong','',t('普通管理员权限范围说明|Ordinary admin editing scope|一般管理者の編集範囲')),
   hint('您可编辑、预览并保存本页站点名称、看板娘显示、登录页欢迎语、网站公告、页脚版权信息、登录背景与站点配色；全站备用语言、默认主题、站点标志文件上传、运营者与站点页面发布及反代配置仅超级管理员可修改，本表单不会提交或覆盖这些受保护字段。|You can edit, preview, and save site name, mascot toggle, welcome text, announcement, footer copyright, login background, and site color. Fallback language, default theme, site logo uploads, operator/page publishing, and proxy settings are super-admin only and are never submitted or overwritten here.|サイト名・マスコット表示・歓迎文・お知らせ・著作権・ログイン背景・サイト配色を編集できます。代替言語・既定テーマ・サイトロゴ・運営者／ページ公開は最高管理者専用で、このフォームから上書きされることはありません。'),
   row(
    h('small','muted',`${t(policies.locale)}（${t('只读|Read-only|読み取り専用')}）：${roLocale}`),
    h('small','muted',`${t(policies.theme)}（${t('只读|Read-only|読み取り専用')}）：${roTheme}`)
   )
  ))
 }
 if(key==='storage'){
  const badVer=typeof version!=='number'||!Number.isSafeInteger(version)||version<1
  const badVals=!isPlainObj(values)
   ||!finiteNonNeg(values.maxVersions)
   ||!finiteNonNeg(values.trashDays)
   ||!finiteNonNeg(values.uploadDays)
   ||!finiteNonNeg(values.packMiB)
   ||(Object.hasOwn(values,'versionDays')&&!finiteNonNeg(values.versionDays))
  if(badVer||badVals){
   throw Error(t('存储设置返回字段缺失或格式异常，已禁用保存以防误展示默认值；请重试加载。|Storage settings response is missing or malformed; saving is blocked to avoid showing fallback defaults. Please retry.|ストレージ設定の応答が欠落または不正なため保存を停止しました（既定値の誤表示を防止）。再試行してください。'))
  }
 }
 if(key==='backup'){
  if(!values||typeof values!=='object'||typeof values.enabled!=='boolean'){
   throw Error(t('灾备设置响应缺少开启状态字段，已禁用保存以防误关闭灾备；请重试加载。|Backup settings response is missing the enabled state; saving is blocked to prevent turning off backups. Please retry.|災害復旧設定の有効状態フィールドが不足しているため保存を停止しました。再試行してください。'))
  }
  let drRiskDismissed=false
  try{drRiskDismissed=sessionStorage.getItem('drive.admin.drRisk.hide')==='1'}catch{}
  if(values.enabled===false&&!drRiskDismissed){
   const risk=h('p','error snapAlert wrap',t('! 灾备备份未开启：误删或数据库损坏可能无法恢复。请配置独立的 0700 备份目录并开启定期备份。|! Disaster recovery backups are disabled: accidental deletion or database loss may be unrecoverable. Configure an isolated 0700 backup directory and enable scheduled backups.|! 災害復旧バックアップが無効です。誤削除や障害時に復旧できない可能性があります。独立した0700の保存先を設定して定期バックアップを有効にしてください。'))
   risk.role='alert'
   const riskBox=card(
    risk,
    row(btn('收起|Dismiss|閉じる',()=>{
     try{sessionStorage.setItem('drive.admin.drRisk.hide','1')}catch{}
     const hadFocus=riskBox.contains(document.activeElement)
     riskBox.remove()
     if(hadFocus&&!document.querySelector('dialog[open]')){
      box.querySelector<HTMLElement>('input:not(:disabled),button:not(:disabled),select:not(:disabled)')?.focus({preventScroll:true})
     }
    },'outline'))
   )
   topNotices.push(riskBox)
  }
  if(!bs||typeof bs.dirReady!=='boolean'){
   const unkNotice=h('p','envNotice wrap',t('备份目录与快照状态摘要暂缺（未知），请勿据此视为无快照或目录正常，请刷新核实。|Backup directory and snapshot status summary is unavailable (unknown). Do not assume no snapshots exist or the directory is healthy; refresh to verify.|バックアップ先とスナップショット状態の要約が取得できません（不明）。スナップショットなし・正常とはみなさず更新して確認してください。'))
   unkNotice.setAttribute('role','status')
   topNotices.push(unkNotice)
  }
  if(bs&&bs.dirReady===false){
   if(values.enabled===true){
    const dirAlert=h('p','error snapAlert wrap',t('! 定期备份已开启，但独立备份目录当前不可用：|! Scheduled backups are enabled, but the backup directory is unavailable: |! 定期バックアップは有効ですがバックアップ先が利用できません：')+backupDirHint(String(bs.dirCode||'')))
    dirAlert.role='alert'
    topNotices.push(dirAlert)
   }else{
    const dirWarn=h('p','envNotice wrap',backupDirHint(String(bs.dirCode||'')))
    topNotices.push(dirWarn)
   }
  }else if(bs&&bs.sameDisk===true){
   topNotices.push(h('p','envNotice wrap',backupSameDiskNotice(bs)))
  }
  if(bs&&bs.dirReady===true&&(bs.sameDiskUnknown===true||bs.dirCode==='stat_failed')){
   topNotices.push(h('p','envNotice wrap',backupSeparationUnknownNotice(bs)))
  }else if(bs&&bs.dirReady===true&&bs.sameDisk!==true&&bs.dirCode==='separate_fs'){
   topNotices.push(hint(backupSeparateFsNotice()))
  }
  if(values.enabled===true&&bs){
   const latest=(bs.latest&&typeof bs.latest==='object'?bs.latest:null) as Data|null
   if(latest?.status==='failed'){
    const fAlert=h('p','error snapAlert wrap',t('! 最近一次备份执行失败：|! Latest backup failed: |! 直近のバックアップが失敗しました：')+String(latest.error||t('校验或备份失败|Backup or verification failed|バックアップまたは検証に失敗')))
    fAlert.role='alert'
    topNotices.push(fAlert)
   }else if(Number(bs.queued||0)>0){
    topNotices.push(h('p','envNotice wrap',t('备份任务正在后台排队或执行中（尚未完成校验），请在下方列表等待状态变为「可用」。|A backup job is queued or running in the background (not completed or verified yet). Watch the list below until Ready.|バックアップが待機または実行中です（未完了・未検証）。下の一覧で「利用可能」になるまでお待ちください。')))
   }else if(!latest&&bs.dirReady!==false){
    topNotices.push(h('p','envNotice wrap',t('定期备份设置已生效，但尚未生成任何可用快照（后台将按计划执行，也可点击下方「立即备份」立即排队）。|Scheduled backup settings are active, but no ready snapshot exists yet (runs on schedule, or click Back up now below).|定期バックアップ設定は有効ですが、利用可能なスナップショットはまだありません。定期実行を待つか下の「今すぐバックアップ」を実行してください。')))
   }
  }
 }
 if(key==='media'&&offSt){
  topNotices.push(officeStatusCard(offSt))
 }
 if(key==='captcha'){
  const badVer=typeof version!=='number'||!Number.isSafeInteger(version)||version<1
  const badVals=!values||typeof values!=='object'||Array.isArray(values)||typeof values.mode!=='string'
  const badRoutes=Object.hasOwn(values||{},'routes')&&(!values.routes||typeof values.routes!=='object'||Array.isArray(values.routes))
  const badAttack=Object.hasOwn(values||{},'attack')&&typeof values.attack!=='boolean'
  if(badVer||badVals||badRoutes||badAttack){
   throw Error(t('人机验证设置返回缺失或格式异常，请重试加载。|Captcha settings response is missing or invalid; please retry.|認証設定の応答が欠落または不正です。再試行してください。'))
  }
 }
 const controls:Child[]=[]
 const captcha=key==='captcha'?await (await lazyChunk(()=>import('./captcha_admin'))).verification(values.routes,signal):undefined
 if(signal?.aborted)return []
 if(captcha)controls.push(
  captcha.routesBox,
  hint('修改立即生效。开启「受攻击模式」将对登录启用更强人机验证并收紧注册/发码限额；关闭受攻击模式或切回更低强度渠道会降低防护，并记录设置历史与审计，超级管理员可随时回滚。|Changes apply immediately. Enabling Attack mode strengthens sign-in verification and tightens registration/email limits; disabling Attack mode or lowering channel strength reduces protection and is logged in Settings history and Audit log for superadmin rollback.|変更は即時反映されます。攻撃モードを有効にするとログイン認証が強化され登録・メール送信制限が引き締められます。解除や強度引き下げは設定履歴と監査ログに記録され、いつでもロールバックできます。')
 )
 if(key==='auth')controls.push(hint('修改立即生效。放宽失败阈值、开启公开注册、开启「第三方首次登录自动建号」或关闭「普通用户强制开启二次验证」会降低防护，超级管理员可随时在设置历史中回滚。强制二次验证仅适用于普通用户，管理员与超级管理员不受此约束。|Changes apply immediately. Relaxing lockout thresholds, enabling public registration or third-party auto-registration, or turning off standard-user mandatory two-step verification lowers protection; super admins can roll back anytime in Settings history. Mandatory two-step verification applies only to standard users; administrators are always exempt.|変更は即時反映されます。制限緩和・公開登録や初回外部自動作成の有効化・一般ユーザー二段階認証必須化の解除は保護を弱めますが、変更履歴から戻せます。二段階認証の必須化は一般ユーザーのみ対象で、管理者は対象外です。'))
 if(key==='storage')controls.push(hint('修改立即生效。缩短回收站天数将在下次后台清理时生效；调整保留版本数或按天保留天数不会在后台追溯扫删未改动文件的存量旧版本，仅在后续写入新版本（覆盖或还原）时按新规则整理，已清理数据不会自动恢复。|Changes apply immediately. Shorter trash retention takes effect on the next background cleanup. Changing version count or day limits never retroactively sweeps untouched files in the background—retention applies only when a new version is written (overwrite or restore). Purged data cannot be automatically restored.|変更は即時反映されます。ゴミ箱保持日数の短縮は次回クリーンアップ時に適用されます。バージョン数や保持日数を変更しても未変更ファイルの既存履歴をバックグラウンドで遡及削除せず、次回の新バージョン作成時（上書き・復元）にのみ整理されます。削除済みデータは自動復元されません。'))
 if(key==='backup')controls.push(
  h('p','envNotice wrap',t('开启前说明：独立 0700 备份目录（DRIVE_BACKUP）需预留至少首份基础备份 × 2 及按保留期增长的空间。本地灾备可防范误删、文件覆盖与数据库损坏，但无法防范 VPS / 宿主机整机丢失（整机损毁需在服务器外另存异地副本与主密钥）。|Before enabling: your isolated 0700 backup directory (DRIVE_BACKUP) should reserve at least 2× the initial base backup plus retention growth. Local disaster recovery protects against accidental deletion, overwrites, and database corruption, but cannot protect against whole-VPS / host loss (keep off-site copies and the master key separately).|有効化前の案内：独立した0700のバックアップ先（DRIVE_BACKUP）には初回ベースバックアップの2倍以上＋保持期間分の空き容量が必要です。誤削除・上書き・DB破損には備えられますが、VPS／ホスト丸ごとの喪失は防げません（オフサイト複製とマスターキーの別保管が必要です）。')),
  hint('保存设置仅生效计划，不代表快照已完成，也不会立即删除已有可用快照；缩短保留期后，超出新期限的旧快照会在下一次日常清理中删除且清理后调回天数不可找回（自动清理始终保留最新 1 份可用快照）。|Saving applies the schedule only—it does not mean a snapshot completed and never immediately deletes existing ready snapshots. Shortening retention removes older snapshots on the next routine cleanup, after which raising retention again cannot restore purged snapshots (cleanup always keeps the latest ready snapshot).|保存は計画の適用のみであり、完了を意味せず既存の有効スナップショットも即時削除されません。保持日数を短縮すると超過分は次回の定期整理で削除され、後から日数を戻しても復元できません（最新の有効スナップショット1件は常に保持されます）。')
 )
 if(key==='links')controls.push(hint('访问或下载会计入次数，流量与速度设为 0 表示不限。单次打包下载上限（默认 100,000 个文件与十进制 50 GB）保存后立即对站内、公开、直链及排队递补复核生效（并发仍保持每用户 1 个、全站 3 个并排队，不因调整上限改变）。普通分享过期后保留记录 30 天按实际过期时间清理（延长后仍有效的链接不会误清，用户主动移除不重置期限）；访问记录按每条访问时间独立保留（默认 90 天），开启 IP 截断后仅保存 IPv4 前三段（/24）或 IPv6 前 48 位（/48），且仅对新记录生效。|Visits and downloads count toward limits; 0 means unlimited. Single-archive ZIP bundle caps (default 100,000 files and decimal 50 GB) apply immediately to authenticated, public, direct, and queued pre-output re-checks (concurrency remains 1 per user / 3 global). Expired links are cleaned up 30 days after actual expiry (extended links are safe; user removal never resets expiry). Visit records follow their own retention days (default 90); IP truncation stores IPv4 /24 or IPv6 /48 for new visits only.|閲覧・ダウンロードを集計し、0は無制限です。1回あたりのZIP梱包上限（既定10万件・10進50 GB）は保存後ただちにログイン・公開・直接・待機昇格前チェックへ反映されます（同時実行上限はユーザー1・全站3で不変）。期限切れリンクは実際の失効から30日後に整理され、アクセス記録は各日時基準で独立保持（既定90日）、IP短縮は新規記録のみ適用されます。'))
 if(key==='providers')controls.push(hint('总开关控制是否启用服务端已配置的快捷登录方式；停用时将立即注销通过第三方快捷登录建立的会话。密钥与端点仅在服务器管理，不经浏览器配置。|Master switch for server-configured providers. Disabling immediately signs out third-party sessions. Credentials and endpoints are managed on the server only.|サーバー設定済みの外部ログインを一括制御します。無効化すると外部ログインのセッションは即時終了します。鍵はサーバーのみで管理します。'))
 if(key==='smtp')controls.push(hint('启用邮件前须先在服务器配置本地回环 SMTP 中继（DRIVE_SMTP 与 DRIVE_FROM）。关闭邮件将停用邮箱验证码登录、邮箱验证与找回发信。|Configure the local loopback SMTP relay (DRIVE_SMTP and DRIVE_FROM) on the server before enabling. Disabling turns off email sign-in, verification, and reset emails.|有効化前にサーバー側でローカルSMTPリレー（DRIVE_SMTP・DRIVE_FROM）を設定してください。無効化するとメールログイン・確認・再設定メールが停止します。'))
 if(key==='media')controls.push(hint('关闭「将办公文档隔离转换为 PDF」将在 5 秒内生效；开启仅表示允许尝试隔离转换，绝不代表当前实例已通过转换验证。|Disabling Office preview takes effect within 5 seconds. Enabling only permits isolated conversion attempts and does not guarantee this instance is runtime-verified.|Office プレビューの無効化は5秒以内に反映されます。有効化は隔離変換の試行を許可するだけで、動作検証済みを示すものではありません。'))
 const brandEditor=key==='site'?(await lazyChunk(()=>import('./pages'))).branding(values):null
 if(signal?.aborted)return []
 if(brandEditor)controls.push(brandEditor.el)
 const byteFields:Record<string,ReturnType<typeof createByteControl>>={}
 if(key==='auth'){
  byteFields.defaultQuota=createByteControl({
   label:policies.defaultQuota,
   initialBytes:typeof data.defaultQuota==='number'?data.defaultQuota:0,
   defaultUnit:'GiB',
   zeroHint:'新用户默认配额为 0 B（无自动写入空间）|New users default to 0 B (no upload allowance until adjusted)|新規ユーザーの既定容量は 0 B（書き込み不可）'
  })
  controls.push(byteFields.defaultQuota.el)
 }
 if(key==='links'){
  byteFields.bytesPerSecond=createByteControl({
   label:policies.bytesPerSecond,
   initialBytes:typeof data.bytesPerSecond==='number'?data.bytesPerSecond:0,
   unitSystem:'decimal',
   defaultUnit:'KB',
   perSecond:true,
   zeroHint:'0 B/s 表示默认不限速；适用于公开分享链接的单文件、直链、预览及文件夹打包下载，不影响登录用户个人下载|0 B/s disables throttling; applies to public single-file, direct, preview, and folder ZIP downloads without affecting signed-in personal downloads|0 B/s は無制限です。公開リンクの単体・直接・プレビュー・フォルダZIPへ適用され、ログイン済みの個人ダウンロードには影響しません'
  })
  controls.push(byteFields.bytesPerSecond.el)
  byteFields.monthlyBytes=createByteControl({
   label:policies.monthlyBytes,
   initialBytes:typeof data.monthlyBytes==='number'?data.monthlyBytes:0,
   unitSystem:'decimal',
   defaultUnit:'GB',
   zeroHint:'0 B 表示不设月流量上限；按分享者当月全部分享链接累计统计，超出后拒绝下载（返回 429 且不计访问次数），不影响登录用户个人下载|0 B disables monthly limits; summed per owner across all their links this month, rejecting downloads (HTTP 429) without consuming download counts once reached. Signed-in personal downloads are unaffected.|0 B は月間上限なしです。所有者の当月全リンク合計で集計され、超過時はダウンロードを拒否（HTTP 429・回数上限は消費しません）します。ログイン済みの個人ダウンロードには影響しません。'
  })
  controls.push(byteFields.monthlyBytes.el)
  byteFields.bundleMaxBytes=createByteControl({
   label:policies.bundleMaxBytes,
   initialBytes:typeof data.bundleMaxBytes==='number'?data.bundleMaxBytes:50000000000,
   unitSystem:'decimal',
   defaultUnit:'GB',
   minBytes:1,
   zeroHint:'基线默认 50 GB（十进制 50,000,000,000 字节），仅调整单次上限、不改并发数|Baseline default: 50 GB decimal (50,000,000,000 bytes); does not change concurrency limits|既定：10進 50 GB（50,000,000,000 バイト）。同時実行数は変更されません'
  })
  controls.push(byteFields.bundleMaxBytes.el)
 }
 if(key==='media'){
  byteFields.officeMaxBytes=createByteControl({
   label:policies.officeMaxBytes,
   initialBytes:typeof data.officeMaxBytes==='number'?data.officeMaxBytes:104857600,
   defaultUnit:'MiB',
   zeroHint:'允许范围 1 MiB 至 256 MiB（默认 100 MiB）|Allowed range: 1 MiB to 256 MiB (default 100 MiB)|許容範囲：1 MiB ～ 256 MiB（既定 100 MiB）'
  })
  controls.push(byteFields.officeMaxBytes.el)
  byteFields.cacheBytes=createByteControl({
   label:policies.cacheBytes,
   initialBytes:typeof data.cacheBytes==='number'?data.cacheBytes:0,
   defaultUnit:'GiB',
   zeroHint:'0 B 表示不保留磁盘预览派生物缓存；同时受下方四类上限约束，旧总上限绝不放宽|0 B disables keeping regenerable preview cache on disk; enforced alongside the 4 per-category limits below without relaxing legacy total caps|0 B はディスク上のプレビューキャッシュを保持しません。下の4種別上限と併用され旧総上限は緩和されません'
  })
  controls.push(byteFields.cacheBytes.el)
  byteFields.thumbnailCacheBytes=createByteControl({
   label:policies.thumbnailCacheBytes,
   initialBytes:typeof data.thumbnailCacheBytes==='number'?data.thumbnailCacheBytes:30000000000,
   unitSystem:'decimal',
   defaultUnit:'GB',
   zeroHint:'默认 30 GB（十进制）；超过 90% 时仅淘汰此类最久未访问缓存（0 B 不落盘）|Default 30 GB (decimal); evicts oldest entries in this category when >90% (0 B disables disk caching)|既定 30 GB（10進）。90%超で本種別の最古キャッシュのみ回収（0 Bは保存なし）'
  })
  controls.push(byteFields.thumbnailCacheBytes.el)
  byteFields.officeCacheBytes=createByteControl({
   label:policies.officeCacheBytes,
   initialBytes:typeof data.officeCacheBytes==='number'?data.officeCacheBytes:30000000000,
   unitSystem:'decimal',
   defaultUnit:'GB',
   zeroHint:'默认 30 GB（十进制）；超过 90% 时仅淘汰此类最久未访问 PDF 预览（0 B 不落盘）|Default 30 GB (decimal); evicts oldest PDF previews in this category when >90% (0 B disables disk caching)|既定 30 GB（10進）。90%超で本種別の最古PDFプレビューのみ回収（0 Bは保存なし）'
  })
  controls.push(byteFields.officeCacheBytes.el)
  byteFields.hlsCacheBytes=createByteControl({
   label:policies.hlsCacheBytes,
   initialBytes:typeof data.hlsCacheBytes==='number'?data.hlsCacheBytes:100000000000,
   unitSystem:'decimal',
   defaultUnit:'GB',
   zeroHint:'默认 100 GB（十进制，覆盖 HLS .m3u8/.ts 与音视频 .mp4/.m4a 播放派生物）；超过 90% 按最久未访问淘汰|Default 100 GB (decimal, covering HLS .m3u8/.ts and .mp4/.m4a playback derivatives); LRU eviction triggers above 90%|既定 100 GB（10進・HLS .m3u8/.ts および動画・音声 .mp4/.m4a を対象）。90%超で最古項目から回収'
  })
  controls.push(byteFields.hlsCacheBytes.el)
  byteFields.tmpCacheBytes=createByteControl({
   label:policies.tmpCacheBytes,
   initialBytes:typeof data.tmpCacheBytes==='number'?data.tmpCacheBytes:50000000000,
   unitSystem:'decimal',
   defaultUnit:'GB',
   zeroHint:'默认 50 GB（十进制，仅 HDD 处理用临时目录，绝不回落 SSD）；单任务超出即失败并清理临时文件|Default 50 GB (decimal, HDD processing temp workspace only, never SSD); oversized tasks fail and clean temp files|既定 50 GB（10進・HDD処理用一時領域のみ、SSDへは書きません）。超過時は失敗し一時ファイルを削除'
  })
  controls.push(byteFields.tmpCacheBytes.el)
 }
 let providersToggleEl:HTMLInputElement|null=null
 let siteNameEl:HTMLInputElement|null=null
 let mascotEl:HTMLInputElement|null=null
 let localeEl:HTMLSelectElement|null=null
 let refererWhitelistEl:HTMLTextAreaElement|null=null
 let emailDomainsEl:HTMLTextAreaElement|null=null
 for(const [k,v] of Object.entries(data)){
 if(typeof v==='object'||['announcement','announcementEnabled','announcementLevel','announcementScope','announcementStart','announcementEnd','copyright','welcome','primary','background','defaultQuota','cacheBytes','thumbnailCacheBytes','officeCacheBytes','hlsCacheBytes','tmpCacheBytes','officeMaxBytes','bundleMaxBytes','bytesPerSecond','monthlyBytes','monthlyAction','refererWhitelist','emailDomains'].includes(k))continue
 if(siteEditableSet&&!siteEditableSet.has(k))continue
 const type=typeof v==='boolean'?'checkbox':typeof v==='number'?'number':'text'
 const el=k==='mode'?select(k,{local:'内置计算验证|Local verification|内蔵認証'}):k==='locale'?select(k,{'zh-CN':'简体中文',en:'English',ja:'日本語'},String(v)):k==='theme'?select(k,{system:'自动|Auto|自動',light:'浅色|Light|ライト',dark:'深色|Dark|ダーク',black:'纯黑|Black|黒'},String(v)):input(k,type,v)
 if(key==='providers'&&k==='enabled'&&el instanceof HTMLInputElement)providersToggleEl=el
 if(key==='site'&&k==='siteName'&&el instanceof HTMLInputElement){siteNameEl=el}
 if(key==='site'&&k==='mascot'&&el instanceof HTMLInputElement)mascotEl=el
 if(key==='site'&&k==='locale'&&el instanceof HTMLSelectElement)localeEl=el
 if(opsMod.limits[k]&&el instanceof HTMLInputElement){el.min=String(opsMod.limits[k][0]);el.max=String(opsMod.limits[k][1])}
 if(key==='backup'&&k==='enabled'&&bs&&bs.dirReady===false&&values.enabled!==true&&el instanceof HTMLInputElement)el.disabled=true
 if(key==='auth'&&k==='emailReset'&&!authSmtpEnabled&&el instanceof HTMLInputElement)el.disabled=true
 if(key==='site'&&(k==='siteName'||k==='mascot')){
  const resetBtn=btn('恢复默认|Reset default|既定に戻す',()=>{
   if(k==='siteName'&&siteNameEl)siteNameEl.value='阳子云空间'
   if(k==='mascot'&&mascotEl)mascotEl.checked=true
   el.dispatchEvent(new Event('input',{bubbles:true}))
  },'outline')
  controls.push(row(field(policies[k]||labels[k]||k,el,type!=='checkbox'),resetBtn))
 }else{
  controls.push(field(policies[k]||labels[k]||k,el,type!=='checkbox'))
  if(key==='storage'&&k==='versionDays'){
   controls.push(hint('默认 0（关闭，仅保留最近 N 个版本）。设为 1–365 时与「保留版本数」取并集：同时保留最近 N 个版本以及该天数内的全部版本，当前版本始终受保护，全部保留版本均计入用户配额。仅在文件后续写入新版本（覆盖或还原）时，才会淘汰同时超出保留版本数且创建与被覆盖时间均早于该天数的旧版（开启灾备后进入延迟清理）；当前暂不执行后台全局扫删（以免调低或切换设置追溯删除存量旧版），因此未再编辑文件的超期旧版在手动删除或再次写入前仍会继续占用用户配额。|Default 0 (off; keeps only the latest N versions). Setting 1–365 applies a union with Version limit: keeps both the latest N versions and all versions within N days, always protecting the current version; all retained versions count toward user quota. Versions exceeding both the count limit and day window (both creation and superseded times older than N days) are pruned only on subsequent version writes (overwrite or restore), entering deferred purge when backups are enabled. Global background version sweeping is currently paused to prevent setting changes from retroactively deleting existing versions, so expired versions on untouched files keep using quota until overwritten or manually deleted.|既定 0（無効・直近 N 件のみ保持）。1〜365 を指定すると「バージョン数」との和集合になり、直近 N 件および指定日数内の全バージョンを保持します（最新版は常に保護され、保持中の全バージョンがユーザー容量に計上されます）。件数上限を超え、かつ作成・置換日時の両方が指定日数を過ぎた旧版のみ次回の更新・復元時に整理されます（バックアップ有効時は遅延削除）。設定変更による既存履歴の遡及削除を防ぐためバックグラウンド一括削除は現在停止しており、未編集ファイルの期限切れ旧版は手動削除または次回更新まで容量を消費し続けます。'))
  }
  if(key==='links'&&k==='allowCreate'){
   controls.push(hint('控制全站是否默认允许新建公开分享链接；关闭后仅阻止新建，不会自动撤销或使已有链接失效，也不影响站内文件夹共享。如需为个别账号单独开放或禁止新建，可在「用户管理」中设置单用户例外（优先级：单用户例外 > 全站设置）。|Controls whether creating new public share links is allowed site-wide by default. Turning this off blocks new links only—existing links remain active and in-site folder sharing is unaffected. Individual accounts can be allowed or restricted in Users (precedence: per-user > site).|サイト全体で公開共有リンクの新規作成を許可するかを制御します。オフにしても新規作成のみが制限され、既存リンクやユーザーとのフォルダ共有には影響しません。個別アカウントの許可・制限は「ユーザー管理」で設定できます（優先順位：個別例外 > サイト既定）。'))
  }
  if(key==='links'&&k==='blockHotlink'){
   controls.push(hint('开启后即便下方 Referer 白名单留空，也仅允许空 Referer 与本站来源访问公开分享链接；关闭且白名单留空时默认不限制来源。|When enabled with an empty whitelist below, only empty Referer and this site’s own origin may access public links. When off and the whitelist is empty, all Referers are allowed by default.|オンにすると下のホワイトリストが空でも、空の Referer と自サイトからのアクセスのみ許可します。オフかつホワイトリスト空欄時は既定で制限しません。'))
   refererWhitelistEl=h('textarea')
   refererWhitelistEl.name='_refererWhitelistText'
   refererWhitelistEl.rows=4
   refererWhitelistEl.spellcheck=false
   refererWhitelistEl.autocomplete='off'
   refererWhitelistEl.setAttribute('autocapitalize','off')
   refererWhitelistEl.placeholder=t('每行一个完整来源，例如 https://example.com|One full origin per line, e.g. https://example.com|1行につき1件の完全なオリジン（例：https://example.com）')
   refererWhitelistEl.value=Array.isArray(data.refererWhitelist)?data.refererWhitelist.map(String).join('\n'):''
   controls.push(
    field(policies.refererWhitelist,refererWhitelistEl),
    hint('留空时不额外限制来源（受上方开关控制）；填写至少一项后仅允许空 Referer（默认允许）、本站自身来源及所列精确来源（须含 http:// 或 https://，不支持通配符、路径或隐式子域匹配），其余外站来源返回 403。仅作用于公开分享链接（单文件、直链、预览及文件夹 ZIP 打包），不影响已登录用户的个人或共享文件下载。|Leave empty for no extra origin restriction (governed by the switch above). Adding one or more entries allows only empty Referer (allowed by default), this site’s own origin, and the exact listed http:// or https:// origins (no wildcards, paths, or implicit subdomain matching); other origins receive HTTP 403. Applies to public share links (single files, direct links, previews, and folder ZIP bundles) without affecting signed-in personal or shared downloads.|空欄の場合は追加制限なし（上のスイッチに従います）。1件以上設定すると空の Referer（既定で許可）・自サイト・指定した完全一致の http:// または https:// オリジンのみ許可し（ワイルドカード・パス・サブドメイン自動一致は非対応）、その他は 403 を返します。公開共有リンク（単体・直接・プレビュー・フォルダZIP）のみ対象で、ログイン済みユーザーのダウンロードには影響しません。')
   )
  }
  if(key==='auth'&&k==='approval'){
   emailDomainsEl=h('textarea')
   emailDomainsEl.name='_emailDomainsText'
   emailDomainsEl.rows=3
   emailDomainsEl.spellcheck=false
   emailDomainsEl.autocomplete='off'
   emailDomainsEl.setAttribute('autocapitalize','off')
   emailDomainsEl.placeholder=t('每行一个域名，例如 example.com|One domain per line, e.g. example.com|1行につき1件（例：example.com）')
   emailDomainsEl.value=Array.isArray(data.emailDomains)?data.emailDomains.map(String).join('\n'):''
   controls.push(
    field(policies.emailDomains,emailDomainsEl),
    hint('留空时不限制邮箱域名；填写后仅允许公开注册使用所列域名的邮箱（精确匹配、不区分大小写，不支持通配符）。邀请链接注册仍按邀请自身的邮箱或域名约束执行。|Leave empty to allow any email domain. When set, public registration requires an email matching one of the listed domains (exact, case-insensitive, no wildcards). Invited sign-ups continue following each invite’s own rules.|空欄の場合はドメイン制限なし。指定すると公開登録は記載ドメインのメールのみ許可されます（完全一致・大文字小文字区別なし・ワイルドカード非対応）。招待リンク登録は招待側の条件に従います。')
   )
  }
  if(key==='auth'&&k==='requireUserTotp'){
   controls.push(hint('仅适用于普通用户（管理员与超级管理员永不受此限制）；开启后未绑定验证器的普通用户下次登录须先完成绑定，已绑定的普通用户无法自助关闭（可使用「更换验证器」）。关闭不会取消任何用户已开启的二次验证或恢复码，且会通知全体超级管理员；已登录的存量会话暂不强制中断。|Applies only to standard users (admins and super admins are always exempt). Standard users without 2FA must complete setup on next sign-in, and enabled standard users cannot self-disable (Switch authenticator stays available). Turning this off never disables existing 2FA or recovery codes and notifies all super admins; already signed-in sessions are not forcibly cut off.|一般ユーザーのみ適用（管理者・最高管理者は常に対象外）。未設定の一般ユーザーは次回ログイン時に登録が必要となり、有効化済み一般ユーザーは自身で無効化できません（「認証アプリを変更」は利用可能）。オフにしても既存の二段階認証や復旧コードは解除されず全最高管理者へ通知されます。ログイン済みセッションは強制切断しません。'))
  }
  if(key==='auth'&&k==='oauthAutoRegister'){
   controls.push(hint('默认关闭，开启将通知全体超级管理员。仅在同时开启「公开注册」与「快捷登录」总开关时，允许未绑定的第三方账号经首次欢迎页确认用户名、同意《服务条款》并通过人机验证后创建全新普通用户（不绕过邀请制，遵守注册审核与普通用户强制二次验证，不自动合并已有同名或同邮箱账号，不导入第三方头像，也不占用账号邮箱）。持有效邀请链接的访客可在邀请页直接使用已启用的快捷登录注册；管理员仍仅限本地密码登录。|Disabled by default; enabling notifies all super administrators. Only takes effect for public sign-up when both Public registration and Identity providers are enabled: unbound third-party sign-ins go through a welcome confirmation screen with Terms consent and verification (never bypasses invites, honors registration approval and mandatory standard-user two-step verification, never auto-merges existing accounts, and never imports third-party avatars or sets the account email). Visitors with a valid invite link can register directly using enabled providers; administrators remain local-password only.|既定は無効（有効化時は全最高管理者へ通知）。「公開登録」と「外部ログイン」がともに有効な場合のみ、未連携の初回外部ログインを歓迎・規約同意・認証画面経由で新規一般ユーザー作成へ進めます（招待制は維持され、承認制・一般ユーザー必須の二段階認証に従います。既存アカウントの自動統合や外部アバター・メールの自動登録は行いません）。有効な招待リンクを持つ訪問者は招待ページから利用でき、管理者は引き続きローカルログイン専用です。'))
  }
  if(key==='auth'&&k==='minPasswordLength'){
   controls.push(hint('按 Unicode 字符计数，可在 10 至 64 之间提高下限（默认 10、上限 128），不强制字符种类组合；仅作用于新注册、修改或重设密码，不影响已有登录会话。|Counted by Unicode characters. You may raise the minimum between 10 and 64 (default 10, max 128) without forcing character classes; applies to new registrations, password changes, and resets without disrupting existing sessions.|Unicode文字数でカウントされ、最小値を10〜64の間で引き上げ可能です（既定10・最大128・文字種混在は不要）。新規登録・パスワード変更・再設定時に適用されます。'))
  }
  if(key==='auth'&&k==='shareByName'){
   controls.push(hint('默认关闭以防枚举站内账号。关闭时站内共享仅接受对方的完整已验证邮箱；开启后允许按用户名匹配活跃账号。|Disabled by default to prevent account enumeration. When off, in-site folder sharing requires the recipient’s exact verified email; when on, active usernames are also accepted.|アカウント列挙を防ぐため既定は無効です。オフの場合は相手の確認済みメールアドレス完全一致のみ、オンにするとユーザー名でも指定できます。'))
  }
  if(key==='auth'&&k==='emailReset'){
   controls.push(hint(authSmtpEnabled
    ?'关闭后登录页将隐藏「忘记密码」入口并拒绝自助邮箱找回请求；管理员在用户管理中签发的一次性重置链接仍可正常使用。|When disabled, Forgot password is hidden on the sign-in page and self-service email resets are rejected; admin-issued one-time reset links continue to work.|オフにするとログイン画面から「パスワードを忘れた」が非表示になり、メール再設定リクエストも拒否されます（管理者発行の使い捨てリセットリンクは引き続き利用可能です）。'
    :'当前站点尚未启用邮件渠道（SMTP），自助找回密码已置灰不可用；请先在「邮件服务」中启用并测试 SMTP。|Email service (SMTP) is disabled on this site, so self-service password reset is unavailable. Enable and test SMTP in Email settings first.|現在メールサービス（SMTP）が無効のため、セルフサービス再設定は利用できません。先にメール設定でSMTPを有効化してください。'))
  }
 }
 }
 const multilingual=['welcome','announcement','copyright']
 const multiTextEls:Record<string,Record<PageLang,HTMLTextAreaElement>>={}
 let annEnabledEl:HTMLInputElement|null=null
 let annLevelEl:HTMLSelectElement|null=null
 let annScopeEl:HTMLSelectElement|null=null
 let annStartEl:HTMLInputElement|null=null
 let annEndEl:HTMLInputElement|null=null
 const isoToLocalInput=(raw:unknown)=>{
  if(typeof raw!=='string'||!raw.trim())return ''
  const dt=new Date(raw)
  if(Number.isNaN(dt.getTime()))return ''
  const pad=(n:number)=>String(n).padStart(2,'0')
  return `${dt.getFullYear()}-${pad(dt.getMonth()+1)}-${pad(dt.getDate())}T${pad(dt.getHours())}:${pad(dt.getMinutes())}`
 }
 if(key==='site')for(const k of multilingual){
 if(siteEditableSet&&!siteEditableSet.has(k))continue
 const group=h('details');group.open=true
 const langMap={} as Record<PageLang,HTMLTextAreaElement>
 multiTextEls[k]=langMap
 const resetMulti=btn('恢复默认（清空三语草稿）|Reset default (clear draft)|既定に戻す（3言語クリア）',()=>{
  for(const l of ['zh','en','ja'] as PageLang[]){langMap[l].value=''}
  if(k==='announcement'){
   if(annEnabledEl)annEnabledEl.checked=false
   if(annLevelEl)annLevelEl.value='info'
   if(annScopeEl){annScopeEl.value='logged_in';annScopeEl.dispatchEvent(new Event('change',{bubbles:true}))}
   if(annStartEl)annStartEl.value=''
   if(annEndEl)annEndEl.value=''
  }
  group.dispatchEvent(new Event('input',{bubbles:true}))
 },'outline')
 group.append(h('summary','',t(policies[k])),hint(k==='welcome'?'纯文本，每语种最多 80 字符（留空恢复默认欢迎语）；不解析 HTML 或 Markdown。|Plain text, up to 80 chars per language (blank uses default); HTML and Markdown are not interpreted.|プレーンテキスト・各言語80文字以内（空欄は既定文）。HTML・Markdownは解釈しません。':'纯文本，每语种最多 200 字符（三语均留空表示不显示）；不解析 HTML 或 Markdown。|Plain text, up to 200 chars per language (all blank hides it); HTML and Markdown are not interpreted.|プレーンテキスト・各言語200文字以内（全て空欄で非表示）。HTML・Markdownは解釈しません。'))
 if(k==='announcement'){
  const hasAnnText=['zh','en','ja'].some(l=>Boolean(String(values.announcement?.[l]||'').trim()))
  const initEnabled=values.announcementEnabled!==undefined?Boolean(values.announcementEnabled):hasAnnText
  annEnabledEl=input('announcementEnabled','checkbox',initEnabled)
  annLevelEl=select('announcementLevel',{info:'普通|Normal|通常',important:'重要|Important|重要'},values.announcementLevel==='important'?'important':'info')
  annScopeEl=select('announcementScope',{logged_in:'仅登录后（默认）|Signed-in users only (default)|ログイン後のみ（既定）',public:'登录前页面和分享页也显示|Also show on login & public share pages|ログイン前・公開共有ページにも表示'},values.announcementScope==='public'?'public':'logged_in')
  const scopeWarn=h('p','envNotice wrap',t('提示：选择公开范围后，任何访客都能在登录前页面和公开分享页看到此公告。|Notice: with public scope enabled, any visitor can see this announcement on login and public share pages.|注意：公開範囲を有効にすると、ログイン前ページや公開共有ページのすべての訪問者に表示されます。'))
  scopeWarn.hidden=annScopeEl.value!=='public'
  annScopeEl.addEventListener('change',()=>{scopeWarn.hidden=annScopeEl!.value!=='public'})
  annStartEl=input('announcementStart','datetime-local',isoToLocalInput(values.announcementStart))
  annEndEl=input('announcementEnd','datetime-local',isoToLocalInput(values.announcementEnd))
  group.append(
   field('启用网站公告（不进入通知中心、不发邮件）|Enable site announcement (banner only; not sent to notifications or email)|サイトお知らせを有効化（バナーのみ・通知やメールは送信しません）',annEnabledEl),
   row(field('公告级别|Level|重要度',annLevelEl),field('显示范围|Audience|表示範囲',annScopeEl)),
   scopeWarn,
   row(field('生效开始时间（可选，按服务器时间）|Start time (optional, server time)|開始日時（任意・サーバー時刻）',annStartEl),field('生效结束时间（可选，须晚于开始时间）|End time (optional, must be after start)|終了日時（任意・開始より後）',annEndEl))
  )
 }
 for(const locale of ['zh','en','ja'] as PageLang[]){
 const text=h('textarea');text.name=k+'.'+locale;text.value=values[k]?.[locale]||''
 langMap[locale]=text
 const langName=locale==='zh'?'简体中文':locale==='en'?'English':'日本語'
 group.append(field(langName,text))
 }
 group.append(row(resetMulti))
 controls.push(group)
 }
 const roleExControls:Record<'admin'|'superadmin',{maxEl:HTMLInputElement;permEl:HTMLSelectElement}>={} as Record<'admin'|'superadmin',{maxEl:HTMLInputElement;permEl:HTMLSelectElement}>
 let shortenExistingEl:HTMLInputElement|null=null
 if(key==='links'){
  const rawRoleEx=(values.roleExceptions&&typeof values.roleExceptions==='object'?values.roleExceptions:{}) as Data
  const permChoices:Data={inherit:'跟随全站设置|Inherit site setting|サイト既定を継承',allow:'允许永久链接|Allow permanent links|無期限リンクを許可',deny:'禁止永久链接|Disallow permanent links|無期限リンクを禁止'}
  const exBox=h('details','roleExBox');exBox.open=true
  exBox.append(
   h('summary','',t('按角色有效期例外（可选）|Role lifetime exceptions (optional)|権限別の有効期限例外（任意）')),
   hint('留空或选「跟随全站设置」表示沿用上方默认全站规则；可单独为普通管理员或超级管理员放宽最长期限或允许永久链接（例如允许管理员永久分享）。单用户例外可在「用户管理」中按账号设置（优先级：单用户例外 > 角色例外 > 全站规则）。|Leave blank or choose Inherit to follow the global rule above. You may grant admins or super admins a different maximum lifetime or permanent link permission. Per-user exceptions can be configured per account in Users (precedence: per-user > role > site).|空欄または「継承」で上のサイト既定ルールに従います。管理者・最高管理者に別の最大日数や無期限リンク許可を個別設定できます。個別ユーザー例外は「ユーザー管理」で設定可能です（優先順位：個別ユーザー > 権限別 > サイト既定）。')
  )
  for(const rk of ['admin','superadmin'] as const){
   const cur=(rawRoleEx[rk]&&typeof rawRoleEx[rk]==='object'?rawRoleEx[rk]:{}) as Data
   const maxEl=input(`roleEx.${rk}.maxDays`,'number',cur.maxDays!=null?Number(cur.maxDays):'')
   maxEl.min='1';maxEl.max='3650'
   maxEl.placeholder=t('留空跟随全站最长天数|Blank = inherit site max|空欄＝サイト既定')
   const initPerm=cur.allowPermanent===true?'allow':cur.allowPermanent===false?'deny':'inherit'
   const permEl=select(`roleEx.${rk}.allowPermanent`,permChoices,initPerm)
   roleExControls[rk]={maxEl,permEl}
   exBox.append(h('div','stack roleExGroup',
    h('strong','',t(roles[rk])),
    row(field('角色最长有效天数|Role max lifetime (days)|権限別最大日数',maxEl),field('角色永久链接规则|Role permanent link rule|権限別無期限ルール',permEl))
   ))
  }
  controls.push(exBox)
  shortenExistingEl=input('_shortenExisting','checkbox',false)
  controls.push(
   field('收紧规则时同时缩短超出新上限的存量有效链接（并站内通知分享者）|When tightening, also shorten existing active links exceeding new limits (notifies owners)|ルール厳格化時に新しい上限を超える既存の有効リンクも短縮する（所有者へ通知）',shortenExistingEl),
   hint('默认不勾选（仅影响新建分享）。勾选后，对超出对应角色新最长期限或不再允许永久的存量有效链接，有效期将缩短为「从现在起算的新上限」并发送站内通知；本选项仅对本次保存生效，不写入长期设置。|Unchecked by default (affects new shares only). When checked, existing active links exceeding their owner role’s new max lifetime or disallowed permanent status are shortened to now + new limit with an in-app notice. Applies to this save only.|既定はオフ（新規作成のみ影響）。オンにすると新しい上限を超える既存の有効リンクを現在時刻＋新上限へ短縮し站内通知します（今回の保存のみ適用）。')
  )
 }
 let providersPanel:ReturnType<typeof import('./providers_admin').providersCatalogPanel>|null=null
 let markFormDirtyRef:(()=>void)|null=null
 let suppressProvidersUnloadRef:(()=>void)|null=null
 if(key==='providers'){
  const [authMod,provMod]=await Promise.all([lazyChunk(()=>import('./auth')),lazyChunk(()=>import('./providers_admin'))])
  if(signal?.aborted)return []
  providersPanel=provMod.providersCatalogPanel(
   res,
   ()=>providersToggleEl?providersToggleEl.checked:values.enabled===true,
   authMod,
   opsMod,
   ()=>markFormDirtyRef?.(),
   signal,
   {
    setMasterEnabled:(val:boolean)=>{if(providersToggleEl)providersToggleEl.checked=val},
    suppressBeforeUnloadForNav:()=>suppressProvidersUnloadRef?.(),
    isDirty:()=>formDirty
   }
  )
  topNotices.push(providersPanel.infoCard,providersPanel.previewCard)
  controls.push(providersPanel.editorBox)
 }
 let currentVersion=version
 let formDirty=false
 let formRev=0
 type SiteSavedSnap={siteName:string;mascot:boolean;locale:string;theme:string;multi:Record<string,Record<PageLang,string>>;annEnabled:boolean;annLevel:string;annScope:string;annStart:string;annEnd:string}
 let syncSiteAfterSave:((snap:SiteSavedSnap)=>boolean)|null=null
 const f=topErrorForm('保存并立即生效|Save and apply|保存して適用',async v=>{
 if(key==='site'){
  for(const k of multilingual){
   if(siteEditableSet&&!siteEditableSet.has(k))continue
   v[k]={};for(const l of ['zh','en','ja']){v[k][l]=v[k+'.'+l];delete v[k+'.'+l]}
  }
  if(annEnabledEl){
   v.announcementEnabled=Boolean(annEnabledEl.checked)
   v.announcementLevel=annLevelEl?.value==='important'?'important':'info'
   v.announcementScope=annScopeEl?.value==='public'?'public':'logged_in'
   const startRaw=(annStartEl?.value||'').trim()
   const endRaw=(annEndEl?.value||'').trim()
   const startISO=startRaw?new Date(startRaw).toISOString():''
   const endISO=endRaw?new Date(endRaw).toISOString():''
   if(startISO&&endISO&&new Date(endISO).getTime()<=new Date(startISO).getTime()){
    throw Error(t('公告结束时间必须晚于开始时间|Announcement end time must be after start time|お知らせの終了日時は開始日時より後を指定してください'))
   }
   const anyAnn=['zh','en','ja'].some(l=>Boolean(String(v.announcement?.[l]||'').trim()))
   if(v.announcementEnabled&&!anyAnn){
    throw Error(t('开启公告时至少须填写一种语言的公告内容|Enter announcement text in at least one language when enabled|お知らせを有効にする場合は少なくとも1言語の内容を入力してください'))
   }
   v.announcementStart=startISO
   v.announcementEnd=endISO
  }
 }
 let shortenExisting=false
 if(key==='links'){
  delete v._shortenExisting
  delete v._refererWhitelistText
  shortenExisting=!!shortenExistingEl?.checked
  if(refererWhitelistEl){
   v.refererWhitelist=opsMod.parseRefererWhitelistText(refererWhitelistEl.value)
  }
  const nextRoleEx:Data={}
  for(const rk of ['admin','superadmin'] as const){
   delete v[`roleEx.${rk}.maxDays`]
   delete v[`roleEx.${rk}.allowPermanent`]
   const ctrl=roleExControls[rk]
   if(!ctrl)continue
   const entry:Data={}
   const rawMax=ctrl.maxEl.value.trim()
   if(rawMax!=='')entry.maxDays=Number(rawMax)
   if(ctrl.permEl.value==='allow')entry.allowPermanent=true
   else if(ctrl.permEl.value==='deny')entry.allowPermanent=false
   if(Object.keys(entry).length)nextRoleEx[rk]=entry
  }
  v.roleExceptions=nextRoleEx
 }
 if(key==='auth'){
  delete v._emailDomainsText
  if(emailDomainsEl){
   v.emailDomains=opsMod.parseEmailDomainsText(emailDomainsEl.value)
  }
  if(!authSmtpEnabled){
   v.emailReset=values.emailReset!==undefined?Boolean(values.emailReset):true
  }
 }
 for(const [bk,ctrl] of Object.entries(byteFields)){
  const r=ctrl.read()
  v[bk]=r.changed&&r.value!==null?r.value:(values[bk]??data[bk])
 }
 captcha?.apply(v)
 providersPanel?.apply(v)
 opsMod.checkPolicy(key,v)
 if(brandEditor)Object.assign(v,brandEditor.read())
 if(siteEditableSet){
  for(const pk of Object.keys(v)){
   if(!siteEditableSet.has(pk))delete v[pk]
  }
 }
 const sentRev=formRev
 const sentSiteSnap:SiteSavedSnap|null=key==='site'?{
  siteName:siteNameEl?siteNameEl.value:'',
  mascot:mascotEl?mascotEl.checked:true,
  locale:localeEl?localeEl.value:'',
  theme:f.querySelector<HTMLSelectElement>('select[name="theme"]')?.value||'',
  multi:Object.fromEntries(multilingual.filter(k=>Boolean(multiTextEls[k])).map(k=>[k,{zh:multiTextEls[k].zh.value,en:multiTextEls[k].en.value,ja:multiTextEls[k].ja.value}])) as Record<string,Record<PageLang,string>>,
  annEnabled:annEnabledEl?annEnabledEl.checked:false,
  annLevel:annLevelEl?annLevelEl.value:'info',
  annScope:annScopeEl?annScopeEl.value:'logged_in',
  annStart:annStartEl?annStartEl.value:'',
  annEnd:annEndEl?annEndEl.value:''
 }:null
 const updated=await patch(path,{version:currentVersion,values:v,...(shortenExisting?{shortenExisting:true}:{})})
 if(updated&&typeof updated==='object'&&typeof updated.version==='number')currentVersion=updated.version
 if(key==='site'||key==='auth'||key==='smtp'||key==='providers'){
  try{
   state.site=await api('/site')
  }catch{
   if(key==='site'){
    Object.assign(state.site,updated.values)
    if(!updated?.values?.primary)delete state.site.primaryTheme
   }
  }
  if(key==='site'){syncTheme();colors()}
 }
 if(key==='smtp'&&state.user){
  state.user.emailVerificationAvailable=updated?.values?.enabled===true
 }
 if(signal?.aborted)return
 if(key==='links'&&shortenExisting){
  const cnt=Number(updated.shortenedCount||0)
  const owners=Number(updated.ownersNotified||0)
  const l=lang()
  toast(cnt>0
   ?(l==='en'?`Saved link policy and shortened ${cnt} existing link(s) (${owners} owner(s) notified).`:l==='ja'?`共有ルールを保存し、既存の有効リンク ${cnt} 件を短縮しました（${owners} 名へ通知済み）。`:`分享规则已保存生效，已同步缩短 ${cnt} 条超出新上限的存量有效链接，并站内通知 ${owners} 位分享者。`)
   :t('分享规则已保存生效（当前没有超出新上限的存量有效链接）。|Link policy saved (no existing active links exceeded the new limits).|共有ルールを保存しました（上限を超える既存リンクはありませんでした）。'))
 }
 if(key==='backup'){
  toast(v.enabled===true
   ?t('灾备设置已保存并生效（尚未生成新快照，请等待定时任务或点击「立即备份」查看结果）。|Backup settings saved and applied (no new snapshot completed yet; wait for schedule or click Back up now).|バックアップ設定を保存・適用しました（スナップショットはまだ完了していません。定期実行を待つか「今すぐバックアップ」を実行してください）。')
   :t('灾备设置已保存并生效。|Backup settings saved and applied.|バックアップ設定を保存・適用しました。'))
 }
 if(formRev!==sentRev){
  if(key==='site'&&sentSiteSnap&&syncSiteAfterSave){
   if(syncSiteAfterSave(sentSiteSnap)){
    toast(t('已保存提交时的设置；保存期间的新改动已保留为未保存内容（未被覆盖）。|Submitted settings were saved; newer edits made during save remain unsaved.|送信時の設定を保存しました。保存中の追加編集は未保存として保持されています。'))
    return
   }
  }else{
   formDirty=true;syncUnsavedBeforeUnload()
   toast(t('已保存提交时的设置；保存期间的新改动已保留为未保存内容（未被覆盖）。|Submitted settings were saved; newer edits made during save remain unsaved.|送信時の設定を保存しました。保存中の追加編集は未保存として保持されています。'))
   return
  }
 }
 formDirty=false;syncUnsavedBeforeUnload()
 providersPanel?.clearSavedDraft()
 pendingSectionFocus=key
 await refresh()
 onSaved?.()
 },...controls)
 const secHeading=title(label)
 secHeading.tabIndex=-1
 registerUnsavedGuard(()=>formDirty,signal)
 if(key!=='site'){
  const markFormDirty=()=>{formRev++;formDirty=true;syncUnsavedBeforeUnload()}
  markFormDirtyRef=markFormDirty
  suppressProvidersUnloadRef=()=>{formDirty=false;syncUnsavedBeforeUnload()}
  if(key==='providers'&&providersPanel?.restoredDraft)markFormDirty()
  f.addEventListener('input',markFormDirty)
  f.addEventListener('change',markFormDirty)
  f.addEventListener('compositionend',markFormDirty)
 }
 if(key==='site'){
  const themeSel=f.querySelector<HTMLSelectElement>('select[name="theme"]')
  let initSiteName=siteNameEl?siteNameEl.value:''
  let initMascot=mascotEl?mascotEl.checked:true
  let initLocale=localeEl?localeEl.value:''
  let initTheme=themeSel?themeSel.value:''
  const initMulti:Record<string,Record<PageLang,string>>={}
  for(const k of multilingual){
   const lm=multiTextEls[k]
   if(!lm)continue
   initMulti[k]={zh:lm.zh.value,en:lm.en.value,ja:lm.ja.value}
  }
  let initAnnEnabled=annEnabledEl?annEnabledEl.checked:false
  let initAnnLevel=annLevelEl?annLevelEl.value:'info'
  let initAnnScope=annScopeEl?annScopeEl.value:'logged_in'
  let initAnnStart=annStartEl?annStartEl.value:''
  let initAnnEnd=annEndEl?annEndEl.value:''
  const computeSiteDirty=():boolean=>{
   if(siteNameEl&&siteNameEl.value!==initSiteName)return true
   if(mascotEl&&mascotEl.checked!==initMascot)return true
   if(localeEl&&localeEl.value!==initLocale)return true
   if(themeSel&&themeSel.value!==initTheme)return true
   for(const k of multilingual){
    const lm=multiTextEls[k]
    if(!lm)continue
    for(const l of ['zh','en','ja'] as PageLang[]){
     if(lm[l].value!==initMulti[k][l])return true
    }
   }
   if(annEnabledEl&&annEnabledEl.checked!==initAnnEnabled)return true
   if(annLevelEl&&annLevelEl.value!==initAnnLevel)return true
   if(annScopeEl&&annScopeEl.value!==initAnnScope)return true
   if(annStartEl&&annStartEl.value!==initAnnStart)return true
   if(annEndEl&&annEndEl.value!==initAnnEnd)return true
   if(brandEditor&&brandEditor.isDirty())return true
   return false
  }
  const previewBody=div()
  const dirtyTag=h('span','stateTag warn poolTag',t('预览 · 尚未保存|Preview · unsaved|プレビュー・未保存'))
  dirtyTag.hidden=true
  let previewLang:PageLang=normalizeLangCode(lang())
  let previewViewport:'desktop'|'mobile'='desktop'
  let isDirty=false
  const prevBtns:Record<PageLang,HTMLButtonElement>={
   zh:btn('简体中文',()=>{previewLang='zh';updatePreview()},'outline'),
   en:btn('English',()=>{previewLang='en';updatePreview()},'outline'),
   ja:btn('日本語',()=>{previewLang='ja';updatePreview()},'outline')
  }
  const vpBtns:Record<'desktop'|'mobile',HTMLButtonElement>={
   desktop:btn('桌面预览|Desktop|デスクトップ',()=>{previewViewport='desktop';updatePreview()},'outline'),
   mobile:btn('手机预览|Mobile|モバイル',()=>{previewViewport='mobile';updatePreview()},'outline')
  }
  const discardBtn=btn('放弃改动|Discard changes|変更を破棄',()=>{
   if(siteNameEl)siteNameEl.value=initSiteName
   if(mascotEl)mascotEl.checked=initMascot
   if(localeEl)localeEl.value=initLocale
   if(themeSel)themeSel.value=initTheme
   for(const k of multilingual){
    const lm=multiTextEls[k]
    if(!lm)continue
    for(const l of ['zh','en','ja'] as PageLang[])lm[l].value=initMulti[k][l]
   }
   if(annEnabledEl)annEnabledEl.checked=initAnnEnabled
   if(annLevelEl)annLevelEl.value=initAnnLevel
   if(annScopeEl){
    annScopeEl.value=initAnnScope
    annScopeEl.dispatchEvent(new Event('change',{bubbles:false}))
   }
   if(annStartEl)annStartEl.value=initAnnStart
   if(annEndEl)annEndEl.value=initAnnEnd
   brandEditor?.resetDraft()
   const errTop=f.querySelector<HTMLElement>('.formErrorTop')
   if(errTop)errTop.textContent=''
   for(const badEl of f.querySelectorAll<HTMLElement>('[aria-invalid="true"]'))badEl.removeAttribute('aria-invalid')
   formRev++
   formDirty=false
   isDirty=false
   syncUnsavedBeforeUnload()
   updatePreview()
   toast(t('已放弃未保存的草稿改动|Unsaved draft changes discarded|未保存の下書きを破棄しました'))
   if(!signal?.aborted&&secHeading.isConnected)secHeading.focus({preventScroll:true})
  },'outline')
  discardBtn.hidden=true
  const resolveDraft=(map:Record<PageLang,HTMLTextAreaElement>|undefined,fb:PageLang)=>{
   if(!map)return {text:'',usedLang:''}
   const order:PageLang[]=[]
   for(const l of [previewLang,fb,'zh','en','ja'] as PageLang[])if(!order.includes(l))order.push(l)
   for(const l of order){
    const s=(map[l]?.value||'').trim()
    if(s)return {text:s,usedLang:l}
   }
   return {text:'',usedLang:''}
  }
  const updatePreview=()=>{
   isDirty=computeSiteDirty()
   formDirty=isDirty
   syncUnsavedBeforeUnload()
   dirtyTag.hidden=!isDirty
   discardBtn.hidden=!isDirty
   for(const l of ['zh','en','ja'] as PageLang[]){
    prevBtns[l].className=previewLang===l?'primary':'outline'
    prevBtns[l].setAttribute('aria-pressed',String(previewLang===l))
   }
   for(const vp of ['desktop','mobile'] as const){
    vpBtns[vp].className=previewViewport===vp?'primary':'outline'
    vpBtns[vp].setAttribute('aria-pressed',String(previewViewport===vp))
   }
   previewBody.classList.toggle('sitePreviewMobile',previewViewport==='mobile')
   const fb=normalizeLangCode(localeEl?localeEl.value:values.locale)
   const sn=(siteNameEl?.value||'').trim()||'阳子云空间'
   const showMascot=mascotEl?mascotEl.checked:values.mascot!==false
   const wRes=resolveDraft(multiTextEls.welcome,fb)
   const aRes=resolveDraft(multiTextEls.announcement,fb)
   const cRes=resolveDraft(multiTextEls.copyright,fb)
   const brandDraft=brandEditor?brandEditor.read():{background:values.background||'',primary:values.primary||''}
   const colorInfo=brandEditor?.previewInfo()
   const persistedColor=colorInfo?colorInfo.persistedPrimary:String(values.primary||'').trim().toUpperCase()
   const draftColor=colorInfo?colorInfo.draftPrimary:String(brandDraft.primary||'').trim().toUpperCase()
   const colorChanged=draftColor!==persistedColor
   const colorText=(hex:string)=>hex||t('未启用（仅樱粉/蔚蓝）|Disabled (Sakura/Azure only)|無効（桜色・青のみ）')
   const colorSummary=colorChanged
    ?`${t('站点配色草稿（未保存，当前已保存：|Site color draft (unsaved; persisted: |サイト配色下書き（未保存・保存済み：')}${colorText(persistedColor)}${t('）|)|）')}：${colorText(draftColor)}${colorInfo?.derived?` (${colorInfo.derived.light} / ${colorInfo.derived.dark} / ${colorInfo.derived.black})`:''}`
    :`${t('站点配色（已保存生效）|Site color (persisted)|サイト配色（保存済み・適用中）')}：${colorText(persistedColor)}`
   const makePreviewLine=(lbl:string,r:{text:string;usedLang:string},emptyText:string)=>{
    const valEl=h('span','wrap',r.text||t(emptyText))
    if(r.usedLang)valEl.lang=r.usedLang==='zh'?'zh-CN':r.usedLang
    const fbNote=r.usedLang&&r.usedLang!==previewLang?`（${t('回退语言|Fallback|代替言語')}：${r.usedLang}）`:''
    return row(h('small','muted',t(lbl)+'：'),valEl,fbNote?h('small','muted',fbNote):null)
   }
   const annOn=annEnabledEl?annEnabledEl.checked:Boolean(aRes.text)
   const annLvl=annLevelEl?.value==='important'?'important':'info'
   const annScp=annScopeEl?.value==='public'?'public':'logged_in'
   const annMetaTag=annOn?` [${t(annLvl==='important'?'重要|Important|重要':'普通|Normal|通常')} · ${t(annScp==='public'?'含访客页|Public|公開含む':'仅登录后|Signed-in|ログイン後')}]`:''
   const welcomeEmpty=previewViewport==='mobile'
    ?'（未自定义时手机端不显示默认欢迎语）|(default welcome hidden on mobile)|（未設定時はモバイルで非表示）'
    :'（使用出厂默认欢迎语）|(uses default welcome text)|（既定の歓迎文を表示）'
   previewBody.replaceChildren(
    row(h('strong','word',sn),h('span','stateTag '+(showMascot?'poolTag':'warn poolTag'),showMascot?t('显示看板娘|Mascot visible|マスコット表示'):t('隐藏看板娘|Mascot hidden|マスコット非表示'))),
    makePreviewLine(policies.welcome,wRes,welcomeEmpty),
    makePreviewLine(policies.announcement,annOn?{text:aRes.text?aRes.text+annMetaTag:'',usedLang:aRes.usedLang}:{text:'',usedLang:''},annOn?'（已开启但三语均为空，保存前请至少填写一种语言）|(enabled but blank; add text before saving)|（有効ですが未入力です）':'（已关闭，不显示公告）|(disabled; hidden)|（無効・非表示）'),
    makePreviewLine(policies.copyright,cRes,'（未填写，不显示页脚版权）|(blank; hidden)|（未入力・非表示）'),
    row(
     h('small','muted',`${t('登录背景|Login background|ログイン背景')}：${brandDraft.background?t('自定义背景图（纯黑模式不显示）|Custom image (hidden in Pure Black)|カスタム背景（純黒時は非表示）'):t('默认渐变|Default gradient|既定グラデーション')}`),
     h('small','muted wrap',colorSummary)
    )
   )
  }
  const previewCard=card(
   row(h('strong','',t('站点文案与配色预览（草稿不改变当前页面，保存后生效）|Live site draft preview (draft does not change live UI until saved)|サイト文言・配色プレビュー（下書きは保存後に適用）')),dirtyTag,discardBtn),
   row(prevBtns.zh,prevBtns.en,prevBtns.ja,vpBtns.desktop,vpBtns.mobile),
   previewBody
  )
  previewCard.classList.add('sitePreviewCard')
  syncSiteAfterSave=(snap:SiteSavedSnap)=>{
   initSiteName=snap.siteName
   initMascot=snap.mascot
   initLocale=snap.locale
   initTheme=snap.theme
   for(const k of multilingual){
    if(snap.multi[k])initMulti[k]={...snap.multi[k]}
   }
   initAnnEnabled=snap.annEnabled
   initAnnLevel=snap.annLevel
   initAnnScope=snap.annScope
   initAnnStart=snap.annStart
   initAnnEnd=snap.annEnd
   updatePreview()
   return formDirty
  }
  const syncSiteDraft=()=>{formRev++;updatePreview()}
  f.addEventListener('input',syncSiteDraft)
  f.addEventListener('change',syncSiteDraft)
  f.addEventListener('compositionend',syncSiteDraft)
  updatePreview()
  topNotices.push(previewCard)
 }
 if(key==='providers'&&providersPanel){
  providersPanel.sync()
  providersToggleEl?.addEventListener('change',()=>providersPanel?.sync())
 }
 if(pendingSectionFocus===key){
  pendingSectionFocus=null
  queueMicrotask(()=>{
   if(!signal?.aborted&&!document.querySelector('dialog[open]')&&secHeading.isConnected)secHeading.focus({preventScroll:true})
  })
 }
 return [card(secHeading,...topNotices,f),captcha?.checks]
 },signal)
 return box
}
function userStatusBadge(stRaw:unknown){
 const st=String(stRaw||'active')
 const cls=st==='pending'?' warn':(st==='disabled'||st==='pending_delete')?' bad':''
 const sym=st==='active'?'●':st==='pending'?'!':st==='pending_delete'?'⏱':'⊘'
 return h('span','stateTag poolTag'+cls,`${sym} ${statusName(st)}`)
}
function userIdentityBar(u:Data,extraCls='userModalContext'){
 const uname=String(u.username||u.id||'')
 const dname=String(u.displayName||'').trim()
 const email=String(u.email||'').trim()
 const nameNode=dname&&dname!==uname
  ?h('span','wrap',h('strong','',uname),' ',h('small','muted',`（${dname}）`))
  :h('strong','wrap',uname)
 return h('div','row '+extraCls,
  userAvatar(u,'userAvatar'),
  nameNode,
  email&&email!==uname?h('small','muted wrap',email):null,
  userStatusBadge(u.status),
  h('span','stateTag unknown poolTag',statusName(String(u.role||'user')))
 )
}
function linkSourceLabel(src?:string){
 if(src==='user')return t('单用户例外|Per-user exception|個別例外')
 if(src==='role')return t('角色例外|Role exception|権限別例外')
 return t('全站规则|Site default|サイト既定')
}
function formatEffectiveLinkPolicySummary(eff?:Data){
 if(!eff||typeof eff!=='object')return ''
 const canCreate=eff.allowCreate!==false
 const createText=canCreate
  ?t('允许新建链接|New links allowed|新規リンク可')
  :t('禁止新建链接|New links disabled|新規リンク不可')
 const maxD=Number(eff.maxDays||90)
 const perm=eff.allowPermanent===true
  ?t('允许永久|Permanent allowed|無期限可')
  :t('禁止永久|No permanent|無期限不可')
 const srcs=(eff.sources&&typeof eff.sources==='object'?eff.sources:{}) as Data
 return `${t('生效分享策略|Effective share policy|共有ポリシー')}：${createText}（${linkSourceLabel(srcs.allowCreate)}）· ${t('最长|max|最大')} ${maxD} ${t('天|d|日')}（${linkSourceLabel(srcs.maxDays)}）· ${perm}（${linkSourceLabel(srcs.allowPermanent)}）`
}
const poolRuleNewOnlyText='只影响新上传的文件，已有文件需要另建迁移任务。|Applies to new uploads only. Create a move task for existing files.|これからアップロードするファイルにだけ適用されます。既存のファイルは、移動タスクを作成してください。'
const poolGroupHintText='用户组只用于存储分配，不会带来共享权限。|Groups only decide where files are stored. They don’t grant sharing access.|ユーザーグループは保存先の割り当てだけに使います。共有の権限は付きません。'
const poolOverflowRemoteWarn='注意：当前全站默认存储池包含远端存储；开启溢出后，若指定池写满或不可用，新上传的文件内容可能改投并离开本服务器。|Note: the site default includes remote storage; if overflow is enabled and pinned pools cannot accept writes, new uploads may leave this server.|注意：現在のサイト既定にはリモート保存先が含まれています。オーバーフローを有効にすると、指定先へ書き込めない場合に新規アップロードがこのサーバー外へ保存される可能性があります。'
const poolWeightFallbackNote='说明：同一分配档内全部可写池均为「自动」且具备实测可写空间时，按当前可写容量比例分配新上传；若档内同时混用「自动」与「手动」池，或包含物理可写容量未知的远端池，则保守沿用各池已保存的数值权重（1–1000）。修改权重仅影响新上传，不影响在途上传或已有文件。|Note: when all writable pools in the matched tier use Auto mode with measured writable space, new uploads are distributed proportionally to current writable capacity. If a tier mixes Auto and Manual pools or includes a pool whose physical writable capacity is unknown, selection conservatively falls back to each pool’s stored numeric weight (1–1000). Weight changes affect new uploads only and never alter in-flight uploads or existing files.|注意：同一ルール内で書き込み可能な全プールが「自動」かつ実測空き容量を持つ場合、現在の書き込み可能容量の比率で新規アップロードを振り分けます。「自動」と「手動」が混在する場合や物理空き容量が不明なプールを含む場合は、各プールの数値重み（1〜1000）へ保守的にフォールバックします。重みの変更は新規アップロードのみに適用されます。'
const poolWeightModeChoices={auto:'自动（按当前可写容量）|Auto (by current writable capacity)|自動（現在の書き込み可能容量）',manual:'手动数值权重（1–1000）|Manual numeric weight (1–1000)|手動数値重み（1〜1000）'}
function formatPoolWeightText(p:Data){
 const wm=p.weightMode==='manual'?'manual':'auto'
 const num=Math.max(1,Number(p.weight||1))
 if(wm==='manual')return `${t(labels.weight)}：${t('手动|Manual|手動')} ${num}`
 if(typeof p.effectiveWeightBytes==='number'&&Number.isSafeInteger(p.effectiveWeightBytes)&&p.effectiveWeightBytes>0){
  return `${t(labels.weight)}：${t('自动（按当前可写 %s；回退备用值 %n）|Auto (writable %s; fallback %n)|自動（書き込み可能 %s・予備値 %n）').replace('%s',size(p.effectiveWeightBytes)).replace('%n',String(num))}`
 }
 if(p.canWrite===true&&p.writable==null){
  return `${t(labels.weight)}：${t('自动（物理可写未知，暂沿用备用值 %n）|Auto (writable unknown, fallback %n)|自動（容量不明のため予備値 %n）').replace('%n',String(num))}`
 }
 return `${t(labels.weight)}：${t('自动（按当前可写容量；回退备用值 %n）|Auto (by current writable capacity; fallback %n)|自動（現在の書き込み可能容量・予備値 %n）').replace('%n',String(num))}`
}
function tierWeightFallbackText(poolIds:string[],allPools:Data[],allowAllWhenEmpty:boolean){
 const cands=poolIds.length>0
  ?allPools.filter(p=>poolIds.includes(String(p.id||'')))
  :(allowAllWhenEmpty?allPools:[])
 const writable=cands.filter(p=>p.canWrite===true)
 if(writable.length<2)return ''
 let hasAuto=false,hasManual=false,hasUnknownAuto=false
 for(const p of writable){
  if(p.weightMode==='manual'){
   hasManual=true
  }else{
   hasAuto=true
   if(!(typeof p.effectiveWeightBytes==='number'&&Number.isSafeInteger(p.effectiveWeightBytes)&&p.effectiveWeightBytes>0))hasUnknownAuto=true
  }
 }
 if(!hasAuto||(!hasManual&&!hasUnknownAuto))return ''
 const detail=writable.map(p=>{
  const pname=String(p.name||p.id||'')
  const num=Math.max(1,Number(p.weight||1))
  return p.weightMode==='manual'
   ?`${pname}（${t('手动 %n|manual %n|手動 %n').replace('%n',String(num))}）`
   :`${pname}（${t('自动→备用值 %n|auto→fallback %n|自動→予備値 %n').replace('%n',String(num))}）`
 }).join(' / ')
 if(hasManual){
  return t('提示：当前规则内混用了「自动」与「手动」可写池，按当前可写容量自动比例暂不生效；新上传实际按各池备用/手动数值权重分配：%s。|Notice: this tier mixes Auto and Manual writable pools, so automatic capacity-proportional allocation is NOT active; new uploads actually use each pool’s fallback/manual numeric weight: %s.|注意：このルールでは「自動」と「手動」の書き込み可能プールが混在しているため、容量比による自動配分は無効です。新規アップロードは各プールの予備／手動数値重みで割り当てられます：%s。').replace('%s',detail)
 }
 return t('提示：当前规则内含物理可写容量未知的「自动」可写池，按当前可写容量自动比例暂不生效；新上传实际按各池备用数值权重分配：%s。|Notice: this tier includes an Auto writable pool whose physical writable capacity is unknown, so automatic capacity-proportional allocation is NOT active; new uploads actually use each pool’s stored fallback numeric weight: %s.|注意：このルールには物理書き込み可能容量が不明な「自動」プールが含まれるため、容量比による自動配分は無効です。新規アップロードは各プールの予備数値重みで割り当てられます：%s。').replace('%s',detail)
}
function poolRuleSourceLabel(src:unknown){
 if(src==='user')return t('用户指定|User rule|ユーザー指定')
 if(src==='group')return t('用户组指定|Group rule|グループ指定')
 if(src==='site')return t('全站默认|Site default|サイト既定')
 return t('来源未知|Unknown source|適用元不明')
}
function formatPoolNamesOrAll(names:unknown,allowAllWhenEmpty=true){
 if(!Array.isArray(names))return t(unknownCap)
 const arr=names.map(String).filter(Boolean)
 if(arr.length)return arr.join(' / ')
 return allowAllWhenEmpty?t('全部可写存储池（按权重）|All writable pools (by weight)|すべての書き込み可能プール（重み順）'):t(unknownCap)
}
function formatPoolRuleSummary(rule?:Data|null,groupName=''){
 if(!rule||typeof rule!=='object')return t('生效存储规则：未知（缺少规则字段，请刷新核实）|Effective storage rule: Unknown (missing rule data; refresh to verify)|適用保存先ルール：不明（ルール項目が不足しています。更新して確認してください）')
 const rawSrc=typeof rule.source==='string'?rule.source.trim():''
 if(rawSrc!=='user'&&rawSrc!=='group'&&rawSrc!=='site'){
  return `${t('生效存储规则|Effective storage rule|適用保存先ルール')}：${t('来源未知（规则字段异常）|Unknown source (invalid rule data)|適用元不明（データ異常）')}`
 }
 const srcText=rawSrc==='group'
  ?`${poolRuleSourceLabel('group')}（${groupName||t(unknownCap)}）`
  :rawSrc==='user'
   ?(groupName?`${poolRuleSourceLabel('user')}（${t('已覆盖所属组|overrides group|所属グループを上書き')}：${groupName}）`:poolRuleSourceLabel('user'))
   :(groupName?`${poolRuleSourceLabel('site')}（${t('所属组未设规则，继承全站|group unset, inherits site|グループ未設定・サイト既定継承')}：${groupName}）`:`${poolRuleSourceLabel('site')}（${t('继承|inherited|継承')}）`)
 const poolsText=formatPoolNamesOrAll(rule.poolNames,rawSrc==='site')
 const ovText=rawSrc==='site'
  ?''
  :rule.allowOverflow===true
   ?' · '+t('写不下时改用全站默认|Overflow to site default: On|満杯時はサイト既定へ切替')
   :' · '+t('不溢出（默认）|No overflow (default)|オーバーフローなし（既定）')
 return `${t('生效存储规则|Effective storage rule|適用保存先ルール')}：${srcText} → ${poolsText}${ovText}`
}
function formatPoolUsageList(usage:unknown){
 if(!Array.isArray(usage))return t(unknownCap)
 const arr=usage as Data[]
 if(!arr.length)return t('暂无已存文件|No stored files yet|保存済みファイルなし')
 return arr.map(x=>`${String(x.poolName||x.poolId||t(unknownCap))}：${capSize(x.bytes)}`).join(' · ')
}
function buildPoolCheckboxes(pools:Data[],selectedIds:string[],disabled:boolean){
 const picked=new Set(selectedIds)
 const wrap=h('div','stack')
 const inputs:HTMLInputElement[]=[]
 const knownIds=new Set<string>()
 for(const p of pools){
  const pid=String(p.id||'')
  if(!pid)continue
  knownIds.add(pid)
  const cb=input('pool_'+pid,'checkbox',picked.has(pid))
  cb.value=pid
  cb.disabled=disabled
  inputs.push(cb)
  const st=poolEffectiveStatus(p)
  const suffix=[
   p.isRemote?t('远端|Remote|リモート'):t('本地|Local|ローカル'),
   statusName(st),
   formatPoolWeightText(p)
  ].join(' · ')
  const lbl=h('label','check',h('span','wrap',`${String(p.name||pid)}（${suffix}）`),cb)
  wrap.append(lbl)
 }
 const missingIds=selectedIds.filter(pid=>pid&&!knownIds.has(pid))
 if(missingIds.length){
  const warn=h('p','error snapAlert wrap',`${t('当前规则包含未出现在存储池列表中的池编号（已阻止保存以防静默丢弃，请刷新核实）：|Current rule references pool ID(s) missing from the loaded pool list (saving blocked to prevent silent removal; refresh to verify): |現在のルールにプール一覧へ存在しないIDが含まれています（暗黙の欠落を防ぐため保存を停止しています・更新して確認してください）：')}${missingIds.join(', ')}`)
  warn.role='alert'
  wrap.append(warn)
 }
 return {
  el:wrap,
  inputs,
  missingIds,
  getSelected:()=>inputs.filter(c=>c.checked).map(c=>c.value)
 }
}
const samePoolIdSet=(a:string[],b:string[])=>{
 const sa=Array.from(new Set(a.filter(Boolean))).sort()
 const sb=Array.from(new Set(b.filter(Boolean))).sort()
 return sa.length===sb.length&&sa.every((v,i)=>v===sb[i])
}
function hasValidGroupRuleField(g:unknown):boolean{
 if(!g||typeof g!=='object'||!Object.hasOwn(g,'rule'))return false
 const r=(g as Data).rule
 return r===null||(typeof r==='object'&&Array.isArray((r as Data).poolIds))
}
function poolRulesAndGroupsCard(signal?:AbortSignal,opts?:{onChanged?:()=>unknown}){
 const host=div()
 let reloadSeq=0
 let reloadCtrl:AbortController|null=null
 let activeRuleDlg:HTMLDialogElement|null=null
 let draftSiteIds:string[]|null=null
 let lastServerSiteIds:string[]=[]
 let draftNewGroupName=''
 const hasSiteDraft=()=>draftSiteIds!==null&&!samePoolIdSet(draftSiteIds,lastServerSiteIds)
 const hasAnyDraft=()=>hasSiteDraft()||draftNewGroupName.trim()!==''
 registerUnsavedGuard(hasAnyDraft,signal)
 signal?.addEventListener('abort',()=>{
  reloadSeq++
  reloadCtrl?.abort()
  reloadCtrl=null
  if(activeRuleDlg?.open)activeRuleDlg.close()
  activeRuleDlg=null
 },{once:true})
 const trackModal=(dlg:HTMLDialogElement)=>{
  if(activeRuleDlg&&activeRuleDlg!==dlg&&activeRuleDlg.open)activeRuleDlg.close()
  activeRuleDlg=dlg
  dlg.addEventListener('close',()=>{if(activeRuleDlg===dlg)activeRuleDlg=null},{once:true})
  return dlg
 }
 const reload=(focusHeading=false)=>{
  if(signal?.aborted)return
  const mySeq=++reloadSeq
  reloadCtrl?.abort()
  const reqCtrl=new AbortController()
  reloadCtrl=reqCtrl
  const reqSignal=reqCtrl.signal
  void load(host,async()=>{
   const [rulesData,groupsData]=await Promise.all([
    api('/admin/pool-rules','GET',undefined,reqSignal),
    api('/admin/groups','GET',undefined,reqSignal)
   ])
   if(reqSignal.aborted||signal?.aborted||mySeq!==reloadSeq)return []
   const validRulesPayload=Boolean(
    rulesData&&typeof rulesData==='object'
    &&Array.isArray(rulesData.pools)
    &&rulesData.site&&typeof rulesData.site==='object'&&Array.isArray(rulesData.site.poolIds)
    &&Array.isArray(rulesData.users)
   )
   const validGroupsPayload=Boolean(groupsData&&typeof groupsData==='object'&&Array.isArray(groupsData.items))
   if(!validRulesPayload||!validGroupsPayload){
    throw Error(t('存储用户组或分配规则返回格式异常，已禁用保存以防误提交默认值；请点击重试重新加载。|Invalid storage groups or pool rules response. Saving is blocked to prevent submitting default values; click Retry to reload.|保存先グループまたはルールの応答形式が不正です。既定値の誤送信を防ぐため保存を停止しました。再試行してください。'))
   }
   const canEdit=Boolean(rulesData.canEdit===true&&root())
   const poolsList:Data[]=rulesData.pools
   const poolNameMap=Object.fromEntries(poolsList.map(p=>[String(p.id||''),String(p.name||p.id||'')]))
   const knownPoolIds=new Set(poolsList.map(p=>String(p.id||'')).filter(Boolean))
   const siteRule=rulesData.site as Data
   const siteHasRemote=Boolean(rulesData.siteHasRemote===true)
   const groupsList:Data[]=groupsData.items
   const userRules:Data[]=rulesData.users
   const afterMutate=async()=>{
    if(signal?.aborted)return
    reload(true)
    if(opts?.onChanged)await opts.onChanged()
   }

   const rulesHeading=h('h3','',t('用户组与存储池分配规则|Storage user groups & pool routing rules|保存先ユーザーグループと割り当てルール'))
   rulesHeading.tabIndex=-1
   rulesHeading.dataset.poolRulesHeading='1'
   if(focusHeading)queueMicrotask(()=>{if(!reqSignal.aborted&&!signal?.aborted&&mySeq===reloadSeq&&rulesHeading.isConnected&&!document.querySelector('dialog[open]'))rulesHeading.focus({preventScroll:true})})
   const refreshRulesBtn=btn('刷新规则|Refresh rules|ルールを更新',()=>reload(false),'outline')
   const introCard=card(
    row(rulesHeading,!canEdit&&h('span','stateTag unknown',t('只读查看|Read-only|閲覧のみ')),refreshRulesBtn),
    hint('新上传文件的落盘优先级：用户指定 > 用户组指定 > 全站默认（以文件所有者为准，共享文件夹中由他人上传的文件同样遵循所有者规则）；档内剔除只读、不可用或容量不足的池后按权重选择（默认自动按当前可写容量）。|New uploads follow strict precedence: User rule > Group rule > Site default (evaluated by file owner, including uploads by others into shared folders). Unwritable or full pools are excluded and remaining pools in the matched tier are selected by weight (defaulting to current writable capacity).|新規アップロードは「ユーザー指定 > グループ指定 > サイト既定」の優先順（共有フォルダでも所有者基準）で保存先を選びます。書き込み不可・容量不足のプールを除き重み（既定は現在の書き込み可能容量）に応じて振り分けます。'),
    hint(poolWeightFallbackNote),
    hint(poolGroupHintText),
    hint(poolRuleNewOnlyText),
    !canEdit&&hint('普通管理员仅可查看存储用户组、分配规则与各池非敏感状态；新建或修改需超级管理员权限。|Standard administrators have read-only visibility here; creating or modifying groups and pool rules requires superadmin privileges.|一般管理者は閲覧のみ可能です。作成・変更には最高管理者権限が必要です。')
   )

   // 1. Site default rule
   const siteSelected:string[]=siteRule.poolIds.map(String)
   lastServerSiteIds=siteSelected
   const sitePoolNames=Array.isArray(siteRule.poolNames)?siteRule.poolNames:siteSelected.map(pid=>poolNameMap[pid]||pid)
   const siteEffectiveText=formatPoolNamesOrAll(sitePoolNames,true)
   let droppedDraftIds:string[]=[]
   let initialSiteChecked=siteSelected
   if(draftSiteIds!==null){
    const validDraft=draftSiteIds.filter(pid=>knownPoolIds.has(pid))
    droppedDraftIds=draftSiteIds.filter(pid=>pid&&!knownPoolIds.has(pid))
    if(samePoolIdSet(validDraft,siteSelected)&&!droppedDraftIds.length){
     draftSiteIds=null
    }else{
     draftSiteIds=validDraft
     initialSiteChecked=validDraft
    }
   }
   const sitePicker=buildPoolCheckboxes(poolsList,initialSiteChecked,!canEdit)
   const siteDraftTag=h('span','stateTag warn poolTag',t('未保存草稿|Unsaved draft|未保存の下書き'))
   const siteDroppedWarn=droppedDraftIds.length?(()=>{
    const w=h('p','envNotice wrap',`${t('刷新后以下此前勾选的存储池已不存在，已从未保存草稿中移除：|After refresh, previously checked pool(s) no longer exist and were removed from the unsaved draft: |更新後、選択済みだったプールが存在しないため未保存の下書きから除外しました：')}${droppedDraftIds.join(', ')}`)
    w.setAttribute('role','alert')
    return w
   })():null
   const siteWeightNotice=h('p','envNotice wrap')
   let discardSiteBtn:HTMLButtonElement|null=null
   const syncSiteDraftUI=()=>{
    const picked=sitePicker.getSelected()
    const dirty=!samePoolIdSet(picked,siteSelected)
    draftSiteIds=dirty?picked:null
    syncUnsavedBeforeUnload()
    siteDraftTag.hidden=!dirty
    if(discardSiteBtn)discardSiteBtn.hidden=!dirty
    const msg=tierWeightFallbackText(picked,poolsList,true)
    siteWeightNotice.textContent=msg
    siteWeightNotice.hidden=!msg
   }
   for(const cb of sitePicker.inputs)cb.onchange=syncSiteDraftUI
   const siteErr=h('div','error');siteErr.role='alert'
   let siteBusy=false
   let saveSiteBtn:HTMLButtonElement|null=null
   let resetSiteBtn:HTMLButtonElement|null=null
   const setSiteBusy=(b:boolean)=>{
    siteBusy=b
    if(saveSiteBtn)saveSiteBtn.disabled=b||sitePicker.missingIds.length>0
    if(resetSiteBtn)resetSiteBtn.disabled=b
    if(discardSiteBtn)discardSiteBtn.disabled=b
   }
   if(canEdit){
    saveSiteBtn=btn('保存全站默认规则|Save site default|サイト既定を保存',async()=>{
     if(siteBusy||signal?.aborted)return
     if(sitePicker.missingIds.length>0){
      siteErr.textContent=t('存在未识别的存储池编号，请先刷新规则后再保存。|Unrecognized pool IDs present; refresh rules before saving.|未認識のプールIDがあるため、先にルールを更新してから保存してください。')
      return
     }
     siteErr.textContent=''
     setSiteBusy(true)
     try{
      await api('/admin/pool-rules/site','PUT',{poolIds:sitePicker.getSelected()})
      if(signal?.aborted)return
      draftSiteIds=null
      syncUnsavedBeforeUnload()
      toast(t('已保存全站默认存储池规则（仅影响新上传）|Saved site default pool rule (new uploads only)|サイト既定の保存先ルールを保存しました（新規アップロードのみ適用）'))
      await afterMutate()
     }catch(e){if(!signal?.aborted)siteErr.textContent=message(e)}
     finally{setSiteBusy(false)}
    },'primary')
    if(sitePicker.missingIds.length>0)saveSiteBtn.disabled=true
    discardSiteBtn=btn('放弃草稿|Discard draft|下書きを破棄',()=>{
     if(siteBusy)return
     const sset=new Set(siteSelected)
     for(const cb of sitePicker.inputs)cb.checked=sset.has(cb.value)
     draftSiteIds=null
     siteErr.textContent=''
     syncSiteDraftUI()
    },'outline')
    resetSiteBtn=siteSelected.length>0?btn('恢复全部存储池|Use all pools|すべてのプールを使用',async()=>{
     if(siteBusy||signal?.aborted)return
     siteErr.textContent=''
     setSiteBusy(true)
     try{
      await api('/admin/pool-rules/site','PUT',{poolIds:[]})
      if(signal?.aborted)return
      draftSiteIds=null
      syncUnsavedBeforeUnload()
      toast(t('全站默认已恢复为全部可写存储池|Site default reset to all writable pools|サイト既定を全書き込み可能プールへ戻しました'))
      await afterMutate()
     }catch(e){if(!signal?.aborted)siteErr.textContent=message(e)}
     finally{setSiteBusy(false)}
    },'outline'):null
   }
   syncSiteDraftUI()
   const siteOps=canEdit?row(saveSiteBtn,discardSiteBtn,resetSiteBtn):null
   const siteCard=card(
    row(h('h3','',t('全站默认存储池|Site default pools|サイト既定の保存先')),siteDraftTag),
    h('p','muted wrap',`${t('当前生效（全站默认）|Currently active (site default)|現在の適用（サイト既定）')}：${siteEffectiveText}`),
    hint('未勾选任何存储池时，全站默认按权重使用全部健康可写存储池；勾选一个或多个存储池时，全站默认仅在这些池中选择。|Leave all unchecked to distribute across all healthy writable pools by weight, or select specific pools for the site default tier.|未選択の場合はすべての正常な書き込み可能プールから重みで選択します。指定した場合は選択プールのみが既定対象になります。'),
    siteDroppedWarn,
    siteWeightNotice,
    sitePicker.el,
    siteErr,
    siteOps
   )

   // 2. Storage user groups & group rules
   const openGroupRuleModal=(g:Data)=>{
    if(signal?.aborted)return
    const gid=String(g.id||'')
    const gname=String(g.name||gid)
    const rawRule=g.rule
    if(!hasValidGroupRuleField(g)){
     toast(t('该用户组规则字段异常或缺失，已阻止编辑以防提交默认值；请先刷新规则。|Missing or invalid group rule data; editing blocked to prevent submitting defaults. Refresh rules first.|グループルールのデータ欠落または異常により編集を停止しました。先にルールを更新してください。'),true)
     return
    }
    const curRule=(rawRule&&typeof rawRule==='object'?rawRule:null) as Data|null
    const curIds:string[]=curRule?curRule.poolIds.map(String):[]
    const picker=buildPoolCheckboxes(poolsList,curIds,false)
    const ovCb=input('allowOverflow','checkbox',curRule?.allowOverflow===true)
    const ovWarn=h('p','envNotice wrap',t(poolOverflowRemoteWarn))
    const gWeightNotice=h('p','envNotice wrap')
    const syncOv=()=>{
     const pickedIds=picker.getSelected()
     const hasPicked=pickedIds.length>0
     ovCb.disabled=!hasPicked
     if(!hasPicked)ovCb.checked=false
     ovWarn.hidden=!(siteHasRemote&&ovCb.checked&&hasPicked)
     const wmsg=tierWeightFallbackText(pickedIds,poolsList,false)
     gWeightNotice.textContent=wmsg
     gWeightNotice.hidden=!wmsg
    }
    for(const cb of picker.inputs)cb.onchange=syncOv
    ovCb.onchange=syncOv
    syncOv()
    const gErr=h('div','error');gErr.role='alert'
    let groupBusy=false
    let saveGroupBtn:HTMLButtonElement|null=null
    let clearGroupBtn:HTMLButtonElement|null=null
    const setGroupBusy=(b:boolean)=>{
     groupBusy=b
     if(saveGroupBtn)saveGroupBtn.disabled=b||picker.missingIds.length>0
     if(clearGroupBtn)clearGroupBtn.disabled=b
    }
    let dlg:HTMLDialogElement|null=null
    saveGroupBtn=btn(save,async()=>{
     if(groupBusy||signal?.aborted||!dlg?.open)return
     if(picker.missingIds.length>0){
      gErr.textContent=t('存在未识别的存储池编号，请先刷新规则后再保存。|Unrecognized pool IDs present; refresh rules before saving.|未認識のプールIDがあるため、先にルールを更新してから保存してください。')
      return
     }
     gErr.textContent=''
     setGroupBusy(true)
     try{
      const ids=picker.getSelected()
      await api('/admin/pool-rules/group/'+id(gid),'PUT',{poolIds:ids,allowOverflow:ids.length>0&&ovCb.checked})
      if(signal?.aborted)return
      dlg?.close()
      toast(t('已保存用户组存储池规则|Saved group pool rule|グループの保存先ルールを保存しました'))
      await afterMutate()
     }catch(e){if(!signal?.aborted)gErr.textContent=message(e)}
     finally{setGroupBusy(false)}
    },'primary')
    if(picker.missingIds.length>0)saveGroupBtn.disabled=true
    clearGroupBtn=curIds.length>0?btn('清除组规则|Clear group rule|グループルールを解除',async()=>{
     if(groupBusy||signal?.aborted||!dlg?.open)return
     gErr.textContent=''
     setGroupBusy(true)
     try{
      await api('/admin/pool-rules/group/'+id(gid),'PUT',{poolIds:[],allowOverflow:false})
      if(signal?.aborted)return
      dlg?.close()
      toast(t('已清除用户组存储池规则（成员将继承全站默认）|Cleared group pool rule (members inherit site default)|グループルールを解除しました（サイト既定を継承）'))
      await afterMutate()
     }catch(e){if(!signal?.aborted)gErr.textContent=message(e)}
     finally{setGroupBusy(false)}
    },'outline'):null
    dlg=trackModal(modal('用户组存储规则|Group pool rule|グループ保存先ルール',
     h('strong','wrap',`${gname} (${gid})`),
     hint('勾选该用户组指定的存储池（留空保存即清除组规则，使成员继承全站默认）。默认不溢出：所选池写满或不可用时拒绝写入而不悄悄改投其他池。|Select pools for this group (leave all unchecked to clear the group rule and inherit site default). By default writes do not overflow to other pools when pinned pools are full or unavailable.|このグループに割り当てるプールを選択します（未選択で保存するとサイト既定を継承します）。既定ではオーバーフローしません。'),
     picker.el,
     gWeightNotice,
     field('指定池写不下或不可用时改用全站默认（显式溢出）|Fall back to site default when pinned pools cannot accept writes (explicit overflow)|指定プールに書き込めない場合はサイト既定へフォールバック（明示的オーバーフロー）',ovCb),
     ovWarn,
     hint(poolRuleNewOnlyText),
     gErr,
     row(
      saveGroupBtn,
      clearGroupBtn,
      btn(closeText,()=>dlg?.close(),'end outline')
     )
    ))
   }

   const validateGroupNameInput=(raw:string)=>{
    const s=raw.trim()
    const n=Array.from(s).length
    if(n<1||n>40)throw Error(t('存储用户组名称长度须为 1 至 40 个字符|Storage group name must be 1 to 40 characters|保存先グループ名は 1〜40 文字で入力してください'))
    if(/[\u0000-\u001f\u007f-\u009f]/.test(s))throw Error(t('存储用户组名称不能包含控制字符|Storage group name cannot contain control characters|保存先グループ名に制御文字は使用できません'))
    return s
   }
   const groupsBody=div()
   if(canEdit){
    const nameIn=input('name','text',draftNewGroupName)
    nameIn.placeholder=t('输入存储用户组名称（1–40 字）|Enter storage group name (1–40 chars)|グループ名を入力（1〜40文字）')
    const syncNewGroupDraft=()=>{draftNewGroupName=nameIn.value;syncUnsavedBeforeUnload()}
    nameIn.addEventListener('input',syncNewGroupDraft)
    nameIn.addEventListener('compositionend',syncNewGroupDraft)
    groupsBody.append(topErrorForm('新建存储用户组|Create storage group|保存先グループを作成',async v=>{
     if(signal?.aborted)return
     await post('/admin/groups',{name:validateGroupNameInput(String(v.name||''))})
     if(signal?.aborted)return
     draftNewGroupName=''
     syncUnsavedBeforeUnload()
     toast(t('已创建存储用户组|Storage group created|保存先グループを作成しました'))
     await afterMutate()
    },field('用户组名称|Group name|グループ名',nameIn,true)))
   }
   if(!groupsList.length){
    groupsBody.append(hint('暂未创建存储用户组。创建后可在「用户与配额」中将用户加入组（每位用户最多属于一个组）。|No storage user groups yet. Once created, assign members in Users and quotas (at most one group per user).|保存先グループはまだありません。作成後、「ユーザーと容量」でメンバーを割り当てられます（1ユーザー最大1グループ）。'))
   }else{
    for(const g of groupsList){
     const gid=String(g.id||'')
     const gname=String(g.name||gid)
     const hasMembersArr=Array.isArray(g.members)
     const mems:Data[]=hasMembersArr?g.members:[]
     const rawGr=g.rule
     const invalidGroupRule=!hasValidGroupRuleField(g)
     const gr=(!invalidGroupRule&&rawGr&&typeof rawGr==='object'?rawGr:null) as Data|null
     const gPoolIds:string[]=gr?gr.poolIds.map(String):[]
     const gRuleBadge=invalidGroupRule
      ?h('span','stateTag bad poolTag','! '+t('规则字段异常|Invalid rule data|ルール異常'))
      :gPoolIds.length
       ?h('span','stateTag poolTag',poolRuleSourceLabel('group'))
       :h('span','stateTag unknown poolTag',t('继承全站默认|Inherits site default|サイト既定を継承'))
     const gRuleText=invalidGroupRule
      ?t('组规则字段异常（未知，已禁用保存，请刷新核实）|Invalid group rule data (unknown; saving disabled, refresh to verify)|グループルールが不正です（不明・保存無効・更新して確認してください）')
      :gPoolIds.length
       ?`${gPoolIds.map(pid=>poolNameMap[pid]||pid).join(' / ')} · ${gr?.allowOverflow===true?t('允许溢出至全站默认|Overflow to site default: On|サイト既定へオーバーフロー可'):t('不溢出（默认）|No overflow (default)|オーバーフローなし（既定）')}`
       :`${t('未单独指定（继承全站默认）|Not set (inherits site default)|未設定（サイト既定を継承）')} → ${siteEffectiveText}`
     const memRow=row(
      ...(!hasMembersArr
       ?[hint('成员列表缺失（未知，请刷新核实）|Member list unavailable (unknown; refresh to verify)|メンバー一覧が取得できません（不明・更新して確認）')]
       :mems.length
        ?mems.map(mu=>row(
         h('span','stateTag unknown poolTag',String(mu.displayName||mu.username||mu.id)),
         canEdit&&btn('×',()=>ask('移出用户组|Remove from group|グループから外す',`${String(mu.username||mu.id)} ← ${gname}`,async()=>{
          if(signal?.aborted)return
          await del('/admin/groups/'+id(gid)+'/members/'+id(String(mu.id)))
          if(signal?.aborted)return
          toast(t('已移出存储用户组|Removed member from storage group|メンバーをグループから外しました'))
          await afterMutate()
         }),'icon',`${String(mu.displayName||mu.username||mu.id)} · ${t('移出用户组|Remove from group|グループから外す')}`)
        ))
        :[hint('暂无成员（可在「用户与配额」中编辑用户指定所属组）|No members yet (assign in Users and quotas)|メンバーなし（「ユーザーと容量」で割り当て可能）')])
     )
     const cfgRuleBtn=canEdit?btn('设置存储池规则|Configure pool rule|保存先ルールを設定',()=>openGroupRuleModal(g),'outline'):null
     if(cfgRuleBtn&&invalidGroupRule)cfgRuleBtn.disabled=true
     const gOps=canEdit?row(
      cfgRuleBtn,
      btn('改名|Rename|名前変更',()=>{
       if(signal?.aborted)return
       const rnIn=input('name','text',gname)
       const rd=trackModal(modal('重命名存储用户组|Rename storage group|グループ名を変更',h('strong','wrap',`${gname} (${gid})`),topErrorForm(save,async v=>{
        if(signal?.aborted)return
        await patch('/admin/groups/'+id(gid),{name:validateGroupNameInput(String(v.name||''))})
        if(signal?.aborted)return
        rd.close()
        toast(t('已重命名存储用户组|Storage group renamed|グループ名を変更しました'))
        await afterMutate()
       },field('新名称|New name|新しい名前',rnIn,true))))
      },'outline'),
      btn('删除用户组|Delete group|グループを削除',()=>ask(
       '删除存储用户组|Delete storage group|グループを削除',
       `${gname}（${hasMembersArr?`${mems.length} ${t('名成员|member(s)|人のメンバー')}`:t('成员数未知|member count unknown|メンバー数不明')}）— `+t('删除后该组及组规则将移除，组内成员将自动回到全站默认（个人直接指定的存储池规则保持不变），不影响已有文件。|Deleting removes this group and its group rule; members automatically fall back to site default (direct per-user rules remain unchanged) and existing files are unaffected.|削除するとグループとグループルールが削除され、メンバーは自動的にサイト既定へ戻ります（個別ユーザー指定と既存ファイルは維持されます）。'),
       async()=>{
        if(signal?.aborted)return
        await del('/admin/groups/'+id(gid))
        if(signal?.aborted)return
        toast(t('已删除存储用户组|Storage group deleted|グループを削除しました'))
        await afterMutate()
       }
      ),'danger')
     ):null
     const gFallbackMsg=invalidGroupRule?'':tierWeightFallbackText(gPoolIds,poolsList,false)
     const gRuleEl=h('p',invalidGroupRule?'error snapAlert wrap':'muted wrap',`${t('组存储规则|Group pool rule|グループルール')}：${gRuleText}`)
     if(invalidGroupRule)gRuleEl.setAttribute('role','alert')
     groupsBody.append(card(
      row(h('strong','wrap',gname),gRuleBadge,h('span','stateTag poolTag',hasMembersArr?`${mems.length} ${t('人|member(s)|人')}`:t(unknownCap))),
      gRuleEl,
      gFallbackMsg&&h('p','envNotice wrap',gFallbackMsg),
      memRow,
      gOps
     ))
    }
   }
   const groupsCard=card(
    h('h3','',t('存储用户组|Storage user groups|保存先ユーザーグループ')),
    hint(poolGroupHintText),
    groupsBody
   )

   // 3. Per-user explicit rules overview
   const userRulesCard=card(
    h('h3','',t('单用户存储池指定|Per-user pool overrides|個別ユーザー指定')),
    hint('单用户指定优先级高于用户组指定与全站默认；可在「用户与配额」中编辑任意用户的所属组与个人存储池规则。|Per-user rules take precedence over group rules and site default. Edit any user’s group or personal pool rule in Users and quotas.|個別ユーザー指定はグループ指定やサイト既定より優先されます。「ユーザーと容量」から任意のユーザーを編集できます。'),
    ...(userRules.length
     ?userRules.map(ur=>{
      const validUrIds=Array.isArray(ur.poolIds)
      const urIds:string[]=validUrIds?ur.poolIds.map(String):[]
      const urNames=Array.isArray(ur.poolNames)?ur.poolNames:(validUrIds?urIds.map(pid=>poolNameMap[pid]||pid):null)
      const urFallbackMsg=validUrIds?tierWeightFallbackText(urIds,poolsList,false):''
      const urTitle=ur.displayName&&ur.username&&ur.displayName!==ur.username?`${String(ur.displayName)} (@${String(ur.username)})`:String(ur.displayName||ur.username||ur.id)
      return card(
       row(
        h('strong','wrap',urTitle),
        h('span','stateTag poolTag',poolRuleSourceLabel('user')),
        ur.groupName&&h('span','stateTag unknown poolTag',`${t('已覆盖所属组|Overrides group|上書き中のグループ')}：${String(ur.groupName)}`),
        validUrIds
         ?h('span','stateTag poolTag',formatPoolNamesOrAll(urNames,false))
         :h('span','stateTag bad poolTag','! '+t('规则字段异常|Invalid rule data|ルール異常')),
        validUrIds&&h('span',ur.allowOverflow===true?'stateTag warn poolTag':'stateTag unknown poolTag',ur.allowOverflow===true?t('允许溢出|Overflow on|オーバーフロー可'):t('不溢出（默认）|No overflow|オーバーフローなし'))
       ),
       urFallbackMsg&&h('p','envNotice wrap',urFallbackMsg),
       canEdit&&validUrIds&&row(
        btn('清除个人指定|Clear user override|個別指定を解除',()=>ask(
         '清除个人存储池指定|Clear per-user pool rule|個別指定を解除',
         `${urTitle} — `+t('清除后将恢复继承所属用户组规则或全站默认（仅影响新上传）。|Clearing restores inheritance from the user’s group or site default (new uploads only).|解除すると所属グループまたはサイト既定を継承します（新規アップロードのみ適用）。'),
         async()=>{
          if(signal?.aborted)return
          await api('/admin/pool-rules/user/'+id(String(ur.id)),'PUT',{poolIds:[],allowOverflow:false})
          if(signal?.aborted)return
          toast(t('已清除该用户的个人存储池指定|Cleared per-user pool override|個別指定を解除しました'))
          await afterMutate()
         }
        ),'outline')
       )
      )
     })
     :[hint('当前没有单独指定存储池的用户（全部用户正按所属用户组或全站默认落盘）。|No users have direct pool overrides (all users follow their group or site default).|個別指定されているユーザーはいません（グループまたはサイト既定に従います）。')])
   )

   return [introCard,siteCard,groupsCard,userRulesCard]
  },reqSignal)
 }
 reload()
 return host
}
function openPoolRulesModal(signal?:AbortSignal,onChanged?:()=>unknown){
 if(signal?.aborted)return null
 const ctrl=new AbortController()
 let d:HTMLDialogElement|null=null
 const onParentAbort=()=>{ctrl.abort();if(d?.open)d.close()}
 signal?.addEventListener('abort',onParentAbort,{once:true})
 d=modal('存储用户组与分配规则|Storage groups & pool rules|保存先グループと割り当てルール',poolRulesAndGroupsCard(ctrl.signal,{onChanged}))
 d.addEventListener('close',()=>{signal?.removeEventListener('abort',onParentAbort);ctrl.abort()},{once:true})
 d.append(row(btn(closeText,()=>d?.close(),'end outline')))
 return d
}
function openIssueResetLinkModal(r:Data,item:string,onDone:()=>unknown,signal?:AbortSignal){
 if(signal?.aborted)return
 const targetUid=String(r.id||'')
 if(r.hasPassword===false&&!String(r.email||'').trim()){
  let warnDlg:HTMLDialogElement|null=null
  warnDlg=modal('无法签发重置链接|Cannot issue reset link|リセットリンクを発行できません',
   userIdentityBar(r),
   h('p','envNotice wrap',t('该账号尚未设置密码且未填写邮箱。按账号邮箱规则，请先点击「编辑」为该用户填写邮箱（标记为未验证），再签发一次性重置链接。|This account has neither a password nor an email address. Edit the user to add an email first (marked unverified), then issue a one-time reset link.|このアカウントにはパスワードもメールアドレスも設定されていません。先に「編集」からメールアドレスを追加してからリセットリンクを発行してください。')),
   row(btn(closeText,()=>warnDlg?.close(),'primary'))
  )
  const onWarnAbort=()=>{if(warnDlg?.open)warnDlg.close()}
  signal?.addEventListener('abort',onWarnAbort,{once:true})
  warnDlg.addEventListener('close',()=>{signal?.removeEventListener('abort',onWarnAbort)},{once:true})
  return
 }
 const reasonEl=h('textarea')
 reasonEl.name='reason'
 reasonEl.rows=3
 reasonEl.required=true
 reasonEl.placeholder=t('例如：用户遗忘密码并核实身份后协助重设|e.g., User forgot password after identity verification|例：本人確認後のパスワード再設定支援')
 const canEmail=Boolean(r.verified&&r.email&&smtpEnabled())
 const sendEmailEl=canEmail?input('sendEmail','checkbox',false):null
 const unbindHost=div()
 let unbindSel:HTMLSelectElement|null=null
 let d:HTMLDialogElement|null=null
 d=modal('签发密码重置链接|Issue password reset link|パスワードリセットリンクを発行',
  userIdentityBar(r),
  hint('签发一次性重置链接（15 分钟有效）；同一用户此前未使用的重置链接将立即失效，重置完成后会注销其全部设备会话并记入审计日志。|Issues a one-time reset link valid for 15 minutes. Any previous unused link for this user is invalidated; completing the reset signs out all devices and writes an audit record.|15分間有効な1回限りのリセットリンクを発行します。未使用の旧リンクは無効となり、再設定完了後に全端末がログアウトされ監査ログに記録されます。'),
  topErrorForm('签发重置链接|Issue reset link|リンクを発行',async v=>{
   const reason=String(v.reason||'').trim()
   if(!reason)throw Error(t('请填写签发原因|Please provide a reason|発行理由を入力してください'))
   if([...reason].length>200)throw Error(t('签发原因不能超过 200 个字符|Reason cannot exceed 200 characters|発行理由は200文字以内で入力してください'))
   const payload:Data={reason}
   if(sendEmailEl?.checked)payload.sendEmail=true
   if(unbindSel?.value)payload.unbindProvider=unbindSel.value
   const res=await post(item+'/reset',payload) as Data
   d?.close()
   await onDone()
   if(res?.url){
    const linkURL=localURL(res.url)
    let out:HTMLDialogElement|null=null
    const copyResetBtn:HTMLButtonElement=btn('复制|Copy|コピー',()=>copyStrict(linkURL,'已复制重置链接|Reset link copied|リセットリンクをコピーしました',false,()=>{if(out?.open&&copyResetBtn.isConnected)copyResetBtn.focus({preventScroll:true})}),'primary')
    out=modal('密码重置链接已签发|Password reset link issued|パスワードリセットリンクを発行しました',
     userIdentityBar(r),
     hint(res.emailed
      ?'该链接已同步发送至用户已验证邮箱，15 分钟内一次性有效；您也可以复制下方链接备用。|This link was sent to the user’s verified email and is valid once for 15 minutes. You can also copy it below.|このリンクは確認済みメールへ送信されました（15分間・1回限り有効）。下からコピーもできます。'
      :'该链接 15 分钟内一次性有效，请通过安全渠道交付给用户。|This link is valid once for 15 minutes. Deliver it to the user via a trusted channel.|このリンクは15分間・1回限り有効です。安全な経路でユーザーにお渡しください。'),
     res.unboundProvider?h('p','envNotice wrap',`${t('已同时解绑第三方身份|Also unlinked third-party identity|同時に解除した外部連携')}：${String(res.unboundProvider)}`):null,
     h('code','wrap qrUrlText',linkURL),
     row(copyResetBtn,btn(closeText,()=>out?.close(),'outline'))
    )
   }
  },
   field('签发原因（必填，≤200 字）|Reason (required, ≤200 chars)|発行理由（必須・200文字以内）',reasonEl,true),
   sendEmailEl&&field('同时发送到用户已验证邮箱|Also send to user’s verified email|確認済みメールへも送信',sendEmailEl),
   unbindHost
  )
 )
 const dlgCtrl=new AbortController()
 const onParentAbort=()=>{dlgCtrl.abort();if(d?.open)d.close()}
 signal?.addEventListener('abort',onParentAbort,{once:true})
 d.addEventListener('close',()=>{signal?.removeEventListener('abort',onParentAbort);dlgCtrl.abort()},{once:true})
 void api(item,'GET',undefined,dlgCtrl.signal).then(detail=>{
  if(dlgCtrl.signal.aborted||signal?.aborted||!d?.open||!unbindHost.isConnected)return
  if(!detail||typeof detail!=='object'||Array.isArray(detail)||(detail.id!=null&&String(detail.id)!==targetUid))return
  const idents:Data[]=Array.isArray(detail.identities)?detail.identities:[]
  if(!idents.length)return
  unbindSel=h('select')
  unbindSel.name='unbindProvider'
  unbindSel.add(new Option(t('不解绑第三方身份|Keep linked identities|外部連携を解除しない'),''))
  for(const x of idents){
   const prov=String(x.provider||'')
   if(prov)unbindSel.add(new Option(prov,prov))
  }
  unbindHost.replaceChildren(field('同时解绑已丢失的第三方身份（可选）|Also unlink a lost third-party identity (optional)|紛失した外部連携を同時に解除（任意）',unbindSel))
 }).catch(()=>{})
}
function editUser(u?:Data,onDone?:(createdId?:string)=>unknown,signal?:AbortSignal){
 if(signal?.aborted)return
 const targetUid=u?String(u.id||''):''
 const path='/admin/users'+(u?'/'+id(targetUid):'')
 const doneAction=async(createdId?:string)=>{if(onDone)await onDone(createdId);else await refresh()}
 const dlgCtrl=new AbortController()
 const quotaCtrl=createByteControl({
  label:labels.quota,
  initialBytes:u?Number(u.quota??0):null,
  allowEmpty:!u,
  defaultUnit:'GiB',
  emptyHint:'留空将按站点默认配额创建；填写 0 表示 0 B（禁止新写入）|Leave blank to use site default quota; enter 0 for 0 B (no upload allowance)|空欄はサイト既定容量を適用、0 は 0 B（書き込み不可）',
  zeroHint:'配额为 0 B 时用户仅可浏览/删除，不能上传新文件|At 0 B quota the user can browse/delete only and cannot upload|0 B の場合、閲覧・削除のみで新規アップロードはできません'
 })
 const dnInput=input('displayName','text',u?.displayName||'')
 dnInput.placeholder=t(u?'1–40 字符|1–40 chars|1〜40文字':'选填（1–40 字符，留空使用用户名）|Optional (1–40 chars; defaults to username)|任意（1〜40文字・空欄はユーザー名）')
 const d:HTMLDialogElement=modal(u?edit:add,u&&userIdentityBar(u),!u&&hint('管理员不会设置用户密码；创建后将自动签发一次性「设置密码」链接（24 小时有效），请复制并通过安全渠道发给用户。|Administrators do not set user passwords. Creating an account issues a one-time 24-hour password setup link to copy and share securely.|管理者はパスワードを設定しません。作成後に24時間有効な1回限りのパスワード設定リンクが発行されます。'),topErrorForm(save,async v=>{
  const q=quotaCtrl.read()
  if(u){
   if(q.changed&&q.value!==null&&q.value!==Number(u.quota??0))v.quota=q.value
   if(v.status===u.status)delete v.status
   else v.expectedStatus=u.status
   const rawDn=String(v.displayName||'')
   const prevDn=String(u.displayName||'').trim()
   if(rawDn.trim()===prevDn){
    delete v.displayName
   }else{
    const dn=validateDisplayNameInput(rawDn,false)
    if(dn.error)throw Error(dn.error)
    v.displayName=dn.value
   }
   const nextEmail=String(v.email||'').trim().toLowerCase()
   const prevEmail=String(u.email||'').trim().toLowerCase()
   if(!nextEmail||nextEmail===prevEmail)delete v.email
   else v.email=nextEmail
   if(!Object.keys(v).length){d.close();return}
   await patch(path,v)
   d.close();await doneAction()
  }else{
   if(q.value!==null)v.quota=q.value
   if(!String(v.username||'').trim())delete v.username
   const dn=validateDisplayNameInput(String(v.displayName||''),true)
   if(dn.error)throw Error(dn.error)
   if(dn.value)v.displayName=dn.value
   else delete v.displayName
   const created=await post(path,v) as Data
   const createdId=created?.id?String(created.id):undefined
   d.close();await doneAction(createdId)
   if(created?.setupUrl){
    const setupLink=localURL(created.setupUrl)
    let out:HTMLDialogElement
    const copySetupBtn:HTMLButtonElement=btn('复制|Copy|コピー',()=>copyStrict(setupLink,'已复制设置密码链接|Setup link copied|設定リンクをコピーしました',false,()=>{if(out.open&&copySetupBtn.isConnected)copySetupBtn.focus({preventScroll:true})}),'primary')
    out=modal('账号已创建 · 设置密码链接|Account created · Password setup link|アカウント作成完了・パスワード設定リンク',
     userIdentityBar(created),
     hint('该链接 24 小时内一次性有效；用户打开设置密码后即可使用邮箱和密码登录。|Valid once for 24 hours. After setting a password, the user can sign in with their email and password.|このリンクは24時間・1回限り有効です。パスワード設定後、メールアドレスとパスワードでログインできます。'),
     h('code','wrap qrUrlText',setupLink),
     row(copySetupBtn,btn(closeText,()=>out.close(),'outline'))
    )
   }
  }
 },itemField('email','email',u?.email||'',!u),u&&hint('修改他人邮箱须通过 10 分钟内近期验证；新邮箱将标记为未验证，原已验证邮箱会收到安全通知；留空或不变则不修改。|Changing a user’s email requires recent authentication; the new email is marked unverified and any previous verified email is notified. Leave unchanged to keep the current email.|他ユーザーのメール変更には直近の本人確認が必要です。新しいメールは未確認となり、旧確認済みメールへ通知されます。'),!u&&itemField('username','text','',false),field(labels.displayName,dnInput,Boolean(u)),quotaCtrl.el,u&&field(labels.status,select('status',{active:'正常|Active|有効',pending:'待审核|Pending|承認待ち',disabled:'已停用|Disabled|無効'},u.status)),!u&&root()&&field(labels.role,select('role',{user:roles.user,admin:roles.admin}))))
 const onParentAbort=()=>{dlgCtrl.abort();if(d.open)d.close()}
 signal?.addEventListener('abort',onParentAbort,{once:true})
 d.addEventListener('close',()=>{signal?.removeEventListener('abort',onParentAbort);dlgCtrl.abort()},{once:true})
 if(u&&root()){
  const targetLabel=u.displayName&&u.username&&u.displayName!==u.username?`${String(u.displayName)} (@${String(u.username)})`:String(u.displayName||u.username||targetUid)
  d.append(topErrorForm(save,async v=>{await patch(path,v);if(!dlgCtrl.signal.aborted){d.close();await doneAction()}},field(labels.role,select('role',roles,u.role))))
  const poolHost=div();d.append(poolHost)
  void load(poolHost,async()=>{
   const [rulesData,groupsData]=await Promise.all([
    api('/admin/pool-rules','GET',undefined,dlgCtrl.signal),
    api('/admin/groups','GET',undefined,dlgCtrl.signal)
   ])
   if(dlgCtrl.signal.aborted||!d.open)return []
   const validRules=Boolean(
    rulesData&&typeof rulesData==='object'
    &&Array.isArray(rulesData.pools)
    &&rulesData.site&&typeof rulesData.site==='object'&&Array.isArray(rulesData.site.poolIds)
    &&Array.isArray(rulesData.users)
   )
   const validGroups=Boolean(
    groupsData&&typeof groupsData==='object'&&Array.isArray(groupsData.items)
    &&groupsData.items.every((g:unknown)=>Boolean(g&&typeof g==='object'&&Array.isArray((g as Data).members)))
   )
   if(!validRules||!validGroups){
    throw Error(t('存储用户组或分配规则返回格式异常，已禁用保存以防误提交默认值；请重试加载。|Invalid storage groups or pool rules response; saving is blocked to prevent submitting defaults. Please retry.|保存先グループまたはルールの応答形式が不正なため保存を停止しました。再試行してください。'))
   }
   const poolsList:Data[]=rulesData.pools
   const groupsList:Data[]=groupsData.items
   const poolNameMap=Object.fromEntries(poolsList.map(p=>[String(p.id||''),String(p.name||p.id||'')]))
   const siteRule=rulesData.site as Data
   const sitePoolIds:string[]=siteRule.poolIds.map(String)
   const sitePoolNames:string[]=Array.isArray(siteRule.poolNames)?siteRule.poolNames.map(String):sitePoolIds.map(pid=>poolNameMap[pid]||pid)
   const siteHasRemote=Boolean(rulesData.siteHasRemote===true)
   const freshGroup=groupsList.find(g=>Array.isArray(g.members)&&g.members.some((m:Data)=>String(m?.id||'')===targetUid))||null
   if(freshGroup&&!hasValidGroupRuleField(freshGroup)){
    throw Error(t('所属用户组的存储规则字段异常或缺失，已禁用保存以防误提交默认值；请重试。|Missing or invalid rule data on the user’s storage group; saving is blocked to prevent submitting defaults. Please retry.|所属グループのルールデータが欠落または不正なため保存を停止しました。再試行してください。'))
   }
   const freshUserRule=(rulesData.users as Data[]).find(ur=>String(ur?.id||'')===targetUid)||null
   if(freshUserRule&&!Array.isArray(freshUserRule.poolIds)){
    throw Error(t('该用户的存储规则字段异常，已禁用保存以防误提交默认值；请重试。|Invalid user pool rule data; saving is blocked to prevent submitting defaults. Please retry.|このユーザーの保存先ルールデータが不正なため保存を停止しました。再試行してください。'))
   }
   const initGroupId=freshGroup?String(freshGroup.id||''):''
   const initGroupName=freshGroup?String(freshGroup.name||initGroupId):''
   const initDirect:string[]=freshUserRule?freshUserRule.poolIds.map(String):[]
   const initDirectOverflow=freshUserRule?.allowOverflow===true
   const groupById=new Map<string,Data>()
   for(const g of groupsList)groupById.set(String(g.id||''),g)
   const resolveRuleFor=(gid:string,directIds:string[],directOv:boolean):{rule:Data;groupName:string}=>{
    const grp=gid?groupById.get(gid)||null:null
    const gname=grp?String(grp.name||gid):''
    if(directIds.length>0){
     return {
      rule:{source:'user',poolIds:directIds,poolNames:directIds.map(pid=>poolNameMap[pid]||pid),allowOverflow:directOv},
      groupName:gname
     }
    }
    if(grp&&!hasValidGroupRuleField(grp)){
     return {rule:{source:'unknown'},groupName:gname}
    }
    const gRule=grp?.rule&&typeof grp.rule==='object'&&Array.isArray((grp.rule as Data).poolIds)?(grp.rule as Data):null
    const gIds:string[]=gRule?gRule.poolIds.map(String):[]
    if(gIds.length>0){
     return {
      rule:{source:'group',poolIds:gIds,poolNames:gIds.map(pid=>poolNameMap[pid]||pid),allowOverflow:gRule?.allowOverflow===true},
      groupName:gname
     }
    }
    return {
     rule:{source:'site',poolIds:sitePoolIds,poolNames:sitePoolNames,allowOverflow:false},
     groupName:gname
    }
   }
   const initialResolved=resolveRuleFor(initGroupId,initDirect,initDirectOverflow)
   const groupSel=h('select');groupSel.name='groupId'
   groupSel.add(new Option(t('无用户组（未单独指定时继承全站默认）|No group (inherits site default if no personal rule)|グループなし（個別指定なしならサイト既定）'),''))
   for(const g of groupsList)groupSel.add(new Option(String(g.name||g.id),String(g.id)))
   groupSel.value=initGroupId
   const picker=buildPoolCheckboxes(poolsList,initDirect,false)
   const ovCb=input('userPoolOverflow','checkbox',initDirectOverflow)
   const ovWarn=h('p','envNotice wrap',t(poolOverflowRemoteWarn))
   const uWeightNotice=h('p','envNotice wrap')
   const previewLine=h('p','envNotice wrap')
   const syncOv=()=>{
    const pickedIds=picker.getSelected()
    const hasPicked=pickedIds.length>0
    ovCb.disabled=!hasPicked
    if(!hasPicked)ovCb.checked=false
    ovWarn.hidden=!(siteHasRemote&&ovCb.checked&&hasPicked)
    const wmsg=tierWeightFallbackText(pickedIds,poolsList,false)
    uWeightNotice.textContent=wmsg
    uWeightNotice.hidden=!wmsg
    const changed=groupSel.value!==initGroupId||!samePoolIdSet(pickedIds,initDirect)||(hasPicked&&ovCb.checked)!==initDirectOverflow
    if(changed){
     const nextEff=resolveRuleFor(groupSel.value,pickedIds,hasPicked&&ovCb.checked)
     previewLine.textContent=`${t('保存后将生效（草稿）|Preview after save (draft)|保存後の適用予定（下書き）')}：${formatPoolRuleSummary(nextEff.rule,nextEff.groupName)}`
     previewLine.hidden=false
    }else{
     previewLine.textContent=''
     previewLine.hidden=true
    }
   }
   groupSel.onchange=syncOv
   for(const cb of picker.inputs)cb.onchange=syncOv
   ovCb.onchange=syncOv
   syncOv()
   const prErr=h('div','error formErrorTop');prErr.role='alert'
   let savingPool=false
   let savePoolBtn:HTMLButtonElement|null=null
   let clearPoolBtn:HTMLButtonElement|null=null
   const setPoolBusy=(b:boolean)=>{
    savingPool=b
    if(savePoolBtn)savePoolBtn.disabled=b||picker.missingIds.length>0
    if(clearPoolBtn)clearPoolBtn.disabled=b
   }
   savePoolBtn=btn('保存存储分配|Save storage assignment|保存先設定を保存',async()=>{
    if(savingPool||dlgCtrl.signal.aborted||!d.open)return
    if(picker.missingIds.length>0){
     prErr.textContent=t('存在未识别的存储池编号，请关闭并刷新后再试。|Unrecognized pool IDs present; close and refresh before saving.|未認識のプールIDがあるため、閉じて更新してから保存してください。')
     prErr.scrollIntoView({block:'nearest'})
     return
    }
    prErr.textContent=''
    setPoolBusy(true)
    try{
     const ids=picker.getSelected()
     await patch(path,{groupId:groupSel.value,poolRule:{poolIds:ids,allowOverflow:ids.length>0&&ovCb.checked}})
     if(dlgCtrl.signal.aborted)return
     toast(t('已保存用户组与存储池分配（仅影响新上传）|Saved storage group and pool assignment (new uploads only)|グループと保存先設定を保存しました（新規アップロードのみ適用）'))
     d.close();await doneAction()
    }catch(e){if(!dlgCtrl.signal.aborted){prErr.textContent=message(e);prErr.scrollIntoView({block:'nearest'})}}
    finally{setPoolBusy(false)}
   },'primary')
   if(picker.missingIds.length>0)savePoolBtn.disabled=true
   clearPoolBtn=initDirect.length>0?btn('清除个人指定|Clear personal override|個別指定を解除',async()=>{
    if(savingPool||dlgCtrl.signal.aborted||!d.open)return
    prErr.textContent=''
    setPoolBusy(true)
    try{
     await patch(path,{groupId:groupSel.value,poolRule:null})
     if(dlgCtrl.signal.aborted)return
     toast(t('已清除个人存储池指定，恢复继承用户组或全站默认|Cleared personal pool override; restored inheritance|個別指定を解除し継承へ戻しました'))
     d.close();await doneAction()
    }catch(e){if(!dlgCtrl.signal.aborted){prErr.textContent=message(e);prErr.scrollIntoView({block:'nearest'})}}
    finally{setPoolBusy(false)}
   },'outline'):null
   return [card(
    h('strong','wrap',`${t('用户组与存储位置（仅超级管理员）|Storage group & pool assignment (superadmin only)|保存先グループと割り当て（最高管理者のみ）')} · ${targetLabel}`),
    prErr,
    h('p','muted wrap',formatPoolRuleSummary(initialResolved.rule,initGroupName)),
    previewLine,
    h('p','muted wrap',`${t('各池占用|Usage by pool|プール別使用量')}：${formatPoolUsageList(u.poolUsage)}`),
    hint(poolGroupHintText),
    field('所属存储用户组（每人最多 1 组）|Storage group (max 1 per user)|所属保存先グループ（最大1つ）',groupSel),
    h('small','muted',t('个人指定存储池（留空则继承所属用户组规则或全站默认）|Direct user pools (leave unchecked to inherit group or site default)|個別指定プール（未選択でグループ・サイト既定を継承）')),
    picker.el,
    uWeightNotice,
    field('个人指定池写不下或不可用时改用全站默认（显式溢出）|Fall back to site default if personal pools cannot accept writes (explicit overflow)|個別指定プールへ書き込めない場合はサイト既定へフォールバック（明示的オーバーフロー）',ovCb),
    ovWarn,
    hint(poolRuleNewOnlyText),
    row(savePoolBtn,clearPoolBtn)
   )]
  },dlgCtrl.signal)

  const ov=(u.linkPolicyOverride&&typeof u.linkPolicyOverride==='object'?u.linkPolicyOverride:{}) as Data
  const eff=(u.effectiveLinkPolicy&&typeof u.effectiveLinkPolicy==='object'?u.effectiveLinkPolicy:null) as Data|null
  const initCreate=ov.allowCreate===true?'allow':ov.allowCreate===false?'deny':'inherit'
  const createEl=select('userLinkAllowCreate',{
   inherit:'继承全站设置|Inherit site setting|サイト既定を継承',
   allow:'允许创建分享链接|Allow creating share links|共有リンク作成を許可',
   deny:'禁止创建分享链接|Disallow creating share links|共有リンク作成を禁止'
  },initCreate)
  const maxEl=input('userLinkMaxDays','number',ov.maxDays!=null?Number(ov.maxDays):'')
  maxEl.min='1';maxEl.max='3650'
  maxEl.placeholder=t('留空继承角色或全站规则|Blank = inherit role/site|空欄＝権限別・サイト既定を継承')
  maxEl.addEventListener('input',()=>{if(maxEl.getAttribute('aria-invalid')==='true')maxEl.removeAttribute('aria-invalid')})
  const initPerm=ov.allowPermanent===true?'allow':ov.allowPermanent===false?'deny':'inherit'
  const permEl=select('userLinkAllowPermanent',{
   inherit:'继承角色或全站规则|Inherit role or site rule|権限別またはサイト既定を継承',
   allow:'允许永久链接|Allow permanent links|無期限リンクを許可',
   deny:'禁止永久链接|Disallow permanent links|無期限リンクを禁止'
  },initPerm)
  const shortenUserCb=input('userLinkShorten','checkbox',false)
  const lpErr=h('div','error formErrorTop');lpErr.role='alert'
  const lpCard=card(
   h('strong','',t('单用户分享例外（仅超级管理员）|Per-user share exception (superadmin only)|個別ユーザー共有例外（最高管理者のみ）')),
   lpErr,
   hint('新建分享开关按「单用户例外 > 全站设置」生效（关闭仅阻止新建公开链接，不自动失效已有链接，也不影响站内文件夹共享）；有效期与永久链接按「单用户例外 > 角色例外 > 全站规则」逐项独立生效，留空或选「继承」即跟随上级规则。|Link creation follows per-user > site (disabling blocks new public links only; existing links and in-site folder sharing are unaffected). Lifetime and permanent rules follow per-user > role > site independently; blank or Inherit follows the parent rule.|新規作成許可は「個別例外 > サイト既定」（オフにしても既存リンクやフォルダ共有には影響しません）、有効期限・無期限は「個別例外 > 権限別 > サイト既定」で項目ごとに適用されます。'),
   eff?hint(formatEffectiveLinkPolicySummary(eff)):null,
   field('新建公开分享链接权限|Create public share links|公開共有リンクの作成許可',createEl),
   field('个人最长有效天数（1–3650，留空继承）|Per-user max lifetime (days, 1–3650; blank = inherit)|個別最大日数（1〜3650・空欄で継承）',maxEl),
   field('个人永久链接规则|Per-user permanent link rule|個別無期限リンクルール',permEl),
   field('收紧时同时缩短该用户超出新上限的存量有效链接（并通知本人）|When tightening, shorten this user’s active links exceeding the new limit (notifies user)|厳格化時にこのユーザーの既存有効リンクも短縮する（本人へ通知）',shortenUserCb),
   row(
    btn('保存分享例外|Save share exception|共有例外を保存',async()=>{
     lpErr.textContent=''
     maxEl.removeAttribute('aria-invalid')
     const nextOv:Data={}
     if(createEl.value==='allow')nextOv.allowCreate=true
     else if(createEl.value==='deny')nextOv.allowCreate=false
     const rawMax=maxEl.value.trim()
     if(rawMax!==''){
      const n=Number(rawMax)
      if(!Number.isSafeInteger(n)||n<1||n>3650){
       maxEl.setAttribute('aria-invalid','true')
       lpErr.textContent=t('个人最长有效天数须为 1 至 3650 之间的整数。|Per-user max lifetime must be an integer between 1 and 3650.|個別最大日数は 1〜3650 の整数で指定してください。')
       lpErr.scrollIntoView({block:'nearest'})
       maxEl.focus({preventScroll:true})
       return
      }
      nextOv.maxDays=n
     }
     if(permEl.value==='allow')nextOv.allowPermanent=true
     else if(permEl.value==='deny')nextOv.allowPermanent=false
     try{
      const res=await patch(path,{linkPolicy:nextOv,...(shortenUserCb.checked?{shortenExisting:true}:{})})
      const sc=Number(res?.shortenedCount||0)
      toast(sc>0
       ?`${t('已保存单用户分享例外，并缩短存量链接|Saved per-user share exception; shortened active links|個別共有例外を保存し既存リンクを短縮しました')}：${sc}`
       :t('已保存单用户分享例外|Saved per-user share exception|個別共有例外を保存しました'))
      d.close();await doneAction()
     }catch(e){lpErr.textContent=message(e)}
    },'primary'),
    btn('恢复继承|Restore inherit|継承に戻す',()=>ask(
     '恢复继承分享规则|Restore inherited share policy|共有ルールを継承に戻す',
     `${String(u.username||u.id)} — `+t('清除该用户的个人分享例外，恢复继承角色例外与全站规则。|Clears this user’s per-user share exception and restores inheritance from role and site rules.|このユーザーの個別例外を解除し、権限別・サイト既定の継承へ戻します。'),
     async()=>{
      await patch(path,{linkPolicy:null})
      toast(t('已恢复继承角色与全站分享规则|Restored inherited share policy|継承ルールへ戻しました'))
      d.close();await doneAction()
     }
    ),'outline')
   )
  )
  d.append(lpCard)
 }
}
function usersPanel(signal?:AbortSignal){
 const viewerId=state.user?.id||''
 if(activeAdminViewerId!==viewerId){activeAdminViewerId=viewerId;activeAdminUserId=''}
 const box=div(),table=div(),pager=h('div','row pager')
 const live=h('span','srOnly');live.setAttribute('aria-live','polite');live.setAttribute('aria-atomic','true')
 const announce=(text:string)=>{live.textContent='';queueMicrotask(()=>{live.textContent=text})}
 const chosen=new Set<string>()
 const pageSize=20
 let q='',statusFilter='',roleFilter='',totpFilter='',usageFilter='',page=1,total=0,hasMore=false,pendingCount=0,pendingDeleteCount=0,reqGen=0,debounceTimer=0
 let reqCtrl:AbortController|null=null
 const rowCtrls=new Set<AbortController>()
 const abortRowCtrls=()=>{for(const c of rowCtrls)c.abort();rowCtrls.clear()}
 let openUserId=''
 let pendingFocus:{uid:string;action:string;markCurrent?:boolean}|null=null
 let pendingPagerFocus:'prev'|'next'|null=null

 const ops=row()
 const batchPermBase='批量协议权限|Batch permissions|権限の一括変更'
 const batchPermBtn=root()?btn(batchPermBase,()=>openPermissions([...chosen],{onDone:()=>fetchPage(false),signal}),'outline'):null
 const syncBatchPermBtn=()=>{
  if(!batchPermBtn)return
  batchPermBtn.textContent=chosen.size>0?`${t(batchPermBase)} (${chosen.size})`:t(batchPermBase)
 }
 if(batchPermBtn)ops.append(batchPermBtn)
 ops.append(btn('存储用户组与规则|Storage groups & rules|保存先グループとルール',()=>openPoolRulesModal(signal,()=>fetchPage(false)),'outline'))
 ops.append(btn(add,()=>editUser(undefined,createdId=>{if(createdId)scheduleRestoreFocus(createdId,'summary',true);return fetchPage(false)},signal),'primary'),link(adminPages.invites,'admin/invites','outline'))

 const switchFilter=(resetPage=true)=>{
  clearTimeout(debounceTimer)
  pendingFocus=null
  pendingPagerFocus=null
  if(resetPage)page=1
  updateTabStates()
  void fetchPage(true)
 }
 const tabAll=btn('全部|All|すべて',()=>{if(statusFilter!==''){statusFilter='';switchFilter(true)}},'outline')
 const tabPending=btn('待审核|Pending|承認待ち',()=>{if(statusFilter!=='pending'){statusFilter='pending';switchFilter(true)}},'outline')
 const tabActive=btn('正常|Active|有効',()=>{if(statusFilter!=='active'){statusFilter='active';switchFilter(true)}},'outline')
 const tabDisabled=btn('已停用|Disabled|無効',()=>{if(statusFilter!=='disabled'){statusFilter='disabled';switchFilter(true)}},'outline')
 const tabPendingDelete=btn('待删除|Pending deletion|削除待ち',()=>{if(statusFilter!=='pending_delete'){statusFilter='pending_delete';switchFilter(true)}},'outline')
 const roleSel=select('roleFilter',{'':'全部角色|All roles|すべての権限',user:roles.user,admin:roles.admin,superadmin:roles.superadmin},'')
 roleSel.setAttribute('aria-label',t('按角色筛选|Filter by role|権限で絞り込み'))
 roleSel.onchange=()=>{roleFilter=roleSel.value;switchFilter(true)}
 const totpSel=select('totpFilter',{'':'全部二次验证|All 2FA states|二段階認証：すべて',enabled:'已开启二次验证|2FA enabled|二段階認証あり',disabled:'未开启二次验证|2FA not enabled|二段階認証なし'},'')
 totpSel.setAttribute('aria-label',t('按二次验证状态筛选|Filter by two-step verification|二段階認証状態で絞り込み'))
 totpSel.onchange=()=>{totpFilter=totpSel.value;switchFilter(true)}
 const usageSel=select('usageFilter',{'':'全部空间使用率|All space usage|使用率：すべて',critical:'≥ 95%（警示）|≥ 95% (critical)|95% 以上（警告）',high:'≥ 80%（偏高）|≥ 80% (high)|80% 以上（高）',normal:'< 80%（正常）|< 80% (normal)|80% 未満（通常）',unlimited:'不限配额|Unlimited quota|無制限'},'')
 usageSel.setAttribute('aria-label',t('按空间使用率筛选|Filter by space usage|容量使用率で絞り込み'))
 usageSel.onchange=()=>{usageFilter=usageSel.value;switchFilter(true)}

 const searchInput=input('q','search','')
 searchInput.placeholder=t('按用户名、显示名称或邮箱搜索…|Search username, display name, or email…|ユーザー名・表示名・メールで検索…')
 searchInput.setAttribute('aria-label',t('搜索用户|Search users|ユーザーを検索'))
 const searchIme=trackIme(searchInput,signal)
 const runSearch=()=>{
  clearTimeout(debounceTimer)
  const next=searchInput.value.trim()
  if(Array.from(next).length>100){
   searchInput.setAttribute('aria-invalid','true')
   toast(t('搜索关键词不能超过 100 个字符|Search query cannot exceed 100 characters|検索キーワードは100文字以内で入力してください'),true)
   return
  }
  searchInput.removeAttribute('aria-invalid')
  pendingFocus=null
  pendingPagerFocus=null
  if(next!==q){q=next;page=1}
  void fetchPage(true)
 }
 searchInput.oninput=()=>{
  if(searchIme.guard())return
  clearTimeout(debounceTimer)
  debounceTimer=window.setTimeout(runSearch,260)
 }
 searchInput.addEventListener('compositionend',()=>{
  clearTimeout(debounceTimer)
  debounceTimer=window.setTimeout(runSearch,260)
 },{signal})
 const searchForm=h('form','row userSearchForm',searchInput,btn('搜索|Search|検索',runSearch,'outline'))
 searchForm.onsubmit=ev=>{ev.preventDefault();if(searchIme.guard())return;runSearch()}
 signal?.addEventListener('abort',()=>{clearTimeout(debounceTimer);reqGen++;reqCtrl?.abort();reqCtrl=null;abortRowCtrls()},{once:true})

 const tabsRow=h('div','row userTabs',tabAll,tabPending,tabActive,tabDisabled,tabPendingDelete)
 const filterRow=h('div','row userFilters',searchForm,roleSel,totpSel,usageSel)

 const updateTabStates=()=>{
  tabPending.textContent=pendingCount>0
   ?`${t('待审核|Pending|承認待ち')} (${pendingCount})`
   :t('待审核|Pending|承認待ち')
  tabPendingDelete.textContent=pendingDeleteCount>0
   ?`${t('待删除|Pending deletion|削除待ち')} (${pendingDeleteCount})`
   :t('待删除|Pending deletion|削除待ち')
  const pairs:Array<[HTMLButtonElement,string]>=[[tabAll,''],[tabPending,'pending'],[tabActive,'active'],[tabDisabled,'disabled'],[tabPendingDelete,'pending_delete']]
  for(const [b,val] of pairs){
   const on=statusFilter===val
   b.className=on?'primary':'outline'
   b.setAttribute('aria-pressed',String(on))
  }
 }

 const currentTagText=(viewing:boolean)=>'▸ '+t(viewing?'正在查看|Viewing|閲覧中':'当前项|Current item|現在の項目')
 const syncCurrentUser=()=>{
  for(const el of table.children){
   if(!(el instanceof HTMLElement)||!el.dataset.userId)continue
   const uid=el.dataset.userId
   const current=uid===activeAdminUserId
   const viewing=current&&uid===openUserId
   el.classList.toggle('current',current)
   const summary=el.querySelector<HTMLElement>('.userDetails > summary')
   if(summary){if(current)summary.setAttribute('aria-current','true');else summary.removeAttribute('aria-current')}
   const tag=el.querySelector<HTMLElement>('[data-current-tag]')
   if(tag){
    tag.hidden=!current
    tag.textContent=currentTagText(viewing)
   }
  }
 }
 const markCurrentUser=(uid:string)=>{
  if(openUserId&&openUserId!==uid){
   let targetCard:HTMLElement|null=null
   for(const el of table.children){
    if(el instanceof HTMLElement&&el.dataset.userId===uid){targetCard=el;break}
   }
   const scrollHost=box.closest<HTMLElement>('.scroll')
   const beforeTop=targetCard?targetCard.getBoundingClientRect().top:0
   for(const other of table.querySelectorAll<HTMLDetailsElement>('.userDetails[open]')){
    const ownerCard=other.closest<HTMLElement>('.userCard')
    if(ownerCard?.dataset.userId!==uid){other.dataset.autoClose='1';other.open=false}
   }
   if(scrollHost&&targetCard){
    const delta=targetCard.getBoundingClientRect().top-beforeTop
    if(Math.abs(delta)>1)scrollHost.scrollTop+=delta
   }
   openUserId=''
  }
  activeAdminUserId=uid
  syncCurrentUser()
 }
 const scheduleRestoreFocus=(uid:string,action='summary',markCurrent=false)=>{pendingFocus={uid,action,markCurrent}}
 const focusNeutralListControl=(preventScroll=true)=>{
  const fallback=tabsRow.querySelector<HTMLElement>('[aria-pressed="true"]')||searchInput
  fallback?.focus(preventScroll?{preventScroll:true}:undefined)
 }
 const restoreUserFocus=(uid:string,action='summary',preventScroll=true,announceMissing=false,markCurrent=false)=>{
  if(signal?.aborted)return
  const openDlg=document.querySelector<HTMLDialogElement>('dialog[open]')
  if(openDlg){
   openDlg.addEventListener('close',()=>{queueMicrotask(()=>{if(!signal?.aborted)restoreUserFocus(uid,action,preventScroll,announceMissing,markCurrent)})},{once:true})
   return
  }
  let matchedCard:HTMLElement|null=null
  for(const el of table.children){
   if(el instanceof HTMLElement&&el.dataset.userId===uid){matchedCard=el;break}
  }
  if(matchedCard){
   if(markCurrent)markCurrentUser(uid)
   const targetEl=matchedCard.querySelector<HTMLElement>(`[data-user-action="${action}"]:not(:disabled)`)
    ||matchedCard.querySelector<HTMLElement>('.userDetails > summary')
   targetEl?.focus(preventScroll?{preventScroll:true}:undefined)
   targetEl?.scrollIntoView({block:'nearest',inline:'nearest'})
   return
  }
  focusNeutralListControl(preventScroll)
  if(announceMissing){
   announce(t('原操作的用户已不在当前列表视图中，焦点已返回当前筛选标签。|The target user is no longer in the current list view; focus moved to the active filter tab.|対象ユーザーは現在の一覧に表示されていないため、現在の絞り込みタブへフォーカスを戻しました。'))
  }
 }

 const renderPager=()=>{
  const totalPages=Math.max(1,Math.ceil(total/pageSize))
  const prevBtn=btn('上一页|Previous|前のページ',()=>{if(page>1){clearTimeout(debounceTimer);pendingFocus=null;pendingPagerFocus='prev';page--;void fetchPage(true)}},'outline')
  prevBtn.dataset.pagerDir='prev'
  prevBtn.disabled=page<=1
  const nextBtn=btn('下一页|Next|次のページ',()=>{if(hasMore){clearTimeout(debounceTimer);pendingFocus=null;pendingPagerFocus='next';page++;void fetchPage(true)}},'outline')
  nextBtn.dataset.pagerDir='next'
  nextBtn.disabled=!hasMore
  const curLang=lang()
  const pageText=curLang==='en'
   ?`Page ${page} of ${totalPages} · ${total} ${total===1?'user':'users'}`
   :curLang==='ja'
    ?`${page} / ${totalPages} ページ · 合計 ${total} 人`
    :`第 ${page} / ${totalPages} 页 · 共 ${total} 人`
  const info=h('small','muted',pageText)
  pager.replaceChildren(prevBtn,info,nextBtn)
 }

 const reviewUser=(r:Data,decision:'approve'|'reject')=>{
  const uid=String(r.id)
  const isApprove=decision==='approve'
  const label=isApprove?'通过审核|Approve user|登録を承認':'拒绝申请|Reject user|申請を却下'
  const details=isApprove
   ?`${String(r.username)} — ${t('通过后账号状态将变为「正常」并允许登录，同时写入审计日志。|Approving activates the account for sign-in and writes an audit entry.|承認するとアカウントが「有効」になりログイン可能になります（監査ログに記録）。')}`
   :`${String(r.username)} — ${t('拒绝后账号状态将变为「已停用」并阻止登录，保留账号记录与审计日志。|Rejecting marks the account disabled (blocking sign-in) while keeping the record and audit log.|却下するとアカウントは「無効」となりログインできなくなります（記録と監査ログは保持）。')}`
  ask(label,details,async()=>{
   try{
    const updated=await post('/admin/users/'+id(uid)+'/'+decision)
    toast(isApprove
     ?`${t('审核已通过|User approved|承認しました')}：${String(updated.username||r.username)}（${statusName(String(updated.status||'active'))}）`
     :`${t('申请已拒绝|Registration rejected|却下しました')}：${String(updated.username||r.username)}（${statusName(String(updated.status||'disabled'))}）`)
    scheduleRestoreFocus(uid,decision)
    await fetchPage(false)
   }catch(e){
    if(e instanceof ApiError&&e.status===409){
     const curSt=e.data?.status?statusName(String(e.data.status)):t('已变化|changed|変更済み')
     toast(`${t('该用户状态已由其他操作变更，列表已自动刷新|User status was changed by another action; list refreshed|他の操作により状態が変更されたため一覧を更新しました')}（${curSt}）`,true)
     scheduleRestoreFocus(uid,decision)
     await fetchPage(false)
     return
    }
    throw e
   }
  })
 }

 const renderRows=(rows:Data[])=>{
  abortRowCtrls()
  updateTabStates()
  syncBatchPermBtn()
  renderPager()
  table.replaceChildren()
  if(!rows.length){
   openUserId=''
   table.append(card(hint(statusFilter==='pending'
    ?'当前没有待审核用户。|No pending users awaiting review.|承認待ちのユーザーはありません。'
    :statusFilter==='pending_delete'
    ?'当前没有待删除用户。|No users pending deletion.|削除待ちのユーザーはありません。'
    :empty)))
   return
  }
  if(openUserId&&!rows.some(r=>String(r.id)===openUserId))openUserId=''
  for(const r of rows){
   const item='/admin/users/'+id(r.id),bar=row(),uid=String(r.id)
   const canManage=state.user!.id!==r.id&&(root()||r.role==='user')
   const runOp=async(fn:Action,actionKey:string)=>{
    const res=await fn() as Data
    scheduleRestoreFocus(uid,actionKey)
    await fetchPage(false)
    if(res?.url){
     const linkUrl=localURL(res.url)
     const cpBtn:HTMLButtonElement=btn('复制|Copy|コピー',()=>copyStrict(linkUrl,'已复制一次性链接|One-time link copied|ワンタイムリンクをコピーしました',false,()=>{if(cpBtn.isConnected)cpBtn.focus({preventScroll:true})}),'primary')
     cpBtn.setAttribute('aria-label',`${t('复制|Copy|コピー')}：${String(r.username||r.id)}`)
     let linkDlg:HTMLDialogElement
     linkDlg=modal(adminPages.users,userIdentityBar(r),h('p','wrap',linkUrl),row(cpBtn,btn(closeText,()=>linkDlg.close(),'end outline')))
    }
   }
   const command=(name:string,op:string,fn:Action=()=>post(item+'/'+op),cls='',actionKey=op||'delete')=>{
    const b=btn(name,()=>{markCurrentUser(uid);ask(name,r.username||r.id,()=>runOp(fn,actionKey))},cls)
    b.dataset.userAction=actionKey
    b.setAttribute('aria-label',`${t(name)}：${String(r.username||r.id)}`)
    return b
   }
   const uname=String(r.username||r.id)
   const batchTag=root()?h('span','stateTag poolTag','✓ '+t('已选（批量）|Selected (batch)|一括選択中')):null
   if(batchTag)batchTag.hidden=!chosen.has(r.id)
   let cardRef:HTMLElement|null=null
   if(root()){
    const mark=input('selected','checkbox',chosen.has(r.id))
    mark.className='checkInput'
    mark.setAttribute('aria-label',`${t('批量选择用户|Select user for batch action|一括操作のためユーザーを選択')} ${uname}`)
    mark.onchange=()=>{
     if(mark.checked)chosen.add(r.id);else chosen.delete(r.id)
     if(batchTag)batchTag.hidden=!mark.checked
     cardRef?.classList.toggle('batchSelected',mark.checked)
     syncBatchPermBtn()
     announce(lang()==='en'
      ?`${uname} ${mark.checked?'selected':'deselected'} for batch permissions (${chosen.size} selected)`
      :lang()==='ja'
      ?`${uname} の一括選択を${mark.checked?'追加':'解除'}しました（計 ${chosen.size} 人選択中）`
      :`已${mark.checked?'批量勾选':'取消勾选'}用户 ${uname}（当前已选 ${chosen.size} 人）`)
    }
    const markBox=h('span','checkBox');markBox.setAttribute('aria-hidden','true')
    const markWrap=h('label','rowCheck inlineCheck',mark,markBox)
    markWrap.addEventListener('click',e=>e.stopPropagation())
    const permBtn=btn('协议权限|Permissions|権限',()=>{
     markCurrentUser(uid)
     return openPermissions([r.id],{subject:userIdentityBar(r),onDone:()=>{scheduleRestoreFocus(uid,'permissions');return fetchPage(false)},signal})
    })
    permBtn.dataset.userAction='permissions'
    permBtn.setAttribute('aria-label',`${t('协议权限|Permissions|権限')}：${uname}`)
    bar.append(markWrap,permBtn)
   }
   if(canManage&&r.status==='pending'){
    const approveBtn=btn('通过审核|Approve|承認',()=>{markCurrentUser(uid);reviewUser(r,'approve')},'primary')
    approveBtn.dataset.userAction='approve'
    approveBtn.setAttribute('aria-label',`${t('通过审核|Approve|承認')}：${uname}`)
    const rejectBtn=btn('拒绝申请|Reject|却下',()=>{markCurrentUser(uid);reviewUser(r,'reject')},'danger')
    rejectBtn.dataset.userAction='reject'
    rejectBtn.setAttribute('aria-label',`${t('拒绝申请|Reject|却下')}：${uname}`)
    bar.append(approveBtn,rejectBtn)
   }
   if(canManage){
    const editBtn=btn(edit,()=>{markCurrentUser(uid);editUser(r,()=>{scheduleRestoreFocus(uid,'edit');return fetchPage(false)},signal)},'outline')
    editBtn.dataset.userAction='edit'
    editBtn.setAttribute('aria-label',`${t(edit)}：${uname}`)
    const issueResetLink=()=>{
     markCurrentUser(uid)
     openIssueResetLinkModal(r,item,async()=>{
      scheduleRestoreFocus(uid,'reset')
      await fetchPage(false)
     },signal)
    }
    const resetLinkBtn=btn('密码重置链接|Reset link|リセットリンク',issueResetLink)
    resetLinkBtn.dataset.userAction='reset'
    resetLinkBtn.setAttribute('aria-label',`${t('密码重置链接|Reset link|リセットリンク')}：${uname}`)
    bar.append(
     editBtn,
     command('解锁|Unlock|ロック解除','unlock'),
     command('下线|Sign out|ログアウト','revoke'),
     resetLinkBtn
    )
    if(r.hasAvatar){
     const clearAvatarBtn=btn('清除头像|Clear avatar|アバターを削除',()=>{
      markCurrentUser(uid)
      confirmAssetAction({
       label:'清除头像|Clear avatar|アバターを削除',
       details:String(r.username||r.id),
       confirmCls:'danger',
       signal,
       action:async reqSignal=>{await api(item+'/avatar','DELETE',undefined,reqSignal)},
       onDone:async()=>{scheduleRestoreFocus(uid,'avatar');await fetchPage(false)},
       onVerify:async reqSignal=>{
        await api(item,'GET',undefined,reqSignal)
        if(reqSignal.aborted||signal?.aborted)return
        scheduleRestoreFocus(uid,'avatar')
        await fetchPage(false)
       }
      })
     })
     clearAvatarBtn.dataset.userAction='avatar'
     clearAvatarBtn.setAttribute('aria-label',`${t('清除头像|Clear avatar|アバターを削除')}：${uname}`)
     bar.append(clearAvatarBtn)
    }
    if(root()&&r.totp)bar.append(command('清除二次验证|Reset 2FA|二段階認証を解除','clear-totp'))
    if(r.status==='pending_delete'){
     const cancelDelBtn=btn('撤销删除|Undo deletion|削除を取り消す',()=>{
      markCurrentUser(uid)
      ask(
       '撤销账号删除|Undo account deletion|アカウント削除の取り消し',
       `${uname} — ${t('撤销后账号将恢复为「正常」，原有文件、站内共享及未过期的公开分享链接将恢复可用（已过期的链接保持过期）。|Restores the account to Active along with its files, in-site shares, and unexpired public links (expired links remain expired).|アカウントを有効に戻し、ファイル・サイト内共有・有効期限内の公開リンクを復元します（期限切れリンクはそのまま）。')}`,
       async()=>{
        await post(item+'/cancel-delete')
        toast(`${t('已撤销删除并恢复账号|Account deletion cancelled|削除を取り消し復元しました')}：${uname}`)
        scheduleRestoreFocus(uid,'cancel-delete')
        await fetchPage(false)
       }
      )
     },'primary')
     cancelDelBtn.dataset.userAction='cancel-delete'
     cancelDelBtn.setAttribute('aria-label',`${t('撤销删除|Undo deletion|削除を取り消す')}：${uname}`)
     bar.append(cancelDelBtn)
    }else if(r.status==='active'||r.status==='disabled'){
     const schedDelBtn=btn('计划删除（7 天）|Schedule delete (7d)|削除予定（7日間）',()=>{
      markCurrentUser(uid)
      const targetEmail=String(r.email||'').trim()
      const confirmLabel=targetEmail
       ?`${t('请输入该用户邮箱以确认|Type user email to confirm|確認のためユーザーのメールを入力')}（${targetEmail}）`
       :`${t('该用户未设邮箱，请输入用户名以确认|No email set; type username to confirm|メール未設定のためユーザー名を入力')}（${uname}）`
      const confirmEl=input('confirm',targetEmail?'email':'text','')
      confirmEl.required=true
      confirmEl.autocomplete='off'
      confirmEl.placeholder=targetEmail||uname
      const reasonEl=input('reason','text','')
      let dlg:HTMLDialogElement|null=null
      dlg=modal('计划删除账号（7 天冷静期）|Schedule account deletion (7-day grace)|アカウント削除予定（7日間猶予）',
       userIdentityBar(r),
       h('p','envNotice wrap',t('操作需 10 分钟内近期身份验证。提交后账号进入「待删除」状态 7 天：立即注销全部会话、公开分享链接返回 410、站内共享对他人不可见，文件暂保留并可随时撤销删除；不会立即物理清空文件。|Requires recent authentication (10-min window). Moves the account to Pending deletion for 7 days: signs out all sessions immediately, returns 410 for public links, hides in-site shares, and keeps files restorable until purged.|直近の本人確認が必要です。7日間の削除待ち状態へ移行し、全セッションを即時終了、公開リンクは410、サイト内共有は非表示になります（期間中はいつでも取り消し可能）。')),
       topErrorForm('确认进入 7 天待删除|Confirm 7-day pending deletion|7日間の削除待ちへ移行',async v=>{
        const given=String(v.confirm||'').trim()
        const expect=targetEmail||uname
        if(given.toLowerCase()!==expect.toLowerCase())throw Error(t('输入的确认标识不匹配|Confirmation does not match|確認入力が一致しません'))
        const payload:Data=targetEmail?{confirmEmail:given}:{confirmUsername:given}
        const reason=String(v.reason||'').trim()
        if(Array.from(reason).length>200)throw Error(t('删除原因不能超过 200 个字符|Reason cannot exceed 200 characters|理由は200文字以内で入力してください'))
        if(reason)payload.reason=reason
        await post(item+'/schedule-delete',payload)
        dlg?.close()
        toast(`${t('已转入 7 天待删除状态|Moved to 7-day pending deletion|7日間の削除待ちへ移行しました')}：${uname}`)
        scheduleRestoreFocus(uid,'schedule-delete')
        await fetchPage(false)
       },field(confirmLabel,confirmEl,true),field('删除原因（可选，≤200 字）|Reason (optional, ≤200 chars)|理由（任意・200文字以内）',reasonEl))
      )
     },'danger')
     schedDelBtn.dataset.userAction='schedule-delete'
     schedDelBtn.setAttribute('aria-label',`${t('计划删除（7 天）|Schedule delete (7d)|削除予定（7日間）')}：${uname}`)
     bar.append(schedDelBtn)
    }
   }
   const st=String(r.status||'active')
   const statusTag=userStatusBadge(st)
   const roleTag=h('span','stateTag unknown poolTag',statusName(String(r.role||'user')))
   const totpTag=h('span','stateTag'+(r.totp?'':' unknown')+' poolTag',r.totp?'✓ '+t('二次验证|2FA on|二段階認証あり'):'○ '+t('未开二次验证|No 2FA|二段階認証なし'))
   const isCurrentUser=activeAdminUserId===uid
   const isViewingUser=isCurrentUser&&openUserId===uid
   const curTag=h('span','stateTag currentTag',currentTagText(isViewingUser))
   curTag.dataset.currentTag='1'
   curTag.hidden=!isCurrentUser
   const usedBytes=Number(r.used||0),quotaBytes=Number(r.quota||0)
   const pctStr=quotaBytes>0?` (${Math.min(999,Math.round(usedBytes*100/quotaBytes))}%)`:''
   const lastLoginStr=r.lastLoginAt?`${t(labels.lastLoginAt)} ${date(String(r.lastLoginAt))}`:`${t(labels.lastLoginAt)} ${t('暂无|None|なし')}`
   const quotaSummary=hint(`${t(labels.used)} ${size(usedBytes)} / ${t(labels.quota)} ${size(quotaBytes)}${pctStr} · ${lastLoginStr}${r.email?' · '+String(r.email):''}${st==='pending_delete'&&r.deleteAfter?' · '+t(labels.deleteAfter)+' '+date(String(r.deleteAfter)):''}`)
   quotaSummary.classList.add('wrap')
   const effLp=(r.effectiveLinkPolicy&&typeof r.effectiveLinkPolicy==='object'?r.effectiveLinkPolicy:null) as Data|null
   const lpSummary=effLp?hint(formatEffectiveLinkPolicySummary(effLp)):null
   const userPoolRule=(r.poolRule&&typeof r.poolRule==='object'?r.poolRule:null) as Data|null
   const groupBadge=r.groupName?h('span','stateTag unknown poolTag',`${t('组|Group|グループ')}：${String(r.groupName)}`):null
   const poolRuleSummary=userPoolRule?h('p','muted wrap',formatPoolRuleSummary(userPoolRule,String(r.groupName||''))):null
   const lpExTag=effLp?.userException===true
    ?h('span','stateTag warn poolTag',t('单用户分享例外|User share override|個別共有例外'))
    :effLp?.roleException===true
     ?h('span','stateTag poolTag',t('角色分享例外|Role share override|権限別共有例外'))
     :null
   const lpBlockedTag=effLp?.allowCreate===false
    ?h('span','stateTag bad poolTag','⊘ '+t('禁止新建分享|New links disabled|新規リンク不可'))
    :null
   const more=h('details','userDetails')
   const summary=h('summary','wrap',`${t('详情|Details|詳細')} · ${uname}（${statusName(st)}）`)
   summary.dataset.userAction='summary'
   const detailObj:Data={...r,acceptedTermsVersion:typeof r.acceptedTermsVersion==='number'?r.acceptedTermsVersion:t('未记录（历史或管理员创建账号）|Not recorded (legacy or admin-created)|未記録（既存または管理者作成）')}
   delete detailObj.poolRule;delete detailObj.poolUsage;delete detailObj.groupId;delete detailObj.groupName;delete detailObj.poolId
   const groupLabel=typeof r.groupName==='string'&&r.groupName
    ?r.groupName
    :(typeof r.groupId==='string'&&r.groupId
      ?`${r.groupId}（${t('组名未知|group name unknown|グループ名不明')}）`
      :(typeof r.groupId==='string'||typeof r.groupName==='string'
        ?t('未加入任何用户组|Not in a group|グループ未所属')
        :t(unknownCap)))
   const storageInfoBox=card(
    h('strong','',t('用户组与存储位置|Storage group & pool placement|保存先グループと配置')),
    h('p','muted wrap',`${t('所属存储用户组|Storage group|所属グループ')}：${groupLabel}`),
    h('p','muted wrap',formatPoolRuleSummary(userPoolRule,String(r.groupName||''))),
    h('p','muted wrap',`${t('各存储池占用|Storage usage by pool|プール別使用量')}：${formatPoolUsageList(r.poolUsage)}`),
    hint(poolRuleNewOnlyText)
   )
   let sessionsBox:HTMLElement|null=null
   let loadUserSessions:((force?:boolean)=>Promise<void>)|null=null
   let abortUserSessions:(()=>void)|null=null
   const extraHost=div(hint('展开详情后加载已绑定第三方身份与最近活动。|Linked identities and recent activity load when details expand.|詳細を展開すると連携アカウントと最近のアクティビティを読み込みます。'))
   let extraGen=0,extraLoaded=false
   let extraCtrl:AbortController|null=null
   const abortCardLoads=()=>{
    extraGen++
    if(extraCtrl){extraCtrl.abort();rowCtrls.delete(extraCtrl);extraCtrl=null}
    abortUserSessions?.()
   }
   let loadUserExtra:((force?:boolean)=>Promise<void>)|null=null
   const extraRefreshBtn=btn('刷新|Refresh|更新',()=>loadUserExtra?.(true),'outline')
   loadUserExtra=async(force=false)=>{
    if(!force&&extraLoaded)return
    const g=++extraGen
    if(extraCtrl){extraCtrl.abort();rowCtrls.delete(extraCtrl)}
    const ctrl=new AbortController()
    extraCtrl=ctrl
    rowCtrls.add(ctrl)
    extraHost.replaceChildren(h('p','muted',t('正在加载身份与活动…|Loading identities & activity…|読み込み中…')))
    try{
     const det=await api(item,'GET',undefined,ctrl.signal)
     if(signal?.aborted||ctrl.signal.aborted||g!==extraGen||!more.open||!extraHost.isConnected)return
     if(!det||typeof det!=='object'||Array.isArray(det)||(det.id!=null&&String(det.id)!==uid))throw new TypeError('invalid user detail response')
     extraLoaded=true
     const idents:Data[]=Array.isArray(det?.identities)?det.identities:[]
     const acts:Data[]=Array.isArray(det?.recentActivity)?det.recentActivity:[]
     const identNodes=idents.length
      ?idents.map(it=>row(h('span','stateTag poolTag',String(it.provider||'')),h('small','muted',it.createdAt?`${t('绑定于|Linked|連携日時')} ${date(String(it.createdAt))}`:'')))
      :[hint('暂无绑定第三方身份。|No linked third-party identities.|連携済みの外部アカウントはありません。')]
     const actNodes=acts.length
      ?acts.map(a=>row(
        h('span','stateTag unknown poolTag',statusName(String(a.action||''))),
        h('span','stateTag'+(a.result==='failure'?' bad':' unknown')+' poolTag',statusName(String(a.result||'success'))),
        h('small','muted wrap',`${a.createdAt?date(String(a.createdAt)):''}${a.ip?' · '+String(a.ip):''}`)
       ))
      :[hint(det?.recentActivity===undefined
        ?'当前角色无权查看管理员账号的最近活动。|Your role cannot view recent activity for administrator accounts.|現在の権限では管理者アカウントの最近のアクティビティを表示できません。'
        :'暂无最近活动记录。|No recent activity recorded.|最近のアクティビティはありません。')]
     extraHost.replaceChildren(
      h('div','stack',h('strong','',t('已绑定第三方身份（只读）|Linked third-party identities (read-only)|連携済み外部アカウント（読み取り専用）')),...identNodes),
      h('div','stack',h('strong','',t('最近活动（近 10 条，只读）|Recent activity (latest 10, read-only)|最近のアクティビティ（直近10件・読み取り専用）')),...actNodes)
     )
    }catch(e){
     if(signal?.aborted||ctrl.signal.aborted||g!==extraGen||!more.open||!extraHost.isConnected)return
     const errP=h('p','error wrap',message(e))
     errP.setAttribute('role','alert')
     extraHost.replaceChildren(errP)
    }finally{
     rowCtrls.delete(ctrl)
     if(extraCtrl===ctrl)extraCtrl=null
    }
   }
   const extraBox=card(
    row(h('strong','',t('第三方身份与最近活动|Linked identities & recent activity|連携アカウントと最近のアクティビティ')),extraRefreshBtn),
    extraHost
   )
   if(canManage){
    const sessionsList=div(hint('展开详情后加载活跃会话。|Active sessions load when details expand.|詳細を展開するとアクティブなセッションを読み込みます。'))
    let sessGen=0,sessLoaded=false
    let sessCtrl:AbortController|null=null
    abortUserSessions=()=>{
     sessGen++
     if(sessCtrl){sessCtrl.abort();rowCtrls.delete(sessCtrl);sessCtrl=null}
    }
    const sessRefreshBtn=btn('刷新会话|Refresh sessions|セッション更新',()=>loadUserSessions?.(true),'outline')
    loadUserSessions=async(force=false)=>{
     if(!force&&sessLoaded)return
     const g=++sessGen
     if(sessCtrl){sessCtrl.abort();rowCtrls.delete(sessCtrl)}
     const ctrl=new AbortController()
     sessCtrl=ctrl
     rowCtrls.add(ctrl)
     sessionsList.replaceChildren(h('p','muted',t('正在加载活跃会话…|Loading active sessions…|アクティブなセッションを読み込み中…')))
     try{
      const data=await api(item+'/sessions','GET',undefined,ctrl.signal)
      if(signal?.aborted||ctrl.signal.aborted||g!==sessGen||!more.open||!sessionsList.isConnected)return
      sessLoaded=true
      const geoAvail=Boolean(data?.geoStatus?.available===true)
      const geoHint=hint(geoAvail
       ?'地区由服务器离线 IP 库推算，不访问外部服务。|Region is derived from the server offline IP database without external lookups.|地域はサーバー内のオフラインIPデータベースで算出されます。'
       :'离线地区库未配置，地区如实显示为「未知」。|Offline region database is not configured; region is shown as Unknown.|オフライン地域DB未設定のため地域は「不明」と表示されます。')
      const items:Data[]=Array.isArray(data?.items)?data.items:[]
      if(!items.length){
       sessionsList.replaceChildren(geoHint,hint('当前没有活跃会话。|No active sessions.|アクティブなセッションはありません。'))
       return
      }
      sessionsList.replaceChildren(geoHint,...items.map(s=>{
       const sid=String(s.id||'')
       const revokeOne=btn('注销此设备|Revoke session|この端末をログアウト',()=>{
        const desc=`${uname} · ${String(s.method||'')} ${String(s.agent||'')}`.trim()
        ask('强制注销单个会话|Force sign out session|個別セッションを強制終了',desc,async()=>{
         await del(item+'/sessions/'+id(sid))
         toast(t('已强制下线该设备|Device signed out|端末をログアウトさせました'))
         await loadUserSessions?.(true)
         if(!signal?.aborted&&more.open&&sessRefreshBtn.isConnected&&!document.querySelector('dialog[open]'))sessRefreshBtn.focus({preventScroll:true})
        })
       },'danger')
       return card(facts(s),row(revokeOne))
      }))
     }catch(e){
      if(signal?.aborted||ctrl.signal.aborted||g!==sessGen||!more.open||!sessionsList.isConnected)return
      const errP=h('p','error wrap',message(e))
      errP.setAttribute('role','alert')
      sessionsList.replaceChildren(errP)
     }finally{
      rowCtrls.delete(ctrl)
      if(sessCtrl===ctrl)sessCtrl=null
     }
    }
    sessionsBox=card(
     row(h('strong','',t('活跃登录会话|Active sessions|アクティブなセッション')),sessRefreshBtn),
     sessionsList
    )
   }
   more.append(summary,userIdentityBar(r,'userDetailsHead'),storageInfoBox,extraBox,...(sessionsBox?[sessionsBox]:[]),facts(detailObj))
   const headRow=h('div','row userCardHead',userAvatar(r,'userAvatar'),h('strong','wrap',uname),statusTag,roleTag,totpTag,groupBadge,lpBlockedTag,lpExTag,batchTag,curTag)
   const cardEl=card(
    headRow,
    quotaSummary,
    poolRuleSummary,
    lpSummary,
    bar,
    more
   )
   cardRef=cardEl
   cardEl.classList.add('userCard')
   if(chosen.has(r.id))cardEl.classList.add('batchSelected')
   if(isCurrentUser){cardEl.classList.add('current');summary.setAttribute('aria-current','true')}
   cardEl.dataset.userId=uid
   if(openUserId===uid){
    more.dataset.restoring='1'
    more.open=true
    if(loadUserExtra)void loadUserExtra(false)
    if(loadUserSessions)void loadUserSessions(false)
   }
   const collapse=btn('收起详情|Close details|詳細を閉じる',()=>{more.open=false;summary.focus({preventScroll:true})},'outline')
   collapse.setAttribute('aria-label',`${t('收起详情|Close details|詳細を閉じる')}：${uname}`)
   const footEmail=String(r.email||'').trim()
   const footLabel=footEmail&&footEmail!==uname?`${uname} · ${footEmail}`:uname
   more.append(h('div','row userDetailsFoot',collapse,h('small','muted wrap',footLabel)))
   more.addEventListener('toggle',()=>{
    if(signal?.aborted||!cardEl.isConnected)return
    if(more.dataset.restoring==='1'){delete more.dataset.restoring;if(more.open)return}
    if(more.open){
     delete more.dataset.autoClose
     const scrollHost=box.closest<HTMLElement>('.scroll')
     const beforeTop=cardEl.getBoundingClientRect().top
     for(const other of table.querySelectorAll<HTMLDetailsElement>('.userDetails[open]')){
      if(other!==more){other.dataset.autoClose='1';other.open=false}
     }
     if(scrollHost){
      const delta=cardEl.getBoundingClientRect().top-beforeTop
      if(Math.abs(delta)>1)scrollHost.scrollTop+=delta
     }
     openUserId=uid
     markCurrentUser(uid)
     if(loadUserExtra)void loadUserExtra(false)
     if(loadUserSessions)void loadUserSessions(false)
     announce(`${t('已展开用户详情|Expanded user details|ユーザー詳細を展開しました')}：${uname}（${statusName(st)}）`)
    }else if(more.dataset.autoClose==='1'){
     delete more.dataset.autoClose
     abortCardLoads()
    }else{
     abortCardLoads()
     if(openUserId===uid)openUserId=''
     markCurrentUser(uid)
     announce(`${t('已收起用户详情|Collapsed user details|ユーザー詳細を閉じました')}：${uname}`)
     if(cardEl.isConnected&&(document.activeElement===document.body||more.contains(document.activeElement))){
      summary.focus({preventScroll:true})
      summary.scrollIntoView({block:'nearest',inline:'nearest'})
     }
    }
   })
   more.addEventListener('keydown',e=>{
    if(e.key==='Escape'&&more.open){e.preventDefault();e.stopPropagation();more.open=false;summary.focus({preventScroll:true})}
   })
   table.append(cardEl)
  }
 }

 const fetchPage=async(showLoading:boolean,fromRetry=false)=>{
  const gen=++reqGen
  reqCtrl?.abort()
  const ctrl=new AbortController()
  reqCtrl=ctrl
  if(showLoading)table.replaceChildren(h('div','loading',t('加载中…|Loading…|読み込み中…')))
  const params:Record<string,string>={page:String(page),limit:String(pageSize)}
  if(q)params.q=q
  if(statusFilter)params.status=statusFilter
  if(roleFilter)params.role=roleFilter
  if(totpFilter)params.totp=totpFilter
  if(usageFilter)params.usage=usageFilter
  try{
   const data=await api('/admin/users'+query(params),'GET',undefined,ctrl.signal)
   if(signal?.aborted||ctrl.signal.aborted||gen!==reqGen)return
   const rows:Data[]=Array.isArray(data.items)?data.items:[]
   total=typeof data.total==='number'?data.total:rows.length
   hasMore=!!data.hasMore
   pendingCount=typeof data.pendingCount==='number'?data.pendingCount:0
   pendingDeleteCount=typeof data.pendingDeleteCount==='number'?data.pendingDeleteCount:0
   if(page>1&&rows.length===0&&total>0){
    page=Math.max(1,Math.ceil(total/pageSize))
    void fetchPage(showLoading,fromRetry)
    return
   }
   const scrollHost=box.closest<HTMLElement>('.scroll')
   const savedScroll=!showLoading&&scrollHost?scrollHost.scrollTop:null
   renderRows(rows)
   if(savedScroll!==null&&scrollHost)scrollHost.scrollTop=savedScroll
   const focusReq=pendingFocus
   pendingFocus=null
   const pagerFocus=pendingPagerFocus
   pendingPagerFocus=null
   const hasActiveInRows=Boolean(activeAdminUserId&&rows.some(r=>String(r.id)===activeAdminUserId))
   const canRecoverFocus=fromRetry&&!document.querySelector('dialog[open]')&&(!document.activeElement||document.activeElement===document.body||!document.activeElement.isConnected||table.contains(document.activeElement))
   if(focusReq){
    const openDlg=document.querySelector<HTMLDialogElement>('dialog[open]')
    if(openDlg){
     openDlg.addEventListener('close',()=>{queueMicrotask(()=>{if(!signal?.aborted)restoreUserFocus(focusReq.uid,focusReq.action,true,true,focusReq.markCurrent)})},{once:true})
    }else{
     queueMicrotask(()=>{if(!signal?.aborted)restoreUserFocus(focusReq.uid,focusReq.action,true,true,focusReq.markCurrent)})
    }
   }else if(pagerFocus&&!document.querySelector('dialog[open]')&&(!document.activeElement||document.activeElement===document.body||!document.activeElement.isConnected||pager.contains(document.activeElement))){
    const pagerBtn=pager.querySelector<HTMLElement>(`[data-pager-dir="${pagerFocus}"]:not(:disabled)`)
     ||pager.querySelector<HTMLElement>('button:not(:disabled)')
    if(pagerBtn)pagerBtn.focus({preventScroll:true})
    else focusNeutralListControl(true)
   }else if(hasActiveInRows&&!document.querySelector('dialog[open]')&&(document.activeElement===document.body||canRecoverFocus)){
    restoreUserFocus(activeAdminUserId,'summary',true)
   }else if(canRecoverFocus){
    focusNeutralListControl(true)
   }
  }catch(e){
   if(signal?.aborted||ctrl.signal.aborted||gen!==reqGen)return
   pendingPagerFocus=null
   const errEl=h('div','error',message(e))
   errEl.setAttribute('role','alert')
   const retryBtn=btn(retry,()=>void fetchPage(true,true),'outline')
   table.replaceChildren(errEl,retryBtn)
   if(fromRetry&&!document.querySelector('dialog[open]')&&(!document.activeElement||document.activeElement===document.body||!document.activeElement.isConnected||table.contains(document.activeElement))){
    retryBtn.focus({preventScroll:true})
   }
  }finally{
   if(reqCtrl===ctrl)reqCtrl=null
  }
 }

 updateTabStates()
 box.append(ops,tabsRow,filterRow,live,table,pager)
 void fetchPage(true)
 return box
}
function mediaCacheCard(signal?:AbortSignal){
 const host=div()
 type CacheResultTone='ok'|'partial'|'uncertain'|'error'
 let lastClearResult:{text:string;tone:CacheResultTone}|null=null
 let refreshErr=''
 let lastUsage:Data|null=null
 let staleUsage=false
 let refreshing=false
 let usageGen=0
 let fetchCtrl:AbortController|null=null
 let clearing=false
 signal?.addEventListener('abort',()=>{usageGen++;fetchCtrl?.abort();fetchCtrl=null;refreshing=false},{once:true})
 const optNonNegInt=(n:unknown):number|null=>typeof n==='number'&&Number.isSafeInteger(n)&&n>=0?n:null
 const fmtFiles=(n:number|null)=>n===null?t(unknownCap):`${n} ${t('个文件|files|件')}`
 const fmtBin=(n:number|null)=>n===null?t(unknownCap):size(n)
 const fmtDec=(n:number|null)=>n===null?t(unknownCap):formatDecimalSize(n)
 const lockClearButtons=()=>{
  for(const b of host.querySelectorAll<HTMLButtonElement>('[data-cache-action]:not([data-cache-action="refresh"]):not([data-cache-action="retry"])')){
   b.disabled=true
   b.setAttribute('aria-disabled','true')
  }
 }
 const focusCacheControl=(key?:string|null)=>{
  if(!key||signal?.aborted||!host.isConnected||document.querySelector('dialog[open]'))return
  const act=document.activeElement instanceof HTMLElement?document.activeElement:null
  if(act&&act!==document.body&&act.isConnected&&!host.contains(act))return
  const target=host.querySelector<HTMLElement>(`[data-cache-action="${key}"]:not(:disabled)`)
   ||host.querySelector<HTMLElement>('[data-cache-action="refresh"]:not(:disabled)')
   ||host.querySelector<HTMLElement>('[data-cache-action="retry"]:not(:disabled)')
  target?.focus({preventScroll:true})
 }
 const catMeta:Array<{key:'thumbnail'|'office'|'media'|'hls'; label:string; note:string}>=[
  {
   key:'thumbnail',
   label:'视频封面缩略图 (.jpg)|Video poster thumbnails (.jpg)|動画サムネイル (.jpg)',
   note:'图片缩略图实时在内存中生成，不占磁盘。|Image thumbnails are generated on-the-fly in memory (0 B on disk).|画像サムネイルはメモリ上で動的生成されディスクを消費しません。'
  },
  {
   key:'office',
   label:'Office 文档 PDF 预览 (.pdf)|Office PDF previews (.pdf)|Office PDFプレビュー (.pdf)',
   note:'隔离 LibreOffice 转换生成的可再生 PDF 预览缓存。|Regenerable PDF previews generated via isolated LibreOffice.|隔離 LibreOffice による再生成可能な PDF プレビュー。'
  },
  {
   key:'media',
   label:'音视频预览与转码 (.mp4/.m4a)|Audio/video preview & transcode (.mp4/.m4a)|動画・音声プレビュー／変換 (.mp4/.m4a)',
   note:'含转封装、音轨与转码生成的 .mp4/.m4a 派生物（同后缀无法进一步拆分）。|Covers remux, audio-track, and transcoded .mp4/.m4a outputs (not split further by filename).|リマックス・音声変換・トランスコードの .mp4/.m4a を含みます。'
  },
  {
   key:'hls',
   label:'HLS 流媒体缓存 (.m3u8/.ts)|HLS stream cache (.m3u8/.ts)|HLSストリームキャッシュ (.m3u8/.ts)',
   note:'单文件 HLS 播放列表与流分片，按成对方式检查占用后清理。|Single-file HLS playlists and streams, checked and cleared as pairs.|HLS プレイリストとストリームをペア単位で保護・整理します。'
  }
 ]
 const canClearFromUsage=(usage:Data|null,category:'all'|'thumbnail'|'office'|'media'|'hls'):boolean=>{
  if(!usage||clearing||refreshing||staleUsage)return false
  const rawCats=usage.categories&&typeof usage.categories==='object'&&!Array.isArray(usage.categories)?usage.categories as Data:null
  if(!rawCats)return false
  if(category==='all'){
   const tf=optNonNegInt(usage.totalFiles)
   const tb=optNonNegInt(usage.totalBytes)
   if(tf===null||tb===null||tf<=0)return false
   for(const cm of catMeta){
    const info=rawCats[cm.key]&&typeof rawCats[cm.key]==='object'&&!Array.isArray(rawCats[cm.key])?rawCats[cm.key] as Data:null
    if(!info||optNonNegInt(info.files)===null||optNonNegInt(info.bytes)===null)return false
   }
   return true
  }
  const info=rawCats[category]&&typeof rawCats[category]==='object'&&!Array.isArray(rawCats[category])?rawCats[category] as Data:null
  if(!info)return false
  const cf=optNonNegInt(info.files)
  const cb=optNonNegInt(info.bytes)
  return cf!==null&&cb!==null&&cf>0
 }

 const renderUsage=(usage:Data,restoreFocusKey?:string|null)=>{
  const totalBytes=optNonNegInt(usage.totalBytes)
  const totalFiles=optNonNegInt(usage.totalFiles)
  const inUseBytes=optNonNegInt(usage.inUseBytes)
  const inUseFiles=optNonNegInt(usage.inUseFiles)
  const budget=optNonNegInt(usage.budget)
  const triggerBytes=optNonNegInt(usage.triggerBytes)
  const overTrigger=usage.overTrigger===true
  const overBudget=usage.overBudget===true||(budget!==null&&totalBytes!==null&&totalBytes>budget)
  const rawBuckets=usage.buckets&&typeof usage.buckets==='object'&&!Array.isArray(usage.buckets)?usage.buckets as Data:null
  const rawCats=usage.categories&&typeof usage.categories==='object'&&!Array.isArray(usage.categories)?usage.categories as Data:null
  const activeTemp=optNonNegInt(usage.activeTempCount)
  const activeTempBytes=optNonNegInt(usage.activeTempBytes)
  const otherFiles=optNonNegInt(usage.otherFiles)
  const otherBytes=optNonNegInt(usage.otherBytes)
  let hasMissingStats=totalBytes===null||budget===null||totalFiles===null||rawCats===null||rawBuckets===null||Object.keys(rawBuckets).length===0

  let bar:HTMLProgressElement|null=null
  if(totalBytes!==null&&budget!==null){
   bar=h('progress')
   if(budget>0){
    bar.max=budget
    bar.value=Math.min(totalBytes,budget)
   }else{
    bar.max=1
    bar.value=totalBytes>0?1:0
   }
  }

  const doClear=(category:'all'|'thumbnail'|'office'|'media'|'hls',label:string)=>{
   if(signal?.aborted||!canClearFromUsage(lastUsage,category))return
   const warnText=t('清理仅删除 BULK_DIR/default/derivatives/ 下匹配白名单的可再生成缓存文件，绝不触碰原文件、历史版本、在途上传、备份快照或远端仅存副本。正在流式读取或转换中的文件及临时目录将自动跳过保护；清理直接同步执行并记入审计日志。|Clearing removes only allowlisted regenerable cache files under BULK_DIR/default/derivatives/. Originals, versions, in-flight uploads, backups, and remote-only copies are never touched. Files actively streamed or being converted and temp folders are skipped and protected; runs synchronously and writes an audit entry.|BULK_DIR/default/derivatives/ 内の再生成可能な許可リスト対象キャッシュのみ削除します。元ファイル・履歴・アップロード・バックアップ・リモート原本には一切触れません。使用中や変換中のファイルは保護スキップされ、監査ログに記録されます。')
   let nextFocus:string=category
   ask('清空缓存|Clear cache|キャッシュを消去',`${t(label)} — ${warnText}`,async()=>{
    if(signal?.aborted)return
    if(!canClearFromUsage(lastUsage,category)){
     throw Error(t('当前缓存占用尚未刷新核实、统计不可用或为 0，已阻止提交清理，请先点击「刷新占用」核实。|Preview cache usage is unverified, unavailable, or zero; cleanup submission was blocked. Click Refresh usage to verify first.|プレビューキャッシュ使用量が未確認・取得不可または 0 のため消去を中止しました。先に「使用量を更新」で確認してください。'))
    }
    clearing=true
    lockClearButtons()
    try{
     const res=await api('/admin/media/cache/clear','POST',{category},signal)
     if(signal?.aborted||!host.isConnected)return
     const resObj=res&&typeof res==='object'&&!Array.isArray(res)?res as Data:null
     const st=resObj?.status==='completed'||resObj?.status==='partial'?String(resObj.status):''
     const rf=resObj?optNonNegInt(resObj.removedFiles):null
     const rb=resObj?optNonNegInt(resObj.removedBytes):null
     const sk=resObj?optNonNegInt(resObj.skippedInUse):null
     if(st==='partial'&&rf!==null&&rb!==null&&sk!==null){
      lastClearResult={
       tone:'partial',
       text:`${t('部分清理完成|Partial cleanup completed|一部クリーンアップ完了')}（${t(label)}）：${t('已删|removed|削除')} ${rf} ${t('个文件|files|件')}（${size(rb)}），${t('已保护跳过正在使用|protected in-use skipped|使用中のため保護スキップ')} ${sk} ${t('个|files|件')}`
      }
      toast(lastClearResult.text)
     }else if(st==='completed'&&rf!==null&&rb!==null){
      lastClearResult={
       tone:'ok',
       text:`${t('清理完成|Cleanup completed|クリーンアップ完了')}（${t(label)}）：${t('已删|removed|削除')} ${rf} ${t('个文件|files|件')}（${size(rb)}）`
      }
      toast(lastClearResult.text)
     }else{
      lastClearResult={
       tone:'uncertain',
       text:`${t('已收到清理响应，但结果明细不完整，无法确认实际清理数量；请刷新占用核实，切勿盲目重复清理。|Cleanup returned an incomplete summary; unable to confirm how many files were removed. Refresh usage to verify before retrying.|クリーンアップ応答の結果明細が不完全なため削除数を確認できません。使用量を更新して確認してから再実行してください。')}（${t(label)}）`
      }
      toast(lastClearResult.text,true)
     }
     const nextUsage=resObj?.usage&&typeof resObj.usage==='object'&&!Array.isArray(resObj.usage)?resObj.usage as Data:null
     clearing=false
     if(nextUsage){
      usageGen++
      fetchCtrl?.abort();fetchCtrl=null;refreshing=false
      staleUsage=false
      refreshErr=''
      lastUsage=nextUsage
      renderUsage(nextUsage)
     }else{
      nextFocus='refresh'
      staleUsage=true
      if(lastUsage)renderUsage(lastUsage)
      void refreshUsage(false,'refresh')
     }
    }catch(e){
     clearing=false
     if(signal?.aborted||!host.isConnected)return
     if(isUncertainResponse(e)){
      nextFocus='refresh'
      staleUsage=true
      lastClearResult={
       tone:'uncertain',
       text:`${t('未收到服务器完整响应，无法确认该次缓存清理是否已完成；请结合最新占用核实后再决定是否重试，切勿盲目重复清理。|Did not receive a complete server response, so it is uncertain whether cache cleanup completed. Verify the latest usage before retrying.|サーバーから完全な応答を受信できなかったためキャッシュ消去の完了を確認できません。最新の使用量を確認してから再試行してください。')}（${t(label)}）`
      }
      toast(lastClearResult.text,true)
      if(lastUsage)renderUsage(lastUsage)
      void refreshUsage(false,'refresh')
      return
     }
     lastClearResult={
      tone:'error',
      text:`${t('清理失败|Cleanup failed|クリーンアップに失敗しました')}（${t(label)}）：${message(e)}`
     }
     if(lastUsage)renderUsage(lastUsage)
     throw e
    }finally{
     clearing=false
    }
   },()=>{focusCacheControl(nextFocus)})
  }

  const grid=h('div','cacheGrid',...catMeta.map(cm=>{
   const info=rawCats&&rawCats[cm.key]&&typeof rawCats[cm.key]==='object'&&!Array.isArray(rawCats[cm.key])?rawCats[cm.key] as Data:null
   const cb=info?optNonNegInt(info.bytes):null
   const cf=info?optNonNegInt(info.files):null
   const catMissing=cb===null||cf===null
   if(catMissing)hasMissingStats=true
   const clearOne=root()?btn('清空此类|Clear category|この種別を消去',()=>doClear(cm.key,cm.label),'outline'):null
   if(clearOne){
    clearOne.dataset.cacheAction=cm.key
    clearOne.setAttribute('aria-label',`${t('清空此类|Clear category|この種別を消去')}：${t(cm.label)}`)
    if(!canClearFromUsage(usage,cm.key)){
     clearOne.disabled=true
     clearOne.setAttribute('aria-disabled','true')
    }
   }
   return h('div','cacheCatCard stack',
    row(
     h('strong','wrap',t(cm.label)),
     catMissing?h('span','stateTag unknown poolTag',t('统计未知|Stats unknown|統計不明')):null,
     h('span','end muted',`${fmtFiles(cf)} · ${fmtBin(cb)}`)
    ),
    hint(cm.note),
    clearOne?row(clearOne):null
   )
  }))

  const clearAllBtn=root()?btn('清空全部可再生缓存|Clear all regenerable cache|再生成キャッシュをすべて消去',()=>doClear('all','全部可再生预览缓存|All regenerable preview cache|すべての再生成キャッシュ'),'danger'):null
  if(clearAllBtn){
   clearAllBtn.dataset.cacheAction='all'
   if(!canClearFromUsage(usage,'all')){
    clearAllBtn.disabled=true
    clearAllBtn.setAttribute('aria-disabled','true')
   }
  }

  const resultNote=lastClearResult?(()=>{
   if(lastClearResult.tone==='error'){
    const p=h('p','error snapAlert wrap',lastClearResult.text)
    p.setAttribute('role','alert')
    return p
   }
   const badge=lastClearResult.tone==='uncertain'
    ?h('span','stateTag unknown poolTag',t('结果未知|Result unknown|結果不明'))
    :lastClearResult.tone==='partial'
     ?h('span','stateTag warn poolTag',t('部分完成|Partial|一部完了'))
     :h('span','stateTag poolTag','✓ '+t('已完成|Completed|完了'))
   const p=h('div','envNotice row wrap',badge,h('span','wrap',lastClearResult.text))
   p.setAttribute('role',lastClearResult.tone==='uncertain'?'alert':'status')
   return p
  })():null
  const refreshErrNote=refreshErr?(()=>{
   const p=h('p','error snapAlert wrap',refreshErr)
   p.setAttribute('role','alert')
   return p
  })():null
  const overNote=(overBudget||overTrigger)
   ?h('p','envNotice wrap',inUseFiles!==null&&inUseFiles>0
    ?t('当前预览缓存占用已超过上限或 90% 自动整理阈值（因存在正在播放或转换中的受保护文件）。播放与转换释放后，系统将仅按最少必要范围自动淘汰最久未访问的闲置缓存。|Preview cache usage is above the limit or 90% auto-eviction trigger because active streams or conversions are lock-protected. Once released, only the minimum oldest idle entries needed to return to ≤90% will be reclaimed.|使用中または変換中の保護ファイルがあるため上限または90%自動整理しきい値を超えています。解放後、90%以下に戻る必要最小限の最古未使用ファイルのみ自動回収されます。')
    :t('当前预览缓存占用已超过上限或 90% 自动整理阈值；系统将在后台例行维护时按最久未访问顺序最少必要回收至 ≤90%，或可由超级管理员立即手动清理。|Preview cache usage exceeds the limit or 90% trigger; background maintenance will minimally reclaim oldest idle entries back to ≤90%, or a super admin can clear them now.|上限または90%しきい値を超えています。バックグラウンド処理で90%以下に戻る必要最小限の古い未使用ファイルが自動回収されるか、最高管理者が手動消去できます。'))
   :null
  const bucketMeta:Array<{key:'thumbnail'|'office'|'hls'|'tmp'; label:string; note:string}>=[
   {key:'thumbnail',label:'缩略图缓存上限（MED-09，默认 30 GB）|Thumbnail cache cap (MED-09, default 30 GB)|サムネイル上限（MED-09・既定 30 GB）',note:'覆盖磁盘 .jpg 视频封面缩略图（图片缩略图内存实时生成不占盘）；超 90% 仅淘汰此类最久未访问项。|Covers on-disk .jpg video posters (image thumbnails stay in memory); evicts oldest in this category when >90%.|ディスク上の .jpg サムネイル対象（画像サムネイルはメモリ生成）。90%超で本種別の最古項目のみ回収。'},
   {key:'office',label:'文档预览缓存上限（MED-09，默认 30 GB）|Document preview cap (MED-09, default 30 GB)|文書プレビュー上限（MED-09・既定 30 GB）',note:'覆盖隔离转换生成的 .pdf 文档预览缓存；超 90% 仅淘汰此类最久未访问项。|Covers isolated Office .pdf preview cache; evicts oldest in this category when >90%.|隔離変換 .pdf キャッシュ対象。90%超で本種別の最古項目のみ回収。'},
   {key:'hls',label:'HLS 与音视频播放缓存上限（MED-09，默认 100 GB）|HLS & media playback cap (MED-09, default 100 GB)|HLS・動画再生上限（MED-09・既定 100 GB）',note:'合并计入 HLS（.m3u8/.ts 成对保护）与渐进播放/转码派生物（.mp4/.m4a）；超 90% 按最久未访问淘汰。|Shared by HLS pairs (.m3u8/.ts) and .mp4/.m4a playback derivatives; LRU eviction triggers above 90%.|HLS（.m3u8/.ts ペア）および .mp4/.m4a 派生物の共通上限。90%超で最古項目から回収。'},
   {key:'tmp',label:'处理临时目录 tmp/ 上限（MED-09，默认 50 GB）|Temp workspace tmp/ cap (MED-09, default 50 GB)|処理一時領域 tmp/ 上限（MED-09・既定 50 GB）',note:'仅计 HDD 上的转换临时项（tmp-*/.src-*），不参与自动淘汰、绝不改写到 SSD；单任务超限即失败并清理。|Measures HDD temp work items (tmp-*/.src-*); never auto-evicted while active and never falls back to SSD.|HDD の変換一時項目（tmp-*/.src-*）のみ計測。処理中は自動削除せず SSD へも退避しません。'}
  ]
  const bucketCards=rawBuckets&&Object.keys(rawBuckets).length?h('div','cacheGrid',...bucketMeta.map(bm=>{
   const bi=rawBuckets[bm.key]&&typeof rawBuckets[bm.key]==='object'&&!Array.isArray(rawBuckets[bm.key])?rawBuckets[bm.key] as Data:null
   const usedB=bi?optNonNegInt(bi.bytes):null
   const limB=bi?optNonNegInt(bi.limit):null
   const trigB=bi&&bm.key!=='tmp'?optNonNegInt(bi.triggerBytes):null
   const inUsePresent=Boolean(bi&&bm.key!=='tmp'&&bi.inUseBytes!==undefined)
   const inUseB=inUsePresent?optNonNegInt(bi!.inUseBytes):null
   const tmpEntries=bm.key==='tmp'&&bi?optNonNegInt(bi.entries):null
   const bucketMissing=!bi||usedB===null||limB===null||(bm.key==='tmp'?tmpEntries===null:(trigB===null||(inUsePresent&&inUseB===null)))
   if(bucketMissing)hasMissingStats=true
   const isOverLim=bi?.overLimit===true
   const isOverTrig=bi?.overTrigger===true
   let bBar:HTMLProgressElement|null=null
   if(usedB!==null&&limB!==null){
    bBar=h('progress')
    bBar.max=limB>0?limB:1
    bBar.value=limB>0?Math.min(usedB,limB):(usedB>0?1:0)
   }
   const stateBadge=isOverLim
    ?h('span','stateTag bad poolTag',t('已超上限|Over limit|上限超過'))
    :isOverTrig&&bm.key!=='tmp'
     ?h('span','stateTag warn poolTag',t('超过 90% 触发整理|Above 90% trigger|90%超・整理対象'))
     :null
   const missBadge=bucketMissing
    ?h('span','stateTag unknown poolTag',t('统计暂不可用|Stats unavailable|統計取得不可'))
    :null
   const detail=bm.key==='tmp'
    ?(tmpEntries===null?`${t('临时项|Temp entries|一時項目')}：${t(unknownCap)}`:`${tmpEntries} ${t('个临时项|temp entries|一時項目')}`)
    :`${t('90% 触发线|90% trigger|90%しきい値')}：${fmtDec(trigB)}${inUseB!==null&&inUseB>0?` · ${t('活跃受保护|Active protected|使用中保護')}：${size(inUseB)}`:(inUsePresent&&inUseB===null?` · ${t('活跃受保护|Active protected|使用中保護')}：${t(unknownCap)}`:'')}`
   return h('div','cacheCatCard stack',
    row(h('strong','wrap',t(bm.label)),stateBadge,missBadge),
    row(h('span','muted',`${fmtDec(usedB)} / ${fmtDec(limB)}`),h('small','end muted',detail)),
    bBar,
    hint(bm.note)
   )
  })):null
  const missingNote=hasMissingStats?(()=>{
   const p=h('p','envNotice wrap',t('部分预览缓存占用统计字段缺失或异常，已如实显示为「未知」（不会按 0 处理），并已暂停对应清空操作；请点击「刷新占用」核实。|Some preview cache usage fields are missing or invalid and are shown as Unknown (never treated as 0); affected clear actions are paused. Click Refresh usage to verify.|一部のプレビューキャッシュ統計が欠落または不正なため「不明」と表示し（0 とはみなしません）、対象の消去操作を一時停止しています。「使用量を更新」で確認してください。'))
   p.setAttribute('role','status')
   return p
  })():null
  const boundaryParts:string[]=[]
  if(triggerBytes!==null&&budget!==null)boundaryParts.push(`${t('总上限 90% 触发线|Overall 90% trigger|総上限90%しきい値')}：${size(triggerBytes)}`)
  if(inUseFiles!==null&&inUseFiles>0)boundaryParts.push(`${t('正在播放/转换中受保护|Protected in-use|使用中・保護')}：${inUseFiles} ${t('个文件|files|件')}（${fmtBin(inUseBytes)}）`)
  if(activeTemp!==null&&activeTemp>0)boundaryParts.push(`${t('正在转换/临时项（清理自动跳过）|Active temp entries (always skipped)|変換中一時項目（自動スキップ）')}：${activeTemp}（${fmtBin(activeTempBytes)}）`)
  if(otherFiles!==null&&otherFiles>0)boundaryParts.push(`${t('目录内未识别条目（不自动删除）|Unrecognized entries (never auto-deleted)|未識別項目（自動削除対象外）')}：${otherFiles}${otherBytes!==null&&otherBytes>0?`（${size(otherBytes)}）`:(usage.otherBytes!==undefined&&otherBytes===null?`（${t(unknownCap)}）`:'')}`)

  const refreshBtn=btn('刷新占用|Refresh usage|使用量を更新',()=>void refreshUsage(true,'refresh'),'outline')
  refreshBtn.dataset.cacheAction='refresh'
  const topMissingBadge=(totalBytes===null||budget===null||totalFiles===null)?h('span','stateTag unknown poolTag',t('统计暂不可用|Stats unavailable|統計取得不可')):null
  host.replaceChildren(card(
   row(
    title('预览缓存占用与清理|Preview cache usage & cleanup|プレビューキャッシュ使用量と整理'),
    topMissingBadge,
    h('span','end muted',`${fmtBin(totalBytes)} / ${fmtBin(budget)}（${fmtFiles(totalFiles)}）`)
   ),
   bar,
   hint('口径区分：此处统计的均为 BULK_DIR/default/derivatives/ 下可再生成的预览派生物，不计入用户个人配额；清理不会删除原文件、历史版本、在途上传、灾备快照或远端仅存副本。已打开的流与转换任务受文件锁保护；各分类超过自身 90% 触发线时仅回收本类最久未访问闲置文件至 ≤90%（不误清其他分类），同时保留兼容旧总上限约束。|Scope: measures regenerable preview derivatives under BULK_DIR/default/derivatives/ only (separate from user quotas). Clearing never touches originals, versions, uploads, backups, or remote-only copies. Active streams/conversions are lock-protected; each category evicts only its own oldest idle files down to ≤90% when exceeding 90%, while keeping legacy overall cap enforcement.|対象範囲：BULK_DIR/default/derivatives/ 内の再生成可能な派生物のみ計測（ユーザー容量とは別枠）。元ファイル・履歴・アップロード・バックアップ・リモート原本は対象外です。各種別が90%超の際は当該種別の最古未使用ファイルのみ90%以下まで回収し、旧総上限も維持されます。'),
   missingNote,
   overNote,
   resultNote,
   refreshErrNote,
   bucketCards,
   grid,
   boundaryParts.length?hint(boundaryParts.join(' · ')):null,
   row(
    refreshBtn,
    clearAllBtn,
    !root()?hint('仅超级管理员可执行缓存清理。|Only super admins can clear preview cache.|キャッシュ消去は最高管理者のみ実行できます。'):null
   )
  ))
  focusCacheControl(restoreFocusKey)
 }

 const refreshUsage=async(manual=false,focusAfter?:string|null)=>{
  if(signal?.aborted)return
  const gen=++usageGen
  fetchCtrl?.abort()
  const ctrl=new AbortController()
  fetchCtrl=ctrl
  refreshing=true
  if(lastUsage)lockClearButtons()
  const onParentAbort=()=>ctrl.abort()
  signal?.addEventListener('abort',onParentAbort,{once:true})
  try{
   const usage=await api('/admin/media/cache','GET',undefined,ctrl.signal)
   if(signal?.aborted||ctrl.signal.aborted||gen!==usageGen||!host.isConnected)return
   if(!usage||typeof usage!=='object'||Array.isArray(usage)){
    throw Error(t('预览缓存统计返回格式异常，暂无法确认占用。|Invalid preview cache usage response; occupancy could not be verified.|プレビューキャッシュ使用量の応答形式が不正なため確認できませんでした。'))
   }
   refreshing=false
   staleUsage=false
   refreshErr=''
   lastUsage=usage as Data
   renderUsage(lastUsage,focusAfter)
  }catch(e){
   if(signal?.aborted||ctrl.signal.aborted||gen!==usageGen||!host.isConnected)return
   refreshing=false
   if(lastUsage){
    staleUsage=true
    const errText=t('刷新预览缓存占用失败，以下仍为上次成功获取的数据，清空操作已暂停；请先点击「刷新占用」核实：|Failed to refresh preview cache usage; values below are from the last successful load and clear actions are paused. Click Refresh usage to verify: |プレビューキャッシュ使用量の更新に失敗しました（以下は前回取得時の値のため消去操作を一時停止しています）。「使用量を更新」で確認してください：')+message(e)
    refreshErr=errText
    if(manual)toast(errText,true)
    renderUsage(lastUsage,focusAfter)
    return
   }
   const errEl=h('div','error',message(e))
   errEl.setAttribute('role','alert')
   const retryBtn=btn(retry,()=>void refreshUsage(true,'retry'),'outline')
   retryBtn.dataset.cacheAction='retry'
   host.replaceChildren(card(title('预览缓存占用与清理|Preview cache usage & cleanup|プレビューキャッシュ使用量と整理'),errEl,row(retryBtn)))
   focusCacheControl(focusAfter)
  }finally{
   signal?.removeEventListener('abort',onParentAbort)
   if(fetchCtrl===ctrl){fetchCtrl=null;refreshing=false}
  }
 }

 host.replaceChildren(card(h('div','loading',t('加载中…|Loading…|読み込み中…'))))
 void refreshUsage(false)
 return {el:host,refresh:()=>refreshUsage(false)}
}
const confirmRetry='此远端曾拒绝授权。请在服务器上核对凭据后再确认重试。|Access was rejected. Check credentials on the server before retrying.|認証が拒否されました。サーバーで認証情報を確認してから再試行してください。'
let addPoolOpenSeq=0
async function editPool(p?:Data,signal?:AbortSignal){
 if(signal?.aborted)return
 const mySeq=++addPoolOpenSeq
 let drivers:Data[]=[]
 if(!p){
  let rawDrivers:unknown
  try{
   rawDrivers=await list('/admin/drivers',signal)
  }catch(e){
   if(signal?.aborted||mySeq!==addPoolOpenSeq||document.querySelector('dialog[open]'))return
   throw e
  }
  if(signal?.aborted||mySeq!==addPoolOpenSeq||document.querySelector('dialog[open]'))return
  if(!Array.isArray(rawDrivers)||(rawDrivers as unknown[]).some(x=>!isPlainObj(x))){
   throw Error(t('存储驱动列表返回格式异常，请稍后重试。|Invalid storage drivers response. Please retry.|ストレージドライバー一覧の応答形式が不正です。再試行してください。'))
  }
  drivers=rawDrivers as Data[]
 }
 const choices=Object.fromEntries(drivers.filter(x=>x.available===true&&x.id).map(x=>[x.id||x.driver||x.name,x.name||x.driver||x.id]))
 if(!p&&!Object.keys(choices).length){
  const emptyDlg=modal(adminPages.pools,hint(disabled),...drivers.map(facts))
  const onAbort=()=>{if(emptyDlg.open)emptyDlg.close()}
  signal?.addEventListener('abort',onAbort,{once:true})
  emptyDlg.addEventListener('close',()=>{signal?.removeEventListener('abort',onAbort)},{once:true})
  return
 }
 if(p){
 const editHints:Child[]=[h('strong','wrap',`${String(p.name||p.id)} (${String(p.id||'')})`)]
 const ms=String(p.mountStatus||'')
 if(p.status==='readonly'){
  if(p.sentinelOk===false||ms==='mount_lost'||ms==='mount_invalid'){
   const warn=h('p','error snapAlert',t('当前池哨兵缺失或挂载异常，服务端将拒绝从只读切换为读写；请先修复宿主机挂载与 .drive 哨兵。|Pool sentinel is missing or mount is invalid. The server will reject switching from read-only to Active until host mount and .drive sentinel are restored.|プールマーカー欠落またはマウント異常のため、読み取り専用から有効への切替はサーバー側で拒否されます。先にホストマウントと .drive を復旧してください。'))
   warn.setAttribute('role','alert')
   editHints.push(warn)
  }else if(p.driver==='local'&&p.id!=='default'&&ms==='same_fs_as_bulk'){
   editHints.push(hint('提示：该池当前为只读且仍与默认存储根（BULK_DIR）位于同一文件系统（same_fs_as_bulk）。若计划接入第二块独立硬盘，请勿切换为读写；仅在确认作为合法同盘多池启用、或仅修改名称/预算/权重时继续。切换为读写时服务端将执行实际写入与回读校验。|Note: this read-only pool currently shares the BULK_DIR filesystem (same_fs_as_bulk). Do not switch to Active if attaching a second HDD; continue only for a legitimate same-disk pool or metadata edits. Switching to Active runs a server-side write/readback verification.|注意：この読み取り専用プールは現在も BULK_DIR と同一ファイルシステム（same_fs_as_bulk）上にあります。2台目のHDDを接続する予定の場合は有効化せず、同一ディスク運用または名称・予算・重みの変更のみ続行してください。有効化時にはサーバー側で実書き込み・読戻検証を実行します。'))
  }else if(p.driver==='local'&&p.id!=='default'&&ms==='separate_fs'){
   editHints.push(hint('当前检测到独立文件系统挂载点（st.Dev 不同于 BULK_DIR，非物理单盘证明）且哨兵有效；切换为读写时服务端将执行真实写入与回读校验，校验通过后才会启用。|Distinct filesystem mount (st.Dev differs from BULK_DIR; not physical-disk proof) with valid sentinel detected. Switching to Active runs a server-side write/readback verification before enabling.|独立ファイルシステムマウント（BULK_DIRと異なるst.Dev・物理単盤証明ではない）と有効なマーカーを検出済みです。有効化時にはサーバー側で実書き込み・読戻検証を実行してから有効になります。'))
  }
 }
 const capSummaryParts=[
  t(labels.writable)+'：'+formatPoolWritable(p),
  t(labels.physicalFree)+'：'+capSize(p.physicalFree),
  t(poolUsedLabel)+'：'+capSize(p.used)+formatPoolBudgetPart(p),
  finiteNonNeg(p.deadBytes)&&p.deadBytes>0?t(labels.deadBytes)+'：'+size(p.deadBytes):'',
  finiteNonNeg(p.reserved)&&p.reserved>0?formatPoolReservedFact(p):''
 ].filter(Boolean)
 editHints.push(hint(capSummaryParts.join(' · ')))
 let d:HTMLDialogElement|null=null
 const initWeightMode=p.weightMode==='manual'?'manual':'auto'
 const storedFallbackWeight=Math.max(1,Number(p.weight||1))
 const wmSel=select('weightMode',poolWeightModeChoices,initWeightMode)
 const wIn=input('weight','number',storedFallbackWeight);wIn.min='1';wIn.max='1000'
 const wField=field(labels.weight,wIn,initWeightMode==='manual')
 const wFallbackHint=h('p','muted wrap',t('当前已保存的回退备用数值权重：%n（仅当该池处于混用「自动/手动」的规则档，或物理可写容量未知时才会采用；如需更改备用值，可先切换为「手动」保存后再切回「自动」）。|Stored fallback numeric weight: %n (only used if this pool is in a mixed Auto/Manual tier or has unknown physical writable capacity; to change it, save in Manual mode first and switch back to Auto).|保存済みの予備数値重み：%n（自動／手動の混在ルールや物理容量不明時のフォールバックにのみ使用されます。変更する場合は一度「手動」で保存してから「自動」へ戻してください）。').replace('%n',String(storedFallbackWeight)))
 const syncWeightEdit=()=>{
  const isManual=wmSel.value==='manual'
  wIn.disabled=!isManual
  wIn.required=isManual
  wField.hidden=!isManual
  wFallbackHint.hidden=isManual
 }
 wmSel.onchange=syncWeightEdit
 syncWeightEdit()
 const isDefaultActive=p.id==='default'&&p.status==='active'
 const statusSel=isDefaultActive?null:select('status',{active:'读写|Active|有効',readonly:'只读|Read only|読み取り'},p.status)
 const roReasonIn=input('reason','text','')
 roReasonIn.placeholder=t('请填写设为只读的原因（例如：磁盘排查、准备迁出退池）|Enter reason for read-only mode (e.g., disk check or preparing retirement)|読み取り専用にする理由を入力（例：ディスク点検・退避準備）')
 const roReasonField=field('设为只读的原因|Reason for read-only mode|読み取り専用の理由',roReasonIn,true)
 const roImmediateHint=hint('设为只读将立即生效：停止新上传、副本与迁入，原有文件可读可迁出；用户仍可删除文件，但物理清理推迟至恢复读写后执行（在途已预占上传仍可完成）。|Read-only takes effect immediately: blocks new uploads, replicas, and incoming migrations while existing files remain readable and migratable out. Users can still delete files, with physical cleanup deferred until writes are restored (already-reserved uploads can finish).|読み取り専用は即時反映され、新規アップロード・複製・移行受入を停止します（既存ファイルの閲覧・移行元からの搬出は継続、物理削除は書き込み再開まで延期、予約済みアップロードは完了可能）。')
 const syncReadonlyReason=()=>{
  const switchingToRO=Boolean(!isDefaultActive&&p.status==='active'&&statusSel&&statusSel.value==='readonly')
  roReasonIn.disabled=!switchingToRO
  roReasonIn.required=switchingToRO
  roReasonField.hidden=!switchingToRO
  roImmediateHint.hidden=!switchingToRO
 }
 if(statusSel)statusSel.onchange=syncReadonlyReason
 syncReadonlyReason()
 const savePool=async(v:Data)=>{
  const nextStatus=isDefaultActive?'active':String(v.status||p.status||'active')
  const body:Data={name:v.name,budget:v.budget,status:nextStatus,weightMode:wmSel.value}
  if(wmSel.value==='manual')body.weight=Number(v.weight)
  if(!isDefaultActive&&p.status==='active'&&nextStatus==='readonly'){
   const reason=String(v.reason||'').trim()
   if(!reason)throw Error(t('将非默认池设为只读时须填写原因|A reason is required when setting a pool to read-only|読み取り専用へ変更する理由を入力してください'))
   if(Array.from(reason).length>200)throw Error(t('设为只读的原因不能超过 200 个字符|Reason cannot exceed 200 characters|読み取り専用の理由は200文字以内で入力してください'))
   if(/[\u0000-\u001f\u007f-\u009f]/.test(reason))throw Error(t('设为只读的原因不能包含控制字符|Reason cannot contain control characters|読み取り専用の理由に制御文字は使用できません'))
   body.reason=reason
  }
  await patch('/admin/pools/'+id(p.id),body)
  if(signal?.aborted)return
  pendingPoolFocus=String(p.id||'')
  d?.close();await refresh()
 }
 d=modal(adminPages.pools,...editHints,topErrorForm(save,async v=>{
  if(p.status==='readonly'&&v.status==='active'&&p.driver==='local'&&p.id!=='default'&&ms==='same_fs_as_bulk'){
   ask('确认以同盘多池启用读写|Confirm enabling on BULK_DIR filesystem|同一ファイルシステムでの有効化確認',
    t('该池当前仍与默认存储根（BULK_DIR）共用同一文件系统（same_fs_as_bulk）。若您原本计划接入第二块独立硬盘，请点击「取消」并先完成宿主机挂载、移动 .drive 与重建 drive 容器；仅在确认作为合法同盘多池启用读写时才继续（服务端仍将校验哨兵与实际写入权限）。|This pool still shares the BULK_DIR filesystem (same_fs_as_bulk). If you intended to attach a second HDD, click Cancel and complete host mount, .drive move, and drive recreation first. Continue only to enable it as a same-disk pool (the server will still verify sentinel and write permissions).|このプールは現在も BULK_DIR と同一ファイルシステム（same_fs_as_bulk）を共有しています。2台目の独立HDDを接続する予定だった場合はキャンセルし、ホストマウント・.drive移動・drive再作成を完了してください。同一ディスクの複数プールとして有効化する場合のみ続行してください（サーバー側でマーカーと実書き込み検証を実施します）。'),
    ()=>savePool(v))
   return
  }
  await savePool(v)
 },itemField('name','text',p.name,true),itemField('budget','number',p.budget),hint('预算单位为字节（本地池 0 表示不限）。预算同时扣除文件与副本已用、打包暂未释放空间与池级写入预占（上传及正在写入此池的跨所有者复制）；删除或迁出小文件不会立即释放打包空间。|Budget in bytes (0 = no limit for local pools). Budget deducts files & copies used, unreleased pack space, and pool-level write reservations (uploads and active cross-owner copies); deleting or migrating small files does not free pack space immediately.|予算はバイト単位です（ローカルプールは 0 で上限なし）。予算からはファイル・コピー使用量・パック内未解放容量・プール書き込み予約（アップロードおよび実行中の所有者間コピー）が差し引かれ、小ファイルの削除や移行では直ちに空きません。'),field(labels.weightMode,wmSel),wField,wFallbackHint,hint(poolWeightFallbackNote),isDefaultActive?hint('默认存储池不可手动设为只读（POOL-09 仅适用于非默认存储池）。|The default pool cannot be manually set to read-only (POOL-09 applies only to non-default pools).|既定プールは手動で読み取り専用にできません（POOL-09 は非既定プールのみ対象です）。'):field(labels.status,statusSel!),roReasonField,roImmediateHint))
 const onEditAbort=()=>{if(d?.open)d.close()}
 signal?.addEventListener('abort',onEditAbort,{once:true})
 d.addEventListener('close',()=>{signal?.removeEventListener('abort',onEditAbort)},{once:true})
 return
 }
 const box=div(),d=modal(adminPages.pools,box),draft:Data={budget:0,weightMode:'auto',weight:1,status:'active'}
 let stepCtrl:AbortController|null=null
 const onWizardAbort=()=>{stepCtrl?.abort();stepCtrl=null;if(d.open)d.close()}
 signal?.addEventListener('abort',onWizardAbort,{once:true})
 d.addEventListener('close',()=>{signal?.removeEventListener('abort',onWizardAbort);stepCtrl?.abort();stepCtrl=null},{once:true})
 const steps=['存储类型|Driver|ドライバー','名称和位置|Name and location|名前と場所','容量与权重|Capacity and weight|容量と重み','检查可用空间|Check available space|空き容量の確認','确认启用|Enable pool|有効化']
 const show=(n:number,moveFocus=false):void=>{
 stepCtrl?.abort();stepCtrl=null
 const fields:Child[]=[]
 const remote=draft.driver?.startsWith('profile-')
 if(!n)fields.push(field(labels.driver,select('driver',choices,draft.driver)))
 if(n===1){
  fields.push(itemField('name','text',draft.name,true))
  if(remote){
   fields.push(hint('服务器将使用已批准的远端配置，启用时检查连接和存储标记。|The server checks the approved remote profile and marker when enabled.|有効化時に承認済みの接続先とマーカーを確認します。'))
  }else{
   fields.push(
    field(labels.status,select('status',{
     active:'立即启用读写（同盘多池，不中断在途上传）|Active immediately (same-disk pool, keeps in-flight uploads running)|即時有効化（同一ディスク・進行中アップロード中断なし）',
     readonly:'先创建为只读（等待宿主机挂载第二块硬盘并核验后再启用）|Create as read-only (mount second disk on host & verify before enabling)|読み取り専用で作成（2台目のHDDマウントと検証後に有効化）'
    },String(draft.status||'active'))),
    hint('路径仅由服务器分配在 BULK_DIR/<池编号>（不接受宿主机路径）。若立即启用，将作为同盘逻辑池与默认存储根共用容量组，无需重启且不中断在途上传；若计划接入第二块独立 HDD，建议先创建为「只读」，记下池编号后按 deploy/README.md 挂载独立卷、移动 .drive 并重建 drive 容器，核对独立文件系统挂载点与检测通过后再切为读写。|Paths are server-assigned under BULK_DIR/<pool-id> (host paths are never accepted). Active creates a same-disk pool sharing BULK_DIR immediately without restart or interrupting uploads. For a second HDD, create as read-only first, note the pool ID, mount the disk and move .drive per deploy/README.md, recreate drive, then verify mount identity and Probe before enabling writes.|パスはサーバーが BULK_DIR/<プールID> に自動割り当てします（ホストパスは指定不可）。即時有効化は再起動不要で進行中アップロードを中断せず同一ディスク上に作成します。2台目のHDDを接続する場合は読み取り専用で作成し、deploy/README.md に沿ってマウント・.drive 移動・drive 再作成後にマウント種別と確認を行ってから有効化してください。')
   )
  }
 }
 if(n===2){
 const curWM=draft.weightMode==='manual'?'manual':'auto'
 const wmSel=select('weightMode',poolWeightModeChoices,curWM)
 const weight=input('weight','number',Math.max(1,Number(draft.weight||1)));weight.min='1';weight.max='1000'
 const wField=field(labels.weight,weight,curWM==='manual')
 const syncWM=()=>{
  const isManual=wmSel.value==='manual'
  weight.disabled=!isManual
  weight.required=isManual
  wField.hidden=!isManual
 }
 wmSel.onchange=syncWM
 syncWM()
 fields.push(itemField('budget','number',draft.budget,true),hint(remote?'远端预算必须大于 0 字节。|Remote budget must be positive.|リモート容量には正のバイト数を指定してください。':'单位为字节，0 表示不限制（接入第二块硬盘后再按实际容量调整也可）。|Bytes, 0 for no limit (can also be adjusted after mounting a second disk).|バイト、0で制限なし（2台目のディスク接続後に調整も可能です）。'),field(labels.weightMode,wmSel,true),wField,hint(poolWeightFallbackNote))
 }
 if(n===3){
 const check=div()
 fields.push(check)
 if(!remote){
  fields.push(hint('此处可用空间仅反映默认存储根（BULK_DIR）当前所在文件系统；若选择只读待接入第二块独立硬盘，实际容量将在挂载并重建 drive 后按该池目录实测。|Free space shown here reflects BULK_DIR only. If creating a read-only pool for a second HDD, its actual capacity will be measured once mounted and drive is recreated.|ここでの空き容量は BULK_DIR のファイルシステムのみを示します。2台目のHDD向けに読み取り専用で作成した場合、実容量はマウントと drive 再作成後に実測されます。'))
 }
 const ctrl=new AbortController()
 stepCtrl=ctrl
 void load(check,async()=>[facts(await api('/admin/hardware','GET',undefined,ctrl.signal))],ctrl.signal)
 }
 if(n===4){
  const summaryDraft:Data={...draft}
  if(remote)delete summaryDraft.status
  if(summaryDraft.weightMode!=='manual')delete summaryDraft.weight
  fields.push(facts(summaryDraft),remote?hint('数据将发送到此远端位置。请确认站点有权使用该存储。|Data will be sent to this remote storage. Confirm authorization before enabling it.|データは接続先に送信されます。利用権限を確認してください。'):draft.status==='readonly'?hint('将以只读模式创建（不承接新上传）。创建后请复制服务端分配的池编号，按 deploy/README.md 接入独立卷并验证通过后再改为读写。|Will be created read-only (no new uploads). Copy the server-assigned pool ID afterwards, attach the volume per deploy/README.md, and verify before switching to Active.|読み取り専用で作成されます（新規アップロード対象外）。作成後に割り当てられたプールIDをコピーし、deploy/README.md に沿って接続・検証してから有効化してください。'):hint('将立即作为活跃本地池启用，不影响当前在途上传。|Will be enabled immediately as an active local pool without interrupting in-flight uploads.|アクティブなローカルプールとして即時有効化され、進行中のアップロードは中断されません。'))
 }
 const stepTitle=title(steps[n])
 stepTitle.tabIndex=-1
 box.replaceChildren(hint((n+1)+' / 5'),stepTitle,topErrorForm(n===4?steps[4]:'下一步|Next|次へ',async v=>{
 if(n===2&&remote&&v.budget<1)throw Error(t('请输入有效的远端预算|Enter a positive budget|正の容量を入力してください'))
 Object.assign(draft,v)
 if(n===3){
 const {free}=await api('/admin/hardware')
 if(!remote&&draft.status!=='readonly'&&draft.budget>free)throw Error(t('预算超过可用空间|Insufficient free space|容量不足'))
 }
 if(n<4)return show(n+1,true)
 const payload:Data={...draft}
 if(remote)delete payload.status
 if(payload.weightMode!=='manual')delete payload.weight
 let created:Data|null=null
 try{created=await post('/admin/pools',payload)}
 catch(e){
 if(!(e instanceof ApiError)||e.code!=='confirmation')throw e
 ask(retry,confirmRetry,async()=>{
 await post('/admin/pools',{...payload,confirm:true})
 d.close();await refresh()
 })
 return
 }
 d.close();await refresh()
 if(!remote&&draft.status==='readonly'&&created?.id){
  const newId=String(created.id)
  queueMicrotask(()=>{
   if(signal?.aborted)return
   const doneCtrl=new AbortController()
   let doneDlg:HTMLDialogElement
   const copyPoolIdBtn:HTMLButtonElement=btn('复制池编号|Copy pool ID|プールIDをコピー',()=>copyStrict(
    newId,
    '已复制池编号|Pool ID copied|プールIDをコピーしました',
    false,
    ()=>{if(doneDlg.open&&copyPoolIdBtn.isConnected&&!copyPoolIdBtn.disabled)copyPoolIdBtn.focus({preventScroll:true})},
    {signal:doneCtrl.signal,isActive:()=>doneDlg.open&&copyPoolIdBtn.isConnected}
   ),'primary')
   doneDlg=modal('已创建只读本地池（待接入独立卷）|Read-only local pool created|読み取り専用ローカルプール作成完了',
    hint('服务端已分配池编号，且当前为只读（不承接新写入）。请按 deploy/README.md 将该池 .drive 移至第二块硬盘并在 compose.override.yml 中绑定挂载至容器内对应路径后重建 drive，再核对挂载身份与执行「检测」。|Pool ID assigned in read-only mode (no new writes). Follow deploy/README.md to move .drive onto the second disk, bind-mount the container path in compose.override.yml, recreate drive, then verify mount identity and run Probe.|プールIDが読み取り専用で割り当てられました。deploy/README.md に沿って .drive を2台目のディスクへ移動し compose.override.yml でバインドマウント、drive 再作成後にマウント種別と「確認」を検証してください。'),
    h('code','wrap qrUrlText','BULK_DIR/'+newId),
    row(copyPoolIdBtn,btn(closeText,()=>doneDlg.close(),'end outline'))
   )
   const onDoneAbort=()=>{doneCtrl.abort();if(doneDlg.open)doneDlg.close()}
   signal?.addEventListener('abort',onDoneAbort,{once:true})
   doneDlg.addEventListener('close',()=>{signal?.removeEventListener('abort',onDoneAbort);doneCtrl.abort()},{once:true})
  })
 }
 },...fields),n>0?btn(back,()=>show(n-1,true),'outline'):'')
 if(moveFocus){d.scrollTop=0;stepTitle.focus({preventScroll:true})}
 }
 show(0)
}
const nodeLabel='节点登记|Node enrollments|ノード登録'
let activeAdminUserId='',activeAdminViewerId=''
let pendingSectionFocus:string|null=null
let pendingPoolFocus:string|null=null
const poolOpInFlightKeys=new Set<string>()
const KNOWN_POOL_JOB_STATUSES=new Set(['queued','running','paused','done','failed','cancelled'])
function nodeEnrollments(signal?:AbortSignal){
 if(signal?.aborted)return null
 const area=div(),d=modal(nodeLabel,hint('仅限服务器已配置的独立节点。一次性登记码 15 分钟内有效，请核对证书指纹后再批准；撤销后阻断新的远端访问与转存，不保证中止在途传输，本地已有副本仍可读取。|Only server-configured node profiles can enroll. One-time codes expire in 15 minutes; verify the certificate fingerprint before approving. Revocation blocks new remote access and transfers, does not abort in-flight transfers, and existing local copies remain readable.|サーバー設定済みのノードのみ登録できます。ワンタイムコードは15分間有効です。証明書フィンガープリントを確認して承認してください。取消は新規のリモートアクセスと転送を遮断します（実行中の転送中断は保証せず、ローカルの既存コピーは引き続き読み取り可能です）。'),area)
 let reqCtrl:AbortController|null=null
 let closed=false
 const onRouteChange=()=>{closed=true;reqCtrl?.abort();reqCtrl=null;if(d.open)d.close()}
 window.addEventListener('hashchange',onRouteChange,{once:true})
 d.addEventListener('close',()=>{window.removeEventListener('hashchange',onRouteChange);closed=true;reqCtrl?.abort();reqCtrl=null},{once:true})
 const update=():Promise<void>=>{
  if(closed)return Promise.resolve()
  reqCtrl?.abort()
  const ctrl=new AbortController()
  reqCtrl=ctrl
  return load(area,async()=>{
  const [rows,drivers]=await Promise.all([list('/admin/nodes',ctrl.signal),list('/admin/drivers',ctrl.signal)])
  if(closed||ctrl.signal.aborted)return []
  const nodeProfiles=drivers.filter(x=>x.driver==='node'&&typeof x.id==='string'&&x.id.startsWith('profile-'))
  const opts=Object.fromEntries(nodeProfiles.map(x=>[String(x.id).slice(8),String(x.name||x.id)]))
  const issue=Object.keys(opts).length?card(topErrorForm('签发一次性登记码|Issue enrollment code|登録コードを発行',async v=>{
   const res=await post('/admin/nodes',v)
   const codeStr=String(res.code||'')
   let codeDlg:HTMLDialogElement
   const copyCodeBtn:HTMLButtonElement=btn('复制|Copy|コピー',()=>copyStrict(codeStr,'已复制登记码|Enrollment code copied|登録コードをコピーしました',false,()=>{if(codeDlg.open&&copyCodeBtn.isConnected)copyCodeBtn.focus({preventScroll:true})}),'primary')
   codeDlg=modal(nodeLabel,hint('请仅在目标节点配置时使用此一次性登记码，关闭后不再显示。|Use this one-time code on the node. It will not be shown again.|このワンタイムコードは再表示されません。'),h('code','wrap qrUrlText',codeStr),row(copyCodeBtn,btn(closeText,()=>codeDlg.close(),'outline')))
   await update()
  },field(labels.profile,select('profile',opts),true))):hint('服务器尚未配置节点类型存储配置。|No node storage profiles configured on the server.|ノード用の設定がありません。')
  const items=rows.length?rows.map(r=>{
   const path='/admin/nodes/'+id(r.id),ops=row()
   if(r.status==='pending')ops.append(btn('批准|Approve|承認',()=>ask('批准|Approve|承認',String(r.nodeId||r.profile),async()=>{await post(path+'/approve');await update();await refresh()}),'primary'),btn('拒绝|Reject|却下',()=>ask('拒绝|Reject|却下',String(r.nodeId||r.profile),async()=>{await post(path+'/reject');await update();await refresh()}),'danger'))
   else if(r.status==='issued'||r.status==='approved')ops.append(btn('撤销|Revoke|取り消す',()=>ask('撤销|Revoke|取り消す',String(r.nodeId||r.profile),async()=>{await del(path);await update();await refresh()}),'danger'))
   return card(row(h('strong','wrap',String(r.nodeId||r.profile)),hint(statusName(String(r.status||'')))),facts(r),ops)
  }):[hint(empty)]
  return [issue,row(btn('刷新|Refresh|更新',update,'outline')),...items]
  },ctrl.signal)
 }
 d.append(row(btn(closeText,()=>d.close(),'end outline')))
 void update()
 return d
}
function jobsRecords(signal?:AbortSignal,onRegisterRefresh?:(fn:()=>Promise<void>)=>void){
 const path='/admin/jobs',box=div(),ops=row()
 const mountHash=location.hash
 const isViewStale=()=>Boolean(signal?.aborted||location.hash!==mountHash)
 if(root())ops.append(link(adminPages.pools,'admin/pools','outline'),btn(transfersLabel,()=>openTransfers('',{signal})))
 const filter=input('q','search')
 filter.placeholder=t('筛选|Filter|絞り込み')
 filter.setAttribute('aria-label',t('筛选后台任务|Filter background jobs|バックグラウンドタスクを絞り込み'))
 const filterIme=trackIme(filter,signal)
 let initKind=''
 try{
  initKind=sessionStorage.getItem('drive.admin.jobs.kind')||''
  if(initKind)sessionStorage.removeItem('drive.admin.jobs.kind')
 }catch{}
 const kindFilter=select('jobKind',{
  '':'全部类型|All types|すべての種別',
  probe:'媒体探测|Media probe|メディア解析',
  transcode:'视频转码|Video transcoding|動画変換',
  copy:'复制|Copy|コピー',
  migrate:'存储池迁移|Pool migration|プール移行',
  replicate:'存储池复制|Pool replication|プール複製'
 },'')
 kindFilter.setAttribute('aria-label',t('按任务类型筛选|Filter by job type|タスク種別で絞り込み'))
 const statusFilter=select('jobStatus',{
  '':'全部状态|All statuses|すべての状態',
  queued:'排队中|Queued|待機中',
  running:'进行中|Running|実行中',
  paused:'已暂停|Paused|一時停止',
  done:'完成|Done|完了',
  failed:'失败|Failed|失敗',
  cancelled:'已取消|Cancelled|中止済み'
 },'')
 statusFilter.setAttribute('aria-label',t('按任务状态筛选|Filter by job status|タスク状態で絞り込み'))
 if(initKind){
  if(!Array.from(kindFilter.options).some(o=>o.value===initKind))kindFilter.add(new Option(statusName(initKind),initKind))
  kindFilter.value=initKind
 }
 const filterBar=row(kindFilter,statusFilter,filter)
 const filterNotice=div()
 filterNotice.hidden=true
 const jobsLive=h('span','srOnly')
 jobsLive.setAttribute('role','status')
 jobsLive.setAttribute('aria-live','polite')
 jobsLive.setAttribute('aria-atomic','true')
 const table=div()
 let rows:Data[]=[]
 let loadedOnce=false,reqSeq=0,announceSeq=0,focusWaitSeq=0,userSwitchGen=0
 let presetKind=initKind,announcedPreset=false,missingJobNotice=''
 let reqCtrl:AbortController|null=null
 let pendingJobFocus:{id:string;role:string}|null=null
 let pendingSilentReload=false,needsOnlineRefresh=false,offlineDuringLoad=false
 let activeCardJobId=''
 const openIds=new Set<string>()
 const hasActiveJobs=()=>rows.some(r=>['queued','running','paused'].includes(String(r.status||'')))
 const markSwitchedToJob=(targetId:string)=>{
  if(!targetId)return
  if(activeCardJobId&&activeCardJobId!==targetId)userSwitchGen++
  activeCardJobId=targetId
  if(pendingJobFocus&&pendingJobFocus.id!==targetId){
   pendingJobFocus=null
   focusWaitSeq++
   userSwitchGen++
  }
 }
 table.addEventListener('focusin',ev=>{
  const cardEl=ev.target instanceof Element?ev.target.closest<HTMLElement>('[data-job-id]'):null
  const jid=cardEl?.dataset.jobId||''
  if(jid)markSwitchedToJob(jid)
 },{signal})
 const announceJobs=(msg:string)=>{
  if(!msg||isViewStale()||!box.isConnected)return
  const s=++announceSeq
  jobsLive.textContent=''
  window.setTimeout(()=>{if(!isViewStale()&&s===announceSeq&&box.isConnected)jobsLive.textContent=msg},50)
 }
 const canFocusJobs=()=>{
  if(isViewStale()||!box.isConnected||document.querySelector('dialog[open]'))return false
  const active=document.activeElement
  return !active||active===document.body||!active.isConnected||box.contains(active)
 }
 const clearJobsFilters=(moveFocus=false)=>{
  pendingJobFocus=null
  focusWaitSeq++
  userSwitchGen++
  kindFilter.value=''
  statusFilter.value=''
  filter.value=''
  presetKind=''
  missingJobNotice=''
  renderJobs()
  if(moveFocus&&filter.isConnected&&canFocusJobs())filter.focus({preventScroll:true})
 }
 const renderFilterNotice=(matchedCount:number)=>{
  const wantKind=kindFilter.value
  const wantStatus=statusFilter.value
  const needle=filter.value.trim()
  const hasFilter=Boolean(wantKind||wantStatus||needle)
  if(!hasFilter&&!missingJobNotice){
   filterNotice.hidden=true
   filterNotice.replaceChildren()
   return
  }
  const kids:HTMLElement[]=[]
  if(missingJobNotice){
   const missEl=h('p','envNotice wrap',missingJobNotice)
   missEl.setAttribute('role','status')
   kids.push(missEl)
  }
  if(hasFilter){
   const parts:string[]=[]
   if(wantKind)parts.push(`${t('类型|Type|種別')}：${statusName(wantKind)||wantKind}`)
   if(wantStatus)parts.push(`${t('状态|Status|状態')}：${statusName(wantStatus)||wantStatus}`)
   if(needle)parts.push(`${t('关键词|Keyword|キーワード')}：${needle}`)
   const prefix=presetKind&&wantKind===presetKind&&!wantStatus&&!needle
    ?t('已按仪表盘所选类型筛选|Filtered by dashboard selection|ダッシュボード選択で絞り込み中')
    :t('当前筛选|Active filter|絞り込み中')
   const noteEl=h('p','muted wrap',`${prefix}（${parts.join(' · ')}）· ${t('匹配|Matched|一致')} ${matchedCount} / ${rows.length}`)
   noteEl.setAttribute('role','status')
   kids.push(row(noteEl,btn('清除筛选|Clear filters|絞り込みを解除',()=>clearJobsFilters(true),'outline')))
  }
  filterNotice.hidden=false
  filterNotice.replaceChildren(...kids)
 }
 const restoreJobCardFocus=(targetId:string,targetRole:string,waitSeq?:number)=>{
  const myFocusSeq=waitSeq??++focusWaitSeq
  if(isViewStale()||!box.isConnected||myFocusSeq!==focusWaitSeq)return
  const openDlg=document.querySelector<HTMLDialogElement>('dialog[open]')
  if(openDlg){
   openDlg.addEventListener('close',()=>{queueMicrotask(()=>restoreJobCardFocus(targetId,targetRole,myFocusSeq))},{once:true})
   return
  }
  if(!canFocusJobs())return
  const active=document.activeElement
  const inSameCard=Boolean(targetId&&active instanceof HTMLElement&&active.closest<HTMLElement>('[data-job-id]')?.dataset.jobId===targetId)
  if(active&&active!==document.body&&active.isConnected&&!inSameCard)return
  let targetCard:HTMLElement|null=null
  if(targetId){
   for(const ch of Array.from(table.children)){
    if(ch instanceof HTMLElement&&ch.dataset.jobId===targetId){targetCard=ch;break}
   }
  }
  if(targetCard){
   const target=(targetRole?targetCard.querySelector<HTMLElement>(`[data-job-role="${targetRole}"]:not(:disabled)`):null)
    ||targetCard.querySelector<HTMLElement>('summary,button:not(:disabled)')
    ||filter
   if(target.isConnected)target.focus({preventScroll:true})
   return
  }
  if(targetId){
   const hiddenByFilter=rows.some(r=>String(r.id||'')===targetId)
   missingJobNotice=hiddenByFilter
    ?t('原任务（%id）当前被筛选条件隐藏，未自动定位到其他任务；可点击「清除筛选」查看。|Target job (%id) is currently hidden by active filters (focus did not move to another job). Click Clear filters to view all.|対象タスク（%id）は現在の絞り込み条件で非表示になっています（別タスクへ自動移動していません）。「絞り込みを解除」で確認できます。').replace('%id',targetId)
    :t('原任务（%id）已不在当前后台任务列表中，未自动定位到其他任务。|Target job (%id) is no longer in the background jobs list (focus did not move to another job).|対象タスク（%id）は現在のバックグラウンドタスク一覧にありません（別タスクへ自動移動していません）。').replace('%id',targetId)
   renderFilterNotice(Array.from(table.children).filter(ch=>ch instanceof HTMLElement&&Boolean(ch.dataset.jobId)).length)
   announceJobs(missingJobNotice)
   const fallback=filterNotice.querySelector<HTMLElement>('button:not(:disabled)')||filter
   if(fallback.isConnected)fallback.focus({preventScroll:true})
   return
  }
  if(filter.isConnected)filter.focus({preventScroll:true})
 }
 signal?.addEventListener('abort',()=>{reqSeq++;announceSeq++;focusWaitSeq++;reqCtrl?.abort();reqCtrl=null},{once:true})
 const renderJobs=()=>{
  const activeEl=document.activeElement instanceof HTMLElement?document.activeElement:null
  const activeCard=activeEl&&table.contains(activeEl)?activeEl.closest<HTMLElement>('[data-job-id]'):null
  const activeJobId=activeCard?.dataset.jobId||''
  const pending=pendingJobFocus
  pendingJobFocus=null
  const pendingBlockedByUserFocus=Boolean(
   pending&&activeEl&&activeEl!==document.body&&activeEl.isConnected&&(!activeJobId||activeJobId!==pending.id)
  )
  const effPending=pendingBlockedByUserFocus?null:pending
  const focusedId=effPending?.id||activeJobId
  const focusedRole=effPending?.role||(activeJobId?(activeEl?.dataset.jobRole||(activeEl?.tagName==='SUMMARY'?'summary':'')):'')
  const canRestoreFocus=Boolean(focusedId)&&(Boolean(effPending)||!document.querySelector('dialog[open]'))
  const existing=new Map<string,HTMLElement>()
  for(const ch of Array.from(table.children)){
   if(ch instanceof HTMLElement&&ch.dataset.jobId)existing.set(ch.dataset.jobId,ch)
  }
  const needle=filter.value.toLowerCase()
  const wantKind=kindFilter.value
  const wantStatus=statusFilter.value
  const hasActiveFilter=Boolean(wantKind||wantStatus||needle.trim())
  const matched=rows.filter(x=>{
   if(wantKind&&String(x.kind||'')!==wantKind)return false
   if(wantStatus&&String(x.status||'')!==wantStatus)return false
   return !needle||Object.values(x).join(' ').toLowerCase().includes(needle)
  })
  renderFilterNotice(matched.length)
  if(!matched.length){
   if(hasActiveFilter){
    const kindLabel=wantKind?(statusName(wantKind)||wantKind):''
    const emptyMsg=presetKind&&wantKind===presetKind&&!wantStatus&&!needle.trim()
     ?(rows.length>0
      ?t('仪表盘所选类型「%k」当前没有匹配任务（列表共 %n 条其他任务，原任务可能已完成或已变更；未自动定位到其他任务）。|No jobs match dashboard selection "%k" (%n other job(s) exist; the original job may have finished or changed, and focus was not moved to another job).|ダッシュボードで選択した種別「%k」に一致するタスクはありません（他に %n 件のタスクあり・元タスクは完了または変更された可能性があり、別タスクへ自動移動していません）。').replace('%k',kindLabel).replace('%n',String(rows.length))
      :t('仪表盘所选类型「%k」当前没有匹配任务（后台任务列表暂无记录，原任务可能已完成或已清理）。|No jobs match dashboard selection "%k" (the background jobs list is currently empty; the original job may have finished or been purged).|ダッシュボードで選択した種別「%k」に一致するタスクはありません（現在タスク一覧は空です）。').replace('%k',kindLabel))
     :(rows.length>0
      ?t('当前筛选条件下没有匹配的后台任务（列表共 %n 条其他任务）；请调整或清除筛选查看全部。|No background jobs match the current filters (%n other job(s) exist). Adjust or clear filters to view all.|現在の絞り込み条件に一致するタスクはありません（他に %n 件のタスクあり）。絞り込みを変更または解除してください。').replace('%n',String(rows.length))
      :t('当前筛选条件下没有匹配的后台任务（后台任务列表暂无记录）。|No background jobs match the current filters (no jobs recorded).|現在の絞り込み条件に一致するタスクはありません（タスク履歴なし）。'))
    const msgEl=h('p','envNotice wrap',emptyMsg)
    msgEl.setAttribute('role','status')
    table.replaceChildren(card(msgEl,row(btn('清除筛选并查看全部|Clear filters & view all|絞り込みを解除して全件表示',()=>clearJobsFilters(true),'outline'))))
   }else{
    table.replaceChildren(hint(empty))
   }
   if(canRestoreFocus)restoreJobCardFocus(focusedId,focusedRole)
   return
  }
  const nodes=matched.map(r=>{
   const jid=String(r.id||''),sig=JSON.stringify(r)
   const reused=existing.get(jid)
   if(reused&&reused.dataset.jobSig===sig)return reused
   const bar=row()
   if(root()&&!['done','cancelled'].includes(String(r.status||''))){
    bar.append(...jobActionButtons(r,(closedEarly?:boolean,startToken?:number)=>{
     if(isViewStale()||!box.isConnected)return
     const stayedOnJob=!closedEarly&&(startToken===undefined||startToken===userSwitchGen)
     if(stayedOnJob){
      pendingJobFocus={id:jid,role:'summary'}
      void reloadJobs(false)
     }else if(reqCtrl){
      pendingSilentReload=true
     }else{
      void reloadJobs(false)
     }
    },{
     signal,
     isStale:()=>isViewStale()||!box.isConnected,
     captureContext:()=>{activeCardJobId=jid;return userSwitchGen},
     onRefreshOnly:()=>{
      if(isViewStale()||!box.isConnected)return
      if(reqCtrl)pendingSilentReload=true
      else void reloadJobs(false)
     }
    }))
   }
   const more=h('details')
   const summary=h('summary','',t('详情|Details|詳細'))
   summary.dataset.jobRole='summary'
   more.append(summary,(r.kind==='migrate'||r.kind==='replicate')?poolJobDetailFacts(r):facts(r))
   more.open=openIds.has(jid)
   more.addEventListener('toggle',()=>{
    if(more.open){openIds.add(jid);markSwitchedToJob(jid)}
    else openIds.delete(jid)
   })
   more.addEventListener('keydown',e=>{
    if(e.key==='Escape'&&more.open){e.preventDefault();e.stopPropagation();more.open=false;summary.focus({preventScroll:true})}
   })
   const jobBlock=r.kind==='transcode'?transcodeJobProgress(r):r.kind==='probe'?probeJobProgress(r):r.kind==='copy'?copyJobProgress(r):poolJobProgress(r,false,signal)
   const cardEl=card(
    jobBlock?null:row(h('strong','wrap',String(statusName(String(r.kind||''))||r.id)),hint(statusName(r.status||date(r.createdAt||r.created)))),
    jobBlock,
    bar,
    more
   )
   cardEl.dataset.jobId=jid
   cardEl.dataset.jobSig=sig
   return cardEl
  })
  const keepSet=new Set<Node>(nodes)
  for(const ch of Array.from(table.children)){if(!keepSet.has(ch))ch.remove()}
  for(let i=0;i<nodes.length;i++){
   if(table.children[i]!==nodes[i])table.insertBefore(nodes[i],table.children[i]||null)
  }
  if(canRestoreFocus&&(Boolean(effPending)||!(document.activeElement instanceof Node&&table.contains(document.activeElement)))){
   restoreJobCardFocus(focusedId,focusedRole)
  }
 }
 filter.oninput=()=>{if(!filterIme.guard()){pendingJobFocus=null;focusWaitSeq++;userSwitchGen++;missingJobNotice='';renderJobs()}}
 filter.addEventListener('compositionend',()=>{pendingJobFocus=null;focusWaitSeq++;userSwitchGen++;missingJobNotice='';renderJobs()},{signal})
 kindFilter.onchange=()=>{pendingJobFocus=null;focusWaitSeq++;userSwitchGen++;missingJobNotice='';if(kindFilter.value!==presetKind)presetKind='';renderJobs()}
 statusFilter.onchange=()=>{pendingJobFocus=null;focusWaitSeq++;userSwitchGen++;missingJobNotice='';renderJobs()}
 const reloadJobs=async(manual=false,fromRetry=false)=>{
  if(isViewStale())return
  if(typeof navigator!=='undefined'&&navigator.onLine===false&&!manual&&loadedOnce){
   needsOnlineRefresh=true
   return
  }
  reqCtrl?.abort()
  const ctrl=new AbortController()
  reqCtrl=ctrl
  offlineDuringLoad=false
  const mySeq=++reqSeq
  if(!loadedOnce)box.replaceChildren(h('div','loading',t('加载中…|Loading…|読み込み中…')))
  try{
   const res:unknown=await api(path,'GET',undefined,ctrl.signal)
   if(isViewStale()||ctrl.signal.aborted||mySeq!==reqSeq)return
   if(!isPlainObj(res)||!Array.isArray(res.items)||(res.items as unknown[]).some(j=>!isPlainObj(j))){
    throw Error(t('后台任务列表返回格式异常，请稍后重试。|Invalid background jobs response. Please retry.|バックグラウンドタスク一覧の応答形式が不正です。再試行してください。'))
   }
   needsOnlineRefresh=false
   rows=res.items as Data[]
   for(const r of rows){
    const rk=String(r.kind||'')
    if(rk&&!Array.from(kindFilter.options).some(o=>o.value===rk))kindFilter.add(new Option(statusName(rk),rk))
   }
   const liveIds=new Set(rows.map(r=>String(r.id||'')))
   for(const oid of Array.from(openIds))if(!liveIds.has(oid))openIds.delete(oid)
   if(!loadedOnce){
    loadedOnce=true
    box.replaceChildren(jobsLive,filterBar,filterNotice,table)
   }
   renderJobs()
   if(presetKind&&!announcedPreset){
    announcedPreset=true
    const matchCnt=rows.filter(x=>String(x.kind||'')===presetKind).length
    const kindLabel=statusName(presetKind)||presetKind
    announceJobs(matchCnt>0
     ?t('已按仪表盘所选类型「%k」筛选，共 %n 条匹配任务。|Filtered by dashboard selection "%k": %n matching job(s).|ダッシュボード選択「%k」で絞り込みました（%n 件一致）。').replace('%k',kindLabel).replace('%n',String(matchCnt))
     :t('仪表盘所选类型「%k」当前无匹配任务，未自动定位到其他任务。|No jobs currently match dashboard selection "%k"; focus was not moved to another job.|ダッシュボード選択「%k」に一致するタスクはありません（別タスクへ自動移動していません）。').replace('%k',kindLabel))
   }
   if(fromRetry&&canFocusJobs()){
    ;(table.querySelector<HTMLElement>('summary,button:not(:disabled)')||filterNotice.querySelector<HTMLElement>('button:not(:disabled)')||filter).focus({preventScroll:true})
   }
   if(manual){
    const msg=rows.length
     ?`${t('后台任务已刷新|Background jobs refreshed|バックグラウンドタスクを更新しました')}（${rows.length} ${t('条|items|件')}）`
     :t('后台任务已刷新，暂无任务|Background jobs refreshed; no jobs|バックグラウンドタスクを更新しました（項目なし）')
    toast(msg)
    announceJobs(msg)
   }
  }catch(e){
   if(isViewStale()||ctrl.signal.aborted||mySeq!==reqSeq)return
   if(e instanceof DOMException&&e.name==='AbortError')return
   if(!(e instanceof ApiError&&e.status===401))needsOnlineRefresh=true
   if(!loadedOnce){
    const errEl=h('div','error',message(e))
    errEl.setAttribute('role','alert')
    const retryBtn=btn(retry,()=>void reloadJobs(true,true),'outline')
    box.replaceChildren(errEl,retryBtn)
    if(fromRetry&&retryBtn.isConnected&&canFocusJobs())retryBtn.focus({preventScroll:true})
   }else if(manual){
    const errMsg=t('刷新任务失败：|Failed to refresh jobs: |タスクの更新に失敗しました：')+message(e)
    toast(errMsg,true)
    announceJobs(errMsg)
   }
  }finally{
   if(reqCtrl===ctrl){
    reqCtrl=null
    offlineDuringLoad=false
    if(pendingSilentReload&&!isViewStale()&&box.isConnected){
     pendingSilentReload=false
     queueMicrotask(()=>{if(!isViewStale()&&box.isConnected&&!reqCtrl)void reloadJobs(false)})
    }
   }
  }
 }
 const resumeJobsOnReconnect=()=>{
  if(isViewStale()||!box.isConnected||(typeof navigator!=='undefined'&&navigator.onLine===false))return
  if(offlineDuringLoad&&reqCtrl){
   offlineDuringLoad=false
   const stale=reqCtrl
   reqCtrl=null
   reqSeq++
   stale.abort()
   needsOnlineRefresh=true
  }
  if(!loadedOnce||needsOnlineRefresh){
   needsOnlineRefresh=false
   void reloadJobs(false)
  }
 }
 window.addEventListener('offline',()=>{
  if(isViewStale())return
  if(reqCtrl)offlineDuringLoad=true
  if(!loadedOnce||reqCtrl||hasActiveJobs())needsOnlineRefresh=true
 },{signal})
 window.addEventListener('pagehide',ev=>{
  if(!ev.persisted||isViewStale())return
  offlineDuringLoad=false
  if(reqCtrl){
   reqSeq++
   reqCtrl.abort()
   reqCtrl=null
   needsOnlineRefresh=true
  }else if(!loadedOnce||hasActiveJobs()){
   needsOnlineRefresh=true
  }
 },{signal})
 window.addEventListener('online',resumeJobsOnReconnect,{signal})
 window.addEventListener('pageshow',ev=>{if(ev.persisted)resumeJobsOnReconnect()},{signal})
 document.addEventListener('visibilitychange',()=>{
  if(document.hidden){
   if(!isViewStale()&&hasActiveJobs())needsOnlineRefresh=true
   return
  }
  resumeJobsOnReconnect()
 },{signal})
 onRegisterRefresh?.(()=>reloadJobs(true))
 void reloadJobs(false)
 return div(ops,box)
}
function records(key:string,signal?:AbortSignal){
 const path='/admin/'+key,box=div(),ops=row()
 const run=async(fn:Action)=>{
 const r=await fn() as Data
 await refresh()
 if(r?.url){
  const linkUrl=localURL(r.url)
  const cpBtn:HTMLButtonElement=btn('复制|Copy|コピー',()=>copyStrict(linkUrl,'已复制链接|Link copied|リンクをコピーしました',false,()=>{if(cpBtn.isConnected)cpBtn.focus({preventScroll:true})}),'primary')
  cpBtn.setAttribute('aria-label',`${t('复制|Copy|コピー')}：${t(adminPages[key])}`)
  let linkDlg:HTMLDialogElement
  linkDlg=modal(adminPages[key],h('p','wrap',linkUrl),row(cpBtn,btn(closeText,()=>linkDlg.close(),'end outline')))
 }
 }
 const chosen=new Set<string>()
 if(key==='users'&&root())ops.append(btn('批量协议权限|Batch permissions|権限の一括変更',()=>openPermissions([...chosen]),'outline'))
 if(key==='users')ops.append(btn(add,()=>editUser(undefined,undefined,signal),'primary'),link(adminPages.invites,'admin/invites','outline'))
 if(key==='invites')ops.append(btn(add,()=>{
  const quotaCtrl=createByteControl({
   label:labels.quota,
   initialBytes:null,
   allowEmpty:true,
   defaultUnit:'GiB',
   emptyHint:'留空按站点默认配额；填写 0 表示 0 B|Leave blank for site default quota; enter 0 for 0 B|空欄はサイト既定容量、0 は 0 B',
   zeroHint:'配额为 0 B 时用户仅可浏览/删除，不能上传|At 0 B the user can browse/delete only|0 B の場合アップロード不可'
  })
  const hrsInput=input('expiresHours','number',168)
  hrsInput.min='1';hrsInput.max='720'
  const usesInput=input('maxUses','number',1)
  usesInput.min='1';usesInput.max='100'
  const emailInput=input('email','email')
  emailInput.placeholder='alice@example.com'
  const domainInput=input('domain','text')
  domainInput.placeholder='example.com'
  const smtpReady=smtpEnabled()
  const defaultMailLang=normalizeLangCode(state.site.locale)
  const sendEmailInput=smtpReady?input('sendEmail','checkbox',false):null
  const mailLangSelect=smtpReady?select('mailLang',{zh:'简体中文',en:'English',ja:'日本語'},defaultMailLang):null
  if(sendEmailInput&&mailLangSelect){
   mailLangSelect.disabled=true
   sendEmailInput.onchange=()=>{mailLangSelect.disabled=!sendEmailInput.checked}
  }
  const d:HTMLDialogElement=modal('新建邀请链接|Create invitation link|招待リンクを作成',
   hint('可设置有效期（1–720 小时，默认 7 天）、可用次数（1–100，默认 1）、限定精确邮箱或邮箱域名（二选一）及初始配额；邀请仅可创建普通用户。|Configure lifetime (1–720 h, default 7 d), max uses (1–100, default 1), optional exact email or domain (mutually exclusive), and initial quota. Invitations always create standard users.|有効期間（1〜720時間・既定7日）、利用上限（1〜100回・既定1回）、限定メールアドレスまたはドメイン（いずれか一方）、初期容量を設定できます。招待で作成されるのは一般ユーザーのみです。'),
   topErrorForm('生成邀请链接|Generate invite link|招待リンクを発行',async v=>{
    const body:Data={
     expiresHours:Number(v.expiresHours||168),
     maxUses:Number(v.maxUses||1)
    }
    const em=String(v.email||'').trim()
    const dom=String(v.domain||'').trim()
    if(em&&dom)throw Error(t('限定精确邮箱与限定邮箱域名不能同时设置|Cannot restrict both an exact email and a domain|メールアドレス指定とドメイン指定は同時に設定できません'))
    if(em)body.email=em
    if(dom)body.domain=dom
    if(sendEmailInput&&v.sendEmail){
     if(!em)throw Error(t('发送邀请邮件须先填写限定精确邮箱|An exact email address is required to send an invitation email|招待メールを送信するには限定メールアドレスを入力してください'))
     body.sendEmail=true
     body.mailLang=String(v.mailLang||defaultMailLang)
    }
    const q=quotaCtrl.read()
    if(q.value!==null)body.quota=q.value
    const res=await post(path,body) as Data
    d.close()
    await refresh()
    if(res?.url){
     const inviteURL=localURL(res.url)
     const qrSlot=h('div','qrBlock stack')
     qrSlot.hidden=true
     let qrRendered=false
     let out:HTMLDialogElement
     const qrBtn:HTMLButtonElement=btn('显示二维码|Show QR code|QRコードを表示',async()=>{
      if(!qrSlot.hidden){
       qrSlot.hidden=true
       qrBtn.textContent=t('显示二维码|Show QR code|QRコードを表示')
       qrBtn.setAttribute('aria-expanded','false')
       return
      }
      if(!qrRendered){
       qrSlot.replaceChildren(h('div','loading',t('正在本地生成二维码…|Generating QR code locally…|QRコードをローカル生成中…')))
       qrSlot.hidden=false
       const {renderQR}=await lazyChunk(()=>import('./qr'))
       if(!out.open)return
       const svg=renderQR(inviteURL,t('邀请链接二维码|Invitation link QR code|招待リンクのQRコード'))
       if(svg){
        qrSlot.replaceChildren(h('div','qrBox',svg),hint('二维码仅包含邀请链接（在本地生成，不经第三方服务）。|QR code encodes the invitation link only (generated locally without external services).|QRコードには招待リンクのみが含まれます（端末内でローカル生成され外部送信されません）。'))
       }else{
        qrSlot.replaceChildren(hint('当前链接过长，无法生成二维码，请直接复制上方链接。|This link is too long to encode as a QR code; copy the link above instead.|URLが長すぎるためQRコードを生成できません。上のリンクをコピーしてください。'))
       }
       qrRendered=true
      }else{
       qrSlot.hidden=false
      }
      qrBtn.textContent=t('隐藏二维码|Hide QR code|QRコードを隠す')
      qrBtn.setAttribute('aria-expanded','true')
     },'outline')
     qrBtn.setAttribute('aria-expanded','false')
     const copyInviteBtn:HTMLButtonElement=btn('复制|Copy|コピー',()=>copyStrict(inviteURL,'已复制邀请链接|Invite link copied|招待リンクをコピーしました',false,()=>{if(out.open&&copyInviteBtn.isConnected)copyInviteBtn.focus({preventScroll:true})}),'primary')
     out=modal(adminPages.invites,
      h('code','wrap qrUrlText',inviteURL),
      facts({maxUses:res.maxUses,expiresHours:res.expiresHours,email:res.email||undefined,domain:res.domain||undefined,quota:res.quota,emailed:res.emailed?true:undefined,mailLang:res.emailed?res.mailLang:undefined}),
      qrSlot,
      row(copyInviteBtn,qrBtn,btn(closeText,()=>out.close(),'outline'))
     )
     out.addEventListener('close',()=>{qrSlot.replaceChildren()},{once:true})
    }
   },
    field('有效期（小时，1–720）|Lifetime (hours, 1–720)|有効期間（時間・1〜720）',hrsInput,true),
    field('可用次数（1–100）|Max uses (1–100)|利用上限回数（1〜100）',usesInput,true),
    field('限定精确邮箱（可选）|Restrict exact email (optional)|メールアドレス指定（任意）',emailInput),
    field('限定邮箱域名（可选，如 example.com）|Restrict email domain (optional, e.g. example.com)|ドメイン指定（任意・例: example.com）',domainInput),
    quotaCtrl.el,
    sendEmailInput&&field('同时发送邀请邮件（须填写限定精确邮箱）|Also send invitation email (requires exact email)|招待メールも送信する（限定メールアドレス必須）',sendEmailInput),
    mailLangSelect&&field('邀请邮件语言（默认站点备用语言）|Invitation email language (defaults to site fallback)|招待メールの言語（既定：サイト代替言語）',mailLangSelect)
   )
  )
 },'primary'))
 let poolRefreshBtn:HTMLButtonElement|null=null
 let probeSeq=0
 let probeCtrl:AbortController|null=null
 let activeProbeDlg:HTMLDialogElement|null=null
 let driversSeq=0
 let driversCtrl:AbortController|null=null
 const cancelPoolAsync=(keepTransfers=false)=>{
  probeSeq++
  probeCtrl?.abort()
  probeCtrl=null
  if(activeProbeDlg?.open){activeProbeDlg.dataset.customFocus='1';activeProbeDlg.close()}
  activeProbeDlg=null
  driversSeq++
  driversCtrl?.abort()
  driversCtrl=null
  addPoolOpenSeq++
  if(!keepTransfers)cancelPendingTransfers()
 }
 if(key==='pools'){
  const myCancel=()=>cancelPoolAsync(true)
  activePoolAsyncCancel=myCancel
  signal?.addEventListener('abort',()=>{
   if(activePoolAsyncCancel===myCancel)activePoolAsyncCancel=null
   cancelPoolAsync()
  },{once:true})
 }
 if(key==='pools'&&root()){
  poolRefreshBtn=btn('刷新|Refresh|更新',()=>{if(!confirmLeaveIfUnsaved())return;cancelPoolAsync();pendingPoolFocus='refresh';state.refresh()},'outline')
  poolRefreshBtn.dataset.poolAction='refresh'
  ops.append(poolRefreshBtn,btn(adminPages.jobs,()=>goAdminJobs(),'outline'),btn(transfersLabel,()=>openTransfers('',{signal}),'outline'),btn(nodeLabel,()=>{cancelPoolAsync();nodeEnrollments(signal)},'outline'),btn(add,()=>{cancelPoolAsync();return editPool(undefined,signal)},'primary'),btn('驱动|Drivers|ドライバー',async()=>{
   if(signal?.aborted)return
   cancelPoolAsync()
   const mySeq=++driversSeq
   const ctrl=new AbortController()
   driversCtrl=ctrl
   let rawDrivers:unknown
   try{
    rawDrivers=await list('/admin/drivers',ctrl.signal)
   }catch(e){
    if(signal?.aborted||ctrl.signal.aborted||mySeq!==driversSeq||!box.isConnected||document.querySelector('dialog[open]'))return
    throw e
   }finally{
    if(driversCtrl===ctrl)driversCtrl=null
   }
   if(signal?.aborted||ctrl.signal.aborted||mySeq!==driversSeq||!box.isConnected||document.querySelector('dialog[open]'))return
   if(!Array.isArray(rawDrivers)||(rawDrivers as unknown[]).some(x=>!isPlainObj(x))){
    throw Error(t('存储驱动列表返回格式异常，请稍后重试。|Invalid storage drivers response. Please retry.|ストレージドライバー一覧の応答形式が不正です。再試行してください。'))
   }
   const drivers=rawDrivers as Data[]
   const d=modal(labels.driver,...drivers.map(facts))
   const onAbort=()=>{if(d.open)d.close()}
   signal?.addEventListener('abort',onAbort,{once:true})
   d.addEventListener('close',()=>{signal?.removeEventListener('abort',onAbort)},{once:true})
   d.append(row(btn(closeText,()=>d.close(),'end outline')))
  },'outline'))
 }
 if(key==='jobs'&&root())ops.append(link(adminPages.pools,'admin/pools','outline'),btn(transfersLabel,()=>openTransfers('',{signal})))
 void load(box,async()=>{
 let payload:Data|null=null
 let poolJobs:Data[]=[]
 let poolJobsFailed=false
 if(key==='pools'){
  const res=await Promise.all([
   api(path,'GET',undefined,signal),
   list('/admin/jobs',signal).catch(()=>{poolJobsFailed=true;return null as unknown})
  ])
  payload=res[0]
  if(!isPlainObj(payload)||!Array.isArray(payload.items)){
   throw Error(t('存储池列表返回格式异常，请稍后重试。|Invalid storage pools response. Please retry.|ストレージプール一覧の応答形式が不正です。再試行してください。'))
  }
  const rawJobs:unknown=res[1]
  if(!Array.isArray(rawJobs)||(rawJobs as unknown[]).some(j=>!isPlainObj(j))){
   poolJobsFailed=true
   poolJobs=Array.isArray(rawJobs)?(rawJobs as unknown[]).filter(isPlainObj):[]
  }else{
   poolJobs=rawJobs as Data[]
  }
 }else if(key==='links'){
  payload=await api(path,'GET',undefined,signal)
 }
 const rawRows:unknown[]=(key==='pools'||key==='links')?(Array.isArray(payload?.items)?payload.items:[]):await list(path,signal)
 const rows:Data[]=key==='pools'?rawRows.filter(isPlainObj):(rawRows as Data[])
 const badPoolRowsCount=key==='pools'?rawRows.length-rows.length:0
 if(signal?.aborted)return []
 if(key==='pools'){
  // The pool snapshot can already show a lost mount while the job is queued.
  const available=new Set(rows.filter(p=>poolEffectiveStatus(p)==='active').map(p=>p.id))
  for(const j of poolJobs)if(j.kind==='migrate'&&!available.has(j.target))delete j.estimatedSeconds
 }
 const activePoolJobs=poolJobs.filter(j=>(j.kind==='migrate'||j.kind==='replicate')&&!['done','cancelled'].includes(String(j.status||'')))
 const table=div(),filter=input('q','search')
 const poolLocateNotice=div()
 poolLocateNotice.hidden=true
 let poolFocusSeq=0
 signal?.addEventListener('abort',()=>{poolFocusSeq++},{once:true})
 const filterIme=trackIme(filter,signal)
 filter.placeholder=t(key==='links'?'按文件名、所有者或备注搜索|Search by file, owner, or note|ファイル・所有者・メモで検索':'筛选|Filter|絞り込み')
 filter.setAttribute('aria-label',t(key==='links'?'搜索分享链接（文件名、所有者、备注）|Search share links (file, owner, note)|共有リンクを検索（ファイル・所有者・メモ）':'筛选列表|Filter list|一覧を絞り込み'))
 const linkStatusFilter=key==='links'?select('linkStatus',{
  '':'全部状态|All statuses|すべての状態',
  active:'生效中|Active|有効',
  expired:'已过期|Expired|期限切れ',
  exhausted:'次数用尽|Limit reached|上限到達',
  revoked:'已撤销|Revoked|失効済み'
 },''):null
 if(linkStatusFilter)linkStatusFilter.setAttribute('aria-label',t('按分享链接状态筛选|Filter share links by status|共有リンクの状態で絞り込み'))
 const adminLinkState=(r:Data):'active'|'expired'|'exhausted'|'revoked'=>{
  if(r.revokedAt)return 'revoked'
  if(r.expiresAt&&Date.parse(String(r.expiresAt))<=Date.now())return 'expired'
  if(Number(r.maxDownloads||0)>0&&Number(r.downloads||0)>=Number(r.maxDownloads))return 'exhausted'
  return 'active'
 }
 const syncCurrentUser=()=>{
  if(key!=='users')return
  for(const el of table.children){
   if(!(el instanceof HTMLElement)||!el.dataset.userId)continue
   const current=el.dataset.userId===activeAdminUserId
   el.classList.toggle('current',current)
   const summary=el.querySelector<HTMLElement>('.userDetails > summary')
   if(summary){if(current)summary.setAttribute('aria-current','true');else summary.removeAttribute('aria-current')}
   const tag=el.querySelector<HTMLElement>('.stateTag')
   if(tag)tag.hidden=!current
  }
 }
 const markCurrentUser=(uid:string)=>{activeAdminUserId=uid;syncCurrentUser()}
 function render(){
 table.replaceChildren()
 const wantLinkStatus=linkStatusFilter?.value||''
 for(const r of rows.filter(x=>{
  if(wantLinkStatus&&adminLinkState(x)!==wantLinkStatus)return false
  return Object.values(x).join(' ').toLowerCase().includes(filter.value.toLowerCase())
 })){
 const item=path+'/'+id(r.id),bar=row(),uid=String(r.id)
 const command=(name:string,op:string,fn:Action=()=>post(item+'/'+op))=>btn(name,()=>ask(name,r.username||r.name||r.section||r.id,()=>run(fn)))
 const erase=()=>bar.append(command(remove,'',()=>del(item)))
 if(key==='users'&&root()){
 const mark=input('selected','checkbox',chosen.has(r.id))
 mark.className='checkInput'
 mark.setAttribute('aria-label',r.username)
 mark.onchange=()=>{if(mark.checked)chosen.add(r.id);else chosen.delete(r.id)}
 const markBox=h('span','checkBox');markBox.setAttribute('aria-hidden','true')
 const markWrap=h('label','rowCheck inlineCheck',mark,markBox)
 markWrap.addEventListener('click',e=>e.stopPropagation())
 bar.append(markWrap,btn('协议权限|Permissions|権限',()=>{markCurrentUser(uid);return openPermissions([r.id])}))
 }
 if(key==='users'&&state.user!.id!==r.id&&(root()||r.role==='user')){
 bar.append(btn(edit,()=>{markCurrentUser(uid);editUser(r,undefined,signal)},'outline'),command('解锁|Unlock|ロック解除','unlock'),command('下线|Sign out|ログアウト','revoke'),btn('密码重置链接|Reset link|リセットリンク',()=>{
  markCurrentUser(uid)
  openIssueResetLinkModal(r,item,()=>refresh())
 }))
 if(r.hasAvatar)bar.append(command('清除头像|Clear avatar|アバターを削除','avatar',()=>del(item+'/avatar')))
 if(root()&&r.totp)bar.append(command('清除二次验证|Reset 2FA|二段階認証を解除','clear-totp'))
 erase()
 }
 if(key==='invites')erase()
 if(key==='links'&&!r.revokedAt)bar.append(command('撤销|Revoke|取り消す','',()=>del(item)))
 if(key==='history')bar.append(command('还原|Restore|復元','restore'))
 if(key==='jobs'&&root()&&!['done','cancelled'].includes(r.status)){
  const recRouteHash=location.hash
  bar.append(...jobActionButtons(r,()=>{if(!signal?.aborted&&location.hash===recRouteHash)state.refresh()},{signal,isStale:()=>Boolean(signal?.aborted||location.hash!==recRouteHash||!box.isConnected)}))
 }
 if(key==='pools'&&root()){
 const poolLabel=String(r.name||r.id)
 const poolTransferBtn=btn(transfersLabel,()=>openTransfers(String(r.id||''),{poolName:poolLabel,signal}),'outline')
 poolTransferBtn.setAttribute('aria-label',`${t(transfersLabel)}：${poolLabel}`)
 const poolEditBtn=btn(edit,()=>{cancelPoolAsync();return editPool(r,signal)},'outline')
 poolEditBtn.setAttribute('aria-label',`${t(edit)}：${poolLabel}`)
 const probeErrTitle=poolLabel&&String(r.id||'')&&poolLabel!==String(r.id||'')?`${poolLabel} (${String(r.id||'')})`:(poolLabel||String(r.id||''))
 const poolProbeBtn=btn('检测|Probe|確認',async()=>{
  if(signal?.aborted)return
  cancelPoolAsync()
  const mySeq=++probeSeq
  const ctrl=new AbortController()
  probeCtrl=ctrl
  let res:unknown
  try{
   res=await api<Data>(item+'/probe','POST',{},ctrl.signal)
  }catch(e){
   if(signal?.aborted||ctrl.signal.aborted||mySeq!==probeSeq||!box.isConnected||document.querySelector('dialog[open]'))return
   throw Error(`${probeErrTitle}：${message(e)}`)
  }finally{
   if(probeCtrl===ctrl)probeCtrl=null
  }
  if(signal?.aborted||ctrl.signal.aborted||mySeq!==probeSeq||!box.isConnected||document.querySelector('dialog[open]'))return
  if(!isPlainObj(res)){
   throw Error(`${probeErrTitle}：${t('存储池检测返回格式异常，无法确认健康或容量状态。|Invalid pool probe response; pool health and capacity could not be verified.|ストレージプール確認の応答形式が不正なため、健全性と容量を確認できませんでした。')}`)
  }
  const notes:Child[]=[]
  const ms=typeof res.mountStatus==='string'?res.mountStatus.trim():''
  const effSt=typeof res.effectiveStatus==='string'?res.effectiveStatus.trim():''
  const probeStatus=typeof res.status==='string'?res.status.trim():''
  const probeMountBroken=res.sentinelOk===false||ms==='mount_lost'||ms==='mount_invalid'
  if(!effSt||(effSt==='active'&&!probeStatus)){
   const incWarn=h('p','error snapAlert wrap',t('! 检测响应缺少运行状态或容量快照字段，不能视为健康或空闲，请刷新存储池列表核实。|! Probe response is missing effective status or capacity fields; do not treat this pool as healthy or free. Refresh Storage pools to verify.|! 確認応答に稼働状態または容量フィールドが不足しているため、正常・空きとはみなせません。プール一覧を更新して確認してください。'))
   incWarn.role='alert'
   notes.push(incWarn)
  }
  if(ms==='separate_fs'){
   notes.push(hint('挂载核对：当前子目录设备号（st.Dev）不同于默认存储根，属于独立文件系统挂载点；容器无法单独证明物理单盘或磁盘介质，请由部署者在宿主机核对真实块设备与挂载。|Mount check: st.Dev differs from BULK_DIR, indicating a distinct filesystem mountpoint. The container cannot prove physical disk isolation on its own; verify the actual block device/mount on the host.|マウント確認：st.Dev が BULK_DIR と異なる独立ファイルシステムです。コンテナ単体では物理ディスクの独立性を証明できないため、ホスト側で実ディスクとマウントを確認してください。'))
  }else if(ms==='same_fs_as_bulk'){
   notes.push(hint('挂载核对：当前与默认存储根（BULK_DIR）设备号相同并共用容量组（合法同盘多池可正常使用）。若预期为第二块独立硬盘，说明独立挂载未生效，请切为只读并核查宿主机挂载与容器绑定挂载。|Mount check: same st.Dev as BULK_DIR (shared capacity group; valid for same-disk multi-pool). If a separate HDD was expected, the independent mount is not active—keep read-only and verify host and container bind mounts.|マウント確認：BULK_DIR と同一の st.Dev（容量グループ共有・同一ディスク複数プールとして有効）です。独立HDDを想定している場合は未反映のため、読み取り専用のままホストとコンテナのマウントを確認してください。'))
  }else if(r.id==='default'&&ms==='default_root'){
   notes.push(hint('挂载核对：默认池位于 BULK_DIR/default；写入探测通过仅验证当前目录可写权限与 .drive 哨兵匹配，无法单凭容器证明独立物理硬盘或与 DRIVE_STATE 分盘成功，请在宿主机核实实际挂载。|Mount check: the default pool resides under BULK_DIR/default; a passing write probe verifies directory write permissions and .drive sentinel match only and cannot by itself prove a separate physical disk or split-disk separation from DRIVE_STATE—verify actual mounts on the host.|マウント確認：既定プールは BULK_DIR/default 配下にあります。書き込み確認の合格はディレクトリ権限と .drive マーカー一致のみを示し、独立した物理ディスクや DRIVE_STATE との分離成功自体は証明しないためホスト側で確認してください。'))
  }
  if(res.writeProbe==='skipped_readonly'){
   notes.push(hint('写入探测已按只读池规则跳过（未创建任何测试文件）。核对哨兵、挂载身份与容量无误后，请将池切为「读写」再执行一次「检测」验证实际写入权限。|Write probe skipped because the pool is read-only (no test file written). After confirming sentinel, mount identity, and capacity, switch to Active and run Probe again to verify real write permissions.|読み取り専用のため書き込みテストは省略されました（ファイル未作成）。マーカー・マウント種別・容量を確認後、「有効」へ切り替えて再度「確認」を実行し実書き込み権限を検証してください。'))
  }
  if(res.sentinelOk===false||ms==='mount_lost'||ms==='mount_invalid'){
   const mWarn=h('p','error snapAlert wrap',t('! 哨兵缺失、不符或挂载异常：系统已阻止回落写入父文件系统，请核查宿主机实际挂载与 .drive 哨兵后再重试，切勿覆盖哨兵绕过校验。|! Missing/mismatched sentinel or invalid mount: fallback writes to the parent filesystem are blocked. Verify the host mount and .drive sentinel before retrying; never overwrite the sentinel to bypass checks.|! マーカー欠落・不一致またはマウント異常：親ファイルシステムへのフォールバック書き込みを遮断しています。ホストのマウントと .drive マーカーを確認してください（マーカーの上書き回避は不可）。'))
   mWarn.role='alert'
   notes.push(mWarn)
  }else if(res.effectiveStatus==='pending_auth'){
   const aWarn=h('p','error snapAlert wrap',t('! 远端授权或证书校验失败已暂停自动连接（避免触发锁定）；请在服务端核对凭据或证书后，使用「重试远端传输」确认恢复。|! Remote authorization or certificate verification failed and automatic retries are halted to prevent lockouts. Check credentials/certificates on the server, then confirm via Retry transfers.|! リモート認証または証明書検証に失敗し自動再接続を停止しています（ロックアウト防止）。サーバーで認証情報・証明書を確認してから「転送を再試行」で再開してください。'))
   aWarn.role='alert'
   notes.push(aWarn)
  }else if(res.effectiveStatus==='unavailable'){
   const uWarn=h('p','error snapAlert wrap',t('! 当前池不可写入或不可访问（非默认池故障已隔离，其他健康存储池不受影响）；请根据上方不可用原因排查连接、配置或磁盘状态。|! This pool is currently unavailable (non-default outages are isolated so other healthy pools remain unaffected). Check the unavailable reason above to inspect connectivity, profile, or disk health.|! このプールは現在利用できません（非既定プールの障害は隔離され、他の正常なプールには影響しません）。上記の理由を確認して接続・設定・ディスク状態を点検してください。'))
   uWarn.role='alert'
   notes.push(uWarn)
  }
  if(res.effectiveStatus==='full'){
   notes.push(hint(res.unavailableReason==='over_budget'
    ?'当前池已达预算上限，实际可写为 0 B（仍不能接受新写入）。文件系统写入探测仅验证目录权限，不代表池有剩余预算；池预算同时扣除文件与副本已用、打包暂未释放空间与池级写入预占（上传及正在写入此池的跨所有者复制），删除小文件不会立即释放空间。|This pool has reached its budget limit (0 B actual writable; new writes remain blocked). The filesystem write probe only checks directory permissions, not remaining pool budget. Pool budget deducts files/copies, unreleased pack space, and pool-level write reservations (uploads and active cross-owner copies), and deleting small files does not free space immediately.|このプールは予算上限に達しており実際の書き込み可能容量は 0 B（新規書き込み不可）です。書き込み確認はディレクトリ権限のみを検証し、予算残量を保証しません。予算からはファイル・コピー・パック内未解放容量・プール書き込み予約（アップロードおよび実行中の所有者間コピー）が差し引かれ、小ファイル削除では直ちに空きません。'
    :'当前池所在文件系统实际可写容量为 0 B（已扣除 10% 磁盘安全预留及在途未写预占），仍不能接受新写入；受保留期与小文件打包影响，删除文件不会立即腾出空间。|Actual writable capacity on this pool’s filesystem is 0 B (after the 10% disk safety reserve and in-flight unwritten reservations), so new writes remain blocked. Deleting files does not free space immediately due to retention windows and small-file packing.|このプールのファイルシステムで実際の書き込み可能容量が 0 B（10% 安全予備・未書き込み予約を控除済み）のため新規書き込みはできません。保持期間や小ファイルパックによりファイル削除では直ちに空きません。'))
  }
  const probeHealthy=effSt==='active'&&probeStatus==='ready'&&!probeMountBroken
  const probeEff=probeMountBroken?'unavailable':(effSt==='active'&&!probeHealthy?(probeStatus&&probeStatus!=='ready'?probeStatus:'unknown'):effSt)
  const probeCanWrite=probeHealthy?true:((probeEff&&probeEff!=='unknown')||probeMountBroken?false:undefined)
  const probeBadge=poolBadge({effectiveStatus:probeEff,status:probeEff&&probeEff!=='unknown'?probeStatus:undefined,canWrite:probeCanWrite})
  const probeWritableText=probeEff&&probeEff!=='active'&&probeEff!=='unknown'
   ?(finiteNonNeg(res.writable)?size(res.writable)+t('（不可写）| (Not writable)|（書き込み不可）'):t('不可写|Not writable|書き込み不可'))
   :capSize(res.writable)
  const dirLabel=r.driver&&r.driver!=='local'
   ?`${poolLabel} (${String(r.id||'')}) · ${t('本地暂存|Local staging|ローカル一時領域')} BULK_DIR/${String(r.id||'')}`
   :`${poolLabel} (${String(r.id||'')}) · BULK_DIR/${String(r.id||'')}`
  const pd=modal('存储池检测结果|Pool probe result|ストレージプール確認結果',
   row(h('strong','wrap',dirLabel),probeBadge),
   hint(`${t(labels.physicalFree)}：${capSize(res.free)} · ${t(labels.writable)}：${probeWritableText}`),
   facts(res),
   ...notes
  )
  activeProbeDlg=pd
  pd.addEventListener('close',()=>{if(activeProbeDlg===pd)activeProbeDlg=null},{once:true})
  pd.append(row(btn(closeText,()=>pd.close(),'end outline')))
 },'outline')
 poolProbeBtn.setAttribute('aria-label',`${t('检测|Probe|確認')}：${poolLabel}`)
 bar.append(poolTransferBtn,poolEditBtn,poolProbeBtn)
 if(r.suspendedReason==='revoked')bar.append(hint('节点未审批或已撤销，请在节点登记中完成审批。|Node unapproved or revoked. Complete enrollment approval in Node enrollments.|ノードが未承認または取消済みです。ノード登録から承認してください。'))
 else if(r.failed>0||r.suspendedReason){
  const retryTransBtn=btn('重试远端传输|Retry transfers|転送を再試行',async()=>{
   cancelPoolAsync()
   const path=item+'/retry'
   try{pendingPoolFocus=String(r.id||'');await run(()=>post(path))}
   catch(e){
    if(!(e instanceof ApiError)||e.code!=='confirmation')throw e
    ask(retry,confirmRetry,()=>{pendingPoolFocus=String(r.id||'');return run(()=>post(path,{confirm:true}))})
   }
  },'outline')
  retryTransBtn.setAttribute('aria-label',`${t('重试远端传输|Retry transfers|転送を再試行')}：${poolLabel}`)
  bar.append(retryTransBtn)
 }
 const poolDisplayLabel=(x:Data)=>{
  const pid=String(x.id||'').trim()
  const nm=String(x.name||pid||t(unknownCap)).trim()
  return pid&&nm!==pid?`${nm} (${pid})`:nm
 }
 const isWritableTarget=(x:Data)=>typeof x.canWrite==='boolean'?x.canWrite:x.status==='active'&&!x.suspendedReason
 const isFullLocalMigrateCandidate=(x:Data)=>!isWritableTarget(x)&&x.driver==='local'&&x.status==='active'&&x.effectiveStatus==='full'&&(x.unavailableReason==='over_budget'||x.unavailableReason==='disk_full')&&!x.suspendedReason&&x.sentinelOk!==false&&x.mountStatus!=='mount_lost'
 const computePoolOpTargets=(sourceId:string,op:'migrate'|'replicate',allPools:Data[],allJobs:Data[])=>{
  const byId=new Map<string,Data>()
  for(const p of allPools){
   const pid=typeof p.id==='string'?p.id.trim():''
   if(pid)byId.set(pid,p)
  }
  const src=byId.get(sourceId)||null
  const activeJobs=allJobs.filter(j=>(j.kind==='migrate'||j.kind==='replicate')&&!['done','cancelled'].includes(String(j.status||'')))
  const srcMigrateBlocked=activeJobs.some(j=>(j.kind==='migrate'||j.kind==='replicate')&&(j.source===sourceId||j.target===sourceId))
  const otherPools=Array.from(byId.values()).filter(x=>String(x.id)!==sourceId)
  const writable=otherPools.filter(isWritableTarget)
  const fullLocal=otherPools.filter(isFullLocalMigrateCandidate)
  const candidates=op==='migrate'?[...writable,...fullLocal]:writable
  const targets=op==='migrate'&&srcMigrateBlocked
   ?[]
   :candidates.filter(x=>{
     if(op==='migrate')return !activeJobs.some(j=>j.kind==='migrate'&&j.source===x.id)
     return !activeJobs.some(j=>(j.kind==='replicate'&&j.source===sourceId&&j.target===x.id)||(j.kind==='migrate'&&(j.source===sourceId||j.target===sourceId||j.source===x.id)))
    })
  const explainIneligible=(tid:string):string=>{
   const cur=byId.get(tid)
   if(!cur)return t('已不在存储池列表中|no longer present in the storage pool list|ストレージプール一覧から消えています')
   if(op==='migrate'&&activeJobs.some(j=>j.kind==='migrate'&&j.source===tid)){
    return t('存在冲突的活跃迁移任务|has a conflicting active migration job|競合する稼働中移行タスクがあります')
   }
   if(op==='replicate'&&activeJobs.some(j=>(j.kind==='replicate'&&j.source===sourceId&&j.target===tid)||(j.kind==='migrate'&&(j.source===sourceId||j.target===sourceId||j.source===tid)))){
    return t('存在冲突的活跃迁移或复制任务|has a conflicting active migration or replication job|競合する稼働中移行・複製タスクがあります')
   }
   const eff=poolEffectiveStatus(cur)
   const reasonPart=cur.unavailableReason&&cur.unavailableReason!==cur.effectiveStatus?`（${statusName(String(cur.unavailableReason))}）`:''
   return `${t('状态已变更为|status changed to|状態が変更されました：')} ${statusName(eff)}${reasonPart}`
  }
  return {byId,src,srcMigrateBlocked,writable,fullLocal,targets,explainIneligible}
 }
 const sourceId=typeof r.id==='string'?r.id.trim():''
 const initOpEvalMigrate=sourceId?computePoolOpTargets(sourceId,'migrate',rows,activePoolJobs):null
 const initOpEvalReplicate=sourceId?computePoolOpTargets(sourceId,'replicate',rows,activePoolJobs):null
 const hasActiveMigrateBlock=Boolean(initOpEvalMigrate?.srcMigrateBlocked)
 if(sourceId&&rows.length>1){
  for(const op of ['migrate','replicate'] as const){
   const label=op==='migrate'?'迁移|Migrate|移行':'复制|Replicate|複製'
   if(op==='migrate'&&hasActiveMigrateBlock)continue
   const initEval=op==='migrate'?initOpEvalMigrate!:initOpEvalReplicate!
   if(initEval.targets.length){
    const opBtn=btn(label,()=>{
     const opLockKey=`${sourceId}:${op}`
     if(poolOpInFlightKeys.has(opLockKey)){
      toast(t('该存储池已有同类任务提交正在等待服务器响应，请稍候完成后再操作。|A submission for this pool and operation is already awaiting server response; wait for it to finish.|このプールに対する同種の送信がサーバー応答待ちです。完了までお待ちください。'),true)
      return
     }
     cancelPoolAsync()
     const guide=op==='migrate'
      ?'提交后仅将迁移任务加入后台队列（独立操作，需 10 分钟内近期身份验证），并非立即完成；源池将先保留至少 7 天副本，请在「后台任务」查看真实进展。建议先将源池设为只读并解除用户指定池，避免迁出期间落入新写入。|Submitting queues a background migration job (an independent operation requiring recent authentication within 10 minutes; not instant completion). Source copies are retained for at least 7 days; check Jobs for real progress. Set the source read-only and unpin users first to prevent new writes.|送信するとバックグラウンド移行キューに入ります（独立操作のため10分以内の本人確認が必要・即時完了ではありません）。移行元コピーは最低7日間保持されます。進捗は「タスク」で確認してください。新規書き込み防止のため移行元を読み取り専用にすることを推奨します。'
      :'提交后仅将复制任务加入后台队列，并非立即完成；将在目标池建立经校验的额外副本，源池数据不变，请在「后台任务」查看真实进展。|Submitting queues a background replication job (not instant completion). Verified replicas will be created on the target while source data stays intact; check Jobs for real progress.|送信するとバックグラウンド複製キューに入ります（即時完了ではありません）。移行先に検証済みコピーを作成し移行元は保持されます。進捗は「タスク」で確認してください。'
     const queuedToast=op==='migrate'
      ?'迁移任务已加入后台队列（尚未完成），请在「后台任务」查看真实进展。|Migration job queued (not finished yet). Open Jobs to track real progress.|移行タスクをキューに追加しました（未完了）。「タスク」で進捗を確認してください。'
      :'复制任务已加入后台队列（尚未完成），请在「后台任务」查看真实进展。|Replication job queued (not finished yet). Open Jobs to track real progress.|複製タスクをキューに追加しました（未完了）。「タスク」で進捗を確認してください。'
     let curSource:Data=r
     let curTargets:Data[]=[...initEval.targets]
     let curById=new Map<string,Data>(initEval.byId)
     let knownJobIds=new Set<string>(poolJobs.map(j=>typeof j.id==='string'?j.id.trim():'').filter(Boolean))
     let knownJobIdsReliable=!poolJobsFailed
     let selectedTargetId=String(curTargets[0]?.id||'')
     let selectedTargetLabel=curTargets[0]?poolDisplayLabel(curTargets[0]):''
     let sourceBlockedMsg=''
     let targetWarnMsg=''
     let refreshErrMsg=''
     type PoolAttempt={targetId:string; targetLabel:string; scope:MigrationScope|null; preJobIds:Set<string>; preJobIdsReliable:boolean}
     let uncertainAttempt:PoolAttempt|null=null
     let uncertainCandidates:Data[]=[]
     let uncertainMsg=''
     let verifyingJobs=false
     let needListRefreshOnClose=false
     let refreshingTargets=false
     let submitting=false
     let submitted=false
     let closed=false
     let refreshSeq=0
     let refreshCtrl:AbortController|null=null
     let verifySeq=0
     let verifyCtrl:AbortController|null=null
     let submitSeq=0
     let submitCtrl:AbortController|null=null
     let activeSubmitMeta:PoolAttempt|null=null
     let dialog:HTMLDialogElement|null=null
     const sel=select('targetId',{})
     const remotePhrase='启用远端存储'
     const remoteInput=input('confirmRemoteMigration')
     remoteInput.autocomplete='off'
     remoteInput.pattern=remotePhrase
     let estimate:Data|null|undefined
     const estimateBox=h('p','envNotice wrap')
     estimateBox.setAttribute('role','status')
     const remoteNotice=div(
      hint('所选文件内容将发送到目标远端存储，远端回读校验通过后才切换位置。|Selected file contents will be sent to remote storage. The location changes only after readback verification.|選択したファイルの内容をリモートストレージに送信します。読み戻し検証後にのみ保存先が切り替わります。'),
      estimateBox,
      field('请输入「启用远端存储」确认外传|Type “启用远端存储” to confirm remote transfer|外部転送を確認するには「启用远端存储」と入力してください',remoteInput,true))
     const remoteTarget=(x:Data)=>['s3','sftp','node','smb','nfs'].includes(x.driver)
     const picker=op==='migrate'?migrationPicker(()=>{estimate=undefined;remoteInput.value='';renderSummaryAndAlerts()}):null
     const fullLocalWrap=div()
     const alertBox=h('p','error snapAlert wrap')
     alertBox.setAttribute('role','alert')
     alertBox.hidden=true
     const waitBox=div()
     waitBox.hidden=true
     const verifyBox=div()
     verifyBox.hidden=true
     const summaryBox=h('p','envNotice wrap')
     summaryBox.setAttribute('role','status')
     summaryBox.setAttribute('aria-live','polite')
     let submitBtn:HTMLButtonElement|null=null
     let headerCloseBtn:HTMLButtonElement|null=null
     let refreshTargetsBtn:HTMLButtonElement|null=null
     let stopWaitingBtn:HTMLButtonElement|null=null
     let verifyJobsBtn:HTMLButtonElement|null=null
     const optionTextFor=(x:Data)=>{
      const capNote=isFullLocalMigrateCandidate(x)
       ?statusName(String(x.unavailableReason||x.effectiveStatus))+' · '+t('是否可复用已有副本由服务端核验|Server verifies retained-copy reuse|既存コピーの再利用可否はサーバーで確認')
       :t(labels.writable)+' '+formatPoolWritable(x)
      return `${poolDisplayLabel(x)} · ${capNote}`
     }
     const syncSubmitState=()=>{
      const validSel=Boolean(selectedTargetId)&&sel.value===selectedTargetId&&curTargets.some(x=>String(x.id)===selectedTargetId)
      const lockedByAttempt=Boolean(uncertainAttempt)||submitted
      const locked=closed||submitting||lockedByAttempt||refreshingTargets||verifyingJobs
      picker?.lock(locked)
      remoteInput.disabled=locked||remoteNotice.hidden
      const disabledNow=locked||Boolean(sourceBlockedMsg)||!validSel
      if(submitBtn){
       submitBtn.disabled=disabledNow
       submitBtn.dataset.keepDisabled=disabledNow?'1':''
       if(disabledNow)submitBtn.setAttribute('aria-disabled','true')
       else submitBtn.removeAttribute('aria-disabled')
      }
      if(refreshTargetsBtn)refreshTargetsBtn.disabled=closed||submitting||lockedByAttempt||refreshingTargets||verifyingJobs
      waitBox.hidden=!submitting||closed
      if(stopWaitingBtn)stopWaitingBtn.disabled=!submitting||closed
      if(verifyJobsBtn)verifyJobsBtn.disabled=closed||submitting||submitted||verifyingJobs
      if(headerCloseBtn)headerCloseBtn.disabled=submitting
      sel.disabled=closed||submitting||lockedByAttempt||refreshingTargets||verifyingJobs||!curTargets.length
     }
     const verifyInJobsList=async()=>{
      const attempt=uncertainAttempt
      if(!attempt||closed||signal?.aborted||submitting||submitted)return
      const mySeq=++verifySeq
      verifyCtrl?.abort()
      const ctrl=new AbortController()
      verifyCtrl=ctrl
      verifyingJobs=true
      syncSubmitState()
      try{
       const latestJobs=await list('/admin/jobs',ctrl.signal)
       if(closed||signal?.aborted||ctrl.signal.aborted||mySeq!==verifySeq||!dialog?.open)return
       const exactMatches=latestJobs.filter(j=>isPlainObj(j)&&j.kind===op&&j.source===sourceId&&j.target===attempt.targetId&&matchesScope(j,attempt.scope))
       const srcLbl=poolDisplayLabel(curSource)
       if(attempt.preJobIdsReliable){
        const newMatches=exactMatches.filter(j=>typeof j.id==='string'&&j.id.trim()!==''&&!attempt.preJobIds.has(j.id.trim()))
        uncertainCandidates=newMatches
        if(newMatches.length){
         needListRefreshOnClose=true
         uncertainMsg=newMatches.length===1
          ?t('本次提交受理仍未确认：任务列表中出现 1 条可能相关的同类型同池任务（%s → %d）。因 /admin/jobs 无本次请求的唯一关联标识，且基线采集早于提交，无法排除并发管理员同池操作，不能推定为本次已受理；系统未自动重发且已保持防重提锁定，请结合下方编号、时间与状态核对。|Submission acceptance is still unconfirmed: 1 possibly related job for the same operation and pool IDs (%s → %d) appeared in the jobs list. Because /admin/jobs has no unique request correlation key and the baseline predates submission, concurrent admin actions cannot be ruled out and this cannot be treated as confirmed acceptance. Auto-resend is disabled and duplicate submission remains locked—inspect the ID, time, and status below.|今回の受付はまだ確定していません：タスク一覧に同一操作・同一プールID（%s → %d）の関連候補タスクが 1 件見つかりました。/admin/jobs にはリクエスト固有の識別子がなく基準取得も送信前のため、他管理者の並行操作を除外できず今回の受理確定とはみなせません。自動再送信は行わず重複送信ロックを維持しています。下のID・時刻・状態を確認してください。').replace('%s',srcLbl).replace('%d',attempt.targetLabel)
          :t('本次提交受理仍未确认：任务列表中出现 %n 条可能相关的同类型同池任务（%s → %d）。因 /admin/jobs 无本次请求的唯一关联标识，无法确认哪条对应本次请求或是否来自并发管理员操作，不能推定本次已受理；系统未自动重发且已保持防重提锁定，请结合下方各任务编号、时间与状态核对。|Submission acceptance is still unconfirmed: %n possibly related jobs for the same operation and pool IDs (%s → %d) appeared in the jobs list. Because /admin/jobs has no unique request correlation key, none can be proven to belong to this request (concurrent admin actions cannot be ruled out). Auto-resend is disabled and duplicate submission remains locked—inspect each ID, time, and status below.|今回の受付はまだ確定していません：タスク一覧に同一操作・同一プールID（%s → %d）の関連候補タスクが %n 件見つかりました。/admin/jobs にはリクエスト固有の識別子がなく今回の送信分か他管理者の操作か判別できないため受理確定とはみなせません。自動再送信は行わず重複送信ロックを維持しています。各ID・時刻・状態を確認してください。').replace('%n',String(newMatches.length)).replace('%s',srcLbl).replace('%d',attempt.targetLabel)
        }else{
         uncertainMsg=t('本次提交受理仍未确认：当前未在任务列表中发现提交前快照之后新增的同类型同池任务（%s → %d，已排除提交前既有任务及同名其他池）；但原请求仍可能尚未落库或在服务端处理中，不能推定失败，系统未自动重发且已保持防重提锁定，请稍后重新核实或前往「后台任务」确认。|Submission acceptance is still unconfirmed: no new job for %s → %d was found beyond the pre-submit snapshot (pre-existing jobs and same-named other pools excluded). The request may still be processing on the server, so failure cannot be assumed. Auto-resend is disabled and duplicate submission remains locked—re-check shortly or inspect Jobs.|今回の受付はまだ確定していません：送信前スナップショット以降、%s → %d の新規タスクは一覧に見つかりませんでした（送信前タスクと同名別プールは除外済み）。サーバー処理中の可能性があるため失敗とはみなせません。自動再送信は行わず重複送信ロックを維持しています。時間をおいて再確認するか「タスク一覧」で確認してください。').replace('%s',srcLbl).replace('%d',attempt.targetLabel)
        }
       }else{
        const activeMatches=exactMatches.filter(j=>!['done','cancelled'].includes(String(j.status||'')))
        uncertainCandidates=activeMatches.length?activeMatches:exactMatches.slice(0,5)
        if(activeMatches.length){
         needListRefreshOnClose=true
         uncertainMsg=t('本次提交受理仍未确认：检测到 %s → %d 存在 %n 条可能相关的活跃任务；因提交前未取得任务列表基线且接口无本次请求唯一关联标识，不能推定为本次已受理。系统未自动重发且已保持防重提锁定，请结合下方编号、时间与状态前往「后台任务」核实。|Submission acceptance is still unconfirmed: found %n possibly related active job(s) for %s → %d. Because the pre-submit jobs baseline was unavailable and /admin/jobs has no unique request correlation key, this cannot be treated as confirmed acceptance. Auto-resend is disabled and duplicate submission remains locked—inspect IDs, timestamps, and statuses below or in Jobs.|今回の受付はまだ確定していません：%s → %d で関連候補の稼働中タスクを %n 件検出しました。送信前の基準一覧が未取得かつリクエスト固有の識別子もないため今回の受理確定とはみなせません。自動再送信は行わず重複送信ロックを維持しています。下のID・時刻・状態を確認してください。').replace('%s',srcLbl).replace('%d',attempt.targetLabel).replace('%n',String(activeMatches.length))
        }else if(uncertainCandidates.length){
         uncertainMsg=t('本次提交受理仍未确认：当前未发现 %s → %d 的活跃任务，下方列出最近 %n 条同类型同池记录供核对编号与时间；因提交前未取得基线且接口无本次请求唯一关联标识，不能推定本次失败或成功。系统未自动重发且已保持防重提锁定，请前往「后台任务」核实。|Submission acceptance is still unconfirmed: no active job found for %s → %d; the latest %n same-pool record(s) are listed below for ID/timestamp inspection. Because the pre-submit baseline was unavailable and /admin/jobs has no unique request correlation key, neither failure nor success can be assumed. Auto-resend is disabled and duplicate submission remains locked.|今回の受付はまだ確定していません：%s → %d の稼働中タスクは見つかりませんでした（確認用に直近 %n 件の同一プール記録を表示）。送信前の基準一覧が未取得かつリクエスト固有識別子もないため失敗・成功いずれも断定できません。自動再送信は行わず重複送信ロックを維持しています。').replace('%s',srcLbl).replace('%d',attempt.targetLabel).replace('%n',String(uncertainCandidates.length))
        }else{
         uncertainMsg=t('本次提交受理仍未确认：当前未发现 %s → %d 的同类型同池任务；因提交前未取得任务列表基线且接口无本次请求唯一关联标识，不能推定本次失败或成功。系统未自动重发且已保持防重提锁定，请前往「后台任务」核实。|Submission acceptance is still unconfirmed: no matching job found for %s → %d. Because the pre-submit baseline was unavailable, neither failure nor success can be assumed. Auto-resend is disabled and duplicate submission remains locked—inspect Jobs to verify.|今回の受付はまだ確定していません：%s → %d の該当タスクは見つかりませんでした。送信前の基準一覧が未取得のため失敗・成功いずれも断定できません。自動再送信は行わず重複送信ロックを維持しています。「タスク一覧」で確認してください。').replace('%s',srcLbl).replace('%d',attempt.targetLabel)
        }
       }
       verifyingJobs=false
       renderSummaryAndAlerts()
      }catch(err){
       if(closed||signal?.aborted||ctrl.signal.aborted||mySeq!==verifySeq||!dialog?.open)return
       verifyingJobs=false
       uncertainCandidates=[]
       uncertainMsg=t('核实任务列表失败（本次提交受理仍未确认，已继续保持防重提锁定，请稍后重试核实）：|Failed to check jobs list (submission acceptance is still unconfirmed; duplicate submission remains locked; retry verification shortly): |タスク一覧の確認に失敗しました（今回の受付は未確定のまま重複送信ロックを維持しています。再確認してください）：')+message(err)
       renderSummaryAndAlerts()
      }finally{
       if(verifyCtrl===ctrl)verifyCtrl=null
      }
     }
     const renderSummaryAndAlerts=()=>{
      const selectedObj=selectedTargetId?curTargets.find(x=>String(x.id)===selectedTargetId)||null:null
      remoteNotice.hidden=!(selectedObj&&picker&&remoteTarget(selectedObj))
      if(refreshTargetsBtn)refreshTargetsBtn.textContent=t(remoteNotice.hidden?'刷新目标列表|Refresh targets|移行先を更新':'刷新目标并估算流量|Refresh targets and estimate traffic|移行先を更新して通信量を見積もる')
      const traffic=remoteNotice.hidden||!picker?'':!picker.valid()?t('请先选定有效范围。|Select a valid scope first.|有効な範囲を指定してください。'):
       refreshingTargets?t('正在估算流量…|Estimating traffic…|通信量を見積もり中…'):
       estimate===undefined?t('选好范围后，点击「刷新目标并估算流量」查看预计流量。|Select a scope, then choose “Refresh targets and estimate traffic”.|範囲を指定して「移行先を更新して通信量を見積もる」を押してください。'):
       migrationTraffic(estimate,sourceId,selectedTargetId,picker.read())
      if(estimateBox.textContent!==traffic)estimateBox.textContent=traffic
      const srcSummary=`${t(labels.sourceName)}：${poolDisplayLabel(curSource)}`
      const dstSummary=selectedObj
       ?`${t(labels.targetName)}：${poolDisplayLabel(selectedObj)} · ${statusName(poolEffectiveStatus(selectedObj))} · ${t(labels.writable)} ${formatPoolWritable(selectedObj)}`
       :`${t(labels.targetName)}：${t('尚未选择有效目标存储池（已阻止提交）|No valid target pool selected (submission blocked)|有効な移行先プールが未選択です（送信停止）')}`
      summaryBox.textContent=`${t('确认摘要|Confirmation summary|確認サマリー')}：${srcSummary} → ${dstSummary}${picker?' · '+picker.summary():''}`
      const activeAlert=sourceBlockedMsg||refreshErrMsg||targetWarnMsg
      alertBox.textContent=activeAlert
      alertBox.hidden=!activeAlert
      if(uncertainAttempt&&uncertainMsg){
       const keepVerifyFocus=verifyBox.contains(document.activeElement)
       verifyBox.hidden=false
       const msgEl=h('p','error snapAlert wrap',uncertainMsg)
       msgEl.setAttribute('role','alert')
       const candList=uncertainCandidates.length?h('ul','envCheckList',...uncertainCandidates.map(j=>{
        const jid=typeof j.id==='string'&&j.id.trim()?j.id.trim():t(unknownCap)
        const rawCandSt=typeof j.status==='string'?j.status.trim():''
        const jst=rawCandSt==='done'&&migrationSkips(j)?t(endedWithSkips):rawCandSt?(KNOWN_POOL_JOB_STATUSES.has(rawCandSt)?statusName(rawCandSt):`${t(unknownCap)}（${rawCandSt}）`):t(unknownCap)
        const pairTxt=`${formatPoolJobEndpoint(j.sourceName,j.source,'source')} → ${formatPoolJobEndpoint(j.targetName,j.target,'target')}`
        const rawCr=j.createdAt||j.created
        const rawUp=j.updatedAt||j.updated
        const crTxt=rawCr?date(String(rawCr)):t(unknownCap)
        const upTxt=rawUp&&String(rawUp)!==String(rawCr)?` · ${t(labels.updatedAt)}：${date(String(rawUp))}`:''
        return h('li','envCheckItem stack unknown',
         h('small','wrap',`${t('可能相关任务（非本次确认依据）|Possibly related job (not proof of this request)|関連候補タスク（今回確定の根拠ではありません）')} · ${pairTxt}${j.kind==='migrate'?' · '+scopeText(j.migrationScope):''} · ${t('任务编号|Job ID|タスクID')}：${jid} · ${t(labels.status)}：${jst} · ${t(labels.createdAt)}：${crTxt}${upTxt}`)
        )
       })):null
       verifyJobsBtn=btn('核实任务列表|Verify in jobs list|タスク一覧で確認',()=>void verifyInJobsList(),'outline')
       verifyJobsBtn.type='button'
       const openJobsBtn=btn('前往后台任务|Open Jobs|タスク一覧へ',()=>{
        needListRefreshOnClose=false
        dialog?.close()
        goAdminJobs()
       },'outline')
       openJobsBtn.type='button'
       verifyBox.replaceChildren(msgEl,...(candList?[candList]:[]),row(verifyJobsBtn,openJobsBtn))
       if(keepVerifyFocus&&!closed&&dialog?.open&&verifyJobsBtn.isConnected&&!verifyingJobs)verifyJobsBtn.focus({preventScroll:true})
      }else{
       verifyBox.hidden=true
       verifyJobsBtn=null
       verifyBox.replaceChildren()
      }
      if(op==='migrate'&&curTargets.some(isFullLocalMigrateCandidate)){
       fullLocalWrap.replaceChildren(hint('迁入已满的本地池时，所选范围内每份内容都须在目标池有副本记录才能排队。执行时逐份校验，完整副本原位复用。若修复所需空间或预算不足，任务会失败，未切换的内容仍在源池。|To queue a migration to a full local pool, every selected object must have a replica record there. Each copy is verified during migration and reused in place if intact. If space or budget is insufficient for repair, the job fails and objects not yet moved stay in the source pool.|満杯のローカルプールに移行するには、選択範囲の全データに移行先の複製記録が必要です。実行時に一件ずつ検証し、正常な複製はそのまま再利用します。修復に必要な空き容量や予算が不足するとタスクは失敗し、未移行のデータは移行元に残ります。'))
      }else{
       fullLocalWrap.replaceChildren()
      }
      syncSubmitState()
     }
     const enterUncertainFor=(attempt:PoolAttempt,reasonText:string)=>{
      poolOpInFlightKeys.delete(opLockKey)
      submitCtrl=null
      activeSubmitMeta=null
      submitting=false
      uncertainAttempt=attempt
      uncertainCandidates=[]
      uncertainMsg=reasonText
      if(closed||signal?.aborted||!dialog?.open){
       syncSubmitState()
       toast(reasonText,true)
       return
      }
      renderSummaryAndAlerts()
      verifyBox.querySelector<HTMLButtonElement>('button:not(:disabled)')?.focus({preventScroll:true})
     }
     const waitStatus=h('p','envNotice wrap',t('正在等待服务器返回任务受理回执… 如请求长时间无响应，可停止客户端等待并只读核实任务列表（停止等待不会取消服务器可能已收到的请求）。|Waiting for server acceptance receipt… If the request stalls, you can stop client waiting and verify read-only in the jobs list (stopping wait does not cancel a request the server may have already received).|サーバーからの受付応答を待機中… 応答が返らない場合はクライアント待機を中止してタスク一覧で読み取り専用確認ができます（待機中止はサーバー受信済みの要求を取り消しません）。'))
     waitStatus.setAttribute('role','status')
     waitStatus.setAttribute('aria-live','polite')
     stopWaitingBtn=btn('停止等待并核实结果|Stop waiting & verify|待機を中止して確認',()=>{
      if(!submitting||closed||!activeSubmitMeta)return
      const meta=activeSubmitMeta
      submitSeq++
      const sc=submitCtrl
      submitCtrl=null
      activeSubmitMeta=null
      sc?.abort()
      enterUncertainFor(meta,t('已停止等待服务器响应（停止客户端等待不会取消服务器可能已收到或已入队的任务）；当前受理结果仍未确认，系统未自动重发且已锁定重复提交，请点击「核实任务列表」只读核对或前往「后台任务」确认，也可关闭此窗口。|Stopped waiting for server response (stopping client wait does NOT cancel a job the server may have already received or queued). Submission acceptance remains unconfirmed; auto-resend is disabled and duplicate submission stays locked—click Verify in jobs list, open Jobs, or close this dialog.|サーバー応答の待機を中止しました（クライアント待機の中止はサーバーが既に受信・登録したタスクを取り消しません）。受理結果は未確定のため自動再送信は行わず重複送信ロックを維持しています。「タスク一覧で確認」や「タスク一覧へ」で確認するか、この画面を閉じてください。'))
     },'outline')
     stopWaitingBtn.type='button'
     stopWaitingBtn.disabled=true
     waitBox.append(waitStatus,row(stopWaitingBtn))
     const rebuildSelectOptions=()=>{
      sel.replaceChildren()
      if(!selectedTargetId||!curTargets.length){
       const ph=new Option(
        curTargets.length
         ?t('— 请重新选择目标存储池 —|— Select a target pool —|— 移行先プールを再選択 —')
         :t('— 当前无符合条件的目标存储池 —|— No eligible target pools —|— 条件を満たす移行先プールなし —'),
        '',false,false
       )
       ph.disabled=true
       sel.add(ph)
      }
      for(const x of curTargets){
       const tid=String(x.id)
       sel.add(new Option(optionTextFor(x),tid,false,false))
      }
      sel.value=selectedTargetId
      renderSummaryAndAlerts()
     }
     sel.onchange=()=>{
      if(submitting||submitted||uncertainAttempt||refreshingTargets||verifyingJobs)return
      if(picker){picker.confirmed.checked=false;remoteInput.value=''}
      estimate=undefined
      const nextId=sel.value
      const matched=curTargets.find(x=>String(x.id)===nextId)||null
      if(matched){
       selectedTargetId=String(matched.id)
       selectedTargetLabel=poolDisplayLabel(matched)
       targetWarnMsg=''
       refreshErrMsg=''
       sel.removeAttribute('aria-invalid')
       rebuildSelectOptions()
      }else{
       selectedTargetId=''
       selectedTargetLabel=''
       renderSummaryAndAlerts()
      }
     }
     const refreshTargets=async()=>{
      if(closed||submitting||submitted||uncertainAttempt||verifyingJobs||signal?.aborted)return
      if(picker){picker.confirmed.checked=false;remoteInput.value=''}
      const mySeq=++refreshSeq
      refreshCtrl?.abort()
      const ctrl=new AbortController()
      refreshCtrl=ctrl
      let preview=''
      if(picker&&!remoteNotice.hidden&&picker.valid()){
       const scope=picker.read()
       const params:Record<string,string>={estimateSource:sourceId,estimateTarget:selectedTargetId,kind:scope?.kind??'all'}
       if(scope)params.value=scope.value
       if(scope?.timezone)params.timezone=scope.timezone
       preview=query(params)
      }
      estimate=undefined
      refreshingTargets=true
      renderSummaryAndAlerts()
      try{
       const [poolsPayload,jobsRes]=await Promise.all([
        api('/admin/pools'+preview,'GET',undefined,ctrl.signal),
        list('/admin/jobs',ctrl.signal).catch(()=>null as Data[]|null)
       ])
       if(closed||signal?.aborted||ctrl.signal.aborted||mySeq!==refreshSeq||!dialog?.open)return
       if(!isPlainObj(poolsPayload)||!Array.isArray(poolsPayload.items)){
        throw Error(t('存储池列表返回格式异常，暂无法核实最新目标状态。|Invalid storage pools response; could not verify target availability.|ストレージプール一覧の応答形式が不正なため最新の状態を確認できませんでした。'))
       }
       if(jobsRes===null){
        sourceBlockedMsg=t('后台任务列表刷新失败，暂无法核验迁移/复制冲突，已暂停提交；请重试刷新目标。|Failed to refresh background jobs, so migration/replication conflicts cannot be verified; submission is paused. Refresh targets to retry.|バックグラウンドタスクの更新に失敗したため競合を確認できません。送信を一時停止していますので再更新してください。')
        refreshErrMsg=''
        refreshingTargets=false
        renderSummaryAndAlerts()
        return
       }
       refreshErrMsg=''
       knownJobIds=new Set<string>(jobsRes.map(j=>typeof j.id==='string'?j.id.trim():'').filter(Boolean))
       knownJobIdsReliable=true
       const freshPools=poolsPayload.items.filter(isPlainObj)
       const nextEval=computePoolOpTargets(sourceId,op,freshPools,jobsRes)
       curById=nextEval.byId
       if(nextEval.src)curSource=nextEval.src
       curTargets=nextEval.targets
       sourceBlockedMsg=!nextEval.src
        ?t('来源存储池已不在最新列表中，暂无法提交操作。|The source pool is no longer in the latest pool list; submission is blocked.|移行元プールが最新一覧に見つからないため送信できません。')
        :(op==='migrate'&&nextEval.srcMigrateBlocked
         ?t('来源存储池已存在活跃的迁移或复制任务，暂无法重复发起迁移。|The source pool already has an active migration or replication job; cannot queue another migration.|移行元プールで既に移行・複製タスクが稼働中のため重複起動できません。')
         :'')
       const prevId=selectedTargetId
       const prevLabel=prevId?(curById.has(prevId)?poolDisplayLabel(curById.get(prevId)!):(selectedTargetLabel||prevId)):''
       if(prevId){
        const stillEligible=curTargets.find(x=>String(x.id)===prevId)||null
        if(stillEligible){
         selectedTargetId=String(stillEligible.id)
         selectedTargetLabel=poolDisplayLabel(stillEligible)
         targetWarnMsg=''
        }else{
         const why=nextEval.explainIneligible(prevId)
         selectedTargetId=''
         selectedTargetLabel=''
         targetWarnMsg=curTargets.length
          ?t('原选目标 %p 已变更（%r），不再符合目标条件；未自动切换至其他存储池，请重新选择并核对确认摘要后再提交。|Previously selected target %p changed (%r) and is no longer eligible; selection was NOT switched automatically. Choose a valid target and verify the summary before submitting.|選択していた移行先 %p は変更されたため（%r）条件を満たさなくなりました。他のプールへ自動切替は行っていません。再選択して確認サマリーを確認してください。').replace('%p',prevLabel).replace('%r',why)
          :t('原选目标 %p 已变更（%r），且当前无其他符合条件的目标存储池，已阻止提交。|Previously selected target %p changed (%r), and no eligible target pools remain; submission is blocked.|選択していた移行先 %p は変更され（%r）、他に条件を満たす移行先プールがないため送信を停止しています。').replace('%p',prevLabel).replace('%r',why)
        }
       }else if(!curTargets.length){
        targetWarnMsg=t('当前无符合条件的目标存储池，已阻止提交。|No eligible target pools are currently available; submission is blocked.|条件を満たす移行先プールがないため送信を停止しています。')
       }
       if(preview&&selectedTargetId===prevId)estimate=isPlainObj(poolsPayload.migrationEstimate)?poolsPayload.migrationEstimate:null
       refreshingTargets=false
       rebuildSelectOptions()
       if(selectedTargetId===''&&curTargets.length&&sel.isConnected)sel.focus({preventScroll:true})
      }catch(e){
       if(closed||signal?.aborted||ctrl.signal.aborted||mySeq!==refreshSeq||!dialog?.open)return
       refreshingTargets=false
       if(preview)estimate=null
       refreshErrMsg=t('刷新目标列表失败（保留当前选项未自动替换）：|Failed to refresh targets (current selection kept without auto-switching): |移行先一覧の更新に失敗しました（現在の選択は自動切替せず保持）：')+message(e)
       renderSummaryAndAlerts()
      }finally{
       if(refreshCtrl===ctrl)refreshCtrl=null
      }
     }
     refreshTargetsBtn=btn('刷新目标列表|Refresh targets|移行先を更新',()=>void refreshTargets(),'outline')
     refreshTargetsBtn.type='button'
     const formEl=topErrorForm(op==='migrate'?'提交迁移任务|Queue migration|移行をキューに追加':'提交复制任务|Queue replication|複製をキューに追加',async()=>{
      if(closed||signal?.aborted||!dialog?.open||submitted||submitting||uncertainAttempt)return
      if(refreshingTargets||verifyingJobs){
       syncSubmitState()
       throw Error(t('正在刷新目标存储池或核实任务状态，请稍候完成后再核对提交。|Target pool or job status is refreshing; wait for it to finish and verify before submitting.|移行先プールまたはタスク状態を更新中です。完了後に確認してから送信してください。'))
      }
      if(sourceBlockedMsg){
       syncSubmitState()
       throw Error(sourceBlockedMsg)
      }
      const chosenId=selectedTargetId
      const chosenObj=chosenId?curTargets.find(x=>String(x.id)===chosenId)||null:null
      if(!chosenId||!chosenObj||sel.value!==chosenId){
       sel.setAttribute('aria-invalid','true')
       if(sel.isConnected&&!sel.disabled)sel.focus({preventScroll:true})
       syncSubmitState()
       throw Error(t('请先选择一个当前符合条件的目标存储池并核对确认摘要。|Select an eligible target pool and verify the confirmation summary first.|条件を満たす移行先プールを選択し、確認サマリーを確認してください。'))
      }
      if(picker&&(!picker.valid()||!picker.confirmed.checked)){
       throw Error(t('请核对迁移范围后确认。|Check and confirm the migration scope.|移行範囲を確認してください。'))
      }
      const selectedScope=picker?.read()??null
      if(picker&&remoteTarget(chosenObj)&&remoteInput.value!==remotePhrase){
       remoteInput.focus()
       throw Error(t('请输入「启用远端存储」确认外传。|Type “启用远端存储” to confirm remote transfer.|「启用远端存储」と入力して外部転送を確認してください。'))
      }
      const preJobIds=new Set(knownJobIds)
      const preJobIdsReliable=knownJobIdsReliable
      const chosenLabel=poolDisplayLabel(chosenObj)
      if(poolOpInFlightKeys.has(opLockKey)){
       syncSubmitState()
       throw Error(t('该存储池已有同类任务提交正在等待服务器响应，请稍候完成后再操作。|A submission for this pool and operation is already awaiting server response; wait for it to finish.|このプールに対する同種の送信がサーバー応答待ちです。完了までお待ちください。'))
      }
      const attemptMeta:PoolAttempt={targetId:chosenId,targetLabel:chosenLabel,scope:selectedScope,preJobIds,preJobIdsReliable}
      poolOpInFlightKeys.add(opLockKey)
      const mySubmitSeq=++submitSeq
      const ctrl=new AbortController()
      submitCtrl=ctrl
      activeSubmitMeta=attemptMeta
      submitting=true
      syncSubmitState()
      try{
       const body=selectedScope?{selection:{targetId:chosenId,...selectedScope}}:{targetId:chosenId}
       const res=await api<Data>(item+'/'+op,'POST',body,ctrl.signal)
       if(mySubmitSeq!==submitSeq||ctrl.signal.aborted)return
       const rawSt=typeof res?.status==='string'?res.status.trim():''
       const hasBaseReceipt=isPlainObj(res)&&typeof res.id==='string'&&res.id.trim()!==''&&res.kind===op&&res.source===sourceId&&res.target===chosenId&&matchesScope(res,selectedScope)
       const knownStatus=KNOWN_POOL_JOB_STATUSES.has(rawSt)
       if(!hasBaseReceipt||!knownStatus){
        enterUncertainFor(attemptMeta,hasBaseReceipt&&rawSt!==''
         ?t('已收到响应但返回的任务状态（%st）未识别，无法确认该次提交是否已正常入队；系统未自动重发且已锁定重复提交，请点击「核实任务列表」只读核对或前往「后台任务」确认。|Received a response with an unrecognized job status (%st); cannot confirm whether this submission was properly queued. Auto-resend is disabled and duplicate submission stays locked—click Verify in jobs list or check Jobs.|応答を受信しましたがタスク状態（%st）が未認識のため正常なキュー投入を確認できません。自動再送信は行わず重複送信ロックを維持しています。「タスク一覧で確認」または「タスク一覧」で確認してください。').replace('%st',rawSt)
         :t('已收到响应但缺少完整的任务受理回执（任务编号、状态或来源/目标池编号不完整），无法确认该次提交是否已受理；系统未自动重发且已锁定重复提交，请点击「核实任务列表」或前往「后台任务」确认。|Received a response without a complete job acceptance receipt (missing or mismatched job ID, status, or pool IDs); outcome is unconfirmed. Auto-resend is disabled and duplicate submission stays locked—click Verify in jobs list or check Jobs.|応答を受信しましたがタスク受付明細（ID・状態・移行元/先ID）が不完全なため受理を確認できません。自動再送信は行わず重複送信ロックを維持しています。「タスク一覧で確認」または「タスク一覧」で確認してください。'))
        return
       }
       submitted=true
       poolOpInFlightKeys.delete(opLockKey)
       submitCtrl=null
       activeSubmitMeta=null
       submitting=false
       const jid=String(res.id).trim()
       const jst=rawSt
       const receiptSrc=formatPoolJobEndpoint(res.sourceName||curSource.name,res.source,'source')
       const receiptDst=formatPoolJobEndpoint(res.targetName||chosenObj.name,res.target,'target')
       const recRem=finiteNonNeg(res.remaining)?res.remaining:null
       const recRemPend=finiteNonNeg(res.remotePending)?res.remotePending:null
       const recRemFail=finiteNonNeg(res.remoteFailed)?res.remoteFailed:null
       const recRemUnv=finiteNonNeg(res.remoteUnverified)?res.remoteUnverified:null
       const doneContradicted=jst==='done'&&((recRem!==null&&recRem>0)||(recRemPend!==null&&recRemPend>0)||(recRemFail!==null&&recRemFail>0)||(recRemUnv!==null&&recRemUnv>0))
       const skipped=migrationSkips(res)
       const badStatus=jst==='failed'||jst==='cancelled'||doneContradicted||Boolean(skipped)
       const errDetail=jst==='failed'&&typeof res.error==='string'&&res.error.trim()?`（${formatPoolJobError(res.error)}）`:''
       const receiptMsg=jst==='done'
        ?(doneContradicted
         ?t('任务回执状态标为完成，但仍包含未完成或未校验计数（任务编号 %id，来源 %s → 目标 %d），请前往「后台任务」核实，切勿视为已全部完成。|Job receipt reports Done while still showing remaining or unverified counts (Job ID %id, %s → %d); verify in Jobs rather than treating as fully completed.|タスク応答は完了ですが残件・未検証数が残っています（タスクID %id・%s → %d）。完全完了とはみなさず「タスク一覧」で確認してください。').replace('%id',jid).replace('%s',receiptSrc).replace('%d',receiptDst)
         :skipped?[t(endedWithSkips),jid,receiptSrc+' → '+receiptDst,skipped].join(' · ')
         :t('任务已受理且回执状态为已完成（任务编号 %id，来源 %s → 目标 %d）。|Job accepted and receipt reports Completed (Job ID %id, %s → %d).|タスクは受理され応答上は完了状態です（タスクID %id・%s → %d）。').replace('%id',jid).replace('%s',receiptSrc).replace('%d',receiptDst))
        :(jst==='failed'||jst==='cancelled')
         ?t('任务已创建但当前状态为 %st%err（任务编号 %id，来源 %s → 目标 %d），请前往「后台任务」查看原因。|Job created with status %st%err (Job ID %id, %s → %d); check Jobs for details.|タスクは作成されましたが現在の状態は %st%err です（タスクID %id・%s → %d）。「タスク一覧」で詳細を確認してください。').replace('%st',statusName(jst)).replace('%err',errDetail).replace('%id',jid).replace('%s',receiptSrc).replace('%d',receiptDst)
         :jst==='paused'
          ?t('任务已受理但当前状态为已暂停（任务编号 %id，来源 %s → 目标 %d），请前往「后台任务」查看或恢复。|Job accepted with status Paused (Job ID %id, %s → %d); open Jobs to inspect or resume.|タスクは受理されましたが現在は一時停止状態です（タスクID %id・%s → %d）。「タスク一覧」で確認・再開してください。').replace('%id',jid).replace('%s',receiptSrc).replace('%d',receiptDst)
          :jst==='running'
           ?t('%k任务已受理并正在进行中（尚未完成，任务编号 %id，来源 %s → 目标 %d），请在「后台任务」查看真实进展。|%k job accepted and running (not finished yet, Job ID %id, %s → %d). Check Jobs for real progress.|%kタスクを受理し実行中です（未完了・タスクID %id・%s → %d）。「タスク一覧」で進捗を確認してください。').replace('%k',statusName(op)).replace('%id',jid).replace('%s',receiptSrc).replace('%d',receiptDst)
           :`${t(queuedToast)}（${t('任务编号|Job ID|タスクID')}：${jid} · ${statusName(jst)} · ${receiptSrc} → ${receiptDst}）`
       const acceptedMsg=op==='migrate'?receiptMsg+' · '+t(scopeLabel)+'：'+scopeText(res.migrationScope):receiptMsg
       if(closed||signal?.aborted||!dialog?.open){
        syncSubmitState()
        toast(acceptedMsg,badStatus)
        if(!signal?.aborted&&location.hash==='#/admin/pools'&&!document.querySelector('dialog[open]'))state.refresh()
        return
       }
       pendingPoolFocus=sourceId
       dialog.close()
       state.refresh()
       queueMicrotask(()=>toast(acceptedMsg,badStatus))
      }catch(e){
       if(mySubmitSeq!==submitSeq||ctrl.signal.aborted)return
       if(isUncertainResponse(e)){
        enterUncertainFor(attemptMeta,t('未收到服务器的完整受理回执（连接中断、超时或网关状态未知），无法确认该次提交是否已加入队列；系统未自动重发且已锁定重复提交，请点击「核实任务列表」只读核对或前往「后台任务」确认。|Did not receive a complete server acceptance receipt (network drop, timeout, or gateway uncertainty); it is unknown whether this submission was queued. Auto-resend is disabled and duplicate submission stays locked—click Verify in jobs list or inspect Jobs.|サーバーから完全な受付応答を受信できなかったため（通信切断・タイムアウト等）キュー投入を確認できません。自動再送信は行わず重複送信ロックを維持しています。「タスク一覧で確認」または「タスク一覧」で確認してください。'))
        return
       }
       poolOpInFlightKeys.delete(opLockKey)
       submitCtrl=null
       activeSubmitMeta=null
       submitting=false
       syncSubmitState()
       let shownErr:unknown=e
       if(e instanceof ApiError&&e.code==='migration_empty'){
        if(picker){picker.confirmed.checked=false;remoteInput.value=''}
        shownErr=Error(t('所选范围内没有符合条件的文件内容，请核对选择。未创建任务。|No file content matches the selected scope. Check your selection. No job was created.|対象範囲に一致する内容がありません。選択を確認してください。タスクは作成されませんでした。'))
       }
       if(e instanceof ApiError&&e.status===409&&e.code==='job_exists'&&isPlainObj(e.data?.job)){
        const ej=e.data.job as Data
        const ejId=typeof ej.id==='string'&&ej.id.trim()?ej.id.trim():t(unknownCap)
        const ejKind=typeof ej.kind==='string'&&ej.kind.trim()?statusName(ej.kind.trim()):t(unknownCap)
        const ejRawSt=typeof ej.status==='string'?ej.status.trim():''
        const ejSt=ejRawSt?(KNOWN_POOL_JOB_STATUSES.has(ejRawSt)?statusName(ejRawSt):`${t(unknownCap)}（${ejRawSt}）`):t(unknownCap)
        const ejPair=`${formatPoolJobEndpoint(ej.sourceName,ej.source,'source')} → ${formatPoolJobEndpoint(ej.targetName,ej.target,'target')}`
        shownErr=Error(`${message(e)}（${ejKind} · ${ejPair}${ej.kind==='migrate'?' · '+scopeText(ej.migrationScope):''} · ${t('任务编号|Job ID|タスクID')}：${ejId} · ${t(labels.status)}：${ejSt}）`)
       }
       if(closed||signal?.aborted||!dialog?.open){
        toast(`${poolDisplayLabel(curSource)} → ${chosenLabel}：${message(shownErr)}`,true)
        return
       }
       throw shownErr
      }finally{
       if(mySubmitSeq===submitSeq){
        poolOpInFlightKeys.delete(opLockKey)
        if(submitCtrl===ctrl)submitCtrl=null
        if(activeSubmitMeta===attemptMeta)activeSubmitMeta=null
        submitting=false
        syncSubmitState()
       }
      }
     },row(refreshTargetsBtn),field('目标存储池|Target pool|移行先プール',sel,true),picker?.controls,summaryBox,remoteNotice,picker?.confirmation,alertBox,waitBox,verifyBox)
     submitBtn=formEl.querySelector<HTMLButtonElement>('button:not([type]),button[type="submit"]')
     rebuildSelectOptions()
     dialog=modal(label,hint(poolDisplayLabel(r)),hint(guide),fullLocalWrap,formEl)
     headerCloseBtn=dialog.querySelector<HTMLButtonElement>('.end.icon')
     dialog.addEventListener('cancel',ev=>{
      if(submitting){
       ev.preventDefault()
       if(stopWaitingBtn?.isConnected&&!stopWaitingBtn.disabled)stopWaitingBtn.focus({preventScroll:true})
      }
     })
     const abortPendingSubmit=()=>{
      if(!submitting||submitted)return false
      submitSeq++
      const sc=submitCtrl
      submitCtrl=null
      activeSubmitMeta=null
      submitting=false
      poolOpInFlightKeys.delete(opLockKey)
      sc?.abort()
      return true
     }
     const onAbort=()=>{
      closed=true
      picker?.stop()
      refreshSeq++
      verifySeq++
      refreshCtrl?.abort()
      refreshCtrl=null
      verifyCtrl?.abort()
      verifyCtrl=null
      const hadPendingSubmit=abortPendingSubmit()
      if(dialog?.open)dialog.close()
      if(hadPendingSubmit){
       toast(t('离开页面时已停止等待任务提交回执（不会取消服务器可能已收到的请求）；该次提交受理仍未确认，系统未自动重发，请前往「后台任务」核实。|Stopped waiting for the job receipt upon leaving the page (does not cancel a request the server may already have received). Acceptance is unconfirmed and nothing was auto-resent—check Jobs to verify.|ページ移動によりタスク受付応答の待機を中止しました（サーバー受信済みの要求は取り消されません）。受理は未確定で自動再送信も行っていないため「タスク一覧」で確認してください。'),true)
      }
     }
     signal?.addEventListener('abort',onAbort,{once:true})
     dialog.addEventListener('close',()=>{
      closed=true
      picker?.stop()
      refreshSeq++
      verifySeq++
      refreshCtrl?.abort()
      refreshCtrl=null
      verifyCtrl?.abort()
      verifyCtrl=null
      abortPendingSubmit()
      signal?.removeEventListener('abort',onAbort)
      if(needListRefreshOnClose&&!signal?.aborted&&location.hash==='#/admin/pools'){
       pendingPoolFocus=sourceId
       state.refresh()
      }
     },{once:true})
    },'outline')
    opBtn.setAttribute('aria-label',`${t(label)}：${poolLabel}`)
    bar.append(opBtn)
   }
  }
  if(!initOpEvalMigrate!.writable.length&&!initOpEvalMigrate!.fullLocal.length&&!hasActiveMigrateBlock){
   bar.append(hint('当前无健康可写的其他目标池，暂无法发起迁移或复制。|No other healthy writable pool is available as a migration/replication target.|現在、移行・複製先にできる正常な書き込み可能プールがありません。'))
  }
 }
 if(r.id!=='default'){
  const retireObj=r.retire&&typeof r.retire==='object'?r.retire as Data:null
  if(retireObj&&retireObj.ready===false){
   const blkBtn=btn('退池阻塞说明|Why blocked|削除不可の理由',()=>{cancelPoolAsync();showRetireBlockedModal(r,retireObj)},'outline')
   blkBtn.setAttribute('aria-label',`${t('退池阻塞说明|Why blocked|削除不可の理由')}：${poolLabel}`)
   bar.append(blkBtn)
  }else{
   const emptyPacksCnt=Number(retireObj?.emptyPacks||0)
   const emptyPacksNote=emptyPacksCnt>0
    ?(lang()==='en'?` ${emptyPacksCnt} known empty pack file(s) will be removed after commit.`
     :lang()==='ja'?` コミット後に既知の空パック ${emptyPacksCnt} 件を整理します。`
     :` 提交成功后将清理 ${emptyPacksCnt} 个已知空包文件。`)
    :''
   const activeWarn=r.status==='active'
    ?t(' 注意：该池当前仍处于「读写」状态，执行前可能仍有并发新写入到达，建议确认无需等待 GC 后先设为只读再退池。| Note: this pool is still Active (read-write) and may receive concurrent writes; consider switching it to Read-only first when not waiting on GC.| 注意：このプールはまだ「有効（読み書き可能）」のため並行書き込みが入る可能性があります。GC 待機が不要なら先に読み取り専用にすることを推奨します。')
    :''
   const retireBtn=btn('退池删除|Retire pool|プールを削除',()=>{cancelPoolAsync();return ask('退池删除|Retire pool|プールを削除',poolLabel+' — '+t('退池属于独立操作（需 10 分钟内近期身份验证）。服务端将在写锁内复核所有引用、副本、上传、任务、在途复制、垃圾与包文件锁；仅在提交成功后清理已知空包与哨兵，不自动删除未知文件。|Pool retirement is an independent operation requiring recent authentication (10-minute window). The server re-verifies all references, replicas, uploads, jobs, in-flight copies, garbage, and pack locks before retiring. Known empty packs and sentinel are removed only after commit; unknown files are never auto-deleted.|プール削除は独立操作のため10分以内の本人確認が必要です。削除前にサーバー側ロック内で全参照・コピー・アップロード・タスク・進行中コピー・ゴミ・パックロックを再確認します。既知の空パックとマーカーのみコミット後に整理され、不明ファイルは自動削除されません。')+emptyPacksNote+activeWarn,async()=>{
    try{
     await del(item)
     pendingPoolFocus='refresh'
     state.refresh()
     queueMicrotask(()=>toast(t('存储池已退池|Storage pool retired|ストレージプールを削除しました')))
    }catch(e){
     if(e instanceof ApiError&&e.status===409&&e.data?.retire&&typeof e.data.retire==='object'){
      const lockRetire=e.data.retire as Data
      pendingPoolFocus=String(r.id||'')
      state.refresh()
      queueMicrotask(()=>{if(location.hash==='#/admin/pools')showRetireBlockedModal(r,lockRetire)})
      return
     }
     if(e instanceof ApiError&&e.code==='reauth'){
      throw Error(t('退池需要 10 分钟内近期身份验证，请在弹出窗口完成验证后再重新点击「退池删除」。|Pool retirement requires recent authentication (10-minute window). Verify in the dialog, then click Retire pool again.|プール削除には10分以内の本人確認が必要です。表示された画面で確認後に再度「プールを削除」を押してください。'))
     }
     throw e
    }
   })},'danger')
   retireBtn.setAttribute('aria-label',`${t('退池删除|Retire pool|プールを削除')}：${poolLabel}`)
   bar.append(retireBtn)
  }
 }
 }
 const detailSource=key==='pools'&&r.retire?Object.fromEntries(Object.entries(r).filter(([k])=>k!=='retire')):r
 const more=h('details',key==='users'?'userDetails':'')
 const summary=h('summary','',t('详情|Details|詳細'))
 more.append(summary,facts(detailSource))
 const isCurrentUser=key==='users'&&activeAdminUserId===uid
 const tag=key==='users'?h('span','stateTag','▸ '+t('当前项|Current|選択中')):null
 if(tag)tag.hidden=!isCurrentUser
 const poolHead=key==='pools'?row(
  h('strong','wrap',String(r.name||r.id||t(unknownCap))),
  poolBadge(r),
  poolMountBadge(r),
  poolSentinelBadge(r),
  Boolean(r.unavailableReason&&r.unavailableReason!==r.effectiveStatus)&&hint(statusName(String(r.unavailableReason)))
 ):null
 const poolIdRow=key==='pools'?(()=>{
  const poolIdStr=typeof r.id==='string'?r.id.trim():''
  const poolName=String(r.name||poolIdStr||t(unknownCap))
  const copyIdBtn:HTMLButtonElement|null=poolIdStr
   ?btn('复制编号|Copy ID|IDコピー',()=>copyStrict(
    poolIdStr,
    '已复制存储池编号|Pool ID copied|プールIDをコピーしました',
    false,
    ()=>{if(!signal?.aborted&&copyIdBtn?.isConnected&&!copyIdBtn.disabled)copyIdBtn.focus({preventScroll:true})},
    {signal,isActive:()=>Boolean(copyIdBtn?.isConnected)}
   ),'outline')
   :null
  if(copyIdBtn)copyIdBtn.setAttribute('aria-label',`${t('复制编号|Copy ID|IDコピー')}：${poolName}`)
  return h('div','row poolIdRow',
   h('small','muted',t(labels.poolId)+'：'),
   h('code','wrap',poolIdStr||t(unknownCap)),
   h('small','muted',t(labels.bulkRelativePath)+'：'),
   h('code','wrap',poolIdStr?'BULK_DIR/'+poolIdStr:t(unknownCap)),
   copyIdBtn
  )
 })():null
 const poolMountNote=key==='pools'?poolMountNotice(r):null
 const poolMeta=key==='pools'?h('div','row poolFacts',
  hint(t(labels.writable)+'：'+formatPoolWritable(r)),
  h('p','muted wrap',formatPoolWeightText(r)),
  hint(t(labels.physicalFree)+'：'+capSize(r.physicalFree)),
  hint(t(poolUsedLabel)+'：'+capSize(r.used)+formatPoolBudgetPart(r)),
  finiteNonNeg(r.deadBytes)&&r.deadBytes>0&&hint(t(labels.deadBytes)+'：'+size(r.deadBytes)),
  finiteNonNeg(r.reserved)&&r.reserved>0&&hint(formatPoolReservedFact(r)),
  hint(t(labels.capacityGroup)+'：'+(r.capacityGroup?String(r.capacityGroup)+(r.sharedCapacityGroup?'（'+t('共用|shared|共有')+'）':''):t('未分组（物理容量未知）|Ungrouped (physical free unknown)|未グループ（物理空き不明）')))
 ):null
 const poolCapNote=key==='pools'?poolCapacityNotice(r):null
 const poolFailed24hNote=key==='pools'&&Number(r.failedOver24h||0)>0?(()=>{
  const el=h('p','error snapAlert wrap',t(`! 该池有 ${Number(r.failedOver24h)} 项远端待转存对象处于失败状态已超过 24 小时（按最近一次失败更新计，待转存数据保留未删${r.oldestFailedAt?'，最早一项最近失败更新于 '+date(String(r.oldestFailedAt)):''}）。请核查远端网络或凭据后点击「重试远端传输」，或在「远端传输」排查后按需迁移到其他存储池。|! ${Number(r.failedOver24h)} pending remote transfer(s) on this pool have stayed in failed state for over 24 hours (measured from last failed update; staged data is preserved${r.oldestFailedAt?'; oldest last-failed update '+date(String(r.oldestFailedAt)):''}). Verify remote connectivity or credentials and click Retry transfers, or inspect Remote transfers and migrate to another pool if needed.|! このプールで ${Number(r.failedOver24h)} 件のリモート転送待ち項目が失敗状態のまま24時間を超えています（最終失敗更新基準・一時データは保持${r.oldestFailedAt?'・最古の最終失敗更新 '+date(String(r.oldestFailedAt)):''}）。接続・認証情報を確認して「転送を再試行」するか、「リモート転送」を確認のうえ他プールへ移行してください。`))
  el.setAttribute('role','alert')
  return el
 })():null
 const rowPoolId=key==='pools'&&typeof r.id==='string'?r.id.trim():''
 const relatedJobs=rowPoolId?activePoolJobs.filter(j=>(typeof j.source==='string'&&j.source===rowPoolId)||(typeof j.target==='string'&&j.target===rowPoolId)).map(j=>poolJobProgress(j,true,signal)):[]
 const poolRetireEl=key==='pools'&&r.retire&&typeof r.retire==='object'?retireReadinessBox(r,r.retire as Data,false,undefined,undefined,signal):null
 const jobBlock=key==='jobs'?(r.kind==='transcode'?transcodeJobProgress(r):r.kind==='probe'?probeJobProgress(r):r.kind==='copy'?copyJobProgress(r):poolJobProgress(r,false,signal)):null
 const linkHead=key==='links'?(()=>{
  const st=adminLinkState(r)
  const stTag=h('span','stateTag'+(st==='revoked'?' bad':st==='expired'||st==='exhausted'?' warn':''),statusName(st))
  const ownerTxt=r.ownerName&&r.ownerUsername&&r.ownerName!==r.ownerUsername?`${r.ownerName} (@${r.ownerUsername})`:String(r.ownerName||r.ownerUsername||r.ownerId||'—')
  return div(
   row(h('strong','wrap',String(r.name||r.id)),stTag),
   hint(`${t(labels.ownerName)}：${ownerTxt} · ${t('访问|Visits|アクセス')} ${Number(r.visits||0)} · ${t('本月流量|This month|今月の転送')} ${size(Number(r.bytes||0))}${r.expiresAt?' · '+t(labels.expiresAt)+' '+date(String(r.expiresAt)):''}`)
  )
 })():null
 const cardEl=card(
  poolHead||linkHead||(jobBlock?null:row(key==='users'&&userAvatar(r,'userAvatar'),h('strong','wrap',String(r.username||r.name||r.action||r.section||statusName(String(r.kind||''))||r.id)),hint(statusName(r.status||r.role||date(r.createdAt||r.created))),tag)),
  jobBlock,
  poolIdRow,
  poolMountNote,
  poolMeta,
  poolCapNote,
  poolFailed24hNote,
  ...relatedJobs,
  poolRetireEl,
  bar,
  more
 )
 if(key==='pools')cardEl.dataset.poolId=uid
 if(key==='users'){
 cardEl.classList.add('userCard')
 if(isCurrentUser){cardEl.classList.add('current');summary.setAttribute('aria-current','true')}
 cardEl.dataset.userId=uid
 const collapse=btn('收起详情|Close details|詳細を閉じる',()=>{more.open=false;summary.focus()},'outline')
 more.append(collapse)
 more.addEventListener('toggle',()=>{
  if(more.open){
   delete more.dataset.autoClose
   for(const other of table.querySelectorAll<HTMLDetailsElement>('.userDetails[open]')){
    if(other!==more){other.dataset.autoClose='1';other.open=false}
   }
   markCurrentUser(uid)
  }else if(more.dataset.autoClose==='1'){
   delete more.dataset.autoClose
  }else{
   markCurrentUser(uid)
   if(document.activeElement===document.body||more.contains(document.activeElement))summary.focus()
  }
 })
 more.addEventListener('keydown',e=>{
  if(e.key==='Escape'&&more.open){e.preventDefault();e.stopPropagation();more.open=false;summary.focus()}
 })
 }
 table.append(cardEl)
 }
 if(!table.children.length&&!(key==='pools'&&badPoolRowsCount>0&&!filter.value.trim())){
  if(key==='pools'&&filter.value.trim()&&rows.length>0){
   const filtMsg=h('p','envNotice wrap',t('当前筛选条件下没有匹配的存储池（列表共 %n 个存储池）；点击「清除筛选」查看全部。|No storage pools match the current filter (%n pool(s) loaded). Click Clear filter to view all.|現在の絞り込み条件に一致するストレージプールはありません（全 %n 件）。「絞り込みを解除」で全件表示します。').replace('%n',String(rows.length)))
   filtMsg.setAttribute('role','status')
   table.append(card(filtMsg,row(btn('清除筛选|Clear filter|絞り込みを解除',()=>{filter.value='';poolLocateNotice.hidden=true;poolLocateNotice.replaceChildren();render();if(filter.isConnected)filter.focus({preventScroll:true})},'outline'))))
  }else{
   table.append(hint(empty))
  }
 }
 if(key==='users'&&activeAdminUserId&&!document.querySelector('dialog')&&document.activeElement===document.body){
  for(const el of table.children){
   if(el instanceof HTMLElement&&el.dataset.userId===activeAdminUserId){
    el.querySelector<HTMLElement>('.userDetails > summary')?.focus()
    break
   }
  }
 }
 if(key==='pools'&&pendingPoolFocus){
  const wantPool=pendingPoolFocus
  pendingPoolFocus=null
  const myFocusSeq=++poolFocusSeq
  const canFocusPools=()=>{
   if(signal?.aborted||!box.isConnected||myFocusSeq!==poolFocusSeq||document.querySelector('dialog[open]'))return false
   const active=document.activeElement
   return !active||active===document.body||!active.isConnected||box.contains(active)||active===poolRefreshBtn
  }
  const restorePoolFocus=()=>{
   if(signal?.aborted||!box.isConnected||myFocusSeq!==poolFocusSeq)return
   const openDlg=document.querySelector<HTMLDialogElement>('dialog[open]')
   if(openDlg){
    openDlg.addEventListener('close',()=>{queueMicrotask(restorePoolFocus)},{once:true})
    return
   }
   if(!canFocusPools())return
   if(wantPool==='refresh'){
    if(poolRefreshBtn?.isConnected)poolRefreshBtn.focus({preventScroll:true})
    return
   }
   let matchedPool:HTMLElement|null=null
   for(const el of table.children){
    if(el instanceof HTMLElement&&el.dataset.poolId===wantPool){matchedPool=el;break}
   }
   if(matchedPool){
    poolLocateNotice.hidden=true
    poolLocateNotice.replaceChildren()
    const target=matchedPool.querySelector<HTMLElement>('button:not(:disabled),summary')||poolRefreshBtn
    if(target?.isConnected)target.focus({preventScroll:true})
    return
   }
   const hiddenByFilter=rows.some(x=>String(x.id||'')===wantPool)
   const missText=hiddenByFilter
    ?t('目标存储池（%id）当前被筛选条件隐藏，未自动定位到其他存储池；可点击「清除筛选」查看。|Target storage pool (%id) is hidden by the active filter (focus did not move to another pool). Click Clear filter to view all.|対象ストレージプール（%id）は現在の絞り込み条件で非表示になっています（別プールへ自動移動していません）。「絞り込みを解除」で確認できます。').replace('%id',wantPool)
    :t('目标存储池（%id）已不在当前存储池列表中，未自动定位到其他存储池。|Target storage pool (%id) is no longer in the storage pools list (focus did not move to another pool).|対象ストレージプール（%id）は現在のストレージプール一覧にありません（別プールへ自動移動していません）。').replace('%id',wantPool)
   const missEl=h('p','envNotice wrap',missText)
   missEl.setAttribute('role','status')
   const clearBtn=hiddenByFilter?btn('清除筛选|Clear filter|絞り込みを解除',()=>{filter.value='';poolLocateNotice.hidden=true;poolLocateNotice.replaceChildren();render();if(filter.isConnected)filter.focus({preventScroll:true})},'outline'):null
   poolLocateNotice.hidden=false
   poolLocateNotice.replaceChildren(clearBtn?row(missEl,clearBtn):missEl)
   const target=clearBtn||poolRefreshBtn||filter
   if(target?.isConnected)target.focus({preventScroll:true})
  }
  queueMicrotask(restorePoolFocus)
 }
 }
 filter.oninput=()=>{if(!filterIme.guard()){if(key==='pools'){poolLocateNotice.hidden=true;poolLocateNotice.replaceChildren()}render()}}
 filter.addEventListener('compositionend',()=>{if(key==='pools'){poolLocateNotice.hidden=true;poolLocateNotice.replaceChildren()}render()})
 if(linkStatusFilter)linkStatusFilter.onchange=render
 render()
 const filterCtrl=linkStatusFilter?row(linkStatusFilter,filter):filter
 const poolJobsNotice=key==='pools'&&poolJobsFailed?(()=>{
  const el=h('p','envNotice wrap',t('后台任务列表暂未加载成功，各存储池下方的迁移/复制进度可能不完整；请点击「刷新」重试，切勿据此视为无活跃任务。|Background jobs failed to load, so active migration/replication progress under pools may be incomplete. Click Refresh to retry rather than assuming no active jobs.|バックグラウンドタスクの読み込みに失敗したため、各プール下の移行・複製進捗が表示されていない可能性があります。稼働中タスクなしとはみなさず「更新」で再試行してください。'))
  el.setAttribute('role','alert')
  return el
 })():null
 const rawPoolSummary=payload?.summary
 const poolSummaryEl=key==='pools'
  ?(isPlainObj(rawPoolSummary)?poolSummaryCard(rawPoolSummary):poolSummaryUnavailableCard())
  :null
 const badPoolsNotice=key==='pools'&&badPoolRowsCount>0?badPoolsNoticeEl():null
 return [poolSummaryEl,badPoolsNotice,poolJobsNotice,key==='links'&&payload?.trafficSummary?linkTrafficCard(payload.trafficSummary):null,filterCtrl,key==='pools'?poolLocateNotice:null,table]
 },signal)
 return div(ops,box)
}
function officialRepoCards(signal?:AbortSignal){
 const host=div()
 const langs:PageLang[]=['zh','en','ja']
 const langLabels:Record<PageLang,string>={zh:'简体中文',en:'English',ja:'日本語'}
 const sourceLabels:Record<string,string>={
  builtin:'内置默认|Built-in default|組み込み既定',
  repo:'官方仓库 ABOUT.md|Official ABOUT.md|公式 ABOUT.md',
  custom:'自定义正文|Custom text|カスタム本文'
 }
 const identityBadge=(st:string)=>{
  if(st==='verified')return h('span','stateTag poolTag','✓ '+t('身份正常|Identity verified|確認済み'))
  if(st==='mismatch')return h('span','stateTag bad poolTag','! '+t('身份异常|Identity mismatch|確認失敗'))
  return h('span','stateTag warn poolTag',t('尚未核对|Not verified yet|未確認'))
 }
 const updateStatusText=(st:string,latest:Data|null,curVer:string,retryAt:string)=>{
  const tag=String(latest?.tag||'')
  if(st==='repo_mismatch')return t('官方仓库身份核对不通过，已停止检查更新。网站仍可正常使用。|The official repository failed its identity check, so update checks are off. The site still works normally.|公式リポジトリの確認に失敗したため、更新の確認を停止しました。サイトは通常どおり使えます。')
  if(st==='latest')return t(`当前是最新版本（${curVer}）。|You’re on the latest version (${curVer}).|最新バージョン（${curVer}）です。`)
  if(st==='available'&&tag)return t(`有新版本 ${tag}|Version ${tag} is available|新しいバージョン ${tag} があります`)
  if(st==='no_release')return t('官方项目还没有发布正式版本。|The official project has no stable releases yet.|公式プロジェクトは、まだ正式版を公開していません。')
  if(st==='rate_limited')return t(`GitHub 限制了请求次数，${retryAt?date(retryAt):''} 后可以再试。|GitHub is limiting requests. Try again after ${retryAt?date(retryAt):'cooldown'}.|GitHub のリクエスト制限に達しました。${retryAt?date(retryAt):''} 以降に再試行してください。`)
  if(st==='offline'||st==='error')return t('连接不上 GitHub，网站使用不受影响。|Can’t reach GitHub. The site itself is not affected.|GitHub に接続できません。サイトの利用に影響はありません。')
  return t('还没有检查过更新（默认不自动联网）。|Updates haven’t been checked yet (offline by default).|更新はまだ確認していません（既定で自動接続しません）。')
 }
 const restoreRepoFocus=(focusKey:string)=>{
  if(!focusKey||signal?.aborted||!host.isConnected)return
  const openDlg=document.querySelector<HTMLDialogElement>('dialog[open]')
  if(openDlg){
   openDlg.addEventListener('close',()=>{queueMicrotask(()=>restoreRepoFocus(focusKey))},{once:true})
   return
  }
  const target=host.querySelector<HTMLElement>(`[data-repo-focus="${focusKey}"]:not(:disabled)`)
   ||(focusKey.startsWith('rollback-')?host.querySelector<HTMLElement>(`[data-repo-focus="restore-${focusKey.slice(9)}"]:not(:disabled)`):null)
   ||(focusKey==='publish'?host.querySelector<HTMLElement>('[data-repo-focus="refresh-about"]:not(:disabled),[data-repo-focus="verify"]:not(:disabled)'):null)
   ||host.querySelector<HTMLElement>('[data-repo-focus]:not(:disabled),button:not(:disabled),select:not(:disabled)')
  if(target?.isConnected)target.focus({preventScroll:true})
 }
 const renderData=(data:Data,pagesMod:{markdownWithStats:(source:string,contentLang?:PageLang,vars?:Record<string,string>,opts?:{relativeRepoBase?:string})=>{el:HTMLElement;ignoredCount:number};renderPublicSitePage:(slug:string,data:Data,readLang:PageLang,opts?:{isPreview?:boolean;unavailable?:boolean;historical?:boolean})=>{el:HTMLElement;ignoredCount:number}})=>{
  const canEdit=data.readOnly!==true&&root()
  const repo=(data.repository&&typeof data.repository==='object'?data.repository:{}) as Data
  const ident=(data.identity&&typeof data.identity==='object'?data.identity:{}) as Data
  const rate=(data.rateLimit&&typeof data.rateLimit==='object'?data.rateLimit:{}) as Data
  const build=(data.currentBuild&&typeof data.currentBuild==='object'?data.currentBuild:{}) as Data
  const about=(data.about&&typeof data.about==='object'?data.about:{}) as Data
  const upd=(data.updates&&typeof data.updates==='object'?data.updates:{}) as Data

  const isMismatch=ident.status==='mismatch'
  const isRateLimited=rate.active===true
  const retryAt=String(rate.retryAfterAt||'')
  const repoUrl=String(repo.url||'https://github.com/IwasakiYouko/UntitledDrive')
  const repoLink=h('a','',repoUrl+' ↗')
  repoLink.href=repoUrl;repoLink.target='_blank';repoLink.rel='noopener noreferrer nofollow'
  repoLink.setAttribute('aria-label',`${repoUrl}（${t('在新窗口打开|Opens in new window|新しいウィンドウで開く')}）`)

  const runAction=async(opPath:string,method:'POST'|'PATCH',body:Data,okMsg:string,focusKey?:string)=>{
   const next=await api<Data>(opPath,method,body,signal)
   if(signal?.aborted)return
   renderData(next,pagesMod)
   if(focusKey)queueMicrotask(()=>restoreRepoFocus(focusKey))
   const ar=(next.actionResult&&typeof next.actionResult==='object'?next.actionResult:null) as Data|null
   if(ar?.deduped){
    toast(t('60 秒内已执行过该操作，已返回最近结果。|Operation already ran within 60 seconds; showing latest result.|60秒以内に実行済みのため最新結果を表示しています。'))
   }else if(ar&&ar.ok===false){
    toast(String(ar.error||t('操作未成功，请查看状态说明。|Action did not succeed; see status details.|処理は完了しませんでした。状態を確認してください。')),true)
   }else{
    toast(t(okMsg))
   }
  }

  const mismatchBanner=isMismatch?h('div','repoMismatchBanner stack',
   h('strong','',t('! 官方仓库身份核对不通过|! Official repository identity mismatch|! 公式リポジトリ確認エラー')),
   h('p','wrap',t('已停用关于正文刷新与更新检查，并自动关闭两个定时开关；已发布的关于页与当前运行版本不受影响。不提供更换仓库或忽略核对入口，请待原仓库恢复后点击「重新核对」。|About refresh and update checks are paused and scheduled checks turned off. Published pages and the running version are unaffected. No override or repository switch is provided; click Re-verify once the official repository is restored.|概要同期と更新確認を停止し、定期チェックをオフにしました。公開中のページと稼働中のバージョンには影響しません。リポジトリ変更や無視はできず、復旧後に「再確認」が必要です。')),
   ident.error?h('small','wrap',String(ident.error)):null
  ):null

  const rateBanner=isRateLimited?h('p','envNotice wrap',
   t('GitHub 请求限流冷却中（不自动重试），可重试时间：|GitHub rate-limit cooldown active (no auto-retry); retry after: |GitHub レート制限待機中（自動再試行なし）・再試行可能時刻：')+date(retryAt)
  ):null

  // --- Card 1: Official Repository & ABOUT.md Sync (ADM-08, UPD-01, UPD-02, UPD-03, UPD-08) ---
  const verifyBtn=canEdit?btn('重新核对|Re-verify|再確認',()=>runAction('/admin/repo/verify','POST',{},'官方仓库身份核对完成|Official repository identity verified|公式リポジトリの確認が完了しました','verify'),'outline'):null
  if(verifyBtn){
   verifyBtn.dataset.repoFocus='verify'
   if(isRateLimited)verifyBtn.disabled=true
  }

  const refreshAboutBtn=canEdit?btn('刷新内容|Refresh content|内容を取得',()=>runAction('/admin/repo/about/refresh','POST',{},'已拉取官方 ABOUT.md 待预览内容（尚未发布，公开页未变更）|Fetched official ABOUT.md for preview (live About page unchanged)|公式 ABOUT.md をプレビュー用に取得しました（公開ページは未変更）','refresh-about'),'primary'):null
  if(refreshAboutBtn){
   refreshAboutBtn.dataset.repoFocus='refresh-about'
   if(isMismatch||isRateLimited)refreshAboutBtn.disabled=true
  }

  const pending=(canEdit&&about.pending&&typeof about.pending==='object'&&Object.keys(about.pending).length?about.pending:null) as Data|null
  const pendingLangs=(pending?.languages&&typeof pending.languages==='object'?pending.languages:{}) as Data
  const pendingDiffs=(pending?.diffs&&typeof pending.diffs==='object'?pending.diffs:{}) as Data
  const pendingChanged=(pending?.changed&&typeof pending.changed==='object'?pending.changed:{}) as Data
  const langMeta=(about.languages&&typeof about.languages==='object'?about.languages:{}) as Data
  const canRollback=(about.canRollback&&typeof about.canRollback==='object'?about.canRollback:{}) as Data

  const openPendingModal=()=>{
   if(!pending)return
   let viewLang:PageLang=normalizeLangCode(lang())
   let viewTab:'preview'|'diff'='preview'
   const viewHost=div(),ignoredNote=hint('')
   const langBtns:Record<PageLang,HTMLButtonElement>={
    zh:btn('简体中文',()=>{viewLang='zh';renderModalBody()},'outline'),
    en:btn('English',()=>{viewLang='en';renderModalBody()},'outline'),
    ja:btn('日本語',()=>{viewLang='ja';renderModalBody()},'outline')
   }
   const tabPreview=btn('排版预览|Formatted preview|プレビュー',()=>{viewTab='preview';renderModalBody()},'primary')
   const tabDiff=btn('与现行内容差异|Diff vs live|現行との差分',()=>{viewTab='diff';renderModalBody()},'outline')

   const renderModalBody=()=>{
    for(const l of langs){
     langBtns[l].className=viewLang===l?'primary':'outline'
     langBtns[l].setAttribute('aria-pressed',String(viewLang===l))
    }
    tabPreview.className=viewTab==='preview'?'primary':'outline'
    tabPreview.setAttribute('aria-pressed',String(viewTab==='preview'))
    tabDiff.className=viewTab==='diff'?'primary':'outline'
    tabDiff.setAttribute('aria-pressed',String(viewTab==='diff'))
    ignoredNote.textContent=''
    const entry=(pendingLangs[viewLang]&&typeof pendingLangs[viewLang]==='object'?pendingLangs[viewLang]:{}) as Data
    const st=String(entry.status||'missing')
    if(pending.fileError){
     viewHost.replaceChildren(h('p','error wrap',String(pending.fileError)))
     return
    }
    if(st==='error'){
     viewHost.replaceChildren(h('p','error wrap',String(entry.error||t('该语言校验未通过，不能发布。|Validation failed for this language.|この言語は検証エラーのため公開できません。'))))
     return
    }
    if(st==='missing'){
     viewHost.replaceChildren(hint('本次 ABOUT.md 不包含该语言段落；发布其他语言时，该语言将继续保留上次发布内容或内置默认文案（不以其他语言代替）。|This ABOUT.md does not include this language; its live page keeps the previous published text or built-in default (never substituted with another language).|この言語の記述は含まれていません。既存の公開内容または組み込み既定文が維持されます。'))
     return
    }
    if(viewTab==='preview'){
     const previewData:Data={
      slug:'about',
      published:true,
      titles:{[viewLang]:String(entry.title||'')},
      bodies:{[viewLang]:String(entry.markdown||'')},
      fixed:{
       siteName:state.site?.siteName||'阳子云空间',
       projectName:repo.name||'UntitledDrive',
       projectUrl:repoUrl,
       license:build.license||'AGPL-3.0-only',
       aboutSources:{[viewLang]:{source:'repo',commit:String(pending.commit||''),updatedAt:String(pending.fetchedAt||'')}}
      }
     }
     const out=pagesMod.renderPublicSitePage('about',previewData,viewLang,{isPreview:true})
     viewHost.replaceChildren(out.el)
     if(out.ignoredCount>0){
      ignoredNote.textContent=t(`预览已按安全规则忽略 ${out.ignoredCount} 处原始 HTML、图片或不允许的链接。|Preview ignored ${out.ignoredCount} unsafe HTML, image, or disallowed link item(s).|安全規則により ${out.ignoredCount} 件の非許可要素を除外しました。`)
     }
     return
    }
    const diffList:Data[]=Array.isArray(pendingDiffs[viewLang])?pendingDiffs[viewLang]:[]
    const hasDiff=diffList.some(x=>x.op==='add'||x.op==='remove')
    if(!diffList.length||!hasDiff){
     viewHost.replaceChildren(hint('该语言内容与当前线上显示无差异。|No differences from the currently live text for this language.|現行の表示内容と差分はありません。'))
     return
    }
    const pre=h('div','legalDiffPre')
    pre.tabIndex=0;pre.setAttribute('role','region');pre.setAttribute('aria-label',t('关于正文差异|About text diff|概要本文の差分'))
    for(const item of diffList){
     const op=String(item.op||'equal')
     const prefix=op==='add'?'+ ':op==='remove'?'− ':'  '
     const cls='legalDiffLine '+(op==='add'?'legalDiffAdd':op==='remove'?'legalDiffDel':'legalDiffCtx')
     pre.append(h('div',cls,prefix+String(item.line||'')))
    }
    viewHost.replaceChildren(pre)
   }

   const checks:Record<PageLang,HTMLInputElement>={
    zh:input('pub_zh','checkbox',false),
    en:input('pub_en','checkbox',false),
    ja:input('pub_ja','checkbox',false)
   }
   const checkRows:HTMLElement[]=[]
   let anyPublishable=false
   for(const l of langs){
    const entry=(pendingLangs[l]&&typeof pendingLangs[l]==='object'?pendingLangs[l]:{}) as Data
    const ok=!pending.fileError&&entry.status==='ready'
    const chg=pendingChanged[l]===true
    checks[l].disabled=!ok
    checks[l].checked=ok&&chg
    if(ok)anyPublishable=true
    const desc=pending.fileError
     ?t('文件级分隔错误，整份文件暂不可发布|File-level marker error; file cannot be published|ファイル全体の区切りエラーのため公開不可')
     :entry.status==='ready'
      ?(chg?t('校验通过（有变化）|Valid (changed)|検証OK（変更あり）'):t('校验通过（与现行一致）|Valid (unchanged)|検証OK（変更なし）'))
      :entry.status==='error'
       ?String(entry.error||t('校验失败|Validation error|検証エラー'))
       :t('文件中无此语言（保留现行或内置文案）|Not present in file (keeps live or built-in)|ファイル内に記述なし（現行維持）')
    checkRows.push(h('label','check',checks[l],h('span','wrap',`${langLabels[l]} — ${desc}`)))
   }
   const pubErr=h('div','error formErrorTop');pubErr.role='alert';pubErr.hidden=true
   const setPubErr=(msg:string,focusEl?:HTMLElement|null)=>{
    pubErr.textContent=msg
    pubErr.hidden=!msg
    if(msg)pubErr.scrollIntoView({block:'nearest'})
    if(focusEl&&focusEl.isConnected)focusEl.focus({preventScroll:true})
   }
   for(const l of langs)checks[l].onchange=()=>setPubErr('')
   let d:HTMLDialogElement|null=null
   const publishSelBtn=btn('发布选中语言|Publish selected languages|選択した言語を公開',async()=>{
    setPubErr('')
    const picked=langs.filter(l=>!checks[l].disabled&&checks[l].checked)
    if(!picked.length){
     const firstEnabled=langs.map(l=>checks[l]).find(c=>!c.disabled)||null
     setPubErr(t('请至少勾选一种通过校验的语言。|Select at least one valid language to publish.|検証済みの言語を1つ以上選択してください。'),firstEnabled)
     return
    }
    try{
     await runAction('/admin/repo/about/publish','POST',{languages:picked,commit:String(pending.commit||'')},'已发布所选语言的官方关于正文|Published selected official About language(s)|選択した言語の公式概要を公開しました','publish')
     d?.close()
    }catch(e){setPubErr(message(e))}
   },'primary')
   if(!anyPublishable||isMismatch)publishSelBtn.disabled=true

   d=modal(
    '官方 ABOUT.md 预览与发布|Official ABOUT.md preview & publish|公式 ABOUT.md のプレビューと公開',
    hint(`${t('提交号|Commit|コミット')}：${String(pending.commit||'—').slice(0,12)} · ${pending.fetchedAt?date(String(pending.fetchedAt)):''}`),
    hint('请核对排版预览与差异后再发布：正文仅替换关于页正文区，绝不影响隐私政策、服务条款、许可证、官方项目链接或软件版本信息。|Review the preview and diff before publishing: only the About body changes; Privacy, Terms, licenses, the official project link, and version info are never altered.|公開前にプレビューと差分を確認してください。概要本文のみ更新され、プライバシー・利用規約・ライセンス・公式プロジェクトリンク・バージョン情報は変更されません。'),
    pending.fileError?h('p','error wrap',String(pending.fileError)):null,
    h('div','row legalLangBar',langBtns.zh,langBtns.en,langBtns.ja,tabPreview,tabDiff),
    ignoredNote,
    viewHost,
    h('hr'),
    h('div','stack',h('strong','',t('选择要发布的语言|Select languages to publish|公開する言語を選択')),pubErr,...checkRows),
    row(publishSelBtn,btn('关闭|Close|閉じる',()=>d?.close(),'outline'))
   )
   d.classList.add('legalModal')
   renderModalBody()
  }

  const previewPublishBtn=canEdit&&pending?btn('预览、差异与发布|Preview, diff & publish|プレビュー・差分・公開',openPendingModal,'outline'):null
  if(previewPublishBtn)previewPublishBtn.dataset.repoFocus='publish'

  const aboutLangList=h('div','stack',...langs.map(l=>{
   const lm=(langMeta[l]&&typeof langMeta[l]==='object'?langMeta[l]:{}) as Data
   const pe=(pendingLangs[l]&&typeof pendingLangs[l]==='object'?pendingLangs[l]:null) as Data|null
   const srcKey=String(lm.source||'builtin')
   const rbAllowed=canRollback[l]===true
   const peTag=pending?.fileError
    ?h('span','stateTag bad poolTag',t(`第 ${Number(pending.fileErrorLine||0)} 行分隔错误|Marker error L${Number(pending.fileErrorLine||0)}|区切りエラー L${Number(pending.fileErrorLine||0)}`))
    :pe?.status==='error'
     ?h('span','stateTag bad poolTag',t(`第 ${Number(pe.errorLine||0)} 行错误|Error L${Number(pe.errorLine||0)}|エラー L${Number(pe.errorLine||0)}`))
     :pe?.status==='ready'
      ?(pendingChanged[l]===true?h('span','stateTag warn poolTag',t('有新内容待预览|New draft ready|新内容あり（未公開）')):h('span','stateTag poolTag',t('与待预览一致|Matches fetched|取得済みと一致')))
      :pe?.status==='missing'
       ?h('span','stateTag unknown poolTag',t('文件中无此语言|Not in file|ファイルに未記載'))
       :null
   let rowActions:HTMLElement|null=null
   if(canEdit){
    const rbBtn=btn('撤回上次发布|Rollback|前回へ戻す',()=>ask('撤回上次关于发布|Rollback About language|概要を前回へ戻す',`${langLabels[l]} — `+t('离线撤回到该语言最近一次历史快照（不联网，不影响其他语言）。|Offline rollback to the previous snapshot for this language (no network; other languages unchanged).|オフラインでこの言語の直前スナップショットへ戻します（他言語は不変）。'),()=>runAction('/admin/repo/about/rollback','POST',{lang:l},'已撤回该语言的关于正文|Rolled back About language|概要を前回へ戻しました','rollback-'+l)),'outline')
    rbBtn.dataset.repoFocus='rollback-'+l
    rbBtn.setAttribute('aria-label',`${t('撤回上次发布|Rollback|前回へ戻す')}：${langLabels[l]}`)
    if(!rbAllowed)rbBtn.disabled=true
    const restoreBtn=btn('恢复内置文案|Restore built-in|既定文へ戻す',()=>ask('恢复内置关于文案|Restore built-in About copy|組み込み概要文へ戻す',`${langLabels[l]} — `+t('不联网即可将此语言恢复为程序内置关于文案（操作本身可再次撤回）。|Restores built-in About copy offline for this language (also reversible via rollback).|オフラインでこの言語を組み込み既定文へ戻します（再撤回可）。'),()=>runAction('/admin/repo/about/restore-builtin','POST',{lang:l},'已恢复该语言的内置关于文案|Restored built-in About copy|組み込み概要文へ戻しました','restore-'+l)),'outline')
    restoreBtn.dataset.repoFocus='restore-'+l
    restoreBtn.setAttribute('aria-label',`${t('恢复内置文案|Restore built-in|既定文へ戻す')}：${langLabels[l]}`)
    rowActions=row(rbBtn,restoreBtn)
   }
   return h('div','repoLangRow stack',
    row(
     h('strong','',langLabels[l]),
     h('span','stateTag poolTag',t(sourceLabels[srcKey]||sourceLabels.builtin)),
     peTag,
     lm.updatedAt?h('small','muted',date(String(lm.updatedAt))):null,
     lm.commit?h('small','muted',String(lm.commit).slice(0,8)):null
    ),
    pe?.status==='error'&&pe.error?h('small','error wrap',String(pe.error)):null,
    rowActions
   )
  }))

  const aboutSchedSel=canEdit?select('aboutCheckSchedule',{
   off:'关闭（默认，仅手动刷新）|Off (default, manual only)|オフ（既定・手動のみ）',
   daily:'每天检查一次（只通知待预览，不自动发布）|Daily (notify only, never auto-publish)|毎日1回（通知のみ・自動公開なし）'
  },String(about.schedule||'off')):null
  if(aboutSchedSel){
   aboutSchedSel.dataset.repoFocus='about-sched'
   aboutSchedSel.setAttribute('aria-label',t('定时检查关于内容|Scheduled About check|概要の定期確認'))
   if(isMismatch)aboutSchedSel.disabled=true
   aboutSchedSel.onchange=()=>{void runAction('/admin/repo/schedules','PATCH',{aboutCheckSchedule:aboutSchedSel.value},'已更新关于内容检查计划|About check schedule saved|概要確認スケジュールを保存しました','about-sched').catch(e=>{aboutSchedSel.value=String(about.schedule||'off');fail(e)})}
  }

  const aboutCard=card(
   row(
    title('官方仓库与关于正文同步|Official repository & About sync|公式リポジトリと概要同期'),
    identityBadge(String(ident.status||'unverified'))
   ),
   mismatchBanner,
   rateBanner,
   h('div','siteReadOnlyBox stack',
    row(h('small','muted',t('固定官方仓库（随程序固定，禁止修改地址、分支或文件名）：|Fixed official repository (built-in; URL, branch, and filename cannot be changed): |固定公式リポジトリ（プログラム内蔵・URL/ブランチ/ファイル名は変更不可）：')),repoLink),
    h('small','muted wrap',`${t('来源文件|Source file|対象ファイル')}：${String(repo.aboutFile||'ABOUT.md')}（${t('默认分支根目录，不读取 README.md|default branch root; README.md is never read|既定ブランチ直下・README.mdは非参照')}）${repo.defaultBranch?` · ${t('分支|Branch|ブランチ')}：${String(repo.defaultBranch)}`:''}${about.commit?` · ${t('提交|Commit|コミット')}：${String(about.commit).slice(0,12)}`:''}`),
    ident.checkedAt?h('small','muted',`${t('上次身份核对|Last identity check|前回確認')}：${date(String(ident.checkedAt))}`):null,
    about.checkedAt?h('small','muted',`${t('上次内容检查|Last content check|前回取得')}：${date(String(about.checkedAt))}`):null
   ),
   about.error&&!isMismatch?h('p','envNotice wrap',String(about.error)):null,
   canEdit?row(verifyBtn,refreshAboutBtn,previewPublishBtn):hint('普通管理员为只读视图；仅超级管理员可核对仓库、刷新、预览、发布或恢复内置关于文案。|Read-only for regular admins; only superadmins can verify, refresh, preview, publish, or restore built-in About copy.|一般管理者は閲覧専用です。確認・取得・公開・既定復元は最高管理者のみ実行できます。'),
   aboutLangList,
   aboutSchedSel?field('定时检查关于内容（默认关；开启后仅服务器联网，不发送用户数据，只通知待预览、绝不自动发布）|Scheduled About check (off by default; server-side only, zero user data, notify only — never auto-publishes)|概要の定期確認（既定オフ・サーバー通信のみ・ユーザーデータ非送信・自動公開なし）',aboutSchedSel):hint(`${t('定时检查关于内容|Scheduled About check|概要定期確認')}：${String(about.schedule||'off')==='daily'?t('每天（只通知不自动发布）|Daily (notify only)|毎日（通知のみ）'):t('关闭|Off|オフ')}`)
  )

  // --- Card 2: Version & Update Notice (ADM-08, UPD-04, UPD-05, UPD-07, X-27) ---
  const curVerStr=`${String(build.version||'0.0.0-dev')}${build.build?` (${String(build.build)})`:''}`
  const latest=(upd.latest&&typeof upd.latest==='object'&&Object.keys(upd.latest).length?upd.latest:null) as Data|null
  const updStatus=String(upd.status||'never')
  const updTag=updStatus==='available'
   ?h('span','stateTag warn poolTag',t('有新版本|Update available|新バージョンあり'))
   :updStatus==='latest'
    ?h('span','stateTag poolTag','✓ '+t('已是最新|Up to date|最新'))
    :updStatus==='repo_mismatch'||updStatus==='error'||updStatus==='offline'
     ?h('span','stateTag bad poolTag',t('检查受阻|Check issue|確認不可'))
     :h('span','stateTag unknown poolTag',t(updStatus==='no_release'?'尚无正式版|No release yet|正式版なし':updStatus==='rate_limited'?'限流等待|Rate limited|制限中':'尚未检查|Not checked|未確認'))

  const checkUpdBtn=canEdit?btn('检查更新|Check for updates|更新を確認',()=>runAction('/admin/repo/updates/check','POST',{},'版本检查完成|Update check completed|更新確認が完了しました','check-updates'),'primary'):null
  if(checkUpdBtn){
   checkUpdBtn.dataset.repoFocus='check-updates'
   if(isMismatch||isRateLimited)checkUpdBtn.disabled=true
  }

  const updSchedSel=canEdit?select('updateCheckSchedule',{
   off:'关闭（默认，仅手动检查）|Off (default, manual only)|オフ（既定・手動のみ）',
   daily:'每天检查一次（只检查不下载）|Daily (check only, never downloads)|毎日1回（確認のみ・ダウンロードなし）',
   weekly:'每周检查一次（只检查不下载）|Weekly (check only, never downloads)|毎週1回（確認のみ・ダウンロードなし）'
  },String(upd.schedule||'off')):null
  if(updSchedSel){
   updSchedSel.dataset.repoFocus='update-sched'
   updSchedSel.setAttribute('aria-label',t('定时检查更新|Scheduled update check|更新の定期確認'))
   if(isMismatch)updSchedSel.disabled=true
   updSchedSel.onchange=()=>{void runAction('/admin/repo/schedules','PATCH',{updateCheckSchedule:updSchedSel.value},'已更新软件更新检查计划|Update check schedule saved|更新確認スケジュールを保存しました','update-sched').catch(e=>{updSchedSel.value=String(upd.schedule||'off');fail(e)})}
  }

  let releaseBox:HTMLElement|null=null
  if(latest&&latest.tag){
   const relLink=h('a','',`${String(latest.tag)} (GitHub) ↗`)
   relLink.href=String(latest.htmlUrl||repoUrl)
   relLink.target='_blank';relLink.rel='noopener noreferrer nofollow'
   relLink.setAttribute('aria-label',`${String(latest.tag)} (GitHub)（${t('在新窗口打开|Opens in new window|新しいウィンドウで開く')}）`)
   let notesDetails:HTMLElement|null=null
   if(canEdit&&typeof latest.notes==='string'&&latest.notes.trim()){
    const det=h('details','legalHistoryDetails')
    const detSum=h('summary','',t('查看发行说明（原文，程序内安全排版，不加载图片）|View release notes (verbatim, safely formatted in-app, no images)|リリースノートを表示（原文・安全整形・画像非表示）'))
    det.append(detSum)
    det.addEventListener('keydown',e=>{
     if(e.key==='Escape'&&det.open){e.preventDefault();e.stopPropagation();det.open=false;detSum.focus()}
    })
    const rendered=pagesMod.markdownWithStats(String(latest.notes),undefined,undefined,{relativeRepoBase:`${repoUrl}/blob/${String(latest.tag)}/`})
    const inner=h('div','stack',rendered.el)
    if(latest.notesTruncated===true){
     inner.append(h('p','muted wrap',t('发行说明超过 256 KB 显示上限，已在段落边界截断；完整说明请前往上方 GitHub 发布页查看。|Release notes exceeded 256 KB and were truncated at a paragraph boundary; open the GitHub link above for the full notes.|リリースノートは256 KB上限のため段落境界で省略しました。全文は上の GitHub ページをご覧ください。')))
    }
    det.append(inner)
    notesDetails=det
   }
   releaseBox=h('div','siteReadOnlyBox stack',
    row(h('strong','',`${t('最高正式版本|Latest stable release|最新正式版')}：${String(latest.tag)}`),latest.publishedAt?h('small','muted',date(String(latest.publishedAt))):null,relLink),
    latest.name&&String(latest.name)!==String(latest.tag)?h('small','muted wrap',String(latest.name)):null,
    h('p','envNotice wrap',t('当前版本尚未配置离线更新签名公钥（X-27 待用户决定密钥生成、保管与轮换方案），按 UPD-05 仅展示发行说明与版本提示，不提供安装包拉取，亦不自动下载、执行程序或修改服务器部署。|Offline update signing public keys are not configured yet (X-27 pending user decision on key custody and rotation). Per UPD-05, only release notes and version notices are shown; package pull, auto-download, execution, and automatic deployment are disabled.|オフライン更新署名公開鍵が未設定（X-27 未決）のため、UPD-05 に従いリリースノートと通知のみ表示します。自動ダウンロード・実行・自動デプロイは行いません。')),
    notesDetails
   )
  }

  const updateCard=card(
   row(
    title('版本与更新提示|Version & update notice|バージョンと更新通知'),
    updTag
   ),
   isMismatch?h('p','error wrap',t('官方仓库身份异常期间已停用更新检查。|Update checks are disabled while official repository identity check is failing.|公式リポジトリ確認エラー中は更新確認を停止しています。')):null,
   h('div','siteReadOnlyBox stack',
    row(h('strong','',`${t('当前运行版本|Running version|現在のバージョン')}：${curVerStr}`),h('small','muted',`${String(build.os||'linux')}/${String(build.arch||'amd64')} · ${String(build.license||'AGPL-3.0-only')}`)),
    h('p','wrap',updateStatusText(updStatus,latest,curVerStr,retryAt)),
    upd.checkedAt?h('small','muted',`${t('上次检查时间|Last checked|前回確認')}：${date(String(upd.checkedAt))}`):null,
    upd.error&&!isMismatch?h('small','error wrap',String(upd.error)):null
   ),
   canEdit?row(checkUpdBtn):null,
   releaseBox,
   updSchedSel?field('定时检查更新（默认关；只检查并通知超级管理员，不下载不安装）|Scheduled update check (off by default; checks and notifies superadmins only — never downloads or installs)|更新の定期確認（既定オフ・確認と通知のみ・自動ダウンロードや適用なし）',updSchedSel):hint(`${t('定时检查更新|Scheduled update check|更新定期確認')}：${String(upd.schedule||'off')==='daily'?t('每天|Daily|毎日'):String(upd.schedule||'off')==='weekly'?t('每周|Weekly|毎週'):t('关闭|Off|オフ')}`),
   hint('本系统不具备容器控制权限，不自动替换镜像、迁移数据库或重启服务；正式升级请按部署文档在服务器手动完成。|This app has no container control permissions and never replaces images, migrates databases, or restarts services automatically; upgrades are performed manually on the server.|本システムは自動アップグレードや再起動を行いません。更新はサーバー上で手動実施してください。')
  )

  host.replaceChildren(aboutCard,updateCard)
 }

 const wrapper=div()
 const init=async()=>{
  wrapper.replaceChildren(h('div','loading',t('加载中…|Loading…|読み込み中…')))
  try{
   const [data,pagesMod]=await Promise.all([api<Data>('/admin/repo','GET',undefined,signal),lazyChunk(()=>import('./pages'))])
   if(signal?.aborted)return
   host.replaceChildren()
   renderData(data,pagesMod)
   wrapper.replaceChildren(host)
  }catch(e){
   if(signal?.aborted)return
   wrapper.replaceChildren(h('div','error',message(e)),btn(retry,()=>void init()))
  }
 }
 void init()
 return wrapper
}

function publishing(signal?:AbortSignal){
 const box=div(),nav=h('div','row legalLangBar')
 const langs:PageLang[]=['zh','en','ja']
 const langLabels:Record<PageLang,string>={zh:'简体中文',en:'English',ja:'日本語'}
 let activeSlug='about'
 let pageDirty=false
 const setPageDirty=(next:boolean)=>{
  pageDirty=next
  syncUnsavedBeforeUnload()
 }
 registerUnsavedGuard(()=>pageDirty,signal)
 const navBtns:Record<string,HTMLButtonElement>={}
 let showSeq=0
 let showCtrl:AbortController|null=null
 signal?.addEventListener('abort',()=>{showSeq++;showCtrl?.abort();showCtrl=null;setPageDirty(false)},{once:true})
 const show=(slug:string,focusKey?:string)=>{
  if(signal?.aborted)return
  const seq=++showSeq
  showCtrl?.abort()
  const reqCtrl=new AbortController()
  showCtrl=reqCtrl
  const reqSignal=reqCtrl.signal
  activeSlug=slug
  setPageDirty(false)
  for(const k of Object.keys(navBtns)){
   navBtns[k].className=k===slug?'primary':'outline'
   navBtns[k].setAttribute('aria-pressed',String(k===slug))
  }
  void load(box,async()=>{
   const path='/admin/pages/'+slug
   const [{openPageVersionModal,renderPublicSitePage},data]=await Promise.all([lazyChunk(()=>import('./pages')),api(path,'GET',undefined,reqSignal) as Promise<Data>])
   if(reqSignal.aborted||signal?.aborted||seq!==showSeq)return []
   const canEdit=root()
   const pubTitles=(data.titles&&typeof data.titles==='object'?data.titles:{}) as Data
   const pubBodies=(data.bodies&&typeof data.bodies==='object'?data.bodies:{}) as Data
   const srvDraft=(data.draft&&typeof data.draft==='object'?data.draft:null) as Data|null
   const draftTitles=(srvDraft?.titles&&typeof srvDraft.titles==='object'?srvDraft.titles:pubTitles) as Data
   const draftBodies=(srvDraft?.bodies&&typeof srvDraft.bodies==='object'?srvDraft.bodies:pubBodies) as Data
   const baseTitles:Record<PageLang,string>={zh:String(draftTitles.zh||''),en:String(draftTitles.en||''),ja:String(draftTitles.ja||'')}
   const baseBodies:Record<PageLang,string>={zh:String(draftBodies.zh||''),en:String(draftBodies.en||''),ja:String(draftBodies.ja||'')}
   const editTitles:Record<PageLang,string>={...baseTitles}
   const editBodies:Record<PageLang,string>={...baseBodies}
   let editLang:PageLang=normalizeLangCode(lang())
   let previewLang:PageLang=editLang

   const supportsSchedule=data.supportsSchedule===true
   const scheduled=(canEdit&&data.scheduled&&typeof data.scheduled==='object'?data.scheduled:null) as Data|null
   const upcoming=(data.upcoming&&typeof data.upcoming==='object'?data.upcoming:null) as Data|null
   const histItems:Data[]=Array.isArray(data.history)?data.history:[]
   const builtinUpdate=(canEdit&&data.builtinUpdate&&typeof data.builtinUpdate==='object'&&data.builtinUpdate.available===true?data.builtinUpdate:null) as Data|null
   let adoptBuiltinRev=''
   let editRev=0
   let mutating=false
   let hasScheduled=Boolean(scheduled)
   const computePageDirty=()=>Boolean(adoptBuiltinRev)||langs.some(l=>editTitles[l]!==baseTitles[l]||editBodies[l]!==baseBodies[l])
   const syncPageDirty=()=>{
    if(reqSignal.aborted||signal?.aborted||seq!==showSeq)return
    setPageDirty(computePageDirty())
   }
   let saveDraftBtn:HTMLButtonElement|null=null
   let discardDraftBtn:HTMLButtonElement|null=null
   let publishBtn:HTMLButtonElement|null=null
   let cancelSchedBtn:HTMLButtonElement|null=null
   let keepBtn:HTMLButtonElement|null=null
   const setMutating=(busy:boolean)=>{
    mutating=busy
    if(saveDraftBtn)saveDraftBtn.disabled=busy
    if(discardDraftBtn)discardDraftBtn.disabled=busy
    if(publishBtn)publishBtn.disabled=busy||hasScheduled
    if(cancelSchedBtn)cancelSchedBtn.disabled=busy
    if(keepBtn)keepBtn.disabled=busy
    if(!busy&&hasScheduled){
     queueMicrotask(()=>{
      if(publishBtn&&hasScheduled&&!reqSignal.aborted&&!signal?.aborted&&seq===showSeq)publishBtn.disabled=true
     })
    }
   }

   const statusRow=row(
    data.published
     ?h('span','stateTag poolTag',`✓ ${t('已发布|Published|公開中')} v${Number(data.version||1)}`)
     :h('span','stateTag warn poolTag',t('尚未发布（公开页显示默认说明）|Unpublished (public shows defaults)|未公開（既定案内を表示中）')),
    srvDraft?h('span','stateTag warn poolTag',t('存在未发布草稿（对外不可见）|Unpublished draft saved (hidden from public)|未公開下書きあり（非公開）')):null,
    upcoming?.effectiveAt?h('span','stateTag warn poolTag',t('已安排定时生效|Scheduled|発効予約中')+' v'+Number(upcoming.version||0)+' · '+date(String(upcoming.effectiveAt))):null,
    data.published&&(data.effectiveAt||data.updatedAt)
     ?hint((supportsSchedule?t('当前生效|Effective|発効日時'):t('最近发布|Last published|最終公開'))+' · '+date(String(data.effectiveAt||data.updatedAt)))
     :null
   )

   const historyBox=supportsSchedule?card(
    title('已发布历史版本（只读不可修改）|Published version history (immutable)|公開済み履歴（変更不可）'),
    histItems.length
     ?h('div','stack legalHistoryList',...histItems.map(item=>{
      const v=Number(item.version||0)
      const eff=item.effectiveAt?date(String(item.effectiveAt)):''
      const by=item.publishedByName?` · ${String(item.publishedByName)}`:''
      const viewBtn=btn('查看版本|View version|表示',()=>openPageVersionModal(slug,v,previewLang,viewBtn,reqSignal),'outline')
      viewBtn.setAttribute('aria-label',`${t('查看版本|View version|表示')}：v${v}`)
      return h('div','row legalHistoryItem',
       h('strong','',`v${v}`),
       item.isCurrent?h('span','stateTag',t('当前生效|Current|現行')):'',
       h('small','muted wrap',`${eff}${by}`),
       viewBtn
      )
     }))
     :hint('尚无已发布历史版本（草稿与未到生效时间的计划版本不会出现在公开历史中）。|No published history yet (drafts and future scheduled versions are excluded from public history).|公開済みの履歴はまだありません（下書きや発効前の版は公開履歴に出ません）。')
   ):null

   let scheduledCard:HTMLElement|null=null
   const scheduledHint=scheduled?hint('存在待生效计划版本期间，可继续保存私有草稿；如需立即发布或更改定时版本，请先取消上方定时生效。|You may still edit private drafts while a release is scheduled; cancel the pending schedule above before publishing or rescheduling.|予約版がある間も下書き保存は可能です。即時公開や変更を行うには上の予約を取り消してください。'):null
   if(scheduled){
    cancelSchedBtn=btn('取消定时生效|Cancel scheduled release|予約を取り消す',()=>{
     if(mutating||reqSignal.aborted||signal?.aborted||seq!==showSeq)return
     ask('取消定时生效|Cancel scheduled release|予約を取り消す',t('取消后该计划版本将作废且不会生效，当前已发布版本保持不变。|Cancelling voids this scheduled release; the currently live version remains unchanged.|取り消すとこの予約版は発効せず、現行の公開版が維持されます。'),async()=>{
      if(mutating||reqSignal.aborted||signal?.aborted||seq!==showSeq)return
      setMutating(true)
      try{
       await api(path+'/schedule','DELETE',undefined,reqSignal)
       if(reqSignal.aborted||signal?.aborted||seq!==showSeq)return
       hasScheduled=false
       if(computePageDirty()){
        scheduledCard?.remove()
        scheduledCard=null
        scheduledHint?.remove()
        cancelSchedBtn=null
        toast(t('已取消定时生效（当前未保存编辑已保留）|Scheduled release cancelled (unsaved edits preserved)|発効予約を取り消しました（未保存の編集は保持されています）'))
        queueMicrotask(()=>{
         if(!reqSignal.aborted&&!signal?.aborted&&seq===showSeq&&!document.querySelector('dialog[open]')&&publishBtn?.isConnected&&!publishBtn.disabled&&(!document.activeElement||document.activeElement===document.body||!document.activeElement.isConnected)){
          publishBtn.focus({preventScroll:true})
         }
        })
        return
       }
       toast(t('已取消定时生效|Scheduled release cancelled|発効予約を取り消しました'))
       show(activeSlug,'publish')
      }catch(e){
       if(reqSignal.aborted||signal?.aborted||seq!==showSeq||(e instanceof DOMException&&e.name==='AbortError'))return
       throw e
      }finally{
       setMutating(false)
      }
     })
    },'danger')
    scheduledCard=card(
     row(
      h('strong','',t('已安排定时生效版本（到期前对外仅提示生效时间，不泄露正文）|Scheduled version (public shows effective time only, never unreleased text)|発効予約中の版（発効前は日時のみ案内し本文は非公開）')),
      h('span','stateTag warn',`v${Number(scheduled.version||0)} · ${date(String(scheduled.effectiveAt||''))}`)
     ),
     hint(scheduled.notifyAll
      ?t('到期自动切换时将向全部用户发送站内通知（不强制重新同意，也不锁定账号）。|Will send an in-app notification to all users upon activation (no forced re-consent or account lock).|発効時に全ユーザーへサイト内通知を送信します（強制再同意やアカウント停止は行いません）。')
      :t('到期自动切换时不发送全员站内通知。|Will activate without sending an all-user notification.|発効時に全ユーザー通知は送信しません。')),
     row(
      btn('预览定时版本|Preview scheduled version|予約版をプレビュー',()=>{
       const schedModalBody=div()
       let sLang:PageLang=previewLang
       const sBtns:Record<PageLang,HTMLButtonElement>={
        zh:btn('简体中文',()=>{sLang='zh';renderSched()},'outline'),
        en:btn('English',()=>{sLang='en';renderSched()},'outline'),
        ja:btn('日本語',()=>{sLang='ja';renderSched()},'outline')
       }
       const renderSched=()=>{
        for(const l of langs){sBtns[l].className=sLang===l?'primary':'outline';sBtns[l].setAttribute('aria-pressed',String(sLang===l))}
        schedModalBody.replaceChildren(renderPublicSitePage(slug,{...data,published:true,version:scheduled.version,effectiveAt:scheduled.effectiveAt,titles:scheduled.titles||{},bodies:scheduled.bodies||{},legacyTitle:scheduled.title||'',legacyBody:scheduled.body||''},sLang,{isPreview:true}).el)
       }
       const d=modal(`${t(pages[slug])} · ${t('定时版本预览|Scheduled preview|予約版プレビュー')} v${Number(scheduled.version||0)}`,h('div','row legalLangBar',sBtns.zh,sBtns.en,sBtns.ja),schedModalBody)
       d.classList.add('legalModal')
       renderSched()
      },'outline'),
      cancelSchedBtn
     )
    )
   }

   const legacyBox=(data.legacyBody||data.legacyTitle)&&!Object.keys(pubBodies).length&&!Object.keys(pubTitles).length?card(
    title('已保留的单语言历史正文|Preserved legacy single-language text|保持中の単一言語履歴本文'),
    hint('以下为升级前已发布的单语言内容，未自动改写或猜测语言；保存草稿不会覆盖公开页，只有发布后才会更新。|Legacy single-language content published before trilingual support. Preserved verbatim; drafts never affect live pages until published.|多言語対応前に公開された原文をそのまま保持しています。下書きは公開ページに影響せず、公開時のみ更新されます。'),
    data.legacyTitle&&h('strong','wrap',String(data.legacyTitle)),
    data.legacyBody&&h('pre','wrap',String(data.legacyBody)),
    canEdit&&btn('将历史原文复制到当前编辑语言|Copy legacy text into current editing language|現在の編集言語へ原文を複製',()=>{
     if(data.legacyTitle)editTitles[editLang]=String(data.legacyTitle)
     if(data.legacyBody)editBodies[editLang]=String(data.legacyBody)
     editRev++
     syncPageDirty()
     syncEditorInputs();renderPreview()
    },'outline')
   ):null

   const previewHost=div(),ignoredHint=hint(''),missingHint=hint('')
   const previewBtns:Record<PageLang,HTMLButtonElement>={
    zh:btn('简体中文',()=>{previewLang='zh';renderPreview()},'outline'),
    en:btn('English',()=>{previewLang='en';renderPreview()},'outline'),
    ja:btn('日本語',()=>{previewLang='ja';renderPreview()},'outline')
   }
   const renderPreview=()=>{
    for(const l of langs){
     previewBtns[l].className=previewLang===l?'primary':'outline'
     previewBtns[l].setAttribute('aria-pressed',String(previewLang===l))
    }
    const missing=langs.filter(l=>!editBodies[l].trim())
    missingHint.textContent=slug==='about'
     ?(missing.length
      ?t('关于页未填写自定义正文的语言将显示对应语言的内置关于文案（不以其他语言代替）；可使用 {site} 与 {contact} 纯文字占位，请勿写入下载项目或源代码链接，下方固定软件信息区由程序固定展示、不会被正文覆盖：|Languages without custom About text use the built-in About copy for that language (never substituted with another language). Plain-text {site} and {contact} placeholders are supported; do not add project/source download links (the fixed software info section cannot be overwritten): |本文未入力の言語は該当言語の組み込み概要文を使用します（他言語での代替はしません）。{site}・{contact} が使え、プロジェクト配布・ソース誘導は記載しないでください（固定ソフトウェア情報は上書き不可）：')+missing.map(l=>langLabels[l]).join(' / ')
      :t('三种语言均已填写关于正文（固定软件信息区与唯一 GitHub 项目链接仍由程序固定提供，不会被正文覆盖）。|All three languages have About text (fixed software info and the single GitHub project link remain enforced by the app).|3言語すべての概要本文が入力されています（固定ソフトウェア情報と公式 GitHub リンクは上書きされません）。'))
     :(missing.length
      ?t('当前未填写正文的语言将按回退顺序显示已有语言原文并标注提示：|Languages without custom text will fall back with a notice: |本文未入力の言語はフォールバック表示（言語注記付き）になります：')+missing.map(l=>langLabels[l]).join(' / ')
      :t('三种语言均已填写正文。|All three languages have text.|3言語すべての本文が入力されています。'))
    const hasDraftText=langs.some(l=>editTitles[l].trim()||editBodies[l].trim())
    const previewData:Data={
     ...data,
     published:hasDraftText||data.published===true,
     titles:hasDraftText?{...editTitles}:pubTitles,
     bodies:hasDraftText?{...editBodies}:pubBodies,
     ...(adoptBuiltinRev&&builtinUpdate?.currentBodies?{builtinBodies:builtinUpdate.currentBodies}:{})
    }
    const out=renderPublicSitePage(slug,previewData,previewLang,{isPreview:true})
    previewHost.replaceChildren(out.el)
    ignoredHint.textContent=out.ignoredCount>0
     ?t(`预览已按安全规则忽略 ${out.ignoredCount} 处原始 HTML、图片或不允许的链接。|Preview ignored ${out.ignoredCount} unsafe HTML, image, or disallowed link item(s).|安全規則により ${out.ignoredCount} 件の生HTML・画像・非許可リンクを除外しました。`)
     :''
   }

   if(!canEdit){
    renderPreview()
    return [statusRow,hint('仅超级管理员可编辑、保存草稿、安排定时生效或发布站点页面；以下为只读预览。|Only super admins can edit, draft, schedule, or publish site pages; read-only preview below.|サイトページの編集・下書き・発効予約・公開は最高管理者のみ可能です（読み取り専用プレビュー）。'),legacyBox,card(row(h('strong','',t('页面预览|Page preview|ページプレビュー')),previewBtns.zh,previewBtns.en,previewBtns.ja),previewHost),historyBox]
   }

   const titleInput=input('pageTitle','text')
   titleInput.dataset.pubFocus='title'
   const bodyInput=h('textarea')
   bodyInput.name='pageBody';bodyInput.rows=12
   const editBtns:Record<PageLang,HTMLButtonElement>={
    zh:btn('简体中文',()=>{editLang='zh';previewLang='zh';syncEditorInputs();renderPreview()},'outline'),
    en:btn('English',()=>{editLang='en';previewLang='en';syncEditorInputs();renderPreview()},'outline'),
    ja:btn('日本語',()=>{editLang='ja';previewLang='ja';syncEditorInputs();renderPreview()},'outline')
   }
   const syncEditorInputs=()=>{
    for(const l of langs){
     editBtns[l].className=editLang===l?'primary':'outline'
     editBtns[l].setAttribute('aria-pressed',String(editLang===l))
    }
    titleInput.value=editTitles[editLang]
    titleInput.placeholder=t(pages[slug])+' ('+langLabels[editLang]+')'
    bodyInput.value=editBodies[editLang]
   }
   const onTitleDraft=()=>{titleInput.removeAttribute('aria-invalid');editTitles[editLang]=titleInput.value;editRev++;syncPageDirty();renderPreview()}
   const onBodyDraft=()=>{bodyInput.removeAttribute('aria-invalid');editBodies[editLang]=bodyInput.value;editRev++;syncPageDirty();renderPreview()}
   titleInput.oninput=onTitleDraft
   titleInput.addEventListener('compositionend',onTitleDraft)
   bodyInput.oninput=onBodyDraft
   bodyInput.addEventListener('compositionend',onBodyDraft)

   const notifyCb=input('notify','checkbox',false)
   const publishModeSel=supportsSchedule?select('publishMode',{
    now:'立即发布生效|Publish immediately|今すぐ公開して発効',
    schedule:'安排定时生效（未来时间）|Schedule future effective time|将来の日時に発効予約'
   },'now'):null
   const effInput=supportsSchedule?input('effectiveAt','datetime-local',''):null
   if(effInput)effInput.oninput=()=>effInput.removeAttribute('aria-invalid')
   const effWrap=supportsSchedule&&effInput?field('定时生效时间（按本地时区选择，提交自动转 UTC，不预填日期）|Scheduled effective time (local time, converted to UTC; no prefilled date)|予約発効日時（ローカル時刻で指定・UTC自動変換・既定値なし）',effInput):null
   const syncTimingUI=()=>{
    if(!publishModeSel||!effWrap)return
    effWrap.hidden=publishModeSel.value!=='schedule'
    if(effWrap.hidden)effInput?.removeAttribute('aria-invalid')
    if(publishBtn)publishBtn.textContent=t(publishModeSel.value==='schedule'?'安排定时生效|Schedule release|発効を予約する':'发布|Publish|公開する')
   }
   const errBox=h('div','error formErrorTop');errBox.role='alert';errBox.hidden=true
   const showPubErr=(msg:string,badEl?:HTMLElement|null)=>{
    titleInput.removeAttribute('aria-invalid')
    bodyInput.removeAttribute('aria-invalid')
    effInput?.removeAttribute('aria-invalid')
    errBox.textContent=msg
    errBox.hidden=!msg
    if(msg)errBox.scrollIntoView({block:'nearest'})
    if(badEl&&badEl.isConnected){badEl.setAttribute('aria-invalid','true');badEl.focus({preventScroll:true})}
   }
   const collectPayload=():Data=>{
    const titlesOut:Data={},bodiesOut:Data={}
    for(const l of langs){
     if(editTitles[l].trim())titlesOut[l]=editTitles[l].trim()
     if(editBodies[l].trim())bodiesOut[l]=editBodies[l]
    }
    return {titles:titlesOut,bodies:bodiesOut}
   }
   const validatePageDraft=():boolean=>{
    for(const l of langs){
     const ttl=editTitles[l].trim()
     if(Array.from(ttl).length>120){
      if(editLang!==l){editLang=l;previewLang=l;syncEditorInputs();renderPreview()}
      showPubErr(`${langLabels[l]}：${t('页面标题不能超过 120 个字符。|Page title cannot exceed 120 characters.|タイトルは 120 文字以内で入力してください。')}`,titleInput)
      return false
     }
     const body=editBodies[l]
     if(body.trim()&&Array.from(body).length>5000){
      if(editLang!==l){editLang=l;previewLang=l;syncEditorInputs();renderPreview()}
      showPubErr(`${langLabels[l]}：${t('页面正文不能超过 5000 个字符。|Page body cannot exceed 5000 characters.|本文は 5000 文字以内で入力してください。')}`,bodyInput)
      return false
     }
    }
    return true
   }
   saveDraftBtn=btn('保存草稿（不公开）|Save draft (private)|下書き保存（非公開）',async()=>{
    if(mutating||reqSignal.aborted||signal?.aborted||seq!==showSeq)return
    showPubErr('')
    if(!validatePageDraft())return
    const sentRev=editRev
    const sentTitles:Record<PageLang,string>={...editTitles}
    const sentBodies:Record<PageLang,string>={...editBodies}
    setMutating(true)
    try{
     await api(path,'PATCH',collectPayload(),reqSignal)
     if(reqSignal.aborted||signal?.aborted||seq!==showSeq)return
     for(const l of langs){baseTitles[l]=sentTitles[l];baseBodies[l]=sentBodies[l]}
     if(computePageDirty()){
      syncPageDirty()
      toast(t('草稿已保存；保存期间的新改动或待审载入已保留为未保存内容（未被覆盖）。|Draft saved; newer edits or pending review changes made during save remain unsaved.|下書きを保存しました。保存中の追加編集や確認待ち内容は未保存として保持されています。'))
      return
     }
     setPageDirty(false)
     toast(t('草稿已保存（公开页面未变更）|Draft saved (public page unchanged)|下書きを保存しました（公開ページは未変更）'))
     show(activeSlug,'save-draft')
    }catch(e){
     if(reqSignal.aborted||signal?.aborted||seq!==showSeq||(e instanceof DOMException&&e.name==='AbortError'))return
     const extra=isUncertainResponse(e)?t('（当前未保存输入已保留且未自动重发；恢复网络后可先核实或再次点击保存草稿。）| (Unsaved input is preserved and nothing was re-sent automatically; verify or retry Save draft once back online.)|（未保存の入力は保持され自動再送は行っていません。接続回復後に確認するか再度下書き保存してください。）'):''
     showPubErr(message(e)+extra)
    }finally{
     setMutating(false)
    }
   },'outline')
   saveDraftBtn.dataset.pubFocus='save-draft'
   discardDraftBtn=srvDraft?btn('丢弃草稿|Discard draft|下書きを破棄',()=>{
    if(mutating||reqSignal.aborted||signal?.aborted||seq!==showSeq)return
    ask('丢弃草稿|Discard draft|下書きを破棄',t('仅删除未发布草稿，不影响当前已公开页面或已安排的定时版本。|Deletes the unpublished draft only; live and scheduled versions stay unchanged.|未公開の下書きのみ削除し、公開中・予約済みの版は変更しません。'),async()=>{
     if(mutating||reqSignal.aborted||signal?.aborted||seq!==showSeq)return
     const sentRev=editRev
     setMutating(true)
     try{
      await api(path+'/draft','DELETE',undefined,reqSignal)
      if(reqSignal.aborted||signal?.aborted||seq!==showSeq)return
      if(editRev!==sentRev){
       for(const l of langs){
        baseTitles[l]=String(pubTitles[l]||'')
        baseBodies[l]=String(pubBodies[l]||'')
       }
       if(computePageDirty()){
        discardDraftBtn?.remove()
        discardDraftBtn=null
        syncPageDirty()
        toast(t('已删除服务端草稿；操作期间的新输入已保留为未保存内容。|Server draft deleted; newer edits made during deletion remain unsaved.|サーバー上の下書きを削除しました。操作中の追加編集は未保存として保持されています。'))
        queueMicrotask(()=>{
         if(!reqSignal.aborted&&!signal?.aborted&&seq===showSeq&&!document.querySelector('dialog[open]')&&saveDraftBtn?.isConnected&&!saveDraftBtn.disabled&&(!document.activeElement||document.activeElement===document.body||!document.activeElement.isConnected)){
          saveDraftBtn.focus({preventScroll:true})
         }
        })
        return
       }
      }
      adoptBuiltinRev=''
      setPageDirty(false)
      toast(t(done))
      show(activeSlug,'save-draft')
     }catch(e){
      if(reqSignal.aborted||signal?.aborted||seq!==showSeq||(e instanceof DOMException&&e.name==='AbortError'))return
      throw e
     }finally{
      setMutating(false)
     }
    })
   },'outline'):null
   publishBtn=btn('发布|Publish|公開する',async()=>{
    if(mutating||reqSignal.aborted||signal?.aborted||seq!==showSeq)return
    showPubErr('')
    if(hasScheduled){
     showPubErr(t('当前已有待生效的计划版本，请先在上方取消定时生效后再发布或重新安排。|A scheduled version is already pending; cancel it above before publishing or rescheduling.|発効予定の版がすでにあります。上で取り消してから公開または再予約してください。'))
     return
    }
    if(!validatePageDraft())return
    const payload=collectPayload()
    if(!Object.keys(payload.titles).length){
     showPubErr(t('请至少为一种语言填写页面标题。|Enter a page title in at least one language.|少なくとも1つの言語でタイトルを入力してください。'),titleInput)
     return
    }
    let effectiveAt=''
    const isSchedule=Boolean(supportsSchedule&&publishModeSel?.value==='schedule')
    if(isSchedule){
     const raw=effInput?.value.trim()||''
     if(!raw){
      showPubErr(t('请选择晚于当前时间的定时生效日期与时间。|Choose a future effective date and time.|現在時刻より後の発効日時を選択してください。'),effInput)
      return
     }
     const parsed=new Date(raw)
     if(Number.isNaN(parsed.getTime())||parsed.getTime()<=Date.now()){
      showPubErr(t('定时生效时间必须晚于当前时间（如需立即生效请切换为「立即发布生效」）。|Scheduled time must be in the future (switch to Publish immediately for now).|予約発効日時は現在時刻より後を指定してください（即時公開は「今すぐ公開」を選択）。'),effInput)
      return
     }
     effectiveAt=parsed.toISOString()
    }
    const sentRev=editRev
    const sentAdoptRev=adoptBuiltinRev
    const sentTitles:Record<PageLang,string>={...editTitles}
    const sentBodies:Record<PageLang,string>={...editBodies}
    setMutating(true)
    try{
     const res=await api(path,'PUT',{...payload,version:Number(data.version||0),notify:notifyCb.checked,...(sentAdoptRev?{adoptBuiltinRevision:sentAdoptRev}:{}),...(effectiveAt?{effectiveAt}:{})},reqSignal)
     if(reqSignal.aborted||signal?.aborted||seq!==showSeq)return
     if(!effectiveAt&&notifyCb.checked&&state.user?.id)window.dispatchEvent(new CustomEvent('notificationschanged',{detail:{uid:state.user.id,sync:true}}))
     if(!effectiveAt&&res&&typeof res==='object'&&typeof res.version==='number')data.version=res.version
     for(const l of langs){baseTitles[l]=sentTitles[l];baseBodies[l]=sentBodies[l]}
     if(adoptBuiltinRev===sentAdoptRev){adoptBuiltinRev='';syncAdoptBanner()}
     if(computePageDirty()){
      if(sentAdoptRev){builtinCard?.remove();builtinCard=null;keepBtn=null}
      if(effectiveAt)hasScheduled=true
      syncPageDirty()
      toast(t(effectiveAt
       ?'定时生效版本已安排；提交期间的新改动已保留为未保存内容（未被覆盖）。|Scheduled release saved; newer edits made during submission were preserved as unsaved.|発効予約を登録しました。送信中の追加編集は未保存として保持されています。'
       :'页面已发布生效；提交期间的新改动已保留为未保存内容（未被覆盖）。|Page published; newer edits made during submission were preserved as unsaved.|ページを公開しました。送信中の追加編集は未保存として保持されています。'))
      return
     }
     setPageDirty(false)
     toast(t(effectiveAt?'定时生效版本已安排（到期前公开页仍显示现行版本）|Scheduled release saved (live page remains unchanged until effective time)|発効予約を登録しました（発効前は現行版が表示されます）':'页面已发布生效|Page published|ページを公開しました'))
     show(activeSlug,'publish')
    }catch(e){
     if(reqSignal.aborted||signal?.aborted||seq!==showSeq||(e instanceof DOMException&&e.name==='AbortError'))return
     const extra=isUncertainResponse(e)?t('（无法确认服务端是否已提交，当前未保存输入已保留且未自动重发；恢复网络后请先核实状态再决定是否重试。）| (Unable to confirm whether the server completed this request. Unsaved input is preserved and nothing was re-sent automatically; verify status once back online before retrying.)|（サーバー側で完了したか確認できません。未保存の入力は保持され自動再送は行っていません。接続回復後に状態を確認してから再試行してください。）'):''
     showPubErr(message(e)+extra)
    }finally{
     setMutating(false)
    }
   },'primary')
   publishBtn.dataset.pubFocus='publish'
   if(hasScheduled)publishBtn.disabled=true
   if(publishModeSel)publishModeSel.onchange=syncTimingUI
   syncTimingUI()

   syncEditorInputs()
   const adoptBanner=h('p','envNotice wrap')
   adoptBanner.hidden=true
   const syncAdoptBanner=()=>{
    if(!adoptBuiltinRev){
     adoptBanner.hidden=true
     adoptBanner.textContent=''
     return
    }
    adoptBanner.hidden=false
    adoptBanner.textContent=slug==='privacy'
     ?t('已将新版默认隐私正文载入下方实时预览（当前线上公开页面与运营者补充说明均未改动；仅在点击「发布」或「安排定时生效」后才会生成新版本并生效）。|Loaded the new standard privacy text into the live preview below (your live page and supplemental notes are unchanged until you click Publish or Schedule).|新しい標準プライバシー文面を下のプレビューへ反映しました（公開ページと補足説明は「公開」または「発効予約」まで変更されません）。')
     :t('已将新版默认正文载入编辑区（当前线上公开页面、定时版本与用户同意记录均未改动；请审阅并在下方预览后点击「发布」或「安排定时生效」）。|Loaded the new standard text into the editor (your live page, scheduled release, and user consent records are unchanged until you Publish or Schedule).|新しい標準文面を編集欄へ読み込みました（公開ページ・予約版・同意記録は「公開」または「発効予約」まで変更されません）。')
   }

   let builtinCard:HTMLElement|null=null
   if(builtinUpdate){
    const curRev=String(builtinUpdate.currentRevision||'')
    const diffMap=(builtinUpdate.diff&&typeof builtinUpdate.diff==='object'?builtinUpdate.diff:{}) as Data
    const curBuiltBodies=(builtinUpdate.currentBodies&&typeof builtinUpdate.currentBodies==='object'?builtinUpdate.currentBodies:{}) as Data
    let diffLang:PageLang=previewLang
    const diffHost=div()
    const diffLangBtns:Record<PageLang,HTMLButtonElement>={
     zh:btn('简体中文',()=>{diffLang='zh';renderDiff()},'outline'),
     en:btn('English',()=>{diffLang='en';renderDiff()},'outline'),
     ja:btn('日本語',()=>{diffLang='ja';renderDiff()},'outline')
    }
    const renderDiff=()=>{
     for(const l of langs){
      diffLangBtns[l].className=diffLang===l?'primary':'outline'
      diffLangBtns[l].setAttribute('aria-pressed',String(diffLang===l))
     }
     const entries:Data[]=Array.isArray(diffMap[diffLang])?diffMap[diffLang]:[]
     const changed=entries.some(e=>e.op==='add'||e.op==='remove')
     if(!entries.length||!changed){
      diffHost.replaceChildren(hint('该语言的默认正文与上一版本无差异。|No differences in the standard text for this language.|この言語の標準文面に差分はありません。'))
      return
     }
     const pre=h('div','legalDiffPre')
     pre.tabIndex=0
     pre.setAttribute('role','region')
     pre.setAttribute('aria-label',t('默认正文差异对比|Standard text diff|標準文面の差分'))
     for(const entry of entries){
      const op=String(entry.op||'equal')
      const prefix=op==='add'?'+ ':op==='remove'?'− ':'  '
      const cls='legalDiffLine '+(op==='add'?'legalDiffAdd':op==='remove'?'legalDiffDel':'legalDiffCtx')
      pre.append(h('div',cls,prefix+String(entry.line||'')))
     }
     diffHost.replaceChildren(pre)
    }
    renderDiff()
    let savedEditTitles:Record<PageLang,string>|null=null
    let savedEditBodies:Record<PageLang,string>|null=null
    const cancelAdoptBtn=btn('取消载入|Cancel adoption|読み込みを取消',()=>{
     adoptBuiltinRev=''
     if(slug==='terms'){
      if(savedEditTitles){
       for(const l of langs)editTitles[l]=savedEditTitles[l]
       savedEditTitles=null
      }
      if(savedEditBodies){
       for(const l of langs)editBodies[l]=savedEditBodies[l]
       savedEditBodies=null
      }
      syncEditorInputs()
     }
     editRev++
     syncPageDirty()
     cancelAdoptBtn.hidden=true
     syncAdoptBanner()
     renderPreview()
    },'outline')
    cancelAdoptBtn.hidden=true
    const adoptBtn=btn('使用新正文（载入审核，不直接发布）|Use new standard text (review before publishing)|新しい標準文面を使う（確認後に公開）',()=>{
     const applyAdoption=()=>{
      if(slug==='terms'){
       if(!savedEditTitles)savedEditTitles={...editTitles}
       if(!savedEditBodies)savedEditBodies={...editBodies}
       for(const l of langs){
        if(typeof curBuiltBodies[l]==='string'&&curBuiltBodies[l].trim()){
         editBodies[l]=String(curBuiltBodies[l])
         if(!editTitles[l].trim()){
          const parts=String(pages[slug]||slug).split('|')
          editTitles[l]=parts.length===3?parts[l==='en'?1:l==='ja'?2:0]:String(pages[slug]||slug)
         }
        }
       }
       syncEditorInputs()
      }
      adoptBuiltinRev=curRev
      editRev++
      syncPageDirty()
      cancelAdoptBtn.hidden=false
      syncAdoptBanner()
      renderPreview()
      toast(t('已载入新版默认正文供预览核对，线上已发布页面保持不变。|New standard text loaded for review; live published page is unchanged.|新しい標準文面を確認用に読み込みました。公開ページは未変更です。'))
     }
     const hasEdits=slug==='terms'&&langs.some(l=>editBodies[l].trim()!=='')
     if(hasEdits){
      ask('将新版默认正文载入编辑区|Load new standard text into editor|新しい標準文面を編集欄へ読み込む',
       t('此操作仅替换当前编辑框中的服务条款草稿供预览审阅，不会修改当前已公开页面、已安排定时版本或用户同意记录；如需保留现行自定义条款中的内容，请先复制备份。|This replaces only the unsaved editor text for review; it does not alter the live page, scheduled release, or user consent records. Copy any custom clauses you want to keep first.|編集欄の下書きのみ置き換えます。公開中の規約・予約版・同意記録は変更されません。必要な独自条項は事前に控えてください。'),
       applyAdoption)
     }else{
      applyAdoption()
     }
    },'primary')
    keepBtn=btn('保持现有正文|Keep current text|現在の文面を維持',()=>{
     if(mutating||reqSignal.aborted||signal?.aborted||seq!==showSeq)return
     ask(
      '保持现有正文|Keep current text|現在の文面を維持',
      t('确认保持当前已发布正文不变，并收起本次默认正文更新提示（不改动已发布页面、草稿、定时版本或用户同意记录；下次软件更新带来新的默认正文变化时会再次提示）。|Keep your published page verbatim and dismiss this update notice (no changes to live pages, drafts, scheduled releases, or consent records; you will be notified again only if a future update changes the standard text).|公開中の内容をそのまま維持し、この更新案内を閉じます（公開ページ・下書き・予約版・同意記録は変更されません）。'),
      async()=>{
       if(mutating||reqSignal.aborted||signal?.aborted||seq!==showSeq)return
       setMutating(true)
       try{
        await api(path+'/builtin-ack','POST',{revision:curRev,action:'keep'},reqSignal)
        if(reqSignal.aborted||signal?.aborted||seq!==showSeq)return
        if(adoptBuiltinRev===curRev){adoptBuiltinRev='';syncAdoptBanner()}
        if(computePageDirty()){
         builtinCard?.remove()
         builtinCard=null
         keepBtn=null
         syncPageDirty()
         toast(t('已确认保持现有正文（当前未保存编辑已保留）。|Kept current published text unchanged (unsaved edits preserved).|現在の公開文面を維持しました（未保存の編集は保持されています）。'))
         queueMicrotask(()=>{
          if(!reqSignal.aborted&&!signal?.aborted&&seq===showSeq&&!document.querySelector('dialog[open]')&&titleInput.isConnected&&(!document.activeElement||document.activeElement===document.body||!document.activeElement.isConnected)){
           titleInput.focus({preventScroll:true})
          }
         })
         return
        }
        toast(t('已确认保持现有正文，未改动任何已发布内容或用户记录。|Kept current published text unchanged.|現在の公開文面を維持しました。'))
        show(activeSlug,'title')
       }catch(e){
        if(reqSignal.aborted||signal?.aborted||seq!==showSeq||(e instanceof DOMException&&e.name==='AbortError'))return
        throw e
       }finally{
        setMutating(false)
       }
      }
     )
    },'outline')
    const noticeText=h('p','wrap',t('软件更新后，默认正文有了新版本。网站上已发布的内容没有改变，请查看差异后决定是否更新。|The latest software update includes new standard text. Your published pages haven’t changed. Review the differences, then decide whether to update.|ソフトウェアの更新で、標準の文面が新しくなりました。公開中の内容は変わっていません。違いを確認してから、更新するかどうかを決めてください。'))
    noticeText.role='status'
    builtinCard=card(
     row(
      h('strong','',t('有新的默认正文|New standard text available|新しい標準の文面があります')),
      h('span','stateTag warn',curRev)
     ),
     noticeText,
     h('div','row legalLangBar',h('small','muted',t('离线差异语言：|Offline diff language: |オフライン差分言語：')),diffLangBtns.zh,diffLangBtns.en,diffLangBtns.ja),
     diffHost,
     row(adoptBtn,keepBtn,cancelAdoptBtn)
    )
    builtinCard.classList.add('legalBuiltinCard')
   }

   renderPreview()
   if(focusKey){
    const want=focusKey
    const restorePubFocus=()=>{
     if(reqSignal.aborted||signal?.aborted||seq!==showSeq||!box.isConnected)return
     const openDlg=document.querySelector<HTMLDialogElement>('dialog[open]')
     if(openDlg){
      openDlg.addEventListener('close',()=>{queueMicrotask(restorePubFocus)},{once:true})
      return
     }
     const target=box.querySelector<HTMLElement>(`[data-pub-focus="${want}"]:not(:disabled)`)
      ||(want==='publish'?box.querySelector<HTMLElement>('[data-pub-focus="save-draft"]:not(:disabled)'):null)
      ||box.querySelector<HTMLElement>('[data-pub-focus]:not(:disabled),button:not(:disabled)')
      ||navBtns[activeSlug]
     if(target?.isConnected)target.focus({preventScroll:true})
    }
    queueMicrotask(restorePubFocus)
   }
   return [
    statusRow,
    builtinCard,
    scheduledCard,
    legacyBox,
    card(
     h('div','row legalLangBar',h('strong','',t('编辑语言|Editing language|編集言語')),editBtns.zh,editBtns.en,editBtns.ja),
     errBox,
     adoptBanner,
     hint('可只填写一种或多种语言；草稿仅管理员可见，点击「发布」或「安排定时生效」后才会生成不可修改的正式版本。隐私页的系统实时服务/期限披露与关于页的固定项目信息不可被正文覆盖。|Fill one or more languages. Drafts remain private until published or scheduled as an immutable version. System live disclosures on Privacy and fixed project info on About cannot be overwritten by custom text.|1言語から入力できます。下書きは公開または発効予約されるまで非公開です。プライバシーの自動開示と概要の固定プロジェクト情報は上書きできません。'),
     missingHint,
     field(labels.title,titleInput),
     field(labels.body,bodyInput),
     publishModeSel?field('生效方式|Effective timing|発効タイミング',publishModeSel):null,
     effWrap,
     field('生效时发送站内通知给全部用户（不强制重新同意，也不锁定账号）|Notify all users in-app when effective (no forced re-consent or account lock)|発効時に全ユーザーへサイト内通知を送る（強制再同意・停止なし）',notifyCb),
     scheduledHint,
     row(saveDraftBtn,discardDraftBtn,publishBtn)
    ),
    card(
     h('div','row legalLangBar',h('strong','',t('实时预览（不改变界面语言）|Live preview (does not change UI language)|リアルタイムプレビュー（UI言語は維持）')),previewBtns.zh,previewBtns.en,previewBtns.ja),
     ignoredHint,
     previewHost
    ),
    historyBox
   ]
  },reqSignal)
 }
 for(const k of Object.keys(pages)){
  navBtns[k]=btn(pages[k],()=>{
   if(k===activeSlug)return
   if(!confirmLeaveIfUnsaved())return
   show(k)
  },'outline')
  nav.append(navBtns[k])
 }
 show('about')
 return card(nav,box)
}
const settingSectionNames:Data={auth:adminPages.auth,storage:adminPages.storage,links:adminPages.links,media:adminPages.media,backup:'灾备|Recovery|災害復旧',site:adminPages.site,performance:adminPages.performance,providers:adminPages.providers,smtp:adminPages.smtp,access:adminPages.access,captcha:adminPages.captcha,audit:adminPages.audit}
function formatSettingDiffVal(key:string,val:unknown,present:boolean){
 if(!present)return t('未设置（不存在）|Not set (absent)|未設定（キーなし）')
 if(val===null||val===undefined)return '—'
 if(typeof val==='boolean')return t(val?'是（开启）|Yes (enabled)|はい（有効）':'否（关闭）|No (disabled)|いいえ（無効）')
 if(typeof val==='number'&&key==='bytesPerSecond'){
  return val===0?t('不限（0 B/s）|Unlimited (0 B/s)|無制限（0 B/s）'):`${formatDecimalSize(val)}/s（${val.toLocaleString()} ${t('字节/秒|B/s|バイト/秒')}）`
 }
 if(typeof val==='number'&&key==='monthlyBytes'){
  return val===0?t('不限（0 B）|Unlimited (0 B)|無制限（0 B）'):`${formatDecimalSize(val)}（${val.toLocaleString()} ${t('字节|bytes|バイト')}）`
 }
 if(typeof val==='number'&&(key==='bundleMaxBytes'||key==='thumbnailCacheBytes'||key==='officeCacheBytes'||key==='hlsCacheBytes'||key==='tmpCacheBytes')){
  return `${formatDecimalSize(val)}（${val.toLocaleString()} ${t('字节|bytes|バイト')}）`
 }
 if(typeof val==='number'&&/^(defaultQuota|cacheBytes|officeMaxBytes)$/.test(key)){
  return `${size(val)}（${val.toLocaleString()} ${t('字节|bytes|バイト')}）`
 }
 if(key==='refererWhitelist'&&Array.isArray(val)){
  return val.length?val.map(String).join('\n'):t('（空，不限制）|(empty, unrestricted)|（空・制限なし）')
 }
 if(typeof val==='object')return JSON.stringify(val,null,2)
 return String(val)===''?t('（空）|(empty)|（空）'):String(val)
}
function renderDiffEntries(diffs:Data[],beforeLabel:string,afterLabel:string){
 const ul=h('ul','diffList')
 ul.setAttribute('aria-label',t('配置前后差异列表|Settings before and after diff list|設定の前後差分一覧'))
 for(const d of diffs){
  const k=String(d.key||'')
  const keyName=t(policies[k]||labels[k]||k)
  const beforeStr=formatSettingDiffVal(k,d.before,d.hasBefore!==false)
  const afterStr=formatSettingDiffVal(k,d.after,d.hasAfter!==false)
  ul.append(h('li','diffRow stack',
   h('strong','wrap',`${keyName} (${k})`),
   h('div','diffBefore wrap',`− ${t(beforeLabel)}：${beforeStr}`),
   h('div','diffAfter wrap',`+ ${t(afterLabel)}：${afterStr}`)
  ))
 }
 return ul
}
function reviewHistoryRestore(
 historyId:string,
 onRestored:(targetId:string)=>unknown,
 opener?:HTMLElement|null,
 opts?:{signal?:AbortSignal; onFallbackFocus?:(targetId:string)=>void; onClose?:(d:HTMLDialogElement)=>void}
){
 const area=div()
 const d=modal('查看设置差异与还原|Review settings diff & restore|設定差分の確認と復元',area)
 d.dataset.customFocus='1'
 const parentSignal=opts?.signal
 let closed=false
 let submitting=false
 let previewGen=0
 let previewCtrl:AbortController|null=null
 let refreshTriggered=false
 const optPosInt=(n:unknown):number|null=>typeof n==='number'&&Number.isSafeInteger(n)&&n>=1?n:null
 const optNonNegInt=(n:unknown):number|null=>typeof n==='number'&&Number.isSafeInteger(n)&&n>=0?n:null
 const focusDialogAction=(preferred?:HTMLElement|null)=>{
  if(closed||parentSignal?.aborted||!d.open)return
  const openDialogs=document.querySelectorAll('dialog[open]')
  if(openDialogs[openDialogs.length-1]!==d)return
  const act=document.activeElement
  if(act&&act!==document.body&&act.isConnected&&act!==d&&!area.contains(act))return
  const target=(preferred&&preferred.isConnected&&!(preferred as HTMLButtonElement).disabled?preferred:null)
   ||area.querySelector<HTMLElement>('button:not(:disabled),a[href],input:not(:disabled),select:not(:disabled),textarea:not(:disabled)')
   ||d.querySelector<HTMLElement>('button:not(:disabled)')
  target?.focus({preventScroll:true})
 }
 const onParentAbort=()=>{
  closed=true
  previewGen++
  previewCtrl?.abort()
  previewCtrl=null
  if(d.open)d.close()
 }
 parentSignal?.addEventListener('abort',onParentAbort,{once:true})
 d.addEventListener('close',()=>{
  closed=true
  previewGen++
  previewCtrl?.abort()
  previewCtrl=null
  parentSignal?.removeEventListener('abort',onParentAbort)
  opts?.onClose?.(d)
  if(parentSignal?.aborted||document.querySelector('dialog[open]'))return
  if(refreshTriggered)return
  if(opener?.isConnected&&!(opener as HTMLButtonElement).disabled){
   opener.focus({preventScroll:true})
   return
  }
  opts?.onFallbackFocus?.(historyId)
 },{once:true})

 const loadPreview=async(focusAfter=false)=>{
  if(closed||parentSignal?.aborted||submitting||!d.open)return
  const myGen=++previewGen
  previewCtrl?.abort()
  const ctrl=new AbortController()
  previewCtrl=ctrl
  area.replaceChildren(h('div','loading',t('加载中…|Loading…|読み込み中…')))
  try{
   const raw=await api('/admin/history/'+id(historyId),'GET',undefined,ctrl.signal)
   if(closed||parentSignal?.aborted||ctrl.signal.aborted||myGen!==previewGen||!d.open)return
   const p=raw&&typeof raw==='object'&&!Array.isArray(raw)?raw as Data:null
   const pId=p?String(p.id||''):''
   const sec=p?String(p.section||'').trim():''
   const curVer=p?optPosInt(p.currentVersion):null
   const histVer=p?optPosInt(p.version):null
   const hasRestoreDiff=Boolean(p&&Array.isArray(p.restoreDiff))
   const validFlag=p?.valid===true
   const invalidFlag=p?.valid===false
   if(!p||pId!==historyId||!sec||curVer===null||histVer===null||!hasRestoreDiff||(!validFlag&&!invalidFlag)){
    throw Error(t('历史差异预览返回不完整或与目标记录不一致，已阻止还原；请点击「重试」重新核对。|History diff preview response is incomplete or does not match the selected entry; restore is blocked. Click Retry to verify again.|履歴差分プレビューの応答が不完全または対象記録と一致しないため復元を中止しました。「再試行」で再確認してください。'))
   }
   const secName=t(settingSectionNames[sec]||sec)
   const restoreDiff:Data[]=p.restoreDiff as Data[]
   const changeDiff:Data[]=Array.isArray(p.changeDiff)?p.changeDiff:[]
   const preservedKeys:string[]=Array.isArray(p.preservedKeys)?p.preservedKeys.map(String):[]
   const omittedSensitive=optNonNegInt(p.omittedSensitive)??0
   const valid=validFlag
   const afterKnown=p.afterKnown===true
   const canConfirm=valid&&restoreDiff.length>0

   const kids:Child[]=[
    row(
     h('strong','wrap',`${secName}（${sec}）`),
     h('span','stateTag poolTag',`#${pId} · v${histVer} → ${t('当前|Current|現在')} v${curVer}`),
     h('span','end muted',date(String(p.createdAt||'')))
    ),
    hint(`${t(labels.actor)}：${String(p.actorName||p.actor||t('未知|Unknown|不明'))} · ${t(labels.ip)}：${String(p.ip||t('未知|Unknown|不明'))}`)
   ]
   if(omittedSensitive>0){
    kids.push(h('p','envNotice wrap',`${t('已跳过并隐藏敏感字段|Sensitive keys omitted & protected|機密項目を除外・保護しました')}：${omittedSensitive}（${t('接口与页面绝不输出敏感值，还原时也不会以占位符覆盖真实值。|Values are never exposed and real server values are never overwritten with placeholders.|値は公開されず、復元時もプレースホルダで上書きされません。')}）`))
   }
   if(afterKnown){
    kids.push(card(
     h('strong','',t('当时保存产生的变更（历史前值 → 当时变更后）|Changes made by that historical save (before → after)|当時の変更内容（変更前 → 変更後）')),
     changeDiff.length
      ?renderDiffEntries(changeDiff,'历史前值|Before|変更前','当时变更后|After|変更後')
      :hint('该次保存前后非敏感字段无差异。|No non-sensitive field differences recorded for that save.|この保存での非機密項目の差分はありません。')
    ))
   }else{
    kids.push(h('p','envNotice wrap',t('该旧历史记录缺少当时「变更后」快照，仅保存了当时的配置快照（v'+histVer+'）；系统不伪造当时变更前/后对比，下方按该历史快照与当前生效配置直接比对拟还原差异。|This legacy record lacks an after-save snapshot and stores the snapshot at v'+histVer+' only. No synthetic before/after diff is fabricated; the restore diff below compares it directly against live settings.|この旧履歴には変更後スナップショットがなく v'+histVer+' 時点の値のみ保持しています。差分は捏造せず、現在の設定との復元差分のみ比較します。')))
   }
   kids.push(card(
    h('strong','',t('拟还原实际差异（当前生效配置 → 还原后配置）|Proposed restore diff (current live → proposed)|復元による実際の差分（現在の設定 → 復元後）')),
    restoreDiff.length
     ?renderDiffEntries(restoreDiff,'当前生效|Current live|現在','拟还原为|Proposed|復元後')
     :hint('该历史快照中的所有可还原字段与当前生效配置完全一致，无需重复还原。|All restorable fields in this snapshot already match the current live settings.|このスナップショットの復元対象項目は現在の設定とすべて一致しています。'),
    preservedKeys.length
     ?h('p','envNotice wrap',`${t('以下新增设置项不存在于该旧快照中，还原时将保留当前值，不会被旧快照覆盖清空|Newer keys absent from this older snapshot will be preserved untouched during restore|この旧スナップショットに存在しない新しい設定項目は、復元時も現在値が保持されます')}：${preservedKeys.map(k=>`${t(policies[k]||labels[k]||k)} (${k})`).join('、')}`)
     :null
   ))
   if(!valid){
    const alertBox=h('p','error snapAlert wrap',`${t('当前校验未通过，无法还原此历史快照：|Current validation rejected this snapshot; restore is blocked: |現行バリデーションに適合しないため復元できません：')}${String(p.validationError||t('配置不符合现行规则|Invalid under current rules|現行ルールに適合しません'))}`)
    alertBox.setAttribute('role','alert')
    kids.push(alertBox)
   }
   const errBox=h('div','error');errBox.role='alert'
   const uncertainBox=h('div','envNotice row wrap')
   uncertainBox.setAttribute('role','alert')
   uncertainBox.hidden=true
   let uncertainOutcome=false
   const refreshDiffBtn:HTMLButtonElement=btn('刷新差异|Refresh diff|差分を再取得',()=>void loadPreview(true),'outline')
   const cancelBtn:HTMLButtonElement=btn('取消|Cancel|キャンセル',()=>d.close(),'outline')
   let confirmBtn!:HTMLButtonElement
   const runConfirm=async()=>{
    if(submitting||uncertainOutcome||closed||parentSignal?.aborted||myGen!==previewGen||!d.open||!canConfirm)return
    submitting=true
    confirmBtn.disabled=true
    confirmBtn.setAttribute('aria-disabled','true')
    refreshDiffBtn.disabled=true
    errBox.textContent=''
    uncertainBox.hidden=true
    uncertainBox.replaceChildren()
    const markUncertain=(msg:string)=>{
     uncertainOutcome=true
     submitting=false
     confirmBtn.disabled=true
     confirmBtn.setAttribute('aria-disabled','true')
     refreshDiffBtn.disabled=false
     uncertainBox.replaceChildren(h('span','stateTag unknown poolTag',t('结果未知|Result unknown|結果不明')),h('span','wrap',msg))
     uncertainBox.hidden=false
     toast(msg,true)
     if(!parentSignal?.aborted)void onRestored(historyId)
     focusDialogAction(refreshDiffBtn)
    }
    try{
     const rawRes=await api('/admin/history/'+id(historyId)+'/restore','POST',{expectedVersion:curVer})
     if(parentSignal?.aborted)return
     const res=rawRes&&typeof rawRes==='object'&&!Array.isArray(rawRes)?rawRes as Data:null
     const nextVer=res?optPosInt(res.version):null
     const resSec=res?String(res.section||'').trim():''
     if(!res||nextVer===null||resSec!==sec){
      if(!closed&&d.open){
       markUncertain(t('已收到还原响应，但返回结果不完整，无法确认是否已生效；已暂停重复提交，请点击「刷新差异」或查看设置历史核实。|Restore response returned without complete confirmation fields; unable to verify whether it took effect. Resubmission is paused—click Refresh diff or check settings history.|復元応答の確認情報が不完全なため適用完了を確認できません。再送信を一時停止しました。「差分を再取得」または設定履歴で確認してください。'))
      }else{
       toast(t('已收到还原响应，但返回结果不完整，请刷新设置历史核实。|Restore response was incomplete; refresh settings history to verify.|復元応答が不完全でした。設定履歴を更新して確認してください。'),true)
       void onRestored(historyId)
      }
      return
     }
     submitting=false
     refreshTriggered=true
     if(d.open)d.close()
     const changedCnt=Array.isArray(res.changedKeys)?res.changedKeys.length:restoreDiff.length
     toast(`${t('设置已还原并生效（已写入新历史与审计）|Settings restored and applied (new history & audit written)|設定を復元・適用しました（新履歴・監査記録済み）')} · ${secName} (${changedCnt})`)
     await onRestored(historyId)
    }catch(e){
     submitting=false
     if(parentSignal?.aborted)return
     if(isUncertainResponse(e)){
      if(!closed&&d.open){
       markUncertain(t('未收到服务器完整响应，无法确认该次设置还原是否已生效；已暂停重复提交，请点击「刷新差异」或查看设置历史核实，切勿盲目重复还原。|Did not receive a complete server response, so it is uncertain whether the restore took effect. Resubmission is paused—click Refresh diff or check settings history before retrying.|サーバーから完全な応答を受信できなかったため復元が適用されたか確認できません。再送信を一時停止しました。「差分を再取得」または設定履歴で確認してください。'))
      }else{
       toast(t('未收到服务器完整响应，无法确认先前设置还原是否已生效，请刷新设置历史核实。|Did not receive a complete server response for the restore; refresh settings history to verify.|復元の完全な応答を受信できなかったため、設定履歴を更新して反映状況を確認してください。'),true)
       void onRestored(historyId)
      }
      return
     }
     if(closed||myGen!==previewGen||!d.open)return
     refreshDiffBtn.disabled=false
     if(e instanceof ApiError&&e.code==='reauth'){
      confirmBtn.disabled=false
      confirmBtn.removeAttribute('aria-disabled')
      errBox.textContent=t('还原设置需要 10 分钟内近期身份验证，请在弹出窗口完成验证后再点击「确认还原」。|Restoring settings requires recent authentication (10-minute window). Verify in the dialog, then click Confirm restore again.|復元には10分以内の本人確認が必要です。表示された画面で確認後に再度確定してください。')
      focusDialogAction(confirmBtn)
      return
     }
     if(e instanceof ApiError&&e.status===409){
      toast(t('当前设置已被其他操作修改，已重新加载最新差异，请核对后再决定是否还原。|Live settings changed concurrently; reloaded the latest diff for review.|別の操作で設定が更新されました。最新差分を再読み込みしました。'),true)
      void loadPreview(true)
      return
     }
     confirmBtn.disabled=!canConfirm
     if(!canConfirm)confirmBtn.setAttribute('aria-disabled','true')
     else confirmBtn.removeAttribute('aria-disabled')
     errBox.textContent=message(e)
     focusDialogAction(confirmBtn)
    }finally{
     submitting=false
    }
   }
   confirmBtn=btn('确认还原到该历史快照|Confirm restore to this snapshot|このスナップショットへ復元を確定',()=>{void runConfirm()},'danger')
   confirmBtn.setAttribute('aria-label',`${t('确认还原到该历史快照|Confirm restore to this snapshot|このスナップショットへ復元を確定')} · ${secName} v${histVer} → v${curVer}`)
   if(!canConfirm){
    confirmBtn.disabled=true
    confirmBtn.setAttribute('aria-disabled','true')
   }
   kids.push(
    hint('还原本身会生成一条新的设置历史并写入审计日志（要求近期身份验证并校验当前版本号，绝不绕过现行校验）。|Restoring creates a new settings history entry and audit record (requires recent authentication, enforces live version check, and runs current validation).|復元自体も新しい設定履歴と監査ログに記録されます（本人確認・バージョン競合検証・現行バリデーション必須）。'),
    errBox,
    uncertainBox,
    row(confirmBtn,refreshDiffBtn,cancelBtn)
   )
   area.replaceChildren(...kids.filter((k):k is Node|string=>!!k))
   if(focusAfter)focusDialogAction(canConfirm?confirmBtn:refreshDiffBtn)
  }catch(e){
   if(closed||parentSignal?.aborted||ctrl.signal.aborted||myGen!==previewGen||!d.open)return
   const errEl=h('div','error',message(e))
   errEl.setAttribute('role','alert')
   const retryBtn=btn(retry,()=>void loadPreview(true),'outline')
   const closeBtn=btn(closeText,()=>d.close(),'outline')
   area.replaceChildren(errEl,row(retryBtn,closeBtn))
   if(focusAfter)focusDialogAction(retryBtn)
  }finally{
   if(previewCtrl===ctrl)previewCtrl=null
  }
 }
 void loadPreview(false)
 return {dialog:d,isSubmitting:()=>submitting}
}
function historyPanel(signal?:AbortSignal){
 const box=div(),table=div(),pager=row(),summary=hint('')
 summary.setAttribute('role','status')
 summary.setAttribute('aria-live','polite')
 let sectionFilter='',items:Data[]=[],hasMore=false,nextBefore='',reqSeq=0,loadingMore=false,disposed=false
 let reqCtrl:AbortController|null=null
 let activeReview:{dialog:HTMLDialogElement;isSubmitting:()=>boolean}|null=null
 let pendingFocusHistoryId=''
 signal?.addEventListener('abort',()=>{disposed=true;reqSeq++;reqCtrl?.abort();reqCtrl=null;if(activeReview?.dialog.open)activeReview.dialog.close();activeReview=null},{once:true})

 const secSel=select('section',{'':'全部设置项|All sections|すべての項目',...settingSectionNames},'')
 secSel.setAttribute('aria-label',t('按设置项筛选|Filter by section|設定項目で絞り込み'))
 const clearSecBtn=btn('清空筛选|Reset filter|条件をクリア',()=>{
  sectionFilter='';secSel.value='';clearSecBtn.hidden=true;nextBefore='';hasMore=false
  void loadPage(false)
  secSel.focus({preventScroll:true})
 },'outline')
 clearSecBtn.hidden=true
 secSel.onchange=()=>{sectionFilter=secSel.value;clearSecBtn.hidden=!sectionFilter;nextBefore='';hasMore=false;void loadPage(false)}

 const refreshHistBtn=btn('刷新|Refresh|更新',()=>{nextBefore='';hasMore=false;void loadPage(false)},'outline')
 const moreBtn=btn('加载更多|Load more|さらに読み込む',()=>void loadPage(true),'outline')
 moreBtn.hidden=true
 pager.append(moreBtn)
 const focusHistoryTarget=(targetId?:string)=>{
  if(disposed||document.querySelector('dialog[open]'))return
  let matched:HTMLElement|null=null
  if(targetId){
   for(const b of table.querySelectorAll<HTMLElement>('[data-history-id]')){
    if(b.dataset.historyId===targetId&&!(b as HTMLButtonElement).disabled){matched=b;break}
   }
  }
  const target=matched||table.querySelector<HTMLElement>('button:not(:disabled)')||refreshHistBtn||secSel
  target?.focus({preventScroll:true})
 }

 const render=(restoreFocus=false,appendFocusStart:number|null=null)=>{
  const activeEl=document.activeElement
  const hadFocusInTable=table.contains(activeEl)
  const focusFree=!activeEl||activeEl===document.body||!activeEl.isConnected
  const canFocus=restoreFocus&&(focusFree||hadFocusInTable)
  const wantFocusId=pendingFocusHistoryId
  pendingFocusHistoryId=''
  clearSecBtn.hidden=!sectionFilter
  const secSuffix=sectionFilter?` · ${t(settingSectionNames[sectionFilter]||sectionFilter)}`:''
  summary.textContent=t('已加载设置历史|Loaded settings history|読み込み済み設定履歴')+' · '+items.length+(hasMore?'+':'')+secSuffix
  moreBtn.hidden=!hasMore
  moreBtn.disabled=loadingMore
  table.replaceChildren(...(items.length?items.map(r=>{
   const hid=String(r.id)
   const sec=String(r.section||'')
   const secLabel=t(settingSectionNames[sec]||sec)
   const verNum=Number(r.version||0)
   const whenText=date(String(r.createdAt||''))
   const keys:string[]=Array.isArray(r.changedKeys)?r.changedKeys.map(String):[]
   const changeHint=r.hasAfter
    ?(keys.length
      ?`${t('记录变更字段|Changed keys|変更項目')}：${keys.map(k=>t(policies[k]||labels[k]||k)).join('、')}`
      :t('非敏感字段无变化|No non-sensitive field changes|非機密項目の変更なし'))
    :t('旧记录无变更后快照（打开差异页可与当前生效值直接对比，不伪造前值）|Legacy entry without after-snapshot (open diff to compare against live settings; no synthetic before/after fabricated)|旧記録（変更後スナップショットなし。差分画面で現在値と比較できます）')
   const reviewBtn:HTMLButtonElement=btn('查看差异与还原|Review diff & restore|差分確認と復元',()=>{
    if(disposed)return
    if(activeReview?.dialog.open){
     if(activeReview.isSubmitting())return
     activeReview.dialog.close()
    }
    const handle=reviewHistoryRestore(
     hid,
     targetId=>{
      if(disposed)return
      pendingFocusHistoryId=targetId
      return loadPage(false)
     },
     reviewBtn,
     {
      signal,
      onFallbackFocus:targetId=>focusHistoryTarget(targetId),
      onClose:dlg=>{if(activeReview?.dialog===dlg)activeReview=null}
     }
    )
    activeReview=handle
   },'outline')
   reviewBtn.dataset.historyId=hid
   reviewBtn.setAttribute('aria-label',`${t('查看差异与还原|Review diff & restore|差分確認と復元')} · ${secLabel} v${verNum} · ${whenText}`)
   return card(
    row(
     h('strong','wrap',`${secLabel} (${sec})`),
     h('span','stateTag poolTag',`v${verNum}`),
     h('span','end muted',whenText)
    ),
    hint(`${t(labels.actor)}：${String(r.actorName||r.actor||t('未知|Unknown|不明'))} · ${t(labels.ip)}：${String(r.ip||t('未知|Unknown|不明'))}`),
    hint(changeHint),
    row(reviewBtn)
   )
  }):[card(hint(sectionFilter?'该设置项暂无历史记录。|No history entries for this section yet.|この設定項目の履歴はまだありません。':empty))]))
  if(!document.querySelector('dialog[open]')){
   if(wantFocusId&&(focusFree||hadFocusInTable)){
    focusHistoryTarget(wantFocusId)
   }else if(appendFocusStart!==null&&(focusFree||activeEl===moreBtn)){
    const nextCard=table.children[appendFocusStart] as HTMLElement|undefined
    ;(nextCard?.querySelector<HTMLElement>('button:not(:disabled)')||(!moreBtn.hidden&&!moreBtn.disabled?moreBtn:null)||refreshHistBtn||secSel).focus({preventScroll:true})
   }else if(hadFocusInTable||canFocus){
    ;(table.querySelector<HTMLElement>('button:not(:disabled)')||secSel).focus({preventScroll:true})
   }
  }
 }

 const loadPage=async(append:boolean,fromRetry=false)=>{
  if(disposed||(append&&(loadingMore||!hasMore||!nextBefore)))return
  const seq=++reqSeq
  reqCtrl?.abort()
  const ctrl=new AbortController()
  reqCtrl=ctrl
  const hadFocusOnMore=append&&document.activeElement===moreBtn
  if(append){loadingMore=true;moreBtn.disabled=true}
  else{
   items=[];nextBefore='';hasMore=false;loadingMore=false
   moreBtn.hidden=true;moreBtn.disabled=false
   summary.textContent=''
   table.replaceChildren(h('div','loading',t('加载中…|Loading…|読み込み中…')))
  }
  try{
   const params:Record<string,string>={limit:'30'}
   if(sectionFilter)params.section=sectionFilter
   if(append)params.before=nextBefore
   const res=await api('/admin/history'+query(params),'GET',undefined,ctrl.signal)
   if(disposed||ctrl.signal.aborted||seq!==reqSeq)return
   const prevLen=append?items.length:0
   const rows:Data[]=Array.isArray(res.items)?res.items:[]
   items=append?[...items,...rows]:rows
   hasMore=res.hasMore===true
   nextBefore=hasMore?String(res.nextBefore||''):''
   loadingMore=false
   render(fromRetry,hadFocusOnMore?prevLen:null)
  }catch(e){
   if(disposed||ctrl.signal.aborted||seq!==reqSeq)return
   loadingMore=false
   moreBtn.disabled=false
   if(!append){
    const hadPendingFocus=Boolean(pendingFocusHistoryId)
    pendingFocusHistoryId=''
    moreBtn.hidden=true
    const errEl=h('div','error',message(e))
    errEl.setAttribute('role','alert')
    const retryBtn=btn(retry,()=>void loadPage(false,true),'outline')
    table.replaceChildren(errEl,retryBtn)
    if((fromRetry||hadPendingFocus)&&!document.querySelector('dialog[open]')&&(!document.activeElement||document.activeElement===document.body||!document.activeElement.isConnected||table.contains(document.activeElement))){
     retryBtn.focus({preventScroll:true})
    }
   }else{
    fail(e)
    if(hadFocusOnMore&&!moreBtn.hidden&&!moreBtn.disabled&&moreBtn.isConnected&&!document.querySelector('dialog[open]')&&(!document.activeElement||document.activeElement===document.body||!document.activeElement.isConnected)){
     moreBtn.focus({preventScroll:true})
    }
   }
  }finally{
   if(reqCtrl===ctrl)reqCtrl=null
  }
 }

 box.append(
  card(
   hint('设置历史已取消盲还原：点击「查看差异与还原」核对历史快照、当前生效配置与拟还原差异（含保留的新增字段与现行校验结果）后再确认提交。敏感凭据不会出现在接口或页面中，也不会被脱敏占位符覆盖。|Blind restore is disabled: open Review diff & restore to inspect historical values, current live settings, preserved newer keys, and validation status before confirming. Sensitive secrets are never exposed or overwritten with placeholders.|盲目的な復元を廃止しました。「差分確認と復元」で履歴・現在値・復元差分とバリデーションを確認してから確定してください。機密情報は表示もプレースホルダ上書きもされません。'),
   row(secSel,clearSecBtn,refreshHistBtn),
   summary
  ),
  table,
  pager
 )
 void loadPage(false)
 return box
}
export function admin(key:string,signal?:AbortSignal){
 if(key!=='pools')pendingPoolFocus=null
 if(pendingSectionFocus&&pendingSectionFocus!==key)pendingSectionFocus=null
 const main=div()
 if(key==='access'&&!root())return lazyMount(async ()=>(await lazyChunk(()=>import('./access'))).accessOverview(signal),signal)
 if(!root()&&!['dashboard','users','invites','links','media','site','audit','jobs','pages'].includes(key))return hint('需要超级管理员权限|Super admin required|最高管理者権限が必要です')
 let refreshView:()=>unknown=state.refresh
 const topRefreshBtn=btn('刷新|Refresh|更新',()=>{if(refreshView===state.refresh&&!confirmLeaveIfUnsaved())return;return refreshView()})
 main.append(row(topRefreshBtn,btn('重新验证|Verify identity|再認証',()=>{void lazyChunk(()=>import('./personal')).then(m=>m.reauth()).catch(fail)})))
 if(key==='dashboard'){
 main.append(row(...['users','jobs','audit',...(root()?['storage']:[])].map(k=>k==='jobs'?btn(adminPages[k],()=>goAdminJobs(),'outline'):link(adminPages[k],'admin/'+k,'outline'))))
 }
 if(key==='dashboard'||key==='performance'){
 const alerts=div(),stats=h('div','metrics'),hwHost=div()
 const dashLive=h('span','srOnly')
 dashLive.setAttribute('role','status')
 dashLive.setAttribute('aria-live','polite')
 dashLive.setAttribute('aria-atomic','true')
 let hwCtrl:AbortController|null=null
 let dashCtrl:AbortController|null=null
 let setupSyncCtrl:AbortController|null=null
 let dashSeq=0,setupSyncSeq=0,dashAnnounceSeq=0,dashLoaded=false,lastAlertsSig=''
 const stopSetupSync=()=>{setupSyncSeq++;setupSyncCtrl?.abort();setupSyncCtrl=null}
 const announceDash=(msg:string)=>{
  if(!msg||signal?.aborted||!main.isConnected)return
  const s=++dashAnnounceSeq
  dashLive.textContent=''
  window.setTimeout(()=>{if(!signal?.aborted&&s===dashAnnounceSeq&&main.isConnected)dashLive.textContent=msg},50)
 }
 const dismissAlertCard=(removedEl:HTMLElement)=>{
  const hadFocus=removedEl.contains(document.activeElement)
  removedEl.remove()
  if(hadFocus&&!signal?.aborted&&!document.querySelector('dialog[open]')){
   ;(alerts.querySelector<HTMLElement>('button:not(:disabled)')||topRefreshBtn).focus({preventScroll:true})
  }
 }
 signal?.addEventListener('abort',()=>{dashSeq++;dashAnnounceSeq++;dashCtrl?.abort();dashCtrl=null;stopSetupSync();hwCtrl?.abort();hwCtrl=null},{once:true})
 if(key==='dashboard')main.append(dashLive,alerts)
 main.append(stats)
 if(key==='performance')main.append(hwHost)
 const optDashInt=(v:unknown):number|null=>finiteNonNeg(v)?v:null
 const fmtDashInt=(v:number|null)=>v===null?t(unknownCap):String(v)
 const formatQueueWait=(sec:number|null,allowZero=false)=>{
  if(sec===null||!Number.isFinite(sec)||sec<0||(!allowZero&&sec===0))return '—'
  const s=Math.floor(sec)
  if(s<60)return lang()==='en'?`${s}s`:lang()==='ja'?`${s}秒`:`${s} 秒`
  const mins=Math.floor(s/60)
  if(mins<60)return lang()==='en'?`${mins} min`:lang()==='ja'?`${mins}分`:`${mins} 分钟`
  const hrs=Math.floor(mins/60),rem=mins%60
  return lang()==='en'?`${hrs}h ${rem}m`:lang()==='ja'?`${hrs}時間${rem}分`:`${hrs} 小时 ${rem} 分钟`
 }
 const formatJobMs=(ms:number|null,samples:'yes'|'no'|'unknown')=>{
  if(ms===null)return t(unknownCap)
  if(ms===0){
   if(samples==='no')return '—'
   if(samples==='unknown')return t(unknownCap)
  }
  if(ms<1000)return `${Math.round(ms)} ms`
  return `${(ms/1000).toFixed(1)} s`
 }
 const jobQueueUnavailableCard=()=>{
  const note=h('p','envNotice wrap',t('任务队列统计暂不可用（缺少或格式异常的统计字段），未按 0 或空闲显示；请刷新核实。|Job queue summary is unavailable (missing or malformed fields) and is not shown as 0 or idle. Refresh to verify.|タスクキュー統計が取得できません（欠落または形式不正のため 0 や待機なしとは表示しません）。更新して確認してください。'))
  note.setAttribute('role','status')
  return card(
   row(h('strong','',t('任务队列|Job queue|タスクキュー')),h('span','stateTag unknown',t('统计暂不可用|Stats unavailable|統計取得不可'))),
   note,
   row(btn('查看与筛选后台任务|View & filter jobs|タスク一覧・絞り込み',()=>goAdminJobs(),'outline'))
  )
 }
 const jobQueueCard=(summary:Data)=>{
  const q=optDashInt(summary.queued),run=optDashInt(summary.running),s24=optDashInt(summary.succeeded24h),f24=optDashInt(summary.failed24h)
  const oldestSec=optDashInt(summary.oldestQueuedSeconds)
  const hasBacklogFlag=typeof summary.backlogAlert==='boolean'
  const backlog=summary.backlogAlert===true||(oldestSec!==null&&oldestSec>1800)
  const hasByKind=Array.isArray(summary.byKind)
  const rawByKind:unknown[]=hasByKind?summary.byKind:[]
  const byKind:Data[]=rawByKind.filter(isPlainObj)
  const badByKindCount=rawByKind.length-byKind.length
  let hasMissingStats=q===null||run===null||s24===null||f24===null||oldestSec===null||!hasBacklogFlag||!hasByKind||badByKindCount>0
  const kindRows:Child[]=!hasByKind
   ?[hint(t('按类型任务统计暂不可用（缺少 byKind 字段），未按无记录处理。|Per-kind job stats are unavailable (missing byKind field) and are not treated as empty.|種別ごとのタスク統計が取得できません（byKind 欠落のため履歴なしとはみなしません）。'))]
   :byKind.length
    ?byKind.map(k=>{
      const kindId=typeof k.kind==='string'?k.kind.trim():''
      const kq=optDashInt(k.queued),kr=optDashInt(k.running),ks=optDashInt(k.succeeded24h),kf=optDashInt(k.failed24h)
      const kAvg=optDashInt(k.avgMs24h),kP95=optDashInt(k.p95Ms24h),kOld=optDashInt(k.oldestQueuedSeconds)
      if(!kindId||kq===null||kr===null||ks===null||kf===null||kAvg===null||kP95===null||kOld===null)hasMissingStats=true
      const sampleState:'yes'|'no'|'unknown'=(ks!==null&&ks>0)||(kf!==null&&kf>0)
       ?'yes'
       :(ks===0&&kf===0?'no':'unknown')
      const kindCtrl=kindId
       ?btn(statusName(kindId)||kindId,()=>{
         goAdminJobs(kindId)
        },'outline')
       :h('span','stateTag unknown',t('未知类型|Unknown kind|不明な種別'))
      const kOldPart=kOld===null
       ?' · '+t('最老|oldest|最長')+' '+t(unknownCap)
       :(kOld>0
        ?' · '+t('最老|oldest|最長')+' '+formatQueueWait(kOld,true)
        :(kq!==null&&kq>0?' · '+t('最老|oldest|最長')+' '+formatQueueWait(0,true):''))
      return row(
       kindCtrl,
       hint(`${t('排队|Queued|待機')} ${fmtDashInt(kq)} · ${t('运行|Running|実行')} ${fmtDashInt(kr)} · ${t('24h|24h|24h')} ${fmtDashInt(ks)}/${fmtDashInt(kf)} · ${t('均值/p95|avg/p95|平均/p95')} ${formatJobMs(kAvg,sampleState)}/${formatJobMs(kP95,sampleState)}${kOldPart}`)
      )
     })
    :(badByKindCount>0?[]:[hint(t('暂无后台任务记录|No background jobs recorded yet|バックグラウンドタスク履歴はありません'))])
  const headTag=backlog
   ?h('span','stateTag bad',t('! 排队积压 >30 分钟|! Queue backlog >30 min|! 待機遅延 30分超'))
   :(q!==null&&q>0)||(run!==null&&run>0)
    ?h('span','stateTag',`${t('排队|Queued|待機')} ${fmtDashInt(q)} · ${t('运行|Running|実行')} ${fmtDashInt(run)}`)
    :(q===0&&run===0&&!hasMissingStats
     ?h('span','stateTag unknown',t('队列空闲|Queue idle|待機なし'))
     :h('span','stateTag unknown',t('统计暂不可用|Stats unavailable|統計取得不可')))
  const oldestTxt=oldestSec===null
   ?t(unknownCap)
   :(oldestSec>0
    ?formatQueueWait(oldestSec,true)
    :(q===0?'—':(q!==null&&q>0?formatQueueWait(0,true):t(unknownCap))))
  const totals=hint(
   `${t('排队中|Queued|待機中')} ${fmtDashInt(q)} · ${t('进行中|Running|実行中')} ${fmtDashInt(run)} · ${t('24h 成功/失败|24h done/failed|24時間 成功/失敗')} ${fmtDashInt(s24)}/${fmtDashInt(f24)} · ${t('最老排队|Oldest queued|最長待機')} ${oldestTxt}`
  )
  const missBadge=hasMissingStats&&(backlog||(q!==null&&q>0)||(run!==null&&run>0))
   ?h('span','stateTag unknown',t('部分统计暂不可用|Partial stats unavailable|一部統計取得不可'))
   :null
  const missNote=hasMissingStats?(()=>{
   const p=h('p','envNotice wrap',t('部分任务队列统计字段缺失或格式异常，已如实显示为「未知」（不会按 0 或空闲处理）；请刷新核实。|Some job queue fields are missing or invalid and are shown as Unknown (never treated as 0 or idle). Refresh to verify.|一部のタスクキュー統計が欠落または不正なため「不明」と表示しています（0 や待機なしとはみなしません）。更新して確認してください。'))
   p.setAttribute('role','status')
   return p
  })():null
  return card(
   row(h('strong','',t('任务队列|Job queue|タスクキュー')),headTag,missBadge),
   totals,
   missNote,
   ...kindRows,
   row(btn('查看与筛选后台任务|View & filter jobs|タスク一覧・絞り込み',()=>goAdminJobs(),'outline'))
  )
 }
 const securityEventsUnavailableCard=()=>{
  const note=h('p','envNotice wrap',t('安全事件统计暂不可用（缺少或格式异常的统计字段），未按 0 或无异常显示；请刷新核实。|Security event summary is unavailable (missing or malformed fields) and is not shown as 0 or clear. Refresh to verify.|セキュリティイベント統計が取得できません（欠落または形式不正のため 0 や異常なしとは表示しません）。更新して確認してください。'))
  note.setAttribute('role','status')
  return card(
   row(h('strong','',t('安全事件（近 24 小时）|Security events (24h)|セキュリティイベント（24時間）')),h('span','stateTag unknown',t('统计暂不可用|Stats unavailable|統計取得不可'))),
   note,
   row(link('查看审计日志|View audit log|監査ログを確認','admin/audit','outline'))
  )
 }
 const securityEventsCard=(risk:Data)=>{
  const locked=optDashInt(risk.locked)
  const failed24=optDashInt(risk.failedLogins24h)
  const locks24=optDashInt(risk.locks24h)
  const abuse24=optDashInt(risk.credentialAbuse24h)
  const hasMissing=locked===null||failed24===null||locks24===null||abuse24===null
  const hasAlert=(abuse24!==null&&abuse24>0)||(locked!==null&&locked>0)||(locks24!==null&&locks24>0)
  const tag=abuse24!==null&&abuse24>0
   ?h('span','stateTag bad',t('! 存在撞库告警|! Credential stuffing alert|! 不正試行アラート'))
   :(locked!==null&&locked>0)||(locks24!==null&&locks24>0)
    ?h('span','stateTag warn',t('存在登录锁定|Login lockouts active|ログインロックあり'))
    :(!hasMissing
     ?h('span','stateTag unknown',t('24h 无异常锁定|No 24h lockouts|24時間ロックなし'))
     :h('span','stateTag unknown',t('统计暂不可用|Stats unavailable|統計取得不可')))
  const missBadge=hasMissing&&hasAlert
   ?h('span','stateTag unknown',t('部分统计暂不可用|Partial stats unavailable|一部統計取得不可'))
   :null
  const missNote=hasMissing?(()=>{
   const p=h('p','envNotice wrap',t('部分安全事件统计字段缺失或格式异常，已如实显示为「未知」（不会按 0 或无异常锁定处理）；请刷新核实。|Some security event fields are missing or invalid and are shown as Unknown (never treated as 0 or clear). Refresh to verify.|一部のセキュリティイベント統計が欠落または不正なため「不明」と表示しています（0 や異常なしとはみなしません）。更新して確認してください。'))
   p.setAttribute('role','status')
   return p
  })():null
  return card(
   row(h('strong','',t('安全事件（近 24 小时）|Security events (24h)|セキュリティイベント（24時間）')),tag,missBadge),
   hint(`${t('当前锁定账号|Currently locked|現在ロック中')} ${fmtDashInt(locked)} · ${t('24h 登录失败|24h failed sign-ins|24時間ログイン失敗')} ${fmtDashInt(failed24)} · ${t('24h 锁定次数|24h lockouts|24時間ロック件数')} ${fmtDashInt(locks24)} · ${t('24h 撞库告警|24h stuffing alerts|24時間不正試行アラート')} ${fmtDashInt(abuse24)}`),
   missNote,
   row(link('查看审计日志|View audit log|監査ログを確認','admin/audit','outline'))
  )
 }
 const lastBackupCard=(raw:unknown,data:Data)=>{
  const snap=raw&&typeof raw==='object'&&Object.keys(raw as Data).length>0?(raw as Data):null
  const bs=(data.backupStatus&&typeof data.backupStatus==='object'?data.backupStatus:null) as Data|null
  const tag=snap
   ?(snap.verified
     ?h('span','stateTag poolTag',t('✓ 已校验|✓ Verified|✓ 検証済み'))
     :h('span','stateTag warn poolTag',t('已就绪 · 未校验|Ready · unverified|利用可能・未検証')))
   :(data.backup===true&&Number(bs?.queued||0)>0
     ?h('span','stateTag warn poolTag',t('↻ 排队/运行中|↻ Queued / running|↻ 待機・実行中'))
     :h('span','stateTag unknown poolTag',t('暂无可用快照|No ready snapshot|有効スナップショットなし')))
  const details=snap
   ?hint(`${t('生成时间|Created|作成日時')}：${date(snap.created)} · ${t(labels.size)}：${size(snap.size)} · ${t('上次校验|Last verified|最終検証')}：${snap.verified?date(snap.verified):t('尚未记录校验时间|Not yet verified|未検証')}`)
   :hint(data.backup===true
     ?'定期备份已开启，尚无状态为「可用」的已完成快照；实际恢复请以服务器命令校验为准。|Scheduled backups are enabled, with no Ready snapshot yet. Always verify via server CLI before restoring.|定期バックアップは有効ですが、利用可能なスナップショットはまだありません。復元前はサーバーコマンドで検証してください。'
     :'灾备备份当前未开启；启用前请配置独立的 0700 备份目录并另行异地保管主密钥。|Disaster recovery backups are off. Configure an isolated 0700 backup directory and store the master key off-site before enabling.|災害復旧バックアップは無効です。有効化前に独立した0700保存先を設定しマスターキーを別に保管してください。')
  return card(
   row(h('strong','',t(labels.lastBackup)),tag),
   details,
   root()&&row(link('查看备份与快照|View backups & snapshots|バックアップとスナップショットを見る','admin/storage','outline'))
  )
 }
 const poolsListUnavailableCard=()=>{
  const miss=h('p','envNotice wrap',t('存储池列表暂不可用（返回格式异常），请刷新核实。|Storage pools list is unavailable (malformed response); refresh to verify.|ストレージプール一覧が取得できません（応答形式不正）。更新して確認してください。'))
  miss.setAttribute('role','status')
  return card(hint(adminPages.pools),miss)
 }
 const buildMetrics=(data:Data,isDashboard=false)=>{
  const skipMetric=new Set(['backupStatus','officeStatus','detection','targets','benchmark','profiles','recommended','applied','runtimeEffect','memorySource','benchSkipped','selectedProfile','legalBuiltinUpdates','repoSyncNotice'])
  const out=Object.entries(data).filter(([k])=>!skipMetric.has(k)).map(([k,v])=>{
   if(k==='lastBackup'){
    return lastBackupCard(v,data)
   }
   if(k==='poolSummary'){
    return isPlainObj(v)?poolSummaryCard(v):poolSummaryUnavailableCard()
   }
   if(k==='jobSummary'){
    return isPlainObj(v)?jobQueueCard(v):jobQueueUnavailableCard()
   }
   if(k==='risk'){
    return isPlainObj(v)?securityEventsCard(v):securityEventsUnavailableCard()
   }
   if(k==='pools'){
    if(!Array.isArray(v)){
     return poolsListUnavailableCard()
    }
    const validPools=v.filter(isPlainObj)
    const badDashNote=v.length-validPools.length>0?badPoolsNoticeEl():null
    return card(
     hint(adminPages.pools),
     badDashNote,
     ...(validPools.length?validPools.map(p=>row(
      h('strong','wrap',String(p.name||p.id||t(unknownCap))),
      p.id?h('code','muted',String(p.id)):null,
      poolBadge(p),
      poolMountBadge(p),
      hint((p.unavailableReason&&p.unavailableReason!==p.effectiveStatus?statusName(String(p.unavailableReason))+' · ':'')+t(labels.writable)+' '+formatPoolWritable(p)+' · '+t(labels.physicalFree)+' '+capSize(p.physicalFree)+' · '+t(poolUsedLabel)+' '+capSize(p.used)+formatPoolBudgetPart(p,true)+(finiteNonNeg(p.deadBytes)&&p.deadBytes>0?' · '+t(labels.deadBytes)+' '+size(p.deadBytes):'')+(finiteNonNeg(p.reserved)&&p.reserved>0?' · '+formatPoolReservedFact(p):''))
     )):[badDashNote?null:hint(empty)])
    )
   }
   return card(hint(adminPages[k]||labels[k]||k),typeof v==='object'&&v?facts(v):h('h2','wrap',['free','used','heap','memoryTotal','memoryAvailable'].includes(k)?size(v):typeof v==='boolean'?t(v?'开启|Enabled|有効':'关闭|Off|無効'):v==null?'—':String(v)))
  })
  if(isDashboard){
   if(!Object.prototype.hasOwnProperty.call(data,'poolSummary'))out.push(poolSummaryUnavailableCard())
   if(!Object.prototype.hasOwnProperty.call(data,'pools'))out.push(poolsListUnavailableCard())
   if(!Object.prototype.hasOwnProperty.call(data,'jobSummary'))out.push(jobQueueUnavailableCard())
   if(!Object.prototype.hasOwnProperty.call(data,'risk'))out.push(securityEventsUnavailableCard())
  }
  return out
 }
 if(key==='performance'){
  void load(stats,async()=>{
   const data=await api('/admin/hardware','GET',undefined,signal)
   if(signal?.aborted)return []
   const {hardwarePanel}=await lazyChunk(()=>import('./hardware'))
   if(signal?.aborted)return []
   hwCtrl?.abort()
   hwCtrl=new AbortController()
   if(signal?.aborted)hwCtrl.abort()
   const panel=hardwarePanel({
    mode:'admin',
    canControl:root(),
    initialData:data,
    signal:hwCtrl.signal,
    onApplyProfile:async(profileId,restoreDefaults)=>{
     await post('/admin/hardware/profile',{profileId,restoreDefaults})
     await refresh()
    }
   })
   hwHost.replaceChildren(panel.el)
   return buildMetrics(data)
  })
 }else{
  const loadDashboard=async(manual=false)=>{
   if(signal?.aborted)return
   dashCtrl?.abort()
   const ctrl=new AbortController()
   dashCtrl=ctrl
   const mySeq=++dashSeq
   if(!dashLoaded)stats.replaceChildren(h('div','loading',t('加载中…|Loading…|読み込み中…')))
   try{
    const data=await api('/admin/dashboard','GET',undefined,ctrl.signal)
    if(signal?.aborted||ctrl.signal.aborted||mySeq!==dashSeq)return
    const bs=(data.backupStatus&&typeof data.backupStatus==='object'?data.backupStatus:null) as Data|null
    const proxyWarn=readProxyWarn()
    const poolList:Data[]=Array.isArray(data.pools)?data.pools.filter(isPlainObj):[]
    const failedOver24hTotal=typeof data.poolSummary?.failedTransfersOver24h==='number'?Number(data.poolSummary.failedTransfersOver24h):poolList.reduce((acc,p)=>acc+Number(p.failedOver24h||0),0)
    const oldestFailedTransferAt=String(data.poolSummary?.oldestFailedTransferAt||'')||(()=>{
     let best=''
     let bestMs=Infinity
     for(const p of poolList){
      if(Number(p.failedOver24h||0)<=0||!p.oldestFailedAt)continue
      const raw=String(p.oldestFailedAt)
      const ms=Date.parse(raw)
      if(Number.isFinite(ms)&&ms<bestMs){bestMs=ms;best=raw}
     }
     return best
    })()
    const troubled=poolList.filter(p=>{
     const eff=poolEffectiveStatus(p)
     return p.suspendedReason||p.failed>0||Number(p.failedOver24h||0)>0||(p.canWrite===false&&eff!=='readonly')||(eff!=='active'&&eff!=='readonly')
    })
    const legalUpdates:string[]=root()&&Array.isArray(data.legalBuiltinUpdates)?data.legalBuiltinUpdates.map(String):[]
    const repoNotice=(root()&&data.repoSyncNotice&&typeof data.repoSyncNotice==='object'?data.repoSyncNotice:null) as Data|null
    let checklistDismissed=false
    let drRiskDismissed=false
    try{
     checklistDismissed=sessionStorage.getItem('drive.admin.checklist.hide')==='1'
     drRiskDismissed=sessionStorage.getItem('drive.admin.drRisk.hide')==='1'
    }catch{}
    const showChecklist=!checklistDismissed&&Number(data.users||0)<=1&&Number(data.files||0)===0
    const jobSum=isPlainObj(data.jobSummary)?data.jobSummary:null
    const riskObj=isPlainObj(data.risk)?data.risk:null
    const riskLocked=riskObj?optDashInt(riskObj.locked):null
    const riskAbuse24=riskObj?optDashInt(riskObj.credentialAbuse24h):null
    const jobOldestSec=jobSum?optDashInt(jobSum.oldestQueuedSeconds):null
    const jobBacklog=jobSum?.backlogAlert===true||(jobOldestSec!==null&&jobOldestSec>1800)
    const nextAlertsSig=JSON.stringify([
     data.backup,drRiskDismissed,bs,data.lastBackup,proxyWarn,root()&&hasSetupOutcomeHint(),
     troubled.map(p=>[p.id,p.name,p.unavailableReason,p.suspendedReason,p.effectiveStatus,p.failed,p.failedOver24h,p.oldestFailedAt||'']),
     failedOver24hTotal,oldestFailedTransferAt,
     riskLocked,riskAbuse24,jobBacklog,jobOldestSec,legalUpdates,repoNotice,showChecklist
    ])
    if(!dashLoaded||nextAlertsSig!==lastAlertsSig){
     lastAlertsSig=nextAlertsSig
     stopSetupSync()
     const banners:Child[]=[]
     if(data.backup===false&&!drRiskDismissed){
      const risk=h('p','error snapAlert wrap',t('! 灾备备份未开启：误删或数据库损坏可能无法恢复，请尽快配置独立备份目录并开启定期备份。|! Disaster recovery backups are disabled: accidental deletion or database loss may be unrecoverable. Configure a separate backup directory and enable scheduled backups.|! 災害復旧バックアップが無効です。誤削除や障害時に復旧できない可能性があります。独立した保存先を設定し定期バックアップを有効にしてください。'))
      risk.role='alert'
      const riskCard=card(
       risk,
       row(
        root()&&link('前往存储与灾备|Open storage and recovery|ストレージと復旧へ','admin/storage','outline'),
        btn('收起|Dismiss|閉じる',()=>{try{sessionStorage.setItem('drive.admin.drRisk.hide','1')}catch{};lastAlertsSig='';dismissAlertCard(riskCard)},'outline')
       )
      )
      banners.push(riskCard)
     }else if(data.backup===true&&bs){
      const latest=(bs.latest&&typeof bs.latest==='object'?bs.latest:null) as Data|null
      const latestMs=Date.parse(String(latest?.createdAt||''))
      const lastMs=Date.parse(String(data.lastBackup?.created||''))
      const latestFailed=latest?.status==='failed'&&(!data.lastBackup||!Number.isFinite(latestMs)||!Number.isFinite(lastMs)||latestMs>=lastMs)
      if(bs.dirReady===false){
       const dirAlert=h('p','error snapAlert wrap',t('! 定期备份已开启，但独立备份目录当前不可用：|! Scheduled backups are enabled, but the backup directory is unavailable: |! 定期バックアップは有効ですがバックアップ先が利用できません：')+backupDirHint(String(bs.dirCode||'')))
       dirAlert.role='alert'
       banners.push(card(dirAlert,root()&&link('前往存储与灾备|Open storage and recovery|ストレージと復旧へ','admin/storage','outline')))
      }
      if(latestFailed){
       const failAlert=h('p','error snapAlert wrap',t('! 最近一次备份失败：|! Latest backup failed: |! 直近のバックアップに失敗しました：')+String(latest?.error||t('校验或备份失败|Backup or verification failed|バックアップまたは検証に失敗')))
       failAlert.role='alert'
       banners.push(card(failAlert,root()&&link('前往存储与灾备排查|Inspect in Storage and recovery|ストレージと復旧で確認','admin/storage','outline')))
      }
      if(bs.dirReady!==false&&!latestFailed&&!data.lastBackup){
       const notice=Number(bs.queued||0)>0
        ?t('定期备份已开启，首份备份快照正在后台排队或执行中（尚未完成校验），请勿视为已备份成功。|Scheduled backups are enabled; the first snapshot is queued or running in the background (not completed or verified yet).|定期バックアップは有効で、初回スナップショットが待機または実行中です（まだ完了・検証されていません）。')
        :t('定期备份计划已保存生效，但尚未生成任何可用快照（后台将按间隔执行，也可前往「存储与灾备」点击「立即备份」）。|Backup schedule is saved and active, but no ready snapshot exists yet (runs on schedule, or click Back up now in Storage and recovery).|定期バックアップ設定は有効ですが、利用可能なスナップショットはまだありません。「ストレージと復旧」で「今すぐバックアップ」を実行できます。')
       banners.push(card(h('p','envNotice wrap',notice),root()&&link('前往存储与灾备|Open storage and recovery|ストレージと復旧へ','admin/storage','outline')))
      }
      if(bs.sameDisk===true){
       banners.push(card(h('p','envNotice wrap',backupSameDiskNotice(bs))))
      }
      if(bs.dirReady===true&&(bs.sameDiskUnknown===true||bs.dirCode==='stat_failed')){
       banners.push(card(h('p','envNotice wrap',backupSeparationUnknownNotice(bs))))
      }
     }
     if(proxyWarn){
      const pwCard=card(
       h('strong','error',t('! 反向代理诊断存在失败项|! Reverse-proxy diagnostics reported failures|! リバースプロキシ診断に失敗項目があります')),
       hint(t('上次诊断失败项：|Last failed checks: |前回の失敗項目：')+proxyWarn.failedNames.map(t).join(' · ')),
       row(
        link('前往站点与代理重新诊断|Re-run diagnostics in Site and proxy|サイトとプロキシで再診断','admin/site','outline'),
        btn('收起|Dismiss|閉じる',()=>{clearProxyWarn();lastAlertsSig='';dismissAlertCard(pwCard)},'outline')
       )
      )
      banners.push(pwCard)
     }
     if(root()&&hasSetupOutcomeHint()){
      const syncHost=div()
      banners.push(syncHost)
      const renderSyncHost=(cardNode:HTMLElement,manualCheck:boolean,hadFocus:boolean,announceMsg?:string)=>{
       syncHost.replaceChildren(cardNode)
       if(manualCheck&&!signal?.aborted&&!document.querySelector('dialog[open]')&&(hadFocus||!document.activeElement||document.activeElement===document.body||!document.activeElement.isConnected)){
        ;(syncHost.querySelector<HTMLElement>('[data-setup-sync-act="recheck"]:not(:disabled)')||syncHost.querySelector<HTMLElement>('button:not(:disabled)'))?.focus({preventScroll:true})
       }
       if(announceMsg)announceDash(announceMsg)
      }
      const runSetupSyncCheck=async(manualCheck=false):Promise<void>=>{
       if(signal?.aborted||(manualCheck&&!syncHost.isConnected))return
       const hadFocus=manualCheck&&syncHost.contains(document.activeElement)
       stopSetupSync()
       const sCtrl=new AbortController()
       setupSyncCtrl=sCtrl
       const sSeq=++setupSyncSeq
       const isStale=()=>Boolean(signal?.aborted||sCtrl.signal.aborted||sSeq!==setupSyncSeq||!syncHost.isConnected)
       try{
        const {
         readPendingSetupSync,clearPendingSetupSync,applySettingsBatch,queueFirstBackupIfNone,
         validAuthValues,validBackupValues,parseSnapshotsPayload
        }=await lazyChunk(()=>import('./setup'))
        if(isStale())return
        const pendingSync=readPendingSetupSync()
        if(!pendingSync){
         lastAlertsSig=''
         dismissAlertCard(syncHost)
         return
        }
        const [authRes,bkRes,snapRes]=await Promise.allSettled([
         api('/admin/settings/auth','GET',undefined,sCtrl.signal),
         api('/admin/settings/backup','GET',undefined,sCtrl.signal),
         api('/admin/backup','GET',undefined,sCtrl.signal)
        ])
        if(isStale())return
        const badFmt=t('服务器返回字段缺失或格式异常，请重新核对状态。|Server response was missing required fields or malformed; re-check status.|サーバー応答の必須項目が不足しているか形式が不正です。状態を再確認してください。')
        let authVals:Data|null=null,authErr=''
        if(authRes.status==='rejected')authErr=message(authRes.reason)
        else{authVals=validAuthValues(authRes.value);if(!authVals)authErr=badFmt}
        let bkVals:Data|null=null,bkErr=''
        if(bkRes.status==='rejected')bkErr=message(bkRes.reason)
        else{bkVals=validBackupValues(bkRes.value,pendingSync.desiredBackup.enabled);if(!bkVals)bkErr=badFmt}
        let snaps:Data[]|null=null,snapErr=''
        if(snapRes.status==='rejected')snapErr=message(snapRes.reason)
        else{snaps=parseSnapshotsPayload(snapRes.value);if(!snaps)snapErr=badFmt}
        const settingsOk=Boolean(authVals&&bkVals)
        const needSnapCheck=pendingSync.desiredBackup.enabled
        const snapOk=snaps!==null
        const diffs:Array<{section:'auth'|'backup'; values:Data}>=[]
        if(authVals&&Object.entries(pendingSync.desiredAuth).some(([k,v])=>authVals![k]!==v)){
         diffs.push({section:'auth',values:pendingSync.desiredAuth})
        }
        const bkTarget:Data=pendingSync.desiredBackup.enabled?pendingSync.desiredBackup:{enabled:false}
        if(bkVals&&Object.entries(bkTarget).some(([k,v])=>bkVals![k]!==v)){
         diffs.push({section:'backup',values:bkTarget})
        }
        const hasReady=snaps?snaps.some(s=>s.status==='ready'):false
        const hasQueued=snaps?(!hasReady&&snaps.some(s=>s.status==='queued'||s.status==='running')):false
        const latestFailed=snaps&&!hasReady&&!hasQueued&&snaps[0]?.status==='failed'?snaps[0]:null
        const emptySnaps=Boolean(snaps&&snaps.length===0)
        const needQueue=settingsOk&&snapOk&&needSnapCheck&&!diffs.some(d=>d.section==='backup')&&emptySnaps&&!!pendingSync.firstBackupError
        const hasBackupFailure=Boolean(latestFailed)||needQueue
        const fullyVerified=settingsOk&&(!needSnapCheck||snapOk)
        if(fullyVerified&&!diffs.length&&!hasBackupFailure){
         clearPendingSetupSync()
         lastAlertsSig=''
         dismissAlertCard(syncHost)
         if(manualCheck){
          announceDash(t('已核对服务器状态：向导所选设置与备份状态均已确认生效。|Server status verified: wizard settings and backup state are confirmed.|サーバー状態を確認しました：ウィザードの設定とバックアップ状態は適用済みです。'))
         }
         return
        }
        const describeDiff=(d:{section:'auth'|'backup'; values:Data})=>{
         if(d.section==='auth'){
          return t(adminPages.auth)+'：'+t(labels.registration)+' '+t(d.values.registration?'开启|On|有効':'关闭|Off|無効')+' · '+t(policies.approval)+' '+t(d.values.approval?'是|Yes|はい':'否|No|いいえ')
         }
         if(!d.values.enabled)return t(adminPages.storage)+'：'+t('暂不开启定期备份|Scheduled backups off|定期バックアップ無効')
         return t(adminPages.storage)+'：'+t('开启定期备份|Scheduled backups on|定期バックアップ有効')+' · '+t(policies.intervalHours)+' '+String(d.values.intervalHours)+' · '+t(policies.retainDays)+' '+String(d.values.retainDays)
        }
        const alertBox=h('p','error snapAlert wrap',t(diffs.length||hasBackupFailure
         ?'! 检测到安装向导所选设置或首份备份尚未全部生效（系统已完成安装，无需重复创建管理员）：|! Some choices from the setup wizard or first backup are not complete yet (setup is complete; no duplicate admin needed): |! セットアップウィザードで選んだ設定または初回バックアップの一部が未完了です（セットアップ自体は完了済み）：'
         :'! 暂未能完整核对安装向导所选设置或备份快照状态（已保留待核实提示，不会自动清除）：|! Could not fully verify setup wizard settings or backup snapshot status (pending notice preserved): |! ウィザード設定またはバックアップスナップショットの状態を完全に確認できませんでした（確認待ち通知は保持されます）：'))
        alertBox.role='alert'
        const detailNodes:Child[]=[...diffs.map(d=>hint(describeDiff(d)))]
        if(needSnapCheck&&snapOk){
         if(hasReady){
          detailNodes.push(hint('✓ 备份快照：服务器已存在可用快照（不会重复排队首份备份）。|✓ Backup snapshots: a ready snapshot already exists on the server (first backup will not be queued again).|✓ バックアップスナップショット：利用可能なスナップショットが既に存在します（再投入しません）。'))
         }else if(hasQueued){
          detailNodes.push(hint('↻ 备份快照：首份快照已在后台排队或执行中（尚未完成校验，不会重复排队）。|↻ Backup snapshots: a snapshot is already queued or running in the background (not verified yet; will not be queued again).|↻ バックアップスナップショット：待機中または実行中です（未検証・再投入しません）。'))
         }else if(latestFailed){
          detailNodes.push(h('p','error wrap',t('! 备份快照：最近一次备份失败（请在「存储与灾备」排查，不会自动重复排队）：|! Backup snapshots: latest backup failed (inspect in Storage and recovery; will not auto-queue again): |! バックアップスナップショット：直近のバックアップが失敗しました（「ストレージと復旧」で確認してください・自動再投入は行いません）：')+String(latestFailed.error||t('校验或备份失败|Backup or verification failed|バックアップまたは検証に失敗'))))
         }else if(needQueue&&pendingSync.firstBackupError){
          detailNodes.push(h('p','error wrap',t('! 备份快照：当前尚无快照记录，且此前首份备份排队失败：|! Backup snapshots: no snapshots exist yet and queueing the first backup previously failed: |! バックアップスナップショット：スナップショットはまだなく、前回の初回キュー投入に失敗しています：')+pendingSync.firstBackupError))
         }else if(emptySnaps){
          detailNodes.push(hint('备份快照：当前尚无快照记录（定期备份计划将按间隔执行）。|Backup snapshots: no snapshots yet (scheduled backups will run on schedule).|バックアップスナップショット：スナップショットはまだありません（定期設定に従い実行されます）。'))
         }
        }
        const readErrs:string[]=[]
        if(authErr)readErrs.push(t(adminPages.auth)+'：'+authErr)
        if(bkErr)readErrs.push(t(adminPages.storage)+'（'+t('备份设置|Backup settings|バックアップ設定')+'）：'+bkErr)
        if(needSnapCheck&&snapErr)readErrs.push(t('备份快照状态|Backup snapshot status|バックアップスナップショット状態')+'：'+snapErr+'（'+t('无法确认是否已有快照，未视为空列表且不会触发备份|Cannot confirm whether snapshots exist; not treated as empty and will not trigger backup|スナップショットの有無を確認できません。空一覧とみなさずバックアップも実行しません')+'）')
        for(const line of readErrs)detailNodes.push(h('p','error wrap',line))
        if(readErrs.length){
         detailNodes.push(hint('「重新核对状态」仅读取当前配置与快照状态，不会重复提交安装或触发备份。|Re-check status only reads current settings and snapshots; it will not re-submit setup or trigger a backup.|「状態を再確認」は現在の設定とスナップショットを読み取るのみで、セットアップ再送信やバックアップ起動は行いません。'))
        }
        const recheckBtn=btn('重新核对状态|Re-check status|状態を再確認',()=>runSetupSyncCheck(true),'outline')
        recheckBtn.dataset.setupSyncAct='recheck'
        const applyBtn=(diffs.length||needQueue)?btn('重试应用向导设置|Retry applying wizard settings|ウィザード設定を再適用',async()=>{
         stopSetupSync()
         const remain=diffs.length?await applySettingsBatch(diffs):[]
         if(signal?.aborted||!syncHost.isConnected)return
         let qErr='',qQueued=false,qReady=false
         const shouldQueueFirst=pendingSync.desiredBackup.enabled
          &&!remain.some(x=>x.section==='backup')
          &&(needQueue||(diffs.some(d=>d.section==='backup')&&snapOk&&!hasReady&&!hasQueued&&!latestFailed))
         if(shouldQueueFirst){
          const q=await queueFirstBackupIfNone()
          if(signal?.aborted||!syncHost.isConnected)return
          qErr=q.error||''
          qQueued=q.queued
          qReady=q.ready
         }
         if(!remain.length&&!qErr){
          if(settingsOk&&(!needSnapCheck||(snapOk&&!latestFailed))){
           clearPendingSetupSync()
           toast(t(qReady
            ?'向导设置已应用（服务器已存在可用快照）。|Wizard settings applied (a ready snapshot already exists).|ウィザード設定を適用しました（利用可能なスナップショットあり）。'
            :qQueued
             ?'向导设置已应用，首份备份已加入后台队列（尚未完成校验）。|Wizard settings applied and first backup queued (not completed or verified yet).|設定を適用し初回バックアップをキュー投入しました（未完了・未検証）。'
             :'向导设置已应用。|Wizard settings applied.|ウィザード設定を適用しました。'))
          }else{
           toast(t('已应用已确认的待生效设置；其余配置或快照状态仍待核实，已保留提示。|Applied confirmed settings; remaining configuration or snapshot status still needs verification, so this notice is kept.|確認済みの設定を適用しました。残りの設定またはスナップショット状態の確認が必要なため通知を保持しています。'))
          }
         }else{
          toast(remain[0]?.error||qErr,true)
         }
         if(signal?.aborted||!syncHost.isConnected)return
         lastAlertsSig=''
         await refresh()
        },'primary'):null
        const actionRow=row(
         applyBtn,
         recheckBtn,
         latestFailed?link('前往存储与灾备排查|Inspect in Storage and recovery|ストレージと復旧で確認','admin/storage','outline'):null,
         btn('不再提示|Dismiss|今後表示しない',()=>{stopSetupSync();clearPendingSetupSync();lastAlertsSig='';dismissAlertCard(syncHost)},'outline')
        )
        renderSyncHost(
         card(alertBox,...detailNodes,actionRow),
         manualCheck,
         hadFocus,
         manualCheck
          ?t(readErrs.length
           ?'状态核对未完全成功，已保留待核实提示与已知状态。|Status re-check did not fully succeed; pending notice and known status preserved.|状態の再確認を完了できませんでした。確認待ち通知と既知の状態を保持しています。'
           :'已重新核对服务器状态，仍有待处理项。|Server status re-checked; pending items remain.|サーバー状態を再確認しました。未処理項目が残っています。')
          :undefined
        )
       }catch(err){
        if(isStale())return
        const errAlert=h('p','error snapAlert wrap',t('! 暂未能核对安装向导待生效状态（已保留待核实提示，不会自动清除）：|! Could not check pending setup wizard status (pending notice preserved): |! セットアップウィザードの未適用状態を確認できませんでした（確認待ち通知は保持されます）：')+message(err))
        errAlert.role='alert'
        const recheckBtn=btn('重新核对状态|Re-check status|状態を再確認',()=>runSetupSyncCheck(true),'outline')
        recheckBtn.dataset.setupSyncAct='recheck'
        renderSyncHost(
         card(
          errAlert,
          hint('「重新核对状态」仅读取当前状态，不会重复提交安装或触发备份。|Re-check status only reads current status; it will not re-submit setup or trigger a backup.|「状態を再確認」は現在の状態を読み取るのみで、セットアップ再送信やバックアップ起動は行いません。'),
          row(recheckBtn)
         ),
         manualCheck,
         hadFocus,
         manualCheck?t('状态核对失败，已保留待核实提示。|Status re-check failed; pending notice preserved.|状態の再確認に失敗しました。確認待ち通知を保持しています。'):undefined
        )
       }finally{
        if(setupSyncCtrl===sCtrl)setupSyncCtrl=null
       }
      }
      void runSetupSyncCheck(false)
     }
     if(troubled.length){
      const poolAlertTitle=h('p','error snapAlert wrap',t('! 存储池存在异常或不可写|! Storage pool attention required|! ストレージプールに異常または書き込み不可があります'))
      poolAlertTitle.role='alert'
      banners.push(card(
       poolAlertTitle,
       ...troubled.map(p=>{
        const parts:string[]=[]
        const why=p.unavailableReason||p.suspendedReason||(p.effectiveStatus&&p.effectiveStatus!=='active'?p.effectiveStatus:'')
        if(why)parts.push(statusName(String(why)))
        if(Number(p.failed||0)>0)parts.push(`${Number(p.failed)} ${t('项远端传输失败|remote transfer(s) failed|件のリモート転送失敗')}`)
        if(Number(p.failedOver24h||0)>0)parts.push(t(`含 ${Number(p.failedOver24h)} 项失败状态超 24 小时（按最近失败更新）|incl. ${Number(p.failedOver24h)} failed >24h (last failed update)|うち ${Number(p.failedOver24h)} 件は失敗状態24時間超（最終失敗更新基準）`))
        return row(h('strong','wrap',String(p.name||p.id)),hint(parts.join(' · ')||statusName(String(poolEffectiveStatus(p)))))
       }),
       root()&&link('查看存储池|Inspect storage pools|ストレージプールを確認','admin/pools','outline')
      ))
     }
     if(failedOver24hTotal>0){
      const staleAlert=h('p','error snapAlert wrap',t(`! 存在处于失败状态已超过 24 小时的远端待转存对象（共 ${failedOver24hTotal} 项，按最近一次失败更新计，待转存数据保留未删${oldestFailedTransferAt?'，最早一项最近失败更新于 '+date(oldestFailedTransferAt):''}），请在存储池核查远端网络或凭据后重试远端传输，或按需迁移至其他存储池。|! ${failedOver24hTotal} pending remote transfer(s) have stayed in failed state for over 24 hours (measured from last failed update; staged data is preserved${oldestFailedTransferAt?'; oldest last-failed update '+date(oldestFailedTransferAt):''}). Check remote connectivity or credentials in Storage pools to retry transfers or migrate to another pool.|! ${failedOver24hTotal} 件のリモート転送待ち項目が失敗状態のまま24時間を超えています（最終失敗更新基準・一時データは保持${oldestFailedTransferAt?'・最古の最終失敗更新 '+date(oldestFailedTransferAt):''}）。ストレージプールで接続・認証情報を確認して転送を再試行するか、他プールへ移行してください。`))
      staleAlert.role='alert'
      banners.push(card(staleAlert,root()&&link('前往存储池排查|Inspect in Storage pools|ストレージプールで確認','admin/pools','outline')))
     }
     if(riskLocked!==null&&riskLocked>0){
      banners.push(card(
       row(h('strong','',t('当前存在暂时锁定账号|Accounts currently locked|ロック中のアカウントがあります')),h('span','error',String(riskLocked))),
       link('查看审计日志|View audit log|監査ログを確認','admin/audit','outline')
      ))
     }
     if(riskAbuse24!==null&&riskAbuse24>0){
      const abuseAlert=h('p','error snapAlert wrap',t('! 最近 24 小时检测到疑似撞库/高频暴力尝试告警：|! Suspected credential-stuffing alerts in the last 24 hours: |! 過去24時間に不正ログイン試行（クレデンシャルスタッフィング疑い）を検出：')+String(riskAbuse24)+t(' 次，请前往审计日志与人机验证排查。| event(s). Review Audit log and Verification settings.| 件。監査ログと認証設定を確認してください。'))
      abuseAlert.role='alert'
      banners.push(card(abuseAlert,row(link('查看审计日志|View audit log|監査ログを確認','admin/audit','outline'),root()&&link('前往人机验证|Open Verification|認証設定へ','admin/captcha','outline'))))
     }
     if(jobBacklog){
      const waitTxt=jobOldestSec!==null?formatQueueWait(jobOldestSec,true):t(unknownCap)
      const backlogAlert=h('p','error snapAlert wrap',t('! 后台任务队列积压超过 30 分钟（当前最老排队：|! Background job queue backlog exceeds 30 minutes (oldest queued: |! バックグラウンドタスクの待機が30分を超えています（最長待機：')+waitTxt+t('），请前往后台任务排查。|). Inspect in Jobs.|）。タスク一覧で確認してください。'))
      backlogAlert.role='alert'
      banners.push(card(backlogAlert,btn('前往后台任务排查|Inspect in Jobs|タスク一覧で確認',()=>goAdminJobs(),'outline')))
     }
     if(legalUpdates.length){
      const names=legalUpdates.map(s=>t(pages[s]||s)).join(' / ')
      const luNotice=h('p','wrap',t('软件更新后，默认正文有了新版本。网站上已发布的内容没有改变，请查看差异后决定是否更新。|The latest software update includes new standard text. Your published pages haven’t changed. Review the differences, then decide whether to update.|ソフトウェアの更新で、標準の文面が新しくなりました。公開中の内容は変わっていません。違いを確認してから、更新するかどうかを決めてください。'))
      luNotice.role='status'
      banners.push(card(
       row(h('strong','',t('站点页面有新的默认正文|New standard legal text available|サイトページに新しい標準文面があります')),h('span','stateTag warn',names)),
       luNotice,
       link('前往站点页面查看差异|Review differences in Site pages|サイトページで差分を確認','admin/pages','outline')
      ))
     }
     if(repoNotice){
      if(repoNotice.identityMismatch===true){
       banners.push(card(
        row(h('strong','error',t('官方仓库身份核对不通过|Official repository identity check failed|公式リポジトリの確認に失敗しました')),h('span','stateTag bad',t('已停用同步与更新|Sync & updates paused|同期・更新停止'))),
        h('p','muted wrap',repoNotice.identityError?String(repoNotice.identityError):t('已停用关于正文刷新与更新检查；已发布页面与当前运行版本不受影响。|About refresh and update checks are paused; published pages and the running version are unaffected.|概要同期と更新確認を停止しています。公開中のページと稼働中のバージョンには影響しません。')),
        link('前往站点与代理重新核对|Review in Site & Proxy|サイトとプロキシで確認','admin/site','outline')
       ))
      }else{
       const parts:string[]=[]
       if(repoNotice.updateAvailableTag)parts.push(t(`发现新版本 ${String(repoNotice.updateAvailableTag)}|New version ${String(repoNotice.updateAvailableTag)} available|新バージョン ${String(repoNotice.updateAvailableTag)} あり`))
       if(repoNotice.aboutPendingCommit)parts.push(t('官方 ABOUT.md 有待预览内容|Official ABOUT.md update pending preview|公式 ABOUT.md に未公開の更新あり'))
       if(parts.length){
        banners.push(card(
         row(h('strong','',t('官方仓库与版本提示|Official repository & version notice|公式リポジトリ・バージョン通知')),h('span','stateTag warn',parts.join(' · '))),
         hint('仅提示与预览，不会自动发布关于正文或自动下载安装更新。|Notices and previews only; never auto-publishes About copy or auto-installs updates.|通知とプレビューのみです。自動公開・自動インストールは行いません。'),
         link('前往站点与代理查看|Open Site & Proxy|サイトとプロキシを開く','admin/site','outline')
        ))
       }
      }
     }
     if(showChecklist){
      const nextCard=card(
       row(
        h('strong','',t('接下来可以做什么|Next steps after setup|初期設定の次にできること')),
        btn('收起|Dismiss|閉じる',()=>{try{sessionStorage.setItem('drive.admin.checklist.hide','1')}catch{};lastAlertsSig='';dismissAlertCard(nextCard)},'end outline')
       ),
       hint('系统已就绪，您可以按需完成以下常用初始化事项：|Your drive is ready. You can continue with these common first steps:|システムは利用可能です。必要に応じて次の初期設定を行ってください。'),
       row(
        root()&&link('配置邮件渠道|Configure email|メール設定','admin/smtp','outline'),
        link('邀请用户|Invite users|ユーザーを招待','admin/invites','outline'),
        root()&&link('设置默认配额|Default quota|既定の容量','admin/auth','outline'),
        link('上传第一个文件|Upload first file|最初のファイルをアップロード','files','primary')
       )
      )
      banners.push(nextCard)
     }
     const alertFocusIn=alerts.contains(document.activeElement)
     alerts.replaceChildren(...banners.filter((x):x is Node=>x instanceof Node))
     if(alertFocusIn&&!alerts.contains(document.activeElement)&&!document.querySelector('dialog[open]')){
      ;(alerts.querySelector<HTMLElement>('button:not(:disabled)')||topRefreshBtn).focus({preventScroll:true})
     }
    }
    dashLoaded=true
    stats.replaceChildren(...buildMetrics(data,true))
    if(manual){
     const msg=t('仪表盘状态已刷新|Dashboard refreshed|ダッシュボードを更新しました')
     toast(msg)
     announceDash(msg)
    }
   }catch(e){
    if(signal?.aborted||ctrl.signal.aborted||mySeq!==dashSeq)return
    if(!dashLoaded){
     stats.replaceChildren(h('div','error',message(e)),btn(retry,async()=>{
      await loadDashboard(true)
      if(!signal?.aborted&&main.isConnected&&!document.querySelector('dialog[open]')&&(!document.activeElement||document.activeElement===document.body||!document.activeElement.isConnected)){
       topRefreshBtn.focus({preventScroll:true})
      }
     },'outline'))
    }else if(manual){
     const errMsg=t('刷新仪表盘失败：|Failed to refresh dashboard: |ダッシュボードの更新に失敗しました：')+message(e)
     toast(errMsg,true)
     announceDash(errMsg)
    }
   }finally{
    if(dashCtrl===ctrl)dashCtrl=null
   }
  }
  refreshView=()=>loadDashboard(true)
  void loadDashboard(false)
 }
 }
 if(key==='audit')main.append(lazyMount(async s=>(await lazyChunk(()=>import('./operations'))).audit(s),signal))
 if(key==='users')main.append(usersPanel(signal))
 if(key==='history')main.append(historyPanel(signal))
 if(key==='jobs')main.append(jobsRecords(signal,fn=>{refreshView=fn}))
 if(['links','pools','invites'].includes(key))main.append(records(key,signal))
 if(key==='pools')main.append(poolRulesAndGroupsCard(signal))
 if(key==='links')main.append(lazyMount(async s=>(await lazyChunk(()=>import('./operations'))).adminVisits(s),signal))
 if(key==='site')main.append(lazyMount(async s=>(await lazyChunk(()=>import('./pages'))).siteLogoCard(root(),s),signal))
 let mediaCacheRefresh:(()=>void)|undefined
 if(key==='media'){
  const mc=mediaCacheCard(signal)
  mediaCacheRefresh=()=>{void mc.refresh()}
  main.append(mc.el)
 }
 if(['auth','storage','media','performance','captcha','site','providers','smtp','access'].includes(key)||key==='links'&&root())main.append(settings(key,key==='media'?mediaCacheRefresh:undefined,signal))
 if(key==='storage')main.append(link(adminPages.pools,'admin/pools','outline'),settings('backup',undefined,signal),lazyMount(async s=>(await lazyChunk(()=>import('./operations'))).backups(s),signal))
 if(key==='site'){
 main.append(lazyMount(async ()=>(await lazyChunk(()=>import('./proxy'))).proxyDiagnostics('/admin/diagnose',undefined,saveProxyWarn,signal),signal))
 main.append(officialRepoCards(signal))
 main.append(link(adminPages.pages,'admin/pages','outline'))
 }
 if(key==='pages')main.append(publishing(signal))
 if(key==='smtp')main.append(lazyMount(async s=>(await lazyChunk(()=>import('./operations'))).smtpPanel(s),signal))
 return main
}
