# NasVital（EmmcGuard）—— NAS 系统盘寿命、主机负载与硬盘健康实时监控面板

面向普通 NAS 用户的轻量级只读硬件监控仪表盘（单 Go 二进制 + 零构建原生前端，支持 `linux/amd64` 与 `linux/arm64`）。将晦涩的 Linux 内核 JEDEC eMMC 寿命寄存器（`life_time` / `pre_eol_info`）、写入统计、主机系统负载以及 NVMe / SATA 物理硬盘 SMART 信息，汇聚为一个开箱即用、支持秒级实时刷新的中文 Web 仪表盘。

![NasVital 监控面板预览](docs/forum-kit/images/01-cover.png)

## 核心能力

- **eMMC 系统盘健康与全平台系统盘适配**：原生解析 `/sys/block/mmcblk*/device/life_time`（高速缓存 `Type A` 与主存 `Type B`）、`pre_eol_info` 及真实 JEDEC `manfid` 厂商字典与公开芯片手册参考库（标注「手册参考」，未收录型号诚实显示「硬件未上报」）；同时兼容极空间 Z423 等 BayHub PCIe-NVMe 桥接双 eMMC、Z425 等无 SMART 透传桥接 eMMC（通过 `ext4_lifetime` 保守估算）以及飞牛/群晖/通用 Linux 的 NVMe / SATA 系统盘；内置理性分级机制（`life_time` 超标称但 `EOL 0x01` 仍正常时温和提示「超出标称」而非恐慌红牌，真正高危告警严格锚定 `EOL 0x03` / `SMART` 关键故障）。
- **ext4 历史累计写入与写入元凶定位（分区挂载 + 系统盘/用户盘分流排行 + 活跃文件）**：所有 ext4 系统盘均可查看跨重启「历史累计」写入总账（`/sys/fs/ext4/<dev>/lifetime_write_kbytes` + 主力可写分区超级块 `s_mkfs_time` 建盘时间）；按自然日持久化全盘每日写入（`/data/daily_io.json`，支持 `30/90/180/365 天`）；写入排行（实时 / 今日 / 本月 / 总累计）默认聚焦「系统盘 (eMMC)」，并与「用户硬盘」「全部」清晰分流，精确识别容器绑定挂载与极空间 `/zspace/applications` 应用进程，避免将存储池或网盘下载误判为系统盘损耗。
- **独立主机实时负载、独立温区折叠与真实 PWM 风扇仪表**：只读采集 CPU 总占用 / 用户态 / 系统 / 磁盘等待占比、系统排队负荷（含核数压力翻译）、运行时长、内存文件缓存与交换区、宿主机物理网卡上下行吞吐；温度传感器与风扇转速拆分为独立模块，支持多核及重复 CPU 封装温区智能排序折叠（≥65°C 高温永不折叠）及基于内核 `hwmon` 真实 PWM 占空比评级的 7 叶风扇动效仪表。
- **独立物理磁盘 SMART 体检、休眠保护与 USB 外接盘防复位避让**：NVMe / SATA 固态盘展示已用寿命百分比、备用块、累计写入及通电/异常断电/CRC 遥测（开启「剩余寿命年限估算」后可结合写入推算参考服役时长与 TBW）；机械硬盘展示服役时长、启停/磁头加载计数（`04/0C/C1`）、坏扇区（`05/C5/C6/C7`）及近 7 天坏道增量监测（`/data/disk_smart_daily.json`）；默认启用机械盘 `-n standby`（同步跳过 `drivetemp`）、**默认跳过 USB 外接盘 SMART 轮询（防 UAS/NVMe 桥接硬盘盒被 SMART 命令打超时复位）**，内置单盘 SMART 超时 24 小时自动熔断与按盘符/型号手动排除规则。
- **内置密码登录防护与防误导设计**：v0.4.1 起内置本地 PBKDF2-SHA256（21 万次）+ HMAC-SHA256 `HttpOnly` 会话认证、单 IP 与全局双层指数防爆破锁定（防 Docker bridge 伪造代理头绕过、拒绝将 CGNAT 视为可信反代、登出吊销跨重启持久化）、严格 CSP 与防搜索引擎收录响应头、本地登录审计日志及「一键下线其他设备」，支持免重启重置密码及首次部署 15 秒必读免责声明门控；「剩余寿命年限估算」**默认关闭且主屏零诱导入口**（仅隐藏于「设置 → 监测告警」，开启前强制 20 秒大白话阅读倒计时确认，无足够长期历史基线须满 24 小时解锁，首两周平滑融合长期历史基线并自动过滤单日系统更新高写尖峰）。
- **极致轻量化、4 分类配置中心与一键脱敏体检海报**：固定内存窗口（长期常驻堆内存约 `1~3 MB`）、无人浏览自动省电降频与默认静默轮询日志；设置弹窗按「访问安全 / 监测告警 / 存储性能 / 体检报告」4 分类组织，支持持久化配置 4 档主机等效耐写基准（`500× / 1000× / 1500× / 3000×`）、数据保留时长（`30/90/180/365 天`）、落盘合并周期、各项阈值与脱敏选项（`/data/settings.json`）；一键导出自动脱敏（基于标准库 `netip.ParseAddr` 精准隐去全形态 IPv4/IPv6、MAC、主机名、硬盘型号尾段编号、个人账号/手机号路径与序列号）的 **黑金典藏 / 瓷白画报手机长图海报 PNG** 及 Markdown / JSON 诊断报告。
- **长期磨损日历与深浅主题**：90 天每日状态热力图、12 个月磨损档位统计、健康事件流，内置 4 套高对比度深浅配色主题（黑金香槟 / 轻简青绿 × 深色 / 浅色）。

