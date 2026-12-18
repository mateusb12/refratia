import { useEffect, useState } from 'react'
import { API_URL, request } from './api'
import type { IntakeAnalysis } from './contracts/patient-analysis'

export interface SavedCase {
  caseId: string
  patientName: string
  analysisKey?: string
}

export async function loadCaseAnalysis(caseId: string) {
  const result = await request<{ analysis?: IntakeAnalysis } | null>(`/api/cases/${encodeURIComponent(caseId)}`, undefined, 'Não foi possível carregar a análise deste caso')
  if (!result?.analysis) throw new Error('Não foi possível carregar a análise deste caso.')
  return result.analysis
}

const MONTHS = ['jan', 'fev', 'mar', 'abr', 'mai', 'jun', 'jul', 'ago', 'set', 'out', 'nov', 'dez']

// Case ids carry a UTC timestamp; the clinic works in UTC-3.
export function formatCaseSavedTime(caseId: string) {
  const match = caseId.match(/^case-(\d{4})(\d{2})(\d{2})T(\d{2})(\d{2})\d{2}Z-/)
  if (!match) return null
  const [year, month, day, hour, minute] = match.slice(1).map(Number)
  // Date.UTC also moves the day back when UTC-3 falls on the previous one.
  const local = new Date(Date.UTC(year, month - 1, day, hour - 3, minute))
  const pad = (value: number) => String(value).padStart(2, '0')
  const currentYear = new Date(Date.now() - 3 * 60 * 60 * 1000).getUTCFullYear()
  const yearSuffix = local.getUTCFullYear() === currentYear ? '' : `/${local.getUTCFullYear()}`
  return `${pad(local.getUTCDate())}/${MONTHS[local.getUTCMonth()]}${yearSuffix} às ${pad(local.getUTCHours())}h${pad(local.getUTCMinutes())}`
}

export function useCaseList() {
  const [cases, setCases] = useState<SavedCase[]>([])
  const [loading, setLoading] = useState(Boolean(API_URL))
  const [error, setError] = useState('')

  useEffect(() => {
    if (!API_URL) return
    request<{ cases?: SavedCase[] } | null>('/api/cases', undefined, 'Não foi possível carregar a lista de casos')
      .then((result) => {
        if (result && Array.isArray(result.cases)) setCases(result.cases)
      })
      .catch((loadError: unknown) => setError(loadError instanceof Error ? loadError.message : 'Não foi possível carregar a lista de casos.'))
      .finally(() => setLoading(false))
  }, [])

  return {
    cases,
    loading,
    error,
    add: (newCase: SavedCase) => setCases((current) => [newCase, ...current.filter((item) => item.caseId !== newCase.caseId)]),
    remove: (caseId: string) => setCases((current) => current.filter((item) => item.caseId !== caseId)),
  }
}
