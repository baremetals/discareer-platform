package domain

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// ValidateUserIDInt32 ensures the resolved user ID fits PostgreSQL INTEGER bounds (Appraisal #11).
func ValidateUserIDInt32(userID int64) error {
	if userID <= 0 || userID > math.MaxInt32 {
		return fmt.Errorf("%w: user id %d out of int32 range", ErrInvalidInput, userID)
	}
	return nil
}

// NormalizeIdentifier lowercases and strips all non-alphanumeric ASCII characters.
func NormalizeIdentifier(val string) string {
	var b strings.Builder
	b.Grow(len(val))
	for i := 0; i < len(val); i++ {
		c := val[i]
		if c >= 'A' && c <= 'Z' {
			b.WriteByte(c + ('a' - 'A'))
		} else if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') {
			b.WriteByte(c)
		}
	}
	return b.String()
}

// CanonicalizeQuestionID resolves a questionId against the catalog by exact _id or exact uiOrder string.
// Unmatched IDs fall back to trimmed lowercase raw ID so duplicates are still rejected.
func CanonicalizeQuestionID(rawID string, catalog []AssessmentQuestion) string {
	trimmed := strings.TrimSpace(rawID)
	if trimmed == "" {
		return ""
	}
	if q, ok := lookupQuestionExact(trimmed, catalog); ok {
		if id := strings.TrimSpace(q.ID); id != "" {
			return id
		}
		if q.UIOrder > 0 {
			return strconv.Itoa(q.UIOrder)
		}
	}
	return strings.ToLower(trimmed)
}

func lookupQuestionExact(qID string, catalog []AssessmentQuestion) (AssessmentQuestion, bool) {
	if qID == "" {
		return AssessmentQuestion{}, false
	}
	// 1. Exact _id match takes precedence over uiOrder.
	for _, q := range catalog {
		if strings.TrimSpace(q.ID) == qID {
			return q, true
		}
	}
	// 2. Exact uiOrder string match (no substring matching).
	for _, q := range catalog {
		if q.UIOrder > 0 && strconv.Itoa(q.UIOrder) == qID {
			return q, true
		}
	}
	return AssessmentQuestion{}, false
}

// ValidateSubmitInput enforces submission bounds and rejects duplicate canonical questionIds.
func ValidateSubmitInput(in SubmitAssessmentInput, catalog []AssessmentQuestion) error {
	if len(in.Responses) < 1 || len(in.Responses) > MaxResponses {
		return fmt.Errorf("%w: responses must contain between 1 and %d items", ErrInvalidInput, MaxResponses)
	}
	if len(in.SelectedCareerPaths) > MaxSelectionItems {
		return fmt.Errorf("%w: selectedCareerPaths exceeds limit of %d", ErrInvalidInput, MaxSelectionItems)
	}
	if len(in.SelectedInterests) > MaxSelectionItems {
		return fmt.Errorf("%w: selectedInterests exceeds limit of %d", ErrInvalidInput, MaxSelectionItems)
	}
	for _, s := range in.SelectedCareerPaths {
		if utf8.RuneCountInString(strings.TrimSpace(s)) > MaxSelectionItemRunes {
			return fmt.Errorf("%w: selectedCareerPaths item exceeds %d characters", ErrInvalidInput, MaxSelectionItemRunes)
		}
	}
	for _, s := range in.SelectedInterests {
		if utf8.RuneCountInString(strings.TrimSpace(s)) > MaxSelectionItemRunes {
			return fmt.Errorf("%w: selectedInterests item exceeds %d characters", ErrInvalidInput, MaxSelectionItemRunes)
		}
	}

	seen := make(map[string]struct{}, len(in.Responses))
	for _, r := range in.Responses {
		qID := strings.TrimSpace(r.QuestionID)
		if qID == "" {
			return fmt.Errorf("%w: questionId is required", ErrInvalidInput)
		}
		if utf8.RuneCountInString(qID) > MaxSelectionItemRunes {
			return fmt.Errorf("%w: questionId exceeds %d characters", ErrInvalidInput, MaxSelectionItemRunes)
		}
		canon := CanonicalizeQuestionID(qID, catalog)
		if _, dup := seen[canon]; dup {
			return fmt.Errorf("%w: duplicate questionId %q", ErrInvalidInput, qID)
		}
		seen[canon] = struct{}{}

		optKey := strings.TrimSpace(r.SelectedOptionKey)
		respText := strings.TrimSpace(r.SelectedResponseText)
		if optKey == "" && respText == "" {
			return fmt.Errorf("%w: response for %q must specify selectedOptionKey or selectedResponseText", ErrInvalidInput, qID)
		}
		if utf8.RuneCountInString(optKey) > MaxAnswerTextRunes {
			return fmt.Errorf("%w: selectedOptionKey exceeds %d characters", ErrInvalidInput, MaxAnswerTextRunes)
		}
		if utf8.RuneCountInString(respText) > MaxAnswerTextRunes {
			return fmt.Errorf("%w: selectedResponseText exceeds %d characters", ErrInvalidInput, MaxAnswerTextRunes)
		}
	}
	return nil
}

