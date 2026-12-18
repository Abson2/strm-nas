package scraper

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

func TestDashboardDetailAndFilters(t *testing.T) {
	srv := mockTMDB(t)
	defer srv.Close()
	m, root, _ := testEnv(t, srv)
	ctx := context.Background()

	movieDir := filepath.Join(root, "The Matrix (1999)")
	touchFile(t, filepath.Join(movieDir, "The Matrix (1999).strm"), "https://example.com/matrix\n")
	showDir := filepath.Join(root, "绝命毒师 Breaking Bad (2008)")
	for i := 1; i <= 3; i++ {
		touchFile(t, filepath.Join(showDir, "Season 01", "Breaking.Bad.S01E0"+string(rune('0'+i))+".strm"), "https://example.com/bb\n")
	}
	if err := m.Reconcile(ctx, "test"); err != nil {
		t.Fatal(err)
	}
	runQueued(t, m)
	if err := m.Reconcile(ctx, "after"); err != nil {
		t.Fatal(err)
	}

	// 状态分组筛选
	if res := m.ListItems(ItemQuery{Status: "scraped"}); res.Total != 2 {
		t.Errorf("已刮削分组应有 2 部，实际 %d", res.Total)
	}
	if res := m.ListItems(ItemQuery{Status: "missing"}); res.Total != 0 {
		t.Errorf("待刮削分组应为 0，实际 %d", res.Total)
	}
	if res := m.ListItems(ItemQuery{Status: "doubt"}); res.Total != 0 {
		t.Errorf("存疑分组应为 0，实际 %d", res.Total)
	}
	// 目录筛选
	if res := m.ListItems(ItemQuery{Dir: "The Matrix (1999)"}); res.Total != 1 || res.Items[0].Key != "The Matrix (1999)" {
		t.Errorf("目录筛选异常：%+v", res.Items)
	}
	// 追更中筛选（mock 未返回 status=Ended，剧集默认追更中）
	if res := m.ListItems(ItemQuery{TVState: "updating"}); res.Total != 1 || res.Items[0].MediaType != MediaTypeTV {
		t.Errorf("追更中筛选异常：%+v", res.Items)
	}
	if res := m.ListItems(ItemQuery{TVState: "ended"}); res.Total != 0 {
		t.Errorf("完结筛选应为 0，实际 %d", res.Total)
	}
	// 目录列表
	dirs := m.ListDirs()
	want := map[string]bool{"The Matrix (1999)": true, "绝命毒师 Breaking Bad (2008)": true}
	if len(dirs) != 2 || !want[dirs[0]] || !want[dirs[1]] {
		t.Errorf("目录列表异常：%v", dirs)
	}

	// 电影详情
	mov, err := m.WorkDetail("The Matrix (1999)")
	if err != nil {
		t.Fatal(err)
	}
	if mov.Path != "/The Matrix (1999)" || mov.MediaType != MediaTypeMovie {
		t.Errorf("电影详情基础字段异常：%+v", mov)
	}
	if len(mov.Genres) != 2 || mov.Overview == "" || mov.Rating <= 0 {
		t.Errorf("电影详情 NFO 字段异常：genres=%v overview=%q rating=%v", mov.Genres, mov.Overview, mov.Rating)
	}
	if len(mov.Actors) != 2 || mov.Actors[0].Name != "Keanu Reeves" || mov.Actors[0].Role != "Neo" {
		t.Errorf("电影演员异常：%+v", mov.Actors)
	}
	if len(mov.Seasons) != 0 {
		t.Errorf("电影不应有分集：%+v", mov.Seasons)
	}

	// 剧集详情
	tv, err := m.WorkDetail("绝命毒师 Breaking Bad (2008)")
	if err != nil {
		t.Fatal(err)
	}
	if tv.TVState != "updating" || len(tv.Actors) != 1 || tv.Actors[0].Name != "Bryan Cranston" {
		t.Errorf("剧集详情异常：tv_state=%s actors=%+v", tv.TVState, tv.Actors)
	}
	if len(tv.Seasons) != 1 || tv.Seasons[0].Season != 1 || tv.Seasons[0].Count != 3 || tv.Seasons[0].Scraped != 3 {
		t.Errorf("季度统计异常：%+v", tv.Seasons)
	}
	if len(tv.Seasons[0].Episodes) != 3 {
		t.Fatalf("分集数量异常：%+v", tv.Seasons[0].Episodes)
	}
	ep1 := tv.Seasons[0].Episodes[0]
	if ep1.Episode != 1 || ep1.Title != "试播集" || !ep1.Scraped || ep1.ThumbURL == "" {
		t.Errorf("分集详情异常：%+v", ep1)
	}

	// 搜索候选：片名搜索 + 纯数字 TMDB ID 查询
	cands, err := m.SearchCandidates(ctx, "movie", "黑客帝国")
	if err != nil || len(cands) != 1 || cands[0].ID != 603 || cands[0].PosterURL == "" {
		t.Fatalf("片名搜索异常：%+v err=%v", cands, err)
	}
	byID, err := m.SearchCandidates(ctx, "movie", "603")
	if err != nil || len(byID) != 1 || byID[0].Title != "黑客帝国" || byID[0].Year != 1999 {
		t.Fatalf("TMDB ID 查询异常：%+v err=%v", byID, err)
	}
	if byTV, err := m.SearchCandidates(ctx, "", "1399"); err != nil || len(byTV) != 1 || byTV[0].MediaType != "tv" || byTV[0].Title != "绝命毒师" {
		t.Fatalf("剧集 TMDB ID 查询异常：%+v err=%v", byTV, err)
	}
	if _, err := m.SearchCandidates(ctx, "movie", ""); err == nil || !strings.Contains(err.Error(), "请输入片名") {
		t.Errorf("空查询应报错：%v", err)
	}
	if _, err := m.SearchCandidates(ctx, "bad", "x"); err == nil {
		t.Errorf("非法类型应报错")
	}
}

