import { useEffect, useState, type ReactNode } from 'react'
import clsx from 'clsx'
import { AlertTriangle, Ban, ChevronRight, Download, FileQuestion, FileSearch, Plus, Trash2 } from 'lucide-react'
import { API_URL, request, writeAuthHeaders } from '../../shared/api'
import { formatCaseSavedTime, loadCaseAnalysis, type SavedCase } from '../../shared/cases'
import { examLabel, eyeLabel } from '../../shared/contracts/examCatalog'
import { fileIcon } from '../../shared/fileIcon'
import { formatFileSize } from '../../shared/format'
import { UPLOAD_ACCEPT } from '../../shared/upload'
import { ListSkeleton, PrimaryButton, StatusBadge } from '../../shared/ui'
import { directUploadContentType } from '../intake/examBatch'
import type { SavedBatch } from '../intake/savedBatches'
import WaitingExams from '../saved-exams/WaitingExams'
import { buildCaseRows, type CaseRow, type SavedExam } from './caseRows'
import { summarizeCase, type CaseStatus, type CaseSummary } from './caseSummary'

const LIST_ERROR = 'Não foi possível listar os exames.'
const errorText = (error: unknown, fallback: string) => error instanceof Error ? error.message : fallback

async function listExams() {
  const result = await request<{ exams?: SavedExam[] }>('/api/exams', undefined, LIST_ERROR)
  if (!Array.isArray(result.exams)) throw new Error(LIST_ERROR)
  return result.exams
}

async function uploadExam(caseId: string, file: File) {
  const contentType = directUploadContentType(file)
  const headers = { ...writeAuthHeaders(), 'Content-Type': 'application/json' }
  const prepared = await request<{ uploadUrl?: string; path?: string; headers?: Record<string, string> }>('/api/exams/upload-url', {
    method: 'POST',
    headers,
    body: JSON.stringify({ caseId, filename: file.name, contentType, size: file.size }),
  }, 'Não foi possível preparar o upload.')
  if (!prepared.uploadUrl) throw new Error('Não foi possível preparar o upload.')

  // The presigned URL is signed for exactly these headers.
  const upload = await fetch(prepared.uploadUrl, { method: 'PUT', headers: prepared.headers ?? {}, body: file })
  if (!upload.ok) throw new Error(`Garage recusou o upload (${upload.status}).`)

  await request('/api/exams/confirm', {
    method: 'POST',
    headers,
    body: JSON.stringify({ caseId, path: prepared.path, filename: file.name, contentType, size: file.size }),
  }, 'O arquivo foi enviado, mas seus metadados não foram salvos.')
}

function Stat({ icon, label, value }: { icon: ReactNode; label: string; value: number | null }) {
  return (
    <div className="flex items-center gap-4 rounded-2xl border border-border bg-surface p-5 shadow-sm">
      <span className="grid h-16 w-16 flex-none place-items-center">{icon}</span>
      <div className="min-w-0">
        <dt className="text-sm text-text-secondary">{label}</dt>
        <dd className="m-0 mt-1 font-display text-4xl font-bold">{value ?? '—'}</dd>
      </div>
    </div>
  )
}

const picture = (name: string) => <img alt="" className="h-16 w-16 object-contain" src={`${import.meta.env.BASE_URL}${name}`} />

const STATUS: Record<CaseStatus, { label: string; tone: 'success' | 'warning' | 'neutral' }> = {
  indicated: { label: 'Com indicação', tone: 'success' },
  pending: { label: 'Dado pendente', tone: 'warning' },
  not_indicated: { label: 'Sem indicação', tone: 'neutral' },
}

const toneDot = { green: 'bg-success', yellow: 'bg-warning', red: 'bg-danger', gray: 'bg-text-muted' }

/** undefined while the analysis loads, null when it could not be read. */
type LoadedSummary = CaseSummary | null | undefined

function ExamDots({ exams }: { exams: CaseSummary['exams'] }) {
  return (
    <span className="flex items-center">
      {exams.map((exam, index) => {
        const text = `${exam.label}: ${['sem dados', 'só um olho', 'dois olhos'][exam.eyes]}`
        return (
          <span className="flex items-center" key={exam.label} title={text}>
            {index > 0 && <span className="h-px w-2.5 bg-border-strong" />}
            <span className={clsx('h-3 w-3 rounded-full border-2', ['border-border-strong', 'border-warning bg-warning', 'border-success bg-success'][exam.eyes])} />
            <span className="sr-only">{text}</span>
          </span>
        )
      })}
    </span>
  )
}

