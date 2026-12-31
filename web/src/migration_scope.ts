// SPDX-License-Identifier: AGPL-3.0-only
import {api,query,type Data} from './api'
import {activeTimezone,btn,div,field,h,hint,imeEvent,input,message,row,select,size,t} from './ui'

export const scopeLabel='迁移范围|Migration scope|移行範囲'
const choices:Record<string,string>={
 all:'整池|Whole pool|プール全体',
 user:'文件所有者|File owner|ファイル所有者',
 group:'所有者所属组|Owner group|所有者のグループ',
 before:'所有版本均早于|All versions before|すべての版が次の日付より前',
 larger:'内容大小大于（字节）|Object size greater than (bytes)|次のサイズを超える内容（バイト）'
}
const choose='请选择|Choose an option|選択してください'
export type MigrationScope={kind:string;value:string;timezone?:string}
export function scopeText(scope:Data|null|undefined){
 if(scope==null)return t(choices.all)
 const {kind,value,timezone,count}=scope
 if(!Object.hasOwn(choices,kind)||kind==='all'||!value)return t('范围待核对|Verify scope|範囲を要確認')
 return t(choices[kind])+'：'+value+(timezone?' 00:00 '+timezone:'')+
  (typeof count==='number'?' · '+t('入队对象数|Objects queued|登録件数')+' '+count:'')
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
 if(j.kind!=='migrate'||j.status!=='queued'||!(j.remaining>0)||j.replicaCleanupWait||!['s3','sftp','node','smb','nfs'].includes(j.targetDriver))return ''
 const seconds=j.estimatedSeconds
 if(!Number.isSafeInteger(seconds)||seconds<=0)return t('当前数据不足，暂无法估算。|Not enough reliable data to estimate yet.|現時点では推定に必要な情報が不足しています。')
 const duration=seconds<60?t('%n 秒|%n s|%n 秒').replace('%n',String(seconds)):t('%n 分钟|%n min|%n 分').replace('%n',String(Math.ceil(seconds/60)))
 return t('约 %time。按本任务最近一次上传和回读校验的实测速率估算。不含任务排队、调度等待和暂停时间，也不含等待副本回收或重试的时间。|About %time at the measured rate of this job’s latest upload and readback verification. This excludes queueing and scheduling delays, pauses, and waits for replica cleanup or retries.|約 %time。このタスクの直近のアップロードと読み戻し検証の実測速度から算出しています。キューやスケジュールの待ち時間、一時停止時間、レプリカの回収や再試行の待ち時間は含みません。').replace('%time',duration)
}

export const endedWithSkips='已结束，含未迁移项|Finished with skipped objects|処理終了（未移行の項目あり）'
export function migrationSkips(j:Data){
 if(j.kind!=='migrate'||!(j.skippedItems>0))return ''
 const reasons=[
  t('跳过（未迁移，重试不再处理）|Skipped (not migrated or retried)|スキップ（未移行、再試行の対象外）')+' '+j.skippedItems,
  t('已无版本引用|No remaining version references|参照する版なし')+' '+j.skippedUnreferenced,
  t('版本时间不再符合范围|Version date no longer in scope|版の作成日時が対象外に変更')+' '+j.skippedDateChanged
 ]
 return reasons.join(' · ')
}

export function migrationPicker(changed:()=>void){
 const kind=select('scopeKind',choices,'all')
 const zone=activeTimezone()||Intl.DateTimeFormat().resolvedOptions().timeZone
 const detail=div()
 const controls=h('fieldset','stack card',h('legend','',t(scopeLabel)),field('按范围迁移|Move by|対象の指定',kind,true),detail)
 const confirmed=input('confirmScope','checkbox')
 const confirmation=field('已核对来源、目标与迁移范围|I checked the source, target and scope|移行元・移行先・範囲を確認しました',confirmed,true)
 let value:HTMLInputElement|HTMLSelectElement|null=null
 let pending:AbortController|null=null
 const stop=()=>{pending?.abort();pending=null}
 const invalidate=()=>{confirmed.checked=false;changed()}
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
  if(k!=='all')detail.append(hint('仅迁移入队时有版本引用且归属唯一的匹配内容，同一内容只迁一次。失去全部版本引用的内容会跳过。任务结束不代表源池已清空。|Only matching objects with version references and a single owner at queue time move, once each. Objects losing all references are skipped. The source may still contain data.|登録時に版から参照され、所有者が一人の対象だけを一度ずつ移行します。参照がすべてなくなった内容はスキップします。終了しても移行元が空とは限りません。'))
  if(k==='larger'||k==='before'){
   const v=input('scopeValue',k==='before'?'date':'text')
   if(k==='larger'){
    v.inputMode='numeric'
    v.pattern='0|[1-9][0-9]{0,18}'
    v.oninput=()=>{
     const tooLarge=v.value.length>19||(v.value.length===19&&v.value>'9223372036854775807')
     v.setCustomValidity(tooLarge?t('字节数过大|Byte count too large|バイト数が大きすぎます'):'')
     invalidate()
    }
    detail.append(hint('请输入非负整数字节数，不含等于该值的内容。|Use a nonnegative byte count. Equal sizes are excluded.|0 以上の整数をバイト単位で入力してください。同じ大きさは対象外です。'))
   }else{
    v.min='0001-01-01';v.max='9999-12-31'
    v.oninput=invalidate
    detail.append(hint(t('所有引用版本（含历史版本和回收站）都须创建于所选日期零点之前。还原等操作产生的新版本超出范围时跳过该内容。|All referencing versions, including history and trash, must predate midnight on the selected date. If a new or restored version falls outside this range, the object is skipped.|履歴・ゴミ箱を含むすべての参照版が指定日の午前 0 時より前に作成された内容に限ります。復元などで対象外の版ができた場合はスキップします。')+' '+zone))
   }
   value=v
   detail.append(field(choices[k],v,true))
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
      picker.add(new Option(name+' · '+item.id,item.id))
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
 return {controls,confirmation,confirmed,valid,summary,read,stop,
  lock:(locked:boolean)=>{controls.disabled=locked;confirmed.disabled=locked}}
}
