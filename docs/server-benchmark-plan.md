<!-- SPDX-License-Identifier: AGPL-3.0-only -->

# X-08 服务器实测方案（P0 第 5 步，待逐条确认）

| 项目 | 内容 |
|---|---|
| 状态 | **草案第 1 稿，待审。没有批准，一条命令都没有运行过** |
| 整理日期 | 2026-12-27（UTC） |
| 起草 | Claude Opus 5.6（文档与主审） |
| 依据 | 《开发规划》v0.27 §5.5、§6 P0 第 5 步；《需求基线》B1.19 的 X-08、X-12、X-19、ACC-11、LNK-04、MED-03、MED-04、STO-02、STO-03、STO-04、STO-10、DR-04、BD-16；[版本矩阵](version-matrix.md)的 VM-04；[技术验证报告](technical-verification.md) |
| 用途 | 给用户逐条看、逐条同意或退回。**看过不等于批准** |

规划和基线不在本仓库里，引用时写编号并摘录原文。标记：【原文】规划或基线写明；【建议】本文提出，等用户确认；【推算】按数字算出，没有测过。

## 1. 先看结论

1. 第 5 步要测五件事：**两块盘的速度和计数方式、登录密码的计算耗时、SHA-256 单核速度、FFmpeg 只换封装、FFmpeg 转码 720p**。只有第一件是测盘。
2. 默认方案只写两个指定的空目录，只用本次新建的普通文件。最多占用 SSD 5 GiB、HDD 12 GiB。
3. fio 部分的累计写入上限是 SSD 25 GiB、HDD 45.5 GiB，最长约 1 小时 58 分。全部做完，建议留 4 小时。
4. **目录、机器用途和时段都空着。没有填写，命令会停下来。**
5. 登录接口、组提交和缩略图**还没有实现**，本文不写它们的命令。
6. fio 只能说明盘有多快，**不能证明**小文件 ≥50 个/秒或缩略图首屏 ≤1.5 秒。这两项要另做端到端测试。
7. P0 第 3、4、5 步现在都没有通过。本文不改变这一点。

## 2. 原文要求

| 出处 | 【原文】 |
|---|---|
| 规划 §6 P0 第 5 步 | “用 fio 测两块盘在不同块大小下的 IOPS 和吞吐，确认‘IO 上限’的计数方式；测 argon2id 参数下的登录耗时；测 SHA-256 的单核速度；测 FFmpeg 只换封装和完整转码 720p 的速度。据此确定块大小、并发流数、IOPS 预算和转码默认值” |
| 规划 §5.5.8 | “4 KiB 随机读写、1 MiB 和 4 MiB 顺序读写、混合负载” |
| X-08 | “命令和测试目录先经用户确认，只在指定空目录写测试文件，测完删除” |
| X-12 | “Go 标准库在 Zen 2 上使用 SHA 指令”，“若较慢，评估汇编实现库；上传吞吐以实测为准” |
| X-19 | “能否加盘”，上限“按盘还是按整机计数”，“随 X-08 一起询问厂商并实测” |
| VM-04 | 分享密码的 argon2id 参数在“19 MiB、2 次，或 16 MiB、3 次；并行都是 1”里选，“实测后定” |

**数字的来历**

| 数字 | 是什么 |
|---|---|
| SSD 2000、HDD 100 | 规划记下的厂商上限。单位和计数方式都没有核实 |
| 85 | 规划给 HDD 定的默认预算，等于 100 减去留给系统的 15。**不是测出来的** |
| 80 | 技术验证报告按试验写法推算的组提交用量。**不是测出来的** |
| 单核每秒 1 GB 以上、单次哈希约 100 至 200 毫秒 | 规划的预计。**不是测出来的，也不是验收标准** |

## 3. 开始之前必须填的

任何一格空着，都不开始。**真实路径、主机地址和账号不写进本仓库。**

| 项目 | 填写 | 说明 |
|---|---|---|
| 机器用途 | 待确认 | 测试机或生产机。**生产机上已有用户数据时，不建议做第 6 节** |
| 日期和时段 | 待确认 | 【建议】没有备份、没有用户使用，连续 4 小时 |
| 现场负责人 | 待确认 | 全程看着，能随时停下 |
| SSD 测试目录 | 待填，现场填 | 本次新建的空目录，权限 700，属于运行测试的普通账号 |
| HDD 测试目录 | 待填，现场填 | 同上，要在另一块盘上 |
| 两个目录所在的挂载点 | 待填，现场填 | 用来核对没有写错盘 |

| 边界 | SSD | HDD | 依据 |
|---|---|---|---|
| 测试目录最多占用 | 5 GiB | 12 GiB | 【建议】 |
| 用满以后至少还剩 | 24 GB | 整盘的 15% | 【原文】DR-04 低于 24 GB 进入预保护；STO-03 使用率超过 85% 告警 |
| 文件系统 | ext4 或 XFS | ext4 或 XFS | 【建议】其他类型先停下 |

**工具**：fio、argon2 命令行工具、FFmpeg（带 libx264 和 HEVC 解码）。缺哪个就跳过哪一节。**本方案不包含安装**，要装须另外同意。这些工具只供测试，不进产品镜像。fio 仅 GPL-2.0，见[依赖许可清单](dependency-licenses.md)；argon2 命令行工具不在清单里，它的说明写着 CC0 或 Apache-2.0。

## 4. 保护办法

### 4.1 不做的事

- 不写裸设备，不挂载、不卸载、不格式化，不改内核参数，不改磁盘设置。
- 不用 root，不用 `sudo`，不停止或重启任何服务。
- 不用通配符或递归删除，只停止自己启动的命令。
- 不联网，不访问已有的用户文件、数据库和备份目录。
- **不清空整台机器的页缓存**，见第 10 节。

### 4.2 公用设置和检查

以下命令供 Bash 使用，都放在同一个终端里。第一段的空格由现场负责人填写。

