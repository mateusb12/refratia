import { classifyFilename, examShortLabel, normalizeEye, type ExamKey } from './examCatalog.ts'
import type { IntakeAnalysis } from './patient-analysis.ts'
import { formatNumber } from '../format.ts'

export interface ExamFieldContract {
  key: string
  label: string
  paths: string[][]
}

export interface ExamContract {
  key: ExamKey
  label: string
  fields: ExamFieldContract[]
}

// Paths only older analyses stored. Saved production cases are never migrated, so the contracts keep reading them;
// every other path of the protocol exams is a field_spec.json app path (tests/contracts.test.mjs).
export const LEGACY_FIELD_PATHS: Partial<Record<ExamKey, string[]>> = {
  pentacam_corneal_tomography: [
    'keratometry/k1_d', 'general/k1_d', 'keratometry/k2_d', 'general/k2_d', 'keratometry/mean_k_d', 'general/km_d',
    'anterior_cornea/astig_diopters', 'keratometry/astigmatism_d',
    'pachymetry/point_and_finest_um', 'general/thinnest_pachy_um', 'general/pachymetry_thinnest_um', 'display_maps/belin_ambrósio/thinnest_pachy_um',
    'belin_ambrosio/pachy_ponto_fino_um', 'ectasia_reforcada_belin_ambrosio/pachy_ponto_fino_um',
    'ectasia_reforcada_belin_ambrosio/d', 'belin_ambrosio/indice_de_progressao/art_max', 'ectasia_reforcada_belin_ambrosio/art_max',
    'ectasia_reforcada_belin_ambrosio/indice_de_progressao/art_max',
    ...['isv', 'iva', 'iha', 'ihd', 'ki', 'cki', 'tkc'].map((index) => `indices_zona_8mm/${index}`),
    'display_maps/corneal_rings/zernike_total_corneal_wfa_5mm/z31_coma_um', 'anéis_corneanos/total_corneal_wfa_components_of_zernike/diam_zone_5_mm/z31_coma_um',
    'pachymetry/k_max_anterior_diopters', 'general/k_max_anterior_diopters',
    'cataract_pre_op/acd_mm', 'cataract_preop/acd_internal_external_mm', 'cataract_pre_op/total_corneal_z40_6mm_um',
  ],
  iol_calculation: ['biometry/al_mm'],
  specular_microscopy: ['endothelium/cell_density_cells_per_mm2'],
}

// Every path a field has been stored under (current and legacy analyses); the first present value wins.
const pentacamFields: ExamFieldContract[] = [
  { key: 'k1', label: 'K1', paths: [['anterior_cornea', 'k1_d'], ['keratometry', 'k1_d'], ['general', 'k1_d']] },
  { key: 'k2', label: 'K2', paths: [['anterior_cornea', 'k2_d'], ['keratometry', 'k2_d'], ['general', 'k2_d']] },
  { key: 'km', label: 'Km', paths: [['anterior_cornea', 'km_d'], ['keratometry', 'mean_k_d'], ['general', 'km_d']] },
  { key: 'kmax', label: 'Kmax', paths: [['anterior_cornea', 'kmax_d'], ['belin_ambrosio', 'kmax_d'], ['pachymetry', 'k_max_anterior_diopters'], ['general', 'k_max_anterior_diopters']] },
  { key: 'astigmatism', label: 'Astigmatismo corneano anterior', paths: [['anterior_cornea', 'astigmatism_d'], ['anterior_cornea', 'astig_diopters'], ['keratometry', 'astigmatism_d']] },
  {
    key: 'thinnest',
    label: 'Paquimetria — ponto mais fino',
    paths: [
      ['pachymetry', 'thinnest_um'], ['pachymetry', 'point_and_finest_um'], ['general', 'thinnest_pachy_um'], ['general', 'pachymetry_thinnest_um'],
      ['display_maps', 'belin_ambrósio', 'thinnest_pachy_um'], ['belin_ambrosio', 'pachy_ponto_fino_um'], ['ectasia_reforcada_belin_ambrosio', 'pachy_ponto_fino_um'],
    ],
  },
  { key: 'bad_d', label: 'BAD-D', paths: [['belin_ambrosio', 'd'], ['ectasia_reforcada_belin_ambrosio', 'd']] },
  {
    key: 'art_max',
    label: 'ARTmax',
    paths: [['belin_ambrosio', 'art_max'], ['belin_ambrosio', 'indice_de_progressao', 'art_max'], ['ectasia_reforcada_belin_ambrosio', 'art_max'], ['ectasia_reforcada_belin_ambrosio', 'indice_de_progressao', 'art_max']],
  },
  ...(['isv', 'iva', 'iha', 'ihd', 'ki', 'cki', 'tkc'] as const).map((index) => ({
    key: index,
    label: index.toUpperCase(),
    paths: [['topometric_indices_8mm', index], ['indices_zona_8mm', index]],
  })),
  {
    key: 'coma',
    label: 'Coma Z31 — zona 5 mm',
    paths: [['corneal_rings', 'zernike', '5mm', 'z31_coma'], ['display_maps', 'corneal_rings', 'zernike_total_corneal_wfa_5mm', 'z31_coma_um'], ['anéis_corneanos', 'total_corneal_wfa_components_of_zernike', 'diam_zone_5_mm', 'z31_coma_um']],
  },
  ...(['anterior', 'posterior', 'cornea'] as const).flatMap((column) => (['0', '90'] as const).map((degrees) => ({
    key: `coma${degrees}_4mm_${column}`,
    label: `Coma ${degrees}° — 4 mm, WFA ${{ anterior: 'Anterior', posterior: 'Posterior', cornea: 'Córnea' }[column]}`,
    paths: [['aberrometry_cornea_4mm', `wfa_${column}`, `coma${degrees}_um`]],
  }))),
  // §2: ACD always from the Pentacam (Cataract Pre-OP, Int.), never the biometer.
  { key: 'acd', label: 'ACD — Cataract Pre-OP', paths: [['cataract_preop', 'acd_mm'], ['cataract_pre_op', 'acd_mm'], ['anterior_segment', 'internal_anterior_chamber_depth_mm'], ['cataract_preop', 'acd_internal_external_mm']] },
  { key: 'z40', label: 'Z40 — zona 6 mm', paths: [['cataract_preop', 'total_corneal_z40_6mm_um'], ['cataract_pre_op', 'total_corneal_z40_6mm_um']] },
]

