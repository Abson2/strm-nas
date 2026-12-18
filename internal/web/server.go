// Package web 提供内嵌的 Web 面板与 JSON API。
package web

import (
	"embed"
	"encoding/json"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"strm-nas/internal/logbuf"
	"strm-nas/internal/scraper"
	"strm-nas/internal/settings"
)

//go:embed assets
var assetsFS embed.FS

const maskedKey = "••••••••"

// Server Web 面板服务。
type Server struct {
	m       *scraper.Manager
	st      *settings.Store
	root    string
	log     *logbuf.Logger
	version string
}

// NewServer 创建面板服务。
func NewServer(m *scraper.Manager, st *settings.Store, root, version string) *Server {
	return &Server{m: m, st: st, root: root, log: m.Log(), version: version}
}

// Handler 返回带路由的 http.Handler。
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/status", s.handleStatus)
	mux.HandleFunc("GET /api/items", s.handleItems)
	mux.HandleFunc("GET /api/items/detail", s.handleItemDetail)
	mux.HandleFunc("GET /api/dirs", s.handleDirs)
	mux.HandleFunc("GET /api/poster", s.handlePoster)
	mux.HandleFunc("GET /api/tmdb/search", s.handleTMDBSearch)
	mux.HandleFunc("GET /api/tmdb/image", s.handleTMDBImage)
	mux.HandleFunc("POST /api/scan", s.handleScan)
	mux.HandleFunc("POST /api/items/rescrape", s.handleRescrape)
	mux.HandleFunc("POST /api/items/rematch", s.handleRematch)
	mux.HandleFunc("POST /api/items/manual", s.handleManual)
	mux.HandleFunc("POST /api/items/finish", s.handleFinish)
	mux.HandleFunc("POST /api/items/confirm", s.handleConfirm)
	mux.HandleFunc("POST /api/items/clear", s.handleClear)
	mux.HandleFunc("GET /api/settings", s.handleGetSettings)
	mux.HandleFunc("PUT /api/settings", s.handlePutSettings)
	mux.HandleFunc("GET /api/logs", s.handleLogs)

	sub, err := fs.Sub(assetsFS, "assets")
	if err != nil {
		panic(err)
	}
	mux.Handle("GET /assets/", http.StripPrefix("/assets/", http.FileServer(http.FS(sub))))
	mux.HandleFunc("GET /{$}", s.handleIndex)
	return s.withAccessLog(mux)
}

func (s *Server) withAccessLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") && r.Method != http.MethodGet {
			s.log.Debugf("%s %s", r.Method, r.URL.Path)
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	data, err := assetsFS.ReadFile("assets/index.html")
	if err != nil {
		http.Error(w, "index not found", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write(data)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func decodeBody(w http.ResponseWriter, r *http.Request, out any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if err := json.NewDecoder(r.Body).Decode(out); err != nil {
		writeErr(w, http.StatusBadRequest, "请求体解析失败："+err.Error())
		return false
	}
	return true
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	cfg := s.st.Get()
	writeJSON(w, http.StatusOK, map[string]any{
		"version":         s.version,
		"root":            s.root,
		"progress":        s.m.GetProgress(),
		"stats":           s.m.Stats(),
		"tmdb_configured": strings.TrimSpace(cfg.TMDBAPIKey) != "",
		"watch":           cfg.Watch,
		"dry_run":         cfg.DryRun,
		"now":             time.Now().Format(time.RFC3339),
	})
}

func (s *Server) handleItems(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	offset, _ := strconv.Atoi(q.Get("offset"))
	limit, _ := strconv.Atoi(q.Get("limit"))
	res := s.m.ListItems(scraper.ItemQuery{
		Keyword:   q.Get("q"),
		Status:    q.Get("status"),
		MediaType: q.Get("media_type"),
		TVState:   q.Get("tv_state"),
		Dir:       q.Get("dir"),
		Sort:      q.Get("sort"),
		Offset:    offset,
		Limit:     limit,
	})
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleItemDetail(w http.ResponseWriter, r *http.Request) {
	key := strings.TrimSpace(r.URL.Query().Get("key"))
	if key == "" {
		writeErr(w, http.StatusBadRequest, "缺少作品标识")
		return
	}
	detail, err := s.m.WorkDetail(key)
	if err != nil {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

func (s *Server) handleDirs(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"dirs": s.m.ListDirs()})
}

func (s *Server) handleTMDBSearch(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		writeErr(w, http.StatusBadRequest, "请输入片名")
		return
	}
	results, err := s.m.SearchCandidates(r.Context(), r.URL.Query().Get("media_type"), q)
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"results": results})
}

