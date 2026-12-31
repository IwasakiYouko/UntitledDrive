// SPDX-License-Identifier: AGPL-3.0-only
import {api,id,type Data} from './api'
import {btn,card,closeText,div,field,h,hint,input,isUncertainResponse,lazyChunk,message,modal,row,select,t,title,toast,topErrorForm} from './ui'

const scenes:Data={
 login:'登录|Sign in|ログイン',
 register:'注册|Registration|登録',
 email:'发送邮件|Send email|メール送信',
 reset:'重置密码|Reset password|パスワード再設定',
 unlock:'访问加密分享|Unlock link|共有のロック解除'
}

const captchaProviderNames:Record<string,string>={
 local:'内置·计算验证（PoW / 图形）|Built-in verification (PoW / image)|内蔵認証（計算検証／画像）',
 turnstile:'Cloudflare Turnstile',
 hcaptcha:'hCaptcha',
 recaptcha:'Google reCAPTCHA',
 friendly:'Friendly Captcha',
 tencent:'腾讯云验证码|Tencent Captcha|Tencent Captcha',
 aliyun:'阿里云验证码 2.0|Alibaba Cloud Captcha 2.0|Alibaba Cloud Captcha 2.0',
 geetest:'极验 GeeTest v4|GeeTest v4|GeeTest v4'
}

const captchaGroupTitles:Array<{key:string;title:string}>=[
 {key:'international',title:'境外第三方渠道（S3 · 服务端回环配置）|International third-party channels (S3 · server loopback)|海外サードパーティ（S3・サーバー設定）'},
 {key:'domestic',title:'境内第三方渠道（S3 · 服务端回环配置）|Domestic third-party channels (S3 · server loopback)|国内サードパーティ（S3・サーバー設定）'}
]

