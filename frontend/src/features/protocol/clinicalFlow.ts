import { examEye, fieldValue } from '../../shared/contracts/exam-contracts.ts'
import { asDateOrder, birthDateIso, dateParts, isoDateOrNull, parseDate } from '../../shared/date.ts'

// Protocolo_RefratIA_FINAL p14 / p45 item 45g: the only place the age thresholds live.
export const MIN_PROTOCOL_AGE = 18
export const FLOW_B_MIN_AGE = 40
export const FLOW_C_MIN_AGE = 55

export type ClinicalFlow = 'A' | 'B' | 'C' | 'out_of_scope'

export function selectClinicalFlow(age: number | null): ClinicalFlow | null {
  if (age === null || !Number.isFinite(age)) return null
  if (age < MIN_PROTOCOL_AGE) return 'out_of_scope'
  if (age < FLOW_B_MIN_AGE) return 'A'
  if (age < FLOW_C_MIN_AGE) return 'B'
  return 'C'
}

/** Document paths of one exam of the analysis. */
export function sourcesOf(exam: any): string[] {
  const src = exam?.source
  return Array.isArray(src) ? src.filter((s: unknown) => typeof s === 'string') : typeof src === 'string' ? [src] : []
}

/**
 * Every date read for one exam: the identity check's timestamps of the exam's documents (an empty reading is a date not
 * read, not a conflict) plus the exam's own date fields. Unparseable readings stay as null.
 */
export function examDates(analysis: any, exam: any, ownDates: unknown[]): (string | null)[] {
  const sources = sourcesOf(exam)
  const entries = Array.isArray(analysis?.verificacao_identidade) ? analysis.verificacao_identidade : []
  const dates: (string | null)[] = entries
    .filter((e: any) => sources.includes(e?.source) && String(e?.timestamp_lido ?? '').trim() !== '')
    .map((e: any) => parseDate(e.timestamp_lido, asDateOrder(e.date_order) ?? 'infer'))
  for (const value of ownDates) {
    // exam_at is an ISO datetime: the printed calendar date is kept (no timezone conversion)
    if (String(value ?? '').trim() !== '') dates.push(parseDate(value, 'infer'))
  }
  return dates
}

/** The Pentacam's distinct dates, sorted; [] when none was read or any reading is unparseable (never silently skipped). */
export function pentacamDates(analysis: any): string[] {
  const exam = analysis?.exams?.pentacam_corneal_tomography
  const dates = examDates(analysis, exam, [exam?.eyes?.OD?.exam_at, exam?.eyes?.OS?.exam_at])
  if (dates.length === 0 || dates.includes(null)) return []
  return [...new Set(dates as string[])].sort()
}

function ageAt(birthIso: string, referenceIso: string) {
  const [by, bm, bd] = birthIso.split('-').map(Number)
  const [ry, rm, rd] = referenceIso.split('-').map(Number)
  const age = ry - by - (rm < bm || (rm === bm && rd < bd) ? 1 : 0)
  // ponytail: age 0 has only ever meant "birth date read as the exam date" (refractive-surgery exams are not done on
  // infants), so it is unknown rather than a real age.
  return age >= 1 ? age : null
}

const DASH = /^\s*[-–—]+\s*$/
const CLASSIFIED_TKC = /^\s*(poss|kc\s*[1-4])/i // rule 2.1: Poss., KC1..KC4

export function keratoconusStatus(tkcValues: unknown[]): 'classified' | 'not_classified' | 'unknown' {
  const v = tkcValues.map((x) => (typeof x === 'string' ? x : null))
  if (v.some((x) => x !== null && CLASSIFIED_TKC.test(x))) return 'classified'
  return v.length > 0 && v.every((x) => x !== null && DASH.test(x)) ? 'not_classified' : 'unknown'
}

type TkcStatus = 'classified' | 'not_classified' | 'unknown'

/**
 * Per-eye TKC (rule 2.1) from the saved analysis. The backend stores a printed dash as tkc=null plus an
 * extraction diagnostic {field:'tkc', status:'not_applicable', stage:'recognition'}; any other null
 * (missing / not read) or an unrecognised value is unknown, never a negative finding (protocol section 0, item 52).
 */
