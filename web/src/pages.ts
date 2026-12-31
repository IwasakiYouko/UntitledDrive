// SPDX-License-Identifier: AGPL-3.0-only
import {h, lang, pref, state, t, img, field, input, div, row, card, title, btn, hint, modal, closeText, connectionErrorLabel, pageRequestError, confirmAssetAction, isUncertainResponse, toast, fail, message, refresh, brand, link, date, pages, defaultBrandLogo, defaultFavicon, safeAssetURL, siteLogoSrc, syncBrandIcons, normalizeLangCode, siteText, colors, type PageLang, type Child} from './ui'
import {api, response, ApiError, type Data} from './api'
import {frontendRuntimeNotices, mitLicenseText} from './notices'
import {agpl3LicenseText} from './license-agpl3'

declare const __DRIVE_FONT_NOTICE_HREF__:string|undefined
declare const __DRIVE_FONT_OFL_HREF__:string|undefined

export {normalizeLangCode, siteText, colors, type PageLang}
function pickLang(l:PageLang,s:string){
 const parts=s.split('|')
 return parts.length===3?parts[l==='en'?1:l==='ja'?2:0]:s
}
const pageLangs:PageLang[]=['zh','en','ja']
const pageLangNames:Record<PageLang,string>={zh:'简体中文',en:'English',ja:'日本語'}
const toHtmlLang=(l:PageLang)=>l==='zh'?'zh-CN':l
const safeInternalPages=new Set(['/privacy','/terms','/about','/operator'])

function applyPlainVars(text:string,vars?:Record<string,string>):string{
 if(!vars)return text
 return text.replace(/\{(site|contact)\}/g,(m,k)=>Object.hasOwn(vars,k)?vars[k]:m)
}

