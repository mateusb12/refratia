import { useEffect, useRef, useState } from 'react'
import { API_URL } from '../../shared/api'
import type { SavedCase } from '../../shared/cases'
import { isIntakePreview, type ClaudeAnonymizationPreview, type IntakeAnalysis, type IntakePreview } from '../../shared/contracts/patient-analysis'
import { type IntakeClassification } from './IntakeFileClassification'
import {
  intakeFileCheckpointKey,
  inspectIntakeFileCheckpoints,
  type IntakeFileCheckpointState,
} from './intakeCheckpoint'
import {
  createInitialIntakeFileProgress,
  type IntakeFileProgressState,
  type IntakeStreamEvent,
  updateIntakeFileProgress,
} from './intakeProgress'

const ACTIVE_RUN_KEY = 'refratia.activeIntakeRun'

type ExtractionEngine = 'ocr' | 'claude'

interface ClaudeEngineStatus {
  available: boolean
  mode?: 'live' | 'fixture'
  model?: string
  reason?: string
}

export function useIntakeWorkflow(onCaseConfirmed: (newCase: SavedCase) => void) {
  const [intakeWorkflowStep, setIntakeWorkflowStep] = useState(1)
  const [intakeReachedStep, setIntakeReachedStep] = useState(1)
  const [intakeFiles, setIntakeFiles] = useState<File[]>([])
  const [intakeClassifications, setIntakeClassifications] = useState<Record<string, IntakeClassification>>({})
  const [intakeLocalPreviews, setIntakeLocalPreviews] = useState<Record<string, string>>({})
  const [intakePreview, setIntakePreview] = useState<IntakePreview | null>(null)
  const [intakeBusy, setIntakeBusy] = useState(false)
  const [identityReview, setIdentityReview] = useState<Array<{ caseId: string; name: string }> | null>(null)
  const intakeAbortController = useRef<AbortController | null>(null)
  const intakeRunId = useRef<number | null>(null)
  const intakeReconnectStarted = useRef(false)
  const [intakeProgress, setIntakeProgress] = useState(0)
  const [intakeProgressStage, setIntakeProgressStage] = useState('')
  const [intakeProgressMessage, setIntakeProgressMessage] = useState('')
  const [intakeProgressFilename, setIntakeProgressFilename] = useState('')
  const [intakeLiveAnalysis, setIntakeLiveAnalysis] = useState<IntakeAnalysis | null>(null)
  const [intakeCompletedFiles, setIntakeCompletedFiles] = useState<string[]>([])
  const [intakeFileProgress, setIntakeFileProgress] = useState<Record<string, IntakeFileProgressState>>({})
  const [intakeCheckpointStates, setIntakeCheckpointStates] = useState<Record<string, IntakeFileCheckpointState>>({})
  const [intakeCheckpointBusy, setIntakeCheckpointBusy] = useState(false)
  const [intakeCheckpointError, setIntakeCheckpointError] = useState('')
  const [intakeProcessFiles, setIntakeProcessFiles] = useState<Record<string, boolean>>({})
  const [intakeForceReprocess, setIntakeForceReprocess] = useState(false)
  const intakeCheckpointRequestId = useRef(0)
  const [intakeElapsed, setIntakeElapsed] = useState(0)
  const [intakeMessage, setIntakeMessage] = useState('')
  const [extractionEngine, setExtractionEngine] = useState<ExtractionEngine>('ocr')
  const [claudeStatus, setClaudeStatus] = useState<ClaudeEngineStatus | null>(null)
  const [claudeAnonymizationPreview, setClaudeAnonymizationPreview] = useState<ClaudeAnonymizationPreview | null>(null)
  // Identity pre-filled by the backend's local OCR of the original EyeSuite (locked until the operator unlocks it). Never sent to Claude.
  const [claudeIdentity, setClaudeIdentity] = useState({ fullName: '', birthDate: '' })
  const [claudeIdentityLocked, setClaudeIdentityLocked] = useState(false)
  const [claudeIdentityStatus, setClaudeIdentityStatus] = useState<'idle' | 'reading' | 'read' | 'failed'>('idle')
  const claudeIdentityTyped = claudeIdentity.fullName.trim() !== '' || claudeIdentity.birthDate !== ''
  const claudeIdentityComplete = !claudeIdentityTyped || (claudeIdentity.fullName.trim() !== '' && /^\d{4}-\d{2}-\d{2}$/.test(claudeIdentity.birthDate))

  useEffect(() => {
    if (!API_URL) return
    fetch(`${API_URL}/api/intakes/engines`)
      .then(async (response) => {
        if (!response.ok) throw new Error(`HTTP ${response.status}`)
        const body = await response.json() as { claude?: ClaudeEngineStatus }
        setClaudeStatus(body.claude ?? { available: false, reason: 'resposta sem o motor claude' })
      })
      .catch((error: unknown) => setClaudeStatus({
        available: false,
        reason: `não foi possível consultar /api/intakes/engines (${error instanceof Error ? error.message : String(error)})`,
      }))
  }, [])

  useEffect(() => {
    if (extractionEngine === 'ocr') setClaudeAnonymizationPreview(null)
  }, [extractionEngine])

  const intakeClassificationComplete = intakeFiles.length > 0 && Object.values(intakeClassifications)
    .filter((item) => item.examType && item.eye).length === intakeFiles.length

  // String key: the server re-sends identical classifications after inspecting the PDFs; that must not restart the OCR.
  const claudeIdentityClassifications = JSON.stringify(Object.values(intakeClassifications).filter((item) => item.examType && item.eye))
  useEffect(() => {
    if (extractionEngine !== 'claude' || !claudeStatus?.available || !intakeClassificationComplete || !API_URL) return
    const controller = new AbortController()
    const body = new FormData()
    intakeFiles.forEach((file) => body.append('files', file))
    body.append('engine', 'claude')
    body.append('classifications', claudeIdentityClassifications)
    setClaudeIdentityStatus('reading')
    fetch(`${API_URL}/api/intakes/analyze?phase=identity`, { method: 'POST', body, signal: controller.signal })
      .then(async (response) => {
        const result = await response.json() as { fullName?: string; birthDate?: string; error?: string }
        if (!response.ok || !result.fullName || !result.birthDate) throw new Error(result.error)
        setClaudeIdentity({ fullName: result.fullName, birthDate: result.birthDate })
        setClaudeIdentityLocked(true)
        setClaudeIdentityStatus('read')
      })
      .catch(() => {
        if (controller.signal.aborted) return
        setClaudeIdentityLocked(false)
        setClaudeIdentityStatus('failed')
      })
    return () => controller.abort()
  }, [extractionEngine, claudeStatus?.available, intakeFiles, claudeIdentityClassifications, intakeClassificationComplete])

  function goToIntakeStep(step: number) {
    setIntakeWorkflowStep(step)
    setIntakeReachedStep((current) => Math.max(current, step))
  }

  useEffect(() => {
    if (!intakeBusy) return
    const timer = window.setInterval(() => setIntakeElapsed((elapsed) => elapsed + 1), 1000)
    return () => window.clearInterval(timer)
  }, [intakeBusy])

  useEffect(() => {
    const requestId = intakeCheckpointRequestId.current + 1
    intakeCheckpointRequestId.current = requestId
    setIntakeForceReprocess(false)
    setIntakeProcessFiles({})
    setIntakeCheckpointError('')

    if (!intakeFiles.length || !intakeClassificationComplete || !API_URL) {
      setIntakeCheckpointStates({})
      setIntakeCheckpointBusy(false)
      return
    }

    const controller = new AbortController()
    setIntakeCheckpointBusy(true)

    void inspectIntakeFileCheckpoints(intakeFiles, controller.signal)
      .then((states) => {
        if (intakeCheckpointRequestId.current !== requestId) return
        setIntakeCheckpointStates(states)
        setIntakeProcessFiles(Object.fromEntries(
          Object.entries(states).map(([key, state]) => [key, state.status !== 'processed']),
        ))
      })
      .catch((checkpointError) => {
        if (controller.signal.aborted || intakeCheckpointRequestId.current !== requestId) return
        setIntakeCheckpointStates({})
        setIntakeCheckpointError(
          checkpointError instanceof Error
            ? checkpointError.message
            : 'Não foi possível consultar o histórico dos arquivos.',
        )
      })
      .finally(() => {
        if (intakeCheckpointRequestId.current === requestId) setIntakeCheckpointBusy(false)
      })

    return () => controller.abort()
  }, [intakeClassificationComplete, intakeFiles])

  // Analysis runs on the server even if this tab closes; its ID is kept here
  // so reopening the page reconnects to it.
  function rememberRun(runId: number | null) {
    intakeRunId.current = runId
    try {
      if (runId === null) window.localStorage.removeItem(ACTIVE_RUN_KEY)
      else window.localStorage.setItem(ACTIVE_RUN_KEY, String(runId))
    } catch { /* storage unavailable: no reconnect, the run still finishes */ }
  }

  async function readAnalysisResponse(response: Response): Promise<unknown> {
    const contentType = response.headers.get('content-type') ?? ''
    let result: unknown = null

    if (contentType.includes('application/x-ndjson')) {
      if (!response.body) throw new Error('O backend não disponibilizou o stream de progresso.')
      const reader = response.body.getReader()
      const decoder = new TextDecoder()
      let buffer = ''

      const consumeLine = (line: string) => {
        const trimmed = line.trim()
        if (!trimmed) return
        let event: IntakeStreamEvent
        try {
          event = JSON.parse(trimmed)
        } catch {
          throw new Error('O backend enviou um evento de progresso inválido.')
        }
        if (event.filename) setIntakeProgressFilename(event.filename)
        setIntakeFileProgress((current) => updateIntakeFileProgress(current, event))
        if (event.type === 'run') {
          const runId = (event.payload as { runId?: unknown } | undefined)?.runId
          if (typeof runId === 'number') rememberRun(runId)
        } else if (event.type === 'progress') {
          if (typeof event.percent === 'number') setIntakeProgress(Math.max(0, Math.min(100, Math.round(event.percent))))
          if (event.stage) setIntakeProgressStage(event.stage)
          if (event.message) setIntakeProgressMessage(event.message)
        } else if (event.type === 'partial') {
          if (event.payload && typeof event.payload === 'object' && 'exams' in event.payload) setIntakeLiveAnalysis(event.payload as IntakeAnalysis)
          if (event.filename) setIntakeCompletedFiles((current) => current.includes(event.filename!) ? current : [...current, event.filename!])
        } else if (event.type === 'error') {
          throw new Error(event.message || `Falha na análise${event.status ? ` (HTTP ${event.status})` : ''}`)
        } else if (event.type === 'result') {
          result = event.payload
        }
      }

      while (true) {
        const { value, done } = await reader.read()
        if (done) break
        buffer += decoder.decode(value, { stream: true })
        const lines = buffer.split('\n')
        buffer = lines.pop() ?? ''
        lines.forEach(consumeLine)
      }
      buffer += decoder.decode()
      if (buffer.trim()) consumeLine(buffer)
      return result
    }

    const responseText = await response.text()
    try {
      result = responseText ? JSON.parse(responseText) : null
    } catch {
      if (!response.ok) throw new Error(`Falha na análise (HTTP ${response.status}): ${responseText.slice(0, 300) || 'o servidor não retornou detalhes'}`)
    }
    if (!response.ok) {
      const errorMessage = result && typeof result === 'object' && 'error' in result && typeof result.error === 'string'
        ? result.error
        : `Falha na análise (HTTP ${response.status})`
      throw new Error(errorMessage)
    }
    return result
  }

  async function followAnalysis(request: (signal: AbortSignal) => Promise<Response>) {
    const controller = new AbortController()
    intakeAbortController.current = controller
    setIntakeBusy(true)
    goToIntakeStep(extractionEngine === 'claude' ? 5 : 4)
    setIntakeLiveAnalysis(null)
    setIntakeCompletedFiles([])
    setIntakeElapsed(0)
    setIntakeMessage('')

    try {
      const result = await readAnalysisResponse(await request(controller.signal))
      if (!isIntakePreview(result)) throw new Error('A API de análise está desatualizada. Reinicie o backend e tente novamente.')
      rememberRun(null)
      setIntakeProgress(100)
      setIntakeProgressStage('complete')
      setIntakeProgressMessage('Análise concluída')
      setIntakePreview(result)
      setIntakeFiles([])
    } catch (error) {
      if (error instanceof Error && error.name === 'AbortError') {
        rememberRun(null)
        setIntakeProgressStage('cancelled')
        setIntakeProgressMessage('Análise cancelada')
        setIntakeMessage('Análise cancelada. Os resultados já processados foram preservados.')
      } else if (error instanceof TypeError) {
        // Connection lost: the run may still be going; the saved ID reconnects on reload.
        setIntakeMessage(`NetworkError: não foi possível conectar ao backend em ${API_URL}. Verifique se o backend está ativo e recarregue a página.`)
      } else {
        rememberRun(null)
        setIntakeMessage(error instanceof Error ? error.message : 'Não foi possível analisar os arquivos.')
      }
    } finally {
      if (intakeAbortController.current === controller) intakeAbortController.current = null
      setIntakeBusy(false)
    }
  }

  async function analyzeIntake() {
    if (!intakeFiles.length) return

    if (!intakeClassificationComplete) {
      setIntakeMessage('Confirme o tipo e o olho de cada arquivo antes de analisar.')
      return
    }
    if (!API_URL) {
      setIntakeMessage('VITE_API_URL não está configurada no .env. Exemplo local: VITE_API_URL=http://localhost:3000')
      return
    }

    if (extractionEngine === 'claude' && !claudeStatus?.available) {
      setIntakeMessage(`Claude Vision indisponível: ${claudeStatus?.reason ?? 'configuração não verificada'}`)
      return
    }
    if (extractionEngine === 'claude' && !claudeIdentityComplete) {
      setIntakeMessage('Claude Vision: preencha nome e data de nascimento juntos, ou deixe ambos vazios para leitura local do EyeSuite.')
      return
    }

    setIntakeProgress(1)
    setIntakeProgressStage('upload')
    setIntakeProgressMessage('Enviando documentos')
    setIntakeProgressFilename('')
    setIntakeFileProgress(createInitialIntakeFileProgress(intakeFiles))

    const body = new FormData()
    intakeFiles.forEach((file) => body.append('files', file))
    body.append('engine', extractionEngine)
    if (extractionEngine === 'claude') {
      body.append('patientName', claudeIdentity.fullName.trim())
      body.append('patientBirthDate', claudeIdentity.birthDate)
      if (claudeAnonymizationPreview) body.append('anonymizationToken', claudeAnonymizationPreview.token)
    }
    body.append('classifications', JSON.stringify(Object.values(intakeClassifications).filter((item) => item.examType && item.eye)))
    body.append('processFiles', JSON.stringify(
      intakeFiles
        .filter((file) => intakeProcessFiles[intakeFileCheckpointKey(file)])
        .map((file) => intakeCheckpointStates[intakeFileCheckpointKey(file)]?.sha256)
        .filter((sha256): sha256 is string => Boolean(sha256)),
    ))

    if (extractionEngine === 'claude' && !claudeAnonymizationPreview) {
      setIntakeBusy(true)
      goToIntakeStep(4)
      try {
        const response = await fetch(`${API_URL}/api/intakes/analyze?phase=anonymize&stream=1`, { method: 'POST', headers: { Accept: 'application/x-ndjson' }, body })
        const result = await readAnalysisResponse(response) as ClaudeAnonymizationPreview | null
        if (!result?.token || !Array.isArray(result.files)) throw new Error('Não foi possível gerar a conferência de anonimização.')
        setClaudeAnonymizationPreview(result)
        setIntakeProgress(100)
        setIntakeProgressStage('anonymization_review')
        setIntakeProgressMessage('Anonimização pronta para conferência')
        setIntakeMessage('Confira todos os documentos anonimizados. O Claude Vision só será chamado após sua confirmação.')
      } catch (error) {
        setIntakeMessage(error instanceof Error ? error.message : 'Não foi possível anonimizar os documentos.')
      } finally {
        setIntakeBusy(false)
      }
      return
    }

    await followAnalysis((signal) => fetch(`${API_URL}/api/intakes/analyze?stream=1${intakeForceReprocess ? '&force=1' : ''}`, {
      method: 'POST',
      headers: { Accept: 'application/x-ndjson' },
      signal,
      body,
    }))
  }

  useEffect(() => {
    if (!API_URL || intakeReconnectStarted.current) return
    intakeReconnectStarted.current = true
    let savedRun: string | null = null
    try {
      savedRun = window.localStorage.getItem(ACTIVE_RUN_KEY)
    } catch { /* storage unavailable */ }
    const runId = Number(savedRun)
    if (!savedRun || !Number.isInteger(runId)) return

    intakeRunId.current = runId
    setIntakeProgress(0)
    setIntakeProgressStage('reconnect')
    setIntakeProgressMessage('Reconectando à análise em andamento')
    setIntakeProgressFilename('')
    setIntakeFileProgress({})
    void followAnalysis((signal) => fetch(`${API_URL}/api/intakes/runs/${runId}/stream`, {
      headers: { Accept: 'application/x-ndjson' },
      signal,
    }))
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  function abortIntakeAnalysis() {
    const controller = intakeAbortController.current
    if (!controller || controller.signal.aborted) return
    setIntakeProgressMessage('Cancelando análise…')
    // Closing the connection no longer stops the server: ask it to stop.
    if (intakeRunId.current !== null) {
      void fetch(`${API_URL}/api/intakes/runs/${intakeRunId.current}/cancel`, { method: 'POST' }).catch(() => undefined)
    }
    controller.abort()
  }

  function replaceIntakeFiles(files: File[]) {
    if (files.length > 0) goToIntakeStep(2)
    setIntakeClassifications({})
    setClaudeAnonymizationPreview(null)
    setIntakeFiles((current) => {
      const merged = [...current]
      files.forEach((file) => {
        if (!merged.some((existing) => existing.name === file.name && existing.size === file.size && existing.lastModified === file.lastModified)) merged.push(file)
      })
      return merged
    })
    setIntakeLocalPreviews((current) => {
      const next = { ...current }
      files.forEach((file) => { if (!next[file.name]) next[file.name] = URL.createObjectURL(file) })
      return next
    })
  }

  async function deleteDraft(preview: IntakePreview | null) {
    if (!preview) return true
    try {
      return (await fetch(`${API_URL}/api/intakes/${encodeURIComponent(preview.intakeId)}`, { method: 'DELETE' })).ok
    } catch {
      return false
    }
  }

  async function confirmIntake(identityDecision?: { action: 'existing'; caseId: string } | { action: 'new' }) {
    if (!intakePreview) return
    setIntakeBusy(true)
    setIntakeMessage('')
    try {
      const response = await fetch(`${API_URL}/api/intakes/confirm`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ intakeId: intakePreview.intakeId, identityDecision }),
      })
      const result = await response.json()
      if (response.status === 409 && result.error === 'identity_review_required') {
        setIdentityReview(result.candidates ?? [])
        return
      }
      setIdentityReview(null)
      if (!response.ok) throw new Error(result.error ?? 'Falha ao salvar o caso')
      onCaseConfirmed({ caseId: result.caseId, patientName: intakePreview.analysis.patient?.full_name || 'Paciente não identificado', analysisKey: result.analysisKey })
      setIntakeFiles([])
      setIntakeClassifications({})
      setIntakeReachedStep(1)
      setIntakeLocalPreviews((current) => {
        Object.values(current).forEach((url) => URL.revokeObjectURL(url))
        return {}
      })
      setIntakePreview(null)
      setClaudeAnonymizationPreview(null)
    } catch (error) {
      setIntakeMessage(error instanceof Error ? error.message : 'Não foi possível salvar o caso.')
    } finally {
      setIntakeBusy(false)
    }
  }

  async function discardIntake() {
    setIntakeBusy(true)
    if (await deleteDraft(intakePreview)) {
      setIntakeFiles([])
      setIntakeClassifications({})
      setIntakeReachedStep(1)
      setIntakeLocalPreviews((current) => {
        Object.values(current).forEach((url) => URL.revokeObjectURL(url))
        return {}
      })
      setIntakePreview(null)
      setClaudeAnonymizationPreview(null)
      setIntakeMessage('Rascunho descartado do storage.')
    } else {
      setIntakeMessage('Não foi possível descartar o rascunho. Tente novamente.')
    }
    setIntakeBusy(false)
  }

  return {
    claudeIdentity,
    claudeIdentityComplete,
    claudeIdentityLocked,
    claudeIdentityStatus,
    setClaudeIdentityLocked,
    claudeStatus,
    claudeAnonymizationPreview,
    extractionEngine,
    setClaudeIdentity,
    setExtractionEngine,
    intakeAbortController,
    intakeBusy,
    identityReview,
    intakeCheckpointBusy,
    intakeCheckpointError,
    intakeCheckpointStates,
    intakeClassificationComplete,
    intakeClassifications,
    intakeCompletedFiles,
    intakeElapsed,
    intakeFileProgress,
    intakeFiles,
    intakeForceReprocess,
    intakeLiveAnalysis,
    intakeLocalPreviews,
    intakeMessage,
    intakePreview,
    intakeProcessFiles,
    intakeProgress,
    intakeProgressFilename,
    intakeProgressMessage,
    intakeProgressStage,
    intakeReachedStep,
    intakeWorkflowStep,
    analyzeIntake,
    abortIntakeAnalysis,
    confirmIntake,
    deleteDraft,
    discardIntake,
    goToIntakeStep,
    replaceIntakeFiles,
    setIntakeFiles,
    setIntakeMessage,
    setIntakePreview,
    setIntakeClassifications,
    setIntakeForceReprocess,
    setIntakeProcessFiles,
  }
}

