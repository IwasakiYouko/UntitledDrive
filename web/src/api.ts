// SPDX-License-Identifier: AGPL-3.0-only
export type Data = Record<string, any>
export interface LinkPolicy {
  allowCreate?:boolean; defaultDays:number; maxDays:number; allowPermanent:boolean; remindDays?:number; roleException?:boolean; userException?:boolean
  sources?:{allowCreate?:'user'|'site'; maxDays?:'user'|'role'|'site'; allowPermanent?:'user'|'role'|'site'}
}
export interface User extends Data {
  id:string; username:string; displayName?:string; role?:'user'|'admin'|'superadmin'
  email?:string; verified?:boolean; hasPassword?:boolean; recentAuth?:boolean; emailVerificationAvailable?:boolean; unreadNotifications?:number
  totp?:boolean; totpRequired?:boolean; totpSetupRequired?:boolean; recoveryCodesRemaining?:number; recoveryUsed?:boolean
  adminIdleMinutes?:number
  quota?:number; used?:number; reserved?:number; preferences?:Data; hasAvatar?:boolean; avatarUrl?:string
  acceptedTermsVersion?:number; acceptedTermsAt?:string; acceptedTermsLang?:string
  linkPolicy?:LinkPolicy
}
export interface MediaTrackInfo {
  codec?:string; channels?:number; language?:string; title?:string
}
export interface MediaInfo {
  container?:string; videoCodec?:string; audioCodec?:string; durationMs?:number; width?:number; height?:number
  audioTracks?:MediaTrackInfo[]; subtitleTracks?:MediaTrackInfo[]; probedAt?:string
}
export interface Entry extends Data {
  id:string; name:string; kind:'file'|'folder'; size:number; updatedAt:string
  parentId?:string; ownerId?:string; permission?:string; favorite?:boolean; favoritedAt?:string; shareRootId?:string; path?:string
  hash?:string; createdByName?:string; updatedByName?:string
  deletedAt?:string; deletedByName?:string; deletedByOther?:boolean; deletedBySelf?:boolean
  ownerName?:string; sharedAt?:string; shareId?:string; shareNote?:string
  shareCount?:number; inheritedShare?:boolean; activeLinkCount?:number; sharedWithMe?:boolean; shareScope?:'root'|'inherited'
  mediaInfo?:MediaInfo
  unavailable?:boolean
  conflictCopy?:boolean; conflictOriginalName?:string; conflictOriginalId?:string
}
export interface CopyJobSummary {
  id:string; status:string; totalItems:number; doneItems:number; remainingItems:number
  skippedItems?:number; failedItems?:number; totalBytes:number; remainingBytes:number; reservedBytes:number
  canCancel?:boolean; itemNames?:string[]; updatedAt?:string
}
export interface Listing {
  items:Entry[]; breadcrumbs?:Entry[]
  current?:{id:string; name:string; permission:string; ownerId:string; ownerName?:string; shareRootId?:string; shareId?:string; sharedAt?:string; shareNote?:string}
  incomplete?:boolean; timedOut?:boolean; changeCursor?:string
  hasMore?:boolean; nextCursor?:string
  copyJobs?:CopyJobSummary[]
}
export const base='/api/v1'
export const id=encodeURIComponent
export const query=(args:Record<string,string>)=>'?'+new URLSearchParams(args)
export const filePath=(key:string)=>'/files/'+id(key)
function parseRetryAfter(raw:string|null):number|undefined{
  if(!raw)return undefined
  const s=raw.trim()
  if(/^\d+$/.test(s)){
    const ms=Number(s)*1000
    return Number.isFinite(ms)?ms:undefined
  }
  const at=Date.parse(s)
  if(Number.isFinite(at))return Math.max(0,at-Date.now())
  return undefined
}
export class ApiError extends Error {
  status:number
  code:string
  data:Data
  jobStatus?:string
  retryAfterMs?:number
  retryAfterUntil?:number
  constructor(status:number,data:Data,retryAfter?:string|null){
    super(data.message||('HTTP '+status))
    this.status=status
    this.code=data.code
    this.data=data||{}
    if(data.code==='transcoding')this.jobStatus=data.status
    const raMs=parseRetryAfter(retryAfter??null)
    this.retryAfterMs=raMs
    if(raMs!==undefined&&raMs>0)this.retryAfterUntil=Date.now()+raMs
  }
}
export async function response(path:string,method='GET',body?:unknown,headers:Record<string,string>={},signal?:AbortSignal,reauth:'prompt'|'caller'='prompt'){
  const binary=body instanceof Blob || body instanceof FormData
  const reqHeaders:Record<string,string>={...headers}
  if(body!==undefined&&!binary) reqHeaders['Content-Type']='application/json'
  const url=path.startsWith('/api/')?path:base+path
  const r=await fetch(url,{method,headers:reqHeaders,signal,body:binary?body:JSON.stringify(body),credentials:'same-origin',cache:'no-store'})
  if(!r.ok){
    const raw=await r.json().catch(()=>({}))
    const data=raw&&typeof raw==='object'?raw:{}
    if(!data.code){const pbErr=r.headers.get('X-Playback-Error');if(pbErr)data.code=pbErr}
    if(r.status===401 && !/^\/(login|me$|setup|reauth|public|register|email|reset)/.test(path)){
      window.dispatchEvent(new CustomEvent('expired',{detail:{code:data.code,idleMinutes:typeof data.idleMinutes==='number'?data.idleMinutes:undefined}}))
    }
    if(data.code==='reauth'&&reauth==='prompt')window.dispatchEvent(new Event('reauth'))
    throw new ApiError(r.status,data,r.headers.get('Retry-After'))
  }
  return r
}
export async function api<T=Data>(path:string,method='GET',body?:unknown,signal?:AbortSignal,headers:Record<string,string>={},reauth:'prompt'|'caller'='prompt'):Promise<T>{
  const r=await response(path,method,body,headers,signal,reauth)
  return r.status===204?{} as T:r.json()
}
export function idempotencyKey():string{
  if(typeof crypto!=='undefined'&&typeof crypto.randomUUID==='function')return crypto.randomUUID()
  const bytes=new Uint8Array(16)
  if(typeof crypto!=='undefined'&&typeof crypto.getRandomValues==='function'){
    crypto.getRandomValues(bytes)
  }else{
    for(let i=0;i<16;i++)bytes[i]=Math.floor(Math.random()*256)
  }
  bytes[6]=(bytes[6]&0x0f)|0x40
  bytes[8]=(bytes[8]&0x3f)|0x80
  const hex=Array.from(bytes,b=>b.toString(16).padStart(2,'0')).join('')
  return `${hex.slice(0,8)}-${hex.slice(8,12)}-${hex.slice(12,16)}-${hex.slice(16,20)}-${hex.slice(20)}`
}
export const post=<T=Data>(path:string,body:unknown={},headers:Record<string,string>={})=>api<T>(path,'POST',body,undefined,headers)
export const patch=(path:string,body:unknown,headers:Record<string,string>={})=>api(path,'PATCH',body,undefined,headers)
export const del=(path:string)=>api(path,'DELETE')
export const list=async(path:string,signal?:AbortSignal):Promise<Data[]>=> (await api(path,'GET',undefined,signal)).items
export const files=(parentId='',filters:Record<string,string>={},signal?:AbortSignal)=>api<Listing>('/files'+query({parentId,...filters}),'GET',undefined,signal)
export const folder=(parentId:string,name:string)=>post<Entry>('/folders',{parentId,name})
export const content=(item:Entry,kind='preview')=>base+filePath(item.id)+'/'+kind
export function download(url:string,name=''){
  const a=document.createElement('a')
  a.href=url
  a.download=name
  document.body.append(a)
  a.click()
  a.remove()
}
export function multipart(file:File,parentId:string,conflict:string,progress:(value:number)=>void,signal:AbortSignal,matchVersion=''){
  return new Promise<Entry>((resolve,reject)=>{
    if(signal.aborted){reject(new DOMException('Aborted','AbortError'));return}
    const xhr=new XMLHttpRequest(), data=new FormData()
    data.append('parentId',parentId)
    data.append('file',file)
    xhr.open('POST',base+'/files'+(conflict?query({conflict}):''))
    if(matchVersion)xhr.setRequestHeader('If-Match','"'+matchVersion+'"')
    xhr.responseType='json'
    const onAbort=()=>xhr.abort()
    const detach=()=>signal.removeEventListener('abort',onAbort)
    xhr.upload.onprogress=e=>{if(!signal.aborted&&e.lengthComputable) progress(e.loaded/e.total)}
    xhr.onload=()=>{
      detach()
      if(signal.aborted){reject(new DOMException('Aborted','AbortError'));return}
      if(xhr.status===401)window.dispatchEvent(new Event('expired'))
      let body:Data|null=null
      try{
        const raw=xhr.response
        if(raw&&typeof raw==='object'&&!Array.isArray(raw))body=raw as Data
      }catch(parseErr){
        if(xhr.status===0||(xhr.status>=200&&xhr.status<300)){reject(parseErr);return}
      }
      if(xhr.status>=200&&xhr.status<300&&typeof body?.id==='string'&&body.id.trim()!=='')resolve(body as Entry)
      else reject(new ApiError(xhr.status,body||{},xhr.getResponseHeader('Retry-After')))
    }
    xhr.onerror=()=>{detach();reject(signal.aborted?new DOMException('Aborted','AbortError'):new TypeError())}
    xhr.ontimeout=()=>{detach();reject(signal.aborted?new DOMException('Aborted','AbortError'):new TypeError())}
    xhr.onabort=()=>{detach();reject(signal.aborted?new DOMException('Aborted','AbortError'):new TypeError())}
    signal.addEventListener('abort',onAbort,{once:true})
    xhr.send(data)
  })
}
export function localURL(path:string){
 const url=new URL(path,location.origin)
 if(['127.0.0.1:8080','localhost:8080'].includes(url.host))return location.origin+url.pathname+url.search
 return url.href
}
