// SPDX-License-Identifier: AGPL-3.0-only
import {ApiError, post, response, type Data} from './api'
import {btn, card, div, h, hint, input, message, row, size, t, title, toast, type Child} from './ui'

export const PROFILE_TARGET='target_2c8g_low_iops'
export const PROFILE_CONSERVATIVE='conservative_fallback'

export interface HardwarePanelOptions{
 mode:'setup'|'admin'
 canControl:boolean
 initialData?:Data
 headers?:()=>Record<string,string>
 selectedProfile?:string
 benchSkipped?:boolean
 signal?:AbortSignal
 onStateChange?:(view:Data,sel:{profileId:string; benchSkipped:boolean})=>void
 onApplyProfile?:(profileId:string,restoreDefaults:boolean)=>Promise<void>
}

export function hardwareProfileName(pid:string){
 if(pid===PROFILE_TARGET)return t('2 核 8G · SSD 80G + HDD 5T（低 IOPS）|2 vCPU 8 GB · SSD 80 GB + HDD 5 TB (Low IOPS)|2コア 8GB・SSD 80GB + HDD 5TB（低IOPS）')
 return t('保守默认值（HDD 85 IOPS · 并发流 4）|Conservative defaults (HDD 85 IOPS · 4 streams)|保守的デフォルト（HDD 85 IOPS・4ストリーム）')
}

function mediaLabel(media:string,reason?:string){
 if(media==='ssd')return t('SSD（非旋转介质）|SSD (non-rotational)|SSD（非回転媒体）')
 if(media==='hdd')return t('HDD（旋转介质）|HDD (rotational)|HDD（回転媒体）')
 const why=reason==='virtual_or_overlay_fs'
  ?t('虚拟/叠层文件系统无法判断|virtual/overlay FS unverifiable|仮想・オーバーレイFSのため判定不可')
  :reason==='mixed_backing_devices'
   ?t('底层设备介质混合|mixed backing devices|複数媒体混在')
   :reason==='unconfigured'
    ?t('未配置|unconfigured|未設定')
    :t('容器或 sysfs 不可判断|container/sysfs unverifiable|コンテナ/sysfsのため判定不可')
 return t('未知|Unknown|不明')+'（'+why+'）'
}

function targetReasonText(target:string,reason:string){
 switch(reason){
  case 'fast_dir_unset':
   return t('未配置 FAST_DIR 环境变量。程序绝不将 DRIVE_STATE 冒充为快盘，也不会猜测路径；如需测速快盘，请在部署环境显式挂载独立的 0700 FAST_DIR 目录。|FAST_DIR is not set. The server never impersonates DRIVE_STATE as FAST_DIR or guesses paths; mount an explicit isolated 0700 FAST_DIR to benchmark fast storage.|FAST_DIR が未設定です。DRIVE_STATE を快盤として流用したりパスを推測したりはしません。計測するには独立した 0700 の FAST_DIR を明示設定してください。')
  case 'overlap_state':
   return t('FAST_DIR 与 DRIVE_STATE 重叠或包含，已拒绝写入基准测试文件以保护主密钥与状态目录。|FAST_DIR overlaps DRIVE_STATE; benchmark refused to protect master.key and state files.|FAST_DIR が DRIVE_STATE と重複しているため、マスターキー保護のため計測を拒否しました。')
  case 'overlap_bulk':
   return t('FAST_DIR 与 BULK_DIR 目录重叠，请改为独立子目录或取消重叠配置。|FAST_DIR overlaps BULK_DIR; configure a distinct directory.|FAST_DIR が BULK_DIR と重複しています。独立ディレクトリを指定してください。')
  case 'overlap_backup':
   return t('FAST_DIR 与 DRIVE_BACKUP 重叠，请改为独立目录。|FAST_DIR overlaps DRIVE_BACKUP; configure a distinct directory.|FAST_DIR が DRIVE_BACKUP と重複しています。別ディレクトリを指定してください。')
  case 'permissions':
   return t('目录权限过宽（须 0700 且属主与运行用户一致），已拒绝执行基准测试。|Directory permissions are too broad (must be 0700 owned by service user); benchmark refused.|ディレクトリ権限が広すぎます（0700必須）。計測を拒否しました。')
  case 'low_space':
   return t('可用或可写空间不足（须至少保留 512 MiB 且在 10% 预留之外仍有可写余量），已跳过写盘测速。|Insufficient free/writable space (requires ≥512 MiB free above the 10% reserve); disk benchmark skipped.|空き・書込可能容量が不足（512 MiB以上かつ10%予約外が必要）のため計測をスキップします。')
  case 'mount_lost':
   return t('默认存储池挂载设备在运行期发生变化，已禁止在该目录执行基准写盘。请恢复原挂载后重新检查环境。|The default pool mount device changed at runtime; benchmark writes are blocked. Restore the original mount and re-run the environment check.|既定プールのマウントデバイスが実行中に変化したため計測書き込みを遮断しました。元のマウントを復旧して環境を再チェックしてください。')
  case 'sentinel_mismatch':
   return t('默认存储池 .drive 哨兵异常或非活跃，已禁止在该目录执行基准写盘。|Default pool .drive sentinel failed or pool is not active; benchmark writes blocked.|既定プールの .drive マーカー異常または非アクティブのため計測書き込みを遮断しました。')
  case 'invalid_path':
  case 'not_dir':
  case 'unreadable':
  case 'stat_failed':
   return t((target==='fast'?'FAST_DIR':'BULK_DIR')+' 不是有效的可读目录或无法读取文件系统信息，已拒绝测速。|'+(target==='fast'?'FAST_DIR':'BULK_DIR')+' is not a valid readable directory; benchmark refused.|'+(target==='fast'?'FAST_DIR':'BULK_DIR')+' が有効なディレクトリではないため計測できません。')
  default:
   return ''
 }
}

function stageLabel(stage:string){
 switch(stage){
  case 'prepare':return t('准备 64 MiB 受控临时文件…|Preparing bounded 64 MiB scratch file…|64 MiB一時ファイルを準備中…')
  case 'rand4k':return t('4 KiB 随机读写（约 20 秒）…|4 KiB random read/write (~20s)…|4 KiBランダム読み書き（約20秒）…')
  case 'seq1m':return t('1 MiB 顺序读写（约 20 秒）…|1 MiB sequential read/write (~20s)…|1 MiBシーケンシャル読み書き（約20秒）…')
  case 'seq4m':return t('4 MiB 顺序读写（约 20 秒）…|4 MiB sequential read/write (~20s)…|4 MiBシーケンシャル読み書き（約20秒）…')
  case 'cleanup':return t('正在清理 .bench/ 专用临时文件…|Cleaning up .bench/ scratch file…|.bench/ 一時ファイルを削除中…')
  default:return ''
 }
}

