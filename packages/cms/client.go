package cms

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

const (
	defaultAPIVersion    = "2024-03-24"
	defaultDataset       = "production"
	defaultFetchTimeout  = 5 * time.Second
	defaultConfigTTL     = 5 * time.Minute
	defaultCatalogTTL    = 15 * time.Minute
	defaultContentTTL    = 1 * time.Hour
	defaultNegativeTTL   = 60 * time.Second
	defaultMaxEntries    = 256
	maxResponseBodyBytes = 5 << 20 // 5 MiB (Appraisal Finding #5)
)

type Config struct {
	ProjectID    string
	Dataset      string
	APIToken     string
	APIVersion   string
	BaseURL      string // optional override for httptest.Server tests
	HTTPClient   *http.Client
	FetchTimeout time.Duration
	ConfigTTL    time.Duration
	CatalogTTL   time.Duration
	ContentTTL   time.Duration
	NegativeTTL  time.Duration
	MaxEntries   int
	NowFn        func() time.Time
}

type Client struct {
	configured   bool
	baseURL      string
	apiToken     string
	httpClient   *http.Client
	fetchTimeout time.Duration
	configTTL    time.Duration
	catalogTTL   time.Duration
	contentTTL   time.Duration
	cache        *ttlCache
}

func NewClient(cfg Config) *Client {
	projectID := strings.TrimSpace(cfg.ProjectID)
	dataset := strings.TrimSpace(cfg.Dataset)
	if dataset == "" {
		dataset = defaultDataset
	}
	apiVersion := strings.TrimSpace(cfg.APIVersion)
	if apiVersion == "" {
		apiVersion = defaultAPIVersion
	}
	apiToken := strings.TrimSpace(cfg.APIToken)
	fetchTimeout := cfg.FetchTimeout
	if fetchTimeout <= 0 {
		fetchTimeout = defaultFetchTimeout
	}
	configTTL := cfg.ConfigTTL
	if configTTL <= 0 {
		configTTL = defaultConfigTTL
	}
	catalogTTL := cfg.CatalogTTL
	if catalogTTL <= 0 {
		catalogTTL = defaultCatalogTTL
	}
	contentTTL := cfg.ContentTTL
	if contentTTL <= 0 {
		contentTTL = defaultContentTTL
	}
	negTTL := cfg.NegativeTTL
	if negTTL <= 0 {
		negTTL = defaultNegativeTTL
	}
	maxEntries := cfg.MaxEntries
	if maxEntries <= 0 {
		maxEntries = defaultMaxEntries
	}

	httpClient := cfg.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{Timeout: fetchTimeout + time.Second}
	}

	baseURL := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	configured := baseURL != "" || projectID != ""
	if baseURL == "" && projectID != "" {
		host := fmt.Sprintf("https://%s.apicdn.sanity.io", projectID)
		if apiToken != "" {
			host = fmt.Sprintf("https://%s.api.sanity.io", projectID)
		}
		baseURL = fmt.Sprintf("%s/v%s/data/query/%s", host, apiVersion, url.PathEscape(dataset))
	}

	return &Client{
		configured:   configured,
		baseURL:      baseURL,
		apiToken:     apiToken,
		httpClient:   httpClient,
		fetchTimeout: fetchTimeout,
		configTTL:    configTTL,
		catalogTTL:   catalogTTL,
		contentTTL:   contentTTL,
		cache:        newTTLCache(maxEntries, negTTL, cfg.NowFn),
	}
}

func (c *Client) IsConfigured() bool {
	return c != nil && c.configured
}

type sanityEnvelope struct {
	Result json.RawMessage `json:"result"`
}

func (c *Client) queryRaw(ctx context.Context, cacheKey string, ttl time.Duration, groq string, params map[string]any) ([]byte, bool, error) {
	if !c.IsConfigured() {
		return nil, false, ErrNotConfigured
	}
	return c.cache.getOrFetch(ctx, cacheKey, ttl, c.fetchTimeout, func(fetchCtx context.Context) ([]byte, bool, error) {
		return c.executeGROQ(fetchCtx, groq, params)
	})
}

