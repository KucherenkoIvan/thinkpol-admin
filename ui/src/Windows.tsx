import { useReactFlow } from '@xyflow/react'
import { type PointerEvent, type ReactNode, type RefObject, useEffect, useLayoutEffect, useRef, useState } from 'react'
import { getSamples } from './api'
import type { LinkTold, LinkView, NodeView, Samples, View } from './api.gen'
import { Defaults, Outside } from './Defaults'
import { cx, type Desk, ends, hasHealth, isPair, nameOf, type OpenWindow, published, useHands } from './desk'
import { CARD, freeSpot, type Places } from './drawing'
import { MachineWindow, switches } from './Machine'
import { Age, Copy, Field, Icon, left, Section, Switch, when } from './parts'

type WindowProps = { window: OpenWindow; view: View; desk: Desk }

// find has what the window is about; a window without it closes itself.
const find = ({ window: { kind, on }, view }: WindowProps) =>
  kind === 'link'
    ? view.links.find((l) => l.id === on && l.state !== 'gone')
    : (kind === 'sites' && !on) || view.nodes.find((n) => n.id === on && n.state !== 'gone')

export function Windows({ view, desk, places }: { view: View; desk: Desk; places: RefObject<Places> }) {
  const taken = useRef(new Map<number, DOMRect>())
  return desk.windows.map((window) => {
    const props = { window, view, desk }
    if (!find(props)) return null
    return (
      <Frame key={window.key} {...props} places={places} taken={taken.current}>
        {window.kind === 'node' && <NodeWindow {...props} />}
        {window.kind === 'link' && <LinkWindow {...props} />}
        {window.kind === 'sites' && <SitesWindow {...props} />}
      </Frame>
    )
  })
}

type FrameProps = WindowProps & { places: RefObject<Places>; taken: Map<number, DOMRect>; children: ReactNode }

