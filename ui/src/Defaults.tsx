import type { DefaultView } from './api.gen'
import { cx, useHands } from './desk'
import { switches } from './Machine'
import { Field, Section } from './parts'

const options: Record<string, string> = {
  kill_switch: 'Kill switch',
  split_tunnel: 'Split tunnel',
  allow_local_network: 'Local network',
  connect_on_boot: 'Connect on boot',
  'dns.upstream': 'DNS',
  apps: 'Apps on phones',
}

const timings: Record<string, string> = { wakeup_limit_seconds: 'wake-up, s', idle_check: 'idle check' }

const labelOf = (key: string) => {
  const [, transport, timing] = key.split('.')
  return switches[key] ?? options[key] ?? (timing ? `${transport} ${timings[timing]}` : 'Redial, ms')
}

const choices = (key: string) =>
  key === 'split_tunnel' ? ['space', 'domestic-direct', 'off'] : key in switches || (key in options && key !== 'dns.upstream' && key !== 'apps') ? ['on', 'off'] : undefined

// Defaults are the space's, or with a node those that it has. What it has from the space, or
// from thinkpol itself, is grey.
export function Defaults({ of, node = '' }: { of: DefaultView[]; node?: string }) {
  const section = (title: string, has: (key: string) => boolean) => {
    const all = of.filter(({ key }) => has(key))
    return (
      all.length > 0 && (
        <Section title={title}>
          {all.map((one) => (
            <Default key={one.key} of={one} node={node} />
          ))}
        </Section>
      )
    )
  }
  return (
    <div className="defaults">
      {section('New nodes', (key) => key in switches)}
      {section(node ? '' : 'Devices', (key) => key in options)}
      {section('Links', (key) => !(key in switches || key in options))}
    </div>
  )
}

function Default({ of: { key, value, own, changed, unlike }, node }: { of: DefaultView; node: string }) {
  const { act } = useHands()
  const label = labelOf(key)
  const set = (to: string) => ({ do: 'default', on: node, option: key, to })
  const inherited = value || (key in switches ? 'not set' : 'built in')
  const all = choices(key)
  return (
    <>
      <div className="row">
        <span>{label}</span>
        {own && (
          <button className="small" aria-label={`Drop ${label}`} onClick={() => act(set(''))}>
            ×
          </button>
        )}
        {all ? (
          <select className={cx('field', !own && 'inherited', changed && 'changed')} aria-label={label} value={own ? value : ''} onChange={(event) => act(set(event.target.value))}>
            <option value="" hidden>
              {inherited}
            </option>
            {all.map((choice) => (
              <option key={choice}>{choice}</option>
            ))}
          </select>
        ) : (
          <Field className={cx('mono', changed && 'changed')} aria-label={label} value={own ? value : ''} placeholder={inherited} save={set} />
        )}
      </div>
      {unlike.length > 0 && <div className="mono trouble below">{unlike.map((one) => one.replaceAll(' ', '\u00a0')).join(', ')}</div>}
    </>
  )
}
