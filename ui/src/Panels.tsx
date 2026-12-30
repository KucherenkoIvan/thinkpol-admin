import { type PointerEvent, useEffect, useRef, useState } from 'react'
import type { View } from './api.gen'
import { Defaults } from './Defaults'
import { cx, type Desk, ends, hasHealth, isPair, type Layer, useHands } from './desk'
import type { Point } from './drawing'
import { Age, Field, Icon, KeyField, Mark, Section, when } from './parts'
import { Close } from './Windows'

const Eye = () => (
  <span className="eye">
    <Icon name="eye" />
  </span>
)

function SaveReport() {
  const { act } = useHands()
  return (
    <button className="flat" title="A file on the desktop to send to whoever helps you" onClick={() => void act({ do: 'report' })}>
      Save report
    </button>
  )
}

export function TopBar({ view, desk, connected }: { view: View; desk: Desk; connected: boolean }) {
  const { change } = useHands()
  const toggle = (panel: Desk['panel']) =>
    change((now) => ({ panel: now.panel === panel ? '' : panel, windows: [], selected: '' }))
  const { online, nodeCount, upToDate, changes } = view
  const publishing = isPublishing(view)
  const wrong = connected ? view.problem : 'disconnected'
  if (view.lacks === 'name' || view.lacks === 'keys')
    return (
      <header className="top">
        <div>
          <Eye />
          <h1>{view.name || 'tpol-admin'}</h1>
          <span className="trouble">{!connected && wrong}</span>
        </div>
        <div />
        <div>
          <SaveReport />
        </div>
      </header>
    )
  return (
    <header className="top">
      <div>
        <Eye />
        <h1>{view.name}</h1>
        <span role="status" className={cx(wrong && 'trouble')} title={wrong}>
          {wrong || (view.restoredOf > 0 && `backup · ${when(view.restoredOf)}`) || (view.known > 0 && `${online === nodeCount ? 'all ' : ''}${online} online`)}
        </span>
        <button className="flat" aria-label="Backups" aria-pressed={desk.panel === 'backups'} onClick={() => toggle('backups')}>
          <Icon name="key" />
          {(!view.backup.folder || view.backup.problem) && <span className="trouble">No backup</span>}
        </button>
      </div>
      <div className="layers" role="group" aria-label="Layer">
        {(['network', 'overlay'] as Layer[]).map((layer) => (
          <button key={layer} aria-pressed={desk.layer === layer} onClick={() => change((now) => showLayer(now, layer))}>
            {layer === 'network' ? 'Network' : 'Overlay'}
          </button>
        ))}
      </div>
      <div>
        <SaveReport />
        <button className="flat" aria-pressed={desk.panel === 'defaults'} onClick={() => toggle('defaults')}>
          Defaults
        </button>
        {view.version > 0 && (
          <button className="flat" aria-pressed={desk.panel === 'maps'} onClick={() => toggle('maps')}>
            Map {view.version}
            {upToDate < view.known && !publishing && <span className="mono"> on {upToDate} of {view.known}</span>}
          </button>
        )}
        <button className="publish" disabled={!toPublish(view) && !publishing} onClick={() => toggle('publish')}>
          {publishing ? 'Publishing' : 'Publish'}
          {changes.length > 0 && !publishing && <i>{changes.length}</i>}
        </button>
      </div>
    </header>
  )
}

// brings says that a first map is on its way to a machine over SSH. This computer gets it last.
const brings = (view: View, id: string) => view.unsent && view.machines.some((m) => m.node === id && m.stage === 'setting-up')

export const isPublishing = (view: View) => view.publishing || view.nodes.some(({ id }) => brings(view, id))

export const toPublish = (view: View) => view.changes.length > 0 || view.unsent || view.restoredOf > 0 || view.cantBuild !== ''

export const showLayer = (desk: Desk, layer: Layer): Partial<Desk> => ({
  layer,
  windows: [],
  selected: isPair(desk.selected) ? '' : desk.selected,
})

export function Alarm({ view }: { view: View }) {
  const { change, open } = useHands()
  const alarm = view.alarms[0]
  if (!alarm) return null
  return (
    <button
      className="alarm"
      onClick={() => {
        change((desk) => ({ ...showLayer(desk, 'network'), panel: '' }))
        open(isPair(alarm.on) ? 'link' : 'node', alarm.on, 'health')
      }}
    >
      <span>{alarm.name}</span>
      <span className="mono">
        {alarm.says} {alarm.since > 0 && <Age since={alarm.since} />}
      </span>
      <span>{alarm.affects.join(', ')}</span>
    </button>
  )
}

