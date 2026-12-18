import { CircleCheck } from 'lucide-react'
import { formatCaseSavedTime, type SavedCase } from '../../shared/cases'
import { ListSkeleton, StatusBadge } from '../../shared/ui'

/** Patients already analysed, shown under the pending exams and clearly marked as not pending. */
export default function ProcessedCases({ cases, loading, onOpen }: { cases: SavedCase[]; loading: boolean; onOpen: (caseId: string) => void }) {
  if (!loading && cases.length === 0) return null

  return (
    <section className="mt-5 rounded-xl border border-border bg-surface-muted/40 p-4">
      <div className="flex items-center gap-2">
        <CircleCheck className="text-success" size={18} />
        <h3 className="mb-0 text-base font-bold">Já processados</h3>
      </div>
      <p className="mb-0 mt-1 text-sm text-text-secondary">Estes pacientes não estão pendentes: a análise já foi concluída.</p>
      {loading && <ListSkeleton label="Carregando pacientes processados" />}
      <ul className="mb-0 mt-3 space-y-2 pl-0">
        {cases.map((item) => (
          <li className="list-none" key={item.caseId}>
            <button
              className="flex w-full flex-wrap items-center gap-3 rounded-xl border border-border bg-surface px-4 py-3 text-left hover:border-primary"
              onClick={() => onOpen(item.caseId)}
              type="button"
            >
              <CircleCheck className="text-success" size={16} />
              <strong className="min-w-0 flex-1 truncate text-sm">{item.patientName}</strong>
              <span className="text-xs text-text-secondary">{formatCaseSavedTime(item.caseId) ?? item.caseId}</span>
              <StatusBadge tone="success">Processado</StatusBadge>
              <span className="text-xs font-bold text-primary">Abrir relatório</span>
            </button>
          </li>
        ))}
      </ul>
    </section>
  )
}
