package tmdb

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestNormalizeBases(t *testing.T) {
	if got := normalizeAPIBase(""); got != defaultAPIBase {
		t.Errorf("empty api base = %q", got)
	}
	if got := normalizeAPIBase("tmdb.example.com"); got != "https://tmdb.example.com/3" {
		t.Errorf("host only api base = %q", got)
	}
	if got := normalizeAPIBase("https://tmdb.example.com/3/"); got != "https://tmdb.example.com/3" {
		t.Errorf("full api base = %q", got)
	}
	if got := normalizeImageBase("img.example.com"); got != "https://img.example.com/t/p" {
		t.Errorf("host only image base = %q", got)
	}
	if got := normalizeImageBase("https://img.example.com/t/p"); got != "https://img.example.com/t/p" {
		t.Errorf("full image base = %q", got)
	}
}

func TestClientEndpoints(t *testing.T) {
	var gotPaths []string
	var gotAuth, gotKey, gotLang string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPaths = append(gotPaths, r.URL.Path)
		gotAuth = r.Header.Get("Authorization")
		gotKey = r.URL.Query().Get("api_key")
		gotLang = r.URL.Query().Get("language")
		switch r.URL.Path {
		case "/3/search/movie":
			if r.URL.Query().Get("query") != "Matrix" || r.URL.Query().Get("year") != "1999" {
				t.Errorf("unexpected search query: %s", r.URL.RawQuery)
			}
			_, _ = io.WriteString(w, `{"results":[{"id":603,"title":"The Matrix","original_title":"The Matrix","release_date":"1999-03-30","poster_path":"/p.jpg","vote_average":8.2}]}`)
		case "/3/movie/603":
			if r.URL.Query().Get("append_to_response") != "credits" {
				t.Errorf("append_to_response = %q", r.URL.Query().Get("append_to_response"))
			}
			_, _ = io.WriteString(w, `{"id":603,"title":"The Matrix","overview":"neo","release_date":"1999-03-30","poster_path":"/p.jpg","backdrop_path":"/b.jpg","vote_average":8.2,"genres":[{"id":1,"name":"动作"}],"original_language":"en","credits":{"cast":[{"name":"Keanu Reeves","character":"Neo","profile_path":"/k.jpg","order":0}]}}`)
		case "/3/tv/1399/season/1":
			_, _ = io.WriteString(w, `{"name":"第 1 季","overview":"s1","poster_path":"/sp.jpg","air_date":"2011-04-17","season_number":1,"episodes":[{"id":10,"episode_number":1,"name":"试播集","overview":"e1","air_date":"2011-04-17","still_path":"/st.jpg","episode_type":"standard"}]}`)
		case "/3/tv/1399/images":
			_, _ = io.WriteString(w, `{"logos":[{"file_path":"/en.png","iso_639_1":"en"},{"file_path":"/zh.png","iso_639_1":"zh"},{"file_path":"/sv.svg","iso_639_1":"zh"}]}`)
		case "/t/p/w500/st.jpg":
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = io.WriteString(w, "IMGDATA")
		case "/3/search/movie/ratelimit":
			http.Error(w, "slow down", http.StatusTooManyRequests)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := New(Options{APIKey: "k123", Language: "zh-CN", APIBase: srv.URL + "/3", ImageBase: srv.URL + "/t/p", MaxRetries: 0, Interval: 0})
	ctx := context.Background()

	year := 1999
	results, err := c.Search(ctx, "movie", "Matrix", &year)
	if err != nil || len(results) != 1 || results[0].ID != 603 {
		t.Fatalf("Search err=%v results=%+v", err, results)
	}
	if gotKey != "k123" || gotLang != "zh-CN" || gotAuth != "" {
		t.Errorf("auth params key=%q lang=%q auth=%q", gotKey, gotLang, gotAuth)
	}

	detail, err := c.Detail(ctx, "movie", "603", "credits")
	if err != nil {
		t.Fatal(err)
	}
	if detail.DisplayTitle() != "The Matrix" || detail.Year() == nil || *detail.Year() != 1999 || len(detail.GenreNames()) != 1 {
		t.Errorf("detail = %+v", detail)
	}
	cast := detail.TopCast(20)
	if len(cast) != 1 || cast[0].CharacterName() != "Neo" {
		t.Errorf("cast = %+v", cast)
	}

	season, err := c.Season(ctx, "1399", 1)
	if err != nil || len(season.Episodes) != 1 || season.Episodes[0].EpisodeNumber != 1 {
		t.Fatalf("Season err=%v detail=%+v", err, season)
	}

	logo, err := c.FetchLogoPath(ctx, "tv", "1399", "zh-CN", "en")
	if err != nil || logo != "/zh.png" {
		t.Errorf("logo = %q err=%v", logo, err)
	}

	img, err := c.DownloadImage(ctx, "/st.jpg", "w500")
	if err != nil || string(img) != "IMGDATA" {
		t.Errorf("image = %q err=%v", img, err)
	}

	if _, err := c.Detail(ctx, "movie", "999999"); err != ErrNotFound {
		t.Errorf("expected ErrNotFound, got %v", err)
	}

	// 限速错误不应无限重试
	var dummy map[string]any
	if err := c.getJSON(ctx, "/search/movie/ratelimit", nil, &dummy); err == nil || !strings.Contains(err.Error(), "429") {
		t.Errorf("expected 429 error, got %v", err)
	}
	_ = time.Now
}

func TestBearerToken(t *testing.T) {
	var gotAuth, gotQueryKey string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotQueryKey = r.URL.Query().Get("api_key")
		_, _ = io.WriteString(w, `{"results":[]}`)
	}))
	defer srv.Close()
	token := "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjMifQ.signature"
	c := New(Options{APIKey: token, APIBase: srv.URL + "/3", MaxRetries: 0})
	if _, err := c.Search(context.Background(), "movie", "x", nil); err != nil {
		t.Fatal(err)
	}
	if gotAuth != "Bearer "+token {
		t.Errorf("auth header = %q", gotAuth)
	}
	if gotQueryKey != "" {
		t.Errorf("api_key should not be in query for bearer token: %q", gotQueryKey)
	}
}

func TestRetryOn503(t *testing.T) {
	attempts := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts++
		if attempts == 1 {
			w.Header().Set("Retry-After", "0")
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		_, _ = io.WriteString(w, `{"results":[{"id":1,"title":"ok"}]}`)
	}))
	defer srv.Close()
	c := New(Options{APIKey: "k", APIBase: srv.URL + "/3", MaxRetries: 1})
	results, err := c.Search(context.Background(), "movie", "ok", nil)
	if err != nil || len(results) != 1 {
		t.Fatalf("err=%v results=%+v", err, results)
	}
	if attempts != 2 {
		t.Errorf("attempts = %d, want 2", attempts)
	}
}
