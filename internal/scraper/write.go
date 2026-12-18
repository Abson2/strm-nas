package scraper

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"strm-nas/internal/settings"
	"strm-nas/internal/tmdb"
)

// writeSummary 一次作品写入的结果。
type writeSummary struct {
	Pending    *PendingState
	EPLocal    int
	EpTMDB     int
	EpScraped  int
	NoBackdrop bool
	NoLogo     bool
	NoActors   bool
	Written    int
	Planned    int
}

type writeCtx struct {
	m         *Manager
	ctx       context.Context
	w         Work
	cfg       settings.Settings
	client    *tmdb.Client
	detail    *tmdb.Detail
	doubt     bool
	overwrite bool
	files     map[string]GenFile
	written   int
	planned   int
}

// writeMetadata 将匹配到的 TMDB 信息写入作品目录：根 NFO、海报、背景、Logo，以及（按开关）季/集元数据。
// files 为作品的生成文件清单（会被原地修改，调用方负责持久化）。
func (m *Manager) writeMetadata(ctx context.Context, w Work, detail *tmdb.Detail, doubt bool, overwrite bool, cfg settings.Settings, client *tmdb.Client, files map[string]GenFile) (writeSummary, error) {
	if files == nil {
		files = map[string]GenFile{}
	}
	wc := &writeCtx{
		m: m, ctx: ctx, w: w, cfg: cfg, client: client, detail: detail,
		doubt: doubt, overwrite: overwrite, files: files,
	}
	summary, err := wc.run()
	summary.Written = wc.written
	summary.Planned = wc.planned
	return summary, err
}

