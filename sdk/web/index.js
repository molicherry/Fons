import { createContext, useContext } from 'react'

export const ShellContext = createContext(null)
function shell() {
  const value = useContext(ShellContext)
  if (!value) throw Error('Missing Fons shell')
  return value
}
export const useTheme = () => shell().theme
export function useRoute() {
  const { recordId, navigate } = shell()
  return { recordId, navigate }
}

const aborted = () => new DOMException('UI scope closed', 'AbortError')
export function createScope() {
  const controller = new AbortController()
  const callbacks = new Set()
  let done
  const scope = Object.freeze({
    signal: controller.signal,
    onDispose(cleanup) {
      if (controller.signal.aborted) throw aborted()
      const entry = () => cleanup()
      callbacks.add(entry)
      return () => { callbacks.delete(entry) }
    }
  })
  const abort = () => controller.abort()
  function dispose() {
    if (done) return done
    const {promise, resolve, reject} = Promise.withResolvers()
    done = promise
    abort()
    run().then(resolve,reject)
    return done
  }
  async function run() {
    const errors = []
    // Start every cleanup in reverse order even if one never settles.
    const pending = Array.from(callbacks).reverse()
    callbacks.clear()
    const tasks = pending.map(async cleanup => {
      try { await cleanup() } catch (e) { errors.push(e) }
    })
    let timer
    try {
      await Promise.race([
        Promise.all(tasks),
        new Promise((_, reject) => { timer = setTimeout(() => reject(Error('Refresh required')), 2000) })
      ])
      if (errors.length) throw new AggregateError(errors, 'Refresh required')
    } finally { clearTimeout(timer) }
  }
  return { scope, abort, dispose }
}

export class APIError extends Error {
  constructor(code, action, retry, operationId) {
    super(code)
    this.code = code
    this.action = action
    this.retry = retry
    this.operationId = operationId
  }
}
const base = '/api/fons/v1/'
const pathId = id => {
  if (!/^[a-z][a-z0-9]*(?:[.-][a-z0-9]+)*$/.test(id)) throw Error('Invalid contract ID')
  return id
}
const timer = (signal, ms) => new Promise((resolve, reject) => {
  if (signal.aborted) return reject(aborted())
  const cancel = () => { clearTimeout(wait); reject(aborted()) }
  const wait = setTimeout(() => { signal.removeEventListener('abort', cancel); resolve() }, ms)
  signal.addEventListener('abort', cancel, {once: true})
})
function operation(window) {
  if (!/^[a-f0-9]{32}$/.test(window.window_epoch) || !/^[0-9]{13}$/.test(window.now_ms)) throw Error('Invalid idempotency window')
  const random = crypto.getRandomValues(new Uint8Array(16))
  const nonce = Array.from(random, n => n.toString(16).padStart(2, '0')).join('')
  return [window.window_epoch, window.now_ms, nonce].join('.')
}
function stable(v) {
  if (Array.isArray(v)) return v.map(stable)
  if (v && typeof v === 'object') return Object.fromEntries(Object.keys(v).sort().map(k => [k, stable(v[k])]))
  return v
}

