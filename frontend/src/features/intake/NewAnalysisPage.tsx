import { useEffect, useRef, useState } from 'react'
import clsx from 'clsx'
import { ArrowLeft, Check, ScanText, Sparkles, UploadCloud } from 'lucide-react'
import type { SavedCase } from '../../shared/cases'
import { examShortLabel, eyeLabel } from '../../shared/contracts/examCatalog'
import type { ClaudeAnonymizationPreview } from '../../shared/contracts/patient-analysis'
import { Eyebrow, PrimaryButton, StatusBadge } from '../../shared/ui'
import ExamBatchStep from './ExamBatchStep'
import WaitingExams from '../saved-exams/WaitingExams'
import IntakeChoice, { type IntakeChoiceId } from './IntakeChoice'
import IntakeCheckpointPreflight from './IntakeCheckpointPreflight'
import IntakeFileClassification from './IntakeFileClassification'
import IntakeProcessingProgress from './IntakeProcessingProgress'
import { IntakeAnalysisSummary, IntakeDocumentsDebug, PatientChangePreview } from './IntakePreview'
import ProcessedCases from './ProcessedCases'
import type { SavedBatch } from './savedBatches'
import { intakeSteps, isStepAfter, type IntakeStep, useIntakeWorkflow } from './useIntakeWorkflow'
import { formatDateLong } from '../../shared/date'
import { formatFileSize } from '../../shared/format'
import { API_URL } from '../../shared/api'
import Tooltip from '../../shared/Tooltip'
import { MAX_UPLOAD_MB, UPLOAD_ACCEPT } from '../../shared/upload'

const stepText: Record<IntakeStep, { title: string; description: string }> = {
  upload: { title: 'Enviar exames', description: 'Carregar o caso' },
  documents: { title: 'Conferir e salvar', description: 'Exames obrigatórios' },
  classify: { title: 'Conferir dados', description: 'Tipo e olho dos arquivos' },
  anonymize: { title: 'Conferir anonimização', description: 'Documentos protegidos' },
  analyze: { title: 'Analisar arquivos', description: 'Processamento e OCR' },
  review: { title: 'Revisar relatório', description: 'Decisão médica' },
}

function ProcessSteps({ steps, current, reachedStep, maxStep, onStepChange }: { steps: ReadonlyArray<{ title: string; description: string }>; current: number; reachedStep: number; maxStep: number; onStepChange: (step: number) => void }) {
  return <ol className={clsx('mt-6 grid list-none gap-2 p-0 max-[1100px]:grid-cols-2 max-[580px]:grid-cols-1', steps.length === 6 ? 'grid-cols-6' : 'grid-cols-5')} aria-label="Etapas da análise">
    {steps.map((step, index) => {
      const number = index + 1
      const completed = number !== current && number <= reachedStep
      const active = current === number && !completed
      const available = number <= maxStep
      return <li key={step.title} className="min-w-0">
        <button className={clsx('flex w-full min-w-0 items-center gap-2.5 rounded-[10px] border p-[11px] text-left', active && 'border-primary-border bg-primary-soft', completed && 'border-border bg-surface-muted', !active && !completed && 'border-border bg-surface opacity-60', available && 'cursor-pointer hover:border-primary', !available && 'cursor-not-allowed')} disabled={!available} onClick={() => onStepChange(number)} type="button">
          <span className={clsx('grid h-7 w-7 flex-none place-items-center rounded-full border text-xs font-bold', active && 'border-primary bg-primary text-white', completed && 'border-success bg-success text-white', !active && !completed && 'border-border-strong bg-surface text-text-secondary')}>{completed ? <Check size={14} strokeWidth={3} /> : number}</span>
          <span className="min-w-0"><strong className="block truncate text-xs">{step.title}</strong><small className="mt-0.5 block truncate text-xs text-text-muted">{step.description}</small></span>
        </button>
      </li>
    })}
  </ol>
}

