package cases

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"path"

	"gorm.io/gorm"

	"refratia/backend/src/features/persistence/exams"
	patientfeature "refratia/backend/src/features/persistence/patient"
	"refratia/backend/src/shared/caselayout"
	"refratia/backend/src/shared/examtype"
	"refratia/backend/src/shared/fileStorage"
	"refratia/backend/src/shared/profiling"
)

// Draft is an analyzed intake ready to create, or join, its patient's case.
type Draft struct {
	IdentityKey, FullName, BirthDate string
	// DefaultCaseID is the case created when the patient has none.
	DefaultCaseID string
	// Analysis describes Files: each file has the source_files entry with
	// its sha256.
	Analysis map[string]any
	Files    []DraftFile
}

type DraftFile struct {
	Key         string // the draft object
	Filename    string // the name the exam rows show
	SHA256      string
	ContentType string
	Size        int64
	ExamType    string // filename label or contract key
	Eye         string
}

// ConfirmError is a confirm failure with the HTTP status and message to answer.
type ConfirmError struct {
	Status  int
	Message string
}

func (failure *ConfirmError) Error() string { return failure.Message }

// Confirm is the commit protocol (C3). Inside one SQL transaction, holding the
// patient row lock (SELECT ... FOR UPDATE): copy the draft objects to keys
// deterministic per intake, write the patient and exam rows, and write the
// case marker last. The row lock is the mutex for the marker's
// read-merge-write, so concurrent confirms of the same patient serialize
// instead of creating two cases or losing an update; that is why the marker
// is not written after COMMIT, where the lock is already released.
//
// Any failure before the marker write leaves it untouched. If the transaction
// fails after it (COMMIT itself), the previous marker bytes are put back (a
// new marker is deleted). A crash between the marker write and COMMIT leaves a
// marker referencing objects without rows: cmd/reconcile reports it, and a
// retry of the same intake (no receipt, draft kept) converges because the
// merge deduplicates by SHA-256. Copied objects of a failed attempt are
// garbage the retry overwrites.
// ponytail: the row lock is held across Garage I/O (fine at clinic scale), and
// the restore after a failed COMMIT runs outside the lock; switch to If-Match
// writes if contention ever shows.
func Confirm(ctx context.Context, db *gorm.DB, store *fileStorage.Repository, draft Draft) (ConfirmationReceipt, error) {
	sources, err := sourcesBySHA(draft)
	if err != nil {
		return ConfirmationReceipt{}, err
	}
	var receipt ConfirmationReceipt
	var markerKey string
	var previousMarker []byte // nil: the case had no marker
	markerWritten := false
	// sql.transaction is BEGIN..COMMIT, i.e. how long the patient row lock is
	// held; the Garage calls inside it show up as their own garage.* spans.
	transactionSpan := profiling.Start(ctx, "sql.transaction")
	phases := profiling.StartPhases(ctx, "confirm.tx")
	defer phases.End()
	err = db.Transaction(func(transaction *gorm.DB) error {
		phases.Next("lock")
		patient, err := patientfeature.Lock(transaction, draft.IdentityKey, draft.FullName, draft.BirthDate)
		if err != nil {
			return err
		}

		phases.Next("load_case")
		caseID, action, existing, existingRaw, err := resolveCase(ctx, store, patient.CaseID, draft)
		if err != nil {
			return err
		}
		markerKey, previousMarker = caselayout.MarkerKey(caseID), existingRaw

		phases.Next("copy_objects")
		copied := make([]DraftFile, 0, len(draft.Files))
		copiedKeys := make([]string, 0, len(draft.Files))
		for _, file := range draft.Files {
			key := caselayout.CaseObjectKey(caseID, path.Base(file.Key))
			if copyErr := store.Copy(ctx, file.Key, key, file.ContentType); copyErr != nil {
				store.Cleanup(ctx, copiedKeys)
				return &ConfirmError{http.StatusBadGateway, "não foi possível confirmar os arquivos"}
			}
			copiedKeys = append(copiedKeys, key)
			file.Key = key
			copied = append(copied, file)
			sources[file.SHA256]["path"] = key
		}

		phases.Next("merge")
		final := draft.Analysis
		if existing != nil {
			final = patientfeature.Merge(existing, draft.Analysis)
		}
		exams.ClassifySourceFiles(final)
		compiled, marshalErr := json.MarshalIndent(final, "", "  ")
		if marshalErr != nil {
			store.Cleanup(ctx, copiedKeys)
			return &ConfirmError{http.StatusInternalServerError, "não foi possível montar o JSON compilado"}
		}

		// Re-sending exactly the same file deduplicates source_files by
		// SHA-256: its redundant copy is not referenced and gets no row.
		referenced := caselayout.ReferencedPaths(final)
		orphaned := []string{}
		rows := make([]exams.Exam, 0, len(copied))
		for _, file := range copied {
			if !referenced[file.Key] {
				orphaned = append(orphaned, file.Key)
				continue
			}
			for _, eye := range examtype.DocumentEyes(file.Eye) {
				rows = append(rows, exams.Exam{
					CaseID:      caseID,
					PatientID:   &patient.ID,
					PatientName: draft.FullName,
					Filename:    file.Filename,
					ExamType:    exams.TypeKey(file.ExamType),
					Eye:         eye,
					ContentType: file.ContentType,
					Bucket:      store.Bucket,
					ObjectKey:   file.Key,
					Size:        file.Size,
					Referenced:  true,
				})
			}
		}

		phases.Next("sql_writes")
		if err := patientfeature.Save(transaction, patient, draft.FullName, draft.BirthDate, caseID); err != nil {
			return fmt.Errorf("update patient: %w", err)
		}
		if err := exams.UpsertRows(transaction, rows); err != nil {
			return fmt.Errorf("upsert exams: %w", err)
		}
		// Documents replaced in the merge (same exam+eye) leave SQL with the
		// marker; unreferenced hand-uploaded documents stay.
		stale := transaction.Where("case_id = ? AND referenced = ?", caseID, true)
		if len(referenced) > 0 {
			keys := make([]string, 0, len(referenced))
			for key := range referenced {
				keys = append(keys, key)
			}
			stale = stale.Where("object_key NOT IN ?", keys)
		}
		if err := stale.Delete(&exams.Exam{}).Error; err != nil {
			return fmt.Errorf("prune exams: %w", err)
		}

		phases.Next("put_compiled")
		if putErr := store.Put(ctx, markerKey, compiled, "application/json"); putErr != nil {
			store.Cleanup(ctx, copiedKeys)
			return &ConfirmError{http.StatusBadGateway, "não foi possível armazenar o JSON compilado"}
		}
		markerWritten = true
		store.Cleanup(ctx, orphaned)

		receipt = ConfirmationReceipt{CaseID: caseID, AnalysisKey: markerKey, Action: action}
		phases.Next("commit")
		return nil
	})
	if err != nil && markerWritten {
		restoreMarker(ctx, store, markerKey, previousMarker)
	}
	phases.End()
	transactionSpan.End(err)
	return receipt, err
}

