package httpadapter

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"discareer.co.uk/assessment-service/internal/application"
	"discareer.co.uk/assessment-service/internal/domain"
)

const firebaseUIDHeader = "X-User-Firebase-UID"

type AssessmentHandler struct {
	svc *application.AssessmentService
}

func NewAssessmentHandler(svc *application.AssessmentService) *AssessmentHandler {
	return &AssessmentHandler{svc: svc}
}

func (h *AssessmentHandler) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/assessment/questions", withRouteTimeout(crudRouteTimeout, h.getQuestions))
	mux.HandleFunc("POST /api/assessment/submit", withRouteTimeout(crudRouteTimeout, h.submitAssessment))
	mux.HandleFunc("GET /api/assessment/latest-assessment", withRouteTimeout(crudRouteTimeout, h.getLatestAssessment))
	mux.HandleFunc("GET /api/users/me/career-paths", withRouteTimeout(crudRouteTimeout, h.getUserCareerPaths))
	mux.HandleFunc("GET /api/users/me/all-career-paths", withRouteTimeout(crudRouteTimeout, h.getAllUserCareerPaths))
}

// stringOrInt decodes JSON string or integer questionId values and rejects float/bool/null/object/array.
type stringOrInt string

func (s *stringOrInt) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return errors.New("questionId must be a string or integer")
	}
	if trimmed[0] == '"' {
		var str string
		if err := json.Unmarshal(trimmed, &str); err != nil {
			return err
		}
		*s = stringOrInt(str)
		return nil
	}
	var num int64
	if err := json.Unmarshal(trimmed, &num); err != nil {
		return fmt.Errorf("questionId must be a string or integer: %w", err)
	}
	*s = stringOrInt(strconv.FormatInt(num, 10))
	return nil
}

type submitAnswerDTO struct {
	QuestionIDCamel           *stringOrInt `json:"questionId"`
	QuestionIDSnake           *stringOrInt `json:"question_id"`
	SelectedResponseTextCamel string       `json:"selectedResponseText"`
	SelectedResponseTextSnake string       `json:"selected_response_text"`
	SelectedOptionKeyCamel    string       `json:"selectedOptionKey"`
	SelectedOptionKeySnake    string       `json:"selected_option_key"`
}

type submitRequestDTO struct {
	SelectedCareerPathsCamel []string          `json:"selectedCareerPaths"`
	SelectedCareerPathsSnake []string          `json:"selected_career_paths"`
	SelectedInterestsCamel   []string          `json:"selectedInterests"`
	SelectedInterestsSnake   []string          `json:"selected_interests"`
	Responses                []submitAnswerDTO `json:"responses"`
}

type questionOptionResponseDTO struct {
	Key                 string  `json:"key"`
	Text                string  `json:"text"`
	DeepFocus           float64 `json:"deepFocus"`
	SocialContact       float64 `json:"socialContact"`
	StructurePreference float64 `json:"structurePreference"`
	AmbiguityTolerance  float64 `json:"ambiguityTolerance"`
	AbstractSystems     float64 `json:"abstractSystems"`
	PeopleEmpathy       float64 `json:"peopleEmpathy"`
}

type questionResponseDTO struct {
	ID       string                      `json:"id"`
	Prompt   string                      `json:"prompt"`
	Category string                      `json:"category"`
	UIOrder  int                         `json:"uiOrder"`
	Options  []questionOptionResponseDTO `json:"options"`
}

type answerRecordDTO struct {
	QuestionID           string `json:"questionId"`
	SelectedResponseText string `json:"selectedResponseText"`
	SelectedOptionKey    string `json:"selectedOptionKey"`
}

type bridgeRoadmapDTO struct {
	ActionType         string `json:"actionType"`
	Title              string `json:"title"`
	Description        string `json:"description"`
	EstimatedTimeframe string `json:"estimatedTimeframe"`
}

type careerMatchDualScoreDTO struct {
	CareerPathID             any                `json:"careerPathId"`
	CareerPathTitle          string             `json:"careerPathTitle"`
	CareerPathSlug           string             `json:"careerPathSlug"`
	Description              string             `json:"description"`
	DayToDayReality          string             `json:"dayToDayReality"`
	CoreCompetencies         []string           `json:"coreCompetencies"`
	WorkStyleFitScore        float64            `json:"workStyleFitScore"`
	TransitionReadinessScore float64            `json:"transitionReadinessScore"`
	WorkStyleAlignmentTag    string             `json:"workStyleAlignmentTag"`
	InherentStrengths        []string           `json:"inherentStrengths"`
	WorkStyleGaps            []string           `json:"workStyleGaps"`
	BridgeRoadmap            []bridgeRoadmapDTO `json:"bridgeRoadmap"`
	AdvisorRationale         string             `json:"advisorRationale"`
	IsUserSelected           bool               `json:"isUserSelected"`
}

