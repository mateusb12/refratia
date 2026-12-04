import test from 'node:test'
import assert from 'node:assert/strict'
import { examEye, fieldNumber, fieldValue } from '../src/shared/contracts/exam-contracts.ts'

// Saved analyses carry legacy and current key shapes; every field reads both through one path chain.
const legacyEye = (thinnest, kmax, badD, artMax, coma, z40) => ({
  pachymetry: { point_and_finest_um: thinnest, k_max_anterior_diopters: kmax },
  ectasia_reforcada_belin_ambrosio: { d: badD, indice_de_progressao: { art_max: artMax } },
  anéis_corneanos: { total_corneal_wfa_components_of_zernike: { diam_zone_5_mm: { z31_coma_um: coma } } },
  cataract_pre_op: { total_corneal_z40_6mm_um: z40 },
})

// The keys the extractor writes today (backend field_spec.json app_paths).
const currentEye = (thinnest, kmax, badD, artMax, coma, z40) => ({
  pachymetry: { thinnest_um: thinnest },
  anterior_cornea: { kmax_d: kmax },
  belin_ambrosio: { d: badD, art_max: artMax },
  corneal_rings: { zernike: { '5mm': { z31_coma: coma } } },
  cataract_preop: { total_corneal_z40_6mm_um: z40 },
})

const analysis = {
  exams: {
    pentacam_corneal_tomography: { source: ['od.pdf', 'os.pdf'], eyes: {
      OD: legacyEye(529, 44.2, 0.65, 416, 0.097, 0.287),
      OS: currentEye(526, 45.5, 2.27, 366, 0.299, 0.602),
    } },
    iol_calculation: { source: ['bio.pdf'], eyes: { AO: {
      OD: { biometry: { al_mm: 24.6 }, anterior_cornea: { astig_diopters: -0.28 } },
      OS: { axial_length_mm: 24.74, anterior_cornea: { astig_diopters: -3.17 } },
    } } },
    specular_microscopy: { source: ['micro.jpg'], eyes: { OD: { cell_density_cells_mm2: 2403 }, OS: { cell_density_cells_per_mm2: 2184 } } },
  },
}
const P = 'pentacam_corneal_tomography'

test('legacy and current Pentacam/biometry/microscopy fields read through one path chain', () => {
  assert.deepEqual(['OD', 'OS'].flatMap((eye) => [
    fieldNumber(examEye(analysis, P, eye), P, 'thinnest'),
    fieldNumber(examEye(analysis, P, eye), P, 'bad_d'),
    fieldNumber(examEye(analysis, P, eye), P, 'art_max'),
    fieldNumber(examEye(analysis, 'specular_microscopy', eye), 'specular_microscopy', 'cell_density'),
    fieldNumber(examEye(analysis, 'iol_calculation', eye), 'iol_calculation', 'axial_length'),
  ]), [529, 0.65, 416, 2403, 24.6, 526, 2.27, 366, 2184, 24.74])
})

test('coma and Z40 read from legacy keys; biometry astigmatism has no Pentacam fallback', () => {
  assert.deepEqual(['OD', 'OS'].flatMap((eye) => [
    fieldNumber(examEye(analysis, 'iol_calculation', eye), 'iol_calculation', 'astigmatism'),
    fieldValue(examEye(analysis, P, eye), P, 'coma'),
    fieldNumber(examEye(analysis, P, eye), P, 'z40'),
  ]), [null, 0.097, 0.287, null, 0.299, 0.602])
})

test('a field holding text is skipped by fieldNumber, not by fieldValue', () => {
  const eye = { pachymetry: { thinnest_um: '—', point_and_finest_um: 500 } }
  assert.equal(fieldNumber(eye, P, 'thinnest'), 500)
  assert.equal(fieldValue(eye, P, 'thinnest'), '—')
})
