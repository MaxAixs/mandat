import { useCallback, useEffect, useLayoutEffect, useRef, useState } from 'react'
import type { ClipboardEvent, DragEvent, FormEvent, KeyboardEvent, MouseEvent, ReactNode } from 'react'
import { Bold, Heading2, Heading3, ImagePlus, Italic, Link2, Minus, Quote } from 'lucide-react'

import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import {
  historyKey,
  mapHistory,
  recordEdit,
  refreshState,
  rememberSelection,
  startHistory,
  travel,
  type EditorHistory,
} from '@/lib/editor-history'
import {
  blockBeside,
  caretNextTo,
  decoratePhotos,
  findPhoto,
  forgetSplits,
  insertPhoto,
  movePhoto,
  photosChange,
  placeAtCaret,
  placeAtHeight,
  removePhoto,
  selectedMarker,
  takeOut,
  type EditorPhoto,
} from '@/lib/editor-photos'
import { escapeHtml, normalizeLinkUrl, photoMarker, renumberPhotos, sanitizeEditorHtml } from '@/lib/rich-text'
import { cn } from '@/lib/utils'

const EMPTY_BODY = '<p><br></p>'
const EM_DASH = '—'
// Invisible markers of an inserted quote, removed right away: the place of the caret, and a
// character after the quote, because Chrome drops a <q> inserted at the very end of a block.
const CARET = '\u200b'
const QUOTE_END = '\ufeff'
const NO_PHOTOS: EditorPhoto[] = []
const MARKERS = new RegExp(`[${CARET}${QUOTE_END}]`, 'g')
// One pair of quotes typed around the whole selection; «Цитата» replaces it with «…».
const OUTER_QUOTES = /^(?:"[^"]*"|[“„][^“”„]*[“”]|«[^«»]*»)$/

interface RichTextEditorProps {
  id: string
  /** Id of the element that names the field. */
  labelledBy: string
  /** Allowlisted HTML, see lib/rich-text. */
  value: string
  onChange: (html: string) => void
  placeholder?: string
  invalid?: boolean
  /** The article's photos in order; with them the author can place each one in the text. */
  photos?: EditorPhoto[]
}

interface FormatState {
  bold: boolean
  italic: boolean
  heading: '' | 'h2' | 'h3'
  quote: boolean
  link: boolean
}

const noFormat: FormatState = { bold: false, italic: false, heading: '', quote: false, link: false }

/**
 * RichTextEditor edits the article body: bold, italic, links, H2/H3, «…» quotes, an em dash and
 * the places of the article's photos.
 * Commands go through document.execCommand, so the browser's typing state keeps working; undo has
 * its own history. Whatever the browser makes of the markup, onChange gets only allowlisted HTML.
 */
