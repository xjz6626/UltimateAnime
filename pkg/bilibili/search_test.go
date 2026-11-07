package bilibili

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

func TestManualSearchReturnsAllCandidatesWithoutAutomaticTitleFiltering(t *testing.T) {
	client, _ := NewClient("", "")
	client.legacySearch = true
	client.http.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Query().Get("page") != "2" || r.URL.Query().Get("search_type") != "video" {
			t.Fatal(r.URL)
		}
		return response(`{"code":0,"data":{"result":[{"bvid":"BV13x41117TL","title":"<em>测试</em>片段 &amp; 讨论","author":"UP","video_review":123}]}}`), nil
	})
	items, err := client.Search(context.Background(), "测试", "video", 2)
	if err != nil || len(items) != 1 || items[0].Title != "测试片段 & 讨论" || items[0].ID != "BV13x41117TL" || items[0].DanmakuCount == nil || *items[0].DanmakuCount != 123 {
		t.Fatalf("items=%+v error=%v", items, err)
	}
}

func TestDirectBVIDAndExplicitPartSelection(t *testing.T) {
	client, _ := NewClient("", "")
	client.http.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/x/web-interface/view" || r.URL.Query().Get("bvid") != "BV13x41117TL" {
			t.Fatal(r.URL)
		}
		return response(`{"code":0,"data":{"bvid":"BV13x41117TL","title":"合集","pages":[{"cid":501,"page":1,"part":"第一部分"},{"cid":502,"page":2,"part":"第二部分"}]}}`), nil
	})
	items, err := client.Search(context.Background(), "https://www.bilibili.com/video/BV13x41117TL/?p=2", "season", 1)
	if err != nil || len(items) != 1 || items[0].Kind != "video" {
		t.Fatal(items, err)
	}
	details, err := client.Details(context.Background(), items[0].Kind, items[0].ID)
	if err != nil || len(details.Parts) != 2 || details.Parts[1].CID != 502 || !strings.Contains(details.Parts[1].Title, "第二部分") {
		t.Fatal(details, err)
	}
}

func TestVideoSearchRejectsSeasonLinksWithoutNetwork(t *testing.T) {
	c, _ := NewClient("", "")
	c.http.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) { t.Fatal(r.URL); return nil, nil })
	for _, input := range []string{"ss123", "https://www.bilibili.com/bangumi/play/ep321"} {
		if _, err := c.Search(context.Background(), input, "video", 1); err == nil {
			t.Fatal(input)
		}
	}
}

func TestAutoVideoUsesExplicitEpisodeAndMatchingSeason(t *testing.T) {
	c, _ := NewClient("", "")
	c.legacySearch = true
	ambiguous := false
	c.http.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/x/web-interface/search/type" {
			if r.URL.Query().Get("search_type") != "video" {
				t.Fatal(r.URL)
			}
			results := `{"bvid":"BV13x41117TL","title":"测试 第2季"},{"bvid":"BV23x41117TL","title":"测试 第3季 第2集"}`
			if ambiguous {
				results += `,{"bvid":"BV33x41117TL","title":"测试 Season 2 EP02"}`
			}
			return response(`{"code":0,"data":{"result":[` + results + `]}}`), nil
		}
		if r.URL.Path != "/x/web-interface/view" {
			t.Fatal(r.URL)
		}
		switch r.URL.Query().Get("bvid") {
		case "BV13x41117TL":
			return response(`{"code":0,"data":{"bvid":"BV13x41117TL","title":"测试 第2季","pages":[{"page":1,"part":"第2集","cid":42},{"page":2,"part":"PV","cid":7}]}}`), nil
		case "BV33x41117TL":
			return response(`{"code":0,"data":{"bvid":"BV33x41117TL","title":"测试 Season 2 EP02","pages":[{"page":1,"part":"正文","cid":99}]}}`), nil
		}
		t.Fatalf("unexpected request: %s", r.URL)
		return nil, nil
	})
	names := []string{"测试 第二季"}
	if cid, err := c.MatchVideoEpisode(context.Background(), names, 2); err != nil || cid != 42 {
		t.Fatal(cid, err)
	}
	if _, err := c.MatchVideoEpisode(context.Background(), names, 1); err == nil {
		t.Fatal("matched a page by index")
	}
	ambiguous = true
	if _, err := c.MatchVideoEpisode(context.Background(), names, 2); err == nil {
		t.Fatal("accepted ambiguous episode")
	}
}