type submitSessionResponseDTO struct {
	SessionID           string                    `json:"sessionId"`
	UserID              string                    `json:"userId"`
	CreatedAt           string                    `json:"createdAt"`
	Status              string                    `json:"status"`
	IsAIEnriched        bool                      `json:"isAiEnriched"`
	SelectedInterests   []string                  `json:"selectedInterests"`
	SelectedCareerPaths []string                  `json:"selectedCareerPaths"`
	UserAnswers         []answerRecordDTO         `json:"userAnswers"`
	Results             []careerMatchDualScoreDTO `json:"results"`
	UpdatedAt           string                    `json:"updatedAt"`
}

type recommendedPathAliasDTO struct {
	CareerPathID          any     `json:"careerPathId"`
	CareerPathName        string  `json:"careerPathName"`
	CareerPathDescription string  `json:"careerPathDescription"`
	DynamicScore          float64 `json:"dynamicScore"`
	FinalScore            float64 `json:"finalScore"`
	PercentageScore       float64 `json:"percentageScore"`
}

type latestSessionResponseDTO struct {
	SessionID           string                    `json:"sessionId"`
	UserID              string                    `json:"userId"`
	CreatedAt           string                    `json:"createdAt"`
	Status              string                    `json:"status"`
	IsAIEnriched        bool                      `json:"isAiEnriched"`
	SelectedInterests   []string                  `json:"selectedInterests"`
	SelectedCareerPaths []string                  `json:"selectedCareerPaths"`
	UserAnswers         []answerRecordDTO         `json:"userAnswers"`
	Results             []careerMatchDualScoreDTO `json:"results"`
	UpdatedAt           string                    `json:"updatedAt"`
	AssessmentSessionID string                    `json:"assessmentSessionId"`
	RecommendedPaths    []recommendedPathAliasDTO `json:"recommendedPaths"`
	UserSelectedPaths   []recommendedPathAliasDTO `json:"userSelectedPaths"`
}

type legacyUserResponseItemDTO struct {
	ID                    int64   `json:"id"`
	QuestionID            int64   `json:"questionId"`
	AssessmentSessionID   string  `json:"assessmentSessionId"`
	SelectedResponseText  string  `json:"selectedResponseText"`
	SelectedResponseScore float64 `json:"selectedResponseScore"`
	CreatedAt             int64   `json:"createdAt"`
}

type legacyResponsesFallbackDTO struct {
	UserID              int64                       `json:"userId"`
	SelectedInterests   []string                    `json:"selectedInterests"`
	SelectedCareerPaths []string                    `json:"selectedCareerPaths"`
	Responses           []legacyUserResponseItemDTO `json:"responses"`
}

type matchDetailFactorDTO struct {
	AttributeName       string   `json:"attributeName"`
	Status              string   `json:"status"`
	UserScore           int      `json:"userScore"`
	RequiredThreshold   *int     `json:"requiredThreshold"`
	ContributionToScore *float64 `json:"contributionToScore"`
}

type careerPathMatchOutputDTO struct {
	CareerPathID          int64                  `json:"careerPathId"`
	CareerPathName        string                 `json:"careerPathName"`
	CareerPathDescription string                 `json:"careerPathDescription"`
	FinalScore            float64                `json:"finalScore"`
	DynamicScore          float64                `json:"dynamicScore"`
	PercentageScore       float64                `json:"percentageScore"`
	CriticalThresholdsMet bool                   `json:"criticalThresholdsMet"`
	MatchDetails          []matchDetailFactorDTO `json:"matchDetails"`
}

type legacyMatchingResultDTO struct {
	AssessmentSessionID string                     `json:"assessmentSessionId"`
	RecommendedPaths    []careerPathMatchOutputDTO `json:"recommendedPaths"`
	UserSelectedPaths   []careerPathMatchOutputDTO `json:"userSelectedPaths"`
	CreatedAt           int64                      `json:"createdAt"`
}

