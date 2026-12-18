package scraper

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"strm-nas/internal/naming"
	"strm-nas/internal/tmdb"
)

// RematchSpec 手动重新匹配参数。
type RematchSpec struct {
	TMDBID    string `json:"tmdb_id"`
	MediaType string `json:"media_type"`
	Title     string `json:"title,omitempty"`
}

// MatchWork 为作品匹配 TMDB 详情。hintID 是上次成功匹配留下的 TMDB ID（元数据被删后可复用）。
func MatchWork(ctx context.Context, client *tmdb.Client, w Work, mediaType string, rematch *RematchSpec, hintID string, withCast bool) (*tmdb.Detail, bool, error) {
	if rematch != nil {
		mt := strings.ToLower(strings.TrimSpace(rematch.MediaType))
		if mt != "movie" && mt != "tv" {
			mt = mediaType
		}
		detail, err := fetchDetail(ctx, client, mt, rematch.TMDBID, withCast)
		if err != nil {
			return nil, false, fmt.Errorf("查询 TMDB %s/%s 失败：%w", mt, rematch.TMDBID, err)
		}
		return detail, false, nil
	}

	// 1) 已有根 NFO 的 TMDB ID
	if meta, ok := readWorkNFOMeta(w, mediaType); ok && meta.TMDBID != "" {
		if detail, err := lookupEitherType(ctx, client, meta.TMDBID, mediaType, withCast); err == nil {
			return detail, false, nil
		}
	}
	// 2) 上次刮削记住的 TMDB ID
	if hint := strings.TrimSpace(hintID); hint != "" {
		if detail, err := lookupEitherType(ctx, client, hint, mediaType, withCast); err == nil {
			return detail, false, nil
		}
	}
	// 3) 目录名/文件名里的 TMDB ID 标签
	if id := naming.FindTMDBID(w.DisplayName); id != "" {
		if detail, err := lookupEitherType(ctx, client, id, mediaType, withCast); err == nil {
			return detail, false, nil
		}
	}
	for _, e := range w.Entries {
		stem := strings.TrimSuffix(filepathBase(e), filepathExt(e))
		if id := naming.FindTMDBID(stem); id != "" {
			if detail, err := lookupEitherType(ctx, client, id, mediaType, withCast); err == nil {
				return detail, false, nil
			}
		}
	}

	// 4) 标题 + 年份搜索
	dirParsed := naming.ParseDirName(w.DisplayName)
	title := strings.TrimSpace(dirParsed.Title)
	year := dirParsed.Year
	if title == "" {
		for _, e := range w.Entries {
			stem := strings.TrimSuffix(filepathBase(e), filepathExt(e))
			p := naming.ParseFileName(stem)
			if strings.TrimSpace(p.Title) != "" {
				title = strings.TrimSpace(p.Title)
				if year == nil {
					year = p.Year
				}
				break
			}
		}
	}
	if title == "" {
		title = w.DisplayName
	}
	titles := naming.SearchTitles(title)
	// 追加文件名标题作为补充尝试
	for _, e := range w.Entries {
		stem := strings.TrimSuffix(filepathBase(e), filepathExt(e))
		p := naming.ParseFileName(stem)
		if t := strings.TrimSpace(p.Title); t != "" {
			for _, cand := range naming.SearchTitles(t) {
				titles = appendUnique(titles, cand)
			}
			break
		}
	}

	types := []string{mediaType}
	if mediaType == MediaTypeTV {
		types = append(types, MediaTypeMovie)
	}
	var lastErr error
	for _, mt := range types {
		for _, t := range titles {
			detail, doubt, err := searchAndPick(ctx, client, t, year, mt, withCast)
			if err != nil {
				if errors.Is(err, errNoMatch) {
					lastErr = err
					continue
				}
				return nil, false, err
			}
			return detail, doubt, nil
		}
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("未找到 TMDB 匹配结果")
	}
	yearHint := ""
	if year != nil {
		yearHint = fmt.Sprintf(" (%d)", *year)
	}
	return nil, false, fmt.Errorf("未匹配到「%s%s」：%w", title, yearHint, lastErr)
}

