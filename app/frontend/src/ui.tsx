import { useEffect, useId, useLayoutEffect, useRef, useState } from 'react'
import type { ReactNode, ButtonHTMLAttributes } from 'react'
import { Check, ChevronDown, LoaderCircle, X } from 'lucide-react'

// IconButton consistently exposes a tooltip and an accessible button name.
export function IconButton({
  label,
  children,
  className = '',
  ...props
}: ButtonHTMLAttributes<HTMLButtonElement> & { label: string }) {
  return (
    <button type="button" title={label} aria-label={label} className={'icon-button ' + className} {...props}>
      {children}
    </button>
  )
}
// Spinner respects the reduced motion stylesheet.
export function Spinner() {
  return <LoaderCircle className="spin" size={17} aria-label="处理中" />
}

// Modal uses the native top layer for focus isolation and Escape behavior,
// while keeping all layout, controls and colors under the same stylesheet.
export function Modal({
  title,
  children,
  close,
  footer,
  kind = '',
  busy = false,
  icon,
}: {
  title: string
  children: ReactNode
  close: () => void
  footer?: ReactNode
  kind?: string
  busy?: boolean
  icon?: ReactNode
}) {
  const dialog = useRef<HTMLDialogElement>(null)
  const id = useId()
  const reading = kind === 'guide-modal' || kind === 'model-modal'
  const startedOutside = useRef(false)
  useLayoutEffect(() => {
    const node = dialog.current!
    node.showModal()
    const focus = node.querySelector<HTMLElement>('[data-focus]')
    focus?.focus()
    return () => node.close()
  }, [])
  return (
    <dialog
      ref={dialog}
      aria-labelledby={id}
      className={'modal ' + kind}
      onCancel={(e) => {
        e.preventDefault()
        if (!busy) close()
      }}
      onPointerDown={(e) => {
        startedOutside.current = e.target === dialog.current
      }}
      onClick={(e) => {
        if (!busy && startedOutside.current && e.target === dialog.current) close()
      }}
    >
      <div className="modal-frame">
        <header className="modal-top">
          <h2 id={id}>
            {icon}
            {title}
          </h2>
          <IconButton label="关闭" disabled={busy} onClick={close}>
            <X />
          </IconButton>
        </header>
        <div
          className="modal-body"
          tabIndex={reading ? 0 : undefined}
          data-focus={reading ? '' : undefined}
          role={reading ? 'region' : undefined}
          aria-label={reading ? title + '正文' : undefined}
        >
          {children}
        </div>
        {footer && <footer className="modal-actions">{footer}</footer>}
      </div>
    </dialog>
  )
}

// Segments are compact single-select buttons with a shared visual language.
export function Segments<T extends string | number>({
  value,
  options,
  onChange,
  label,
}: {
  value: T
  options: readonly (readonly [T, ReactNode])[]
  onChange: (value: T) => void
  label: string
}) {
  return (
    <div className="segments" role="group" aria-label={label}>
      {options.map(([v, name]) => (
        <button type="button" aria-pressed={value === v} key={v} onClick={() => onChange(v)}>
          {name}
        </button>
      ))}
    </div>
  )
}

// Switch has a fixed accessible name independent of its on/off state.
export function Switch({
  value,
  onChange,
  label,
}: {
  value: boolean
  onChange: (value: boolean) => void
  label: string
}) {
  return (
    <button
      type="button"
      role="switch"
      aria-label={label}
      aria-checked={value}
      className="switch"
      onClick={() => onChange(!value)}
    >
      <span />
    </button>
  )
}