export default function RichTextEditor({
  id,
  labelledBy,
  value,
  onChange,
  placeholder,
  invalid = false,
  photos,
}: RichTextEditorProps) {
  const editorRef = useRef<HTMLDivElement>(null)
  // The HTML the editable element stands for: an equal value never rewrites it under the caret.
  const shownRef = useRef<string | null>(null)
  // The last selection inside the editor; it outlives the focus moving to the link form.
  const rangeRef = useRef<Range | null>(null)
  const historyRef = useRef<EditorHistory | null>(null)
  const [format, setFormat] = useState<FormatState>(noFormat)
  // The link form's URL; null while the form is closed.
  const [linkUrl, setLinkUrl] = useState<string | null>(null)
  const [linkError, setLinkError] = useState(false)
  const photosRef = useRef(photos)
  const [photosOpen, setPhotosOpen] = useState(false)
  // The number of the marker being dragged, and the height of the line showing where it lands.
  const draggedRef = useRef<number | null>(null)
  const [dropTop, setDropTop] = useState<number | null>(null)

  useLayoutEffect(() => {
    const editor = editorRef.current
    if (!editor) return
    // After a reorder or removal in the photo list the markers keep their photos, in the undo
    // history too; the value arrives renumbered in the same way.
    const next = photosChange(photosRef.current ?? NO_PHOTOS, photos ?? NO_PHOTOS)
    photosRef.current = photos
    if (next && historyRef.current && shownRef.current !== null) {
      editor.querySelectorAll<HTMLElement>('figure[data-photo]').forEach((figure) => {
        const number = next(Number(figure.dataset.photo))
        if (number === null) figure.remove()
        else figure.dataset.photo = String(number)
      })
      mapHistory(historyRef.current, (html) => renumberPhotos(html, next))
      shownRef.current = renumberPhotos(shownRef.current, next)
    }
    if (shownRef.current === value) {
      decoratePhotos(editor, photos ?? NO_PHOTOS)
      if (historyRef.current) refreshState(historyRef.current, editor)

      return
    }
    editor.innerHTML = sanitizeEditorHtml(value) || EMPTY_BODY
    decoratePhotos(editor, photos ?? NO_PHOTOS)
    shownRef.current = value
    rangeRef.current = null
    historyRef.current = startHistory(editor)
  }, [value, photos])

  const readSelection = useCallback(() => {
    const editor = editorRef.current
    const selection = window.getSelection()
    if (!editor || !selection?.rangeCount) return
    const range = selection.getRangeAt(0)
    if (!editor.contains(range.commonAncestorContainer)) return
    rangeRef.current = range.cloneRange()
    if (historyRef.current) rememberSelection(historyRef.current, editor)
    setFormat(readFormat(editor, range))
  }, [])

  useEffect(() => {
    document.addEventListener('selectionchange', readSelection)

    return () => document.removeEventListener('selectionchange', readSelection)
  }, [readSelection])

  const emit = useCallback(
    (editor: HTMLElement) => {
      const html = sanitizeEditorHtml(editor.innerHTML)
      if (html !== shownRef.current) {
        shownRef.current = html
        onChange(html)
      }
      readSelection()
    },
    [onChange, readSelection],
  )

  const restore = useCallback(
    (direction: 'undo' | 'redo') => {
      const editor = editorRef.current
      if (!editor || !historyRef.current || !travel(historyRef.current, editor, direction)) return
      decoratePhotos(editor, photos ?? NO_PHOTOS)
      emit(editor)
    },
    [emit, photos],
  )

  useEffect(() => {
    const editor = editorRef.current
    if (!editor) return
    // React's onBeforeInput is a different, synthetic event, hence the native listener.
    const onBeforeInput = (event: InputEvent) => {
      if (event.inputType === 'historyUndo' || event.inputType === 'historyRedo') {
        event.preventDefault()
        restore(event.inputType === 'historyUndo' ? 'undo' : 'redo')

        return
      }
      const range = window.getSelection()?.rangeCount ? window.getSelection()?.getRangeAt(0) : undefined
      if (!range) return
      const { heading, quote } = readFormat(editor, range)
      // Typing must not replace a selected photo.
      const blocked =
        selectedMarker(editor, range) !== null ||
        (event.inputType.startsWith('format') &&
          !(event.inputType === 'formatBold' && !heading) &&
          !(event.inputType === 'formatItalic' && !quote))
      if (event.inputType === 'insertParagraph') forgetSplits(editor)
      if (blocked) event.preventDefault()
      else if (event.inputType === 'insertText' && event.data && leaveQuote(editor, range, event.data)) {
        event.preventDefault()
        editor.dispatchEvent(new Event('input', { bubbles: true }))
      }
    }
    editor.addEventListener('beforeinput', onBeforeInput)

    return () => editor.removeEventListener('beforeinput', onBeforeInput)
  }, [restore])

  const handleInput = (event: FormEvent<HTMLDivElement>) => {
    const editor = event.currentTarget
    const inputType = (event.nativeEvent as InputEvent).inputType
    tidyEditor(editor, inputType)
    decoratePhotos(editor, photos ?? NO_PHOTOS)
    if (historyRef.current) recordEdit(historyRef.current, editor, editor.innerHTML.replace(MARKERS, ''), inputType)
    emit(editor)
  }

  const handleKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    const direction = historyKey(event)
    if (direction) {
      event.preventDefault()
      restore(direction)

      return
    }
    if (event.key !== 'Backspace' && event.key !== 'Delete') return
    const editor = event.currentTarget
    const selection = window.getSelection()
    if (!selection?.rangeCount) return
    const range = selection.getRangeAt(0)
    const back = event.key === 'Backspace'
    const block = selectedMarker(editor, range) ?? blockBeside(editor, range, back ? 'before' : 'after')
    if (!block) return
    event.preventDefault()
    // The caret leaves the block first, to the text it is next to.
    if (!block.matches('figure') || !range.collapsed || range.startContainer === editor) {
      caretNextTo(block, range)
      select(range)
    }
    keepSelection(editor, () => takeOut(block))
    editor.dispatchEvent(new Event('input', { bubbles: true }))
  }

  // A click on a marker selects it: browsers would leave the caret inside, where nothing works.
  const handleClick = (event: MouseEvent<HTMLDivElement>) => {
    if (!(event.target instanceof Element)) return
    const figure = event.target.closest('figure[data-photo]')
    const range = document.createRange()
    if (figure) {
      range.selectNode(figure)
      select(range)
    } else if (event.detail === 3 && window.getSelection()?.isCollapsed) {
      // Chrome selects nothing when the triple-clicked paragraph stands before a marker.
      const block = event.target.closest('p,h2,h3')
      if (!block) return
      range.selectNodeContents(block)
      select(range)
    }
  }

  // focusEditor returns the focus with the last selection, or the caret at the end of the text.
  const focusEditor = (): { editor: HTMLDivElement; range: Range } | null => {
    const editor = editorRef.current
    if (!editor) return null
    let range = rangeRef.current
    if (!range || !editor.contains(range.commonAncestorContainer)) {
      range = document.createRange()
      range.selectNodeContents(editor.lastElementChild ?? editor)
      range.collapse(false)
    }
    dropUntouchedEnd(editor, range)
    // Focusing may move the caret, so the selection is set after it.
    editor.focus({ preventScroll: true })
    select(range)

    return { editor, range }
  }

  const exec = (command: string, argument?: string) => {
    setUpCommands()
    document.execCommand(command, false, argument)
    readSelection()
  }

  const toggleInline = (command: 'bold' | 'italic') => {
    if (focusEditor()) exec(command)
  }

  const toggleHeading = (heading: 'h2' | 'h3') => {
    const target = focusEditor()
    if (!target) return
    const { editor, range } = target
    const blocks = Array.from(editor.children).filter((child) => child.matches('p,h2,h3') && range.intersectsNode(child))
    const tag = blocks.length > 0 && blocks.every((block) => block.matches(heading)) ? 'p' : heading
    if (blocks.length < 2) {
      exec('formatBlock', `<${tag}>`)

      return
    }

    // The command would join several blocks into one.
    keepSelection(editor, () =>
      blocks.forEach((block) => {
        const changed = document.createElement(tag)
        changed.append(...Array.from(block.childNodes))
        block.replaceWith(changed)
      }),
    )
    editor.dispatchEvent(new Event('input', { bubbles: true }))
  }

  const toggleQuote = () => {
    const target = focusEditor()
    if (!target) return
    const { editor, range } = target
    const quote = enclosing(editor, range, 'q')
    if (quote) {
      // No command unwraps a <q>: insertHTML would keep it around the new content.
      const parts = quoteParts(editor, quote)
      if (parts[0].textContent?.startsWith('«')) removeText(parts[0], 1, 0)
      const last = parts[parts.length - 1]
      if (last.textContent?.endsWith('»')) removeText(last, 0, 1)
      keepSelection(editor, () => parts.forEach(unwrap))
      editor.dispatchEvent(new Event('input', { bubbles: true }))

      return
    }

    const html = quoteHtml(range)
    exec('insertHTML', html ?? `<q>«${CARET}»</q>${QUOTE_END}`)
    const caret = takeMarker(editor, CARET)
    takeMarker(editor, QUOTE_END)
    if (caret) select(caret)
    readSelection()
  }

  const insertText = (text: string) => {
    const target = focusEditor()
    if (!target) return
    if (leaveQuote(target.editor, target.range, text)) {
      target.editor.dispatchEvent(new Event('input', { bubbles: true }))
    } else {
      exec('insertText', text)
    }
  }

  const insertParagraphs = (lines: string[]) => {
    const target = focusEditor()
    if (!target) return
    // The marker keeps the caret behind a quote: browsers move it back inside otherwise.
    leaveQuote(target.editor, target.range, QUOTE_END)
    forgetSplits(target.editor)
    exec('insertHTML', lines.map((line) => `<p>${escapeHtml(line.trim())}</p>`).join(''))
    takeMarker(target.editor, QUOTE_END)
  }

  // changePhotos runs a change of the markers as one edit and shows the marker it was about.
  const changePhotos = (photo: number, change: (editor: HTMLDivElement, range: Range) => void) => {
    const target = focusEditor()
    if (!target) return
    keepSelection(target.editor, () => change(target.editor, target.range))
    target.editor.dispatchEvent(new Event('input', { bubbles: true }))
    findPhoto(target.editor, photo)?.scrollIntoView({ block: 'nearest' })
  }

  const handleDragStart = (event: DragEvent<HTMLDivElement>) => {
    const figure = event.target instanceof Element ? event.target.closest<HTMLElement>('figure[data-photo]') : null
    draggedRef.current = figure ? Number(figure.dataset.photo) : null
    if (!figure) return
    // Firefox starts a drag only with some data.
    event.dataTransfer.setData('text/plain', '')
    event.dataTransfer.effectAllowed = 'move'
  }

  const handleDragOver = (event: DragEvent<HTMLDivElement>) => {
    if (draggedRef.current === null) return
    event.preventDefault()
    event.dataTransfer.dropEffect = 'move'
    const editor = event.currentTarget
    setDropTop(placeAtHeight(editor, event.clientY).top - editor.getBoundingClientRect().top)
  }

  const handleDrop = (event: DragEvent<HTMLDivElement>) => {
    const photo = draggedRef.current
    if (photo === null) return
    event.preventDefault()
    const { place } = placeAtHeight(event.currentTarget, event.clientY)
    changePhotos(photo, (editor) => insertPhoto(editor, photo, place))
    endDrag()
  }

  const endDrag = () => {
    draggedRef.current = null
    setDropTop(null)
  }

  const handlePhotosKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    if (event.key !== 'Escape') return
    event.preventDefault()
    event.stopPropagation()
    setPhotosOpen(false)
    focusEditor()
  }

  const toggleLinkForm = () => {
    const editor = editorRef.current
    if (!editor) return
    if (linkUrl !== null) {
      closeLinkForm()

      return
    }
    const link = rangeRef.current && enclosing(editor, rangeRef.current, 'a')
    setLinkError(false)
    setLinkUrl(link?.getAttribute('href') ?? '')
  }

  const closeLinkForm = () => {
    setLinkUrl(null)
    focusEditor()
  }

  const applyLink = () => {
    const href = normalizeLinkUrl(linkUrl ?? '')
    if (linkUrl?.trim() && !href) {
      setLinkError(true)

      return
    }
    setLinkUrl(null)
    const target = focusEditor()
    if (!target) return
    const { editor, range } = target
    const link = enclosing(editor, range, 'a')
    if (link) {
      range.selectNodeContents(link)
      select(range)
    }
    if (!href) exec('unlink')
    else if (range.collapsed) exec('insertHTML', `<a href="${escapeHtml(href)}">${escapeHtml(href)}</a>`)
    else exec('createLink', href)
  }

  const handleLinkKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    if (event.key === 'Escape') {
      event.preventDefault()
      event.stopPropagation()
      closeLinkForm()
    } else if (event.key === 'Enter' && event.target instanceof HTMLInputElement) {
      event.preventDefault()
      applyLink()
    }
  }

  const handlePaste = (event: ClipboardEvent<HTMLDivElement>) => {
    event.preventDefault()
    const lines = event.clipboardData
      .getData('text/plain')
      .split(/\r\n|\r|\n/)
      .filter((line) => line.trim())
    if (lines.length === 1) insertText(lines[0])
    else if (lines.length > 1) insertParagraphs(lines)
  }

  return (
    <div
      className={cn(
        'border bg-mandat-bg text-mandat-text focus-within:border-mandat-red-bright',
        invalid ? 'border-mandat-red-bright' : 'border-mandat-line',
      )}
    >
      <div
        role="toolbar"
        aria-label="Форматування тексту"
        aria-controls={id}
        className="flex flex-wrap gap-0.5 border-b border-mandat-line p-1"
      >
        <ToolButton label="Жирний" icon={<Bold />} onPress={() => toggleInline('bold')} pressed={format.bold} disabled={format.heading !== ''} />
        <ToolButton label="Курсив" icon={<Italic />} onPress={() => toggleInline('italic')} pressed={format.italic} disabled={format.quote} />
        <ToolButton label="Посилання" icon={<Link2 />} onPress={toggleLinkForm} pressed={format.link} />
        <ToolButton label="Заголовок 2" icon={<Heading2 />} onPress={() => toggleHeading('h2')} pressed={format.heading === 'h2'} />
        <ToolButton label="Заголовок 3" icon={<Heading3 />} onPress={() => toggleHeading('h3')} pressed={format.heading === 'h3'} />
        <ToolButton label="Цитата" icon={<Quote />} onPress={toggleQuote} pressed={format.quote} />
        <ToolButton label="Тире" icon={<Minus />} onPress={() => insertText(EM_DASH)} />
        {photos && (
          <ToolButton label="Фото" icon={<ImagePlus />} onPress={() => setPhotosOpen((open) => !open)} expanded={photosOpen} />
        )}
      </div>

      {photos && photosOpen && (
        <div
          role="group"
          aria-label="Фото в тексті"
          data-editor-panel=""
          onKeyDown={handlePhotosKeyDown}
          className="space-y-2 border-b border-mandat-line p-2 text-xs"
        >
          {photos.length === 0 ? (
            <p className="text-mandat-muted">Спочатку додайте фото нижче, у полі з фото новини.</p>
          ) : (
            <>
              <p className="text-mandat-muted">
                Поставте курсор у текст і натисніть «Поставити тут». Фото в тексті можна перетягнути мишею.
              </p>
              <ul className="max-h-56 space-y-1 overflow-y-auto">
                {photos.map((photo, index) => {
                  const number = index + 1
                  const placed = value.includes(photoMarker(number))

                  return (
                    <li key={number} className="flex flex-wrap items-center gap-2 bg-mandat-surface p-1.5">
                      <img src={photo.preview} alt="" className="size-10 shrink-0 object-contain" />
                      <div className="min-w-24 flex-1">
                        <div className="text-mandat-text">
                          Фото {number}{' '}
                          <span className={placed ? 'text-mandat-red-bright' : 'text-mandat-muted'}>
                            {placed ? 'у тексті' : 'автоматично'}
                          </span>
                        </div>
                        {photo.caption && <div className="line-clamp-1 text-mandat-muted">{photo.caption}</div>}
                      </div>
                      <PhotoButton
                        label="Поставити тут"
                        photo={number}
                        onPress={() =>
                          changePhotos(number, (editor, range) => insertPhoto(editor, number, placeAtCaret(editor, range)))
                        }
                      />
                      {placed && (
                        <>
                          <PhotoButton
                            label="Вище"
                            photo={number}
                            disabled={value.startsWith(photoMarker(number))}
                            onPress={() => changePhotos(number, (editor) => movePhoto(editor, number, 'up'))}
                          />
                          <PhotoButton
                            label="Нижче"
                            photo={number}
                            disabled={value.endsWith(photoMarker(number))}
                            onPress={() => changePhotos(number, (editor) => movePhoto(editor, number, 'down'))}
                          />
                          <PhotoButton
                            label="Прибрати з тексту"
                            photo={number}
                            onPress={() => changePhotos(number, (editor) => removePhoto(editor, number))}
                          />
                        </>
                      )}
                    </li>
                  )
                })}
              </ul>
            </>
          )}
        </div>
      )}

      {linkUrl !== null && (
        <div data-editor-panel="" onKeyDown={handleLinkKeyDown} className="space-y-2 border-b border-mandat-line p-2">
          <div className="flex flex-col gap-2 sm:flex-row">
            <Input
              autoFocus
              aria-label="Адреса посилання"
              aria-invalid={linkError}
              value={linkUrl}
              onChange={(event) => {
                setLinkUrl(event.target.value)
                setLinkError(false)
              }}
              placeholder="https://..."
              className="h-9 rounded-none border-mandat-line bg-mandat-bg text-mandat-text placeholder:text-mandat-muted focus-visible:ring-mandat-red-bright/30"
            />
            <Button
              type="button"
              onClick={applyLink}
              className="h-9 rounded-none bg-mandat-red text-white hover:bg-mandat-red-bright"
            >
              Застосувати
            </Button>
            <Button
              type="button"
              variant="ghost"
              onClick={closeLinkForm}
              className="h-9 rounded-none text-mandat-muted hover:bg-mandat-surface-2 hover:text-mandat-text"
            >
              Скасувати
            </Button>
          </div>
          {linkError ? (
            <p role="alert" className="text-xs text-mandat-red-bright">
              Введіть коректне посилання: https://..., mailto:... або /news/...
            </p>
          ) : (
            <p className="text-xs text-mandat-muted">Порожнє поле прибирає посилання.</p>
          )}
        </div>
      )}

      <div className="relative">
        {placeholder && !value && (
          <div aria-hidden="true" className="pointer-events-none absolute left-3 top-3 text-[17px] leading-8 text-mandat-muted">
            {placeholder}
          </div>
        )}
        <div
          ref={editorRef}
          id={id}
          contentEditable
          suppressContentEditableWarning
          role="textbox"
          aria-multiline="true"
          aria-labelledby={labelledBy}
          aria-invalid={invalid}
          aria-placeholder={placeholder}
          onFocus={setUpCommands}
          onInput={handleInput}
          onKeyDown={handleKeyDown}
          onClick={handleClick}
          onPaste={handlePaste}
          onDragStart={handleDragStart}
          onDragOver={handleDragOver}
          onDragLeave={() => setDropTop(null)}
          onDrop={handleDrop}
          onDragEnd={endDrag}
          className="article-body h-80 min-h-40 resize-y overflow-y-auto whitespace-pre-wrap px-3 py-3 outline-none"
        />
        {dropTop !== null && (
          <div
            aria-hidden="true"
            style={{ top: dropTop }}
            className="pointer-events-none absolute inset-x-2 h-0.5 bg-mandat-red-bright"
          />
        )}
      </div>
    </div>
  )
}

