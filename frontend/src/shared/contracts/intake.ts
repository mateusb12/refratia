import type { Eye, ExamKey } from './examCatalog'
import type { FileCheckpointStatus, FileResultStatus } from './stream'

export type { FileCheckpointStatus, FileResultStatus }

/** One file of POST /api/intakes/inspect → { files }; mirrors backend classification.FileInspection. */
export interface IntakeInspection {
  filename: string
  sha256: string
  contentType: string
  size: number
  pages?: number
  width?: number
  height?: number
  recognizedExamType?: ExamKey
  recognizedEye?: Eye
  filenameConflict?: boolean
  candidates: Array<{ examType: ExamKey; score: number; reason: string }>
}

/** The analyze form's `classifications` items; mirrors backend classification.Classification. */
export interface IntakeClassification {
  sha256: string
  examType: ExamKey | ''
  eye: Eye | ''
}

/** One file of POST /api/file-checkpoints/check → { files }, in request order. */
export interface FileCheckpoint {
  filename: string
  sha256: string
  status: FileCheckpointStatus
  examType?: string
  eye?: string
  extractedFields?: string[]
}

/** GET /api/intakes/engines → { claude }. */
export interface ClaudeEngineStatus {
  available: boolean
  mode?: 'live' | 'fixture'
  model?: string
  reason?: string
}

/** POST /api/intakes/analyze?phase=identity: identity read by local OCR of the original EyeSuite. */
export interface ClaudeIdentityResponse {
  fullName?: string
  birthDate?: string
}

export interface FileResultPayload {
  filename?: string
  examType?: string
  eye?: string
  status?: FileResultStatus
  message?: string
}

/** 409 body of POST /api/intakes/confirm when the patient may already exist. */
export interface IdentityReviewCandidate {
  caseId: string
  name: string
}
