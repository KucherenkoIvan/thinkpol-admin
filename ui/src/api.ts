import type { ActionRequest, ActionResponse, Pull, RecoveryKeyResponse, Samples, View } from './api.gen'

const url = (path: string) => `/api/${path}?key=${localStorage.getItem('key')}` // stored by public/open.js

// watchView holds the live stream only while the tab is visible: browsers
// allow six connections to a host, all tabs together. The nodes are asked how they are for
// as long as it is open, and with looks again and again.
export function watchView(looks: boolean, show: (view: View) => void, setConnected: (connected: boolean) => void) {
  let stream: EventSource | undefined
  const close = () => stream?.close()
  const follow = () => {
    close()
    if (document.hidden) return
    stream = new EventSource(url('view') + (looks ? '&look=1' : ''))
    stream.onmessage = (event) => {
      setConnected(true)
      show(JSON.parse(event.data))
    }
    stream.onerror = () => setConnected(false)
  }
  follow()
  document.addEventListener('visibilitychange', follow)
  return () => {
    document.removeEventListener('visibilitychange', follow)
    close()
  }
}

export type Action = Partial<ActionRequest> & { do: string }
export type Answer = (ActionResponse & { refused?: undefined }) | { refused: string }

let last: Promise<unknown> = Promise.resolve()

// send does one thing at a time, so that they arrive in order.
export function send(action: Action): Promise<Answer> {
  const answer = last.then(() => post(action))
  last = answer
  return answer
}

async function post(action: Action): Promise<Answer> {
  try {
    const response = await fetch(url('actions'), { method: 'POST', body: JSON.stringify(action) })
    const body = await response.json()
    if (response.ok) return body as ActionResponse
    const reason: string | undefined = body.error.details?.reason
    return { refused: reason ?? (body.error.code === 'not_found' ? 'it is no longer there' : 'not saved') }
  } catch {
    return { refused: 'not saved' }
  }
}

async function get<T>(path: string): Promise<T | undefined> {
  try {
    const response = await fetch(url(path))
    return response.ok ? await response.json() : undefined
  } catch {
    return undefined
  }
}

export const getPulls = (layer: string, from: string) => get<Pull[]>(`pulls/${layer}/${from}`)
export const getRecoveryKey = () => get<RecoveryKeyResponse>('recovery-key')
export const getAddresses = () => get<string[]>('addresses')
export const getSamples = (link: string) => get<Samples>(`samples/${link}`)
