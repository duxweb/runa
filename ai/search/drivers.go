package search

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
)

const (
	defaultSearchTimeout = 15 * time.Second
	maxResponseBytes     = 2 << 20 // 2 MiB
	defaultUserAgent     = "Aula-AI-Search/1.0 (+https://github.com/duxweb/aula)"
)

// BuiltinDrivers returns the built-in zero-dependency web search drivers.
func BuiltinDrivers() []Driver {
	return []Driver{
		DuckDuckGoDriver{},
		WikipediaDriver{},
		SearXNGDriver{},
		TavilyDriver{},
		BochaDriver{},
		ExaDriver{},
		BingDriver{},
		BraveDriver{},
		SerperDriver{},
	}
}

func httpClient(timeout time.Duration) *http.Client {
	if timeout <= 0 {
		timeout = defaultSearchTimeout
	}
	return &http.Client{Timeout: timeout}
}

func doRequest(ctx context.Context, timeout time.Duration, method, endpoint string, body any, headers map[string]string) ([]byte, error) {
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, reader)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", defaultUserAgent)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		if v != "" {
			req.Header.Set(k, v)
		}
	}
	resp, err := httpClient(timeout).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := strings.TrimSpace(string(data))
		if len(msg) > 240 {
			msg = msg[:240] + "..."
		}
		return nil, fmt.Errorf("search HTTP %d: %s", resp.StatusCode, msg)
	}
	return data, nil
}

func optionString(opts map[string]any, key string) string {
	if len(opts) == 0 {
		return ""
	}
	if v, ok := opts[key].(string); ok {
		return strings.TrimSpace(v)
	}
	return ""
}

func hasCJK(s string) bool {
	for _, r := range s {
		if unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul) {
			return true
		}
	}
	return false
}

var (
	htmlTagPattern    = regexp.MustCompile(`<[^>]+>`)
	whitespacePattern = regexp.MustCompile(`\s+`)
	ddgAnchorPattern  = regexp.MustCompile(`(?is)<a[^>]*class="[^"]*result__a[^"]*"[^>]*href="([^"]+)"[^>]*>(.*?)</a>`)
	ddgSnippetPattern = regexp.MustCompile(`(?is)<(?:a|div)[^>]*class="[^"]*result__snippet[^"]*"[^>]*>(.*?)</(?:a|div)>`)
)

func stripHTML(raw string) string {
	cleaned := htmlTagPattern.ReplaceAllString(raw, " ")
	cleaned = html.UnescapeString(cleaned)
	return strings.TrimSpace(whitespacePattern.ReplaceAllString(cleaned, " "))
}

func decodeDDGURL(raw string) string {
	raw = html.UnescapeString(strings.TrimSpace(raw))
	if strings.HasPrefix(raw, "//") {
		raw = "https:" + raw
	}
	parsed, err := url.Parse(raw)
	if err == nil {
		if target := parsed.Query().Get("uddg"); target != "" {
			return target
		}
	}
	return raw
}

// DuckDuckGoDriver performs free, keyless web search via DuckDuckGo's HTML endpoint.
type DuckDuckGoDriver struct{}

func (DuckDuckGoDriver) Name() string { return "duckduckgo" }

func (DuckDuckGoDriver) Meta() DriverMeta {
	return DriverMeta{
		Name:           "duckduckgo",
		Label:          "DuckDuckGo",
		Description:    "Free web search with no API key required",
		Free:           true,
		RequiresKey:    false,
		DefaultBaseURL: "https://html.duckduckgo.com/html/",
		DocsURL:        "https://duckduckgo.com",
	}
}

