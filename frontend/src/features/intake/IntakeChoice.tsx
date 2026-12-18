const choices = [
  { id: 'new', image: '/novo-exame.png', title: 'Novo exame', description: 'Enviar os exames de um paciente e começar a análise' },
  { id: 'pending', image: '/pendente.png', title: 'Exames pendentes', description: 'Continuar com exames já salvos que aguardam análise' },
] as const

export type IntakeChoiceId = (typeof choices)[number]['id']

/** First screen of Nova análise, before any step. */
export default function IntakeChoice({ onChoose }: { onChoose: (choice: IntakeChoiceId) => void }) {
  return (
    <div className="mt-5 grid grid-cols-2 gap-6 max-[820px]:grid-cols-1">
      {choices.map(({ id, image, title, description }) => (
        <button
          className="flex min-h-[360px] cursor-pointer flex-col items-center justify-center gap-6 rounded-2xl border-2 border-border bg-surface p-8 text-center shadow-sm transition hover:border-primary hover:bg-primary-soft/40 hover:shadow-md max-[820px]:min-h-[240px]"
          key={id}
          onClick={() => onChoose(id)}
          type="button"
        >
          <img alt="" className="h-40 w-40 object-contain max-[820px]:h-24 max-[820px]:w-24" src={image} />
          <span>
            <strong className="block font-display text-2xl">{title}</strong>
            <span className="mt-2 block text-sm leading-relaxed text-text-secondary">{description}</span>
          </span>
        </button>
      ))}
    </div>
  )
}