func TestFinishAndConfirmMatch(t *testing.T) {
	srv := mockTMDB(t)
	defer srv.Close()
	m, root, _ := testEnv(t, srv)
	ctx := context.Background()

	showDir := filepath.Join(root, "绝命毒师 Breaking Bad (2008)")
	for i := 1; i <= 3; i++ {
		touchFile(t, filepath.Join(showDir, "Season 01", "Breaking.Bad.S01E0"+string(rune('0'+i))+".strm"), "https://example.com/bb\n")
	}
	if err := m.Reconcile(ctx, "test"); err != nil {
		t.Fatal(err)
	}
	runQueued(t, m)
	if err := m.Reconcile(ctx, "after"); err != nil {
		t.Fatal(err)
	}

	// 设为完结：新增分集也不再自动刮削
	if err := m.SetFinished("绝命毒师 Breaking Bad (2008)", true); err != nil {
		t.Fatal(err)
	}
	res := m.ListItems(ItemQuery{})
	if len(res.Items) != 1 || res.Items[0].TVState != "ended" || !res.Items[0].Finished {
		t.Fatalf("设为完结后状态异常：%+v", res.Items)
	}
	s2e1 := filepath.Join(showDir, "Season 02", "Breaking.Bad.S02E01.strm")
	touchFile(t, s2e1, "https://example.com/bb-s2\n")
	if err := m.Reconcile(ctx, "add-ep"); err != nil {
		t.Fatal(err)
	}
	if n := runQueued(t, m); n != 0 {
		t.Errorf("完结后不应自动排队，实际 %d", n)
	}

	// 手动重新刮削恢复为追更中
	if err := m.EnqueueRescrape("绝命毒师 Breaking Bad (2008)", nil); err != nil {
		t.Fatal(err)
	}
	runQueued(t, m)
	if err := m.Reconcile(ctx, "after-rescrape"); err != nil {
		t.Fatal(err)
	}
	res = m.ListItems(ItemQuery{})
	if len(res.Items) != 1 || res.Items[0].Finished || res.Items[0].TVState != "updating" {
		t.Fatalf("重新刮削后应恢复追更中：%+v", res.Items)
	}
	mustExist(t, filepath.Join(showDir, "Season 02", "Breaking.Bad.S02E01.nfo"))

	// 非剧集不能设为完结
	movieDir := filepath.Join(root, "The Matrix (1999)")
	touchFile(t, filepath.Join(movieDir, "The Matrix (1999).strm"), "https://example.com/m\n")
	if err := m.Reconcile(ctx, "add-movie"); err != nil {
		t.Fatal(err)
	}
	runQueued(t, m)
	if err := m.SetFinished("The Matrix (1999)", true); err == nil {
		t.Errorf("电影不应允许设为完结")
	}

	// 确认匹配：清除存疑状态但保留元数据
	m.stateMu.Lock()
	ws := m.state.Works["绝命毒师 Breaking Bad (2008)"]
	ws.Doubt = true
	ws.Pending = &PendingState{Status: "doubt"}
	ws.Status = StatusDoubt
	m.stateMu.Unlock()
	if res := m.ListItems(ItemQuery{Status: "doubt"}); res.Total != 1 {
		t.Fatalf("存疑筛选应命中 1 部，实际 %d", res.Total)
	}
	if err := m.ConfirmMatch("绝命毒师 Breaking Bad (2008)"); err != nil {
		t.Fatal(err)
	}
	if res := m.ListItems(ItemQuery{Status: "doubt"}); res.Total != 0 {
		t.Errorf("确认后不应再有存疑作品")
	}
	if ws := m.state.Works["绝命毒师 Breaking Bad (2008)"]; ws.Doubt || ws.Pending != nil || ws.Status == StatusDoubt {
		t.Errorf("确认匹配后状态异常：%+v", ws)
	}
	mustExist(t, filepath.Join(showDir, "tvshow.nfo"))
	if err := m.ConfirmMatch("not-exist"); err == nil {
		t.Errorf("不存在的作品应报错")
	}
}
