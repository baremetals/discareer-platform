package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"discareer.co.uk/assessment-service/internal/domain"
)

type AssessmentRepo struct {
	pool   *pgxpool.Pool
	logger *slog.Logger
}

func NewAssessmentRepo(pool *pgxpool.Pool) *AssessmentRepo {
	return &AssessmentRepo{
		pool:   pool,
		logger: slog.Default(),
	}
}

type answerJSON struct {
	QuestionID           string `json:"questionId"`
	SelectedResponseText string `json:"selectedResponseText"`
	SelectedOptionKey    string `json:"selectedOptionKey"`
}

type bridgeRoadmapJSON struct {
	ActionType         string `json:"actionType"`
	Title              string `json:"title"`
	Description        string `json:"description"`
	EstimatedTimeframe string `json:"estimatedTimeframe"`
}

type careerMatchJSON struct {
	CareerPathID             json.RawMessage     `json:"careerPathId"`
	CareerPathTitle          string              `json:"careerPathTitle"`
	CareerPathSlug           string              `json:"careerPathSlug"`
	Description              string              `json:"description"`
	DayToDayReality          string              `json:"dayToDayReality"`
	CoreCompetencies         []string            `json:"coreCompetencies"`
	WorkStyleFitScore        float64             `json:"workStyleFitScore"`
	TransitionReadinessScore float64             `json:"transitionReadinessScore"`
	WorkStyleAlignmentTag    string              `json:"workStyleAlignmentTag"`
	InherentStrengths        []string            `json:"inherentStrengths"`
	WorkStyleGaps            []string            `json:"workStyleGaps"`
	BridgeRoadmap            []bridgeRoadmapJSON `json:"bridgeRoadmap"`
	AdvisorRationale         string              `json:"advisorRationale"`
	IsUserSelected           bool                `json:"isUserSelected"`
}

func encodeCareerPathID(id any) (json.RawMessage, error) {
	raw, err := json.Marshal(id)
	if err != nil {
		return nil, err
	}
	return json.RawMessage(raw), nil
}

func decodeCareerPathID(raw json.RawMessage) any {
	if len(raw) == 0 {
		return ""
	}
	var i64 int64
	if err := json.Unmarshal(raw, &i64); err == nil {
		return i64
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s
	}
	var generic any
	if err := json.Unmarshal(raw, &generic); err == nil {
		return generic
	}
	return string(raw)
}

func encodeResultsJSON(results []domain.CareerMatchDualScore) (string, error) {
	resultsDTO := make([]careerMatchJSON, 0, len(results))
	for _, m := range results {
		cpIDRaw, err := encodeCareerPathID(m.CareerPathID)
		if err != nil {
			return "", fmt.Errorf("encode careerPathId: %w", err)
		}
		roadmap := make([]bridgeRoadmapJSON, 0, len(m.BridgeRoadmap))
		for _, step := range m.BridgeRoadmap {
			roadmap = append(roadmap, bridgeRoadmapJSON{
				ActionType:         step.ActionType,
				Title:              step.Title,
				Description:        step.Description,
				EstimatedTimeframe: step.EstimatedTimeframe,
			})
		}
		comps := m.CoreCompetencies
		if comps == nil {
			comps = []string{}
		}
		strengths := m.InherentStrengths
		if strengths == nil {
			strengths = []string{}
		}
		gaps := m.WorkStyleGaps
		if gaps == nil {
			gaps = []string{}
		}
		resultsDTO = append(resultsDTO, careerMatchJSON{
			CareerPathID:             cpIDRaw,
			CareerPathTitle:          m.CareerPathTitle,
			CareerPathSlug:           m.CareerPathSlug,
			Description:              m.Description,
			DayToDayReality:          m.DayToDayReality,
			CoreCompetencies:         comps,
			WorkStyleFitScore:        m.WorkStyleFitScore,
			TransitionReadinessScore: m.TransitionReadinessScore,
			WorkStyleAlignmentTag:    m.WorkStyleAlignmentTag,
			InherentStrengths:        strengths,
			WorkStyleGaps:            gaps,
			BridgeRoadmap:            roadmap,
			AdvisorRationale:         m.AdvisorRationale,
			IsUserSelected:           m.IsUserSelected,
		})
	}
	resultsBytes, err := json.Marshal(resultsDTO)
	if err != nil {
		return "", fmt.Errorf("marshal results: %w", err)
	}
	return string(resultsBytes), nil
}

