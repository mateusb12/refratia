// Render regressions for the decision tree (audit F1–F4, F6): the tree must stop where each eye's cascade stops.
import test from 'node:test'
import assert from 'node:assert/strict'
import { mkdirSync } from 'node:fs'
import { fileURLToPath, pathToFileURL } from 'node:url'
import { rolldown } from 'rolldown'

// ponytail: node can't load .tsx, so bundle the component once with rolldown (vite's bundler); react stays external.
const here = fileURLToPath(new URL('.', import.meta.url))
const outDir = here + '../node_modules/.tmp/render-test/'
mkdirSync(outDir, { recursive: true })
const bundle = await rolldown({
  input: here + '../src/features/protocol/ProtocolDecisionFlow.tsx',
  external: (id) => /^(react|react-dom|lucide-react|clsx)(\/|$)/.test(id),
  transform: { jsx: { runtime: 'automatic' } },
  logLevel: 'silent',
})
await bundle.write({ file: outDir + 'flow.mjs', format: 'esm' })
const { default: ProtocolDecisionFlow } = await import(pathToFileURL(outDir + 'flow.mjs').href)
const { createElement } = await import('react')
const { renderToStaticMarkup } = await import('react-dom/server')
const html = (data) => renderToStaticMarkup(createElement(ProtocolDecisionFlow, { data }))
/** the opening tag of the element with this data-testid */
const tag = (h, id) => h.match(new RegExp('<[^>]*data-testid="' + id + '"[^>]*>'))?.[0] ?? null
/** the text inside the element with this data-testid (up to the next testid, enough for these cards) */
const text = (h, id) => { const i = h.indexOf('data-testid="' + id + '"'); return i < 0 ? null : h.slice(i, i + 4000).replace(/<[^>]+>/g, ' ') }

const both = (v) => ({ OD: v, OS: v })
const r = (sphere_d, cylinder_d = 0) => ({ sphere_d, cylinder_d })
const dashDiag = (eye) => ({ exam_type: 'pentacam_corneal_tomography', eye, field: 'tkc', status: 'not_applicable', stage: 'recognition' })
function A({ birth = '1996-01-01', refr = both(r(-3, -0.5)), km = both(43), pachy = both(540), tkc = both(null), dash = ['OD', 'OS'] } = {}) {
  const eye = (e) => ({ topometric_indices_8mm: { tkc: tkc[e] }, anterior_cornea: { km_d: km[e] }, pachymetry: { thinnest_um: pachy[e] },
    cataract_preop: { acd_mm: 3.2 }, belin_ambrosio: { d: 1.0, art_max: 450 } })
  const exams = {
    pentacam_corneal_tomography: { source: ['p-od.pdf', 'p-os.pdf'], eyes: { OD: eye('OD'), OS: eye('OS') } },
    specular_microscopy: { source: ['spec.jpg'], eyes: both({ cell_density_cells_per_mm2: 2600 }) },
  }
  const vi = [{ source: 'p-od.pdf', timestamp_lido: '11/18/2026', date_order: 'MDY' }, { source: 'p-os.pdf', timestamp_lido: '11/18/2026', date_order: 'MDY' },
    { source: 'spec.jpg', timestamp_lido: '2026-11-18 09:46:06' }]
  if (refr) {
    exams.refractometry = { source: ['auto.jpg'], eyes: Object.fromEntries(Object.entries(refr).filter(([, v]) => v)) }
    vi.push({ source: 'auto.jpg', timestamp_lido: '2026-11-18 10:00' })
  }
  return { patient: { birth_date: birth }, exams, verificacao_identidade: vi, extraction_diagnostics: dash.map(dashDiag) }
}
const B = (o = {}) => A({ birth: '1981-01-01', ...o })
function C({ dash = ['OD', 'OS'], astig = { OD: -0.43, OS: -1.2 }, endo = { OD: 2400, OS: 2300 }, withSpec = true } = {}) {
  const exams = {
    pentacam_corneal_tomography: { source: ['p-od.pdf', 'p-os.pdf'], eyes: both({ topometric_indices_8mm: { tkc: null } }) },
    iol_calculation: { source: ['bio.pdf'], eyes: { OD: { measurement_date: '2026-11-18', keratometry: { astigmatism_d: astig.OD } }, OS: { measurement_date: '2026-11-18', keratometry: { astigmatism_d: astig.OS } } } },
  }
  const vi = [
    { source: 'p-od.pdf', timestamp_lido: '11/18/2026', date_order: 'MDY', nascimento_lido: '03/04/1959' },
    { source: 'p-os.pdf', timestamp_lido: '11/18/2026', date_order: 'MDY', nascimento_lido: '03/04/1959' },
  ]
  if (withSpec) {
    exams.specular_microscopy = { source: ['spec.jpg'], eyes: { OD: { cell_density_cells_per_mm2: endo.OD }, OS: { cell_density_cells_per_mm2: endo.OS } } }
    vi.push({ source: 'spec.jpg', timestamp_lido: '2026-11-18 09:46:06' })
  }
  return { patient: { birth_date: '1959-03-04' }, exams, verificacao_identidade: vi, extraction_diagnostics: dash.map(dashDiag) }
}