function Frame({ window: { key, kind, on, tab }, view, desk: { layer }, places, taken, children }: FrameProps) {
  const { act, change } = useHands()
  const flow = useReactFlow()
  const frame = useRef<HTMLElement>(null)
  const [at, setAt] = useState({ x: 0, y: 0 })

  useLayoutEffect(() => {
    const element = frame.current!
    const room = element.parentElement!
    const origin = room.getBoundingClientRect()
    const { x, y, zoom } = flow.getViewport()
    const mine = isPair(on) ? ends(on) : [on]
    const cards = [...places.current].map(([id, p]) => {
      const box = { left: p.x * zoom + x - 6, top: p.y * zoom + y - 12, right: (p.x + CARD.width) * zoom + x + 6, bottom: (p.y + p.height) * zoom + y + 12 }
      return { ...box, id, weight: mine.includes(id) ? 6 : 1 }
    })
    const own = cards.filter((card) => mine.includes(card.id))
    const middle = (from: 'left' | 'top', to: 'right' | 'bottom') =>
      own.reduce((sum, card) => sum + (card[from] + card[to]) / 2, 0) / own.length
    const others = [...taken.values()].map((r) => ({
      left: r.left - origin.left, top: r.top - origin.top, right: r.right - origin.left, bottom: r.bottom - origin.top, weight: 3,
    }))
    const size = { width: element.offsetWidth, height: element.offsetHeight }
    const near = own.length ? { x: middle('left', 'right'), y: middle('top', 'bottom') } : { x: room.clientWidth, y: room.clientHeight } // the direct sites' door
    const spot = freeSpot(size, { width: room.clientWidth, height: room.clientHeight }, near, [...cards, ...others])
    setAt(spot)
    taken.set(key, new DOMRect(spot.x + origin.left, spot.y + origin.top, size.width, size.height))
    return () => void taken.delete(key)
  }, [flow, key, on, places, taken])

  // One that grows stays in the room.
  useLayoutEffect(() => {
    const element = frame.current!
    const grown = new ResizeObserver(() => {
      const lowest = Math.max(0, element.parentElement!.clientHeight - element.offsetHeight)
      setAt((now) => (now.y > lowest ? { ...now, y: lowest } : now))
    })
    grown.observe(element)
    return () => grown.disconnect()
  }, [])

  const drag = (event: PointerEvent<HTMLElement>) => {
    if (event.button || (event.target as Element).closest('input, button')) return
    const bar = event.currentTarget
    const grip = { x: event.clientX - at.x, y: event.clientY - at.y }
    const room = frame.current!.parentElement!
    bar.setPointerCapture(event.pointerId)
    bar.onpointermove = (move) =>
      setAt({
        x: Math.max(-200, Math.min(room.clientWidth - 60, move.clientX - grip.x)),
        y: Math.max(0, Math.min(room.clientHeight - 40, move.clientY - grip.y)),
      })
    bar.onlostpointercapture = () => (bar.onpointermove = null)
  }

  const node = view.nodes.find((n) => n.id === on)
  const link = view.links.find((l) => l.id === on)
  const title = link ? `${nameOf(view, link.from)} – ${nameOf(view, link.to)}` : kind === 'sites' ? (node ? `Sites through ${node.name}` : 'Direct sites') : node!.name
  const links = kind === 'sites' || !hasHealth(view, on) ? [] : published(view, on)
  const machine = kind === 'node' && layer === 'network' ? view.machines.find((m) => m.node === on) : undefined
  const remove = () => {
    void act({ do: link ? 'unlink' : 'remove', on })
    change(() => ({ selected: '' }))
  }
  const tabs: Partial<Record<OpenWindow['tab'], string>> = { settings: 'Settings' }
  if (kind === 'node' && node!.defaults.length > 0) tabs.defaults = 'Defaults'
  if (links.length > 0) tabs.health = 'Health'
  const paged = Object.keys(tabs).length > 1
  const shown = tab in tabs ? tab : 'settings'
  const show = (next: OpenWindow['tab']) =>
    change(({ windows }) => ({ windows: windows.map((w) => (w.key === key ? { ...w, tab: next } : w)) }))
  return (
    <section ref={frame} className="window" role="dialog" aria-label={title} style={{ left: at.x, top: at.y }}>
      <header onPointerDown={drag}>
        <Icon name={link ? 'link' : kind === 'sites' ? 'globe' : node!.icon} />
        {kind === 'node' ? (
          <Field className="title" aria-label="Name" value={title} save={(to) => ({ do: 'rename', on, to })} />
        ) : (
          <b>{title}</b>
        )}
        <Close
          close={() =>
            change(({ windows }) => {
              const rest = windows.filter((w) => w.key !== key)
              return { windows: rest, ...(rest.length ? {} : { selected: '' }) }
            })
          }
        />
      </header>
      {paged && (
        <div className="tabs" role="tablist">
          {(Object.keys(tabs) as OpenWindow['tab'][]).map((name) => (
            <button key={name} role="tab" aria-selected={shown === name} onClick={() => show(name)}>
              {tabs[name]}
              {name === 'health' && (node?.wrong || links.some((l) => l.down)) && <i aria-label="something is wrong" />}
            </button>
          ))}
        </div>
      )}
      <div role={paged ? 'tabpanel' : undefined}>
        {shown === 'health' && (link ? <LinkHealth view={view} link={link} /> : <NodeHealth view={view} node={node!} links={links} />)}
        {shown === 'defaults' && <Defaults of={node!.defaults} node={on} />}
        {shown === 'settings' && !machine?.bare && children}
        {shown === 'settings' && machine && <MachineWindow machine={machine} cancel={remove} />}
        {kind !== 'sites' && shown === 'settings' && !machine && (
          <footer>
            <button className="button remove" onClick={remove}>
              Remove
            </button>
          </footer>
        )}
      </div>
    </section>
  )
}

export const Close = ({ close }: { close: () => void }) => (
  <button className="small" aria-label="Close" onClick={close}>
    ×
  </button>
)

function NodeWindow({ view, desk, window: { on } }: WindowProps) {
  const node = view.nodes.find((n) => n.id === on)!
  return desk.layer === 'network' ? <NodeOnNetwork view={view} node={node} /> : <NodeOnOverlay view={view} node={node} />
}

const labels: Record<string, string> = { address: 'Address', port: 'Port', camouflage: 'Camouflage' }

