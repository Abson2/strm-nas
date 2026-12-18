// Package settings 管理运行期可改的刮削设置：默认值 <- data/settings.json <- 环境变量（固定）。
package settings

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

const (
	WriteModeMissingOnly = "missing_only"
	WriteModeOverwrite   = "overwrite"
)

// Settings 刮削运行期设置。所有字段可通过 Web 面板修改，也会被同名环境变量覆盖。
type Settings struct {
	TMDBAPIKey        string   `json:"tmdb_api_key"`
	TMDBLanguage      string   `json:"tmdb_language"`
	TMDBApiBase       string   `json:"tmdb_api_base"`
	TMDBImageBase     string   `json:"tmdb_image_base"`
	TMDBProxy         string   `json:"tmdb_proxy"`
	RequestIntervalMS int      `json:"request_interval_ms"`
	WriteMode         string   `json:"write_mode"`
	Fanart            bool     `json:"fanart"`
	Actors            bool     `json:"actors"`
	ClearLogo         bool     `json:"clearlogo"`
	EpisodeInfo       bool     `json:"episode_info"`
	ExcludeDirs       []string `json:"exclude_dirs"`
	TrashDir          string   `json:"trash_dir"`
	Watch             bool     `json:"watch"`
	PollIntervalSec   int      `json:"poll_interval_sec"`
	DebounceMS        int      `json:"debounce_ms"`
	DryRun            bool     `json:"dry_run"`
}

// Defaults 返回默认设置。
func Defaults() Settings {
	return Settings{
		TMDBLanguage:      "zh-CN",
		TMDBApiBase:       "https://api.themoviedb.org/3",
		TMDBImageBase:     "https://image.tmdb.org/t/p",
		RequestIntervalMS: 250,
		WriteMode:         WriteModeMissingOnly,
		Fanart:            true,
		Actors:            true,
		ClearLogo:         false,
		EpisodeInfo:       true,
		ExcludeDirs:       []string{"#recycle", "@eaDir", "@Recycle", "lost+found"},
		Watch:             true,
		PollIntervalSec:   30,
		DebounceMS:        1500,
		DryRun:            false,
	}
}

// Normalize 规范化设置值。
func Normalize(in Settings) Settings {
	out := in
	out.TMDBAPIKey = strings.TrimSpace(out.TMDBAPIKey)
	out.TMDBLanguage = strings.TrimSpace(out.TMDBLanguage)
	out.TMDBApiBase = strings.TrimRight(strings.TrimSpace(out.TMDBApiBase), "/")
	out.TMDBImageBase = strings.TrimRight(strings.TrimSpace(out.TMDBImageBase), "/")
	out.TMDBProxy = strings.TrimSpace(out.TMDBProxy)
	out.TrashDir = strings.TrimSpace(out.TrashDir)
	if out.TMDBLanguage == "" {
		out.TMDBLanguage = "zh-CN"
	}
	if out.TMDBApiBase == "" {
		out.TMDBApiBase = "https://api.themoviedb.org/3"
	}
	if out.TMDBImageBase == "" {
		out.TMDBImageBase = "https://image.tmdb.org/t/p"
	}
	if strings.ToLower(out.WriteMode) == WriteModeOverwrite {
		out.WriteMode = WriteModeOverwrite
	} else {
		out.WriteMode = WriteModeMissingOnly
	}
	if out.RequestIntervalMS < 100 {
		out.RequestIntervalMS = 100
	}
	if out.RequestIntervalMS > 10000 {
		out.RequestIntervalMS = 10000
	}
	if out.PollIntervalSec < 5 {
		out.PollIntervalSec = 5
	}
	if out.PollIntervalSec > 86400 {
		out.PollIntervalSec = 86400
	}
	if out.DebounceMS < 100 {
		out.DebounceMS = 100
	}
	if out.DebounceMS > 60000 {
		out.DebounceMS = 60000
	}
	// 排除目录：去空、去重、去掉首尾斜杠
	seen := map[string]bool{}
	dirs := make([]string, 0, len(out.ExcludeDirs))
	for _, d := range out.ExcludeDirs {
		d = strings.Trim(strings.TrimSpace(strings.ReplaceAll(d, "\\", "/")), "/")
		if d == "" || d == "." || d == ".." || seen[d] {
			continue
		}
		seen[d] = true
		dirs = append(dirs, d)
	}
	out.ExcludeDirs = dirs
	return out
}

