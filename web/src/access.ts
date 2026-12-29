// SPDX-License-Identifier: AGPL-3.0-only
import {api,patch,id,type Data} from './api'
import {btn,link,facts,card,div,field,topErrorForm,h,hint,input,load,message,modal,row,select,t,title,refresh,save,empty,back,closeText} from './ui'

const directions:Data={device:'设备访问|Device access|デバイスアクセス',external:'外部存储|External storage|外部ストレージ'}
const decisions:Data={inherit:'继承站点设置|Use site default|既定に従う',allow:'允许|Allow|許可',deny:'禁止|Deny|拒否'}
const ruleTitle='协议权限|Protocol permissions|プロトコル権限'
const notReady='协议尚未开放|Not admitted|未承認'
const closed='站点未开启|Disabled by site|サイトで無効'
const available='可以使用|Available|利用可能'
const statusUnknown='状态未知|Status unknown|状態不明'
const mixed='保持原设置|Keep current|変更しない'
const protocol=(key:string)=>key.split('.')[0].toUpperCase().replace('WEBDAV','WebDAV')
const description=(key:string)=>protocol(key)+' · '+t(directions[key.split('.')[1]])
function siteProtocolStatus(cell:Data|undefined){
 if(!cell||typeof cell!=='object'||typeof cell.admitted!=='boolean'||typeof cell.enabled!=='boolean')return statusUnknown
 return !cell.admitted?notReady:cell.enabled?available:closed
}
function status(cell:Data|undefined){
 if(!cell||typeof cell!=='object'||typeof cell.admitted!=='boolean'||typeof cell.enabled!=='boolean')return statusUnknown
 if(!cell.admitted)return notReady
 if(!cell.enabled)return closed
 if(typeof cell.allowed!=='boolean')return statusUnknown
 return cell.allowed?available:'当前账号无权使用|Not allowed for this account|アカウント権限なし'
}
function keys(data:Data|null|undefined,dir=''){
 if(!data||typeof data!=='object'||Array.isArray(data))return []
 return Object.keys(data).filter(k=>/^[a-z0-9_-]+\.(device|external)$/.test(k)&&(!dir||k.endsWith('.'+dir))).sort()
}
function isPlainObj(v:unknown):v is Data{
 return Boolean(v&&typeof v==='object'&&!Array.isArray(v))
}
export function permissions(ids:string[],opts?:{subject?:HTMLElement;onDone?:()=>unknown;signal?:AbortSignal}){
 if(!ids.length||ids.length>500)throw Error(t('请选择 1 至 500 位用户|Select 1–500 users|1～500人選択してください'))
 const box=div(),dialog=modal(ruleTitle,opts?.subject,box)
 const ctrl=new AbortController()
 const onRouteAbort=()=>{ctrl.abort();if(dialog.open)dialog.close()}
 opts?.signal?.addEventListener('abort',onRouteAbort,{once:true})
 dialog.addEventListener('close',()=>{ctrl.abort();opts?.signal?.removeEventListener('abort',onRouteAbort)},{once:true})
 const single=ids.length===1
 const path=single?'/admin/users/'+id(ids[0])+'/permissions':'/admin/permissions'
 void load(box,async()=>{
 const raw=single?await api(path,'GET',undefined,ctrl.signal):await api('/admin/settings/access','GET',undefined,ctrl.signal)
 if(ctrl.signal.aborted)return []
 const rawGrid=single?raw:raw?.values
 if(!isPlainObj(rawGrid))return [hint('协议权限数据暂不可用（未知）。|Protocol permissions data is currently unavailable (unknown).|プロトコル権限データは現在不明です。')]
 const grid:Data=rawGrid
 const list=keys(grid)
 if(!list.length)return [hint(empty)]
 const preview=div()
 const editor=topErrorForm('预览变更|Review changes|変更を確認',v=>{
 const rules=Object.fromEntries(list.filter(k=>v[k]&&v[k]!==grid[k]?.decision).map(k=>[k,v[k]]))
 if(!Object.keys(rules).length)throw Error(t('没有变更|No changes|変更なし'))
 const expires=Date.now()+600000
 const previewErr=h('div','error formErrorTop');previewErr.role='alert';previewErr.hidden=true
 const showPreviewErr=(msg:string)=>{
  previewErr.textContent=msg
  previewErr.hidden=!msg
  if(msg)previewErr.scrollIntoView({block:'nearest'})
 }
 const submit=btn(save,async()=>{
  showPreviewErr('')
  if(Date.now()>expires){
   showPreviewErr(t('预览已过期，请重新预览。|Preview expired. Review again.|期限切れです。再確認してください。'))
   return
  }
  try{
   await patch(path,single?{rules}:{ids,rules})
   if(ctrl.signal.aborted)return
   dialog.close()
   if(opts?.onDone)await opts.onDone()
   else await refresh()
  }catch(e){if(!ctrl.signal.aborted)showPreviewErr(message(e))}
 },'primary')
 editor.hidden=true
 preview.replaceChildren(
  previewErr,
  hint(t('涉及账号数|Accounts affected|対象人数')+' · '+ids.length),
  ...Object.entries(rules).map(([k,decision])=>row(h('span','wrap',description(k)),h('strong','wrap',t(decisions[decision])))),
  hint('预览有效期 10 分钟。允许规则不会开启未开放的协议。|Valid for 10 minutes. Allow rules cannot activate unavailable protocols.|10分間有効です。未承認のプロトコルは許可しても使用できません。'),
  h('div','row legalLangBar',btn(back,()=>{editor.hidden=false;preview.replaceChildren();editor.querySelector<HTMLElement>('select,button')?.focus({preventScroll:true})},'outline'),submit,btn(closeText,()=>dialog.close(),'end outline'))
 )
 submit.focus({preventScroll:true})
 },...list.map(k=>{
 const cell=isPlainObj(grid[k])?grid[k] as Data:undefined
 const curDecision=cell&&typeof cell.decision==='string'&&Object.hasOwn(decisions,cell.decision)?cell.decision:'inherit'
 return div(field(description(k),select(k,single?decisions:{'':mixed,...decisions},single?curDecision:'')),single&&hint(status(cell)))
 }))
 return [editor,preview]
 },ctrl.signal)
}
export function accessOverview(signal?:AbortSignal){
 const panel=div()
 let reqSeq=0
 let reqCtrl:AbortController|null=null
 const abortReq=()=>{reqSeq++;if(reqCtrl){reqCtrl.abort();reqCtrl=null}}
 signal?.addEventListener('abort',abortReq,{once:true})
 const show=(refocus=false)=>{
  if(signal?.aborted)return
  const mySeq=++reqSeq
  if(reqCtrl){reqCtrl.abort();reqCtrl=null}
  const ctrl=new AbortController()
  reqCtrl=ctrl
  let nextRefreshBtn:HTMLButtonElement|null=null
  void load(panel,async()=>{
   const [devRes,dashRes]=await Promise.all([
    api('/devices','GET',undefined,ctrl.signal),
    api('/admin/dashboard','GET',undefined,ctrl.signal)
   ])
   if(signal?.aborted||ctrl.signal.aborted||mySeq!==reqSeq)return []
   const hasGrid=isPlainObj(devRes?.permissions)
   const grid:Data=hasGrid?devRes.permissions as Data:{}
   const list=keys(grid)
   const hasRisk=isPlainObj(dashRes?.risk)
   const refreshBtn=btn('刷新|Refresh|更新',()=>show(true),'end outline')
   refreshBtn.setAttribute('aria-label',t('刷新协议概览|Refresh protocol overview|プロトコル概要を更新'))
   nextRefreshBtn=refreshBtn
   return [
    row(hint('只读视图。以下为站点协议开放状态，个人授权与默认规则由超级管理员管理。|Read-only view of site protocol availability. Super admins manage defaults and per-account rules.|読み取り専用表示です。サイトの公開状況を表示しており、既定ルールと個別権限は最高管理者が管理します。'),refreshBtn),
    ...(hasGrid
     ?(list.length?list.map(k=>row(h('strong','',description(k)),hint(siteProtocolStatus(grid[k])))):[hint(empty)])
     :[hint('协议状态数据暂不可用（未知）。|Protocol availability data is currently unavailable (unknown).|プロトコル公開状態データは現在不明です。')]),
    card(
     title('登录保护|Sign-in protection|ログイン保護'),
     hasRisk?facts(dashRes.risk as Data):hint('登录保护统计暂不可用（未知）。|Sign-in protection metrics are currently unavailable (unknown).|ログイン保護統計は現在不明です。'),
     link('查看审计日志|Audit log|監査ログ','admin/audit')
    )
   ]
  },ctrl.signal).then(()=>{
   if(!refocus||signal?.aborted||ctrl.signal.aborted||mySeq!==reqSeq||document.querySelector('dialog[open]'))return
   const act=document.activeElement
   if(act&&act!==document.body&&act.isConnected&&!panel.contains(act))return
   const target=(nextRefreshBtn?.isConnected?nextRefreshBtn:null)||panel.querySelector<HTMLElement>('button:not(:disabled)')
   target?.focus({preventScroll:true})
  })
 }
 show()
 return panel
}
export function accessPolicy(grid:Data,version:number,signal?:AbortSignal){
 const nav=h('div','row legalLangBar'),area=div(),rules=defaults(grid,version)
 const tabs=[
 '协议|Protocols|プロトコル',
 '连接与凭据|Connections and credentials|接続と認証情報',
 '防爆破|Sign-in protection|ログイン保護',
 '外部目标|External targets|外部接続先'
 ]
 let tabCtrl:AbortController|null=null
 let tabSeq=0
 signal?.addEventListener('abort',()=>{tabSeq++;if(tabCtrl){tabCtrl.abort();tabCtrl=null}},{once:true})
 const selectTab=(index:number)=>{
 if(signal?.aborted)return
 if(tabCtrl){tabCtrl.abort();tabCtrl=null}
 const mySeq=++tabSeq
 for(const [i,item] of Array.from(nav.children).entries()){
 item.classList.toggle('active',i===index)
 item.setAttribute('aria-pressed',String(i===index))
 }
 const body=div();area.replaceChildren(body)
 if(!index){body.append(rules);return}
 const ctrl=new AbortController()
 tabCtrl=ctrl
 void load(body,async()=>{
 if(index===1){
  const res=await api('/admin/users','GET',undefined,ctrl.signal)
  if(signal?.aborted||ctrl.signal.aborted||mySeq!==tabSeq)return []
  const hasUsers=Array.isArray(res?.items)
  const users:Data[]=hasUsers?res.items:[]
  return [
   hint('下列账号可单独设置协议权限。当前服务未开放全站凭据清单。|Manage protocol access per account. A site-wide credential list is not yet open.|アカウント別に権限を管理できます。サイト全体の認証情報一覧はまだ公開されていません。'),
   link('批量修改|Bulk edit|一括編集','admin/users'),
   ...(hasUsers
    ?(users.length?users.map(u=>{
     const uname=String(u.username||u.id||'')
     const permBtn=btn(ruleTitle,()=>permissions([u.id],{signal}),'outline')
     permBtn.setAttribute('aria-label',`${t(ruleTitle)}：${uname}`)
     return row(h('strong','wrap',uname),permBtn)
    }):[hint(empty)])
    :[hint('用户列表数据暂不可用（未知）。|User list data is currently unavailable (unknown).|ユーザー一覧データは現在不明です。')])
  ]
 }
 if(index===2){
 const [authRes,dash]=await Promise.all([api('/admin/settings/auth','GET',undefined,ctrl.signal),api('/admin/dashboard','GET',undefined,ctrl.signal)])
 if(signal?.aborted||ctrl.signal.aborted||mySeq!==tabSeq)return []
 const values=isPlainObj(authRes?.values)?authRes.values as Data:null
 const hasRisk=isPlainObj(dash?.risk)
 return [title('密码登录|Password sign-in|パスワードログイン'),
 hasRisk?facts(dash.risk as Data):hint('登录保护统计暂不可用（未知）。|Sign-in protection metrics are currently unavailable (unknown).|ログイン保護統計は現在不明です。'),
 ...['loginChallenge','loginLock','lockMinutes'].map((k,i)=>row(hint(['验证阈值|Challenge threshold|認証しきい値','锁定阈值|Lockout threshold|ロックしきい値','锁定分钟数|Lockout minutes|ロック時間（分）'][i]),values&&values[k]!=null?String(values[k]):t('未知|Unknown|不明'))),
 link('修改登录限制|Edit limits|制限を変更','admin/auth'),
 hint('远端拒绝授权后将暂停重试，请检查存储池状态。|Remote authorization failures suspend retries. Check pool status.|リモート認証が拒否されると再試行は停止します。プール状態を確認してください。'),
 link('查看存储池|Inspect pools|プールを確認','admin/pools')]
 }
 const drvRes=await api('/admin/drivers','GET',undefined,ctrl.signal)
 if(signal?.aborted||ctrl.signal.aborted||mySeq!==tabSeq)return []
 const hasDrivers=Array.isArray(drvRes?.items)
 const drvItems:Data[]=hasDrivers?drvRes.items:[]
 const profiles=drvItems.filter(p=>typeof p?.id==='string'&&p.id.startsWith('profile-'))
 return [hint('以下只读列出站点存储池可用的外部目标；个人外部存储连接尚未开放，需另行开放后方可使用。|Read-only list of external targets for site storage pools; personal external storage connections are not yet open.|サイト用ストレージプールの外部接続先（読み取り専用）です。個人の外部ストレージ接続機能はまだ公開されていません。'),
 ...(hasDrivers
  ?(profiles.length?profiles.map(p=>card(title(String(p.name||p.id||'')),hint(typeof p.available==='boolean'?(p.available?available:notReady):statusUnknown))):[hint(empty)])
  :[hint('外部目标列表暂不可用（未知）。|External target list is currently unavailable (unknown).|外部接続先一覧は現在不明です。')]),
 link('管理存储池|Manage pools|プール管理','admin/pools')]
 },ctrl.signal)
 }
 tabs.forEach((label,i)=>nav.append(btn(label,()=>selectTab(i),'outline')))
 selectTab(0)
 return div(nav,area)
}
function defaults(grid:Data,version:number){
 const panel=div(),nav=h('div','row legalLangBar')
 const dirEntries=Object.keys(directions)
 const tabBtns:HTMLButtonElement[]=[]
 const sectionsList:HTMLElement[]=[]
 const selectDir=(activeIdx:number)=>{
  tabBtns.forEach((b,idx)=>{
   const on=idx===activeIdx
   b.classList.toggle('active',on)
   b.setAttribute('aria-pressed',String(on))
  })
  sectionsList.forEach((s,idx)=>{s.hidden=idx!==activeIdx})
 }
 dirEntries.forEach((dir,idx)=>{
 const section=div()
 section.hidden=idx!==0
 sectionsList.push(section)
 const tabBtn=btn(directions[dir],()=>selectDir(idx),'outline')
 tabBtns.push(tabBtn)
 nav.append(tabBtn)
 const opts=keys(grid,dir)
 if(!opts.length){
  section.append(hint('当前方向暂无可配置的协议项（数据未知或尚未提供）。|No protocol rules available in this section (data unknown or unavailable).|この区分のプロトコル設定項目はありません（データ不明または未提供）。'))
  panel.append(section)
  return
 }
 const f=topErrorForm('保存默认权限|Save defaults|既定権限を保存',async v=>{
 const values:Data={}
 for(const k of opts){
 const c=grid[k]
 const enabled=c?.admitted===true&&v[k+'.enabled']===true
 if(enabled!==c?.enabled||v[k+'.default']!==c?.default)values[k]={enabled,default:v[k+'.default']}
 }
 if(!Object.keys(values).length)throw Error(t('没有变更|No changes|変更なし'))
 await patch('/admin/settings/access',{version,values});await refresh()
 },...opts.map(k=>{
 const c=grid[k]
 const toggle=input(k+'.enabled','checkbox',c?.enabled===true)
 toggle.disabled=c?.admitted!==true
 toggle.setAttribute('aria-label',`${t('启用|Enable|有効')}：${description(k)}`)
 const defCb=input(k+'.default','checkbox',c?.default===true)
 defCb.setAttribute('aria-label',`${t('默认允许|Allow by default|既定で許可')}：${description(k)}`)
 return card(row(title(protocol(k)),hint(siteProtocolStatus(c))),
 row(field('启用|Enable|有効',toggle),field('默认允许|Allow by default|既定で許可',defCb)))
 }))
 section.append(f)
 panel.append(section)
 })
 selectDir(0)
 return div(nav,hint('默认权限仅在服务端开放并启用相应协议后生效；尚未开放的协议不可在此启用。|Defaults apply only after a protocol is admitted and enabled on the server; unadmitted protocols cannot be enabled here.|承認され有効化されたプロトコルにのみ適用されます。未承認のプロトコルはここから有効化できません。'),panel)
}

