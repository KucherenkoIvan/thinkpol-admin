import '@xyflow/react/dist/base.css'
import './look.css'
import './main.css'
import { ReactFlowProvider, useReactFlow } from '@xyflow/react'
import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { createRoot } from 'react-dom/client'
import { send, watchView } from './api'
import type { View } from './api.gen'
import { Canvas } from './Canvas'
import { type Desk, type Hands, HandsContext, isPair, keep } from './desk'
import { CARD, type Places, type Point } from './drawing'
import { RecoveryKey, SpaceName, ThisComputer } from './NewSpace'
import { Alarm, isPublishing, type Kind, Menu, type MenuAt, Panel, showLayer, Tools, TopBar, toPublish } from './Panels'
import { Windows } from './Windows'

const clean: Desk = { layer: 'network', selected: '', windows: [], panel: '', renaming: '' }
let windows = 0

function App() {
  const [view, setView] = useState<View>()
  const [connected, setConnected] = useState(true)
  const [desk, setDesk] = useState(clean)
  const [menu, setMenu] = useState<MenuAt>()
  const [refusal, setRefusal] = useState<Point & { text: string; count: number }>()
  const [addsComputer, setAddsComputer] = useState<boolean>()
  const places = useRef<Places>(new Map())
  const lastTouched = useRef<Point>({ x: 0, y: 0 })

  const looks = desk.windows.some((w) => w.tab === 'health')
  useEffect(() => watchView(looks, (now) => setView((before) => keep(before, now)), setConnected), [looks])

  const hands = useMemo<Hands>(() => {
    const change: Hands['change'] = (next) => setDesk((now) => ({ ...now, ...next(now) }))
    const act: Hands['act'] = async (action) => {
      const answer = await send(action)
      if (answer.refused === undefined) return answer
      setRefusal((before) => ({ ...lastTouched.current, text: answer.refused, count: (before?.count ?? 0) + 1 }))
      return false
    }
    return {
      act,
      change,
      // the sites open beside what is there; a node or a link takes its place
      open: (kind, on, tab = 'settings') =>
        change((now) => {
          const there = now.windows.find((w) => w.kind === kind && w.on === on)
          const window = { ...(there ?? { kind, on, key: ++windows }), tab }
          if (kind === 'sites') return { windows: [...now.windows.filter((w) => w !== there), window] }
          return { windows: [window], selected: on, panel: '', renaming: '' }
        }),
      publish: (action) => {
        change(() => ({ selected: '', windows: [], panel: action.do === 'publish' ? 'publish' : '' })) // not once it is done: the admin may have opened more by then
        void act(action)
      },
    }
  }, [])
  const { act, change } = hands

  // The panel stays until the map is out, and turns into what was changed since, or who doesn't have it.
  const wasPublishing = useRef(false)
  useEffect(() => {
    if (!view) return
    const publishing = isPublishing(view)
    const done = wasPublishing.current
    wasPublishing.current = publishing
    if (publishing || toPublish(view)) return
    change(({ panel }) => (panel === 'publish' ? { panel: done && view.upToDate < view.known ? 'maps' : '' } : {}))
  }, [view, change])

  // A refusal is said where the admin pressed or typed, until they go on.
  useEffect(() => {
    const press = (event: PointerEvent) => {
      lastTouched.current = { x: event.clientX + 12, y: event.clientY + 16 }
      setRefusal((now) => now && { ...now, text: '' })
    }
    const focus = (event: FocusEvent) => {
      if (!(event.target instanceof HTMLInputElement)) return
      const box = event.target.getBoundingClientRect()
      lastTouched.current = { x: box.left, y: box.bottom + 4 }
    }
    document.addEventListener('pointerdown', press, true)
    document.addEventListener('focusin', focus)
    return () => {
      document.removeEventListener('pointerdown', press, true)
      document.removeEventListener('focusin', focus)
    }
  }, [])

  useEffect(() => {
    const onKey = (event: KeyboardEvent) => {
      if (event.target instanceof HTMLInputElement || event.target instanceof HTMLSelectElement) return
      const { key } = event
      setRefusal((now) => now && { ...now, text: '' })
      if ((event.metaKey || event.ctrlKey) && key.toLowerCase() === 'z') {
        event.preventDefault()
        void act({ do: event.shiftKey ? 'redo' : 'undo' })
      } else if (event.metaKey || event.ctrlKey || event.altKey) {
        return
      } else if (key === 'Escape') {
        setMenu(undefined)
        change(() => ({ ...clean, layer: desk.layer }))
      } else if ((key === 'Delete' || key === 'Backspace') && desk.selected) {
        void act({ do: isPair(desk.selected) ? 'unlink' : 'remove', on: desk.selected })
        change(() => ({ selected: '' }))
      } else if (key === '1' || key === '2') {
        change((now) => showLayer(now, key === '1' ? 'network' : 'overlay'))
      }
    }
    document.addEventListener('keydown', onKey)
    return () => document.removeEventListener('keydown', onKey)
  }, [act, change, desk.layer, desk.selected])

  const { screenToFlowPosition } = useReactFlow()
  const add = async (kind: Kind, at?: Point) => {
    const spot = at && screenToFlowPosition(at)
    const place = spot && { x: spot.x - CARD.width / 2, y: spot.y - CARD.height / 2 }
    const answer = await act({ do: kind === 'node' ? 'add-machine' : 'add', place })
    const id = answer && answer.added
    if (id) change(() => ({ selected: id, renaming: kind === 'device' ? id : '', windows: [], panel: '' }))
    if (id && kind === 'node') {
      change((desk) => showLayer(desk, 'network'))
      hands.open('node', id)
    }
  }
  const closeMenu = useCallback(() => setMenu(undefined), [])

  if (!view) return <p className="empty">{!connected && 'disconnected'}</p>
  const begins = view.lacks === 'name' || view.lacks === 'keys'
  return (
    <HandsContext value={hands}>
      <TopBar view={view} desk={desk} connected={connected} />
      <Alarm view={view} />
      {begins ? (
        <main>{view.lacks === 'name' ? <SpaceName /> : <RecoveryKey view={view} />}</main>
      ) : (
        <main>
          <Canvas view={view} desk={desk} places={places} refused={refusal?.count ?? 0} showMenu={(id, at) => setMenu({ id, ...at })} />
          <Tools view={view} add={add} addComputer={() => setAddsComputer(true)} />
          <Windows view={view} desk={desk} places={places} />
          {view.lacks === 'computer' && (addsComputer ?? (!view.nodes.length || view.restoredOf > 0)) && <ThisComputer view={view} close={() => setAddsComputer(false)} />}
          <Panel view={view} desk={desk} />
        </main>
      )}
      {menu && <Menu menu={menu} view={view} close={closeMenu} />}
      {refusal?.text && (
        <div
          className="tag"
          role="alert"
          ref={(tag) => {
            if (!tag) return
            tag.style.left = `${Math.max(8, Math.min(refusal.x, window.innerWidth - tag.offsetWidth - 8))}px`
            tag.style.top = `${Math.max(8, Math.min(refusal.y, window.innerHeight - tag.offsetHeight - 8))}px`
          }}
        >
          {refusal.text}
        </div>
      )}
    </HandsContext>
  )
}

createRoot(document.getElementById('root')!).render(
  <ReactFlowProvider>
    <App />
  </ReactFlowProvider>,
)
