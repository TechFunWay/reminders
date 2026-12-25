# Reminder

面向中国大陆用户的轻量多渠道提醒应用。界面借鉴移动端提醒工具的低学习成本，支持清单、
今天/计划/全部/已完成视图、重复提醒、稍后提醒、到期前提前提醒、仅工作日提醒、通知文案模板，
以及站内、邮件、短信、飞书、QQ、钉钉、微信和 Bark 通知。

- 版本功能与修复记录见 [CHANGELOG.md](./CHANGELOG.md)。
- 装好之后怎么用见 **[使用教程](docs/使用教程.md)**（应用内左侧栏「使用教程」已内置这份文档，点开即可查看）。

如果这个项目对你有帮助，欢迎[支持作者](#支持作者)，微信收款码见文末。

## 安装与使用（零基础照着做）

### 0. 先搞懂一件事：它是网页服务

**这个程序没有桌面窗口，也不是双击就弹界面的软件。** 它启动后会在你的电脑上开一个「网站」，你用**浏览器**访问就能用。

- **手动前台启动**时，黑色命令行窗口就是服务本身，关掉窗口网站就停；推荐用安装包自带的启动脚本，服务在后台运行，关闭终端不会停。
- 双击 `reminder.exe` 之所以「没反应」，是因为它是**后台服务**，不带界面；请用下面 Windows 一节的 `启动.bat`，或手动在命令行里启动。
- 第一次打开要**注册**，第一个注册的账号自动成为**管理员**。

> ⚠️ **两个必须知道的坑**：
> 1. **二进制文件名是 `reminder`（少一个 s），不是 `reminders`**；但压缩包/飞牛包名是 `techfunway-reminders`。启动时写错了会提示「找不到文件」。
> 2. 本机压缩包里，前端网页放在 `static\dist` 文件夹里。**推荐用安装包自带的 `启动.bat` / `setup.sh`**，它们会自动配置前端目录；只有手动运行 `reminder` 时才需要带 `-web-dir ./static/dist`（Windows 写 `-web-dir .\static\dist`）。
> 下面每一处命令都替你带好了，照抄即可。

### 1. 选一种安装方式

| 你的情况 | 用哪个方式 | 一句话理由 |
|---|---|---|
| 有一台飞牛 NAS | [飞牛 fnOS](#6-方式五飞牛-fnos应用中心安装包) | 点几下装好，开机自启，手机随时访问 |
| 有 Docker（群晖/威联通/服务器/自己电脑） | [Docker](#5-方式四docker推荐-nas--服务器) | 一条命令，升级方便，数据不丢 |
| Windows 电脑，不想装任何东西 | [Windows](#2-方式一windows) | 解压即用 |
| Mac 电脑 | [macOS](#3-方式二macos) | 解压即用 |
| Linux 服务器 | [Linux](#4-方式三linux) | 解压即用，可配开机自启 |

下载渠道（五种方式都用这里的包）：

| 渠道 | 地址 |
|---|---|
| GitHub Releases（推荐） | <https://github.com/TechFunWay/reminders/releases> —— 各平台压缩包、飞牛 `.fpk`、`docker-compose.yml` |
| Gitee 镜像 | <https://gitee.com/TechFunWay/reminders> —— 代码自动同步自 GitHub |
| Docker 镜像 | `docker pull techfunways/reminders:latest`（amd64 / arm64 多平台） |
| 官网介绍页 | <https://techfunway.wycto.cn/fnapp/reminders> |

**文件名怎么读**：`techfunway-reminders-v0.5.0-windows-amd64.zip`

- `windows` / `macos` / `linux` = 系统（`macos` 就是 macOS）
- `amd64` = Intel/AMD 的 64 位（绝大多数电脑）；`arm64` = ARM 64 位（Apple 芯片 M1/M2/M3/M4、部分 NAS）
- `.zip` 是 Windows 包，`.tar.gz` 是 macOS / Linux 包，`.fpk` 是飞牛安装包
- 文件名里的 `v0.5.0` 只是举例，**以 Releases 页面最新版本号为准**

### 安装包自带的启动脚本（推荐）

从 v0.6.2 测试包起，三平台安装包都带后台守护脚本，不用再自己记参数：

| 系统 | 首次配置并启动 | 以后启动 | 停止 / 重启 / 状态 |
|---|---|---|---|
| Windows | 双击 `启动.bat`（首次自动进入配置） | 双击 `启动.bat` | `停止.bat` / `restart.bat` / `status.bat` |
| macOS / Linux | `./setup.sh` | `./start.sh` | `./stop.sh` / `./restart.sh` / `./status.sh` |

配置保存在同目录 `reminders.config.json`，数据默认在 `data/`，日志在 `data/logs/service.log`。
`setup.sh` / `setup.bat` 可随时重新配置；Windows/macOS 默认启动后打开浏览器。

### 2. 方式一：Windows

1. **下载** `techfunway-reminders-v<版本>-windows-amd64.zip`。
2. **解压**：右键压缩包 → 解压到当前文件夹。**不要在压缩包里直接双击运行**，必须先解压。解压后目录里应该有这两样，**`reminder.exe` 和 `static` 文件夹一个都不能少、不能分开**：

   ```
   techfunway-reminders-v0.5.0-windows-amd64\
   ├── reminder.exe     ← 后端服务（注意：是 reminder，少个 s）
   └── static\
       └── dist\        ← 前端网页，缺了浏览器只会显示 404
   ```

3. **推荐：双击安装包自带的 `启动.bat`**。第一次会逐项询问监听地址、端口、数据目录等，直接回车全部用默认值即可；配置完成后后台启动并打开浏览器。以后双击同一个文件即可启动。

   想改配置就运行 `setup.bat`；停止服务用 `停止.bat`。

4. **或者手动启动**：在解压目录的地址栏输入 `cmd` 回车（在该目录打开命令行），然后输入：

   ```bat
   reminder.exe -data-dir .\data -web-dir .\static\dist
   ```

   > Windows 里要写 `reminder.exe`，**不要写 `./reminder.exe`**（`./` 是 macOS / Linux 的写法），也别写成 `reminders.exe`（多了 s 会找不到文件）。
5. **成功的样子**：这个应用默认把日志写进 `data\logs`，黑色窗口里可能看不到字，**这是正常的**；打开浏览器能进就是成功了。想看实时日志，就在命令最后加 `-log-console`。
6. **打开使用**：浏览器地址栏输入 <http://localhost:8906>，先点「注册」建管理员账号。
7. **关闭服务**：推荐双击 `停止.bat`；如果是手动前台启动，才在黑色窗口按 `Ctrl + C`。
8. **让手机也能访问**：见[常见问题](#9-常见问题)里的「手机怎么访问」。

### 3. 方式二：macOS

1. **先看芯片**：苹果菜单 → 关于本机 → 「芯片」一栏。`Apple M1 / M2 / M3 / M4` 下载 `macos-arm64`；`Intel` 下载 `macos-amd64`。
2. **解压**：双击 `.tar.gz` 自动解压出同名文件夹。
3. **第一次运行会被系统拦住**（应用未签名，属正常现象）：右键点 `reminder` 文件 → 打开 → 再点「打开」；或在「终端」执行一次 `xattr -d com.apple.quarantine ./reminder`。
4. **启动**：打开「终端」，`cd` 到解压出来的目录，执行：

   ```bash
   ./setup.sh
   ```

   直接回车使用默认配置，完成后后台启动并打开浏览器。以后用 `./start.sh` 启动、`./stop.sh` 停止。
   > 也可以手动前台运行：`./reminder -data-dir ./data -web-dir ./static/dist`。
5. **打开使用**：浏览器访问 <http://localhost:8906>。（终端没有字也是正常的，日志在 `data/logs`；想看得更清楚就加 `-log-console`。）

### 4. 方式三：Linux

1. **看架构**：`uname -m` —— `x86_64` 用 `linux-amd64`，`aarch64` 用 `linux-arm64`。
2. **解压并赋权**：

   ```bash
   tar -xzf techfunway-reminders-v<版本>-linux-amd64.tar.gz
   cd techfunway-reminders-v<版本>-linux-amd64
   chmod +x reminder      # 不写这步会报 Permission denied
   ```

3. **推荐后台启动**：`./setup.sh`，直接回车用默认值；之后 `./start.sh` / `./stop.sh` / `./status.sh` 管理服务。也可以前台试跑：`./reminder -data-dir ./data -web-dir ./static/dist`，`Ctrl + C` 停掉。
4. **后台常驻（systemd）**：新建 `/etc/systemd/system/reminders.service`：

   ```ini
   [Unit]
   Description=Reminder 提醒事项
   After=network.target
   
   [Service]
   Type=simple
   WorkingDirectory=/opt/reminders
   ExecStart=/opt/reminders/reminder -data-dir /opt/reminders/data -web-dir /opt/reminders/static/dist
   Restart=always
   RestartSec=3
   User=reminders
   
   [Install]
   WantedBy=multi-user.target
   ```

   ```bash
   sudo systemctl daemon-reload
   sudo systemctl enable --now reminders
   sudo systemctl status reminders      # 看是否 active (running)
   ```

5. **放行端口**：`sudo ufw allow 8906/tcp`（Debian/Ubuntu）或 `sudo firewall-cmd --add-port=8906/tcp --permanent && sudo firewall-cmd --reload`（CentOS/RHEL）。

### 5. 方式四：Docker（推荐 NAS / 服务器）

1. **先装 Docker**：Windows / macOS 装 [Docker Desktop](https://www.docker.com/products/docker-desktop/)，Linux 用 `curl -fsSL https://get.docker.com | sh`。装完等托盘图标变绿，或 `docker info` 能正常输出再继续。
2. **推荐用 compose**：发行目录里已经带了一份 `docker-compose.yml`，进入该目录 `docker compose up -d` 即可；下面是等价内容：

   ```yaml
   services:
     techfunway-reminders:
       image: techfunways/reminders:latest
       container_name: techfunway-reminders
       ports:
         - "8906:8906"             # 左边是本机端口，右边是容器内端口，别改右边
       volumes:
         - ./data:/app/data        # 数据目录：数据库 / 上传 / 日志都在本目录的 data 文件夹里
       environment:
         - ENV=release
         - DATA_DIR=/app/data
       command: ["-data-dir", "/app/data", "-web-dir", "./static/dist", "-device-type", "docker"]   # 镜像内前端在 static/dist，已替你带好
       restart: unless-stopped
   ```

   ```bash
   docker compose up -d        # 启动（会自动在本目录创建 data 文件夹）
   docker compose logs -f      # 看日志，Ctrl+C 退出查看（不会停服务）
   docker compose down         # 停止（数据在 ./data 文件夹里，不会丢）
   docker compose pull && docker compose up -d   # 升级
   ```

   旧版用的是命名卷 `techfunway-reminders-data`，升级到本版想保留旧数据，先在发行目录执行一次迁移再启动：
   `docker run --rm -v techfunway-reminders-data:/from -v "$PWD/data":/to alpine sh -c 'cp -a /from/. /to/'`

3. **或者一条命令**：

   ```bash
   docker run -d --name techfunway-reminders \
     -p 8906:8906 \
     -v "$PWD/data:/app/data" \
     -e ENV=release -e DATA_DIR=/app/data \
     --restart unless-stopped \
     techfunways/reminders:latest
   ```

4. **端口被占用**：改冒号**左边**的数字，例如 `-p 18906:8906`，然后访问 `http://localhost:18906`。改右边（容器内端口）会导致打不开，这是最常见的错误。
5. **数据在哪**：默认放在 compose 文件同级的 `./data` 文件夹里，里面是数据库、上传文件和日志，看得见、好备份。**升级别删它；彻底清空重装要先 `docker compose down`，再手动删除这个文件夹**（`docker compose down -v` 不会删除绑定目录）。

### 6. 方式五：飞牛 fnOS（应用中心安装包）

1. **看 CPU 架构**：飞牛「系统设置 → 关于」里看处理器。Intel / AMD 选 `x86`，ARM 选 `arm64`。
2. **下载** `techfunway-reminders_v<版本>_x86.fpk` 或 `techfunway-reminders_v<版本>_arm64.fpk`。
3. **安装**：飞牛桌面 → 应用中心 → 右上角「手动安装」→ 选择下载的 `.fpk` → 等待完成。
4. **打开**：装好后桌面出现「提醒事项」图标，点开即用。走飞牛统一网关，**不用记端口、不用自己输地址**。
5. **登录**：可以点「使用飞牛 NAS 登录」，也可以普通账号密码注册登录。
6. **数据位置**：存在飞牛的应用数据目录，**卸载应用不会删数据**，重装 / 升级都不丢。

### 7. 启动参数逐项说明

用 `reminder.exe -help`（macOS / Linux 用 `./reminder -help`）可以随时看到这张表。

| 参数 | 默认值 | 是干什么的 | 什么时候需要改 |
|---|---|---|---|
| `-host` | 空（自动） | 直连端口监听地址。留空只绑本机 `127.0.0.1` 和本机各网卡的局域网 IPv4，**不监听 IPv6 全地址**（飞牛上架要求） | 一般不用改。只允许本机填 `127.0.0.1`；确实需要公网可达（全部 IPv4+IPv6，有暴露风险）填 `0.0.0.0`；飞牛包在「运行配置 → 监听地址」填 |
| `-port` | `8906` | 服务监听哪个端口，就是浏览器地址里 `:` 后面那个数字 | 端口被别的软件占用时改，例如 `-port 18906`，然后访问 `http://localhost:18906` |
| `-data-dir` | `./data` | **所有数据都放这个文件夹**：数据库、上传的图片、日志 | 想把数据放到别的盘（如 NAS 存储空间、D 盘）时改 |
| `-web-dir` | `./`（当前目录） | 前端网页所在目录。程序会到这里找 `index.html` | **本机压缩包请显式写 `-web-dir ./static/dist`**，否则打开 404；Docker 镜像内也是 `./static/dist`（compose 已带） |
| `-upload-dir` | `<数据目录>/uploads` | 单独指定上传文件的存放位置 | 想把附件和数据库分开放时改 |
| `-logmode` | `release` | 日志详细程度；`debug` 会打印每个请求 | 排查问题时临时改成 `debug`，平时别动 |
| `-rate-limit` | `20` | 未登录接口每分钟最多请求几次，防刷 | 内网自用嫌慢可以设 `0`（不限） |
| `-cors-origin` | `*` | 允许哪些网址跨域调用接口 | 只在做二次开发、前后端分离部署时需要改 |
| `-log-retention-days` | `30` | 日志保留几天，超期自动删 | 想留更久就改大；`0` = 永久保留 |
| `-log-console` | 关（`false`） | 日志是否同时打印到命令行窗口。默认只写文件 | 想在窗口里看启动信息和实时日志就加 `-log-console` |
| `-device-type` | 空 | 只用于匿名统计里的「部署形态」标签 | 一般不用管；Docker / 飞牛安装包会自动填 |
| `-disable-stats` | 关 | 关闭匿名使用统计上报 | 不想上报任何数据时加这个开关 |
| `-fnos-app` | 关 | 以飞牛统一网关模式运行（走 Unix Socket） | **只在飞牛上由安装包自动加**，手动部署不要用 |
| `-gateway-socket` | 空 | 飞牛网关 Socket 路径（配合 `-fnos-app`） | 同上，飞牛安装包自动填 |
| `-gateway-prefix` | `/app/techfunway-reminders` | 飞牛网关路径前缀（配合 `-fnos-app`） | 同上，一般不改 |
| `-reset-admin-password` | — | 忘记管理员密码时，把第一个管理员密码重置为 `admin123` 后退出 | 忘记密码时用，**用完记得登录改密码** |
| `-version` | — | 打印版本号后退出 | 想知道装的是哪个版本 |
| `-help` / `-h` | — | 打印全部参数说明后退出 | 忘了参数怎么写 |

**环境变量对照表**：同名环境变量优先级**高于**命令行参数（Docker 里就是靠它传参）。

| 环境变量 | 对应参数 | 说明 |
|---|---|---|
| `HOST` | `-host` | 监听地址 |
| `PORT` | `-port` | 监听端口 |
| `DATA_DIR` | `-data-dir` | 数据目录 |
| `DB_PATH` | 无 | 直接指定数据库文件路径（默认 `<数据目录>/db/reminder.db`） |
| `WEB_DIR` | `-web-dir` | 前端目录 |
| `ENV` | `-logmode` | `release` / `debug` |
| `RATE_LIMIT` | `-rate-limit` | 未登录接口限流 |
| `CORS_ORIGIN` | `-cors-origin` | 允许的跨域来源 |
| `LOG_RETENTION_DAYS` | `-log-retention-days` | 日志保留天数 |
| `LOG_CONSOLE` | `-log-console` | `true` / `false` |
| `DEVICE_TYPE` | `-device-type` | 部署形态标签 |
| `DISABLE_STATS` | `-disable-stats` | 设 `1` 或 `true` 关闭统计上报 |

**常用组合示例**（每条都写明做了什么）：

```bat
:: Windows：换成 18906 端口，数据放 D 盘（避开系统盘）
reminder.exe -port 18906 -data-dir D:\reminder-data -web-dir .\static\dist
```

```bash
# macOS / Linux：换端口 + 在终端看实时日志（排查问题时用）
./reminder -port 18906 -data-dir ./data -web-dir ./static/dist -log-console

# 只想知道版本
./reminder -version
```

### 8. 数据存在哪、怎么备份、怎么升级

数据全部在 `-data-dir` 指定的目录里（默认 `./data`）：

```
data/
├── db/reminder.db    ← 数据库（账号、清单、提醒、通知记录、渠道绑定全在这）
├── uploads/          ← 上传的附件
├── logs/             ← 运行日志（按日期和级别分文件）
└── backups/          ← 应用内「备份」生成的快照
```

- **备份**：停服务后把整个 `data` 目录复制走即可；也可以在应用内「备份」页生成快照，或把备份下载到本地（`.db` 文件）。
- **恢复**：应用内「备份 → 恢复」可以从**本地上传**一个 `.db` 备份文件恢复，恢复前会自动做一次安全快照，失败不会改动现有数据。换电脑迁移就用这个。
- **升级**：替换掉 `reminder` 二进制与 `static` 目录（Docker 用 `docker compose pull && up -d`），**`data` 目录一个字都不要动**，重启后自动迁移数据库结构，数据不会丢。

### 9. 常见问题

**① 双击 `reminder.exe` 没反应 / 窗口一闪就没了**
→ 它是后台服务，不是桌面软件，双击不带界面。请用 `启动.bat` 启动；想看报错就在该目录开命令行运行 `reminder.exe`，窗口会停住并打印错误。

**② 能启动，但浏览器打开显示 `404 page not found`（最常见）**
→ 几乎都是**没带 `-web-dir ./static/dist`**：发行包把网页放在 `static/dist` 里，而程序默认在当前目录找，找不到就全是 404。把命令补上 `-web-dir ./static/dist`（Windows 为 `-web-dir .\static\dist`）重启即可；并确认 `static` 文件夹和 `reminder.exe` 在同一级。

**③ 提示「找不到文件」/ `command not found`**
→ 二进制名是 **`reminder`（少一个 s）**，不是 `reminders`。启动时写 `reminder`（Windows 写 `reminder.exe`）。

**④ 提示端口被占用（`address already in use`）**
→ 8906 被别的程序占了。换一个端口启动：`reminder.exe -port 18906`，然后访问 `http://localhost:18906`。

**⑤ 忘记管理员密码**
→ 在数据目录所在机器上执行 `reminder -data-dir ./data -reset-admin-password`，密码会被重置为 `admin123`，登录后请立刻改掉。

**⑥ 手机怎么访问**
→ 手机和电脑连**同一个 WiFi**，在手机浏览器打开 `http://<电脑的局域网IP>:8906`，例如 `http://192.168.1.10:8906`。查本机 IP：Windows 命令行输入 `ipconfig`，找「IPv4 地址」；macOS / Linux 用 `ifconfig` 或 `ip addr`。

**⑦ Windows 防火墙拦住 / 手机打不开**
→ 第一次启动时如果弹出「是否允许访问网络」，一定要点**允许**。已经点了拒绝的话，去「Windows 安全中心 → 防火墙和网络保护 → 允许应用通过防火墙」里把 `reminder.exe` 勾上（专用网络即可）。

**⑧ 升级会不会丢数据**
→ 不会，只要不动 `data` 目录。升级只替换程序与前端文件。


## 界面预览

| PC 端：计划视图 | PC 端：通知方式 |
| --- | --- |
| ![PC 端计划视图](docs/screenshots/reminders-pc-planned.jpg) | ![PC 端通知方式](docs/screenshots/reminders-pc-channels.jpg) |

| 手机端：计划视图 | 手机端：通知方式 |
| --- | --- |
| ![手机端计划视图](docs/screenshots/reminders-mobile-planned.jpg) | ![手机端通知方式](docs/screenshots/reminders-mobile-channels.jpg) |

## 技术栈

- Go + Gin + GORM + SQLite（WAL）
- Vue 3 + TypeScript + Pinia + Vue Router
- Tailwind CSS + Vite

## 本地开发

要求 Go 1.26+、Node.js 20+、CGO 和本地 C 编译器。

```bash
# 构建 Vue 前端、复制到后端静态目录、构建并启动 Go 后端
make dev
```

浏览器访问 `http://localhost:8906`。开发模式只启动 Go 后端一个服务，API 和前端页面
共用 8906 端口；首次运行会自动安装前端依赖。可通过 `PORT=9000 make dev` 临时改端口。

需要邮件、短信、飞书或 QQ 时，先复制 `.env.example` 为 `.env`，填入相应服务端凭证，再运行
`make dev`。`.env` 会在本地启动时自动读取，且不会覆盖已经设置的系统环境变量。

仅构建或启动已构建产物：

```bash
make build
make start
```

首次注册的用户自动成为管理员。

## 核心能力

- 默认清单和自定义清单，自定义清单可删除（提醒自动移到默认清单）；
- 今天、计划、时间线、全部、已完成智能视图；
- 快捷新增、编辑、删除、完成、恢复；
- 每天、每周、每月、每年重复，支持每 N 天/周/月/年与总次数上限、农历循环；
- 到期前按周期提前提醒、仅工作日提醒、五种通知文案模板；
- 稍后 10 分钟提醒；
- 持久化投递任务、幂等领取、失败分类和最多三次重试；
- 站内通知中心；
- SMTP 邮件；
- 可配置短信 HTTP 网关；
- 飞书企业自建应用机器人单聊；
- QQ 机器人主动单聊；
- 钉钉个人群自定义机器人；
- 微信提醒（企业微信群机器人，可同步到手机微信）；
- Bark 推送（iOS，支持官方 api.day.app 与自部署 bark-server）；
- 浅色/深色主题和响应式手机界面。

## 外部渠道配置

提醒要发到站外（邮件 / 短信 / 飞书 / QQ），需要在**服务器上**配好对应的环境变量。这些是服务器端凭证，**不是给你在网页上填的**；配好后重启服务生效。站内通知和钉钉群机器人不需要在这里配（钉钉在应用「通知方式」页里粘贴 Webhook 即可）。

| 环境变量 | 是干什么的 | 怎么填 / 默认 |
|---|---|---|
| `SMTP_HOST` | 邮件服务器地址（发提醒邮件用） | 如 `smtp.qq.com`、`smtp.163.com` |
| `SMTP_PORT` | 邮件服务器端口 | `465`（SSL）/ `587`（STARTTLS）/ `25`，按邮箱服务商给的填 |
| `SMTP_USERNAME` | 发信账号 | 你的邮箱地址 |
| `SMTP_PASSWORD` | 发信密码 / 授权码 | 邮箱的「SMTP 授权码」，不是登录密码 |
| `SMTP_FROM_NAME` | 收件人看到的发件人名字 | 如「提醒事项」；可不填 |
| `SMTP_FROM_ADDRESS` | 发件邮箱地址 | 一般和 `SMTP_USERNAME` 相同 |
| `SMS_WEBHOOK_URL` | 短信 HTTP 网关地址 | 你的短信服务商提供的发送接口；不用短信可不填 |
| `SMS_WEBHOOK_TOKEN` | 短信网关的鉴权令牌 | 服务商给的 Token；不用可不填 |
| `FEISHU_APP_ID` | 飞书企业自建应用的 App ID | 飞书开放平台创建应用后获取 |
| `FEISHU_APP_SECRET` | 飞书应用的 App Secret | 同上 |
| `FEISHU_BASE_URL` | 飞书 API 地址 | 一般不用改，默认官方地址 |
| `QQ_BOT_APP_ID` | QQ 机器人 App ID | QQ 机器人平台获取 |
| `QQ_BOT_APP_SECRET` | QQ 机器人 App Secret | 同上 |
| `QQ_BOT_API_BASE` | QQ 机器人 API 地址 | 一般不用改 |
| `REMINDER_DATA_KEY` | 单独的数据加密密钥（可选） | 不填时自动从本机 JWT 密钥派生；渠道接收目标用 AES-GCM 加密存储 |

配置方式二选一：

- **本机 / 二进制部署**：把需要的那几行写进一个 `.env` 文件（照抄 `.env.example` 改）放在程序运行目录，启动时自动读取；或直接 `export SMTP_HOST=...` 再启动。
- **Docker**：写在 compose 的 `environment:` 里，或启动时加 `--env-file .env`。

> 说明：这些凭证只用于服务端发消息，不会出现在页面上；没配的渠道在应用里就用不了，站内提醒始终可用。

## 在线统计与赞赏支持

应用内置与家族其他应用一致的「匿名使用统计 + 赞赏支持」能力（上报地址
`https://techfunway.wycto.cn/api/apps.online/refresh`）：

- **匿名透明**：每 60 分钟一次心跳，只上报设备级信息——哈希后的设备标识
  （`data/device.id`，卸载重装应用不变、重装系统才变）、操作系统、架构、部署形态
  与应用版本。不含用户名、主机名、提醒内容或 IP 明文。
- **赞赏完全自愿**：管理员在控制台的弹窗、顶部横幅与「偏好设置」卡片可看到赞赏入口；
  点击「已支持」后在弹窗内填写金额（可选，仅接收端统计用、不做支付核验），随后向统计
  端点发送一次匿名 `donate_support` 计数（携带 `amount` 金额字段）；**不支付不影响任何功能**。
  支持记录按版本号记忆，应用升级到新版本后会再次提示。
- **可退出**：以下任一方式可完全关闭统计上报：
  - 启动参数 `-disable-stats`；
  - 环境变量 `DISABLE_STATS=1`；
  - 管理员在「系统配置」中关闭 `stats_enabled`（运行时生效）。

`DEVICE_TYPE`（`-device-type`）用于标识部署形态（`fnos`/`docker`），仅参与统计的平台
分布；`STATS_ENDPOINT` 环境变量可覆盖上报地址（本地测试用）。

如果应用帮到了你，欢迎微信扫码请作者喝杯咖啡——金额随意，1 元也是心意，收款码见文末
[支持作者](#支持作者)。

### 钉钉个人提醒

无需创建钉钉应用，也无需配置服务器环境变量。请使用 Windows 或 Mac 的钉钉电脑端操作；手机端不能
创建或配置此机器人：

1. 新建一个专用提醒群，或打开一个现有群。
2. 如果不希望其他人看到提醒，请让群内只保留自己：可新建个人群，或将其他成员移出。
3. 打开群设置，进入“群机器人 / 机器人”，添加“自定义机器人”。
4. 安全设置选择“自定义关键词”，填写 `提醒`，复制 Webhook 地址。
5. 在应用的“通知方式 → 钉钉群机器人”粘贴 Webhook，并发送测试。

提醒会发送给该群的所有当前成员；群内只有你一人时，只有你能收到。每位用户的 Webhook 独立加密保存；
应用只接受钉钉官方机器人地址。

### 微信提醒（企业微信群机器人）

个人微信没有官方的推送接口，所以微信提醒统一走**企业微信群机器人**：消息先发到企业微信群，
再通过企业微信的「微信插件」同步到手机微信。同样不需要配置服务器环境变量：

1. 电脑打开企业微信，新建一个只放自己的群（提醒会发给群内全部成员，别拉其他人）。
2. 群设置 → 群机器人 → 添加机器人 → 新创建一个，复制它的 Webhook 地址。
3. 想让提醒落到手机微信：企业微信「我 → 设置 → 消息通知 → 微信插件」里开启，
   或用微信扫码关注「企业微信」插件。
4. 在应用的“通知方式 → 微信通知”粘贴 Webhook，并发送测试。

应用只接受 `https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=…` 这个官方地址，避免把渠道绑定
变成任意出站请求；群机器人限速 20 条/分钟，个人日常提醒完全够用。

### 没有日期的提醒也能每天定时通知

有些事不需要具体某一天，只需要「每天固定时刻提醒我」——吃维生素、喂猫、站立拉伸这类。
新建或编辑提醒时，把「日期时间」留空，在「每日通知（不设日期时）」里选一个时刻（例如 09:30）即可：

- 每天到这个时刻通知一次，出现在「今天 / 计划」视图里，列表上会标「每日通知」；
- 点完成就停止；想继续就点恢复；清空该时刻则彻底关闭每日通知；
- 「稍后提醒」照常可用，到点前会按你选的稍后时间再响一次，之后回到每日节奏。

## 运行日志

运行日志默认仅写入 `<data-dir>/logs/`，按日期和级别分为 `info-YYYY-MM-DD.log`、
`warn-YYYY-MM-DD.log`、`error-YYYY-MM-DD.log` 与 `audit-YYYY-MM-DD.log`，默认保留 30 天。
这避免通知通道或后台任务的重复错误刷屏终端；需要排查时可直接查看对应文件。仅本地调试时可使用
`-log-console` 或 `LOG_CONSOLE=true` 同时输出到终端。

## 构建与测试

```bash
cd server && go test ./...
cd web && npm run build
make build
```

### 发布打包

```bash
# 仅编译并打包飞牛 fnOS：生成 x86、ARM 两份 .fpk，不构建 Docker 镜像
make package PACKAGE_TARGET=fnos

# 所有桌面/服务器平台压缩包
make package PACKAGE_TARGET=apps

# 仅构建本地 Docker 镜像（按需执行）
make package PACKAGE_TARGET=docker
```

`PACKAGE_TARGET=fnos` 会使用临时 Linux 编译容器生成 SQLite/CGO 二进制，但不会执行
`docker build`、不会创建镜像标签，也不会推送镜像。

完整产品与技术设计见 [docs/README.md](./docs/README.md)，接口见 [API.md](./API.md)。

## 支持作者

如果 Reminder 帮到了你，欢迎微信扫码请作者喝杯咖啡——金额随意，1 元也是心意：

<p align="center">
  <img src="web/src/assets/donate-wechat.png" alt="微信赞赏收款码" width="240" />
</p>

收款码也可以在应用内「弹窗、顶部横幅或偏好设置的赞赏入口」查看；支持完全自愿，不影响任何功能。