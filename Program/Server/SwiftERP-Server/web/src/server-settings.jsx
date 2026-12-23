import React, { useEffect, useState } from 'react'
import { Database, Radio, Save, Server } from 'lucide-react'
import { api } from './api'
import { ServerUpdate } from './updates'
import { Button, Field, Loading, Notice } from './ui'

export function ServerSettings({ onError }) {
  const [settings, setSettings] = useState(null)
  const [draft, setDraft] = useState(null)
  const [error, setError] = useState(null)
  const [busy, setBusy] = useState(false)
  const [saved, setSaved] = useState(false)
  const [reload, setReload] = useState(0)
  useEffect(() => {
    let active = true
    api('/server/settings').then(result => {
      if (!active) return
      setSettings(result)
      setDraft({ ...result.saved, port: String(result.saved.port) })
      setError(null)
    }).catch(error => {
      if (!active) return
      setError(error)
      onError(error)
    })
    return () => { active = false }
  }, [reload])

  const update = (field, value) => {
    setSaved(false)
    setDraft(previous => ({ ...previous, [field]: value }))
  }
  const same = (value, other) => String(value.port) === String(other.port) && value.origin.trim() === other.origin &&
    value.databasePath === other.databasePath && value.configPath === other.configPath
  const dirty = draft && !same(draft, settings.saved)
  const site = parseSite(draft?.origin.trim())
  const pendingDomain = site?.protocol === 'https:' || site?.hostname === 'localhost' ? site.hostname : ''
  const domainChanges = settings?.rpId && draft?.origin.trim() !== settings.current.origin && pendingDomain !== settings.rpId

  async function submit(event) {
    event.preventDefault()
    if (!dirty) return
    if (!/^\d+$/.test(draft.port) || Number(draft.port) < 1 || Number(draft.port) > 65535) {
      setError('端口须为 1–65535 的整数')
      return
    }
    if (draft.origin.trim() && !site) {
      setError('请输入含协议的完整访问地址，例如 https://erp.example.com。')
      return
    }
    setError(null)
    setBusy(true)
    try {
      const result = await api('/server/settings', {
        method: 'PUT', version: settings.version, body: { ...draft, port: Number(draft.port) },
      })
      setSettings(result)
      setDraft({ ...result.saved, port: String(result.saved.port) })
      setSaved(true)
    } catch (error) {
      setError(error)
      onError(error)
    } finally {
      setBusy(false)
    }
  }

  return <div className="server-settings">
    <div className="settings-feedback">
      <Notice error={error} />
      {(!draft || error?.status === 412) && error &&
        <Button onClick={() => { setError(null); setReload(value => value + 1) }}>重新读取</Button>}
      {!draft && !error && <Loading />}
      {settings?.restartRequired
        ? <div className="settings-warning" role="status"><strong>等待重启</strong>已保存的配置将在重启 SwiftERP 服务后生效。
          {settings.saved.origin && settings.saved.origin !== settings.current.origin && <span>新访问地址 <b>{settings.saved.origin}</b></span>}</div>
        : saved && <div className="success" role="status">配置已保存。</div>}
    </div>
    {settings && <ServerUpdate pendingConfiguration={settings.restartRequired} />}
    {draft && <div className="server-layout">
      <form className="settings-card server-draft" noValidate onSubmit={submit}>
        <div className="settings-title">
          <span><Radio size={19} aria-hidden="true" /></span>
          <div><h2>网络与 Passkey</h2><p>各端通过同一访问地址连接 SwiftERP。</p></div>
        </div>
        <Field label="访问地址" value={draft.origin} change={value => update('origin', value)} inputMode="url"
          placeholder="https://erp.example.com" aria-describedby="server-origin-hint" disabled={busy} />
        <p className="setting-hint" id="server-origin-hint">填写浏览器实际使用的 HTTPS 地址。Passkey 域名自动取自该地址。留空时使用本机地址。</p>
        {domainChanges && <p className="settings-warning">更换域名后，原 Passkey 仍绑定旧域名。启用两步验证的用户应先确认能用验证器或恢复码登录，再在新域名下添加 Passkey。</p>}
        <div className="server-port">
          <Field label="监听端口" value={draft.port} change={value => update('port', value)} inputMode="numeric" required disabled={busy} />
        </div>
        <div className="settings-title server-storage-title">
          <span><Database size={19} aria-hidden="true" /></span>
          <div><h2>存储</h2><p>路径均相对于服务端环境。</p></div>
        </div>
        <Field label="数据库文件路径" value={draft.databasePath} change={value => update('databasePath', value)}
          aria-describedby="server-db-hint" required disabled={busy || settings.managed} />
        <p className="setting-hint" id="server-db-hint">{settings.managed ? '启动器管理当前数据库。' : '目标文件不存在时会创建新库。原库数据保留在原位置。'}</p>
        <Field label="配置文件路径" value={draft.configPath} change={value => update('configPath', value)}
          aria-describedby="server-config-hint" required disabled={busy} />
        <p className="setting-hint" id="server-config-hint">更换位置时，请使用尚未被占用的 .json 文件名。</p>
        <footer className="server-form-footer">
          <p className="setting-hint">变更在服务重启后生效。</p>
          <div className="settings-actions">
            <Button onClick={() => {
              setDraft({ ...settings.saved, port: String(settings.saved.port) })
              setSaved(false); setError(null)
            }} disabled={!dirty || busy}>恢复已保存值</Button>
            <Button type="submit" tone="primary" icon={Save} disabled={!dirty || busy}>{busy ? '正在保存…' : '保存配置'}</Button>
          </div>
        </footer>
      </form>
      <section className="settings-card server-runtime">
        <div className="settings-title">
          <span><Server size={19} aria-hidden="true" /></span>
          <div><h2>当前运行配置</h2><p>此服务正在使用的地址、端口和文件。</p></div>
        </div>
        <dl className="server-current">
          <div><dt>访问地址</dt><dd>{settings.origin}</dd></div>
          <div><dt>Passkey 域名</dt><dd>{settings.rpId || '未启用'}</dd></div>
          <div><dt>监听端口</dt><dd className="numeric">{settings.current.port}</dd></div>
          <div><dt>数据库文件</dt><dd>{settings.current.databasePath}</dd></div>
          <div><dt>启动配置文件</dt><dd>{settings.current.configPath}</dd></div>
        </dl>
      </section>
    </div>}
  </div>
}

function parseSite(value) {
  if (!value) return null
  try {
    const site = new URL(value)
    return ['http:', 'https:'].includes(site.protocol) && site.hostname && !site.username && !site.password &&
      site.pathname === '/' && !value.includes('?') && !value.includes('#') ? site : null
  } catch {
    return null
  }
}
