import assert from 'node:assert/strict'
import { spawn, spawnSync } from 'node:child_process'
import { createHash, randomBytes } from 'node:crypto'
import { once } from 'node:events'
import { cp, mkdir, mkdtemp, readFile, rm, writeFile } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import { join, resolve } from 'node:path'
import { createInterface } from 'node:readline'
import { setTimeout as wait } from 'node:timers/promises'
import { parseArgs } from 'node:util'
import { chromium } from 'playwright-core'
import { buildPlugin, shared } from '@fons/web/build'

const { values } = parseArgs({ options: {
  binary: { type:'string' }, browser: { type:'string' }, out: { type:'string' },
  primary: { type:'string',default:'sqlite' }, data: { type:'boolean' }, redis: {type:'boolean'}
}})
const bin=resolve(values.binary), dir=resolve(values.out)
const root=await mkdtemp(join(tmpdir(),'fons-web-'))
const site=join(root,'host')
const read=async file=>JSON.parse(await readFile(file,'utf8'))
const write=(file,v)=>writeFile(file,JSON.stringify(v,null,2)+'\n')
const budget=await read(new URL('../tests/f2/budget.json',import.meta.url))
const {notification}=await read(new URL('../tests/f2/web-v1.json',import.meta.url))
const pin=folder=>read(new URL(folder+'/dist/pin.json',import.meta.url))
const runtime=await pin('.'), editor=await pin('../examples/web/editor'), inspector=await pin('../examples/web/inspector')
const prefix='/api/fons/v1/',cmd='example.transform.put',view='example.workspace.get'
const cases=[]
const report={cases,platform:process.platform,arch:process.arch,node:process.version,primary:values.primary,
  data:!!values.data,redis:!!values.redis,runtime:runtime.release,editor:editor.release,inspector:inspector.release}
const ok=name=>{cases.push(name);console.log('passed '+name)}
const random=()=>randomBytes(16).toString('hex')
const sha=buffer=>createHash('sha256').update(buffer).digest('hex')
await mkdir(dir,{recursive:true})
let child, browser, url
// Ensure a failed assertion in a browser callback cannot leave a live Host.
process.once('exit',()=>{if(child?.exitCode===null)child.kill('SIGKILL')})

function run(args,input,expected){
  const r=spawnSync(bin,args,{input:JSON.stringify(input),encoding:'utf8',timeout:15000,windowsHide:true})
  if(r.error)throw r.error
  if(expected){
    assert.equal(r.status,1,args.at(-1))
    const {code}=JSON.parse(r.stderr.trim().split(/\r?\n/).at(-1))
    assert.equal(code,expected,args.at(-1))
    return
  }
  assert.equal(r.status,0,args.at(-1)+' '+r.stderr)
  return JSON.parse(r.stdout)
}
const call=(method,params={},err)=>run(['call','-root',site,method],params,err)
const change=(action,plugin,pin,revision=0,err)=>call('web.change',{
  action,operation_id:random(),plugin_id:'fons-example.'+plugin,release:pin.release,
  expected_revision:String(revision),...(action==='install'?{path:pin.path}:{})
},err)