export function Panel({ view, desk }: { view: View; desk: Desk }) {
  const { change } = useHands()
  if (!desk.panel) return null
  const publishing = desk.panel === 'publish'
  const goingOut = isPublishing(view)
  if (publishing && !goingOut && !toPublish(view)) return null
  const title = publishing ? `Map ${view.version + (goingOut || view.unsent ? 0 : 1)}` : { maps: 'Maps', defaults: 'Defaults', backups: 'Backups' }[desk.panel as 'maps' | 'defaults' | 'backups']
  return (
    <section className="window panel" role="dialog" aria-label={title}>
      <header>
        <b>{title}</b>
        <Close close={() => change(() => ({ panel: '', selected: '' }))} />
      </header>
      {desk.panel === 'defaults' ? <Defaults of={view.defaults} /> : desk.panel === 'backups' ? <Backups view={view} /> : !publishing ? <Maps view={view} /> : goingOut ? <Holders view={view} /> : view.unsent ? <Unsent /> : <Changes view={view} />}
    </section>
  )
}

function Backups({ view: { backup } }: { view: View }) {
  const { act } = useHands()
  const [key, setKey] = useState('')
  const [opened, setOpened] = useState(0)
  const type = (text: string) => {
    setKey(text)
    setOpened(0)
  }
  const check = async () => {
    const answer = await act({ do: 'check-backup', recoveryKey: key })
    if (!answer) return
    type('')
    setOpened(answer.of)
  }
  return (
    <>
      <Section>
        <label className="row">
          <span>Folder</span>
          <Field className="mono folder" value={backup.folder} placeholder={backup.suggested} save={(to) => ({ do: 'keep-backups', to })} />
        </label>
        {backup.problem && <p className="trouble">{backup.problem}</p>}
        {backup.of > 0 && (
          <div className="row">
            <span>Last map</span>
            <span className="mono">{when(backup.of)}</span>
          </div>
        )}
      </Section>
      <form
        onSubmit={(event) => {
          event.preventDefault()
          void check()
        }}
      >
        <Section>
          <KeyField value={key} type={type} />
        </Section>
        <footer>
          {opened > 0 && <span>Opens the backup · {when(opened)}</span>}
          <button className="button main" disabled={!key || !backup.folder}>
            Check
          </button>
        </footer>
      </form>
    </>
  )
}

// Unsent is a map that is made and not out: it goes before another is made.
function Unsent() {
  const { publish } = useHands()
  return (
    <footer>
      <span className="trouble">Not sent</span>
      <button className="button main" onClick={() => publish({ do: 'publish' })}>
        Send
      </button>
    </footer>
  )
}

function Changes({ view }: { view: View }) {
  const { act, change, publish } = useHands()
  const { changes, reconnect, cutOff, cantBuild, cantGoOut } = view
  const anyway = cutOff.length > 0 && !cantGoOut
  // what the line under the hand is about steps forward on the canvas
  const point = (on: string) =>
    change((desk) => ({ selected: on, layer: isPair(on) && !view.links.some((l) => l.id === on) ? 'overlay' : desk.layer }))
  return (
    <>
      <ul className="list" onMouseLeave={() => change(() => ({ selected: '' }))}>
        {changes.map(({ id, sign, words, on }) => (
          <li key={id} onMouseEnter={() => point(on)}>
            <i>{sign}</i>
            <span>{words.map(({ text, quiet }, i) => (quiet ? <em key={i}> {text} </em> : text))}</span>
            <button className="small" aria-label="Take back" onClick={() => act({ do: 'take-back', on: id })} onFocus={() => point(on)}>
              ↶
            </button>
          </li>
        ))}
      </ul>
      <dl>
        {cantBuild && <dt>Error</dt>}
        {cantBuild && <dd className="trouble">{cantBuild}</dd>}
        <dt>Reconnect</dt>
        <dd>{reconnect.join(', ') || 'none'}</dd>
        <dt>Cut off</dt>
        <dd className={cx(cutOff.length > 0 && 'trouble')}>{cutOff.join(', ') || 'none'}</dd>
        {cantGoOut && <dd className="trouble">{cantGoOut}</dd>}
        {view.movedAway && (
          <dd>
            <button className="button" onClick={() => act({ do: 'keep-old-addresses' })}>
              Keep the old address too
            </button>
          </dd>
        )}
      </dl>
      <footer>
        <button className="button" disabled={!changes.length} onClick={() => act({ do: 'take-all-back' })}>
          Take all back
        </button>
        <button className={cx('button main', anyway && 'danger')} disabled={cantGoOut !== ''} onClick={() => publish({ do: 'publish', to: anyway ? 'anyway' : '' })}>
          {anyway ? 'Publish anyway' : 'Publish'}
        </button>
      </footer>
    </>
  )
}

