// SPDX-License-Identifier: AGPL-3.0-only
import {api,query,type Data} from './api'
import {activeTimezone,btn,div,field,h,hint,imeEvent,input,message,row,select,size,t} from './ui'

export const scopeLabel='迁移范围|Migration scope|移行範囲'
const choices:Record<string,string>={
 all:'整池|Whole pool|プール全体',
 user:'文件所有者|File owner|ファイル所有者',
 group:'文件所有者所在的用户组|File owner’s group|ファイル所有者の所属グループ',
 before:'所有版本的创建日期早于|All versions created before|全バージョンの作成日が指定日より前',
 larger:'文件大小大于（字节）|File size greater than (bytes)|指定サイズを超えるファイル（バイト）'
}
const choose='请选择|Choose an option|選択してください'
export type MigrationScope={kind:string;value:string;timezone?:string}
export function scopeText(scope:Data|null|undefined){
 if(scope==null)return t(choices.all)
 const {kind,value,timezone,count}=scope
 if(!Object.hasOwn(choices,kind)||kind==='all'||!value)return t('范围待核对|Verify scope|範囲を要確認')
 let description:string
 if(kind==='before'){
  if(!timezone)return t('范围待核对|Verify scope|範囲を要確認')
  description=t('使用同一份内容的所有版本均创建于 %time 之前|All versions using the same content were created before %time|同じ内容を使用するすべてのバージョンが %time より前に作成されたもの').replace('%time',value+' 00:00 ('+timezone+')')
 }else if(kind==='larger'){
  description=t('文件大小大于 %n 字节|File size in bytes: greater than %n|ファイルサイズが %n バイトを超えるもの').replace('%n',value)
 }else{
  description=t(kind==='user'?'文件所有者 ID|File owner ID|ファイル所有者のID':'文件所有者所在的用户组 ID|File owner’s group ID|ファイル所有者の所属グループID')+'：'+value
 }
 return description+
  (typeof count==='number'?' · '+t('创建任务时匹配的内容：%n 份|Items matched when the job was created: %n|タスク作成時の対象：%n 件').replace('%n',String(count)):'')
}
export type MigrationPlan={bytesPerSecond:number;window?:{start:string;end:string;timezone:string}}
export const planLabel='迁移时段与限速|Migration schedule and speed limit|移行時間帯と速度制限'
const allDay='全天|All day|終日'
const unlimited='不限速|No speed limit|速度制限なし'
const overnight='次日|next day|翌日'
function planText(plan:Data){
 const w=plan.window
 const period=w?w.start+' – '+(w.end<w.start?t(overnight)+' ':'')+w.end+' ('+w.timezone+')':t(allDay)
 const rate=plan.bytesPerSecond
 return period+' · '+(rate===0?t(unlimited):rate%1024===0?(rate/1024)+' KiB/s':rate+' B/s')
}
export function migrationSummary(j:Data){
 const plan=j.migrationPlan
 const waiting=j.status==='queued'&&j.waitingForWindow===true
 return scopeText(j.migrationScope)+(plan?' · '+planText(plan):'')+
  (waiting?' · '+t('等待运行时段，届时自动继续|Waiting for the scheduled window. Resumes automatically.|実行時間帯になると自動的に再開します。'):'')
}
export function matchesPlan(j:Data,want:MigrationPlan|null){
 const p=j.migrationPlan
 if(!want)return p==null
 return p?.bytesPerSecond===want.bytesPerSecond&&(want.window?
  p.window?.start===want.window.start&&p.window?.end===want.window.end&&p.window?.timezone===want.window.timezone:p.window==null)
}

