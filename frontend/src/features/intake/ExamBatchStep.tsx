import { examShortLabel, eyeLabel } from '../../shared/contracts/examCatalog'
import { hasNameConflict } from './examBatch'
import MissingExamCard from './MissingExamCard'
import PendingFileCard from './PendingFileCard'
import type { useIntakeWorkflow } from './useIntakeWorkflow'

/** Step 2: the files, the required exams still missing and the patient they are saved under. */
export default function ExamBatchStep({ intake }: { intake: ReturnType<typeof useIntakeWorkflow> }) {
  const { files, classifications, missing, patientName, readingName, nameError } = intake
  const disabled = intake.busy || intake.saving !== ''
  return (
    <div className="mt-4 rounded-xl border border-border bg-surface-muted p-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div>
          <span className="block text-[10px] font-bold uppercase tracking-[0.12em] text-primary">Etapa 2 · Conferir e salvar</span>
          <strong className="text-sm">Exames de {patientName.trim() || '…'}</strong>
        </div>
        <span
          className={`rounded-full px-2.5 py-1 text-xs font-bold ${missing.length ? 'bg-warning-soft text-warning' : 'bg-success-soft text-success'}`}
          title={missing.map(({ examType, eye }) => `${examShortLabel(examType)} ${eyeLabel(eye)}`).join(', ')}
        >
          {missing.length === 0 ? 'Obrigatórios recebidos' : missing.length === 1 ? 'Falta 1 exame obrigatório' : `Faltam ${missing.length} exames obrigatórios`}
        </span>
      </div>

      <label className="mt-3 block">
        <span className="mb-1.5 block text-xs font-bold text-text-muted">PACIENTE</span>
        {readingName ? (
          <div aria-busy="true" aria-label="Lendo o nome por OCR local" className="h-[42px] animate-pulse rounded-xl border border-border bg-surface" />
        ) : (
          <input
            aria-label="Nome do paciente"
            className="w-full rounded-xl border border-border bg-surface px-3 py-2.5 text-sm text-text-primary"
            disabled={disabled}
            maxLength={200}
            onChange={(event) => intake.setPatientName(event.target.value)}
            type="text"
            value={patientName}
          />
        )}
      </label>
      {readingName && <p className="mb-0 mt-1.5 text-xs text-text-secondary" role="status">Lendo o nome do paciente no exame…</p>}
      {nameError && !patientName.trim() && <p className="mb-0 mt-1.5 text-xs font-semibold text-warning" role="status">{nameError}</p>}
      {hasNameConflict(files.map(({ file }) => file.name)) && (
        <p className="mb-0 mt-3 rounded-lg border border-warning/30 bg-warning-soft p-3 text-xs font-semibold text-warning">
          Os arquivos têm nomes de pacientes diferentes ou sem nome. Confira o nome antes de salvar.
        </p>
      )}

      <ul className="mb-0 mt-4 grid gap-3 pl-0 sm:grid-cols-2 xl:grid-cols-3">
        {files.map((intakeFile) => (
          <PendingFileCard
            classification={classifications[intakeFile.sha256]}
            disabled={disabled}
            intakeFile={intakeFile}
            key={intakeFile.sha256}
            onChange={(change) => intake.setClassification(intakeFile.sha256, change)}
            onRemove={() => intake.removeFile(intakeFile.sha256)}
          />
        ))}
        {missing.map(({ examType, eye }) => (
          <MissingExamCard examType={examType} eye={eye} key={`missing-${examType}-${eye}`} />
        ))}
      </ul>
      {intake.inspectionError && <p className="mb-0 mt-3 text-xs font-semibold text-warning" role="status">{intake.inspectionError}</p>}
    </div>
  )
}
