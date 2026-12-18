package scraper

import (
	"encoding/xml"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

type nfoRatings struct {
	Entries []nfoRating `xml:"rating"`
}

type nfoRating struct {
	Name    string `xml:"name,attr"`
	Max     string `xml:"max,attr,omitempty"`
	Default string `xml:"default,attr,omitempty"`
	Value   string `xml:"value"`
}

type nfoActor struct {
	XMLName xml.Name `xml:"actor"`
	Name    string   `xml:"name"`
	Role    string   `xml:"role,omitempty"`
	Order   int      `xml:"order"`
	Thumb   string   `xml:"thumb,omitempty"`
}

// workNFO 根 NFO（movie / tvshow 共用）。
type workNFO struct {
	XMLName xml.Name
	Title   string      `xml:"title"`
	Year    string      `xml:"year,omitempty"`
	TMDBID  string      `xml:"tmdbid,omitempty"`
	Plot    string      `xml:"plot,omitempty"`
	Rating  string      `xml:"rating,omitempty"`
	Ratings *nfoRatings `xml:"ratings,omitempty"`
	Genres  []string    `xml:"genre,omitempty"`
	Actors  []nfoActor  `xml:"actor,omitempty"`
}

type seasonNFO struct {
	XMLName      xml.Name `xml:"season"`
	Title        string   `xml:"title,omitempty"`
	SeasonNumber string   `xml:"seasonnumber"`
	Plot         string   `xml:"plot,omitempty"`
	Premiered    string   `xml:"premiered,omitempty"`
}

type episodeNFO struct {
	XMLName   xml.Name `xml:"episodedetails"`
	Title     string   `xml:"title"`
	Season    string   `xml:"season"`
	Episode   string   `xml:"episode"`
	Plot      string   `xml:"plot,omitempty"`
	Aired     string   `xml:"aired,omitempty"`
	TMDBID    string   `xml:"tmdbid,omitempty"`
	ShowTitle string   `xml:"showtitle,omitempty"`
}

// WorkNFOMeta 从已有根 NFO 中读出的关键字段。
type WorkNFOMeta struct {
	Title    string
	TMDBID   string
	Year     *int
	Overview string
	Rating   float64
	Genres   []string
	Actors   []nfoActor
}

var nfoRootCloseRe = regexp.MustCompile(`(?i)</(?:movie|tvshow)\s*>`)

func nfoLooksStandardPath(path string) bool {
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	lower := strings.ToLower(string(data))
	return strings.Contains(lower, "<movie") || strings.Contains(lower, "<tvshow")
}

// nfoLooksStandard 与 nfoLooksStandardPath 等价（路径入参）。
func nfoLooksStandard(path string) bool { return nfoLooksStandardPath(path) }

// nfoRootType 返回标准 NFO 的根节点类型 movie / tvshow，其它返回空。
func nfoRootType(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	var probe struct {
		XMLName xml.Name
	}
	if xml.Unmarshal(data, &probe) != nil {
		return ""
	}
	switch probe.XMLName.Local {
	case "movie", "tvshow":
		return probe.XMLName.Local
	}
	return ""
}

func workHasNFO(w Work, mediaType string) bool {
	for _, p := range NFOCandidates(w, mediaType) {
		if nfoLooksStandardPath(p) {
			return true
		}
	}
	return false
}

func workHasActors(w Work, mediaType string) bool {
	for _, p := range NFOCandidates(w, mediaType) {
		if nfoLooksStandardPath(p) && nfoHasActors(p) {
			return true
		}
	}
	return false
}

func workHasPoster(w Work, mediaType string) bool {
	for _, p := range PosterCandidates(w, mediaType) {
		if fileExists(p) {
			return true
		}
	}
	return false
}

func workPosterFile(w Work, mediaType string) string {
	for _, p := range PosterCandidates(w, mediaType) {
		if fileExists(p) {
			return p
		}
	}
	_, poster := MetaPaths(w, mediaType)
	return poster
}

func workHasFanart(w Work) bool {
	for _, p := range FanartCandidates(w) {
		if fileExists(p) {
			return true
		}
	}
	return false
}

func workHasClearLogo(w Work) bool {
	return fileExists(ClearLogoPath(w))
}

func nfoHasActors(path string) bool {
	data, err := os.ReadFile(path)
	return err == nil && strings.Contains(strings.ToLower(string(data)), "<actor>")
}

func nfoHasRating(path string) bool {
	data, err := os.ReadFile(path)
	return err == nil && (strings.Contains(string(data), "<rating") || strings.Contains(string(data), "<ratings"))
}

// readWorkNFOMeta 读取已有标准根 NFO 的标题/年份/TMDB ID。
func readWorkNFOMeta(w Work, mediaType string) (WorkNFOMeta, bool) {
	expectedRoot := "movie"
	if mediaType == MediaTypeTV {
		expectedRoot = "tvshow"
	}
	for _, p := range NFOCandidates(w, mediaType) {
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var nfo workNFO
		if xml.Unmarshal(data, &nfo) != nil || nfo.XMLName.Local != expectedRoot {
			continue
		}
		meta := WorkNFOMeta{
			Title:    strings.TrimSpace(nfo.Title),
			TMDBID:   strings.TrimSpace(nfo.TMDBID),
			Overview: strings.TrimSpace(nfo.Plot),
			Rating:   nfoBestRating(nfo),
			Genres:   nfoGenreNames(nfo.Genres),
			Actors:   nfo.Actors,
		}
		if y, err := strconv.Atoi(strings.TrimSpace(nfo.Year)); err == nil && y > 0 {
			meta.Year = &y
		}
		return meta, meta.Title != "" || meta.TMDBID != ""
	}
	return WorkNFOMeta{}, false
}

// nfoBestRating 取 NFO 里的评分（优先 <ratings>，其次 <rating>）。
func nfoBestRating(nfo workNFO) float64 {
	if nfo.Ratings != nil {
		for _, r := range nfo.Ratings.Entries {
			if v, err := strconv.ParseFloat(strings.TrimSpace(r.Value), 64); err == nil && v > 0 {
				return v
			}
		}
	}
	if v, err := strconv.ParseFloat(strings.TrimSpace(nfo.Rating), 64); err == nil && v > 0 {
		return v
	}
	return 0
}

func nfoGenreNames(in []string) []string {
	out := make([]string, 0, len(in))
	for _, g := range in {
		g = strings.TrimSpace(g)
		if g != "" {
			out = append(out, g)
		}
	}
	return out
}

// readEpisodeNFOTitle 读取分集 NFO 的标题与播出日期（不存在或解析失败返回空）。
func readEpisodeNFOTitle(path string) (title, aired string) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", ""
	}
	var ep episodeNFO
	if xml.Unmarshal(data, &ep) != nil {
		return "", ""
	}
	return strings.TrimSpace(ep.Title), strings.TrimSpace(ep.Aired)
}

