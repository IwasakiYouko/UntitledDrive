// SPDX-License-Identifier: AGPL-3.0-only
import {ApiError, api, list, post, patch, response, type Data, type User} from './api'
import {hardwarePanel, hardwareProfileName, PROFILE_CONSERVATIVE, PROFILE_TARGET} from './hardware'
import {proxyDiagnostics, type ProxyDiagSummary} from './proxy'
import {
 appearance, back, brand, btn, card, div, facts, field, form, go, h, hint,
 img, input, labels, lang, logo, message, modal, row, size,
 state, statusName, syncTheme, t, title, validateDisplayNameInput, saveProxyWarn, readProxyWarn, clearProxyWarn, type Child
} from './ui'
export {saveProxyWarn, readProxyWarn, clearProxyWarn}

const stages=[
 '欢迎|Welcome|ようこそ',
 '创建超级管理员|Create administrator|管理者を作成',
 '站点与代理|Site and proxy|サイトとプロキシ',
 '默认存储池与环境|Storage and environment|既定ストレージと環境',
 '安全默认值|Security defaults|セキュリティ',
 '灾备|Recovery|災害復旧',
 '安装完成|Setup complete|セットアップ完了'
]
const progressSlot=['drive','setup','v1'].join('.')
const outcomeSlot=['drive','setup','outcome','v1'].join('.')
const next='下一步|Next|次へ'
const clear='重新开始|Start over|最初から'
const weakPasswordRe=/^(password[0-9]*|1234567890|qwertyuiop|.{0,1}123456789)$/i
const usernameRe=/^[\p{L}\p{N}_.-]{1,64}$/u
type BackupNumber='intervalHours'|'retainDays'
const runtime:Data & {backupInputs?:Partial<Record<BackupNumber,HTMLInputElement>>}={}
let saveTimer=0
let saveEpoch=0
let inflightProgressOp:Promise<void>=Promise.resolve()
function runProgressOp<T>(fn:()=>Promise<T>):Promise<T>{
 const run=inflightProgressOp.then(fn,fn)
 inflightProgressOp=run.then(()=>{},()=>{})
 return run
}
type Progress={step:number; siteName:string; registration:boolean; approval:boolean; backup:boolean; intervalHours:number; retainDays:number; hardwareProfile:string; benchSkipped:boolean}
const validHwProfile=(v:unknown)=>v===PROFILE_TARGET||v===PROFILE_CONSERVATIVE?v:''
export type FailedSetting={section:'auth'|'backup'; values:Data; error:string}
export type PendingSetupSync={
 desiredAuth:{registration:boolean; approval:boolean}
 desiredBackup:{enabled:boolean; intervalHours:number; retainDays:number}
 loginFailed?:boolean
 alreadyInstalled?:boolean
 firstBackupError?:string
 ts:number
}
type SetupOutcome={
 desiredAuth:{registration:boolean; approval:boolean}
 desiredBackup:{enabled:boolean; intervalHours:number; retainDays:number}
 backupEnabled:boolean
 backupQueued:boolean
 backupReadySnapshot?:boolean
 backupSnapshotId?:string
 firstBackupError?:string
 loginFailed:boolean
 loginError:string
 failedSettings:FailedSetting[]
 alreadyInstalled?:boolean
 reconciled?:boolean
 ts:number
}
// The wizard can remount (e.g. a language change) while the same tab is submitting.
let installPhase:'submitting'|SetupOutcome|null=null
let completionState:SetupOutcome|null=null
let pendingCompletionFocus=false
export function hasSetupCompletion(){return completionState!==null}
export function clearSetupCompletion(){completionState=null;pendingCompletionFocus=false}
function saveOutcome(out:SetupOutcome|null){
 try{
  if(!out){sessionStorage.removeItem(outcomeSlot);return}
  // Persist ONLY non-secret flags and wizard choices (never tokens, passwords, or admin credentials).
  const safe:SetupOutcome={
   desiredAuth:{registration:!!out.desiredAuth.registration,approval:!!out.desiredAuth.approval},
   desiredBackup:{
    enabled:!!out.desiredBackup.enabled,
    intervalHours:Number.isInteger(out.desiredBackup.intervalHours)?out.desiredBackup.intervalHours:24,
    retainDays:Number.isInteger(out.desiredBackup.retainDays)?out.desiredBackup.retainDays:14
   },
   backupEnabled:!!out.backupEnabled,
   backupQueued:!!out.backupQueued,
   backupReadySnapshot:!!out.backupReadySnapshot,
   ...(out.backupSnapshotId?{backupSnapshotId:String(out.backupSnapshotId)}:{}),
   ...(out.firstBackupError?{firstBackupError:String(out.firstBackupError)}:{}),
   loginFailed:!!out.loginFailed,
   loginError:String(out.loginError||''),
   failedSettings:Array.isArray(out.failedSettings)?out.failedSettings.filter(x=>x&&(x.section==='auth'||x.section==='backup')):[] ,
   alreadyInstalled:!!out.alreadyInstalled,
   ts:Number.isFinite(out.ts)?out.ts:Date.now()
  }
  sessionStorage.setItem(outcomeSlot,JSON.stringify(safe))
 }catch{}
}
function readStoredOutcome():SetupOutcome|null{
 let raw:string|null=null
 try{raw=sessionStorage.getItem(outcomeSlot)}catch{return null}
 if(!raw)return null
 try{
  const parsed=JSON.parse(raw)
  if(!parsed||typeof parsed!=='object'||!Number.isFinite(parsed.ts)||Date.now()-parsed.ts>3600000){
   try{sessionStorage.removeItem(outcomeSlot)}catch{}
   return null
  }
  return {
   desiredAuth:{registration:!!parsed.desiredAuth?.registration,approval:parsed.desiredAuth?.approval!==false},
   desiredBackup:{
    enabled:!!parsed.desiredBackup?.enabled,
    intervalHours:typeof parsed.desiredBackup?.intervalHours==='number'&&Number.isInteger(parsed.desiredBackup.intervalHours)&&parsed.desiredBackup.intervalHours>=1&&parsed.desiredBackup.intervalHours<=168?parsed.desiredBackup.intervalHours:24,
    retainDays:typeof parsed.desiredBackup?.retainDays==='number'&&Number.isInteger(parsed.desiredBackup.retainDays)&&parsed.desiredBackup.retainDays>=1&&parsed.desiredBackup.retainDays<=365?parsed.desiredBackup.retainDays:14
   },
   backupEnabled:!!parsed.backupEnabled,
   backupQueued:!!parsed.backupQueued,
   backupReadySnapshot:!!parsed.backupReadySnapshot,
   ...(typeof parsed.backupSnapshotId==='string'?{backupSnapshotId:parsed.backupSnapshotId}:{}),
   ...(typeof parsed.firstBackupError==='string'?{firstBackupError:parsed.firstBackupError}:{}),
   loginFailed:!!parsed.loginFailed,
   loginError:typeof parsed.loginError==='string'?parsed.loginError:'',
   failedSettings:Array.isArray(parsed.failedSettings)?parsed.failedSettings.filter((x:any)=>x&&(x.section==='auth'||x.section==='backup')):[] ,
   alreadyInstalled:!!parsed.alreadyInstalled,
   reconciled:false,
   ts:parsed.ts
  }
 }catch{
  try{sessionStorage.removeItem(outcomeSlot)}catch{}
  return null
 }
}
export function restoreSetupOutcome(){
 if(completionState||state.site.installed!==true)return
 const saved=readStoredOutcome()
 if(saved)completionState=state.user?.role==='superadmin'||saved.loginFailed?saved:{...saved,alreadyInstalled:true}
}
export function readPendingSetupSync():PendingSetupSync|null{
 const saved=readStoredOutcome()
 if(!saved)return null
 if(!saved.loginFailed&&!saved.alreadyInstalled&&!saved.failedSettings.length&&!saved.firstBackupError)return null
 return {
  desiredAuth:saved.desiredAuth,
  desiredBackup:saved.desiredBackup,
  loginFailed:saved.loginFailed,
  alreadyInstalled:saved.alreadyInstalled,
  firstBackupError:saved.firstBackupError,
  ts:saved.ts
 }
}
export function clearPendingSetupSync(){
 completionState=null
 saveOutcome(null)
}

