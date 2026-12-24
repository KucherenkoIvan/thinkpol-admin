// Written by `make types` from the Go types. Don't edit.

export type View = {
  name: string
  version: number
  publishing: boolean
  machines: number
  online: number
  upToDate: number
  alarms: Alarm[]
  nodes: NodeView[]
  links: LinkView[]
  talks: TalkView[]
  routes: Route[]
  exits: Exit[]
  changes: Change[]
  reconnect: string[]
  cutOff: string[]
  movedAway: boolean
  maps: MapSummary[]
  canUndo: boolean
  canRedo: boolean
}

export type Alarm = {
  on: string
  name: string
  since: number
  affects: string[]
}

export type NodeView = {
  id: string
  name: string
  kind: string
  icon: string
  x: number
  y: number
  state: string
  trouble: string
  since: number
  cutOff: boolean
  has: number
  upToDate: boolean
  network: string
  overlay: string
  hostname: string
  ipv4: string
  settings: Setting[]
  oldAddress: string
  exit: string
  waiting: boolean
  invite: string
  inviteUrl: string
  expires: number
  code: string
}

export type Setting = {
  key: string
  value: string
  was: string
}

export type LinkView = {
  id: string
  from: string
  to: string
  state: string
  trouble: string
  since: number
  alone: boolean
  inUse: string
  traffic: number
  transports: TransportView[]
}

export type TransportView = {
  name: string
  on: boolean
  changed: boolean
  says: string
}

export type TalkView = {
  id: string
  a: string
  b: string
  state: string
}

export type Route = {
  device: string
  server: string
  sites: boolean
  state: string
  broken: boolean
}

export type Exit = {
  server: string
  sites: string[]
  state: string
  broken: boolean
}

export type Change = {
  id: string
  sign: string
  words: Word[]
  on: string
}

export type Word = {
  text: string
  quiet: boolean
}

export type MapSummary = {
  version: number
  at: number
  title: string
}

export type Pull = {
  to: string
  says: string
  can: boolean
}

export type Samples = {
  loss: number
  delays: number[]
}

export type Scene = {
  id: string
  label: string
  on: boolean
  ready: boolean
}

export type ActionRequest = {
  do: string
  on: string
  to: string
  layer: string
  place: PlaceRequest
}

export type PlaceRequest = {
  x: number
  y: number
}

export type ActionResponse = {
  added: string
}
