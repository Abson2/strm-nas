# Changelog

本项目遵循 [Keep a Changelog](https://keepachangelog.com/zh-CN/1.1.0/) 规范，版本号遵循 [语义化版本](https://semver.org/lang/zh-CN/)。

## [Unreleased]

### Changed

- Docker 标签规则：`latest` 只跟随正式发布标签，`main` 分支推送仅更新 `:main`；开发构建的版本号显示为 `dev-<commit>`
- 默认镜像地址指向官方镜像 `abson2/strm-nas`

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