export function connections(page:string,signal?:AbortSignal){
 const external=page==='connections',dir=external?'external':'device'
 const area=div()
 let reqSeq=0
 let reqCtrl:AbortController|null=null
 let activeChecklist:HTMLDialogElement|null=null
 signal?.addEventListener('abort',()=>{
  reqSeq++
  if(reqCtrl){reqCtrl.abort();reqCtrl=null}
  if(activeChecklist?.open)activeChecklist.close()
  activeChecklist=null
 },{once:true})
 const show=(refocus=false)=>{
  if(signal?.aborted)return
  const mySeq=++reqSeq
  if(reqCtrl){reqCtrl.abort();reqCtrl=null}
  const ctrl=new AbortController()
  reqCtrl=ctrl
  let nextRefreshBtn:HTMLButtonElement|null=null
  void load(area,async()=>{
  const result=await api('/'+page,'GET',undefined,ctrl.signal)
  if(signal?.aborted||ctrl.signal.aborted||mySeq!==reqSeq)return []
  const hasGrid=isPlainObj(result?.permissions)
  const grid:Data=hasGrid?result.permissions as Data:{}
  const options=keys(grid,dir)
  const optionsBox=hasGrid
   ?(options.length
    ?div(...options.map(k=>{
     const cell=isPlainObj(grid[k])?grid[k] as Data:undefined
     const decText=cell&&typeof cell.decision==='string'&&Object.hasOwn(decisions,cell.decision)?decisions[cell.decision]:statusUnknown
     return card(row(title(protocol(k)),hint(status(cell))),hint(decText))
    }))
    :hint(empty))
   :hint('协议权限数据暂不可用（未知）。|Protocol permissions data is currently unavailable (unknown).|プロトコル権限データは現在不明です。')
  const hasItems=Array.isArray(result?.items)
  const items:Data[]=hasItems?result.items:[]
  const cards=items.map(x=>card(h('strong','wrap',String(x?.name||x?.protocol||'')),hint(x?.revoked?'永久失效|Revoked permanently|失効済み':(x?.status!=null&&String(x.status)!==''?String(x.status):statusUnknown))))
  const refreshBtn=btn('刷新|Refresh|更新',()=>show(true),'end outline')
  refreshBtn.setAttribute('aria-label',t(external?'刷新外部存储状态|Refresh external storage status|外部ストレージ状態を更新':'刷新设备访问状态|Refresh device access status|デバイスアクセス状態を更新'))
  nextRefreshBtn=refreshBtn
  const featureNotice=result?.enabled===false
   ?h('p','envNotice wrap',t(external
    ?'个人外部存储连接功能尚未开放（当前为只读占位说明与账号协议权限视图，暂不支持连接第三方网盘或输入凭据）。|Personal external storage connections are not yet open on this server (read-only placeholder showing your current protocol permissions; connecting third-party storage or entering credentials is not available yet).|個人の外部ストレージ接続機能はまだ公開されていません（現在は読み取り専用の案内とプロトコル権限のみ表示しており、外部ストレージの接続や認証情報の入力には未対応です）。'
    :'设备访问功能尚未开放（当前为只读占位说明与账号协议权限视图，暂不支持签发或管理设备访问凭据）。|Device access is not yet open on this server (read-only placeholder showing your current protocol permissions; issuing or managing device credentials is not available yet).|デバイスアクセス機能はまだ公開されていません（現在は読み取り専用の案内とプロトコル権限のみ表示しており、認証情報の発行・管理には未対応です）。'))
   :(typeof result?.enabled!=='boolean'
    ?h('p','envNotice wrap',t('未能确认服务端功能开放状态（未知），请稍后点击「刷新」重试。|Could not confirm whether this feature is open on the server (status unknown). Click Refresh to retry.|サーバー側の公開状態を確認できませんでした（不明）。「更新」で再試行してください。'))
    :null)
  const listNodes=hasItems
   ?(cards.length
    ?cards
    :[hint(result?.enabled===false
     ?(external?'功能尚未开放，暂无个人外部连接。|This feature is not yet open; no personal external connections exist.|機能未公開のため、個人の外部接続はありません。':'功能尚未开放，暂无设备访问凭据。|This feature is not yet open; no device access credentials exist.|機能未公開のため、デバイスアクセス用の認証情報はありません。')
     :empty)])
   :[hint('列表数据暂不可用（未知）。|List data is currently unavailable (unknown).|一覧データは現在不明です。')]
  return [
  hint(external?'连接其他存储位置（功能开放后，外部文件由对方保管，不计入这里的容量）。|Connect another storage service (once open, external files stay on that service and do not count toward your quota).|他のストレージ先への接続案内です（公開後、外部ファイルは接続先で管理され、ここの容量には含まれません）。':'通过已授权的客户端访问网盘（功能开放后，请为每台设备使用单独的凭据）。|Access your drive from authorized clients (once open, use separate credentials for each device).|許可されたクライアントからの接続案内です（公開後、端末ごとに個別の認証情報を使用します）。'),
  featureNotice,
  row(title('连接方式|Protocols|接続方法'),refreshBtn),
  optionsBox,
  title(external?'我的连接|My connections|接続一覧':'凭据与令牌|Credentials and tokens|認証情報とトークン'),
  ...listNodes,
  external&&hasGrid&&options.length>0&&btn('检查连接条件|Check requirements|接続条件を確認',()=>{activeChecklist=connectionSteps(grid,signal)},'outline')
  ]
  },ctrl.signal).then(()=>{
   if(!refocus||signal?.aborted||ctrl.signal.aborted||mySeq!==reqSeq||document.querySelector('dialog[open]'))return
   const act=document.activeElement
   if(act&&act!==document.body&&act.isConnected&&!area.contains(act))return
   const target=(nextRefreshBtn?.isConnected?nextRefreshBtn:null)||area.querySelector<HTMLElement>('button:not(:disabled)')
   target?.focus({preventScroll:true})
  })
 }
 show()
 return area
}
function connectionSteps(grid:Data,signal?:AbortSignal){
 const box=div()
 const d=modal('连接前检查|Connection checklist|接続前の確認',box)
 const onAbort=()=>{if(d.open)d.close()}
 signal?.addEventListener('abort',onAbort,{once:true})
 d.addEventListener('close',()=>{signal?.removeEventListener('abort',onAbort)},{once:true})
 const protocols=keys(grid,'external')
 const steps=['选择协议|Select protocol|プロトコル選択','确认账号权限|Review access|権限を確認','外部目标|External destination|外部接続先','数据处理|Data handling|データの扱い','检查结果|Result|確認結果']
 let key=protocols[0]
 if(!key){
  box.append(hint(empty),h('div','row legalLangBar',btn(closeText,()=>d.close(),'end outline')))
  return d
 }
 const notices=[
 '外部文件保存在对方的服务器上。|The remote service stores your files.|ファイルは接続先に保存されます。',
 '对方可记录访问活动。|The provider can log access.|接続先でアクセスが記録される場合があります。',
 '外部修改会影响原文件。|Changes affect the originals.|変更は元のファイルに反映されます。',
 '删除的文件不会进入本网盘的回收站。|Deleted items do not enter this drive’s trash.|削除してもこのドライブのゴミ箱には入りません。']
 function show(n:number,moveFocus=false):void{
 const choices=select('protocol',Object.fromEntries(protocols.map(k=>[k,protocol(k)])),key)
 choices.onchange=()=>{key=choices.value}
 const content=[
 field(directions.external,choices),
 hint(status(grid[key])),
 hint('请先确认存储服务可信且有权访问。不要在此输入第三方密码。|Check that you trust the destination and are authorized to access it. Do not enter passwords here.|信頼できる接続先とアクセス権を確認してください。ここではパスワードを入力しないでください。'),
 div(...notices.map((s,i)=>field(s,input('accept'+i,'checkbox'),true))),
 div(title(protocol(key)),hint(status(grid[key])),hint('本次仅做只读条件检查，未创建连接，也不会启用未开放协议。|Read-only checklist only: no connection was created and no unadmitted protocol was enabled.|読み取り専用の事前確認のみです。接続は作成されず、未承認プロトコルも有効化されません。'))
 ][n]
 const stepStatus=hint(`${n+1} / 5 · ${t(steps[n])}`)
 stepStatus.setAttribute('role','status')
 stepStatus.setAttribute('aria-live','polite')
 const stepTitle=title(steps[n])
 stepTitle.tabIndex=-1
 const navRow=n?h('div','row legalLangBar',btn(back,()=>show(n-1,true),'outline')):null
 box.replaceChildren(
  stepStatus,
  stepTitle,
  n===4?div(content,h('div','row legalLangBar',btn('关闭|Close|閉じる',()=>d.close(),'primary'))):topErrorForm('下一步|Next|次へ',()=>show(n+1,true),content),
  ...(navRow?[navRow]:[])
 )
 if(moveFocus){d.scrollTop=0;stepTitle.focus({preventScroll:true})}
 }
 show(0)
 return d
}
