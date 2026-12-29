import React, { useEffect, useRef, useState } from 'react'
import { ArrowDownLeft, ArrowLeft, ArrowUpRight, ChevronLeft, ChevronRight, Factory, Filter, Package, Printer } from 'lucide-react'
import { api, listPath, newRequestKey, printDocument } from './api'
import { CustomFields, SelectField, fieldValue } from './stock'
import { Payments } from './receiving'
import { Button, Empty, Field, Loading, Notice, Picker, SearchBox, Status, Toggle, WarehousePage, documentName, formatTime, itemKindNames, useResource } from './ui'

function useListing(path, warehouse, filters, refresh, onError) {
  const [search, setSearch] = useState('')
  const [query, setQuery] = useState('')
  const [pages, setPages] = useState([''])
  useEffect(() => {
    const timer = setTimeout(() => { setQuery(search); setPages(['']) }, 250)
    return () => clearTimeout(timer)
  }, [search])
  const params = { warehouse, query, ...filters, cursor: pages.at(-1) }
  const result = useResource(listPath(path, params), refresh, onError)
  function reset() { setSearch(''); setQuery(''); setPages(['']) }
  return { ...result, params, search, setSearch, pages, setPages, reset }
}

function Pager({ list }) {
  const { data, loading, pages, setPages } = list
  if (pages.length === 1 && !data?.nextCursor) return null
  return <div className="table-footer">
    <span>第 {pages.length} 页</span>
    <Button icon={ChevronLeft} disabled={pages.length === 1 || loading} onClick={() => setPages(pages.slice(0, -1))}>上一页</Button>
    <Button icon={ChevronRight} disabled={!data?.nextCursor || loading} onClick={() => setPages([...pages, data.nextCursor])}>下一页</Button>
  </div>
}

const registers = { '': '全部', receipt: '入库', shipment: '出库', production: '生产', reversal: '冲销' }

function DocumentTable({ rows, open, batch }) {
  return <div className="table-scroll"><table className="warehouse-table">
    <thead><tr><th scope="col">单据</th><th scope="col">业务日期</th><th scope="col">仓库 / 供应商</th>
      <th scope="col">{batch ? '本批次明细' : '商品明细'}</th><th scope="col">{batch ? '整单金额（CNY）' : '金额（CNY）'}</th><th scope="col">状态</th></tr></thead>
    <tbody>{rows.map(row => {
      const lines = batch ? row.lines.filter(line => line.batchId ? line.batchId === batch.batchId
        : line.skuId === batch.skuId && line.batchNumber === batch.batchNumber) : row.lines
      return <tr key={row.id}>
      <td><button type="button" className="record-link" onClick={() => open(row)}>{row.number}</button><small>{documentName(row)}</small></td>
      <td>{row.businessDate}</td><td>{row.warehouse}{row.supplier && <small>{row.supplier}</small>}</td>
      <td>{lines[0]?.name}{lines.length > 1 ? <small>共 {lines.length} 项</small> :
        batch && lines.length === 1 && <small>{lines[0].quantity} {lines[0].unit}</small>}</td>
      <td className="warehouse-number">{(row.productionOutputSkuId || row.productionIssueId ? row.productionCost : row.amount) || '待核算'}</td>
      <td><Status type={row.reversedById ? 'reversal' : 'receipt'}>{row.reversedById ? '已冲销' : '已过账'}</Status></td>
      </tr>
    })}</tbody>
  </table></div>
}

export function DocumentRegister({ warehouse, refresh, onError, open, start }) {
  const [register, setRegister] = useState('')
  return <div className="warehouse-workspace">
    <nav className="warehouse-tabs" aria-label="单据台账">
      {Object.entries(registers).map(([value, title]) => <Button key={value} aria-pressed={value === register}
        onClick={() => setRegister(value)}>{title}</Button>)}
    </nav>
    <RegisterList key={register} register={register} warehouse={warehouse} refresh={refresh} onError={onError} open={open} start={start} />
  </div>
}

