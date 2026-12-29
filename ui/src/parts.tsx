import { type InputHTMLAttributes, type ReactNode, useEffect, useState } from 'react'
import { cx, useHands } from './desk'
import type { Action } from './api'

const paths = {
  laptop: 'M5 6h14v9H5zM3 18h18',
  phone: 'M8 3h8v18H8zM11 18h2',
  pc: 'M4 4h16v11H4zM12 15v4M8 19h8',
  box: 'M5 6h14v12H5zM8 15h3',
  server: 'M4 5h16v6H4zM4 13h16v6H4zM7 8h3M7 16h3',
  undo: 'M8 5 4 9l4 4M4 9h10a5 5 0 0 1 0 10h-4',
  redo: 'm16 5 4 4-4 4M20 9H10a5 5 0 0 0 0 10h4',
  link: 'M2.6 12a2.4 2.4 0 1 0 4.8 0 2.4 2.4 0 1 0-4.8 0M16.6 12a2.4 2.4 0 1 0 4.8 0 2.4 2.4 0 1 0-4.8 0M7.4 12h9.2',
  // the apps' eye: its lids, and rings that fill the pupil
  eye: 'M2.5 12C5.5 7 8.5 5 12 5s6.5 2 9.5 7c-3 5-6 7-9.5 7s-6.5-2-9.5-7zM11.2 12a.8.8 0 1 0 1.6 0 .8.8 0 1 0-1.6 0M9.8 12a2.2 2.2 0 1 0 4.4 0 2.2 2.2 0 1 0-4.4 0',
  key: 'M4 12a4 4 0 1 0 8 0 4 4 0 1 0-8 0M12 12h9M18 12v4',
  globe: 'M4 12a8 8 0 1 0 16 0 8 8 0 1 0-16 0M4 12h16M12 4c5 5 5 11 0 16M12 4c-5 5-5 11 0 16',
}

export const Icon = ({ name }: { name: string }) => (
  <svg className="icon" viewBox="0 0 24 24" aria-hidden>
    <path d={paths[name as keyof typeof paths]} />
  </svg>
)

const marks = {
  ok: 'm4.8 8.2 2.2 2.2 4.2-4.6',
  coming: 'M8 1.6A6.4 6.4 0 0 1 14.4 8',
  broken: 'M8 4v5M8 11v1.4',
  doubtful: 'M8 4v5M8 11v1.4',
  off: '',
}

export const Mark = ({ of }: { of: keyof typeof marks }) => (
  <svg className={`mark ${of}`} viewBox="0 0 16 16" aria-hidden>
    <circle cx="8" cy="8" r="6.7" />
    <path d={marks[of]} />
  </svg>
)

export const Section = ({ title, children }: { title?: string; children: ReactNode }) => (
  <div className="section">
    {title && <h4>{title}</h4>}
    <div className="group">{children}</div>
  </div>
)

type SwitchProps = { label: string; on: boolean; changed?: boolean; disabled?: boolean; press: () => void }

export const Switch = ({ label, on, changed, disabled, press }: SwitchProps) => (
  <button className={cx('switch', changed && 'changed')} role="switch" aria-label={label} aria-checked={on} disabled={disabled} onClick={press} />
)

export function Copy({ text }: { text: string }) {
  const [copied, setCopied] = useState(false)
  return (
    <div className="copy">
      <output className="field mono">{text}</output>
      <button className="button" onClick={() => navigator.clipboard.writeText(text).then(() => setCopied(true))}>
        {copied ? 'Copied' : 'Copy'}
      </button>
    </div>
  )
}

const HOUR = 3_600_000

// Age counts on by itself; nothing around it is rendered for that.
export function Age({ since }: { since: number }) {
  const [now, setNow] = useState(Date.now)
  useEffect(() => {
    const timer = setInterval(() => setNow(Date.now()), 1000)
    return () => clearInterval(timer)
  }, [])
  const seconds = Math.max(0, Math.round((now - since) / 1000))
  const minutes = Math.floor(seconds / 60)
  return <>{seconds < 60 ? `${seconds} s` : minutes < 120 ? `${minutes} min` : minutes < 2880 ? `${Math.floor(minutes / 60)} h` : `${Math.floor(minutes / 1440)} d`}</>
}

export function when(at: number) {
  const ago = Date.now() - at
  if (ago < 60_000) return 'now'
  const date = new Date(at)
  const time = date.toLocaleTimeString('en-GB', { hour: '2-digit', minute: '2-digit' })
  const days = Math.round((new Date().setHours(0, 0, 0, 0) - new Date(at).setHours(0, 0, 0, 0)) / (24 * HOUR))
  if (days < 2) return `${days ? 'yesterday' : 'today'} ${time}`
  return `${date.toLocaleDateString('en-GB', { day: 'numeric', month: 'short' })} ${time}`
}

export const left = (until: number) => {
  const hours = Math.max(0, Math.floor((until - Date.now()) / HOUR))
  return `${Math.floor(hours / 24)} d ${hours % 24} h left`
}

// KeyField takes the recovery key off paper or out of its file. What has it holds it in the
// page's memory only, no longer than it needs it.
export const KeyField = ({ value, type }: { value: string; type: (key: string) => void }) => (
  <div className="row">
    <span>Recovery key</span>
    <input className="field mono" aria-label="Recovery key" value={value} autoComplete="off" spellCheck={false} onChange={(event) => type(event.target.value)} />
    <FileButton label="Recovery key file" pick={(file) => void file.text().then(type)} />
  </div>
)

export const FileButton = ({ label, pick }: { label: string; pick: (file: File) => void }) => (
  <label className="button file">
    File…
    <input
      type="file"
      aria-label={label}
      onChange={({ target }) => {
        if (target.files?.[0]) pick(target.files[0])
        target.value = '' // the same file may be picked again
      }}
    />
  </label>
)

type FieldProps = Omit<InputHTMLAttributes<HTMLInputElement>, 'onChange'> & {
  value: string
  save: (value: string) => Action
  // done is called when nothing more will come: saved, unchanged or given up.
  done?: () => void
}

// Field saves on Enter and when it is left. Refused text stays, to be corrected.
export function Field({ value, save, done, className, ...rest }: FieldProps) {
  const { act } = useHands()
  const [refused, setRefused] = useState(false)
  const submit = async (input: HTMLInputElement) => {
    const text = input.value.trim()
    if (text !== value) {
      const saved = (await act(save(text))) !== false
      setRefused(!saved)
      if (!saved) return
      if (!value) input.value = ''
    }
    done?.()
  }
  return (
    <input
      key={value}
      defaultValue={value}
      className={cx('field', className)}
      aria-invalid={refused}
      spellCheck={false}
      onBlur={(event) => submit(event.currentTarget)}
      onKeyDown={(event) => {
        event.stopPropagation()
        const input = event.currentTarget
        if (event.key === 'Enter') input.blur()
        if (event.key === 'Escape') {
          input.value = value
          setRefused(false)
          input.blur()
        }
      }}
      {...rest}
    />
  )
}