test('F1: both eyes pending at the endothelium → no toric branch chosen, both eyes not evaluated there', () => {
  const h = html(C({ withSpec: false }))
  for (const eye of ['OD', 'OS']) {
    assert.match(tag(h, 'astigmatism-' + eye), /data-state="not_reached"/)
    assert.match(text(h, 'astigmatism-' + eye), /parou na avaliação endotelial/)
  }
  assert.doesNotMatch(h, /LIO tórica/)
  assert.match(tag(h, 'toric-branch-yes'), /data-chosen="false"/)
  assert.match(tag(h, 'toric-branch-no'), /data-chosen="false"/)
})

test('F1: one eye pending at the endothelium → the other eye keeps its own toric path', () => {
  const h = html(C({ endo: { OD: null, OS: 2300 } }))
  assert.match(tag(h, 'astigmatism-OD'), /data-state="not_reached"/)
  assert.match(text(h, 'astigmatism-OS'), /LIO tórica/)
  assert.match(tag(h, 'toric-branch-yes'), /data-chosen="true"/)
})

test('Flow C normal path unchanged: toric Sim chosen from the OS astigmatism', () => {
  const h = html(C())
  assert.match(text(h, 'astigmatism-OD'), /LIO não tórica/)
  assert.match(text(h, 'astigmatism-OS'), /LIO tórica/)
  assert.match(tag(h, 'toric-branch-yes'), /data-chosen="true"/)
  assert.match(tag(h, 'toric-branch-no'), /data-chosen="false"/)
})

test('F2: Flow B out-of-range Saída 1 is not drawn as success', () => {
  const h = html(B({ refr: both(r(-10)), km: both(46), pachy: both(650) }))
  for (const eye of ['OD', 'OS']) {
    assert.match(tag(h, 'faixa-' + eye), /border-warning/)
    assert.doesNotMatch(tag(h, 'faixa-' + eye), /success/)
  }
})

test('Flow B in-range Saída 1 stays green', () => {
  const h = html(B())
  assert.match(tag(h, 'faixa-OD'), /border-success/)
})

test('F3 + F6: Flow A with TKC unread shows the TKC checkpoint, the unread eye, and no "seguir" wording', () => {
  const h = html(A({ dash: ['OD'] }))
  assert.match(h, /Há ceratocone confirmado\?/)
  const no = text(h, 'tkc-no-branch')
  assert.match(no, /TKC não lido no OE/)
  assert.match(no, /etapas seguintes não foram avaliadas/)
  assert.doesNotMatch(no, /Seguir para/)
  assert.doesNotMatch(h, /data-testid="flowA-tree"/)
})

test('F6: both eyes unread in Flow B and C name both eyes, never "Seguir para"', () => {
  for (const h of [html(B({ dash: [] })), html(C({ dash: [] }))]) {
    const no = text(h, 'tkc-no-branch')
    assert.match(no, /TKC não lido no OD e OE/)
    assert.doesNotMatch(no, /Seguir para/)
  }
})

test('F4: Flow A normal path is drawn as a tree with evaluated and not-reached checkpoints', () => {
  const h = html(A())
  assert.match(text(h, 'tkc-no-branch'), /Seguir para a faixa dióptrica/)
  for (const eye of ['OD', 'OS']) {
    assert.match(tag(h, 'flowA-1-' + eye), /data-state="info"/)
    assert.match(tag(h, 'flowA-4-5-' + eye), /data-state="ok"/)
    assert.match(tag(h, 'flowA-6-' + eye), /data-state="not_reached"/)
    assert.match(text(h, 'flowA-result-' + eye), /LASIK ou PRK/)
  }
})

test('F4: Flow A one eye pending (Km OD) stops only that eye', () => {
  const h = html(A({ km: { OD: null, OS: 43 } }))
  assert.match(tag(h, 'flowA-4-5-OD'), /data-state="pending"/)
  assert.match(tag(h, 'flowA-6-OD'), /data-state="not_reached"/)
  assert.match(text(h, 'flowA-6-OD'), /parou em LASIK e PRK/)
  assert.match(tag(h, 'flowA-4-5-OS'), /data-state="ok"/)
})

test('F4: Flow A both eyes pending (no refraction) stop at Etapa 1', () => {
  const h = html(A({ refr: null }))
  for (const eye of ['OD', 'OS']) {
    assert.match(tag(h, 'flowA-1-' + eye), /data-state="pending"/)
    assert.match(tag(h, 'flowA-4-5-' + eye), /data-state="not_reached"/)
  }
})

test('Rule 2.1 path still replaces the tree in Flow A', () => {
  const h = html(A({ tkc: { OD: 'KC1', OS: null }, dash: ['OS'] }))
  assert.match(h, /data-testid="rule21-path"/)
  assert.doesNotMatch(h, /data-testid="flowA-tree"/)
})
