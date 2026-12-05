import type { ExamKey, Eye } from '../../shared/contracts/examCatalog'

// The intake protocol: these exams are required per eye (one AO file or one OD and one OS); the optional ones accompany the case.
export const REQUIRED_EXAMS: ExamKey[] = ['pentacam_corneal_tomography', 'iol_calculation', 'specular_microscopy']
export const OPTIONAL_EXAMS: ExamKey[] = ['fundus_retinography']

type ClassifiedItem = { examType: string; eye: Eye | '' } | null

export const examEyes = (items: ClassifiedItem[], exam: ExamKey) =>
  new Set(items.filter((item) => item?.examType === exam).map((item) => item!.eye))

export function isExamComplete(items: ClassifiedItem[], exam: ExamKey) {
  const eyes = examEyes(items, exam)
  return eyes.has('AO') || (eyes.has('OD') && eyes.has('OS'))
}

/** An exam the OTHER files already cover for both eyes: the file at sha256 can't be that exam too. */
export const completeElsewhere = (classifications: Record<string, { examType: string; eye: Eye | '' }>, sha256: string, exam: string) =>
  isExamComplete(Object.entries(classifications).filter(([key]) => key !== sha256).map(([, item]) => item), exam as ExamKey)

/** The EyeSuite optical biometry is the one required exam the backend refuses to analyze without. */
export const hasCompleteOpticalBiometry = (items: ClassifiedItem[]) => isExamComplete(items, 'iol_calculation')
