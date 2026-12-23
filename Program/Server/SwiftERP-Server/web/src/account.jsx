import React, { useEffect, useRef, useState } from 'react'
import { ChevronRight, KeyRound, LockKeyhole, ShieldCheck, Smartphone, Trash2 } from 'lucide-react'
import QRCode from 'qrcode'
import { api, desktop, bridge, newRequestKey } from './api'
import { Button, Dialog, Field, Loading, Notice, Toggle, roleNames } from './ui'

const methodLabels = { totp: '验证器验证码', recovery: '恢复码', passkey: 'Passkey' }
const post = (path, body) => api(path, { method: 'POST', body })
const from64 = value => Uint8Array.from(atob(value.replaceAll('-', '+').replaceAll('_', '/')), c => c.charCodeAt(0))
const to64 = bytes => btoa(String.fromCharCode(...new Uint8Array(bytes))).replaceAll('+', '-').replaceAll('/', '_').replace(/=+$/, '')

async function browserCredential(result) {
  if (!window.PublicKeyCredential || !navigator.credentials) throw new Error('此浏览器无法使用 Passkey')
  const { publicKey, mode } = result
  const create = mode === 'register'
  publicKey.challenge = from64(publicKey.challenge)
  if (create) {
    publicKey.user.id = from64(publicKey.user.id)
    publicKey.excludeCredentials = publicKey.excludeCredentials?.map(item => ({ ...item, id: from64(item.id) }))
  } else publicKey.allowCredentials = publicKey.allowCredentials?.map(item => ({ ...item, id: from64(item.id) }))
  const credential = await (create ? navigator.credentials.create({ publicKey }) : navigator.credentials.get({ publicKey }))
  if (!credential) throw new Error('已取消 Passkey 验证')
  if (credential.toJSON) return credential.toJSON()
  const response = credential.response
  return {
    id: credential.id, rawId: to64(credential.rawId), type: credential.type,
    clientExtensionResults: credential.getClientExtensionResults(),
    response: create ? {
      clientDataJSON: to64(response.clientDataJSON), attestationObject: to64(response.attestationObject), transports: response.getTransports?.() ?? [],
    } : {
      clientDataJSON: to64(response.clientDataJSON), authenticatorData: to64(response.authenticatorData),
      signature: to64(response.signature), userHandle: response.userHandle ? to64(response.userHandle) : null,
    },
  }
}

export async function passkey(mode, options = {}) {
  const client = desktop ? 'app' : 'web'
  if (desktop && !options.bridged && await bridge('native_passkey_available')) {
    const result = await post('/passkeys/start', { mode, client, attempt: options.attempt, label: options.label })
    const credential = await bridge('native_passkey', { mode, options: result.publicKey })
    if (credential) return post('/passkeys/finish', { attempt: result.attempt, credential, client })
  }
  if (desktop) {
    const verifier = newRequestKey() + newRequestKey().slice(0, 24)
    const hash = await crypto.subtle.digest('SHA-256', new TextEncoder().encode(verifier))
    const proof = Array.from(new Uint8Array(hash), n => n.toString(16).padStart(2, '0')).join('')
    const { ticket } = await post('/passkeys/bridge', { mode, proof, attempt: options.attempt, label: options.label })
    await bridge('open_passkey_browser', { ticket })
    for (let i = 0; i < 145 && !options.signal?.aborted; i++) {
      await new Promise(resolve => setTimeout(resolve, 1600))
      if (options.signal?.aborted) throw new Error('已取消浏览器验证')
      const result = await post('/passkeys/bridge/result', { ticket, verifier })
      if (!result?.pending) return result
    }
    throw new Error('浏览器验证已取消或超时')
  }
  const result = await post('/passkeys/start', { mode, client, attempt: options.attempt, label: options.label })
  return post('/passkeys/finish', { attempt: result.attempt, credential: await browserCredential(result), client })
}

