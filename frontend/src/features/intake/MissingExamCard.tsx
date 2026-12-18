import { CircleQuestionMark } from 'lucide-react'
import { examShortLabel, eyeLabel, type ExamKey } from '../../shared/contracts/examCatalog'

export default function MissingExamCard({ examType, eye }: { examType: ExamKey; eye: 'OD' | 'OS' }) {
  return (
    <li className="flex min-h-[200px] min-w-0 list-none flex-col items-center justify-center gap-2 rounded-xl border-2 border-dashed border-border-strong bg-surface-muted/40 p-3 text-center">
      <CircleQuestionMark aria-hidden="true" className="text-text-muted" size={48} strokeWidth={1.5} />
      <strong className="text-sm text-text-primary">{examShortLabel(examType)} · {eyeLabel(eye)}</strong>
      <span className="text-xs font-semibold text-warning">Falta arquivo</span>
      <span className="text-xs text-text-muted">{eye === 'OD' ? 'Olho direito' : 'Olho esquerdo'} · obrigatório na análise</span>
    </li>
  )
}