func (DuckDuckGoDriver) Search(ctx context.Context, cfg Config, req Request) (*Response, error) {
	base := strings.TrimSpace(cfg.BaseURL)
	if base == "" {
		base = "https://html.duckduckgo.com/html/"
	}
	form := url.Values{"q": {req.Query}}
	if region := optionString(cfg.Options, "region"); region != "" {
		form.Set("kl", region)
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, base, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	httpReq.Header.Set("User-Agent", "Mozilla/5.0 (compatible; AulaBot/1.0)")
	resp, err := httpClient(cfg.Timeout).Do(httpReq)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("duckduckgo HTTP %d", resp.StatusCode)
	}
	body := string(data)
	anchors := ddgAnchorPattern.FindAllStringSubmatch(body, req.MaxResults)
	snippets := ddgSnippetPattern.FindAllStringSubmatch(body, req.MaxResults)
	results := make([]Result, 0, len(anchors))
	for i, match := range anchors {
		title := stripHTML(match[2])
		link := decodeDDGURL(match[1])
		snippet := ""
		if i < len(snippets) {
			snippet = stripHTML(snippets[i][1])
		}
		if title == "" || link == "" {
			continue
		}
		results = append(results, Result{
			Title:   title,
			URL:     link,
			Snippet: snippet,
			Source:  "duckduckgo",
		})
	}
	return &Response{Provider: "duckduckgo", Query: req.Query, Results: results}, nil
}

// WikipediaDriver performs free, keyless encyclopedia search via MediaWiki Action API.
type WikipediaDriver struct{}

func (WikipediaDriver) Name() string { return "wikipedia" }

func (WikipediaDriver) Meta() DriverMeta {
	return DriverMeta{
		Name:           "wikipedia",
		Label:          "Wikipedia",
		Description:    "Free encyclopedia search with no API key required (auto zh/en)",
		Free:           true,
		RequiresKey:    false,
		DefaultBaseURL: "https://en.wikipedia.org/w/api.php",
		DocsURL:        "https://www.mediawiki.org/wiki/API:Search",
	}
}

