import type { SavedCase } from '../../shared/cases'

export interface SavedExam {
  caseId: string
  patientName: string
  filename: string
  exam?: string
  eye?: string
  path: string
  signedUrl?: string
  size: number
  referenced: boolean
}

export interface CaseRow {
  key: string
  caseId: string
  patientName: string
  /** False for files whose case has no report in the case list. */
  hasReport: boolean
  exams: SavedExam[]
  totalExams: number
  /** The search matched files and not the patient, so only those files are listed. */
  matchedByFile: boolean
}

const normalize = (text: string) => text.trim().toLocaleLowerCase('pt-BR')

/** One row per case, in case-list order, followed by files that belong to no listed case. */
export function buildCaseRows(cases: SavedCase[], exams: SavedExam[], search: string, examText: (key: string) => string): CaseRow[] {
  const rows = new Map<string, CaseRow>()
  const addRow = (key: string, caseId: string, patientName: string, hasReport: boolean) => {
    const row = { key, caseId, patientName: patientName || 'Paciente não identificado', hasReport, exams: [], totalExams: 0, matchedByFile: false }
    rows.set(key, row)
    return row as CaseRow
  }

  for (const item of cases) addRow(item.caseId, item.caseId, item.patientName, true)
  for (const exam of exams) {
    const key = exam.caseId || `legacy:${exam.path}`
    const row = rows.get(key) ?? addRow(key, exam.caseId, exam.patientName, false)
    row.exams.push(exam)
    row.totalExams += 1
  }

  const query = normalize(search)
  if (!query) return [...rows.values()]
  return [...rows.values()].flatMap((row) => {
    if (normalize(row.patientName).includes(query)) return [row]
    const matches = row.exams.filter((exam) =>
      normalize([exam.filename, exam.exam, exam.eye, exam.exam && examText(exam.exam)].filter(Boolean).join(' ')).includes(query))
    return matches.length ? [{ ...row, exams: matches, matchedByFile: true }] : []
  })
}
