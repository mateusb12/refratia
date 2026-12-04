const MONTHS = ['janeiro', 'fevereiro', 'março', 'abril', 'maio', 'junho', 'julho', 'agosto', 'setembro', 'outubro', 'novembro', 'dezembro']

// Month abbreviations a DMONY device prints (pt and en), as the backend's patient identity parser accepts them.
const MONTH_ABBREVIATIONS: Record<string, number> = {
  JAN: 1, FEV: 2, FEB: 2, MAR: 3, ABR: 4, APR: 4, MAI: 5, MAY: 5, JUN: 6,
  JUL: 7, AGO: 8, AUG: 8, SET: 9, SEP: 9, OUT: 10, OCT: 10, NOV: 11, DEZ: 12, DEC: 12,
}

/**
 * Printed order of a slash date, as the backend declares it per document. 'infer' resolves only what the digits
 * settle (a part above 12 is the day; equal parts are the same either way); without an order only the unambiguous
 * forms (ISO and "16 de agosto de 2000") are read.
 */
export type DateOrder = 'DMY' | 'MDY' | 'DMONY' | 'infer'

export const asDateOrder = (value: unknown): DateOrder | undefined =>
  value === 'DMY' || value === 'MDY' || value === 'DMONY' || value === 'infer' ? value : undefined

interface DateParts { year: number; month: number; day: number }

/** Calendar parts of a date string; the year is as printed (2-digit years stay below 100). */
export function dateParts(value: unknown, order?: DateOrder): DateParts | null {
  const raw = typeof value === 'string' ? value.trim() : ''
  const iso = raw.match(/^(\d{4})-(\d{2})-(\d{2})(?:[\sT]|$)/)
  if (iso) return { year: +iso[1], month: +iso[2], day: +iso[3] }
  const long = raw.match(/^(\d{1,2}) de ([a-zç]+) de (\d{4})$/i)
  if (long) {
    const month = MONTHS.indexOf(long[2].toLowerCase()) + 1
    return month > 0 ? { year: +long[3], month, day: +long[1] } : null
  }
  const slash = raw.match(/^(\d{1,2})[/-](\d{1,2}|[a-z]{3})[/-](\d{2}|\d{4})(?:\s|$)/i)
  if (!slash || !order) return null
  const [a, year] = [+slash[1], +slash[3]]
  if (order === 'DMONY') {
    const month = MONTH_ABBREVIATIONS[slash[2].toUpperCase()] ?? +slash[2]
    return Number.isNaN(month) ? null : { year, month, day: a }
  }
  const b = +slash[2]
  if (Number.isNaN(b)) return null
  if (order === 'DMY') return { year, month: b, day: a }
  if (order === 'MDY') return { year, month: a, day: b }
  if (a > 12 || a === b) return { year, month: b, day: a }
  if (b > 12) return { year, month: a, day: b }
  return null
}

/** ISO calendar date (YYYY-MM-DD), or null when unread, ambiguous or impossible. Never shifts with the timezone. */
export function parseDate(value: unknown, order?: DateOrder): string | null {
  const parts = dateParts(value, order)
  return parts && isoDateOrNull(parts.year, parts.month, parts.day)
}

const DATE_IN_TEXT = /\d{4}-\d{2}-\d{2}|\d{1,2}[/-]\d{1,2}[/-]\d{4}|\d{1,2} de [a-zç]+ de \d{4}/i

// Older analyses stored a date as {normalized}.
const unwrapNormalized = (value: unknown) =>
  typeof value === 'object' && value !== null && 'normalized' in value ? (value as { normalized?: unknown }).normalized : value

// Without a declared order a slash date is read as the digits settle, else day first (pt-BR).
const parseDayFirst = (value: unknown) => parseDate(value, 'infer') ?? parseDate(value, 'DMY')

/**
 * ISO date of a stored patient.birth_date: ISO, "16 de agosto de 2000", {normalized} or a slash date of older
 * analyses ("16/08/2000", read day first unless the digits say otherwise). Every birth-date consumer reads it here.
 */
export const birthDateIso = (value: unknown) => parseDayFirst(unwrapNormalized(value))

/** "16 de agosto de 2000" for display. Without a declared order an ambiguous slash date is shown day-first (pt-BR). */
export function formatDateLong(value: unknown, order?: DateOrder) {
  const raw = unwrapNormalized(value)
  const text = typeof raw === 'string' ? raw.match(DATE_IN_TEXT)?.[0] : undefined
  const iso = order && order !== 'infer' ? parseDate(text, order) : parseDayFirst(text)
  if (!iso) return 'não informado'
  const [year, month, day] = iso.split('-').map(Number)
  return `${day} de ${MONTHS[month - 1]} de ${year}`
}

const isLeapYear = (year: number) => (year % 4 === 0 && year % 100 !== 0) || year % 400 === 0

export const daysInMonth = (year: number, month: number) => [31, isLeapYear(year) ? 29 : 28, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31][month - 1]

export function isoDateOrNull(year: number, month: number, day: number) {
  if (year < 1000 || month < 1 || month > 12 || day < 1 || day > daysInMonth(year, month)) return null
  return `${year}-${String(month).padStart(2, '0')}-${String(day).padStart(2, '0')}`
}