func (WikipediaDriver) Search(ctx context.Context, cfg Config, req Request) (*Response, error) {
	lang := strings.TrimSpace(req.Language)
	if lang == "" {
		lang = optionString(cfg.Options, "lang")
	}
	if lang == "" {
		if hasCJK(req.Query) {
			lang = "zh"
		} else {
			lang = "en"
		}
	}
	base := strings.TrimSpace(cfg.BaseURL)
	if base == "" {
		base = fmt.Sprintf("https://%s.wikipedia.org/w/api.php", lang)
	}
	u, err := url.Parse(base)
	if err != nil {
		return nil, err
	}
	q := u.Query()
	q.Set("action", "query")
	q.Set("list", "search")
	q.Set("srsearch", req.Query)
	q.Set("srlimit", strconv.Itoa(req.MaxResults))
	q.Set("format", "json")
	q.Set("utf8", "1")
	u.RawQuery = q.Encode()

	raw, err := doRequest(ctx, cfg.Timeout, http.MethodGet, u.String(), nil, nil)
	if err != nil {
		return nil, err
	}
	var payload struct {
		Query struct {
			Search []struct {
				Title     string `json:"title"`
				PageID    int64  `json:"pageid"`
				Snippet   string `json:"snippet"`
				Timestamp string `json:"timestamp"`
			} `json:"search"`
		} `json:"query"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, err
	}
	articleHost := fmt.Sprintf("https://%s.wikipedia.org", lang)
	if u.Host != "" && strings.Contains(u.Host, "wikipedia.org") {
		articleHost = u.Scheme + "://" + u.Host
	}
	results := make([]Result, 0, len(payload.Query.Search))
	for _, item := range payload.Query.Search {
		link := articleHost + "/wiki/" + url.PathEscape(strings.ReplaceAll(item.Title, " ", "_"))
		results = append(results, Result{
			Title:       item.Title,
			URL:         link,
			Snippet:     stripHTML(item.Snippet),
			PublishedAt: item.Timestamp,
			Source:      "wikipedia",
		})
	}
	return &Response{Provider: "wikipedia", Query: req.Query, Results: results}, nil
}

// SearXNGDriver queries a self-hosted SearXNG metasearch instance.
type SearXNGDriver struct{}

func (SearXNGDriver) Name() string { return "searxng" }

func (SearXNGDriver) Meta() DriverMeta {
	return DriverMeta{
		Name:            "searxng",
		Label:           "SearXNG",
		Description:     "Free self-hosted metasearch engine aggregating Google, Bing, DuckDuckGo and more",
		Free:            true,
		RequiresKey:     false,
		RequiresBaseURL: true,
		DefaultBaseURL:  "http://127.0.0.1:8080",
		DocsURL:         "https://docs.searxng.org/dev/search_api.html",
	}
}

func (SearXNGDriver) Search(ctx context.Context, cfg Config, req Request) (*Response, error) {
	base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if base == "" {
		return nil, errors.New("searxng: base_url is required")
	}
	endpoint := base
	if !strings.HasSuffix(endpoint, "/search") {
		endpoint += "/search"
	}
	u, err := url.Parse(endpoint)
	if err != nil {
		return nil, err
	}
	q := u.Query()
	q.Set("q", req.Query)
	q.Set("format", "json")
	if req.Language != "" {
		q.Set("language", req.Language)
	}
	if engines := optionString(cfg.Options, "engines"); engines != "" {
		q.Set("engines", engines)
	}
	if categories := optionString(cfg.Options, "categories"); categories != "" {
		q.Set("categories", categories)
	}
	u.RawQuery = q.Encode()

	headers := map[string]string{"Accept": "application/json"}
	if cfg.APIKey != "" {
		headers["Authorization"] = "Bearer " + cfg.APIKey
	}
	raw, err := doRequest(ctx, cfg.Timeout, http.MethodGet, u.String(), nil, headers)
	if err != nil {
		return nil, err
	}
	var payload struct {
		Results []struct {
			Title         string  `json:"title"`
			URL           string  `json:"url"`
			Content       string  `json:"content"`
			Engine        string  `json:"engine"`
			PublishedDate string  `json:"publishedDate"`
			Score         float64 `json:"score"`
		} `json:"results"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, err
	}
	limit := min(len(payload.Results), req.MaxResults)
	results := make([]Result, 0, limit)
	for _, item := range payload.Results[:limit] {
		src := item.Engine
		if src == "" {
			src = "searxng"
		}
		results = append(results, Result{
			Title:       strings.TrimSpace(item.Title),
			URL:         strings.TrimSpace(item.URL),
			Snippet:     strings.TrimSpace(item.Content),
			PublishedAt: item.PublishedDate,
			Source:      src,
			Score:       item.Score,
		})
	}
	return &Response{Provider: "searxng", Query: req.Query, Results: results}, nil
}

// TavilyDriver queries Tavily's AI-native web search API.
type TavilyDriver struct{}

func (TavilyDriver) Name() string { return "tavily" }

func (TavilyDriver) Meta() DriverMeta {
	return DriverMeta{
		Name:           "tavily",
		Label:          "Tavily",
		Description:    "AI-native search engine with clean page summaries (free tier available)",
		Free:           false,
		RequiresKey:    true,
		DefaultBaseURL: "https://api.tavily.com/search",
		DocsURL:        "https://docs.tavily.com",
	}
}