export function keratoconusForAnalysis(analysis: unknown): { status: TkcStatus; eyes: Record<'OD' | 'OS', TkcStatus> } {
  const a = analysis as any
  const diagnostics: any[] = Array.isArray(a?.extraction_diagnostics) ? a.extraction_diagnostics : []
  const eyeStatus = (eye: 'OD' | 'OS'): TkcStatus => {
    const value = fieldValue(examEye(a, 'pentacam_corneal_tomography', eye), 'pentacam_corneal_tomography', 'tkc')
    if (typeof value === 'string' && value.trim() !== '') return keratoconusStatus([value])
    const printedDash = diagnostics.some((d) => d?.exam_type === 'pentacam_corneal_tomography' && d?.eye === eye &&
      d?.field === 'tkc' && d?.status === 'not_applicable' && d?.stage === 'recognition')
    return printedDash ? 'not_classified' : 'unknown'
  }
  const eyes = { OD: eyeStatus('OD'), OS: eyeStatus('OS') }
  const all = [eyes.OD, eyes.OS]
  const status: TkcStatus = all.includes('classified') ? 'classified' : all.every((s) => s === 'not_classified') ? 'not_classified' : 'unknown'
  return { status, eyes }
}

export function clinicalFlowForAnalysis(analysis: unknown) {
  const birthIso = birthDateIso((analysis as any)?.patient?.birth_date)
  const dates = birthIso ? pentacamDates(analysis) : []
  const ages = dates.map((d) => ageAt(birthIso!, d))
  const age = ages.length > 0 && ages.every((a) => a !== null && a === ages[0]) ? ages[0] : null
  return { age, flow: selectClinicalFlow(age), referenceDate: age === null ? null : dates[0] }
}

/**
 * Protocol item 35 + 45(g): another device's birth date that differs from the Pentacam's only by a
 * day/month swap (2- and 4-digit years equivalent) is the same patient. The flow stays on the Pentacam
 * reading; when the swapped reading would give another flow, both readings are reported (never blocking).
 */
export function birthDateInversion(analysis: unknown) {
  const a = analysis as any
  const { age, flow, referenceDate } = clinicalFlowForAnalysis(a)
  const birth = birthDateIso(a?.patient?.birth_date)
  if (!birth) return null
  const [by, bm, bd] = birth.split('-').map(Number)
  const sources = sourcesOf(a?.exams?.pentacam_corneal_tomography)
  const entries = Array.isArray(a?.verificacao_identidade) ? a.verificacao_identidade : []
  const inverted = entries.some((e: any) => {
    if (sources.includes(e?.source)) return false
    // only a reading whose order the device declared (or an unambiguous one) can be called an inversion
    const read = dateParts(e?.nascimento_lido, asDateOrder(e?.date_order))
    if (!read) return false
    const sameYear = read.year === by || (read.year < 100 && read.year === by % 100)
    return sameYear && bm !== bd && read.day === bm && read.month === bd
  })
  const swapped = isoDateOrNull(by, bd, bm)
  if (!inverted || !swapped) return null
  const otherAge = referenceDate ? ageAt(swapped, referenceDate) : null
  const otherFlow = selectClinicalFlow(otherAge)
  return { pentacamReading: birth, otherReading: swapped, age, flow, otherAge, otherFlow, changesFlow: flow !== null && otherFlow !== null && otherFlow !== flow }
}

export function flowLabel(flow: ClinicalFlow | null, age: number | null) {
  if (flow === 'A') return `Fluxo A — ${MIN_PROTOCOL_AGE} a ${FLOW_B_MIN_AGE - 1} anos (${age} anos)`
  if (flow === 'B') return `Fluxo B — ${FLOW_B_MIN_AGE} a ${FLOW_C_MIN_AGE - 1} anos (${age} anos)`
  if (flow === 'C') return `Fluxo C — ${FLOW_C_MIN_AGE} anos ou mais (${age} anos)`
  if (flow === 'out_of_scope') return `Fora do escopo do protocolo (menor de ${MIN_PROTOCOL_AGE} anos)`
  return 'não informado'
}
