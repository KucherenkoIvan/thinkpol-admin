// What the owner does, in the installed Chrome against the real program with
// its example network. `make test-page` builds the program first.
import assert from 'node:assert/strict'
import { spawn } from 'node:child_process'
import { mkdtemp, rm } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { after, describe, test } from 'node:test'
import { chromium } from 'playwright-core'

const program = new URL('../../bin/tpol-admin', import.meta.url).pathname
const chrome = await chromium.launch({ channel: 'chrome' })
after(() => chrome.close())

function run(dir) {
  const app = spawn(program, ['serve', '-no-open', '-dir', dir], { stdio: ['ignore', 'pipe', 'inherit'] })
  const link = new Promise((resolve) => app.stdout.once('data', (text) => resolve(String(text).trim())))
  const stop = () =>
    new Promise((resolve) => {
      app.once('exit', resolve)
      app.kill()
    })
  return { link, stop }
}

// scenario runs steps on a new example. Every waitFor in them is an assertion:
// it fails when what it waits for doesn't come.
const scenario = (name, steps) =>
  test(name, { timeout: 60_000 }, async () => {
    const dir = await mkdtemp(join(tmpdir(), 'tpol-admin-'))
    let app = run(dir)
    const page = await chrome.newPage({ viewport: { width: 1280, height: 800 } })
    page.setDefaultTimeout(10_000)
    const errors = []
    page.on('pageerror', (error) => errors.push(error.message))
    const open = async () => {
      await page.goto(await app.link)
      await page.getByText(/^all \d+ online$/).waitFor()
    }
    try {
      await open()
      await steps(owner(page), async () => {
        await app.stop()
        app = run(dir)
        await open()
      })
      assert.deepEqual(errors, [])
    } finally {
      await page.close()
      await app.stop()
      await rm(dir, { recursive: true })
    }
  })

function owner(page) {
  const card = (name) => page.locator(`[data-name="${name}"]`)
  const button = (name) => page.getByRole('button', { name, exact: true })
  const panel = page.locator('.panel')
  const middle = async (thing) => {
    const box = await thing.boundingBox()
    return [box.x + box.width / 2, box.y + box.height / 2]
  }
  const drag = async (from, to, { says } = {}) => {
    await page.mouse.move(...(await middle(from)))
    await page.mouse.down()
    await page.mouse.move(...to, { steps: 5 })
    if (says) await page.locator('.tag', { hasText: says }).waitFor()
    await page.mouse.up()
  }
  return {
    page,
    card,
    button,
    panel,
    drag,
    window: (title) => page.getByRole('dialog', { name: title, exact: true }),
    pull: async (from, to, says) => drag(card(from).locator('.plug'), await middle(card(to)), { says }),
    open: (name) => card(name).locator('b').click(),
    changes: (count) => page.getByRole('button', { name: count ? new RegExp(`^Publish ?${count}$`) : /^Publish$/, disabled: !count }).waitFor(),
    list: () => page.getByRole('button', { name: /^Publish/ }).click(),
    publish: () => panel.getByRole('button', { name: /^Publish/ }).click(),
    map: (version) => button(`Map ${version}`).waitFor(),
    gone: (thing) => thing.waitFor({ state: 'detached' }),
    undo: () => page.keyboard.press('Meta+z'),
    redo: () => page.keyboard.press('Meta+Shift+z'),
    addDevice: async (name) => {
      await button('Device').click()
      await page.locator('.card .name:focus').fill(name)
      await page.locator('.card .name').click() // places the caret, opens nothing
      await page.keyboard.press('Enter')
      await card(name).getByText('no link').waitFor()
    },
  }
}

