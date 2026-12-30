import type { NodeView } from './api.gen'

// Where things go on the canvas. A card's size is here and in main.css.
export const CARD = { width: 212, height: 54, askingHeight: 100, noWayHeight: 124 }

export type Point = { x: number; y: number }
export type Places = Map<string, Point & { height: number }>

export const heightOf = (node: NodeView) => (node.invite === 'opened' ? (node.noWay ? CARD.noWayHeight : CARD.askingHeight) : CARD.height)

export const middle = (p: Point & { height: number }): Point => ({ x: p.x + CARD.width / 2, y: p.y + p.height / 2 })

// side is the one a link leaves a card by. From the top or bottom to a card
// beside it, a steep link would run behind the cards in between.
function side(from: Point, to: Point) {
  const dx = to.x - from.x
  if (Math.abs(dx) > CARD.width) return dx > 0 ? 'right' : 'left'
  return to.y > from.y ? 'bottom' : 'top'
}

// linkEnds spreads the links along the sides of the cards they come to, in the
// order of the other ends, so that they don't cross at the card.
export function linkEnds(links: { id: string; from: string; to: string }[], places: Places) {
  const sides = new Map<string, { key: string; other: Point }[]>()
  for (const { id, from, to } of links) {
    const a = places.get(from)
    const b = places.get(to)
    if (!a || !b) continue
    for (const [node, here, other] of [
      [from, middle(a), middle(b)],
      [to, middle(b), middle(a)],
    ] as const) {
      const name = `${node} ${side(here, other)}`
      sides.set(name, [...(sides.get(name) ?? []), { key: `${id} ${node}`, other }])
    }
  }
  const ends = new Map<string, Point>()
  for (const [name, all] of sides) {
    const [node = '', at] = name.split(' ')
    const p = places.get(node)!
    const upright = at === 'left' || at === 'right'
    all.sort((a, b) => (upright ? a.other.y - b.other.y || a.other.x - b.other.x : a.other.x - b.other.x))
    all.forEach(({ key }, i) => {
      const share = (i + 1) / (all.length + 1)
      ends.set(
        key,
        upright
          ? { x: p.x + (at === 'right' ? CARD.width : 0), y: p.y + share * CARD.height }
          : { x: p.x + share * CARD.width, y: p.y + (at === 'bottom' ? p.height : 0) },
      )
    })
  }
  return ends
}

export const line = (a: Point, b: Point) => `M${a.x},${a.y}L${b.x},${b.y}`

export function curve(a: Point, b: Point) {
  const pull = Math.max(40, Math.abs(b.x - a.x) * 0.5)
  return `M${a.x},${a.y}C${a.x + pull},${a.y} ${b.x - pull},${b.y} ${b.x},${b.y}`
}

// around leaves both ends to the right.
export function around(a: Point, b: Point) {
  const out = Math.max(a.x, b.x) + 40
  return `M${a.x},${a.y}C${out},${a.y} ${out},${b.y} ${b.x},${b.y}`
}

const WALL = { gap: 96, width: 150 } // the internet, right of everything

export function bounds(places: Places) {
  const all = [...places.values()]
  const right = Math.max(...all.map((p) => p.x)) + CARD.width
  return {
    left: Math.min(...all.map((p) => p.x)),
    top: Math.min(...all.map((p) => p.y)),
    right,
    bottom: Math.max(...all.map((p) => p.y)) + CARD.height,
    wall: right + WALL.gap,
    end: right + WALL.gap + WALL.width,
  }
}

// fit centres the cards, with room for the internet beside them.
export function fit(places: Places, width: number, height: number) {
  if (!places.size) return { x: 0, y: 0, zoom: 1 }
  const b = bounds(places)
  const free = { width: width - 32, height: height - 34 - 72 - 40 } // the internet's name above, the buttons below
  const zoom = Math.max(0.2, Math.min(1.2, free.width / (b.end - b.left + 40), free.height / (b.bottom - b.top)))
  return {
    zoom,
    x: Math.min(16 + (free.width - zoom * (b.right - b.left)) / 2 - b.left * zoom, 16 + free.width - b.end * zoom),
    y: 34 + 20 + (free.height - zoom * (b.bottom - b.top)) / 2 - b.top * zoom,
  }
}

type Box = { left: number; top: number; right: number; bottom: number; weight: number }

// freeSpot is where a window covers the least, close to what it belongs to.
export function freeSpot(size: { width: number; height: number }, room: { width: number; height: number }, near: Point, taken: Box[]) {
  let best = Infinity
  let spot = { x: 10, y: 10 }
  for (let x = 10; x <= Math.max(10, room.width - size.width - 10); x += 14) {
    for (let y = 10; y <= Math.max(10, room.height - size.height - 58); y += 14) {
      let cost = Math.hypot(x + size.width / 2 - near.x, y + size.height / 2 - near.y) * 6
      for (const box of taken) {
        const across = Math.max(0, Math.min(x + size.width, box.right) - Math.max(x, box.left))
        const down = Math.max(0, Math.min(y + size.height, box.bottom) - Math.max(y, box.top))
        cost += across * down * box.weight * 8
      }
      if (cost < best) {
        best = cost
        spot = { x, y }
      }
    }
  }
  return spot
}
