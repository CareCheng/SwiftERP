import React, { useEffect, useRef, useState } from 'react'
import { api, bridge } from './api'
import { Button, Notice } from './ui'

const running = state => ['preparing', 'maintenance'].includes(state)

export function ServerUpdate({ pendingConfiguration }) {
  const [status, setStatus] = useState(null)
  const [plan, setPlan] = useState(null)
  const [selectedChannel, setChannel] = useState(null)
  const [busy, setBusy] = useState(false)
  const [offline, setOffline] = useState(false)
  const [error, setError] = useState(null)
  const [confirm, setConfirm] = useState(false)
  const tracking = useRef(false)
  const live = running(status?.state)
  const canCheck = status?.version?.startsWith('v')
  const channel = selectedChannel ?? (status?.version?.includes('-rc.') ? 'rc' : 'stable')

  useEffect(() => {
    let active = true
    let timer
    async function read() {
      let delay = 15_000
      try {
        const next = await api('/server/update')
        if (!active) return
        setStatus(next)
        setOffline(false)
        if (running(next.state)) {
          tracking.current = true
          delay = 2_000
        } else if (tracking.current) {
          tracking.current = false
          setPlan(null)
          if (next.state === 'complete') {
            window.location.reload()
            return
          }
        }
      } catch (failure) {
        if (!active) return
        if (tracking.current && failure.status !== 401) {
          delay = 2_000
          setOffline(true)
        } else {
          setError(failure)
        }
      }
      if (active) timer = setTimeout(read, delay)
    }
    read()
    return () => { active = false; clearTimeout(timer) }
  }, [live])

  useEffect(() => {
    if (!canCheck || live) return
    let active = true
    api('/server/update/check', { method: 'POST', body: { channel } })
      .then(value => { if (active) setPlan(value) })
      .catch(() => {})
    return () => { active = false }
  }, [canCheck, live, channel])

  async function check() {
    setBusy(true)
    setError(null)
    setPlan(null)
    setConfirm(false)
    try {
      setPlan(await api('/server/update/check', { method: 'POST', body: { channel } }))
    } catch (failure) {
      setError(failure)
    } finally {
      setBusy(false)
    }
  }

  async function install() {
    setBusy(true)
    setError(null)
    setConfirm(false)
    tracking.current = true
    try {
      await api('/server/update', { method: 'POST', body: { id: plan.id } })
      setStatus({ ...status, state: 'preparing', target: plan.latest })
    } catch (failure) {
      if (failure.status) {
        tracking.current = false
        setError(failure)
      } else {
        setStatus({ ...status, state: 'preparing', target: plan.latest })
      }
    } finally {
      setBusy(false)
    }
  }

  return <section className="settings-card release-settings">
    <h2>服务端更新</h2>
    {status?.version && <p>当前版本 {status.version}</p>}
    <Notice error={error} />
    {status?.available === false && <p>此构建暂不支持网页内安装更新。请从 GitHub Releases 获取官方发行包。</p>}
    {status?.message && <p role="status">{status.message}</p>}
    {live && <p role="status">{offline ? '正在等待服务重新连接…' : status.state === 'preparing'
      ? `正在校验 ${status.target} 的升级包…`
      : `维护中 · ${status.version} · 第 ${status.step || 1}/${status.total} 段`}</p>}
    {canCheck && !live && <>
      <div className="settings-actions">
        <label>渠道 <select value={channel} disabled={busy} onChange={event => {
          setChannel(event.target.value); setPlan(null); setConfirm(false)
        }}><option value="stable">稳定版</option><option value="rc">发布候选</option></select></label>
        <Button onClick={check} disabled={busy}>{busy ? '正在检查…' : '检查更新'}</Button>
      </div>
      {plan && <ReleaseNotes version={plan.latest} notes={plan.latest !== plan.current ? plan.notes : ''} />}
      {plan?.problem && <Notice error={plan.problem} />}
      {plan?.id && <>
        <p>升级路线 {plan.current} → {plan.route.map(step => `${step.version}（结构 ${step.schema}）`).join(' → ')}</p>
        {pendingConfiguration && <p className="settings-warning">请先重启应用已保存的配置，再执行升级。</p>}
        {confirm ? <div>
          <p>升级包通过校验后将暂时停止业务写入。多个中间版本会自动依序完成。</p>
          <div className="settings-actions">
            <Button onClick={() => setConfirm(false)}>取消</Button>
            <Button tone="primary" onClick={install} disabled={busy || pendingConfiguration}>确认升级</Button>
          </div>
        </div> : <Button tone="primary" onClick={() => setConfirm(true)} disabled={busy || pendingConfiguration}>更新服务端</Button>}
      </>}
    </>}
  </section>
}

function ReleaseNotes({ version, notes }) {
  return <div>
    <p>渠道版本 {version}</p>
    {notes && <details><summary>更新日志</summary><p className="release-notes">{notes}</p></details>}
  </div>
}

export function useDesktopUpdate(enabled) {
  const [result, setResult] = useState(null)
  const [error, setError] = useState(null)
  const [busy, setBusy] = useState(false)
  const [selectedChannel, setChannel] = useState(null)
  const selected = useRef(null)
  async function check(nextChannel, showError = true) {
    selected.current = nextChannel
    setChannel(nextChannel)
    setBusy(true)
    setResult(null)
    setError(null)
    try {
      const input = nextChannel === null ? {} : { candidate: nextChannel === 'rc' }
      setResult(await bridge('desktop_update_check', input))
    } catch (failure) {
      if (showError) setError(failure)
    } finally {
      setBusy(false)
    }
  }
  useEffect(() => {
    if (!enabled) return
    check(null, false)
    const timer = setInterval(() => check(selected.current, false), 6 * 60 * 60 * 1000)
    return () => clearInterval(timer)
  }, [enabled])
  async function install() {
    if (!result?.version) return
    setBusy(true)
    setError(null)
    try {
      await bridge('desktop_update_install', { version: result.version })
    } catch (failure) {
      setError(failure)
      setBusy(false)
    }
  }
  const channel = selectedChannel ?? (result?.current.includes('-rc.') ? 'rc' : 'stable')
  return { result, error, busy, channel, check, install }
}

export function DesktopUpdate({ update }) {
  const [confirm, setConfirm] = useState(false)
  const { result, error, busy, channel, check, install } = update
  return <section className="settings-card release-settings">
    <h2>桌面应用更新</h2>
    {result && <p>当前版本 {result.current}</p>}
    <Notice error={error} />
    {result?.available === false && <p>此构建暂不支持应用内安装更新。请从 GitHub Releases 获取官方发行包。</p>}
    <div className="settings-actions">
      <label>渠道 <select value={channel} disabled={busy} onChange={event => {
        setConfirm(false); check(event.target.value)
      }}><option value="stable">稳定版</option><option value="rc">发布候选</option></select></label>
      <Button onClick={() => check(channel)} disabled={busy}>{busy ? '正在处理…' : '检查更新'}</Button>
    </div>
    {result?.available && !result.version && <p role="status">没有可安装的新版本。</p>}
    {result?.version && <>
      <ReleaseNotes version={result.version} notes={result.notes} />
      <Button tone="primary" disabled={busy} onClick={() => {
        if (!confirm) setConfirm(true)
        else install()
      }}>{confirm ? '确认安装并重启' : '安装更新'}</Button>
    </>}
  </section>
}
