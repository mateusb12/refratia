import { useEffect, useRef, useState } from 'react'
import { commonPatientName, isSupportedFile, missingExams } from './examBatch'
import { completeElsewhere } from './examProtocol'
import { deleteBatch, downloadBatchFile, storeBatch, type SavedBatch, type StoredBatch } from './savedBatches'
import { API_URL, ApiError, isNdjson, readJson, readNdjson, request } from '../../shared/api'
import type { SavedCase } from '../../shared/cases'
import { classifyFilename } from '../../shared/contracts/examCatalog'
import type {
  ClaudeEngineStatus,
  ClaudeIdentityResponse,
  FileCheckpoint,
  IdentityReviewCandidate,
  IntakeClassification,
  IntakeInspection,
} from '../../shared/contracts/intake'
import { isIntakePreview, type ClaudeAnonymizationPreview, type IntakeAnalysis, type IntakePreview } from '../../shared/contracts/patient-analysis'
import { STREAM_EVENT, type StreamEvent } from '../../shared/contracts/stream'
import { clampPercent } from '../../shared/format'
import { calculateFileSHA256, inspectIntakeFileCheckpoints, type IntakeFile } from './intakeCheckpoint'
import { createInitialIntakeFileProgress, type IntakeFileProgressState, updateIntakeFileProgress } from './intakeProgress'

const ACTIVE_RUN_KEY = 'refratia.activeIntakeRun'

// Exams whose printed patient name the local OCR reads, in order of preference.
const NAMED_EXAMS = ['iol_calculation', 'pentacam_corneal_tomography']

export type ExtractionEngine = 'ocr' | 'claude'

// 'anonymize' exists only for the Claude engine; the order is shared, so steps compare the same way for both.
const STEP_ORDER = ['upload', 'documents', 'classify', 'anonymize', 'analyze', 'review'] as const
export type IntakeStep = (typeof STEP_ORDER)[number]

export const isStepAfter = (step: IntakeStep, other: IntakeStep) => STEP_ORDER.indexOf(step) > STEP_ORDER.indexOf(other)

export const intakeSteps = (engine: ExtractionEngine): IntakeStep[] =>
  engine === 'claude' ? [...STEP_ORDER] : STEP_ORDER.filter((step) => step !== 'anonymize')

type IdentityDecision = { action: 'existing'; caseId: string } | { action: 'new' }

const isComplete = (item: IntakeClassification) => Boolean(item.examType && item.eye)

const localInspection = ({ file, sha256 }: IntakeFile): IntakeInspection =>
  ({ filename: file.name, sha256, contentType: file.type, size: file.size, candidates: [] })

// Recognized by the server (content, then canonical filename) > free-form filename > first candidate with a positive
// score. The server reads only canonical names, so the free-form filename stays a signal of its own.
// taken: exams the other files already cover for both eyes, skipped among the content candidates.
function suggestedClassification(item: IntakeInspection, taken: (exam: string) => boolean = () => false): IntakeClassification {
  const fromName = classifyFilename(item.filename)
  const suggestion = item.candidates.find((candidate) => candidate.score > 0 && !taken(candidate.examType))
  return {
    sha256: item.sha256,
    examType: item.recognizedExamType || fromName?.examType || suggestion?.examType || '',
    eye: item.recognizedEye || fromName?.eye || '',
  }
}