```bash
umask 077
export LC_ALL=C

X08_SSD_DIR=''   # 待填：SSD 测试目录
X08_SSD_MNT=''   # 待填：它所在的挂载点
X08_HDD_DIR=''   # 待填：HDD 测试目录
X08_HDD_MNT=''   # 待填：它所在的挂载点
X08_H264_SHA=''  # 待填：换封装样本的 SHA-256
X08_HEVC_SHA=''  # 待填：转码样本的 SHA-256

X08_GIB=$((1024 * 1024 * 1024))
X08_ID_SSD=''
X08_ID_HDD=''
X08_HALT=''      # 出错后会自动变成 1
```

```bash
# 出错就锁住，后面的测试命令都不再运行
x08_stop() { X08_HALT=1; printf '停止：%s\n' "$1" >&2; return 1; }

# 核对一个目录：填写、权限、归属、挂载点、文件系统
x08_path() {
  local d="$1" m="$2"
  [ -n "$d" ] && [ -n "$m" ] || { x08_stop '目录或挂载点没有填写'; return 1; }
  case "$d$m" in *[!A-Za-z0-9/._-]*) x08_stop '路径里有不允许的字符'; return 1 ;; esac
  [ "$(id -u)" -ne 0 ] || { x08_stop '不要用 root'; return 1; }
  [ -d "$d" ] && [ ! -L "$d" ] || { x08_stop '目录不存在或是链接'; return 1; }
  [ "$(realpath -e -- "$d")" = "$d" ] || { x08_stop '目录不是完整的真实路径'; return 1; }
  [ "$d" != "$m" ] || { x08_stop '不能直接用挂载点'; return 1; }
  [ "$(stat -c '%u %a' -- "$d")" = "$(id -u) 700" ] || { x08_stop '归属或权限不对'; return 1; }
  [ "$(findmnt -n -o TARGET -T "$d")" = "$m" ] || { x08_stop '挂载点不符'; return 1; }
  case "$(findmnt -n -o FSTYPE -T "$d")" in
    ext4 | xfs) ;;
    *) x08_stop '文件系统不是 ext4 或 XFS'; return 1 ;;
  esac
}

x08_paths() {
  x08_path "$X08_SSD_DIR" "$X08_SSD_MNT" || return 1
  x08_path "$X08_HDD_DIR" "$X08_HDD_MNT" || return 1
  [ "$X08_HDD_MNT" != '/' ] || { x08_stop 'HDD 目录落在系统盘上'; return 1; }
  [ "$(stat -c %d -- "$X08_SSD_DIR")" != "$(stat -c %d -- "$X08_HDD_DIR")" ] ||
    { x08_stop '两个目录在同一个文件系统'; return 1; }
}

# 核对空间：目录 占用上限 用满后至少剩余
x08_room() {
  local used avail
  used="$(du -s -x -B1 -- "$1" | cut -f1)" || return 1
  avail="$(df --output=avail -B1 -- "$1" | tail -n 1 | tr -d ' ')" || return 1
  [ -n "$used" ] && [ -n "$avail" ] || { x08_stop '读不到空间数字'; return 1; }
  [ "$used" -le "$2" ] || { x08_stop '测试目录超过占用上限'; return 1; }
  [ $((avail - ($2 - used))) -ge "$3" ] || { x08_stop '剩余空间不够'; return 1; }
}

# 每条命令之前都要通过
x08_gate() {
  local total
  [ -z "$X08_HALT" ] || { x08_stop '前面出过错，还没有查明'; return 1; }
  x08_paths || return 1
  total="$(df --output=size -B1 -- "$X08_HDD_DIR" | tail -n 1 | tr -d ' ')" || return 1
  [ -n "$total" ] || { x08_stop '读不到 HDD 大小'; return 1; }
  x08_room "$X08_SSD_DIR" $((5 * X08_GIB)) 24000000000 || return 1
  x08_room "$X08_HDD_DIR" $((12 * X08_GIB)) $((total * 15 / 100)) || return 1
}

# 只在最开始用一次：两个目录必须是空的
x08_empty() {
  local d
  x08_gate || return 1
  for d in "$X08_SSD_DIR" "$X08_HDD_DIR"; do
    [ -z "$(find "$d" -mindepth 1 -maxdepth 1 -print -quit)" ] ||
      { x08_stop '目录里已经有文件'; return 1; }
  done
  echo '两个目录都通过检查'
}

x08_absent() { [ ! -e "$1" ] && [ ! -L "$1" ] || { x08_stop '同名文件已经存在'; return 1; }; }
```

- **影响**：只定义检查，不写盘。
- 出过错就会锁住。查明原因、现场负责人同意后，才能手动运行 `X08_HALT=''` 解锁。清理命令不受锁影响。
- 两个目录在不同的文件系统，**不等于在两块盘上**。要用第 5 节的 `lsblk` 人工核对。
- 检查和写入之间还有很短的空隙。目录只属于测试账号、权限为 700，就是为了不让别人在这时插入文件。

## 5. 第一步：只读记录环境

```bash
x08_empty
```

```bash
uname -srm
nproc
lscpu
free -b
cat /proc/loadavg
swapon --show
lsblk -o NAME,TYPE,SIZE,ROTA,SCHED,MOUNTPOINTS
findmnt -n -o SOURCE,FSTYPE,OPTIONS -T "$X08_SSD_DIR"
findmnt -n -o SOURCE,FSTYPE,OPTIONS -T "$X08_HDD_DIR"
fio --version
ffmpeg -version
```

- **目的**：记下 CPU、内存、文件系统和工具版本，确认两个目录在两块盘上。
- **影响**：只读，几秒钟。
- **注意**：输出里有设备名和路径，**原样输出不能公开**。虚拟机的 `ROTA` 不一定准，要结合厂商说明。
- **往下做的条件**：两个目录在不同的盘；机器空闲；没有其他重要任务在跑。

## 6. 第二步：测盘

### 6.1 怎样减少缓存的影响

