import { useEffect, useRef, useState, type DragEvent, type MouseEvent, type ReactNode } from 'react'
import clsx from 'clsx'
import { EllipsisVertical, Expand, FileSearch, GripVertical, LoaderCircle, Trash2, TriangleAlert, X } from 'lucide-react'
import { examShortLabel, examTypes, eyeLabel, type ExamKey, type Eye } from '../../shared/contracts/examCatalog'
import type { IntakeClassification, IntakeInspection } from '../../shared/contracts/intake'
import { fileIcon } from '../../shared/fileIcon'
import { formatFileSize } from '../../shared/format'
import type { IntakeFile } from './intakeCheckpoint'
import { completeElsewhere } from './examProtocol'
import DocumentThumbnail from './DocumentThumbnail'

const EYES: ReadonlyArray<{ code: Eye; label: string }> = [
  { code: 'OD', label: 'Olho direito' },
  { code: 'OS', label: 'Olho esquerdo' },
  { code: 'AO', label: 'Ambos os olhos' },
]

// Breakpoints use the board's own width: the app sidebar makes viewport breakpoints misleading here.
const SIDE_PANEL_MIN_WIDTH = 1040 // three ≥230px columns + a ≥300px preview; narrower → preview opens in a dialog
const THREE_COLUMNS_MIN_WIDTH = 680 // narrower → groups stack and drag-and-drop is off (OD/OE/AO buttons only)
const DRAG_TYPE = 'application/x-refratia-sha256'

function metadataLine(item: IntakeInspection) {
  const details = [formatFileSize(item.size)]
  if (item.pages) details.push(`${item.pages} páginas`)
  if (item.width && item.height) details.push(`${item.width} × ${item.height}px`)
  return details.join(' · ')
}

function useWidth(node: HTMLElement | null) {
  const [width, setWidth] = useState(0)
  useEffect(() => {
    if (!node) return
    const observer = new ResizeObserver(([entry]) => setWidth(entry.contentRect.width))
    observer.observe(node)
    return () => observer.disconnect()
  }, [node])
  return width
}

function DocumentViewer({ file, previewUrl, filename }: { file: File; previewUrl: string; filename: string }) {
  if (file.type === 'application/pdf') return <iframe className="h-full w-full border-0" src={previewUrl} title={`Prévia de ${filename}`} />
  if (file.type.startsWith('image/')) return <img alt={`Prévia de ${filename}`} className="h-full w-full object-contain" src={previewUrl} />
  return <p className="m-0 p-4 text-xs text-text-secondary">A prévia deste formato não está disponível no navegador.</p>
}

function PreviewDetails({ intakeFile, item, classification, source, action, viewer }: {
  intakeFile: IntakeFile
  item: IntakeInspection
  classification: IntakeClassification
  source: string
  action: ReactNode
  viewer: boolean
}) {
  const eye = EYES.find(({ code }) => code === classification.eye)
  return (
    <div className="flex h-full min-h-0 flex-col gap-3">
      <div className="flex items-start gap-2">
        <img alt="" className="mt-0.5 h-5 w-5 flex-none object-contain" src={fileIcon(item.filename)} />
        <strong className="min-w-0 flex-1 break-all text-sm">{item.filename}</strong>
        {action}
      </div>
      <dl className="m-0 grid grid-cols-[auto_minmax(0,1fr)] gap-x-3 gap-y-1 text-xs">
        <dt className="text-text-muted">Tipo</dt>
        <dd className={clsx('m-0', classification.examType ? 'text-text-primary' : 'font-semibold text-danger')}>
          {classification.examType ? examShortLabel(classification.examType) : 'Não definido'}
        </dd>
        <dt className="text-text-muted">Olho</dt>
        <dd className={clsx('m-0', eye ? 'text-text-primary' : 'font-semibold text-danger')}>
          {eye ? `${eyeLabel(eye.code)} — ${eye.label}` : 'Não definido'}
        </dd>
        <dt className="text-text-muted">Arquivo</dt>
        <dd className="m-0 text-text-secondary">{metadataLine(item)}</dd>
        {source && <><dt className="text-text-muted">Origem</dt><dd className="m-0 text-text-secondary">{source}</dd></>}
      </dl>
      <div className="min-h-0 flex-1 overflow-hidden rounded-lg border border-border bg-surface">
        {viewer
          ? <DocumentViewer file={intakeFile.file} filename={item.filename} previewUrl={intakeFile.previewUrl} />
          : <p className="m-0 grid h-full place-items-center p-4 text-xs text-text-muted">Prévia aberta em tela ampliada.</p>}
      </div>
    </div>
  )
}

