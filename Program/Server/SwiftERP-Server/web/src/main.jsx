import React, { useEffect, useId, useRef, useState } from 'react'
import { createRoot } from 'react-dom/client'
import { ArrowDownLeft, ArrowRight, ArrowUpRight, Bell, Box, Building2, ChartNoAxesCombined, ChevronDown, ChevronLeft, ChevronRight, ClipboardList, Ellipsis, LayoutGrid, LogOut, Package, Plus, RefreshCw, Server, ShieldCheck, Truck, UserRound, Users, Warehouse } from 'lucide-react'
import { api, configuredAddress, connect, desktop, listPath, newRequestKey, workspaceAction } from './api'
import { Button, Dialog, Empty, Field, Loading, Notice, Picker, SearchBox, Status, Toggle, formatTime, roleNames, typeNames, itemKindNames, useResource } from './ui'
import { DesktopUpdate, useDesktopUpdate } from './updates'
import { ServerSettings } from './server-settings'
import { CustomFields, SelectField, StockEditor, fieldValue, useServerClock, zonedParts } from './stock'
import { ReceivingFields, Settlement } from './receiving'
import { AccountDialog, PasskeyBrowser, VerificationChoice, passkey } from './account'
import { Workbench } from './workbench'
import { FinanceTabs, FinanceWorkspace } from './finance'
import { DocumentDetail, DocumentRegister, InventoryWorkspace } from './warehouse'
import './theme.css'

const modules = {
  home: { title: '工作台', icon: LayoutGrid },
  inventory: { title: '库存余额', icon: Package },
  documents: { title: '出入库单据', icon: ClipboardList },
  finance: { title: '财务', icon: ChartNoAxesCombined },
  suppliers: { title: '供应商', icon: Truck, path: '/suppliers', search: '搜索供应商、编码或联系方式' },
  products: { title: '商品档案', icon: Box, path: '/products', search: '搜索名称、SKU 或条码' },
  warehouses: { title: '仓库档案', icon: Warehouse, path: '/warehouses', search: '搜索仓库名称、地址或编码' },
  users: { title: '成员与权限', icon: Users, path: '/users', search: '搜索账号或名称' },
  audit: { title: '操作审计', icon: ShieldCheck, path: '/audit', search: '搜索动作、对象或操作者' },
  server: { title: '服务端配置', icon: Server },
  desktopUpdate: { title: '应用更新', icon: RefreshCw },
}

function Brand() {
  return <div className="brand"><span><Box size={21} strokeWidth={1.9} aria-hidden="true" /></span><strong>SwiftERP</strong></div>
}

function AuthFrame({ children }) {
  return <main className="auth">
    <div className="auth-brand"><Brand /></div>
    <div className="auth-visual" aria-hidden="true">
      <div className="auth-pane back" /><div className="auth-pane middle" />
      <div className="auth-pane front"><Box size={86} strokeWidth={1.15} /></div>
    </div>
    <div className="auth-content">{children}</div>
  </main>
}

function App() {
  const [initial, setInitial] = useState(true)
  const [session, setSession] = useState(null)
  const [address, setAddress] = useState('')
  const [settings, setSettings] = useState(false)
  const [startupError, setStartupError] = useState(null)
  const [setup, setSetup] = useState(false)
  const [reload, setReload] = useState(0)
  useEffect(() => {
    setInitial(true)
    setStartupError(null)
    async function start() {
      if (desktop) {
        const configured = await configuredAddress()
        setAddress(configured)
        if (configured) await api('/session').then(setSession).catch(error => { if (error.status !== 401) throw error })
        return
      }
      const status = await api('/setup').catch(error => {
        if (error.status !== 404) throw error
        return { required: false }
      })
      setSetup(status.required)
      if (!status.required) {
        await api('/session').then(setSession).catch(error => { if (error.status !== 401) throw error })
      }
    }
    start().catch(setStartupError).finally(() => setInitial(false))
  }, [reload])
  if (initial) return <main className="center"><Loading /></main>
  if (setup) return <FirstSetup complete={() => setSetup(false)} />
  if (!session) return <Auth key={settings ? 'settings' : 'auth'} address={address}
    settings={desktop && (settings || !address)} startupError={startupError} retry={() => setReload(value => value + 1)}
    openSettings={() => setSettings(true)} closeSettings={() => setSettings(false)}
    onConnected={next => { if (next !== address) setSession(null); setAddress(next); setSettings(false) }}
    signedIn={next => { setStartupError(null); setSession(next) }} />
  return <Workspace session={session} address={address} settings={settings} openSettings={() => setSettings(true)}
    closeSettings={() => setSettings(false)} onConnected={next => {
      if (next !== address) setSession(null)
      setAddress(next)
      setSettings(false)
    }} signedOut={() => { setSettings(false); setSession(null) }} accountChanged={setSession} />
}

