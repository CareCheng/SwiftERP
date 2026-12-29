import React, { useEffect, useId, useState } from 'react'
import { ArrowUpRight, Box, Database, Github, Info, Radio, Save, Server, ShieldCheck, Tags } from 'lucide-react'
import { api } from './api'
import { ServerUpdate } from './updates'
import { Button, Field, Loading, Notice } from './ui'

const sections = [
  { key: 'network', label: '网络', icon: Radio, fields: ['origin', 'port'] },
  { key: 'storage', label: '存储', icon: Database, fields: ['databasePath', 'configPath'] },
  { key: 'session', label: '登录与离线', icon: ShieldCheck },
  { key: 'about', label: '关于', icon: Info },
]
const projectRepository = 'https://github.com/CareCheng/SwiftERP'

const toDraft = saved => ({ ...saved, port: String(saved.port) })

function changed(editor, field) {
  return String(editor.draft[field]).trim() !== String(editor.settings.saved[field])
}

function withSettings(editor, settings, savedFields = []) {
  const draft = toDraft(settings.saved)
  if (editor) for (const { fields = [] } of sections) {
    for (const field of fields) {
      if (!savedFields.includes(field) && changed(editor, field)) draft[field] = editor.draft[field]
    }
  }
  return { settings, draft }
}

export function ServerSettings({ onError }) {
  const id = useId()
  const [section, setSection] = useState('network')
  const [showAbout, setShowAbout] = useState(false)
  const [showSession, setShowSession] = useState(false)
  const [editor, setEditor] = useState(null)
  const [feedback, setFeedback] = useState(null)
  const [busy, setBusy] = useState(false)
  const [reload, setReload] = useState(0)
  const { settings, draft } = editor ?? {}
  const settingsError = feedback?.kind === 'read' ? feedback.error : null

  useEffect(() => {
    let active = true
    api('/server/settings').then(result => {
      if (active) setEditor(previous => withSettings(previous, result))
    }).catch(error => {
      if (!active) return
      setFeedback({ kind: 'read', error })
      onError(error)
    })
    return () => { active = false }
  }, [reload])

  function select(key) {
    setSection(key)
    if (key === 'about') setShowAbout(true)
    if (key === 'session') setShowSession(true)
  }

  function selectWithKey(event, index) {
    const count = sections.length
    const next = { ArrowLeft: (index + count - 1) % count, ArrowRight: (index + 1) % count, Home: 0, End: count - 1 }[event.key]
    if (next === undefined) return
    event.preventDefault()
    const key = sections[next].key
    select(key)
    document.getElementById(`${id}-tab-${key}`).focus()
  }

  function retryRead() {
    setFeedback(null)
    setReload(value => value + 1)
  }

  function update(field, value) {
    setFeedback(previous => previous?.kind === section && previous.error?.status !== 412 ? null : previous)
    setEditor(previous => ({ ...previous, draft: { ...previous.draft, [field]: value } }))
  }

  function restore(fields) {
    setFeedback(null)
    setEditor(previous => withSettings(previous, previous.settings, fields))
  }

  async function submit(event, key, fields) {
    event.preventDefault()
    if (!fields.some(field => changed(editor, field))) return
    const input = { ...toDraft(settings.saved) }
    for (const field of fields) input[field] = draft[field]
    const fail = error => setFeedback({ kind: key, error })
    if (!/^\d+$/.test(input.port) || Number(input.port) < 1 || Number(input.port) > 65535) {
      fail('端口须为 1–65535 的整数')
      return
    }
    if (input.origin.trim() && !parseSite(input.origin.trim())) {
      fail('请输入含协议的完整访问地址，例如 https://erp.example.com。')
      return
    }
    setFeedback(null)
    setBusy(true)
    try {
      const result = await api('/server/settings', {
        method: 'PUT', version: settings.version, body: { ...input, port: Number(input.port) },
      })
      setEditor(previous => withSettings(previous, result, fields))
      setFeedback({ kind: key })
    } catch (error) {
      fail(error)
      onError(error)
    } finally {
      setBusy(false)
    }
  }

  return <div className="server-settings">
    <div className="server-tabs glass" role="tablist" aria-label="服务端配置子页面">
      {sections.map(({ key, label, icon: Icon }, index) => <button type="button" key={key}
        id={`${id}-tab-${key}`} role="tab" aria-selected={section === key} aria-controls={`${id}-panel-${key}`}
        tabIndex={section === key ? 0 : -1} onClick={() => select(key)} onKeyDown={event => selectWithKey(event, index)}>
        <Icon size={17} aria-hidden="true" />{label}
      </button>)}
    </div>
    {['network', 'storage'].includes(section) && settings?.restartRequired && <div className="settings-warning" role="status">
      <strong>等待重启</strong><span>已保存的配置将在重启 SwiftERP 服务后生效。</span>
      {settings.saved.origin && settings.saved.origin !== settings.current.origin && <span>新访问地址 <b>{settings.saved.origin}</b></span>}
    </div>}
    {sections.map(({ key, fields }) => <section key={key} id={`${id}-panel-${key}`}
      role="tabpanel" aria-labelledby={`${id}-tab-${key}`} hidden={section !== key}>
      {key === 'session' ? showSession && <SessionPolicy onError={onError} /> : key === 'about' ? showAbout && <div className="server-layout">
        <ServerUpdate pendingConfiguration={settings?.restartRequired} settingsReady={Boolean(settings) && !settingsError} />
        <ProjectDetails />
      </div> : <>
        {settingsError && <div className="settings-feedback"><Notice error={settingsError} />
          <Button onClick={retryRead}>重新读取配置</Button></div>}
        {!draft && !settingsError && <Loading />}
        {draft && <div className="server-layout">
          <form className="settings-card server-draft" noValidate onSubmit={event => submit(event, key, fields)}>
            {key === 'network'
              ? <NetworkFields draft={draft} settings={settings} update={update} disabled={busy} />
              : <StorageFields draft={draft} managed={settings.managed} update={update} disabled={busy} />}
            {feedback?.kind === key && (feedback.error ? <div className="settings-feedback">
              <Notice error={feedback.error} />
              {feedback.error.status === 412 && <Button onClick={retryRead}>重新读取配置</Button>}
            </div> : !settings.restartRequired && <div className="success" role="status">配置已保存。</div>)}
            <footer className="server-form-footer">
              <div className="settings-actions">
                <Button onClick={() => restore(fields)} disabled={busy || !fields.some(field => changed(editor, field))}>恢复已保存值</Button>
                <Button type="submit" tone="primary" icon={Save}
                  disabled={busy || Boolean(settingsError) || !fields.some(field => changed(editor, field))}>{busy ? '正在保存…' : '保存配置'}</Button>
              </div>
            </footer>
          </form>
          <section className="settings-card">
            <SettingsTitle icon={Server}>当前运行配置</SettingsTitle>
            <dl className="server-current">
              {key === 'network' ? <>
                <div><dt>访问地址</dt><dd>{settings.origin}</dd></div>
                <div><dt>Passkey 域名</dt><dd>{settings.rpId || '未启用'}</dd></div>
                <div><dt>监听端口</dt><dd className="numeric">{settings.current.port}</dd></div>
              </> : <>
                <div><dt>数据库文件</dt><dd>{settings.current.databasePath}</dd></div>
                <div><dt>启动配置文件</dt><dd>{settings.current.configPath}</dd></div>
              </>}
            </dl>
          </section>
        </div>}
      </>}
    </section>)}
  </div>
}

