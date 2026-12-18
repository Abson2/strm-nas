// Package tmdb 是精简的 TMDB v3 API 客户端：搜索、详情（含演职员）、季详情、Logo 选择与图片下载。
package tmdb

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	defaultAPIBase   = "https://api.themoviedb.org/3"
	defaultImageBase = "https://image.tmdb.org/t/p"
	maxSearchResults = 10
	maxImageBytes    = 8 << 20
	maxJSONBytes     = 8 << 20
)

// ErrNotFound 表示 TMDB 返回 404。
var ErrNotFound = errors.New("tmdb: not found")

// Options 客户端配置。
type Options struct {
	APIKey     string
	Language   string
	APIBase    string
	ImageBase  string
	ProxyURL   string
	Timeout    time.Duration
	MaxRetries int
	Interval   time.Duration
	UserAgent  string
}

// Client TMDB 客户端（并发安全）。
type Client struct {
	apiKey    string
	bearer    bool
	language  string
	apiBase   string
	imageBase string
	http      *http.Client
	maxRetry  int
	interval  time.Duration
	userAgent string

	mu        sync.Mutex
	lastStart time.Time
}

// New 创建客户端。
func New(opts Options) *Client {
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = 20 * time.Second
	}
	maxRetry := opts.MaxRetries
	if maxRetry < 0 {
		maxRetry = 0
	}
	if maxRetry > 3 {
		maxRetry = 3
	}
	ua := strings.TrimSpace(opts.UserAgent)
	if ua == "" {
		ua = "strm-nas/1.0"
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.ResponseHeaderTimeout = timeout
	if raw := strings.TrimSpace(opts.ProxyURL); raw != "" {
		if pu, err := url.Parse(raw); err == nil && pu.Scheme != "" && pu.Host != "" {
			transport.Proxy = http.ProxyURL(pu)
		}
	}
	key := strings.TrimSpace(opts.APIKey)
	return &Client{
		apiKey:    key,
		bearer:    strings.HasPrefix(key, "eyJ") && strings.Count(key, ".") == 2,
		language:  strings.TrimSpace(opts.Language),
		apiBase:   normalizeAPIBase(opts.APIBase),
		imageBase: normalizeImageBase(opts.ImageBase),
		http:      &http.Client{Timeout: timeout, Transport: transport},
		maxRetry:  maxRetry,
		interval:  opts.Interval,
		userAgent: ua,
	}
}

func normalizeAPIBase(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return defaultAPIBase
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return defaultAPIBase
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return defaultAPIBase
	}
	u.RawQuery, u.Fragment = "", ""
	p := strings.TrimRight(u.Path, "/")
	if p == "" {
		p = "/3"
	}
	u.Path = p
	return strings.TrimRight(u.String(), "/")
}

func normalizeImageBase(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return defaultImageBase
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return defaultImageBase
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return defaultImageBase
	}
	u.RawQuery, u.Fragment = "", ""
	p := strings.TrimRight(u.Path, "/")
	if p == "" {
		p = "/t/p"
	}
	u.Path = p
	return strings.TrimRight(u.String(), "/")
}

// APIBase 返回规范化后的 API 基础地址。
func (c *Client) APIBase() string { return c.apiBase }

// ImageBase 返回规范化后的图片基础地址。
func (c *Client) ImageBase() string { return c.imageBase }

// SearchResult 搜索结果。
type SearchResult struct {
	ID            int     `json:"id"`
	Title         string  `json:"title"`
	Name          string  `json:"name"`
	OriginalTitle string  `json:"original_title"`
	OriginalName  string  `json:"original_name"`
	ReleaseDate   string  `json:"release_date"`
	FirstAirDate  string  `json:"first_air_date"`
	Overview      string  `json:"overview"`
	PosterPath    string  `json:"poster_path"`
	BackdropPath  string  `json:"backdrop_path"`
	VoteAverage   float64 `json:"vote_average"`
}

