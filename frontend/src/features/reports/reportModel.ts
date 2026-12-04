import { examEye, fieldNumber } from '../../shared/contracts/exam-contracts.ts'
import { classifyFilename, examShortLabel, eyeLabel, normalizeEye, type ExamKey } from '../../shared/contracts/examCatalog.ts'
import type { IntakeAnalysis } from '../../shared/contracts/patient-analysis.ts'
import { asDateOrder, formatDateLong } from '../../shared/date.ts'
import { formatNumber } from '../../shared/format.ts'
import { birthDateInversion, clinicalFlowForAnalysis, flowLabel, sourcesOf } from '../protocol/clinicalFlow.ts'

export type DataKind = 'Dado bruto' | 'Dado ausente'

function hasReportValue(value: unknown) {
  if (typeof value === 'number') return Number.isFinite(value)
  if (typeof value === 'string') return value.trim() !== '' && value.trim().toLocaleLowerCase() !== 'não informado'
  return value !== null && value !== undefined
}
export type Confidence = 'Consistente' | 'Não informado'

function formatRefractionValue(value: unknown) {
  if (typeof value !== 'number' || !Number.isFinite(value)) return 'não informado'
  const formatted = value.toLocaleString('pt-BR', { minimumFractionDigits: 2, maximumFractionDigits: 2 })
  return value > 0 ? `+${formatted}` : formatted
}

/** The exam a document belongs to: the analysis lists each exam's sources; a filename is only the fallback. */
function examLabelOfSource(analysis: IntakeAnalysis, source: string) {
  const listed = Object.entries(analysis.exams ?? {}).find(([, exam]) => sourcesOf(exam).includes(source))?.[0]
  const key = listed ?? classifyFilename(source)?.examType
  return key ? examShortLabel(key) : 'Documento'
}

export function reportHeaderSummary(data: IntakeAnalysis) {
  const raw = data as any
  const verification = Array.isArray(raw.verificacao_identidade) ? raw.verificacao_identidade : []
  const timestamps = verification
    .map((entry: any) => ({ source: String(entry?.source ?? ''), date: formatDateLong(entry?.timestamp_lido, asDateOrder(entry?.date_order)) }))
    .filter((entry: { source: string; date: string }) => entry.date !== 'não informado')
  const { age, flow: clinicalFlow } = clinicalFlowForAnalysis(raw)
  const flow = flowLabel(clinicalFlow, age)
  const formatEyeRefraction = (eye: 'OD' | 'OS') => {
    const value = examEye(raw, 'refractometry', eye)
    if (!value) return `${eye}: não informado`
    const field = (key: string) => fieldNumber(value, 'refractometry', key)
    return `${eye} ${formatRefractionValue(field('sphere'))} ${formatRefractionValue(field('cylinder'))} × ${field('axis') ?? '—'}°`
  }
  const identityGaps = raw.extraction_notes?.fallback_gaps ?? []
  const identity = identityGaps.includes('patient_identity')
    ? 'Revisar identidade'
    : verification.length > 0 ? `Confirmada por ${verification.length} documento(s)` : 'Sem evidência documental'
  const inversion = birthDateInversion(raw)
  const identityLine = inversion && identity !== 'Revisar identidade'
    ? `${identity}. ${inversionText(inversion)}`
    : identity
  const uniqueDates = [...new Set(timestamps.map((entry: { source: string; date: string }) => `${examLabelOfSource(data, entry.source)}: ${entry.date}`))]

  return {
    age: age === null ? 'não informado' : `${age} anos`,
    flow,
    dates: uniqueDates.length > 0
      ? uniqueDates.join('\n')
      : `Análise: ${formatDateLong(raw.generated_on)}`,
    refraction: `${formatEyeRefraction('OD')} · ${formatEyeRefraction('OS')}`,
    identity: identityLine,
  }
}

function inversionText(inversion: NonNullable<ReturnType<typeof birthDateInversion>>) {
  const base = 'Datas de nascimento divergem entre documentos por inversão dia/mês, compatível com diferença de formato entre equipamentos — tratadas como mesmo paciente. Conferir se necessário.'
  if (!inversion.changesFlow) return base
  return `${base} Leitura do Pentacam: ${formatDateLong(inversion.pentacamReading)} → ${flowLabel(inversion.flow, inversion.age)}. Leitura invertida: ${formatDateLong(inversion.otherReading)} → ${flowLabel(inversion.otherFlow, inversion.otherAge)}. Fluxo aplicado pela leitura do Pentacam (item 45g), sem bloqueio.`
}

function fileBaseName(value: unknown, fallback = 'Documento') {
  const path = typeof value === 'string' ? value : ''
  return path.split('/').pop() || fallback
}

