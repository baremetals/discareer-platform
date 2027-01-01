package cmsadapter

import (
	"context"

	"discareer.co.uk/cms"
	"discareer.co.uk/worker-service/internal/domain"
)

type SanityTemplateProvider struct {
	client *cms.Client
}

func NewSanityTemplateProvider(client *cms.Client) *SanityTemplateProvider {
	return &SanityTemplateProvider{client: client}
}

func (p *SanityTemplateProvider) GetTemplate(ctx context.Context, key string) (*domain.NotificationTemplate, error) {
	if p == nil || p.client == nil {
		return nil, cms.ErrNotConfigured
	}
	tmpl, err := p.client.GetNotificationTemplate(ctx, key)
	if err != nil {
		return nil, err
	}
	if tmpl == nil {
		return nil, nil
	}
	msgTemplate := tmpl.MessageTemplate
	if msgTemplate == "" {
		msgTemplate = tmpl.Body
	}
	return &domain.NotificationTemplate{
		Key:                 tmpl.Key,
		Type:                tmpl.Type,
		Title:               tmpl.Title,
		MessageTemplate:     msgTemplate,
		PrimaryButtonText:   tmpl.PrimaryButtonText,
		SecondaryButtonText: tmpl.SecondaryButtonText,
	}, nil
}
