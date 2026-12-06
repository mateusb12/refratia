import clsx from 'clsx'
import { Check } from 'lucide-react'
import { Eyebrow, StatusBadge } from '../../shared/ui'
import { CONDUTA, ENDOTHELIAL_MIN_CELLS_MM2, EXAM_WINDOW_MONTHS, FLOW_B, FLOW_B_RANGES, LASER, signed, TORIC_MIN_ASTIGMATISM_D, coma4mm, evaluateProtocol, type EyeDecision, type Step, type Tone } from '../protocol/protocolDecision'
import { FLOW_B_MIN_AGE, FLOW_C_MIN_AGE, MIN_PROTOCOL_AGE } from './clinicalFlow'
import { examEye, fieldNumber, fieldValue } from '../../shared/contracts/exam-contracts'
import { eyeLabel } from '../../shared/contracts/examCatalog'
import type { IntakeAnalysis } from '../../shared/contracts/patient-analysis'
import { formatNumber } from '../../shared/format'

function FlowConnector({
  variant,
  className,
}: {
  variant: 'straight' | 'to-left' | 'to-active' | 'to-center' | 'from-left' | 'from-right'
  className?: string
}) {
  const paths = {
    straight: 'M50 0 V48',
    'to-left': 'M50 0 V16 C50 21 48 24 44 24 H23 C19 24 17 27 17 32 V48',
    'to-active': 'M50 0 V16 C50 21 52 24 56 24 H77 C81 24 83 27 83 32 V48',
    'to-center': 'M83 0 V16 C83 21 81 24 77 24 H56 C52 24 50 27 50 32 V48',
    'from-left': 'M25 0 V16 C25 21 27 24 31 24 H44 C48 24 50 27 50 32 V48',

    'from-right': 'M75 0 V16 C75 21 73 24 69 24 H56 C52 24 50 27 50 32 V48',
  }
  const arrowheads = {
    straight: 'M49.25 39 L50 48 L50.75 39 L50 41 Z',
    'to-left': 'M16.25 39 L17 48 L17.75 39 L17 41 Z',
    'to-active': 'M82.25 39 L83 48 L83.75 39 L83 41 Z',
    'to-center': 'M49.25 39 L50 48 L50.75 39 L50 41 Z',
    'from-left': 'M49.25 39 L50 48 L50.75 39 L50 41 Z',
    'from-right': 'M49.25 39 L50 48 L50.75 39 L50 41 Z',
  }

  const renderSvg = (path: string, arrowhead: string, svgClassName?: string) => (
    <svg className={clsx('h-full w-full', svgClassName)} preserveAspectRatio="none" viewBox="0 0 100 48">
      <path d={path} fill="none" shapeRendering="geometricPrecision" stroke="currentColor" strokeLinecap="round" strokeWidth="1.7" vectorEffect="non-scaling-stroke" />
      <path d={arrowhead} fill="currentColor" />
    </svg>
  )

  return (
    <div aria-hidden="true" className={clsx('h-14 w-full text-primary', className)}>
      {variant === 'to-active' || variant === 'to-left' ? (
        <>
          {renderSvg(paths[variant], arrowheads[variant], 'max-[820px]:hidden')}
          {renderSvg(paths.straight, arrowheads.straight, 'hidden max-[820px]:block')}
        </>
      ) : renderSvg(paths[variant], arrowheads[variant])}
    </div>
  )
}

type KeratoconusEye = { eye: 'OD' | 'OS'; badD: unknown; artMax: unknown; tkc: string | null }

/** Rule 2.1 node, shared by every flow: TKC classified in any eye closes the cascade for the whole patient. */
function KeratoconusCard({ eyes, keratoconus, next }: { eyes: KeratoconusEye[]; keratoconus: ReturnType<typeof evaluateProtocol>['tkc']; next: string }) {
  const tkcStatus = keratoconus.status
  return (
    <article className="mx-auto max-w-[760px] rounded-xl border border-primary-border bg-surface p-5 shadow-sm">
      <div className="flex items-start justify-between gap-3">
        <div>
          <span className="text-xs font-bold tracking-[0.12em] text-primary">DECISÃO AVALIADA</span>
          <h3 className="mb-0 mt-1 text-[1.05rem] font-bold">Há ceratocone confirmado?</h3>
        </div>
        {tkcStatus === 'classified'
          ? <StatusBadge tone="warning">Sim</StatusBadge>
          : tkcStatus === 'not_classified'
            ? <StatusBadge tone="success"><Check size={12} /> Não</StatusBadge>
            : <StatusBadge tone="warning">Indeterminado — TKC não lido</StatusBadge>}
      </div>

      <div className="mt-4 grid grid-cols-2 gap-4 max-[640px]:grid-cols-1">
        {eyes.map(({ eye, badD, artMax, tkc }) => {
          const eyeStatus = keratoconus.eyes[eye]
          const suspicious = eyeStatus === 'classified'
          return (
            <div className="rounded-xl border border-border bg-surface-muted p-4" key={eye}>
              <div className="flex items-start justify-between gap-3">
                <strong className="text-base">{eyeLabel(eye)}</strong>
                <span
                  className={clsx(
                    'inline-flex rounded-full px-2.5 py-1 text-xs font-bold',
                    suspicious ? 'bg-warning-soft/60 text-warning' : 'bg-surface text-text-secondary',
                  )}
                >
                  {suspicious ? 'TKC classificado' : eyeStatus === 'not_classified' ? 'Sem TKC classificado' : 'TKC não lido'}
                </span>
              </div>

              <div className="mt-4 grid gap-3 text-sm">
                <div className="grid grid-cols-[88px_1fr] items-center gap-3">
                  <span className="text-text-muted">BAD-D</span>
                  <strong className="text-text-primary">{formatNumber(badD)}</strong>
                </div>

                <div className="grid grid-cols-[88px_1fr] items-center gap-3">
                  <span className="text-text-muted">ARTmax</span>
                  <strong className="text-text-primary">{formatNumber(artMax)} µm</strong>
                </div>

                <div className="grid grid-cols-[88px_1fr] items-center gap-3">
                  <span className="text-text-muted">TKC</span>
                  <strong className="text-text-primary">{keratoconus.eyes[eye] === 'classified' ? tkc : keratoconus.eyes[eye] === 'not_classified' ? 'não classificado como ceratocone' : 'não avaliado — exame pendente'}</strong>
                </div>
              </div>

              <div
                className={clsx(
                  'mt-4 rounded-lg px-3 py-2 text-sm font-semibold',
                  suspicious ? 'bg-warning-soft/40 text-warning' : 'bg-surface text-text-secondary',
                )}
              >
                {suspicious ? 'Ceratocone classificado (TKC)' : eyeStatus === 'not_classified' ? 'Não classificado como ceratocone' : 'Indeterminado — TKC não lido'}
              </div>
            </div>
          )
        })}
      </div>

      <p className="mb-0 mt-4 text-sm leading-relaxed text-text-secondary">
        {tkcStatus === 'classified'
          ? 'TKC classificado em pelo menos um olho: a regra 2.1 fecha a cascata para o paciente.'
          : tkcStatus === 'not_classified'
            ? 'Nenhum TKC classificado: a regra global não exclui a indicação.'
            : 'TKC não lido ou ilegível: ceratocone indeterminado (não equivale a "Não"). O rastreio da regra 2.1 não foi concluído; confira a tela do Pentacam.'}
      </p>

      <div className="mt-4 grid grid-cols-2 gap-4 max-[640px]:grid-cols-1">
        <div
          className={clsx('min-h-[120px] rounded-xl border p-4', tkcStatus === 'classified' ? 'border-danger/50 bg-danger-soft' : 'border-border bg-surface-muted')}
          title="Regra 2.1: TKC classificado encerra a cascata."
        >
          <span className={clsx('flex items-center gap-1 text-sm font-bold', tkcStatus === 'classified' ? 'text-danger' : 'text-text-secondary')}>
            {tkcStatus === 'classified' ? <><Check size={14} /> Sim · rota escolhida</> : 'Sim'}
          </span>
          <p className="mb-0 mt-2 text-sm leading-relaxed text-text-secondary">
            Cascata encerrada (regra 2.1); encaminhar a especialista em córnea.
          </p>
        </div>

        <div className={clsx('min-h-[120px] rounded-xl border p-4', tkcStatus === 'not_classified' ? 'border-success/40 bg-success-soft' : 'border-border bg-surface-muted')} data-testid="tkc-no-branch">
          <span className={clsx('flex items-center gap-1 text-sm font-bold', tkcStatus === 'not_classified' ? 'text-success' : 'text-text-secondary')}>
            {tkcStatus === 'not_classified' ? <><Check size={14} /> Não · rota escolhida</> : 'Não'}
          </span>
          <p className={clsx('mb-0 mt-2 font-semibold', tkcStatus === 'unknown' ? 'text-sm text-warning' : 'text-base text-text-primary')}>
            {tkcStatus === 'unknown'
              ? `Não confirmado: TKC não lido no ${eyes.filter(({ eye }) => keratoconus.eyes[eye] === 'unknown').map(({ eye }) => eyeLabel(eye)).join(' e ')}. Rastreio incompleto — as etapas seguintes não foram avaliadas.`
              : next}
          </p>
        </div>
      </div>
    </article>
  )
}

