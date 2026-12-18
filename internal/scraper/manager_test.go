package scraper

import (
	"context"
	"encoding/xml"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"strm-nas/internal/logbuf"
	"strm-nas/internal/settings"
)

// mockTMDB 模拟 TMDB v3 API 与图片 CDN。
func mockTMDB(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	writeJSON := func(w http.ResponseWriter, body string) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, body)
	}
	mux.HandleFunc("/3/search/movie", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("query")
		switch {
		case strings.Contains(q, "Matrix") || strings.Contains(q, "黑客帝国"):
			writeJSON(w, `{"results":[{"id":603,"title":"黑客帝国","original_title":"The Matrix","release_date":"1999-03-30","poster_path":"/matrix-poster.jpg","backdrop_path":"/matrix-fanart.jpg","vote_average":8.2}]}`)
		case strings.Contains(q, "Some"):
			writeJSON(w, `{"results":[{"id":700,"title":"Some Movie","original_title":"Some Movie","release_date":"2020-05-01","poster_path":"/some-poster.jpg","backdrop_path":"","vote_average":6.5}]}`)
		default:
			writeJSON(w, `{"results":[]}`)
		}
	})
	mux.HandleFunc("/3/search/tv", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("query")
		if strings.Contains(q, "Breaking") || strings.Contains(q, "绝命毒师") {
			writeJSON(w, `{"results":[{"id":1399,"name":"绝命毒师","original_name":"Breaking Bad","first_air_date":"2008-01-20","poster_path":"/bb-poster.jpg","backdrop_path":"/bb-fanart.jpg","vote_average":8.9}]}`)
			return
		}
		writeJSON(w, `{"results":[]}`)
	})
	mux.HandleFunc("/3/movie/603", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, `{"id":603,"title":"黑客帝国","original_title":"The Matrix","overview":"尼奥发现真相","release_date":"1999-03-30","poster_path":"/matrix-poster.jpg","backdrop_path":"/matrix-fanart.jpg","vote_average":8.2,"genres":[{"id":1,"name":"动作"},{"id":2,"name":"科幻"}],"credits":{"cast":[{"name":"Keanu Reeves","character":"Neo","profile_path":"/keanu.jpg","order":0},{"name":"Laurence Fishburne","character":"Morpheus","profile_path":"/fishburne.jpg","order":1}]}}`)
	})
	mux.HandleFunc("/3/movie/700", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, `{"id":700,"title":"Some Movie","original_title":"Some Movie","overview":"flat movie","release_date":"2020-05-01","poster_path":"/some-poster.jpg","backdrop_path":"","vote_average":6.5,"genres":[],"credits":{"cast":[]}}`)
	})
	mux.HandleFunc("/3/movie/999", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, `{"id":999,"title":"Rematched Movie","original_title":"Rematched Movie","overview":"new match","release_date":"2001-01-01","poster_path":"/rematch-poster.jpg","backdrop_path":"/rematch-fanart.jpg","vote_average":7.7,"genres":[{"id":3,"name":"剧情"}],"credits":{"cast":[]}}`)
	})
	mux.HandleFunc("/3/tv/1399", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, `{"id":1399,"name":"绝命毒师","original_name":"Breaking Bad","overview":"化学老师制毒","first_air_date":"2008-01-20","poster_path":"/bb-poster.jpg","backdrop_path":"/bb-fanart.jpg","vote_average":8.9,"genres":[{"id":1,"name":"剧情"}],"number_of_episodes":5,"original_language":"en","seasons":[{"season_number":1,"episode_count":3,"poster_path":"/bb-s1.jpg"},{"season_number":2,"episode_count":2,"poster_path":"/bb-s2.jpg"}],"aggregate_credits":{"cast":[{"name":"Bryan Cranston","roles":[{"character":"Walter White"}],"profile_path":"/bryan.jpg","order":0}]}}`)
	})
	mux.HandleFunc("/3/tv/1399/season/1", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, `{"name":"第 1 季","overview":"第一季简介","poster_path":"/bb-s1.jpg","air_date":"2008-01-20","season_number":1,"episodes":[{"id":101,"episode_number":1,"name":"试播集","overview":"e1","air_date":"2008-01-20","still_path":"/bb-s1e1.jpg","episode_type":"standard"},{"id":102,"episode_number":2,"name":"猫在袋子里","overview":"e2","air_date":"2008-01-27","still_path":"/bb-s1e2.jpg","episode_type":"standard"},{"id":103,"episode_number":3,"name":"终局","overview":"e3","air_date":"2008-02-03","still_path":"/bb-s1e3.jpg","episode_type":"finale"}]}`)
	})
	mux.HandleFunc("/3/tv/1399/season/2", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, `{"name":"第 2 季","overview":"第二季简介","poster_path":"/bb-s2.jpg","air_date":"2009-03-08","season_number":2,"episodes":[{"id":201,"episode_number":1,"name":"第二季第一集","overview":"s2e1","air_date":"2009-03-08","still_path":"/bb-s2e1.jpg","episode_type":"standard"},{"id":202,"episode_number":2,"name":"第二季第二集","overview":"s2e2","air_date":"2009-03-15","still_path":"/bb-s2e2.jpg","episode_type":"finale"}]}`)
	})
	mux.HandleFunc("/3/tv/1399/images", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, `{"logos":[{"file_path":"/bb-en.png","iso_639_1":"en"},{"file_path":"/bb-zh.png","iso_639_1":"zh"}]}`)
	})
	for _, p := range []string{"/3/movie/603/images", "/3/movie/700/images", "/3/movie/999/images"} {
		mux.HandleFunc(p, func(w http.ResponseWriter, r *http.Request) {
			writeJSON(w, `{"logos":[{"file_path":"/movie-logo.png","iso_639_1":"zh"}]}`)
		})
	}
	mux.HandleFunc("/t/p/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = io.WriteString(w, "IMG:"+r.URL.Path)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	})
	return httptest.NewServer(mux)
}