function Auth({ address, settings, startupError, retry, openSettings, closeSettings, onConnected, signedIn }) {
  const [url, setURL] = useState(address)
  const [username, setUsername] = useState('')
  const [password, setPassword] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState(startupError)
  const [attempt, setAttempt] = useState(null)
  const [method, setMethod] = useState('')
  const [code, setCode] = useState('')
  const [hasPasskey, setHasPasskey] = useState(false)
  const [external, setExternal] = useState(null)
  useEffect(() => {
    if (!settings) api('/passkeys').then(value => setHasPasskey(value.available)).catch(() => {})
  }, [settings, address])
  async function usePasskey(forceBrowser = false) {
    setError(null); setBusy(true)
    const controller = new AbortController()
    setExternal(controller)
    try {
      signedIn(await passkey(attempt ? 'second' : 'login', {
        attempt: attempt?.attempt, bridged: forceBrowser, signal: controller.signal,
      }))
    } catch (error) { if (!controller.signal.aborted) setError(error) }
    finally { setBusy(false); setExternal(null) }
  }
  async function submit(event) {
    event.preventDefault()
    setError(null)
    if (attempt && method === 'passkey') { await usePasskey(); return }
    if (!attempt && (settings ? !url.trim() : !username.trim() || !password)) {
      setError(settings ? '请输入服务端地址' : '请输入用户和密码')
      return
    }
    setBusy(true)
    try {
      if (settings) onConnected(await connect(url))
      else {
        const client = desktop ? 'app' : 'web'
        const result = attempt ?
          await api('/session/verify', { method: 'POST', body: { attempt: attempt.attempt, client, method, code } }) :
          await api('/session', { method: 'POST', body: { username, password, client } })
        if (result.attempt) { setAttempt(result); setMethod(result.methods[0] || ''); setPassword('') }
        else signedIn(result)
      }
    } catch (error) {
      setError(error)
    } finally {
      setBusy(false)
    }
  }
  return <AuthFrame>
      <form className="auth-card" noValidate onSubmit={submit}>
        <h1>{settings ? '连接服务端' : attempt ? '两步验证' : '登录工作台'}</h1>
        <p>{settings ? '输入管理员提供的 SwiftERP 服务端地址。' : attempt ? '选择已绑定的方式完成登录。' : '使用组织分配的账号登录 SwiftERP。'}</p>
        {address && !settings && !attempt && <div className="connection"><Server size={16} /><span>{address}</span><button type="button" onClick={openSettings}>更改</button></div>}
        <Notice error={error} />
        {settings ? <Field label="服务端地址" value={url} change={setURL} required placeholder="https://erp.example.com" inputMode="url" autoComplete="url" />
          : attempt ? <VerificationChoice methods={attempt.methods} {...{ method, setMethod, code, setCode }} /> : <>
            <Field label="用户" value={username} change={setUsername} required autoComplete="username" />
            <Field label="密码" value={password} change={setPassword} type="password" required autoComplete="current-password" />
          </>}
        <Button tone="primary" type="submit" disabled={busy} icon={ArrowRight}>{busy ? (settings ? '正在连接…' : attempt ? '正在验证…' : '正在登录…') : settings ? '验证并保存' : attempt ? '验证并登录' : '登录'}</Button>
        {!settings && !attempt && hasPasskey && <Button onClick={() => usePasskey()} disabled={busy}>使用 Passkey</Button>}
        {!settings && hasPasskey && desktop && (!attempt || attempt.methods.includes('passkey')) &&
          <Button onClick={() => usePasskey(true)} disabled={busy}>在浏览器中使用 Passkey</Button>}
        {external && desktop && <Button onClick={() => external.abort()}>取消等待</Button>}
        {attempt && <Button onClick={() => { setAttempt(null); setCode(''); setError(null) }} disabled={busy}>返回登录</Button>}
        {settings && address && <Button onClick={closeSettings} disabled={busy}>返回</Button>}
        {startupError && <Button onClick={retry} disabled={busy}>重新读取服务状态</Button>}
      </form>
  </AuthFrame>
}

function FirstSetup({ complete }) {
  const [organization, setOrganization] = useState('SwiftERP')
  const [username, setUsername] = useState('admin')
  const [password, setPassword] = useState('')
  const [key, setKey] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState(null)

  async function submit(event) {
    event.preventDefault()
    setError(null)
    setBusy(true)
    try {
      await api('/setup', { method: 'POST', body: { key, organization, username, password } })
      complete()
    } catch (error) {
      if (error.code === 'setup_complete') complete()
      else setError(error)
    } finally {
      setBusy(false)
    }
  }

  return <AuthFrame>
      <form className="auth-card" onSubmit={submit} noValidate>
        <h1>首次设置</h1>
        <p>从服务端启动控制台复制一次性密钥，再设置管理员密码。</p>
        <Notice error={error} />
        <Field label="一次性密钥" value={key} change={setKey} type="password" required autoComplete="off" disabled={busy} />
        <Field label="组织名称" value={organization} change={setOrganization} required autoComplete="organization" disabled={busy} />
        <Field label="管理员账号" value={username} change={setUsername} required autoComplete="username" disabled={busy} />
        <Field label="管理员密码" value={password} change={setPassword} type="password" required placeholder="至少 12 字节" autoComplete="new-password" disabled={busy} />
        <Button type="submit" tone="primary" icon={ArrowRight} disabled={busy || !key.trim() || !organization.trim() || !username.trim() || !password}>
          {busy ? '正在初始化…' : '创建管理员'}
        </Button>
      </form>
  </AuthFrame>
}

function ConnectionDialog({ address, close, connected }) {
  const [url, setURL] = useState(address)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState(null)
  async function save(event) {
    event.preventDefault()
    if (busy || !url.trim()) return
    setError(null)
    setBusy(true)
    try { connected(await connect(url)) }
    catch (failure) { setError(failure); setBusy(false) }
  }
  return <Dialog title="连接设置" close={close} locked={busy} width={480}>
    <form onSubmit={save}>
      <div className="dialog-body">
        <Notice error={error} />
        <Field label="服务端地址" value={url} change={setURL} type="url" autoComplete="url" disabled={busy} required />
        <p className="setting-hint">请输入完整地址。切换到其他服务端后，请重新登录。</p>
      </div>
      <footer className="dialog-actions">
        <Button onClick={close} disabled={busy}>取消</Button>
        <Button icon={ArrowRight} type="submit" tone="primary" disabled={busy || !url.trim() || url.trim() === address}>
          {busy ? '正在验证…' : '验证并保存'}
        </Button>
      </footer>
    </form>
  </Dialog>
}