async function until(check,detail,ms=8000){
  const deadline=Date.now()+ms
  while (Date.now()<deadline) {
    if (await check()) return
    await wait(40)
  }
  throw Error('Timed out waiting for '+detail)
}
async function start(){
  child=spawn(bin,['serve','-root',site],{stdio:['ignore','pipe','pipe'],windowsHide:true})
  const log=[]
  child.stderr.on('data',b=>log.push(b.toString().slice(0,256)))
  const lines=createInterface({input:child.stdout})
  let timer
  try {
    const first=await Promise.race([
      once(lines,'line').then(([line])=>JSON.parse(line)),
      once(child,'exit').then(([code])=>{throw Error('Startup exited '+code+' '+log.at(-1))}),
      new Promise((_,fail)=>{timer=setTimeout(()=>fail(Error('Startup timeout')),15000)})
    ])
    url=first.web
    assert.match(url,/^http:\/\/127\.0\.0\.1:\d+$/)
    assert.equal(first.primary_ready,true)
  }finally{ clearTimeout(timer); lines.close() }
}
async function stop(){
  if(!child || child.exitCode!==null)return
  const exit=once(child,'exit')
  let timer
  const begin=performance.now()
  try{
    call('stop')
    const [status]=await Promise.race([exit,new Promise((_,fail)=>{
      timer=setTimeout(()=>fail(Error('Shutdown timeout')),budget.smoke.shutdown_ms)
    })])
    assert.equal(status,0)
    report.shutdown_ms=Math.max(report.shutdown_ms||0,Math.ceil(performance.now()-begin))
    assert.ok(report.shutdown_ms<=budget.smoke.shutdown_ms)
  }catch(e){
    if(child.exitCode===null){child.kill('SIGKILL');await exit}
    throw e
  }finally{ clearTimeout(timer);child=null }
}

async function buildNext(){
  const from=new URL('../examples/web/editor/',import.meta.url)
  const manifest=await read(new URL('plugin.json',from))
  const project=join(root,'editor2')
  await mkdir(project)
  manifest.version='1.1.0'
  await write(join(project,'plugin.json'),manifest)
  const code=await readFile(new URL('index.tsx',from),'utf8')
  await writeFile(join(project,'index.tsx'),code.replace('填入示例','载入示例'))
  await cp(new URL('editor.css',from),join(project,'editor.css'))
  const cwd=process.cwd()
  try{ process.chdir(project); return await buildPlugin('dist') }
  finally{ process.chdir(cwd) }
}
async function incompatible(){
  const candidate=join(root,'incompatible')
  await cp(editor.path,candidate,{recursive:true})
  const file=join(candidate,'plugin.json')
  const m=await read(file)
  m.contributions[0].ui.shared_runtime.react='18.3.1'
  await write(file,m)
  const index=join(candidate,'integrity.json'), inventory=await read(index), bytes=await readFile(file)
  inventory.files['plugin.json']={sha256:sha(bytes),size:String(bytes.byteLength)}
  await write(index,inventory)
  return {path:candidate,release:'sha256:'+sha(await readFile(index))}
}

function issue(role='editor',subject='alice'){
  return call('web.issue',{role,subject})
}
async function http(grant,path,{method='GET',status=200,body,headers={},signal}={}){
  const reply=await fetch(url+prefix+path,{
    method,redirect:'error',headers:{Origin:url,Authorization:'Bearer '+grant.token,
      ...(body?{'Content-Type':'application/json'}:{}),...headers},
    body:body?JSON.stringify(body):undefined,signal:signal||AbortSignal.timeout(6000)
  })
  assert.equal(reply.status,status,method+' '+path)
  return reply
}
async function manifest(grant){
  const r=await http(grant,'ui/manifest')
  assert.equal(r.headers.get('cache-control'),'private, no-cache')
  const data=await r.json()
  assert.equal(r.headers.get('etag'),'"'+data.manifest_revision+'"')
  assert.equal(data.schema,'fons.ui-manifest/v1')
  const bindings=Object.fromEntries(data.plugins.flatMap(p=>p.contributions.map(c=>[c.binding_id,c.binding_revision])))
  return {data,etag:r.headers.get('etag'),bindings}
}
const editorKey='workspace.editor'
const request=async (grant,snapshot,recordId,revision,text)=>{
  const w=await (await http(grant,'commands/'+cmd+'/idempotency-window')).json()
  return {contract_version:w.contract_version,operation_id:[w.window_epoch,w.now_ms,random()].join('.'),
    expected_bindings:{[editorKey]:snapshot.bindings[editorKey]},
    input:{record_id:recordId,expected_revision:String(revision),text}}
}
const save=async(grant,body,status=200)=> (await http(grant,'commands/'+cmd,{method:'POST',body,status})).json()
const readRecord=id=>call('record.get',{record_id:id})
const pluginStatus=()=>call('web.status')
async function settled(n=2){
  await until(()=>{const v=pluginStatus();return v.sessions===n&&v.streams===n},n+' active streams')
}