| 办法 | 作用 |
|---|---|
| 先用随机数据把测试文件写满 | 读到的是真的写过的内容，不是空洞；也避免被压缩或去重 |
| `--direct=1` | 绕过本机的页缓存 |
| `--randrepeat=0` | 每轮读的位置都不同 |
| `--invalidate=0` | 默认方案不清任何缓存。直接读写本来就不经过页缓存 |
| 每组之间停 15 秒，各做 3 轮 | 看结果是否稳定 |
| 另做一次 5 分钟的长时间读 | 看有没有“开头快、后来慢”的突发额度 |

**挡不住的**：厂商宿主机和磁盘控制器的缓存。所以结果只写“在这台虚拟机里看到的速度”。

### 6.2 建立测试文件

fio 有一个危险的地方：文件比 `--size` 小时，**它会先删掉再重建**（fio 3.43 源码 `filesetup.c`）。所以先用 `dd` 把文件写到准确的大小。每次运行 fio 前后，都核对大小和文件编号。

```bash
x08_pick() {
  case "$1" in
    ssd) X08_F="$X08_SSD_DIR/x08-fio-ssd.bin"; X08_N=$((4 * X08_GIB)); X08_I="$X08_ID_SSD" ;;
    hdd) X08_F="$X08_HDD_DIR/x08-fio-hdd.bin"; X08_N=$((8 * X08_GIB)); X08_I="$X08_ID_HDD" ;;
    *) x08_stop '只能写 ssd 或 hdd'; return 1 ;;
  esac
}

# 仍是本次建立的那个文件，大小没有变
x08_same() {
  x08_pick "$1" || return 1
  [ -n "$X08_I" ] && [ -f "$X08_F" ] && [ ! -L "$X08_F" ] &&
    [ "$(stat -c '%u %h %s %d:%i' -- "$X08_F")" = "$(id -u) 1 $X08_N $X08_I" ] ||
    { x08_stop '测试文件不对'; return 1; }
}

x08_make() {
  local id sec=600
  [ "$1" != hdd ] || sec=900
  x08_gate && x08_pick "$1" && x08_absent "$X08_F" || return 1
  timeout --foreground 60 dd if=/dev/urandom of="$X08_F" bs=1M count=256 \
    iflag=fullblock oflag=direct conv=excl,fsync || { x08_stop '前 256 MiB 没有写完'; return 1; }
  timeout --foreground "$sec" dd if=/dev/urandom of="$X08_F" bs=1M count=$((X08_N / 1048576 - 256)) seek=256 \
    iflag=fullblock oflag=direct conv=nocreat,notrunc,fsync || { x08_stop '测试文件没有写完'; return 1; }
  id="$(stat -c '%d:%i' -- "$X08_F")" || return 1
  if [ "$1" = ssd ]; then X08_ID_SSD="$id"; else X08_ID_HDD="$id"; fi
  x08_same "$1"
}
```

```bash
x08_make ssd
x08_make hdd
```

- **影响**：SSD 写 4 GiB，最长 11 分钟；HDD 写 8 GiB，最长 16 分钟。
- `conv=excl` 遇到同名文件就失败，不会覆盖。
- **停下来看**：前 256 MiB 在 60 秒内写不完，说明速度不到约 4.3 MiB/s。很可能大块写入被拆开计数，后面的组都会很慢，先不要继续。

### 6.3 fio 的公用写法

```bash
X08_FIO=(--ioengine=libaio --direct=1 --invalidate=0 --allow_file_create=0
  --numjobs=1 --randrepeat=0 --refill_buffers --max_latency=30s
  --percentile_list=50:95:99 --output-format=json --eta=never)

# 编号 盘 方式 块大小 队列 读写总量 最长秒数 其他参数
x08_fio() {
  local id="$1" disk="$2" rw="$3" bs="$4" qd="$5" io="$6" sec="$7" out ro=()
  shift 7
  x08_gate && x08_same "$disk" || return 1
  out="$X08_SSD_DIR/x08-$id.json"
  x08_absent "$out" || return 1
  case "$rw" in
    read | randread) ro=(--readonly) ;;
    write | randwrite | randrw) ;;
    *) x08_stop '不允许的读写方式'; return 1 ;;
  esac
  fio "${ro[@]}" --name="$id" --filename="$X08_F" --size="$X08_N" \
    --io_size="$io" --runtime="$sec" --rw="$rw" --bs="$bs" --iodepth="$qd" \
    "${X08_FIO[@]}" "$@" --output="$out" || { x08_stop "$id 出错"; return 1; }
  x08_same "$disk" || return 1
  sleep 15
}
```

| 参数 | 意思 |
|---|---|
| `--io_size` 和 `--runtime` | 总量和时间，**先到哪个就停**。写入量因此有上限 |
| `--iodepth` | 同时发出的读写数。1 看单次有多快；32 看上限在哪里；4 接近几路大文件 |
| `--max_latency=30s` | 有一次读写超过 30 秒就报错退出。大块的组因此停下，本身就是“可能被拆开计数”的线索，要记下来 |
| `--readonly` | 读的组加上它，防止误写 |
| `--allow_file_create=0` | 文件不存在就报错，不新建 |

**限速**：正式组不限速，因为要找到上限。先跑两条限速的试探，确认命令和延迟都正常，再跑正式组。

```bash
x08_fio H00 hdd randread 4k 1 64M 30 --rate_iops=20
x08_fio S00 ssd randread 4k 1 64M 30 --rate_iops=200
```

- **影响**：只读，各最长 30 秒，每盘最多读 64 MiB。

### 6.4 HDD 各组

每组最长 60 秒。先把 `r` 设为 1，逐条运行；看过结果，再设为 2 和 3。

```bash
r=1
x08_fio "H01-r$r" hdd read      4k 1  256M 60
x08_fio "H02-r$r" hdd randread  4k 1  256M 60
x08_fio "H03-r$r" hdd randread  4k 32 256M 60
x08_fio "H04-r$r" hdd read      1M 4  8G   60
x08_fio "H05-r$r" hdd read      4M 4  8G   60
x08_fio "H06-r$r" hdd randread  4M 8  8G   60
x08_fio "H07-r$r" hdd randwrite 4k 1  256M 60
x08_fio "H08-r$r" hdd randwrite 4k 32 256M 60
x08_fio "H09-r$r" hdd write     1M 4  4G   60
x08_fio "H10-r$r" hdd write     4M 4  4G   60
x08_fio "H11-r$r" hdd randrw    1M 4  4G   60 --rwmixread=70
```