func (TavilyDriver) Search(ctx context.Context, cfg Config, req Request) (*Response, error) {
	if strings.TrimSpace(cfg.APIKey) == "" {
		return nil, errors.New("tavily: api_key is required")
	}
	endpoint := strings.TrimSpace(cfg.BaseURL)
	if endpoint == "" {
		endpoint = "https://api.tavily.com/search"
	}
	depth := optionString(cfg.Options, "search_depth")
	if depth == "" {
		depth = "basic"
	}
	body := map[string]any{
		"api_key":        cfg.APIKey,
		"query":          req.Query,
		"max_results":    req.MaxResults,
		"search_depth":   depth,
		"include_answer": true,
	}
	if req.Topic != "" {
		body["topic"] = req.Topic
	}
	if req.TimeRange != "" {
		body["time_range"] = req.TimeRange
	}
	raw, err := doRequest(ctx, cfg.Timeout, http.MethodPost, endpoint, body, nil)
	if err != nil {
		return nil, err
	}
	var payload struct {
		Answer  string `json:"answer"`
		Results []struct {
			Title         string  `json:"title"`
			URL           string  `json:"url"`
			Content       string  `json:"content"`
			PublishedDate string  `json:"published_date"`
			Score         float64 `json:"score"`
		} `json:"results"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, err
	}
	results := make([]Result, 0, len(payload.Results))
	for _, item := range payload.Results {
		results = append(results, Result{
			Title:       item.Title,
			URL:         item.URL,
			Snippet:     item.Content,
			PublishedAt: item.PublishedDate,
			Source:      "tavily",
			Score:       item.Score,
		})
	}
	return &Response{Provider: "tavily", Query: req.Query, Answer: payload.Answer, Results: results}, nil
}

// BochaDriver queries Bocha (博查) AI web search API.
type BochaDriver struct{}

func (BochaDriver) Name() string { return "bocha" }

func (BochaDriver) Meta() DriverMeta {
	return DriverMeta{
		Name:           "bocha",
		Label:          "Bocha (博查)",
		Description:    "Chinese-optimized AI web search API with rich summaries",
		Free:           false,
		RequiresKey:    true,
		DefaultBaseURL: "https://api.bochaai.com/v1/web-search",
		DocsURL:        "https://open.bochaai.com",
	}
}

func (BochaDriver) Search(ctx context.Context, cfg Config, req Request) (*Response, error) {
	if strings.TrimSpace(cfg.APIKey) == "" {
		return nil, errors.New("bocha: api_key is required")
	}
	endpoint := strings.TrimSpace(cfg.BaseURL)
	if endpoint == "" {
		endpoint = "https://api.bochaai.com/v1/web-search"
	}
	body := map[string]any{
		"query":   req.Query,
		"count":   req.MaxResults,
		"summary": true,
	}
	if req.TimeRange != "" {
		body["freshness"] = req.TimeRange
	}
	raw, err := doRequest(ctx, cfg.Timeout, http.MethodPost, endpoint, body, map[string]string{
		"Authorization": "Bearer " + cfg.APIKey,
	})
	if err != nil {
		return nil, err
	}
	var payload struct {
		Data struct {
			WebPages struct {
				Value []struct {
					Name          string `json:"name"`
					URL           string `json:"url"`
					Snippet       string `json:"snippet"`
					Summary       string `json:"summary"`
					DatePublished string `json:"datePublished"`
					SiteName      string `json:"siteName"`
				} `json:"value"`
			} `json:"webPages"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, err
	}
	results := make([]Result, 0, len(payload.Data.WebPages.Value))
	for _, item := range payload.Data.WebPages.Value {
		src := item.SiteName
		if src == "" {
			src = "bocha"
		}
		results = append(results, Result{
			Title:       item.Name,
			URL:         item.URL,
			Snippet:     item.Snippet,
			Content:     item.Summary,
			PublishedAt: item.DatePublished,
			Source:      src,
		})
	}
	return &Response{Provider: "bocha", Query: req.Query, Results: results}, nil
}

// ExaDriver queries Exa's neural/semantic search API.
type ExaDriver struct{}

func (ExaDriver) Name() string { return "exa" }

func (ExaDriver) Meta() DriverMeta {
	return DriverMeta{
		Name:           "exa",
		Label:          "Exa",
		Description:    "Neural & semantic web search API designed for AI agents",
		Free:           false,
		RequiresKey:    true,
		DefaultBaseURL: "https://api.exa.ai/search",
		DocsURL:        "https://docs.exa.ai",
	}
}

