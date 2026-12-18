package scraper

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"strm-nas/internal/tmdb"
)

// TMDBCandidate 手动匹配时的 TMDB 搜索结果条目。
type TMDBCandidate struct {
	ID            int     `json:"id"`
	Title         string  `json:"title"`
	OriginalTitle string  `json:"original_title,omitempty"`
	Year          int     `json:"year,omitempty"`
	MediaType     string  `json:"media_type"`
	Overview      string  `json:"overview,omitempty"`
	Rating        float64 `json:"rating,omitempty"`
	PosterURL     string  `json:"poster_url,omitempty"`
}

// ActorView 演职人员（来自根 NFO）。
type ActorView struct {
	Name string `json:"name"`
	Role string `json:"role,omitempty"`
}

// EpisodeView 分集条目。
type EpisodeView struct {
	Season   int    `json:"season"`
	Episode  int    `json:"episode"`
	Title    string `json:"title,omitempty"`
	Aired    string `json:"aired,omitempty"`
	Scraped  bool   `json:"scraped"`
	ThumbURL string `json:"thumb_url,omitempty"`
}

// SeasonView 季度及其本地分集。
type SeasonView struct {
	Season   int           `json:"season"`
	Name     string        `json:"name"`
	Count    int           `json:"count"`
	Scraped  int           `json:"scraped"`
	Episodes []EpisodeView `json:"episodes"`
}

// ItemDetail 作品详情（看板详情面板使用）。
type ItemDetail struct {
	ItemView
	Path     string       `json:"path"` // 相对媒体库根目录的位置，例如 /电影/黑客帝国 (1999)
	Genres   []string     `json:"genres"`
	Actors   []ActorView  `json:"actors"`
	Seasons  []SeasonView `json:"seasons,omitempty"`
	Finished bool         `json:"finished"`
}

// ListDirs 返回媒体库根目录下的顶层目录（供看板「全部目录」筛选）。
func (m *Manager) ListDirs() []string {
	cfg := m.st.Get()
	excludes := normalizeExcludeDirs(m.excludeDirsForScan(cfg))
	entries, err := os.ReadDir(m.root)
	if err != nil {
		return []string{}
	}
	dirs := make([]string, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		name := e.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		if isExcludedRel(name, excludes) {
			continue
		}
		dirs = append(dirs, name)
	}
	sort.Strings(dirs)
	return dirs
}

// WorkDetail 返回单部作品的详情：NFO 中的类型/演员/简介，以及剧集分集与刮削状态。
func (m *Manager) WorkDetail(key string) (*ItemDetail, error) {
	key = strings.TrimSpace(key)
	if key == "" {
		return nil, fmt.Errorf("缺少作品标识")
	}
	m.stateMu.Lock()
	var cp *WorkState
	if ws := m.state.Works[key]; ws != nil {
		cp = cloneWorkState(ws)
	}
	m.stateMu.Unlock()
	if cp == nil {
		return nil, fmt.Errorf("作品不存在：%s", key)
	}

	cfg := m.st.Get()
	works, _ := ScanWorks(m.root, m.excludeDirsForScan(cfg))
	var w *Work
	for i := range works {
		if works[i].Key == key {
			wi := works[i]
			w = &wi
			break
		}
	}

	d := &ItemDetail{
		ItemView: buildItemView(cp),
		Finished: cp.Finished,
		Path:     "/" + key,
		Genres:   []string{},
		Actors:   []ActorView{},
	}
	if w == nil {
		return d, nil
	}
	if w.FlatFile != "" && len(w.EntriesRel) > 0 {
		d.Path = "/" + filepath.ToSlash(w.EntriesRel[0])
	} else if rel := strings.Trim(filepath.ToSlash(w.RelDir), "/"); rel != "" {
		d.Path = "/" + rel
	} else {
		d.Path = "/"
	}

	mt := ResolveMediaType(*w)
	if meta, ok := readWorkNFOMeta(*w, mt); ok {
		d.Genres = meta.Genres
		if d.Genres == nil {
			d.Genres = []string{}
		}
		for _, a := range meta.Actors {
			name := strings.TrimSpace(a.Name)
			if name == "" {
				continue
			}
			d.Actors = append(d.Actors, ActorView{Name: name, Role: strings.TrimSpace(a.Role)})
		}
		if s := strings.TrimSpace(meta.Overview); s != "" {
			d.Overview = s
		}
		if meta.Rating > 0 {
			d.Rating = meta.Rating
		}
	}
	if d.MediaType == MediaTypeTV && w.FlatFile == "" {
		d.Seasons = buildSeasonViews(m.root, *w)
	}
	return d, nil
}

