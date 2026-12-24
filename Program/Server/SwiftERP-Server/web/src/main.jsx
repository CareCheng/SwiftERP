import React, { useEffect, useId, useRef, useState } from 'react'
import { createRoot } from 'react-dom/client'
import { ArrowDownLeft, ArrowRight, ArrowUpRight, Bell, Box, Building2, ChartNoAxesCombined, ChevronDown, ChevronLeft, ChevronRight, ClipboardList, Ellipsis, FileText, LayoutGrid, LogOut, Package, Plus, Printer, RefreshCw, Server, ShieldCheck, Truck, UserRound, Users, Warehouse } from 'lucide-react'
import { api, configuredAddress, connect, desktop, listPath, newRequestKey, printDocument } from './api'
import { Button, Dialog, Empty, Field, Loading, Notice, Picker, SearchBox, Status, Toggle, formatTime, roleNames, typeNames } from './ui'
import { DesktopUpdate, useDesktopUpdate } from './updates'
import { ServerSettings } from './server-settings'
import { CustomFields, SelectField, StockEditor, fieldValue, useServerClock, zonedParts } from './stock'
import { ReceivingFields, Settlement, paymentMethods } from './receiving'
import { AccountDialog, PasskeyBrowser, VerificationChoice, passkey } from './account'
import './theme.css'

