// SPDX-License-Identifier: AGPL-3.0-only
import {id,post,type Data} from './api'
import {btn,card,copyStrict,date,div,fail,field,h,hint,row,t,title,toast} from './ui'

export function providersCatalogPanel(
 res:Data,
 enabledGetter:()=>boolean,
 authMod:{providerName:(k:string,fallback?:string)=>string;renderProviderButtons:(providers:Data[],opts?:{preview?:boolean;onPick?:(providerId:string)=>unknown;divider?:string;action?:'login'|'register'|'invite';inWeChat?:boolean;signal?:AbortSignal})=>HTMLElement|null},
 opsMod:{parseEmailDomainsText:(raw:string)=>string[];normalizeEmailDomain:(raw:string)=>string|null;maxEmailDomainWhitelistEntries:number},
 onDraftChange:()=>void,
 signal?:AbortSignal
){
 const hasCatalog=Array.isArray(res.providerCatalog)
 const rawItems:Data[]=hasCatalog?res.providerCatalog:[]
 type ProviderDraft={
  id:string;name:string;group:string;configSource:string;callbackPath:string;
  environments:string[];qualificationNote:string;configured:boolean;
  testPassed:boolean;testedAt:string;lastTestPreview:Data|null;
  wechatUnionConfigured?:boolean;supportsEmailDomains:boolean;
  enabled:boolean;displayName:string;order:number;region:'domestic'|'international'|'all';
  allowRegister:boolean;emailDomainsText:string;
 }
 const drafts:ProviderDraft[]=rawItems.map((p,idx)=>{
  const pid=String(p.id||'')
  const regRaw=String(p.region||'all')
  const region:ProviderDraft['region']=(regRaw==='domestic'||regRaw==='international'||regRaw==='all')?regRaw:'all'
  const defName=String(p.name||pid)
  const curDisp=String(p.displayName||'').trim()
  return {
   id:pid,
   name:defName,
   group:String(p.group||''),
   configSource:String(p.configSource||''),
   callbackPath:String(p.callbackPath||('/api/v1/auth/'+pid+'/callback')),
   environments:Array.isArray(p.environments)?(p.environments as unknown[]).map(String):[],
   qualificationNote:String(p.qualificationNote||''),
   configured:p.configured===true,
   testPassed:p.testPassed===true,
   testedAt:String(p.testedAt||''),
   lastTestPreview:p.lastTestPreview&&typeof p.lastTestPreview==='object'?(p.lastTestPreview as Data):null,
   wechatUnionConfigured:typeof p.wechatUnionConfigured==='boolean'?p.wechatUnionConfigured:undefined,
   supportsEmailDomains:p.supportsEmailDomains===true,
   enabled:p.providerEnabled===true,
   displayName:curDisp&&curDisp!==defName?curDisp:'',
   order:typeof p.order==='number'&&Number.isSafeInteger(p.order)?p.order:(idx+1)*10,
   region,
   allowRegister:p.allowRegister===true,
   emailDomainsText:Array.isArray(p.emailDomains)?(p.emailDomains as unknown[]).map(String).join('\n'):''
  }
 })
 const groups:Array<{key:string; title:string}>=[
  {key:'generic',title:'通用 OAuth2 / OIDC|Generic OAuth2 / OIDC|汎用 OAuth2 / OIDC'},
  {key:'international',title:'境外提供方（Google / Microsoft / GitHub / Apple，服务端回环配置）|International providers (Google / Microsoft / GitHub / Apple, server loopback)|国外プロバイダー（Google・Microsoft・GitHub・Apple、サーバー設定）'},
  {key:'domestic',title:'境内提供方（微信 / QQ / 支付宝，服务端回环配置）|Domestic providers (WeChat / QQ / Alipay, server loopback)|国内プロバイダー（WeChat・QQ・Alipay、サーバー設定）'}
 ]
 const qualNotes:Record<string,string>={
  loopback_test_only:'仅支持服务器本地回环地址配置（DRIVE_OAUTH_BASE），尚未完成公网与真机测试。|Configured via server loopback address only (DRIVE_OAUTH_BASE); not verified on external networks or real devices.|サーバーのローカルループバック設定（DRIVE_OAUTH_BASE）専用です。外部環境・実機では未検証です。',
  google_oauth_verification:'需在服务器通过 DRIVE_VENDORS 配置并完成 Google OAuth 应用审核（公开使用前仅限测试用户）；当前限本地回环，尚未完成真机验证。|Configure via server DRIVE_VENDORS and complete Google OAuth verification before public use; loopback-only and not verified on real devices.|サーバー（DRIVE_VENDORS）設定と Google OAuth 審査が必要です。現在はローカルループバック専用・実機未検証です。',
  external_qualification_required:'需在服务器通过 DRIVE_VENDORS 配置并具备相应外部开发者资质；当前限本地回环，尚未完成真机验证。|Requires server-side DRIVE_VENDORS configuration and provider credentials; loopback-only and not verified on real devices.|サーバー側（DRIVE_VENDORS）の設定と外部開発者資格が必要です。現在はローカルループバック専用・実機未検証です。',
  apple_app_store_prerequisite:'Apple 登录按官方政策需关联已上架 App Store 的应用；尚未完成资质核验与真机验证。|Sign in with Apple requires an associated App Store app under Apple policy; not verified on real devices.|Apple サインインには公式ポリシー上 App Store 公開アプリとの紐付けが必要です。実機では未検証です。'
 }
 const envLabels:Record<string,string>={
  desktop:'桌面浏览器|Desktop|デスクトップ',
  mobile:'手机浏览器|Mobile|モバイル',
  wechat_in:'微信内置浏览器|WeChat in-app|WeChat内'
 }
 const regionChoices:Record<string,string>={
  all:'全部地区|All regions|すべての地域',
  international:'境外|International|海外',
  domestic:'境内|Domestic|国内'
 }

 const testedParam=(()=>{
  try{
   const hq=location.hash.includes('?')?location.hash.slice(location.hash.indexOf('?')+1):''
   return new URLSearchParams(hq||location.search).get('tested')||''
  }catch{return ''}
 })()

 const listHost=div()
 const previewHost=div()
 const revokeSessionsEl=h('input')
 revokeSessionsEl.type='checkbox'
 revokeSessionsEl.checked=true
 const revokeRow=field('停用已启用渠道时同时注销通过该渠道登录的会话|Sign out existing sessions when disabling an individual provider|個別プロバイダー無効化時に該当セッションも終了する',revokeSessionsEl)

 let envMode:'desktop'|'mobile'|'wechat_in'='desktop'
 const envBtns:Record<'desktop'|'mobile'|'wechat_in',HTMLButtonElement>={
  desktop:btn('桌面浏览器|Desktop browser|デスクトップ',()=>{envMode='desktop';renderPreview()},'outline'),
  mobile:btn('手机浏览器|Mobile browser|モバイル',()=>{envMode='mobile';renderPreview()},'outline'),
  wechat_in:btn('微信内置浏览器|WeChat in-app|WeChat内ブラウザ',()=>{envMode='wechat_in';renderPreview()},'outline')
 }

 const regStatusText=()=>{
  const gOn=enabledGetter()
  if(!gOn)return t('快捷登录当前已关闭（邀请与自动建号均不可用）。|Third-party sign-in is disabled (both invite and auto-registration are inactive).|外部ログインは現在無効です（招待登録・自動作成とも利用不可）。')
  if(typeof res.publicRegistration!=='boolean'||typeof res.oauthAutoRegister!=='boolean'){
   return t('! 注册联动状态未知（响应缺少公开注册或第三方自动建号字段），请刷新核实。|! Registration linkage status is unknown (response omitted publicRegistration or oauthAutoRegister); refresh to verify.|! 登録連携状態が不明です（公開登録または自動作成フィールドが欠落しています）。更新して確認してください。')
  }
  const pubReg=res.publicRegistration
  const autoReg=res.oauthAutoRegister
  const enabledAllowReg=drafts.some(d=>d.configured&&d.enabled&&d.allowRegister)
  if(pubReg&&autoReg&&enabledAllowReg)return t('当前草稿：已同时开启「公开注册」「第三方首次登录自动建号」及至少一个渠道的「允许公开注册」，未绑定普通用户首次登录可经欢迎确认页同意条款并通过人机验证后创建新账号（不自动合并已有账号，遵守注册审核与普通用户二次验证要求）。|Draft active: Public registration, third-party auto-register, and at least one provider’s Allow registration are ON. Unbound standard users can confirm details, accept Terms, and pass verification to create a new account (never auto-merged).|現在の下書き：公開登録・初回自動作成・1つ以上のプロバイダーの登録許可がすべて有効です（自動統合なし）。')
  if(pubReg&&autoReg)return t('当前生效：已开启「公开注册」与「第三方首次登录自动建号」，但尚未为任何已启用渠道勾选「允许公开注册」，公开未绑定访客仍须先用本地账号登录绑定或使用邀请链接。|Public registration and third-party auto-register are ON, but no enabled provider has Allow public registration checked yet; unbound visitors still require local linking or an invite link.|公開登録と自動作成は有効ですが、登録を許可した有効チャネルがないため招待・既存連携のみ有効です。')
  if(autoReg&&!pubReg)return t('当前生效：已在「登录与账号」开启「第三方首次登录自动建号」，但「公开注册」处于关闭状态，当前仍保持邀请制（仅持有有效邀请链接的访客可使用快捷登录注册）。|Active: Auto-register on first third-party sign-in is enabled in Sign-in policy, but Public registration is OFF, so invite-only access remains enforced (only visitors with a valid invite link can register via third-party sign-in).|現在の適用：「ログイン設定」で自動作成が有効ですが「公開登録」が無効のため招待制が維持されます（有効な招待リンクを持つ訪問者のみ外部アカウントで登録可能）。')
  return t('当前生效：仅限已绑定普通用户登录或持有效邀请链接注册；未绑定访客直接登录将提示先用本地账号绑定。如需开放公开首次登录自动建号，请在「登录与账号」同时开启「公开注册」与「第三方首次登录自动建号」，并在下方为对应渠道勾选「允许公开注册」。|Active: linked standard users and valid invite links only; unbound visitors are asked to sign in locally first and link in Settings. To allow public sign-up, enable both Public registration and Auto-register in Sign-in policy, then check Allow public registration on each provider below.|現在の適用：連携済み一般ユーザーおよび有効な招待リンクのみ対象です。公開自動作成を行う場合は「ログイン設定」と下の各プロバイダーの登録許可を有効にしてください。')
 }
 const regStatusEl=h('p','envNotice wrap',regStatusText())

 const sortedDrafts=()=>[...drafts].sort((a,b)=>a.order-b.order||rawItems.findIndex(x=>String(x.id)===a.id)-rawItems.findIndex(x=>String(x.id)===b.id))

 const renderPreview=()=>{
  regStatusEl.textContent=regStatusText()
  const globalOn=enabledGetter()
  for(const k of ['desktop','mobile','wechat_in'] as const){
   envBtns[k].className=envMode===k?'primary':'outline'
   envBtns[k].setAttribute('aria-pressed',String(envMode===k))
  }
  if(!hasCatalog){
   previewHost.replaceChildren(div(h('div','providerPreviewFrame stack',h('p','muted providerPreviewEmpty',t('? 渠道清单暂不可用，无法生成登录页按钮预览。|? Provider catalog unavailable; cannot preview sign-in buttons.|? チャネル一覧を取得できないためプレビューを表示できません。')))))
   return
  }
  const visibleForEnv=sortedDrafts().filter(d=>{
   if(!globalOn||!d.configured||!d.enabled)return false
   return d.environments.includes(envMode)
  }).map(d=>({id:d.id,name:d.name,displayName:d.displayName||d.name,enabled:true}))
  const renderedBtns=authMod.renderProviderButtons(visibleForEnv,{preview:true,action:'login',inWeChat:envMode==='wechat_in'})
  previewHost.replaceChildren(
   renderedBtns
    ?div(
      h('div','providerPreviewFrame stack',renderedBtns),
      hint('上方效果与实际登录页保持一致（按当前排序展示，窄屏自动单列，iOS/macOS 访问时 Apple 自动排在首位）。预览按钮点击不会发起外部授权。|Matches the actual sign-in page in current order (stacks into one column on narrow screens; Apple appears first on iOS/macOS). Preview buttons do not start external sign-in.|現在の並び順で実際のログイン画面と一致します（狭幅では1列、iOS/macOS では Apple が先頭）。プレビューでは外部認証を開始しません。')
     )
    :div(
      h('div','providerPreviewFrame stack',h('p','muted providerPreviewEmpty',t('密码登录表单下方无快捷登录区域|No third-party sign-in section below password form|パスワードフォーム下に外部ログイン欄なし'))),
      hint('访客当前看不到任何快捷登录按钮：该环境下暂无已配置且启用的入口，实际登录页不会显示快捷登录区或提示语（此说明仅在管理后台显示）。|Visitors currently see no quick sign-in buttons: no enabled providers apply to this environment, so the sign-in page shows no quick sign-in section or notice (this note is admin-only).|訪問者には現在外部ログインボタンが表示されません。この環境で有効な方式がないため、ログイン画面には外部ログイン欄や案内を表示しません（この注記は管理画面専用）。')
     )
  )
 }

 const statusBadgeFor=(d:ProviderDraft)=>{
  const globalOn=enabledGetter()
  if(!d.configured)return h('span','stateTag unknown poolTag','— '+t('未配置|Not configured|未設定'))
  if(globalOn&&d.enabled)return h('span','stateTag poolTag','● '+t('已启用（未实测）|Enabled (unverified)|有効（未検証）'))
  if(d.enabled)return h('span','stateTag warn poolTag','○ '+t('渠道已开（总开关未开）|Enabled (master off)|個別有効（全体無効）'))
  if(d.testPassed)return h('span','stateTag poolTag','✓ '+t('已测试未启用|Tested (disabled)|テスト済み・無効'))
  return h('span','stateTag warn poolTag','○ '+t('已配置未测试|Configured (untested)|設定済み・未テスト'))
 }

 const cardStatusRefs=new Map<string,HTMLElement>()
 const syncBadges=()=>{
  for(const d of drafts){
   const host=cardStatusRefs.get(d.id)
   if(host)host.replaceChildren(statusBadgeFor(d))
  }
  renderPreview()
 }

 let testingPid=''
 const renderCards=(focusTarget?:{pid:string;role:'up'|'down'})=>{
  cardStatusRefs.clear()
  if(!hasCatalog){
   const miss=h('p','envNotice wrap',t('? 快捷登录渠道清单数据缺失（状态未知），请刷新重试。|? Third-party provider catalog is missing (status unknown); refresh to retry.|? 外部ログインチャネル一覧が欠落しています（状態不明）。更新して再試行してください。'))
   miss.role='alert'
   listHost.replaceChildren(card(miss))
   renderPreview()
   return
  }
  const ordered=sortedDrafts()
  const moveDraft=(pid:string,dir:-1|1)=>{
   const idx=ordered.findIndex(x=>x.id===pid)
   const target=idx+dir
   if(idx<0||target<0||target>=ordered.length)return
   const a=ordered[idx],b=ordered[target]
   if(a.order===b.order){
    ordered.forEach((item,i)=>{item.order=(i+1)*10})
   }
   const tmp=a.order;a.order=b.order;b.order=tmp
   onDraftChange()
   renderCards({pid,role:dir<0?'up':'down'})
  }
  const groupCards:HTMLElement[]=[]
  for(const g of groups){
   const gItems=ordered.filter(x=>x.group===g.key)
   if(!gItems.length)continue
   groupCards.push(card(
    h('strong','',t(g.title)),
    ...gItems.map(d=>{
     const pid=d.id
     const provDisplay=authMod.providerName(pid,d.name)
     const stWrap=h('span','',statusBadgeFor(d))
     cardStatusRefs.set(pid,stWrap)
     const verBadge=h('span','stateTag warn poolTag','! '+t('真机验证：未验证|Real-device test: Unverified|実機検証：未検証'))
     const envSummary=d.environments.length?d.environments.map(e=>t(envLabels[e]||e)).join(' / '):t('未知|Unknown|不明')

     const enEl=h('input')
     enEl.type='checkbox'
     enEl.checked=d.enabled
     enEl.disabled=!d.configured||(!d.testPassed&&!d.enabled)
     enEl.setAttribute('aria-label',`${t('独立启用|Enable provider|個別有効化')}：${provDisplay}`)
     enEl.addEventListener('change',()=>{
      if(enEl.checked&&(!d.configured||!d.testPassed)){
       enEl.checked=false
       toast(t('启用前请先完成该快捷登录渠道的测试登录|Complete test sign-in for this provider before enabling|有効化する前にテストログインを完了してください'),true)
       return
      }
      d.enabled=enEl.checked
      onDraftChange()
      syncBadges()
     })

     const dispEl=h('input')
     dispEl.type='text'
     dispEl.maxLength=20
     dispEl.value=d.displayName
     dispEl.placeholder=provDisplay
     dispEl.autocomplete='off'
     dispEl.addEventListener('input',()=>{
      d.displayName=dispEl.value
      onDraftChange()
      renderPreview()
     })

     const ordEl=h('input')
     ordEl.type='number'
     ordEl.min='0'
     ordEl.max='999'
     ordEl.step='1'
     ordEl.value=String(d.order)
     ordEl.addEventListener('input',()=>{
      const raw=ordEl.value.trim()
      const n=raw===''?NaN:Number(raw)
      d.order=n
      onDraftChange()
      if(Number.isSafeInteger(n)&&n>=0&&n<=999)renderPreview()
     })

     const globalIdx=ordered.findIndex(x=>x.id===pid)
     const upBtn=btn('上移|Move up|上へ',()=>moveDraft(pid,-1),'outline')
     upBtn.disabled=globalIdx<=0
     upBtn.dataset.provMove=`${pid}:up`
     upBtn.setAttribute('aria-label',`${t('上移排序|Move up|上へ移動')}：${provDisplay}`)
     const downBtn=btn('下移|Move down|下へ',()=>moveDraft(pid,1),'outline')
     downBtn.disabled=globalIdx>=ordered.length-1
     downBtn.dataset.provMove=`${pid}:down`
     downBtn.setAttribute('aria-label',`${t('下移排序|Move down|下へ移動')}：${provDisplay}`)

     const regSel=h('select')
     for(const [rk,rl] of Object.entries(regionChoices)){
      const o=h('option','',t(rl));o.value=rk;if(d.region===rk)o.selected=true;regSel.append(o)
     }
     regSel.addEventListener('change',()=>{
      const v=regSel.value
      if(v==='domestic'||v==='international'||v==='all'){d.region=v;onDraftChange()}
     })

     const allowRegEl=h('input')
     allowRegEl.type='checkbox'
     allowRegEl.checked=d.allowRegister
     allowRegEl.addEventListener('change',()=>{
      d.allowRegister=allowRegEl.checked
      onDraftChange()
      renderPreview()
     })

     let domBox:HTMLElement|null=null
     if(d.supportsEmailDomains){
      const domEl=h('textarea')
      domEl.rows=2
      domEl.spellcheck=false
      domEl.autocomplete='off'
      domEl.setAttribute('autocapitalize','off')
      domEl.placeholder=t('留空不限；每行一个已验证邮箱域名（如 example.com）|Leave blank for any; one verified email domain per line|空欄は制限なし（1行1ドメイン）')
      domEl.value=d.emailDomainsText
      domEl.addEventListener('input',()=>{d.emailDomainsText=domEl.value;onDraftChange()})
      domBox=field('允许的已验证邮箱域名白名单（可选）|Allowed verified email domains (optional)|許可する確認済みメールドメイン（任意）',domEl)
     }

     const testBtn:HTMLButtonElement=btn(
      d.testPassed?'重新测试登录|Re-run test sign-in|再テスト':'测试登录（保存前必填）|Test sign-in (required to enable)|テストログイン（有効化前に必須）',
      async()=>{
       if(signal?.aborted||!d.configured||testingPid)return
       testingPid=pid
       testBtn.disabled=true
       try{
        const resStart=await post('/admin/providers/'+id(pid)+'/test/start',{})
        if(signal?.aborted)return
        const target=new URL(String(resStart?.url||''))
        if(target.protocol!=='https:'&&!(target.protocol==='http:'&&target.hostname==='127.0.0.1')){
         throw Error(t('测试登录地址不可用|Invalid test sign-in URL|テストログインURLが無効です'))
        }
        const pop=window.open(target.href,'_blank')
        if(!pop)location.assign(target.href)
        else toast(t('已在新窗口打开测试登录；完成后返回本页刷新即可勾选启用。|Opened test sign-in in a new tab; return and refresh this page once completed.|新しいタブでテストログインを開きました。完了後に本画面を更新してください。'))
       }catch(e){
        fail(e)
       }finally{
        testingPid=''
        if(testBtn.isConnected)testBtn.disabled=!d.configured
       }
      },
      'outline'
     )
     testBtn.disabled=!d.configured
     testBtn.setAttribute('aria-label',`${t('测试登录|Test sign-in|テストログイン')}：${provDisplay}`)

     let testResultBox:HTMLElement|null=null
     if(d.testPassed&&d.lastTestPreview){
      const lp=d.lastTestPreview
      const parts:string[]=[
       `${t('映射标识前缀|Mapped ID prefix|IDプレフィックス')}：${String(lp.subjectPreview||'—')}`,
       lp.nickname?`${t('昵称|Nickname|ニックネーム')}：${String(lp.nickname)}`:'',
       lp.emailMasked?`${t('邮箱|Email|メール')}：${String(lp.emailMasked)}（${t(lp.emailVerified?'已验证|verified|確認済み':'未验证|unverified|未確認')}）`:'',
       lp.tenantId?`${t('租户 ID|Tenant ID|テナントID')}：${String(lp.tenantId)}`:''
      ].filter(Boolean)
      testResultBox=h('div','siteReadOnlyBox stack',
       h('small','',`${t('✓ 已通过保存前测试登录（未创建会话）|✓ Pre-save test sign-in passed (no session created)|✓ 保存前テストログイン合格（セッション未作成）')}${d.testedAt?' · '+date(d.testedAt):''}`),
       h('small','muted wrap',parts.join(' · '))
      )
     }

     const cbCopyBtn:HTMLButtonElement=btn('复制|Copy|コピー',()=>copyStrict(location.origin+d.callbackPath,'已复制回调地址|Callback URL copied|コールバックURLをコピーしました',false,()=>{if(cbCopyBtn.isConnected)cbCopyBtn.focus({preventScroll:true})}),'outline')
     cbCopyBtn.setAttribute('aria-label',`${t('复制|Copy|コピー')}：${provDisplay} ${t('回调地址|callback URL|コールバックURL')}`)
     const cbRow=h('div','row poolIdRow',
      h('small','muted',t('回调路径（只读）|Callback path (read-only)|コールバック経路（読み取り専用）')+'：'),
      h('code','wrap',d.callbackPath),
      cbCopyBtn
     )
     const warnUnion=(pid==='wechat'||pid==='wechat-in')&&d.configured&&d.wechatUnionConfigured===false
      ?h('p','envNotice wrap',t('未配置跨入口 Group（unionid 关联），微信扫码与微信内登录将被视为两个独立身份。|Cross-entry Group (unionid) is not configured; WeChat QR and WeChat in-app will map to separate identities.|Group（unionid連携）未設定のため、QRログインとWeChat内ログインは別ID扱いとなります。'))
      :null
     const testGateHint=d.configured&&!d.testPassed
      ?hint('须先通过「测试登录」验证服务端回环配置，才可开启该渠道的独立开关（IDP-01.1）。|Pass Test sign-in first before enabling this provider (IDP-01.1).|有効化するには先にテストログインを完了してください（IDP-01.1）。')
      :null

     return h('div','providerCard stack',
      row(h('strong','wrap',`${provDisplay} (${pid})`),stWrap,verBadge),
      h('small','muted wrap',`${t('适用环境|Environments|対応環境')}：${envSummary}`),
      h('small','muted wrap',`${t('配置来源|Config source|設定元')}：${d.configSource} · ${t(qualNotes[d.qualificationNote]||qualNotes.external_qualification_required)}`),
      row(
       field('独立启用|Enable|個別有効',enEl),
       field('允许公开注册（默认关）|Allow public sign-up (off)|公開登録を許可（既定オフ）',allowRegEl),
       testBtn
      ),
      row(
       field('显示名称（1–20 字，留空用默认）|Display name (1–20 chars, blank=default)|表示名（1〜20文字・空欄は既定）',dispEl),
       field('排序（0–999，小靠前）|Order (0–999)|並び順（0〜999）',ordEl),
       field('地区倾向|Region|地域',regSel),
       upBtn,
       downBtn
      ),
      domBox,
      testGateHint,
      testResultBox,
      warnUnion,
      cbRow
     )
    })
   ))
  }
  listHost.replaceChildren(...groupCards)
  renderPreview()
  if(focusTarget){
   const el=listHost.querySelector<HTMLButtonElement>(`[data-prov-move="${focusTarget.pid}:${focusTarget.role}"]`)
   if(el&&!el.disabled)el.focus({preventScroll:true})
  }
 }

 renderCards()

 const testedBanner=testedParam
  ?h('p','envNotice wrap',`${t('已完成快捷登录测试并已记录结果（未创建登录会话）：|Test sign-in completed and recorded (no user session created): |テストログインが完了しました（セッション未作成）：')}${authMod.providerName(testedParam)}（${testedParam}）。${t('现可在下方勾选其独立启用开关并保存。|You can now enable it below and click Save.|下で個別有効化をオンにして保存できます。')}`)
  :null
 if(testedBanner)testedBanner.setAttribute('role','status')

 return {
  infoCard:card(
   title('使用说明与安全边界|Usage & security boundaries|利用案内とセキュリティ境界'),
   testedBanner,
   hint('仅超级管理员可访问和管理此页面（现行权限按 ADR 0016 保持超级管理员独占，普通管理员只读需求 ADM-12.2 与现行门禁冲突，保留待决）。第三方快捷登录不会绕过邀请制与二次验证，管理员账号默认仅限本地密码登录。|Super administrators only (kept superadmin-only per ADR 0016; ordinary-admin read-only ADM-12.2 conflict remains pending). Third-party sign-in never bypasses invites or two-step verification, and administrators remain local-password only.|最高管理者専用です（ADR 0016 により維持・一般管理者閲覧は保留中）。招待制・二段階認証・管理者のローカル限定は維持されます。'),
   hint('密钥与网络边界：所有 Client ID、Secret、私钥与回环地址均只在服务器端（DRIVE_VENDORS / DRIVE_OAUTH_*）配置，浏览器不录入、不存储也不回显密钥；当前仅允许 127.0.0.1 本地回环地址，未放开外联且尚未完成真机验证。|Credentials & network boundary: client IDs, secrets, private keys, and endpoints are configured server-side only (DRIVE_VENDORS / DRIVE_OAUTH_*) and never entered or echoed in the browser. Only 127.0.0.1 loopback endpoints are permitted; external admission and real-device verification remain pending.|認証情報・エンドポイントはサーバー側のみで管理しブラウザには表示しません。現在は 127.0.0.1 ローカルループバック専用で外部接続・実機検証は未完了です。'),
   hint('图标与显示说明：通用 OIDC / OAuth2 入口附带中性钥匙图标；Google、Microsoft、GitHub、Apple、微信、QQ、支付宝当前统一以文字名称显示，暂未附带外部厂商商标（品牌素材授权待决）。|Icons & labels: generic OIDC/OAuth2 buttons include a neutral key icon; named vendors display text labels only without external trademarks (brand asset licensing pending).|アイコン表示：汎用 OIDC/OAuth2 のみ鍵アイコンを表示し、各社プロバイダーはブランド規約確認待ちのため文字ラベルのみで表示します。'),
   hint('本地兜底登录：若快捷登录配置异常，任何账号（含管理员）均可直接访问 /login?local=1（或 /#/login?local=1）仅使用本地密码登录；已开启二次验证的账号仍须完成验证。登录页不会主动展示该链接。|Local fallback sign-in: if quick sign-in is misconfigured, any account can open /login?local=1 (or /#/login?local=1) to sign in with a local password only (2FA still applies if enabled). This link is intentionally not shown on the login page.|非常時ローカルログイン：/login?local=1（または /#/login?local=1）からパスワードのみでログインできます。このリンクはログイン画面には表示されません。'),
   regStatusEl
  ),
  previewCard:card(
   title('登录页按钮实时预览|Live sign-in button preview|ログイン画面ボタンプレビュー'),
   row(envBtns.desktop,envBtns.mobile,envBtns.wechat_in),
   previewHost
  ),
  editorBox:div(revokeRow,listHost),
  sync:syncBadges,
  apply:(v:Data)=>{
   if(!hasCatalog)return
   const itemsPayload:Data={}
   for(const d of drafts){
    const disp=d.displayName.trim()
    if(disp&&Array.from(disp).length>20){
     throw Error(`${authMod.providerName(d.id,d.name)}：${t('显示名称不能超过 20 个字符|Display name cannot exceed 20 characters|表示名は20文字以内で入力してください')}`)
    }
    if(!Number.isSafeInteger(d.order)||d.order<0||d.order>999){
     throw Error(`${authMod.providerName(d.id,d.name)}：${t('排序须为 0 至 999 之间的整数|Order must be an integer between 0 and 999|並び順は0〜999の整数にしてください')}`)
    }
    if(d.enabled&&!d.configured){
     throw Error(`${authMod.providerName(d.id,d.name)}：${t('该渠道尚未在服务器完成配置，无法启用|Provider is not configured on the server|サーバー未設定のため有効化できません')}`)
    }
    if(d.enabled&&!d.testPassed){
     throw Error(`${authMod.providerName(d.id,d.name)}：${t('启用前请先完成测试登录|Complete test sign-in before enabling|有効化前にテストログインを完了してください')}`)
    }
    const domains:string[]=[]
    if(d.supportsEmailDomains){
     const rawLines=opsMod.parseEmailDomainsText(d.emailDomainsText)
     if(rawLines.length>opsMod.maxEmailDomainWhitelistEntries){
      throw Error(`${authMod.providerName(d.id,d.name)}：${t(`邮箱域名白名单最多允许 ${opsMod.maxEmailDomainWhitelistEntries} 条|At most ${opsMod.maxEmailDomainWhitelistEntries} email domains allowed|メールドメインは最大 ${opsMod.maxEmailDomainWhitelistEntries} 件まで`)}`)
     }
     const seen=new Set<string>()
     for(const rawDom of rawLines){
      const nd=opsMod.normalizeEmailDomain(rawDom)
      if(!nd)throw Error(`${authMod.providerName(d.id,d.name)}：${t('邮箱域名格式无效，请填写纯域名（如 example.com）|Invalid email domain (e.g. example.com)|無効なメールドメイン形式です')}`)
      if(!seen.has(nd)){seen.add(nd);domains.push(nd)}
     }
    }
    itemsPayload[d.id]={
     enabled:d.enabled,
     displayName:disp,
     order:d.order,
     region:d.region,
     allowRegister:d.allowRegister,
     emailDomains:domains
    }
   }
   v.items=itemsPayload
   v.revokeSessions=revokeSessionsEl.checked
  }
 }
}
