package memory

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"discareer.co.uk/assessment-service/internal/domain"
	"discareer.co.uk/events"
)

// Repo is a thread-safe in-memory fake implementing ports.AssessmentRepository.
type Repo struct {
	mu           sync.Mutex
	sessions     map[int64][]domain.AssessmentSession
	legacyResps  map[int64][]domain.LegacyUserResponse
	legacyScores map[int64]struct {
		sessionID string
		rows      []domain.LegacyCareerPathScore
	}

	ErrCreate, ErrGetLatestSession, ErrGetSessionByID          error
	ErrCompleteWithAI, ErrCompleteFallback, ErrTransitionStale error
	ErrGetLegacyResps, ErrGetLegacyScores                      error
	ForceFallbackNotUpdated                                    bool
	OnTransitionStale                                          func()
}

func NewRepo() *Repo {
	return &Repo{
		sessions:    make(map[int64][]domain.AssessmentSession),
		legacyResps: make(map[int64][]domain.LegacyUserResponse),
		legacyScores: make(map[int64]struct {
			sessionID string
			rows      []domain.LegacyCareerPathScore
		}),
	}
}

func (r *Repo) CreateSession(_ context.Context, session domain.AssessmentSession) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ErrCreate != nil {
		return r.ErrCreate
	}
	r.sessions[session.UserID] = append(r.sessions[session.UserID], cloneSession(session))
	return nil
}

func (r *Repo) GetLatestSessionByUserID(_ context.Context, userID int64) (*domain.AssessmentSession, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ErrGetLatestSession != nil {
		return nil, r.ErrGetLatestSession
	}
	list := r.sessions[userID]
	if len(list) == 0 {
		return nil, nil
	}
	latest := list[0]
	for _, s := range list[1:] {
		if s.CreatedAt.After(latest.CreatedAt) || (s.CreatedAt.Equal(latest.CreatedAt) && s.SessionID > latest.SessionID) {
			latest = s
		}
	}
	cp := cloneSession(latest)
	return &cp, nil
}

func (r *Repo) GetSessionByID(_ context.Context, sessionID string) (*domain.AssessmentSession, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ErrGetSessionByID != nil {
		return nil, r.ErrGetSessionByID
	}
	if s := r.findLocked(sessionID); s != nil {
		cp := cloneSession(*s)
		return &cp, nil
	}
	return nil, nil
}

func (r *Repo) CompleteSessionWithAI(_ context.Context, sessionID, aiJobID string, results []domain.CareerMatchDualScore, updatedAt time.Time) (bool, error) {
	return r.updateSession(sessionID, aiJobID, true, results, updatedAt)
}

func (r *Repo) CompleteSessionFallback(_ context.Context, sessionID, aiJobID string, updatedAt time.Time) (bool, error) {
	return r.updateSession(sessionID, aiJobID, false, nil, updatedAt)
}