interface ToolButtonProps {
  label: string
  icon: ReactNode
  onPress: () => void
  /** Undefined for a tool without an on/off state. */
  pressed?: boolean
  /** For a tool that opens a panel: whether it is open. */
  expanded?: boolean
  disabled?: boolean
}

function ToolButton({ label, icon, onPress, pressed, expanded, disabled = false }: ToolButtonProps) {
  return (
    <button
      type="button"
      aria-label={label}
      title={label}
      aria-pressed={pressed}
      aria-expanded={expanded}
      disabled={disabled}
      // The editor keeps its focus and selection while a tool is pressed.
      onMouseDown={(event) => event.preventDefault()}
      onClick={onPress}
      className={cn(
        'flex size-9 items-center justify-center transition-colors hover:bg-mandat-surface-2 focus-visible:outline focus-visible:outline-2 focus-visible:outline-mandat-red-bright disabled:cursor-not-allowed disabled:opacity-40 [&_svg]:size-4',
        pressed || expanded ? 'bg-mandat-red text-white hover:bg-mandat-red' : 'text-mandat-text',
      )}
    >
      {icon}
    </button>
  )
}

interface PhotoButtonProps {
  label: string
  photo: number
  onPress: () => void
  disabled?: boolean
}

function PhotoButton({ label, photo, onPress, disabled }: PhotoButtonProps) {
  return (
    <button
      type="button"
      aria-label={`${label}: фото ${photo}`}
      disabled={disabled}
      onMouseDown={(event) => event.preventDefault()}
      onClick={onPress}
      className="border border-mandat-line px-2 py-1 text-mandat-text transition-colors hover:bg-mandat-surface-2 disabled:cursor-not-allowed disabled:opacity-40"
    >
      {label}
    </button>
  )
}