// Year 返回搜索结果年份（无日期时为 nil）。
func (r SearchResult) Year() *int {
	date := r.ReleaseDate
	if date == "" {
		date = r.FirstAirDate
	}
	if len(date) >= 4 {
		if y, err := strconv.Atoi(date[:4]); err == nil && y > 0 {
			return &y
		}
	}
	return nil
}

// DisplayTitle 返回展示标题（电影 title / 剧集 name）。
func (r SearchResult) DisplayTitle() string {
	if strings.TrimSpace(r.Title) != "" {
		return strings.TrimSpace(r.Title)
	}
	return strings.TrimSpace(r.Name)
}

// DisplayOriginal 返回原始标题。
func (r SearchResult) DisplayOriginal() string {
	if strings.TrimSpace(r.OriginalTitle) != "" {
		return strings.TrimSpace(r.OriginalTitle)
	}
	return strings.TrimSpace(r.OriginalName)
}

// Genre 类型。
type Genre struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

// Role 剧集演员角色（aggregate_credits）。
type Role struct {
	Character string `json:"character"`
}

// CastMember 演员。
type CastMember struct {
	Name        string `json:"name"`
	Character   string `json:"character"`
	Roles       []Role `json:"roles"`
	ProfilePath string `json:"profile_path"`
	Order       int    `json:"order"`
}

// Credits 演职员。
type Credits struct {
	Cast []CastMember `json:"cast"`
}

// Detail 作品详情（含 append_to_response 的演职员）。
type Detail struct {
	ID               int      `json:"id"`
	Title            string   `json:"title"`
	Name             string   `json:"name"`
	OriginalTitle    string   `json:"original_title"`
	OriginalName     string   `json:"original_name"`
	Overview         string   `json:"overview"`
	ReleaseDate      string   `json:"release_date"`
	FirstAirDate     string   `json:"first_air_date"`
	PosterPath       string   `json:"poster_path"`
	BackdropPath     string   `json:"backdrop_path"`
	VoteAverage      float64  `json:"vote_average"`
	Status           string   `json:"status"` // 剧集播出状态：Returning Series / Ended / Canceled 等
	Genres           []Genre  `json:"genres"`
	NumberOfEpisodes int      `json:"number_of_episodes"`
	OriginalLanguage string   `json:"original_language"`
	Credits          *Credits `json:"credits"`
	AggregateCredits *Credits `json:"aggregate_credits"`

	// MediaType 由调用方按请求类型填充，不来自 JSON。
	MediaType string `json:"-"`
}

// DisplayTitle 展示标题。
func (d *Detail) DisplayTitle() string {
	if strings.TrimSpace(d.Title) != "" {
		return strings.TrimSpace(d.Title)
	}
	return strings.TrimSpace(d.Name)
}

// Year 年份。
func (d *Detail) Year() *int {
	date := d.ReleaseDate
	if date == "" {
		date = d.FirstAirDate
	}
	if len(date) >= 4 {
		if y, err := strconv.Atoi(date[:4]); err == nil && y > 0 {
			return &y
		}
	}
	return nil
}

// GenreNames 类型名称列表。
func (d *Detail) GenreNames() []string {
	out := make([]string, 0, len(d.Genres))
	for _, g := range d.Genres {
		if n := strings.TrimSpace(g.Name); n != "" {
			out = append(out, n)
		}
	}
	return out
}

// TopCast 返回前 limit 位演员，角色名兼容电影 character 与剧集 roles。
func (d *Detail) TopCast(limit int) []CastMember {
	var credits *Credits
	if d.MediaType == "tv" && d.AggregateCredits != nil {
		credits = d.AggregateCredits
	}
	if (credits == nil || len(credits.Cast) == 0) && d.Credits != nil {
		credits = d.Credits
	}
	if credits == nil {
		return nil
	}
	cast := credits.Cast
	if limit <= 0 || limit > len(cast) {
		limit = len(cast)
	}
	out := make([]CastMember, 0, limit)
	for _, m := range cast {
		if strings.TrimSpace(m.Name) == "" {
			continue
		}
		out = append(out, m)
		if len(out) == limit {
			break
		}
	}
	return out
}

