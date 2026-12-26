<!-- SPDX-License-Identifier: AGPL-3.0-only -->

# UntitledDrive · P0 断点续传与同卷落盘

本地技术验证，范围为《开发规划》v0.27 §6 P0 第 4 步的一部分，对应《需求基线》B1.19 的 UPL-02、UPL-04、UPL-06。入口为 Go 自动测试。只操作新建的临时目录，无服务、账号或外部依赖。

## 本次验证结果

2026-12-26，Go 1.27.5，Linux amd64，项目所在的 ext4 文件系统。`gofmt -l p0/upload/*.go` 无输出，`go test -p 1 -count=1 -v ./p0/upload` 的 14 个顶层测试全部通过。最大文件样本为 4097 字节。实测包括 SHA-256 状态恢复、同卷预分配与追加、未确认尾部恢复、无覆盖改名，以及注入目录同步错误后的重试。

## 离线复现

使用 Go 1.27.5，先将其 `bin` 目录加入当前 shell 的 `PATH`。`go.mod` 使用 `go 1.27.5`。完整验证需要 Linux amd64，文件系统须支持 `flock`、`fallocate(FALLOC_FL_KEEP_SIZE)`、目录同步和 `renameat2(RENAME_NOREPLACE)`。其他平台只会选中哈希测试。从项目根目录执行以下 Bash 命令。临时文件、工具缓存和合成样本均限制在本项目内，退出子 shell 时删除。

```bash
(
  set -eu
  scratch=$(mktemp -d "$PWD/.p0-check.XXXXXXXX")
  trap 'rm -rf -- "$scratch"' EXIT
  export HOME="$scratch" TMPDIR="$scratch" GOCACHE="$scratch/build"
  export GOPATH="$scratch/gopath" GOTOOLCHAIN=local GOENV=off GOWORK=off
  export GOPROXY=off CGO_ENABLED=0
  go version
  go env GOOS GOARCH
  gofmt -l p0/upload/*.go
  go test -p 1 -count=1 -v ./p0/upload
)
```

预期 `gofmt -l` 无输出，测试以 `PASS` 和 `ok` 结束。在 Linux amd64 上还要确认日志包含 `TestRecoverUnconfirmedTail`、`TestRefuseOverwrite` 和 `TestRetryAfterRename`。不支持禁止覆盖改名时，文件测试应失败，不降级为可能覆盖的普通改名。

## 检查内容与判据

- `checkpoint.go` 用 `encoding.BinaryMarshaler` 保存 SHA-256 中间状态，由全新的 `sha256.New()` 经 `encoding.BinaryUnmarshaler` 恢复。续算只输入后缀。偏移和状态一起校验，不依赖标准库内部布局。
- `checkpoint_test.go` 对空串、`abc`、56 字节标准向量、265 字节二进制样本遍历 328 个分割点。每次续算须等于整文件 `sha256.Sum256`，整文件结果须匹配固定摘要。另测多次中断、空段、负数或错误偏移、缺失、位翻转、截断、扩展和错用 SHA-224 状态。

### UPL-02 暂存与恢复

1. 在测试私有目录以 `O_EXCL` 新建普通文件，持有原始文件句柄及非阻塞排他锁。按声明长度预留空间，空文件跳过。使用 `KEEP_SIZE` 并检查预留前后的逻辑长度，偏移只按实际确认的字节数计算。
2. 写入前缀后依次同步文件、同步所在目录，再交付检查点。预留空间不足、文件系统不支持预留或新建目录项同步失败都返回错误，不交付检查点。测试清理自建残留文件。
3. 恢复时检查当前会话确认的检查点校验值、后缀长度和续算结果。通过 `Lstat`、`SameFile` 和链接数确认暂存名仍指向独占的自建文件。长度必须介于确认偏移和声明长度之间。独立回读前缀，核对它与恢复出的前缀摘要一致。任一检查失败均保留原字节。
4. 仅在上述检查通过后，才把文件截断到确认偏移，丢弃未确认尾部。由于截断可能释放预留区，每次续写都重新预留剩余空间。重新预留失败时保留已确认前缀，不追加、不发布，下次重试仍须预留成功。

### UPL-06 改名与重试

追加后同步文件并回读核对摘要，使用同目录 `renameat2(RENAME_NOREPLACE)` 原子改名。目标已存在时拒绝发布。只有本次改名成功才在内存中记录改名结果和摘要，随后同步目录。

若最后一步失败，返回错误并保留目标。重试要求同一会话、同一检查点及摘要、暂存名消失，且目标仍是原句柄对应的单链接文件，长度和内容均一致。满足条件时只重做目录同步。即使字节相同，另一文件也不能冒充已发布目标。

`file_linux_amd64_test.go` 检查空文件、8 个断点、同步失败与目标冲突。`recovery_linux_amd64_test.go` 覆盖预留和目录同步错误、短文件、超长文件、受损前缀、过期检查点、链接与替换、排他锁、未确认尾部和改名后重入。空间不足和目录同步故障通过单个样本的函数注入模拟，不填满磁盘。

## 适用范围

仅用于同一进程内、路径稳定的私有目录，单写者串行操作，每个会话限制为 64 KiB。`flock` 是协作锁，前提是没有绕过锁的并发写入或目录替换。会话、确认记录、文件句柄和改名结果只保存在内存中，失去这些依据不能靠文件名或摘要接管其他文件。检查点可能包含原始尾块数据，不应记入日志。校验值只检测意外损坏，不能防伪。

SHA-256 续算只输入后缀。为验证小样本安全性，文件路径额外回读前缀和完成文件，尚未验证 UPL-02 的生产无重读目标。此处用 `File.Sync`，未验证 64 MiB 分段 `fdatasync`、数据库事务、跨进程或跨版本恢复、tus、真实断电、并发完成及 1 TiB 目标机表现。P0 和 P2 的验收门槛保持不变。

## 许可

自有软件采用 GNU Affero General Public License v3.0 only（`AGPL-3.0-only`，仅第 3 版）。版权人姓名待项目方确认。本地验证未引入第三方库，未改动官方仓库或 LICENSE。发布前仍须按 D57、X-28 和 X-37 核对正式声明、许可全文及对应源码方案。
