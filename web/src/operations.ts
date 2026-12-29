// SPDX-License-Identifier: AGPL-3.0-only
import {supported} from './channels'
import {ApiError,api,id,patch,post,query,response,type Data} from './api'
import {btn,card,closeText,copyStrict,date,div,empty,facts,fail,field,topErrorForm,h,hint,input,isUncertainResponse,labels,lang,link,load,message,modal,row,select,size,state,statusName,t,title,toast,type Child} from './ui'

const backupPath='/admin/backup'
export const limits:Record<string,[number,number]>={
 workers:[1,8],adminIdle:[10,120],minPasswordLength:[10,64],loginChallenge:[1,50],loginLock:[1,50],lockMinutes:[1,1440],maxVersions:[1,100],versionDays:[0,365],
 trashDays:[1,365],uploadDays:[1,30],packMiB:[1,16],defaultDays:[1,3650],maxDays:[1,3650],remindDays:[0,30],visitDays:[1,365],bundleMaxFiles:[1,9007199254740991],retentionDays:[90,1095],height:[144,2160],intervalHours:[1,168],retainDays:[1,365]
}
export const settingLabels={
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
 truncateIp:'截断访问 IP（IPv4 仅存前三段 / IPv6 仅存前 48 位）|Truncate visit IP (IPv4 /24, IPv6 /48)|アクセスIPを短縮保存（IPv4 /24・IPv6 /48）',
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
 tmpCacheBytes:'处理临时目录 tmp/ 上限（默认 50 GB）|Temp workspace tmp/ limit (default 50 GB)|処理用一時領域 tmp/ 上限（既定 50 GB）'
}
export const maxRefererWhitelistEntries=200
export function normalizeRefererOrigin(raw:string):string|null{
 const s=raw.trim()
 if(!s||s.length>255||!/^[\x21-\x7e]+$/.test(s)||s.includes('*')||s.includes('@')||!s.includes('://'))return null
 if(s.includes('?')||s.includes('#'))return null
 let u:URL
 try{u=new URL(s)}catch{return null}
 if(u.protocol!=='http:'&&u.protocol!=='https:')return null
 if(u.username||u.password||u.search||u.hash||(u.pathname&&u.pathname!=='/'))return null
 const afterProto=s.slice(u.protocol.length+2).replace(/\/$/,'')
 if(!afterProto||afterProto.endsWith(':'))return null
 if(u.port){
  const p=Number(u.port)
  if(!Number.isInteger(p)||p<1||p>65535)return null
 }
 const host=u.hostname.toLowerCase()
 if(!host)return null
 if(!host.startsWith('[')&&(host.startsWith('.')||host.endsWith('.')))return null
 return u.origin.toLowerCase()
}
export function parseRefererWhitelistText(raw:string):string[]{
 return raw.split(/\r?\n/).map(s=>s.trim()).filter(Boolean)
}
export const maxEmailDomainWhitelistEntries=100
const emailDomainRe=/^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)+$/
export function normalizeEmailDomain(raw:string):string|null{
 const d=raw.trim().toLowerCase().replace(/^@/,'')
 if(!d||d.length>253||!emailDomainRe.test(d))return null
 return d
}
export function parseEmailDomainsText(raw:string):string[]{
 return raw.split(/\r?\n/).map(s=>s.trim()).filter(Boolean)
}
 export function checkPolicy(section:string,v:Data){
  if(section==='auth'&&v.loginChallenge>v.loginLock)throw Error(t('触发验证的次数不能多于锁定次数。|Challenge before locking the account.|認証回数はロック回数以下にしてください。'))
  if(section==='auth'&&v.emailDomains!==undefined){
   if(!Array.isArray(v.emailDomains))throw Error(t('允许的邮箱域名白名单格式无效。|Allowed email domains must be a list.|許可するメールドメインの形式が無効です。'))
   if(v.emailDomains.length>maxEmailDomainWhitelistEntries)throw Error(t(`邮箱域名白名单最多允许 ${maxEmailDomainWhitelistEntries} 条。|Allowed email domains support up to ${maxEmailDomainWhitelistEntries} entries.|許可するメールドメインは最大 ${maxEmailDomainWhitelistEntries} 件までです。`))
   const seen=new Set<string>(),norm:string[]=[]
   for(const item of v.emailDomains){
    if(typeof item!=='string'){throw Error(t('每项须为有效域名（例如 example.com）。|Each entry must be a valid domain (e.g. example.com).|各行に有効なドメイン（例：example.com）を入力してください。'))}
    const dom=normalizeEmailDomain(item)
    if(!dom){
     const l=lang()
     throw Error(l==='en'
      ?`Invalid email domain "${item}". Enter a plain domain such as example.com without wildcards or paths.`
      :l==='ja'
      ?`無効なメールドメイン「${item}」です。ワイルドカードやパスを含まないドメイン（例：example.com）を入力してください。`
      :`邮箱域名格式无效：「${item}」。请填写纯域名（如 example.com），不支持通配符、协议或路径。`)
    }
    if(!seen.has(dom)){seen.add(dom);norm.push(dom)}
   }
   v.emailDomains=norm
  }
  if(section==='links'){
   if(v.allowCreate!==undefined&&typeof v.allowCreate!=='boolean')throw Error(t('是否允许创建分享链接须为开关值。|Allow creating share links must be a boolean switch.|共有リンク作成許可はオン・オフで指定してください。'))
   if(v.blockHotlink!==undefined&&typeof v.blockHotlink!=='boolean')throw Error(t('阻止外站引用须为开关值。|Block hotlinks must be a boolean switch.|外部サイトからの参照禁止はオン・オフで指定してください。'))
   if(v.refererWhitelist!==undefined){
    if(!Array.isArray(v.refererWhitelist))throw Error(t('Referer 白名单格式无效。|Referer whitelist must be a list of origins.|Referer ホワイトリストの形式が無効です。'))
    if(v.refererWhitelist.length>maxRefererWhitelistEntries)throw Error(t(`Referer 白名单最多允许 ${maxRefererWhitelistEntries} 条来源。|Referer whitelist supports up to ${maxRefererWhitelistEntries} origins.|Referer ホワイトリストは最大 ${maxRefererWhitelistEntries} 件までです。`))
    const seen=new Set<string>(),norm:string[]=[]
    for(const item of v.refererWhitelist){
     if(typeof item!=='string')throw Error(t('Referer 白名单每项须为完整来源（http:// 或 https://，不含路径、通配符或凭据）。|Each Referer whitelist entry must be a full http:// or https:// origin without paths, wildcards, or credentials.|Referer ホワイトリストの各行はパス・ワイルドカード・資格情報を含まない完全な http:// または https:// オリジンで入力してください。'))
     const origin=normalizeRefererOrigin(item)
     if(!origin){
      const l=lang()
      throw Error(l==='en'
       ?`Invalid origin "${item}". Enter a full http:// or https:// origin (e.g. https://example.com) without paths, wildcards, credentials, or implicit subdomain matching.`
       :l==='ja'
        ?`無効なオリジン「${item}」です。パス・ワイルドカード・資格情報を含まない完全な http:// または https:// オリジン（例：https://example.com）を入力してください（サブドメイン自動一致は非対応）。`
        :`来源格式无效：「${item}」。请填写完整 http:// 或 https:// 来源（如 https://example.com），不支持通配符、路径、凭据或隐式子域匹配。`)
     }
     if(!seen.has(origin)){seen.add(origin);norm.push(origin)}
    }
    v.refererWhitelist=norm
   }
   if(v.bytesPerSecond!==undefined&&(!Number.isSafeInteger(v.bytesPerSecond)||v.bytesPerSecond<0))throw Error(t('单连接限速须为非负整数。|Speed limit must be a non-negative integer.|速度上限は 0 以上の整数で指定してください。'))
   if(v.monthlyBytes!==undefined&&(!Number.isSafeInteger(v.monthlyBytes)||v.monthlyBytes<0))throw Error(t('月流量上限须为非负整数。|Monthly traffic limit must be a non-negative integer.|月間転送量上限は 0 以上の整数で指定してください。'))
   if(v.defaultDays>v.maxDays)throw Error(t('默认天数不能超过最大天数。|Default duration exceeds the limit.|既定日数が上限を超えています。'))
   if(typeof v.remindDays==='number'&&(v.remindDays<0||v.remindDays>30))throw Error(t('到期前提醒天数须为 0 至 30 之间的整数。|Reminder lead time must be an integer between 0 and 30 days.|リマインダー日数は 0〜30 の整数で指定してください。'))
   if(v.bundleMaxFiles!==undefined&&(!Number.isSafeInteger(v.bundleMaxFiles)||v.bundleMaxFiles<1))throw Error(t('单次打包文件数上限须为大于 0 的整数。|Max files per ZIP bundle must be a positive integer.|1回のZIP梱包ファイル数上限は 1 以上の整数で指定してください。'))
   if(v.bundleMaxBytes!==undefined&&(!Number.isSafeInteger(v.bundleMaxBytes)||v.bundleMaxBytes<1))throw Error(t('单次打包总大小上限须为大于 0 的整数（字节）。|Max total size per ZIP bundle must be at least 1 byte.|1回のZIP梱包総サイズ上限は 1 バイト以上の整数で指定してください。'))
   if(v.roleExceptions&&typeof v.roleExceptions==='object'){
    for(const [rk,rv] of Object.entries(v.roleExceptions as Data)){
     if(!['admin','superadmin'].includes(rk))throw Error(t('仅支持为普通管理员或超级管理员设置角色例外。|Role exceptions support admin and superadmin only.|権限別例外は管理者・最高管理者のみ指定できます。'))
     if(rv&&typeof rv==='object'&&rv.maxDays!=null){
      const d=Number(rv.maxDays)
      if(!Number.isSafeInteger(d)||d<1||d>3650)throw Error(t('角色例外最长期限须为 1 至 3650 之间的整数。|Role exception max days must be an integer between 1 and 3650.|権限別例外の最大日数は 1〜3650 の整数で指定してください。'))
     }
    }
   }
  }
  if(section==='site'){
   if(typeof v.siteName==='string'){
    const sn=v.siteName.trim()
    if(!sn||Array.from(sn).length>80)throw Error(t('站点名称长度须为 1 至 80 个字符。|Site name must be 1 to 80 characters.|サイト名は 1〜80 文字で入力してください。'))
   }
   for(const [k,maxR,lbl] of [['welcome',80,'欢迎语|Welcome|歓迎文'],['announcement',200,'公告|Announcement|お知らせ'],['copyright',200,'版权信息|Copyright|著作権']] as const){
    const obj=v[k]
    if(obj&&typeof obj==='object'){
     for(const val of Object.values(obj as Data)){
      if(typeof val==='string'&&Array.from(val).length>maxR){
       throw Error(`${t(lbl)}：${t(`不能超过 ${maxR} 个字符|cannot exceed ${maxR} characters|${maxR} 文字以内で入力してください`)}`)
      }
     }
    }
   }
  }
  if(section==='storage'&&v.versionDays!==undefined&&(!Number.isSafeInteger(v.versionDays)||v.versionDays<0||v.versionDays>365))throw Error(t('按天保留版本天数须为 0 至 365 之间的整数（0 表示关闭）。|Days to retain all versions must be an integer between 0 and 365 (0 = off).|指定日数内の全バージョン保持は 0〜365 の整数で指定してください（0 は無効）。'))
  if(section==='media'&&typeof v.officeMaxBytes==='number'&&(v.officeMaxBytes<1048576||v.officeMaxBytes>268435456))throw Error(t('Office 在线预览上限须在 1 MiB 至 256 MiB 之间。|Office preview size limit must be between 1 MiB and 256 MiB.|Office プレビュー上限は 1 MiB ～ 256 MiB の範囲で指定してください。'))
  for(const n of Object.values(v))if(typeof n==='number'&&!Number.isSafeInteger(n))throw Error(t('请使用有效整数。|Enter a valid integer.|有効な整数を入力してください。'))
 }
