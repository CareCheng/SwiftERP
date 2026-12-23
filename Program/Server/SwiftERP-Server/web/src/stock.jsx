import React, { useEffect, useRef, useState } from 'react'
import { ChevronDown, Plus, Trash2 } from 'lucide-react'
import { api, newRequestKey } from './api'
import { Button, Dialog, Field, Notice, Picker, Toggle, typeNames } from './ui'

const fieldTypes = { text: '文本', switch: '开关', select: '下拉', date: '日期' }

export function fieldValue(field) {
  if (field.type === 'switch' && field.value) return field.value === 'true' ? '开启' : '关闭'
  return field.value || '—'
}

export function SelectField({ label, value, change, choices, disabled }) {
  return <label className="field"><span>{label}</span>
    <select aria-label={label} value={value} onChange={event => change(event.target.value)} disabled={disabled}>
      {Object.entries(choices).map(([key, text]) => <option key={key} value={key}>{text}</option>)}
    </select>
  </label>
}

export function CustomFields({ fields, change, title = '自定义字段', locked = 0, disabled }) {
  const edit = (index, patch) => change(fields.map((field, i) => i === index ? { ...field, ...patch } : field))
  const types = fieldTypes
  return <fieldset className="custom-fields" disabled={disabled}><legend>{title}</legend>
    {fields.map((field, index) => <div className="custom-row" key={index}>
      <div className="custom-label">
        {index < locked ? <strong>{field.name}</strong> : <>
          <Field label="字段名称" value={field.name} change={name => edit(index, { name })} />
          <SelectField label="类型" value={field.type} choices={types} change={type => edit(index, { type, value: '', options: [] })} />
          <Button tone="icon" icon={Trash2} aria-label="移除字段" onClick={() => change(fields.filter((_, i) => index !== i))} />
        </>}
      </div>
      {field.type === 'select' && index >= locked && <Field label="选项（逗号分隔）" value={(field.options || []).join(',')}
        change={options => edit(index, { options: options.split(','), value: '' })} />}
      {field.type === 'select' ?
        <SelectField label={index < locked ? field.name : '内容'} value={field.value} change={value => edit(index, { value })}
          choices={{ '': '留空', ...Object.fromEntries((field.options || []).map(option => option.trim()).filter(Boolean).map(option => [option, option])) }} /> :
        field.type === 'switch' ? <div className="scope-row">
          <Toggle label={index < locked ? field.name : '开启'} checked={field.value === 'true'} change={enabled => edit(index, { value: String(enabled) })} />
          {field.value ? <Button onClick={() => edit(index, { value: '' })}>留空</Button> : <Button onClick={() => edit(index, { value: 'false' })}>设为关闭</Button>}
        </div> :
        <Field label={index < locked ? field.name : '内容'} type={field.type === 'date' ? 'date' : 'text'}
          value={field.value} change={value => edit(index, { value })} placeholder="可留空" />}
    </div>)}
    <Button icon={Plus} disabled={fields.length >= 16} onClick={() => change([...fields, { name: '', type: 'text', value: '' }])}>添加字段</Button>
  </fieldset>
}

export function useServerClock(onError) {
  const [offset, setOffset] = useState(null)
  const [tick, setTick] = useState(Date.now)
  const report = useRef(onError)
  report.current = onError
  useEffect(() => {
    let live = true
    async function sync() {
      try {
        const clock = await api('/clock')
        if (live) { setOffset(Date.parse(clock.serverTime) - Date.now()); setTick(Date.now()) }
      } catch (error) {
        if (live && error.status === 401) report.current(error)
      }
    }
    sync()
    const timer = setInterval(() => setTick(Date.now()), 1000)
    const resync = setInterval(sync, 60_000)
    return () => { live = false; clearInterval(timer); clearInterval(resync) }
  }, [])
  return offset === null ? null : new Date(tick + offset)
}

export function zonedParts(date, timezone) {
  if (!date) return {}
  return Object.fromEntries(new Intl.DateTimeFormat('zh-CN', { timeZone: timezone, year: 'numeric', month: '2-digit',
    day: '2-digit', hour: '2-digit', minute: '2-digit', second: '2-digit', hourCycle: 'h23' })
    .formatToParts(date).map(({ type, value }) => [type, value]))
}

function fixed(value, scale) {
  const [whole, fraction = ''] = value.split('.')
  if (!/^\d{1,11}$/.test(whole) || !/^\d*$/.test(fraction) || fraction.length > scale || value.split('.').length > 2) return null
  return BigInt(whole + fraction.padEnd(scale, '0'))
}

function decimal(value, scale) {
  const digits = value.toString().padStart(scale + 1, '0')
  const tail = scale === 3 ? digits.slice(-scale).replace(/0+$/, '') : digits.slice(-scale)
  return digits.slice(0, -scale) + (tail ? '.' + tail : '')
}

function draftLine(item, receipt, full = false) {
  return { item, key: newRequestKey(), quantity: full ? item.quantity : '1',
    unitPrice: '', serial: '', customFields: receipt ? item.receiptFields : [] }
}

