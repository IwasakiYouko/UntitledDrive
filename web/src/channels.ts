// SPDX-License-Identifier: AGPL-3.0-only
import {div,lang,normalizeLangCode,t} from './ui'
import type {Data} from './api'

export type CaptchaProviderId='turnstile'|'hcaptcha'|'recaptcha'|'friendly'|'tencent'|'aliyun'|'geetest'
export type CaptchaRuntimeState='unconfigured'|'script_missing'|'pending_load'|'loading'|'ready'|'failed'
export interface CaptchaLoadInfo{configured:boolean;scriptUrl?:string}

const widgets=()=>window as Window & Record<string,any>
const loadingPromises=new Map<string,Promise<void>>()
const failedReasons=new Map<string,string>()
const retrySeq=new Map<string,number>()
let mountSeq=0

// Strictly allow same-origin relative script paths only so existing CSP (`script-src 'self'`)
// and outbound isolation remain intact until external vendor CDN admission is explicitly approved.
export function isAllowedLocalScriptUrl(raw?:unknown):raw is string{
 if(typeof raw!=='string')return false
 if(!raw||raw.length>256||!raw.startsWith('/')||raw.startsWith('//'))return false
 if(raw.includes('..')||/[\\?#\s\x00-\x1f\x7f]/.test(raw))return false
 return true
}

export function isProviderReady(name:string):boolean{
 const w=widgets()
 switch(name){
 case 'turnstile':return typeof w.turnstile?.render==='function'
 case 'hcaptcha':return typeof w.hcaptcha?.render==='function'
 case 'recaptcha':return typeof (w.grecaptcha?.enterprise?.render||w.grecaptcha?.render)==='function'
 case 'friendly':return typeof w.frcaptcha?.createWidget==='function'||typeof w.friendlyChallenge?.WidgetInstance==='function'
 case 'tencent':return typeof w.TencentCaptcha==='function'
 case 'aliyun':return typeof w.initAliyunCaptcha==='function'
 case 'geetest':return typeof w.initGeetest4==='function'
 default:return false
 }
}

export const supported=isProviderReady

export function providerState(name:string,info:CaptchaLoadInfo):{state:CaptchaRuntimeState;error?:string}{
 if(!info.configured)return {state:'unconfigured'}
 if(isProviderReady(name)){
  failedReasons.delete(name)
  return {state:'ready'}
 }
 if(!isAllowedLocalScriptUrl(info.scriptUrl)){
  failedReasons.delete(name)
  return {state:'script_missing'}
 }
 if(loadingPromises.has(name))return {state:'loading'}
 const err=failedReasons.get(name)
 if(err)return {state:'failed',error:err}
 return {state:'pending_load'}
}

export function clearProviderFailure(name:string){
 failedReasons.delete(name)
}

export function ensureProviderLoaded(
 name:string,
 scriptUrl?:string,
 opts?:{forceRetry?:boolean;timeoutMs?:number;signal?:AbortSignal}
):Promise<void>{
 if(opts?.signal?.aborted)return Promise.reject(Error(t('已取消加载验证组件。|Widget loading cancelled.|認証部品の読み込みを中止しました。')))
 if(isProviderReady(name)){
  failedReasons.delete(name)
  return Promise.resolve()
 }
 if(!isAllowedLocalScriptUrl(scriptUrl)){
  const msg=t('未配置同源验证组件脚本路径（现行 CSP 与隔离策略禁止擅自加载未准入外部脚本）。|No same-origin verification widget script path is configured (current CSP & isolation rules block unapproved external scripts).|同一オリジンの認証スクリプト経路が未設定です（現行CSP・隔離方針により未承認の外部スクリプトは読み込みません）。')
  failedReasons.set(name,msg)
  return Promise.reject(Error(msg))
 }
 if(!opts?.forceRetry){
  const existing=loadingPromises.get(name)
  if(existing)return existing
 }
 failedReasons.delete(name)
 const attempt=(retrySeq.get(name)||0)+1
 retrySeq.set(name,attempt)
 const stale=document.querySelectorAll<HTMLScriptElement>(`script[data-drive-captcha="${name}"]`)
 for(const s of stale)s.remove()

 const p=new Promise<void>((resolve,reject)=>{
  const el=document.createElement('script')
  el.async=true
  el.defer=true
  el.dataset.driveCaptcha=name
  el.src=attempt>1?`${scriptUrl}?retry=${attempt}`:scriptUrl
  let settled=false
  const cleanup=()=>{
   clearTimeout(timer)
   el.onload=null
   el.onerror=null
   opts?.signal?.removeEventListener('abort',onAbort)
  }
  const failLoad=(msg:string,record=true)=>{
   if(settled)return
   settled=true
   cleanup()
   el.remove()
   if(loadingPromises.get(name)===p){
    loadingPromises.delete(name)
    if(record)failedReasons.set(name,msg)
   }
   reject(Error(msg))
  }
  const onAbort=()=>failLoad(t('已取消加载验证组件。|Widget loading cancelled.|認証部品の読み込みを中止しました。'),false)
  const timer=window.setTimeout(()=>{
   failLoad(t('验证组件加载超时，请重试。|Verification widget timed out while loading. Please retry.|認証部品の読み込みがタイムアウトしました。再試行してください。'))
  },opts?.timeoutMs??10000)
  opts?.signal?.addEventListener('abort',onAbort,{once:true})
  el.onerror=()=>{
   failLoad(t('验证组件脚本加载失败，请检查同源资源后同页重试。|Failed to load verification widget script. Check same-origin asset and retry.|認証部品スクリプトの読み込みに失敗しました。再試行してください。'))
  }
  el.onload=()=>{
   if(settled)return
   if(isProviderReady(name)){
    settled=true
    cleanup()
    if(loadingPromises.get(name)===p)loadingPromises.delete(name)
    failedReasons.delete(name)
    resolve()
    return
   }
   failLoad(t('验证组件脚本已载入，但未注册预期官方接口。|Verification widget script loaded without registering the expected official API.|認証部品スクリプトは読み込まれましたが公式APIが登録されていません。'))
  }
  document.head.append(el)
 })
 loadingPromises.set(name,p)
 return p
}

function currentUiTheme():'light'|'dark'{
 const dt=document.documentElement.dataset.mode
 return dt==='dark'||dt==='black'?'dark':'light'
}

interface CaptchaSubmission{
 proof:Data
 finish?:(accepted:boolean)=>Promise<boolean>
}

export async function externalChallenge(
 host:HTMLElement,
 provider:string,
 siteKey:string,
 scene:string,
 seconds:number,
 opts?:{
  scriptUrl?:string
  prefix?:string
  closeTarget?:HTMLDialogElement
  signal?:AbortSignal
  forceRetry?:boolean
  onStatus?:(msg:string)=>void
 }
):Promise<CaptchaSubmission>{
 const dlg=opts?.closeTarget||(host instanceof HTMLDialogElement?host:null)
 const cancelled=()=>opts?.signal?.aborted||(dlg&&!dlg.open)
 if(cancelled())throw Error(t('验证已中止|Verification stopped|認証を中止しました'))
 if(!siteKey.trim())throw Error(t('验证组件配置不完整，无法继续。|Verification is not fully configured. Cannot continue.|認証設定が不完全なため続行できません。'))
 const deadline=Date.now()+seconds*1000
 opts?.onStatus?.(t('正在按需加载验证组件…|Loading verification component on demand…|認証部品をオンデマンドで読み込み中…'))
 await ensureProviderLoaded(provider,opts?.scriptUrl,{forceRetry:opts?.forceRetry,signal:opts?.signal})
 if(cancelled())throw Error(t('验证已中止|Verification stopped|認証を中止しました'))
 opts?.onStatus?.(t('请完成下方人机验证。|Complete the verification below.|下の認証を完了してください。'))

 const w=widgets()
 const uiLang=normalizeLangCode(lang())
 const themeMode=currentUiTheme()
 const area=div()
 area.className='stack captchaMount'
 area.setAttribute('role','group')
 area.setAttribute('aria-label',t('人机验证|Human verification|本人が操作していることの確認'))
 host.append(area)

 return new Promise<CaptchaSubmission>((resolve,reject)=>{
  let clean=()=>{},ended=false
  const setCleanup=(fn:()=>void)=>{
   if(ended){try{fn()}catch{}}
   else clean=fn
  }
  const stop=()=>{
   if(ended)return
   ended=true
   clearTimeout(timer)
   dlg?.removeEventListener('close',onCancel)
   opts?.signal?.removeEventListener('abort',onCancel)
   try{clean()}catch{}
   area.remove()
  }
  const failChallenge=(reason:'cancel'|'expired'|'error'='cancel')=>{
   if(ended)return
   stop()
   const msg=reason==='expired'
    ?t('验证已过期，请同页重试。|Verification expired. Please retry.|認証の有効期限が切れました。再試行してください。')
    :reason==='error'
     ?t('验证组件执行失败，请同页重试。|Verification widget encountered an error. Please retry.|認証部品でエラーが発生しました。再試行してください。')
     :t('验证中止或超时，请重试。|Verification stopped or expired. Retry.|中止または期限切れです。再試行してください。')
   reject(Error(msg))
  }
  const onCancel=()=>failChallenge('cancel')
  const remaining=deadline-Date.now()
  const timer=window.setTimeout(()=>failChallenge('expired'),remaining)
  if(!Number.isFinite(remaining)||remaining<=0)return failChallenge('expired')
  dlg?.addEventListener('close',onCancel,{once:true})
  opts?.signal?.addEventListener('abort',onCancel,{once:true})
  const validAnswer=(answer:unknown):answer is string=>{
   if(ended)return false
   if(cancelled()||Date.now()>=deadline||typeof answer!=='string'||!answer.trim()){
    failChallenge(cancelled()?'cancel':Date.now()>=deadline?'expired':'error')
    return false
   }
   return true
  }
  const success=(answer:unknown,fields:Data={})=>{
   if(!validAnswer(answer))return
   stop()
   resolve({proof:{...fields,answer}})
  }
  try{
   if(provider==='turnstile'){
    const key=w.turnstile.render(area,{
     sitekey:siteKey,
     action:scene,
     theme:themeMode,
     language:uiLang==='zh'?'zh-cn':uiLang,
     callback:(tok:string)=>success(tok),
     'expired-callback':()=>failChallenge('expired'),
     'error-callback':()=>failChallenge('error')
    })
    setCleanup(()=>{if(typeof w.turnstile?.remove==='function')w.turnstile.remove(key);else w.turnstile?.reset?.(key)})
   }else if(provider==='hcaptcha'){
    const key=w.hcaptcha.render(area,{
     sitekey:siteKey,
     theme:themeMode,
     callback:(tok:string)=>success(tok),
     'expired-callback':()=>failChallenge('expired'),
     'error-callback':()=>failChallenge('error'),
     'close-callback':()=>failChallenge('cancel')
    })
    setCleanup(()=>{if(typeof w.hcaptcha?.remove==='function')w.hcaptcha.remove(key);else w.hcaptcha?.reset?.(key)})
   }else if(provider==='recaptcha'){
    const api=w.grecaptcha?.enterprise?.render?w.grecaptcha.enterprise:w.grecaptcha
    const mountRecaptcha=()=>{
     if(ended||cancelled())return
     try{
      const key=api.render(area,{
       sitekey:siteKey,
       theme:themeMode,
       callback:(tok:string)=>success(tok),
       'expired-callback':()=>failChallenge('expired'),
       'error-callback':()=>failChallenge('error')
      })
      setCleanup(()=>{try{api.reset?.(key)}catch{}})
     }catch{failChallenge('error')}
    }
    if(typeof api.ready==='function')api.ready(mountRecaptcha)
    else mountRecaptcha()
   }else if(provider==='friendly'){
    if(typeof w.frcaptcha?.createWidget==='function'){
     const wg=w.frcaptcha.createWidget({element:area,sitekey:siteKey,language:uiLang})
     const onDone=(ev:CustomEvent)=>{success(ev?.detail?.response)}
     const onErr=()=>failChallenge('error')
     const onExp=()=>failChallenge('expired')
     setCleanup(()=>wg?.destroy?.())
     wg.addEventListener('frc:widget.complete',onDone)
     wg.addEventListener('frc:widget.error',onErr)
     wg.addEventListener('frc:widget.expire',onExp)
    }else{
     const wg=new w.friendlyChallenge.WidgetInstance(area,{
      sitekey:siteKey,
      language:uiLang,
      doneCallback:(sol:string)=>success(sol),
      errorCallback:()=>failChallenge('error')
     })
     setCleanup(()=>{try{wg.destroy?.()}catch{}})
    }
   }else if(provider==='tencent'){
    const wg=new w.TencentCaptcha(
     siteKey,
     (data:Data)=>data?.ret===0&&typeof data.randstr==='string'&&data.randstr?success(data.ticket,{randstr:data.randstr}):failChallenge(data?.ret===2?'cancel':'error'),
     {userLanguage:uiLang==='en'?'en':'zh-cn'}
    )
    setCleanup(()=>{try{wg.destroy?.()}catch{}})
    if(!ended)wg.show()
   }else if(provider==='aliyun'){
    const seq=++mountSeq
    const elemId=`drive-aliyun-el-${seq}`
    const btnId=`drive-aliyun-btn-${seq}`
    const targetBox=document.createElement('div')
    targetBox.id=elemId
    const triggerBtn=document.createElement('button')
    triggerBtn.type='button'
    triggerBtn.id=btnId
    triggerBtn.className='primary'
    triggerBtn.textContent=t('开始验证|Start verification|認証を開始')
    area.append(targetBox,triggerBtn)
    let inst:any=null
    let submitted=false,delivered=false
    let report:((accepted:boolean)=>void)|undefined
    let displayed:(()=>void)|undefined
    let displayTimer=0
    setCleanup(()=>{
     clearTimeout(displayTimer)
     report?.(false)
     displayed?.()
     if(typeof inst?.destroy==='function')inst.destroy();else inst?.reset?.()
    })
    const finish=async(ok:boolean)=>{
     if(!report||ended)return false
     if(cancelled()||Date.now()>=deadline||!area.isConnected){stop();return false}
     report(ok)
     report=undefined
     // Let the SDK consume the result and briefly show success before closing the dialog.
     await new Promise<void>(done=>{
      displayed=done
      displayTimer=window.setTimeout(stop,ok?600:0)
     })
     return delivered
    }
    w.initAliyunCaptcha({
     SceneId:siteKey,
     ...(opts?.prefix?{prefix:opts.prefix}:{}),
     mode:'embed',
     element:'#'+elemId,
     button:'#'+btnId,
     language:uiLang==='zh'?'cn':uiLang==='ja'?'ja':'en',
     getInstance:(x:any)=>{
      if(!ended){inst=x;return}
      try{if(typeof x?.destroy==='function')x.destroy();else x?.reset?.()}catch{}
     },
     captchaVerifyCallback:async(captchaVerifyParam:string)=>{
      if(submitted||!validAnswer(captchaVerifyParam))return {captchaResult:false,bizResult:false}
      submitted=true
      triggerBtn.disabled=true
      // Keep this instance and its expiry/close guards until the server replies.
      const verdict=new Promise<boolean>(reply=>{report=reply})
      resolve({proof:{answer:captchaVerifyParam},finish})
      const accepted=await verdict
      delivered=!ended&&!cancelled()&&area.isConnected&&Date.now()<deadline
      const valid=accepted&&delivered
      if(valid)opts?.onStatus?.(t('验证已通过。|Verification passed.|認証に成功しました。'))
      return {captchaResult:valid,bizResult:valid}
     },
     onBizResultCallback:()=>{}
    })
   }else if(provider==='geetest'){
    w.initGeetest4(
     {captchaId:siteKey,product:'bind',language:uiLang==='ja'?'jpn':uiLang==='en'?'eng':'zho'},
     (wg:any)=>{
      setCleanup(()=>wg?.destroy?.())
      if(ended||cancelled())return
      const guarded=(fn:()=>void)=>()=>{
       if(ended||cancelled())return
       try{fn()}catch{failChallenge('error')}
      }
      guarded(()=>{
       wg.onReady(guarded(()=>wg.showCaptcha()))
        .onError(()=>failChallenge('error'))
        .onClose(()=>failChallenge('cancel'))
        .onSuccess(guarded(()=>{
         const v=wg.getValidate?.()
         if(!v?.lot_number||!v.captcha_output||!v.gen_time)return failChallenge('error')
         success(v.pass_token,{
          lotNumber:String(v.lot_number),
          captchaOutput:String(v.captcha_output),
          genTime:String(v.gen_time)
         })
        }))
      })()
     }
    )
   }else{
    failChallenge('error')
   }
  }catch{
   failChallenge('error')
  }
 })
}