// Construct a safe Markdown subset strictly from text nodes. No raw HTML, scripts, images, or unsafe links (LEG-07).
function resolveSafeRelativeRepoHref(href:string,repoBase?:string):string{
 if(!repoBase)return ''
 const trimmed=href.trim()
 if(!trimmed||trimmed.startsWith('/')||trimmed.startsWith('//')||trimmed.startsWith('#'))return ''
 if(/^[a-zA-Z][a-zA-Z0-9+.-]*:/.test(trimmed))return ''
 const clean=trimmed.replace(/^\.\//,'')
 const parts=clean.split(/[?#]/)[0].split('/')
 if(parts.some(seg=>seg==='..'))return ''
 try{
  const u=new URL(clean,repoBase)
  if(u.protocol==='https:'&&u.hostname==='github.com'&&u.pathname.startsWith('/IwasakiYouko/UntitledDrive/'))return u.href
 }catch{}
 return ''
}
function makeExternalLink(label:string,href:string,readLang?:PageLang){
 const a=h('a','',label)
 a.href=href;a.rel='noopener noreferrer nofollow';a.target='_blank'
 const arrow=h('span','',' ↗')
 arrow.setAttribute('aria-hidden','true')
 const sr=h('span','srOnly',readLang?pickLang(readLang,'（在新窗口打开外部链接）| (opens external link in a new tab)|（外部リンクを新しいタブで開きます）'):t('（在新窗口打开外部链接）| (opens external link in a new tab)|（外部リンクを新しいタブで開きます）'))
 a.append(arrow,sr)
 return a
}
function inline(line:string,el:HTMLElement,stats:{ignored:number},vars?:Record<string,string>,opts?:{relativeRepoBase?:string;readLang?:PageLang}){
 if(/<\/?[a-z][^>]*>/i.test(line))stats.ignored++
 for(const part of line.split(/(!\[[^\]]*\]\([^)]+\)|\[[^\]]+\]\([^)]+\)|\*\*[^*]+\*\*|\*[^*\s][^*]*\*|`[^`]+`)/g)){
  if(!part)continue
  const imgMatch=/^!\[([^\]]*)\]\(([^)]+)\)$/.exec(part)
  if(imgMatch){
   stats.ignored++
   if(imgMatch[1])el.append(applyPlainVars(imgMatch[1],vars))
   continue
  }
  const linkMatch=/^\[([^\]]+)\]\(([^)]+)\)$/.exec(part)
  if(linkMatch){
   const label=applyPlainVars(linkMatch[1],vars),href=linkMatch[2].trim()
   if(/^https:\/\/[^\s]+$/i.test(href)){
    el.append(makeExternalLink(label,href,opts?.readLang))
   }else if(/^mailto:[^\s@]+@[^\s@]+\.[^\s@]+$/i.test(href)){
    const a=h('a','',label);a.href=href;el.append(a)
   }else if(safeInternalPages.has(href)){
    const a=h('a','',label);a.href='#/'+href.slice(1);el.append(a)
   }else{
    const relHref=resolveSafeRelativeRepoHref(href,opts?.relativeRepoBase)
    if(relHref){
     el.append(makeExternalLink(label,relHref,opts?.readLang))
    }else{
     stats.ignored++
     el.append(label)
    }
   }
   continue
  }
  if(part.startsWith('**')&&part.endsWith('**')&&part.length>4)el.append(h('strong','',applyPlainVars(part.slice(2,-2),vars)))
  else if(part.startsWith('*')&&part.endsWith('*')&&part.length>2&&!part.startsWith('**'))el.append(h('em','',applyPlainVars(part.slice(1,-1),vars)))
  else if(part.startsWith('`')&&part.endsWith('`')&&part.length>2)el.append(h('code','',applyPlainVars(part.slice(1,-1),vars)))
  else el.append(applyPlainVars(part,vars))
 }
}
function splitTableRow(line:string):string[]{
 const s=line.trim().replace(/^\|/,'').replace(/\|$/,'')
 return s.split('|').map(c=>c.trim())
}
function isTableSepLine(line:string):boolean{
 const tLine=line.trim()
 if(!tLine.includes('|')||!tLine.includes('-'))return false
 const cells=splitTableRow(tLine)
 return cells.length>0&&cells.every(c=>/^:?-{3,}:?$/.test(c))
}
export function markdownWithStats(source:string,contentLang?:PageLang,vars?:Record<string,string>,opts?:{relativeRepoBase?:string;uiLang?:PageLang}):{el:HTMLElement;ignoredCount:number}{
 const article=h('article','wrap stack')
 if(contentLang)article.lang=toHtmlLang(contentLang)
 const uiL:PageLang=contentLang||opts?.uiLang||normalizeLangCode(lang())
 const inlineOpts={relativeRepoBase:opts?.relativeRepoBase,readLang:uiL}
 const stats={ignored:0}
 const lines=source.split(/\r?\n/)
 let code:HTMLElement|undefined,ul:HTMLElement|undefined,ol:HTMLElement|undefined
 for(let i=0;i<lines.length;i++){
  const line=lines[i]
  if(line.startsWith('```')){
   ul=undefined;ol=undefined
   if(code)code=undefined
   else{
    code=h('pre','codeScroll')
    code.tabIndex=0
    code.setAttribute('role','region')
    code.setAttribute('aria-label',pickLang(uiL,'代码块（支持键盘横向滚动）|Code block (keyboard horizontally scrollable)|コードブロック（キーボード横スクロール対応）'))
    article.append(code)
   }
   continue
  }
  if(code){code.append(applyPlainVars(line,vars)+'\n');continue}
  if(line.trim().startsWith('|')&&i+1<lines.length&&isTableSepLine(lines[i+1])){
   ul=undefined;ol=undefined
   const headers=splitTableRow(line)
   const tbl=h('table','mdTable')
   const thead=h('thead'),trHead=h('tr')
   for(const cell of headers){const th=h('th');th.scope='col';inline(cell,th,stats,vars,inlineOpts);trHead.append(th)}
   thead.append(trHead)
   const tbody=h('tbody')
   i+=2
   while(i<lines.length&&lines[i].trim().startsWith('|')&&lines[i].includes('|')){
    const cells=splitTableRow(lines[i])
    const tr=h('tr')
    for(let c=0;c<headers.length;c++){const td=h('td');inline(cells[c]||'',td,stats,vars,inlineOpts);tr.append(td)}
    tbody.append(tr)
    i++
   }
   i--
   tbl.append(thead,tbody)
   const wrap=h('div','tableScroll',tbl)
   wrap.tabIndex=0
   wrap.setAttribute('role','region')
   wrap.setAttribute('aria-label',pickLang(uiL,'表格（支持键盘左右滚动）|Table (keyboard horizontally scrollable)|表（キーボード横スクロール対応）'))
   article.append(wrap)
   continue
  }
  if(/^[-*] /.test(line)){
   ol=undefined
   if(!ul){ul=h('ul');article.append(ul)}
   const li=h('li');inline(line.slice(2),li,stats,vars,inlineOpts);ul.append(li);continue
  }
  if(/^\d+\. /.test(line)){
   ul=undefined
   if(!ol){ol=h('ol');article.append(ol)}
   const li=h('li');inline(line.replace(/^\d+\. /,''),li,stats,vars,inlineOpts);ol.append(li);continue
  }
  ul=undefined;ol=undefined
  if(!line.trim())continue
  if(/^---+$/.test(line.trim())){article.append(h('hr'));continue}
  if(/^> ?/.test(line)){
   const bq=h('blockquote');inline(line.replace(/^> ?/,''),bq,stats,vars,inlineOpts);article.append(bq);continue
  }
  const heading=/^(#{1,4}) /.exec(line)
  const level=heading?Math.min(4,heading[1].length+1):0
  const el=level?h(level===2?'h2':level===3?'h3':'h4'):h('p')
  inline(line.slice(heading?.[0].length||0),el,stats,vars,inlineOpts);article.append(el)
 }
 return {el:article,ignoredCount:stats.ignored}
}
export function markdown(source:string,contentLang?:PageLang){
 return markdownWithStats(source,contentLang).el
}
export function resolveLocalizedPage(data:Data,readLang:PageLang){
 const titles=(data.titles&&typeof data.titles==='object'&&!Array.isArray(data.titles)?data.titles:{}) as Data
 const bodies=(data.bodies&&typeof data.bodies==='object'&&!Array.isArray(data.bodies)?data.bodies:{}) as Data
 const fb=normalizeLangCode(data.fallbackLocale||state.site?.locale)
 const order:PageLang[]=[]
 for(const l of [readLang,fb,'zh','en','ja'] as PageLang[]){
  if(!order.includes(l))order.push(l)
 }
 let resolvedTitle='',titleLang:PageLang|''='',resolvedBody='',bodyLang:PageLang|''=''
 for(const l of order){if(typeof titles[l]==='string'&&titles[l].trim()){resolvedTitle=titles[l].trim();titleLang=l;break}}
 for(const l of order){if(typeof bodies[l]==='string'&&bodies[l].trim()){resolvedBody=bodies[l];bodyLang=l;break}}
 const rawLegacyTitle=typeof data.legacyTitle==='string'?data.legacyTitle:typeof data.title==='string'&&!resolvedTitle?data.title:''
 const legacyTitle=rawLegacyTitle.trim()
 const rawLegacyBody=typeof data.legacyBody==='string'?data.legacyBody:typeof data.body==='string'&&!resolvedBody?data.body:''
 const legacyBody=rawLegacyBody.trim()?rawLegacyBody:''
 const hasMultiBodies=pageLangs.some(l=>typeof bodies[l]==='string'&&bodies[l].trim()!=='')
 const hasMultiTitles=pageLangs.some(l=>typeof titles[l]==='string'&&titles[l].trim()!=='')
 let isLegacy=false
 if(!resolvedTitle)resolvedTitle=legacyTitle
 if(!resolvedBody&&!hasMultiBodies&&legacyBody){resolvedBody=legacyBody;isLegacy=true}
 else if(!hasMultiBodies&&!hasMultiTitles&&(legacyTitle||legacyBody)){isLegacy=true}
 const isFallback=Boolean(bodyLang&&bodyLang!==readLang)
 return {title:resolvedTitle,titleLang,body:resolvedBody,bodyLang,isFallback,isLegacy}
}
const providerDisplay:Record<string,string>={
 oauth2:'OAuth2|OAuth2|OAuth2',
 oidc:'OIDC|OIDC|OIDC',
 google:'Google|Google|Google',
 microsoft:'Microsoft|Microsoft|Microsoft',
 github:'GitHub|GitHub|GitHub',
 wechat:'微信扫码|WeChat QR|WeChat QR',
 'wechat-in':'微信|WeChat|WeChat',
 qq:'QQ|QQ|QQ',
 alipay:'支付宝|Alipay|Alipay',
 apple:'Apple|Apple|Apple'
}
const captchaChannelDisplay:Record<string,string>={
 turnstile:'Cloudflare Turnstile|Cloudflare Turnstile|Cloudflare Turnstile',
 hcaptcha:'hCaptcha|hCaptcha|hCaptcha',
 recaptcha:'Google reCAPTCHA|Google reCAPTCHA|Google reCAPTCHA',
 friendly:'Friendly Captcha|Friendly Captcha|Friendly Captcha',
 tencent:'腾讯云验证码|Tencent Captcha|Tencent Captcha',
 aliyun:'阿里云验证码 2.0|Alibaba Cloud Captcha 2.0|Alibaba Cloud Captcha 2.0',
 geetest:'极验 GeeTest v4|GeeTest v4|GeeTest v4'
}
const storageDriverDisplay:Record<string,string>={
 webdav:'WebDAV|WebDAV|WebDAV',
 sftp:'SFTP|SFTP|SFTP',
 s3:'S3 兼容对象存储|S3-compatible object storage|S3互換オブジェクトストレージ',
 smb:'SMB 网络共享|SMB network share|SMBネットワーク共有',
 nfs:'NFS 网络共享|NFS network share|NFSネットワーク共有',
 node:'独立存储节点|Standalone storage node|独立ストレージノード'
}
// The public disclosure describes this site, never the location of an individual file.
export function remoteStorageDisclosure(raw:unknown,readLang:PageLang){
 const L=(s:string)=>pickLang(readLang,s)
 const categories=new Set<string>()
 let incomplete=!Array.isArray(raw)
 if(Array.isArray(raw))for(const value of raw){
  const key=typeof value==='string'?value.trim().toLowerCase():''
  if(Object.hasOwn(storageDriverDisplay,key))categories.add(L(storageDriverDisplay[key]))
  else incomplete=true
 }
 const names=[...categories].join(readLang==='en'?', ':'、')
 const text=names?L('部分文件可能存放在：{categories}|Some files may be stored on {categories}|一部のファイルは{categories}に保存される場合があります').replace('{categories}',names)+
  L('。这是本站配置的存储类别，不能据此判断您的文件实际存放在哪里。远端存储的管理者在技术上可能读取存放在那里的内容。|. These categories describe the site’s storage configuration and do not indicate where your files are stored. Remote storage operators may be able to read content stored there.|。これはサイトで設定された保存先の種類であり、ご自身のファイルの実際の保存先を示すものではありません。保存先の管理者は、そこに保存された内容を技術的に読み取れる可能性があります。'):''
 const warning=incomplete?L('暂时无法确认本站的完整远端存储信息。|The site’s remote storage information could not be fully verified.|このサイトのリモートストレージ情報をすべて確認できませんでした。'):''
 return {text,warning}
}
export function formatTermsConsent(u:Data):string{
 const ver=u?.acceptedTermsVersion
 if(typeof ver!=='number'||!Number.isFinite(ver)){
  return t('未记录（历史或管理员创建账号，未推定同意）|Not recorded (legacy or admin-created account; consent not inferred)|未記録（既存または管理者作成アカウント・同意は推定しません）')
 }
 const verText=ver===0
  ?t('内置通用提示（正式条款未发布前，v0）|Built-in generic notice (before formal publish, v0)|組み込み案内（正式公開前・v0）')
  :`v${Math.trunc(ver)}`
 const parts=[verText]
 if(u?.acceptedTermsAt)parts.push(date(String(u.acceptedTermsAt)))
 if(u?.acceptedTermsLang){
  const code=normalizeLangCode(u.acceptedTermsLang)
  parts.push(pageLangNames[code]||String(u.acceptedTermsLang))
 }
 return parts.join(' · ')
}
function formatLocalTime(raw:unknown,readLang:PageLang):string{
 if(!raw)return ''
 const d=new Date(String(raw))
 if(Number.isNaN(d.getTime()))return String(raw)
 return d.toLocaleString(readLang==='zh'?'zh-CN':readLang,{dateStyle:'medium',timeStyle:'short'})
}
export function renderPublicSitePage(slug:string,data:Data,readLang:PageLang,opts?:{isPreview?:boolean;unavailable?:boolean;historical?:boolean;onRetry?:()=>void;retrying?:boolean;retryError?:string|TypeError|ApiError}):{el:HTMLElement;ignoredCount:number}{
 const L=(s:string)=>pickLang(readLang,s)
 const container=div()
 container.lang=toHtmlLang(readLang)
 const published=data.published===true
 const resolved=published?resolveLocalizedPage(data,readLang):{title:'',titleLang:'' as PageLang|'',body:'',bodyLang:'' as PageLang|'',isFallback:false,isLegacy:false}
 const headingText=resolved.title||pickLang(readLang,pages[slug]||slug)
 const headingEl=h('h1','',headingText)
 if(resolved.titleLang&&resolved.titleLang!==readLang)headingEl.lang=toHtmlLang(resolved.titleLang)
 container.append(headingEl)
 let ignoredCount=0

 if(opts?.unavailable){
  const noticeMsg=h('p','wrap',L('站点信息暂时无法读取，当前显示程序内置的通用说明。|Site details are temporarily unavailable; showing built-in generic notices.|サイト情報を一時的に読み込めないため、組み込みの一般的な案内を表示しています。'))
  noticeMsg.role='status'
  const detail=opts.retryError instanceof ApiError?pageRequestError(opts.retryError,L)
   :opts.retryError instanceof TypeError?L(connectionErrorLabel):opts.retryError
  const errNote=detail?h('p','error wrap',detail):null
  if(errNote){
   errNote.role='alert'
   const uiLang=normalizeLangCode(lang())
   if(typeof opts.retryError==='string'&&uiLang!==readLang)errNote.lang=toHtmlLang(uiLang)
  }
  const retryBtn=opts.onRetry?btn(L(opts.retrying?'正在重试…|Retrying…|再試行中…':'重新读取|Retry|再試行'),opts.onRetry,'outline'):null
  if(retryBtn){
   retryBtn.dataset.pageRetry='1'
   retryBtn.disabled=Boolean(opts.retrying)
   if(opts.retrying)retryBtn.setAttribute('aria-busy','true')
  }
  const n=h('div','envNotice stack',noticeMsg,errNote,retryBtn?row(retryBtn):null)
  container.append(n)
 }
 if(opts?.isPreview){
  container.append(h('p','stateTag warn',L('预览 · 尚未发布（不影响当前公开页面）|Preview · Unpublished (live public page unchanged)|プレビュー・未公開（公開ページには反映されません）')))
 }
 if(opts?.historical){
  const vNum=Number(data.version||0)
  const curNum=Number(data.currentVersion||0)
  const effStr=formatLocalTime(data.effectiveAt||data.publishedAt||data.updatedAt,readLang)
  const isCur=data.isCurrent===true||(curNum>0&&vNum===curNum)
  const note=isCur
   ?L(`当前生效版本 v${vNum}${effStr?' · 生效于 '+effStr:''}（不可修改归档副本）。|Current effective version v${vNum}${effStr?' · effective '+effStr:''} (immutable archive copy).|現在発効中の版 v${vNum}${effStr?'（発効：'+effStr+'）':''}（変更不可アーカイブ）。`)
   :L(`历史已发布版本 v${vNum}${effStr?' · 生效于 '+effStr:''}（仅供参考${curNum>0?'，当前生效版本为 v'+curNum:''}）。|Historical published version v${vNum}${effStr?' · effective '+effStr:''} (archived reference${curNum>0?'; current effective version is v'+curNum:''}).|過去に公開された版 v${vNum}${effStr?'（発効：'+effStr+'）':''}（参考用${curNum>0?'・現在の有効版は v'+curNum:''}）。`)
  container.append(h('p','envNotice wrap',note))
 }
 if(!published&&!opts?.unavailable){
  const msg=slug==='operator'
   ?L('站点运营者尚未填写并发布运营者信息。本系统不自动编造运营主体、联系方式或备案信息。|The site operator has not published operator details yet. No entity, contact, or filing details are fabricated.|サイト運営者情報はまだ記入・公開されていません。運営主体や連絡先を自動生成することはありません。')
   :slug==='terms'
    ?L('站点运营者尚未发布正式服务条款。以下为程序自带的通用提示，不构成已发布的法律文本或法律意见，亦未设定生效日期。|The site operator has not published formal Terms of Service yet. Below is a built-in generic notice (not legal advice, not a published legal document, and no effective date is set).|サイト運営者による正式な利用規約はまだ公開されていません。以下は組み込みの一般的な案内であり、公開済み法的文書や法的助言ではなく、発効日も未設定です。')
    :slug==='privacy'
     ?L('站点运营者尚未发布自定义隐私补充说明。以下为系统通用隐私说明及按当前真实配置生成的实时披露（非法律意见，未设定生效日期）。|The site operator has not published custom privacy notes yet. Below are the built-in privacy overview and live configuration disclosures (not legal advice; no effective date set).|運営者による追加プライバシー説明は未公開です。以下は一般的なプライバシー案内と現在の実設定に基づく自動開示です（法的助言ではなく発効日未設定）。')
     :L('站点运营者尚未发布自定义关于正文，以下显示固定的项目信息与内置说明。|The site operator has not published custom About text yet; showing fixed project details and built-in summary.|カスタム概要文は未公開のため、固定のプロジェクト情報と組み込み案内を表示しています。')
  container.append(h('p','envNotice wrap',msg))
 }else if(published&&!opts?.historical){
  const vNum=Number(data.version||0)
  if(slug==='privacy'||slug==='terms'){
   const effStr=formatLocalTime(data.effectiveAt||data.updatedAt,readLang)
   if(effStr)container.append(hint((vNum>0?`v${vNum} · `:'')+L('生效时间：|Effective: |発効日時：')+effStr))
  }else if(slug!=='about'&&data.updatedAt){
   const pubTime=formatLocalTime(data.updatedAt,readLang)
   container.append(hint((vNum>0?`v${vNum} · `:'')+L('最近发布于：|Last published: |最終公開日時：')+pubTime))
  }
 }
 if(!opts?.isPreview&&!opts?.historical&&!opts?.unavailable&&(slug==='privacy'||slug==='terms')&&data.upcoming&&typeof data.upcoming==='object'&&data.upcoming.effectiveAt){
  const upDate=formatLocalTime(data.upcoming.effectiveAt,readLang)
  const upVer=Number(data.upcoming.version||0)
  const upBanner=h('p','envNotice wrap',
   readLang==='en'
    ?`A new version${upVer>0?' (v'+upVer+')':''} takes effect on ${upDate}. The current version remains in effect until then.`
    :readLang==='ja'
    ?`新しい版${upVer>0?'（v'+upVer+'）':''}は ${upDate} に発効します。それまでは現行の版が有効です。`
    :`新版本${upVer>0?'（v'+upVer+'）':''}将于 ${upDate} 生效。到期前仍以当前现行版本为准。`
  )
  upBanner.role='status'
  container.append(upBanner)
 }
 if(opts?.historical&&data.operatorSnapshot&&typeof data.operatorSnapshot==='object'){
  const snap=data.operatorSnapshot as Data
  if(snap.configured===false){
   container.append(hint(L('该版本生效时站点运营者信息尚未填写。|Site operator details were not filled when this version took effect.|この版の発効時点でサイト運営者情報は未記入でした。')))
  }
 }
 if(!opts?.historical&&data.operatorConfigured===false&&slug!=='operator'&&!opts?.unavailable){
  container.append(h('p','envNotice wrap',L('运营者信息不完整：站点运营者尚未填写运营主体与联系邮箱（如需联系运营者，请待其完善「运营者」页面）。|Operator details incomplete: the site operator has not provided an operator name or contact email yet.|運営者情報が未設定です：サイト運営者名・連絡先メールはまだ記入されていません。')))
 }

 const appendMarkdownBlock=(sectionTitle:string,rawBody:string,bodyLang:PageLang|'',isFallback:boolean,isLegacy:boolean,vars?:Record<string,string>,mdOpts?:{relativeRepoBase?:string;attribution?:string})=>{
  const kids:Child[]=[]
  if(sectionTitle)kids.push(h('h2','',sectionTitle))
  if(mdOpts?.attribution)kids.push(h('p','muted wrap',mdOpts.attribution))
  if(isFallback&&bodyLang){
   kids.push(h('p','envNotice wrap',L(`当前所选语言暂无对应正文，以下按回退顺序显示 ${pageLangNames[bodyLang]} 原文（未自动翻译）。|Not yet available in the selected language; showing the original ${pageLangNames[bodyLang]} text without machine translation.|選択した言語の本文が未設定のため、${pageLangNames[bodyLang]} の原文を表示しています（自動翻訳なし）。`)))
  }else if(isLegacy){
   kids.push(h('p','envNotice wrap',L('以下为单语言历史已发布正文，原文已保留。|Showing preserved legacy single-language published text.|従来の単一言語で公開された原文をそのまま表示しています。')))
  }
  const rendered=markdownWithStats(rawBody,bodyLang||undefined,vars,{relativeRepoBase:mdOpts?.relativeRepoBase,uiLang:readLang})
  ignoredCount+=rendered.ignoredCount
  kids.push(rendered.el)
  container.append(h('section','stack legalBox',...kids))
 }

 if(slug==='about'){
  const fixed=(data.fixed&&typeof data.fixed==='object'?data.fixed:{}) as Data
  const knownSiteName=(typeof fixed.siteName==='string'&&fixed.siteName.trim()?fixed.siteName.trim():'')
   ||(typeof data.siteName==='string'&&data.siteName.trim()?data.siteName.trim():'')
   ||(typeof state.site?.siteName==='string'&&state.site.siteName.trim()?state.site.siteName.trim():'')
  const sName=knownSiteName||(opts?.unavailable?L('本站点|This site|本サイト'):brand())
  const pName=String(fixed.projectName||'UntitledDrive')
  const pUrl=String(fixed.projectUrl||'https://github.com/IwasakiYouko/UntitledDrive')
  const lic=String(fixed.license||'AGPL-3.0-only')
  const licFull=String(fixed.licenseFull||'GNU Affero General Public License v3.0 only')
  const contactText=opts?.unavailable
   ?L('本站运营者或邀请你使用本站的人|the site operator or the person who invited you|このサイトの運営者または招待してくれた人')
   :data.operatorConfigured
    ?L('本站运营者（详见「运营者」页面）|the site operator (see the Operator page)|このサイトの運営者（「運営者」ページ参照）')
    :L('邀请你使用本站的人|the person who invited you|このサイトに招待してくれた人')
  const aboutVars={site:sName,contact:contactText}
  const bodiesMap=(data.bodies&&typeof data.bodies==='object'?data.bodies:{}) as Data
  const exactLangBody=typeof bodiesMap[readLang]==='string'&&bodiesMap[readLang].trim()?bodiesMap[readLang]:''
  const aboutSources=(fixed.aboutSources&&typeof fixed.aboutSources==='object'?fixed.aboutSources:{}) as Data
  const langSrc=(aboutSources[readLang]&&typeof aboutSources[readLang]==='object'?aboutSources[readLang]:null) as Data|null
  const isRepoSource=langSrc?.source==='repo'
  const repoCommit=String(langSrc?.commit||'')
  const repoUpdated=langSrc?.updatedAt?formatLocalTime(langSrc.updatedAt,readLang):''
  const repoAttr=isRepoSource
   ?(readLang==='en'
    ?`Maintained by the official UntitledDrive project${repoUpdated?', updated '+repoUpdated:''}${repoCommit?' (commit '+repoCommit.slice(0,8)+')':''}.`
    :readLang==='ja'
    ?`内容は UntitledDrive 公式プロジェクトによって管理されています${repoUpdated?'（更新：'+repoUpdated+'）':''}${repoCommit?' · '+repoCommit.slice(0,8):''}。`
    :`内容由 UntitledDrive 官方项目维护${repoUpdated?'，更新于 '+repoUpdated:''}${repoCommit?'（提交 '+repoCommit.slice(0,8)+'）':''}。`)
   :''
  const repoRelBase=isRepoSource?`${pUrl}/blob/${repoCommit||'main'}/`:undefined
  // Per UPD-03 (B1.14): use published About body for readLang when present (or preserved legacy text);
  // never substitute another language when built-in copy for readLang is available.
  if(published&&exactLangBody){
   appendMarkdownBlock(L('关于本站|About this site|このサイトについて'),exactLangBody,readLang,false,false,aboutVars,{relativeRepoBase:repoRelBase,attribution:repoAttr})
  }else if(published&&resolved.isLegacy&&resolved.body){
   appendMarkdownBlock(L('关于本站|About this site|このサイトについて'),resolved.body,'',false,true,aboutVars)
  }else{
   const builtinMd=readLang==='en'
    ?`{site} is a self-hosted cloud drive for storing and sharing your files. Sign in from a browser on another computer or phone to pick up where you left off.\n\n## What you can do here\n- **Store files.** Upload single files or whole folders; large resumable uploads continue after connection drops.\n- **Open in the browser.** Common images, documents, audio, and video open directly in the browser without saving locally first.\n- **Share on this site.** Share folders with people on this site as read-only or writable.\n- **Share by link.** Create links with optional passwords, expiry dates, or access limits, and revoke them anytime.\n- **Recover from mistakes.** Check Trash for deleted items and inspect earlier file versions.\n\n## How your files are managed\nFiles are stored and maintained by the site operator. Trash and earlier versions are kept only for a limited time, and uninterrupted availability is not guaranteed — keep independent copies of important files. See [Privacy Policy](/privacy) and [Terms of Service](/terms).\n\n## Who to ask for help\n- **Account, quota, files, or sharing:** contact {contact}.\n- **Software issues or suggestions:** visit the [official UntitledDrive project page](${pUrl}) (public; never post passwords, private files, or share links).\n\n## {site} and UntitledDrive\n{site} is independently operated by its site operator; UntitledDrive is the open-source software used to run it and does not hold this site's accounts or files.`
    :readLang==='ja'
    ?`{site} は、ファイルを保存して共有するためのセルフホスト型クラウドドライブです。別の端末からブラウザーでログインして続きから利用できます。\n\n## ここでできること\n- **ファイルを保存する**：単体ファイルもフォルダーもアップロードでき、大きなファイルは接続回復後に再開できます。\n- **ブラウザーで開く**：一般的な画像・文書・音声・動画は端末へ保存せずにそのまま確認できます。\n- **サイト内で共有する**：フォルダーを閲覧のみ・編集可能の権限付きで共有できます。\n- **リンクで送る**：パスワード・有効期限・回数制限付きのリンクを作成し、いつでも取り消せます。\n- **誤操作から戻す**：ごみ箱や履歴バージョンから復元できます。\n\n## ファイルの管理について\nファイルの保管と運用はサイト運営者が行います。ごみ箱と履歴は一定期間のみ保持され、無停止やデータ保全を保証するものではありません。大切なデータは独立したバックアップを保管してください。詳細は[プライバシーポリシー](/privacy)と[利用規約](/terms)をご覧ください。\n\n## 困ったときの連絡先\n- **アカウント・容量・ファイル・共有**：{contact}にお問い合わせください。\n- **ソフトウェアの不具合や要望**：[UntitledDrive 公式プロジェクトページ](${pUrl})でお知らせください（公開のためパスワード・個人ファイル・共有リンクは記載しないでください）。\n\n## {site} と UntitledDrive の関係\n{site} は運営者が独自に運用するサイトであり、UntitledDrive は使用ソフトウェアです。ソフトウェアプロジェクトは本サイトのアカウントやファイルを管理していません。`
    :`{site} 是一个用于存放和分享文件的自建云盘站点，可在电脑或手机浏览器登录继续使用。\n\n## 你可以在这里做什么\n- **存文件**：支持单个文件与文件夹上传，大文件断网后可在恢复连接时续传。\n- **直接打开看**：常见图片、文档、音频与视频大多可在浏览器中直接查看，无需先保存到本地。\n- **站内协作共享**：可将文件夹按只读或可写权限共享给站内其他成员。\n- **链接分享**：支持按需设置密码、有效期或访问次数，随时可撤销。\n- **找回误操作**：误删文件可在回收站保留期内还原，覆盖文件可查看历史版本。\n\n## 你的文件怎么管理\n文件由本站运营者存放与维护。回收站与历史版本仅保留有限时间，本站不承诺永不中断或永不丢失，重要文件请自行保留独立备份。数据记录与服务披露见[隐私政策](/privacy)，使用规则见[服务条款](/terms)。\n\n## 遇到问题找谁\n- **账号、空间、文件或分享问题**：请联系{contact}。\n- **软件本身的问题或建议**：可前往 [UntitledDrive 官方项目页面](${pUrl}) 反馈（公开页面，请勿发布密码、私人文件或分享链接）。\n\n## {site} 和 UntitledDrive 是什么关系\n{site} 由本站运营者独立运行与管理；UntitledDrive 是本站使用的开源软件，软件项目不保管本站的账号与文件。`
   appendMarkdownBlock(L('关于本站|About this site|このサイトについて'),builtinMd,readLang,false,false,aboutVars)
  }
  const repoLink=makeExternalLink(pUrl,pUrl,readLang)
  const fontNoticeHref=typeof __DRIVE_FONT_NOTICE_HREF__==='string'&&__DRIVE_FONT_NOTICE_HREF__?__DRIVE_FONT_NOTICE_HREF__:'/fonts/NOTICE.txt'
  const fontOflHref=typeof __DRIVE_FONT_OFL_HREF__==='string'&&__DRIVE_FONT_OFL_HREF__?__DRIVE_FONT_OFL_HREF__:'/fonts/OFL.txt'
  const fontNoticeLink=h('a','',L('字体声明（NOTICE.txt）|Font notice (NOTICE.txt)|フォント表示（NOTICE.txt）'))
  fontNoticeLink.href=fontNoticeHref
  fontNoticeLink.target='_blank'
  fontNoticeLink.rel='noopener'
  const fontOflLink=h('a','',L('SIL OFL 1.1 原文（OFL.txt）|SIL OFL 1.1 text (OFL.txt)|SIL OFL 1.1 原文（OFL.txt）'))
  fontOflLink.href=fontOflHref
  fontOflLink.target='_blank'
  fontOflLink.rel='noopener'
  const runtimeDetails=h('details','legalHistoryDetails')
  const runtimeSummary=h('summary','',L('查看前端随包运行时许可原文（react 19.3.1、react-dom 19.3.1、scheduler 0.28.0，MIT）|View bundled frontend runtime license text (react 19.3.1, react-dom 19.3.1, scheduler 0.28.0 — MIT)|同梱フロントエンドランタイムのライセンス原文を表示（react 19.3.1・react-dom 19.3.1・scheduler 0.28.0・MIT）'))
  const runtimeList=h('ul','stack',...frontendRuntimeNotices.map(n=>h('li','wrap',
   h('strong','',`${n.name} ${n.version}`),
   ` (${n.license}) — ${n.copyright}`,
   n.embeddedNote?h('small','muted wrap',` · ${n.embeddedNote}`):null
  )))
  const runtimePre=h('pre','wrap',mitLicenseText)
  runtimePre.lang='en'
  runtimePre.tabIndex=0
  runtimeDetails.append(
   runtimeSummary,
   h('div','stack',
    h('p','muted wrap',L('以下为实际随生产页面脚本交付的前端运行时组件（与上方独立声明的内置字体 YZ Round UI 分开列示；Vite、TypeScript 等构建期开发依赖不进入浏览器运行包）。许可条款按英文原文展示。|These locked runtime libraries are bundled into the production browser script (kept separate from the YZ Round UI font notices above; build-time devDependencies such as Vite and TypeScript are not shipped in the browser bundle). The license text is shown verbatim in English.|以下は本番ブラウザースクリプトに実際に同梱されるフロントエンドランタイムです（上の同梱フォント YZ Round UI の表示とは分離しています。Vite や TypeScript 等のビルド時開発依存はランタイムに含まれません）。ライセンス本文は英語原文のまま表示します。')),
    runtimeList,
    runtimePre
   )
  )
  const licDisplay=readLang==='zh'
   ?`GNU Affero 通用公共许可证第 3 版（仅第 3 版，${lic}）`
   :readLang==='ja'
   ?`${licFull}（${lic}）`
   :`${licFull} (${lic})`
  const agplDetails=h('details','legalHistoryDetails')
  const agplSummary=h('summary','',L('查看 AGPL-3.0-only 许可证全文（本地离线原文）|View AGPL-3.0-only license text (offline verbatim)|AGPL-3.0-only ライセンス全文を表示（オフライン原文）'))
  const agplBody=h('div','stack')
  agplDetails.append(agplSummary,agplBody)
  let agplMounted=false
  const mountAgplText=()=>{
   if(agplMounted)return
   agplMounted=true
   const pre=h('pre','wrap',agpl3LicenseText)
   pre.lang='en'
   pre.tabIndex=0
   pre.setAttribute('role','region')
   pre.setAttribute('aria-label',L('AGPL-3.0-only 许可证原文|AGPL-3.0-only verbatim license text|AGPL-3.0-only ライセンス原文'))
   agplBody.replaceChildren(
    h('p','muted wrap',L('以下为随程序内置的 GNU Affero General Public License v3.0 英文原文（未翻译、页面载入后断网亦可读，仅适用第 3 版即 AGPL-3.0-only）。|Verbatim GNU Affero General Public License v3.0 text bundled offline (untranslated, readable even after disconnecting; applies strictly as version 3 only, AGPL-3.0-only).|以下はプログラムに同梱された GNU Affero General Public License v3.0 の英語原文です（翻訳なし・オフライン閲覧可・第3版のみ適用 AGPL-3.0-only）。')),
    pre
   )
  }
  agplDetails.addEventListener('toggle',()=>{if(agplDetails.open)mountAgplText()})
  agplDetails.addEventListener('keydown',ev=>{
   if(ev.key==='Escape'&&agplDetails.open){ev.preventDefault();ev.stopPropagation();agplDetails.open=false;agplSummary.focus({preventScroll:true})}
  })

  // LEG-06: Version/build is shown ONLY to authenticated users (backend omits it for visitors);
  // cached update status is shown ONLY to superadmins (never triggers outbound network when viewing /about).
  const hasVersion=typeof fixed.version==='string'&&fixed.version.trim()!==''
  const versionText=hasVersion
   ?`${String(fixed.version)}${fixed.build?` (${String(fixed.build)})`:''}${fixed.buildDate?` · ${formatLocalTime(fixed.buildDate,readLang)}`:''}`
   :''
  const updSummary=(fixed.updateSummary&&typeof fixed.updateSummary==='object'?fixed.updateSummary:null) as Data|null
  const formatUpdateSummary=(u:Data):string=>{
   if(u.identityStatus==='mismatch')return L('官方仓库身份核对不通过，已停用同步与更新检查|Official repository identity check failed; sync and update checks paused|公式リポジトリの確認に失敗したため同期・更新確認を停止中')
   const st=String(u.status||'never')
   const checked=u.checkedAt?formatLocalTime(u.checkedAt,readLang):''
   const tag=String(u.latestTag||'')
   if(st==='available'&&tag)return L(`检测到新版本 ${tag}（仅查看发行说明，不自动安装）|New version ${tag} available (release notes only; no automatic install)|新バージョン ${tag} があります（リリースノート閲覧のみ・自動インストールなし）`)+(checked?` · ${checked}`:'')
   if(st==='latest')return L('当前已是已检查到的最新正式版本|Up to date with latest stable release|最新の正式版です')+(checked?` · ${checked}`:'')
   if(st==='no_release')return L('官方项目尚未发布正式版本|No stable release published yet|公式プロジェクトに正式版はまだありません')+(checked?` · ${checked}`:'')
   if(st==='rate_limited')return L('上次检查触发 GitHub 限流|Last check was rate-limited by GitHub|前回の確認は GitHub により制限されました')+(checked?` · ${checked}`:'')
   if(st==='offline'||st==='error')return L('上次检查未能连接 GitHub，站点不受影响|Last check could not reach GitHub; site unaffected|前回の確認で GitHub に接続できませんでした（サイト影響なし）')+(checked?` · ${checked}`:'')
   return L('尚未检查更新（默认不自动联网）|Updates not checked yet (offline by default)|更新はまだ確認していません（既定で自動接続しません）')
  }

  const infoItems:Child[]=[
   h('li','',L('站点名称：|Site name: |サイト名：'),knownSiteName||!opts?.unavailable
    ?h('strong','',sName)
    :h('span','muted',L('站点信息暂不可用，暂无法确认|Temporarily unavailable; cannot verify yet|サイト情報を読み込めないため確認できません'))),
   h('li','',L('所用软件：|Software: |使用ソフトウェア：'),h('strong','',pName)),
   hasVersion?h('li','',L('当前版本：|Running version: |現在のバージョン：'),h('strong','',versionText)):null,
   updSummary?h('li','',L('更新提示状态（仅超级管理员可见，基于本地缓存，浏览本页不联网）：|Update notice status (superadmin only, cached locally; viewing never connects): |更新状態（最高管理者のみ・ローカルキャッシュ表示）：'),h('span','wrap',formatUpdateSummary(updSummary)),' ',link(L('前往站点与代理查看|Manage in Site & Proxy|サイトとプロキシで確認'),'admin/site','outline')):null,
   h('li','',L('官方项目（GitHub，仅在点击时打开，本页不主动联网）：|Official project (GitHub; opened only on click, never fetched automatically): |公式プロジェクト（GitHub・クリック時のみ開き自動接続しません）：'),repoLink),
   h('li','',L('软件许可证：|Software license: |ソフトウェアライセンス：'),h('strong','',licDisplay),agplDetails),
   h('li','',L('内置字体许可（本地离线可读）：|Bundled font notice (offline local files): |同梱フォントのライセンス（オフライン閲覧可）：'),fontNoticeLink,' · ',fontOflLink),
   h('li','',L('前端随包运行时许可（本地离线原文）：|Bundled frontend runtime licenses (offline original text): |同梱フロントエンドランタイムのライセンス（オフライン原文）：'),runtimeDetails),
   h('li','',L('运营主体状态：|Site operator status: |サイト運営者情報：'),opts?.unavailable
    ?h('span','muted',L('站点信息暂不可用，暂无法确认|Temporarily unavailable; cannot verify yet|サイト情報を読み込めないため確認できません'))
    :data.operatorConfigured
     ?link(L(pages.operator),'operator','outline')
     :h('span','muted',L('站点运营者尚未填写|Not yet provided by the site operator|サイト運営者による記載がありません')))
  ]

  container.append(h('hr'),h('section','stack legalBox',
   h('h2','',L('软件信息|Software information|ソフトウェア情報')),
   h('p','muted wrap',L('由 UntitledDrive 提供支持（本固定信息区由运行程序提供，不会被自定义或仓库正文覆盖）。|Powered by UntitledDrive (this fixed section is provided by the running software and cannot be overwritten by custom or repository text).|UntitledDrive を使用しています（この固定セクションはプログラムにより提供され、カスタム本文やリポジトリ内容で上書きされません）。')),
   h('ul','stack',...infoItems),
   h('p','muted wrap',L('关于页与软件更新均默认不主动联网，且绝不向 GitHub 发送用户数据；任何升级均由站点运维在服务器手动完成，本系统不自动执行更新或部署。|About sync and update checks are offline by default and never transmit user data to GitHub; upgrades are always performed manually on the server.|概要同期および更新確認は既定でオフラインであり、ユーザーデータを GitHub へ送信しません。アップグレードは常に運用者がサーバー上で手動実行します。')),
   row(link(L(pages.privacy),'privacy','outline'),link(L(pages.terms),'terms','outline'),link(L(pages.operator),'operator','outline'))
  ))
  return {el:container,ignoredCount}
 }

 if(slug==='privacy'){
  const builtinMap=(data.builtinBodies&&typeof data.builtinBodies==='object'?data.builtinBodies:null) as Data|null
  const srvBuiltin=builtinMap&&typeof builtinMap[readLang]==='string'&&builtinMap[readLang].trim()?String(builtinMap[readLang]):''
  if(srvBuiltin){
   const bOut=markdownWithStats(srvBuiltin,readLang)
   ignoredCount+=bOut.ignoredCount
   container.append(h('section','stack legalBox',
    h('h2','',L('内置隐私说明（通用，非法律意见）|Built-in privacy overview (generic, not legal advice)|組み込みプライバシー案内（一般的説明・法的助言ではありません）')),
    bOut.el
   ))
  }else{
   container.append(h('section','stack legalBox',
    h('h2','',L('内置隐私说明（通用，非法律意见）|Built-in privacy overview (generic, not legal advice)|組み込みプライバシー案内（一般的説明・法的助言ではありません）')),
    h('ul','stack',
     h('li','',L('账号与文件数据：本站点仅在运营者管理的服务器及已配置存储池内保存账号信息、文件与版本、站内共享与分享链接记录；不提供端到端加密。|Account & file data: accounts, files, versions, shares, and link records are stored on servers and storage pools managed by the site operator; end-to-end encryption is not provided.|アカウント・ファイルデータ：アカウント、ファイル、履歴、共有記録は運営者が管理するサーバーとストレージに保存されます（エンドツーエンド暗号化は非対応）。')),
     h('li','',L('访问记录与 Cookie：登录与加密分享解锁使用必要的功能 Cookie；公开分享页会按站点设置记录访问时间、操作、来源地址（可在后台开启截断）与浏览器类型。|Visit logs & cookies: essential functional cookies are used for sessions and encrypted-share unlock; public share pages log visit time, action, source IP (truncatable in admin settings), and browser type.|アクセス記録とCookie：ログインと保護共有解除に必要な機能Cookieを使用します。公開共有では日時・操作・接続元IP（設定により短縮可）・ブラウザ種別を記録します。')),
     h('li','',L('语言偏好：未手动选择语言时仅按当前浏览器请求匹配界面语言，不保存浏览器语言列表。|Language preference: automatic language selection matches the browser language without storing browser language lists.|言語設定：「自動」時はブラウザ言語に合わせるのみで、ブラウザの言語一覧は保存しません。'))
    )
   ))
  }

  if(data.services&&typeof data.services==='object'){
   const sv=data.services as Data
   const sep=readLang==='en'?', ':'、'
   const dedupById=(rawList:unknown[],toLabel:(id:string)=>string)=>{
    const out:string[]=[],seen=new Set<string>()
    for(const raw of rawList){
     const k=String(raw||'').trim()
     if(!k)continue
     const key=k.toLowerCase()
     if(seen.has(key))continue
     seen.add(key)
     const lbl=toLabel(k).trim()
     if(lbl)out.push(lbl)
    }
    return out
   }
   const oauthEntries:{id:string;baseLabel:string;channelLabel:string}[]=[]
   const seenOAuthIds=new Set<string>()
   const addOAuthEntry=(rawId:unknown,rawDefName:unknown,rawCustomName:unknown)=>{
    const pid=String(rawId||'').trim()
    if(!pid)return
    const idKey=pid.toLowerCase()
    if(seenOAuthIds.has(idKey))return
    seenOAuthIds.add(idKey)
    const defName=String(rawDefName||'').trim()
    const mapped=providerDisplay[idKey]?L(providerDisplay[idKey]):''
    const channelLabel=mapped||defName||pid
    const custom=String(rawCustomName||'').trim()
    const baseLabel=(custom&&custom!==defName&&custom.toLowerCase()!==idKey&&custom!==channelLabel)?custom:channelLabel
    oauthEntries.push({id:pid,baseLabel,channelLabel})
   }
   if(Array.isArray(sv.oauthProviderItems)){
    for(const it of sv.oauthProviderItems){
     if(!it||typeof it!=='object')continue
     const item=it as Data
     addOAuthEntry(item.id,item.name,item.displayName)
    }
   }else if(Array.isArray(sv.oauthProviders)){
    for(const raw of sv.oauthProviders)addOAuthEntry(raw,'','')
   }
   const oauthLabelCounts=new Map<string,number>()
   for(const e of oauthEntries){
    const k=e.baseLabel.toLowerCase()
    oauthLabelCounts.set(k,(oauthLabelCounts.get(k)||0)+1)
   }
   const oauthLabels=oauthEntries.map(e=>{
    if((oauthLabelCounts.get(e.baseLabel.toLowerCase())||0)>1&&e.baseLabel.toLowerCase()!==e.channelLabel.toLowerCase()){
     return readLang==='en'?`${e.baseLabel} (${e.channelLabel})`:`${e.baseLabel}（${e.channelLabel}）`
    }
    return e.baseLabel
   })
   const capLabels=dedupById(Array.isArray(sv.captchaChannels)?sv.captchaChannels:[],k=>{const lk=k.toLowerCase();return captchaChannelDisplay[lk]?L(captchaChannelDisplay[lk]):k})
   const remote=remoteStorageDisclosure(sv.remoteStorageTypes,readLang)
   const svcRows:HTMLElement[]=[]
   if(oauthLabels.length){
    svcRows.push(h('li','',L('第三方登录：|Third-party sign-in: |外部ログイン：')+oauthLabels.join(sep)))
   }
   if(capLabels.length){
    svcRows.push(h('li','',L('第三方人机验证：|External verification channels: |外部ボット認証：')+capLabels.join(sep)))
   }
   if(sv.emailEnabled===true){
    svcRows.push(h('li','',L('邮件发送渠道（通用 SMTP）：已启用，用于发送登录、验证、找回或测试邮件。|Email delivery (generic SMTP): enabled for sign-in, verification, reset, or test emails.|メール送信（汎用SMTP）：有効（ログイン・認証・再設定・テストメール送信に使用）。')))
   }
   if(remote.text)svcRows.push(h('li','wrap',remote.text))
   if(remote.warning)svcRows.push(h('li','wrap',remote.warning))
   if(sv.githubConnection===true){
    svcRows.push(h('li','',L('GitHub 连接：由服务器连接，不发送用户数据。|GitHub connection: server-initiated only; no user data is sent.|GitHub 接続：サーバーから接続し、ユーザーデータは送信しません。')))
   }
   container.append(h('section','stack legalBox',
    h('h2','',L('当前启用的外部服务（系统按实时设置生成）|Currently enabled external services (live from settings)|現在有効な外部サービス（設定から自動生成）')),
    svcRows.length?h('ul','stack',...svcRows):h('p','muted wrap',L('目前没有启用需要向外部服务发送用户数据的功能。|No features that send user data to external services are currently enabled.|現在、外部サービスへユーザーデータを送信する機能は有効になっていません。'))
   ))
  }else if(!opts?.historical){
   container.append(h('p','wrap',remoteStorageDisclosure(undefined,readLang).warning))
  }

  if(data.retention&&typeof data.retention==='object'){
   const ret=data.retention as Data
   const daysText=(n:unknown)=>readLang==='en'?`${Number(n)} day(s)`:readLang==='ja'?`${Number(n)} 日`:`${Number(n)} 天`
   const maxVer=Number(ret.maxVersions??10)
   const verDays=Number(ret.versionDays||0)
   const verRetentionText=verDays>0
    ?(readLang==='en'
     ?`latest ${maxVer} version(s), plus all versions within ${verDays} day(s)`
     :readLang==='ja'
      ?`直近 ${maxVer} 件および ${verDays} 日以内の全バージョン`
      :`最近 ${maxVer} 个版本，且保留 ${verDays} 天内的全部版本`)
    :String(maxVer)
   const sessDays=Number(ret.sessionDays??7)
   const sessShortHrs=Number(ret.sessionShortHours??24)
   const adminIdleMins=Number(ret.adminIdleMinutes??30)
   const sessionText=readLang==='en'
    ?`up to ${sessDays} day(s) with Remember me (${sessShortHrs} hours without); admin idle timeout ${adminIdleMins} minute(s)`
    :readLang==='ja'
     ?`ログイン状態保持で最大 ${sessDays} 日（未選択時は ${sessShortHrs} 時間）・管理画面アイドル期限 ${adminIdleMins} 分`
     :`勾选记住我最长 ${sessDays} 天（未勾选 ${sessShortHrs} 小时）；后台空闲超时 ${adminIdleMins} 分钟`
   const rows:HTMLElement[]=[
    h('li','',L('登录会话保留与超时：|Login session lifetime & timeout: |ログインセッション期間・タイムアウト：')+sessionText),
    h('li','',L('回收站保留期限：|Trash retention: |ゴミ箱の保持期間：')+daysText(ret.trashDays??30)),
    h('li','',L('文件历史版本保留：|File version retention: |ファイル履歴バージョン保持：')+verRetentionText),
    h('li','',L('普通分享过期记录清理：|Expired share link cleanup: |期限切れ共有リンク記録の整理：')+daysText(ret.expiredLinkDays??30)),
    h('li','',L('分享访问记录保留期限：|Share visit log retention: |共有アクセス記録の保持期間：')+daysText(ret.visitDays??90)+' · '+L(ret.truncateVisitIp?'已开启 IP 截断（新记录 IPv4 仅存前三段 /24，IPv6 仅存前 48 位 /48）|IP truncation enabled (new records store IPv4 /24 or IPv6 /48 only)|IP短縮有効（新規記録はIPv4 /24・IPv6 /48のみ保存）':'未开启 IP 截断|IP truncation disabled|IP短縮無効')),
    h('li','',L('安全审计日志保留期限：|Security audit log retention: |セキュリティ監査ログの保持期間：')+daysText(ret.auditDays??365)+' · '+L(ret.truncateAuditIp?'已开启 IP 截断（新记录 IPv4 仅存前三段 /24，IPv6 仅存前 48 位 /48）|IP truncation enabled (new records store IPv4 /24 or IPv6 /48 only)|IP短縮有効（新規記録はIPv4 /24・IPv6 /48のみ保存）':'未开启 IP 截断|IP truncation disabled|IP短縮無効')),
    h('li','',L('邮件发送记录保留期限：|Email send log retention: |メール送信履歴の保持期間：')+daysText(ret.mailLogDays??90)+'（'+L('仅存脱敏邮箱、用途、渠道、结果与耗时，不含正文或验证码|stores masked email, purpose, channel, status, and duration only; no body or codes|マスク済みアドレス・用途・結果・所要時間のみ保存し本文・コードは非保存')+'）'),
    h('li','',L('站内通知保留期限：|In-app notification retention: |サイト内通知の保持期間：')+daysText(ret.notificationDays??90)),
    h('li','',L('账号删除等待期：|Account deletion waiting period: |アカウント削除待機期間：')+daysText(ret.accountDeleteWaitDays??7)+'（'+L('等待期内账号不可登录且分享失效，管理员可撤销删除，到期后清除|Account cannot sign in and shares are unavailable during the wait; admins may cancel deletion before purge|待機期間中はログインと共有が停止され、管理者が削除を取り消せます（期限後に完全削除）')+'）')
   ]
   if(ret.backupEnabled===true&&typeof ret.backupRetainDays==='number'){
    rows.push(h('li','',L('灾备快照与延迟清理保留期限：|Backup snapshot & deferred purge retention: |バックアップ・遅延削除の保持期間：')+daysText(ret.backupRetainDays)))
   }
   container.append(h('section','stack legalBox',
    h('h2','',L('当前保存期限与访问记录设置（实时读取）|Current retention & visit settings (live)|現在の保持期間・アクセス記録設定（リアルタイム）')),
    h('ul','stack',...rows)
   ))
  }

  if(published&&resolved.body){
   appendMarkdownBlock(L('运营者补充说明|Operator supplemental notice|運営者による補足説明'),resolved.body,resolved.bodyLang,resolved.isFallback,resolved.isLegacy)
  }
  return {el:container,ignoredCount}
 }

 if(slug==='terms'){
  if(published&&resolved.body){
   appendMarkdownBlock('',resolved.body,resolved.bodyLang,resolved.isFallback,resolved.isLegacy)
   container.append(h('p','muted wrap',L('注：本站点由站点运营者独立提供服务，UntitledDrive 软件作者并非本站服务提供者；上述条款不排除法律不允许排除的责任。|Note: this site is independently operated by its site operator; the UntitledDrive software authors are not the service provider. Nothing here excludes liability that cannot be excluded by law.|注：本サイトは運営者が独自に提供するものであり、UntitledDrive の開発者はサービス提供者ではありません。法律上免責できない責任は排除されません。')))
  }else{
   const builtinMap=(data.builtinBodies&&typeof data.builtinBodies==='object'?data.builtinBodies:null) as Data|null
   const srvBuiltin=builtinMap&&typeof builtinMap[readLang]==='string'&&builtinMap[readLang].trim()?String(builtinMap[readLang]):''
   if(srvBuiltin){
    const bOut=markdownWithStats(srvBuiltin,readLang)
    ignoredCount+=bOut.ignoredCount
    container.append(h('section','stack legalBox',
     h('h2','',L('默认使用提示（非正式已发布条款）|Default usage notice (not formal published terms)|既定の利用案内（未公開・正式規約ではありません）')),
     bOut.el
    ))
   }else{
    container.append(h('section','stack legalBox',
     h('h2','',L('默认使用提示（非正式已发布条款）|Default usage notice (not formal published terms)|既定の利用案内（未公開・正式規約ではありません）')),
     h('ul','stack',
      h('li','',L('服务提供方：本站点由站点运营者独立运行与管理；UntitledDrive 软件作者不是本站点的服务提供者。|Service provider: this site is independently operated by its site operator; the UntitledDrive software authors are not the service provider.|サービス提供者：本サイトは運営者が独自に運用しています。UntitledDrive の開発者はサービス提供者ではありません。')),
      h('li','',L('账号与内容责任：请妥善保管登录凭据，确保上传与分享的内容拥有合法权利且不违反适用法律；对外分享后的已下载内容无法单方收回。|Account & content responsibility: safeguard your credentials and ensure you have rights to upload and share content; already downloaded shared content cannot be recalled.|アカウントと内容の責任：認証情報を適切に管理し、正当な権利のある内容のみ保存・共有してください。共有先でダウンロード済みの内容は回収できません。')),
      h('li','',L('配额、可用性与备份：站点受空间配额与服务器资源限制，不默认提供异地自动备份，重要文件请自行保留额外备份。|Quotas, availability & backups: storage quotas and server limits apply; automatic off-site backup is not assumed, so keep separate copies of important files.|容量・可用性・バックアップ：容量制限があり、遠隔地自動バックアップは前提とされていません。重要なデータは別途バックアップしてください。')),
      h('li','',L('责任边界：本提示不排除法律不允许排除的责任。|Liability boundary: nothing in this notice excludes liability that cannot be excluded by law.|責任の範囲：法律上排除できない責任は免除されません。'))
     )
    ))
   }
  }
  return {el:container,ignoredCount}
 }

 // slug === 'operator'
 if(opts?.unavailable){
  container.append(h('section','stack legalBox',
   h('p','wrap',L('站点运营者信息暂时无法读取，请恢复网络后重试。|Site operator details are temporarily unavailable. Reconnect and retry.|サイト運営者情報を一時的に読み込めませんでした。接続回復後に再試行してください。'))
  ))
 }else if(published&&resolved.body){
  appendMarkdownBlock('',resolved.body,resolved.bodyLang,resolved.isFallback,resolved.isLegacy)
 }else{
  container.append(h('section','stack legalBox',
   h('p','wrap',L('运营者名称、联系邮箱及适用说明：站点运营者尚未填写。|Operator name, contact email, and details: not yet filled by the site operator.|運営者名・連絡先メール・説明：サイト運営者によりまだ記入されていません。'))
  ))
 }
 return {el:container,ignoredCount}
}
function canFocusWithin(scope:HTMLElement,ownerDialog?:HTMLDialogElement|null){
 if(!scope.isConnected)return false
 const dlg=ownerDialog!==undefined?ownerDialog:scope.closest('dialog')
 const openDialogs=document.querySelectorAll('dialog[open]')
 const topDialog=openDialogs[openDialogs.length-1]||null
 if(dlg){
  if(!dlg.open||topDialog!==dlg)return false
 }else if(topDialog){
  return false
 }
 const active=document.activeElement
 return !active||active===document.body||!active.isConnected||active===dlg||scope.contains(active)
}
function markModalNewTabLink(a:HTMLAnchorElement,readLang:PageLang){
 a.target='_blank'
 a.rel='noopener'
 if(!a.dataset.modalExtMarked){
  a.dataset.modalExtMarked='1'
  const arrow=h('span','',' ↗')
  arrow.setAttribute('aria-hidden','true')
  const sr=h('span','srOnly',pickLang(readLang,'（在新窗口打开）| (opens in a new tab)|（新しいタブで開きます）'))
  a.append(arrow,sr)
 }
}
export function openPageVersionModal(slug:string,version:number,initialLang:PageLang,trigger?:HTMLElement|null,signal?:AbortSignal){
 if(signal?.aborted)return
 document.querySelectorAll<HTMLDialogElement>('dialog.legalVersionModal[open]').forEach(d=>d.close())
 let readLang:PageLang=initialLang
 let vData:Data|null=null
 const body=div()
 body.tabIndex=0
 body.setAttribute('role','region')
 body.setAttribute('aria-label',`${t(pages[slug]||slug)} v${version}`)
 body.setAttribute('aria-busy','true')
 const langBtns:Record<PageLang,HTMLButtonElement>={
  zh:btn('简体中文',()=>{readLang='zh';render()},'outline'),
  en:btn('English',()=>{readLang='en';render()},'outline'),
  ja:btn('日本語',()=>{readLang='ja';render()},'outline')
 }
 langBtns.zh.lang='zh-CN'
 langBtns.en.lang='en'
 langBtns.ja.lang='ja'
 const syncLangButtons=()=>{
  for(const l of ['zh','en','ja'] as PageLang[]){
   langBtns[l].className=readLang===l?'primary':'outline'
   langBtns[l].setAttribute('aria-pressed',String(readLang===l))
  }
 }
 function render(){
  syncLangButtons()
  const data=vData
  if(!data)return
  body.setAttribute('aria-busy','false')
  const renderedEl=renderPublicSitePage(slug,data,readLang,{historical:true}).el
  renderedEl.querySelectorAll<HTMLAnchorElement>('a[href^="#/"]').forEach(a=>markModalNewTabLink(a,readLang))
  body.replaceChildren(renderedEl)
 }
 syncLangButtons()
 const langBar=h('div','row legalLangBar',langBtns.zh,langBtns.en,langBtns.ja)
 langBar.setAttribute('role','group')
 langBar.setAttribute('aria-label',t('页内阅读语言（仅影响本弹窗，不改界面语言）|Reading language (this dialog only)|この画面の表示言語（UI設定は変更しません）'))
 const dlg=modal(`${t(pages[slug]||slug)} · v${version}`,langBar,body)
 dlg.classList.add('legalModal','legalVersionModal')
 dlg.dataset.customFocus='1'
 dlg.append(row(btn('关闭并返回|Close and return|閉じて戻る',()=>dlg.close(),'end primary')))
 let reqSeq=0
 let reqCtrl:AbortController|null=null
 const onParentAbort=()=>{
  reqSeq++
  reqCtrl?.abort();reqCtrl=null
  if(dlg.open)dlg.close()
 }
 signal?.addEventListener('abort',onParentAbort,{once:true})
 dlg.addEventListener('close',()=>{
  signal?.removeEventListener('abort',onParentAbort)
  reqSeq++
  reqCtrl?.abort();reqCtrl=null
  if(signal?.aborted)return
  if(trigger?.isConnected&&!(trigger as HTMLButtonElement).disabled){trigger.focus({preventScroll:true});return}
  const openDialogs=document.querySelectorAll('dialog[open]')
  const topDialog=openDialogs[openDialogs.length-1]
  if(topDialog){
   topDialog.querySelector<HTMLElement>('button:not(:disabled),summary,[tabindex]:not([tabindex="-1"])')?.focus({preventScroll:true})
   return
  }
  const active=document.activeElement
  if(!active||active===document.body||!active.isConnected){
   document.querySelector<HTMLElement>('main summary,main button:not(:disabled),main a[href]')?.focus({preventScroll:true})
  }
 },{once:true})
 const loadVersion=async(fromRetry=false)=>{
  if(signal?.aborted||!dlg.open)return
  const mySeq=++reqSeq
  reqCtrl?.abort()
  const ctrl=new AbortController()
  reqCtrl=ctrl
  body.setAttribute('aria-busy','true')
  body.replaceChildren(h('div','loading',t('加载中…|Loading…|読み込み中…')))
  try{
   const r=await api(`/pages/${slug}/versions/${version}`,'GET',undefined,ctrl.signal)
   if(ctrl.signal.aborted||signal?.aborted||!dlg.open||mySeq!==reqSeq)return
   if(!r||typeof r!=='object'||Array.isArray(r)||r.slug!==slug||r.published!==true||Number(r.version)!==version){
    throw new TypeError('invalid page version response')
   }
   vData=r
   render()
   if(fromRetry&&canFocusWithin(body,dlg))body.focus({preventScroll:true})
  }catch(e){
   if(ctrl.signal.aborted||signal?.aborted||!dlg.open||mySeq!==reqSeq||(e instanceof DOMException&&e.name==='AbortError'))return
   body.setAttribute('aria-busy','false')
   const errEl=h('p','error wrap',message(e))
   errEl.role='alert'
   const retryBtn=btn('重试|Retry|再試行',()=>{void loadVersion(true)},'outline')
   body.replaceChildren(errEl,retryBtn)
   if(fromRetry&&retryBtn.isConnected&&canFocusWithin(body,dlg))retryBtn.focus({preventScroll:true})
  }finally{
   if(reqCtrl===ctrl)reqCtrl=null
  }
 }
 void loadVersion(false)
}
export function legalHistorySection(slug:string,data:Data|null,getLang:()=>PageLang,signal?:AbortSignal):HTMLElement|null{
 if(slug!=='privacy'&&slug!=='terms')return null
 const count=Number(data?.historyCount||0)
 const details=h('details','legalHistoryDetails')
 const summary=h('summary','')
 const host=div()
 details.append(summary,host)
 const L=(s:string)=>pickLang(getLang(),s)
 const syncSummary=()=>{
  const curLang=getLang()
  details.lang=toHtmlLang(curLang)
  summary.textContent=pickLang(curLang,'查看旧版本|View earlier versions|以前の版を見る')+(count>0?` (${count})`:'')
 }
 syncSummary()
 let loaded=false,loading=false,reqSeq=0
 let reqCtrl:AbortController|null=null
 let items:Data[]|null=null
 let loadErr:unknown=null
 signal?.addEventListener('abort',()=>{
  reqSeq++
  reqCtrl?.abort();reqCtrl=null
 },{once:true})
 const renderHost=(focusMode:''|'retry-ok'|'retry-err'='')=>{
  syncSummary()
  if(loading){
   host.replaceChildren(h('div','loading',L('加载中…|Loading…|読み込み中…')))
   return
  }
  if(loadErr!==null){
   const errEl=h('p','error wrap',message(loadErr))
   errEl.role='alert'
   const uiLang=normalizeLangCode(lang())
   if(uiLang!==getLang())errEl.lang=toHtmlLang(uiLang)
   const retryBtn=btn(L('重试|Retry|再試行'),()=>{void loadHistory(true)},'outline')
   host.replaceChildren(errEl,retryBtn)
   if(focusMode==='retry-err'&&retryBtn.isConnected&&canFocusWithin(host))retryBtn.focus({preventScroll:true})
   return
  }
  const list=items
  if(list===null)return
  if(!list.length){
   host.replaceChildren(h('p','muted',L('尚无已发布历史版本（未到生效时间的计划版本与草稿不会在此显示）。|No published versions yet (unpublished drafts and future scheduled versions are hidden).|公開済みの履歴はまだありません（下書きや発効前の版は表示されません）。')))
   if(focusMode==='retry-ok'&&summary.isConnected&&canFocusWithin(details))summary.focus({preventScroll:true})
   return
  }
  const listEl=h('div','stack legalHistoryList')
  let firstViewBtn:HTMLButtonElement|null=null
  for(const item of list){
   const v=Number(item.version||0)
   const isCur=item.isCurrent===true
   const eff=item.effectiveAt?formatLocalTime(item.effectiveAt,getLang()):''
   const viewBtn=btn(L('查看此版本|View version|この版を見る'),()=>{openPageVersionModal(slug,v,getLang(),viewBtn,signal)},'outline')
   viewBtn.setAttribute('aria-haspopup','dialog')
   viewBtn.setAttribute('aria-label',`${L('查看此版本|View version|この版を見る')} v${v}`)
   if(!firstViewBtn)firstViewBtn=viewBtn
   listEl.append(h('div','row legalHistoryItem',
    h('strong','',`v${v}`),
    isCur?h('span','stateTag',L('当前生效|Current|現行')):'',
    eff?h('small','muted wrap',L('生效于|Effective|発効')+' '+eff):'',
    viewBtn
   ))
  }
  host.replaceChildren(listEl)
  if(focusMode==='retry-ok'&&firstViewBtn?.isConnected&&canFocusWithin(host))firstViewBtn.focus({preventScroll:true})
 }
 const loadHistory=async(fromRetry=false)=>{
  if(loaded||loading||signal?.aborted||!details.isConnected)return
  const mySeq=++reqSeq
  reqCtrl?.abort()
  const ctrl=new AbortController()
  reqCtrl=ctrl
  loading=true
  loadErr=null
  renderHost()
  try{
   const res=await api(`/pages/${slug}/history`,'GET',undefined,ctrl.signal)
   if(ctrl.signal.aborted||signal?.aborted||!details.isConnected||mySeq!==reqSeq)return
   if(!res||typeof res!=='object'||Array.isArray(res)||res.slug!==slug||!Array.isArray(res.items)){
    throw new TypeError('invalid page history response')
   }
   loading=false
   loaded=true
   items=res.items
   loadErr=null
   renderHost(fromRetry?'retry-ok':'')
  }catch(e){
   if(ctrl.signal.aborted||signal?.aborted||!details.isConnected||mySeq!==reqSeq||(e instanceof DOMException&&e.name==='AbortError'))return
   loading=false
   loaded=false
   loadErr=e
   renderHost(fromRetry?'retry-err':'')
  }finally{
   if(reqCtrl===ctrl)reqCtrl=null
  }
 }
 details.addEventListener('toggle',()=>{if(details.open&&!loaded&&!loading)void loadHistory(false)})
 details.addEventListener('pagelangchange',()=>{
  syncSummary()
  if(details.open||loaded||loading||loadErr!==null)renderHost()
 })
 return details
}
export interface LegalModalInfo{
 version:number
 published:boolean
 effectiveAt:string
 readLang:PageLang
 upcoming?:Data
}
export function openLegalModal(
 slug:'terms'|'privacy',
 initialLang:PageLang,
 trigger?:HTMLElement|null,
 opts?:{
  onLoaded?:(info:LegalModalInfo)=>void
  onLangChange?:(readLang:PageLang)=>void
  onClose?:()=>void
 }
){
 if(document.querySelector('dialog.legalModal[open]'))return
 let curSlug:'terms'|'privacy'=slug
 let readLang:PageLang=initialLang
 let pageData:Data|null=null,unavailable=false,retrying=false,retryErr:string|TypeError=''
 const contentSlot=div(),histSlot=div()
 const body=div(contentSlot,histSlot)
 body.tabIndex=0
 body.setAttribute('role','region')
 const L=(s:string)=>pickLang(readLang,s)
 const loading=h('div','loading')
 body.setAttribute('aria-busy','true')
 const modalCtrl=new AbortController()
 let reqSeq=0
 let reqCtrl:AbortController|null=null
 let histEl:HTMLElement|null=null
 let histCtrl:AbortController|null=null
 const disposeHistory=()=>{
  if(histCtrl){histCtrl.abort();histCtrl=null}
  histEl=null
  histSlot.replaceChildren()
 }
 const langBtns:Record<PageLang,HTMLButtonElement>={
  zh:btn('简体中文',()=>setLang('zh'),'outline'),
  en:btn('English',()=>setLang('en'),'outline'),
  ja:btn('日本語',()=>setLang('ja'),'outline')
 }
 langBtns.zh.lang='zh-CN'
 langBtns.en.lang='en'
 langBtns.ja.lang='ja'
 const syncLangButtons=()=>{
  for(const l of ['zh','en','ja'] as PageLang[]){
   langBtns[l].className=readLang===l?'primary':'outline'
   langBtns[l].setAttribute('aria-pressed',String(readLang===l))
  }
 }
 const extLink=h('a','outline legalNewTab')
 extLink.target='_blank'
 extLink.rel='noopener'
 const langGroup=h('div','row',langBtns.zh,langBtns.en,langBtns.ja)
 langGroup.setAttribute('role','group')
 const langBar=h('div','row legalLangBar',langGroup,extLink)
 const dlg=modal(L(pages[curSlug]||curSlug),langBar,body)
 dlg.classList.add('legalModal')
 dlg.dataset.customFocus='1'
 const returnBtn=btn('',()=>dlg.close(),'end primary')
 dlg.append(row(returnBtn))
 const dlgHeading=dlg.querySelector<HTMLElement>('h2')
 const closeBtn=dlg.querySelector<HTMLButtonElement>('button.end.icon')
 const syncModalMeta=()=>{
  dlg.lang=toHtmlLang(readLang)
  const label=L(pages[curSlug]||curSlug)
  if(dlgHeading)dlgHeading.textContent=label
  if(closeBtn){
   closeBtn.title=L(closeText)
   closeBtn.setAttribute('aria-label',closeBtn.title)
  }
  body.setAttribute('aria-label',label)
  langGroup.setAttribute('aria-label',L('页内阅读语言（仅影响本弹窗，不改界面语言）|Reading language (this dialog only)|この画面の表示言語（UI設定は変更しません）'))
  loading.textContent=L('加载中…|Loading…|読み込み中…')
  returnBtn.textContent=L('关闭并返回|Close and return|閉じて戻る')
  extLink.href='#/'+curSlug
  extLink.textContent=L('在新标签打开 ↗|Open in new tab ↗|新しいタブで開く ↗')
  extLink.setAttribute('aria-label',curSlug==='terms'
   ?L('在新标签打开《服务条款》|Open Terms of Service in new tab|利用規約を新しいタブで開く')
   :L('在新标签打开《隐私政策》|Open Privacy Policy in new tab|プライバシーポリシーを新しいタブで開く'))
 }
 syncModalMeta()
 const switchDoc=(next:'terms'|'privacy')=>{
  if(modalCtrl.signal.aborted||!dlg.open)return
  if(next===curSlug){
   if(canFocusWithin(body,dlg))body.focus({preventScroll:true})
   return
  }
  curSlug=next
  pageData=null;unavailable=false;retrying=false;retryErr=''
  syncModalMeta()
  void loadModalPage(false,true)
 }
 const render=(rebuildHistory=false)=>{
  syncLangButtons()
  const data=pageData
  if(!data)return
  body.setAttribute('aria-busy',String(retrying))
  const rendered=renderPublicSitePage(curSlug,data,readLang,{
   unavailable,
   onRetry:unavailable?()=>void loadModalPage(true):undefined,
   retrying,
   retryError:retryErr
  })
  rendered.el.querySelectorAll<HTMLAnchorElement>('a[href^="#/"]').forEach(a=>{
   const target=a.getAttribute('href')?.slice(2)||''
   if(target==='terms'||target==='privacy'){
    a.addEventListener('click',ev=>{
     if(ev.metaKey||ev.ctrlKey||ev.shiftKey||ev.altKey||ev.button!==0)return
     ev.preventDefault()
     switchDoc(target)
    })
   }else{
    markModalNewTabLink(a,readLang)
   }
  })
  contentSlot.replaceChildren(rendered.el)
  if(rebuildHistory){
   disposeHistory()
   if(!unavailable){
    const hc=new AbortController()
    histCtrl=hc
    const onModalAbort=()=>hc.abort()
    modalCtrl.signal.addEventListener('abort',onModalAbort,{once:true})
    hc.signal.addEventListener('abort',()=>modalCtrl.signal.removeEventListener('abort',onModalAbort),{once:true})
    histEl=legalHistorySection(curSlug,data,()=>readLang,hc.signal)
    if(histEl)histSlot.replaceChildren(histEl)
   }
  }else if(histEl){
   histEl.dispatchEvent(new Event('pagelangchange'))
  }
 }
 function setLang(next:PageLang){
  readLang=next
  syncModalMeta()
  syncLangButtons()
  if(!pageData)return
  if(!unavailable&&curSlug===slug)opts?.onLangChange?.(readLang)
  render(false)
 }
 syncLangButtons()
 dlg.addEventListener('close',()=>{
  reqSeq++
  reqCtrl?.abort();reqCtrl=null
  disposeHistory()
  modalCtrl.abort()
  if(opts?.onClose){opts.onClose();return}
  if(trigger?.isConnected&&!(trigger as HTMLButtonElement).disabled){trigger.focus({preventScroll:true});return}
  const openDialogs=document.querySelectorAll('dialog[open]')
  const topDialog=openDialogs[openDialogs.length-1]
  topDialog?.querySelector<HTMLElement>('button:not(:disabled)')?.focus({preventScroll:true})
 },{once:true})
 const loadModalPage=async(fromRetry=false,focusBody=false)=>{
  if(modalCtrl.signal.aborted||!dlg.open)return
  const mySeq=++reqSeq
  const reqSlug=curSlug
  reqCtrl?.abort()
  const ctrl=new AbortController()
  reqCtrl=ctrl
  const onModalAbort=()=>ctrl.abort()
  modalCtrl.signal.addEventListener('abort',onModalAbort,{once:true})
  if(fromRetry&&pageData){
   retrying=true;retryErr=''
   render(false)
  }else{
   retrying=false;retryErr=''
   disposeHistory()
   body.setAttribute('aria-busy','true')
   contentSlot.replaceChildren(loading)
  }
  try{
   const r=await api('/pages/'+reqSlug,'GET',undefined,ctrl.signal)
   if(ctrl.signal.aborted||modalCtrl.signal.aborted||!dlg.open||mySeq!==reqSeq||reqSlug!==curSlug)return
   if(!r||typeof r!=='object'||Array.isArray(r)||r.slug!==reqSlug||typeof r.published!=='boolean')throw new TypeError('invalid page response')
   pageData=r;unavailable=false;retrying=false;retryErr=''
   render(true)
   const published=r.published===true
   const ver=published&&Number.isInteger(Number(r.version))&&Number(r.version)>=1?Number(r.version):0
   if(reqSlug===slug){
    opts?.onLoaded?.({
     version:ver,
     published,
     effectiveAt:typeof r.effectiveAt==='string'?r.effectiveAt:'',
     readLang,
     upcoming:r.upcoming&&typeof r.upcoming==='object'?r.upcoming:undefined
    })
   }
   if((fromRetry||focusBody)&&canFocusWithin(body,dlg))body.focus({preventScroll:true})
  }catch(e){
   if(ctrl.signal.aborted||modalCtrl.signal.aborted||!dlg.open||mySeq!==reqSeq||reqSlug!==curSlug||(e instanceof DOMException&&e.name==='AbortError'))return
   retrying=false
   retryErr=fromRetry?(e instanceof TypeError?e:message(e)):''
   pageData={slug:reqSlug,published:false,operatorConfigured:false};unavailable=true
   render(true)
   if(fromRetry&&canFocusWithin(body,dlg)){
    contentSlot.querySelector<HTMLElement>('[data-page-retry="1"]')?.focus({preventScroll:true})
   }else if(focusBody&&canFocusWithin(body,dlg)){
    body.focus({preventScroll:true})
   }
  }finally{
   modalCtrl.signal.removeEventListener('abort',onModalAbort)
   if(reqCtrl===ctrl)reqCtrl=null
  }
 }
 void loadModalPage(false)
}
function previewCustomPrimary(rawHex:string){
 const clean=rawHex.trim().toUpperCase()
 if(!/^#[0-9A-F]{6}$/.test(clean))return null
 const rgb:[number,number,number]=[parseInt(clean.slice(1,3),16),parseInt(clean.slice(3,5),16),parseInt(clean.slice(5,7),16)]
 const lin=(v:number)=>{const s=v/255;return s<=0.04045?s/12.92:((s+0.055)/1.055)**2.4}
 const lum=(c:[number,number,number])=>0.2126*lin(c[0])+0.7152*lin(c[1])+0.0722*lin(c[2])
 const cr=(a:[number,number,number],b:[number,number,number])=>{const la=lum(a),lb=lum(b);return (Math.max(la,lb)+0.05)/(Math.min(la,lb)+0.05)}
 const toHex=(c:[number,number,number])=>'#'+c.map(v=>v.toString(16).padStart(2,'0').toUpperCase()).join('')
 const r=rgb[0]/255,g=rgb[1]/255,b=rgb[2]/255
 const mx=Math.max(r,g,b),mn=Math.min(r,g,b),origL=(mx+mn)/2
 let h=0,s=0
 if(mx!==mn){
  const d=mx-mn
  s=origL>0.5?d/(2-mx-mn):d/(mx+mn)
  h=(mx===r?(g-b)/d+(g<b?6:0):mx===g?(b-r)/d+2:(r-g)/d+4)*60
 }
 const hsl=(hh:number,ss:number,ll:number):[number,number,number]=>{
  ss=Math.max(0,Math.min(1,ss));ll=Math.max(0,Math.min(1,ll))
  if(ss===0){const v=Math.round(ll*255);return [v,v,v]}
  const q=ll<0.5?ll*(1+ss):ll+ss-ll*ss,p=2*ll-q
  const f=(t:number)=>{if(t<0)t+=1;if(t>1)t-=1;if(t<1/6)return p+(q-p)*6*t;if(t<0.5)return q;if(t<2/3)return p+(q-p)*(2/3-t)*6;return p}
  const hk=((hh%360)+360)%360/360
  return [Math.round(f(hk+1/3)*255),Math.round(f(hk)*255),Math.round(f(hk-1/3)*255)]
 }
 const dangerClose=s>=0.25&&(h<=22||h>=340)
 const ref=hsl(h,Math.min(s,0.85),0.5)
 const mix=(a:[number,number,number],b:[number,number,number],t:number):[number,number,number]=>[Math.round(a[0]*(1-t)+b[0]*t),Math.round(a[1]*(1-t)+b[1]*t),Math.round(a[2]*(1-t)+b[2]*t)]
 const lSel=mix([255,255,255],ref,0.11)
 const lOK=(c:[number,number,number])=>cr(c,[255,255,255])>=4.5&&cr(c,[255,248,251])>=4.5&&cr(c,[255,243,248])>=4.5&&cr(c,[255,240,246])>=4.5&&cr(c,lSel)>=4.5&&cr([58,31,46],lSel)>=4.5
 let lCol=rgb,lL=origL
 if(!lOK(lCol)){let lo=0,hi=origL;for(let i=0;i<24;i++){const mid=(lo+hi)/2;if(lOK(hsl(h,s,mid)))lo=mid;else hi=mid}lL=lo;lCol=hsl(h,s,lL)}
 const lHover=hsl(h,s,Math.max(0,lL-0.05)),lPress=hsl(h,s,Math.max(0,lL-0.10))
 const dOK=(c:[number,number,number])=>cr(c,[11,11,13])>=4.5&&cr(c,[26,18,24])>=4.5&&cr(c,[36,26,33])>=4.5&&cr(c,[44,32,41])>=4.5&&cr(c,[46,31,40])>=4.5&&cr(c,[58,34,48])>=4.5
 let dCol=rgb
 if(!dOK(dCol)){let lo=Math.min(origL,0.96),hi=0.96;for(let i=0;i<24;i++){const mid=(lo+hi)/2;if(dOK(hsl(h,s,mid)))hi=mid;else lo=mid}dCol=hsl(h,s,hi)}
 const bSel:[number,number,number]=[Math.min(22,Math.round(ref[0]*22/255)),Math.min(22,Math.round(ref[1]*22/255)),Math.min(22,Math.round(ref[2]*22/255))]
 const bOK=(c:[number,number,number])=>cr(c,[0,0,0])>=4.5&&cr(c,[13,13,13])>=4.5&&cr(c,[20,20,20])>=4.5&&cr(c,[22,22,22])>=4.5&&cr(c,bSel)>=4.5&&cr([237,237,237],bSel)>=4.5
 let bCol=rgb
 if(!bOK(bCol)){let lo=Math.min(origL,0.96),hi=0.96;for(let i=0;i<24;i++){const mid=(lo+hi)/2;if(bOK(hsl(h,s,mid)))hi=mid;else lo=mid}bCol=hsl(h,s,hi)}
 const round1=(v:number)=>Math.round(v*10)/10
 const ok=lOK(lCol)&&lOK(lHover)&&lOK(lPress)&&dOK(dCol)&&bOK(bCol)&&bSel.every(v=>v<=22)
 return {
  chosen:clean,
  ok,
  dangerClose,
  light:toHex(lCol),
  dark:toHex(dCol),
  black:toHex(bCol),
  blackSelected:toHex(bSel),
  lightMin:round1(Math.min(cr(lCol,[255,255,255]),cr(lCol,[255,248,251]),cr(lCol,[255,243,248]),cr(lCol,[255,240,246]),cr(lCol,lSel))),
  darkMin:round1(Math.min(cr(dCol,[11,11,13]),cr(dCol,[26,18,24]),cr(dCol,[36,26,33]),cr(dCol,[44,32,41]),cr(dCol,[46,31,40]),cr(dCol,[58,34,48]))),
  blackMin:round1(Math.min(cr(bCol,[0,0,0]),cr(bCol,[13,13,13]),cr(bCol,[20,20,20]),cr(bCol,[22,22,22]),cr(bCol,bSel)))
 }
}
export function branding(values:Data){
 const initBg=String(values.background||'')
 const initPrimary=String(values.primary||'').trim().toUpperCase()
 const primary=input('primary','color',values.primary||'#b23f73')
 const use=input('custom','checkbox',!!values.primary)
 primary.disabled=!use.checked
 const colorReport=div()
 const updateColorReport=()=>{
  primary.disabled=!use.checked
  if(!use.checked){
   colorReport.replaceChildren(hint('未启用站点配色时，仅提供樱粉与蔚蓝两套预设；若停用已启用的站点配色，已选用户的偏好会保留并在重新启用后恢复。|When disabled, only Sakura and Azure presets are offered; existing users’ Site color preference is preserved and restored if re-enabled.|無効時は桜色・青のみ表示されます。無効化しても利用者の選択は保持され、再有効化時に復元されます。'))
   return
  }
  const p=previewCustomPrimary(primary.value)
  if(!p){colorReport.replaceChildren();return}
  const rows:Child[]=[
   hint(`${t('您选择的主色|Chosen color|選択色')}：${p.chosen} · ${t('浅色实际|Light actual|ライト実際')}：${p.light} (${p.lightMin}:1) · ${t('深色实际|Dark actual|ダーク実際')}：${p.dark} (${p.darkMin}:1) · ${t('纯黑实际|Black actual|純黒実際')}：${p.black} (${p.blackMin}:1，${t('纯黑选中底色上限 ≤#161616|Black fill cap ≤#161616|純黒塗り上限 ≤#161616')}：${p.blackSelected})。${t('保存时由服务端重新计算 WCAG 2.2 AA 对比度（文字 ≥4.5:1），固定状态色、文件类型色与纯黑背景不变。|The server recomputes WCAG 2.2 AA contrast (text ≥4.5:1) on save; status colors, file-type colors, and pure-black surfaces stay fixed.|保存時にサーバー側で WCAG 2.2 AA（文字 ≥4.5:1）を再計算します。状態色・ファイル種別色・純黒背景は固定です。')}`)
  ]
  if(!p.ok){
   const errNote=h('p','error wrap',t('当前主色在自动调整深浅后仍无法同时满足浅色、深色与纯黑模式的 WCAG 2.2 AA 对比度（≥4.5:1）及纯黑填充上限（≤#161616），保存时将被服务端拒绝。|This primary color cannot satisfy WCAG 2.2 AA contrast (≥4.5:1) and the pure-black fill cap (≤#161616) across light, dark, and black modes even after adjustment; saving will be rejected by the server.|このメインカラーは明度調整後もライト・ダーク・純黒の WCAG 2.2 AA 対比（≥4.5:1）および純黒塗り上限（≤#161616）を満たせないため、保存時にサーバーで拒否されます。'))
   errNote.role='alert'
   rows.push(errNote)
  }
  if(p.dangerClose){
   rows.push(h('p','envNotice wrap',t('提示：所选主色与危险警示色较为接近，请留意按钮与删除操作的区分（不阻止保存；界面状态仍通过图标与文字区分）。|Note: this color is close to the danger color—saving is still allowed, and states remain distinguished by icons and labels.|注意：選択色が危険・警告色に近い色相です（保存は可能です。状態はアイコンと文字でも区別されます）。')))
  }
  colorReport.replaceChildren(...rows.filter((x):x is Node|string=>!!x))
 }
 use.addEventListener('change',updateColorReport)
 primary.addEventListener('input',updateColorReport)
 updateColorReport()
 let background=initBg
 const preview=img('','bgPreview');preview.hidden=!background
 if(background)preview.src=background
 const file=input('','file');file.accept='image/png,image/webp,image/jpeg'
 file.addEventListener('change',ev=>{ev.stopPropagation()})
 const el=div()
 const notifyDraft=()=>{el.dispatchEvent(new Event('input',{bubbles:true}))}
 const clear=()=>{background='';preview.hidden=true;file.value='';notifyDraft()}
 const resetColor=()=>{use.checked=false;primary.value='#b23f73';updateColorReport();notifyDraft()}
 const resetDraft=()=>{
  background=initBg
  preview.hidden=!background
  preview.src=background||''
  file.value=''
  use.checked=!!initPrimary
  primary.value=initPrimary||'#b23f73'
  updateColorReport()
 }
 const isDirty=()=>{
  const curPrimary=use.checked?primary.value.trim().toUpperCase():''
  return background!==initBg||curPrimary!==initPrimary
 }
 const previewInfo=()=>({
  enabled:use.checked,
  persistedPrimary:initPrimary,
  draftPrimary:use.checked?primary.value.trim().toUpperCase():'',
  derived:use.checked?previewCustomPrimary(primary.value):null
 })
 file.onchange=async()=>{
 const source=file.files?.[0];if(!source)return
 try{
 if(!file.accept.split(',').includes(source.type)||source.size>10485760)throw Error(t('请选择 10 MB 以内的 PNG、JPEG 或 WebP|Choose PNG, JPEG or WebP under 10 MB|10 MB 以内の画像を選択'))
 const bitmap=await createImageBitmap(source)
 if(bitmap.width<1280||Math.max(bitmap.width,bitmap.height)>8000)throw Error(t('宽度至少 1280 像素，任一边不超过 8000|Minimum width 1280, maximum side 8000 px|幅1280以上、一辺8000以下'))
 const canvas=h('canvas'),scale=Math.min(1,1800/Math.max(bitmap.width,bitmap.height))
 canvas.width=bitmap.width*scale;canvas.height=bitmap.height*scale
 canvas.getContext('2d')!.drawImage(bitmap,0,0,canvas.width,canvas.height);bitmap.close()
 const data=canvas.toDataURL('image/webp',.8)
 if(data.length>900000)throw Error(t('图片过大，请先压缩|Compress this image first|画像を圧縮してください'))
 preview.src=background=data;preview.hidden=false
 notifyDraft()
 }catch(e){fail(e);file.value=''}
 }
 el.append(
  field('登录背景|Login background|ログイン背景',file),
  preview,
  row(btn('恢复默认背景|Reset background|背景をリセット',clear,'outline')),
  field('启用站点配色|Enable site color|サイト配色',use),
  row(field('站点主色|Site primary color|サイトメインカラー',primary),btn('恢复默认配色|Reset default color|既定配色に戻す',resetColor,'outline')),
  colorReport
 )
 return {el,read:()=>({background,primary:use.checked?primary.value:'',custom:undefined}),resetDraft,isDirty,previewInfo}
}
const clamp=(v:number,min:number,max:number)=>Math.max(min,Math.min(max,v))
const assetTypes=['image/png','image/jpeg','image/webp']
const isOffline=()=>typeof navigator!=='undefined'&&navigator.onLine===false
let cropSeq=0
let pendingCropFocusKey='',pendingCropFocusAt=0
export interface CropVerifyInfo{
 status:'unchanged'|'changed'
 serverDiffersFromPage?:boolean
 hasImage:boolean
 previewUrl?:string
 fallbackPreview?:HTMLElement
 previewAlt?:string
 summary:string
}
export type CropVerifyResult=CropVerifyInfo|void
export type CropOutcome='saved'|'kept_server'|'closed_synced'|'cancelled'
export interface SquareCropOptions{
 title:string
 circular?:boolean
 showSitePreviews?:boolean
 outputSize?:number
 onConfirm:(blob:Blob,reqSignal:AbortSignal)=>Promise<void>
 onVerify?:(reqSignal:AbortSignal)=>Promise<CropVerifyResult>
}
export function openSquareCropper(bitmap:ImageBitmap,opts:SquareCropOptions,signal?:AbortSignal):Promise<CropOutcome>{
 if(signal?.aborted){bitmap.close();return Promise.resolve('cancelled')}
 const previewSize=256,outSize=opts.outputSize||256
 const canvas=h('canvas','cropCanvas')
 const ctx=canvas.getContext('2d')
 if(!ctx){bitmap.close();return Promise.reject(Error(t('当前浏览器不支持图片裁剪预览|Image crop preview is unavailable in this browser.|このブラウザではトリミングプレビューを利用できません。')))}
 return new Promise(resolve=>{
  const seq=++cropSeq
  const baseSide=Math.min(bitmap.width,bitmap.height)
  let zoom=1,offX=0,offY=0,dragging=false,dragPointerId:number|null=null,dragX=0,dragY=0
  let settled=false,released=false,saving=false,verifyPending=false,verifyVisible=false,uncertainEver=false,serverChanged=false,abortedBySignal=false
  let outcome:CropOutcome='cancelled'
  const release=()=>{if(!released){released=true;bitmap.close()}}
  const finish=(res:CropOutcome)=>{
   if(settled)return
   settled=true
   release()
   resolve(res)
  }
  const helpNote=hint('支持单指点击按钮、滑块或键盘方向键/+/-/0 调整，无需拖拽或双指缩放；确认后才会保存，取消或失败均保留原图。|Adjust using single-tap buttons, slider, or keyboard arrows/+/-/0 without dragging or pinching. Only confirming saves; cancelling or errors keep the existing image.|ボタン・スライダー・キーボードの矢印/+/-/0でドラッグやピンチなしに調整できます。確定時のみ保存され、中止や失敗時は元の画像が保持されます。')
  helpNote.id='crop-help-'+seq
  const status=hint('')
  status.id='crop-status-'+seq
  const srLive=h('span','srOnly')
  srLive.setAttribute('role','status')
  srLive.setAttribute('aria-live','polite')
  srLive.setAttribute('aria-atomic','true')
  let announceSeq=0
  const announce=(text:string)=>{
   const mySeq=++announceSeq
   srLive.textContent=''
   queueMicrotask(()=>{if(!settled&&mySeq===announceSeq)srLive.textContent=text})
  }
  canvas.width=previewSize;canvas.height=previewSize
  canvas.tabIndex=0
  canvas.setAttribute('role','img')
  canvas.setAttribute('aria-keyshortcuts','ArrowLeft ArrowRight ArrowUp ArrowDown + - 0 Home')
  canvas.setAttribute('aria-label',t(opts.circular
   ?'圆形裁剪预览，可用方向键平移（Shift 微调）、加减键缩放、0 键复位|Circular crop preview. Use arrow keys to pan (Shift for fine steps), + or - to zoom, 0 to reset.|円形トリミングプレビュー。矢印キーで移動（Shiftで微調整）、+/-で拡大縮小、0でリセットできます。'
   :'方形裁剪预览，可用方向键平移（Shift 微调）、加减键缩放、0 键复位|Square crop preview. Use arrow keys to pan (Shift for fine steps), + or - to zoom, 0 to reset.|正方形トリミングプレビュー。矢印キーで移動（Shiftで微調整）、+/-で拡大縮小、0でリセットできます。'))
  canvas.setAttribute('aria-describedby',`${helpNote.id} ${status.id}`)
  const frame=h('div','cropFrame'+(opts.circular?' circle':''),canvas)
  const miniTargets:Array<{canvas:HTMLCanvasElement;ctx:CanvasRenderingContext2D;size:number}>=[]
  let miniStrip:HTMLElement|null=null
  if(opts.showSitePreviews){
   const specs:[number,string][]=[[32,'顶栏|Top bar|ヘッダー'],[56,'登录页|Sign-in|ログイン'],[16,'标签图标|Favicon|ファビコン']]
   miniStrip=h('div','row brandPreviewRow')
   miniStrip.setAttribute('role','group')
   miniStrip.setAttribute('aria-label',t('站点标志预览尺寸|Site logo preview sizes|サイトロゴのプレビューサイズ'))
   for(const [sz,label] of specs){
    const c=h('canvas','brandMini');c.width=sz;c.height=sz;c.style.width=sz+'px';c.style.height=sz+'px'
    c.setAttribute('aria-hidden','true')
    const mc=c.getContext('2d')
    if(mc)miniTargets.push({canvas:c,ctx:mc,size:sz})
    miniStrip.append(h('div','brandMiniItem',c,h('small','muted',t(label))))
   }
  }
  const verifyBox=h('div','envNotice stack')
  verifyBox.hidden=true
  const renderVerifyInfo=(info:CropVerifyInfo)=>{
   let previewEl:HTMLElement|null=null
   if(info.hasImage&&info.previewUrl){
    const pic=img(info.previewUrl,opts.circular?'avatarLgImg customLogo':'avatarLgImg')
    pic.alt=info.previewAlt||t('服务端当前图像预览|Current server image preview|サーバー上の現在の画像プレビュー')
    const loadErr=h('small','error wrap')
    loadErr.role='alert'
    loadErr.hidden=true
    pic.onerror=()=>{
     pic.hidden=true
     loadErr.textContent=t('服务端预览图加载失败（网络可能不稳定），请稍后再次点击「刷新核实状态」。|Failed to load the server image preview (network may be unstable). Click Refresh to verify again later.|サーバープレビュー画像の読み込みに失敗しました（通信が不安定な可能性があります）。後ほど再度「状態を更新して確認」を押してください。')
     loadErr.hidden=false
    }
    previewEl=div(pic,loadErr)
   }else if(info.fallbackPreview){
    previewEl=info.fallbackPreview
   }
   const heading=info.status==='changed'
    ?t('服务端当前图像（已变更）|Current server image (changed)|サーバー上の現在の画像（変更あり）')
    :t('服务端当前图像（截至本次核实未变）|Current server image (unchanged at this check)|サーバー上の現在の画像（この確認時点では変更なし）')
   verifyBox.replaceChildren(row(previewEl,div(h('strong','wrap',heading),h('p','wrap',info.summary))))
   verifyBox.hidden=false
  }
  const err=h('div','error');err.role='alert'
  const clearFeedback=()=>{
   if(!verifyPending)err.textContent=''
  }
  const slider=input('zoom','range','100')
  slider.min='100';slider.max='300';slider.step='10'
  slider.setAttribute('aria-label',t('缩放比例|Zoom level|拡大率'))
  const metrics=()=>{
   const cropSide=baseSide/zoom
   const maxX=Math.max(0,(bitmap.width-cropSide)/2),maxY=Math.max(0,(bitmap.height-cropSide)/2)
   offX=clamp(offX,-maxX,maxX);offY=clamp(offY,-maxY,maxY)
   return {cropSide,maxX,maxY,sx:(bitmap.width-cropSide)/2+offX,sy:(bitmap.height-cropSide)/2+offY}
  }
  const render=(note='')=>{
   if(released)return
   const {cropSide,maxX,maxY,sx,sy}=metrics()
   ctx.clearRect(0,0,previewSize,previewSize)
   ctx.drawImage(bitmap,sx,sy,cropSide,cropSide,0,0,previewSize,previewSize)
   for(const m of miniTargets){
    m.ctx.clearRect(0,0,m.size,m.size)
    m.ctx.drawImage(bitmap,sx,sy,cropSide,cropSide,0,0,m.size,m.size)
   }
   const pct=Math.round(zoom*100)
   slider.value=String(pct)
   slider.setAttribute('aria-valuetext',pct+'%')
   const px=maxX>0?Math.round((offX/maxX)*100):0
   const py=maxY>0?Math.round((offY/maxY)*100):0
   const baseStatus=pct+'% · '+t('水平|Horizontal|水平')+' '+px+'% · '+t('垂直|Vertical|垂直')+' '+py+'%'
   status.textContent=note?`${baseStatus} · ${note}`:baseStatus
   return status.textContent
  }
  const panBy=(dxRatio:number,dyRatio:number)=>{
   if(released||saving)return
   const {cropSide}=metrics()
   const prevX=offX,prevY=offY
   offX+=dxRatio*cropSide;offY+=dyRatio*cropSide;clearFeedback()
   const after=metrics()
   let note=''
   if((dxRatio!==0&&after.maxX===0)||(dyRatio!==0&&after.maxY===0)){
    note=t('当前方向已显示完整画面，请先放大后再平移|Full frame shown on this axis; zoom in first to pan|この方向は全体表示中です。先に拡大してから移動してください')
   }else if(after.maxX>0&&dxRatio!==0&&Math.abs(offX-prevX)<1e-6){
    note=t(dxRatio<0?'已到达左边缘|Reached left edge|左端に到達しました':'已到达右边缘|Reached right edge|右端に到達しました')
   }else if(after.maxY>0&&dyRatio!==0&&Math.abs(offY-prevY)<1e-6){
    note=t(dyRatio<0?'已到达上边缘|Reached top edge|上端に到達しました':'已到达下边缘|Reached bottom edge|下端に到達しました')
   }
   const text=render(note)
   if(text)announce(text)
  }
  const zoomTo=(next:number,silent=false)=>{
   if(released||saving)return
   const clamped=clamp(Math.round(next*10)/10,1,3)
   const hitLimit=Math.abs(clamped-zoom)<1e-6
   let note=''
   if(hitLimit&&next<1)note=t('已到达最小缩放 100%|Already at minimum zoom (100%)|最小拡大率（100%）です')
   else if(hitLimit&&next>3)note=t('已到达最大缩放 300%|Already at maximum zoom (300%)|最大拡大率（300%）です')
   zoom=clamped;clearFeedback()
   const text=render(note)
   if(!silent&&text)announce(text)
  }
  const reset=()=>{
   if(released||saving)return
   zoom=1;offX=0;offY=0;clearFeedback()
   const text=render(t('已复位|Reset|リセットしました'))
   if(text)announce(text)
  }
  slider.oninput=()=>zoomTo(Number(slider.value)/100,true)
  slider.onchange=()=>{const text=render();if(text)announce(text)}
  canvas.addEventListener('pointerdown',e=>{
   if(!e.isPrimary||released||saving)return
   dragging=true;dragPointerId=e.pointerId;dragX=e.clientX;dragY=e.clientY
   try{canvas.setPointerCapture(e.pointerId)}catch{}
  })
  canvas.addEventListener('pointermove',e=>{
   if(!dragging||e.pointerId!==dragPointerId||released||saving)return
   const rect=canvas.getBoundingClientRect()
   if(!rect.width||!rect.height)return
   const {cropSide}=metrics()
   offX-=((e.clientX-dragX)/rect.width)*cropSide
   offY-=((e.clientY-dragY)/rect.height)*cropSide
   dragX=e.clientX;dragY=e.clientY;clearFeedback();render()
  })
  const stopDrag=(e:PointerEvent)=>{if(e.pointerId===dragPointerId){dragging=false;dragPointerId=null}}
  canvas.addEventListener('pointerup',stopDrag)
  canvas.addEventListener('pointercancel',stopDrag)
  canvas.addEventListener('lostpointercapture',stopDrag)
  canvas.addEventListener('keydown',e=>{
   if(e.ctrlKey||e.metaKey||e.altKey||e.isComposing)return
   const step=e.shiftKey?0.02:0.1
   if(e.key==='ArrowLeft'){e.preventDefault();panBy(-step,0)}
   else if(e.key==='ArrowRight'){e.preventDefault();panBy(step,0)}
   else if(e.key==='ArrowUp'){e.preventDefault();panBy(0,-step)}
   else if(e.key==='ArrowDown'){e.preventDefault();panBy(0,step)}
   else if(e.key==='+'||e.key==='='){e.preventDefault();zoomTo(zoom+0.2)}
   else if(e.key==='-'||e.key==='_'){e.preventDefault();zoomTo(zoom-0.2)}
   else if(e.key==='0'||e.key==='Home'){e.preventDefault();reset()}
  })
  const panLeft=btn('←',()=>panBy(-0.1,0),'outline icon','向左平移|Pan left|左へ移動')
  const panUp=btn('↑',()=>panBy(0,-0.1),'outline icon','向上平移|Pan up|上へ移動')
  const panDown=btn('↓',()=>panBy(0,0.1),'outline icon','向下平移|Pan down|下へ移動')
  const panRight=btn('→',()=>panBy(0.1,0),'outline icon','向右平移|Pan right|右へ移動')
  const resetBtn=btn('复位|Reset|リセット',reset,'outline')
  const panBar=h('div','row cropPad',panLeft,panUp,panDown,panRight,resetBtn)
  panBar.setAttribute('role','group')
  panBar.setAttribute('aria-label',t('平移位置|Pan position|位置を移動'))
  const zoomOutBtn=btn('−',()=>zoomTo(zoom-0.2),'outline icon','缩小|Zoom out|縮小')
  const zoomInBtn=btn('+',()=>zoomTo(zoom+0.2),'outline icon','放大|Zoom in|拡大')
  const zoomBar=h('div','row cropZoom',zoomOutBtn,slider,zoomInBtn)
  zoomBar.setAttribute('role','group')
  zoomBar.setAttribute('aria-label',t('缩放控制|Zoom controls|拡大・縮小'))
  let dialog:HTMLDialogElement|null=null
  const cancelIdle=t('取消|Cancel|キャンセル')
  const cancelBusy=t('停止等待并关闭|Stop waiting and close|待機を中止して閉じる')
  const confirmDefaultLabel=t('确认并保存|Confirm and save|確定して保存')
  const confirmRetryLabel=t('使用当前裁剪重新保存|Save current crop again|現在のトリミングで再保存')
  let reqSeq=0,inflightKind:''|'confirm'|'verify'=''
  let reqCtrl:AbortController|null=null
  const stopInflight=(fromUser:boolean)=>{
   const kind=inflightKind
   inflightKind=''
   reqSeq++
   if(reqCtrl){reqCtrl.abort();reqCtrl=null}
   if(fromUser&&kind){
    const msg=kind==='verify'
     ?t('已停止等待状态核实并关闭弹窗（不会自动重发）；先前更改结果仍未确认，请稍后刷新页面核实当前图像。|Stopped waiting for status verification and closed the dialog (nothing will be re-sent). The earlier change remains unconfirmed; refresh later to verify the current image.|状態確認の待機を中止して閉じました（自動再送は行いません）。先の変更結果は未確認のままのため、後で画面を更新して確認してください。')
     :t('已停止等待并关闭弹窗（不会自动重发）；无法确认服务端是否已处理该更改，请刷新页面核实当前图像状态。|Stopped waiting and closed the dialog (nothing will be re-sent automatically). It is uncertain whether the server processed the change; refresh to verify the current image.|待機を中止して閉じました（自動再送は行いません）。サーバー側で変更が処理されたかは未確認のため、画面を更新して現在の画像を確認してください。')
    window.setTimeout(()=>{if(!signal?.aborted)toast(msg,true)},0)
   }
  }
  const abandonUnverified=(fromUser:boolean)=>{
   if(!verifyPending&&!uncertainEver)return
   const checkedUnchanged=!verifyPending&&uncertainEver
   verifyPending=false
   uncertainEver=false
   if(fromUser){
    const msg=checkedUnchanged
     ?t('已关闭裁剪弹窗（未再次提交）；截至上次核实时服务端仍显示原图像，若先前提交仍在服务端处理中稍后仍可能生效，请稍后刷新确认。|Closed the crop dialog without re-submitting. The server still showed the previous image at the last check, though an earlier upload may still finish; refresh later to confirm.|再送信せずにトリミングを閉じました。直前の確認時点ではサーバー上は元の画像のままでしたが、先の送信が処理中の場合は後から反映されることがあるため、後ほど更新して確認してください。')
     :t('已关闭裁剪弹窗（未再次提交）；先前更改结果仍未核实，请刷新页面确认当前图像。|Closed the crop dialog without re-submitting. The earlier change remains unconfirmed; refresh to verify the current image.|再送信せずにトリミングを閉じました。先の変更結果は未確認のままのため、画面を更新して現在の画像を確認してください。')
    window.setTimeout(()=>{if(!signal?.aborted)toast(msg,true)},0)
   }
  }
  const cancelBtn=btn('取消|Cancel|キャンセル',()=>{
   const wasInflight=!!inflightKind
   if(wasInflight){
    stopInflight(true)
    verifyPending=false
    uncertainEver=false
    outcome='cancelled'
   }else if(serverChanged){
    verifyPending=false
    uncertainEver=false
    outcome='closed_synced'
   }else{
    abandonUnverified(true)
    outcome='cancelled'
   }
   release()
   if(dialog?.open)dialog.close()
   else finish(outcome)
  },'outline')
  const editControls=[panLeft,panUp,panDown,panRight,resetBtn,zoomOutBtn,zoomInBtn]
  const makeActionBtn=(label:string,cls:string,handler:()=>Promise<void>|void)=>{
   const b=h('button',cls,t(label));b.type='button'
   b.onclick=()=>{void handler()}
   return b
  }
  const keepServerBtn=makeActionBtn('采用服务端当前图像|Use current server image|サーバーの現在の画像を使う','primary',()=>{
   if(released||saving||!serverChanged)return
   verifyPending=false
   uncertainEver=false
   outcome='kept_server'
   release()
   if(dialog?.open)dialog.close()
   else finish('kept_server')
  })
  keepServerBtn.hidden=true
  const verifyBtn=makeActionBtn('刷新核实状态|Refresh to verify|状態を更新して確認','outline',async()=>{
   if(released||saving||!opts.onVerify)return
   if(isOffline()){
    err.textContent=t('当前处于离线状态，暂无法连接服务器核实状态；当前裁剪已保留，恢复网络后请点击「刷新核实状态」。|You are currently offline and cannot verify server status yet. Your current crop is preserved; click Refresh to verify once back online.|現在オフラインのためサーバー状態を確認できません。現在のトリミングは保持されているため、接続回復後に「状態を更新して確認」を押してください。')
    announce(err.textContent)
    window.setTimeout(()=>{if(dialog?.open&&!saving&&!released&&!verifyBtn.disabled)verifyBtn.focus({preventScroll:true})},0)
    return
   }
   const seq=++reqSeq
   const ctrl=new AbortController()
   reqCtrl=ctrl;inflightKind='verify'
   setSaving(true);err.textContent=''
   announce(t('正在核实服务器状态…|Verifying server status…|サーバー状態を確認中…'))
   try{
    const res=await opts.onVerify(ctrl.signal)
    if(released||ctrl.signal.aborted||seq!==reqSeq||signal?.aborted)return
    inflightKind='';reqCtrl=null
    if(!res){
     verifyPending=false
     uncertainEver=false
     outcome='cancelled'
     release()
     if(dialog?.open)dialog.close()
     else finish('cancelled')
     return
    }
    verifyPending=false
    verifyVisible=true
    serverChanged=res.status==='changed'||Boolean(res.serverDiffersFromPage)
    err.textContent=''
    renderVerifyInfo(res)
    announce(res.summary)
    const focusTarget=res.status==='changed'?keepServerBtn:verifyBtn
    window.setTimeout(()=>{if(dialog?.open&&!saving&&!released&&!focusTarget.disabled&&!focusTarget.hidden)focusTarget.focus({preventScroll:true})},0)
   }catch(e){
    if(released||ctrl.signal.aborted||seq!==reqSeq||signal?.aborted)return
    err.textContent=message(e)+t('（状态仍未核实，当前裁剪已保留；恢复网络后请再次点击「刷新核实状态」。）| (Status is still unverified and your crop is preserved; click Refresh to verify again once back online.)|（状態はまだ未確認ですが、現在のトリミングは保持されています。接続回復後にもう一度「状態を更新して確認」を押してください。）')
    window.setTimeout(()=>{if(dialog?.open&&!saving&&!released&&!verifyBtn.disabled)verifyBtn.focus({preventScroll:true})},0)
   }finally{
    if(reqCtrl===ctrl){reqCtrl=null;inflightKind=''}
    if(seq===reqSeq)setSaving(false)
   }
  })
  verifyBtn.hidden=true
  const confirmBtn=makeActionBtn('确认并保存|Confirm and save|確定して保存','primary',async()=>{
   if(released||saving||verifyPending)return
   if(isOffline()){
    err.textContent=t('当前处于离线状态，尚未提交保存；当前裁剪与原图均已保留，恢复网络后可直接点击重试。|You are currently offline, so nothing was sent. Your current crop and existing image are preserved; retry once back online.|現在オフラインのため保存は送信されていません。現在のトリミングと元の画像は保持されているため、接続回復後に再試行してください。')
    announce(err.textContent)
    window.setTimeout(()=>{if(dialog?.open&&!saving&&!released&&!confirmBtn.disabled)confirmBtn.focus({preventScroll:true})},0)
    return
   }
   const seq=++reqSeq
   const ctrl=new AbortController()
   reqCtrl=ctrl
   setSaving(true);err.textContent=''
   announce(t('正在保存裁剪后的图片…|Saving cropped image…|トリミングした画像を保存中…'))
   let sent=false
   try{
    const {cropSide,sx,sy}=metrics()
    const out=h('canvas');out.width=outSize;out.height=outSize
    const outCtx=out.getContext('2d')
    if(!outCtx)throw Error(t('图片导出失败，请重试|Failed to export image. Retry.|画像の書き出しに失敗しました。再試行してください。'))
    outCtx.drawImage(bitmap,sx,sy,cropSide,cropSide,0,0,outSize,outSize)
    const blob=await new Promise<Blob>((res,rej)=>out.toBlob(b=>b?res(b):rej(Error(t('图片导出失败，请重试|Failed to export image. Retry.|画像の書き出しに失敗しました。再試行してください。'))),'image/png'))
    if(released||ctrl.signal.aborted||seq!==reqSeq||signal?.aborted)return
    if(blob.size>2097152)throw Error(t('图片大小不能超过 2 MB|Image must not exceed 2 MB.|画像サイズは 2 MB 以下にしてください。'))
    if(isOffline())throw Error(t('当前处于离线状态，尚未提交保存；当前裁剪与原图均已保留，恢复网络后可直接点击重试。|You are currently offline, so nothing was sent. Your current crop and existing image are preserved; retry once back online.|現在オフラインのため保存は送信されていません。現在のトリミングと元の画像は保持されているため、接続回復後に再試行してください。'))
    sent=true;inflightKind='confirm'
    await opts.onConfirm(blob,ctrl.signal)
    if(released||ctrl.signal.aborted||seq!==reqSeq||signal?.aborted)return
    inflightKind='';reqCtrl=null
    verifyPending=false;uncertainEver=false;serverChanged=false
    outcome='saved'
    release()
    if(dialog?.open)dialog.close()
    else finish('saved')
   }catch(e){
    if(released||ctrl.signal.aborted||seq!==reqSeq||signal?.aborted)return
    if(!sent){
     err.textContent=message(e)
    }else if(isUncertainResponse(e)){
     uncertainEver=true
     if(opts.onVerify){
      verifyPending=true
      verifyVisible=true
      err.textContent=t('未收到服务器完整响应，无法确认更改是否已生效。为避免重复提交，请先点击「刷新核实状态」查看服务端当前图像（当前裁剪已保留）。|Did not receive a complete server response, so it is uncertain whether the change took effect. To avoid duplicate submission, click Refresh to verify the current server image first (your current crop is preserved).|サーバーから完全な応答を受信できなかったため、変更が反映されたか確認できません。重複送信を防ぐため、先に「状態を更新して確認」でサーバー上の現在の画像を確認してください（現在のトリミングは保持されます）。')
     }else{
      err.textContent=t('未收到服务器完整响应，无法确认更改是否已生效。请先刷新页面确认当前图像后再决定是否重试。|Did not receive a complete server response, so it is uncertain whether the change took effect. Refresh the page to verify the current image before retrying.|サーバーから完全な応答を受信できなかったため、変更が反映されたか確認できません。ページを更新して現在の画像を確認してから再試行してください。')
     }
    }else if(serverChanged){
     err.textContent=message(e)+t('（本次提交未生效，当前裁剪已保留；服务端仍保持上方已同步的图像，可重试、采用服务端当前图像或取消。）| (This submission did not take effect and your crop is preserved; the server still keeps the synced image shown above. You can retry, use the current server image, or cancel.)|（今回の送信は反映されず、現在のトリミングは保持されています。サーバー上は上で確認した画像のままのため、再試行・サーバー画像の採用・キャンセルから選べます。）')
    }else{
     err.textContent=message(e)+t('（当前图像未变更，当前裁剪已保留，可直接重试或取消。）| (Current image was not changed and your crop is preserved; you can retry or cancel.)|（現在の画像は変更されておらず、トリミングも保持されています。再試行またはキャンセルできます。）')
    }
    window.setTimeout(()=>{if(dialog?.open&&!saving&&!released)(verifyPending&&verifyVisible?verifyBtn:confirmBtn).focus({preventScroll:true})},0)
   }finally{
    if(reqCtrl===ctrl){reqCtrl=null;inflightKind=''}
    if(seq===reqSeq)setSaving(false)
   }
  })
  function setSaving(busy:boolean){
   saving=busy
   dialog?.setAttribute('aria-busy',String(busy))
   cancelBtn.textContent=busy?cancelBusy:cancelIdle
   verifyBtn.hidden=!verifyVisible
   verifyBtn.disabled=busy
   keepServerBtn.hidden=!serverChanged
   keepServerBtn.disabled=busy
   confirmBtn.textContent=uncertainEver?confirmRetryLabel:confirmDefaultLabel
   confirmBtn.disabled=busy||verifyPending
   if(confirmBtn.disabled)confirmBtn.setAttribute('aria-disabled','true')
   else confirmBtn.removeAttribute('aria-disabled')
   if(serverChanged&&!verifyPending){
    keepServerBtn.className='primary'
    verifyBtn.className='outline'
    confirmBtn.className='outline'
   }else if(verifyPending||verifyVisible){
    keepServerBtn.className='outline'
    verifyBtn.className='primary'
    confirmBtn.className='outline'
   }else{
    keepServerBtn.className='outline'
    verifyBtn.className='outline'
    confirmBtn.className='primary'
   }
   slider.disabled=busy
   for(const b of editControls)b.disabled=busy
  }
  const actionsRow=h('div','row cropActions',cancelBtn,verifyBtn,keepServerBtn,confirmBtn)
  const controlsStack=h('div','cropControls stack',miniStrip,status,zoomBar,panBar,verifyBox,err,actionsRow)
  const cropBody=h('div','cropBody stack',frame,controlsStack)
  const dlg=modal(opts.title,helpNote,cropBody,srLive)
  dialog=dlg
  dlg.classList.add('cropDialog')
  dlg.dataset.customFocus='1'
  const onAbort=()=>{
   abortedBySignal=true
   stopInflight(false)
   verifyPending=false
   uncertainEver=false
   serverChanged=false
   outcome='cancelled'
   release()
   if(dlg.open)dlg.close()
   finish('cancelled')
  }
  signal?.addEventListener('abort',onAbort,{once:true})
  dlg.addEventListener('close',()=>{
   signal?.removeEventListener('abort',onAbort)
   if(!abortedBySignal&&outcome==='cancelled'){
    const wasInflight=!!inflightKind
    if(wasInflight){
     stopInflight(true)
     verifyPending=false
     uncertainEver=false
    }else if(serverChanged){
     outcome='closed_synced'
     verifyPending=false
     uncertainEver=false
     stopInflight(false)
    }else{
     abandonUnverified(true)
     stopInflight(false)
    }
   }else{
    verifyPending=false
    uncertainEver=false
    stopInflight(false)
   }
   finish(outcome)
  },{once:true})
  render()
  canvas.focus({preventScroll:true})
 })
}
export function attachImageCropPicker(opts:{
 trigger:HTMLButtonElement
 triggerKey?:string
 title:string
 circular?:boolean
 showSitePreviews?:boolean
 onConfirm:(blob:Blob,reqSignal:AbortSignal)=>Promise<void>
 onSaved?:(outcome:Exclude<CropOutcome,'cancelled'>)=>Promise<void>|void
 onVerify?:(reqSignal:AbortSignal)=>Promise<CropVerifyResult>
 signal?:AbortSignal
}){
 if(opts.triggerKey){
  opts.trigger.dataset.cropTrigger=opts.triggerKey
  if(pendingCropFocusKey===opts.triggerKey&&Date.now()-pendingCropFocusAt<5000){
   pendingCropFocusKey=''
   const tryRestoreFocus=(triesLeft:number)=>{
    if(opts.signal?.aborted||document.querySelector('dialog[open]'))return
    const active=document.activeElement
    if(active&&active!==document.body&&active.isConnected)return
    if(opts.trigger.isConnected){
     opts.trigger.focus({preventScroll:true})
     return
    }
    if(triesLeft>0)window.setTimeout(()=>tryRestoreFocus(triesLeft-1),triesLeft>4?0:30)
   }
   queueMicrotask(()=>tryRestoreFocus(6))
  }
 }
 const file=input('','file')
 file.accept='image/png,image/jpeg,image/webp'
 file.className='srOnly'
 file.tabIndex=-1
 file.setAttribute('aria-hidden','true')
 let busy=false,pickSeq=0
 file.onchange=async()=>{
  if(busy||opts.signal?.aborted)return
  const source=file.files?.[0]
  if(!source)return
  const myPick=++pickSeq
  busy=true
  opts.trigger.disabled=true
  let bitmap:ImageBitmap|null=null
  let outcome:CropOutcome='cancelled'
  try{
   if(!assetTypes.includes(source.type)||source.size>2097152)throw Error(t('请选择 2 MB 以内的 PNG、JPEG 或 WebP 图片|Choose a PNG, JPEG, or WebP image under 2 MB.|2 MB 以内の PNG・JPEG・WebP 画像を選択してください。'))
   bitmap=await createImageBitmap(source)
   if(opts.signal?.aborted||myPick!==pickSeq){bitmap.close();bitmap=null;return}
   if(bitmap.width<=0||bitmap.height<=0||bitmap.width>8000||bitmap.height>8000||bitmap.width*bitmap.height>24000000)throw Error(t('图片尺寸不能超过 8000×8000 像素|Image dimensions must not exceed 8000×8000 px.|画像サイズは 8000×8000 ピクセル以下にしてください。'))
   const picked=bitmap;bitmap=null
   outcome=await openSquareCropper(picked,{
    title:opts.title,
    circular:opts.circular,
    showSitePreviews:opts.showSitePreviews,
    onConfirm:opts.onConfirm,
    onVerify:opts.onVerify
   },opts.signal)
   if(opts.signal?.aborted||myPick!==pickSeq)return
   if(outcome!=='cancelled'&&opts.onSaved){
    if(opts.triggerKey){pendingCropFocusKey=opts.triggerKey;pendingCropFocusAt=Date.now()}
    await opts.onSaved(outcome)
   }
  }catch(e){
   if(bitmap){bitmap.close();bitmap=null}
   if(opts.triggerKey&&pendingCropFocusKey===opts.triggerKey)pendingCropFocusKey=''
   if(!opts.signal?.aborted)fail(e)
  }finally{
   busy=false
   opts.trigger.disabled=false
   file.value=''
   if(!opts.signal?.aborted&&!document.querySelector('dialog[open]')){
    if(opts.trigger.isConnected){
     if(opts.triggerKey&&pendingCropFocusKey===opts.triggerKey)pendingCropFocusKey=''
     opts.trigger.focus({preventScroll:true})
    }else if(outcome!=='cancelled'&&opts.triggerKey){
     const next=document.querySelector<HTMLElement>('[data-crop-trigger="'+opts.triggerKey+'"]')
     if(next){pendingCropFocusKey='';next.focus({preventScroll:true})}
    }
   }
  }
 }
 opts.trigger.addEventListener('click',()=>{if(!busy&&!opts.signal?.aborted)file.click()})
 return file
}
export function siteLogoCard(editable:boolean,signal?:AbortSignal){
 const isCustom=!!state.site.customLogo&&siteLogoSrc()!==defaultBrandLogo
 const src=siteLogoSrc()
 const currentImg=img(src,isCustom?'avatarLgImg customLogo':'avatarLgImg')
 currentImg.alt=t('当前站点标志|Current site logo|現在のサイトロゴ')
 const favSrc=isCustom?(safeAssetURL(state.site.faviconUrl,'/api/v1/site/logo')||src):defaultFavicon
 const previews=h('div','row brandPreviewRow',
  h('div','brandMiniItem',img(src,isCustom?'brandMiniImg customLogo':'brandMiniImg'),h('small','muted',t('顶栏|Top bar|ヘッダー'))),
  h('div','brandMiniItem',img(src,isCustom?'brandMiniImg lg customLogo':'brandMiniImg lg'),h('small','muted',t('登录页|Sign-in|ログイン'))),
  h('div','brandMiniItem',img(favSrc,'brandMiniImg sm'),h('small','muted',t('标签图标|Favicon|ファビコン')))
 )
 const info=div(
  h('strong','',t(isCustom?'当前使用自定义站点标志|Using custom site logo|カスタムサイトロゴを使用中':'当前使用默认品牌标志|Using default brand logo|既定のブランドロゴを使用中')),
  hint(editable?'仅超级管理员可更换站点标志。支持 PNG、JPEG、WebP（≤2 MB、≤8000×8000），服务端校验格式并重编码生成标志与图标；恢复默认后立即切回原始品牌文件。|Super admins only. Accepts PNG, JPEG, or WebP (≤2 MB, ≤8000×8000); server validates and re-encodes logo and icons. Restoring returns to original brand assets.|最高管理者のみ変更可能です。PNG・JPEG・WebP（2 MB / 8000×8000以下）をサーバー側で検証・再エンコードします。既定に戻すと元のブランド素材に復帰します。':'仅超级管理员可修改站点标志。|Only super admins can change the site logo.|サイトロゴの変更は最高管理者のみ可能です。')
 )
 const actions=h('div','row assetActions')
 let hiddenInput:HTMLInputElement|null=null
 let pendingServerSite:Data|null=null
 let logoBeforeSave={customLogo:Boolean(state.site.customLogo),logoUrl:state.site.customLogo?String(state.site.logoUrl||''):''}
 const applySiteSnapshot=(fresh:Data)=>{
  delete state.site.logoUrl
  delete state.site.faviconUrl
  delete state.site.touchIconUrl
  Object.assign(state.site,fresh)
  syncBrandIcons()
 }
 const syncSiteFromServer=async(reqSignal:AbortSignal)=>{
  const fresh=await api('/setup','GET',undefined,reqSignal)
  if(reqSignal.aborted||signal?.aborted)return
  if(!fresh||typeof fresh!=='object')throw new TypeError('invalid site status response')
  pendingServerSite=null
  applySiteSnapshot(fresh)
  logoBeforeSave={customLogo:Boolean(state.site.customLogo),logoUrl:state.site.customLogo?String(state.site.logoUrl||''):''}
  state.refresh()
 }
 const verifyLogoSave=async(reqSignal:AbortSignal):Promise<CropVerifyResult>=>{
  const fresh=await api('/setup','GET',undefined,reqSignal)
  if(reqSignal.aborted||signal?.aborted)return
  if(!fresh||typeof fresh!=='object')throw new TypeError('invalid site status response')
  const freshCustom=Boolean(fresh.customLogo)
  const freshRawUrl=freshCustom?String(fresh.logoUrl||''):''
  const freshSafeUrl=freshCustom?safeAssetURL(fresh.logoUrl,'/api/v1/site/logo'):''
  const sameAsBefore=freshCustom===logoBeforeSave.customLogo&&freshRawUrl===logoBeforeSave.logoUrl
  const pageCustom=Boolean(state.site.customLogo)
  const pageRawUrl=pageCustom?String(state.site.logoUrl||''):''
  const serverDiffersFromPage=freshCustom!==pageCustom||freshRawUrl!==pageRawUrl
  pendingServerSite=fresh
  const fallbackPreview=img(defaultBrandLogo,'avatarLgImg')
  fallbackPreview.alt=t('默认品牌标志|Default brand logo|既定のブランドロゴ')
  const previewAlt=t('服务端当前站点标志|Current site logo on server|サーバー上の現在のサイトロゴ')
  if(sameAsBefore){
   return {
    status:'unchanged',
    serverDiffersFromPage,
    hasImage:freshCustom&&!!freshSafeUrl,
    previewUrl:freshSafeUrl||undefined,
    fallbackPreview,
    previewAlt,
    summary:t('截至本次核实，服务端仍显示先前站点标志；但若上次提交仍在服务端处理中，稍后仍可能生效。当前裁剪已保留：建议稍等片刻再次点击「刷新核实状态」，或确认需要后点击「使用当前裁剪重新保存」。|As of this check, the server still shows the previous site logo, though an in-flight upload may still finish shortly. Your current crop is preserved: wait a moment and click Refresh to verify again, or click Save current crop again to retry.|この確認時点ではサーバー上は元のサイトロゴのままですが、先の送信がサーバー側で処理中の場合は後から反映されることがあります。現在のトリミングは保持されているため、少し待ってから再度「状態を更新して確認」するか、必要に応じて「現在のトリミングで再保存」を押してください。')
   }
  }
  if(freshCustom&&freshSafeUrl){
   return {
    status:'changed',
    serverDiffersFromPage:true,
    hasImage:true,
    previewUrl:freshSafeUrl,
    fallbackPreview,
    previewAlt,
    summary:t('服务端当前站点标志已变更，但现有接口无法确切区分是否来自本次提交（也可能是其他管理员刚做的修改）。当前裁剪已保留：请核对服务端预览，若已符合预期可点击「采用服务端当前图像」（不重复提交）；若需使用当前裁剪覆盖，请点击「使用当前裁剪重新保存」。|The site logo on the server has changed, but existing server fields cannot prove whether it came from this submission or from another administrator. Your current crop is preserved: inspect the server preview, click Use current server image to keep it without re-submitting, or click Save current crop again to overwrite.|サーバー上のサイトロゴが変更されていますが、現在のAPI項目だけでは今回の送信による変更か、他の管理者による更新かを特定できません。現在のトリミングは保持されています。サーバープレビューを確認し、問題なければ「サーバーの現在の画像を使う」（再送信なし）、現在のトリミングで上書きする場合は「現在のトリミングで再保存」を選んでください。')
   }
  }
  return {
   status:'changed',
   serverDiffersFromPage:true,
   hasImage:false,
   fallbackPreview,
   previewAlt:t('默认品牌标志|Default brand logo|既定のブランドロゴ'),
   summary:t('截至本次核实，服务端已恢复为默认品牌标志（可能由其他管理员恢复；若先前提交仍在处理中，稍后仍可能生效）。当前裁剪已保留：您可再次点击「刷新核实状态」、点击「使用当前裁剪重新保存」，或点击「采用服务端当前图像」关闭。|As of this check, the server shows the default brand logo (another administrator may have restored it, or an earlier upload may still be finishing). Your current crop is preserved: you can Refresh to verify again, Save current crop again, or Use current server image to close.|この確認時点ではサーバー上は既定のブランドロゴに戻っています（他の管理者による復元、または先の送信が処理中の可能性があります）。現在のトリミングは保持されているため、再度「状態を更新して確認」、「現在のトリミングで再保存」、または「サーバーの現在の画像を使う」を選択できます。')
  }
 }
 if(editable){
  const uploadBtn=h('button','primary',t(isCustom?'更换站点标志|Change site logo|サイトロゴを変更':'上传站点标志|Upload site logo|サイトロゴをアップロード'))
  uploadBtn.type='button'
  hiddenInput=attachImageCropPicker({
   trigger:uploadBtn,
   triggerKey:'site-logo',
   title:'裁剪站点标志|Crop site logo|サイトロゴをトリミング',
   circular:true,
   showSitePreviews:true,
   signal,
   onConfirm:async(blob,reqSignal)=>{
    const baseSite=pendingServerSite||state.site
    logoBeforeSave={customLogo:Boolean(baseSite.customLogo),logoUrl:baseSite.customLogo?String(baseSite.logoUrl||''):''}
    const body=new FormData()
    body.append('file',blob,'logo.png')
    const r=await response('/admin/site/logo','PUT',body,{},reqSignal)
    const updated=await r.json()
    if(reqSignal.aborted||signal?.aborted)return
    if(!updated||typeof updated!=='object'||updated.customLogo!==true||typeof updated.logoUrl!=='string'||!updated.logoUrl){
     throw new TypeError('invalid site logo response')
    }
    pendingServerSite=null
    Object.assign(state.site,updated)
    logoBeforeSave={customLogo:true,logoUrl:String(updated.logoUrl)}
    syncBrandIcons()
   },
   onSaved:outcome=>{
    if((outcome==='kept_server'||outcome==='closed_synced')&&pendingServerSite){
     applySiteSnapshot(pendingServerSite)
     pendingServerSite=null
    }
    state.refresh()
    if(outcome==='kept_server')toast(t('已同步并保留服务端当前站点标志（未重复提交）。|Synced and kept the current site logo on the server (nothing was re-submitted).|サーバー上の現在のサイトロゴを同期して保持しました（再送信していません）。'))
    else if(outcome==='closed_synced')toast(t('已关闭裁剪弹窗，并同步显示服务端当前站点标志（未再次提交）。|Closed the crop dialog and synced the current site logo from the server (nothing was re-submitted).|トリミングを閉じ、サーバー上の現在のサイトロゴを同期しました（再送信していません）。'))
    else toast(t('站点标志已保存|Site logo saved|サイトロゴを保存しました'))
   },
   onVerify:verifyLogoSave
  })
  actions.append(uploadBtn)
  if(isCustom){
   actions.append(btn('恢复默认品牌|Restore default brand|既定ブランドに戻す',()=>confirmAssetAction({
    label:'恢复默认品牌|Restore default brand|既定ブランドに戻す',
    details:t('恢复后将删除当前自定义标志并立即切回默认品牌图标。|This removes the custom logo and restores the original default brand immediately.|カスタムロゴを削除し、既定のブランドアイコンに戻します。'),
    confirmCls:'danger',
    signal,
    action:async reqSignal=>{
     await api('/admin/site/logo','DELETE',undefined,reqSignal)
     if(reqSignal.aborted||signal?.aborted)return
     state.site.customLogo=false
     delete state.site.logoUrl
     delete state.site.faviconUrl
     delete state.site.touchIconUrl
     syncBrandIcons()
    },
    onDone:refresh,
    onVerify:syncSiteFromServer
   }),'outline'))
  }
 }
 return card(title('站点标志|Site logo|サイトロゴ'),row(currentImg,info),previews,editable&&actions,hiddenInput)
}
