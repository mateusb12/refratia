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

/** The EyeSuite optical biometry is the one required exam the backend refuses to analyze without. */
export const hasCompleteOpticalBiometry = (items: ClassifiedItem[]) => isExamComplete(items, 'iol_calculation')