function ClaudeAnonymizationReview({ preview, busy, onConfirm }: { preview: ClaudeAnonymizationPreview; busy: boolean; onConfirm: () => void }) {
  return <div className="mt-4 rounded-xl border border-warning/40 bg-warning-soft/40 p-4">
    <div className="flex flex-wrap items-start justify-between gap-3">
      <div>
        <span className="text-xs font-bold uppercase tracking-[0.12em] text-warning">CONFERIR ANONIMIZAÇÃO</span>
        <h3 className="mb-0 mt-1 font-display text-lg">Confira os documentos antes do Claude Vision</h3>
        <p className="mb-0 mt-1 text-sm leading-relaxed text-text-secondary">Verifique se todos os nomes, datas de nascimento, IDs e outros dados identificáveis foram cobertos. O Claude ainda não recebeu estes arquivos.</p>
      </div>
      <StatusBadge tone="warning">Aguardando sua confirmação</StatusBadge>
    </div>
    <div className="mt-4 grid gap-4 lg:grid-cols-2">
      {preview.files.map((file) => <article className="overflow-hidden rounded-lg border border-border bg-surface" key={`${file.filename}-${file.size}`}>
        <iframe className="h-[300px] w-full bg-white" src={file.signed_url} title={`Documento anonimizado ${file.filename}`} />
        <div className="border-t border-border p-3">
          <strong className="block truncate text-sm" title={file.filename}>{file.filename}</strong>
          <span className="text-xs text-text-secondary">PDF rasterizado · {formatFileSize(file.size)}</span>
        </div>
      </article>)}
    </div>
    <div className="mt-5 border-t border-warning/30 pt-4">
      <PrimaryButton className="min-h-14 w-full max-w-md px-6 py-3 text-base font-extrabold" disabled={busy} onClick={onConfirm}>
        {busy ? 'Iniciando Claude Vision…' : 'Confirmar anonimização e iniciar Claude Vision'}
      </PrimaryButton>
    </div>
  </div>
}

