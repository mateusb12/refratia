import { useEffect, useState } from 'react'
import clsx from 'clsx'
import { X } from 'lucide-react'
import { examType, examTypes, eyeLabel } from '../../shared/contracts/examCatalog'
import { fileIcon } from '../../shared/fileIcon'
import { formatFileSize } from '../../shared/format'
import DocumentThumbnail from '../intake/DocumentThumbnail'
import type { DropItem } from './dropzone'

const EYES = [
  { code: 'OD', label: 'Olho direito' },
  { code: 'OS', label: 'Olho esquerdo' },
  { code: 'AO', label: 'Ambos os olhos' },
]

export default function PendingFileCard({ item, disabled, onChange, onRemove }: {
  item: DropItem
  disabled: boolean
  onChange: (change: Partial<Pick<DropItem, 'examType' | 'eye'>>) => void
  onRemove: () => void
}) {
  const { file, filename } = item
  const [previewUrl, setPreviewUrl] = useState('')
  useEffect(() => {
    const url = URL.createObjectURL(file)
    setPreviewUrl(url)
    return () => URL.revokeObjectURL(url)
  }, [file])

  return (
    <li className={clsx('flex min-w-0 list-none flex-col gap-2 rounded-xl border bg-surface p-3', item.examType && item.eye ? 'border-border' : 'border-warning')}>
      <div className="flex items-start gap-2">
        <img alt="" className="h-9 w-9 flex-none object-contain" src={fileIcon(filename)} />
        <div className="min-w-0 flex-1">
          <strong className="line-clamp-2 break-all text-sm leading-5 text-text-primary" title={filename}>{filename}</strong>
          <span className="block text-xs text-text-muted">{formatFileSize(file.size)}</span>
        </div>
        <button
          aria-label={`Remover ${filename}`}
          className="-mr-1 grid h-7 w-7 flex-none place-items-center rounded-full border-0 bg-transparent text-text-muted hover:bg-danger-soft hover:text-danger disabled:opacity-50"
          disabled={disabled}
          onClick={onRemove}
          title="Remover arquivo"
          type="button"
        >
          <X size={15} />
        </button>
      </div>

      <a aria-label={`Visualizar ${filename}`} className="block hover:opacity-90" href={previewUrl || undefined} rel="noreferrer" target="_blank">
        <DocumentThumbnail file={file} previewUrl={previewUrl} sha256={`${filename}:${file.size}:${file.lastModified}`} />
      </a>

      <select
        aria-label={`Tipo de ${filename}`}
        className={clsx('w-full min-w-0 rounded-md border bg-surface px-2 py-1.5 text-sm text-text-primary', item.examType ? 'border-border' : 'border-warning')}
        disabled={disabled}
        onChange={(event) => {
          const key = event.target.value
          onChange({ examType: key, eye: examType(key)?.forcedEye ?? item.eye })
        }}
        value={item.examType}
      >
        <option value="">Não identificado</option>
        {examTypes.map((type) => <option key={type.key} value={type.key}>{type.shortLabel}</option>)}
      </select>

      <div aria-label={`Olho de ${filename}`} className="grid grid-cols-3 gap-1" role="group">
        {EYES.map(({ code, label }) => (
          <button
            aria-pressed={item.eye === code}
            className={clsx(
              'rounded-md border px-2 py-1.5 text-xs font-semibold disabled:cursor-not-allowed disabled:opacity-50',
              item.eye === code ? 'border-primary bg-primary-soft text-primary' : 'border-border-strong bg-surface text-text-secondary hover:border-primary hover:text-primary',
            )}
            disabled={disabled || Boolean(examType(item.examType)?.forcedEye)}
            key={code}
            onClick={() => onChange({ eye: code })}
            title={label}
            type="button"
          >
            {eyeLabel(code)}
          </button>
        ))}
      </div>
    </li>
  )
}
