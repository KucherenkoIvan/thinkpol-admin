// What the admin does, in the installed Chrome against the real program with
// its example network. `make test-page` builds the program first.
import assert from 'node:assert/strict'
import { spawn } from 'node:child_process'
import { createInterface } from 'node:readline'
import { mkdtemp, readdir, readFile, rm } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { after, describe, test } from 'node:test'
import { chromium } from 'playwright-core'
import { linkEnds } from '../src/drawing.ts'

const bin = (name) => new URL(`../../bin/${name}`, import.meta.url).pathname
const chrome = await chromium.launch({ channel: 'chrome' })
after(() => chrome.close())

// play runs the program on a new example space. It is told what happens there
// (see internal/example/play) and answers in lines.
function play(flags) {
  const app = spawn(bin('play'), [bin('tpol-admin'), ...flags, '-no-open'], { stdio: ['pipe', 'pipe', 'inherit'] })
  const ended = new Promise((resolve) => app.once('exit', resolve))
  const lines = createInterface(app.stdout)[Symbol.asyncIterator]()
  const next = async () => (await lines.next()).value
  return {
    next,
    say: (words) => app.stdin.write(`${words}\n`),
    stop: () => (app.stdin.end(), ended),
  }
}

// scenario runs steps on a new example. Every waitFor in them is an assertion:
// it fails when what it waits for doesn't come.
const scenario = (name, steps, flags = []) =>
  test(name, { timeout: 60_000 }, async () => {
    const app = play(flags)
    const context = await chrome.newContext({ viewport: { width: 1280, height: 800 } })
    const page = await context.newPage()
    page.setDefaultTimeout(10_000)
    const errors = []
    let there
    page.on('pageerror', (error) => errors.push(error.message))
    const open = async () => {
      await page.goto(await app.next())
      if (!flags.length) await page.getByText('3 online', { exact: true }).waitFor()
    }
    try {
      await open()
      await steps(
        admin(page, app),
        async () => {
          app.say('restart')
          await open()
        },
        // another computer, with nothing on it
        async () => {
          there = play(['-new'])
          const other = await context.newPage()
          other.setDefaultTimeout(10_000)
          other.on('pageerror', (error) => errors.push(error.message))
          await other.goto(await there.next())
          return admin(other, there)
        },
      )
      assert.deepEqual(errors, [])
    } finally {
      await context.close()
      await there?.stop()
      await app.stop()
    }
  })

