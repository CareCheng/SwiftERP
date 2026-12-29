import React, { useEffect, useId, useLayoutEffect, useRef, useState } from 'react'
import { AlertCircle, ArrowLeft, ChevronDown, ChevronLeft, ChevronRight, FileSearch, LoaderCircle, Search, X } from 'lucide-react'
import { api, listPath } from './api'

export function useResource(url, refresh, onError) {
  const [state, setState] = useState({ url, data: null, error: null, loading: true })
  const handleError = useRef(onError)
  handleError.current = onError
  useEffect(() => {
    let active = true
    setState(previous => ({ url, data: previous.url === url ? previous.data : null, error: null, loading: true }))
    api(url).then(data => { if (active) setState({ url, data, error: null, loading: false }) }).catch(error => {
      if (active) { setState({ url, data: null, error, loading: false }); handleError.current?.(error) }
    })
    return () => { active = false }
  }, [url, refresh])
  return state.url === url ? state : { data: null, error: null, loading: true }
}

export function Button({ tone = 'secondary', icon: Icon, children, className = '', ...props }) {
  return <button className={`button ${tone} ${className}`} type="button" {...props}>
    {Icon && <Icon size={17} aria-hidden="true" />}{children}
  </button>
}

export function Field({ label, value, change, type = 'text', ...props }) {
  return <label className="field"><span>{label}</span><input {...props} type={type} value={value} onChange={event => change(event.target.value)} /></label>
}

export function Toggle({ label, checked, change, disabled }) {
  return <label className="switch-line">
    <input type="checkbox" role="switch" checked={checked} disabled={disabled}
      onChange={event => change(event.target.checked)} />
    <span>{label}</span><span className="switch" aria-hidden="true" />
  </label>
}

export function Notice({ error }) {
  if (!error) return null
  return <div className="notice" role="alert"><AlertCircle size={18} /><div>{error.message || String(error)}
    {error.requestId && <small>请求编号 {error.requestId}</small>}</div></div>
}

export function Loading() {
  return <div className="empty" role="status"><LoaderCircle size={25} className="spin" /><p>正在加载</p></div>
}

export function Empty({ message = '暂无记录', description }) {
  return <div className="empty"><span className="empty-icon"><FileSearch size={23} /></span><strong>{message}</strong>
    {description && <p>{description}</p>}</div>
}

export function SearchBox({ value, onChange, label = '搜索', placeholder }) {
  return <label className="search"><Search size={17} aria-hidden="true" />
    <input aria-label={label} placeholder={placeholder || label} value={value} onChange={event => onChange(event.target.value)} />
  </label>
}

export function Picker({ label, selected, choose, chooseGroup, options, resource, scope, itemKind, placeholder = '请选择', disabled, floating }) {
  const [open, setOpen] = useState(false)
  const [search, setSearch] = useState('')
  const [page, setPage] = useState({ items: [] })
  const [cursor, setCursor] = useState('')
  const [error, setError] = useState(null)
  const [loading, setLoading] = useState(false)
  const root = useRef(null)
  const trigger = useRef(null)
  const popover = useRef(null)
  const listID = useId()
  useEffect(() => {
    if (!resource || !open) return
    let active = true
    const timer = setTimeout(() => {
      setLoading(true)
      setError(null)
      api(listPath(resource, { query: search, cursor, warehouse: scope, itemKind, limit: 20 })).then(result => {
        if (active) setPage(result)
      }).catch(error => { if (active) setError(error) }).finally(() => { if (active) setLoading(false) })
    }, 120)
    return () => { active = false; clearTimeout(timer) }
  }, [resource, open, search, cursor, scope, itemKind])
  useEffect(() => {
    if (!open) return
    const first = popover.current.querySelector(floating ? '[aria-pressed="true"]' : 'input, button') ||
      popover.current.querySelector('button')
    first?.focus({ preventScroll: true })
    const dismiss = event => { if (!root.current?.contains(event.target)) setOpen(false) }
    document.addEventListener('pointerdown', dismiss)
    return () => document.removeEventListener('pointerdown', dismiss)
  }, [open, floating])
  const items = options || page.items.map(item => ({
    value: item.id, label: item.name, item,
    detail: (resource === '/products' ? [item.specification, item.barcode || item.productBarcode, item.unit] :
      resource === '/inventory' ? [item.specification, item.batchNumber, item.receiptNumber, item.serial, `可用 ${item.quantity} ${item.unit}`] :
      resource === '/warehouses' ? [item.address] : resource === '/suppliers' ? [item.contact, item.phone] : []).filter(Boolean).join('　'),
  }))
  const groups = new Map()
  if (chooseGroup) for (const { item } of items) {
    if (!item.serial) continue
    const key = item.warehouseId + item.batchId
    const group = groups.get(key) || []
    group.push(item)
    groups.set(key, group)
  }
  return <div className={`field picker${floating ? ' picker-floating' : ''}`} ref={root} onBlur={event => {
    if (floating && !event.currentTarget.contains(event.relatedTarget)) setOpen(false)
  }} onKeyDown={event => {
    if (open && event.key === 'Escape') {
      event.preventDefault()
      event.stopPropagation()
      setOpen(false)
      trigger.current.focus()
    }
    if (floating && ['ArrowDown', 'ArrowUp', 'Home', 'End'].includes(event.key)) {
      if (!open && ['Home', 'End'].includes(event.key)) return
      event.preventDefault()
      if (!open) {
        setOpen(true)
        return
      }
      const rows = Array.from(popover.current.querySelectorAll('.picker-items button'))
      const index = rows.indexOf(document.activeElement)
      const next = event.key === 'Home' ? 0 : event.key === 'End' ? rows.length - 1
        : (Math.max(index, 0) + (event.key === 'ArrowDown' ? 1 : rows.length - 1)) % rows.length
      rows[next]?.focus()
    }
  }}>
    {label && <span>{label}</span>}
    <button type="button" ref={trigger} className="picker-trigger" aria-expanded={open} aria-controls={open ? listID : undefined} disabled={disabled}
      aria-label={`${label || placeholder}${selected ? `，${selected.label}` : ''}`}
      onClick={() => { if (!open) { setCursor(''); setSearch(''); setPage({ items: [] }); setError(null) }; setOpen(!open) }}>
      <span className="picker-option">{selected?.detail ? <><strong>{selected.label}</strong><small>{selected.detail}</small></> :
        selected?.label || placeholder}</span><ChevronDown size={16} aria-hidden="true" />
    </button>
    {open && <div className="picker-popover" ref={popover} id={listID} role="group" aria-label={label || placeholder}>
      {resource && <SearchBox value={search} onChange={text => { setSearch(text); setCursor('') }} label={resource === '/products' ? '搜索名称、SKU 或条码' : resource === '/suppliers' ? '搜索名称、联系人或电话' : resource === '/inventory' ? '搜索商品、供应商、SN 或批次' : '搜索仓库名称或地址'} />}
      <Notice error={error} />
      {loading ? <span className="picker-note">正在加载…</span> : <div className="picker-items">
        {!items.length && <span className="picker-note">暂无选项</span>}
        {[...groups].filter(([, group]) => group.length > 1).map(([key, group]) =>
          <button type="button" key={key} onClick={() => { chooseGroup(group); setOpen(false); trigger.current?.focus() }}>
            添加本页 {group[0].name} · {group[0].batchNumber} · {group.length} 件
          </button>)}
        {items.map(item => <button type="button" key={item.value} aria-pressed={selected?.value === item.value}
          onClick={() => { choose(item); setOpen(false); trigger.current?.focus() }}><span className="picker-option"><strong>{item.label}</strong>{item.detail && <small>{item.detail}</small>}</span></button>)}
      </div>}
      {resource && (cursor || page.nextCursor) && <div className="picker-pages">
        {cursor && <Button onClick={() => setCursor('')} icon={ChevronLeft}>首页</Button>}
        {page.nextCursor && <Button onClick={() => setCursor(page.nextCursor)} icon={ChevronRight}>下一页</Button>}
      </div>}
    </div>}
  </div>
}

