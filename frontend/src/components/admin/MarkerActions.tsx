interface MarkerButtonProps {
  label: string
  /** What the button acts on, for its accessible name: «фото 1». */
  target: string
  onPress: () => void
  disabled?: boolean
}

export function MarkerButton({ label, target, onPress, disabled }: MarkerButtonProps) {
  return (
    <button
      type="button"
      aria-label={`${label}: ${target}`}
      disabled={disabled}
      // The editor keeps its focus and selection while a button is pressed.
      onMouseDown={(event) => event.preventDefault()}
      onClick={onPress}
      className="border border-mandat-line px-2 py-1 text-mandat-text transition-colors hover:bg-mandat-surface-2 disabled:cursor-not-allowed disabled:opacity-40"
    >
      {label}
    </button>
  )
}

interface MarkerActionsProps {
  target: string
  /** The marker opens or closes the text, so it cannot go further. */
  first: boolean
  last: boolean
  onMove: (direction: 'up' | 'down') => void
  onRemove: () => void
}

/** MarkerActions are the buttons of a photo or Telegram post that already stands in the text. */
export default function MarkerActions({ target, first, last, onMove, onRemove }: MarkerActionsProps) {
  return (
    <>
      <MarkerButton label="Вище" target={target} disabled={first} onPress={() => onMove('up')} />
      <MarkerButton label="Нижче" target={target} disabled={last} onPress={() => onMove('down')} />
      <MarkerButton label="Прибрати з тексту" target={target} onPress={onRemove} />
    </>
  )
}
