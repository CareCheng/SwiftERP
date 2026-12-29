import React from 'react'
import { ArrowDownLeft, ArrowRight, ArrowUpRight, ChartNoAxesCombined, ChevronRight, CircleAlert, ClipboardList, Layers, Package, RotateCcw, Wallet, Warehouse } from 'lucide-react'
import { listPath } from './api'
import { Button, Empty, Loading, Notice, Status, formatTime, useResource } from './ui'
import { ValuationChart, WorkbenchTrends } from './workbench-charts'

function Metric({ label, value, unit, icon: Icon, color, detail, action }) {
  const Tag = action ? 'button' : 'article'
  return <Tag className={`metric${action ? ' metric-link' : ''}`} {...(action && { type: 'button', onClick: action })}>
    <div><span>{label}</span><span className={`metric-icon ${color}`}><Icon size={19} aria-hidden="true" /></span></div>
    <div className="metric-value"><strong>{value}</strong>{unit && <small>{unit}</small>}</div>
    {detail && <small>{detail}</small>}
    {action && <ChevronRight className="metric-arrow" size={16} aria-hidden="true" />}
  </Tag>
}

export function Workbench({ session, warehouse, refresh, navigate, finance, open, onError }) {
  const { data, error, loading } = useResource(listPath('/summary', { warehouse, trendDays: 30 }), refresh, onError)
  if (loading && !data) return <Loading />
  if (error) return <Notice error={error} />
  if (!data?.activity?.[0]?.receiptAmount) return <Notice error="请升级服务端以读取工作台数据。" />
  const today = data.activity.at(-1)
  const readMovements = type => finance('movements', { period: 'today', type })
  return <>
    <section className="workbench-section">
      <div className="workbench-heading"><h2>今日作业</h2><time dateTime={data.businessDate}>{data.businessDate}</time></div>
      <div className="metrics">
        <Metric label="入库单据" value={today.receipts} unit="张" icon={ArrowDownLeft} color="mint" action={() => readMovements('receipt')} />
        <Metric label="出库单据" value={today.shipments} unit="张" icon={ArrowUpRight} color="blue" action={() => readMovements('shipment')} />
        <Metric label="冲销单据" value={today.reversals} unit="张" icon={RotateCcw} color="violet" />
        <Metric label="待付款单据" value={data.outstandingDocuments} unit="张" icon={Wallet} color="amber"
          detail="当前应付入库单" action={() => finance('settlements')} />
      </div>
    </section>
    <WorkbenchTrends activity={data.activity} currency={data.currency}
      open={date => finance('movements', { from: date, to: date })} />
    <section className="workbench-section">
      <div className="workbench-heading"><h2>库存与应付</h2><small>更新于 {formatTime(data.updatedAt, session.timezone)}</small></div>
      <div className="workbench-balances">
        <ValuationChart stocked={data.stocked} unpriced={data.unpricedBalances} />
        <div className="metrics">
          <Metric label="库存已计价金额" value={data.stockValue} unit={data.currency} icon={Package} color="blue" action={() => navigate('inventory')} />
          <Metric label="在库批次" value={data.stocked} unit="批" icon={Layers} color="mint" detail={`${data.warehouses} 个可见仓库`} />
          <Metric label="库存待补价" value={data.unpricedBalances} unit="批" icon={CircleAlert} color="violet" />
          <Metric label="当前供应商应付" value={data.outstanding} unit={data.currency} icon={Wallet} color="amber" action={() => finance('settlements')} />
        </div>
      </div>
    </section>
    <div className="dashboard-grid">
      <section className="panel">
        <div className="panel-head"><h2>近期单据</h2><Button icon={ArrowRight} onClick={() => navigate('documents')}>查看全部单据</Button></div>
        {data.recent.length ? <ul className="workbench-recent">
          {data.recent.map(row => <li key={row.id}>
            <button type="button" className="workbench-document" onClick={() => open(row)}>
              <span className="recent-identity"><strong>{row.number}</strong><small>{row.businessDate} · {row.warehouse}{row.supplier && ` · ${row.supplier}`}</small></span>
              <Status type={row.reversed ? 'reversal' : row.type}>{row.reversed ? '已冲销' : undefined}</Status>
              <span className="recent-amount">{row.amount === '' ? '待计价' : `${row.amount} ${data.currency}`}</span>
              <ChevronRight size={16} aria-hidden="true" />
            </button>
          </li>)}
        </ul> : <Empty message="暂无过账单据" />}
      </section>
      <section className="panel quick">
        <div className="panel-head"><h2>常用入口</h2></div>
        {[
          ['库存余额', Warehouse, () => navigate('inventory')],
          ['出入库单据', ClipboardList, () => navigate('documents')],
          ['经营报表', ChartNoAxesCombined, () => finance('report')],
        ].map(([label, Icon, action]) => <button className="quick-link" type="button" key={label} onClick={action}>
          <span className="quick-icon"><Icon size={19} aria-hidden="true" /></span><strong>{label}</strong><ChevronRight size={17} aria-hidden="true" />
        </button>)}
      </section>
    </div>
  </>
}