function recommendReasonText(reason:string){
 switch(reason){
  case 'benchmark_matched_target_tier':
   return t('已按实测基准与主机规格推荐目标服务器档位（更高 IOPS 自定义档位待 X-08 目标机实测后另行定稿）。|Recommended from completed benchmark and host specs (higher custom IOPS tiers await X-08 verification).|ベンチマーク実測とホスト仕様に基づき推奨しています（上位IOPS上限はX-08実測後に確定）。')
  case 'benchmark_timeout':
   return t('基准测试超过 180 秒上限，按 INS-04 规则自动回退保守默认值（HDD 85 IOPS、并发流 4），安装后可在 A11 重测。|Benchmark exceeded the 180s timeout; fell back to conservative defaults per INS-04 (HDD 85 IOPS, 4 streams). Re-test anytime in A11.|180秒タイムアウトのため INS-04 に従い保守的デフォルト（85 IOPS・4ストリーム）へフォールバックしました。')
  case 'benchmark_failed':
   return t('基准测试执行失败，已清理临时文件并按 INS-04 回退保守默认值（HDD 85 IOPS、并发流 4），安装后可在 A11 重测。|Benchmark failed; scratch files cleaned and conservative defaults recommended per INS-04 (HDD 85 IOPS, 4 streams).|計測に失敗したため一時ファイルを削除し保守的デフォルトを推奨します（A11で再計測可能）。')
  case 'benchmark_cancelled':
   return t('基准测试已取消并清理临时文件，回退保守默认值（HDD 85 IOPS、并发流 4）；您仍可重新测速或手动选档。|Benchmark cancelled and scratch files cleaned; conservative defaults recommended. You may re-run or select a profile manually.|計測を中止して一時ファイルを削除しました。保守的デフォルトを推奨します（再計測または手動選択可）。')
  case 'detected_target_spec_unbenchmarked':
   return t('已跳过基准测试，当前仅根据检测到的 CPU、内存与介质信息推荐对应档位；安装后可在「性能与硬件（A11）」随时补测。|Benchmark skipped; recommended from detected CPU, memory, and media only. Run a benchmark later in Hardware (A11).|ベンチマークをスキップしたため検出値のみから推奨しています。管理画面（A11）で後から計測できます。')
  case 'below_target_host_spec':
   return t('检测到主机 CPU 或内存低于目标 2 核 8G 规格，建议使用保守默认值（并发流 4）。|Detected CPU or memory is below the 2 vCPU / 8 GB target spec; conservative defaults (4 streams) recommended.|CPUまたはメモリが目標仕様（2コア8GB）未満のため保守的デフォルトを推奨します。')
  default:
   return t('当前未执行磁盘基准或存储介质不可判断，默认推荐保守默认值（HDD 85 IOPS、并发流 4），不以未测状态冒充已测。|No benchmark run yet or disk media is unverifiable; conservative defaults (HDD 85 IOPS, 4 streams) recommended until measured.|未計測またはディスク媒体が判定不可のため、実測前は保守的デフォルト（85 IOPS・4ストリーム）を推奨します。')
 }
}

function sourceLabel(src:string){
 switch(src){
  case 'benchmark':return t('依据实测基准|Based on benchmark|ベンチマーク実測')
  case 'detected_skip':return t('跳过基准（按检测选档）|Skipped benchmark (detection only)|スキップ（検出値のみ）')
  case 'skipped_conservative':return t('跳过基准（保守默认）|Skipped benchmark (conservative)|スキップ（保守的デフォルト）')
  default:return t('保守默认值回退|Conservative fallback|保守的フォールバック')
 }
}