var errNoMatch = errors.New("no match")

func fetchDetail(ctx context.Context, client *tmdb.Client, mediaType, id string, withCast bool) (*tmdb.Detail, error) {
	var appendTo []string
	if withCast {
		if mediaType == MediaTypeTV {
			appendTo = append(appendTo, "aggregate_credits")
		} else {
			appendTo = append(appendTo, "credits")
		}
	}
	return client.Detail(ctx, mediaType, id, appendTo...)
}

func lookupEitherType(ctx context.Context, client *tmdb.Client, id, preferredType string, withCast bool) (*tmdb.Detail, error) {
	order := []string{preferredType}
	if preferredType == MediaTypeTV {
		order = append(order, MediaTypeMovie)
	} else {
		order = append(order, MediaTypeTV)
	}
	var lastErr error
	for _, mt := range order {
		detail, err := fetchDetail(ctx, client, mt, id, withCast)
		if err == nil {
			return detail, nil
		}
		lastErr = err
		if errors.Is(err, tmdb.ErrNotFound) {
			continue
		}
		return nil, err
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("查询失败")
	}
	return nil, lastErr
}

func searchAndPick(ctx context.Context, client *tmdb.Client, title string, year *int, mediaType string, withCast bool) (*tmdb.Detail, bool, error) {
	results, err := client.Search(ctx, mediaType, title, year)
	if err != nil {
		return nil, false, err
	}
	pick, doubt := pickFromResults(results, year, title)
	if pick == nil && year != nil {
		// 带年份没有匹配时，不限年份再查一次（TMDB 年份字段与发行年常有 1 年偏差）
		results, err = client.Search(ctx, mediaType, title, nil)
		if err != nil {
			return nil, false, err
		}
		pick, doubt = pickFromResults(results, year, title)
	}
	if pick == nil {
		return nil, false, errNoMatch
	}
	detail, err := fetchDetail(ctx, client, mediaType, strconv.Itoa(pick.ID), withCast)
	if err != nil {
		if errors.Is(err, tmdb.ErrNotFound) {
			return nil, false, errNoMatch
		}
		return nil, false, err
	}
	if detail.DisplayTitle() == "" {
		if t := pick.DisplayTitle(); t != "" {
			detail.Title = t
		}
	}
	return detail, doubt, nil
}

// pickFromResults 按年份/标题兼容规则挑选结果，并给出是否存疑。
func pickFromResults(results []tmdb.SearchResult, year *int, query string) (*tmdb.SearchResult, bool) {
	if len(results) == 0 {
		return nil, false
	}
	if year == nil {
		for i := range results {
			r := &results[i]
			if titleCompatible(query, r.DisplayTitle(), r.DisplayOriginal()) {
				return r, len(results) > 1
			}
		}
		return nil, false
	}
	// 1) 年份完全相等 + 标题兼容
	for i := range results {
		r := &results[i]
		if ry := r.Year(); ry != nil && *ry == *year && titleCompatible(query, r.DisplayTitle(), r.DisplayOriginal()) {
			return r, false
		}
	}
	// 2) 年份完全相等（放宽标题，允许译名/别名）
	for i := range results {
		r := &results[i]
		if ry := r.Year(); ry != nil && *ry == *year {
			return r, false
		}
	}
	// 3) 唯一一个片名强相等且年份相差 1 年的候选 → 接受但标记存疑
	queryKey := strongTitleKey(query)
	if queryKey != "" {
		matches := map[int]*tmdb.SearchResult{}
		for i := range results {
			r := &results[i]
			ry := r.Year()
			if ry == nil {
				continue
			}
			diff := *ry - *year
			if diff < 0 {
				diff = -diff
			}
			if diff != 1 {
				continue
			}
			if strongTitleKey(r.DisplayTitle()) != queryKey && strongTitleKey(r.DisplayOriginal()) != queryKey {
				continue
			}
			matches[r.ID] = r
		}
		if len(matches) == 1 {
			for _, r := range matches {
				return r, true
			}
		}
	}
	return nil, false
}

