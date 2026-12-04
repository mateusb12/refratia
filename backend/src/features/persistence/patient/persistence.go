package patient

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Patient stores normalized identity metadata used to search and group cases.
// Detailed source evidence remains in the Garage analysis artifact.
type Patient struct {
	ID          uint   `gorm:"primaryKey"`
	IdentityKey string `gorm:"not null;uniqueIndex"`
	// CaseID is the Garage case of this patient (one case per patient).
	// Empty for legacy rows created before the column existed.
	CaseID    string `gorm:"not null;default:'';index"`
	FullName  string `gorm:"not null;index"`
	BirthDate string `gorm:"not null;index"`
	CreatedAt time.Time
	UpdatedAt time.Time
}

func Migrate(db *gorm.DB) error {
	return db.AutoMigrate(&Patient{})
}

var ErrIdentity = errors.New("patient identity is incomplete or conflicting")

// IdentityFromAnalysis validates the identity of an analysis. It touches no
// store, so it can run before any Garage write.
func IdentityFromAnalysis(analysis map[string]any) (identityKey, fullName, birthDate string, errorValue error) {
	if analysis == nil {
		return "", "", "", errors.New("patient analysis is missing")
	}
	identityKey, identifiable := Identity(analysis)
	if !identifiable {
		return "", "", "", ErrIdentity
	}
	if _, ok := analysis["patient"].(map[string]any); !ok {
		return "", "", "", ErrIdentity
	}
	fullName, _ = ResolveName(analysis)
	fullName = strings.TrimSpace(fullName)
	birthDate, ok := CanonicalBirthDate(analysis)
	if fullName == "" || !ok {
		return "", "", "", ErrIdentity
	}
	return identityKey, fullName, birthDate, nil
}

// Lock returns the patient row locked FOR UPDATE inside transaction, creating
// it first when needed. INSERT ... ON CONFLICT DO NOTHING + SELECT FOR UPDATE
// makes concurrent confirms of the same patient serialize on the row (the loser
// waits for the winner's commit) instead of racing on a find-then-create.
func Lock(transaction *gorm.DB, identityKey, fullName, birthDate string) (*Patient, error) {
	if createError := transaction.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "identity_key"}},
		DoNothing: true,
	}).Create(&Patient{IdentityKey: identityKey, FullName: fullName, BirthDate: birthDate}).Error; createError != nil {
		return nil, fmt.Errorf("create patient: %w", createError)
	}
	var patient Patient
	if lockError := transaction.Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("identity_key = ?", identityKey).First(&patient).Error; lockError != nil {
		return nil, fmt.Errorf("lock patient: %w", lockError)
	}
	return &patient, nil
}

// Save updates the display fields and links the case (only when the row has
// none yet: one case per patient).
func Save(transaction *gorm.DB, patient *Patient, fullName, birthDate, caseID string) error {
	patient.FullName, patient.BirthDate = fullName, birthDate
	if patient.CaseID == "" {
		patient.CaseID = caseID
	}
	return transaction.Save(patient).Error
}

// UpsertFromAnalysis is the standalone (manual exam) path: validate, lock and
// update the patient inside transaction.
func UpsertFromAnalysis(transaction *gorm.DB, analysis map[string]any, caseID string) (*Patient, error) {
	identityKey, fullName, birthDate, identityError := IdentityFromAnalysis(analysis)
	if identityError != nil {
		return nil, identityError
	}
	patient, lockError := Lock(transaction, identityKey, fullName, birthDate)
	if lockError != nil {
		return nil, lockError
	}
	if saveError := Save(transaction, patient, fullName, birthDate, caseID); saveError != nil {
		return nil, fmt.Errorf("update patient: %w", saveError)
	}
	return patient, nil
}

// IdentityCandidates is what the duplicate-patient rule knows about an
// identity: whether a patient row with that exact key exists, the other
// patients with the same birth date and a different name key (possible OCR
// typo or a namesake: flagged, never merged), and the subset of those whose
// names are similar (possible typo of the same person).
type IdentityCandidates struct {
	Exact       bool
	SameBirth   []Patient
	SimilarName []Patient
}

// Candidates runs the duplicate-patient lookup once for both its users: the
// intake preview warns on every SameBirth patient; the commit asks for a
// decision when there is no Exact row and SimilarName is not empty.
func Candidates(sqlDatabase *gorm.DB, identityKey, birthDate, fullName string) (IdentityCandidates, error) {
	var result IdentityCandidates
	var exact int64
	if errorValue := sqlDatabase.Model(&Patient{}).Where("identity_key = ?", identityKey).Count(&exact).Error; errorValue != nil {
		return result, errorValue
	}
	result.Exact = exact > 0
	if errorValue := sqlDatabase.Where("birth_date = ? AND identity_key <> ?", birthDate, identityKey).Limit(5).Find(&result.SameBirth).Error; errorValue != nil {
		return result, errorValue
	}
	for _, other := range result.SameBirth {
		if NamesSimilar(other.FullName, fullName) {
			result.SimilarName = append(result.SimilarName, other)
		}
	}
	return result, nil
}
