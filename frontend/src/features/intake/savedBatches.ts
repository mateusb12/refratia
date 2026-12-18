import { API_URL, request, writeAuthHeaders } from '../../shared/api'
import type { IntakeClassification } from '../../shared/contracts/intake'
import { directUploadContentType } from './examBatch'
import type { IntakeFile } from './intakeCheckpoint'

/** Exams saved and waiting for analysis; mirrors backend dropzone.Batch. */
export interface SavedBatch {
  batchId: string
  patientName: string
  uploadedAt: string
  files: Array<{
    filename: string
    path: string
    examType: IntakeClassification['examType']
    eye: IntakeClassification['eye']
    contentType?: string
    size: number
    signedUrl?: string
  }>
}

/** What is already in storage for the current files, so a retry or a re-save uploads only what is new. */
export interface StoredBatch {
  id: string
  /** sha256 → storage path */
  paths: Record<string, string>
}

const PREPARE_ERROR = 'Não foi possível preparar o upload.'

export async function listBatches(): Promise<SavedBatch[]> {
  const result = await request<{ batches?: SavedBatch[] }>('/api/dropzone', undefined, 'Não foi possível listar os exames aguardando análise.')
  return result.batches ?? []
}

export const deleteBatch = (batchId: string) =>
  request(`/api/dropzone?batchId=${encodeURIComponent(batchId)}`, { method: 'DELETE', headers: writeAuthHeaders() }, 'Não foi possível excluir os exames aguardando análise.')

export async function downloadBatchFile(batchId: string, file: SavedBatch['files'][number]): Promise<File> {
  const query = new URLSearchParams({ batchId, path: file.path })
  const response = await fetch(`${API_URL}/api/dropzone/download?${query}`)
  if (!response.ok) throw new Error(`Não foi possível abrir ${file.filename} (HTTP ${response.status}).`)
  const blob = await response.blob()
  return new File([blob], file.filename, { type: file.contentType || directUploadContentType({ name: file.filename, type: '' }) })
}

/** Uploads the files missing from stored.paths (updated in place) and writes the batch record. */
export async function storeBatch(
  stored: StoredBatch,
  patientName: string,
  files: IntakeFile[],
  classifications: Record<string, IntakeClassification>,
  onProgress: (message: string) => void,
) {
  const entries = []
  const names = new Set<string>()
  for (const [index, { file, sha256 }] of files.entries()) {
    const contentType = directUploadContentType(file)
    if (!stored.paths[sha256]) {
      onProgress(`Salvando ${index + 1}/${files.length}…`)
      const prepared = await request<{ batchId?: string; uploadUrl?: string; path?: string; headers?: Record<string, string> }>('/api/dropzone/upload-url', {
        method: 'POST',
        headers: { ...writeAuthHeaders(), 'Content-Type': 'application/json' },
        body: JSON.stringify({ batchId: stored.id, filename: file.name, contentType, size: file.size }),
      }, PREPARE_ERROR)
      if (!prepared.batchId || !prepared.uploadUrl || !prepared.path) throw new Error(PREPARE_ERROR)
      stored.id = prepared.batchId
      // The presigned URL is signed for exactly these headers.
      const upload = await fetch(prepared.uploadUrl, { method: 'PUT', headers: prepared.headers ?? {}, body: file })
      if (!upload.ok) throw new Error(`Garage recusou o upload (${upload.status}).`)
      stored.paths[sha256] = prepared.path
    }
    // The backend refuses repeated names in a batch; different files may share one.
    const filename = names.has(file.name) ? `${sha256.slice(0, 8)}-${file.name}` : file.name
    names.add(filename)
    entries.push({ filename, path: stored.paths[sha256], examType: classifications[sha256].examType, eye: classifications[sha256].eye, contentType })
  }
  onProgress('Finalizando…')
  await request('/api/dropzone/confirm', {
    method: 'POST',
    headers: { ...writeAuthHeaders(), 'Content-Type': 'application/json' },
    body: JSON.stringify({ batchId: stored.id, patientName, files: entries }),
  }, 'Os arquivos foram enviados, mas o registro não foi salvo.')
}