## 快速部署（Docker Compose）

支持极空间、飞牛、群晖、威联通及通用 Linux 主机。镜像已发布于 Docker Hub：`666uos/nasvital:latest`（支持 `linux/amd64`、`linux/arm64`），以下模板默认配置国内加速源 `docker.1ms.run/666uos/nasvital:latest`（海外或代理环境可直接改为官方地址）。

新建目录 `NasVital` 及子目录 `data`，保存以下 `docker-compose.yml` 后启动：

```yaml
services:
  nasvital:
    # 默认使用国内加速源拉取；海外或已配代理环境可直接写 666uos/nasvital:latest（切勿拼接 registry-1.docker.io/ 前缀）
    image: docker.1ms.run/666uos/nasvital:latest
    container_name: NasVital
    # 首次调试可暂改为 "no" 避免异常循环重启，确认稳定后改为 unless-stopped 实现开机自启
    restart: unless-stopped
    network_mode: bridge
    pid: host
    ports:
      - "15688:5000"
    volumes:
      # 极空间等 NAS 请将左边的 ./data 替换为通过“查询路径”复制的 data 绝对路径
      - ./data:/data
    environment:
      - TZ=Asia/Shanghai
      - EMMCGUARD_INTERVAL=5m
      - EMMCGUARD_RETAIN=4320h
    privileged: true
```

启动后在同一局域网浏览器访问：`http://你的NAS局域网IP:15688`

> - **无需手动挂载 `/sys` 或 `/proc`**：Linux 容器默认自带只读内核视图，程序会自动读取；避免部分 NAS（如极空间）Compose 表单拦截 `/sys` 挂载路径。
> - **`pid: host`**：用于在 `bridge` 网络模式下读取宿主机物理网卡实时上下行吞吐、真实挂载信息与活跃写入进程。
> - **`privileged: true`（可选）**：用于允许容器内只读采集 1）NVMe / SATA / 桥接 eMMC 硬盘 SMART 详情；2）宿主机进程写入排行与活跃文件路径（`/proc/<pid>/io`）；3）ext4 超级块建盘时间。若不希望开启特权模式，可移除此行。应用按实际暴露的内核和硬件读数采集，权限不足或无法核对的指标显示缺测。
> - **登录安全与远程反代建议**：全新部署首次打开须创建管理员账号密码（8 位以上含字母与数字，本地 PBKDF2 哈希存储于 `/data/auth.json`，如仅局域网自用可在登录后前往「设置 → 访问安全」关闭）；老版本保留 `/data` 升级默认不打断既有免密局域网访问，可在设置页按需开启。如需反代公网访问，请保持密码防护开启并配置 HTTPS，亦可在首次部署时通过 `EMMCGUARD_AUTH_USER` / `EMMCGUARD_AUTH_PASS` 预置初始账号消除初始化空窗（生效后请移除明文变量）。忘记密码可在映射的 `/data` 目录免重启新建空文件或空文件夹 `RESET_PASSWORD`（或直接删 `auth.json`），或临时加 `EMMCGUARD_RESET_AUTH=true` 启动一次，历史监测数据不受影响。
> - 极空间图形化图文步骤详见 [极空间 Docker Compose 部署说明](docs/DEPLOY-ZSPACE.md)。

## 环境变量与启动参数

