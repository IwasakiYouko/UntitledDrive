// SPDX-License-Identifier: AGPL-3.0-only
import {api,patch,id,type Data} from './api'
import {btn,link,facts,card,div,field,topErrorForm,h,hint,input,load,message,modal,row,select,t,title,refresh,save,empty,back,closeText} from './ui'

const directions:Data={device:'设备访问|Device access|デバイスアクセス',external:'外部存储|External storage|外部ストレージ'}
const decisions:Data={inherit:'继承站点设置|Use site default|既定に従う',allow:'允许|Allow|許可',deny:'禁止|Deny|拒否'}
const ruleTitle='协议权限|Protocol permissions|プロトコル権限'
const notReady='协议尚未开放|Not admitted|未承認'
const closed='站点未开启|Disabled by site|サイトで無効'
const available='可以使用|Available|利用可能'
const mixed='保持原设置|Keep current|変更しない'
const protocol=(key:string)=>key.split('.')[0].toUpperCase().replace('WEBDAV','WebDAV')
const description=(key:string)=>protocol(key)+' · '+t(directions[key.split('.')[1]])
function status(cell:Data){
 return !cell.admitted?notReady:!cell.enabled?closed:cell.allowed?available:'当前账号无权使用|Not allowed for this account|アカウント権限なし'
}
function keys(data:Data,dir=''){
 return Object.keys(data).filter(k=>/^[a-z0-9_-]+\.(device|external)$/.test(k)&&(!dir||k.endsWith('.'+dir))).sort()
}
export function permissions(ids:string[],opts?:{subject?:HTMLElement;onDone?:()=>unknown}){
 if(!ids.length||ids.length>500)throw Error(t('请选择 1 至 500 位用户|Select 1–500 users|1～500人選択してください'))
 const box=div(),dialog=modal(ruleTitle,opts?.subject,box)
 const single=ids.length===1
 const path=single?'/admin/users/'+id(ids[0])+'/permissions':'/admin/permissions'
 void load(box,async()=>{
 const grid:Data=single?await api(path):(await api('/admin/settings/access')).values
 const list=keys(grid)
 if(!list.length)return [hint(empty)]
 const preview=div()
 const editor=topErrorForm('预览变更|Review changes|変更を確認',v=>{
 const rules=Object.fromEntries(list.filter(k=>v[k]&&v[k]!==grid[k].decision).map(k=>[k,v[k]]))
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
   dialog.close()
   if(opts?.onDone)await opts.onDone()
   else await refresh()
  }catch(e){showPreviewErr(message(e))}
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
 const cell=grid[k]
 return div(field(description(k),select(k,single?decisions:{'':mixed,...decisions},single?cell.decision:'')),single&&hint(status(cell)))
 }))
 return [editor,preview]
 })
}
export function accessOverview(){
 const panel=div()
 void load(panel,async()=>{
 const {permissions:grid}=await api('/devices')
 const risk=(await api('/admin/dashboard')).risk
 return [hint('只读视图。以下为站点开放情况，个人授权由超级管理员管理。|Read-only site availability. Super admins manage individual access.|サイトの公開状態を表示しています。個別権限は最高管理者が設定します。'),
 ...keys(grid).map(k=>row(h('strong','',description(k)),hint(!grid[k].admitted?notReady:grid[k].enabled?available:closed))),
 card(title('登录保护|Sign-in protection|ログイン保護'),facts(risk||{}),link('查看审计日志|Audit log|監査ログ','admin/audit'))]
 })
 return panel
}
export function accessPolicy(grid:Data,version:number){
 const nav=h('div','row legalLangBar'),area=div(),rules=defaults(grid,version)
 const tabs=[
 '协议|Protocols|プロトコル',
 '连接与凭据|Connections and credentials|接続と認証情報',
 '防爆破|Sign-in protection|ログイン保護',
 '外部目标|External targets|外部接続先'
 ]
 let tabCtrl:AbortController|null=null
 let tabSeq=0
 const selectTab=(index:number)=>{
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
  if(ctrl.signal.aborted||mySeq!==tabSeq)return []
  const users:Data[]=Array.isArray(res?.items)?res.items:[]
  return [
   hint('下列账号可单独设置协议权限。当前服务未开放全站凭据清单。|Manage protocol access per account. A site-wide credential list is unavailable.|アカウント別に権限を管理できます。サイト全体の認証情報一覧は利用できません。'),
   link('批量修改|Bulk edit|一括編集','admin/users'),
   ...users.map(u=>{
    const uname=String(u.username||u.id||'')
    const permBtn=btn(ruleTitle,()=>permissions([u.id]),'outline')
    permBtn.setAttribute('aria-label',`${t(ruleTitle)}：${uname}`)
    return row(h('strong','wrap',uname),permBtn)
   })
  ]
 }
 if(index===2){
 const [{values},dash]=await Promise.all([api('/admin/settings/auth','GET',undefined,ctrl.signal),api('/admin/dashboard','GET',undefined,ctrl.signal)])
 if(ctrl.signal.aborted||mySeq!==tabSeq)return []
 const risk=dash.risk
 return [title('密码登录|Password sign-in|パスワードログイン'),facts(risk||{}),
 ...['loginChallenge','loginLock','lockMinutes'].map((k,i)=>row(hint(['验证阈值|Challenge threshold|認証しきい値','锁定阈值|Lockout threshold|ロックしきい値','锁定分钟数|Lockout minutes|ロック時間（分）'][i]),String(values[k]))),
 link('修改登录限制|Edit limits|制限を変更','admin/auth'),
 hint('远端拒绝授权后将暂停重试，请检查存储池状态。|Remote authorization failures suspend retries. Check pool status.|リモート認証が拒否されると再試行は停止します。プール状態を確認してください。'),
 link('查看存储池|Inspect pools|プールを確認','admin/pools')]
 }
 const drvRes=await api('/admin/drivers','GET',undefined,ctrl.signal)
 if(ctrl.signal.aborted||mySeq!==tabSeq)return []
 const drvItems:Data[]=Array.isArray(drvRes?.items)?drvRes.items:[]
 const profiles=drvItems.filter(p=>p.id?.startsWith('profile-'))
 return [hint('这些目标供站点存储池使用。个人外部连接需另行开放。|These destinations are for site pools. Personal connections require separate access.|サイト用プールの接続先です。個人の外部接続には別の許可が必要です。'),
 ...(profiles.length?profiles.map(p=>card(title(p.name),hint(p.available?available:notReady))):[hint(empty)]),link('管理存储池|Manage pools|プール管理','admin/pools')]
 })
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
 const f=topErrorForm('保存默认权限|Save defaults|既定権限を保存',async v=>{
 const values:Data={}
 for(const k of opts){
 const c=grid[k]
 const enabled=c.admitted&&v[k+'.enabled']===true
 if(enabled!==c.enabled||v[k+'.default']!==c.default)values[k]={enabled,default:v[k+'.default']}
 }
 if(!Object.keys(values).length)throw Error(t('没有变更|No changes|変更なし'))
 await patch('/admin/settings/access',{version,values});await refresh()
 },...opts.map(k=>{
 const c=grid[k]
 const toggle=input(k+'.enabled','checkbox',c.enabled)
 toggle.disabled=!c.admitted
 toggle.setAttribute('aria-label',`${t('启用|Enable|有効')}：${description(k)}`)
 const defCb=input(k+'.default','checkbox',c.default)
 defCb.setAttribute('aria-label',`${t('默认允许|Allow by default|既定で許可')}：${description(k)}`)
 return card(row(title(protocol(k)),hint(!c.admitted?notReady:c.enabled?available:closed)),
 row(field('启用|Enable|有効',toggle),field('默认允许|Allow by default|既定で許可',defCb)))
 }))
 section.append(f)
 panel.append(section)
 })
 selectDir(0)
 return div(nav,hint('默认权限仅在服务端开放并启用相应协议后生效。|Defaults apply only to admitted, enabled protocols.|承認され有効なプロトコルにのみ適用されます。'),panel)
}

