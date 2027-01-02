package cmsadapter

import (
	"context"
	"log/slog"
	"strings"

	"discareer.co.uk/assessment-service/internal/domain"
	"discareer.co.uk/cms"
)

// SanityAssessmentContentProvider adapts packages/cms.Client to ports.AssessmentContentProvider
// with graceful WARN-logged fallback to the embedded static catalog.
type SanityAssessmentContentProvider struct {
	client *cms.Client
	logger *slog.Logger
}

func NewSanityAssessmentContentProvider(client *cms.Client) *SanityAssessmentContentProvider {
	return &SanityAssessmentContentProvider{
		client: client,
		logger: slog.Default(),
	}
}

func (p *SanityAssessmentContentProvider) GetAssessmentQuestions(ctx context.Context) ([]domain.AssessmentQuestion, error) {
	if p.client == nil || !p.client.IsConfigured() {
		p.logger.Warn("sanity cms not configured; serving static fallback assessment questions")
		return FallbackAssessmentQuestions(), nil
	}

	raw, err := p.client.GetAssessmentQuestions(ctx)
	if err != nil {
		p.logger.Warn("sanity cms GetAssessmentQuestions failed; falling back to static questions", "err", err)
		return FallbackAssessmentQuestions(), nil
	}
	if len(raw) == 0 {
		p.logger.Warn("sanity cms returned 0 assessment questions; falling back to static questions")
		return FallbackAssessmentQuestions(), nil
	}

	out := make([]domain.AssessmentQuestion, 0, len(raw))
	for _, q := range raw {
		opts := make([]domain.AssessmentOption, 0, len(q.Options))
		for _, opt := range q.Options {
			opts = append(opts, domain.AssessmentOption{
				Key:                 opt.Key,
				Text:                opt.Text,
				DeepFocus:           opt.DeepFocus,
				SocialContact:       opt.SocialContact,
				StructurePreference: opt.StructurePreference,
				AmbiguityTolerance:  opt.AmbiguityTolerance,
				AbstractSystems:     opt.AbstractSystems,
				PeopleEmpathy:       opt.PeopleEmpathy,
			})
		}
		uiOrder := q.UIOrder
		if uiOrder == 0 {
			uiOrder = 1
		}
		out = append(out, domain.AssessmentQuestion{
			ID:       q.ID,
			Prompt:   q.Prompt,
			Category: q.Category,
			UIOrder:  uiOrder,
			Options:  opts,
		})
	}
	return out, nil
}

func (p *SanityAssessmentContentProvider) GetCareerPaths(ctx context.Context) ([]domain.CareerPathProfile, error) {
	if p.client == nil || !p.client.IsConfigured() {
		p.logger.Warn("sanity cms not configured; serving static fallback career paths")
		return FallbackCareerPaths(), nil
	}

	raw, err := p.client.GetCareerPaths(ctx)
	if err != nil {
		p.logger.Warn("sanity cms GetCareerPaths failed; falling back to static career paths", "err", err)
		return FallbackCareerPaths(), nil
	}
	if len(raw) == 0 {
		p.logger.Warn("sanity cms returned 0 career paths; falling back to static career paths")
		return FallbackCareerPaths(), nil
	}

	out := make([]domain.CareerPathProfile, 0, len(raw))
	for _, cp := range raw {
		// Guard non-pointer int64 PostgresID: only treat as valid when > 0 (Appraisal #5).
		var postgresID int64
		if cp.PostgresID > 0 {
			postgresID = cp.PostgresID
		}

		comps := make([]string, len(cp.CoreCompetencies))
		copy(comps, cp.CoreCompetencies)

		var ideal domain.TraitVector
		if cp.IdealTraitProfile != nil {
			ideal = domain.TraitVector{
				DeepFocus:           cp.IdealTraitProfile.DeepFocus,
				SocialContact:       cp.IdealTraitProfile.SocialContact,
				StructurePreference: cp.IdealTraitProfile.StructurePreference,
				AmbiguityTolerance:  cp.IdealTraitProfile.AmbiguityTolerance,
				AbstractSystems:     cp.IdealTraitProfile.AbstractSystems,
				PeopleEmpathy:       cp.IdealTraitProfile.PeopleEmpathy,
			}
		}

		out = append(out, domain.CareerPathProfile{
			ID:                cp.ID,
			PostgresID:        postgresID,
			Title:             cp.Title,
			Slug:              extractSanitySlug(cp.Slug),
			Description:       cp.Description,
			DayToDayReality:   cp.DayToDayReality,
			CoreCompetencies:  comps,
			IdealTraitProfile: ideal,
		})
	}
	return out, nil
}

func extractSanitySlug(slug map[string]any) string {
	if slug == nil {
		return ""
	}
	val, ok := slug["current"]
	if !ok || val == nil {
		return ""
	}
	s, ok := val.(string)
	if !ok {
		return ""
	}
	return strings.TrimSpace(s)
}
