import { ViewportPortal } from '@xyflow/react'
import { memo, useId } from 'react'
import type { Route, View } from './api.gen'
import { cx, useHands } from './desk'
import { bounds, CARD, curve, line, middle, type Places } from './drawing'

const Band = memo(function Band({ path, width, look }: { path: string; width: number; look: string }) {
  return <path className={cx('route', look)} d={path} style={{ strokeWidth: width }} />
})

// Overlay draws where traffic leaves: a line per device to its server, and
// from there one band as wide as they are together.
export function Overlay({ view, places, selected }: { view: View; places: Places; selected: string }) {
  const { open } = useHands()
  const hatch = useId()
  const height = (id: string) => middle(places.get(id)!).y
  const routes = view.routes.filter((r) => places.has(r.device) && places.has(r.server))
  const box = bounds(places)
  const top = box.top - 14

  const bands = []
  const doors = []
  let free = -Infinity // where the last door ends
  for (const server of new Set(routes.map((r) => r.server).sort((a, b) => height(a) - height(b)))) {
    const at = places.get(server)!
    const mine = routes.filter((r) => r.server === server).sort((a, b) => height(a.device) - height(b.device))
    const step = Math.min(7, (CARD.height - 4) / mine.length) // all of them fit the card
    const centre = at.y + CARD.height / 2
    const width = (lines: number) => Math.max(1, lines * step - Math.min(1.5, step / 3))
    mine.forEach((route, i) => {
      const { device, sites, state, broken } = route
      const own = routes.filter((r) => r.device === device)
      const from = places.get(device)!
      const look = cx(
        sites && 'sites',
        state,
        broken && 'broken',
        ((selected && selected !== device && selected !== server) || view.nodes.find((n) => n.id === device)?.trouble) && 'dim',
      )
      const path = curve(
        { x: from.x + CARD.width, y: from.y + CARD.height / 2 + (own.indexOf(route) - (own.length - 1) / 2) * 10 },
        { x: at.x, y: centre + (i - (mine.length - 1) / 2) * step },
      )
      bands.push(<Band key={`${device} ${server} ${sites}`} path={path} width={width(1)} look={look} />)
    })
    let y = centre - (mine.length * step) / 2
    for (const exit of view.exits.filter((e) => e.server === server)) {
      const all = exit.sites.length > 0
      const through: Route[] = mine.filter((r) => r.sites === all)
      const middleY = y + (through.length * step) / 2
      y += through.length * step
      const look = cx(exit.state !== 'live' && 'new', exit.broken && 'broken')
      const dim = selected && selected !== server && !through.some((r) => r.device === selected) && 'dim'
      const key = `${server} ${all}`
      const path = line({ x: at.x + CARD.width, y: middleY }, { x: box.wall, y: middleY })
      bands.push(<Band key={key} path={path} width={width(through.length)} look={cx(all && 'sites', look, dim)} />)
      const doorHeight = 12 + 17 * Math.max(1, exit.sites.length)
      const door = Math.max(middleY, free + doorHeight / 2)
      free = door + doorHeight / 2 + 4
      doors.push(
        <button key={key} className={cx('door nopan', look)} style={{ top: door - top }} onClick={() => open(all ? 'sites' : 'node', server)}>
          {all
            ? exit.sites.map((site) => <span key={site}>{site}</span>)
            : `everything${view.exits.some((e) => e.sites.length) ? ' else' : ''}`}
        </button>,
      )
    }
  }

  const talks = view.talks.flatMap(({ id, a, b, state }) => {
    const [p, q] = [places.get(a), places.get(b)]
    if (!p || !q) return []
    const [from, to] = [middle(p), middle(q)]
    const out = Math.min(p.x, q.x) - Math.min(38, 10 + Math.abs(from.y - to.y) * 0.12) - 14
    const path =
      Math.abs(p.x - q.x) < CARD.width // one above the other: around them, on the left
        ? `M${p.x},${from.y}C${out},${from.y} ${out},${to.y} ${q.x},${to.y}`
        : line(from, to)
    const look = cx(state, selected && (selected === a || selected === b ? 'on' : 'dim'))
    return [<path key={id} className={cx('talk', look)} d={path} />]
  })

  return (
    <ViewportPortal>
      <svg className="routes">
        {bands}
        {talks}
      </svg>
      <div className="internet" style={{ left: box.wall, top, width: box.end - box.wall, height: box.bottom - top + 14 }}>
        <svg aria-hidden>
          <pattern id={hatch} width="8.5" height="8.5" patternUnits="userSpaceOnUse">
            <path d="M0,8.5L8.5,0" />
          </pattern>
          <rect width="100%" height="100%" fill={`url(#${hatch})`} />
        </svg>
        <b>internet</b>
        {doors}
      </div>
    </ViewportPortal>
  )
}
