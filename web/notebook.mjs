// Verify only the independent application's handoff between transports.
// The full v1 compatibility and failure matrix stays in acceptance.mjs.
import assert from 'node:assert/strict'
import {readFile} from 'node:fs/promises'
import {resolve} from 'node:path'
import {chromium} from 'playwright-core'
import {buildNext, incompatible} from './editor-fixtures.mjs'

const pin=async file=>JSON.parse(await readFile(new URL(file,import.meta.url),'utf8'))

async function fixtures(dir) {
  const editor=await pin('../examples/web/editor/dist/pin.json')
  return {runtime:await pin('./dist/pin.json'),editor,
    next:await buildNext(dir),invalid:await incompatible(dir,editor)}
}

async function roundTrip(executablePath) {
  const chunks=[]
  for await (const chunk of process.stdin) chunks.push(chunk)
  const {url,token,revision,before,after,upgraded}=JSON.parse(Buffer.concat(chunks))
  assert.match(url,/^http:\/\/127\.0\.0\.1:[0-9]+$/)
  const browser=await chromium.launch({executablePath,headless:true,
    args:['--disable-dev-shm-usage','--disable-background-networking']})
  try {
    const page=await browser.newPage()
    page.setDefaultTimeout(12000)
    const errors=[]
    page.on('pageerror',err=>errors.push(err.name))
    await page.goto(url+'/#shared')
    await page.fill('#token',token)
    await page.locator('#login button').click()
    await page.locator('[data-slot="editor"][data-route="shared"]').waitFor()
    await page.getByText(upgraded?'载入示例':'填入示例',{exact:true}).waitFor()
    await page.waitForFunction(value=>{
      const input=document.querySelector('textarea')
      return input?.value===value&&!input.disabled
    },before)
    const saved=page.waitForResponse(r=>r.url()===url+'/api/fons/v1/commands/example.transform.put'&&r.request().method()==='POST')
    await page.locator('textarea').fill('  '+after.toLowerCase()+'  ')
    await page.getByText('运行并保存').click()
    const response=await saved
    assert.equal(response.status(),200)
    const sent=response.request().postDataJSON()
    assert.equal(sent.input.expected_revision,String(revision))
    assert.equal(sent.input.record_id,'shared')
    await page.getByText('已保存至 shared · v'+(revision+1),{exact:true}).waitFor()
    assert.equal(await page.locator('textarea').inputValue(),after)
    assert.deepEqual(errors,[])
    return {chromium:browser.version(),sent,received:await response.json()}
  } finally {
    await browser.close()
  }
}

const [mode,arg]=process.argv.slice(2)
assert.ok(mode==='fixtures'||mode==='client')
const result=mode==='fixtures'?await fixtures(resolve(arg)):await roundTrip(resolve(arg))
process.stdout.write(JSON.stringify(result)+'\n')