// buildSeasonViews 根据本地 .strm 与已写入的分集 NFO 组装季度/分集列表。
func buildSeasonViews(root string, w Work) []SeasonView {
	bySeason := map[int]map[int]EpisodeView{}
	for _, abs := range w.Entries {
		sn, en := ParseStrmSeasonEpisode(abs)
		if sn == nil || en == nil {
			continue
		}
		if SeasonDirConflictsFilename(abs, *sn) {
			continue
		}
		epMap := bySeason[*sn]
		if epMap == nil {
			epMap = map[int]EpisodeView{}
			bySeason[*sn] = epMap
		}
		if _, exists := epMap[*en]; exists {
			continue
		}
		stem := strings.TrimSuffix(abs, filepath.Ext(abs))
		title, aired := readEpisodeNFOTitle(stem + ".nfo")
		thumb := ""
		for _, cand := range []string{stem + "-thumb.jpg", stem + "-thumb.png"} {
			if fileExists(cand) {
				thumb = "/api/poster?path=" + url.QueryEscape(relUnder(root, cand))
				break
			}
		}
		epMap[*en] = EpisodeView{
			Season:   *sn,
			Episode:  *en,
			Title:    title,
			Aired:    aired,
			Scraped:  fileExists(stem + ".nfo"),
			ThumbURL: thumb,
		}
	}
	seasonNums := make([]int, 0, len(bySeason))
	for n := range bySeason {
		seasonNums = append(seasonNums, n)
	}
	sort.Ints(seasonNums)

	out := make([]SeasonView, 0, len(seasonNums))
	for _, n := range seasonNums {
		epMap := bySeason[n]
		eps := make([]EpisodeView, 0, len(epMap))
		scraped := 0
		for _, ep := range epMap {
			if ep.Scraped {
				scraped++
			}
			eps = append(eps, ep)
		}
		sort.Slice(eps, func(i, j int) bool { return eps[i].Episode < eps[j].Episode })
		name := fmt.Sprintf("第 %d 季", n)
		if n == 0 {
			name = "特别篇"
		}
		out = append(out, SeasonView{
			Season:   n,
			Name:     name,
			Count:    len(eps),
			Scraped:  scraped,
			Episodes: eps,
		})
	}
	return out
}

// SearchCandidates 供看板「重新匹配」使用：按片名搜索 TMDB，或按纯数字 TMDB ID 直接查询详情。
func (m *Manager) SearchCandidates(ctx context.Context, mediaType, query string) ([]TMDBCandidate, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, fmt.Errorf("请输入片名或 TMDB ID")
	}
	cfg := m.st.Get()
	if strings.TrimSpace(cfg.TMDBAPIKey) == "" {
		return nil, fmt.Errorf("尚未配置 TMDB API Key，请先在设置里填写")
	}
	mt := strings.ToLower(strings.TrimSpace(mediaType))
	types := []string{MediaTypeMovie, MediaTypeTV}
	switch mt {
	case "", "all":
	case MediaTypeMovie, MediaTypeTV:
		types = []string{mt}
	default:
		return nil, fmt.Errorf("作品类型无效：%s", mediaType)
	}

	client := m.newClient(cfg)
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()

	out := make([]TMDBCandidate, 0, 12)
	if isAllDigits(query) {
		for _, t := range types {
			d, err := client.Detail(ctx, t, query)
			if err != nil {
				if errors.Is(err, tmdb.ErrNotFound) {
					continue
				}
				return nil, fmt.Errorf("TMDB 查询失败：%w", err)
			}
			out = append(out, candidateFromDetail(d, t))
		}
		return out, nil
	}

	for _, t := range types {
		results, err := client.Search(ctx, t, query, nil)
		if err != nil {
			if errors.Is(err, tmdb.ErrNotFound) {
				continue
			}
			return nil, fmt.Errorf("TMDB 搜索失败：%w", err)
		}
		for _, r := range results {
			title := r.DisplayTitle()
			if title == "" {
				title = r.DisplayOriginal()
			}
			year := 0
			if y := r.Year(); y != nil {
				year = *y
			}
			c := TMDBCandidate{
				ID:            r.ID,
				Title:         title,
				OriginalTitle: r.DisplayOriginal(),
				Year:          year,
				MediaType:     t,
				Overview:      truncateRunes(r.Overview, 120),
				Rating:        r.VoteAverage,
			}
			if p := strings.TrimSpace(r.PosterPath); p != "" {
				c.PosterURL = "/api/tmdb/image?size=w185&path=" + url.QueryEscape(p)
			}
			out = append(out, c)
			if len(out) >= 20 {
				return out, nil
			}
		}
	}
	return out, nil
}

func candidateFromDetail(d *tmdb.Detail, mediaType string) TMDBCandidate {
	title := d.DisplayTitle()
	if title == "" {
		title = strings.TrimSpace(d.OriginalTitle)
	}
	if title == "" {
		title = strings.TrimSpace(d.OriginalName)
	}
	orig := strings.TrimSpace(d.OriginalTitle)
	if orig == "" {
		orig = strings.TrimSpace(d.OriginalName)
	}
	year := 0
	if y := d.Year(); y != nil {
		year = *y
	}
	c := TMDBCandidate{
		ID:            d.ID,
		Title:         title,
		OriginalTitle: orig,
		Year:          year,
		MediaType:     mediaType,
		Overview:      truncateRunes(d.Overview, 120),
		Rating:        d.VoteAverage,
	}
	if p := strings.TrimSpace(d.PosterPath); p != "" {
		c.PosterURL = "/api/tmdb/image?size=w185&path=" + url.QueryEscape(p)
	}
	return c
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// FetchTMDBImage 代理下载 TMDB 图片（供手动匹配候选海报使用，避免浏览器直连图片站）。
func (m *Manager) FetchTMDBImage(ctx context.Context, imagePath, size string) ([]byte, error) {
	imagePath = strings.TrimSpace(imagePath)
	if !strings.HasPrefix(imagePath, "/") || strings.Contains(imagePath, "..") || strings.Contains(imagePath, "\\") || strings.Contains(imagePath, "://") {
		return nil, fmt.Errorf("图片路径无效")
	}
	switch size {
	case "", "w92", "w154", "w185", "w300", "w342", "w500", "w780":
	default:
		return nil, fmt.Errorf("图片尺寸无效")
	}
	cfg := m.st.Get()
	client := m.newClient(cfg)
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	return client.DownloadImage(ctx, imagePath, size)
}

func truncateRunes(s string, n int) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