function migrationPlanPicker(zone:string,changed:()=>void){
 const period=select('period',{daily:'每天指定时段|Daily window|毎日指定した時間帯',all:allDay})
 const start=input('start','time','02:00'),end=input('end','time','07:00')
 const rate=input('rate','number','0')
 rate.step='1'
 rate.max=String(Math.floor(Number.MAX_SAFE_INTEGER/1024))
 const times=div(field('开始时间|Start time|開始時刻',start,true),field('结束时间|End time|終了時刻',end,true),
  hint(t('按 %zone 时区运行。结束早于开始表示跨午夜，结束时刻不再开始新分段。|Times are in %zone. An earlier end means the next day. No new segments start at the end time.|%zone 基準。終了が開始より早い場合は翌日です。終了時刻以降は新しい区間を開始しません。').replace('%zone',zone)))
 const controls=h('fieldset','stack card',h('legend','',t(planLabel)),field('运行时段|Run during|実行時間帯',period),times,
  field('复制速度上限（KiB/s）|Copy speed limit (KiB/s)|コピー速度の上限（KiB/s）',rate,true),
  hint('0 表示不限速。1 KiB = 1024 字节。限制本地分段复制的平均速度或上传至远端的速度，不含回读校验。|0 means unlimited. 1 KiB = 1024 bytes. Limits average local copy speed per segment or remote upload speed, excluding verification reads.|0 は無制限です。1 KiB = 1024 バイト。ローカルは区間ごとの平均コピー速度、リモートはアップロード速度を制限します。読み戻し検証は対象外です。'))
 const refresh=()=>{
  times.hidden=start.disabled=end.disabled=period.value==='all'
  end.setCustomValidity(!times.hidden&&start.value&&start.value===end.value?t('起止时间不能相同。如需全天运行，请选择全天。|Start and end must differ. Choose All day to run at any time.|開始と終了は別の時刻にしてください。常時実行する場合は終日を選んでください。'):'')
  changed()
 }
 period.onchange=refresh
 start.oninput=end.oninput=rate.oninput=refresh
 const valid=()=>rate.validity.valid&&Number.isSafeInteger(rate.valueAsNumber*1024)&&
  (period.value==='all'||(start.validity.valid&&end.validity.valid&&start.value!==end.value))
 const read=():MigrationPlan=>{
  const bytesPerSecond=rate.valueAsNumber*1024
  return period.value==='all'?{bytesPerSecond}:{bytesPerSecond,window:{start:start.value,end:end.value,timezone:zone}}
 }
 const summary=()=>valid()?planText(read()):t('请检查时段和限速|Check the schedule and speed limit|時間帯と速度制限を確認してください')
 return {controls,valid,read,summary}
}

export function matchesScope(j:Data,want:MigrationScope|null){
 const s=j.migrationScope
 return want===null?s==null:s?.kind===want.kind&&s.value===want.value&&s.timezone===want.timezone
}

export function migrationTraffic(estimate:Data|null,source:string,target:string,scope:MigrationScope|null){
 const unavailable=t('预计流量：副本或传输状态暂无法核实，无法估算。|Traffic estimate unavailable until replica and transfer states can be verified.|レプリカまたは転送状況を確認できないため、通信量を見積もれません。')
 if(!estimate||estimate.source!==source||estimate.target!==target||!matchesScope({migrationScope:estimate.scope},scope))return unavailable
 const {objects,writeBytes,reusableBytes}=estimate
 if(objects===0)return t('当前范围没有匹配内容，无法估算流量。|No matching content to estimate.|対象がないため通信量を見積もれません。')
 if(![objects,writeBytes,reusableBytes].every(n=>Number.isSafeInteger(n)&&n>=0)||!Number.isSafeInteger(2*writeBytes+reusableBytes))return unavailable
 const base=size(2*writeBytes)
 const total=reusableBytes?base+' – '+size(2*writeBytes+reusableBytes):base
 const traffic=t('预计目标池流量约 %total（新写入 %n，回读校验 %n）。|Estimated target traffic: %total (%n written and %n read back).|移行先の推定通信量は %total（新規書き込み %n、読み戻し %n）です。').replace('%total',total).replace(/%n/g,size(writeBytes))
 const reuse=reusableBytes?t('已有副本按可复用估算，缓存未命中时可能另读最多 %n。|Assumes existing replicas can be reused. Cache misses may add up to %n of reads.|既存レプリカは再利用を想定し、キャッシュにない場合は最大 %n の追加読み取りを含みます。').replace('%n',size(reusableBytes)):''
 return [traffic,reuse,t('按当前范围单次成功估算，不含源池读取、修复、重试和协议开销。|Assumes one successful pass over the current selection. Excludes source reads, repairs, retries and protocol overhead.|現在の範囲で一度で成功する場合の概算です。移行元の読み取り、修復、再試行、通信の付加情報は除きます。')].filter(Boolean).join(' ')
}