// setUpCommands makes Enter start a <p> and formatting use tags rather than styles.
function setUpCommands() {
  document.execCommand('defaultParagraphSeparator', false, 'p')
  document.execCommand('styleWithCSS', false, 'false')
}

function select(range: Range) {
  const selection = window.getSelection()
  selection?.removeAllRanges()
  selection?.addRange(range)
}

// enclosing returns the closest element around the whole range, inside the editor.
function enclosing(editor: Element, range: Range, selector: string): Element | null {
  const node = range.commonAncestorContainer
  const element = (node.nodeType === 1 ? (node as Element) : node.parentElement)?.closest(selector) ?? null

  return element && element !== editor && editor.contains(element) ? element : null
}

function readFormat(editor: Element, range: Range): FormatState {
  const heading = enclosing(editor, range, 'h2,h3')?.tagName.toLowerCase() as 'h2' | 'h3' | undefined
  const quote = enclosing(editor, range, 'q') !== null

  return {
    heading: heading ?? '',
    quote,
    link: enclosing(editor, range, 'a') !== null,
    // Headings are bold and quotes are italic by themselves.
    bold: !heading && document.queryCommandState('bold'),
    italic: !quote && document.queryCommandState('italic'),
  }
}

// dropUntouchedEnd pulls back a selection that only touches the start of its last block, as after
// a triple click on the paragraph before it: a command must not change or join that block.
function dropUntouchedEnd(editor: Element, range: Range) {
  const last = Array.from(editor.children).find((block) => block.contains(range.endContainer))
  if (range.collapsed || !last || last.contains(range.startContainer)) return
  const head = document.createRange()
  head.setStart(last, 0)
  head.setEnd(range.endContainer, range.endOffset)
  let previous = last.previousElementSibling
  while (previous?.matches('figure')) previous = previous.previousElementSibling
  if (head.toString() !== '' || !previous) return
  const text = document.createRange()
  text.selectNodeContents(previous)
  while (text.endContainer.lastChild) text.setEnd(text.endContainer.lastChild, nodeLength(text.endContainer.lastChild))
  range.setEnd(text.endContainer, text.endOffset)
}

