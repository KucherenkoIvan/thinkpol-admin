import {
  Background,
  type ConnectionLineComponentProps,
  type Edge,
  type EdgeProps,
  Handle,
  type Node,
  type NodeProps,
  type OnNodesChange,
  Position,
  ReactFlow,
  useConnection,
  useNodesState,
  useReactFlow,
  useReactFlowStoreApi,
} from '@xyflow/react'
import { type CSSProperties, memo, type MouseEvent, type RefObject, useEffect, useMemo, useRef, useState } from 'react'
import { getPulls } from './api'
import type { LinkView, NodeView, Pull, View } from './api.gen'
import { type Desk, cx, isPair, keep, type Layer, useHands } from './desk'
import { CARD, bounds, fit, heightOf, line, linkEnds, middle, type Places, type Point } from './drawing'
import { Overlay } from './Overlay'
import { Field, Icon, Switch } from './parts'

type CardData = {
  node: NodeView
  says: string
  look: string
  chip: string
  chipLook: string
  version: string
  renaming: boolean
}
type CardNode = Node<CardData, 'card'>
type WireData = { link: LinkView; path: string; middle: Point; look: string }
type WireEdge = Edge<WireData, 'wire'>
type Pulling = { from: string; layer: Layer; answers: Pull[] }

const Card = memo(function Card({ data }: NodeProps<CardNode>) {
  const { node, says, look, chip, chipLook, version, renaming } = data
  const { change } = useHands()
  const asks = node.invite === 'opened'
  return (
    <div className={cx('card', look, asks && 'asks')}>
      <Handle type="target" id="card" position={Position.Left} className="cover" isConnectableStart={false} />
      <span className="picture">
        <Icon name={node.icon} />
      </span>
      <span className="text">
        {renaming ? (
          <Field
            className="name nodrag nopan"
            aria-label="Name"
            autoFocus
            onFocus={(event) => event.currentTarget.select()}
            onClick={(event) => event.stopPropagation()} // or the card opens
            value={node.name}
            save={(to) => ({ do: 'rename', on: node.id, to })}
            done={() => change((desk) => (desk.renaming === node.id ? { renaming: '' } : {}))}
          />
        ) : (
          <b>{node.name}</b>
        )}
        {asks ? (
          <span className="code">{node.joinCode}</span>
        ) : (
          <span className="says">{says}</span>
        )}
      </span>
      {node.state !== 'gone' && (
        <Handle type="source" position={Position.Right} className="plug" isConnectableEnd={false} title={`Pull a line from ${node.name}`} />
      )}
      {asks && (
        <Answer key={node.joinCode} node={node} />
      )}
      {chip && <span className={cx('chip', chipLook)}>{chip}</span>}
      {version && <span className={cx('version', version.startsWith('✓') && 'ok')}>{version}</span>}
    </div>
  )
})

function Answer({ node }: { node: NodeView }) {
  const { act, publish } = useHands()
  const [lan, setLan] = useState(node.asksLan)
  const [chosen, setTunnel] = useState<boolean>()
  const tunnel = node.hasExit && !node.noWay && (chosen ?? (node.asksTunnel || node.exitNode !== ''))
  return (
    <span className="answer nodrag nopan" onClick={(event) => event.stopPropagation()}>
      <span>
        LAN
        <Switch label="LAN" on={lan} press={() => setLan(!lan)} />
      </span>
      {node.hasExit && (
        <span className={cx(node.noWay && 'no-way')} title={node.noWay && `No way to ${node.noWay}`}>
          <span className="cut">{node.noWay ? `No way to ${node.noWay}` : 'Tunnel'}</span>
          <Switch label="Tunnel" on={tunnel} disabled={node.noWay !== ''} press={() => setTunnel(!tunnel)} />
        </span>
      )}
      <button className="button main" onClick={() => publish({ do: 'approve', on: node.id, to: node.joinCode, lan, tunnel })}>
        Approve
      </button>
      <button className="button" onClick={() => act({ do: 'decline', on: node.id })}>
        Decline
      </button>
    </span>
  )
}

const Wire = memo(function Wire({ data }: EdgeProps<WireEdge>) {
  const { link, path, look } = data!
  const busy = Math.min(3, Math.log2(1 + link.traffic) * 0.72)
  return (
    <g className={cx('wire', look)} style={{ '--busy': `${busy.toFixed(1)}px`, '--pace': `${(3 - Math.min(2, busy * 0.7)).toFixed(1)}s` } as CSSProperties}>
      <path className="line" d={path} />
      {look.includes('busy') && <path className="flow" d={path} />}
      <path className="press" d={path} />
    </g>
  )
})

const nodeTypes = { card: Card }
const edgeTypes = { wire: Wire }