function AccountMenu({ session, address, edit, connectTo, logOut, busy, compact = false }) {
  const [expanded, setExpanded] = useState(false)
  const root = useRef(null)
  const button = useRef(null)
  const id = useId()
  const { user } = session
  useEffect(() => {
    if (!expanded) return
    const outside = event => { if (!root.current?.contains(event.target)) setExpanded(false) }
    const escape = event => {
      if (event.key !== 'Escape' || !root.current?.contains(document.activeElement)) return
      setExpanded(false)
      button.current?.focus()
    }
    document.addEventListener('pointerdown', outside)
    document.addEventListener('keydown', escape)
    return () => {
      document.removeEventListener('pointerdown', outside)
      document.removeEventListener('keydown', escape)
    }
  }, [expanded])
  const act = action => () => {
    button.current?.focus()
    setExpanded(false)
    action()
  }
  const person = <><span className="avatar" aria-hidden="true">{Array.from(user.name)[0] || '·'}</span>
    <span className="account-identity"><strong>{user.name}</strong><small>{roleNames[user.role]}</small></span></>
  return <div className={`account-menu${compact ? ' compact' : ''}`} ref={root}
    onBlur={event => { if (!event.currentTarget.contains(event.relatedTarget)) setExpanded(false) }}>
    <button type="button" className="nav-item account-trigger" ref={button} aria-expanded={expanded}
      aria-label="账户菜单" aria-controls={id} onClick={() => setExpanded(value => !value)}>
      {person}<ChevronDown size={16} aria-hidden="true" />
    </button>
    <div id={id} className="account-popover glass" hidden={!expanded}>
      {compact && <div className="account-popover-person">{person}</div>}
      <button className="nav-item" type="button" onClick={act(edit)}><UserRound size={17} aria-hidden="true" />我的账户</button>
      {address && <button className="nav-item" type="button" onClick={act(connectTo)}><Server size={17} aria-hidden="true" />连接设置</button>}
      <div className="account-menu-divider" />
      <button className="nav-item sign-out" type="button" disabled={busy} onClick={act(logOut)}>
        <LogOut size={17} aria-hidden="true" />{busy ? '正在退出…' : '退出登录'}
      </button>
    </div>
  </div>
}