async function login(page,grant){
  await page.goto(url)
  await page.fill('#token',grant.token)
  await page.locator('#login button').click()
  await page.locator('[data-slot="inspector"]').waitFor()
}
async function mounted(page,record,slots=2){
  await page.waitForFunction(({record,slots})=>{
    const all=Array.from(document.querySelectorAll('[data-slot]'))
    return all.length===slots&&all.every(el=>el.dataset.route===record)&&
      document.querySelector('.fi-sync')?.classList.contains('live')&&
      (slots===1||!document.querySelector('textarea')?.disabled)
  },{record,slots})
}
async function visible(page,selector,text){
  await page.waitForFunction(([s,v])=>document.querySelector(s)?.textContent===v,[selector,text])
}

async function replayHTTP(grant,other,state){
  const data={query_id:view,contract_version:'1.0.0',input:{record_id:'replay'}}
  const session=await (await http(grant,'query-sessions',{method:'POST',body:data})).json()
  const path='query-sessions/'+session.session_id
  const headers={'Last-Event-ID':session.cursor}
  await http(other,path+'/events',{status:409,headers})
  const body=await request(grant,state,'replay',0,'A')
  const first=await save(grant,body)
  assert.equal(first.result.revision,'1')
  assert.deepEqual((await save(grant,body)).result,first.result)
  const response=await http(grant,path+'/events',{headers})
  assert.equal(response.headers.get('content-type'),'text/event-stream')
  const reader=response.body.pipeThrough(new TextDecoderStream()).getReader()
  let frame=''
  while(!frame.includes('\n\n'))frame+=(await reader.read()).value
  assert.match(frame,/event: invalidate/)
  assert.ok(frame.includes(session.stream_id+'.1'))
  assert.ok(!frame.includes('replay'))
  await reader.cancel()
  await until(()=>pluginStatus().streams===2,'SSE detach')
  for (let i=1;i<=budget.web.invalidation_history;i++){
    const next=await request(grant,state,'replay',i,'revision-'+i)
    assert.equal((await save(grant,next)).result.revision,String(i+1))
  }
  const lost=await (await http(grant,path+'/events',{headers,status:409})).json()
  assert.equal(lost.error.action,'requery')
  const fresh=await (await http(grant,'query-sessions',{method:'POST',body:data})).json()
  assert.notEqual(fresh.stream_id,session.stream_id)
  assert.equal(fresh.snapshot.revision,String(budget.web.invalidation_history+1))
  await http(grant,'query-sessions/'+fresh.session_id,{method:'DELETE',status:204})
  await settled()
  ok('A08-03 cursor replay, identity, duplicate delivery and overflow reset')
}

async function verifyRuntime(page,grant,state,errors){
  assert.equal(state.data.plugins.length,2)
  const authorized=Object.fromEntries(Object.entries(shared).map(([name,file])=>[name,'/assets/plugins/'+runtime.release+'/'+file]))
  assert.deepEqual(state.data.shared_runtime.imports,authorized)
  assert.equal(state.data.shared_runtime.versions.web_sdk,'1.0.0')
  await write(join(dir,'manifest.json'),state.data)
  const loaded=await page.evaluate(async()=>{
    const react=await import('react')
    const dom=await import('react-dom')
    const client=await import('react-dom/client')
    const prod=await import('react/jsx-runtime')
    const dev=await import('react/jsx-dev-runtime')
    const sdk=await import('@fons/web')
    return {versions:[react.version,dom.version,client.version],fragment:react.Fragment===prod.Fragment&&prod.Fragment===dev.Fragment,
      mapped:JSON.parse(document.querySelector('script[type=importmap]').textContent).imports,
      sdk:typeof sdk.useTheme==='function'&&typeof sdk.useRoute==='function',
      publicCookies:document.cookie}
  })
  assert.deepEqual(loaded.versions,Array(3).fill('19.3.1'))
  assert.deepEqual(loaded.mapped,authorized)
  assert.ok(loaded.fragment&&loaded.sdk)
  assert.ok(!loaded.publicCookies.includes(grant.token))
  assert.deepEqual(errors,[])
  await page.getByLabel('切换主题').click()
  await page.waitForFunction(()=>document.querySelectorAll('[data-slot][data-theme=dark]').length===2)
  await page.getByLabel('切换主题').click()
  await page.getByText('新建记录').click()
  await page.locator('#record').fill('draft')
  await page.getByRole('button',{name:'打开记录'}).click()
  await mounted(page,'draft')
  await settled()
  ok('A08-01 shared runtime, hooks, theme and routing')
}