export function connections(page:string){
 const external=page==='connections',dir=external?'external':'device'
 const area=div()
 const show=(refocus=false)=>load(area,async()=>{
 const result=await api('/'+page)
 const grid=result.permissions||{}
 const options=keys(grid,dir)
 const optionsBox=div(...options.map(k=>{
 const cell=grid[k]
 return card(row(title(protocol(k)),hint(status(cell))),hint(decisions[cell.decision]||decisions.inherit))
 }))
 const items:Data[]=result.items||[]
 const cards=items.map(x=>card(h('strong','wrap',x.name||x.protocol),hint(x.revoked?'永久失效|Revoked permanently|失効済み':String(x.status||''))))
 const refreshBtn=btn('刷新|Refresh|更新',()=>void show(true),'end outline')
 if(refocus){
  queueMicrotask(()=>{if(refreshBtn.isConnected&&!document.querySelector('dialog[open]'))refreshBtn.focus({preventScroll:true})})
 }
 return [
 hint(external?'连接其他存储位置。外部文件由对方保管，不计入这里的容量。|Connect another storage service. Its files stay there and do not count toward your quota.|外部ファイルは接続先で管理され、ここの容量には含まれません。':'通过已授权的客户端访问网盘。请为每台设备使用单独的凭据。|Connect an authorized client. Use separate credentials for each device.|許可されたクライアントから接続します。端末ごとに別の認証情報を使ってください。'),
 !result.enabled&&hint('服务器尚未开放此功能，以下是当前协议权限。|The service is unavailable. Current permissions are shown below.|サービスは未公開です。現在の権限を表示します。'),
 row(title('连接方式|Protocols|接続方法'),refreshBtn),
 optionsBox,
 title(external?'我的连接|My connections|接続一覧':'凭据与令牌|Credentials and tokens|認証情報とトークン'),
 ...(cards.length?cards:[hint(empty)]),
 external&&btn('检查连接条件|Check requirements|接続条件を確認',()=>connectionSteps(grid),'outline')
 ]
 })
 void show()
 return area
}
function connectionSteps(grid:Data){
 const box=div()
 const d=modal('连接前检查|Connection checklist|接続前の確認',box)
 const protocols=keys(grid,'external')
 const steps=['选择协议|Select protocol|プロトコル選択','确认账号权限|Review access|権限を確認','外部目标|External destination|外部接続先','数据处理|Data handling|データの扱い','检查结果|Result|確認結果']
 let key=protocols[0]
 if(!key){box.append(hint(empty));return}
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
 div(title(protocol(key)),hint(status(grid[key])),hint('本次检查未创建连接。|This check does not create a connection.|接続は作成されていません。'))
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
}
