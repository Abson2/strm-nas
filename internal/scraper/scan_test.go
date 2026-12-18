package scraper

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"strm-nas/internal/logbuf"
	"strm-nas/internal/settings"
)

func sameWorks(a, b []Work) bool {
	if len(a) == 0 && len(b) == 0 {
		return true
	}
	return reflect.DeepEqual(a, b)
}

// mustMatchFullScan 校验缓存扫描结果与全量 ScanWorks 完全一致。
func mustMatchFullScan(t *testing.T, root string, excludes []string, got []Work) {
	t.Helper()
	want, err := ScanWorks(root, excludes)
	if err != nil {
		t.Fatalf("ScanWorks 失败：%v", err)
	}
	if !sameWorks(got, want) {
		t.Fatalf("缓存扫描结果与全量扫描不一致\n缓存：%+v\n全量：%+v", got, want)
	}
}

func TestScanWorksWithCacheMatchesFullScan(t *testing.T) {
	root := t.TempDir()
	excludes := []string{"#recycle"}

	touchFile(t, filepath.Join(root, "Movie A (2001)", "Movie A (2001).strm"), "https://example.com/a\n")
	touchFile(t, filepath.Join(root, "Show (2010)", "Season 01", "Show.S01E01.strm"), "https://example.com/e1\n")
	touchFile(t, filepath.Join(root, "Show (2010)", "Season 01", "Show.S01E02.strm"), "https://example.com/e2\n")
	touchFile(t, filepath.Join(root, "Show (2010)", "Season 02", "Show.S02E01.strm"), "https://example.com/e3\n")
	touchFile(t, filepath.Join(root, "Flat.Movie.1999.strm"), "https://example.com/flat\n")
	touchFile(t, filepath.Join(root, "#recycle", "junk.strm"), "https://example.com/junk\n")
	if err := os.MkdirAll(filepath.Join(root, "Empty Dir", "Nested Empty"), 0o755); err != nil {
		t.Fatal(err)
	}

	// 首次（强制完整）：所有目录都重新读取
	works, prev, stats, err := scanWorksWithCache(root, excludes, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	if stats.Dirs != stats.Read || stats.Cached != 0 || stats.Read == 0 {
		t.Fatalf("首次扫描应全部重新读取：%+v", stats)
	}
	mustMatchFullScan(t, root, excludes, works)

	// 无变化：全部命中缓存，结果一致
	works, prev, stats, err = scanWorksWithCache(root, excludes, prev, false)
	if err != nil {
		t.Fatal(err)
	}
	if stats.Read != 0 || stats.Cached != stats.Dirs {
		t.Fatalf("目录无变化时应全部命中缓存：%+v", stats)
	}
	mustMatchFullScan(t, root, excludes, works)

	// 某作品目录内新增 .strm：只重新读取该目录
	touchFile(t, filepath.Join(root, "Movie A (2001)", "Movie A (2001) - part2.strm"), "https://example.com/a2\n")
	works, prev, stats, err = scanWorksWithCache(root, excludes, prev, false)
	if err != nil {
		t.Fatal(err)
	}
	if stats.Read != 1 || stats.Cached != stats.Dirs-1 {
		t.Fatalf("仅修改了一个目录，应只重读 1 个：%+v", stats)
	}
	mustMatchFullScan(t, root, excludes, works)

	// 新增作品目录（含季目录）：根目录 + 新目录重新读取
	touchFile(t, filepath.Join(root, "New Show (2020)", "Season 01", "New.Show.S01E01.strm"), "https://example.com/n1\n")
	works, prev, stats, err = scanWorksWithCache(root, excludes, prev, false)
	if err != nil {
		t.Fatal(err)
	}
	if stats.Read != 3 {
		t.Fatalf("新增作品目录应重读根目录 + 2 个新目录，实际重读 %d：%+v", stats.Read, stats)
	}
	mustMatchFullScan(t, root, excludes, works)

	// 库根新增扁平 .strm：只重读根目录
	touchFile(t, filepath.Join(root, "Another.Flat.2005.strm"), "https://example.com/f2\n")
	works, prev, stats, err = scanWorksWithCache(root, excludes, prev, false)
	if err != nil {
		t.Fatal(err)
	}
	if stats.Read != 1 {
		t.Fatalf("库根新增文件应只重读根目录：%+v", stats)
	}
	mustMatchFullScan(t, root, excludes, works)

	// 删除 .strm：只重读所在目录，且作品随之消失
	if err := os.Remove(filepath.Join(root, "Movie A (2001)", "Movie A (2001) - part2.strm")); err != nil {
		t.Fatal(err)
	}
	works, prev, stats, err = scanWorksWithCache(root, excludes, prev, false)
	if err != nil {
		t.Fatal(err)
	}
	if stats.Read != 1 {
		t.Fatalf("删除文件应只重读所在目录：%+v", stats)
	}
	mustMatchFullScan(t, root, excludes, works)

	// 排除目录内新增文件：目录 mtime 变化不影响扫描，且不应重读任何目录
	touchFile(t, filepath.Join(root, "#recycle", "ignored.strm"), "https://example.com/ignored\n")
	works, prev, stats, err = scanWorksWithCache(root, excludes, prev, false)
	if err != nil {
		t.Fatal(err)
	}
	if stats.Read != 0 {
		t.Fatalf("排除目录变化不应触发重读：%+v", stats)
	}
	mustMatchFullScan(t, root, excludes, works)

	// 缓存过期后强制完整刷新：结果一致且全部重读
	works, _, stats, err = scanWorksWithCache(root, excludes, prev, true)
	if err != nil {
		t.Fatal(err)
	}
	if stats.Read != stats.Dirs || stats.Cached != 0 {
		t.Fatalf("强制刷新应全部重新读取：%+v", stats)
	}
	mustMatchFullScan(t, root, excludes, works)
}

func TestScanCacheManagerPersistenceAndExpiry(t *testing.T) {
	root := t.TempDir()
	dataDir := t.TempDir()
	touchFile(t, filepath.Join(root, "Movie A (2001)", "Movie A (2001).strm"), "https://example.com/a\n")
	touchFile(t, filepath.Join(root, "Show (2010)", "Season 01", "Show.S01E01.strm"), "https://example.com/e1\n")

	st, err := settings.Load(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	log := logbuf.New("debug")
	m, err := NewManager(root, dataDir, st, log)
	if err != nil {
		t.Fatal(err)
	}
	cfg := st.Get()

	cachePath := filepath.Join(dataDir, scanCacheFileName)
	works, err := m.scanWorks(cfg, false)
	if err != nil {
		t.Fatal(err)
	}
	mustMatchFullScan(t, root, m.excludeDirsForScan(cfg), works)
	first, err := os.ReadFile(cachePath)
	if err != nil {
		t.Fatalf("应写入扫描缓存文件：%v", err)
	}
	c := loadScanCache(cachePath, root)
	if c == nil || c.UpdatedAt == "" || len(c.Dirs) == 0 {
		t.Fatalf("缓存文件内容异常：%+v", c)
	}

	// 同一 Manager 再次扫描：目录未变化，不应重读也不应重写缓存文件
	if _, err := m.scanWorks(cfg, false); err != nil {
		t.Fatal(err)
	}
	if second, _ := os.ReadFile(cachePath); string(second) != string(first) {
		t.Fatalf("目录未变化时不应重写扫描缓存")
	}

	// 模拟重启：新 Manager 从数据目录加载缓存，同样不需要重读/重写
	m2, err := NewManager(root, dataDir, st, log)
	if err != nil {
		t.Fatal(err)
	}
	if m2.scanCache == nil || m2.scanCache.Root != root {
		t.Fatalf("重启后应加载已持久化的扫描缓存：%+v", m2.scanCache)
	}
	if _, err := m2.scanWorks(cfg, false); err != nil {
		t.Fatal(err)
	}
	if third, _ := os.ReadFile(cachePath); string(third) != string(first) {
		t.Fatalf("重启后目录未变化时不应重写扫描缓存")
	}

	// 缓存超时（UpdatedAt 早于 scanFullRefreshInterval）→ 强制完整刷新并更新时间
	c.UpdatedAt = time.Now().Add(-2 * scanFullRefreshInterval).Format(time.RFC3339)
	if err := saveScanCache(cachePath, c); err != nil {
		t.Fatal(err)
	}
	m3, err := NewManager(root, dataDir, st, log)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m3.scanWorks(cfg, false); err != nil {
		t.Fatal(err)
	}
	c3 := loadScanCache(cachePath, root)
	if c3 == nil {
		t.Fatal("刷新后应保留扫描缓存")
	}
	ts, err := time.Parse(time.RFC3339, c3.UpdatedAt)
	if err != nil || time.Since(ts) > time.Minute {
		t.Fatalf("超时后应刷新 UpdatedAt，实际 %q", c3.UpdatedAt)
	}

	// 排除目录变化：缓存签名不匹配 → 重置并重新完整扫描
	cfg2 := cfg
	cfg2.ExcludeDirs = append(append([]string(nil), cfg.ExcludeDirs...), "Movie A (2001)")
	works, err = m3.scanWorks(cfg2, false)
	if err != nil {
		t.Fatal(err)
	}
	mustMatchFullScan(t, root, m3.excludeDirsForScan(cfg2), works)
	for _, w := range works {
		if w.Key == "Movie A (2001)" {
			t.Fatalf("排除目录变化后不应再出现被排除作品：%+v", w)
		}
	}
	c3 = loadScanCache(cachePath, root)
	if c3 == nil || c3.Excludes != excludesSignature(normalizeExcludeDirs(m3.excludeDirsForScan(cfg2))) {
		t.Fatalf("排除目录变化后缓存签名应更新：%+v", c3)
	}

	// 缓存文件损坏：回退为完整扫描，不报错
	if err := os.WriteFile(cachePath, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if loadScanCache(cachePath, root) != nil {
		t.Fatal("损坏的缓存文件应被忽略")
	}
	m4, err := NewManager(root, dataDir, st, log)
	if err != nil {
		t.Fatal(err)
	}
	works, err = m4.scanWorks(cfg2, false)
	if err != nil {
		t.Fatalf("缓存损坏时扫描仍应成功：%v", err)
	}
	mustMatchFullScan(t, root, m4.excludeDirsForScan(cfg2), works)
	if loadScanCache(cachePath, root) == nil {
		t.Fatal("损坏缓存应被重新生成")
	}

	// 库根变更：旧缓存不适用，自动重置
	root2 := t.TempDir()
	touchFile(t, filepath.Join(root2, "Other (2022)", "Other.strm"), "https://example.com/o\n")
	m5, err := NewManager(root2, dataDir, st, log)
	if err != nil {
		t.Fatal(err)
	}
	if m5.scanCache != nil {
		t.Fatalf("库根变更时不应复用旧缓存：%+v", m5.scanCache)
	}
	works, err = m5.scanWorks(cfg, false)
	if err != nil {
		t.Fatal(err)
	}
	mustMatchFullScan(t, root2, m5.excludeDirsForScan(cfg), works)
	if c5 := loadScanCache(cachePath, root2); c5 == nil || c5.Root != root2 {
		t.Fatalf("应写入新库根的缓存：%+v", c5)
	}
}

func TestReconcilePollUsesCacheAndDetectsChanges(t *testing.T) {
	srv := mockTMDB(t)
	defer srv.Close()
	m, root, _ := testEnv(t, srv)
	ctx := context.Background()

	movieDir := filepath.Join(root, "The Matrix (1999)")
	movieStrm := filepath.Join(movieDir, "The Matrix (1999).strm")
	touchFile(t, movieStrm, "https://example.com/matrix\n")

	if err := m.Reconcile(ctx, "startup"); err != nil {
		t.Fatal(err)
	}
	if n := runQueued(t, m); n != 1 {
		t.Fatalf("首次应对 1 部作品排队，实际 %d", n)
	}
	if err := m.Reconcile(ctx, "after-job"); err != nil {
		t.Fatal(err)
	}

	// 定时轮询（走缓存）新增一部电影：目录 mtime 变化，应能发现并入队
	dir2 := filepath.Join(root, "Some Movie (2020)")
	touchFile(t, filepath.Join(dir2, "Some.Movie.2020.strm"), "https://example.com/some\n")
	if err := m.Reconcile(ctx, "poll"); err != nil {
		t.Fatal(err)
	}
	if n := runQueued(t, m); n != 1 {
		t.Fatalf("轮询应发现新增作品并排队 1 部，实际 %d", n)
	}
	if err := m.Reconcile(ctx, "after-job"); err != nil {
		t.Fatal(err)
	}
	mustExist(t, filepath.Join(dir2, "poster.jpg"))
	mustExist(t, filepath.Join(dir2, "Some.Movie.2020.nfo"))

	// 定时轮询（走缓存）删除：清理刮削产物
	if err := os.Remove(movieStrm); err != nil {
		t.Fatal(err)
	}
	if err := m.Reconcile(ctx, "poll"); err != nil {
		t.Fatal(err)
	}
	mustNotExist(t, filepath.Join(movieDir, "poster.jpg"))
	mustNotExist(t, filepath.Join(movieDir, "The Matrix (1999).nfo"))

	// 缓存命中情况下结果仍与全量一致（状态中只剩 1 部作品）
	res := m.ListItems(ItemQuery{})
	if res.Stats.Total != 1 {
		t.Fatalf("删除后应剩 1 部作品，实际 %d", res.Stats.Total)
	}
}