function Workspace({ session, address, signedOut, openSettings, closeSettings, settings, onConnected, accountChanged }) {
  const [active, setActive] = useState('home')
  const [finance, setFinance] = useState({ page: 'report', options: {} })
  const financeFilters = useRef({})
  const workspace = useRef(null)
  const [warehouse, setWarehouse] = useState({ value: '', label: '全部仓库' })
  const [scope, setScope] = useState(false)
  const [more, setMore] = useState(false)
  const [account, setAccount] = useState(false)
  const [action, setAction] = useState(null)
  const [refresh, setRefresh] = useState(0)
  const [syncState, setSyncState] = useState({ orders: [] })
  const [showSync, setShowSync] = useState(false)
  const [syncBusy, setSyncBusy] = useState(false)
  const syncFlight = useRef(false)
  const lastSync = useRef('')
  const callbacks = useRef(null)
  callbacks.current = { signedOut, accountChanged, session }
  async function syncNow(action = 'sync') {
    if (!desktop || syncFlight.current) return
    syncFlight.current = true
    setSyncBusy(true)
    try {
      const state = await workspaceAction(action)
      setSyncState(state)
      if (!state.signedIn) callbacks.current.signedOut()
      if (state.user && JSON.stringify(state.user) !== JSON.stringify(callbacks.current.session.user)) {
        callbacks.current.accountChanged({ ...callbacks.current.session, user: state.user })
      }
      if (state.cursor !== lastSync.current) {
        lastSync.current = state.cursor
        setRefresh(value => value + 1)
      }
    } catch (error) {
      setSyncState(previous => ({ ...previous, online: false, issue: error.message }))
    } finally {
      syncFlight.current = false
      setSyncBusy(false)
    }
  }
  useEffect(() => {
    if (!desktop) return
    const reconnect = () => syncNow()
    reconnect()
    window.addEventListener('online', reconnect)
    window.addEventListener('focus', reconnect)
    const timer = setInterval(reconnect, 15000)
    return () => {
      window.removeEventListener('online', reconnect)
      window.removeEventListener('focus', reconnect)
      clearInterval(timer)
    }
  }, [])
  const [flash, setFlash] = useState('')
  const [logoutError, setLogoutError] = useState(null)
  const [logoutBusy, setLogoutBusy] = useState(false)
  const desktopUpdate = useDesktopUpdate(desktop)
  const admin = session.user.role === 'admin'
  const canPost = session.user.role !== 'viewer'
  const actualWarehouse = session.user.warehouseId || warehouse.value
  const module = modules[active]
  const onError = error => { if (error.status === 401) signedOut() }
  const update = () => setRefresh(value => value + 1)
  const clock = useServerClock(onError)
  const { year, month, day, hour, minute, second } = zonedParts(clock, session.timezone)
  const today = year ? `${year}-${month}-${day}` : ''

  async function logOut() {
    setLogoutBusy(true)
    setLogoutError(null)
    try {
      await api('/session', { method: 'DELETE' })
      signedOut()
    } catch (error) {
      if (error.status === 401) signedOut()
      else setLogoutError(error)
    } finally {
      setLogoutBusy(false)
    }
  }

  function navigate(id, { resetScroll = false } = {}) {
    if (action?.kind === 'detail') setAction(null)
    if (id !== active || resetScroll) {
      workspace.current?.scrollTo(0, 0)
      window.scrollTo(0, 0)
      setActive(id)
      setFlash('')
    }
    setMore(false)
  }

  function openFinance(page, options) {
    if (active === 'finance' && page === finance.page && !options) return
    if (options) financeFilters.current[page] = options
    navigate('finance', { resetScroll: true })
    setFinance({ page, options: financeFilters.current[page] || {} })
  }

  function rememberFinanceFilters(filters) {
    financeFilters.current[finance.page] = filters
  }

  const openDocument = (item, finance = false) => {
    workspace.current?.scrollTo(0, 0)
    setAction({ kind: 'detail', item, finance })
  }
  function startStock(kind, items) {
    workspace.current?.scrollTo(0, 0)
    setAction(kind === 'production' ? { kind: 'shipment', production: {} } : { kind, items })
  }
  const stockEditing = action?.kind === 'receipt' || action?.kind === 'shipment'
  const stockPage = stockEditing || action?.kind === 'detail'
  const returnToWorkspace = () => setAction(null)
  const finishProduction = (issueId, number, item, warehouse) => setAction({
    kind: 'receipt', production: { issueId, number, item, warehouse },
  })

  function saved(result) {
    setFlash(result.number ? `${result.number} ${result.issue ? '待处理' : result.pending ? '已保存，等待过账' : ['receipt', 'shipment', 'reversal'].includes(action?.kind) ? '已过账' : action?.kind === 'settlement' ? '付款已登记' : '已保存'}` : '已保存')
    setAction(null)
    update()
    if (desktop) syncNow('status')
  }

  const groups = [
    { name: '业务管理', ids: ['home', 'inventory', 'documents', 'finance'] },
    { name: '基础资料', ids: ['products', 'suppliers', 'warehouses'] },
    ...(desktop ? [{ name: '应用', ids: ['desktopUpdate'], tools: true }] : []),
    ...(admin && !desktop ? [{ name: '系统管理', ids: ['users', 'audit', 'server'], tools: true }] : []),
  ]
  const mobileTabs = ['home', 'inventory', 'documents', 'finance']
  const navItem = id => {
    const item = modules[id]
    return <button type="button" key={id} className="nav-item" onClick={() => navigate(id)}
      disabled={stockEditing} aria-label={item.title} aria-current={id === active ? 'page' : undefined}>
      <item.icon size={18} aria-hidden="true" /><span>{item.title}</span>
    </button>
  }
  const accountActions = { session, address, edit: () => setAccount(true), connectTo: openSettings, logOut, busy: logoutBusy }
  const businessPage = !['users', 'audit', 'server', 'desktopUpdate'].includes(active)

  return <div className="shell">
    <aside className="sidebar glass">
      <Brand />
      <nav aria-label="模块">
        {groups.map(group => <div className={group.tools ? 'nav-group nav-tools' : 'nav-group'} key={group.name}>
          <p>{group.name}</p>{group.ids.map(navItem)}
        </div>)}
      </nav>
      <div className="sidebar-foot"><AccountMenu {...accountActions} /></div>
    </aside>
    <nav className="mobile-dock glass" aria-label="常用模块">
      {mobileTabs.map(navItem)}
      <button type="button" className="nav-item" onClick={() => setMore(true)}
        disabled={stockEditing} aria-haspopup="dialog" aria-current={mobileTabs.includes(active) ? undefined : 'page'}>
        <Ellipsis size={19} aria-hidden="true" /><span>更多</span>
      </button>
    </nav>
    <main className="workspace" ref={workspace} tabIndex={0}>
      <header className="workspace-header">
        <div className="topbar glass">
          <div className="topbar-context"><Building2 size={17} aria-hidden="true" /><strong>{session.organizationName}</strong></div>
          <AccountMenu {...accountActions} compact />
          <div className="header-actions">
            <time className="workbench-clock" dateTime={clock?.toISOString()}>{year ? `${year}年${month}月${day}日 ${hour}:${minute}:${second}` : '同步服务器时间…'}</time>
            {desktop && <Button icon={RefreshCw} onClick={() => { setShowSync(true); syncNow('status') }}>
              {syncState.orders.length > 0 ? `同步 ${syncState.orders.length}` : syncState.online ? '同步' : '离线'}
            </Button>}
            {desktop && <Button icon={Bell} tone="icon" className={desktopUpdate.result?.version ? 'update-alert' : ''}
              onClick={() => navigate('desktopUpdate')} aria-label={desktopUpdate.result?.version ? `发现桌面更新 ${desktopUpdate.result.version}` : '应用更新'} />}
            {active !== 'server' && <Button icon={RefreshCw} tone="icon" onClick={update} aria-label="刷新" />}
            {businessPage && <Button icon={Warehouse} disabled={stockEditing} onClick={() => setScope(true)}>{session.user.warehouseId ? '指定仓库' : warehouse.label}</Button>}
          </div>
        </div>
        {active === 'finance' && <FinanceTabs selected={finance.page} change={openFinance} />}
      </header>
      <div className="content" key={active} hidden={!!stockPage}>
        {active !== 'finance' && active !== 'inventory' && <div className="page-title">
          <div><h1>{module.title}</h1>{descriptions[active] && <p>{descriptions[active]}</p>}</div>
          <div className="page-actions">
            {active === 'home' && canPost && <>
              <Button onClick={() => startStock('production')}>生产领料</Button>
              <Button icon={ArrowUpRight} onClick={() => startStock('shipment')}>新建出库</Button>
              <Button tone="primary" icon={ArrowDownLeft} onClick={() => startStock('receipt')}>新建入库</Button>
            </>}
            {admin && ['products', 'warehouses', 'users', 'suppliers'].includes(active) &&
              <Button tone="primary" icon={Plus} onClick={() => setAction({ kind: active })}>{createLabels[active]}</Button>}
          </div>
        </div>}
        <Notice error={logoutError} />
        {flash && <div className="success" role="status">{flash}</div>}
        {desktopUpdate.result?.version && active !== 'desktopUpdate' &&
          <Button onClick={() => navigate('desktopUpdate')}>桌面版本 {desktopUpdate.result.version} 可更新</Button>}
        {active === 'desktopUpdate' ? <DesktopUpdate update={desktopUpdate} /> : active === 'server' ? <ServerSettings onError={onError} /> : active === 'home' ?
          <Workbench session={session} warehouse={actualWarehouse} refresh={refresh} navigate={navigate} finance={openFinance}
            open={openDocument} onError={onError} /> : active === 'finance' ?
          <section role="tabpanel" id="finance-panel" aria-labelledby={`finance-tab-${finance.page}`} tabIndex={0} className="finance-panel">
            <FinanceWorkspace key={`${finance.page}:${actualWarehouse}:${JSON.stringify(finance.options)}`} page={finance.page}
              initial={finance.options} navigate={openFinance} rememberFilters={rememberFinanceFilters}
              today={today} warehouse={actualWarehouse} refresh={refresh} onError={onError} open={openDocument}
              pay={admin ? settings => setAction({ kind: 'settlement', ...settings }) : null} />
          </section> :
          active === 'inventory' ? <InventoryWorkspace key={actualWarehouse} warehouse={actualWarehouse} refresh={refresh} onError={onError}
            open={openDocument} ship={canPost ? items => startStock('shipment', items) : null} newShipment={() => startStock('shipment')} /> :
          active === 'documents' ? <DocumentRegister key={actualWarehouse} warehouse={actualWarehouse} refresh={refresh} onError={onError}
            open={openDocument} start={canPost ? startStock : null} /> :
          <Records key={`${active}:${actualWarehouse}`} refresh={refresh} kind={active} session={session} warehouse={actualWarehouse}
            settle={supplier => openFinance('settlements', { supplier: { value: supplier.id, label: supplier.name } })}
            open={item => setAction({ kind: active === 'products' && !admin ? 'productRead' : active, item })} onError={onError} />}
      </div>
      {stockPage && <div className="content">
        {action.kind === 'detail' ? <DocumentDetail key={action.item.id} finance={action.finance} item={action.item} session={session}
          today={today} close={() => { returnToWorkspace(); update() }} reverse={item => setAction({ kind: 'reversal', item, previous: action })}
          finish={detail => finishProduction(detail.id, detail.number, detail.productionItem, { value: detail.warehouseId, label: detail.warehouse })} onError={onError} /> :
          <StockEditor key={action.offline?.id || action.kind} kind={action.kind} seed={action.items} offline={action.offline} production={action.production}
            warehouse={warehouse.value ? warehouse : null} scope={session.user.warehouseId} today={today}
            close={returnToWorkspace} saved={saved} onError={onError} />}
      </div>}
    </main>
    {more && <Dialog title="更多模块" close={() => setMore(false)}>
      <div className="dialog-body">
        <nav aria-label="更多模块">{groups.map(group => {
          const ids = group.ids.filter(id => !mobileTabs.includes(id))
          return ids.length ? <div className="nav-group" key={group.name}><p>{group.name}</p>{ids.map(navItem)}</div> : null
        })}</nav>
      </div>
    </Dialog>}
    {showSync && <Dialog title="数据同步" close={() => setShowSync(false)}>
      <div className="dialog-body">
        <p>{syncState.time ? `上次同步 ${formatTime(syncState.time, session.timezone)}` : '尚未下载工作区'}</p>
        <Notice error={syncState.issue} />
        <Button icon={RefreshCw} disabled={syncBusy} onClick={() => syncNow()}>立即同步</Button>
        {syncState.orders.map(order => <section key={order.id} className="settings-card">
          <strong>{order.number || `${order.draft?.work ? order.draft.kind === 'receipt' ? '完工入库' : '生产领料' : typeNames[order.draft?.kind] || ''}草稿`}</strong>
          <span> · {order.state === 'draft' ? '草稿' : ['blocked', 'review'].includes(order.state) ? '待处理' : order.state === 'accepted' ? '已接收' : '待同步'}</span>
          {order.note && <p>{order.note}</p>}
          {['pending', 'sending', 'accepted'].includes(order.state) && order.draft?.kind === 'shipment' && order.draft.work && order.draft.output?.item &&
            <Button onClick={() => { setShowSync(false); finishProduction(order.id, order.number, order.draft.output.item, order.draft.chosen) }}>登记完工</Button>}
          {['draft', 'blocked', 'review'].includes(order.state) && order.draft?.kind && <div className="settings-actions">
            <Button onClick={() => { setShowSync(false); setAction({ kind: order.draft.kind, offline: order }) }}>继续编辑</Button>
            <Button onClick={() => workspaceAction('discard', order.id).then(setSyncState).catch(error => {
              setSyncState(previous => ({ ...previous, issue: error.message }))
            })}>移除本机记录</Button>
          </div>}
        </section>)}
      </div>
    </Dialog>}
    {account && <AccountDialog identity={session.user} close={() => setAccount(false)} changed={accountChanged} expired={onError} />}
    {settings && <ConnectionDialog address={address} close={closeSettings} connected={onConnected} />}
    {scope && <Dialog title="当前仓库" close={() => setScope(false)}>
      <div className="dialog-body">
        <Picker label="仓库" resource="/warehouses" scope={session.user.warehouseId} selected={session.user.warehouseId ? null : warehouse}
          choose={next => { if (!session.user.warehouseId) setWarehouse(next); setScope(false) }} />
        {!session.user.warehouseId && <Button onClick={() => { setWarehouse({ value: '', label: '全部仓库' }); setScope(false) }}>查看全部仓库</Button>}
      </div>
    </Dialog>}
    {action?.kind === 'settlement' && <Settlement warehouse={actualWarehouse} seed={action.vendor} from={action.from} to={action.to}
      close={() => setAction(null)} saved={saved} onError={onError} />}
    {action?.kind === 'productRead' && <Dialog title={action.item.name} close={() => setAction(null)}>
      <div className="dialog-body"><dl className="detail">
        {[['SKU', action.item.code], ['规格', action.item.specification], ['商品条码', action.item.barcode || action.item.productBarcode], ['单位', action.item.unit], ['入库录入 SN', action.item.serialLabel || '关闭'],
          ...action.item.customFields.map(field => [field.name, fieldValue(field)])].map(([label, value], index) =>
          <div key={index}><dt>{label}</dt><dd>{value || '—'}</dd></div>)}
      </dl></div>
    </Dialog>}
    {action && !['detail', 'productRead', 'receipt', 'shipment', 'settlement'].includes(action.kind) && <Operation key={`${action.kind}:${action.item?.id || ''}`} action={action}
      warehouse={warehouse.value ? warehouse : null} scope={session.user.warehouseId} close={() => setAction(action.previous || null)} saved={saved} onError={onError} />}
  </div>
}