function SettingsTitle({ icon: Icon, children }) {
  return <div className="settings-title"><span><Icon size={19} aria-hidden="true" /></span><h2>{children}</h2></div>
}

function NetworkFields({ draft, settings, update, disabled }) {
  const site = parseSite(draft.origin.trim())
  const domain = site?.protocol === 'https:' || site?.hostname === 'localhost' ? site.hostname : ''
  const domainChanges = settings.rpId && draft.origin.trim() !== settings.current.origin && domain !== settings.rpId
  return <>
    <SettingsTitle icon={Radio}>网络与 Passkey</SettingsTitle>
    <Field label="访问地址" value={draft.origin} change={value => update('origin', value)} inputMode="url"
      placeholder="https://erp.example.com" aria-describedby="server-origin-hint" disabled={disabled} />
    <p className="setting-hint" id="server-origin-hint">填写浏览器实际使用的 HTTPS 地址。Passkey 域名自动取自该地址。留空时使用本机地址。</p>
    {domainChanges && <p className="settings-warning">更换域名后，原 Passkey 仍绑定旧域名。启用两步验证的用户应先确认能用验证器或恢复码登录，再在新域名下添加 Passkey。</p>}
    <div className="server-port">
      <Field label="监听端口" value={draft.port} change={value => update('port', value)} inputMode="numeric" required disabled={disabled} />
    </div>
  </>
}