export function Dialog({ title, close, back, locked, width = 500, children }) {
  const dialog = useRef(null)
  const heading = useRef(null)
  const titleID = useId()
  useLayoutEffect(() => {
    const element = dialog.current
    const before = document.activeElement
    element.showModal()
    return () => {
      element.close()
      if (before?.isConnected) before.focus({ preventScroll: true })
    }
  }, [])
  useLayoutEffect(() => heading.current.focus({ preventScroll: true }), [title])
  function dismiss() {
    const element = dialog.current
    if (locked || element.dataset.closing) return
    if (window.matchMedia('(prefers-reduced-motion: reduce)').matches) {
      close()
      return
    }
    element.dataset.closing = 'true'
    const { opacity, transform } = getComputedStyle(element)
    const animation = element.animate(
      [{ opacity, transform }, { opacity: 0, transform: 'translateY(12px) scale(.985)' }],
      { duration: 170, easing: 'cubic-bezier(.45, 0, .6, .36)', fill: 'forwards' },
    )
    animation.finished.then(() => { if (dialog.current === element) close() }, () => {})
  }
  return <dialog className="dialog" style={{ "--dialog-width": `${width}px` }} ref={dialog} aria-labelledby={titleID}
    onCancel={event => event.preventDefault()}
    onKeyDownCapture={event => { if (event.currentTarget.dataset.closing) event.preventDefault() }}>
    <header>
      {back && <Button tone="icon" icon={ChevronLeft} aria-label={back.label} onClick={back.action} disabled={locked} />}
      <h2 id={titleID} ref={heading} tabIndex={-1}>{title}</h2>
      <Button tone="icon" icon={X} aria-label="关闭" onClick={dismiss} disabled={locked} />
    </header>
    {children}
  </dialog>
}

export const typeNames = { receipt: '入库', shipment: '出库', reversal: '冲销' }
export const itemKindNames = { goods: '普通商品', material: '原材料', finished: '成品' }
export function documentName(row) {
  return (row?.productionOutputSkuId || row?.purpose === 'production_issue') ? '生产领料' : (row?.productionIssueId || row?.purpose === 'production_output') ? '完工入库' : typeNames[row?.type]
}
export const roleNames = { admin: '系统管理员', operator: '仓库作业员', viewer: '只读成员' }

export function Status({ type, children }) {
  return <span className={`status ${type || ''}`}><i />{children || typeNames[type] || type}</span>
}

export function formatTime(timestamp, timezone) {
  if (!timestamp) return '—'
  return new Intl.DateTimeFormat('zh-CN', { timeZone: timezone, month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', hour12: false }).format(new Date(timestamp))
}

export function WarehousePage({ title, close, locked, children }) {
  const heading = useRef(null)
  useLayoutEffect(() => {
    heading.current?.focus({ preventScroll: true })
    heading.current?.scrollIntoView({ block: 'start' })
  }, [])
  return <section className="warehouse-page" aria-label={title}>
    <header className="warehouse-page-heading">
      <Button icon={ArrowLeft} disabled={locked} onClick={close}>返回</Button>
      <h1 ref={heading} tabIndex={-1}>{title}</h1>
    </header>
    {children}
  </section>
}
