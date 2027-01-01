package cmsadapter

import (
	"context"
	"fmt"

	"discareer.co.uk/cms"
	"discareer.co.uk/content-service/internal/domain"
)

type SanityContentProvider struct {
	client *cms.Client
}

func NewSanityContentProvider(client *cms.Client) *SanityContentProvider {
	return &SanityContentProvider{client: client}
}

func (p *SanityContentProvider) GetArticles(ctx context.Context, page, limit int) (*domain.ArticlePage, error) {
	if p == nil || p.client == nil {
		return nil, fmt.Errorf("%w: cms client not configured", domain.ErrUpstreamUnavailable)
	}
	res, err := p.client.GetArticles(ctx, page, limit)
	if err != nil {
		return nil, fmt.Errorf("%w: sanity get articles: %v", domain.ErrUpstreamUnavailable, err)
	}
	items := make([]domain.Article, 0, len(res.Data))
	for _, a := range res.Data {
		items = append(items, domain.Article{
			ID:         a.ID,
			Attributes: a.Attributes,
		})
	}
	return &domain.ArticlePage{
		Data:      items,
		Page:      page,
		PageSize:  limit,
		PageCount: domain.ComputePageCount(res.Total, limit),
		Total:     res.Total,
	}, nil
}

func (p *SanityContentProvider) GetArticleByID(ctx context.Context, idOrSlug string) (*domain.Article, error) {
	if p == nil || p.client == nil {
		return nil, fmt.Errorf("%w: cms client not configured", domain.ErrUpstreamUnavailable)
	}
	art, err := p.client.GetArticleByID(ctx, idOrSlug)
	if err != nil {
		return nil, fmt.Errorf("%w: sanity get article: %v", domain.ErrUpstreamUnavailable, err)
	}
	if art == nil {
		return nil, nil
	}
	return &domain.Article{
		ID:         art.ID,
		Attributes: art.Attributes,
	}, nil
}

func (p *SanityContentProvider) GetTags(ctx context.Context, page, limit int) (*domain.TagPage, error) {
	if p == nil || p.client == nil {
		return nil, fmt.Errorf("%w: cms client not configured", domain.ErrUpstreamUnavailable)
	}
	res, err := p.client.GetTags(ctx, page, limit)
	if err != nil {
		return nil, fmt.Errorf("%w: sanity get tags: %v", domain.ErrUpstreamUnavailable, err)
	}
	tags := make([]domain.Tag, 0, len(res.Data))
	for _, t := range res.Data {
		tags = append(tags, domain.Tag{
			ID:          t.ID,
			DocumentID:  t.DocumentID,
			Name:        t.Name,
			Description: t.Description,
			CreatedAt:   t.CreatedAt,
			UpdatedAt:   t.UpdatedAt,
			PublishedAt: t.PublishedAt,
		})
	}
	return &domain.TagPage{
		Data:  tags,
		Total: res.Total,
	}, nil
}
