package scraper

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// 刮削元数据图片文件名关键词（海报/背景/缩略图/季图等）。
var metadataImageKeywordRe = regexp.MustCompile(`(?i)(poster|backdrop|fanart|folder|thumb|cover|season|banner|logo|landscape|keyart|clearart|background)`)

// isScrapedMetadataFile 判断文件是否为刮削元数据（.nfo 或常见海报图）；.strm 与字幕不算。
func isScrapedMetadataFile(name string) bool {
	ext := strings.ToLower(filepath.Ext(name))
	if ext == ".nfo" {
		return true
	}
	if ext != ".jpg" && ext != ".jpeg" && ext != ".png" && ext != ".webp" {
		return false
	}
	return metadataImageKeywordRe.MatchString(name)
}

// stemMetadataPaths 与某个 .strm 主名绑定的元数据文件路径。
func stemMetadataPaths(stemAbs string) []string {
	return []string{
		stemAbs + ".nfo",
		stemAbs + ".jpg",
		stemAbs + ".png",
		stemAbs + "-poster.jpg",
		stemAbs + "-poster.png",
		stemAbs + "-fanart.jpg",
		stemAbs + "-fanart.png",
		stemAbs + "-clearlogo.png",
		stemAbs + "-thumb.jpg",
		stemAbs + "-thumb.png",
	}
}

// deleteFileLocked 安全删除库根内的普通文件。返回是否真的执行了删除（dry-run 下按会删除计数）。
func (m *Manager) deleteFileLocked(rel string, dryRun bool) bool {
	rel = strings.TrimPrefix(filepath.ToSlash(strings.TrimSpace(rel)), "/")
	if rel == "" || rel == "." || rel == ".." || strings.HasPrefix(rel, "../") || strings.Contains(rel, "/../") {
		return false
	}
	abs := filepath.Join(m.root, filepath.FromSlash(rel))
	if !isInside(m.root, abs) || samePath(abs, m.root) {
		return false
	}
	st, err := os.Stat(abs)
	if err != nil || !st.Mode().IsRegular() {
		return false
	}
	if dryRun {
		m.log.Infof("[dry-run] 将删除 %s", rel)
		return true
	}
	if err := os.Remove(abs); err != nil {
		if !os.IsNotExist(err) {
			m.log.Warnf("删除文件失败 %s：%v", rel, err)
		}
		return false
	}
	m.log.Infof("已同步删除 %s", rel)
	return true
}

// cleanupRemovedStrmLocked 某个作品的 .strm 被删除时，同步清理其刮削产物。
func (m *Manager) cleanupRemovedStrmLocked(ws *WorkState, removedRel []string, dryRun bool) int {
	if len(removedRel) == 0 {
		return 0
	}
	removedSet := make(map[string]bool, len(removedRel))
	for _, r := range removedRel {
		removedSet[r] = true
	}
	deleted := 0
	// 1) 清单中关联到被删 .strm 的生成文件
	for rel, gf := range ws.Generated {
		if gf.Source != "" && removedSet[gf.Source] {
			if m.deleteFileLocked(rel, dryRun) {
				deleted++
			}
			delete(ws.Generated, rel)
		}
	}
	// 2) 按标准命名清理（兼容接管前已存在的刮削结果）
	for _, r := range removedRel {
		stemAbs := strings.TrimSuffix(filepath.Join(m.root, filepath.FromSlash(r)), filepath.Ext(r))
		for _, p := range stemMetadataPaths(stemAbs) {
			rel := relUnder(m.root, p)
			if _, tracked := ws.Generated[rel]; tracked {
				delete(ws.Generated, rel)
				continue
			}
			if m.deleteFileLocked(rel, dryRun) {
				deleted++
			}
		}
	}
	return deleted
}

// cleanupSeasonEntriesLocked 清理本地已不存在的季对应的季级生成文件（季海报/季 NFO）。
func (m *Manager) cleanupSeasonEntriesLocked(ws *WorkState, w Work, dryRun bool) int {
	present := map[int]bool{}
	for _, sd := range LocalSeasonDirs(w.Dir) {
		present[sd.Number] = true
	}
	for _, e := range w.Entries {
		if sn, _ := ParseStrmSeasonEpisode(e); sn != nil {
			present[*sn] = true
		}
	}
	deleted := 0
	for rel, gf := range ws.Generated {
		if !strings.HasPrefix(gf.Source, "season:") {
			continue
		}
		n, err := strconv.Atoi(strings.TrimPrefix(gf.Source, "season:"))
		if err != nil || present[n] {
			continue
		}
		if m.deleteFileLocked(rel, dryRun) {
			deleted++
		}
		delete(ws.Generated, rel)
	}
	return deleted
}

// cleanupRemovedWorkLocked 作品从磁盘消失（所有 .strm 被删/目录被删）时清理其刮削产物。
func (m *Manager) cleanupRemovedWorkLocked(ws *WorkState, dryRun bool) int {
	deleted := 0
	for rel := range ws.Generated {
		if m.deleteFileLocked(rel, dryRun) {
			deleted++
		}
		delete(ws.Generated, rel)
	}
	key := ws.Key
	if strings.EqualFold(filepath.Ext(key), ".strm") {
		// 扁平作品：只清与文件主名绑定的元数据，避免误删库根其它作品
		stemAbs := strings.TrimSuffix(filepath.Join(m.root, filepath.FromSlash(key)), filepath.Ext(key))
		deleted += m.deleteStemMetadataLocked(stemAbs, dryRun)
	} else {
		dir := filepath.Join(m.root, filepath.FromSlash(key))
		deleted += m.cleanupDirMetadataLocked(dir, dryRun)
	}
	return deleted
}

// clearWorkMetadataLocked 清除某作品目录/扁平文件下的全部刮削元数据（保留 .strm 与字幕）。用于「清除刮削文件」。
func (m *Manager) clearWorkMetadataLocked(w Work, ws *WorkState, dryRun bool) int {
	deleted := 0
	for rel := range ws.Generated {
		if m.deleteFileLocked(rel, dryRun) {
			deleted++
		}
		delete(ws.Generated, rel)
	}
	if w.FlatFile != "" {
		stemAbs := strings.TrimSuffix(w.FlatFile, filepath.Ext(w.FlatFile))
		deleted += m.deleteStemMetadataLocked(stemAbs, dryRun)
	} else {
		deleted += m.cleanupDirMetadataLocked(w.Dir, dryRun)
	}
	return deleted
}

func (m *Manager) deleteStemMetadataLocked(stemAbs string, dryRun bool) int {
	deleted := 0
	for _, p := range stemMetadataPaths(stemAbs) {
		rel := relUnder(m.root, p)
		if m.deleteFileLocked(rel, dryRun) {
			deleted++
		}
	}
	return deleted
}

// cleanupDirMetadataLocked 清理作品目录（含季/集子目录）内所有刮削元数据文件，不删 .strm 与字幕。
func (m *Manager) cleanupDirMetadataLocked(dir string, dryRun bool) int {
	if samePath(dir, m.root) || !isInside(m.root, dir) || !dirExists(dir) {
		return 0
	}
	deleted := 0
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if !isScrapedMetadataFile(d.Name()) {
			return nil
		}
		if m.deleteFileLocked(relUnder(m.root, path), dryRun) {
			deleted++
		}
		return nil
	})
	return deleted
}
