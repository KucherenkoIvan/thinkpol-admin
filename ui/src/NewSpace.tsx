import { type ReactNode, useEffect, useState } from 'react'
import { getRecoveryKey } from './api'
import type { RecoveryKeyResponse, View } from './api.gen'
import { useHands } from './desk'
import { Icon, Section, Switch } from './parts'
import { Close } from './Windows'

// What a space gets before it is on the canvas: its name, its keys, this computer.

type FrameProps = { title: string; icon: string; close?: () => void; children: ReactNode }

const Frame = ({ title, icon, close, children }: FrameProps) => (
  <section className="window middle" role="dialog" aria-label={title}>
    <header>
      <Icon name={icon} />
      <b>{title}</b>
      {close && <Close close={close} />}
    </header>
    {children}
  </section>
)

export function SpaceName() {
  const { act } = useHands()
  const [name, setName] = useState('home')
  return (
    <Frame title="New space" icon="key">
      <form
        onSubmit={(event) => {
          event.preventDefault()
          void act({ do: 'name-space', to: name.trim() })
        }}
      >
        <Section>
          <label className="row">
            <span>Name</span>
            <input className="field" value={name} spellCheck={false} autoFocus onChange={(event) => setName(event.target.value)} />
          </label>
        </Section>
        <footer>
          <button className="button main">Create</button>
        </footer>
      </form>
    </Frame>
  )
}

// RecoveryKey is the only place that has the key besides the program's memory: it goes
// into a file or onto paper from here, and never into the browser's storage or a URL.
export function RecoveryKey() {
  const { act } = useHands()
  const [key, setKey] = useState<RecoveryKeyResponse>()
  const [kept, setKept] = useState(false)
  const load = () => {
    setKept(false)
    void getRecoveryKey().then(setKey)
  }
  useEffect(load, [])
  const [file, setFile] = useState('')
  useEffect(() => {
    if (!key) return
    const url = URL.createObjectURL(new Blob([key.text], { type: 'application/octet-stream' }))
    setFile(url)
    return () => URL.revokeObjectURL(url) // not once it is pressed: the browser may read it later
  }, [key])
  if (!key) return null
  const save = () => {
    const link = document.createElement('a')
    link.href = file
    link.download = key.file
    link.click()
    setKept(true)
  }
  const print = () => {
    window.print()
    setKept(true)
  }
  const go = async () => {
    if ((await act({ do: 'have-recovery-key', on: key.space })) === false) load() // the program may have made another since
  }
  return (
    <Frame title="Recovery key · not for this computer" icon="key">
      <pre className="key">{key.text}</pre>
      <footer>
        <button className="button" onClick={save}>
          Save…
        </button>
        <button className="button" onClick={print}>
          Print…
        </button>
        <button className="button main" disabled={!kept} onClick={go}>
          OK
        </button>
      </footer>
    </Frame>
  )
}

// ThisComputer asks what a machine that joins by a link is asked. Until the admin says, it is
// as the space has it for new nodes.
export function ThisComputer({ view, close }: { view: View; close: () => void }) {
  const { act } = useHands()
  const [pressed, setPressed] = useState<{ lan?: boolean; tunnel?: boolean }>({})
  const usual = (name: string) => view.defaults.find(({ key }) => key === name)?.value
  const { lan = usual('lan') === 'on', tunnel = usual('tunnel') !== 'off' } = pressed
  return (
    <Frame title="This computer" icon="laptop" close={close}>
      <Section>
        <div className="row">
          <span>LAN</span>
          <Switch label="LAN" on={lan} press={() => setPressed({ ...pressed, lan: !lan })} />
        </div>
        <div className="row">
          <span>Tunnel</span>
          <Switch label="Tunnel" on={tunnel} press={() => setPressed({ ...pressed, tunnel: !tunnel })} />
        </div>
      </Section>
      <footer>
        <button className="button main" onClick={() => act({ do: 'add-computer', lan, tunnel })}>
          Add
        </button>
      </footer>
    </Frame>
  )
}