async function interrupted(page,grant,state){
  const urlPattern=url+prefix+'commands/'+cmd
  let op,requests=0
  await page.route(urlPattern,async route=>{
    requests++
    op=route.request().postDataJSON().operation_id
    const success=await route.fetch()
    assert.equal(success.status(),200)
    await route.abort('failed')
  })
  await page.locator('textarea').fill('   reply lost   ')
  await page.getByText('运行并保存').click()
  await page.getByText('核对结果',{exact:true}).waitFor()
  await visible(page,'output','REPLY LOST')
  await page.unroute(urlPattern)
  assert.equal(requests,1)
  assert.ok(op)
  const query='commands/'+cmd+'/operations/'+op
  const receipt=await (await http(grant,query)).json()
  assert.equal(receipt.operation_id,op)
  assert.equal(receipt.result.revision,'1')
  await page.reload()
  await page.getByText('核对结果',{exact:true}).click()
  await mounted(page,'draft')
  await visible(page,'output','REPLY LOST')
  assert.equal(readRecord('draft').revision,'1')
  await settled()
  await page.locator('textarea').fill('unsaved changes')
  const other=await request(grant,state,'draft',1,'from another client')
  await save(grant,other)
  await visible(page,'output','FROM ANOTHER CLIENT')
  assert.equal(await page.locator('textarea').inputValue(),'unsaved changes')
  await page.getByText('加载最新版本',{exact:true}).click()
  assert.equal(await page.locator('textarea').inputValue(),'FROM ANOTHER CLIENT')
  ok('A08-03 hidden command response, receipt after reload, concurrent edit')
}

async function cycles(page,grant,state){
  const route=url+prefix+'query-sessions'
  let entered,finish
  const paused=new Promise(r=>{entered=r}),resume=new Promise(r=>{finish=r})
  const late=[]
  await page.route(route,async interceptor=>{
    const body=interceptor.request().postDataJSON()
    if(body?.input?.record_id!=='slow')return interceptor.continue()
    const result=await interceptor.fetch()
    late.push(result.status())
    if(late.length===2)entered()
    await resume
    await interceptor.fulfill({response:result}).catch(()=>{})
  })
  await page.evaluate(()=>{location.hash='slow'})
  await Promise.race([paused,wait(8000,undefined,{ref:false}).then(()=>{throw Error('No late snapshots')})])
  await page.evaluate(()=>{location.hash='draft'})
  await mounted(page,'draft')
  await settled()
  finish()
  await page.unroute(route)
  assert.deepEqual(late,[200,200])
  await visible(page,'output','FROM ANOTHER CLIENT')
  const seen=new Set()
  for(let i=0;i<budget.web.activation_cycles;i++){
    const record='cycle-'+i
    await page.evaluate(id=>{location.hash=id},record)
    await mounted(page,record)
    await settled()
    const mounts=await page.locator('[data-slot]').evaluateAll(list=>list.map(el=>el.dataset.mount))
    assert.equal(await page.locator('link[data-fons-style]').count(),2)
    for(const id of mounts){assert.ok(id&&!seen.has(id));seen.add(id)}
    assert.equal(await page.locator('textarea').inputValue(),'')
    assert.equal(await page.locator('output').count(),0)
  }
  await page.evaluate(()=>{location.hash='draft'})
  await mounted(page,'draft')
  await settled()
  report.mounts=seen.size
  ok('A08-04 late registration, repeated mount, CSS and stream cleanup')
}

