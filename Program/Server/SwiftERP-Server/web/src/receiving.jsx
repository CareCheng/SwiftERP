import React, { useEffect, useId, useRef, useState } from 'react'
import { ImagePlus } from 'lucide-react'
import jsQR from 'jsqr'
import QRCode from 'qrcode'
import { api, listPath, newRequestKey } from './api'
import { Button, Dialog, Field, Notice, Picker, Toggle, useResource } from './ui'
import { SelectField } from './stock'

export const receivingMethods = { bank: '银行卡转账', wechat: '微信', alipay: '支付宝', unionpay: '云闪付' }
export const paymentMethods = { ...receivingMethods, cash: '现金', other: '其他' }

function PaymentCode({ payload }) {
  const canvas = useRef(null)
  const [error, setError] = useState(null)
  useEffect(() => {
    setError(null)
    QRCode.toCanvas(canvas.current, [{ data: new TextEncoder().encode(payload), mode: 'byte' }], {
      width: 236, margin: 4, errorCorrectionLevel: 'M',
    }).catch(() => setError('无法显示收款码，请重新导入'))
  }, [payload])
  return <><Notice error={error} /><canvas className="payment-code" ref={canvas} aria-label="供应商收款码" /></>
}

async function importCode(file) {
  if (file.size > 12 * 1024 * 1024) throw new Error('请选择不超过 12 MB 的图片')
  const image = await createImageBitmap(file).catch(() => { throw new Error('无法读取此图片，请选择其他图片') })
  try {
    const scale = Math.min(1, 2000 / Math.max(image.width, image.height))
    const canvas = document.createElement('canvas')
    canvas.width = Math.max(1, Math.round(image.width * scale))
    canvas.height = Math.max(1, Math.round(image.height * scale))
    const context = canvas.getContext('2d', { willReadFrequently: true })
    context.drawImage(image, 0, 0, canvas.width, canvas.height)
    const pixels = context.getImageData(0, 0, canvas.width, canvas.height)
    const result = jsQR(pixels.data, pixels.width, pixels.height)
    if (!result?.data || new TextEncoder().encode(result.data).length > 1024) {
      throw new Error('未识别到可用的收款二维码')
    }
    return result.data
  } finally {
    image.close()
  }
}

export function ReceivingFields({ accounts, change, importing, disabled }) {
  return <fieldset className="custom-fields" disabled={disabled}><legend>收款方式</legend>
    {accounts.map(account => <ReceivingRow key={account.key} account={account} importing={importing}
      update={patch => change(current => current.map(row =>
        row.key === account.key ? { ...row, ...patch } : patch.default ? { ...row, default: false } : row))}
      remove={() => change(current => current.filter(row => row.key !== account.key))} />)}
    <Button disabled={accounts.length >= 12} onClick={() => change(current => [...current, {
      key: newRequestKey(), method: 'bank', name: '', account: '', bank: '', qr: '', disabled: false, default: current.length === 0,
    }])}>添加收款方式</Button>
  </fieldset>
}