// Native popover: top layer (not clipped by the scrolling column), light dismiss and Escape come from the browser.
function CardMenu({ sha256, filename, eye, onMove, onRemove }: {
  sha256: string
  filename: string
  eye: Eye
  onMove: (eye: Eye) => void
  onRemove: () => void
}) {
  const menu = useRef<HTMLDivElement>(null)
  const id = `acoes-${sha256}`
  const hide = () => { if (menu.current?.matches(':popover-open')) menu.current.hidePopover() }
  // Runs before the popoverTarget toggle: anchor the fixed menu under the button, or above it near the viewport bottom.
  const place = (event: MouseEvent<HTMLButtonElement>) => {
    const rect = event.currentTarget.getBoundingClientRect()
    const style = menu.current!.style
    const below = rect.bottom + 140 < window.innerHeight
    style.top = below ? `${rect.bottom + 4}px` : 'auto'
    style.bottom = below ? 'auto' : `${window.innerHeight - rect.top + 4}px`
    style.right = `${window.innerWidth - rect.right}px`
  }
  const item = 'flex w-full items-center gap-2 rounded-md border-0 bg-transparent px-2.5 py-2 text-left text-sm'
  return (
    <>
      <button
        aria-label={`Ações de ${filename}`}
        className="-mr-1 grid h-7 w-7 flex-none place-items-center rounded-full border-0 bg-transparent text-text-muted hover:bg-surface-muted hover:text-text-primary"
        onClick={place}
        popoverTarget={id}
        title="Mais ações"
        type="button"
      >
        <EllipsisVertical size={16} />
      </button>
      <div
        className="fixed inset-auto m-0 min-w-48 rounded-lg border border-border bg-surface-elevated p-1 text-text-primary shadow-md"
        id={id}
        onToggle={(event) => { if (event.newState === 'open') window.addEventListener('scroll', hide, { capture: true, once: true }) }}
        popover="auto"
        ref={menu}
      >
        {EYES.filter(({ code }) => code !== eye).map(({ code, label }) => (
          <button className={clsx(item, 'hover:bg-primary-soft hover:text-primary')} key={code} onClick={() => { hide(); onMove(code) }} type="button">
            Mover para <strong>{eyeLabel(code)}</strong><span className="text-xs text-text-muted">{label}</span>
          </button>
        ))}
        <hr className="my-1 border-0 border-t border-border" />
        <button className={clsx(item, 'text-danger hover:bg-danger-soft')} onClick={() => { hide(); onRemove() }} type="button">
          <Trash2 size={15} /> Remover arquivo
        </button>
      </div>
    </>
  )
}