// CalculateUserTraitVector aggregates 6-axis trait weights from verified catalog options only.
// Matches questions strictly by exact _id or exact uiOrder string, and matches options strictly
// by exact trimmed _key then exact case-insensitive trimmed text (no loose substring matching).
func CalculateUserTraitVector(responses []UserAnswerInput, catalog []AssessmentQuestion) TraitVector {
	var vec TraitVector
	for _, resp := range responses {
		qID := strings.TrimSpace(resp.QuestionID)
		q, ok := lookupQuestionExact(qID, catalog)
		if !ok {
			continue
		}

		selectedKey := strings.TrimSpace(resp.SelectedOptionKey)
		selectedText := strings.ToLower(strings.TrimSpace(resp.SelectedResponseText))

		var matched *AssessmentOption
		if selectedKey != "" {
			for i := range q.Options {
				if strings.TrimSpace(q.Options[i].Key) == selectedKey {
					matched = &q.Options[i]
					break
				}
			}
		}
		if matched == nil && selectedText != "" {
			for i := range q.Options {
				if strings.ToLower(strings.TrimSpace(q.Options[i].Text)) == selectedText {
					matched = &q.Options[i]
					break
				}
			}
		}
		if matched == nil {
			continue
		}

		vec.DeepFocus += matched.DeepFocus
		vec.SocialContact += matched.SocialContact
		vec.StructurePreference += matched.StructurePreference
		vec.AmbiguityTolerance += matched.AmbiguityTolerance
		vec.AbstractSystems += matched.AbstractSystems
		vec.PeopleEmpathy += matched.PeopleEmpathy
	}
	return vec
}

// CosineSimilarity computes cosine similarity between two 6-axis trait vectors clamped to [-1, 1].
func CosineSimilarity(a, b TraitVector) float64 {
	dot := a.DeepFocus*b.DeepFocus +
		a.SocialContact*b.SocialContact +
		a.StructurePreference*b.StructurePreference +
		a.AmbiguityTolerance*b.AmbiguityTolerance +
		a.AbstractSystems*b.AbstractSystems +
		a.PeopleEmpathy*b.PeopleEmpathy

	normA := math.Sqrt(
		a.DeepFocus*a.DeepFocus +
			a.SocialContact*a.SocialContact +
			a.StructurePreference*a.StructurePreference +
			a.AmbiguityTolerance*a.AmbiguityTolerance +
			a.AbstractSystems*a.AbstractSystems +
			a.PeopleEmpathy*a.PeopleEmpathy,
	)
	normB := math.Sqrt(
		b.DeepFocus*b.DeepFocus +
			b.SocialContact*b.SocialContact +
			b.StructurePreference*b.StructurePreference +
			b.AmbiguityTolerance*b.AmbiguityTolerance +
			b.AbstractSystems*b.AbstractSystems +
			b.PeopleEmpathy*b.PeopleEmpathy,
	)
	if normA == 0.0 || normB == 0.0 {
		return 0.0
	}
	return clampFloat(dot/(normA*normB), -1.0, 1.0)
}

// AlignmentTag returns the human-readable fit classification for an unrounded or rounded score.
func AlignmentTag(score float64) string {
	switch {
	case score >= 85.0:
		return "Exceptional Natural Fit"
	case score >= 70.0:
		return "Strong Complementary Fit"
	case score >= 55.0:
		return "Moderate Stretch Fit"
	default:
		return "Challenging Counter-Fit"
	}
}

// RoundEven1 applies banker's rounding to 1 decimal place (matching Python round(x, 1)).
func RoundEven1(v float64) float64 {
	r := math.RoundToEven(v*10.0) / 10.0
	if r == 0 {
		return 0
	}
	return r
}

// RoundEven2 applies banker's rounding to 2 decimal places (matching Python round(x, 2)).
func RoundEven2(v float64) float64 {
	r := math.RoundToEven(v*100.0) / 100.0
	if r == 0 {
		return 0
	}
	return r
}

