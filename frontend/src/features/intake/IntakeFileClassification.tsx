import { useState } from 'react'
import { Eye, FileSearch, LoaderCircle, TriangleAlert, X } from 'lucide-react'
import { classifyFilename, examShortLabel, examTypes, type ExamKey } from '../../shared/contracts/examCatalog'
import type { IntakeClassification, IntakeInspection } from '../../shared/contracts/intake'
import { fileIcon } from '../../shared/fileIcon'
import { formatFileSize } from '../../shared/format'
import type { IntakeFile } from './intakeCheckpoint'

function metadataLine(item: IntakeInspection) {
  const details = [formatFileSize(item.size)]
  if (item.pages) details.push(`${item.pages} páginas`)
  if (item.width && item.height) details.push(`${item.width} × ${item.height}px`)
  return details.join(' · ')
}

export default function IntakeFileClassification({
  files,
  inspections,
  classifications,
  loading,
  error,
  onClassify,
  onRemove,
}: {
  files: IntakeFile[]
  inspections: Record<string, IntakeInspection>
  classifications: Record<string, IntakeClassification>
  loading: boolean
  error: string
  onClassify: (sha256: string, change: Partial<Pick<IntakeClassification, 'examType' | 'eye'>>) => void
  onRemove: (sha256: string) => void
}) {
  const [draggedSha, setDraggedSha] = useState<string | null>(null)
  const [collapsedPreviews, setCollapsedPreviews] = useState<Set<string>>(new Set())

  if (!files.length) return null

  const eyeGroups = [
    { key: 'OD', label: 'Olho direito', code: 'OD', detail: 'Arraste os exames para este olho' },
    { key: 'OS', label: 'Olho esquerdo', code: 'OS', detail: 'Arraste os exames para este olho' },
    { key: 'AO', label: 'Ambos os olhos', code: 'AO', detail: 'Exames que se aplicam aos dois olhos' },
  ] as const

  const renderFile = ({ file, sha256, previewUrl }: IntakeFile, fillContainer = false) => {
    const item = inspections[sha256]
    const classification = classifications[sha256]
    const suggestion = item.candidates.find((candidate) => candidate.score > 0)
    const recognized = Boolean((item.recognizedExamType && item.recognizedEye) || classifyFilename(item.filename))
    const previewOpen = !collapsedPreviews.has(sha256)
    return (
      <div
        className={[
          'relative grid max-w-full cursor-grab grid-cols-[auto_minmax(0,1fr)] gap-3 border border-transparent px-3 py-3 transition-[background,border-color,box-shadow,transform] duration-150 hover:-translate-y-px hover:border-primary hover:bg-primary-soft/20 hover:shadow-sm active:cursor-grabbing sm:grid-cols-[auto_minmax(0,auto)_220px] sm:items-center',
          fillContainer ? 'w-full' : 'w-fit',
        ].join(' ')}
        draggable
        key={sha256}
        onDragEnd={() => setDraggedSha(null)}
        onDragStart={() => setDraggedSha(sha256)}
      >
        <div className="grid h-12 w-12 place-items-center overflow-hidden rounded-lg border border-border bg-surface">
          {item.contentType.startsWith('image/')
            ? <img alt="" className="h-full w-full object-cover" src={previewUrl} />
            : <img alt="" className="h-10 w-10 object-contain" src={fileIcon(item.filename)} />}
        </div>
        <div className="min-w-0">
          <strong className="block truncate text-sm" title={item.filename}>{item.filename}</strong>
          <span className="block truncate text-xs text-text-muted" title={`${metadataLine(item)}${suggestion ? ` · sugestão: ${examShortLabel(suggestion.examType)}` : ''}`}>
            {metadataLine(item)}{suggestion ? ` · sugestão: ${examShortLabel(suggestion.examType)}` : ''}
          </span>
          <button
              className="mt-1 inline-flex items-center gap-1 border-0 bg-transparent p-0 text-[11px] font-semibold text-primary hover:text-primary-hover"
              onClick={() => setCollapsedPreviews((current) => {
                const next = new Set(current)
                if (previewOpen) next.add(sha256)
                else next.delete(sha256)
                return next
              })}
              type="button"
            >
              <Eye size={13} /> {previewOpen ? 'Ocultar prévia' : 'Ver prévia'}
            </button>
        </div>
        <div className="col-span-2 grid min-w-0 grid-cols-1 gap-2 sm:contents">
          <select
            aria-label={`Tipo de ${item.filename}`}
            className="min-w-0 rounded-lg border border-border bg-surface px-3 py-2 text-sm"
            onChange={(event) => onClassify(sha256, { examType: event.target.value as ExamKey | '' })}
            value={classification.examType}
          >
            <option value="">Escolha o tipo…</option>
            {examTypes.map((type) => <option key={type.key} value={type.key}>{type.shortLabel}</option>)}
          </select>
          {recognized && (
            <span className="col-span-2 text-[10px] text-success sm:col-span-3">
              Reconhecido pela nomenclatura padronizada; você pode corrigir.
            </span>
          )}
        </div>
        <button
          aria-label={`Remover ${item.filename}`}
          className="absolute right-2 top-2 grid h-8 w-8 place-items-center rounded-full text-text-muted hover:bg-danger-soft hover:text-danger"
          onClick={() => onRemove(sha256)}
          type="button"
        >
          <X size={15} />
        </button>
        {previewOpen && (
          <div className="col-span-full mt-2 overflow-hidden rounded-lg border border-border bg-surface">
            {file.type === 'application/pdf' ? (
              <iframe
                className="h-[360px] w-full border-0"
                src={previewUrl}
                title={`Prévia de ${item.filename}`}
              />
            ) : file.type.startsWith('image/') ? (
              <img
                alt={`Prévia de ${item.filename}`}
                className="max-h-[360px] w-full object-contain"
                src={previewUrl}
              />
            ) : (
              <p className="m-0 p-4 text-xs text-text-secondary">
                A prévia deste formato não está disponível no navegador.
              </p>
            )}
          </div>
        )}
      </div>
    )
  }

  return (
    <div className="mt-4 rounded-xl border border-border bg-surface-muted/50">
      <div className="flex items-start gap-3 border-b border-border px-4 py-3.5">
        <FileSearch className="mt-0.5 flex-none text-primary" size={17} />
        <div>
          <span className="block text-[10px] font-bold uppercase tracking-[0.12em] text-primary">
            Etapa 3 · Conferir dados
          </span>
          <strong className="text-sm">Confirme o tipo e o olho de cada arquivo</strong>
          <p className="mb-0 mt-1 text-xs leading-relaxed text-text-secondary">A sugestão usa metadados técnicos e, quando o arquivo já segue a nomenclatura padronizada, usa o nome como sinal. Você pode corrigir qualquer classificação.</p>
        </div>
        {loading && <LoaderCircle className="ml-auto animate-spin text-primary" size={16} />}
      </div>
      {error && <div className="flex gap-2 border-b border-warning/30 bg-warning-soft px-4 py-3 text-xs text-warning"><TriangleAlert size={15} />{error}</div>}
      <div className="grid gap-3 p-3 lg:grid-cols-2">
        {eyeGroups.map((group) => {
          const groupItems = files.filter(({ sha256 }) => {
            const eye = classifications[sha256].eye
            return eye === group.code || (eye === '' && group.code === 'OD')
          })
          const fullWidth = group.code === 'AO' && groupItems.length >= 2
          return (
            <section
              className={[
                'min-h-[220px] overflow-hidden rounded-xl border border-border bg-surface/40 transition-colors',
                fullWidth ? 'lg:col-span-2' : '',
              ].join(' ')}
              key={group.key}
              onDragOver={(event) => event.preventDefault()}
              onDrop={(event) => {
                event.preventDefault()
                if (draggedSha) {
                  onClassify(draggedSha, { eye: group.code })
                  setDraggedSha(null)
                }
              }}
            >
              <div className="flex items-center justify-between gap-3 border-b border-border bg-surface-muted/60 px-3 py-2.5">
                <div>
                  <strong className="block text-sm">{group.label}{group.code && ` (${group.code})`}</strong>
                  <span className="text-[11px] text-text-muted">{group.detail}</span>
                </div>
                <span className="rounded-full border border-border bg-surface px-2 py-1 text-[10px] font-bold text-text-secondary">{groupItems.length}</span>
              </div>
              <div className={fullWidth ? 'grid gap-3 p-3 sm:grid-cols-2' : 'min-h-[165px] divide-y divide-border'}>
                {groupItems.length ? groupItems.map((item) => renderFile(item, fullWidth)) : (
                  <div className="grid min-h-[165px] place-items-center p-6 text-center text-xs text-text-muted">
                    Arraste um exame para cá
                  </div>
                )}
              </div>
            </section>
          )
        })}
      </div>
      {files.every(({ sha256 }) => inspections[sha256].recognizedExamType && inspections[sha256].recognizedEye) && (
        <p className="mb-0 border-t border-border px-4 py-3 text-xs text-success">
          Todos os arquivos foram reconhecidos pela nomenclatura padronizada.
        </p>
      )}
    </div>
  )
}
