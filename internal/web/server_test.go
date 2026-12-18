package web

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"strm-nas/internal/logbuf"
	"strm-nas/internal/scraper"
	"strm-nas/internal/settings"
)

func newTestServer(t *testing.T) (*Server, string, string) {
	t.Helper()
	dir := t.TempDir()
	root := filepath.Join(dir, "media")
	dataDir := filepath.Join(dir, "data")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	st, err := settings.Load(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Update(settings.Settings{
		TMDBAPIKey:        "secret-key-123",
		TMDBLanguage:      "zh-CN",
		RequestIntervalMS: 250,
		WriteMode:         "missing_only",
		ExcludeDirs:       []string{"#recycle"},
		PollIntervalSec:   30,
		DebounceMS:        1500,
	}); err != nil {
		t.Fatal(err)
	}
	log := logbuf.New("debug")
	m, err := scraper.NewManager(root, dataDir, st, log)
	if err != nil {
		t.Fatal(err)
	}
	return NewServer(m, st, root, "test"), root, dataDir
}

func doReq(t *testing.T, h http.Handler, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatal(err)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestStaticAssetsServed(t *testing.T) {
	s, _, _ := newTestServer(t)
	h := s.Handler()
	for _, p := range []string{"/", "/assets/style.css", "/assets/app.js"} {
		rec := doReq(t, h, "GET", p, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d, want 200", p, rec.Code)
		}
		if rec.Body.Len() == 0 {
			t.Fatalf("GET %s returned empty body", p)
		}
	}
	idx := doReq(t, h, "GET", "/", nil).Body.String()
	for _, needle := range []string{"app.js", "style.css", "modalSettings", "progressBar", "modalDetail", "modalRematch", "modalNaming", "posterPreview", "dirFilter"} {
		if !strings.Contains(idx, needle) {
			t.Fatalf("index.html missing %q", needle)
		}
	}
}

func TestSettingsMaskingAndLockedKey(t *testing.T) {
	s, _, dataDir := newTestServer(t)
	h := s.Handler()

	rec := doReq(t, h, "GET", "/api/settings", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET settings = %d: %s", rec.Code, rec.Body.String())
	}
	var payload struct {
		Settings     map[string]any `json:"settings"`
		LockedFields []string       `json:"locked_fields"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Settings["tmdb_api_key"] != maskedKey {
		t.Fatalf("api key not masked: %v", payload.Settings["tmdb_api_key"])
	}
	if payload.LockedFields == nil {
		t.Fatal("locked_fields must be an array, not null")
	}

	// 提交掩码值 -> 保留原 Key；修改语言 -> 生效
	payload.Settings["tmdb_language"] = "en-US"
	rec = doReq(t, h, "PUT", "/api/settings", payload.Settings)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT settings = %d: %s", rec.Code, rec.Body.String())
	}
	st, err := settings.Load(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	got := st.Get()
	if got.TMDBAPIKey != "secret-key-123" {
		t.Fatalf("api key changed after masked save: %q", got.TMDBAPIKey)
	}
	if got.TMDBLanguage != "en-US" {
		t.Fatalf("language not updated: %q", got.TMDBLanguage)
	}
	if _, err := os.Stat(filepath.Join(dataDir, "settings.json")); err != nil {
		t.Fatalf("settings not persisted: %v", err)
	}
	// 响应里仍然是掩码
	var after struct {
		Settings map[string]any `json:"settings"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &after); err != nil {
		t.Fatal(err)
	}
	if after.Settings["tmdb_api_key"] != maskedKey {
		t.Fatalf("response key not masked: %v", after.Settings["tmdb_api_key"])
	}
}

func TestPosterPathValidation(t *testing.T) {
	s, root, _ := newTestServer(t)
	// 库内放一张图 + 库外放一张图
	if err := os.MkdirAll(filepath.Join(root, "Movie (1999)"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "Movie (1999)", "poster.jpg"), []byte("not-a-real-jpg"), 0o644); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(filepath.Dir(root), "secret.jpg")
	if err := os.WriteFile(outside, []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	h := s.Handler()

	if rec := doReq(t, h, "GET", "/api/poster?path=Movie%20(1999)%2Fposter.jpg", nil); rec.Code != http.StatusOK {
		t.Fatalf("valid poster = %d, want 200", rec.Code)
	}
	bad := []string{
		"/api/poster",
		"/api/poster?path=",
		"/api/poster?path=../secret.jpg",
		"/api/poster?path=Movie%20(1999)%2F..%2F..%2Fsecret.jpg",
		"/api/poster?path=%2Fetc%2Fpasswd",
		"/api/poster?path=Movie%20(1999)%2Fposter.txt",
		"/api/poster?path=Movie%20(1999)%5Cposter.jpg",
		"/api/poster?path=missing.jpg",
	}
	for _, p := range bad {
		if rec := doReq(t, h, "GET", p, nil); rec.Code != http.StatusNotFound {
			t.Fatalf("GET %s = %d, want 404", p, rec.Code)
		}
	}
}

func TestStatusItemsScanAndValidation(t *testing.T) {
	s, _, _ := newTestServer(t)
	h := s.Handler()

	rec := doReq(t, h, "GET", "/api/status", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	var st map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"version", "root", "progress", "stats", "tmdb_configured"} {
		if _, ok := st[k]; !ok {
			t.Fatalf("status missing key %q", k)
		}
	}
	if st["tmdb_configured"] != true {
		t.Fatalf("tmdb_configured = %v, want true", st["tmdb_configured"])
	}

	rec = doReq(t, h, "GET", "/api/items?limit=10", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("items = %d", rec.Code)
	}
	var items map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &items); err != nil {
		t.Fatal(err)
	}
	if _, ok := items["items"].([]any); !ok {
		// 空列表可能被编码成 null，这里要求数组便于前端遍历
		t.Fatalf("items.items = %v, want array", items["items"])
	}

	// 非法操作必须 400 且给出中文错误
	badReqs := []struct {
		path string
		body map[string]any
	}{
		{"/api/items/rescrape", map[string]any{"key": "nope"}},
		{"/api/items/rematch", map[string]any{"key": "nope", "tmdb_id": "abc", "media_type": "movie"}},
		{"/api/items/rematch", map[string]any{"key": "nope", "tmdb_id": "603", "media_type": "music"}},
		{"/api/items/manual", map[string]any{"key": "nope", "done": true}},
		{"/api/items/clear", map[string]any{"key": "nope"}},
	}
	for _, br := range badReqs {
		rec := doReq(t, h, "POST", br.path, br.body)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("POST %s %v = %d, want 400", br.path, br.body, rec.Code)
		}
		var em struct{ Error string }
		if err := json.Unmarshal(rec.Body.Bytes(), &em); err != nil || em.Error == "" {
			t.Fatalf("POST %s missing error message: %s", br.path, rec.Body.String())
		}
	}

	// 触发扫描接口应返回 ok
	if rec := doReq(t, h, "POST", "/api/scan", map[string]any{}); rec.Code != http.StatusOK {
		t.Fatalf("scan = %d", rec.Code)
	}
	// 日志接口应返回数组
	rec = doReq(t, h, "GET", "/api/logs?limit=10", nil)
	var logs struct {
		Lines []map[string]any `json:"lines"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &logs); err != nil {
		t.Fatal(err)
	}
	if logs.Lines == nil {
		t.Fatalf("logs.lines must be array, got null")
	}
}

func TestDashboardRoutes(t *testing.T) {
	s, root, dataDir := newTestServer(t)
	for _, d := range []string{"电影", "剧集", ".hidden"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	h := s.Handler()

	rec := doReq(t, h, "GET", "/api/dirs", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("dirs = %d: %s", rec.Code, rec.Body.String())
	}
	var dirs struct {
		Dirs []string `json:"dirs"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &dirs); err != nil {
		t.Fatal(err)
	}
	if len(dirs.Dirs) != 2 || dirs.Dirs[0] != "剧集" || dirs.Dirs[1] != "电影" {
		t.Fatalf("dirs = %v, want [剧集 电影]", dirs.Dirs)
	}

	if rec := doReq(t, h, "GET", "/api/items/detail", nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("detail without key = %d, want 400", rec.Code)
	}
	if rec := doReq(t, h, "GET", "/api/items/detail?key=nope", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("detail unknown key = %d, want 404", rec.Code)
	}

	for _, tc := range []struct {
		path string
		body map[string]any
	}{
		{"/api/items/confirm", map[string]any{"key": "nope"}},
		{"/api/items/finish", map[string]any{"key": "nope", "finished": true}},
	} {
		rec := doReq(t, h, "POST", tc.path, tc.body)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("POST %s = %d, want 400: %s", tc.path, rec.Code, rec.Body.String())
		}
	}

	if rec := doReq(t, h, "GET", "/api/tmdb/search?q=", nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("tmdb search empty q = %d, want 400", rec.Code)
	}
	for _, p := range []string{
		"/api/tmdb/image",
		"/api/tmdb/image?path=../etc/passwd",
		"/api/tmdb/image?path=%2Fmatrix.jpg&size=original",
	} {
		if rec := doReq(t, h, "GET", p, nil); rec.Code != http.StatusNotFound {
			t.Fatalf("GET %s = %d, want 404", p, rec.Code)
		}
	}

	// 列表筛选参数（分组/目录/追更中）应被接受
	for _, p := range []string{
		"/api/items?status=scraped&dir=%E7%94%B5%E5%BD%B1&tv_state=updating&sort=added_desc",
		"/api/items?status=missing&media_type=tv&sort=year_asc",
	} {
		if rec := doReq(t, h, "GET", p, nil); rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d", p, rec.Code)
		}
	}

	// 回收站目录设置可通过面板保存并持久化
	rec = doReq(t, h, "PUT", "/api/settings", map[string]any{
		"tmdb_api_key":        maskedKey,
		"tmdb_language":       "zh-CN",
		"request_interval_ms": 250,
		"write_mode":          "missing_only",
		"exclude_dirs":        []string{"#recycle"},
		"poll_interval_sec":   30,
		"debounce_ms":         1500,
		"trash_dir":           "my-trash",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT settings trash_dir = %d: %s", rec.Code, rec.Body.String())
	}
	st, err := settings.Load(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	if got := st.Get().TrashDir; got != "my-trash" {
		t.Fatalf("trash_dir = %q, want my-trash", got)
	}
}
