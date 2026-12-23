// XHR and timer fakes of the photo-upload fallback suites.
import assert from 'node:assert/strict'

type Listener = (event: unknown) => void

class Listeners {
  private listeners = new Map<string, Listener[]>()

  addEventListener(type: string, listener: Listener): void {
    this.listeners.set(type, [...(this.listeners.get(type) ?? []), listener])
  }

  removeEventListener(type: string, listener: Listener): void {
    this.listeners.set(type, (this.listeners.get(type) ?? []).filter((item) => item !== listener))
  }

  emit(type: string, event: unknown = {}): void {
    for (const listener of this.listeners.get(type) ?? []) listener(event)
    const handler = (this as unknown as Record<string, unknown>)[`on${type}`]
    if (typeof handler === 'function') (handler as Listener).call(this, event)
  }
}

export class FakeXHR extends Listeners {
  static instances: FakeXHR[] = []

  upload = new Listeners()
  method = ''
  url = ''
  headers: Record<string, string> = {}
  withCredentials = false
  responseType = ''
  response: unknown = null
  responseText = ''
  status = 0
  body: unknown = null
  sent = false
  aborted = false
  private done = false

  open(method: string, url: string): void {
    this.method = method
    this.url = url
    FakeXHR.instances.push(this)
  }

  setRequestHeader(name: string, value: string): void {
    this.headers[name.toLowerCase()] = value
  }

  send(body: unknown): void {
    this.body = body
    this.sent = true
  }

  abort(): void {
    if (this.done) return
    this.done = true
    this.aborted = true
    this.emit('abort')
    this.emit('loadend')
  }

  progress(loaded: number, total: number): void {
    this.upload.emit('progress', { lengthComputable: true, loaded, total })
  }

  respond(status: number, body: unknown = ''): void {
    this.done = true
    this.status = status
    this.responseText = typeof body === 'string' ? body : JSON.stringify(body)
    this.response = this.responseType === 'json' ? (typeof body === 'string' ? null : body) : this.responseText
    this.emit('load')
    this.emit('loadend')
  }

  failNetwork(): void {
    this.done = true
    this.emit('error')
    this.emit('loadend')
  }
}

export function installFakeXhr(): void {
  FakeXHR.instances = []
  ;(globalThis as unknown as Record<string, unknown>).XMLHttpRequest = FakeXHR
}

/** requests lists the fake requests of one method, oldest first. */
export function requests(method: 'PUT' | 'POST'): FakeXHR[] {
  return FakeXHR.instances.filter((xhr) => xhr.method === method)
}

/** only returns the single request of a method. */
export function only(method: 'PUT' | 'POST'): FakeXHR {
  const found = requests(method)
  assert.equal(found.length, 1, `expected exactly one ${method} request, got ${found.length}`)
  return found[0]
}

export interface FakeClock {
  tick: (ms: number) => void
  restore: () => void
}

/** fakeTimers replaces the global setTimeout/clearTimeout with a manual clock. */
export function fakeTimers(): FakeClock {
  const realSet = globalThis.setTimeout
  const realClear = globalThis.clearTimeout
  const timers = new Map<number, { at: number; run: () => void }>()
  let now = 0
  let next = 0

  globalThis.setTimeout = ((run: () => void, ms = 0) => {
    timers.set(++next, { at: now + ms, run })
    return next
  }) as unknown as typeof setTimeout
  globalThis.clearTimeout = ((id: number) => {
    timers.delete(id)
  }) as unknown as typeof clearTimeout

  return {
    tick(ms) {
      const end = now + ms
      for (;;) {
        const due = [...timers].filter(([, timer]) => timer.at <= end).sort((a, b) => a[1].at - b[1].at)[0]
        if (!due) break
        timers.delete(due[0])
        now = due[1].at
        due[1].run()
      }
      now = end
    },
    restore() {
      globalThis.setTimeout = realSet
      globalThis.clearTimeout = realClear
    },
  }
}
