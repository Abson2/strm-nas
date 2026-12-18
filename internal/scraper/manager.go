// Package scraper 实现 STRM 作品扫描、TMDB 匹配、NFO/海报写入、增量监听与删除同步。
package scraper

import (
	"context"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"strm-nas/internal/logbuf"
	"strm-nas/internal/settings"
	"strm-nas/internal/tmdb"
)

const (
	retryBaseDelay = 15 * time.Minute
	retryMaxDelay  = 6 * time.Hour
	jobTimeout     = 10 * time.Minute
)

// Progress 运行进度（供面板展示）。
type Progress struct {
	Scanning       bool   `json:"scanning"`
	Scraping       bool   `json:"scraping"`
	Current        string `json:"current"`
	QueueLen       int    `json:"queue_len"`
	LastScanAt     string `json:"last_scan_at"`
	LastScanReason string `json:"last_scan_reason"`
	LastScanError  string `json:"last_scan_error,omitempty"`
	Works          int    `json:"works"`
	ScrapedOK      int    `json:"scraped_ok"`
	ScrapedFailed  int    `json:"scraped_failed"`
	LastMessage    string `json:"last_message"`
	LastMessageAt  string `json:"last_message_at"`
}

// Job 一部作品的刮削任务。
type Job struct {
	Key       string
	Reason    string // auto | manual | rematch
	Force     bool
	Overwrite *bool
	Rematch   *RematchSpec
}

