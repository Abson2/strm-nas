package scraper

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"strm-nas/internal/settings"
)

const (
	scanCacheVersion        = 1
	scanCacheFileName       = "scan-cache.json"
	scanFullRefreshInterval = 10 * time.Minute
)

// scanEntry 扫描到的一个 .strm 文件（绝对路径 + 相对库根的斜杠路径）。
type scanEntry struct {
	abs string
	rel string
}

// dirCacheEntry 单个目录的扫描缓存：目录 mtime + 直属子目录名 + 直属 .strm 文件名。
// 目录 mtime 未变化时，无需重新 readdir，直接复用这些名字。
type dirCacheEntry struct {
	Mtime int64    `json:"mtime"`
	Dirs  []string `json:"dirs,omitempty"`
	Strm  []string `json:"strm,omitempty"`
}

// scanCache 持久化在数据目录的扫描缓存。
type scanCache struct {
	Version   int                      `json:"version"`
	Root      string                   `json:"root"`
	Excludes  string                   `json:"excludes,omitempty"`
	UpdatedAt string                   `json:"updated_at,omitempty"` // 上次完整读取目录的时间
	Dirs      map[string]dirCacheEntry `json:"dirs"`
}

// scanStats 一次扫描的缓存命中情况（用于日志与测试）。
type scanStats struct {
	Dirs   int // 访问目录总数
	Cached int // 命中缓存（未重新 readdir）的目录数
	Read   int // 重新 readdir 的目录数
}

func newScanCache(root, excludesSig string) *scanCache {
	return &scanCache{
		Version:  scanCacheVersion,
		Root:     root,
		Excludes: excludesSig,
		Dirs:     map[string]dirCacheEntry{},
	}
}

func loadScanCache(path, root string) *scanCache {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var c scanCache
	if json.Unmarshal(data, &c) != nil {
		return nil
	}
	if c.Version != scanCacheVersion || c.Root != root || c.Dirs == nil {
		return nil
	}
	return &c
}

func saveScanCache(path string, c *scanCache) error {
	data, err := json.MarshalIndent(c, "", " ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return writeFileAtomic(path, data)
}

func excludesSignature(excludes []string) string {
	if len(excludes) == 0 {
		return ""
	}
	cp := append([]string(nil), excludes...)
	sort.Strings(cp)
	return strings.Join(cp, "\n")
}

// scanWorks 带目录缓存的作品扫描（调用方不能并发调用同一 Manager 的写操作，缓存另有 cacheMu 保护）。
// full=true 时强制重新读取所有目录（用于启动、手动重建索引、设置变更与周期性兜底）。
func (m *Manager) scanWorks(cfg settings.Settings, full bool) ([]Work, error) {
	excludes := m.excludeDirsForScan(cfg)
	sig := excludesSignature(normalizeExcludeDirs(excludes))

	m.cacheMu.Lock()
	defer m.cacheMu.Unlock()

	c := m.scanCache
	if c == nil || c.Root != m.root || c.Version != scanCacheVersion || c.Excludes != sig {
		c = newScanCache(m.root, sig)
		full = true
	}
	if !full {
		// 周期性强制完整校验，兜底个别文件系统目录 mtime 精度/同步延迟问题
		if c.UpdatedAt == "" {
			full = true
		} else if t, err := time.Parse(time.RFC3339, c.UpdatedAt); err != nil || time.Since(t) >= scanFullRefreshInterval {
			full = true
		}
	}
	if full {
		c.UpdatedAt = time.Now().Format(time.RFC3339)
	}

	works, nextDirs, stats, err := scanWorksWithCache(m.root, excludes, c.Dirs, full)
	if err != nil {
		return nil, err
	}
	changed := full || stats.Read > 0 || stats.Dirs == 0 || len(nextDirs) != len(c.Dirs)
	c.Dirs = nextDirs
	m.scanCache = c
	if changed {
		if err := saveScanCache(filepath.Join(m.dataDir, scanCacheFileName), c); err != nil {
			m.log.Debugf("保存扫描缓存失败（不影响刮削）：%v", err)
		}
	}
	m.log.Debugf("扫描完成：%d 个目录（缓存命中 %d，重新读取 %d）", stats.Dirs, stats.Cached, stats.Read)
	return works, nil
}

// scanWorksWithCache 遍历目录树并复用未变化目录的缓存。
// 与 filepath.WalkDir 行为一致：跳过排除目录；单个子目录不可读时跳过，不中断整体扫描。
func scanWorksWithCache(root string, excludes []string, prev map[string]dirCacheEntry, force bool) ([]Work, map[string]dirCacheEntry, scanStats, error) {
	var stats scanStats
	next := make(map[string]dirCacheEntry, len(prev))
	var found []scanEntry

	var walk func(relDir string) error
	walk = func(relDir string) error {
		abs := root
		if relDir != "" {
			abs = filepath.Join(root, filepath.FromSlash(relDir))
		}
		info, err := os.Lstat(abs)
		if err != nil {
			if relDir == "" {
				return err
			}
			return nil
		}
		if !info.IsDir() {
			return nil
		}
		stats.Dirs++
		key := relDir
		if key == "" {
			key = "."
		}
		mtime := info.ModTime().UnixNano()
		entry, ok := prev[key]
		if !force && ok && entry.Mtime == mtime {
			stats.Cached++
		} else {
			stats.Read++
			ents, rerr := os.ReadDir(abs)
			if rerr != nil {
				if relDir == "" {
					return rerr
				}
				// 子目录不可读：跳过（不写入缓存，避免下次误用旧内容）
				return nil
			}
			ne := dirCacheEntry{Mtime: mtime}
			for _, de := range ents {
				name := de.Name()
				childRel := name
				if relDir != "" {
					childRel = relDir + "/" + name
				}
				if de.IsDir() {
					if isExcludedRel(childRel, excludes) {
						continue
					}
					ne.Dirs = append(ne.Dirs, name)
				} else if strings.EqualFold(filepath.Ext(name), ".strm") {
					if isExcludedRel(childRel, excludes) {
						continue
					}
					ne.Strm = append(ne.Strm, name)
				}
			}
			entry = ne
		}
		next[key] = entry

		for _, name := range entry.Strm {
			childRel := name
			if relDir != "" {
				childRel = relDir + "/" + name
			}
			if isExcludedRel(childRel, excludes) {
				continue
			}
			found = append(found, scanEntry{abs: filepath.Join(abs, name), rel: childRel})
		}
		for _, name := range entry.Dirs {
			childRel := name
			if relDir != "" {
				childRel = relDir + "/" + name
			}
			if isExcludedRel(childRel, excludes) {
				continue
			}
			if err := walk(childRel); err != nil {
				return err
			}
		}
		return nil
	}
	if err := walk(""); err != nil {
		return nil, nil, stats, err
	}
	return buildWorksFromEntries(root, found), next, stats, nil
}