export default function NewAnalysisPage({
  visible,
  cases,
  casesLoading,
  batchToOpen,
  onCaseConfirmed,
  onOpenCase,
}: {
  visible: boolean
  cases: SavedCase[]
  casesLoading: boolean
  /** Saved exams picked in Exames salvos; each pick is a new object. */
  batchToOpen: SavedBatch | null
  onCaseConfirmed: (newCase: SavedCase) => void
  onOpenCase: (caseId: string) => void
}) {
  const [choice, setChoice] = useState<IntakeChoiceId | null>(null)
  const intake = useIntakeWorkflow((newCase) => {
    setChoice(null)
    onCaseConfirmed(newCase)
  })
  const [backendReady, setBackendReady] = useState(!API_URL)
  const openedBatch = useRef<SavedBatch | null>(null)
  const { openBatch } = intake

  useEffect(() => {
    if (!batchToOpen || openedBatch.current === batchToOpen) return
    openedBatch.current = batchToOpen
    void openBatch(batchToOpen)
  }, [batchToOpen, openBatch])

  useEffect(() => {
    if (!API_URL) return
    let cancelled = false
    let timer: number | undefined
    const checkReadiness = async () => {
      try {
        const response = await fetch(`${API_URL}/ready`, { cache: 'no-store' })
        if (!cancelled) setBackendReady(response.ok)
      } catch {
        if (!cancelled) setBackendReady(false)
      }
      if (!cancelled) timer = window.setTimeout(checkReadiness, 1000)
    }
    void checkReadiness()
    return () => {
      cancelled = true
      if (timer !== undefined) window.clearTimeout(timer)
    }
  }, [])
  const {
    busy, files, preview, engine, claudeStatus, anonymizationPreview, reachedStep, message, identityReview,
    checkpointBusy, checkpointError, checkpointStates, classificationComplete, processFiles, forceReprocess,
    progress, liveAnalysis, completedFiles, fileProgress, elapsed, reviewPreviews,
    identity, identityComplete, identityLocked, identityStatus, identityError,
    missing, examsSaved, saving, patientName, readingName, saveExams,
    goToStep, selectFiles, analyze, abort, confirm, setEngine, setIdentity, unlockIdentity,
  } = intake
  const claudeSelected = engine === 'claude'
  const visibleSteps = intakeSteps(engine)
  // Displayed number: position among this engine's steps (Claude inserts 'anonymize' as the 4th).
  const stepNumber = (step: IntakeStep) => visibleSteps.filter((visible) => !isStepAfter(visible, step)).length
  const workflowStep: IntakeStep = preview
    ? intake.step
    // The operator may go back to the files (e.g. to remove one) while a review is open.
    : claudeSelected && anonymizationPreview && !isStepAfter('anonymize', intake.step)
      ? 'anonymize'
      : files.length > 0 ? intake.step : 'upload'
  const beforeClassify = isStepAfter('classify', workflowStep)
  const pastClassify = isStepAfter(workflowStep, 'classify')
  // Nothing past step 2 opens before the complete exams are saved.
  const maxStep: IntakeStep = preview || busy ? 'analyze'
    : files.length === 0 ? 'upload'
    : !examsSaved ? 'documents'
    : claudeSelected ? anonymizationPreview ? 'anonymize' : 'classify'
    : isStepAfter(intake.step, 'classify') ? 'analyze' : 'classify'
  const workflowStatus = preview
    ? 'Análise concluída'
    : claudeSelected && anonymizationPreview
      ? 'Confira os documentos anonimizados'
    : files.length > 0
      ? pastClassify
        ? 'Analisando arquivos'
        : beforeClassify ? 'Confira os documentos' : 'Confira os dados'
      : 'Envie os exames'
  // Work in progress (also opened from Exames salvos or reconnected after a reload) goes straight to the steps.
  const showSteps = choice === 'new' || files.length > 0 || preview !== null || busy || saving !== ''
  const rawFiles = files.map(({ file }) => file)
  const canAddFiles = backendReady && !busy && !saving
  const missingText = `Falta enviar: ${missing.map(({ examType, eye }) => `${examShortLabel(examType)} ${eyeLabel(eye)}`).join(', ')}.`

  // First thing keeping "Analisar arquivos" disabled; shown as the button's tooltip.
  const blockedReason = !backendReady
    ? 'Aguarde o módulo de OCR terminar de inicializar.'
    : busy || saving ? ''
    : intake.inspectionLoading ? 'Aguarde a leitura dos arquivos terminar.'
    : !classificationComplete ? 'Confirme o tipo e o olho de todos os arquivos.'
    : missing.length > 0 ? missingText
    : readingName ? 'Aguarde a leitura do nome do paciente.'
    : !patientName.trim() ? 'Preencha o nome do paciente.'
    : beforeClassify ? ''
    : checkpointBusy ? 'Aguarde a verificação do histórico dos arquivos.'
    : claudeSelected && !claudeStatus?.available ? `Claude Vision indisponível: ${claudeStatus?.reason ?? 'verificando configuração do backend'}.`
    : claudeSelected && identityStatus === 'reading' ? 'Aguarde a leitura local da identidade no EyeSuite.'
    : claudeSelected && !identityComplete ? 'Preencha nome e data de nascimento juntos, ou deixe ambos vazios.'
    : ''

  // Skeleton until the local EyeSuite read finishes, including while it waits for classification to start it.
  const identityPending = identityStatus === 'reading' || (identityStatus === 'idle' && intake.inspectionLoading)

  const engineLabel = claudeSelected
    ? `Claude Vision — Demonstração${claudeStatus?.mode === 'fixture' ? ' (resposta gravada, sem chamada à API)' : claudeStatus?.model ? ` (${claudeStatus.model})` : ''}`
    : 'OCR atual (Tesseract)'

  return (
            <div className={visible ? undefined : 'hidden'}>
              {(showSteps || choice) && !busy && !saving && (
                <button
                  className="mt-5 flex items-center gap-2 rounded-lg border border-border bg-surface px-3 py-2 text-sm font-bold text-text-secondary hover:border-primary hover:text-primary"
                  onClick={() => { if (intake.leave()) setChoice(null) }}
                  type="button"
                >
                  <ArrowLeft size={16} /> Voltar ao início
                </button>
              )}
              {!showSteps && !choice && <IntakeChoice onChoose={setChoice} />}
              {/* Mounted only while on screen, so the list is fresh each time. */}
              {!showSteps && choice === 'pending' && visible && <WaitingExams onAnalyze={(batch) => void openBatch(batch)} showEmpty />}
              {!showSteps && choice === 'pending' && <ProcessedCases cases={cases} loading={casesLoading} onOpen={onOpenCase} />}
              {!showSteps && message && <p className="mb-0 mt-3 whitespace-pre-wrap rounded-lg border border-danger/30 bg-danger-soft p-3 text-sm font-semibold text-danger" role="alert">{message}</p>}
              {showSteps && <section className="mt-5 rounded-2xl border border-primary-border bg-primary-soft/30 p-6 shadow-sm max-[580px]:p-4">
                <Eyebrow>{!beforeClassify ? 'CONFERIR DADOS' : 'IMPORTAR EXAMES'}</Eyebrow>
                <h2 className="mb-0 mt-1 font-display text-xl">
                  {!beforeClassify ? 'Confirme os dados dos arquivos' : 'Envie os arquivos do paciente'}
                </h2>
                {beforeClassify && (
                  <p className="mb-0 mt-1.5 text-sm leading-relaxed text-text-secondary">
                    Primeiro os exames são salvos; a análise só começa depois, com todos os obrigatórios enviados.
                  </p>
                )}
                <div className="mt-5 rounded-xl border border-border bg-surface/60 p-4">
                  <div className="flex items-center justify-between gap-3">
                    <div>
                      <Eyebrow>ETAPA ATUAL</Eyebrow>
                      <p className="mb-0 mt-1 text-sm font-semibold text-text-primary">{workflowStatus}</p>
                    </div>
                    <StatusBadge tone={workflowStep === 'documents' ? 'warning' : pastClassify ? 'success' : 'neutral'}>
                      Etapa {stepNumber(workflowStep)} de {visibleSteps.length}
                    </StatusBadge>
                  </div>
                  <ProcessSteps
                    steps={visibleSteps.map((step) => stepText[step])}
                    current={stepNumber(workflowStep)}
                    maxStep={stepNumber(maxStep)}
                    reachedStep={stepNumber(reachedStep)}
                    onStepChange={(number) => goToStep(visibleSteps[number - 1])}
                  />
                </div>
                {beforeClassify && <label
                  className={clsx('mt-5 flex flex-col items-center justify-center rounded-xl border-2 border-dashed border-primary/40 bg-surface p-8 text-center max-[580px]:p-6', canAddFiles ? 'cursor-pointer hover:border-primary' : 'cursor-not-allowed opacity-60')}
                  onDragOver={(event) => event.preventDefault()}
                  onDrop={(event) => {
                    event.preventDefault()
                    if (canAddFiles) void selectFiles(Array.from(event.dataTransfer.files))
                  }}
                >
                  <UploadCloud className="text-primary" size={30} />
                  <strong className="mt-3 text-sm">Arraste os arquivos aqui ou clique para selecionar</strong>
                  {!backendReady && <span className="mt-2 text-xs font-semibold text-warning">Inicializando o módulo de OCR…</span>}
                  <span className="mt-1 text-xs text-text-muted">PDF, DOC, DOCX, XLS, XLSX, JPG e PNG · até {MAX_UPLOAD_MB} MB por arquivo</span>
                  <input
                    accept={UPLOAD_ACCEPT}
                    className="sr-only"
                    multiple
                    disabled={!canAddFiles}
                    onChange={(event) => {
                      void selectFiles(Array.from(event.target.files ?? []))
                      event.target.value = ''
                    }}
                    type="file"
                  />
                </label>}
                {saving && files.length === 0 && <p className="mb-0 mt-3 text-sm font-semibold text-text-secondary" role="status">{saving}</p>}
                {files.length > 0 && (
                  <div className="mt-4 rounded-xl border border-border bg-surface p-4">
                    <div className="flex flex-wrap items-center justify-between gap-3">
                      <strong className="text-sm">
                        {files.length} arquivo(s) {pastClassify ? 'em análise' : 'selecionado(s)'}
                      </strong>
                      <div className="flex items-center gap-2">
                        {busy && (
                          <button
                            className="rounded-xl border border-danger/40 bg-danger-soft px-4 py-2.5 text-sm font-bold text-danger hover:border-danger/70"
                            onClick={abort}
                            type="button"
                          >
                            Cancelar análise
                          </button>
                        )}

                        {!pastClassify && <Tooltip text={blockedReason}><PrimaryButton
                          disabled={busy || saving !== '' || blockedReason !== ''}
                          onClick={() => {
                            if (beforeClassify) void saveExams().then((saved) => { if (saved) goToStep('classify') })
                            else if (claudeSelected && anonymizationPreview) goToStep('anonymize')
                            else void analyze()
                          }}
                        >
                          {saving
                            ? saving
                            : beforeClassify
                            ? examsSaved ? 'Próxima etapa' : 'Salvar exames e continuar'
                            : busy
                            ? 'Analisando…'
                            : intake.inspectionLoading
                              ? `Lendo arquivos ${intake.inspectedCount}/${files.length}…`
                            : checkpointBusy
                              ? 'Verificando arquivos…'
                              : forceReprocess
                                ? 'Reprocessar arquivos'
                                : 'Analisar arquivos'}
                        </PrimaryButton></Tooltip>}
                      </div>
                    </div>
                    {workflowStep === 'classify' && (
                    <fieldset className="mt-4 rounded-xl border border-border bg-surface-muted/40 p-4" disabled={busy}>
                      <legend className="px-1 text-xs font-bold uppercase tracking-[0.12em] text-text-secondary">Motor de extração</legend>
                      <div className="flex flex-wrap gap-3" role="radiogroup" aria-label="Motor de extração">
                        {([
                          ['ocr', 'OCR atual', ScanText, true],
                          ['claude', 'Claude Vision — Demonstração', Sparkles, Boolean(claudeStatus?.available)],
                        ] as const).map(([value, label, Icon, enabled]) => (
                          <button
                            aria-checked={engine === value}
                            className={clsx(
                              'flex h-32 w-40 flex-col items-center justify-center gap-3 rounded-xl border p-3 text-center text-xs font-bold',
                              engine === value ? 'border-primary bg-primary-soft text-primary' : 'border-border bg-surface text-text-secondary hover:border-primary',
                              !enabled && 'cursor-not-allowed opacity-50',
                            )}
                            disabled={!enabled}
                            key={value}
                            onClick={() => setEngine(value)}
                            role="radio"
                            type="button"
                          >
                            {/* ponytail: lucide placeholder; swap for an <img> when the pictures exist */}
                            <Icon size={48} strokeWidth={1.5} />
                            {label}
                          </button>
                        ))}
                      </div>
                      {!claudeStatus?.available && (
                        <p className="mb-0 mt-2 text-xs text-warning" role="status">
                          Claude Vision indisponível: {claudeStatus?.reason ?? 'verificando configuração do backend…'}
                        </p>
                      )}
                      {claudeSelected && (
                        <div className="mt-3 grid gap-3">
                          {identityLocked && (
                            <button className="justify-self-end rounded-lg border border-border px-3 py-1 text-xs font-semibold" onClick={unlockIdentity} type="button">
                              Editar
                            </button>
                          )}
                          {identityStatus === 'failed' && identityError && (
                            <p className="m-0 text-xs text-warning" role="status">{identityError}</p>
                          )}
                          {(() => {
                            // Step 3 readiness: every file read and classified, plus the identity. A file left without type/eye stalls it in red.
                            const classifiedCount = Object.values(intake.classifications).filter((item) => item.examType && item.eye).length
                            const unclassified = files.length - classifiedCount
                            const identityDone = identity.fullName.trim() !== '' && identity.birthDate !== ''
                            const filesDone = intake.inspectionLoading ? intake.inspectedCount : classifiedCount
                            const percent = Math.round((100 * (filesDone + (identityDone ? 1 : 0))) / (files.length + 1))
                            const failed = (!intake.inspectionLoading && unclassified > 0) || (identityStatus === 'failed' && !identityDone)
                            if (percent >= 100 && !failed) return null
                            const label = !intake.inspectionLoading && unclassified > 0 ? `${unclassified} arquivo(s) sem tipo ou olho: confira abaixo.`
                              : identityStatus === 'failed' && !identityDone ? 'Nome e data de nascimento não lidos: preencha abaixo.'
                              : intake.inspectionLoading ? `Lendo arquivos ${intake.inspectedCount}/${files.length}…`
                              : 'Lendo nome e data de nascimento no EyeSuite…'
                            return (
                              <div>
                                <div className={clsx('flex items-center justify-between text-xs', failed ? 'font-semibold text-danger' : 'text-text-secondary')}>
                                  <span>{label}</span>
                                  <span>{percent}%</span>
                                </div>
                                <div aria-label="Progresso da conferência dos dados" aria-valuemax={100} aria-valuemin={0} aria-valuenow={percent} className="mt-1 h-1.5 overflow-hidden rounded-full bg-surface-muted" role="progressbar">
                                  <div className={clsx('h-full rounded-full transition-[width] duration-500', failed ? 'bg-danger' : 'bg-primary', identityStatus === 'reading' && !failed && 'animate-pulse')} style={{ width: `${percent}%` }} />
                                </div>
                              </div>
                            )
                          })()}
                          <div className="grid gap-3 sm:grid-cols-2">
                            <label className="grid gap-1 text-xs font-semibold">
                              Nome completo
                              {identityPending ? <div aria-busy="true" aria-label="Lendo por OCR local" className="h-[38px] animate-pulse rounded-lg border border-border bg-surface-muted" /> : <input
                                className="rounded-lg border border-border bg-surface px-3 py-2 text-sm read-only:cursor-not-allowed read-only:opacity-70"
                                onChange={(event) => setIdentity({ fullName: event.target.value })}
                                readOnly={identityLocked}
                                value={identity.fullName}
                              />}
                            </label>
                            <label className="grid gap-1 text-xs font-semibold">
                              Data de nascimento
                              {identityPending ? <div aria-busy="true" aria-label="Lendo por OCR local" className="h-[38px] animate-pulse rounded-lg border border-border bg-surface-muted" /> : <input
                                className="rounded-lg border border-border bg-surface px-3 py-2 text-sm read-only:cursor-not-allowed read-only:opacity-70"
                                onChange={(event) => setIdentity({ birthDate: event.target.value })}
                                readOnly={identityLocked}
                                type="date"
                                value={identity.birthDate}
                              />}
                            </label>
                          </div>
                        </div>
                      )}
                    </fieldset>
                    )}
                    {beforeClassify && <ExamBatchStep intake={intake} />}

                    {!pastClassify && missing.length > 0 && (
                      <p className="mb-0 mt-3 rounded-lg border border-danger/30 bg-danger-soft p-3 text-sm font-semibold text-danger" role="alert">
                        {missingText} Sem os exames obrigatórios não é possível salvar nem analisar.
                      </p>
                    )}

                    {workflowStep === 'classify' && <>
                    <fieldset className="m-0 min-w-0 border-0 p-0" disabled={busy || saving !== ''}>
                    <IntakeFileClassification
                      classifications={intake.classifications}
                      error={intake.inspectionError}
                      files={files}
                      inspections={intake.inspections}
                      loading={intake.inspectionLoading}
                      onClassify={intake.setClassification}
                      onRemove={intake.removeFile}
                    />
                    </fieldset>

                    {!classificationComplete && (
                      <p className="mb-0 mt-3 text-xs text-warning">
                        Confirme o tipo e o olho de todos os arquivos para liberar a verificação de processamento.
                      </p>
                    )}


                    {classificationComplete && !claudeSelected && (
                      <IntakeCheckpointPreflight
                        checking={checkpointBusy}
                        disabled={busy}
                        error={checkpointError}
                        files={files}
                        forceReprocess={forceReprocess}
                        onProcessFilesChange={intake.setProcessFile}
                        onForceReprocessChange={intake.setForceReprocess}
                        processFiles={processFiles}
                        states={checkpointStates}
                      />
                    )}
                    </>}

                    {workflowStep === 'anonymize' && anonymizationPreview && (
                      <ClaudeAnonymizationReview
                        busy={busy}
                        onConfirm={() => { void analyze() }}
                        preview={anonymizationPreview}
                      />
                    )}

                    {pastClassify && busy && (
                      <p className="mb-0 mt-4 text-xs font-bold text-text-secondary" data-testid="extraction-engine">Motor: {engineLabel}</p>
                    )}
                    {pastClassify && busy && (
                      <IntakeProcessingProgress
                        elapsedSeconds={elapsed}
                        fileProgress={fileProgress}
                        files={rawFiles}
                        overallFilename={progress.filename}
                        overallMessage={progress.message}
                        overallProgress={progress.percent}
                        overallStage={progress.stage}
                      />
                    )}
                    {pastClassify && liveAnalysis && (
                      <div className="mt-4 rounded-xl border border-success/40 bg-success-soft p-4">
                        <div className="flex flex-wrap items-start justify-between gap-3">
                          <div>
                            <span className="text-xs font-bold uppercase tracking-[0.12em] text-success">
                              Resultados durante a análise
                            </span>

                            <p className="mb-0 mt-1 text-xs text-text-secondary">
                              Exames exibidos assim que cada parser termina.
                            </p>
                          </div>

                          <span className="rounded-full border border-success/30 bg-surface px-3 py-1 text-xs font-bold text-success">
                            {completedFiles.length} processado(s)
                          </span>
                        </div>

                        {completedFiles.length > 0 && (
                          <div className="mt-4 grid gap-2 sm:grid-cols-2">
                            {completedFiles.map((filename) => (
                              <div
                                className="flex min-w-0 items-center gap-3 rounded-lg border border-success/20 bg-surface/70 px-3 py-2"
                                key={filename}
                              >
                                <span className="grid h-6 w-6 flex-none place-items-center rounded-full bg-success-soft text-success">
                                  ✓
                                </span>

                                <div className="min-w-0">
                                  <strong className="block text-xs text-success">
                                    Parsing concluído
                                  </strong>

                                  <span
                                    className="block truncate font-mono text-[10px] text-text-secondary"
                                    title={filename}
                                  >
                                    {filename}
                                  </span>
                                </div>
                              </div>
                            ))}
                          </div>
                        )}

                        <div className="mt-4 border-t border-success/20 pt-4">
                          <IntakeAnalysisSummary
                            analysis={liveAnalysis}
                          />
                        </div>
                      </div>
                    )}
                  </div>
                )}
                {preview && (
                  <div className="mt-4 rounded-xl border border-success/30 bg-success-soft p-4">
                    <div className="flex flex-wrap items-start justify-between gap-3">
                      <div>
                        <strong className="text-sm">
                          {preview.patientMatch.status === 'existing'
                            ? 'Paciente já cadastrado'
                            : preview.patientMatch.status === 'new'
                              ? 'Novo paciente'
                              : 'Identidade precisa de revisão'}
                        </strong>
                        <p className="mb-0 mt-1 text-sm font-semibold text-text-primary">
                          {preview.patientMatch.status === 'existing'
                            ? preview.patientMatch.patientName
                              ?? preview.analysis.patient?.full_name
                              ?? 'Paciente não identificado'
                            : preview.analysis.patient?.full_name
                              ?? 'Paciente não identificado'}
                        </p>
                        <p className="mb-0 mt-1 text-xs text-text-secondary">
                          {formatDateLong(preview.analysis.patient?.birth_date)}
                          {' · '}
                          {Object.keys(preview.analysis.exams ?? {}).length} tipo(s) de exame
                          {preview.patientMatch.status === 'existing'
                            ? ` · ${preview.patientMatch.caseId}`
                            : ''}
                        </p>
                      </div>
                      <StatusBadge tone="success">
                        {preview.patientMatch.status === 'existing'
                          ? 'Atualização'
                          : preview.patientMatch.status === 'new'
                            ? 'Novo cadastro'
                            : 'Revisar identidade'}
                      </StatusBadge>
                    </div>

                    <p className="mb-0 mt-2 text-sm leading-relaxed text-text-secondary">
                      {preview.patientMatch.status === 'existing'
                        ? 'Os exames enviados serão incorporados ao registro existente somente após sua confirmação.'
                        : preview.patientMatch.status === 'new'
                          ? 'Este paciente ainda não possui um caso correspondente e será criado somente após sua confirmação.'
                          : 'Não foi possível determinar com segurança se este paciente já possui cadastro. Revise a identidade antes de confirmar.'}
                    </p>

                    <ClaudeUsageCard notes={preview.analysis.extraction_notes} />
                    <PatientChangePreview preview={preview} />
                    <IntakeDocumentsDebug localPreviews={reviewPreviews} preview={preview} />
                    <IntakeAnalysisSummary analysis={preview.analysis} showOverview={false} showFallbackWarning={false} />
                    <details className="mt-4 rounded-lg border border-border bg-surface">
                      <summary className="cursor-pointer px-3 py-2 text-xs font-bold text-primary">Ver JSON completo (debug)</summary>
                      <pre className="m-0 max-h-[520px] overflow-auto border-t border-border p-3 text-xs leading-relaxed text-text-secondary">{JSON.stringify(preview.analysis, null, 2)}</pre>
                    </details>
                    <div className="mt-5">
                      <PrimaryButton className="min-h-16 w-full max-w-md !bg-[#287f69] px-8 py-4 text-xl font-extrabold tracking-wide hover:enabled:!bg-[#1f6d5a]" disabled={busy} onClick={() => confirm()}>
                        {busy
                          ? 'Salvando…'
                          : preview.patientMatch.status === 'existing'
                            ? 'Atualizar paciente'
                            : preview.patientMatch.status === 'new'
                              ? 'Criar paciente'
                              : 'Revisar identidade'}
                      </PrimaryButton>
                    </div>
                    {identityReview && (
                      <div className="mt-4 rounded-lg border border-warning/40 bg-warning-soft p-4 text-sm" role="alert">
                        <p className="m-0 font-bold">Já existe paciente com a mesma data de nascimento e nome parecido. É a mesma pessoa?</p>
                        {identityReview.map((candidate) => (
                          <div key={candidate.caseId} className="mt-2 flex flex-wrap items-center gap-3">
                            <span>{candidate.name} · {candidate.caseId}</span>
                            <button className="rounded border border-border px-3 py-1 font-bold" disabled={busy} onClick={() => confirm({ action: 'existing', caseId: candidate.caseId })} type="button">Mesma pessoa: incorporar</button>
                          </div>
                        ))}
                        <button className="mt-3 rounded border border-border px-3 py-1 font-bold" disabled={busy} onClick={() => confirm({ action: 'new' })} type="button">Pessoa diferente: criar novo paciente</button>
                      </div>
                    )}
                  </div>
                )}
                {message && <p aria-live="assertive" className="mb-0 mt-3 whitespace-pre-wrap rounded-lg border border-danger/30 bg-danger-soft p-3 text-sm font-semibold text-danger">{message}</p>}
              </section>}
            </div>
)
}

