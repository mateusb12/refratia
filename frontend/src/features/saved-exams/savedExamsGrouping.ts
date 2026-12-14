export interface SavedExam {
  caseId: string
  patientName: string
  filename: string
  exam?: string
  eye?: string
  contentType?: string
  path: string
  signedUrl?: string
  size: number
  lastModified?: string
  referenced: boolean
}

export interface SavedExamGroup {
  key: string
  caseId: string
  patientName: string
  exams: SavedExam[]
  totalCount: number
}

function groupKey(item: SavedExam) {
  return item.caseId || `legacy:${item.path}`
}

export function groupSavedExams(
  filteredExams: SavedExam[],
  allExams: SavedExam[] = filteredExams,
): SavedExamGroup[] {
  const totals = new Map<string, number>()

  for (const item of allExams) {
    const key = groupKey(item)
    totals.set(key, (totals.get(key) ?? 0) + 1)
  }

  const groups = new Map<string, SavedExamGroup>()

  for (const item of filteredExams) {
    const key = groupKey(item)
    const current = groups.get(key)

    if (current) {
      current.exams.push(item)
      continue
    }

    groups.set(key, {
      key,
      caseId: item.caseId,
      patientName: item.patientName || 'Paciente não identificado',
      exams: [item],
      totalCount: totals.get(key) ?? 1,
    })
  }

  return [...groups.values()].sort((left, right) => {
    const byName = left.patientName.localeCompare(right.patientName, 'pt-BR')
    return byName || left.caseId.localeCompare(right.caseId, 'pt-BR')
  })
}