// quoteHtml wraps the selected content into <q>«…»</q>, one <q> per selected block; null when
// no text is selected. Spaces around the selection stay outside the quote.
function quoteHtml(range: Range): string | null {
  const content = document.createElement('div')
  content.appendChild(range.cloneContents())
  // A selection inside <strong> stays bold in the quote.
  const node = range.commonAncestorContainer
  let parent = node.nodeType === 1 ? (node as Element) : node.parentElement
  for (; parent && !parent.matches('p,h2,h3,[contenteditable]'); parent = parent.parentElement) {
    if (!parent.matches('strong,b,em,i,a')) continue
    const wrapper = parent.cloneNode(false) as Element
    wrapper.append(...Array.from(content.childNodes))
    content.append(wrapper)
  }
  content.querySelectorAll('q').forEach(unwrap)
  // The label of a photo marker is not text.
  content.querySelectorAll('figure').forEach((figure) => figure.replaceChildren())
  const text = content.textContent ?? ''
  if (!text.trim()) return null

  const before = text.length - text.trimStart().length
  const after = text.length - text.trimEnd().length
  removeText(content, before, after)
  stripOuterQuotes(content)

  const blocks = Array.from(content.children).filter((child) => child.matches('p,h2,h3') && child.textContent)
  if (blocks.length === 0) return `${text.slice(0, before)}<q>«${content.innerHTML}»</q>${text.slice(text.length - after)}${QUOTE_END}`

  return Array.from(content.children)
    .map((block) => {
      if (block.matches('figure')) return photoMarker(Number(block.getAttribute('data-photo')))
      const index = blocks.indexOf(block)
      if (index < 0) return ''
      const tag = block.tagName.toLowerCase()
      const open = index === 0 ? '«' : ''
      const close = index === blocks.length - 1 ? '»' : ''

      return `<${tag}><q>${open}${block.innerHTML}${close}</q>${QUOTE_END}</${tag}>`
    })
    .join('')
}

