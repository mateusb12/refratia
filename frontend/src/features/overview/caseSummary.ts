import { examEye } from '../../shared/contracts/exam-contracts.ts'
import { examShortLabel, type ExamKey } from '../../shared/contracts/examCatalog.ts'
import type { IntakeAnalysis } from '../../shared/contracts/patient-analysis.ts'
import { flowLabel } from '../protocol/clinicalFlow.ts'
import { CONDUTA, evaluateProtocol, isNonSurgical, type Tone } from '../protocol/protocolDecision.ts'

export type CaseStatus = 'indicated' | 'pending' | 'not_indicated'

export interface CaseSummary {
  age: number | null
  flow: string
  flowTitle: string
  exams: { label: string; eyes: number }[]
  eyes: { label: string; conduta: string; tone: Tone; review: string | null }[]
  status: CaseStatus
}

const SUMMARY_EXAMS: ExamKey[] = ['pentacam_corneal_tomography', 'iol_calculation', 'specular_microscopy', 'refractometry']

/** One eye waiting for data keeps the case pending; otherwise one eye with a surgical option is enough to be indicated. */
export function caseStatus(condutas: (string | null)[]): CaseStatus {
  if (condutas.some((conduta) => conduta === null || conduta === CONDUTA.pending)) return 'pending'
  return condutas.every(isNonSurgical) ? 'not_indicated' : 'indicated'
}

/** The same protocol evaluation the report shows, reduced to one table row. */
export function summarizeCase(analysis: IntakeAnalysis): CaseSummary {
  const decision = evaluateProtocol(analysis)
  const eyes = [decision.eyes.OD, decision.eyes.OS]
  const noConduct = decision.state === 'no_flow' ? 'Sem conduta: idade não calculada' : 'Sem conduta: TKC não lido'
  return {
    age: decision.age,
    flow: decision.flow === null || decision.flow === 'out_of_scope' ? '—' : decision.flow,
    flowTitle: flowLabel(decision.flow, decision.age),
    exams: SUMMARY_EXAMS.map((exam) => ({
      label: examShortLabel(exam),
      eyes: (['OD', 'OS'] as const).filter((eye) => examEye(analysis, exam, eye)).length,
    })),
    eyes: eyes.map((eye, index) => ({ label: index === 0 ? 'OD' : 'OE', conduta: eye.conduta ?? noConduct, tone: eye.tone, review: eye.review })),
    status: caseStatus(eyes.map((eye) => eye.conduta)),
  }
}