三轮都做完后，再做一次长时间读：

```bash
x08_fio H12 hdd randread 4k 32 2G 300
```

| 编号 | 目的 | 每轮最多写入 |
|---|---|---|
| H01 | 【建议】4 KiB 顺序读。用来分清是机械盘本身慢，还是有次数上限 | 0 |
| H02、H03 | 【原文】4 KiB 随机读，单个和 32 个 | 0 |
| H04、H05 | 【原文】1 MiB、4 MiB 顺序读 | 0 |
| H06 | 【建议】8 个 4 MiB 随机读，近似 8 路下载 | 0 |
| H07、H08 | 【原文】4 KiB 随机写，单个和 32 个 | 各 256 MiB |
| H09、H10 | 【原文】1 MiB、4 MiB 顺序写 | 各 4 GiB |
| H11 | 【原文】混合负载。七成读、三成写和 1 MiB 是【建议】 | 4 GiB，按全部是写来算 |
| H12 | 【建议】连续 5 分钟，看突发额度 | 0，只做一次 |

**影响**：运行期间 HDD 会被占满，同机的其他程序会明显变慢。

### 6.5 SSD 各组

```bash
r=1
x08_fio "S01-r$r" ssd randread  4k 1  2G 60
x08_fio "S02-r$r" ssd randread  4k 32 2G 60
x08_fio "S03-r$r" ssd read      1M 4  8G 60
x08_fio "S04-r$r" ssd read      4M 4  8G 60
x08_fio "S05-r$r" ssd randwrite 4k 1  1G 60
x08_fio "S06-r$r" ssd randwrite 4k 32 1G 60
x08_fio "S07-r$r" ssd write     1M 4  2G 60
x08_fio "S08-r$r" ssd write     4M 4  2G 60
x08_fio "S09-r$r" ssd randrw    4k 8  1G 60 --rwmixread=70
```

三轮都做完后：

```bash
x08_fio S10 ssd randread 4k 32 4G 300
```

| 编号 | 目的 | 每轮最多写入 |
|---|---|---|
| S01、S02 | 【原文】4 KiB 随机读 | 0 |
| S03、S04 | 【原文】1 MiB、4 MiB 顺序读 | 0 |
| S05、S06 | 【原文】4 KiB 随机写 | 各 1 GiB |
| S07、S08 | 【原文】1 MiB、4 MiB 顺序写 | 各 2 GiB |
| S09 | 【原文】混合负载。七成读、三成写和 4 KiB 是【建议】，接近数据库 | 1 GiB，按全部是写来算 |
| S10 | 【建议】连续 5 分钟，只做一次 | 0 |

**影响**：系统和数据库也在这块盘上，运行期间整台机器可能变慢。写入会消耗少量 SSD 寿命。

SSD 很快时会提前读写完总量，不到 60 秒就结束，这是正常的。

### 6.6 两块盘一起读（X-19）

```bash
x08_both() {
  local out="$X08_SSD_DIR/x08-C01-r$1.json" fs ns fh nh
  x08_gate && x08_same ssd || return 1
  fs="$X08_F"; ns="$X08_N"
  x08_same hdd || return 1
  fh="$X08_F"; nh="$X08_N"
  x08_absent "$out" || return 1
  fio --readonly --name=global "${X08_FIO[@]}" --exitall_on_error \
    --rw=randread --bs=4k --iodepth=32 --runtime=60 \
    --name=ssd --filename="$fs" --size="$ns" --io_size=2G \
    --name=hdd --filename="$fh" --size="$nh" --io_size=256M \
    --output="$out" || { x08_stop 'C01 出错'; return 1; }
  x08_same ssd && x08_same hdd || return 1
  sleep 15
}
x08_both 1
```

- 看过结果，再运行 `x08_both 2` 和 `x08_both 3`。
- **目的**：和 S02、H03 比较，看两块盘是否共用一个上限。
- **影响**：只读，每轮最长 60 秒，两块盘同时繁忙。如果 SSD 提前读完，只比较两边都在读的那一段。
- **局限**：只有一块 HDD 时，**测不出两块 HDD 之间怎样计数**。

### 6.7 占用、写入量和时间

【推算】

| 项目 | SSD | HDD |
|---|---|---|
| 测试文件，也就是 fio 的最大占用 | 4 GiB，另加很小的结果文件 | 8 GiB |
| 建立文件写入 | 4 GiB | 8 GiB |
| 每轮最多写入 | 1+1+2+2+1 = 7 GiB | 0.25+0.25+4+4+4 = 12.5 GiB |
| 三轮最多写入 | 21 GiB | 37.5 GiB |
| **累计写入上限** | **25 GiB** | **45.5 GiB** |
| 建立文件最长 | 11 分钟 | 16 分钟 |
| 三轮最长，含每组后的 15 秒 | 9 组×75 秒×3 = 33.75 分钟 | 11 组×75 秒×3 = 41.25 分钟 |
| 限速试探和长时间读 | 6 分钟 | 6 分钟 |
| 合计最长 | 50.75 分钟 | 63.25 分钟 |

加上两盘同读的 3.75 分钟，fio 部分最长约 118 分钟。真实读写量以 fio 的输出为准。文件系统自身的记录不在上表里，数量很小。

### 6.8 结果表

每组取三轮的中位数，同时写最小和最大值。

“盘收到的次数”取自 fio 结果里 `disk_util` 的 `read_ios` 和 `write_ios`。本机内核也会把大块拆成几个请求，所以它可能比 fio 发出的次数多。它包含同一块盘上其他程序的读写。

| 编号 | 每秒次数 | 每秒 MB | 盘收到的次数 | 延迟 50% / 95% / 99% | 三轮最小至最大 | 备注 |
|---|---|---|---|---|---|---|
| H01 至 H12，每组一行 | 待测 | 待测 | 待测 | 待测 | 待测 | |
| S01 至 S10，每组一行 | 待测 | 待测 | 待测 | 待测 | 待测 | |
| C01，两盘各一行 | 待测 | 待测 | 待测 | 待测 | 待测 | |

