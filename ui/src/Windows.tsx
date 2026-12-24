import { useReactFlow } from '@xyflow/react'
import { type PointerEvent, type ReactNode, type RefObject, useEffect, useLayoutEffect, useRef, useState } from 'react'
import { getSamples } from './api'
import type { LinkView, NodeView, Samples, View } from './api.gen'
import { cx, type Desk, ends, isPair, nameOf, type OpenWindow, useHands } from './desk'
import { CARD, freeSpot, type Places } from './drawing'
import { Age, Field, Icon, left, Mark } from './parts'

type WindowProps = { window: OpenWindow; view: View; desk: Desk }

// find has what the window is about; a window without it closes itself.
const find = ({ window: { kind, on }, view }: WindowProps) =>
  kind === 'link'
    ? view.links.find((l) => l.id === on && l.state !== 'gone')
    : view.nodes.find((n) => n.id === on && n.state !== 'gone')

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

function Frame({ window: { key, kind, on, tab }, view, places, taken, children }: FrameProps) {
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
      own.reduce((sum, card) => sum + (card[from] + card[to]) / 2, 0) / Math.max(1, own.length)
    const others = [...taken.values()].map((r) => ({
      left: r.left - origin.left, top: r.top - origin.top, right: r.right - origin.left, bottom: r.bottom - origin.top, weight: 3,
    }))
    const size = { width: element.offsetWidth, height: element.offsetHeight }
    const spot = freeSpot(size, { width: room.clientWidth, height: room.clientHeight }, { x: middle('left', 'right'), y: middle('top', 'bottom') }, [...cards, ...others])
    setAt(spot)
    taken.set(key, new DOMRect(spot.x + origin.left, spot.y + origin.top, size.width, size.height))
    return () => void taken.delete(key)
  }, [flow, key, on, places, taken])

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
  const title = link ? `${nameOf(view, link.from)} – ${nameOf(view, link.to)}` : kind === 'sites' ? `Sites through ${node?.name}` : node!.name
  const live = kind !== 'sites' && (link ? link.state !== 'new' : node!.state !== 'new')
  const ill = link ? link.trouble : view.links.some((l) => (l.from === on || l.to === on) && l.trouble)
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
      {live && (
        <div className="tabs" role="tablist">
          <button role="tab" aria-selected={tab === 'settings'} onClick={() => show('settings')}>
            Settings
          </button>
          <button role="tab" aria-selected={tab === 'health'} onClick={() => show('health')}>
            Health{ill && <i aria-label="something is wrong" />}
          </button>
        </div>
      )}
      <div className={live ? 'page' : undefined} role={live ? 'tabpanel' : undefined}>
        {live && tab === 'health' ? <Health view={view} on={on} /> : children}
        {kind !== 'sites' && !(live && tab === 'health') && (
          <footer>
            <button
              className="button remove"
              onClick={() => {
                void act({ do: link ? 'unlink' : 'remove', on })
                change(() => ({ selected: '' }))
              }}
            >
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

const Section = ({ title, children }: { title?: string; children: ReactNode }) => (
  <div className="section">
    {title && <h4>{title}</h4>}
    {children}
  </div>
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
                <Field className={cx('mono', (was || (key === 'address' && node.oldAddress && node.state === 'changed')) && 'changed')} value={value} save={(to) => ({ do: key, on: node.id, to })} />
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
      {node.waiting && node.invite !== 'opened' && <Invite node={node} linked={links.length > 0} />}
      {links.length > 0 && (
        <Section title="Links">
          <div className="scroll">
            {links.map((link) => (
              <button key={link.id} className="row" onClick={() => open('link', link.id)}>
                <span>{nameOf(view, link.from === node.id ? link.to : link.from)}</span>
                <span className="mono">{link.inUse}</span>
                <span className="mono trouble">{link.trouble && 'no answer'}</span>
              </button>
            ))}
          </div>
        </Section>
      )}
      {node.state !== 'new' && (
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

function Invite({ node, linked }: { node: NodeView; linked: boolean }) {
  const { act } = useHands()
  const [copied, setCopied] = useState(false)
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
          <span>Link expired</span>
          <button className="button main" onClick={() => act({ do: 'new-invite', on: node.id })}>
            New link
          </button>
        </div>
      </Section>
    )
  if (node.invite !== 'ready')
    return (
      <Section>
        <div className="row">
          <span>Link</span>
          <Mark of="coming" />
        </div>
      </Section>
    )
  return (
    <Section>
      <div className="copy">
        <output className="field mono">{node.inviteUrl}</output>
        <button className="button" onClick={() => navigator.clipboard.writeText(node.inviteUrl).then(() => setCopied(true))}>
          {copied ? 'Copied' : 'Copy'}
        </button>
      </div>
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
  const sites = view.exits.filter((e) => e.sites.length && e.state !== 'gone')
  return (
    <>
      <Section>
        <div className="row mono strong">{node.hostname}</div>
        <div className="row mono">{node.ipv4}</div>
      </Section>
      {node.kind === 'server' ? (
        <Section title="Traffic out">
          {here
            .filter((n) => n.exit === node.id)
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
          <button className="row mine" onClick={() => open('sites', node.id)}>
            Add sites
          </button>
        </Section>
      ) : (
        <>
          <Section title="Internet through">
            <label className="row">
              <span>everything else</span>
              <select className="field" value={node.exit} onChange={(event) => act({ do: 'exit', on: node.id, to: event.target.value })}>
                <option value="">none</option>
                {here
                  .filter((n) => n.kind === 'server')
                  .map((n) => (
                    <option key={n.id} value={n.id}>
                      {n.name}
                    </option>
                  ))}
              </select>
            </label>
            {sites.map((e) => (
              <div key={e.server} className="row">
                <span>{e.sites.join(', ')}</span>
                <span className="mono">{nameOf(view, e.server)}</span>
              </div>
            ))}
          </Section>
          <Section title="Talks to">
            <div className="scroll">
              {here
                .filter((n) => n.kind === 'device' && n.id !== node.id)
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

const Switch = ({ label, on, changed, press }: { label: string; on: boolean; changed: boolean; press: () => void }) => (
  <button className={cx('switch', changed && 'changed')} role="switch" aria-label={label} aria-checked={on} onClick={press} />
)

function LinkWindow({ view, window: { on } }: WindowProps) {
  const { act } = useHands()
  const link: LinkView = view.links.find((l) => l.id === on)!
  return (
    <Section title="Tried in this order">
      {link.transports.map(({ name, on: isOn, changed, says }, i) => (
        <div key={name} className="row">
          <span>{name}</span>
          <span className={cx('mono', link.trouble && 'trouble')}>{says}</span>
          {i > 0 && (
            <button className="small" aria-label={`Move ${name} up`} onClick={() => act({ do: 'raise-transport', on, to: name })}>
              ↑
            </button>
          )}
          <Switch label={name} on={isOn} changed={changed} press={() => act({ do: 'switch-transport', on, to: name })} />
        </div>
      ))}
    </Section>
  )
}

function SitesWindow({ view, window: { on } }: WindowProps) {
  const { act } = useHands()
  const sites = view.exits.find((e) => e.server === on && e.sites.length && e.state !== 'gone')?.sites ?? []
  return (
    <Section>
      {sites.map((site) => (
        <div key={site} className="row">
          <span className="mono strong">{site}</span>
          <button className="small" aria-label={`Remove ${site}`} onClick={() => act({ do: 'remove-site', on, to: site })}>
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

function Health({ view, on }: { view: View; on: string }) {
  const links = view.links.filter((l) => l.state !== 'new' && (l.id === on || l.from === on || l.to === on))
  return (
    <div className="scroll">
      {links.map((link) => (
        <LinkHealth key={link.id} link={link} title={isPair(on) ? link.inUse : nameOf(view, link.from === on ? link.to : link.from)} />
      ))}
    </div>
  )
}

// LinkHealth asks for the numbers itself, once a second while it is open:
// they are nowhere else on the page.
function LinkHealth({ link, title }: { link: LinkView; title: string }) {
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
        <span>{title}</span>
        {link.trouble ? (
          <span className="mono trouble">
            no answer <Age since={link.since} />
          </span>
        ) : (
          samples && <span className="mono">{`${now < 10 ? now.toFixed(1) : Math.round(now)} ms · loss ${samples.loss} %`}</span>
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
