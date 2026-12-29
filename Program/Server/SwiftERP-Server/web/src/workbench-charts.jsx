import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { ArrowRight } from 'lucide-react'
import { Button } from './ui'
import { SelectField } from './stock'

const colors = ['--plot-receipt', '--plot-shipment', '--plot-other']
const countSeries = [['receipts', '入库'], ['shipments', '出库'], ['reversals', '冲销']]
const moneySeries = [['receiptAmount', '入库净额'], ['shipmentAmount', '出库净额'], ['paymentAmount', '供应商净付款']]
const compact = new Intl.NumberFormat('zh-CN', { notation: 'compact', maximumFractionDigits: 2 })
const formatPercent = new Intl.NumberFormat('zh-CN', { style: 'percent', maximumFractionDigits: 1 })

function scale(values, counts) {
  const low = Math.min(0, ...values)
  const high = Math.max(0, ...values)
  const interval = (high - low || 1) / 4
  const magnitude = 10 ** Math.floor(Math.log10(interval))
  const unit = [1, 2, 5, 10].find(value => value * magnitude >= interval) * magnitude
  const step = counts ? Math.max(1, unit) : unit
  return [Math.floor(low / step), Math.max(Math.ceil(high / step), high === low ? 1 : 0), step]
}

function useCanvas(draw) {
  const ref = useRef(null)
  useEffect(() => {
    const canvas = ref.current
    if (!canvas) return
    const context = canvas.getContext('2d')
    if (!context) return
    function paint() {
      const width = canvas.clientWidth, height = canvas.clientHeight
      if (!width || !height) return
      const ratio = window.devicePixelRatio || 1
      canvas.width = Math.round(width * ratio)
      canvas.height = Math.round(height * ratio)
      context.setTransform(ratio, 0, 0, ratio, 0, 0)
      const styles = getComputedStyle(canvas)
      context.font = '11px ' + styles.fontFamily
      draw(context, width, height, name => styles.getPropertyValue(name).trim())
    }
    const size = new ResizeObserver(paint)
    size.observe(canvas)
    const contrast = window.matchMedia('(forced-colors: active)')
    const appearance = window.matchMedia('(prefers-color-scheme: dark)')
    contrast.addEventListener('change', paint)
    appearance.addEventListener('change', paint)
    paint()
    return () => {
      size.disconnect()
      contrast.removeEventListener('change', paint)
      appearance.removeEventListener('change', paint)
    }
  }, [draw])
  return ref
}

const plotLeft = 44, plotRight = 16, plotTop = 11, plotBottom = 23

function TrendPlot({ days, series, counts, selected, title, choose }) {
  const values = useMemo(() => series.map(([key]) => days.map(day => Number(day[key]) || 0)), [days, series])
  const [low, high, step] = useMemo(() => scale(values.flat(), counts), [values, counts])
  const draw = useCallback((context, width, height, color) => {
    const plotWidth = width - plotLeft - plotRight
    const plotHeight = height - plotTop - plotBottom
    const span = plotWidth / days.length
    const x = index => plotLeft + span * (index + .5)
    const y = value => plotTop + (high - value / step) * plotHeight / (high - low)
    const axisBottom = height - plotBottom

    context.textAlign = 'right'
    context.textBaseline = 'middle'
    context.fillStyle = color('--surface-muted')
    context.fillRect(x(selected) - span / 2, plotTop, span, plotHeight)
    for (let tick = low; tick <= high; tick++) {
      const yTick = y(tick * step)
      context.strokeStyle = color(tick === 0 ? '--subtle' : '--line')
      context.lineWidth = 1
      context.beginPath()
      context.moveTo(plotLeft, yTick)
      context.lineTo(width - plotRight, yTick)
      context.stroke()
      context.fillStyle = color('--subtle')
      context.fillText(compact.format(tick * step), plotLeft - 5, yTick, plotLeft - 6)
    }
    context.textAlign = 'center'
    const minimumGap = context.measureText('00/00').width + 8
    const dateStride = Math.max(1, Math.ceil(minimumGap / span))
    for (let index = 0; index < days.length; index++) {
      if (index === days.length - 1 || (index % dateStride === 0 && (days.length - 1 - index) * span >= minimumGap)) {
        context.fillStyle = color('--subtle')
        context.fillText(days[index].date.slice(5).replace('-', '/'), x(index), axisBottom + 12)
      }
    }

    values.forEach((points, seriesIndex) => {
      const shade = color(colors[seriesIndex])
      context.fillStyle = shade
      context.strokeStyle = shade
      if (counts) {
        const bar = Math.min(14, span * .24)
        points.forEach((value, index) => {
          const left = x(index) + (seriesIndex - 1.5) * bar
          context.fillRect(left, y(value), Math.max(1, bar - 1), y(0) - y(value))
        })
      } else {
        context.lineWidth = 2.2
        context.setLineDash([[], [6, 3], [2, 3]][seriesIndex])
        context.beginPath()
        points.forEach((value, index) => {
          if (index === 0) context.moveTo(x(index), y(value))
          else context.lineTo(x(index), y(value))
        })
        context.stroke()
        context.setLineDash([])
        context.beginPath()
        context.arc(x(selected), y(points[selected]), 3.2, 0, 2 * Math.PI)
        context.fill()
      }
    })
  }, [days, counts, low, high, step, selected, values])
  const ref = useCanvas(draw)

  function select(event) {
    const bounds = event.currentTarget.getBoundingClientRect()
    const fraction = (event.clientX - bounds.left - plotLeft) / (bounds.width - plotLeft - plotRight)
    choose(Math.max(0, Math.min(days.length - 1, Math.floor(fraction * days.length))))
  }

  return <canvas ref={ref} className="trend-plot" role="img" aria-label={title} onClick={select} />
}

