package scraper

import (
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"strm-nas/internal/naming"
)

const stateVersion = 1

// 作品状态（展示给面板）。
const (
	StatusOK         = "ok"
	StatusMiss       = "miss"
	StatusDoubt      = "doubt"
	StatusUpdating   = "updating"
	StatusIncomplete = "incomplete"
	StatusManual     = "manual"
)

// GenFile 记录由本程序写入的刮削文件，用于删除媒体时同步清理。
type GenFile struct {
	Kind   string `json:"kind"`
	Source string `json:"source,omitempty"` // 关联的 .strm 相对路径，或 "season:N"
	Owned  bool   `json:"owned,omitempty"`
}

// PendingState 追更/存疑状态。
type PendingState struct {
	Status  string `json:"status"` // doubt | updating | incomplete
	EPLocal int    `json:"ep_local,omitempty"`
	EpTMDB  int    `json:"ep_tmdb,omitempty"`
}

// WorkState 一部作品的持久化状态。
type WorkState struct {
	Key          string             `json:"key"`
	MediaType    string             `json:"media_type,omitempty"`
	Title        string             `json:"title,omitempty"`
	Year         *int               `json:"year,omitempty"`
	TMDBID       string             `json:"tmdb_id,omitempty"`
	Overview     string             `json:"overview,omitempty"`
	Rating       float64            `json:"rating,omitempty"`
	Status       string             `json:"status,omitempty"`
	Doubt        bool               `json:"doubt,omitempty"`
	Pending      *PendingState      `json:"pending,omitempty"`
	EPLocal      int                `json:"ep_local,omitempty"`
	EpTMDB       int                `json:"ep_tmdb,omitempty"`
	EpScraped    int                `json:"ep_scraped,omitempty"`
	HasNFO       bool               `json:"has_nfo,omitempty"`
	HasPoster    bool               `json:"has_poster,omitempty"`
	HasActors    bool               `json:"has_actors,omitempty"`
	HasFanart    bool               `json:"has_fanart,omitempty"`
	HasLogo      bool               `json:"has_logo,omitempty"`
	PosterRel    string             `json:"poster_rel,omitempty"`
	Strm         []string           `json:"strm,omitempty"`
	Generated    map[string]GenFile `json:"generated,omitempty"`
	NoBackdrop   bool               `json:"no_backdrop,omitempty"`
	NoLogo       bool               `json:"no_logo,omitempty"`
	NoActors     bool               `json:"no_actors,omitempty"`
	ManualDone   bool               `json:"manual_done,omitempty"`
	Finished     bool               `json:"finished,omitempty"` // 手动设为完结：不再自动刮削
	Ended        bool               `json:"ended,omitempty"`    // TMDB 播出状态为 Ended
	AddedAt      string             `json:"added_at,omitempty"` // 首次发现时间（排序用）
	LastError    string             `json:"last_error,omitempty"`
	LastScrapeAt string             `json:"last_scrape_at,omitempty"`
	NextRetryAt  string             `json:"next_retry_at,omitempty"`
	RetryCount   int                `json:"retry_count,omitempty"`
	UpdatedAt    string             `json:"updated_at,omitempty"`
}

// State 全部作品状态。
type State struct {
	Version int                   `json:"version"`
	Works   map[string]*WorkState `json:"works"`
}

func newWorkState(key string) *WorkState {
	return &WorkState{Key: key, Generated: map[string]GenFile{}}
}

func cloneWorkState(in *WorkState) *WorkState {
	if in == nil {
		return nil
	}
	out := *in
	out.Generated = make(map[string]GenFile, len(in.Generated))
	for k, v := range in.Generated {
		out.Generated[k] = v
	}
	if in.Strm != nil {
		out.Strm = append([]string(nil), in.Strm...)
	}
	if in.Year != nil {
		y := *in.Year
		out.Year = &y
	}
	if in.Pending != nil {
		p := *in.Pending
		out.Pending = &p
	}
	return &out
}

func loadState(path string) (*State, error) {
	st := &State{Version: stateVersion, Works: map[string]*WorkState{}}
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return st, nil
		}
		return st, err
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		return st, nil
	}
	var disk State
	if err := json.Unmarshal(data, &disk); err != nil {
		// 状态文件损坏：备份后重建，避免无法启动
		backup := path + ".corrupt"
		_ = os.WriteFile(backup, data, 0o644)
		return st, err
	}
	if disk.Works == nil {
		disk.Works = map[string]*WorkState{}
	}
	for k, ws := range disk.Works {
		if ws == nil {
			delete(disk.Works, k)
			continue
		}
		if ws.Generated == nil {
			ws.Generated = map[string]GenFile{}
		}
		if ws.Key == "" {
			ws.Key = k
		}
	}
	disk.Version = stateVersion
	return &disk, nil
}

