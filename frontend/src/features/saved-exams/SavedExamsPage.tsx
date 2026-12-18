import { Fragment, useEffect, useMemo, useRef, useState } from 'react'
import {
  ChevronDown,
  ChevronRight,
  Database,
  Download,
  FileSearch,
  List,
  ListTree,
  UserRound,
  Plus,
  Trash2,
} from 'lucide-react'
import { API_URL, request, writeAuthHeaders } from '../../shared/api'
import type { SavedCase } from '../../shared/cases'
import { examLabel, eyeLabel } from '../../shared/contracts/examCatalog'
import { fileIcon } from '../../shared/fileIcon'
import { formatFileSize } from '../../shared/format'
import { UPLOAD_ACCEPT } from '../../shared/upload'
import { Eyebrow } from '../../shared/ui'
import { directUploadContentType } from '../intake/examBatch'
import type { SavedBatch } from '../intake/savedBatches'
import { groupSavedExams } from './savedExamsGrouping'
import type { SavedExam } from './savedExamsGrouping'
import WaitingExams from './WaitingExams'

interface SavedExamRowProps {
  item: SavedExam
  showPatient: boolean
  deleting: boolean
  onDelete: (item: SavedExam) => void
}

function SavedExamRow({ item, showPatient, deleting, onDelete }: SavedExamRowProps) {
  const examText = item.exam ? examLabel(item.exam) : 'Não processado'
  const eye = item.eye ? eyeLabel(item.eye) : '—'

  return (
    <tr
      className="border-t border-border hover:bg-surface-muted/60"
      key={`${item.caseId}-${item.path}`}
    >
      {showPatient && (
        <td className="px-4 py-3">
          <strong className="block text-sm">
            {item.patientName}
          </strong>

          <span className="text-[10px] text-text-muted">
            {item.caseId || 'Identificador indisponível'}
          </span>
        </td>
      )}

      <td className="px-4 py-3 text-sm">
        <span
          className={
            item.referenced
              ? 'text-text-secondary'
              : 'font-semibold text-warning'
          }
        >
          {examText}
        </span>
      </td>

      <td className="px-4 py-3 text-sm">
        {eye}
      </td>

      <td className="px-4 py-3">
        <div className="flex min-w-0 items-center gap-3">
          <img
            alt=""
            className="h-8 w-8 flex-none object-contain"
            src={fileIcon(item.filename)}
          />

          <div className="min-w-0 flex-1">
            <span
              className="block truncate font-mono text-xs"
              title={item.filename}
            >
              {item.filename}
            </span>

            {item.size > 0 && (
              <span className="text-[10px] text-text-muted">
                {formatFileSize(item.size)}
              </span>
            )}
          </div>
        </div>
      </td>

      <td className="px-4 py-3">
        <div className="flex justify-end gap-2">
          {item.signedUrl && (
            <a
              className="rounded-lg border border-primary-border bg-primary-soft px-3 py-2 text-xs font-bold text-primary"
              href={item.signedUrl}
              rel="noreferrer"
              target="_blank"
            >
              Abrir
            </a>
          )}

          <a
            className="inline-flex items-center gap-1.5 rounded-lg border border-primary-border bg-primary-soft px-3 py-2 text-xs font-bold text-primary"
            download
            href={`${API_URL}/api/exams/download?caseId=${encodeURIComponent(item.caseId)}&path=${encodeURIComponent(item.path)}`}
          >
            <Download size={14} />
            Baixar
          </a>

          <button
            className="inline-flex items-center gap-1.5 rounded-lg border border-danger/30 bg-danger-soft px-3 py-2 text-xs font-bold text-danger hover:border-danger"
            disabled={deleting}
            onClick={() => onDelete(item)}
            type="button"
          >
            <Trash2 size={14} />

            {deleting ? 'Excluindo…' : 'Excluir'}
          </button>
        </div>
      </td>
    </tr>
  )
}

