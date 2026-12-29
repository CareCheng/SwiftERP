import React, { useEffect, useRef, useState } from 'react'
import { ArrowRight, ChevronLeft, ChevronRight, Printer } from 'lucide-react'
import { api, listPath, printDocument } from './api'
import { Button, documentName, Empty, Field, Loading, Notice, Picker, SearchBox, Status, useResource } from './ui'
import { SelectField } from './stock'
import { paymentMethods } from './receiving'

const financePages = {
  report: '经营报表',
  statistics: '数据统计',
  settlements: '供应商结算',
  movements: '出入库明细',
  statement: '入库汇总制单',
}
const tabOrder = Object.keys(financePages)

export function FinanceTabs({ selected, change }) {
  const tabs = useRef(null)
  useEffect(() => {
    const rail = tabs.current
    const button = rail?.querySelector('[aria-selected="true"]')
    if (!button) return

    function align() {
      const item = button.getBoundingClientRect()
      const bounds = rail.getBoundingClientRect()
      if (item.left < bounds.left || item.right > bounds.right) {
        rail.scrollLeft += item.left < bounds.left ? item.left - bounds.left - 5 : item.right - bounds.right + 5
      }
    }
    const size = new ResizeObserver(align)
    size.observe(rail)
    size.observe(button)
    align()
    return () => size.disconnect()
  }, [selected])

  function move(event) {
    const position = tabOrder.indexOf(selected)
    const nextIndex = {
      ArrowLeft: (position - 1 + tabOrder.length) % tabOrder.length,
      ArrowRight: (position + 1) % tabOrder.length,
      Home: 0,
      End: tabOrder.length - 1,
    }[event.key]
    if (nextIndex === undefined) return
    event.preventDefault()
    const next = tabOrder[nextIndex]
    change(next)
    tabs.current.children[nextIndex].focus({ preventScroll: true })
  }

  return <div ref={tabs} className="finance-tabs glass" role="tablist" aria-label="财务页面" onKeyDown={move}>
    {tabOrder.map(id => <button type="button" role="tab" key={id} id={`finance-tab-${id}`}
      aria-controls="finance-panel" aria-selected={id === selected} tabIndex={id === selected ? 0 : -1}
      onClick={() => change(id)}>{financePages[id]}</button>)}
  </div>
}

const presets = { today: '今天', month: '本月', year: '本年', custom: '自定义' }
const groups = { day: '按日', month: '按月', year: '按年' }
const defaultRange = { period: 'month' }
const metrics = [
  ['入库金额', 'receipts', '已计价入库发生额，计入入库冲销。'],
  ['出库金额', 'shipments', '已计价销售出库发生额，计入出库冲销。'],
  ['出库成本', 'shipmentCost', '已计价批次的出库成本，冲销冲回原成本。'],
  ['销售毛利', 'grossProfit', '出库金额减出库成本，售价或成本缺失时待核算。'],
  ['供应商净付款', 'payments', '按付款业务日汇总付款与付款冲销。'],
]

function DateFields({ from, to, change }) {
  return <>
    <Field label="开始日期" type="date" value={from} required change={value => change('from', value)} />
    <Field label="结束日期" type="date" value={to} min={from || undefined} required change={value => change('to', value)} />
  </>
}

function PeriodForm({ range, change, data, today, children }) {
  const [preset, setPreset] = useState(range.period || 'custom')
  const [draft, setDraft] = useState({ from: range.from || '', to: range.to || '' })
  const [editing, setEditing] = useState(false)
  return <section className="panel period-panel">
    <div className="period-controls">
      <div className="finance-switch" role="group" aria-label="统计期间">
        {Object.entries(presets).map(([value, label]) => <button type="button" key={value} aria-pressed={preset === value}
          aria-expanded={value === 'custom' ? editing : undefined}
          onClick={() => {
            setPreset(value)
            setEditing(value === 'custom')
            if (value === 'custom') setDraft({ from: data?.from || today, to: data?.to || today })
            else change({ period: value })
          }}>{label}</button>)}
      </div>
      {children}
    </div>
    {editing && <form className="filter-fields" onSubmit={event => { event.preventDefault(); change(draft); setEditing(false) }}>
      <DateFields {...draft} change={(name, value) => setDraft(previous => ({ ...previous, [name]: value }))} />
      <Button tone="primary" type="submit">应用日期</Button>
    </form>}
    {data && <p className="panel-foot range-caption"><strong>{data.from === data.to ? data.from : `${data.from} 至 ${data.to}`}</strong>
      <span>{data.timezone} · {data.currency}</span></p>}
  </section>
}