export function PasskeyBrowser() {
  const [ticket, setTicket] = useState(() => new URLSearchParams(window.location.hash.slice(1)).get('ticket') || '')
  const [error, setError] = useState(null)
  const [busy, setBusy] = useState(false)
  const [done, setDone] = useState(false)
  useEffect(() => {
    function load() {
      if (!window.location.hash) return
      setTicket(new URLSearchParams(window.location.hash.slice(1)).get('ticket') || '')
      setDone(false)
      setError(null)
      window.history.replaceState(null, '', window.location.pathname)
    }
    load()
    window.addEventListener('hashchange', load)
    return () => window.removeEventListener('hashchange', load)
  }, [])
  async function verify() {
    setBusy(true)
    setError(null)
    try {
      const result = await post('/passkeys/start', { bridge: ticket, client: 'web' })
      await post('/passkeys/finish', { attempt: result.attempt, credential: await browserCredential(result), client: 'web' })
      setDone(true)
    } catch (error) { setError(error) }
    finally { setBusy(false) }
  }
  return <main className="center"><div className="auth-card">
    <h1>SwiftERP · Passkey</h1>
    <Notice error={error} />
    {done ? <p role="status">验证完成，可以返回 SwiftERP 应用。</p> :
      ticket ? <Button tone="primary" icon={KeyRound} onClick={verify} disabled={busy}>继续使用 Passkey</Button> :
        <p>请从 SwiftERP 应用发起验证。</p>}
  </div></main>
}

export function VerificationChoice({ methods, method, setMethod, code, setCode }) {
  return <>
    <label className="field"><span>验证方式</span><select value={method} onChange={e => { setMethod(e.target.value); setCode('') }}>
      {methods.map(value => <option value={value} key={value}>{methodLabels[value]}</option>)}
    </select></label>
    {method !== 'passkey' && <Field label={methodLabels[method] || '验证码'} value={code} change={setCode}
      inputMode={method === 'totp' ? 'numeric' : 'text'} autoComplete="one-time-code" />}
  </>
}

const securityMethods = [
  { id: 'totp', title: '验证器', icon: Smartphone },
  { id: 'passkey', title: 'Passkey', icon: KeyRound },
]

