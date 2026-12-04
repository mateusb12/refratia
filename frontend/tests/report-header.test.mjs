import test from 'node:test'
import assert from 'node:assert/strict'
import { birthDateInversion } from '../src/features/protocol/clinicalFlow.ts'
import { getReportDocuments, getReportExtractedData, reportHeaderSummary } from '../src/features/reports/reportModel.ts'

const analysis = (bioBirth) => ({
  generated_on: '2026-04-04',
  patient: { birth_date: '1986-05-03' },
  exams: {
    pentacam_corneal_tomography: { source: ['p_od.pdf'] },
    refractometry: { eyes: { OD: { sphere_d: -2.5, cylinder_d: -0.75, axis_deg: 180 } } },
  },
  verificacao_identidade: [
    { source: 'BIOMETRIA.pdf', nascimento_lido: bioBirth, date_order: 'DMY', timestamp_lido: '2026-04-04 10:00' },
    { source: 'p_od.pdf', nascimento_lido: '05/03/1986', date_order: 'MDY', timestamp_lido: '04/04/2026' },
  ],
})

test('header age and flow come from the analysis, not fixed text', () => {
  const summary = reportHeaderSummary(analysis('03/05/1986'))
  assert.equal(summary.age, '39 anos')
  assert.equal(summary.flow, 'Fluxo A — 18 a 39 anos (39 anos)')
  assert.equal(summary.identity, 'Confirmada por 2 documento(s)')
  assert.equal(summary.refraction, 'OD -2,50 -0,75 × 180° · OS: não informado')
})

test('item 45(g): a day/month birth inversion is noted on the identity line, with both readings when the flow changes', () => {
  const inverted = analysis('05/03/1986')
  const inversion = birthDateInversion(inverted)
  assert.deepEqual([inversion.flow, inversion.otherFlow, inversion.changesFlow], ['A', 'B', true])
  const identity = reportHeaderSummary(inverted).identity
  assert.ok(identity.startsWith('Confirmada por 2 documento(s). '), identity)
  assert.ok(identity.includes('Fluxo B — 40 a 54 anos (40 anos)'), identity)
})

test('documents are named by exam label and eye; no page count the backend never sends', () => {
  const [pdf, image] = getReportDocuments({ source_files: [
    { path: 'case/PENTACAM__OD.pdf', exam: 'pentacam_corneal_tomography', eye: 'OS', type: 'application/pdf' },
    { path: 'case/micro.jpg', exam: 'specular_microscopy', type: 'image/jpeg' },
  ] })
  assert.deepEqual([pdf.name, pdf.filename, pdf.detail], ['Pentacam · OE', 'PENTACAM__OD.pdf', 'PDF disponível no caso.'])
  assert.deepEqual([image.name, image.detail], ['Microscopia especular', 'Imagem disponível no caso.'])
})

test('extracted data names each eye own document; a refraction nested under refraction/ is read', () => {
  const data = {
    source_files: [{ path: 'c/micro_os.pdf', eye: 'OS' }, { path: 'c/micro_od.pdf', eye: 'OD' }],
    exams: {
      specular_microscopy: { source: ['c/micro_os.pdf', 'c/micro_od.pdf'], eyes: { OD: { cell_density_cells_per_mm2: 2500 }, OS: { cell_density_cells_per_mm2: 2400 } } },
      refractometry: { eyes: { OD: { refraction: { sphere_d: -1, cylinder_d: -0.5, axis_deg: 90 } } } },
    },
  }
  const micro = getReportExtractedData(data).filter((d) => d.screen === 'Microscopia especular')
  assert.deepEqual(micro.map((d) => d.document), ['micro_od.pdf', 'micro_os.pdf'])
  assert.match(reportHeaderSummary(data).refraction, /^OD -1,00 -0,50 × 90°/)
})
