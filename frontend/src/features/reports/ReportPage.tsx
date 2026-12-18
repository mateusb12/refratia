import { useEffect, useState } from 'react'
import { request, writeAuthHeaders } from '../../shared/api'
import { loadCaseAnalysis } from '../../shared/cases'
import type { IntakeAnalysis } from '../../shared/contracts/patient-analysis'
import { ListSkeleton } from '../../shared/ui'
import ReportErrorBoundary from './ReportErrorBoundary'
import ReportView from './ReportView'

const deleteSavedCase = (caseId: string) =>
  request(`/api/cases/${encodeURIComponent(caseId)}`, { method: 'DELETE', headers: writeAuthHeaders() }, 'Não foi possível excluir o caso')

export default function ReportPage({
  reportId,
  onBack,
  onDeleted,
}: {
  reportId: string
  onBack: () => void
  onDeleted: (caseId: string) => void
}) {
  const [saved, setSaved] = useState<{ caseId: string; data: IntakeAnalysis } | null>(null)
  const [error, setError] = useState('')
  const [deleting, setDeleting] = useState(false)

  useEffect(() => {
    setError('')
    setSaved(null)
    let current = true
    loadCaseAnalysis(reportId)
      .then((data) => current && setSaved({ caseId: reportId, data }))
      .catch((loadError) => current && setError(loadError instanceof Error ? loadError.message : 'Não foi possível carregar o caso.'))
    return () => {
      current = false
    }
  }, [reportId])
  const loading = !saved && !error

  async function remove(caseId: string, patientName: string) {
    if (!window.confirm(`Excluir permanentemente o caso de ${patientName || 'este paciente'}?`)) return
    setDeleting(true)
    setError('')
    try {
      await deleteSavedCase(caseId)
      onDeleted(caseId)
    } catch (deleteError) {
      setError(deleteError instanceof Error ? deleteError.message : 'Não foi possível excluir o caso.')
    } finally {
      setDeleting(false)
    }
  }

  const errorBanner = error && <p className="mb-0 mt-3 rounded-lg border border-danger bg-danger-soft p-3 text-sm font-semibold text-danger">{error}</p>

  if (saved && saved.caseId === reportId) {
    return (
      <ReportErrorBoundary key={reportId} onBack={onBack}>
        {errorBanner}
        <ReportView
          data={saved.data}
          deleting={deleting}
          onBack={onBack}
          onDelete={() => void remove(saved.caseId, saved.data.patient?.full_name ?? '')}
        />
      </ReportErrorBoundary>
    )
  }

  return (
    <section className="mt-5 rounded-2xl border border-border bg-surface p-6 shadow-sm">
      <button className="border-0 bg-transparent p-0 text-sm font-bold text-primary hover:underline" onClick={onBack} type="button">Voltar à visão geral</button>
      {loading && <ListSkeleton label="Carregando relatório" />}
      {errorBanner}
    </section>
  )
}
