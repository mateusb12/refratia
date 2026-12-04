package progressTracking

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"
	"time"

	"refratia/backend/src/shared/database"
	progress "refratia/backend/src/shared/progress"
	"refratia/backend/src/shared/testenv"
)

var testHandler Handler

func integrationSetup(t *testing.T) {
	t.Helper()
	testenv.RequireIsolated(t)
	openedDatabase, openError := database.Open(context.Background(), database.ConfigFromEnv())
	if openError != nil {
		t.Fatal(openError)
	}
	if migrateError := Migrate(openedDatabase.Gorm); migrateError != nil {
		t.Fatal(migrateError)
	}
	testHandler = Handler{Database: openedDatabase.Gorm}
}

// fakeAnalyze streams like AnalyzeIntake: run ID, one progress event (then
// reports its run ID on started), then waits for release (or cancellation)
// before the result.
func fakeAnalyze(release <-chan struct{}, started chan<- uint) http.HandlerFunc {
	return func(responseWriter http.ResponseWriter, request *http.Request) {
		stream, _ := NewStream(responseWriter)
		run := From(request.Context())
		stream.Attach(run)
		stream.Emit(progress.Event{Type: progress.EventProgress, Percent: 40, Message: "lendo"})
		started <- run.runID
		select {
		case <-release:
			stream.WriteResult(map[string]any{"intakeId": "intake-x"})
		case <-request.Context().Done():
			stream.WriteError(http.StatusBadGateway, request.Context().Err().Error())
		}
	}
}

func startFakeRun(t *testing.T, release chan struct{}) (uint, chan struct{}) {
	t.Helper()
	clientContext, leave := context.WithCancel(context.Background())
	request := httptest.NewRequest(http.MethodPost, "/api/intakes/analyze?stream=1", nil).WithContext(clientContext)
	recorder := httptest.NewRecorder()
	finished, started := make(chan struct{}), make(chan uint, 1)
	go func() {
		testHandler.Audit(KindAnalyze, fakeAnalyze(release, started))(recorder, request)
		close(finished)
	}()
	var runID uint
	select {
	case runID = <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("run did not start")
	}
	if runID == 0 {
		t.Fatal("run row not created")
	}
	leave() // the browser tab closes
	return runID, finished
}

// lineWriter is a streaming ResponseWriter that signals every NDJSON line.
type lineWriter struct {
	header http.Header
	mutex  sync.Mutex
	body   bytes.Buffer
	lines  chan struct{}
}

func (writer *lineWriter) Header() http.Header { return writer.header }
func (writer *lineWriter) WriteHeader(int)     {}
func (writer *lineWriter) Flush()              {}
func (writer *lineWriter) Write(data []byte) (int, error) {
	writer.mutex.Lock()
	defer writer.mutex.Unlock()
	for range bytes.Count(data, []byte("\n")) {
		writer.lines <- struct{}{}
	}
	return writer.body.Write(data)
}

// streamEvents reconnects to the run; lines (buffered, may be nil) receives
// one signal per event as it is streamed.
func streamEvents(t *testing.T, runID uint, lines chan struct{}) []progress.Event {
	t.Helper()
	if lines == nil {
		lines = make(chan struct{}, 64)
	}
	request := httptest.NewRequest(http.MethodGet, "/api/intakes/runs/"+strconv.Itoa(int(runID))+"/stream", nil)
	writer := &lineWriter{header: http.Header{}, lines: lines}
	testHandler.ServeRun(writer, request)
	var events []progress.Event
	scanner := bufio.NewScanner(bytes.NewReader(writer.body.Bytes()))
	for scanner.Scan() {
		var event progress.Event
		if json.Unmarshal(scanner.Bytes(), &event) != nil {
			t.Fatalf("bad event line %q", scanner.Text())
		}
		events = append(events, event)
	}
	return events
}