// RoundEven4 applies banker's rounding to 4 decimal places (matching Python round(x, 4)).
func RoundEven4(v float64) float64 {
	r := math.RoundToEven(v*10000.0) / 10000.0
	if r == 0 {
		return 0
	}
	return r
}

func clampFloat(v, minV, maxV float64) float64 {
	if v < minV {
		return minV
	}
	if v > maxV {
		return maxV
	}
	return v
}

func compositeCareerPathKey(id any, slug string) string {
	return fmt.Sprintf("%v|%s", id, slug)
}

// EvaluateWorkStyleFit deterministically scores all career paths against the user's 6-axis trait vector.
func EvaluateWorkStyleFit(
	responses []UserAnswerInput,
	catalog []AssessmentQuestion,
	careerPaths []CareerPathProfile,
	selectedCareerPaths []string,
	topN int,
) []CareerMatchDualScore {
	if len(careerPaths) == 0 {
		return []CareerMatchDualScore{}
	}
	if topN <= 0 {
		topN = DefaultTopN
	}

	userVec := CalculateUserTraitVector(responses, catalog)

	selectedNormalized := make(map[string]struct{}, len(selectedCareerPaths))
	rawSelected := make(map[string]struct{}, len(selectedCareerPaths))
	for _, s := range selectedCareerPaths {
		trimmed := strings.TrimSpace(s)
		if trimmed != "" {
			rawSelected[trimmed] = struct{}{}
		}
		if norm := NormalizeIdentifier(trimmed); norm != "" {
			selectedNormalized[norm] = struct{}{}
		}
	}

	rawScores := make([]CareerMatchDualScore, 0, len(careerPaths))
	for _, cp := range careerPaths {
		cosSim := CosineSimilarity(userVec, cp.IdealTraitProfile)
		baseScore := 50.0 + (48.0 * cosSim)

		slugNorm := NormalizeIdentifier(cp.Slug)
		titleNorm := NormalizeIdentifier(cp.Title)
		postgresIDStr := ""
		if cp.PostgresID > 0 {
			postgresIDStr = strconv.FormatInt(cp.PostgresID, 10)
		}

		isSelected := false
		if slugNorm != "" {
			if _, ok := selectedNormalized[slugNorm]; ok {
				isSelected = true
			}
		}
		if !isSelected && titleNorm != "" {
			if _, ok := selectedNormalized[titleNorm]; ok {
				isSelected = true
			}
		}
		if !isSelected {
			for s := range selectedNormalized {
				if len(s) >= 4 {
					if (slugNorm != "" && (strings.Contains(slugNorm, s) || strings.Contains(s, slugNorm))) ||
						(titleNorm != "" && (strings.Contains(titleNorm, s) || strings.Contains(s, titleNorm))) {
						isSelected = true
						break
					}
				}
			}
		}
		if !isSelected && postgresIDStr != "" {
			if _, ok := rawSelected[postgresIDStr]; ok {
				isSelected = true
			}
		}

		adjusted := baseScore
		if isSelected {
			adjusted += 3.0
		}
		finalScore := clampFloat(RoundEven1(adjusted), 5.0, 99.0)

		comps := make([]string, len(cp.CoreCompetencies))
		copy(comps, cp.CoreCompetencies)

		rawScores = append(rawScores, CareerMatchDualScore{
			CareerPathID:          cp.EffectiveID(),
			CareerPathTitle:       cp.Title,
			CareerPathSlug:        cp.Slug,
			Description:           cp.Description,
			DayToDayReality:       cp.DayToDayReality,
			CoreCompetencies:      comps,
			WorkStyleFitScore:     finalScore,
			WorkStyleAlignmentTag: AlignmentTag(finalScore),
			InherentStrengths:     []string{},
			WorkStyleGaps:         []string{},
			BridgeRoadmap:         []BridgeRoadmapAction{},
			IsUserSelected:        isSelected,
		})
	}

	// Contrast stretching using population stdDev if scores are clustered (< 15.0).
	if len(rawScores) > 1 {
		var sum float64
		minS := rawScores[0].WorkStyleFitScore
		maxS := rawScores[0].WorkStyleFitScore
		for _, item := range rawScores {
			s := item.WorkStyleFitScore
			sum += s
			if s < minS {
				minS = s
			}
			if s > maxS {
				maxS = s
			}
		}
		mean := sum / float64(len(rawScores))
		var varianceSum float64
		for _, item := range rawScores {
			diff := item.WorkStyleFitScore - mean
			varianceSum += diff * diff
		}
		stdDev := math.Sqrt(varianceSum / float64(len(rawScores)))
		if stdDev < 15.0 && maxS > minS {
			for i := range rawScores {
				norm := (rawScores[i].WorkStyleFitScore - minS) / (maxS - minS)
				stretched := 35.0 + (60.0 * norm)
				rawScores[i].WorkStyleFitScore = RoundEven1(stretched)
				// AlignmentTag is evaluated on the unrounded stretched score (exact legacy parity).
				rawScores[i].WorkStyleAlignmentTag = AlignmentTag(stretched)
			}
		}
	}

	// Deterministic sort: descending by workStyleFitScore, tie-break ascending by slug then ID.
	sort.SliceStable(rawScores, func(i, j int) bool {
		if rawScores[i].WorkStyleFitScore != rawScores[j].WorkStyleFitScore {
			return rawScores[i].WorkStyleFitScore > rawScores[j].WorkStyleFitScore
		}
		if rawScores[i].CareerPathSlug != rawScores[j].CareerPathSlug {
			return rawScores[i].CareerPathSlug < rawScores[j].CareerPathSlug
		}
		return fmt.Sprintf("%v", rawScores[i].CareerPathID) < fmt.Sprintf("%v", rawScores[j].CareerPathID)
	})

	limit := topN
	if limit > len(rawScores) {
		limit = len(rawScores)
	}
	combined := make([]CareerMatchDualScore, 0, len(rawScores))
	seen := make(map[string]struct{}, limit)
	for i := 0; i < limit; i++ {
		item := rawScores[i]
		combined = append(combined, item)
		seen[compositeCareerPathKey(item.CareerPathID, item.CareerPathSlug)] = struct{}{}
	}
	for _, item := range rawScores {
		if !item.IsUserSelected {
			continue
		}
		key := compositeCareerPathKey(item.CareerPathID, item.CareerPathSlug)
		if _, exists := seen[key]; !exists {
			combined = append(combined, item)
			seen[key] = struct{}{}
		}
	}
	return combined
}