/**
 * Range bar: shaded bands are what the protocol accepts, the dot is the patient. One scale per bar.
 * ponytail: linear scale clamped at the ends; a value off the scale sits on the edge (its number is printed anyway).
 */
function RangeBar({ label, value, bands, min, max, ok, unit, rule }: { label: string; value: number; bands: [number, number][]; min: number; max: number; ok: boolean; unit: string; rule: string }) {
  const at = (v: number) => Math.min(100, Math.max(0, ((v - min) / (max - min)) * 100))
  return (
    <div>
      <div className="flex items-baseline justify-between gap-3 text-xs">
        <span className="font-semibold text-text-secondary">{label} <span className="font-normal text-text-muted">({rule})</span></span>
        <strong className={ok ? 'text-success' : 'text-danger'}>{formatNumber(value, { minimumFractionDigits: unit === 'D' ? 2 : 1, maximumFractionDigits: unit === 'D' ? 2 : 1, signDisplay: label.startsWith('SE') ? 'exceptZero' : 'auto' })} {unit}</strong>
      </div>
      <div className="relative mt-2 h-3 rounded-full bg-surface-muted">
        {bands.map(([lo, hi]) => (
          <div aria-hidden="true" className="absolute inset-y-0 rounded-full bg-success opacity-30" key={`${lo}-${hi}`} style={{ left: `${at(lo)}%`, width: `${at(hi) - at(lo)}%` }} />
        ))}
        <span aria-hidden="true" className={clsx('absolute top-1/2 h-4 w-4 -translate-x-1/2 -translate-y-1/2 rounded-full border-2 border-surface', ok ? 'bg-success' : 'bg-danger')} style={{ left: `${at(value)}%` }} />
      </div>
    </div>
  )
}

function Branch({ chosen, tone, title, text, children }: { chosen: boolean; tone: 'success' | 'warning'; title: string; text: string; children: React.ReactNode }) {
  return (
    <div className={clsx('min-h-[112px] rounded-lg border p-3 text-xs', chosen ? (tone === 'success' ? 'border-success/50 bg-success-soft' : 'border-warning/50 bg-warning-soft') : 'border-border bg-surface-muted text-text-muted')}>
      <span className={clsx('flex items-center gap-1 font-bold', chosen ? (tone === 'success' ? 'text-success' : 'text-warning') : 'text-text-secondary')}>
        {chosen && <Check size={13} />}{title}{chosen && ' · rota escolhida'}
      </span>
      <strong className="mt-2 block">{text}</strong>
      <span className="mt-1 block">{children}</span>
    </div>
  )
}

function DecisionNode({ title, rule, children }: { title: string; rule: React.ReactNode; children: React.ReactNode }) {
  return (
    <article className="mx-auto max-w-[760px] rounded-xl border border-primary-border bg-surface p-4 shadow-sm">
      <span className="text-xs font-bold tracking-[0.12em] text-primary">DECISÃO AVALIADA</span>
      <h3 className="mb-0 mt-1 text-base font-bold">{title}</h3>
      <p className="mb-0 mt-1 text-xs text-text-muted">{rule}</p>
      {children}
    </article>
  )
}

const signedD = (v: number) => formatNumber(v, { minimumFractionDigits: 2, maximumFractionDigits: 2, signDisplay: 'exceptZero' })

const plainD = (v: number) => `${v < 0 ? '−' : ''}${formatNumber(Math.abs(v))}`
const { hyperopic, myopic, astigmaticMaxCyl } = FLOW_B.customQ
const saida1Rule = `Presbyond: ${signed(FLOW_B.presbyond[0])} a ${signed(FLOW_B.presbyond[1])} D, incluindo emetropia. Custom-Q/PresbyLASIK: hipermetropia ${signed(hyperopic[0])} a ${signed(hyperopic[1])} D, miopia ${plainD(myopic[1])} a ${plainD(myopic[0])} D, miopia leve com astigmatismo até ${formatNumber(astigmaticMaxCyl, { minimumFractionDigits: 2 })} D, ou emetropia. Mais de uma faixa → as duas opções; nenhuma → “Fora da faixa de literatura”.`

