// Artifact fixtures shared by A08 and the independent application.
import { createHash } from 'node:crypto'
import { cp, mkdir, readFile, writeFile } from 'node:fs/promises'
import { join } from 'node:path'
import { buildPlugin } from '@fons/web/build'

const sha=buffer=>createHash('sha256').update(buffer).digest('hex')
const read=async file=>JSON.parse(await readFile(file,'utf8'))
const write=(file,v)=>writeFile(file,JSON.stringify(v,null,2)+'\n')

export async function buildNext(root){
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
export async function incompatible(root,editor){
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