func buildWorkNFO(mediaType, title, tmdbID, plot string, year *int, rating float64, genres []string, actors []nfoActor) workNFO {
	root := "movie"
	if mediaType == MediaTypeTV {
		root = "tvshow"
	}
	nfo := workNFO{
		XMLName: xml.Name{Local: root},
		Title:   strings.TrimSpace(title),
		TMDBID:  strings.TrimSpace(tmdbID),
		Plot:    strings.TrimSpace(plot),
		Genres:  genres,
		Actors:  actors,
	}
	if year != nil && *year > 0 {
		nfo.Year = strconv.Itoa(*year)
	}
	if rating > 0 && rating <= 10 {
		nfo.Ratings = &nfoRatings{Entries: []nfoRating{{Name: "tmdb", Max: "10", Default: "true", Value: strconv.FormatFloat(rating, 'f', -1, 64)}}}
	}
	return nfo
}

func marshalXML(v any) ([]byte, error) {
	data, err := xml.MarshalIndent(v, "", "  ")
	if err != nil {
		return nil, err
	}
	body := append([]byte(xml.Header), data...)
	body = append(body, '\n')
	return body, nil
}

func buildSeasonNFO(season int, title, plot, premiered string) seasonNFO {
	return seasonNFO{
		Title:        strings.TrimSpace(title),
		SeasonNumber: strconv.Itoa(season),
		Plot:         strings.TrimSpace(plot),
		Premiered:    strings.TrimSpace(premiered),
	}
}

func buildEpisodeNFO(title, showTitle, plot, aired, tmdbID string, season, episode int) episodeNFO {
	return episodeNFO{
		Title:     strings.TrimSpace(title),
		Season:    strconv.Itoa(season),
		Episode:   strconv.Itoa(episode),
		Plot:      strings.TrimSpace(plot),
		Aired:     strings.TrimSpace(aired),
		TMDBID:    strings.TrimSpace(tmdbID),
		ShowTitle: strings.TrimSpace(showTitle),
	}
}

// appendRatingData 返回补入缺失评分后的 NFO 内容；已含评分或评分非法时 changed=false。
func appendRatingData(data []byte, rating float64) (out []byte, changed bool, err error) {
	if rating <= 0 || rating > 10 {
		return data, false, nil
	}
	lower := strings.ToLower(string(data))
	if strings.Contains(lower, "<rating") {
		return data, false, nil
	}
	matches := nfoRootCloseRe.FindAllIndex(data, -1)
	if len(matches) == 0 {
		return data, false, fmt.Errorf("NFO 缺少 movie/tvshow 根节点")
	}
	idx := matches[len(matches)-1][0]
	fragment := fmt.Sprintf("  <ratings>\n    <rating name=\"tmdb\" max=\"10\" default=\"true\">\n      <value>%s</value>\n    </rating>\n  </ratings>\n", strconv.FormatFloat(rating, 'f', -1, 64))
	updated := make([]byte, 0, len(data)+len(fragment))
	updated = append(updated, data[:idx]...)
	updated = append(updated, fragment...)
	updated = append(updated, data[idx:]...)
	return updated, true, nil
}

// appendActorsData 返回补入演员节点后的 NFO 内容；已有演员或无演员时 changed=false。
func appendActorsData(data []byte, actors []nfoActor) (out []byte, changed bool, err error) {
	if len(actors) == 0 || strings.Contains(strings.ToLower(string(data)), "<actor>") {
		return data, false, nil
	}
	matches := nfoRootCloseRe.FindAllIndex(data, -1)
	if len(matches) == 0 {
		return data, false, fmt.Errorf("NFO 缺少 movie/tvshow 根节点")
	}
	idx := matches[len(matches)-1][0]
	var fragments strings.Builder
	for _, actor := range actors {
		raw, err := xml.Marshal(actor)
		if err != nil {
			return data, false, err
		}
		fragments.WriteString("  ")
		fragments.Write(raw)
		fragments.WriteByte('\n')
	}
	updated := make([]byte, 0, len(data)+fragments.Len())
	updated = append(updated, data[:idx]...)
	updated = append(updated, fragments.String()...)
	updated = append(updated, data[idx:]...)
	return updated, true, nil
}

// writeFileAtomic 原子写入文件（同目录临时文件 + rename），并自动创建父目录。
func writeFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".strm-nas-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpName) }
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		cleanup()
		return err
	}
	return nil
}