function NodeOnNetwork({ view, node }: { view: View; node: NodeView }) {
  const { act, open } = useHands()
  const links = view.links.filter((l) => l.state !== 'gone' && (l.from === node.id || l.to === node.id))
  return (
    <>
      {node.settings.length > 0 && (
        <Section>
          {node.settings.map(({ key, value, was }) => (
            <div key={key}>
              <label className="row">
                <span>{labels[key]}</span>
                {key === 'camouflage' ? (
                  <span className="mono">{value}</span>
                ) : (
                  <Field className={cx('mono', (was || (key === 'address' && node.oldAddress && node.state === 'changed')) && 'changed')} value={value} save={(to) => ({ do: key, on: node.id, to })} />
                )}
              </label>
              {was && <s className="was">{was}</s>}
              {key === 'address' && node.oldAddress && (
                <div className="row old">
                  <span className="mono">{node.oldAddress}</span>
                  <button className="small" aria-label={`Drop ${node.oldAddress}`} onClick={() => act({ do: 'drop-old-address', on: node.id })}>
                    ×
                  </button>
                </div>
              )}
            </div>
          ))}
        </Section>
      )}
      {node.waiting && node.invite !== 'opened' && <Invite view={view} node={node} linked={links.length > 0} />}
      <HereSwitches view={view} node={node} />
      {links.length > 0 && (
        <Section title="Links">
          <div className="scroll">
            {links.map((link) => (
              <button key={link.id} className="row" onClick={() => open('link', link.id)}>
                <span>{nameOf(view, link.from === node.id ? link.to : link.from)}</span>
                <span className="mono">{link.inUse}</span>
                <span className="mono trouble">{link.down && 'no answer'}</span>
              </button>
            ))}
          </div>
        </Section>
      )}
      {node.has > 0 && (
        <Section>
          <div className="row">
            <span>Map</span>
            <span className="mono">{node.has}</span>
          </div>
        </Section>
      )}
    </>
  )
}

// HereSwitches are of this computer, and what to run on it for those that are on.
function HereSwitches({ view, node }: { view: View; node: NodeView }) {
  const { act } = useHands()
  if (!node.switches.length) return null
  return (
    <>
      <Section title="This computer">
        {node.switches.map(({ name, on, changed, cant }) => (
          <div key={name} className={cx('row', cant && 'cant')} title={cant}>
            <span>{switches[name]}</span>
            <Switch label={switches[name]!} on={on} changed={changed} disabled={cant !== ''} press={() => act({ do: 'switch-here', on: node.id, to: name })} />
          </div>
        ))}
      </Section>
      {view.allow && (
        <Section title="To run as administrator">
          <Copy text={view.allow} />
        </Section>
      )}
    </>
  )
}

function Invite({ view, node, linked }: { view: View; node: NodeView; linked: boolean }) {
  const { act } = useHands()
  const here = view.nodes.find((n) => n.switches.length)
  if (!linked && here && !view.nodes.some((n) => n.closedOff && n.state !== 'gone'))
    return (
      <>
        <Section>
          <div className="row mine">{`No link to ${here.name}`}</div>
        </Section>
        <HereSwitches view={view} node={here} />
        <Outside of={view.defaults} />
      </>
    )
  if (!linked)
    return (
      <Section>
        <div className="row mine">No link to a server</div>
      </Section>
    )
  if (node.invite === 'expired')
    return (
      <Section>
        <div className="row">
          <span>Invite expired</span>
          <button className="button main" onClick={() => act({ do: 'new-invite', on: node.id })}>
            New invite
          </button>
        </div>
      </Section>
    )
  return (
    <Section>
      <Copy text={node.inviteUrl} />
      <div className="row">
        <span className="mono">{left(node.expires)}</span>
        <span className="mono">works once</span>
      </div>
    </Section>
  )
}