// Native modal dialog: Escape, focus trapping and focus return come from the browser.
function PreviewDialog({ open, onClose, children }: { open: boolean; onClose: () => void; children: (close: ReactNode) => ReactNode }) {
  const ref = useRef<HTMLDialogElement>(null)
  useEffect(() => {
    const dialog = ref.current
    if (!dialog) return
    if (open && !dialog.open) {
      dialog.showModal()
      dialog.querySelector<HTMLButtonElement>('[data-close]')?.focus()
    } else if (!open && dialog.open) dialog.close()
  }, [open])
  const close = (
    <button
      aria-label="Fechar prévia"
      className="grid h-9 w-9 flex-none place-items-center rounded-full border border-border bg-surface text-text-secondary hover:border-border-strong hover:text-text-primary"
      data-close
      onClick={onClose}
      type="button"
    >
      <X size={17} />
    </button>
  )
  return (
    <dialog
      aria-label="Prévia do documento"
      className="m-auto h-[min(92vh,960px)] w-[min(1100px,calc(100vw-1.5rem))] max-w-none rounded-xl border border-border bg-surface-elevated p-4 text-text-primary shadow-md backdrop:bg-black/50 max-[580px]:p-3"
      onClick={(event) => { if (event.target === event.currentTarget) onClose() }}
      onClose={onClose}
      ref={ref}
    >
      {open && children(close)}
    </dialog>
  )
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
  const [selectedSha, setSelectedSha] = useState<string | null>(null)
  const [draggedSha, setDraggedSha] = useState<string | null>(null)
  const [dropEye, setDropEye] = useState<Eye | null>(null)
  const [dialogOpen, setDialogOpen] = useState(false)
  const [root, setRoot] = useState<HTMLDivElement | null>(null)
  const width = useWidth(root)
  const sidePanel = width >= SIDE_PANEL_MIN_WIDTH
  const threeColumns = width >= THREE_COLUMNS_MIN_WIDTH

  const isComplete = (sha256: string) => Boolean(classifications[sha256].examType && classifications[sha256].eye)
  const selected = files.find(({ sha256 }) => sha256 === selectedSha)

  // Initial pick (or recovery when the selected file is gone): first incomplete file, else the first one.
  // Only runs when nothing valid is selected, so classifying never moves the selection.
  useEffect(() => {
    if (selected || !files.length) return
    setSelectedSha((files.find(({ sha256 }) => !isComplete(sha256)) ?? files[0]).sha256)
  }, [files, selected]) // eslint-disable-line react-hooks/exhaustive-deps

  if (!files.length) return null

  const sourceText = (sha256: string) => {
    const item = inspections[sha256]
    const suggestion = item.candidates.find((candidate) => candidate.score > 0 && !completeElsewhere(classifications, sha256, candidate.examType))
    return suggestion ? `Sugestão pelos metadados técnicos: ${examShortLabel(suggestion.examType)}.` : ''
  }

  const show = (sha256: string) => {
    setSelectedSha(sha256)
    if (!sidePanel) setDialogOpen(true)
  }

  const remove = (sha256: string) => {
    if (sha256 === selected?.sha256) {
      const index = files.findIndex((file) => file.sha256 === sha256)
      setSelectedSha((files[index + 1] ?? files[index - 1])?.sha256 ?? null)
      if (files.length === 1) setDialogOpen(false)
    }
    onRemove(sha256)
  }

  const endDrag = () => {
    setDraggedSha(null)
    setDropEye(null)
  }

  const startDrag = (event: DragEvent<HTMLElement>, sha256: string) => {
    event.dataTransfer.effectAllowed = 'move'
    event.dataTransfer.setData(DRAG_TYPE, sha256)
    const card = event.currentTarget.closest('article')
    if (card) event.dataTransfer.setDragImage(card, 16, 16)
    setDraggedSha(sha256)
  }

  const renderCard = ({ file, sha256, previewUrl }: IntakeFile) => {
    const item = inspections[sha256]
    const classification = classifications[sha256]
    const taken = (exam: string) => completeElsewhere(classifications, sha256, exam)
    const source = sourceText(sha256)
    const isSelected = sha256 === selected?.sha256
    // Desktop: the column already says the eye, so classified cards move via drag or the ⋮ menu.
    // Eye buttons stay where they resolve something (pending files) or replace drag-and-drop (stacked layout).
    const menu = threeColumns && Boolean(classification.eye)
    return (
      <article
        aria-current={isSelected || undefined}
        className={clsx(
          'flex min-w-0 flex-col gap-1.5 rounded-lg border bg-surface p-2 transition-[border-color,box-shadow,opacity]',
          isSelected ? 'border-primary shadow-[0_0_0_1px_var(--primary)]' : classification.eye && !classification.examType ? 'border-warning' : 'border-border hover:border-border-strong',
          draggedSha === sha256 && 'opacity-50',
        )}
        key={sha256}
      >
        <div className="flex items-start gap-1.5">
          {threeColumns && (
            <span
              aria-hidden="true"
              className="-ml-1 flex h-5 w-4 flex-none cursor-grab items-center justify-center text-text-muted hover:text-text-primary active:cursor-grabbing"
              draggable
              onDragEnd={endDrag}
              onDragStart={(event) => startDrag(event, sha256)}
              title="Arraste para outra coluna"
            >
              <GripVertical size={16} />
            </span>
          )}
          <img alt="" className="mt-0.5 h-4 w-4 flex-none object-contain" src={fileIcon(item.filename)} />
          <button
            className={clsx('line-clamp-2 min-w-0 flex-1 break-all border-0 bg-transparent p-0 text-left text-sm font-semibold leading-5 hover:text-primary', isSelected ? 'text-primary' : 'text-text-primary')}
            onClick={() => show(sha256)}
            title={item.filename}
            type="button"
          >
            {item.filename}
          </button>
          {menu ? (
            <CardMenu eye={classification.eye as Eye} filename={item.filename} onMove={(eye) => onClassify(sha256, { eye })} onRemove={() => remove(sha256)} sha256={sha256} />
          ) : (
            <button
              aria-label={`Remover ${item.filename}`}
              className="-mr-1 grid h-7 w-7 flex-none place-items-center rounded-full border-0 bg-transparent text-text-muted hover:bg-danger-soft hover:text-danger"
              onClick={() => remove(sha256)}
              title="Remover arquivo"
              type="button"
            >
              <X size={15} />
            </button>
          )}
        </div>
        <button aria-label={`Visualizar ${item.filename}`} className="block w-full rounded-md border-0 bg-transparent p-0 hover:opacity-90" onClick={() => show(sha256)} type="button">
          <DocumentThumbnail file={file} previewUrl={previewUrl} sha256={sha256} />
        </button>
        <span className="block truncate text-xs text-text-muted" title={[metadataLine(item), source].filter(Boolean).join(' · ')}>{metadataLine(item)}</span>
        <select
          aria-label={`Tipo de ${item.filename}`}
          className={clsx('w-full min-w-0 rounded-md border bg-surface px-2 py-1.5 text-sm', classification.examType ? 'border-border' : 'border-warning')}
          onChange={(event) => onClassify(sha256, { examType: event.target.value as ExamKey | '' })}
          value={classification.examType}
        >
          <option value="">Escolha o tipo…</option>
          {examTypes.map((type) => {
            // Already OD+OS (or AO) in other files: kept visible but disabled, unless it is this file's current value.
            const full = type.key !== classification.examType && taken(type.key)
            return <option disabled={full} key={type.key} value={type.key}>{type.shortLabel}{full ? ' (já completo)' : ''}</option>
          })}
        </select>
        {!classification.examType && <p className="m-0 text-xs font-semibold text-warning" role="alert">Falta definir o tipo do exame.</p>}
        {!menu && (
          <div aria-label={`Olho de ${item.filename}`} className="grid grid-cols-3 gap-1" role="group">
            {EYES.map(({ code, label }) => (
              <button
                aria-pressed={classification.eye === code}
                className={clsx(
                  'rounded-md border px-2 text-xs font-semibold',
                  threeColumns ? 'py-1.5' : 'min-h-10',
                  classification.eye === code ? 'border-primary bg-primary-soft text-primary' : 'border-border-strong bg-surface text-text-secondary hover:border-primary hover:text-primary',
                )}
                key={code}
                onClick={() => onClassify(sha256, { eye: code })}
                title={label}
                type="button"
              >
                {eyeLabel(code)}
              </button>
            ))}
          </div>
        )}
      </article>
    )
  }

  const pending = files.filter(({ sha256 }) => !classifications[sha256].eye)
  const completeCount = files.filter(({ sha256 }) => isComplete(sha256)).length
  const selectedDetails = (action: ReactNode, viewer: boolean) => selected && (
    <PreviewDetails
      action={action}
      classification={classifications[selected.sha256]}
      intakeFile={selected}
      item={inspections[selected.sha256]}
      source={sourceText(selected.sha256)}
      viewer={viewer}
    />
  )

  return (
    <div className="mt-4 rounded-xl border border-border bg-surface-muted" ref={setRoot}>
      <div className="flex items-start gap-3 border-b border-border px-4 py-3.5">
        <FileSearch className="mt-0.5 flex-none text-primary" size={17} />
        <div className="min-w-0">
          <span className="block text-[10px] font-bold uppercase tracking-[0.12em] text-primary">Etapa 3 · Conferir dados</span>
          <strong className="text-sm">Confirme o tipo e o olho de cada arquivo</strong>
        </div>
        <div className="ml-auto flex flex-none items-center gap-2">
          {loading && <LoaderCircle className="animate-spin text-primary" size={16} />}
          <span className={clsx('rounded-full border px-2.5 py-1 text-xs font-bold', completeCount === files.length ? 'border-success bg-success-soft text-success' : 'border-border bg-surface text-text-secondary')}>
            {completeCount}/{files.length} completos
          </span>
        </div>
      </div>
      {error && <div className="flex gap-2 border-b border-warning bg-warning-soft px-4 py-3 text-xs text-warning"><TriangleAlert size={15} />{error}</div>}

      <div className={clsx('grid gap-4 p-3', sidePanel && 'grid-cols-[minmax(0,1fr)_minmax(300px,32%)] items-start')}>
        <div className="min-w-0">
          {pending.length > 0 && (
            <section className="mb-3 rounded-xl border border-warning bg-warning-soft p-2.5">
              <div className="mb-2 flex flex-wrap items-baseline gap-x-2 gap-y-0.5 px-0.5">
                <strong className="flex items-center gap-1.5 text-sm text-warning"><TriangleAlert size={15} />Pendentes ({pending.length})</strong>
                <span className="text-xs text-text-secondary">Defina o olho destes arquivos para continuar.</span>
              </div>
              <div className={clsx('grid gap-2', threeColumns ? 'grid-cols-3' : 'grid-cols-1')}>{pending.map(renderCard)}</div>
            </section>
          )}

          <div className={clsx('grid gap-3', threeColumns ? 'grid-cols-3' : 'grid-cols-1')}>
            {EYES.map(({ code, label }) => {
              const groupItems = files.filter(({ sha256 }) => classifications[sha256].eye === code)
              const draggedEye = draggedSha ? classifications[draggedSha]?.eye : undefined
              const available = Boolean(draggedSha) && draggedEye !== code
              const over = available && dropEye === code
              return (
                <section
                  aria-label={`${eyeLabel(code)} — ${label}`}
                  className={clsx(
                    'flex min-w-0 flex-col rounded-xl border transition-colors',
                    over ? 'border-primary bg-primary-soft' : available ? 'border-dashed border-primary bg-surface' : 'border-border bg-surface',
                  )}
                  key={code}
                  onDragLeave={(event) => {
                    if (!event.currentTarget.contains(event.relatedTarget as Node | null)) setDropEye((current) => (current === code ? null : current))
                  }}
                  onDragOver={(event) => {
                    // The source column is not a target: no preventDefault → the browser shows "no drop".
                    if (!available || !event.dataTransfer.types.includes(DRAG_TYPE)) return
                    event.preventDefault()
                    event.dataTransfer.dropEffect = 'move'
                    if (!over) setDropEye(code)
                  }}
                  onDrop={(event) => {
                    event.preventDefault()
                    const sha256 = event.dataTransfer.getData(DRAG_TYPE) || draggedSha
                    if (sha256 && classifications[sha256]) onClassify(sha256, { eye: code })
                    endDrag()
                  }}
                >
                  <header className={clsx('flex h-10 items-center justify-between gap-2 rounded-t-xl border-b px-3', over ? 'border-primary text-primary' : 'border-border')}>
                    <div className="min-w-0 truncate">
                      <strong className="text-sm">{eyeLabel(code)}</strong>
                      {/* Same line, same height: the hint swaps in without shifting the cards below. */}
                      <span className={clsx('ml-1.5 text-xs', over ? 'font-semibold text-primary' : 'text-text-muted')}>{over ? 'Solte para mover' : label}</span>
                    </div>
                    <span className="flex-none rounded-full border border-border bg-surface px-2 py-0.5 text-xs font-bold text-text-secondary">{groupItems.length}</span>
                  </header>
                  <div className={clsx('grid content-start gap-2 p-2', threeColumns && 'max-h-[min(70vh,780px)] min-h-[160px] flex-1 overflow-y-auto')}>
                    {groupItems.map(renderCard)}
                    {!groupItems.length && (
                      <p className={clsx('m-0 p-3 text-center text-xs text-text-muted', threeColumns && 'grid min-h-[140px] place-items-center rounded-lg border border-dashed border-border')}>
                        {threeColumns ? 'Nenhum documento. Arraste um arquivo para cá.' : 'Nenhum arquivo'}
                      </p>
                    )}
                  </div>
                </section>
              )
            })}
          </div>
        </div>

        {sidePanel && (
          <aside aria-label="Prévia do documento" className="sticky top-[106px] flex h-[calc(100vh-122px)] max-h-[900px] min-h-[420px] min-w-0 flex-col gap-2 rounded-xl border border-border bg-surface p-3">
            <span className="text-[10px] font-bold uppercase tracking-[0.12em] text-primary">Prévia do documento</span>
            <div className="min-h-0 flex-1">
              {selectedDetails(
                <button
                  className="inline-flex flex-none items-center gap-1 rounded-md border border-border bg-surface px-2 py-1 text-xs font-semibold text-primary hover:border-primary"
                  onClick={() => setDialogOpen(true)}
                  type="button"
                >
                  <Expand size={13} /> Ampliar
                </button>,
                !dialogOpen,
              )}
            </div>
          </aside>
        )}
      </div>

      <p className="mb-0 border-t border-border px-4 py-3 text-xs text-text-secondary">
        {completeCount} de {files.length} arquivos classificados
      </p>

      <PreviewDialog onClose={() => setDialogOpen(false)} open={dialogOpen && Boolean(selected)}>
        {(close) => selectedDetails(close, true)}
      </PreviewDialog>
    </div>
  )
}