// CharacterName 返回演员角色名。
func (m CastMember) CharacterName() string {
	if s := strings.TrimSpace(m.Character); s != "" {
		return s
	}
	for _, r := range m.Roles {
		if s := strings.TrimSpace(r.Character); s != "" {
			return s
		}
	}
	return ""
}

// Episode 单集信息。
type Episode struct {
	ID            int    `json:"id"`
	EpisodeNumber int    `json:"episode_number"`
	Name          string `json:"name"`
	Overview      string `json:"overview"`
	AirDate       string `json:"air_date"`
	StillPath     string `json:"still_path"`
	EpisodeType   string `json:"episode_type"`
}

// SeasonDetail 季详情。
type SeasonDetail struct {
	Name         string    `json:"name"`
	Overview     string    `json:"overview"`
	PosterPath   string    `json:"poster_path"`
	AirDate      string    `json:"air_date"`
	SeasonNumber int       `json:"season_number"`
	Episodes     []Episode `json:"episodes"`
}

// SeasonSummary 剧集详情里的季摘要。
type SeasonSummary struct {
	SeasonNumber int    `json:"season_number"`
	EpisodeCount int    `json:"episode_count"`
	PosterPath   string `json:"poster_path"`
}

// Search 搜索电影或剧集；year 可选。
func (c *Client) Search(ctx context.Context, mediaType, query string, year *int) ([]SearchResult, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, fmt.Errorf("tmdb: 空搜索词")
	}
	if mediaType != "movie" && mediaType != "tv" {
		return nil, fmt.Errorf("tmdb: 不支持的媒体类型 %q", mediaType)
	}
	q := url.Values{}
	q.Set("query", query)
	if year != nil && *year > 0 {
		if mediaType == "tv" {
			q.Set("first_air_date_year", strconv.Itoa(*year))
		} else {
			q.Set("year", strconv.Itoa(*year))
		}
	}
	var payload struct {
		Results []SearchResult `json:"results"`
	}
	if err := c.getJSON(ctx, "/search/"+mediaType, q, &payload); err != nil {
		return nil, err
	}
	if len(payload.Results) > maxSearchResults {
		payload.Results = payload.Results[:maxSearchResults]
	}
	return payload.Results, nil
}

// Detail 查询作品详情；appendTo 追加子资源（credits / aggregate_credits 等）。
func (c *Client) Detail(ctx context.Context, mediaType, id string, appendTo ...string) (*Detail, error) {
	if mediaType != "movie" && mediaType != "tv" {
		return nil, fmt.Errorf("tmdb: 不支持的媒体类型 %q", mediaType)
	}
	if _, err := strconv.Atoi(strings.TrimSpace(id)); err != nil {
		return nil, fmt.Errorf("tmdb: 非法 ID %q", id)
	}
	q := url.Values{}
	if len(appendTo) > 0 {
		q.Set("append_to_response", strings.Join(appendTo, ","))
	}
	var detail Detail
	if err := c.getJSON(ctx, "/"+mediaType+"/"+strings.TrimSpace(id), q, &detail); err != nil {
		return nil, err
	}
	detail.MediaType = mediaType
	return &detail, nil
}

// Season 查询剧集单季详情。
func (c *Client) Season(ctx context.Context, tvID string, season int) (*SeasonDetail, error) {
	if _, err := strconv.Atoi(strings.TrimSpace(tvID)); err != nil {
		return nil, fmt.Errorf("tmdb: 非法 ID %q", tvID)
	}
	if season < 0 {
		return nil, fmt.Errorf("tmdb: 非法季号 %d", season)
	}
	var detail SeasonDetail
	if err := c.getJSON(ctx, "/tv/"+strings.TrimSpace(tvID)+"/season/"+strconv.Itoa(season), nil, &detail); err != nil {
		return nil, err
	}
	return &detail, nil
}

// SeasonSummaries 返回剧集全部季摘要。
func (c *Client) SeasonSummaries(ctx context.Context, tvID string) ([]SeasonSummary, error) {
	var payload struct {
		Seasons []SeasonSummary `json:"seasons"`
	}
	if err := c.getJSON(ctx, "/tv/"+strings.TrimSpace(tvID), nil, &payload); err != nil {
		return nil, err
	}
	return payload.Seasons, nil
}

