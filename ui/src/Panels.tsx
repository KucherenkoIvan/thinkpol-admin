import { type PointerEvent, useEffect, useRef, useState } from 'react'
import { getScenes, playScene } from './api'
import type { NodeView, Scene, View } from './api.gen'
import { cx, type Desk, isPair, type Layer, useHands } from './desk'
import type { Point } from './drawing'
import { Age, Icon, Mark, when } from './parts'
import { Close } from './Windows'

// Scenes are the example's: what may happen to a network, played on demand.
export function Scenes({ view }: { view: View }) {
  const [scenes, setScenes] = useState<Scene[]>([])
  useEffect(() => void getScenes().then((all) => all && setScenes(all)), [view])
  if (!scenes.length) return null
  return (
    <nav className="scenes" aria-label="Example">
      <b>Example</b>
      {scenes.map(({ id, label, on, ready }) => (
        <button key={id} aria-pressed={on} disabled={!ready} onClick={() => playScene(id)}>
          {label}
        </button>
      ))}
    </nav>
  )
}

export function TopBar({ view, desk, connected }: { view: View; desk: Desk; connected: boolean }) {
  const { change } = useHands()
  const toggle = (panel: Desk['panel']) =>
    change((now) => ({ panel: now.panel === panel ? '' : panel, windows: [], selected: '' }))
  const { online, machines, upToDate, publishing, changes } = view
  const down = view.alarms.some((alarm) => !isPair(alarm.on))
  return (
    <header className="top">
      <div>
        <h1>{view.name}</h1>
        <span role="status" className={cx((down || !connected) && 'trouble')}>
          {!connected ? 'disconnected' : online === machines ? `all ${online} online` : `${online} of ${machines} online`}
        </span>
      </div>
      <div className="layers" role="group" aria-label="Layer">
        {(['network', 'overlay'] as Layer[]).map((layer) => (
          <button key={layer} aria-pressed={desk.layer === layer} onClick={() => change((now) => showLayer(now, layer))}>
            {layer === 'network' ? 'Network' : 'Overlay'}
          </button>
        ))}
      </div>
      <div>
        <button className="flat" aria-pressed={desk.panel === 'maps'} onClick={() => toggle('maps')}>
          Map {view.version}
          {upToDate < machines && !publishing && <span className="mono"> on {upToDate} of {machines}</span>}
        </button>
        <button className="publish" disabled={!changes.length && !publishing} onClick={() => toggle('publish')}>
          {publishing ? 'Publishing' : 'Publish'}
          {changes.length > 0 && !publishing && <i>{changes.length}</i>}
        </button>
      </div>
    </header>
  )
}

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
        no answer <Age since={alarm.since} />
      </span>
      <span>{alarm.affects.join(', ')}</span>
    </button>
  )
}

export function Panel({ view, desk }: { view: View; desk: Desk }) {
  const { change } = useHands()
  if (!desk.panel) return null
  const publishing = desk.panel === 'publish'
  if (publishing && !view.publishing && !view.changes.length) return null
  const title = publishing ? `Map ${view.version + 1}` : 'Maps'
  return (
    <section className="window panel" role="dialog" aria-label={title}>
      <header>
        <b>{title}</b>
        <Close close={() => change(() => ({ panel: '', selected: '' }))} />
      </header>
      {publishing ? view.publishing ? <Holders view={view} /> : <Changes view={view} /> : <Maps view={view} />}
    </section>
  )
}

function Changes({ view }: { view: View }) {
  const { act, change, publish } = useHands()
  const { changes, reconnect, cutOff } = view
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
        <dt>Reconnect</dt>
        <dd>{reconnect.join(', ') || 'none'}</dd>
        <dt>Cut off</dt>
        <dd className={cx(cutOff.length > 0 && 'trouble')}>{cutOff.join(', ') || 'none'}</dd>
        {view.movedAway && (
          <dd>
            <button className="button" onClick={() => act({ do: 'keep-old-addresses' })}>
              Keep the old address too
            </button>
          </dd>
        )}
      </dl>
      <footer>
        <button className="button" onClick={() => act({ do: 'take-all-back' })}>
          Take all back
        </button>
        <button className={cx('button main', cutOff.length > 0 && 'danger')} onClick={() => publish({ do: 'publish' })}>
          {cutOff.length ? 'Publish anyway' : 'Publish'}
        </button>
      </footer>
    </>
  )
}

const published = (node: NodeView) => node.state !== 'new'

// Holders is who has the newest map.
function Holders({ view }: { view: View }) {
  return (
    <ul className="list">
      {view.nodes.filter(published).map(({ id, name, has, upToDate, trouble }) => (
        <li key={id}>
          <Mark of={upToDate ? 'ok' : trouble === 'broken' ? 'broken' : trouble === 'off' ? 'off' : 'coming'} />
          <span>{name}</span>
          <span className="mono">{upToDate || !trouble ? has || '–' : trouble === 'broken' ? 'no answer' : 'offline'}</span>
        </li>
      ))}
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
      {view.upToDate < view.machines && <Holders view={view} />}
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

type ToolsProps = { view: View; add: (kind: string, at?: Point) => void }

export function Tools({ view, add }: ToolsProps) {
  const { act } = useHands()
  return (
    <div className="tools">
      <div className="palette">
        <Adder kind="device" icon="laptop" label="Device" add={add} />
        <Adder kind="server" icon="server" label="Server" add={add} />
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

// Adder adds a node where it is dropped, or in the next free place when pressed.
function Adder({ kind, icon, label, add }: { kind: string; icon: string; label: string; add: ToolsProps['add'] }) {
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
          if (at) add(kind, at)
        }}
        onLostPointerCapture={() => {
          start.current = null
          setAt(undefined)
        }}
        onClick={(event) => (!event.detail || !dragged.current) && add(kind)} // no detail: a key
      >
        <Icon name={icon} />
        {label}
      </button>
      {at && (
        <div className="tag" style={{ left: at.x + 12, top: at.y + 12 }}>
          {kind}
        </div>
      )}
    </>
  )
}

export type MenuAt = Point & { id: string }

export function Menu({ menu, node, close }: { menu: MenuAt; node?: NodeView; close: () => void }) {
  const { act, change, open } = useHands()
  const list = useRef<HTMLDivElement>(null)
  useEffect(() => {
    list.current?.querySelector('button')?.focus()
    const outside = (event: Event) => list.current?.contains(event.target as globalThis.Node) || close()
    document.addEventListener('pointerdown', outside, true)
    return () => document.removeEventListener('pointerdown', outside, true)
  }, [close])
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
      {node.state !== 'new' && item('Health', () => open('node', node.id, 'health'))}
      {item('Remove', () => void act({ do: 'remove', on: node.id }))}
    </div>
  )
}
