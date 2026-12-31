// SPDX-License-Identifier: AGPL-3.0-only
import {api,type Data} from './api'
import {
 h,div,row,card,btn,input,select,field,title,hint,t,lang,state,toast,load,modal,ask,isUncertainResponse,
 message,date,pages,labels,done,normalizeLangCode,registerUnsavedGuard,syncUnsavedBeforeUnload,
 confirmLeaveIfUnsaved,lazyChunk,type PageLang
} from './ui'

export function publishing(root:()=>boolean,signal?:AbortSignal){
 const box=div(),nav=h('div','row legalLangBar')
 const langs:PageLang[]=['zh','en','ja']
 const langLabels:Record<PageLang,string>={zh:'简体中文',en:'English',ja:'日本語'}
 let activeSlug='about'
 let pageDirty=false
 const setPageDirty=(next:boolean)=>{
  pageDirty=next
  syncUnsavedBeforeUnload()
 }
 registerUnsavedGuard(()=>pageDirty,signal)
 const navBtns:Record<string,HTMLButtonElement>={}
 let showSeq=0
 let showCtrl:AbortController|null=null
 signal?.addEventListener('abort',()=>{showSeq++;showCtrl?.abort();showCtrl=null;setPageDirty(false)},{once:true})
 const show=(slug:string,focusKey?:string)=>{
  if(signal?.aborted)return
  const seq=++showSeq
  showCtrl?.abort()
  const reqCtrl=new AbortController()
  showCtrl=reqCtrl
  const reqSignal=reqCtrl.signal
  activeSlug=slug
  setPageDirty(false)
  for(const k of Object.keys(navBtns)){
   navBtns[k].className=k===slug?'primary':'outline'
   navBtns[k].setAttribute('aria-pressed',String(k===slug))
  }
  void load(box,async()=>{
   const path='/admin/pages/'+slug
   const [{openPageVersionModal,renderPublicSitePage},data]=await Promise.all([lazyChunk(()=>import('./pages')),api(path,'GET',undefined,reqSignal) as Promise<Data>])
   if(reqSignal.aborted||signal?.aborted||seq!==showSeq)return []
   const canEdit=root()
   const pubTitles=(data.titles&&typeof data.titles==='object'?data.titles:{}) as Data
   const pubBodies=(data.bodies&&typeof data.bodies==='object'?data.bodies:{}) as Data
   const srvDraft=(data.draft&&typeof data.draft==='object'?data.draft:null) as Data|null
   const draftTitles=(srvDraft?.titles&&typeof srvDraft.titles==='object'?srvDraft.titles:pubTitles) as Data
   const draftBodies=(srvDraft?.bodies&&typeof srvDraft.bodies==='object'?srvDraft.bodies:pubBodies) as Data
   const baseTitles:Record<PageLang,string>={zh:String(draftTitles.zh||''),en:String(draftTitles.en||''),ja:String(draftTitles.ja||'')}
   const baseBodies:Record<PageLang,string>={zh:String(draftBodies.zh||''),en:String(draftBodies.en||''),ja:String(draftBodies.ja||'')}
   const editTitles:Record<PageLang,string>={...baseTitles}
   const editBodies:Record<PageLang,string>={...baseBodies}
   let editLang:PageLang=normalizeLangCode(lang())
   let previewLang:PageLang=editLang

   const supportsSchedule=data.supportsSchedule===true
   const scheduled=(canEdit&&data.scheduled&&typeof data.scheduled==='object'?data.scheduled:null) as Data|null
   const upcoming=(data.upcoming&&typeof data.upcoming==='object'?data.upcoming:null) as Data|null
   const histItems:Data[]=Array.isArray(data.history)?data.history:[]
   const builtinUpdate=(canEdit&&data.builtinUpdate&&typeof data.builtinUpdate==='object'&&data.builtinUpdate.available===true?data.builtinUpdate:null) as Data|null
   let adoptBuiltinRev=''
   let editRev=0
   let mutating=false
   let hasScheduled=Boolean(scheduled)
   const computePageDirty=()=>Boolean(adoptBuiltinRev)||langs.some(l=>editTitles[l]!==baseTitles[l]||editBodies[l]!==baseBodies[l])
   const syncPageDirty=()=>{
    if(reqSignal.aborted||signal?.aborted||seq!==showSeq)return
    setPageDirty(computePageDirty())
   }
   let saveDraftBtn:HTMLButtonElement|null=null
   let discardDraftBtn:HTMLButtonElement|null=null
   let publishBtn:HTMLButtonElement|null=null
   let cancelSchedBtn:HTMLButtonElement|null=null
   let keepBtn:HTMLButtonElement|null=null
   const setMutating=(busy:boolean)=>{
    mutating=busy
    if(saveDraftBtn)saveDraftBtn.disabled=busy
    if(discardDraftBtn)discardDraftBtn.disabled=busy
    if(publishBtn)publishBtn.disabled=busy||hasScheduled
    if(cancelSchedBtn)cancelSchedBtn.disabled=busy
    if(keepBtn)keepBtn.disabled=busy
    if(!busy&&hasScheduled){
     queueMicrotask(()=>{
      if(publishBtn&&hasScheduled&&!reqSignal.aborted&&!signal?.aborted&&seq===showSeq)publishBtn.disabled=true
     })
    }
   }

   const statusRow=row(
    data.published
     ?h('span','stateTag poolTag',`✓ ${t('已发布|Published|公開中')} v${Number(data.version||1)}`)
     :h('span','stateTag warn poolTag',t('尚未发布（公开页显示默认说明）|Unpublished (public shows defaults)|未公開（既定案内を表示中）')),
    srvDraft?h('span','stateTag warn poolTag',t('存在未发布草稿（对外不可见）|Unpublished draft saved (hidden from public)|未公開下書きあり（非公開）')):null,
    upcoming?.effectiveAt?h('span','stateTag warn poolTag',t('已安排定时生效|Scheduled|発効予約中')+' v'+Number(upcoming.version||0)+' · '+date(String(upcoming.effectiveAt))):null,
    data.published&&(data.effectiveAt||data.updatedAt)
     ?hint((supportsSchedule?t('当前生效|Effective|発効日時'):t('最近发布|Last published|最終公開'))+' · '+date(String(data.effectiveAt||data.updatedAt)))
     :null
   )

   const historyBox=supportsSchedule?card(
    title('已发布历史版本（只读不可修改）|Published version history (immutable)|公開済み履歴（変更不可）'),
    histItems.length
     ?h('div','stack legalHistoryList',...histItems.map(item=>{
      const v=Number(item.version||0)
      const eff=item.effectiveAt?date(String(item.effectiveAt)):''
      const by=item.publishedByName?` · ${String(item.publishedByName)}`:''
      const viewBtn=btn('查看版本|View version|表示',()=>openPageVersionModal(slug,v,previewLang,viewBtn,reqSignal),'outline')
      viewBtn.setAttribute('aria-label',`${t('查看版本|View version|表示')}：v${v}`)
      return h('div','row legalHistoryItem',
       h('strong','',`v${v}`),
       item.isCurrent?h('span','stateTag',t('当前生效|Current|現行')):'',
       h('small','muted wrap',`${eff}${by}`),
       viewBtn
      )
     }))
     :hint('尚无已发布历史版本（草稿与未到生效时间的计划版本不会出现在公开历史中）。|No published history yet (drafts and future scheduled versions are excluded from public history).|公開済みの履歴はまだありません（下書きや発効前の版は公開履歴に出ません）。')
   ):null

   let scheduledCard:HTMLElement|null=null
   const scheduledHint=scheduled?hint('存在待生效计划版本期间，可继续保存私有草稿；如需立即发布或更改定时版本，请先取消上方定时生效。|You may still edit private drafts while a release is scheduled; cancel the pending schedule above before publishing or rescheduling.|予約版がある間も下書き保存は可能です。即時公開や変更を行うには上の予約を取り消してください。'):null
   if(scheduled){
    cancelSchedBtn=btn('取消定时生效|Cancel scheduled release|予約を取り消す',()=>{
     if(mutating||reqSignal.aborted||signal?.aborted||seq!==showSeq)return
     ask('取消定时生效|Cancel scheduled release|予約を取り消す',t('取消后该计划版本将作废且不会生效，当前已发布版本保持不变。|Cancelling voids this scheduled release; the currently live version remains unchanged.|取り消すとこの予約版は発効せず、現行の公開版が維持されます。'),async()=>{
      if(mutating||reqSignal.aborted||signal?.aborted||seq!==showSeq)return
      setMutating(true)
      try{
       await api(path+'/schedule','DELETE',undefined,reqSignal)
       if(reqSignal.aborted||signal?.aborted||seq!==showSeq)return
       hasScheduled=false
       if(computePageDirty()){
        scheduledCard?.remove()
        scheduledCard=null
        scheduledHint?.remove()
        cancelSchedBtn=null
        toast(t('已取消定时生效（当前未保存编辑已保留）|Scheduled release cancelled (unsaved edits preserved)|発効予約を取り消しました（未保存の編集は保持されています）'))
        queueMicrotask(()=>{
         if(!reqSignal.aborted&&!signal?.aborted&&seq===showSeq&&!document.querySelector('dialog[open]')&&publishBtn?.isConnected&&!publishBtn.disabled&&(!document.activeElement||document.activeElement===document.body||!document.activeElement.isConnected)){
          publishBtn.focus({preventScroll:true})
         }
        })
        return
       }
       toast(t('已取消定时生效|Scheduled release cancelled|発効予約を取り消しました'))
       show(activeSlug,'publish')
      }catch(e){
       if(reqSignal.aborted||signal?.aborted||seq!==showSeq||(e instanceof DOMException&&e.name==='AbortError'))return
       throw e
      }finally{
       setMutating(false)
      }
     })
    },'danger')
    scheduledCard=card(
     row(
      h('strong','',t('已安排定时生效版本（到期前对外仅提示生效时间，不泄露正文）|Scheduled version (public shows effective time only, never unreleased text)|発効予約中の版（発効前は日時のみ案内し本文は非公開）')),
      h('span','stateTag warn',`v${Number(scheduled.version||0)} · ${date(String(scheduled.effectiveAt||''))}`)
     ),
     hint(scheduled.notifyAll
      ?t('到期自动切换时将向全部用户发送站内通知（不强制重新同意，也不锁定账号）。|Will send an in-app notification to all users upon activation (no forced re-consent or account lock).|発効時に全ユーザーへサイト内通知を送信します（強制再同意やアカウント停止は行いません）。')
      :t('到期自动切换时不发送全员站内通知。|Will activate without sending an all-user notification.|発効時に全ユーザー通知は送信しません。')),
     row(
      btn('预览定时版本|Preview scheduled version|予約版をプレビュー',()=>{
       const schedModalBody=div()
       let sLang:PageLang=previewLang
       const sBtns:Record<PageLang,HTMLButtonElement>={
        zh:btn('简体中文',()=>{sLang='zh';renderSched()},'outline'),
        en:btn('English',()=>{sLang='en';renderSched()},'outline'),
        ja:btn('日本語',()=>{sLang='ja';renderSched()},'outline')
       }
       const renderSched=()=>{
        for(const l of langs){sBtns[l].className=sLang===l?'primary':'outline';sBtns[l].setAttribute('aria-pressed',String(sLang===l))}
        schedModalBody.replaceChildren(renderPublicSitePage(slug,{...data,published:true,version:scheduled.version,effectiveAt:scheduled.effectiveAt,titles:scheduled.titles||{},bodies:scheduled.bodies||{},legacyTitle:scheduled.title||'',legacyBody:scheduled.body||''},sLang,{isPreview:true}).el)
       }
       const d=modal(`${t(pages[slug])} · ${t('定时版本预览|Scheduled preview|予約版プレビュー')} v${Number(scheduled.version||0)}`,h('div','row legalLangBar',sBtns.zh,sBtns.en,sBtns.ja),schedModalBody)
       d.classList.add('legalModal')
       renderSched()
      },'outline'),
      cancelSchedBtn
     )
    )
   }

   const legacyBox=(data.legacyBody||data.legacyTitle)&&!Object.keys(pubBodies).length&&!Object.keys(pubTitles).length?card(
    title('已保留的单语言历史正文|Preserved legacy single-language text|保持中の単一言語履歴本文'),
    hint('以下为升级前已发布的单语言内容，未自动改写或猜测语言；保存草稿不会覆盖公开页，只有发布后才会更新。|Legacy single-language content published before trilingual support. Preserved verbatim; drafts never affect live pages until published.|多言語対応前に公開された原文をそのまま保持しています。下書きは公開ページに影響せず、公開時のみ更新されます。'),
    data.legacyTitle&&h('strong','wrap',String(data.legacyTitle)),
    data.legacyBody&&h('pre','wrap',String(data.legacyBody)),
    canEdit&&btn('将历史原文复制到当前编辑语言|Copy legacy text into current editing language|現在の編集言語へ原文を複製',()=>{
     if(data.legacyTitle)editTitles[editLang]=String(data.legacyTitle)
     if(data.legacyBody)editBodies[editLang]=String(data.legacyBody)
     editRev++
     syncPageDirty()
     syncEditorInputs();renderPreview()
    },'outline')
   ):null

   const previewHost=div(),ignoredHint=hint(''),missingHint=hint('')
   const previewBtns:Record<PageLang,HTMLButtonElement>={
    zh:btn('简体中文',()=>{previewLang='zh';renderPreview()},'outline'),
    en:btn('English',()=>{previewLang='en';renderPreview()},'outline'),
    ja:btn('日本語',()=>{previewLang='ja';renderPreview()},'outline')
   }
   const renderPreview=()=>{
    for(const l of langs){
     previewBtns[l].className=previewLang===l?'primary':'outline'
     previewBtns[l].setAttribute('aria-pressed',String(previewLang===l))
    }
    const missing=langs.filter(l=>!editBodies[l].trim())
    missingHint.textContent=slug==='about'
     ?(missing.length
      ?t('关于页未填写自定义正文的语言将显示对应语言的内置关于文案（不以其他语言代替）；可使用 {site} 与 {contact} 纯文字占位，请勿写入下载项目或源代码链接，下方固定软件信息区由程序固定展示、不会被正文覆盖：|Languages without custom About text use the built-in About copy for that language (never substituted with another language). Plain-text {site} and {contact} placeholders are supported; do not add project/source download links (the fixed software info section cannot be overwritten): |本文未入力の言語は該当言語の組み込み概要文を使用します（他言語での代替はしません）。{site}・{contact} が使え、プロジェクト配布・ソース誘導は記載しないでください（固定ソフトウェア情報は上書き不可）：')+missing.map(l=>langLabels[l]).join(' / ')
      :t('三种语言均已填写关于正文（固定软件信息区与唯一 GitHub 项目链接仍由程序固定提供，不会被正文覆盖）。|All three languages have About text (fixed software info and the single GitHub project link remain enforced by the app).|3言語すべての概要本文が入力されています（固定ソフトウェア情報と公式 GitHub リンクは上書きされません）。'))
     :(missing.length
      ?t('当前未填写正文的语言将按回退顺序显示已有语言原文并标注提示：|Languages without custom text will fall back with a notice: |本文未入力の言語はフォールバック表示（言語注記付き）になります：')+missing.map(l=>langLabels[l]).join(' / ')
      :t('三种语言均已填写正文。|All three languages have text.|3言語すべての本文が入力されています。'))
    const hasDraftText=langs.some(l=>editTitles[l].trim()||editBodies[l].trim())
    const previewData:Data={
     ...data,
     published:hasDraftText||data.published===true,
     titles:hasDraftText?{...editTitles}:pubTitles,
     bodies:hasDraftText?{...editBodies}:pubBodies,
     ...(adoptBuiltinRev&&builtinUpdate?.currentBodies?{builtinBodies:builtinUpdate.currentBodies}:{})
    }
    const out=renderPublicSitePage(slug,previewData,previewLang,{isPreview:true})
    previewHost.replaceChildren(out.el)
    ignoredHint.textContent=out.ignoredCount>0
     ?t(`预览已按安全规则忽略 ${out.ignoredCount} 处原始 HTML、图片或不允许的链接。|Preview ignored ${out.ignoredCount} unsafe HTML, image, or disallowed link item(s).|安全規則により ${out.ignoredCount} 件の生HTML・画像・非許可リンクを除外しました。`)
     :''
   }

   if(!canEdit){
    renderPreview()
    return [statusRow,hint('仅超级管理员可编辑、保存草稿、安排定时生效或发布站点页面；以下为只读预览。|Only super admins can edit, draft, schedule, or publish site pages; read-only preview below.|サイトページの編集・下書き・発効予約・公開は最高管理者のみ可能です（読み取り専用プレビュー）。'),legacyBox,card(row(h('strong','',t('页面预览|Page preview|ページプレビュー')),previewBtns.zh,previewBtns.en,previewBtns.ja),previewHost),historyBox]
   }

   const titleInput=input('pageTitle','text')
   titleInput.dataset.pubFocus='title'
   const bodyInput=h('textarea')
   bodyInput.name='pageBody';bodyInput.rows=12
   const editBtns:Record<PageLang,HTMLButtonElement>={
    zh:btn('简体中文',()=>{editLang='zh';previewLang='zh';syncEditorInputs();renderPreview()},'outline'),
    en:btn('English',()=>{editLang='en';previewLang='en';syncEditorInputs();renderPreview()},'outline'),
    ja:btn('日本語',()=>{editLang='ja';previewLang='ja';syncEditorInputs();renderPreview()},'outline')
   }
   const syncEditorInputs=()=>{
    for(const l of langs){
     editBtns[l].className=editLang===l?'primary':'outline'
     editBtns[l].setAttribute('aria-pressed',String(editLang===l))
    }
    titleInput.value=editTitles[editLang]
    titleInput.placeholder=t(pages[slug])+' ('+langLabels[editLang]+')'
    bodyInput.value=editBodies[editLang]
   }
   const onTitleDraft=()=>{titleInput.removeAttribute('aria-invalid');editTitles[editLang]=titleInput.value;editRev++;syncPageDirty();renderPreview()}
   const onBodyDraft=()=>{bodyInput.removeAttribute('aria-invalid');editBodies[editLang]=bodyInput.value;editRev++;syncPageDirty();renderPreview()}
   titleInput.oninput=onTitleDraft
   titleInput.addEventListener('compositionend',onTitleDraft)
   bodyInput.oninput=onBodyDraft
   bodyInput.addEventListener('compositionend',onBodyDraft)

   const notifyCb=input('notify','checkbox',false)
   const publishModeSel=supportsSchedule?select('publishMode',{
    now:'立即发布生效|Publish immediately|今すぐ公開して発効',
    schedule:'安排定时生效（未来时间）|Schedule future effective time|将来の日時に発効予約'
   },'now'):null
   const effInput=supportsSchedule?input('effectiveAt','datetime-local',''):null
   if(effInput)effInput.oninput=()=>effInput.removeAttribute('aria-invalid')
   const effWrap=supportsSchedule&&effInput?field('定时生效时间（按本地时区选择，提交自动转 UTC，不预填日期）|Scheduled effective time (local time, converted to UTC; no prefilled date)|予約発効日時（ローカル時刻で指定・UTC自動変換・既定値なし）',effInput):null
   const syncTimingUI=()=>{
    if(!publishModeSel||!effWrap)return
    effWrap.hidden=publishModeSel.value!=='schedule'
    if(effWrap.hidden)effInput?.removeAttribute('aria-invalid')
    if(publishBtn)publishBtn.textContent=t(publishModeSel.value==='schedule'?'安排定时生效|Schedule release|発効を予約する':'发布|Publish|公開する')
   }
   const errBox=h('div','error formErrorTop');errBox.role='alert';errBox.hidden=true
   const showPubErr=(msg:string,badEl?:HTMLElement|null)=>{
    titleInput.removeAttribute('aria-invalid')
    bodyInput.removeAttribute('aria-invalid')
    effInput?.removeAttribute('aria-invalid')
    errBox.textContent=msg
    errBox.hidden=!msg
    if(msg)errBox.scrollIntoView({block:'nearest'})
    if(badEl&&badEl.isConnected){badEl.setAttribute('aria-invalid','true');badEl.focus({preventScroll:true})}
   }
   const collectPayload=():Data=>{
    const titlesOut:Data={},bodiesOut:Data={}
    for(const l of langs){
     if(editTitles[l].trim())titlesOut[l]=editTitles[l].trim()
     if(editBodies[l].trim())bodiesOut[l]=editBodies[l]
    }
    return {titles:titlesOut,bodies:bodiesOut}
   }
   const validatePageDraft=():boolean=>{
    for(const l of langs){
     const ttl=editTitles[l].trim()
     if(Array.from(ttl).length>120){
      if(editLang!==l){editLang=l;previewLang=l;syncEditorInputs();renderPreview()}
      showPubErr(`${langLabels[l]}：${t('页面标题不能超过 120 个字符。|Page title cannot exceed 120 characters.|タイトルは 120 文字以内で入力してください。')}`,titleInput)
      return false
     }
     const body=editBodies[l]
     if(body.trim()&&Array.from(body).length>5000){
      if(editLang!==l){editLang=l;previewLang=l;syncEditorInputs();renderPreview()}
      showPubErr(`${langLabels[l]}：${t('页面正文不能超过 5000 个字符。|Page body cannot exceed 5000 characters.|本文は 5000 文字以内で入力してください。')}`,bodyInput)
      return false
     }
    }
    return true
   }
   saveDraftBtn=btn('保存草稿（不公开）|Save draft (private)|下書き保存（非公開）',async()=>{
    if(mutating||reqSignal.aborted||signal?.aborted||seq!==showSeq)return
    showPubErr('')
    if(!validatePageDraft())return
    const sentRev=editRev
    const sentTitles:Record<PageLang,string>={...editTitles}
    const sentBodies:Record<PageLang,string>={...editBodies}
    setMutating(true)
    try{
     await api(path,'PATCH',collectPayload(),reqSignal)
     if(reqSignal.aborted||signal?.aborted||seq!==showSeq)return
     for(const l of langs){baseTitles[l]=sentTitles[l];baseBodies[l]=sentBodies[l]}
     if(computePageDirty()){
      syncPageDirty()
      toast(t('草稿已保存；保存期间的新改动或待审载入已保留为未保存内容（未被覆盖）。|Draft saved; newer edits or pending review changes made during save remain unsaved.|下書きを保存しました。保存中の追加編集や確認待ち内容は未保存として保持されています。'))
      return
     }
     setPageDirty(false)
     toast(t('草稿已保存（公开页面未变更）|Draft saved (public page unchanged)|下書きを保存しました（公開ページは未変更）'))
     show(activeSlug,'save-draft')
    }catch(e){
     if(reqSignal.aborted||signal?.aborted||seq!==showSeq||(e instanceof DOMException&&e.name==='AbortError'))return
     const extra=isUncertainResponse(e)?t('（当前未保存输入已保留且未自动重发；恢复网络后可先核实或再次点击保存草稿。）| (Unsaved input is preserved and nothing was re-sent automatically; verify or retry Save draft once back online.)|（未保存の入力は保持され自動再送は行っていません。接続回復後に確認するか再度下書き保存してください。）'):''
     showPubErr(message(e)+extra)
    }finally{
     setMutating(false)
    }
   },'outline')
   saveDraftBtn.dataset.pubFocus='save-draft'
   discardDraftBtn=srvDraft?btn('丢弃草稿|Discard draft|下書きを破棄',()=>{
    if(mutating||reqSignal.aborted||signal?.aborted||seq!==showSeq)return
    ask('丢弃草稿|Discard draft|下書きを破棄',t('仅删除未发布草稿，不影响当前已公开页面或已安排的定时版本。|Deletes the unpublished draft only; live and scheduled versions stay unchanged.|未公開の下書きのみ削除し、公開中・予約済みの版は変更しません。'),async()=>{
     if(mutating||reqSignal.aborted||signal?.aborted||seq!==showSeq)return
     const sentRev=editRev
     setMutating(true)
     try{
      await api(path+'/draft','DELETE',undefined,reqSignal)
      if(reqSignal.aborted||signal?.aborted||seq!==showSeq)return
      if(editRev!==sentRev){
       for(const l of langs){
        baseTitles[l]=String(pubTitles[l]||'')
        baseBodies[l]=String(pubBodies[l]||'')
       }
       if(computePageDirty()){
        discardDraftBtn?.remove()
        discardDraftBtn=null
        syncPageDirty()
        toast(t('已删除服务端草稿；操作期间的新输入已保留为未保存内容。|Server draft deleted; newer edits made during deletion remain unsaved.|サーバー上の下書きを削除しました。操作中の追加編集は未保存として保持されています。'))
        queueMicrotask(()=>{
         if(!reqSignal.aborted&&!signal?.aborted&&seq===showSeq&&!document.querySelector('dialog[open]')&&saveDraftBtn?.isConnected&&!saveDraftBtn.disabled&&(!document.activeElement||document.activeElement===document.body||!document.activeElement.isConnected)){
          saveDraftBtn.focus({preventScroll:true})
         }
        })
        return
       }
      }
      adoptBuiltinRev=''
      setPageDirty(false)
      toast(t(done))
      show(activeSlug,'save-draft')
     }catch(e){
      if(reqSignal.aborted||signal?.aborted||seq!==showSeq||(e instanceof DOMException&&e.name==='AbortError'))return
      throw e
     }finally{
      setMutating(false)
     }
    })
   },'outline'):null
   publishBtn=btn('发布|Publish|公開する',async()=>{
    if(mutating||reqSignal.aborted||signal?.aborted||seq!==showSeq)return
    showPubErr('')
    if(hasScheduled){
     showPubErr(t('当前已有待生效的计划版本，请先在上方取消定时生效后再发布或重新安排。|A scheduled version is already pending; cancel it above before publishing or rescheduling.|発効予定の版がすでにあります。上で取り消してから公開または再予約してください。'))
     return
    }
    if(!validatePageDraft())return
    const payload=collectPayload()
    if(!Object.keys(payload.titles).length){
     showPubErr(t('请至少为一种语言填写页面标题。|Enter a page title in at least one language.|少なくとも1つの言語でタイトルを入力してください。'),titleInput)
     return
    }
    let effectiveAt=''
    const isSchedule=Boolean(supportsSchedule&&publishModeSel?.value==='schedule')
    if(isSchedule){
     const raw=effInput?.value.trim()||''
     if(!raw){
      showPubErr(t('请选择晚于当前时间的定时生效日期与时间。|Choose a future effective date and time.|現在時刻より後の発効日時を選択してください。'),effInput)
      return
     }
     const parsed=new Date(raw)
     if(Number.isNaN(parsed.getTime())||parsed.getTime()<=Date.now()){
      showPubErr(t('定时生效时间必须晚于当前时间（如需立即生效请切换为「立即发布生效」）。|Scheduled time must be in the future (switch to Publish immediately for now).|予約発効日時は現在時刻より後を指定してください（即時公開は「今すぐ公開」を選択）。'),effInput)
      return
     }
     effectiveAt=parsed.toISOString()
    }
    const sentRev=editRev
    const sentAdoptRev=adoptBuiltinRev
    const sentTitles:Record<PageLang,string>={...editTitles}
    const sentBodies:Record<PageLang,string>={...editBodies}
    setMutating(true)
    try{
     const res=await api(path,'PUT',{...payload,version:Number(data.version||0),notify:notifyCb.checked,...(sentAdoptRev?{adoptBuiltinRevision:sentAdoptRev}:{}),...(effectiveAt?{effectiveAt}:{})},reqSignal)
     if(reqSignal.aborted||signal?.aborted||seq!==showSeq)return
     if(!effectiveAt&&notifyCb.checked&&state.user?.id)window.dispatchEvent(new CustomEvent('notificationschanged',{detail:{uid:state.user.id,sync:true}}))
     if(!effectiveAt&&res&&typeof res==='object'&&typeof res.version==='number')data.version=res.version
     for(const l of langs){baseTitles[l]=sentTitles[l];baseBodies[l]=sentBodies[l]}
     if(adoptBuiltinRev===sentAdoptRev){adoptBuiltinRev='';syncAdoptBanner()}
     if(computePageDirty()){
      if(sentAdoptRev){builtinCard?.remove();builtinCard=null;keepBtn=null}
      if(effectiveAt)hasScheduled=true
      syncPageDirty()
      toast(t(effectiveAt
       ?'定时生效版本已安排；提交期间的新改动已保留为未保存内容（未被覆盖）。|Scheduled release saved; newer edits made during submission were preserved as unsaved.|発効予約を登録しました。送信中の追加編集は未保存として保持されています。'
       :'页面已发布生效；提交期间的新改动已保留为未保存内容（未被覆盖）。|Page published; newer edits made during submission were preserved as unsaved.|ページを公開しました。送信中の追加編集は未保存として保持されています。'))
      return
     }
     setPageDirty(false)
     toast(t(effectiveAt?'定时生效版本已安排（到期前公开页仍显示现行版本）|Scheduled release saved (live page remains unchanged until effective time)|発効予約を登録しました（発効前は現行版が表示されます）':'页面已发布生效|Page published|ページを公開しました'))
     show(activeSlug,'publish')
    }catch(e){
     if(reqSignal.aborted||signal?.aborted||seq!==showSeq||(e instanceof DOMException&&e.name==='AbortError'))return
     const extra=isUncertainResponse(e)?t('（无法确认服务端是否已提交，当前未保存输入已保留且未自动重发；恢复网络后请先核实状态再决定是否重试。）| (Unable to confirm whether the server completed this request. Unsaved input is preserved and nothing was re-sent automatically; verify status once back online before retrying.)|（サーバー側で完了したか確認できません。未保存の入力は保持され自動再送は行っていません。接続回復後に状態を確認してから再試行してください。）'):''
     showPubErr(message(e)+extra)
    }finally{
     setMutating(false)
    }
   },'primary')
   publishBtn.dataset.pubFocus='publish'
   if(hasScheduled)publishBtn.disabled=true
   if(publishModeSel)publishModeSel.onchange=syncTimingUI
   syncTimingUI()

   syncEditorInputs()
   const adoptBanner=h('p','envNotice wrap')
   adoptBanner.hidden=true
   const syncAdoptBanner=()=>{
    if(!adoptBuiltinRev){
     adoptBanner.hidden=true
     adoptBanner.textContent=''
     return
    }
    adoptBanner.hidden=false
    adoptBanner.textContent=slug==='privacy'
     ?t('已将新版默认隐私正文载入下方实时预览（当前线上公开页面与运营者补充说明均未改动；仅在点击「发布」或「安排定时生效」后才会生成新版本并生效）。|Loaded the new standard privacy text into the live preview below (your live page and supplemental notes are unchanged until you click Publish or Schedule).|新しい標準プライバシー文面を下のプレビューへ反映しました（公開ページと補足説明は「公開」または「発効予約」まで変更されません）。')
     :t('已将新版默认正文载入编辑区（当前线上公开页面、定时版本与用户同意记录均未改动；请审阅并在下方预览后点击「发布」或「安排定时生效」）。|Loaded the new standard text into the editor (your live page, scheduled release, and user consent records are unchanged until you Publish or Schedule).|新しい標準文面を編集欄へ読み込みました（公開ページ・予約版・同意記録は「公開」または「発効予約」まで変更されません）。')
   }

   let builtinCard:HTMLElement|null=null
   if(builtinUpdate){
    const curRev=String(builtinUpdate.currentRevision||'')
    const diffMap=(builtinUpdate.diff&&typeof builtinUpdate.diff==='object'?builtinUpdate.diff:{}) as Data
    const curBuiltBodies=(builtinUpdate.currentBodies&&typeof builtinUpdate.currentBodies==='object'?builtinUpdate.currentBodies:{}) as Data
    let diffLang:PageLang=previewLang
    const diffHost=div()
    const diffLangBtns:Record<PageLang,HTMLButtonElement>={
     zh:btn('简体中文',()=>{diffLang='zh';renderDiff()},'outline'),
     en:btn('English',()=>{diffLang='en';renderDiff()},'outline'),
     ja:btn('日本語',()=>{diffLang='ja';renderDiff()},'outline')
    }
    const renderDiff=()=>{
     for(const l of langs){
      diffLangBtns[l].className=diffLang===l?'primary':'outline'
      diffLangBtns[l].setAttribute('aria-pressed',String(diffLang===l))
     }
     const entries:Data[]=Array.isArray(diffMap[diffLang])?diffMap[diffLang]:[]
     const changed=entries.some(e=>e.op==='add'||e.op==='remove')
     if(!entries.length||!changed){
      diffHost.replaceChildren(hint('该语言的默认正文与上一版本无差异。|No differences in the standard text for this language.|この言語の標準文面に差分はありません。'))
      return
     }
     const pre=h('div','legalDiffPre')
     pre.tabIndex=0
     pre.setAttribute('role','region')
     pre.setAttribute('aria-label',t('默认正文差异对比|Standard text diff|標準文面の差分'))
     for(const entry of entries){
      const op=String(entry.op||'equal')
      const prefix=op==='add'?'+ ':op==='remove'?'− ':'  '
      const cls='legalDiffLine '+(op==='add'?'legalDiffAdd':op==='remove'?'legalDiffDel':'legalDiffCtx')
      pre.append(h('div',cls,prefix+String(entry.line||'')))
     }
     diffHost.replaceChildren(pre)
    }
    renderDiff()
    let savedEditTitles:Record<PageLang,string>|null=null
    let savedEditBodies:Record<PageLang,string>|null=null
    const cancelAdoptBtn=btn('取消载入|Cancel adoption|読み込みを取消',()=>{
     adoptBuiltinRev=''
     if(slug==='terms'){
      if(savedEditTitles){
       for(const l of langs)editTitles[l]=savedEditTitles[l]
       savedEditTitles=null
      }
      if(savedEditBodies){
       for(const l of langs)editBodies[l]=savedEditBodies[l]
       savedEditBodies=null
      }
      syncEditorInputs()
     }
     editRev++
     syncPageDirty()
     cancelAdoptBtn.hidden=true
     syncAdoptBanner()
     renderPreview()
    },'outline')
    cancelAdoptBtn.hidden=true
    const adoptBtn=btn('使用新正文（载入审核，不直接发布）|Use new standard text (review before publishing)|新しい標準文面を使う（確認後に公開）',()=>{
     const applyAdoption=()=>{
      if(slug==='terms'){
       if(!savedEditTitles)savedEditTitles={...editTitles}
       if(!savedEditBodies)savedEditBodies={...editBodies}
       for(const l of langs){
        if(typeof curBuiltBodies[l]==='string'&&curBuiltBodies[l].trim()){
         editBodies[l]=String(curBuiltBodies[l])
         if(!editTitles[l].trim()){
          const parts=String(pages[slug]||slug).split('|')
          editTitles[l]=parts.length===3?parts[l==='en'?1:l==='ja'?2:0]:String(pages[slug]||slug)
         }
        }
       }
       syncEditorInputs()
      }
      adoptBuiltinRev=curRev
      editRev++
      syncPageDirty()
      cancelAdoptBtn.hidden=false
      syncAdoptBanner()
      renderPreview()
      toast(t('已载入新版默认正文供预览核对，线上已发布页面保持不变。|New standard text loaded for review; live published page is unchanged.|新しい標準文面を確認用に読み込みました。公開ページは未変更です。'))
     }
     const hasEdits=slug==='terms'&&langs.some(l=>editBodies[l].trim()!=='')
     if(hasEdits){
      ask('将新版默认正文载入编辑区|Load new standard text into editor|新しい標準文面を編集欄へ読み込む',
       t('此操作仅替换当前编辑框中的服务条款草稿供预览审阅，不会修改当前已公开页面、已安排定时版本或用户同意记录；如需保留现行自定义条款中的内容，请先复制备份。|This replaces only the unsaved editor text for review; it does not alter the live page, scheduled release, or user consent records. Copy any custom clauses you want to keep first.|編集欄の下書きのみ置き換えます。公開中の規約・予約版・同意記録は変更されません。必要な独自条項は事前に控えてください。'),
       applyAdoption)
     }else{
      applyAdoption()
     }
    },'primary')
    keepBtn=btn('保持现有正文|Keep current text|現在の文面を維持',()=>{
     if(mutating||reqSignal.aborted||signal?.aborted||seq!==showSeq)return
     ask(
      '保持现有正文|Keep current text|現在の文面を維持',
      t('确认保持当前已发布正文不变，并收起本次默认正文更新提示（不改动已发布页面、草稿、定时版本或用户同意记录；下次软件更新带来新的默认正文变化时会再次提示）。|Keep your published page verbatim and dismiss this update notice (no changes to live pages, drafts, scheduled releases, or consent records; you will be notified again only if a future update changes the standard text).|公開中の内容をそのまま維持し、この更新案内を閉じます（公開ページ・下書き・予約版・同意記録は変更されません）。'),
      async()=>{
       if(mutating||reqSignal.aborted||signal?.aborted||seq!==showSeq)return
       setMutating(true)
       try{
        await api(path+'/builtin-ack','POST',{revision:curRev,action:'keep'},reqSignal)
        if(reqSignal.aborted||signal?.aborted||seq!==showSeq)return
        if(adoptBuiltinRev===curRev){adoptBuiltinRev='';syncAdoptBanner()}
        if(computePageDirty()){
         builtinCard?.remove()
         builtinCard=null
         keepBtn=null
         syncPageDirty()
         toast(t('已确认保持现有正文（当前未保存编辑已保留）。|Kept current published text unchanged (unsaved edits preserved).|現在の公開文面を維持しました（未保存の編集は保持されています）。'))
         queueMicrotask(()=>{
          if(!reqSignal.aborted&&!signal?.aborted&&seq===showSeq&&!document.querySelector('dialog[open]')&&titleInput.isConnected&&(!document.activeElement||document.activeElement===document.body||!document.activeElement.isConnected)){
           titleInput.focus({preventScroll:true})
          }
         })
         return
        }
        toast(t('已确认保持现有正文，未改动任何已发布内容或用户记录。|Kept current published text unchanged.|現在の公開文面を維持しました。'))
        show(activeSlug,'title')
       }catch(e){
        if(reqSignal.aborted||signal?.aborted||seq!==showSeq||(e instanceof DOMException&&e.name==='AbortError'))return
        throw e
       }finally{
        setMutating(false)
       }
      }
     )
    },'outline')
    const noticeText=h('p','wrap',t('软件更新后，默认正文有了新版本。网站上已发布的内容没有改变，请查看差异后决定是否更新。|The latest software update includes new standard text. Your published pages haven’t changed. Review the differences, then decide whether to update.|ソフトウェアの更新で、標準の文面が新しくなりました。公開中の内容は変わっていません。違いを確認してから、更新するかどうかを決めてください。'))
    noticeText.role='status'
    builtinCard=card(
     row(
      h('strong','',t('有新的默认正文|New standard text available|新しい標準の文面があります')),
      h('span','stateTag warn',curRev)
     ),
     noticeText,
     h('div','row legalLangBar',h('small','muted',t('离线差异语言：|Offline diff language: |オフライン差分言語：')),diffLangBtns.zh,diffLangBtns.en,diffLangBtns.ja),
     diffHost,
     row(adoptBtn,keepBtn,cancelAdoptBtn)
    )
    builtinCard.classList.add('legalBuiltinCard')
   }

   renderPreview()
   if(focusKey){
    const want=focusKey
    const restorePubFocus=()=>{
     if(reqSignal.aborted||signal?.aborted||seq!==showSeq||!box.isConnected)return
     const openDlg=document.querySelector<HTMLDialogElement>('dialog[open]')
     if(openDlg){
      openDlg.addEventListener('close',()=>{queueMicrotask(restorePubFocus)},{once:true})
      return
     }
     const target=box.querySelector<HTMLElement>(`[data-pub-focus="${want}"]:not(:disabled)`)
      ||(want==='publish'?box.querySelector<HTMLElement>('[data-pub-focus="save-draft"]:not(:disabled)'):null)
      ||box.querySelector<HTMLElement>('[data-pub-focus]:not(:disabled),button:not(:disabled)')
      ||navBtns[activeSlug]
     if(target?.isConnected)target.focus({preventScroll:true})
    }
    queueMicrotask(restorePubFocus)
   }
   return [
    statusRow,
    builtinCard,
    scheduledCard,
    legacyBox,
    card(
     h('div','row legalLangBar',h('strong','',t('编辑语言|Editing language|編集言語')),editBtns.zh,editBtns.en,editBtns.ja),
     errBox,
     adoptBanner,
     hint('可只填写一种或多种语言；草稿仅管理员可见，点击「发布」或「安排定时生效」后才会生成不可修改的正式版本。隐私页的系统实时服务/期限披露与关于页的固定项目信息不可被正文覆盖。|Fill one or more languages. Drafts remain private until published or scheduled as an immutable version. System live disclosures on Privacy and fixed project info on About cannot be overwritten by custom text.|1言語から入力できます。下書きは公開または発効予約されるまで非公開です。プライバシーの自動開示と概要の固定プロジェクト情報は上書きできません。'),
     missingHint,
     field(labels.title,titleInput),
     field(labels.body,bodyInput),
     publishModeSel?field('生效方式|Effective timing|発効タイミング',publishModeSel):null,
     effWrap,
     field('生效时发送站内通知给全部用户（不强制重新同意，也不锁定账号）|Notify all users in-app when effective (no forced re-consent or account lock)|発効時に全ユーザーへサイト内通知を送る（強制再同意・停止なし）',notifyCb),
     scheduledHint,
     row(saveDraftBtn,discardDraftBtn,publishBtn)
    ),
    card(
     h('div','row legalLangBar',h('strong','',t('实时预览（不改变界面语言）|Live preview (does not change UI language)|リアルタイムプレビュー（UI言語は維持）')),previewBtns.zh,previewBtns.en,previewBtns.ja),
     ignoredHint,
     previewHost
    ),
    historyBox
   ]
  },reqSignal)
 }
 for(const k of Object.keys(pages)){
  navBtns[k]=btn(pages[k],()=>{
   if(k===activeSlug)return
   if(!confirmLeaveIfUnsaved())return
   show(k)
  },'outline')
  nav.append(navBtns[k])
 }
 // load() requires a connected box. Let lazyMount attach the card before the first request.
 requestAnimationFrame(()=>{
  if(!signal?.aborted&&box.isConnected&&showSeq===0)show('about')
 })
 return card(nav,box)
}