// Manager 刮削协调器：对账（全量扫描 + 增量 diff）、任务队列、监听。
type Manager struct {
	root    string
	dataDir string
	st      *settings.Store
	log     *logbuf.Logger

	// opMu 串行化对账、刮削任务与手动操作（文件系统变更 + 状态写）
	opMu sync.Mutex

	stateMu sync.Mutex
	state   *State

	queueMu sync.Mutex
	queue   []*Job
	queued  map[string]*Job
	wake    chan struct{}

	progMu sync.Mutex
	prog   Progress

	// cacheMu 保护 scanCache（目录扫描缓存，参见 scan.go）
	cacheMu   sync.Mutex
	scanCache *scanCache

	scanTrigger chan string

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

// NewManager 创建协调器并加载持久化状态。
func NewManager(root, dataDir string, st *settings.Store, log *logbuf.Logger) (*Manager, error) {
	statePath := filepath.Join(dataDir, "state.json")
	state, err := loadState(statePath)
	if err != nil {
		log.Warnf("读取状态文件失败，已重建：%v", err)
	}
	m := &Manager{
		root:        root,
		dataDir:     dataDir,
		st:          st,
		log:         log,
		state:       state,
		queued:      map[string]*Job{},
		wake:        make(chan struct{}, 1),
		scanTrigger: make(chan string, 1),
		scanCache:   loadScanCache(filepath.Join(dataDir, scanCacheFileName), root),
	}
	return m, nil
}

// Start 启动协调器（对账循环、任务 worker、文件监听）。
func (m *Manager) Start(ctx context.Context) {
	m.ctx, m.cancel = context.WithCancel(ctx)
	m.wg.Add(3)
	go func() { defer m.wg.Done(); m.scannerLoop(m.ctx) }()
	go func() { defer m.wg.Done(); m.workerLoop(m.ctx) }()
	go func() { defer m.wg.Done(); m.watchLoop(m.ctx) }()
}

// Stop 停止协调器并等待所有 goroutine 退出。
func (m *Manager) Stop() {
	if m.cancel != nil {
		m.cancel()
	}
	m.wg.Wait()
}

// Log 返回日志器。
func (m *Manager) Log() *logbuf.Logger { return m.log }

// Root 返回媒体库根目录。
func (m *Manager) Root() string { return m.root }

// SettingsStore 返回设置存储。
func (m *Manager) SettingsStore() *settings.Store { return m.st }

func (m *Manager) statePath() string { return filepath.Join(m.dataDir, "state.json") }

// GetProgress 返回当前进度快照。
func (m *Manager) GetProgress() Progress {
	m.progMu.Lock()
	defer m.progMu.Unlock()
	return m.prog
}

func (m *Manager) setProgress(fn func(*Progress)) {
	m.progMu.Lock()
	fn(&m.prog)
	m.progMu.Unlock()
}

func (m *Manager) updateQueueLen() {
	m.queueMu.Lock()
	n := len(m.queue)
	m.queueMu.Unlock()
	m.setProgress(func(p *Progress) { p.QueueLen = n })
}

// TriggerScan 请求一次全量对账（非阻塞，已有待处理请求时会合并）。
func (m *Manager) TriggerScan(reason string) {
	select {
	case m.scanTrigger <- reason:
	default:
	}
}

// enqueue 加入任务队列；同作品已排队时就地升级（强制/覆盖/重新匹配）。
func (m *Manager) enqueue(j Job) {
	m.queueMu.Lock()
	if j.Key != "" {
		if existing, ok := m.queued[j.Key]; ok {
			if j.Force {
				existing.Force = true
			}
			if j.Overwrite != nil {
				existing.Overwrite = j.Overwrite
			}
			if j.Rematch != nil {
				existing.Rematch = j.Rematch
				existing.Reason = "rematch"
				existing.Force = true
			}
			m.queueMu.Unlock()
			m.signalWake()
			return
		}
	}
	job := j
	m.queue = append(m.queue, &job)
	if job.Key != "" {
		m.queued[job.Key] = &job
	}
	m.queueMu.Unlock()
	m.signalWake()
	m.updateQueueLen()
}

func (m *Manager) signalWake() {
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

func (m *Manager) nextJob(ctx context.Context) (*Job, bool) {
	for {
		m.queueMu.Lock()
		if len(m.queue) > 0 {
			j := m.queue[0]
			m.queue = m.queue[1:]
			if j.Key != "" {
				delete(m.queued, j.Key)
			}
			m.queueMu.Unlock()
			m.updateQueueLen()
			return j, true
		}
		m.queueMu.Unlock()
		select {
		case <-ctx.Done():
			return nil, false
		case <-m.wake:
		}
	}
}

// scannerLoop 首次启动立即对账一次，之后响应扫描触发与定时轮询。
func (m *Manager) scannerLoop(ctx context.Context) {
	m.Reconcile(ctx, "startup")
	for {
		cfg := m.st.Get()
		interval := time.Duration(cfg.PollIntervalSec) * time.Second
		if interval < 5*time.Second {
			interval = 5 * time.Second
		}
		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case reason := <-m.scanTrigger:
			timer.Stop()
			if strings.TrimSpace(reason) == "" {
				reason = "trigger"
			}
			m.Reconcile(ctx, reason)
		case <-timer.C:
			m.Reconcile(ctx, "poll")
		}
	}
}

func (m *Manager) workerLoop(ctx context.Context) {
	for {
		job, ok := m.nextJob(ctx)
		if !ok {
			return
		}
		m.processJob(ctx, job)
		// 队列排空后再对账一次：批量任务只触发一次，避免每个任务结束都扫盘
		m.queueMu.Lock()
		pending := len(m.queue)
		m.queueMu.Unlock()
		if pending == 0 {
			m.TriggerScan("after-job")
		}
	}
}

// scanUsesCache 高频后台对账优先复用目录缓存（只看目录 mtime 有变化的目录）；
// 启动、手动触发、设置变更、监听事件等仍强制完整读取，保证及时性。
func scanUsesCache(reason string) bool {
	switch reason {
	case "poll", "watch", "after-job":
		return true
	}
	return false
}

// Reconcile 全量对账：扫描磁盘、清理已删除媒体的刮削产物、刷新状态、为新/变更作品排队。
func (m *Manager) Reconcile(ctx context.Context, reason string) error {
	m.opMu.Lock()
	defer m.opMu.Unlock()

	cfg := m.st.Get()
	m.setProgress(func(p *Progress) {
		p.Scanning = true
		p.LastScanReason = reason
	})

	works, err := m.scanWorks(cfg, !scanUsesCache(reason))
	if err != nil {
		m.setProgress(func(p *Progress) {
			p.Scanning = false
			p.LastScanError = err.Error()
			p.LastScanAt = time.Now().Format(time.RFC3339)
		})
		m.log.Warnf("扫描媒体目录失败：%v", err)
		return err
	}

	excludes := normalizeExcludeDirs(m.excludeDirsForScan(cfg))
	workMap := make(map[string]Work, len(works))
	for _, w := range works {
		workMap[w.Key] = w
	}
	now := time.Now()
	cleanupCount := 0
	var jobs []Job

	m.stateMu.Lock()
	// 1) 磁盘上已不存在的作品：清理刮削产物（被排除目录内的状态保持不动）
	for key, ws := range m.state.Works {
		if isExcludedRel(key, excludes) {
			continue
		}
		if _, ok := workMap[key]; ok {
			continue
		}
		if n := m.cleanupRemovedWorkLocked(ws, cfg.DryRun); n > 0 {
			cleanupCount += n
			m.log.Infof("作品已删除：%s（%d 个刮削文件移入回收站）", key, n)
		}
		delete(m.state.Works, key)
	}

	// 2) 逐作品对账
	for i := range works {
		w := works[i]
		ws := m.state.Works[w.Key]
		if ws == nil {
			ws = newWorkState(w.Key)
			m.state.Works[w.Key] = ws
		}
		// 2.1 .strm 删除 → 同步清理该 strm 的刮削产物
		removed := diffRemoved(ws.Strm, w.EntriesRel)
		if len(removed) > 0 {
			if n := m.cleanupRemovedStrmLocked(ws, removed, cfg.DryRun); n > 0 {
				cleanupCount += n
				m.log.Infof("检测到 .strm 删除：%s（%d 个刮削文件移入回收站）", w.Key, n)
			}
		}
		// 2.2 季级生成文件（季海报/季 NFO）对应的季已不存在 → 清理
		if ResolveMediaType(w) == MediaTypeTV || ws.MediaType == MediaTypeTV {
			if n := m.cleanupSeasonEntriesLocked(ws, w, cfg.DryRun); n > 0 {
				cleanupCount += n
			}
		}
		// 2.3 刷新状态
		m.refreshWorkStateLocked(w, ws)
		// 2.4 判断是否需要刮削
		if needsScrape(w, ws, cfg) && retryDue(ws, now) {
			jobs = append(jobs, Job{Key: w.Key, Reason: "auto"})
		}
	}
	if err := saveState(m.statePath(), m.state); err != nil {
		m.log.Warnf("保存状态失败：%v", err)
	}
	workCount := len(m.state.Works)
	m.stateMu.Unlock()

	for _, j := range jobs {
		m.enqueue(j)
	}
	m.setProgress(func(p *Progress) {
		p.Scanning = false
		p.LastScanAt = time.Now().Format(time.RFC3339)
		p.LastScanError = ""
		p.Works = workCount
	})
	switch {
	case len(jobs) > 0:
		m.log.Infof("对账完成（%s）：%d 部作品，%d 部待刮削", reason, workCount, len(jobs))
	case reason != "startup" && cleanupCount == 0:
		m.log.Debugf("对账完成（%s）：%d 部作品，无变化", reason, workCount)
	}
	return nil
}

func diffRemoved(prev, cur []string) []string {
	if len(prev) == 0 {
		return nil
	}
	curSet := make(map[string]bool, len(cur))
	for _, c := range cur {
		curSet[c] = true
	}
	var removed []string
	for _, p := range prev {
		if !curSet[p] {
			removed = append(removed, p)
		}
	}
	return removed
}

// needsScrape 判断作品是否还需要（增量）刮削。
func needsScrape(w Work, ws *WorkState, cfg settings.Settings) bool {
	if ws.ManualDone || ws.Finished {
		return false
	}
	// 根 NFO / 海报缺失
	if !ws.HasNFO || !ws.HasPoster {
		return true
	}
	// 可选资源缺失，且此前没有确认过 TMDB 确实没有该资源
	if cfg.Fanart && !ws.HasFanart && !ws.NoBackdrop {
		return true
	}
	if cfg.ClearLogo && !ws.HasLogo && !ws.NoLogo {
		return true
	}
	if cfg.Actors && !ws.HasActors && !ws.NoActors {
		return true
	}
	// 剧集：本地分集/季目录缺 NFO（新增集数的增量入口）
	if cfg.EpisodeInfo && ws.MediaType == MediaTypeTV && w.FlatFile == "" && EpisodeMetaMissing(w) {
		return true
	}
	return false
}

func retryDue(ws *WorkState, now time.Time) bool {
	if strings.TrimSpace(ws.NextRetryAt) == "" {
		return true
	}
	t, err := time.Parse(time.RFC3339, ws.NextRetryAt)
	if err != nil {
		return true
	}
	return !now.Before(t)
}

func backoffDuration(retryCount int) time.Duration {
	d := retryBaseDelay
	for i := 1; i < retryCount; i++ {
		d *= 2
		if d >= retryMaxDelay {
			return retryMaxDelay
		}
	}
	if d > retryMaxDelay {
		d = retryMaxDelay
	}
	return d
}

func nowStr() string { return time.Now().Format(time.RFC3339) }

func reasonLabel(job *Job) string {
	switch job.Reason {
	case "manual":
		return "手动重新刮削"
	case "rematch":
		return "手动重新匹配"
	default:
		return "自动"
	}
}

func (m *Manager) newClient(cfg settings.Settings) *tmdb.Client {
	return tmdb.New(tmdb.Options{
		APIKey:     cfg.TMDBAPIKey,
		Language:   cfg.TMDBLanguage,
		APIBase:    cfg.TMDBApiBase,
		ImageBase:  cfg.TMDBImageBase,
		ProxyURL:   cfg.TMDBProxy,
		Timeout:    20 * time.Second,
		MaxRetries: 2,
		Interval:   time.Duration(cfg.RequestIntervalMS) * time.Millisecond,
		UserAgent:  "strm-nas/1.0",
	})
}

func (m *Manager) overwriteForJob(job *Job, ws *WorkState, cfg settings.Settings) bool {
	if job.Overwrite != nil {
		return *job.Overwrite
	}
	if job.Rematch != nil {
		return true
	}
	// 自动任务针对已刮削过的作品：只补缺（增量），不整体重写
	if job.Reason == "auto" && ws.LastScrapeAt != "" {
		return false
	}
	return cfg.WriteMode == settings.WriteModeOverwrite
}

func (m *Manager) processJob(parent context.Context, job *Job) {
	m.opMu.Lock()
	defer m.opMu.Unlock()

	cfg := m.st.Get()
	m.setProgress(func(p *Progress) {
		p.Scraping = true
		p.Current = job.Key
	})
	defer m.setProgress(func(p *Progress) {
		p.Scraping = false
		p.Current = ""
	})

	works, err := m.scanWorks(cfg, false)
	if err != nil {
		m.failJob(job, nil, fmt.Errorf("扫描目录失败：%w", err))
		return
	}
	var w *Work
	for i := range works {
		if works[i].Key == job.Key {
			wi := works[i]
			w = &wi
			break
		}
	}
	if w == nil {
		// 排队后作品已被删除：清理
		m.stateMu.Lock()
		if ws := m.state.Works[job.Key]; ws != nil {
			if n := m.cleanupRemovedWorkLocked(ws, cfg.DryRun); n > 0 {
				m.log.Infof("作品已删除：%s（%d 个刮削文件移入回收站）", job.Key, n)
			}
			delete(m.state.Works, job.Key)
			_ = saveState(m.statePath(), m.state)
		}
		m.stateMu.Unlock()
		return
	}

	m.stateMu.Lock()
	var wst *WorkState
	if cur := m.state.Works[job.Key]; cur != nil {
		wst = cloneWorkState(cur)
	} else {
		wst = newWorkState(job.Key)
	}
	m.stateMu.Unlock()

	if strings.TrimSpace(cfg.TMDBAPIKey) == "" {
		m.failJob(job, w, fmt.Errorf("未配置 TMDB API Key，请先在设置中填写"))
		return
	}

	mediaType := ResolveMediaType(*w)
	if job.Rematch != nil {
		if mt := strings.ToLower(strings.TrimSpace(job.Rematch.MediaType)); mt == MediaTypeMovie || mt == MediaTypeTV {
			mediaType = mt
		}
	}
	overwrite := m.overwriteForJob(job, wst, cfg)
	client := m.newClient(cfg)

	jobCtx, cancel := context.WithTimeout(parent, jobTimeout)
	defer cancel()

	m.log.Infof("开始刮削：%s（%s，%s）", w.Key, mediaType, reasonLabel(job))
	m.setProgress(func(p *Progress) {
		p.LastMessage = "正在刮削：" + w.DisplayName
		p.LastMessageAt = nowStr()
	})

	detail, doubt, err := MatchWork(jobCtx, client, *w, mediaType, job.Rematch, wst.TMDBID, cfg.Actors)
	if err != nil {
		if parent.Err() == nil && jobCtx.Err() != nil {
			err = fmt.Errorf("刮削超时：%w", err)
		}
		m.failJob(job, w, fmt.Errorf("匹配失败：%w", err))
		return
	}
	if detail.MediaType == "" {
		detail.MediaType = mediaType
	}

	files := make(map[string]GenFile, len(wst.Generated))
	for k, v := range wst.Generated {
		files[k] = v
	}
	summary, werr := m.writeMetadata(jobCtx, *w, detail, doubt, overwrite, cfg, client, files)

	// 无论成功与否，都保留已写入文件的清单（用于删除同步）
	m.stateMu.Lock()
	ws := m.state.Works[job.Key]
	if ws == nil {
		ws = newWorkState(job.Key)
		m.state.Works[job.Key] = ws
	}
	ws.Generated = files
	ok := werr == nil && !cfg.DryRun
	if ok {
		ws.MediaType = detail.MediaType
		ws.Title = detail.DisplayTitle()
		ws.Year = detail.Year()
		ws.TMDBID = strconv.Itoa(detail.ID)
		ws.Overview = detail.Overview
		ws.Rating = detail.VoteAverage
		ws.Doubt = doubt
		ws.Pending = summary.Pending
		ws.EPLocal = summary.EPLocal
		ws.EpTMDB = summary.EpTMDB
		ws.EpScraped = summary.EpScraped
		ws.NoBackdrop = summary.NoBackdrop
		ws.NoLogo = summary.NoLogo
		ws.NoActors = summary.NoActors
		ws.ManualDone = false
		ws.Finished = false
		ws.Ended = detail.MediaType == MediaTypeTV && strings.EqualFold(strings.TrimSpace(detail.Status), "Ended")
		ws.LastError = ""
		ws.RetryCount = 0
		ws.NextRetryAt = ""
		ws.LastScrapeAt = nowStr()
	}
	m.refreshWorkStateLocked(*w, ws)
	if ok && needsScrape(*w, ws, cfg) {
		// 仍有缺失（多为可选图片下载失败）：安排退避重试
		ws.RetryCount++
		ws.NextRetryAt = time.Now().Add(backoffDuration(ws.RetryCount)).Format(time.RFC3339)
	}
	_ = saveState(m.statePath(), m.state)
	m.stateMu.Unlock()

	if werr != nil {
		m.log.Warnf("写入元数据失败：%s：%v", w.Key, werr)
		m.setProgress(func(p *Progress) {
			p.ScrapedFailed++
			p.LastMessage = "写入失败：" + w.DisplayName
			p.LastMessageAt = nowStr()
		})
		return
	}
	title := detail.DisplayTitle()
	if title == "" {
		title = w.DisplayName
	}
	if cfg.DryRun {
		m.log.Infof("[dry-run] %s：计划写入 %d 个文件（未落盘）", title, summary.Planned)
		m.setProgress(func(p *Progress) {
			p.LastMessage = "[dry-run] 将刮削：" + title
			p.LastMessageAt = nowStr()
		})
		return
	}
	msg := fmt.Sprintf("已刮削：%s（TMDB %d，写入 %d 个文件）", title, detail.ID, summary.Written)
	if doubt {
		msg += "【存疑，请人工确认】"
	}
	m.log.Infof("%s", msg)
	m.setProgress(func(p *Progress) {
		p.ScrapedOK++
		p.LastMessage = msg
		p.LastMessageAt = nowStr()
	})
}

func (m *Manager) failJob(job *Job, w *Work, err error) {
	delay := time.Duration(0)
	m.stateMu.Lock()
	ws := m.state.Works[job.Key]
	if ws == nil {
		ws = newWorkState(job.Key)
		m.state.Works[job.Key] = ws
	}
	ws.LastError = err.Error()
	ws.RetryCount++
	delay = backoffDuration(ws.RetryCount)
	ws.NextRetryAt = time.Now().Add(delay).Format(time.RFC3339)
	if w != nil {
		m.refreshWorkStateLocked(*w, ws)
	} else {
		ws.UpdatedAt = nowStr()
	}
	_ = saveState(m.statePath(), m.state)
	m.stateMu.Unlock()

	m.log.Warnf("刮削失败：%s：%v（%s 后重试）", job.Key, err, delay.Round(time.Minute))
	m.setProgress(func(p *Progress) {
		p.ScrapedFailed++
		p.LastMessage = "刮削失败：" + job.Key
		p.LastMessageAt = nowStr()
	})
}

// EnqueueRescrape 手动重新刮削指定作品（overwrite 为空时按设置与是否增量决定）。
func (m *Manager) EnqueueRescrape(key string, overwrite *bool) error {
	key = strings.TrimSpace(key)
	if key == "" {
		return fmt.Errorf("缺少作品标识")
	}
	m.stateMu.Lock()
	_, ok := m.state.Works[key]
	m.stateMu.Unlock()
	if !ok {
		return fmt.Errorf("作品不存在：%s", key)
	}
	m.enqueue(Job{Key: key, Reason: "manual", Force: true, Overwrite: overwrite})
	return nil
}

// EnqueueRematch 手动指定 TMDB ID 与类型重新匹配（强制覆盖旧元数据）。
func (m *Manager) EnqueueRematch(key, tmdbID, mediaType string) error {
	key = strings.TrimSpace(key)
	tmdbID = strings.TrimSpace(tmdbID)
	mediaType = strings.ToLower(strings.TrimSpace(mediaType))
	if key == "" || tmdbID == "" {
		return fmt.Errorf("参数不完整：需要 key 与 tmdb_id")
	}
	for _, r := range tmdbID {
		if r < '0' || r > '9' {
			return fmt.Errorf("TMDB ID 必须是纯数字")
		}
	}
	if mediaType != MediaTypeMovie && mediaType != MediaTypeTV {
		return fmt.Errorf("media_type 必须是 movie 或 tv")
	}
	m.stateMu.Lock()
	ws := m.state.Works[key]
	if ws == nil {
		m.stateMu.Unlock()
		return fmt.Errorf("作品不存在：%s", key)
	}
	ws.ManualDone = false
	ws.NextRetryAt = ""
	ws.RetryCount = 0
	_ = saveState(m.statePath(), m.state)
	m.stateMu.Unlock()
	m.enqueue(Job{
		Key: key, Reason: "rematch", Force: true,
		Rematch: &RematchSpec{TMDBID: tmdbID, MediaType: mediaType},
	})
	return nil
}

// SetManualDone 设置/取消「不再自动刮削」。
func (m *Manager) SetManualDone(key string, done bool) error {
	key = strings.TrimSpace(key)
	m.opMu.Lock()
	defer m.opMu.Unlock()
	m.stateMu.Lock()
	defer m.stateMu.Unlock()
	ws := m.state.Works[key]
	if ws == nil {
		return fmt.Errorf("作品不存在：%s", key)
	}
	ws.ManualDone = done
	ws.NextRetryAt = ""
	ws.RetryCount = 0
	if done {
		ws.LastError = ""
	}
	ws.Status = deriveStatus(ws)
	ws.UpdatedAt = nowStr()
	if err := saveState(m.statePath(), m.state); err != nil {
		return err
	}
	if done {
		m.log.Infof("已设为不再自动刮削：%s", key)
	} else {
		m.log.Infof("已恢复自动刮削：%s", key)
		m.TriggerScan("manual-resume")
	}
	return nil
}

// SetFinished 设置/取消「完结」：完结后的剧集不再自动刮削新集，手动重新刮削可恢复。
func (m *Manager) SetFinished(key string, finished bool) error {
	key = strings.TrimSpace(key)
	m.opMu.Lock()
	defer m.opMu.Unlock()
	m.stateMu.Lock()
	defer m.stateMu.Unlock()
	ws := m.state.Works[key]
	if ws == nil {
		return fmt.Errorf("作品不存在：%s", key)
	}
	if ws.MediaType != MediaTypeTV {
		return fmt.Errorf("只有剧集可以设为完结")
	}
	ws.Finished = finished
	ws.NextRetryAt = ""
	ws.RetryCount = 0
	if finished {
		ws.LastError = ""
	}
	ws.Status = deriveStatus(ws)
	ws.UpdatedAt = nowStr()
	if err := saveState(m.statePath(), m.state); err != nil {
		return err
	}
	if finished {
		m.log.Infof("已设为完结：%s", key)
	} else {
		m.log.Infof("已取消完结：%s", key)
		m.TriggerScan("manual-unfinish")
	}
	return nil
}

// ConfirmMatch 确认自动匹配结果：清除存疑状态，保留已写入的元数据。
func (m *Manager) ConfirmMatch(key string) error {
	key = strings.TrimSpace(key)
	m.opMu.Lock()
	defer m.opMu.Unlock()
	m.stateMu.Lock()
	defer m.stateMu.Unlock()
	ws := m.state.Works[key]
	if ws == nil {
		return fmt.Errorf("作品不存在：%s", key)
	}
	ws.Doubt = false
	if ws.Pending != nil && ws.Pending.Status == "doubt" {
		ws.Pending = nil
	}
	ws.LastError = ""
	ws.NextRetryAt = ""
	ws.RetryCount = 0
	ws.Status = deriveStatus(ws)
	ws.UpdatedAt = nowStr()
	if err := saveState(m.statePath(), m.state); err != nil {
		return err
	}
	m.log.Infof("已确认当前匹配：%s", key)
	return nil
}

// ClearGenerated 清除某作品由刮削产生的元数据文件，并停止自动刮削（设为手动完成）。
func (m *Manager) ClearGenerated(key string) error {
	key = strings.TrimSpace(key)
	m.opMu.Lock()
	defer m.opMu.Unlock()
	cfg := m.st.Get()

	works, _ := m.scanWorks(cfg, false)
	var w *Work
	for i := range works {
		if works[i].Key == key {
			wi := works[i]
			w = &wi
			break
		}
	}

	m.stateMu.Lock()
	defer m.stateMu.Unlock()
	ws := m.state.Works[key]
	if ws == nil {
		return fmt.Errorf("作品不存在：%s", key)
	}
	deleted := 0
	if w != nil {
		deleted = m.clearWorkMetadataLocked(*w, ws, cfg.DryRun)
	} else {
		for rel := range ws.Generated {
			if m.moveToTrashLocked(rel, cfg.DryRun) {
				deleted++
			}
		}
	}
	ws.Generated = map[string]GenFile{}
	ws.ManualDone = true
	ws.TMDBID = ""
	ws.Doubt = false
	ws.Pending = nil
	ws.EpTMDB = 0
	ws.Overview = ""
	ws.Rating = 0
	ws.Ended = false
	ws.NoBackdrop, ws.NoLogo, ws.NoActors = false, false, false
	ws.LastError = ""
	ws.NextRetryAt = ""
	ws.RetryCount = 0
	ws.LastScrapeAt = ""
	if w != nil {
		m.refreshWorkStateLocked(*w, ws)
		// 刷新会把仍存在的 NFO 里的 tmdbid 读回来；手动清除后不应保留
		ws.ManualDone = true
		ws.Status = StatusManual
	} else {
		ws.Status = StatusManual
		ws.UpdatedAt = nowStr()
	}
	if err := saveState(m.statePath(), m.state); err != nil {
		return err
	}
	m.log.Infof("已清除刮削文件：%s（%d 个文件移入回收站），已停止自动刮削", key, deleted)
	return nil
}

// OnSettingsUpdated 设置变更后：清除失败退避、重新对账（让新设置立即生效）。
func (m *Manager) OnSettingsUpdated() {
	m.opMu.Lock()
	m.stateMu.Lock()
	for _, ws := range m.state.Works {
		ws.NextRetryAt = ""
		ws.RetryCount = 0
	}
	_ = saveState(m.statePath(), m.state)
	m.stateMu.Unlock()
	m.opMu.Unlock()
	m.TriggerScan("settings")
}

// deriveStatus 仅依据状态字段推导展示状态（不访问磁盘）。
func deriveStatus(ws *WorkState) string {
	if ws == nil {
		return StatusMiss
	}
	switch {
	case ws.ManualDone:
		return StatusManual
	case !ws.HasNFO || !ws.HasPoster:
		return StatusMiss
	case ws.Doubt || (ws.Pending != nil && ws.Pending.Status == "doubt"):
		return StatusDoubt
	case ws.Pending != nil && ws.Pending.Status == "updating":
		return StatusUpdating
	case ws.Pending != nil && ws.Pending.Status == "incomplete":
		return StatusIncomplete
	default:
		return StatusOK
	}
}
