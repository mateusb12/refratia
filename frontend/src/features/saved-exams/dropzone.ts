import { classifyFilename } from '../../shared/contracts/examCatalog.ts'
import { UPLOAD_CONTENT_TYPES } from '../../shared/upload.ts'

export function directUploadContentType(file: { name: string; type: string }) {
  if (file.type) return file.type

  const extension = file.name.split('.').pop()?.toLowerCase()
  return UPLOAD_CONTENT_TYPES[extension ?? ''] ?? 'application/octet-stream'
}

/** The patient in a canonical LABEL__EYE__NOME__DATA name ("_" is a space); '' when the name has no such segment. */
export function patientNameFromFilename(name: string): string {
  const base = name.trim().split(/[\\/]/).pop() ?? ''
  const stem = base.includes('.') ? base.slice(0, base.lastIndexOf('.')) : base
  const parts = stem.split('__')
  if (parts.length >= 4) {
    return parts
      .slice(2, -1)
      .join(' ')
      .replace(/_/g, ' ')
      .replace(/\s+/g, ' ')
      .trim()
      .toLocaleUpperCase('pt-BR')
  }

  // Legacy Pentacam exports use "PATIENT_OD_DDMMYYYY_HHMMSS" and have
  // inconsistent underscores inside the patient name.
  const legacyPentacam = stem.match(/^(.+)_(OD|OS|OE)_(\d{8})_(\d{6})$/i)
  if (!legacyPentacam) return ''
  return legacyPentacam[1]
    .replace(/_/g, ' ')
    .replace(/\s+/g, ' ')
    .trim()
    .toLocaleUpperCase('pt-BR')
}

export interface DropItem {
  file: File
  filename: string
  examType: string
  eye: string
}

export function summarizeDrop(files: File[]) {
  const items: DropItem[] = []
  const ignored: string[] = []
  const duplicates: string[] = []
  const seen = new Set<string>()
  for (const file of files) {
    const extension = file.name.split('.').pop()?.toLowerCase() ?? ''
    if (!Object.hasOwn(UPLOAD_CONTENT_TYPES, extension)) {
      ignored.push(file.name)
      continue
    }
    // Same filename twice in one batch: keep the first, so a later file never shadows it.
    if (seen.has(file.name)) {
      duplicates.push(file.name)
      continue
    }
    seen.add(file.name)
    const classification = classifyFilename(file.name)
    items.push({ file, filename: file.name, examType: classification?.examType ?? '', eye: classification?.eye ?? '' })
  }

  const names = items.map((item) => patientNameFromFilename(item.filename))
  const counts = new Map<string, number>()
  for (const name of names) {
    if (name) counts.set(name, (counts.get(name) ?? 0) + 1)
  }
  const [patientName = ''] = [...counts].sort((left, right) => right[1] - left[1])[0] ?? []

  // An empty name counts as a distinct value: a blank among named files is a conflict too.
  return { items, ignored, duplicates, patientName, nameConflict: new Set(names).size > 1 }
}
