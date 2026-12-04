// Package progress streams NDJSON progress events. Its event types and
// statuses are the contract in
// frontend/src/shared/contracts/stream-contract.json (TestFrontendContractMatches).
package progress

import "context"

type Event struct {
	Type           string `json:"type"`
	Percent        int    `json:"percent,omitempty"`
	FilePercent    int    `json:"filePercent,omitempty"`
	Stage          string `json:"stage,omitempty"`
	Message        string `json:"message,omitempty"`
	Filename       string `json:"filename,omitempty"`
	Status         int    `json:"status,omitempty"`
	Payload        any    `json:"payload,omitempty"`
	TaskIdentifier string `json:"taskId,omitempty"`
	TaskLabel      string `json:"taskLabel,omitempty"`
	TaskStatus     string `json:"taskStatus,omitempty"`
	TaskPercent    int    `json:"taskPercent,omitempty"`
}

// Event types: the "type" of each NDJSON line of a progress stream.
const (
	EventRun          = "run"
	EventProgress     = "progress"
	EventTaskProgress = "task_progress"
	EventFileResult   = "file_result"
	EventPartial      = "partial"
	EventResult       = "result"
	EventError        = "error"
	// EventFields carries benchmark fields read before the result.
	EventFields = "fields"
)

const (
	TaskStatusRunning   = "running"
	TaskStatusCompleted = "completed"
	TaskStatusFailed    = "failed"
)

// Statuses of a file_result payload.
const (
	FileExtracted  = "extracted"
	FileIdentified = "identified"
	FilePartial    = "partial"
	FileFailed     = "failed"
)

// Statuses of a file checkpoint check (/api/file-checkpoints/check):
// a reusable result with fields, a stored upload or result without fields, or
// nothing stored.
const (
	CheckpointProcessed = "processed"
	CheckpointSaved     = "saved"
	CheckpointNew       = "new"
)

// CheckpointBatchLimit caps the files of one checkpoint lookup request; the
// frontend splits larger batches by the same number.
const CheckpointBatchLimit = 100

type Reporter func(Event)

type reporterKey struct{}
type rangeKey struct{}
type filenameKey struct{}
type fileProgressRangeKey struct{}

type progressRange struct {
	Start int
	End   int
}

func WithReporter(
	ctx context.Context,
	reporter Reporter,
) context.Context {
	ctx = context.WithValue(
		ctx,
		reporterKey{},
		reporter,
	)

	return context.WithValue(
		ctx,
		rangeKey{},
		progressRange{
			Start: 0,
			End:   100,
		},
	)
}

func currentRange(
	ctx context.Context,
) progressRange {
	if value, ok :=
		ctx.Value(rangeKey{}).(progressRange); ok {

		return value
	}

	return progressRange{
		Start: 0,
		End:   100,
	}
}

func WithRange(
	ctx context.Context,
	start,
	end int,
) context.Context {
	parent := currentRange(ctx)

	if start < 0 {
		start = 0
	}

	if end > 100 {
		end = 100
	}

	if end < start {
		end = start
	}

	width := parent.End - parent.Start

	mapped := progressRange{
		Start: parent.Start +
			width*start/100,

		End: parent.Start +
			width*end/100,
	}

	return context.WithValue(
		ctx,
		rangeKey{},
		mapped,
	)
}

func TrackFileProgress(
	progressContext context.Context,
) context.Context {
	return context.WithValue(
		progressContext,
		fileProgressRangeKey{},
		currentRange(progressContext),
	)
}

func WithFilename(
	ctx context.Context,
	filename string,
) context.Context {
	return context.WithValue(
		ctx,
		filenameKey{},
		filename,
	)
}

func Filename(
	ctx context.Context,
) string {
	value, _ :=
		ctx.Value(filenameKey{}).(string)

	return value
}

func Emit(
	ctx context.Context,
	event Event,
) {
	if event.Percent < 0 {
		event.Percent = 0
	}

	if event.Percent > 100 {
		event.Percent = 100
	}

	scope := currentRange(ctx)

	mappedPercent :=
		scope.Start +
			(scope.End-scope.Start)*event.Percent/100

	if fileProgressRange, hasFileProgressRange :=
		ctx.Value(fileProgressRangeKey{}).(progressRange); hasFileProgressRange &&
		fileProgressRange.End > fileProgressRange.Start {

		filePercent :=
			(mappedPercent - fileProgressRange.Start) *
				100 /
				(fileProgressRange.End - fileProgressRange.Start)

		if filePercent < 0 {
			filePercent = 0
		}

		if filePercent > 100 {
			filePercent = 100
		}

		event.FilePercent = filePercent
	}

	event.Percent = mappedPercent
	send(ctx, event)
}

// send hands event, with the context's filename, to the context's reporter.
func send(ctx context.Context, event Event) {
	reporter, ok := ctx.Value(reporterKey{}).(Reporter)
	if !ok || reporter == nil {
		return
	}
	if event.Filename == "" {
		event.Filename = Filename(ctx)
	}
	reporter(event)
}

func Report(
	ctx context.Context,
	percent int,
	stage,
	message string,
) {
	Emit(
		ctx,
		Event{
			Type:    EventProgress,
			Percent: percent,
			Stage:   stage,
			Message: message,
		},
	)
}

func ReportTask(
	executionContext context.Context,
	taskIdentifier,
	taskLabel,
	taskStatus string,
	taskPercent int,
) {
	if taskPercent < 0 {
		taskPercent = 0
	}

	if taskPercent > 100 {
		taskPercent = 100
	}

	send(executionContext, Event{
		Type:           EventTaskProgress,
		TaskIdentifier: taskIdentifier,
		TaskLabel:      taskLabel,
		TaskStatus:     taskStatus,
		TaskPercent:    taskPercent,
	})
}