// GenerateFallbackReadiness populates deterministic Score 2 (Transition Readiness) and a 3-phase bridge roadmap.
func GenerateFallbackReadiness(matches []CareerMatchDualScore) []CareerMatchDualScore {
	out := make([]CareerMatchDualScore, len(matches))
	for i, m := range matches {
		title := strings.TrimSpace(m.CareerPathTitle)
		if title == "" {
			title = "Professional"
		}
		readiness := clampFloat(RoundEven1(m.WorkStyleFitScore*0.9+5.0), 30.0, 92.0)

		comp1 := "Foundational Domain Knowledge"
		if len(m.CoreCompetencies) > 0 && strings.TrimSpace(m.CoreCompetencies[0]) != "" {
			comp1 = m.CoreCompetencies[0]
		}
		comp2 := "Modern Tools & Tooling"
		if len(m.CoreCompetencies) > 1 && strings.TrimSpace(m.CoreCompetencies[1]) != "" {
			comp2 = m.CoreCompetencies[1]
		}
		comp3 := "Project Delivery"
		if len(m.CoreCompetencies) > 2 && strings.TrimSpace(m.CoreCompetencies[2]) != "" {
			comp3 = m.CoreCompetencies[2]
		}

		enriched := m
		if enriched.CoreCompetencies == nil {
			enriched.CoreCompetencies = []string{}
		}
		enriched.TransitionReadinessScore = readiness
		enriched.InherentStrengths = []string{
			fmt.Sprintf("Strong natural instinct for %s core problem-solving rhythms", strings.ToLower(title)),
			"High behavioral consistency under structured scenario challenges",
		}
		enriched.WorkStyleGaps = []string{
			fmt.Sprintf("Must adapt to daily workflows specific to %s environments", title),
			"Continuous independent domain upskilling required during initial transition",
		}
		enriched.BridgeRoadmap = []BridgeRoadmapAction{
			{
				ActionType:         ActionTypeSkillUpskill,
				Title:              fmt.Sprintf("Master %s", comp1),
				Description:        fmt.Sprintf("Focus intensive study on %s with hands-on exercises.", comp1),
				EstimatedTimeframe: "Weeks 1–4",
			},
			{
				ActionType:         ActionTypePortfolioEvidence,
				Title:              fmt.Sprintf("Build %s Capstone Project", comp2),
				Description:        fmt.Sprintf("Construct a public proof-of-work project demonstrating %s capabilities.", comp2),
				EstimatedTimeframe: "Weeks 5–8",
			},
			{
				ActionType:         ActionTypeNetworkingCredential,
				Title:              fmt.Sprintf("%s Peer Group & Code Review", title),
				Description:        fmt.Sprintf("Engage with practitioners and seek feedback on practical implementations of %s.", comp3),
				EstimatedTimeframe: "Months 3–4",
			},
		}
		enriched.AdvisorRationale = fmt.Sprintf(
			"Your assessment demonstrates strong foundational instincts for %s. Targeted execution of the bridge roadmap will rapidly build domain competence.",
			title,
		)
		out[i] = enriched
	}
	return out
}

