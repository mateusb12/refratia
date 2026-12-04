package reconcile

import (
	"context"
	"testing"

	"refratia/backend/src/features/persistence/exams"
	patientfeature "refratia/backend/src/features/persistence/patient"
	"refratia/backend/src/shared/caselayout"
	"refratia/backend/src/shared/database"
	"refratia/backend/src/shared/fileStorage/memstore"
	"refratia/backend/src/shared/testenv"
)

// Rows of another bucket are not this store's objects: no exam-without-object.
func TestRunIgnoresOtherBuckets(t *testing.T) {
	testenv.RequireIsolated(t)
	opened, err := database.Open(context.Background(), database.ConfigFromEnv())
	if err != nil {
		t.Fatal(err)
	}
	defer opened.Close()
	db := opened.Gorm
	if err := patientfeature.Migrate(db); err != nil {
		t.Fatal(err)
	}
	if err := exams.Migrate(db); err != nil {
		t.Fatal(err)
	}
	const caseID = "case-20260101T000000Z-0f0f0f0f"
	t.Cleanup(func() { db.Where("case_id = ?", caseID).Delete(&exams.Exam{}) })
	db.Where("case_id = ?", caseID).Delete(&exams.Exam{})
	for _, bucket := range []string{"test", "other"} {
		row := exams.Exam{CaseID: caseID, PatientName: "A", Filename: "f", ExamType: exams.Unclassified, ContentType: "application/pdf",
			Bucket: bucket, ObjectKey: caselayout.CaseObjectKey(caseID, bucket+".pdf"), Size: 1}
		if err := db.Create(&row).Error; err != nil {
			t.Fatal(err)
		}
	}
	repository, _ := memstore.New() // bucket "test", empty
	findings, err := Run(context.Background(), db, repository)
	if err != nil {
		t.Fatal(err)
	}
	missing := 0
	for _, finding := range findings {
		if finding.Kind == "exam-without-object" && finding.Detail == caseID {
			missing++
		}
	}
	if missing != 1 {
		t.Fatalf("exam-without-object for %s: %d, want 1 (bucket test only)", caseID, missing)
	}
}
