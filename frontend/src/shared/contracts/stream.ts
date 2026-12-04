// NDJSON progress streams: mirrors backend shared/progress.Event and the event types the intake
// (/api/intakes/analyze, /api/intakes/runs/{id}/stream) and benchmark (/api/benchmark/extract-fields) routes emit.
// stream-contract.json is the contract; TypeScript widens JSON imports to string, so the literals are repeated here
// and tests/contracts.test.mjs (frontend) and progress.TestFrontendContractMatches (backend) fail when they drift.
export const STREAM_EVENT = {
  run: 'run',
  progress: 'progress',
  taskProgress: 'task_progress',
  partial: 'partial',
  fileResult: 'file_result',
  fields: 'fields',
  error: 'error',
  result: 'result',
} as const

export type StreamEventType = (typeof STREAM_EVENT)[keyof typeof STREAM_EVENT]

export const TASK_STATUSES = ['running', 'completed', 'failed'] as const
export type TaskStatus = (typeof TASK_STATUSES)[number]

/** Statuses the backend puts in a file_result payload (local extraction, checkpoint reuse, anonymizer). */
export const FILE_RESULT_STATUSES = ['extracted', 'identified', 'partial', 'failed'] as const
export type FileResultStatus = (typeof FILE_RESULT_STATUSES)[number]

/** POST /api/file-checkpoints/check statuses. */
export const CHECKPOINT_STATUSES = ['processed', 'saved', 'new'] as const
export type FileCheckpointStatus = (typeof CHECKPOINT_STATUSES)[number]

/** Most files one POST /api/file-checkpoints/check accepts. */
export const CHECKPOINT_BATCH_LIMIT = 100

export interface StreamEvent {
  type?: StreamEventType
  percent?: number
  filePercent?: number
  stage?: string
  message?: string
  filename?: string
  status?: number
  payload?: unknown
  taskId?: string
  taskLabel?: string
  taskStatus?: TaskStatus
  taskPercent?: number
}