func (h *AssessmentHandler) getQuestions(w http.ResponseWriter, r *http.Request) {
	questions, err := h.svc.GetQuestions(r.Context())
	if err != nil {
		h.writeDomainError(w, err)
		return
	}

	out := make([]questionResponseDTO, 0, len(questions))
	for _, q := range questions {
		opts := make([]questionOptionResponseDTO, 0, len(q.Options))
		for _, opt := range q.Options {
			opts = append(opts, questionOptionResponseDTO{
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
		out = append(out, questionResponseDTO{
			ID:       q.ID,
			Prompt:   q.Prompt,
			Category: q.Category,
			UIOrder:  q.UIOrder,
			Options:  opts,
		})
	}
	writeCustomResponse(w, http.StatusOK, "Assessment questions retrieved successfully.", out)
}

func (h *AssessmentHandler) submitAssessment(w http.ResponseWriter, r *http.Request) {
	firebaseUID := strings.TrimSpace(r.Header.Get(firebaseUIDHeader))
	if firebaseUID == "" {
		writeError(w, http.StatusUnauthorized, "Missing authenticated user header")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxSubmitBodyBytes)
	dec := json.NewDecoder(r.Body)

	var req submitRequestDTO
	if err := dec.Decode(&req); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeError(w, http.StatusRequestEntityTooLarge, "Request body exceeds 64 KiB limit")
			return
		}
		writeError(w, http.StatusBadRequest, "Invalid JSON request body")
		return
	}
	// Reject trailing garbage after the JSON object.
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		writeError(w, http.StatusBadRequest, "Invalid JSON request body")
		return
	}

	selectedPaths := req.SelectedCareerPathsCamel
	if len(selectedPaths) == 0 && len(req.SelectedCareerPathsSnake) > 0 {
		selectedPaths = req.SelectedCareerPathsSnake
	}
	selectedInterests := req.SelectedInterestsCamel
	if len(selectedInterests) == 0 && len(req.SelectedInterestsSnake) > 0 {
		selectedInterests = req.SelectedInterestsSnake
	}

	responses := make([]domain.UserAnswerInput, 0, len(req.Responses))
	for _, item := range req.Responses {
		qID := ""
		if item.QuestionIDCamel != nil {
			qID = string(*item.QuestionIDCamel)
		} else if item.QuestionIDSnake != nil {
			qID = string(*item.QuestionIDSnake)
		}
		respText := item.SelectedResponseTextCamel
		if respText == "" {
			respText = item.SelectedResponseTextSnake
		}
		optKey := item.SelectedOptionKeyCamel
		if optKey == "" {
			optKey = item.SelectedOptionKeySnake
		}
		if strings.TrimSpace(optKey) == "" {
			optKey = strings.TrimSpace(respText)
		}
		responses = append(responses, domain.UserAnswerInput{
			QuestionID:           qID,
			SelectedResponseText: respText,
			SelectedOptionKey:    optKey,
		})
	}

	session, err := h.svc.SubmitAssessment(r.Context(), firebaseUID, domain.SubmitAssessmentInput{
		SelectedCareerPaths: selectedPaths,
		SelectedInterests:   selectedInterests,
		Responses:           responses,
	})
	if err != nil {
		h.writeDomainError(w, err)
		return
	}

	writeCustomResponse(
		w,
		http.StatusCreated,
		"Assessment submitted successfully. Dual-score evaluation complete.",
		mapSubmitSessionDTO(session),
	)
}

func (h *AssessmentHandler) getLatestAssessment(w http.ResponseWriter, r *http.Request) {
	firebaseUID := strings.TrimSpace(r.Header.Get(firebaseUIDHeader))
	if firebaseUID == "" {
		writeError(w, http.StatusUnauthorized, "Missing authenticated user header")
		return
	}

	view, err := h.svc.GetLatestAssessment(r.Context(), firebaseUID)
	if err != nil {
		h.writeDomainError(w, err)
		return
	}

	if view.Session != nil {
		aliases := domain.BuildRecommendedPathAliases(view.Session.Results, true)
		writeCustomResponse(
			w,
			http.StatusOK,
			"Latest assessment session retrieved successfully.",
			mapLatestSessionDTO(view.Session, aliases),
		)
		return
	}

	if len(view.LegacyResponses) > 0 {
		items := make([]legacyUserResponseItemDTO, 0, len(view.LegacyResponses))
		for _, resp := range view.LegacyResponses {
			items = append(items, legacyUserResponseItemDTO{
				ID:                    resp.ID,
				QuestionID:            resp.QuestionID,
				AssessmentSessionID:   resp.AssessmentSessionID,
				SelectedResponseText:  resp.SelectedResponseText,
				SelectedResponseScore: resp.SelectedResponseScore,
				CreatedAt:             resp.CreatedAt,
			})
		}
		// Exact parity with legacy ResponseMessages.GENERIC_RESPONSE (Appraisal #1).
		writeCustomResponse(w, http.StatusOK, "Operation successful", legacyResponsesFallbackDTO{
			UserID:              view.LegacyUserID,
			SelectedInterests:   []string{},
			SelectedCareerPaths: []string{},
			Responses:           items,
		})
		return
	}

	writeCustomResponse(w, http.StatusOK, "No assessment sessions found.", nil)
}

