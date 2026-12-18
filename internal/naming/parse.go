// Package naming 解析影视目录名与 .strm 文件名，提取标题、年份、季集与 TMDB ID。
// 针对「已整理」的媒体库命名习惯（片名 (年份) / SxxExx / 第N季 等）做实用解析。
package naming

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// Parsed 是从目录名/文件名解析出的信息。
type Parsed struct {
	Title   string
	Year    *int
	Season  *int
	Episode *int
	TMDBID  string
}

var (
	// TMDB ID 标签：tmdbid=123 / tmdb-123 / {tmdb=123} / [tmdbid:123] 等（连同包裹括号一起去掉）
	tmdbTagRe = regexp.MustCompile(`(?i)[\[{（(]?\s*(?:tmdbid|tmdb)\s*[=:_\-]\s*\d{2,}\s*[\]}）)]?`)

	releaseSiteBracketRe = regexp.MustCompile(`(?is)^\s*[【\[][^】\]]*(?:发布|www\.|https?://|\.(?:com|net|org|cc|tv|me|io)\b|影视之家|高清影视|资源网|论坛|社区|家园|站点|网站)[^】\]]*[】\]]\s*`)
	bracketBlockRe       = regexp.MustCompile(`[\[【][^\[\]【】]*[\]】]`)
	// 方括号内属于标签（非片名）的关键词
	bracketTagKeywordRe = regexp.MustCompile(`(?i)字幕|内封|外挂|特效|内嵌|压制|配音|音轨|国语|粤语|台配|港配|国配|双语|多音轨|原盘|杜比|特典|花絮|加长版|未删减|导演剪辑|高码率|合集|中英|简繁|广告|全\s*\d+\s*[集话]|字幕组|字幕社|fansub|raws?|studio|LoliHouse|SweetSub|Nekomoe|VCB|(?:2160|1080|720|480)p|4k|uhd|hevc|avc|x26[45]|web[ .-]?dl|bluray|bdrip|remux|hdtv|dts|aac|flac|truehd|atmos|10bit|hdr`)
	enQualityRe         = regexp.MustCompile(`(?i)\b(?:2160p|1080p|720p|480p|4K|8K|UHD|FHD|FullHD|WEB[-. ]?DL|WEB[-. ]?Rip|BluRay|BDRip|BDMV|BD25|BD50|HDTV|HDTVrip|DVDRip|REMUX|HDR\d*\+?|Dolby[. ]Vision|DoVi|SDR|HLG|10[. ]?bit|8[. ]?bit|H\.?264|H\.?265|HEVC|AVC|x264|x265|VP9|AV1|DTS[-.]?HD[. ]?MA|DTS[-.]?HD|DTS[-.]?X|DTS|DDP|DD\+|DD5[. ]?1|DD2[. ]?0|AC3|EAC3|TrueHD|Atmos|FLAC|AAC|OPUS|MP3|PCM|MultiSubs?|MultiAudio|Multi[. ]?Lang|Repack|Proper|Extended|Unrated|IMAX)\b`)
	cnQualityRe         = regexp.MustCompile(`蓝光原盘|蓝光|4K原盘|原盘|杜比视界|杜比全景声|杜比音效|内封[^字幕]{0,3}字幕|内封字幕|外挂字幕|特效字幕|内嵌字幕|国语配音|国语原声|国配|台配|港配|国粤双语|国英双语|多音轨|多声道|无损音轨|高码率|压制版|压制组|中英字幕|中字|双语|加长版|导演剪辑版|未删减版|特典|高清|超清`)

	parenYearRe   = regexp.MustCompile(`[\(（]\s*((?:18|19|20)\d{2})\s*[\)）]`)
	dotYearRe     = regexp.MustCompile(`(?:^|[._-])((?:19|20)\d{2})(?:[._-]|$)`)
	spaceYearRe   = regexp.MustCompile(`\s((?:19|20)\d{2})\s+\S`)
	fullSetRe     = regexp.MustCompile(`[\s._\-]*全\s*[0-9零〇一二两三四五六七八九十百]+\s*[集话話]\s*$`)
	seasonCnRe    = regexp.MustCompile(`(?:第\s*([0-9零〇一二两三四五六七八九十百]+)\s*[季部])\s*$`)
	seasonEnRe    = regexp.MustCompile(`(?i)(?:[\s._\-]+(?:season|series)\s*0*(\d{1,3})|^s0*(\d{1,3}))\s*$`)
	seasonNumRe   = regexp.MustCompile(`(?i)^(?:season|series|s)\s*0*(\d{1,3})$`)
	seasonCnNumRe = regexp.MustCompile(`第\s*([0-9零〇一二两三四五六七八九十百]+)\s*[季部]`)

	// 剧集文件：季+集
	seRe       = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])s(\d{1,3})[\s._-]?e(\d{1,4})(?:[^a-z0-9]|$)`)
	seasonEpRe = regexp.MustCompile(`(?i)(?:season|series)\s*(\d{1,3})\s*(?:episode|ep|e)\s*(\d{1,4})`)
	crossEpRe  = regexp.MustCompile(`(?i)(?:^|[^0-9])(\d{1,2})x(\d{1,4})(?:[^0-9]|$)`)
	cnSeasonEp = regexp.MustCompile(`第\s*([0-9零〇一二两三四五六七八九十百]+)\s*[季部]\s*第\s*([0-9零〇一二两三四五六七八九十百]+)\s*[集话話回]`)
	// 仅有集号
	cnEpRe      = regexp.MustCompile(`第\s*([0-9零〇一二两三四五六七八九十百]+)\s*[集话話回期]`)
	epWordRe    = regexp.MustCompile(`(?i)(?:^|[\s._\-\[【])(?:episode|ep|e)\s*\.?\s*(\d{1,4})(?:$|[\s._\-\]】])`)
	bracketEpRe = regexp.MustCompile(`[\[【](\d{1,3})(?:v\d+)?[\]】]`)
	animeTailRe = regexp.MustCompile(`\s-\s*(\d{1,3})(?:v\d+)?\s*(?:[\[【(]|$)`)
	// 仅季号（无集号）
	seasonOnlyRe = regexp.MustCompile(`(?i)(?:^|[\s._\-])(?:S|Season)\s*0*(\d{1,3})(?:$|[\s._\-])`)

	specialDirRe = regexp.MustCompile(`(?i)^(?:specials?|sp|sps|extra|extras|featurettes?|behind the scenes|deleted scenes|interviews|scenes|shorts|其他|其它|特别篇|番外篇?|花絮|幕后|特典|预告|短片)$`)
	// 典型电影文件夹「片名 (年)」形态
	movieFolderYearRe = regexp.MustCompile(`(?s)\(?\s*((?:18|19|20)\d{2})\s*\)?\s*$`)
)

// FindTMDBID 从名称中提取 TMDB ID。
func FindTMDBID(s string) string {
	re := regexp.MustCompile(`(?i)(?:tmdbid|tmdb)\s*[=:_\-]\s*(\d{2,})`)
	if m := re.FindStringSubmatch(s); len(m) >= 2 {
		return m[1]
	}
	return ""
}

// SeasonDirNumber 判断目录名是否为季目录，并返回季号（特别篇为 0）。
func SeasonDirNumber(name string) (int, bool) {
	name = strings.TrimSpace(name)
	if name == "" {
		return 0, false
	}
	if specialDirRe.MatchString(name) || strings.EqualFold(name, "season 0") || strings.EqualFold(name, "season 00") {
		return 0, true
	}
	if m := seasonNumRe.FindStringSubmatch(name); len(m) >= 2 {
		n, err := strconv.Atoi(m[1])
		if err == nil && n >= 0 && n <= 200 {
			return n, true
		}
	}
	if loc := seasonCnNumRe.FindStringSubmatchIndex(name); loc != nil {
		// 仅当整个目录名基本就是「第 N 季」时才认作季目录
		rest := strings.TrimSpace(name[:loc[0]] + name[loc[1]:])
		if rest == "" {
			if n, ok := zhNumber(name[loc[2]:loc[3]]); ok {
				return n, true
			}
		}
	}
	return 0, false
}

// IsSpecialDirName 判断目录是否为特别篇/花絮等结构性目录。
func IsSpecialDirName(name string) bool {
	name = strings.TrimSpace(name)
	if specialDirRe.MatchString(name) {
		return true
	}
	if n, ok := SeasonDirNumber(name); ok && n == 0 {
		return true
	}
	return false
}

// ParseDirName 解析作品目录名。
func ParseDirName(name string) Parsed {
	raw := strings.TrimSpace(name)
	if raw == "" {
		return Parsed{}
	}
	out := Parsed{TMDBID: FindTMDBID(raw)}
	raw = tmdbTagRe.ReplaceAllString(raw, " ")
	raw = stripBrackets(raw, true)
	raw = fullSetRe.ReplaceAllString(raw, "")
	raw = strings.TrimSpace(raw)

	// 先剥离年份，再剥离末尾季后缀（第 N 季 / Season N / S0N）
	if y, rest, ok := extractYear(raw); ok {
		out.Year = intPtr(y)
		raw = rest
	}
	if title, sn, ok := stripSeasonSuffix(raw); ok {
		out.Season = intPtr(sn)
		raw = title
	}
	out.Title = cleanupTitle(raw)
	return out
}

// ParseFileName 解析文件名（传入不带扩展名的 stem）。
func ParseFileName(stem string) Parsed {
	raw := strings.TrimSpace(stem)
	if raw == "" {
		return Parsed{}
	}
	out := Parsed{TMDBID: FindTMDBID(raw)}
	rawNoID := tmdbTagRe.ReplaceAllString(raw, " ")

	// 1) 集号识别（在去括号之前，保留 [01] 这类信息）
	season, episode, span, ok := extractSeasonEpisode(rawNoID)
	if ok {
		prefix := strings.Trim(rawNoID[:span[0]], " ._-")
		if prefix == "" {
			prefix = rawNoID
		}
		p := ParseDirName(prefix)
		out.Title = p.Title
		out.Year = p.Year
		out.Season = season
		if episode != nil {
			out.Episode = episode
		}
		if out.Season != nil {
			out.Season = season
		}
		return out
	}

	// 2) 非剧集文件：按标题解析
	p := ParseDirName(raw)
	p.TMDBID = out.TMDBID
	return p
}

// extractSeasonEpisode 从文件名中提取季/集；返回匹配区间用于截取标题前缀。
func extractSeasonEpisode(raw string) (season, episode *int, span [2]int, ok bool) {
	type pat struct {
		re     *regexp.Regexp
		season bool // 第一个捕获组是否季号
		cn     bool
	}
	pats := []pat{
		{seRe, true, false},
		{seasonEpRe, true, false},
		{crossEpRe, true, false},
		{cnSeasonEp, true, true},
	}
	for _, p := range pats {
		loc := p.re.FindStringSubmatchIndex(raw)
		if loc == nil {
			continue
		}
		m := p.re.FindStringSubmatch(raw)
		var sn, ep int
		var ok1, ok2 bool
		if p.cn {
			sn, ok1 = zhNumber(m[1])
			ep, ok2 = zhNumber(m[2])
		} else {
			var e1, e2 error
			sn, e1 = strconv.Atoi(m[1])
			ep, e2 = strconv.Atoi(m[2])
			ok1, ok2 = e1 == nil, e2 == nil
		}
		if !ok1 || !ok2 || sn < 0 || sn > 100 || ep < 0 || ep > 3000 || isResolutionLike(ep) {
			continue
		}
		// 防止 1920x1080 这类分辨率被当成 1x01
		if p.re == crossEpRe && sn >= 1000 {
			continue
		}
		if isResolutionLike(sn) && isResolutionLike(ep) {
			continue
		}
		return intPtr(sn), intPtr(ep), [2]int{loc[0], loc[1]}, true
	}

	// 仅集号（季未知）
	epPatterns := []pat{
		{cnEpRe, false, true},
		{epWordRe, false, false},
		{bracketEpRe, false, false},
		{animeTailRe, false, false},
	}
	for _, p := range epPatterns {
		loc := p.re.FindStringSubmatchIndex(raw)
		if loc == nil {
			continue
		}
		m := p.re.FindStringSubmatch(raw)
		var ep int
		if p.cn {
			ep, _ = zhNumber(m[1])
		} else {
			ep, _ = strconv.Atoi(m[1])
		}
		if ep <= 0 || ep > 3000 || isResolutionLike(ep) || isYearLike(ep) {
			continue
		}
		return nil, intPtr(ep), [2]int{loc[0], loc[1]}, true
	}

	// 仅季号
	if m := seasonOnlyRe.FindStringSubmatch(raw); len(m) >= 2 {
		if sn, err := strconv.Atoi(m[1]); err == nil && sn >= 0 && sn <= 100 {
			loc := seasonOnlyRe.FindStringSubmatchIndex(raw)
			return intPtr(sn), nil, [2]int{loc[0], loc[1]}, true
		}
	}
	return nil, nil, [2]int{}, false
}

// HasExplicitSeasonEpisode 文件名是否带显式 SxxExx / 1x01 / 第x季第x集 标记。
func HasExplicitSeasonEpisode(stem string) bool {
	clean := tmdbTagRe.ReplaceAllString(stem, " ")
	for _, re := range []*regexp.Regexp{seRe, seasonEpRe, cnSeasonEp} {
		if re.MatchString(clean) {
			return true
		}
	}
	return false
}

// LooksLikeMovieFolderName 判断目录名是否像典型的「片名 (年份)」电影目录。
func LooksLikeMovieFolderName(name string) bool {
	name = strings.TrimSpace(name)
	if name == "" {
		return false
	}
	if _, ok := SeasonDirNumber(name); ok {
		return false
	}
	p := ParseDirName(name)
	return p.Year != nil && strings.TrimSpace(p.Title) != ""
}

// SearchTitles 从标题生成多个 TMDB 搜索候选（全名、中文核心、外文部分）。
func SearchTitles(title string) []string {
	raw := strings.TrimSpace(title)
	if raw == "" {
		return nil
	}
	var out []string
	seen := map[string]bool{}
	add := func(s string) {
		s = strings.TrimSpace(s)
		if s == "" {
			return
		}
		key := strings.ToLower(s)
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, s)
	}
	add(raw)
	// 按分隔符切成多语言名
	if strings.ContainsAny(raw, "/|｜") {
		parts := regexp.MustCompile(`\s*[/|｜]\s*`).Split(raw, -1)
		for _, p := range parts {
			add(p)
		}
	}
	// 开头是中文，后面跟外文：肖申克的救赎 The Shawshank Redemption
	leadHanRe := regexp.MustCompile(`^([\p{Han}][\p{Han}0-9：:·・]*)(?:[\s._\-]+(.*))?$`)
	if m := leadHanRe.FindStringSubmatch(raw); len(m) >= 2 {
		add(m[1])
		if len(m) >= 3 {
			add(m[2])
		}
	}
	// 结尾是中文，前面是外文：The Shawshank Redemption 肖申克的救赎
	trailHanRe := regexp.MustCompile(`^(.*?)[\s._\-]+([\p{Han}][\p{Han}0-9：:·・]*)$`)
	if m := trailHanRe.FindStringSubmatch(raw); len(m) >= 3 {
		add(m[1])
		add(m[2])
	}
	// 去掉中文核心后的剩余部分里可能还带副标题，交给上面的结果
	return out
}

// ---------- 内部工具 ----------

func intPtr(v int) *int { return &v }

func isResolutionLike(n int) bool {
	switch n {
	case 480, 576, 720, 1080, 1440, 2160, 4320, 264, 265:
		return true
	}
	return false
}

func isYearLike(n int) bool { return n >= 1900 && n <= 2099 }

// stripBrackets 去掉方括号标签。dirMode=true 时保留不像标签的括号内容（拼回空格）。
func stripBrackets(s string, dirMode bool) string {
	s = releaseSiteBracketRe.ReplaceAllString(s, " ")
	return bracketBlockRe.ReplaceAllStringFunc(s, func(block string) string {
		inner := strings.TrimSpace(block[1 : len(block)-1])
		if inner == "" {
			return " "
		}
		if bracketTagKeywordRe.MatchString(inner) {
			return " "
		}
		// 纯年份/纯数字/短 AlphaNum 标签也去掉
		if regexp.MustCompile(`^(?:19|20)\d{2}$`).MatchString(inner) {
			return " "
		}
		if dirMode {
			return " " + inner + " "
		}
		return " "
	})
}

func stripSeasonSuffix(s string) (string, int, bool) {
	if loc := seasonCnRe.FindStringSubmatchIndex(s); loc != nil {
		numStr := s[loc[2]:loc[3]]
		if n, ok := zhNumber(numStr); ok {
			return strings.TrimSpace(s[:loc[0]]), n, true
		}
	}
	if loc := seasonEnRe.FindStringSubmatchIndex(s); loc != nil {
		m := seasonEnRe.FindStringSubmatch(s)
		num := m[1]
		if num == "" {
			num = m[2]
		}
		if n, err := strconv.Atoi(num); err == nil {
			return strings.TrimSpace(s[:loc[0]]), n, true
		}
	}
	return s, 0, false
}

// extractYear 从名称中提取年份并返回去掉年份后的剩余文本。
func extractYear(s string) (int, string, bool) {
	// 优先括号年份，取最后一个
	if locs := parenYearRe.FindAllStringSubmatchIndex(s, -1); len(locs) > 0 {
		loc := locs[len(locs)-1]
		y, err := strconv.Atoi(s[loc[2]:loc[3]])
		if err == nil {
			rest := strings.TrimSpace(s[:loc[0]] + " " + s[loc[1]:])
			return y, rest, true
		}
	}
	// 点/下划线/短横分隔的年份
	if locs := dotYearRe.FindAllStringSubmatchIndex(s, -1); len(locs) > 0 {
		loc := locs[len(locs)-1]
		y, err := strconv.Atoi(s[loc[2]:loc[3]])
		if err == nil {
			rest := strings.TrimSpace(s[:loc[2]] + " " + s[loc[3]:])
			return y, rest, true
		}
	}
	// 空格分隔且后面还有内容的年份（Title 2019 1080p）
	if locs := spaceYearRe.FindAllStringSubmatchIndex(s, -1); len(locs) > 0 {
		loc := locs[len(locs)-1]
		y, err := strconv.Atoi(s[loc[2]:loc[3]])
		if err == nil {
			rest := strings.TrimSpace(s[:loc[2]] + " " + s[loc[3]:])
			return y, rest, true
		}
	}
	return 0, s, false
}

func cleanupTitle(s string) string {
	s = strings.TrimSpace(s)
	// 去掉残留的季/集标记后的空标题片段
	s = enQualityRe.ReplaceAllString(s, " ")
	s = cnQualityRe.ReplaceAllString(s, " ")
	s = strings.NewReplacer(".", " ", "_", " ").Replace(s)
	// 压缩空白
	s = strings.Join(strings.Fields(s), " ")
	// 去掉 -GROUP 发布组残留
	s = releaseGroupTailRe.ReplaceAllString(s, "")
	s = strings.Trim(s, " -·")
	return s
}

var releaseGroupTailRe = regexp.MustCompile(`\s+-[A-Za-z0-9]{2,16}$`)

// zhNumber 把中文数字（一百以内，支持 十/百）转成整数。
func zhNumber(s string) (int, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, false
	}
	if n, err := strconv.Atoi(s); err == nil {
		return n, true
	}
	digits := map[rune]int{'零': 0, '〇': 0, '一': 1, '二': 2, '两': 2, '三': 3, '四': 4, '五': 5, '六': 6, '七': 7, '八': 8, '九': 9}
	total, current := 0, 0
	hasDigit := false
	for _, r := range s {
		if r == ' ' {
			continue
		}
		if d, ok := digits[r]; ok {
			current = d
			hasDigit = true
			continue
		}
		switch r {
		case '十':
			if current == 0 {
				current = 1
			}
			total += current * 10
			current = 0
			hasDigit = true
		case '百':
			if current == 0 {
				current = 1
			}
			total += current * 100
			current = 0
			hasDigit = true
		default:
			if unicode.IsDigit(r) || unicode.Is(unicode.Han, r) {
				return 0, false
			}
			return 0, false
		}
	}
	if !hasDigit {
		return 0, false
	}
	return total + current, true
}
