import { useEffect, useState } from 'react'
import { ChevronDown, ChevronRight, Inbox, UploadCloud, UserRound } from 'lucide-react'
import { request, writeAuthHeaders } from '../../shared/api'
import { examLabel, examShortLabel, eyeLabel } from '../../shared/contracts/examCatalog'
import { fileIcon } from '../../shared/fileIcon'
import { formatFileSize } from '../../shared/format'
import { MAX_UPLOAD_MB, UPLOAD_ACCEPT } from '../../shared/upload'
import { directUploadContentType, hasNameConflict, missingExams, summarizeDrop } from './dropzone'
import type { DropItem } from './dropzone'
import MissingExamCard from './MissingExamCard'
import PendingFileCard from './PendingFileCard'

interface DropzoneFile {
  filename: string
  path: string
  examType?: string
  eye?: string
  size: number
  signedUrl?: string
}

interface DropzoneBatch {
  batchId: string
  patientName: string
  uploadedAt: string
  files: DropzoneFile[]
}

interface PendingDrop {
  id: number
  items: DropItem[]
  ignored: string[]
  duplicates: string[]
  nameConflict: boolean
}

// Keep the same preference as the analysis identity phase.
const NAMED_EXAMS = ['iol_calculation', 'pentacam_corneal_tomography']

const PREPARE_ERROR = 'Não foi possível preparar o upload.'