// FetchLogoPath 拉取作品图片列表，按 语言优先级 + 原语言 + 英文 + 任意 选出 PNG Logo。
func (c *Client) FetchLogoPath(ctx context.Context, mediaType, id, preferredLang, originalLang string) (string, error) {
	if mediaType != "movie" && mediaType != "tv" {
		return "", fmt.Errorf("tmdb: 不支持的媒体类型 %q", mediaType)
	}
	var payload struct {
		Logos []struct {
			FilePath string  `json:"file_path"`
			Lang     *string `json:"iso_639_1"`
		} `json:"logos"`
	}
	if err := c.getJSON(ctx, "/"+mediaType+"/"+strings.TrimSpace(id)+"/images", nil, &payload); err != nil {
		return "", err
	}
	lang := func(v string) string {
		v = strings.ToLower(strings.TrimSpace(v))
		if i := strings.IndexAny(v, "-_"); i >= 0 {
			v = v[:i]
		}
		return v
	}
	wanted := make([]string, 0, 4)
	seen := map[string]bool{}
	for _, v := range []string{lang(preferredLang), lang(originalLang), "en"} {
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		wanted = append(wanted, v)
	}
	wanted = append(wanted, "")
	for _, want := range wanted {
		for _, logo := range payload.Logos {
			path := strings.TrimSpace(logo.FilePath)
			if !strings.EqualFold(pathExt(path), ".png") {
				continue
			}
			actual := ""
			if logo.Lang != nil {
				actual = lang(*logo.Lang)
			}
			if actual == want {
				return path, nil
			}
		}
	}
	return "", nil
}

func pathExt(p string) string {
	if i := strings.LastIndex(p, "."); i >= 0 {
		return p[i:]
	}
	return ""
}

// ImageURL 拼接可访问的图片 URL（用于 NFO 演员头像等）。
func (c *Client) ImageURL(imagePath, size string) string {
	imagePath = strings.TrimSpace(imagePath)
	if imagePath == "" {
		return ""
	}
	if !strings.HasPrefix(imagePath, "/") {
		imagePath = "/" + imagePath
	}
	size = strings.TrimSpace(size)
	if size == "" {
		size = "original"
	}
	return c.imageBase + "/" + size + imagePath
}

// DownloadImage 下载 TMDB 图片。
func (c *Client) DownloadImage(ctx context.Context, imagePath, size string) ([]byte, error) {
	imagePath = strings.TrimSpace(imagePath)
	if imagePath == "" {
		return nil, fmt.Errorf("tmdb: 空图片路径")
	}
	if !strings.HasPrefix(imagePath, "/") {
		imagePath = "/" + imagePath
	}
	size = strings.TrimSpace(size)
	if size == "" {
		size = "original"
	}
	endpoint := c.imageBase + "/" + size + imagePath
	var lastErr error
	for attempt := 0; attempt <= c.maxRetry; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", c.userAgent)
		resp, err := c.http.Do(req)
		if err != nil {
			lastErr = err
			if attempt == c.maxRetry || ctx.Err() != nil {
				break
			}
			if werr := sleepCtx(ctx, retryDelay(attempt, nil)); werr != nil {
				return nil, werr
			}
			continue
		}
		status := resp.StatusCode
		if status >= 200 && status < 300 {
			data, readErr := io.ReadAll(io.LimitReader(resp.Body, maxImageBytes+1))
			_ = resp.Body.Close()
			if readErr != nil {
				lastErr = readErr
				if attempt == c.maxRetry || ctx.Err() != nil {
					break
				}
				if werr := sleepCtx(ctx, retryDelay(attempt, nil)); werr != nil {
					return nil, werr
				}
				continue
			}
			if len(data) > maxImageBytes {
				return nil, fmt.Errorf("tmdb: 图片过大")
			}
			return data, nil
		}
		lastErr = fmt.Errorf("tmdb: 图片 HTTP %d", status)
		retryable := status == http.StatusTooManyRequests || status >= 500
		if attempt == c.maxRetry || !retryable || ctx.Err() != nil {
			_ = resp.Body.Close()
			break
		}
		delay := retryDelay(attempt, resp)
		_ = resp.Body.Close()
		if werr := sleepCtx(ctx, delay); werr != nil {
			return nil, werr
		}
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("tmdb: 图片下载失败")
	}
	return nil, lastErr
}

