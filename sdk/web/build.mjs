import { createHash } from 'node:crypto'
import { mkdir, readFile, writeFile, readdir, rename, mkdtemp } from 'node:fs/promises'
import { basename, join, resolve } from 'node:path'
import * as esbuild from 'esbuild'
import { init, parse } from 'es-module-lexer'

export const versions = Object.freeze({ react: '19.3.1', react_dom: '19.3.1', web_sdk: '1.0.0' })
export const shared = Object.freeze({
  react: 'react.js', 'react/jsx-runtime': 'jsx.js', 'react/jsx-dev-runtime': 'jsxdev.js',
  'react-dom': 'dom.js', 'react-dom/client': 'client.js', '@fons/web': 'sdk.js'
})

const hash = data => createHash('sha256').update(data).digest('hex')
const json = value => Buffer.from(JSON.stringify(value) + '\n')
const unix = name => name.replaceAll('\\', '/')
const edge = imp => ({ path: unix(imp.path), kind: imp.kind, external: !!imp.external })

export const defaults = {
  bundle: true, platform: 'browser', format: 'esm', jsx: 'automatic',
  target: 'es2022', minify: true, metafile: true, write: false, legalComments: 'inline',
  define: { 'process.env.NODE_ENV': '"production"' }, outdir: 'build',
  logOverride: { 'unsupported-dynamic-import': 'error', 'unsupported-require-call': 'error' }
}

// Store both the complete source graph and the imports found in the emitted
// modules. The host independently parses contribution ESM on installation.
export async function publish(result, extra, destination, plugin) {
  await init
  const { inputs, outputs } = result.metafile
  const graph = { schema: 'fons.web-build/v1', esbuild: esbuild.version, inputs: {}, chunks: {} }
  for (const [path, entry] of Object.entries(inputs)) {
    graph.inputs[unix(path)] = { bytes: entry.bytes, imports: entry.imports.map(edge) }
  }
  const files = { ...extra }
  for (const output of result.outputFiles) {
    const name = basename(output.path)
    const data = Buffer.from(output.contents)
    const meta = outputs['build/' + name]
    if (!meta || !name.endsWith('.js') || name in files) throw Error('Unexpected chunk ' + name)
    const [imports, exports] = parse(output.text)
    const specifiers = imports.map(item => {
      if (item.type !== 'static' || !item.specifier || item.phase) throw Error('Only static ESM imports are allowed in a release')
      if (plugin && !Object.hasOwn(shared, item.specifier)) throw Error('Private runtime or unknown import ' + item.specifier)
      return item.specifier
    })
    graph.chunks[name] = {
      bytes: data.length, inputs: Object.keys(meta.inputs).map(unix).sort(),
      imports: [...new Set(specifiers)].sort(), exports: exports.map(e => e.name).sort()
    }
    files[name] = data
  }
  files['graph.json'] = json(graph)
  const inventory = {}
  const root = resolve(destination)
  await mkdir(root, { recursive: true })
  const temp = await mkdtemp(join(root, '.build-'))
  for (const name of Object.keys(files).sort()) {
    if (!/^[a-zA-Z][a-zA-Z0-9_-]{0,79}\.(js|css|json)$/.test(name)) throw Error('Invalid path')
    const data = files[name]
    inventory[name] = { size: String(data.length), sha256: hash(data) }
    await writeFile(join(temp, name), data, { flag: 'wx' })
  }
  const index = json({ schema: 'fons.integrity/v1', files: inventory })
  const digest = hash(index)
  await writeFile(join(temp, 'integrity.json'), index, { flag: 'wx' })
  const path = join(root, digest)
  try { await rename(temp, path) } catch (err) {
    if (!['ENOTEMPTY', 'EEXIST', 'EPERM', 'EACCES'].includes(err.code)) throw err
    const names = await readdir(path)
    if (names.length !== Object.keys(files).length + 1) throw err
    for (const name of names) {
      if (!(await readFile(join(path, name))).equals(await readFile(join(temp, name)))) throw err
    }
    const { rm } = await import('node:fs/promises')
    await rm(temp, { recursive: true })
  }
  const pin = { release: 'sha256:' + digest, path }
  await writeFile(join(root, 'pin.json'), json(pin))
  console.log(JSON.stringify(pin))
  return pin
}

export async function buildPlugin(destination = 'dist') {
  const metadata = await readFile('plugin.json')
  const manifest = JSON.parse(metadata)
  const result = await esbuild.build({
    ...defaults, absWorkingDir: process.cwd(), entryPoints: { entry: './index.tsx' },
    plugins: [{
      name: 'external-runtime',
      setup(build) {
        build.onResolve({ filter: /.*/ }, args => {
          if (Object.hasOwn(shared, args.path)) return { path: args.path, external: true }
          if (args.kind === 'entry-point') return undefined
          if (!/^\.\/[A-Za-z0-9_-]+(\.tsx?)?$/.test(args.path)) throw Error('Unsupported dependency ' + args.path)
        })
      }
    }]
  })
  for (const name of Object.keys(result.metafile.inputs)) {
    if (!/^[A-Za-z0-9_-]+\.tsx?$/.test(name)) throw Error('Private dependency ' + name)
  }
  const assets = { 'plugin.json': metadata }
  for (const item of manifest.contributions) {
    if (item.entry !== 'entry.js') throw Error('Expected entry.js')
    for (const name of item.ui.styles) {
      if (basename(name) !== name || !/^[a-z][a-z0-9_-]*\.css$/.test(name)) throw Error('Invalid style name')
      assets[name] = await readFile(name)
    }
  }
  return publish(result, assets, destination, true)
}
