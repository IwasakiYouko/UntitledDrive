// SPDX-License-Identifier: AGPL-3.0-only
import type {Data} from './api'
import {card,div,h,row,t} from './ui'

type Target=[key:string,name:string,check:string]
type Group=[driver:string,name:string,plan:string,targets:Target[],notice?:string]
const disk='核对多盘挂载和整机读写上限。|Check multiple mounts and the host I/O limit.|複数のマウントとホスト全体の入出力上限を確認します。'
const smb='验证 SMB 3.0 及以上版本的加密连接。|Test encrypted connections with SMB 3.0 or later.|SMB 3.0 以降の暗号化接続を検証します。'
const rclone='固定 rclone 版本，单独验证此类远端。|Pin the rclone version and test this remote type separately.|rclone のバージョンを固定し、この接続先の種類を個別に検証します。'
const groups:Group[]=[
 ['local','本地文件系统|Local file systems|ローカルファイルシステム','v1.0',[
  ['xfs','XFS',disk],['ext4','ext4',disk]
 ],'本地 XFS 或 ext4 显示“未核”仅表示缺少联调证据。能否建池仍取决于本机条件和建池检查。|For local XFS or ext4, “Unconfirmed” only means integration evidence is missing. Pool creation depends on local conditions and the checks run during setup.|ローカルの XFS や ext4 の「未確認」は、連携テストの記録が確認できないことだけを示します。プールを作成できるかどうかは、このサーバーの環境と作成時のチェックで決まります。'],
 ['sftp','SFTP','v1.0',[
  ['openssh','OpenSSH','验证主机指纹和中断续传。|Verify host key fingerprints and resuming interrupted transfers.|ホスト鍵の指紋と中断後の転送再開を検証します。']
 ]],
 ['smb','SMB/CIFS（挂载）|SMB/CIFS (mounted)|SMB/CIFS（マウント）','v1.0',[
  ['samba','Samba',smb],['windows','Windows 共享|Windows shares|Windows 共有',smb]
 ]],
 ['nfs','NFS','v1.0',[
  ['nfsv4','NFSv4+','验证断线时各挂载互不影响。|Verify that a disconnected mount does not stall other mounts.|切断されたマウントが他のマウントに影響しないことを確認します。']
 ],'NFS 本身不加密。仅用于可信内网或加密隧道。|NFS itself is unencrypted. Use only on a trusted private network or through an encrypted tunnel.|NFS 自体は暗号化されません。信頼できる内部ネットワークまたは暗号化トンネルでのみ使用してください。'],
 ['s3','S3 兼容|S3 compatible|S3 互換','v1.0',[
  ['aws-s3','AWS S3','需要测试账号验证分段上传与取消。|A test account is needed to verify multipart uploads and cancellation.|テストアカウントでマルチパートアップロードとキャンセルの検証が必要です。'],
  ['minio','MinIO','固定版本后验证分段上传与取消。|Pin the version and test multipart uploads and cancellation.|バージョンを固定し、マルチパートアップロードとキャンセルを検証します。'],
  ['r2','Cloudflare R2','需要测试账号核实分段等长要求、数量和大小限制。|A test account is needed to check equal part sizes, part counts and size limits.|テストアカウントで各パートの等長要件、個数とサイズの制限を確認する必要があります。']
 ],'流量和请求可能收费，请查看服务商定价。清单外的 S3 服务未经验证。|Traffic and requests may incur charges. Check provider pricing. Unlisted S3 services are unverified.|通信量とリクエストに料金がかかる場合があります。提供元の料金をご確認ください。一覧にない S3 サービスは未検証です。'],
 ['node','自建存储节点|Self-hosted storage node|自前のストレージノード','v1.0',[
  ['node','UntitledDrive · Linux x86-64','需另一台主机验证断线续传。直连另需公网 HTTPS 地址和证书。|Test resuming after disconnection on a second host. Direct access also requires a public HTTPS address and certificate.|別のホストで切断後の転送再開を検証します。直接接続には公開 HTTPS アドレスと証明書も必要です。']
 ]],
 ['rclone','rclone','v1.1',[
  ['rclone-sftp','SFTP',rclone],['rclone-s3','S3 兼容|S3 compatible|S3 互換',rclone]
 ]],
 ['azure','Azure','v1.1',[
  ['azure','Azure Blob','需测试账号核实块数和单块大小限制。|Check block count and size limits with a test account.|テストアカウントでブロック数とブロックサイズの上限を確認します。']
 ]],
 ['ftps','FTPS','v1.2',[
  ['ftps','FTPS 服务端|FTPS servers|FTPS サーバー','需在两种服务端验证加密和续传。|Test encryption and resuming transfers on two server implementations.|2 種類のサーバーで暗号化と転送再開を検証します。']
 ]],
 ['gcs','Google Cloud','v1.2',[
  ['gcs','Google Cloud Storage','需测试账号核实访问、对象大小上限及续传会话时限。|Use a test account to check connectivity, object size limits and resume session lifetime.|テストアカウントで接続、オブジェクトサイズの上限と再開セッションの有効期間を確認します。']
 ]]
]

