package wiki

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// MediaWiki API defaults.
const (
	// DefaultAPIBaseURL is the API endpoint root of minecraft.wiki.
	DefaultAPIBaseURL = "https://minecraft.wiki"
	// DefaultUserAgent identifies the ETL client to the wiki operators.
	DefaultUserAgent = "mc-spec-wiki-etl/1.0"
	// DefaultTimeout bounds a single API request.
	DefaultTimeout = 30 * time.Second
	// MaxTitlesPerRequest is the MediaWiki limit for anonymous title queries.
	MaxTitlesPerRequest = 50
	// maxAPIResponseBytes guards against a runaway response body.
	maxAPIResponseBytes = 32 << 20
)

// APIError is returned when the MediaWiki API reports an error payload.
type APIError struct {
	Code string
	Info string
}

// Error implements error.
func (e *APIError) Error() string {
	return fmt.Sprintf("wiki: api error %s: %s", e.Code, e.Info)
}

// Client reads page wikitext and search results from a MediaWiki action API.
// The HTTP client is injectable so that the ETL pipeline can be tested
// completely offline.
type Client struct {
	BaseURL   string
	HTTP      *http.Client
	UserAgent string
	Origin    Origin
}

// NewClient returns a client for baseURL. An empty baseURL selects
// DefaultAPIBaseURL and a nil http.Client selects a default client with a
// bounded timeout.
func NewClient(baseURL string, hc *http.Client) *Client {
	if strings.TrimSpace(baseURL) == "" {
		baseURL = DefaultAPIBaseURL
	}
	if hc == nil {
		hc = &http.Client{Timeout: DefaultTimeout}
	}
	return &Client{
		BaseURL:   strings.TrimRight(baseURL, "/"),
		HTTP:      hc,
		UserAgent: DefaultUserAgent,
		Origin:    OriginMinecraftWiki,
	}
}

// SearchHit is one hit of the MediaWiki search API.
type SearchHit struct {
	Title     string `json:"title"`
	Snippet   string `json:"snippet"`
	Size      int    `json:"size"`
	WordCount int    `json:"wordcount"`
}

// apiResponse is the query envelope of an action API response.
type apiResponse struct {
	Query *apiQuery `json:"query"`
}

// apiErrorBody is the error payload of the action API.
type apiErrorBody struct {
	Code string `json:"code"`
	Info string `json:"info"`
}

// apiQuery carries the query part of a response.
type apiQuery struct {
	Pages  []apiPage      `json:"pages"`
	Search []apiSearchHit `json:"search"`
}

// apiPage is one page of a query response.
type apiPage struct {
	PageID    int64         `json:"pageid"`
	NS        int           `json:"ns"`
	Title     string        `json:"title"`
	Missing   bool          `json:"missing"`
	Revisions []apiRevision `json:"revisions"`
}

// apiRevision is one revision of a page.
type apiRevision struct {
	RevID     int64              `json:"revid"`
	Timestamp string             `json:"timestamp"`
	Slots     map[string]apiSlot `json:"slots"`
	Content   string             `json:"content"`
}

// apiSlot holds the content of one revision slot.
type apiSlot struct {
	ContentModel string `json:"contentmodel"`
	Content      string `json:"content"`
}

// apiSearchHit is one hit of list=search.
type apiSearchHit struct {
	Title     string `json:"title"`
	Snippet   string `json:"snippet"`
	Size      int    `json:"size"`
	WordCount int    `json:"wordcount"`
}

// PageWikitext fetches the current wikitext of the given titles. Titles are
// batched to respect the API limit, redirects are resolved and missing pages
// are skipped.
func (c *Client) PageWikitext(ctx context.Context, titles ...string) ([]Page, error) {
	cleaned := make([]string, 0, len(titles))
	for _, title := range titles {
		if normalized := NormalizeTitle(title); normalized != "" {
			cleaned = append(cleaned, normalized)
		}
	}
	if len(cleaned) == 0 {
		return nil, errors.New("wiki: no titles to fetch")
	}

	pages := make([]Page, 0, len(cleaned))
	for start := 0; start < len(cleaned); start += MaxTitlesPerRequest {
		end := start + MaxTitlesPerRequest
		if end > len(cleaned) {
			end = len(cleaned)
		}
		batch, err := c.fetchBatch(ctx, cleaned[start:end])
		if err != nil {
			return nil, err
		}
		pages = append(pages, batch...)
	}
	return pages, nil
}