/** Fluxo B (§6), node by node: refração → córnea apta? → Saída 1 (faixa refracional) / Saída 2 (ambulatório). */
function FlowBTree({ eyes }: { eyes: { eye: 'OD' | 'OS'; evaluated: EyeDecision }[] }) {
  const traces = eyes.map(({ eye, evaluated }) => ({ eye, evaluated, trace: evaluated.flowB }))
  const pendingText = (evaluated: EyeDecision) => evaluated.steps.at(-1)?.text.replace(/ → cascata deste olho para aqui$/, '') ?? 'não avaliado'
  const anyApt = traces.some(({ trace }) => trace?.cornea?.apt === true)
  const anyNotApt = traces.some(({ trace }) => trace?.cornea?.apt === false)
  const anyCornea = traces.some(({ trace }) => trace?.cornea)
  const stoppedBefore = (label: string) => <p className="mb-0 mt-3 text-sm font-semibold text-text-primary">Não avaliado — a cascata deste olho parou em {label}.</p>
  const L = LASER
  return (
    <>
      <FlowConnector variant="from-right" className="mx-auto max-w-[760px] max-[580px]:hidden" />
      <FlowConnector variant="straight" className="mx-auto hidden max-w-[760px] max-[580px]:block" />

      <DecisionNode title={`A refração está disponível e dentro da janela de ${EXAM_WINDOW_MONTHS} meses?`} rule="Refração de qualquer tipo (dinâmica, estática ou autorrefração) dá o SE da faixa refracional e a dioptria da ablação (seção 1). Ausente ou fora da janela → exame pendente (item 45).">
        <div className="mt-4 grid grid-cols-2 gap-3 max-[580px]:grid-cols-1">
          {traces.map(({ eye, evaluated, trace }) => trace?.refraction ? (
            <div className="rounded-xl border border-success/40 bg-success-soft/30 p-4" key={eye}>
              <div className="flex items-start justify-between gap-3">
                <span className="text-xs font-bold tracking-[0.12em] text-text-secondary">{eyeLabel(eye)}</span>
                <StatusBadge tone="success"><Check size={12} /> Disponível</StatusBadge>
              </div>
              <strong className="mt-2 block font-display text-xl">SE {signedD(trace.refraction.se)} D</strong>
              <p className="mb-0 mt-1 text-xs text-text-secondary">esfera {signedD(trace.refraction.sph)} · cilindro {signedD(trace.refraction.cyl)}{trace.refraction.source ? ` · ${trace.refraction.source}` : ''}</p>
            </div>
          ) : (
            <div className="rounded-xl border border-warning/50 bg-warning-soft/40 p-4" key={eye}>
              <div className="flex items-start justify-between gap-3">
                <span className="text-xs font-bold tracking-[0.12em] text-text-secondary">{eyeLabel(eye)}</span>
                <StatusBadge tone="warning">Exame pendente</StatusBadge>
              </div>
              <p className="mb-0 mt-3 text-sm font-semibold text-text-primary">{pendingText(evaluated)}</p>
            </div>
          ))}
        </div>
      </DecisionNode>

      <FlowConnector variant="straight" className="mx-auto max-w-[760px]" />

      <DecisionNode title="A córnea é apta para o perfil presbiópico?" rule={<>Mesmos critérios da Etapa 4 do Fluxo A: LER ≥ {L.ler} µm, PTA ≤ {L.pta} % e K_final entre {L.kMin} e {L.kMax} D (flap {L.flapUm} µm, ΔK {formatNumber(L.dkLasik, { minimumFractionDigits: 3 })}). A ablação soma {signed(L.presbyAddD)} D do alvo de perto nos dois olhos (item 45). Reprovação só por PTA → recálculo com zona óptica de {formatNumber(L.ozReduced, { minimumFractionDigits: 1 })} mm.</>}>
        <div className="mt-4 grid grid-cols-2 gap-3 max-[580px]:grid-cols-1">
          {traces.map(({ eye, evaluated, trace }) => {
            const c = trace?.cornea
            if (!c) {
              return (
                <div className="rounded-xl border border-border bg-surface-muted p-4" key={eye}>
                  <span className="text-xs font-bold tracking-[0.12em] text-text-secondary">{eyeLabel(eye)}</span>
                  {trace?.refraction ? <p className="mb-0 mt-3 text-sm font-semibold text-text-primary">{pendingText(evaluated)}</p> : stoppedBefore('refração')}
                </div>
              )
            }
            return (
              <div className={clsx('rounded-xl border p-4', c.apt ? 'border-success/40 bg-success-soft/30' : 'border-danger/40 bg-danger-soft/30')} data-testid={`cornea-${eye}`} key={eye}>
                <div className="flex items-start justify-between gap-3">
                  <span className="text-xs font-bold tracking-[0.12em] text-text-secondary">{eyeLabel(eye)}</span>
                  <StatusBadge tone={c.apt ? 'success' : 'warning'}>{c.apt ? 'Apta' : 'Não apta'}</StatusBadge>
                </div>
                <p className="mb-0 mt-2 text-xs text-text-secondary">Km {formatNumber(c.km, { minimumFractionDigits: 2, maximumFractionDigits: 2 })} D · paquimetria {formatNumber(c.pachy)} µm · ablação sobre {formatNumber(c.diopters, { minimumFractionDigits: 2, maximumFractionDigits: 2 })} D{c.oz !== L.oz ? ` · zona óptica ${formatNumber(L.ozReduced, { minimumFractionDigits: 1 })} mm` : ''}</p>
                <div className="mt-4 grid gap-4">
                  <RangeBar label="LER" rule={`≥ ${L.ler} µm`} value={c.ler} bands={[[L.ler, Math.max(c.ler, c.pachy)]]} min={0} max={Math.max(c.pachy, c.ler)} ok={c.lerOk} unit="µm" />
                  <RangeBar label="PTA" rule={`≤ ${L.pta} %`} value={c.pta} bands={[[0, L.pta]]} min={0} max={Math.max(60, c.pta)} ok={c.ptaOk} unit="%" />
                  <RangeBar label="K_final" rule={`${L.kMin}–${L.kMax} D`} value={c.k} bands={[[L.kMin, L.kMax]]} min={30} max={52} ok={c.kOk} unit="D" />
                </div>
              </div>
            )
          })}
        </div>
        {anyCornea && (
          <div className="mt-4 grid grid-cols-2 gap-3 max-[580px]:grid-cols-1">
            <Branch chosen={anyApt} tone="success" title="Sim" text="Saída 1 — córnea apta">Tratamento corneano de presbiopia, conforme a faixa refracional.</Branch>
            <Branch chosen={anyNotApt} tone="warning" title="Não" text="Saída 2 — córnea não apta">Encaminhamento ao ambulatório do cirurgião (implante multifocal a considerar presencialmente).</Branch>
          </div>
        )}
      </DecisionNode>

      {anyApt && (
        <>
          <FlowConnector variant={anyNotApt ? 'straight' : 'from-left'} className="mx-auto max-w-[760px] max-[580px]:hidden" />
          <FlowConnector variant="straight" className="mx-auto hidden max-w-[760px] max-[580px]:block" />
          <DecisionNode title="Saída 1 · Em qual faixa refracional o SE cai?" rule={saida1Rule}>
            <div className="mt-4 grid grid-cols-2 gap-3 max-[580px]:grid-cols-1">
              {traces.map(({ eye, evaluated, trace }) => {
                if (!trace?.cornea?.apt || !trace.range || !trace.refraction) {
                  return (
                    <div className="rounded-xl border border-border bg-surface-muted p-4" key={eye}>
                      <span className="text-xs font-bold tracking-[0.12em] text-text-secondary">{eyeLabel(eye)}</span>
                      <p className="mb-0 mt-3 text-sm font-semibold text-text-primary">{trace?.cornea ? 'Saída 2 — encaminhamento ao ambulatório do cirurgião.' : `Não avaliado — ${pendingText(evaluated)}.`}</p>
                    </div>
                  )
                }
                const se = trace.refraction.se
                return (
                  <div className={clsx('rounded-xl border p-4', toneSoftCard[evaluated.tone])} data-testid={`faixa-${eye}`} key={eye}>
                    <span className="text-xs font-bold tracking-[0.12em] text-text-secondary">{eyeLabel(eye)}</span>
                    <div className="mt-3 grid gap-4">
                      <RangeBar label="SE · Presbyond" rule={trace.range.presbyond ? 'dentro' : 'fora'} value={se} bands={FLOW_B_RANGES.presbyond} min={-10} max={7} ok={trace.range.presbyond} unit="D" />
                      <RangeBar label="SE · Custom-Q/PresbyLASIK" rule={trace.range.customQ ? 'dentro' : 'fora'} value={se} bands={FLOW_B_RANGES.customQ} min={-10} max={7} ok={trace.range.customQ} unit="D" />
                    </div>
                    <div className={clsx('mt-4 rounded-lg px-3 py-2 text-xs font-semibold', toneChip[evaluated.tone])}>{evaluated.conduta}</div>
                  </div>
                )
              })}
            </div>
          </DecisionNode>
        </>
      )}
      {!anyApt && anyNotApt && (
        <>
          <FlowConnector variant="from-right" className="mx-auto max-w-[760px] max-[580px]:hidden" />
          <FlowConnector variant="straight" className="mx-auto hidden max-w-[760px] max-[580px]:block" />
          <div className="mx-auto max-w-[760px] rounded-xl border border-warning/50 bg-warning-soft p-4">
            <span className="text-xs font-bold tracking-[0.12em] text-warning">SAÍDA 2 · CÓRNEA NÃO APTA</span>
            <p className="mb-0 mt-2 text-sm leading-relaxed text-text-primary">Encaminhamento ao ambulatório do cirurgião. Lente fácica e anel não corrigem a presbiopia e não são sugeridos neste fluxo; o implante multifocal fica para a avaliação presencial.</p>
          </div>
        </>
      )}
    </>
  )
}

/** Checkpoints of each flow that rule 2.1 leaves unevaluated (drawn struck-through so the stop is visible). */
const SKIPPED_BY_RULE_21: Record<'A' | 'B' | 'C' | 'none', string[]> = {
  A: ['Faixa dióptrica', 'LASIK e PRK (LER, PTA, K_final)', 'Lente fácica', 'Anel estromal + PRK'],
  B: [`Refração na janela de ${EXAM_WINDOW_MONTHS} meses`, 'Córnea apta? (LER, PTA, K_final)', 'Saída 1 — faixa refracional (Presbyond, Custom-Q/PresbyLASIK)', 'Saída 2 — ambulatório do cirurgião'],
  C: ['Ponto de corte endotelial', 'Toricidade da LIO (astigmatismo da biometria)'],
  none: ['Escolha do fluxo pela idade (idade não determinada)'],
}