function Thumbnail({ exams }: { exams: SavedExam[] }) {
  const [failed, setFailed] = useState(false)
  const images = exams.filter((exam) => exam.signedUrl && /\.(jpe?g|png|webp)$/i.test(exam.filename))
  const image = images.find((exam) => exam.exam === 'pentacam_corneal_tomography') ?? images[0]
  if (!image || failed) return <span className="text-text-muted">—</span>
  return (
    <a href={image.signedUrl} rel="noreferrer" target="_blank" title={`Abrir ${image.filename}`}>
      <img alt={`Abrir ${image.filename}`} className="h-12 w-16 rounded-md border border-border bg-white object-cover" loading="lazy" onError={() => setFailed(true)} src={image.signedUrl} />
    </a>
  )
}

const actionClass = 'inline-flex items-center gap-1.5 rounded-lg border border-primary-border bg-primary-soft px-3 py-1.5 text-xs font-bold text-primary hover:border-primary'

function ExamItem({ exam, deleting, onDelete }: { exam: SavedExam; deleting: boolean; onDelete: () => void }) {
  return (
    <li className="flex list-none flex-wrap items-center gap-3 border-t border-border py-2.5 first:border-t-0">
      <img alt="" className="h-8 w-8 flex-none object-contain" src={fileIcon(exam.filename)} />
      <span className="min-w-[180px] flex-1">
        <span className={exam.referenced ? 'block text-sm font-semibold' : 'block text-sm font-semibold text-warning'}>
          {exam.exam ? examLabel(exam.exam) : 'Não processado'}{exam.eye && ` · ${eyeLabel(exam.eye)}`}
        </span>
        <span className="block break-all font-mono text-xs text-text-muted">
          {exam.filename}{exam.size > 0 && ` · ${formatFileSize(exam.size)}`}
        </span>
      </span>
      <span className="flex flex-wrap gap-2">
        {exam.signedUrl && <a className={actionClass} href={exam.signedUrl} rel="noreferrer" target="_blank">Abrir</a>}
        <a
          className={actionClass}
          download
          href={`${API_URL}/api/exams/download?caseId=${encodeURIComponent(exam.caseId)}&path=${encodeURIComponent(exam.path)}`}
        >
          <Download size={14} />Baixar
        </a>
        <button
          className="inline-flex items-center gap-1.5 rounded-lg border border-danger/30 bg-danger-soft px-3 py-1.5 text-xs font-bold text-danger hover:border-danger disabled:opacity-50"
          disabled={deleting}
          onClick={onDelete}
          type="button"
        >
          <Trash2 size={14} />{deleting ? 'Excluindo…' : 'Excluir'}
        </button>
      </span>
    </li>
  )
}

const cell = 'px-3 py-3 align-middle'

