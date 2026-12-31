// SPDX-License-Identifier: AGPL-3.0-only
import {api,type Data} from './api'
import {
 h,div,row,card,btn,input,select,field,title,hint,t,lang,state,toast,fail,modal,ask,message,
 date,normalizeLangCode,lazyChunk,type PageLang
} from './ui'

export async function officialRepoCards(root:()=>boolean,signal?:AbortSignal){
 const host=div()
 const langs:PageLang[]=['zh','en','ja']
 const langLabels:Record<PageLang,string>={zh:'简体中文',en:'English',ja:'日本語'}
 const sourceLabels:Record<string,string>={
  builtin:'内置默认|Built-in default|組み込み既定',
  repo:'官方仓库 ABOUT.md|Official ABOUT.md|公式 ABOUT.md',
  custom:'自定义正文|Custom text|カスタム本文'
 }
 const identityBadge=(st:string)=>{
  if(st==='verified')return h('span','stateTag poolTag','✓ '+t('身份正常|Identity verified|確認済み'))
  if(st==='mismatch')return h('span','stateTag bad poolTag','! '+t('身份异常|Identity mismatch|確認失敗'))
  return h('span','stateTag warn poolTag',t('尚未核对|Not verified yet|未確認'))
 }
 const updateStatusText=(st:string,latest:Data|null,curVer:string,retryAt:string)=>{
  const tag=String(latest?.tag||'')
  if(st==='repo_mismatch')return t('官方仓库身份核对不通过，已停止检查更新。网站仍可正常使用。|The official repository failed its identity check, so update checks are off. The site still works normally.|公式リポジトリの確認に失敗したため、更新の確認を停止しました。サイトは通常どおり使えます。')
  if(st==='latest')return t(`当前是最新版本（${curVer}）。|You’re on the latest version (${curVer}).|最新バージョン（${curVer}）です。`)
  if(st==='available'&&tag)return t(`有新版本 ${tag}|Version ${tag} is available|新しいバージョン ${tag} があります`)
  if(st==='no_release')return t('官方项目还没有发布正式版本。|The official project has no stable releases yet.|公式プロジェクトは、まだ正式版を公開していません。')
  if(st==='rate_limited')return t(`GitHub 限制了请求次数，${retryAt?date(retryAt):''} 后可以再试。|GitHub is limiting requests. Try again after ${retryAt?date(retryAt):'cooldown'}.|GitHub のリクエスト制限に達しました。${retryAt?date(retryAt):''} 以降に再試行してください。`)
  if(st==='offline'||st==='error')return t('连接不上 GitHub，网站使用不受影响。|Can’t reach GitHub. The site itself is not affected.|GitHub に接続できません。サイトの利用に影響はありません。')
  return t('还没有检查过更新（默认不自动联网）。|Updates haven’t been checked yet (offline by default).|更新はまだ確認していません（既定で自動接続しません）。')
 }
 const restoreRepoFocus=(focusKey:string)=>{
  if(!focusKey||signal?.aborted||!host.isConnected)return
  const openDlg=document.querySelector<HTMLDialogElement>('dialog[open]')
  if(openDlg){
   openDlg.addEventListener('close',()=>{queueMicrotask(()=>restoreRepoFocus(focusKey))},{once:true})
   return
  }
  const target=host.querySelector<HTMLElement>(`[data-repo-focus="${focusKey}"]:not(:disabled)`)
   ||(focusKey.startsWith('rollback-')?host.querySelector<HTMLElement>(`[data-repo-focus="restore-${focusKey.slice(9)}"]:not(:disabled)`):null)
   ||(focusKey==='publish'?host.querySelector<HTMLElement>('[data-repo-focus="refresh-about"]:not(:disabled),[data-repo-focus="verify"]:not(:disabled)'):null)
   ||host.querySelector<HTMLElement>('[data-repo-focus]:not(:disabled),button:not(:disabled),select:not(:disabled)')
  if(target?.isConnected)target.focus({preventScroll:true})
 }
 const renderData=(data:Data,pagesMod:{markdownWithStats:(source:string,contentLang?:PageLang,vars?:Record<string,string>,opts?:{relativeRepoBase?:string})=>{el:HTMLElement;ignoredCount:number};renderPublicSitePage:(slug:string,data:Data,readLang:PageLang,opts?:{isPreview?:boolean;unavailable?:boolean;historical?:boolean})=>{el:HTMLElement;ignoredCount:number}})=>{
  const canEdit=data.readOnly!==true&&root()
  const repo=(data.repository&&typeof data.repository==='object'?data.repository:{}) as Data
  const ident=(data.identity&&typeof data.identity==='object'?data.identity:{}) as Data
  const rate=(data.rateLimit&&typeof data.rateLimit==='object'?data.rateLimit:{}) as Data
  const build=(data.currentBuild&&typeof data.currentBuild==='object'?data.currentBuild:{}) as Data
  const about=(data.about&&typeof data.about==='object'?data.about:{}) as Data
  const upd=(data.updates&&typeof data.updates==='object'?data.updates:{}) as Data

  const isMismatch=ident.status==='mismatch'
  const isRateLimited=rate.active===true
  const retryAt=String(rate.retryAfterAt||'')
  const repoUrl=String(repo.url||'https://github.com/IwasakiYouko/UntitledDrive')
  const repoLink=h('a','',repoUrl+' ↗')
  repoLink.href=repoUrl;repoLink.target='_blank';repoLink.rel='noopener noreferrer nofollow'
  repoLink.setAttribute('aria-label',`${repoUrl}（${t('在新窗口打开|Opens in new window|新しいウィンドウで開く')}）`)

  const runAction=async(opPath:string,method:'POST'|'PATCH',body:Data,okMsg:string,focusKey?:string)=>{
   if(signal?.aborted)return
   let next:Data
   try{
    next=await api<Data>(opPath,method,body,signal)
   }catch(e){
    if(signal?.aborted)return
    throw e
   }
   if(signal?.aborted)return
   renderData(next,pagesMod)
   if(focusKey)queueMicrotask(()=>restoreRepoFocus(focusKey))
   const ar=(next.actionResult&&typeof next.actionResult==='object'?next.actionResult:null) as Data|null
   if(ar?.deduped){
    toast(t('60 秒内已执行过该操作，已返回最近结果。|Operation already ran within 60 seconds; showing latest result.|60秒以内に実行済みのため最新結果を表示しています。'))
   }else if(ar&&ar.ok===false){
    toast(String(ar.error||t('操作未成功，请查看状态说明。|Action did not succeed; see status details.|処理は完了しませんでした。状態を確認してください。')),true)
   }else{
    toast(t(okMsg))
   }
  }

  const mismatchBanner=isMismatch?h('div','repoMismatchBanner stack',
   h('strong','',t('! 官方仓库身份核对不通过|! Official repository identity mismatch|! 公式リポジトリ確認エラー')),
   h('p','wrap',t('已停用关于正文刷新与更新检查，并自动关闭两个定时开关；已发布的关于页与当前运行版本不受影响。不提供更换仓库或忽略核对入口，请待原仓库恢复后点击「重新核对」。|About refresh and update checks are paused and scheduled checks turned off. Published pages and the running version are unaffected. No override or repository switch is provided; click Re-verify once the official repository is restored.|概要同期と更新確認を停止し、定期チェックをオフにしました。公開中のページと稼働中のバージョンには影響しません。リポジトリ変更や無視はできず、復旧後に「再確認」が必要です。')),
   ident.error?h('small','wrap',String(ident.error)):null
  ):null

  const rateBanner=isRateLimited?h('p','envNotice wrap',
   t('GitHub 请求限流冷却中（不自动重试），可重试时间：|GitHub rate-limit cooldown active (no auto-retry); retry after: |GitHub レート制限待機中（自動再試行なし）・再試行可能時刻：')+date(retryAt)
  ):null

  // --- Card 1: Official Repository & ABOUT.md Sync (ADM-08, UPD-01, UPD-02, UPD-03, UPD-08) ---
  const verifyBtn=canEdit?btn('重新核对|Re-verify|再確認',()=>runAction('/admin/repo/verify','POST',{},'官方仓库身份核对完成|Official repository identity verified|公式リポジトリの確認が完了しました','verify'),'outline'):null
  if(verifyBtn){
   verifyBtn.dataset.repoFocus='verify'
   if(isRateLimited)verifyBtn.disabled=true
  }

  const refreshAboutBtn=canEdit?btn('刷新内容|Refresh content|内容を取得',()=>runAction('/admin/repo/about/refresh','POST',{},'已拉取官方 ABOUT.md 待预览内容（尚未发布，公开页未变更）|Fetched official ABOUT.md for preview (live About page unchanged)|公式 ABOUT.md をプレビュー用に取得しました（公開ページは未変更）','refresh-about'),'primary'):null
  if(refreshAboutBtn){
   refreshAboutBtn.dataset.repoFocus='refresh-about'
   if(isMismatch||isRateLimited)refreshAboutBtn.disabled=true
  }

  const pending=(canEdit&&about.pending&&typeof about.pending==='object'&&Object.keys(about.pending).length?about.pending:null) as Data|null
  const pendingLangs=(pending?.languages&&typeof pending.languages==='object'?pending.languages:{}) as Data
  const pendingDiffs=(pending?.diffs&&typeof pending.diffs==='object'?pending.diffs:{}) as Data
  const pendingChanged=(pending?.changed&&typeof pending.changed==='object'?pending.changed:{}) as Data
  const langMeta=(about.languages&&typeof about.languages==='object'?about.languages:{}) as Data
  const canRollback=(about.canRollback&&typeof about.canRollback==='object'?about.canRollback:{}) as Data

  const openPendingModal=()=>{
   if(!pending)return
   let viewLang:PageLang=normalizeLangCode(lang())
   let viewTab:'preview'|'diff'='preview'
   const viewHost=div(),ignoredNote=hint('')
   const langBtns:Record<PageLang,HTMLButtonElement>={
    zh:btn('简体中文',()=>{viewLang='zh';renderModalBody()},'outline'),
    en:btn('English',()=>{viewLang='en';renderModalBody()},'outline'),
    ja:btn('日本語',()=>{viewLang='ja';renderModalBody()},'outline')
   }
   const tabPreview=btn('排版预览|Formatted preview|プレビュー',()=>{viewTab='preview';renderModalBody()},'primary')
   const tabDiff=btn('与现行内容差异|Diff vs live|現行との差分',()=>{viewTab='diff';renderModalBody()},'outline')

   const renderModalBody=()=>{
    for(const l of langs){
     langBtns[l].className=viewLang===l?'primary':'outline'
     langBtns[l].setAttribute('aria-pressed',String(viewLang===l))
    }
    tabPreview.className=viewTab==='preview'?'primary':'outline'
    tabPreview.setAttribute('aria-pressed',String(viewTab==='preview'))
    tabDiff.className=viewTab==='diff'?'primary':'outline'
    tabDiff.setAttribute('aria-pressed',String(viewTab==='diff'))
    ignoredNote.textContent=''
    const entry=(pendingLangs[viewLang]&&typeof pendingLangs[viewLang]==='object'?pendingLangs[viewLang]:{}) as Data
    const st=String(entry.status||'missing')
    if(pending.fileError){
     viewHost.replaceChildren(h('p','error wrap',String(pending.fileError)))
     return
    }
    if(st==='error'){
     viewHost.replaceChildren(h('p','error wrap',String(entry.error||t('该语言校验未通过，不能发布。|Validation failed for this language.|この言語は検証エラーのため公開できません。'))))
     return
    }
    if(st==='missing'){
     viewHost.replaceChildren(hint('本次 ABOUT.md 不包含该语言段落；发布其他语言时，该语言将继续保留上次发布内容或内置默认文案（不以其他语言代替）。|This ABOUT.md does not include this language; its live page keeps the previous published text or built-in default (never substituted with another language).|この言語の記述は含まれていません。既存の公開内容または組み込み既定文が維持されます。'))
     return
    }
    if(viewTab==='preview'){
     const previewData:Data={
      slug:'about',
      published:true,
      titles:{[viewLang]:String(entry.title||'')},
      bodies:{[viewLang]:String(entry.markdown||'')},
      fixed:{
       siteName:state.site?.siteName||'阳子云空间',
       projectName:repo.name||'UntitledDrive',
       projectUrl:repoUrl,
       license:build.license||'AGPL-3.0-only',
       aboutSources:{[viewLang]:{source:'repo',commit:String(pending.commit||''),updatedAt:String(pending.fetchedAt||'')}}
      }
     }
     const out=pagesMod.renderPublicSitePage('about',previewData,viewLang,{isPreview:true})
     viewHost.replaceChildren(out.el)
     if(out.ignoredCount>0){
      ignoredNote.textContent=t(`预览已按安全规则忽略 ${out.ignoredCount} 处原始 HTML、图片或不允许的链接。|Preview ignored ${out.ignoredCount} unsafe HTML, image, or disallowed link item(s).|安全規則により ${out.ignoredCount} 件の非許可要素を除外しました。`)
     }
     return
    }
    const diffList:Data[]=Array.isArray(pendingDiffs[viewLang])?pendingDiffs[viewLang]:[]
    const hasDiff=diffList.some(x=>x.op==='add'||x.op==='remove')
    if(!diffList.length||!hasDiff){
     viewHost.replaceChildren(hint('该语言内容与当前线上显示无差异。|No differences from the currently live text for this language.|現行の表示内容と差分はありません。'))
     return
    }
    const pre=h('div','legalDiffPre')
    pre.tabIndex=0;pre.setAttribute('role','region');pre.setAttribute('aria-label',t('关于正文差异|About text diff|概要本文の差分'))
    for(const item of diffList){
     const op=String(item.op||'equal')
     const prefix=op==='add'?'+ ':op==='remove'?'− ':'  '
     const cls='legalDiffLine '+(op==='add'?'legalDiffAdd':op==='remove'?'legalDiffDel':'legalDiffCtx')
     pre.append(h('div',cls,prefix+String(item.line||'')))
    }
    viewHost.replaceChildren(pre)
   }

   const checks:Record<PageLang,HTMLInputElement>={
    zh:input('pub_zh','checkbox',false),
    en:input('pub_en','checkbox',false),
    ja:input('pub_ja','checkbox',false)
   }
   const checkRows:HTMLElement[]=[]
   let anyPublishable=false
   for(const l of langs){
    const entry=(pendingLangs[l]&&typeof pendingLangs[l]==='object'?pendingLangs[l]:{}) as Data
    const ok=!pending.fileError&&entry.status==='ready'
    const chg=pendingChanged[l]===true
    checks[l].disabled=!ok
    checks[l].checked=ok&&chg
    if(ok)anyPublishable=true
    const desc=pending.fileError
     ?t('文件级分隔错误，整份文件暂不可发布|File-level marker error; file cannot be published|ファイル全体の区切りエラーのため公開不可')
     :entry.status==='ready'
      ?(chg?t('校验通过（有变化）|Valid (changed)|検証OK（変更あり）'):t('校验通过（与现行一致）|Valid (unchanged)|検証OK（変更なし）'))
      :entry.status==='error'
       ?String(entry.error||t('校验失败|Validation error|検証エラー'))
       :t('文件中无此语言（保留现行或内置文案）|Not present in file (keeps live or built-in)|ファイル内に記述なし（現行維持）')
    checkRows.push(h('label','check',checks[l],h('span','wrap',`${langLabels[l]} — ${desc}`)))
   }
   const pubErr=h('div','error formErrorTop');pubErr.role='alert';pubErr.hidden=true
   const setPubErr=(msg:string,focusEl?:HTMLElement|null)=>{
    pubErr.textContent=msg
    pubErr.hidden=!msg
    if(msg)pubErr.scrollIntoView({block:'nearest'})
    if(focusEl&&focusEl.isConnected)focusEl.focus({preventScroll:true})
   }
   for(const l of langs)checks[l].onchange=()=>setPubErr('')
   let d:HTMLDialogElement|null=null
   const publishSelBtn=btn('发布选中语言|Publish selected languages|選択した言語を公開',async()=>{
    setPubErr('')
    const picked=langs.filter(l=>!checks[l].disabled&&checks[l].checked)
    if(!picked.length){
     const firstEnabled=langs.map(l=>checks[l]).find(c=>!c.disabled)||null
     setPubErr(t('请至少勾选一种通过校验的语言。|Select at least one valid language to publish.|検証済みの言語を1つ以上選択してください。'),firstEnabled)
     return
    }
    try{
     await runAction('/admin/repo/about/publish','POST',{languages:picked,commit:String(pending.commit||'')},'已发布所选语言的官方关于正文|Published selected official About language(s)|選択した言語の公式概要を公開しました','publish')
     d?.close()
    }catch(e){setPubErr(message(e))}
   },'primary')
   if(!anyPublishable||isMismatch)publishSelBtn.disabled=true

   d=modal(
    '官方 ABOUT.md 预览与发布|Official ABOUT.md preview & publish|公式 ABOUT.md のプレビューと公開',
    hint(`${t('提交号|Commit|コミット')}：${String(pending.commit||'—').slice(0,12)} · ${pending.fetchedAt?date(String(pending.fetchedAt)):''}`),
    hint('请核对排版预览与差异后再发布：正文仅替换关于页正文区，绝不影响隐私政策、服务条款、许可证、官方项目链接或软件版本信息。|Review the preview and diff before publishing: only the About body changes; Privacy, Terms, licenses, the official project link, and version info are never altered.|公開前にプレビューと差分を確認してください。概要本文のみ更新され、プライバシー・利用規約・ライセンス・公式プロジェクトリンク・バージョン情報は変更されません。'),
    pending.fileError?h('p','error wrap',String(pending.fileError)):null,
    h('div','row legalLangBar',langBtns.zh,langBtns.en,langBtns.ja,tabPreview,tabDiff),
    ignoredNote,
    viewHost,
    h('hr'),
    h('div','stack',h('strong','',t('选择要发布的语言|Select languages to publish|公開する言語を選択')),pubErr,...checkRows),
    row(publishSelBtn,btn('关闭|Close|閉じる',()=>d?.close(),'outline'))
   )
   d.classList.add('legalModal')
   renderModalBody()
  }

  const previewPublishBtn=canEdit&&pending?btn('预览、差异与发布|Preview, diff & publish|プレビュー・差分・公開',openPendingModal,'outline'):null
  if(previewPublishBtn)previewPublishBtn.dataset.repoFocus='publish'

  const aboutLangList=h('div','stack',...langs.map(l=>{
   const lm=(langMeta[l]&&typeof langMeta[l]==='object'?langMeta[l]:{}) as Data
   const pe=(pendingLangs[l]&&typeof pendingLangs[l]==='object'?pendingLangs[l]:null) as Data|null
   const srcKey=String(lm.source||'builtin')
   const rbAllowed=canRollback[l]===true
   const peTag=pending?.fileError
    ?h('span','stateTag bad poolTag',t(`第 ${Number(pending.fileErrorLine||0)} 行分隔错误|Marker error L${Number(pending.fileErrorLine||0)}|区切りエラー L${Number(pending.fileErrorLine||0)}`))
    :pe?.status==='error'
     ?h('span','stateTag bad poolTag',t(`第 ${Number(pe.errorLine||0)} 行错误|Error L${Number(pe.errorLine||0)}|エラー L${Number(pe.errorLine||0)}`))
     :pe?.status==='ready'
      ?(pendingChanged[l]===true?h('span','stateTag warn poolTag',t('有新内容待预览|New draft ready|新内容あり（未公開）')):h('span','stateTag poolTag',t('与待预览一致|Matches fetched|取得済みと一致')))
      :pe?.status==='missing'
       ?h('span','stateTag unknown poolTag',t('文件中无此语言|Not in file|ファイルに未記載'))
       :null
   let rowActions:HTMLElement|null=null
   if(canEdit){
    const rbBtn=btn('撤回上次发布|Rollback|前回へ戻す',()=>ask('撤回上次关于发布|Rollback About language|概要を前回へ戻す',`${langLabels[l]} — `+t('离线撤回到该语言最近一次历史快照（不联网，不影响其他语言）。|Offline rollback to the previous snapshot for this language (no network; other languages unchanged).|オフラインでこの言語の直前スナップショットへ戻します（他言語は不変）。'),()=>runAction('/admin/repo/about/rollback','POST',{lang:l},'已撤回该语言的关于正文|Rolled back About language|概要を前回へ戻しました','rollback-'+l)),'outline')
    rbBtn.dataset.repoFocus='rollback-'+l
    rbBtn.setAttribute('aria-label',`${t('撤回上次发布|Rollback|前回へ戻す')}：${langLabels[l]}`)
    if(!rbAllowed)rbBtn.disabled=true
    const restoreBtn=btn('恢复内置文案|Restore built-in|既定文へ戻す',()=>ask('恢复内置关于文案|Restore built-in About copy|組み込み概要文へ戻す',`${langLabels[l]} — `+t('不联网即可将此语言恢复为程序内置关于文案（操作本身可再次撤回）。|Restores built-in About copy offline for this language (also reversible via rollback).|オフラインでこの言語を組み込み既定文へ戻します（再撤回可）。'),()=>runAction('/admin/repo/about/restore-builtin','POST',{lang:l},'已恢复该语言的内置关于文案|Restored built-in About copy|組み込み概要文へ戻しました','restore-'+l)),'outline')
    restoreBtn.dataset.repoFocus='restore-'+l
    restoreBtn.setAttribute('aria-label',`${t('恢复内置文案|Restore built-in|既定文へ戻す')}：${langLabels[l]}`)
    rowActions=row(rbBtn,restoreBtn)
   }
   return h('div','repoLangRow stack',
    row(
     h('strong','',langLabels[l]),
     h('span','stateTag poolTag',t(sourceLabels[srcKey]||sourceLabels.builtin)),
     peTag,
     lm.updatedAt?h('small','muted',date(String(lm.updatedAt))):null,
     lm.commit?h('small','muted',String(lm.commit).slice(0,8)):null
    ),
    pe?.status==='error'&&pe.error?h('small','error wrap',String(pe.error)):null,
    rowActions
   )
  }))

  const aboutSchedSel=canEdit?select('aboutCheckSchedule',{
   off:'关闭（默认，仅手动刷新）|Off (default, manual only)|オフ（既定・手動のみ）',
   daily:'每天检查一次（只通知待预览，不自动发布）|Daily (notify only, never auto-publish)|毎日1回（通知のみ・自動公開なし）'
  },String(about.schedule||'off')):null
  if(aboutSchedSel){
   aboutSchedSel.dataset.repoFocus='about-sched'
   aboutSchedSel.setAttribute('aria-label',t('定时检查关于内容|Scheduled About check|概要の定期確認'))
   if(isMismatch)aboutSchedSel.disabled=true
   aboutSchedSel.onchange=()=>{void runAction('/admin/repo/schedules','PATCH',{aboutCheckSchedule:aboutSchedSel.value},'已更新关于内容检查计划|About check schedule saved|概要確認スケジュールを保存しました','about-sched').catch(e=>{aboutSchedSel.value=String(about.schedule||'off');fail(e)})}
  }

  const aboutCard=card(
   row(
    title('官方仓库与关于正文同步|Official repository & About sync|公式リポジトリと概要同期'),
    identityBadge(String(ident.status||'unverified'))
   ),
   mismatchBanner,
   rateBanner,
   h('div','siteReadOnlyBox stack',
    row(h('small','muted',t('固定官方仓库（随程序固定，禁止修改地址、分支或文件名）：|Fixed official repository (built-in; URL, branch, and filename cannot be changed): |固定公式リポジトリ（プログラム内蔵・URL/ブランチ/ファイル名は変更不可）：')),repoLink),
    h('small','muted wrap',`${t('来源文件|Source file|対象ファイル')}：${String(repo.aboutFile||'ABOUT.md')}（${t('默认分支根目录，不读取 README.md|default branch root; README.md is never read|既定ブランチ直下・README.mdは非参照')}）${repo.defaultBranch?` · ${t('分支|Branch|ブランチ')}：${String(repo.defaultBranch)}`:''}${about.commit?` · ${t('提交|Commit|コミット')}：${String(about.commit).slice(0,12)}`:''}`),
    ident.checkedAt?h('small','muted',`${t('上次身份核对|Last identity check|前回確認')}：${date(String(ident.checkedAt))}`):null,
    about.checkedAt?h('small','muted',`${t('上次内容检查|Last content check|前回取得')}：${date(String(about.checkedAt))}`):null
   ),
   about.error&&!isMismatch?h('p','envNotice wrap',String(about.error)):null,
   canEdit?row(verifyBtn,refreshAboutBtn,previewPublishBtn):hint('普通管理员为只读视图；仅超级管理员可核对仓库、刷新、预览、发布或恢复内置关于文案。|Read-only for regular admins; only superadmins can verify, refresh, preview, publish, or restore built-in About copy.|一般管理者は閲覧専用です。確認・取得・公開・既定復元は最高管理者のみ実行できます。'),
   aboutLangList,
   aboutSchedSel?field('定时检查关于内容（默认关；开启后仅服务器联网，不发送用户数据，只通知待预览、绝不自动发布）|Scheduled About check (off by default; server-side only, zero user data, notify only — never auto-publishes)|概要の定期確認（既定オフ・サーバー通信のみ・ユーザーデータ非送信・自動公開なし）',aboutSchedSel):hint(`${t('定时检查关于内容|Scheduled About check|概要定期確認')}：${String(about.schedule||'off')==='daily'?t('每天（只通知不自动发布）|Daily (notify only)|毎日（通知のみ）'):t('关闭|Off|オフ')}`)
  )

  // --- Card 2: Version & Update Notice (ADM-08, UPD-04, UPD-05, UPD-07, X-27) ---
  const curVerStr=`${String(build.version||'0.0.0-dev')}${build.build?` (${String(build.build)})`:''}`
  const latest=(upd.latest&&typeof upd.latest==='object'&&Object.keys(upd.latest).length?upd.latest:null) as Data|null
  const updStatus=String(upd.status||'never')
  const updTag=updStatus==='available'
   ?h('span','stateTag warn poolTag',t('有新版本|Update available|新バージョンあり'))
   :updStatus==='latest'
    ?h('span','stateTag poolTag','✓ '+t('已是最新|Up to date|最新'))
    :updStatus==='repo_mismatch'||updStatus==='error'||updStatus==='offline'
     ?h('span','stateTag bad poolTag',t('检查受阻|Check issue|確認不可'))
     :h('span','stateTag unknown poolTag',t(updStatus==='no_release'?'尚无正式版|No release yet|正式版なし':updStatus==='rate_limited'?'限流等待|Rate limited|制限中':'尚未检查|Not checked|未確認'))

  const checkUpdBtn=canEdit?btn('检查更新|Check for updates|更新を確認',()=>runAction('/admin/repo/updates/check','POST',{},'版本检查完成|Update check completed|更新確認が完了しました','check-updates'),'primary'):null
  if(checkUpdBtn){
   checkUpdBtn.dataset.repoFocus='check-updates'
   if(isMismatch||isRateLimited)checkUpdBtn.disabled=true
  }

  const updSchedSel=canEdit?select('updateCheckSchedule',{
   off:'关闭（默认，仅手动检查）|Off (default, manual only)|オフ（既定・手動のみ）',
   daily:'每天检查一次（只检查不下载）|Daily (check only, never downloads)|毎日1回（確認のみ・ダウンロードなし）',
   weekly:'每周检查一次（只检查不下载）|Weekly (check only, never downloads)|毎週1回（確認のみ・ダウンロードなし）'
  },String(upd.schedule||'off')):null
  if(updSchedSel){
   updSchedSel.dataset.repoFocus='update-sched'
   updSchedSel.setAttribute('aria-label',t('定时检查更新|Scheduled update check|更新の定期確認'))
   if(isMismatch)updSchedSel.disabled=true
   updSchedSel.onchange=()=>{void runAction('/admin/repo/schedules','PATCH',{updateCheckSchedule:updSchedSel.value},'已更新软件更新检查计划|Update check schedule saved|更新確認スケジュールを保存しました','update-sched').catch(e=>{updSchedSel.value=String(upd.schedule||'off');fail(e)})}
  }

  let releaseBox:HTMLElement|null=null
  if(latest&&latest.tag){
   const relLink=h('a','',`${String(latest.tag)} (GitHub) ↗`)
   relLink.href=String(latest.htmlUrl||repoUrl)
   relLink.target='_blank';relLink.rel='noopener noreferrer nofollow'
   relLink.setAttribute('aria-label',`${String(latest.tag)} (GitHub)（${t('在新窗口打开|Opens in new window|新しいウィンドウで開く')}）`)
   let notesDetails:HTMLElement|null=null
   if(canEdit&&typeof latest.notes==='string'&&latest.notes.trim()){
    const det=h('details','legalHistoryDetails')
    const detSum=h('summary','',t('查看发行说明（原文，程序内安全排版，不加载图片）|View release notes (verbatim, safely formatted in-app, no images)|リリースノートを表示（原文・安全整形・画像非表示）'))
    det.append(detSum)
    det.addEventListener('keydown',e=>{
     if(e.key==='Escape'&&det.open){e.preventDefault();e.stopPropagation();det.open=false;detSum.focus()}
    })
    const rendered=pagesMod.markdownWithStats(String(latest.notes),undefined,undefined,{relativeRepoBase:`${repoUrl}/blob/${String(latest.tag)}/`})
    const inner=h('div','stack',rendered.el)
    if(latest.notesTruncated===true){
     inner.append(h('p','muted wrap',t('发行说明超过 256 KB 显示上限，已在段落边界截断；完整说明请前往上方 GitHub 发布页查看。|Release notes exceeded 256 KB and were truncated at a paragraph boundary; open the GitHub link above for the full notes.|リリースノートは256 KB上限のため段落境界で省略しました。全文は上の GitHub ページをご覧ください。')))
    }
    det.append(inner)
    notesDetails=det
   }
   releaseBox=h('div','siteReadOnlyBox stack',
    row(h('strong','',`${t('最高正式版本|Latest stable release|最新正式版')}：${String(latest.tag)}`),latest.publishedAt?h('small','muted',date(String(latest.publishedAt))):null,relLink),
    latest.name&&String(latest.name)!==String(latest.tag)?h('small','muted wrap',String(latest.name)):null,
    h('p','envNotice wrap',t('当前版本尚未配置离线更新签名公钥（X-27 待用户决定密钥生成、保管与轮换方案），按 UPD-05 仅展示发行说明与版本提示，不提供安装包拉取，亦不自动下载、执行程序或修改服务器部署。|Offline update signing public keys are not configured yet (X-27 pending user decision on key custody and rotation). Per UPD-05, only release notes and version notices are shown; package pull, auto-download, execution, and automatic deployment are disabled.|オフライン更新署名公開鍵が未設定（X-27 未決）のため、UPD-05 に従いリリースノートと通知のみ表示します。自動ダウンロード・実行・自動デプロイは行いません。')),
    notesDetails
   )
  }

  const updateCard=card(
   row(
    title('版本与更新提示|Version & update notice|バージョンと更新通知'),
    updTag
   ),
   isMismatch?h('p','error wrap',t('官方仓库身份异常期间已停用更新检查。|Update checks are disabled while official repository identity check is failing.|公式リポジトリ確認エラー中は更新確認を停止しています。')):null,
   h('div','siteReadOnlyBox stack',
    row(h('strong','',`${t('当前运行版本|Running version|現在のバージョン')}：${curVerStr}`),h('small','muted',`${String(build.os||'linux')}/${String(build.arch||'amd64')} · ${String(build.license||'AGPL-3.0-only')}`)),
    h('p','wrap',updateStatusText(updStatus,latest,curVerStr,retryAt)),
    upd.checkedAt?h('small','muted',`${t('上次检查时间|Last checked|前回確認')}：${date(String(upd.checkedAt))}`):null,
    upd.error&&!isMismatch?h('small','error wrap',String(upd.error)):null
   ),
   canEdit?row(checkUpdBtn):null,
   releaseBox,
   updSchedSel?field('定时检查更新（默认关；只检查并通知超级管理员，不下载不安装）|Scheduled update check (off by default; checks and notifies superadmins only — never downloads or installs)|更新の定期確認（既定オフ・確認と通知のみ・自動ダウンロードや適用なし）',updSchedSel):hint(`${t('定时检查更新|Scheduled update check|更新定期確認')}：${String(upd.schedule||'off')==='daily'?t('每天|Daily|毎日'):String(upd.schedule||'off')==='weekly'?t('每周|Weekly|毎週'):t('关闭|Off|オフ')}`),
   hint('本系统不具备容器控制权限，不自动替换镜像、迁移数据库或重启服务；正式升级请按部署文档在服务器手动完成。|This app has no container control permissions and never replaces images, migrates databases, or restarts services automatically; upgrades are performed manually on the server.|本システムは自動アップグレードや再起動を行いません。更新はサーバー上で手動実施してください。')
  )

  host.replaceChildren(aboutCard,updateCard)
 }

 const [data,pagesMod]=await Promise.all([api<Data>('/admin/repo','GET',undefined,signal),lazyChunk(()=>import('./pages'))])
 if(!signal?.aborted)renderData(data,pagesMod)
 return host
}