export function StockEditor({ kind, seed = [], warehouse, scope, today, close, saved, onError }) {
  const receipt = kind === 'receipt'
  const [supplierStep, setSupplierStep] = useState(receipt)
  const [supplier, setSupplier] = useState(null)
  const [chosen, setWarehouse] = useState(seed.length ? { value: seed[0].warehouseId, label: seed[0].warehouse } : warehouse)
  const [lines, setLines] = useState(() => seed.map(item => draftLine(item, false, true)))
  const [expanded, setExpanded] = useState(() => lines.length === 1 ? lines[0].key : null)
  const newLine = useRef(null)
  useEffect(() => {
    if (newLine.current?.dataset.line === expanded) newLine.current.scrollIntoView({ block: 'nearest' })
  }, [expanded])
  const [date, setDate] = useState(null)
  const [dueDate, setDueDate] = useState('')
  const [note, setNote] = useState('')
  const [review, setReview] = useState(false)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState(null)
  const pending = useRef(null)
  function add({ item }) {
    if (!receipt && chosen && item.warehouseId !== chosen.value) return setError('请选择同一仓库的批次')
    if (!receipt && lines.some(line => line.item.id === item.id)) return setError('该批次已在单据内')
    if (!receipt && !chosen) setWarehouse({ value: item.warehouseId, label: item.warehouse })
    setError(null)
    const line = draftLine(item, receipt)
    setLines([...lines, line])
    setExpanded(line.key)
  }
  function addGroup(group) {
    const fresh = group.filter(item => !lines.some(line => line.item.id === item.id))
    if (!fresh.length) return setError('这些批次已在单据内')
    if (lines.length + fresh.length > 50) return setError('单据最多 50 条明细，请缩小筛选范围')
    if (chosen && fresh[0].warehouseId !== chosen.value) return setError('请选择同一仓库的批次')
    if (!chosen) setWarehouse({ value: fresh[0].warehouseId, label: fresh[0].warehouse })
    setLines([...lines, ...fresh.map(item => draftLine(item, false, true))])
    setExpanded(null)
    setError(null)
  }
  const change = (key, patch) => setLines(lines.map(line => line.key === key ? { ...line, ...patch } : line))
  function canReview() {
    if (!(chosen?.value || scope) || !lines.length) return '请选择仓库并添加商品'
    const tagged = lines.filter(line => receipt && line.item.serialLabel)
    if (tagged.some(line => !line.serial.trim())) return '请填写各件商品的 SN 或按件码'
    if (new Set(tagged.map(line => line.serial.trim())).size !== tagged.length) return '按件码须唯一'
    if (lines.some(line => line.unitPrice && !/^\d+(\.\d{1,2})?$/.test(line.unitPrice))) return '请输入有效的单价（最多两位小数）'
    return lines.some(line => !/^\d+(\.\d{1,3})?$/.test(line.quantity) || Number(line.quantity) <= 0 ||
      (!receipt && Number(line.quantity) > Number(line.item.quantity))) ? '检查商品数量与批次可用量' : ''
  }
  async function submit(event) {
    event.preventDefault()
    setError(null)
    if (!review) {
      const problem = canReview()
      if (problem) setError(problem)
      else setReview(true)
      return
    }
    const body = { type: kind, warehouseId: chosen?.value || scope, supplierId: supplier?.value || '',
      businessDate: date ?? today, dueDate, note, lines: lines.map(({ item, quantity, unitPrice, serial, customFields }) =>
        ({ ...(receipt && item.serialLabel ? { serial: serial.trim() } : {}), [receipt ? 'skuId' : 'sourceLineId']: item.id, quantity, unitPrice, customFields })) }
    const fingerprint = JSON.stringify(body)
    if (pending.current?.fingerprint !== fingerprint) pending.current = { fingerprint, key: newRequestKey() }
    setBusy(true)
    try { saved(await api('/documents', { method: 'POST', body, key: pending.current.key })) }
    catch (failure) { setError(failure); onError(failure) }
    finally { setBusy(false) }
  }
  const summary = new Map()
  let known = 0n
  let missing = 0
  for (const line of lines) {
    const quantity = fixed(line.quantity, 3)
    const price = fixed(line.unitPrice, 2)
    const key = JSON.stringify([line.item.skuId || line.item.id, price?.toString() ?? ''])
    const row = summary.get(key) || { item: line.item, quantity: 0n, price, amount: 0n, references: [] }
    const amount = price === null || quantity === null ? null : (price * quantity + 500n) / 1000n
    if (amount === null) missing++
    else { known += amount; row.amount += amount }
    row.quantity += quantity ?? 0n
    const reference = receipt ? line.serial : [line.item.receiptNumber, line.item.serial].filter(Boolean).join(' / ')
    if (reference) row.references.push(reference)
    summary.set(key, row)
  }
  const products = new Set(lines.map(({ item }) => item.skuId || item.id)).size
  const totals = <div className="draft-stats" aria-live="polite">
    <span><strong>{products}</strong> 种商品</span><span><strong>{lines.length}</strong> 条明细</span>
    <span>已计价 <strong>¥{decimal(known, 2)}</strong></span>{missing > 0 && <span>{missing} 条待补价格</span>}
  </div>
  return <Dialog width={supplierStep ? 440 : review ? 780 : 860} title={review ? '核对单据' : `新建${typeNames[kind]}`} close={close} locked={busy}>
    <form noValidate onSubmit={submit}>
      <div className="dialog-body">
        <Notice error={error} />
        {supplierStep ? <>
          <Picker label="供应商" resource="/suppliers" selected={supplier} choose={value => { setSupplier(value); setSupplierStep(false) }} />
          <Button onClick={() => { setSupplier(null); setDueDate(''); setSupplierStep(false) }}>跳过供应商</Button>
        </> : review ? <>
          <p>{date ?? today} · {chosen?.label || '指定仓库'} {supplier && `· ${supplier.label}`}</p>
          {totals}
          <div className="table-scroll"><table className="compact-table"><thead><tr><th>商品 / SKU</th><th>数量</th><th>单价（CNY）</th><th>金额</th><th>批次 / 按件码</th></tr></thead>
            <tbody>{Array.from(summary, ([key, row]) => <tr key={key}><td>{row.item.name}<small>{row.item.code}</small></td>
              <td>{decimal(row.quantity, 3)} {row.item.unit}</td><td>{row.price === null ? '待补' : decimal(row.price, 2)}</td>
              <td>{row.price === null ? '—' : decimal(row.amount, 2)}</td><td>{row.references.join('、') || '—'}</td></tr>)}</tbody></table></div>
        </> : <>
          <div className="form-grid">
            {receipt && <div className="field"><span>供应商</span><Button onClick={() => setSupplierStep(true)}>{supplier?.label || '未指定 · 选择供应商'}</Button></div>}
            <Picker label="仓库" resource="/warehouses" scope={scope} selected={chosen} choose={value => {
              if (!receipt && chosen?.value !== value.value) setLines([])
              setWarehouse(value)
            }} placeholder={scope ? '指定仓库' : '选择仓库'} disabled={!receipt && lines.length > 0} />
            <Field type="date" label="业务日期" value={date ?? today} change={setDate} max={today} />
          </div>
          {lines.length > 0 && totals}
          {lines.map(({ item, key, quantity, unitPrice, serial, customFields }) => {
            const open = expanded === key
            const serialValue = receipt ? serial : item.serial
            return <section className="editor-line" key={key} data-line={key} ref={open ? newLine : null}>
              <div className="line-head">
                <button type="button" className="line-toggle" aria-expanded={open} aria-controls={key} onClick={() => setExpanded(open ? null : key)}>
                  <ChevronDown size={16} aria-hidden="true" />
                  <span><strong>{item.name}{item.specification && `（${item.specification}）`}</strong><small>{[receipt ? item.code : item.receiptNumber, item.serialLabel && (serialValue || `待填${item.serialLabel}`)].filter(Boolean).join(' · ')}</small></span>
                  <span className="line-summary">{quantity} {item.unit} <small>{unitPrice ? `¥${unitPrice} / ${item.unit}` : '待补价格'}</small></span>
                </button>
                <Button tone="icon" icon={Trash2} aria-label={`移除 ${item.name}`} onClick={() => setLines(lines.filter(line => line.key !== key))} />
              </div>
              {open && <div id={key} className="line-fields">
                <div className="form-grid">
                  {item.serialLabel ? receipt && <Field label={item.serialLabel} value={serial} change={serial => change(key, { serial })} required maxLength={120} />
                    : <Field label={`数量（${item.unit}）`} value={quantity} change={quantity => change(key, { quantity })} inputMode="decimal" />}
                  <Field label={receipt ? '入库单价（CNY）' : '出库单价（CNY）'} value={unitPrice} change={unitPrice => change(key, { unitPrice })}
                    inputMode="decimal" placeholder="可稍后补价" />
                </div>
                <CustomFields title={receipt ? '入库信息' : '附加信息'} fields={customFields} locked={item.receiptFields?.length || 0}
                  change={customFields => change(key, { customFields })} />
                <Button onClick={() => setExpanded(null)}>收起明细</Button>
              </div>}
            </section>
          })}
          <Picker label={receipt ? '添加商品' : '添加库存批次'} resource={receipt ? '/products' : '/inventory'} scope={receipt ? '' : chosen?.value || scope}
            disabled={lines.length >= 50} choose={add} chooseGroup={receipt ? undefined : addGroup} />
          <div className="form-grid">{supplier && <Field type="date" label="付款到期日（可选）" min={date ?? today} value={dueDate} change={setDueDate} />}
          <Field label="单据备注" value={note} change={setNote} maxLength={200} /></div>
        </>}
      </div>
      {!supplierStep && <footer className="dialog-actions">
        <Button disabled={busy} onClick={review ? () => { setReview(false); setError(null) } : close}>{review ? '返回编辑' : '取消'}</Button>
        <Button type="submit" tone="primary" disabled={busy}>{busy ? '正在提交…' : review ? '确认过账' : '核对单据'}</Button>
      </footer>}
    </form>
  </Dialog>
}
