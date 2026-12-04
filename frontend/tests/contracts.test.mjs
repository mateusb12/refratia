import test from 'node:test'
import assert from 'node:assert/strict'
import fieldSpec from '../../backend/src/features/fileIdentification/extractionfields/field_spec.json' with { type: 'json' }
import examTypesJson from '../src/shared/contracts/exam-types.json' with { type: 'json' }
import streamContract from '../src/shared/contracts/stream-contract.json' with { type: 'json' }
import filenameVectors from './filename-vectors.json' with { type: 'json' }
import uploadContract from '../src/shared/contracts/upload-contract.json' with { type: 'json' }
import { MAX_UPLOAD_MB, UPLOAD_ACCEPT } from '../src/shared/upload.ts'
import { EXAM_KEYS, classifyFilename } from '../src/shared/contracts/examCatalog.ts'
import { LEGACY_FIELD_PATHS, examContracts } from '../src/shared/contracts/exam-contracts.ts'
import { CHECKPOINT_BATCH_LIMIT, CHECKPOINT_STATUSES, FILE_RESULT_STATUSES, STREAM_EVENT, TASK_STATUSES } from '../src/shared/contracts/stream.ts'

test('literal exam keys match exam-types.json', () => {
  assert.deepEqual([...EXAM_KEYS], examTypesJson.map((exam) => exam.key))
})

test('stream constants match stream-contract.json', () => {
  assert.deepEqual(
    { eventTypes: STREAM_EVENT, taskStatuses: TASK_STATUSES, fileResultStatuses: FILE_RESULT_STATUSES, checkpointStatuses: CHECKPOINT_STATUSES, checkpointBatchLimit: CHECKPOINT_BATCH_LIMIT },
    streamContract,
  )
})

test('upload limits come from upload-contract.json', () => {
  assert.equal(MAX_UPLOAD_MB * (1 << 20), uploadContract.maxUploadBytes)
  assert.ok(Number.isInteger(MAX_UPLOAD_MB), 'the UI shows whole megabytes')
  assert.deepEqual(UPLOAD_ACCEPT.split(','), Object.keys(uploadContract.uploadContentTypes).map((extension) => `.${extension}`))
})

test('classifyFilename reads the shared filename vectors like the backend', () => {
  for (const [name, expected] of Object.entries(filenameVectors)) {
    assert.deepEqual(classifyFilename(name), expected, name)
  }
})

// Per eye app paths of field_spec.json, below eyes/<EYE>.
const specPaths = (exam, roles) => Object.values(fieldSpec.fields[exam] ?? {})
  .filter((field) => !roles || roles.includes(field.protocol_role))
  .flatMap((field) => field.app_paths.filter((path) => path[2] === 'eyes').map((path) => path.slice(4).join('/')))

// Exams the protocol decides on: they have decisive spec fields (retinography/OCT contracts are audit metadata).
const protocolContracts = examContracts.filter((contract) => specPaths(contract.key, ['decisive']).length > 0)

test('every decisive field_spec path is read by the exam contract', () => {
  for (const contract of protocolContracts) {
    const read = new Set(contract.fields.flatMap((field) => field.paths.map((path) => path.join('/'))))
    for (const path of specPaths(contract.key, ['decisive'])) assert.ok(read.has(path), `${contract.key}: ${path}`)
  }
})

test('every contract path is a field_spec path or a listed legacy path', () => {
  for (const contract of protocolContracts) {
    const known = new Set([...specPaths(contract.key), ...(LEGACY_FIELD_PATHS[contract.key] ?? [])])
    const read = contract.fields.flatMap((field) => field.paths.map((path) => path.join('/')))
    for (const path of read) assert.ok(known.has(path), `${contract.key}: ${path}`)
    for (const path of LEGACY_FIELD_PATHS[contract.key] ?? []) assert.ok(read.includes(path), `stale legacy path ${contract.key}: ${path}`)
  }
})