【建议】三轮相差超过 20% 就标“不稳定”，查明原因再决定是否重测，不挑好看的数字。

### 6.9 怎样判断计数方式

先看每种情况下应该看到什么【推算】：

| 如果上限是 100 次/秒 | 4 KiB | 1 MiB | 4 MiB |
|---|---|---|---|
| 一次读写算一次 | 100 次，约 0.41 MB/s | 100 次，约 105 MB/s | 100 次，约 419 MB/s，机械盘自己多半先到顶 |
| 按 4 KiB 拆开算 | 100 次，约 0.41 MB/s | 约 0.39 次，约 0.41 MB/s | 约 0.1 次，约 0.41 MB/s |

| 看到的现象 | 说明 |
|---|---|
| H01 和 H03 都在 100 附近 | 很可能有次数上限 |
| H01 远高于 100，H03 在 100 附近 | 更像机械盘找位置慢，不是厂商的次数上限 |
| 4 KiB 到了上限，1 MiB 的次数也差不多 | 1 MiB 以内没有拆开 |
| 1 MiB 的次数只有上限的几分之一 | 可能按别的大小拆开。用上限除以 1 MiB 的次数，大约就是拆成几份；再和“盘收到的次数”比，看是不是本机内核拆的 |
| 1 MiB 和 4 MiB 的 MB/s 几乎一样 | 可能是流量上限、磁盘本身的极限，或者被拆开。**只靠 fio 分不清** |
| H12、S10 比三轮的结果明显低 | 有突发额度，预算按长时间的数字定 |
| 两盘同读时，两边都比单独读明显低 | 可能共用上限，也可能是 CPU 或宿主机造成的 |

这些都是线索。**最后要和厂商的书面答复对上。** 对不上时，按 X-19 的【原文】保守处理：全部本地池合计 ≤85 IOPS。

## 7. 第三步：登录密码的计算耗时

### 7.1 能测什么

登录接口还没有实现，所以**现在测不出真正的登录耗时**，也没有命令可写。现在只能用 argon2 的命令行工具，比较各组参数在这台机器上要算多久。

- 它是 C 语言写的，产品计划用 Go，**两者的速度不能互相代替**。
- 它只用来初选。参数定稿要等 Go 版本写好，在同一台机器上重测。
- 只用下面写死的假密码和假盐，不碰任何真实账号。

### 7.2 命令

```bash
# 次数 内存KiB：连做 20 次，每次打印一个秒数
x08_argon() {
  local i
  for i in $(seq 20); do
    printf '%s' 'x08-synthetic-password' |
      argon2 'x08-synthetic-salt' -id -t "$1" -k "$2" -p 1 -l 32 |
      awk '/seconds/ {print $1}'
  done
}
x08_argon 3 65536
x08_argon 2 16384
x08_argon 2 19456
x08_argon 3 16384
```

```bash
# 两个同时算，连做 10 次，打印每次的总时间
x08_argon_two() {
  local i TIMEFORMAT=%R
  for i in $(seq 10); do
    time {
      printf '%s' 'x08-synthetic-password' | argon2 'x08-synthetic-salt' -id -t 3 -k 65536 -p 1 -l 32 >/dev/null &
      printf '%s' 'x08-synthetic-password' | argon2 'x08-synthetic-salt' -id -t 3 -k 65536 -p 1 -l 32 >/dev/null &
      wait
    }
  done
}
x08_argon_two
```

- **影响**：不写盘。第一段占 1 个核心，内存最多约 64 MiB；第二段占满 2 个核心，内存最多约 128 MiB。预计各在一两分钟以内【推算】。
- `-k` 按 KiB 填内存。它在官方源码里有，说明页没有列出；工具不认识它就停下。
- 工具打印的是 **CPU 时间**，不是等待时间。它算完后还会再核对一次，所以第二段的总时间大约包含**两次**计算。

### 7.3 结果和影响

| 用途 | 参数 | 来历 | 中位数 | 第 95 百分位 |
|---|---|---|---|---|
| 登录密码 | 64 MiB、3 次、并行 1 | 【原文】ACC-11 的初始参数 | 待测 | 待测 |
| 分享密码，基线写法 | 16 MiB、2 次、并行 1 | 【原文】LNK-04；基线没有写并行度 | 待测 | 待测 |
| 分享密码，方案一 | 19 MiB、2 次、并行 1 | VM-04 | 待测 | 待测 |
| 分享密码，方案二 | 16 MiB、3 次、并行 1 | VM-04 | 待测 | 待测 |
| 登录密码，两个同时算 | 64 MiB、3 次、并行 1 | 【原文】同时最多 2 个 | 待测 | 只有 10 次，改记最大值 |

- 登录参数如果远超规划预计的 100 至 200 毫秒，由用户决定接受更慢还是降低参数。降低时不能低于 OWASP 的最低组合，见版本矩阵 3.3。
- 分享密码的基线写法达不到 OWASP 的任何一组。**就算它最快，也不能只凭速度选它。** VM-04 由用户决定。
- 真正的登录耗时等 P1 做好登录后再测：只用本机新建的假账号，从提交到返回，记中位数和第 95 百分位；分别测 1 个、2 个同时登录，再看第 3 个排队多久。

## 8. 第四步：SHA-256 单核速度

用 Go 1.27.5 标准库自带的测试，不另写代码。**在开发机上编译**，目标服务器不用装 Go：

```bash
CGO_ENABLED=0 go test -c -trimpath -o x08-sha256.test crypto/sha256
sha256sum x08-sha256.test
```

把文件放进 SSD 测试目录，核对摘要后运行：