function Readouts({ series, day, unit }) {
  return <dl className="chart-readouts">
    {series.map(([key, label], index) => <div key={key}>
      <dt><i className={'plot-key key-' + index} aria-hidden="true" />{label}</dt>
      <dd>{day[key]} <small>{unit}</small></dd>
    </div>)}
  </dl>
}

export function WorkbenchTrends({ activity, currency, open }) {
  const [trendDays, setTrendDays] = useState(7)
  const [date, setDate] = useState('')
  const days = useMemo(() => activity.slice(-trendDays), [activity, trendDays])
  const selected = days.findIndex(day => day.date === date)
  const index = selected < 0 ? days.length - 1 : selected
  const day = days[index]
  const dateOptions = Object.fromEntries(days.map(item => [item.date, item.date]))

  return <section className="workbench-section" aria-label="业务趋势">
    <div className="workbench-heading trend-heading">
      <h2>业务趋势</h2>
      <div className="trend-controls">
        <div className="finance-switch" role="group" aria-label="趋势范围">
          {[7, 30].map(length => <button type="button" key={length} aria-pressed={trendDays === length}
            onClick={() => setTrendDays(length)}>近 {length} 日</button>)}
        </div>
        <SelectField label="查看业务日" value={day.date} change={setDate} choices={dateOptions} />
      </div>
    </div>
    <div className="workbench-trends">
      <section className="panel trend-card">
        <div className="panel-head"><div><h2>仓库作业量</h2><p>按业务日统计单据张数</p></div></div>
        <TrendPlot days={days} series={countSeries} counts title="仓库作业量柱状图" selected={index} choose={value => setDate(days[value].date)} />
        <Readouts series={countSeries} day={day} unit="张" />
      </section>
      <section className="panel trend-card">
        <div className="panel-head"><div><h2>金额走势</h2><p>已计价净额，含冲销 · {currency}</p></div></div>
        <TrendPlot days={days} series={moneySeries} title="金额走势折线图" selected={index} choose={value => setDate(days[value].date)} />
        <Readouts series={moneySeries} day={day} unit={currency} />
        <div className="panel-foot"><Button icon={ArrowRight} onClick={() => open(day.date)}>查看当日明细</Button></div>
      </section>
    </div>
  </section>
}

export function ValuationChart({ stocked, unpriced }) {
  const priced = stocked - unpriced
  const draw = useCallback((context, width, height, color) => {
    const x = width / 2, y = height / 2
    const radius = Math.min(x, y) - 12
    const start = -Math.PI / 2
    let current = start
    context.lineWidth = 16
    for (const [value, shade] of [[priced, '--plot-shipment'], [unpriced, '--plot-other']]) {
      if (value === 0) continue
      const end = current + 2 * Math.PI * value / stocked
      context.beginPath()
      context.strokeStyle = color(shade)
      context.arc(x, y, radius, current, end)
      context.stroke()
      current = end
    }
  }, [stocked, priced, unpriced])
  const ref = useCanvas(draw)

  return <section className="panel valuation-card">
    <div className="panel-head"><h2>库存计价构成</h2></div>
    {stocked ? <div className="valuation-layout">
      <div className="valuation-ring">
        <canvas ref={ref} role="img" aria-label="库存计价构成环形图" />
        <div aria-hidden="true"><strong>{stocked}</strong><small>在库批次</small></div>
      </div>
      <dl className="chart-readouts valuation-readouts">
        <div><dt><i className="plot-key key-1" aria-hidden="true" />已计价</dt><dd>{priced} 批 <small>{formatPercent.format(priced / stocked)}</small></dd></div>
        <div><dt><i className="plot-key key-2" aria-hidden="true" />待补价</dt><dd>{unpriced} 批 <small>{formatPercent.format(unpriced / stocked)}</small></dd></div>
      </dl>
    </div> : <p className="panel-foot">暂无在库批次</p>}
  </section>
}