export function getReportDocuments(data: IntakeAnalysis): DocumentReview[] {
  return (data.source_files ?? []).map((file) => {
    const signedURL = typeof file.signed_url === 'string' ? file.signed_url : undefined
    const exam = typeof file.exam === 'string' ? file.exam : ''
    return {
      name: exam ? `${examShortLabel(exam)}${file.eye ? ` · ${eyeLabel(String(file.eye))}` : ''}` : 'Documento',
      filename: fileBaseName(file.path),
      detail: `${file.type === 'application/pdf' ? 'PDF' : 'Imagem'} disponível no caso.`,
      url: signedURL,
    }
  })
}

function datum(raw: unknown, row: Omit<ExtractedDatum, 'value' | 'kind' | 'confidence'>): ExtractedDatum {
  const present = hasReportValue(raw)
  return { ...row, value: formatNumber(raw), kind: present ? 'Dado bruto' : 'Dado ausente', confidence: present ? 'Consistente' : 'Não informado' }
}

const P = 'pentacam_corneal_tomography'

/** The document of one eye of an exam: the source whose stored metadata (else standardized filename) names that eye;
 *  a single source (an AO document) serves both eyes; otherwise sources are assumed listed OD then OS. */
function eyeDocument(data: IntakeAnalysis, exam: ExamKey, eye: 'OD' | 'OS', fallback: string) {
  const sources = sourcesOf(data.exams[exam])
  const eyeOf = (source: string) => {
    const file = (data.source_files ?? []).find((f) => fileBaseName(f.path) === fileBaseName(source))
    return normalizeEye(file?.eye) ?? classifyFilename(source)?.eye
  }
  const document = sources.find((source) => eyeOf(source) === eye) ?? (sources.length === 1 ? sources[0] : sources[eye === 'OD' ? 0 : 1])
  return fileBaseName(document, fallback)
}

export function getReportExtractedData(data: IntakeAnalysis): ExtractedDatum[] {
  return (['OD', 'OS'] as const).flatMap((eye) => {
    const pentacam = examEye(data, P, eye)
    const biometry = examEye(data, 'iol_calculation', eye)
    const microscopy = examEye(data, 'specular_microscopy', eye)
    const label = eyeLabel(eye)
    const source = `Pentacam ${label}`
    const document = eyeDocument(data, P, eye, source)

    return [
      datum(fieldNumber(pentacam, P, 'thinnest'), { name: `Paquimetria mínima · ${label}`, unit: 'µm', source, document, screen: 'Pachymetry', field: 'Thinnest' }),
      datum(fieldNumber(pentacam, P, 'kmax'), { name: `Kmax · ${label}`, fullName: 'Ceratometria máxima', unit: 'D', source, document, screen: 'Topometric', field: 'Kmax' }),
      datum(fieldNumber(pentacam, P, 'bad_d'), { name: `BAD-D · ${label}`, fullName: 'Belin/Ambrósio Enhanced Ectasia Display', source, document, screen: 'Belin/Ambrósio', field: 'Final D' }),
      datum(fieldNumber(pentacam, P, 'art_max'), { name: `ARTmax · ${label}`, fullName: 'Ambrósio Relational Thickness máximo', source, document, screen: 'Belin/Ambrósio', field: 'ARTmax' }),
      datum(fieldNumber(microscopy, 'specular_microscopy', 'cell_density'), {
        name: `Celularidade endotelial · ${label}`,
        fullName: 'Densidade celular endotelial',
        unit: 'células/mm²',
        source: `Microscopia especular ${label}`,
        document: eyeDocument(data, 'specular_microscopy', eye, `Microscopia especular ${label}`),
        screen: 'Microscopia especular',
        field: 'Cell Density (CD)',
      }),
      datum(fieldNumber(biometry, 'iol_calculation', 'axial_length'), {
        name: `Comprimento axial · ${label}`,
        unit: 'mm',
        source: `Biometria ${label}`,
        document: eyeDocument(data, 'iol_calculation', eye, `Biometria ${label}`),
        screen: 'Biometria',
        field: 'Axial length',
      }),
    ]
  })
}

export function getReportMetrics(data: IntakeAnalysis, extractedData: ExtractedDatum[]): Metric[] {
  return [
  {
    label: 'Arquivos recebidos',
    value: String((data.source_files ?? []).length),
    detail: 'Todos disponíveis para revisão',
    tone: 'success',
  },
  {
    label: 'Dados em destaque',
    value: String(extractedData.length),
    detail: 'Parâmetros reais de OD e OE',
    tone: 'success',
  },
  {
    label: 'Consolidação',
    value: 'Revisar',
    detail: 'Datas e identidade entre documentos não são conferidas automaticamente nesta tela',
    tone: 'warning',
  },
  ]
}

export interface Metric {
  label: string
  value: string
  detail: string
  tone: 'success' | 'warning'
}

export interface DocumentReview {
  name: string
  filename: string
  detail: string
  url?: string
}

export interface ExtractedDatum {
  name: string
  fullName?: string
  value: string
  unit?: string
  source: string
  kind: DataKind
  confidence: Confidence
  document: string
  screen: string
  field: string
}
