package wiki

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

// roundTripFunc adapts a function into an http.RoundTripper so the API client
// can be tested without a network.
type roundTripFunc func(*http.Request) (*http.Response, error)

// RoundTrip implements http.RoundTripper.
func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// jsonResponse builds a canned JSON response.
func jsonResponse(body string) *http.Response {
	return &http.Response{
		StatusCode: http.StatusOK,
		Status:     "200 OK",
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

// testClient builds a client backed by the given handler.
func testClient(t *testing.T, handler roundTripFunc) *Client {
	t.Helper()
	client := NewClient("https://minecraft.wiki", &http.Client{Transport: handler})
	return client
}

func TestClientPageWikitext(t *testing.T) {
	var gotURL string
	var gotAgent string
	client := testClient(t, func(r *http.Request) (*http.Response, error) {
		gotURL = r.URL.String()
		gotAgent = r.Header.Get("User-Agent")
		return jsonResponse(`{
			"query": {
				"pages": [
					{
						"pageid": 42,
						"ns": 0,
						"title": "Damage",
						"revisions": [
							{
								"revid": 9001,
								"timestamp": "2024-05-01T10:00:00Z",
								"slots": {"main": {"contentmodel": "wikitext", "content": "'''Damage''' is a mechanic."}}
							}
						]
					}
				]
			}
		}`), nil
	})

	pages, err := client.PageWikitext(context.Background(), "Damage")
	if err != nil {
		t.Fatalf("PageWikitext() error = %v", err)
	}
	if len(pages) != 1 {
		t.Fatalf("got %d pages, want 1", len(pages))
	}
	page := pages[0]
	if page.Title != "Damage" || page.PageID != 42 || page.Revision != 9001 {
		t.Errorf("page = %+v", page)
	}
	if page.Timestamp != "2024-05-01T10:00:00Z" {
		t.Errorf("timestamp = %q", page.Timestamp)
	}
	if page.Wikitext != "'''Damage''' is a mechanic." {
		t.Errorf("wikitext = %q", page.Wikitext)
	}
	if page.Origin != OriginMinecraftWiki {
		t.Errorf("origin = %q", page.Origin)
	}
	for _, want := range []string{"action=query", "prop=revisions", "rvslots=main", "redirects=1", "formatversion=2", "titles=Damage", "rvprop=content"} {
		if !strings.Contains(gotURL, want) {
			t.Errorf("request %q is missing %q", gotURL, want)
		}
	}
	if gotAgent == "" {
		t.Error("request has no User-Agent header")
	}
}

func TestClientPageWikitextBatchesTitles(t *testing.T) {
	var batches []int
	client := testClient(t, func(r *http.Request) (*http.Response, error) {
		titles := strings.Split(r.URL.Query().Get("titles"), "|")
		batches = append(batches, len(titles))
		return jsonResponse("{\"query\":{\"pages\":[]}}"), nil
	})

	titles := make([]string, 0, 60)
	for i := 0; i < 60; i++ {
		titles = append(titles, "Page "+string(rune('A'+i%26))+strings.Repeat("x", i%3))
	}
	if _, err := client.PageWikitext(context.Background(), titles...); err != nil {
		t.Fatalf("PageWikitext() error = %v", err)
	}
	if len(batches) != 2 {
		t.Fatalf("made %d requests, want 2", len(batches))
	}
	if batches[0] != MaxTitlesPerRequest {
		t.Errorf("first batch = %d titles, want %d", batches[0], MaxTitlesPerRequest)
	}
	if batches[1] != len(titles)-MaxTitlesPerRequest {
		t.Errorf("second batch = %d titles", batches[1])
	}
}

func TestClientPageWikitextSkipsMissingPages(t *testing.T) {
	client := testClient(t, func(r *http.Request) (*http.Response, error) {
		return jsonResponse(`{
			"query": {
				"pages": [
					{"pageid": 0, "ns": 0, "title": "Missing", "missing": true},
					{"pageid": 7, "ns": 0, "title": "Blank", "revisions": [{"revid": 1, "slots": {"main": {"content": "   "}}}]},
					{"pageid": 8, "ns": 0, "title": "Lava", "revisions": [{"revid": 2, "content": "Lava burns."}]}
				]
			}
		}`), nil
	})

	pages, err := client.PageWikitext(context.Background(), "Missing", "Blank", "Lava")
	if err != nil {
		t.Fatalf("PageWikitext() error = %v", err)
	}
	if len(pages) != 1 || pages[0].Title != "Lava" {
		t.Fatalf("pages = %+v, want only Lava", pages)
	}
	if pages[0].Wikitext != "Lava burns." {
		t.Errorf("legacy content fallback failed: %q", pages[0].Wikitext)
	}
}

func TestClientSearch(t *testing.T) {
	var gotURL string
	client := testClient(t, func(r *http.Request) (*http.Response, error) {
		gotURL = r.URL.String()
		return jsonResponse(`{
			"query": {
				"search": [
					{"title": "Damage", "snippet": "Damage is a mechanic.", "size": 1200, "wordcount": 200},
					{"title": "Armor", "snippet": "Armor reduces damage.", "size": 900, "wordcount": 150}
				]
			}
		}`), nil
	})

	hits, err := client.Search(context.Background(), "armor defense", 5)
	if err != nil {
		t.Fatalf("Search() error = %v", err)
	}
	if len(hits) != 2 {
		t.Fatalf("got %d hits, want 2", len(hits))
	}
	if hits[0].Title != "Damage" || hits[1].Snippet != "Armor reduces damage." {
		t.Errorf("hits = %+v", hits)
	}
	for _, want := range []string{"list=search", "srsearch=armor+defense", "srnamespace=0", "srlimit=5", "formatversion=2"} {
		if !strings.Contains(gotURL, want) {
			t.Errorf("request %q is missing %q", gotURL, want)
		}
	}
}

func TestClientSearchRejectsEmptyQuery(t *testing.T) {
	client := testClient(t, func(r *http.Request) (*http.Response, error) {
		t.Fatal("empty query must not hit the network")
		return nil, nil
	})
	if _, err := client.Search(context.Background(), "  ", 5); err == nil {
		t.Fatal("Search() accepted an empty query")
	}
}

func TestClientPageWikitextRejectsNoTitles(t *testing.T) {
	client := testClient(t, func(r *http.Request) (*http.Response, error) {
		t.Fatal("empty title list must not hit the network")
		return nil, nil
	})
	if _, err := client.PageWikitext(context.Background()); err == nil {
		t.Fatal("PageWikitext() accepted an empty title list")
	}
}

func TestClientReportsAPIErrors(t *testing.T) {
	client := testClient(t, func(r *http.Request) (*http.Response, error) {
		return jsonResponse("{\"error\":{\"code\":\"badtitle\",\"info\":\"The requested page title is invalid.\"}}"), nil
	})
	_, err := client.PageWikitext(context.Background(), "Damage")
	if err == nil {
		t.Fatal("PageWikitext() ignored the API error")
	}
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("error = %v, want *APIError", err)
	}
	if apiErr.Code != "badtitle" {
		t.Errorf("code = %q, want badtitle", apiErr.Code)
	}
	if !strings.Contains(apiErr.Error(), "invalid") {
		t.Errorf("error text = %q", apiErr.Error())
	}
}

func TestClientReportsHTTPStatus(t *testing.T) {
	client := testClient(t, func(r *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusServiceUnavailable,
			Status:     "503 Service Unavailable",
			Header:     http.Header{},
			Body:       io.NopCloser(strings.NewReader("")),
		}, nil
	})
	if _, err := client.PageWikitext(context.Background(), "Damage"); err == nil {
		t.Fatal("PageWikitext() ignored the HTTP status")
	} else if !strings.Contains(err.Error(), "503") {
		t.Errorf("error = %v, want the status code", err)
	}
}