// Campos mínimos de auditoria derivados da tabela “Dados de entrada necessários”
// do Protocolo_RefratIA_FINAL.pdf. A extração pode conter outros campos além destes.
const contractFields: Partial<Record<ExamKey, ExamFieldContract[]>> = {
  pentacam_corneal_tomography: pentacamFields,
  refractometry: [
    { key: 'sphere', label: 'Esfera', paths: [['sphere_d'], ['refraction', 'sphere_d']] },
    { key: 'cylinder', label: 'Cilindro', paths: [['cylinder_d'], ['refraction', 'cylinder_d']] },
    { key: 'axis', label: 'Eixo', paths: [['axis_deg'], ['refraction', 'axis_deg']] },
  ],
  iol_calculation: [
    { key: 'axial_length', label: 'Comprimento axial', paths: [['axial_length_mm'], ['biometry', 'al_mm']] },
    { key: 'k1', label: 'K1', paths: [['keratometry', 'k1_d']] },
    { key: 'k2', label: 'K2', paths: [['keratometry', 'k2_d']] },
    { key: 'km', label: 'Km', paths: [['keratometry', 'mean_k_d']] },
    // The protocol forbids the Pentacam as a fallback for the biometry astigmatism (Flow C).
    { key: 'astigmatism', label: 'Astigmatismo da biometria', paths: [['keratometry', 'astigmatism_d']] },
    { key: 'astigmatism_axis', label: 'Eixo do astigmatismo', paths: [['keratometry', 'astigmatism_axis_deg']] },
    { key: 'acd', label: 'ACD', paths: [['anterior_chamber_depth_mm'], ['aqueous_depth_mm']] },
    { key: 'lens_thickness', label: 'Espessura do cristalino', paths: [['lens_thickness_mm']] },
    { key: 'white_to_white', label: 'White-to-white', paths: [['white_to_white_mm']] },
    { key: 'target_refraction', label: 'Refração alvo', paths: [['target_refraction_d']] },
  ],
  specular_microscopy: [
    { key: 'cell_density', label: 'Contagem endotelial', paths: [['cell_density_cells_per_mm2'], ['cell_density_cells_mm2'], ['endothelium', 'cell_density_cells_per_mm2']] },
  ],
  fundus_retinography: [
    { key: 'id', label: 'Nome/ID do paciente', paths: [['patient_id'], ['id'], ['identification', 'id'], ['identification', 'name']] },
    { key: 'eye', label: 'Lateralidade', paths: [['eye']] },
    { key: 'mode', label: 'Modo do exame', paths: [['mode'], ['device_or_mode']] },
    { key: 'timestamp', label: 'Data/hora do exame', paths: [['exam_datetime'], ['timestamp'], ['performed_at'], ['time'], ['metadata', 'time']] },
  ],
  oct_retina: [
    { key: 'patient', label: 'Identificação do paciente', paths: [['patient'], ['patient_name'], ['identification', 'name'], ['id']] },
    { key: 'findings', label: 'Achados / observações', paths: [['findings'], ['observations'], ['observacoes'], ['content', 'findings']] },
    { key: 'timestamp', label: 'Data/hora do exame', paths: [['timestamp'], ['exam_datetime'], ['performed_at']] },
  ],
}

