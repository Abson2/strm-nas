package naming

import (
	"reflect"
	"testing"
)

func TestParseDirName(t *testing.T) {
	cases := []struct {
		name string
		want Parsed
	}{
		{"肖申克的救赎 The Shawshank Redemption (1994)", Parsed{Title: "肖申克的救赎 The Shawshank Redemption", Year: intPtr(1994)}},
		{"流浪地球2 (2023)", Parsed{Title: "流浪地球2", Year: intPtr(2023)}},
		{"The.Matrix.1999.1080p.BluRay.x264-GROUP", Parsed{Title: "The Matrix", Year: intPtr(1999)}},
		{"葬送的芙莉莲 第二季 (2025)", Parsed{Title: "葬送的芙莉莲", Year: intPtr(2025), Season: intPtr(2)}},
		{"Breaking Bad Season 5", Parsed{Title: "Breaking Bad", Season: intPtr(5)}},
		{"三体 [tmdbid=12345]", Parsed{Title: "三体", TMDBID: "12345"}},
		{"The Bear {tmdb-136315}", Parsed{Title: "The Bear", TMDBID: "136315"}},
		{"奥本海默（2023）", Parsed{Title: "奥本海默", Year: intPtr(2023)}},
		{"Dune Part Two 2024 2160p WEB-DL", Parsed{Title: "Dune Part Two", Year: intPtr(2024)}},
		{"Blade Runner 2049", Parsed{Title: "Blade Runner 2049"}},
		{"三体 第二季 全26集", Parsed{Title: "三体", Season: intPtr(2)}},
		{"[字幕组] 葬送的芙莉莲 [全28集]", Parsed{Title: "葬送的芙莉莲"}},
		{"某电影 (2020) [国语中字]", Parsed{Title: "某电影", Year: intPtr(2020)}},
	}
	for _, c := range cases {
		got := ParseDirName(c.name)
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("ParseDirName(%q) = %+v, want %+v", c.name, got, c.want)
		}
	}
}

func TestParseFileName(t *testing.T) {
	cases := []struct {
		name string
		want Parsed
	}{
		{"Show.S01E01.1080p.WEB-DL.x264", Parsed{Title: "Show", Season: intPtr(1), Episode: intPtr(1)}},
		{"剧名 第2季 第03集", Parsed{Title: "剧名", Season: intPtr(2), Episode: intPtr(3)}},
		{"Movie.2024.1080p.BluRay.x264-GROUP", Parsed{Title: "Movie", Year: intPtr(2024)}},
		{"The.Matrix.1999.1080p", Parsed{Title: "The Matrix", Year: intPtr(1999)}},
		{"流浪地球2.2023.2160p", Parsed{Title: "流浪地球2", Year: intPtr(2023)}},
		{"Some.Show.EP05.720p", Parsed{Title: "Some Show", Episode: intPtr(5)}},
		{"[VCB-Studio] Frieren - 01 [1080p]", Parsed{Title: "Frieren", Episode: intPtr(1)}},
		{"纪录片 第3集 4K", Parsed{Title: "纪录片", Episode: intPtr(3)}},
	}
	for _, c := range cases {
		got := ParseFileName(c.name)
		if !reflect.DeepEqual(got, c.want) {
			// Year / season 指针比较由 reflect.DeepEqual 完成
			t.Errorf("ParseFileName(%q) = %+v (year=%v season=%v ep=%v), want %+v", c.name, got, ptrStr(got.Year), ptrStr(got.Season), ptrStr(got.Episode), c.want)
		}
	}
}

func ptrStr(p *int) string {
	if p == nil {
		return "nil"
	}
	return string(rune('0' + *p))
}

func TestFindTMDBID(t *testing.T) {
	cases := map[string]string{
		"三体 [tmdbid=12345]":      "12345",
		"The Bear {tmdb-136315}": "136315",
		"Movie [tmdb=99]":        "99",
		"Movie (2024)":           "",
	}
	for in, want := range cases {
		if got := FindTMDBID(in); got != want {
			t.Errorf("FindTMDBID(%q)=%q want %q", in, got, want)
		}
	}
}

func TestSeasonDirNumber(t *testing.T) {
	cases := []struct {
		in   string
		want int
		ok   bool
	}{
		{"Season 1", 1, true},
		{"Season 01", 1, true},
		{"S02", 2, true},
		{"第3季", 3, true},
		{"第十二季", 12, true},
		{"Specials", 0, true},
		{"Season 0", 0, true},
		{"Season 1 (2020)", 0, false},
		{"三体", 0, false},
	}
	for _, c := range cases {
		got, ok := SeasonDirNumber(c.in)
		if ok != c.ok || (ok && got != c.want) {
			t.Errorf("SeasonDirNumber(%q)=(%d,%v) want (%d,%v)", c.in, got, ok, c.want, c.ok)
		}
	}
}

func TestSearchTitles(t *testing.T) {
	got := SearchTitles("肖申克的救赎 The Shawshank Redemption")
	want := []string{"肖申克的救赎 The Shawshank Redemption", "肖申克的救赎", "The Shawshank Redemption"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("SearchTitles = %v, want %v", got, want)
	}
}

func TestHasExplicitSeasonEpisode(t *testing.T) {
	if !HasExplicitSeasonEpisode("Show.S01E01.1080p") {
		t.Error("S01E01 应判定为显式集")
	}
	if HasExplicitSeasonEpisode("Movie.2024.1080p") {
		t.Error("电影文件名不应判定为显式集")
	}
}