func (wc *writeCtx) run() (writeSummary, error) {
	var summary writeSummary
	d := wc.detail
	cfg := wc.cfg
	mediaType := d.MediaType
	if mediaType == "" {
		mediaType = MediaTypeMovie
		d.MediaType = mediaType
	}

	// 演员节点
	var actors []nfoActor
	if cfg.Actors {
		for i, member := range d.TopCast(20) {
			order := member.Order
			if order < 0 {
				order = i
			}
			actors = append(actors, nfoActor{
				Name:  strings.TrimSpace(member.Name),
				Role:  member.CharacterName(),
				Order: order,
				Thumb: wc.client.ImageURL(member.ProfilePath, "h632"),
			})
		}
	}

	nfoPath, posterPath := MetaPaths(wc.w, mediaType)
	if wc.overwrite || !nfoLooksStandardPath(nfoPath) {
		nfo := buildWorkNFO(mediaType, d.DisplayTitle(), strconv.Itoa(d.ID), d.Overview, d.Year(), d.VoteAverage, d.GenreNames(), actors)
		data, err := marshalXML(nfo)
		if err != nil {
			return summary, fmt.Errorf("生成 NFO 失败：%w", err)
		}
		if err := wc.save(nfoPath, data, "root_nfo", ""); err != nil {
			return summary, fmt.Errorf("写入 NFO：%w", err)
		}
	} else {
		// 已有标准 NFO：仅补缺失演员与评分，不覆盖原有内容
		if err := wc.patchExistingNFO(nfoPath, actors, d.VoteAverage); err != nil {
			if cfg.Actors {
				wc.m.log.Warnf("补写 NFO 演员/评分失败，已跳过：%s：%v", relUnder(wc.m.root, nfoPath), err)
			}
		}
	}

	// 海报（必需）
	if (wc.overwrite || !fileExists(posterPath)) && strings.TrimSpace(d.PosterPath) != "" {
		if err := wc.saveImage(d.PosterPath, "original", posterPath, "poster", "", false); err != nil {
			return summary, err
		}
	}

	// 背景图（可选资源）
	summary.NoBackdrop = cfg.Fanart && strings.TrimSpace(d.BackdropPath) == ""
	if cfg.Fanart && (wc.overwrite || !workHasFanart(wc.w)) && strings.TrimSpace(d.BackdropPath) != "" {
		if err := wc.saveImage(d.BackdropPath, "original", FanartPath(wc.w), "fanart", "", true); err != nil {
			return summary, err
		}
	}

	// 透明 Logo（可选资源）
	if cfg.ClearLogo {
		logoPath, err := wc.client.FetchLogoPath(wc.ctx, mediaType, strconv.Itoa(d.ID), cfg.TMDBLanguage, d.OriginalLanguage)
		if err != nil {
			return summary, fmt.Errorf("获取 TMDB Logo 失败：%w", err)
		}
		summary.NoLogo = strings.TrimSpace(logoPath) == ""
		if (wc.overwrite || !workHasClearLogo(wc.w)) && strings.TrimSpace(logoPath) != "" {
			if err := wc.saveImage(logoPath, "original", ClearLogoPath(wc.w), "clearlogo", "", true); err != nil {
				return summary, err
			}
		}
	}

	// 季/集元数据
	epTMDB := 0
	if cfg.EpisodeInfo && mediaType == MediaTypeTV && wc.w.FlatFile == "" && d.ID > 0 {
		var err error
		epTMDB, err = wc.writeTVExtras(d.DisplayTitle())
		if err != nil {
			return summary, err
		}
	}

	// 集数进度与待刮削状态
	epLocal, epScraped := CountTVProgress(wc.w)
	summary.EPLocal = epLocal
	summary.EpScraped = epScraped
	summary.EpTMDB = epTMDB
	summary.NoActors = cfg.Actors && len(actors) == 0
	switch {
	case wc.doubt:
		summary.Pending = &PendingState{Status: "doubt", EPLocal: epLocal, EpTMDB: epTMDB}
	case !cfg.EpisodeInfo || mediaType != MediaTypeTV || wc.w.FlatFile != "":
		summary.Pending = nil
	case epTMDB > 0 && epLocal < epTMDB:
		summary.Pending = &PendingState{Status: "updating", EPLocal: epLocal, EpTMDB: epTMDB}
	case epTMDB > 0 && epLocal > epTMDB:
		summary.Pending = &PendingState{Status: "incomplete", EPLocal: epLocal, EpTMDB: epTMDB}
	case epLocal > 0 && epScraped < epLocal:
		summary.Pending = &PendingState{Status: "incomplete", EPLocal: epLocal, EpTMDB: epTMDB}
	default:
		summary.Pending = nil
	}
	return summary, nil
}

// save 写入文件并登记到作品生成清单。
func (wc *writeCtx) save(path string, data []byte, kind, source string) error {
	rel := relUnder(wc.m.root, path)
	if wc.cfg.DryRun {
		wc.planned++
		wc.m.log.Infof("[dry-run] 将写入 %s (%s)", rel, kind)
		return nil
	}
	if err := writeFileAtomic(path, data); err != nil {
		return err
	}
	wc.files[rel] = GenFile{Kind: kind, Source: source, Owned: true}
	wc.written++
	wc.m.log.Debugf("写入 %s (%s)", rel, kind)
	return nil
}

func (wc *writeCtx) patchExistingNFO(path string, actors []nfoActor, rating float64) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	out, changed1, err := appendActorsData(data, actors)
	if err != nil {
		return err
	}
	out, changed2, err := appendRatingData(out, rating)
	if err != nil {
		return err
	}
	if !changed1 && !changed2 {
		return nil
	}
	return wc.save(path, out, "root_nfo", "")
}

// saveImage 下载图片并写入目标路径。optional=true 时下载失败只记警告，不中断整部作品。
func (wc *writeCtx) saveImage(imagePath, size, destPath, kind, source string, optional bool) error {
	imagePath = strings.TrimSpace(imagePath)
	if imagePath == "" {
		return nil
	}
	data, err := wc.client.DownloadImage(wc.ctx, imagePath, size)
	if err != nil {
		if ctxErr := wc.ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		if optional {
			wc.m.log.Warnf("图片下载失败，已跳过（%s）：%s：%v", kind, relUnder(wc.m.root, destPath), err)
			return nil
		}
		return fmt.Errorf("下载图片失败（%s）：%w", kind, err)
	}
	if err := wc.save(destPath, data, kind, source); err != nil {
		return fmt.Errorf("写入图片失败（%s）：%w", kind, err)
	}
	return nil
}

