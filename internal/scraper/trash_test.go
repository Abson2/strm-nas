package scraper

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTrashMovesMetadataInsteadOfDeleting(t *testing.T) {
	srv := mockTMDB(t)
	defer srv.Close()
	m, root, dataDir := testEnv(t, srv)
	ctx := context.Background()

	movieDir := filepath.Join(root, "The Matrix (1999)")
	strm := filepath.Join(movieDir, "The Matrix (1999).strm")
	touchFile(t, strm, "https://example.com/matrix\n")
	if err := m.Reconcile(ctx, "test"); err != nil {
		t.Fatal(err)
	}
	runQueued(t, m)
	if err := m.Reconcile(ctx, "after"); err != nil {
		t.Fatal(err)
	}
	posterBefore, err := os.ReadFile(filepath.Join(movieDir, "poster.jpg"))
	if err != nil {
		t.Fatalf("刮削后应有海报：%v", err)
	}

	// 删除 strm → 刮削产物移入回收站，保留相对路径
	if err := os.Remove(strm); err != nil {
		t.Fatal(err)
	}
	if err := m.Reconcile(ctx, "remove-movie"); err != nil {
		t.Fatal(err)
	}
	trash := filepath.Join(dataDir, "trash")
	mustNotExist(t, filepath.Join(movieDir, "The Matrix (1999).nfo"))
	mustNotExist(t, filepath.Join(movieDir, "poster.jpg"))
	mustExist(t, filepath.Join(trash, "The Matrix (1999)", "The Matrix (1999).nfo"))
	mustExist(t, filepath.Join(trash, "The Matrix (1999)", "poster.jpg"))
	mustExist(t, filepath.Join(trash, "The Matrix (1999)", "fanart.jpg"))
	mustExist(t, filepath.Join(trash, "The Matrix (1999)", "clearlogo.png"))

	posterAfter, err := os.ReadFile(filepath.Join(trash, "The Matrix (1999)", "poster.jpg"))
	if err != nil {
		t.Fatal(err)
	}
	if string(posterBefore) != string(posterAfter) {
		t.Errorf("回收站文件内容应与原文件一致")
	}
	// 回收站内不应出现 .strm
	_ = filepath.WalkDir(trash, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.EqualFold(filepath.Ext(d.Name()), ".strm") {
			t.Errorf("回收站不应包含 .strm：%s", path)
		}
		return nil
	})

	// 同一作品再次生成后删除：目标重名应追加时间戳，不覆盖旧文件
	touchFile(t, strm, "https://example.com/matrix\n")
	if err := m.Reconcile(ctx, "re-add"); err != nil {
		t.Fatal(err)
	}
	runQueued(t, m)
	if err := m.Reconcile(ctx, "after-re-add"); err != nil {
		t.Fatal(err)
	}
	mustExist(t, filepath.Join(movieDir, "poster.jpg"))
	if err := os.Remove(strm); err != nil {
		t.Fatal(err)
	}
	if err := m.Reconcile(ctx, "remove-again"); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(filepath.Join(trash, "The Matrix (1999)"))
	if err != nil {
		t.Fatal(err)
	}
	posterCount := 0
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "poster") && strings.HasSuffix(e.Name(), ".jpg") {
			posterCount++
		}
	}
	if posterCount != 2 {
		t.Errorf("重名海报应保留两份（原文件 + 时间戳副本），实际 %d 份：%v", posterCount, entries)
	}
}

