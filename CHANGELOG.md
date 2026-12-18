# Changelog

本项目遵循 [Keep a Changelog](https://keepachangelog.com/zh-CN/1.1.0/) 规范，版本号遵循 [语义化版本](https://semver.org/lang/zh-CN/)。

## [Unreleased]

## [0.2.1] - 2026-12-18

### Added

- **扫描缓存（减少频繁全量扫盘）**：数据目录持久化 `scan-cache.json`，记录每个目录的 mtime 与直属子目录 / `.strm` 文件名；定时轮询、文件监听与任务后对账只对 mtime 变化的目录重新 `readdir`，未变化目录直接复用缓存递归；启动、手动重建索引、保存设置仍完整扫描，另有 10 分钟周期完整校验兜底；库根 / 排除目录变化自动重置缓存，缓存损坏自动回退完整扫描；debug 日志输出「扫描完成：N 个目录（缓存命中 X，重新读取 Y）」

### Changed

- 刮削任务队列排空后才触发一次对账（after-job），批量刮削时不再每个任务结束都扫描一次目录

## [0.2.0] - 2026-12-18

### Added

- **回收站（防误删）**：删除媒体、删单集、清除刮削或「取消匹配并完成」时，刮削产物按原相对路径移入回收站（默认 `<数据目录>/trash`，支持 `trash_dir` / `TRASH_DIR` 自定义），跨文件系统自动复制后删源，重名追加时间戳；只移动刮削产物，绝不移动 `.strm` 与字幕；库内回收站自动排除扫描
- **LitePan 风格海报墙看板**：搜索、类型 / 状态（已刮削 / 匹配存疑 / 待刮削）/ 目录 / 追更中筛选、添加时间与上映年份排序、无限加载；作品详情（海报预览、评分、类型、简介、演职人员、分集列表、刮削信息、上一部 / 下一部）；重新匹配（TMDB 搜索候选 + 海报，支持纯数字 TMDB ID）、重新刮削、确认当前匹配、标记完成 / 恢复、设为完结 / 取消完结、取消匹配并完成；命名提示
- **看板 API**：`GET /api/items/detail`、`GET /api/dirs`、`GET /api/tmdb/search`、`GET /api/tmdb/image`、`POST /api/items/confirm`、`POST /api/items/finish`；`/api/items` 支持 `status` 分组、`dir`、`tv_state` 与 `added_desc` / `added_asc` / `year_asc` 排序
- 设置面板新增「回收站目录」，环境变量 `TRASH_DIR` 可锁定

### Changed

- Docker 标签规则：`latest` 只跟随正式发布标签，`main` 分支推送仅更新 `:main`；开发构建的版本号显示为 `dev-<commit>`
- 默认镜像地址指向官方镜像 `abson2/strm-nas`
- 环境变量为空白值时不再锁定对应面板字段（例如 `TMDB_API_KEY=` 留空时仍可在面板填写）
- README、仓库简介与 `docker-compose.yml` 精简重写为简短中文版

## [0.1.0] - 2026-12-18

首个公开版本。

### Added

- **自动刮削守护进程**：启动即全量对账，为缺失 NFO / 海报等元数据的作品排队刮削；已完整的作品不会重复请求 TMDB
- **TMDB 接入**：支持 v3 API Key 与 v4 Read Access Token；API / 图片反代地址自动补 `/3`、`/t/p`；支持 HTTP 代理；请求间隔限速与 429 / 5xx 重试
- **与 LitePan 兼容的产物命名**：电影/剧集根 NFO、`poster.jpg`、`fanart.jpg`、`clearlogo.png`、`seasonNN-poster.jpg`、季目录 `season.nfo` / `poster.jpg`、分集 `<stem>.nfo` 与 `<stem>-thumb.jpg`；根目录散落 `.strm` 使用带前缀命名（`<stem>-poster.jpg` 等）
- **只补缺写入模式**：已有标准 NFO 不覆盖，仅追加缺失的演员与评分；手动"重新刮削"或"重新匹配"才覆盖
- **匹配策略**：NFO TMDB ID → 状态缓存 → 文件名 TMDB 标签（`[tmdbid=123]` / `{tmdb-123}`）→ 标题 + 年份搜索；存疑结果单独标记，可在面板手动指定 TMDB ID
- **剧集追更**：`updating`（本地集数落后）/ `incomplete`（集数异常）状态；季终集（finale）截断、特别篇不计入正片进度、季目录与文件名季号冲突时跳过并告警
- **增量刮削**：`fsnotify` 递归监听 + 防抖 + 定时轮询兜底；忽略自身生成的 `.nfo` / 图片事件，不会自激
- **删除同步清理**：整部删除、单集删除、季目录消失均按生成清单 + 标准命名清理对应产物，绝不删除 `.strm` 与字幕
- **失败退避重试**：15 分钟起步指数退避，上限 6 小时
- **演练模式**：`DRY_RUN=true` 只记日志，不写、不删任何文件
- **Web 面板**（内嵌前端，单二进制）：统计卡筛选、海报墙、搜索 / 状态 / 类型 / 排序、运行日志、重新刮削、手动匹配、标为完成 / 恢复自动、清除刮削文件、全部设置项可视化修改
- **设置与环境变量锁定**：设置持久化到 `data/settings.json`；被环境变量固定的字段在面板中只读；API Key 掩码返回，环境变量提供的 Key 不写入磁盘
- **部署物**：多阶段 `Dockerfile`（alpine、非 root、HEALTHCHECK、amd64/arm64）、`docker-compose.yml`、`.env.example`、`Makefile`
- **GitHub Actions**：CI（gofmt / vet / 测试含 race）、Docker Publish（多架构推 Docker Hub）、Release（跨平台二进制 + GitHub Release）
