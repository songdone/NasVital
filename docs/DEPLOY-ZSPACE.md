# 极空间 NAS Docker Compose 部署指南

适用于支持 Docker 的极空间 x86 / ARM 机型，镜像已支持 `linux/amd64` 与 `linux/arm64` 双架构。

## 1. 新建项目与复制 data 路径

1. 在你常用的 Docker 目录下新建 `NasVital` 文件夹，并在其内部创建 `data` 子文件夹（用于持久化默认 180 天历史监测数据、面板配置、首次免责声明状态与本地加密登录配置 `auth.json`，更新镜像时请保留）。
2. 打开极空间 **Docker → Compose → 新增项目**：
   - **项目名称**：填写 `nasvital`
   - **存储位置**：点 **浏览** 选择 `NasVital`（项目根目录，而非里面的 `data`）
   - **复制数据路径**：点 **查询路径**，选中 `data` 文件夹并点 **复制路径**（通常形如 `/tmp/zfsv3/<存储池>/<你的账号>/data/Docker/NasVital/data`，以本机实际复制为准）
   - 保持勾选 **创建项目后立即启动**，不勾选「添加.env」与「所有合规文件夹添加最大读写权限」。

![极空间创建项目表单填法](forum-kit/images/02-compose-form.png)

## 2. 粘贴 Compose 配置并启动

将以下配置粘贴到编辑区，并把 `./data` 替换为第 1 步复制出的真实路径：

```yaml
services:
  nasvital:
    # 默认使用国内加速源拉取；海外或已配代理环境可直接写 666uos/nasvital:latest（切勿加 registry-1.docker.io/ 前缀）
    image: docker.1ms.run/666uos/nasvital:latest
    container_name: NasVital
    # 首次调试可先写 "no" 避免异常循环重启，正常使用后可改为 unless-stopped 随 NAS 自启
    restart: unless-stopped
    network_mode: bridge
    pid: host
    ports:
      - "15688:5000"
    volumes:
      # 将左边的 ./data 替换为上一步复制的 data 绝对路径，右边的 /data 保持不变
      - ./data:/data
    environment:
      - TZ=Asia/Shanghai
      - EMMCGUARD_INTERVAL=5m
      - EMMCGUARD_RETAIN=4320h
    privileged: true
```

- **无需挂载 `/sys` 或 `/proc`**：极空间 Compose 表单安全校验会拦截 `/sys` 挂载路径；容器默认已具备只读内核视图，程序会自动回退读取。
- **`15688` 端口冲突与访问安全**：仅修改冒号左侧数字，右侧 `5000` 保持不变；v0.4.1+ 全新部署首次打开须创建管理员账号密码，反代公网访问请保持开启并配 HTTPS（如仅家庭局域网自用，可在登录后到「设置 → 访问安全」关闭）；老版本保留 `data` 升级默认维持原免密体验，也可在设置页随时开启。
- **`privileged: true` 为可选项**：开启后可只读采集 NVMe / SATA / 桥接 eMMC 硬盘 SMART 详情（机械盘默认带 `-n standby` 并避让 `drivetemp`，不唤醒休眠盘）、宿主机进程写入排行（`/proc/<pid>/io`）及 ext4 超级块建盘时间；删掉此行也能完整监控原生 eMMC、主机负载与硬盘基础容量及读写速率。
- **拉取失败 `connection refused` 排查**：模板已默认配置国内加速源 `docker.1ms.run/666uos/nasvital:latest`；若改回官方仓库名，直接写 `666uos/nasvital:latest` 即可，切勿在 `image:` 前拼接 `registry-1.docker.io/`（否则会绕过加速源直连海外节点导致连接被拒）。

## 3. 打开面板、创建账号并确认声明

容器启动完成后，在同一局域网下打开浏览器访问：

```text
http://<你的极空间局域网IP>:15688
```

全新部署首次打开会先引导创建管理员用户名与密码（8 位以上含字母与数字，支持一键生成随机强密码），登录后会弹出 **使用与免责声明**，需仔细阅读 **15 秒倒计时** 结束并勾选确认后进入主仪表盘（状态保存于 `data/auth.json` 与 `data/consent.json`，后续不再重复弹出）。老版本保留 `data` 升级则直接进入面板。