function ReceivingRow({ account, update, remove, importing }) {
  const imageInput = useRef(null)
  const imageHint = useId()
  const [error, setError] = useState(null)
  const [reading, setReading] = useState(false)
  const [preview, setPreview] = useState(false)
  async function readImage(file) {
    if (!file) return
    setReading(true)
    importing(1)
    setError(null)
    try {
      update({ qr: await importCode(file) })
      setPreview(true)
    } catch (error) { setError(error) }
    finally { setReading(false); importing(-1) }
  }
  return <div className="editor-line line-fields">
    <div className="form-grid">
      <SelectField label="渠道" value={account.method} choices={receivingMethods} disabled={reading}
        change={method => { update({ method, bank: '', qr: '', account: '' }); setPreview(false) }} />
      <Field label="收款人或户名" value={account.name} change={name => update({ name })} disabled={reading} required />
      <Field label={account.method === 'bank' ? '银行卡号' : '收款账号（可留空）'} value={account.account}
        change={value => update({ account: value })} required={account.method === 'bank'} />
      {account.method === 'bank' && <Field label="开户行" value={account.bank} change={bank => update({ bank })} />}
    </div>
    {account.method !== 'bank' && <div className="image-import">
      <div>
        <strong>官方收款码</strong>
        <p className="setting-hint" id={imageHint} role="status">
          {reading ? '正在识别图片…' : account.qr ? '已导入收款码' : '请选择不超过 12 MB 的图片'}
        </p>
      </div>
      <input ref={imageInput} type="file" aria-label="导入官方收款码" accept="image/*" hidden disabled={reading}
        onChange={event => { readImage(event.target.files?.[0]); event.target.value = '' }} />
      <div className="image-import-actions">
        <Button icon={ImagePlus} aria-describedby={imageHint} disabled={reading} onClick={() => imageInput.current.click()}>
          {account.qr ? '更换图片' : '选择图片'}
        </Button>
        {account.qr && <><Button aria-expanded={preview} disabled={reading} onClick={() => setPreview(!preview)}>{preview ? '收起二维码' : '查看二维码'}</Button>
          <Button disabled={reading} onClick={() => { update({ qr: '' }); setPreview(false); setError(null) }}>移除二维码</Button></>}
      </div>
    </div>}
    <Notice error={error} />
    {preview && account.qr && <PaymentCode payload={account.qr} />}
    <div className="scope-row">
      <Toggle label="启用收款方式" checked={!account.disabled} change={value => update({ disabled: !value, default: value && account.default })} />
      <Toggle label="默认收款方式" checked={account.default} disabled={account.disabled} change={value => update({ default: value })} />
      <Button disabled={reading} onClick={remove}>移除此方式</Button>
    </div>
  </div>
}

const cents = value => /^\d{1,11}(\.\d{1,2})?$/.test(value) ? Math.round(Number(value) * 100) : 0
const money = value => (value / 100).toFixed(2)