/** Rule 2.1 fired: trigger → cascade terminated → final disposition, drawn from decision.rule21 and the eyes' conduta. */
function Rule21Path({ decision }: { decision: ReturnType<typeof evaluateProtocol> }) {
  const flowKey = decision.flow === 'A' || decision.flow === 'B' || decision.flow === 'C' ? decision.flow : 'none'
  const untriggered = (['OD', 'OS'] as const).filter((eye) => !decision.rule21.some((t) => t.eye === eye))
  return (
    <div data-testid="rule21-path">
      <FlowConnector variant="from-left" className="mx-auto max-w-[760px]" />
      <article className="mx-auto max-w-[760px] rounded-xl border border-danger/50 bg-danger-soft p-4">
        <span className="text-xs font-bold tracking-[0.12em] text-danger">REGRA 2.1 DISPARADA · REGRA GLOBAL</span>
        <h3 className="mb-0 mt-1 text-base font-bold">TKC classificado no Pentacam</h3>
        <p className="mb-0 mt-1 text-xs text-text-secondary">Regra: TKC “Poss.” ou KC1 a KC4 em qualquer olho encerra a cascata do paciente inteiro, em qualquer fluxo.</p>
        <ul className="mb-0 mt-3 grid list-none gap-2 p-0 text-sm">
          {decision.rule21.map(({ eye, tkc }) => (
            <li className="rounded-lg border border-danger/40 bg-surface px-3 py-2" data-testid={`rule21-trigger-${eye}`} key={eye}>
              <strong>{eyeLabel(eye)}</strong> · TKC impresso: <strong className="text-danger">{tkc}</strong>
            </li>
          ))}
        </ul>
      </article>

      <FlowConnector variant="straight" />
      <article className="mx-auto max-w-[760px] rounded-xl border border-border bg-surface-muted p-4">
        <span className="text-xs font-bold tracking-[0.12em] text-text-secondary">CASCATA ENCERRADA · AMBOS OS OLHOS</span>
        <p className="mb-0 mt-2 text-sm leading-relaxed text-text-primary">
          A regra 2.1 vem antes de qualquer checkpoint do fluxo{decision.flow && decision.flow !== 'out_of_scope' ? ` ${decision.flow}` : ''}. Por isso as etapas abaixo não foram avaliadas
          {untriggered.length > 0 && <> — nem no {untriggered.map(eyeLabel).join(' e ')}, sem TKC classificado</>}.
        </p>
        <ul className="mb-0 mt-3 grid list-none gap-1 p-0 text-xs text-text-muted" data-testid="rule21-skipped">
          {SKIPPED_BY_RULE_21[flowKey].map((step) => (
            <li key={step}><span className="line-through">{step}</span> · não avaliado</li>
          ))}
        </ul>
      </article>

      <FlowConnector variant="straight" />
      <article className="mx-auto max-w-[760px] rounded-xl border border-warning/50 bg-warning-soft p-4">
        <span className="text-xs font-bold tracking-[0.12em] text-warning">DISPOSIÇÃO FINAL DO PROTOCOLO · AO</span>
        <div className="mt-3 grid grid-cols-2 gap-3 max-[580px]:grid-cols-1">
          {(['OD', 'OS'] as const).map((eye) => (
            <div className="rounded-lg border border-warning/40 bg-surface px-3 py-2 text-sm" key={eye}>
              <span className="text-xs font-bold text-text-secondary">{eyeLabel(eye)}</span>
              <strong className="mt-1 block text-text-primary">{decision.eyes[eye].conduta}</strong>
            </div>
          ))}
        </div>
        <p className="mb-0 mt-3 text-xs leading-relaxed text-text-secondary">
          Disposição do protocolo, não diagnóstico definitivo nem indicação cirúrgica: o TKC é exibido como impresso pelo Pentacam; a confirmação diagnóstica e a conduta ficam com o especialista em córnea. Nenhuma cirurgia é indicada automaticamente.
        </p>
      </article>
    </div>
  )
}

const toneCard: Record<Tone, string> = {
  green: 'border-success/40 bg-success-soft',
  yellow: 'border-warning/50 bg-warning-soft',
  red: 'border-danger/50 bg-danger-soft',
  gray: 'border-border bg-surface-muted',
}
const toneSoftCard: Record<Tone, string> = {
  green: 'border-success/40 bg-success-soft/30',
  yellow: 'border-warning/50 bg-warning-soft/30',
  red: 'border-danger/50 bg-danger-soft/30',
  gray: 'border-border bg-surface-muted',
}
const toneChip: Record<Tone, string> = {
  green: 'bg-success-soft text-success',
  yellow: 'bg-warning-soft text-warning',
  red: 'bg-danger-soft text-danger',
  gray: 'bg-surface text-text-secondary',
}

/** Fluxo A (§5) checkpoints, in cascade order; each eye's evaluator steps are placed under the checkpoint their rule names. */
const FLOW_A_STAGES = [
  { id: '1', title: 'Faixa dióptrica (Etapa 1)', match: /^Etapa 1\b/ },
  { id: '4-5', title: 'LASIK e PRK — LER, PTA, K_final (Etapas 4/5)', match: /^Etapas? [45]\b(?!A)/ },
  { id: '5A', title: 'Alerta de qualidade visual noturna (Etapa 5A)', match: /^Etapa 5A\b/ },
  { id: '6', title: 'Lente fácica (Etapa 6)', match: /^Etapa 6\b/ },
  { id: '7', title: 'Anel estromal + PRK (Etapa 7)', match: /^Etapa 7\b/ },
]
const outcomeCell: Record<Step['outcome'], { card: string; badge: 'success' | 'warning'; label: string }> = {
  ok: { card: 'border-success/40 bg-success-soft/30', badge: 'success', label: 'Atende' },
  info: { card: 'border-primary-border bg-surface', badge: 'success', label: 'Avaliado' },
  warn: { card: 'border-warning/50 bg-warning-soft/30', badge: 'warning', label: 'Atende com alerta' },
  fail: { card: 'border-danger/40 bg-danger-soft/30', badge: 'warning', label: 'Não atende' },
  pending: { card: 'border-warning/50 bg-warning-soft/40', badge: 'warning', label: 'Exame pendente' },
}

/** Fluxo A drawn from the evaluator's own steps: evaluated, skipped (cascade went past it) and not reached (cascade ended before it), per eye. */
function FlowATree({ eyes }: { eyes: { eye: 'OD' | 'OS'; evaluated: EyeDecision }[] }) {
  const stageOf = (rule: string) => FLOW_A_STAGES.findIndex(({ match }) => match.test(rule))
  const lastStage = Object.fromEntries(eyes.map(({ eye, evaluated }) => [eye, Math.max(-1, ...evaluated.steps.map((s) => stageOf(s.rule)))]))
  return (
    <div data-testid="flowA-tree">
      {FLOW_A_STAGES.map((stage, index) => (
        <div key={stage.id}>
          <FlowConnector variant="straight" className="mx-auto max-w-[760px]" />
          <DecisionNode title={stage.title} rule="Etapa do Fluxo A (seção 5), avaliada olho a olho com os dados do exame.">
            <div className="mt-4 grid grid-cols-2 gap-3 max-[580px]:grid-cols-1">
              {eyes.map(({ eye, evaluated }) => {
                const steps = evaluated.steps.filter((s) => stageOf(s.rule) === index)
                const last = lastStage[eye]
                if (steps.length === 0) {
                  const ended = evaluated.steps.at(-1)
                  const state = index > last ? 'not_reached' : 'skipped'
                  return (
                    <div className="rounded-xl border border-border bg-surface-muted p-4 text-text-muted" data-state={state} data-testid={`flowA-${stage.id}-${eye}`} key={eye}>
                      <span className="text-xs font-bold tracking-[0.12em] text-text-secondary">{eyeLabel(eye)}</span>
                      <p className="mb-0 mt-3 text-sm font-semibold">
                        {state === 'skipped'
                          ? 'Não aplicada — a cascata deste olho seguiu sem esta etapa.'
                          : ended?.outcome === 'pending'
                            ? `Não avaliado — a cascata deste olho parou em ${FLOW_A_STAGES[last]?.title ?? 'etapa anterior'} (exame pendente).`
                            : `Não avaliado — a conduta deste olho foi definida em ${FLOW_A_STAGES[last]?.title ?? 'etapa anterior'}.`}
                      </p>
                    </div>
                  )
                }
                const worst = (['pending', 'fail', 'warn', 'ok', 'info'] as const).find((o) => steps.some((s) => s.outcome === o)) ?? 'info'
                return (
                  <div className={clsx('rounded-xl border p-4', outcomeCell[worst].card)} data-state={worst} data-testid={`flowA-${stage.id}-${eye}`} key={eye}>
                    <div className="flex items-start justify-between gap-3">
                      <span className="text-xs font-bold tracking-[0.12em] text-text-secondary">{eyeLabel(eye)}</span>
                      <StatusBadge tone={outcomeCell[worst].badge}>{worst === 'ok' && <Check size={12} />} {outcomeCell[worst].label}</StatusBadge>
                    </div>
                    <ul className="mb-0 mt-3 grid list-none gap-2 p-0 text-xs leading-relaxed text-text-secondary">
                      {steps.map((step, i) => (
                        <li key={i}><strong className="text-text-primary">{step.rule}</strong> · {step.text}</li>
                      ))}
                    </ul>
                  </div>
                )
              })}
            </div>
          </DecisionNode>
        </div>
      ))}
      <FlowConnector variant="straight" className="mx-auto max-w-[760px]" />
      <article className="mx-auto max-w-[760px] rounded-xl border border-primary-border bg-surface p-4">
        <span className="text-xs font-bold tracking-[0.12em] text-primary">RESULTADO DO FLUXO A · POR OLHO</span>
        <div className="mt-3 grid grid-cols-2 gap-3 max-[580px]:grid-cols-1">
          {eyes.map(({ eye, evaluated }) => (
            <div className={clsx('rounded-lg px-3 py-2 text-sm font-semibold', toneChip[evaluated.tone])} data-testid={`flowA-result-${eye}`} key={eye}>
              {eyeLabel(eye)} · {evaluated.conduta}
            </div>
          ))}
        </div>
        <p className="mb-0 mt-3 text-xs leading-relaxed text-text-secondary">
          Esta tela ainda não emite as observações informativas de vias de laser duplas, registro de coma, PNS, Z40 e evidência do anel. Elas não alteram a conduta.
        </p>
      </article>
    </div>
  )
}