function FinanceTable({ columns, rows, label, empty = '该范围内暂无记录' }) {
  if (!rows.length) return <Empty message={empty} />
  return <div className="table-scroll finance-table" tabIndex={0} role="region" aria-label={label}>
    <table><thead><tr>{columns.map(([title, , numeric]) => <th key={title} scope="col" className={numeric ? 'amount' : undefined}>{title}</th>)}</tr></thead>
      <tbody>{rows.map(row => <tr key={row.id}>{columns.map(([title, render, numeric], index) => index === 0 ?
        <th scope="row" key={title}>{render(row)}</th> :
        <td key={title} className={numeric ? 'amount' : undefined}>{render(row)}</td>)}</tr>)}</tbody>
    </table>
  </div>
}

export function FinanceWorkspace({ page, initial, navigate, ...props }) {
  if (page === 'statement') return <Statement {...props} supplier={initial.supplier || null} />
  if (page === 'settlements') return <Settlements {...props} initial={initial} />
  if (page === 'movements') return <MovementLedger {...props} initial={initial} />
  return <Report key={page} {...props} initial={initial} statistical={page === 'statistics'} navigate={navigate} />
}

function Report({ warehouse, refresh, onError, today, statistical, navigate, initial, rememberFilters }) {
  const [range, setRange] = useState(initial.range || defaultRange)
  const [group, setGroup] = useState(initial.group || 'day')
  const { data, error, loading } = useResource(listPath('/finance', { warehouse, ...range, groupBy: statistical ? group : 'total' }), refresh, onError)
  const ready = loading || (statistical && !data?.periods) ? null : data
  function change(next) {
    setRange(next)
    const nextGroup = next.period ? (next.period === 'year' ? 'month' : 'day') : group
    setGroup(nextGroup)
    rememberFilters({ range: next, group: nextGroup })
  }
  function changeGroup(value) {
    setGroup(value)
    rememberFilters({ range, group: value })
  }
  function drillDown(row) {
    navigate('movements', { from: row.from, to: row.to })
  }
  return <>
    <PeriodForm range={range} change={change} data={ready} today={today}>
      {statistical && <SelectField label="汇总粒度" choices={groups} value={group} change={changeGroup} />}
    </PeriodForm>
    <Notice error={error || (!loading && statistical && data && !ready ? '请升级服务端以使用分期统计。' : null)} />
    {loading && <Loading />}
    {ready && (statistical ? <section className="panel">
      <div className="panel-head"><div><h2>分期统计</h2><p>金额单位 {ready.currency} · 共 {ready.periods.length} 个期间</p></div></div>
      <FinanceTable label="分期统计表" rows={ready.periods.map(row => ({ ...row, id: row.from }))} columns={[
        ['业务期间', row => <button className="record-link" type="button" onClick={() => drillDown(row)}>
          {group === 'year' ? row.from.slice(0, 4) : group === 'month' ? row.from.slice(0, 7) : row.from}<ArrowRight size={13} aria-hidden="true" />
        </button>],
        ...metrics.map(([label, key]) => [label, row => row[key] || '待核算', true]),
        ['待核算行', row => row.unpricedReceipts + row.incompleteShipments, true],
      ]} />
    </section> : <>
      <section className="panel">
        <div className="panel-head"><div><h2>期间汇总</h2><p>按业务日累计，含关联冲销。</p></div></div>
        <FinanceTable label="期间汇总表" rows={metrics.map(([label, key, description]) => ({ id: key, label, amount: ready.totals[key], description }))}
          columns={[[ '项目', row => <strong>{row.label}</strong> ], ['金额（CNY）', row => row.amount || '待核算', true], ['统计口径', row => row.description]]} />
        {(ready.totals.unpricedReceipts > 0 || ready.totals.incompleteShipments > 0) &&
          <p className="panel-foot">待补价入库 {ready.totals.unpricedReceipts} 行 · 售价或成本不全的出库 {ready.totals.incompleteShipments} 行</p>}
      </section>
      <section className="panel">
        <div className="panel-head"><h2>当前余额</h2><small>截至查询时</small></div>
        <dl className="balance-grid">
          <div><dt>库存已计价金额</dt><dd>{ready.stockValue} <small>{ready.currency}</small></dd></div>
          <div><dt>供应商应付余额</dt><dd>{ready.outstanding} <small>{ready.currency}</small></dd></div>
          <div><dt>库存待补价</dt><dd>{ready.unpricedBalances} <small>批</small></dd></div>
        </dl>
      </section>
    </>)}
  </>
}