export function backupDirHint(code:string):string{
 switch(code){
  case 'not_configured':
   return t('未配置独立的服务器备份目录（DRIVE_BACKUP）。请在宿主机挂载独立 0700 目录并配置 DRIVE_BACKUP 后重启服务。|No separate server backup directory (DRIVE_BACKUP) is configured. Mount an isolated 0700 directory, configure DRIVE_BACKUP, and restart the service.|独立したバックアップ先（DRIVE_BACKUP）が未設定です。0700の別ディレクトリをマウントして DRIVE_BACKUP を設定・再起動してください。')
  case 'permissions':
   return t('备份目录权限过宽，必须为服务运行用户独享的 0700 权限，请修正后重试。|Backup directory permissions are too permissive; it must be 0700 owned by the service user.|バックアップ先の権限が広すぎます。サービス実行ユーザー所有の0700に修正してください。')
  case 'overlap':
   return t('备份目录与状态目录或默认数据目录重叠，请改为互不嵌套的独立目录并重启服务。|Backup directory overlaps with DRIVE_STATE or BULK_DIR; configure a non-overlapping directory and restart.|バックアップ先が状態領域またはデータ領域と重複しています。独立した別ディレクトリへ変更して再起動してください。')
  case 'mount_lost':
   return t('备份目录挂载设备在运行期发生变化，服务端已阻止访问与写入以防误写父盘。请核查宿主机与容器挂载并恢复原挂载（若确已更换挂载设备，请确认挂载后重启服务）。|The backup directory mount device changed at runtime; access and writes are blocked to prevent writing onto the parent disk. Restore the original host/container mount (or confirm the intended mount and restart the service).|バックアップ先のマウントデバイスが実行中に変化したため、親ディスクへの誤書き込みを防ぐためアクセスと書き込みを遮断しました。元のマウントを復旧するか、構成を確認してサービスを再起動してください。')
  case 'invalid_path':
  case 'not_dir':
  case 'unreadable':
   return t('DRIVE_BACKUP 路径无效、只读或不可读写，请核查挂载点、只读状态与 0700 属主权限。|DRIVE_BACKUP path is invalid, read-only, or not writable; verify the mount, read-only state, and 0700 ownership.|DRIVE_BACKUP が無効・読み取り専用・または読み書きできません。マウント、読み取り専用状態、0700所有権を確認してください。')
  default:
   return t('独立备份目录状态暂不可用，请检查服务器挂载与权限。|Backup directory is currently unavailable; verify server mount and permissions.|独立バックアップ先が現在利用できません。マウントと権限を確認してください。')
 }
}
export function backupPoolNames(raw:unknown):string[]{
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
export function backupSameDiskNotice(bs?:Data|null):string{
 const raw=bs?.sameDiskPools
 const onlyDefault=Array.isArray(raw)&&raw.length===1&&String((raw[0] as Data)?.id||raw[0])==='default'
 const names=backupPoolNames(raw)
 const sameState=bs?.sameDiskAsState===true||bs?.sameDiskAsFast===true||bs?.dirCode==='same_fs_as_state'
 const stateLabel=bs?.sameDiskAsState===true&&bs?.sameDiskAsFast===true
  ?'DRIVE_STATE / FAST_DIR'
  :bs?.sameDiskAsFast===true&&bs?.sameDiskAsState!==true
   ?'FAST_DIR'
   :'DRIVE_STATE'
 const l=lang()
 if(!names.length&&sameState){
  if(l==='en')return `! Same-filesystem notice: the backup directory shares the same filesystem as program state (${stateLabel}), though it is on a different filesystem from checked local file pools. If that system drive fails, program state and backups are lost together; mount backups on an independent physical drive and keep the master key backed up separately.`
  if(l==='ja')return `! 同一ファイルシステムの注意：バックアップ先は確認済みローカルファイルプールとは別ですが、プログラム状態領域（${stateLabel}）と同一ファイルシステムです。システムディスク故障時に状態とバックアップが同時に失われるため、独立した物理ディスクへの配置とマスターキーの別保管を推奨します。`
  return `! 同盘提示：备份目录虽与已核验本地文件存储池位于不同文件系统，但与程序状态目录（${stateLabel}）位于同一文件系统。若该系统盘故障，程序状态与备份将同时受损；建议将备份挂载到独立物理硬盘，并另行离线保管主密钥。`
 }
 if(names.length&&sameState){
  const joined=names.join(' / ')
  if(l==='en')return `! Same-filesystem notice: the backup directory shares the same filesystem as program state (${stateLabel}) and local storage pool(s) (${joined}); same-disk copies protect against accidental deletion only, not failure of that drive.`
  if(l==='ja')return `! 同一ファイルシステムの注意：バックアップ先はプログラム状態領域（${stateLabel}）およびローカルストレージプール（${joined}）と同一ファイルシステムです。誤操作のみ防げますが、該当ディスクの故障は防げません。`
  return `! 同盘提示：备份目录与程序状态目录（${stateLabel}）及本地存储池（${joined}）位于同一文件系统，同盘只能防误操作，无法防止该硬盘整盘故障。`
 }
 if(!names.length||onlyDefault){
  return t('! 同盘提示：备份目录与默认存储池位于同一文件系统，同盘只能防误操作，无法防止整盘故障。|! Same-filesystem notice: the backup directory shares the same filesystem as the default pool; same-disk copies protect against accidental deletion only, not disk failure.|! 同一ファイルシステムの注意：バックアップ先は既定プールと同一ファイルシステムです。誤操作のみ防げますが、ディスク故障は防げません。')
 }
 const joined=names.join(' / ')
 if(l==='en')return `! Same-filesystem notice: the backup directory shares the same filesystem as local storage pool(s) (${joined}); same-disk copies protect against accidental deletion only, not failure of that drive.`
 if(l==='ja')return `! 同一ファイルシステムの注意：バックアップ先はローカルストレージプール（${joined}）と同一ファイルシステムです。誤操作のみ防げますが、該当ディスクの故障は防げません。`
 return `! 同盘提示：备份目录与本地存储池（${joined}）位于同一文件系统，同盘只能防误操作，无法防止该硬盘整盘故障。`
}
export function backupSeparationUnknownNotice(bs?:Data|null):string{
 const names=backupPoolNames(bs?.sameDiskUnknownPools??bs?.unknownPools)
 const stateUnknown=bs?.sameDiskStateUnknown===true||bs?.stateUnknown===true
 const l=lang()
 if(names.length&&stateUnknown){
  const joined=names.join(' / ')
  if(l==='en')return `! Separation unconfirmed: program state (DRIVE_STATE/FAST_DIR) and local storage pool(s) (${joined}) have mount anomalies or unreadable filesystem stats. Do not assume backups are separated; verify actual host mounts.`
  if(l==='ja')return `! 分離状態未確認：プログラム状態領域（DRIVE_STATE/FAST_DIR）およびローカルストレージプール（${joined}）にマウント異常または情報取得失敗があります。分離済みとはみなさずホスト側でマウントを確認してください。`
  return `! 分盘状态未确认：程序状态目录（DRIVE_STATE/FAST_DIR）及本地存储池（${joined}）当前挂载异常或无法获取有效文件系统信息，请勿视为备份已与主程序或用户文件分开，请在宿主机核实实际挂载盘位。`
 }
 if(names.length){
  const joined=names.join(' / ')
  if(l==='en')return `! Separation unconfirmed: local storage pool(s) (${joined}) have a mount anomaly or unreadable filesystem stats. Do not assume backups are separated from user files; verify actual host mounts.`
  if(l==='ja')return `! 分離状態未確認：ローカルストレージプール（${joined}）はマウント異常またはファイルシステム情報を取得できません。ユーザーファイルと分離済みとはみなさず、ホスト側のマウントを確認してください。`
  return `! 分盘状态未确认：本地存储池（${joined}）当前挂载异常或无法获取有效文件系统信息，请勿视为备份已与用户文件分开，请在宿主机核实实际挂载盘位。`
 }
 if(stateUnknown){
  return t('! 分盘状态未确认：无法读取程序状态目录（DRIVE_STATE/FAST_DIR）的文件系统信息，请勿视为备份已与主程序盘分开，请在宿主机核实实际挂载盘位。|! Separation unconfirmed: filesystem stats for program state (DRIVE_STATE/FAST_DIR) could not be read. Do not assume backups are separated from the system drive; verify actual host mounts.|! 分離状態未確認：プログラム状態領域（DRIVE_STATE/FAST_DIR）のファイルシステム情報を取得できません。システムディスクと分離済みとはみなさずホスト側でマウントを確認してください。')
 }
 return t('! 分盘状态未确认：备份目录、程序状态目录或本地存储池当前挂载异常或无法获取有效文件系统信息，请勿视为备份已与主程序或用户文件分开，请在宿主机核实实际挂载盘位。|! Separation unconfirmed: the backup directory, program state, or local storage pools have a mount anomaly or unreadable filesystem stats. Do not assume backups are separated; verify actual host mounts.|! 分離状態未確認：バックアップ先・状態領域・ローカルストレージプールにマウント異常があるか情報を取得できません。分離済みとはみなさずホスト側でマウントを確認してください。')
}
export function backupSeparateFsNotice():string{
 return t('备份目录与程序状态目录及全部已核验本地存储池位于不同文件系统挂载点（容器仅能核对文件系统设备号不同，无法单独证明位于独立物理硬盘；同盘多分区或 LVM 亦会显示为不同文件系统，实际物理分盘请在宿主机核实）。|Backup directory is on a distinct filesystem mount from program state and all checked local storage pools (container checks verify distinct filesystem device IDs only and cannot prove separate physical drives—partitions or LVM on one disk look the same; verify physical drives on the host).|バックアップ先はプログラム状態領域および確認済みローカルストレージプールとは別のファイルシステムにマウントされています（コンテナ単体ではデバイス番号の違いのみ確認でき、独立した物理ディスク自体は証明できないため、ホスト側で実ディスクを確認してください）。')
}
export function backups(signal?:AbortSignal){
 const area=div(),dirAlertHost=div(),listBox=div(),guide=card(),autoBar=row(),pollStatus=hint(''),syncInfo=hint('')
 const srLive=h('span','srOnly')
 srLive.setAttribute('aria-live','polite')
 srLive.setAttribute('aria-atomic','true')
 syncInfo.hidden=true
 listBox.setAttribute('role','radiogroup')
 listBox.setAttribute('aria-label',t('选择备份快照以查看恢复说明|Select a backup snapshot to view recovery instructions|復旧手順を確認するスナップショットを選択'))
 guide.classList.add('snapGuide')
 autoBar.classList.add('autoBar')
 autoBar.setAttribute('role','region')
 autoBar.setAttribute('aria-label',t('自动刷新控制|Auto-refresh controls|自動更新コントロール'))
 autoBar.hidden=true
 let timer=0,disposed=false,loadedOnce=false,autoPaused=false,requestSeq=0,startInFlight=false
 let fetchCtrl:AbortController|null=null,fetchIsAuto=false
 let lastSyncedAt:number|null=null,syncFailed=false,syncError=''
 let lastBackupStatus:Data|null=null
 let syncOpenModal:(()=>void)|null=null
 let activeModal:HTMLDialogElement|null=null
 let selectedId='',snapshots:Data[]=[],lastGuideKey='',lastListKey='',lastDirAlertKey=''
 const verifyingIds=new Set<string>()
 const renderDirAlert=(bs:Data|null)=>{
  const statusUnknown=!bs||typeof bs.enabled!=='boolean'||typeof bs.dirReady!=='boolean'
  const nextKey=statusUnknown?'unknown':bs.dirReady===false?`err:${bs.enabled?'1':'0'}:${String(bs.dirCode||'')}`:'ok'
  if(nextKey===lastDirAlertKey)return
  lastDirAlertKey=nextKey
  if(statusUnknown){
   const note=h('p','envNotice wrap',t('灾备开启状态或独立备份目录状态暂不可知（响应字段缺失），请勿据此视为未开启或目录正常，请刷新核实。|Backup schedule or directory status is unavailable (missing status fields). Do not assume backups are off or the directory is healthy; refresh to verify.|災害復旧の有効状態または独立バックアップ先の状態が不明です（応答項目不足）。無効や正常とはみなさず更新して確認してください。'))
   note.setAttribute('role','status')
   dirAlertHost.replaceChildren(note)
   return
  }
  if(bs.dirReady!==false){dirAlertHost.replaceChildren();return}
  const msg=bs.enabled===true
   ?t('! 定期备份已开启，但独立备份目录当前不可用，新建备份将失败：|! Scheduled backups are enabled, but the backup directory is currently unavailable and new snapshots will fail: |! 定期バックアップは有効ですがバックアップ先が利用できず、新規バックアップは失敗します：')+backupDirHint(String(bs.dirCode||''))+t('（已有的「可用」快照记录仍保留，恢复请以实际备份介质与服务器命令校验为准。）| (Existing Ready snapshot records are preserved; verify actual backup media via server CLI before restoring.)|（既存の「利用可能」記録は保持されます。復元時は実メディアとサーバーコマンドで検証してください。）')
   :t('! 独立备份目录当前不可用：|! Backup directory is currently unavailable: |! 独立バックアップ先が現在利用できません：')+backupDirHint(String(bs.dirCode||''))
  const alertEl=h('p','error snapAlert wrap',msg)
  alertEl.setAttribute('role','alert')
  dirAlertHost.replaceChildren(alertEl)
 }
 const states:Data={queued:'已排队|Queued|待機中',ready:'可用|Ready|利用可能',failed:'失败|Failed|失敗',running:'备份中|Running|実行中'}
 const announce=(text:string)=>{
  if(!text)return
  srLive.textContent=''
  queueMicrotask(()=>{if(!disposed&&area.isConnected)srLive.textContent=text})
 }
 const hasActiveJobs=()=>snapshots.some(r=>r.status==='queued'||r.status==='running')
 const fmtSyncTime=(ms:number|null)=>ms?new Date(ms).toLocaleString(lang(),{dateStyle:'short',timeStyle:'medium'}):'—'
 const syncNoteText=()=>{
  if(!lastSyncedAt)return ''
  const ts=fmtSyncTime(lastSyncedAt),l=lang()
  if(syncFailed){
   return l==='en'
    ?`Last refresh failed (${syncError}). Still showing snapshot state from ${ts}; server retention is unconfirmed. Retry manual refresh and verify with the server CLI before restoring.`
    :l==='ja'
     ?`前回の更新に失敗しました（${syncError}）。${ts} 時点の記録を表示中で、サーバー上の残存は未確認です。手動更新を再試行し、復元前にサーバーコマンドで検証してください。`
     :`最近一次刷新失败（${syncError}），当前仍显示 ${ts} 的旧同步记录，无法确认服务端是否仍保留该快照；请重试手动刷新，实际恢复以服务器命令校验为准。`
  }
  if(autoPaused){
   return l==='en'
    ?`Synced at ${ts} · Auto-refresh is paused, so server pruning or status changes will not sync automatically. Refresh status before acting; restore runs via server CLI verification.`
    :l==='ja'
     ?`同期時点：${ts} ・自動更新は一時停止中のため、サーバー側の整理や状態変化は自動反映されません。操作前に手動更新でき、復元はサーバーコマンドで検証・実行されます。`
     :`状态时点：${ts} · 本页自动刷新已暂停，服务端清理或状态变更不会自动同步；操作前可手动刷新，实际恢复仅通过服务器命令校验并执行。`
  }
  if(hasActiveJobs()){
   return l==='en'
    ?`Synced at ${ts} (auto-refreshing every 15s; restore is verified and run via server CLI only).`
    :l==='ja'
     ?`同期時点：${ts}（15秒ごとに自動更新中。復元はサーバーコマンドのみで検証・実行されます）。`
     :`状态时点：${ts}（每 15 秒自动同步；实际恢复仅通过服务器命令校验并执行）。`
  }
  return l==='en'
   ?`Synced at ${ts} (no active backup; auto-refresh is idle, so server pruning will not sync automatically. Refresh manually to confirm latest server state; restore runs via server CLI).`
   :l==='ja'
    ?`同期時点：${ts}（実行中のバックアップがなく自動更新は停止中のため、サーバー側の整理は自動反映されません。必要時に手動更新し、復元はサーバーコマンドで検証してください）。`
    :`状态时点：${ts}（当前无进行中备份、未开启自动轮询，服务端清理不会自动同步；如需确认最新状态请手动刷新，实际恢复以服务器命令校验为准）。`
 }
 const applySyncNote=(el:HTMLElement,note:string)=>{
  el.hidden=!note
  if(el.textContent!==note)el.textContent=note
  el.className=syncFailed?'error':'muted'
 }
 const updateSyncNotices=()=>{
  const note=syncNoteText()
  applySyncNote(syncInfo,note)
  const guideSync=guide.querySelector<HTMLElement>('[data-guide-sync]')
  if(guideSync)applySyncNote(guideSync,note)
  syncOpenModal?.()
 }
 const copySnapshotId=(sid:string,onManualClose?:()=>void)=>{
  const ts=fmtSyncTime(lastSyncedAt)
  if(syncFailed||autoPaused||!hasActiveJobs()){
   const l=lang()
   const ok=l==='en'
    ?`Snapshot ID copied (from ${ts} sync; refresh or verify on the server before restoring).`
    :l==='ja'
     ?`スナップショットIDをコピーしました（${ts} 同期時点の記録です。復元前に更新またはサーバー上で検証してください）。`
     :`已复制快照编号（记录时点 ${ts}，恢复前请先刷新或在服务器校验）。`
   return copyStrict(sid,ok,false,onManualClose)
  }
  return copyStrict(sid,undefined,false,onManualClose)
 }
 const snapKey=(r:Data)=>JSON.stringify([String(r.id||''),String(r.status||''),String(r.createdAt||''),r.size??'',String(r.verifiedAt||''),String(r.error||'')])
 const guideKey=()=>{
  if(!selectedId)return 'none'
  const c=snapshots.find(x=>String(x.id)===selectedId)
  return c?'sel:'+snapKey(c):'missing:'+selectedId
 }
 const listKey=()=>snapshots.length
  ?'items:'+snapshots.map(r=>snapKey(r)+':'+(r.status==='ready'&&selectedId===String(r.id)?'1':'0')+':'+(verifyingIds.has(String(r.id||''))?'1':'0')).join('|')
  :'empty:'+(lastBackupStatus&&typeof lastBackupStatus.enabled==='boolean'?(lastBackupStatus.enabled?'on':'off'):'unk')+':'+(lastBackupStatus&&typeof lastBackupStatus.dirReady==='boolean'?(lastBackupStatus.dirReady?'ok':'bad'):'unk')
 const recoveryHints=()=>[
  hint('请让服务器管理员在全新空实例上校验并恢复此快照。恢复后共享链接会失效，邮件和第三方登录需要重新开启。|Ask the server administrator to verify and restore this snapshot on an empty instance. Links expire and email and external sign-in must be re-enabled.|新しい空の環境で管理者が検証・復元してください。共有リンクは無効になり、メールと外部ログインの再設定が必要です。'),
  hint('需要空数据库和空文件目录。请事先保管原主密钥，恢复后检查文件一致性。|Use an empty database and file directory. Keep the original master key separately and check file consistency after recovery.|空のデータベースと保存先が必要です。元のマスターキーを別に保管し、復旧後に整合性を確認してください。')
 ]
 const clearTimer=()=>{if(timer){clearTimeout(timer);timer=0}}
 const schedulePoll=()=>{
  clearTimer()
  if(disposed||autoPaused||!hasActiveJobs())return
  timer=window.setTimeout(()=>{
   timer=0
   if(!disposed&&!autoPaused&&area.isConnected)void update(true)
  },15000)
 }
 const pauseBtn=btn('',()=>{
  autoPaused=!autoPaused
  if(autoPaused){
   clearTimer()
   if(fetchIsAuto&&fetchCtrl){fetchCtrl.abort();fetchCtrl=null;fetchIsAuto=false;requestSeq++}
   renderAutoBar()
   updateSyncNotices()
   announce(pollStatus.textContent||'')
  }else{
   renderAutoBar()
   updateSyncNotices()
   announce(pollStatus.textContent||'')
   void update(false)
  }
 },'outline')
 const renderAutoBar=()=>{
  const active=hasActiveJobs()
  const focusInAutoBar=document.activeElement instanceof Node&&autoBar.contains(document.activeElement)
  autoBar.hidden=!active
  if(!active){
   autoPaused=false
   clearTimer()
   if(focusInAutoBar&&!document.querySelector('dialog[open]'))refreshBtn.focus({preventScroll:true})
   return
  }
  const nextStatus=t(autoPaused
   ?'已暂停本页自动刷新（服务端备份任务继续运行，可随时手动刷新）|Auto-refresh paused (server backup continues; refresh manually anytime)|自動更新を一時停止中（サーバー側の処理は継続・手動更新可能）'
   :'存在进行中的备份，每 15 秒自动刷新本页状态（暂停不影响服务端任务）|Active backup in progress; refreshing every 15s (pausing does not affect server tasks)|処理中のバックアップを15秒ごとに自動更新中（一時停止してもサーバー処理には影響しません）')
  const nextLabel=t(autoPaused?'继续自动刷新|Resume auto-refresh|自動更新を再開':'暂停自动刷新|Pause auto-refresh|自動更新を一時停止')
  if(pollStatus.textContent!==nextStatus)pollStatus.textContent=nextStatus
  if(pauseBtn.textContent!==nextLabel)pauseBtn.textContent=nextLabel
  pauseBtn.setAttribute('aria-pressed',autoPaused?'true':'false')
 }
 autoBar.append(pollStatus,pauseBtn)
 const snapshotCard=(sid:string)=>{
  for(const node of listBox.children){
   if(node instanceof HTMLElement&&node.dataset.snapshotId===sid)return node
  }
  return null
 }
 const snapBadge=(st:string)=>{
  if(!st||!Object.hasOwn(states,st)){
   return h('span','stateTag warn poolTag','? '+(st||t('未知|Unknown|不明')))
  }
  const label=t(states[st])
  if(st==='ready')return h('span','stateTag poolTag','✓ '+label)
  if(st==='failed')return h('span','stateTag bad poolTag','! '+label)
  return h('span','stateTag warn poolTag','↻ '+label)
 }
 const focusSnapshot=(sid:string,role:'pick'|'verify'|'recovery'='pick',preventScroll=false)=>{
  const cardEl=sid?snapshotCard(sid):null
  const target=cardEl?.querySelector<HTMLElement>(`[data-snap-role="${role}"]`)||cardEl?.querySelector<HTMLElement>('[data-snap-role="pick"]')
  if(!target)return false
  target.focus(preventScroll?{preventScroll:true}:undefined)
  return true
 }
 const renderGuide=(force=false)=>{
  const nextKey=guideKey()
  if(!force&&nextKey===lastGuideKey&&guide.childElementCount>0)return
  lastGuideKey=nextKey
  const activeEl=document.activeElement instanceof HTMLElement?document.activeElement:null
  const guideRole=activeEl&&guide.contains(activeEl)?activeEl.dataset.guideRole||'':''
  const canRestoreFocus=!document.querySelector('dialog[open]')
  if(!selectedId){
   guide.replaceChildren(
    title('已选快照恢复说明|Selected snapshot recovery instructions|選択中スナップショットの復旧手順'),
    hint('未选择快照。请在上方列表中选择一条状态为「可用」的快照以查看恢复说明并复制其编号；恢复仅支持服务器端命令执行，网页不触发恢复。|No snapshot selected. Select a "Ready" snapshot above to view recovery instructions and copy its ID. Restore runs on the server CLI only.|未選択です。上の一覧から「利用可能」なスナップショットを選択すると復旧手順とIDが表示されます（復元はサーバーコマンドのみ）。')
   )
   return
  }
  const chosen=snapshots.find(x=>String(x.id)===selectedId)
  if(!chosen){
   const alertBox=h('p','error snapAlert',t('先前所选快照已不在当前列表中（可能已被清理）。已禁止复制该编号，请重新选择可用快照。|The previously selected snapshot is no longer in the list. Copying is disabled; select another ready snapshot.|選択していたスナップショットは一覧にありません（整理された可能性があります）。誤コピー防止のためコピーを無効化しました。別項目を選択してください。'))
   alertBox.setAttribute('role','alert')
   const guideSync=hint('')
   guideSync.dataset.guideSync='1'
   const clearBtn=btn('清除失效选择|Clear selection|選択をクリア',()=>{selectedId='';renderGuide();renderList();refreshBtn.focus({preventScroll:true})},'outline')
   clearBtn.dataset.guideRole='clear'
   guide.replaceChildren(
    title('所选快照已失效|Selected snapshot unavailable|選択中のスナップショットは無効です'),
    alertBox,
    guideSync,
    h('code','wrap',selectedId),
    row(clearBtn)
   )
   applySyncNote(guideSync,syncNoteText())
   if(guideRole&&canRestoreFocus)clearBtn.focus({preventScroll:true})
   return
  }
  if(chosen.status!=='ready'){
   const stLabel=t(states[chosen.status]||String(chosen.status||''))
   const alertBox=h('p','error snapAlert',t('所选快照当前状态为「|Selected snapshot is currently "|選択中のスナップショットは現在「')+stLabel+t('」，不可用于恢复说明复制。请等待其变为可用或改选其他可用快照。|", so copying for recovery is disabled. Wait until ready or choose another ready snapshot.|」のため復旧用IDをコピーできません。利用可能になるまで待つか別項目を選択してください。'))
   alertBox.setAttribute('role','alert')
   const guideSync=hint('')
   guideSync.dataset.guideSync='1'
   const clearBtn=btn('清除选择|Clear selection|選択解除',()=>{selectedId='';renderGuide();renderList();refreshBtn.focus({preventScroll:true})},'outline')
   clearBtn.dataset.guideRole='clear'
   guide.replaceChildren(
    title('所选快照暂不可用|Selected snapshot not ready|選択中のスナップショットは利用不可です'),
    alertBox,
    guideSync,
    row(h('strong','wrap',date(chosen.createdAt)),snapBadge(String(chosen.status||'')),hint(size(chosen.size))),
    chosen.error&&h('p','error',String(chosen.error)),
    h('code','wrap',String(chosen.id)),
    row(clearBtn)
   )
   applySyncNote(guideSync,syncNoteText())
   if(guideRole&&canRestoreFocus)clearBtn.focus({preventScroll:true})
   return
  }
  const sid=String(chosen.id)
  const guideSync=hint('')
  guideSync.dataset.guideSync='1'
  const copyBtn=btn('复制快照编号|Copy snapshot ID|IDをコピー',()=>{
   const live=snapshots.find(x=>String(x.id)===sid)
   if(!live||live.status!=='ready'){
    toast(t('该快照状态已变更，当前不可用于恢复说明复制，请重新选择可用快照。|Snapshot status changed and is no longer ready for recovery copy. Select another ready snapshot.|スナップショットの状態が変更され復旧用にコピーできません。別の利用可能な項目を選択してください。'),true)
    renderGuide(true);renderList(true)
    return
   }
   return copySnapshotId(sid,()=>{
    if(disposed||!area.isConnected||document.querySelector('dialog[open]'))return
    const target=guide.querySelector<HTMLElement>('[data-guide-role="copy"]:not(:disabled)')||guide.querySelector<HTMLElement>('[data-guide-role]:not(:disabled)')||refreshBtn
    target.focus({preventScroll:true})
   })
  },'primary')
  copyBtn.dataset.guideRole='copy'
  const guideRefreshBtn=btn('刷新状态|Refresh status|状態を更新',async()=>{
   await update(false,true)
   if(!disposed&&area.isConnected&&!guideRefreshBtn.isConnected&&!document.querySelector('dialog[open]')&&(document.activeElement===document.body||document.activeElement===null)){
    ;(guide.querySelector<HTMLElement>('[data-guide-role="refresh"]')||guide.querySelector<HTMLElement>('[data-guide-role]')||refreshBtn).focus({preventScroll:true})
   }
  },'outline')
  guideRefreshBtn.dataset.guideRole='refresh'
  const clearBtn=btn('取消选择|Clear selection|選択解除',()=>{const prev=selectedId;selectedId='';renderGuide();renderList();if(!focusSnapshot(prev,'pick',true))refreshBtn.focus({preventScroll:true})},'outline')
  clearBtn.dataset.guideRole='clear'
  guide.replaceChildren(
   row(title('已选快照恢复说明|Selected snapshot recovery instructions|選択中スナップショットの復旧手順'),h('span','stateTag','✓ '+t('已选快照|Selected|選択中'))),
   row(h('strong','wrap',date(chosen.createdAt)),snapBadge(String(chosen.status||'')),hint(size(chosen.size)),hint(chosen.verifiedAt?t('上次校验|Last verified|最終検証')+' · '+date(chosen.verifiedAt):t('尚未记录校验时间|Not yet verified|未検証'))),
   guideSync,
   ...recoveryHints(),
   h('code','wrap',sid),
   row(copyBtn,guideRefreshBtn,clearBtn)
  )
  applySyncNote(guideSync,syncNoteText())
  if(guideRole&&canRestoreFocus){
   const next=guide.querySelector<HTMLElement>(`[data-guide-role="${guideRole}"]`)||copyBtn
   next.focus({preventScroll:true})
  }
 }
 const selectSnapshot=(sid:string)=>{
  const live=snapshots.find(x=>String(x.id)===sid)
  if(!live||live.status!=='ready')return
  selectedId=sid
  renderGuide()
  renderList()
  focusSnapshot(sid,'pick',true)
 }
 const renderList=(force=false)=>{
  const nextKey=listKey()
  if(!force&&nextKey===lastListKey&&listBox.childElementCount>0)return
  lastListKey=nextKey
  const activeEl=document.activeElement instanceof HTMLElement?document.activeElement:null
  const activeCard=activeEl&&listBox.contains(activeEl)?activeEl.closest<HTMLElement>('[data-snapshot-id]'):null
  const focusedId=activeCard?.dataset.snapshotId||''
  const focusedRole=(activeEl?.dataset.snapRole as 'pick'|'verify'|'recovery'|undefined)||'pick'
  const canRestoreFocus=!document.querySelector('dialog[open]')
  if(!snapshots.length){
   const emptyMsg=lastBackupStatus?.enabled===true&&lastBackupStatus?.dirReady===true
    ?'暂无备份快照记录。定期备份已开启，后台将按计划生成快照，也可点击上方「立即备份」立即排队。|No snapshots yet. Scheduled backups are enabled and will run on schedule, or click Back up now to queue one.|スナップショットはまだありません。定期バックアップが有効なため予定どおり実行され、「今すぐバックアップ」でキュー投入もできます。'
    :lastBackupStatus?.enabled===false
     ?'暂无备份快照记录（定期备份当前未开启；如已配置独立备份目录，也可点击上方「立即备份」手动排队一次）。|No snapshots yet (scheduled backups are currently off; if an isolated backup directory is configured, you can still click Back up now to queue a manual snapshot).|スナップショットはまだありません（定期バックアップは現在無効です。独立バックアップ先が設定済みなら「今すぐバックアップ」で手動キュー投入できます）。'
     :'暂无备份快照记录（请结合上方目录与状态提示核对灾备配置，勿将未知状态视为未开启或目录正常）。|No snapshots yet (check the directory and status notices above rather than assuming backups are off or healthy).|スナップショットはまだありません（上の状態案内を確認してください。不明状態を無効や正常とはみなさないでください）。'
   listBox.replaceChildren(hint(emptyMsg))
   if(focusedId&&canRestoreFocus)(guide.querySelector<HTMLElement>('[data-guide-role]')||refreshBtn).focus({preventScroll:true})
   return
  }
  const existingCards=new Map<string,HTMLElement>()
  for(const child of Array.from(listBox.children)){
   if(child instanceof HTMLElement){
    const esid=child.dataset.snapshotId
    if(esid)existingCards.set(esid,child)
   }
  }
  const nodes=snapshots.map(r=>{
   const sid=String(r.id),ready=r.status==='ready',isSelected=ready&&selectedId===sid,isVerifying=verifyingIds.has(sid)
   const cardSig=snapKey(r)+':'+(isSelected?'1':'0')+':'+(isVerifying?'1':'0')
   const reused=existingCards.get(sid)
   if(reused&&reused.dataset.snapSig===cardSig)return reused
   const pick=btn(isSelected?'✓ 已选用于恢复说明|✓ Selected for recovery|✓ 復旧手順用に選択中':'○ 选择查看恢复说明|○ Select for recovery|○ 復旧手順用に選択',()=>{if(!ready)return;selectSnapshot(sid)},'snapPick '+(isSelected?'selected':'outline'))
   pick.setAttribute('role','radio')
   pick.setAttribute('aria-checked',isSelected?'true':'false')
   pick.dataset.snapRole='pick'
   pick.addEventListener('click',e=>e.stopPropagation())
   pick.addEventListener('keydown',e=>{
    if(!['ArrowDown','ArrowUp','ArrowRight','ArrowLeft','Home','End'].includes(e.key))return
    const picks=Array.from(listBox.querySelectorAll<HTMLButtonElement>('[data-snap-role="pick"]'))
    const idx=picks.indexOf(pick)
    if(idx<0||!picks.length)return
    e.preventDefault()
    const next=e.key==='Home'?0:e.key==='End'?picks.length-1:(idx+(e.key==='ArrowDown'||e.key==='ArrowRight'?1:-1)+picks.length)%picks.length
    picks[next]?.focus()
   })
   const verify=btn(isVerifying?'校验中…|Verifying…|検証中…':'校验|Verify|検証',async()=>{
    if(disposed||verifyingIds.has(sid))return
    verifyingIds.add(sid)
    renderList(true)
    try{
     const result=await post(backupPath+'/'+id(sid)+'/verify')
     if(disposed||!area.isConnected)return
     if(!result||typeof result!=='object'||result.verified!==true)throw Error(t('校验未通过|Verification failed|検証失敗'))
     const szText=typeof result.size==='number'&&Number.isFinite(result.size)&&result.size>=0?' · '+size(result.size):''
     toast(t('校验通过|Verified|検証済み')+szText)
     verifyingIds.delete(sid)
     renderList(true)
     await update(false)
     if(!disposed&&area.isConnected&&!document.querySelector('dialog[open]')&&(document.activeElement===document.body||document.activeElement===null||document.activeElement===verify)){
      if(!focusSnapshot(sid,'verify',true))refreshBtn.focus({preventScroll:true})
     }
    }catch(e){
     verifyingIds.delete(sid)
     if(disposed||!area.isConnected)return
     renderList(true)
     void update(false)
     throw e
    }
   },'outline')
   if(isVerifying)verify.disabled=true
   verify.dataset.snapRole='verify'
   verify.setAttribute('aria-label',`${t('校验|Verify|検証')}：${date(r.createdAt)}`)
   verify.addEventListener('click',e=>e.stopPropagation())
   const recovery=btn('恢复说明|Recovery instructions|復旧手順',()=>{
    const live=snapshots.find(x=>String(x.id)===sid)
    if(!live||live.status!=='ready'){
     toast(t('该快照状态已变更，请刷新列表后重新选择可用快照。|Snapshot status changed; refresh the list and select a ready snapshot.|スナップショットの状態が変更されました。一覧を更新して利用可能な項目を再選択してください。'),true)
     renderGuide(true);renderList(true)
     return
    }
    const metaRow=row()
    const modalAlert=h('p','error snapAlert','')
    modalAlert.setAttribute('role','alert')
    modalAlert.hidden=true
    const modalSync=hint('')
    const dlg=modal('恢复到空实例|Restore to an empty instance|空のインスタンスに復旧',
     metaRow,
     modalAlert,
     modalSync,
     ...recoveryHints(),
     h('code','wrap',sid))
    dlg.dataset.customFocus='1'
    const modalCloseBtn=btn(closeText,()=>dlg.close(),'end outline')
    const modalCopyBtn=btn('复制快照编号|Copy snapshot ID|IDをコピー',async()=>{
     const cur=snapshots.find(x=>String(x.id)===sid)
     if(!cur||cur.status!=='ready'){
      syncModal()
      toast(t('该快照状态已变更，当前不可用于恢复说明复制，请重新选择可用快照。|Snapshot status changed and is no longer ready for recovery copy. Select another ready snapshot.|スナップショットの状態が変更され復旧用にコピーできません。別の利用可能な項目を選択してください。'),true)
      return
     }
     await copySnapshotId(sid,()=>{
      if(dlg.open&&dlg.isConnected){
       ;(!modalCopyBtn.disabled?modalCopyBtn:modalCloseBtn).focus({preventScroll:true})
      }
     })
     window.setTimeout(()=>{if(dlg.open&&dlg.isConnected)syncModal()},0)
    },'primary')
    const modalRefreshBtn=btn('刷新状态|Refresh status|状態を更新',async()=>{
     await update(false,true)
     window.setTimeout(()=>{
      if(dlg.open&&dlg.isConnected){
       const cur=snapshots.find(x=>String(x.id)===sid)
       const active=document.activeElement
       if(!cur||cur.status!=='ready'){
        if(!active||active===document.body||active===dlg||active===modalCopyBtn)modalCloseBtn.focus({preventScroll:true})
       }else if(!active||active===document.body||active===dlg){
        modalRefreshBtn.focus({preventScroll:true})
       }
      }
     },0)
    },'outline')
    const syncModal=()=>{
     if(!dlg.isConnected)return
     const cur=snapshots.find(x=>String(x.id)===sid)
     applySyncNote(modalSync,syncNoteText())
     if(!cur){
      const msg=t('该快照已不在服务端最新列表中（可能已被清理），已禁止继续复制该编号；请关闭弹窗后重新选择可用快照。|This snapshot is no longer in the latest server list (it may have been pruned). Copying is disabled; close this dialog and select another ready snapshot.|このスナップショットはサーバーの最新一覧にありません（整理された可能性があります）。コピーを無効化しました。閉じて別の利用可能な項目を選択してください。')
      if(modalAlert.hidden||modalAlert.textContent!==msg){
       modalAlert.textContent=msg
       modalAlert.hidden=false
      }
      if(document.activeElement===modalCopyBtn)modalCloseBtn.focus({preventScroll:true})
      modalCopyBtn.disabled=true
      return
     }
     const nextMeta=snapKey(cur)
     if(metaRow.dataset.snapSig!==nextMeta){
      metaRow.dataset.snapSig=nextMeta
      metaRow.replaceChildren(
       h('strong','wrap',date(cur.createdAt)),
       snapBadge(String(cur.status||'')),
       hint(size(cur.size)),
       hint(cur.verifiedAt?t('上次校验|Last verified|最終検証')+' · '+date(cur.verifiedAt):t('尚未记录校验时间|Not yet verified|未検証'))
      )
     }
     if(cur.status!=='ready'){
      const stLabel=t(states[cur.status]||String(cur.status||''))
      const msg=t('该快照最新状态为「|This snapshot is now "|このスナップショットの最新状態は「')+stLabel+t('」，当前不可用于恢复说明复制。|", so copying for recovery is disabled.|」のため復旧用にコピーできません。')
      if(modalAlert.hidden||modalAlert.textContent!==msg){
       modalAlert.textContent=msg
       modalAlert.hidden=false
      }
      if(document.activeElement===modalCopyBtn)modalCloseBtn.focus({preventScroll:true})
      modalCopyBtn.disabled=true
      return
     }
     if(!modalAlert.hidden){
      modalAlert.hidden=true
      modalAlert.textContent=''
      modalCopyBtn.disabled=false
     }
    }
    dlg.append(row(modalCopyBtn,modalRefreshBtn,modalCloseBtn))
    activeModal=dlg
    syncOpenModal=syncModal
    syncModal()
    dlg.addEventListener('close',()=>{
     if(activeModal===dlg)activeModal=null
     if(syncOpenModal===syncModal)syncOpenModal=null
     if(!disposed&&area.isConnected&&!document.querySelector('dialog[open]')){
      if(!focusSnapshot(sid,'recovery',true))refreshBtn.focus({preventScroll:true})
     }
    },{once:true})
   },'outline')
   recovery.dataset.snapRole='recovery'
   recovery.setAttribute('aria-label',`${t('恢复说明|Recovery instructions|復旧手順')}：${date(r.createdAt)}`)
   recovery.addEventListener('click',e=>e.stopPropagation())
   const selBadge=isSelected?h('span','stateTag','✓ '+t('已选|Selected|選択中')):null
   const snapCard=card(
    row(title(date(r.createdAt)),snapBadge(String(r.status||'')),hint(size(r.size)),selBadge),
    r.verifiedAt?hint(t('上次校验|Last verified|最終検証')+' · '+date(r.verifiedAt)):ready&&hint('尚未记录校验时间|Not yet verified|未検証'),
    !ready&&hint(r.status==='failed'
     ?'该快照备份失败，暂不可用于恢复。|This snapshot failed and cannot be used for recovery.|このスナップショットは失敗したため復旧には使用できません。'
     :r.status==='queued'||r.status==='running'
      ?'该快照尚未完成校验，变为「可用」后才可用于恢复。|This snapshot is not ready yet; it can be selected for recovery once Ready.|このスナップショットは未完了です。「利用可能」になると復旧用に選択できます。'
      :'该快照状态未知，暂不可用于恢复，请刷新核实。|This snapshot status is unknown and cannot be used for recovery; refresh to verify.|このスナップショットの状態は不明のため復旧には使用できません。更新して確認してください。'),
    r.error&&h('p','error',String(r.error)),
    ready&&row(pick,verify,recovery)
   )
   snapCard.classList.add('snapCard')
   if(ready)snapCard.classList.add('selectable')
   if(isSelected)snapCard.classList.add('selected')
   snapCard.dataset.snapshotId=sid
   snapCard.dataset.snapSig=cardSig
   if(ready){
    snapCard.addEventListener('click',e=>{
     if(e.target instanceof Element&&e.target.closest('button,a,input,code'))return
     selectSnapshot(sid)
    })
   }
   return snapCard
  })
  const keepSet=new Set<Node>(nodes)
  for(const child of Array.from(listBox.children)){
   if(!keepSet.has(child))child.remove()
  }
  for(let i=0;i<nodes.length;i++){
   if(listBox.children[i]!==nodes[i]){
    listBox.insertBefore(nodes[i],listBox.children[i]||null)
   }
  }
  if(focusedId&&canRestoreFocus&&!(document.activeElement instanceof Node&&listBox.contains(document.activeElement))){
   if(!focusSnapshot(focusedId,focusedRole,true)){
    const fallback=selectedId&&!snapshots.some(x=>String(x.id)===selectedId&&x.status==='ready')?guide.querySelector<HTMLElement>('[data-guide-role]'):null
    ;(fallback||refreshBtn).focus({preventScroll:true})
   }
  }
 }
 const update=async(isAuto=false,announceManual=false):Promise<void>=>{
  if(disposed)return
  if(isAuto&&(autoPaused||(fetchCtrl&&!fetchIsAuto)||startInFlight||verifyingIds.size>0)){
   if(!autoPaused)schedulePoll()
   return
  }
  clearTimer()
  const seq=++requestSeq
  const reqStartedAt=Date.now()
  if(fetchCtrl){fetchCtrl.abort();fetchCtrl=null}
  const ctrl=new AbortController()
  fetchCtrl=ctrl
  fetchIsAuto=isAuto
  if(!loadedOnce){
   lastListKey=''
   syncInfo.hidden=true
   guide.hidden=true
   listBox.replaceChildren(h('div','loading',t('加载中…|Loading…|読み込み中…')))
  }
  try{
   const res=await api<{items?:Data[];backupStatus?:Data}>(backupPath,'GET',undefined,ctrl.signal)
   if(disposed||!area.isConnected||ctrl.signal.aborted)return
   if(seq!==requestSeq)return
   if(isAuto&&autoPaused)return
   if(!res||typeof res!=='object'||!Array.isArray(res.items)){
    throw Error(t('备份快照列表返回格式异常，请稍后重试。|Invalid snapshots response. Please retry.|スナップショット一覧の応答形式が不正です。再試行してください。'))
   }
   const items=res.items
   const liveBs=(res.backupStatus&&typeof res.backupStatus==='object'?res.backupStatus:null) as Data|null
   const prevById=new Map<string,string>()
   for(const x of snapshots)prevById.set(String(x.id),String(x.status||''))
   const prevSig=lastListKey
   const wasLoaded=loadedOnce
   snapshots=items
   lastBackupStatus=liveBs
   loadedOnce=true
   guide.hidden=false
   lastSyncedAt=reqStartedAt
   syncFailed=false
   syncError=''
   renderDirAlert(liveBs)
   renderAutoBar()
   renderGuide()
   renderList()
   updateSyncNotices()
   if(announceManual){
    announce(snapshots.length
     ?`${t('备份记录已刷新|Snapshots refreshed|バックアップ履歴を更新しました')}（${snapshots.length} ${t('条|items|件')}）`
     :t('备份记录已刷新，暂无快照|Snapshots refreshed; no snapshots yet|バックアップ履歴を更新しました（項目なし）'))
   }else if(isAuto&&wasLoaded&&lastListKey!==prevSig){
    let becameReady=0,becameFailed=0
    for(const it of snapshots){
     const prevSt=prevById.get(String(it.id))
     if(prevSt==='queued'||prevSt==='running'){
      if(it.status==='ready')becameReady++
      else if(it.status==='failed')becameFailed++
     }
    }
    if(becameReady>0||becameFailed>0){
     const l=lang()
     const parts:string[]=[]
     if(becameReady>0)parts.push(l==='en'?`${becameReady} ready`:l==='ja'?`利用可能 ${becameReady} 件`:`${becameReady} 条变为可用`)
     if(becameFailed>0)parts.push(l==='en'?`${becameFailed} failed`:l==='ja'?`失敗 ${becameFailed} 件`:`${becameFailed} 条失败`)
     announce(l==='en'
      ?`Backup status updated: ${parts.join(', ')}.`
      :l==='ja'
       ?`バックアップ状態が更新されました（${parts.join('・')}）。`
       :`备份状态已更新：${parts.join('，')}。`)
    }
   }
   schedulePoll()
  }catch(e){
   if(disposed||seq!==requestSeq||ctrl.signal.aborted)return
   if(!loadedOnce){
    lastListKey=''
    lastDirAlertKey=''
    dirAlertHost.replaceChildren()
    syncInfo.hidden=true
    guide.hidden=true
    const errEl=h('div','error',message(e))
    errEl.setAttribute('role','alert')
    listBox.replaceChildren(errEl,btn('重试|Retry|再試行',async()=>{
     await update(false)
     if(!disposed&&area.isConnected&&!document.querySelector('dialog[open]')&&(document.activeElement===document.body||document.activeElement===null||!document.activeElement.isConnected)){
      ;(listBox.querySelector<HTMLElement>('[data-snap-role="pick"],button:not(:disabled)')||refreshBtn).focus({preventScroll:true})
     }
    },'outline'))
   }else{
    syncFailed=true
    syncError=message(e)
    updateSyncNotices()
    if(!isAuto){
     fail(e)
     const ts=fmtSyncTime(lastSyncedAt),l=lang()
     announce(l==='en'
      ?`Refresh failed. Still showing snapshot state from ${ts}.`
      :l==='ja'
       ?`更新に失敗しました。${ts} 時点の記録を表示中です。`
       :`手动刷新失败，当前仍显示 ${ts} 的旧同步记录。`)
    }
   }
   if(loadedOnce)schedulePoll()
  }finally{
   if(fetchCtrl===ctrl){fetchCtrl=null;fetchIsAuto=false}
  }
 }
 const start=btn('立即备份|Back up now|今すぐバックアップ',async()=>{
  if(disposed||startInFlight)return
  startInFlight=true
  clearTimer()
  try{
   const result=await post(backupPath)
   if(disposed||!area.isConnected)return
   const snapId=typeof result?.id==='string'?result.id.trim():''
   const st=typeof result?.status==='string'?result.status.trim():''
   if(!snapId||!st)throw Error(t('无法确认备份任务是否已排队，请刷新下方快照列表核实后再决定是否重试。|Could not confirm whether the backup job was queued; refresh the snapshot list before retrying.|バックアップがキュー投入されたか確認できません。下の一覧を更新して確認してから再試行してください。'))
   toast(st==='queued'||st==='running'
    ?t('备份任务已加入后台队列（尚未完成校验），请在下方列表等待状态变为「可用」。|Backup job queued (not completed or verified yet). Watch the list below until status becomes Ready.|バックアップをキューに追加しました（未完了・未検証）。下の一覧で「利用可能」になるまでお待ちください。')
    :`${t('备份请求已受理（尚未确认完成校验），当前返回状态：|Backup request accepted (completion/verification not confirmed yet); returned status: |バックアップ要求を受理しました（完了・検証は未確認）。応答状態：')}${t(states[st]||st)}`)
   startInFlight=false
   await update(false)
  }catch(e){
   startInFlight=false
   if(disposed||!area.isConnected)return
   void update(false)
   if(isUncertainResponse(e)){
    throw Error(t('未收到服务器完整响应，无法确认「立即备份」是否已排队；正在刷新列表，请先核实再决定是否重试以免重复排队。|Did not receive a complete server response, so it is uncertain whether the backup was queued. Refreshing the list—check before retrying to avoid duplicate jobs.|サーバーから完全な応答を受信できなかったため、バックアップがキュー投入されたか確認できません。一覧を更新して確認してから再試行してください。'))
   }
   throw e
  }finally{
   startInFlight=false
  }
 },'primary')
 const refreshBtn=btn('刷新|Refresh|更新',()=>update(false,true),'outline')
 signal?.addEventListener('abort',()=>{disposed=true;syncOpenModal=null;if(activeModal?.open)activeModal.close();activeModal=null;clearTimer();requestSeq++;fetchCtrl?.abort();fetchCtrl=null;verifyingIds.clear()},{once:true})
 guide.hidden=true
 area.append(dirAlertHost,autoBar,syncInfo,srLive,listBox,guide)
 void update(false)
 return card(title('备份记录|Snapshots|バックアップ履歴'),row(start,refreshBtn),area)
}
function parseFilterTimeRange(fromRaw:string,toRaw:string,out:Record<string,string>):string{
 if(fromRaw&&toRaw&&fromRaw>=toRaw)return '结束时间须晚于开始时间|End must be after start|終了日時を確認してください'
 for(const [k,raw] of [['from',fromRaw],['to',toRaw]] as const){
  if(raw){
   const d=new Date(raw)
   if(Number.isNaN(d.getTime()))return '时间格式无效|Invalid date/time|日時形式が不正です'
   out[k]=d.toISOString()
  }
 }
 return ''
}
function makeScopeTracker(opts:{
 scopeLabel:string
 dirtyMsg:string
 keys:readonly string[]
 readForm:()=>{filters:Record<string,string>;err:string}
 formatScope:(f:Record<string,string>)=>string
}){
 const scopeNote=h('p','muted wrap')
 const dirtyWarn=h('p','envNotice wrap',t(opts.dirtyMsg))
 dirtyWarn.role='status'
 dirtyWarn.hidden=true
 const sync=(active:Record<string,string>)=>{
  scopeNote.textContent=`${t(opts.scopeLabel)}：${opts.formatScope(active)}`
  const cur=opts.readForm()
  dirtyWarn.hidden=!cur.err&&opts.keys.every(k=>(cur.filters[k]||'')===(active[k]||''))
 }
 return {scopeNote,dirtyWarn,sync}
}
function makeCsvExportAction(opts:{
 path:string
 filename:string
 getFilters:()=>Record<string,string>
 isDisposed:()=>boolean
 onDone?:(res:Response)=>void
}){
 let exporting=false
 let ctrl:AbortController|null=null
 const abort=()=>{ctrl?.abort();ctrl=null}
 const button=btn('导出查询结果（CSV，最多一万条）|Export CSV (up to 10,000 rows)|CSV出力（最大1万件）',async()=>{
  if(opts.isDisposed()||exporting)return
  abort()
  const cur=new AbortController()
  ctrl=cur;exporting=true;button.disabled=true
  try{
   const data=await response(opts.path+query({...opts.getFilters()}),'GET',undefined,{},cur.signal)
   if(opts.isDisposed()||cur.signal.aborted)return
   if(!data.headers.get('content-type')?.includes('text/csv'))throw Error(t('未收到导出文件|No export file|出力できません'))
   const blob=await data.blob()
   if(opts.isDisposed()||cur.signal.aborted)return
   const a=h('a');a.href=URL.createObjectURL(blob);a.download=opts.filename
   a.click();setTimeout(()=>URL.revokeObjectURL(a.href),30000)
   opts.onDone?.(data)
  }catch(e){
   if(opts.isDisposed()||cur.signal.aborted)return
   throw e
  }finally{
   if(ctrl===cur)ctrl=null
   exporting=false
   button.disabled=false
  }
 },'outline')
 return {button,abort}
}

export function audit(signal?:AbortSignal){
 const isSuper=state.user?.role==='superadmin'
 const table=div(),summary=hint(''),controls=row(),pager=row(),policyHost=div()
 summary.setAttribute('role','status')
 summary.setAttribute('aria-live','polite')
 let activeFilters:Record<string,string>={},items:Data[]=[],hasMore=false,nextBefore='',reqSeq=0,policySeq=0,loadingMore=false,disposed=false
 let reqCtrl:AbortController|null=null
 let policyCtrl:AbortController|null=null
 let abortExport:(()=>void)|null=null
 signal?.addEventListener('abort',()=>{disposed=true;reqSeq++;policySeq++;reqCtrl?.abort();reqCtrl=null;policyCtrl?.abort();policyCtrl=null;abortExport?.()},{once:true})

 const loadAuditPolicy=(refocus=false)=>{
  if(disposed)return
  const seq=++policySeq
  policyCtrl?.abort()
  const ctrl=new AbortController()
  policyCtrl=ctrl
  void load(policyHost,async()=>{
   const res=await api('/admin/settings/audit','GET',undefined,ctrl.signal)
   if(disposed||ctrl.signal.aborted||seq!==policySeq)return []
   const validVer=typeof res?.version==='number'&&Number.isSafeInteger(res.version)&&res.version>=1
   const rawVals=res?.values&&typeof res.values==='object'&&!Array.isArray(res.values)?res.values as Data:null
   const validDays=Boolean(rawVals&&Object.hasOwn(rawVals,'retentionDays')&&typeof rawVals.retentionDays==='number'&&Number.isSafeInteger(rawVals.retentionDays)&&rawVals.retentionDays>=90&&rawVals.retentionDays<=1095)
   const validTrunc=Boolean(rawVals&&Object.hasOwn(rawVals,'truncateIp')&&typeof rawVals.truncateIp==='boolean')
   if(!validVer||!validDays||!validTrunc){
    throw Error(t('审计策略返回缺失或格式异常，已阻止编辑以防提交默认值；请点击重试。|Audit policy response is missing or invalid; editing blocked to prevent submitting defaults. Click Retry.|監査ポリシーの応答が欠落または不正のため既定値の誤送信を防ぎ編集を停止しました。再試行してください。'))
   }
   const version=res.version as number
   const curDays=rawVals!.retentionDays as number
   const curTrunc=rawVals!.truncateIp as boolean
   if(!isSuper){
    return [card(
     title('审计日志保留与隐私策略|Audit retention & privacy policy|監査ログの保持・プライバシー設定'),
     facts({retentionDays:curDays,truncateIp:curTrunc}),
     hint('仅超级管理员可修改审计日志保留天数与 IP 截断策略；隐私政策页将实时同步当前保留天数。|Only super admins can edit audit retention and IP truncation; the Privacy page reflects these values live.|保持日数とIP短縮は最高管理者のみ変更できます。プライバシーページにリアルタイム反映されます。')
    )]
   }
   const daysEl=input('retentionDays','number',curDays)
   daysEl.min='90';daysEl.max='1095'
   const truncEl=input('truncateIp','checkbox',curTrunc)
   const f=topErrorForm('保存并立即生效|Save and apply|保存して適用',async v=>{
    if(disposed||seq!==policySeq)return
    const nextDays=Number(v.retentionDays)
    if(!Number.isSafeInteger(nextDays)||nextDays<90||nextDays>1095){
     throw Error(t('审计日志保留天数须为 90 至 1095 之间的整数。|Audit retention must be an integer between 90 and 1095 days.|監査ログの保持日数は90〜1095の整数で指定してください。'))
    }
    try{
     await patch('/admin/settings/audit',{version,values:{retentionDays:nextDays,truncateIp:!!v.truncateIp}})
    }catch(e){
     if(disposed||seq!==policySeq)return
     if(isUncertainResponse(e)){
      throw Error(t('未收到完整响应，无法确认策略是否已保存；当前输入已保留，请刷新核实后再决定是否重试。|Incomplete response; save outcome is unknown. Your input is preserved—refresh to verify before retrying.|完全な応答を受信できず保存結果が未確認です。入力は保持されているため更新して確認後に再試行してください。'))
     }
     throw e
    }
    if(disposed||seq!==policySeq)return
    toast(nextDays<curDays
     ?t('保留期限已缩短并立即生效（已通知全部超级管理员；超期历史记录将在下次定时清理时移除，保存本身不会立即删库）。|Retention shortened and applied (super admins notified; records beyond the new window will be removed on the next scheduled cleanup, not during save).|保持期間を短縮・適用しました（全最高管理者へ通知済み。超過記録は次回定期整理で削除されます）。')
     :t('审计保留与隐私策略已保存并同步至隐私页。|Audit retention & privacy policy saved and synced to the Privacy page.|監査保持・プライバシー設定を保存しプライバシーページへ反映しました。'))
    loadAuditPolicy(true)
   },
    field('审计日志保留天数（90–1095 天，默认 365 天）|Audit retention days (90–1095, default 365)|監査ログ保持日数（90〜1095日・既定365日）',daysEl,true),
    field('截断新审计记录的来源 IP（IPv4 仅存前三段 /24，IPv6 仅存前 48 位 /48）|Truncate source IP on new audit records (IPv4 /24, IPv6 /48)|新規監査記録の接続元IPを短縮（IPv4 /24・IPv6 /48）',truncEl),
    hint('注意：缩短保留天数属于危险设置，保存一次即生效并通知全部超级管理员；保存时不会立刻删除历史审计，超出新期限的记录由后台定时任务自动清理且清理后不可恢复。来源 IP 默认取直连地址（仅显式启用站内回环代理信任时采信 127.0.0.1/::1 的单值规范化 X-Forwarded-For，不信任外部或未批准代理头），截断仅对后续新记录生效，绝不改写既有只追加记录。|Note: shortening retention is a high-risk setting that applies immediately and notifies all super admins; records beyond the new window are removed by the next scheduled cleanup (never on save) and cannot be recovered once purged. Source IP uses the direct peer by default (accepting single normalized X-Forwarded-For from 127.0.0.1/::1 only when in-stack local proxy trust is enabled; external/unapproved proxy headers are ignored), and truncation affects new records only without altering existing append-only logs.|注意：保持日数の短縮は即時適用され全最高管理者へ通知されます（保存時に即削除せず次回定期整理で削除・復元不可）。IPは既定で直接接続元を使用し、内部ローカルプロキシ信頼有効時のみ 127.0.0.1/::1 の単一正規化 X-Forwarded-For を採用（外部・未承認ヘッダは無視）、短縮は新規記録のみ適用されます。')
   )
   const heading=title('审计日志保留与隐私策略|Audit retention & privacy policy|監査ログの保持・プライバシー設定')
   heading.tabIndex=-1
   if(refocus){
    queueMicrotask(()=>{if(!disposed&&!ctrl.signal.aborted&&seq===policySeq&&!document.querySelector('dialog[open]')&&heading.isConnected)heading.focus({preventScroll:true})})
   }
   return [card(heading,f)]
  },ctrl.signal)
 }

 const moreBtn=btn('加载更多|Load more|さらに読み込む',()=>void loadPage(true),'outline')
 moreBtn.hidden=true
 pager.append(moreBtn)

 const fmtAuditVal=(v:unknown)=>v===null||v===undefined?'—':typeof v==='boolean'?t(v?'是|Yes|はい':'否|No|いいえ'):typeof v==='object'?JSON.stringify(v):String(v)===''?t('（空）|(empty)|（空）'):String(v)
 const renderAuditDiff=(sumObj:Data):HTMLElement|null=>{
  const pairs:[string,string,string][]=[
   ['before','after','变更前后|Before / After|変更前後'],
   ['old','new','变更前后|Before / After|変更前後'],
   ['oldName','newName','名称|Name|名前'],
   ['oldQuota','newQuota','配额|Quota|容量制限'],
   ['oldStatus','newStatus','状态|Status|状態'],
   ['oldRole','newRole','角色|Role|権限'],
   ['from','to','变更前后|Before / After|変更前後']
  ]
  const rows:HTMLElement[]=[]
  for(const [bk,ak,lbl] of pairs){
   if(Object.hasOwn(sumObj,bk)||Object.hasOwn(sumObj,ak)){
    const bVal=Object.hasOwn(sumObj,bk)?(bk.toLowerCase().includes('quota')&&typeof sumObj[bk]==='number'?size(sumObj[bk]):fmtAuditVal(sumObj[bk])):t('未记录|Not recorded|未記録')
    const aVal=Object.hasOwn(sumObj,ak)?(ak.toLowerCase().includes('quota')&&typeof sumObj[ak]==='number'?size(sumObj[ak]):fmtAuditVal(sumObj[ak])):t('未记录|Not recorded|未記録')
    rows.push(h('li','diffRow stack',
     h('strong','wrap',t(lbl)),
     h('div','diffBefore wrap',`− ${t('变更前|Before|変更前')}：${bVal}`),
     h('div','diffAfter wrap',`+ ${t('变更后|After|変更後')}：${aVal}`)
    ))
   }
  }
  if(!rows.length)return null
  const ul=h('ul','diffList',...rows)
  ul.setAttribute('aria-label',t('审计变更前后对比|Audit before and after comparison|監査変更の前後比較'))
  return ul
 }

 let refreshBtnRef:HTMLButtonElement|null=null
 let resetBtnRef:HTMLButtonElement|null=null
 const render=(restoreFocus=false,appendFocusStart:number|null=null)=>{
  const activeEl=document.activeElement
  const hadFocusInTable=table.contains(activeEl)
  const focusFree=!activeEl||activeEl===document.body||!activeEl.isConnected
  const canFocus=restoreFocus&&(focusFree||hadFocusInTable)
  const filterCount=Object.keys(activeFilters).length
  const filterSuffix=filterCount>0?` · ${t('已启用筛选|Active filters|絞り込み中')} ${filterCount}`:''
  summary.textContent=t('已加载审计记录|Loaded audit records|読み込み済み監査ログ')+' · '+items.length+(hasMore?'+':'')+filterSuffix
  moreBtn.hidden=!hasMore
  moreBtn.disabled=loadingMore
  table.replaceChildren(...(items.length?items.map(r=>{
   const resCode=String(r.result||'')
   const resTag=resCode==='success'
    ?h('span','stateTag poolTag','✓ '+statusName('success'))
    :resCode==='failure'
     ?h('span','stateTag bad poolTag','✕ '+statusName('failure'))
     :h('span','stateTag unknown poolTag','? '+t('未知（旧记录）|Unknown (legacy)|不明（旧記録）'))
   const roleText=r.role?statusName(String(r.role)):t('未知|Unknown|不明')
   const ipText=r.ip?String(r.ip):t('未知 / 内部事件|Unknown / internal|不明・内部イベント')
   const actorText=r.actorName&&r.actor&&r.actorName!==r.actor?`${String(r.actorName)} (${String(r.actor)})`:String(r.actorName||r.actor||t('未知|Unknown|不明'))
   const whenText=date(String(r.createdAt||''))
   const metaRow=h('div','row auditMeta',
    h('small','muted',`${t(labels.actor)}：${actorText}`),
    h('small','muted',`${t(labels.role)}：${roleText}`),
    h('small','muted',`${t(labels.ip)}：${ipText}`),
    h('small','muted',`${t(labels.target)}：${String(r.target||'—')}`)
   )
   const sumObj=r.summary&&typeof r.summary==='object'?r.summary as Data:{}
   const hasSum=Object.keys(sumObj).length>0
   const diffEl=hasSum?renderAuditDiff(sumObj):null
   let sumPre:HTMLElement|null=null
   if(hasSum){
    sumPre=h('pre','auditSummaryPre codeScroll',JSON.stringify(sumObj,null,2))
    sumPre.tabIndex=0
    sumPre.setAttribute('role','region')
    sumPre.setAttribute('aria-label',t('审计非敏感摘要 JSON（支持键盘滚动）|Audit non-sensitive summary JSON (keyboard scrollable)|監査非機密概要 JSON（キーボードスクロール対応）'))
   }
   const detSummary=h('summary','',t('详情与摘要|Details & summary|詳細と概要'))
   detSummary.setAttribute('aria-label',`${t('详情与摘要|Details & summary|詳細と概要')} · ${String(r.action||'')} · ${whenText}`)
   const details=h('details','userDetails',
    detSummary,
    facts({actor:r.actor||t('未知|Unknown|不明'),actorName:r.actorName||undefined,role:r.role||t('未知|Unknown|不明'),ip:ipText,target:r.target||'—',result:resCode?statusName(resCode):t('未知|Unknown|不明')}),
    diffEl,
    sumPre||hint('该记录无额外非敏感变更摘要（旧记录或基础事件）。|No additional non-sensitive change summary recorded (legacy or basic event).|追加の変更概要はありません（旧記録または基本イベント）。')
   )
   details.addEventListener('keydown',ev=>{
    if(ev.key==='Escape'&&details.open){ev.preventDefault();ev.stopPropagation();details.open=false;detSummary.focus({preventScroll:true})}
   })
   return card(row(h('strong','wrap',String(r.action||'')),resTag,h('span','end muted',whenText)),metaRow,details)
  }):[card(hint(filterCount>0?'当前筛选条件下暂无匹配的审计记录。|No audit records match the current filters.|現在の絞り込み条件に一致する監査ログはありません。':empty))]))
  if(!document.querySelector('dialog[open]')){
   if(appendFocusStart!==null&&(focusFree||activeEl===moreBtn)){
    const nextCard=table.children[appendFocusStart] as HTMLElement|undefined
    ;(nextCard?.querySelector<HTMLElement>('summary,button:not(:disabled)')||(!moreBtn.hidden&&!moreBtn.disabled?moreBtn:null)||resetBtnRef||refreshBtnRef)?.focus({preventScroll:true})
   }else if(hadFocusInTable||canFocus){
    ;(table.querySelector<HTMLElement>('summary,button:not(:disabled)')||resetBtnRef||refreshBtnRef)?.focus({preventScroll:true})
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
   const params:Record<string,string>={...activeFilters,limit:'50'}
   if(append)params.before=nextBefore
   const res=await api('/admin/audit'+query(params),'GET',undefined,ctrl.signal)
   if(disposed||ctrl.signal.aborted||seq!==reqSeq)return
   const prevLen=append?items.length:0
   if(!res||typeof res!=='object'||!Array.isArray(res.items)){
    throw Error(t('审计记录返回格式异常，请稍后重试。|Invalid audit records response. Please retry.|監査ログの応答形式が不正です。再試行してください。'))
   }
   const rows:Data[]=res.items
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
    moreBtn.hidden=true
    const errEl=h('div','error',message(e))
    errEl.setAttribute('role','alert')
    const retryBtn=btn('重试|Retry|再試行',()=>void loadPage(false,true),'outline')
    table.replaceChildren(errEl,retryBtn)
    if(fromRetry&&!document.querySelector('dialog[open]')&&(!document.activeElement||document.activeElement===document.body||!document.activeElement.isConnected||table.contains(document.activeElement))){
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

 const resultChoices:Record<string,string>={'':'全部结果|All results|すべての結果',success:'成功|Success|成功',failure:'失败|Failure|失敗',unknown:'未知（旧记录）|Unknown (legacy)|不明（旧記録）'}
 const actorIn=input('actor'),ipIn=input('ip'),resSel=select('result',resultChoices,''),actIn=input('action'),tgtIn=input('target'),fromIn=input('from','datetime-local'),toIn=input('to','datetime-local')
 const readFormFilters=()=>{
  const filters:Record<string,string>={}
  for(const [k,el] of [['actor',actorIn],['ip',ipIn],['action',actIn],['target',tgtIn],['result',resSel]] as const){
   const v=el.value.trim()
   if(v)filters[k]=v
  }
  const err=parseFilterTimeRange(fromIn.value,toIn.value,filters)
  return {filters,err}
 }
 const scope=makeScopeTracker({
  scopeLabel:'已应用条件（列表 / CSV 共用）|Applied scope (list / CSV)|適用条件（一覧・CSV共通）',
  dirtyMsg:'! 筛选已改但未应用，列表/CSV仍按上方已应用条件。|! Unapplied filter edits; list and CSV still use the applied scope above.|! 未適用の絞り込み変更あり。一覧・CSVは上の適用条件のままです。',
  keys:['actor','ip','action','target','result','from','to'],
  readForm:readFormFilters,
  formatScope:f=>{
   const parts:string[]=[]
   if(f.actor)parts.push(`${t(labels.actor)}=${f.actor}`)
   if(f.ip)parts.push(`${t(labels.ip)}=${f.ip}`)
   if(f.result)parts.push(`${t(labels.result)}=${t(resultChoices[f.result]||f.result)}`)
   if(f.action)parts.push(`${t(labels.action)}=${f.action}`)
   if(f.target)parts.push(`${t(labels.target)}=${f.target}`)
   if(f.from)parts.push(`${t('起|From|開始')}=${date(f.from)}`)
   if(f.to)parts.push(`${t('止|Until|終了')}=${date(f.to)}`)
   return parts.length?parts.join(' · '):t('全部记录|All records|全件')
  }
 })
 const search=topErrorForm('查询|Search|検索',async()=>{
  const {filters:next,err}=readFormFilters()
  if(err)throw Error(t(err))
  activeFilters=next
  abortExport?.()
  nextBefore='';hasMore=false
  scope.sync(activeFilters)
  await loadPage(false)
 },
  row(field('操作人（ID 或名称）|Actor (ID or name)|実行者（ID・名前）',actorIn),field('来源 IP|Source IP|接続元IP',ipIn),field(labels.result,resSel)),
  row(field('操作动作|Action|操作',actIn),field('目标对象|Target|対象',tgtIn)),
  row(field('起始时间|From|開始',fromIn),field('截止时间（不含）|Until (exclusive)|終了（含まない）',toIn))
 )
 search.addEventListener('input',()=>scope.sync(activeFilters))
 search.addEventListener('change',()=>scope.sync(activeFilters))
 refreshBtnRef=btn('刷新|Refresh|更新',()=>{nextBefore='';hasMore=false;void loadPage(false)},'outline')
 resetBtnRef=btn('清空筛选|Reset filters|条件をクリア',()=>{
  search.reset()
  for(const el of search.querySelectorAll<HTMLElement>('[aria-invalid="true"]'))el.removeAttribute('aria-invalid')
  const errEl=search.querySelector<HTMLElement>('[role="alert"]')
  if(errEl)errEl.textContent=''
  activeFilters={}
  abortExport?.()
  nextBefore='';hasMore=false
  scope.sync(activeFilters)
  void loadPage(false)
  resetBtnRef?.focus({preventScroll:true})
 },'outline')
 controls.append(refreshBtnRef,resetBtnRef)
 if(isSuper){
  const exp=makeCsvExportAction({
   path:'/admin/audit/export',
   filename:'audit.csv',
   getFilters:()=>activeFilters,
   isDisposed:()=>disposed,
   onDone:data=>{
    const truncated=data.headers.get('x-export-truncated')==='true'
    const exportedCount=data.headers.get('x-export-count')||'10000'
    if(truncated){
     toast(t(`已导出前 ${exportedCount} 条审计记录，但仍有更多匹配记录未包含；请缩小时间范围或增加筛选条件后分批导出（本次导出已写入审计记录）|Exported the first ${exportedCount} audit records, but more matching entries remain; narrow the time range or filters to export in batches (export logged).|先頭 ${exportedCount} 件の監査ログを出力しましたが、一致する記録がさらに残っています。期間や条件を絞り込んで分割出力してください（出力操作は監査記録済み）。`),true)
    }else{
     toast(t('审计日志已导出（本次导出已写入审计记录）|Audit CSV exported (export action logged)|監査ログを出力しました（出力操作も監査記録済み）'))
    }
   }
  })
  abortExport=exp.abort
  controls.append(exp.button)
 }
 scope.sync(activeFilters)
 loadAuditPolicy()
 void loadPage(false)
 return div(
  card(
   hint('审计日志为只追加记录：后台不提供修改或删除单条审计的入口与接口；旧记录中未采集的角色、来源 IP 或结果均如实标示为「未知」，不会伪造。来源 IP 默认取直连地址，仅在显式启用站内回环代理信任时采信 127.0.0.1/::1 代理的单一规范化 X-Forwarded-For（拒收外部与多值头）。|Audit logs are strictly append-only: no admin edit or delete endpoint exists. Legacy entries lacking role, IP, or result are shown explicitly as Unknown rather than fabricated. Source IP defaults to the direct peer and accepts single normalized X-Forwarded-For from 127.0.0.1/::1 only when in-stack local proxy trust is enabled (external/multi-value headers are rejected).|監査ログは追記専用で、管理画面からの編集・削除機能はありません。旧記録にない権限・IP・結果は「不明」と表示され捏造されません。IPは既定で直接接続元を使用し、内部ローカルプロキシ信頼有効時のみ 127.0.0.1/::1 の単一正規化 X-Forwarded-For を採用します。'),
   search,controls,scope.scopeNote,scope.dirtyWarn,summary
  ),
  table,
  pager,
  policyHost
 )
}

export function adminVisits(signal?:AbortSignal){
 const table=div(),insightsHost=div(),summary=hint(''),controls=row(),pager=row()
 summary.setAttribute('role','status')
 summary.setAttribute('aria-live','polite')
 let activeFilters:Record<string,string>={},items:Data[]=[],hasMore=false,nextBefore='',reqSeq=0,loadingMore=false,loaded=false,disposed=false
 let reqCtrl:AbortController|null=null
 let abortExport:(()=>void)|null=null
 let latestPeak:Data|null=null,latestGeoStatus:Data|null=null,latestGeoSummary:Data[]|null=null
 let refreshBtnRef:HTMLButtonElement|null=null
 let resetBtnRef:HTMLButtonElement|null=null
 signal?.addEventListener('abort',()=>{disposed=true;reqSeq++;reqCtrl?.abort();reqCtrl=null;abortExport?.()},{once:true})
 const finiteCount=(v:unknown):v is number=>typeof v==='number'&&Number.isFinite(v)&&v>=0
 const missingStatEl=(label:string)=>{
  const el=h('p','envNotice wrap',`? ${t(label)}（${t('统计暂不可用，请刷新重试|statistics unavailable; refresh to retry|統計は現在利用できません。更新して再試行')}）`)
  el.role='alert'
  return el
 }
 const moreBtn=btn('加载更多|Load more|さらに読み込む',()=>void loadPage(true),'outline')
 moreBtn.hidden=true
 pager.append(moreBtn)
 const renderInsights=()=>{
  if(!loaded){insightsHost.replaceChildren();return}
  const peakValid=Boolean(latestPeak&&finiteCount(latestPeak.totalVisits)&&Array.isArray(latestPeak.topMinutes))
  const total=peakValid?(latestPeak!.totalVisits as number):-1
  const peakMin=peakValid?String(latestPeak!.peakMinute||''):''
  const peakCntOk=peakValid&&finiteCount(latestPeak!.peakCount)
  const topMins:Data[]=peakValid?(latestPeak!.topMinutes as Data[]):[]

  const peakTag=peakValid
   ?h('span','stateTag poolTag',`${t('总计|Total|合計')}：${total}`)
   :h('span','stateTag unknown poolTag','? '+t('总计：未知|Total: unknown|合計：不明'))
  const peakLead:Child=!peakValid
   ?missingStatEl('访问高峰统计缺失或异常|Peak stats missing or invalid|ピーク統計が欠落または不正')
   :total===0
    ?hint('当前筛选条件下共有 0 条访问记录。|Zero visits match the applied filters.|適用条件のアクセス記録は 0 件です。')
    :peakMin&&peakCntOk
     ?h('p','wrap',`${t('最高单分钟|Peak minute|最大ピーク分')}：${date(peakMin)} (${peakMin}) · ${latestPeak!.peakCount} ${t('次|visits|件')}`)
     :h('p','envNotice wrap','? '+t('高峰分钟统计缺失（未知）。|Peak minute stat missing (unknown).|ピーク分統計が欠落（不明）。'))
  const peakBlock=h('div','stack peakCard',
   row(
    h('strong','',t('按分钟访问高峰统计（当前筛选窗口）|Per-minute access peaks (filtered window)|分単位アクセス集中統計（絞り込み範囲）')),
    peakTag
   ),
   peakLead,
   peakValid&&topMins.length?(()=>{
    const ol=h('ol','peakList')
    for(const pm of topMins){
     const mStr=String(pm?.minute||'')
     const cTxt=finiteCount(pm?.count)?`${pm.count} ${t('次|visits|件')}`:t('未知|Unknown|不明')
     ol.append(h('li','row peakRow',h('span','wrap',mStr?`${date(mStr)} (${mStr})`:t('未知|Unknown|不明')),h('strong','end',cTxt)))
    }
    return ol
   })():null,
   hint('说明：当前在查询时按 UTC 分钟聚合统计访问高峰；写入侧“高峰合并阈值”基线未规定具体数值，暂不自定阈值，仍按事件保留明细。|Note: Peak buckets aggregate per UTC minute on query. No write-side row-coalescing threshold is specified in the baseline, so individual visit events remain recorded without inventing a threshold.|補足：ピーク集計はクエリ時にUTC分単位で行います。書き込み時の統合しきい値は基線で数値未定のため独自設定せず、各イベント明細を保持します。')
  )

  const geoStatusValid=Boolean(latestGeoStatus&&typeof latestGeoStatus.available==='boolean')
  const geoAvail=geoStatusValid&&latestGeoStatus!.available===true
  const geoTag=!geoStatusValid
   ?h('span','stateTag unknown poolTag','? '+t('地区库状态未知|Region DB status unknown|地域DB状態不明'))
   :geoAvail
    ?h('span','stateTag poolTag','✓ '+t('已接入离线地区库|Offline GeoIP active|オフライン地域DB有効'))
    :h('span','stateTag unknown poolTag','? '+t('离线地区库：未配置（地区不可用）|Offline GeoIP: not configured (unavailable)|オフライン地域DB：未設定（利用不可）'))
  const geoSummaryMissing=latestGeoSummary===null||(peakValid&&total>0&&latestGeoSummary.length===0)
  const geoList=geoSummaryMissing
   ?missingStatEl('地区统计缺失或异常|Region stats missing or invalid|地域統計が欠落または不正')
   :latestGeoSummary!.length
    ?h('div','row poolFacts',...latestGeoSummary!.map(g=>h('span','stateTag unknown',`${statusName(String(g?.region||'unknown'))}：${finiteCount(g?.count)?g.count:t('未知|Unknown|不明')}`)))
    :peakValid&&total===0
     ?hint('当前筛选条件下共有 0 条访问记录，无地区分布。|Zero matching visits; no region breakdown.|適用条件は 0 件のため地域分布はありません。')
     :hint('地区列表为空且总计暂不可用，无法确认实际条数。|Region list is empty and total count is unavailable; actual count cannot be confirmed.|地域一覧は空で総件数も取得できないため実件数を確認できません。')
  const geoHint=!geoStatusValid
   ?hint('响应缺少有效地区库状态，请刷新核实。|Response omitted valid region DB status; refresh to verify.|有効な地域DB状態が未返却です。更新して確認してください。')
   :geoAvail
    ?hint('仅使用本地离线地区库解析（不外联查询），保留 IP 截断边界。|Local offline region lookup only (no external queries), preserving IP truncation.|ローカル地域DBのみ使用（外部通信なし・IP短縮維持）。')
    :hint('当前未配置离线 IP 地区库，绝不联网查询外部地区接口或编造归属地；界面与导出 CSV 均如实输出「未知」，保留既有 IP 截断隐私边界。|No offline IP region database is configured. External geo lookups and fabricated locations are strictly avoided; both UI and CSV export report Unknown while preserving IP truncation settings.|オフラインIP地域DBは未設定のため、外部API参照や推測表示は一切行いません。画面・CSVともに「不明」と表示し、IP短縮設定を維持します。')
  const geoBlock=h('div','stack peakCard',
   row(h('strong','',t('离线地区统计|Offline region statistics|オフライン地域統計')),geoTag),
   geoList,
   geoHint
  )

  insightsHost.replaceChildren(card(peakBlock,geoBlock))
 }
 const render=(restoreFocus=false,fromMore=false)=>{
  const activeEl=document.activeElement
  const hadFocusInTable=table.contains(activeEl)
  const focusFree=!activeEl||activeEl===document.body||!activeEl.isConnected
  const canFocus=restoreFocus&&(focusFree||hadFocusInTable)
  renderInsights()
  const filterCount=Object.keys(activeFilters).length
  const filterSuffix=filterCount>0?` · ${t('已启用筛选|Active filters|絞り込み中')} ${filterCount}`:''
  summary.textContent=t('已加载访问记录|Loaded visit records|読み込み済みアクセス記録')+' · '+items.length+(hasMore?'+':'')+filterSuffix
  moreBtn.hidden=!hasMore
  moreBtn.disabled=loadingMore
  table.replaceChildren(...(items.length?items.map(r=>card(
   row(h('strong','wrap',statusName(String(r.action||''))+(r.fileName?' · '+String(r.fileName):'')),hint(date(r.createdAt))),
   facts({linkId:r.linkId,fileId:r.fileId||undefined,fileName:r.fileName||undefined,ownerId:r.ownerId||undefined,ownerUsername:r.ownerUsername||undefined,ip:r.ip||'—',region:String(r.region||'unknown'),agent:r.agent||'—'})
  )):[hint(filterCount>0?'当前筛选条件下暂无匹配的访问记录。|No visit records match the current filters.|現在の絞り込み条件に一致するアクセス記録はありません。':empty)]))
  if(!document.querySelector('dialog[open]')){
   if(fromMore&&(focusFree||activeEl===moreBtn)){
    ;((!moreBtn.hidden&&!moreBtn.disabled?moreBtn:null)||resetBtnRef||refreshBtnRef)?.focus({preventScroll:true})
   }else if(hadFocusInTable||canFocus){
    ;(resetBtnRef||refreshBtnRef)?.focus({preventScroll:true})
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
   loaded=false;items=[];nextBefore='';hasMore=false;loadingMore=false
   moreBtn.hidden=true;moreBtn.disabled=false
   summary.textContent=''
   latestPeak=null;latestGeoStatus=null;latestGeoSummary=null
   insightsHost.replaceChildren()
   table.replaceChildren(h('div','loading',t('加载中…|Loading…|読み込み中…')))
  }
  try{
   const params:Record<string,string>={...activeFilters,limit:'50'}
   if(append)params.before=nextBefore
   const res=await api('/admin/visits'+query(params),'GET',undefined,ctrl.signal)
   if(disposed||ctrl.signal.aborted||seq!==reqSeq)return
   if(!res||typeof res!=='object'||!Array.isArray(res.items)){
    throw Error(t('访问记录返回格式异常，请稍后重试。|Invalid visit records response. Please retry.|アクセス記録の応答形式が不正です。再試行してください。'))
   }
   const pageRows:Data[]=res.items
   items=append?[...items,...pageRows]:pageRows
   hasMore=res.hasMore===true
   nextBefore=hasMore?String(res.nextBefore||''):''
   if(!append){
    loaded=true
    latestPeak=(res.peakSummary&&typeof res.peakSummary==='object')?res.peakSummary as Data:null
    latestGeoStatus=(res.geoStatus&&typeof res.geoStatus==='object')?res.geoStatus as Data:null
    latestGeoSummary=Array.isArray(res.geoSummary)?res.geoSummary as Data[]:null
   }
   loadingMore=false
   render(fromRetry,hadFocusOnMore)
  }catch(e){
   if(disposed||ctrl.signal.aborted||seq!==reqSeq)return
   loadingMore=false
   moreBtn.disabled=false
   if(!append){
    loaded=false
    moreBtn.hidden=true
    const errEl=h('div','error',message(e))
    errEl.setAttribute('role','alert')
    const retryBtn=btn('重试|Retry|再試行',()=>void loadPage(false,true),'outline')
    table.replaceChildren(errEl,retryBtn)
    if(fromRetry&&!document.querySelector('dialog[open]')&&(!document.activeElement||document.activeElement===document.body||!document.activeElement.isConnected||table.contains(document.activeElement))){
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
 const actionChoices:Record<string,string>={'':'全部|All|すべて',view:'打开分享|Opened|閲覧',preview:'预览|Preview|プレビュー',playback:'播放|Playback|再生',download:'下载|Download|ダウンロード',password_failed:'密码错误|Wrong password|パスワード誤り'}
 const linkIn=input('linkId'),ownerIn=input('ownerId'),actionSel=select('action',actionChoices,''),fromIn=input('from','datetime-local'),toIn=input('to','datetime-local')
 const readFormFilters=()=>{
  const filters:Record<string,string>={}
  for(const [k,el] of [['linkId',linkIn],['ownerId',ownerIn],['action',actionSel]] as const){
   const v=el.value.trim()
   if(v)filters[k]=v
  }
  const err=parseFilterTimeRange(fromIn.value,toIn.value,filters)
  return {filters,err}
 }
 const scope=makeScopeTracker({
  scopeLabel:'已应用条件（统计 / 列表 / CSV 共用）|Applied scope (stats / list / CSV)|適用条件（統計・一覧・CSV共通）',
  dirtyMsg:'! 筛选已改但未应用，统计/列表/CSV仍按上方已应用条件。|! Unapplied filter edits; stats, list, and CSV still use the applied scope above.|! 未適用の絞り込み変更あり。統計・一覧・CSVは上の適用条件のままです。',
  keys:['linkId','ownerId','action','from','to'],
  readForm:readFormFilters,
  formatScope:f=>{
   const parts:string[]=[]
   if(f.linkId)parts.push(`${t(labels.linkId)}=${f.linkId}`)
   if(f.ownerId)parts.push(`${t(labels.ownerId)}=${f.ownerId}`)
   if(f.action)parts.push(`${t(labels.action)}=${t(actionChoices[f.action]||f.action)}`)
   if(f.from)parts.push(`${t('起|From|開始')}=${date(f.from)}`)
   if(f.to)parts.push(`${t('止|Until|終了')}=${date(f.to)}`)
   return parts.length?parts.join(' · '):t('全部记录|All records|全件')
  }
 })
 const search=topErrorForm('查询|Search|検索',async()=>{
  const {filters:next,err}=readFormFilters()
  if(err)throw Error(t(err))
  activeFilters=next
  abortExport?.()
  nextBefore='';hasMore=false
  scope.sync(activeFilters)
  await loadPage(false)
 },
  row(field(labels.linkId,linkIn),field(labels.ownerId,ownerIn),field(labels.action,actionSel)),
  row(field('起始时间|From|開始',fromIn),field('截止时间（不含）|Until (exclusive)|終了（含まない）',toIn))
 )
 search.addEventListener('input',()=>scope.sync(activeFilters))
 search.addEventListener('change',()=>scope.sync(activeFilters))
 refreshBtnRef=btn('刷新|Refresh|更新',()=>{nextBefore='';hasMore=false;void loadPage(false)},'outline')
 resetBtnRef=btn('清空筛选|Reset filters|条件をクリア',()=>{
  search.reset()
  for(const el of search.querySelectorAll<HTMLElement>('[aria-invalid="true"]'))el.removeAttribute('aria-invalid')
  const errEl=search.querySelector<HTMLElement>('[role="alert"]')
  if(errEl)errEl.textContent=''
  activeFilters={}
  abortExport?.()
  nextBefore='';hasMore=false
  scope.sync(activeFilters)
  void loadPage(false)
  resetBtnRef?.focus({preventScroll:true})
 },'outline')
 controls.append(refreshBtnRef,resetBtnRef)
 if(state.user?.role==='superadmin'){
  const exp=makeCsvExportAction({
   path:'/admin/visits/export',
   filename:'visits.csv',
   getFilters:()=>activeFilters,
   isDisposed:()=>disposed
  })
  abortExport=exp.abort
  controls.append(exp.button)
 }
 scope.sync(activeFilters)
 void loadPage(false)
 return div(card(
  title('全站访问记录|Site-wide visit records|サイト全体のアクセス記録'),
  hint('每条访问明细按访问时间保留（默认 90 天，可在下方分享设置调整），与普通分享过期 30 天清理分离，不受过期链接清理或文件清理级联影响。开启 IP 截断后仅对新记录生效（IPv4 仅存前三段 /24，IPv6 仅存前 48 位 /48）；未内置离线地区库，界面与 CSV 均如实显示「未知」。|Each visit record is retained by its own timestamp (default 90 days, configurable below) independently of the 30-day expired link cleanup and file purges. IP truncation applies to new visits only (IPv4 /24, IPv6 /48); no offline GeoIP database is bundled, so both UI and CSV show Unknown.|各アクセス記録はアクセス日時基準で保持され（既定90日・下で変更可）、期限切れリンクの30日後整理やファイル完全削除とは独立しています。IP短縮は新規記録のみ適用（IPv4 /24・IPv6 /48）され、オフライン地域DB未同梱のため画面・CSVとも「不明」表示です。'),
  search,controls,scope.scopeNote,scope.dirtyWarn,summary
 ),insightsHost,table,pager)
}

const scenes:Data={login:'登录|Sign in|ログイン',register:'注册|Registration|登録',email:'发送邮件|Send email|メール送信',reset:'重置密码|Reset password|パスワード再設定',unlock:'访问加密分享|Unlock link|共有のロック解除'}
const captchaProviderNames:Record<string,string>={
 local:'内置·计算验证（PoW / 图形）|Built-in verification (PoW / image)|内蔵認証（計算検証／画像）',
 turnstile:'Cloudflare Turnstile',
 hcaptcha:'hCaptcha',
 recaptcha:'Google reCAPTCHA',
 friendly:'Friendly Captcha',
 tencent:'腾讯云验证码|Tencent Captcha|Tencent Captcha',
 aliyun:'阿里云验证码|Alibaba Cloud Captcha|Alibaba Cloud Captcha',
 geetest:'极验 GeeTest|GeeTest|GeeTest'
}
export async function verification(routes:Data={},signal?:AbortSignal){
 const routeMap:Data=routes&&typeof routes==='object'&&!Array.isArray(routes)?routes:{}
 const res=await api('/admin/captcha','GET',undefined,signal)
 if(signal?.aborted)return {routesBox:div(),checks:div(),apply:()=>{}}
 if(!res||typeof res!=='object'||!Array.isArray(res.items)){
  throw Error(t('人机验证渠道列表返回格式异常，请重试加载。|Captcha provider list response is invalid; please retry.|認証チャネル一覧の応答形式が不正です。再試行してください。'))
 }
 const providers:Data[]=res.items.filter((x:unknown)=>Boolean(x&&typeof x==='object'&&typeof (x as Data).id==='string'&&(x as Data).id.trim()))
 const cfgState=(p?:Data):'yes'|'no'|'unknown'=>p&&Object.hasOwn(p,'configured')&&typeof p.configured==='boolean'?(p.configured?'yes':'no'):'unknown'
 const local='内置·计算验证（默认，不连接第三方）|Built-in local verification (default, no third-party calls)|内蔵ローカル認証（既定・外部通信なし）'
 const providerLabel=(pid:string)=>captchaProviderNames[pid]?t(captchaProviderNames[pid]):pid
 const routesBox=card(
  title('分场景验证|Verification by action|操作別認証'),
  hint('全新安装默认全部场景使用「内置·计算验证」（不连接外部服务）。开启受攻击模式后会停用图形验证码并加强登录防护；第三方渠道须先在服务器配置环境变量并通过下方测试后再选用。|Fresh installs default every action to built-in local verification (zero third-party calls). Attack mode disables image challenges and tightens sign-in protection; third-party providers must be configured on the server and tested below before use.|新規インストール時はすべての操作で内蔵ローカル認証が既定です（外部通信なし）。攻撃モード有効時は画像認証が無効化されます。外部プロバイダーはサーバー設定と下のテスト完了後に選択してください。')
 )
 const sceneSelects:Record<string,HTMLSelectElement>={}
 const previewList=h('ul','stack')
 const renderPreview=()=>{
  const nodes:HTMLElement[]=[]
  for(const [scene,label] of Object.entries(scenes)){
   const cur=sceneSelects[scene]?.value||routeMap[scene]||'local'
   const prov=providers.find(p=>p.id===cur)
   const isLocal=cur==='local'
   const st=cfgState(prov)
   const badge=isLocal
    ?h('span','stateTag poolTag','✓ '+t('内置默认|Built-in default|内蔵既定'))
    :st==='unknown'
     ?h('span','stateTag unknown poolTag','? '+t('状态未知|Status unknown|状態不明'))
     :st==='yes'&&supported(cur)
      ?h('span','stateTag poolTag','✓ '+t('已配置|Configured|設定済み'))
      :st==='yes'
       ?h('span','stateTag warn poolTag','! '+t('缺少前端组件|Missing component|部品なし'))
       :h('span','stateTag warn poolTag','! '+t('未配置|Not configured|未設定'))
   nodes.push(h('li','row',h('strong','',t(label)),h('span','wrap',providerLabel(cur)),badge))
  }
  previewList.replaceChildren(...nodes)
 }
 for(const [scene,label] of Object.entries(scenes)){
  const selected=String(routeMap[scene]||'local')
  const choices:Data={local}
  for(const p of providers)if(cfgState(p)==='yes'&&supported(p.id))choices[p.id]=providerLabel(p.id)
  if(!choices[selected]){
   const st=cfgState(providers.find(p=>p.id===selected))
   const suffix=st==='unknown'?'状态未知|Status unknown|状態不明':st==='no'?'未配置|Not configured|未設定':'缺少组件|Component missing|部品なし'
   choices[selected]=providerLabel(selected)+' · '+t(suffix)
  }
  const sel=select('scene.'+scene,choices,selected)
  sel.addEventListener('change',renderPreview)
  sceneSelects[scene]=sel
  routesBox.append(field(label,sel))
 }
 renderPreview()
 routesBox.append(h('div','siteReadOnlyBox stack',
  h('strong','',t('当前草稿生效预览（只读）|Draft routing preview (read-only)|現在の下書きプレビュー（読み取り専用）')),
  previewList
 ))

 const checks=card(
  title('人机验证渠道清单与连通测试|Verification channels & testing|認証チャネル一覧とテスト'),
  hint('渠道密钥仅在服务器环境变量管理，浏览器不展示或保存明文密钥；测试时请提交厂商生成的单次测试响应。|Channel secrets are managed only in server environment variables and are never shown or stored in the browser. Submit a single-use test response from the provider to verify.|秘密鍵はサーバー環境変数のみで管理され、ブラウザーには表示・保存されません。テストには提供元の使い捨て応答を使用してください。'),
  row(
   h('strong','',t(captchaProviderNames.local)),
   h('span','stateTag poolTag','✓ '+t('内置可用|Built-in ready|内蔵利用可能')),
   h('small','muted wrap',t('无需外网或密钥，全新安装默认兜底渠道。|No external network or keys required; default fallback on fresh installs.|外部通信・鍵不要。新規インストール時の既定チャネルです。'))
  )
 )
 let activePanel:HTMLDialogElement|null=null
 let testCtrl:AbortController|null=null
 signal?.addEventListener('abort',()=>{
  testCtrl?.abort();testCtrl=null
  if(activePanel?.open)activePanel.close()
  activePanel=null
 },{once:true})
 for(const p of providers.filter(p=>!['image','local'].includes(p.id))){
  const st=cfgState(p)
  const hasWidget=supported(p.id)
  const badge=st==='unknown'
   ?h('span','stateTag unknown poolTag','? '+t('状态未知|Status unknown|状態不明'))
   :st==='yes'
    ?(hasWidget
      ?h('span','stateTag poolTag','✓ '+t('服务器已配置且组件就绪|Configured & ready|設定済み・利用可能'))
      :h('span','stateTag warn poolTag','! '+t('服务器已配置但缺少前端组件|Configured, frontend widget missing|設定済み・フロント部品未導入')))
    :h('span','stateTag unknown poolTag',t('未配置|Not configured|未設定'))
  const line=row(h('strong','',providerLabel(p.id)),badge)
  if(st==='yes'){
   const testBtn:HTMLButtonElement=btn('测试|Test|テスト',()=>{
    if(signal?.aborted)return
    if(activePanel?.open)activePanel.close()
    const token=input('token','password');token.autocomplete='off'
    const extra=p.id==='tencent'?['randstr']:p.id==='geetest'?['lotNumber','captchaOutput','genTime']:[]
    const extraInputs=extra.map(k=>{const el=input(k,'password');el.autocomplete='off';return el})
    const panel=modal(providerLabel(p.id),hint('提交厂商提供的单次测试响应。请勿输入密钥。|Use a single-use test response from the provider. Never enter private keys.|使い捨てテスト応答を入力します。秘密鍵は入力しないでください。'),
     topErrorForm('提交测试|Run test|テストを実行',async v=>{
      if(signal?.aborted||!panel.open)return
      token.value=''
      for(const ei of extraInputs)ei.value=''
      testCtrl?.abort()
      const ctrl=new AbortController()
      testCtrl=ctrl
      let result:Data
      try{
       result=await api('/admin/captcha/'+id(p.id)+'/test','POST',v,ctrl.signal)
      }catch(e){
       if(signal?.aborted||ctrl.signal.aborted||!panel.open)return
       if(isUncertainResponse(e)){
        throw Error(t('未收到服务器完整响应，本次验证测试结果未知（不代表已通过或未通过）；单次测试响应可能已失效，请重新获取后再测试。|Incomplete server response; test outcome is unknown (neither verified nor confirmed failed). Single-use response may have been consumed; obtain a fresh one before retrying.|完全な応答を受信できずテスト結果は不明です（成功・失敗ともに未確認）。使い捨て応答が消費済みの可能性があるため再取得して再試行してください。'))
       }
       throw e
      }finally{
       if(testCtrl===ctrl)testCtrl=null
      }
      if(signal?.aborted||ctrl.signal.aborted||!panel.open)return
      if(!result||typeof result!=='object'||typeof result.ok!=='boolean'){
       throw Error(t('服务器未返回有效的验证结果，本次测试结果未知（不代表已通过）；请核实后端日志后再试。|Server did not return a valid verification result; outcome is unknown (not verified). Check server logs before retrying.|有効な検証結果が返されずテスト結果は不明です（成功ではありません）。サーバーログを確認して再試行してください。'))
      }
      if(result.ok!==true)throw Error(t('验证未通过|Verification failed|認証失敗'))
      panel.close();toast(t('验证通过|Verified|認証成功'))
     },field('测试响应|Test response|テスト応答',token,true),...extra.map((k,i)=>field(k,extraInputs[i],true))))
    activePanel=panel
    panel.dataset.customFocus='1'
    panel.addEventListener('close',()=>{
     testCtrl?.abort();testCtrl=null
     if(activePanel===panel)activePanel=null
     if(!signal?.aborted&&testBtn.isConnected&&!document.querySelector('dialog[open]'))testBtn.focus({preventScroll:true})
    },{once:true})
   },'outline')
   testBtn.setAttribute('aria-label',`${t('测试|Test|テスト')}：${providerLabel(p.id)}`)
   line.append(testBtn)
  }
  checks.append(line)
 }
 return {routesBox,checks,apply:(v:Data)=>{
  v.routes={}
  for(const scene of Object.keys(scenes)){
   v.routes[scene]=v['scene.'+scene]
   delete v['scene.'+scene]
  }
 }}
}

export function smtpPanel(signal?:AbortSignal){
 type SmtpTestFeedback={kind:'accepted'|'unknown'|'failed';msg:string}
 const smtpTestGuardKey='drive.admin.smtpTestLast'
 const statusHost=div(),logsTable=div(),logsSummary=hint(''),logsPager=row()
 logsSummary.setAttribute('role','status')
 logsSummary.setAttribute('aria-live','polite')
 let activeFilters:Record<string,string>={},items:Data[]=[],hasMore=false,nextBefore='',reqSeq=0,statusSeq=0,loadingMore=false,disposed=false
 let reqCtrl:AbortController|null=null
 let statusCtrl:AbortController|null=null
 let testInFlight=false,testSyncing=false,lastOwnValid=false,lastConfigured=false
 let sendTestBtnRef:HTMLButtonElement|null=null
 let feedbackHostRef:HTMLElement|null=null
 let lastTestFeedback:SmtpTestFeedback|null=null
 let refreshLogsBtnRef:HTMLButtonElement|null=null
 let resetLogsBtnRef:HTMLButtonElement|null=null
 signal?.addEventListener('abort',()=>{disposed=true;reqSeq++;statusSeq++;reqCtrl?.abort();reqCtrl=null;statusCtrl?.abort();statusCtrl=null},{once:true})

 const readSmtpTestGuard=():'inflight'|'unknown'|'accepted'|''=>{
  const uid=String(state.user?.id||'')
  if(!uid)return ''
  try{
   const raw=sessionStorage.getItem(smtpTestGuardKey)
   if(!raw)return ''
   const parsed=JSON.parse(raw)
   const kind=parsed&&typeof parsed==='object'?parsed.kind:''
   const at=Number(parsed?.at||0)
   if(parsed?.uid!==uid||(kind!=='inflight'&&kind!=='unknown'&&kind!=='accepted')||!Number.isFinite(at)||at<=0||Date.now()-at>600000||at>Date.now()+60000){
    sessionStorage.removeItem(smtpTestGuardKey)
    return ''
   }
   return kind
  }catch{
   try{sessionStorage.removeItem(smtpTestGuardKey)}catch{}
   return ''
  }
 }
 const writeSmtpTestGuard=(kind:'inflight'|'unknown'|'accepted'|'',expectedUid?:string)=>{
  const uid=String(state.user?.id||'')
  if(expectedUid!==undefined&&uid!==expectedUid)return
  try{
   if(!kind||!uid)sessionStorage.removeItem(smtpTestGuardKey)
   else sessionStorage.setItem(smtpTestGuardKey,JSON.stringify({uid,kind,at:Date.now()}))
  }catch{}
 }
 const priorGuard=readSmtpTestGuard()
 if(priorGuard==='inflight'||priorGuard==='unknown'){
  lastTestFeedback={
   kind:'unknown',
   msg:t('刷新前曾发起测试邮件且未确认结果（本地 SMTP 中继可能已受理，也可能投递失败）。请先核对下方刷新后的发送记录与本人邮箱，再决定是否重新发送，避免重复发信。|A test email was requested before refresh without a confirmed result (the local SMTP relay may have accepted or failed it). Check the refreshed send logs below and your inbox before resending to avoid duplicates.|更新前に送信したテストメールの結果が未確認です（ローカルSMTPリレーが受理済みの場合も失敗の場合もあります）。下の送信履歴と受信箱を確認してから重複送信を避けて再試行してください。')
  }
  testSyncing=true
 }else if(priorGuard==='accepted'){
  lastTestFeedback={
   kind:'accepted',
   msg:t('刷新前最近一次测试邮件已由本地 SMTP 中继受理（不代表收件箱已确认收到）。请先核对下方发送记录与本人邮箱，确认未收到或确需复测后再重新发送，避免重复发信。|The most recent test email before refresh was accepted by the local SMTP relay (not confirmed received in inbox). Check the send logs below and your inbox before resending to avoid duplicates.|更新前の直近テストメールはローカルSMTPリレーに受理されています（着信完了の確認ではありません）。下の送信履歴と受信箱を確認してから重複送信を避けて再試行してください。')
  }
  testSyncing=true
 }

 const buildFeedbackNode=(fb:SmtpTestFeedback)=>{
  if(fb.kind==='accepted'){
   const el=h('div','envNotice wrap',h('span','stateTag poolTag','● '+t('中继已受理|Relay accepted|リレー受理済み')),' ',fb.msg)
   el.role='status'
   return el
  }
  if(fb.kind==='unknown'){
   const el=h('div','envNotice wrap',h('span','stateTag unknown poolTag','? '+t('结果未知|Result unknown|結果不明')),' ',fb.msg)
   el.role='alert'
   return el
  }
  const el=h('div','error formErrorTop wrap',h('span','stateTag bad poolTag','✕ '+t('发送失败|Send failed|送信失敗')),' ',fb.msg)
  el.role='alert'
  return el
 }
 const syncFeedbackHost=()=>{
  if(!feedbackHostRef)return
  feedbackHostRef.replaceChildren(...(lastTestFeedback?[buildFeedbackNode(lastTestFeedback)]:[]))
 }
 const syncSendBtnState=()=>{
  if(!sendTestBtnRef)return
  sendTestBtnRef.disabled=testInFlight||testSyncing||!lastOwnValid||!lastConfigured
  sendTestBtnRef.textContent=testInFlight
   ?t('发送中…|Sending…|送信中…')
   :testSyncing
    ?t('正在核实记录…|Checking logs…|履歴を確認中…')
    :lastTestFeedback?.kind==='unknown'
     ?t('核实记录后重新发送|Resend after checking logs|履歴確認後に再送信')
     :t('发送测试邮件到本人邮箱|Send test email to my account|自分のメールへテスト送信')
 }

 const restoreSmtpFocus=(focusKey?:'send'|'refresh')=>{
  if(!focusKey||disposed||!statusHost.isConnected||document.querySelector('dialog[open]'))return
  const active=document.activeElement
  if(active&&active!==document.body&&active.isConnected&&!statusHost.contains(active))return
  const target=statusHost.querySelector<HTMLElement>(`[data-smtp-focus="${focusKey}"]:not(:disabled)`)
   ||statusHost.querySelector<HTMLElement>('[data-smtp-focus]:not(:disabled),button:not(:disabled)')
  if(target?.isConnected)target.focus({preventScroll:true})
 }

 const renderStatus=(st:Data,focusKey?:'send'|'refresh')=>{
  const configured=st.configured===true
  const enabled=st.enabled===true
  const fromMasked=String(st.fromMasked||'')
  const retainDays=Number(st.retentionDays||90)
  const selfRec=(st.selfRecipient&&typeof st.selfRecipient==='object'?st.selfRecipient:{}) as Data
  const ownEmail=String(selfRec.email||'')
  const ownValid=selfRec.valid===true
  const ownVerified=selfRec.verified===true
  const stats=(st.stats&&typeof st.stats==='object'?st.stats:{}) as Data

  const cfgTag=configured
   ?h('span','stateTag poolTag','● '+t('本地 SMTP 中继已配置|Local SMTP relay configured|ローカルSMTPリレー設定済み'))
   :h('span','stateTag bad poolTag','✕ '+t('未配置本地 SMTP 中继|Local SMTP relay not configured|ローカルSMTPリレー未設定'))
  const enTag=enabled
   ?h('span','stateTag poolTag','● '+t('邮件功能已启用|Email enabled|メール有効'))
   :h('span','stateTag warn poolTag','⊘ '+t('邮件功能未启用|Email disabled|メール無効'))

  const statsGrid=h('div','smtpStatsGrid',
   h('div','spaceMetricCard stack',h('small','muted',t('今日发送（中继受理 / 失败）|Today (relay accepted / failed)|本日（リレー受理／失敗）')),h('strong','',`${Number(stats.todaySent||0)} / ${Number(stats.todayFailed||0)}（${t('共|Total|計')} ${Number(stats.todayTotal||0)}）`)),
   h('div','spaceMetricCard stack',h('small','muted',t('本月发送（中继受理 / 失败）|This month (relay accepted / failed)|今月（リレー受理／失敗）')),h('strong','',`${Number(stats.monthSent||0)} / ${Number(stats.monthFailed||0)}（${t('共|Total|計')} ${Number(stats.monthTotal||0)}）`))
  )

  const dnsSum=h('summary','',t('发信域名建议（SPF / DKIM / DMARC，不自动外联探测）|Deliverability guidance (SPF / DKIM / DMARC; no auto DNS probing)|送信ドメイン推奨設定（SPF / DKIM / DMARC・自動DNS照会なし）'))
  const dnsDet=h('details','userDetails',
   dnsSum,
   hint('请由域名管理员在 DNS 中为发件域配置 SPF、DKIM 与 DMARC 记录，并确保上游 SMTP 中继启用 STARTTLS 或隐式 TLS（禁用明文传输）。系统不会在后台自动发起外部 DNS 探测。|Configure SPF, DKIM, and DMARC records in DNS for your sender domain and enforce STARTTLS or implicit TLS on your upstream SMTP relay (plaintext prohibited). The server never performs automatic external DNS probes.|送信元ドメインに SPF / DKIM / DMARC を設定し、上流SMTPリレーで STARTTLS または暗黙的TLSを強制してください（平文不可）。自動的な外部DNS照会は行いません。')
  )
  dnsDet.addEventListener('keydown',ev=>{
   if(ev.key==='Escape'&&dnsDet.open){ev.preventDefault();ev.stopPropagation();dnsDet.open=false;dnsSum.focus({preventScroll:true})}
  })
  const infoCard=card(
   row(title('通用 SMTP 渠道状态|Generic SMTP channel status|汎用SMTPチャネル状態'),cfgTag,enTag),
   hint('首版仅支持通用 SMTP（D68，不含第三方邮件服务商专用适配器）。SMTP 主机、端口、TLS 与认证凭据仅在服务器环境变量/本地中继侧配置，浏览器不读取也不提交密码或明文配置。当前构建仅允许拨号本机回环 SMTP 中继（127.0.0.1），严禁明文直连外部邮件服务器。|First release supports generic SMTP only (D68; no vendor-specific email adapters). Relay host, port, TLS, and credentials are managed solely on the server; the browser never reads or submits secrets. This build dials a local loopback SMTP relay (127.0.0.1) only and prohibits plaintext external relays.|初版は汎用SMTPのみ対応（D68・専用ベンダーアダプタなし）。接続先・TLS・認証情報はサーバー側のみで管理しブラウザへ送信しません。本ビルドはローカルループバックSMTPリレー（127.0.0.1）のみ接続します。'),
   row(
    h('small','muted',`${t(labels.channel)}：SMTP`),
    h('small','muted',`${t(labels.fromMasked)}：${fromMasked||t('未配置|Not configured|未設定')}`),
    h('small','muted',`${t(labels.mailLogDays)}：${retainDays} ${t('天|days|日')}`)
   ),
   statsGrid,
   dnsDet
  )

  lastOwnValid=ownValid
  lastConfigured=configured
  const feedbackHost=div()
  feedbackHostRef=feedbackHost
  syncFeedbackHost()
  const sendTestBtn=btn('发送测试邮件到本人邮箱|Send test email to my account|自分のメールへテスト送信',async()=>{
   if(disposed||testInFlight||testSyncing||!lastOwnValid||!lastConfigured)return
   const reqUid=String(state.user?.id||'')
   testInFlight=true
   lastTestFeedback=null
   writeSmtpTestGuard('inflight',reqUid)
   syncFeedbackHost()
   syncSendBtnState()
   try{
    const res=await post('/admin/smtp/test',{})
    if(res?.status==='sent'){
     writeSmtpTestGuard('accepted',reqUid)
     if(disposed)return
     const dur=typeof res.durationMs==='number'?` · ${res.durationMs} ms`:''
     const okMsg=`${t('本地 SMTP 中继已受理本次测试邮件|Local SMTP relay accepted the test email|ローカルSMTPリレーがテストメールを受理しました')}（${String(res.recipientMasked||'')} · SMTP${dur}）。${t('注意：这仅表示本机中继已完成接收，不代表收件箱已确认收到；请到本人邮箱核实实际收件并查看下方发送记录。|Note: this confirms local relay handoff only—not final inbox receipt. Check your mailbox and the send logs below to confirm delivery.|注：ローカルリレーによる受理のみを示し、受信箱への着信確認ではありません。ご自身のメールボックスと下の送信履歴をご確認ください。')}`
     lastTestFeedback={kind:'accepted',msg:okMsg}
     toast(t('本地 SMTP 中继已受理测试邮件，请查收本人邮箱确认实际收件|Local SMTP relay accepted the test email; check your inbox to confirm receipt|ローカルSMTPリレーがテストメールを受理しました。受信箱で着信を確認してください'))
    }else{
     writeSmtpTestGuard('unknown',reqUid)
     if(disposed)return
     const rawSt=typeof res?.status==='string'?res.status.trim():''
     const unkMsg=rawSt
      ?`${t('服务器返回状态「|Server returned status "|サーバー応答「')}${rawSt}${t('」，未确认本地 SMTP 中继已完成受理，不代表收件成功。请先核对下方刷新后的发送记录与本人邮箱，再决定是否重新发送。|", without confirmed local SMTP relay acceptance (not confirmed received). Check the refreshed send logs below and your inbox before resending.|」ではローカルSMTPリレーの受理を確認できません（着信確認ではありません）。下の送信履歴と受信箱を確認してから再送信をご判断ください。')}`
      :t('未收到服务器有效状态回执，无法确认本地 SMTP 中继是否已受理或失败。请先核对下方刷新后的发送记录与本人邮箱，再决定是否重新发送。|No valid status receipt returned; relay acceptance or failure cannot be confirmed. Check the refreshed send logs below and your inbox before resending.|有効な応答ステータスが返されなかったため、リレー受理または失敗を確認できません。下の送信履歴と受信箱を確認してから再送信をご判断ください。')
     lastTestFeedback={kind:'unknown',msg:unkMsg}
    }
   }catch(e){
    if(isUncertainResponse(e)){
     writeSmtpTestGuard('unknown',reqUid)
     if(disposed)return
     const unkMsg=t('未收到服务器完整响应，本次测试邮件结果未知（本地 SMTP 中继可能已受理，也可能投递失败）。正在刷新下方发送记录，请先核实记录与本人邮箱后再决定是否重新发送，避免重复发信。|Did not receive a complete server response; the test email result is unknown (the local SMTP relay may have accepted it, or delivery may have failed). Refreshing send logs below—check the logs and your inbox before resending to avoid duplicates.|サーバーから完全な応答を受信できなかったため、テストメールの結果は不明です（ローカルSMTPリレーが受理済みの場合も失敗の場合もあります）。下の送信履歴と受信箱を確認してから重複送信を避けて再試行してください。')
     lastTestFeedback={kind:'unknown',msg:unkMsg}
    }else{
     writeSmtpTestGuard('',reqUid)
     if(disposed)return
     const failMsg=e instanceof ApiError&&e.status===503
      ?`${t('测试邮件投递失败|Test email delivery failed|テストメールの送信に失敗しました')}：${message(e)}（${t('已刷新下方发送记录，请查看错误类别排查本地中继后重试。|Send logs refreshed below; inspect the error category and relay before retrying.|下の送信履歴を更新しました。エラー種別を確認してから再試行してください。')}）`
      :`${t('测试邮件请求失败（未投递）|Test email request failed (not delivered)|テストメール要求が失敗しました（未送信）')}：${message(e)}`
     lastTestFeedback={kind:'failed',msg:failMsg}
    }
   }finally{
    testInFlight=false
    if(!disposed){
     testSyncing=true
     syncFeedbackHost()
     syncSendBtnState()
     try{
      await Promise.allSettled([loadStatus(),loadLogs(false)])
     }finally{
      testSyncing=false
      if(!disposed){
       syncSendBtnState()
       restoreSmtpFocus('send')
      }
     }
    }
   }
  },'primary')
  sendTestBtn.dataset.smtpFocus='send'
  sendTestBtnRef=sendTestBtn
  syncSendBtnState()

  const testKids:Child[]=[
   title('发送测试邮件（仅限当前操作者本人）|Send test email (operator own email only)|テストメール送信（操作者本人のみ）'),
   hint('按基线安全要求（ADM-13.2 / OTP-01.1），测试邮件严格只能发送到当前登录超级管理员的账号邮箱，禁止填写他人邮箱。|Per security requirements (ADM-13.2 / OTP-01.1), test emails can only be sent to the currently signed-in super admin account email; third-party addresses are blocked.|セキュリティ要件（ADM-13.2 / OTP-01.1）により、テストメールはログイン中の最高管理者本人のメールアドレス宛のみ送信でき、第三者アドレスは指定できません。')
  ]
  if(ownValid){
   testKids.push(
    row(
     h('strong','wrap',`${t('本人收件邮箱（只读）|Your recipient email (read-only)|本人宛先メール（読み取り専用）')}：${ownEmail}`),
     ownVerified
      ?h('span','stateTag poolTag','✓ '+t('已验证|Verified|確認済み'))
      :h('span','stateTag warn poolTag','! '+t('账号登记邮箱（未验证）|Account email (unverified)|登録済み（未確認）'))
    )
   )
   if(!configured){
    testKids.push(h('p','error snapAlert wrap',t('服务器尚未配置有效的本地 SMTP 中继（DRIVE_SMTP 与 DRIVE_FROM），请先在服务器完成配置并重启后再发起测试。|Server has no valid local SMTP relay configured (DRIVE_SMTP and DRIVE_FROM). Configure on the server and restart before testing.|サーバーに有効なローカルSMTPリレー（DRIVE_SMTP・DRIVE_FROM）が未設定です。設定・再起動後にテストしてください。')))
   }
  }else{
   const missingAlert=h('p','error snapAlert wrap',t('当前超级管理员账号未设置合规邮箱，无法发送测试邮件。|Your super admin account has no valid email address configured, so test emails cannot be sent.|最高管理者アカウントに有効なメールアドレスが未設定のためテスト送信できません。'))
   missingAlert.setAttribute('role','alert')
   testKids.push(
    missingAlert,
    hint(enabled
     ?'可操作步骤：请先前往「个人设置 → 邮箱验证」绑定并验证本人邮箱，完成后刷新本页即可发送测试邮件。|Next step: open Settings → Email verification to bind and verify your own email address, then return here to send a test email.|手順：「個人設定 → メール確認」で本人のメールアドレスを登録・確認した後、この画面を再読み込みしてください。'
     :'可操作步骤：当前账号尚无登记邮箱且邮件功能未开启。系统禁止在测试框输入他人地址；请先在服务器配置中继并开启邮件后前往「个人设置」验证本人邮箱，或在初始化/超级管理员账号创建时为本人账号登记合规邮箱。|Next step: your account has no registered email and email is currently off. Entering arbitrary addresses here is prohibited; configure the server relay and enable email to verify your own address in Settings, or use a super admin account registered with a valid email.|手順：本アカウントにメール未登録かつメール機能が無効です。任意の宛先入力は禁止されています。リレー設定・有効化後に「個人設定」で本人メールを確認するか、有効メール付き最高管理者アカウントを使用してください。'),
    row(link('前往个人设置|Open personal settings|個人設定を開く','settings','outline'))
   )
  }
  const refreshStatusBtn=btn('刷新状态|Refresh status|状態を更新',()=>void loadStatus('refresh'),'outline')
  refreshStatusBtn.dataset.smtpFocus='refresh'
  testKids.push(feedbackHost,row(sendTestBtn,refreshStatusBtn))

  statusHost.replaceChildren(infoCard,card(...testKids))
  if(focusKey)queueMicrotask(()=>restoreSmtpFocus(focusKey))
 }

 const loadStatus=async(focusKey?:'send'|'refresh',fromRetry=false)=>{
  if(disposed)return
  const seq=++statusSeq
  statusCtrl?.abort()
  const ctrl=new AbortController()
  statusCtrl=ctrl
  try{
   const res=await api('/admin/settings/smtp','GET',undefined,ctrl.signal)
   if(disposed||ctrl.signal.aborted||seq!==statusSeq)return
   if(!res||typeof res!=='object'||!res.smtpStatus||typeof res.smtpStatus!=='object'||typeof res.smtpStatus.configured!=='boolean'||typeof res.smtpStatus.enabled!=='boolean'||!res.smtpStatus.selfRecipient||typeof res.smtpStatus.selfRecipient!=='object'||typeof res.smtpStatus.selfRecipient.valid!=='boolean'||!res.smtpStatus.stats||typeof res.smtpStatus.stats!=='object'){
    throw Error(t('SMTP 状态返回格式异常，请稍后重试。|Invalid SMTP status response. Please retry.|SMTP状態の応答形式が不正です。再試行してください。'))
   }
   const st=res.smtpStatus as Data
   renderStatus(st,focusKey)
  }catch(e){
   if(disposed||ctrl.signal.aborted||seq!==statusSeq)return
   sendTestBtnRef=null
   feedbackHostRef=null
   const errEl=h('div','error',message(e))
   errEl.setAttribute('role','alert')
   const retryBtn=btn('重试|Retry|再試行',()=>void loadStatus('refresh',true),'outline')
   statusHost.replaceChildren(card(...(lastTestFeedback?[buildFeedbackNode(lastTestFeedback)]:[]),errEl,retryBtn))
   if((focusKey||fromRetry)&&!document.querySelector('dialog[open]')){
    queueMicrotask(()=>{
     if(!disposed&&seq===statusSeq&&retryBtn.isConnected&&!document.querySelector('dialog[open]')&&(!document.activeElement||document.activeElement===document.body||!document.activeElement.isConnected||statusHost.contains(document.activeElement))){
      retryBtn.focus({preventScroll:true})
     }
    })
   }
  }finally{
   if(statusCtrl===ctrl)statusCtrl=null
  }
 }

 const moreBtn=btn('加载更多|Load more|さらに読み込む',()=>void loadLogs(true),'outline')
 moreBtn.hidden=true
 logsPager.append(moreBtn)

 const renderLogs=(restoreFocus=false,fromMore=false)=>{
  const activeEl=document.activeElement
  const hadFocusInLogs=logsTable.contains(activeEl)
  const focusFree=!activeEl||activeEl===document.body||!activeEl.isConnected
  const canFocus=restoreFocus&&(focusFree||hadFocusInLogs)
  const filterCount=Object.keys(activeFilters).length
  const filterSuffix=filterCount>0?` · ${t('已启用筛选|Active filters|絞り込み中')} ${filterCount}`:''
  logsSummary.textContent=t('已加载发送记录|Loaded send logs|読み込み済み送信履歴')+' · '+items.length+(hasMore?'+':'')+filterSuffix
  moreBtn.hidden=!hasMore
  moreBtn.disabled=loadingMore
  logsTable.replaceChildren(...(items.length?items.map(r=>{
   const stVal=String(r.status||'')
   const stTag=stVal==='sent'
    ?h('span','stateTag poolTag','✓ '+t('中继已受理|Relay accepted|リレー受理済み'))
    :stVal==='failed'
     ?h('span','stateTag bad poolTag','✕ '+statusName('failed'))
     :h('span','stateTag unknown poolTag','? '+t('未知|Unknown|不明'))
   const meta=h('div','row mailLogMeta',
    h('small','muted',`${t(labels.purpose)}：${statusName(String(r.purpose||''))}`),
    h('small','muted',`${t(labels.channel)}：${String(r.channel||'smtp').toUpperCase()}`),
    h('small','muted',`${t(labels.durationMs)}：${Number(r.durationMs||0)} ms`),
    r.actorName||r.actor?h('small','muted',`${t(labels.actor)}：${String(r.actorName||r.actor)}`):null,
    r.errorCode?h('span','error',`${t(labels.errorCode)}：${statusName(String(r.errorCode))}`):null
   )
   return card(
    row(h('strong','wrap',String(r.recipientMasked||'***')),stTag,h('span','end muted',date(String(r.createdAt||'')))),
    meta
   )
  }):[card(hint(filterCount>0?'当前筛选条件下暂无匹配的邮件发送记录。|No email send logs match the current filters.|現在の絞り込み条件に一致する送信履歴はありません。':empty))]))
  if(!document.querySelector('dialog[open]')){
   if(fromMore&&(focusFree||activeEl===moreBtn)){
    ;((!moreBtn.hidden&&!moreBtn.disabled?moreBtn:null)||resetLogsBtnRef||refreshLogsBtnRef)?.focus({preventScroll:true})
   }else if(hadFocusInLogs||canFocus){
    ;(resetLogsBtnRef||refreshLogsBtnRef)?.focus({preventScroll:true})
   }
  }
 }

 const loadLogs=async(append:boolean,fromRetry=false)=>{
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
   logsSummary.textContent=''
   logsTable.replaceChildren(h('div','loading',t('加载中…|Loading…|読み込み中…')))
  }
  try{
   const params:Record<string,string>={...activeFilters,limit:'50'}
   if(append)params.before=nextBefore
   const res=await api('/admin/smtp/logs'+query(params),'GET',undefined,ctrl.signal)
   if(disposed||ctrl.signal.aborted||seq!==reqSeq)return
   if(!res||typeof res!=='object'||!Array.isArray(res.items)){
    throw Error(t('邮件发送记录返回格式异常，请稍后重试。|Invalid email send logs response. Please retry.|メール送信履歴の応答形式が不正です。再試行してください。'))
   }
   const rows:Data[]=res.items
   items=append?[...items,...rows]:rows
   hasMore=res.hasMore===true
   nextBefore=hasMore?String(res.nextBefore||''):''
   loadingMore=false
   renderLogs(fromRetry,hadFocusOnMore)
  }catch(e){
   if(disposed||ctrl.signal.aborted||seq!==reqSeq)return
   loadingMore=false
   moreBtn.disabled=false
   if(!append){
    moreBtn.hidden=true
    const errEl=h('div','error',message(e))
    errEl.setAttribute('role','alert')
    const retryBtn=btn('重试|Retry|再試行',()=>void loadLogs(false,true),'outline')
    logsTable.replaceChildren(errEl,retryBtn)
    if(fromRetry&&!document.querySelector('dialog[open]')&&(!document.activeElement||document.activeElement===document.body||!document.activeElement.isConnected||logsTable.contains(document.activeElement))){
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

 const statusChoices:Data={'':'全部结果|All statuses|すべて',sent:'中继已受理|Relay accepted|リレー受理済み',failed:'失败|Failed|失敗'}
 const purposeChoices:Data={'':'全部用途|All purposes|すべて',test:'测试邮件|Test email|テストメール',login:'邮箱登录|Email sign-in|メールログイン',reset:'重设密码|Password reset|パスワード再設定',verify:'邮箱验证|Email verification|メール確認',invite:'邀请邮件|Invitation email|招待メール',security:'安全通知|Security notice|セキュリティ通知'}
 const filterForm=topErrorForm('查询|Search|検索',async v=>{
  if(v.from&&v.to&&v.from>=v.to)throw Error(t('结束时间须晚于开始时间|End must be after start|終了日時を確認してください'))
  const next:Record<string,string>={}
  if(v.status)next.status=String(v.status)
  if(v.purpose)next.purpose=String(v.purpose)
  for(const k of ['from','to'])if(v[k])next[k]=new Date(v[k]).toISOString()
  activeFilters=next
  nextBefore='';hasMore=false
  await loadLogs(false)
 },
  row(field(labels.result,select('status',statusChoices,'')),field(labels.purpose,select('purpose',purposeChoices,''))),
  row(field('起始时间|From|開始',input('from','datetime-local')),field('截止时间（不含）|Until (exclusive)|終了（含まない）',input('to','datetime-local')))
 )
 refreshLogsBtnRef=btn('刷新记录|Refresh logs|履歴を更新',()=>{nextBefore='';hasMore=false;void loadLogs(false)},'outline')
 resetLogsBtnRef=btn('清空筛选|Reset filters|条件をクリア',()=>{
  filterForm.reset()
  for(const el of filterForm.querySelectorAll<HTMLElement>('[aria-invalid="true"]'))el.removeAttribute('aria-invalid')
  const errEl=filterForm.querySelector<HTMLElement>('[role="alert"]')
  if(errEl)errEl.textContent=''
  activeFilters={}
  nextBefore='';hasMore=false
  void loadLogs(false)
  resetLogsBtnRef?.focus({preventScroll:true})
 },'outline')
 const logControls=row(refreshLogsBtnRef,resetLogsBtnRef)

 statusHost.replaceChildren(card(h('div','loading',t('加载中…|Loading…|読み込み中…'))))
 void loadStatus()
 void loadLogs(false).finally(()=>{
  if(!disposed&&!testInFlight&&testSyncing){
   testSyncing=false
   syncSendBtnState()
  }
 })

 return div(
  statusHost,
  card(
   title('邮件发送记录|Email send logs|メール送信履歴'),
   hint('仅记录脱敏邮箱、用途、渠道（SMTP）、真实结果与耗时；绝不保存完整邮箱、验证码、邮件正文或服务器凭据。记录默认保留 90 天，到期由后台定时任务自动清理（隐私政策页同步披露）。|Records masked recipient, purpose, channel (SMTP), real delivery status, and duration only—never full emails, verification codes, bodies, or credentials. Retained for 90 days and cleaned up by scheduled jobs (disclosed on the Privacy page).|マスク済み宛先・用途・チャネル・結果・所要時間のみ保存し、完全なアドレス・コード・本文・認証情報は記録しません。90日保持後に定期整理されます。'),
   filterForm,
   logControls,
   logsSummary
  ),
  logsTable,
  logsPager
 )
}

export const transfersLabel='远端传输|Remote transfers|リモート転送'
export function transfers(poolId='',opts?:{poolName?:string;signal?:AbortSignal}){
 const scopedPoolId=String(poolId||'').trim()
 const scopedPoolName=String(opts?.poolName||'').trim()
 const parentSignal=opts?.signal
 if(parentSignal?.aborted)return
 const scopeText=scopedPoolId
  ?`${t('当前范围：单存储池|Scope: single pool|対象範囲：単一プール')} · ${scopedPoolName&&scopedPoolName!==scopedPoolId?`${scopedPoolName} (${scopedPoolId})`:scopedPoolId}`
  :t('当前范围：全部存储池|Scope: all pools|対象範囲：すべてのストレージプール')
 const scopeNote=h('p','muted wrap',scopeText)
 const results=div(),summary=hint(''),filter=select('status',{'':'全部|All|すべて',queued:'等待传输|Queued|待機中',failed:'失败|Failed|失敗',done:'完成|Done|完了'})
 summary.setAttribute('role','status')
 summary.setAttribute('aria-live','polite')
 filter.setAttribute('aria-label',t('按传输状态筛选|Filter transfers by status|転送ステータスで絞り込み'))
 let reqSeq=0
 let reqCtrl:AbortController|null=null
 let closed=false
 const update=()=>{
  if(closed||parentSignal?.aborted)return
  const seq=++reqSeq
  reqCtrl?.abort()
  const ctrl=new AbortController()
  reqCtrl=ctrl
  const wantStatus=filter.value
  summary.textContent=''
  void load(results,async()=>{
   if(closed||parentSignal?.aborted||ctrl.signal.aborted||seq!==reqSeq)return []
   summary.textContent=''
   const res=await api('/admin/transfers'+query({poolId:scopedPoolId}),'GET',undefined,ctrl.signal)
   if(closed||parentSignal?.aborted||ctrl.signal.aborted||seq!==reqSeq)return []
   if(!res||typeof res!=='object'||!Array.isArray(res.items)){
    throw Error(t('传输记录返回格式异常，请稍后重试。|Invalid transfer list response. Please retry.|転送記録の応答形式が不正です。再試行してください。'))
   }
   const items:Data[]=res.items
   if(scopedPoolId&&items.some(x=>String(x?.poolId||'')!==scopedPoolId)){
    throw Error(t('返回的传输记录与所选存储池不匹配，请刷新后重试。|Returned transfers do not match the selected pool. Refresh and retry.|返された転送記録が選択中のプールと一致しません。更新して再試行してください。'))
   }
   const rows=items.filter(x=>!wantStatus||x.status===wantStatus)
   const over24=rows.filter(x=>x.failedOver24h===true).length
   summary.textContent=`${t('已加载传输记录|Loaded transfer records|読み込み済み転送記録')} · ${rows.length}`+(over24>0?` · ${t('失败状态超 24 小时（按最近失败更新）|Failed >24h (last failed update)|失敗状態24時間超（最終失敗更新基準）')} ${over24}`:'')
   return rows.length?rows.map(r=>card(
    r.failedOver24h===true?h('span','stateTag bad','! '+t('失败状态超 24 小时（按最近失败更新，待转存保留未删）|Failed >24h (since last failed update; staged data kept)|失敗状態24時間超（最終失敗更新基準・一時データ保持）')):null,
    facts(r)
   )):[hint(empty)]
  },ctrl.signal)
 }
 filter.onchange=update
 const d=modal(transfersLabel,scopeNote,hint('按最近更新显示最多 500 条。|Up to 500 latest updates.|最新500件を表示します。'),row(filter,btn('刷新|Refresh|更新',update,'outline')),summary,results)
 const onParentAbort=()=>{
  closed=true;reqSeq++;reqCtrl?.abort();reqCtrl=null
  if(d.open)d.close()
 }
 parentSignal?.addEventListener('abort',onParentAbort,{once:true})
 d.addEventListener('close',()=>{
  parentSignal?.removeEventListener('abort',onParentAbort)
  closed=true;reqSeq++;reqCtrl?.abort();reqCtrl=null
 },{once:true})
 d.append(row(btn(closeText,()=>d.close(),'end outline')))
 void update()
}