// quoteParts returns every <q> of a quote that spans neighbouring paragraphs, in order. A mark
// between two of them means separate quotes, even when one has lost its other mark.
function quoteParts(editor: Element, quote: Element): Element[] {
  const quotes = Array.from(editor.querySelectorAll('q'))
  const blockOf = (element: Element) => element.closest('p,h2,h3')
  const continues = (a: Element, b: Element) => {
    let next = blockOf(a)?.nextElementSibling
    while (next?.matches('figure')) next = next.nextElementSibling
    if (!next || next !== blockOf(b)) return false

    return !a.textContent?.endsWith('»') && !b.textContent?.startsWith('«')
  }
  let start = quotes.indexOf(quote as HTMLQuoteElement)
  let end = start
  while (start > 0 && continues(quotes[start - 1], quotes[start])) start--
  while (end < quotes.length - 1 && continues(quotes[end], quotes[end + 1])) end++

  return quotes.slice(start, end + 1)
}

function stripOuterQuotes(element: Element) {
  if (OUTER_QUOTES.test(element.textContent ?? '')) removeText(element, 1, 1)
}

// removeText drops characters from the start and the end of the element's text, keeping its tags.
function removeText(element: Element, fromStart: number, fromEnd: number) {
  const walker = document.createTreeWalker(element, 4) // NodeFilter.SHOW_TEXT
  const nodes: Text[] = []
  while (walker.nextNode()) nodes.push(walker.currentNode as Text)
  for (const node of nodes) {
    const count = Math.min(fromStart, node.length)
    node.deleteData(0, count)
    fromStart -= count
  }
  for (const node of nodes.reverse()) {
    const count = Math.min(fromEnd, node.length)
    node.deleteData(node.length - count, count)
    fromEnd -= count
  }
}