func (r *Repo) updateSession(sessionID, aiJobID string, enriched bool, results []domain.CareerMatchDualScore, updatedAt time.Time) (bool, error) {
	if strings.TrimSpace(aiJobID) == "" {
		return false, fmt.Errorf("%w: ai_job_id is required", domain.ErrInvalidInput)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if enriched && r.ErrCompleteWithAI != nil {
		return false, r.ErrCompleteWithAI
	}
	if !enriched && r.ErrCompleteFallback != nil {
		return false, r.ErrCompleteFallback
	}
	if !enriched && r.ForceFallbackNotUpdated {
		return false, nil
	}
	if s := r.findLocked(sessionID); s != nil && s.Status == domain.StatusEvaluating && s.AIJobID != "" && s.AIJobID == aiJobID {
		s.Status, s.IsAIEnriched, s.UpdatedAt = domain.StatusCompleted, enriched, updatedAt.UTC()
		if results != nil {
			s.Results = cloneResults(results)
		}
		return true, nil
	}
	return false, nil
}

func (r *Repo) TransitionStaleEvaluating(_ context.Context, sessionID string, staleBefore, updatedAt time.Time) (bool, error) {
	r.mu.Lock()
	hook := r.OnTransitionStale
	r.mu.Unlock()
	if hook != nil {
		hook()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ErrTransitionStale != nil {
		return false, r.ErrTransitionStale
	}
	if s := r.findLocked(sessionID); s != nil && s.Status == domain.StatusEvaluating && !s.UpdatedAt.After(staleBefore) {
		s.Status, s.IsAIEnriched, s.UpdatedAt = domain.StatusCompleted, false, updatedAt.UTC()
		return true, nil
	}
	return false, nil
}

func (r *Repo) findLocked(sessionID string) *domain.AssessmentSession {
	for _, list := range r.sessions {
		for i := range list {
			if list[i].SessionID == sessionID {
				return &list[i]
			}
		}
	}
	return nil
}

func cloneSession(s domain.AssessmentSession) domain.AssessmentSession {
	s.SelectedInterests = append([]string{}, s.SelectedInterests...)
	s.SelectedCareerPaths = append([]string{}, s.SelectedCareerPaths...)
	s.UserAnswers = append([]domain.UserAnswerRecord{}, s.UserAnswers...)
	s.Results = cloneResults(s.Results)
	return s
}

func cloneResults(in []domain.CareerMatchDualScore) []domain.CareerMatchDualScore {
	out := make([]domain.CareerMatchDualScore, len(in))
	for i, m := range in {
		m.CoreCompetencies = append([]string{}, m.CoreCompetencies...)
		m.InherentStrengths = append([]string{}, m.InherentStrengths...)
		m.WorkStyleGaps = append([]string{}, m.WorkStyleGaps...)
		m.BridgeRoadmap = append([]domain.BridgeRoadmapAction{}, m.BridgeRoadmap...)
		out[i] = m
	}
	return out
}

func (r *Repo) SeedLegacyResponses(userID int64, resps []domain.LegacyUserResponse) {
	r.mu.Lock()
	defer r.mu.Unlock()
	cp := make([]domain.LegacyUserResponse, len(resps))
	copy(cp, resps)
	r.legacyResps[userID] = cp
}

func (r *Repo) GetLatestLegacyResponses(_ context.Context, userID int64) ([]domain.LegacyUserResponse, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ErrGetLegacyResps != nil {
		return nil, r.ErrGetLegacyResps
	}
	resps := r.legacyResps[userID]
	if len(resps) == 0 {
		return nil, nil
	}
	cp := make([]domain.LegacyUserResponse, len(resps))
	copy(cp, resps)
	return cp, nil
}

func (r *Repo) SeedLegacyCareerScores(userID int64, sessionID string, rows []domain.LegacyCareerPathScore) {
	r.mu.Lock()
	defer r.mu.Unlock()
	cp := make([]domain.LegacyCareerPathScore, len(rows))
	copy(cp, rows)
	r.legacyScores[userID] = struct {
		sessionID string
		rows      []domain.LegacyCareerPathScore
	}{
		sessionID: sessionID,
		rows:      cp,
	}
}

func (r *Repo) GetLatestLegacyCareerScores(_ context.Context, userID int64) (string, []domain.LegacyCareerPathScore, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ErrGetLegacyScores != nil {
		return "", nil, r.ErrGetLegacyScores
	}
	entry, ok := r.legacyScores[userID]
	if !ok || len(entry.rows) == 0 {
		return "", nil, nil
	}
	cp := make([]domain.LegacyCareerPathScore, len(entry.rows))
	copy(cp, entry.rows)
	return entry.sessionID, cp, nil
}

func (r *Repo) SessionCount(userID int64) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.sessions[userID])
}

// ContentProvider is a thread-safe in-memory fake implementing ports.AssessmentContentProvider.
type ContentProvider struct {
	mu          sync.Mutex
	questions   []domain.AssessmentQuestion
	careerPaths []domain.CareerPathProfile
	ErrCMS      error
}

func NewContentProvider(questions []domain.AssessmentQuestion, careerPaths []domain.CareerPathProfile) *ContentProvider {
	return &ContentProvider{
		questions:   questions,
		careerPaths: careerPaths,
	}
}