func (r *AssessmentRepo) CreateSession(ctx context.Context, session domain.AssessmentSession) error {
	interests := session.SelectedInterests
	if interests == nil {
		interests = []string{}
	}
	selectedPaths := session.SelectedCareerPaths
	if selectedPaths == nil {
		selectedPaths = []string{}
	}

	answersDTO := make([]answerJSON, 0, len(session.UserAnswers))
	for _, a := range session.UserAnswers {
		answersDTO = append(answersDTO, answerJSON{
			QuestionID:           a.QuestionID,
			SelectedResponseText: a.SelectedResponseText,
			SelectedOptionKey:    a.SelectedOptionKey,
		})
	}

	interestsBytes, err := json.Marshal(interests)
	if err != nil {
		return fmt.Errorf("marshal selected_interests: %w", err)
	}
	pathsBytes, err := json.Marshal(selectedPaths)
	if err != nil {
		return fmt.Errorf("marshal selected_career_paths: %w", err)
	}
	answersBytes, err := json.Marshal(answersDTO)
	if err != nil {
		return fmt.Errorf("marshal user_answers: %w", err)
	}
	resultsJSON, err := encodeResultsJSON(session.Results)
	if err != nil {
		return err
	}

	const q = `
		INSERT INTO assessment_sessions (
			session_id, user_id, firebase_id, status, is_ai_enriched,
			selected_interests, selected_career_paths, user_answers, results,
			created_at, updated_at, ai_job_id
		) VALUES ($1, $2, $3, $4, $5, $6::jsonb, $7::jsonb, $8::jsonb, $9::jsonb, $10, $11, NULLIF($12, ''))
	`
	_, err = r.pool.Exec(ctx, q,
		session.SessionID,
		session.UserID,
		session.FirebaseID,
		session.Status,
		session.IsAIEnriched,
		string(interestsBytes),
		string(pathsBytes),
		string(answersBytes),
		resultsJSON,
		session.CreatedAt.UTC(),
		session.UpdatedAt.UTC(),
		strings.TrimSpace(session.AIJobID),
	)
	if err != nil {
		return fmt.Errorf("insert assessment_sessions: %w", err)
	}
	return nil
}

const selectSessionCols = `
	SELECT session_id, user_id, firebase_id, status, is_ai_enriched, COALESCE(ai_job_id, ''),
	       selected_interests, selected_career_paths, user_answers, results,
	       created_at, updated_at
	FROM assessment_sessions
`

func (r *AssessmentRepo) GetLatestSessionByUserID(ctx context.Context, userID int64) (*domain.AssessmentSession, error) {
	const q = selectSessionCols + `
		WHERE user_id = $1
		ORDER BY created_at DESC, session_id DESC
		LIMIT 1
	`
	return scanSession(r.pool.QueryRow(ctx, q, userID))
}

func (r *AssessmentRepo) GetSessionByID(ctx context.Context, sessionID string) (*domain.AssessmentSession, error) {
	const q = selectSessionCols + `
		WHERE session_id = $1
	`
	return scanSession(r.pool.QueryRow(ctx, q, sessionID))
}