// Holders is who has the newest map, of those that it is known of.
function Holders({ view }: { view: View }) {
  return (
    <ul className="list">
      {view.nodes.flatMap(({ id, name, closedOff, has, upToDate }) => {
        const coming = brings(view, id)
        if (!has && !coming) return []
        const down = closedOff && !upToDate && view.alarms.some((alarm) => ends(alarm.on).includes(id))
        return (
          <li key={id}>
            <Mark of={upToDate && !coming ? 'ok' : down ? 'broken' : 'coming'} />
            <span>{name}</span>
            <span className="mono">{down ? 'no answer' : has || ''}</span>
          </li>
        )
      })}
    </ul>
  )
}

function Maps({ view }: { view: View }) {
  const { act, change } = useHands()
  const restore = async (version: number) => {
    if ((await act({ do: 'restore', on: String(version) })) !== false) change(() => ({ panel: 'publish' }))
  }
  return (
    <>
      {view.upToDate < view.known && <Holders view={view} />}
      <ul className="list maps">
        {view.maps.map(({ version, at, title }, i) => (
          <li key={version}>
            <span>
              <b className="mono">{version}</b> {title}
              <em>{when(at)}</em>
            </span>
            {i ? (
              <button className="button" onClick={() => restore(version)}>
                Restore
              </button>
            ) : (
              <span className="mono">live</span>
            )}
          </li>
        ))}
      </ul>
    </>
  )
}

export type Kind = 'device' | 'node'
type ToolsProps = { view: View; add: (kind: Kind, at?: Point) => void; addComputer: () => void }

export function Tools({ view, add, addComputer }: ToolsProps) {
  const { act } = useHands()
  return (
    <div className="tools">
      <div className="palette">
        {view.lacks === 'computer' && (
          <button onClick={addComputer}>
            <Icon name="laptop" />
            This computer
          </button>
        )}
        <Adder add={(at) => add('device', at)} icon="laptop" label="Device" />
        <Adder add={(at) => add('node', at)} icon="server" label="Node" />
      </div>
      <button className="button square" aria-label="Undo" disabled={!view.canUndo} onClick={() => act({ do: 'undo' })}>
        <Icon name="undo" />
      </button>
      <button className="button square" aria-label="Redo" disabled={!view.canRedo} onClick={() => act({ do: 'redo' })}>
        <Icon name="redo" />
      </button>
      <button className="button" onClick={() => act({ do: 'arrange' })}>
        Arrange
      </button>
    </div>
  )
}

// Adder adds one where it is dropped, or in the next free place when pressed.
function Adder({ add, icon, label }: { add: (at?: Point) => void; icon: string; label: string }) {
  const [at, setAt] = useState<Point>()
  const start = useRef<Point | null>(null)
  const dragged = useRef(false)
  const move = (event: PointerEvent) => {
    const from = start.current
    if (!from || (!at && Math.hypot(event.clientX - from.x, event.clientY - from.y) <= 4)) return
    setAt({ x: event.clientX, y: event.clientY })
  }
  return (
    <>
      <button
        onPointerDown={(event) => {
          start.current = { x: event.clientX, y: event.clientY }
          dragged.current = false
          event.currentTarget.setPointerCapture(event.pointerId)
        }}
        onPointerMove={move}
        onPointerUp={() => {
          dragged.current = !!at
          if (at) add(at)
        }}
        onLostPointerCapture={() => {
          start.current = null
          setAt(undefined)
        }}
        onClick={(event) => (!event.detail || !dragged.current) && add()} // no detail: a key
      >
        <Icon name={icon} />
        {label}
      </button>
      {at && (
        <div className="tag" style={{ left: at.x + 12, top: at.y + 12 }}>
          {label.toLowerCase()}
        </div>
      )}
    </>
  )
}

export type MenuAt = Point & { id: string }

export function Menu({ menu, view, close }: { menu: MenuAt; view: View; close: () => void }) {
  const { act, change, open } = useHands()
  const list = useRef<HTMLDivElement>(null)
  useEffect(() => {
    list.current?.querySelector('button')?.focus()
    const outside = (event: Event) => list.current?.contains(event.target as globalThis.Node) || close()
    document.addEventListener('pointerdown', outside, true)
    return () => document.removeEventListener('pointerdown', outside, true)
  }, [close])
  const node = view.nodes.find((n) => n.id === menu.id)
  if (!node) return null
  const item = (label: string, press: () => void) => (
    <button
      role="menuitem"
      onClick={() => {
        close()
        press()
      }}
    >
      {label}
    </button>
  )
  return (
    <div ref={list} className="menu" role="menu" style={{ left: menu.x, top: menu.y }}>
      {item('Rename', () => change(() => ({ renaming: node.id })))}
      {hasHealth(view, node.id) && item('Health', () => open('node', node.id, 'health'))}
      {item('Remove', () => void act({ do: 'remove', on: node.id }))}
    </div>
  )
}