func TestTrashDirSettingAndInLibraryExclusion(t *testing.T) {
	srv := mockTMDB(t)
	defer srv.Close()
	m, root, dataDir := testEnv(t, srv)
	ctx := context.Background()
	st := m.SettingsStore()

	// 相对路径按数据目录解析
	cfg := st.Get()
	cfg.TrashDir = "custom-trash"
	if _, err := st.Update(cfg); err != nil {
		t.Fatal(err)
	}
	movieDir := filepath.Join(root, "Some Movie (2020)")
	touchFile(t, filepath.Join(movieDir, "Some Movie (2020).strm"), "https://example.com/some\n")
	if err := m.Reconcile(ctx, "test"); err != nil {
		t.Fatal(err)
	}
	runQueued(t, m)
	if err := m.Reconcile(ctx, "after"); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(movieDir, "Some Movie (2020).strm")); err != nil {
		t.Fatal(err)
	}
	if err := m.Reconcile(ctx, "remove"); err != nil {
		t.Fatal(err)
	}
	mustExist(t, filepath.Join(dataDir, "custom-trash", "Some Movie (2020)", "Some Movie (2020).nfo"))

	// 回收站指向库内目录：扫描/目录列表应自动排除，且清理继续生效
	inLibTrash := filepath.Join(root, "_recycle")
	cfg = st.Get()
	cfg.TrashDir = inLibTrash
	if _, err := st.Update(cfg); err != nil {
		t.Fatal(err)
	}
	touchFile(t, filepath.Join(inLibTrash, "ShouldNotScan", "x.strm"), "https://example.com/x\n")
	if err := m.Reconcile(ctx, "skip-trash"); err != nil {
		t.Fatal(err)
	}
	for _, d := range m.ListDirs() {
		if d == "_recycle" {
			t.Errorf("库内回收站目录不应出现在目录筛选里：%v", m.ListDirs())
		}
	}
	for _, it := range m.ListItems(ItemQuery{}).Items {
		if strings.HasPrefix(it.Key, "_recycle") {
			t.Errorf("库内回收站不应被扫描为作品：%s", it.Key)
		}
	}
	// 再刮一部并删除，产物应进入库内回收站目录
	matrixDir := filepath.Join(root, "The Matrix (1999)")
	touchFile(t, filepath.Join(matrixDir, "The Matrix (1999).strm"), "https://example.com/m\n")
	if err := m.Reconcile(ctx, "add"); err != nil {
		t.Fatal(err)
	}
	runQueued(t, m)
	if err := m.Reconcile(ctx, "after-add"); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(matrixDir, "The Matrix (1999).strm")); err != nil {
		t.Fatal(err)
	}
	if err := m.Reconcile(ctx, "remove2"); err != nil {
		t.Fatal(err)
	}
	mustExist(t, filepath.Join(inLibTrash, "The Matrix (1999)", "The Matrix (1999).nfo"))
	// 仍不应被扫描成作品
	for _, it := range m.ListItems(ItemQuery{}).Items {
		if strings.HasPrefix(it.Key, "_recycle") {
			t.Errorf("回收站内文件不应被扫描为作品：%s", it.Key)
		}
	}
}

func TestTrashDryRunKeepsFiles(t *testing.T) {
	srv := mockTMDB(t)
	defer srv.Close()
	m, root, dataDir := testEnv(t, srv)
	ctx := context.Background()
	movieDir := filepath.Join(root, "The Matrix (1999)")
	strm := filepath.Join(movieDir, "The Matrix (1999).strm")
	touchFile(t, strm, "https://example.com/m\n")
	if err := m.Reconcile(ctx, "test"); err != nil {
		t.Fatal(err)
	}
	runQueued(t, m)
	if err := m.Reconcile(ctx, "after"); err != nil {
		t.Fatal(err)
	}

	st := m.SettingsStore()
	cfg := st.Get()
	cfg.DryRun = true
	if _, err := st.Update(cfg); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(strm); err != nil {
		t.Fatal(err)
	}
	if err := m.Reconcile(ctx, "remove-dry"); err != nil {
		t.Fatal(err)
	}
	// dry-run 下原文件仍在，回收站不产生文件
	mustExist(t, filepath.Join(movieDir, "poster.jpg"))
	if _, err := os.Stat(filepath.Join(dataDir, "trash")); err == nil {
		t.Errorf("dry-run 不应创建回收站文件")
	}
}

func TestCopyFileExclusive(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src.jpg")
	dst := filepath.Join(dir, "sub", "dst.jpg")
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	touchFile(t, src, "payload-123")
	if err := copyFileExclusive(src, dst); err != nil {
		t.Fatalf("copyFileExclusive: %v", err)
	}
	got, err := os.ReadFile(dst)
	if err != nil || string(got) != "payload-123" {
		t.Fatalf("目标内容异常：%q err=%v", string(got), err)
	}
	if fileExists(src) {
		t.Errorf("复制完成后应删除源文件")
	}
	// 目标已存在时不得覆盖
	touchFile(t, src, "new-payload")
	if err := copyFileExclusive(src, dst); err == nil {
		t.Errorf("目标已存在时 copyFileExclusive 应失败")
	}
	got, _ = os.ReadFile(dst)
	if string(got) != "payload-123" {
		t.Errorf("已有目标不应被覆盖：%q", string(got))
	}
	if !fileExists(src) {
		t.Errorf("复制失败时源文件应保留")
	}
}

func TestUniqueTrashDest(t *testing.T) {
	dir := t.TempDir()
	dst := filepath.Join(dir, "poster.jpg")
	if got := uniqueTrashDest(dst); got != dst {
		t.Errorf("目标不存在时应原样返回：%s", got)
	}
	touchFile(t, dst, "old")
	got := uniqueTrashDest(dst)
	if got == dst {
		t.Fatalf("目标已存在时应生成新文件名")
	}
	if filepath.Dir(got) != dir || !strings.HasPrefix(filepath.Base(got), "poster.") || !strings.HasSuffix(got, ".jpg") {
		t.Errorf("重名文件命名异常：%s", got)
	}
	touchFile(t, got, "old2")
	got2 := uniqueTrashDest(dst)
	if got2 == got || got2 == dst {
		t.Errorf("再次重名应生成不同文件名：%s", got2)
	}
}