var (
	hanOnlyRe    = regexp.MustCompile(`[^\p{Han}]`)
	enWordRe     = regexp.MustCompile(`[a-z0-9]{3,}`)
	docuPrefixRe = regexp.MustCompile(`舞台剧|纪录片|歌剧|幕后|制作纪录`)
	hanRunRe     = regexp.MustCompile(`\p{Han}`)
)

// titleCompatible 判断搜索词与 TMDB 结果标题/原始标题是否兼容（兼容中英混合标题）。
func titleCompatible(query, resTitle, resOriginal string) bool {
	q := strings.TrimSpace(query)
	if q == "" {
		return false
	}
	ql := strings.ToLower(q)
	candidates := []string{strings.TrimSpace(resTitle), strings.TrimSpace(resOriginal)}
	for _, t := range candidates {
		if t != "" && strings.ToLower(t) == ql {
			return true
		}
	}
	// 英文/数字词命中
	enWords := enWordRe.FindAllString(ql, -1)
	if len(enWords) > 0 {
		blob := strings.ToLower(strings.Join(candidates, " "))
		for _, w := range enWords {
			if strings.Contains(blob, w) {
				return true
			}
		}
	}
	// 中文核心比对
	runesQ := []rune(q)
	cnQ := hanOnlyRe.ReplaceAllString(q, "")
	cnQLen := len([]rune(cnQ))
	if cnQLen == 1 {
		return false
	}
	if cnQLen >= 2 {
		qRunes := []rune(cnQ)
		for _, t := range candidates {
			cnTRunes := []rune(hanOnlyRe.ReplaceAllString(t, ""))
			if len(cnTRunes) == 0 {
				continue
			}
			cnT := string(cnTRunes)
			if cnT == cnQ {
				return true
			}
			if strings.HasPrefix(cnT, cnQ) && len(cnTRunes) > cnQLen {
				extra := string(cnTRunes[cnQLen:])
				if hanRunRe.MatchString(extra) {
					return false
				}
			}
			if strings.HasSuffix(cnT, cnQ) && len(cnTRunes) > cnQLen {
				prefix := string(cnTRunes[:len(cnTRunes)-cnQLen])
				if prefix != "" && docuPrefixRe.MatchString(prefix) {
					return false
				}
			}
			if strings.Contains(cnT, cnQ) {
				return true
			}
		}
		if cnQLen <= 4 {
			return false
		}
		// 长标题：按二元组重叠度判断
		bigrams := make([]string, 0, len(qRunes)-1)
		for i := 0; i < len(qRunes)-1; i++ {
			bigrams = append(bigrams, string(qRunes[i:i+2]))
		}
		need := len(bigrams) / 2
		if need < 2 {
			need = 2
		}
		for _, t := range candidates {
			cnT := hanOnlyRe.ReplaceAllString(t, "")
			if cnT == "" || cnT == cnQ || strings.HasPrefix(cnT, cnQ) {
				continue
			}
			hits := 0
			for _, bg := range bigrams {
				if strings.Contains(cnT, bg) {
					hits++
				}
			}
			if hits >= need {
				return true
			}
		}
		return false
	}
	// 其他语言：子串包含
	if len(runesQ) <= 1 {
		return true
	}
	for _, t := range candidates {
		tl := strings.ToLower(t)
		if tl != "" && (strings.Contains(ql, tl) || strings.Contains(tl, ql)) {
			return true
		}
	}
	return false
}

// strongTitleKey 只保留字母与数字并转小写，用于严格标题相等判断。
func strongTitleKey(title string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, strings.TrimSpace(title))
}

func appendUnique(list []string, v string) []string {
	v = strings.TrimSpace(v)
	if v == "" {
		return list
	}
	for _, x := range list {
		if strings.EqualFold(x, v) {
			return list
		}
	}
	return append(list, v)
}

func filepathBase(p string) string {
	if i := strings.LastIndexAny(p, `/\`); i >= 0 {
		return p[i+1:]
	}
	return p
}

func filepathExt(p string) string {
	base := filepathBase(p)
	if i := strings.LastIndex(base, "."); i > 0 {
		return base[i:]
	}
	return ""
}