function useLedger(path, { warehouse, filters, refresh, onError }) {
  const [query, setQuery] = useState('')
  const [search, setSearch] = useState('')
  const filterKey = JSON.stringify({ path, warehouse, filters, search })
  const [paging, setPaging] = useState({ key: '', pages: [''] })
  const pages = paging.key === filterKey ? paging.pages : ['']
  useEffect(() => {
    const timer = setTimeout(() => setSearch(query), 250)
    return () => clearTimeout(timer)
  }, [query])
  const result = useResource(listPath(path, { warehouse, cursor: pages.at(-1), query: search, ...filters }), refresh, onError)
  return { ...result, query, setQuery, pages,
    onPage: next => setPaging({ key: filterKey, pages: next ? [...pages, result.data.nextCursor] : pages.slice(0, -1) }),
  }
}

function Ledger({ result, columns, label, search, empty }) {
  return <section className="panel">
    <div className="table-tools"><SearchBox value={result.query} onChange={result.setQuery} label={search} /></div>
    <Notice error={result.error} />
    {result.loading ? <Loading /> : result.data && <>
      <FinanceTable columns={columns} rows={result.data.items} label={label} empty={empty} />
      <div className="table-footer">
        <span>第 {result.pages.length} 页 · 本页 {result.data.items.length} 条</span>
        <Button icon={ChevronLeft} disabled={result.pages.length === 1} onClick={() => result.onPage(false)}>上一页</Button>
        <Button icon={ChevronRight} disabled={!result.data.nextCursor} onClick={() => result.onPage(true)}>下一页</Button>
      </div>
    </>}
  </section>
}

function LedgerStatus({ status, payment }) {
  const labels = { posted: payment ? '已登记' : '已过账', reversed: '已冲销', reversal: '冲销' }
  return <Status type={status === 'posted' ? 'receipt' : 'reversal'}>{labels[status]}</Status>
}

function DocumentLink({ row, open, payment = false }) {
  return <button type="button" className="record-link" onClick={() => open({ id: row.documentId || row.id, number: row.number, type: payment ? 'receipt' : row.type }, payment)}>{row.number}</button>
}