func (ExaDriver) Search(ctx context.Context, cfg Config, req Request) (*Response, error) {
	if strings.TrimSpace(cfg.APIKey) == "" {
		return nil, errors.New("exa: api_key is required")
	}
	endpoint := strings.TrimSpace(cfg.BaseURL)
	if endpoint == "" {
		endpoint = "https://api.exa.ai/search"
	}
	body := map[string]any{
		"query":      req.Query,
		"numResults": req.MaxResults,
		"contents": map[string]any{
			"text": map[string]any{"maxCharacters": 1200},
		},
	}
	if searchType := optionString(cfg.Options, "type"); searchType != "" {
		body["type"] = searchType
	}
	raw, err := doRequest(ctx, cfg.Timeout, http.MethodPost, endpoint, body, map[string]string{
		"x-api-key": cfg.APIKey,
	})
	if err != nil {
		return nil, err
	}
	var payload struct {
		Results []struct {
			Title         string  `json:"title"`
			URL           string  `json:"url"`
			Text          string  `json:"text"`
			PublishedDate string  `json:"publishedDate"`
			Score         float64 `json:"score"`
		} `json:"results"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, err
	}
	results := make([]Result, 0, len(payload.Results))
	for _, item := range payload.Results {
		results = append(results, Result{
			Title:       item.Title,
			URL:         item.URL,
			Snippet:     item.Text,
			PublishedAt: item.PublishedDate,
			Source:      "exa",
			Score:       item.Score,
		})
	}
	return &Response{Provider: "exa", Query: req.Query, Results: results}, nil
}

// BingDriver queries Microsoft Azure Bing Web Search v7 API.
type BingDriver struct{}

func (BingDriver) Name() string { return "bing" }

func (BingDriver) Meta() DriverMeta {
	return DriverMeta{
		Name:           "bing",
		Label:          "Bing Search",
		Description:    "Microsoft Bing Web Search v7 API",
		Free:           false,
		RequiresKey:    true,
		DefaultBaseURL: "https://api.bing.microsoft.com/v7.0/search",
		DocsURL:        "https://learn.microsoft.com/en-us/bing/search-apis/bing-web-search/overview",
	}
}

func (BingDriver) Search(ctx context.Context, cfg Config, req Request) (*Response, error) {
	if strings.TrimSpace(cfg.APIKey) == "" {
		return nil, errors.New("bing: api_key is required")
	}
	base := strings.TrimSpace(cfg.BaseURL)
	if base == "" {
		base = "https://api.bing.microsoft.com/v7.0/search"
	}
	u, err := url.Parse(base)
	if err != nil {
		return nil, err
	}
	q := u.Query()
	q.Set("q", req.Query)
	q.Set("count", strconv.Itoa(req.MaxResults))
	if mkt := optionString(cfg.Options, "mkt"); mkt != "" {
		q.Set("mkt", mkt)
	} else if req.Language != "" {
		q.Set("setLang", req.Language)
	}
	u.RawQuery = q.Encode()

	raw, err := doRequest(ctx, cfg.Timeout, http.MethodGet, u.String(), nil, map[string]string{
		"Ocp-Apim-Subscription-Key": cfg.APIKey,
	})
	if err != nil {
		return nil, err
	}
	var payload struct {
		WebPages struct {
			Value []struct {
				Name            string `json:"name"`
				URL             string `json:"url"`
				Snippet         string `json:"snippet"`
				DateLastCrawled string `json:"dateLastCrawled"`
			} `json:"value"`
		} `json:"webPages"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, err
	}
	results := make([]Result, 0, len(payload.WebPages.Value))
	for _, item := range payload.WebPages.Value {
		results = append(results, Result{
			Title:       item.Name,
			URL:         item.URL,
			Snippet:     item.Snippet,
			PublishedAt: item.DateLastCrawled,
			Source:      "bing",
		})
	}
	return &Response{Provider: "bing", Query: req.Query, Results: results}, nil
}

// BraveDriver queries Brave Search Web API.
type BraveDriver struct{}

func (BraveDriver) Name() string { return "brave" }