func (c *Client) executeGROQ(ctx context.Context, groq string, params map[string]any) ([]byte, bool, error) {
	q := url.Values{}
	q.Set("query", groq)
	if len(params) > 0 {
		keys := make([]string, 0, len(params))
		for k := range params {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			encoded, err := json.Marshal(params[k])
			if err != nil {
				return nil, false, fmt.Errorf("cms: marshal param %s: %w", k, err)
			}
			q.Set(k, string(encoded))
		}
	}

	endpoint := c.baseURL + "?" + q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, false, fmt.Errorf("cms: build request: %w", err)
	}
	if c.apiToken != "" {
		req.Header.Set("Authorization", "Bearer "+c.apiToken)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, false, fmt.Errorf("cms: query sanity: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBodyBytes+1))
	if err != nil {
		return nil, false, fmt.Errorf("cms: read sanity body: %w", err)
	}
	if len(body) > maxResponseBodyBytes {
		return nil, false, ErrResponseTooLarge
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, false, fmt.Errorf("cms: sanity HTTP %d", resp.StatusCode)
	}

	var env sanityEnvelope
	if err := json.Unmarshal(body, &env); err != nil {
		return nil, false, fmt.Errorf("cms: decode sanity envelope: %w", err)
	}
	trimmed := bytes.TrimSpace(env.Result)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, true, nil
	}
	return trimmed, false, nil
}

func (c *Client) GetAppConfig(ctx context.Context, groupName string) (*AppConfig, error) {
	const groq = `*[_type == "appConfig" && configGroup == $group][0]`
	raw, isNil, err := c.queryRaw(ctx, "appConfig:"+groupName, c.configTTL, groq, map[string]any{"$group": groupName})
	if err != nil || isNil {
		return nil, err
	}
	var out AppConfig
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("cms: decode appConfig: %w", err)
	}
	return &out, nil
}

func (c *Client) GetTierConfig(ctx context.Context, tierName string) (*TierConfig, error) {
	const groq = `*[_type == "tierConfig" && tier == $tier][0]`
	raw, isNil, err := c.queryRaw(ctx, "tierConfig:"+tierName, c.configTTL, groq, map[string]any{"$tier": tierName})
	if err != nil || isNil {
		return nil, err
	}
	var out TierConfig
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("cms: decode tierConfig: %w", err)
	}
	return &out, nil
}

func (c *Client) GetNotificationTemplate(ctx context.Context, key string) (*NotificationTemplate, error) {
	const groq = `*[_type == "notificationTemplate" && key == $key][0]`
	raw, isNil, err := c.queryRaw(ctx, "notifTemplate:"+key, c.contentTTL, groq, map[string]any{"$key": key})
	if err != nil || isNil {
		return nil, err
	}
	var rawMap map[string]any
	if err := json.Unmarshal(raw, &rawMap); err != nil {
		return nil, fmt.Errorf("cms: decode notificationTemplate: %w", err)
	}
	sanitized := make(map[string]any, len(rawMap))
	for k, v := range rawMap {
		if !strings.HasPrefix(k, "_") {
			sanitized[k] = v
		}
	}
	out := &NotificationTemplate{Raw: sanitized}
	if s, ok := sanitized["key"].(string); ok {
		out.Key = s
	}
	if s, ok := sanitized["type"].(string); ok {
		out.Type = s
	}
	if s, ok := sanitized["title"].(string); ok {
		out.Title = s
	}
	if s, ok := sanitized["body"].(string); ok {
		out.Body = s
	}
	if s, ok := sanitized["messageTemplate"].(string); ok {
		out.MessageTemplate = s
	}
	if s, ok := sanitized["primaryButtonText"].(string); ok {
		out.PrimaryButtonText = s
	}
	if s, ok := sanitized["secondaryButtonText"].(string); ok {
		out.SecondaryButtonText = s
	}
	return out, nil
}

func (c *Client) GetAssessmentQuestions(ctx context.Context) ([]AssessmentQuestion, error) {
	const groq = `*[_type == "assessmentQuestion"] | order(uiOrder asc) { _id, prompt, category, uiOrder, options[] { _key, text, deepFocus, socialContact, structurePreference, ambiguityTolerance, abstractSystems, peopleEmpathy } }`
	raw, isNil, err := c.queryRaw(ctx, "assessmentQuestions", c.catalogTTL, groq, nil)
	if err != nil || isNil {
		return nil, err
	}
	var out []AssessmentQuestion
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("cms: decode assessmentQuestions: %w", err)
	}
	return out, nil
}

func (c *Client) GetCareerPaths(ctx context.Context) ([]CareerPath, error) {
	const groq = `*[_type == "careerPath"] { _id, postgresId, title, slug, category->{_id, name, slug}, tags[]->{_id, name}, description, dayToDayReality, coreCompetencies, idealTraitProfile { deepFocus, socialContact, structurePreference, ambiguityTolerance, abstractSystems, peopleEmpathy } }`
	raw, isNil, err := c.queryRaw(ctx, "careerPaths", c.catalogTTL, groq, nil)
	if err != nil || isNil {
		return nil, err
	}
	var out []CareerPath
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("cms: decode careerPaths: %w", err)
	}
	return out, nil
}

