# STRM-nas

[![CI](https://github.com/Abson2/strm-nas/actions/workflows/ci.yml/badge.svg)](https://github.com/Abson2/strm-nas/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/Abson2/strm-nas?include_prereleases)](https://github.com/Abson2/strm-nas/releases)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

面向 NAS 本地影视库的 **`.strm` 自动刮削守护进程**：扫描已整理好的 `.strm` 作品目录，从 TMDB 拉取元数据并生成 NFO、海报、背景图、Logo、季/集信息；常驻监听目录变化，**有增量就增量补刮，有删除就同步清理刮削产物**。单二进制、内嵌 Web 面板，Docker Compose 一条命令即可部署。

> 灵感来自 [LitePan](https://github.com/Ponphil/LitePan) 的 STRM 刮削能力。本项目是独立重写的精简版本：只保留"对本地挂载目录里的 `.strm` 刮削"这一件事，不包含网盘挂载 / 下载 / 播放等功能，刮削产物命名与原项目兼容。

## 目录

- [它做什么](#它做什么)
- [快速开始：Docker Compose 部署（推荐）](#快速开始docker-compose-部署推荐)
- [其他部署方式](#其他部署方式)
- [首次使用](#首次使用)
- [日常运维命令](#日常运维命令)
- [版本管理与升级](#版本管理与升级)
- [刮削产物](#刮削产物)
- [匹配规则与状态](#匹配规则与状态)
- [增量与删除同步](#增量与删除同步)
- [配置项](#配置项)
- [Web 面板与 API](#web-面板与-api)
- [常见问题](#常见问题)
- [开发与发布](#开发与发布)
- [许可](#许可)

## 它做什么

- **只刮 `.strm`**：不读取 `.strm` 里的链接内容，也不动视频/字幕；只在 `.strm` 旁边写元数据
- **增量刮削**：`fsnotify` 实时监听 + 定时轮询兜底（NFS/SMB 等网络挂载收不到 inotify 时仍可用）
- **删除同步清理**：作品删除、单集删除、季目录消失，都会按生成清单删除对应 NFO / 图片 / 季集产物，其余作品不受影响
- **只补缺不破坏**：已有标准 NFO 默认不覆盖，只补缺失的演员与评分；手动"重新刮削 / 重新匹配"才覆盖
- **剧集追更**：状态区分 `updating`（本地集数落后）与 `incomplete`（集数异常）；季终集后不误判，特别篇不计入正片进度
- **匹配可控**：标题 + 年份搜索、多标题候选、存疑结果单独标记，可在面板手动指定 TMDB ID
- **失败退避**：失败后 15 分钟起步指数退避（上限 6 小时），不会死循环打爆 TMDB 配额
- **演练模式**：`DRY_RUN=true` 只记日志，不写、不删任何文件
- **Web 面板**：统计卡筛选、海报墙、日志、重新刮削 / 手动匹配 / 标为完成 / 清除、全部设置可视化修改

镜像：`abson2/strm-nas:<TAG>`（[Docker Hub](https://hub.docker.com/r/abson2/strm-nas)，由 GitHub Actions 自动构建 `linux/amd64` + `linux/arm64`，见 [版本管理](#版本管理与升级)）。也可以不用 Docker，直接下载 [GitHub Releases](https://github.com/Abson2/strm-nas/releases) 里的二进制。

## 快速开始：Docker Compose 部署（推荐）

### 0. 前置条件

- 一台装了 Docker 与 **Docker Compose v2**（命令是 `docker compose` 而不是旧的 `docker-compose`）的 NAS 或 Linux 主机
- 一个 TMDB API Key：[themoviedb.org](https://www.themoviedb.org/) 登录 → 头像 → Settings → API → 申请 API Key（v3 Key 或 v4 Read Access Token 都可以）
- NAS 上已整理好的 `.strm` 影视目录（**挂载进容器后必须可写**，程序会在 `.strm` 旁边写 NFO 和图片）

> 下面的示例路径以 `/volume1/影视/strm` 为例，按你的实际路径替换。

### 1. 创建部署目录并进入

```bash
mkdir -p /volume1/docker/strm-nas && cd /volume1/docker/strm-nas
```

### 2. 下载 compose 文件与 .env 模板

```bash
curl -fsSLO https://raw.githubusercontent.com/Abson2/strm-nas/main/docker-compose.yml
curl -fsSLO https://raw.githubusercontent.com/Abson2/strm-nas/main/.env.example
cp .env.example .env
```

不想用 `curl` 的话，也可以 `git clone https://github.com/Abson2/strm-nas.git` 后把仓库里的 `docker-compose.yml` 拷出来，或直接把下文[完整 compose 参考](#完整-docker-composeyml-参考)复制成 `docker-compose.yml`。

### 3. 编辑 `.env`

```bash
vi .env
```

一份最小可用配置：

```dotenv
DOCKERHUB_USER=abson2
STRM_MEDIA_PATH=/volume1/影视/strm
STRM_DATA_PATH=./data
STRM_NAS_PORT=8666
PUID=1000
PGID=1000
TAG=0.1.0
TMDB_API_KEY=你的TMDB_KEY
```

`STRM_MEDIA_PATH` 必改；`DOCKERHUB_USER` 默认 `abson2`（官方镜像，留空即用默认值），只有你想改拉自己构建/转推的镜像时才需要改。`.env` 里每行只写 `KEY=值`，注释单独成行，兼容各类 NAS 的 Compose 面板。`TMDB_API_KEY` 也可先留空，启动后在面板里填。

| 变量 | 必填 | 默认值 | 说明 |
| --- | --- | --- | --- |
| `DOCKERHUB_USER` | 否 | `abson2` | 镜像所属的 Docker Hub 用户名，镜像 = `<用户名>/strm-nas:<TAG>`；默认即官方镜像 |
| `STRM_MEDIA_PATH` | 是 | `./media` | NAS 上 `.strm` 影视库根目录，容器内挂载到 `/media`，**必须可写** |
| `STRM_DATA_PATH` | 否 | `./data` | 持久化目录，存放 `state.json` 与 `settings.json`，挂载到 `/app/data` |
| `STRM_NAS_PORT` | 否 | `8666` | 面板/API 暴露到宿主机的端口 |
| `PUID` / `PGID` | 否 | `1000` | 容器内进程运行时的 uid/gid，决定写文件属主；用 `id 用户名` 查询 |
| `TAG` | 否 | `latest` | 镜像版本；生产环境建议固定为具体版本号 |
| `TMDB_API_KEY` | 否 | 空 | TMDB v3 Key 或 v4 Token；留空则启动后在面板「设置」里填写。填写后该字段在面板中只读 |
| `TMDB_LANGUAGE` | 否 | `zh-CN` | 元数据与图片语言 |
| `TZ` | 否 | `Asia/Shanghai` | 容器时区 |
| `LOG_LEVEL` | 否 | `info` | `debug` / `info` / `warn` / `error` |

保存。`.env` 已在 `.gitignore` / `.dockerignore` 里，不会被提交或打进镜像。

### 4. 启动并确认

```bash
docker compose up -d
docker compose ps          # 状态应为 running (healthy)
docker compose logs -f strm-nas
```

日志出现下面两行即启动成功：

```
Web 面板已启动：http://0.0.0.0:8666
开始刮削：xxx（movie，自动）
```

首次启动会立刻做一次全量扫描：发现所有作品并排队刮削，之后转入"监听 + 轮询"待命。跑完后面板状态为 `空闲`。

### 5. 打开面板

浏览器访问 `http://NAS的IP:8666`：

- 顶部显示媒体根目录、版本号与运行状态，右上角 **设置** 可填写/修改 TMDB Key 与其他选项
- 统计卡（全部 / 已完成 / 待刮削 / 存疑 / 追更中 / 集数异常 / 手动完成）点击即筛选
- 海报墙每张卡片可 `重新刮削`、`手动匹配`、`标为完成`、`清除`
- 底部 **运行日志** 展开可看最近 200 条，排查问题先看这里

验证是否生效：进入任意一个电影/剧集目录，应能看到 `.nfo`、`poster.jpg` 等文件（见[刮削产物](#刮削产物)）。

### 完整 docker-compose.yml 参考

仓库里的 `docker-compose.yml` 就是下面这份（变量全部从 `.env` 读取，带默认值）：

```yaml
services:
  strm-nas:
    image: ${DOCKERHUB_USER:-abson2}/strm-nas:${TAG:-latest}
    # 本地自行构建镜像时改用 build：
    # build: .
    container_name: strm-nas
    restart: unless-stopped
    stop_grace_period: 20s
    ports:
      - "${STRM_NAS_PORT:-8666}:8666"
    environment:
      STRM_ROOT: /media
      DATA_DIR: /app/data
      PORT: "8666"
      TZ: ${TZ:-Asia/Shanghai}
      LOG_LEVEL: ${LOG_LEVEL:-info}
      TMDB_API_KEY: ${TMDB_API_KEY:-}
      TMDB_LANGUAGE: ${TMDB_LANGUAGE:-zh-CN}
    user: "${PUID:-1000}:${PGID:-1000}"
    volumes:
      - "${STRM_MEDIA_PATH:-./media}:/media"
      - "${STRM_DATA_PATH:-./data}:/app/data"
```

说明：

- 容器内进程以 `user: "${PUID}:${PGID}"` 运行（镜像内默认 uid 1000），**不依赖 PUID/PGID 环境变量**；媒体目录属主是谁，就把这两个值设成谁
- 镜像自带 `HEALTHCHECK`（请求 `/api/status`），`docker compose ps` 里看到 `healthy` 即正常
- 没有 `depends_on`、没有数据库、没有额外容器；只有一个进程 + 两个挂载点
- 面板和 API **没有登录鉴权**，不要在公网直接暴露 `8666` 端口；需要远程访问请走内网穿透 / VPN / 反向代理加认证

### 各 NAS 的路径与权限参考

| 平台 | 典型媒体路径 | 典型 PUID:PGID | 备注 |
| --- | --- | --- | --- |
| 群晖 DSM（Container Manager） | `/volume1/影视/strm` | `1026:100` | 用 SSH 执行 `id 你的用户名` 确认；共享文件夹需给该用户读写权限 |
| 飞牛 fnOS | `/vol1/1000/影视/strm` | `1000:1000` | Docker → Compose 里粘贴 compose 或命令行部署均可 |
| unRAID | `/mnt/user/影视/strm` | `99:100` | 即 `nobody:users` |
| 威联通 QNAP | `/share/CACHEDEV1_DATA/影视/strm` | 按 `id` 结果 | Container Station 可用，或 SSH 用 docker compose |
| 普通 Linux / 软路由 | `/mnt/media/strm` | `id -u`:`id -g` | — |

> 挂载目录不可写时的典型现象：日志报 `permission denied`，作品一直停在"待刮削"并在卡片上显示错误。改对 `PUID`/`PGID` 后 `docker compose up -d` 重建容器即可。

## 其他部署方式

### 方式 B：docker run（不用 compose）

```bash
docker run -d --name strm-nas \
  --restart unless-stopped \
  --user 1000:1000 \
  -p 8666:8666 \
  -e STRM_ROOT=/media \
  -e TMDB_API_KEY=你的TMDB_KEY \
  -e TZ=Asia/Shanghai \
  -v /volume1/影视/strm:/media \
  -v /volume1/docker/strm-nas/data:/app/data \
  abson2/strm-nas:0.1.0
```

### 方式 C：直接下载二进制或源码运行

从 [Releases](https://github.com/Abson2/strm-nas/releases) 下载对应平台压缩包（linux/darwin，amd64/arm64）：

```bash
tar -xzf strm-nas_0.1.0_linux_amd64.tar.gz
STRM_ROOT=/volume1/影视/strm DATA_DIR=./data TMDB_API_KEY=xxx ./strm-nas_0.1.0_linux_amd64
```

需要本地 Go 1.23+ 时可 `make build && ./bin/strm-nas -root /path/to/media -data ./data`。

### 方式 D：本地自行构建镜像

```bash
cd strm-nas
docker compose up -d --build          # 或：make docker && docker compose up -d
```

Dockerfile 是多阶段构建，默认使用 `GOPROXY=https://goproxy.cn,direct`；海外构建可加 `--build-arg GOPROXY=https://proxy.golang.org,direct`。

## 首次使用

1. **确认 TMDB Key 已配置**：`GET /api/status` 里 `tmdb_configured: true`，或面板设置里 Key 一栏不是空。未配置时日志会告警，作品不会被刮削
2. **把整理好的 `.strm` 作品放进 `STRM_MEDIA_PATH`**（已在目录里的会在启动时自动发现；运行中新增的会被监听/轮询发现）
3. **看面板状态**：`ok 已完成` 即生成完毕；`doubt 存疑` 建议点 `手动匹配` 核对；`incomplete 集数异常` 通常是季/集命名问题
4. 可选：在 `.env` 或面板设置里调整 `TMDB_LANGUAGE`、`WRITE_MODE`、`EXCLUDE_DIRS`、`POLL_INTERVAL`、`DRY_RUN` 等（见[配置项](#配置项)）

## 日常运维命令

以下命令都在 `docker-compose.yml` 所在目录（如 `/volume1/docker/strm-nas`）执行。

| 操作 | 命令 |
| --- | --- |
| 启动 | `docker compose up -d` |
| 停止 | `docker compose stop` |
| 重启 | `docker compose restart` |
| 看状态（含健康检查） | `docker compose ps` |
| 看实时日志 | `docker compose logs -f --tail=100 strm-nas` |
| 立即触发一次全量扫描 | 面板点「立即扫描」，或 `curl -X POST http://NAS_IP:8666/api/scan` |
| 修改 `.env` 后重建容器 | `docker compose up -d`（会重建并保留数据卷） |
| 升级镜像 | 改 `.env` 里的 `TAG` 后：`docker compose pull && docker compose up -d` |
| 回滚 | 把 `TAG` 改回旧版本号：`docker compose pull && docker compose up -d` |
| 备份数据 | 备份 `STRM_DATA_PATH` 目录（`state.json`、`settings.json`） |
| 重置状态（重新对账） | 停止后删除 `STRM_DATA_PATH/state.json` 再启动；不会删除已生成的 NFO/图片，只重新补齐缺失项 |
| 看容器内文件 | `docker exec -it strm-nas sh` |
| 卸载 | `docker compose down`（媒体目录里已生成的 NFO/图片不会被删） |

> 面板设置里的选项（写入模式、轮询间隔、排除目录、各项开关等）保存在 `STRM_DATA_PATH/settings.json`，直接改文件后重启即可生效；也可以通过 `PUT /api/settings` 或面板保存。

## 版本管理与升级

### 版本号规则

本项目遵循 [语义化版本](https://semver.org/lang/zh-CN/) `MAJOR.MINOR.PATCH`，配合 [Keep a Changelog](https://keepachangelog.com/zh-CN/1.1.0/) 维护 [CHANGELOG.md](CHANGELOG.md)：

- `MAJOR`：不兼容变更（破坏脚本调用所需的 API、`.env` 变量语义、产物命名约定）
- `MINOR`：向后兼容的新功能 / 新配置项 / 新产物支持
- `PATCH`：向后兼容的缺陷修复
- 预发布版本：`v0.2.0-rc.1` 这类标签作为预发布，不覆盖 `latest`
- 当前版本：`0.1.0`（首个公开版本）；版本号可在面板左上角标题下方和 `strm-nas -version` 中看到

以下内容视为兼容面，变更会升 `MAJOR` 并在 CHANGELOG 标注：刮削产物命名与 NFO 结构、环境变量名与默认值、`/api/*` 路径与主要字段、`state.json` 的 `version` 字段。

### 镜像标签

推送到 Docker Hub 的镜像标签由 GitHub Actions 在打标签 / 推 `main` 时自动生成：

| 触发 | 生成标签 | 说明 |
| --- | --- | --- |
| tag `v0.1.0` | `0.1.0`、`0.1`、`latest` | 正式发布，推荐生产固定使用 `0.1.0` |
| tag `v0.2.0-rc.1` | `0.2.0-rc.1` | 预发布（含连字符，不更新 `latest`） |
| push `main` | `main` | 开发快照，镜像内版本显示为 `dev-<commit>`，不建议生产使用；不会覆盖 `latest` |

其中 `latest` 只跟随正式发布标签（`v*` 标签，含连字符的预发布版本不会更新 `latest`）；`X.Y` 是次版本浮动标签。

### 固定版本、升级与回滚

- **固定版本（推荐）**：`.env` 里设置 `TAG=0.1.0`。升级时改成新版本号，再执行 `docker compose pull && docker compose up -d`
- **跟随最新**：`.env` 里不写 `TAG` 或写 `TAG=latest`，升级就是 `docker compose pull && docker compose up -d`（注意 latest 可能包含未充分验证的改动）
- **回滚**：把 `TAG` 改回旧版本号后 `docker compose pull && docker compose up -d`；`state.json` 带 `version` 字段，同小版本内向前兼容
- **看有哪些版本**：[GitHub Releases](https://github.com/Abson2/strm-nas/releases) 与 [CHANGELOG.md](CHANGELOG.md) 一一对应，Release 页同时提供各平台二进制与 `checksums.txt`

### 发布流程（维护者）

1. 更新 `CHANGELOG.md`（把 `Unreleased` 提升为 `## [x.y.z] - 日期`）
2. 确认 `main` 上 CI 全绿
3. 打标签并推送：

```bash
git tag -a v0.1.0 -m "STRM-nas v0.1.0"
git push origin v0.1.0
```

推送标签后自动触发两个工作流：

- **Release**：跑测试 → 交叉编译 `linux/amd64`、`linux/arm64`、`linux/arm/v7`、`darwin/amd64`、`darwin/arm64` → 从 `CHANGELOG.md` 提取该版本说明 → 创建 GitHub Release 并附二进制与 `checksums.txt`
- **Docker Publish**：构建并推送 `linux/amd64` + `linux/arm64` 镜像到 Docker Hub（标签规则见上表）

Docker Hub 推送需要在 GitHub 仓库 **Settings → Secrets and variables → Actions** 配置：

| Secret | 说明 |
| --- | --- |
| `DOCKERHUB_USERNAME` | Docker Hub 用户名 |
| `DOCKERHUB_TOKEN` | Docker Hub → Account Settings → Personal access tokens 生成的 Read & Write Token |

未配置 secrets 时该工作流会跳过推送并在运行摘要给出提示，不会报错。

## 刮削产物

程序根据 `.strm` 所在结构把目录归类为"电影作品"或"剧集作品"，产物命名如下：

| 结构 | 生成文件 |
| --- | --- |
| 电影目录 `The Matrix (1999)/The Matrix (1999).strm` | `The Matrix (1999).nfo`、`poster.jpg`、`fanart.jpg`、`clearlogo.png` |
| 剧集目录 `绝命毒师 Breaking Bad (2008)/Season 01/*.strm` | `tvshow.nfo`、`poster.jpg`、`fanart.jpg`、`clearlogo.png`、`season01-poster.jpg`、`Season 01/season.nfo`、`Season 01/poster.jpg` |
| 剧集分集 `Breaking.Bad.S01E01.strm` | `Breaking.Bad.S01E01.nfo`（`<episodedetails>`）、`Breaking.Bad.S01E01-thumb.jpg` |
| 根目录散落的扁平电影 `Some.Movie.2020.strm` | `Some.Movie.2020.nfo`、`Some.Movie.2020-poster.jpg`、`Some.Movie.2020-fanart.jpg`、`Some.Movie.2020-clearlogo.png` |

说明：

- 剧集根 NFO 固定为 `tvshow.nfo`，电影根 NFO 取 `.strm` 主文件名；季目录 `Season 01`、`S02`、`第3季`、`第十二季`、`Specials` 都能识别
- `fanart`（背景图）、`clearlogo`（透明 Logo）、`actors`（演员）、`episode_info`（季/集 NFO 与缩略图）可在设置里开关；TMDB 没有对应资源时记入状态，不会反复请求
- 分集集数以 TMDB 为准：某季标了 `finale` 的集之后不再补刮；特别篇（Specials / Season 0）不计入正片进度
- 季目录季号与文件名季号冲突（如 `Season 02/xxx.S01E01.strm`）会跳过并在日志告警，避免写错位置

## 匹配规则与状态

匹配按以下顺序尝试：

1. 已有 NFO 里的 `tmdbid`
2. 上次成功匹配缓存的 TMDB ID（`state.json`）
3. 文件名/目录名里的 TMDB 标签：`[tmdbid=123]`、`[tmdb=123]`、`{tmdb-123}` 等（标签不会进入标题）
4. 标题 + 年份搜索 TMDB（候选：完整标题、中文核心、外文部分；年份相等时放宽标题匹配）

标题年份接近但不完全一致的候选会标记为 **存疑**；匹配错误时到面板点 **手动匹配** 填 TMDB ID 强制重刮。

| 状态 | 含义 |
| --- | --- |
| `ok` 已完成 | 元数据齐全 |
| `miss` 待刮削 | 还没完成过刮削，或缺少关键产物（NFO/海报） |
| `doubt` 存疑 | 自动匹配结果把握不足，建议人工核对或手动匹配 |
| `updating` 追更中 | 本地集数少于 TMDB，后续追加新集会自动补刮 |
| `incomplete` 集数异常 | 本地集数多于 TMDB 或季信息对不上，通常是命名/分季问题 |
| `manual` 手动完成 | 面板标记完成后不再自动刮削（清除刮削文件后也会进入此状态） |

## 增量与删除同步

1. **首次启动**：全量扫描媒体根目录并与 `STRM_DATA_PATH/state.json` 对账；新作品入队，已有且完整的跳过（不重复请求 TMDB）
2. **运行中新增/修改**：`fsnotify` 捕获 `.strm` 的新建 / 改名 / 删除（自身生成的 `.nfo`/`.jpg`/`.png` 事件被忽略），防抖后触发对账；同时每 `poll_interval_sec` 秒（默认 30s）全量轮询兜底
3. **删除 `.strm`**：作品消失或 `.strm` 减少时，按 `state.json` 的生成清单 + 标准命名删除对应 `.nfo`、图片、季/集产物；**永不删除 `.strm`、字幕或其他非刮削文件**
4. **改目录名 / 移动**：按"旧作品删除 + 新作品新增"处理（旧产物随旧路径清理，新路径重新刮削）
5. **刮削失败**：记录 `last_error`，按 15 分钟 → 30 分钟 → … 指数退避（上限 6 小时），面板可手动重新刮削立即重试

`state.json` 损坏时自动备份为 `state.json.corrupt` 并重建（重建后首次对账会补齐缺失产物）。

## 配置项

### 进程级环境变量（compose 里已配好）

| 变量 | 默认值 | 说明 |
| --- | --- | --- |
| `STRM_ROOT` | 无（必填） | 容器内影视库根目录，compose 中固定 `/media` |
| `DATA_DIR` | `/app/data` | `state.json`、`settings.json` 所在目录 |
| `PORT` | `8666` | 面板与 API 端口（容器内） |
| `LOG_LEVEL` | `info` | `debug` / `info` / `warn` / `error` |

命令行参数可覆盖：`strm-nas -root /media -data /app/data -port 8666 -log-level debug`。

### 刮削设置（面板可改，环境变量可固定）

下列环境变量如果设置了，对应字段被固定、面板中只读（且环境变量提供的 Key 不会写入磁盘）：

| 环境变量 | 面板设置项 | 默认值 | 说明 |
| --- | --- | --- | --- |
| `TMDB_API_KEY` | `tmdb_api_key` | 空 | TMDB v3 API Key，或 v4 Read Access Token（`eyJ` 开头） |
| `TMDB_LANGUAGE` | `tmdb_language` | `zh-CN` | 元数据与图片语言 |
| `TMDB_API_BASE` | `tmdb_api_base` | `https://api.themoviedb.org/3` | API 地址，反代只填域名会自动补 `/3` |
| `TMDB_IMAGE_BASE` | `tmdb_image_base` | `https://image.tmdb.org/t/p` | 图片地址，反代只填域名会自动补 `/t/p` |
| `TMDB_PROXY` | `tmdb_proxy` | 空 | HTTP 代理，如 `http://user:pass@host:port` |
| `REQUEST_INTERVAL_MS` | `request_interval_ms` | `250` | 两次 TMDB 请求最小间隔（100–10000） |
| `WRITE_MODE` | `write_mode` | `missing_only` | `missing_only` 仅补缺 / `overwrite` 覆盖已有；自动任务始终只补缺，手动重刮会覆盖 |
| `FANART` | `fanart` | `true` | 下载 `fanart.jpg` |
| `ACTORS` | `actors` | `true` | NFO 写入演员（含头像） |
| `CLEARLOGO` | `clearlogo` | `false` | 下载 `clearlogo.png` |
| `EPISODE_INFO` | `episode_info` | `true` | 写季/集 NFO 与分集缩略图 |
| `EXCLUDE_DIRS` | `exclude_dirs` | `#recycle,@eaDir,@Recycle,lost+found` | 排除目录（逗号/分号/换行分隔），不扫描不清理 |
| `WATCH` | `watch` | `true` | 启用文件监听（关闭后仅轮询） |
| `POLL_INTERVAL` | `poll_interval_sec` | `30` | 轮询兜底间隔（秒，5–86400） |
| `DEBOUNCE_MS` | `debounce_ms` | `1500` | 文件事件防抖（毫秒，100–60000） |
| `DRY_RUN` | `dry_run` | `false` | 演练模式：只记日志，不写不删 |

布尔值支持 `1/0`、`true/false`、`yes/no`、`on/off`。

## Web 面板与 API

面板地址：`http://NAS的IP:8666`（无鉴权，仅内网使用）。

- **顶部**：媒体根目录、版本号、运行状态（空闲 / 扫描中 / 刮削中 + 队列长度，演练模式显示 `DRY-RUN`）、立即扫描、设置
- **统计卡**：点击筛选
- **海报墙**：每张卡片显示海报、状态、类型、年份、TMDB ID、集数进度、目录、上次错误；按钮 `重新刮削`、`重新匹配 / 手动匹配`、`标为完成 / 恢复自动`、`清除`
- **运行日志**：最近 200 条

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| GET | `/api/status` | 版本、根目录、进度、统计、`tmdb_configured` |
| GET | `/api/items?q=&status=&media_type=&sort=&offset=&limit=` | 作品列表 |
| GET | `/api/poster?path=` | 读取库内海报图片 |
| POST | `/api/scan` | 触发全量对账 |
| POST | `/api/items/rescrape` | `{key, overwrite}` |
| POST | `/api/items/rematch` | `{key, tmdb_id, media_type}` |
| POST | `/api/items/manual` | `{key, done}` |
| POST | `/api/items/clear` | `{key}` |
| GET / PUT | `/api/settings` | 读取 / 保存设置（Key 以掩码返回，原样提交表示不修改） |
| GET | `/api/logs?limit=` | 最近日志 |

## 常见问题

- **网络挂载收不到文件事件**：程序有轮询兜底，把 `POLL_INTERVAL` 调小即可；日志出现"已启用文件监听"但事件不触发属正常现象
- **日志报 `permission denied` / 作品一直"待刮削"**：`PUID`/`PGID` 不是媒体目录属主；改对后 `docker compose up -d` 重建容器
- **TMDB Key 填了还是不工作**：看日志错误（401 = Key 无效，404 = ID 不存在，429 = 限速会自动重试）；国内网络可配 `TMDB_PROXY` 或反代 `TMDB_API_BASE` / `TMDB_IMAGE_BASE`
- **想把已有 NFO 整体重写**：面板点该作品的"重新刮削"，或在设置里把写入模式设为 `overwrite`（自动任务仍只补缺）
- **改设置后什么时候生效**：保存即生效，并自动清空失败退避、触发一次对账
- **找不到镜像 / 拉取失败**：先确认 [Docker Hub](https://hub.docker.com/r/abson2/strm-nas) 上存在该 `TAG`（如 `0.1.0` 或 `latest`）；若你设置了自定义 `DOCKERHUB_USER`，确认拼写正确且全小写；镜像由仓库 Actions 自动推送
- **端口被占用**：改 `.env` 的 `STRM_NAS_PORT`（只影响宿主机端口，容器内仍是 8666）

## 开发与发布

需要 Go 1.23+（本地不装 Go 也可以用 Docker 构建）。

```bash
go test ./...           # 单元测试 + 监听/增量/清理端到端测试（内置 mock TMDB，无需外网）
go test -race ./...
go vet ./...
make fmt                # gofmt -s
make build              # 产出 bin/strm-nas，版本取 git describe
make docker             # 本地构建镜像 strm-nas:<version>
python3 scripts/release_notes.py 0.1.0   # 预览某个版本的发布说明（从 CHANGELOG.md 提取）
```

代码结构：

```
cmd/strm-nas/          进程入口（配置、HTTP 服务、信号优雅退出）
internal/config/       进程级配置（环境变量 + 参数）
internal/settings/     运行期设置（settings.json + 环境变量锁定）
internal/logbuf/       内存环形日志
internal/naming/       命名解析（标题、年份、季集、TMDB 标签）
internal/tmdb/         TMDB v3/v4 客户端（重试、限速、反代、代理）
internal/scraper/      核心：扫描分组、匹配、NFO/图片写入、状态清单、对账、队列、监听、清理
internal/web/          面板与 JSON API（go:embed 内嵌前端）
scripts/               发布辅助脚本（从 CHANGELOG 提取发布说明）
.github/workflows/     CI / Docker Publish / Release
```

## 许可

[MIT](LICENSE)。本项目为独立实现，未复制 LitePan 源码；LitePan 本身使用 PolyForm Noncommercial 1.0.0 许可，与本项目许可证无关。