// writeTVExtras 写入季海报、季 NFO、分集 NFO 与缩略图，返回本地正片季在 TMDB 的总集数。
func (wc *writeCtx) writeTVExtras(showTitle string) (epTMDB int, err error) {
	w := wc.w
	tvID := strconv.Itoa(wc.detail.ID)

	seasonPaths := map[int]string{}
	for _, sd := range LocalSeasonDirs(w.Dir) {
		seasonPaths[sd.Number] = sd.Path
	}
	episodeFiles := map[[2]int]string{}
	regularSeasons := map[int]bool{}
	for n := range seasonPaths {
		if n > 0 {
			regularSeasons[n] = true
		}
	}
	for _, abs := range w.Entries {
		sn, en := ParseStrmSeasonEpisode(abs)
		if sn == nil {
			continue
		}
		if _, ok := seasonPaths[*sn]; !ok {
			seasonPaths[*sn] = ""
		}
		if en == nil {
			continue
		}
		if SeasonDirConflictsFilename(abs, *sn) {
			wc.m.log.Warnf("跳过 %s：所在季目录与文件名季号(S%02d)不一致，请检查分季命名", wc.relOf(abs), *sn)
			continue
		}
		key := [2]int{*sn, *en}
		if _, exists := episodeFiles[key]; !exists {
			episodeFiles[key] = abs
		}
		if *sn > 0 && !IsSpecialsEpisodePath(abs) && !SeasonDirConflictsFilename(abs, *sn) {
			regularSeasons[*sn] = true
		}
	}

	seasons := make([]int, 0, len(seasonPaths))
	for n := range seasonPaths {
		seasons = append(seasons, n)
	}
	sort.Ints(seasons)

	// 季摘要（用于根目录季海报与集数兜底）
	summaries, err := wc.client.SeasonSummaries(wc.ctx, tvID)
	if err != nil {
		return 0, fmt.Errorf("获取季列表失败：%w", err)
	}
	summaryMap := map[int]tmdb.SeasonSummary{}
	for _, s := range summaries {
		summaryMap[s.SeasonNumber] = s
	}

	// 剧集根目录的季海报 seasonNN-poster.jpg
	for _, season := range seasons {
		s, ok := summaryMap[season]
		if !ok || strings.TrimSpace(s.PosterPath) == "" {
			continue
		}
		out := SeasonShowPosterPath(w.Dir, season)
		if !wc.overwrite && fileExists(out) {
			continue
		}
		if err := wc.saveImage(s.PosterPath, "original", out, "season_show_poster", fmt.Sprintf("season:%d", season), true); err != nil {
			return 0, err
		}
	}

	title := strings.TrimSpace(showTitle)
	if title == "" {
		title = w.DisplayName
	}

	for _, season := range seasons {
		if err := wc.ctx.Err(); err != nil {
			return 0, err
		}
		detail, err := wc.client.Season(wc.ctx, tvID, season)
		if err != nil {
			return 0, fmt.Errorf("获取第 %d 季详情失败：%w", season, err)
		}
		if detail == nil {
			return 0, fmt.Errorf("获取第 %d 季详情：返回为空", season)
		}

		// 季目录内的 season.nfo 与 poster.jpg
		if dir := seasonPaths[season]; dir != "" {
			seasonNfoPath := filepath.Join(dir, "season.nfo")
			if wc.overwrite || !fileExists(seasonNfoPath) {
				data, merr := marshalXML(buildSeasonNFO(season, detail.Name, detail.Overview, detail.AirDate))
				if merr != nil {
					return 0, fmt.Errorf("生成第 %d 季 NFO 失败：%w", season, merr)
				}
				if serr := wc.save(seasonNfoPath, data, "season_nfo", fmt.Sprintf("season:%d", season)); serr != nil {
					return 0, fmt.Errorf("写入第 %d 季 NFO：%w", season, serr)
				}
			}
			seasonPoster := filepath.Join(dir, "poster.jpg")
			if (wc.overwrite || !fileExists(seasonPoster)) && strings.TrimSpace(detail.PosterPath) != "" {
				if err := wc.saveImage(detail.PosterPath, "original", seasonPoster, "season_poster", fmt.Sprintf("season:%d", season), true); err != nil {
					return 0, err
				}
			}
		}

		// 分集 NFO 与缩略图（只写本地存在的分集）
		for _, ep := range detail.Episodes {
			strmPath, ok := episodeFiles[[2]int{season, ep.EpisodeNumber}]
			if !ok {
				continue
			}
			source := relUnder(wc.m.root, strmPath)
			stem := strings.TrimSuffix(strmPath, filepath.Ext(strmPath))
			epNfoPath := stem + ".nfo"
			if wc.overwrite || !fileExists(epNfoPath) {
				epTitle := strings.TrimSpace(ep.Name)
				if epTitle == "" {
					epTitle = fmt.Sprintf("第 %d 集", ep.EpisodeNumber)
				}
				epTMDBID := ""
				if ep.ID > 0 {
					epTMDBID = strconv.Itoa(ep.ID)
				}
				data, merr := marshalXML(buildEpisodeNFO(epTitle, title, ep.Overview, ep.AirDate, epTMDBID, season, ep.EpisodeNumber))
				if merr != nil {
					return 0, fmt.Errorf("生成 S%02dE%02d NFO 失败：%w", season, ep.EpisodeNumber, merr)
				}
				if serr := wc.save(epNfoPath, data, "episode_nfo", source); serr != nil {
					return 0, fmt.Errorf("写入 S%02dE%02d NFO：%w", season, ep.EpisodeNumber, serr)
				}
			}
			thumbPath := stem + "-thumb.jpg"
			if (wc.overwrite || !fileExists(thumbPath)) && strings.TrimSpace(ep.StillPath) != "" {
				if err := wc.saveImage(ep.StillPath, "w500", thumbPath, "episode_thumb", source, true); err != nil {
					return 0, err
				}
			}
		}

		// 本地正片季的有效集数：有 finale 时按 finale 截断，避免跨季绝对集号误判
		if season > 0 && regularSeasons[season] {
			n := effectiveSeasonEpisodeCount(detail)
			if n <= 0 {
				n = summaryMap[season].EpisodeCount
			}
			if n > 0 {
				epTMDB += n
			}
		}
	}
	return epTMDB, nil
}

// effectiveSeasonEpisodeCount 有 finale 标记时统计到 finale 为止的集数，否则取集列表长度。
func effectiveSeasonEpisodeCount(detail *tmdb.SeasonDetail) int {
	if detail == nil {
		return 0
	}
	fin := 0
	for _, ep := range detail.Episodes {
		if strings.EqualFold(ep.EpisodeType, "finale") && ep.EpisodeNumber > fin {
			fin = ep.EpisodeNumber
		}
	}
	if fin > 0 {
		n := 0
		for _, ep := range detail.Episodes {
			if ep.EpisodeNumber > 0 && ep.EpisodeNumber <= fin {
				n++
			}
		}
		if n > 0 {
			return n
		}
	}
	return len(detail.Episodes)
}

// relOf 返回相对媒体库根目录的路径，用于日志展示。
func (wc *writeCtx) relOf(abs string) string {
	if rel, err := filepath.Rel(wc.m.root, abs); err == nil {
		return filepath.ToSlash(rel)
	}
	return abs
}