export function AccountDialog({ identity, close, changed, expired }) {
  const [profile, setProfile] = useState(null)
  const [securityView, setSecurityView] = useState(false)
  const [securityMethod, setSecurityMethod] = useState('totp')
  const [name, setName] = useState('')
  const [username, setUsername] = useState('')
  const [newPassword, setNewPassword] = useState('')
  const [password, setPassword] = useState('')
  const [label, setLabel] = useState('')
  const [method, setMethod] = useState('totp')
  const [code, setCode] = useState('')
  const [bindingCode, setBindingCode] = useState('')
  const [enrollment, setEnrollment] = useState(null)
  const [recovery, setRecovery] = useState([])
  const [pending, setPending] = useState(null)
  const [browserFallback, setBrowserFallback] = useState(false)
  const [browserWait, setBrowserWait] = useState(null)
  const [qr, setQR] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState(null)
  const [notice, setNotice] = useState('')
  const body = useRef(null)
  const verificationHeading = useRef(null)

  async function reload(reset = false) {
    const next = await api('/account')
    setProfile(next)
    if (reset) { setName(next.user.name); setUsername(next.user.username) }
  }

  useEffect(() => {
    let current = true
    api('/account').then(next => {
      if (!current) return
      setProfile(next); setName(next.user.name); setUsername(next.user.username)
    }).catch(failure => { if (current) { setError(failure); expired(failure) } })
    return () => { current = false }
  }, [])
  useEffect(() => {
    let active = true
    setQR('')
    if (enrollment) QRCode.toDataURL(enrollment.uri, { width: 186, margin: 2 }).then(value => { if (active) setQR(value) }).catch(() => {})
    return () => { active = false }
  }, [enrollment])
  useEffect(() => {
    body.current.scrollTop = 0
    if (pending) verificationHeading.current?.focus()
  }, [securityView, !!pending])

  async function run(action, success = '', verifyFirst = true) {
    setBusy(true); setError(null); setNotice('')
    try { await action(); if (success) setNotice(success) }
    catch (failure) {
      if (verifyFirst && failure.code === 'verification_required') setPending({ action, success })
      else { setError(failure); expired(failure) }
    } finally { setBusy(false) }
  }
  const activate = (action, details = {}) => run(async () => {
    const result = await post('/account/security', { action, ...details })
    if (result.recoveryCodes) setRecovery(result.recoveryCodes)
    else if (action === 'mfa' && details.enabled === false) setRecovery([])
    await reload()
  }, '安全设置已保存')

  async function prompt(mode, parameters = {}) {
    const controller = new AbortController()
    setBrowserWait(controller)
    try { return await passkey(mode, { ...parameters, bridged: browserFallback, signal: controller.signal }) }
    finally { setBrowserWait(null) }
  }

  function verify(withPasskey = false) {
    run(async () => {
      if (withPasskey || verificationMethod === 'passkey') await prompt('reauth')
      else await post('/account/verify', { password, method: verificationMethod, code })
      const operation = pending
      clearVerification()
      try { await operation.action(); setNotice(operation.success) }
      catch (failure) {
        if (failure.code === 'verification_required') setPending(operation)
        else { setError(failure); expired(failure) }
      }
    }, '', false)
  }
  function clearVerification() {
    setPending(null); setPassword(''); setCode(''); setError(null)
  }
  const save = passwordOnly => run(async () => {
    const values = passwordOnly ?
      { name: profile.user.name, username: profile.user.username, password: newPassword } :
      { name, username }
    const updated = await api('/account', { method: 'PUT', version: profile.user.version, body: values })
    changed(updated)
    if (passwordOnly) setNewPassword('')
    await reload(!passwordOnly)
  }, passwordOnly ? '密码已更新' : '账户资料已保存')
  const addPasskey = () => run(async () => {
    await prompt('register', { label })
    setLabel(''); await reload()
  }, 'Passkey 已添加')
  const usableKeys = profile?.passkeys.filter(item => item.usable).length || 0
  const methods = profile ? [...(profile.totp ? ['totp'] : []), ...(usableKeys ? ['passkey'] : []), ...(profile.recoveryRemaining ? ['recovery'] : [])] : []
  const verificationMethod = profile?.mfa ? (methods.includes(method) ? method : methods[0]) : ''
  const user = profile?.user || identity
  const dirty = profile && (name.trim() !== user.name || username.trim() !== user.username)
  const canEnable = profile && (profile.totp || usableKeys > 0)
  const openSecurity = () => {
    setSecurityMethod(!profile.totp && usableKeys > 0 ? 'passkey' : 'totp')
    setSecurityView(true); setError(null); setNotice('')
  }

  return <Dialog title={securityView ? '两步验证与 Passkey' : '我的账户'} close={close} locked={busy} width={640}
    back={securityView && !pending ? { label: '返回账户资料', action: () => { setSecurityView(false); setError(null); setNotice('') } } : null}>
    {!pending && !securityView && <div className="account-header">
      <div className="account-overview">
        <span className="avatar" aria-hidden="true">{Array.from(user.name)[0] || '·'}</span>
        <div><strong>{user.name}</strong><small>{user.username} · {roleNames[user.role]}</small></div>
      </div>
    </div>}
    <div className="dialog-body account-settings" ref={body}>
      <Notice error={error} />
      {error?.status === 412 && <Button onClick={() => run(() => reload(true))} disabled={busy}>重新读取账户资料</Button>}
      {notice && <div className="success" role="status">{notice}</div>}
      {!profile && (error ? <Button onClick={() => run(() => reload(true))} disabled={busy}>重试</Button> : <Loading />)}
      {pending ? <section className="settings-card">
        <h3 ref={verificationHeading} tabIndex={-1}>验证身份</h3>
        <p className="setting-hint">验证后将继续执行刚才的操作。</p>
        <form className="settings-stack" onSubmit={event => { event.preventDefault(); verify() }}>
          {profile.mfa && <VerificationChoice methods={methods} method={verificationMethod || ''}
            setMethod={setMethod} code={code} setCode={setCode} />}
          {verificationMethod !== 'passkey' &&
            <Field label="当前密码" type="password" value={password} change={setPassword} autoComplete="current-password" disabled={busy} required />}
          <div className="settings-actions">
            <Button onClick={clearVerification} disabled={busy}>返回</Button>
            {!profile.mfa && usableKeys > 0 &&
              <Button onClick={() => verify(true)} disabled={busy}>用 Passkey 验证</Button>}
            <Button tone="primary" type="submit" disabled={busy || (verificationMethod !== 'passkey' && (!password || (profile.mfa && !code)))}>
              验证并继续
            </Button>
          </div>
        </form>
      </section> : profile && !securityView ? <>
        <button className="settings-card security-entry" type="button" onClick={openSecurity} disabled={busy}>
          <span className="security-icon"><ShieldCheck size={19} aria-hidden="true" /></span>
          <span><strong>两步验证与 Passkey</strong><small>两步验证{profile.mfa ? '已开启' : '已关闭'} · {usableKeys} 个可用 Passkey</small></span>
          <ChevronRight size={17} aria-hidden="true" />
        </button>
        <form className="settings-card" onSubmit={event => { event.preventDefault(); save(false) }}>
          <h3>账户资料</h3>
          <div className="settings-two">
            <Field label="显示名称" value={name} change={setName} disabled={busy} required />
            <Field label="用户" value={username} change={setUsername} autoComplete="username" disabled={busy} required />
          </div>
          <div className="settings-actions">
            <Button type="submit" tone="primary" disabled={busy || !dirty || !name.trim() || !username.trim()}>保存资料</Button>
          </div>
        </form>
        <form className="settings-card" onSubmit={event => { event.preventDefault(); save(true) }}>
          <div className="settings-heading"><h3>修改密码</h3><LockKeyhole size={17} aria-hidden="true" /></div>
          <Field label="新密码" type="password" value={newPassword} change={setNewPassword} autoComplete="new-password" placeholder="至少 12 字节" disabled={busy} />
          <div className="settings-actions"><Button type="submit" tone="primary" disabled={busy || !newPassword}>更新密码</Button></div>
        </form>
      </> : profile && <>
        <section className="settings-card">
          <Toggle label="两步验证" checked={profile.mfa} change={enabled => activate('mfa', { enabled })} disabled={busy || (!canEnable && !profile.mfa)} />
          <p className="setting-hint">{canEnable || profile.mfa ? '用密码登录后须再验证一次。Passkey 也可直接登录。' : '先绑定验证器或添加 Passkey，再开启两步验证。'}</p>
          {recovery.length > 0 && <div className="settings-inset" role="status"><p>请保存恢复码，每枚只能使用一次。</p>
            <ul className="recovery-codes">{recovery.map(value => <li key={value}><code>{value}</code></li>)}</ul>
          </div>}
        </section>
        <div className="account-segments" role="group" aria-label="验证方式">
          {securityMethods.map(({ id, title, icon }) => <Button key={id} icon={icon} aria-pressed={securityMethod === id}
            onClick={() => setSecurityMethod(id)} disabled={busy}>{title}</Button>)}
        </div>
        <section className="settings-card" hidden={securityMethod !== 'totp'}>
          <div className="settings-heading"><h3>验证器验证码</h3><span className="setting-state">{profile.totp ? '已绑定' : '未绑定'}</span></div>
          <div className="setting-row">
            <p className="setting-hint">使用验证器 App 生成动态验证码。</p>
            <div className="settings-actions">
              <Button onClick={() => run(async () => {
                setEnrollment(await post('/account/totp', {})); setBindingCode('')
              })} disabled={busy || Boolean(enrollment)}>{profile.totp ? '更换验证器' : '绑定验证器'}</Button>
              {profile.totp && <Button onClick={() => activate('totp.remove')} disabled={busy || Boolean(enrollment)}>移除</Button>}
            </div>
          </div>
          {enrollment && <form className="settings-inset" onSubmit={event => {
            event.preventDefault()
            run(async () => {
              await post('/account/totp', { attempt: enrollment.attempt, code: bindingCode })
              setEnrollment(null); setBindingCode(''); await reload()
            }, '验证器已绑定')
          }}>
            <p>用验证器 App 扫码，或手动输入密钥。</p>
            {qr && <img src={qr} alt="验证器绑定二维码" width={186} height={186} />}
            <p><code>{enrollment.secret}</code></p>
            <Field label="新验证器的验证码" value={bindingCode} change={setBindingCode} inputMode="numeric" disabled={busy} />
            <div className="settings-actions">
              <Button onClick={() => { setEnrollment(null); setBindingCode('') }} disabled={busy}>取消绑定</Button>
              <Button type="submit" tone="primary" disabled={busy || !bindingCode}>确认绑定</Button>
            </div>
          </form>}
        </section>
        <section className="settings-card" hidden={securityMethod !== 'passkey'}>
          <div className="settings-heading"><h3>通行密钥</h3><span className="setting-state">{usableKeys} 个可用</span></div>
          {profile.passkeyAvailable && <p className="setting-hint">登录域名 <b>{profile.rpId}</b></p>}
          {!profile.passkeys.length && <p className="setting-hint">还没有添加 Passkey。</p>}
          {profile.passkeys.map(item => <PasskeyName key={item.id} item={item} busy={busy}
            save={label => activate('passkey.rename', { id: item.id, label })}
            remove={() => activate('passkey.remove', { id: item.id })} />)}
          {profile.passkeyAvailable ? <form className="settings-inset" onSubmit={event => { event.preventDefault(); addPasskey() }}>
            <Field label="新 Passkey 名称" value={label} change={setLabel} placeholder="例如：办公室电脑" disabled={busy} />
            {desktop && <Toggle label="使用系统浏览器" checked={browserFallback} change={setBrowserFallback} disabled={busy} />}
            <div className="settings-actions"><Button type="submit" tone="primary" icon={KeyRound} disabled={busy || !label.trim()}>添加 Passkey</Button></div>
          </form> : <p className="setting-hint">当前服务端尚未配置 Passkey 登录域名。</p>}
        </section>
        {profile.mfa && <section className="settings-card">
          <div className="settings-heading"><h3>恢复码</h3><span className="setting-state">剩余 {profile.recoveryRemaining} 枚</span></div>
          <div className="settings-actions"><Button onClick={() => activate('recovery')} disabled={busy}>重新生成恢复码</Button></div>
        </section>}
      </>}
      {browserWait && desktop && <Button onClick={() => browserWait.abort()}>取消等待</Button>}
    </div>
  </Dialog>
}

function PasskeyName({ item, busy, save, remove }) {
  const [label, setLabel] = useState(item.label)
  return <div className="settings-inset">
    <Field label="Passkey 名称" value={label} change={setLabel} disabled={busy} />
    {!item.usable && <p className="setting-hint">此 Passkey 在当前访问地址不可用。</p>}
    <div className="settings-actions">
      <Button tone="danger" onClick={remove} icon={Trash2} disabled={busy}>撤销</Button>
      <Button onClick={() => save(label)} disabled={busy || !label.trim() || label.trim() === item.label}>保存名称</Button>
    </div>
  </div>
}