func (h *AssessmentHandler) getUserCareerPaths(w http.ResponseWriter, r *http.Request) {
	firebaseUID := strings.TrimSpace(r.Header.Get(firebaseUIDHeader))
	if firebaseUID == "" {
		writeError(w, http.StatusUnauthorized, "Missing authenticated user header")
		return
	}

	sendAll, ok := parseSendAllParam(r.URL.Query().Get("send_all"))
	if !ok {
		writeError(w, http.StatusUnprocessableEntity, "Invalid send_all query parameter; expected true, false, 1, or 0")
		return
	}

	h.serveUserCareerPaths(w, r, firebaseUID, sendAll)
}

func (h *AssessmentHandler) getAllUserCareerPaths(w http.ResponseWriter, r *http.Request) {
	firebaseUID := strings.TrimSpace(r.Header.Get(firebaseUIDHeader))
	if firebaseUID == "" {
		writeError(w, http.StatusUnauthorized, "Missing authenticated user header")
		return
	}

	h.serveUserCareerPaths(w, r, firebaseUID, true)
}

func (h *AssessmentHandler) serveUserCareerPaths(w http.ResponseWriter, r *http.Request, firebaseUID string, sendAll bool) {
	view, err := h.svc.GetUserCareerPaths(r.Context(), firebaseUID, sendAll)
	if err != nil {
		h.writeDomainError(w, err)
		return
	}

	if view.Session != nil {
		writeCustomResponse(
			w,
			http.StatusOK,
			"Latest assessment responses fetched successfully.",
			mapLatestSessionDTO(view.Session, view.RecommendedPaths),
		)
		return
	}

	if view.LegacyResult != nil {
		writeCustomResponse(
			w,
			http.StatusOK,
			"Latest assessment responses fetched successfully.",
			mapLegacyMatchingResultDTO(view.LegacyResult),
		)
		return
	}

	writeCustomResponse(w, http.StatusOK, "No assessment results found for this user.", []any{})
}

func parseSendAllParam(raw string) (bool, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "false", "0":
		return false, true
	case "true", "1":
		return true, true
	default:
		return false, false
	}
}

func (h *AssessmentHandler) writeDomainError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, domain.ErrInvalidInput):
		writeError(w, http.StatusUnprocessableEntity, err.Error())
	case errors.Is(err, domain.ErrUserNotFound):
		writeError(w, http.StatusNotFound, "User not found")
	case errors.Is(err, domain.ErrUpstreamUnavailable):
		writeError(w, http.StatusBadGateway, "Upstream user directory unavailable")
	default:
		writeError(w, http.StatusInternalServerError, "Internal server error")
	}
}

func mapSubmitSessionDTO(s *domain.AssessmentSession) submitSessionResponseDTO {
	return submitSessionResponseDTO{
		SessionID:           s.SessionID,
		UserID:              s.FirebaseID,
		CreatedAt:           s.CreatedAt.UTC().Format(time.RFC3339),
		Status:              s.Status,
		IsAIEnriched:        s.IsAIEnriched,
		SelectedInterests:   nonNilStrings(s.SelectedInterests),
		SelectedCareerPaths: nonNilStrings(s.SelectedCareerPaths),
		UserAnswers:         mapAnswerRecordsDTO(s.UserAnswers),
		Results:             mapCareerMatchesDTO(s.Results),
		UpdatedAt:           s.UpdatedAt.UTC().Format(time.RFC3339),
	}
}

func mapLatestSessionDTO(s *domain.AssessmentSession, aliases []domain.RecommendedPathAlias) latestSessionResponseDTO {
	rec := make([]recommendedPathAliasDTO, 0, len(aliases))
	for _, a := range aliases {
		rec = append(rec, recommendedPathAliasDTO{
			CareerPathID:          a.CareerPathID,
			CareerPathName:        a.CareerPathName,
			CareerPathDescription: a.CareerPathDescription,
			DynamicScore:          a.DynamicScore,
			FinalScore:            a.FinalScore,
			PercentageScore:       a.PercentageScore,
		})
	}
	return latestSessionResponseDTO{
		SessionID:           s.SessionID,
		UserID:              s.FirebaseID,
		CreatedAt:           s.CreatedAt.UTC().Format(time.RFC3339),
		Status:              s.Status,
		IsAIEnriched:        s.IsAIEnriched,
		SelectedInterests:   nonNilStrings(s.SelectedInterests),
		SelectedCareerPaths: nonNilStrings(s.SelectedCareerPaths),
		UserAnswers:         mapAnswerRecordsDTO(s.UserAnswers),
		Results:             mapCareerMatchesDTO(s.Results),
		UpdatedAt:           s.UpdatedAt.UTC().Format(time.RFC3339),
		AssessmentSessionID: s.SessionID,
		RecommendedPaths:    rec,
		UserSelectedPaths:   []recommendedPathAliasDTO{},
	}
}