const P = 'pentacam_corneal_tomography'

export default function ProtocolDecisionFlow({ data }: { data: IntakeAnalysis }) {
  const decision = evaluateProtocol(data)
  const eyes = (['OD', 'OS'] as const).map((eye) => {
    const pentacam = examEye(data, P, eye)
    const coma = Number.parseFloat(String(fieldValue(pentacam, P, 'coma')))
    const tkc = fieldValue(pentacam, P, 'tkc')
    const coma4 = coma4mm(pentacam)
    const evaluated = decision.eyes[eye]

    return {
      eye,
      evaluated,
      astigmatism: evaluated.astigmatism.value ?? Number.NaN,
      astigmatismKnown: evaluated.astigmatism.status === 'aprovado',
      endothelialDensity: evaluated.endothelium.value ?? Number.NaN,
      endotheliumPending: evaluated.endothelium.status === 'pendente' || evaluated.endothelium.status === 'nao_avaliado',
      coma,
      coma4,
      badD: fieldNumber(pentacam, P, 'bad_d'),
      artMax: fieldNumber(pentacam, P, 'art_max'),
      tkc: typeof tkc === 'string' ? tkc : null,
      z40: fieldNumber(pentacam, P, 'z40'),
    }
  })

  const { age, flow } = decision
  const flowNotice = flow === 'out_of_scope'
    ? `Fora do escopo do protocolo (menor de ${MIN_PROTOCOL_AGE} anos). Nenhum fluxo se aplica.`
    : decision.state === 'screening_incomplete' && (flow === 'A' || flow === 'B')
      ? `TKC não lido em pelo menos um olho: o rastreio de ceratocone (regra 2.1) não foi concluído, e o protocolo não presume rastreio normal. A cascata do Fluxo ${flow} para aqui; nenhuma cirurgia é indicada até conferir a tela do Pentacam.`
      : 'Idade não determinada: revise a identidade e a data do exame Pentacam. Nenhum fluxo foi escolhido.'
  const ageText = age === null ? 'Paciente com idade não informada' : `Paciente com ${age} anos`
  const keratoconus = decision.tkc
  const tkcStatus = keratoconus.status

  const hasEndothelialAlert = eyes.some(({ evaluated }) => evaluated.endothelium.status === 'condiciona_conduta')
  const hasEndothelialPending = eyes.some(({ endotheliumPending }) => endotheliumPending)
  // an eye pending at the endothelial checkpoint never reaches the toric one (its toric value is not used)
  const toricEyes = eyes.filter(({ endotheliumPending }) => !endotheliumPending)
  const hasToricNeed = toricEyes.some(({ evaluated }) => evaluated.toric === true)
  const hasToricUnknown = toricEyes.some(({ evaluated }) => evaluated.toric === null)
  const toricNo = toricEyes.length > 0 && !hasToricNeed && !hasToricUnknown
  const sent = (key: string) => Boolean((data.exams as Record<string, { source?: unknown[] } | undefined>)[key]?.source?.length)
  const ocrSent = sent('oct_retina')
  const retinographySent = sent('fundus_retinography')

  return (
    <section className="mt-5 rounded-2xl border border-border bg-surface p-6 shadow-sm max-[580px]:p-4">
      <Eyebrow>ETAPA 4 · COMO O PROTOCOLO CHEGOU À INDICAÇÃO</Eyebrow>
      <div className="mt-1 flex items-start justify-between gap-4 max-[820px]:flex-col">
        <div>
          <h2 className="m-0 font-display text-2xl tracking-[-0.03em]">Acompanhe a decisão, passo a passo</h2>
          <p className="mb-0 mt-2 max-w-[760px] text-sm leading-relaxed text-text-secondary">
            Cada etapa mostra a pergunta do protocolo, o dado usado e o efeito na recomendação.
          </p>
        </div>
      </div>

      <div aria-label="Fluxograma da decisão do protocolo" className="mt-6">
        <div className="mx-auto max-w-[760px] rounded-xl border border-primary bg-primary-soft p-4">
          <span className="text-xs font-bold tracking-[0.12em] text-primary">INÍCIO</span>
          <strong className="mt-1 block text-base">
            {age === null ? 'Idade: não informada' : `Idade: ${age} anos`} → {flow === 'out_of_scope' ? 'fora do escopo do protocolo' : flow ? `o protocolo escolhe o Fluxo ${flow}` : 'nenhum fluxo escolhido'}
          </strong>
          {flow === 'C' && <span className="mt-1 block text-xs text-text-secondary">Regra: a partir de {FLOW_C_MIN_AGE} anos, LASIK e PRK não entram na cascata.</span>}
        </div>

        {/* Points at the chosen flow's column (A left, B center, C right). */}
        {flow === 'A' || flow === 'B' || flow === 'C'
          ? <FlowConnector variant={flow === 'A' ? 'to-left' : flow === 'B' ? 'straight' : 'to-active'} />
          : <div className="h-6" />}

        <div className="grid grid-cols-3 gap-3 max-[820px]:grid-cols-1">
          {[
            { id: 'A', title: 'Córnea ou lente fácica', minAge: MIN_PROTOCOL_AGE, maxAge: FLOW_B_MIN_AGE - 1 },
            { id: 'B', title: 'Presbiopia', minAge: FLOW_B_MIN_AGE, maxAge: FLOW_C_MIN_AGE - 1 },
          ].map((card) => (
            <article className="min-h-[190px] rounded-xl border border-border bg-surface-muted p-4 text-text-muted" key={card.id} title={`Aplicável a pacientes de ${card.minAge} a ${card.maxAge} anos.`}>
              <span className="text-xs font-bold tracking-[0.12em]">FLUXO {card.id}</span>
              <h3 className="mb-0 mt-1 text-base font-bold">{card.title}</h3>

              <div className="mt-3 grid gap-2">
                <div className="rounded-lg border border-border bg-surface/60 px-3 py-2">
                  <span className="block text-[10px] font-bold uppercase tracking-[0.10em] text-text-muted">
                    Regra do fluxo
                  </span>
                  <strong className="mt-1 block text-sm text-text-secondary">
                    Idade entre {card.minAge} e {card.maxAge} anos
                  </strong>
                </div>

                {flow === card.id ? (
                  <div className="rounded-lg bg-success-soft px-3 py-2">
                    <span className="block text-[10px] font-bold uppercase tracking-[0.10em] text-success">ROTA ATIVA · FLUXO {card.id}</span>
                    <strong className="mt-1 block text-sm text-text-primary">{ageText}</strong>
                  </div>
                ) : (
                  <div className="rounded-lg bg-warning-soft/40 px-3 py-2">
                    <span className="block text-[10px] font-bold uppercase tracking-[0.10em] text-warning">Não escolhido</span>
                    <strong className="mt-1 block text-sm text-text-primary">{ageText}</strong>
                  </div>
                )}
              </div>
            </article>
          ))}

          <article className={clsx('min-h-[134px] rounded-xl border p-4', flow === 'C' ? 'border-success/40 bg-success-soft shadow-sm' : 'border-border bg-surface-muted text-text-muted')}>
            <div className="flex items-start justify-between gap-3">
              <div>
                <span className={clsx('text-xs font-bold tracking-[0.12em]', flow === 'C' && 'text-success')}>{flow === 'C' ? 'ROTA ATIVA · FLUXO C' : 'FLUXO C'}</span>
                <h3 className="mb-0 mt-1 text-base font-bold">LIO multifocal ou EDOF</h3>
              </div>
              {flow === 'C' && <StatusBadge tone="success"><Check size={12} /> Selecionado</StatusBadge>}
            </div>
            <div className="mt-3 rounded-lg border border-border bg-surface/60 px-3 py-2">
              <span className="block text-[10px] font-bold uppercase tracking-[0.10em] text-text-muted">Regra do fluxo</span>
              <strong className="mt-1 block text-sm text-text-secondary">Idade a partir de {FLOW_C_MIN_AGE} anos</strong>
            </div>
            {flow === 'C'
              ? <p className="mb-0 mt-2 text-xs leading-relaxed text-text-secondary">A idade define a categoria da indicação. A escolha entre multifocal e EDOF fica com o cirurgião.</p>
              : <p className="mb-0 mt-2 text-xs font-bold text-warning">Não escolhido · {ageText}</p>}
          </article>
        </div>

        {flow !== 'C' && decision.state !== 'no_flow' && decision.state !== 'out_of_scope' && (
          <>
            <FlowConnector variant={flow === 'A' ? 'from-left' : 'straight'} />
            <KeratoconusCard eyes={eyes} keratoconus={keratoconus} next={flow === 'B' ? 'Seguir para a aptidão da córnea' : flow === 'A' ? 'Seguir para a faixa dióptrica' : 'Seguir para o fluxo da idade'} />
            {decision.state === 'evaluated' && (flow === 'A' ? <FlowATree eyes={eyes} /> : <FlowBTree eyes={eyes} />)}
            {decision.state === 'keratoconus' && <Rule21Path decision={decision} />}
          </>
        )}
        {flow !== 'C' && decision.state !== 'evaluated' && decision.state !== 'keratoconus' && (
          <div className="mx-auto mt-6 max-w-[760px] rounded-xl border border-warning/50 bg-warning-soft p-5" role="status">
            <span className="text-xs font-bold tracking-[0.12em] text-warning">SEM RECOMENDAÇÃO AUTOMÁTICA</span>
            <p className="mb-0 mt-2 text-sm leading-relaxed text-text-primary">{flowNotice}</p>
          </div>
        )}
        {flow === 'C' && (
<>
        <FlowConnector variant="to-center" className="max-[820px]:hidden" />
        <FlowConnector variant="straight" className="hidden max-[820px]:block" />

        <KeratoconusCard eyes={eyes} keratoconus={keratoconus} next="Seguir para a escolha da lente" />

        {tkcStatus === 'not_classified' && (
<>
        <FlowConnector
          variant="from-right"
          className="mx-auto max-w-[760px] max-[580px]:hidden"
        />
        <FlowConnector
          variant="straight"
          className="mx-auto hidden max-w-[760px] max-[580px]:block"
        />

        <div className="mx-auto max-w-[760px] rounded-xl border border-primary-border bg-surface p-4">
          <span className="text-xs font-bold tracking-[0.12em] text-primary">DECISÃO AVALIADA</span>
          <h3 className="mb-0 mt-1 text-base font-bold">Algum olho está abaixo do ponto de corte endotelial?</h3>
          <p className="mb-0 mt-1 text-xs text-text-muted">
            Regra: densidade celular &lt; {ENDOTHELIAL_MIN_CELLS_MM2.toLocaleString('pt-BR')} células/mm² → conduta do olho condicionada (“a considerar após avaliação endotelial”). Microscopia ausente, ilegível ou fora da janela de 4 meses → exame pendente.
          </p>

          <div className="mt-4 grid grid-cols-2 gap-3 max-[580px]:grid-cols-1">
            {eyes.map(({ eye, endothelialDensity, endotheliumPending, evaluated }) => {
              if (endotheliumPending) {
                return (
                  <div className="rounded-xl border border-warning/50 bg-warning-soft/40 p-4" data-testid={`endothelium-${eye}`} key={eye}>
                    <div className="flex items-start justify-between gap-3">
                      <span className="text-xs font-bold tracking-[0.12em] text-text-secondary">{eyeLabel(eye)}</span>
                      <StatusBadge tone="warning">Exame pendente</StatusBadge>
                    </div>
                    <p className="mb-0 mt-3 text-sm font-semibold text-text-primary">{evaluated.endothelium.text}</p>
                  </div>
                )
              }
              const belowCutoff = evaluated.endothelium.status === 'condiciona_conduta'
              const scaleMax = Math.max(
                ENDOTHELIAL_MIN_CELLS_MM2 * 1.5,
                ...eyes.map(({ endothelialDensity: density }) => density).filter(Number.isFinite),
              )
              const cutoffWidth = (ENDOTHELIAL_MIN_CELLS_MM2 / scaleMax) * 100
              const patientWidth = (endothelialDensity / scaleMax) * 100
              const distanceFromCutoff = Math.abs(endothelialDensity - ENDOTHELIAL_MIN_CELLS_MM2)

              return (
                <div
                  className={clsx(
                    'rounded-xl border p-4',
                    belowCutoff
                      ? 'border-warning/40 bg-warning-soft/30'
                      : 'border-success/40 bg-success-soft/30',
                  )}
                  data-testid={`endothelium-${eye}`}
                  key={eye}
                >
                  <div className="flex items-start justify-between gap-3">
                    <div>
                      <span className="text-xs font-bold tracking-[0.12em] text-text-secondary">
                        {eyeLabel(eye)}
                      </span>
                      <strong className="mt-1 block font-display text-xl">
                        {formatNumber(endothelialDensity)} células/mm²
                      </strong>
                    </div>

                    <StatusBadge tone={belowCutoff ? 'warning' : 'success'}>
                      {belowCutoff ? 'Abaixo do corte' : 'Acima do corte'}
                    </StatusBadge>
                  </div>

                  <div className="mt-5 grid gap-4">
                    <div>
                      <div className="flex items-baseline justify-between gap-3">
                        <span className="text-xs font-semibold text-text-secondary">
                          Ponto de corte
                        </span>
                        <strong className="text-xs text-text-primary">
                          {ENDOTHELIAL_MIN_CELLS_MM2.toLocaleString('pt-BR')}
                        </strong>
                      </div>

                      <div className="relative mt-2 h-3 overflow-hidden rounded-full bg-surface-muted">
                        <div
                          className="h-full rounded-full bg-primary"
                          style={{ width: `${cutoffWidth}%` }}
                        />
                        <span
                          aria-hidden="true"
                          className="absolute inset-y-0 w-0.5 bg-text-primary/70"
                          style={{ left: `calc(${cutoffWidth}% - 1px)` }}
                        />
                      </div>
                    </div>

                    <div>
                      <div className="flex items-baseline justify-between gap-3">
                        <span className="text-xs font-semibold text-text-secondary">
                          Paciente
                        </span>
                        <strong className={clsx(
                          'text-xs',
                          belowCutoff ? 'text-warning' : 'text-success',
                        )}>
                          {formatNumber(endothelialDensity)}
                        </strong>
                      </div>

                      <div className="relative mt-2 h-3 overflow-hidden rounded-full bg-surface-muted">
                        <div
                          className={clsx(
                            'h-full rounded-full',
                            belowCutoff ? 'bg-warning' : 'bg-primary',
                          )}
                          style={{ width: `${belowCutoff ? patientWidth : Math.min(patientWidth, cutoffWidth)}%` }}
                        />
                        {!belowCutoff && patientWidth > cutoffWidth && (
                          <div
                            aria-hidden="true"
                            className="absolute inset-y-0 rounded-r-full bg-warning"
                            style={{
                              left: `${cutoffWidth}%`,
                              width: `${patientWidth - cutoffWidth}%`,
                            }}
                          />
                        )}
                        <span
                          aria-hidden="true"
                          className="absolute inset-y-0 w-0.5 bg-text-primary/70"
                          style={{ left: `calc(${cutoffWidth}% - 1px)` }}
                        />
                      </div>
                    </div>
                  </div>

                  <div className={clsx(
                    'mt-4 rounded-lg px-3 py-2 text-xs font-semibold',
                    belowCutoff
                      ? 'bg-warning-soft text-warning'
                      : 'bg-success-soft text-success',
                  )}>
                    {belowCutoff
                      ? `${formatNumber(distanceFromCutoff)} células/mm² abaixo do corte`
                      : `${formatNumber(distanceFromCutoff)} células/mm² acima do corte`}
                  </div>
                </div>
              )
            })}
          </div>

          <div className="mt-4 grid grid-cols-2 gap-3 max-[580px]:grid-cols-1">
            <div
              className={clsx(
                'min-h-[112px] rounded-lg border p-3 text-xs',
                hasEndothelialAlert
                  ? 'border-warning/50 bg-warning-soft'
                  : 'border-border bg-surface-muted text-text-muted',
              )}
            >
              <span className={clsx(
                'flex items-center gap-1 font-bold',
                hasEndothelialAlert ? 'text-warning' : 'text-text-secondary',
              )}>
                {hasEndothelialAlert && <Check size={13} />}
                Sim
                {hasEndothelialAlert && ' · rota escolhida'}
              </span>

              <strong className="mt-2 block">
                Pelo menos um olho abaixo de {ENDOTHELIAL_MIN_CELLS_MM2.toLocaleString('pt-BR')} células/mm²
              </strong>

              <span className="mt-1 block">
                Conduta condicionada nesse olho (“— a considerar após avaliação endotelial”).
              </span>
            </div>

            <div
              className={clsx(
                'min-h-[112px] rounded-lg border p-3 text-xs',
                !hasEndothelialAlert && !hasEndothelialPending
                  ? 'border-success/50 bg-success-soft'
                  : 'border-border bg-surface-muted text-text-muted',
              )}
            >
              <span className={clsx(
                'flex items-center gap-1 font-bold',
                !hasEndothelialAlert && !hasEndothelialPending ? 'text-success' : 'text-text-secondary',
              )}>
                {!hasEndothelialAlert && !hasEndothelialPending && <Check size={13} />}
                Não
                {!hasEndothelialAlert && !hasEndothelialPending && ' · rota escolhida'}
              </span>

              <strong className="mt-2 block">
                Nenhum olho abaixo de {ENDOTHELIAL_MIN_CELLS_MM2.toLocaleString('pt-BR')} células/mm²
              </strong>

              <span className="mt-1 block">
                Seguir para a próxima decisão do protocolo.
              </span>
            </div>
          </div>

          <p className="mb-0 mt-3 text-[11px] leading-relaxed text-text-muted">
            As barras dos dois olhos usam a mesma escala: quanto maior a barra do paciente em relação ao ponto de corte, maior a margem acima do limite.
          </p>
        </div>

        <FlowConnector
          variant={hasEndothelialAlert ? 'from-left' : 'from-right'}
          className="mx-auto max-w-[760px] max-[580px]:hidden"
        />
        <FlowConnector
          variant="straight"
          className="mx-auto hidden max-w-[760px] max-[580px]:block"
        />

        <article className="mx-auto max-w-[760px] rounded-xl border border-primary-border bg-surface p-4 shadow-sm">
          <span className="text-xs font-bold tracking-[0.12em] text-primary">DECISÃO AVALIADA</span>
          <h3 className="mb-0 mt-1 text-base font-bold">O astigmatismo pede lente tórica?</h3>
          <p className="mb-0 mt-1 text-xs text-text-muted">
            Regra: astigmatismo da biometria óptica ≥ {formatNumber(TORIC_MIN_ASTIGMATISM_D)} D → versão tórica. Sem biometria, o valor não é presumido (o Pentacam nunca substitui): a escolha tórica/não tórica fica pendente.
          </p>

          <div className="mt-4 grid grid-cols-2 gap-3 max-[580px]:grid-cols-1">
            {eyes.map(({ eye, astigmatism, astigmatismKnown, endotheliumPending, evaluated }) => {
              if (endotheliumPending) {
                return (
                  <div className="rounded-xl border border-border bg-surface-muted p-4 text-text-muted" data-state="not_reached" data-testid={`astigmatism-${eye}`} key={eye}>
                    <span className="text-xs font-bold tracking-[0.12em] text-text-secondary">{eyeLabel(eye)}</span>
                    <p className="mb-0 mt-3 text-sm font-semibold">Não avaliado — a cascata deste olho parou na avaliação endotelial (exame pendente).</p>
                  </div>
                )
              }
              if (!astigmatismKnown) {
                return (
                  <div className="rounded-xl border border-warning/50 bg-warning-soft/40 p-4" data-testid={`astigmatism-${eye}`} key={eye}>
                    <div className="flex items-start justify-between gap-3">
                      <span className="text-xs font-bold tracking-[0.12em] text-text-secondary">{eyeLabel(eye)}</span>
                      <StatusBadge tone="warning">{evaluated.astigmatism.status === 'pendente' ? 'Exame pendente' : 'Dado ausente'}</StatusBadge>
                    </div>
                    <p className="mb-0 mt-3 text-sm font-semibold text-text-primary">{evaluated.astigmatism.text}</p>
                  </div>
                )
              }
              const isToric = evaluated.toric === true

              const toricScaleMax = Math.max(
                TORIC_MIN_ASTIGMATISM_D * 1.5,
                ...eyes.map(({ astigmatism: value }) => value).filter(Number.isFinite),
              )

              const toricCutoffWidth = (TORIC_MIN_ASTIGMATISM_D / toricScaleMax) * 100
              const toricPatientWidth = (astigmatism / toricScaleMax) * 100
              const toricMargin = Math.abs(astigmatism - TORIC_MIN_ASTIGMATISM_D)

              return (
                <div
                  className={clsx(
                    'rounded-xl border p-4',
                    isToric
                      ? 'border-toric-border bg-toric-soft/40'
                      : 'border-border bg-surface-muted',
                  )}
                  data-testid={`astigmatism-${eye}`}
                  key={eye}
                >
                  <div className="flex items-start justify-between gap-3">
                    <div>
                      <span className="text-xs font-bold tracking-[0.12em] text-text-secondary">
                        {eyeLabel(eye)}
                      </span>

                      <strong className="mt-1 block font-display text-xl">
                        {formatNumber(astigmatism)} D
                      </strong>
                    </div>

                    <span
                      className={clsx(
                        'inline-flex rounded-full px-2.5 py-1.5 text-xs font-bold',
                        isToric
                          ? 'bg-toric-soft text-toric'
                          : 'bg-surface text-text-secondary',
                      )}
                    >
                      {isToric ? 'Acima do corte' : 'Abaixo do corte'}
                    </span>
                  </div>

                  <div className="mt-5 grid gap-4">
                    <div>
                      <div className="flex items-baseline justify-between gap-3">
                        <span className="text-xs font-semibold text-text-secondary">
                          Ponto de corte
                        </span>
                        <strong className="text-xs text-text-primary">
                          {formatNumber(TORIC_MIN_ASTIGMATISM_D)} D
                        </strong>
                      </div>

                      <div className="relative mt-2 h-3 overflow-hidden rounded-full bg-surface-muted">
                        <div
                          className="h-full rounded-full bg-primary"
                          style={{ width: `${toricCutoffWidth}%` }}
                        />
                        <span
                          aria-hidden="true"
                          className="absolute inset-y-0 w-0.5 bg-text-primary/70"
                          style={{
                            left: `calc(${toricCutoffWidth}% - 1px)`,
                          }}
                        />
                      </div>
                    </div>

                    <div>
                      <div className="flex items-baseline justify-between gap-3">
                        <span className="text-xs font-semibold text-text-secondary">
                          Paciente
                        </span>
                        <strong
                          className={clsx(
                            'text-xs',
                            isToric ? 'text-toric' : 'text-text-secondary',
                          )}
                        >
                          {formatNumber(astigmatism)} D
                        </strong>
                      </div>

                      <div className="relative mt-2 h-3 overflow-hidden rounded-full bg-surface-muted">
                        <div
                          className="h-full rounded-full bg-primary"
                          style={{
                            width: `${isToric ? toricCutoffWidth : toricPatientWidth}%`,
                          }}
                        />

                        {isToric && (
                          <div
                            aria-hidden="true"
                            className="absolute inset-y-0 rounded-r-full bg-toric"
                            style={{
                              left: `${toricCutoffWidth}%`,
                              width: `${toricPatientWidth - toricCutoffWidth}%`,
                            }}
                          />
                        )}

                        <span
                          aria-hidden="true"
                          className="absolute inset-y-0 w-0.5 bg-text-primary/70"
                          style={{
                            left: `calc(${toricCutoffWidth}% - 1px)`,
                          }}
                        />
                      </div>
                    </div>
                  </div>

                  <div
                    className={clsx(
                      'mt-4 rounded-lg px-3 py-2 text-xs font-semibold',
                      isToric
                        ? 'bg-toric-soft text-toric'
                        : 'bg-surface text-text-secondary',
                    )}
                  >
                    {isToric
                      ? `+${formatNumber(toricMargin)} D acima do corte · LIO tórica`
                      : `${formatNumber(toricMargin)} D abaixo do corte · LIO não tórica`}
                  </div>
                </div>
              )
            })}
          </div>

          <div className="mt-4 grid grid-cols-2 gap-3 max-[580px]:grid-cols-1">
            <div
              data-chosen={hasToricNeed}
              data-testid="toric-branch-yes"
              className={clsx(
                'min-h-[112px] rounded-lg border p-3 text-xs',
                hasToricNeed
                  ? 'border-toric-border bg-toric-soft/50'
                  : 'border-border bg-surface-muted text-text-muted',
              )}
            >
              <span
                className={clsx(
                  'flex items-center gap-1 font-bold',
                  hasToricNeed ? 'text-toric' : 'text-text-secondary',
                )}
              >
                {hasToricNeed && <Check size={13} />}
                Sim
                {hasToricNeed && ' · rota escolhida'}
              </span>

              <strong className="mt-2 block">
                Pelo menos um olho com astigmatismo ≥ {formatNumber(TORIC_MIN_ASTIGMATISM_D)} D
              </strong>

              <span className="mt-1 block">
                Usar versão tórica nos olhos que atingiram o corte.
              </span>
            </div>

            <div
              data-chosen={toricNo}
              data-testid="toric-branch-no"
              className={clsx(
                'min-h-[112px] rounded-lg border p-3 text-xs',
                toricNo
                  ? 'border-success/50 bg-success-soft'
                  : 'border-border bg-surface-muted text-text-muted',
              )}
            >
              <span
                className={clsx(
                  'flex items-center gap-1 font-bold',
                  toricNo ? 'text-success' : 'text-text-secondary',
                )}
              >
                {toricNo && <Check size={13} />}
                Não
                {toricNo && ' · rota escolhida'}
              </span>

              <strong className="mt-2 block">
                Nenhum olho atingiu {formatNumber(TORIC_MIN_ASTIGMATISM_D)} D (com biometria disponível nos dois olhos)
              </strong>

              <span className="mt-1 block">
                LIO não tórica pelo critério de astigmatismo.
              </span>
            </div>
          </div>

          <p className="mb-0 mt-3 text-[11px] leading-relaxed text-text-muted">
            As barras dos dois olhos usam a mesma escala. A faixa roxa mostra quanto o astigmatismo ultrapassou o ponto de corte para toricidade.
          </p>
        </article>

        <FlowConnector
          variant={hasToricNeed ? 'from-left' : 'from-right'}
          className="mx-auto max-w-[760px] max-[580px]:hidden"
        />
        <FlowConnector
          variant="straight"
          className="mx-auto hidden max-w-[760px] max-[580px]:block"
        />

        <details className="mx-auto max-w-[760px] rounded-xl border border-border bg-surface-muted p-4">
          <summary className="cursor-pointer list-none text-sm font-bold marker:hidden">Checagens que não alteraram a rota</summary>
          <div className="mt-3 grid grid-cols-2 gap-3 max-[580px]:grid-cols-1">
            {eyes.map(({ eye, coma, coma4, z40 }) => (
              <ul className="m-0 grid list-none gap-2 rounded-lg border border-border bg-surface p-3 text-xs text-text-secondary" key={eye}>
                <li className="font-bold text-text-primary">{eye}</li>
                <li data-testid={`coma4-${eye}`}>{coma4
                  ? <>Coma (Z31, zona de 4,0 mm, coluna {coma4.column}) {formatNumber(coma4.magnitude, { minimumFractionDigits: 3, maximumFractionDigits: 3 })} µm, magnitude de Coma 0° = {formatNumber(coma4.c0, { minimumFractionDigits: 3, signDisplay: 'exceptZero' })} µm e Coma 90° = {formatNumber(coma4.c90, { minimumFractionDigits: 3, signDisplay: 'exceptZero' })} µm: registro informativo, sem limiar (item 78)</>
                  : 'Coma (Z31, zona de 4,0 mm, coluna WFA Córnea): dado ausente'}</li>
                <li>Coma (Z31, zona de 5 mm) {formatNumber(coma, { minimumFractionDigits: 3 })} µm: leitura da tela Anéis Corneanos, não usada no registro de coma do protocolo</li>
                <li>Z40 {formatNumber(z40, { minimumFractionDigits: 3 })} µm: informativo</li>
              </ul>
            ))}
          </div>
          <p className="mb-0 mt-3 text-xs text-text-muted">{ocrSent ? 'OCT de retina enviado: achados não avaliados automaticamente nesta tela. Informativo — não altera a indicação.' : 'OCT de retina não disponível. A ausência deste dado não implica em qualquer mudança na conduta cirúrgica indicada.'} {retinographySent ? 'Retinografia enviada: achados não lidos automaticamente nesta tela.' : 'Retinografia não enviada: saúde macular não avaliada (não bloqueia a conduta).'}</p>
        </details>
</>
        )}
        {tkcStatus === 'unknown' && (
          <div className="mx-auto mt-6 max-w-[760px] rounded-xl border border-warning/50 bg-warning-soft p-5" role="status">
            <span className="text-xs font-bold tracking-[0.12em] text-warning">PENDENTE</span>
            <p className="mb-0 mt-2 text-sm leading-relaxed text-text-primary">TKC não lido em pelo menos um olho: o rastreio de ceratocone (regra 2.1) não pôde ser concluído. Conduta pendente até conferir a tela do Pentacam; nenhuma LIO é indicada automaticamente.</p>
          </div>
        )}
        {decision.state === 'keratoconus' && <Rule21Path decision={decision} />}
</>
        )}
      </div>

      {(decision.state === 'evaluated' || decision.state === 'keratoconus') && (
      <div className="mt-6 rounded-xl border border-primary bg-surface px-5 py-5" data-testid="protocol-orientation">
        <span className="text-xs font-bold tracking-[0.12em] text-primary">
          ORIENTAÇÃO À DECISÃO
        </span>
        {decision.showOrientationSentence && (
          <p className="mb-0 mt-2 text-sm font-bold leading-relaxed text-text-primary">
            Caso compatível, do ponto de vista corneano e biométrico, com a cirurgia indicada abaixo. Avaliar os demais aspectos clínicos e oftalmológicos, bem como a preferência do cirurgião, para dar seguimento.
          </p>
        )}

        <div className="mt-4 grid grid-cols-2 gap-3 max-[720px]:grid-cols-1">
          {eyes.map(({ eye, evaluated }) => (
            <div className={clsx('rounded-lg border p-3', toneCard[evaluated.tone])} data-testid={`conduta-${eye}`} key={`final-verdict-${eye}`}>
              <span className="text-xs font-bold text-text-secondary">{eyeLabel(eye)}</span>
              <strong className="mt-1 block text-sm text-text-primary">{evaluated.conduta}</strong>
              {evaluated.conduta === CONDUTA.readyGeneric && (
                <span className="mt-1 block text-xs text-text-secondary">Escolha entre versão tórica e não tórica depende do astigmatismo da biometria óptica (dado pendente).</span>
              )}
              {evaluated.certainty && (
                <span className="mt-1 block text-[11px] font-bold uppercase tracking-[0.08em] text-text-secondary">
                  {decision.state === 'keratoconus' ? 'Conduta final do protocolo · Encaminhamento' : evaluated.certainty === 'pendente' ? 'Conduta pendente' : evaluated.certainty === 'condicional' ? 'Conduta condicional' : 'Conduta definitiva pelo protocolo'}
                </span>
              )}
              {evaluated.review && (
                <span className="mt-1 block text-xs font-bold text-warning" data-testid={`revisar-${eye}`}>{evaluated.review}</span>
              )}
              {/* Flows A and B draw these steps as the tree above */}
              {evaluated.steps.length > 0 && flow === 'C' && (
                <ol className="mb-0 mt-2 grid list-none gap-1 p-0 text-xs leading-relaxed text-text-secondary" data-testid={`trilha-${eye}`}>
                  {evaluated.steps.map((step, index) => (
                    <li key={index}>
                      <strong className={clsx(step.outcome === 'fail' && 'text-danger', (step.outcome === 'pending' || step.outcome === 'warn') && 'text-warning', (step.outcome === 'ok' || step.outcome === 'info') && 'text-text-primary')}>{step.rule}</strong> · {step.text}
                    </li>
                  ))}
                </ol>
              )}
            </div>
          ))}
        </div>

        {decision.state === 'evaluated' && (
          <p className="mb-0 mt-3 text-xs leading-relaxed text-text-secondary" data-testid="dados-ausentes">
            <strong>Dados ausentes:</strong>{' '}
            {eyes.flatMap(({ eye, evaluated }) => evaluated.missing.map((item) => `${eyeLabel(eye)}: ${item}`)).join(' · ') || 'Nenhum critério decisivo deste fluxo ficou pendente.'}
          </p>
        )}

        {eyes.some(({ evaluated }) => evaluated.observations.length > 0) && (
          <ul className="mb-0 mt-3 grid list-none gap-2 p-0 text-xs leading-relaxed text-text-secondary" data-testid="observacoes">
            {eyes.flatMap(({ eye, evaluated }) => evaluated.observations.map((observation) => ({ eye, observation })))
              // the same text in both eyes is shown once, as AO (e.g. the rule 2.1 referral)
              .filter(({ observation }, index, all) => all.findIndex((other) => other.observation.text === observation.text) === index)
              .map(({ eye, observation }) => (
                <li className="rounded-lg border border-border bg-surface-muted p-3" key={`${eye}-${observation.type}`}>
                  <strong className="text-text-primary">{eyes.every(({ evaluated }) => evaluated.observations.some((o) => o.text === observation.text)) ? 'AO' : eyeLabel(eye)}</strong> · {observation.text}
                </li>
              ))}
          </ul>
        )}

        <p className="mb-0 mt-3 text-xs leading-relaxed text-text-muted">
          Apoio à decisão em cirurgia refrativa — a indicação final é do médico cirurgião.
        </p>
      </div>
      )}
    </section>
  )
}