func (s *Server) handleTMDBImage(w http.ResponseWriter, r *http.Request) {
	data, err := s.m.FetchTMDBImage(r.Context(), r.URL.Query().Get("path"), r.URL.Query().Get("size"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	ct := http.DetectContentType(data)
	if !strings.HasPrefix(ct, "image/") {
		ct = "image/jpeg"
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Cache-Control", "public, max-age=3600")
	_, _ = w.Write(data)
}

func (s *Server) handlePoster(w http.ResponseWriter, r *http.Request) {
	rel := strings.TrimSpace(r.URL.Query().Get("path"))
	if rel == "" || strings.Contains(rel, "..") || strings.HasPrefix(rel, "/") || strings.Contains(rel, "\\") {
		http.NotFound(w, r)
		return
	}
	ext := strings.ToLower(filepath.Ext(rel))
	switch ext {
	case ".jpg", ".jpeg", ".png", ".webp":
	default:
		http.NotFound(w, r)
		return
	}
	abs := filepath.Join(s.root, filepath.FromSlash(rel))
	// 二次确认仍在库根内
	if !strings.HasPrefix(filepath.Clean(abs), filepath.Clean(s.root)+string(filepath.Separator)) {
		http.NotFound(w, r)
		return
	}
	st, err := os.Stat(abs)
	if err != nil || !st.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=60")
	http.ServeFile(w, r, abs)
}

func (s *Server) handleScan(w http.ResponseWriter, r *http.Request) {
	s.m.TriggerScan("manual")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleRescrape(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Key       string `json:"key"`
		Overwrite *bool  `json:"overwrite"`
	}
	if !decodeBody(w, r, &req) {
		return
	}
	overwrite := true
	if req.Overwrite != nil {
		overwrite = *req.Overwrite
	}
	if err := s.m.EnqueueRescrape(req.Key, &overwrite); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleRematch(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Key       string `json:"key"`
		TMDBID    string `json:"tmdb_id"`
		MediaType string `json:"media_type"`
	}
	if !decodeBody(w, r, &req) {
		return
	}
	if err := s.m.EnqueueRematch(req.Key, req.TMDBID, req.MediaType); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleManual(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Key  string `json:"key"`
		Done bool   `json:"done"`
	}
	if !decodeBody(w, r, &req) {
		return
	}
	if err := s.m.SetManualDone(req.Key, req.Done); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleFinish(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Key      string `json:"key"`
		Finished bool   `json:"finished"`
	}
	if !decodeBody(w, r, &req) {
		return
	}
	if err := s.m.SetFinished(req.Key, req.Finished); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleConfirm(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Key string `json:"key"`
	}
	if !decodeBody(w, r, &req) {
		return
	}
	if err := s.m.ConfirmMatch(req.Key); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleClear(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Key string `json:"key"`
	}
	if !decodeBody(w, r, &req) {
		return
	}
	if err := s.m.ClearGenerated(req.Key); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) settingsPayload(eff settings.Settings) map[string]any {
	out := eff
	if out.TMDBAPIKey != "" {
		out.TMDBAPIKey = maskedKey
	}
	locked := s.st.LockedFields()
	sort.Strings(locked)
	if locked == nil {
		locked = []string{}
	}
	return map[string]any{
		"settings":      out,
		"locked_fields": locked,
		"defaults":      settings.Defaults(),
	}
}

func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.settingsPayload(s.st.Get()))
}

func (s *Server) handlePutSettings(w http.ResponseWriter, r *http.Request) {
	var in settings.Settings
	if !decodeBody(w, r, &in) {
		return
	}
	cur := s.st.Get()
	if in.TMDBAPIKey == maskedKey {
		in.TMDBAPIKey = cur.TMDBAPIKey
	}
	updated, err := s.st.Update(in)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "保存设置失败："+err.Error())
		return
	}
	s.m.OnSettingsUpdated()
	s.log.Infof("设置已更新：写入模式=%s，监听=%v，排除目录=%v", updated.WriteMode, updated.Watch, updated.ExcludeDirs)
	writeJSON(w, http.StatusOK, s.settingsPayload(updated))
}

func (s *Server) handleLogs(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 400 {
		limit = 200
	}
	writeJSON(w, http.StatusOK, map[string]any{"lines": s.log.Tail(limit)})
}
