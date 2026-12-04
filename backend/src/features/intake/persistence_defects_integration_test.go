package intake

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"

	"refratia/backend/src/features/persistence/cases"
	"refratia/backend/src/features/persistence/exams"
	"refratia/backend/src/features/persistence/reconcile"
	"refratia/backend/src/shared/caselayout"
)

// seedCase puts a manifest and one source object under a fresh case id.
func seedCase(t *testing.T, manifest string) (caseID, objectKey string, exists func() bool) {
	t.Helper()
	executionContext, client, bucket := integrationSetup(t)
	caseID = fmt.Sprintf("case-%s-%08x", time.Now().UTC().Format("20060102T150405Z"), time.Now().UnixNano()&0xffffffff)
	cleanupCase(t, executionContext, client, bucket, caseID)
	objectKey = caselayout.CasesPrefix + caseID + "/1-src.pdf"
	for key, body := range map[string]string{caselayout.MarkerKey(caseID): strings.ReplaceAll(manifest, "KEY", objectKey), objectKey: "pdf"} {
		if _, err := client.PutObject(executionContext, &s3.PutObjectInput{Bucket: aws.String(bucket), Key: aws.String(key), Body: strings.NewReader(body)}); err != nil {
			t.Fatal(err)
		}
	}
	exists = func() bool {
		_, err := client.HeadObject(executionContext, &s3.HeadObjectInput{Bucket: aws.String(bucket), Key: aws.String(objectKey)})
		return err == nil
	}
	return
}

func callExams(h func(http.ResponseWriter, *http.Request), method, url string, payload map[string]any) *httptest.ResponseRecorder {
	body, _ := json.Marshal(payload)
	request := httptest.NewRequest(method, url, bytes.NewReader(body))
	request.Header.Set("Authorization", "Bearer t")
	rec := httptest.NewRecorder()
	h(rec, request)
	return rec
}

func confirmExam(caseID, key string) *httptest.ResponseRecorder {
	return callExams(exams.Handler{Database: testHandler.Database, Storage: testHandler.Storage, WriteToken: "t"}.ServeConfirm, http.MethodPost, "/api/exams/confirm",
		map[string]any{"caseId": caseID, "path": key, "filename": "src.pdf", "contentType": "application/pdf", "size": 3})
}

// D1: a source document the manifest references, with no SQL row, must survive a failed confirm.
func TestConfirmNeverDeletesReferencedObjectOnIdentityFailure(t *testing.T) {
	caseID, key, exists := seedCase(t, `{"patient":{"full_name":"SEM NASCIMENTO"},"source_files":[{"path":"KEY","exam":"PENTACAM","eye":"OD"}]}`)
	rec := confirmExam(caseID, key)
	if rec.Code < 400 {
		t.Fatalf("want error, got %d", rec.Code)
	}
	if !exists() {
		t.Fatal("referenced source document was deleted")
	}
}

// D1: when the manifest cannot be read we cannot prove the object is unreferenced.
func TestConfirmNeverDeletesObjectWhenManifestUnreadable(t *testing.T) {
	caseID, key, exists := seedCase(t, "{not json")
	rec := confirmExam(caseID, key)
	if rec.Code < 500 {
		t.Fatalf("want 5xx, got %d", rec.Code)
	}
	if !exists() {
		t.Fatal("object deleted although the manifest could not be read")
	}
}

// D2: undecodable manifest => fail without deleting anything.
func TestDeleteExamWithUnreadableManifestFailsAndKeepsObject(t *testing.T) {
	caseID, key, exists := seedCase(t, "{not json")
	rec := callExams(exams.Handler{Database: testHandler.Database, Storage: testHandler.Storage, WriteToken: "t"}.ServeExams, http.MethodDelete, "/api/exams", map[string]any{"caseId": caseID, "path": key})
	if rec.Code < 500 {
		t.Fatalf("want 5xx, got %d %s", rec.Code, rec.Body.String())
	}
	if !exists() {
		t.Fatal("object deleted while manifest still points at it")
	}
}