```bash
x08_gate && taskset -c 1 "$X08_SSD_DIR/x08-sha256.test" -test.run='^$' \
  -test.bench='^BenchmarkHash(8K|1M)$/^New$' -test.benchtime=10s -test.count=5 -test.cpu=1

x08_gate && GODEBUG=cpu.sha=off taskset -c 1 "$X08_SSD_DIR/x08-sha256.test" -test.run='^$' \
  -test.bench='^BenchmarkHash(8K|1M)$/^New$' -test.benchtime=10s -test.count=5 -test.cpu=1
```

- **目的**：第一条测正常速度。第二条关掉 CPU 的 SHA 指令，只作对照。第一条明显更快，就说明标准库用上了 SHA 指令，这正是 X-12 要问的。
- **影响**：占 1 个核心，两条合计约 4 至 6 分钟【推算】，不写盘。`cpu.sha=off` 只影响这一个进程。
- 目录不允许执行程序时停下，不改挂载设置。

| 组 | 8 KiB | 1 MiB | 说明 |
|---|---|---|---|
| 正常 | 待测 | 待测 | 5 次的中位数，单位 MB/s |
| 关掉 SHA 指令 | 待测 | 待测 | 只作对照 |

**影响什么**：结果高于磁盘的顺序写速度和上传带宽，哈希就不会拖慢上传。低于它们，按 X-12【原文】“评估汇编实现库”。这个数字只是纯计算，不含读盘和网络。

## 9. 第五步：FFmpeg

### 9.1 样本

样本在**开发机**上合成，不用任何真实视频。然后放进 HDD 测试目录，并把摘要填进 4.2。

```bash
ffmpeg -nostdin -hide_banner -n \
  -f lavfi -i 'testsrc2=size=1920x1080:rate=30' -f lavfi -i 'sine=frequency=440:sample_rate=48000' \
  -t 600 -vf 'noise=alls=20:allf=t,format=yuv420p' \
  -c:v libx264 -preset veryfast -g 60 -b:v 8M -maxrate 8M -bufsize 16M \
  -c:a aac -b:a 128k x08-h264.mkv

ffmpeg -nostdin -hide_banner -n \
  -f lavfi -i 'testsrc2=size=1920x1080:rate=30' -f lavfi -i 'sine=frequency=440:sample_rate=48000' \
  -t 60 -vf 'noise=alls=20:allf=t,format=yuv420p' \
  -c:v libx265 -preset veryfast -g 60 -b:v 6M -maxrate 6M -bufsize 12M \
  -c:a aac -b:a 128k x08-hevc.mkv

sha256sum x08-h264.mkv x08-hevc.mkv
```

| 样本 | 内容 | 大小【推算】 |
|---|---|---|
| `x08-h264.mkv` | 1080p、30 帧、10 分钟、约 8 Mbps、H.264 加 AAC | 约 610 MB |
| `x08-hevc.mkv` | 1080p、30 帧、1 分钟、约 6 Mbps、HEVC 加 AAC | 约 46 MB |

码率、长度和画面都是【建议】。合成画面和真实视频的编码难度不同，所以转码结果只能作参考。

### 9.2 命令

```bash
x08_sample() {
  [ -n "$2" ] || { x08_stop '样本摘要没有填写'; return 1; }
  [ -f "$1" ] && [ ! -L "$1" ] && [ "$(stat -c '%u %h' -- "$1")" = "$(id -u) 1" ] ||
    { x08_stop '样本文件不对'; return 1; }
  [ "$(stat -c %s -- "$1")" -le "$X08_GIB" ] || { x08_stop '样本太大'; return 1; }
  [ "$(sha256sum -- "$1" | cut -d' ' -f1)" = "$2" ] || { x08_stop '样本摘要不符'; return 1; }
}

# 只换封装。参数是第几轮
x08_remux() {
  local in="$X08_HDD_DIR/x08-h264.mkv" out="$X08_HDD_DIR/x08-remux-r$1"
  x08_gate && x08_sample "$in" "$X08_H264_SHA" || return 1
  x08_absent "$out.ts" && x08_absent "$out.m3u8" && x08_absent "$out.m3u8.tmp" || return 1
  (
    ulimit -f 1048576 || exit 1
    TMPDIR="$X08_HDD_DIR" timeout --foreground 300 nice -n 19 taskset -c 1 \
      ffmpeg -nostdin -hide_banner -n -benchmark -i "$in" -map 0:v:0 -map 0:a:0 -c copy \
      -f hls -hls_time 6 -hls_playlist_type vod -hls_flags single_file \
      -hls_segment_filename "$out.ts" "$out.m3u8"
  ) || { x08_stop '换封装出错'; return 1; }
}

# 转码 720p。参数是编码预设、第几轮
x08_720p() {
  local in="$X08_HDD_DIR/x08-hevc.mkv" out="$X08_HDD_DIR/x08-720p-$1-r$2.mp4"
  case "$1" in veryfast | superfast) ;; *) x08_stop '不允许的预设'; return 1 ;; esac
  x08_gate && x08_sample "$in" "$X08_HEVC_SHA" && x08_absent "$out" || return 1
  (
    ulimit -f 1048576 || exit 1
    TMPDIR="$X08_HDD_DIR" timeout --foreground 300 nice -n 19 taskset -c 1 \
      ffmpeg -nostdin -hide_banner -n -benchmark -filter_threads 1 -threads 1 -i "$in" \
      -map 0:v:0 -map 0:a:0 -vf scale=-2:720 -c:v libx264 -preset "$1" -crf 23 -threads 1 \
      -c:a aac -b:a 128k "$out"
  ) || { x08_stop '转码出错'; return 1; }
}
```

每轮结束，记下结果，删掉输出，再做下一轮。`x08_rm` 见第 12 节，要先定义。

```bash
r=1
x08_remux "$r"
x08_rm "$X08_HDD_DIR/x08-remux-r$r.ts"
x08_rm "$X08_HDD_DIR/x08-remux-r$r.m3u8"
x08_720p veryfast "$r"
x08_rm "$X08_HDD_DIR/x08-720p-veryfast-r$r.mp4"
x08_720p superfast "$r"
x08_rm "$X08_HDD_DIR/x08-720p-superfast-r$r.mp4"
```

