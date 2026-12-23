import { build } from 'esbuild'
import { readFile } from 'node:fs/promises'
import { defaults, publish, shared, versions } from '@fons/web/build'

const entries = { shell: './shell.tsx' }
for (const [specifier, file] of Object.entries(shared)) {
  entries[file.slice(0,-3)] = 'runtime:' + specifier
}
const result = await build({
  ...defaults, entryPoints: entries, splitting: true, chunkNames: 'part-[hash]',
  plugins: [{
    name: 'runtime-entries',
    setup(build) {
      build.onResolve({filter: /^runtime:/}, args => ({ path: args.path.slice(8), namespace: 'shared' }))
      build.onLoad({filter: /.*/, namespace: 'shared'}, args => {
        const name = JSON.stringify(args.path)
        // CommonJS React subpackages need explicit named ESM exports.
        const names = {
          react: 'Children Component Fragment Profiler PureComponent StrictMode Suspense cloneElement createContext createElement createRef forwardRef isValidElement lazy memo startTransition use useActionState useCallback useContext useDebugValue useDeferredValue useEffect useEffectEvent useId useImperativeHandle useInsertionEffect useLayoutEffect useMemo useOptimistic useReducer useRef useState useSyncExternalStore useTransition version',
          'react/jsx-runtime': 'Fragment jsx jsxs', 'react/jsx-dev-runtime': 'Fragment jsxDEV',
          'react-dom': 'createPortal flushSync preconnect prefetchDNS preinit preinitModule preload preloadModule useFormStatus version',
          'react-dom/client': 'createRoot hydrateRoot version'
        }
        const contents = args.path === '@fons/web' ? 'export * from ' + name :
          'import m from ' + name + ';\nexport default m;\nexport const {' + names[args.path].split(' ').join(',') + '} = m'
        return {contents, resolveDir: process.cwd()}
      })
    }
  }]
})
await publish(result, {
  'runtime.json': Buffer.from(JSON.stringify({schema:'fons.runtime/v1',versions,imports:shared})),
  'theme.css': await readFile('theme.css')
}, process.argv[2] || 'dist', false)