const descriptions = {
  documents: '查询已过账单据、对应流水和冲销关系。',
  products: '维护商品规格、条码与入库信息模板。',
  suppliers: '维护供应商档案，按入库业务日查找往来供应商。',
  warehouses: '查看并管理组织的仓库。',
  users: '管理成员的角色、仓库范围及账号状态。',
  audit: '查询账号、档案与库存操作的审计记录。',
  server: '管理网络与存储，查看版本和服务端更新。',
}

const createLabels = { suppliers: '新增供应商', products: '新建商品', warehouses: '新建仓库', users: '新增成员' }

function Records({ kind, session, warehouse, refresh, open, onError, settle }) {
  const [search, setSearch] = useState('')
  const [query, setQuery] = useState('')
  const [pages, setPages] = useState([''])
  const [filters, setFilters] = useState({})
  const change = (name, value) => { setPages(['']); setFilters(previous => ({ ...previous, [name]: value })) }
  const module = modules[kind]
  const scoped = ['warehouses', 'suppliers'].includes(kind) ? warehouse : ''
  useEffect(() => {
    const timer = setTimeout(() => { setPages(['']); setQuery(search) }, 250)
    return () => clearTimeout(timer)
  }, [search])
  const { data, error, loading } = useResource(listPath(module.path, { cursor: pages.at(-1), query, warehouse: scoped, ...filters }), refresh, onError)
  return <section className="panel">
    <div className="table-tools"><SearchBox value={search} onChange={setSearch} label={module.search} /><span>{data ? `本页 ${data.items.length} 条` : ''}</span></div>
    {kind === 'suppliers' && <div className="filter-fields">
      <DateFields from={filters.from || ''} to={filters.to || ''} change={change} />
      <Button onClick={() => { setFilters({}); setPages(['']); setSearch(''); setQuery('') }}>清除筛选</Button>
    </div>}
    <Notice error={error} />
    {loading ? <Loading /> : data && <DataTable kind={kind} rows={data.items} session={session} open={open} settle={settle} />}
    <div className="table-footer">
      <span>第 {pages.length} 页</span><Button icon={ChevronLeft} disabled={pages.length === 1 || loading} onClick={() => setPages(pages.slice(0, -1))}>上一页</Button>
      <Button icon={ChevronRight} disabled={!data?.nextCursor || loading} onClick={() => setPages([...pages, data.nextCursor])}>下一页</Button>
    </div>
  </section>
}

