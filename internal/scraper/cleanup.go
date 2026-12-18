package scraper

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"strm-nas/internal/settings"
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

// trashRoot 返回回收站根目录：优先 trash_dir 设置（相对路径按数据目录解析），
// 留空用 <DATA_DIR>/trash；若设置指向库根或其祖先目录则回退默认位置，避免把整库移走。
func (m *Manager) trashRoot(cfg settings.Settings) string {
	fallback := filepath.Join(m.dataDir, "trash")
	dir := strings.TrimSpace(cfg.TrashDir)
	if dir == "" {
		return fallback
	}
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(m.dataDir, dir)
	}
	dir = filepath.Clean(dir)
	if samePath(dir, m.root) || isInside(dir, m.root) {
		return fallback
	}
	return dir
}

// excludeDirsForScan 返回扫描/清理需要排除的目录（设置里的排除目录 + 位于库内的回收站目录）。
func (m *Manager) excludeDirsForScan(cfg settings.Settings) []string {
	out := append([]string(nil), cfg.ExcludeDirs...)
	trash := m.trashRoot(cfg)
	if isInside(m.root, trash) && !samePath(trash, m.root) {
		if rel, err := filepath.Rel(m.root, trash); err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			out = append(out, filepath.ToSlash(rel))
		}
	}
	return out
}

// uniqueTrashDest 目标已存在时在文件名后追加时间戳，避免覆盖回收站里原有的文件。
func uniqueTrashDest(dst string) string {
	if !fileExists(dst) {
		return dst
	}
	ext := filepath.Ext(dst)
	base := strings.TrimSuffix(dst, ext)
	ts := time.Now().Format("20060102-150405")
	cand := base + "." + ts + ext
	for i := 1; fileExists(cand); i++ {
		cand = fmt.Sprintf("%s.%s-%d%s", base, ts, i, ext)
	}
	return cand
}

// moveFileToTrash 把 src 移动到 dst：同一文件系统直接 rename，跨文件系统（媒体目录与数据目录常为不同挂载）则复制后删除源文件。
func moveFileToTrash(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	if err := os.Rename(src, dst); err == nil {
		return nil
	} else if os.IsNotExist(err) {
		return err
	}
	return copyFileExclusive(src, dst)
}

// copyFileExclusive 跨文件系统移动的回退路径：复制内容与权限到新文件（不覆盖已存在目标），再删除源文件。
func copyFileExclusive(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_EXCL, info.Mode().Perm())
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		_ = os.Remove(dst)
		return err
	}
	if err := out.Sync(); err != nil {
		_ = out.Close()
		_ = os.Remove(dst)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(dst)
		return err
	}
	if err := os.Remove(src); err != nil {
		return fmt.Errorf("已复制到回收站但删除源文件失败：%w", err)
	}
	return nil
}

// moveToTrashLocked 把库根内的刮削产物移入回收站（保留相对路径），绝不直接删除。
// 返回是否真的移动了（dry-run 下按会移动计数）。
func (m *Manager) moveToTrashLocked(rel string, dryRun bool) bool {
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
	trash := m.trashRoot(m.st.Get())
	if samePath(trash, m.root) || isInside(trash, abs) {
		m.log.Warnf("回收站目录配置无效（%s），已跳过清理 %s", trash, rel)
		return false
	}
	dst := uniqueTrashDest(filepath.Join(trash, filepath.FromSlash(rel)))
	if dryRun {
		m.log.Infof("[dry-run] 将移入回收站 %s", rel)
		return true
	}
	if err := moveFileToTrash(abs, dst); err != nil {
		m.log.Warnf("移入回收站失败 %s：%v（原文件已保留）", rel, err)
		return false
	}
	m.log.Infof("已移入回收站 %s", rel)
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
			if m.moveToTrashLocked(rel, dryRun) {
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
			if m.moveToTrashLocked(rel, dryRun) {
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
		if m.moveToTrashLocked(rel, dryRun) {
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
		if m.moveToTrashLocked(rel, dryRun) {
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
		if m.moveToTrashLocked(rel, dryRun) {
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
		if m.moveToTrashLocked(rel, dryRun) {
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
		if m.moveToTrashLocked(relUnder(m.root, path), dryRun) {
			deleted++
		}
		return nil
	})
	return deleted
}
