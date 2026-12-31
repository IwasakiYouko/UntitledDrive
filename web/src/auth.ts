// SPDX-License-Identifier: AGPL-3.0-only
import type {LegalModalInfo} from './pages'
import {glyph} from './icons'
import {api, post, del, query, files, id, ApiError, type Data} from './api'
import {
  h, div, row, card, btn, link, go, topErrorForm, input, field,
  img, title, hint, t, lang, state, toast, fail, message, load, modal, facts, appearance,
  logo, brand, footer, labels, back, done, refresh, date, closeText, views, sections, readPostLogin,
  siteTextInfo, announcementBanner, normalizeLangCode, validateDisplayNameInput, lazyChunk, isChunkLoadError, isModuleExecError, showChunkLoadNotice, type PageLang, type Child, type Action
} from './ui'

const login='登录|Sign in|ログイン',reg='注册|Register|登録',forgot='忘记密码|Forgot password|パスワードを忘れた',otp='验证码登录|Email sign-in|コードでログイン'
let authConsentSeq=0
interface AuthFormDraft{
 key:string
 draftUiLang?:PageLang
 username?:string
 displayName?:string
 email?:string
 code?:string
 password?:string
 confirmPassword?:string
 remember?:boolean
 formTouched?:boolean
 acknowledgedTermsVer?:number|null
 termsVerPinned?:boolean
 termsLangChoice?:PageLang|null
 pendingTermsUpdate?:{fromVer:number|null;toVer:number;effectiveAt:string}|null
 reviewedTermsVer?:number|null
}
let activeAuthDraft:AuthFormDraft|null=null
export function clearAuthFormDraft(keepKey?:string){
 if(!activeAuthDraft)return
 if(keepKey&&activeAuthDraft.key===keepKey)return
 activeAuthDraft.password=''
 activeAuthDraft.confirmPassword=''
 activeAuthDraft.code=''
 activeAuthDraft=null
}
function ensureAuthDraft(key:string):AuthFormDraft{
 if(!activeAuthDraft||activeAuthDraft.key!==key){
  clearAuthFormDraft()
  activeAuthDraft={key}
 }
 return activeAuthDraft
}
function bindDraftInput(el:HTMLInputElement,fn:()=>void){
 el.addEventListener('input',fn)
 el.addEventListener('compositionend',fn)
}
const commonWeakPwSet=new Set([
 'password12','password123','password1234','password12345','password123456','passw0rd12','passw0rd123','p@ssw0rd12','p@ssw0rd123',
 '1234567890','12345678901','123456789012','0123456789','9876543210','qwertyuiop','qwerty1234','qwerty12345','qwerty123456',
 '1q2w3e4r5t','1qaz2wsx3edc','zaq12wsx3edc','admin12345','admin123456','welcome123','welcome1234','letmein123',
 'iloveyou12','iloveyou123','iloveyou1234','changeme12','changeme123','abc1234567','abcd123456','untitleddrive','clouddrive'
])
const commonWeakPwRe=/^(?:password|passw0rd|p@ssw0rd|admin|qwerty|letmein|welcome|iloveyou|changeme|abc)[0-9!@#$%^&*._-]*$|^.?1234567890*$/i
function isUniformOrSeq(pw:string):boolean{
 const chars=Array.from(pw)
 if(chars.length<2)return true
 let same=true,asc=true,desc=true
 for(let i=1;i<chars.length;i++){
  const a=chars[i-1].codePointAt(0)||0,b=chars[i].codePointAt(0)||0
  if(chars[i]!==chars[0])same=false
  if(b!==a+1)asc=false
  if(b!==a-1)desc=false
 }
 return same||asc||desc
}
export function siteMinPasswordLength():number{
 const raw=Number(state.site?.minPasswordLength)
 return Number.isInteger(raw)&&raw>=10&&raw<=64?raw:10
}
export function checkPasswordPolicy(pw:string,refs:string[]=[],confirm?:string,minLen=siteMinPasswordLength()){
 const effMin=Number.isInteger(minLen)&&minLen>=10&&minLen<=64?minLen:10
 const chars=Array.from(pw)
 const len=chars.length
 const lenOk=len>=effMin&&len<=128
 const norm=pw.trim().toLowerCase()
 const blockedRefs=new Set<string>()
 for(const raw of refs){
  const s=String(raw||'').trim().toLowerCase()
  if(!s)continue
  blockedRefs.add(s)
  const at=s.indexOf('@')
  if(at>=4)blockedRefs.add(s.slice(0,at))
 }
 const notSame=!pw||(!blockedRefs.has(pw.toLowerCase())&&!blockedRefs.has(norm))
 const notWeak=Boolean(pw)&&!commonWeakPwSet.has(norm)&&!isUniformOrSeq(norm)&&!commonWeakPwRe.test(norm)
 const matchOk=confirm===undefined?true:(Boolean(pw)&&pw===confirm)
 let score=0
 if(lenOk&&notWeak&&notSame){
  score=1+Number(len>=Math.max(effMin+4,14))+Number(len>=Math.max(effMin+8,18)||(/[^a-zA-Z0-9]/.test(pw)&&/[0-9]/.test(pw)))+Number(len>=Math.max(effMin+10,20)||(/[a-z]/.test(pw)&&/[A-Z]/.test(pw)&&/[0-9]/.test(pw)&&/[^a-zA-Z0-9]/.test(pw)))
  if(score>4)score=4
 }
 return {len,minLen:effMin,lenOk,notSame,notWeak,matchOk,score}
}
export function attachPasswordMeter(pwInput:HTMLInputElement,opts:{confirmInput?:HTMLInputElement;getRefs:()=>string[];watchInputs?:HTMLInputElement[]}){
 const meter=h('meter');meter.min=0;meter.max=4;meter.low=2;meter.high=3;meter.optimum=4
 const scoreLabel=h('small','muted')
 const rLen=h('li'),rSame=h('li'),rWeak=h('li'),rMatch=opts.confirmInput?h('li'):null
 const listEl=h('ul','pwRules',rLen,rSame,rWeak,rMatch)
 listEl.id='pw-rules-'+(++authConsentSeq)
 const prevDesc=pwInput.getAttribute('aria-describedby')
 pwInput.setAttribute('aria-describedby',prevDesc?prevDesc+' '+listEl.id:listEl.id)
 const strengthNames=['未输入|Not entered|未入力','弱|Weak|弱い','一般|Fair|普通','较强|Good|良好','强|Strong|強い']
 const sync=()=>{
  const pw=pwInput.value
  const minLen=siteMinPasswordLength()
  const chk=checkPasswordPolicy(pw,opts.getRefs(),opts.confirmInput?opts.confirmInput.value:undefined,minLen)
  meter.value=chk.score
  const sIdx=pw?Math.max(1,chk.score):0
  scoreLabel.textContent=`${t('密码强度|Strength|強度')}：${t(strengthNames[sIdx])}（${chk.len}/128）`
  const mark=(li:HTMLElement,ok:boolean,txt:string)=>{li.className=ok?'ok':'';li.textContent=(ok?'✓ ':'○ ')+t(txt)}
  mark(rLen,chk.lenOk,`长度 ${chk.minLen}–128 个字符（不强制字符种类组合）|${chk.minLen}–128 characters (no forced character mix)|${chk.minLen}〜128文字（文字種の組み合わせは必須ではありません）`)
  mark(rSame,Boolean(pw)&&chk.notSame,'不与用户名、显示名称或邮箱相同|Different from username, display name, and email|ユーザー名・表示名・メールと異なること')
  mark(rWeak,chk.notWeak,'不使用常见弱密码或纯连续/重复字符|Not a common weak, repeated, or sequential password|一般的な弱いパスワード・連続/同一文字ではないこと')
  if(rMatch)mark(rMatch,chk.matchOk,'两次输入的密码一致|Confirmation matches password|確認用パスワードが一致')
 }
 const watched=[pwInput,...(opts.confirmInput?[opts.confirmInput]:[]),...(opts.watchInputs||[])]
 for(const el of watched)el.addEventListener('input',sync)
 sync()
 return h('div','stack',row(meter,scoreLabel),listEl)
}
export function password(name='password'){
 const e=input(name,'password');e.required=true
 const toggle=btn('◉',()=>{e.type=e.type==='password'?'text':'password';toggle.setAttribute('aria-pressed',String(e.type==='text'))},'icon','显示或隐藏密码|Show or hide password|表示切替')
 toggle.setAttribute('aria-pressed','false')
 return field(labels.password,row(e,toggle))
}
export function guest(...kids:Child[]){
 const s=state.site
 const welcomeInfo=siteTextInfo('welcome')
 const customWelcome=welcomeInfo.text.trim()
 const heroP=h('p','heroWelcome wrap',customWelcome||t('你的文件，安全地放在你自己的服务器上|Your files, safely on your own server|あなたのファイルを、あなた自身のサーバーに安全に。'))
 if(customWelcome&&welcomeInfo.lang)heroP.lang=welcomeInfo.lang==='zh'?'zh-CN':welcomeInfo.lang
 let mobileWelcome:HTMLElement|null=null
 if(customWelcome){
  mobileWelcome=h('p','mobileWelcome wrap',customWelcome)
  if(welcomeInfo.lang)mobileWelcome.lang=welcomeInfo.lang==='zh'?'zh-CN':welcomeInfo.lang
 }
 const page=h('main','guest',h('aside','hero',s.mascot!==false&&img('/brand/yoko-full.webp','mascot'),h('h1','word',brand()),heroP),h('section','guestSide stack',appearance(),announcementBanner(),h('div','auth stack',logo(),mobileWelcome,...kids,footer())))
 if(/^data:image\/(webp|png|jpeg);base64,[A-Za-z0-9+/=]+$/.test(s.background)){
 page.classList.add('customBg')
 page.style.setProperty('--login-bg','url("'+s.background+'")')
 }
 return page
}
let authCodeSeq=0
// Keep the code as text. Only the first cell is named; submit one joined code.
export function sixDigitCode(label:string,initial='',onEdit?:(draft:string)=>void){
 const caption=h('span','',t(label))
 caption.id='auth-code-'+(++authCodeSeq)
 const cells=Array.from({length:6},(_,i)=>input(i===0?'code':'','text',initial[i]?.trim()||''))
 const warning=h('small','error')
 warning.role='alert'
 const group=h('div','field authCode',caption,h('div','authDigits',...cells),warning)
 group.setAttribute('role','group')
 group.setAttribute('aria-labelledby',caption.id)
 const focus=(i:number)=>{cells[i].focus();cells[i].select()}
 // The browser may already have replaced a cell before input fires.
 const accepted=cells.map(cell=>cell.value)
 const put=(i:number,digit:string)=>{cells[i].value=accepted[i]=digit}
 const setInvalid=(invalid:boolean)=>{
  for(const cell of cells){
   if(invalid)cell.setAttribute('aria-invalid','true')
   else cell.removeAttribute('aria-invalid')
  }
 }
 const changed=()=>{
  warning.textContent=''
  setInvalid(false)
  // Preserve gaps during a same-page language change, never in the request.
  onEdit?.(accepted.map(digit=>digit||' ').join('').trimEnd())
 }
 const distribute=(i:number,raw:string)=>{
  const text=raw.trim().replace(/[０-９]/g,c=>String(c.charCodeAt(0)-0xff10))
  const compact=text.replace(/\p{Zs}/gu,'')
  const digits=compact.length===6?compact:text
  const start=digits.length===6?0:i
  if(!/^[0-9]{1,6}$/.test(digits)||start+digits.length>6){
   cells[i].value=accepted[i]
   if(document.activeElement===cells[i])cells[i].select()
   warning.textContent=t('请逐位输入数字，或粘贴完整的 6 位验证码。数字之间可以有空格。|Enter one digit at a time or paste the full 6-digit code. Spaces between digits are allowed.|数字を1桁ずつ入力するか、6桁のコード全体を貼り付けてください。数字の間に空白があっても使えます。')
   return
  }
  for(let n=0;n<digits.length;n++)put(start+n,digits[n])
  changed()
  if(document.activeElement===cells[i])focus(Math.min(start+digits.length,5))
 }
 cells.forEach((cell,i)=>{
  cell.inputMode='numeric'
  cell.pattern='[0-9]'
  cell.autocomplete=i===0?'one-time-code':'off'
  cell.required=true
  const n=i+1
  cell.setAttribute('aria-label',t('第 '+n+' 位|Digit '+n+' of 6|'+n+' 桁目'))
  cell.onfocus=()=>cell.select()
  let composing=false
  cell.addEventListener('compositionstart',()=>{composing=true})
  cell.onpaste=e=>{
   if(composing||!e.clipboardData)return
   e.preventDefault()
   distribute(i,e.clipboardData.getData('text/plain'))
  }
  cell.oninput=e=>{
   if(composing||(e instanceof InputEvent&&e.isComposing))return
   const inserted=e instanceof InputEvent?e.data:null
   if(!inserted&&!cell.value){put(i,'');changed();return}
   distribute(i,inserted||cell.value)
  }
  cell.addEventListener('compositionend',e=>{
   composing=false
   if(!e.data){cell.value=accepted[i];return}
   distribute(i,e.data)
  })
  const erase=()=>{
   const at=cell.value?i:Math.max(i-1,0)
   put(at,'')
   changed()
   focus(at)
  }
  cell.addEventListener('beforeinput',e=>{
   if(!composing&&e.inputType==='deleteContentBackward'&&e.cancelable&&!e.isComposing){e.preventDefault();erase()}
  })
  cell.onkeydown=e=>{
   if(composing||e.isComposing||e.keyCode===229||e.altKey||e.ctrlKey||e.metaKey||e.shiftKey)return
   if(e.key==='Backspace'){
    e.preventDefault()
    erase()
   }else if(e.key==='ArrowLeft'||e.key==='ArrowRight'){
    e.preventDefault()
    focus(Math.max(0,Math.min(5,i+(e.key==='ArrowLeft'?-1:1))))
   }
  }
 })
 return {
  group,value:()=>cells.map(cell=>cell.value).join(''),
  focus:(opts?:FocusOptions)=>(cells.find(cell=>!cell.value)||cells[0]).focus(opts),
  setInvalid,
  clear:()=>{cells.forEach((_,i)=>put(i,''));changed()}
 }
}

export function secondFactorForm(label:string,submit:(v:Data)=>unknown){
 const digits=sixDigitCode('验证器 6 位码|6-digit authenticator code|認証アプリの6桁の確認コード')
 const recovery=input('code')
 recovery.autocomplete='off'
 recovery.spellcheck=false
 const recoveryField=field('一次性恢复码（10 位字母或数字）|One-time recovery code (10 letters or digits)|使い捨て復旧コード（英数字10文字）',recovery,true)
 recoveryField.classList.add('authCode')
 const slot=div(digits.group)
 let useRecovery=false
 const switchLabel='使用恢复码|Use a recovery code|復旧コードを使う'
 const toggle=btn(switchLabel,()=>{
  useRecovery=!useRecovery
  slot.replaceChildren(useRecovery?recoveryField:digits.group)
  toggle.textContent=t(useRecovery?'使用验证器|Use authenticator app|認証アプリを使う':switchLabel)
  const err=form.querySelector('.formErrorTop')
  if(err)err.textContent=''
  for(const el of slot.querySelectorAll('[aria-invalid]'))el.removeAttribute('aria-invalid')
  const first=slot.querySelector('input')
  first?.focus()
  first?.select()
 })
 const form=topErrorForm(label,async v=>{
  toggle.disabled=true
  try{
   if(!useRecovery)v.code=digits.value()
   return await submit(v)
  }finally{toggle.disabled=false}
 },slot,toggle)
 return form
}

export function authScreen(page:string,token:string,success:Action,signal?:AbortSignal,localOnly=false){
 const register=page==='register'||page==='invite',reset=page==='reset'||page==='forgot',code=page==='code'
 const name=register?reg:reset?forgot:code?otp:login
 const draftKind=register?'register':reset?'reset':code?'code':'login'
 const draftKey=`${draftKind}:${token}`
 clearAuthFormDraft(draftKey)
 const savedDraft=activeAuthDraft&&activeAuthDraft.key===draftKey?activeAuthDraft:null
 const saveDraft=(patch:Partial<AuthFormDraft>)=>{Object.assign(ensureAuthDraft(draftKey),{draftUiLang:normalizeLangCode(lang())},patch)}
 const email=input('email','email',savedDraft?.email??state.user?.email),box=div(),user=input('username','text',savedDraft?.username||'')
 user.autocomplete='username'
 email.autocomplete=register?'email':'username'
 bindDraftInput(user,()=>saveDraft({username:user.value}))
 bindDraftInput(email,()=>saveDraft({email:email.value}))
 const sendLabel='发送验证码|Send code|コード送信'
 let sendCooldownEnd=0,sendCooldownTimer=0
 const syncSendCooldown=()=>{
  const rem=Math.ceil((sendCooldownEnd-Date.now())/1000)
  if(rem>0){
   send.disabled=true
   send.textContent=lang()==='en'?`Resend (${rem}s)`:lang()==='ja'?`再送信 (${rem}秒)`:`重新发送 (${rem}s)`
  }else{
   if(sendCooldownTimer){clearInterval(sendCooldownTimer);sendCooldownTimer=0}
   sendCooldownEnd=0
   send.disabled=false
   send.textContent=t(sendLabel)
  }
 }
 const startSendCooldown=()=>{
  sendCooldownEnd=Date.now()+60000
  if(sendCooldownTimer)clearInterval(sendCooldownTimer)
  sendCooldownTimer=window.setInterval(syncSendCooldown,500)
  queueMicrotask(syncSendCooldown)
 }
 signal?.addEventListener('abort',()=>{if(sendCooldownTimer){clearInterval(sendCooldownTimer);sendCooldownTimer=0}},{once:true})
 const send=btn(sendLabel,async()=>{
 if(Date.now()<sendCooldownEnd)return
 if(!email.value||!email.reportValidity()){email.focus();return}
 const codeEl=box.querySelector<HTMLInputElement>('input[name="code"]')
 await verified('email','/email/send',{email:email.value,purpose:code?'login':'reset',lang:lang()})
 if(pageGone()||!codeEl?.isConnected)return
 startSendCooldown()
 toast(t('如果该邮箱已绑定账号并通过验证，您将收到一封验证码邮件。|If this email is verified on an account, a verification code has been sent.|このメールアドレスが認証済みアカウントに登録されている場合、確認コードを送信しました。'))
 codeEl.focus()
 })
 // The page can outlive its verification dialog. Only the current page may consume the result.
 const pageGone=()=>signal?.aborted||!box.isConnected
 const finish=async(data:Data)=>{
 if(pageGone())return
 if(data?.challengeId){
  const challengeForm=secondFactorForm(login,async v=>{
   let res:Data
   try{
    res=await post('/login/totp',{...v,challengeId:data.challengeId})
   }catch(e){
    if(pageGone())return
    if(e instanceof ApiError&&(e.code==='totp_challenge_invalidated'||e.code==='totp_challenge_expired'||e.status===410||e.status===404)){
     toast(message(e),true)
     state.refresh()
     return
    }
    throw e
   }
   if(pageGone())return
   clearAuthFormDraft()
   await success()
   if(res?.recoveryUsed){
    const rem=typeof res.recoveryCodesRemaining==='number'&&Number.isFinite(res.recoveryCodesRemaining)?Math.max(0,Math.trunc(res.recoveryCodesRemaining)):0
    const warn=rem<3
     ?`已使用一次性恢复码登录，当前仅剩 ${rem} 个，请尽快前往个人设置重新生成。|Signed in with a recovery code. Only ${rem} remaining — regenerate them soon in Settings.|復旧コードでログインしました。残り ${rem} 個です。個人設定で早めに再生成してください。`
     :`已使用一次性恢复码登录，当前剩余 ${rem} 个。|Signed in with a recovery code. ${rem} remaining.|復旧コードでログインしました（残り ${rem} 個）。`
    queueMicrotask(()=>toast(t(warn),rem<3))
   }
  })
  box.replaceChildren(title('二次验证|Two-step verification|二段階認証'),challengeForm,btn(back,()=>state.refresh()))
  challengeForm.querySelector('input')?.focus()
 }else{clearAuthFormDraft();await success()}
 }
 if(name===login){
 if(token==='failed'){
  const errEl=h('div','error',t('快捷登录未完成，请重试或使用密码。|Sign-in failed. Retry or use your password.|外部ログインに失敗しました。再試行するかパスワードを使用してください。'))
  errEl.role='alert'
  box.append(errEl)
 }
 if(localOnly)box.append(h('p','envNotice wrap',t('当前为本地密码登录模式，已隐藏快捷登录入口；若账号已开启二次验证，输入密码后仍须完成验证。|Local password sign-in mode: third-party sign-in options are hidden. Two-step verification still applies if enabled.|ローカルパスワードログインモードです。外部ログインは非表示ですが、二段階認証が有効なアカウントでは引き続き確認が必要です。')))
 const loginPwField=password()
 const loginPwEl=loginPwField.querySelector<HTMLInputElement>('input[name="password"]')
 if(loginPwEl){
  if(savedDraft?.password)loginPwEl.value=savedDraft.password
  bindDraftInput(loginPwEl,()=>saveDraft({password:loginPwEl.value}))
 }
 const rememberEl=input('remember','checkbox',savedDraft?.remember??true)
 rememberEl.addEventListener('change',()=>saveDraft({remember:rememberEl.checked}))
 box.append(title(login),topErrorForm(login,async v=>finish(await verified('login','/login',v)),field(labels.username,user,true),loginPwField,field('记住我|Remember me|ログイン状態を保持する',rememberEl)),row(state.site.emailReset&&link(forgot,'forgot'),!localOnly&&state.site.emailLogin&&link(otp,'code'),state.site.registration&&link(reg,'register')))
 if(!localOnly){
  const providerHost=div()
  let provRefreshSeq=0
  let provRefreshCtrl:AbortController|null=null
  signal?.addEventListener('abort',()=>{provRefreshSeq++;provRefreshCtrl?.abort();provRefreshCtrl=null},{once:true})
  const focusPasswordForm=()=>{
   if(user.isConnected&&!user.value.trim())user.focus({preventScroll:true})
   else if(loginPwEl?.isConnected)loginPwEl.focus({preventScroll:true})
   else if(user.isConnected)user.focus({preventScroll:true})
  }
  const renderLoginProviders=(noticeText='',noticeWarn=false):void=>{
   const list=Array.isArray(state.site.providers)?state.site.providers:[]
   const kids:Child[]=[]
   if(noticeText){
    const note=h('p',noticeWarn?'error wrap':'envNotice wrap',noticeText)
    note.setAttribute('role',noticeWarn?'alert':'status')
    kids.push(note)
   }
   const providerBox=renderProviderButtons(list,{
    action:'login',
    onPick:p=>oauth(p),
    onFallback:focusPasswordForm,
    onRefreshProviders:async(failedPid,failedLabel)=>{
     if(signal?.aborted)return
     const mySeq=++provRefreshSeq
     provRefreshCtrl?.abort()
     const ctrl=new AbortController()
     provRefreshCtrl=ctrl
     try{
      const freshSite=await api('/site','GET',undefined,ctrl.signal)
      if(signal?.aborted||ctrl.signal.aborted||mySeq!==provRefreshSeq)return
      state.site=freshSite
      const nextList=Array.isArray(freshSite?.providers)?freshSite.providers:[]
      const stillAvailable=nextList.some((p:Data)=>p&&p.enabled!==false&&String(p.id||p)===failedPid)
      renderLoginProviders(
       stillAvailable
        ?t('已刷新可用登录方式；若仍无法继续，请改用账号密码或其他可用方式登录。|Sign-in options refreshed. If the issue continues, use your password or another available method.|利用可能なログイン方法を更新しました。続行できない場合はパスワードまたは他の方法をご利用ください。')
        :`${t('已更新可用登录方式：|Sign-in options updated: |利用可能なログイン方法を更新しました：')}「${failedLabel}」${t('当前已不可用，请改用账号密码或其他可用方式登录。| is no longer available. Please sign in with your password or another available method.| は現在利用できません。パスワードまたは他の利用可能な方法でログインしてください。')}`
      )
      const nextFocus=providerHost.querySelector<HTMLButtonElement>('button.providerBtn:not(:disabled)')
      if(nextFocus?.isConnected)nextFocus.focus({preventScroll:true})
      else focusPasswordForm()
     }catch(e){
      if(signal?.aborted||ctrl.signal.aborted||mySeq!==provRefreshSeq)return
      renderLoginProviders(`${t('刷新可用登录方式失败（请检查网络连接）：|Failed to refresh sign-in options (check your connection): |ログイン方法の更新に失敗しました（接続を確認してください）：')}${message(e)}`,true)
      const nextFocus=providerHost.querySelector<HTMLButtonElement>('button.providerBtn:not(:disabled)')
      if(nextFocus?.isConnected)nextFocus.focus({preventScroll:true})
      else focusPasswordForm()
     }finally{
      if(provRefreshCtrl===ctrl)provRefreshCtrl=null
     }
    },
    inWeChat:/micromessenger/i.test(navigator.userAgent),
    signal
   })
   if(providerBox)kids.push(providerBox)
   providerHost.replaceChildren(...kids.filter((k):k is Node|string=>!!k))
  }
  renderLoginProviders()
  box.append(providerHost)
 }
 }else if(page==='invite'&&!token){
 const invHeading=title('邀请无效或已过期|Invitation invalid or expired|招待リンクが無効または期限切れです')
 invHeading.tabIndex=-1
 box.append(invHeading,hint('此邀请链接无效、已过期、已被撤销或已用尽，请联系管理员重新获取。|This invitation link is invalid, expired, revoked, or already used. Contact an administrator for a new one.|この招待リンクは無効・期限切れ・取り消し済み、または利用上限に達しています。管理者へお問い合わせください。'),row(link(login,'login','primary')))
 queueMicrotask(()=>{if(!signal?.aborted&&invHeading.isConnected)invHeading.focus({preventScroll:true})})
 }else if(register&&!token&&!state.site.registration){
 box.append(title(reg),hint('当前站点未开放公开注册，请使用管理员提供的邀请链接注册或返回登录。|Public registration is disabled on this site. Use an invitation link from an administrator or return to sign in.|公開登録は無効です。管理者から発行された招待リンクを使用するか、ログイン画面へ戻ってください。'),row(link(login,'login','primary')))
 }else if(reset&&!token&&!state.site.emailReset){
 box.append(title(forgot),hint('未启用邮件服务，自助找回密码不可用；如需重置密码请联系管理员获取一次性重置链接。|Email service is not enabled; self-service password reset is unavailable. Contact an administrator for a one-time reset link.|メールサービスが無効のため、セルフサービスでのパスワード再設定は利用できません。管理者に使い捨て再設定リンクの発行を依頼してください。'),row(link(login,'login')))
 }else if(code&&!state.site.emailLogin){
 box.append(title(otp),hint('邮箱验证码登录未开启。|Email sign-in is disabled.|メールコードログインは無効です。'),row(link(login,'login')))
 }else{
 const parseTermsVersion=(raw:unknown):number|null=>typeof raw==='number'&&Number.isInteger(raw)&&raw>=0?raw:null
 const termsVerLabel=(v:number)=>v===0
  ?t('内置通用提示（v0）|built-in generic notice (v0)|組み込み案内（v0）')
  :`v${v}`
 const curLang=normalizeLangCode(lang())
 let acknowledgedTermsVer:number|null=register?(savedDraft?.acknowledgedTermsVer!==undefined?savedDraft.acknowledgedTermsVer:parseTermsVersion(state.site.termsVersion)):null
 let termsVerPinned=register?Boolean(savedDraft?.termsVerPinned):false
 let formTouched=register?Boolean(savedDraft?.formTouched):false
 let termsLangChoice:PageLang|null=register&&savedDraft?.draftUiLang===curLang?(savedDraft.termsLangChoice??null):null
 let pendingTermsUpdate:{fromVer:number|null;toVer:number;effectiveAt:string}|null=register?(savedDraft?.pendingTermsUpdate??null):null
 let reviewedTermsVer:number|null=register?(savedDraft?.reviewedTermsVer??null):null
 let upcomingTerms:{version:number;effectiveAt:string}|null=null
 let reviewCompletedInModal=false
 const syncTermsDraft=()=>{
  if(register)saveDraft({formTouched,acknowledgedTermsVer,termsVerPinned,termsLangChoice,pendingTermsUpdate,reviewedTermsVer})
 }
 const termsVerSpan=h('span','termsVerTag')
 const upcomingNote=register?h('p','muted wrap'):null
 if(upcomingNote)upcomingNote.hidden=true
 const termsBanner=register?h('div','termsUpdateBanner stack'):null
 const termsBannerText=h('p','wrap')
 const termsReviewBtn=h('button','outline',t('查看新版《服务条款》|Review new Terms of Service|新しい利用規約を確認'))
 termsReviewBtn.type='button'
 termsReviewBtn.setAttribute('aria-haspopup','dialog')
 const termsBannerActions=h('div','row',termsReviewBtn)
 if(termsBanner){
  termsBanner.id='terms-banner-'+(++authConsentSeq)
  termsBanner.hidden=true
  termsBanner.tabIndex=-1
  termsBanner.append(termsBannerText,termsBannerActions)
 }
 let submitBtn:HTMLButtonElement|null=null
 let consentNoteId=''
 const syncSubmitDescribedBy=()=>{
  if(!submitBtn)return
  const ids:string[]=[]
  if(consentNoteId)ids.push(consentNoteId)
  if(termsBanner&&!termsBanner.hidden&&termsBanner.id)ids.push(termsBanner.id)
  if(ids.length)submitBtn.setAttribute('aria-describedby',ids.join(' '))
  else submitBtn.removeAttribute('aria-describedby')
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
   syncSubmitDescribedBy()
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
   syncSubmitDescribedBy()
   if(focusBanner)termsBanner.focus()
  }else{
   termsBanner.hidden=true
   syncSubmitDescribedBy()
  }
 }
 let openingLegal=false
 let legalOpenSeq=0
 signal?.addEventListener('abort',()=>{legalOpenSeq++;openingLegal=false},{once:true})
 const handleLegalChunkErr=(e:unknown,retryFn:()=>void,fromRetry:boolean)=>{
  if(signal?.aborted)return
  if(isChunkLoadError(e)){
   showChunkLoadNotice(message(e),{signal,focusRetry:fromRetry,onRetry:retryFn})
   return
  }
  if(isModuleExecError(e)){
   showChunkLoadNotice(message(e),{signal,focusRetry:fromRetry})
   return
  }
  fail(e)
 }
 const openTermsDialog=(trigger:HTMLElement|null,fromRetry=false)=>{
  if(openingLegal||signal?.aborted||(trigger&&!trigger.isConnected)||document.querySelector('dialog[open]'))return
  document.querySelectorAll('.chunkUpdateToast').forEach(el=>el.remove())
  const mySeq=++legalOpenSeq
  openingLegal=true
  reviewCompletedInModal=false
  const openLang=termsLangChoice||normalizeLangCode(lang())
  void lazyChunk(()=>import('./pages')).then(m=>{
   if(signal?.aborted||mySeq!==legalOpenSeq||(trigger&&!trigger.isConnected)||document.querySelector('dialog[open]'))return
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
    syncTermsDraft()
    renderTermsState(false)
   },
   onLangChange:(nextLang:PageLang)=>{
    if(signal?.aborted)return
    termsLangChoice=nextLang
    syncTermsDraft()
   },
   onClose:()=>{
    if(signal?.aborted)return
    if(reviewCompletedInModal){
     reviewCompletedInModal=false
     renderTermsState(true)
    }else if(trigger?.isConnected){
     trigger.focus({preventScroll:true})
    }
   }
  })
  }).catch(e=>{
   if(mySeq===legalOpenSeq)openingLegal=false
   if(signal?.aborted||mySeq!==legalOpenSeq||(trigger&&!trigger.isConnected))return
   handleLegalChunkErr(e,()=>openTermsDialog(trigger,true),fromRetry)
  }).finally(()=>{if(mySeq===legalOpenSeq)openingLegal=false})
 }
 termsReviewBtn.onclick=()=>openTermsDialog(termsReviewBtn)
 const consentNote=register?(()=>{
  const termsBtn=h('button','inlineLinkBtn',t('《服务条款》|Terms of Service|利用規約'))
  termsBtn.type='button'
  termsBtn.setAttribute('aria-haspopup','dialog')
  termsBtn.onclick=()=>openTermsDialog(termsBtn)
  const privacyBtn=h('button','inlineLinkBtn',t('《隐私政策》|Privacy Policy|プライバシーポリシー'))
  privacyBtn.type='button'
  privacyBtn.setAttribute('aria-haspopup','dialog')
  const openPrivacyDialog=(fromRetry=false)=>{
   if(openingLegal||signal?.aborted||!privacyBtn.isConnected||document.querySelector('dialog[open]'))return
   document.querySelectorAll('.chunkUpdateToast').forEach(el=>el.remove())
   const mySeq=++legalOpenSeq
   openingLegal=true
   void lazyChunk(()=>import('./pages')).then(m=>{
    if(signal?.aborted||mySeq!==legalOpenSeq||!privacyBtn.isConnected||document.querySelector('dialog[open]'))return
    m.openLegalModal('privacy',normalizeLangCode(lang()),privacyBtn)
   }).catch(e=>{
    if(mySeq===legalOpenSeq)openingLegal=false
    if(signal?.aborted||mySeq!==legalOpenSeq||!privacyBtn.isConnected)return
    handleLegalChunkErr(e,()=>openPrivacyDialog(true),fromRetry)
   }).finally(()=>{if(mySeq===legalOpenSeq)openingLegal=false})
  }
  privacyBtn.onclick=()=>openPrivacyDialog(false)
  const note=curLang==='en'
   ?h('p','legalConsent wrap','By signing up, you agree to the ',termsBtn,termsVerSpan,' and confirm you have read the ',privacyBtn,'.')
   :curLang==='ja'
   ?h('p','legalConsent wrap','登録すると、',termsBtn,termsVerSpan,'に同意し、',privacyBtn,'を読んだものとみなされます。')
   :h('p','legalConsent wrap','注册即表示同意',termsBtn,termsVerSpan,'，并已阅读',privacyBtn,'。')
  note.id='legal-consent-'+(++authConsentSeq)
  consentNoteId=note.id
  return note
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
 const displayNameInput=register?input('displayName','text',savedDraft?.displayName||''):null
 if(displayNameInput){
  displayNameInput.autocomplete='name'
  displayNameInput.placeholder=t('选填（1–40 字符，留空使用用户名）|Optional (1–40 chars; defaults to username)|任意（1〜40文字・空欄はユーザー名）')
  bindDraftInput(displayNameInput,()=>saveDraft({displayName:displayNameInput.value}))
 }
 const inviteConstraintHint=h('p','envNotice wrap')
 inviteConstraintHint.id='invite-constraint-'+(++authConsentSeq)
 inviteConstraintHint.hidden=true
 let lockedInviteEmail=''
 const pubEmailDomains=(register&&!token&&Array.isArray(state.site.registrationEmailDomains))
  ?state.site.registrationEmailDomains.map((x:unknown)=>String(x||'').trim()).filter(Boolean)
  :[]
 if(pubEmailDomains.length){
  email.required=true
  email.setAttribute('aria-describedby',inviteConstraintHint.id)
  const domList=pubEmailDomains.map((d:string)=>'@'+d).join(', ')
  const l=lang()
  inviteConstraintHint.textContent=l==='en'
   ?`Public registration is restricted to email addresses under: ${domList}`
   :l==='ja'
    ?`公開登録は次のドメインのメールアドレス専用です：${domList}`
    :`当前站点公开注册仅限以下域名邮箱：${domList}`
  inviteConstraintHint.hidden=false
 }
 const pubApprovalHint=(register&&!token&&state.site.registrationApproval===true)
  ?h('p','envNotice wrap',t('当前公开注册开启了管理员审核：提交后账号将进入待审核状态，审核通过后方可登录。|Admin approval is enabled for public registration: after submitting, your account will await approval before you can sign in.|公開登録は承認制です。送信後は管理者の承認完了後にログインできるようになります。'))
  :null
 const pwField=(reset||register)?password():null
 const pwInputEl=pwField?pwField.querySelector<HTMLInputElement>('input[name="password"]'):null
 if(pwInputEl){
  pwInputEl.autocomplete='new-password'
  if(savedDraft?.password)pwInputEl.value=savedDraft.password
  bindDraftInput(pwInputEl,()=>saveDraft({password:pwInputEl.value}))
 }
 const confirmInputEl=(reset||register)?input('confirmPassword','password',savedDraft?.confirmPassword||''):null
 if(confirmInputEl){
  confirmInputEl.autocomplete='new-password'
  bindDraftInput(confirmInputEl,()=>saveDraft({confirmPassword:confirmInputEl.value}))
 }
 const emailCode=!register&&!token
  ?sixDigitCode('邮箱 6 位验证码|6-digit email code|メールの6桁の確認コード',savedDraft?.code,value=>saveDraft({code:value}))
  :null
 const pwMeterBox=pwInputEl?attachPasswordMeter(pwInputEl,{
  confirmInput:confirmInputEl||undefined,
  getRefs:()=>[user.value,displayNameInput?.value||'',email.value,state.user?.username||'',state.user?.displayName||'',state.user?.email||''],
  watchInputs:[user,email,...(displayNameInput?[displayNameInput]:[])]
 }):null
 const authForm=topErrorForm(reset?'重置密码|Reset password|再設定':name,async v=>{
 if(emailCode)v.code=emailCode.value()
 if(code)return finish(await post('/login/code',v))
 if(reset||register){
  if(v.password!==v.confirmPassword)throw Error(t('两次输入的密码不一致|Passwords do not match|パスワードが一致しません'))
  delete v.confirmPassword
 }
 if(token&&(register||reset))v[register?'invite':'token']=token
 if(register){
  formTouched=true
  if(pendingTermsUpdate){
   renderTermsState(true)
   return
  }
  const dn=validateDisplayNameInput(String(v.displayName||''),true)
  if(dn.error)throw Error(dn.error)
  if(dn.value)v.displayName=dn.value
  else delete v.displayName
  if(lockedInviteEmail)v.email=lockedInviteEmail
  if(acknowledgedTermsVer!==null)v.termsVersion=acknowledgedTermsVer
  v.termsLang=termsLangChoice||normalizeLangCode(lang())
 }
 try{
  const r=await verified(register?'register':'reset',register?'/register':'/reset',v)
  if(pageGone())return
  clearAuthFormDraft()
  if(register&&r?.status==='active'){
   const verQueued=Boolean(r.verificationEmailQueued)
   await success()
   if(verQueued){
    queueMicrotask(()=>toast(t('注册成功，已向您的邮箱发送 6 位验证码，请通过页面顶部提示条完成邮箱验证。|Account created. A 6-digit verification code has been sent to your email — complete verification from the top banner.|登録が完了しました。メールアドレス宛に6桁の確認コードを送信しました。画面上部の案内バーから確認を完了してください。')))
   }
   return
  }
  if(reset){
   const hEl=title('密码已重设，所有设备已退出，请重新登录|Password reset — all devices signed out|パスワードを再設定しました（全端末からログアウト）')
   hEl.tabIndex=-1
   box.replaceChildren(
    hEl,
    hint('您的密码已更新，全部已登录设备均已安全退出，请使用新密码重新登录。|Your password has been updated and all signed-in devices have been logged out. Please sign in again with your new password.|パスワードを更新し、ログイン中の全端末からログアウトしました。新しいパスワードで再度ログインしてください。'),
    link(login,'login','primary')
   )
   hEl.focus({preventScroll:true})
   return
  }
  const isPending=r?.status==='pending'
  const doneHeading=title(isPending?'等待管理员审核|Pending approval|承認待ち':done)
  doneHeading.tabIndex=-1
  box.replaceChildren(
   doneHeading,
   ...(isPending?[hint('注册已提交，正在等待管理员审核；审核通过前暂无法登录或上传文件，审核通过后即可使用账号密码登录。|Registration submitted and awaiting administrator approval. You cannot sign in or upload files until approved; once approved, sign in with your account and password.|登録を受け付けました。管理者の承認待ちです。承認されるまでログインやアップロードはできません。承認後にログインできます。')]:[]),
   link(login,'login',isPending?'primary':'')
  )
  doneHeading.focus({preventScroll:true})
 }catch(e){
  if(pageGone())return
  if(register&&e instanceof ApiError&&e.status===409&&e.code==='terms_updated'){
   const curVer=parseTermsVersion(e.data?.currentTermsVersion)
   const subVer=parseTermsVersion(e.data?.submittedTermsVersion)??acknowledgedTermsVer
   const effAt=typeof e.data?.effectiveAt==='string'?e.data.effectiveAt:''
   if(curVer!==null){
    state.site.termsVersion=curVer
    pendingTermsUpdate={fromVer:subVer,toVer:curVer,effectiveAt:effAt}
    reviewedTermsVer=null
    syncTermsDraft()
    renderTermsState(true)
    return
   }
  }
  throw e
 }
 },register&&field(labels.username,user,true),displayNameInput&&field(labels.displayName,displayNameInput),!(reset&&token)&&field(labels.email,email,!register),inviteConstraintHint,emailCode&&div(row(send),emailCode.group),pwField,pwMeterBox,confirmInputEl&&field(reset?'确认新密码|Confirm new password|新しいパスワード（確認）':'确认密码|Confirm password|パスワードの確認',confirmInputEl,true),pubApprovalHint,consentNote,upcomingNote,termsBanner)
 if(register){
  submitBtn=authForm.querySelector<HTMLButtonElement>('button[type="submit"],button:not([type])')
  syncSubmitDescribedBy()
  const markTouched=()=>{if(!formTouched){formTouched=true;syncTermsDraft()}}
  authForm.addEventListener('input',markTouched,{once:true})
  authForm.addEventListener('compositionend',markTouched,{once:true})
 }
 const mountFormBody=(focusHeading=false)=>{
  const headingEl=title(name)
  const kids:Child[]=[headingEl,authForm]
  if(register){
   const providerHost=div()
   let provRefreshSeq=0
   let provRefreshCtrl:AbortController|null=null
   signal?.addEventListener('abort',()=>{provRefreshSeq++;provRefreshCtrl?.abort();provRefreshCtrl=null},{once:true})
   const focusLocalForm=()=>{
    if(user.isConnected)user.focus({preventScroll:true})
    else if(email.isConnected)email.focus({preventScroll:true})
   }
   const renderRegProviders=(noticeText='',noticeWarn=false):void=>{
    const availProviders=Array.isArray(state.site.providers)?state.site.providers:[]
    const inWeChat=/micromessenger/i.test(navigator.userAgent)
    const pKids:Child[]=[]
    if(noticeText){
     const note=h('p',noticeWarn?'error wrap':'envNotice wrap',noticeText)
     note.setAttribute('role',noticeWarn?'alert':'status')
     pKids.push(note)
    }
    const refreshOpts=async(failedPid:string,failedLabel:string)=>{
     if(signal?.aborted)return
     const mySeq=++provRefreshSeq
     provRefreshCtrl?.abort()
     const ctrl=new AbortController()
     provRefreshCtrl=ctrl
     try{
      const freshSite=await api('/site','GET',undefined,ctrl.signal)
      if(signal?.aborted||ctrl.signal.aborted||mySeq!==provRefreshSeq)return
      state.site=freshSite
      const nextRaw=Array.isArray(freshSite?.providers)?freshSite.providers:[]
      const nextVisible=token?nextRaw:(freshSite?.registration&&freshSite?.oauthAutoRegister?nextRaw.filter((p:Data)=>p&&p.allowRegister!==false):[])
      const stillAvailable=nextVisible.some((p:Data)=>p&&p.enabled!==false&&String(p.id||p)===failedPid)
      renderRegProviders(
       stillAvailable
        ?t('已刷新可用方式；若仍无法继续，请使用上方本地注册表单。|Options refreshed. If the issue continues, use the registration form above.|利用可能な方式を更新しました。続行できない場合は上の登録フォームをご利用ください。')
        :`${t('已更新可用方式：|Options updated: |利用可能な方式を更新しました：')}「${failedLabel}」${t('当前已不可用，请使用上方本地注册表单或其他可用方式。| is no longer available. Use the registration form above or another available option.| は現在利用できません。上の登録フォームまたは他の方式をご利用ください。')}`
      )
      const nextFocus=providerHost.querySelector<HTMLButtonElement>('button.providerBtn:not(:disabled)')
      if(nextFocus?.isConnected)nextFocus.focus({preventScroll:true})
      else focusLocalForm()
     }catch(e){
      if(signal?.aborted||ctrl.signal.aborted||mySeq!==provRefreshSeq)return
      renderRegProviders(`${t('刷新可用方式失败（请检查网络连接）：|Failed to refresh options (check your connection): |方式の更新に失敗しました（接続を確認してください）：')}${message(e)}`,true)
      const nextFocus=providerHost.querySelector<HTMLButtonElement>('button.providerBtn:not(:disabled)')
      if(nextFocus?.isConnected)nextFocus.focus({preventScroll:true})
      else focusLocalForm()
     }finally{
      if(provRefreshCtrl===ctrl)provRefreshCtrl=null
     }
    }
    if(token&&availProviders.length){
     const provBox=renderProviderButtons(availProviders,{
      action:'invite',
      divider:'或使用以下方式接受邀请|Or accept invite with|または外部アカウントで招待を受ける',
      onPick:p=>oauth(p,false,token),
      onFallback:focusLocalForm,
      onRefreshProviders:refreshOpts,
      inWeChat,
      signal
     })
     if(provBox)pKids.push(provBox,hint('已有本站账号请先登录，再到个人设置中绑定快捷登录，避免创建重复账号。|Already have an account on this site? Sign in first and link it in Settings to avoid creating a duplicate account.|すでにアカウントをお持ちの方は先にログインし、設定から連携してください（重複アカウント防止）。'))
    }else if(!token&&state.site.registration&&state.site.oauthAutoRegister&&availProviders.length){
     const regProviders=availProviders.filter((p:Data)=>p&&p.allowRegister!==false)
     const provBox=regProviders.length?renderProviderButtons(regProviders,{
      action:'register',
      divider:'或使用以下方式注册新账号|Or create an account with|または外部アカウントで新規登録',
      onPick:p=>oauth(p,false),
      onFallback:focusLocalForm,
      onRefreshProviders:refreshOpts,
      inWeChat,
      signal
     }):null
     if(provBox)pKids.push(provBox,hint('第三方首次登录将进入欢迎确认页并创建全新普通用户账号（绝不自动合并已有账号，不导入第三方头像）。已有账号请先使用本地账号登录再绑定。|First-time third-party sign-in opens a welcome screen to create a new standard account (never auto-merged with existing accounts; no third-party avatar imported). If you already have an account, sign in locally first.|初回の外部ログインでは歓迎確認画面から新規一般アカウントを作成します（既存アカウントの自動統合・外部アバター取込なし）。既存アカウントをお持ちの方は先にローカルログインしてください。'))
    }
    providerHost.replaceChildren(...pKids.filter((k):k is Node|string=>!!k))
   }
   renderRegProviders()
   kids.push(providerHost)
  }
  kids.push(link(back,'login'))
  box.replaceChildren(...kids.filter((k):k is Node|string=>!!k))
  if(focusHeading){headingEl.tabIndex=-1;headingEl.focus({preventScroll:true})}
 }
 if(token&&(register||reset)){
  let checkSeq=0
  let checkCtrl:AbortController|null=null
  signal?.addEventListener('abort',()=>{checkSeq++;checkCtrl?.abort();checkCtrl=null},{once:true})
  const checkToken=async(fromRetry=false)=>{
   if(signal?.aborted)return
   const seq=++checkSeq
   checkCtrl?.abort()
   const ctrl=new AbortController()
   checkCtrl=ctrl
   box.replaceChildren(h('div','loading',t('正在核验链接有效性…|Checking link validity…|リンクの有効性を確認中…')))
   try{
    const info=await api((register?'/invite/':'/reset/')+id(token),'GET',undefined,ctrl.signal)
    if(signal?.aborted||ctrl.signal.aborted||seq!==checkSeq)return
    if(register){
     lockedInviteEmail=''
     email.readOnly=false
     email.removeAttribute('aria-readonly')
     email.removeAttribute('aria-describedby')
     inviteConstraintHint.hidden=true
     inviteConstraintHint.textContent=''
     const lockedEmail=typeof info.email==='string'?info.email.trim():''
     const restrictedDom=typeof info.domain==='string'?info.domain.trim():''
     if(lockedEmail){
      lockedInviteEmail=lockedEmail
      email.value=lockedEmail
      email.readOnly=true
      email.setAttribute('aria-readonly','true')
      email.setAttribute('aria-describedby',inviteConstraintHint.id)
      email.required=true
      inviteConstraintHint.textContent=t('此邀请链接已限定为上述邮箱注册（不可修改）。|This invitation is locked to the email address above.|この招待リンクは上記のメールアドレス専用です（変更不可）。')
      inviteConstraintHint.hidden=false
     }else if(restrictedDom){
      email.required=true
      email.setAttribute('aria-describedby',inviteConstraintHint.id)
      const l=lang()
      inviteConstraintHint.textContent=l==='en'
       ?`This invitation is restricted to @${restrictedDom} email addresses.`
       :l==='ja'
        ?`この招待リンクは @${restrictedDom} のメールアドレス専用です。`
        :`此邀请链接仅限 @${restrictedDom} 域名邮箱注册。`
      inviteConstraintHint.hidden=false
     }
    }
    mountFormBody(fromRetry)
   }catch(e){
    if(signal?.aborted||ctrl.signal.aborted||seq!==checkSeq)return
    if(e instanceof ApiError&&(e.status===410||e.status===404)){
     clearAuthFormDraft()
     const invTitle=register
      ?'邀请无效或已过期|Invitation invalid or expired|招待リンクが無効または期限切れです'
      :'重置链接已失效|Reset link unavailable|リセットリンクは無効です'
     const invDesc=register
      ?'此邀请链接无效、已过期、已被撤销或已用尽，请联系管理员重新获取。|This invitation link is invalid, expired, revoked, or already used. Contact an administrator for a new one.|この招待リンクは無効・期限切れ・取り消し済み、または利用上限に達しています。管理者へお問い合わせください。'
      :'重置链接已失效或已使用，请联系管理员重新签发。|This reset link has expired or was already used. Contact an administrator for a new one.|このリセットリンクは期限切れまたは使用済みです。管理者に再発行をご依頼ください。'
     const invHeading=title(invTitle)
     invHeading.tabIndex=-1
     box.replaceChildren(invHeading,hint(invDesc),link(login,'login','primary'))
     invHeading.focus({preventScroll:true})
     return
    }
    const errEl=h('div','error',message(e))
    errEl.role='alert'
    const retryBtn=btn('重试|Retry|再試行',()=>void checkToken(true),'primary')
    box.replaceChildren(errEl,row(retryBtn,link(login,'login','outline')))
    if(fromRetry)retryBtn.focus({preventScroll:true})
   }finally{
    if(checkCtrl===ctrl)checkCtrl=null
   }
  }
  void checkToken(false)
 }else{
  mountFormBody(false)
 }
 }
 return guest(box)
}
function postLoginTargetLabel(route:string):string{
 const segs=route.split('/')
 const top=segs[0]||''
 if(top==='files'&&segs.length>1)return t('目标文件夹|the target folder|対象フォルダ')
 if(top==='search')return t('原搜索结果页|the search results page|元の検索結果ページ')
 if(top==='verify')return t('邮箱验证页|Email verification|メール確認ページ')
 if(Object.hasOwn(views,top))return t(views[top])
 if(Object.hasOwn(sections,top))return t(sections[top])
 return t(views.files)
}
export function oauthWelcomeScreen(success:(invited:boolean)=>unknown,signal?:AbortSignal){
 const draftKey='oauth-welcome'
 clearAuthFormDraft(draftKey)
 const savedDraft=activeAuthDraft&&activeAuthDraft.key===draftKey?activeAuthDraft:null
 const saveDraft=(patch:Partial<AuthFormDraft>)=>{Object.assign(ensureAuthDraft(draftKey),{draftUiLang:normalizeLangCode(lang())},patch)}
 const box=div()
 const parseTermsVersion=(raw:unknown):number|null=>typeof raw==='number'&&Number.isInteger(raw)&&raw>=0?raw:null
 const termsVerLabel=(v:number)=>v===0
  ?t('内置通用提示（v0）|built-in generic notice (v0)|組み込み案内（v0）')
  :`v${v}`
 void load(box,async()=>{
  let info:Data
  try{
   info=await api('/auth/pending','GET',undefined,signal)
  }catch(e){
   if(signal?.aborted)return []
   clearAuthFormDraft()
   const errTitle=title('无法继续首次登录注册|Unable to continue first-time registration|初回登録を続行できません')
   errTitle.tabIndex=-1
   const errText=e instanceof ApiError&&e.status===501&&e.code==='unavailable'
    ?t('当前无法通过快捷登录继续首次注册（该方式当前不可用，可能已停用或服务端配置已变更）。请返回登录页改用账号密码或其他可用方式。|Unable to continue first-time registration with quick sign-in (this method is currently unavailable—it may have been disabled or reconfigured). Return to the sign-in page to use your password or another available method.|外部ログインでの初回登録を続行できません（この方式は無効化または設定変更により利用できない可能性があります）。ログイン画面へ戻り、パスワードまたは他の方法をご利用ください。')
    :message(e)
   const errEl=h('div','error wrap',errText)
   errEl.role='alert'
   const pendingRet=readPostLogin()
   const hasRet=Boolean(pendingRet&&!pendingRet.startsWith('admin/')&&pendingRet!=='files')
   queueMicrotask(()=>{if(!signal?.aborted&&errTitle.isConnected)errTitle.focus({preventScroll:true})})
   return [
    errTitle,
    errEl,
    ...(hasRet?[hint('原访问目标在您返回登录页并完成登录后仍会保留。|Your original destination will be preserved after you return and sign in.|元の遷移先はログイン画面へ戻ってログインを完了した後に保持されます。')]:[]),
    row(link('返回登录页并选择其他方式|Return to sign in|ログイン画面へ戻る','login','primary'))
   ]
  }
  if(signal?.aborted)return []
  const provId=String(info.provider||'')
  const provLabel=providerName(provId,provId)
  const invited=info.invited===true
  const approvalRequired=info.approvalRequired===true
  const requireTotp=info.requireUserTotp===true
  const curLang=normalizeLangCode(lang())
  const rawReturnDest=invited?'':readPostLogin()
  const targetDest=rawReturnDest&&!rawReturnDest.startsWith('admin/')&&rawReturnDest!=='files'?rawReturnDest:''
  const targetLabel=targetDest?postLoginTargetLabel(targetDest):''
  let acknowledgedTermsVer:number|null=savedDraft?.acknowledgedTermsVer!==undefined?savedDraft.acknowledgedTermsVer:parseTermsVersion(info.termsVersion)
  let termsLangChoice:PageLang|null=savedDraft?.draftUiLang===curLang?(savedDraft.termsLangChoice??null):null
  let pendingTermsUpdate:{fromVer:number|null;toVer:number;effectiveAt:string}|null=savedDraft?.pendingTermsUpdate??null
  let reviewedTermsVer:number|null=savedDraft?.reviewedTermsVer??null
  const syncWelcomeTermsDraft=()=>{
   saveDraft({acknowledgedTermsVer,termsLangChoice,pendingTermsUpdate,reviewedTermsVer})
  }
  let upcomingTerms:{version:number;effectiveAt:string}|null=
   info.upcomingTerms&&typeof info.upcomingTerms==='object'&&info.upcomingTerms.effectiveAt
    ?{version:Number(info.upcomingTerms.version||0),effectiveAt:String(info.upcomingTerms.effectiveAt)}
    :null
  let reviewCompletedInModal=false
  const termsVerSpan=h('span','termsVerTag')
  const upcomingNote=h('p','muted wrap')
  upcomingNote.hidden=true
  const termsBanner=h('div','termsUpdateBanner stack')
  termsBanner.id='terms-banner-'+(++authConsentSeq)
  const termsBannerText=h('p','wrap')
  const termsReviewBtn=h('button','outline',t('查看新版《服务条款》|Review new Terms of Service|新しい利用規約を確認'))
  termsReviewBtn.type='button'
  termsReviewBtn.setAttribute('aria-haspopup','dialog')
  const termsBannerActions=h('div','row',termsReviewBtn)
  termsBanner.hidden=true
  termsBanner.tabIndex=-1
  termsBanner.append(termsBannerText,termsBannerActions)
  let welcomeSubmitBtn:HTMLButtonElement|null=null
  let consentNoteId=''
  const syncWelcomeDescribedBy=()=>{
   if(!welcomeSubmitBtn)return
   const ids:string[]=[]
   if(consentNoteId)ids.push(consentNoteId)
   if(!termsBanner.hidden&&termsBanner.id)ids.push(termsBanner.id)
   if(ids.length)welcomeSubmitBtn.setAttribute('aria-describedby',ids.join(' '))
   else welcomeSubmitBtn.removeAttribute('aria-describedby')
  }

  const renderTermsState=(focusBanner=false)=>{
   if(acknowledgedTermsVer===null){
    termsVerSpan.textContent=''
   }else if(acknowledgedTermsVer===0){
    termsVerSpan.textContent=curLang==='en'?' (built-in notice)':curLang==='ja'?'（組み込み案内）':'（内置通用提示）'
   }else{
    termsVerSpan.textContent=curLang==='en'?` (v${acknowledgedTermsVer})`:`（v${acknowledgedTermsVer}）`
   }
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
   if(pendingTermsUpdate){
    const toLabel=termsVerLabel(pendingTermsUpdate.toVer)
    const effStr=pendingTermsUpdate.effectiveAt?date(pendingTermsUpdate.effectiveAt):''
    const effPart=effStr?(curLang==='en'?` (effective ${effStr})`:curLang==='ja'?`（発効：${effStr}）`:`（生效于 ${effStr}）`):''
    termsBanner.hidden=false
    termsBanner.className='termsUpdateBanner warn stack'
    termsBanner.setAttribute('role','alert')
    termsBanner.removeAttribute('aria-live')
    const fromLabel=pendingTermsUpdate.fromVer===null?'':termsVerLabel(pendingTermsUpdate.fromVer)
    termsBannerText.textContent=pendingTermsUpdate.fromVer===null
     ?(curLang==='en'
       ?`The current Terms of Service are ${toLabel}${effPart}. Your form input has been kept — please review the current Terms before submitting again.`
       :curLang==='ja'
       ?`現在有効な利用規約は ${toLabel}${effPart} です。入力内容は保持されています。確認してから再度送信してください。`
       :`当前生效的《服务条款》为 ${toLabel}${effPart}，系统尚未确认您已查看该版本。您的已填内容已保留，请先查看后再重新提交。`)
     :(curLang==='en'
       ?`The Terms of Service changed from ${fromLabel} to ${toLabel}${effPart}. You have not been automatically marked as agreeing to the new version, and your input has been kept. Please review the new Terms, then submit again explicitly.`
       :curLang==='ja'
       ?`利用規約が ${fromLabel} から ${toLabel}${effPart} に更新されました。新版への同意は自動適用されず、入力内容は保持されています。確認のうえ改めて送信してください。`
       :`《服务条款》已从 ${fromLabel} 更新为 ${toLabel}${effPart}。系统不会默认为您同意新版条款，已填内容已保留；请先查看新版条款后再重新提交。`)
    termsReviewBtn.textContent=pendingTermsUpdate.fromVer===null
     ?t('查看当前《服务条款》|Review current Terms of Service|現在の利用規約を確認')
     :t('查看新版《服务条款》|Review new Terms of Service|新しい利用規約を確認')
    termsBannerActions.hidden=false
    syncWelcomeDescribedBy()
    if(focusBanner)termsBanner.focus()
   }else if(reviewedTermsVer!==null){
    const verLabel=termsVerLabel(reviewedTermsVer)
    termsBanner.hidden=false
    termsBanner.className='termsUpdateBanner ready stack'
    termsBanner.setAttribute('role','status')
    termsBanner.setAttribute('aria-live','polite')
    termsBannerText.textContent=curLang==='en'
     ?`You have viewed the current Terms of Service (${verLabel}). Your input is preserved — click Confirm & create account again to submit.`
     :curLang==='ja'
     ?`現在有効な利用規約（${verLabel}）を確認しました。入力内容は保持されています。もう一度「確認してアカウント作成」を押してください。`
     :`已查看当前生效的《服务条款》（${verLabel}）。已填内容已保留，请再次点击「确认创建账号」以提交。`
    termsReviewBtn.textContent=t('再次查看《服务条款》|View Terms of Service again|利用規約をもう一度見る')
    termsBannerActions.hidden=false
    syncWelcomeDescribedBy()
    if(focusBanner)termsBanner.focus()
   }else{
    termsBanner.hidden=true
    syncWelcomeDescribedBy()
   }
  }
  let openingLegal=false
  let legalOpenSeq=0
  signal?.addEventListener('abort',()=>{legalOpenSeq++;openingLegal=false},{once:true})
  const handleLegalChunkErr=(e:unknown,retryFn:()=>void,fromRetry:boolean)=>{
   if(signal?.aborted)return
   if(isChunkLoadError(e)){
    showChunkLoadNotice(message(e),{signal,focusRetry:fromRetry,onRetry:retryFn})
    return
   }
   if(isModuleExecError(e)){
    showChunkLoadNotice(message(e),{signal,focusRetry:fromRetry})
    return
   }
   fail(e)
  }
  const openTermsDialog=(trigger:HTMLElement|null,fromRetry=false)=>{
   if(openingLegal||signal?.aborted||(trigger&&!trigger.isConnected)||document.querySelector('dialog[open]'))return
   document.querySelectorAll('.chunkUpdateToast').forEach(el=>el.remove())
   const mySeq=++legalOpenSeq
   openingLegal=true
   reviewCompletedInModal=false
   const openLang=termsLangChoice||normalizeLangCode(lang())
   void lazyChunk(()=>import('./pages')).then(m=>{
    if(signal?.aborted||mySeq!==legalOpenSeq||(trigger&&!trigger.isConnected)||document.querySelector('dialog[open]'))return
    m.openLegalModal('terms',openLang,trigger,{
     onLoaded:(li:LegalModalInfo)=>{
      if(signal?.aborted)return
      termsLangChoice=li.readLang
      state.site.termsVersion=li.version
      upcomingTerms=li.upcoming&&li.upcoming.effectiveAt
       ?{version:Number(li.upcoming.version||0),effectiveAt:String(li.upcoming.effectiveAt)}
       :null
      const hadPending=pendingTermsUpdate!==null
      acknowledgedTermsVer=li.version
      if(hadPending){
       if(li.version>=pendingTermsUpdate!.toVer){
        pendingTermsUpdate=null
        reviewedTermsVer=li.version
        reviewCompletedInModal=true
       }else{
        reviewedTermsVer=null
       }
      }
      syncWelcomeTermsDraft()
      renderTermsState(false)
     },
     onLangChange:(nextLang:PageLang)=>{if(!signal?.aborted){termsLangChoice=nextLang;syncWelcomeTermsDraft()}},
     onClose:()=>{
      if(signal?.aborted)return
      if(reviewCompletedInModal){
       reviewCompletedInModal=false
       renderTermsState(true)
      }else if(trigger?.isConnected){
       trigger.focus({preventScroll:true})
      }
     }
    })
   }).catch(e=>{
    if(mySeq===legalOpenSeq)openingLegal=false
    if(signal?.aborted||mySeq!==legalOpenSeq||(trigger&&!trigger.isConnected))return
    handleLegalChunkErr(e,()=>openTermsDialog(trigger,true),fromRetry)
   }).finally(()=>{if(mySeq===legalOpenSeq)openingLegal=false})
  }
  termsReviewBtn.onclick=()=>openTermsDialog(termsReviewBtn)
  const termsBtn=h('button','inlineLinkBtn',t('《服务条款》|Terms of Service|利用規約'))
  termsBtn.type='button'
  termsBtn.setAttribute('aria-haspopup','dialog')
  termsBtn.onclick=()=>openTermsDialog(termsBtn)
  const privacyBtn=h('button','inlineLinkBtn',t('《隐私政策》|Privacy Policy|プライバシーポリシー'))
  privacyBtn.type='button'
  privacyBtn.setAttribute('aria-haspopup','dialog')
  const openPrivacyDialog=(fromRetry=false)=>{
   if(openingLegal||signal?.aborted||!privacyBtn.isConnected||document.querySelector('dialog[open]'))return
   document.querySelectorAll('.chunkUpdateToast').forEach(el=>el.remove())
   const mySeq=++legalOpenSeq
   openingLegal=true
   void lazyChunk(()=>import('./pages')).then(m=>{
    if(signal?.aborted||mySeq!==legalOpenSeq||!privacyBtn.isConnected||document.querySelector('dialog[open]'))return
    m.openLegalModal('privacy',normalizeLangCode(lang()),privacyBtn)
   }).catch(e=>{
    if(mySeq===legalOpenSeq)openingLegal=false
    if(signal?.aborted||mySeq!==legalOpenSeq||!privacyBtn.isConnected)return
    handleLegalChunkErr(e,()=>openPrivacyDialog(true),fromRetry)
   }).finally(()=>{if(mySeq===legalOpenSeq)openingLegal=false})
  }
  privacyBtn.onclick=()=>openPrivacyDialog(false)
  const consentNote=curLang==='en'
   ?h('p','legalConsent wrap','By creating an account, you agree to the ',termsBtn,termsVerSpan,' and confirm you have read the ',privacyBtn,'.')
   :curLang==='ja'
   ?h('p','legalConsent wrap','アカウントを作成すると、',termsBtn,termsVerSpan,'に同意し、',privacyBtn,'を読んだものとみなされます。')
   :h('p','legalConsent wrap','创建账号即表示同意',termsBtn,termsVerSpan,'，并已阅读',privacyBtn,'。')
  consentNote.id='legal-consent-'+(++authConsentSeq)
  consentNoteId=consentNote.id
  renderTermsState(false)

  const unameEl=input('username','text',savedDraft?.username??String(info.suggestedUsername||''))
  unameEl.autocomplete='username'
  unameEl.placeholder=t('1–64 字符（支持字母、汉字、数字及 _ . -）|1–64 chars (letters, numbers, _, ., -)|1〜64文字（文字・数字・_・.・-）')
  bindDraftInput(unameEl,()=>saveDraft({username:unameEl.value}))
  const dnameEl=input('displayName','text',savedDraft?.displayName??String(info.nickname||''))
  dnameEl.autocomplete='name'
  dnameEl.placeholder=t('选填（1–40 字符，留空使用用户名）|Optional (1–40 chars; defaults to username)|任意（1〜40文字・空欄はユーザー名）')
  bindDraftInput(dnameEl,()=>saveDraft({displayName:dnameEl.value}))
  const welcomeForm=topErrorForm('确认创建账号|Confirm & create account|確認してアカウント作成',async v=>{
   if(pendingTermsUpdate){
    renderTermsState(true)
    return
   }
   const dn=validateDisplayNameInput(String(v.displayName||''),true)
   if(dn.error)throw Error(dn.error)
   if(dn.value)v.displayName=dn.value
   else delete v.displayName
   if(acknowledgedTermsVer!==null)v.termsVersion=acknowledgedTermsVer
   v.termsLang=termsLangChoice||normalizeLangCode(lang())
   try{
    const r=await verified('register','/auth/complete',v)
    if(signal?.aborted||!box.isConnected)return
    clearAuthFormDraft()
    if(r?.status==='pending'){
     const pendHeading=title('等待管理员审核|Pending approval|承認待ち')
     pendHeading.tabIndex=-1
     const pendMsg=curLang==='en'
      ?`Your account has been created and linked with ${provLabel}, and is awaiting administrator approval. Once approved, sign in directly with ${provLabel}.`
      :curLang==='ja'
      ?`${provLabel} と連携した新規アカウントを作成しました。管理者の承認待ちです。承認後に ${provLabel} で直接ログインできます。`
      :`您的新账号已创建并关联「${provLabel}」快捷登录，正在等待管理员审核通过；审核通过后即可使用「${provLabel}」直接登录。`
     box.replaceChildren(
      pendHeading,
      h('p','muted wrap',pendMsg),
      link(login,'login','primary')
     )
     pendHeading.focus({preventScroll:true})
     return
    }
    const needsTotpSetup=Boolean(r?.totpSetupRequired)
    await success(invited)
    const welcomeToast=needsTotpSetup
     ?(curLang==='en'
      ?`Account created with ${provLabel}. Complete two-step verification setup to continue.`
      :curLang==='ja'
      ?`${provLabel} でアカウントを作成しました。二段階認証の設定を完了してください。`
      :`已通过「${provLabel}」创建账号，请先完成二次验证设置。`)
     :(curLang==='en'
      ?`Welcome! Account created and signed in with ${provLabel}.`
      :curLang==='ja'
      ?`ようこそ！${provLabel} でアカウントを作成しログインしました。`
      :`欢迎加入！已通过「${provLabel}」创建并登录账号。`)
    queueMicrotask(()=>toast(welcomeToast))
   }catch(e){
    if(signal?.aborted||!box.isConnected)return
    if(e instanceof ApiError&&e.status===409&&e.code==='terms_updated'){
     const curVer=parseTermsVersion(e.data?.currentTermsVersion)
     const subVer=parseTermsVersion(e.data?.submittedTermsVersion)??acknowledgedTermsVer
     const effAt=typeof e.data?.effectiveAt==='string'?e.data.effectiveAt:''
     if(curVer!==null){
      state.site.termsVersion=curVer
      pendingTermsUpdate={fromVer:subVer,toVer:curVer,effectiveAt:effAt}
      reviewedTermsVer=null
      syncWelcomeTermsDraft()
      renderTermsState(true)
      return
     }
    }
    if(e instanceof ApiError&&(
     (e.status===410&&e.code==='oauth_register_expired')||
     (e.status===501&&e.code==='unavailable')||
     (e.status===403&&e.code==='unbound')
    )){
     clearAuthFormDraft()
     const termHeading=title('无法继续首次登录注册|Unable to continue first-time registration|初回登録を続行できません')
     termHeading.tabIndex=-1
     const termText=e.status===501&&e.code==='unavailable'
      ?(curLang==='en'
       ?`Unable to complete registration with ${provLabel} (this quick sign-in method is currently unavailable—it may have been disabled or reconfigured). Return to the sign-in page to use your password or another available method.`
       :curLang==='ja'
       ?`${provLabel} での初回登録を完了できません（この外部ログインは無効化または設定変更により利用できない可能性があります）。ログイン画面へ戻り、パスワードまたは他の方法をご利用ください。`
       :`当前无法通过「${provLabel}」完成首次注册（该快捷登录方式当前不可用，可能已停用或服务端配置已变更）。请返回登录页改用账号密码或其他可用方式。`)
      :message(e)
     const termErr=h('div','error wrap',termText)
     termErr.setAttribute('role','alert')
     box.replaceChildren(
      termHeading,
      termErr,
      ...(targetDest?[hint('原访问目标在您返回登录页并完成登录后仍会保留。|Your original destination will be preserved after you return and sign in.|元の遷移先はログイン画面へ戻ってログインを完了した後に保持されます。')]:[]),
      row(link('返回登录页并选择其他方式|Return to sign in|ログイン画面へ戻る','login','primary'))
     )
     termHeading.focus({preventScroll:true})
     return
    }
    throw e
   }
  },
   field(labels.username,unameEl,true),
   field(labels.displayName,dnameEl,false),
   consentNote,
   upcomingNote,
   termsBanner
  )
  welcomeSubmitBtn=welcomeForm.querySelector<HTMLButtonElement>('button[type="submit"],button:not([type])')
  syncWelcomeDescribedBy()
  const cancelBtn=btn('取消（改用已有账号登录）|Cancel (sign in with existing account)|キャンセル（既存アカウントでログイン）',async()=>{
   clearAuthFormDraft()
   await del('/auth/pending').catch(()=>{})
   if(!signal?.aborted)go('login')
  },'outline')
  const introLine=curLang==='en'
   ?`Welcome! You authorized via ${provLabel}${invited?' (invite link)':''}. This third-party identity is not linked to any account here yet — confirm below to create a new standard account.`
   :curLang==='ja'
   ?`ようこそ！${provLabel} の認証が完了しました${invited?'（招待リンク）':''}。この外部アカウントは未連携のため、下から新しい一般アカウントを作成してください。`
   :`欢迎加入！您已通过「${provLabel}」完成授权${invited?'（受邀注册）':''}。该第三方身份尚未关联本站账号，请确认下方信息以创建全新的普通用户账号。`
  const notices:Child[]=[
   h('p','wrap',introLine),
   hint('安全说明：此流程会创建新账号，绝不按邮箱或用户名自动合并已有账号；无需设置单独密码，不会导入第三方头像，也不会占用账号邮箱。如您已有本站账号，请点击「取消」后先用本地账号登录，再到个人设置中绑定。|Security note: this creates a brand-new account and never auto-merges with existing accounts by email or username. No separate password is required, no third-party avatar is imported, and your account email stays unset. If you already have an account, cancel and sign in locally to link it in Settings.|安全上の注意：この手続きは新規アカウントを作成し、既存アカウントと自動統合しません。別途パスワードは不要で、外部アバターやメールも自動登録しません。既存アカウントがある場合はキャンセルしてログイン後に設定から連携してください。')
  ]
  if(approvalRequired){
   notices.push(h('p','envNotice wrap',t('当前公开注册开启了管理员审核：提交后账号将进入待审核状态，审核通过后方可使用该快捷登录进入网盘。|Admin approval is enabled for public registration: after submitting, your account will await approval before you can sign in.|公開登録は承認制です。送信後は管理者の承認完了後にログインできるようになります。')))
  }else if(requireTotp){
   const totpDestNote=targetLabel
    ?(curLang==='en'
     ?`This site requires two-step verification for standard users: right after creation you will be guided to bind an authenticator and save recovery codes, then continue to your original destination (${targetLabel}).`
     :curLang==='ja'
     ?`一般ユーザーには二段階認証が必須です。アカウント作成後、認証アプリの登録と復旧コードの保存を完了すると元の遷移先（${targetLabel}）へ進みます。`
     :`站点已要求普通用户开启二次验证：创建账号后将立即引导您绑定验证器应用并保存一次性恢复码，完成后将继续前往原目标页面（${targetLabel}）。`)
    :t('站点已要求普通用户开启二次验证：创建账号后将立即引导您绑定验证器应用并保存一次性恢复码，完成后即可进入网盘。|This site requires two-step verification for standard users: right after creation you will be guided to bind an authenticator and save recovery codes.|一般ユーザーには二段階認証が必須です。アカウント作成後、すぐに認証アプリの登録と復旧コードの保存へ進みます。')
   notices.push(h('p','envNotice wrap',totpDestNote))
  }else{
   const nextDestNote=targetLabel
    ?(curLang==='en'
     ?`Once created, you will be signed in automatically and continue to your original destination (${targetLabel}).`
     :curLang==='ja'
     ?`作成完了後、自動的にログインして元の遷移先（${targetLabel}）へ進みます。`
     :`完成创建后将自动登录，并继续前往原目标页面（${targetLabel}）。`)
    :t('完成创建后将自动登录并进入「我的文件」。|Once created, you will be signed in automatically and taken to My files.|作成完了後、自動的にログインして「マイファイル」へ進みます。')
   notices.push(h('p','envNotice wrap',nextDestNote))
  }
  const welcomeHeading=title('欢迎首次登录 · 创建账号|Welcome · Create account|初回ログイン・アカウント作成')
  welcomeHeading.tabIndex=-1
  queueMicrotask(()=>{
   if(!signal?.aborted&&welcomeHeading.isConnected&&!document.querySelector('dialog[open]')&&(!document.activeElement||document.activeElement===document.body)){
    welcomeHeading.focus({preventScroll:true})
   }
  })
  return [
   welcomeHeading,
   ...notices,
   welcomeForm,
   row(cancelBtn)
  ]
 })
 return guest(box)
}
// A single, user-initiated submission uses the server's own short-lived challenge.
export async function verified(scene:string,path:string,values:Data){
 try{return await post(path,values)}catch(e){
 if(!(e instanceof ApiError)||e.code!=='challenge_required')throw e
 }
 const progress=h('progress'),d=modal('正在安全验证|Verifying|認証中',progress)
 const dlgCtrl=new AbortController()
 d.addEventListener('close',()=>dlgCtrl.abort(),{once:true})
 try{
 let graphic=true
 let extRetry=false
 let localErr=''
 let powRetries=0
 while(d.open&&!dlgCtrl.signal.aborted){
 const challenge=await api('/captcha'+query({scene,...(graphic?{mode:'image'}:{})}),'GET',undefined,dlgCtrl.signal).catch(e=>{
  if(e instanceof ApiError&&e.status===501&&e.code==='unavailable')return null
  throw e
 })
 if(!d.open||dlgCtrl.signal.aborted)break
 const {bits,nonce,expiresIn,image,provider,siteKey,scriptUrl,prefix}:Data=challenge??{}
 if(!challenge||provider){
 progress.hidden=true
 const panel=div()
 panel.className='stack'
 const statusEl=h('p','muted wrap','')
 statusEl.setAttribute('role','status')
 const alertEl=h('p','error wrap','')
 alertEl.setAttribute('role','alert')
 alertEl.hidden=true
 const mountHost=div()
 panel.append(statusEl,alertEl,mountHost)
 d.append(panel)
 let retryErr=''
 try{
  if(!challenge||!nonce||typeof siteKey!=='string'||!siteKey.trim()){
   throw Error(t('当前验证渠道未配置完整，无法继续。请联系管理员或稍后重试。|Verification is not fully configured. Contact the administrator or try again later.|認証設定が不完全です。管理者に連絡するか、後で再試行してください。'))
  }
  const chMod=await lazyChunk(()=>import('./channels'))
  if(!d.open||dlgCtrl.signal.aborted)break
  const {proof,finish}=await chMod.externalChallenge(mountHost,String(provider),siteKey,scene,Number(expiresIn??120),{
   scriptUrl:typeof scriptUrl==='string'?scriptUrl:'',
   prefix:typeof prefix==='string'?prefix:'',
   closeTarget:d,
   signal:dlgCtrl.signal,
   forceRetry:extRetry,
   onStatus:msg=>{statusEl.textContent=msg}
  })
  let result:Data|undefined
  try{
   if(!d.open||dlgCtrl.signal.aborted)break
   statusEl.textContent=t('正在提交安全验证…|Submitting verification…|認証を送信中…')
   result=await post(path,{...values,...proof,nonce})
  }catch(postErr){
   if(postErr instanceof ApiError&&postErr.code==='challenge_required'){
    retryErr=t('服务端人机验证未通过或已超时（不会自动降级），请同页重试。|Server verification failed or timed out (no automatic downgrade). Please retry on this page.|サーバー検証に失敗またはタイムアウトしました（自動ダウングレードは行いません）。再試行してください。')
   }else{
    throw postErr
   }
  }finally{if(finish)await finish(result!==undefined&&d.open&&!dlgCtrl.signal.aborted)}
  // Return the server response even if the user closed the widget during submission or feedback.
  if(result!==undefined)return result
 }catch(extErr){
  if(!d.open||dlgCtrl.signal.aborted)break
  if(extErr instanceof ApiError&&extErr.code!=='challenge_required')throw extErr
  retryErr=message(extErr)
 }
 if(!d.open||dlgCtrl.signal.aborted)break
 statusEl.textContent=''
 alertEl.textContent=retryErr||t('人机验证未完成，请同页重试。|Verification did not complete. Please retry on this page.|認証が完了しませんでした。再試行してください。')
 alertEl.hidden=false
 mountHost.replaceChildren()
 const act=await new Promise<'retry'|'cancel'>(resolve=>{
  const cancel=()=>resolve('cancel')
  d.addEventListener('close',cancel,{once:true})
  const choose=(val:'retry'|'cancel')=>{d.removeEventListener('close',cancel);resolve(val)}
  const retryBtn=btn('同页重试|Retry on this page|同一ページで再試行',()=>choose('retry'),'primary')
  const closeBtn=btn(closeText,()=>choose('cancel'),'outline')
  panel.append(row(retryBtn,closeBtn))
  retryBtn.focus({preventScroll:true})
 })
 panel.remove()
 progress.hidden=false
 if(act==='cancel'||!d.open)break
 extRetry=true
 continue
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
 const pic=img(image)
 pic.alt=t('图形验证码|Verification challenge image|画像認証コード')
 const errNote=localErr?h('p','error wrap',localErr):null
 if(errNote)errNote.setAttribute('role','alert')
 panel.append(
  ...(errNote?[errNote]:[]),
  topErrorForm('验证|Verify|認証',()=>choose('verify'),pic,field('输入图片中的字符|Enter the characters shown|画像の文字を入力',answer,true)),
  row(btn('换一张|New image|別の画像',()=>choose('retry')),btn('计算验证|Use automatic check|自動認証',()=>choose('auto')))
 )
 answer.focus()
 })
 panel.remove();progress.hidden=false;localErr=''
 if(action==='cancel')break
 if(action==='verify'){
  try{
   return await post(path,{...values,nonce,answer:answer.value.trim()})
  }catch(postErr){
   if(postErr instanceof ApiError&&postErr.code==='challenge_required'&&d.open){
    localErr=t('验证码错误或已过期，请重试或切换计算验证。|Incorrect or expired code. Try again or switch to automatic check.|認証コードが誤っているか期限切れです。再試行するか自動認証に切り替えてください。')
    continue
   }
   throw postErr
  }
 }
 graphic=action!=='auto'
 continue
 }
 if(![16,20].includes(bits)||!nonce||!crypto.subtle)throw Error(t('无法完成验证|Verification unavailable|認証できません'))
 const expires=Date.now()+expiresIn*1000,encoder=new TextEncoder()
 let submitted=false
 while(d.open&&!dlgCtrl.signal.aborted&&Date.now()<expires){
 const answers=await Promise.all(Array.from({length:64},async()=>{
 const answer=crypto.randomUUID()
 const bytes=await crypto.subtle.digest('SHA-256',encoder.encode(nonce+':'+answer))
 return (new DataView(bytes).getUint32(0) >>> (32-bits))===0?answer:null
 }))
 const answer=answers.find(Boolean)
 if(answer&&d.open){
  submitted=true
  try{
   return await post(path,{...values,nonce,answer})
  }catch(postErr){
   if(postErr instanceof ApiError&&postErr.code==='challenge_required'&&d.open){
    break
   }
   throw postErr
  }
 }
 }
 if(submitted&&d.open&&++powRetries<=1)continue
 break
 }
 throw Error(t('验证已中止|Verification stopped|認証を中止しました'))
 }finally{dlgCtrl.abort();d.close()}
}
let providerGroupSeq=0
export function providerName(k:string,fallback=''){
 const names:Data={google:'Google',microsoft:'Microsoft',github:'GitHub',wechat:'微信扫码|WeChat QR|WeChat QR','wechat-in':'微信|WeChat|WeChat','wechat-union':'微信|WeChat|WeChat',alipay:'支付宝|Alipay|Alipay',apple:'Apple',qq:'QQ',oidc:'OIDC',oauth2:'OAuth2'}
 return t(names[k]||fallback||k)
}
// Button-specific labels aligned with U6.1a §3 (WeChat QR / in-app distinction).
// Named vendor official copy (SB-01) and brand logos (SB-06..08) remain undecided, so no unauthorized brand strings or substitute trademarks are used.
function providerButtonLabel(k:string,fallback='',defName=''){
 const custom=fallback.trim()
 const def=providerName(k,defName)
 const rawDef=defName.trim()
 const idKey=k.trim().toLowerCase()
 if(custom&&custom!==def&&custom!==rawDef&&custom.toLowerCase()!==idKey)return custom
 if(k==='wechat')return t('微信扫码登录|WeChat QR|WeChat QR')
 if(k==='wechat-in')return t('微信一键登录|WeChat|WeChat')
 return def
}
export function resolveVisibleProviderLabels(
 providers:Data[],
 opts?:{forButton?:boolean;extraVisibleLabels?:string[]}
):Map<string,{label:string;channelLabel:string;disambiguated:boolean}>{
 const curLang=normalizeLangCode(lang())
 const entries:{id:string;baseLabel:string;channelLabel:string;defaultLabel:string;isCustom:boolean}[]=[]
 const seen=new Set<string>()
 for(const p of providers){
  if(!p)continue
  const pid=String(p.id||p).trim()
  if(!pid)continue
  const idKey=pid.toLowerCase()
  if(seen.has(idKey))continue
  seen.add(idKey)
  const defName=typeof p==='object'?String(p.name||'').trim():''
  const customRaw=typeof p==='object'?String(p.displayName||'').trim():''
  const channelLabel=providerName(pid,defName)
  const defaultLabel=opts?.forButton?providerButtonLabel(pid,'',defName):channelLabel
  const isCustom=Boolean(
   customRaw&&
   customRaw!==defName&&
   customRaw.toLowerCase()!==idKey&&
   customRaw!==channelLabel&&
   customRaw!==defaultLabel
  )
  entries.push({id:pid,baseLabel:isCustom?customRaw:defaultLabel,channelLabel,defaultLabel,isCustom})
 }
 const counts=new Map<string,number>()
 for(const extra of opts?.extraVisibleLabels||[]){
  const k=extra.trim().toLowerCase()
  if(k)counts.set(k,(counts.get(k)||0)+1)
 }
 for(const e of entries){
  const k=e.baseLabel.toLowerCase()
  counts.set(k,(counts.get(k)||0)+1)
 }
 const out=new Map<string,{label:string;channelLabel:string;disambiguated:boolean}>()
 for(const e of entries){
  const dup=(counts.get(e.baseLabel.toLowerCase())||0)>1
  const needSuffix=dup&&e.baseLabel.toLowerCase()!==e.channelLabel.toLowerCase()&&(e.isCustom||e.baseLabel.toLowerCase()!==e.defaultLabel.toLowerCase())
  const label=needSuffix
   ?(curLang==='en'?`${e.baseLabel} (${e.channelLabel})`:`${e.baseLabel}（${e.channelLabel}）`)
   :e.baseLabel
  out.set(e.id,{label,channelLabel:e.channelLabel,disambiguated:needSuffix})
 }
 return out
}
function providerAccessibleName(label:string,action:'login'|'register'|'invite'){
 const curLang=normalizeLangCode(lang())
 if(action==='invite'){
  if(curLang==='en')return `Accept invite with ${label}`
  if(curLang==='ja')return `${label} で招待を受ける`
  return `使用 ${label} 接受邀请`
 }
 if(action==='register'){
  if(curLang==='en')return `Sign up with ${label}`
  if(curLang==='ja')return `${label} で新規登録`
  return `使用 ${label} 注册`
 }
 if(curLang==='en')return `Sign in with ${label}`
 if(curLang==='ja')return `${label} でログイン`
 return label.endsWith('登录')?label:`使用 ${label} 登录`
}
// Shared login-button renderer used by both the actual sign-in/register screens (U6) and A12 live preview (ADM-12.1).
// Renders nothing (no divider or placeholder) when zero active providers are available (IDP-09 / D35).
// Generic OIDC/OAuth2 uses the project's original AGPL neutral key SVG (U6.1a §3 / login-button-branding §4.2);
// named vendors intentionally omit brand icons until official asset licensing (Q5 / SB-06..08) is decided.
export function renderProviderButtons(providers:Data[],opts:{preview?:boolean;onPick?:(providerId:string)=>unknown;onFallback?:()=>void;onRefreshProviders?:(failedPid:string,failedLabel:string)=>Promise<void>|void;divider?:string;action?:'login'|'register'|'invite';inWeChat?:boolean;signal?:AbortSignal}={}):HTMLElement|null{
 const active=providers.filter(p=>p&&p.enabled!==false&&String(p.id||p).trim()!=='')
 if(!active.length)return null
 const act=opts.action||'login'
 const headingId='provider-group-'+(++providerGroupSeq)
 const gridCls=active.length===1?'providerGrid single':active.length>=3&&active.length%2===1?'providerGrid oddLast':'providerGrid'
 const grid=h('div',gridCls)
 grid.setAttribute('role','group')
 grid.setAttribute('aria-labelledby',headingId)
 const alertHost=div()
 alertHost.hidden=true
 const buttons:HTMLButtonElement[]=[]
 let busy=false
 const resetGroup=()=>{
  busy=false
  grid.removeAttribute('aria-disabled')
  for(const b of buttons){
   b.disabled=false
   if(!b.dataset.unavailable)b.removeAttribute('aria-disabled')
   b.removeAttribute('aria-busy')
   b.classList.remove('loadingBtn')
   const lbl=b.querySelector<HTMLElement>('.providerLabel')
   if(lbl&&b.dataset.baseLabel)lbl.textContent=b.dataset.baseLabel
  }
 }
 const resolvedLabels=resolveVisibleProviderLabels(active,{forButton:true})
 for(const p of active){
  const pid=String(p.id||p).trim()
  const resolved=resolvedLabels.get(pid)
  const label=resolved?.label||providerButtonLabel(pid,String(p.displayName||''),String(p.name||''))
  const accessible=providerAccessibleName(label,act)
  const el=h('button','outline providerBtn'+(opts.preview?' previewBtn':''))
  el.type='button'
  el.dataset.baseLabel=label
  el.setAttribute('aria-label',accessible)
  if(!opts.preview&&resolved?.disambiguated)el.title=label
  if(pid==='oidc'||pid==='oauth2'){
   const iconWrap=h('span','providerIcon',glyph('key'))
   iconWrap.setAttribute('aria-hidden','true')
   el.append(iconWrap)
  }
  const labelEl=h('span','providerLabel wrap',label)
  el.append(labelEl)
  if(opts.preview){
   el.setAttribute('aria-disabled','true')
   el.title=t('预览按钮（不会发起外部授权）|Preview button (does not start external sign-in)|プレビューボタン（外部認証は開始しません）')
   el.onclick=e=>e.preventDefault()
  }else if(opts.onPick){
   el.onclick=()=>{
    if(busy||el.dataset.unavailable)return
    busy=true
    alertHost.hidden=true
    alertHost.replaceChildren()
    grid.setAttribute('aria-disabled','true')
    el.setAttribute('aria-busy','true')
    el.classList.add('loadingBtn')
    labelEl.textContent=label+'…'
    for(const b of buttons){
     b.disabled=true
     b.setAttribute('aria-disabled','true')
    }
    void Promise.resolve(opts.onPick!(pid)).catch(e=>{
     if(opts.signal?.aborted||!grid.isConnected)return
     resetGroup()
     const temporary=e instanceof ApiError&&e.status===503&&e.code==='provider'
     if(temporary||(e instanceof ApiError&&e.status===501&&e.code==='unavailable')){
      const unavailable=t('暂时不可用|Temporarily unavailable|一時的に利用できません')
      if(temporary){
       // Only the provider that failed this start request, until refresh.
       el.dataset.unavailable='1'
       el.setAttribute('aria-disabled','true')
       el.setAttribute('aria-label',accessible+' · '+unavailable)
       el.append(h('small','wrap',unavailable))
      }
      const msgTxt=temporary?label+' · '+unavailable:act==='login'
       ?`${t('当前无法使用|Unable to use |現在利用できません：')}「${label}」${t('（该快捷登录方式当前不可用，可能已停用或配置已变更）。请改用账号密码、其他可用方式，或刷新当前可用登录列表。| right now (this quick sign-in method is unavailable—it may have been disabled or reconfigured). Use your password, another available option, or refresh the sign-in list.|（この外部ログインは無効化または設定変更により利用できない可能性があります）。パスワードまたは他の方法をご利用いただくか、一覧を更新してください。')}`
       :`${t('当前无法使用|Unable to use |現在利用できません：')}「${label}」${t('（该快捷登录方式当前不可用，可能已停用或配置已变更）。请改用上方本地注册表单、其他可用方式，或刷新当前可用列表。| right now (this quick sign-in method is unavailable—it may have been disabled or reconfigured). Use the local registration form above, another available option, or refresh the list.|（この外部ログインは無効化または設定変更により利用できない可能性があります）。上のローカル登録フォームまたは他の方法をご利用いただくか、一覧を更新してください。')}`
      const errP=h('p','error wrap',msgTxt)
      errP.setAttribute('role','alert')
      const actionBtns:HTMLButtonElement[]=[]
      if(opts.onFallback){
       const fbBtn=btn(
        act==='login'?'改用密码登录|Use password sign-in|パスワードでログイン':'改用本地表单继续|Continue with local form|ローカルフォームで続行',
        ()=>opts.onFallback!(),
        'primary'
       )
       actionBtns.push(fbBtn)
      }
      if(opts.onRefreshProviders){
       const refBtn:HTMLButtonElement=btn(
        act==='login'?'刷新可用登录方式|Refresh sign-in options|ログイン方法を更新':'刷新可用方式|Refresh options|方式を更新',
        async()=>{
         if(opts.signal?.aborted)return
         refBtn.disabled=true
         try{await opts.onRefreshProviders!(pid,label)}finally{if(refBtn.isConnected)refBtn.disabled=false}
        },
        'outline'
       )
       actionBtns.push(refBtn)
      }
      alertHost.replaceChildren(errP,...(actionBtns.length?[row(...actionBtns)]:[]))
      alertHost.hidden=false
      if(actionBtns[0]?.isConnected)actionBtns[0].focus({preventScroll:true})
      else if(el.isConnected)el.focus({preventScroll:true})
      return
     }
     toast(message(e),true)
     if(el.isConnected)el.focus()
    })
   }
  }
  buttons.push(el)
  grid.append(el)
 }
 if(!opts.preview&&opts.onPick){
  const onPageShow=(ev:PageTransitionEvent)=>{
   if(!grid.isConnected){window.removeEventListener('pageshow',onPageShow);return}
   if(ev.persisted&&busy)resetGroup()
  }
  window.addEventListener('pageshow',onPageShow,opts.signal?{signal:opts.signal}:undefined)
 }
 const dividerLabel=h('span','muted',t(opts.divider||'或使用以下方式登录|Or sign in with|または以下でログイン'))
 dividerLabel.id=headingId
 const wechatNote=opts.inWeChat
  ?hint('当前处于微信内置浏览器，部分外部登录方式可能受限；如需使用其他快捷登录，请在系统浏览器中打开本页。|WeChat in-app browser detected: some external sign-in options may be restricted. Open this page in your system browser for other options.|WeChat内ブラウザを検出しました。他の外部ログインを使う場合は、標準ブラウザでこのページを開いてください。')
  :null
 return h('div','stack providerSection',
  h('div','providerDivider',dividerLabel),
  alertHost,
  grid,
  wechatNote
 )
}
export async function oauth(provider:string,bind=false,invite=''){
 const body:Data={bind}
 if(invite)body.invite=invite
 else if(!bind){
  const retTo=readPostLogin()
  if(retTo&&!retTo.startsWith('admin/'))body.returnTo='/#/'+retTo
 }
 const result=await post('/auth/'+id(provider)+'/start',body)
 const target=new URL(result.url)
 if(target.protocol!=='https:'&&!(target.protocol==='http:'&&target.hostname==='127.0.0.1'))throw Error(t('登录地址不可用|Invalid sign-in address|ログイン先が無効です'))
 location.assign(target.href)
}
