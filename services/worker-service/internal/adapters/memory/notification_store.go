package memory

import (
	"context"
	"fmt"
	"sort"
	"sync"
	"time"

	"discareer.co.uk/worker-service/internal/domain"
)

// NotificationStore is a thread-safe in-memory fake for ports.InAppNotificationStore.
type NotificationStore struct {
	mu                sync.Mutex
	docs              map[string]domain.InAppNotification
	nextID            int
	markManyReadCalls int
	createCalls       int
	ListErr           error
	MarkReadErr       error
	MarkManyReadErr   error
	DeleteErr         error
	CreateErr         error
	PingErr           error
	LastLimit         int
	LastUnreadOnly    bool
	LastMarkManyIDs   []string
}

func NewNotificationStore() *NotificationStore {
	return &NotificationStore{
		docs: make(map[string]domain.InAppNotification),
	}
}

func (s *NotificationStore) Seed(n domain.InAppNotification) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.docs[n.ID] = n
}

func (s *NotificationStore) Get(id string) (domain.InAppNotification, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n, ok := s.docs[id]
	return n, ok
}

func (s *NotificationStore) Count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.docs)
}

func (s *NotificationStore) MarkManyReadCalls() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.markManyReadCalls
}

func (s *NotificationStore) CreateCalls() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.createCalls
}

func (s *NotificationStore) ListByFirebaseID(_ context.Context, firebaseID string, limit int, unreadOnly bool) ([]domain.InAppNotification, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.LastLimit = limit
	s.LastUnreadOnly = unreadOnly
	if s.ListErr != nil {
		return nil, s.ListErr
	}
	res := make([]domain.InAppNotification, 0)
	for _, n := range s.docs {
		if n.UserID != firebaseID {
			continue
		}
		if unreadOnly && n.Read {
			continue
		}
		res = append(res, n)
	}
	sort.Slice(res, func(i, j int) bool {
		var ti, tj int64
		if res[i].CreatedAt != nil {
			ti = *res[i].CreatedAt
		}
		if res[j].CreatedAt != nil {
			tj = *res[j].CreatedAt
		}
		if ti == tj {
			return res[i].ID < res[j].ID
		}
		return ti > tj
	})
	if limit > 0 && len(res) > limit {
		res = res[:limit]
	}
	return res, nil
}

func (s *NotificationStore) MarkRead(_ context.Context, notificationID, firebaseID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.MarkReadErr != nil {
		return s.MarkReadErr
	}
	n, ok := s.docs[notificationID]
	if !ok {
		return domain.ErrNotificationNotFound
	}
	if n.UserID != firebaseID {
		return domain.ErrForbidden
	}
	n.Read = true
	s.docs[notificationID] = n
	return nil
}

func (s *NotificationStore) MarkManyRead(_ context.Context, firebaseID string, notificationIDs []string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.markManyReadCalls++
	s.LastMarkManyIDs = append([]string(nil), notificationIDs...)
	if s.MarkManyReadErr != nil {
		return 0, s.MarkManyReadErr
	}
	updated := 0
	for _, id := range notificationIDs {
		n, ok := s.docs[id]
		if !ok || n.UserID != firebaseID || n.Read {
			continue
		}
		n.Read = true
		s.docs[id] = n
		updated++
	}
	return updated, nil
}

func (s *NotificationStore) Delete(_ context.Context, notificationID, firebaseID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.DeleteErr != nil {
		return s.DeleteErr
	}
	n, ok := s.docs[notificationID]
	if !ok {
		return domain.ErrNotificationNotFound
	}
	if n.UserID != firebaseID {
		return domain.ErrForbidden
	}
	delete(s.docs, notificationID)
	return nil
}

func (s *NotificationStore) Create(_ context.Context, input domain.CreateInAppInput) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.createCalls++
	if s.CreateErr != nil {
		return "", s.CreateErr
	}
	docID := domain.SanitizeIdempotencyDocID(input.IdempotencyKey)
	if docID != "" {
		if _, exists := s.docs[docID]; exists {
			return "", domain.ErrAlreadyExists
		}
	} else {
		s.nextID++
		docID = fmt.Sprintf("notif-%d", s.nextID)
	}
	now := time.Now().UTC().Unix()
	active := input.Active
	typ := input.Type
	if typ == "" {
		typ = "system"
	}
	var itemID any
	if input.RelatedItemID != nil {
		itemID = *input.RelatedItemID
	}
	s.docs[docID] = domain.InAppNotification{
		ID:                  docID,
		Title:               input.Title,
		UserID:              input.UserID,
		Type:                &typ,
		Message:             input.Message,
		Read:                false,
		CreatedAt:           &now,
		ItemID:              itemID,
		PrimaryButtonText:   input.PrimaryButtonText,
		SecondaryButtonText: input.SecondaryButtonText,
		LogoURL:             input.LogoURL,
		Active:              &active,
	}
	return docID, nil
}

func (s *NotificationStore) Ping(_ context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.PingErr
}

// TemplateProvider is a thread-safe in-memory fake for ports.NotificationTemplateProvider.
type TemplateProvider struct {
	mu        sync.Mutex
	templates map[string]*domain.NotificationTemplate
	Err       error
	Calls     int
}

func NewTemplateProvider() *TemplateProvider {
	return &TemplateProvider{
		templates: make(map[string]*domain.NotificationTemplate),
	}
}

func (p *TemplateProvider) Set(key string, tmpl *domain.NotificationTemplate) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.templates[key] = tmpl
}

func (p *TemplateProvider) GetTemplate(_ context.Context, key string) (*domain.NotificationTemplate, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.Calls++
	if p.Err != nil {
		return nil, p.Err
	}
	tmpl, ok := p.templates[key]
	if !ok {
		return nil, nil
	}
	copyTmpl := *tmpl
	return &copyTmpl, nil
}