func testEnv(t *testing.T, srv *httptest.Server) (*Manager, string, string) {
	t.Helper()
	root := t.TempDir()
	dataDir := t.TempDir()
	env := map[string]string{
		"TMDB_API_KEY":        "test-key",
		"TMDB_API_BASE":       srv.URL + "/3",
		"TMDB_IMAGE_BASE":     srv.URL + "/t/p",
		"REQUEST_INTERVAL_MS": "100",
	}
	for k, v := range env {
		t.Setenv(k, v)
	}
	st, err := settings.Load(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	cfg := st.Get()
	cfg.PollIntervalSec = 5
	cfg.DebounceMS = 100
	cfg.Watch = true
	cfg.Fanart = true
	cfg.Actors = true
	cfg.ClearLogo = true
	cfg.EpisodeInfo = true
	if _, err := st.Update(cfg); err != nil {
		t.Fatal(err)
	}
	log := logbuf.New("debug")
	m, err := NewManager(root, dataDir, st, log)
	if err != nil {
		t.Fatal(err)
	}
	return m, root, dataDir
}

func runQueued(t *testing.T, m *Manager) int {
	t.Helper()
	n := 0
	for {
		m.queueMu.Lock()
		l := len(m.queue)
		m.queueMu.Unlock()
		if l == 0 {
			return n
		}
		job, ok := m.nextJob(context.Background())
		if !ok {
			return n
		}
		m.processJob(context.Background(), job)
		n++
	}
}

func touchFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func mustExist(t *testing.T, path string) {
	t.Helper()
	if !fileExists(path) {
		t.Errorf("应存在文件：%s", path)
	}
}

func mustNotExist(t *testing.T, path string) {
	t.Helper()
	if fileExists(path) {
		t.Errorf("应已删除文件：%s", path)
	}
}

func TestScrapeMovieAndTVAndIncrementalCleanup(t *testing.T) {
	srv := mockTMDB(t)
	defer srv.Close()
	m, root, _ := testEnv(t, srv)
	ctx := context.Background()

	// 电影：The Matrix (1999)
	movieDir := filepath.Join(root, "The Matrix (1999)")
	movieStrm := filepath.Join(movieDir, "The Matrix (1999).strm")
	touchFile(t, movieStrm, "https://example.com/matrix\n")

	// 剧集：绝命毒师 Breaking Bad (2008)，第一季 3 集
	showDir := filepath.Join(root, "绝命毒师 Breaking Bad (2008)")
	for i := 1; i <= 3; i++ {
		touchFile(t, filepath.Join(showDir, "Season 01", "Breaking.Bad.S01E0"+string(rune('0'+i))+".strm"), "https://example.com/bb\n")
	}

	// 库根扁平电影：Some.Movie.2020.strm
	flatStrm := filepath.Join(root, "Some.Movie.2020.strm")
	touchFile(t, flatStrm, "https://example.com/some\n")

	if err := m.Reconcile(ctx, "test"); err != nil {
		t.Fatal(err)
	}
	if n := runQueued(t, m); n != 3 {
		t.Fatalf("首次应对 3 部作品排队刮削，实际 %d", n)
	}
	if err := m.Reconcile(ctx, "after"); err != nil {
		t.Fatal(err)
	}

	// 电影产物
	movieNfo := filepath.Join(movieDir, "The Matrix (1999).nfo")
	mustExist(t, movieNfo)
	mustExist(t, filepath.Join(movieDir, "poster.jpg"))
	mustExist(t, filepath.Join(movieDir, "fanart.jpg"))
	mustExist(t, filepath.Join(movieDir, "clearlogo.png"))
	var nfo workNFO
	data, _ := os.ReadFile(movieNfo)
	if err := xml.Unmarshal(data, &nfo); err != nil {
		t.Fatalf("解析 NFO 失败：%v", err)
	}
	if nfo.XMLName.Local != "movie" || nfo.Title != "黑客帝国" || nfo.TMDBID != "603" || nfo.Year != "1999" {
		t.Errorf("电影 NFO 内容异常：%+v", nfo)
	}
	if nfo.Ratings == nil || len(nfo.Ratings.Entries) != 1 || nfo.Ratings.Entries[0].Value != "8.2" {
		t.Errorf("电影评分异常：%+v", nfo.Ratings)
	}
	if len(nfo.Actors) != 2 || nfo.Actors[0].Name != "Keanu Reeves" || nfo.Actors[0].Thumb == "" {
		t.Errorf("电影演员异常：%+v", nfo.Actors)
	}
	if len(nfo.Genres) != 2 {
		t.Errorf("电影类型异常：%+v", nfo.Genres)
	}

	// 剧集产物
	mustExist(t, filepath.Join(showDir, "tvshow.nfo"))
	mustExist(t, filepath.Join(showDir, "poster.jpg"))
	mustExist(t, filepath.Join(showDir, "fanart.jpg"))
	mustExist(t, filepath.Join(showDir, "clearlogo.png"))
	mustExist(t, filepath.Join(showDir, "season01-poster.jpg"))
	mustExist(t, filepath.Join(showDir, "Season 01", "season.nfo"))
	mustExist(t, filepath.Join(showDir, "Season 01", "poster.jpg"))
	for i := 1; i <= 3; i++ {
		base := filepath.Join(showDir, "Season 01", "Breaking.Bad.S01E0"+string(rune('0'+i)))
		mustExist(t, base+".nfo")
		mustExist(t, base+"-thumb.jpg")
	}
	var tvNfo workNFO
	data, _ = os.ReadFile(filepath.Join(showDir, "tvshow.nfo"))
	_ = xml.Unmarshal(data, &tvNfo)
	if tvNfo.XMLName.Local != "tvshow" || tvNfo.TMDBID != "1399" || tvNfo.Title != "绝命毒师" || tvNfo.Year != "2008" {
		t.Errorf("剧集 NFO 异常：%+v", tvNfo)
	}
	var epNfo episodeNFO
	data, _ = os.ReadFile(filepath.Join(showDir, "Season 01", "Breaking.Bad.S01E01.nfo"))
	_ = xml.Unmarshal(data, &epNfo)
	if epNfo.Title != "试播集" || epNfo.Season != "1" || epNfo.Episode != "1" || epNfo.TMDBID != "101" || epNfo.ShowTitle != "绝命毒师" {
		t.Errorf("分集 NFO 异常：%+v", epNfo)
	}

	// 扁平电影产物
	mustExist(t, filepath.Join(root, "Some.Movie.2020.nfo"))
	mustExist(t, filepath.Join(root, "Some.Movie.2020-poster.jpg"))
	mustNotExist(t, filepath.Join(root, "Some.Movie.2020-fanart.jpg")) // 该片 TMDB 无背景图

	// 检查状态
	res := m.ListItems(ItemQuery{})
	if res.Stats.Total != 3 || res.Stats.OK != 3 {
		t.Errorf("统计异常：%+v", res.Stats)
	}
	for _, it := range res.Items {
		switch it.Key {
		case "The Matrix (1999)":
			if it.MediaType != "movie" || it.Title != "黑客帝国" || it.TMDBID != "603" || it.PosterURL == "" {
				t.Errorf("电影条目异常：%+v", it)
			}
		case "绝命毒师 Breaking Bad (2008)":
			if it.MediaType != "tv" || it.EPLocal != 3 || it.EpTMDB != 3 || it.Status != StatusOK {
				t.Errorf("剧集条目异常：%+v", it)
			}
		}
	}

	// 再次对账不应重复排队（幂等）
	if err := m.Reconcile(ctx, "idempotent"); err != nil {
		t.Fatal(err)
	}
	if n := runQueued(t, m); n != 0 {
		t.Errorf("无变更时不应再排队刮削，实际 %d", n)
	}

	// ---- 增量：剧集新增第二季第 1 集 ----
	s2e1 := filepath.Join(showDir, "Season 02", "Breaking.Bad.S02E01.strm")
	touchFile(t, s2e1, "https://example.com/bb-s2e1\n")
	// 记录旧文件 mtime 校验未重写
	oldEpiNfo := filepath.Join(showDir, "Season 01", "Breaking.Bad.S01E01.nfo")
	st1, _ := os.Stat(oldEpiNfo)

	if err := m.Reconcile(ctx, "add-episode"); err != nil {
		t.Fatal(err)
	}
	if n := runQueued(t, m); n != 1 {
		t.Fatalf("新增分集应只排队 1 部作品，实际 %d", n)
	}
	if err := m.Reconcile(ctx, "after-add"); err != nil {
		t.Fatal(err)
	}
	mustExist(t, filepath.Join(showDir, "Season 02", "Breaking.Bad.S02E01.nfo"))
	mustExist(t, filepath.Join(showDir, "Season 02", "Breaking.Bad.S02E01-thumb.jpg"))
	mustExist(t, filepath.Join(showDir, "Season 02", "season.nfo"))
	mustExist(t, filepath.Join(showDir, "season02-poster.jpg"))
	st2, _ := os.Stat(oldEpiNfo)
	if st1 != nil && st2 != nil && !st1.ModTime().Equal(st2.ModTime()) {
		t.Errorf("增量刮削不应重写已有分集 NFO")
	}
	res = m.ListItems(ItemQuery{Keyword: "绝命毒师"})
	if len(res.Items) != 1 || res.Items[0].Status != StatusUpdating || res.Items[0].EPLocal != 4 || res.Items[0].EpTMDB != 5 {
		t.Errorf("追更状态异常：%+v", res.Items)
	}

	// ---- 删除：删除第二季第 1 集 strm → 对应 nfo/thumb 应同步删除 ----
	if err := os.Remove(s2e1); err != nil {
		t.Fatal(err)
	}
	if err := m.Reconcile(ctx, "remove-episode"); err != nil {
		t.Fatal(err)
	}
	mustNotExist(t, filepath.Join(showDir, "Season 02", "Breaking.Bad.S02E01.nfo"))
	mustNotExist(t, filepath.Join(showDir, "Season 02", "Breaking.Bad.S02E01-thumb.jpg"))
	// 其它分集不受影响
	mustExist(t, oldEpiNfo)

	// ---- 删除整部电影 → 该作品刮削产物全部同步清理 ----
	if err := os.Remove(movieStrm); err != nil {
		t.Fatal(err)
	}
	if err := m.Reconcile(ctx, "remove-movie"); err != nil {
		t.Fatal(err)
	}
	mustNotExist(t, movieNfo)
	mustNotExist(t, filepath.Join(movieDir, "poster.jpg"))
	mustNotExist(t, filepath.Join(movieDir, "fanart.jpg"))
	mustNotExist(t, filepath.Join(movieDir, "clearlogo.png"))
	res = m.ListItems(ItemQuery{})
	if res.Stats.Total != 2 {
		t.Errorf("删除后应剩 2 部作品，实际 %d", res.Stats.Total)
	}

	// ---- 删除扁平电影 strm → 仅清理该主名元数据 ----
	if err := os.Remove(flatStrm); err != nil {
		t.Fatal(err)
	}
	if err := m.Reconcile(ctx, "remove-flat"); err != nil {
		t.Fatal(err)
	}
	mustNotExist(t, filepath.Join(root, "Some.Movie.2020.nfo"))
	mustNotExist(t, filepath.Join(root, "Some.Movie.2020-poster.jpg"))
	res = m.ListItems(ItemQuery{})
	if res.Stats.Total != 1 {
		t.Errorf("删除扁平电影后应剩 1 部作品，实际 %d", res.Stats.Total)
	}
}

func TestRematchAndClearAndManualDone(t *testing.T) {
	srv := mockTMDB(t)
	defer srv.Close()
	m, root, _ := testEnv(t, srv)
	ctx := context.Background()

	movieDir := filepath.Join(root, "The Matrix (1999)")
	touchFile(t, filepath.Join(movieDir, "The Matrix (1999).strm"), "https://example.com/m\n")
	if err := m.Reconcile(ctx, "test"); err != nil {
		t.Fatal(err)
	}
	runQueued(t, m)
	_ = m.Reconcile(ctx, "after")

	// 重新匹配到 999
	if err := m.EnqueueRematch("The Matrix (1999)", "999", "movie"); err != nil {
		t.Fatal(err)
	}
	if n := runQueued(t, m); n != 1 {
		t.Fatalf("重新匹配应执行 1 个任务，实际 %d", n)
	}
	_ = m.Reconcile(ctx, "after-rematch")
	nfoPath := filepath.Join(movieDir, "The Matrix (1999).nfo")
	data, _ := os.ReadFile(nfoPath)
	if !strings.Contains(string(data), "Rematched Movie") || !strings.Contains(string(data), "<tmdbid>999</tmdbid>") {
		t.Errorf("重新匹配后 NFO 未覆盖：%s", string(data))
	}

	// 设为不再自动刮削
	if err := m.SetManualDone("The Matrix (1999)", true); err != nil {
		t.Fatal(err)
	}
	res := m.ListItems(ItemQuery{})
	if len(res.Items) != 1 || res.Items[0].Status != StatusManual {
		t.Errorf("手动完成状态异常：%+v", res.Items)
	}

	// 清除刮削文件
	if err := m.ClearGenerated("The Matrix (1999)"); err != nil {
		t.Fatal(err)
	}
	mustNotExist(t, nfoPath)
	mustNotExist(t, filepath.Join(movieDir, "poster.jpg"))
	mustExist(t, filepath.Join(movieDir, "The Matrix (1999).strm"))
	res = m.ListItems(ItemQuery{})
	if len(res.Items) != 1 || res.Items[0].Status != StatusManual || res.Items[0].HasNFO {
		t.Errorf("清除后状态异常：%+v", res.Items)
	}
}

func TestExistingMetadataNotRescrapedAndCleanedOnDelete(t *testing.T) {
	srv := mockTMDB(t)
	defer srv.Close()
	m, root, _ := testEnv(t, srv)
	ctx := context.Background()

	// 关闭可选资源开关，使「有 NFO + 海报」即视为完整
	cfg := m.st.Get()
	cfg.Actors = false
	cfg.ClearLogo = false
	if _, err := m.st.Update(cfg); err != nil {
		t.Fatal(err)
	}

	// 模拟接管前已由其它工具刮削好的电影目录
	dir := filepath.Join(root, "旧刮削电影 (2018)")
	touchFile(t, filepath.Join(dir, "旧刮削电影.2018.strm"), "https://example.com/old\n")
	touchFile(t, filepath.Join(dir, "旧刮削电影.2018.nfo"), `<?xml version="1.0"?><movie><title>旧刮削电影</title><year>2018</year><tmdbid>555</tmdbid></movie>`)
	touchFile(t, filepath.Join(dir, "poster.jpg"), "old-poster")
	touchFile(t, filepath.Join(dir, "fanart.jpg"), "old-fanart")
	touchFile(t, filepath.Join(dir, "movie.zh.srt"), "subtitle")

	if err := m.Reconcile(ctx, "test"); err != nil {
		t.Fatal(err)
	}
	if n := runQueued(t, m); n != 0 {
		t.Errorf("已有完整元数据的作品不应自动刮削，实际排队 %d", n)
	}
	res := m.ListItems(ItemQuery{})
	if len(res.Items) != 1 || res.Items[0].Status != StatusOK {
		t.Fatalf("接管已有元数据状态异常：%+v", res.Items)
	}

	// 删除 strm → 标准命名的旧元数据也应清理，字幕保留
	_ = os.Remove(filepath.Join(dir, "旧刮削电影.2018.strm"))
	if err := m.Reconcile(ctx, "remove"); err != nil {
		t.Fatal(err)
	}
	mustNotExist(t, filepath.Join(dir, "旧刮削电影.2018.nfo"))
	mustNotExist(t, filepath.Join(dir, "poster.jpg"))
	mustNotExist(t, filepath.Join(dir, "fanart.jpg"))
	mustExist(t, filepath.Join(dir, "movie.zh.srt"))
}

func TestWatchLoopDetectsAddAndDelete(t *testing.T) {
	srv := mockTMDB(t)
	defer srv.Close()
	m, root, _ := testEnv(t, srv)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m.Start(ctx)
	defer m.Stop()

	// 等待就绪
	time.Sleep(300 * time.Millisecond)

	// 新增一部电影
	dir := filepath.Join(root, "The Matrix (1999)")
	strm := filepath.Join(dir, "The Matrix (1999).strm")
	touchFile(t, strm, "https://example.com/matrix\n")

	deadline := time.Now().Add(8 * time.Second)
	for {
		if fileExists(filepath.Join(dir, "poster.jpg")) && fileExists(filepath.Join(dir, "The Matrix (1999).nfo")) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("监听新增后 8 秒内未完成刮削；进度：%+v", m.GetProgress())
		}
		time.Sleep(100 * time.Millisecond)
	}

	// 删除 strm → 监听删除并清理
	_ = os.Remove(strm)
	deadline = time.Now().Add(8 * time.Second)
	for {
		if !fileExists(filepath.Join(dir, "poster.jpg")) && !fileExists(filepath.Join(dir, "The Matrix (1999).nfo")) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("监听删除后 8 秒内未清理刮削文件；进度：%+v", m.GetProgress())
		}
		time.Sleep(100 * time.Millisecond)
	}
}