const note=(s:string)=>h('p','wrap',t(s))
function hasEvidence(record:Data){
 const {testedOn,peerVersion,scope}=record
 if(typeof testedOn!=='string'||!/^\d{4}-\d{2}-\d{2}$/.test(testedOn))return false
 const date=new Date(testedOn)
 return Number.isFinite(date.getTime())&&date.toISOString().slice(0,10)===testedOn&&
  [peerVersion,scope].every(v=>typeof v==='string'&&v.trim())
}
function targetRow([key,name,check]:Target,record?:Data){
 let label:string,detail:HTMLElement,tone='unknown'
 if(record?.status==='unreleased'){
  label='未开放|Not released|未提供'
  detail=div(note('本版本未包含此目标。|This target is not included in this release.|このバージョンには含まれていません。'),note(check))
 }else if(record?.status==='pending'){
  label='待联调|Integration pending|連携テスト待ち'
  tone='warn'
  detail=note(check)
 }else if(record?.status==='recheck'){
  label='待复验|Retest required|再検証待ち'
  tone='warn'
  detail=note('接口有重大变化，需重新验证。按准入要求，已有池可继续使用，复验通过前请勿新建同类池。|Major interface changes require retesting. Under the eligibility rules, existing pools may stay in use. Do not create new pools of this type until retesting passes.|仕様の大きな変更により再検証が必要です。利用条件上、既存のプールは引き続き使用できます。再検証に合格するまでは同種のプールを新規作成しないでください。')
 }else if(record?.status==='verified'&&hasEvidence(record)){
  label='已联调|Integration verified|連携テスト済み'
  tone=''
  detail=h('p','wrap',t('联调日期|Test date|検証日')+' '+record.testedOn+' · '+t('对方版本|Peer version|接続先バージョン')+' '+record.peerVersion+' · '+t('测试范围|Test coverage|検証範囲')+' '+record.scope)
 }else{
  label='未核|Unconfirmed|未確認'
  detail=div(note('缺少可核实的联调记录，请核对发布说明。|No verifiable integration record. Check the release notes.|確認できる連携テストの記録がありません。リリースノートをご確認ください。'),note(check))
 }
 return div(
  row(h('strong','wrap',t(name)),h('span','stateTag poolTag wrap '+tone,t(label))),
  detail,
  key==='minio'&&note('MinIO 社区版官方仓库已于 2026-04-25 归档，停止维护，仅提供源码。新部署建议选择其他方案。|The MinIO Community repository was archived on 2026-04-25. It is unmaintained and source-only. Choose an alternative for new deployments.|MinIO コミュニティ版の公式リポジトリは 2026-04-25 にアーカイブされ、保守が終了しました。ソースのみの提供です。新規導入には別の製品をおすすめします。')
 )
}

export function driverCatalog(items:Data[],records?:Data){
 return [
  note('本清单仅列出部分兼容目标。按准入要求，新建正式池只能使用已联调的目标。当前服务端不会拦截所有未联调的目标，请在建池前核对联调状态。|This list covers selected targets. Only verified targets qualify for new production pools. The server does not block every unverified target. Check the integration status before creating a pool.|この一覧は一部の接続先のみを掲載しています。運用ルール上、本番用プールの新規作成には連携テスト済みの接続先のみを使用できます。現在のサーバーでは未検証の接続先すべてを制限できないため、作成前に連携テストの状況をご確認ください。'),
  note('本机可选项按驱动统计。计划版本、本机配置或节点获批均不能证明联调通过。|Local choices are counted per driver. A planned release, a local configuration or node approval does not prove that integration tests passed.|このサーバーでの選択肢はドライバー別の件数です。予定バージョン、ローカル設定、ノードの承認はいずれも連携テスト合格の証明にはなりません。'),
  ...groups.map(([driver,name,plan,targets,notice])=>{
   const rows=items.filter(x=>x.driver===driver)
   const count=rows.length&&rows.every(x=>typeof x.available==='boolean'&&(!x.available||typeof x.id==='string'&&x.id.trim()))
    ?String(rows.filter(x=>x.available===true&&x.id).length):t('未核|Unconfirmed|未確認')
   return card(
    h('h3','wrap',t(name)),
    h('p','muted wrap',t('计划版本|Planned release|予定バージョン')+' '+plan+' · '+t('本机可选项|Local choices|このサーバーでの選択肢')+' '+count),
    notice&&note(notice),
    ...targets.map(target=>targetRow(target,records?.[target[0]]))
   )
  })
 ]
}
