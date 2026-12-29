// SPDX-License-Identifier: AGPL-3.0-only
import type {Data} from './api'
import {lang,t} from './ui'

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