- 看过结果，再把 `r` 设为 2 和 3。
- **影响**：只写 HDD 测试目录。换封装每轮约写 0.65 GB，转码每轮更少。单个文件最大 1 GiB，单次最长 5 分钟，9 次合计最长 45 分钟。占 1 个核心，优先级最低。
- **占用**：样本约 0.7 GB 加一份输出。和 8 GiB 的 fio 文件放在一起，仍低于 12 GiB 的上限。
- **和正式做法的差别**：正式产品会生成许多约 6 秒的小分片。这里用 `single_file` 合成一个文件，方便逐个清理，所以没有测到新建许多小文件的开销。
- **缓存**：核对样本摘要时，内容已经读进内存。所以换封装测的是**内存里有缓存时的速度**，不是从 HDD 冷读。冷读的上限另看第 6 节的顺序读。CPU 时间不受这个影响。
- 转码出错或没有 libx264，就记“未测”，不换别的编码器代替。

### 9.3 结果和影响

`-benchmark` 会打印 `utime`、`stime`、`rtime` 和最大内存。

| 项目 | 用时 | 视频时长 ÷ 用时 | CPU 占用 | 最大内存 | 输出大小 |
|---|---|---|---|---|---|
| 换封装，3 轮中位数 | 待测 | 待测 | 待测 | 待测 | 待测 |
| 720p，`veryfast` | 待测 | 待测 | 待测 | 待测 | 待测 |
| 720p，`superfast` | 待测 | 待测 | 待测 | 待测 | 待测 |

CPU 占用按（`utime`＋`stime`）÷ `rtime` 算。

- 【原文】MED-03.1 要求换封装 CPU ≤30%、首段 ≤10 秒，在 P4 验收。**这里的结果只作参考，不能算通过。** 有缓存时读盘几乎不等待，CPU 占用会偏高。
- 【原文】MED-04 规定完整转码**默认关闭**，开启后最高 720p、1 个核心、同时 1 个。结果只用来选预设，以及估算“预计 X 分钟后可播放”，**不会因为速度快就自动改成默认开启**。
- 最大内存接近 1 GB 时，要重新看 STO-10 给 FFmpeg 的上限。

## 10. 不在默认方案里：清缓存

下面几项都**没有批准**，本文也不写执行步骤。

| 办法 | 影响范围 | 什么时候才需要 |
|---|---|---|
| 只请系统丢掉本次测试文件的缓存 | 本次的文件 | 想测换封装的冷读速度 |
| 清空整台机器的页缓存 | **整台机器**，所有服务都会变慢一阵，要管理员权限 | 缩略图冷启动首屏的正式测试 |
| 重启机器 | 整台机器 | 不建议 |

缩略图功能还没有实现，所以现在不需要后两项。

## 11. 什么时候必须停

| 情况 | 怎么办 |
|---|---|
| 任何一条检查打印“停止” | 不往下做，先查原因。不改检查条件来绕过 |
| fio 报错，或一次读写超过 30 秒 | 停下。不加大时限重跑 |
| 测试文件的大小或编号变了 | 停下，两个目录都不再写入 |
| 系统日志出现磁盘错误，或文件系统变成只读 | 全部停止，通知用户和厂商 |
| 其他服务变慢、报错，或有用户开始使用 | 停下，另约时段 |
| 剩余空间低于第 3 节的边界 | 停下，只清理本次的文件 |
| 厂商告警、限流，或提示违反使用规则 | 停下，等用户决定 |
| 到了约定的结束时间 | 停下，没做的组记“未测” |

在运行测试的终端里按 `Ctrl+C`，只会停止当前这条命令。**不要按程序名批量结束进程。**

## 12. 清理

先把数字抄进结果表并核对，再清理。只删写明名字的文件，逐个检查。

```bash
x08_rm() {
  local p="$1"
  x08_paths || return 1
  [ -e "$p" ] || [ -L "$p" ] || return 0
  case "$(dirname -- "$p")" in
    "$X08_SSD_DIR" | "$X08_HDD_DIR") ;;
    *) x08_stop '不在测试目录里'; return 1 ;;
  esac
  case "$(basename -- "$p")" in x08-?*) ;; *) x08_stop '不是本次的文件名'; return 1 ;; esac
  [ -f "$p" ] && [ ! -L "$p" ] && [ "$(stat -c '%u %h' -- "$p")" = "$(id -u) 1" ] ||
    { x08_stop '不是本次的普通文件'; return 1; }
  rm -- "$p"
}
```

```bash
x08_clean() {
  local r id
  for r in 1 2 3; do
    for id in H01 H02 H03 H04 H05 H06 H07 H08 H09 H10 H11 S01 S02 S03 S04 S05 S06 S07 S08 S09 C01; do
      x08_rm "$X08_SSD_DIR/x08-$id-r$r.json" || return 1
    done
    for id in "remux-r$r.ts" "remux-r$r.m3u8" "remux-r$r.m3u8.tmp" \
      "720p-veryfast-r$r.mp4" "720p-superfast-r$r.mp4"; do
      x08_rm "$X08_HDD_DIR/x08-$id" || return 1
    done
  done
  for id in H00 H12 S00 S10; do x08_rm "$X08_SSD_DIR/x08-$id.json" || return 1; done
  x08_rm "$X08_SSD_DIR/x08-sha256.test" || return 1
  x08_rm "$X08_SSD_DIR/x08-fio-ssd.bin" || return 1
  x08_rm "$X08_HDD_DIR/x08-h264.mkv" || return 1
  x08_rm "$X08_HDD_DIR/x08-hevc.mkv" || return 1
  x08_rm "$X08_HDD_DIR/x08-fio-hdd.bin" || return 1
  find "$X08_SSD_DIR" "$X08_HDD_DIR" -mindepth 1 -print
}
x08_clean
```

- **影响**：删除最多 67 个结果文件、2 个 fio 文件、2 个样本、1 个测试程序和没删完的输出。最后一行只列出剩下的，不删除。
- 正常应当什么都不列出。有不认识的文件就留着，查明再说。
- 两个空目录由用户自己处理。
- fio 的结果文件里有完整路径，**不要公开原文件**，只公开第 6 至 9 节的结果表。