func TestClientReportsTransportErrors(t *testing.T) {
	sentinel := errors.New("network down")
	client := testClient(t, func(r *http.Request) (*http.Response, error) {
		return nil, sentinel
	})
	if _, err := client.PageWikitext(context.Background(), "Damage"); !errors.Is(err, sentinel) {
		t.Fatalf("error = %v, want the transport error", err)
	}
}

func TestClientReportsInvalidJSON(t *testing.T) {
	client := testClient(t, func(r *http.Request) (*http.Response, error) {
		return jsonResponse("not json"), nil
	})
	if _, err := client.PageWikitext(context.Background(), "Damage"); err == nil {
		t.Fatal("PageWikitext() accepted invalid JSON")
	}
}

func TestNewClientDefaults(t *testing.T) {
	client := NewClient("", nil)
	if client.BaseURL != DefaultAPIBaseURL {
		t.Errorf("base url = %q, want %q", client.BaseURL, DefaultAPIBaseURL)
	}
	if client.HTTP == nil {
		t.Error("default http client is nil")
	}
	if client.UserAgent != DefaultUserAgent {
		t.Errorf("user agent = %q, want %q", client.UserAgent, DefaultUserAgent)
	}
	if client.Origin != OriginMinecraftWiki {
		t.Errorf("origin = %q, want %q", client.Origin, OriginMinecraftWiki)
	}
}