function StorageFields({ draft, managed, update, disabled }) {
  return <>
    <SettingsTitle icon={Database}>存储路径</SettingsTitle>
    <p className="setting-hint">以下路径位于服务端环境。</p>
    <Field label="数据库文件路径" value={draft.databasePath} change={value => update('databasePath', value)}
      aria-describedby="server-db-hint" required disabled={disabled || managed} />
    <p className="setting-hint" id="server-db-hint">{managed ? '数据库路径由启动器管理。' : '目标文件不存在时会创建新库。原库数据保留在原位置。'}</p>
    <Field label="配置文件路径" value={draft.configPath} change={value => update('configPath', value)}
      aria-describedby="server-config-hint" required disabled={disabled} />
    <p className="setting-hint" id="server-config-hint">更换位置时，请使用尚未被占用的 .json 文件名。</p>
  </>
}

function ProjectDetails() {
  return <section className="settings-card project-details" aria-labelledby="project-name">
    <div className="settings-title">
      <span><Box size={21} aria-hidden="true" /></span>
      <div><h2 id="project-name">SwiftERP</h2><p>Apache License 2.0</p></div>
    </div>
    <p>SwiftERP 是自托管的开源 ERP，用于管理商品、处理仓库出入库和供应商结算。Web、桌面和手机共用同一服务端。</p>
    <div className="project-links">
      <a href={projectRepository} target="_blank" rel="noreferrer"><Github size={18} aria-hidden="true" />
        <span><strong>GitHub 源码</strong><small>CareCheng/SwiftERP</small></span><ArrowUpRight size={16} aria-hidden="true" /></a>
      <a href={`${projectRepository}/releases`} target="_blank" rel="noreferrer"><Tags size={18} aria-hidden="true" />
        <span><strong>发行记录</strong><small>版本说明与安装包</small></span><ArrowUpRight size={16} aria-hidden="true" /></a>
    </div>
  </section>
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

const sessionFields = [
  ['accessMinutes', '访问凭据有效期（分钟）', 720],
  ['idleDays', '连续未使用期限（天）', 365],
  ['offlineHours', '离线工作区授权期限（小时）', 8760],
]

function SessionPolicy({ onError }) {
  const [current, setCurrent] = useState(null)
  const [draft, setDraft] = useState({})
  const [message, setMessage] = useState(null)
  const [busy, setBusy] = useState(false)
  const [reload, setReload] = useState(0)

  function accept(policy) {
    setCurrent(policy)
    setDraft(Object.fromEntries(sessionFields.map(([key]) => [key, String(policy[key])])))
  }

  useEffect(() => {
    let active = true
    api('/server/session-policy').then(policy => {
      if (active) accept(policy)
    }).catch(error => {
      if (active) { setMessage(error); onError(error) }
    })
    return () => { active = false }
  }, [reload])

  const changed = current && sessionFields.some(([key]) => draft[key] !== String(current[key]))
  async function save(event) {
    event.preventDefault()
    if (!changed || busy) return
    if (sessionFields.some(([key, , max]) => !/^\d+$/.test(draft[key]) || Number(draft[key]) < 1 || Number(draft[key]) > max)
        || Number(draft.offlineHours) > Number(draft.idleDays) * 24) {
      setMessage('请输入范围内的整数，离线授权期限须在未使用期限内。')
      return
    }
    setBusy(true)
    setMessage(null)
    try {
      accept(await api('/server/session-policy', {
        method: 'PUT', version: current.version,
        body: Object.fromEntries(sessionFields.map(([key]) => [key, Number(draft[key])])),
      }))
      setMessage(true)
    } catch (error) {
      setMessage(error)
      onError(error)
    } finally {
      setBusy(false)
    }
  }

  return <div className="server-layout">
    <form className="settings-card server-draft" onSubmit={save}>
      <SettingsTitle icon={ShieldCheck}>客户端登录时效</SettingsTitle>
      {!current && !message && <Loading />}
      {current && sessionFields.map(([key, label, max]) => <Field key={key} label={label}
        type="number" min="1" max={max} step="1" value={draft[key]} disabled={busy}
        change={value => setDraft({ ...draft, [key]: value })} />)}
      <p className="muted">设备会话在联网时自动续期。已离线的设备在下次验证时取得新的离线授权期限。</p>
      {message === true ? <div className="success" role="status">登录配置已保存。</div> : message && <Notice error={message} />}
      {(!current && message || message?.status === 412) && <Button onClick={() => { setMessage(null); setReload(n => n + 1) }}>重新读取配置</Button>}
      {current && <footer className="server-form-footer"><div className="settings-actions">
        <Button disabled={!changed || busy} onClick={() => { accept(current); setMessage(null) }}>恢复已保存值</Button>
        <Button type="submit" tone="primary" icon={Save} disabled={!changed || busy}>{busy ? '正在保存…' : '保存配置'}</Button>
      </div></footer>}
    </form>
  </div>
}
