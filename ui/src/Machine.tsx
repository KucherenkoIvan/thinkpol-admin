import { useEffect, useState } from 'react'
import { getAddresses } from './api'
import type { CheckView, MachineView } from './api.gen'
import { cx, useHands } from './desk'
import { Copy, Field, Mark, Section, Switch } from './parts'

export const switches: Record<string, string> = { ingress: 'Ingress', relay: 'Relay', egress: 'Egress', lan: 'LAN', tunnel: 'Tunnel' }

const marks = { '': 'off', checking: 'coming', ok: 'ok', doubtful: 'doubtful', bad: 'broken' } as const
const markOf = ({ state }: { state: string }) => marks[state as keyof typeof marks]

// MachineWindow is about the machine of a node: how it is reached over SSH, what it is
// to do, and how far that is.
export function MachineWindow({ machine, cancel }: { machine: MachineView; cancel: () => void }) {
  const { act } = useHands()
  const { node, stage, says, bare } = machine
  const setUp = (
    <button className="button main" disabled={!machine.canSetUp} onClick={() => act({ do: 'set-up', on: node })}>
      {stage === 'stopped' ? 'Go on' : 'Set up'}
    </button>
  )
  const looked = stage === 'found' || (!bare && !['connecting', 'setting-up', 'stopped'].includes(stage))
  return (
    <>
      <Address machine={machine} />
      {stage === 'connecting' && (
        <Section>
          <div className="row">
            <span>Connecting</span>
            <Mark of="coming" />
          </div>
        </Section>
      )}
      {stage === 'no-key' && (
        <Section>
          <Trouble says={says} />
          <Copy text={`ssh-copy-id ${machine.ssh}`} />
        </Section>
      )}
      {stage === 'new-key' && (
        <Section title="A new machine. Its key">
          <div className="mono whole">{says}</div>
        </Section>
      )}
      {stage === 'refused' && (
        <Section>
          <Trouble says={says} />
        </Section>
      )}
      {(stage === 'setting-up' || stage === 'stopped') && <Steps machine={machine} />}
      {looked && <Switches machine={machine} />}
      {looked && machine.asks && <Entrance machine={machine} />}
      {looked && <Notes machine={machine} />}
      {stage !== 'setting-up' && (
        <footer>
          {bare ? (
            <button className="button" onClick={cancel}>
              Cancel
            </button>
          ) : (
            <button className="button remove" onClick={cancel}>
              Remove
            </button>
          )}
          {stage === 'new-key' ? (
            <button className="button main" onClick={() => act({ do: 'accept-key', on: node, to: says })}>
              Accept
            </button>
          ) : (
            (stage === 'found' || stage === 'stopped' || (!bare && stage === '')) && setUp
          )}
        </footer>
      )}
    </>
  )
}

const Trouble = ({ says }: { says: string }) => (
  <div className="row">
    <span className="trouble">{says}</span>
    <Mark of="broken" />
  </div>
)

function Address({ machine: { node, ssh, stage, system, bare } }: { machine: MachineView }) {
  const { act } = useHands()
  const [text, setText] = useState(ssh)
  const [known, setKnown] = useState<string[]>([])
  useEffect(() => void getAddresses().then((all) => setKnown(all ?? [])), [])
  const busy = stage === 'connecting' || stage === 'setting-up'
  const connect = () => void act({ do: 'connect', on: node, to: text.trim() })
  const again = text.trim() !== ssh || ['', 'refused', 'no-key'].includes(stage)
  return (
    <Section title={bare ? 'Address' : 'SSH'}>
      <form
        className="copy"
        onSubmit={(event) => {
          event.preventDefault()
          connect()
        }}
      >
        <input
          className="field mono wide"
          list={`known-${node}`}
          value={text}
          placeholder="root@"
          aria-label="SSH address"
          spellCheck={false}
          autoFocus={!ssh}
          readOnly={busy}
          onChange={(event) => setText(event.target.value)}
        />
        <datalist id={`known-${node}`}>
          {known.map((address) => (
            <option key={address} value={address} />
          ))}
        </datalist>
        {!busy && again && <button className="button main">{stage && text.trim() === ssh ? 'Again' : 'Connect'}</button>}
      </form>
      {system && (
        <div className="row">
          <span>System</span>
          <span className="mono">{system}</span>
          <Mark of="ok" />
        </div>
      )}
    </Section>
  )
}

const Switches = ({ machine: { node, switches: all } }: { machine: MachineView }) => {
  const { act } = useHands()
  return (
    <Section>
      {all.map(({ name, on, cant }) => (
        <div key={name} className={cx('row', cant && 'cant')} title={cant}>
          <span>{switches[name]}</span>
          <Switch label={switches[name]!} on={on} disabled={cant !== ''} press={() => act({ do: 'switch', on: node, to: name })} />
        </div>
      ))}
    </Section>
  )
}

// Entrance is what a node with ingress needs: where it is reached, and what it looks
// like to those it doesn't let in.
function Entrance({ machine: { node, address, port, site, portCheck, siteCheck } }: { machine: MachineView }) {
  const given = (label: string, value: string, of: string, check: CheckView | undefined, more: { className?: string; placeholder?: string } = {}) => (
    <>
      <div className="row">
        <span>{label}</span>
        <Field
          {...more}
          className={cx('mono', more.className, check?.state === 'bad' && 'broken')}
          aria-label={label}
          value={value}
          save={(to) => ({ do: of, on: node, to })}
        />
        {check && <Mark of={markOf(check)} />}
      </div>
      {check?.says && <div className={cx('row mono below', check.state !== 'ok' && 'trouble')}>{check.says}</div>}
    </>
  )
  return (
    <Section>
      {given('Address', address, 'machine-address', undefined)}
      {given('Port', port, 'machine-port', portCheck, { className: 'port' })}
      {given('Looks like', site, 'machine-site', siteCheck, { placeholder: 'www.' })}
    </Section>
  )
}

function Notes({ machine: { bare, drops, allows } }: { machine: MachineView }) {
  if (!bare && !drops && !allows.length) return null
  return (
    <Section>
      {bare && <p>Set up keeps the logs of all its programs in memory only.</p>}
      {drops && <p className="trouble">Its firewall drops forwarded traffic: relay and egress need a rule there.</p>}
      {allows.length > 0 && <p>It allows {allows.join(', ')} until it is reached after the next map.</p>}
    </Section>
  )
}

function Steps({ machine: { steps, says } }: { machine: MachineView }) {
  const done = steps.filter((step) => step.state === 'ok').length
  return (
    <>
      <div className="meter" role="progressbar" aria-valuenow={done} aria-valuemax={steps.length} aria-label="Set up">
        {Array.from({ length: steps.length && Math.round((done * METER) / steps.length) }, (_, i) => (
          <i key={i} />
        ))}
      </div>
      {says && (
        <Section>
          <Trouble says={says} />
        </Section>
      )}
      {steps.length > 0 && (
        <Section>
          {steps.map((step) => (
            <div key={step.name}>
              <div className="row">
                <span className={cx(step.state === 'bad' && 'trouble')}>{step.name}</span>
                <Mark of={markOf(step)} />
              </div>
              {step.says && <div className="mono trouble below">{step.says}</div>}
            </div>
          ))}
        </Section>
      )}
    </>
  )
}

const METER = 23 // blocks in a full one