export function migrationETA(j:Data){
 if(j.kind!=='migrate'||j.status!=='queued'||j.waitingForWindow||!(j.remaining>0)||j.replicaCleanupWait||!['s3','sftp','node','smb','nfs'].includes(j.targetDriver))return ''
 const seconds=j.estimatedSeconds
 if(!Number.isSafeInteger(seconds)||seconds<=0)return t('当前数据不足，暂无法估算。|Not enough reliable data to estimate yet.|現時点では推定に必要な情報が不足しています。')
 const duration=seconds<60?t('%n 秒|%n s|%n 秒').replace('%n',String(seconds)):t('%n 分钟|%n min|%n 分').replace('%n',String(Math.ceil(seconds/60)))
 return t('约 %time。按本任务最近一次上传和回读校验的实测速率估算。不含任务排队、调度等待和暂停时间，也不含等待副本回收或重试的时间。|About %time at the measured rate of this job’s latest upload and readback verification. This excludes queueing and scheduling delays, pauses, and waits for replica cleanup or retries.|約 %time。このタスクの直近のアップロードと読み戻し検証の実測速度から算出しています。キューやスケジュールの待ち時間、一時停止時間、レプリカの回収や再試行の待ち時間は含みません。').replace('%time',duration)
}

export const endedWithSkips='已结束，含未迁移项|Finished with skipped items|処理終了（未移行の項目あり）'
export function migrationSkips(j:Data){
 if(j.kind!=='migrate'||!(j.skippedItems>0))return ''
 const reasons=[
  t('跳过（未迁移，重试不再处理）|Skipped (not migrated or retried)|スキップ（未移行、再試行の対象外）')+' '+j.skippedItems,
  t('已无版本使用：|No versions left using the content: |使用中のバージョンなし：')+j.skippedUnreferenced,
  t('版本创建时间不再符合条件：|Outside the selected date range: |バージョンの作成日時が対象外：')+j.skippedDateChanged
 ]
 return reasons.join(' · ')
}

