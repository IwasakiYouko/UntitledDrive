// SPDX-License-Identifier: AGPL-3.0-only
import type {LegalModalInfo} from './pages'
import {api, post, query, files, id, ApiError, type Data} from './api'
import {
  h, div, row, card, btn, link, form, input, field, itemField,
  img, title, hint, t, lang, state, toast, fail, modal, facts, appearance,
  logo, brand, footer, labels, back, done, refresh, date,
  siteText, normalizeLangCode, lazyChunk, type PageLang, type Child, type Action
} from './ui'

const login='登录|Sign in|ログイン',reg='注册|Register|登録',forgot='忘记密码|Forgot password|パスワードを忘れた',otp='验证码登录|Email sign-in|コードでログイン'
export function password(name='password'){
 const e=input(name,'password');e.required=true
 return field(labels.password,row(e,btn('◉',()=>{e.type=e.type==='password'?'text':'password'},'icon','显示或隐藏密码|Show or hide password|表示切替')))
}
export function guest(...kids:Child[]){
 const s=state.site
 const page=h('main','guest',h('aside','hero',s.mascot!==false&&img('/brand/yoko-full.webp','mascot'),h('h1','word',brand()),h('p','',siteText('welcome')||t('你的文件，安全地放在这里。|A safe home for your files.|大切なファイルを安全に。'))),h('section','guestSide stack',appearance(),h('div','auth stack',logo(),...kids,footer())))
 if(/^data:image\/(webp|png|jpeg);base64,[A-Za-z0-9+/=]+$/.test(s.background)){
 page.classList.add('customBg')
 page.style.setProperty('--login-bg','url("'+s.background+'")')
 }
 return page
}
export function authScreen(page:string,token:string,success:Action,signal?:AbortSignal){
 const register=page==='register'||page==='invite',reset=page==='reset'||page==='forgot',code=page==='code'
 const name=register?reg:reset?forgot:code?otp:login
 const email=input('email','email',state.user?.email),box=div(),user=input('username')
 user.autocomplete='username'
 const send=btn('发送验证码|Send code|コード送信',async()=>{
 if(!email.value||!email.reportValidity()){email.focus();return}
 await verified('email','/email/send',{email:email.value,purpose:code?'login':'reset'})
 toast(t('验证码已发送|Code sent|送信しました'))
 })
 const finish=async(data:Data)=>{
 if(data?.challengeId){
  const codeInput=input('code')
  codeInput.autocomplete='one-time-code'
  box.replaceChildren(title('二次验证|Two-step verification|二段階認証'),form(login,async v=>{
   const res=await post('/login/totp',{...v,challengeId:data.challengeId})
   await success()
   if(res?.recoveryUsed){
    const rem=typeof res.recoveryCodesRemaining==='number'&&Number.isFinite(res.recoveryCodesRemaining)?Math.max(0,Math.trunc(res.recoveryCodesRemaining)):0
    const warn=rem<3
     ?`已使用一次性恢复码登录，当前仅剩 ${rem} 个，请尽快前往个人设置重新生成。|Signed in with a recovery code. Only ${rem} remaining — regenerate them soon in Settings.|復旧コードでログインしました。残り ${rem} 個です。個人設定で早めに再生成してください。`
     :`已使用一次性恢复码登录，当前剩余 ${rem} 个。|Signed in with a recovery code. ${rem} remaining.|復旧コードでログインしました（残り ${rem} 個）。`
    queueMicrotask(()=>toast(t(warn),rem<3))
   }
  },field('验证器 6 位码或恢复码|6-digit authenticator or recovery code|認証アプリの6桁コードまたは復旧コード',codeInput,true)),btn(back,()=>state.refresh()))
 }else await success()
 }
 if(name===login){
 if(token==='failed')box.append(hint('快捷登录未完成，请重试或使用密码。|Sign-in failed. Retry or use your password.|外部ログインに失敗しました。再試行するかパスワードを使用してください。'))
 box.append(title(login),form(login,async v=>finish(await verified('login','/login',v)),field(labels.username,user,true),password()),row(link(forgot,'forgot'),state.site.emailLogin&&link(otp,'code'),state.site.registration&&link(reg,'register')))
 const providerBox=renderProviderButtons(Array.isArray(state.site.providers)?state.site.providers:[],{onPick:p=>oauth(p)})
 if(providerBox)box.append(providerBox)
 }else{
 const parseTermsVersion=(raw:unknown):number|null=>typeof raw==='number'&&Number.isInteger(raw)&&raw>=0?raw:null
 const termsVerLabel=(v:number)=>v===0
  ?t('内置通用提示（v0）|built-in generic notice (v0)|組み込み案内（v0）')
  :`v${v}`
 let acknowledgedTermsVer:number|null=register?parseTermsVersion(state.site.termsVersion):null
 let termsVerPinned=false
 let formTouched=false
 let termsLangChoice:PageLang|null=null
 let pendingTermsUpdate:{fromVer:number|null;toVer:number;effectiveAt:string}|null=null
 let reviewedTermsVer:number|null=null
 let upcomingTerms:{version:number;effectiveAt:string}|null=null
 let reviewCompletedInModal=false
 const curLang=normalizeLangCode(lang())
 const termsVerSpan=h('span','termsVerTag')
 const upcomingNote=register?h('p','muted wrap'):null
 if(upcomingNote)upcomingNote.hidden=true
 const termsBanner=register?h('div','termsUpdateBanner stack'):null
 const termsBannerText=h('p','wrap')
 const termsReviewBtn=h('button','outline',t('查看新版《服务条款》|Review new Terms of Service|新しい利用規約を確認'))
 termsReviewBtn.type='button'
 const termsBannerActions=h('div','row',termsReviewBtn)
 if(termsBanner){
  termsBanner.hidden=true
  termsBanner.tabIndex=-1
  termsBanner.append(termsBannerText,termsBannerActions)
 }
 const renderTermsState=(focusBanner=false)=>{
  if(!register)return
  if(acknowledgedTermsVer===null){
   termsVerSpan.textContent=''
  }else if(acknowledgedTermsVer===0){
   termsVerSpan.textContent=curLang==='en'?' (built-in notice)':curLang==='ja'?'（組み込み案内）':'（内置通用提示）'
  }else{
   termsVerSpan.textContent=curLang==='en'?` (v${acknowledgedTermsVer})`:`（v${acknowledgedTermsVer}）`
  }
  if(upcomingNote){
   if(upcomingTerms&&upcomingTerms.effectiveAt&&!pendingTermsUpdate){
    const effStr=date(upcomingTerms.effectiveAt)
    const upVer=upcomingTerms.version>0?`v${upcomingTerms.version}`:''
    upcomingNote.hidden=false
    upcomingNote.textContent=curLang==='en'
     ?`Note: Terms of Service ${upVer?upVer+' ':''}takes effect on ${effStr}. The current version applies until then.`
     :curLang==='ja'
     ?`お知らせ：利用規約の新版${upVer?'（'+upVer+'）':''}は ${effStr} に発効します。それまでは現行版が適用されます。`
     :`提示：《服务条款》新版本${upVer?'（'+upVer+'）':''}将于 ${effStr} 生效，生效前仍按当前版本处理。`
   }else{
    upcomingNote.hidden=true
    upcomingNote.textContent=''
   }
  }
  if(!termsBanner)return
  if(pendingTermsUpdate){
   const toLabel=termsVerLabel(pendingTermsUpdate.toVer)
   const effStr=pendingTermsUpdate.effectiveAt?date(pendingTermsUpdate.effectiveAt):''
   const effPart=effStr?(curLang==='en'?` (effective ${effStr})`:curLang==='ja'?`（発効：${effStr}）`:`（生效于 ${effStr}）`):''
   termsBanner.hidden=false
   termsBanner.className='termsUpdateBanner warn stack'
   termsBanner.setAttribute('role','alert')
   termsBanner.removeAttribute('aria-live')
   if(pendingTermsUpdate.fromVer===null){
    termsBannerText.textContent=curLang==='en'
     ?`The current Terms of Service are ${toLabel}${effPart}, and we could not confirm you have viewed this version. Your form input has been kept — please review the current Terms of Service before submitting again.`
     :curLang==='ja'
     ?`現在有効な利用規約は ${toLabel}${effPart} ですが、閲覧確認が取れていません。入力内容は保持されています。現在の利用規約を確認してから再度登録を送信してください。`
     :`当前生效的《服务条款》为 ${toLabel}${effPart}，系统尚未确认您已查看该版本。您的已填表单已保留，请先查看当前《服务条款》后再重新提交注册。`
   }else{
    const fromLabel=termsVerLabel(pendingTermsUpdate.fromVer)
    termsBannerText.textContent=curLang==='en'
     ?`The Terms of Service changed from ${fromLabel} to ${toLabel}${effPart}. You have not been automatically marked as agreeing to the new version, and your form input has been kept. Please review the new Terms of Service, then submit again explicitly.`
     :curLang==='ja'
     ?`利用規約が ${fromLabel} から ${toLabel}${effPart} に更新されました。新版への同意は自動適用されず、入力内容は保持されています。新しい利用規約をご確認のうえ、改めて「登録」を送信してください。`
     :`《服务条款》已从 ${fromLabel} 更新为 ${toLabel}${effPart}。系统不会默认为您同意新版条款，您的已填表单已保留；请先查看新版《服务条款》，确认后再重新点击「注册」提交。`
   }
   termsReviewBtn.textContent=pendingTermsUpdate.fromVer===null
    ?t('查看当前《服务条款》|Review current Terms of Service|現在の利用規約を確認')
    :t('查看新版《服务条款》|Review new Terms of Service|新しい利用規約を確認')
   termsBannerActions.hidden=false
   if(focusBanner)termsBanner.focus()
  }else if(reviewedTermsVer!==null){
   const verLabel=termsVerLabel(reviewedTermsVer)
   termsBanner.hidden=false
   termsBanner.className='termsUpdateBanner ready stack'
   termsBanner.setAttribute('role','status')
   termsBanner.setAttribute('aria-live','polite')
   termsBannerText.textContent=curLang==='en'
    ?`You have viewed the current Terms of Service (${verLabel}). Your form input is preserved — click Register again to confirm and submit.`
    :curLang==='ja'
    ?`現在有効な利用規約（${verLabel}）を確認しました。入力内容は保持されています。同意して登録を完了するには、もう一度「登録」を押してください。`
    :`已查看当前生效的《服务条款》（${verLabel}）。已填表单内容已保留，请再次点击「注册」以确认同意并提交。`
   termsReviewBtn.textContent=t('再次查看《服务条款》|View Terms of Service again|利用規約をもう一度見る')
   termsBannerActions.hidden=false
   if(focusBanner)termsBanner.focus()
  }else{
   termsBanner.hidden=true
  }
 }
 const openTermsDialog=(trigger:HTMLElement|null)=>{
  reviewCompletedInModal=false
  const openLang=termsLangChoice||normalizeLangCode(lang())
  void lazyChunk(()=>import('./pages')).then(m=>{
   if(signal?.aborted)return
   m.openLegalModal('terms',openLang,trigger,{
   onLoaded:(info:LegalModalInfo)=>{
    if(signal?.aborted)return
    termsVerPinned=true
    termsLangChoice=info.readLang
    state.site.termsVersion=info.version
    upcomingTerms=info.upcoming&&info.upcoming.effectiveAt
     ?{version:Number(info.upcoming.version||0),effectiveAt:String(info.upcoming.effectiveAt)}
     :null
    const hadPending=pendingTermsUpdate!==null
    acknowledgedTermsVer=info.version
    if(hadPending){
     if(info.version>=pendingTermsUpdate!.toVer){
      pendingTermsUpdate=null
      reviewedTermsVer=info.version
      reviewCompletedInModal=true
     }else{
      reviewedTermsVer=null
     }
    }
    renderTermsState(false)
   },
   onLangChange:(nextLang:PageLang)=>{
    if(signal?.aborted)return
    termsLangChoice=nextLang
   },
   onClose:()=>{
    if(signal?.aborted)return
    if(reviewCompletedInModal){
     reviewCompletedInModal=false
     renderTermsState(true)
    }else if(trigger?.isConnected){
     trigger.focus()
    }
   }
  })
  }).catch(fail)
 }
 termsReviewBtn.onclick=()=>openTermsDialog(termsReviewBtn)
 const consentNote=register?(()=>{
  const termsBtn=h('button','inlineLinkBtn',t('《服务条款》|Terms of Service|利用規約'))
  termsBtn.type='button'
  termsBtn.onclick=()=>openTermsDialog(termsBtn)
  const privacyBtn=h('button','inlineLinkBtn',t('《隐私政策》|Privacy Policy|プライバシーポリシー'))
  privacyBtn.type='button'
  privacyBtn.onclick=()=>{void lazyChunk(()=>import('./pages')).then(m=>{if(!signal?.aborted)m.openLegalModal('privacy',normalizeLangCode(lang()),privacyBtn)}).catch(fail)}
  if(curLang==='en'){
   return h('p','legalConsent wrap','By signing up, you agree to the ',termsBtn,termsVerSpan,' and confirm you have read the ',privacyBtn,'.')
  }
  if(curLang==='ja'){
   return h('p','legalConsent wrap','登録すると、',termsBtn,termsVerSpan,'に同意し、',privacyBtn,'を読んだものとみなされます。')
  }
  return h('p','legalConsent wrap','注册即表示同意',termsBtn,termsVerSpan,'，并已阅读',privacyBtn,'。')
 })():null
 if(register){
  renderTermsState(false)
  void api('/pages/terms','GET',undefined,signal).then(r=>{
   if(signal?.aborted||termsVerPinned||pendingTermsUpdate||reviewedTermsVer!==null)return
   const liveVer=r.published===true&&Number.isInteger(Number(r.version))&&Number(r.version)>=1?Number(r.version):0
   const liveEff=typeof r.effectiveAt==='string'?r.effectiveAt:''
   state.site.termsVersion=liveVer
   upcomingTerms=r.upcoming&&typeof r.upcoming==='object'&&r.upcoming.effectiveAt
    ?{version:Number(r.upcoming.version||0),effectiveAt:String(r.upcoming.effectiveAt)}
    :null
   if(acknowledgedTermsVer===null){
    acknowledgedTermsVer=liveVer
   }else if(liveVer!==acknowledgedTermsVer){
    if(!formTouched){
     acknowledgedTermsVer=liveVer
    }else{
     pendingTermsUpdate={fromVer:acknowledgedTermsVer,toVer:liveVer,effectiveAt:liveEff}
     reviewedTermsVer=null
    }
   }
   renderTermsState(false)
  }).catch(()=>{})
 }
 const authForm=form(reset?'重置密码|Reset password|再設定':name,async v=>{
 if(code)return finish(await post('/login/code',v))
 if(token&&(register||reset))v[register?'invite':'token']=token
 if(register){
  formTouched=true
  if(pendingTermsUpdate){
   renderTermsState(true)
   return
  }
  if(acknowledgedTermsVer!==null)v.termsVersion=acknowledgedTermsVer
  v.termsLang=termsLangChoice||normalizeLangCode(lang())
 }
 try{
  const r=await verified(register?'register':'reset',register?'/register':'/reset',v)
  box.replaceChildren(title(r.status==='pending'?'等待管理员审核|Pending approval|承認待ち':done),link(login,'login'))
 }catch(e){
  if(register&&e instanceof ApiError&&e.status===409&&e.code==='terms_updated'){
   const curVer=parseTermsVersion(e.data?.currentTermsVersion)
   const subVer=parseTermsVersion(e.data?.submittedTermsVersion)??acknowledgedTermsVer
   const effAt=typeof e.data?.effectiveAt==='string'?e.data.effectiveAt:''
   if(curVer!==null){
    state.site.termsVersion=curVer
    pendingTermsUpdate={fromVer:subVer,toVer:curVer,effectiveAt:effAt}
    reviewedTermsVer=null
    renderTermsState(true)
    return
   }
  }
  throw e
 }
 },register&&field(labels.username,user,true),!(reset&&token)&&field(labels.email,email,!register),!register&&!token&&row(itemField('code','text','',true),send),(reset||register)&&password(),consentNote,upcomingNote,termsBanner)
 if(register)authForm.addEventListener('input',()=>{formTouched=true},{once:true})
 box.append(title(name),authForm,link(back,'login'))
 }
 return guest(box)
}
// A single, user-initiated submission uses the server's own short-lived challenge.
export async function verified(scene:string,path:string,values:Data){
 try{return await post(path,values)}catch(e){
 if(!(e instanceof ApiError)||e.code!=='challenge_required')throw e
 }
 const progress=h('progress'),d=modal('正在安全验证|Verifying|認証中',progress)
 try{
 let graphic=true
 while(d.open){
 const {bits,nonce,expiresIn,image,provider,siteKey}=await api('/captcha'+query({scene,...(graphic?{mode:'image'}:{})}))
 if(!d.open)break
 if(provider){
 progress.hidden=true
 const {externalChallenge}=await lazyChunk(()=>import('./channels'))
 const proof=await externalChallenge(d,provider,siteKey,scene,expiresIn)
 return await post(path,{...values,...proof,nonce})
 }
 if(image){
 if(!/^data:image\/png;base64,[a-zA-Z0-9+/=]+$/.test(image))throw Error(t('验证码加载失败|Invalid verification image|画像を取得できません'))
 const answer=input('answer')
 answer.autocomplete='off'
 const panel=div()
 d.append(panel)
 const action=await new Promise<string>(resolve=>{
 const cancel=()=>resolve('cancel')
 d.addEventListener('close',cancel,{once:true})
 const choose=(value:string)=>{d.removeEventListener('close',cancel);resolve(value)}
 progress.hidden=true
 panel.append(form('验证|Verify|認証',()=>choose('verify'),img(image),field('输入图片中的字符|Enter the characters shown|画像の文字を入力',answer,true)),
 row(btn('换一张|New image|別の画像',()=>choose('retry')),btn('计算验证|Use automatic check|自動認証',()=>choose('auto'))))
 answer.focus()
 })
 panel.remove();progress.hidden=false
 if(action==='cancel')break
 if(action==='verify')return await post(path,{...values,nonce,answer:answer.value.trim()})
 graphic=action!=='auto'
 continue
 }
 if(![16,20].includes(bits)||!nonce||!crypto.subtle)throw Error(t('无法完成验证|Verification unavailable|認証できません'))
 const expires=Date.now()+expiresIn*1000,encoder=new TextEncoder()
 while(d.open&&Date.now()<expires){
 const answers=await Promise.all(Array.from({length:64},async()=>{
 const answer=crypto.randomUUID()
 const bytes=await crypto.subtle.digest('SHA-256',encoder.encode(nonce+':'+answer))
 return (new DataView(bytes).getUint32(0) >>> (32-bits))===0?answer:null
 }))
 const answer=answers.find(Boolean)
 if(answer&&d.open)return await post(path,{...values,nonce,answer})
 }
 break
 }
 throw Error(t('验证已中止|Verification stopped|認証を中止しました'))
 }finally{d.close()}
}
export function providerName(k:string,fallback=''){
 const names:Data={wechat:'微信扫码|WeChat QR|WeChat QR','wechat-in':'微信|WeChat|WeChat','wechat-union':'微信|WeChat|WeChat',alipay:'支付宝|Alipay|Alipay',apple:'Apple',qq:'QQ',oidc:'OIDC',oauth2:'OAuth2'}
 return t(names[k]||fallback||k)
}
function providerSymbol(k:string){
 if(k==='oidc'||k==='oauth2')return '🔑'
 return '↗'
}
// Shared login-button renderer used by both the actual sign-in screen (U6) and A12 live preview (ADM-12.1).
// Renders nothing (no divider or placeholder) when zero active providers are available (IDP-09 / D35).
export function renderProviderButtons(providers:Data[],opts:{preview?:boolean;onPick?:(providerId:string)=>unknown}={}):HTMLElement|null{
 const active=providers.filter(p=>p&&p.enabled!==false&&String(p.id||p).trim()!=='')
 if(!active.length)return null
 const grid=h('div','providerGrid')
 for(const p of active){
  const pid=String(p.id||p)
  const label=providerName(pid,String(p.displayName||p.name||''))
  const accessible=t('使用 |Sign in with |')+label+t(' 登录|| でログイン')
  const el=h('button','outline providerBtn')
  el.type='button'
  el.setAttribute('aria-label',accessible)
  const sym=h('span','providerSym',providerSymbol(pid))
  sym.setAttribute('aria-hidden','true')
  el.append(sym,h('span','wrap',label))
  if(opts.preview){
   el.setAttribute('aria-disabled','true')
   el.title=t('预览按钮（不会发起外部授权）|Preview button (does not start external OAuth)|プレビューボタン（外部認証は開始しません）')
  }else if(opts.onPick){
   el.onclick=()=>void Promise.resolve(opts.onPick!(pid)).catch(e=>toast(e instanceof Error?e.message:String(e),true))
  }
  grid.append(el)
 }
 return h('div','stack providerSection',
  h('div','providerDivider',h('span','muted',t('或使用以下方式登录|Or sign in with|または以下でログイン'))),
  grid
 )
}
export async function oauth(provider:string,bind=false){
 const result=await post('/auth/'+id(provider)+'/start',{bind})
 const target=new URL(result.url)
 if(target.protocol!=='https:'&&!(target.protocol==='http:'&&target.hostname==='127.0.0.1'))throw Error(t('登录地址不可用|Invalid sign-in address|ログイン先が無効です'))
 location.assign(target.href)
}