func (r *AssessmentRepo) CompleteSessionWithAI(ctx context.Context, sessionID, aiJobID string, results []domain.CareerMatchDualScore, updatedAt time.Time) (bool, error) {
	jobID := strings.TrimSpace(aiJobID)
	if jobID == "" {
		return false, fmt.Errorf("%w: ai_job_id is required", domain.ErrInvalidInput)
	}
	resultsJSON, err := encodeResultsJSON(results)
	if err != nil {
		return false, err
	}
	const q = `
		UPDATE assessment_sessions
		SET status = 'completed', is_ai_enriched = TRUE, results = $3::jsonb, updated_at = $4
		WHERE session_id = $1 AND status = 'evaluating' AND ai_job_id = $2
	`
	tag, err := r.pool.Exec(ctx, q, sessionID, jobID, resultsJSON, updatedAt.UTC())
	if err != nil {
		return false, fmt.Errorf("complete assessment_sessions with ai: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}

func (r *AssessmentRepo) CompleteSessionFallback(ctx context.Context, sessionID, aiJobID string, updatedAt time.Time) (bool, error) {
	jobID := strings.TrimSpace(aiJobID)
	if jobID == "" {
		return false, fmt.Errorf("%w: ai_job_id is required", domain.ErrInvalidInput)
	}
	const q = `
		UPDATE assessment_sessions
		SET status = 'completed', is_ai_enriched = FALSE, updated_at = $3
		WHERE session_id = $1 AND status = 'evaluating' AND ai_job_id = $2
	`
	tag, err := r.pool.Exec(ctx, q, sessionID, jobID, updatedAt.UTC())
	if err != nil {
		return false, fmt.Errorf("complete assessment_sessions fallback: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}

func (r *AssessmentRepo) TransitionStaleEvaluating(ctx context.Context, sessionID string, staleBefore, updatedAt time.Time) (bool, error) {
	const q = `
		UPDATE assessment_sessions
		SET status = 'completed', is_ai_enriched = FALSE, updated_at = $3
		WHERE session_id = $1 AND status = 'evaluating' AND updated_at <= $2
	`
	tag, err := r.pool.Exec(ctx, q, sessionID, staleBefore.UTC(), updatedAt.UTC())
	if err != nil {
		return false, fmt.Errorf("transition stale assessment_sessions: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}

func scanSession(row pgx.Row) (*domain.AssessmentSession, error) {
	var (
		session      domain.AssessmentSession
		interestsRaw []byte
		pathsRaw     []byte
		answersRaw   []byte
		resultsRaw   []byte
	)
	err := row.Scan(
		&session.SessionID,
		&session.UserID,
		&session.FirebaseID,
		&session.Status,
		&session.IsAIEnriched,
		&session.AIJobID,
		&interestsRaw,
		&pathsRaw,
		&answersRaw,
		&resultsRaw,
		&session.CreatedAt,
		&session.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("query assessment_sessions: %w", err)
	}

	session.CreatedAt = session.CreatedAt.UTC()
	session.UpdatedAt = session.UpdatedAt.UTC()

	session.SelectedInterests = []string{}
	if len(interestsRaw) > 0 {
		if err := json.Unmarshal(interestsRaw, &session.SelectedInterests); err != nil {
			return nil, fmt.Errorf("unmarshal selected_interests: %w", err)
		}
	}
	session.SelectedCareerPaths = []string{}
	if len(pathsRaw) > 0 {
		if err := json.Unmarshal(pathsRaw, &session.SelectedCareerPaths); err != nil {
			return nil, fmt.Errorf("unmarshal selected_career_paths: %w", err)
		}
	}

	var answersDTO []answerJSON
	if len(answersRaw) > 0 {
		if err := json.Unmarshal(answersRaw, &answersDTO); err != nil {
			return nil, fmt.Errorf("unmarshal user_answers: %w", err)
		}
	}
	session.UserAnswers = make([]domain.UserAnswerRecord, 0, len(answersDTO))
	for _, a := range answersDTO {
		session.UserAnswers = append(session.UserAnswers, domain.UserAnswerRecord{
			QuestionID:           a.QuestionID,
			SelectedResponseText: a.SelectedResponseText,
			SelectedOptionKey:    a.SelectedOptionKey,
		})
	}

	var resultsDTO []careerMatchJSON
	if len(resultsRaw) > 0 {
		if err := json.Unmarshal(resultsRaw, &resultsDTO); err != nil {
			return nil, fmt.Errorf("unmarshal results: %w", err)
		}
	}
	session.Results = make([]domain.CareerMatchDualScore, 0, len(resultsDTO))
	for _, m := range resultsDTO {
		roadmap := make([]domain.BridgeRoadmapAction, 0, len(m.BridgeRoadmap))
		for _, step := range m.BridgeRoadmap {
			roadmap = append(roadmap, domain.BridgeRoadmapAction{
				ActionType:         step.ActionType,
				Title:              step.Title,
				Description:        step.Description,
				EstimatedTimeframe: step.EstimatedTimeframe,
			})
		}
		comps := m.CoreCompetencies
		if comps == nil {
			comps = []string{}
		}
		strengths := m.InherentStrengths
		if strengths == nil {
			strengths = []string{}
		}
		gaps := m.WorkStyleGaps
		if gaps == nil {
			gaps = []string{}
		}
		session.Results = append(session.Results, domain.CareerMatchDualScore{
			CareerPathID:             decodeCareerPathID(m.CareerPathID),
			CareerPathTitle:          m.CareerPathTitle,
			CareerPathSlug:           m.CareerPathSlug,
			Description:              m.Description,
			DayToDayReality:          m.DayToDayReality,
			CoreCompetencies:         comps,
			WorkStyleFitScore:        m.WorkStyleFitScore,
			TransitionReadinessScore: m.TransitionReadinessScore,
			WorkStyleAlignmentTag:    m.WorkStyleAlignmentTag,
			InherentStrengths:        strengths,
			WorkStyleGaps:            gaps,
			BridgeRoadmap:            roadmap,
			AdvisorRationale:         m.AdvisorRationale,
			IsUserSelected:           m.IsUserSelected,
		})
	}

	return &session, nil
}

func (r *AssessmentRepo) GetLatestLegacyResponses(ctx context.Context, userID int64) ([]domain.LegacyUserResponse, error) {
	const latestSessionQ = `
		SELECT assessment_session_id
		FROM user_responses
		WHERE user_id = $1
		ORDER BY created_at DESC, id DESC
		LIMIT 1
	`
	var sessionID string
	if err := r.pool.QueryRow(ctx, latestSessionQ, userID).Scan(&sessionID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("query latest legacy user_responses session: %w", err)
	}

	const rowsQ = `
		SELECT id, question_id, assessment_session_id,
		       COALESCE(selected_response_text, '') AS selected_response_text,
		       selected_response_score, created_at
		FROM user_responses
		WHERE user_id = $1 AND assessment_session_id = $2
		ORDER BY id ASC
	`
	rows, err := r.pool.Query(ctx, rowsQ, userID, sessionID)
	if err != nil {
		return nil, fmt.Errorf("query legacy user_responses rows: %w", err)
	}
	defer rows.Close()

	out := make([]domain.LegacyUserResponse, 0)
	for rows.Next() {
		var item domain.LegacyUserResponse
		if err := rows.Scan(
			&item.ID,
			&item.QuestionID,
			&item.AssessmentSessionID,
			&item.SelectedResponseText,
			&item.SelectedResponseScore,
			&item.CreatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan legacy user_responses row: %w", err)
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate legacy user_responses rows: %w", err)
	}
	return out, nil
}

func (r *AssessmentRepo) GetLatestLegacyCareerScores(ctx context.Context, userID int64) (string, []domain.LegacyCareerPathScore, error) {
	const latestSessionQ = `
		SELECT assessment_session_id
		FROM user_career_path_scores
		WHERE user_id = $1
		ORDER BY created_at DESC, id DESC
		LIMIT 1
	`
	var sessionID string
	if err := r.pool.QueryRow(ctx, latestSessionQ, userID).Scan(&sessionID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", nil, nil
		}
		return "", nil, fmt.Errorf("query latest legacy user_career_path_scores session: %w", err)
	}

	// COALESCE(critical_thresholds_met, true) matches legacy model default=True (Appraisal NIT #12).
	const rowsQ = `
		SELECT id, user_id, assessment_session_id, career_path_id,
		       calculated_score, COALESCE(is_recommended, false) AS is_recommended,
		       match_details, COALESCE(critical_thresholds_met, true) AS critical_thresholds_met,
		       created_at
		FROM user_career_path_scores
		WHERE user_id = $1 AND assessment_session_id = $2
		ORDER BY created_at DESC, id DESC
	`
	rows, err := r.pool.Query(ctx, rowsQ, userID, sessionID)
	if err != nil {
		return "", nil, fmt.Errorf("query legacy user_career_path_scores rows: %w", err)
	}
	defer rows.Close()

	out := make([]domain.LegacyCareerPathScore, 0)
	for rows.Next() {
		var (
			item           domain.LegacyCareerPathScore
			matchDetailRaw []byte
		)
		if err := rows.Scan(
			&item.ID,
			&item.UserID,
			&item.AssessmentSessionID,
			&item.CareerPathID,
			&item.CalculatedScore,
			&item.IsRecommended,
			&matchDetailRaw,
			&item.CriticalThresholdsMet,
			&item.CreatedAt,
		); err != nil {
			return "", nil, fmt.Errorf("scan legacy user_career_path_scores row: %w", err)
		}
		item.MatchDetails = r.decodeMatchDetails(item.ID, matchDetailRaw)
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return "", nil, fmt.Errorf("iterate legacy user_career_path_scores rows: %w", err)
	}
	return sessionID, out, nil
}

type legacyMatchDetailJSON struct {
	AttributeNameCamel       string   `json:"attributeName"`
	AttributeNameSnake       string   `json:"attribute_name"`
	Status                   string   `json:"status"`
	UserScoreCamel           *int     `json:"userScore"`
	UserScoreSnake           *int     `json:"user_score"`
	RequiredThresholdCamel   *int     `json:"requiredThreshold"`
	RequiredThresholdSnake   *int     `json:"required_threshold"`
	ContributionToScoreCamel *float64 `json:"contributionToScore"`
	ContributionToScoreSnake *float64 `json:"contribution_to_score"`
}

func (r *AssessmentRepo) decodeMatchDetails(scoreID int64, raw []byte) []domain.MatchDetailFactor {
	if len(raw) == 0 || string(raw) == "null" {
		return []domain.MatchDetailFactor{}
	}
	var parsed []legacyMatchDetailJSON
	if err := json.Unmarshal(raw, &parsed); err != nil {
		r.logger.Warn("could not parse legacy match_details JSON; defaulting to empty slice",
			"scoreId", scoreID, "err", err)
		return []domain.MatchDetailFactor{}
	}
	out := make([]domain.MatchDetailFactor, 0, len(parsed))
	for _, d := range parsed {
		attrName := d.AttributeNameSnake
		if attrName == "" {
			attrName = d.AttributeNameCamel
		}
		userScore := 0
		if d.UserScoreSnake != nil {
			userScore = *d.UserScoreSnake
		} else if d.UserScoreCamel != nil {
			userScore = *d.UserScoreCamel
		}
		reqThreshold := d.RequiredThresholdSnake
		if reqThreshold == nil {
			reqThreshold = d.RequiredThresholdCamel
		}
		contrib := d.ContributionToScoreSnake
		if contrib == nil {
			contrib = d.ContributionToScoreCamel
		}
		out = append(out, domain.MatchDetailFactor{
			AttributeName:       attrName,
			Status:              d.Status,
			UserScore:           userScore,
			RequiredThreshold:   reqThreshold,
			ContributionToScore: contrib,
		})
	}
	return out
}