// Claude Vision cost of this run (backend: extraction_notes.claude_usage, priced from the per-file API usage).
function ClaudeUsageCard({ notes }: { notes?: Record<string, unknown> }) {
  const usage = notes?.claude_usage as {
    model?: string
    mode?: string
    documents?: number
    input_tokens?: number
    output_tokens?: number
    cache_read_input_tokens?: number
    cache_creation_input_tokens?: number
    priced?: boolean
    cost_usd?: number
  } | undefined
  if (!usage) return null
  const tokens = (value?: number) => (value ?? 0).toLocaleString('pt-BR')
  const cost = usage.mode === 'fixture'
    ? 'US$ 0 (resposta gravada, sem chamada à API)'
    : usage.priced && typeof usage.cost_usd === 'number'
      ? `US$ ${usage.cost_usd.toLocaleString('pt-BR', { minimumFractionDigits: 4, maximumFractionDigits: 4 })}`
      : 'preço desconhecido para este modelo'
  const cached = (usage.cache_read_input_tokens ?? 0) + (usage.cache_creation_input_tokens ?? 0)
  return (
    <div className="mt-4 rounded-lg border border-border bg-surface p-4">
      <p className="m-0 text-xs font-bold uppercase tracking-wide text-primary">Custo do Claude Vision</p>
      <p className="mb-0 mt-1 text-2xl font-extrabold text-text-primary">{cost}</p>
      <p className="mb-0 mt-1 text-xs text-text-secondary">
        {usage.model} · {usage.documents ?? 0} documento(s) · {tokens(usage.input_tokens)} tokens de entrada · {tokens(usage.output_tokens)} tokens de saída
        {cached > 0 ? ` · ${tokens(cached)} tokens em cache` : ''}
      </p>
      <p className="mb-0 mt-1 text-xs text-text-secondary">Estimativa pelas tarifas públicas da API Anthropic; o valor faturado aparece no Console.</p>
    </div>
  )
}