// Store 设置存储。Get 返回合并后的生效设置；Update 只保存未被环境变量锁定的字段。
type Store struct {
	path    string
	mu      sync.RWMutex
	stored  Settings
	env     Settings
	locked  map[string]bool
	warning []string
}

// Load 从 dataDir 读取 settings.json，并应用环境变量覆盖。
// 返回值 error 仅在文件读取/解析失败时出现（此时仍返回可用的 Store，设置回退默认值）。
func Load(dataDir string) (*Store, error) {
	s := &Store{
		path:   filepath.Join(dataDir, "settings.json"),
		stored: Defaults(),
		env:    Defaults(),
		locked: map[string]bool{},
	}
	var loadErr error
	if data, err := os.ReadFile(s.path); err == nil {
		var disk Settings
		if err := json.Unmarshal(data, &disk); err != nil {
			loadErr = fmt.Errorf("解析 %s 失败（已回退默认设置）：%w", s.path, err)
		} else {
			// 从默认值出发覆盖磁盘字段，保证新增字段有默认值
			s.stored = merge(Defaults(), disk)
			s.stored = Normalize(s.stored)
		}
	} else if !os.IsNotExist(err) {
		loadErr = fmt.Errorf("读取 %s 失败（已回退默认设置）：%w", s.path, err)
	}
	s.applyEnv(os.Getenv)
	return s, loadErr
}

func merge(base, over Settings) Settings {
	out := base
	if strings.TrimSpace(over.TMDBAPIKey) != "" {
		out.TMDBAPIKey = over.TMDBAPIKey
	}
	if strings.TrimSpace(over.TMDBLanguage) != "" {
		out.TMDBLanguage = over.TMDBLanguage
	}
	if strings.TrimSpace(over.TMDBApiBase) != "" {
		out.TMDBApiBase = over.TMDBApiBase
	}
	if strings.TrimSpace(over.TMDBImageBase) != "" {
		out.TMDBImageBase = over.TMDBImageBase
	}
	if strings.TrimSpace(over.TMDBProxy) != "" {
		out.TMDBProxy = over.TMDBProxy
	}
	if over.RequestIntervalMS > 0 {
		out.RequestIntervalMS = over.RequestIntervalMS
	}
	if strings.TrimSpace(over.WriteMode) != "" {
		out.WriteMode = over.WriteMode
	}
	out.Fanart = over.Fanart
	out.Actors = over.Actors
	out.ClearLogo = over.ClearLogo
	out.EpisodeInfo = over.EpisodeInfo
	if over.ExcludeDirs != nil {
		out.ExcludeDirs = over.ExcludeDirs
	}
	if strings.TrimSpace(over.TrashDir) != "" {
		out.TrashDir = over.TrashDir
	}
	out.Watch = over.Watch
	if over.PollIntervalSec > 0 {
		out.PollIntervalSec = over.PollIntervalSec
	}
	if over.DebounceMS > 0 {
		out.DebounceMS = over.DebounceMS
	}
	out.DryRun = over.DryRun
	return out
}