export async function verification(routes:Data={},signal?:AbortSignal){
 const routeMap:Data=routes&&typeof routes==='object'&&!Array.isArray(routes)?routes:{}
 const [res,chMod]=await Promise.all([
  api('/admin/captcha','GET',undefined,signal),
  lazyChunk(()=>import('./channels'))
 ])
 if(signal?.aborted)return {routesBox:div(),checks:div(),apply:()=>{}}
 if(!res||typeof res!=='object'||!Array.isArray(res.items)){
  throw Error(t('人机验证渠道列表返回格式异常，请重试加载。|Captcha provider list response is invalid; please retry.|認証チャネル一覧の応答形式が不正です。再試行してください。'))
 }
 const providers:Data[]=res.items.filter((x:unknown)=>Boolean(x&&typeof x==='object'&&typeof (x as Data).id==='string'&&(x as Data).id.trim()))
 const cfgBool=(p?:Data):'yes'|'no'|'unknown'=>p&&Object.hasOwn(p,'configured')&&typeof p.configured==='boolean'?(p.configured?'yes':'no'):'unknown'
 const local='内置·计算验证（默认，不连接第三方）|Built-in local verification (default, no third-party calls)|内蔵ローカル認証（既定・外部通信なし）'
 const providerLabel=(pid:string)=>captchaProviderNames[pid]?t(captchaProviderNames[pid]):pid

 const runtimeOf=(p?:Data):{state:string;error?:string}=>{
  if(!p)return {state:'unconfigured'}
  const c=cfgBool(p)
  if(c==='unknown')return {state:'unknown'}
  return chMod.providerState(String(p.id),{configured:c==='yes',scriptUrl:typeof p.scriptUrl==='string'?p.scriptUrl:''})
 }
 const isSelectableNewState=(st:string)=>st==='ready'||st==='pending_load'||st==='loading'||st==='failed'
 const savedRouteOf=(scene:string)=>String(routeMap[scene]||'local')

 const stateTagFor=(st:string)=>{
  switch(st){
  case 'ready':return h('span','stateTag poolTag','✓ '+t('组件接口已加载，尚需校验|Widget API loaded, verification required|部品API読込済み・検証が必要'))
  case 'pending_load':return h('span','stateTag poolTag','◌ '+t('待加载（按需加载）|Ready to load on demand|待機中（オンデマンド読込）'))
  case 'loading':return h('span','stateTag warn poolTag','↻ '+t('组件加载中…|Loading widget…|読み込み中…'))
  case 'failed':return h('span','stateTag bad poolTag','! '+t('组件加载失败|Widget load failed|読み込み失敗'))
  case 'script_missing':return h('span','stateTag warn poolTag','! '+t('已配置 · 缺同源组件脚本|Configured · same-origin widget missing|設定済み・同一オリジン部品なし'))
  case 'unconfigured':return h('span','stateTag unknown poolTag','— '+t('未配置|Not configured|未設定'))
  default:return h('span','stateTag unknown poolTag','? '+t('状态未知|Status unknown|状態不明'))
  }
 }

 const routesBox=card(
  title('分场景验证|Verification by action|操作別認証'),
  hint('全新安装默认全部场景使用「内置·计算验证」（不连接外部服务）。已配置且具备同源按需脚本（待加载）或已注册可用组件的第三方渠道可直接选用；既无同源脚本又无可用组件的渠道禁止新选，以防用户无法完成验证（已有旧配置仍保留可读与切走，无关修改不会覆盖旧值）；校验失败严格拒绝，不静默降级。|Fresh installs default every action to built-in local verification (zero external calls). Configured providers that are ready or have a same-origin on-demand script (pending load) are selectable; providers with neither a same-origin script nor a ready widget cannot be newly selected so users are not locked out (existing saved routes remain readable, switchable, and preserved across unrelated edits). Failures always fail closed without silent downgrade.|新規インストール時はすべて内蔵ローカル認証です。利用可能または同一オリジン部品（待機中）のある設定済みチャネルは選択できます。部品・スクリプトの両方がないチャネルは新規選択できません（既存設定の閲覧・切替および無関係な保存での保持は維持されます）。失敗時は自動ダウングレードせず拒否します。')
 )
 const routeNoticeHost=div()

 const sceneSelects:Record<string,HTMLSelectElement>={}
 const previewList=h('ul','stack')
 const renderPreview=()=>{
  const nodes:HTMLElement[]=[]
  const legacyMissingScenes:string[]=[]
  for(const [scene,label] of Object.entries(scenes)){
   const cur=sceneSelects[scene]?.value||savedRouteOf(scene)
   const prov=providers.find(p=>p.id===cur)
   const st=cur==='local'?'local':runtimeOf(prov).state
   if(cur!=='local'&&st==='script_missing')legacyMissingScenes.push(`${t(label)}（${providerLabel(cur)}）`)
   const badge=cur==='local'
    ?h('span','stateTag poolTag','✓ '+t('内置默认（S2）|Built-in default (S2)|内蔵既定（S2）'))
    :stateTagFor(st)
   nodes.push(h('li','row',h('strong','',t(label)),h('span','wrap',providerLabel(cur)),badge))
  }
  previewList.replaceChildren(...nodes)
  const notices:HTMLElement[]=[]
  const anyScriptMissing=providers.some(p=>!['local','image'].includes(String(p.id))&&runtimeOf(p).state==='script_missing')
  if(legacyMissingScenes.length){
   const n=h('p','envNotice wrap',t('! 当前已有场景绑定了缺少同源前端组件的渠道：|! Saved scene(s) currently reference a channel missing a same-origin frontend widget: |! 既存のシーンに同一オリジン部品のないチャネルが割り当てられています：')+legacyMissingScenes.join('、')+'。'+t('为兼容旧配置，未改动该场景的保存不会覆盖原值；为避免普通用户无法完成验证，请在服务器 DRIVE_CAPTCHA 为该渠道补配同源 scriptUrl（相对路径如 /captcha/xxx.js），或将其切换为「内置·计算验证」或其他已就绪/待加载渠道。|For compatibility, unrelated saves will preserve this value; to avoid blocking users, add a same-origin scriptUrl (e.g. /captcha/xxx.js) in server DRIVE_CAPTCHA or switch the scene to built-in or a ready/pending-load channel.|互換性のため無関係な保存では既存値を保持しますが、ユーザーが認証できなくなるのを防ぐためサーバーの DRIVE_CAPTCHA に同一オリジンの scriptUrl を設定するか、内蔵または利用可能／待機中のチャネルへ切り替えてください。'))
   n.setAttribute('role','status')
   notices.push(n)
  }else if(anyScriptMissing){
   notices.push(hint('部分渠道已在服务端配置回环密钥但缺少同源前端脚本（scriptUrl）且页面未注册官方组件：这些渠道暂不可新选为场景验证，请先在服务器 DRIVE_CAPTCHA 补配同源相对路径 scriptUrl（如 /captcha/xxx.js）后再选用，下方仍可手动测试后端校验接口。|Some server-configured channels lack both a same-origin scriptUrl and a loaded widget, so they cannot be newly selected for scenes yet. Configure a same-origin scriptUrl (e.g. /captcha/xxx.js) in server DRIVE_CAPTCHA first; backend manual token testing remains available below.|一部チャネルはサーバー設定済みですが同一オリジン scriptUrl と登録済み部品の両方がないため新規選択できません。先にサーバーの DRIVE_CAPTCHA に同一オリジンの scriptUrl を設定してください（下のサーバー手動テストは利用可能です）。'))
  }
  routeNoticeHost.replaceChildren(...notices)
 }

 const syncSelectOptions=(useSaved=false)=>{
  for(const [scene] of Object.entries(scenes)){
   const sel=sceneSelects[scene]
   if(!sel)continue
   const savedVal=savedRouteOf(scene)
   const curVal=useSaved?savedVal:(sel.value||savedVal)
   const opts:Record<string,string>={local}
   for(const p of providers){
    const pid=String(p.id)
    if(pid==='local'||pid==='image')continue
    const rt=runtimeOf(p)
    if(rt.state==='ready'){
     opts[pid]=providerLabel(pid)+' · '+t('组件已加载|Widget loaded|部品読込済み')
    }else if(rt.state==='pending_load'){
     opts[pid]=providerLabel(pid)+' · '+t('待加载|On demand|オンデマンド')
    }else if(rt.state==='loading'){
     opts[pid]=providerLabel(pid)+' · '+t('加载中|Loading|読込中')
    }else if(rt.state==='failed'){
     opts[pid]=providerLabel(pid)+' · '+t('加载失败（可重试）|Load failed (retry)|読込失敗（再試行可）')
    }
   }
   if(savedVal!=='local'&&!opts[savedVal]){
    const rt=runtimeOf(providers.find(p=>p.id===savedVal))
    const suffix=rt.state==='script_missing'
     ?'当前已保存 · 缺同源脚本（建议补配或切走）|Saved · missing local script (fix or switch)|保存済み・部品なし（補完または切替推奨）'
     :rt.state==='unknown'
      ?'当前已保存 · 状态未知|Saved · status unknown|保存済み・状態不明'
      :'当前已保存 · 未配置|Saved · not configured|保存済み・未設定'
    opts[savedVal]=providerLabel(savedVal)+' · '+t(suffix)
   }
   const effectiveVal=Object.hasOwn(opts,curVal)?curVal:(Object.hasOwn(opts,savedVal)?savedVal:'local')
   sel.replaceChildren()
   for(const [val,txt] of Object.entries(opts)){
    const o=h('option','',val==='local'?t(txt):txt)
    o.value=val
    if(val===effectiveVal)o.selected=true
    sel.append(o)
   }
  }
  renderPreview()
 }

 for(const [scene,label] of Object.entries(scenes)){
  const selected=String(routeMap[scene]||'local')
  const sel=select('scene.'+scene,{local},selected)
  sel.addEventListener('change',renderPreview)
  sceneSelects[scene]=sel
  routesBox.append(field(label,sel))
 }

 const checksHost=div()
 const checks=card(
  title('人机验证渠道清单、按需预览与连通测试|Verification channels, on-demand preview & testing|認証チャネル一覧・プレビューとテスト'),
  hint('密钥、端点与脚本路径仅在服务器环境变量（DRIVE_CAPTCHA）管理，浏览器不保存也不回显密钥。遵循现行 CSP（script-src \'self\'）与回环隔离：仅允许同源相对脚本路径，未放开未准入外部 CDN；地区多渠道链、5 分钟健康巡检与真机验证保留待决。|Secrets, endpoints, and script paths are managed server-side only (DRIVE_CAPTCHA) and never echoed to the browser. Strictly follows CSP (script-src \'self\') and loopback isolation: only same-origin relative script paths are loaded (external CDN allowlisting, regional chains, 5-min health checks, and real-device verification remain pending).|秘密鍵とエンドポイントはサーバー（DRIVE_CAPTCHA）のみで管理し、現行CSP（script-src \'self\'）に従い同一オリジン部品のみオンデマンド読込します（外部CDN・地域チェーン・実機検証は保留中）。'),
  row(
   h('strong','',t(captchaProviderNames.local)),
   h('span','stateTag poolTag','✓ '+t('内置可用（S2 / S1）|Built-in ready (S2 / S1)|内蔵利用可能（S2 / S1）')),
   h('small','muted wrap',t('无需外网或密钥，全新安装默认兜底渠道。|No external network or keys required; default fallback on fresh installs.|外部通信・鍵不要。新規インストール時の既定チャネルです。')),
   h('small','muted wrap',t('出现图形验证码时，用户可选择「计算验证」，由设备完成计算，无需辨认图片中的字符。|When an image challenge appears, users can select “Use automatic check” to let their device do the calculation. They don’t need to read the characters in the image.|画像認証が表示されたら、利用者は「自動認証」を選べます。端末が計算するため、画像の文字を読み取る必要はありません。'))
  ),
  checksHost
 )

 let activePanel:HTMLDialogElement|null=null
 signal?.addEventListener('abort',()=>{
  if(activePanel?.open)activePanel.close()
  activePanel=null
 },{once:true})

 const reasonLabel=(r:string)=>{
  if(r==='timeout')return t('后端校验超时（3 秒 fail-closed）|Server verification timed out (3s fail-closed)|サーバー検証がタイムアウトしました（3秒・フェイルクローズ）')
  if(r==='upstream_error')return t('回环校验服务不可达或返回异常|Loopback verify endpoint unreachable or invalid response|検証エンドポイントに接続できないか応答が不正です')
  return t('后端校验未通过（已拒绝）|Server verification rejected the token|サーバー検証で拒否されました')
 }

 const openPreviewAndTest=(p:Data,triggerBtn:HTMLButtonElement):void=>{
  if(signal?.aborted)return
  if(activePanel?.open)activePanel.close()
  const pid=String(p.id)
  const siteKey=String(p.siteKey||'')
  const scriptUrl=typeof p.scriptUrl==='string'?p.scriptUrl:''
  const prefix=typeof p.prefix==='string'?p.prefix:''
  const dlgCtrl=new AbortController()
  const statusEl=h('p','muted wrap','')
  statusEl.setAttribute('role','status')
  const alertEl=h('p','error wrap','')
  alertEl.setAttribute('role','alert')
  alertEl.hidden=true
  const mountHost=div()
  let runInFlight=false
  let testCtrl:AbortController|null=null

  const submitServerVerify=async(payload:Data):Promise<Data|null>=>{
   testCtrl?.abort()
   const ctrl=new AbortController()
   testCtrl=ctrl
   try{
    const result=await api('/admin/captcha/'+id(pid)+'/test','POST',payload,ctrl.signal)
    if(signal?.aborted||ctrl.signal.aborted||!panel.open)return null
    if(!result||typeof result!=='object'||typeof result.ok!=='boolean'){
     throw Error(t('服务器未返回有效的验证结果，本次测试结果未知（不代表已通过）；请核实后端日志后再试。|Server did not return a valid verification result; outcome is unknown (not verified).|有効な検証結果が返されずテスト結果は不明です。'))
    }
    return result
   }catch(e){
    if(signal?.aborted||ctrl.signal.aborted||!panel.open)return null
    if(isUncertainResponse(e)){
     throw Error(t('未收到服务器完整响应，本次验证测试结果未知（不代表已通过或未通过）；单次测试响应可能已失效，请重新获取后再测试。|Incomplete server response; test outcome is unknown.|完全な応答を受信できずテスト結果は不明です。'))
    }
    throw e
   }finally{
    if(testCtrl===ctrl)testCtrl=null
   }
  }

  const runWidgetPreview=async(forceRetry:boolean):Promise<void>=>{
   if(runInFlight||testCtrl||signal?.aborted||dlgCtrl.signal.aborted||!panel.open)return
   runInFlight=true
   alertEl.hidden=true
   alertEl.textContent=''
   mountHost.replaceChildren()
   previewBtn.disabled=true
   manualDetails.inert=true
   retryWidgetBtn.hidden=true
   try{
    const {proof,finish}=await chMod.externalChallenge(mountHost,pid,siteKey,'test',120,{
     scriptUrl,
     prefix,
     closeTarget:panel,
     signal:dlgCtrl.signal,
     forceRetry,
     onStatus:msg=>{statusEl.textContent=msg}
    })
    let verifyRes:Data|null=null,delivered=true
    try{
     if(signal?.aborted||dlgCtrl.signal.aborted||!panel.open)return
     statusEl.textContent=t('前端组件已输出令牌，正在调用后端校验接口…|Widget returned a token; verifying with backend…|フロント部品からトークンを取得しました。サーバー検証中…')
     const {answer,...extraFields}=proof
     verifyRes=await submitServerVerify({token:answer,...extraFields})
    }finally{if(finish)delivered=await finish(verifyRes?.ok===true&&panel.open&&!signal?.aborted)}
    if(!verifyRes||!panel.open||signal?.aborted)return
    if(!delivered)throw Error(t('验证组件已失效，请重新测试。|Verification widget expired. Test again.|認証部品の有効期限が切れました。再テストしてください。'))
    renderChannelList()
    syncSelectOptions()
    if(verifyRes.ok===true){
     statusEl.textContent=t('✓ 前端组件挂载与后端校验均已通过（模拟/同源组件结果不代替真实厂商真机联调）。|✓ Widget mount and backend verification passed (synthetic/local widget test does not substitute for real vendor verification).|✓ コンポーネント表示とサーバー検証に合格しました（実機・本番検証の代替ではありません）。')
     toast(providerLabel(pid)+' · '+t('验证通过|Verified|認証成功'))
    }else{
     alertEl.textContent=reasonLabel(String(verifyRes.reason||'rejected'))
     alertEl.hidden=false
     statusEl.textContent=''
     retryWidgetBtn.hidden=false
     retryWidgetBtn.focus({preventScroll:true})
    }
   }catch(e){
    if(signal?.aborted||dlgCtrl.signal.aborted||!panel.open)return
    renderChannelList()
    syncSelectOptions()
    alertEl.textContent=message(e)
    alertEl.hidden=false
    statusEl.textContent=''
    retryWidgetBtn.hidden=false
    retryWidgetBtn.focus({preventScroll:true})
   }finally{
    runInFlight=false
    manualDetails.inert=false
    if(previewBtn.isConnected)previewBtn.disabled=!canWidget
   }
  }

  const canWidget=chMod.isProviderReady(pid)||chMod.isAllowedLocalScriptUrl(scriptUrl)
  const previewBtn:HTMLButtonElement=btn(
   canWidget?'加载组件并执行预览测试|Load widget & run preview test|部品を読み込んでプレビューテスト':'当前缺少同源脚本路径（无法前端挂载）|Same-origin widget script missing|同一オリジン部品パス未設定',
   ()=>void runWidgetPreview(false),
   'primary'
  )
  previewBtn.disabled=!canWidget
  const retryWidgetBtn:HTMLButtonElement=btn('同页重试加载与验证|Retry widget load & check|同一ページで再試行',()=>void runWidgetPreview(true),'outline')
  retryWidgetBtn.hidden=true

  const token=input('token','password');token.autocomplete='off'
  const extra=pid==='tencent'?['randstr']:pid==='geetest'?['lotNumber','captchaOutput','genTime']:[]
  const extraInputs=extra.map(k=>{const el=input(k,'password');el.autocomplete='off';return el})
  const manualDetails=h('details','userDetails',
   h('summary','',t('手动提交单次测试令牌（仅测后端校验接口）|Manual single-use token test (backend verify only)|手動トークンテスト（サーバー検証のみ）')),
   hint('提交模拟服务或厂商生成的单次测试响应；切勿输入密钥。|Submit a single-use test response; never enter private keys.|使い捨てテスト応答を入力してください。秘密鍵は入力しないでください。'),
   topErrorForm('提交后端校验|Verify on server|サーバー検証を実行',async v=>{
    if(runInFlight||testCtrl||signal?.aborted||!panel.open)return
    previewBtn.disabled=true
    retryWidgetBtn.disabled=true
    token.value=''
    for(const ei of extraInputs)ei.value=''
    let result:Data|null=null
    try{result=await submitServerVerify(v)}finally{
     previewBtn.disabled=!canWidget
     retryWidgetBtn.disabled=false
    }
    if(!result)return
    if(result.ok!==true)throw Error(reasonLabel(String(result.reason||'rejected')))
    toast(providerLabel(pid)+' · '+t('后端校验通过|Server verification passed|サーバー検証成功'))
   },field('测试响应|Test response|テスト応答',token,true),...extra.map((k,i)=>field(k,extraInputs[i],true)))
  )

  const closeBtn:HTMLButtonElement=btn(closeText,()=>panel.close(),'end outline')
  const panel:HTMLDialogElement=modal(
   providerLabel(pid)+' · '+t('预览与连通测试|Preview & verification test|プレビュー・検証テスト'),
   hint(canWidget
    ?'点击下方按钮将在本弹窗内按需加载同源组件、挂载交互界面并向后端发起一次真实校验；关闭弹窗会自动销毁组件。|Click below to load the same-origin widget on demand inside this dialog, mount it, and verify once with the backend; closing destroys the widget cleanly.|下のボタンで同一オリジン部品をオンデマンド読込し検証を実行します。閉じると部品は破棄されます。'
    :'服务端已配置回环校验端点，但尚未在 DRIVE_CAPTCHA 提供同源 scriptUrl（按现行 CSP 不自动引入未准入外网脚本）。你仍可展开下方表单测试后端校验。|Backend loopback verify endpoint is configured, but no same-origin scriptUrl is set in DRIVE_CAPTCHA (external CDN scripts are blocked under current CSP). You can still test backend verification below.|サーバー検証先は設定済みですが同一オリジン scriptUrl が未設定です。下の手動テストでサーバー検証は確認できます。'),
   row(previewBtn,retryWidgetBtn),
   statusEl,
   alertEl,
   mountHost,
   manualDetails,
   row(closeBtn)
  )
  activePanel=panel
  panel.dataset.customFocus='1'
  panel.addEventListener('close',()=>{
   dlgCtrl.abort()
   testCtrl?.abort();testCtrl=null
   if(activePanel!==panel||signal?.aborted)return
   activePanel=null
   renderChannelList()
   syncSelectOptions()
   if(!signal?.aborted&&!document.querySelector('dialog[open]')){
    const nextTrigger=checksHost.querySelector<HTMLButtonElement>(`button[data-captcha-test="${pid}"]`)
    if(nextTrigger?.isConnected)nextTrigger.focus({preventScroll:true})
    else if(triggerBtn.isConnected)triggerBtn.focus({preventScroll:true})
   }
  },{once:true})
 }

 const groupOf=(p:Data)=>{
  const g=String(p.group||'')
  if(g==='international'||g==='domestic')return g
  return ['tencent','aliyun','geetest'].includes(String(p.id||''))?'domestic':'international'
 }
 const renderChannelList=():void=>{
  const blocks:HTMLElement[]=[]
  const extProviders=providers.filter(p=>!['image','local'].includes(String(p.id)))
  for(const grp of captchaGroupTitles){
   const gItems=extProviders.filter(p=>groupOf(p)===grp.key)
   if(!gItems.length)continue
   blocks.push(h('div','stack',
    h('strong','',t(grp.title)),
    ...gItems.map(p=>{
     const pid=String(p.id)
     const rt=runtimeOf(p)
     const isCfg=cfgBool(p)==='yes'
     const verBadge=h('span','stateTag warn poolTag','! '+t('真机验证：未验证|Real-device: Unverified|実機検証：未検証'))
     const actions:HTMLElement[]=[]
     if(isCfg){
      const testBtn:HTMLButtonElement=btn('预览与测试|Preview & test|プレビュー・テスト',()=>openPreviewAndTest(p,testBtn),'outline')
      testBtn.dataset.captchaTest=pid
      testBtn.setAttribute('aria-label',`${t('预览与测试|Preview & test|プレビュー・テスト')}：${providerLabel(pid)}`)
      actions.push(testBtn)
      if(rt.state==='failed'&&chMod.isAllowedLocalScriptUrl(p.scriptUrl)){
       const retryBtn:HTMLButtonElement=btn('重试加载组件|Retry widget load|部品を再読込',async()=>{
        if(signal?.aborted)return
        const wasFocused=document.activeElement===retryBtn
        retryBtn.disabled=true
        try{
         await chMod.ensureProviderLoaded(pid,String(p.scriptUrl),{forceRetry:true,signal})
         if(signal?.aborted)return
         toast(providerLabel(pid)+' · '+t('组件加载成功|Widget loaded|部品を読み込みました'))
        }catch(e){
         if(!signal?.aborted)toast(providerLabel(pid)+' · '+message(e),true)
        }finally{
         if(!signal?.aborted){
          const hadFocus=wasFocused&&(document.activeElement===retryBtn||document.activeElement===document.body)
          renderChannelList();syncSelectOptions()
          if(hadFocus&&!document.querySelector('dialog[open]')){
           checksHost.querySelector<HTMLButtonElement>(`button[data-captcha-test="${pid}"]`)?.focus({preventScroll:true})
          }
         }
        }
       },'outline')
       retryBtn.setAttribute('aria-label',retryBtn.textContent+' · '+providerLabel(pid))
       actions.push(retryBtn)
      }
     }
     const metaParts=[
      `${t('强度|Strength|強度')}：${String(p.strength||'S3')}`,
      isCfg&&p.scriptUrl?`${t('同源组件脚本|Same-origin script|同一オリジン部品')}：${String(p.scriptUrl)}`:'',
      rt.state==='script_missing'?t('暂不可新选：请在服务器 DRIVE_CAPTCHA 补配同源相对路径 scriptUrl（如 /captcha/xxx.js）或预注册官方组件|Cannot be newly selected yet: configure a same-origin scriptUrl (e.g. /captcha/xxx.js) in server DRIVE_CAPTCHA or register the official widget|新規選択不可：サーバー DRIVE_CAPTCHA に同一オリジンの scriptUrl を設定するか公式部品を登録してください'):'',
      rt.state==='failed'&&rt.error?rt.error:''
     ].filter(Boolean)
     return h('div','providerCard stack',
      row(h('strong','wrap',`${providerLabel(pid)} (${pid})`),stateTagFor(rt.state),verBadge,...actions),
      metaParts.length?h('small','muted wrap',metaParts.join(' · ')):null
     )
    })
   ))
  }
  checksHost.replaceChildren(...blocks)
 }

 renderChannelList()
 syncSelectOptions(true)
 routesBox.append(routeNoticeHost,h('div','siteReadOnlyBox stack',
  h('strong','',t('当前草稿生效预览（只读）|Draft routing preview (read-only)|現在の下書きプレビュー（読み取り専用）')),
  previewList
 ))

 return {routesBox,checks,apply:(v:Data)=>{
  v.routes={}
  for(const [scene,label] of Object.entries(scenes)){
   const chosen=String(v['scene.'+scene]||'local')
   const savedVal=savedRouteOf(scene)
   if(chosen!=='local'&&chosen!==savedVal){
    const prov=providers.find(p=>p.id===chosen)
    const st=runtimeOf(prov).state
    if(!isSelectableNewState(st)){
     if(st==='script_missing'){
      throw Error(`${t(label)}（${providerLabel(chosen)}）：${t('该渠道缺少同源前端组件脚本（scriptUrl）且页面未注册官方组件，无法新保存为场景验证，否则普通用户将无法完成验证；请先在服务器 DRIVE_CAPTCHA 补配同源 scriptUrl 或改选「内置·计算验证」及其他可用/待加载渠道。|This provider has neither a same-origin widget script (scriptUrl) nor a registered widget, so it cannot be newly saved (users would be unable to complete verification). Configure a same-origin scriptUrl in server DRIVE_CAPTCHA or select built-in or another ready/pending-load channel.|同一オリジン部品（scriptUrl）も登録済みコンポーネントもないため新規保存できません（ユーザーが認証できなくなります）。サーバーの DRIVE_CAPTCHA に同一オリジン scriptUrl を設定するか、内蔵または利用可能／待機中のチャネルを選択してください。')}`)
     }
     throw Error(`${t(label)}（${providerLabel(chosen)}）：${t('该渠道当前未就绪或未配置，无法新保存为场景验证；请选择「内置·计算验证」或已就绪/待加载渠道。|This channel is not configured or unavailable and cannot be newly saved; choose built-in or a ready/pending-load channel.|このチャネルは未設定または利用不可のため新規保存できません。内蔵または利用可能／待機中のチャネルを選択してください。')}`)
    }
   }
   v.routes[scene]=chosen
   delete v['scene.'+scene]
  }
 }}
}