export function Settlement({ warehouse, seed, from, to, close, saved, onError }) {
  const [vendor, setVendor] = useState(seed)
  const [receipts, setReceipts] = useState([])
  const [ids, setIDs] = useState([])
  const [cursor, setCursor] = useState('')
  const [details, setDetails] = useState(null)
  const [choice, setChoice] = useState('')
  const [method, setMethod] = useState('bank')
  const [entered, setEntered] = useState(null)
  const [reference, setReference] = useState('')
  const [note, setNote] = useState('')
  const [ready, setReady] = useState(false)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState(null)
  const [message, setMessage] = useState('')
  const pending = useRef(null)
  const load = useRef(0)
  const report = useRef(onError)
  report.current = onError
  const account = details?.accounts[choice]
  const selected = receipts.filter(item => ids.includes(item.id))
    .sort((a, b) => a.businessDate.localeCompare(b.businessDate) || (a.postingSequence ?? 0) - (b.postingSequence ?? 0) || a.id.localeCompare(b.id))
  const total = selected.reduce((sum, row) => sum + cents(row.outstanding), 0)
  const amount = entered ?? money(total)
  let remaining = cents(amount)

  const vendorID = vendor?.value
  useEffect(() => {
    if (!vendorID) return
    const run = ++load.current
    setBusy(true)
    Promise.all([api('/suppliers/' + vendorID + '/receiving-accounts'),
      api(listPath('/documents', { warehouse, supplierId: vendorID, type: 'receipt', outstanding: 'true', from, to, limit: 50 }))])
      .then(([profile, page]) => {
        if (run !== load.current) return
        setDetails(profile)
        const preferred = profile.accounts.findIndex(row => row.default && !row.disabled)
        const first = preferred >= 0 ? preferred : profile.accounts.findIndex(row => !row.disabled)
        setChoice(first >= 0 ? String(first) : '')
        setReceipts(page.items)
        setCursor(page.nextCursor)
      }).catch(error => { if (run === load.current) { setError(error); report.current(error) } })
      .finally(() => { if (run === load.current) setBusy(false) })
    return () => { load.current++ }
  }, [vendorID, warehouse, from, to])

  async function next() {
    setBusy(true)
    setError(null)
    try {
      const page = await api(listPath('/documents', { warehouse, supplierId: vendorID, type: 'receipt', outstanding: 'true', from, to, limit: 50, cursor }))
      setReceipts(current => [...current, ...page.items.filter(row => !current.some(item => item.id === row.id))])
      setCursor(page.nextCursor)
    } catch (error) { setError(error); onError(error) }
    finally { setBusy(false) }
  }

  async function copy(value, copied) {
    try { await navigator.clipboard.writeText(value); setMessage(copied) }
    catch { setError(new Error('无法访问剪贴板，请手动复制')) }
  }

  async function register(event) {
    event.preventDefault()
    if (!ready || !selected.length || cents(amount) <= 0 || cents(amount) > total) return
    const body = { supplierId: vendorID, warehouseId: warehouse, documentIds: ids, amount, method: account?.method || method,
      reference, note, ...(account ? { accountIndex: Number(choice), supplierVersion: details.version } : {}) }
    const fingerprint = JSON.stringify(body)
    if (pending.current?.fingerprint !== fingerprint) pending.current = { fingerprint, key: newRequestKey() }
    setBusy(true)
    setError(null)
    try { saved(await api('/finance/settlements', { method: 'POST', body, key: pending.current.key })) }
    catch (error) { setError(error); onError(error) }
    finally { setBusy(false) }
  }

  return <Dialog title="供应商结算" width={690} close={close} locked={busy}>
    <form onSubmit={register}>
      <div className="dialog-body line-fields">
        <Notice error={error} />
        {message && <p role="status">{message}</p>}
        <Picker label="供应商" selected={vendor} resource="/suppliers" disabled={busy || ready} choose={value => {
          setVendor(value); setReceipts([]); setCursor(''); setIDs([]); setEntered(null); setDetails(null); setError(null)
        }} />
        {vendor && !ready && <>
          <div className="scope-row"><strong>待付款入库单</strong><Button disabled={busy || !receipts.length}
            onClick={() => { setIDs(receipts.slice(0, 50).map(row => row.id)); setEntered(null) }}>选择前 {Math.min(receipts.length, 50)} 张</Button></div>
          <div className="settlement-list">{receipts.map(row => <label className="payment-row" key={row.id}>
            <input type="checkbox" checked={ids.includes(row.id)} disabled={busy || (ids.length >= 50 && !ids.includes(row.id))}
              onChange={event => { setIDs(event.target.checked ? [...ids, row.id] : ids.filter(id => id !== row.id)); setEntered(null) }} />
            <span><strong>{row.number}</strong><small>{row.businessDate}　{row.warehouse}</small></span>
            <strong>¥{row.outstanding}</strong>
          </label>)}</div>
          {!busy && receipts.length === 0 && <p>所选范围没有待付款入库单。</p>}
          {cursor && <Button onClick={next} disabled={busy}>加载更多</Button>}
        </>}
        {!ready && selected.length > 0 && <Field label="本次付款金额（CNY）" value={amount} change={setEntered} />}
        {ready && <>
          <div className="scope-row"><strong>本次付款 ¥{amount}</strong><Button onClick={() => copy(amount, '金额已复制')}>复制金额</Button></div>
          <ul>{selected.map(row => {
            const allocation = Math.min(remaining, cents(row.outstanding))
            remaining -= allocation
            return allocation > 0 && <li key={row.id}>{row.number}　¥{money(allocation)}</li>
          })}</ul>
          <SelectField label="收款资料" value={choice} change={setChoice}
            choices={{ '': '手动选择付款方式', ...Object.fromEntries((details?.accounts || []).map((row, i) =>
              [String(i), `${receivingMethods[row.method]}　${row.name}${row.account ? '　' + row.account.slice(-4) : ''}`])
              .filter((_, i) => !details.accounts[i].disabled)) }} />
          {account ? <>
            <strong>{account.name}</strong>
            {account.bank && <span>{account.bank}</span>}
            {account.account && <div className="scope-row"><span>{account.account}</span><Button onClick={() => copy(account.account, '账号已复制')}>复制账号</Button></div>}
            {account.qr && <PaymentCode payload={account.qr} />}
          </> : <SelectField label="付款方式" value={method} change={setMethod} choices={paymentMethods} />}
          <Field label="付款流水号" value={reference} change={setReference} maxLength={120} disabled={busy} />
          <Field label="备注" value={note} change={setNote} disabled={busy} />
          <p>在付款 App 核对收款人和金额。确认已付款后再登记。</p>
        </>}
      </div>
      <footer className="dialog-actions">
        {ready ? <><Button disabled={busy} onClick={() => setReady(false)}>返回核对</Button>
          <Button type="submit" tone="primary" disabled={busy}>确认已付款并登记</Button></> :
          <Button tone="primary" disabled={busy || !details || cents(amount) <= 0 || cents(amount) > total} onClick={() => setReady(true)}>查看付款资料</Button>}
      </footer>
    </form>
  </Dialog>
}