function DataTable({ kind, rows, session, open, settle }) {
  if (!rows.length) return <Empty description="可调整搜索条件后再查找。" />
  const columns = {
    warehouses: [['仓库名称', row => <strong>{row.name}</strong>], ['仓库编码', row => row.code], ['地址', row => row.address || '—'],
      ...(session.user.role === 'admin' ? [['操作', row => <Button onClick={() => open(row)}>编辑</Button>]] : [])],
    products: [['商品名称', row => <strong>{row.name}</strong>], ['用途', row => itemKindNames[row.kind]], ['规格', row => row.specification || '—'], ['SKU 编码', row => row.code], ['商品条码', row => row.barcode || row.productBarcode || '—'],
      ['单位', row => row.unit], ['入库录入 SN', row => row.serialLabel || '关闭'],
      ['自定义字段', row => row.customFields.map(field => <small key={field.name}>{field.name} · {fieldValue(field)}</small>)],
      ['操作', row => <Button onClick={() => open(row)}>{session.user.role === 'admin' ? '编辑' : '查看'}</Button>]],
    suppliers: [['供应商', row => <strong>{row.name}</strong>], ['编码', row => row.code],
      ['联系人', row => row.contact || '—'], ['电话', row => row.phone || '—'], ['备注', row => row.note || '—'],
      ['当前未付（CNY）', row => Number(row.outstanding) > 0 ? <button type="button" className="record-link" onClick={() => settle(row)}>{row.outstanding} · 查看待付款</button> : row.outstanding],
      ...(session.user.role === 'admin' ? [['操作', row => <Button onClick={() => open(row)}>编辑</Button>]] : [])],
    users: [
      ['成员', row => <><strong>{row.name}</strong><small>{row.username}</small></>], ['角色', row => roleNames[row.role]],
      ['仓库范围', row => row.warehouseId ? '指定仓库' : '全部仓库'], ['状态', row => <Status type={row.active ? 'receipt' : 'shipment'}>{row.active ? '启用' : '停用'}</Status>],
      ['操作', row => <Button onClick={() => open(row)}>编辑</Button>],
    ],
    audit: [
      ['动作', row => <strong>{row.action}</strong>], ['操作者', row => row.actor || '—'], ['对象', row => <span className="numeric">{row.targetId || '—'}</span>],
      ['结果', row => <Status type={row.outcome === 'success' ? 'receipt' : 'shipment'}>{row.outcome === 'success' ? '成功' : '拒绝'}</Status>],
      ['时间', row => formatTime(row.occurredAt, session.timezone)],
    ],
  }[kind]
  return <div className="table-scroll"><table><thead><tr>{columns.map(([label]) => <th key={label} scope="col">{label}</th>)}</tr></thead>
    <tbody>{rows.map(row => <tr key={row.id}>{columns.map(([label, render]) => <td key={label}>{render(row)}</td>)}</tr>)}</tbody></table></div>
}

