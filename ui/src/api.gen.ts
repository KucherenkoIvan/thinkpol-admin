// Written by `make types` from the Go types. Don't edit.

export type View = {
  lacks: string
  name: string
  problem: string
  allow: string
  version: number
  restoredOf: number
  publishing: boolean
  nodeCount: number
  online: number
  known: number
  upToDate: number
  alarms: Alarm[]
  nodes: NodeView[]
  links: LinkView[]
  talks: TalkView[]
  routes: Route[]
  exitNodes: ExitNode[]
  changes: Change[]
  reconnect: string[]
  cutOff: string[]
  unsent: boolean
  cantBuild: string
  cantGoOut: string
  movedAway: boolean
  maps: MapSummary[]
  defaults: DefaultView[]
  canUndo: boolean
  canRedo: boolean
  machines: MachineView[]
  backup: BackupView
}

export type MachineView = {
  node: string
  ssh: string
  stage: string
  says: string
  card: string
  system: string
  drops: boolean
  bare: boolean
  switches: SwitchView[]
  asks: boolean
  address: string
  port: string
  site: string
  portCheck: CheckView
  siteCheck: CheckView
  steps: StepView[]
  canSetUp: boolean
  allows: string[]
}

export type SwitchView = {
  name: string
  on: boolean
  cant: string
}

export type CheckView = {
  state: string
  says: string
}

export type StepView = {
  name: string
  state: string
  says: string
}

export type Alarm = {
  on: string
  name: string
  says: string
  since: number
  affects: string[]
}

export type NodeView = {
  id: string
  name: string
  closedOff: boolean
  letsOut: boolean
  switches: HereSwitch[]
  icon: string
  x: number
  y: number
  state: string
  cutOff: boolean
  has: number
  upToDate: boolean
  network: string
  overlay: string
  hostname: string
  ipv4: string
  settings: Setting[]
  defaults: DefaultView[]
  oldAddress: string
  exitNode: string
  waiting: boolean
  invite: string
  inviteUrl: string
  expires: number
  joinCode: string
  asksLan: boolean
  asksTunnel: boolean
  hasExit: boolean
  noWay: string
  wrong: string
  health: NodeHealth
}

export type HereSwitch = {
  name: string
  on: boolean
  changed: boolean
  cant: string
}

export type Setting = {
  key: string
  value: string
  was: string
}

export type DefaultView = {
  key: string
  value: string
  own: boolean
  changed: boolean
  unlike: string[]
}

export type LinkView = {
  id: string
  from: string
  to: string
  state: string
  known: boolean
  down: boolean
  since: number
  inUse: string
  traffic: number
  transports: TransportView[]
  told: LinkTold[]
  suspend: string
  suspendChanged: boolean
  maySuspend: boolean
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
}

export type ExitNode = {
  server: string
  sites: string[]
  state: string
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
  delays: number[]
}

export type NodeHealth = {
  says: string
  since: number
  problems: string[]
  happened: Happened[]
}

export type Happened = {
  at: number
  link: string
  says: string
  wrong: boolean
}

export type LinkTold = {
  by: string
  state: string
  since: number
  transport: string
  failure: string
  delay: number
  speed: number
}

export type BackupView = {
  folder: string
  suggested: string
  problem: string
  of: number
}

export type ActionRequest = {
  do: string
  on: string
  to: string
  layer: string
  place: PlaceRequest
  lan: boolean
  tunnel: boolean
  option: string
  backup: string
  recoveryKey: string
}

export type PlaceRequest = {
  x: number
  y: number
}

export type ActionResponse = {
  added: string
  of: number
}

export type RecoveryKeyResponse = {
  space: string
  file: string
  text: string
}
