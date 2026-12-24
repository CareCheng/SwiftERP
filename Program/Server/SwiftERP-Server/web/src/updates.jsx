import React, { useEffect, useRef, useState } from 'react'
import { CheckCircle2, ExternalLink, RefreshCw } from 'lucide-react'
import { api, bridge } from './api'
import { Button, Dialog, Notice, Picker } from './ui'

const running = state => ['preparing', 'maintenance'].includes(state)
const channels = [
  { value: 'stable', label: '稳定版', detail: '只检查正式发行' },
  { value: 'rc', label: '发布候选', detail: '检查候选版和正式发行' },
]

function UpdateControls({ channel, change, selectDisabled, checking, check }) {
  const selected = channels.find(item => item.value === channel)
  return <div className="update-controls">
    <Picker label="更新渠道" options={channels} selected={{ value: selected.value, label: selected.label }}
      choose={item => { if (item.value !== channel) change(item.value) }} disabled={selectDisabled} floating />
    <Button icon={RefreshCw} onClick={check} disabled={checking || selectDisabled}>
      {checking ? '正在检查…' : '检查更新'}
    </Button>
  </div>
}

export function ServerUpdate({ pendingConfiguration, settingsReady }) {
  const [status, setStatus] = useState(null)
  const [statusError, setStatusError] = useState(null)
  const [statusRetry, setStatusRetry] = useState(0)
  const [review, setReview] = useState(null)
  const [attempt, setAttempt] = useState(0)
  const [selectedChannel, setChannel] = useState(null)
  const [installing, setInstalling] = useState(false)
  const [installError, setInstallError] = useState(null)
  const [reconnecting, setReconnecting] = useState(false)
  const [confirm, setConfirm] = useState(false)
  const tracking = useRef(false)
  const version = status?.version
  const live = running(status?.state)
  const canCheck = Boolean(status?.state && /^v\d+\.\d+\.\d+(-rc\.\d+)?$/.test(version ?? ''))
  const channel = selectedChannel ?? (version?.includes('-rc.') ? 'rc' : 'stable')
  const result = review?.channel === channel && review.version === version && review.attempt === attempt ? review : null
  const plan = live ? null : result?.plan
  const canInstall = Boolean(plan?.id && status?.available && settingsReady && !pendingConfiguration && !statusError && !installing)

  useEffect(() => {
    let active = true
    let timer
    async function read() {
      let delay = 15_000
      const wasTracking = tracking.current
      try {
        const next = await api('/server/update')
        if (!active || (!wasTracking && tracking.current)) return
        setStatus(next)
        setStatusError(null)
        setReconnecting(false)
        if (running(next.state)) {
          tracking.current = true
          delay = 2_000
        } else if (tracking.current) {
          tracking.current = false
          if (next.state === 'complete') {
            window.location.reload()
            return
          }
          setAttempt(value => value + 1)
        }
      } catch (failure) {
        if (!active) return
        if (tracking.current && failure.status !== 401) {
          delay = 2_000
          setReconnecting(true)
        } else {
          setStatusError(failure)
        }
      }
      if (active) timer = setTimeout(read, delay)
    }
    read()
    return () => { active = false; clearTimeout(timer) }
  }, [live, statusRetry])

  useEffect(() => {
    if (!canCheck || live) return
    let active = true
    api('/server/update/check', { method: 'POST', body: { channel }, timeout: 40_000 })
      .then(plan => { if (active) setReview({ channel, version, attempt, plan }) })
      .catch(error => { if (active) setReview({ channel, version, attempt, error }) })
    return () => { active = false }
  }, [canCheck, version, live, channel, attempt])

  function check(nextChannel = channel) {
    setChannel(nextChannel)
    setAttempt(value => value + 1)
    setInstallError(null)
  }

  async function install() {
    if (!canInstall) return
    setInstalling(true)
    setInstallError(null)
    setConfirm(false)
    try {
      await api('/server/update', { method: 'POST', body: { id: plan.id } })
    } catch (failure) {
      if (failure.status) {
        setInstallError(failure)
        setInstalling(false)
        return
      }
    }
    tracking.current = true
    setStatus(previous => ({ ...previous, state: 'preparing', target: plan.latest }))
    setInstalling(false)
  }

  const versionLabel = version === 'dev' ? '开发构建' : version
  return <section className="settings-card update-card" aria-labelledby="server-update-title">
    <div className="settings-title">
      <span><RefreshCw size={19} aria-hidden="true" /></span><h2 id="server-update-title">软件更新</h2>
    </div>
    <div className="update-version">
      <span>当前版本</span>
      <strong className="numeric">{versionLabel || (statusError ? '读取失败' : '正在读取…')}</strong>
    </div>
    {statusError && <div className="settings-feedback"><Notice error={statusError} />
      <Button onClick={() => setStatusRetry(value => value + 1)}>重新读取版本</Button></div>}
    {status?.available === false && <p className="setting-hint">此构建仅支持手动安装，可从发行记录获取官方安装包。</p>}
    {status?.message && <p className="update-result" role="status">{status.message}</p>}
    {live && <p className="update-result" role="status">{reconnecting ? '正在等待服务重新连接…' : status.state === 'preparing'
      ? `正在校验 ${status.target} 的升级包…`
      : `正在维护 · 第 ${status.step || 1}/${status.total} 段升级`}</p>}
    {canCheck && !live && <>
      <UpdateControls channel={channel} change={check} check={() => check()} checking={!result} selectDisabled={installing} />
      {installing && <p className="setting-hint" role="status">正在提交更新…</p>}
      <Notice error={result?.error || installError} />
      {plan && <ServerUpdateResult plan={plan} available={status.available} pendingConfiguration={pendingConfiguration}
        canInstall={canInstall} confirm={() => setConfirm(true)} />}
    </>}
    {confirm && plan?.id && <Dialog title="确认更新服务端" close={() => setConfirm(false)} width={500}>
      <div className="dialog-body">
        <p>将从 <b>{plan.current}</b> 更新至 <b>{plan.latest}</b>。升级包通过校验后，服务会暂时停止业务写入。</p>
        {plan.route.length > 1 && <UpdateRoute route={plan.route} />}
      </div>
      <footer className="dialog-actions">
        <Button onClick={() => setConfirm(false)}>取消</Button>
        <Button tone="primary" icon={Download} onClick={install} disabled={!canInstall}>确认升级</Button>
      </footer>
    </Dialog>}
  </section>
}

