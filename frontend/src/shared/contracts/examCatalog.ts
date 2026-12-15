import catalog from './exam-types.json' with { type: 'json' }

// exam-types.json mirrors backend shared/examtype (a Go test fails when they drift). TypeScript widens JSON imports
// to string, so the keys are repeated as literals; tests/contracts.test.mjs fails when they drift from the JSON.
export const EXAM_KEYS = [
  'pentacam_corneal_tomography',
  'iol_calculation',
  'refractometry',
  'specular_microscopy',
  'fundus_retinography',
  'oct_retina',
  'anterior_segment_photo',
  'corneal_topography_other',
] as const
export type ExamKey = (typeof EXAM_KEYS)[number]

export type Eye = 'OD' | 'OS' | 'AO'

export interface ExamType {
  key: ExamKey
  label: string
  shortLabel: string
  protocol: 'official' | 'out_of_protocol'
  filenameLabel: string
  filenameAliases: string[]
  forcedEye?: Eye
}

export const examTypes = catalog as ExamType[]

export const examType = (key: unknown) => examTypes.find((exam) => exam.key === key)

export const examLabel = (key: string) => examType(key)?.label ?? key.replaceAll('_', ' ')

export const examShortLabel = (key: string) => examType(key)?.shortLabel ?? key.replaceAll('_', ' ')

/** OD, OS or AO; OE is the Portuguese OS. */
export function normalizeEye(value: unknown): Eye | null {
  const eye = typeof value === 'string' ? value.trim().toUpperCase() : ''
  if (eye === 'OE') return 'OS'
  return eye === 'OD' || eye === 'OS' || eye === 'AO' ? eye : null
}

export const eyeLabel = (eye: string) => (eye === 'OS' ? 'OE' : eye)

// Mirrors backend classification.CanonicalClassificationFromFilename; tests/filename-vectors.json is run by both.
const CANONICAL_TIMESTAMP = /^\d{8}_\d{4,6}$/
// Legacy Pentacam exports omit the exam label and put the eye before a
// DDMMYYYY_HHMMSS timestamp (for example: PATIENT_OD_07122026_170928.pdf).
const LEGACY_PENTACAM_SUFFIX = /_(OD|OS|OE)_(\d{8})_(\d{6})$/i
const escapeRegExp = (text: string) => text.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
const FILENAME_EXAM = new RegExp(
  `(^|[\\s_-])(${examTypes
    .flatMap((exam) => exam.filenameAliases)
    .sort((left, right) => right.length - left.length)
    .map((alias) => escapeRegExp(alias).replace(/[_\s]+/g, '[_\\s]+'))
    .join('|')})([\\s_-]|$)`,
  'i',
)
const FILENAME_EYE = /(^|[\s_-])(OD|OE|OS|AO)([\s_-]|$)/i

const examByLabel = (label: string) => {
  const normalized = label.trim().toUpperCase()
  return examTypes.find((exam) => exam.filenameAliases.includes(normalized))
}

/** Canonical names are LABEL__EYE__PATIENT__…__YYYYMMDD_HHMM[SS]; other names are searched for a label and an eye token. */
export function classifyFilename(name: string): { examType: ExamKey; eye: Eye } | null {
  const filename = name.trim().split(/[\\/]/).pop() ?? ''
  const extension = filename.includes('.') ? filename.slice(filename.lastIndexOf('.')) : ''
  const stem = filename.slice(0, filename.length - extension.length)
  const parts = filename.split('__')
  const last = parts[parts.length - 1]
  if (parts.length >= 4 && CANONICAL_TIMESTAMP.test(last.endsWith(extension) ? last.slice(0, last.length - extension.length) : last) && parts.slice(2, -1).join('__').trim() !== '') {
    const exam = examByLabel(parts[0])
    const eye = exam?.forcedEye ?? normalizeEye(parts[1])
    if (exam && eye) return { examType: exam.key, eye }
  }

  // These older exports contain no exam label, so their dated eye suffix is
  // the signal that identifies them as Pentacam files.
  const legacyPentacam = stem.match(LEGACY_PENTACAM_SUFFIX)
  if (legacyPentacam) {
    const eye = normalizeEye(legacyPentacam[1])
    if (eye) return { examType: 'pentacam_corneal_tomography', eye }
  }

  const label = stem.match(FILENAME_EXAM)?.[2]
  const exam = label ? examByLabel(label.replace(/[_\s]+/g, '_')) : undefined
  if (!exam) return null
  if (exam.forcedEye) return { examType: exam.key, eye: exam.forcedEye }
  const eye = normalizeEye(stem.match(FILENAME_EYE)?.[2])
  return eye ? { examType: exam.key, eye } : null
}
