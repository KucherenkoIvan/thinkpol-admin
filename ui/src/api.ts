import type { Drawing, PlaceRequest } from './api.gen'

// The link leaves the key in the address; localStorage shares it with the other tabs.
if (location.hash) {
  localStorage.setItem('key', location.hash.slice(1))
  history.replaceState(null, '', '/')
}
const url = (path: string) => `/api/${path}?key=${localStorage.getItem('key')}`

export function watchDrawing(show: (drawing: Drawing) => void) {
  const stream = new EventSource(url('drawing'))
  stream.onmessage = (event) => show(JSON.parse(event.data))
  return () => stream.close()
}

export async function moveMachine(id: string, place: PlaceRequest) {
  const response = await fetch(url(`machines/${id}/place`), { method: 'PUT', body: JSON.stringify(place) })
  if (!response.ok) throw new Error(`moving ${id}: ${response.status}`)
}