function cardData(view: View, node: NodeView, desk: Desk, pulling: Pulling | null): CardData {
  const { layer, selected, renaming } = desk
  const gone = node.state === 'gone'
  const machine = view.machines.find((m) => m.node === node.id)
  const link =
    layer === 'network' && selected && !isPair(selected)
      ? view.links.find((l) => l.state !== 'gone' && [l.from, l.to].includes(selected) && [l.from, l.to].includes(node.id))
      : undefined
  let chip = ''
  let chipLook = ''
  if (node.cutOff && !gone) {
    chip = 'cut off'
    chipLook = 'broken'
  } else if (link && node.id !== selected) {
    chip = link.down ? 'no answer' : link.inUse
    chipLook = link.down ? 'broken' : link.state === 'new' ? 'new' : ''
  }
  let version = ''
  if (!gone && node.has && (view.publishing || !node.upToDate)) {
    version = `${node.upToDate ? '✓ ' : ''}${node.has}`
  }
  let look = related(view, node.id, desk) ? '' : 'dim'
  if (pulling) {
    const answer = pulling.answers.find((pull) => pull.to === node.id)
    look = node.id === pulling.from ? 'selected' : answer?.can ? 'can' : 'dim'
  } else if (selected === node.id) {
    look = 'selected'
  }
  return {
    node: { ...node, x: 0, y: 0 }, // its place is the canvas's business
    says: machine?.card || node[layer],
    look: cx(node.closedOff && 'closed-off', node.state, (node.wrong || ['stopped', 'refused', 'no-key'].includes(machine?.stage ?? '')) && 'broken', look),
    chip,
    chipLook,
    version,
    renaming: renaming === node.id,
  }
}

// related nodes stay as they are while something is selected; the others step back.
function related(view: View, id: string, { selected, layer }: Desk) {
  if (!selected || selected === id) return true
  if (isPair(selected)) return selected.split('~').includes(id)
  const both = (a: string, b: string) => (a === selected && b === id) || (b === selected && a === id)
  if (layer === 'network') return view.links.some((l) => both(l.from, l.to))
  return view.talks.some((t) => t.state !== 'gone' && both(t.a, t.b)) || view.routes.some((r) => both(r.device, r.server))
}

function wireLook(link: LinkView, selected: string) {
  const mine = selected === link.id || (!isPair(selected) && [link.from, link.to].includes(selected))
  return cx(
    link.state,
    link.down && 'broken',
    selected && (mine ? 'on' : 'dim'),
    link.traffic > 0.5 && link.state === 'live' && !link.down && 'busy',
  )
}

type CanvasProps = {
  view: View
  desk: Desk
  places: RefObject<Places>
  refused: number // counts the refusals: a refused move goes back
  showMenu: (id: string, at: Point) => void
}