// fetchBatch fetches one batch of titles.
func (c *Client) fetchBatch(ctx context.Context, titles []string) ([]Page, error) {
	params := url.Values{}
	params.Set("action", "query")
	params.Set("prop", "revisions")
	params.Set("rvprop", "content|ids|timestamp")
	params.Set("rvslots", "main")
	params.Set("redirects", "1")
	params.Set("titles", strings.Join(titles, "|"))
	params.Set("format", "json")
	params.Set("formatversion", "2")

	var resp apiResponse
	if err := c.get(ctx, params, &resp); err != nil {
		return nil, err
	}
	if resp.Query == nil {
		return nil, nil
	}
	origin := c.Origin
	if origin == "" {
		origin = OriginMinecraftWiki
	}
	pages := make([]Page, 0, len(resp.Query.Pages))
	for _, item := range resp.Query.Pages {
		if item.Missing || len(item.Revisions) == 0 {
			continue
		}
		rev := item.Revisions[0]
		wikitext := rev.Content
		if slot, ok := rev.Slots["main"]; ok && slot.Content != "" {
			wikitext = slot.Content
		}
		if strings.TrimSpace(wikitext) == "" {
			continue
		}
		pages = append(pages, Page{
			PageID:    item.PageID,
			Title:     NormalizeTitle(item.Title),
			Namespace: item.NS,
			Revision:  rev.RevID,
			Timestamp: rev.Timestamp,
			Wikitext:  wikitext,
			Origin:    origin,
		})
	}
	return pages, nil
}

// Search runs a full text search on the wiki and returns the matching titles.
func (c *Client) Search(ctx context.Context, query string, limit int) ([]SearchHit, error) {
	if strings.TrimSpace(query) == "" {
		return nil, errors.New("wiki: empty search query")
	}
	if limit <= 0 {
		limit = 10
	}
	params := url.Values{}
	params.Set("action", "query")
	params.Set("list", "search")
	params.Set("srsearch", query)
	params.Set("srnamespace", "0")
	params.Set("srlimit", strconv.Itoa(limit))
	params.Set("format", "json")
	params.Set("formatversion", "2")

	var resp apiResponse
	if err := c.get(ctx, params, &resp); err != nil {
		return nil, err
	}
	if resp.Query == nil {
		return nil, nil
	}
	hits := make([]SearchHit, 0, len(resp.Query.Search))
	for _, item := range resp.Query.Search {
		hits = append(hits, SearchHit{
			Title:     NormalizeTitle(item.Title),
			Snippet:   item.Snippet,
			Size:      item.Size,
			WordCount: item.WordCount,
		})
	}
	return hits, nil
}

// get performs one action API request and decodes the JSON envelope.
func (c *Client) get(ctx context.Context, params url.Values, out any) error {
	if c.HTTP == nil {
		return errors.New("wiki: client has no http client")
	}
	endpoint := c.BaseURL + "/api.php"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint+"?"+params.Encode(), nil)
	if err != nil {
		return fmt.Errorf("wiki: build request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	agent := c.UserAgent
	if agent == "" {
		agent = DefaultUserAgent
	}
	req.Header.Set("User-Agent", agent)

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("wiki: api request: %w", err)
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
		_ = resp.Body.Close()
	}()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("wiki: api request returned %s", resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxAPIResponseBytes))
	if err != nil {
		return fmt.Errorf("wiki: read api response: %w", err)
	}
	var probe struct {
		Error *apiErrorBody `json:"error"`
	}
	if err := json.Unmarshal(body, &probe); err != nil {
		return fmt.Errorf("wiki: decode api response: %w", err)
	}
	if probe.Error != nil {
		return &APIError{Code: probe.Error.Code, Info: probe.Error.Info}
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("wiki: decode api response: %w", err)
	}
	return nil
}