func (c *ContentProvider) GetAssessmentQuestions(_ context.Context) ([]domain.AssessmentQuestion, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ErrCMS != nil {
		return nil, c.ErrCMS
	}
	out := make([]domain.AssessmentQuestion, len(c.questions))
	copy(out, c.questions)
	return out, nil
}

func (c *ContentProvider) GetCareerPaths(_ context.Context) ([]domain.CareerPathProfile, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ErrCMS != nil {
		return nil, c.ErrCMS
	}
	out := make([]domain.CareerPathProfile, len(c.careerPaths))
	copy(out, c.careerPaths)
	return out, nil
}

// UserDirectory is a thread-safe in-memory fake implementing ports.UserDirectory.
type UserDirectory struct {
	mu          sync.Mutex
	users       map[string]*domain.UserRef
	ErrUpstream error
}

func NewUserDirectory() *UserDirectory {
	return &UserDirectory{
		users: make(map[string]*domain.UserRef),
	}
}

func (u *UserDirectory) Put(ref domain.UserRef) {
	u.mu.Lock()
	defer u.mu.Unlock()
	cp := ref
	u.users[ref.FirebaseID] = &cp
}

func (u *UserDirectory) GetUserByFirebaseID(_ context.Context, firebaseID string) (*domain.UserRef, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.ErrUpstream != nil {
		return nil, u.ErrUpstream
	}
	ref, ok := u.users[firebaseID]
	if !ok {
		return nil, domain.ErrUserNotFound
	}
	cp := *ref
	return &cp, nil
}

// EventPublisher is a thread-safe in-memory fake implementing ports.EventPublisher.
type EventPublisher struct {
	mu                 sync.Mutex
	CompletionEvents   []events.UserCompletionUpdated
	NotificationEvents []events.InAppNotificationRequested
	LastPublishCtxErr  error
	ErrCompletion      error
	ErrNotification    error
}

func NewEventPublisher() *EventPublisher {
	return &EventPublisher{}
}

func (p *EventPublisher) PublishUserCompletionUpdated(ctx context.Context, evt events.UserCompletionUpdated) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.LastPublishCtxErr = ctx.Err()
	if p.ErrCompletion != nil {
		return p.ErrCompletion
	}
	p.CompletionEvents = append(p.CompletionEvents, evt)
	return nil
}

func (p *EventPublisher) PublishInAppNotificationRequested(ctx context.Context, evt events.InAppNotificationRequested) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.LastPublishCtxErr = ctx.Err()
	if p.ErrNotification != nil {
		return p.ErrNotification
	}
	p.NotificationEvents = append(p.NotificationEvents, evt)
	return nil
}

func (p *EventPublisher) Snapshot() ([]events.UserCompletionUpdated, []events.InAppNotificationRequested) {
	p.mu.Lock()
	defer p.mu.Unlock()
	c := make([]events.UserCompletionUpdated, len(p.CompletionEvents))
	copy(c, p.CompletionEvents)
	n := make([]events.InAppNotificationRequested, len(p.NotificationEvents))
	copy(n, p.NotificationEvents)
	return c, n
}

// AIJobEnqueuer is a thread-safe in-memory fake implementing ports.AIJobEnqueuer.
type AIJobEnqueuer struct {
	mu         sync.Mutex
	Jobs       []domain.Score2JobInput
	LastCtxErr error
	ErrEnqueue error
}

func NewAIJobEnqueuer() *AIJobEnqueuer {
	return &AIJobEnqueuer{}
}

func (e *AIJobEnqueuer) EnqueueScore2Job(ctx context.Context, job domain.Score2JobInput) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.LastCtxErr = ctx.Err()
	if e.ErrEnqueue != nil {
		return e.ErrEnqueue
	}
	e.Jobs = append(e.Jobs, job)
	return nil
}

func (e *AIJobEnqueuer) Snapshot() []domain.Score2JobInput {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([]domain.Score2JobInput, len(e.Jobs))
	copy(out, e.Jobs)
	return out
}
