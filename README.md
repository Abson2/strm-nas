# STRM-nas

[![CI](https://github.com/Abson2/strm-nas/actions/workflows/ci.yml/badge.svg)](https://github.com/Abson2/strm-nas/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/Abson2/strm-nas?include_prereleases)](https://github.com/Abson2/strm-nas/releases)
[![Docker Hub](https://img.shields.io/docker/v/abson2/strm-nas?label=docker%20hub)](https://hub.docker.com/r/abson2/strm-nas)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

NAS 本地 `.strm` 影视库自动刮削守护进程：扫描目录、从 TMDB 拉取元数据、在 `.strm` 旁写入 NFO / 海报 / 背景 / Logo / 季集信息；实时监听增量，删除时把刮削产物移入回收站。

**不移动、不改名、不删除 `.strm`，不改变原有目录结构。** 单二进制，内嵌中文海报墙看板。

> 灵感来自 [LitePan](https://github.com/Ponphil/LitePan) 的 STRM 刮削能力，独立重写的精简版；只做本地 `.strm` 刮削，产物命名与 LitePan 兼容。

## 快速开始（照抄即可）

只需要准备两样东西：

1. NAS 上一个已整理好的 `.strm` 影视库目录（下面示例为 `/volume1/影视/strm`，换成你的实际路径）
2. TMDB API Key（到 [themoviedb.org](https://www.themoviedb.org/) 注册后在 Settings → API 申请；也可以先不填，启动后在面板「设置」里填）

### 方式一：直接写 docker-compose.yml（最简单）

SSH 登录 NAS 后执行：

```bash
mkdir -p /volume1/docker/strm-nas
cd /volume1/docker/strm-nas
vi docker-compose.yml
```

把下面整段粘进去，**只改 `volumes` 的媒体目录和 `user` 两处**，保存：

```yaml
services:
  strm-nas:
    image: abson2/strm-nas:latest
    container_name: strm-nas
    restart: unless-stopped
    ports:
      - "8666:8666"
    environment:
      TMDB_API_KEY: ""
    user: "1000:1000"
    volumes:
      - /volume1/影视/strm:/media    # 改成你的 .strm 影视库根目录
      - ./data:/app/data             # 数据与回收站，保持默认即可
```

- `user: "1000:1000"`：运行用户/组，必须对媒体目录有写权限；SSH 执行 `id 你的用户名` 查看，群晖常见 `1026:100`，unRAID 常见 `99:100`
- `TMDB_API_KEY`：可以填 Key，也可以保持 `""`，启动后在面板里填

启动：

```bash
docker compose up -d
docker compose logs -f strm-nas   # 看到「Web 面板已启动」即成功，按 Ctrl+C 退出日志
```

浏览器打开 `http://NAS的IP:8666`。首次启动会自动全量扫描并刮削，之后持续监听目录变化。以后升级只需 `docker compose pull && docker compose up -d`。

### 方式二：使用 `.env` 文件（仓库默认文件即此方式）

同目录下 `docker-compose.yml` 内容：

```yaml
services:
  strm-nas:
    image: abson2/strm-nas:${TAG:-latest}
    container_name: strm-nas
    restart: unless-stopped
    ports:
      - "${STRM_NAS_PORT:-8666}:8666"
    environment:
      TMDB_API_KEY: ${TMDB_API_KEY:-}
    user: "${PUID:-1000}:${PGID:-1000}"
    volumes:
      - "${STRM_MEDIA_PATH:-./media}:/media"
      - "${STRM_DATA_PATH:-./data}:/app/data"
```

同目录下新建 `.env`，内容：

```dotenv
# 必改：.strm 影视库根目录
STRM_MEDIA_PATH=/volume1/影视/strm
# 数据目录（状态、设置、回收站），默认即可
STRM_DATA_PATH=./data
# 面板端口
STRM_NAS_PORT=8666
# 运行用户，必须对媒体目录有写权限
PUID=1000
PGID=1000
# 镜像版本：建议固定版本号（如 0.2.0）；latest 跟随最新版
TAG=latest
# TMDB Key：可留空，启动后在面板「设置」里填写
TMDB_API_KEY=
```

也可以直接下载仓库里的样例文件，改完 `.env` 再启动：

```bash
curl -fsSLO https://raw.githubusercontent.com/Abson2/strm-nas/main/docker-compose.yml
curl -fsSLO https://raw.githubusercontent.com/Abson2/strm-nas/main/.env.example
mv .env.example .env
docker compose up -d
```

> 不想用 SSH？群晖 Container Manager、飞牛 Docker、unRAID 的 Compose 面板里新建项目，把上面的 `docker-compose.yml` 和 `.env` 内容分别贴进去即可。

面板首页即海报墙：支持搜索、类型 / 状态 / 目录 / 追更中筛选、作品详情与分集、重新匹配 / 重新刮削、设为完结等。镜像：`abson2/strm-nas`（[Docker Hub](https://hub.docker.com/r/abson2/strm-nas)，linux/amd64 + arm64，随 GitHub Release 自动构建）。也可下载 [GitHub Releases](https://github.com/Abson2/strm-nas/releases) 的独立二进制运行。

## 环境变量

| 变量 | 必填 | 默认 | 说明 |
| --- | --- | --- | --- |
| `STRM_MEDIA_PATH` | 是 | `./media` | 宿主机 `.strm` 影视库根目录，挂载到容器 `/media`，需可写 |
| `STRM_DATA_PATH` | 否 | `./data` | 数据目录，挂载到 `/app/data`：状态、设置、回收站、扫描缓存 |
| `STRM_NAS_PORT` | 否 | `8666` | 面板端口 |
| `PUID` / `PGID` | 否 | `1000` | 运行用户，需对媒体目录有写权限（`id 用户名` 查询） |
| `TAG` | 否 | `latest` | 镜像版本，生产建议固定为具体版本号 |
| `TMDB_API_KEY` | 否 | 空 | TMDB v3 Key 或 v4 Token；留空可在面板「设置」里填 |
| `TRASH_DIR` | 否 | 数据目录/trash | 回收站目录；也可在面板设置里改。相对路径按数据目录解析 |
| `TZ` / `LOG_LEVEL` | 否 | `Asia/Shanghai` / `info` | 时区与日志级别 |

面板里的设置同样可改：TMDB 语言 / 反代地址 / 代理、写入模式、轮询与监听周期、背景图 / Logo / 演员 / 季集开关、排除目录、回收站目录等。被环境变量固定的字段在面板中只读，如需修改请改 compose 后重建容器。

## 回收站（防误删）

删除媒体、删单集、清除刮削或「取消匹配并完成」时，刮削产物不会直接删除，而是按原相对路径移入回收站：

```
<回收站>/<作品相对路径>/<原文件>
# 例：/app/data/trash/电影/黑客帝国 (1999)/poster.jpg
```

- 默认 `<数据目录>/trash`；可设置 `trash_dir` / `TRASH_DIR`，建议放在媒体库盘之外或独立挂载
- 跨文件系统自动「复制 + 删源」，重名文件追加时间戳，不覆盖回收站里已有文件
- 只移动程序生成的刮削文件（NFO、海报、背景、Logo、缩略图等），**绝不移动 `.strm` 与字幕**
- 回收站若配置在媒体库内，会被自动排除扫描与监听

## 刮削产物与规则

- 电影：`<stem>.nfo`、`poster.jpg`、`fanart.jpg`、`clearlogo.png`
- 剧集：`tvshow.nfo`、`poster.jpg`、`seasonNN-poster.jpg`、`Season NN/season.nfo`、`Season NN/poster.jpg`、分集 `<stem>.nfo` 与 `<stem>-thumb.jpg`
- 库根散落 `.strm`：`<stem>-poster.jpg`、`<stem>.nfo` 等带前缀命名
- 已有标准 NFO 默认不覆盖，只补齐缺失的演员与评分；手动「重新刮削 / 重新匹配」才覆盖
- 匹配顺序：NFO TMDB ID → 本地缓存 → 文件名 TMDB 标签 → 标题 + 年份搜索；不确定的标为「匹配存疑」，可在面板确认或重新匹配
- 增量：`fsnotify` 监听 + 轮询兜底；剧集区分「追更中 / 完结 / 集数异常」
- 失败指数退避重试（15 分钟起，上限 6 小时）；`DRY_RUN=true` 只记日志不动文件

## 扫描缓存

- 定时轮询与文件监听触发的对账会复用目录缓存（`<数据目录>/scan-cache.json`）：只对目录 mtime 有变化的目录重新 `readdir`，未变化目录直接用缓存继续递归，不再每次都整库扫盘
- 启动、手动「重建索引」、保存设置等显式操作仍完整扫描；每 10 分钟自动完整校验一次兜底（少数网络挂载目录 mtime 更新不及时时，最多 10 分钟内发现变化）
- 删除 `scan-cache.json` 可安全重建，不影响刮削状态（状态在 `state.json`）

## 看板

LitePan 风格海报墙：搜索、类型 / 状态 / 目录 / 追更中筛选、排序、重建索引、命名提示、加载更多；作品详情含海报预览、评分、类型、简介、演职人员、分集列表与刮削信息；支持重新匹配（TMDB 搜索候选 + 海报）、重新刮削、确认当前匹配、标记完成 / 恢复、设为完结 / 取消完结、取消匹配并完成、清除（移入回收站）。底部可展开运行日志。

> 面板与 API 无登录鉴权，请勿直接暴露公网；远程访问建议走 VPN / 内网穿透 / 带认证的反向代理。

## 开发

```bash
go test ./...
go build -o strm-nas ./cmd/strm-nas
```

发布流程：推送 `v*` 标签触发 GitHub Release 与 Docker Hub 多架构镜像构建；推送 `main` 仅发布测试镜像 `:main`。

## 许可

[MIT](LICENSE)
