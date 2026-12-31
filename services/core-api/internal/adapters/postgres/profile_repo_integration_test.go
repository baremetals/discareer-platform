//go:build integration

package postgres

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"discareer.co.uk/core-api/internal/domain"
	"discareer.co.uk/testkit"
)

func pStr(s string) *string { return &s }

func TestProfileAndCVRepo_RealPostgresIntegrationAndSimpleProtocol(t *testing.T) {
	ctx := context.Background()
	connURL := testkit.StartPostgres(t, usersSchemaSQL)

	userRepo, err := NewUserRepo(ctx, connURL)
	if err != nil {
		t.Fatalf("NewUserRepo: %v", err)
	}
	defer userRepo.Close()
	profRepo := NewProfileRepo(userRepo)

	if got := userRepo.pool.Config().ConnConfig.DefaultQueryExecMode; got != pgx.QueryExecModeSimpleProtocol {
		t.Fatalf("expected QueryExecModeSimpleProtocol (INC-010), got %v", got)
	}

	now := time.Now().UTC().Unix()

	alice, err := userRepo.Create(ctx, &domain.User{
		Email:      "alice@discareer.co.uk",
		FirstName:  "Alice",
		LastName:   "Smith",
		FirebaseID: "fb_alice",
	})
	if err != nil {
		t.Fatalf("create alice: %v", err)
	}
	bob, err := userRepo.Create(ctx, &domain.User{
		Email:      "bob@discareer.co.uk",
		FirstName:  "Bob",
		LastName:   "Jones",
		FirebaseID: "fb_bob",
	})
	if err != nil {
		t.Fatalf("create bob: %v", err)
	}

	// 1. Create master profiles for Alice and Bob + duplicate rejection
	aliceProf, err := profRepo.Create(ctx, alice.ID, &domain.UserProfile{
		Email:               alice.Email,
		FullName:            pStr("Alice Smith"),
		ProfessionalSummary: pStr("Backend Go Engineer"),
		Skills:              []string{"Go", "Postgres"},
		WorkExperiences: []domain.WorkExperience{
			{CompanyName: "Acme", JobTitle: "Engineer", IsCurrentRole: true},
		},
		EducationHistory: []domain.EducationHistory{
			{InstitutionName: "UCL", Degree: "BSc CS", Grade: ""}, // verifies NOT NULL empty grade works
		},
	}, "Alice Smith", now)
	if err != nil {
		t.Fatalf("create alice profile: %v", err)
	}
	if len(aliceProf.WorkExperiences) != 1 || len(aliceProf.EducationHistory) != 1 {
		t.Fatalf("unexpected alice children: work=%d edu=%d", len(aliceProf.WorkExperiences), len(aliceProf.EducationHistory))
	}
	if _, err := profRepo.Create(ctx, alice.ID, &domain.UserProfile{Email: alice.Email}, "Alice", now); !errors.Is(err, domain.ErrProfileAlreadyExists) {
		t.Fatalf("expected ErrProfileAlreadyExists, got %v", err)
	}

	bobProf, err := profRepo.Create(ctx, bob.ID, &domain.UserProfile{
		Email:               bob.Email,
		FullName:            pStr("Bob Jones"),
		ProfessionalSummary: pStr("Data Scientist"),
		WorkExperiences: []domain.WorkExperience{
			{CompanyName: "BobCorp", JobTitle: "Secret Title", IsCurrentRole: true},
		},
	}, "Bob Jones", now)
	if err != nil {
		t.Fatalf("create bob profile: %v", err)
	}
	bobWorkID := bobProf.WorkExperiences[0].ID

	// 2. PUT /master child diff-upsert + cross-user child IDOR protection!
	// Alice passes Bob's work_experience ID attempting to overwrite Bob's record + adds a new role + drops her old role.
	aliceUpdated, err := profRepo.Update(ctx, alice.ID, &domain.UserProfile{
		Email:               alice.Email,
		FullName:            pStr("Alice Smith"),
		ProfessionalSummary: pStr("Staff Go Engineer"),
		Skills:              []string{"Go", "K8s"},
		WorkExperiences: []domain.WorkExperience{
			{ID: bobWorkID, CompanyName: "HACKED", JobTitle: "HACKED", IsCurrentRole: true},
			{CompanyName: "Discareer", JobTitle: "Staff Eng", IsCurrentRole: true},
		},
		EducationHistory: []domain.EducationHistory{},
	}, "Alice Smith", now+10)
	if err != nil {
		t.Fatalf("update alice profile: %v", err)
	}
	if len(aliceUpdated.WorkExperiences) != 1 || aliceUpdated.WorkExperiences[0].CompanyName != "Discareer" {
		t.Fatalf("unexpected alice work experiences after diff-upsert: %+v", aliceUpdated.WorkExperiences)
	}
	if len(aliceUpdated.EducationHistory) != 0 {
		t.Fatalf("expected omitted education deleted, got %d", len(aliceUpdated.EducationHistory))
	}
	bobCheck, err := profRepo.GetByUserID(ctx, bob.ID)
	if err != nil || len(bobCheck.WorkExperiences) != 1 || bobCheck.WorkExperiences[0].CompanyName != "BobCorp" {
		t.Fatalf("IDOR FAILURE: bob's work experience was mutated! got %+v err=%v", bobCheck, err)
	}

	// 3. CV Version snapshot create + SQL-enforced ownership (IDOR -> 404) + update + delete
	cv, err := profRepo.CreateFromMaster(ctx, alice.ID, "Platform CV", alice.Email, "22222222-2222-4222-8222-222222222222", "Alice Smith", now+20)
	if err != nil {
		t.Fatalf("CreateFromMaster: %v", err)
	}
	if cv.SourceType != domain.CVSourceProfile || len(cv.WorkExperiences) != 1 {
		t.Fatalf("unexpected snapshot cv: %+v", cv)
	}

	// Bob cannot read, update, or delete Alice's CV
	if _, err := profRepo.GetOwnedByID(ctx, bob.ID, cv.ID); !errors.Is(err, domain.ErrCVVersionNotFound) {
		t.Fatalf("IDOR: bob read alice CV, got err=%v", err)
	}
	if _, err := profRepo.UpdateOwned(ctx, bob.ID, cv.ID, domain.CVVersionPatch{VersionName: pStr("Pwned")}, "Bob", now+30); !errors.Is(err, domain.ErrCVVersionNotFound) {
		t.Fatalf("IDOR: bob updated alice CV, got err=%v", err)
	}
	if err := profRepo.DeleteOwned(ctx, bob.ID, cv.ID); !errors.Is(err, domain.ErrCVVersionNotFound) {
		t.Fatalf("IDOR: bob deleted alice CV, got err=%v", err)
	}

	// Alice updates & deletes her own CV
	cvUpd, err := profRepo.UpdateOwned(ctx, alice.ID, cv.ID, domain.CVVersionPatch{VersionName: pStr("Staff Platform CV")}, "Alice Smith", now+30)
	if err != nil || cvUpd.VersionName != "Staff Platform CV" {
		t.Fatalf("alice update cv failed: %+v err=%v", cvUpd, err)
	}

	// 4. 10-goroutine concurrent upload-free race test (strictly 1 succeeds, 9 get ErrFreeUploadUsed)
	charlie, err := userRepo.Create(ctx, &domain.User{
		Email:      "charlie@discareer.co.uk",
		FirstName:  "Charlie",
		LastName:   "Free",
		FirebaseID: "fb_charlie",
	})
	if err != nil {
		t.Fatalf("create charlie: %v", err)
	}

	const workers = 10
	var wins, conflicts, otherErrs atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			uuidStr := fmt.Sprintf("33333333-3333-4333-8333-%012d", idx+1)
			_, uErr := profRepo.CreateFromUpload(
				ctx,
				charlie,
				fmt.Sprintf("Free CV %d", idx),
				"https://firebasestorage.googleapis.com/v0/b/b/o/users%2Ffb_charlie%2Fcvs%2Fa.pdf?alt=media",
				"users/fb_charlie/cvs/a.pdf",
				uuidStr,
				"Charlie Free",
				now+40,
				true,
			)
			switch {
			case uErr == nil:
				wins.Add(1)
			case errors.Is(uErr, domain.ErrFreeUploadUsed):
				conflicts.Add(1)
			default:
				t.Errorf("worker %d unexpected err: %v", idx, uErr)
				otherErrs.Add(1)
			}
		}(i)
	}
	wg.Wait()
	if wins.Load() != 1 || conflicts.Load() != workers-1 || otherErrs.Load() != 0 {
		t.Fatalf("upload-free concurrency violation: wins=%d conflicts=%d other=%d", wins.Load(), conflicts.Load(), otherErrs.Load())
	}

	// 5. Non-destructive autofill metadata merge preserves completionFlags
	if err := userRepo.SetCompletionFlag(ctx, alice.ID, domain.CompletionFlagApplications, true, now+50); err != nil {
		t.Fatalf("SetCompletionFlag: %v", err)
	}
	if err := profRepo.UpdateAutofillMetadata(ctx, alice.ID, domain.AutofillPreferencesPatch{
		HasGitHubURL:          true,
		GitHubURL:             pStr("https://github.com/alice"),
		HasDefaultCVVersionID: true,
		DefaultCVVersionID:    &cv.ID,
	}, now+60); err != nil {
		t.Fatalf("UpdateAutofillMetadata: %v", err)
	}
	afUser, afProf, afCVs, err := profRepo.GetAutofillData(ctx, "fb_alice")
	if err != nil || afProf == nil || len(afCVs) != 1 {
		t.Fatalf("GetAutofillData unexpected: user=%+v prof=%+v cvs=%d err=%v", afUser, afProf, len(afCVs), err)
	}
	if _, ok := afUser.UserMetadata["completionFlags"]; !ok {
		t.Fatalf("UpdateAutofillMetadata clobbered completionFlags: %+v", afUser.UserMetadata)
	}
	if _, ok := afUser.UserMetadata["autofill"]; !ok {
		t.Fatalf("missing autofill metadata: %+v", afUser.UserMetadata)
	}

	if err := profRepo.DeleteOwned(ctx, alice.ID, cv.ID); err != nil {
		t.Fatalf("DeleteOwned alice cv: %v", err)
	}

	// 6. Deterministic INC-010 proof: 0 server-side prepared statements!
	var preparedCount int
	if err := userRepo.pool.QueryRow(ctx, `SELECT count(*) FROM pg_prepared_statements`).Scan(&preparedCount); err != nil {
		t.Fatalf("query pg_prepared_statements: %v", err)
	}
	if preparedCount != 0 {
		t.Fatalf("expected 0 pg_prepared_statements under SimpleProtocol (INC-010), got %d", preparedCount)
	}
}