export function Canvas({ view, desk, places, refused, showMenu }: CanvasProps) {
  const { act, change, open } = useHands()
  const flow = useReactFlow<CardNode, WireEdge>()
  const store = useReactFlowStoreApi()
  const [nodes, setNodes, applyChanges] = useNodesState<CardNode>([])
  const [pulling, setPulling] = useState<Pulling | null>(null)
  const unsaved = useRef(new Map<string, number>()) // moves on their way to the server
  const area = useRef<HTMLDivElement>(null)

  useEffect(
    () =>
      setNodes((shown) => {
        const known = new Map(shown.map((node) => [node.id, node]))
        return view.nodes.map((node) => {
          const before = known.get(node.id)
          // a card in the admin's hand, or on its way to the server, stays there
          const stays = before && (before.dragging || unsaved.current.has(node.id))
          const position = stays || (before?.position.x === node.x && before.position.y === node.y) ? before!.position : { x: node.x, y: node.y }
          const data = keep(before?.data, cardData(view, node, desk, pulling))!
          const selected = desk.selected === node.id
          if (before && position === before.position && data === before.data && selected === before.selected) return before
          const domAttributes = { 'data-name': node.name } as CardNode['domAttributes']
          const size = { initialWidth: CARD.width, initialHeight: heightOf(node) } // or the library hides it at first, and its name can't take the focus
          return { ...before, ...size, id: node.id, type: 'card' as const, position, data, selected, ariaLabel: node.name, domAttributes }
        })
      }),
    [view, desk, pulling, refused, setNodes],
  )

  const where = useMemo<Places>(
    () => new Map(nodes.map((n) => [n.id, { ...n.position, height: heightOf(n.data.node) }])),
    [nodes],
  )
  places.current = where

  // Links move with their cards; the edges that stay the same objects aren't rendered.
  const drawn = useRef(new Map<string, WireEdge>())
  const edges = useMemo(() => {
    const at = linkEnds(view.links, where)
    const next = view.links.flatMap((link): WireEdge[] => {
      const a = at.get(`${link.id} ${link.from}`)
      const b = at.get(`${link.id} ${link.to}`)
      if (!a || !b) return []
      const path = line(b, a) // traffic flows from the server
      const look = wireLook(link, desk.selected)
      const before = drawn.current.get(link.id)
      if (before?.data!.path === path && before.data!.look === look && before.data!.link === link) return [before]
      const data = { link, path, look, middle: { x: (a.x + b.x) / 2, y: (a.y + b.y) / 2 } }
      const ariaLabel = view.nodes.flatMap((n) => (n.id === link.from || n.id === link.to ? [n.name] : [])).join(' – ')
      return [{ id: link.id, type: 'wire', source: link.from, target: link.to, targetHandle: 'card', data, ariaLabel }]
    })
    drawn.current = new Map(next.map((edge) => [edge.id, edge]))
    return next
  }, [view.links, view.nodes, where, desk.selected])

  // The canvas is fitted when it is first drawn, for another network, and when its width changes.
  const placed = () => new Map(view.nodes.map((n) => [n.id, { x: n.x, y: n.y, height: heightOf(n) }]))
  const fitNow = () => {
    const box = area.current!
    void flow.setViewport(fit(placed(), box.clientWidth, box.clientHeight))
  }
  const latest = useRef(fitNow)
  latest.current = fitNow
  useEffect(() => {
    let width = 0
    const watch = new ResizeObserver(() => {
      if (area.current!.clientWidth !== width) latest.current()
      width = area.current!.clientWidth
    })
    watch.observe(area.current!)
    return () => watch.disconnect()
  }, [])
  const seen = useRef(new Map<string, string>())
  useEffect(() => {
    const before = seen.current
    seen.current = new Map(view.nodes.map((n) => [n.id, `${n.x},${n.y}`]))
    const moved = view.nodes.filter((n) => before.get(n.id) !== seen.current.get(n.id)).length
    if (moved > 1 || (moved && !before.size)) return latest.current() // more than one hand can do: arranged, or another network
    if (view.nodes.length > before.size) {
      const { right, bottom } = bounds(placed())
      const corner = flow.flowToScreenPosition({ x: right, y: bottom })
      const box = area.current!.getBoundingClientRect()
      if (corner.x > box.right || corner.y > box.bottom - 70) latest.current()
    }
  }, [view.nodes, flow])

  // A big step of a wheel zooms, a trackpad's small ones move.
  useEffect(() => {
    const onWheel = (event: WheelEvent) => {
      event.preventDefault()
      const { x, y, zoom } = flow.getViewport()
      if (event.ctrlKey || event.metaKey || (Math.abs(event.deltaY) >= 50 && !event.deltaX)) {
        const box = area.current!.getBoundingClientRect()
        const next = Math.max(0.2, Math.min(2, zoom * Math.exp(-event.deltaY * 0.0022)))
        const at = { x: event.clientX - box.left, y: event.clientY - box.top }
        const grow = next / zoom
        void flow.setViewport({ zoom: next, x: at.x - (at.x - x) * grow, y: at.y - (at.y - y) * grow })
      } else {
        void flow.setViewport({ zoom, x: x - event.deltaX, y: y - event.deltaY })
      }
    }
    const box = area.current!
    box.addEventListener('wheel', onWheel, { passive: false })
    return () => box.removeEventListener('wheel', onWheel)
  }, [flow])

  // Escape lets go of a line. The library then ends the pull as if it were let go there.
  const letGo = useRef(false)
  useEffect(() => {
    const onKey = (event: KeyboardEvent) => {
      if (event.key !== 'Escape' || !pulling) return
      letGo.current = true
      setPulling(null)
      store.optionsStore.getState().cancelConnection()
    }
    document.addEventListener('keydown', onKey)
    return () => document.removeEventListener('keydown', onKey)
  }, [pulling, store])

  const startPull = async (from: string) => {
    letGo.current = false
    change(() => ({ selected: '', renaming: '' }))
    const { layer } = desk // the line stays on it when the admin turns to the other
    setPulling({ from, layer, answers: [] })
    const answers = await getPulls(layer, from)
    setPulling((now) => (now?.from === from && now.layer === layer ? { from, layer, answers: answers ?? [] } : now))
  }
  const answerFor = (to: string | null | undefined) => pulling?.answers.find((pull) => pull.to === to)

  const pull = async (from: string, to: string) => {
    if (letGo.current || !pulling) return
    const { layer } = pulling
    const done = await act({ do: 'pull', layer, on: from, to })
    const device = view.nodes.find((n) => n.waiting && (n.id === from || n.id === to))
    if (done !== false && device && layer === 'network') {
      change(() => ({ selected: device.id }))
      open('node', device.id)
    }
  }

  // covers the end of a drag and the arrow keys
  const onNodesChange: OnNodesChange<CardNode> = (changes) => {
    applyChanges(changes)
    for (const { id, position, dragging } of changes.getByType('position')) {
      if (!position || dragging) continue
      const moves = unsaved.current
      moves.set(id, (moves.get(id) ?? 0) + 1)
      void act({ do: 'move', on: id, place: position }).then(() => {
        if (moves.get(id) === 1) moves.delete(id)
        else moves.set(id, moves.get(id)! - 1)
      })
    }
  }

  const press = (id: string) => {
    if (view.nodes.find((n) => n.id === id)?.state === 'gone') return
    open('node', id)
  }

  return (
    <div
      ref={area}
      className="canvas"
      data-layer={desk.layer}
      onKeyDown={(event) => {
        if (event.key !== 'Enter' || !(event.target instanceof Element)) return
        const on = event.target.closest('.react-flow__node, .react-flow__edge')
        if (on !== event.target) return // a button inside
        const id = on.getAttribute('data-id')!
        if (on.matches('.react-flow__node')) press(id)
        else pressLink(id)
      }}
    >
      <ReactFlow
        nodes={nodes}
        edges={edges}
        nodeTypes={nodeTypes}
        edgeTypes={edgeTypes}
        onNodesChange={onNodesChange}
        onNodeClick={(_, node) => press(node.id)}
        onNodeContextMenu={(event: MouseEvent, node) => {
          event.preventDefault()
          if (node.data.node.state !== 'gone') showMenu(node.id, { x: event.clientX, y: event.clientY })
        }}
        onEdgeClick={(_, edge) => pressLink(edge.id)}
        onPaneClick={() => change(() => ({ selected: '', renaming: '', panel: '', windows: [] }))}
        onConnectStart={(_, { nodeId }) => void startPull(nodeId!)}
        onConnect={({ source, target }) => void pull(source, target)}
        onConnectEnd={() => setPulling(null)}
        isValidConnection={({ target }) => !letGo.current && !!answerFor(target)?.can}
        connectionLineComponent={PulledLine}
        connectionLineContainerStyle={{ zIndex: 0 }}
        connectionRadius={0}
        connectOnClick={false}
        autoPanOnConnect={false}
        elementsSelectable={false}
        nodeDragThreshold={4}
        snapToGrid
        snapGrid={[8, 8]}
        minZoom={0.2}
        maxZoom={2}
        zoomOnScroll={false}
        zoomOnPinch={false}
        zoomOnDoubleClick={false}
        preventScrolling={false}
        deleteKeyCode={null}
        selectionKeyCode={null}
        multiSelectionKeyCode={null}
        panActivationKeyCode={null}
        attributionPosition="bottom-center"
      >
        <Background gap={22} size={2} />
        {desk.layer === 'overlay' && <Overlay view={view} places={where} selected={desk.selected} />}
      </ReactFlow>
      {pulling && <PullTag answers={pulling.answers} />}
    </div>
  )

  function pressLink(id: string) {
    if (view.links.find((l) => l.id === id)?.state !== 'gone') open('link', id)
  }
}