function unwrap(element: Element) {
  element.replaceWith(...Array.from(element.childNodes))
}

// takeMarker removes every occurrence of the marker and returns where the first one was.
function takeMarker(editor: Element, marker: string): Range | null {
  const walker = document.createTreeWalker(editor, 4) // NodeFilter.SHOW_TEXT
  const nodes: Text[] = []
  while (walker.nextNode()) nodes.push(walker.currentNode as Text)
  let place: Range | null = null
  for (const node of nodes) {
    for (let index = node.data.indexOf(marker); index >= 0; index = node.data.indexOf(marker)) {
      node.deleteData(index, 1)
      if (place) continue
      place = document.createRange()
      place.setStart(node, index)
      place.collapse(true)
    }
    if (!node.data) node.remove()
  }

  return place
}

// leaveQuote puts text typed right after a closing » behind the quote: browsers would keep it
// inside. False when the caret is elsewhere.
function leaveQuote(editor: Element, range: Range, text: string): boolean {
  if (!range.collapsed) return false
  const { startContainer: node, startOffset: offset } = range
  const before = node.nodeType === 1 ? node.childNodes[offset - 1] : offset === 0 ? node.previousSibling : null
  const quote = enclosing(editor, range, 'q') ?? (before?.nodeName === 'Q' ? (before as Element) : null)
  if (!quote?.textContent?.endsWith('»')) return false
  if (quote.contains(node)) {
    const rest = document.createRange()
    rest.selectNodeContents(quote)
    rest.setStart(node, offset)
    if (rest.toString() !== '') return false
  }

  const typed = document.createTextNode(text)
  quote.after(typed)
  range.setStart(typed, typed.length)
  range.collapse(true)
  select(range)

  return true
}