function RegisterList({ register, warehouse, refresh, onError, open, start }) {
  const [filters, setFilters] = useState({})
  const [filterOpen, setFilterOpen] = useState(false)
  const { supplier, ...values } = filters
  const list = useListing('/documents', warehouse, { register, ...values, supplierId: supplier?.value }, refresh, onError)
  const change = (key, value) => { list.setPages(['']); setFilters(previous => ({ ...previous, [key]: value })) }
  const count = Object.values(filters).filter(Boolean).length
  return <>
    {start && <div className="warehouse-actions">
      {(!register || register === 'receipt') && <Button icon={ArrowDownLeft} tone="primary" onClick={() => start('receipt')}>新建入库</Button>}
      {(!register || register === 'shipment') && <Button icon={ArrowUpRight} tone={register ? 'primary' : 'secondary'} onClick={() => start('shipment')}>新建出库</Button>}
      {(!register || register === 'production') && <Button icon={Factory} tone={register ? 'primary' : 'secondary'} onClick={() => start('production')}>生产领料</Button>}
    </div>}
    <section className="panel warehouse-list" aria-label={`${registers[register]}单据`}>
      <div className="table-tools warehouse-tools">
        <SearchBox label="搜索单号、商品、供应商或自定义内容" value={list.search} onChange={list.setSearch} />
        <Button icon={Filter} aria-expanded={filterOpen} onClick={() => setFilterOpen(!filterOpen)}>筛选{count ? `（${count}）` : ''}</Button>
        {count > 0 && <Button onClick={() => { list.reset(); setFilters({}) }}>清除筛选</Button>}
      </div>
      {filterOpen && <div className="filter-fields warehouse-filters">
        <Field label="开始日期" type="date" value={filters.from || ''} max={filters.to || undefined} change={value => change('from', value)} />
        <Field label="结束日期" type="date" value={filters.to || ''} min={filters.from || undefined} change={value => change('to', value)} />
        {(!register || register === 'receipt') && <Picker label="供应商" resource="/suppliers" selected={supplier}
          choose={value => change('supplier', value)} placeholder="全部供应商" />}
        {register !== 'reversal' && <SelectField label="状态" value={filters.status || ''} choices={{ '': '全部状态', posted: '已过账', reversed: '已冲销' }}
          change={value => change('status', value)} />}
        {(!register || register === 'receipt') && <Toggle label="仅待付款" checked={!!filters.outstanding}
          change={checked => change('outstanding', checked ? 'true' : '')} />}
      </div>}
      <Notice error={list.error} />
      {list.loading ? <Loading /> : list.data && (list.data.items.length ? <DocumentTable rows={list.data.items} open={open} /> : <Empty message="暂无符合条件的单据" />)}
      <Pager list={list} />
    </section>
  </>
}

