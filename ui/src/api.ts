import type { Drawing, PlaceRequest } from './api.gen'

const url = (path: string) => `/api/${path}?key=${localStorage.getItem('key')}` // stored by public/open.js

// watchDrawing holds the live stream only while the tab is visible: browsers
// allow six connections to a host, all tabs together.
export function watchDrawing(show: (drawing: Drawing) => void, setConnected: (connected: boolean) => void) {
  let stream: EventSource | undefined
  const close = () => stream?.close()
  const follow = () => {
    close()
    if (document.hidden) return
    stream = new EventSource(url('drawing'))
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

// the newest place of each machine that isn't saved yet
const unsaved = new Map<string, PlaceRequest>()

export const isUnsaved = (id: string) => unsaved.has(id)

// moveMachine saves one place at a time, so that they arrive in order.
export async function moveMachine(id: string, place: PlaceRequest, onFailure: () => void) {
  const saving = unsaved.size > 0
  unsaved.delete(id) // so that the new place goes to the end, where the loop finds it
  unsaved.set(id, place)
  if (saving) return // the loop below is running and will come to it
  for (const [id, place] of unsaved) {
    const saved = await fetch(url(`machines/${id}/place`), { method: 'PUT', body: JSON.stringify(place) }).then(
      (response) => response.ok,
      () => false,
    )
    if (unsaved.get(id) !== place) continue // moved again meanwhile
    unsaved.delete(id)
    if (!saved) onFailure()
  }
}
