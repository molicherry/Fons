import React, {Component, useCallback, useEffect, useLayoutEffect, useRef, useState, type ReactNode} from 'react'
import {createRoot} from 'react-dom/client'
import {ShellContext,createAPI,createScope,type Activate,type UIPlugin,type UIIdentity} from '@fons/web'

type Item={
  id:string,contract:{id:string,version:string},binding_id:string,binding_revision:string,
  component:string,entry_url:string,style_urls:string[],props_schema:unknown
}
type Plugin={plugin_id:string,release:string,generation:string,contributions:Item[]}
type Manifest={application_id:string,manifest_revision:string,api_contracts:Record<string,string>,plugins:Plugin[]}
type View={data:Manifest,session:string,subject:string,role:'editor'|'reader'}
type Load=(url:string)=>Promise<{activate?:Activate}>
type ReadManifest=()=>Promise<View|null>
type Slot={view:View,plugin:Plugin,item:Item,recordId:string,load:Load,invalid:(reason:string)=>void}
const validId=/^[a-z][a-z0-9-]{0,39}$/
const paths={
 pen:'M13 5H5a2 2 0 0 0-2 2v12a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2v-8M17.5 3.5a2.12 2.12 0 0 1 3 3L11 16l-4 1 1-4Z',
 blocks:'M3 3h7v7H3zM14 3h7v7h-7zM3 14h7v7H3zM14 14h7v7h-7z',
 plus:'M12 5v14M5 12h14',close:'m6 6 12 12M6 18 18 6',
 file:'M6 3h8l5 5v12a1 1 0 0 1-1 1H6a1 1 0 0 1-1-1V4a1 1 0 0 1 1-1ZM14 3v6h5M8.5 12h7M8.5 16h5',
 moon:'M20.6 14.3A9 9 0 0 1 9.7 3.4 9 9 0 1 0 20.6 14.3Z',
 sun:'M17 12a5 5 0 1 1-10 0 5 5 0 1 1 10 0M12 2v2m0 16v2M2 12h2m16 0h2M5 5l1 1m12 12 1 1M5 19l1-1M18 6l1-1',
 exit:'M10 4H5a1 1 0 0 0-1 1v14a1 1 0 0 0 1 1h5m-2-8h13m-5-5 5 5-5 5',
 arrow:'M9 5l7 7-7 7',reload:'M20 11a8 8 0 1 0-2 6M20 4v7h-7',
 menu:'M4 6h16M4 12h16M4 18h16',
 spark:'M10 4q-1 9-8 10 7 1 8 8 1-7 8-8-7-1-8-10ZM18 2v7m-3.5-3.5h7',
 server:'M3 4h18v6H3zM3 14h18v6H3zM6 7h1M6 17h1',
}
function Icon({name}:{name:keyof typeof paths}){
  return <svg viewBox="0 0 24 24" aria-hidden="true"><path d={paths[name]}/></svg>
}

class Boundary extends Component<{children:ReactNode},{failed:boolean}>{
  state={failed:false}
  static getDerivedStateFromError(){return {failed:true}}
  render(){return this.state.failed?<Unavailable/>:this.props.children}
}
function Unavailable(){
  return <div className="unavailable" role="alert"><Icon name="blocks"/><b>此插件暂不可用</b><span>请检查制品和版本兼容性。</span></div>
}
const styles=new Map<string,{node:HTMLLinkElement,ready:Promise<void>,refs:number}>()
function style(url:string,scope:ReturnType<typeof createScope>['scope']){
  let record=styles.get(url)
  if (!record) {
    const node=document.createElement('link')
    node.rel='stylesheet'
    node.href=url
    node.dataset.fonsStyle=url
    const ready=new Promise<void>((ok,fail)=>{
      node.onload=()=>ok()
      node.onerror=()=>fail(Error('Style unavailable'))
    })
    record={node,ready,refs:0}
    styles.set(url,record)
    document.head.appendChild(node)
  }
  record.refs++
  scope.onDispose(()=>{
    if (--record.refs===0){ record.node.remove();styles.delete(url) }
  })
  return record.ready
}