func (BraveDriver) Meta() DriverMeta {
	return DriverMeta{
		Name:           "brave",
		Label:          "Brave Search",
		Description:    "Independent web search index with generous free tier",
		Free:           false,
		RequiresKey:    true,
		DefaultBaseURL: "https://api.search.brave.com/res/v1/web/search",
		DocsURL:        "https://brave.com/search/api/",
	}
}

func (BraveDriver) Search(ctx context.Context, cfg Config, req Request) (*Response, error) {
	if strings.TrimSpace(cfg.APIKey) == "" {
		return nil, errors.New("brave: api_key is required")
	}
	base := strings.TrimSpace(cfg.BaseURL)
	if base == "" {
		base = "https://api.search.brave.com/res/v1/web/search"
	}
	u, err := url.Parse(base)
	if err != nil {
		return nil, err
	}
	q := u.Query()
	q.Set("q", req.Query)
	q.Set("count", strconv.Itoa(req.MaxResults))
	u.RawQuery = q.Encode()

	raw, err := doRequest(ctx, cfg.Timeout, http.MethodGet, u.String(), nil, map[string]string{
		"Accept":               "application/json",
		"X-Subscription-Token": cfg.APIKey,
	})
	if err != nil {
		return nil, err
	}
	var payload struct {
		Web struct {
			Results []struct {
				Title       string `json:"title"`
				URL         string `json:"url"`
				Description string `json:"description"`
				Age         string `json:"age"`
			} `json:"results"`
		} `json:"web"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, err
	}
	results := make([]Result, 0, len(payload.Web.Results))
	for _, item := range payload.Web.Results {
		results = append(results, Result{
			Title:       item.Title,
			URL:         item.URL,
			Snippet:     item.Description,
			PublishedAt: item.Age,
			Source:      "brave",
		})
	}
	return &Response{Provider: "brave", Query: req.Query, Results: results}, nil
}

// SerperDriver queries Google Search via Serper.dev JSON API.
type SerperDriver struct{}

func (SerperDriver) Name() string { return "serper" }

func (SerperDriver) Meta() DriverMeta {
	return DriverMeta{
		Name:           "serper",
		Label:          "Serper (Google)",
		Description:    "Fast Google Search JSON API with free starter credits",
		Free:           false,
		RequiresKey:    true,
		DefaultBaseURL: "https://google.serper.dev/search",
		DocsURL:        "https://serper.dev",
	}
}

func (SerperDriver) Search(ctx context.Context, cfg Config, req Request) (*Response, error) {
	if strings.TrimSpace(cfg.APIKey) == "" {
		return nil, errors.New("serper: api_key is required")
	}
	endpoint := strings.TrimSpace(cfg.BaseURL)
	if endpoint == "" {
		endpoint = "https://google.serper.dev/search"
	}
	body := map[string]any{
		"q":   req.Query,
		"num": req.MaxResults,
	}
	if req.Language != "" {
		body["hl"] = req.Language
	}
	raw, err := doRequest(ctx, cfg.Timeout, http.MethodPost, endpoint, body, map[string]string{
		"X-API-KEY": cfg.APIKey,
	})
	if err != nil {
		return nil, err
	}
	var payload struct {
		AnswerBox struct {
			Answer  string `json:"answer"`
			Snippet string `json:"snippet"`
		} `json:"answerBox"`
		Organic []struct {
			Title   string `json:"title"`
			Link    string `json:"link"`
			Snippet string `json:"snippet"`
			Date    string `json:"date"`
		} `json:"organic"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, err
	}
	answer := payload.AnswerBox.Answer
	if answer == "" {
		answer = payload.AnswerBox.Snippet
	}
	results := make([]Result, 0, len(payload.Organic))
	for _, item := range payload.Organic {
		results = append(results, Result{
			Title:       item.Title,
			URL:         item.Link,
			Snippet:     item.Snippet,
			PublishedAt: item.Date,
			Source:      "serper",
		})
	}
	return &Response{Provider: "serper", Query: req.Query, Answer: answer, Results: results}, nil
}