## 13. 结果用来定什么

| 要定的 | 主要看 | 【建议】的办法 | 谁决定 |
|---|---|---|---|
| 读写块大小，现为 4 MiB | H04、H05、H09、H10 | 4 MiB 明显比 1 MiB 快就保持；差不多就选小的，省内存 | 用户 |
| 大文件流数，现为 8 路 | H05、H06、H11 | 8 路时延迟过高，就减少路数。最后要用真正的下载来测 | 用户 |
| HDD 预算，现为 85 | H01、H03、H12、厂商答复 | 按长时间的上限，留出和现在同样的 15%。**还要等组提交测试才能定稿** | 用户 |
| SSD 的使用 | S02、S06、S09、S10 | 远低于 2000 时，重新看数据库设置 | 用户 |
| 多盘怎样分预算 | C01、厂商答复 | 没有答复就保持合计 85 | 用户 |
| 登录和分享密码的参数 | 第 7 节，以及以后的 Go 版本 | 先满足安全底线，再看速度 | 用户，VM-04 |
| 是否换 SHA-256 的库 | 第 8 节 | 够快就保持标准库 | 用户 |
| 转码预设和预计时间 | 第 9 节 | 默认仍关闭 | 用户 |

规划【原文】写明 §5.5.1 的空间和 IOPS 预算要“按 fio 与组提交测试定稿”。只有 fio 结果，还不能定稿。

## 14. 不能用本方案代替的

| 项目 | 为什么 | 以后怎样测 |
|---|---|---|
| 小文件 ≥50 个/秒，HDD ≤85 IOPS | fio 没有接收、数据库、保护文件和回执 | 组提交原型做好后，用 2000 个 1 MiB 文件测。技术验证报告推算的 80 次/秒也要在那时核实 |
| 缩略图首屏 ≤1.5 秒 | fio 没有打包读取、网络和浏览器 | 缩略图功能做好后测，清缓存要另外同意 |
| 真正的登录耗时 | 登录还没有实现 | 见 7.3 |
| 1 TiB 文件、断电、写入追踪、容器挂载 | 属于第 4 步 | 见技术验证报告 |

达不到目标时按 BD-16 处理，不自动换成更低的备选数字。

## 15. 请厂商书面回答的问题

由用户自己询问，本文没有联系厂商。

1. SSD 的 2000 和 HDD 的 100，是每秒次数，还是流量？
2. 一次 1 MiB 或 4 MiB 的读写算几次？多大会被拆开？
3. 读和写分开算，还是合在一起算？有没有突发额度，能维持多久？
4. 上限按每块盘算，还是按整台机器算？能不能再加 HDD？加了以后上限怎样变？
5. 是否允许做本方案第 6 节这样的测试？有没有时段或用量限制？

## 16. 最少需要用户确认的内容

每一项单独回答“同意”“不同意”或写明修改。没有回答就算没有同意。

| # | 请确认 | 答复 |
|---|---|---|
| 1 | 机器是测试机还是生产机，能否接受测试期间变慢 | 待填 |
| 2 | 日期、开始和结束时间、现场负责人 | 待填 |
| 3 | SSD 和 HDD 各一个空目录。只需回复“已准备好”，路径不要写进仓库 | 待填 |
| 4 | 占用上限：SSD 5 GiB、HDD 12 GiB | 待填 |
| 5 | fio 累计写入上限：SSD 25 GiB、HDD 45.5 GiB | 待填 |
| 6 | 第 6 节的 fio 命令：读、写、混合、两盘同读，可以分别同意 | 待填 |
| 7 | 第 7 节的 argon2 初选，只用假密码 | 待填 |
| 8 | 第 8 节的 SHA-256 测试 | 待填 |
| 9 | 第 9 节的换封装和 720p 转码，只用合成视频 | 待填 |
| 10 | 缺少的工具是否允许安装，由谁安装 | 待填 |
| 11 | 第 12 节的清理名单 | 待填 |
| 12 | 是否先等厂商答复再测 | 待填 |

清缓存、组提交、缩略图和真实登录都不在这次确认里。

## 17. 核对方法和来源

- 本文的命令**全部没有运行过**，只做了语法检查和人工核对。第一次运行仍可能因为工具版本不同而报错。
- fio：[3.43 版说明](https://github.com/axboe/fio/blob/fio-3.43/HOWTO.rst)、[文件建立的源码](https://github.com/axboe/fio/blob/fio-3.43/filesetup.c)、[读写总量的源码](https://github.com/axboe/fio/blob/fio-3.43/backend.c)。服务器上的版本不同时，先对照说明。
- argon2：[说明](https://github.com/P-H-C/phc-winner-argon2/blob/20190702/README.md)、[命令行源码](https://github.com/P-H-C/phc-winner-argon2/blob/20190702/src/run.c)。
- SHA-256：Go 1.27.5 标准库的 [`sha256_test.go`](https://github.com/golang/go/blob/go1.27.5/src/crypto/sha256/sha256_test.go)。
- FFmpeg：[8.0.1 版命令说明](https://github.com/FFmpeg/FFmpeg/blob/n8.0.1/doc/ffmpeg.texi)、[封装说明](https://github.com/FFmpeg/FFmpeg/blob/n8.0.1/doc/muxers.texi)。
- `dd`：[GNU coreutils 9.5 说明](https://github.com/coreutils/coreutils/blob/v9.5/doc/coreutils.texi)。系统带的是其他实现时，先确认支持 `excl`、`nocreat` 和 `direct`。

## 18. 评审记录

| 角色 | 结论 | 日期 |
|---|---|---|
| 起草和主审（Claude Opus 5.6） | 草案第 1 稿。同一方起草和复核，不能代替独立评审 | 2026-12-27 |
| 编码方（GPT-6.3-Astra） | 待填 | |
| 用户 | 待填，见第 16 节 | |

## 19. 修订记录

- 2026-12-27 第 1 稿：初稿。只写方案，没有访问服务器或厂商，没有运行命令，没有修改其他文件。