function PulledLine({ fromNode, toNode, connectionStatus, toX, toY }: ConnectionLineComponentProps<CardNode>) {
  const can = connectionStatus === 'valid' && toNode
  const from = middle({ ...fromNode.position, height: heightOf(fromNode.data.node) })
  let to = { x: toX, y: toY }
  if (can) {
    const target = middle({ ...toNode.position, height: heightOf(toNode.data.node) })
    to = { x: target.x + (from.x < target.x ? -1 : 1) * (CARD.width / 2), y: target.y }
  }
  from.x += (to.x > from.x ? 1 : -1) * (CARD.width / 2)
  return (
    <g className={cx('pulled', !!can && 'can')}>
      <path d={line(from, to)} />
      <circle cx={to.x} cy={to.y} r="4.5" />
    </g>
  )
}

// PullTag says what letting go here would do.
function PullTag({ answers }: { answers: Pull[] }) {
  const over = useConnection(({ toNode }) => toNode?.id)
  const [at, setAt] = useState<Point>()
  useEffect(() => {
    const follow = (event: PointerEvent) => setAt({ x: event.clientX, y: event.clientY })
    document.addEventListener('pointermove', follow)
    return () => document.removeEventListener('pointermove', follow)
  }, [])
  const answer = answers.find((pull) => pull.to === over)
  if (!answer || !at) return null
  return (
    <div className={cx('tag', !answer.can && 'no')} role="status" style={{ left: Math.min(at.x + 16, window.innerWidth - 230), top: at.y + 16 }}>
      {answer.says}
    </div>
  )
}