export const examContracts: ExamContract[] = Object.entries(contractFields)
  .map(([key, fields]) => ({ key: key as ExamKey, label: examShortLabel(key), fields: fields! }))

export const examContract = (key: unknown) => examContracts.find((contract) => contract.key === key)

const hasValue = (value: unknown) => value !== null && value !== undefined && value !== ''

const finiteNumber = (value: unknown) => (typeof value === 'number' && Number.isFinite(value) ? value : null)

function valueAtPath(value: unknown, path: string[]) {
  let current = value
  for (const key of path) {
    if (!current || typeof current !== 'object' || !(key in current)) return undefined
    current = (current as Record<string, unknown>)[key]
  }
  return current
}

function fieldPaths(exam: ExamKey, field: string) {
  const paths = contractFields[exam]?.find((item) => item.key === field)?.paths
  if (!paths) throw new Error(`campo desconhecido: ${exam}.${field}`)
  return paths
}

/** First non-empty value of an exam field in one eye's data. */
export function fieldValue(data: unknown, exam: ExamKey, field: string): unknown {
  return fieldPaths(exam, field).map((path) => valueAtPath(data, path)).find(hasValue)
}

/** First finite number along the paths; paths holding text are skipped. */
export function numberAt(data: unknown, paths: string[][]): number | null {
  for (const path of paths) {
    const value = finiteNumber(valueAtPath(data, path))
    if (value !== null) return value
  }
  return null
}

export const fieldNumber = (data: unknown, exam: ExamKey, field: string) => numberAt(data, fieldPaths(exam, field))

/** One eye's data of an exam; binocular documents may nest both eyes under AO. */
export function examEye(analysis: unknown, exam: ExamKey, eye: 'OD' | 'OS'): Record<string, unknown> | null {
  const eyes = (analysis as { exams?: Record<string, { eyes?: Record<string, any> } | undefined> } | null)?.exams?.[exam]?.eyes
  return eyes?.[eye] ?? eyes?.AO?.[eye] ?? null
}

export function assessExamContract(analysis: IntakeAnalysis, source: Record<string, unknown>) {
  // A card is one file: its exam and eye come from the stored metadata, else from the standardized filename.
  // This only routes the file to the already extracted payload; the filename is never OCR evidence.
  const filename = String(source.path ?? source.filename ?? '')
  const fromFilename = classifyFilename(filename)
  const contract = examContract(source.exam) ?? examContract(fromFilename?.examType)
  if (!contract) return null
  const exam = analysis.exams[contract.key]
  const examEyes = exam?.eyes as Record<string, Record<string, unknown> | undefined> | undefined
  const requestedEye = fromFilename?.eye ?? normalizeEye(source.eye) ?? undefined
  // Stored eye keys are matched loosely: historical payloads carry whitespace/case variations.
  const eyeKey = requestedEye && examEyes ? Object.keys(examEyes).find((key) => key.trim().toUpperCase() === requestedEye) : undefined
  const eye = eyeKey ?? requestedEye
  const eyePayload = eyeKey ? examEyes?.[eyeKey] : undefined
  const payload = eyePayload ? { ...exam, ...eyePayload } : exam

  // An AO document holds OD and OS with different values: each eye is assessed on its own (a shallow merge
  // would let the last eye silently overwrite the first) and both values are shown.
  const values: Record<string, unknown> = Object.fromEntries(contract.fields.map((field) => {
    if (eye === 'AO' && examEyes) {
      const valuesByEye = ['OD', 'OS']
        .map((eyeName) => {
          if (!examEyes[eyeName]) return undefined
          const value = fieldValue({ ...exam, ...examEyes[eyeName] }, contract.key, field.key)
          if (!hasValue(value)) return undefined
          const formatted = typeof value === 'number' ? formatNumber(value, { maximumFractionDigits: 4 }) : String(value)
          return `${eyeName} ${formatted}`
        })
        .filter((value): value is string => Boolean(value))
      if (valuesByEye.length > 0) return [field.key, valuesByEye.join(' · ')]
    }
    return [field.key, fieldValue(payload, contract.key, field.key)]
  }))
  if (contract.key === 'refractometry' && Number(values.cylinder) === 0 && !hasValue(values.axis)) {
    values.axis = 'não aplicável — cilindro 0,00 D'
  }
  const extracted = contract.fields.filter((field) => hasValue(values[field.key]))
  return {
    contract,
    eye,
    extracted,
    values,
    missing: contract.fields.filter((field) => !extracted.includes(field)),
  }
}
