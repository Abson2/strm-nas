package scraper

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"strm-nas/internal/naming"
)

const (
	MediaTypeMovie = "movie"
	MediaTypeTV    = "tv"
)

// Work 代表一部作品：电影目录、剧集根目录，或直接散落在库根的单个 .strm（扁平作品）。
type Work struct {
	// Key 相对库根的稳定键：目录相对路径（斜杠分隔）或扁平 .strm 的相对路径。
	Key string
	// Dir 根元数据写入目录（扁平时为库根）。
	Dir string
	// RelDir 相对库根的目录（库根下直接文件为空字符串）。
	RelDir string
	// FlatFile 非空表示扁平单文件作品（.strm 绝对路径）。
	FlatFile string
	// Entries 该作品包含的 .strm 绝对路径（已排序）。
	Entries []string
	// EntriesRel 对应相对库根的斜杠路径（已排序）。
	EntriesRel []string
	// DisplayName 用于解析标题的显示名（目录名或扁平文件名去扩展名）。
	DisplayName string
}

// ScanWorks 扫描库根下所有 .strm 并按作品分组（全量遍历，不走缓存）。
// excludeDirs 为相对库根的排除目录。带缓存版本见 (*Manager).scanWorks。
func ScanWorks(root string, excludeDirs []string) ([]Work, error) {
	excludes := normalizeExcludeDirs(excludeDirs)
	var entries []scanEntry
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			// 单个目录不可读时不中断整个扫描
			if path == root {
				return walkErr
			}
			return nil
		}
		rel, rerr := filepath.Rel(root, path)
		if rerr != nil {
			return nil
		}
		relSlash := filepath.ToSlash(rel)
		if d.IsDir() {
			if relSlash == "." {
				return nil
			}
			if isExcludedRel(relSlash, excludes) {
				return fs.SkipDir
			}
			return nil
		}
		if !strings.EqualFold(filepath.Ext(d.Name()), ".strm") {
			return nil
		}
		if isExcludedRel(relSlash, excludes) {
			return nil
		}
		entries = append(entries, scanEntry{abs: path, rel: relSlash})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return buildWorksFromEntries(root, entries), nil
}

// buildWorksFromEntries 将扫描到的 .strm 条目按作品分组（与扫描方式无关的公共逻辑）。
func buildWorksFromEntries(root string, entries []scanEntry) []Work {
	byKey := map[string]*Work{}
	order := make([]string, 0, len(entries))
	for _, e := range entries {
		workDir := resolveWorkDir(root, e.abs)
		var key, relDir, flat string
		if samePath(workDir, root) {
			key = e.rel
			relDir = pathDirSlash(e.rel)
			flat = e.abs
		} else {
			rel, rerr := filepath.Rel(root, workDir)
			if rerr != nil {
				continue
			}
			key = filepath.ToSlash(rel)
			relDir = key
		}
		st, ok := byKey[key]
		if !ok {
			st = &Work{
				Key:      key,
				Dir:      workDir,
				RelDir:   relDir,
				FlatFile: flat,
			}
			if flat != "" {
				st.DisplayName = strings.TrimSuffix(filepath.Base(flat), filepath.Ext(flat))
			} else {
				st.DisplayName = filepath.Base(workDir)
			}
			byKey[key] = st
			order = append(order, key)
		}
		st.Entries = append(st.Entries, e.abs)
		st.EntriesRel = append(st.EntriesRel, e.rel)
	}
	works := make([]Work, 0, len(order))
	for _, key := range order {
		w := byKey[key]
		sortByRel(w)
		works = append(works, *w)
	}
	sort.Slice(works, func(i, j int) bool { return works[i].Key < works[j].Key })
	return works
}

func sortByRel(w *Work) {
	type pair struct{ abs, rel string }
	ps := make([]pair, len(w.Entries))
	for i := range w.Entries {
		ps[i] = pair{w.Entries[i], w.EntriesRel[i]}
	}
	sort.Slice(ps, func(i, j int) bool { return ps[i].rel < ps[j].rel })
	for i := range ps {
		w.Entries[i] = ps[i].abs
		w.EntriesRel[i] = ps[i].rel
	}
}

func pathDirSlash(rel string) string {
	dir := filepath.ToSlash(filepath.Dir(filepath.FromSlash(rel)))
	if dir == "." {
		return ""
	}
	return dir
}