function MovementLedger({ initial, warehouse, today, open, refresh, onError }) {
  const [range, setRange] = useState(initial.from && initial.to ? { from: initial.from, to: initial.to } : { period: initial.period || 'month' })
  const [type, setType] = useState(initial.type || '')
  const result = useLedger('/finance/movements', { warehouse, refresh, onError, filters: { ...range, type } })
  return <>
    <PeriodForm range={range} change={setRange} data={result.loading ? null : result.data} today={today}>
      <SelectField label="出入库类型" value={type} change={setType} choices={{ '': '全部', receipt: '入库', shipment: '出库' }} />
    </PeriodForm>
    <Ledger result={result} label="出入库明细表" search="搜索单号、商品、SKU 或 SN" columns={[
      ['业务日', row => <>{row.businessDate}<small><DocumentLink row={row} open={open} /></small></>],
      ['商品', row => <><strong>{row.name}</strong><small>{row.code}{row.serial && ` · ${row.serial}`}</small></>],
      ['方向与状态', row => <><Status type={row.type}>{documentName(row)}</Status><small><LedgerStatus status={row.status} /></small></>],
      ['仓库', row => <>{row.warehouse}{row.supplier && <small>{row.supplier}</small>}</>],
      ['库存增减', row => `${Number(row.quantity) > 0 ? '+' : ''}${row.quantity} ${row.unit}`, true],
      ['单价（CNY）', row => row.unitPrice || '待补价', true],
      ['金额（CNY）', row => row.amount || '—', true],
      ['出库成本（CNY）', row => row.type === 'receipt' ? '—' : row.shipmentCost || '待核算', true],
    ]} />
  </>
}

function Settlements({ initial, warehouse, today, open, pay, refresh, onError }) {
  const [history, setHistory] = useState(false)
  const [supplier, setSupplier] = useState(initial.supplier || null)
  const [dates, setDates] = useState({ from: initial.from || '', to: initial.to || '' })
  return <>
    <div className="period-controls settlement-toolbar">
      <div className="finance-switch" role="group" aria-label="结算页面">
        <button type="button" aria-pressed={!history} onClick={() => setHistory(false)}>待付款</button>
        <button type="button" aria-pressed={history} onClick={() => setHistory(true)}>付款流水</button>
      </div>
      {!history && pay && <Button tone="primary" onClick={() => pay({ vendor: supplier, ...dates })}>登记供应商付款</Button>}
    </div>
    <section className="panel settlement-filter">
      <Picker label="供应商" resource="/suppliers" selected={supplier} choose={setSupplier} placeholder="全部供应商" />
      {supplier && <Button onClick={() => setSupplier(null)}>清除供应商</Button>}
    </section>
    {history ? <PaymentLedger {...{ warehouse, supplier, today, open, refresh, onError }} /> :
      <PendingReceipts {...{ warehouse, supplier, dates, setDates, open, refresh, onError }} />}
  </>
}

function PendingReceipts({ warehouse, supplier, dates, setDates, open, refresh, onError }) {
  const [draft, setDraft] = useState(dates)
  const result = useLedger('/documents', { warehouse, refresh, onError,
    filters: { supplierId: supplier?.value, ...dates, type: 'receipt', outstanding: 'true' } })
  return <>
    <form className="panel filter-fields pending-range" onSubmit={event => { event.preventDefault(); setDates(draft) }}>
      <Field label="入库开始日期" type="date" value={draft.from} change={from => setDraft({ ...draft, from })} />
      <Field label="入库结束日期" type="date" value={draft.to} min={draft.from || undefined} change={to => setDraft({ ...draft, to })} />
      <Button type="submit">应用日期</Button>
      <Button onClick={() => { const all = { from: '', to: '' }; setDraft(all); setDates(all) }}>全部日期</Button>
    </form>
    <Ledger result={result} label="待付款入库单" search="搜索入库单号、供应商或商品" empty="没有符合条件的待付款单据" columns={[
      ['入库单', row => <><DocumentLink row={row} open={open} payment /><small>{row.businessDate}</small></>],
      ['供应商', row => <>{row.supplier}<small>{row.warehouse}</small></>],
      ['应付（CNY）', row => row.amount, true],
      ['已付（CNY）', row => row.paid, true],
      ['未付（CNY）', row => <strong>{row.outstanding}</strong>, true],
    ]} />
  </>
}