func saveState(path string, st *State) error {
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return writeFileAtomic(path, data)
}

// ---------- 状态刷新 ----------

// refreshWorkStateLocked 根据磁盘现状刷新作品状态字段（调用方需持有 stateMu 与 opMu）。
func (m *Manager) refreshWorkStateLocked(w Work, ws *WorkState) {
	ws.Key = w.Key
	ws.Strm = append([]string(nil), w.EntriesRel...)

	mediaType := ResolveMediaType(w)
	ws.MediaType = mediaType
	ws.HasNFO = workHasNFO(w, mediaType)
	ws.HasPoster = workHasPoster(w, mediaType)
	ws.HasActors = workHasActors(w, mediaType)
	ws.HasFanart = workHasFanart(w)
	ws.HasLogo = workHasClearLogo(w)

	ws.PosterRel = ""
	if ws.HasPoster {
		ws.PosterRel = relUnder(m.root, workPosterFile(w, mediaType))
	}

	// 标题/年份：优先已有 NFO，其次目录名解析
	parsed := naming.ParseDirName(w.DisplayName)
	title := strings.TrimSpace(parsed.Title)
	if title == "" {
		title = w.DisplayName
	}
	year := parsed.Year
	if meta, ok := readWorkNFOMeta(w, mediaType); ok {
		if meta.Title != "" {
			title = meta.Title
		}
		if meta.Year != nil {
			year = meta.Year
		}
		if meta.TMDBID != "" {
			ws.TMDBID = meta.TMDBID
		}
		if meta.Overview != "" {
			ws.Overview = meta.Overview
		}
		if meta.Rating > 0 {
			ws.Rating = meta.Rating
		}
	}
	ws.Title = title
	ws.Year = year
	if ws.AddedAt == "" {
		ws.AddedAt = time.Now().Format(time.RFC3339)
	}

	if mediaType == MediaTypeTV && w.FlatFile == "" {
		ws.EPLocal, ws.EpScraped = CountTVProgress(w)
	} else {
		ws.EPLocal, ws.EpScraped = 0, 0
	}
	if ws.Pending != nil && ws.Pending.EpTMDB > 0 {
		ws.EpTMDB = ws.Pending.EpTMDB
	}

	// 清理清单中已不存在的文件记录
	for rel := range ws.Generated {
		abs := filepath.Join(m.root, filepath.FromSlash(rel))
		if !fileExists(abs) {
			delete(ws.Generated, rel)
		}
	}

	ws.Status = deriveStatus(ws)
	ws.UpdatedAt = time.Now().Format(time.RFC3339)
}

// workNeedsScrape 判断作品是否还需要（增量）刮削，见 manager.go 的 needsScrape。

// ---------- 面板列表 ----------

// Stats 作品统计。
type Stats struct {
	Total      int `json:"total"`
	OK         int `json:"ok"`
	Miss       int `json:"miss"`
	Doubt      int `json:"doubt"`
	Updating   int `json:"updating"`
	Incomplete int `json:"incomplete"`
	Manual     int `json:"manual"`
}

// ItemView 面板展示的作品条目。
type ItemView struct {
	Key          string  `json:"key"`
	Folder       string  `json:"folder"`
	Title        string  `json:"title"`
	Year         *int    `json:"year,omitempty"`
	MediaType    string  `json:"media_type"`
	Status       string  `json:"status"`
	TVState      string  `json:"tv_state,omitempty"` // 剧集：updating=追更中 / ended=完结
	Finished     bool    `json:"finished"`
	AddedAt      string  `json:"added_at,omitempty"`
	TMDBID       string  `json:"tmdb_id,omitempty"`
	Overview     string  `json:"overview,omitempty"`
	Rating       float64 `json:"rating,omitempty"`
	Pending      string  `json:"pending,omitempty"`
	EPLocal      int     `json:"ep_local,omitempty"`
	EpTMDB       int     `json:"ep_tmdb,omitempty"`
	EpScraped    int     `json:"ep_scraped,omitempty"`
	FileCount    int     `json:"file_count"`
	HasNFO       bool    `json:"has_nfo"`
	HasPoster    bool    `json:"has_poster"`
	HasFanart    bool    `json:"has_fanart"`
	HasLogo      bool    `json:"has_logo"`
	PosterURL    string  `json:"poster_url,omitempty"`
	ManualDone   bool    `json:"manual_done"`
	LastError    string  `json:"last_error,omitempty"`
	LastScrapeAt string  `json:"last_scrape_at,omitempty"`
	RetryCount   int     `json:"retry_count,omitempty"`
}