function admin(page, app) {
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
    say: app.say,
    card,
    button,
    panel,
    drag,
    window: (title) => page.getByRole('dialog', { name: title, exact: true }),
    pull: async (from, to, says) => drag(card(from).locator('.plug'), await middle(card(to)), { says }),
    open: (name) => card(name).locator('b').click(),
    // knows waits until a node has told which map it has: it is online before that
    knows: async (name) => {
      await card(name).locator('b').click()
      await page.getByRole('dialog', { name, exact: true }).getByText('Map', { exact: true }).waitFor()
      await page.keyboard.press('Escape')
    },
    changes: (count) => page.getByRole('button', { name: count ? new RegExp(`^Publish ?${count}$`) : /^Publish$/, disabled: !count }).waitFor(),
    list: () => page.getByRole('button', { name: /^Publish/ }).click(),
    publish: () => panel.getByRole('button', { name: /^Publish/ }).click(),
    map: (version) => button(`Map ${version}`).waitFor(),
    gone: (thing) => thing.waitFor({ state: 'detached' }),
    // asks has a new machine open the link in the window, and returns the join code its owner sees
    asks: async (name) => {
      app.say(`join ${await page.getByRole('dialog', { name }).locator('output').textContent()}`)
      const code = (await app.next()).replace('join code ', '')
      await card(name).getByText(code, { exact: true }).waitFor()
    },
    addNode: async (address) => {
      await button('Node').click()
      const window = page.getByRole('dialog')
      await window.getByLabel('SSH address').fill(address)
      await window.getByRole('button', { name: 'Connect' }).click()
      return window
    },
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

test('a link runs behind no other card, however far down its device is', () => {
  const devices = [0, 1, 2, 3, 4, 5].map((i) => [`device-${i}`, { x: 0, y: i * 104, height: 54 }])
  const places = new Map([...devices, ['server', { x: 352, y: 0, height: 54 }]])
  const links = devices.map(([id]) => ({ id: `${id}~server`, from: id, to: 'server' }))
  const ends = linkEnds(links, places)
  for (const { id, from } of links) {
    assert.equal(ends.get(`${id} ${from}`).x, 212) // its right side
    assert.equal(ends.get(`${id} server`).x, 352)
  }
})

describe('the page', { concurrency: 3 }, () => {
  scenario('a space begins in an empty folder, in two tabs, and every step is left and come back to; it is restored on another computer', async (o, restart, another) => {
    const { page } = o
    const text = (of) => of.locator('.key').textContent()
    const ok = (of) => of.getByRole('button', { name: 'OK', exact: true })
    await o.button('Create').waitFor()
    let other = await page.context().newPage()
    await other.goto(page.url())
    await other.getByLabel('Name').waitFor()
    await page.getByLabel('Name').fill('At home')
    await o.button('Create').click()
    await page.getByRole('alert').waitFor()
    await page.getByLabel('Name').fill('attic')
    await page.keyboard.press('Enter')

    const first = await text(page)
    assert.match(first, /tprecsk:/)
    assert.equal(await text(other), first)
    await other.close()
    await o.button('Save…').click()
    await restart() // the key was nowhere but in the program
    const key = await text(page)
    assert.notEqual(key, first)
    assert.ok(await ok(page).isDisabled())
    const saved = page.waitForEvent('download')
    await o.button('Save…').click()
    assert.equal(await readFile(await (await saved).path(), 'utf8'), key)
    await page.reload()
    assert.equal(await text(page), key)
    assert.ok(await ok(page).isDisabled())
    other = await page.context().newPage()
    await other.goto(page.url())
    await o.button('Print…').click()
    const folder = page.getByLabel('Backups in')
    assert.equal(await folder.inputValue(), 'iCloud Drive/thinkpol')
    const backups = await mkdtemp(join(tmpdir(), 'tp'))
    await folder.fill(join(backups, 'no', 'such'))
    await ok(page).click()
    await page.getByRole('alert').getByText('no such folder').waitFor()
    await folder.fill(backups)
    await ok(page).click()
    await o.button('Add').waitFor()
    await other.getByRole('button', { name: 'Add', exact: true }).waitFor()
    await other.close()
    const kept = await page.evaluate(() => JSON.stringify([localStorage, sessionStorage, document.cookie, location.href, performance.getEntries()]))
    assert.ok(!kept.includes('tprecsk:'), kept)

    await o.button('Close').click()
    await o.gone(o.button('Add'))
    await o.button('This computer').click()
    await page.goBack()
    await page.goForward()
    await o.button('Add').click()
    await o.card('laptop').getByText('this computer').waitFor()
    await o.gone(o.button('This computer'))
    await page.reload()
    await o.card('laptop').waitFor()
    await o.undo()
    await o.gone(o.card('laptop'))
    await o.redo()
    await o.card('laptop').waitFor()

    const window = await o.addNode('root@rented')
    await window.getByRole('switch', { name: 'Ingress' }).click()
    await window.getByLabel('Looks like').fill('www.example.net')
    await page.keyboard.press('Enter')
    await window.getByText('TLS 1.3').waitFor()
    await window.getByRole('button', { name: 'Set up' }).click()
    await o.card('rented').getByText('ready').waitFor()
    await page.keyboard.press('Escape')
    await o.pull('laptop', 'rented')
    await o.changes(3)
    o.say('machine rented cut space/map.bin')
    await o.list()
    await o.publish()
    await o.panel.getByText('Not sent').waitFor()
    await o.map(1)
    await restart()
    await o.list()
    await o.panel.getByRole('button', { name: 'Send' }).click()
    await o.panel.getByText('rented').waitFor() // it gets the map first, and nobody answers at its address
    await o.button('Publishing').waitFor()

    await page.keyboard.press('Escape')
    await o.button('Backups').click()
    await o.panel.getByText('Last map').waitFor()
    await o.panel.getByLabel('Recovery key', { exact: true }).fill('0'.repeat(64))
    await o.button('Check').click()
    await page.getByRole('alert').getByText("doesn't open").waitFor()
    await o.panel.getByLabel('Recovery key', { exact: true }).fill(key.match(/[0-9a-f]{64}(?="\s*$)/)[0])
    await o.button('Check').click()
    await o.panel.getByText('Opens the backup · now').waitFor()
    assert.equal(await o.panel.getByLabel('Recovery key', { exact: true }).inputValue(), '')
    await o.panel.getByLabel('Folder').fill(join(backups, 'other'))
    await page.keyboard.press('Enter')
    await o.panel.getByLabel('Folder').and(page.locator(`[value$="other"]`)).waitFor()

    const file = (await readdir(backups)).find((name) => name.endsWith('.backup'))
    const r = await another()
    const restore = r.window('Restore a space')
    const done = restore.getByRole('button', { name: 'Restore', exact: true })
    await r.button('Restore…').click()
    assert.ok(await done.isDisabled())
    await restore.getByLabel('Backup file').setInputFiles(join(backups, file))
    await restore.getByText(file).waitFor()
    await restore.getByLabel('Recovery key', { exact: true }).fill('0'.repeat(64))
    await done.click()
    await r.page.getByRole('alert').getByText("doesn't open").waitFor()
    await restore.getByLabel('Recovery key file').setInputFiles({ name: 'recovery.key', mimeType: 'text/plain', buffer: Buffer.from(key) })
    await done.click()
    await r.page.getByText(/^backup · /).waitFor()
    await r.card('laptop').getByText('removed').waitFor()
    await r.page.getByText('No backup').waitFor()
    await r.window('This computer').getByRole('button', { name: 'Add' }).click()
    await r.page.locator('.card').getByText('this computer').waitFor()
    const there = await r.page.evaluate(() => JSON.stringify([localStorage, sessionStorage, document.cookie, location.href, performance.getEntries()]))
    assert.ok(!there.includes(key.match(/[0-9a-f]{64}(?="\s*$)/)[0]), there)
    await r.list()
    await r.publish()
    await r.map(2)
    await r.gone(r.card('laptop').getByText('removed'))
    await r.gone(r.page.getByText(/^backup · /))
    await rm(backups, { recursive: true })
  }, ['-new'])

  scenario('a space without a server lets a second computer in', async (o) => {
    const { page } = o
    await o.button('Create').click()
    await o.button('Save…').click()
    await page.getByRole('button', { name: 'OK', exact: true }).click()
    await page.getByRole('switch', { name: 'LAN' }).click()
    await o.button('Add').click()
    await o.addDevice('tablet')
    await o.open('tablet')
    const window = o.window('tablet')
    await window.getByText('No link to laptop').waitFor()
    assert.ok(await window.getByRole('switch', { name: 'Relay', exact: true }).isDisabled())
    for (const name of ['Ingress', 'Public STUN servers', 'Public Nostr relays']) {
      await window.getByRole('switch', { name, checked: false }).click()
      await window.getByRole('switch', { name, checked: true }).waitFor()
    }
    await o.pull('tablet', 'laptop')
    await page.getByRole('alert').getByText('publish').waitFor()
    await o.list()
    await o.publish()
    await o.map(1)
    await page.keyboard.press('Escape')
    await o.card('laptop').getByText("doesn't allow ingress").waitFor()
    await o.open('laptop')
    await o.window('laptop').getByText('tpol config allow +ingress').waitFor()
    await page.keyboard.press('Escape')
    await o.pull('tablet', 'laptop')
    await page.getByRole('alert').getByText("doesn't allow ingress").waitFor()
    o.say('allow')
    await o.open('laptop')
    await o.gone(o.window('laptop').getByText('tpol config allow'))
    await page.keyboard.press('Escape')
    await o.pull('tablet', 'laptop', 'link tablet – laptop')
    await o.asks('tablet')
    assert.equal(await o.card('tablet').getByRole('switch').count(), 1) // LAN: there is no way out
    await o.button('Approve').click()
    await o.window('tablet').waitFor({ state: 'detached' })
    await o.map(2)
    await o.button('Defaults').click()
    await o.panel.getByRole('switch', { name: 'Public STUN servers', checked: true }).waitFor()
  }, ['-new'])

  scenario('a machine is set up over SSH, cut off half way, and goes on', async (o) => {
    let window = await o.addNode('root@no-key-there')
    await window.getByText('ssh-copy-id root@no-key-there').waitFor()
    await o.card('no-key-there').getByText('no key there').waitFor()
    await o.button('Cancel').click()
    await o.gone(o.card('no-key-there'))

    window = await o.addNode('root@never-seen')
    await window.getByText('SHA256:').waitFor()
    await o.button('Accept').click()
    await window.getByText('Debian 13').waitFor()
    await o.button('Cancel').click()
    await o.gone(window)

    window = await o.addNode('root@with-a-site')
    await window.getByRole('switch', { name: 'Ingress' }).click()
    await window.getByText('nginx').waitFor()
    const setUp = window.getByRole('button', { name: 'Set up' })
    assert.ok(await setUp.isDisabled())
    assert.ok(await window.getByRole('switch', { name: 'Tunnel' }).isDisabled())
    assert.ok(await window.getByRole('switch', { name: 'LAN' }).isEnabled())
    await o.button('Cancel').click()
    await o.gone(window)

    window = await o.addNode('root@rented')
    await window.getByText('memory only').waitFor()
    await window.getByRole('switch', { name: 'Relay' }).click()
    await window.getByRole('switch', { name: 'Ingress' }).click()
    await window.getByLabel('Looks like').fill('www.example.net')
    await o.page.keyboard.press('Enter')
    await window.getByText('TLS 1.3').waitFor()
    await o.changes(0)
    o.say('machine rented cut config init')
    await setUp.click()
    await window.getByText('connection lost').waitFor()
    await o.card('rented').getByText('cut off half way').waitFor()
    await o.button('Go on').click()
    await o.card('rented').getByText('ready').waitFor()
    await o.changes(1)

    await o.pull('laptop', 'rented', 'link laptop – rented')
    await o.changes(2)
    await o.open('rented')
    window = o.window('rented')
    await window.getByRole('switch', { name: 'Relay' }).click()
    await o.list()
    await o.panel.getByText('rented').first().waitFor()
  })

  scenario("a member's machine lets another device's traffic out", async (o) => {
    let window = await o.addNode('root@rented')
    await window.getByText('memory only').waitFor()
    await window.getByRole('switch', { name: 'LAN' }).click()
    await window.getByRole('switch', { name: 'Egress' }).click()
    await window.getByRole('button', { name: 'Set up' }).click()
    await o.card('rented').getByText('ready').waitFor()
    await o.pull('rented', 'relay', 'link rented – relay')

    await o.button('Overlay').click()
    await o.open('rented')
    window = o.window('rented')
    const exits = window.getByLabel('everything else').locator('option')
    assert.deepEqual(await exits.allTextContents(), ['none', 'relay-home', 'relay'])
    await o.page.keyboard.press('Escape')
    await o.open('laptop')
    window = o.window('laptop')
    await window.getByLabel('everything else').selectOption('rented')
    await o.card('laptop').getByText('via rented').waitFor()
    await window.getByRole('switch', { name: 'rented', checked: false }).waitFor() // they don't talk
    await o.page.keyboard.press('Escape')
    await o.open('rented')
    await o.window('rented').getByText('Traffic out').waitFor()
    await o.window('rented').getByText('Add sites').click()
    await o.page.getByLabel('Add a site').fill('example.net')
    await o.page.keyboard.press('Enter')
    await o.button('Remove example.net').waitFor()
  })

  scenario('a machine joins, its exit node is set, undone, taken back; a restart keeps it all', async (o, restart) => {
    await o.addDevice('tablet')
    await o.pull('tablet', 'relay', 'link tablet – relay')
    await o.window('tablet').getByText('thinkpol://').waitFor()
    await o.changes(0) // it isn't in the network yet
    await o.asks('tablet')
    await o.button('Approve').click()
    await o.window('tablet').waitFor({ state: 'detached' })
    await o.card('tablet').locator('.code').waitFor({ state: 'detached' })
    await o.changes(0)

    await o.button('Overlay').click()
    await o.pull('tablet', 'relay', 'tablet: internet through relay')
    await o.changes(1)
    await o.undo()
    await o.card('tablet').getByText('via relay-home').waitFor()
    await o.changes(0)
    await restart()
    await o.button('Overlay').click()
    await o.redo()
    await o.card('tablet').getByText('via relay', { exact: true }).waitFor()
    await restart()
    await o.list()
    await o.panel.getByText('tablet').waitFor()
    await o.button('Take all back').click()
    await o.changes(0)
    await restart()
    await o.card('tablet').waitFor()
    await o.changes(0)
  })

  scenario('a space of a home computer and its exit lets devices in, and is taken apart', async (o) => {
    const { page } = o
    const publish = async (version) => {
      await o.list()
      await o.publish()
      await o.map(version)
      await o.changes(0)
    }
    const press = async (name) => {
      await o.open('laptop')
      await o.window('laptop').getByRole('switch', { name }).click()
      await page.keyboard.press('Escape')
    }
    const join = async (name) => {
      await o.addDevice(name)
      await o.pull(name, 'laptop')
      await o.asks(name)
      await page.keyboard.press('Escape')
    }
    const tunnel = (name) => o.card(name).getByRole('switch', { name: 'Tunnel' })
    const approve = async (name) => {
      await o.button('Approve').click()
      await o.card(name).locator('.code').waitFor({ state: 'detached' })
    }
    await join('first')
    await o.card('first').getByText('No way to relay').waitFor()
    assert.ok(await tunnel('first').isDisabled())
    assert.equal(await tunnel('first').getAttribute('aria-checked'), 'false')
    await approve('first')

    await join('second')
    await press('Relay') // in the draft alone
    await o.changes(1)
    assert.ok(await tunnel('second').isDisabled())
    await approve('second')
    await publish(4)

    await join('third')
    await o.card('third').getByText('Tunnel', { exact: true }).waitFor()
    assert.equal(await tunnel('third').getAttribute('aria-checked'), 'true')
    const lan = o.card('third').getByRole('switch', { name: 'LAN' })
    await lan.click()
    await o.button('Approve').click()
    await page.getByRole('alert').getByText('switch LAN on').waitFor()
    await lan.click()
    await approve('third')
    await page.keyboard.press('2')
    await o.card('third').getByText('via relay').waitFor()
    await page.keyboard.press('1')

    await o.open('relay')
    await o.window('relay').getByLabel('Name').fill('away')
    await page.keyboard.press('Enter')
    await o.changes(1)
    await publish(6)

    const remove = async (name) => {
      await o.card(name).click({ button: 'right' })
      await page.getByRole('menuitem', { name: 'Remove' }).click()
      await o.card(name).getByText('removed').waitFor()
    }
    await remove('laptop')
    await o.list()
    await o.panel.getByText('this computer would leave the space').waitFor()
    assert.ok(await o.panel.getByRole('button', { name: /^Publish/ }).isDisabled())
    await o.button('Take all back').click()
    await remove('away') // the others find this computer by themselves
    await publish(7)
    await o.gone(o.card('away'))
    for (const name of ['first', 'second', 'third']) await remove(name)
    await publish(8)
    await o.gone(o.card('third'))

    // a refusal at the edge of the window is read whole
    await o.button('Device').click()
    const name = page.locator('.card .name:focus')
    const { y, height } = await name.boundingBox()
    const edge = Math.round(y + height) + 6
    await page.setViewportSize({ width: 1280, height: edge })
    await name.fill('Not a name')
    await page.keyboard.press('Enter')
    const alert = page.getByRole('alert')
    await alert.waitFor()
    const said = await alert.boundingBox()
    assert.ok(said.y + said.height <= edge, `${said.y + said.height} of ${edge}`)
  }, ['-home'])

  scenario("a device gets less than it asks for, leaves, and its name goes to the next one", async (o) => {
    const { page } = o
    const join = async () => {
      await o.addDevice('tablet')
      await o.pull('tablet', 'relay')
      await o.asks('tablet')
      await page.keyboard.press('Escape')
    }
    const ask = (name, checked) => o.card('tablet').getByRole('switch', { name, checked })
    await join()
    await ask('LAN', true).waitFor()
    await ask('Tunnel', true).click()
    await ask('LAN', true).click()
    await o.button('Approve').click()
    await page.getByRole('alert').getByText('switch one on').waitFor()
    await ask('LAN', false).click()
    await o.button('Approve').click()
    await o.card('tablet').locator('.code').waitFor({ state: 'detached' })
    await o.button('Overlay').click()
    await o.card('tablet').getByText('direct').waitFor()
    await o.button('Network').click()

    await o.card('tablet').click({ button: 'right' })
    await page.getByRole('menuitem', { name: 'Remove' }).click()
    await o.list()
    await o.publish()
    await o.gone(o.card('tablet'))
    await o.changes(0)
    await join()
    await o.button('Approve').click()
    await o.card('tablet').locator('.code').waitFor({ state: 'detached' })
    await o.button('Overlay').click()
    await o.card('tablet').getByText('via relay-home').waitFor()
  })

  scenario('an invite is declined, and only its machine goes out with Approve', async (o) => {
    await o.addDevice('tablet')
    await o.pull('tablet', 'nas', 'nas lets no devices in')
    await o.card('tablet').getByText('no link').waitFor()
    await o.pull('tablet', 'relay')
    await o.window('tablet').getByText('works once').waitFor()
    await o.asks('tablet')
    await o.button('Decline').click()
    await o.button('New invite').click()
    await o.window('tablet').getByText('works once').waitFor()
    await o.asks('tablet')

    await o.card('desktop').click({ button: 'right' })
    await o.page.getByRole('menuitem', { name: 'Rename' }).click()
    await o.page.locator('.card .name:focus').fill('desk')
    await o.page.keyboard.press('Enter')
    await o.changes(1)
    await o.button('Approve').click()
    await o.card('tablet').locator('.code').waitFor({ state: 'detached' })
    await o.changes(1)
    await o.list()
    await o.panel.getByText('desktop name desk').waitFor()
    await o.publish()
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
    await o.map(2)
    await o.open('relay')
    await o.button('Drop 198.51.100.7').click()
    await o.list()
    await o.panel.getByText('198.51.100.7').hover()
    await o.button('Take back').click()
    await o.changes(0)
  })

  scenario('what the admin opens while a map goes out stays open', async (o) => {
    const { page } = o
    const rename = async (name, to) => {
      await o.window(name).getByLabel('Name').fill(to)
      await page.keyboard.press('Enter')
    }
    let answer
    const opened = new Promise((resolve) => (answer = resolve))
    await page.route('**/api/actions*', async (route) => {
      if (route.request().postDataJSON().do !== 'publish') return route.continue()
      const response = await route.fetch()
      await opened
      await route.fulfill({ response })
    })
    await o.knows('relay')
    o.say('down relay') // the map goes out for as long as it doesn't answer
    await page.locator('.alarm').waitFor()
    await o.open('desktop')
    await rename('desktop', 'desk')
    await o.list()
    await o.publish()
    await o.map(2)
    await o.open('nas')
    const answered = page.waitForResponse((response) => response.request().postData()?.includes('"publish"'))
    answer()
    await (await answered).finished()
    await rename('nas', 'store')
    await o.button('Publishing').click()
    await o.panel.getByText('no answer').waitFor()
    o.say('up')
    await o.panel.getByText('nas name store').waitFor()
    await o.panel.getByRole('button', { name: 'Take all back' }).click()
    await o.changes(0)
  })

  scenario('a link: what is tried first, and the last one a node has', async (o) => {
    const { page } = o
    await page.getByLabel('laptop – relay-home').focus()
    await page.keyboard.press('Enter')
    const link = o.window('laptop – relay-home')
    await link.getByRole('button', { name: /^Move .* up$/ }).click()
    await link.getByRole('switch').nth(1).click()
    await link.getByLabel('While idle').selectOption('stays open')
    await o.list()
    await o.panel.getByText('stays open').waitFor()
    await o.panel.getByText('laptop – relay-home', { exact: true }).waitFor() // to reconnect
    await o.button('Take all back').click()
    await o.changes(0)

    await o.open('nas')
    await o.window('nas').getByRole('button', { name: /^relay (reality|udp)/ }).click()
    await o.window('nas – relay').getByRole('button', { name: 'Remove' }).click()
    await o.changes(1)
    await page.getByLabel('nas – relay-home').focus()
    await page.keyboard.press('Enter')
    await page.keyboard.press('Escape')
    await o.gone(o.window('nas – relay-home'))
    await page.getByLabel('nas – relay-home').focus()
    await page.keyboard.press('Enter')
    await page.keyboard.press('Delete')
    await o.changes(4) // nor does it talk to the two devices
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
    await o.map(2)
    await o.changes(0)
    await o.gone(o.panel)
  })

  scenario('a site goes out directly, through a server, and back', async (o) => {
    const { page } = o
    await page.keyboard.press('2')
    await o.button('Add direct sites').click()
    const direct = o.window('Direct sites')
    const add = async (where, site) => {
      await where.getByLabel('Add a site').fill(site)
      await page.keyboard.press('Enter')
    }
    await add(direct, 'example.net')
    await o.button('example.net').waitFor()
    await add(direct, 'example.com') // from relay's
    await o.button('example.com example.net').waitFor()
    await o.button('example.org').waitFor()
    await o.changes(1)
    await o.open('laptop')
    await o.window('laptop').getByText('example.com, example.net').waitFor()
    await o.window('laptop').getByText('direct', { exact: true }).waitFor()

    await page.keyboard.press('Escape') // its window lies over the door
    await o.button('example.org').click()
    await add(o.window('Sites through relay'), 'example.net')
    await o.button('example.org example.net').waitFor()
    await o.button('example.com').click()
    await direct.getByRole('button', { name: 'Remove example.com' }).click()
    await o.button('Add direct sites').waitFor()
    await page.keyboard.press('Escape')
    await o.undo()
    await o.undo()
    await o.button('example.com example.net').waitFor()
    await o.list()
    await o.panel.getByRole('button', { name: 'Take back' }).click()
    await o.button('example.com example.org').waitFor()
    await o.button('Add direct sites').waitFor()
    await o.changes(0)
  })

  scenario('a default for all, one node with its own, back again, and the switches of a new node', async (o) => {
    const { page } = o
    const pick = (where, label, to) => where.getByRole('combobox', { name: label }).selectOption(to)
    const type = async (where, label, text) => {
      await where.getByRole('textbox', { name: label }).fill(text)
      await page.keyboard.press('Enter')
    }
    await o.button('Defaults').click()
    await pick(o.panel, 'Kill switch', 'on')
    await type(o.panel, 'udp idle check', '1m')
    await page.getByRole('alert').waitFor()
    await type(o.panel, 'udp idle check', '30s-1m')
    await pick(o.panel, 'Egress', 'on')
    await type(o.panel, 'Apps on phones', 'org.example.browser')
    await o.changes(4)

    await o.open('nas')
    const nas = o.window('nas')
    await nas.getByRole('tab', { name: 'Defaults' }).click()
    await pick(nas, 'Kill switch', 'off')
    await type(nas, 'udp wake-up, s', '5')
    await nas.getByText('relay built in').waitFor()
    await o.changes(6)
    await nas.getByRole('button', { name: 'Drop Kill switch' }).click()
    await o.changes(5)
    await type(nas, 'udp wake-up, s', '')
    await o.changes(4)
    await o.gone(nas.getByRole('button', { name: /^Drop/ }))
    assert.equal(await nas.getByRole('combobox', { name: 'Kill switch' }).locator('option:checked').textContent(), 'on')
    assert.equal(await nas.getByRole('textbox', { name: 'udp idle check' }).getAttribute('placeholder'), '30s-1m')
    assert.equal(await nas.getByRole('textbox', { name: 'Apps on phones' }).getAttribute('placeholder'), 'org.example.browser')

    const window = await o.addNode('root@rented')
    await window.getByRole('switch', { name: 'Egress', checked: true }).waitFor()
    await o.button('Cancel').click()
    await o.list()
    await o.panel.getByText('laptop, desktop, nas', { exact: false }).first().waitFor()
    await o.publish()
    await o.map(2)
    await o.changes(0)
    await o.button('Defaults').click()
    await o.panel.getByRole('button', { name: 'Drop Kill switch' }).click()
    await o.changes(1)
  })

  scenario('trouble: the alarm leads to it, and nothing is known when thinkpol is off', async (o) => {
    const { page } = o
    await o.knows('relay')
    o.say('down relay')
    await page.locator('.alarm').click()
    await o.window('laptop – relay').getByText('no answer').waitFor()
    await o.open('desktop')
    await o.window('desktop').getByLabel('Name').fill('desk')
    await page.keyboard.press('Enter')
    await o.list()
    await o.publish()
    await o.panel.getByText('no answer').waitFor()
    await page.keyboard.press('Escape')
    o.say('up')
    await o.gone(page.locator('.alarm'))
    await o.map(2)
    await o.changes(0)

    o.say('off')
    await page.getByText("this computer isn't connected").waitFor()
    await o.undo()
    await o.addDevice('tablet')
    await o.pull('tablet', 'relay')
    await page.getByRole('alert').getByText("this computer isn't connected").waitFor()
    await o.undo()
    o.say('up')
    await page.getByText('3 online', { exact: true }).waitFor()
  })

  scenario('a link at rest and one never used are no trouble', async (o) => {
    const { page } = o
    for (const server of ['relay-home', 'relay']) {
      await page.getByLabel(`laptop – ${server}`, { exact: true }).focus()
      await page.keyboard.press('Enter')
      await o.window(`laptop – ${server}`).getByLabel('While idle').selectOption('suspends when idle')
      await page.keyboard.press('Escape')
    }
    await o.list()
    await o.publish()
    await o.map(2)
    await page.keyboard.press('Escape')
    await o.open('laptop')
    const window = o.window('laptop')
    await window.getByRole('tab', { name: 'Health' }).click()
    await window.getByRole('button', { name: /suspended/ }).waitFor()
    await window.getByRole('button', { name: /^relay.* up/ }).click() // never used here, so by the server's word
    const link = o.window(/^laptop – relay/)
    await link.getByText('1 h ago').waitFor()
    await page.getByText('3 online', { exact: true }).waitFor()
    assert.equal(await page.locator('.window .trouble, .broken, .alarm').count(), 0)
  })

  scenario('wrong is told by the servers: a cut link between two, and a problem', async (o) => {
    const { page } = o
    const broken = page.locator('.wire.broken')
    await o.open('relay')
    await o.window('relay').getByRole('tab', { name: 'Health' }).click()
    await o.window('relay').getByText(/^udp · \d+ ms/).first().waitFor() // which it tells only while the admin looks
    await page.keyboard.press('Escape')
    o.say('cut relay-home relay')
    await page.locator('.alarm', { hasText: 'no answer' }).click()
    assert.equal(await broken.count(), 1)
    await o.window(/^relay(-home)? – relay(-home)?$/).getByText('Last failure').first().waitFor()
    assert.equal(await page.locator('.card.broken').count(), 0)
    o.say('cut desktop relay') // which is off, and no trouble
    await o.open('relay')
    const window = o.window('relay')
    await window.getByRole('tab', { name: 'Health' }).click()
    await window.getByRole('button', { name: /^desktop down/ }).waitFor()
    await window.getByText('down · no answer').first().waitFor()
    assert.equal(await window.locator('.trouble').count(), 2) // its link with relay-home, now and in the last minutes
    assert.equal(await broken.count(), 1)
    await o.open('desktop')
    await o.window('desktop').getByRole('tab', { name: 'Health' }).click()
    await o.window('desktop').getByRole('button', { name: /^relay down/ }).waitFor() // by the server's word
    await o.window('desktop').getByRole('button', { name: /^relay-home up/ }).waitFor()
    o.say('cut desktop relay-home')
    await o.window('desktop').getByText('off since now').waitFor()
    assert.equal(await o.window('desktop').locator('.trouble').count(), 0)
    o.say('up')
    await o.gone(broken)
    await o.gone(page.locator('.alarm'))

    o.say('ails relay apply_failed')
    await o.card('relay').getByText('map not applied').waitFor()
    assert.equal(await page.locator('.card.broken').count(), 1)
    await o.open('relay')
    await window.getByRole('tab', { name: 'Health' }).click()
    await window.getByText('Problems').waitFor()
    o.say('ails relay ')
    await o.gone(page.locator('.card.broken'))
    await window.getByText('map not applied · over').waitFor()

    const code = 'a_new_code_'.repeat(6).slice(0, 64) // the longest that a node may say
    o.say(`ails relay ${code}`)
    await window.getByText(code).nth(1).waitFor()
    assert.ok(await window.locator('.health').evaluate((box) => box.scrollWidth <= box.clientWidth))
    await page.locator('.wire .flow').first().waitFor({ state: 'attached' })
    await o.button('Overlay').click()
    assert.deepEqual(await page.locator('.wire .flow').evaluateAll((all) => [...new Set(all.map((path) => getComputedStyle(path).display))]), ['none'])
  })

  scenario('the spec is written by somebody else while the page is open', async (o) => {
    o.say('spec - {name: camera}')
    await o.card('camera').waitFor()
    await o.list()
    await o.panel.getByText('camera.pub').waitFor() // no map can be made without its keys
    await o.publish()
    await o.page.getByRole('alert').waitFor()
    await o.map(1)
  })

  scenario('an earlier map comes back as changes; cards are dragged, removed and put in order', async (o) => {
    const { page } = o
    await o.open('desktop')
    await o.window('desktop').getByLabel('Name').fill('desk')
    await page.keyboard.press('Enter')
    await o.list()
    await o.publish()
    await o.changes(0) // the panel closes once the map is out
    await o.button('Map 2').click()
    await o.button('Restore').click()
    await o.panel.getByText('desk name desktop').waitFor()
    await o.undo()
    await o.changes(0)

    await page.mouse.move(640, 700)
    await page.mouse.wheel(0, -100)
    const zoomed = await o.card('relay').boundingBox()
    await o.card('desk').click({ button: 'right' })
    await page.getByRole('menuitem', { name: 'Remove' }).click()
    await page.locator('.card.gone', { hasText: 'desk' }).waitFor()
    assert.deepEqual(await o.card('relay').boundingBox(), zoomed)
    await o.undo()
    await o.gone(page.locator('.card.gone'))

    const before = await o.card('nas').boundingBox()
    await o.drag(o.card('nas').locator('b'), [before.x + 300, before.y + 100])
    const after = await o.card('nas').boundingBox()
    assert.ok(after.x > before.x && after.y > before.y)
    assert.equal(await page.getByRole('dialog').count(), 0)
    await o.drag(o.button('Device'), [620, 640])
    await page.locator('.card .name:focus').press('Enter')
    await page.locator('.card.new').waitFor()
    await o.button('Arrange').click()
    await o.button('Undo').click()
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