function ServerUpdateResult({ plan, available, pendingConfiguration, canInstall, confirm }) {
  if (plan.current === plan.latest) return <div className="update-result up-to-date" role="status">
    <CheckCircle2 size={18} aria-hidden="true" /><strong>当前已是此渠道的最新版本</strong>
  </div>
  if (!plan.id && !plan.problem && available) {
    return <p className="update-result" role="status">此渠道的最新版本为 <b>{plan.latest}</b>，低于当前安装版本。</p>
  }
  return <div className="update-result">
    <strong>{plan.id ? '发现新版本' : '渠道最新版本'} <b className="numeric">{plan.latest}</b></strong>
    {plan.problem && <Notice error={plan.problem} />}
    <ReleaseNotes notes={plan.notes} />
    {plan.route.length > 1 && <UpdateRoute route={plan.route} />}
    {plan.id && pendingConfiguration && <p className="setting-hint">请先重启使已保存的配置生效，再应用更新。</p>}
    {plan.id && <Button tone="primary" icon={Download} disabled={!canInstall} onClick={confirm}>更新服务端</Button>}
  </div>
}

function UpdateRoute({ route }) {
  return <div className="update-route">
    <strong>升级顺序</strong>
    <ol>{route.map(step => <li key={step.version}><span className="numeric">{step.version}</span> <small>数据库结构 {step.schema}</small></li>)}</ol>
  </div>
}

function ReleaseNotes({ notes }) {
  return notes && <details className="update-notes"><summary>更新日志</summary><p className="release-notes">{notes}</p></details>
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
  const channel = selectedChannel ?? (result?.current.includes('-rc.') ? 'rc' : 'stable')
  return { result, error, busy, channel, check }
}

export function DesktopUpdate({ update }) {
  const { result, error, busy, channel, check } = update
  function change(nextChannel) {
    check(nextChannel)
  }
  return <section className="settings-card update-card desktop-release">
    <div className="settings-title"><span><RefreshCw size={19} aria-hidden="true" /></span><h2>桌面应用更新</h2></div>
    {result && <div className="update-version"><span>当前版本</span><strong className="numeric">{result.current}</strong></div>}
    <Notice error={error} />
    {result?.available === false && <p className="setting-hint">此构建仅支持手动安装，可从 GitHub Releases 获取官方安装包。</p>}
    <UpdateControls channel={channel} change={change} check={() => change(channel)} checking={busy} selectDisabled={busy} />
    {result?.available && !result.version && <div className="update-result up-to-date" role="status">
      <CheckCircle2 size={18} aria-hidden="true" /><strong>当前没有可安装的新版本</strong>
    </div>}
    {result?.version && <div className="update-result">
      <strong>发现新版本 <b className="numeric">{result.version}</b></strong>
      <ReleaseNotes notes={result.notes} />
      <a className="button primary" href={result.releaseUrl} target="_blank" rel="noreferrer">
        <ExternalLink size={17} aria-hidden="true" />打开发行页面
      </a>
      <p className="setting-hint">更新采用完整安装包。下载对应平台的 Release 安装包后退出应用并安装即可。</p>
    </div>}
  </section>
}