function CaseItem({ row, summary, examsReady, deletingPath, onOpenReport, onDeleteExam, onUploaded }: {
  row: CaseRow
  summary: LoadedSummary
  examsReady: boolean
  deletingPath: string
  onOpenReport: (caseId: string) => void
  onDeleteExam: (exam: SavedExam) => void
  onUploaded: () => Promise<void>
}) {
  const [open, setOpen] = useState(false)
  // A search that matched files shows them; clearing it closes the row again.
  useEffect(() => setOpen(row.matchedByFile), [row.matchedByFile])
  const [uploading, setUploading] = useState(false)
  const [uploadError, setUploadError] = useState('')

  async function upload(file: File) {
    setUploading(true)
    setUploadError('')
    try {
      await uploadExam(row.caseId, file)
      await onUploaded()
    } catch (error) {
      setUploadError(errorText(error, 'Não foi possível enviar o arquivo.'))
    } finally {
      setUploading(false)
    }
  }

  const count = row.matchedByFile ? `${row.exams.length} de ${row.totalExams} arquivo(s)` : `${row.totalExams} arquivo(s)`
  const loadingSummary = row.hasReport && summary === undefined
  const fromSummary = (render: (value: CaseSummary) => ReactNode) =>
    summary ? render(summary) : loadingSummary ? <span className="block h-4 w-full min-w-6 animate-pulse rounded bg-border" /> : <span className="text-text-muted">—</span>

  return (
    <>
      <tr className="border-t border-border hover:bg-surface-muted/60">
        <td className={cell}>
          <div className="flex items-center gap-3">
            <button
              aria-expanded={open}
              aria-label={`${open ? 'Ocultar' : 'Mostrar'} arquivos de ${row.patientName}`}
              className="grid h-8 w-8 flex-none place-items-center rounded-lg border-0 bg-transparent text-text-muted hover:bg-surface-muted hover:text-text-primary"
              onClick={() => setOpen(!open)}
              type="button"
            >
              <ChevronRight className={clsx('transition-transform', open && 'rotate-90')} size={17} />
            </button>
            <span className="min-w-0">
              <strong className="block text-sm">{row.patientName}</strong>
              <small className="text-xs text-text-muted">
                {[formatCaseSavedTime(row.caseId) ?? row.caseId, examsReady && count].filter(Boolean).join(' · ')}
              </small>
            </span>
          </div>
        </td>
        <td className={cell}>{examsReady ? <Thumbnail exams={row.exams} /> : <span className="block h-12 w-16 animate-pulse rounded-md bg-border" />}</td>
        <td className={`${cell} whitespace-nowrap text-sm`}>{fromSummary((value) => value.age === null ? '—' : `${value.age} anos`)}</td>
        <td className={`${cell} text-sm font-bold`}>{fromSummary((value) => <span title={value.flowTitle}>{value.flow}</span>)}</td>
        <td className={cell}>{fromSummary((value) => <ExamDots exams={value.exams} />)}</td>
        <td className={`${cell} min-w-[230px]`}>
          {fromSummary((value) => value.eyes.map((eye) => (
            <span className="flex items-start gap-2 py-0.5 text-xs leading-snug" key={eye.label}>
              <span className={clsx('mt-1 h-2 w-2 flex-none rounded-full', toneDot[eye.tone])} />
              <strong className="flex-none">{eye.label}</strong>
              <span className="text-text-secondary">{eye.conduta}</span>
              {eye.review && <span className="flex-none text-warning" title={eye.review}><AlertTriangle aria-label={eye.review} size={13} /></span>}
            </span>
          )))}
        </td>
        <td className={`${cell} whitespace-nowrap`}>
          {row.hasReport && summary === null
            ? <span className="text-xs font-semibold text-danger">Não carregou</span>
            : fromSummary((value) => <StatusBadge tone={STATUS[value.status].tone}>{STATUS[value.status].label}</StatusBadge>)}
        </td>
        <td className={`${cell} text-right`}>
          {row.hasReport && (
            <button aria-label={`Abrir relatório de ${row.patientName}`} className={actionClass} onClick={() => onOpenReport(row.caseId)} type="button">Relatório</button>
          )}
        </td>
      </tr>
      {open && (
        <tr className="bg-surface-muted/40">
          <td className="px-6 py-3" colSpan={8}>
            {examsReady && row.exams.length === 0 && <p className="m-0 text-sm text-text-secondary">Nenhum arquivo salvo.</p>}
            <ul className="m-0 p-0">
              {row.exams.map((exam) => (
                <ExamItem deleting={deletingPath === exam.path} exam={exam} key={exam.path} onDelete={() => onDeleteExam(exam)} />
              ))}
            </ul>
            {row.hasReport && (
              <label className={clsx(actionClass, 'mt-2 focus-within:border-primary', uploading ? 'cursor-wait opacity-50' : 'cursor-pointer')}>
                <Plus size={14} />{uploading ? 'Enviando…' : 'Adicionar exame'}
                <input
                  accept={UPLOAD_ACCEPT}
                  className="sr-only"
                  disabled={uploading}
                  onChange={(event) => {
                    const file = event.target.files?.[0]
                    if (file) void upload(file)
                    event.target.value = ''
                  }}
                  type="file"
                />
              </label>
            )}
            {uploadError && <p className="mb-0 mt-2 text-sm font-semibold text-danger" role="alert">{uploadError}</p>}
          </td>
        </tr>
      )}
    </>
  )
}