type ViewMode = 'all' | 'patient'
const VIEW_MODE_STORAGE_KEY = 'refratia-saved-exams-view-mode'

function readViewMode(): ViewMode {
  try {
    return window.localStorage.getItem(VIEW_MODE_STORAGE_KEY) === 'patient'
      ? 'patient'
      : window.localStorage.getItem(VIEW_MODE_STORAGE_KEY) === 'all'
        ? 'all'
        : 'patient'
  } catch {
    return 'patient'
  }
}

export default function SavedExamsPage({ cases, onAnalyze }: { cases: SavedCase[]; onAnalyze: (batch: SavedBatch) => void }) {
  const [exams, setExams] = useState<SavedExam[]>([])
  const [loading, setLoading] = useState(false)
  const [storageError, setStorageError] = useState('')
  const [search, setSearch] = useState('')
  const [viewMode, setViewMode] = useState<ViewMode>(readViewMode)
  const [expandedGroups, setExpandedGroups] = useState<Set<string>>(new Set())
  const expandedBeforeSearch = useRef<Set<string> | null>(null)
  const expandedGroupsRef = useRef(expandedGroups)
  expandedGroupsRef.current = expandedGroups

  const [uploadCaseId, setUploadCaseId] = useState('')
  const [uploadBusy, setUploadBusy] = useState(false)
  const [uploadMessage, setUploadMessage] = useState('')

  const [deletePath, setDeletePath] = useState<string | null>(null)

  async function loadExams() {
    setLoading(true)
    setStorageError('')

    try {
      const result = await request<{ exams?: SavedExam[] }>('/api/exams', undefined, 'Não foi possível listar os exames.')
      if (!Array.isArray(result.exams)) throw new Error('Não foi possível listar os exames.')
      setExams(result.exams)
    } catch (examListError) {
      setStorageError(
        examListError instanceof Error
          ? examListError.message
          : 'Não foi possível listar os exames.',
      )
    } finally {
      setLoading(false)
    }
  }

  useEffect(() => {
    void loadExams()
  }, [])

  async function uploadExam(file: File) {
    if (!uploadCaseId) return

    const contentType = directUploadContentType(file)

    setUploadBusy(true)
    setUploadMessage('Preparando upload…')

    try {
      const result = await request<{ uploadUrl?: string; path?: string; headers?: Record<string, string> }>('/api/exams/upload-url', {
        method: 'POST',
        headers: { ...writeAuthHeaders(), 'Content-Type': 'application/json' },
        body: JSON.stringify({ caseId: uploadCaseId, filename: file.name, contentType, size: file.size }),
      }, 'Não foi possível preparar o upload.')
      if (!result.uploadUrl) throw new Error('Não foi possível preparar o upload.')

      setUploadMessage('Enviando diretamente para o Garage…')

      const upload = await fetch(result.uploadUrl, {
        method: 'PUT',
        // The presigned URL is signed for exactly these headers.
        headers: result.headers ?? {},
        body: file,
      })

      if (!upload.ok) {
        throw new Error(
          `Garage recusou o upload (${upload.status}).`,
        )
      }

      await request('/api/exams/confirm', {
        method: 'POST',
        headers: { ...writeAuthHeaders(), 'Content-Type': 'application/json' },
        body: JSON.stringify({ caseId: uploadCaseId, path: result.path, filename: file.name, contentType, size: file.size }),
      }, 'O arquivo foi enviado, mas seus metadados não foram salvos.')

      setUploadMessage('Arquivo salvo no Garage.')

      await loadExams()
    } catch (examUploadError) {
      setUploadMessage(
        examUploadError instanceof Error
          ? examUploadError.message
          : 'Não foi possível enviar o arquivo.',
      )
    } finally {
      setUploadBusy(false)
    }
  }

  async function deleteExam(item: SavedExam) {
    const confirmed = window.confirm(
      `Excluir permanentemente ${item.filename} do Garage?`,
    )

    if (!confirmed) return

    setDeletePath(item.path)
    setStorageError('')

    try {
      await request('/api/exams', {
        method: 'DELETE',
        headers: { ...writeAuthHeaders(), 'Content-Type': 'application/json' },
        body: JSON.stringify({ caseId: item.caseId, path: item.path }),
      }, 'DELETE /api/exams falhou')

      setExams((current) =>
        current.filter((exam) => exam.path !== item.path),
      )
    } catch (examDeleteError) {
      setStorageError(
        examDeleteError instanceof Error
          ? examDeleteError.message
          : 'Não foi possível excluir o arquivo.',
      )
    } finally {
      setDeletePath(null)
    }
  }

  const normalizedSearch =
    search.trim().toLocaleLowerCase('pt-BR')

  const sortedCases = useMemo(
    () => [...cases].sort((left, right) =>
      left.patientName.localeCompare(right.patientName, 'pt-BR')),
    [cases],
  )

  const filteredExams = useMemo(
    () => exams.filter((item) => {
      if (!normalizedSearch) return true

      const translatedExam = item.exam ? examLabel(item.exam) : undefined

      const searchable = [
        item.patientName,
        item.filename,
        item.exam,
        item.eye,
        translatedExam,
      ]
        .filter(Boolean)
        .join(' ')
        .toLocaleLowerCase('pt-BR')

      return searchable.includes(normalizedSearch)
    }),
    [exams, normalizedSearch],
  )

  const groupedExams = useMemo(
    () => groupSavedExams(filteredExams, exams),
    [exams, filteredExams],
  )

  useEffect(() => {
    try {
      window.localStorage.setItem(VIEW_MODE_STORAGE_KEY, viewMode)
    } catch {
      // Storage may be disabled by the browser or privacy settings.
    }
  }, [viewMode])

  useEffect(() => {
    const availableGroups = new Set(groupedExams.map((group) => group.key))
    setExpandedGroups((current) => {
      const next = new Set([...current].filter((key) => availableGroups.has(key)))
      return next.size === current.size ? current : next
    })
  }, [groupedExams])

  const previousSearch = useRef('')
  useEffect(() => {
    const wasSearching = Boolean(previousSearch.current)
    const isSearching = Boolean(normalizedSearch)

    if (!wasSearching && isSearching) {
      expandedBeforeSearch.current = new Set(expandedGroupsRef.current)
      setExpandedGroups(new Set(groupedExams.map((group) => group.key)))
    } else if (wasSearching && !isSearching) {
      setExpandedGroups(expandedBeforeSearch.current ?? new Set())
      expandedBeforeSearch.current = null
    } else if (wasSearching && isSearching) {
      setExpandedGroups(new Set(groupedExams.map((group) => group.key)))
    }

    previousSearch.current = normalizedSearch
  }, [groupedExams, normalizedSearch])

  function toggleGroup(key: string) {
    setExpandedGroups((current) => {
      const next = new Set(current)
      if (next.has(key)) next.delete(key)
      else next.add(key)
      return next
    })
  }

  return (
    <section className="mt-5 rounded-2xl border border-border bg-surface p-6 shadow-sm max-[580px]:p-4">
      <div className="flex flex-wrap items-start justify-between gap-4">
        <div>
          <Eyebrow>
            STORAGE · GARAGE
          </Eyebrow>

          <h2 className="mb-0 mt-1 font-display text-xl">
            Exames salvos
          </h2>

          <p className="mb-0 mt-2 text-sm text-text-secondary">
            Adicione, abra ou exclua arquivos diretamente do storage.
          </p>
        </div>

        <span className="rounded-full border border-border bg-surface-muted px-3 py-1 text-xs font-bold text-text-secondary">
          {loading
            ? 'Carregando…'
            : `${exams.length} arquivo(s)`}
        </span>
      </div>

      <WaitingExams onAnalyze={onAnalyze} />

      <div className="mt-5 flex flex-wrap items-end gap-3 rounded-xl border border-primary-border bg-primary-soft/30 p-4">
        <label className="min-w-[260px] flex-1">
          <span className="mb-1.5 block text-xs font-bold text-text-muted">
            PACIENTE
          </span>

          <select
            className="w-full rounded-xl border border-border bg-surface px-3 py-2.5 text-sm text-text-primary"
            onChange={(event) => {
              setUploadCaseId(event.target.value)
              setUploadMessage('')
            }}
            value={uploadCaseId}
          >
            <option value="">
              Selecione um paciente
            </option>

            {sortedCases.map((item) => (
              <option
                key={item.caseId}
                value={item.caseId}
              >
                {item.patientName}
              </option>
            ))}
          </select>
        </label>

        <label
          className={[
            'inline-flex items-center gap-2 rounded-xl border px-4 py-2.5 text-sm font-bold',
            uploadCaseId && !uploadBusy
              ? 'cursor-pointer border-primary-border bg-primary-soft text-primary hover:border-primary'
              : 'cursor-not-allowed border-border bg-surface-muted text-text-muted',
          ].join(' ')}
        >
          <Plus size={17} />

          {uploadBusy
            ? 'Enviando…'
            : 'Adicionar exame'}

          <input
            accept={UPLOAD_ACCEPT}
            className="sr-only"
            disabled={!uploadCaseId || uploadBusy}
            onChange={(event) => {
              const file = event.target.files?.[0]

              if (file) {
                void uploadExam(file)
              }

              event.target.value = ''
            }}
            type="file"
          />
        </label>
      </div>

      {uploadMessage && (
        <p className="mb-0 mt-3 rounded-lg border border-border bg-surface-muted p-3 text-xs font-semibold text-text-secondary">
          {uploadMessage}
        </p>
      )}

      <div className="mt-5 flex flex-wrap items-center gap-3 rounded-xl border border-border bg-surface-muted px-4 py-3">
        <div className="flex min-w-[220px] flex-1 items-center gap-3">
          <FileSearch
            className="text-text-muted"
            size={18}
          />

          <input
            className="min-w-0 flex-1 border-0 bg-transparent text-sm text-text-primary outline-none"
            onChange={(event) => setSearch(event.target.value)}
            placeholder="Buscar paciente, exame ou arquivo…"
            type="search"
            value={search}
          />
        </div>

        <div
          aria-label="Modo de visualização"
          className="flex shrink-0 rounded-lg border border-border bg-surface p-0.5"
          role="group"
        >
          {[
            { icon: List, label: 'Todos', value: 'all' as const },
            { icon: ListTree, label: 'Por paciente', value: 'patient' as const },
          ].map(({ icon: Icon, label, value }) => (
            <button
              aria-pressed={viewMode === value}
              className={[
                'inline-flex items-center gap-1.5 rounded-md px-2.5 py-1.5 text-xs font-bold transition-colors',
                viewMode === value
                  ? 'bg-primary-soft text-primary'
                  : 'text-text-secondary hover:bg-surface-muted hover:text-text-primary',
              ].join(' ')}
              key={value}
              onClick={() => setViewMode(value)}
              type="button"
            >
              <Icon size={15} />
              {label}
            </button>
          ))}
        </div>
      </div>

      {storageError && (
        <div className="mt-4 rounded-xl border border-danger/30 bg-danger-soft p-4 text-sm font-semibold text-danger">
          {storageError}
        </div>
      )}

      {loading ? (
        <p className="mt-5 text-sm text-text-secondary">
          Consultando Garage…
        </p>
      ) : filteredExams.length === 0 ? (
        <div className="mt-5 rounded-xl border border-border bg-surface-muted p-8 text-center">
          <Database
            className="mx-auto text-text-muted"
            size={30}
          />

          <strong className="mt-3 block text-sm">
            Nenhum arquivo encontrado
          </strong>
        </div>
      ) : viewMode === 'all' ? (
        <div className="mt-5 overflow-x-auto rounded-xl border border-border">
          <table className="w-full min-w-[820px] border-collapse text-left">
            <thead className="bg-surface-muted text-xs text-text-secondary">
              <tr>
                <th className="px-4 py-3">Paciente</th>
                <th className="px-4 py-3">Exame</th>
                <th className="px-4 py-3">Olho</th>
                <th className="px-4 py-3">Arquivo</th>
                <th className="px-4 py-3 text-right">Ações</th>
              </tr>
            </thead>

            <tbody>
              {filteredExams.map((item) => (
                <SavedExamRow
                  deleting={deletePath === item.path}
                  item={item}
                  key={`${item.caseId}-${item.path}`}
                  onDelete={(exam) => void deleteExam(exam)}
                  showPatient
                />
              ))}
            </tbody>
          </table>
        </div>
      ) : (
        <div className="mt-5">
          <div className="mb-3 flex flex-wrap items-center justify-between gap-3 px-1 text-xs text-text-secondary">
            <span>
              {groupedExams.length} paciente(s) · {filteredExams.length} arquivo(s)
            </span>

            <div className="flex gap-3">
              <button
                className="font-bold text-primary hover:underline"
                onClick={() => setExpandedGroups(new Set(groupedExams.map((group) => group.key)))}
                type="button"
              >
                Expandir todos
              </button>

              <button
                className="font-bold text-primary hover:underline"
                onClick={() => setExpandedGroups(new Set())}
                type="button"
              >
                Recolher todos
              </button>
            </div>
          </div>

          <div className="overflow-x-auto rounded-xl border border-border">
            <table className="w-full min-w-[760px] border-collapse text-left">
              <thead className="bg-surface-muted text-xs text-text-secondary">
                <tr>
                  <th className="px-4 py-3">Exame</th>
                  <th className="px-4 py-3">Olho</th>
                  <th className="px-4 py-3">Arquivo</th>
                  <th className="px-4 py-3 text-right">Ações</th>
                </tr>
              </thead>

              <tbody>
                {groupedExams.map((group) => {
                  const expanded = expandedGroups.has(group.key)
                  const count = group.exams.length === group.totalCount
                    ? `${group.totalCount} arquivo(s)`
                    : `${group.exams.length} de ${group.totalCount} arquivos`

                  return (
                    <Fragment key={group.key}>
                      <tr className="border-t border-border bg-surface-muted/60">
                        <td className="p-0" colSpan={4}>
                          <button
                            aria-expanded={expanded}
                            className="flex w-full items-center gap-3 px-4 py-3 text-left hover:bg-surface-muted"
                            onClick={() => toggleGroup(group.key)}
                            type="button"
                          >
                            {expanded ? <ChevronDown size={17} /> : <ChevronRight size={17} />}
                            <UserRound className="text-text-muted" size={16} />
                            <span className="min-w-0 flex-1">
                              <strong className="block text-sm text-text-primary">
                                {group.patientName}
                              </strong>
                              <span className="block truncate text-[10px] text-text-muted">
                                {group.caseId || 'Identificador indisponível'}
                              </span>
                            </span>
                            <span className="text-xs text-text-secondary">
                              {count}
                            </span>
                          </button>
                        </td>
                      </tr>

                      {expanded && group.exams.map((item) => (
                        <SavedExamRow
                          deleting={deletePath === item.path}
                          item={item}
                          key={`${item.caseId}-${item.path}`}
                          onDelete={(exam) => void deleteExam(exam)}
                          showPatient={false}
                        />
                      ))}
                    </Fragment>
                  )
                })}
              </tbody>
            </table>
          </div>
        </div>
      )}
    </section>
  )
}