function NodeOnOverlay({ view, node }: { view: View; node: NodeView }) {
  const { act, open } = useHands()
  const here = view.nodes.filter((n) => n.state !== 'gone')
  const sites = view.exitNodes.filter((e) => e.sites.length && e.state !== 'gone')
  return (
    <>
      <Section>
        <div className="row mono strong">{node.hostname}</div>
        <div className="row mono">{node.ipv4}</div>
      </Section>
      {(node.closedOff || node.letsOut || here.some((n) => n.exitNode === node.id) || sites.some((e) => e.server === node.id)) && (
        <Section title="Traffic out">
          {here
            .filter((n) => n.exitNode === node.id)
            .map((n) => (
              <div key={n.id} className="row">
                <span>{n.name}</span>
                <span className="mono">everything else</span>
              </div>
            ))}
          {sites
            .filter((e) => e.server === node.id)
            .flatMap((e) => e.sites)
            .map((site) => (
              <div key={site} className="row">
                <span className="mono strong">{site}</span>
                <span className="mono">all devices</span>
              </div>
            ))}
          {(node.closedOff || node.letsOut) && (
            <button className="row" onClick={() => open('sites', node.id)}>
              Add sites
            </button>
          )}
        </Section>
      )}
      {!node.closedOff && (
        <>
          <Section title="Internet through">
            <label className="row">
              <span>everything else</span>
              <select className="field" value={node.exitNode} onChange={(event) => act({ do: 'exit', on: node.id, to: event.target.value })}>
                <option value="">none</option>
                {here
                  .filter((n) => n.letsOut && n.id !== node.id)
                  .map((n) => (
                    <option key={n.id} value={n.id}>
                      {n.name}
                    </option>
                  ))}
              </select>
            </label>
            {sites
              .filter((e) => e.server !== node.id)
              .map((e) => (
                <div key={e.server} className="row">
                  <span>{e.sites.join(', ')}</span>
                  <span className="mono">{nameOf(view, e.server) || 'direct'}</span>
                </div>
              ))}
          </Section>
          <Section title="Talks to">
            <div className="scroll">
              {here
                .filter((n) => !n.closedOff && n.id !== node.id)
                .map((n) => {
                  const talk = view.talks.find((t) => (t.a === n.id && t.b === node.id) || (t.b === n.id && t.a === node.id))
                  return (
                    <div key={n.id} className="row">
                      <span>{n.name}</span>
                      <Switch
                        label={n.name}
                        on={!!talk && talk.state !== 'gone'}
                        changed={!!talk && talk.state !== 'live'}
                        press={() => act({ do: 'switch-talk', on: `${n.id}~${node.id}` })}
                      />
                    </div>
                  )
                })}
            </div>
          </Section>
        </>
      )}
    </>
  )
}

function LinkWindow({ view, window: { on } }: WindowProps) {
  const { act } = useHands()
  const link: LinkView = view.links.find((l) => l.id === on)!
  return (
    <>
      <Section title="Tried in this order">
        {link.transports.map(({ name, on: isOn, changed, says }, i) => (
          <div key={name} className="row">
            <span>{name}</span>
            <span className={cx('mono', link.down && 'trouble')}>{says}</span>
            {i > 0 && isOn && (
              <button className="small" aria-label={`Move ${name} up`} onClick={() => act({ do: 'raise-transport', on, to: name })}>
                ↑
              </button>
            )}
            <Switch label={name} on={isOn} changed={changed} press={() => act({ do: 'switch-transport', on, to: name })} />
          </div>
        ))}
      </Section>
      {(link.maySuspend || link.suspend) && (
        <Section>
          <div className="row">
            <span>While idle</span>
            <select
              className={cx('field', !link.suspend && 'inherited', link.suspendChanged && 'changed')}
              aria-label="While idle"
              value={link.suspend}
              onChange={(event) => act({ do: 'suspend', on, to: event.target.value })}
            >
              <option value="">as the nodes say</option>
              <option value="true">suspends when idle</option>
              <option value="false">stays open</option>
            </select>
          </div>
        </Section>
      )}
    </>
  )
}

function SitesWindow({ view, window: { on } }: WindowProps) {
  const { act } = useHands()
  const sites = view.exitNodes.find((e) => e.server === on && e.sites.length && e.state !== 'gone')?.sites ?? []
  return (
    <Section>
      {sites.map((site) => (
        <div key={site} className="row">
          <span className="mono strong">{site}</span>
          <button className="small" aria-label={`Remove ${site}`} onClick={() => act({ do: 'remove-site', to: site })}>
            ×
          </button>
        </div>
      ))}
      <div className="row">
        <Field className="mono wide" value="" placeholder="example.com" aria-label="Add a site" save={(to) => ({ do: 'add-site', on, to })} />
      </div>
    </Section>
  )
}