export function InventoryWorkspace({ warehouse, refresh, onError, open, ship, newShipment }) {
  const [filters, setFilters] = useState({})
  const [filterOpen, setFilterOpen] = useState(false)
  const [batch, setBatch] = useState(null)
  const [picking, setPicking] = useState(false)
  const [selected, setSelected] = useState([])
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState(null)
  const { supplier, sku, ...values } = filters
  const list = useListing('/inventory', warehouse, { view: 'batches', ...values, supplierId: supplier?.value, skuId: sku?.value }, refresh, onError)
  const scope = JSON.stringify(list.params)
  useEffect(() => { setSelected([]); setError(null) }, [scope, refresh])
  const change = (key, value) => { list.setPages(['']); setFilters(previous => ({ ...previous, [key]: value })) }
  const count = Object.values(filters).filter(Boolean).length
  const start = source => ship([source])
  async function useSources(groups) {
    setBusy(true)
    setError(null)
    try {
      if (groups && new Set(groups.map(group => group.warehouseId)).size !== 1) throw new Error('请选取同一仓库的库存')
      const sources = []
      for (const group of groups || [null]) {
        const result = await api(listPath('/inventory', { ...list.params, cursor: '', view: 'sources', limit: 50,
          batchId: group?.batchId, warehouse: group?.warehouseId || warehouse }))
        if (result.nextCursor || sources.length + result.items.length > 50) throw new Error('单据最多 50 条入库来源，请缩小筛选范围')
        sources.push(...result.items)
      }
      if (!sources.length) throw new Error('没有符合条件的可用库存')
      if (new Set(sources.map(source => source.warehouseId)).size !== 1) throw new Error('请先筛选到同一仓库')
      setPicking(false)
      setSelected([])
      ship(sources)
    } catch (failure) { setError(failure); onError(failure) }
    finally { setBusy(false) }
  }
  const rows = list.data?.items || []
  return <div className="warehouse-workspace">
    <div hidden={!!batch}>
      <div className="page-title"><h1>{picking ? '选择出库批次' : '库存余额'}</h1></div>
      {ship && <div className="warehouse-actions">
        {picking ? <>
          <Button icon={ArrowLeft} disabled={busy} onClick={() => { setPicking(false); setSelected([]); setError(null) }}>返回库存余额</Button>
          <Button tone="primary" disabled={busy || list.loading || !selected.length}
            onClick={() => useSources(rows.filter(row => selected.includes(row.id)))}>出库所选（{selected.length}）</Button>
          <Button disabled={busy || list.loading || !rows.length} onClick={() => useSources(null)}>按筛选结果出库</Button>
        </> : <>
          <Button icon={ArrowUpRight} tone="primary" onClick={newShipment}>新建出库</Button>
          <Button icon={Package} onClick={() => setPicking(true)}>批量出库</Button>
        </>}
      </div>}
      <section className="panel warehouse-list" aria-label={picking ? '选择出库批次' : '可用库存'}>
        <div className="table-tools warehouse-tools">
          <SearchBox label="搜索商品、批号、SN 或入库单号" value={list.search} onChange={list.setSearch} />
          <Button icon={Filter} aria-expanded={filterOpen} onClick={() => setFilterOpen(!filterOpen)}>筛选{count ? `（${count}）` : ''}</Button>
          {count > 0 && <Button onClick={() => { list.reset(); setFilters({}) }}>清除筛选</Button>}
        </div>
        {filterOpen && <div className="filter-fields warehouse-filters">
          <SelectField label="商品用途" value={filters.itemKind || ''} choices={{ '': '全部', ...itemKindNames }} change={value => change('itemKind', value)} />
          <SelectField label="来源计价" value={filters.valuation || ''} choices={{ '': '全部来源', priced: '已计价来源', pending: '待核算来源' }}
            change={value => change('valuation', value)} />
          <Picker label="商品" resource="/products" selected={sku} choose={value => change('sku', value)} placeholder="全部商品" />
          <Picker label="供应商" resource="/suppliers" selected={supplier} choose={value => change('supplier', value)} placeholder="全部供应商" />
        </div>}
        <Notice error={list.error || error} />
        {list.loading ? <Loading /> : list.data && (rows.length ? <div className="table-scroll"><table className="warehouse-table">
          <thead><tr>{picking && <th scope="col">选择</th>}<th scope="col">商品</th><th scope="col">仓库 / 批次</th>
            <th scope="col">入库来源</th><th scope="col">可用库存</th><th scope="col">已计价金额（CNY）</th></tr></thead>
          <tbody>{rows.map(row => <tr key={row.id}>
            {picking && <td><input type="checkbox" aria-label={`选择 ${row.name} ${row.batchNumber}`} checked={selected.includes(row.id)}
              onChange={() => setSelected(previous => previous.includes(row.id) ? previous.filter(id => id !== row.id) : [...previous, row.id])} /></td>}
            <td><strong>{row.name}</strong><small>{[row.specification, row.code, itemKindNames[row.itemKind]].filter(Boolean).join(' · ')}</small></td>
            <td><button type="button" className="record-link" onClick={() => setBatch(row)}>{row.batchNumber}</button><small>{row.warehouse}</small></td>
            <td>{row.receiptCount === 1 ? <button type="button" className="record-link" onClick={() => open({ id: row.receiptId, number: row.receiptNumber, type: 'receipt' })}>{row.receiptNumber}</button>
              : <button type="button" className="record-link" onClick={() => setBatch(row)}>查看 {row.receiptCount} 张入库单</button>}</td>
            <td className="warehouse-number"><strong>{row.quantity}</strong> {row.unit}</td>
            <td className="warehouse-number">{row.stockValue}{!row.priced && <small>含待核算来源</small>}</td>
          </tr>)}</tbody></table></div> : <Empty message="暂无符合条件的库存" />)}
        <Pager list={list} />
      </section>
    </div>
    {batch && <BatchPage batch={batch} refresh={refresh} onError={onError} close={() => setBatch(null)} open={open} ship={ship && start} />}
  </div>
}