/** Reports and saved files together: one row per case, with what waits for analysis on top. */
export default function OverviewPage({ cases, casesLoading, casesFailed, onNewAnalysis, onAnalyze, onOpenReport }: {
  cases: SavedCase[]
  casesLoading: boolean
  casesFailed: boolean
  onNewAnalysis: () => void
  onAnalyze: (batch: SavedBatch) => void
  onOpenReport: (caseId: string) => void
}) {
  const [exams, setExams] = useState<SavedExam[] | null>(null)
  const [summaries, setSummaries] = useState<Record<string, LoadedSummary>>({})
  const [waiting, setWaiting] = useState<number | null>(null)
  const [error, setError] = useState('')
  const [search, setSearch] = useState('')
  const [deletingPath, setDeletingPath] = useState('')

  async function loadExams() {
    try {
      setExams(await listExams())
      setError('')
    } catch (listError) {
      setError(errorText(listError, LIST_ERROR))
    }
  }

  useEffect(() => {
    void loadExams()
  }, [])

  // ponytail: one request per case; have /api/cases return the analyses it already reads if the list grows past a few dozen.
  useEffect(() => {
    let current = true
    for (const { caseId } of cases) {
      loadCaseAnalysis(caseId).then(summarizeCase).catch(() => null).then((summary) => {
        if (current) setSummaries((all) => ({ ...all, [caseId]: summary }))
      })
    }
    return () => {
      current = false
    }
  }, [cases])

  async function deleteExam(exam: SavedExam) {
    if (!window.confirm(`Excluir permanentemente ${exam.filename}?`)) return
    setDeletingPath(exam.path)
    setError('')
    try {
      await request('/api/exams', {
        method: 'DELETE',
        headers: { ...writeAuthHeaders(), 'Content-Type': 'application/json' },
        body: JSON.stringify({ caseId: exam.caseId, path: exam.path }),
      }, 'Não foi possível excluir o arquivo.')
      setExams((current) => current && current.filter((item) => item.path !== exam.path))
    } catch (deleteError) {
      setError(errorText(deleteError, 'Não foi possível excluir o arquivo.'))
    } finally {
      setDeletingPath('')
    }
  }

  const rows = buildCaseRows(cases, exams ?? [], search, examLabel)

  const loaded = cases.map((item) => summaries[item.caseId])
  const countOf = (status: CaseStatus) =>
    casesLoading || casesFailed || loaded.includes(undefined) ? null : loaded.filter((summary) => summary?.status === status).length

  return (
    <>
      <dl className="m-0 grid grid-cols-4 gap-4 max-[1280px]:grid-cols-2 max-[580px]:grid-cols-1">
        <Stat icon={picture('pendente.png')} label="Aguardando análise" value={waiting} />
        <Stat icon={<FileQuestion className="text-warning" size={52} />} label="Dado pendente" value={countOf('pending')} />
        <Stat icon={picture('eye.png')} label="Com indicação" value={countOf('indicated')} />
        <Stat icon={<Ban className="text-text-muted" size={52} />} label="Sem indicação" value={countOf('not_indicated')} />
      </dl>

      <WaitingExams onAnalyze={onAnalyze} onCount={setWaiting} />

      <section className="mt-5 overflow-hidden rounded-2xl border border-border bg-surface shadow-sm">
        <div className="flex flex-wrap items-center gap-4 px-5 py-4">
          <h2 className="m-0 font-display text-lg">Acompanhamento de casos</h2>
          {!casesLoading && !casesFailed && <span className="text-xs text-text-muted">{cases.length} caso(s)</span>}
          <label className="ml-auto flex min-w-0 flex-1 items-center gap-3 rounded-xl border border-border bg-surface-muted px-4 py-2.5 focus-within:border-primary sm:max-w-[360px]">
            <FileSearch className="flex-none text-text-muted" size={18} />
            <input
              aria-label="Buscar paciente, exame ou arquivo"
              className="min-w-0 flex-1 border-0 bg-transparent text-sm text-text-primary outline-none"
              onChange={(event) => setSearch(event.target.value)}
              placeholder="Buscar paciente, exame ou arquivo…"
              type="search"
              value={search}
            />
          </label>
          <PrimaryButton onClick={onNewAnalysis}><Plus size={17} />Nova análise</PrimaryButton>
        </div>
        {error && <p className="mx-5 mb-4 mt-0 rounded-xl border border-danger/30 bg-danger-soft p-3 text-sm font-semibold text-danger" role="alert">{error}</p>}
        {casesLoading ? <div className="px-5 pb-5"><ListSkeleton label="Carregando pacientes" /></div> : rows.length === 0 ? (
          <p className="m-0 border-t border-border px-5 py-6 text-sm text-text-secondary" role="status">
            {search.trim() ? 'Nada encontrado para essa busca.' : casesFailed ? 'Não foi possível carregar os pacientes.' : 'Nenhum paciente por aqui ainda.'}
          </p>
        ) : (
          <div className="overflow-x-auto">
            <table className="w-full min-w-[1040px] border-collapse text-left">
              <thead className="border-t border-border text-xs uppercase tracking-[0.06em] text-text-muted">
                <tr>
                  {['Paciente', 'Foto', 'Idade', 'Fluxo', 'Exames', 'Conduta', 'Situação'].map((title) => (
                    <th className="px-3 py-3 font-semibold first:pl-5" key={title} scope="col">{title}</th>
                  ))}
                  <th scope="col"><span className="sr-only">Ações</span></th>
                </tr>
              </thead>
              <tbody>
                {rows.map((row) => (
                  <CaseItem
                    deletingPath={deletingPath}
                    examsReady={exams !== null}
                    key={row.key}
                    onDeleteExam={(exam) => void deleteExam(exam)}
                    onOpenReport={onOpenReport}
                    onUploaded={loadExams}
                    row={row}
                    summary={summaries[row.caseId]}
                  />
                ))}
              </tbody>
            </table>
          </div>
        )}
      </section>
    </>
  )
}
