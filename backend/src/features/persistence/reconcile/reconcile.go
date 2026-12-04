// Package reconcile finds the drift the commit protocol (no distributed
// transaction) can leave behind. It is REPORT-ONLY: it deletes nothing.
//
//	garage-case-without-sql             case folder with a marker but no patients.case_id row
//	sql-case-without-marker             patients.case_id whose case has no paciente_compilado.json
//	case-without-marker                 case folder without paciente_compilado.json
//	unreadable-marker                   paciente_compilado.json that does not decode
//	unreferenced-object                 object in a case folder neither referenced by the marker nor in exams (manual uploads have a row)
//	referenced-object-without-exam-row  object the marker references with no exams row (not listed in /api/exams)
//	exam-without-object                 exams row whose object is missing in Garage
//
// Findings carry case ids only (no patient names).
package reconcile

import (
	"context"
	"path"

	"github.com/aws/aws-sdk-go-v2/aws"
	"gorm.io/gorm"

	"refratia/backend/src/features/persistence/exams"
	patientfeature "refratia/backend/src/features/persistence/patient"
	"refratia/backend/src/shared/caselayout"
	"refratia/backend/src/shared/fileStorage"
)

type Finding struct{ Kind, Detail string }

func Run(ctx context.Context, db *gorm.DB, store *fileStorage.Repository) ([]Finding, error) {
	objects := map[string][]string{}
	for object, err := range store.ListAll(ctx, caselayout.CasesPrefix) {
		if err != nil {
			return nil, err
		}
		key := aws.ToString(object.Key)
		caseID, _ := caselayout.CaseIDOf(key)
		objects[caseID] = append(objects[caseID], key)
	}

	var linked []string
	if err := db.Model(&patientfeature.Patient{}).Where("case_id <> ''").Pluck("case_id", &linked).Error; err != nil {
		return nil, err
	}
	inSQL := map[string]bool{}
	for _, id := range linked {
		inSQL[id] = true
	}
	var rows []exams.Exam
	if err := db.Select("case_id", "object_key").Where("bucket = ?", store.Bucket).Find(&rows).Error; err != nil {
		return nil, err
	}
	hasRow := map[string]bool{}
	for _, row := range rows {
		hasRow[row.ObjectKey] = true
	}

	var findings []Finding
	report := func(kind, detail string) { findings = append(findings, Finding{kind, detail}) }

	existing := map[string]bool{}
	for caseID, keys := range objects {
		marker := caselayout.MarkerKey(caseID)
		hasMarker := false
		for _, key := range keys {
			existing[key] = true
			hasMarker = hasMarker || key == marker
		}
		if !hasMarker {
			report("case-without-marker", caseID)
			continue
		}
		if !inSQL[caseID] {
			report("garage-case-without-sql", caseID)
		}
		analysis, err := caselayout.LoadMarker(ctx, store, caseID)
		if fileStorage.IsCorrupt(err) {
			report("unreadable-marker", caseID)
			continue
		}
		if err != nil {
			return nil, err
		}
		referenced := caselayout.ReferencedPaths(analysis)
		for _, key := range keys {
			switch {
			case key == marker:
			case !referenced[key] && !hasRow[key]:
				base := path.Base(key)
				report("unreferenced-object", caseID+"\t"+base[:min(len(base), 12)]+"…")
			case referenced[key] && !hasRow[key]:
				report("referenced-object-without-exam-row", caseID)
			}
		}
	}
	for _, id := range linked {
		if _, ok := objects[id]; !ok {
			report("sql-case-without-marker", id)
		}
	}
	for _, row := range rows {
		if !existing[row.ObjectKey] {
			report("exam-without-object", row.CaseID)
		}
	}
	return findings, nil
}