| 环境变量 | CLI 参数 | 默认值 | 说明 |
| --- | --- | --- | --- |
| `EMMCGUARD_LISTEN` | `-listen` | `:5000` | HTTP 服务监听地址（默认 `:5000` 双栈同时监听 IPv4 与 IPv6） |
| `EMMCGUARD_INTERVAL` | `-interval` | `5m` | eMMC 寄存器与物理盘 SMART 巡检周期（支持 `10s`~`24h`） |
| `EMMCGUARD_RETAIN` | `-retain` | `4320h` | 历史数据默认保留时长（180 天；首次在页面「设置」保存后会由 `settings.json` 接管） |
| `EMMCGUARD_MINGAP` | `-mingap` | `1h` | 同设备两次历史样本落盘最小间隔（可在「设置」中调整） |
| `EMMCGUARD_SYSROOT` | `-sysroot` | `/sys` | Linux sysfs 根目录，可指定宿主机挂载路径；指向不存在的目录时自动回退 `/sys`，路径存在但内容不完整时显示缺测 |
| `EMMCGUARD_PROCROOT` | `-procroot` | `/proc` | Linux procfs 根目录，可指定宿主机挂载路径；指向不存在的目录时自动回退 `/proc`，路径存在但内容不完整时显示缺测 |
| `EMMCGUARD_DATA` | `-data` | `/data` | 历史数据与配置文件持久化目录 |
| `EMMCGUARD_AUTH_USER` | *(无 CLI)* | *(空)* | 可选：全新部署首次启动预置管理员用户名（需与 `EMMCGUARD_AUTH_PASS` 同配，防公网初始化空窗；已设密码时不覆盖，生效后建议移除） |
| `EMMCGUARD_AUTH_PASS` | *(无 CLI)* | *(空)* | 可选：全新部署首次启动预置管理员密码（8~128 位含字母与数字且禁弱口令；生效后建议移除明文变量） |
| `EMMCGUARD_RESET_AUTH` | `-reset-auth` | `false` | 启动时强制清空密码并回到首次建号页（不影响历史数据，用完请关闭；免重启可在 `/data` 新建空文件/空文件夹 `RESET_PASSWORD` 或删 `auth.json`） |
| `EMMCGUARD_DOCKER_STATS_SOCKET` | *(无 CLI)* | *(空)* | 可选：Docker 统计 API 的 Unix 套接字绝对路径（默认关闭，要求 API 1.41 或更新版本） |
| `EMMCGUARD_DEMO` | `-demo` | `false` | 启动本地演示模式（不读取真实硬件，仅用于 UI 预览与开发测试） |

演示归档独立保存在 `demo-history/`。如果检测到旧版演示记录曾写入真实数据目录，原始归档文件保留，新的真实归档从 `collected-history/` 开始；来源明确的原生 eMMC（`mmcblk0`、`mmcblk1` 等）旧日记录会一次性恢复到真实归档，跳过演示设备、身份冲突项和已有日期，不重复导入。旧版主机历史缺少采集来源标识，新版从 `host-telemetry-v2/` 开始累计，保留旧文件。网卡吞吐采用 PID 1 的网卡计数，网卡标识不可核对时显示缺测。若在 OrbStack 运行，Linux 采集范围是虚拟机暴露的设备和传感器。

### 容器流量采集（可选）

可在单独的测试部署中将 `EMMCGUARD_DOCKER_STATS_SOCKET` 指向已有的 Docker Unix 套接字。NasVital 仅发送读取 Docker API 版本、容器清单、配置和统计信息的 `GET` 请求。原始 Docker 套接字本身拥有管理权限，建议使用仅开放这些 API 的只读代理。演示模式使用虚构数据，不连接套接字。

每五分钟读取一次容器网卡累计收发字节，最多保留 30 天的查询历史。统计包含局域网和容器之间的流量。采样时发现使用宿主网络或共享网络命名空间的容器会被排除。两次采样之间短暂运行的共享容器可能未被检测，其流量可能计入命名空间所属容器。计数器重置、重启或采样缺失会留下覆盖空档。统计按 Docker 容器 ID 汇总，更名会延续同一容器的记录。同名容器按短 ID 区分，早期仅保存名称的记录单独标记。

`today` 从服务所在时区的零点起算。统计仅计入完整落在查询时段内的采样区间，跨越边界时 API 会返回 `boundary_skipped: true`。

## 端口、镜像拉取与常见问题排障