// ItemQuery 列表查询。
type ItemQuery struct {
	Keyword   string
	Status    string
	MediaType string
	TVState   string
	Dir       string
	Sort      string
	Offset    int
	Limit     int
}

// ItemResult 列表结果。
type ItemResult struct {
	Items   []ItemView `json:"items"`
	Total   int        `json:"total"`
	Offset  int        `json:"offset"`
	Limit   int        `json:"limit"`
	HasMore bool       `json:"has_more"`
	Stats   Stats      `json:"stats"`
}

func buildItemView(ws *WorkState) ItemView {
	folder := ws.Key
	if strings.EqualFold(filepath.Ext(folder), ".strm") {
		folder = strings.TrimSuffix(folder, filepath.Ext(folder))
	}
	pending := ""
	if ws.Pending != nil {
		pending = ws.Pending.Status
	}
	v := ItemView{
		Key:          ws.Key,
		Folder:       folder,
		Title:        ws.Title,
		Year:         ws.Year,
		MediaType:    ws.MediaType,
		Status:       ws.Status,
		TVState:      tvStateOf(ws),
		Finished:     ws.Finished,
		AddedAt:      ws.AddedAt,
		TMDBID:       ws.TMDBID,
		Overview:     ws.Overview,
		Rating:       ws.Rating,
		Pending:      pending,
		EPLocal:      ws.EPLocal,
		EpTMDB:       ws.EpTMDB,
		EpScraped:    ws.EpScraped,
		FileCount:    len(ws.Strm),
		HasNFO:       ws.HasNFO,
		HasPoster:    ws.HasPoster,
		HasFanart:    ws.HasFanart,
		HasLogo:      ws.HasLogo,
		ManualDone:   ws.ManualDone,
		LastError:    ws.LastError,
		LastScrapeAt: ws.LastScrapeAt,
		RetryCount:   ws.RetryCount,
	}
	if ws.HasPoster && ws.PosterRel != "" {
		v.PosterURL = "/api/poster?path=" + url.QueryEscape(ws.PosterRel)
	}
	return v
}

// tvStateOf 计算剧集播出状态：手动完结或 TMDB 已完结 → ended，其余剧集 → updating；电影返回空。
func tvStateOf(ws *WorkState) string {
	if ws == nil || ws.MediaType != MediaTypeTV {
		return ""
	}
	if ws.Finished || ws.Ended {
		return "ended"
	}
	return "updating"
}

// Stats 返回全部作品的状态统计（不排序、不分页）。
func (m *Manager) Stats() Stats {
	m.stateMu.Lock()
	defer m.stateMu.Unlock()
	var stats Stats
	for _, ws := range m.state.Works {
		stats.Total++
		switch ws.Status {
		case StatusOK:
			stats.OK++
		case StatusMiss:
			stats.Miss++
		case StatusDoubt:
			stats.Doubt++
		case StatusUpdating:
			stats.Updating++
		case StatusIncomplete:
			stats.Incomplete++
		case StatusManual:
			stats.Manual++
		}
	}
	return stats
}