// Choice positions its list in the top layer to avoid clipping against
// scrollable settings panes, including on compact and high-DPI screens.
export function Choice<T extends number | string>({
  value,
  options,
  onChange,
  label,
}: {
  value: T
  options: readonly (readonly [T, string])[]
  onChange: (value: T) => void
  label: string
}) {
  const id = useId()
  const anchor = useRef<HTMLButtonElement>(null)
  const menu = useRef<HTMLDivElement>(null)
  const [open, setOpen] = useState(false)
  const [index, setIndex] = useState(0)
  const selected = options.findIndex(([v]) => v === value)
  useLayoutEffect(() => {
    const panel = menu.current!,
      button = anchor.current!
    if (!open) {
      if (panel.matches(':popover-open')) panel.hidePopover()
      return
    }
    panel.showPopover()
    // Scrolling a keyboard target into view can dispatch its scroll event
    // after the click. Keep the popup attached until its anchor leaves view.
    const place = () => {
      const r = button.getBoundingClientRect()
      const bounds = button.closest('.settings-pane')?.getBoundingClientRect()
      if (bounds && (r.bottom <= bounds.top || r.top >= bounds.bottom)) {
        setOpen(false)
        return
      }
      panel.style.minWidth = r.width + 'px'
      panel.style.left = Math.max(8, Math.min(r.left, innerWidth - panel.offsetWidth - 10)) + 'px'
      panel.style.top =
        (innerHeight - r.bottom > panel.offsetHeight + 10
          ? r.bottom + 5
          : Math.max(8, r.top - panel.offsetHeight - 5)) + 'px'
    }
    place()
    const closeOutside = (event: Event) => {
      const node = event.target as Node
      if (!panel.contains(node) && !button.contains(node)) setOpen(false)
    }
    const hide = () => setOpen(false)
    document.addEventListener('pointerdown', closeOutside, true)
    document.addEventListener('focusin', closeOutside, true)
    window.addEventListener('resize', hide)
    document.addEventListener('scroll', place, true)
    return () => {
      document.removeEventListener('pointerdown', closeOutside, true)
      document.removeEventListener('focusin', closeOutside, true)
      window.removeEventListener('resize', hide)
      document.removeEventListener('scroll', place, true)
      if (panel.matches(':popover-open')) panel.hidePopover()
    }
  }, [open])
  useEffect(() => {
    const panel = menu.current
    const option = panel?.children[index] as HTMLElement | undefined
    if (!panel || !open || !option) return
    if (option.offsetTop < panel.scrollTop) panel.scrollTop = option.offsetTop
    if (option.offsetTop + option.offsetHeight > panel.scrollTop + panel.clientHeight)
      panel.scrollTop = option.offsetTop + option.offsetHeight - panel.clientHeight
  }, [index, open])
  // commit keeps focus on the combobox when selecting with either device.
  function commit(i: number) {
    onChange(options[i][0])
    setOpen(false)
    anchor.current?.focus()
  }
  return (
    <>
      <button
        className="choice"
        type="button"
        role="combobox"
        aria-label={label}
        aria-controls={id}
        aria-expanded={open}
        aria-activedescendant={open ? id + index : undefined}
        ref={anchor}
        onClick={() => {
          setIndex(Math.max(0, selected))
          setOpen(!open)
        }}
        onKeyDown={(e) => {
          if (e.key === 'Escape' && open) {
            e.preventDefault()
            e.stopPropagation()
            setOpen(false)
          }
          if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
            e.preventDefault()
            setIndex(
              open
                ? (index + (e.key === 'ArrowDown' ? 1 : -1) + options.length) % options.length
                : Math.max(0, selected),
            )
            setOpen(true)
          }
          if (open && (e.key === 'Enter' || e.key === ' ')) {
            e.preventDefault()
            commit(index)
          }
        }}
      >
        {options[selected]?.[1]}
        <ChevronDown size={15} />
      </button>
      <div id={id} ref={menu} className="choice-list" role="listbox" aria-label={label} popover="manual">
        {options.map(([v, title], i) => (
          <button
            type="button"
            key={v}
            id={id + i}
            role="option"
            tabIndex={-1}
            aria-selected={v === value}
            className={index === i ? 'highlight' : ''}
            onPointerMove={() => setIndex(i)}
            onPointerDown={(e) => e.preventDefault()}
            onClick={() => commit(i)}
          >
            {title}
            {v === value && <Check size={15} />}
          </button>
        ))}
      </div>
    </>
  )
}

// Feedback keeps failures visible until the user retries or closes the dialog.
export function Feedback({ text }: { text: string }) {
  return text ? (
    <div role="alert" className="feedback">
      {text}
    </div>
  ) : null
}
