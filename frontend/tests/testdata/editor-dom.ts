// Shared jsdom harness of the rich-text and video-caption suites.
import assert from 'node:assert/strict'

import { act } from 'react'
import type { ReactNode } from 'react'
import type { Root } from 'react-dom/client'

import { installExecCommand } from './exec-command'

type Win = Window & typeof globalThis

const globals = globalThis as unknown as Record<string, unknown>

async function createWindow(): Promise<Win> {
  // jsdom has no bundled types here; a variable specifier keeps tsc quiet.
  const specifier = 'jsdom'
  const jsdom = (await import(specifier)) as {
    JSDOM: new (html: string, options: { url: string }) => { window: Win }
  }
  return new jsdom.JSDOM('<!doctype html><html><body></body></html>', { url: 'http://localhost/' }).window
}

function define(name: string, value: unknown): void {
  Object.defineProperty(globalThis, name, { configurable: true, writable: true, value })
}

/** exposeEditorGlobals adds what the editor needs on top of a suite's own DOM globals. */
export function exposeEditorGlobals(win: unknown): void {
  const view = win as Win
  for (const name of ['DOMParser', 'Range', 'Text', 'Element', 'HTMLAnchorElement', 'Selection'] as const) {
    define(name, view[name])
  }
  define('getSelection', view.getSelection.bind(view))
  installExecCommand(view.document)
}

let win: Win | undefined
let createRoot: (container: Element) => Root
let root: Root | undefined

export async function setupDom(): Promise<void> {
  win = await createWindow()
  win.Element.prototype.scrollIntoView = () => {}
  const names = [
    'document', 'navigator', 'HTMLElement', 'HTMLInputElement', 'HTMLTextAreaElement', 'Node', 'NodeFilter',
    'DocumentFragment', 'Event', 'CustomEvent', 'MouseEvent', 'KeyboardEvent', 'MutationObserver', 'localStorage',
  ] as const
  define('window', win)
  for (const name of names) define(name, win[name])
  define('getComputedStyle', win.getComputedStyle.bind(win))
  define('requestAnimationFrame', (callback: FrameRequestCallback) => setTimeout(() => callback(Date.now()), 0))
  define(
    'ResizeObserver',
    class {
      observe() {}
      unobserve() {}
      disconnect() {}
    },
  )
  define('IS_REACT_ACT_ENVIRONMENT', true)
  exposeEditorGlobals(win)
  // react-dom/client captures the DOM at import time.
  createRoot = (await import('react-dom/client')).createRoot
}

export async function flushTimers(): Promise<void> {
  await new Promise<void>((resolve) => setTimeout(resolve, 0))
  await new Promise<void>((resolve) => setTimeout(resolve, 0))
}

export async function settle(): Promise<void> {
  for (let turn = 0; turn < 20; turn += 1) {
    await act(async () => {
      await new Promise<void>((resolve) => setImmediate(resolve))
    })
  }
}

export function render(node: ReactNode): void {
  if (!root) {
    const container = document.createElement('div')
    document.body.appendChild(container)
    root = createRoot(container)
  }
  act(() => root!.render(node))
}

export async function unmount(): Promise<void> {
  if (root) act(() => root!.unmount())
  root = undefined
  document.body.replaceChildren()
  window.getSelection()?.removeAllRanges()
  await flushTimers()
}

export async function teardownDom(): Promise<void> {
  await flushTimers()
  win?.close()
  delete globals.IS_REACT_ACT_ENVIRONMENT
}

export function byId<T extends Element = HTMLElement>(id: string): T {
  const element = document.getElementById(id)
  assert.ok(element, `expected #${id} in:\n${document.body.innerHTML}`)
  return element as Element as T
}

export function click(element: Element): void {
  act(() => {
    for (const type of ['mousedown', 'mouseup', 'click']) {
      element.dispatchEvent(new window.MouseEvent(type, { bubbles: true, cancelable: true, button: 0 }))
    }
  })
}

export function buttonByText(text: string): HTMLButtonElement {
  const found = Array.from(document.querySelectorAll('button')).find((b) => b.textContent?.trim() === text)
  assert.ok(found, `expected a «${text}» button in:\n${document.body.innerHTML}`)
  return found
}

export function changeInput(input: HTMLInputElement | HTMLTextAreaElement, value: string): void {
  act(() => {
    const prototype =
      input instanceof window.HTMLTextAreaElement
        ? window.HTMLTextAreaElement.prototype
        : window.HTMLInputElement.prototype
    Object.getOwnPropertyDescriptor(prototype, 'value')!.set!.call(input, value)
    input.dispatchEvent(new window.Event('input', { bubbles: true }))
  })
}

export function pressKey(element: Element, key: string): KeyboardEvent {
  const event = new window.KeyboardEvent('keydown', { key, bubbles: true, cancelable: true })
  act(() => {
    element.dispatchEvent(event)
  })
  return event
}

export function submitForm(): void {
  const form = document.querySelector('form')
  assert.ok(form, `expected a form in:\n${document.body.innerHTML}`)
  act(() => {
    form.dispatchEvent(new window.Event('submit', { bubbles: true, cancelable: true }))
  })
}

/** setEditorHtml replaces the editable body as typing would, then fires input. */
export function setEditorHtml(element: Element, html: string): void {
  assert.equal(
    element.getAttribute('contenteditable'),
    'true',
    `expected #${element.id} to be the contenteditable rich-text editor, got ${element.outerHTML}`,
  )
  act(() => {
    element.innerHTML = html
    element.dispatchEvent(new window.Event('input', { bubbles: true }))
  })
}

function setRange(element: Element, startNode: Node, start: number, endNode: Node, end: number): void {
  act(() => {
    const range = document.createRange()
    range.setStart(startNode, start)
    range.setEnd(endNode, end)
    const selection = window.getSelection()!
    selection.removeAllRanges()
    selection.addRange(range)
    document.dispatchEvent(new window.Event('selectionchange'))
    element.dispatchEvent(new window.KeyboardEvent('keyup', { key: 'Shift', bubbles: true }))
    element.dispatchEvent(new window.MouseEvent('mouseup', { bubbles: true }))
  })
}

function textNode(element: Element, needle: string): { node: Node; index: number } {
  const walker = document.createTreeWalker(element, window.NodeFilter.SHOW_TEXT)
  for (let node = walker.nextNode(); node; node = walker.nextNode()) {
    const index = node.textContent?.indexOf(needle) ?? -1
    if (index >= 0) return { node, index }
  }
  assert.fail(`expected the text «${needle}» in ${element.innerHTML}`)
}

export function selectText(element: Element, needle: string): void {
  const { node, index } = textNode(element, needle)
  setRange(element, node, index, node, index + needle.length)
}

/** caretAfter puts the caret right after needle. */
export function caretAfter(element: Element, needle: string): void {
  const { node, index } = textNode(element, needle)
  setRange(element, node, index + needle.length, node, index + needle.length)
}

/** caretBefore puts the caret right before needle. */
export function caretBefore(element: Element, needle: string): void {
  const { node, index } = textNode(element, needle)
  setRange(element, node, index, node, index)
}

/** caretIn puts the caret at the start of an element, such as an empty paragraph. */
export function caretIn(element: Element): void {
  setRange(element, element, 0, element, 0)
}

export function caretAtEnd(element: Element): void {
  const target = element.lastElementChild ?? element
  setRange(element, target, target.childNodes.length, target, target.childNodes.length)
}

export function type(text: string): void {
  act(() => {
    document.execCommand('insertText', false, text)
  })
}