// BuildRecommendedPathAliases constructs backwards-compatible recommendedPaths entries from dual-score results.
func BuildRecommendedPathAliases(results []CareerMatchDualScore, sendAll bool) []RecommendedPathAlias {
	if len(results) == 0 {
		return []RecommendedPathAlias{}
	}
	limit := len(results)
	if !sendAll && limit > DefaultTopN {
		limit = DefaultTopN
	}
	aliases := make([]RecommendedPathAlias, 0, limit)
	for i := 0; i < limit; i++ {
		r := results[i]
		aliases = append(aliases, RecommendedPathAlias{
			CareerPathID:          r.CareerPathID,
			CareerPathName:        r.CareerPathTitle,
			CareerPathDescription: r.Description,
			DynamicScore:          RoundEven4(r.WorkStyleFitScore / 100.0),
			FinalScore:            RoundEven4(r.WorkStyleFitScore / 100.0),
			PercentageScore:       r.WorkStyleFitScore,
		})
	}
	return aliases
}

// BuildLegacyMatchingResult reconstructs legacy MatchingResultOutput from user_career_path_scores rows.
// Per-row filter: is_recommended = true AND calculated_score > 0.
// Sort: (critical_thresholds_met DESC, calculated_score DESC, career_path_id ASC).
// Preserves raw finalScore and extracts createdAt from raw rows (NIT #14 safe when filtered is empty).
func BuildLegacyMatchingResult(
	sessionID string,
	rows []LegacyCareerPathScore,
	catalog []CareerPathProfile,
	sendAll bool,
) *LegacyMatchingResult {
	if len(rows) == 0 {
		return nil
	}

	byPostgresID := make(map[int64]CareerPathProfile, len(catalog))
	for _, cp := range catalog {
		if cp.PostgresID > 0 {
			byPostgresID[cp.PostgresID] = cp
		}
	}

	// Extract createdAt from the raw session rows (ordered created_at DESC, id DESC)
	// so sessions with zero recommended rows never panic (Appraisal NIT #14).
	createdAt := rows[0].CreatedAt

	recommended := make([]CareerPathMatchOutput, 0, len(rows))
	for _, row := range rows {
		if !row.IsRecommended || row.CalculatedScore <= 0 {
			continue
		}
		cp := byPostgresID[row.CareerPathID]
		dynamicClamped := clampFloat(row.CalculatedScore/100.0, 0.0, 1.0)

		details := make([]MatchDetailFactor, len(row.MatchDetails))
		copy(details, row.MatchDetails)

		recommended = append(recommended, CareerPathMatchOutput{
			CareerPathID:          row.CareerPathID,
			CareerPathName:        cp.Title,
			CareerPathDescription: cp.Description,
			FinalScore:            row.CalculatedScore,
			DynamicScore:          RoundEven4(dynamicClamped),
			PercentageScore:       RoundEven2(dynamicClamped * 100.0),
			CriticalThresholdsMet: row.CriticalThresholdsMet,
			MatchDetails:          details,
		})
	}

	sort.SliceStable(recommended, func(i, j int) bool {
		if recommended[i].CriticalThresholdsMet != recommended[j].CriticalThresholdsMet {
			return recommended[i].CriticalThresholdsMet
		}
		if recommended[i].FinalScore != recommended[j].FinalScore {
			return recommended[i].FinalScore > recommended[j].FinalScore
		}
		return recommended[i].CareerPathID < recommended[j].CareerPathID
	})

	if !sendAll && len(recommended) > DefaultTopN {
		recommended = recommended[:DefaultTopN]
	}

	return &LegacyMatchingResult{
		AssessmentSessionID: sessionID,
		RecommendedPaths:    recommended,
		UserSelectedPaths:   []CareerPathMatchOutput{},
		CreatedAt:           createdAt,
	}
}