// normalizeExcludeDirs 规范化排除目录列表。
func normalizeExcludeDirs(in []string) []string {
	out := make([]string, 0, len(in))
	seen := map[string]bool{}
	for _, d := range in {
		d = strings.Trim(strings.TrimSpace(strings.ReplaceAll(d, "\\", "/")), "/")
		d = strings.TrimPrefix(d, "./")
		if d == "" || d == "." || d == ".." || strings.HasPrefix(d, "../") || seen[d] {
			continue
		}
		seen[d] = true
		out = append(out, d)
	}
	return out
}

func isExcludedRel(rel string, excludes []string) bool {
	for _, ex := range excludes {
		if rel == ex || strings.HasPrefix(rel, ex+"/") {
			return true
		}
	}
	return false
}

// resolveWorkDir 从 .strm 所在目录向上跳过 Season / 特别篇等结构性目录，落到作品根目录。
func resolveWorkDir(libraryRoot, strmAbs string) string {
	dir := filepath.Dir(strmAbs)
	for {
		if !isInside(libraryRoot, dir) && !samePath(dir, libraryRoot) {
			return filepath.Dir(strmAbs)
		}
		if samePath(dir, libraryRoot) {
			return libraryRoot
		}
		if isStructuralSubdir(dir) {
			parent := filepath.Dir(dir)
			if parent == dir || (!isInside(libraryRoot, parent) && !samePath(parent, libraryRoot)) {
				return dir
			}
			dir = parent
			continue
		}
		return dir
	}
}

// isStructuralSubdir 判断目录是否属于作品内部的结构性目录（季目录/特别篇目录）。
func isStructuralSubdir(dir string) bool {
	name := filepath.Base(dir)
	if _, ok := naming.SeasonDirNumber(name); ok {
		return true
	}
	if naming.IsSpecialDirName(name) {
		// 名字带 TMDB ID 的独立电影目录不视为结构目录
		if naming.FindTMDBID(name) != "" {
			return false
		}
		return true
	}
	return false
}

// InferMediaType 根据目录结构与文件名推断作品是电影还是剧集。
func InferMediaType(w Work) string {
	// 1) 存在季目录 → 剧集
	if w.FlatFile == "" {
		if entries, err := os.ReadDir(w.Dir); err == nil {
			for _, d := range entries {
				if !d.IsDir() {
					continue
				}
				if _, ok := naming.SeasonDirNumber(d.Name()); ok {
					return MediaTypeTV
				}
				if naming.IsSpecialDirName(d.Name()) && naming.FindTMDBID(d.Name()) == "" {
					return MediaTypeTV
				}
			}
		}
	}
	// 2) 文件位于季目录/结构子目录下 → 剧集
	for _, e := range w.Entries {
		parentDir := filepath.Dir(e)
		if !samePath(parentDir, w.Dir) && isStructuralSubdir(parentDir) {
			return MediaTypeTV
		}
	}
	// 3) 文件名带显式 SxxExx → 剧集
	seCount := 0
	for _, e := range w.Entries {
		stem := strings.TrimSuffix(filepath.Base(e), filepath.Ext(e))
		if naming.HasExplicitSeasonEpisode(stem) {
			return MediaTypeTV
		}
		p := naming.ParseFileName(stem)
		if p.Season != nil && p.Episode != nil {
			seCount++
		}
	}
	if seCount >= 2 {
		return MediaTypeTV
	}
	// 4) 典型电影目录「片名 (年份)」→ 电影，避免单个分集/音轨标记误判
	if naming.LooksLikeMovieFolderName(w.DisplayName) {
		return MediaTypeMovie
	}
	if seCount >= 1 {
		return MediaTypeTV
	}
	return MediaTypeMovie
}

// ResolveMediaType 在推断基础上优先参考已存在的 NFO 类型。
func ResolveMediaType(w Work) string {
	if w.FlatFile == "" && nfoLooksStandard(filepath.Join(w.Dir, "tvshow.nfo")) {
		return MediaTypeTV
	}
	for _, p := range movieNFOCandidates(w) {
		if nfoRootType(p) == "movie" {
			return MediaTypeMovie
		}
	}
	return InferMediaType(w)
}