function Operation({ action, warehouse, close, saved, onError }) {
  const { kind, item } = action
  const reversing = kind === 'reversal'
  const user = kind === 'users'
  const [fields, setFields] = useState({ name: item?.name || '', kind: item?.kind || 'goods', unit: item?.unit || '件', address: item?.address || '', productBarcode: '', username: '',
    customFields: item?.customFields || [], receiptFields: item?.receiptFields || [], serialLabel: item?.serialLabel || '', contact: item?.contact || '', phone: item?.phone || '',
    password: '', note: reversing ? '' : item?.note || '', role: item?.role || 'operator', active: item?.active ?? true })
  const [variants, setVariants] = useState([{ specification: '', barcode: '' }])
  const [accounts, setAccounts] = useState([])
  const [serialTracking, setSerialTracking] = useState(!!item?.serialLabel)
  const [pendingImports, setPendingImports] = useState(0)
  const [profileVersion, setProfileVersion] = useState(item?.version)
  const needsProfile = !!item && (kind === 'products' || kind === 'suppliers')
  const [profileReady, setProfileReady] = useState(!needsProfile)
  useEffect(() => {
    if (!needsProfile) return
    let live = true
    api(kind === 'products' ? '/products/' + item.id : '/suppliers/' + item.id + '/receiving-accounts')
      .then(profile => {
        if (!live) return
        if (kind === 'products') {
          setVariants(profile.variants)
          setSerialTracking(!!profile.item.serialLabel)
          setFields(current => ({ ...current, ...profile.item }))
          setProfileVersion(profile.item.version)
        } else {
          if (profile.version !== item.version) throw new Error('供应商档案已变更，请关闭并刷新列表')
          setAccounts(profile.accounts.map(row => ({ ...row, key: newRequestKey() })))
          setProfileVersion(profile.version)
        }
        setProfileReady(true)
      }).catch(error => { if (live) setError(error) })
    return () => { live = false }
  }, [item, kind, needsProfile])
  const variantAt = (index, patch) => setVariants(current => current.map((variant, i) => i === index ? { ...variant, ...patch } : variant))
  const [chosenWarehouse, setWarehouse] = useState(user && item?.warehouseId ? { value: item.warehouseId, label: '已指定仓库' } : user ? null : warehouse)
  const [error, setError] = useState(null)
  const [busy, setBusy] = useState(false)
  const key = useRef(null)
  const set = (field, value) => setFields(previous => ({ ...previous, [field]: value }))
  const title = reversing ? '冲销库存单据' : item ? ({ users: '编辑成员', products: '编辑商品', suppliers: '编辑供应商', warehouses: '编辑仓库' })[kind] : createLabels[kind]
  const selectedRole = { value: fields.role, label: roleNames[fields.role] }
  const field = (name, label, props = {}) => <Field label={label} value={fields[name]} change={value => set(name, value)} disabled={busy} {...props} />

  async function submit(event) {
    event.preventDefault()
    setError(null)
    if (!profileReady || pendingImports) return
    if (kind === 'products' && serialTracking && !fields.serialLabel.trim()) { setError('请填写按件码名称'); return }
    const path = reversing ? `/documents/${item.id}/reverse` : item ? `/${kind}/${item.id}` : `/${kind}`
    const method = item && !reversing ? 'PUT' : 'POST'
    const version = method === 'PUT' ? profileVersion : undefined
    const body = reversing ? { note: fields.note } : user ? { name: fields.name, role: fields.role,
      warehouseId: fields.role === 'admin' ? '' : chosenWarehouse?.value || '', password: fields.password, active: fields.active,
      ...(item ? {} : { username: fields.username }) } : { name: fields.name,
      ...(kind === 'products' ? { unit: fields.unit, kind: fields.kind, customFields: fields.customFields, receiptFields: fields.receiptFields,
        serialLabel: serialTracking ? fields.serialLabel : '', productBarcode: fields.productBarcode, variants: variants.map(({ id, specification, barcode }) => ({ id, specification, barcode })) } : {}),
      ...(kind === 'warehouses' ? { address: fields.address } : {}),
      ...(kind === 'suppliers' ? { contact: fields.contact, phone: fields.phone, note: fields.note, customFields: fields.customFields, receivingAccounts: accounts.map(({ key, ...row }) => row) } : {}) }
    const fingerprint = JSON.stringify([path, body, version])
    if (key.current?.fingerprint !== fingerprint) key.current = { fingerprint, value: newRequestKey() }
    setBusy(true)
    try { saved(await api(path, { method, body, key: key.current.value, version })) }
    catch (error) { onError(error); setError(error) }
    finally { setBusy(false) }
  }

  return <Dialog title={title} close={close} locked={busy} width={kind === 'products' ? 690 : kind === 'suppliers' ? 610 : 480}>
    <form onSubmit={submit}>
      <div className="dialog-body">
        <Notice error={error} />
        {reversing && <>
          <p>{item.number} · {item.warehouse} · {item.lines.length} 项商品</p>
          {field('note', '冲销原因', { required: true, maxLength: 200 })}
        </>}
        {user && <>
          {!item && field('username', '账号', { required: true, autoComplete: 'off' })}
          {field('name', '显示名称', { required: true })}
          <Picker label="角色" selected={selectedRole} options={Object.entries(roleNames).map(([value, label]) => ({ value, label }))}
            choose={role => set('role', role.value)} disabled={busy} />
          {fields.role !== 'admin' && <div className="scope-row">
            <Picker label="仓库范围" resource="/warehouses" selected={chosenWarehouse} choose={setWarehouse} placeholder="全部仓库" disabled={busy} />
            {chosenWarehouse && <Button onClick={() => setWarehouse(null)} disabled={busy}>全部仓库</Button>}
          </div>}
          {field('password', item ? '新密码（可留空）' : '初始密码', { type: 'password', required: !item, minLength: 12, autoComplete: 'new-password' })}
          <Toggle label="启用账号" checked={fields.active} change={value => set('active', value)} disabled={busy} />
        </>}
        {!reversing && !user && <>
          <div className="form-grid">
            {field('name', ({ products: '商品名称', suppliers: '供应商名称', warehouses: '仓库名称' })[kind], { required: true, maxLength: 80 })}
            {item && kind !== 'products' && <div className="field fixed-field"><span>编码</span><strong>{item.code}</strong></div>}
            {kind === 'warehouses' && field('address', '仓库地址')}
            {kind === 'products' && <>
              {field('unit', '基本单位', { required: true, maxLength: 16 })}
              <SelectField label="商品用途" value={fields.kind} change={value => set('kind', value)} choices={itemKindNames} />
            </>}
            {kind === 'suppliers' && <>{field('contact', '联系人')}{field('phone', '电话')}{field('note', '备注')}</>}
          </div>
          {kind === 'products' && <>
            <Toggle label="入库时录入每件 SN" checked={serialTracking} change={value => {
              setSerialTracking(value)
              if (value && !fields.serialLabel) set('serialLabel', 'SN 码')
            }} disabled={busy} />
            {serialTracking && field('serialLabel', '按件码名称', { required: true, maxLength: 32 })}
            {variants.length > 1 && field('productBarcode', '商品通用码（可留空）')}
            <fieldset className="custom-fields" disabled={busy}><legend>商品规格</legend>
              {variants.map((variant, index) => <div key={variant.id || index} className="editor-line form-grid">
                {variant.code && <span>SKU {variant.code}</span>}
                {(variants.length > 1 || variant.specification) && <Field label="规格名称" placeholder="例如 黑色 / 256 GB"
                  required={variants.length > 1} value={variant.specification} change={specification => variantAt(index, { specification })} />}
                <Field label="商品条码" value={variant.barcode} change={barcode => variantAt(index, { barcode })} />
                {variants.length > 1 && <Button onClick={() => setVariants(current => current.filter((_, i) => i !== index))}>移除规格</Button>}
              </div>)}
              <Button icon={Plus} disabled={variants.length >= 50} onClick={() => setVariants(current => [...current, { specification: '', barcode: '' }])}>添加规格</Button>
            </fieldset>
            <CustomFields title="商品自定义字段" fields={fields.customFields} change={value => set('customFields', value)} disabled={busy} scannable />
            <CustomFields title="入库信息模板" fields={fields.receiptFields} change={value => set('receiptFields', value)} disabled={busy} scannable />
          </>}
          {kind === 'suppliers' && <>
            <ReceivingFields accounts={accounts} change={setAccounts} importing={delta => setPendingImports(value => value + delta)} disabled={busy || !profileReady} />
            <CustomFields fields={fields.customFields} change={value => set('customFields', value)} disabled={busy} scannable />
          </>}
        </>}
      </div>
      <footer className="dialog-actions"><Button disabled={busy} onClick={close}>取消</Button>
        <Button tone={reversing ? 'danger' : 'primary'} type="submit" disabled={busy || !profileReady || pendingImports > 0}>{busy ? '正在提交…' : reversing ? '确认冲销' : '保存'}</Button></footer>
    </form>
  </Dialog>
}

function DateFields({ from, to, change }) {
  return <>
    <Field type="date" label="开始日期" value={from} change={value => change('from', value)} />
    <Field type="date" label="结束日期" value={to} change={value => change('to', value)} />
  </>
}

createRoot(document.getElementById('root')).render(!desktop && window.location.pathname === '/passkey' ? <PasskeyBrowser /> : <App />)
