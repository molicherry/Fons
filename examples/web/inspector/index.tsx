import {useEffect,useState} from 'react'
import {useRoute,useTheme,type Activate,type Connection} from '@fons/web'

type RecordView = {record_id:string,text:string,revision:string}
const state:Record<Connection,string> = {loading:'加载中',live:'实时同步',retrying:'重新连接',revoked:'权限已失效',error:'同步中断'}

export const activate:Activate=async ({api,identity,scope})=>{
  function Inspector({value}:{value:unknown}) {
    const {recordId}=useRoute()
    const theme=useTheme()
    const [sync,setSync]=useState<Connection>('loading')
    const [item,setItem]=useState<RecordView>()
    const [copy,setCopy]=useState('复制')
    useEffect(()=>api.watch<RecordView>('example.workspace.get',{record_id:recordId},view=>{
      setItem(view)
      setCopy('复制')
    },status=>{setSync(status);if(status==='revoked')setItem(undefined)}),[recordId])
    const ready=item&&item.revision!=='0'
    const chars=[...(item?.text||'')].length
    async function copyText(){
      if (!item) return
      try{await navigator.clipboard.writeText(item.text);if(!scope.signal.aborted)setCopy('已复制')}
      catch{if(!scope.signal.aborted)setCopy('请手动复制')}
    }
    if ((value as {recordId:string}).recordId!==recordId) return null
    return <section className="fi-card" data-slot="inspector" data-mount={identity.mountId} data-theme={theme} data-route={recordId}>
      <div className="fi-header">
        <h2><svg viewBox="0 0 24 24" aria-hidden><path d="M10 3H5a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h14a2 2 0 0 0 2-2v-5M7 14l4 3 7-9M18 2v5m-2.5-2.5h5"/></svg>处理结果</h2>
        <span className={'fi-sync '+sync} role="status">{state[sync]}</span>
      </div>
      <div className="fi-result">
        {ready?<output data-output="text">{item.text}</output>:
        <div className="fi-empty">
          <svg viewBox="0 0 112 90" aria-hidden>
            <path d="M13 68h88" stroke="currentColor" opacity=".22"/>
            <rect x="22" y="16" width="47" height="52" rx="6" transform="rotate(-12 45 43)" fill="var(--tint)" stroke="currentColor"/>
            <rect x="38" y="13" width="50" height="57" rx="6" fill="var(--paper)" stroke="currentColor"/>
            <path d="M50 28h26M50 36h26M50 44h15M50 52h8" opacity=".6"/>
            <path d="M81 42c1 11 6 16 15 17-10 1-14 6-15 17-1-11-6-16-16-17 10-1 15-6 16-17Z" fill="var(--tint)" stroke="currentColor"/>
          </svg>
          <strong>{sync==='loading'?'正在读取…':'等待运行'}</strong>
          <span>保存后，最新结果会显示在这里</span>
        </div>}
      </div>
      <div className="fi-footer">
        <div>{ready?'v'+item.revision:'未保存'}<span/> {chars} 个字符</div>
        <button type="button" disabled={!ready} onClick={()=>void copyText()}>
          <svg viewBox="0 0 24 24" aria-hidden><rect x="8" y="8" width="13" height="13" rx="2"/><path d="M15 5V4a1 1 0 0 0-1-1H4a1 1 0 0 0-1 1v10a1 1 0 0 0 1 1h1"/></svg>{copy}
        </button>
      </div>
    </section>
  }
  return {components:{Inspector}}
}