- **端口冲突**：将 `"15688:5000"` 冒号左侧的 `15688` 改为任意空闲端口，右侧 `5000` 保持不变。
- **拉取报错 `registry-1.docker.io ... connection refused` 或超时**：建议默认使用国内加速源 `docker.1ms.run/666uos/nasvital:latest`；若使用官方地址 `666uos/nasvital:latest`，**切勿手动添加 `registry-1.docker.io/` 前缀**（否则会绕过 NAS 内置镜像加速源直连海外节点），并在 NAS Docker 设置中检查加速源或代理配置。
- **日志显示正在监听，但浏览器提示 `ERR_CONNECTION_REFUSED`（拒绝连接）**：
  1. **端口填错**：容器内部监听 `5000`，默认配置对宿主机暴露的是冒号左侧映射端口 **`15688`**，浏览器请访问 `http://<NAS_IP>:15688` 而非 `:5000`；
  2. **容器尚未正常跑起**：确认容器处于「运行中」而非反复重启（极空间常见原因为 `./data` 未替换为真实绝对路径或 `15688` 端口被占用）；
  3. **协议误写 `https://`**：直连 NAS 局域网 IP 必须使用 `http://`（只有自行套了反向代理且配好证书时才用 `https://`）；
  4. **网段或防火墙拦截**：确认访问设备与 NAS 在同一局域网，关闭系统/浏览器代理后重试。
- **IPv6 内网或公网访问说明**：容器内置 `:5000` 默认双栈监听 IPv4/IPv6；在支持 IPv6 端口映射的宿主机上可通过 `http://[你的NAS_IPv6]:15688` 访问。部分 NAS 的 Docker `bridge` 网络默认未启用 IPv6 转发，若 `http://[IPv6]:15688` 连不通，推荐使用支持双栈监听的反向代理转发至 `127.0.0.1:15688`（公网务必配 HTTPS 并保持密码登录开启），或改用 `network_mode: host` 搭配 `EMMCGUARD_LISTEN=:15688`（若宿主机安全规则放行）。
- **刚买的新机为何显示「ext4 分区建盘约几百天」**：该天数读取自系统主力分区 ext4 超级块的 `s_mkfs_time`（分区格式化或厂商母盘系统镜像构建时间），经常早于整机购买或首次激活日期，**不代表通电时长，更不是二手翻新机**（原生 eMMC「芯片生产年月」同理来自芯片 CID 出厂记录）。
- **外接 USB 硬盘为何显示「USB 避让」**：v0.4.2 起默认开启「跳过 USB 外接盘 SMART 轮询」，防止部分 UAS/NVMe 硬盘盒因 SMART 命令超时掉盘复位（仍保留容量与实时读写）；确认硬盘盒稳定支持透传可在「设置 → 监测告警」关闭，单盘超时仍会自动熔断 24 小时。

## 本地开发与构建

需要 Go 1.25+，前端采用零构建原生 HTML/CSS/JS 并通过 `//go:embed` 打入单一二进制：

```bash
# 语法与静态检查 + 全量竞态测试
node --check web/assets/js/app.js && node --check web/assets/js/report-poster.js
go vet ./...
go test -race -count=1 ./...

# 本地编译并在演示模式下预览界面（不读取真实硬件）
go build -o emmcguard ./cmd/emmcguard
./emmcguard -demo -listen 127.0.0.1:15699 -data /tmp/nasvital-demo

# 多架构 Docker 镜像构建
docker buildx build --platform linux/amd64,linux/arm64 \
  --build-arg VERSION=0.4.6 -t yourname/nasvital:0.4.6 --push .
```

## 技术原理简述

eMMC 芯片按 JEDEC 标准维护两个与寿命相关的 EXT_CSD 寄存器，Linux 内核以只读 sysfs 文件暴露：

- `life_time`（`DEVICE_LIFE_TIME_EST_TYP_A/B`）：芯片自估磨损档位，`0x01 ~ 0x0A` 每档约对应 10% 已用寿命；`0x0B`（第 11 档）代表已超出厂商保守预估上限。A/B 分别对应 SLC 缓存与主存储区，面板取较差档位评估。
- `pre_eol_info`（`PRE_EOL_INFO`）：三级备用块预警（`0x01` 正常、`0x02` 警告 80%~90%、`0x03` 紧急 ≥90%）。不少主控在 `life_time` 达 `0x0B` 后备用块仍报告 `0x01`，此时面板以温和琥珀色「超出标称」理性提示而非制造恐慌；仅当固件触发 `EOL 0x03` 或 SMART 关键硬件告警时才升级为红色「高危告警 / 临近失效」。

## 免责声明

- 本工具为个人独立开发的免费开源只读监测软件，非任何 NAS 厂商官方应用。
- 面板展示的全部寄存器读数、SMART 指标、负载统计及「剩余预估可用时长」**仅供日常运维参考**，受主控固件、写放大系数、温度与负载波动影响存在客观误差，**不构成专业硬件检测或可靠性鉴定报告，亦不可作为设备厂商质保（RMA）、退换货或售后维权凭证**。
- 本软件无法修复或逆转物理存储介质磨损，发现高危或坏道告警请务必立即自行备份重要数据。项目按 MIT 协议以“现状”提供，开发者不对任何数据丢失或硬件故障承担责任。

## 许可

[MIT License](LICENSE)