// PrimaryStem 返回主 .strm 的绝对路径去扩展名（用于电影 NFO/平铺元数据命名）。
func PrimaryStem(w Work) string {
	if w.FlatFile != "" {
		return strings.TrimSuffix(w.FlatFile, filepath.Ext(w.FlatFile))
	}
	if len(w.Entries) == 0 {
		return ""
	}
	return strings.TrimSuffix(w.Entries[0], filepath.Ext(w.Entries[0]))
}

// MetaPaths 返回作品根 NFO 与海报的写入路径（与 LitePan 兼容的命名约定）。
func MetaPaths(w Work, mediaType string) (nfoPath, posterPath string) {
	if mediaType == MediaTypeTV && w.FlatFile == "" {
		return filepath.Join(w.Dir, "tvshow.nfo"), filepath.Join(w.Dir, "poster.jpg")
	}
	stem := PrimaryStem(w)
	if stem == "" {
		return filepath.Join(w.Dir, "movie.nfo"), filepath.Join(w.Dir, "poster.jpg")
	}
	nfoPath = stem + ".nfo"
	if w.FlatFile != "" {
		return nfoPath, stem + "-poster.jpg"
	}
	return nfoPath, filepath.Join(w.Dir, "poster.jpg")
}

// movieNFOCandidates 返回电影根 NFO 的所有兼容候选路径。
func movieNFOCandidates(w Work) []string {
	if w.FlatFile != "" {
		return []string{PrimaryStem(w) + ".nfo"}
	}
	out := make([]string, 0, len(w.Entries)+1)
	for _, e := range w.Entries {
		out = append(out, strings.TrimSuffix(e, filepath.Ext(e))+".nfo")
	}
	if len(out) == 0 {
		out = append(out, filepath.Join(w.Dir, "movie.nfo"))
	}
	out = append(out, filepath.Join(w.Dir, "movie.nfo"))
	return out
}

// NFOCandidates 返回根 NFO 的所有兼容候选路径。
func NFOCandidates(w Work, mediaType string) []string {
	if mediaType == MediaTypeTV && w.FlatFile == "" {
		return []string{filepath.Join(w.Dir, "tvshow.nfo")}
	}
	return movieNFOCandidates(w)
}

// PosterCandidates 返回海报的所有兼容候选路径（按优先级）。
func PosterCandidates(w Work, mediaType string) []string {
	_ = mediaType
	if w.FlatFile != "" {
		stem := PrimaryStem(w)
		return []string{stem + "-poster.jpg", stem + ".jpg"}
	}
	out := []string{
		filepath.Join(w.Dir, "poster.jpg"),
		filepath.Join(w.Dir, "folder.jpg"),
		filepath.Join(w.Dir, "cover.jpg"),
	}
	for _, e := range w.Entries {
		stem := strings.TrimSuffix(e, filepath.Ext(e))
		out = append(out, stem+"-poster.jpg", stem+".jpg")
	}
	// 电影目录里唯一 strm 的 -poster 命名也常见
	return out
}

// FanartPath 返回背景图写入路径。
func FanartPath(w Work) string {
	if w.FlatFile != "" {
		return PrimaryStem(w) + "-fanart.jpg"
	}
	return filepath.Join(w.Dir, "fanart.jpg")
}

// FanartCandidates 返回背景图候选路径。
func FanartCandidates(w Work) []string {
	if w.FlatFile != "" {
		stem := PrimaryStem(w)
		return []string{stem + "-fanart.jpg", stem + "-fanart.png"}
	}
	names := []string{"fanart.jpg", "fanart.png", "backdrop.jpg", "backdrop.png", "background.jpg", "background.png"}
	out := make([]string, len(names))
	for i, n := range names {
		out[i] = filepath.Join(w.Dir, n)
	}
	return out
}

// ClearLogoPath 返回 Logo 写入路径。
func ClearLogoPath(w Work) string {
	if w.FlatFile != "" {
		return PrimaryStem(w) + "-clearlogo.png"
	}
	return filepath.Join(w.Dir, "clearlogo.png")
}

// SeasonShowPosterPath 返回剧集根目录下的季海报路径。
func SeasonShowPosterPath(showDir string, season int) string {
	if season <= 0 {
		return filepath.Join(showDir, "season-specials-poster.jpg")
	}
	return filepath.Join(showDir, fmt.Sprintf("season%02d-poster.jpg", season))
}