describe('the page', { concurrency: 3 }, () => {
  for (const machines of [5, 28]) {
    scenario(`a machine of ${machines} joins, its exit is set, undone, taken back; a restart keeps it all`, async (o, restart) => {
      if (machines === 28) await o.button('28 machines').click()
      await o.page.getByText(`all ${machines} online`).waitFor()
      await o.addDevice('tablet')
      await o.pull('tablet', 'relay', 'link tablet – relay')
      await o.window('tablet').getByText('thinkpol://').waitFor()
      await o.changes(0) // it isn't in the network yet
      await o.button('someone opens the link').click()
      await o.button('Approve').click()
      await o.map(13)
      await o.changes(0)

      await o.button('Overlay').click()
      await o.pull('tablet', 'relay-home', 'tablet: internet through relay-home')
      await o.changes(1)
      await o.undo()
      await o.card('tablet').getByText('no internet').waitFor()
      await o.changes(0)
      await restart()
      await o.button('Overlay').click()
      await o.redo()
      await o.card('tablet').getByText('via relay-home').waitFor()
      await restart()
      await o.list()
      await o.panel.getByText('tablet').waitFor()
      await o.button('Take all back').click()
      await o.changes(0)
      await restart()
      await o.card('tablet').waitFor()
      await o.changes(0)
    })
  }

  scenario('an invite expires, is declined, and only its machine goes out with Approve', async (o) => {
    await o.addDevice('tablet')
    await o.pull('tablet', 'nas', 'only to a server')
    await o.card('tablet').getByText('no link').waitFor()
    await o.pull('tablet', 'relay')
    await o.window('tablet').getByText('works once').waitFor()
    await o.button('the link expires').click()
    await o.button('New link').click()
    await o.window('tablet').getByText('works once').waitFor()
    await o.button('someone opens the link').click()
    await o.card('tablet').getByText(/^\d{3} \d{3}$/).waitFor()
    await o.button('Decline').click()
    await o.button('New link').click()
    await o.window('tablet').getByText('works once').waitFor()
    await o.button('someone opens the link').click()

    await o.card('desktop').click({ button: 'right' })
    await o.page.getByRole('menuitem', { name: 'Rename' }).click()
    await o.page.locator('.card .name:focus').fill('desk')
    await o.page.keyboard.press('Enter')
    await o.changes(1)
    await o.button('Approve').click()
    await o.map(13)
    await o.changes(1)
    await o.list()
    await o.panel.getByText('desktop name desk').waitFor()
    await o.publish()
    await o.map(14)
    await o.changes(0)
  })

  scenario('a server moves: who would be cut off, and the old address beside the new one', async (o) => {
    await o.open('relay')
    const bar = o.window('relay').locator('header')
    const { x, y } = await bar.boundingBox()
    await o.drag(bar, [400, 500])
    const moved = await bar.boundingBox()
    assert.ok(moved.x < x && moved.y > y)
    await o.window('relay').getByLabel('Address').fill('nonsense')
    await o.page.keyboard.press('Enter')
    await o.page.getByRole('alert').waitFor()
    await o.changes(0)
    await o.window('relay').getByLabel('Address').fill('198.51.100.9')
    await o.page.keyboard.press('Enter')
    await o.card('relay').getByText('cut off').waitFor()
    await o.list()
    await o.button('Publish anyway').waitFor()
    await o.button('Keep the old address too').click()
    await o.gone(o.card('relay').getByText('cut off'))
    await o.publish()
    await o.map(13)
    await o.open('relay')
    await o.button('Drop 198.51.100.7').click()
    await o.list()
    await o.panel.getByText('198.51.100.7').hover()
    await o.button('Take back').click()
    await o.changes(0)
  })

  scenario('a link: what is tried first, and the last one a machine has', async (o) => {
    const { page } = o
    await page.getByLabel('laptop – relay-home').focus()
    await page.keyboard.press('Enter')
    const link = o.window('laptop – relay-home')
    await link.getByRole('button', { name: /^Move .* up$/ }).click()
    await link.getByRole('switch').nth(1).click()
    await o.list()
    await o.panel.getByText('laptop – relay-home', { exact: true }).waitFor() // to reconnect
    await o.button('Take all back').click()
    await o.changes(0)

    await o.open('nas')
    await o.window('nas').getByRole('button', { name: /^relay reality/ }).click()
    await o.window('nas – relay').getByRole('button', { name: 'Remove' }).click()
    await o.changes(1)
    await page.getByLabel('nas – relay-home').focus()
    await page.keyboard.press('Enter')
    await page.keyboard.press('Escape')
    await o.gone(o.window('nas – relay-home'))
    await page.getByLabel('nas – relay-home').focus()
    await page.keyboard.press('Enter')
    await page.keyboard.press('Delete')
    await o.changes(2)
    await o.card('nas').getByText('cut off').waitFor()
  })

  scenario('Overlay: who talks to whom, and which sites go through which server', async (o) => {
    const { page } = o
    await page.keyboard.press('2')
    await o.pull('laptop', 'nas', 'already talk')
    await o.open('laptop')
    await o.window('laptop').getByText('laptop.example.tpol.internal').waitFor()
    await o.window('laptop').getByRole('switch', { name: 'nas' }).click()
    await o.changes(1)
    await o.window('laptop').getByRole('combobox').selectOption('relay')
    await o.card('laptop').getByText('via relay').waitFor()
    await o.changes(2)
    await page.keyboard.press('Escape')
    await o.button('example.com example.org').click()
    await o.window('Sites through relay').getByLabel('Add a site').fill('example.net')
    await page.keyboard.press('Enter')
    await o.button('example.com example.org example.net').waitFor()
    await o.button('Remove example.com').click()
    await o.button('example.org example.net').waitFor()
    await o.list()
    await o.publish()
    await o.map(13)
    await o.changes(0)
    await o.gone(o.panel)
  })

  scenario('trouble: the alarm leads to it, and a machine that was away takes the map later', async (o) => {
    const { page } = o
    await o.button('a link down').click()
    await page.locator('.alarm').click()
    await o.window('nas – relay-home').getByText('no answer').waitFor()
    await o.button('all well').click()
    await o.gone(page.locator('.alarm'))

    await o.button('nas offline').click()
    await o.open('desktop')
    await o.window('desktop').getByLabel('Name').fill('desk')
    await page.keyboard.press('Enter')
    await o.list()
    await o.publish()
    await o.button('Map 13 on 4 of 5').waitFor()
    await o.window('Maps').getByText('offline').waitFor()
    await o.button('all well').click()
    await o.map(13)
  })

  scenario('an earlier map comes back as changes; cards are dragged, removed and put in order', async (o) => {
    const { page } = o
    await o.button('Map 12').click()
    await o.button('Restore').last().click()
    await o.panel.getByText('Map 13').waitFor()
    await o.undo()
    await o.changes(0)

    await page.mouse.move(640, 700)
    await page.mouse.wheel(0, -100)
    const zoomed = await o.card('relay').boundingBox()
    await o.card('desktop').click({ button: 'right' })
    await page.getByRole('menuitem', { name: 'Remove' }).click()
    await page.locator('.card.gone', { hasText: 'desktop' }).waitFor()
    assert.deepEqual(await o.card('relay').boundingBox(), zoomed)
    await o.undo()
    await o.gone(page.locator('.card.gone'))

    const before = await o.card('nas').boundingBox()
    await o.drag(o.card('nas').locator('b'), [before.x + 300, before.y + 100])
    const after = await o.card('nas').boundingBox()
    assert.ok(after.x > before.x && after.y > before.y)
    assert.equal(await page.getByRole('dialog').count(), 0)
    await o.drag(o.button('Server'), [620, 640])
    await page.locator('.card .name:focus').press('Enter')
    await page.locator('.card.server.new').waitFor()
    await o.button('Arrange').click()
    await o.button('start over').click()
    await o.gone(page.locator('.card.new'))
    await o.changes(0)
  })

  scenario('Escape lets go of a pulled line', async (o) => {
    const { page } = o
    await o.addDevice('tablet')
    const from = await o.card('tablet').locator('.plug').boundingBox()
    const to = await o.card('relay').boundingBox()
    await page.mouse.move(from.x + 12, from.y + 24)
    await page.mouse.down()
    await page.mouse.move(to.x + 40, to.y + 30, { steps: 5 })
    await page.locator('.tag', { hasText: 'link tablet – relay' }).waitFor()
    await page.keyboard.press('Escape')
    await page.mouse.up()
    await o.gone(page.locator('.pulled'))
    await o.undo() // the tablet, as there is no link to undo first
    await o.gone(o.card('tablet'))
  })

  scenario('a line ends on the layer it began on', async (o) => {
    const { page } = o
    await o.addDevice('tablet')
    const from = await o.card('tablet').locator('.plug').boundingBox()
    const to = await o.card('relay').boundingBox()
    await page.mouse.move(from.x + 12, from.y + 24)
    await page.mouse.down()
    await page.mouse.move(to.x + 40, to.y + 30, { steps: 5 })
    await page.locator('.tag', { hasText: 'link tablet – relay' }).waitFor()
    await page.keyboard.press('2')
    await page.mouse.up()
    await o.card('tablet').getByText('waiting').waitFor()
  })
})