function PaymentLedger({ warehouse, supplier, today, open, refresh, onError }) {
  const [range, setRange] = useState(defaultRange)
  const result = useLedger('/finance/payments', { warehouse, refresh, onError, filters: { ...range, supplierId: supplier?.value } })
  return <>
    <PeriodForm range={range} change={setRange} data={result.loading ? null : result.data} today={today} />
    <Ledger result={result} label="付款流水表" search="搜索结算单号、供应商或付款参考号" columns={[
      ['结算单', row => <><strong>{row.settlementNumber}</strong><small>{row.businessDate}</small></>],
      ['入库单', row => <DocumentLink row={row} open={open} payment />],
      ['供应商', row => <>{row.supplier}<small>{row.warehouse}</small></>],
      ['付款方式', row => <>{paymentMethods[row.method]}{row.reference && <small>{row.reference}</small>}</>],
      ['状态', row => <LedgerStatus status={row.status} payment />],
      ['分摊金额（CNY）', row => row.amount, true],
    ]} />
  </>
}

function Statement({ supplier, warehouse, today, onError, pay }) {
  const [vendor, setVendor] = useState(supplier)
  const [dates, setDates] = useState({ from: '', to: '' })
  const [paper, setPaper] = useState('continuous')
  const [sheet, setSheet] = useState(null)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState(null)

  async function preview(event) {
    event.preventDefault()
    setBusy(true)
    setError(null)
    try {
      setSheet(await api(listPath('/finance/receipt-statement', {
        supplierId: vendor.value, from: dates.from || today, to: dates.to || today, warehouse,
      })))
    } catch (failure) { setError(failure); onError(failure) }
    finally { setBusy(false) }
  }

  return <section className="panel statement-preview">
    <div className="statement-body">
      <Notice error={error} />
      {sheet ? <>
        <div className={`stock-print statement paper-${paper}`}>
          <div className="statement-heading"><h2>供应商入库汇总</h2>
            <p>{sheet.organization} · {sheet.supplier}</p><small>{sheet.from} 至 {sheet.to} · {sheet.warehouse}</small></div>
          <div className="draft-stats"><span>{sheet.documents} 张入库单</span><span>{sheet.items} 种商品</span>
            {sheet.unpriced > 0 && <span>{sheet.unpriced} 条待补价格</span>}</div>
          <div className="table-scroll"><table className="compact-table statement-table"><thead><tr>
            <th scope="col">商品 / SKU</th><th scope="col">数量</th><th scope="col">入库单价</th><th scope="col">金额</th>
          </tr></thead><tbody>
            {sheet.lines.length ? sheet.lines.map(row => <tr key={`${row.code}:${row.unitPrice}`}>
              <td><strong>{row.name}</strong><small>{row.code}</small></td><td>{row.quantity} {row.unit}</td>
              <td>{row.unitPrice || '待补'}</td><td>{row.amount || '—'}</td></tr>) : <tr><td colSpan={4}>该范围内没有有效入库</td></tr>}
          </tbody></table></div>
          <div className="statement-total"><strong>已计价金额（CNY） {sheet.amount}</strong>
            <span>已付 {sheet.paid}</span><span>确认应付余额 {sheet.outstanding}</span>
            <p className="print-heading">制表 ____________　复核 ____________</p></div>
        </div>
        <div className="print-controls"><SelectField label="纸张" value={paper} change={setPaper} choices={{ continuous: '241 × 93 mm 连续纸', a4: 'A4' }} /></div>
      </> : <form id="statement-form" onSubmit={preview} className="line-fields">
        <Picker label="供应商" resource="/suppliers" selected={vendor} choose={setVendor} disabled={busy} />
        <div className="form-grid">
          <DateFields from={dates.from || today} to={dates.to || today}
            change={(name, value) => setDates(previous => ({ ...previous, [name]: value }))} />
        </div>
      </form>}
    </div>
    <footer className="table-footer">
      {sheet ? <><Button onClick={() => { setSheet(null); setError(null) }}>修改范围</Button>
        {pay && <Button disabled={Number(sheet.outstanding) <= 0} onClick={() => pay({ vendor, from: sheet.from, to: sheet.to })}>去结算</Button>}
        <Button tone="primary" icon={Printer} disabled={!sheet.documents} onClick={() => printDocument().catch(setError)}>打印汇总</Button></>
        : <Button type="submit" form="statement-form" tone="primary" disabled={busy || !vendor || !today}>{busy ? '生成中…' : '生成预览'}</Button>}
    </footer>
  </section>
}
