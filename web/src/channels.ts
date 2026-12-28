// SPDX-License-Identifier: AGPL-3.0-only
import {div,t} from './ui'
import type {Data} from './api'

// Only use components supplied by the local installation. Never inject vendor scripts.
const widgets=()=>window as Window & Record<string,any>
export function supported(name:string){
 const w=widgets()
 switch(name){
 case 'turnstile':case 'hcaptcha':case 'recaptcha':return typeof w[name==='recaptcha'?'grecaptcha':name]?.render==='function'
 case 'friendly':return typeof w.friendlyChallenge?.WidgetInstance==='function'
 case 'tencent':return typeof w.TencentCaptcha==='function'
 case 'geetest':return typeof w.initGeetest4==='function'
 case 'aliyun':return typeof w.driveAliyunCaptcha==='function'
 default:return false
 }
}
export function externalChallenge(dialog:HTMLDialogElement,provider:string,siteKey:string,scene:string,seconds:number){
 const w=widgets()
 if(!supported(provider))throw Error(provider+' · '+t('验证组件未安装，请联系管理员。|Verification component missing. Contact the administrator.|認証部品がありません。管理者にお問い合わせください。'))
 const area=div()
 dialog.append(area)
 return new Promise<Data>((resolve,reject)=>{
 let clean=()=>{},ended=false
 const stop=()=>{
 if(ended)return
 ended=true;clearTimeout(timer);dialog.removeEventListener('close',cancel)
 try{clean()}catch{}
 area.remove()
 }
 const cancel=()=>{stop();reject(Error(t('验证中止或超时，请重试。|Verification stopped or expired. Retry.|中止または期限切れです。再試行してください。')))}
 const timer=window.setTimeout(cancel,seconds*1000)
 dialog.addEventListener('close',cancel,{once:true})
 const success=(answer:string,fields:Data={})=>{
 if(ended)return
 if(typeof answer!=='string'||!answer)return cancel()
 stop();resolve({...fields,answer})
 }
 try{
 if(provider==='tencent'){
 const widget=new w.TencentCaptcha(siteKey,(data:Data)=>data.ret===0?success(data.ticket,{randstr:data.randstr}):cancel())
 clean=()=>widget.destroy?.();widget.show()
 }else if(provider==='geetest'){
 w.initGeetest4({captchaId:siteKey,product:'bind'},(widget:any)=>{
 if(ended){widget.destroy();return}
 clean=()=>widget.destroy()
 widget.onReady(()=>widget.showCaptcha()).onError(cancel).onClose(cancel).onSuccess(()=>{
 const v=widget.getValidate()
 if(!v)return cancel()
 success(v.pass_token,{lotNumber:v.lot_number,captchaOutput:v.captcha_output,genTime:v.gen_time})
 })
 })
 }else if(provider==='friendly'){
 const widget=new w.friendlyChallenge.WidgetInstance(area,{sitekey:siteKey,doneCallback:success,errorCallback:cancel})
 clean=()=>widget.destroy()
 }else if(provider==='aliyun'){
 clean=w.driveAliyunCaptcha(area,{siteKey,scene,success,cancel})||clean
 }else{
 const service=w[provider==='recaptcha'?'grecaptcha':provider]
 const key=service.render(area,{sitekey:siteKey,action:scene,callback:success,'expired-callback':cancel,'error-callback':cancel})
 clean=()=>service.remove?service.remove(key):service.reset(key)
 }
 }catch{cancel()}
 })
}