func mapToArticle(doc map[string]any) Article {
	id, _ := doc["_id"].(string)
	if id == "" {
		id, _ = doc["id"].(string)
	}
	attrs := make(map[string]any, len(doc))
	for k, v := range doc {
		if !strings.HasPrefix(k, "_") {
			attrs[k] = v
		}
	}
	return Article{ID: id, Attributes: attrs}
}

func (c *Client) GetArticles(ctx context.Context, page, limit int) (*ArticlePage, error) {
	if page < 1 {
		page = 1
	}
	if limit < 1 {
		limit = 10
	}
	start := (page - 1) * limit
	end := start + limit
	const groq = `{ "data": *[_type == "article"] | order(_createdAt desc) [$start...$end] { ..., "category": category->, "tags": tags[]->, "seo": seo { ... } }, "total": count(*[_type == "article"]) }`
	key := fmt.Sprintf("articles:%d:%d", page, limit)
	raw, isNil, err := c.queryRaw(ctx, key, c.contentTTL, groq, map[string]any{"$start": start, "$end": end})
	if err != nil || isNil {
		return &ArticlePage{Data: []Article{}}, err
	}
	var payload struct {
		Data  []map[string]any `json:"data"`
		Total int              `json:"total"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, fmt.Errorf("cms: decode articles: %w", err)
	}
	items := make([]Article, 0, len(payload.Data))
	for _, doc := range payload.Data {
		items = append(items, mapToArticle(doc))
	}
	return &ArticlePage{Data: items, Total: payload.Total}, nil
}

func (c *Client) GetArticleByID(ctx context.Context, idOrSlug string) (*Article, error) {
	const groq = `*[_type == "article" && (_id == $id || slug.current == $id)][0] { ..., "category": category->, "tags": tags[]->, "seo": seo { ... } }`
	raw, isNil, err := c.queryRaw(ctx, "article:"+idOrSlug, c.contentTTL, groq, map[string]any{"$id": idOrSlug})
	if err != nil || isNil {
		return nil, err
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("cms: decode article: %w", err)
	}
	art := mapToArticle(doc)
	return &art, nil
}

func (c *Client) GetTags(ctx context.Context, page, limit int) (*TagPage, error) {
	if page < 1 {
		page = 1
	}
	if limit < 1 {
		limit = 20
	}
	start := (page - 1) * limit
	end := start + limit
	const groq = `{ "data": *[_type == "tag"] [$start...$end], "total": count(*[_type == "tag"]) }`
	key := fmt.Sprintf("tags:%d:%d", page, limit)
	raw, isNil, err := c.queryRaw(ctx, key, c.contentTTL, groq, map[string]any{"$start": start, "$end": end})
	if err != nil || isNil {
		return &TagPage{Data: []Tag{}}, err
	}
	var payload struct {
		Data  []map[string]any `json:"data"`
		Total int              `json:"total"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, fmt.Errorf("cms: decode tags: %w", err)
	}
	tags := make([]Tag, 0, len(payload.Data))
	for idx, item := range payload.Data {
		docID, _ := item["_id"].(string)
		name, _ := item["name"].(string)
		createdAt, _ := item["_createdAt"].(string)
		updatedAt, _ := item["_updatedAt"].(string)
		var desc *string
		if d, ok := item["description"].(string); ok {
			desc = &d
		}
		tags = append(tags, Tag{
			ID:          start + idx + 1,
			DocumentID:  docID,
			Name:        name,
			Description: desc,
			CreatedAt:   createdAt,
			UpdatedAt:   updatedAt,
			PublishedAt: createdAt,
		})
	}
	return &TagPage{Data: tags, Total: payload.Total}, nil
}

func (c *Client) GetLegalPage(ctx context.Context, slug string) (*LegalPage, error) {
	const groq = `*[_type == "legalPage" && slug.current == $slug][0]`
	raw, isNil, err := c.queryRaw(ctx, "legalPage:"+slug, c.contentTTL, groq, map[string]any{"$slug": slug})
	if err != nil || isNil {
		return nil, err
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("cms: decode legalPage: %w", err)
	}
	art := mapToArticle(doc)
	return &LegalPage{ID: art.ID, Attributes: art.Attributes}, nil
}
