import {useEffect, useRef, useState} from 'react'
import {APIError, useRoute, useTheme, type Activate, type Connection} from '@fons/web'

const query = 'example.workspace.get'
const put = 'example.transform.put'
type RecordView = {record_id:string, revision:string, text:string}
const example = '  Simple tools make room for better ideas.  '
const bytes = (text:string) => new TextEncoder().encode(text).length

export const activate: Activate = async ({api, identity, scope}) => {
  function Editor({value}:{value:unknown}) {
    const {recordId,navigate} = useRoute()
    const theme = useTheme()
    const [text,setText] = useState('')
    const [revision,setRevision] = useState('')
    const [connection,setConnection] = useState<Connection>('loading')
    const [notice,setNotice] = useState('')
    const [pending,setPending] = useState(() => api.pending(put))
    const saved = pending ? api.pendingRequest<{record_id:string,text:string}>(put) : null
    const [busy,setBusy] = useState(false)
    const [latest,setLatest] = useState<RecordView>()
    const dirty = useRef(false)
    const area = useRef<HTMLTextAreaElement>(null)
    const conflict = latest && revision && BigInt(latest.revision)>BigInt(revision)
    const size=bytes(text)

    function apply(snapshot:RecordView) {
      dirty.current=false
      setRevision(snapshot.revision)
      setText(snapshot.text)
    }
    useEffect(() => api.watch<RecordView>(query,{record_id:recordId},data=>{
      setLatest(data)
      if (!dirty.current) apply(data)
      else setRevision(previous=>previous||data.revision)
    },setConnection),[recordId])

    async function save(reconcile:boolean,retry=false) {
      if (busy) return
      setBusy(true)
      setNotice('')
      try {
        const result = reconcile ? await api.reconcile<RecordView>(put,retry) :
          await api.command<RecordView>(put,{record_id:recordId, expected_revision:revision, text})
        if (!result || scope.signal.aborted) return
        if (result.record_id===recordId) {
          apply(result)
          setLatest(previous=>previous&&BigInt(previous.revision)>BigInt(result.revision)?previous:result)
        }
        setNotice('已保存至 '+result.record_id+' · v'+result.revision)
      } catch (e) {
        if (scope.signal.aborted) return
        const code=e instanceof APIError?e.code:''
        if (e instanceof APIError && e.code==='STALE_PLAN' && e.action==='requery' && saved) {
          edit(saved.input.text)
          setNotice('旧绑定已失效，原操作无回执。请复核草稿后再运行。')
          return
        }
        setNotice(code==='CONFLICT'?'记录已变化，请先加载最新版本':
          code==='STALE_PLAN'||code==='UNSUPPORTED_VERSION'?'版本已变更，请刷新工作区':
          code==='NOT_FOUND'?'暂无回执。可用原编号重试，或稍后再次核对。':
          api.pending(put)?'保存结果待确认，请核对原操作':'暂时无法保存，请检查连接和权限')
      } finally {
        if (!scope.signal.aborted) {setBusy(false);setPending(api.pending(put))}
      }
    }
    function edit(next:string) {
      dirty.current=true
      setNotice('')
      setText(next)
    }
    if ((value as {recordId:string}).recordId!==recordId) return null
    return <section className="fe-card" data-slot="editor" data-theme={theme} data-mount={identity.mountId} data-route={recordId}>
      <div className="fe-heading">
        <h2><svg viewBox="0 0 24 24" aria-hidden><path d="M13 5H5a2 2 0 0 0-2 2v12a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2v-8M17.5 3.5a2.12 2.12 0 0 1 3 3L11 16l-4 1 1-4Z"/></svg>输入文本</h2>
        <button type="button" className="fe-quiet" disabled={busy || pending} onClick={()=>{edit(example);area.current?.focus()}}>填入示例</button>
      </div>
      <div className="fe-area">
        <textarea ref={area} value={text} disabled={busy||pending||!revision} onChange={e=>edit(e.target.value)}
          aria-label="输入文本" placeholder="输入或粘贴要处理的内容…" spellCheck={false}
          onKeyDown={e=>{if ((e.metaKey||e.ctrlKey)&&e.key==='Enter'&&size>0&&size<=1024&&!conflict) void save(false)}}/>
        <div className="fe-meta">
          <span className={size>1024?'fe-bad':''}>{size} / 1,024 字节</span>
          <button type="button" disabled={!text||busy||pending} onClick={()=>{edit('');area.current?.focus()}}>清空</button>
        </div>
      </div>
      <div className="fe-controls">
        <div role="status" className="fe-status">
          {pending ? '有一笔操作待核对' : conflict ? '已有更新的版本' : notice || (connection==='live'?'Ctrl + Enter 快速运行':'正在同步…')}
        </div>
        {saved && saved.input.record_id!==recordId ? <button type="button" className="fe-run" onClick={()=>navigate(saved.input.record_id)}>打开待核对记录</button> :
        pending ? <div className="fe-actions"><button className="fe-quiet" disabled={busy} onClick={()=>void save(true)}>核对结果</button>
          <button className="fe-run" disabled={busy} onClick={()=>void save(true,true)}>核对并重试</button></div> :
        conflict ? <button className="fe-run" onClick={()=>latest&&apply(latest)}>加载最新版本</button> :
        <button type="button" className="fe-run" disabled={busy||!revision||size===0||size>1024} onClick={()=>void save(false)}>
          {busy?'保存中…':'运行并保存'}<svg viewBox="0 0 24 24" aria-hidden><path d="M4 12h16m-6-6 6 6-6 6"/></svg>
        </button>}
      </div>
      {pending&&notice&&<p className="fe-notice">{notice}</p>}
    </section>
  }
  return {components:{Editor}}
}