let scopeHintSeq=0
export function migrationPicker(changed:()=>void){
 const kind=select('scopeKind',choices,'all')
 const zone=activeTimezone()||Intl.DateTimeFormat().resolvedOptions().timeZone
 const detail=div()
 const controls=h('fieldset','stack card',h('legend','',t(scopeLabel)),field('筛选条件|Filter by|絞り込み条件',kind,true),detail)
 const confirmed=input('confirmScope','checkbox')
 const confirmation=field('已核对来源、目标与迁移范围|I checked the source, target and scope|移行元・移行先・範囲を確認しました',confirmed,true)
 let value:HTMLInputElement|HTMLSelectElement|null=null
 let pending:AbortController|null=null
 const stop=()=>{pending?.abort();pending=null}
 const invalidate=()=>{confirmed.checked=false;changed()}
 const plan=migrationPlanPicker(zone,invalidate)
 controls.append(plan.controls)
 const read=():MigrationScope|null=>{
  if(kind.value==='all')return null
  const v=value?.value||''
  return kind.value==='before'?{kind:kind.value,value:v,timezone:zone}:{kind:kind.value,value:v}
 }
 const valid=()=>kind.value==='all'||Boolean(value?.value&&value.validity.valid&&!pending)
 const summary=()=>{
  const selected=value instanceof HTMLSelectElement&&value.value?value.selectedOptions[0]?.text:''
  return t(scopeLabel)+'：'+(valid()?(selected?t(choices[kind.value])+'：'+selected:scopeText(read())):t(choose))
 }
 kind.onchange=()=>{
  stop()
  value=null
  detail.replaceChildren()
  const k=kind.value
  if(k!=='all')detail.append(hint('创建任务时确定迁移范围。只迁移符合条件、仍有文件版本使用且仅属于一位用户的内容。多个版本共用的内容只迁一次，已无版本使用的内容会跳过。任务结束不代表源池已清空。|The selection is fixed when the job is created. Only matching content with a single owner and at least one file version is included. Content shared by versions moves once. Content no longer used by any version is skipped. The source pool may still contain data when the job ends.|タスク作成時に条件を満たし、所有者が1人で、少なくとも1つのファイルバージョンが使用するデータが対象です。複数のバージョンで共用するデータは1回だけ移行し、どのバージョンも使用しなくなったデータはスキップします。終了後も移行元プールにデータが残ることがあります。'))
  if(k==='larger'||k==='before'){
   const v=input('scopeValue',k==='before'?'date':'text')
   const rule=hint('')
   rule.id='migration-scope-rule-'+(++scopeHintSeq)
   v.setAttribute('aria-describedby',rule.id)
   if(k==='larger'){
    v.inputMode='numeric'
    v.pattern='0|[1-9][0-9]{0,18}'
    v.oninput=()=>{
     const tooLarge=v.value.length>19||(v.value.length===19&&v.value>'9223372036854775807')
     v.setCustomValidity(tooLarge?t('字节数过大|Byte count too large|バイト数が大きすぎます'):'')
     invalidate()
    }
    rule.textContent=t('请输入 0 或正整数字节数，不要在数字前补 0。按每份内容的大小筛选，等于此值的不迁移。|Enter zero or a positive whole number of bytes without leading zeros. Each item is checked separately. Items of exactly this size are excluded.|バイト単位で 0 以上の整数を入力してください。先頭に余分な 0 を付けないでください。データごとにサイズを判定し、指定値と同じものは除外します。')
   }else{
    v.min='0001-01-01';v.max='9999-12-31'
    v.oninput=invalidate
    rule.textContent=t('按 %zone 时区计算。使用同一份内容的所有版本（含历史版本和回收站中的版本）都须创建于所选日期的 00:00 之前。还原等操作产生的新版本若不符合条件，将跳过该内容。|Time zone: %zone. All versions using the same content, including past versions and those in the trash, must have been created before 00:00 on the selected date. If a new or restored version falls outside this range, the content is skipped.|タイムゾーン：%zone。同じ内容を使用するすべてのバージョン（履歴・ゴミ箱を含む）が指定日の 0 時より前に作成されている必要があります。復元などで条件を満たさないバージョンができた場合、その内容はスキップします。').replace('%zone',zone)
   }
   value=v
   detail.append(rule,field(choices[k],v,true))
  }else if(k==='user'||k==='group'){
   const users=k==='user',key=input('scopeSearch','search')
   key.maxLength=100
   const picker=select('scopeValue',{'':choose})
   value=picker
   picker.onchange=invalidate
   const status=h('p','muted wrap')
   status.setAttribute('role','status')
   let page=1
   const clear=()=>{
    stop()
    picker.replaceChildren(new Option(t(choose),''))
    prev.disabled=next.disabled=true
    status.textContent=''
    invalidate()
   }
   const load=async(n:number)=>{
    clear()
    const ctrl=new AbortController()
    pending=ctrl
    status.textContent=t('正在加载…|Loading…|読み込み中…')
    try{
     const response=await api(users?'/admin/users'+query({q:key.value.trim(),page:String(n),limit:'50'}):'/admin/groups','GET',undefined,ctrl.signal)
     if(ctrl.signal.aborted)return
     if(!Array.isArray(response.items))throw Error(t('列表格式异常|Invalid list|一覧の形式が不正です'))
     for(const item of response.items){
      if(typeof item?.id!=='string'||!item.id)continue
      const name=users?'@'+item.username:item.name
      picker.add(new Option(name+' · ID: '+item.id,item.id))
     }
     page=n
     prev.disabled=n===1;next.disabled=!response.hasMore
     const pageLabel=users?t('页码|Page|ページ')+' '+page+' · ':''
     status.textContent=picker.options.length>1?pageLabel+t('可选数量|Available choices|選択肢の数')+' '+(picker.options.length-1):t('没有匹配项|No matches|一致する項目がありません')
    }catch(e){
     if(!ctrl.signal.aborted)status.textContent=message(e)
    }finally{
     if(pending===ctrl){pending=null;changed()}
    }
   }
   const prev=btn('上一页|Previous|前へ',()=>void load(page-1),'outline')
   const next=btn('下一页|Next|次へ',()=>void load(page+1),'outline')
   const search=btn(users?'查找用户|Find users|ユーザーを検索':'重新加载组|Reload groups|グループを再読込',()=>void load(1),'outline')
   key.oninput=clear
   key.onkeydown=e=>{
    if(e.key==='Enter'&&!imeEvent(e)){
     e.preventDefault()
     void load(1)
    }
   }
   if(users)detail.append(field('用户名、显示名或邮箱|Username, display name or email|ユーザー名・表示名・メール',key))
   detail.append(row(search,users&&prev,users&&next),status,field(choices[k],picker,true))
   void load(1)
  }
  invalidate()
 }
 return {controls,confirmation,confirmed,valid,summary,read,stop,plan,
  lock:(locked:boolean)=>{controls.disabled=locked;confirmed.disabled=locked}}
}