async function measureNotifications(page,grant,state){
  await page.evaluate(()=>{location.hash='notify'})
  await mounted(page,'notify')
  await settled()
  // Include the command round trip, both invalidations, protected queries
  // and React rendering. No client-side clock synchronization is needed.
  const samples=[]
  const {warmup,samples:count,p95_ms,max_ms}=notification
  for(let i=0;i<warmup+count;i++){
    const text='notify-'+i
    const body=await request(grant,state,'notify',i,text)
    const begin=performance.now()
    assert.equal((await save(grant,body)).result.revision,String(i+1))
    await page.waitForFunction(expected=>
      document.querySelector('output')?.textContent===expected &&
      document.querySelector('textarea')?.value===expected,text.toUpperCase())
    const took=Math.ceil(performance.now()-begin)
    if(i>=warmup)samples.push(took)
  }
  const sorted=samples.toSorted((a,b)=>a-b)
  report.notification={samples_ms:samples,p95_ms:sorted[Math.ceil(count*0.95)-1],max_ms:sorted.at(-1)}
  assert.ok(report.notification.p95_ms<=p95_ms&&report.notification.max_ms<=max_ms,
    JSON.stringify(report.notification))
  await page.evaluate(()=>{location.hash='draft'})
  await mounted(page,'draft')
  await settled()
  ok('A08-03 external HTTP commit through both rendered projections')
}

async function disconnect(page,grant,state){
  let failed=false
  const route=url+prefix+'queries/'+view
  await page.route(route,async r=>{
    if(!failed){failed=true;await r.abort('failed');return}
    await r.continue()
  })
  const next=await request(grant,state,'draft',2,'after reconnect')
  await save(grant,next)
  await visible(page,'output','AFTER RECONNECT')
  await page.waitForFunction(()=>document.querySelector('textarea')?.value==='AFTER RECONNECT')
  await page.unroute(route)
  assert.ok(failed)
  await settled()
  assert.equal(readRecord('draft').revision,'3')
  ok('A08-03 reconnect from cursor before failed requery')
}

async function checkReader(grant,other,state){
  const ro=await manifest(other)
  assert.equal(ro.data.plugins.length,1)
  assert.equal(ro.data.plugins[0].plugin_id,'fons-example.inspector')
  assert.notEqual(ro.etag,state.etag)
  await http(other,'ui/manifest',{headers:{'If-None-Match':state.etag}})
  const body=await request(grant,state,'forged',0,'do not write')
  await save(other,{...body,plugin_id:'fons-example.editor'},400)
  await save(other,body,403)
  assert.equal(readRecord('forged').revision,'0')
  ok('A08-04 role isolation, forged plugin and private manifest')
}