func (s *Store) applyEnv(getenv func(string) string) {
	setBool := func(env, field string, assign func(*Settings, bool)) {
		raw := strings.TrimSpace(getenv(env))
		if raw == "" {
			return
		}
		v, err := parseBool(raw)
		if err != nil {
			s.warning = append(s.warning, fmt.Sprintf("环境变量 %s 无效：%q", env, raw))
			return
		}
		assign(&s.env, v)
		s.locked[field] = true
	}
	setStr := func(env, field string, fn func(*Settings, string)) {
		if raw, ok := lookupEnv(env, s); ok {
			fn(&s.env, raw)
			s.locked[field] = true
		}
	}
	setInt := func(env, field string, fn func(*Settings, int)) {
		raw := strings.TrimSpace(getenv(env))
		if raw == "" {
			return
		}
		v, err := strconv.Atoi(raw)
		if err != nil {
			s.warning = append(s.warning, fmt.Sprintf("环境变量 %s 无效：%q", env, raw))
			return
		}
		fn(&s.env, v)
		s.locked[field] = true
	}

	setStr("TMDB_API_KEY", "tmdb_api_key", func(c *Settings, v string) { c.TMDBAPIKey = v })
	setStr("TMDB_LANGUAGE", "tmdb_language", func(c *Settings, v string) { c.TMDBLanguage = v })
	setStr("TMDB_API_BASE", "tmdb_api_base", func(c *Settings, v string) { c.TMDBApiBase = v })
	setStr("TMDB_IMAGE_BASE", "tmdb_image_base", func(c *Settings, v string) { c.TMDBImageBase = v })
	setStr("TMDB_PROXY", "tmdb_proxy", func(c *Settings, v string) { c.TMDBProxy = v })
	setInt("REQUEST_INTERVAL_MS", "request_interval_ms", func(c *Settings, v int) { c.RequestIntervalMS = v })
	setStr("WRITE_MODE", "write_mode", func(c *Settings, v string) { c.WriteMode = v })
	setBool("FANART", "fanart", func(c *Settings, v bool) { c.Fanart = v })
	setBool("ACTORS", "actors", func(c *Settings, v bool) { c.Actors = v })
	setBool("CLEARLOGO", "clearlogo", func(c *Settings, v bool) { c.ClearLogo = v })
	setBool("EPISODE_INFO", "episode_info", func(c *Settings, v bool) { c.EpisodeInfo = v })
	if raw := strings.TrimSpace(getenv("EXCLUDE_DIRS")); raw != "" {
		parts := strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == ';' || r == '\n' })
		s.env.ExcludeDirs = parts
		s.locked["exclude_dirs"] = true
	}
	setStr("TRASH_DIR", "trash_dir", func(c *Settings, v string) { c.TrashDir = v })
	setBool("WATCH", "watch", func(c *Settings, v bool) { c.Watch = v })
	setInt("POLL_INTERVAL", "poll_interval_sec", func(c *Settings, v int) { c.PollIntervalSec = v })
	setInt("DEBOUNCE_MS", "debounce_ms", func(c *Settings, v int) { c.DebounceMS = v })
	setBool("DRY_RUN", "dry_run", func(c *Settings, v bool) { c.DryRun = v })

	s.env = Normalize(s.env)
}

func lookupEnv(env string, _ *Store) (string, bool) {
	raw, ok := os.LookupEnv(env)
	if !ok || strings.TrimSpace(raw) == "" {
		return "", false
	}
	return raw, true
}

func parseBool(raw string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "1", "true", "yes", "on", "y":
		return true, nil
	case "0", "false", "no", "off", "n":
		return false, nil
	default:
		return false, fmt.Errorf("invalid bool")
	}
}

// Warnings 返回加载时收集到的环境变量告警。
func (s *Store) Warnings() []string { return s.warning }

// LockedFields 返回被环境变量固定的字段（JSON 字段名）。
func (s *Store) LockedFields() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]string, 0, len(s.locked))
	for k := range s.locked {
		out = append(out, k)
	}
	return out
}

// Get 返回生效设置。
func (s *Store) Get() Settings {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.effectiveLocked()
}