const modules = {
  home: { title: '工作台', icon: LayoutGrid },
  inventory: { title: '库存余额', icon: Package, path: '/inventory', search: '搜索商品、供应商或入库单号' },
  documents: { title: '出入库单据', icon: ClipboardList, path: '/documents', search: '搜索单号、商品、供应商或自定义内容' },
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
        setAddress(await configuredAddress())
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
  const [warehouse, setWarehouse] = useState({ value: '', label: '全部仓库' })
  const [settlement, setSettlement] = useState(null)
  const [scope, setScope] = useState(false)
  const [more, setMore] = useState(false)
  const [account, setAccount] = useState(false)
  const [action, setAction] = useState(null)
  const [refresh, setRefresh] = useState(0)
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

  function navigate(id) {
    if (id !== active) window.scrollTo(0, 0)
    setActive(id)
    setSettlement(null)
    setFlash('')
    setMore(false)
  }

  function saved(result) {
    setFlash(result.number ? `${result.number} ${['receipt', 'shipment', 'reversal'].includes(action?.kind) ? '已过账' : action?.kind === 'settlement' ? '付款已登记' : '已保存'}` : '已保存')
    setAction(null)
    update()
  }

  const groups = [
    { name: '业务管理', ids: ['home', 'inventory', 'documents', 'finance'] },
    { name: '基础资料', ids: ['products', 'suppliers', 'warehouses'] },
    ...(desktop ? [{ name: '应用', ids: ['desktopUpdate'] }] : []),
    ...(admin && !desktop ? [{ name: '系统管理', ids: ['users', 'audit', 'server'] }] : []),
  ]
  const mobileTabs = ['home', 'inventory', 'documents', 'finance']
  const navItem = id => {
    const item = modules[id]
    return <button type="button" key={id} className="nav-item" onClick={() => navigate(id)}
      aria-label={item.title} aria-current={id === active ? 'page' : undefined}>
      <item.icon size={18} aria-hidden="true" /><span>{item.title}</span>
    </button>
  }
  const accountActions = { session, address, edit: () => setAccount(true), connectTo: openSettings, logOut, busy: logoutBusy }
  const businessPage = !['users', 'audit', 'server', 'desktopUpdate'].includes(active)

  return <div className="shell">
    <aside className="sidebar glass">
      <Brand />
      <nav aria-label="模块">
        {groups.map(group => <div className="nav-group" key={group.name}><p>{group.name}</p>{group.ids.map(navItem)}</div>)}
      </nav>
      <div className="sidebar-foot"><AccountMenu {...accountActions} /></div>
    </aside>
    <nav className="mobile-dock glass" aria-label="常用模块">
      {mobileTabs.map(navItem)}
      <button type="button" className="nav-item" onClick={() => setMore(true)}
        aria-haspopup="dialog" aria-current={mobileTabs.includes(active) ? undefined : 'page'}>
        <Ellipsis size={19} aria-hidden="true" /><span>更多</span>
      </button>
    </nav>
    <main className="workspace">
      <header className="topbar glass">
        <div className="topbar-context"><Building2 size={17} aria-hidden="true" /><strong>{session.organizationName}</strong></div>
        <AccountMenu {...accountActions} compact />
        <div className="header-actions">
          <time className="workbench-clock" dateTime={clock?.toISOString()}>{year ? `${year}年${month}月${day}日 ${hour}:${minute}:${second}` : '同步服务器时间…'}</time>
          {desktop && <Button icon={Bell} tone="icon" className={desktopUpdate.result?.version ? 'update-alert' : ''}
            onClick={() => navigate('desktopUpdate')} aria-label={desktopUpdate.result?.version ? `发现桌面更新 ${desktopUpdate.result.version}` : '应用更新'} />}
          {active !== 'server' && <Button icon={RefreshCw} tone="icon" onClick={update} aria-label="刷新" />}
          {businessPage && <Button icon={Warehouse} onClick={() => setScope(true)}>{session.user.warehouseId ? '指定仓库' : warehouse.label}</Button>}
        </div>
      </header>
      <div className="content" key={active}>
        <div className="page-title">
          <div><h1>{module.title}</h1><p>{active === 'home' ? '查看库存概况和近期出入库作业。' : descriptions[active]}</p></div>
          <div className="page-actions">
            {(active === 'home' || active === 'documents') && canPost && <>
              <Button icon={ArrowUpRight} onClick={() => setAction({ kind: 'shipment' })}>新建出库</Button>
              <Button tone="primary" icon={ArrowDownLeft} onClick={() => setAction({ kind: 'receipt' })}>新建入库</Button>
            </>}
            {admin && ['products', 'warehouses', 'users', 'suppliers'].includes(active) &&
              <Button tone="primary" icon={Plus} onClick={() => setAction({ kind: active })}>{createLabels[active]}</Button>}
          </div>
        </div>
        <Notice error={logoutError} />
        {flash && <div className="success" role="status">{flash}</div>}
        {desktopUpdate.result?.version && active !== 'desktopUpdate' &&
          <Button onClick={() => navigate('desktopUpdate')}>桌面版本 {desktopUpdate.result.version} 可更新</Button>}
        {active === 'desktopUpdate' ? <DesktopUpdate update={desktopUpdate} /> : active === 'server' ? <ServerSettings onError={onError} /> : active === 'home' ? <Dashboard session={session} warehouse={actualWarehouse} refresh={refresh} navigate={navigate}
          open={item => setAction({ kind: 'detail', item })} onError={onError} /> : active === 'finance' ?
          <FinanceWorkspace key={settlement?.value || 'finance'} session={session} warehouse={actualWarehouse} refresh={refresh} onError={onError}
            settlement={settlement} open={item => setAction({ kind: 'detail', item, finance: true })}
            statement={() => setAction({ kind: 'statement' })}
            pay={() => setAction({ kind: 'settlement', vendor: settlement })} /> :
          <Records key={`${active}:${actualWarehouse}:${settlement?.value || ""}`} refresh={refresh} kind={active} session={session} warehouse={actualWarehouse}
            shipment={items => setAction({ kind: 'shipment', items })} settlement={settlement}
            settle={supplier => { navigate('finance'); setSettlement({ value: supplier.id, label: supplier.name, item: supplier }) }}
            open={item => setAction({ kind: active === 'documents' ? 'detail' : active === 'products' && !admin ? 'productRead' : active, item })} onError={onError} />}
      </div>
    </main>
    {more && <Dialog title="更多模块" close={() => setMore(false)}>
      <div className="dialog-body">
        <nav aria-label="更多模块">{groups.map(group => {
          const ids = group.ids.filter(id => !mobileTabs.includes(id))
          return ids.length ? <div className="nav-group" key={group.name}><p>{group.name}</p>{ids.map(navItem)}</div> : null
        })}</nav>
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
    {action?.kind === 'statement' && <Statement supplier={settlement} pay={admin ? options => setAction({ kind: 'settlement', ...options }) : null} warehouse={actualWarehouse} today={today} onError={onError} close={() => setAction(null)} />}
    {action?.kind === 'settlement' && <Settlement warehouse={actualWarehouse} seed={action.vendor} from={action.from} to={action.to}
      close={() => setAction(null)} saved={saved} onError={onError} />}
    {action?.kind === 'detail' && <DocumentDetail finance={action.finance} item={action.item} session={session} today={today} close={() => { setAction(null); update() }}
      reverse={item => setAction({ kind: 'reversal', item })} onError={onError} />}
    {action?.kind === 'productRead' && <Dialog title={action.item.name} close={() => setAction(null)}>
      <div className="dialog-body"><dl className="detail">
        {[['SKU', action.item.code], ['规格', action.item.specification], ['商品条码', action.item.barcode || action.item.productBarcode], ['单位', action.item.unit], ['入库录入 SN', action.item.serialLabel || '关闭'],
          ...action.item.customFields.map(field => [field.name, fieldValue(field)])].map(([label, value], index) =>
          <div key={index}><dt>{label}</dt><dd>{value || '—'}</dd></div>)}
      </dl></div>
    </Dialog>}
    {action && ['receipt', 'shipment'].includes(action.kind) && <StockEditor key={action.kind} kind={action.kind} seed={action.items}
      warehouse={warehouse.value ? warehouse : null} scope={session.user.warehouseId} today={today} close={() => setAction(null)} saved={saved} onError={onError} />}
    {action && !['detail', 'productRead', 'receipt', 'shipment', 'statement', 'settlement'].includes(action.kind) && <Operation key={`${action.kind}:${action.item?.id || ''}`} action={action}
      warehouse={warehouse.value ? warehouse : null} scope={session.user.warehouseId} close={() => setAction(null)} saved={saved} onError={onError} />}
  </div>
}

const descriptions = {
  inventory: '按商品、供应商和入库批次查看可用库存。',
  documents: '查询已过账单据、对应流水和冲销关系。',
  products: '维护商品规格、条码与入库信息模板。',
  finance: '按业务日查看库存价值、出入库金额、毛利和供应商应付。',
  suppliers: '维护供应商档案，按入库业务日查找往来供应商。',
  warehouses: '查看并管理组织的仓库。',
  users: '管理成员的角色、仓库范围及账号状态。',
  audit: '查询账号、档案与库存操作的审计记录。',
  server: '管理网络与存储，查看版本和服务端更新。',
}

const createLabels = { suppliers: '新增供应商', products: '新建商品', warehouses: '新建仓库', users: '新增成员' }

function useResource(url, refresh, onError) {
  const [state, setState] = useState({ data: null, error: null, loading: true })
  const handleError = useRef(onError)
  handleError.current = onError
  useEffect(() => {
    let active = true
    setState(previous => ({ ...previous, error: null, loading: true }))
    api(url).then(data => { if (active) setState({ data, error: null, loading: false }) }).catch(error => {
      if (active) { setState({ data: null, error, loading: false }); handleError.current?.(error) }
    })
    return () => { active = false }
  }, [url, refresh])
  return state
}

function Dashboard({ session, warehouse, refresh, navigate, open, onError }) {
  const scope = warehouse ? `?warehouseId=${encodeURIComponent(warehouse)}` : ''
  const summary = useResource(`/summary${scope}`, refresh, onError)
  const recent = useResource(listPath('/documents', { warehouse, limit: 6 }), refresh, onError)
  const data = summary.data
  const cards = [
    ['商品 SKU', data?.products, Box, 'mint', '当前组织'],
    ['仓库', data?.warehouses, Warehouse, 'blue', '当前仓库范围'],
    ['有库存记录', data?.stocked, Package, 'violet', '仍有余量的入库批次'],
    ['今日过账', data?.today, ClipboardList, 'amber', '包含冲销单据'],
  ]
  const max = 2 * Math.ceil(Math.max(1, ...(data?.activity || []).flatMap(day => [day.receipts, day.shipments])) / 2)
  return <>
    <Notice error={summary.error} />
    <section className="metrics" aria-label="库存概况">
      {cards.map(([label, value, Icon, color, note]) => <article className="metric" key={label}>
        <div><span>{label}</span><span className={`metric-icon ${color}`}><Icon size={19} /></span></div>
        <strong>{value ?? '—'}</strong><small>{note}</small>
      </article>)}
    </section>
    <div className="dashboard-grid">
      <section className="panel activity">
        <div className="panel-head"><div><h2>出入库趋势</h2><p>最近 7 个业务日 · 按单据计数</p></div>
          <div className="legend"><span><i />入库</span><span><i />出库</span></div></div>
        {data ? <div className="chart">
          <div className="chart-scale">{[max, max / 2, 0].map((amount, i) => <span key={i}>{amount}</span>)}</div>
          <div className="chart-days">{data.activity.map(day => <div className="chart-day" key={day.date}>
            <div className="chart-bars" aria-label={`${day.date}，入库 ${day.receipts} 张，出库 ${day.shipments} 张`}>
              <meter className="inbound" max={max} value={day.receipts} title={`入库 ${day.receipts} 张`} />
              <meter className="outbound" max={max} value={day.shipments} title={`出库 ${day.shipments} 张`} />
            </div><span>{day.date.slice(5).replace('-', '/')}</span>
          </div>)}</div>
        </div> : summary.loading && <Loading />}
        {data && <div className="panel-foot">更新于 {formatTime(data.updatedAt, session.timezone)}</div>}
      </section>
      <section className="panel quick">
        <div className="panel-head"><div><h2>常用入口</h2></div></div>
        {[
          ['inventory', Package, '查询实存数量'],
          ['documents', ClipboardList, '查看单据、流水与冲销'],
          ['products', Box, '按名称、SKU 或条码查找'],
        ].map(([id, Icon, description]) => <button className="quick-link" type="button" key={id} onClick={() => navigate(id)}>
          <span className="quick-icon"><Icon size={19} /></span><span><strong>{modules[id].title}</strong><small>{description}</small></span><ChevronRight size={17} />
        </button>)}
      </section>
    </div>
    <section className="panel">
      <div className="panel-head"><div><h2>近期单据</h2><p>最新已过账的库存作业</p></div><Button icon={ArrowRight} onClick={() => navigate('documents')}>查看全部</Button></div>
      <Notice error={recent.error} />
      {recent.loading && !recent.data ? <Loading /> : recent.data &&
        <DataTable kind="documents" rows={recent.data.items} session={session} open={open} />}
    </section>
  </>
}

function Records({ kind, session, warehouse, refresh, open, onError, shipment, settlement, settle, finance = false }) {
  const [search, setSearch] = useState('')
  const [query, setQuery] = useState('')
  const [pages, setPages] = useState([''])
  const [filters, setFilters] = useState(finance ? { supplier: settlement, type: 'receipt', withSupplier: 'true', outstanding: 'true' } : {})
  const [selected, setSelected] = useState([])
  const [selectionError, setSelectionError] = useState('')
  const [selecting, setSelecting] = useState(false)
  const canShip = kind === 'inventory' && session.user.role !== 'viewer'
  useEffect(() => { setSelected([]); setSelectionError('') }, [query, filters, pages.at(-1), refresh])
  const change = (name, value) => { setPages(['']); setFilters(previous => ({ ...previous, [name]: value })) }
  const module = modules[kind]
  const cursor = pages.at(-1)
  const scoped = ['inventory', 'warehouses', 'documents', 'suppliers'].includes(kind) ? warehouse : ''
  useEffect(() => {
    const timer = setTimeout(() => { setPages(['']); setQuery(search) }, 250)
    return () => clearTimeout(timer)
  }, [search])
  const params = { cursor, query, warehouse: scoped, ...filters, supplierId: filters.supplier?.value, skuId: filters.sku?.value, supplier: undefined, sku: undefined }
  const { data, error, loading } = useResource(listPath(module.path, params), refresh, onError)
  function startShipment(items) {
    if (new Set(items.map(item => item.warehouseId)).size !== 1) setSelectionError('请按同一仓库选取库存批次')
    else shipment(items)
  }
  async function shipFiltered() {
    setSelecting(true)
    setSelectionError('')
    try {
      const result = await api(listPath('/inventory', { ...params, cursor: '', limit: 50 }))
      if (result.nextCursor) setSelectionError('单据最多 50 个批次，请缩小筛选范围')
      else if (result.items.length) startShipment(result.items)
      else setSelectionError('没有符合筛选条件的可用批次')
    } catch (error) { setSelectionError(error.message); onError(error) }
    finally { setSelecting(false) }
  }
  return <section className="panel">
    <div className="table-tools"><SearchBox value={search} onChange={setSearch} label={module.search} /><span>{data ? `本页 ${data.items.length} 条` : ''}</span></div>
    {['documents', 'suppliers', 'inventory'].includes(kind) && <div className="filter-fields">
      {kind !== 'inventory' && <DateFields from={filters.from || ''} to={filters.to || ''} change={change} />}
      {kind === 'inventory' && <>
        <Picker label="商品" resource="/products" selected={filters.sku} choose={value => change('sku', value)} placeholder="全部商品" />
        <Picker label="供应商" resource="/suppliers" selected={filters.supplier} choose={value => change('supplier', value)} placeholder="全部供应商" />
      </>}
      {kind === 'documents' && <>
        <Picker label="供应商" resource="/suppliers" selected={filters.supplier} choose={value => change('supplier', value)} placeholder="全部" />
        {!finance && <label className="field"><span>单据类型</span><select aria-label="单据类型" value={filters.type || ''} onChange={event => change('type', event.target.value)}>
          <option value="">全部</option>{Object.entries(typeNames).map(([value, label]) => <option key={value} value={value}>{label}</option>)}
        </select></label>}
        <Toggle label="仅待付款" checked={!!filters.outstanding} change={checked => change('outstanding', checked ? 'true' : '')} />
      </>}
      <Button onClick={() => { setFilters(finance ? { type: 'receipt', withSupplier: 'true' } : {}); setPages(['']); setSearch(''); setQuery('') }}>清除筛选</Button>
    </div>}
    <Notice error={error || selectionError} />
    {canShip && <div className="table-tools">
      <Button tone="primary" disabled={!selected.length} onClick={() => startShipment(data.items.filter(item => selected.includes(item.id)))}>出库所选（{selected.length}）</Button>
      <Button disabled={loading || selecting || !data?.items.length} onClick={shipFiltered}>按筛选结果出库</Button>
    </div>}
    {loading ? <Loading /> : data && <DataTable kind={kind} rows={data.items} session={session} open={open} settle={settle} finance={finance}
      selection={canShip ? { selected, group: row => {
        const peers = data.items.filter(item => item.skuId === row.skuId && item.warehouseId === row.warehouseId)
        setSelected(current => [...new Set([...current, ...peers.map(item => item.id)])])
      }, select: id => setSelected(selected.includes(id) ? selected.filter(value => value !== id) : [...selected, id]), ship: item => startShipment([item]) } : null} />}
    <div className="table-footer">
      <span>第 {pages.length} 页</span><Button icon={ChevronLeft} disabled={pages.length === 1 || loading} onClick={() => setPages(pages.slice(0, -1))}>上一页</Button>
      <Button icon={ChevronRight} disabled={!data?.nextCursor || loading} onClick={() => setPages([...pages, data.nextCursor])}>下一页</Button>
    </div>
  </section>
}

function DataTable({ kind, rows, session, open, selection, settle, finance }) {
  if (rows.length === 0) return <Empty description={kind === 'documents' ? '入库或出库过账后，单据会显示在这里。' : '可调整搜索条件后再查找。'} />
  const columns = {
    documents: [
      ['单据编号', row => <button type="button" className="record-link" onClick={() => open(row)}><FileText size={15} />{row.number}</button>],
      ['类型', row => <Status type={row.type} />], ['商品', row => <><strong>{row.lines[0]?.name}</strong><small>{row.lines.length > 1 ? `共 ${row.lines.length} 项` : row.lines[0]?.code}</small></>],
      ['仓库', row => row.warehouse], ['数量明细', row => row.lines.length === 1 ? `${row.lines[0].quantity} ${row.lines[0].unit}` : `${row.lines.length} 项`],
      ['供应商', row => row.supplier || '—'], ['金额（CNY）', row => row.amount || '—'],
      ['业务日期', row => row.businessDate], ...(finance ? [['未付（CNY）', row => row.outstanding || '—'], ['操作', row => <Button onClick={() => open(row)}>结算明细</Button>]] : [['过账时间', row => formatTime(row.postedAt, session.timezone)]]),
    ],
    inventory: [
      ...(selection ? [['选择', row => <input type="checkbox" aria-label={`选择 ${row.name} ${row.serial || row.receiptNumber}`} checked={selection.selected.includes(row.id)} onChange={() => selection.select(row.id)} />]] : []),
      ['商品', row => <><strong>{row.name}</strong><small>{[row.specification, row.code].filter(Boolean).join('　')}{row.serial && ` · ${row.serialLabel} ${row.serial}`}</small></>], ['入库批次', row => row.receiptNumber],
      ['供应商', row => row.supplier || '—'], ['仓库', row => row.warehouse],
      ['可用数量', row => `${row.quantity} ${row.unit}`], ['库存金额（CNY）', row => row.priced ? row.stockValue : '待补价格'],
      ...(selection ? [['操作', row => <div className="scope-row"><Button onClick={() => selection.ship(row)}>出库</Button>
        {row.serial && rows.some(other => other.id !== row.id && other.skuId === row.skuId && other.warehouseId === row.warehouseId) &&
          <Button onClick={() => selection.group(row)}>选同商品</Button>}</div>]] : []),
    ],
    warehouses: [['仓库名称', row => <strong>{row.name}</strong>], ['仓库编码', row => row.code], ['地址', row => row.address || '—'],
      ...(session.user.role === 'admin' ? [['操作', row => <Button onClick={() => open(row)}>编辑</Button>]] : [])],
    products: [['商品名称', row => <strong>{row.name}</strong>], ['规格', row => row.specification || '—'], ['SKU 编码', row => row.code], ['商品条码', row => row.barcode || row.productBarcode || '—'],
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

function DocumentDetail({ item, session, today, close, reverse, onError, finance }) {
  const [target, setTarget] = useState(item.id)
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
  const jump = id => { setEditing(null); setTarget(id) }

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
  return <Dialog width={910} title={`${typeNames[detail?.type || item.type]}单 · ${detail?.number || item.number}`} close={close} locked={busy || paying}>
    <div className="dialog-body document-body">
      <Notice error={error || printError} />
      {loading && <Loading />}
      {detail && <>
        {!editing && finance && detail.type === 'receipt' && detail.supplierId && <Payments key={detail.id} item={detail} today={today}
          admin={session.user.role === 'admin'} refresh={refresh} changed={() => setRefresh(value => value + 1)} onError={onError} lock={setPaying} />}
        <div className={`stock-print paper-${print.paper}`}>
          <h2 className="print-heading">{session.organizationName}　{typeNames[detail.type]}单　{detail.number}</h2>
          <p className="document-meta"><Status type={detail.type}>{detail.reversedById ? '已冲销' : '已过账'}</Status>
            <span>{detail.businessDate}</span><span>仓库 {detail.warehouse}</span>{detail.supplier && <span>供应商 {detail.supplier}</span>}
            {detail.dueDate && <span>到期 {detail.dueDate}</span>}</p>
          <div className="table-scroll"><table className="document-table"><thead><tr>
            <th>商品 / SKU</th><th>数量</th>{detail.type !== 'receipt' && <th>来源批次</th>}{print.prices && <><th>单价</th><th>金额</th></>}{print.fields && <th>附加信息</th>}
          </tr></thead><tbody>{detail.lines.map(line => <tr key={line.id}>
            <td><strong>{line.name}</strong><small>{line.code}</small>{line.serial && <small>{line.serialLabel} · {line.serial}</small>}</td><td>{line.quantity} {line.unit}</td>
            {detail.type !== 'receipt' && <td>{line.sourceDocumentId ? <button type="button" className="record-link" onClick={() => jump(line.sourceDocumentId)}>{line.sourceNumber}</button> : '—'}
              {line.sourceSupplier && <small>{line.sourceSupplier}</small>}</td>}
            {print.prices && <><td>{line.unitPrice || '—'}</td><td>{line.amount || '—'}</td></>}
            {print.fields && <td>{line.customFields.filter(field => field.value).map(field => <small key={field.name}>{field.name} · {fieldValue(field)}</small>)}</td>}
          </tr>)}</tbody></table></div>
          {print.prices && <p>合计（CNY） <strong>{detail.amount || '待补价格'}</strong>
            {detail.outstanding && ` · 已付 ${detail.paid} · 未付 ${detail.outstanding}`}</p>}
          {detail.note && <p>备注 {detail.note}</p>}
          <p className="document-meta"><span>经办 {detail.actor}</span>{print.signature && <span className="print-heading">经办签字 ____________　复核签字 ____________</span>}</p>
        </div>
        {editing ? <form id="document-amendment" className="amendment" onSubmit={save}>
          <h3>更正单据资料</h3>
          <div className="form-grid">
            <Field label="修改原因" value={editing.reason} change={reason => setEditing({ ...editing, reason })} required maxLength={80} />
            <Field label="单据备注" value={editing.note} change={note => setEditing({ ...editing, note })} />
            {detail.supplierId && <Field label="付款到期日" type="date" min={detail.businessDate} value={editing.dueDate} change={dueDate => setEditing({ ...editing, dueDate })} />}
          </div>
          {editing.lines.map((line, i) => {
            const change = patch => setEditing({ ...editing, lines: editing.lines.map((entry, index) => index === i ? { ...entry, ...patch } : entry) })
            return <section className="editor-line" key={line.id}><strong>{detail.lines[i].name} · {detail.lines[i].quantity} {detail.lines[i].unit}</strong>
              <Field label="更正单价（CNY）" value={line.unitPrice} change={unitPrice => change({ unitPrice })} inputMode="decimal" disabled={detail.paid !== '0.00'} />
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
            {detail.reversesId && <Button onClick={() => jump(detail.reversesId)}>查看原单</Button>}
            {detail.reversedById && <Button onClick={() => jump(detail.reversedById)}>查看冲销单</Button>}
          </div>
        </div>}
      </>}
    </div>
    <footer className="dialog-actions">
      {editing ? <>
        <Button disabled={busy} onClick={() => { setEditing(null); setPrintError(null) }}>取消修改</Button>
        <Button tone="primary" type="submit" form="document-amendment" disabled={busy}>{busy ? '正在保存…' : '保存修改'}</Button>
      </> : <>
        {editable && <Button tone="danger" disabled={paying} onClick={() => reverse(detail)}>冲销</Button>}
        {editable && <Button disabled={paying} onClick={edit}>更正资料 / 价格</Button>}
        {detail && !loading && <Button icon={Printer} tone="primary" onClick={() => { setPrintError(null); printDocument().catch(setPrintError) }}>打印单据</Button>}
      </>}
    </footer>
  </Dialog>
}

function Operation({ action, warehouse, close, saved, onError }) {
  const { kind, item } = action
  const reversing = kind === 'reversal'
  const user = kind === 'users'
  const [fields, setFields] = useState({ name: item?.name || '', unit: item?.unit || '件', address: item?.address || '', productBarcode: '', username: '',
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
      ...(kind === 'products' ? { unit: fields.unit, customFields: fields.customFields, receiptFields: fields.receiptFields,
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
            {kind === 'products' && field('unit', '基本单位', { required: true, maxLength: 16 })}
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
            <CustomFields title="商品自定义字段" fields={fields.customFields} change={value => set('customFields', value)} disabled={busy} />
            <CustomFields title="入库信息模板" fields={fields.receiptFields} change={value => set('receiptFields', value)} disabled={busy} />
          </>}
          {kind === 'suppliers' && <>
            <ReceivingFields accounts={accounts} change={setAccounts} importing={delta => setPendingImports(value => value + delta)} disabled={busy || !profileReady} />
            <CustomFields fields={fields.customFields} change={value => set('customFields', value)} disabled={busy} />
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

function FinanceWorkspace({ session, warehouse, refresh, onError, settlement, open, statement, pay }) {
  const [tab, setTab] = useState(settlement ? 'payments' : 'overview')
  return <>
    <div className="scope-row">
      <Button tone={tab === 'overview' ? 'primary' : undefined} onClick={() => setTab('overview')}>财务概览</Button>
      <Button tone={tab === 'payments' ? 'primary' : undefined} onClick={() => setTab('payments')}>供应商结算</Button>
      <Button icon={FileText} onClick={statement}>制单 · 供应商入库汇总</Button>
      {session.user.role === 'admin' && <Button onClick={pay}>登记供应商付款</Button>}
    </div>
    {tab === 'payments' ? <Records kind="documents" finance session={session} warehouse={warehouse} refresh={refresh}
      onError={onError} settlement={settlement} open={open} /> : <Finance warehouse={warehouse} refresh={refresh} onError={onError} />}
  </>
}

function Statement({ supplier, warehouse, today, onError, close, pay }) {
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

  return <Dialog title={sheet ? '预览 · 供应商入库汇总' : '制单 · 供应商入库汇总'} width={sheet ? 900 : 540} close={close} locked={busy}>
    <div className="dialog-body">
      <Notice error={error} />
      {sheet ? <>
        <div className={`stock-print statement paper-${paper}`}>
          <div className="statement-heading"><h2 className="print-heading">供应商入库汇总</h2>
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
    <footer className="dialog-actions">
      {sheet ? <><Button onClick={() => { setSheet(null); setError(null) }}>修改范围</Button>
        {pay && <Button disabled={Number(sheet.outstanding) <= 0} onClick={() => pay({ vendor, from: sheet.from, to: sheet.to })}>去结算</Button>}
        <Button tone="primary" icon={Printer} disabled={!sheet.documents} onClick={() => printDocument().catch(setError)}>打印汇总</Button></>
        : <Button type="submit" form="statement-form" tone="primary" disabled={busy || !vendor || !today}>{busy ? '生成中…' : '生成预览'}</Button>}
    </footer>
  </Dialog>
}

function Finance({ warehouse, refresh, onError }) {
  const [dates, setDates] = useState({ from: '', to: '' })
  const [filter, setFilter] = useState({})
  const { data, error, loading } = useResource(listPath('/finance', { warehouse, ...filter }), refresh, onError)
  const metrics = data && [
    ['当前已计价库存', data.stockValue], ['当前供应商欠款', data.outstanding],
    ['入库金额', data.totals.receipts], ['出库金额', data.totals.shipments],
    ['已计价出库成本', data.totals.shipmentCost], ['销售毛利', data.totals.grossProfit],
    ['供应商净付款', data.totals.payments],
  ]
  return <section className="panel">
    <form className="filter-fields" onSubmit={event => { event.preventDefault(); setFilter({ ...dates, to: dates.to || data?.today || '' }) }}>
      <DateFields {...dates} change={(name, value) => setDates(previous => ({ ...previous, [name]: value }))} />
      <Button type="submit">查询</Button>
      <Button onClick={() => { setDates({ from: '', to: '' }); setFilter({}) }}>今天</Button>
    </form>
    <Notice error={error} />
    {loading ? <Loading /> : data && <>
      <div className="panel-head"><div><h2>{data.from === data.to ? data.from : data.from + ' 至 ' + data.to}</h2>
        <p>{data.currency} · {data.timezone} · 更新于 {formatTime(data.updatedAt, data.timezone)}</p></div></div>
      <div className="finance-metrics">{metrics.map(([label, amount]) => <div key={label}><span>{label}</span><strong>{amount || '成本或售价缺失'}</strong></div>)}</div>
      {(data.unpricedBalances > 0 || data.totals.unpricedReceipts > 0 || data.totals.incompleteShipments > 0) &&
        <p className="panel-foot">未计价库存 {data.unpricedBalances} 项 · 未定价入库 {data.totals.unpricedReceipts} 笔 · 金额或成本不全的出库 {data.totals.incompleteShipments} 笔</p>}
      <div className="table-scroll"><table><thead><tr>{['业务日期', '入库金额', '出库金额', '出库成本', '销售毛利', '供应商净付款'].map(label =>
        <th key={label} scope="col">{label}</th>)}</tr></thead><tbody>{data.days.map(day =>
        <tr key={day.date}>{[day.date, day.receipts, day.shipments, day.shipmentCost, day.grossProfit || '—', day.payments].map((value, index) =>
          <td className="numeric" key={index}>{value}</td>)}</tr>)}</tbody></table></div>
    </>}
  </section>
}

function Payments({ item, today, admin, refresh, changed, onError, lock }) {
  const [cursor, setCursor] = useState('')
  const [payment, setPayment] = useState(null)
  const [fields, setFields] = useState({ amount: '', method: 'bank', reference: '', businessDate: '', note: '' })
  const [busy, setBusy] = useState(false)
  const [problem, setProblem] = useState(null)
  const pending = useRef(null)
  const path = '/documents/' + item.id + '/payments'
  const { data, error } = useResource(listPath(path, { cursor, limit: 10 }), refresh, onError)
  const set = (name, value) => setFields(previous => ({ ...previous, [name]: value }))

  async function submit() {
    const target = payment === 'new' ? path : path + '/' + payment.id + '/reverse'
    const body = payment === 'new' ? fields : { note: fields.note }
    const fingerprint = JSON.stringify([target, body])
    if (pending.current?.fingerprint !== fingerprint) pending.current = { fingerprint, key: newRequestKey() }
    setBusy(true)
    lock(true)
    setProblem(null)
    try {
      await api(target, { method: 'POST', body, key: pending.current.key })
      pending.current = null
      setPayment(null)
      setCursor('')
      changed()
    } catch (error) {
      setProblem(error)
      onError(error)
    } finally {
      setBusy(false)
      lock(false)
    }
  }

  function start(value) {
    setFields({ amount: value === 'new' ? item.outstanding : '', method: 'bank', reference: '', businessDate: today, note: '' })
    setProblem(null)
    setPayment(value)
  }

  return <section className="payments">
    <h3>供应商结算</h3>
    <p>{!item.amount ? '补齐入库商品价格后可登记付款。' : item.reversedById ? '入库单已冲销' :
      `应付 ${item.amount} CNY　已付 ${item.paid} CNY　未付 ${item.outstanding} CNY`}</p>
    <Notice error={error} />
    {data?.items.map(row => <div className="payment-row" key={row.id}>
      <span>{row.businessDate} · {row.reversesId ? '付款冲销' : paymentMethods[row.method]} · {row.amount} CNY {row.settlementNumber} {row.receivingName} {row.receivingTail && `尾号 ${row.receivingTail}`} {row.reference} {row.note} {row.reversedById && '（已冲销）'}</span>
      {admin && !payment && !row.reversesId && !row.reversedById && <Button onClick={() => start(row)}>冲销付款</Button>}
    </div>)}
    {cursor && <Button onClick={() => setCursor('')}>最新付款</Button>}
    {data?.nextCursor && <Button onClick={() => setCursor(data.nextCursor)}>更早付款</Button>}
    {admin && !payment && Number(item.outstanding) > 0 && <Button onClick={() => start('new')}>登记付款</Button>}
    {payment && <div className="payment-entry">
      <Notice error={problem} />
      {payment === 'new' && <div className="form-grid">
        <Field label="付款金额（CNY）" inputMode="decimal" value={fields.amount} change={value => set('amount', value)} />
        <SelectField label="付款方式" value={fields.method} change={value => set('method', value)} choices={paymentMethods} />
        <Field label="付款参考号（可选）" value={fields.reference} change={value => set('reference', value)} />
        <Field label="付款日期" type="date" min={item.businessDate} max={today} value={fields.businessDate} change={value => set('businessDate', value)} />
      </div>}
      <Field label={payment === 'new' ? '付款备注' : '付款冲销原因'} value={fields.note} change={value => set('note', value)} />
      <div className="payment-row"><Button disabled={busy} onClick={() => setPayment(null)}>取消</Button>
        <Button disabled={busy} tone="primary" onClick={submit}>{payment === 'new' ? '确认付款' : '确认冲销付款'}</Button></div>
    </div>}
  </section>
}

createRoot(document.getElementById('root')).render(!desktop && window.location.pathname === '/passkey' ? <PasskeyBrowser /> : <App />)