async function upgrade(page,grant,state,next){
  const old=await request(grant,state,'draft',3,'must be rejected')
  const oldAsset='/assets/plugins/'+editor.release+'/entry.js'
  const go=await fetch(url+oldAsset)
  assert.equal(go.status,200)
  assert.ok(go.headers.get('cache-control').includes('immutable'))
  const original=sha(Buffer.from(await go.arrayBuffer()))
  // Drop the request before it reaches the Host. An absent receipt is
  // inconclusive until the previous binding is fenced by a new revision.
  const pattern=url+prefix+'commands/'+cmd
  const dropped=[]
  await page.route(pattern,route=>{
    dropped.push(route.request().postDataJSON())
    return route.abort('failed')
  })
  await page.locator('textarea').fill('review after upgrade')
  await page.getByText('运行并保存').click()
  await page.getByText('核对结果',{exact:true}).click()
  await page.getByText(/暂无回执/).waitFor()
  assert.equal(dropped.length,1)
  await page.evaluate(()=>{location.hash='review'})
  await page.getByText('打开待核对记录').click()
  await page.getByText('核对结果',{exact:true}).waitFor()
  await settled()
  assert.equal(new URL(page.url()).hash,'#draft')
  change('install','editor',next)
  change('activate','editor',next,0,'CONFLICT')
  change('activate','editor',next,1)
  await page.getByText('立即刷新').waitFor()
  await settled(0)
  assert.equal(await page.locator('link[data-fons-style]').count(),0)
  const rejected=await save(grant,old,409)
  assert.equal(rejected.error.code,'STALE_PLAN')
  assert.equal((await save(grant,{...old,contract_version:'9.0.0'},409)).error.code,'UNSUPPORTED_VERSION')
  assert.equal(readRecord('draft').revision,'3')
  const updated=await manifest(grant)
  assert.notEqual(updated.etag,state.etag)
  assert.notEqual(updated.bindings[editorKey],state.bindings[editorKey])
  await http(grant,'ui/manifest',{headers:{'If-None-Match':state.etag}})
  await http(grant,'ui/manifest',{headers:{'If-None-Match':updated.etag},status:304})
  assert.equal(sha(Buffer.from(await (await fetch(url+oldAsset)).arrayBuffer())),original)
  await page.getByText('立即刷新').click()
  await page.getByText('核对并重试').click()
  await page.getByText(/原操作无回执/).waitFor()
  assert.equal(dropped.length,1)
  await page.unroute(pattern)
  assert.equal(readRecord('draft').revision,'3')
  assert.equal(await page.locator('textarea').inputValue(),'review after upgrade')
  assert.equal(await page.evaluate(()=>Object.keys(sessionStorage).some(k=>k.includes('fons.pending/v1'))),false)
  ok('A08-02 reconcile a missing request after fencing its binding, retain draft without resubmitting')
  await mounted(page,'draft')
  await page.getByText('载入示例').waitFor()
  await settled()
  await page.locator('textarea').fill('  latest version  ')
  await page.locator('textarea').press('Control+Enter')
  await visible(page,'output','LATEST VERSION')
  assert.equal(readRecord('draft').revision,'4')
  ok('A08-02 real release replacement, stale writes, conditional manifest and immutable L1')
}

async function verifyRevocation(page,grant,other){
  call('web.revoke',{session_id:grant.session_id})
  await page.locator('#token').waitFor()
  await settled(0)
  await http(grant,'ui/manifest',{status:401})
  await page.fill('#token',other.token)
  await page.locator('#login button').click()
  await mounted(page,'draft',1)
  assert.equal(await page.locator('[data-slot=editor]').count(),0)
  const replacement=issue('editor','carol')
  const otherTab=await page.context().newPage()
  await otherTab.goto(url+prefix+'ui/manifest')
  const changed=page.waitForEvent('framenavigated',frame=>frame===page.mainFrame())
  const status=await otherTab.evaluate(async token=>{
    const response=await fetch('/api/fons/v1/session',{method:'POST',headers:{Authorization:'Bearer '+token}})
    return response.status
  },replacement.token)
  assert.equal(status,200)
  await otherTab.close()
  await changed
  await http(other,'ui/manifest',{status:401})
  await mounted(page,'draft')
  await settled()
  assert.equal(await page.locator('.account strong').textContent(),'carol')
  await page.getByLabel('退出工作区').click()
  await page.locator('#token').waitFor()
  await settled(0)
  await http(replacement,'ui/manifest',{status:401})
  ok('A08-04 active revocation, identity switch and logout')
}

async function damage(grant,next){
  const asset='/assets/plugins/'+next.release+'/entry.js'
  const missing=await fetch(url+'/assets/plugins/'+next.release+'/missing.js')
  assert.equal(missing.status,404)
  const file=join(site,'web',next.release.slice(7),'entry.js')
  const copy=await readFile(file)
  const damaged=Buffer.from(copy)
  damaged.write('globalThis.__CORRUPT__=1;')
  await writeFile(file,damaged)
  const response=await fetch(url+asset)
  assert.equal(response.status,503)
  assert.ok(!(await response.text()).includes('__CORRUPT__'))
  const v=pluginStatus().plugins.find(p=>p.release===next.release)
  assert.equal(v.state,'blocked')
  assert.equal((await manifest(grant)).bindings[editorKey],undefined)
  await stop()
  await start()
  assert.equal(pluginStatus().plugins.find(p=>p.release===next.release).state,'blocked')
  await http(grant,'ui/manifest',{status:401})
  const user=issue()
  const status=await manifest(user)
  assert.equal(status.data.plugins.length,1)
  assert.equal(status.data.plugins[0].plugin_id,'fons-example.inspector')
  change('activate','editor',editor,2)
  assert.equal(readRecord('draft').revision,'4')
  assert.ok((await manifest(user)).bindings[editorKey])
  await writeFile(file,copy)
  ok('A08-02 corrupt bytes denied before delivery, cold recovery and explicit rollback')
}