export function hardwarePanel(opts:HardwarePanelOptions){
 const host=div()
 const contentHost=div()
 const srLive=h('span','srOnly')
 srLive.setAttribute('role','status')
 srLive.setAttribute('aria-live','polite')
 srLive.setAttribute('aria-atomic','true')
 host.append(srLive,contentHost)
 let view:Data=opts.initialData&&typeof opts.initialData==='object'?opts.initialData:{}
 let selectedId=opts.selectedProfile||''
 let userPicked=!!opts.selectedProfile
 let skipped=!!opts.benchSkipped
 let pollTimer=0
 let pollSeq=0
 let pollCtrl:AbortController|null=null
 let announceSeq=0
 let benchGen=0
 let lastBenchStatus=String(view.benchmark?.status||'idle')
 let lastRenderSig=''
 let renderSeq=0
 let actionError=''
 let lastAnnouncedBenchErr=''
 let lastAnnouncedActionErr=''
 let disposed=false

 const clearPoll=()=>{if(pollTimer){clearTimeout(pollTimer);pollTimer=0}}
 const abortPoll=()=>{if(pollCtrl){pollCtrl.abort();pollCtrl=null}}
 const announce=(msg:string)=>{
  if(!msg||disposed||!host.isConnected)return
  const seq=++announceSeq
  srLive.textContent=''
  window.setTimeout(()=>{if(!disposed&&seq===announceSeq&&host.isConnected)srLive.textContent=msg},50)
 }
 const restoreControlFocus=(preferred:string[],sinceRender?:number)=>{
  if(disposed||!host.isConnected||document.querySelector('dialog[open]'))return
  if(sinceRender!==undefined&&renderSeq===sinceRender)return
  const active=document.activeElement
  if(active&&active!==document.body&&active.isConnected)return
  for(const key of preferred){
   const el=contentHost.querySelector<HTMLElement>(`[data-hw-focus="${key}"]`)
   if(el&&!(el as HTMLButtonElement).disabled){el.focus({preventScroll:true});return}
  }
 }
 opts.signal?.addEventListener('abort',()=>{disposed=true;pollSeq++;announceSeq++;clearPoll();abortPoll()})

 const effectiveProfile=()=>{
  if(selectedId===PROFILE_TARGET||selectedId===PROFILE_CONSERVATIVE)return selectedId
  const appliedId=String(view.applied?.profileId||'')
  if(opts.mode==='admin'&&(appliedId===PROFILE_TARGET||appliedId===PROFILE_CONSERVATIVE))return appliedId
  const recId=String(view.recommended?.profileId||PROFILE_CONSERVATIVE)
  return recId===PROFILE_TARGET?PROFILE_TARGET:PROFILE_CONSERVATIVE
 }
 const explicitProfile=()=>{
  return userPicked&&(selectedId===PROFILE_TARGET||selectedId===PROFILE_CONSERVATIVE)?selectedId:''
 }

 const notify=()=>{
  opts.onStateChange?.(view,{profileId:explicitProfile(),benchSkipped:skipped})
 }

 const pollOnce=async(manual=false)=>{
  if(disposed||!host.isConnected)return
  const beforeRender=renderSeq
  if(manual)actionError=''
  clearPoll()
  abortPoll()
  const mySeq=++pollSeq
  const ctrl=new AbortController()
  pollCtrl=ctrl
  try{
   const fresh=opts.mode==='setup'
    ?await (await response('/setup/benchmark','GET',undefined,opts.headers?opts.headers():{},ctrl.signal)).json()
    :await (await response('/admin/hardware','GET',undefined,{},ctrl.signal)).json()
   if(disposed||!host.isConnected||ctrl.signal.aborted||mySeq!==pollSeq)return
   const prevSt=lastBenchStatus
   benchGen++
   view=fresh
   actionError=''
   const st=String(view.benchmark?.status||'idle')
   lastBenchStatus=st
   if(st==='completed'||st==='failed'||st==='cancelled'){
    if(st==='completed')skipped=false
    if(!userPicked)selectedId=''
    notify()
   }
   render(manual)
   if(prevSt==='running'&&st!==prevSt){
    if(st==='completed')announce(t('磁盘基准测试已完成。|Disk benchmark completed.|ディスクベンチマークが完了しました。'))
    else if(st==='failed'&&!view.benchmark?.error)announce(t('磁盘基准测试失败，已回退保守默认值。|Disk benchmark failed; conservative defaults restored.|ディスクベンチマークに失敗しました（保守的デフォルトへ回退）。'))
    else if(st==='cancelled')announce(t('磁盘基准测试已取消并清理临时文件。|Disk benchmark cancelled and temporary files cleaned up.|ディスクベンチマークを中止し一時ファイルを削除しました。'))
   }else if(manual){
    toast(t('硬件检测状态已刷新|Hardware detection refreshed|ハードウェア検出状態を更新しました'))
   }
  }catch(e){
   if(disposed||ctrl.signal.aborted||mySeq!==pollSeq)return
   if(!manual&&e instanceof ApiError&&e.status===403){clearPoll();return}
   if(manual){
    actionError=t('刷新检测失败：|Failed to refresh detection: |検出の更新に失敗しました：')+message(e)
    render(true)
    restoreControlFocus(['refresh','cancel','start'],beforeRender)
   }else{
    schedulePoll()
   }
  }finally{
   if(pollCtrl===ctrl)pollCtrl=null
  }
 }

 const schedulePoll=()=>{
  clearPoll()
  if(disposed||!host.isConnected)return
  if(String(view.benchmark?.status||'')!=='running')return
  pollTimer=window.setTimeout(()=>{
   pollTimer=0
   void pollOnce(false)
  },2000)
 }

 const startBench=async()=>{
  const beforeRender=renderSeq
  skipped=false
  selectedId=''
  userPicked=false
  actionError=''
  benchGen++
  clearPoll()
  abortPoll()
  const mySeq=++pollSeq
  try{
   const res=opts.mode==='setup'
    ?await (await response('/setup/benchmark','POST',{token:opts.headers?opts.headers()['X-Setup-Token']||'' :''},opts.headers?opts.headers():{},opts.signal)).json()
    :await post('/admin/hardware/benchmark')
   if(disposed||!host.isConnected||mySeq!==pollSeq)return
   benchGen++
   view={...view,benchmark:res.benchmark,targets:res.targets||view.targets,recommended:res.recommended||view.recommended}
   lastBenchStatus=String(view.benchmark?.status||'idle')
   notify()
   render(true)
   announce(t('磁盘基准测试已开始。|Disk benchmark started.|ディスクベンチマークを開始しました。'))
   restoreControlFocus(['cancel','start'],beforeRender)
  }catch(e){
   if(disposed||mySeq!==pollSeq)return
   if(e instanceof ApiError&&e.status===409){
    await pollOnce(false)
    toast(t('已有磁盘基准测试正在执行，已同步当前进度（同时仅允许运行一个测速任务）。|A disk benchmark is already running; synced current progress (only one run allowed at a time).|ディスクベンチマークが既に実行中のため進捗を同期しました（同時実行は1件のみ）。'))
    restoreControlFocus(['cancel','start'],beforeRender)
    return
   }
   if(e instanceof ApiError&&e.code==='reauth')throw e
   actionError=t('无法启动磁盘基准测试：|Could not start disk benchmark: |ディスクベンチマークを開始できませんでした：')+message(e)
   render(true)
   restoreControlFocus(['start','refresh'],beforeRender)
  }
 }

 const cancelBench=async()=>{
  const beforeRender=renderSeq
  actionError=''
  benchGen++
  clearPoll()
  abortPoll()
  const mySeq=++pollSeq
  try{
   const res=opts.mode==='setup'
    ?await (await response('/setup/benchmark','DELETE',undefined,opts.headers?opts.headers():{},opts.signal)).json()
    :await (await response('/admin/hardware/benchmark','DELETE',undefined,{},opts.signal)).json()
   if(disposed||!host.isConnected||mySeq!==pollSeq)return
   benchGen++
   view={...view,benchmark:res.benchmark}
   lastBenchStatus=String(view.benchmark?.status||'cancelled')
   selectedId=''
   userPicked=false
   notify()
   await pollOnce(false)
   restoreControlFocus(['start','refresh'],beforeRender)
  }catch(e){
   if(disposed||mySeq!==pollSeq)return
   if(e instanceof ApiError&&e.code==='reauth')throw e
   actionError=t('无法取消磁盘基准测试：|Could not cancel disk benchmark: |ディスクベンチマークを中止できませんでした：')+message(e)
   render(true)
   restoreControlFocus(['cancel','start','refresh'],beforeRender)
  }
 }

 const render=(force=false)=>{
  clearPoll()
  const renderSig=JSON.stringify([view,selectedId,skipped,opts.canControl,actionError])
  if(!force&&renderSig===lastRenderSig&&contentHost.childElementCount>0){
   schedulePoll()
   return
  }
  lastRenderSig=renderSig
  const activeEl=document.activeElement instanceof HTMLElement?document.activeElement:null
  const focusKey=activeEl&&contentHost.contains(activeEl)?activeEl.dataset.hwFocus||'':''
  const canRestoreFocus=Boolean(focusKey)&&!document.querySelector('dialog[open]')
  const det=(view.detection&&typeof view.detection==='object'?view.detection:{}) as Data
  const targets:Data[]=Array.isArray(view.targets)?view.targets:[]
  const bench=(view.benchmark&&typeof view.benchmark==='object'?view.benchmark:{status:'idle',results:[]}) as Data
  const rec=(view.recommended&&typeof view.recommended==='object'?view.recommended:{profileId:PROFILE_CONSERVATIVE,reason:'unbenchmarked_or_unknown_media'}) as Data
  const applied=(view.applied&&typeof view.applied==='object'?view.applied:null) as Data|null
  const benchStatus=String(bench.status||'idle')
  const results:Data[]=Array.isArray(bench.results)?bench.results:[]
  const hasRunnable=targets.some(x=>x.ready===true)
  const memSource=String(det.memorySource||'unknown')
  const memText=typeof det.memoryTotal==='number'&&det.memoryTotal>0
   ?size(det.memoryTotal)+(memSource==='cgroup'?' ('+t('容器配额|container limit|コンテナ上限')+')':memSource==='proc_meminfo'?' (/proc/meminfo)':'')
   :t('未知（无法读取内存信息）|Unknown (memory info unavailable)|不明（メモリ情報取得不可）')

  // 1. Hardware & target mapping card
  const targetRows=targets.map(item=>{
   const id=String(item.target||'')
   const name=id==='fast'
    ?t('FAST_DIR（可选独立测速目录）|FAST_DIR (optional benchmark scratch)|FAST_DIR（任意ベンチマーク用領域）')
    :t('BULK_DIR/default（默认用户文件与派生物目录）|BULK_DIR/default (default user files & derivatives)|BULK_DIR/default（既定ファイル・派生物領域）')
   let badgeCls='stateTag',badgeText='✓ '+t('已核验可测速|Verified for benchmark|計測可能')
   if(!item.configured){badgeCls='stateTag unknown';badgeText='? '+t('未配置|Unconfigured|未設定')}
   else if(!item.ready){badgeCls='stateTag bad';badgeText='! '+t('不可测速|Unavailable|計測不可')}
   const infoParts:string[]=[]
   if(item.fsType)infoParts.push('FS: '+String(item.fsType))
   if(typeof item.free==='number')infoParts.push(t('剩余|Free|空き')+': '+size(item.free))
   if(typeof item.writable==='number')infoParts.push(t('可写|Writable|書込可能')+': '+size(item.writable))
   if(item.configured)infoParts.push(t('介质|Media|媒体')+': '+mediaLabel(String(item.media||'unknown'),String(item.mediaReason||'')))
   if(id==='fast'&&item.configured&&item.sameFsAsBulk===true)infoParts.push(t('与 BULK_DIR/default 同一文件系统（未跨文件系统分离）|Same FS as BULK_DIR/default (not separated)|BULK_DIR/default と同一FS（未分離）'))
   else if(id==='fast'&&item.configured&&item.sameFsAsBulk===false)infoParts.push(t('与 BULK_DIR/default 不同文件系统（物理独立盘须在宿主机核实）|Distinct FS from BULK_DIR/default (verify physical disk on host)|BULK_DIR/default と別FS（物理ディスク独立性はホストで確認）'))
   else if(id==='fast'&&item.configured)infoParts.push(t('无法确认 FAST_DIR 与 BULK_DIR/default 是否位于同一文件系统|Could not determine whether FAST_DIR and BULK_DIR/default share a filesystem|FAST_DIR と BULK_DIR/default が同じファイルシステム上にあるか確認できません'))
   const reasonText=item.reason?targetReasonText(id,String(item.reason)):''
   return h('li','envCheckItem stack '+(item.ready?'pass':item.configured?'warn':'unknown'),
    h('div','row envCheckHead',h('strong','wrap',name),h('div','envCheckBadges',h('span',badgeCls,badgeText))),
    infoParts.length?h('small','muted wrap',infoParts.join(' · ')):null,
    reasonText?h('p','wrap',reasonText):null
   )
  })

  const detCard=card(
   title('硬件检测与存储位置映射|Hardware detection & storage mapping|ハードウェア検出と保存先の対応'),
   h('div','row poolFacts',
    hint('CPU：'+(typeof det.cpu==='number'?String(det.cpu)+' '+t('核|cores|コア'):t('未知|Unknown|不明'))),
    hint(t('内存|Memory|メモリ')+'：'+memText),
    det.os||det.arch?hint(String(det.os||'')+'/'+String(det.arch||'')):null
   ),
   targetRows.length?h('ul','envCheckList',...targetRows):hint('尚未获取目录映射信息。|Directory mapping not loaded yet.|ディレクトリ情報が未取得です。'),
   hint('位置与核验边界：程序状态与主密钥位于 DRIVE_STATE、数据库位于部署配置的独立卷；用户文件与预览派生物默认写入 BULK_DIR/default。FAST_DIR 仅作可选磁盘测速临时目录（未配置不影响程序使用 SSD 状态盘）。“已核验可测速”仅表示目录可写且哨兵匹配，不能证明宿主机已挂载独立物理硬盘，介质不可识别时如实显示「未知」。|Placement & verification boundary: program state/master key stay in DRIVE_STATE and the database in its configured volume; user files and preview derivatives go to BULK_DIR/default. FAST_DIR is only an optional benchmark scratch directory (leaving it unset does not affect normal operation). "Verified for benchmark" confirms writability and sentinel match only—it does not prove separate physical SSD/HDD disks are mounted; unverifiable media is shown as Unknown.|配置と検証範囲：状態・マスターキーは DRIVE_STATE、DBは個別ボリューム、ユーザーファイルと派生物は BULK_DIR/default に保存されます。FAST_DIR は任意の計測用一時領域であり未設定でも通常稼働に影響しません。「計測可能」は書き込み可否とマーカー一致のみを示し、物理SSD/HDDの分離マウントは証明しません（判別不可の媒体は「不明」表示）。')
  )

  // 2. Optional ~60s disk benchmark card
  let bBadgeCls='stateTag unknown',bBadgeTxt='? '+t('未测速|Not run|未実行')
  if(benchStatus==='running'){bBadgeCls='stateTag warn';bBadgeTxt='↻ '+t('测速进行中…|Running…|計測中…')}
  else if(benchStatus==='completed'){bBadgeCls='stateTag';bBadgeTxt='✓ '+t('已完成测速|Completed|完了')}
  else if(benchStatus==='failed'){bBadgeCls='stateTag bad';bBadgeTxt='✕ '+t('测速失败（已回退保守默认）|Failed (conservative fallback)|失敗（保守的フォールバック）')}
  else if(benchStatus==='cancelled'){bBadgeCls='stateTag warn';bBadgeTxt='⊘ '+t('已取消（已清理临时文件）|Cancelled (cleaned up)|中止済み（一時ファイル削除済み）')}
  else if(skipped){bBadgeCls='stateTag warn';bBadgeTxt='⊘ '+t('已跳过测速|Benchmark skipped|計測スキップ')}

  const scratchMiB=String(bench.scratchFileMiB||bench.scratchLimitMiB||64)
  const costNote=hint(t('可选测速开销说明：每个已核验目录耗时约 '+String(bench.targetSeconds||60)+' 秒（4 KiB 随机读写 + 1 MiB / 4 MiB 顺序读写，全局最长 '+String(bench.timeoutSeconds||180)+' 秒超时自动停止）。单盘临时文件占位固定上限 '+scratchMiB+' MiB（仅写入各自 .bench/run-*.tmp），但并非累计写入上限：三个 10 秒写阶段会在该 '+scratchMiB+' MiB 文件内反复覆盖读写、无固定累计写入字节上限，实际累计写入量随磁盘吞吐变化并计入 SSD 写入寿命与 IO 额度。完成、取消或失败时仅删除本次临时文件，绝不触碰用户数据，也不删除运行前已存在的 .bench 目录或其他文件。普通自检、刷新或恢复断点绝不自动触发写盘。|Optional benchmark cost: ~'+String(bench.targetSeconds||60)+'s per verified directory (4 KiB random + 1 MiB & 4 MiB sequential read/write; hard '+String(bench.timeoutSeconds||180)+'s timeout). The on-disk scratch file footprint is capped at '+scratchMiB+' MiB (.bench/run-*.tmp), which is NOT a cumulative write limit: the three 10s write phases overwrite that '+scratchMiB+' MiB file repeatedly with no fixed cumulative byte cap, so total bytes written scale with disk throughput and count toward SSD TBW / IO budgets. Only this run\'s scratch file is deleted on finish/cancel/error; user data and any pre-existing .bench directory or files are untouched. Ordinary checks, refresh, or checkpoint resume never auto-write.|任意のベンチマーク負荷：対象ごとに約'+String(bench.targetSeconds||60)+'秒（4 KiBランダム・1/4 MiBシーケンシャル、最長'+String(bench.timeoutSeconds||180)+'秒）。一時ファイルのディスク占有上限は'+scratchMiB+' MiB（.bench/run-*.tmp）ですが累計書き込み上限ではありません。各10秒の書込フェーズでこの'+scratchMiB+' MiBファイルを繰り返し上書きするため累計書込量はディスク性能に応じて増えSSD寿命・IO枠を消費します。終了・中止・失敗時は今回の一時ファイルのみ削除し、ユーザーデータや既存の.benchディレクトリ・他ファイルは削除しません。通常チェックや再読込では自動実行しません。'))

  const resultEls=results.map(r=>{
   const name=String(r.target)==='fast'?'FAST_DIR':'BULK_DIR'
   const st=String(r.status||'')
   const parts:string[]=[]
   if(st==='running'&&r.stage)parts.push(stageLabel(String(r.stage)))
   else if(st==='completed'){
    parts.push('4 KiB '+t('随机|Rand|ランダム')+': '+t('写|W|書')+' '+String(r.rand4kWriteIops)+' / '+t('读|R|読')+' '+String(r.rand4kReadIops)+' IOPS')
    parts.push('1 MiB '+t('顺序|Seq|連続')+': '+t('写|W|書')+' '+String(r.seq1mWriteMBs)+' / '+t('读|R|読')+' '+String(r.seq1mReadMBs)+' MB/s')
    parts.push('4 MiB '+t('顺序|Seq|連続')+': '+t('写|W|書')+' '+String(r.seq4mWriteMBs)+' / '+t('读|R|読')+' '+String(r.seq4mReadMBs)+' MB/s')
    if(typeof r.durationMs==='number'&&r.durationMs>0)parts.push((r.durationMs/1000).toFixed(1)+'s')
    if(r.cleanupOk===true)parts.push('✓ '+t('.bench/ 临时文件已清理|.bench/ cleaned|.bench/ 削除済み'))
   }else if(st==='skipped'){
    parts.push(t('已跳过|Skipped|スキップ')+(r.reason?' · '+targetReasonText(String(r.target||''),String(r.reason)):''))
   }else if(st==='failed'||st==='cancelled'){
    parts.push((st==='cancelled'?t('已取消|Cancelled|中止'):t('失败|Failed|失敗'))+(r.cleanupOk===true?' · ✓ '+t('临时文件已清理|Cleaned up|削除済み'):''))
   }else{
    parts.push(t('排队等待测速…|Waiting…|待機中…'))
   }
   return h('li','envCheckItem stack '+(st==='completed'?'pass':st==='failed'?'fail':st==='running'||st==='cancelled'?'warn':'unknown'),
    h('div','row envCheckHead',h('strong','',name),h('small','muted',mediaLabel(String(r.media||'unknown'),String(r.mediaReason||'')))),
    h('p','wrap',parts.join(' · '))
   )
  })

  const benchActions:Child[]=[]
  if(opts.canControl){
   if(benchStatus==='running'){
    const cancelBtn=btn('取消测速|Cancel benchmark|計測を中止',cancelBench,'danger')
    cancelBtn.dataset.hwFocus='cancel'
    benchActions.push(cancelBtn)
   }else{
    const startBtn=btn(
     benchStatus==='completed'||benchStatus==='failed'||benchStatus==='cancelled'
      ?'重新运行磁盘基准（约 60 秒/盘）|Re-run disk benchmark (~60s/dir)|ディスク計測を再実行（約60秒/対象）'
      :'开始磁盘基准测试（约 60 秒/盘）|Start disk benchmark (~60s/dir)|ディスク計測を開始（約60秒/対象）',
     startBench,'outline')
    startBtn.disabled=!hasRunnable
    startBtn.dataset.hwFocus='start'
    benchActions.push(startBtn)
    if(opts.mode==='setup'&&benchStatus!=='completed'){
     const skipBtn=btn(
      skipped?'✓ 已跳过基准测试（按检测/保守默认）|✓ Benchmark skipped|✓ 計測をスキップ済み':'跳过基准测试|Skip benchmark|計測をスキップ',
      ()=>{
       const beforeRender=renderSeq
       skipped=true
       notify()
       render(true)
       restoreControlFocus(['skip','start'],beforeRender)
      },skipped?'primary':'outline')
     skipBtn.dataset.hwFocus='skip'
     benchActions.push(skipBtn)
    }
   }
   if(opts.mode==='admin'&&benchStatus!=='running'){
    const refreshDetectBtn=btn('刷新检测|Refresh detection|検出を更新',async()=>{
     const beforeRender=renderSeq
     await pollOnce(true)
     restoreControlFocus(['refresh','cancel','start'],beforeRender)
    },'outline')
    refreshDetectBtn.dataset.hwFocus='refresh'
    benchActions.push(refreshDetectBtn)
   }
  }

  const benchErrText=bench.error&&benchStatus!=='completed'?String(bench.error):''
  const benchErrEl=benchErrText?h('p','error snapAlert wrap',benchErrText):null
  if(benchErrEl){
   if(benchErrText!==lastAnnouncedBenchErr){
    lastAnnouncedBenchErr=benchErrText
    benchErrEl.setAttribute('role','alert')
   }
  }else{
   lastAnnouncedBenchErr=''
  }
  const actionErrEl=actionError?h('p','error snapAlert wrap',actionError):null
  if(actionErrEl){
   if(actionError!==lastAnnouncedActionErr){
    lastAnnouncedActionErr=actionError
    actionErrEl.setAttribute('role','alert')
   }
  }else{
   lastAnnouncedActionErr=''
  }
  const benchCard=card(
   row(title('可选磁盘基准测试|Optional disk benchmark|任意のディスクベンチマーク'),h('div','envCheckBadges',h('span',bBadgeCls,bBadgeTxt))),
   costNote,
   benchErrEl,
   actionErrEl,
   resultEls.length?h('ul','envCheckList',...resultEls):null,
   benchActions.length?h('div','row envActions',...benchActions):null
  )

  // 3. Hardware profile selection card
  const chosen=effectiveProfile()
  const recId=String(rec.profileId||PROFILE_CONSERVATIVE)
  const radioName='hw_profile_'+opts.mode
  const profileChoices=[PROFILE_TARGET,PROFILE_CONSERVATIVE].map(pid=>{
   const radio=input(radioName,'radio',pid)
   radio.dataset.hwFocus='profile:'+pid
   radio.checked=chosen===pid
   radio.disabled=!opts.canControl
   radio.onchange=()=>{
    if(!radio.checked)return
    selectedId=pid
    userPicked=true
    notify()
    render(true)
   }
   const isRec=recId===pid
   const summary=pid===PROFILE_TARGET
    ?t('已接入运行时默认值：后台转存并行 1（performance.workers）· 小文件打包阈值 4 MiB（storage.packMiB）· 完整视频转码关闭（media.transcode）。档案参考值（当前仅记录、尚未接入运行时限速）：HDD 85 IOPS · 大文件并发流 8。|Runtime-adopted defaults: 1 transfer worker (performance.workers) · 4 MiB small-file pack (storage.packMiB) · full transcoding off (media.transcode). Profile reference only (recorded, not yet runtime-throttled): HDD 85 IOPS · 8 concurrent streams.|ランタイム適用既定値：転送並列 1（performance.workers）・小ファイル梱包 4 MiB（storage.packMiB）・フル変換オフ（media.transcode）。記録のみの参照値（未限速）：HDD 85 IOPS・並列ストリーム 8。')
    :t('已接入运行时默认值：后台转存并行 1（performance.workers）· 小文件打包阈值 4 MiB（storage.packMiB）· 完整视频转码关闭（media.transcode）。档案参考值（INS-04 异常/未测保守回退，当前仅记录、尚未接入运行时限速）：HDD 85 IOPS · 大文件并发流 4。|Runtime-adopted defaults: 1 transfer worker (performance.workers) · 4 MiB small-file pack (storage.packMiB) · full transcoding off (media.transcode). Profile reference only (INS-04 conservative fallback; recorded, not yet runtime-throttled): HDD 85 IOPS · 4 concurrent streams.|ランタイム適用既定値：転送並列 1（performance.workers）・小ファイル梱包 4 MiB（storage.packMiB）・フル変換オフ（media.transcode）。記録のみの参照値（INS-04 保守回退・未限速）：HDD 85 IOPS・並列ストリーム 4。')
   return card(
    row(
     h('label','check',h('strong','wrap',hardwareProfileName(pid)),radio),
     isRec?h('span','stateTag','★ '+t('推荐|Recommended|推奨')):null
    ),
    hint(summary)
   )
  })
  const group=div(...profileChoices)
  group.setAttribute('role','radiogroup')
  group.setAttribute('aria-label',t('硬件档案选择|Hardware profile selection|ハードウェアプロファイル選択'))

  const rt=(view.runtimeEffect&&typeof view.runtimeEffect==='object'?view.runtimeEffect:null) as Data|null
  const enf=(rt?.enforced&&typeof rt.enforced==='object'?rt.enforced:null) as Data|null
  const appliedBox=applied
   ?h('p','envNotice wrap',
    t('已保存硬件档案记录（仅档案记录，不等于已启用 IOPS/流数限速）：|Saved hardware profile record (saved metadata only; does not imply active IOPS/stream throttling): |保存済みプロファイル記録（保存のみで IOPS・ストリーム限速有効化を意味しません）：')
    +hardwareProfileName(String(applied.profileId||PROFILE_CONSERVATIVE))
    +' · '+sourceLabel(String(applied.source||''))
    +' · '+t('档案参考值|Profile reference|参照値')+': HDD '+String(applied.hddIopsBudget??85)+' IOPS / '
    +t('并发流|Streams|ストリーム')+' '+String(applied.maxConcurrentStreams??4))
   :null
  const runtimeBox=enf
   ?h('p','envNotice wrap',
    t('当前运行时实际采用配置：后台转存并行 |Currently enforced runtime settings: transfer workers |現在のランタイム適用設定：転送並列 ')
    +String(enf.workers??1)
    +'（performance.workers）· '
    +t('小文件打包阈值 |small-file pack threshold |小ファイル梱包閾値 ')
    +String(enf.smallFilePackMiB??4)+' MiB（storage.packMiB）· '
    +t('完整视频转码 |full video transcoding |フル動画変換 ')
    +t(enf.transcode===true?'开启|Enabled|有効':'关闭|Off|オフ')
    +'（media.transcode）。'
    +t('尚未接入运行时限速：HDD IOPS 令牌桶预算与大文件并发流排队调度当前未启用（仅随档案记录保存，更高自定义 IOPS 档位待 X-08 实测定稿）。|Not yet runtime-enforced: in-app HDD IOPS token-bucket throttling and large-file concurrent-stream queueing are not active in this build (recorded in profile metadata only; higher custom IOPS tiers await X-08 verification).|未適用の限速項目：アプリ内 HDD IOPS 制限および大ファイル並列ストリーム制限は現行ビルドでは未接続です（プロファイル参照値として保存のみ・上位IOPSは X-08 実測待ち）。'))
   :null

  const adminProfileActions:Child[]=[]
  if(opts.mode==='admin'&&opts.canControl&&opts.onApplyProfile){
   const applyBtn=btn('保存所选硬件档案|Save selected profile|選択プロファイルを保存',async()=>{
    const beforeRender=renderSeq
    await opts.onApplyProfile!(effectiveProfile(),false)
    toast(t('硬件档案记录已保存并记入设置历史（已保留当前手动调整的运行时设置）。|Hardware profile record saved to settings history (existing custom runtime settings preserved).|プロファイル記録を保存しました（手動調整済みのランタイム設定は維持）。'))
    if(!disposed&&host.isConnected){await pollOnce(false);restoreControlFocus(['apply','restore'],beforeRender)}
   },'primary')
   applyBtn.dataset.hwFocus='apply'
   const restoreBtn=btn('恢复档案默认值|Restore profile defaults|プロファイル既定値に戻す',async()=>{
    const beforeRender=renderSeq
    await opts.onApplyProfile!(effectiveProfile(),true)
    toast(t('已恢复已接入运行时项（转存并行 1、小文件打包 4 MiB、完整转码关闭）并记入设置历史。|Restored runtime-adopted defaults (workers=1, packMiB=4, transcode=off) and recorded in settings history.|ランタイム適用項目（並列1・梱包4 MiB・フル変換オフ）を復元し履歴に記録しました。'))
    if(!disposed&&host.isConnected){await pollOnce(false);restoreControlFocus(['restore','apply'],beforeRender)}
   },'outline')
   restoreBtn.dataset.hwFocus='restore'
   adminProfileActions.push(applyBtn,restoreBtn)
  }

  const profCard=card(
   title('硬件档案选档（推荐 / 已保存 / 运行时采用）|Hardware profile (recommended / saved / runtime-adopted)|ハードウェアプロファイル（推奨・保存済み・適用状況）'),
   h('p','envNotice wrap',t('系统推荐（仅推荐，不自动改写设置）：|System recommendation (advisory only; never auto-overwrites settings): |システム推奨（推奨のみで設定は自動変更しません）：')+hardwareProfileName(recId)+' — '+recommendReasonText(String(rec.reason||''))),
   appliedBox,
   runtimeBox,
   group,
   adminProfileActions.length?h('div','row envActions',...adminProfileActions):null
  )

  const optNonNegInt=(n:unknown):number|null=>typeof n==='number'&&Number.isSafeInteger(n)&&n>=0?n:null
  const unknownText='未知|Unknown|不明'
  const fmtDec=(b:number)=>{
   if(!Number.isSafeInteger(b)||b<0)return t(unknownText)
   const u=['B','KB','MB','GB','TB']
   let v=b,i=0
   while(v>=1000&&i<u.length-1){v/=1000;i++}
   return `${i===0?Math.round(v):Number(v.toFixed(2))} ${u[i]}`
  }
  const fmtDecOpt=(b:number|null)=>b===null?t(unknownText):fmtDec(b)
  const fmtBinOpt=(b:number|null)=>b===null?t(unknownText):size(b)
  const fmtFilesOpt=(n:number|null)=>n===null?t(unknownText):`${n} ${t('个文件|files|件')}`
  const cacheTitle='默认存储池衍生缓存与临时目录占用|Default pool derivative & temp cache usage|既定プールの派生・一時キャッシュ使用量'
  const cacheScopeHint='全部预览派生物与转换临时文件均位于默认存储池（BULK_DIR/default/derivatives/；按分盘部署约定应挂载于数据盘，实际物理介质请以宿主机挂载为准），不计入用户配额；各分类超过 90% 时仅淘汰本类最久未访问闲置文件至 ≤90%（上限请在「媒体与预览」调整）。|All preview derivatives and temp work files stay in the default pool (BULK_DIR/default/derivatives/, intended for the data volume by split-disk deployment convention; verify physical disk media on the host), separate from user quotas. Each category evicts only its own oldest idle files down to ≤90% when exceeding 90% (adjust caps in Media & Preview).|すべてのプレビュー派生物と一時ファイルは既定プール（BULK_DIR/default/derivatives/、分離構成の規約上はデータ用ディスクへマウント・実媒体はホストで確認）に配置されユーザー容量とは別枠です。各種別が90%超の際は当該種別の最古未使用項目のみ90%以下へ回収します（上限は「メディアとプレビュー」で変更）。'
  let cacheCard:HTMLElement|null=null
  if(opts.mode==='admin'){
   const rawCu=view.cacheUsage
   if(rawCu===undefined||rawCu===null){
    const note=h('p','envNotice wrap',t('当前未能获取默认存储池衍生缓存与临时目录占用统计（可能因存储目录不可读或暂未返回），不会按 0 显示；请稍后刷新检测核实。|Default pool derivative and temp cache usage is currently unavailable (the directory may be unreadable or omitted) and is not shown as 0. Refresh detection later to verify.|既定プールの派生・一時キャッシュ使用量は現在取得できません（0 とは表示しません）。後ほど検出を更新して確認してください。'))
    note.setAttribute('role','status')
    cacheCard=card(
     row(title(cacheTitle),h('span','stateTag unknown poolTag',t('暂不可用|Unavailable|取得不可'))),
     hint(cacheScopeHint),
     note
    )
   }else if(typeof rawCu!=='object'||Array.isArray(rawCu)){
    const note=h('p','envNotice wrap',t('默认存储池缓存占用统计返回格式异常，已如实标示为不可用（不会按 0 显示）；请稍后刷新检测核实。|Cache usage response format is invalid and is shown as unavailable (never treated as 0). Refresh detection later to verify.|キャッシュ使用量の応答形式が不正なため取得不可として表示しています（0 とはみなしません）。後ほど検出を更新して確認してください。'))
    note.setAttribute('role','status')
    cacheCard=card(
     row(title(cacheTitle),h('span','stateTag unknown poolTag',t('统计异常|Stats invalid|統計異常'))),
     hint(cacheScopeHint),
     note
    )
   }else{
    const cu=rawCu as Data
    const totalBytes=optNonNegInt(cu.totalBytes)
    const budget=optNonNegInt(cu.budget)
    const totalFiles=optNonNegInt(cu.totalFiles)
    const rawBuckets=cu.buckets&&typeof cu.buckets==='object'&&!Array.isArray(cu.buckets)?cu.buckets as Data:null
    const hasBuckets=Boolean(rawBuckets&&Object.keys(rawBuckets).length>0)
    let hasMissingStats=totalBytes===null||budget===null||totalFiles===null||!hasBuckets
    const bucketRows=hasBuckets?([
     ['thumbnail','缩略图（.jpg，默认 30 GB）|Thumbnails (.jpg, default 30 GB)|サムネイル（.jpg・既定 30 GB）'],
     ['office','文档预览（.pdf，默认 30 GB）|Document preview (.pdf, default 30 GB)|文書プレビュー（.pdf・既定 30 GB）'],
     ['hls','HLS 与音视频播放（.m3u8/.ts/.mp4/.m4a，默认 100 GB）|HLS & media playback (.m3u8/.ts/.mp4/.m4a, default 100 GB)|HLS・動画再生（.m3u8/.ts/.mp4/.m4a・既定 100 GB）'],
     ['tmp','处理临时目录 tmp/（tmp-*/.src-*，默认 50 GB）|Temp workspace tmp/ (tmp-*/.src-*, default 50 GB)|処理一時領域 tmp/（tmp-*/.src-*・既定 50 GB）']
    ] as Array<[string,string]>).map(([k,lbl])=>{
     const rawB=rawBuckets![k]
     const b=rawB&&typeof rawB==='object'&&!Array.isArray(rawB)?rawB as Data:null
     const usedB=b?optNonNegInt(b.bytes):null
     const limB=b?optNonNegInt(b.limit):null
     const trigB=b&&k!=='tmp'?optNonNegInt(b.triggerBytes):null
     const inUsePresent=Boolean(b&&k!=='tmp'&&b.inUseBytes!==undefined)
     const inUseB=inUsePresent?optNonNegInt(b!.inUseBytes):null
     const entries=b&&k==='tmp'?optNonNegInt(b.entries):null
     const bucketMissing=!b||usedB===null||limB===null||(k==='tmp'?entries===null:(trigB===null||(inUsePresent&&inUseB===null)))
     if(bucketMissing)hasMissingStats=true
     let pBar:HTMLProgressElement|null=null
     if(usedB!==null&&limB!==null){
      pBar=h('progress')
      pBar.max=limB>0?limB:1
      pBar.value=limB>0?Math.min(usedB,limB):(usedB>0?1:0)
      pBar.setAttribute('aria-label',t(lbl))
      pBar.setAttribute('aria-valuetext',`${fmtDec(usedB)} / ${fmtDec(limB)}`)
     }
     const stateBadge=b?.overLimit===true
      ?h('span','stateTag bad poolTag',t('已超上限|Over limit|上限超過'))
      :b?.overTrigger===true&&k!=='tmp'
       ?h('span','stateTag warn poolTag',t('超过 90%|Above 90%|90%超'))
       :null
     const missBadge=bucketMissing
      ?h('span','stateTag unknown poolTag',t('统计暂不可用|Stats unavailable|統計取得不可'))
      :null
     const subText=k==='tmp'
      ?(entries===null
       ?`${t('临时项|Temp entries|一時項目')}：${t(unknownText)}（${t('不参与自动淘汰|never auto-evicted|自動回収対象外')}）`
       :`${entries} ${t('个临时项（不参与自动淘汰）|temp entries (never auto-evicted)|一時項目（自動回収対象外）')}`)
      :`${t('90% 触发线|90% trigger|90%しきい値')}：${fmtDecOpt(trigB)}${inUseB!==null&&inUseB>0?` · ${t('活跃受保护|Active protected|使用中保護')}：${size(inUseB)}`:(inUsePresent&&inUseB===null?` · ${t('活跃受保护|Active protected|使用中保護')}：${t(unknownText)}`:'')}`
     return h('div','stack',
      row(h('strong','wrap',t(lbl)),stateBadge,missBadge,h('span','end muted',`${fmtDecOpt(usedB)} / ${fmtDecOpt(limB)}`)),
      pBar,
      h('small','muted',subText)
     )
    }):[]
    const missingNote=hasMissingStats?(()=>{
     const p=h('p','envNotice wrap',t('部分预览缓存占用统计字段缺失或格式异常，已如实显示为「未知」（不会按 0 或 0% 处理）；请稍后刷新检测核实。|Some preview cache usage fields are missing or invalid and are shown as Unknown (never treated as 0 or 0%). Refresh detection later to verify.|一部のプレビューキャッシュ統計が欠落または不正なため「不明」と表示しています（0 や 0% とはみなしません）。後ほど検出を更新して確認してください。'))
     p.setAttribute('role','status')
     return p
    })():null
    const topBadge=(totalBytes===null||budget===null||totalFiles===null||!hasBuckets)
     ?h('span','stateTag unknown poolTag',t('统计暂不可用|Stats unavailable|統計取得不可'))
     :null
    cacheCard=card(
     row(
      title(cacheTitle),
      topBadge,
      h('span','end muted',`${fmtBinOpt(totalBytes)} / ${fmtBinOpt(budget)}（${fmtFilesOpt(totalFiles)}）`)
     ),
     hint(cacheScopeHint),
     missingNote,
     ...bucketRows
    )
   }
  }

  renderSeq++
  contentHost.replaceChildren(detCard,benchCard,profCard,...(cacheCard?[cacheCard]:[]))
  if(canRestoreFocus){
   let target=contentHost.querySelector<HTMLElement>(`[data-hw-focus="${focusKey}"]:not(:disabled)`)
   if(!target&&focusKey==='cancel')target=contentHost.querySelector<HTMLElement>('[data-hw-focus="start"]:not(:disabled),[data-hw-focus="refresh"]:not(:disabled)')
   if(!target&&focusKey==='start')target=contentHost.querySelector<HTMLElement>('[data-hw-focus="cancel"]:not(:disabled),[data-hw-focus="refresh"]:not(:disabled)')
   if(!target)target=contentHost.querySelector<HTMLElement>('[data-hw-focus]:not(:disabled)')
   if(target&&target.isConnected)target.focus({preventScroll:true})
  }
  schedulePoll()
 }

 render(true)
 return {
  el:host,
  update:(nextView:Data,nextSel?:{profileId?:string; benchSkipped?:boolean},updateOpts?:{preserveBenchmark?:boolean})=>{
   const fresh=nextView&&typeof nextView==='object'?nextView:{}
   if(updateOpts?.preserveBenchmark){
    view={
     ...fresh,
     ...(view.benchmark!==undefined?{benchmark:view.benchmark}:{}),
     ...(view.recommended!==undefined?{recommended:view.recommended}:{}),
     ...(Array.isArray(view.targets)&&view.targets.length?{targets:view.targets}:{})
    }
    if(nextSel?.profileId!==undefined){selectedId=nextSel.profileId;userPicked=!!nextSel.profileId}
    if(nextSel?.benchSkipped!==undefined)skipped=nextSel.benchSkipped
    render(true)
    return
   }
   pollSeq++
   actionError=''
   clearPoll()
   abortPoll()
   view=fresh
   lastBenchStatus=String(view.benchmark?.status||'idle')
   if(nextSel?.profileId!==undefined){selectedId=nextSel.profileId;userPicked=!!nextSel.profileId}
   if(nextSel?.benchSkipped!==undefined)skipped=nextSel.benchSkipped
   render(true)
  },
  selected:()=>({profileId:explicitProfile(),benchSkipped:skipped}),
  benchGen:()=>benchGen,
  isRunning:()=>String(view.benchmark?.status||'')==='running',
  destroy:()=>{disposed=true;pollSeq++;announceSeq++;clearPoll();abortPoll()}
 }
}
