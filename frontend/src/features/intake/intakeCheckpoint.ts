import { request } from '../../shared/api'
import type { FileCheckpoint, IntakeClassification } from '../../shared/contracts/intake'
import { CHECKPOINT_BATCH_LIMIT, CHECKPOINT_STATUSES } from '../../shared/contracts/stream'

export interface IntakeFile {
  file: File
  sha256: string
  previewUrl: string
}

export async function calculateFileSHA256(file: File) {
  const digest = await crypto.subtle.digest('SHA-256', await file.arrayBuffer())
  return Array.from(new Uint8Array(digest), (byte) => byte.toString(16).padStart(2, '0')).join('')
}

const isCheckpointStatus = (value: unknown) => (CHECKPOINT_STATUSES as readonly unknown[]).includes(value)

/** Checkpoint state of each file, keyed by sha256; "processed" applies the analysis' reuse rule, which depends on the classifications. */
export async function inspectIntakeFileCheckpoints(files: IntakeFile[], classifications: IntakeClassification[], signal?: AbortSignal): Promise<Record<string, FileCheckpoint>> {
  const batches = []
  for (let start = 0; start < files.length; start += CHECKPOINT_BATCH_LIMIT) batches.push(files.slice(start, start + CHECKPOINT_BATCH_LIMIT))
  return Object.assign({}, ...await Promise.all(batches.map((batch) => inspectBatch(batch, classifications, signal))))
}

async function inspectBatch(files: IntakeFile[], classifications: IntakeClassification[], signal?: AbortSignal): Promise<Record<string, FileCheckpoint>> {
  const payload = await request<{ files?: unknown } | null>('/api/file-checkpoints/check', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    signal,
    body: JSON.stringify({ files: files.map(({ file, sha256 }) => ({ filename: file.name, sha256 })), classifications }),
  }, 'Não foi possível consultar os arquivos já processados')

  if (!payload || !Array.isArray(payload.files)) throw new Error('A consulta de checkpoints não retornou files[].')
  if (payload.files.length !== files.length) throw new Error('A consulta de checkpoints retornou uma quantidade inesperada de arquivos.')

  const results = payload.files as Array<Partial<FileCheckpoint> | undefined>
  return Object.fromEntries(files.map(({ file, sha256 }, index) => {
    const result = results[index]
    if (!result || result.sha256 !== sha256 || !isCheckpointStatus(result.status)) {
      throw new Error(`O backend retornou um checkpoint inconsistente para ${file.name}.`)
    }
    return [sha256, { ...result, filename: file.name } as FileCheckpoint]
  }))
}