function emptyProgress():Progress{
 return {step:0,siteName:'',registration:false,approval:true,backup:false,intervalHours:24,retainDays:14,hardwareProfile:'',benchSkipped:false}
}
function readProgress():{data:Progress; restored:boolean}{
 const initial=emptyProgress()
 let raw:string|null=null
 try{raw=sessionStorage.getItem(progressSlot)}catch{return {data:initial,restored:false}}
 if(!raw)return {data:initial,restored:false}
 try{
  const saved=JSON.parse(raw)
  if(!saved||!Number.isFinite(saved.expires)||saved.expires<Date.now()||!Number.isInteger(saved.step)||saved.step<0||saved.step>5){
   try{sessionStorage.removeItem(progressSlot)}catch{}
   return {data:initial,restored:false}
  }
  initial.step=saved.step
  if(typeof saved.siteName==='string')initial.siteName=Array.from(saved.siteName.trim()).slice(0,80).join('')
  if(typeof saved.registration==='boolean')initial.registration=saved.registration
  if(typeof saved.approval==='boolean')initial.approval=saved.approval
  if(typeof saved.backup==='boolean')initial.backup=saved.backup
  if(typeof saved.intervalHours==='number'&&Number.isInteger(saved.intervalHours)&&saved.intervalHours>=1&&saved.intervalHours<=168)initial.intervalHours=saved.intervalHours
  if(typeof saved.retainDays==='number'&&Number.isInteger(saved.retainDays)&&saved.retainDays>=1&&saved.retainDays<=365)initial.retainDays=saved.retainDays
  initial.hardwareProfile=validHwProfile(saved.hardwareProfile)
  if(typeof saved.benchSkipped==='boolean')initial.benchSkipped=saved.benchSkipped
  return {data:initial,restored:initial.step>0||!!initial.siteName||!!initial.hardwareProfile}
 }catch{
  try{sessionStorage.removeItem(progressSlot)}catch{}
  return {data:initial,restored:false}
 }
}
export function forgetInstallation(){
 if(saveTimer){clearTimeout(saveTimer);saveTimer=0}
 saveEpoch++
 for(const k of Object.keys(runtime))delete runtime[k]
 try{sessionStorage.removeItem(progressSlot)}catch{}
}
function numberField(name:BackupNumber,label:string,value:number,min:number,max:number){
 // A number input may expose '' for an unfinished edit. Keep the editor, not just its value.
 const draft=runtime.backupInputs?.[name]
 if(draft){
  draft.removeAttribute('aria-describedby')
  return field(label,draft,true)
 }
 const e=input(name,'number',value);e.min=String(min);e.max=String(max)
 return field(label,e,true)
}
function checkAdminPassword(pw:string,u:string,e:string,d:string){
 const chars=[...pw].length
 const lenOk=chars>=10&&chars<=128
 const low=pw.toLowerCase()
 const notSame=!!pw&&low!==u.trim().toLowerCase()&&(!e.trim()||low!==e.trim().toLowerCase())&&(!d.trim()||low!==d.trim().toLowerCase())
 const notWeak=!!pw&&!weakPasswordRe.test(pw)
 return {lenOk,notSame,notWeak,ok:lenOk&&notSame&&notWeak}
}
function confirmSkipBackup():Promise<boolean>{
 return new Promise(resolve=>{
  let decided=false
  const finish=(ok:boolean)=>{if(decided)return;decided=true;d.close();resolve(ok)}
  const d=modal(
   '确认暂不开启备份|Continue without backups?|バックアップなしで続行しますか？',
   h('p','wrap',t('不开启定期备份时，误删或数据库损坏可能无法恢复。安装完成后仍可在「管理后台 -> 存储与灾备」随时开启，且仪表盘会持续显示提醒。确定继续吗？|Without scheduled backups, accidental deletion or database loss may be unrecoverable. You can enable backups later in Admin → Storage and recovery, and a reminder will stay visible on the dashboard. Continue anyway?|定期バックアップを有効にしない場合、誤削除や障害時に復旧できない可能性があります。後から管理画面「ストレージと復旧」で有効にでき、ダッシュボードに警告が表示されます。続行しますか？')),
   row(
    btn('返回选择|Go back|戻る',()=>finish(false),'outline'),
    btn('暂不开启并继续安装|Skip backups and install|バックアップなしで続行',()=>finish(true),'danger')
   )
  )
  d.addEventListener('close',()=>{if(!decided){decided=true;resolve(false)}},{once:true})
 })
}
function secretInputRow(el:HTMLInputElement){
 const toggle=btn('◉',()=>{el.type=el.type==='password'?'text':'password';toggle.setAttribute('aria-pressed',String(el.type==='text'))},'icon','显示或隐藏内容|Show or hide value|表示切替')
 toggle.setAttribute('aria-pressed','false')
 return row(el,toggle)
}
function leaveSetup(dest:string){
 const out=completionState
 completionState=null
 if(out&&!out.loginFailed&&!out.alreadyInstalled&&!out.failedSettings.length&&!out.firstBackupError)saveOutcome(null)
 if(location.pathname!=='/'||location.search)history.replaceState(null,'','/')
 go(dest)
}
function navBtn(label:string,dest:string,cls=''){
 return btn(label,()=>leaveSetup(dest),cls)
}
type EnvCheck={
 id:string
 level:'blocking'|'advisory'
 status:'pass'|'fail'|'warn'|'unknown'
 code:string
 facts?:Data
}
function envCheckList(checks:Data|undefined):EnvCheck[]{
 return Array.isArray(checks?.checks)?(checks!.checks as EnvCheck[]):[]
}
function isEnvReady(checks:Data|undefined):boolean{
 const list=envCheckList(checks)
 return checks?.ready===true&&list.length>0&&!list.some(c=>c&&c.level==='blocking'&&c.status!=='pass')
}
function hasMountLostCheck(checks:Data|undefined):boolean{
 return envCheckList(checks).some(c=>c&&c.id==='storage_separation'&&c.level==='blocking'&&c.status!=='pass'&&c.code==='mount_lost')
}
const tokenExpiredMsg='无法验证安装令牌。请返回第 1 步，使用服务器最新启动日志中的令牌重新验证。验证成功后会清空管理员草稿，管理员资料和密码需重新填写。|Could not verify the setup token. Return to step 1 and use the token from the latest server startup log. Successful verification clears your administrator draft. You’ll need to re-enter your administrator details and password.|セットアップトークンを確認できません。ステップ1に戻り、サーバーの最新の起動ログにあるトークンで再確認してください。確認に成功すると管理者情報の下書きが消去されるため、管理者情報とパスワードの再入力が必要です。'
function setupPoolNames(raw:unknown):string[]{
 if(!Array.isArray(raw))return []
 const out:string[]=[]
 for(const item of raw){
  if(item&&typeof item==='object'){
   const rec=item as Data
   const idStr=String(rec.id||'').trim()
   const nameStr=String(rec.name||'').trim()
   const lbl=idStr==='default'&&(!nameStr||nameStr==='default')?t('默认存储池|default pool|既定ストレージプール'):(nameStr||idStr)
   if(lbl)out.push(lbl)
  }else if(typeof item==='string'&&item.trim()){
   out.push(item.trim()==='default'?t('默认存储池|default pool|既定ストレージプール'):item.trim())
  }
 }
 return out
}
function setupBackupSameDiskCopy(code:string,f:Data):string{
 const names=setupPoolNames(f.sameDiskPools)
 const sameState=f.sameDiskAsState===true||f.sameDiskAsFast===true||code==='same_fs_as_state'
 const stateLabel=f.sameDiskAsState===true&&f.sameDiskAsFast===true
  ?'DRIVE_STATE / FAST_DIR'
  :f.sameDiskAsFast===true&&f.sameDiskAsState!==true
   ?'FAST_DIR'
   :'DRIVE_STATE'
 const l=lang()
 if(!names.length&&sameState){
  if(l==='en')return `Backup directory is on a different filesystem from checked local file pools, but shares the same filesystem as program state (${stateLabel}). If that system drive fails, program state and backups are lost together; mount backups on an independent physical drive and back up the master key offline.`
  if(l==='ja')return `バックアップ先は確認済みローカルファイルプールとは別ですが、プログラム状態領域（${stateLabel}）と同一ファイルシステムです。システムディスク故障時に状態とバックアップが同時に失われるため、独立した物理ディスクへの配置とマスターキーの別保管を推奨します。`
  return `备份目录虽与已核验本地文件存储池位于不同文件系统，但与程序状态目录（${stateLabel}）位于同一文件系统。若该系统盘故障，程序状态与备份将同时受损；建议将备份挂载到独立物理硬盘，并另行离线保管主密钥。`
 }
 if(names.length&&sameState){
  const joined=names.join(' / ')
  if(l==='en')return `Backup directory shares the same filesystem as program state (${stateLabel}) and local storage pool(s) (${joined}): same-disk copies protect against accidental deletion only, not failure of that drive.`
  if(l==='ja')return `バックアップ先はプログラム状態領域（${stateLabel}）およびローカルストレージプール（${joined}）と同一ファイルシステムです。誤操作のみ防げますが、該当ディスクの故障は防げません。`
  return `备份目录与程序状态目录（${stateLabel}）及本地存储池（${joined}）位于同一文件系统：同盘只能防误操作，无法防止该硬盘整盘故障。`
 }
 if(names.length){
  const joined=names.join(' / ')
  if(l==='en')return `Backup directory is usable, but shares the same filesystem as local storage pool(s) (${joined}): same-disk copies protect against accidental deletion only, not failure of that drive.`
  if(l==='ja')return `バックアップ先は利用可能ですがローカルストレージプール（${joined}）と同一ファイルシステムです。誤操作のみ防げますが、該当ディスクの故障は防げません。`
  return `备份目录可用，但与本地存储池（${joined}）位于同一文件系统：同盘只能防误操作，无法防止该硬盘整盘故障。`
 }
 return t('备份目录可用，但与本地存储池位于同一文件系统：同盘只能防误操作，无法防止整盘故障。建议后续将备份挂载到独立硬盘或外部存储。|Backup directory is usable, but shares the same filesystem as a local storage pool: same-disk copies protect against accidental deletion only, not disk failure. Mount a separate drive when possible.|バックアップ先は利用可能ですがローカルストレージプールと同一ファイルシステムです。同一ディスクでは誤操作のみ防げますが、ディスク故障は防げません。')
}
function setupBackupUnknownCopy(f:Data):string{
 const names=setupPoolNames(f.unknownPools)
 const stateUnknown=f.stateUnknown===true
 const l=lang()
 if(names.length&&stateUnknown){
  const joined=names.join(' / ')
  if(l==='en')return `Separation unconfirmed: program state (DRIVE_STATE/FAST_DIR) and local storage pool(s) (${joined}) have mount anomalies or unreadable filesystem stats. Do not assume separation; verify actual host mounts.`
  if(l==='ja')return `分離状態未確認：プログラム状態領域（DRIVE_STATE/FAST_DIR）およびローカルストレージプール（${joined}）にマウント異常または情報取得失敗があります。分離済みとはみなさずホスト側でマウントを確認してください。`
  return `分盘状态未确认：程序状态目录（DRIVE_STATE/FAST_DIR）及本地存储池（${joined}）当前挂载异常或无法获取有效文件系统信息，请勿视为备份已与主程序或用户文件分开，请在宿主机核实实际挂载盘位。`
 }
 if(names.length){
  const joined=names.join(' / ')
  if(l==='en')return `Separation unconfirmed: local storage pool(s) (${joined}) have a mount anomaly or unreadable filesystem stats. Do not assume backups are separated from user files; verify actual host mounts.`
  if(l==='ja')return `分離状態未確認：ローカルストレージプール（${joined}）はマウント異常またはファイルシステム情報を取得できません。分離済みとはみなさずホスト側でマウントを確認してください。`
  return `分盘状态未确认：本地存储池（${joined}）当前挂载异常或无法获取有效文件系统信息，请勿视为备份已与用户文件分开，请在宿主机核实实际挂载盘位。`
 }
 if(stateUnknown){
  return t('分盘状态未确认：无法读取程序状态目录（DRIVE_STATE/FAST_DIR）的文件系统信息，请勿视为备份已与主程序盘分开，请在宿主机核实实际挂载盘位。|Separation unconfirmed: filesystem stats for program state (DRIVE_STATE/FAST_DIR) could not be read. Do not assume backups are separated from the system drive; verify actual host mounts.|分離状態未確認：プログラム状態領域（DRIVE_STATE/FAST_DIR）のファイルシステム情報を取得できません。システムディスクと分離済みとはみなさずホスト側でマウントを確認してください。')
 }
 return t('备份目录已通过基础校验，但备份目录、程序状态目录或本地存储池当前挂载异常或无法获取有效文件系统信息，无法确认是否分离（已标记为未知，请勿视为已分盘，请在宿主机核实实际挂载）。|Backup directory passed basic checks, but the backup directory, program state, or local storage pools have a mount anomaly or unreadable filesystem stats, so separation cannot be confirmed (marked unknown; do not assume separation, verify host mounts).|バックアップ先の基本確認は通過しましたが、バックアップ先・状態領域・ローカルストレージプールにマウント異常があるか情報を取得できないため分離状態は不明です（分離済みとはみなさずホストで確認してください）。')
}
function backupCheckDetail(code:string,f:Data):string{
 const hasUnknown=(Array.isArray(f.unknownPools)&&f.unknownPools.length>0)||f.stateUnknown===true
 switch(code){
  case 'separate_fs':
   return t('独立备份目录权限与路径均已通过核验，且与程序状态目录及已检测本地存储池位于不同文件系统挂载点（仅证明文件系统设备号不同，无法单独证明独立物理硬盘；同盘多分区或 LVM 亦会显示为不同文件系统，请在宿主机核实），可在第 6 步开启定期备份。|Isolated backup directory is valid and on a distinct filesystem mount from program state and checked local storage pools (proves distinct filesystem device IDs only, not separate physical drives—partitions or LVM on one disk look the same; verify on the host). Scheduled backups can be enabled in step 6.|独立バックアップ先の権限・パスを確認済みで、状態領域および確認済みローカルプールとは別のファイルシステムにマウントされています（デバイス番号の違いのみを示し、独立物理ディスク自体は証明できないためホストで確認してください）。ステップ6で定期バックアップを有効にできます。')
  case 'same_fs_as_bulk':
  case 'same_fs_as_state':
   return setupBackupSameDiskCopy(code,f)+(hasUnknown?' '+setupBackupUnknownCopy(f):'')
  case 'not_configured':
   return t('未配置 DRIVE_BACKUP 环境变量，第 6 步暂无法开启定期备份。可在宿主机挂载独立 0700 目录并配置 DRIVE_BACKUP 重启服务后重新检查，或安装完成后再开启。|DRIVE_BACKUP is not configured; backups cannot be enabled in step 6 yet. Mount a separate 0700 directory, set DRIVE_BACKUP, restart, and re-check, or enable backups after setup.|DRIVE_BACKUP が未設定のためステップ6では有効化できません。独立した0700ディレクトリを設定し再起動後に再チェックするか、完了後に有効にしてください。')
  case 'permissions':
   return t('备份目录权限过宽（当前 '+(f.mode||'—')+'），必须为仅属主可访问的 0700 且属主与服务运行用户一致。请在宿主机执行 chmod 0700 后点击「重新检查环境」。|Backup directory permissions ('+(f.mode||'—')+') are too permissive; it must be 0700 owned by the service user. Run chmod 0700 on the host and re-check.|バックアップ先の権限（'+(f.mode||'—')+'）が広すぎます。サービス実行ユーザー所有の0700に修正してから再チェックしてください。')
  case 'overlap':
   return t('备份目录与状态目录或默认数据目录存在嵌套或重叠，无法用作独立备份目录。请改为互不重叠的目录并重启服务后重新检查。|Backup directory overlaps with DRIVE_STATE or BULK_DIR and cannot be used as an isolated backup target. Configure a non-overlapping directory, restart, and re-check.|バックアップ先が状態領域またはデータ領域と重複しています。独立した別ディレクトリへ変更して再起動後に再チェックしてください。')
  case 'mount_lost':
   return t('备份目录（DRIVE_BACKUP）的挂载设备在运行期发生变化，服务端已阻止访问与写入以防误写父盘。请核查宿主机与容器挂载并恢复原挂载后点击「重新检查环境」（若确已更换挂载设备，请确认后重启服务）。|The backup directory (DRIVE_BACKUP) mount device changed at runtime; access and writes are blocked to prevent writing onto the parent disk. Restore the original mount and click Re-run environment check (or confirm the intended mount and restart the service).|バックアップ先（DRIVE_BACKUP）のマウントデバイスが実行中に変化したため、親ディスクへの誤書き込みを防ぐためアクセスと書き込みを遮断しました。元のマウントを復旧して「環境を再チェック」してください（新しいマウントへ変更した場合は確認後にサービスを再起動してください）。')
  case 'invalid_path':
  case 'not_dir':
  case 'unreadable':
   return t('DRIVE_BACKUP 不是有效的宿主机绝对目录或当前服务用户不可读取。请核查容器挂载、目录存在性与属主权限后点击「重新检查环境」。|DRIVE_BACKUP is not a valid readable directory for the service user. Check the mount, directory path, and ownership, then re-check.|DRIVE_BACKUP が有効なディレクトリでないか読み取れません。マウントと所有権を確認して再チェックしてください。')
  default:
   return setupBackupUnknownCopy(f)
 }
}
function setupPoolSize(bytes:unknown):string{
 if(typeof bytes!=='number'||!Number.isFinite(bytes)||bytes<0)return t('无法确认|Unknown|確認できません')
 if(bytes<10_000_000)return bytes.toLocaleString(lang())+' B'
 return (bytes/1_000_000_000).toLocaleString(lang(),{maximumFractionDigits:2})+' GB'
}
function envCheckCopy(item:EnvCheck):{label:string; factsText:string; detail:string}{
 const f=(item.facts&&typeof item.facts==='object'?item.facts:{}) as Data
 const strList=(v:unknown)=>Array.isArray(v)?v.map(String).filter(Boolean):[]
 switch(item.id){
  case 'database':{
   const parts:string[]=[]
   if(f.pgVersion)parts.push('PostgreSQL '+String(f.pgVersion))
   if(typeof f.schemaVersion==='number')parts.push(t('基础迁移|Schema|スキーマ')+': v'+f.schemaVersion+'/4')
   if(typeof f.storageRevision==='number')parts.push(t('存储迁移|Storage rev|ストレージ版')+': v'+f.storageRevision+'/'+(typeof f.expectedStorageRevision==='number'?f.expectedStorageRevision:23))
   return {
    label:t('数据库与迁移状态|Database and migrations|データベースとマイグレーション'),
    factsText:parts.join(' · '),
    detail:item.code==='ok'
     ?t('本地 PostgreSQL 连接正常且当前首版全部迁移均已就绪。|Local PostgreSQL connection and all first-release migrations are ready.|ローカル PostgreSQL の接続と初回マイグレーションはすべて完了しています。')
     :t('数据库迁移不完整或无法读取版本。请检查服务器启动日志与 PostgreSQL 状态，修复并重启服务后点击「重新检查环境」。|Database migrations are incomplete or version info is unavailable. Inspect server startup logs and PostgreSQL, fix and restart, then re-check.|データベースのマイグレーションが未完了です。起動ログと PostgreSQL を確認して修正・再起動後、再チェックしてください。')
   }
  }
  case 'master_key':{
   const factsText=f.mode?t('权限|Mode|権限')+': '+String(f.mode):''
   let detail=''
   if(item.code==='ok')detail=t('主密钥可读、权限为私密文件且与当前数据库记录匹配。|Master key is readable with private permissions and matches the database installation record.|マスターキーは適切な権限で読み取り可能であり、データベース記録と一致しています。')
   else if(item.code==='missing')detail=t('状态目录缺少 master.key。请恢复原实例的主密钥文件（0600）或检查状态目录挂载后重新检查，切勿用新密钥覆盖已有数据库。|master.key is missing from the state directory. Restore the original 0600 key file or fix the state mount and re-check; never overwrite an existing database with a new key.|状態ディレクトリに master.key が見つかりません。元の0600キーを復元またはマウントを確認して再チェックしてください。')
   else if(item.code==='permissions')detail=t('master.key 不是普通文件或权限过宽（须 0600）。请在宿主机调整权限并确认属主与服务运行用户一致后重新检查。|master.key is not a regular file or has overly broad permissions (must be 0600). Fix file mode and ownership on the host, then re-check.|master.key の形式または権限（0600必須）が不正です。権限と所有者を修正して再チェックしてください。')
   else if(item.code==='mismatch')detail=t('master.key 与当前数据库记录的 key_id 不匹配。请挂回原实例对应的 master.key（或在全新部署时确认未误连旧库）后重启服务并重新检查。|master.key does not match the database key_id. Restore the matching master.key (or confirm you did not attach an existing database on fresh install), restart, and re-check.|master.key がデータベースの key_id と一致しません。対応するキーを戻すか接続先DBを確認して再起動後に再チェックしてください。')
   else if(item.code==='state_env_unset')detail=t('运行环境未提供状态目录变量，未能核验磁盘上的 master.key 文件，已如实标记为未知而非通过。|State directory variable is unset in this process, so on-disk master.key could not be verified (marked unknown, not passed).|状態ディレクトリの環境変数が未設定のためディスク上の master.key を検証できません（不明として表示）。')
   else detail=t('无法读取主密钥。请检查状态目录挂载、目录权限与服务运行 UID/GID 后重新检查。|Master key could not be read. Check the state mount, directory permissions, and service UID/GID, then re-check.|マスターキーを読み取れません。マウント・権限・実行UID/GIDを確認して再チェックしてください。')
   return {label:t('主密钥（master.key）|Master key (master.key)|マスターキー（master.key）'),factsText,detail}
  }
  case 'default_sentinel':{
   const parts:string[]=[]
   if(f.poolStatus)parts.push(t('池状态|Pool status|状態')+': '+statusName(String(f.poolStatus)))
   if(typeof f.sentinelOk==='boolean')parts.push(t('哨兵 .drive|Sentinel .drive|マーカー .drive')+': '+t(f.sentinelOk?'匹配|Matched|一致':'异常|Mismatch/Missing|不一致・欠損'))
   let detail=''
   if(item.code==='ok')detail=t('默认存储池处于活跃状态，且 default/.drive 哨兵与数据库记录一致。注意：目录可写与哨兵匹配仅确认当前目录读写及标识一致，不能单独证明独立物理数据盘已挂载，请结合下方挂载隔离项并在宿主机核实实际挂载。|Default storage pool is active and its default/.drive sentinel matches the database. Note: writability and sentinel match only confirm directory access and pool identity—they do not by themselves prove a separate physical data disk is mounted; check mount isolation below and verify host mounts.|既定ストレージプールは有効で、default/.drive マーカーがデータベースと一致しています。注意：書き込み可否とマーカー一致はディレクトリ権限と識別子のみを確認するもので、独立した物理データディスクのマウント自体は証明しません。下のマウント分離項目とホスト側のマウントも確認してください。')
   else if(item.code==='sentinel_missing'||item.code==='sentinel_mismatch')detail=t('默认存储池目录缺少 .drive 哨兵或内容不匹配（常见于数据盘未挂载、挂错目录或被误删）。请检查 BULK_DIR 挂载并恢复原目录后点击「重新检查环境」；不要手工伪造哨兵。|The default/.drive sentinel is missing or does not match the database (often caused by an unmounted or wrong data volume). Check the BULK_DIR mount, restore the original directory, and re-check; do not fabricate a sentinel.|default/.drive マーカーが見つからないか一致しません（データディスクの未マウント等が原因です）。BULK_DIR のマウントを確認して再チェックしてください。')
   else detail=t('默认存储池记录缺失或非活跃状态。请排查数据库与启动日志后点击「重新检查环境」。|Default storage pool record is missing or not active. Check the database and startup logs, then re-check.|既定ストレージプールの登録が欠損または非アクティブです。DBと起動ログを確認して再チェックしてください。')
   return {label:t('默认存储池与哨兵（.drive）|Default pool and sentinel (.drive)|既定プールとマーカー（.drive）'),factsText:parts.join(' · '),detail}
  }
  case 'storage_separation':{
   const parts:string[]=[]
   if(f.bulkFs)parts.push(t('数据盘 FS|Bulk FS|データFS')+': '+String(f.bulkFs))
   if(f.stateFs)parts.push(t('状态盘 FS|State FS|状態FS')+': '+String(f.stateFs))
   if(typeof f.free==='number')parts.push(t('剩余空间|Free|空き')+': '+setupPoolSize(f.free))
   if(typeof f.writable==='number')parts.push(t('可写空间|Writable|書込可能')+': '+setupPoolSize(f.writable))
   if(f.mountStatus)parts.push(statusName(String(f.mountStatus)))
   let detail=''
   if(item.code==='separate_fs')detail=t('程序状态目录（DRIVE_STATE）与默认文件目录（BULK_DIR/default）位于不同文件系统挂载点，文件系统与可用空间均已读取。注意：容器仅能确认二者属于不同文件系统，无法单独证明已分别挂载在独立的物理 SSD 与 HDD 上（同盘不同分区或 LVM 也会显示为不同文件系统），实际盘位请在宿主机核实。|Program state (DRIVE_STATE) and default file storage (BULK_DIR/default) reside on distinct filesystem mounts, and space stats were read. Note: container checks only prove different filesystems, not separate physical SSD vs HDD drives (separate partitions or LVM on one disk look the same); verify actual host disks.|プログラム状態領域（DRIVE_STATE）と既定ファイル領域（BULK_DIR/default）は別のファイルシステムにマウントされています。注意：コンテナ単体ではファイルシステムの違いのみ確認でき、物理的に独立した SSD と HDD であること（同一ディスクの別パーティションや LVM との区別）は証明できないため、ホスト側で実ディスクを確認してください。')
   else if(item.code==='same_fs_as_state')detail=t('同文件系统提示：程序状态目录（DRIVE_STATE）与默认文件目录（BULK_DIR/default）当前位于同一文件系统，容器无法区分这是有意的单盘部署，还是计划分盘但数据盘未挂载/挂错路径。若您计划单盘部署可继续；若您计划将程序放 SSD、用户文件放独立 HDD，继续安装后用户文件会写入与状态目录相同的磁盘，请先在宿主机核对数据盘挂载并重新检查。|Same-filesystem notice: program state (DRIVE_STATE) and default file storage (BULK_DIR/default) currently share the same filesystem. Container checks cannot tell an intentional single-disk setup apart from an intended split-disk setup whose data disk is unmounted or mispointed. Continue if single-disk is intended; if you intended SSD for state and a separate HDD for user files, continuing will write user files onto the same disk as state—verify host mounts and re-check first.|同一ファイルシステム注意：プログラム状態領域（DRIVE_STATE）と既定ファイル領域（BULK_DIR/default）が同じファイルシステム上にあります。コンテナ単体では意図した単一ディスク構成か、データディスク未マウント・設定誤りかを区別できません。単一ディスク構成なら続行できますが、SSD（状態）と独立HDD（ファイル）の分離を予定している場合はこのまま進めると同一ディスクへ書き込まれるため、先にホストのマウントを確認して再チェックしてください。')
   else if(item.code==='mount_lost')detail=t('默认文件目录（BULK_DIR/default）的挂载设备在运行期发生变化，服务端已阻断写入以防数据静默落入父文件系统。请核查宿主机数据盘挂载与容器绑定挂载并恢复后点击「重新检查环境」。|The mounted filesystem device for BULK_DIR/default changed at runtime, so writes are blocked to prevent silent fallback to the parent filesystem. Verify and restore host and container bind mounts, then click Re-run environment check.|既定ファイル領域（BULK_DIR/default）のマウントデバイスが実行中に変化したため、親ファイルシステムへの誤書き込みを防ぐため遮断しました。ホストとコンテナのマウントを復旧してから「環境を再チェック」を実行してください。')
   else if(item.code==='low_writable_space')detail=t('扣除系统 10% 预留安全空间后，默认存储池当前可写空间为 0。请释放磁盘空间或扩容后重新检查，否则后续上传将被拒绝。|After the built-in 10% safety reserve, writable space on the default pool is 0. Free or expand disk space and re-check before regular uploads.|10%の安全予約領域を除くと書き込み可能容量が0です。空き容量を確保してから再チェックしてください。')
   else if(item.code==='stat_failed')detail=t('无法读取默认存储目录的文件系统状态。请检查 BULK_DIR 挂载点、目录存在性与 0700 权限后点击「重新检查环境」。|Could not read filesystem statistics for the default storage directory. Verify the BULK_DIR mount and 0700 permissions, then re-check.|既定ストレージのファイルシステム情報を取得できません。BULK_DIR マウントと0700権限を確認して再チェックしてください。')
   else detail=t('未能获取状态目录（DRIVE_STATE）所在文件系统，无法确认程序状态目录与默认文件目录（BULK_DIR/default）是否位于不同挂载点（已如实标记为未知，不推定为分盘成功或掉盘）。|Could not inspect the state directory (DRIVE_STATE) filesystem to confirm whether program state and default file storage (BULK_DIR/default) use separate mounts (marked unknown—neither split-disk success nor disk loss is assumed).|状態領域（DRIVE_STATE）のファイルシステムを取得できないため、既定ファイル領域（BULK_DIR/default）とのマウント分離は確認できません（不明として表示し、分離成功ともディスク喪失ともみなしていません）。')
   return {label:t('文件系统、空间与挂载隔离|Filesystem, space, and mount isolation|ファイルシステム・容量・マウント分離'),factsText:parts.join(' · '),detail}
  }
  case 'disk_media_and_benchmark':{
   const bulkMedia=String(f.bulkMedia||'unknown')
   const fastCfg=f.fastConfigured===true
   const fastMedia=String(f.fastMedia||'unknown')
   const mediaText=(m:string)=>m==='ssd'?'SSD':m==='hdd'?'HDD':t('未知|Unknown|不明')
   const parts:string[]=[
    'BULK_DIR: '+mediaText(bulkMedia),
    'FAST_DIR: '+(fastCfg?mediaText(fastMedia):t('未配置|Unconfigured|未設定'))
   ]
   if(item.code==='benchmark_completed')parts.push(t('基准：已完成|Benchmark: completed|計測：完了'))
   else if(item.code==='benchmark_running')parts.push(t('基准：进行中|Benchmark: running|計測：実行中'))
   else if(item.code==='benchmark_fallback')parts.push(t('基准：失败/取消（保守回退）|Benchmark: fallback|計測：失敗/中止（保守回退）'))
   else if(item.code==='benchmark_skipped')parts.push(t('基准：已跳过|Benchmark: skipped|計測：スキップ'))
   else parts.push(t('基准：未执行|Benchmark: not run|計測：未実行'))
   let detail=''
   if(item.code==='benchmark_completed')detail=t('已完成受控磁盘基准测试并清理 .bench/ 专用临时文件，下方已按实测结果推荐硬件档案。|Disk benchmark completed and .bench/ scratch files cleaned; hardware profile recommendation is ready below.|ディスクベンチマークが完了し .bench/ 一時ファイルを削除しました。下で推奨プロファイルを確認できます。')
   else if(item.code==='benchmark_running')detail=t('磁盘基准测试正在后台执行，请等待完成或点击「取消测速」后再推进。|Disk benchmark is currently running; wait for completion or cancel before continuing.|ディスクベンチマークを実行中です。完了を待つか中止してから進んでください。')
   else if(item.code==='benchmark_fallback')detail=t('最近一次基准测试未完成（超时、失败或已取消），已自动回退保守默认值（HDD 85 IOPS、并发流 4），不阻断安装，安装后可在「性能与硬件（A11）」重测。|Latest benchmark did not finish (timeout, error, or cancelled); conservative defaults (HDD 85 IOPS, 4 streams) apply without blocking setup. Re-test anytime in Hardware (A11).|直前の計測が完了しなかったため保守的デフォルト（85 IOPS・4ストリーム）へフォールバックしました（A11で再計測可能）。')
   else if(item.code==='benchmark_skipped')detail=t('已选择跳过约 60 秒磁盘基准，系统按当前检测结果或保守默认值选档（安装后可在 A11 随时补测）。|Disk benchmark skipped; profile is chosen from detected specs or conservative defaults (re-test anytime in A11).|ベンチマークをスキップしました。検出値または保守的デフォルトで設定します（A11で後から計測可能）。')
   else detail=t('普通环境自检绝不自动触发磁盘测速。您可在下方硬件面板手动启动约 60 秒受控测速，或直接跳过并采用检测/保守默认值（不阻断安装）。|Ordinary environment checks never auto-run disk benchmarks. Start the optional ~60s benchmark below or skip to use detected/conservative defaults without blocking setup.|通常の環境チェックではディスク計測を自動実行しません。下のハードウェアパネルから任意の約60秒計測を開始するか、スキップして続行できます。')
   return {
    label:t('硬件介质识别与可选 60 秒基准（INS-04）|Disk media detection & optional 60s benchmark (INS-04)|媒体種別検出と任意の60秒ベンチマーク（INS-04）'),
    factsText:parts.join(' · '),
    detail
   }
  }
  case 'backup_dir':{
   const parts:string[]=[]
   if(f.backupFs)parts.push(t('备份盘 FS|Backup FS|バックアップFS')+': '+String(f.backupFs))
   if(typeof f.free==='number')parts.push(t('剩余空间|Free|空き')+': '+size(f.free))
   if(f.mode)parts.push(t('权限|Mode|権限')+': '+String(f.mode))
   return {
    label:t('独立备份目录（DRIVE_BACKUP）|Isolated backup directory (DRIVE_BACKUP)|独立バックアップ先（DRIVE_BACKUP）'),
    factsText:parts.join(' · '),
    detail:backupCheckDetail(item.code,f)
   }
  }
  case 'media_tools':{
   const avail=strList(f.available),miss=strList(f.missing),offMiss=strList(f.officeMissingTools)
   const parts:string[]=[]
   if(avail.length)parts.push(t('已检测到|Found|検出済み')+': '+avail.join(', '))
   if(miss.length)parts.push(t('未安装|Missing|未導入')+': '+miss.join(', '))
   if(f.officeRuntimeStatus==='unavailable'){
    parts.push(t('Office 隔离预览：当前不可用|Office isolated preview: unavailable|Office 隔離プレビュー：利用不可')+(offMiss.length?' ('+offMiss.join(', ')+')':''))
   }else if(f.officeRuntimeStatus==='unverified'){
    parts.push(t('Office 隔离预览：仅检测到文件，未实测验证|Office isolated preview: binaries found, unverified|Office 隔離プレビュー：ファイル検出済み・未検証'))
   }
   return {
    label:t('媒体与备份辅助工具|Media and backup helper tools|メディア・バックアップ補助ツール'),
    factsText:parts.join(' · '),
    detail:item.code==='all_present'
     ?t('已检测到各辅助工具的可执行文件；注意仅凭文件存在不能证明容器命名空间或 Office 隔离转换已实测通过。|Helper executables were found on disk; binary presence alone does not prove container user namespaces or isolated Office conversion are verified.|補助ツールの実行ファイルを検出しました。存在確認のみであり、コンテナ名前空間や Office 隔離変換の動作検証完了を意味しません。')
     :item.code==='optional_missing'
      ?t('未安装的工具不影响基础网盘上传与下载，但会影响对应视频/文档预览、转码或物理备份命令；当前默认最小运行镜像不含文档转换组件，Office 在线预览暂不可用（用户将按权限引导下载查看，安装后可在后台「媒体与预览」核查或关闭开关）。|Missing tools do not block basic drive storage, but affect media/Office preview or physical backup commands. The default minimal image omits document conversion tools so Office online preview is currently unavailable (users are guided to download when permitted; review or toggle in Media and preview after setup).|未導入ツールがあっても基本保存は可能ですが、対応する変換・Office プレビューに影響します。既定の最小イメージには文書変換ツールが含まれないため Office プレビューは利用不可です（設定完了後に「メディア」で確認・切替可能）。')
      :t('当前未能检测辅助工具列表（已标记为未知）。|Helper tools could not be inspected (marked unknown).|補助ツールを確認できませんでした（不明）。')
   }
  }
  case 'env_switches':{
   const ignored=strList(f.ignored)
   return {
    label:t('启动环境变量（禁止功能开关）|Startup environment variables (no feature switches)|起動環境変数（機能スイッチ禁止）'),
    factsText:ignored.length?t('已忽略变量名|Ignored variable names|無視された変数名')+': '+ignored.join(', '):'',
    detail:ignored.length
     ?t('检测到未识别或疑似功能开关的 DRIVE_* 环境变量，已按启动契约忽略（不读取其值）：请在管理后台设置，并从启动环境移除多余变量后重新检查。|Unrecognized DRIVE_* variables were detected and ignored (values are never read): configure features in Administration instead and remove unused variables.|未定義の DRIVE_* 環境変数を検出し無視しました（値は読み取りません）。機能設定は管理画面で行い、不要な環境変数を削除してください。')
     :t('未检测到多余的 DRIVE_* 功能开关环境变量。|No unrecognized DRIVE_* feature-switch environment variables detected.|不要な DRIVE_* 機能スイッチ環境変数は検出されませんでした。')
   }
  }
  default:
   return {label:item.id,factsText:'',detail:item.code||''}
 }
}
function envBadge(level:EnvCheck['level'],status:EnvCheck['status']){
 const levelTag=h('span','stateTag '+(level==='blocking'?'warn':''),t(level==='blocking'?'阻断项|Blocking|必須':'提示项|Advisory|確認'))
 let cls='stateTag',txt='✓ 通过|✓ Passed|✓ 合格'
 if(status==='fail'){cls='stateTag bad';txt='✕ 阻断失败|✕ Failed|✕ 不合格'}
 else if(status==='warn'){cls='stateTag warn';txt='! 提示|! Notice|! 注意'}
 else if(status==='unknown'){cls='stateTag unknown';txt='? 未知 / 未执行|? Unknown / Not run|? 不明 / 未実行'}
 return h('div','envCheckBadges',levelTag,h('span',cls,t(txt)))
}
function otherPoolMounts(raw:Data|undefined){
 const items:unknown=raw?.items
 const names=Array.isArray(items)?items.filter((name:unknown):name is string=>
  typeof name==='string'&&name.trim()!==''&&name!=='.'&&name!=='..'&&!/[\/\\\x00-\x1f\x7f]/.test(name)
 ):[]
 const listed=Array.isArray(items)&&names.length===items.length&&(raw?.status==='ok'||raw?.status==='partial')
 const rows=listed?names.map(name=>h('li','wrap',h('bdi','',name),' · ',t('未使用|Unused|未使用'))):[]
 const notice=raw?.status==='missing'
  ?'服务未找到其他存储池的挂载目录。|The service could not find the mount directory for additional pools.|追加プール用のマウントディレクトリが見つかりません。'
  :!listed
   ?'无法确认是否有其他挂载。请核对挂载目录和访问权限后重新检查环境。|Could not check for additional mounts. Check the mount directory and permissions, then re-run the environment check.|追加マウントの有無を確認できません。マウントディレクトリと権限を確認し、環境を再チェックしてください。'
   :raw?.status==='partial'
    ?'部分目录无法核实，仅显示已确认的挂载。|Some directories could not be checked. Only confirmed mounts are listed.|一部のディレクトリを確認できませんでした。確認済みのマウントのみを表示しています。'
    :!rows.length?'服务未检测到其他挂载。|The service detected no additional mounts.|追加のマウントは検出されませんでした。':''
 return card(
  row(title('其他挂载|Additional mounts|その他のマウント'),listed&&raw?.status==='ok'?null:envBadge('advisory',raw?.status==='missing'?'warn':'unknown')),
  rows.length?h('ul','stack',...rows):null,
  notice?hint(notice):null,
  hint('仅显示挂载根目录下的直接挂载，未检查能否用于存储。此处不能启用存储池或配置远端存储。|Only direct mounts under the pool mount root are listed. Suitability for storage has not been checked. Pools cannot be enabled or remote storage configured here.|マウントルート直下のマウントのみを表示します。保存先として利用できるかは未確認です。ここではプールの有効化やリモートストレージの設定はできません。'),
  hint('其他磁盘可以在安装完成后，到“存储与灾备 › 存储池”中添加。|You can add other disks later in Storage & recovery › Storage pools.|ほかのディスクは、インストール後に「ストレージと復旧 › ストレージプール」で追加できます。')
 )
}
function storageOverview(checks:Data|undefined,onRecheck:()=>Promise<void>){
 const list=envCheckList(checks)
 const ready=isEnvReady(checks)
 const recheckBtn=btn('重新检查环境|Re-run environment check|環境を再チェック',onRecheck,'outline')
 recheckBtn.dataset.recheckEnv='1'
 let summaryEl:HTMLElement
 if(!list.length){
  summaryEl=h('p','envNotice wrap',t('? 尚未获取服务器环境检查结果（未知 / 未执行）。请先点击「重新检查环境」。|? Server environment check has not run yet (unknown / not run). Click Re-run environment check first.|? 環境チェックが未実行です（不明）。先に「環境を再チェック」を実行してください。'))
 }else if(!ready){
  summaryEl=h('p','error snapAlert wrap',t('✕ 存在未通过的阻断性环境检查：请按下方原因与修复步骤处理后点击「重新检查环境」，全部阻断项通过前无法继续安装。|✕ Blocking environment checks failed: follow the remediation steps below and click Re-run environment check before continuing.|✕ 必須の環境チェックに不合格の項目があります。手順に従って修正し「環境を再チェック」に合格してから続行してください。'))
  summaryEl.role='alert'
 }else if(list.some(c=>c.status==='warn'||c.status==='unknown')||checks?.poolMounts?.status!=='ok'){
  summaryEl=h('p','envNotice wrap',t('✓ 全部阻断项已通过；另有提示项或未执行项（标记为「提示」或「未知 / 未执行」）请逐项确认。|✓ All blocking checks passed; review the advisory and unknown/not-run items below.|✓ 必須項目はすべて合格しました。下の注意・未実行項目も確認してください。'))
 }else{
  summaryEl=h('p','envNotice wrap',t('✓ 已核验环境检查项均已通过。|✓ All verified environment checks passed.|✓ 検証済みの環境チェックはすべて合格しました。'))
 }
 const checkItems=list.map(item=>{
  const copy=envCheckCopy(item)
  return h('li','envCheckItem stack '+(item.status==='fail'?'fail':item.status==='warn'?'warn':item.status==='unknown'?'unknown':'pass'),
   h('div','row envCheckHead',h('strong','wrap',copy.label),envBadge(item.level,item.status)),
   copy.factsText?h('small','muted wrap',copy.factsText):null,
   copy.detail?h('p','wrap',copy.detail):null
  )
 })
 const dp=(checks?.defaultPool&&typeof checks.defaultPool==='object'?checks.defaultPool:{}) as Data
 const hw=(checks?.hardware&&typeof checks.hardware==='object'?checks.hardware:{}) as Data
 const dpId=typeof dp.id==='string'?dp.id.trim():''
 const dpHealthyMount=dp.mountStatus!=='mount_lost'&&dp.sentinelOk!==false
 const freeBytes=dpHealthyMount&&typeof dp.free==='number'&&Number.isFinite(dp.free)&&dp.free>=0?dp.free:undefined
 const writableBytes=dpHealthyMount&&typeof dp.writable==='number'&&Number.isFinite(dp.writable)&&dp.writable>=0?dp.writable:undefined
 const poolFacts:Data={
  ...(checks?.storage?{storage:checks.storage}:{}),
  ...(dpId?{poolId:dpId,bulkRelativePath:'BULK_DIR/'+dpId}:{}),
  ...(dp.name?{name:dp.name}:{}),
  ...(freeBytes!==undefined?{free:setupPoolSize(freeBytes)}:{}),
  ...(writableBytes!==undefined?{writable:setupPoolSize(writableBytes)}:{}),
  ...(dp.mountStatus?{mountStatus:dp.mountStatus}:{}),
  ...(typeof dp.sentinelOk==='boolean'?{sentinelOk:dp.sentinelOk}:{})
 }
 const hwFacts:Data={
  ...(typeof hw.cpu==='number'?{cpu:hw.cpu}:{}),
  ...(hw.os?{os:hw.os}:{}),
  ...(hw.arch?{arch:hw.arch}:{})
 }
 return div(
  card(
   row(title('服务器环境检查|Server environment check|サーバー環境チェック'),h('div','end envActions',recheckBtn)),
   summaryEl,
   checkItems.length?h('ul','envCheckList',...checkItems):null
  ),
  card(
   title('默认存储池|Default storage pool|既定ストレージプール'),
   Object.keys(poolFacts).length?facts(poolFacts):hint('暂无默认存储池数据，请先执行环境检查。|No default pool data yet; run the environment check first.|既定プールの情報がありません。環境チェックを実行してください。'),
   dpId==='default'?row(h('small','muted wrap',t('当前配置下可分配给用户的总容量|Total capacity for users with current settings|現在の設定でユーザーに割り当てられる総容量')),
    h('strong','wrap',setupPoolSize(dpHealthyMount?dp.allocatable:undefined))):null,
   Object.keys(hwFacts).length?facts(hwFacts):null,
   hint('数据位置约定：程序状态与主密钥位于 DRIVE_STATE、数据库位于独立部署卷（按分盘约定应挂载于 SSD）；用户文件与预览派生物写入默认存储池 BULK_DIR/default（按分盘约定应挂载于 HDD）。容器检测仅核验目录可写、.drive 哨兵及文件系统边界，不展示宿主机路径，也无法单凭容器证明物理硬盘已分离。|Data placement: program state and master key reside in DRIVE_STATE and the database in its configured volume (SSD by deployment convention), while user files and preview derivatives go to the default pool BULK_DIR/default (HDD by convention). Container checks verify writability, .drive sentinel, and filesystem boundaries only—they never show host paths or prove physical disk separation on their own.|データ配置：プログラム状態とマスターキーは DRIVE_STATE、データベースは個別ボリューム（構成規約では SSD）、ユーザーファイルとプレビュー派生物は既定プール BULK_DIR/default（構成規約では HDD）に保存されます。コンテナの検査は書き込み可否・.drive マーカー・ファイルシステム境界のみを確認し、ホストパス表示や物理ディスク分離の証明は行いません。')
  ),
  otherPoolMounts(checks?.poolMounts)
 )
}
export async function applySettingsBatch(entries:Array<{section:'auth'|'backup'; values:Data}>):Promise<FailedSetting[]>{
 const failed:FailedSetting[]=[]
 for(const item of entries){
  try{
   const path='/admin/settings/'+item.section
   const cfg=await api(path)
   if(Object.entries(item.values).some(([k,v])=>cfg.values[k]!==v))await patch(path,{version:cfg.version,values:item.values})
  }catch(e){
   failed.push({section:item.section,values:item.values,error:message(e)})
  }
 }
 return failed
}
export async function queueFirstBackupIfNone():Promise<{queued:boolean; ready:boolean; id?:string; error?:string}>{
 try{
  const snaps=await list('/admin/backup')
  const readySnap=snaps.find(s=>s.status==='ready')
  if(readySnap)return {queued:false,ready:true,id:String(readySnap.id||'')}
  const activeSnap=snaps.find(s=>s.status==='queued'||s.status==='running')
  if(activeSnap)return {queued:true,ready:false,id:String(activeSnap.id||'')}
  if(snaps.length>0){
   const latest=snaps[0]
   return {queued:false,ready:false,id:String(latest.id||''),error:String(latest.error||t('已有失败快照，请在「存储与灾备」查看原因并手动重试|A previous snapshot failed; inspect and retry in Storage and recovery|失敗したスナップショットがあります。「ストレージと復旧」で確認してください'))}
  }
  const res=await post('/admin/backup')
  if(!res?.id||!res?.status)return {queued:false,ready:false,error:t('无法确认首份备份队列状态|Could not confirm first backup queue status|初回バックアップのキュー状態を確認できません')}
  return {queued:res.status==='queued'||res.status==='running',ready:res.status==='ready',id:String(res.id)}
 }catch(e){
  return {queued:false,ready:false,error:message(e)}
 }
}
function isPlainObj(v:unknown):v is Data{return Boolean(v&&typeof v==='object'&&!Array.isArray(v))}
const validSnapshotStatuses=new Set(['queued','running','ready','failed'])
export function parseSnapshotsPayload(raw:unknown):Data[]|null{
 if(!isPlainObj(raw)||!Array.isArray(raw.items))return null
 for(const item of raw.items){
  if(!isPlainObj(item)||typeof item.status!=='string'||!validSnapshotStatuses.has(item.status))return null
 }
 return raw.items as Data[]
}
export function validAuthValues(raw:unknown):Data|null{
 if(!isPlainObj(raw)||!isPlainObj(raw.values))return null
 if(typeof raw.values.registration!=='boolean'||typeof raw.values.approval!=='boolean')return null
 return raw.values
}
export function validBackupValues(raw:unknown,needSchedule:boolean):Data|null{
 if(!isPlainObj(raw)||!isPlainObj(raw.values))return null
 if(typeof raw.values.enabled!=='boolean')return null
 if(needSchedule&&(typeof raw.values.intervalHours!=='number'||!Number.isSafeInteger(raw.values.intervalHours)||typeof raw.values.retainDays!=='number'||!Number.isSafeInteger(raw.values.retainDays)))return null
 return raw.values
}
export function setup(token:string,signal?:AbortSignal){
 const checkingInstall='正在提交并核对安装状态…|Submitting and checking installation status…|送信してインストール状態を確認中…'
 const fromUrlToken=!!token&&!completionState&&!installPhase
 if(fromUrlToken){
  delete runtime.backupInputs
  runtime.token=token
  // Scrub ?token=... from URL and land on '/' so subsequent browser refreshes reload SPA cleanly while /setup stays gated.
  history.replaceState(null,'','/')
 }
 const loaded=readProgress()
 const progress=loaded.data,box=div(),steps=h('ol','steps')
 const stepLive=h('span','srOnly')
 stepLive.setAttribute('role','status')
 stepLive.setAttribute('aria-live','polite')
 stepLive.setAttribute('aria-atomic','true')
 let stepCtrl:AbortController|null=null
 let reconcileCtrl:AbortController|null=null
 let reconcileSeq=0
 let reconciling=false
 let reconcileAutoAttemptedFor:SetupOutcome|null=null
 let reconcileSettingsErr=''
 let reconcileBackupErr=''
 let lastBackupAlert=''
 let envCheckSeq=0
 let announceSeq=0
 let setupErrSeq=0
 const stopStep=()=>{envCheckSeq++;if(stepCtrl){stepCtrl.abort();stepCtrl=null}}
 const stopReconcile=()=>{reconcileSeq++;if(reconcileCtrl){reconcileCtrl.abort();reconcileCtrl=null};reconciling=false}
 const announceStatus=(msg:string)=>{
  if(!msg||!main.isConnected||signal?.aborted)return
  const seq=++announceSeq
  stepLive.textContent=''
  window.setTimeout(()=>{if(seq===announceSeq&&main.isConnected&&!signal?.aborted)stepLive.textContent=msg},50)
 }
 signal?.addEventListener('abort',()=>{announceSeq++;stopStep();stopReconcile()},{once:true})
 const count=hint(''),bar=h('progress');bar.max=7
 bar.setAttribute('aria-label',t('安装进度|Setup progress|セットアップ進捗'))
 const rail=h('aside','setupRail stack',logo(),steps,count,bar)
 rail.setAttribute('aria-label',t('安装进度|Setup progress|セットアップ進捗'))
 const main=h('main','wizard',rail,card(appearance(),box),stepLive)
 const saveNote=hint('已完成步骤与非敏感选项（站点名称、硬件档案、安全默认值、备份计划）会随当前有效安装令牌保存在服务器数据库，关闭浏览器后使用同一有效令牌可从断点恢复（安装完成、显式丢弃或服务器重启换新令牌后清除）；当前标签页另保留 1 小时本地预览。安装令牌、密码、管理员资料与密钥绝不落库或写入本地存储。|Completed steps and non-sensitive choices (site name, hardware profile, security defaults, backup schedule) are saved on the server for the current valid setup token so you can resume after closing the browser (cleared on completion, discard, or server restart with a new token). This tab also keeps a 1-hour local preview. Tokens, passwords, administrator details, and keys are never saved.|完了した手順と非機密設定（サイト名・ハードウェアプロファイル・安全設定・バックアップ予定）は現在の有効トークンに紐づけてサーバーに保存され、ブラウザを閉じた後も同じトークンで再開できます（完了・破棄・サーバー再起動によるトークン更新で消去）。このタブでも1時間ローカル保持します。トークン・パスワード・管理者情報・鍵は一切保存しません。')
 const persist=()=>{
  // Only an explicit allowlist of primitive, non-secret choices survives a same-tab reload.
  const {step,siteName,registration,approval,backup,intervalHours,retainDays,hardwareProfile,benchSkipped}=progress
  try{
   sessionStorage.setItem(progressSlot,JSON.stringify({step,siteName:Array.from(siteName.trim()).slice(0,80).join(''),registration,approval,backup,intervalHours,retainDays,hardwareProfile:validHwProfile(hardwareProfile),benchSkipped:!!benchSkipped,expires:Date.now()+3600000}))
   return true
  }catch{return false}
 }
 function finishInstall(site:Data,out:SetupOutcome,persistOutcome=true){
  installPhase=null
  state.site=site
  forgetInstallation()
  completionState=out
  if(persistOutcome)saveOutcome(out)
  if(location.pathname!=='/'||location.search)history.replaceState(null,'','/')
  syncTheme()
  pendingCompletionFocus=true
  state.refresh()
 }
 function clearAdminDraft(){
  for(const key of ['username','email','displayName','password','confirm'])delete runtime[key]
 }
 function resetRejectedToken(){
  saveEpoch++
  delete runtime.token
  delete runtime.checks
  delete runtime.envTokenRejected
  runtime.needsNewToken=true
 }
 function requestFreshToken(){
  clearAdminDraft()
  resetRejectedToken()
  show(0,true)
 }
 async function detectInstalled(onSaveRejected?:(uninstalled:boolean)=>void):Promise<boolean>{
  const step=stepCtrl
  const epoch=saveEpoch,seq=envCheckSeq
  const st=await api('/setup','GET',undefined,signal).catch(()=>null)
  if(signal?.aborted||!main.isConnected||seq!==envCheckSeq||step!==stepCtrl||epoch!==saveEpoch||installPhase||completionState)return true
  if(st?.installed!==true){
   if(!onSaveRejected)return false
   onSaveRejected(st?.installed===false)
   return true
  }
  const saved=readStoredOutcome()
  finishInstall(st,saved?{...saved,alreadyInstalled:true}:{
   desiredAuth:{registration:progress.registration,approval:progress.approval},
   desiredBackup:{enabled:progress.backup,intervalHours:progress.intervalHours,retainDays:progress.retainDays},
   backupEnabled:false,backupQueued:false,loginFailed:false,loginError:'',failedSettings:[],
   alreadyInstalled:true,reconciled:false,ts:Date.now()
  },!!saved)
  return true
 }
 async function putServerProgress(stepToSave:number):Promise<boolean>{
  const tok=String(runtime.token||'')
  if(!tok||completionState)return false
  const step=stepCtrl,epoch=saveEpoch
  const clampedStep=Math.max(0,Math.min(5,Math.trunc(stepToSave)))
  const version=typeof runtime.progressVersion==='number'&&Number.isInteger(runtime.progressVersion)&&runtime.progressVersion>=0?runtime.progressVersion:0
  try{
   const r=await response('/setup/progress','PUT',{
    token:tok,
    step:clampedStep,
    version,
    siteName:Array.from(progress.siteName.trim()).slice(0,80).join(''),
    registration:!!progress.registration,
    approval:!!progress.approval,
    backup:!!progress.backup,
    intervalHours:progress.intervalHours,
    retainDays:progress.retainDays,
    hardwareProfile:validHwProfile(progress.hardwareProfile),
    benchSkipped:!!progress.benchSkipped
   })
   const saved=await r.json().catch(()=>null)
   if(step===stepCtrl&&epoch===saveEpoch)box.querySelector('[data-save-unknown]')?.remove()
   if(saved&&typeof saved.version==='number'&&Number.isInteger(saved.version)&&saved.version>=0){
    runtime.progressVersion=saved.version
   }
   return true
  }catch(e){
   // Handle rejected saves only after setup verification. Direct entry errors stay generic.
   if(e instanceof ApiError&&((e.status===403&&e.code==='forbidden')||(e.status===404&&e.code==='not_found'))){
    if(step!==stepCtrl||epoch!==saveEpoch||runtime.token!==tok||signal?.aborted||!main.isConnected||installPhase||completionState)return false
    await detectInstalled(uninstalled=>{
     if(runtime.token!==tok)return
     if(!uninstalled){
      if(!box.querySelector('[data-save-unknown]')){
       const notice=h('p','error snapAlert wrap',t('进度未保存，暂时无法确认安装状态。请检查连接后重试。|Progress was not saved. Check your connection and retry to verify setup status.|進捗を保存できず、セットアップ状態を確認できませんでした。接続を確認して再試行してください。'))
       notice.dataset.saveUnknown='1'
       notice.role='alert'
       box.prepend(notice)
      }
      return
     }
     requestFreshToken()
    })
    return false
   }
   throw e
  }
 }
 function saveServerProgress(stepToSave:number):Promise<boolean>{
  if(saveTimer){clearTimeout(saveTimer);saveTimer=0}
  const ep=++saveEpoch
  return runProgressOp(async()=>{
   if(ep!==saveEpoch||completionState)return false
   const ok=await putServerProgress(stepToSave)
   return ok&&ep===saveEpoch&&!completionState
  })
 }
 function scheduleServerSave(){
  if(!runtime.token||completionState)return
  if(saveTimer)clearTimeout(saveTimer)
  const ep=saveEpoch
  saveTimer=window.setTimeout(()=>{
   saveTimer=0
   if(ep!==saveEpoch||!runtime.token||completionState)return
   void runProgressOp(async()=>{
    if(ep!==saveEpoch||runtime.currentStep===0||!runtime.token||completionState)return
    const curStep=Math.max(progress.step,typeof runtime.currentStep==='number'?runtime.currentStep:0)
    await putServerProgress(curStep)
   }).catch(()=>{})
  },250)
 }
 function applyServerProgress(srv:Data|null|undefined){
  if(runtime.needsNewToken||runtime.envTokenRejected)clearAdminDraft()
  delete runtime.needsNewToken
  delete runtime.envTokenRejected
  if(srv&&typeof srv==='object'&&Number.isInteger(srv.step)&&srv.step>=0&&srv.step<=5){
   progress.step=srv.step
   runtime.progressVersion=typeof srv.version==='number'&&Number.isInteger(srv.version)&&srv.version>=0?srv.version:0
   progress.siteName=typeof srv.siteName==='string'?Array.from(srv.siteName.trim()).slice(0,80).join(''):''
   runtime.siteName=progress.siteName
   progress.registration=!!srv.registration
   progress.approval=srv.approval!==false
   progress.backup=!!srv.backup
   progress.intervalHours=typeof srv.intervalHours==='number'&&Number.isInteger(srv.intervalHours)&&srv.intervalHours>=1&&srv.intervalHours<=168?srv.intervalHours:24
   progress.retainDays=typeof srv.retainDays==='number'&&Number.isInteger(srv.retainDays)&&srv.retainDays>=1&&srv.retainDays<=365?srv.retainDays:14
   progress.hardwareProfile=validHwProfile(srv.hardwareProfile)
   progress.benchSkipped=!!srv.benchSkipped
   persist()
   runtime.resumeStep=progress.step
   runtime.serverRestored=progress.step>0
   return
  }
  // No server checkpoint for this token (fresh start, discarded, or rotated after restart): do not carry over stale tab draft.
  Object.assign(progress,emptyProgress())
  runtime.progressVersion=0
  delete runtime.siteName
  runtime.resumeStep=0
  runtime.resumeAfterEnv=0
  runtime.serverRestored=false
  try{sessionStorage.removeItem(progressSlot)}catch{}
 }
 async function discardAllProgress(){
  stopStep()
  if(saveTimer){clearTimeout(saveTimer);saveTimer=0}
  const ep=++saveEpoch
  const tok=String(runtime.token||'')
  await runProgressOp(async()=>{
   if(ep!==saveEpoch||completionState)return
   if(tok){
    try{
     await response('/setup/progress','DELETE',undefined,{'X-Setup-Token':tok})
    }catch(e){
     if(e instanceof ApiError&&e.status===403&&await detectInstalled())return
     throw e
    }
   }
  })
  if(ep!==saveEpoch||completionState)return
  forgetInstallation()
  state.refresh()
 }
 async function runReadOnlyReconcile(out:SetupOutcome,fromRetry=false,focusActOnFail=''){
  if(state.user?.role!=='superadmin'||signal?.aborted||completionState!==out)return
  stopReconcile()
  const seq=++reconcileSeq
  const ctrl=new AbortController()
  reconcileCtrl=ctrl
  reconciling=true
  if(fromRetry)renderCompletion(false,'',focusActOnFail==='recheck-backup'?'backup':'settings')
  try{
   const [authRes,bkRes,snapRes]=await Promise.allSettled([
    api('/admin/settings/auth','GET',undefined,ctrl.signal),
    api('/admin/settings/backup','GET',undefined,ctrl.signal),
    api('/admin/backup','GET',undefined,ctrl.signal)
   ])
   if(seq!==reconcileSeq||ctrl.signal.aborted||signal?.aborted||!main.isConnected||completionState!==out)return
   const badFmt=t('服务器返回字段缺失或格式异常，请重新核对状态。|Server response was missing required fields or malformed; re-check status.|サーバー応答の必須項目が不足しているか形式が不正です。状態を再確認してください。')
   let authVals:Data|null=null
   let bkVals:Data|null=null
   const settingsErrs:string[]=[]
   if(authRes.status==='rejected'){
    settingsErrs.push(t(stages[4])+'：'+message(authRes.reason))
   }else{
    authVals=validAuthValues(authRes.value)
    if(!authVals)settingsErrs.push(t(stages[4])+'：'+badFmt)
   }
   if(bkRes.status==='rejected'){
    settingsErrs.push(t(stages[5])+'：'+message(bkRes.reason))
   }else{
    bkVals=validBackupValues(bkRes.value,out.desiredBackup.enabled)
    if(!bkVals)settingsErrs.push(t(stages[5])+'：'+badFmt)
   }
   const settingsOk=Boolean(authVals&&bkVals)
   if(settingsOk){
    const remain:FailedSetting[]=[]
    if(Object.entries(out.desiredAuth).some(([k,v])=>authVals![k]!==v)){
     const prevErr=out.failedSettings.find(x=>x.section==='auth')?.error
     remain.push({section:'auth',values:out.desiredAuth,error:prevErr||t('与向导所选安全默认值不一致，请重试应用或在后台核对|Does not yet match wizard security choices; retry or review in Administration|ウィザードの選択と一致していません。再適用または管理画面で確認してください')})
    }
    const backupTargets:Data=out.desiredBackup.enabled?out.desiredBackup:{enabled:false}
    if(Object.entries(backupTargets).some(([k,v])=>bkVals![k]!==v)){
     const prevErr=out.failedSettings.find(x=>x.section==='backup')?.error
     remain.push({section:'backup',values:backupTargets,error:prevErr||t('与向导所选备份计划不一致，请重试应用或在后台核对|Does not yet match wizard backup schedule; retry or review in Administration|ウィザードのバックアップ設定と一致していません。再適用または管理画面で確認してください')})
    }
    out.failedSettings=remain
    out.backupEnabled=bkVals!.enabled===true
    out.alreadyInstalled=false
    out.loginFailed=false
    reconcileSettingsErr=''
   }else{
    reconcileSettingsErr=settingsErrs.join(' · ')
   }
   let snapOk=false
   if(snapRes.status==='rejected'){
    reconcileBackupErr=message(snapRes.reason)
   }else{
    const snaps=parseSnapshotsPayload(snapRes.value)
    if(!snaps){
     reconcileBackupErr=badFmt
    }else{
     snapOk=true
     reconcileBackupErr=''
     const readySnap=snaps.find(s=>s.status==='ready')
     const activeSnap=!readySnap?snaps.find(s=>s.status==='queued'||s.status==='running'):undefined
     const failedSnap=!readySnap&&!activeSnap&&snaps[0]?.status==='failed'?snaps[0]:null
     out.backupReadySnapshot=Boolean(readySnap)
     out.backupQueued=Boolean(activeSnap)
     if(readySnap?.id)out.backupSnapshotId=String(readySnap.id)
     else if(activeSnap?.id)out.backupSnapshotId=String(activeSnap.id)
     else if(failedSnap?.id)out.backupSnapshotId=String(failedSnap.id)
     else delete out.backupSnapshotId
     if(failedSnap){
      out.firstBackupError=String(failedSnap.error||t('首份备份执行失败，请在「存储与灾备」查看详情|First backup failed; inspect details in Storage and recovery|初回バックアップに失敗しました。「ストレージと復旧」で確認してください'))
     }else if(out.backupReadySnapshot||out.backupQueued){
      delete out.firstBackupError
     }
    }
   }
   if(settingsOk&&!out.backupEnabled)reconcileBackupErr=''
   out.reconciled=settingsOk&&(!out.backupEnabled||snapOk)
   if(settingsOk||snapOk)saveOutcome(out)
   reconciling=false
   const nextFocusAct=fromRetry&&!out.reconciled?focusActOnFail:''
   renderCompletion(false,nextFocusAct)
  }finally{
   if(reconcileCtrl===ctrl){
    reconcileCtrl=null
    reconciling=false
   }
  }
 }
 function renderCompletion(moveFocus=false,focusAct='',checking?:'settings'|'backup'){
  stopStep()
  const out=completionState
  if(!out)return
  const prevActive=document.activeElement instanceof HTMLElement?document.activeElement:null
  const prevInBox=!!(prevActive&&box.contains(prevActive))
  const prevAct=focusAct||(prevInBox?(prevActive!.dataset.setupAct||''):'')
  const tagAct=<T extends HTMLElement>(el:T,act:string):T=>{el.dataset.setupAct=act;return el}
  main.classList.add('bookend')
  if(!out.reconciled&&state.user?.role==='superadmin'&&reconcileAutoAttemptedFor!==out){
   reconcileAutoAttemptedFor=out
   void runReadOnlyReconcile(out,false)
  }
  // The server can close setup before the settings and backup checks finish.
  const resultTitle=reconciling?'正在核对安装状态…|Checking setup status…|セットアップ状況を確認中…'
   :reconcileSettingsErr&&reconcileBackupErr?'设置与备份状态核对失败|Could not verify settings or backup status|設定とバックアップの状態を確認できませんでした'
   :reconcileSettingsErr?'设置核对失败|Could not verify settings|設定を確認できませんでした'
   :reconcileBackupErr?'备份状态核对失败|Could not verify backup status|バックアップの状態を確認できませんでした'
   :out.loginFailed?'超级管理员已创建，请登录核对|Administrator created. Sign in to review settings|管理者を作成しました。ログインして設定を確認してください'
   :out.alreadyInstalled||!out.reconciled?'安装状态待核对|Setup status unverified|セットアップ状況の確認が必要です'
   :out.failedSettings.length?'部分设置未生效|Some settings were not applied|一部の設定が反映されていません'
   :out.backupEnabled&&out.firstBackupError?'首份备份需核查|First backup needs review|初回バックアップの確認が必要です'
   :stages[6]
  const heading=title(resultTitle)
  const stepLabel='7 / 7 · '+t(resultTitle)
  count.textContent=stepLabel
  bar.value=7
  bar.setAttribute('aria-valuetext',stepLabel)
  steps.replaceChildren(...stages.map((s,n)=>{
   const li=h('li',n===6?'current':'complete')
   const label=t(n===6?resultTitle:s)
   li.append(h('span','',(n<6?'✓ ':'● ')+label))
   li.title=label
   if(n===6)li.setAttribute('aria-current','step')
   return li
  }))
  const finishCompletionRender=(nodes:Node[])=>{
   heading.tabIndex=-1
   box.replaceChildren(...nodes)
   const announceResult=()=>{
    if(!heading.isConnected||signal?.aborted||completionState!==out)return
    if(moveFocus)heading.focus({preventScroll:true})
    announceStatus(t('第 7 / 7 步：|Step 7 of 7: |ステップ 7 / 7：')+t(resultTitle))
   }
   if(main.isConnected)announceResult()
   else queueMicrotask(announceResult)
   if(!moveFocus&&(focusAct||prevInBox)){
    const target=prevAct?box.querySelector<HTMLElement>(`[data-setup-act="${prevAct}"]`):null
    if(target&&!(target as HTMLButtonElement).disabled)target.focus({preventScroll:true})
    else heading.focus({preventScroll:true})
   }
  }
  const makeRecheckBtn=(act:'recheck-status'|'recheck-backup',label:string)=>{
   const b=tagAct(btn(label,()=>{void runReadOnlyReconcile(out,true,act)},'outline'),act)
   if(reconciling)b.disabled=true
   return b
  }
  // Keep the other error visible without announcing it again when the panel is rebuilt.
  const showSettingsError=checking!=='settings'&&!!reconcileSettingsErr
  const showBackupError=checking!=='backup'&&!!reconcileBackupErr
  const settingsReconcileCard=showSettingsError&&state.user?.role==='superadmin'
   ?(()=>{
    const errEl=h('p','error snapAlert wrap',reconcileSettingsErr)
    if(!reconciling)errEl.role='alert'
    return card(
     h('strong','error',t('! 暂未能核对当前服务器设置状态（已保留此前已确认的安装结果）|! Could not verify current server settings (previously confirmed setup result preserved)|! 現在のサーバー設定状態を確認できませんでした（確認済みのセットアップ結果は保持）')),
     errEl,
     hint('重新核对仅读取当前服务器状态，不会重复提交安装或触发备份。|Re-checking only reads current server status; it will not re-submit setup or trigger a backup.|再確認は現在のサーバー状態を読み取るのみで、セットアップの再送信やバックアップ起動は行いません。'),
     row(makeRecheckBtn('recheck-status','重新核对状态|Re-check status|状態を再確認'))
    )
   })()
   :null
  const reconcilingHint=reconciling&&!showSettingsError&&!showBackupError&&state.user?.role==='superadmin'
   ?hint('正在核对当前服务器设置与备份状态…|Checking current server settings and backup status…|現在のサーバー設定とバックアップ状態を確認中…')
   :null
  if(out.alreadyInstalled){
   const items:Child[]=[
    state.site.mascot!==false&&img('/brand/yoko-full.webp','smallMascot'),
    heading,
    hint('安装向导已永久关闭（不会重复创建管理员）。如果刚刚已提交过安装表单，请登录并在管理后台核对或一键补应用安全默认值与备份计划。|The setup wizard is permanently closed (no duplicate administrator will be created). If you just submitted setup, sign in to verify or apply your security and backup choices in Administration.|セットアップウィザードは閉じられました（管理者は重複作成されません）。送信直後の場合はログインして管理画面で設定を確認・適用してください。'),
    reconcilingHint,
    settingsReconcileCard,
    tagAct(navBtn(state.user?'进入管理后台核对设置|Open administration to verify|管理画面で設定を確認':'前往登录|Sign in|ログインへ',state.user?'admin/dashboard':'login','primary'),'open-primary')
   ]
   finishCompletionRender(items.filter((x):x is Node=>x instanceof Node))
   return
  }
  if(out.loginFailed){
   const items:Child[]=[
    state.site.mascot!==false&&img('/brand/yoko-full.webp','smallMascot'),
    heading,
    hint('安装向导已永久关闭（不会重复创建管理员），但自动登录未完成，安全默认值与备份计划尚未自动应用。请手动登录后进入管理后台，仪表盘将按服务器真实状态提示您重试应用未生效设置。|The setup wizard is permanently closed (no duplicate administrator will be created), but automatic sign-in did not finish so security and backup choices were not applied yet. Sign in manually to review and apply them on the Dashboard.|ウィザードは終了し、管理者は重複作成されません。自動ログインできなかったため、セキュリティとバックアップ設定はまだ適用されていません。手動ログイン後、管理画面から再適用できます。'),
    out.loginError?h('p','error snapAlert',out.loginError):null,
    reconcilingHint,
    settingsReconcileCard,
    tagAct(navBtn('前往登录并进入后台|Sign in to administration|管理画面へログイン','admin/dashboard','primary'),'open-login')
   ]
   finishCompletionRender(items.filter((x):x is Node=>x instanceof Node))
   return
  }
  const kids:Child[]=[
   state.site.mascot!==false&&img('/brand/yoko-full.webp','smallMascot'),
   heading,
   hint('超级管理员账号已创建并已登录（未强制开启二次验证，可随时在「个人设置」中自愿开启）。|Administrator created and signed in (two-step verification is optional and can be enabled anytime in Settings).|最高管理者を作成してログインしました（二段階認証は任意で、個人設定からいつでも有効にできます）。'),
   reconcilingHint,
   settingsReconcileCard
  ]
  if(!out.reconciled&&!reconciling&&!reconcileSettingsErr&&!reconcileBackupErr&&state.user?.role==='superadmin'){
   kids.push(row(makeRecheckBtn('recheck-status','重新核对状态|Re-check status|状態を再確認')))
  }
  if(out.failedSettings.length){
   const retryBtn=tagAct(btn('重试应用未生效设置|Retry failed settings|失敗した設定を再適用',async()=>{
    stopReconcile()
    const remain=await applySettingsBatch(out.failedSettings.map(({section,values})=>({section,values})))
    if(!main.isConnected||signal?.aborted||completionState!==out)return
    const backupStillFailed=remain.some(x=>x.section==='backup')
    if(!backupStillFailed&&out.failedSettings.some(x=>x.section==='backup'&&x.values.enabled===true)){
     out.backupEnabled=true
     const q=await queueFirstBackupIfNone()
     if(!main.isConnected||signal?.aborted||completionState!==out)return
     out.backupQueued=q.queued
     out.backupReadySnapshot=q.ready
     if(q.id)out.backupSnapshotId=q.id
     if(q.error)out.firstBackupError=q.error
     else delete out.firstBackupError
     reconcileBackupErr=''
    }
    out.failedSettings=remain
    if(!remain.length)reconcileSettingsErr=''
    saveOutcome(out)
    try{const st=await api('/setup','GET',undefined,signal);if(st?.installed===true&&!signal?.aborted&&main.isConnected&&completionState===out)state.site=st}catch{}
    if(!main.isConnected||signal?.aborted||completionState!==out)return
    await runReadOnlyReconcile(out,true,'retry-settings')
   },'outline'),'retry-settings')
   retryBtn.disabled=reconciling
   kids.push(card(
    h('strong','error',t('部分设置未应用，无需重复创建管理员|Some settings were not applied. No need to recreate the administrator.|一部の設定を適用できませんでした。管理者の再作成は不要です')),
    ...out.failedSettings.map(item=>{
     const label=item.section==='auth'?stages[4]:stages[5]
     return row(
      h('span','error wrap',t(label)+' · '+item.error),
      tagAct(navBtn('前往设置|Open settings|設定を開く','admin/'+(item.section==='auth'?'auth':'storage'),'outline'),'open-setting-'+item.section)
     )
    }),
    row(retryBtn)
   ))
  }
  const snapshotRefreshWarn=showBackupError&&state.user?.role==='superadmin'
   ?(()=>{
    const el=h('p','error snapAlert wrap',t('! 刷新最新备份快照状态失败（已保留此前已确认状态，重新核对仅读取状态且不会触发备份）：|! Could not refresh latest backup snapshot status (previously confirmed state preserved; re-checking is read-only and will not trigger a backup): |! 最新のバックアップスナップショット状態の更新に失敗しました（確認済みの状態は保持され、再確認は読み取り専用でバックアップは実行しません）：')+reconcileBackupErr)
    if(!reconciling)el.role='alert'
    return el
   })()
   :null
  const recheckBackupBtn=showBackupError&&state.user?.role==='superadmin'
   ?makeRecheckBtn('recheck-backup','重新核对备份状态|Re-check backup status|バックアップ状態を再確認')
   :null
  // Rebuilding the panel should only announce a new or changed backup warning.
  const backupAlert=!out.backupEnabled?'disabled'
   :!out.backupReadySnapshot&&out.firstBackupError?JSON.stringify([out.backupSnapshotId,out.firstBackupError]):''
  const announceBackup=!reconciling&&backupAlert!==lastBackupAlert
  if(!reconciling)lastBackupAlert=backupAlert
  if(!out.backupEnabled){
   const risk=h('p','error snapAlert wrap',t('! 灾备备份当前未开启：误删或数据库损坏可能无法恢复。管理后台仪表盘（A1）与「存储与灾备」（A6）将持续显示风险提示，配置独立备份目录后可随时开启。|! Scheduled backups are currently off: accidental deletion or database loss may be unrecoverable. Both Dashboard (A1) and Storage and recovery (A6) will keep showing a risk warning until enabled.|! 定期バックアップは現在無効です。誤削除や障害時に復旧できない可能性があります。管理画面のダッシュボード（A1）と「ストレージと復旧」（A6）で引き続き警告が表示されます。'))
   if(announceBackup)risk.role='alert'
   kids.push(card(risk,tagAct(navBtn('前往存储与灾备|Open storage and recovery|ストレージと復旧へ','admin/storage','outline'),'open-storage')))
  }else if(out.backupReadySnapshot){
   kids.push(card(
    h('strong','',t('✓ 定期备份已开启，已存在可用快照|✓ Scheduled backups enabled; a ready snapshot exists|✓ 定期バックアップ有効・利用可能なスナップショットあり')),
    hint('请前往「存储与灾备」查看快照校验时间与恢复说明，并另行妥善保管主密钥。|Review verification time and recovery instructions in Storage and recovery, and keep the master key safely backed up separately.|「ストレージと復旧」で検証日時と復旧手順を確認し、マスターキーは別に保管してください。'),
    snapshotRefreshWarn,
    row(recheckBackupBtn,tagAct(navBtn('前往存储与灾备|Open storage and recovery|ストレージと復旧へ','admin/storage','outline'),'open-storage'))
   ))
  }else if(out.firstBackupError){
   const errNote=h('p','error snapAlert wrap',t('! 定期备份计划已保存生效，但首份快照未能加入队列或执行失败：|! Backup schedule was saved, but queueing or running the first snapshot failed: |! 定期バックアップ設定は保存されましたが、初回スナップショットのキュー投入または実行に失敗しました：')+out.firstBackupError)
   if(announceBackup)errNote.role='alert'
   const retryFirst=tagAct(btn('重试排队首份备份|Retry queueing first backup|初回バックアップを再投入',async()=>{
    stopReconcile()
    const q=await queueFirstBackupIfNone()
    if(!main.isConnected||signal?.aborted||completionState!==out)return
    out.backupQueued=q.queued
    out.backupReadySnapshot=q.ready
    if(q.id)out.backupSnapshotId=q.id
    if(q.error)out.firstBackupError=q.error
    else delete out.firstBackupError
    reconcileBackupErr=''
    saveOutcome(out)
    renderCompletion(false)
   },'outline'),'retry-first-backup')
   retryFirst.disabled=reconciling
   kids.push(card(errNote,snapshotRefreshWarn,row(retryFirst,recheckBackupBtn,tagAct(navBtn('前往存储与灾备排查|Inspect in Storage and recovery|ストレージと復旧で確認','admin/storage','outline'),'open-storage'))))
  }else if(out.backupQueued){
   kids.push(card(
    h('strong','',t('定期备份计划已保存生效 · 首份快照已排队（尚未完成校验）|Backup schedule saved · First snapshot queued (not completed yet)|定期バックアップ設定を保存 · 初回スナップショット待機中（未完了）')),
    hint('已保存设置并排队首份后台备份任务，但快照尚未完成落盘与校验（请勿视为已备份成功）。请前往「存储与灾备」观察状态变为「可用」。|The schedule is saved and the first snapshot is queued in the background, but it is not completed or verified yet. Open Storage and recovery to confirm it reaches Ready.|設定は保存され初回タスクをキュー投入しましたが、まだ完了・検証されていません。「ストレージと復旧」で「利用可能」になることを確認してください。'),
    snapshotRefreshWarn,
    row(recheckBackupBtn,tagAct(navBtn('查看首份备份进展|Track first backup progress|初回バックアップの進捗を見る','admin/storage','outline'),'open-storage'))
   ))
  }else if(showBackupError){
   const unknownNote=h('p','error snapAlert wrap',t('! 暂未能获取备份快照状态，当前无法确认首份快照是否已排队或已可用（不会将其视为无快照）。重新核对仅读取状态，不会触发新的备份：|! Could not load backup snapshot status, so whether the first snapshot is queued or ready cannot be confirmed yet (not treated as an empty list). Re-checking only reads status and will not trigger a new backup: |! バックアップスナップショットの状態を取得できなかったため、初回スナップショットが待機中か利用可能かを確認できません（未作成とはみなしません）。再確認は状態の読み取りのみで新しいバックアップは実行しません：')+reconcileBackupErr)
   if(!reconciling)unknownNote.role='alert'
   kids.push(card(
    h('strong','error',t('定期备份计划已保存生效 · 快照状态暂不可用|Backup schedule saved · Snapshot status unavailable|定期バックアップ設定を保存 · スナップショット状態を取得できません')),
    unknownNote,
    row(recheckBackupBtn,tagAct(navBtn('前往存储与灾备|Open storage and recovery|ストレージと復旧へ','admin/storage','outline'),'open-storage'))
   ))
  }else if(reconciling&&!out.reconciled){
   kids.push(card(
    h('strong','',t('定期备份计划已保存生效 · 正在核对快照状态…|Backup schedule saved · Checking snapshot status…|定期バックアップ設定を保存 · スナップショット状態を確認中…')),
    hint('正在读取当前备份快照状态，不会重复提交安装或触发新的备份。|Reading current backup snapshot status without re-submitting setup or triggering a new backup.|現在のバックアップスナップショット状態を読み取り中です（セットアップ再送信や新規バックアップは行いません）。'),
    tagAct(navBtn('前往存储与灾备|Open storage and recovery|ストレージと復旧へ','admin/storage','outline'),'open-storage')
   ))
  }else{
   kids.push(card(
    h('strong','',t('定期备份计划已保存生效 · 尚未生成可用快照|Backup schedule saved · No ready snapshot yet|定期バックアップ設定を保存 · 有効なスナップショット未作成')),
    hint('仅保存了定期备份设置，尚未生成可用快照。后台将按间隔自动执行，您也可立即前往「存储与灾备」点击「立即备份」。|Backup settings are saved, but no snapshot has been created yet. Background runs follow your interval, or click Back up now in Storage and recovery.|設定は保存されましたがスナップショットはまだ作成されていません。定期実行を待つか「ストレージと復旧」で「今すぐバックアップ」を実行してください。'),
    tagAct(navBtn('前往存储与灾备|Open storage and recovery|ストレージと復旧へ','admin/storage','outline'),'open-storage')
   ))
  }
  const proxyWarn=readProxyWarn()
  if(proxyWarn){
   kids.push(card(
    h('strong','error',t('! 反向代理诊断存在失败项（不阻止安装）|! Reverse-proxy diagnostics reported non-blocking failures|! リバースプロキシ診断に失敗項目があります（インストールは可能です）')),
    hint(t('失败项：|Failed checks: |失敗項目：')+proxyWarn.failedNames.map(t).join(' · ')),
    tagAct(navBtn('前往站点与代理排查|Review in Site and proxy|サイトとプロキシで確認','admin/site','outline'),'open-site')
   ))
  }
  kids.push(
   row(
    tagAct(navBtn('进入管理后台|Go to dashboard|管理画面へ','admin/dashboard','primary'),'open-dashboard'),
    tagAct(navBtn('进入网盘|Open my drive|マイドライブへ','files','outline'),'open-files')
   ),
   card(
    h('strong','',t('接下来可以做什么|What you can do next|次にできること')),
    row(
     tagAct(navBtn('配置邮件渠道|Configure email|メール設定','admin/smtp','outline'),'open-smtp'),
     tagAct(navBtn('邀请用户|Invite users|ユーザーを招待','admin/invites','outline'),'open-invites'),
     tagAct(navBtn('设置默认配额|Default quota|既定の容量','admin/auth','outline'),'open-auth'),
     tagAct(navBtn('上传第一个文件|Upload first file|最初のファイルをアップロード','files','outline'),'open-upload')
    )
   )
  )
  finishCompletionRender(kids.filter((x):x is Node=>x instanceof Node))
 }
 function show(i:number,moveFocus=false){
  stopStep()
  if(completionState){renderCompletion(moveFocus);return}
  if(i===0&&runtime.envTokenRejected)resetRejectedToken()
  if(i!==5)delete runtime.backupInputs
  runtime.currentStep=i
  const curStepCtrl=new AbortController()
  stepCtrl=curStepCtrl
  if(signal?.aborted)curStepCtrl.abort()
  const stepSig=curStepCtrl.signal
  main.classList.toggle('bookend',i===0||i===6)
  const stepLabel=(i+1)+' / 7 · '+t(stages[i])
  count.textContent=stepLabel
  bar.value=i+1
  bar.setAttribute('aria-valuetext',stepLabel)
  const inputs:Child[]=[]
  steps.replaceChildren(...stages.map((s,n)=>{
   const li=h('li',n===i?'current':n<i?'complete':'')
   const label=(n<i?'✓ ':n===i?'● ':'○ ')+t(s)
   if(n<i&&i!==6)li.append(btn(label,()=>show(n,true)))
   else li.append(h('span','',label))
   li.title=t(s);if(i===n)li.setAttribute('aria-current','step')
   return li
  }))
  if(i===6){
   completionState={
    desiredAuth:{registration:progress.registration,approval:progress.approval},
    desiredBackup:{enabled:progress.backup,intervalHours:progress.intervalHours,retainDays:progress.retainDays},
    backupEnabled:progress.backup,
    backupQueued:false,
    loginFailed:false,
    loginError:'',
    failedSettings:[],
    reconciled:false,
    ts:Date.now()
   }
   renderCompletion(moveFocus)
   return
  }
  let tokenEl:HTMLInputElement|null=null
  let userEl:HTMLInputElement|null=null
  let displayEl:HTMLInputElement|null=null
  let passEl:HTMLInputElement|null=null
  let confirmEl:HTMLInputElement|null=null
  let siteEl:HTMLInputElement|null=null
  if(i===0){
   const e=input('token','password',runtime.token||'');e.autocomplete='off'
   const renewal=runtime.needsNewToken?h('p','error snapAlert wrap',t('请用服务器最新启动日志中的安装令牌重新验证。重新验证不保留管理员草稿，管理员资料和密码需重新填写。其他选项能否恢复取决于该令牌下保存的进度。|Verify the setup token from the latest server startup log. Your administrator draft won’t carry over. You’ll need to re-enter your administrator details and password. Other settings can be restored only from progress saved for this token.|サーバーの最新の起動ログにあるセットアップトークンで再確認してください。再確認時に管理者情報の下書きは引き継がれないため、管理者情報とパスワードの再入力が必要です。その他の設定は、このトークンで保存された進捗がある場合にのみ復元できます。')):null
   if(renewal){
    renewal.role='alert'
    renewal.id='setup-renew-'+(++setupErrSeq)
    e.dataset.baseDesc=renewal.id
    e.setAttribute('aria-describedby',renewal.id)
    inputs.push(renewal)
   }
   const syncTok=()=>{runtime.token=e.value}
   e.oninput=syncTok
   e.addEventListener('compositionend',syncTok)
   tokenEl=e
   inputs.push(
    state.site.mascot!==false&&img('/brand/yoko-full.webp','smallMascot'),
    hint('输入服务器最新启动日志中打印的一次性安装令牌（重启空库服务会生成新令牌并使旧令牌失效）。使用同一有效令牌可从服务器断点恢复已完成步骤。|Enter the one-time setup token from the latest server startup log (restarting an uninitialized server generates a new token). Using the same valid token resumes your server-saved progress.|サーバーの最新の起動ログに表示されたワンタイムトークンを入力してください（再起動すると更新されます）。同じ有効トークンでサーバー保存済みの進捗から再開できます。'),
    field(labels.token,secretInputRow(e),true)
   )
   if(loaded.restored&&progress.step>0){
    const summary:Data={
     step:t(stages[progress.step]),
     ...(progress.siteName?{siteName:progress.siteName}:{}),
     ...(progress.hardwareProfile?{hardwareProfile:hardwareProfileName(progress.hardwareProfile)}:{}),
     registration:progress.registration,
     backup:progress.backup
    }
    inputs.push(card(
     hint('检测到当前标签页的非敏感本地预览（1 小时内有效）。验证有效安装令牌后将以服务器数据库断点为准同步进度；管理员账号与密码从未保存。|Local non-sensitive tab preview found (kept 1 hour). After verifying a valid setup token, server-saved progress takes precedence; admin details are never saved.|このタブに1時間有効のローカルプレビューがあります。有効なトークンを検証するとサーバー保存の進捗が優先されます。'),
     facts(summary),
     btn('丢弃本地预览|Discard local preview|ローカルプレビューを破棄',()=>{forgetInstallation();state.refresh()},'outline')
    ))
   }
  }
  if(i===1){
   const resumeTarget=Number(runtime.resumeStep||0)
   if(runtime.serverRestored&&resumeTarget>=2){
    const summary:Data={
     step:t(stages[resumeTarget]),
     ...(progress.siteName?{siteName:progress.siteName}:{}),
     ...(progress.hardwareProfile?{hardwareProfile:hardwareProfileName(progress.hardwareProfile)}:{}),
     registration:progress.registration,
     backup:progress.backup
    }
    const envBlocked=!isEnvReady(runtime.checks)
    const envAlert=envBlocked
     ?h('p','error snapAlert wrap',t('已恢复断点，但重新核验环境发现阻断项。确认管理员信息后将先进入「默认存储池与环境」修复并重新检查，不会丢失已保存的选项。|Checkpoint restored, but environment re-verification found blocking issues. After re-entering administrator details, you will be taken to Environment check first without losing saved options.|進捗を復元しましたが、環境再検証で必須項目のエラーが見つかりました。管理者情報を入力後、保存済み設定を保ったまま環境チェック画面へ進みます。'))
     :(progress.backup&&runtime.checks?.backupReady!==true
      ?h('p','envNotice wrap',t('提示：断点中已勾选定期备份，但当前核验显示独立备份目录不可用；进入第 6 步后可修复并重新核验以保留原计划，或改为暂不开启。|Notice: backups were enabled in your checkpoint, but the backup directory is currently unavailable; in step 6 you can fix and re-check to keep the schedule or skip for now.|注意：前回の進捗で定期バックアップが選択されていましたが、現在バックアップ先が利用できません。ステップ6で修正して再確認するか、無効に変更できます。'))
      :null)
    if(envBlocked&&envAlert)envAlert.role='alert'
    inputs.push(card(
     h('strong','',t('已从服务器恢复安装进度|Setup progress restored from server|サーバーからセットアップ進捗を復元しました')),
     hint('已通过同一有效安装令牌恢复已完成步骤与非敏感选项。为保护安全，管理员账号与密码从未保存，重新填写后将直接回到上次断点且不丢失已选选项。|Completed steps and non-sensitive options were restored using the same valid token. Administrator credentials are never saved; re-enter them here to jump right back to your checkpoint.|同じ有効トークンで完了済み手順と非機密設定を復元しました。安全のため管理者情報とパスワードは保存されません。再入力すると選択内容を保ったまま前回の手順へ戻ります。'),
     envAlert,
     facts(summary),
     btn('丢弃已保存进度并重新开始|Discard saved progress and start over|保存済み進捗を破棄して最初から',discardAllProgress,'outline')
    ))
   }
   const uEl=input('username','text',runtime.username||'');uEl.autocomplete='username'
   const emEl=input('email','email',runtime.email||'');emEl.autocomplete='email'
   const dnEl=input('displayName','text',runtime.displayName||'');dnEl.autocomplete='name';dnEl.placeholder=t('选填（1–40 字符，留空使用用户名）|Optional (1–40 chars; defaults to username)|任意（1〜40文字・空欄はユーザー名）')
   const password=input('password','password',runtime.password||''),confirm=input('confirm','password',runtime.confirm??runtime.password??'')
   userEl=uEl;displayEl=dnEl;passEl=password;confirmEl=confirm
   password.autocomplete=confirm.autocomplete='new-password'
   const meter=h('meter');meter.max=4
   const rLen=h('li'),rSame=h('li'),rWeak=h('li'),rMatch=h('li')
   const rulesList=h('ul','pwRules',rLen,rSame,rWeak,rMatch)
   rulesList.id='setup-pw-rules-'+(++setupErrSeq)
   password.dataset.baseDesc=rulesList.id
   password.setAttribute('aria-describedby',rulesList.id)
   const syncAdmin=()=>{
    runtime.username=uEl.value
    runtime.email=emEl.value
    runtime.displayName=dnEl.value
    runtime.password=password.value
    runtime.confirm=confirm.value
    const pw=password.value
    const chk=checkAdminPassword(pw,uEl.value,emEl.value,dnEl.value)
    const matchOk=!!pw&&pw===confirm.value
    const chars=[...pw].length
    meter.value=Number(chars>=10)+Number(chars>=16)+Number(/[0-9]/.test(pw))+Number(/[^a-zA-Z0-9]/.test(pw))
    const mark=(li:HTMLElement,ok:boolean,txt:string)=>{li.className=ok?'ok':'';li.textContent=(ok?'✓ ':'○ ')+t(txt)}
    mark(rLen,chk.lenOk,'长度在 10 至 128 个字符之间|10 to 128 characters|10～128文字')
    mark(rSame,chk.notSame,'不与用户名、邮箱或显示名称相同|Different from username, email, and display name|ユーザー名・メール・表示名と異なること')
    mark(rWeak,chk.notWeak,'不使用常见弱密码|Not a common weak password|よく使われる弱いパスワードではないこと')
    mark(rMatch,matchOk,'两次输入的密码一致|Confirmation matches password|確認用パスワードが一致')
   }
   for(const el of [uEl,emEl,dnEl,password,confirm]){el.addEventListener('input',syncAdmin);el.addEventListener('compositionend',syncAdmin)}
   syncAdmin()
   inputs.push(
    field(labels.username,uEl,true),
    hint('支持字母、数字、下划线、点或连字符（1–64 个字符）。|Letters, numbers, underscores, dots, or hyphens (1–64 characters).|英数字・アンダースコア・ドット・ハイフン（1～64文字）。'),
    field(labels.email,emEl),
    field(labels.displayName,dnEl),
    field(labels.password,secretInputRow(password),true),
    meter,
    rulesList,
    field('确认密码|Confirm password|パスワードの確認',secretInputRow(confirm),true),
    hint('本步骤不提前创建账号也不强制绑定二次验证；所有设置将在最后一步原子提交，二次验证可安装后在「个人设置」自愿开启。|No account is created yet and two-step verification is optional; everything commits atomically on the final step, and 2FA can be enabled later in Settings.|この手順ではまだアカウントを作成せず二段階認証も任意です。最終手順で一括作成されます。')
   )
  }
  if(i===2){
   const site=input('siteName','text',runtime.siteName||progress.siteName||brand())
   siteEl=site
   const syncSiteName=()=>{const sn=site.value.trim();runtime.siteName=site.value;progress.siteName=sn;if(Array.from(sn).length<=80){persist();scheduleServerSave()}}
   site.oninput=syncSiteName
   site.addEventListener('compositionend',syncSiteName)
   const detectedHeaders=div(hint('正在读取当前请求来源与转发头…|Reading current request origin and forwarded headers…|リクエスト元と転送ヘッダーを取得中…'))
   if(runtime.token){
    void response('/setup/diagnose?check=headers','GET',undefined,{'X-Setup-Token':String(runtime.token)},stepSig)
     .then(r=>r.json())
     .then((d:Data)=>{
      if(stepSig.aborted||!detectedHeaders.isConnected||runtime.currentStep!==2)return
      detectedHeaders.replaceChildren(
       facts({
        host:d.host||'—',
        expectedOrigin:d.expectedOrigin||'—',
        clientIp:d.clientIp||d.remoteAddr||'—',
        remoteAddr:d.remoteAddr||'—',
        trustedProxyScope:d.trustedProxyScope||(d.trustedProxyConfigured?'local_loopback_only':'none'),
        clientIpFromProxy:!!d.clientIpFromProxy,
        forwardedFor:d.forwardedFor||'—',
        forwardedProto:d.forwardedProto||'—',
        forwardedHost:d.forwardedHost||'—'
       }),
       hint(d.trustedProxyConfigured
        ?'当前已启用站内回环代理信任（DRIVE_TRUST_LOCAL_PROXY=1）：仅采信来自 127.0.0.1/::1 受信代理的单一规范化 X-Forwarded-For，直连、外部代理及多值伪造头一律忽略（外部可信代理 CIDR 待 ADR 0009 签批）；代理诊断失败项不阻止继续安装，但会在仪表盘显示提醒。|In-stack loopback proxy trust (DRIVE_TRUST_LOCAL_PROXY=1) is enabled: only a single normalized X-Forwarded-For from 127.0.0.1/::1 is accepted; direct, external-proxy, and multi-value forged headers remain ignored (external proxy CIDRs await ADR 0009). Proxy diagnostic failures do not block setup, and will show a warning on the Dashboard.|内部ループバック代理信頼（DRIVE_TRUST_LOCAL_PROXY=1）有効：127.0.0.1/::1 の単一正規化 X-Forwarded-For のみ採用し、直接・外部代理・複数値の偽装ヘッダーは無視します（外部代理CIDRは ADR 0009 待ち）。プロキシ診断の失敗はインストールを妨げませんがダッシュボードに警告を表示します。'
        :'当前首版按本地回环 DRIVE_ORIGIN 与直连地址校验（未启用站内回环代理信任且未批准外部可信代理 CIDR 前忽略伪造 X-Forwarded-For）；代理诊断失败项不阻止继续安装，但会在仪表盘显示提醒。|First release validates against local DRIVE_ORIGIN and direct peer (untrusted X-Forwarded-For is ignored unless in-stack local proxy trust is enabled; external proxy CIDRs await ADR 0009). Proxy diagnostic failures do not block setup, and will show a warning on the Dashboard.|初版はローカル DRIVE_ORIGIN と直接接続元で検証し（内部代理信頼が無効かつ外部代理CIDR未承認のため X-Forwarded-For は無視）、プロキシ診断の失敗はインストールを妨げませんがダッシュボードに警告を表示します。')
      )
     })
     .catch(()=>{
      if(!stepSig.aborted&&detectedHeaders.isConnected&&runtime.currentStep===2)detectedHeaders.replaceChildren(hint('暂未自动读取到请求头摘要，可点击下方「运行代理诊断」完整核验。|Could not auto-read request headers; run Proxy diagnostics below for full checks.|ヘッダー概要を自動取得できませんでした。下のプロキシ診断を実行してください。'))
     })
   }
   inputs.push(
    field(labels.siteName,site,true),
    hint('当前浏览器访问地址（由本地服务器与反向代理决定）：|Current browser origin (determined by local server and reverse proxy):|現在のアクセス先オリジン（サーバーとプロキシにより決定）：'),
    h('code','wrap',location.origin),
    detectedHeaders
   )
   const result=div()
   let sameOriginSeq=0
   inputs.push(btn('检查同源连接|Check same-origin connection|接続確認',async()=>{
    const mySeq=++sameOriginSeq
    const status=await api('/setup','GET',undefined,stepSig)
    if(stepSig.aborted||mySeq!==sameOriginSeq||!result.isConnected||runtime.currentStep!==2)return
    if(status.installed!==false){
     await detectInstalled()
     return
    }
    const okMsg=t('站点接口同源可访问。|Same-origin site endpoint is reachable.|同一オリジンで接続できました。')
    result.replaceChildren(h('p','muted wrap',okMsg))
    announceStatus(okMsg)
   },'outline'),result)
  }
  let envHost:HTMLElement|null=null
  let hwPanel:ReturnType<typeof hardwarePanel>|null=null
  let formEl:HTMLFormElement|null=null
  let recoverRow:HTMLElement|null=null
  let updateStep6Env:((checking?:boolean,checkErr?:string,is403?:boolean)=>void)|null=null
  let renderStep4Error:((errMsg:string,is403?:boolean)=>void)|null=null
  const verifyAgain=()=>btn('返回第 1 步重新验证令牌|Return to step 1 to verify the token again|ステップ1に戻ってトークンを再確認',()=>{
   if(stepSig.aborted||!main.isConnected||completionState||installPhase)return
   runtime.envTokenRejected=true
   show(0,true)
  },'outline')
  const recheckFromServer=async(translate403=true,reqSignal?:AbortSignal)=>{
   const seq=++envCheckSeq
   try{
    const res=await api<Data>('/setup/check','POST',{token:runtime.token},reqSignal)
    if(reqSignal?.aborted||seq!==envCheckSeq||!main.isConnected||completionState)return false
    delete runtime.envTokenRejected
    runtime.checks=res
    return true
   }catch(e){
    if(reqSignal?.aborted||seq!==envCheckSeq||!main.isConnected||completionState)return false
    delete runtime.checks
    if(e instanceof ApiError&&e.status===403){
     runtime.envTokenRejected=true
     if(await detectInstalled())return false
     if(translate403)throw Error(t(tokenExpiredMsg))
    }
    throw e
   }
  }
  async function runStep4Recheck(restoreFocus=false){
   const startBenchGen=hwPanel?.benchGen()??0
   try{
    const ok=await recheckFromServer(false,stepSig)
    if(!ok||stepSig.aborted||!main.isConnected||runtime.currentStep!==3)return
    renderStep4Panel()
    hwPanel?.update(
     runtime.checks?.hardwareProfile,
     {profileId:progress.hardwareProfile,benchSkipped:progress.benchSkipped},
     {preserveBenchmark:(hwPanel?.benchGen()??0)!==startBenchGen}
    )
    if(isEnvReady(runtime.checks)){
     recoverRow?.remove();recoverRow=null
     const formErr=formEl?.querySelector<HTMLElement>(':scope > .error')
     if(formErr)formErr.textContent=''
     if(restoreFocus)announceStatus(t('环境检查已更新，全部阻断项已通过。|Environment check updated; all blocking checks passed.|環境チェックを更新しました。必須項目はすべて合格です。'))
    }
   }catch(e){
    if(stepSig.aborted||!main.isConnected||runtime.currentStep!==3)return
    const is403=e instanceof ApiError&&e.status===403
    renderStep4Error?.(is403?t(tokenExpiredMsg):message(e),is403)
    hwPanel?.update(
     {},
     {profileId:progress.hardwareProfile,benchSkipped:progress.benchSkipped},
     {preserveBenchmark:(hwPanel?.benchGen()??0)!==startBenchGen}
    )
   }
   if(restoreFocus){
    const focusBtn=envHost?.querySelector<HTMLElement>('[data-recheck-env="1"]')
    if(focusBtn?.isConnected)focusBtn.focus({preventScroll:true})
   }
  }
  function renderStep4Panel(){
   if(!envHost)return
   envHost.replaceChildren(storageOverview(runtime.checks,()=>runStep4Recheck(true)))
  }
  renderStep4Error=(errMsg:string,is403=false)=>{
   if(!envHost)return
   const alertBox=h('p','error snapAlert wrap',t('✕ 无法向服务器核验当前环境（不沿用旧检查结果）：|✕ Could not verify the current server environment (previous results are not reused): |✕ 現在のサーバー環境を検証できませんでした（前回の結果は流用しません）：')+errMsg)
   alertBox.role='alert'
   const retryBtn=btn('重新检查环境|Re-run environment check|環境を再チェック',()=>runStep4Recheck(true),'outline')
   retryBtn.dataset.recheckEnv='1'
   envHost.replaceChildren(card(
    title('服务器环境检查|Server environment check|サーバー環境チェック'),
    alertBox,
    h('div','row envActions',retryBtn,is403?verifyAgain():null)
   ))
  }
  if(i===3){
   envHost=div()
   const hasTok=!!runtime.token
   if(hasTok){
    envHost.replaceChildren(card(
     title('服务器环境检查|Server environment check|サーバー環境チェック'),
     h('p','envNotice wrap',t('正在向服务器实时核验存储挂载与环境状态（不会触发磁盘测速）…|Checking live storage mount and environment status with the server (never runs disk benchmarks)…|サーバーのストレージマウントと環境状態をリアルタイム確認中（ディスク計測は自動実行しません）…'))
    ))
   }else{
    renderStep4Panel()
   }
   hwPanel=hardwarePanel({
    mode:'setup',
    canControl:true,
    initialData:hasTok?undefined:runtime.checks?.hardwareProfile,
    headers:()=>({'X-Setup-Token':String(runtime.token||'')}),
    selectedProfile:progress.hardwareProfile||undefined,
    benchSkipped:progress.benchSkipped,
    signal:stepSig,
    onStateChange:(view,sel)=>{
     if(runtime.checks&&typeof runtime.checks==='object')runtime.checks.hardwareProfile=view
     const nextProf=validHwProfile(sel.profileId)
     const changed=progress.hardwareProfile!==nextProf||progress.benchSkipped!==sel.benchSkipped
     progress.hardwareProfile=nextProf
     progress.benchSkipped=!!sel.benchSkipped
     if(changed){
      persist()
      scheduleServerSave()
     }
    }
   })
   if(hasTok)void runStep4Recheck(false)
   const resumeAfter=Number(runtime.resumeAfterEnv||0)
   if(resumeAfter>3&&resumeAfter<=5){
    inputs.push(h('p','envNotice wrap',t('修复阻断项并重新检查通过后，点击「下一步」将直接返回断点步骤：|After fixing blocking issues and passing the re-check, clicking Next will return directly to your checkpoint step: |必須項目を修正して再チェックに合格すると、「次へ」で前回の手順へ戻ります：')+t(stages[resumeAfter])))
   }
   inputs.push(
    envHost,
    hwPanel.el,
    hint('点击「下一步」时会再次向服务器核验全部环境检查项（不会自动触发磁盘测速）；任一阻断项失败将阻止继续安装。|Clicking Next re-verifies all environment checks with the server (without auto-running disk benchmarks); any failed blocking check prevents continuing.|「次へ」を押すとサーバーで環境チェックを再検証します（ディスク計測は自動実行しません）。必須項目が不合格の場合は続行できません。')
   )
  }
  if(i===4){
   inputs.push(
    hint('默认使用内置人机验证，无需外部服务。|Built-in verification is enabled by default and requires no external service.|内蔵の人為確認を使用するため、外部サービスは不要です。'),
    field(labels.registration,input('registration','checkbox',progress.registration)),
    field('新用户需审核|Require approval|登録を承認制にする',input('approval','checkbox',progress.approval)),
    hint('默认关闭公开注册（仅限邀请）。管理员与超级管理员均自愿开启二次验证。|Public registration is off by default (invite-only). Two-step verification is optional for administrators.|初期設定では公開登録オフ（招待制）です。管理者の二段階認証は任意です。')
   )
  }
  let step6Yes:HTMLInputElement|null=null
  let step6No:HTMLInputElement|null=null
  let step6Checking=false
  let backupRevision=0
  if(i===5){
   const step6EnvHost=div()
   const step6BackupAlertHost=div()
   const step6BackupInfoHost=div()
   const yes=input('plan','radio','on'),no=input('plan','radio','off')
   step6Yes=yes;step6No=no
   const schedule=div(
    numberField('intervalHours','备份间隔（小时）|Interval (hours)|間隔（時間）',progress.intervalHours,1,168),
    numberField('retainDays','保留天数|Retention (days)|保持日数',progress.retainDays,1,365)
   )
   const sync=()=>{schedule.hidden=!yes.checked;schedule.querySelectorAll('input').forEach(e=>e.disabled=!yes.checked)}
   yes.onchange=no.onchange=sync
   async function runStep6Recheck(restoreFocus=false){
    backupRevision++
    try{
     const ok=await recheckFromServer(false,stepSig)
     if(!ok||stepSig.aborted||!main.isConnected||runtime.currentStep!==5)return
     syncStep6EnvUI(false)
     if(isEnvReady(runtime.checks)){
      recoverRow?.remove();recoverRow=null
      const formErr=formEl?.querySelector<HTMLElement>(':scope > .error')
      if(formErr)formErr.textContent=''
      if(restoreFocus)announceStatus(t('环境与备份目录核验已更新。|Environment and backup directory checks updated.|環境とバックアップ先の確認を更新しました。'))
     }
    }catch(e){
     if(stepSig.aborted||!main.isConnected||runtime.currentStep!==5)return
     const is403=e instanceof ApiError&&e.status===403
     syncStep6EnvUI(false,is403?t(tokenExpiredMsg):message(e),is403)
    }
    if(restoreFocus){
     const focusBtn=box.querySelector<HTMLElement>('[data-recheck-env="1"]')
     if(focusBtn?.isConnected)focusBtn.focus({preventScroll:true})
    }
   }
   const makeStep6RecheckBtn=()=>{
    const b=btn('重新核验环境|Re-check environment|環境を再確認',()=>runStep6Recheck(true),'outline')
    b.dataset.recheckEnv='1'
    return b
   }
   function syncStep6EnvUI(checking=false,checkErr='',is403=false){
    step6Checking=checking
    const readyNow=!checking&&!checkErr&&isEnvReady(runtime.checks)
    const backupReady=!checking&&!checkErr&&runtime.checks?.backupReady===true
    const backupSameDisk=!checking&&!checkErr&&runtime.checks?.backupSameDisk===true
    const backupItem=envCheckList(runtime.checks).find(c=>c.id==='backup_dir')
    const backupDetail=backupItem?backupCheckDetail(backupItem.code,(backupItem.facts&&typeof backupItem.facts==='object'?backupItem.facts:{}) as Data):''
    if(checking){
     step6EnvHost.replaceChildren(h('p','envNotice wrap',t('正在向服务器实时核验当前环境与存储挂载状态…|Checking live environment and storage mount status with the server…|サーバーの環境とストレージマウント状態をリアルタイム確認中…')))
    }else if(checkErr){
     const errBox=h('p','error snapAlert wrap',t('✕ 无法核验当前服务器环境（不沿用旧检查结果）：|✕ Could not verify the current server environment (previous results are not reused): |✕ 現在のサーバー環境を検証できませんでした（前回の結果は流用しません）：')+checkErr)
     errBox.role='alert'
     step6EnvHost.replaceChildren(errBox,h('div','row envActions',btn('前往环境检查|Open environment check|環境チェックへ',()=>{runtime.resumeAfterEnv=5;show(3,true)},'outline'),makeStep6RecheckBtn(),is403?verifyAgain():null))
    }else if(!readyNow){
     const alertText=hasMountLostCheck(runtime.checks)
      ?t('✕ 默认存储池挂载设备在运行期发生变化，已阻止完成安装。请恢复原挂载后点击「重新核验环境」，或前往第 4 步查看详情。|✕ The default storage pool mount device changed at runtime, so setup completion is blocked. Restore the original mount and click Re-check environment, or open step 4 for details.|✕ 既定ストレージプールのマウントデバイスが実行中に変化したため、セットアップ完了を遮断しました。元のマウントを復旧して「環境を再確認」するか、ステップ4で詳細を確認してください。')
      :t('✕ 当前环境检查存在阻断项，完成安装前须先修复并通过核验。|✕ Blocking environment checks are currently failing; fix and verify them before completing setup.|✕ 必須の環境チェックに不合格の項目があります。完了前に修正して再確認してください。')
     const alertBox=h('p','error snapAlert wrap',alertText)
     alertBox.role='alert'
     step6EnvHost.replaceChildren(alertBox,h('div','row envActions',btn('前往环境检查|Open environment check|環境チェックへ',()=>{runtime.resumeAfterEnv=5;show(3,true)},'outline'),makeStep6RecheckBtn()))
    }else{
     step6EnvHost.replaceChildren()
    }
    if(!checking&&!checkErr&&!backupReady&&progress.backup){
     const changedAlert=h('p','error snapAlert wrap',t('断点中已选择「开启定期备份」，但当前核验显示独立备份目录不可用。请先在服务器修复后点击「重新核验环境」保留原备份计划，或选择下方「暂不开启」继续安装。|Your checkpoint had scheduled backups enabled, but the backup directory is now unavailable. Fix it on the server and click Re-check environment to keep your schedule, or choose Skip for now.|進捗では定期バックアップが有効でしたが、現在バックアップ先が利用できません。サーバー側を修正して「環境を再確認」すると元の予定を保持できます。または「今は有効にしない」を選択してください。')+(backupDetail?' '+backupDetail:''))
     changedAlert.role='alert'
     step6BackupAlertHost.replaceChildren(changedAlert)
    }else if(!checking&&!checkErr&&backupReady){
     const bkFacts=(backupItem?.facts&&typeof backupItem.facts==='object'?backupItem.facts:{}) as Data
     const hasUnknown=backupItem?.status==='unknown'||backupItem?.code==='stat_failed'||(Array.isArray(bkFacts.unknownPools)&&bkFacts.unknownPools.length>0)||bkFacts.stateUnknown===true
     const alerts:HTMLElement[]=[]
     if(backupSameDisk){
      alerts.push(h('p','envNotice wrap','! '+setupBackupSameDiskCopy(String(backupItem?.code||''),bkFacts)))
     }
     if(hasUnknown){
      alerts.push(h('p','envNotice wrap','! '+setupBackupUnknownCopy(bkFacts)))
     }
     if(!backupSameDisk&&!hasUnknown&&backupItem?.code==='separate_fs'){
      alerts.push(hint('备份目录与程序状态目录及已检测本地存储池位于不同文件系统挂载点（仅证明文件系统不同，无法单独证明位于独立物理硬盘，实际盘位请在宿主机核实）。|Backup directory is on a distinct filesystem mount from program state and checked local storage pools (proves different filesystems only, not separate physical drives; verify host drives).|バックアップ先は状態領域および確認済みローカルプールとは別のファイルシステムにマウントされています（ファイルシステムの違いのみを示し、独立物理ディスクの証明ではありません）。'))
     }
     step6BackupAlertHost.replaceChildren(...alerts)
    }else{
     step6BackupAlertHost.replaceChildren()
    }
    yes.disabled=!backupReady
    // A pending or failed directory check is not a decision to skip backups.
    yes.checked=backupReady&&progress.backup;no.checked=!progress.backup
    sync()
    const infoKids:Child[]=[
     checking
      ?hint('正在核验备份目录状态…|Checking backup directory status…|バックアップ先の状態を確認中…')
      :backupReady
       ?hint('逻辑快照可帮助恢复误删的数据。同机备份无法防止整机丢失，请另行妥善保管主密钥。|Snapshots help recover from accidental deletion. Local copies cannot protect against total server loss; keep the master key safely backed up separately.|スナップショットで誤削除から復旧できます。同一サーバーの紛失には対応できないため、マスターキーは別に保管してください。')
       :(backupDetail?h('p','muted wrap',backupDetail):hint('当前未配置独立的服务器备份目录，暂无法在此开启。请先在服务器挂载独立的 0700 备份目录并点击「重新核验环境」，或安装后在「管理后台 -> 存储与灾备」随时开启。|No separate server backup directory is configured yet. Mount an isolated 0700 backup directory and click Re-check environment, or enable backups later in Admin → Storage and recovery.|独立したサーバーバックアップ先が未設定のため現在は有効化できません。独立した0700の保存先を設定して「環境を再確認」するか、完了後に管理画面で有効にしてください。')),
     readyNow?h('div','row envActions',makeStep6RecheckBtn()):null
    ]
    step6BackupInfoHost.replaceChildren(...infoKids.filter((x):x is Node=>x instanceof Node))
   }
   updateStep6Env=(checking=false,checkErr='',is403=false)=>syncStep6EnvUI(checking,checkErr,is403)
   const hasTok=!!runtime.token
   syncStep6EnvUI(hasTok)
   if(hasTok)void runStep6Recheck(false)
   const options=div(
    card(
     field('开启定期备份（推荐）|Schedule backups (recommended)|定期バックアップを有効化（推奨）',yes),
     step6BackupInfoHost
    ),
    card(field('暂不开启|Skip for now|今は有効にしない',no))
   )
   options.setAttribute('role','radiogroup')
   options.setAttribute('aria-label',t(stages[5]))
   inputs.push(
    step6EnvHost,
    step6BackupAlertHost,
    options,
    schedule,
    hint('提交后将再次核验环境、原子创建超级管理员账号、清理安装断点、自动登录并应用上述安全与备份设置。|Submitting re-verifies the environment, atomically creates the super administrator, clears the setup checkpoint, signs in, and applies the selected security and backup policies.|送信時に環境を再確認し、最高管理者を原子的に作成して進捗を消去し、ログイン後に設定を適用します。')
   )
  }
  const submitLabel=i===5?'完成安装|Complete setup|セットアップを完了'
   :(i===1&&runtime.serverRestored&&Number(runtime.resumeStep)>=2?'确认并返回断点|Continue to checkpoint|前回の手順へ戻る':next)
  let formErrId=''
  const clearFieldInvalid=(target?:HTMLElement|null)=>{
   const els=target?[target]:Array.from(formEl?.querySelectorAll<HTMLElement>('[aria-invalid]')||[])
   for(const el of els){
    el.removeAttribute('aria-invalid')
    const baseDesc=el.dataset.baseDesc||''
    if(baseDesc)el.setAttribute('aria-describedby',baseDesc)
    else el.removeAttribute('aria-describedby')
   }
  }
  const focusControl=(el?:HTMLElement|null)=>{
   if(el&&el.isConnected&&!(el as HTMLButtonElement).disabled)el.focus({preventScroll:true})
  }
  const failField=(el:HTMLElement|null|undefined,msg:string):never=>{
   clearFieldInvalid()
   if(el&&(el instanceof HTMLInputElement||el instanceof HTMLTextAreaElement||el instanceof HTMLSelectElement)){
    el.setAttribute('aria-invalid','true')
    const baseDesc=el.dataset.baseDesc||''
    const desc=[baseDesc,formErrId].filter(Boolean).join(' ')
    if(desc)el.setAttribute('aria-describedby',desc)
    focusControl(el)
   }else{
    focusControl(el)
   }
   throw Error(msg)
  }
  const focusRecovery=(container:HTMLElement|null|undefined,fallbackEl?:HTMLElement|null)=>{
   const b=container?.querySelector<HTMLElement>('button:not(:disabled)')
   focusControl(b||fallbackEl)
  }
  const f=form(submitLabel,async v=>{
   clearFieldInvalid()
   recoverRow?.remove();recoverRow=null
   if(i===0){
    const tok=String(v.token||'').trim()
    if(!tok)failField(tokenEl,t('请输入一次性安装令牌。|Enter the one-time setup token.|ワンタイムセットアップトークンを入力してください。'))
    const seq=++envCheckSeq
    try{
     const res=await api<Data>('/setup/check','POST',{token:tok},stepSig)
     if(stepSig.aborted||seq!==envCheckSeq||!main.isConnected||completionState||runtime.currentStep!==0)return
     runtime.checks=res
     runtime.token=tok
     applyServerProgress(res.progress)
     if(!res.progress){
      const synced=await saveServerProgress(1)
      if(!synced||stepSig.aborted||!main.isConnected||runtime.currentStep!==0)return
      progress.step=1
      persist()
     }
    }catch(e){
     if(stepSig.aborted||seq!==envCheckSeq||!main.isConnected||completionState||runtime.currentStep!==0)return
     if(e instanceof ApiError&&e.status===403){
      if(await detectInstalled())return
      failField(tokenEl,t('无法验证安装令牌，请核对服务器最新启动日志后重试。|Could not verify the setup token. Check the latest server startup log and retry.|セットアップトークンを確認できません。最新のサーバー起動ログを確認して再試行してください。'))
     }
     focusControl(tokenEl)
     throw e
    }
    show(1,true)
    return
   }
   if(i===1){
    const uname=String(v.username||'').trim()
    const emailVal=String(v.email||'').trim()
    const dnCheck=validateDisplayNameInput(String(v.displayName||''),true)
    const displayVal=dnCheck.value
    const pw=String(v.password||''),cf=String(v.confirm||'')
    Object.assign(runtime,{username:uname,email:emailVal,displayName:displayVal,password:pw,confirm:cf})
    if(!usernameRe.test(uname))failField(userEl,t('用户名需为 1 至 64 个字母、数字、下划线、点或连字符。|Username must be 1–64 letters, numbers, underscores, dots, or hyphens.|ユーザー名は1～64文字の英数字・_・.・-で入力してください。'))
    if(dnCheck.error)failField(displayEl,dnCheck.error)
    const chk=checkAdminPassword(pw,uname,emailVal,displayVal)
    if(!chk.ok)failField(passEl,t('密码需为 10 至 128 个字符，且不得与用户名/邮箱/显示名称相同或使用常见弱密码。|Use 10–128 characters, distinct from username/email/display name, and avoid common weak passwords.|10～128文字で、ユーザー名・メール・表示名と異なる安全なパスワードを設定してください。'))
    if(pw!==cf)failField(confirmEl,t('两次输入的密码不一致|Passwords do not match|確認用パスワードが一致しません'))
    const targetStep=Number(runtime.resumeStep)>=2?Number(runtime.resumeStep):2
    const nextStep=Math.max(progress.step,targetStep)
    try{
     const synced=await saveServerProgress(nextStep)
     if(!synced||stepSig.aborted||!main.isConnected||runtime.currentStep!==1)return
    }catch(e){
     if(stepSig.aborted||!main.isConnected||runtime.currentStep!==1)return
     if(e instanceof ApiError&&e.status===403){
      if(await detectInstalled())return
      recoverRow=row(verifyAgain())
      f.append(recoverRow)
      focusRecovery(recoverRow)
      throw Error(t(tokenExpiredMsg))
     }
     if(e instanceof ApiError&&e.status===409){
      recoverRow=row(btn('刷新服务器进度|Reload server progress|サーバー進捗を再取得',async()=>{
       const ok=await recheckFromServer(true,stepSig)
       if(!ok||stepSig.aborted||!main.isConnected||runtime.currentStep!==1)return
       applyServerProgress(runtime.checks?.progress)
       show(1,true)
      },'outline'))
      f.append(recoverRow)
      focusRecovery(recoverRow)
     }
     throw e
    }
    let destStep=targetStep
    if(targetStep>=3){
     try{
      const ok=await recheckFromServer(false,stepSig)
      if(!ok||stepSig.aborted||!main.isConnected||runtime.currentStep!==1)return
     }catch(e){
      if(stepSig.aborted||!main.isConnected||runtime.currentStep!==1)return
      if(e instanceof ApiError&&e.status===403){
       recoverRow=row(verifyAgain())
       f.append(recoverRow)
       focusRecovery(recoverRow)
       throw Error(t(tokenExpiredMsg))
      }
      throw e
     }
     if(!isEnvReady(runtime.checks)&&targetStep>3){
      runtime.resumeAfterEnv=targetStep
      destStep=3
     }else runtime.resumeAfterEnv=0
    }else runtime.resumeAfterEnv=0
    runtime.resumeStep=0
    runtime.serverRestored=false
    progress.step=nextStep
    const saved=persist()
    show(destStep,true)
    if(!saved)box.prepend(hint('当前浏览器限制了会话存储，进度仍已保存在服务器数据库（使用同一有效令牌可恢复）。|Session storage is unavailable, but progress is saved on the server for this token.|セッションストレージは無効ですが、進捗はサーバーに保存されています。'))
    return
   }
   if(i===2){
    const sn=String(v.siteName||'').trim()
    if(!sn)failField(siteEl,t('请输入站点名称|Enter a site name|サイト名を入力してください'))
    if(Array.from(sn).length>80)failField(siteEl,t('站点名称不能超过 80 个字符|Site name cannot exceed 80 characters|サイト名は 80 文字以内で入力してください'))
    runtime.siteName=progress.siteName=sn
   }
   if(i===3){
    if(hwPanel?.isRunning()){
     focusControl(hwPanel.el.querySelector<HTMLElement>('[data-hw-focus="cancel"]'))
     throw Error(t('磁盘基准测试正在执行中，请等待测速完成或点击「取消测速」后再继续下一步。|A disk benchmark is currently running. Wait for it to finish or click Cancel benchmark before continuing.|ディスクベンチマークを実行中です。完了を待つか「計測を中止」してから次へ進んでください。'))
    }
    if(hwPanel){
     const sel=hwPanel.selected()
     progress.hardwareProfile=validHwProfile(sel.profileId)
     progress.benchSkipped=!!sel.benchSkipped
    }
    const startBenchGen=hwPanel?.benchGen()??0
    try{
     const ok=await recheckFromServer(false,stepSig)
     if(!ok||stepSig.aborted||!main.isConnected||runtime.currentStep!==3)return
    }catch(e){
     if(stepSig.aborted||!main.isConnected||runtime.currentStep!==3)return
     const is403=e instanceof ApiError&&e.status===403
     renderStep4Error?.(is403?t(tokenExpiredMsg):message(e),is403)
     hwPanel?.update(
      {},
      {profileId:progress.hardwareProfile,benchSkipped:progress.benchSkipped},
      {preserveBenchmark:(hwPanel?.benchGen()??0)!==startBenchGen}
     )
     if(is403){
      recoverRow=row(verifyAgain())
      f.append(recoverRow)
      focusRecovery(recoverRow)
      throw Error(t(tokenExpiredMsg))
     }
     focusControl(envHost?.querySelector<HTMLElement>('[data-recheck-env="1"]'))
     throw e
    }
    renderStep4Panel()
    hwPanel?.update(
     runtime.checks?.hardwareProfile,
     {profileId:progress.hardwareProfile,benchSkipped:progress.benchSkipped},
     {preserveBenchmark:(hwPanel?.benchGen()??0)!==startBenchGen}
    )
    if(!isEnvReady(runtime.checks)){
     focusControl(envHost?.querySelector<HTMLElement>('[data-recheck-env="1"]'))
     throw Error(hasMountLostCheck(runtime.checks)
      ?t('默认存储池挂载设备在运行期发生变化，已阻止继续安装。请核查并恢复原挂载后点击「重新检查环境」通过再继续。|The default storage pool mount device changed at runtime; continuing is blocked. Restore the original mount and pass Re-run environment check before continuing.|既定ストレージプールのマウントデバイスが実行中に変化したため続行を遮断しました。元のマウントを復旧して「環境を再チェック」に合格してから続行してください。')
      :t('存在未通过的阻断性环境检查，请按上方说明修复并点击「重新检查环境」通过后再继续。|Blocking environment checks have not passed. Follow the steps above and pass the re-check before continuing.|必須の環境チェックに不合格の項目があります。上記の手順で修正して再チェックに合格してから続行してください。'))
    }
   }
   if(i===4){progress.registration=!!v.registration;progress.approval=!!v.approval}
   if(i===5){
    const submittedRevision=backupRevision
    const requireCurrentPlan=()=>{
     if(submittedRevision!==backupRevision||v.plan!==(progress.backup?'on':'off')){
      throw Error(t('尚未提交安装。请核对备份选项，再点击「完成安装」。|Setup was not submitted. Review your backup settings and select Complete setup again.|セットアップは送信されていません。バックアップ設定を確認し、もう一度「セットアップを完了」を選択してください。'))
     }
    }
    if(v.plan==='on'){
     const ihEl=f.elements.namedItem('intervalHours') as HTMLInputElement|null
     const rdEl=f.elements.namedItem('retainDays') as HTMLInputElement|null
     const ih=Number(v.intervalHours)
     const rd=Number(v.retainDays)
     if(!Number.isInteger(ih)||ih<1||ih>168){
      failField(ihEl,t('备份间隔需为 1 至 168 之间的整数小时。|Backup interval must be an integer between 1 and 168 hours.|バックアップ間隔は 1～168 の整数時間で入力してください。'))
     }
     if(!Number.isInteger(rd)||rd<1||rd>365){
      failField(rdEl,t('保留天数需为 1 至 365 之间的整数。|Retention days must be an integer between 1 and 365.|保持日数は 1～365 の整数で入力してください。'))
     }
    }
    try{
     const ok=await recheckFromServer(false,stepSig)
     if(!ok||stepSig.aborted||!main.isConnected||runtime.currentStep!==5)return
    }catch(e){
     if(stepSig.aborted||!main.isConnected||runtime.currentStep!==5)return
     const is403=e instanceof ApiError&&e.status===403
     updateStep6Env?.(false,is403?t(tokenExpiredMsg):message(e),is403)
     if(is403){
      recoverRow=row(verifyAgain())
      f.append(recoverRow)
      focusRecovery(recoverRow)
      throw Error(t(tokenExpiredMsg))
     }
     focusControl(box.querySelector<HTMLElement>('[data-recheck-env="1"]'))
     throw e
    }
    updateStep6Env?.(false)
    if(!isEnvReady(runtime.checks)){
     runtime.resumeAfterEnv=5
     recoverRow=row(btn('前往环境检查|Open environment check|環境チェックへ',()=>show(3,true),'outline'))
     f.append(recoverRow)
     focusRecovery(recoverRow)
     throw Error(hasMountLostCheck(runtime.checks)
      ?t('默认存储池挂载设备在运行期发生变化，已阻止提交安装。请恢复原挂载后点击「重新核验环境」，或前往第 4 步查看原因并修复后重试。|The default storage pool mount device changed at runtime; installation was halted. Restore the original mount and click Re-check environment, or open step 4 to review and retry.|既定ストレージプールのマウントデバイスが実行中に変化したため送信を停止しました。元のマウントを復旧して「環境を再確認」するか、ステップ4で原因を確認して再試行してください。')
      :t('环境核验发现阻断项，已阻止提交安装。请前往第 4 步查看失败原因并修复后重试。|Blocking environment checks failed; installation was halted. Open step 4 to review and fix before retrying.|必須の環境チェックに不合格の項目があるため送信を停止しました。ステップ4で原因を確認・修正して再試行してください。'))
    }
    const backupReady=runtime.checks?.backupReady===true
    requireCurrentPlan()
    if(v.plan==='on'&&!backupReady){
     progress.backup=true
     persist()
     updateStep6Env?.(false)
     focusControl(box.querySelector<HTMLElement>('[data-recheck-env="1"]')||step6No)
     throw Error(t('独立备份目录当前不可用，已阻止按开启备份提交。请修复目录后点击「重新核验环境」保留原备份计划，或选择「暂不开启」继续安装。|The isolated backup directory is currently unavailable, so setup was paused with backups enabled. Fix the directory and click Re-check environment to keep your schedule, or choose Skip for now.|独立バックアップ先が現在利用できないため送信を停止しました。修正後に「環境を再確認」するか、「今は有効にしない」を選択してください。'))
    }
    progress.backup=backupReady&&v.plan==='on'
    if(progress.backup){progress.intervalHours=Number(v.intervalHours)||24;progress.retainDays=Number(v.retainDays)||14}
    progress.step=5
    persist()
    // Preserve best-effort saving for unrelated failures, but stop on a rejected or superseded save.
    const checkpoint=await saveServerProgress(5).catch(()=>undefined)
    if(checkpoint===false)return
    const detached=()=>stepSig.aborted||!main.isConnected
    const stale=()=>detached()||!!completionState||!!installPhase
    if(stale())return
    requireCurrentPlan()
    if(!progress.backup&&!(await confirmSkipBackup()))return
    if(stale())return
    requireCurrentPlan()
    if(saveTimer){clearTimeout(saveTimer);saveTimer=0}
    saveEpoch++
    await inflightProgressOp
    if(stale())return
    requireCurrentPlan()
    const {username,password,email,displayName,token:setupTok}=runtime
    if(!setupTok||!username||!password){
     const toStep1=btn('返回第 1 步|Back to step 1|ステップ1へ',()=>show(0,true),'outline')
     const toStep2=btn('返回修改管理员信息|Edit administrator|管理者情報を修正',()=>show(1,true),'outline')
     recoverRow=row(toStep1,toStep2)
     f.append(recoverRow)
     focusControl(!setupTok?toStep1:toStep2)
     throw Error(t('缺少安装令牌或管理员信息，请返回对应步骤核对后再提交。|Setup token or administrator details are missing. Return to the earlier step and try again.|トークンまたは管理者情報が不足しています。前の手順を確認してください。'))
    }
    const siteName=(runtime.siteName||progress.siteName||brand()).trim()
    const desiredAuth={registration:progress.registration,approval:progress.approval}
    const desiredBackup={enabled:progress.backup,intervalHours:progress.intervalHours,retainDays:progress.retainDays}
    const baseOutcome:SetupOutcome={
     desiredAuth,desiredBackup,backupEnabled:false,backupQueued:false,
     loginFailed:false,loginError:'',failedSettings:[],reconciled:false,ts:Date.now()
    }
    // A reload may lose the POST response. Only a confirmed installed site can restore this hint.
    const pending={...baseOutcome,alreadyInstalled:true}
    saveOutcome(pending)
    installPhase='submitting'
    steps.inert=box.inert=true
    const submitting=hint(checkingInstall)
    box.before(submitting)
    announceStatus(t(checkingInstall))
    let result:Data|undefined
    let failure:unknown
    try{
     result=await post('/setup',{username,password,email,displayName,token:setupTok,siteName,locale:lang()==='zh'?'zh-CN':lang(),...(validHwProfile(progress.hardwareProfile)?{hardwareProfile:validHwProfile(progress.hardwareProfile)}:{}),benchSkipped:!!progress.benchSkipped})
    }catch(e){failure=e}
    const site=await api('/setup').catch(()=>null)
    if(site?.installed!==true){
     if(site?.installed!==false||!(failure instanceof ApiError)||(failure.status>=500&&failure.status!==503)){
      installPhase=pending
      state.refresh()
      return
     }
     installPhase=null
     saveOutcome(null)
     if(stale()){state.refresh();return}
     submitting.remove()
     steps.inert=box.inert=false
     const e=failure
     if(e.status===403&&e.code==='forbidden'){
      requestFreshToken()
      return
     }
     if(e instanceof ApiError&&e.status===400){
      recoverRow=row(btn('返回修改管理员信息|Edit administrator details|管理者情報を修正',()=>show(1,true),'outline'))
      f.append(recoverRow)
      focusRecovery(recoverRow)
     }else if(e instanceof ApiError&&e.status===503){
      delete runtime.checks
      runtime.resumeAfterEnv=5
      try{
       const ok=await recheckFromServer(false,stepSig)
       if(stepSig.aborted||!main.isConnected||completionState||runtime.currentStep!==5)return
       if(ok)updateStep6Env?.(false)
       else updateStep6Env?.(false,message(e))
      }catch(re){
       if(stepSig.aborted||!main.isConnected||completionState||runtime.currentStep!==5)return
       const is403=re instanceof ApiError&&re.status===403
       updateStep6Env?.(false,is403?t(tokenExpiredMsg):message(e),is403)
      }
      recoverRow=row(btn('前往环境检查|Open environment check|環境チェックへ',()=>show(3,true),'outline'))
      f.append(recoverRow)
      focusRecovery(recoverRow)
     }
     throw e
    }
    if(!result||typeof result.id!=='string'||!result.id||result.role!=='superadmin'||detached()){
     finishInstall(site,pending)
     return
    }
    forgetInstallation()
    submitting.remove()
    box.inert=false
    box.replaceChildren(hint('超级管理员已创建，正在登录并应用设置…|Administrator created. Signing in and applying settings…|管理者を作成しました。ログインして設定を適用中…'))
    try{
     const user=await post('/login',{username,password})
     if(!user.id||user.role!=='superadmin'||user.id!==result.id)throw Error(t('请重新登录|Sign in again|再ログインしてください'))
     const me=await api<User>('/me')
     if(me?.role!=='superadmin'||me.id!==result.id)throw Error(t('请重新登录|Sign in again|再ログインしてください'))
     if(state.user&&state.user.id!==me.id){finishInstall(site,pending);return}
     state.user=me
     if(detached()){finishInstall(site,pending);return}
    }catch(e){
     finishInstall(site,{...baseOutcome,loginFailed:true,loginError:message(e)})
     return
    }
    const backupPatchValues:Data=desiredBackup.enabled?desiredBackup:{enabled:false}
    const failedSettings=await applySettingsBatch([
     {section:'auth',values:desiredAuth},
     {section:'backup',values:backupPatchValues}
    ])
    const backupEnabled=desiredBackup.enabled&&!failedSettings.some(x=>x.section==='backup')
    let backupQueued=false,backupReadySnapshot=false,backupSnapshotId='',firstBackupError=''
    if(detached()||state.user?.id!==result.id){finishInstall(site,pending);return}
    if(backupEnabled){
     const q=await queueFirstBackupIfNone()
     backupQueued=q.queued
     backupReadySnapshot=q.ready
     backupSnapshotId=q.id||''
     firstBackupError=q.error||''
    }
    const latest=await api('/setup').catch(()=>null)
    finishInstall(latest?.installed===true?latest:site,state.user?.id!==result.id?pending:{
     ...baseOutcome,backupEnabled,backupQueued,backupReadySnapshot,
     ...(backupSnapshotId?{backupSnapshotId}:{}),
     ...(firstBackupError?{firstBackupError}:{}),
     failedSettings
    })
    return
   }
   const resumeTo=i===3&&Number(runtime.resumeAfterEnv)>3?Number(runtime.resumeAfterEnv):0
   const to=resumeTo||i+1
   const nextStep=Math.max(progress.step,to)
   try{
    const synced=await saveServerProgress(nextStep)
    if(!synced||stepSig.aborted||!main.isConnected||runtime.currentStep!==i)return
   }catch(e){
    if(stepSig.aborted||!main.isConnected||runtime.currentStep!==i)return
    if(e instanceof ApiError&&e.status===403){
     if(await detectInstalled())return
     recoverRow=row(verifyAgain())
     f.append(recoverRow)
     focusRecovery(recoverRow)
     throw Error(t(tokenExpiredMsg))
    }
    if(e instanceof ApiError&&e.status===409){
     recoverRow=row(btn('刷新服务器进度|Reload server progress|サーバー進捗を再取得',async()=>{
      const ok=await recheckFromServer(true,stepSig)
      if(!ok||stepSig.aborted||!main.isConnected||runtime.currentStep!==i)return
      applyServerProgress(runtime.checks?.progress)
      show(i,true)
     },'outline'))
     f.append(recoverRow)
     focusRecovery(recoverRow)
    }
    throw e
   }
   if(resumeTo)runtime.resumeAfterEnv=0
   progress.step=nextStep
   const saved=persist()
   show(to,true)
   if(!saved)box.prepend(hint('当前浏览器限制了会话存储，进度仍已保存在服务器数据库（使用同一有效令牌可恢复）。|Session storage is unavailable, but progress is saved on the server for this token.|セッションストレージは無効ですが、進捗はサーバーに保存されています。'))
  },...inputs)
  formEl=f
  const formErrEl=f.querySelector<HTMLElement>(':scope > .error')
  if(formErrEl){formErrId='setup-form-err-'+(++setupErrSeq);formErrEl.id=formErrId}
  f.addEventListener('invalid',ev=>{
   const el=ev.target
   if(el instanceof HTMLInputElement||el instanceof HTMLTextAreaElement||el instanceof HTMLSelectElement){
    el.setAttribute('aria-invalid','true')
   }
  },true)
  const onFieldEdit=(ev:Event)=>{
   const el=ev.target
   if(el instanceof HTMLElement&&el.getAttribute('aria-invalid')==='true')clearFieldInvalid(el)
  }
  f.addEventListener('input',onFieldEdit)
  f.addEventListener('change',onFieldEdit)
  if(i===4)f.addEventListener('change',()=>{
   progress.registration=(f.elements.namedItem('registration') as HTMLInputElement).checked
   progress.approval=(f.elements.namedItem('approval') as HTMLInputElement).checked
   persist()
   scheduleServerSave()
  })
  if(i===5){
   const syncBackupDraft=(ev:Event)=>{
    if(signal?.aborted||runtime.currentStep!==5||!f.isConnected)return
    backupRevision++
    if(ev.target===step6No&&step6No?.checked){
     progress.backup=false
    }else if(!step6Checking&&runtime.checks?.backupReady===true&&(ev.target===step6Yes||ev.target===step6No)){
     progress.backup=!!step6Yes?.checked
    }
    for(const name of ['intervalHours','retainDays'] as const){
     const el=f.elements.namedItem(name) as HTMLInputElement
     if(el&&ev.target===el){
      runtime.backupInputs??={}
      runtime.backupInputs[name]=el
     }
     if(el&&el.value&&el.validity.valid&&Number.isInteger(el.valueAsNumber))progress[name]=el.valueAsNumber
    }
    persist()
    scheduleServerSave()
   }
   f.addEventListener('change',syncBackupDraft)
   f.addEventListener('input',syncBackupDraft)
  }
  f.autocomplete='off'
  const extra=i===2?[proxyDiagnostics('/setup/diagnose',()=>({'X-Setup-Token':String(runtime.token||'')}),saveProxyWarn,stepSig)]:[]
  const heading=title(stages[i])
  heading.tabIndex=-1
  box.replaceChildren(
   heading,
   f,
   ...extra,
   saveNote,
   row(i?btn(back,()=>show(i-1,true),'outline'):'',(i>0||loaded.restored)?btn(clear,discardAllProgress,'outline'):'')
  )
  if(moveFocus){
   heading.focus({preventScroll:true})
   announceStatus(t('第 '+(i+1)+' / 7 步：|Step '+(i+1)+' of 7: |ステップ '+(i+1)+' / 7：')+t(stages[i]))
  }
 }
 if(installPhase){
  const pending=installPhase==='submitting'?null:installPhase
  const note=title(pending?'暂时无法确认安装结果，请重新核对。不会自动重新提交。|Installation status is uncertain. Check again without resubmitting.|インストール結果を確認できません。再送信せずに再確認してください。':checkingInstall)
  note.tabIndex=-1
  box.append(note)
  if(pending)box.append(btn('重新核对安装状态|Check installation status|インストール状態を再確認',async()=>{
   const site=await api('/setup','GET',undefined,signal).catch(()=>null)
   if(signal?.aborted||!main.isConnected||installPhase!==pending)return
   if(site?.installed===true){finishInstall(site,pending);return}
   if(site?.installed!==false){
    note.textContent=t('仍无法确认安装状态，请稍后重新核对。|Installation status is still unknown. Check again later.|まだインストール状態を確認できません。後で再確認してください。')
    announceStatus(note.textContent)
    return
   }
   installPhase=null
   saveOutcome(null)
   show(5,true)
   const msg=hint('服务器显示尚未安装，请核对后再提交。|The server reports no installation. Review before submitting again.|サーバーは未インストールです。内容を確認してから再送信してください。')
   msg.role='status'
   box.prepend(msg)
  },'primary'))
  requestAnimationFrame(()=>{
   if(!note.isConnected||signal?.aborted)return
   if(document.activeElement===document.body)note.focus()
   announceStatus(note.textContent||'')
  })
  return main
 }
 if(completionState){
  const shouldFocus=pendingCompletionFocus
  pendingCompletionFocus=false
  renderCompletion(shouldFocus)
  return main
 }
 if(fromUrlToken){
  const waiting=hint('正在验证安装令牌并检查服务器断点进度…|Verifying setup token and checking server progress…|トークンを検証し、サーバーの進捗を確認中…')
  box.replaceChildren(title(stages[0]),waiting)
  void (async()=>{
   const seq=++envCheckSeq
   try{
    const res=await api<Data>('/setup/check','POST',{token:String(runtime.token||'')},signal)
    if(signal?.aborted||!main.isConnected||seq!==envCheckSeq||completionState)return
    runtime.checks=res
    applyServerProgress(res.progress)
    if(!res.progress){
     const pending=saveServerProgress(1)
     const epoch=saveEpoch
     const current=()=>!signal?.aborted&&main.isConnected&&seq===envCheckSeq&&epoch===saveEpoch&&!stepCtrl&&!completionState&&!installPhase
     const synced=await pending
     if(!current()||waiting.parentNode!==box)return
     if(!synced){
      const notice=box.querySelector<HTMLElement>('[data-save-unknown]')
      if(!notice)return
      const retry=btn('重新核对安装状态|Check installation status again|インストール状態を再確認',()=>{
       if(!current()||notice.parentNode!==box)return
       return detectInstalled(uninstalled=>{
        if(uninstalled)requestFreshToken()
        else announceStatus(notice.textContent||'')
       })
      },'primary')
      waiting.replaceWith(retry)
      if(document.activeElement===document.body)retry.focus({preventScroll:true})
      return
     }
     progress.step=1
     persist()
    }
    if(signal?.aborted||!main.isConnected||completionState)return
    show(1,true)
   }catch(e){
    if(signal?.aborted||!main.isConnected||seq!==envCheckSeq||completionState)return
    if(e instanceof ApiError&&e.status===403&&await detectInstalled())return
    show(0,false)
    const banner=h('p','error snapAlert wrap',message(e))
    banner.role='alert'
    banner.id='setup-url-err-'+(++setupErrSeq)
    box.prepend(banner)
    const tokInput=box.querySelector<HTMLInputElement>('input[name="token"]')
    if(tokInput){
     tokInput.setAttribute('aria-invalid','true')
     tokInput.setAttribute('aria-describedby',banner.id)
     tokInput.focus({preventScroll:true})
    }
   }
  })()
  return main
 }
 const startStep=typeof runtime.currentStep==='number'&&runtime.currentStep>=0&&runtime.currentStep<=5?runtime.currentStep:0
 show(startStep,false)
 return main
}