// tidyEditor removes what the browser added beyond the allowlist, so the editor shows what is
// saved: inline styles, a quote carried over to the next paragraph, a dropped foreign markup.
function tidyEditor(editor: HTMLElement, inputType: string | undefined) {
  if (inputType === 'insertFromDrop') editor.innerHTML = sanitizeEditorHtml(editor.innerHTML) || EMPTY_BODY

  const selection = window.getSelection()
  const range = selection?.rangeCount ? selection.getRangeAt(0) : null
  if (!editor.firstElementChild && !editor.textContent) {
    editor.innerHTML = EMPTY_BODY
    if (range) placeCaret(editor.children[0])

    return
  }

  if (inputType === 'insertParagraph' && range) {
    const quote = enclosing(editor, range, 'q')
    const block = quote?.parentElement
    if (quote && block && !block.textContent) {
      block.innerHTML = '<br>'
      placeCaret(block)
    }
  }

  const styled = editor.querySelectorAll('span,font,[style]')
  if (styled.length === 0) return
  keepSelection(editor, () =>
    styled.forEach((element) => {
      element.removeAttribute('style')
      if (element.matches('span,font')) unwrap(element)
    }),
  )
}

// keepSelection puts the selection back after change moved its text nodes to another parent.
function keepSelection(editor: Element, change: () => void) {
  const selection = window.getSelection()
  const range = selection?.rangeCount ? selection.getRangeAt(0).cloneRange() : null
  if (!range) return change()
  const { startContainer, startOffset, endContainer, endOffset } = range
  change()
  // The browser itself keeps a place between two blocks.
  if (startContainer === editor || endContainer === editor) return
  if (!editor.contains(startContainer) || !editor.contains(endContainer)) return
  range.setStart(startContainer, Math.min(startOffset, nodeLength(startContainer)))
  range.setEnd(endContainer, Math.min(endOffset, nodeLength(endContainer)))
  select(range)
}

function placeCaret(block: Element) {
  const range = document.createRange()
  range.setStart(block, 0)
  range.collapse(true)
  select(range)
}

function nodeLength(node: Node): number {
  return node.nodeType === 3 ? (node as Text).length : node.childNodes.length
}