function BatchPage({ batch, refresh, onError, close, open, ship }) {
  const [page, setPage] = useState('sources')
  const { data } = useResource(listPath('/inventory', { view: 'batches', warehouse: batch.warehouseId, batchId: batch.batchId }), refresh, onError)
  const available = data?.items[0]
  return <WarehousePage title={batch.name + ' · ' + batch.batchNumber} close={close}>
    <dl className="warehouse-facts panel">
      <div><dt>仓库</dt><dd>{batch.warehouse}</dd></div>
      <div><dt>商品规格 / SKU</dt><dd>{[batch.specification, batch.code].filter(Boolean).join(' · ')}</dd></div>
      <div><dt>可用数量</dt><dd>{data ? `${available?.quantity || '0'} ${batch.unit}` : '—'}</dd></div>
      <div><dt>已计价金额（CNY）</dt><dd>{data ? available?.stockValue || '0.00' : '—'}</dd></div>
    </dl>
    <nav className="warehouse-tabs" aria-label="批次详情">
      <Button aria-pressed={page === 'sources'} onClick={() => setPage('sources')}>入库来源</Button>
      <Button aria-pressed={page === 'history'} onClick={() => setPage('history')}>出入库记录</Button>
    </nav>
    <BatchRecords key={page} page={page} batch={batch} refresh={refresh} onError={onError} open={open} ship={ship} />
  </WarehousePage>
}

function BatchRecords({ page, batch, refresh, onError, open, ship }) {
  const sources = page === 'sources'
  const match = sources ? { view: 'sources', batchId: batch.batchId } : { batchId: batch.batchId, skuId: batch.skuId, batchNumber: batch.batchNumber }
  const list = useListing(sources ? '/inventory' : '/documents', batch.warehouseId, match, refresh, onError)
  return <section className="panel warehouse-list">
    <Notice error={list.error} />
    {list.loading ? <Loading /> : list.data && (list.data.items.length ? sources ? <div className="warehouse-sources">
      {list.data.items.map(source => <article key={source.id} className="warehouse-source">
        <div>
          <button type="button" className="record-link" onClick={() => open({ id: source.receiptId, number: source.receiptNumber, type: 'receipt' })}>入库单 {source.receiptNumber}</button>
          <p>{[source.businessDate, source.supplier, source.serial && `${source.serialLabel} ${source.serial}`].filter(Boolean).join(' · ')}</p>
          {source.productionIssueId && <button type="button" className="record-link" onClick={() => open({ id: source.productionIssueId })}>生产单 {source.productionIssueNumber}</button>}
        </div>
        <div><strong>{source.quantity} {source.unit}</strong><small>{source.priced ? `¥${source.stockValue}` : '待核算成本'}</small></div>
        {ship && <Button onClick={() => ship(source)}>出库此来源</Button>}
      </article>)}
    </div> : <DocumentTable rows={list.data.items} open={open} batch={batch} /> : <Empty message={sources ? '此批次暂无可用来源' : '暂无出入库记录'} />)}
    <Pager list={list} />
  </section>
}