export default function DropzoneInbox() {
  const [dragging, setDragging] = useState(false)
  const [pending, setPending] = useState<PendingDrop | null>(null)
  const [patientDraft, setPatientDraft] = useState('')
  const [readingName, setReadingName] = useState(false)
  const [nameError, setNameError] = useState('')
  const [busy, setBusy] = useState(false)
  const [progress, setProgress] = useState('')
  const [message, setMessage] = useState('')
  const [batches, setBatches] = useState<DropzoneBatch[]>([])
  const [listError, setListError] = useState('')
  const [expanded, setExpanded] = useState<Set<string>>(new Set())

  async function loadBatches() {
    try {
      const result = await request<{ batches?: DropzoneBatch[] }>('/api/dropzone', undefined, 'Não foi possível listar a caixa de entrada.')
      if (!Array.isArray(result.batches)) throw new Error('Não foi possível listar a caixa de entrada.')
      setBatches(result.batches)
      setListError('')
    } catch (error) {
      setListError(error instanceof Error ? error.message : 'Não foi possível listar a caixa de entrada.')
    }
  }

  useEffect(() => {
    void loadBatches()
  }, [])

  const namedItems = NAMED_EXAMS.flatMap((exam) => pending?.items.filter((item) => item.examType === exam) ?? [])
  const nameKey = pending && namedItems.length > 0 ? JSON.stringify([pending.id, namedItems.map((item) => [item.filename, item.examType])]) : ''

  useEffect(() => {
    setNameError('')
    if (!nameKey || patientDraft.trim()) return
    const controller = new AbortController()
    const { signal } = controller
    async function readName() {
      setReadingName(true)
      let failure = ''
      for (const item of namedItems) {
        const body = new FormData()
        body.append('files', item.file)
        body.append('examType', item.examType)
        try {
          const { fullName } = await request<{ fullName: string }>('/api/intakes/patient-name', { method: 'POST', body, signal }, 'Falha na leitura local do nome')
          if (signal.aborted) return
          setPatientDraft(fullName)
          setReadingName(false)
          return
        } catch (error) {
          if (signal.aborted) return
          failure = error instanceof Error ? error.message : 'falha na leitura'
        }
      }
      setNameError(`Não foi possível ler o nome por OCR (${failure}). Preencha o nome do paciente.`)
      setReadingName(false)
    }
    void readName()
    return () => {
      controller.abort()
      setReadingName(false)
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [nameKey])

  function receiveFiles(fileList: FileList) {
    const summary = summarizeDrop(Array.from(fileList))
    setMessage('')
    if (summary.items.length === 0) {
      setPending(null)
      setMessage('Nenhum arquivo compatível foi encontrado.')
      return
    }
    setPending({ ...summary, id: Date.now() })
    setPatientDraft(summary.patientName)
  }

  function updateItems(items: DropItem[]) {
    setPending((current) => current && items.length > 0
      ? { ...current, items, nameConflict: hasNameConflict(items) }
      : null)
  }

  async function saveBatch() {
    if (!pending) return
    const patientName = patientDraft.trim()
    if (!patientName) return

    const { items } = pending
    setBusy(true)
    setMessage('')
    let batchId = ''

    try {
      const files: Array<{ filename: string; path: string; examType: string; eye: string; contentType: string }> = []
      for (const [index, item] of items.entries()) {
        setProgress(`Enviando ${index + 1}/${items.length}…`)
        const contentType = directUploadContentType(item.file)
        const prepared = await request<{ batchId?: string; uploadUrl?: string; path?: string; headers?: Record<string, string> }>('/api/dropzone/upload-url', {
          method: 'POST',
          headers: { ...writeAuthHeaders(), 'Content-Type': 'application/json' },
          body: JSON.stringify({ batchId, filename: item.filename, contentType, size: item.file.size }),
        }, PREPARE_ERROR)
        if (!prepared.batchId || !prepared.uploadUrl || !prepared.path) throw new Error(PREPARE_ERROR)
        batchId = prepared.batchId

        const upload = await fetch(prepared.uploadUrl, {
          method: 'PUT',
          // The presigned URL is signed for exactly these headers.
          headers: prepared.headers ?? {},
          body: item.file,
        })
        if (!upload.ok) throw new Error(`Garage recusou o upload (${upload.status}).`)
        files.push({ filename: item.filename, path: prepared.path, examType: item.examType, eye: item.eye, contentType })
      }

      setProgress('Salvando lote…')
      // A failed confirmation leaves uploaded objects under the batch prefix for later reconciliation.
      await request('/api/dropzone/confirm', {
        method: 'POST',
        headers: { ...writeAuthHeaders(), 'Content-Type': 'application/json' },
        body: JSON.stringify({ batchId, patientName, files }),
      }, 'Os arquivos foram enviados, mas o lote não foi salvo.')

      setPending(null)
      setMessage(`${items.length} arquivo(s) salvos na caixa de entrada.`)
      await loadBatches()
    } catch (saveError) {
      setMessage(saveError instanceof Error ? saveError.message : 'Não foi possível enviar o lote.')
    } finally {
      setBusy(false)
      setProgress('')
    }
  }

  // Batches of one patient share a group; the newest batch names it.
  const groups = new Map<string, { key: string; patientName: string; files: Array<DropzoneFile & { uploadedAt: string }> }>()
  for (const batch of batches) {
    const key = batch.patientName.trim().toLocaleLowerCase('pt-BR')
    const group = groups.get(key) ?? { key, patientName: batch.patientName, files: [] }
    group.files.push(...batch.files.map((file) => ({ ...file, uploadedAt: batch.uploadedAt })))
    groups.set(key, group)
  }
  const groupList = [...groups.values()]

  function toggleGroup(key: string) {
    setExpanded((current) => {
      const next = new Set(current)
      if (next.has(key)) next.delete(key)
      else next.add(key)
      return next
    })
  }

  const missing = pending ? missingExams(pending.items) : []
  const patientReady = patientDraft.trim() !== ''

  return (
    <section className="mt-5 rounded-xl border border-border bg-surface-muted/40 p-4">
      <label
        className={[
          'flex cursor-pointer flex-col items-center justify-center gap-2 rounded-xl border-2 border-dashed px-4 py-6 text-center transition-colors',
          dragging ? 'border-primary bg-primary-soft' : 'border-primary-border bg-surface',
          busy ? 'cursor-not-allowed opacity-60' : '',
        ].join(' ')}
        onDragLeave={() => setDragging(false)}
        onDragOver={(event) => {
          event.preventDefault()
          setDragging(true)
        }}
        onDrop={(event) => {
          event.preventDefault()
          setDragging(false)
          if (!busy) receiveFiles(event.dataTransfer.files)
        }}
      >
        <UploadCloud className="text-primary" size={30} />
        <span className="text-sm font-bold text-text-primary">
          Arraste os exames de um paciente aqui (ou clique para escolher)
        </span>
        <span className="text-xs text-text-muted">
          Os arquivos são guardados sem análise. Use o campo abaixo para exames de casos existentes.
        </span>
        <span className="text-xs text-text-muted">
          PDF, DOC, DOCX, XLS, XLSX, JPG e PNG · até {MAX_UPLOAD_MB} MB por arquivo
        </span>

        <input
          accept={UPLOAD_ACCEPT}
          className="sr-only"
          disabled={busy}
          multiple
          onChange={(event) => {
            if (event.target.files) receiveFiles(event.target.files)
            event.target.value = ''
          }}
          type="file"
        />
      </label>

      {pending && (
        <div className="mt-4 rounded-xl border border-primary-border bg-surface p-4">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <strong className="text-sm">
              Salvar {pending.items.length} arquivo(s) em {patientDraft.trim() || '…'}?
            </strong>
            {missing.length > 0 && (
              <span
                className="rounded-full bg-warning-soft px-2.5 py-1 text-xs font-bold text-warning"
                title={missing.map(({ examType, eye }) => `${examShortLabel(examType)} ${eyeLabel(eye)}`).join(', ')}
              >
                {missing.length === 1 ? 'Falta 1 exame obrigatório' : `Faltam ${missing.length} exames obrigatórios`}
              </span>
            )}
          </div>

          <label className="mt-3 block">
            <span className="mb-1.5 block text-xs font-bold text-text-muted">PACIENTE</span>
            {readingName ? (
              <div aria-busy="true" aria-label="Lendo o nome por OCR local" className="h-[42px] animate-pulse rounded-xl border border-border bg-surface-muted" />
            ) : (
              <input
                aria-label="Nome do paciente"
                className="w-full rounded-xl border border-border bg-surface px-3 py-2.5 text-sm text-text-primary"
                disabled={busy}
                onChange={(event) => setPatientDraft(event.target.value)}
                type="text"
                value={patientDraft}
              />
            )}
          </label>
          {readingName && <p className="mb-0 mt-1.5 text-xs text-text-secondary" role="status">Lendo o nome do paciente no exame…</p>}
          {nameError && !patientReady && <p className="mb-0 mt-1.5 text-xs font-semibold text-warning" role="status">{nameError}</p>}

          {pending.nameConflict && (
            <p className="mb-0 mt-3 rounded-lg border border-warning/30 bg-warning-soft p-3 text-xs font-semibold text-warning">
              Os arquivos têm nomes de pacientes diferentes ou sem nome. Confira o nome antes de salvar.
            </p>
          )}

          {pending.ignored.length > 0 && (
            <p className="mb-0 mt-3 text-xs text-text-secondary">
              {pending.ignored.length} ignorado(s): {pending.ignored.join(', ')}
            </p>
          )}

          {pending.duplicates.length > 0 && (
            <p className="mb-0 mt-3 text-xs text-text-secondary">
              {pending.duplicates.length} duplicado(s) ignorado(s): {pending.duplicates.join(', ')}
            </p>
          )}

          <ul className="mb-0 mt-4 grid gap-3 pl-0 sm:grid-cols-2 xl:grid-cols-3">
            {pending.items.map((item) => (
              <PendingFileCard
                disabled={busy}
                item={item}
                key={item.filename}
                onChange={(change) => updateItems(pending.items.map((other) => (other === item ? { ...other, ...change } : other)))}
                onRemove={() => updateItems(pending.items.filter((other) => other !== item))}
              />
            ))}
            {missing.map(({ examType, eye }) => (
              <MissingExamCard examType={examType} eye={eye} key={`missing-${examType}-${eye}`} />
            ))}
          </ul>

          <div className="mt-4 flex flex-wrap items-center gap-3">
            <button
              className="rounded-lg border border-primary-border bg-primary-soft px-4 py-2 text-xs font-bold text-primary disabled:cursor-not-allowed disabled:opacity-50"
              disabled={busy || !patientReady}
              onClick={() => void saveBatch()}
              type="button"
            >
              {busy ? progress || 'Salvando…' : 'Salvar'}
            </button>

            <button
              className="rounded-lg border border-border bg-surface px-4 py-2 text-xs font-bold text-text-secondary disabled:opacity-50"
              disabled={busy}
              onClick={() => setPending(null)}
              type="button"
            >
              Cancelar
            </button>
          </div>
        </div>
      )}

      {message && (
        <p className="mb-0 mt-3 rounded-lg border border-border bg-surface p-3 text-xs font-semibold text-text-secondary">
          {message}
        </p>
      )}

      <div className="mt-5 flex items-center gap-2">
        <Inbox className="text-text-muted" size={18} />
        <h3 className="mb-0 text-base font-bold">Caixa de entrada · Dropzone</h3>
      </div>
      <p className="mb-0 mt-1 text-xs text-text-secondary">
        Lotes recebidos sem análise. Eles ficam separados dos exames analisados.
      </p>

      {listError && (
        <div className="mt-3 rounded-xl border border-danger/30 bg-danger-soft p-3 text-sm font-semibold text-danger">
          {listError}
        </div>
      )}

      {groupList.length === 0 ? (
        <p className="mb-0 mt-3 rounded-xl border border-border bg-surface p-4 text-center text-sm text-text-secondary">
          Nenhum lote recebido ainda.
        </p>
      ) : (
        <ul className="mb-0 mt-3 space-y-2 pl-0">
          {groupList.map((group) => {
            const open = expanded.has(group.key)
            return (
              <li className="list-none rounded-xl border border-border bg-surface" key={group.key}>
                <button
                  aria-expanded={open}
                  className="flex w-full items-center gap-3 px-4 py-3 text-left hover:bg-surface-muted"
                  onClick={() => toggleGroup(group.key)}
                  type="button"
                >
                  {open ? <ChevronDown size={17} /> : <ChevronRight size={17} />}
                  <UserRound className="text-text-muted" size={16} />
                  <strong className="min-w-0 flex-1 truncate text-sm">{group.patientName}</strong>
                  <span className="rounded-full border border-primary-border bg-primary-soft px-2 py-0.5 text-[10px] font-bold text-primary">
                    Dropzone
                  </span>
                  <span className="text-xs text-text-secondary">{group.files.length} arquivo(s)</span>
                </button>

                {open && (
                  <ul className="mb-0 space-y-1 border-t border-border px-4 py-3 pl-10">
                    {group.files.map((file) => (
                      <li className="flex flex-wrap items-center gap-3 text-xs" key={file.path}>
                        <img alt="" className="h-6 w-6 flex-none object-contain" src={fileIcon(file.filename)} />
                        <span className="min-w-0 flex-1 truncate font-mono" title={file.filename}>
                          {file.filename}
                        </span>
                        <span className="text-text-secondary">
                          {file.examType ? examLabel(file.examType) : 'Não identificado'} · {file.eye ? eyeLabel(file.eye) : '—'}
                        </span>
                        {file.size > 0 && <span className="text-text-muted">{formatFileSize(file.size)}</span>}
                        <span className="text-text-muted">{new Date(file.uploadedAt).toLocaleString('pt-BR')}</span>
                        {file.signedUrl && (
                          <a
                            className="rounded-lg border border-primary-border bg-primary-soft px-3 py-1.5 font-bold text-primary"
                            href={file.signedUrl}
                            rel="noreferrer"
                            target="_blank"
                          >
                            Abrir
                          </a>
                        )}
                      </li>
                    ))}
                  </ul>
                )}
              </li>
            )
          })}
        </ul>
      )}
    </section>
  )
}
