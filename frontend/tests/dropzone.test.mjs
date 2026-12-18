import test from 'node:test'
import assert from 'node:assert/strict'
import { missingExams, patientNameFromFilename, summarizeDrop } from '../src/features/saved-exams/dropzone.ts'

const file = (name) => new File([''], name)

test('patientNameFromFilename reads the third __ segment of a canonical name', () => {
  assert.equal(patientNameFromFilename('PENTACAM__OD__ROLMEY_ARANTES_SILVA__20260730_115226.pdf'), 'ROLMEY ARANTES SILVA')
  assert.equal(patientNameFromFilename('scan123.pdf'), '')
})

test('summarizeDrop filters unsupported files and classifies the rest', () => {
  const summary = summarizeDrop([
    file('EYESUITE__AO__ROLMEY_ARANTES_SILVA__20260730_1203.pdf'),
    file('MICROSCOPIA_ESPECULAR__AO__ROLMEY_ARANTES_SILVA__20260730_115727.jpeg'),
    file('PENTACAM__OD__ROLMEY_ARANTES_SILVA__20260730_115226.pdf'),
    file('PENTACAM__OS__ROLMEY_ARANTES_SILVA__20260730_115345.pdf'),
    file('RETINA__OD__ROLMEY_ARANTES_SILVA__20260730_120822.jpeg'),
    file('RETINA__OS__ROLMEY_ARANTES_SILVA__20260730_121009.jpeg'),
    file('paciente_compilado.json'),
  ])
  assert.equal(summary.items.length, 6)
  assert.deepEqual(summary.ignored, ['paciente_compilado.json'])
  assert.equal(summary.patientName, 'ROLMEY ARANTES SILVA')
  assert.equal(summary.nameConflict, false)
  const pentacamOd = summary.items.find((item) => item.filename.startsWith('PENTACAM__OD'))
  assert.equal(pentacamOd.eye, 'OD')
  assert.notEqual(pentacamOd.examType, '')
})

test('summarizeDrop pre-fills the most frequent name and flags the conflict', () => {
  const summary = summarizeDrop([
    file('PENTACAM__OD__MARIA_GORETE__20260730_115226.pdf'),
    file('RETINA__OD__MARIA_GORETE__20260730_120822.jpeg'),
    file('PENTACAM__OS__JOAO_X__20260730_115345.pdf'),
  ])
  assert.equal(summary.patientName, 'MARIA GORETE')
  assert.equal(summary.nameConflict, true)
})

test('summarizeDrop without canonical names leaves the name blank', () => {
  const summary = summarizeDrop([file('scan.pdf')])
  assert.equal(summary.patientName, '')
  assert.equal(summary.nameConflict, false)
})

test('summarizeDrop keeps the first of same-named files and reports the others as duplicates', () => {
  const summary = summarizeDrop([file('A.pdf'), file('A.pdf')])
  assert.equal(summary.items.length, 1)
  assert.deepEqual(summary.duplicates, ['A.pdf'])
})

test('missingExams lists the required exams per eye; AO covers both and other exams do not count', () => {
  const missing = missingExams([
    { examType: 'refractometry', eye: 'AO' },
    { examType: 'pentacam_corneal_tomography', eye: 'OD' },
    { examType: 'specular_microscopy', eye: 'AO' },
  ])
  assert.deepEqual(missing, [
    { examType: 'pentacam_corneal_tomography', eye: 'OS' },
    { examType: 'iol_calculation', eye: 'OD' },
    { examType: 'iol_calculation', eye: 'OS' },
  ])
})
