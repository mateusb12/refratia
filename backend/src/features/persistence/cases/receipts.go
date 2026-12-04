package cases

import (
	"context"
	"encoding/json"
	"log"

	patientfeature "refratia/backend/src/features/persistence/patient"
	"refratia/backend/src/shared/caselayout"
	"refratia/backend/src/shared/fileStorage"
)

type ConfirmationReceipt struct {
	CaseID      string `json:"caseId"`
	AnalysisKey string `json:"analysisKey"`
	Action      string `json:"action"`
}

const maxReceiptSize = 64 << 10

// FindExistingPatientCase scans every case marker for the patient of incoming.
// ponytail: O(cases); confirm looks up patients.case_id first and only falls
// back to this scan for legacy cases without a row.
func FindExistingPatientCase(ctx context.Context, store *fileStorage.Repository, incoming map[string]any) (string, map[string]any, bool, error) {
	identity, ok := patientfeature.Identity(incoming)
	if !ok {
		return "", nil, false, nil
	}
	var foundID string
	var foundAnalysis map[string]any
	for caseID, listError := range caselayout.CaseIDs(ctx, store) {
		if listError != nil {
			return "", nil, false, listError
		}
		analysis, loadError := caselayout.LoadMarker(ctx, store, caseID)
		if loadError != nil {
			if fileStorage.IsNotFound(loadError) || fileStorage.IsCorrupt(loadError) {
				// Um case sem marcador ou corrompido não impede os demais,
				// mas fica registrado (sem PII: só o id do case).
				log.Printf("identity scan: skipping unreadable case %s: %v", caseID, loadError)
				continue
			}
			// Falha de storage: não podemos afirmar que o paciente não existe.
			return "", nil, false, loadError
		}
		// Duplicatas legadas do mesmo paciente: vale o case lexicograficamente
		// mais recente. Nada é apagado automaticamente.
		if existing, identifiable := patientfeature.Identity(analysis); identifiable && existing == identity && caseID > foundID {
			foundID, foundAnalysis = caseID, analysis
		}
	}
	return foundID, foundAnalysis, foundID != "", nil
}

// LoadConfirmationReceipt reports found=false for a missing, unreadable or
// incomplete receipt; a storage failure is an error.
func LoadConfirmationReceipt(ctx context.Context, store *fileStorage.Repository, intakeID string) (ConfirmationReceipt, bool, error) {
	var receipt ConfirmationReceipt
	err := store.ReadJSON(ctx, caselayout.ConfirmationKey(intakeID), maxReceiptSize, &receipt)
	if fileStorage.IsNotFound(err) || fileStorage.IsCorrupt(err) {
		return ConfirmationReceipt{}, false, nil
	}
	if err != nil {
		return ConfirmationReceipt{}, false, err
	}
	if receipt.CaseID == "" || receipt.AnalysisKey == "" {
		return ConfirmationReceipt{}, false, nil
	}
	return receipt, true, nil
}

func StoreConfirmationReceipt(ctx context.Context, store *fileStorage.Repository, intakeID string, receipt ConfirmationReceipt) error {
	raw, err := json.Marshal(receipt)
	if err != nil {
		return err
	}
	return store.Put(ctx, caselayout.ConfirmationKey(intakeID), raw, "application/json")
}