func mapAnswerRecordsDTO(records []domain.UserAnswerRecord) []answerRecordDTO {
	out := make([]answerRecordDTO, 0, len(records))
	for _, r := range records {
		out = append(out, answerRecordDTO{
			QuestionID:           r.QuestionID,
			SelectedResponseText: r.SelectedResponseText,
			SelectedOptionKey:    r.SelectedOptionKey,
		})
	}
	return out
}

func mapCareerMatchesDTO(matches []domain.CareerMatchDualScore) []careerMatchDualScoreDTO {
	out := make([]careerMatchDualScoreDTO, 0, len(matches))
	for _, m := range matches {
		roadmap := make([]bridgeRoadmapDTO, 0, len(m.BridgeRoadmap))
		for _, step := range m.BridgeRoadmap {
			roadmap = append(roadmap, bridgeRoadmapDTO{
				ActionType:         step.ActionType,
				Title:              step.Title,
				Description:        step.Description,
				EstimatedTimeframe: step.EstimatedTimeframe,
			})
		}
		out = append(out, careerMatchDualScoreDTO{
			CareerPathID:             m.CareerPathID,
			CareerPathTitle:          m.CareerPathTitle,
			CareerPathSlug:           m.CareerPathSlug,
			Description:              m.Description,
			DayToDayReality:          m.DayToDayReality,
			CoreCompetencies:         nonNilStrings(m.CoreCompetencies),
			WorkStyleFitScore:        m.WorkStyleFitScore,
			TransitionReadinessScore: m.TransitionReadinessScore,
			WorkStyleAlignmentTag:    m.WorkStyleAlignmentTag,
			InherentStrengths:        nonNilStrings(m.InherentStrengths),
			WorkStyleGaps:            nonNilStrings(m.WorkStyleGaps),
			BridgeRoadmap:            roadmap,
			AdvisorRationale:         m.AdvisorRationale,
			IsUserSelected:           m.IsUserSelected,
		})
	}
	return out
}

func mapLegacyMatchingResultDTO(res *domain.LegacyMatchingResult) legacyMatchingResultDTO {
	rec := make([]careerPathMatchOutputDTO, 0, len(res.RecommendedPaths))
	for _, p := range res.RecommendedPaths {
		rec = append(rec, mapCareerPathMatchOutputDTO(p))
	}
	sel := make([]careerPathMatchOutputDTO, 0, len(res.UserSelectedPaths))
	for _, p := range res.UserSelectedPaths {
		sel = append(sel, mapCareerPathMatchOutputDTO(p))
	}
	return legacyMatchingResultDTO{
		AssessmentSessionID: res.AssessmentSessionID,
		RecommendedPaths:    rec,
		UserSelectedPaths:   sel,
		CreatedAt:           res.CreatedAt,
	}
}

func mapCareerPathMatchOutputDTO(p domain.CareerPathMatchOutput) careerPathMatchOutputDTO {
	details := make([]matchDetailFactorDTO, 0, len(p.MatchDetails))
	for _, d := range p.MatchDetails {
		details = append(details, matchDetailFactorDTO{
			AttributeName:       d.AttributeName,
			Status:              d.Status,
			UserScore:           d.UserScore,
			RequiredThreshold:   d.RequiredThreshold,
			ContributionToScore: d.ContributionToScore,
		})
	}
	return careerPathMatchOutputDTO{
		CareerPathID:          p.CareerPathID,
		CareerPathName:        p.CareerPathName,
		CareerPathDescription: p.CareerPathDescription,
		FinalScore:            p.FinalScore,
		DynamicScore:          p.DynamicScore,
		PercentageScore:       p.PercentageScore,
		CriticalThresholdsMet: p.CriticalThresholdsMet,
		MatchDetails:          details,
	}
}

func nonNilStrings(in []string) []string {
	if in == nil {
		return []string{}
	}
	return in
}
