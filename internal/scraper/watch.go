package scraper

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/fsnotify/fsnotify"
)

// watchLoop 使用 fsnotify 监听媒体目录变更，防抖后触发对账。
// 网络挂载等 inotify 不可靠的场景由 scannerLoop 的定时轮询兜底。
func (m *Manager) watchLoop(ctx context.Context) {
	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		m.log.Warnf("无法初始化文件监听（将仅依赖轮询）：%v", err)
		<-ctx.Done()
		return
	}
	defer watcher.Close()

	if err := addWatchRecursive(watcher, m.root, normalizeExcludeDirs(m.excludeDirsForScan(m.st.Get()))); err != nil {
		m.log.Warnf("添加监听目录失败：%v", err)
	}
	if m.st.Get().Watch {
		m.log.Infof("已启用文件监听：%s", m.root)
	} else {
		m.log.Infof("文件监听已挂起（设置中未启用 WATCH，仅按每 %ds 轮询对账）：%s", m.st.Get().PollIntervalSec, m.root)
	}

	var timer *time.Timer
	var timerC <-chan time.Time
	resetTimer := func() {
		cfg := m.st.Get()
		d := time.Duration(cfg.DebounceMS) * time.Millisecond
		if d < 100*time.Millisecond {
			d = 100 * time.Millisecond
		}
		if timer == nil {
			timer = time.NewTimer(d)
			timerC = timer.C
			return
		}
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
		timer.Reset(d)
		timerC = timer.C
	}

	for {
		select {
		case <-ctx.Done():
			if timer != nil {
				timer.Stop()
			}
			return
		case ev, ok := <-watcher.Events:
			if !ok {
				return
			}
			cfg := m.st.Get()
			rel, rerr := filepath.Rel(m.root, ev.Name)
			if rerr != nil {
				continue
			}
			relSlash := filepath.ToSlash(rel)
			if isExcludedRel(relSlash, normalizeExcludeDirs(m.excludeDirsForScan(cfg))) {
				continue
			}
			if ev.Has(fsnotify.Create) {
				if info, serr := os.Stat(ev.Name); serr == nil && info.IsDir() {
					// 即使当前关闭了监听也要把新目录纳入监视，保证之后在设置里重新启用时不留盲区
					_ = addWatchRecursive(watcher, ev.Name, normalizeExcludeDirs(m.excludeDirsForScan(cfg)))
					if cfg.Watch {
						resetTimer()
					}
					continue
				}
			}
			if !cfg.Watch {
				continue
			}
			if relevantEvent(ev) {
				resetTimer()
			}
		case err, ok := <-watcher.Errors:
			if !ok {
				return
			}
			m.log.Debugf("文件监听错误：%v", err)
		case <-timerC:
			timerC = nil
			m.TriggerScan("watch")
		}
	}
}

func addWatchRecursive(watcher *fsnotify.Watcher, root string, excludes []string) error {
	return filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if path == root {
				return err
			}
			return nil
		}
		if !d.IsDir() {
			return nil
		}
		if path != root {
			rel, rerr := filepath.Rel(root, path)
			if rerr == nil && isExcludedRel(filepath.ToSlash(rel), excludes) {
				return fs.SkipDir
			}
		}
		if aerr := watcher.Add(path); aerr != nil {
			// 单个子目录监听失败不阻断其它目录
			return nil
		}
		return nil
	})
}

// relevantEvent 只关注 .strm 与目录/未知文件的结构性变化，忽略刮削元数据自身写入事件。
func relevantEvent(ev fsnotify.Event) bool {
	if ev.Name == "" {
		return false
	}
	base := strings.ToLower(filepath.Base(ev.Name))
	ext := filepath.Ext(base)
	if ext == ".strm" {
		return ev.Op&(fsnotify.Create|fsnotify.Remove|fsnotify.Rename|fsnotify.Write) != 0
	}
	switch ext {
	case ".nfo", ".jpg", ".jpeg", ".png", ".webp", ".srt", ".ass", ".ssa", ".sub", ".idx", ".tmp", ".part":
		return false
	}
	return ev.Op&(fsnotify.Create|fsnotify.Remove|fsnotify.Rename) != 0
}