export function useIntakeWorkflow(onCaseConfirmed: (newCase: SavedCase) => void) {
  const [step, setStep] = useState<IntakeStep>('upload')
  const [reachedStep, setReachedStep] = useState<IntakeStep>('upload')
  const [files, setFiles] = useState<IntakeFile[]>([])
  const previewUrls = useRef<string[]>([])
  const [reviewPreviews, setReviewPreviews] = useState<Record<string, string>>({})
  const [serverInspections, setServerInspections] = useState<Record<string, IntakeInspection>>({})
  const [inspectionLoading, setInspectionLoading] = useState(false)
  const [inspectedCount, setInspectedCount] = useState(0)
  const [inspectionError, setInspectionError] = useState('')
  // Only what the operator chose; everything else follows the inspection suggestion.
  const [chosenClassifications, setChosenClassifications] = useState<Record<string, IntakeClassification>>({})
  const [preview, setPreview] = useState<IntakePreview | null>(null)
  const [busy, setBusy] = useState(false)
  const [identityReview, setIdentityReview] = useState<IdentityReviewCandidate[] | null>(null)
  const abortController = useRef<AbortController | null>(null)
  const runId = useRef<number | null>(null)
  const reconnectStarted = useRef(false)
  const [progress, setProgress] = useState({ percent: 0, stage: '', message: '', filename: '' })
  const [liveAnalysis, setLiveAnalysis] = useState<IntakeAnalysis | null>(null)
  const [completedFiles, setCompletedFiles] = useState<string[]>([])
  const [fileProgress, setFileProgress] = useState<Record<string, IntakeFileProgressState>>({})
  const [checkpointStates, setCheckpointStates] = useState<Record<string, FileCheckpoint>>({})
  const [checkpointBusy, setCheckpointBusy] = useState(false)
  const [checkpointError, setCheckpointError] = useState('')
  const [processFiles, setProcessFiles] = useState<Record<string, boolean>>({})
  const [forceReprocess, setForceReprocess] = useState(false)
  const checkpointRequestId = useRef(0)
  const [elapsed, setElapsed] = useState(0)
  const [message, setMessage] = useState('')
  const [engine, setEngine] = useState<ExtractionEngine>('ocr')
  const [claudeStatus, setClaudeStatus] = useState<ClaudeEngineStatus | null>(null)
  const [anonymizationPreview, setAnonymizationPreview] = useState<ClaudeAnonymizationPreview | null>(null)
  // Identity pre-filled by the backend's local OCR of the original EyeSuite (locked until the operator unlocks it). Never sent to Claude.
  const [identity, setIdentityState] = useState({ fullName: '', birthDate: '' })
  const [identityLocked, setIdentityLocked] = useState(false)
  const [identityStatus, setIdentityStatus] = useState<'idle' | 'reading' | 'read' | 'failed'>('idle')
  const [identityError, setIdentityError] = useState('')
  // The exams are saved (a batch in storage) before any analysis; savedKey is the content last saved.
  const storedBatch = useRef<StoredBatch>({ id: '', paths: {} })
  const [savedKey, setSavedKey] = useState('')
  const [saving, setSaving] = useState('')
  const [patientName, setPatientName] = useState('')
  const [readingName, setReadingName] = useState(false)
  const [nameError, setNameError] = useState('')
  const identityTyped = identity.fullName.trim() !== '' || identity.birthDate !== ''
  const identityComplete = !identityTyped || (identity.fullName.trim() !== '' && /^\d{4}-\d{2}-\d{2}$/.test(identity.birthDate))

  const inspections = Object.fromEntries(files.map((file) => [file.sha256, serverInspections[file.sha256] ?? localInspection(file)]))
  // Two passes: the operator's choice, the server's recognition and the filename are firm; a content guess then skips exams the firm ones already complete.
  const firm = Object.fromEntries(files.map(({ sha256 }) => [sha256, chosenClassifications[sha256] ?? suggestedClassification(inspections[sha256], () => true)]))
  const classifications = Object.fromEntries(files.map(({ sha256 }) => [sha256, firm[sha256].examType
    ? firm[sha256]
    : suggestedClassification(inspections[sha256], (exam) => completeElsewhere(firm, sha256, exam))]))
  const completeClassifications = Object.values(classifications).filter(isComplete)
  const classificationComplete = files.length > 0 && completeClassifications.length === files.length
  const missing = missingExams(completeClassifications)
  const batchKey = JSON.stringify([patientName.trim(), files.map(({ sha256 }) => classifications[sha256])])
  const examsSaved = files.length > 0 && savedKey === batchKey
  const nameKey = NAMED_EXAMS.flatMap((exam) => files.filter(({ sha256 }) => classifications[sha256].examType === exam).map(({ sha256 }) => `${sha256}:${exam}`)).join(',')
  // String key: the server re-sends identical classifications after inspecting the PDFs; that must not restart the OCR or the checkpoint lookup.
  const classificationsKey = JSON.stringify(completeClassifications)
  // The identity read only needs the EyeSuite files; waiting for every file left it idle while any other was unclassified.
  const biometryKey = JSON.stringify(completeClassifications.filter((item) => item.examType === 'iol_calculation'))

  useEffect(() => {
    if (!API_URL) return
    request<{ claude?: ClaudeEngineStatus }>('/api/intakes/engines', undefined, 'não foi possível consultar /api/intakes/engines')
      .then((body) => setClaudeStatus(body.claude ?? { available: false, reason: 'resposta sem o motor claude' }))
      .catch((error: unknown) => setClaudeStatus({
        available: false,
        reason: error instanceof ApiError ? error.message : `não foi possível consultar /api/intakes/engines (${error instanceof Error ? error.message : String(error)})`,
      }))
  }, [])

  useEffect(() => {
    if (engine === 'ocr') setAnonymizationPreview(null)
  }, [engine])

  // The server also reads PDF content, which can take a while: the filename classification shows meanwhile.
  useEffect(() => {
    if (!files.length || !API_URL) {
      setInspectionLoading(false)
      return
    }
    const controller = new AbortController()
    setInspectionLoading(true)
    setInspectionError('')
    setInspectedCount(0)
    // One request per file so the button can count X/N; 3 at a time, like the backend's inspectWorkers.
    let next = 0
    const inspectNext = async (): Promise<void> => {
      while (next < files.length && !controller.signal.aborted) {
        const body = new FormData()
        body.append('files', files[next++].file)
        try {
          const payload = await request<{ files: IntakeInspection[] }>('/api/intakes/inspect', { method: 'POST', body, signal: controller.signal }, 'Não foi possível inspecionar os arquivos')
          setServerInspections((current) => ({ ...current, ...Object.fromEntries(payload.files.map((item) => [item.sha256, item])) }))
        } catch (error: unknown) {
          if (controller.signal.aborted) return
          setInspectionError(error instanceof Error ? error.message : 'Falha na inspeção.')
        }
        if (!controller.signal.aborted) setInspectedCount((count) => count + 1)
      }
    }
    void Promise.all([inspectNext(), inspectNext(), inspectNext()]).then(() => {
      if (!controller.signal.aborted) setInspectionLoading(false)
    })
    return () => controller.abort()
  }, [files])

  // Reads the patient name on the exams by local OCR, stopping at the first one found.
  useEffect(() => {
    setNameError('')
    if (!nameKey || patientName.trim() || !API_URL) return
    const controller = new AbortController()
    const { signal } = controller
    async function readName() {
      setReadingName(true)
      let failure = ''
      for (const [sha256, examType] of nameKey.split(',').map((entry) => entry.split(':'))) {
        const body = new FormData()
        body.append('files', files.find((item) => item.sha256 === sha256)!.file)
        body.append('examType', examType)
        try {
          const { fullName } = await request<{ fullName: string }>('/api/intakes/patient-name', { method: 'POST', body, signal }, 'Falha na leitura local do nome')
          if (signal.aborted) return
          setPatientName(fullName)
          setReadingName(false)
          return
        } catch (error) {
          if (signal.aborted) return
          failure = error instanceof Error ? error.message : 'falha na leitura'
        }
      }
      setNameError(`Não foi possível ler o nome por OCR (${failure}). Preencha o nome do paciente.`)
      setReadingName(false)
    }
    void readName()
    return () => {
      controller.abort()
      setReadingName(false)
    }
    // Only a change of the named exams restarts the read, never the typing in the name field.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [nameKey])

  useEffect(() => {
    if (engine !== 'claude' || !claudeStatus?.available || biometryKey === '[]' || !API_URL) return
    const controller = new AbortController()
    const body = new FormData()
    const biometry = new Set((JSON.parse(biometryKey) as IntakeClassification[]).map((item) => item.sha256))
    files.filter(({ sha256 }) => biometry.has(sha256)).forEach(({ file }) => body.append('files', file))
    body.append('engine', 'claude')
    body.append('classifications', biometryKey)
    setIdentityStatus('reading')
    setIdentityError('')
    request<ClaudeIdentityResponse>('/api/intakes/analyze?phase=identity', { method: 'POST', body, signal: controller.signal }, 'Falha na leitura local da identidade')
      .then((result) => {
        if (!result.fullName || !result.birthDate) throw new Error('O OCR local leu o EyeSuite, mas não encontrou nome e data de nascimento completos.')
        setIdentityState({ fullName: result.fullName, birthDate: result.birthDate })
        setIdentityLocked(true)
        setIdentityStatus('read')
      })
      .catch((error: unknown) => {
        if (controller.signal.aborted) return
        setIdentityLocked(false)
        setIdentityStatus('failed')
        setIdentityError(error instanceof Error ? error.message : 'Falha na leitura local da identidade.')
      })
    return () => controller.abort()
  }, [engine, claudeStatus?.available, files, biometryKey])

  function goToStep(next: IntakeStep) {
    setStep(next)
    setReachedStep((current) => (isStepAfter(next, current) ? next : current))
  }

  useEffect(() => {
    if (!busy) return
    const timer = window.setInterval(() => setElapsed((value) => value + 1), 1000)
    return () => window.clearInterval(timer)
  }, [busy])

  useEffect(() => {
    const requestId = checkpointRequestId.current + 1
    checkpointRequestId.current = requestId
    setForceReprocess(false)
    setProcessFiles({})
    setCheckpointError('')

    if (!files.length || !classificationComplete || !API_URL) {
      setCheckpointStates({})
      setCheckpointBusy(false)
      return
    }

    const controller = new AbortController()
    setCheckpointBusy(true)
    inspectIntakeFileCheckpoints(files, JSON.parse(classificationsKey) as IntakeClassification[], controller.signal)
      .then((states) => {
        if (checkpointRequestId.current !== requestId) return
        setCheckpointStates(states)
        setProcessFiles(Object.fromEntries(Object.entries(states).map(([sha256, state]) => [sha256, state.status !== 'processed'])))
      })
      .catch((error: unknown) => {
        if (controller.signal.aborted || checkpointRequestId.current !== requestId) return
        setCheckpointStates({})
        setCheckpointError(error instanceof Error ? error.message : 'Não foi possível consultar o histórico dos arquivos.')
      })
      .finally(() => {
        if (checkpointRequestId.current === requestId) setCheckpointBusy(false)
      })
    return () => controller.abort()
  }, [classificationComplete, classificationsKey, files])

  // Analysis runs on the server even if this tab closes; its ID is kept here
  // so reopening the page reconnects to it.
  function rememberRun(id: number | null) {
    runId.current = id
    try {
      if (id === null) window.localStorage.removeItem(ACTIVE_RUN_KEY)
      else window.localStorage.setItem(ACTIVE_RUN_KEY, String(id))
    } catch { /* storage unavailable: no reconnect, the run still finishes */ }
  }

  function startProgress(stage: string, progressMessage: string, percent: number, initialFiles: Record<string, IntakeFileProgressState>) {
    setProgress({ percent, stage, message: progressMessage, filename: '' })
    setFileProgress(initialFiles)
  }

  async function readAnalysisResponse(response: Response): Promise<unknown> {
    if (!isNdjson(response)) return readJson<unknown>(response, 'Falha na análise')
    let result: unknown = null
    await readNdjson<StreamEvent>(response, (event) => {
      if (event.filename) setProgress((current) => ({ ...current, filename: event.filename! }))
      setFileProgress((current) => updateIntakeFileProgress(current, event))
      switch (event.type) {
        case STREAM_EVENT.run: {
          const id = (event.payload as { runId?: unknown } | undefined)?.runId
          if (typeof id === 'number') rememberRun(id)
          break
        }
        case STREAM_EVENT.progress:
          setProgress((current) => ({
            ...current,
            percent: typeof event.percent === 'number' ? clampPercent(event.percent) : current.percent,
            stage: event.stage || current.stage,
            message: event.message || current.message,
          }))
          break
        case STREAM_EVENT.partial:
          if (event.payload && typeof event.payload === 'object' && 'exams' in event.payload) setLiveAnalysis(event.payload as IntakeAnalysis)
          if (event.filename) setCompletedFiles((current) => current.includes(event.filename!) ? current : [...current, event.filename!])
          break
        case STREAM_EVENT.error:
          throw new Error(event.message || `Falha na análise${event.status ? ` (HTTP ${event.status})` : ''}`)
        case STREAM_EVENT.result:
          result = event.payload
      }
    })
    return result
  }

  async function followAnalysis(open: (signal: AbortSignal) => Promise<Response>) {
    const controller = new AbortController()
    abortController.current = controller
    setBusy(true)
    goToStep('analyze')
    setLiveAnalysis(null)
    setCompletedFiles([])
    setElapsed(0)
    setMessage('')

    try {
      const result = await readAnalysisResponse(await open(controller.signal))
      if (!isIntakePreview(result)) throw new Error('A API de análise está desatualizada. Reinicie o backend e tente novamente.')
      rememberRun(null)
      setProgress((current) => ({ ...current, percent: 100, stage: 'complete', message: 'Análise concluída' }))
      setPreview(result)
      setReviewPreviews(Object.fromEntries(files.map((file) => [file.sha256, file.previewUrl])))
      setFiles([])
    } catch (error) {
      if (error instanceof Error && error.name === 'AbortError') {
        rememberRun(null)
        setProgress((current) => ({ ...current, stage: 'cancelled', message: 'Análise cancelada' }))
        setMessage('Análise cancelada. Os resultados já processados foram preservados.')
      } else if (error instanceof TypeError) {
        // Connection lost: the run may still be going; the saved ID reconnects on reload.
        setMessage(`NetworkError: não foi possível conectar ao backend em ${API_URL}. Verifique se o backend está ativo e recarregue a página.`)
      } else {
        rememberRun(null)
        setMessage(error instanceof Error ? error.message : 'Não foi possível analisar os arquivos.')
      }
    } finally {
      if (abortController.current === controller) abortController.current = null
      setBusy(false)
    }
  }

  /** Saves the complete batch; false (with a message) when it could not. */
  async function saveExams(): Promise<boolean> {
    if (examsSaved) return true
    if (saving) return false
    if (!classificationComplete || missing.length > 0 || !patientName.trim()) {
      setMessage('Envie todos os exames obrigatórios, com tipo, olho e nome do paciente, antes de salvar.')
      return false
    }
    setMessage('')
    setSaving('Salvando…')
    try {
      await storeBatch(storedBatch.current, patientName.trim(), files, classifications, setSaving)
      setSavedKey(batchKey)
      return true
    } catch (error) {
      setMessage(error instanceof Error ? error.message : 'Não foi possível salvar os exames.')
      return false
    } finally {
      setSaving('')
    }
  }

  function forgetBatch() {
    storedBatch.current = { id: '', paths: {} }
    setSavedKey('')
  }

  /** Reopens saved exams at step 2, replacing the current files. */
  async function openBatch(batch: SavedBatch) {
    if (busy || saving) {
      setMessage('Aguarde a operação em andamento terminar antes de abrir outros exames.')
      return
    }
    if (files.length > 0 && !examsSaved && !window.confirm('Há arquivos ainda não salvos nesta análise. Descartar e abrir os exames salvos?')) return
    void deleteDraft()
    resetIntake()
    setMessage('')
    setSaving('Abrindo exames…')
    try {
      const opened: IntakeFile[] = []
      const chosen: Record<string, IntakeClassification> = {}
      const paths: Record<string, string> = {}
      for (const entry of batch.files) {
        const file = await downloadBatchFile(batch.batchId, entry)
        const sha256 = await calculateFileSHA256(file)
        if (paths[sha256]) continue
        const previewUrl = URL.createObjectURL(file)
        previewUrls.current.push(previewUrl)
        paths[sha256] = entry.path
        opened.push({ file, sha256, previewUrl })
        if (entry.examType && entry.eye) chosen[sha256] = { sha256, examType: entry.examType, eye: entry.eye }
      }
      storedBatch.current = { id: batch.batchId, paths }
      setChosenClassifications(chosen)
      setPatientName(batch.patientName)
      setFiles(opened)
      goToStep('documents')
    } catch (error) {
      setMessage(error instanceof Error ? error.message : 'Não foi possível abrir os exames salvos.')
    } finally {
      setSaving('')
    }
  }

  async function analyze() {
    if (!files.length) return

    if (!classificationComplete) {
      setMessage('Confirme o tipo e o olho de cada arquivo antes de analisar.')
      return
    }
    if (!API_URL) {
      setMessage('VITE_API_URL não está configurada no .env. Exemplo local: VITE_API_URL=http://localhost:3000')
      return
    }
    if (engine === 'claude' && !claudeStatus?.available) {
      setMessage(`Claude Vision indisponível: ${claudeStatus?.reason ?? 'configuração não verificada'}`)
      return
    }
    if (engine === 'claude' && !identityComplete) {
      setMessage('Claude Vision: preencha nome e data de nascimento juntos, ou deixe ambos vazios para leitura local do EyeSuite.')
      return
    }

    // A file or classification changed after step 2 is saved again before the analysis.
    if (!await saveExams()) return

    startProgress('upload', 'Enviando documentos', 1, createInitialIntakeFileProgress(files.map(({ file }) => file.name)))

    const body = new FormData()
    files.forEach(({ file }) => body.append('files', file))
    body.append('engine', engine)
    if (engine === 'claude') {
      body.append('patientName', identity.fullName.trim())
      body.append('patientBirthDate', identity.birthDate)
      if (anonymizationPreview) body.append('anonymizationToken', anonymizationPreview.token)
    }
    body.append('classifications', JSON.stringify(completeClassifications))
    // Only the processed files the operator left unticked may reuse their stored result; the backend extracts everything else.
    body.append('reuseFiles', JSON.stringify(files.filter(({ sha256 }) => checkpointStates[sha256]?.status === 'processed' && processFiles[sha256] === false).map(({ sha256 }) => sha256)))

    if (engine === 'claude' && !anonymizationPreview) {
      setBusy(true)
      goToStep('anonymize')
      try {
        const response = await fetch(`${API_URL}/api/intakes/analyze?phase=anonymize&stream=1`, { method: 'POST', headers: { Accept: 'application/x-ndjson' }, body })
        const result = await readAnalysisResponse(response) as ClaudeAnonymizationPreview | null
        if (!result?.token || !Array.isArray(result.files)) throw new Error('Não foi possível gerar a conferência de anonimização.')
        setAnonymizationPreview(result)
        setProgress((current) => ({ ...current, percent: 100, stage: 'anonymization_review', message: 'Anonimização pronta para conferência' }))
      } catch (error) {
        setMessage(error instanceof Error ? error.message : 'Não foi possível anonimizar os documentos.')
      } finally {
        setBusy(false)
      }
      return
    }

    if (engine === 'claude' && anonymizationPreview) {
      try {
        await request('/api/intakes/anonymization/approve', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ token: anonymizationPreview.token, confirmed: true }),
        }, 'Não foi possível registrar a aprovação da anonimização')
      } catch (error) {
        setMessage(error instanceof Error ? error.message : 'Não foi possível registrar a aprovação da anonimização.')
        return
      }
    }

    await followAnalysis((signal) => fetch(`${API_URL}/api/intakes/analyze?stream=1${forceReprocess ? '&force=1' : ''}`, {
      method: 'POST',
      headers: { Accept: 'application/x-ndjson' },
      signal,
      body,
    }))
  }

  useEffect(() => {
    if (!API_URL || reconnectStarted.current) return
    reconnectStarted.current = true
    let savedRun: string | null = null
    try {
      savedRun = window.localStorage.getItem(ACTIVE_RUN_KEY)
    } catch { /* storage unavailable */ }
    const id = Number(savedRun)
    if (!savedRun || !Number.isInteger(id)) return

    runId.current = id
    startProgress('reconnect', 'Reconectando à análise em andamento', 0, {})
    void followAnalysis((signal) => fetch(`${API_URL}/api/intakes/runs/${id}/stream`, { headers: { Accept: 'application/x-ndjson' }, signal }))
    // Once, on mount: reconnects to a run a previous page load left going.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  function abort() {
    const controller = abortController.current
    if (!controller || controller.signal.aborted) return
    setProgress((current) => ({ ...current, message: 'Cancelando análise…' }))
    // Closing the connection no longer stops the server: ask it to stop.
    if (runId.current !== null) {
      request(`/api/intakes/runs/${runId.current}/cancel`, { method: 'POST' }).catch(() => undefined)
    }
    controller.abort()
  }

  // Best-effort: the backend's TTL cleanup removes any draft this fails to delete.
  async function deleteDraft() {
    if (!preview) return
    await request(`/api/intakes/${encodeURIComponent(preview.intakeId)}`, { method: 'DELETE' })
      .catch((error: unknown) => console.warn('Rascunho não removido; a limpeza por TTL do backend o removerá.', error))
  }

  /** New files replace the analysed draft; byte-identical files (same sha256) are added once. */
  async function selectFiles(selected: File[]) {
    const ignored = selected.filter((file) => !isSupportedFile(file.name)).map((file) => file.name)
    selected = selected.filter((file) => isSupportedFile(file.name))
    setMessage(ignored.length ? `Formato não aceito, arquivo(s) ignorado(s): ${ignored.join(', ')}` : '')
    if (!selected.length) return
    void deleteDraft()
    setPreview(null)
    goToStep('documents')
    setAnonymizationPreview(null)
    // No current files: this is another batch, so it must not touch the one saved before.
    if (!files.length) {
      forgetBatch()
      setPatientName(commonPatientName(selected.map((file) => file.name)))
    }
    const added: IntakeFile[] = []
    // Sequential on purpose: one large ArrayBuffer in memory at a time.
    for (const file of selected) {
      const sha256 = await calculateFileSHA256(file)
      if (files.some((item) => item.sha256 === sha256) || added.some((item) => item.sha256 === sha256)) continue
      const previewUrl = URL.createObjectURL(file)
      previewUrls.current.push(previewUrl)
      added.push({ file, sha256, previewUrl })
    }
    setFiles((current) => [...current, ...added.filter((item) => !current.some((existing) => existing.sha256 === item.sha256))])
  }

  function removeFile(sha256: string) {
    void deleteDraft()
    setFiles((current) => current.filter((item) => item.sha256 !== sha256))
    setPreview(null)
    // The reviewed anonymization covered the old file set: review again.
    setAnonymizationPreview(null)
  }

  function setClassification(sha256: string, change: Partial<Pick<IntakeClassification, 'examType' | 'eye'>>) {
    setChosenClassifications((current) => ({ ...current, [sha256]: { ...classifications[sha256], ...change } }))
  }

  function resetIntake() {
    setFiles([])
    setChosenClassifications({})
    setReachedStep('upload')
    previewUrls.current.forEach((url) => URL.revokeObjectURL(url))
    previewUrls.current = []
    setReviewPreviews({})
    setPreview(null)
    setAnonymizationPreview(null)
    forgetBatch()
    setPatientName('')
    // The next patient must never inherit this identity.
    setIdentityState({ fullName: '', birthDate: '' })
    setIdentityLocked(false)
    setIdentityStatus('idle')
    setIdentityError('')
    setIdentityReview(null)
  }

  /** Leaves the current analysis; saved exams stay in storage. False when the operator gives up leaving. */
  function leave() {
    if ((preview || (files.length > 0 && !examsSaved)) && !window.confirm('Sair desta análise? O que ainda não foi salvo será descartado.')) return false
    void deleteDraft()
    resetIntake()
    setMessage('')
    return true
  }

  async function confirm(identityDecision?: IdentityDecision) {
    if (!preview) return
    setBusy(true)
    setMessage('')
    try {
      const result = await request<{ caseId: string; analysisKey?: string }>('/api/intakes/confirm', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ intakeId: preview.intakeId, identityDecision }),
      }, 'Falha ao salvar o caso')
      setIdentityReview(null)
      // The case now holds its own copy of the files. Best-effort: a leftover batch can be deleted in Exames salvos.
      if (storedBatch.current.id) void deleteBatch(storedBatch.current.id).catch((error: unknown) => console.warn('Lote salvo não removido.', error))
      onCaseConfirmed({ caseId: result.caseId, patientName: preview.analysis.patient?.full_name || 'Paciente não identificado', analysisKey: result.analysisKey })
      resetIntake()
    } catch (error) {
      const body = error instanceof ApiError ? error.body as { error?: string; candidates?: IdentityReviewCandidate[] } | null : null
      if (error instanceof ApiError && error.status === 409 && body?.error === 'identity_review_required') {
        setIdentityReview(body.candidates ?? [])
        return
      }
      setIdentityReview(null)
      setMessage(error instanceof Error ? error.message : 'Não foi possível salvar o caso.')
    } finally {
      setBusy(false)
    }
  }

  return {
    step,
    reachedStep,
    files,
    inspections,
    inspectionLoading,
    inspectedCount,
    inspectionError,
    classifications,
    classificationComplete,
    missing,
    examsSaved,
    saving,
    patientName,
    readingName,
    nameError,
    setPatientName,
    saveExams,
    openBatch,
    leave,
    reviewPreviews,
    preview,
    busy,
    identityReview,
    checkpointBusy,
    checkpointError,
    checkpointStates,
    processFiles,
    forceReprocess,
    progress,
    liveAnalysis,
    completedFiles,
    fileProgress,
    elapsed,
    message,
    engine,
    claudeStatus,
    anonymizationPreview,
    identity,
    identityLocked,
    identityStatus,
    identityError,
    identityComplete,
    goToStep,
    selectFiles,
    removeFile,
    setClassification,
    setProcessFile: (sha256: string, value: boolean) => setProcessFiles((current) => ({ ...current, [sha256]: value })),
    setForceReprocess,
    setEngine,
    setIdentity: (change: Partial<typeof identity>) => setIdentityState((current) => ({ ...current, ...change })),
    unlockIdentity: () => setIdentityLocked(false),
    analyze,
    abort,
    confirm,
  }
}