// ParseStrmSeasonEpisode 从 .strm 文件名（及父级季目录）解析季号与集号。
func ParseStrmSeasonEpisode(strmPath string) (season, episode *int) {
	stem := strings.TrimSuffix(filepath.Base(strmPath), filepath.Ext(strmPath))
	p := naming.ParseFileName(stem)
	season, episode = p.Season, p.Episode
	if season == nil {
		if n, ok := naming.SeasonDirNumber(filepath.Base(filepath.Dir(strmPath))); ok {
			season = &n
		}
	}
	return season, episode
}

// IsSpecialsEpisodePath 该 strm 是否位于特别篇目录下。
func IsSpecialsEpisodePath(strmPath string) bool {
	return naming.IsSpecialDirName(filepath.Base(filepath.Dir(strmPath)))
}

// SeasonDirConflictsFilename 父目录季号与文件名季号是否冲突。
func SeasonDirConflictsFilename(strmPath string, fileSeason int) bool {
	parent := filepath.Base(filepath.Dir(strmPath))
	dirSn, ok := naming.SeasonDirNumber(parent)
	return ok && dirSn != fileSeason
}

// CountTVProgress 统计剧集正片本地集数与已写入 NFO 的集数（不计特别篇）。
func CountTVProgress(w Work) (total, scraped int) {
	if w.FlatFile != "" {
		return 0, 0
	}
	for _, e := range w.Entries {
		sn, en := ParseStrmSeasonEpisode(e)
		if sn == nil || en == nil {
			continue
		}
		if *sn <= 0 || IsSpecialsEpisodePath(e) {
			continue
		}
		if SeasonDirConflictsFilename(e, *sn) {
			continue
		}
		total++
		stem := strings.TrimSuffix(e, filepath.Ext(e))
		if fileExists(stem + ".nfo") {
			scraped++
		}
	}
	return total, scraped
}

// LocalSeasonDirs 返回作品目录下所有季目录。
func LocalSeasonDirs(showDir string) []struct {
	Number int
	Path   string
} {
	entries, err := os.ReadDir(showDir)
	if err != nil {
		return nil
	}
	var out []struct {
		Number int
		Path   string
	}
	for _, d := range entries {
		if !d.IsDir() {
			continue
		}
		if n, ok := naming.SeasonDirNumber(d.Name()); ok {
			out = append(out, struct {
				Number int
				Path   string
			}{n, filepath.Join(showDir, d.Name())})
		}
	}
	return out
}

// EpisodeMetaMissing 剧集是否还有本地分集/季目录缺少 NFO（增量刮削触发条件）。
func EpisodeMetaMissing(w Work) bool {
	if w.FlatFile != "" {
		return false
	}
	for _, e := range w.Entries {
		sn, en := ParseStrmSeasonEpisode(e)
		if sn == nil && en == nil {
			continue
		}
		stem := strings.TrimSuffix(e, filepath.Ext(e))
		if !fileExists(stem + ".nfo") {
			return true
		}
	}
	for _, sd := range LocalSeasonDirs(w.Dir) {
		if !fileExists(filepath.Join(sd.Path, "season.nfo")) {
			// 季目录存在但完全没有 strm 时无需补写
			hasStrm := false
			for _, e := range w.Entries {
				if samePath(filepath.Dir(e), sd.Path) {
					hasStrm = true
					break
				}
			}
			if hasStrm {
				return true
			}
		}
	}
	return false
}

// ---------- 路径工具 ----------

func samePath(a, b string) bool {
	aa, errA := filepath.Abs(a)
	bb, errB := filepath.Abs(b)
	if errA != nil || errB != nil {
		return filepath.Clean(a) == filepath.Clean(b)
	}
	return aa == bb
}

func isInside(root, full string) bool {
	absRoot, err := filepath.Abs(root)
	if err == nil {
		root = absRoot
	}
	absFull, err := filepath.Abs(full)
	if err == nil {
		full = absFull
	}
	rel, err := filepath.Rel(root, full)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func relUnder(root, full string) string {
	if absRoot, err := filepath.Abs(root); err == nil {
		root = absRoot
	}
	if absFull, err := filepath.Abs(full); err == nil {
		full = absFull
	}
	rel, err := filepath.Rel(root, full)
	if err != nil {
		return filepath.Base(full)
	}
	return filepath.ToSlash(rel)
}

func fileExists(path string) bool {
	st, err := os.Stat(path)
	return err == nil && !st.IsDir()
}

func dirExists(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.IsDir()
}