async function main(){
  const next=await buildNext()
  assert.notEqual(next.release,editor.release)
  report.upgrade=next.release
  run(['init','-root',site],{
    app_id:'studio',primary:values.primary,runtime_dir:runtime.path,runtime_release:runtime.release,
    sources:!!values.data,events:!!values.data,tasks:!!values.data,cache:!!values.redis,facts:!!values.redis
  })
  await start()
  if (values.data){
    call('source.register',{operation_id:'register.records',source_id:'store',connection_ref:'FONS_SOURCE_RECORDS'})
    call('source.rebind',{operation_id:'bind.records',owner_id:'example.transform',binding_id:'records',source_id:'store',expected_revision:'1'})
  }
  change('install','editor',await incompatible(),0,'UNSUPPORTED_VERSION')
  assert.equal(pluginStatus().plugins.length,0)
  for(const [name,pin] of [['editor',editor],['inspector',inspector]]){
    change('install',name,pin)
    change('activate',name,pin)
  }
  const grant=issue(),other=issue('reader','bob')
  const state=await manifest(grant)
  browser=await chromium.launch({executablePath:resolve(values.browser),headless:true,args:['--disable-dev-shm-usage','--disable-background-networking']})
  report.chromium=browser.version()
  const context=await browser.newContext({viewport:{width:1366,height:850}})
  const page=await context.newPage()
  page.setDefaultTimeout(9000)
  const errors=[],external=[]
  page.on('pageerror',e=>errors.push(e.message))
  page.on('request',r=>{if(!r.url().startsWith(url+'/')&&!r.url().startsWith('data:'))external.push(r.resourceType())})
  await login(page,grant)
  await mounted(page,'welcome')
  await settled()
  await page.screenshot({path:join(dir,'desktop.png')})
  await verifyRuntime(page,grant,state,errors)
  await checkReader(grant,other,state)
  await interrupted(page,grant,state)
  await page.setViewportSize({width:390,height:844})
  assert.ok(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth))
  await page.screenshot({path:join(dir,'mobile.png'),fullPage:true})
  await page.setViewportSize({width:1366,height:850})
  await cycles(page,grant,state)
  await measureNotifications(page,grant,state)
  await disconnect(page,grant,state)
  await replayHTTP(grant,other,state)
  await upgrade(page,grant,state,next)
  await verifyRevocation(page,grant,other)
  assert.deepEqual(errors,[])
  assert.deepEqual(external,[])
  await page.close()
  await damage(issue(),next)
  if(values.data){
    // Four draft revisions, the replay record and the notification sample.
    const commits=String(4+1+budget.web.invalidation_history+notification.warmup+notification.samples)
    await until(()=>call('event.status',{source_id:'store'}).acknowledged_sequence===commits,'all business events')
    assert.equal(call('execution.status').event_effects,commits)
    assert.equal(call('source.reference',{record_id:'draft'}).revision,'0')
    if(values.redis)await until(()=>call('cache.get',{record_id:'draft'}).cached,'fresh cache')
    ok('A09 business source and ordered delivery after Web recovery')
  }
  await stop()
  report.passed=true
}
try{
  await main()
}finally{
  if(browser)await browser.close()
  try{await stop()}finally{
    await write(join(dir,'browser.json'),report)
    await rm(root,{recursive:true,force:true})
  }
}