func (s *Store) effectiveLocked() Settings {
	out := s.stored
	if s.locked["tmdb_api_key"] {
		out.TMDBAPIKey = s.env.TMDBAPIKey
	}
	if s.locked["tmdb_language"] {
		out.TMDBLanguage = s.env.TMDBLanguage
	}
	if s.locked["tmdb_api_base"] {
		out.TMDBApiBase = s.env.TMDBApiBase
	}
	if s.locked["tmdb_image_base"] {
		out.TMDBImageBase = s.env.TMDBImageBase
	}
	if s.locked["tmdb_proxy"] {
		out.TMDBProxy = s.env.TMDBProxy
	}
	if s.locked["request_interval_ms"] {
		out.RequestIntervalMS = s.env.RequestIntervalMS
	}
	if s.locked["write_mode"] {
		out.WriteMode = s.env.WriteMode
	}
	if s.locked["fanart"] {
		out.Fanart = s.env.Fanart
	}
	if s.locked["actors"] {
		out.Actors = s.env.Actors
	}
	if s.locked["clearlogo"] {
		out.ClearLogo = s.env.ClearLogo
	}
	if s.locked["episode_info"] {
		out.EpisodeInfo = s.env.EpisodeInfo
	}
	if s.locked["exclude_dirs"] {
		out.ExcludeDirs = s.env.ExcludeDirs
	}
	if s.locked["trash_dir"] {
		out.TrashDir = s.env.TrashDir
	}
	if s.locked["watch"] {
		out.Watch = s.env.Watch
	}
	if s.locked["poll_interval_sec"] {
		out.PollIntervalSec = s.env.PollIntervalSec
	}
	if s.locked["debounce_ms"] {
		out.DebounceMS = s.env.DebounceMS
	}
	if s.locked["dry_run"] {
		out.DryRun = s.env.DryRun
	}
	return Normalize(out)
}

// Update 保存设置（环境变量锁定的字段保持环境变量值），返回生效设置。
func (s *Store) Update(in Settings) (Settings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur := s.stored
	if !s.locked["tmdb_api_key"] {
		cur.TMDBAPIKey = in.TMDBAPIKey
	}
	if !s.locked["tmdb_language"] {
		cur.TMDBLanguage = in.TMDBLanguage
	}
	if !s.locked["tmdb_api_base"] {
		cur.TMDBApiBase = in.TMDBApiBase
	}
	if !s.locked["tmdb_image_base"] {
		cur.TMDBImageBase = in.TMDBImageBase
	}
	if !s.locked["tmdb_proxy"] {
		cur.TMDBProxy = in.TMDBProxy
	}
	if !s.locked["request_interval_ms"] {
		cur.RequestIntervalMS = in.RequestIntervalMS
	}
	if !s.locked["write_mode"] {
		cur.WriteMode = in.WriteMode
	}
	if !s.locked["fanart"] {
		cur.Fanart = in.Fanart
	}
	if !s.locked["actors"] {
		cur.Actors = in.Actors
	}
	if !s.locked["clearlogo"] {
		cur.ClearLogo = in.ClearLogo
	}
	if !s.locked["episode_info"] {
		cur.EpisodeInfo = in.EpisodeInfo
	}
	if !s.locked["exclude_dirs"] {
		cur.ExcludeDirs = in.ExcludeDirs
	}
	if !s.locked["trash_dir"] {
		cur.TrashDir = in.TrashDir
	}
	if !s.locked["watch"] {
		cur.Watch = in.Watch
	}
	if !s.locked["poll_interval_sec"] {
		cur.PollIntervalSec = in.PollIntervalSec
	}
	if !s.locked["debounce_ms"] {
		cur.DebounceMS = in.DebounceMS
	}
	if !s.locked["dry_run"] {
		cur.DryRun = in.DryRun
	}
	cur = Normalize(cur)
	if err := writeJSONAtomic(s.path, cur); err != nil {
		return Settings{}, err
	}
	s.stored = cur
	return s.effectiveLocked(), nil
}

func writeJSONAtomic(path string, v any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