// ListItems 查询作品列表（带统计）。
func (m *Manager) ListItems(q ItemQuery) ItemResult {
	m.stateMu.Lock()
	defer m.stateMu.Unlock()

	stats := Stats{}
	var views []ItemView
	for _, ws := range m.state.Works {
		stats.Total++
		switch ws.Status {
		case StatusOK:
			stats.OK++
		case StatusMiss:
			stats.Miss++
		case StatusDoubt:
			stats.Doubt++
		case StatusUpdating:
			stats.Updating++
		case StatusIncomplete:
			stats.Incomplete++
		case StatusManual:
			stats.Manual++
		}
		if q.Status != "" && q.Status != "all" && !statusInGroup(ws.Status, q.Status) {
			continue
		}
		if q.MediaType != "" && q.MediaType != "all" && ws.MediaType != q.MediaType {
			continue
		}
		if tv := strings.ToLower(strings.TrimSpace(q.TVState)); tv != "" && tv != "all" && tvStateOf(ws) != tv {
			continue
		}
		if d := normalizeDirFilter(q.Dir); d != "" && !keyInDir(ws.Key, d) {
			continue
		}
		if kw := strings.ToLower(strings.TrimSpace(q.Keyword)); kw != "" {
			hay := strings.ToLower(ws.Title + " " + ws.Key + " " + ws.TMDBID)
			if !strings.Contains(hay, kw) {
				continue
			}
		}
		views = append(views, buildItemView(ws))
	}

	switch q.Sort {
	case "year_desc":
		sort.SliceStable(views, func(i, j int) bool {
			yi, yj := 0, 0
			if views[i].Year != nil {
				yi = *views[i].Year
			}
			if views[j].Year != nil {
				yj = *views[j].Year
			}
			if yi != yj {
				return yi > yj
			}
			return strings.ToLower(views[i].Title) < strings.ToLower(views[j].Title)
		})
	case "year_asc":
		sort.SliceStable(views, func(i, j int) bool {
			yi, yj := 0, 0
			if views[i].Year != nil {
				yi = *views[i].Year
			}
			if views[j].Year != nil {
				yj = *views[j].Year
			}
			if yi != yj {
				return yi < yj
			}
			return strings.ToLower(views[i].Title) < strings.ToLower(views[j].Title)
		})
	case "added_asc":
		sort.SliceStable(views, func(i, j int) bool {
			if views[i].AddedAt != views[j].AddedAt {
				return views[i].AddedAt < views[j].AddedAt
			}
			return strings.ToLower(views[i].Title) < strings.ToLower(views[j].Title)
		})
	case "last_scrape_desc":
		sort.SliceStable(views, func(i, j int) bool {
			return views[i].LastScrapeAt > views[j].LastScrapeAt
		})
	case "status":
		order := map[string]int{StatusMiss: 0, StatusDoubt: 1, StatusIncomplete: 2, StatusUpdating: 3, StatusOK: 4, StatusManual: 5}
		sort.SliceStable(views, func(i, j int) bool {
			oi, oj := order[views[i].Status], order[views[j].Status]
			if oi != oj {
				return oi < oj
			}
			return strings.ToLower(views[i].Title) < strings.ToLower(views[j].Title)
		})
	case "title_asc":
		sort.SliceStable(views, func(i, j int) bool {
			return strings.ToLower(views[i].Title) < strings.ToLower(views[j].Title)
		})
	default: // added_desc：添加时间（首次发现）新→旧
		sort.SliceStable(views, func(i, j int) bool {
			if views[i].AddedAt != views[j].AddedAt {
				return views[i].AddedAt > views[j].AddedAt
			}
			return strings.ToLower(views[i].Title) < strings.ToLower(views[j].Title)
		})
	}

	if q.Offset < 0 {
		q.Offset = 0
	}
	if q.Limit <= 0 {
		q.Limit = 60
	}
	if q.Limit > 200 {
		q.Limit = 200
	}
	total := len(views)
	items := []ItemView{}
	if q.Offset < total {
		end := q.Offset + q.Limit
		if end > total {
			end = total
		}
		items = views[q.Offset:end]
	}
	return ItemResult{
		Items:   items,
		Total:   total,
		Offset:  q.Offset,
		Limit:   q.Limit,
		HasMore: q.Offset+len(items) < total,
		Stats:   stats,
	}
}

// statusInGroup 判断作品状态是否属于面板筛选分组：
// scraped=已刮削（含追更/集数异常/手动完成），doubt=匹配存疑，missing=缺失/待刮削；其它值按原始状态精确匹配。
func statusInGroup(status, filter string) bool {
	switch filter {
	case "scraped":
		return status == StatusOK || status == StatusUpdating || status == StatusIncomplete || status == StatusManual
	case "doubt":
		return status == StatusDoubt
	case "missing":
		return status == StatusMiss
	default:
		return status == filter
	}
}

func normalizeDirFilter(dir string) string {
	dir = strings.ReplaceAll(strings.TrimSpace(dir), "\\", "/")
	return strings.Trim(dir, "/")
}

// keyInDir 判断作品（相对路径 key）是否位于指定目录下。
func keyInDir(key, dir string) bool {
	key = strings.TrimPrefix(filepath.ToSlash(key), "/")
	return key == dir || strings.HasPrefix(key, dir+"/")
}
