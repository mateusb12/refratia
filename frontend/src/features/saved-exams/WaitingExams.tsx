import { useEffect, useState } from 'react'
import { Inbox, Trash2, UserRound } from 'lucide-react'
import { examLabel, eyeLabel } from '../../shared/contracts/examCatalog'
import { fileIcon } from '../../shared/fileIcon'
import { formatFileSize } from '../../shared/format'
import { ListSkeleton } from '../../shared/ui'
import { deleteBatch, listBatches, type SavedBatch } from '../intake/savedBatches'

/** Exams saved by Nova análise whose case was not confirmed yet. */
export default function WaitingExams({ onAnalyze, onCount, showEmpty = false }: {
  onAnalyze: (batch: SavedBatch) => void
  onCount?: (count: number) => void
  /** Keeps the section on screen while loading and when nothing is waiting. */
  showEmpty?: boolean
}) {
  const [batches, setBatches] = useState<SavedBatch[] | null>(null)
  const [error, setError] = useState('')
  const [deleting, setDeleting] = useState('')

  useEffect(() => {
    listBatches()
      .then(setBatches)
      .catch((listError: unknown) => setError(listError instanceof Error ? listError.message : 'Não foi possível listar os exames aguardando análise.'))
  }, [])

  useEffect(() => {
    if (batches) onCount?.(batches.length)
  }, [batches, onCount])

  async function remove(batch: SavedBatch) {
    if (!window.confirm(`Excluir permanentemente ${batch.files.length} arquivo(s) de ${batch.patientName}?`)) return
    setDeleting(batch.batchId)
    setError('')
    try {
      await deleteBatch(batch.batchId)
      setBatches((current) => (current ?? []).filter((item) => item.batchId !== batch.batchId))
    } catch (deleteError) {
      setError(deleteError instanceof Error ? deleteError.message : 'Não foi possível excluir os exames.')
    } finally {
      setDeleting('')
    }
  }

  if (!showEmpty && !error && !batches?.length) return null

  return (
    <section className="mt-5 rounded-xl border border-border bg-surface-muted/40 p-4">
      <div className="flex items-center gap-2">
        <Inbox className="text-text-muted" size={18} />
        <h3 className="mb-0 text-base font-bold">Aguardando análise</h3>
      </div>
      {error && <p className="mb-0 mt-3 rounded-xl border border-danger/30 bg-danger-soft p-3 text-sm font-semibold text-danger" role="alert">{error}</p>}
      {!error && !batches && <ListSkeleton label="Carregando exames aguardando análise" />}
      {!error && batches?.length === 0 && <p className="mb-0 mt-3 text-sm text-text-secondary" role="status">Nenhum exame aguardando análise.</p>}
      <ul className="mb-0 mt-3 space-y-2 pl-0">
        {batches?.map((batch) => (
          <li className="list-none rounded-xl border border-border bg-surface" key={batch.batchId}>
            <details>
              <summary className="flex cursor-pointer flex-wrap items-center gap-3 px-4 py-3 hover:bg-surface-muted">
                <UserRound className="text-text-muted" size={16} />
                <strong className="min-w-0 flex-1 truncate text-sm">{batch.patientName}</strong>
                <span className="text-xs text-text-secondary">
                  {batch.files.length} arquivo(s) · {new Date(batch.uploadedAt).toLocaleString('pt-BR')}
                </span>
                <button
                  className="rounded-lg border border-primary-border bg-primary-soft px-3 py-1.5 text-xs font-bold text-primary disabled:opacity-50"
                  disabled={deleting === batch.batchId}
                  onClick={(event) => {
                    event.preventDefault()
                    onAnalyze(batch)
                  }}
                  type="button"
                >
                  Analisar
                </button>
                <button
                  aria-label={`Excluir exames de ${batch.patientName}`}
                  className="grid h-8 w-8 place-items-center rounded-lg border border-danger/30 bg-danger-soft text-danger disabled:opacity-50"
                  disabled={deleting === batch.batchId}
                  onClick={(event) => {
                    event.preventDefault()
                    void remove(batch)
                  }}
                  title="Excluir"
                  type="button"
                >
                  <Trash2 size={15} />
                </button>
              </summary>
              <ul className="mb-0 space-y-1 border-t border-border px-4 py-3">
                {batch.files.map((file) => (
                  <li className="flex flex-wrap items-center gap-3 text-xs" key={file.path}>
                    <img alt="" className="h-6 w-6 flex-none object-contain" src={fileIcon(file.filename)} />
                    <span className="min-w-0 flex-1 truncate font-mono" title={file.filename}>{file.filename}</span>
                    <span className="text-text-secondary">
                      {file.examType ? examLabel(file.examType) : 'Não identificado'} · {file.eye ? eyeLabel(file.eye) : '—'}
                    </span>
                    <span className="text-text-muted">{formatFileSize(file.size)}</span>
                    {file.signedUrl && <a className="font-bold text-primary" href={file.signedUrl} rel="noreferrer" target="_blank">Abrir</a>}
                  </li>
                ))}
              </ul>
            </details>
          </li>
        ))}
      </ul>
    </section>
  )
}