// getJSON 发起带 api_key、语言、重试与限速的 GET 请求并解码 JSON。
func (c *Client) getJSON(ctx context.Context, path string, q url.Values, out any) error {
	if c == nil || c.apiKey == "" {
		return fmt.Errorf("未配置 TMDB API Key")
	}
	var lastErr error
	for attempt := 0; attempt <= c.maxRetry; attempt++ {
		if err := c.waitTurn(ctx); err != nil {
			return err
		}
		vals := url.Values{}
		for k, v := range q {
			vals[k] = append([]string(nil), v...)
		}
		if c.language != "" {
			vals.Set("language", c.language)
		}
		if !c.bearer {
			vals.Set("api_key", c.apiKey)
		}
		endpoint := c.apiBase + path
		if enc := vals.Encode(); enc != "" {
			endpoint += "?" + enc
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			return err
		}
		req.Header.Set("Accept", "application/json")
		req.Header.Set("User-Agent", c.userAgent)
		if c.bearer {
			req.Header.Set("Authorization", "Bearer "+c.apiKey)
		}
		resp, err := c.http.Do(req)
		if err != nil {
			lastErr = err
			if attempt == c.maxRetry || ctx.Err() != nil {
				break
			}
			if werr := sleepCtx(ctx, retryDelay(attempt, nil)); werr != nil {
				return werr
			}
			continue
		}
		status := resp.StatusCode
		if status >= 200 && status < 300 {
			body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxJSONBytes))
			_ = resp.Body.Close()
			if readErr != nil {
				lastErr = readErr
				if attempt == c.maxRetry || ctx.Err() != nil {
					break
				}
				if werr := sleepCtx(ctx, retryDelay(attempt, nil)); werr != nil {
					return werr
				}
				continue
			}
			if err := json.Unmarshal(body, out); err != nil {
				return fmt.Errorf("tmdb: 解析响应失败：%w", err)
			}
			return nil
		}
		if status == http.StatusNotFound {
			_ = resp.Body.Close()
			return ErrNotFound
		}
		lastErr = fmt.Errorf("tmdb: HTTP %d", status)
		retryable := status == http.StatusTooManyRequests || status >= 500
		delay := retryDelay(attempt, resp)
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 2048))
		_ = resp.Body.Close()
		if attempt == c.maxRetry || !retryable || ctx.Err() != nil {
			break
		}
		if werr := sleepCtx(ctx, delay); werr != nil {
			return werr
		}
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("tmdb: 请求失败")
	}
	return lastErr
}

// waitTurn 保证两次 API 请求之间的最小间隔。
func (c *Client) waitTurn(ctx context.Context) error {
	if c.interval <= 0 {
		return ctx.Err()
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.lastStart.IsZero() {
		if wait := c.interval - time.Since(c.lastStart); wait > 0 {
			if err := sleepCtx(ctx, wait); err != nil {
				return err
			}
		}
	}
	c.lastStart = time.Now()
	return ctx.Err()
}

func retryDelay(attempt int, resp *http.Response) time.Duration {
	delay := time.Duration(attempt*2+1) * time.Second
	if resp != nil {
		if s := strings.TrimSpace(resp.Header.Get("Retry-After")); s != "" {
			if sec, err := strconv.Atoi(s); err == nil && sec >= 0 {
				delay = time.Duration(sec) * time.Second
			} else if t, err := http.ParseTime(s); err == nil {
				if d := time.Until(t); d > 0 {
					delay = d
				}
			}
		}
	}
	if delay > 15*time.Second {
		delay = 15 * time.Second
	}
	return delay
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