func TestAnalyzeRunOutlivesTheBrowserAndReplays(t *testing.T) {
	integrationSetup(t)
	release := make(chan struct{})
	runID, finished := startFakeRun(t, release)

	// Reconnect while running: replays the run and progress, then follows.
	replayed, lines := make(chan []progress.Event), make(chan struct{}, 64)
	go func() { replayed <- streamEvents(t, runID, lines) }()
	for range 2 { // run + progress replayed: the reconnect now follows live
		select {
		case <-lines:
		case <-time.After(5 * time.Second):
			t.Fatal("replay did not start")
		}
	}
	close(release)
	<-finished
	events := <-replayed
	if len(events) != 3 || events[0].Type != progress.EventRun || events[1].Percent != 40 || events[2].Type != progress.EventResult {
		t.Fatalf("live replay: %+v", events)
	}

	// After it ended, the outcome comes from the table.
	var row IntakeRun
	testHandler.Database.First(&row, runID)
	if row.Status != RunDone {
		t.Fatalf("status %q, details %s", row.Status, row.Details)
	}
	events = streamEvents(t, runID, nil)
	if len(events) != 1 || events[0].Type != "result" {
		t.Fatalf("stored replay: %+v", events)
	}
	if payload, _ := events[0].Payload.(map[string]any); payload["intakeId"] != "intake-x" {
		t.Fatalf("stored result: %+v", events[0].Payload)
	}
}

func TestAnalyzeRunCancel(t *testing.T) {
	integrationSetup(t)
	runID, finished := startFakeRun(t, make(chan struct{}))
	request := httptest.NewRequest(http.MethodPost, "/api/intakes/runs/"+strconv.Itoa(int(runID))+"/cancel", nil)
	testHandler.ServeRun(httptest.NewRecorder(), request)
	select {
	case <-finished:
	case <-time.After(5 * time.Second):
		t.Fatal("cancel did not stop the run")
	}
	var row IntakeRun
	testHandler.Database.First(&row, runID)
	if row.Status != RunCancelled {
		t.Fatalf("status %q", row.Status)
	}
	if events := streamEvents(t, runID, nil); len(events) != 1 || events[0].Type != "error" {
		t.Fatalf("cancelled replay: %+v", events)
	}
}

func TestMigrateMovesProcessingAudits(t *testing.T) {
	integrationSetup(t)
	gormDB := testHandler.Database
	if err := gormDB.Exec(`CREATE TABLE processing_audits (id bigserial PRIMARY KEY, kind text NOT NULL, intake_id text NOT NULL DEFAULT '', details jsonb NOT NULL, created_at timestamptz)`).Error; err != nil {
		t.Fatal(err)
	}
	if err := gormDB.Exec(`INSERT INTO processing_audits (kind, intake_id, details, created_at) VALUES
		('analyze', 'intake-migrated-ok', '{"http_status": 200}', now()),
		('analyze', 'intake-migrated-bad', '{"http_status": 200, "error": "boom"}', now())`).Error; err != nil {
		t.Fatal(err)
	}
	if err := Migrate(gormDB); err != nil {
		t.Fatal(err)
	}
	if gormDB.Migrator().HasTable("processing_audits") {
		t.Fatal("processing_audits still exists")
	}
	for intakeID, status := range map[string]string{"intake-migrated-ok": RunDone, "intake-migrated-bad": RunFailed} {
		var row IntakeRun
		if err := gormDB.Where("intake_id = ?", intakeID).Last(&row).Error; err != nil || row.Status != status {
			t.Fatalf("%s: %v status %q", intakeID, err, row.Status)
		}
	}
}

// Only an extraction outlives its request: the analyze route's pre-steps
// (identity, anonymize) stop when the client leaves and record their kind.
func TestPreStepRunsEndWithTheirRequest(t *testing.T) {
	integrationSetup(t)
	for _, kind := range []Kind{KindIdentity, KindAnonymize} {
		clientContext, leave := context.WithCancel(context.Background())
		request := httptest.NewRequest(http.MethodPost, "/api/intakes/analyze", nil).WithContext(clientContext)
		var runID uint
		stopped := false
		handler := func(_ http.ResponseWriter, request *http.Request) {
			runID = From(request.Context()).runID
			leave()
			select {
			case <-request.Context().Done():
				stopped = true
			case <-time.After(5 * time.Second):
			}
		}
		testHandler.Audit(kind, handler)(httptest.NewRecorder(), request)
		var row IntakeRun
		if err := testHandler.Database.First(&row, runID).Error; err != nil {
			t.Fatal(err)
		}
		if !stopped || row.Kind != kind {
			t.Fatalf("%s: stopped=%v kind=%q", kind, stopped, row.Kind)
		}
	}
}