export function Payments({ item, today, admin, refresh, changed, onError, lock }) {
  const [cursor, setCursor] = useState('')
  const [payment, setPayment] = useState(null)
  const [fields, setFields] = useState({ amount: '', method: 'bank', reference: '', businessDate: '', note: '' })
  const [busy, setBusy] = useState(false)
  const [problem, setProblem] = useState(null)
  const pending = useRef(null)
  const path = '/documents/' + item.id + '/payments'
  const { data, error } = useResource(listPath(path, { cursor, limit: 10 }), refresh, onError)
  const set = (name, value) => setFields(previous => ({ ...previous, [name]: value }))

  async function submit() {
    const target = payment === 'new' ? path : path + '/' + payment.id + '/reverse'
    const body = payment === 'new' ? fields : { note: fields.note }
    const fingerprint = JSON.stringify([target, body])
    if (pending.current?.fingerprint !== fingerprint) pending.current = { fingerprint, key: newRequestKey() }
    setBusy(true)
    lock(true)
    setProblem(null)
    try {
      await api(target, { method: 'POST', body, key: pending.current.key })
      pending.current = null
      setPayment(null)
      setCursor('')
      changed()
    } catch (error) {
      setProblem(error)
      onError(error)
    } finally {
      setBusy(false)
      lock(false)
    }
  }

  function start(value) {
    setFields({ amount: value === 'new' ? item.outstanding : '', method: 'bank', reference: '', businessDate: today, note: '' })
    setProblem(null)
    setPayment(value)
  }

  return <section className="payments">
    <h3>供应商结算</h3>
    <p>{!item.amount ? '补齐入库商品价格后可登记付款。' : item.reversedById ? '入库单已冲销' :
      `应付 ${item.amount} CNY　已付 ${item.paid} CNY　未付 ${item.outstanding} CNY`}</p>
    <Notice error={error} />
    {data?.items.map(row => <div className="payment-row" key={row.id}>
      <span>{row.businessDate} · {row.reversesId ? '付款冲销' : paymentMethods[row.method]} · {row.amount} CNY {row.settlementNumber} {row.receivingName} {row.receivingTail && `尾号 ${row.receivingTail}`} {row.reference} {row.note} {row.reversedById && '（已冲销）'}</span>
      {admin && !payment && !row.reversesId && !row.reversedById && <Button onClick={() => start(row)}>冲销付款</Button>}
    </div>)}
    {cursor && <Button onClick={() => setCursor('')}>最新付款</Button>}
    {data?.nextCursor && <Button onClick={() => setCursor(data.nextCursor)}>更早付款</Button>}
    {admin && !payment && Number(item.outstanding) > 0 && <Button onClick={() => start('new')}>登记付款</Button>}
    {payment && <div className="payment-entry">
      <Notice error={problem} />
      {payment === 'new' && <div className="form-grid">
        <Field label="付款金额（CNY）" inputMode="decimal" value={fields.amount} change={value => set('amount', value)} />
        <SelectField label="付款方式" value={fields.method} change={value => set('method', value)} choices={paymentMethods} />
        <Field label="付款参考号（可选）" value={fields.reference} change={value => set('reference', value)} />
        <Field label="付款日期" type="date" min={item.businessDate} max={today} value={fields.businessDate} change={value => set('businessDate', value)} />
      </div>}
      <Field label={payment === 'new' ? '付款备注' : '付款冲销原因'} value={fields.note} change={value => set('note', value)} />
      <div className="payment-row"><Button disabled={busy} onClick={() => setPayment(null)}>取消</Button>
        <Button disabled={busy} tone="primary" onClick={submit}>{payment === 'new' ? '确认付款' : '确认冲销付款'}</Button></div>
    </div>}
  </section>
}