// D3: more case prefixes than one ListObjectsV2 page (1000) must all be listed.
func TestListCasesPaginatesBeyondOnePage(t *testing.T) {
	executionContext, client, bucket := integrationSetup(t)
	const total = 1005
	stamp := time.Now().UTC().Format("20060102T150405Z")
	ids := make([]string, total)
	sem := make(chan struct{}, 32)
	done := make(chan error, total)
	for i := range ids {
		ids[i] = fmt.Sprintf("case-%s-%08x", stamp, 0x7e570000+i)
		key := caselayout.MarkerKey(ids[i])
		go func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			_, err := client.PutObject(executionContext, &s3.PutObjectInput{Bucket: aws.String(bucket), Key: aws.String(key), Body: strings.NewReader(`{"patient":{"full_name":"X"}}`)})
			done <- err
		}()
	}
	t.Cleanup(func() {
		for _, id := range ids {
			_, _ = client.DeleteObject(executionContext, &s3.DeleteObjectInput{Bucket: aws.String(bucket), Key: aws.String(caselayout.MarkerKey(id))})
		}
	})
	for range ids {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	rec := httptest.NewRecorder()
	cases.Handler{Database: testHandler.Database, Storage: testHandler.Storage, WriteToken: "t"}.ServeCases(rec, httptest.NewRequest(http.MethodGet, "/api/cases", nil))
	var out struct {
		Cases []struct {
			CaseID string `json:"caseId"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	have := map[string]bool{}
	for _, c := range out.Cases {
		have[c.CaseID] = true
	}
	missing := 0
	for _, id := range ids {
		if !have[id] {
			missing++
		}
	}
	if missing != 0 {
		t.Fatalf("%d of %d cases missing from listing (%d listed)", missing, total, len(out.Cases))
	}
}

// /api/exams lists the exams table: one entry per document, the OD and OS rows
// of an AO document merged back into one.
func TestListExamsShowsOneEntryPerConfirmedDocument(t *testing.T) {
	executionContext, client, bucket := integrationSetup(t)
	status, out := confirm(t, putDraft(t, executionContext, client, bucket, uniqueName(), "1971-03-04", testDocs))
	if status != http.StatusOK {
		t.Fatalf("confirm: %d %v", status, out)
	}
	caseID := out["caseId"].(string)
	cleanupCase(t, executionContext, client, bucket, caseID)

	rec := httptest.NewRecorder()
	exams.Handler{Database: testHandler.Database, Storage: testHandler.Storage}.ServeExams(rec, httptest.NewRequest(http.MethodGet, "/api/exams", nil))
	var listed struct {
		Exams []struct {
			CaseID, Exam, Eye, SignedURL string
			Referenced                   bool
		} `json:"exams"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listed); err != nil {
		t.Fatal(err)
	}
	eyes := map[string]string{}
	for _, item := range listed.Exams {
		if item.CaseID == caseID {
			if !item.Referenced || item.SignedURL == "" {
				t.Errorf("entry %+v", item)
			}
			eyes[item.Exam+"/"+item.Eye] = item.Eye
		}
	}
	want := []string{"iol_calculation/AO", "pentacam_corneal_tomography/OD", "pentacam_corneal_tomography/OS"}
	if len(eyes) != len(want) {
		t.Fatalf("listed %v, want %v", eyes, want)
	}
	for _, key := range want {
		if _, ok := eyes[key]; !ok {
			t.Fatalf("listed %v, want %v", eyes, want)
		}
	}
}

// A document uploaded by hand (unclassified, not in the marker) is listed with
// exam "" (the page shows "Não processado") and is not reconcile garbage.
func TestHandUploadedDocumentIsListedUnprocessedAndNotGarbage(t *testing.T) {
	executionContext, client, bucket := integrationSetup(t)
	caseID, _, _ := seedCase(t, `{"patient":{"full_name":"X"},"source_files":[{"path":"KEY"}]}`)
	manual := caselayout.CaseObjectKey(caseID, "manual.pdf")
	if _, err := client.PutObject(executionContext, &s3.PutObjectInput{Bucket: aws.String(bucket), Key: aws.String(manual), Body: strings.NewReader("pdf")}); err != nil {
		t.Fatal(err)
	}
	row := exams.Exam{CaseID: caseID, PatientName: "X", Filename: "manual.pdf", ExamType: exams.TypeKey(""), ContentType: "application/pdf", Bucket: bucket, ObjectKey: manual, Size: 3}
	if err := testHandler.Database.Create(&row).Error; err != nil {
		t.Fatal(err)
	}

	rec := httptest.NewRecorder()
	exams.Handler{Database: testHandler.Database, Storage: testHandler.Storage}.ServeExams(rec, httptest.NewRequest(http.MethodGet, "/api/exams", nil))
	var listed struct {
		Exams []struct{ Path, Exam string } `json:"exams"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listed); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, item := range listed.Exams {
		if item.Path == manual {
			found = true
			if item.Exam != "" {
				t.Fatalf("hand upload listed as exam %q, want \"\"", item.Exam)
			}
		}
	}
	if !found {
		t.Fatal("hand upload not listed")
	}
	findings, err := reconcile.Run(executionContext, testHandler.Database, client)
	if err != nil {
		t.Fatal(err)
	}
	for _, finding := range findings {
		if finding.Kind == "unreferenced-object" && strings.HasPrefix(finding.Detail, caseID) {
			t.Fatalf("hand upload reported as %v", finding)
		}
	}
}