// NodeHealth has each link by the node's own word, or else by the other end's.
function NodeHealth({ view, node, links }: { view: View; node: NodeView; links: LinkView[] }) {
  const { open } = useHands()
  const { says, since, problems, happened } = node.health
  return (
    <div className="scroll health">
      {says && (
        <Section>
          <div className={cx('row', node.wrong === says && 'trouble')}>
            {says} {since > 0 && `since ${when(since)}`}
          </div>
        </Section>
      )}
      {links.length > 0 && (
        <Section>
          {links.map((link) => (
            <div key={link.id}>
              <Told told={link.told.find((t) => t.by === node.id) ?? link.told[0]} wrong={link.down} title={nameOf(view, link.from === node.id ? link.to : link.from)} press={() => open('link', link.id, 'health')} />
            </div>
          ))}
        </Section>
      )}
      {problems.length > 0 && (
        <Section title="Problems">
          {problems.map((problem) => (
            <div key={problem} className="row trouble">
              {problem}
            </div>
          ))}
        </Section>
      )}
      {happened.length > 0 && (
        <Section title="Last minutes">
          {happened.map(({ at, link, says, wrong }, i) => (
            <div key={i} className="row">
              <span>{link}</span>
              <span className={cx('mono', wrong && 'trouble')}>{says}</span>
              <span className="mono age">
                <Age since={at} />
              </span>
            </div>
          ))}
        </Section>
      )}
    </div>
  )
}

function Told({ told, wrong, title, press }: { told?: LinkTold; wrong: boolean; title: string; press?: () => void }) {
  const figures = told && [told.transport, told.delay > 0 && `${rounded(told.delay)} ms`, told.speed > 0 && `${rounded(told.speed)} Mbit/s`].filter(Boolean).join(' · ')
  return (
    <>
      <button className="row" disabled={!press} onClick={press}>
        <span>{title}</span>
        <span className={cx('mono', wrong && told?.state === 'down' && 'trouble')}>
          {told?.state ?? 'unknown'} {told && told.since > 0 && <Age since={told.since} />}
        </span>
      </button>
      {figures && <div className="row mono">{figures}</div>}
      {told?.failure && (
        <div className="row">
          <span>Last failure</span>
          <span className="mono">{told.failure}</span>
        </div>
      )}
    </>
  )
}

const rounded = (figure: number) => (figure < 10 ? figure.toFixed(1) : Math.round(figure))

function LinkHealth({ view, link }: { view: View; link: LinkView }) {
  if (link.known) return <OwnLinkHealth link={link} />
  return [link.from, link.to].map((end) => (
    <Section key={end} title={nameOf(view, end)}>
      <Told told={link.told.find((t) => t.by === end)} wrong={link.down} title={nameOf(view, end === link.from ? link.to : link.from)} />
    </Section>
  ))
}

// OwnLinkHealth is of a link of this computer's. It asks for the numbers itself, once a second while it is open:
// they are nowhere else on the page.
function OwnLinkHealth({ link }: { link: LinkView }) {
  const [samples, setSamples] = useState<Samples>()
  useEffect(() => {
    let open = true
    const ask = () => void getSamples(link.id).then((now) => open && now && setSamples(now))
    ask()
    const timer = setInterval(ask, 1000)
    return () => {
      open = false
      clearInterval(timer)
    }
  }, [link.id])
  const delays = samples?.delays ?? []
  const now = delays.at(-1) ?? 0
  return (
    <Section>
      <h4>
        <span>{link.inUse}</span>
        {link.down ? (
          <span className="mono trouble">
            no answer {link.since > 0 && <Age since={link.since} />}
          </span>
        ) : (
          now > 0 && <span className="mono">{`${rounded(now)} ms`}</span>
        )}
      </h4>
      <Chart delays={delays} />
      <h4>
        <span>1 h ago</span>
        <span>now</span>
      </h4>
    </Section>
  )
}

function Chart({ delays }: { delays: number[] }) {
  const highest = Math.max(1, ...delays) * 1.15
  const x = (i: number) => (i * 260) / Math.max(1, delays.length - 1)
  const good = delays.flatMap((delay, i) => (delay ? [`${x(i).toFixed(1)},${(66 - (delay / highest) * 58).toFixed(1)}`] : []))
  const until = x(Math.max(0, good.length - 1))
  return (
    <svg className="chart" viewBox="0 0 260 74" preserveAspectRatio="none" role="img" aria-label="Delay in the last hour">
      {good.length > 0 && (
        <>
          <path className="area" d={`M${good.join('L')}L${until},74L0,74Z`} />
          <path className="delay" d={`M${good.join('L')}`} />
        </>
      )}
      {good.length < delays.length && <path className="silence" d={`M${until},72H260`} />}
    </svg>
  )
}