export function createAPI({identity, scope, current, session, application, contracts, invalid}) {
  const active = () => !scope.signal.aborted && current()
  const check = () => { if (!active()) throw aborted() }
  const cache = new Map()
  scope.onDispose(() => cache.clear())
  const cacheKey = (id, input) => JSON.stringify([application, session, identity, id, contracts[id], stable(input)])
  const pendingKey = id => JSON.stringify(['fons.pending/v1', application, session, pathId(id)])
  const version = id => {
    if (!Object.hasOwn(contracts, pathId(id))) throw new APIError('UNSUPPORTED_VERSION', 'refresh', 'after-change')
    return contracts[id]
  }
  async function request(path, init = {}, stream = false) {
    check()
    const signals = [scope.signal]
    if (init.signal) signals.push(init.signal)
    if (!stream) signals.push(AbortSignal.timeout(5000))
    const response = await fetch(base + path, {
      ...init, cache: 'no-store', credentials: 'same-origin', redirect: 'error',
      signal: AbortSignal.any(signals), headers: {'X-Fons-Session': session, ...init.headers}
    })
    check()
    if (stream && response.ok) return response
    const body = await response.json()
    check()
    if (!response.ok || body.error) {
      const {code, action, retry} = body.error || {}
      if (!code || !body.request_id) throw Error('Invalid failure envelope')
      if (code === 'UNAUTHENTICATED' || code === 'FORBIDDEN') { cache.clear(); invalid(code) }
      else if (action === 'refresh') invalid(code)
      throw new APIError(code, action, retry, body.operation_id)
    }
    if (!body.request_id) throw Error('Missing request identity')
    return body
  }
  const post = (path, value, signal) => request(path, {
    method: 'POST', headers: {'Content-Type':'application/json'}, body: JSON.stringify(value), signal
  })
  async function query(id, input) {
    check()
    const key = cacheKey(id,input)
    if (cache.has(key)) return cache.get(key)
    if (cache.size >= 16) throw new APIError('RESOURCE_EXHAUSTED','none','never')
    const p = post('queries/' + pathId(id), {contract_version: version(id),input}).then(reply => {
      check()
      if (reply.contract_version !== version(id)) throw new APIError('UNSUPPORTED_VERSION','refresh','after-change')
      return reply.data
    })
    // Only coalesce in-flight reads. Never return a stale protected record.
    cache.set(key,p)
    try { return await p } finally { if (cache.get(key) === p) cache.delete(key) }
  }
  const read = id => JSON.parse(sessionStorage.getItem(pendingKey(id)) || 'null')
  function pendingRequest(id) {
    check()
    const saved = read(id)
    // Deserializing the tab copy keeps an editor from mutating retry bytes.
    return saved && {operationId:saved.operation_id, input:saved.input}
  }
  function clear(id, op) {
    if (read(id)?.operation_id === op) sessionStorage.removeItem(pendingKey(id))
  }
  function confirmed(id, pending, response) {
    check()
    if (response.status !== 'succeeded' || response.operation_id !== pending.operation_id) {
      throw new APIError('COMMIT_UNKNOWN','reconcile','reconcile',pending.operation_id)
    }
    clear(id, pending.operation_id)
    return response.result
  }
  async function send(id, pending, first) {
    try {
      return confirmed(id,pending,await post('commands/' + pathId(id), pending))
    } catch (e) {
      if (first && e instanceof APIError && e.operationId === pending.operation_id &&
          ['INVALID_ARGUMENT','CONFLICT','STALE_PLAN','UNSUPPORTED_VERSION','FORBIDDEN'].includes(e.code)) {
        clear(id, pending.operation_id)
      }
      throw e
    }
  }
  async function command(id, input) {
    check()
    const ensureFree = () => {
      const saved = read(id)
      if (saved) throw new APIError('COMMIT_UNKNOWN','reconcile','reconcile',saved.operation_id)
    }
    ensureFree()
    const contract_version = version(id)
    const frozen = stable(input)
    const win = await request('commands/' + id + '/idempotency-window')
    check()
    if (win.contract_version !== contract_version) throw new APIError('UNSUPPORTED_VERSION','refresh','after-change')
    const pending = {operation_id:operation(win), contract_version,
      expected_bindings:{[identity.bindingId]:identity.bindingRevision}, input:frozen}
    ensureFree()
    sessionStorage.setItem(pendingKey(id),JSON.stringify(pending))
    return send(id,pending,true)
  }
  async function reconcile(id,retrySameOperation=false) {
    check()
    const pending=read(id)
    if (!pending) return null
    try {
      const result=await request('commands/'+id+'/operations/'+encodeURIComponent(pending.operation_id))
      return confirmed(id,pending,result)
    } catch(e) {
      if (!retrySameOperation || !(e instanceof APIError) || e.code !== 'NOT_FOUND' ||
          e.operationId !== pending.operation_id) throw e
      const original = pending.expected_bindings[identity.bindingId]
      // The newer revision was published after all old writers drained.
      // Only then can an authoritative miss close this stale request.
      if (original && BigInt(identity.bindingRevision) > BigInt(original)) {
        clear(id, pending.operation_id)
        throw new APIError('STALE_PLAN','requery','after-change',pending.operation_id)
      }
      // Never rewrite old bindings, input, issue time or operation identity.
      return send(id,pending,false)
    }
  }
  function watch(id,input,receive,status) {
    check()
    const contract_version=version(id)
    const stop=new AbortController()
    const signal=AbortSignal.any([scope.signal,stop.signal])
    const live=()=>active()&&!signal.aborted
    const key=cacheKey(id,input)
    let sid, reservation, cursor, sequence=0
    const release=async () => {
      const old=sid, key=reservation
      sid=reservation=undefined
      if (old || key) {
        const path='query-sessions'+(old ? '/'+encodeURIComponent(old) : '')
        const headers={'X-Fons-Session':session}
        if (!old) headers['X-Fons-Reservation']=key
        await fetch(base+path,{
          method:'DELETE',headers,keepalive:true,
          signal:AbortSignal.timeout(1500),credentials:'same-origin',redirect:'error'
        }).catch(()=>{})
      }
    }
    async function snapshot() {
      const n=++sequence
      status('loading')
      reservation=crypto.randomUUID().replaceAll('-','')
      const result=await request('query-sessions',{
        method:'POST',signal,headers:{'Content-Type':'application/json','X-Fons-Reservation':reservation},
        body:JSON.stringify({query_id:id,contract_version,input})
      })
      sid=result.session_id
      if (!live()) return release()
      cursor=result.cursor
      if (sequence===n) receive(result.snapshot)
    }
    async function connect() {
      const idle=new AbortController()
      const expire=()=>idle.abort()
      let deadline=setTimeout(expire,5000)
      try {
        await consume(AbortSignal.any([signal,idle.signal]),()=>{
          clearTimeout(deadline)
          // Server writes a heartbeat every ten seconds.
          deadline=setTimeout(expire,25000)
        })
      } finally { clearTimeout(deadline) }
    }
    async function consume(streamSignal,progress) {
      const response=await request('query-sessions/'+encodeURIComponent(sid)+'/events',
        {headers:{'Last-Event-ID':cursor,Accept:'text/event-stream'},signal:streamSignal},true)
      if (!live()) return
      if (response.headers.get('content-type')!=='text/event-stream') {
        await response.body?.cancel()
        throw Error('Invalid stream type')
      }
      progress()
      status('live')
      let buffer=''
      const reader=response.body.pipeThrough(new TextDecoderStream()).getReader()
      try {
        while(live()) {
          const {value,done}=await reader.read()
          if (done) throw Error('Stream ended')
          progress()
          buffer+=value
          if (buffer.length>65536) throw Error('Invalid stream')
          let split
          while ((split=buffer.indexOf('\n\n'))>=0) {
            const frame=buffer.slice(0,split)
            buffer=buffer.slice(split+2)
            if (!live()) return
            const fields=Object.fromEntries(frame.split('\n').filter(v=>v[0]!==':').map(line=>{
              const p=line.indexOf(':')
              return [line.slice(0,p),line.slice(p+1).trimStart()]
            }))
            if (!fields.event) continue
            if (fields.event==='revoked') throw new APIError('FORBIDDEN','none','never')
            if (fields.event==='reset') { await release(); return }
            const data=JSON.parse(fields.data)
            if (fields.event!=='invalidate'||!fields.id||data.query_id!==id) throw Error('Invalid notification')
            if (fields.id===cursor) continue
            if (data.reason==='binding_changed') { invalid('STALE_PLAN'); return stop.abort() }
            const n=++sequence
            cache.delete(key)
            const result=await query(id,input)
            // Advance only after the requery succeeded. A broken read must
            // reconnect with the old cursor or the invalidation is lost.
            if (live()&&sequence===n) { receive(result);cursor=fields.id }
          }
        }
      } finally { await reader.cancel().catch(()=>{}) }
    }
    let closing
    const cleanup=()=>{stop.abort();return closing??=release()}
    const pageHide=()=>{void cleanup()}
    window.addEventListener('pagehide',pageHide,{once:true})
    const detach=scope.onDispose(()=>{window.removeEventListener('pagehide',pageHide);return cleanup()})
    async function loop() {
      let failures=0
      while(live()) {
        try {
          if (!sid) await snapshot()
          if (live()) await connect()
          failures=0
        } catch(e) {
          if (!live()) break
          if (['UNAUTHENTICATED','FORBIDDEN'].includes(e.code)) {
            status('revoked');cache.clear();invalid(e.code);break
          }
          if (!sid||e.action==='requery') await release()
          if (++failures>6) { status('error');break }
          status('retrying')
          await timer(signal,Math.min(3000,100*2**(failures-1)))
        }
      }
    }
    loop().catch(()=>{if(live())status('error')}).finally(release)
    return ()=>{
      window.removeEventListener('pagehide',pageHide)
      void cleanup().finally(()=>detach?.())
    }
  }
  return Object.freeze({query,command,watch,pendingRequest,pending:id=>{check();return !!read(id)},reconcile})
}