// sourcesBySHA maps each draft file to its source_files entry. A file without
// one (or a duplicate) is rejected before anything is written.
func sourcesBySHA(draft Draft) (map[string]map[string]any, error) {
	entries, _ := draft.Analysis["source_files"].([]any)
	bySHA := map[string]map[string]any{}
	for _, raw := range entries {
		if source, ok := raw.(map[string]any); ok {
			if sha, _ := source["sha256"].(string); sha != "" {
				bySHA[sha] = source
			}
		}
	}
	matched := map[string]map[string]any{}
	for _, file := range draft.Files {
		source, found := bySHA[file.SHA256]
		if !found || matched[file.SHA256] != nil {
			return nil, &ConfirmError{http.StatusUnprocessableEntity, "os arquivos não correspondem ao JSON analisado"}
		}
		matched[file.SHA256] = source
	}
	return matched, nil
}

// restoreMarker puts back the marker a failed transaction had replaced, or
// deletes the one it had created.
func restoreMarker(ctx context.Context, store *fileStorage.Repository, key string, previous []byte) {
	var err error
	if previous == nil {
		err = store.Delete(ctx, key)
	} else {
		err = store.Put(ctx, key, previous, "application/json")
	}
	if err != nil {
		// Only the key's case id is meaningful; no patient data is logged.
		log.Printf("confirm: marker rollback failed for %s: %v", path.Dir(key), err)
	}
}

// resolveCase picks the case the draft goes into: the one linked to the
// patient row, else (legacy cases without a row) the one the marker scan
// finds, else a new one.
// It also returns the stored marker bytes (nil for a new case).
func resolveCase(ctx context.Context, store *fileStorage.Repository, linkedCaseID string, draft Draft) (string, string, map[string]any, []byte, error) {
	unavailable := &ConfirmError{http.StatusBadGateway, "não foi possível verificar pacientes existentes"}
	if linkedCaseID != "" {
		stored, raw, err := caselayout.LoadMarkerBytes(ctx, store, linkedCaseID)
		if err == nil {
			return linkedCaseID, "updated", stored, raw, nil
		}
		if !fileStorage.IsNotFound(err) {
			return "", "", nil, nil, unavailable
		}
	}
	legacyID, _, found, err := FindExistingPatientCase(ctx, store, draft.Analysis)
	if err != nil {
		return "", "", nil, nil, unavailable
	}
	if !found {
		return draft.DefaultCaseID, "created", nil, nil, nil
	}
	legacy, raw, err := caselayout.LoadMarkerBytes(ctx, store, legacyID)
	if err != nil {
		return "", "", nil, nil, unavailable
	}
	return legacyID, "updated", legacy, raw, nil
}