function Contribution({view,plugin,item,load,recordId,invalid}:Slot) {
  const [mount]=useState(()=>createScope())
  const [failure,setFailure]=useState(false)
  const [entry,setEntry]=useState<UIPlugin['components'][string]>()
  const [identity]=useState<UIIdentity>(()=>Object.freeze({
    pluginId:plugin.plugin_id,release:plugin.release,generation:plugin.generation,
    contributionId:item.id,bindingId:item.binding_id,bindingRevision:item.binding_revision,
    mountId:crypto.randomUUID()
  }))
  const owner=useRef<UIIdentity|null>(identity)
  useLayoutEffect(()=>()=>{owner.current=null;mount.abort()},[mount])
  useEffect(()=>{
    const current=()=>owner.current===identity
    const {scope}=mount
    const prefix='/assets/plugins/'+plugin.release+'/'
    const api=createAPI({identity,scope,current,session:view.session,application:view.data.application_id,contracts:view.data.api_contracts,invalid})
    async function open(){
      if (!/^sha256:[a-f0-9]{64}$/.test(plugin.release)||item.entry_url!==prefix+'entry.js'||
        item.style_urls.some(url=>!url.startsWith(prefix)||!/^[-_A-Za-z0-9]+\.css$/.test(url.slice(prefix.length)))||
        item.contract.version!=='1.0.0'||!validId.test(recordId)) throw Error('Invalid contribution')
      const [module]=await Promise.all([load(item.entry_url),...item.style_urls.map(url=>style(url,scope))])
      if (!current()) return
      if (typeof module.activate!=='function') throw Error('No activate export')
      const result=await module.activate(Object.freeze({identity,scope,api}))
      if (!current()) return
      const C=result.components[item.component]
      if (!Object.hasOwn(result.components,item.component)||typeof C!=='function') throw Error('No component')
      setEntry(()=>C)
    }
    let deadline=window.setTimeout(()=>{
      if(current()){setFailure(true);mount.abort();owner.current=null;void mount.dispose().catch(()=>invalid('DISPOSAL'))}
    },5000)
    open().catch(()=>{
      if(current()){setFailure(true);mount.abort();owner.current=null;void mount.dispose().catch(()=>invalid('DISPOSAL'))}
    }).finally(()=>clearTimeout(deadline))
    return ()=>{clearTimeout(deadline);void mount.dispose().catch(()=>invalid('DISPOSAL'))}
  },[])
  if (failure) return <Unavailable/>
  if (!entry) return <div className="unavailable" aria-busy>正在加载插件…</div>
  // The registered record slot accepts exactly this one well-formed key.
  const C=entry
  return <C value={Object.freeze({recordId})}/>
}
function Modal({title,close,children}:{title:string,close:()=>void,children:ReactNode}){
  const ref=useRef<HTMLDialogElement>(null)
  useEffect(()=>{const el=ref.current!;el.showModal();return()=>el.close()},[])
  return <dialog ref={ref} onCancel={close} aria-label={title} onClick={e=>{if(e.target===ref.current)close()}}>
    <section><header><h2>{title}</h2><button className="icon" aria-label="关闭" onClick={close}><Icon name="close"/></button></header>
    {children}</section>
  </dialog>
}
function exitSession(view:View) {
  // Do not retain protected retry inputs under a different identity.
  for(let i=sessionStorage.length-1;i>=0;i--){
    const k=sessionStorage.key(i)!
    if(k.startsWith(JSON.stringify(['fons.pending/v1',view.data.application_id,view.session]).slice(0,-1)+',')) sessionStorage.removeItem(k)
  }
  location.reload()
}
function Workspace({initial,read,load}:{initial:View,read:ReadManifest,load:Load}){
  const [view,setView]=useState(initial)
  const [issue,setIssue]=useState('')
  const [theme,setTheme]=useState<'dark'|'light'>(()=>localStorage.getItem('fons.theme')==='dark'?'dark':'light')
  const [modal,setModal]=useState<'record'|'plugins'|null>(null)
  const [drawer,setDrawer]=useState(false)
  const [name,setName]=useState('')
  const recordFromURL=()=>validId.test(location.hash.slice(1))?location.hash.slice(1):'welcome'
  const [recordId,setRecordId]=useState(recordFromURL)
  const [recent,setRecent]=useState([recordId])
  const seq=useRef(0)
  useEffect(()=>{
    document.documentElement.dataset.theme=theme
    localStorage.setItem('fons.theme',theme)
  },[theme])
  const navigate=useCallback((id:string)=>{
    if (!validId.test(id)) return
    setDrawer(false);setModal(null);setName('')
    if (location.hash!=='#'+id) location.hash=id
    setRecordId(id)
    setRecent(prev=>[id,...prev.filter(x=>x!==id)].slice(0,8))
  },[])
  useEffect(()=>{
    const change=()=>navigate(recordFromURL())
    window.addEventListener('hashchange',change)
    return ()=>window.removeEventListener('hashchange',change)
  },[navigate])
  const invalid=useCallback((reason:string)=>{
    if (reason==='UNAUTHENTICATED'||reason==='FORBIDDEN') {exitSession(initial);return}
    setIssue(reason)
  },[])
  async function reload() {
    const request=++seq.current
    if (issue==='DISPOSAL'){location.reload();return}
    try{
      const next=await read()
      if (request!==seq.current) return
      if (!next||next.session!==initial.session) {exitSession(initial);return}
      setView(next)
      setIssue('');setModal(null)
    }catch{setIssue('DISPOSAL')}
  }
  async function leave() {
    const response=await fetch('/api/fons/v1/session',{method:'DELETE',headers:{'X-Fons-Session':view.session}})
    if (response.ok||response.status===401) exitSession(initial)
    else setIssue('DISPOSAL')
  }
  const {data}=view
  const items=data.plugins.flatMap(plugin=>plugin.contributions.map(item=>({plugin,item})))
  const visible=['workspace.editor','workspace.inspector'].flatMap(slot=>items.filter(({item})=>item.contract.id===slot))
  const close=()=>setModal(null)
  return <ShellContext.Provider value={{recordId,theme,navigate}}>
    <div className="app">
      {drawer&&<button className="scrim" aria-label="收起边栏" onClick={()=>setDrawer(false)}/>}
      <aside className={drawer?'open':''}>
        <div className="brand">
          <svg viewBox="0 0 36 36" className="brand-logo" aria-hidden><rect width="36" height="36" rx="10" fill="#126553"/><path fill="#c4f394" d="M9 9h20l-4 5H9zm0 8h14l-4 5h-4v6H9z"/></svg>Fons
        </div>
        <nav>
          <small>工作区</small>
          <button className="selected" onClick={()=>navigate(recordId)}><Icon name="pen"/>文本处理</button>
          <button onClick={()=>{setModal('plugins');setDrawer(false)}}><Icon name="blocks"/>已启用插件<span className="qty">{data.plugins.length}</span></button>
          <small className="recent">最近访问</small>
          {recent.map(id=><button onClick={()=>navigate(id)} className={'recent-item '+(recordId===id?'current':'')} key={id}>
            <Icon name="file"/><span>{id}</span>
          </button>)}
        </nav>
        <div className="account"><b>{view.subject[0].toUpperCase()}</b><div><strong>{view.subject}</strong><span>{view.role==='editor'?'编辑者':'只读访问'}</span></div>
          <button className="icon" title="退出工作区" aria-label="退出工作区" onClick={()=>void leave()}><Icon name="exit"/></button>
        </div>
      </aside>
      <main>
        <header className="toolbar">
          <button className="mobile icon" aria-label="打开边栏" onClick={()=>setDrawer(true)}><Icon name="menu"/></button>
          <div className="crumb">文本处理 <Icon name="arrow"/><strong>{recordId}</strong></div>
          <div className="tools">
            <button className="icon" aria-label="重新加载插件" title="重新加载插件" onClick={()=>void reload()}><Icon name="reload"/></button>
            <button className="icon" aria-label="切换主题" title="切换主题" onClick={()=>setTheme(theme==='light'?'dark':'light')}><Icon name={theme==='light'?'moon':'sun'}/></button>
          </div>
        </header>
        <section className="surface">
          <div className="page-title">
            <div><h1>文本处理</h1><p>去除首尾空格，将英文字母转换成大写。</p></div>
            <button className="primary" onClick={()=>setModal('record')}><Icon name="plus"/>新建记录</button>
          </div>
          {issue&&<div className="banner" role="alert">{issue==='DISPOSAL'?'请刷新页面以重新建立工作区。':'工作区版本已变更，请加载最新版本。'}
            <button onClick={()=>void reload()}>立即刷新</button></div>}
          {!issue&&<div className={'cards '+(visible.length===1?'single':'')}>
            {visible.map(({plugin,item})=>{
              const key=[view.session,data.manifest_revision,plugin.plugin_id,plugin.generation,item.id,item.binding_revision,recordId].join('/')
              return <Boundary key={key}><Contribution {...{view,plugin,item,recordId,load,invalid}}/></Boundary>
            })}
            {!visible.length&&<div className="unavailable"><Icon name="blocks"/><b>尚未启用文本插件</b><span>请通过本机管理通道安装和启用插件，再重新加载。</span></div>}
          </div>}
          <div className="strip"><Icon name="server"/><span>本地工作区</span><i/>{data.application_id}
            <button onClick={()=>setModal('plugins')}>查看插件 <Icon name="arrow"/></button>
          </div>
        </section>
      </main>
      {modal==='record'&&<Modal title="新建或打开记录" close={close}>
        <form onSubmit={e=>{e.preventDefault();navigate(name)}}>
          <label htmlFor="record">记录名称</label>
          <input autoFocus id="record" value={name} onChange={e=>setName(e.target.value)} maxLength={40} placeholder="例如 project-notes"/>
          <p>用小写字母开头，可包含数字和短横线。首次保存时创建记录。</p>
          <button className="primary" disabled={!validId.test(name)}>打开记录 <Icon name="arrow"/></button>
        </form>
      </Modal>}
      {modal==='plugins'&&<Modal title="已启用插件" close={close}>
        {data.plugins.map(p=><article key={p.plugin_id}><Icon name="blocks"/><div><b>{p.plugin_id}</b>
          <span>{p.contributions.map(x=>x.component+' · v'+x.contract.version+' · 绑定 '+x.binding_revision).join(', ')}</span>
          <code>{p.release.slice(0,27)}…</code></div></article>)}
        <p>插件由本机管理员安装。重新加载以检查最新启用状态。</p>
        <button className="primary" onClick={()=>void reload()}><Icon name="reload"/>重新加载</button>
      </Modal>}
    </div>
  </ShellContext.Provider>
}
export function mount(view:View,read:ReadManifest,load:Load) {
  if (React.version!=='19.3.1') throw Error('Runtime version mismatch')
  createRoot(document.getElementById('root')!).render(<Workspace initial={view} read={read} load={load}/>)
}