> 提示：自 v0.4.1 / v0.4.3 起，「剩余寿命年限估算」**默认关闭**且主屏不再放引导开启入口（避免短窗波动制造焦虑）；如需开启可进入「设置 → 监测告警」阅读 **20 秒说明** 后打开（无足够长期历史基线须满 24h 解锁，并自动平滑单日系统更新尖峰）。外接 USB 硬盘盒自 v0.4.2 起默认开启「跳过 USB 外接盘 SMART 轮询（USB 避让）」，防止触发硬盘盒超时掉盘。

![打开面板、确认声明与写入曲线](forum-kit/images/04-consent-and-cockpit.png)

![主机实时负载与物理硬盘健康](forum-kit/images/05-sysload-and-disks.png)

## 常见问题

- **日志显示正在监听，但浏览器一直提示 `ERR_CONNECTION_REFUSED`（打不开面板）**：
  1. **端口号填错**：极空间默认映射端口是冒号左侧的 **`15688`**（`5000` 是容器内端口），请确认浏览器访问的是 `http://<极空间局域网IP>:15688`；
  2. **容器实际未稳定运行**：在极空间容器列表确认 `NasVital` 为绿色「运行中」，未因 `./data` 路径未替换或端口冲突反复重启；
  3. **协议误用 `https://`**：局域网直连请用 `http://`，切勿写成 `https://`；
  4. **IPv6 访问问题**：容器内部默认双栈监听 `:5000`，但极空间 Docker `bridge` 模式部分环境不转发 IPv6。如需通过 IPv6 访问，建议用 NAS 反向代理（如配好证书的 HTTPS）转发到本机 `127.0.0.1:15688`，或保持密码登录开启后改用 `network_mode: host` + `EMMCGUARD_LISTEN=:15688`。
- **为什么我刚买没几天的新机，显示「ext4 分区建盘约几百天」**：这是读取系统主力分区 ext4 超级块的 `s_mkfs_time`（分区格式化或厂商母盘系统镜像制作时间），常常早于设备购买或激活日期，**不代表设备已通电这么久，也不是二手翻新机**。
- **为什么外接 USB 移动硬盘显示「USB 避让」**：自 v0.4.2 起面板默认跳过 USB 外接盘 SMART 轮询，避免不兼容的硬盘盒主控被 SMART 透传打超时导致掉盘复位（容量与实时读写仍正常采集）；如确认硬盘盒稳定支持透传，可在「设置 → 监测告警」手动关闭。
- **未检测到原生 eMMC 设备**：部分机型（如 Z423 经 BayHub PCIe-NVMe 桥接双 eMMC、Z425 经 USB/SATA 桥接 eMMC 或内置 NVMe/SATA 系统盘）无 `/sys/block/mmcblk*` 节点，NasVital 会自动识别对应桥接盘或通用系统盘并接入顶部监测驾驶舱；如仍未识别，请检查 `pid: host` 与 `privileged: true` 并确认已更新至最新镜像。
- **忘记登录密码怎么办（不影响历史数据）**：
  1. **免重启重置（推荐）**：在极空间文件管理进入 `NasVital/data`，新建一个空文件或空文件夹命名为 `RESET_PASSWORD`（或直接删掉 `auth.json`），回到登录页点「忘记密码 → 我已处理，立即检测重置」即可重设账号密码。
  2. **环境变量重置**：在 Compose `environment` 中临时添加 `- EMMCGUARD_RESET_AUTH=true`，启动一次完成重置后将该行删除即可。
- **为何默认不显示“剩余 X 年”估算**：刚部署或刚做完相册扫描/系统升级时日均写入偏高，短期推算年限波动较大容易造成误导；默认只呈现客观硬件状态与实测写入，持续监测 1~2 周后可在「设置 → 监测告警」阅读 20 秒说明后手动开启。
- **如何更新版本**：停止 `nasvital` 项目并备份 `data` 文件夹，重新拉取 `latest` 镜像后重建项目即可（仅点击重启容器不会更新镜像）。