export function DocumentDetail({ item, session, today, close, reverse, onError, finance, finish }) {
  const [targets, setTargets] = useState([item.id])
  const target = targets.at(-1)
  const [refresh, setRefresh] = useState(0)
  const { data, error, loading } = useResource(`/documents/${target}`, refresh, onError)
  const detail = data?.id === target ? data : null
  const [printError, setPrintError] = useState(null)
  const [print, setPrint] = useState({ paper: 'continuous', prices: true, fields: true, signature: true })
  const [editing, setEditing] = useState(null)
  const [busy, setBusy] = useState(false)
  const [paying, setPaying] = useState(false)
  const pending = useRef(null)
  const editable = detail && session.user.role !== 'viewer' && detail.type !== 'reversal' && !detail.reversedById
  const production = detail?.productionOutputSkuId || detail?.productionIssueId
  const jump = id => { setEditing(null); setTargets(previous => [...previous, id]) }
  const back = () => targets.length > 1 ? setTargets(previous => previous.slice(0, -1)) : close()

  function edit() {
    setPrintError(null)
    setEditing({ note: detail.note, dueDate: detail.dueDate, reason: '', lines: detail.lines.map(({ id, unitPrice, customFields }) => ({ id, unitPrice, customFields })) })
  }
  async function save(event) {
    event.preventDefault()
    const signature = JSON.stringify([detail.id, detail.version, editing])
    if (pending.current?.signature !== signature) pending.current = { signature, key: newRequestKey() }
    setBusy(true)
    setPrintError(null)
    try {
      await api(`/documents/${detail.id}`, { method: 'PUT', body: editing, version: detail.version, key: pending.current.key })
      setEditing(null)
      setRefresh(value => value + 1)
    } catch (error) { setPrintError(error); onError(error) }
    finally { setBusy(false) }
  }
  return <WarehousePage title={editing ? '更正单据资料' : detail ? `${documentName(detail)} · ${detail.number}` : item.number || '库存单据'}
    close={editing ? () => { setEditing(null); setPrintError(null) } : back} locked={busy || paying}>
    <div className="warehouse-form document-body panel">
      <Notice error={error || printError} />
      {loading && <Loading />}
      {detail && <>
        {!editing && finance && detail.type === 'receipt' && detail.supplierId && <Payments key={detail.id} item={detail} today={today}
          admin={session.user.role === 'admin'} refresh={refresh} changed={() => setRefresh(value => value + 1)} onError={onError} lock={setPaying} />}
        {!editing && <div className={`stock-print paper-${print.paper}`}>
          <h2 className="print-heading">{session.organizationName}　{documentName(detail)}单　{detail.number}</h2>
          <p className="document-meta"><Status type={detail.type}>{detail.reversedById ? '已冲销' : '已过账'}</Status>
            <span>{detail.businessDate}</span><span>仓库 {detail.warehouse}</span>{detail.supplier && <span>供应商 {detail.supplier}</span>}
            {detail.dueDate && <span>到期 {detail.dueDate}</span>}</p>
          <div className="table-scroll"><table className="document-table"><thead><tr>
            <th>商品 / SKU</th><th>数量</th><th>批次号</th>{detail.type !== 'receipt' && <th>来源入库单</th>}{print.prices && <><th>单价</th><th>金额</th></>}{print.fields && <th>附加信息</th>}
          </tr></thead><tbody>{detail.lines.map(line => <tr key={line.id}>
            <td><strong>{line.name}</strong><small>{line.code}</small>{line.serial && <small>{line.serialLabel} · {line.serial}</small>}</td><td>{line.quantity} {line.unit}</td><td>{line.batchNumber || '—'}</td>
            {detail.type !== 'receipt' && <td>{line.sourceDocumentId ? <button type="button" className="record-link" onClick={() => jump(line.sourceDocumentId)}>{line.sourceNumber}</button> : '—'}
              {line.sourceSupplier && <small>{line.sourceSupplier}</small>}</td>}
            {print.prices && <><td>{line.unitPrice || '—'}</td><td>{line.amount || '—'}</td></>}
            {print.fields && <td>{line.customFields.filter(field => field.value).map(field => <small key={field.name}>{field.name} · {fieldValue(field)}</small>)}</td>}
          </tr>)}</tbody></table></div>
          {print.prices && <p>{production ? '生产成本（CNY）' : '合计（CNY）'} <strong>{production ? detail.productionCost || '待核算' : detail.amount || '待补价格'}</strong>
            {detail.processingCost && ` · 加工费 ${detail.processingCost}`}
            {detail.outstanding && ` · 已付 ${detail.paid} · 未付 ${detail.outstanding}`}</p>}
          {detail.note && <p>备注 {detail.note}</p>}
          <p className="document-meta"><span>经办 {detail.actor}</span>{print.signature && <span className="print-heading">经办签字 ____________　复核签字 ____________</span>}</p>
        </div>}
        {editing ? <form id="document-amendment" className="amendment" onSubmit={save}>
          <div className="form-grid">
            <Field label="修改原因" value={editing.reason} change={reason => setEditing({ ...editing, reason })} required maxLength={80} />
            <Field label="单据备注" value={editing.note} change={note => setEditing({ ...editing, note })} />
            {detail.supplierId && <Field label="付款到期日" type="date" min={detail.businessDate} value={editing.dueDate} change={dueDate => setEditing({ ...editing, dueDate })} />}
          </div>
          {editing.lines.map((line, i) => {
            const change = patch => setEditing({ ...editing, lines: editing.lines.map((entry, index) => index === i ? { ...entry, ...patch } : entry) })
            return <section className="editor-line" key={line.id}><strong>{detail.lines[i].name} · {detail.lines[i].quantity} {detail.lines[i].unit}</strong>
              <Field label="更正单价（CNY）" value={line.unitPrice} change={unitPrice => change({ unitPrice })} inputMode="decimal" disabled={!!production || detail.paid !== '0.00'} />
              <CustomFields fields={line.customFields} change={customFields => change({ customFields })} />
            </section>
          })}
        </form> : <div className="document-extras">
          <p className="document-meta">过账 {formatTime(detail.postedAt, session.timezone)} · 版本 {detail.version}</p>
          <details><summary>打印设置</summary><div className="form-grid">
            <SelectField label="纸张" value={print.paper} choices={{ continuous: '241 × 93 mm 连续纸', a4: 'A4' }}
              change={paper => setPrint({ ...print, paper })} />
            <Toggle label="显示价格" checked={print.prices} change={prices => setPrint({ ...print, prices })} />
            <Toggle label="显示自定义字段" checked={print.fields} change={fields => setPrint({ ...print, fields })} />
            <Toggle label="显示签字栏" checked={print.signature} change={signature => setPrint({ ...print, signature })} />
          </div></details>
          {detail.amendments?.length > 0 && <details><summary>修改记录</summary>
            {detail.amendments.map(entry => <p key={entry.version}>版本 {entry.version} · {entry.actor} · {formatTime(entry.amendedAt, session.timezone)} · {entry.reason}</p>)}
          </details>}
          <div className="scope-row">
            {detail.relatedShipments?.map(shipment => <Button key={shipment.id} onClick={() => jump(shipment.id)}>
              {shipment.number} · 关联出库{shipment.reversed ? '（已冲销）' : ''}
            </Button>)}
            {detail.productionIssueId && <Button onClick={() => jump(detail.productionIssueId)}>生产单 {detail.productionIssueNumber}</Button>}
            {detail.productionReceiptId && <Button onClick={() => jump(detail.productionReceiptId)}>完工入库 {detail.productionReceiptNumber}</Button>}
            {detail.productionItem && <span>成品 {detail.productionItem.name} · {detail.productionItem.code}</span>}
            {detail.reversesId && <Button onClick={() => jump(detail.reversesId)}>查看原单</Button>}
            {detail.reversedById && <Button onClick={() => jump(detail.reversedById)}>查看冲销单</Button>}
          </div>
        </div>}
      </>}
    </div>
    <footer className="warehouse-footer">
      {editing ? <>
        <Button disabled={busy} onClick={() => { setEditing(null); setPrintError(null) }}>取消修改</Button>
        <Button tone="primary" type="submit" form="document-amendment" disabled={busy}>{busy ? '正在保存…' : '保存修改'}</Button>
      </> : <>
        {editable && detail.productionItem && !detail.productionReceiptId && <Button tone="primary" onClick={() => finish(detail)}>完工入库</Button>}
        {editable && <Button tone="danger" disabled={paying} onClick={() => reverse(detail)}>冲销</Button>}
        {editable && <Button disabled={paying} onClick={edit}>更正资料 / 价格</Button>}
        {detail && !loading && <Button icon={Printer} tone="primary" onClick={() => { setPrintError(null); printDocument().catch(setPrintError) }}>打印单据</Button>}
      </>}
    </footer>
  </WarehousePage>
}
