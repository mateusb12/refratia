import type { FileResultPayload, FileResultStatus } from '../../shared/contracts/intake'
import { STREAM_EVENT, type StreamEvent } from '../../shared/contracts/stream'
import { clampPercent } from '../../shared/format'

export type IntakeFileProcessingStatus = 'waiting' | 'processing' | 'extracted' | 'identified' | 'failed'

// The UI has no rendering of its own for 'partial' (specular microscopy with fields missing): shown as identified.
const FILE_RESULT_DISPLAY: Record<FileResultStatus, IntakeFileProcessingStatus> = {
  extracted: 'extracted',
  identified: 'identified',
  partial: 'identified',
  failed: 'failed',
}

export interface IntakeFileProgressState {
  percent: number
  status: IntakeFileProcessingStatus
  stage: string
  message: string
  examType?: string
  eye?: string
  startedAtMs?: number
  finishedAtMs?: number
}

export const WAITING_FILE_PROGRESS: IntakeFileProgressState = { percent: 0, status: 'waiting', stage: '', message: 'Aguardando processamento' }

export const isFinalStatus = (status: IntakeFileProcessingStatus | undefined) =>
  status === 'extracted' || status === 'identified' || status === 'failed'

// Keyed by filename: backend stream events identify files by name, not by sha256.
export function createInitialIntakeFileProgress(filenames: string[]): Record<string, IntakeFileProgressState> {
  return Object.fromEntries(filenames.map((name) => [name, WAITING_FILE_PROGRESS]))
}

export function updateIntakeFileProgress(
  current: Record<string, IntakeFileProgressState>,
  event: StreamEvent,
): Record<string, IntakeFileProgressState> {
  const result = event.payload && typeof event.payload === 'object' ? event.payload as FileResultPayload : undefined
  const filename = event.filename || result?.filename
  if (!filename) return current

  const previous = current[filename] ?? WAITING_FILE_PROGRESS
  const now = Date.now()

  if (event.type === STREAM_EVENT.progress) {
    if (isFinalStatus(previous.status)) return current
    return {
      ...current,
      [filename]: {
        ...previous,
        startedAtMs: previous.startedAtMs ?? now,
        percent: typeof event.filePercent === 'number' ? clampPercent(event.filePercent) : previous.percent,
        status: 'processing',
        stage: event.stage ?? previous.stage,
        message: event.message ?? previous.message,
      },
    }
  }

  if (event.type !== STREAM_EVENT.fileResult) return current

  return {
    ...current,
    [filename]: {
      ...previous,
      percent: 100,
      // The backend sends only FileResultStatus values; anything else keeps the old 'identified' rendering.
      status: (result?.status && FILE_RESULT_DISPLAY[result.status]) || 'identified',
      startedAtMs: previous.startedAtMs ?? now,
      finishedAtMs: now,
      stage: result?.examType || event.stage || previous.stage,
      message: result?.message || event.message || previous.message,
      examType: result?.examType || previous.examType,
      eye: result?.eye || previous.eye,
    },
  }
}
