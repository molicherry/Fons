import assert from 'node:assert/strict'
import { test } from 'node:test'
import { APIError, createScope, createAPI } from '@fons/web'

test('scope cancels before LIFO disposals, detaches owners and aggregates failures', async () => {
  const lifecycle = createScope()
  const {scope} = lifecycle
  const calls = []
  scope.signal.addEventListener('abort', () => calls.push('abort'))
  scope.onDispose(() => calls.push('first'))
  const detach = scope.onDispose(() => calls.push('detached'))
  detach()
  detach()
  scope.onDispose(() => { throw Error('cleanup failure') })
  scope.onDispose(() => {
    assert.ok(scope.signal.aborted)
    calls.push('last')
  })
  const result = lifecycle.dispose()
  assert.equal(result, lifecycle.dispose())
  await assert.rejects(result, AggregateError)
  assert.deepEqual(calls, ['abort','last','first'])
  assert.throws(() => scope.onDispose(() => {}), {name:'AbortError'})
})

test('a stuck disposer cannot prevent other releases or claim completion', async () => {
  const {scope, dispose} = createScope()
  let released = false
  scope.onDispose(() => { released = true })
  scope.onDispose(() => new Promise(() => {}))
  await assert.rejects(dispose(), /Refresh required/)
  assert.ok(released)
})

function example(t) {
  const lifecycle = createScope()
  const values = new Map()
  const key = 'example.save'
  const other = 'example.view'
  const api = createAPI({
    scope:lifecycle.scope, session:'session', application:'example',
    identity:{bindingId:'editor',bindingRevision:'3'},
    contracts:{[key]:'1.0.0',[other]:'1.0.0'},
    current:()=>true, invalid:()=>{}
  })
  const prior = Object.getOwnPropertyDescriptor(globalThis,'sessionStorage')
  Object.defineProperty(globalThis,'sessionStorage',{configurable:true,value:{
    getItem:k=>values.get(k)??null, setItem:(k,v)=>values.set(k,v), removeItem:k=>values.delete(k)
  }})
  t.after(async()=>{
    await lifecycle.dispose()
    if (prior) Object.defineProperty(globalThis,'sessionStorage',prior)
    else delete globalThis.sessionStorage
  })
  return {api,key,other,lifecycle}
}
const reply = (data,status=200)=>Response.json({request_id:'request',...data},{status})
const window = () => reply({contract_version:'1.0.0',now_ms:'1800000000000',window_epoch:'a'.repeat(32)})

test('only retry identical bytes after an authoritative miss for this operation', async t => {
  const {api,key} = example(t)
  const sent = []
  let receipt = 'mismatch'
  t.mock.method(globalThis,'fetch',async (url,init)=>{
    if (url.endsWith('idempotency-window')) return window()
    if (url.includes('/operations/')) {
      const op=receipt==='mismatch'?'wrong':url.split('/').pop()
      return reply({operation_id:op,error:{code:'NOT_FOUND',action:'none',retry:'never'}},404)
    }
    sent.push(init.body)
    if (sent.length===1) throw new TypeError('network')
    return reply({operation_id:JSON.parse(init.body).operation_id,status:'succeeded',result:{revision:'1'}})
  })
  const original={record_id:'one', expected_revision:'0',text:'first'}
  await assert.rejects(api.command(key,original),TypeError)
  original.text='second'
  const draft=api.pendingRequest(key)
  assert.equal(draft.input.text,'first')
  draft.input.text='modified'
  await assert.rejects(api.command(key,original),{code:'COMMIT_UNKNOWN'})
  await assert.rejects(api.reconcile(key,true),APIError)
  assert.equal(sent.length,1)
  assert.ok(api.pending(key))
  receipt='missing'
  await assert.rejects(api.reconcile(key),{code:'NOT_FOUND'})
  assert.deepEqual(await api.reconcile(key,true),{revision:'1'})
  assert.equal(sent.length,2)
  assert.equal(sent[0],sent[1])
  assert.equal(api.pendingRequest(key),null)
})

test('coalesce identical in-flight reads only and discard responses after abort',async t=>{
  const {api,other,lifecycle}=example(t)
  const inflight=[]
  t.mock.method(globalThis,'fetch',async (_url,init)=>new Promise(resolve=>inflight.push({
    complete:()=>resolve(reply({contract_version:'1.0.0',data:{revision:'3'}})),
    signal:init.signal
  })))
  const first=api.query(other,{a:1,b:2})
  const same=api.query(other,{b:2,a:1})
  assert.equal(inflight.length,1)
  inflight[0].complete()
  assert.deepEqual(await first,await same)
  const late=api.query(other,{a:1,b:2})
  assert.equal(inflight.length,2)
  lifecycle.abort()
  assert.ok(inflight[1].signal.aborted)
  inflight[1].complete()
  await assert.rejects(late,{name:'AbortError'})
})
