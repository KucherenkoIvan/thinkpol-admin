import { createContext, useContext } from 'react'
import type { Action } from './api'
import type { ActionResponse, LinkView, View } from './api.gen'

export type Layer = 'network' | 'overlay'
export type Tab = 'settings' | 'defaults' | 'health'
export type OpenWindow = { kind: 'node' | 'link' | 'sites'; on: string; tab: Tab; key: number }

// Desk is what the page remembers besides the view: nothing here is saved.
export type Desk = {
  layer: Layer
  selected: string // a node or a pair, or empty
  windows: OpenWindow[]
  panel: '' | 'publish' | 'maps' | 'defaults' | 'backups'
  renaming: string
}

// Hands never change, so that taking them renders nothing.
export type Hands = {
  // act tells the admin a refusal; its answer is false then, or what was added.
  act: (action: Action) => Promise<ActionResponse | false>
  change: (next: (desk: Desk) => Partial<Desk>) => void
  open: (kind: OpenWindow['kind'], on: string, tab?: Tab) => void
  publish: (action: Action) => void
}

export const HandsContext = createContext<Hands>(null!)
export const useHands = () => useContext(HandsContext)

export const isPair = (id: string) => id.includes('~')
export const ends = (pair: string) => pair.split('~')
export const cx = (...names: (string | false | undefined)[]) => names.filter(Boolean).join(' ')

// keep returns the old value when the new one says the same, all the way down,
// so that only what changed is rendered.
export function keep<T>(old: T, now: T): T {
  if (JSON.stringify(old) === JSON.stringify(now)) return old
  if (Array.isArray(old) && Array.isArray(now)) {
    const known = new Map(old.map((item, i) => [item?.id ?? i, item]))
    return now.map((item, i) => keep(known.get(item?.id ?? i), item)) as T
  }
  if (old && now && typeof old === 'object' && typeof now === 'object') {
    return Object.fromEntries(Object.entries(now).map(([key, value]) => [key, keep(old[key as keyof T], value)])) as T
  }
  return now
}

// published are the links of the live map at a node, or the link itself.
export const published = (view: View, on: string): LinkView[] =>
  view.links.filter((l) => l.state !== 'new' && [l.id, l.from, l.to].includes(on))

// hasHealth: this computer is in the space, and so is what it is about.
export const hasHealth = (view: View, on: string) => view.known > 0 && published(view, on).length > 0

export const nameOf = (view: View, id: string) => view.nodes.find((node) => node.id === id)?.name ?? ''
